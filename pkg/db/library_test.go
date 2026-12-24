package db

import (
	"database/sql"
	"regexp"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
)

// TestGetSongsByUserID_GlobalCatalog asserts that the library listing is a
// GLOBAL catalog: the query must LEFT JOIN user_songs (so a user's rating shows
// when present) rather than hard-filtering on user_songs.user_id. This is the
// E1 "no track is owned" change.
func TestGetSongsByUserID_GlobalCatalog(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	rows := sqlmock.NewRows([]string{
		"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year",
		"genre_id", "genre", "duration", "bitrate", "file_size", "last_modified", "rating", "manual_genre",
	}).
		AddRow(1, "hash1", "path1", "title1", "artist1", "album1", 2021, 1, "genre1", 180, 320, 12345, time.Now(), 5, "").
		AddRow(2, "hash2", "path2", "title2", "artist2", "album2", 2020, 2, "genre2", 200, 320, 22345, time.Now(), nil, "")

	mock.ExpectQuery(regexp.QuoteMeta("LEFT JOIN user_songs us ON s.id = us.song_id AND us.user_id = $1")).
		WithArgs(1).
		WillReturnRows(rows)

	songs, err := GetSongsByUserID(db, 1, map[string]string{}, "")
	assert.NoError(t, err)
	assert.Len(t, songs, 2)
	assert.Equal(t, 1, songs[0].ID)
	assert.True(t, songs[0].Rating.Valid)
	assert.Equal(t, 5, int(songs[0].Rating.Int64))
	// A song the user has not rated still appears (global catalog), rating NULL.
	assert.False(t, songs[1].Rating.Valid)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestUpdateSongGenre_NoOwnershipCheck asserts that updating a song's genre no
// longer requires the song to be in the requesting user's library. The old code
// ran a SELECT EXISTS(...) against user_songs first; the new code must not.
func TestUpdateSongGenre_NoOwnershipCheck(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	// No expectation for a SELECT EXISTS(...) ownership check. If the code still
	// performs it, sqlmock will fail with "call to Query was not expected".
	// The INSERT ... RETURNING id runs via QueryRow (a Query), not Exec.
	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO genres (name) VALUES ($1) ON CONFLICT (name) DO NOTHING RETURNING id")).
		WithArgs("House").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE songs SET genre_id = $1, manual_genre = $2 WHERE id = $3")).
		WithArgs(1, "House", 42).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = UpdateSongGenre(db, 42, "House")
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestGetAlbums_Global asserts albums are aggregated from the global catalog
// (no user filter).
func TestGetAlbums_Global(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	rows := sqlmock.NewRows([]string{"album", "artist", "song_count", "year"}).
		AddRow("Album1", "Artist1", 3, 2021)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT s.album, s.artist, COUNT(*) as song_count, MAX(s.year) as year")).
		WillReturnRows(rows)

	albums, err := GetAlbums(db)
	assert.NoError(t, err)
	assert.Len(t, albums, 1)
	assert.Equal(t, "Album1", albums[0].Name)
	assert.Equal(t, 3, albums[0].SongCount)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestGetSongsByUserID_RatingIsolation asserts that the LEFT JOIN is scoped to
// the requesting user: the query must bind the requesting userID as the first
// argument so that only that user's rating is joined. A different user's rating
// for the same song must NOT appear.
func TestGetSongsByUserID_RatingIsolation(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	// Simulate: user 42 requests the catalog. The mock returns a song where
	// user 42 has NOT rated it (rating NULL). If the join were unscoped or
	// bound a different user, the rating column would be non-NULL.
	rows := sqlmock.NewRows([]string{
		"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year",
		"genre_id", "genre", "duration", "bitrate", "file_size", "last_modified", "rating", "manual_genre",
	}).
		AddRow(10, "hash10", "path10", "Shared Song", "Artist", "Album", 2023, 0, "", 200, 320, 99999, time.Now(), nil, "")

	// The join predicate must carry the requesting user's ID (42) as $1.
	mock.ExpectQuery(regexp.QuoteMeta("LEFT JOIN user_songs us ON s.id = us.song_id AND us.user_id = $1")).
		WithArgs(42).
		WillReturnRows(rows)

	songs, err := GetSongsByUserID(db, 42, map[string]string{}, "")
	assert.NoError(t, err)
	assert.Len(t, songs, 1)
	// User 42 has not rated this song → rating must be NULL, not another user's.
	assert.False(t, songs[0].Rating.Valid, "rating must be NULL for a song the requesting user has not rated")
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestFindGenreByTrigramSearch_IndexBacked asserts the genre matcher filters
// with the pg_trgm `%` similarity operator, which the GIN index
// idx_genres_name_trgm (migration 0007, gin_trgm_ops) accelerates. A bare
// `similarity(name, $1) > 0.3` predicate would force a sequential scan over
// genres on every upload/import, so it must not be the filter.
// Given/When/Then: given a genre name, when searching, the query filters with
// `name % $1` and ranks by descending similarity; when nothing matches it
// returns ("", nil), not an error.
var trigramFilterPattern = `WHERE\s+name\s+%\s+\$1`

func TestFindGenreByTrigramSearch_IndexBacked(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(trigramFilterPattern).
		WithArgs("Deep House Mix").
		WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("Deep House"))

	got, err := FindGenreByTrigramSearch(db, "Deep House Mix")
	assert.NoError(t, err)
	assert.Equal(t, "Deep House", got)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestFindGenreByTrigramSearch_NoMatch asserts a no-match yields ("", nil).
func TestFindGenreByTrigramSearch_NoMatch(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(trigramFilterPattern).
		WithArgs("Zzzyzx").
		WillReturnError(sql.ErrNoRows)

	got, err := FindGenreByTrigramSearch(db, "Zzzyzx")
	assert.NoError(t, err)
	assert.Equal(t, "", got)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestGetAlbumSongs_Global asserts album songs come from the global catalog with
// a LEFT JOIN for the requesting user's rating (no hard user filter).
func TestGetAlbumSongs_Global(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	rows := sqlmock.NewRows([]string{
		"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year",
		"genre_id", "genre", "duration", "bitrate", "file_size", "last_modified", "rating", "manual_genre",
	}).
		AddRow(1, "hash1", "path1", "title1", "artist1", "album1", 2021, 1, "genre1", 180, 320, 12345, time.Now(), nil, "")

	mock.ExpectQuery(regexp.QuoteMeta("LEFT JOIN user_songs us ON s.id = us.song_id AND us.user_id = $1")).
		WithArgs(1, "album1", "artist1").
		WillReturnRows(rows)

	songs, err := GetAlbumSongs(db, 1, "album1", "artist1")
	assert.NoError(t, err)
	assert.Len(t, songs, 1)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestGetSongsByUserIDPaged_SearchFiltersBothQueries asserts a text search
// applies the q filter to BOTH the count query and the data query, with a
// real WHERE clause (not an ON-clause append) and bound pattern argument.
// Regression: the count query dropped the filter while still passing the
// pattern arg, so any search returned 500 "expected 1 arguments, got 2" and
// the UI showed "Your library is empty".
func TestGetSongsByUserIDPaged_SearchFiltersBothQueries(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`SELECT COUNT\(\*\).*LEFT JOIN user_songs us ON s\.id = us\.song_id AND us\.user_id = \$1.*WHERE .*s\.title ILIKE \$2.*s\.artist ILIKE \$2.*s\.album ILIKE \$2`).
		WithArgs(1, "%craig%").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	rows := sqlmock.NewRows([]string{
		"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year",
		"genre_id", "genre", "duration", "bitrate", "file_size", "last_modified", "rating", "manual_genre",
	}).AddRow(42, "hash", "path", "Craig", "Artist", "Album", 2020, 1, "House", 180, 320, 1234, time.Now(), nil, "")
	mock.ExpectQuery(`WHERE .*s\.title ILIKE \$2.*ORDER BY s\.title ASC LIMIT \$3 OFFSET \$4`).
		WithArgs(1, "%craig%", 100, 0).
		WillReturnRows(rows)

	songs, total, err := GetSongsByUserIDPaged(db, 1, map[string]string{"q": "craig"}, "title", "asc", 100, 0)
	assert.NoError(t, err)
	assert.Equal(t, 1, total)
	assert.Len(t, songs, 1)
	assert.Equal(t, 42, songs[0].ID)
	assert.NoError(t, mock.ExpectationsWereMet())
}
