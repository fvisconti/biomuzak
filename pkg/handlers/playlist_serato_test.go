// Tests for the Serato .crate export endpoint.
//
// Objective: GET /api/playlists/{id}/export/serato?base=<path> serves the
// playlist as a Serato portable crate file: tracks are remapped to the
// drive base path, in the playlist's persisted order, with a sanitized
// crate filename.
//
// Given/When/Then: Given an authenticated user and a playlist with songs,
// When the export is requested with base=/Volumes/toblerone/Playlists, Then
// the body is the exact Serato crate binary for the remapped paths and the
// Content-Disposition names the playlist. When the base is missing or
// relative, Then 400. When the playlist is unknown, Then 404. Without a
// token, Then 401.
//
// Edge cases: playlist name that is unsafe as a crate filename, empty
// playlist (header-only crate), relative base path.

package handlers_test

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/middleware"
	"go-postgres-example/pkg/serato"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
)

// mustToken builds a valid JWT for user 1 (the test principal).
func mustToken(t *testing.T) string {
	t.Helper()
	token, err := auth.GenerateJWT(1, "default-secret")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	return token
}

// expectExportPlaylistRead mocks the playlist read (global) with an explicit
// name and sort key, as the export handler issues it.
func expectExportPlaylistRead(mock sqlmock.Sqlmock, name, sortKey string) {
	mock.ExpectQuery(regexp.QuoteMeta("LEFT JOIN users u")).
		WithArgs(2).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "name", "created_at", "updated_at", "sort_key", "owner_name"}).
			AddRow(2, 1, name, time.Now(), time.Now(), sortKey, "alice"))
}

// expectExportSongs mocks the narrow file-path read the export issues
// (only s.file_path — not the full 15-column song rows).
func expectExportSongs(mock sqlmock.Sqlmock, filePaths ...string) {
	rows := sqlmock.NewRows([]string{"file_path"})
	for _, fp := range filePaths {
		rows.AddRow(fp)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT s.file_path")).
		WithArgs(2).
		WillReturnRows(rows)
}

func newSeratoExportHandler(t *testing.T) (*handlers.PlaylistHandler, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil), mock
}

func serveSeratoExport(t *testing.T, h *handlers.PlaylistHandler, target, token string) *httptest.ResponseRecorder {
	t.Helper()
	req, err := http.NewRequest("GET", target, nil)
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req = playlistIDRequest(req, "2")
	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.ExportSeratoCrateHandler)).ServeHTTP(rr, req)
	return rr
}

func TestExportSeratoCrate_OK(t *testing.T) {
	h, mock := newSeratoExportHandler(t)
	expectExportPlaylistRead(mock, "Party Mix", "added_at")
	expectExportSongs(mock, "house/SONGX.flac", "deepHouse/Cherry.flac")

	rr := serveSeratoExport(t, h, "/api/playlists/2/export/serato?base=/Volumes/toblerone/Playlists",
		mustToken(t))

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "application/octet-stream", rr.Header().Get("Content-Type"))
	assert.Equal(t, `attachment; filename="Party Mix.crate"`, rr.Header().Get("Content-Disposition"))
	want := serato.Crate{Tracks: []string{
		"Playlists/house/SONGX.flac",
		"Playlists/deepHouse/Cherry.flac",
	}}.Encode()
	assert.Equal(t, want, rr.Body.Bytes())
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestExportSeratoCrate_NameSanitized(t *testing.T) {
	h, mock := newSeratoExportHandler(t)
	expectExportPlaylistRead(mock, `Party "Bangers" / 2024`, "added_at")
	expectExportSongs(mock, "house/SONGX.flac")

	rr := serveSeratoExport(t, h, "/api/playlists/2/export/serato?base=/Volumes/toblerone/Playlists",
		mustToken(t))

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, `attachment; filename="Party -Bangers- - 2024.crate"`, rr.Header().Get("Content-Disposition"))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestExportSeratoCrate_EmptyPlaylist(t *testing.T) {
	h, mock := newSeratoExportHandler(t)
	expectExportPlaylistRead(mock, "Empty", "added_at")
	expectExportSongs(mock)

	rr := serveSeratoExport(t, h, "/api/playlists/2/export/serato?base=/Volumes/toblerone",
		mustToken(t))

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, serato.Crate{}.Encode(), rr.Body.Bytes())
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestExportSeratoCrate_MissingBase(t *testing.T) {
	h, _ := newSeratoExportHandler(t)

	rr := serveSeratoExport(t, h, "/api/playlists/2/export/serato", mustToken(t))

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestExportSeratoCrate_RelativeBase(t *testing.T) {
	h, _ := newSeratoExportHandler(t)

	rr := serveSeratoExport(t, h, "/api/playlists/2/export/serato?base=toblerone/Playlists", mustToken(t))

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestExportSeratoCrate_NotFound(t *testing.T) {
	h, mock := newSeratoExportHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta("LEFT JOIN users u")).
		WithArgs(2).
		WillReturnError(sql.ErrNoRows)

	rr := serveSeratoExport(t, h, "/api/playlists/2/export/serato?base=/Volumes/toblerone/Playlists",
		mustToken(t))

	assert.Equal(t, http.StatusNotFound, rr.Code)
}

func TestExportSeratoCrate_Unauthenticated(t *testing.T) {
	h, _ := newSeratoExportHandler(t)

	rr := serveSeratoExport(t, h, "/api/playlists/2/export/serato?base=/Volumes/toblerone/Playlists", "")

	assert.Equal(t, http.StatusUnauthorized, rr.Code)
}
