package tidal

// E8: Tidal audio fetch via go-tiddl.
//
// The hand-rolled path (GetStreamURL -> HTTP GET of one encrypted blob ->
// AES-128-CBC decrypt keyed by SHA1(trackID)) is replaced by
// github.com/binozo/go-tiddl, a Go port of oskvr37/tiddl: it resolves the
// playback manifest (BTS or MPEG-DASH), stitches the segments, and yields the
// final audio stream. Everything downstream of the bytes (hash dedup, MinIO
// upload + tags, song row, user link) is unchanged.
//
// Note: the plan named github.com/oskvr37/tiddl, which is a Python package and
// cannot be imported from Go; go-tiddl is its Go equivalent (same auth.json
// format, same download model).

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"net/url"

	tiddl "github.com/binozo/go-tiddl"
	"golang.org/x/oauth2"
)

// TrackFetcher returns the final audio bytes for a Tidal track. It is the
// seam ImportTrack uses instead of fetching and decrypting streams itself;
// tests inject a fake.
type TrackFetcher interface {
	FetchTrackAudio(ctx context.Context, userID int, meta TrackMeta, cfg TidalConfig) ([]byte, error)
}

// tiddlFetcher implements TrackFetcher with the go-tiddl client. One client
// is built per fetch: credentials are per-user, and the client is cheap
// (the underlying HTTP client is reused via the oauth2 transport).
type tiddlFetcher struct {
	DB           *sql.DB
	ClientID     string
	ClientSecret string

	// baseURL overrides the Tidal API base; tests point it at a fake server.
	baseURL *url.URL
}

// NewTiddlFetcher builds the production fetcher. clientID/clientSecret are
// the app's Tidal OAuth credentials (TIDAL_CLIENT_ID/SECRET); when unset the
// library's built-in defaults are used.
func NewTiddlFetcher(db *sql.DB, clientID, clientSecret string) *tiddlFetcher {
	return &tiddlFetcher{DB: db, ClientID: clientID, ClientSecret: clientSecret}
}

// FetchTrackAudio downloads and returns the track's audio bytes.
func (f *tiddlFetcher) FetchTrackAudio(ctx context.Context, userID int, meta TrackMeta, cfg TidalConfig) ([]byte, error) {
	creds, err := GetCredentials(ctx, f.DB, userID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("user %d has no Tidal connection", userID)
		}
		return nil, fmt.Errorf("failed to load tidal credentials: %w", err)
	}

	client, err := f.newClient(creds)
	if err != nil {
		return nil, fmt.Errorf("failed to build tidal client: %w", err)
	}
	defer client.Close()

	stream, err := client.GetTrackStream(ctx, uint64(meta.TrackID), tiddlQuality(cfg.Quality), false)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve track stream: %w", err)
	}

	reader, err := client.DownloadTrackStream(ctx, stream)
	if err != nil {
		return nil, fmt.Errorf("failed to download track stream: %w", err)
	}
	defer reader.Close()

	audio, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("failed to read track stream: %w", err)
	}
	if len(audio) == 0 {
		return nil, fmt.Errorf("track %d stream was empty", meta.TrackID)
	}
	return audio, nil
}

// newClient builds a go-tiddl client for the user's stored OAuth tokens.
// Rotated tokens (Tidal rotates refresh tokens) are persisted back so a
// refresh during an import is not lost when the process exits.
func (f *tiddlFetcher) newClient(creds *Credentials) (*tiddl.Client, error) {
	opts := []tiddl.Option{
		tiddl.WithAuthToken(&oauth2.Token{
			AccessToken:  creds.AccessToken,
			RefreshToken: creds.RefreshToken,
			TokenType:    "Bearer",
			Expiry:       creds.AccessTokenExpiresAt,
		}),
		tiddl.WithTokenChanged(func(t *oauth2.Token) {
			if err := UpdateTokens(context.Background(), f.DB, creds.UserID,
				t.AccessToken, t.RefreshToken, t.Expiry); err != nil {
				// Non-fatal for the download itself; the next refresh will
				// rotate again.
				log.Printf("tidal fetcher: failed to persist rotated tokens for user %d: %v", creds.UserID, err)
			}
		}),
	}
	if f.ClientID != "" && f.ClientSecret != "" {
		opts = append(opts, tiddl.WithClient(f.ClientID, f.ClientSecret))
	}
	if f.baseURL != nil {
		opts = append(opts, tiddl.WithBaseURL(f.baseURL))
	}
	return tiddl.NewClient(opts...)
}

// tiddlQuality maps the user-facing quality to go-tiddl's AudioQuality. The
// ladder must stay consistent with TidalConfig.fileExt(): low/normal produce
// AAC (.m4a), high/max produce FLAC (.flac).
func tiddlQuality(q string) tiddl.AudioQuality {
	switch q {
	case "low":
		return tiddl.Low
	case "normal":
		return tiddl.High
	case "max":
		return tiddl.HiResLossless
	case "high":
		fallthrough
	default:
		return tiddl.Lossless
	}
}
