package subsonic

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/storage"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPing(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	cfg := &config.Config{}
	handler := NewHandler(db, cfg, nil)

	req := httptest.NewRequest("GET", "/rest/ping.view", nil)
	rr := httptest.NewRecorder()

	handler.Ping(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), "subsonic-response")
	assert.Contains(t, rr.Body.String(), `status="ok"`)
}

func TestGetMusicFolders(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	cfg := &config.Config{}
	handler := NewHandler(db, cfg, nil)

	req := httptest.NewRequest("GET", "/rest/getMusicFolders.view", nil)
	rr := httptest.NewRecorder()

	handler.GetMusicFolders(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), "musicFolders")
	assert.Contains(t, rr.Body.String(), "Music")
}

func TestNewOkResponse(t *testing.T) {
	response := NewOkResponse()

	assert.Equal(t, "ok", response.Status)
	assert.Equal(t, "1.16.1", response.Version)
	assert.Equal(t, "http://subsonic.org/restapi", response.XMLNS)
}

func TestRespondWithXML(t *testing.T) {
	rr := httptest.NewRecorder()
	response := NewOkResponse()

	respondWithXML(rr, response)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "text/xml; charset=UTF-8", rr.Header().Get("Content-Type"))
	assert.Contains(t, rr.Body.String(), `subsonic-response`)
	assert.Contains(t, rr.Body.String(), `status="ok"`)
}

// TestPingJSONFormat: Subsonic clients that request f=json (e.g. Tempo) must
// get a JSON body, not XML.
func TestPingJSONFormat(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	cfg := &config.Config{}
	handler := NewHandler(db, cfg, nil)

	req := httptest.NewRequest("GET", "/rest/ping.view?f=json", nil)
	rr := httptest.NewRecorder()
	handler.Ping(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Content-Type"), "json")
	assert.Contains(t, rr.Body.String(), `"subsonic-response"`)
	assert.Contains(t, rr.Body.String(), `"status":"ok"`)
}

// TestRoutesWithoutViewSuffix: some clients (Tempo) call endpoints without
// the ".view" suffix; both spellings must work.
func TestRoutesWithoutViewSuffix(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	for i := 0; i < 2; i++ {
		mock.ExpectQuery("SELECT id, password_hash FROM users WHERE username").
			WillReturnRows(sqlmock.NewRows([]string{"id", "password_hash"}).AddRow(1, "x"))
	}

	cfg := &config.Config{JWTSecret: "test-secret"}
	subsonicHandler := NewHandler(db, cfg, nil)
	authHandler := &handlers.AuthHandler{DB: db, Cfg: cfg}
	router := NewRouter(authHandler, subsonicHandler)

	token := DeriveSubsonicToken(cfg.JWTSecret, "admin")
	for _, path := range []string{"/ping", "/ping.view"} {
		req := httptest.NewRequest("GET", path+"?u=admin&t="+token, nil)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code, "path %s must be routable", path)
		assert.Contains(t, rr.Body.String(), "ok", "path %s must answer ok", path)
	}
}

// TestSubsonicAuthAcceptsPasswordOrToken: clients (e.g. Tempo) may send a
// password, a token, or both. A correct credential of either kind must
// authenticate, even if the other is stale/wrong.
func TestSubsonicAuthAcceptsPasswordOrToken(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	hash, err := auth.HashPassword("s3cret")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	cfg := &config.Config{JWTSecret: "test-secret"}
	handler := NewHandler(db, cfg, nil)
	router := NewRouter(&handlers.AuthHandler{DB: db, Cfg: cfg}, handler)
	token := DeriveSubsonicToken(cfg.JWTSecret, "admin")

	cases := []struct{ name, query string }{
		{"password only", "/ping?u=admin&p=s3cret"},
		{"token only", "/ping?u=admin&t=" + token},
		{"password with stale token", "/ping?u=admin&p=s3cret&t=deadbeef"},
		{"token with wrong password", "/ping?u=admin&t=" + token + "&p=nope"},
	}
	for _, tc := range cases {
		mock.ExpectQuery("SELECT id, password_hash FROM users WHERE username").
			WillReturnRows(sqlmock.NewRows([]string{"id", "password_hash"}).AddRow(1, hash))
		req := httptest.NewRequest("GET", tc.query, nil)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code, tc.name)
		assert.Contains(t, rr.Body.String(), `status="ok"`, tc.name)
	}

	// Both credentials wrong -> failure.
	mock.ExpectQuery("SELECT id, password_hash FROM users WHERE username").
		WillReturnRows(sqlmock.NewRows([]string{"id", "password_hash"}).AddRow(1, hash))
	req := httptest.NewRequest("GET", "/ping?u=admin&p=nope&t=deadbeef", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	assert.Contains(t, rr.Body.String(), `status="failed"`, "both wrong must fail")
}

// TestGetSongJSON: single-song lookup answers with the "song" key.
func TestGetSongJSON(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	mock.ExpectQuery(`WHERE s.id = \$1`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year", "genre_id", "genre", "duration", "bitrate", "file_size", "last_modified"}).
			AddRow(11, "fp", "songs/a.flac", "Track A", "Artist", "Album", 2020, 1, "Rock", 200, 128, 1000, time.Now()))

	handler := NewHandler(db, &config.Config{}, nil)
	req := httptest.NewRequest("GET", "/getSong.view?id=11&f=json", nil)
	rr := httptest.NewRecorder()
	handler.GetSong(rr, req)

	require.Equal(t, 200, rr.Code)
	assert.Contains(t, rr.Body.String(), `"song":{`)
	assert.Contains(t, rr.Body.String(), `"title":"Track A"`)
}

// TestGetGenresJSON: genre list uses Tempo's shape ({value, songCount, albumCount}).
func TestGetGenresJSON(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	mock.ExpectQuery(`FROM genres g`).
		WillReturnRows(sqlmock.NewRows([]string{"name", "song_count", "album_count"}).
			AddRow("Rock", 5, 2))

	handler := NewHandler(db, &config.Config{}, nil)
	req := httptest.NewRequest("GET", "/getGenres.view?f=json", nil)
	rr := httptest.NewRecorder()
	handler.GetGenres(rr, req)

	require.Equal(t, 200, rr.Code)
	assert.Contains(t, rr.Body.String(), `"genres":{"genre":[{"value":"Rock","songCount":5,"albumCount":2`)
}

// TestGetAlbumList2Key: album lists answer under albumList/albumList2 with
// both JSON list keys ("album" and "albums") clients use.
func TestGetAlbumList2Key(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	mock.ExpectQuery(`GROUP BY artist, album`).
		WithArgs(10, 0).
		WillReturnRows(sqlmock.NewRows([]string{"artist", "album"}).AddRow("Artist", "Album"))

	handler := NewHandler(db, &config.Config{}, nil)
	req := httptest.NewRequest("GET", "/getAlbumList2.view?f=json", nil)
	rr := httptest.NewRecorder()
	handler.GetAlbums(rr, req)

	require.Equal(t, 200, rr.Code)
	assert.Contains(t, rr.Body.String(), `"albumList2":{`)
	assert.Contains(t, rr.Body.String(), `"albums":[`)
	assert.Contains(t, rr.Body.String(), `"album":[`)
}

// flacWithPicture builds a minimal FLAC stream carrying one PICTURE block so
// cover-art extraction can be tested without binary fixtures.
func flacWithPicture(t *testing.T) []byte {
	t.Helper()
	var body bytes.Buffer
	u32 := func(v uint32) {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], v)
		body.Write(b[:])
	}
	str := func(s string) {
		u32(uint32(len(s)))
		body.WriteString(s)
	}
	u32(3) // picture type: cover (front)
	str("image/jpeg")
	str("")
	u32(100) // width
	u32(100) // height
	u32(24)  // depth
	u32(0)   // colors used
	u32(2)
	body.Write([]byte{0xFF, 0xD8}) // JPEG SOI marker

	out := []byte("fLaC")
	var hdr [4]byte
	hdr[0] = 0x80 | 6 // last=0, type=PICTURE
	hdr[1] = byte(body.Len() >> 16)
	hdr[2] = byte(body.Len() >> 8)
	hdr[3] = byte(body.Len())
	out = append(out, hdr[:]...)
	return append(out, body.Bytes()...)
}

// fakeArtworkStorage serves a fixed byte stream for any path.
type fakeArtworkStorage struct{ data []byte }

func (f fakeArtworkStorage) UploadFile(context.Context, string, io.Reader, int64, string) error {
	return nil
}
func (f fakeArtworkStorage) GetFileStream(context.Context, string) (storage.ReadSeekCloser, error) {
	return seekCloserReader{bytes.NewReader(f.data)}, nil
}

// seekCloserReader adapts *bytes.Reader to storage.ReadSeekCloser.
type seekCloserReader struct{ *bytes.Reader }

func (seekCloserReader) Close() error { return nil }
func (f fakeArtworkStorage) Reference(context.Context, string) (string, bool, error) {
	return "", false, nil
}
func (f fakeArtworkStorage) DeleteObject(context.Context, string) error { return nil }
func (f fakeArtworkStorage) TagObject(context.Context, string, map[string]string) error {
	return nil
}
func (f fakeArtworkStorage) GetObjectTags(context.Context, string) (map[string]string, error) {
	return nil, nil
}

// TestGetCoverArtStreamsPicture: getCoverArt?id=<fingerprint> returns the
// embedded JPEG, not a Subsonic error.
func TestGetCoverArtStreamsPicture(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	mock.ExpectQuery(`SELECT file_path FROM songs WHERE fingerprint_hash = \$1`).
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow("songs/a.flac"))

	handler := NewHandler(db, &config.Config{}, fakeArtworkStorage{data: flacWithPicture(t)})
	req := httptest.NewRequest("GET", "/getCoverArt.view?id=fp123", nil)
	rr := httptest.NewRecorder()
	handler.GetArtwork(rr, req)

	require.Equal(t, 200, rr.Code)
	assert.Equal(t, "image/jpeg", rr.Header().Get("Content-Type"))
	assert.Equal(t, []byte{0xFF, 0xD8}, rr.Body.Bytes())
}

// TestGetSongJSONCarriesFormat: playback clients pick a decoder from
// suffix/contentType and fetch art via coverArt.
func TestGetSongJSONCarriesFormat(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	mock.ExpectQuery(`WHERE s.id = \$1`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "fingerprint_hash", "file_path", "title", "artist", "album", "year", "genre_id", "genre", "duration", "bitrate", "file_size", "last_modified"}).
			AddRow(11, "fp123", "songs/a.flac", "Track A", "Artist", "Album", 2020, 1, "Rock", 200, 128, 1000, time.Now()))

	handler := NewHandler(db, &config.Config{}, nil)
	req := httptest.NewRequest("GET", "/getSong.view?id=11&f=json", nil)
	rr := httptest.NewRecorder()
	handler.GetSong(rr, req)

	require.Equal(t, 200, rr.Code)
	body := rr.Body.String()
	assert.Contains(t, body, `"suffix":"flac"`)
	assert.Contains(t, body, `"contentType":"audio/flac"`)
	assert.Contains(t, body, `"coverArt":"fp123"`)
}

// TestTempoHomeEndpointsOk: endpoints Tempo calls on its home screen must
// answer 200 with status ok instead of 404.
func TestTempoHomeEndpointsOk(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	handler := NewHandler(db, &config.Config{}, nil)

	for _, path := range []string{"/scrobble", "/getLyricsBySongId", "/getStarred2"} {
		req := httptest.NewRequest("GET", path+"?id=1", nil)
		rr := httptest.NewRecorder()
		switch path {
		case "/scrobble":
			handler.Scrobble(rr, req)
		case "/getLyricsBySongId":
			handler.GetLyricsBySongId(rr, req)
		case "/getStarred2":
			handler.GetStarred2(rr, req)
		}
		assert.Equal(t, 200, rr.Code, path)
		assert.Contains(t, rr.Body.String(), `status="ok"`, path)
	}
}
