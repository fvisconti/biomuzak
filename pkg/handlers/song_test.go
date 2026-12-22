package handlers_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/middleware"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
)

// embedding768 is the pgvector text form of a valid 768-dim embedding (the
// repo-wide contract enforced by db.SaveSongEmbedding / db.FindSimilarSongs).
var embedding768 = "[" + strings.TrimSuffix(strings.Repeat("0.1,", 768), ",") + "]"

// TestGetSimilarSongsHandler_UsesConfiguredLimit asserts the similar-songs
// endpoint returns the number of tracks configured via SIMILAR_SONGS_LIMIT
// (default 3), not a hardcoded value. The LIMIT is the third query arg.
func TestGetSimilarSongsHandler_UsesConfiguredLimit(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	// 1. Embedding lookup.
	mock.ExpectQuery(`SELECT embedding::text FROM song_embeddings WHERE song_id = \$1`).
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"embedding"}).AddRow(embedding768))

	// 2. Similar songs: the LIMIT ($3) must be the configured value (3).
	mock.ExpectQuery(`ORDER BY se.embedding <=> \$1`).
		WithArgs(embedding768, 7, 3).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year",
			"genre_id", "genre", "duration", "bitrate", "file_size", "last_modified", "similarity",
		}).AddRow(8, "h", "p", "T", "A", "Al", 2020, sql.NullInt64{}, "", 100, 320, int64(1), time.Now(), 0.9))

	cfg := &config.Config{JWTSecret: "default-secret", SimilarSongsLimit: 3}
	h := handlers.NewSongHandler(db, cfg, nil)

	req, _ := http.NewRequest("GET", "/api/songs/7/similar", nil)
	req = withSongID(req, "7")
	token, _ := auth.GenerateJWT(1, "default-secret")
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(http.HandlerFunc(h.GetSimilarSongsHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// neverDeleteStorage flags any DeleteObject call: song audio files must
// never be deleted physically, not even when an admin purges the catalog row.
type neverDeleteStorage struct {
	fakeStreamStorage
	deleted bool
}

func (s *neverDeleteStorage) DeleteObject(context.Context, string) error {
	s.deleted = true
	return errors.New("storage deletion must never be called for a song")
}

// TestDeleteSongHandler_NeverDeletesStorageObject asserts the admin catalog
// purge deletes only the DB row and never calls Storage.DeleteObject.
func TestDeleteSongHandler_NeverDeletesStorageObject(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM songs WHERE id = $1")).
		WithArgs(7).
		WillReturnResult(sqlmock.NewResult(0, 1))

	st := &neverDeleteStorage{}
	h := handlers.NewSongHandler(db, &config.Config{JWTSecret: "default-secret"}, st)

	req := withSongID(httptest.NewRequest("DELETE", "/api/admin/songs/7", nil), "7")
	rr := httptest.NewRecorder()
	h.DeleteSongHandler(rr, req)

	assert.Equal(t, http.StatusNoContent, rr.Code)
	assert.False(t, st.deleted, "DeleteObject must never be called for a song")
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestDeleteSongHandler_NotFound asserts an unknown song id is a 404.
func TestDeleteSongHandler_NotFound(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM songs WHERE id = $1")).
		WithArgs(404).
		WillReturnResult(sqlmock.NewResult(0, 0))

	st := &neverDeleteStorage{}
	h := handlers.NewSongHandler(db, &config.Config{JWTSecret: "default-secret"}, st)

	req := withSongID(httptest.NewRequest("DELETE", "/api/admin/songs/404", nil), "404")
	rr := httptest.NewRecorder()
	h.DeleteSongHandler(rr, req)

	assert.Equal(t, http.StatusNotFound, rr.Code)
	assert.False(t, st.deleted)
	assert.NoError(t, mock.ExpectationsWereMet())
}
