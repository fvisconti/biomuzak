package handlers

import (
	"database/sql"
	"encoding/json"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/db"
	"go-postgres-example/pkg/storage"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

// SongHandler holds the dependencies for the song handlers.
type SongHandler struct {
	DB      *sql.DB
	Cfg     *config.Config
	Storage storage.StorageService
}

// NewSongHandler creates a new SongHandler.
func NewSongHandler(db *sql.DB, cfg *config.Config, s storage.StorageService) *SongHandler {
	return &SongHandler{DB: db, Cfg: cfg, Storage: s}
}

// GetSimilarSongsHandler handles finding songs similar to a given song.
func (h *SongHandler) GetSimilarSongsHandler(w http.ResponseWriter, r *http.Request) {
	songIDStr := chi.URLParam(r, "songID")
	songID, err := strconv.Atoi(songIDStr)
	if err != nil {
		http.Error(w, "Invalid song ID", http.StatusBadRequest)
		return
	}

	// 1. Get the embedding for the query song.
	queryEmbedding, err := db.GetSongEmbedding(h.DB, songID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Embedding not found for the given song", http.StatusNotFound)
		} else {
			http.Error(w, "Failed to get song embedding", http.StatusInternalServerError)
		}
		return
	}

	// 2. Find similar songs in the database. The count is configured via
	// SIMILAR_SONGS_LIMIT (default 3); the query song itself is excluded.
	limit := h.Cfg.SimilarSongsLimit
	if limit < 1 {
		limit = config.DefaultSimilarSongsLimit
	}
	similarSongs, err := db.FindSimilarSongs(h.DB, songID, queryEmbedding, limit)
	if err != nil {
		http.Error(w, "Failed to find similar songs", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(similarSongs)
}

// DeleteSongHandler removes a song's catalog row (admin-only). The audio
// file is NEVER deleted physically: the storage object is intentionally left
// untouched, so the song remains on disk / in object storage and can be
// re-imported. This is an admin-only operation: the catalog is shared, so
// removing the row removes the song for all users. Cascading FKs remove the
// song's user_songs ratings, embeddings, and playlist entries.
func (h *SongHandler) DeleteSongHandler(w http.ResponseWriter, r *http.Request) {
	songIDStr := chi.URLParam(r, "songID")
	songID, err := strconv.Atoi(songIDStr)
	if err != nil {
		http.Error(w, "Invalid song ID", http.StatusBadRequest)
		return
	}

	res, err := h.DB.Exec("DELETE FROM songs WHERE id = $1", songID)
	if err != nil {
		http.Error(w, "Failed to delete song", http.StatusInternalServerError)
		return
	}
	affected, err := res.RowsAffected()
	if err != nil {
		http.Error(w, "Failed to delete song", http.StatusInternalServerError)
		return
	}
	if affected == 0 {
		http.Error(w, "Song not found", http.StatusNotFound)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
