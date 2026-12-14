package handlers

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/middleware"
	"go-postgres-example/pkg/storage"
	"go-postgres-example/pkg/tidal"

	"github.com/go-chi/chi/v5"
)

// TidalHandler handles Tidal pairing, browsing, and import.
type TidalHandler struct {
	DB       *sql.DB
	Cfg      *config.Config
	Storage  storage.StorageService
	Auth     *tidal.AuthClient
	Client   *tidal.Client
	Importer *tidal.Importer

	// pendingPKCE holds in-flight authorization-code logins, keyed by state.
	pendingMu   sync.Mutex
	pendingPKCE map[string]*pendingPKCE

	// pendingDevice holds in-flight device authorizations, keyed by pair id.
	devicePairMu  sync.Mutex
	pendingDevice map[string]*devicePair

	// seams for tests: replace the network boundaries of the device flow
	initiateDeviceAuth func(ctx context.Context, clientID, clientSecret string) (*tidal.DeviceAuthRequest, error)
	waitForDeviceAuth  func(ctx context.Context, clientID, clientSecret string, req *tidal.DeviceAuthRequest) (*tidal.TokenResponse, error)
}

type pendingPKCE struct {
	verifier  string
	userID    int
	expiresAt time.Time
}

// pkceTTL bounds how long a login may sit unapproved.
const pkceTTL = 10 * time.Minute

// NewTidalHandler builds a TidalHandler.
func NewTidalHandler(db *sql.DB, cfg *config.Config, s storage.StorageService) *TidalHandler {
	auth := tidal.NewAuthClient(cfg.TidalClientID, cfg.TidalClientSecret, db)
	client := tidal.NewClient(auth)
	importer := tidal.NewImporter(client, db, s, cfg.TidalClientID, cfg.TidalClientSecret)
	return &TidalHandler{
		DB:            db,
		Cfg:           cfg,
		Storage:       s,
		Auth:          auth,
		Client:        client,
		Importer:      importer,
		pendingPKCE:   make(map[string]*pendingPKCE),
		pendingDevice: make(map[string]*devicePair),
	}
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// ---- Pairing ----

// PairStartHandler initiates the device authorization flow.
// pairingDisabled responds 503 when the operator gate is off.
func (h *TidalHandler) pairingDisabled(w http.ResponseWriter) bool {
	if h.Cfg.TidalPairingEnabled {
		return false
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{
		"error": "Tidal pairing is disabled on this server",
	})
	return true
}

func (h *TidalHandler) TidalLoginHandler(w http.ResponseWriter, r *http.Request) {
	if h.pairingDisabled(w) {
		return
	}
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Unauthorized"})
		return
	}
	verifier, challenge, err := tidal.GeneratePKCE()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "PKCE generation failed"})
		return
	}
	stateBuf := make([]byte, 16)
	if _, err := rand.Read(stateBuf); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "state generation failed"})
		return
	}
	state := hex.EncodeToString(stateBuf)

	h.pendingMu.Lock()
	h.prunePKCELocked()
	h.pendingPKCE[state] = &pendingPKCE{verifier: verifier, userID: userID, expiresAt: time.Now().Add(pkceTTL)}
	h.pendingMu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "tidal_pkce",
		Value:    state,
		Path:     "/api/tidal",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(pkceTTL.Seconds()),
	})

	var scopes []string
	for _, sc := range strings.Fields(h.Cfg.TidalScopes) {
		scopes = append(scopes, sc)
	}
	url := h.Auth.BuildAuthorizeURL(h.Cfg.TidalRedirectURI, scopes, challenge, state)
	writeJSON(w, http.StatusOK, map[string]string{"url": url})
}

// TidalCallbackHandler receives Tidal's redirect after the user approves the
// login. It is unauthenticated by design (the browser arrives from Tidal);
// the planted cookie plus the one-time state map identify the session.
func (h *TidalHandler) TidalCallbackHandler(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("tidal_pkce")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Missing PKCE cookie"})
		return
	}
	h.pendingMu.Lock()
	entry, ok := h.pendingPKCE[cookie.Value]
	if ok {
		delete(h.pendingPKCE, cookie.Value)
	}
	h.pendingMu.Unlock()
	if !ok || time.Now().After(entry.expiresAt) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown or expired login state"})
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		http.Redirect(w, r, "/tidal?error=denied", http.StatusFound)
		return
	}

	tr, err := h.Auth.ExchangeAuthCode(r.Context(), code, entry.verifier, h.Cfg.TidalRedirectURI)
	if err != nil {
		http.Redirect(w, r, "/tidal?error=exchange", http.StatusFound)
		return
	}

	creds := &tidal.Credentials{
		UserID:               entry.userID,
		AccessToken:          tr.AccessToken,
		RefreshToken:         tr.RefreshToken,
		AccessTokenExpiresAt: time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second),
	}
	if err := tidal.UpsertCredentials(r.Context(), h.DB, creds); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to store credentials"})
		return
	}
	http.Redirect(w, r, "/tidal?connected=1", http.StatusFound)
}

func (h *TidalHandler) StatusHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	creds, err := tidal.GetCredentials(r.Context(), h.DB, userID)
	if err != nil {
		if err == sql.ErrNoRows {
			cfg, _ := tidal.GetConfig(r.Context(), h.DB, userID)
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"connected": false,
				"config":    cfg,
			})
			return
		}
		http.Error(w, "Failed to load Tidal status", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"connected":     true,
		"tidalUsername": creds.TidalUsername,
		"expiresAt":     creds.AccessTokenExpiresAt,
		"config":        creds.Config,
	})
}

// SettingsHandler persists the user's Tidal config.
func (h *TidalHandler) SettingsHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var cfg tidal.TidalConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	validated, err := cfg.Validate()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Ensure a credentials row exists so we can attach the config.
	if _, err := tidal.GetCredentials(r.Context(), h.DB, userID); err == sql.ErrNoRows {
		// No connection yet: create a placeholder row so config persists.
		placeholder := &tidal.Credentials{
			UserID:               userID,
			AccessToken:          "",
			RefreshToken:         "",
			AccessTokenExpiresAt: time.Now(),
			Config:               validated,
		}
		if err := tidal.UpsertCredentials(r.Context(), h.DB, placeholder); err != nil {
			http.Error(w, "Failed to save settings", http.StatusInternalServerError)
			return
		}
	} else if err != nil {
		http.Error(w, "Failed to save settings", http.StatusInternalServerError)
		return
	}

	if err := tidal.SaveConfig(r.Context(), h.DB, userID, validated); err != nil {
		http.Error(w, "Failed to save settings", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"config": validated})
}

// DisconnectHandler removes the user's Tidal connection.
func (h *TidalHandler) DisconnectHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if err := tidal.DeleteCredentials(r.Context(), h.DB, userID); err != nil {
		http.Error(w, "Failed to disconnect", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "disconnected"})
}

// ---- Browse ----

// LibraryHandler returns the user's Tidal library (tracks/albums/playlists).
func (h *TidalHandler) LibraryHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	kind := chi.URLParam(r, "kind")
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}

	var (
		page *tidal.Page
		err  error
	)
	switch kind {
	case "tracks":
		page, err = h.Client.GetLibraryTracks(r.Context(), userID, offset, limit)
	case "albums":
		page, err = h.Client.GetLibraryAlbums(r.Context(), userID, offset, limit)
	case "playlists":
		page, err = h.Client.GetLibraryPlaylists(r.Context(), userID, offset, limit)
	default:
		http.Error(w, "Invalid kind", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "Failed to fetch Tidal library", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// AlbumHandler returns an album and its tracks.
func (h *TidalHandler) AlbumHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	albumID, err := strconv.Atoi(chi.URLParam(r, "albumID"))
	if err != nil {
		http.Error(w, "Invalid album ID", http.StatusBadRequest)
		return
	}
	album, err := h.Client.GetAlbum(r.Context(), userID, albumID)
	if err != nil {
		http.Error(w, "Failed to fetch album", http.StatusBadGateway)
		return
	}
	tracks, err := h.Client.GetAlbumTracks(r.Context(), userID, albumID, 0, 100)
	if err != nil {
		http.Error(w, "Failed to fetch album tracks", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"album":  album,
		"tracks": tracks.Items,
	})
}

// PlaylistHandler returns a playlist and its tracks.
func (h *TidalHandler) PlaylistHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	playlistID, err := strconv.Atoi(chi.URLParam(r, "playlistID"))
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}
	pl, err := h.Client.GetPlaylist(r.Context(), userID, playlistID)
	if err != nil {
		http.Error(w, "Failed to fetch playlist", http.StatusBadGateway)
		return
	}
	tracks, err := h.Client.GetPlaylistTracks(r.Context(), userID, playlistID, 0, 200)
	if err != nil {
		http.Error(w, "Failed to fetch playlist tracks", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"playlist": pl,
		"tracks":   tracks.Items,
	})
}

// ---- Import ----

// ImportRequest is the body for POST /api/tidal/import.
type ImportRequest struct {
	Tracks       []tidal.TrackMeta  `json:"tracks"`
	PlaylistName string             `json:"playlist_name"`
	Config       *tidal.TidalConfig `json:"config,omitempty"`
}

// startImportJob applies E3b source-genre matching and launches a detached
// batch import for the given tracks. Shared by the browse-based import and
// the link-paste import (E5).
func (h *TidalHandler) startImportJob(ctx context.Context, userID int, tracks []tidal.TrackMeta, playlistName string, reqCfg *tidal.TidalConfig) (string, error) {
	cfg, err := tidal.GetConfig(ctx, h.DB, userID)
	if err != nil {
		return "", fmt.Errorf("failed to load tidal config: %w", err)
	}
	if reqCfg != nil {
		if v, err := reqCfg.Validate(); err == nil {
			cfg = v
		}
	}

	jobID := tidal.NewJobID()

	// E3b: resolve the genre catalogue match for the source name once, before
	// the job starts, so every imported song inherits it. Non-fatal: the import
	// proceeds without an inferred genre when the match fails.
	if playlistName != "" {
		if _, err := h.Importer.ApplySourceGenre(ctx, tracks, playlistName); err != nil {
			log.Printf("genre match for import source %q failed: %v", playlistName, err)
		}
	}

	// importTrack closure: import + optionally add to playlist.
	importTrack := func(ctx context.Context, uid int, meta tidal.TrackMeta, c tidal.TidalConfig) (*tidal.ImportResult, error) {
		res, err := h.Importer.ImportTrack(ctx, uid, meta, c)
		if err != nil {
			return nil, err
		}
		if playlistName != "" {
			if err := h.Importer.AddToPlaylist(ctx, uid, res.SongID, playlistName); err != nil {
				// Non-fatal: track is imported even if playlist add fails.
				_ = err
			}
		}
		return res, nil
	}

	// Use a detached context so the job outlives the HTTP request.
	job := tidal.RunBatch(context.Background(), jobID, userID, tracks, cfg, importTrack)
	_ = job
	return jobID, nil
}

// ImportHandler starts a batch import job.
func (h *TidalHandler) ImportHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req ImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if len(req.Tracks) == 0 {
		http.Error(w, "No tracks to import", http.StatusBadRequest)
		return
	}

	jobID, err := h.startImportJob(r.Context(), userID, req.Tracks, req.PlaylistName, req.Config)
	if err != nil {
		log.Printf("start import job: %v", err)
		http.Error(w, "Failed to start import", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"jobId": jobID})
}

// LinkImportRequest is the body for POST /api/tidal/import/link (E5).
type LinkImportRequest struct {
	URL string `json:"url"`
}

// resolveLink maps a parsed Tidal link to importable tracks plus the source
// name (album/playlist title) used for E3b genre matching.
func (h *TidalHandler) resolveLink(ctx context.Context, userID int, link *tidal.TidalLink) ([]tidal.TrackMeta, string, error) {
	switch link.Type {
	case tidal.LinkTrack:
		id, err := strconv.Atoi(link.ID)
		if err != nil {
			return nil, "", fmt.Errorf("invalid track id: %w", err)
		}
		res, err := h.Client.GetTrack(ctx, userID, id)
		if err != nil {
			return nil, "", err
		}
		return resourcesToMetas([]tidal.Resource{*res}), "", nil
	case tidal.LinkAlbum:
		id, err := strconv.Atoi(link.ID)
		if err != nil {
			return nil, "", fmt.Errorf("invalid album id: %w", err)
		}
		album, err := h.Client.GetAlbum(ctx, userID, id)
		if err != nil {
			return nil, "", err
		}
		items, err := h.fetchAllPage(func(offset, limit int) (*tidal.Page, error) {
			return h.Client.GetAlbumTracks(ctx, userID, id, offset, limit)
		})
		if err != nil {
			return nil, "", err
		}
		return resourcesToMetas(items), album.Title, nil
	case tidal.LinkPlaylist:
		pl, err := h.Client.GetPlaylistByURLID(ctx, userID, link.ID)
		if err != nil {
			return nil, "", err
		}
		items, err := h.fetchAllPage(func(offset, limit int) (*tidal.Page, error) {
			return h.Client.GetPlaylistTracksByURLID(ctx, userID, link.ID, offset, limit)
		})
		if err != nil {
			return nil, "", err
		}
		return resourcesToMetas(items), pl.Title, nil
	}
	return nil, "", fmt.Errorf("unsupported link type")
}

// fetchAllPage pages through a Tidal list endpoint, capped so a pathological
// totalNumItems cannot loop the import forever.
func (h *TidalHandler) fetchAllPage(page func(offset, limit int) (*tidal.Page, error)) ([]tidal.Resource, error) {
	const pageSize = 500
	const maxTotal = 2000

	var all []tidal.Resource
	offset := 0
	for len(all) < maxTotal {
		p, err := page(offset, pageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, p.Items...)
		offset += len(p.Items)
		if len(p.Items) == 0 || offset >= p.TotalNumItems {
			break
		}
	}
	return all, nil
}

// resourcesToMetas converts Tidal resources to import metadata, skipping
// video items (not music).
func resourcesToMetas(items []tidal.Resource) []tidal.TrackMeta {
	out := make([]tidal.TrackMeta, 0, len(items))
	for _, it := range items {
		if it.IsVideo {
			continue
		}
		out = append(out, tidal.TrackMeta{
			TrackID: it.ID,
			Title:   it.Title,
			Artist:  it.ArtistName,
			Album:   it.AlbumName,
			Year:    it.Year,
		})
	}
	return out
}

// LinkImportHandler resolves a pasted Tidal track/album/playlist URL and
// starts the same batch import as the browse flow (E5).
func (h *TidalHandler) LinkImportHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req LinkImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	link, err := tidal.ParseTidalURL(req.URL)
	if err != nil {
		http.Error(w, "Not a recognized Tidal link (track, album, or playlist)", http.StatusBadRequest)
		return
	}

	tracks, playlistName, err := h.resolveLink(r.Context(), userID, link)
	if err != nil {
		if errors.Is(err, tidal.ErrNotConnected) {
			http.Error(w, "Not connected to Tidal", http.StatusServiceUnavailable)
			return
		}
		log.Printf("tidal link resolve failed: %v", err)
		http.Error(w, "Failed to resolve Tidal link", http.StatusBadGateway)
		return
	}
	if len(tracks) == 0 {
		http.Error(w, "No importable tracks found in link", http.StatusNotFound)
		return
	}

	jobID, err := h.startImportJob(r.Context(), userID, tracks, playlistName, nil)
	if err != nil {
		log.Printf("start import job: %v", err)
		http.Error(w, "Failed to start import", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"jobId": jobID})
}

// ImportStatusHandler returns the status of an import job.
func (h *TidalHandler) ImportStatusHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	jobID := r.URL.Query().Get("jobId")
	job, exists := tidal.GetImportJob(jobID)
	if !exists {
		http.Error(w, "Job not found", http.StatusNotFound)
		return
	}
	if job.UserID != userID {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, job.Snapshot())
}

// prunePKCELocked drops expired login states; caller holds pendingMu.
func (h *TidalHandler) prunePKCELocked() {
	now := time.Now()
	for k, v := range h.pendingPKCE {
		if now.After(v.expiresAt) {
			delete(h.pendingPKCE, k)
		}
	}
}
