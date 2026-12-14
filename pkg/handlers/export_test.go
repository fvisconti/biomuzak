package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/router"
	"go-postgres-example/pkg/storage"
	"go-postgres-example/pkg/subsonic"
)

// mockExportStorage serves in-memory files for the export path.
type mockExportStorage struct {
	files map[string][]byte
}

func (m *mockExportStorage) UploadFile(ctx context.Context, objectName string, reader io.Reader, objectSize int64, contentType string) error {
	return nil
}
func (m *mockExportStorage) GetFileStream(ctx context.Context, objectName string) (storage.ReadSeekCloser, error) {
	b, ok := m.files[objectName]
	if !ok {
		return nil, os.ErrNotExist
	}
	return &bytesReadSeekCloser{r: bytes.NewReader(b)}, nil
}
func (m *mockExportStorage) GetPresignedURL(ctx context.Context, objectName string, expires time.Duration) (*url.URL, error) {
	return nil, nil
}
func (m *mockExportStorage) DeleteObject(ctx context.Context, objectName string) error { return nil }
func (m *mockExportStorage) TagObject(ctx context.Context, objectName string, tags map[string]string) error {
	return nil
}
func (m *mockExportStorage) Reference(_ context.Context, _ string) (string, bool, error) {
	return "", false, nil
}
func (m *mockExportStorage) GetObjectTags(ctx context.Context, objectName string) (map[string]string, error) {
	return nil, nil
}

// TestExportJobSurvivesRequestContext verifies that an export job runs to
// completion after the originating HTTP request (and its context) is gone.
// This guards against the job being tied to r.Context(), which is cancelled
// the moment the handler returns.
func TestExportJobSurvivesRequestContext(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	exportPath := t.TempDir()

	// GetConfig: return a config with an absolute export path.
	cfgJSON := `{"quality":"high","concurrency":1,"delay_min_sec":0,"delay_max_sec":0,"singles_filter":"include","videos_filter":"none","atmos_filter":"none","export_path":"` + exportPath + `","export_template":"{artist}/{album}/{title}","export_embed_tags":false}`
	mock.ExpectQuery(`SELECT config FROM tidal_credentials WHERE user_id = \$1`).
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"config"}).AddRow(cfgJSON))

	// db.GetSongsByIDs resolves the requested songs in one batched query.
	mock.ExpectQuery(`SELECT s\.id, s\.title, s\.artist, s\.album, s\.year`).
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "artist", "album", "year", "genre", "file_path"}).
			AddRow(1, "T", "A", "Al", 0, "", "hash1.flac"))

	ms := &mockExportStorage{files: map[string][]byte{"hash1.flac": []byte("fLaCdummy")}}

	cfg := &config.Config{JWTSecret: "test-secret"}
	authHandler := handlers.NewAuthHandler(db, cfg, nil)
	uploadHandler := handlers.NewUploadHandler(db, cfg, nil)
	libraryHandler := handlers.NewLibraryHandler(db, cfg, nil)
	playlistHandler := handlers.NewPlaylistHandler(db, cfg, nil)
	songHandler := handlers.NewSongHandler(db, cfg, nil)
	streamHandler := handlers.NewStreamHandler(db, cfg, nil)
	subsonicHandler := subsonic.NewHandler(db, cfg, nil)
	exportHandler := handlers.NewExportHandler(db, cfg, ms, 1)

	r := router.New(authHandler, uploadHandler, libraryHandler, playlistHandler, songHandler, streamHandler, subsonicHandler, nil, exportHandler, nil, nil, nil, nil, "")

	token, _ := auth.GenerateJWT(1, "test-secret")

	// Start the export. Use a cancellable context so we can simulate the
	// production behavior where the request context is cancelled the moment
	// the handler returns.
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "POST", "/api/export", bytes.NewBufferString(`{"song_ids":[1]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	// Simulate the server cancelling the request context after the response
	// is written. In production this happens automatically; in httptest it
	// does not, so we do it explicitly to prove the job outlives the request.
	cancel()

	require.Equal(t, http.StatusAccepted, rec.Code, "start body: %s", rec.Body.String())

	var startResp map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &startResp))
	jobID := startResp["jobId"]
	require.NotEmpty(t, jobID)

	// The request (and its context) is now finished. Poll until the job
	// completes. If the job were tied to r.Context() it would abort here.
	deadline := time.Now().Add(5 * time.Second)
	var snap map[string]any
	for time.Now().Before(deadline) {
		statusReq, _ := http.NewRequest("GET", "/api/export/status?jobId="+jobID, nil)
		statusReq.Header.Set("Authorization", "Bearer "+token)
		statusRec := httptest.NewRecorder()
		r.ServeHTTP(statusRec, statusReq)

		require.Equal(t, http.StatusOK, statusRec.Code)
		require.NoError(t, json.Unmarshal(statusRec.Body.Bytes(), &snap))
		if snap["status"] == "done" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	assert.Equal(t, "done", snap["status"], "job must finish after the request context ends")
	assert.EqualValues(t, 1, snap["done"], "job should have exported 1 song (failed=%v)", snap["failed"])

	// The file must have been written to the export path.
	expected := filepath.Join(exportPath, "A", "Al", "T.flac")
	if _, err := os.Stat(expected); err != nil {
		t.Fatalf("expected exported file at %s, got: %v", expected, err)
	}
}
