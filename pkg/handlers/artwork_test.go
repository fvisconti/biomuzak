// Tests for the embedded-artwork endpoint.
//
// Objective: GET /api/artwork/{fingerprint_hash} streams the cover picture
// embedded in a song's audio file, so the UI can render tiny thumbnails
// without a separate artwork store.
//
// Given/When/Then: given a song whose file carries an embedded picture, when
// its hash is requested, then the picture bytes and MIME type are served;
// unknown hashes and files without pictures return 404.
//
// Edge cases: second request is served from the in-process cache (storage is
// touched once); storage errors never leak internals.
package handlers

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"go-postgres-example/pkg/storage"
)

// fakeArtworkStorage serves one canned object stream.
type fakeArtworkStorage struct {
	data    []byte
	gets    int
	seeker  *bytes.Reader
	closeFn func() error
}

type readSeekCloser struct {
	*bytes.Reader
}

func (readSeekCloser) Close() error { return nil }

func (f *fakeArtworkStorage) UploadFile(ctx context.Context, name string, r io.Reader, size int64, ct string) error {
	return nil
}
func (f *fakeArtworkStorage) GetFileStream(ctx context.Context, name string) (storage.ReadSeekCloser, error) {
	f.gets++
	return readSeekCloser{bytes.NewReader(f.data)}, nil
}
func (f *fakeArtworkStorage) GetPresignedURL(ctx context.Context, name string, d time.Duration) (*url.URL, error) {
	return nil, nil
}
func (f *fakeArtworkStorage) DeleteObject(ctx context.Context, name string) error { return nil }
func (f *fakeArtworkStorage) TagObject(ctx context.Context, name string, tags map[string]string) error {
	return nil
}
func (f *fakeArtworkStorage) Reference(_ context.Context, _ string) (string, bool, error) {
	return "", false, nil
}
func (f *fakeArtworkStorage) GetObjectTags(ctx context.Context, name string) (map[string]string, error) {
	return nil, nil
}

// writeFLACWithPicture builds a minimal FLAC carrying one PICTURE block.
func writeFLACWithPicture(t *testing.T, path, mime string, pic []byte) {
	t.Helper()
	streaminfo := make([]byte, 34)
	binary.BigEndian.PutUint32(streaminfo[10:14], 44100<<12|(1<<9))
	binary.BigEndian.PutUint32(streaminfo[14:18], 44100*3)

	var picPayload bytes.Buffer
	writeInt32 := func(v int32) {
		b := make([]byte, 4)
		binary.BigEndian.PutUint32(b, uint32(v))
		picPayload.Write(b)
	}
	writeInt32(3) // picture type: front cover
	writeInt32(int32(len(mime)))
	picPayload.WriteString(mime)
	writeInt32(0) // description
	writeInt32(100)
	writeInt32(100)
	writeInt32(24)
	writeInt32(0) // colors used
	writeInt32(int32(len(pic)))
	picPayload.Write(pic)

	picBlock := make([]byte, 4+picPayload.Len())
	picBlock[0] = 0x86 // type 6 (PICTURE), last block
	picBlock[1] = byte(picPayload.Len() >> 16)
	picBlock[2] = byte(picPayload.Len() >> 8)
	picBlock[3] = byte(picPayload.Len())
	copy(picBlock[4:], picPayload.Bytes())

	siBlock := make([]byte, 4+len(streaminfo))
	siBlock[0] = 0x00
	siBlock[1] = byte(len(streaminfo) >> 16)
	siBlock[2] = byte(len(streaminfo) >> 8)
	siBlock[3] = byte(len(streaminfo))
	copy(siBlock[4:], streaminfo)

	out := append([]byte("fLaC"), siBlock...)
	out = append(out, picBlock...)
	require.NoError(t, os.WriteFile(path, out, 0o644))
}

func artworkRequest(t *testing.T, h *ArtworkHandler, hash string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/artwork/"+hash, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("hash", hash)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rr := httptest.NewRecorder()
	h.ArtworkHandler(rr, req)
	return rr
}

// chiRouteCtx is a minimal chi route context carrying one URL param.
type chiRouteCtx struct {
	context.Context
	hash string
}

func (c *chiRouteCtx) URLParam(name string) string {
	if name == "hash" {
		return c.hash
	}
	return ""
}
func (c *chiRouteCtx) RoutePattern() string           { return "" }
func (c *chiRouteCtx) URLParams() map[string][]string { return nil }
func (c *chiRouteCtx) Reset()                         {}

func TestArtworkHandlerServesEmbeddedPicture(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "song.flac")
	pic := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte("jpeg-bytes")...)
	writeFLACWithPicture(t, file, "image/jpeg", pic)

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("FROM songs WHERE fingerprint_hash = ").
		WithArgs("abc123").
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow(file))

	st := &fakeArtworkStorage{data: mustRead(t, file)}
	h := NewArtworkHandler(db, st)

	rr := artworkRequest(t, h, "abc123")
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "image/jpeg", rr.Header().Get("Content-Type"))
	require.Equal(t, pic, rr.Body.Bytes())

	// Second request hits the cache: storage is not touched again.
	rr2 := artworkRequest(t, h, "abc123")
	require.Equal(t, http.StatusOK, rr2.Code)
	require.Equal(t, 1, st.gets)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestArtworkHandlerUnknownHash(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("FROM songs WHERE fingerprint_hash = ").
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}))

	h := NewArtworkHandler(db, &fakeArtworkStorage{})
	rr := artworkRequest(t, h, "nope")
	require.Equal(t, http.StatusNotFound, rr.Code)
}

func TestArtworkHandlerNoPicture(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "plain.flac")
	writeFLACWithPicture(t, file, "image/png", nil) // zero-length picture block

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("FROM songs WHERE fingerprint_hash = ").
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow(file))

	h := NewArtworkHandler(db, &fakeArtworkStorage{data: mustRead(t, file)})
	rr := artworkRequest(t, h, "hash1")
	require.Equal(t, http.StatusNotFound, rr.Code)
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return b
}

// writeMP3WithAPIC builds a minimal MP3 carrying one ID3v2.3 APIC frame.
func writeMP3WithAPIC(t *testing.T, path, mime string, pic []byte) {
	t.Helper()
	var frame bytes.Buffer
	frame.WriteByte(0x00) // text encoding: latin-1
	frame.WriteString(mime)
	frame.WriteByte(0x00)
	frame.WriteByte(0x00) // empty description
	frame.Write(pic)
	frameBytes := frame.Bytes()

	var body bytes.Buffer
	body.WriteString("APIC")
	sz := make([]byte, 4)
	binary.BigEndian.PutUint32(sz, uint32(len(frameBytes)))
	body.Write(sz)
	body.Write([]byte{0, 0}) // frame flags
	body.Write(frameBytes)

	id3 := []byte{'I', 'D', '3', 0x03, 0x00, 0x00}
	n := body.Len()
	id3 = append(id3,
		byte(n>>21)&0x7F, byte(n>>14)&0x7F, byte(n>>7)&0x7F, byte(n)&0x7F)
	id3 = append(id3, body.Bytes()...)
	id3 = append(id3, make([]byte, 64)...) // fake audio frames
	require.NoError(t, os.WriteFile(path, id3, 0o644))
}

func TestArtworkHandlerServesMP3APIC(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "song.mp3")
	pic := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A}
	writeMP3WithAPIC(t, file, "image/png", pic)

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("FROM songs WHERE fingerprint_hash = ").
		WithArgs("mp3hash").
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow(file))

	st := &fakeArtworkStorage{data: mustRead(t, file)}
	h := NewArtworkHandler(db, st)

	rr := artworkRequest(t, h, "mp3hash")
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "image/png", rr.Header().Get("Content-Type"))
	require.Equal(t, pic, rr.Body.Bytes())
}
