package tidal

// E8 tests: the tiddl-backed audio fetcher replaces the hand-rolled
// stream-fetch + AES decrypt.
//
// Objective:
//   - ImportTrack obtains final audio bytes from an injected TrackFetcher and
//     the rest of the pipeline (hash dedup, storage, song row, user link) is
//     unchanged.
//   - tiddlFetcher downloads a track end-to-end through the go-tiddl client
//     against a fake Tidal API (BTS manifest + segment), returning the exact
//     audio bytes.
//   - Quality ladder maps the user-facing config quality onto go-tiddl's
//     AudioQuality constants, consistent with fileExt() (.m4a for low/normal).

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tiddl "github.com/binozo/go-tiddl"
)

// fakeFetcher returns canned audio bytes; records the call.
type fakeFetcher struct {
	data     []byte
	calls    int
	lastUser int
	err      error
}

func (f *fakeFetcher) FetchTrackAudio(ctx context.Context, userID int, meta TrackMeta, cfg TidalConfig) ([]byte, error) {
	f.calls++
	f.lastUser = userID
	return f.data, f.err
}

// TestImporter_ImportTrack_StoresFetcherAudio verifies the whole import path
// consumes the fetcher's bytes: dedup hash over the audio, object stored under
// hash+ext, song row inserted, user linked.
func TestImporter_ImportTrack_StoresFetcherAudio(t *testing.T) {
	audio := []byte("fLaCfakeaudiocontent")
	sum := sha256.Sum256(audio)
	hash := hex.EncodeToString(sum[:])

	db, m2, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	// Song does not exist yet.
	m2.ExpectQuery(`SELECT id FROM songs WHERE fingerprint_hash`).
		WithArgs(hash).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	st := &tagCaptureStorage{}
	m2.ExpectQuery(`INSERT INTO songs`).
		WithArgs(hash, hash+".flac", "Title", "Artist", "Album", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	m2.ExpectExec(`INSERT INTO user_songs`).
		WithArgs(7, 42).
		WillReturnResult(sqlmock.NewResult(1, 1))

	ff := &fakeFetcher{data: audio}
	im := &Importer{DB: db, Storage: st, Fetcher: ff}

	meta := TrackMeta{TrackID: 123, Title: "Title", Artist: "Artist", Album: "Album", Year: 2020}
	res, err := im.ImportTrack(context.Background(), 7, meta, TidalConfig{Quality: "high"})
	require.NoError(t, err)

	assert.Equal(t, 42, res.SongID)
	assert.False(t, res.Dedup)
	assert.Equal(t, 1, ff.calls)
	assert.Equal(t, 7, ff.lastUser)
	require.NoError(t, m2.ExpectationsWereMet())
}

// TestTiddlQuality_MapsConfigQuality pins the quality ladder: the mapping must
// agree with fileExt() (low/normal are AAC => .m4a).
func TestTiddlQuality_MapsConfigQuality(t *testing.T) {
	tests := []struct {
		q    string
		want tiddl.AudioQuality
	}{
		{"low", tiddl.Low},
		{"normal", tiddl.High},
		{"high", tiddl.Lossless},
		{"max", tiddl.HiResLossless},
		{"", tiddl.Lossless},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, tiddlQuality(tt.q), "quality %q", tt.q)
	}
}

// credRows builds the tidal_credentials row for the fetcher tests.
func credRows(accessToken, refreshToken string, expires time.Time) *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"user_id", "tidal_user_id", "tidal_username",
		"access_token", "refresh_token", "access_token_expires_at", "config",
	}).AddRow(1, int64(99), "user", accessToken, refreshToken, expires, []byte(`{}`))
}

// TestTiddlFetcher_FetchTrackAudio_E2E drives the real go-tiddl client against
// a fake Tidal API: playbackinfo returns a BTS manifest whose single URL is
// served by the same test server. The fetcher must return the segment bytes.
func TestTiddlFetcher_FetchTrackAudio_E2E(t *testing.T) {
	audio := []byte("fLaCsegmentbytes")

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()

	segmentURL := srv.URL + "/seg0"
	bts := `{"mimeType":"application/vnd.tidal.bts","codecs":"flac","urls":["` + segmentURL + `"]}`
	playbackInfo := map[string]any{
		"trackId":           123,
		"assetPresentation": "FULL",
		"audioMode":         "STEREO",
		"audioQuality":      "LOSSLESS",
		"manifestMimeType":  "application/vnd.tidal.bts",
		"manifestHash":      "deadbeef",
		"manifest":          base64.StdEncoding.EncodeToString([]byte(bts)),
	}

	mux.HandleFunc("/v1/tracks/123/playbackinfopostpaywall", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer testtoken", r.Header.Get("Authorization"))
		assert.Equal(t, "LOSSLESS", r.URL.Query().Get("audioquality"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(playbackInfo)
	})
	mux.HandleFunc("/seg0", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(audio)
	})

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery(`FROM tidal_credentials WHERE user_id`).
		WithArgs(1).
		WillReturnRows(credRows("testtoken", "refreshtoken", time.Now().Add(time.Hour)))

	base, err := url.Parse(srv.URL + "/v1/")
	require.NoError(t, err)

	f := &tiddlFetcher{DB: db, baseURL: base}
	got, err := f.FetchTrackAudio(context.Background(), 1, TrackMeta{TrackID: 123}, TidalConfig{Quality: "high"})
	require.NoError(t, err)
	assert.Equal(t, audio, got)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestTiddlFetcher_NoCredentials verifies a user without a Tidal connection
// gets a clear error instead of a nil-deref or an unauthenticated request.
func TestTiddlFetcher_NoCredentials(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery(`FROM tidal_credentials WHERE user_id`).
		WithArgs(5).
		WillReturnError(sqlmock.ErrCancelled)

	f := &tiddlFetcher{DB: db}
	_, err = f.FetchTrackAudio(context.Background(), 5, TrackMeta{TrackID: 1}, TidalConfig{})
	require.Error(t, err)
}
