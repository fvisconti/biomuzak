package handlers_test

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/middleware"
	"go-postgres-example/pkg/storage"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newSongsDownloadRequest builds an authenticated POST /api/songs/download
// request with the given song_ids body.
func newSongsDownloadRequest(t *testing.T, songIDs []int) *http.Request {
	t.Helper()
	body, err := json.Marshal(map[string]any{"song_ids": songIDs})
	require.NoError(t, err)
	token, err := auth.GenerateJWT(99, "default-secret")
	require.NoError(t, err)
	req, err := http.NewRequest("POST", "/api/songs/download", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return req
}

// songsByIDsRows builds the sqlmock rows matching db.GetSongsByIDs' SELECT.
func songsByIDsRows(rows ...[]driver.Value) *sqlmock.Rows {
	r := sqlmock.NewRows([]string{"id", "title", "artist", "album", "year", "genre", "file_path"})
	for _, row := range rows {
		r.AddRow(row...)
	}
	return r
}

// TestDownloadSongsHandler_ZipsSelectedSongs asserts that the handler streams
// one zip archive holding every requested song, in request order, with
// "Artist - Title" entry names (the same naming the playlist download uses).
func TestDownloadSongsHandler_ZipsSelectedSongs(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	// Requested order 2,1 — the archive must follow it, not id order.
	mock.ExpectQuery(`WHERE s\.id IN \(\$1, \$2\)`).
		WithArgs(2, 1).
		WillReturnRows(songsByIDsRows(
			[]driver.Value{2, "Second", "ArtistB", "Album", 0, "", "deep/second.mp3"},
			[]driver.Value{1, "First", "ArtistA", "Album", 0, "", "house/first.flac"},
		))

	h := handlers.NewSongHandler(db, &config.Config{JWTSecret: "default-secret"},
		&fakeStreamStorage{data: []byte("AUDIO")})

	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.DownloadSongsHandler)).ServeHTTP(rr, newSongsDownloadRequest(t, []int{2, 1}))

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "application/zip", rr.Header().Get("Content-Type"))
	assert.Contains(t, rr.Header().Get("Content-Disposition"), `filename="songs.zip"`)

	zr, err := zip.NewReader(bytes.NewReader(rr.Body.Bytes()), int64(rr.Body.Len()))
	require.NoError(t, err)
	require.Len(t, zr.File, 2)
	assert.Equal(t, "ArtistB - Second.mp3", zr.File[0].Name)
	assert.Equal(t, "ArtistA - First.flac", zr.File[1].Name)
	// Audio is stored, not deflated: recompressing compressed audio burns
	// CPU for ~0% size gain.
	assert.Equal(t, zip.Store, zr.File[0].Method)
	assert.Equal(t, zip.Store, zr.File[1].Method)

	rc, err := zr.File[1].Open()
	require.NoError(t, err)
	defer rc.Close()
	content, err := io.ReadAll(rc)
	require.NoError(t, err)
	assert.Equal(t, "AUDIO", string(content))
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestDownloadSongsHandler_EmptySelection asserts an empty selection is a 400
// and never touches the database.
func TestDownloadSongsHandler_EmptySelection(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	h := handlers.NewSongHandler(db, &config.Config{JWTSecret: "default-secret"},
		&fakeStreamStorage{data: nil})

	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.DownloadSongsHandler)).ServeHTTP(rr, newSongsDownloadRequest(t, []int{}))

	assert.Equal(t, http.StatusBadRequest, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestDownloadSongsHandler_UnknownSongs404 asserts a selection where no song
// exists in the catalog is a 404 (no empty zip is served).
func TestDownloadSongsHandler_UnknownSongs404(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(`WHERE s\.id IN \(\$1\)`).
		WithArgs(404).
		WillReturnRows(songsByIDsRows())

	h := handlers.NewSongHandler(db, &config.Config{JWTSecret: "default-secret"},
		&fakeStreamStorage{data: nil})

	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.DownloadSongsHandler)).ServeHTTP(rr, newSongsDownloadRequest(t, []int{404}))

	assert.Equal(t, http.StatusNotFound, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestDownloadSongsHandler_PartialSelectionSkipsMissing asserts songs that
// exist are still zipped when others in the selection are gone (deleted
// between page load and download).
func TestDownloadSongsHandler_PartialSelectionSkipsMissing(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(`WHERE s\.id IN \(\$1, \$2\)`).
		WithArgs(1, 2).
		WillReturnRows(songsByIDsRows(
			[]driver.Value{2, "Survivor", "ArtistB", "Album", 0, "", "a/survivor.flac"},
		))

	h := handlers.NewSongHandler(db, &config.Config{JWTSecret: "default-secret"},
		&fakeStreamStorage{data: []byte("AUDIO")})

	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.DownloadSongsHandler)).ServeHTTP(rr, newSongsDownloadRequest(t, []int{1, 2}))

	require.Equal(t, http.StatusOK, rr.Code)
	zr, err := zip.NewReader(bytes.NewReader(rr.Body.Bytes()), int64(rr.Body.Len()))
	require.NoError(t, err)
	require.Len(t, zr.File, 1)
	assert.Equal(t, "ArtistB - Survivor.flac", zr.File[0].Name)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestDownloadSongsHandler_RequiresAuth asserts the route rejects a request
// without a token (the auth middleware guards the route; the handler must not
// serve anything without a principal).
func TestDownloadSongsHandler_RequiresAuth(t *testing.T) {
	db, _, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	h := handlers.NewSongHandler(db, &config.Config{JWTSecret: "default-secret"},
		&fakeStreamStorage{data: nil})

	body, err := json.Marshal(map[string]any{"song_ids": []int{1}})
	require.NoError(t, err)
	req, err := http.NewRequest("POST", "/api/songs/download", bytes.NewReader(body))
	require.NoError(t, err)
	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.DownloadSongsHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusUnauthorized, rr.Code)
}

// TestDownloadSongsHandler_TooManySongsRejected asserts the selection cap
// (MAX_ARCHIVE_SONGS) refuses an oversized request with 400 before any DB
// work, so an unbounded archive is never built.
func TestDownloadSongsHandler_TooManySongsRejected(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	h := handlers.NewSongHandler(db,
		&config.Config{JWTSecret: "default-secret", MaxArchiveSongs: 2},
		&fakeStreamStorage{data: []byte("AUDIO")})

	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.DownloadSongsHandler)).ServeHTTP(rr, newSongsDownloadRequest(t, []int{1, 2, 3}))

	assert.Equal(t, http.StatusBadRequest, rr.Code)
	assert.Contains(t, rr.Body.String(), "Too many songs selected (max 2)")
	assert.NoError(t, mock.ExpectationsWereMet())
}

// prefetchProbeStorage is a stream storage that records how many streams are
// open at once. The first opened stream's Read blocks until a second stream
// has been opened, so a serial implementation hits the timeout while a
// prefetching one proceeds immediately.
type prefetchProbeStorage struct {
	fakeStreamStorage
	mu        sync.Mutex
	open      int
	maxOpen   int
	opened    int
	openedTwo chan struct{}
	once      sync.Once
}

func newPrefetchProbeStorage() *prefetchProbeStorage {
	return &prefetchProbeStorage{openedTwo: make(chan struct{})}
}

func (s *prefetchProbeStorage) GetFileStream(_ context.Context, name string) (storage.ReadSeekCloser, error) {
	s.mu.Lock()
	s.open++
	if s.open > s.maxOpen {
		s.maxOpen = s.open
	}
	idx := s.opened
	s.opened++
	if s.open >= 2 {
		s.once.Do(func() { close(s.openedTwo) })
	}
	s.mu.Unlock()
	return &prefetchProbeStream{
		r:             bytes.NewReader([]byte("DATA-" + name)),
		s:             s,
		waitForSecond: idx == 0,
	}, nil
}

type prefetchProbeStream struct {
	r             *bytes.Reader
	s             *prefetchProbeStorage
	waitForSecond bool
	waited        bool
	closed        bool
}

func (p *prefetchProbeStream) Read(b []byte) (int, error) {
	if p.waitForSecond && !p.waited {
		p.waited = true
		select {
		case <-p.s.openedTwo:
		case <-time.After(2 * time.Second):
		}
	}
	return p.r.Read(b)
}

func (p *prefetchProbeStream) Seek(offset int64, whence int) (int64, error) {
	return p.r.Seek(offset, whence)
}

func (p *prefetchProbeStream) Close() error {
	if p.closed {
		return nil
	}
	p.closed = true
	p.s.mu.Lock()
	p.s.open--
	p.s.mu.Unlock()
	return nil
}

// TestDownloadSongsHandler_PrefetchesBoundedStreams asserts streams are
// opened ahead of the writer but strictly bounded by the configured depth,
// while archive order and contents stay exact.
func TestDownloadSongsHandler_PrefetchesBoundedStreams(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	ids := []int{1, 2, 3, 4, 5}
	mock.ExpectQuery(`WHERE s\.id IN \(\$1, \$2, \$3, \$4, \$5\)`).
		WithArgs(1, 2, 3, 4, 5).
		WillReturnRows(songsByIDsRows(
			[]driver.Value{1, "One", "A", "Alb", 0, "", "a/one.flac"},
			[]driver.Value{2, "Two", "B", "Alb", 0, "", "a/two.flac"},
			[]driver.Value{3, "Three", "C", "Alb", 0, "", "a/three.flac"},
			[]driver.Value{4, "Four", "D", "Alb", 0, "", "a/four.flac"},
			[]driver.Value{5, "Five", "E", "Alb", 0, "", "a/five.flac"},
		))

	st := newPrefetchProbeStorage()
	h := handlers.NewSongHandler(db,
		&config.Config{JWTSecret: "default-secret", DownloadPrefetch: 2}, st)

	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.DownloadSongsHandler)).ServeHTTP(rr, newSongsDownloadRequest(t, ids))

	require.Equal(t, http.StatusOK, rr.Code)
	zr, err := zip.NewReader(bytes.NewReader(rr.Body.Bytes()), int64(rr.Body.Len()))
	require.NoError(t, err)
	require.Len(t, zr.File, len(ids))
	assert.Equal(t, "A - One.flac", zr.File[0].Name)
	assert.Equal(t, "E - Five.flac", zr.File[4].Name)

	rc, err := zr.File[0].Open()
	require.NoError(t, err)
	content, err := io.ReadAll(rc)
	require.NoError(t, err)
	rc.Close()
	assert.Equal(t, "DATA-a/one.flac", string(content))

	st.mu.Lock()
	maxOpen := st.maxOpen
	st.mu.Unlock()
	assert.GreaterOrEqual(t, maxOpen, 2, "the next stream should be opened while the current one is read")
	assert.LessOrEqual(t, maxOpen, 4, "open streams must stay bounded by prefetch depth")
	assert.NoError(t, mock.ExpectationsWereMet())
}
