// Tests for the local-folder import feature: an admin points the app at a
// server-side music root and every supported audio file is ingested, filed
// into a playlist named after its top-level folder.
//
// Objective: POST /api/admin/import-folder walks the root, processes each
// supported file through the metadata processor with the playlist resolved
// from its top-level folder, and reports progress via the status endpoint.
//
// Given/When/Then: given a fixture tree and a fake processor, when the start
// handler runs the job to completion, then every supported file is processed
// exactly once with the right playlist ID, loose files get no playlist,
// non-audio files are ignored, and status/cancel reflect the job state.
//
// Edge cases: missing root, second start while one is running (409),
// case-insensitive extensions, unknown job ID (404).
package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/metadata"
	"go-postgres-example/pkg/middleware"
)

type fakeCall struct {
	Path       string
	UserID     int
	PlaylistID int
}

// fakeProcessor records every call instead of touching MinIO, the database
// or the audio service. Stage 1 of the import calls
// ProcessFileDeferredEmbedding; stage 2 calls GenerateEmbeddingForSong.
type fakeProcessor struct {
	mu     sync.Mutex
	calls  []fakeCall
	embeds []int
	block  chan struct{}
	err    error
}

func (f *fakeProcessor) ProcessFile(path string, userID, playlistID int) error {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fakeCall{Path: path, UserID: userID, PlaylistID: playlistID})
	return f.err
}

func (f *fakeProcessor) ProcessFileDeferredEmbedding(path string, userID, playlistID int) error {
	return f.ProcessFile(path, userID, playlistID)
}

func (f *fakeProcessor) GenerateEmbeddingForSong(_ context.Context, songID int) error {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.embeds = append(f.embeds, songID)
	return nil
}

func (f *fakeProcessor) snapshot() []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCall(nil), f.calls...)
}

func (f *fakeProcessor) embedsSnapshot() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.embeds...)
}

// writeFixtureTree creates the canonical fixture: one playlist folder with a
// nested subfolder, one loose file, one non-audio file.
func writeFixtureTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := []string{
		"house/a.flac",
		"house/nested/b.mp3",
		"techno/c.MP3",
		"loose.flac",
		"notes.txt",
	}
	for _, rel := range files {
		p := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o644))
	}
	return root
}

func TestCollectImportTargets(t *testing.T) {
	root := writeFixtureTree(t)

	got, err := collectImportTargets(root)
	require.NoError(t, err)

	var lines []string
	for _, tgt := range got {
		rel, relErr := filepath.Rel(root, tgt.Path)
		require.NoError(t, relErr)
		lines = append(lines, filepath.ToSlash(rel)+"->"+tgt.Playlist)
	}
	want := []string{
		"house/a.flac->house",
		"house/nested/b.mp3->house", // nested files keep the top-level folder
		"loose.flac->",              // loose files get no playlist
		"techno/c.MP3->techno",      // extension match is case-insensitive
	}
	require.ElementsMatch(t, want, lines)
}

func TestCollectImportTargetsMissingRoot(t *testing.T) {
	_, err := collectImportTargets(filepath.Join(t.TempDir(), "nope"))
	require.Error(t, err)
}

func TestCollectImportTargetsFileNotDir(t *testing.T) {
	p := filepath.Join(t.TempDir(), "file.flac")
	require.NoError(t, os.WriteFile(p, []byte("x"), 0o644))
	_, err := collectImportTargets(p)
	require.Error(t, err)
}

func startImport(t *testing.T, h *ImportFolderHandler, root string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/import-folder",
		strings.NewReader(`{"path":"`+root+`"}`))
	req = req.WithContext(middleware.WithUserIDForTest(context.Background(), 7))
	rr := httptest.NewRecorder()
	h.StartImportFolderHandler(rr, req)
	return rr
}

func waitForImport(t *testing.T, h *ImportFolderHandler, jobID string) map[string]any {
	t.Helper()
	for i := 0; i < 100; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/import-folder/status?jobId="+jobID, nil)
		req = req.WithContext(middleware.WithUserIDForTest(context.Background(), 7))
		rr := httptest.NewRecorder()
		h.ImportStatusHandler(rr, req)
		var body map[string]any
		if rr.Code == http.StatusOK && json.Unmarshal(rr.Body.Bytes(), &body) == nil {
			if body["status"] != nil && body["status"] != "running" {
				return body
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("import job did not finish in time")
	return nil
}

func expectPlaylistExists(mock sqlmock.Sqlmock, userID int, name string, id int) {
	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT id, user_id, name, created_at, updated_at, sort_key FROM playlists WHERE user_id = $1 AND name = $2")).
		WithArgs(userID, name).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "name", "created_at", "updated_at", "sort_key"}).
			AddRow(id, userID, name, time.Now(), time.Now(), "added_at"))
}

func TestStartImportFolderHandlerProcessesTree(t *testing.T) {
	ResetImportJobs()
	root := writeFixtureTree(t)

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	// "house" and "techno" playlists already exist; GetOrCreatePlaylist must
	// find them with a plain SELECT (no INSERT expectations). It is called
	// once per file that has a playlist: house twice (a.flac + b.mp3),
	// techno once.
	expectPlaylistExists(mock, 7, "house", 42)
	expectPlaylistExists(mock, 7, "techno", 43)
	// Stage 2 asks the DB which songs still lack an embedding; two are
	// missing and must be embedded by the worker pool.
	mock.ExpectQuery("LEFT JOIN song_embeddings").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(101).AddRow(102))

	fp := &fakeProcessor{}
	h := NewImportFolderHandler(db, &config.Config{}, nil,
		func() (metadata.ProcessorAPI, error) { return fp, nil })

	rr := startImport(t, h, root)
	require.Equal(t, http.StatusAccepted, rr.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))

	final := waitForImport(t, h, body["jobId"])
	require.Equal(t, "done", final["status"])
	require.EqualValues(t, 4, final["total"])
	require.EqualValues(t, 4, final["processed"])
	require.EqualValues(t, 0, final["failed"])
	require.EqualValues(t, 2, final["to_embed"])
	require.EqualValues(t, 2, final["embedded"])

	calls := fp.snapshot()
	byBase := map[string]fakeCall{}
	for _, c := range calls {
		byBase[filepath.Base(c.Path)] = c
	}
	require.Len(t, calls, 4, "notes.txt must be ignored")
	require.Equal(t, 42, byBase["a.flac"].PlaylistID)
	require.Equal(t, 42, byBase["b.mp3"].PlaylistID)
	require.Equal(t, 43, byBase["c.MP3"].PlaylistID)
	require.Equal(t, 0, byBase["loose.flac"].PlaylistID)
	for _, c := range calls {
		require.Equal(t, 7, c.UserID)
	}
	// Stage 2 embeds the missing tracks with parallel workers, so the
	// completion order is nondeterministic.
	require.ElementsMatch(t, []int{101, 102}, fp.embedsSnapshot())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStartImportFolderRejectsBadPath(t *testing.T) {
	ResetImportJobs()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	h := NewImportFolderHandler(db, &config.Config{}, nil,
		func() (metadata.ProcessorAPI, error) { return &fakeProcessor{}, nil })

	req := httptest.NewRequest(http.MethodPost, "/api/admin/import-folder",
		strings.NewReader(`{"path":"`+filepath.Join(t.TempDir(), "nope")+`"}`))
	req = req.WithContext(middleware.WithUserIDForTest(context.Background(), 7))
	rr := httptest.NewRecorder()
	h.StartImportFolderHandler(rr, req)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStartImportFolderSingleFlight(t *testing.T) {
	ResetImportJobs()
	root := writeFixtureTree(t)

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	fp := &fakeProcessor{block: make(chan struct{})}
	h := NewImportFolderHandler(db, &config.Config{}, nil,
		func() (metadata.ProcessorAPI, error) { return fp, nil })

	expectPlaylistExists(mock, 7, "house", 42)
	expectPlaylistExists(mock, 7, "techno", 43)

	first := startImport(t, h, root)
	require.Equal(t, http.StatusAccepted, first.Code)

	second := startImport(t, h, root)
	require.Equal(t, http.StatusConflict, second.Code)

	close(fp.block) // let the first job finish
}

func TestImportStatusUnknownJob(t *testing.T) {
	ResetImportJobs()
	db, _, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	h := NewImportFolderHandler(db, &config.Config{}, nil,
		func() (metadata.ProcessorAPI, error) { return &fakeProcessor{}, nil })

	req := httptest.NewRequest(http.MethodGet, "/api/admin/import-folder/status?jobId=nope", nil)
	req = req.WithContext(middleware.WithUserIDForTest(context.Background(), 7))
	rr := httptest.NewRecorder()
	h.ImportStatusHandler(rr, req)
	require.Equal(t, http.StatusNotFound, rr.Code)
}

func TestCancelImportFolderHandler(t *testing.T) {
	ResetImportJobs()
	root := writeFixtureTree(t)

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	fp := &fakeProcessor{block: make(chan struct{})}
	h := NewImportFolderHandler(db, &config.Config{}, nil,
		func() (metadata.ProcessorAPI, error) { return fp, nil })

	expectPlaylistExists(mock, 7, "house", 42)
	expectPlaylistExists(mock, 7, "techno", 43)

	start := startImport(t, h, root)
	require.Equal(t, http.StatusAccepted, start.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(start.Body.Bytes(), &body))

	req := httptest.NewRequest(http.MethodPost, "/api/admin/import-folder/cancel", nil)
	req = req.WithContext(middleware.WithUserIDForTest(context.Background(), 7))
	rr := httptest.NewRecorder()
	h.CancelImportFolderHandler(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	close(fp.block)
	final := waitForImport(t, h, body["jobId"])
	require.Equal(t, "cancelled", final["status"])
}
func TestActiveImportFolderHandler(t *testing.T) {
	ResetImportJobs()
	root := writeFixtureTree(t)

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	fp := &fakeProcessor{block: make(chan struct{})}
	h := NewImportFolderHandler(db, &config.Config{}, nil,
		func() (metadata.ProcessorAPI, error) { return fp, nil })

	expectPlaylistExists(mock, 7, "house", 42)
	expectPlaylistExists(mock, 7, "techno", 43)

	start := startImport(t, h, root)
	require.Equal(t, http.StatusAccepted, start.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(start.Body.Bytes(), &body))

	// While running, /active returns that very job.
	req := httptest.NewRequest(http.MethodGet, "/api/admin/import-folder/active", nil)
	req = req.WithContext(middleware.WithUserIDForTest(context.Background(), 7))
	rr := httptest.NewRecorder()
	h.ActiveImportFolderHandler(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	var active map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &active))
	require.Equal(t, body["jobId"], active["id"])

	close(fp.block)
	waitForImport(t, h, body["jobId"])

	// Once finished, nothing is running: 404.
	req2 := httptest.NewRequest(http.MethodGet, "/api/admin/import-folder/active", nil)
	req2 = req2.WithContext(middleware.WithUserIDForTest(context.Background(), 7))
	rr2 := httptest.NewRecorder()
	h.ActiveImportFolderHandler(rr2, req2)
	require.Equal(t, http.StatusNotFound, rr2.Code)
}

// TestCollectImportTargetsSkipsHiddenEntries: macOS/Windows filesystem
// artifacts (._* AppleDouble files, .DS_Store) and hidden directories are
// not music; the walk must not descend into them or ingest their contents.
func TestCollectImportTargetsSkipsHiddenEntries(t *testing.T) {
	root := t.TempDir()
	files := []string{
		"house/a.flac",
		"house/._a.flac",  // AppleDouble artifact
		"house/.DS_Store", // metadata artifact
		".Trashes/x.flac", // hidden dir: untouched
		".hidden/b.flac",  // hidden file
	}
	for _, rel := range files {
		p := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o644))
	}

	got, err := collectImportTargets(root)
	require.NoError(t, err)
	var lines []string
	for _, tgt := range got {
		rel, _ := filepath.Rel(root, tgt.Path)
		lines = append(lines, filepath.ToSlash(rel))
	}
	require.Equal(t, []string{"house/a.flac"}, lines)
}
