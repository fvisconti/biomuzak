package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"go-postgres-example/pkg/models"
)

// GetSongsByUserID retrieves the global song catalog with optional filtering and
// sorting. The catalog is shared: every song is visible to every user. The
// requesting user's rating is attached via a LEFT JOIN on user_songs (NULL when
// the user has not rated the song).
//
// Note: the name is historical (pre-E1 it returned only the user's songs).
// It now returns the full catalog; the userID parameter is used solely to
// scope the rating LEFT JOIN.
func GetSongsByUserID(db *sql.DB, userID int, filters map[string]string, sortBy string) ([]models.LibrarySong, error) {
	// Base query
	query := `
		SELECT
			s.id, s.fingerprint_hash, s.file_path, s.title, s.artist, s.album, s.year,
			s.genre_id, COALESCE(g.name, '') as genre, s.duration, s.bitrate, s.file_size, s.last_modified,
			us.rating, COALESCE(s.manual_genre, '') as manual_genre
		FROM songs s
		LEFT JOIN genres g ON s.genre_id = g.id
		LEFT JOIN user_songs us ON s.id = us.song_id AND us.user_id = $1
	`

	args := []interface{}{userID}
	argID := 2

	// Add filters to the query
	var clause string
	clause, args, _ = libraryWhereClause(filters, args, argID)
	query += clause

	// Add sorting to the query
	if sortBy != "" {
		// Whitelist the sortable columns to prevent SQL injection
		allowedSortBy := []string{"title", "artist", "album", "year", "duration", "rating", "last_modified"}
		for _, allowed := range allowedSortBy {
			if sortBy == allowed {
				query += fmt.Sprintf(" ORDER BY %s", sortBy)
				break
			}
		}
	}

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var songs []models.LibrarySong
	for rows.Next() {
		var song models.LibrarySong
		if err := rows.Scan(
			&song.ID, &song.FingerprintHash, &song.FilePath, &song.Title, &song.Artist, &song.Album, &song.Year,
			&song.GenreID, &song.Genre, &song.Duration, &song.Bitrate, &song.FileSize, &song.LastModified,
			&song.Rating, &song.ManualGenre,
		); err != nil {
			return nil, err
		}
		songs = append(songs, song)
	}

	return songs, nil
}

// libraryWhereClause builds the parameterized filter clause shared by the
// library list and count queries. Filter keys come from a fixed set in the
// handler, never from raw user input.
func libraryWhereClause(filters map[string]string, args []interface{}, argID int) (string, []interface{}, int) {
	var clause string
	for key, value := range filters {
		if value == "" {
			continue
		}
		switch key {
		case "q":
			clause += fmt.Sprintf(" AND (s.title ILIKE $%d OR s.artist ILIKE $%d OR s.album ILIKE $%d)", argID, argID, argID)
			value = "%" + value + "%"
		case "year":
			clause += fmt.Sprintf(" AND s.%s = $%d", key, argID)
		default:
			clause += fmt.Sprintf(" AND s.%s ILIKE $%d", key, argID)
			value = "%" + value + "%"
		}
		args = append(args, value)
		argID++
	}
	return clause, args, argID
}

// GetSongsByUserIDPaged returns one page of the library plus the total count
// of matching rows, for web clients that paginate server-side instead of
// loading the whole catalog.
func GetSongsByUserIDPaged(db *sql.DB, userID int, filters map[string]string, sortBy, sortDir string, limit, offset int) ([]models.LibrarySong, int, error) {
	base := `
		SELECT
			s.id, s.fingerprint_hash, s.file_path, s.title, s.artist, s.album, s.year,
			s.genre_id, COALESCE(g.name, '') as genre, s.duration, s.bitrate, s.file_size, s.last_modified,
			us.rating, COALESCE(s.manual_genre, '') as manual_genre
		FROM songs s
		LEFT JOIN genres g ON s.genre_id = g.id
		LEFT JOIN user_songs us ON s.id = us.song_id AND us.user_id = $1
	`
	where, args, _ := libraryWhereClause(filters, []interface{}{userID}, 2)

	var total int
	if err := db.QueryRow("SELECT COUNT(*)"+base[strings.Index(base, "FROM songs"):], args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	// Deterministic order: the whitelist keeps sort columns injection-free,
	// and the fallback id order makes pagination stable.
	orderBy := "s.id"
	for _, allowed := range []string{"title", "artist", "album", "year", "duration", "rating", "last_modified"} {
		if sortBy == allowed {
			orderBy = "s." + allowed
			break
		}
	}
	dirLiteral, ok := map[string]string{"asc": "ASC", "desc": "DESC"}[sortDir]
	if !ok {
		dirLiteral = "ASC"
	}
	orderBy += " " + dirLiteral
	query := base + where + " ORDER BY " + orderBy + fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	args = append(args, limit, offset)

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var songs []models.LibrarySong
	for rows.Next() {
		var song models.LibrarySong
		if err := rows.Scan(
			&song.ID, &song.FingerprintHash, &song.FilePath, &song.Title, &song.Artist, &song.Album, &song.Year,
			&song.GenreID, &song.Genre, &song.Duration, &song.Bitrate, &song.FileSize, &song.LastModified,
			&song.Rating, &song.ManualGenre,
		); err != nil {
			return nil, 0, err
		}
		songs = append(songs, song)
	}
	return songs, total, rows.Err()
}

// RateSong inserts or updates a user's rating for a song
func RateSong(db *sql.DB, userID int, songID int, rating int) error {
	query := `
		INSERT INTO user_songs (user_id, song_id, rating)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, song_id)
		DO UPDATE SET rating = $3
	`
	_, err := db.Exec(query, userID, songID, rating)
	return err
}

// AddUserSong links a song to a user in the library
func AddUserSong(db *sql.DB, userID int, songID int) error {
	// Insert with NULL rating if not exists
	query := `
		INSERT INTO user_songs (user_id, song_id, rating)
		VALUES ($1, $2, NULL)
		ON CONFLICT (user_id, song_id) DO NOTHING
	`
	_, err := db.Exec(query, userID, songID)
	return err
}

// DeleteUserSong removes a song from the user's library
func DeleteUserSong(db *sql.DB, userID int, songID int) error {
	query := `DELETE FROM user_songs WHERE user_id = $1 AND song_id = $2`
	_, err := db.Exec(query, userID, songID)
	return err
}

// UpdateSongGenre updates the genre of a song. The catalog is shared, so any
// authenticated user may update any song's genre; there is no ownership check.
func UpdateSongGenre(db *sql.DB, songID int, genreName string) error {
	// Find or create genre atomically to avoid a check-then-insert race.
	var genreID int
	err := db.QueryRow(`INSERT INTO genres (name) VALUES ($1) ON CONFLICT (name) DO NOTHING RETURNING id`, genreName).Scan(&genreID)
	if err == sql.ErrNoRows {
		// A concurrent insert won the race; fetch the existing row.
		err = db.QueryRow(`SELECT id FROM genres WHERE name = $1`, genreName).Scan(&genreID)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	// Update song's genre and the manual badge override together.
	query := `UPDATE songs SET genre_id = $1, manual_genre = $2 WHERE id = $3`
	_, err = db.Exec(query, genreID, genreName, songID)
	return err
}

// GetAllArtists retrieves all distinct artists from the songs table.
// The dedicated artists/albums tables are not part of the schema, so we
// aggregate from songs to keep search functional.
func GetAllArtists(db *sql.DB) ([]*models.Artist, error) {
	rows, err := db.Query("SELECT DISTINCT artist FROM songs WHERE artist IS NOT NULL AND artist != '' ORDER BY artist")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var artists []*models.Artist
	for rows.Next() {
		var artist models.Artist
		if err := rows.Scan(&artist.Name); err != nil {
			return nil, err
		}
		artists = append(artists, &artist)
	}

	return artists, nil
}

// Search performs a search for artists, albums, and songs by aggregating
// from the songs table (the dedicated artists/albums tables do not exist).
func Search(db *sql.DB, query string) ([]*models.Artist, []*models.Album, []*models.Song, error) {
	pattern := "%" + query + "%"

	// Search artists (distinct artist names)
	artistRows, err := db.Query("SELECT DISTINCT artist FROM songs WHERE artist IS NOT NULL AND artist != '' AND artist ILIKE $1 ORDER BY artist", pattern)
	if err != nil {
		return nil, nil, nil, err
	}
	defer artistRows.Close()

	var artists []*models.Artist
	for artistRows.Next() {
		var artist models.Artist
		if err := artistRows.Scan(&artist.Name); err != nil {
			return nil, nil, nil, err
		}
		artists = append(artists, &artist)
	}

	// Search albums (distinct album/artist pairs)
	albumRows, err := db.Query("SELECT DISTINCT album, artist FROM songs WHERE album IS NOT NULL AND album != '' AND album ILIKE $1 ORDER BY album", pattern)
	if err != nil {
		return nil, nil, nil, err
	}
	defer albumRows.Close()

	var albums []*models.Album
	for albumRows.Next() {
		var album models.Album
		if err := albumRows.Scan(&album.Name, &album.Artist); err != nil {
			return nil, nil, nil, err
		}
		albums = append(albums, &album)
	}

	// Search songs (full fields so the Subsonic Song model can be enriched).
	songRows, err := db.Query(
		`SELECT s.id, s.title, s.artist, s.album, s.year,
		        COALESCE(g.name, ''), s.duration, s.bitrate, s.file_size, s.last_modified
		 FROM songs s
		 LEFT JOIN genres g ON s.genre_id = g.id
		 WHERE s.title ILIKE $1
		 ORDER BY s.title
		 LIMIT 100`, pattern)
	if err != nil {
		return nil, nil, nil, err
	}
	defer songRows.Close()

	var songs []*models.Song
	for songRows.Next() {
		song, err := scanFullSong(songRows)
		if err != nil {
			return nil, nil, nil, err
		}
		songs = append(songs, song)
	}

	return artists, albums, songs, nil
}

// GetSongFilePath retrieves the file path for a song by its ID.
// A context error (cancelled backfill job) is returned unwrapped so callers
// can distinguish it from "not found".
func GetSongFilePath(ctx context.Context, db *sql.DB, songID int) (string, error) {
	var filePath string
	err := db.QueryRowContext(ctx, "SELECT file_path FROM songs WHERE id = $1", songID).Scan(&filePath)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", fmt.Errorf("song with ID %d not found", songID)
		}
		return "", err
	}
	return filePath, nil
}

// GetSongByID retrieves song details by its ID
func GetSongByID(db *sql.DB, songID int) (*models.Song, error) {
	var song models.Song
	query := `SELECT
			s.id, s.fingerprint_hash, s.file_path, s.title, s.artist, s.album, s.year,
			s.genre_id, COALESCE(g.name, '') as genre, s.duration, s.bitrate, s.file_size, s.last_modified
		FROM songs s
		LEFT JOIN genres g ON s.genre_id = g.id
		WHERE s.id = $1`
	err := db.QueryRow(query, songID).Scan(
		&song.ID, &song.FingerprintHash, &song.FilePath, &song.Title, &song.Artist, &song.Album, &song.Year,
		&song.GenreID, &song.Genre, &song.Duration, &song.Bitrate, &song.FileSize, &song.LastModified)
	if err != nil {
		return nil, err
	}
	return &song, nil
}

// GetSongsByIDs retrieves multiple songs in a single query (batched, avoids
// N+1). Returns a map keyed by song ID. Songs not found are simply absent
// from the map.
func GetSongsByIDs(db *sql.DB, songIDs []int) (map[int]*models.Song, error) {
	if len(songIDs) == 0 {
		return make(map[int]*models.Song), nil
	}
	// One placeholder per id, values always bound ($1, $2, ...): database/sql
	// cannot convert a Go slice into a single driver parameter, so ANY($1)
	// would fail at argument conversion before the driver ever sees it.
	placeholders := make([]string, len(songIDs))
	args := make([]any, len(songIDs))
	for i, id := range songIDs {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}
	query := `
		SELECT s.id, s.title, s.artist, s.album, s.year,
		       COALESCE(g.name, '') as genre, s.file_path
		FROM songs s
		LEFT JOIN genres g ON s.genre_id = g.id
		WHERE s.id IN (` + strings.Join(placeholders, ", ") + `)`
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("batch song lookup: %w", err)
	}
	defer rows.Close()

	songs := make(map[int]*models.Song, len(songIDs))
	for rows.Next() {
		var s models.Song
		if err := rows.Scan(&s.ID, &s.Title, &s.Artist, &s.Album, &s.Year, &s.Genre, &s.FilePath); err != nil {
			return nil, fmt.Errorf("scan batch song: %w", err)
		}
		songs[s.ID] = &s
	}
	return songs, rows.Err()
}

// FindGenreByTrigramSearch finds the closest matching genre using trigram
// similarity. The `%` operator (index-backed by the gin_trgm_ops index
// idx_genres_name_trgm, migration 0007) does the filtering; its threshold is
// the pg_trgm.similarity_threshold GUC (default 0.3, inclusive — the old
// hardcoded predicate was strict `> 0.3`). Ranking stays an explicit
// similarity() sort.
func FindGenreByTrigramSearch(db *sql.DB, genreName string) (string, error) {
	var bestMatch string
	query := `
		SELECT name FROM genres WHERE name % $1
		ORDER BY similarity(name, $1) DESC
		LIMIT 1
	`
	err := db.QueryRow(query, genreName).Scan(&bestMatch)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil // No good match found
		}
		return "", err
	}
	return bestMatch, nil
}

// GetAlbums retrieves a list of unique albums from the global catalog.
func GetAlbums(db *sql.DB) ([]models.VirtualAlbum, error) {
	query := `
		SELECT s.album, s.artist, COUNT(*) as song_count, MAX(s.year) as year
		FROM songs s
		WHERE s.album IS NOT NULL AND s.album != ''
		GROUP BY s.album, s.artist
		ORDER BY s.album
	`
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var albums []models.VirtualAlbum
	for rows.Next() {
		var album models.VirtualAlbum
		var year sql.NullInt64
		if err := rows.Scan(&album.Name, &album.Artist, &album.SongCount, &year); err != nil {
			return nil, err
		}
		if year.Valid {
			album.Year = int(year.Int64)
		}
		albums = append(albums, album)
	}
	return albums, nil
}

// GetAlbumSongs retrieves songs for a specific album and artist from the global
// catalog. The requesting user's rating is attached via a LEFT JOIN (NULL when
// the user has not rated the song). The userID parameter is used solely for the
// rating join, not for filtering which songs are returned.
func GetAlbumSongs(db *sql.DB, userID int, albumName string, artistName string) ([]models.LibrarySong, error) {
	query := `
		SELECT
			s.id, s.fingerprint_hash, s.file_path, s.title, s.artist, s.album, s.year,
			s.genre_id, COALESCE(g.name, '') as genre, s.duration, s.bitrate, s.file_size, s.last_modified,
			us.rating, COALESCE(s.manual_genre, '') as manual_genre
		FROM songs s
		LEFT JOIN genres g ON s.genre_id = g.id
		LEFT JOIN user_songs us ON s.id = us.song_id AND us.user_id = $1
		WHERE s.album = $2 AND ($3 = '' OR s.artist = $3)
		ORDER BY s.title
	`

	rows, err := db.Query(query, userID, albumName, artistName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var songs []models.LibrarySong
	for rows.Next() {
		var song models.LibrarySong
		if err := rows.Scan(
			&song.ID, &song.FingerprintHash, &song.FilePath, &song.Title, &song.Artist, &song.Album, &song.Year,
			&song.GenreID, &song.Genre, &song.Duration, &song.Bitrate, &song.FileSize, &song.LastModified,
			&song.Rating, &song.ManualGenre,
		); err != nil {
			return nil, err
		}
		songs = append(songs, song)
	}
	return songs, nil
}
