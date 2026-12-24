package handlers_test

// Test for GET /api/playlists/{playlistID}/download: audio entries in the
// playlist zip are stored (not deflated) so already-compressed audio does
// not burn CPU for ~0% size gain.

import (
	"archive/zip"
	"bytes"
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

func TestDownloadPlaylistHandler_StoresAudioEntries(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	expectExportPlaylistRead(mock, "Mix", "added_at")
	cols := []string{"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year",
		"genre_id", "genre", "duration", "bitrate", "file_size", "last_modified", "position", "added_at"}
	mock.ExpectQuery(regexp.QuoteMeta("JOIN playlist_songs ps")).
		WithArgs(2).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(
			1, "hash", "house/a.flac", "Title", "Artist", "Album",
			2020, 0, "House", 255, 1411, 1000, time.Now(), 1, time.Now()))

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"},
		&fakeStreamStorage{data: []byte("AUDIO")})

	req := playlistIDRequest(
		playlistDetailRequest(t, "GET", "/api/playlists/2/download", ""), "2")
	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.DownloadPlaylistHandler)).ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	zr, err := zip.NewReader(bytes.NewReader(rr.Body.Bytes()), int64(rr.Body.Len()))
	require.NoError(t, err)
	require.Len(t, zr.File, 1)
	assert.Equal(t, "Artist - Title.flac", zr.File[0].Name)
	assert.Equal(t, zip.Store, zr.File[0].Method)
	assert.NoError(t, mock.ExpectationsWereMet())
}
