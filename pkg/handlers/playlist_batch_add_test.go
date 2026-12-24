package handlers_test

// Tests for the batch add-to-playlist endpoint
// (POST /api/playlists/{playlistID}/songs/batch).
//
// Objective: add N selected songs to an owned playlist in one request with a
// single database round trip, preserving selection order, deduping
// duplicates, skipping songs already present (they keep their position and
// added_at), and enforcing the same ownership guard as single-song adding.
//
// Given/When/Then: Given a JWT for the owning user, When songs are added in
// batch, Then one SQL statement inserts only the missing ones after the
// current max position and reports added vs skipped from RowsAffected;
// When every selected song is already in the playlist, Then nothing is
// inserted; When the body is empty or has a non-positive id, Then 400 with
// no DB work; When the caller does not own the playlist, Then 404.

import (
	"database/sql/driver"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/middleware"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// expectBatchAdd mocks the single-statement batch insert. It returns the
// given number of inserted rows (RowsAffected); the skipped count is derived
// by the handler from the selection size minus affected rows.
func expectBatchAdd(mock sqlmock.Sqlmock, inserted int, args ...driver.Value) {
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO playlist_songs (playlist_id, song_id, position, added_at)")).
		WithArgs(args...).
		WillReturnResult(sqlmock.NewResult(0, int64(inserted)))
}

func decodeBatchResponse(t *testing.T, rr *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	return body
}

func TestAddSongsToPlaylist_OK(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	expectPlaylistOwnership(mock)
	expectBatchAdd(mock, 2, 2, 5, 6)

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistIDRequest(
		playlistDetailRequest(t, "POST", "/api/playlists/2/songs/batch", `{"song_ids":[5,6]}`), "2")
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.AddSongsToPlaylistHandler)).ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	body := decodeBatchResponse(t, rr)
	assert.EqualValues(t, 2, body["added"])
	assert.EqualValues(t, 0, body["skipped"])
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestAddSongsToPlaylist_SkipsAlreadyPresent asserts a song already in the
// playlist counts as skipped (the DB's ON CONFLICT/NOT EXISTS leaves it
// untouched, so RowsAffected is smaller than the selection).
func TestAddSongsToPlaylist_SkipsAlreadyPresent(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	expectPlaylistOwnership(mock)
	expectBatchAdd(mock, 1, 2, 5, 6)

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistIDRequest(
		playlistDetailRequest(t, "POST", "/api/playlists/2/songs/batch", `{"song_ids":[5,6]}`), "2")
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.AddSongsToPlaylistHandler)).ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	body := decodeBatchResponse(t, rr)
	assert.EqualValues(t, 1, body["added"])
	assert.EqualValues(t, 1, body["skipped"])
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestAddSongsToPlaylist_AllAlreadyPresent asserts a selection already fully
// contained in the playlist writes nothing and reports skipped.
func TestAddSongsToPlaylist_AllAlreadyPresent(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	expectPlaylistOwnership(mock)
	expectBatchAdd(mock, 0, 2, 5, 6)

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistIDRequest(
		playlistDetailRequest(t, "POST", "/api/playlists/2/songs/batch", `{"song_ids":[5,6]}`), "2")
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.AddSongsToPlaylistHandler)).ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	body := decodeBatchResponse(t, rr)
	assert.EqualValues(t, 0, body["added"])
	assert.EqualValues(t, 2, body["skipped"])
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestAddSongsToPlaylist_DedupesKeepsOrder asserts repeated ids in the
// selection collapse to one insert at their first position.
func TestAddSongsToPlaylist_DedupesKeepsOrder(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	expectPlaylistOwnership(mock)
	expectBatchAdd(mock, 2, 2, 5, 6)

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistIDRequest(
		playlistDetailRequest(t, "POST", "/api/playlists/2/songs/batch", `{"song_ids":[5,5,6,5]}`), "2")
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.AddSongsToPlaylistHandler)).ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	body := decodeBatchResponse(t, rr)
	assert.EqualValues(t, 2, body["added"])
	assert.EqualValues(t, 0, body["skipped"])
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestAddSongsToPlaylist_EmptySelection: nothing selected is a 400 before
// any database access.
func TestAddSongsToPlaylist_EmptySelection(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistIDRequest(
		playlistDetailRequest(t, "POST", "/api/playlists/2/songs/batch", `{"song_ids":[]}`), "2")
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.AddSongsToPlaylistHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestAddSongsToPlaylist_InvalidSongID: a non-positive id is rejected
// before any database access.
func TestAddSongsToPlaylist_InvalidSongID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistIDRequest(
		playlistDetailRequest(t, "POST", "/api/playlists/2/songs/batch", `{"song_ids":[5,-1]}`), "2")
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.AddSongsToPlaylistHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestAddSongsToPlaylist_NonOwner: the ownership guard rejects a playlist
// owned by someone else with 404.
func TestAddSongsToPlaylist_NonOwner(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT id, user_id, name, created_at, updated_at, sort_key FROM playlists WHERE id = $1 AND user_id = $2")).
		WithArgs(2, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "name", "created_at", "updated_at", "sort_key"}))

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistIDRequest(
		playlistDetailRequest(t, "POST", "/api/playlists/2/songs/batch", `{"song_ids":[5]}`), "2")
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.AddSongsToPlaylistHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusNotFound, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestAddSongsToPlaylist_DBError: a failed insert answers 500 with a
// sanitized message.
func TestAddSongsToPlaylist_DBError(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	expectPlaylistOwnership(mock)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO playlist_songs (playlist_id, song_id, position, added_at)")).
		WithArgs(2, 5, 6).
		WillReturnError(assert.AnError)

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistIDRequest(
		playlistDetailRequest(t, "POST", "/api/playlists/2/songs/batch", `{"song_ids":[5,6]}`), "2")
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.AddSongsToPlaylistHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusInternalServerError, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}
