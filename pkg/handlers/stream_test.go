package handlers_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/middleware"
	"go-postgres-example/pkg/storage"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
)

// withSongID sets the chi route context so chi.URLParam(r, "songID") resolves.
func withSongID(r *http.Request, songID string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("songID", songID)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

// fakeStreamStorage is a minimal storage.StorageService that returns a fixed
// byte stream for any object name.
type fakeStreamStorage struct{ data []byte }

func (f *fakeStreamStorage) UploadFile(ctx context.Context, objectName string, reader io.Reader, objectSize int64, contentType string) error {
	return nil
}
func (f *fakeStreamStorage) GetFileStream(ctx context.Context, objectName string) (storage.ReadSeekCloser, error) {
	return &bytesReadSeekCloser{r: bytes.NewReader(f.data)}, nil
}
func (f *fakeStreamStorage) GetPresignedURL(ctx context.Context, objectName string, expires time.Duration) (*url.URL, error) {
	return nil, nil
}
func (f *fakeStreamStorage) DeleteObject(ctx context.Context, objectName string) error { return nil }
func (f *fakeStreamStorage) TagObject(ctx context.Context, objectName string, tags map[string]string) error {
	return nil
}
func (f *fakeStreamStorage) Reference(_ context.Context, _ string) (string, bool, error) {
	return "", false, nil
}
func (f *fakeStreamStorage) GetObjectTags(ctx context.Context, objectName string) (map[string]string, error) {
	return nil, nil
}

type bytesReadSeekCloser struct{ r *bytes.Reader }

func (b *bytesReadSeekCloser) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *bytesReadSeekCloser) Seek(offset int64, whence int) (int64, error) {
	return b.r.Seek(offset, whence)
}
func (b *bytesReadSeekCloser) Close() error { return nil }

// TestStreamSongHandler_GlobalCatalog asserts that streaming a song is NOT
// scoped to the requesting user's library. The query must be the unscoped
// "SELECT file_path FROM songs WHERE id = $1" (no user_songs join). This is the
// E1 "no track is owned" change: any authenticated user can stream any track.
func TestStreamSongHandler_GlobalCatalog(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	// Unscoped lookup: no user_songs join, single arg (song id).
	mock.ExpectQuery(`SELECT file_path FROM songs WHERE id = \$1`).
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow("abc123.mp3"))

	cfg := &config.Config{JWTSecret: "default-secret"}
	h := handlers.NewStreamHandler(db, cfg, &fakeStreamStorage{data: []byte("ID3fakeaudio")})

	token, _ := auth.GenerateJWT(99, "default-secret")
	req, _ := http.NewRequest("GET", "/api/songs/7/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req = withSongID(req, "7")
	rr := httptest.NewRecorder()

	// Run through the auth middleware so the user ID is set in the context.
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.StreamSongHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestDownloadSongHandler_GlobalCatalog asserts that downloading a song is NOT
// scoped to the requesting user's library: GetSongByID selects by id alone.
func TestDownloadSongHandler_GlobalCatalog(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`FROM songs s\s+LEFT JOIN genres g ON s.genre_id = g.id\s+WHERE s.id = \$1`).
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year", "genre_id", "genre", "duration", "bitrate", "file_size", "last_modified"}).
			AddRow(7, "fp", "abc123.mp3", "Title", "Artist", "Album", 0, 0, "", 0, 0, 0, time.Now()))

	cfg := &config.Config{JWTSecret: "default-secret"}
	h := handlers.NewStreamHandler(db, cfg, &fakeStreamStorage{data: []byte("ID3fakeaudio")})

	token, _ := auth.GenerateJWT(99, "default-secret")
	req, _ := http.NewRequest("GET", "/api/songs/7/download", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req = withSongID(req, "7")
	rr := httptest.NewRecorder()

	// Run through the auth middleware so the user ID is set in the context.
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.DownloadSongHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// deadlineCapture records the per-connection write deadline a handler sets.
type deadlineCapture struct {
	*httptest.ResponseRecorder
	deadlineSet bool
	deadline    time.Time
}

func (d *deadlineCapture) SetWriteDeadline(t time.Time) error {
	d.deadlineSet = true
	d.deadline = t
	return nil
}

// TestStreamSongHandler_ClearsWriteDeadline: playback now streams at the
// listening rate, so the response write outlives the server-wide 10-minute
// WriteTimeout — a track longer than that would be cut off mid-audio. The
// media handlers must clear the per-connection write deadline (Slowloris
// remains mitigated by ReadHeaderTimeout/ReadTimeout at the server level).
func TestStreamSongHandler_ClearsWriteDeadline(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`SELECT file_path FROM songs WHERE id = \$1`).
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow("abc123.mp3"))

	cfg := &config.Config{JWTSecret: "default-secret"}
	h := handlers.NewStreamHandler(db, cfg, &fakeStreamStorage{data: []byte("ID3fakeaudio")})

	token, _ := auth.GenerateJWT(99, "default-secret")
	req, _ := http.NewRequest("GET", "/api/songs/7/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req = withSongID(req, "7")

	cap := &deadlineCapture{ResponseRecorder: httptest.NewRecorder()}
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.StreamSongHandler)).ServeHTTP(cap, req)

	assert.Equal(t, http.StatusOK, cap.Code)
	assert.True(t, cap.deadlineSet, "stream handler must set a write deadline")
	assert.True(t, cap.deadline.IsZero(), "stream write deadline must be cleared, not the 10m default")
}
