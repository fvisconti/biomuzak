package subsonic

import (
	"context"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"go-postgres-example/pkg/config"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGetPlaylistJSONHasEntryKey: JSON clients (Tempo) read a playlist's
// tracks from the "entry" key, per the Subsonic response shape.
func TestGetPlaylistJSONHasEntryKey(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	now := time.Now()
	mock.ExpectQuery(regexp.QuoteMeta("LEFT JOIN users u")).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "name", "created_at", "updated_at", "sort_key", "owner_name"}).
			AddRow(1, 7, "Mix", now, now, "", "bob"))
	mock.ExpectQuery(`FROM songs s`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year", "genre_id", "genre", "duration", "bitrate", "file_size", "last_modified", "position", "added_at"}).
			AddRow(11, "fp", "songs/a.flac", "Track A", "Artist", "Album", 2020, 1, "Rock", 200, 128, 1000, now, 1, now))

	cfg := &config.Config{JWTSecret: "test-secret"}
	handler := NewHandler(db, cfg, nil)

	req := httptest.NewRequest("GET", "/getPlaylist.view?id=1&f=json", nil)
	req = req.WithContext(context.WithValue(req.Context(), userIDKey, 7))
	rr := httptest.NewRecorder()
	handler.GetPlaylist(rr, req)

	require.Equal(t, 200, rr.Code)
	assert.Contains(t, rr.Body.String(), `"entry":[`)
	assert.Contains(t, rr.Body.String(), `"title":"Track A"`)
	assert.NoError(t, mock.ExpectationsWereMet())
}
