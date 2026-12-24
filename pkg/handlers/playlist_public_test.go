package handlers_test

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/middleware"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var globalListColumns = []string{
	"id", "user_id", "name", "created_at", "updated_at", "sort_key", "song_count", "owner_name",
}

// TestGetUserPlaylistsHandler_ListsEveryUsersPlaylistsWithOwner: collections
// are globally discoverable (household policy); each playlist carries its
// owner's name so the UI can label them.
func TestGetUserPlaylistsHandler_ListsEveryUsersPlaylistsWithOwner(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta("LEFT JOIN users u")).
		WillReturnRows(sqlmock.NewRows(globalListColumns).
			AddRow(1, 1, "Mine", time.Now(), time.Now(), "", 2, "alice").
			AddRow(2, 2, "Theirs", time.Now(), time.Now(), "", 5, "bob"))

	h := handlers.NewPlaylistHandler(db, &config.Config{}, nil)
	req := playlistDetailRequest(t, "GET", "/api/playlists", "")
	rr := httptest.NewRecorder()
	h.GetUserPlaylistsHandler(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), `"name":"Mine"`)
	assert.Contains(t, rr.Body.String(), `"name":"Theirs"`)
	assert.Contains(t, rr.Body.String(), `"owner_name":"bob"`)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestGetPlaylistHandler_AllowsCrossUserRead: any authenticated user may open
// any playlist; ownership gates mutations, not discovery.
func TestGetPlaylistHandler_AllowsCrossUserRead(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta("LEFT JOIN users u")).
		WillReturnRows(sqlmock.NewRows(append(globalListColumns[:6], "owner_name")).
			AddRow(2, 2, "Theirs", time.Now(), time.Now(), "", "bob"))
	mock.ExpectQuery(`JOIN playlist_songs ps`).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year",
			"genre_id", "genre", "duration", "bitrate", "file_size", "last_modified", "position", "added_at"}))

	h := handlers.NewPlaylistHandler(db, &config.Config{}, nil)
	req := playlistIDRequest(playlistDetailRequest(t, "GET", "/api/playlists/2", ""), "2")
	rr := httptest.NewRecorder()
	h.GetPlaylistHandler(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), `"name":"Theirs"`)
	assert.Contains(t, rr.Body.String(), `"owner_name":"bob"`)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestAddSongToPlaylist_NonOwnerDenied: ownership survives the switch to
// global discovery — a non-owner mutation is refused.
func TestAddSongToPlaylist_NonOwnerDenied(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(`FROM playlists`).
		WithArgs(2, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "name", "created_at", "updated_at", "sort_key"}))

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistIDRequest(playlistDetailRequest(t, "POST", "/api/playlists/2/songs", `{"song_id":5}`), "2")
	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.AddSongToPlaylistHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusNotFound, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}
