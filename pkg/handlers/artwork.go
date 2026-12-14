package handlers

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"sync"

	"github.com/go-chi/chi/v5"

	"go-postgres-example/pkg/metadata"
	"go-postgres-example/pkg/storage"
)

// artworkCacheMax bounds the in-process picture cache; entries are small
// (cover images) and songs never change their art, so a bounded
// clear-on-full map is enough for a personal instance.
const artworkCacheMax = 256

// ArtworkHandler streams the cover picture embedded in a song's audio file,
// keyed by its fingerprint hash. The hash doubles as an unguessable
// capability token, so the endpoint needs no auth: <img> tags cannot send
// bearer tokens, and cover art is not sensitive data.
type ArtworkHandler struct {
	DB      *sql.DB
	Storage storage.StorageService

	mu    sync.Mutex
	cache map[string]cachedPicture
}

// NewArtworkHandler builds an ArtworkHandler.
func NewArtworkHandler(db *sql.DB, s storage.StorageService) *ArtworkHandler {
	return &ArtworkHandler{DB: db, Storage: s, cache: make(map[string]cachedPicture)}
}

// ArtworkHandler serves GET /api/artwork/{hash}.
func (h *ArtworkHandler) ArtworkHandler(w http.ResponseWriter, r *http.Request) {
	hash := chi.URLParam(r, "hash")
	if hash == "" {
		http.Error(w, "Missing artwork hash", http.StatusBadRequest)
		return
	}

	if cached, ok := h.cached(hash); ok {
		servePicture(w, cached.mime, cached.data)
		return
	}

	var filePath string
	err := h.DB.QueryRow(
		"SELECT file_path FROM songs WHERE fingerprint_hash = $1", hash,
	).Scan(&filePath)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "No artwork for this song", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("artwork: lookup failed: %v", err)
		http.Error(w, "Failed to load artwork", http.StatusInternalServerError)
		return
	}

	f, err := h.Storage.GetFileStream(r.Context(), filePath)
	if err != nil {
		log.Printf("artwork: storage read failed for %s: %v", hash, err)
		http.Error(w, "No artwork for this song", http.StatusNotFound)
		return
	}
	defer f.Close()

	mime, data, ok := metadata.ExtractPicture(f)
	if !ok {
		http.Error(w, "No artwork for this song", http.StatusNotFound)
		return
	}

	h.store(hash, mime, data)
	servePicture(w, mime, data)
}

func servePicture(w http.ResponseWriter, mime string, data []byte) {
	if mime != "" {
		w.Header().Set("Content-Type", mime)
	} else {
		w.Header().Set("Content-Type", http.DetectContentType(data))
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

// cachedPicture is a cached extract with its MIME type.
type cachedPicture struct {
	mime string
	data []byte
}

func (h *ArtworkHandler) cached(hash string) (cachedPicture, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.cache[hash]
	return p, ok
}

func (h *ArtworkHandler) store(hash, mime string, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.cache) >= artworkCacheMax {
		h.cache = make(map[string]cachedPicture)
	}
	h.cache[hash] = cachedPicture{mime: mime, data: data}
}
