package handlers

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/db"
	"go-postgres-example/pkg/middleware"
	"go-postgres-example/pkg/models"
	"go-postgres-example/pkg/storage"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/go-chi/chi/v5"
)

// PlaylistHandler holds the dependencies for the playlist handlers.
type PlaylistHandler struct {
	DB      *sql.DB
	Cfg     *config.Config
	Storage storage.StorageService
}

// NewPlaylistHandler creates a new PlaylistHandler.
func NewPlaylistHandler(db *sql.DB, cfg *config.Config, s storage.StorageService) *PlaylistHandler {
	return &PlaylistHandler{DB: db, Cfg: cfg, Storage: s}
}

// CreatePlaylistRequest defines the structure for the create playlist request.
type CreatePlaylistRequest struct {
	Name string `json:"name"`
}

// CreatePlaylistHandler handles the creation of a new playlist.
func (h *PlaylistHandler) CreatePlaylistHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
		return
	}
	var req CreatePlaylistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.Name == "" {
		http.Error(w, "Playlist name cannot be empty", http.StatusBadRequest)
		return
	}

	playlist, err := db.CreatePlaylist(h.DB, userID, req.Name)
	if err != nil {
		http.Error(w, "Failed to create playlist", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(playlist)
}

// GetUserPlaylistsHandler handles fetching all playlists for the authenticated user.
func (h *PlaylistHandler) GetUserPlaylistsHandler(w http.ResponseWriter, r *http.Request) {
	playlists, err := db.GetAllPlaylists(h.DB)
	if err != nil {
		http.Error(w, "Failed to get playlists", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(playlists)
}

// GetPlaylistHandler handles fetching a single playlist with its songs.
func (h *PlaylistHandler) GetPlaylistHandler(w http.ResponseWriter, r *http.Request) {
	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	playlist, err := db.GetPlaylistByID(h.DB, playlistID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Playlist not found", http.StatusNotFound)
		} else {
			http.Error(w, "Failed to get playlist", http.StatusInternalServerError)
		}
		return
	}

	sortBy := r.URL.Query().Get("sort_by")
	if sortBy == "" {
		// No explicit override: the playlist's persisted sort key decides.
		sortBy = playlist.SortKey
	}
	songs, err := db.GetPlaylistSongs(h.DB, playlistID, sortBy)
	if err != nil {
		http.Error(w, "Failed to get playlist songs", http.StatusInternalServerError)
		return
	}

	fullPlaylist := models.FullPlaylist{
		ID:        playlist.ID,
		UserID:    playlist.UserID,
		Name:      playlist.Name,
		CreatedAt: playlist.CreatedAt,
		UpdatedAt: playlist.UpdatedAt,
		SortKey:   playlist.SortKey,
		OwnerName: playlist.OwnerName,
		Songs:     songs,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(fullPlaylist)
}

// UpdatePlaylistRequest defines the structure for the update playlist request.
// Both fields are optional; at least one must be set.
type UpdatePlaylistRequest struct {
	Name    string `json:"name"`
	SortKey string `json:"sort_key"`
}

// UpdatePlaylistHandler handles updating a playlist's name and/or sort key.
func (h *PlaylistHandler) UpdatePlaylistHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
		return
	}

	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	var req UpdatePlaylistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.Name == "" && req.SortKey == "" {
		http.Error(w, "Nothing to update: provide a name and/or sort_key", http.StatusBadRequest)
		return
	}

	nameField := sql.NullString{}
	if req.Name != "" {
		nameField = sql.NullString{String: req.Name, Valid: true}
	}
	sortField := sql.NullString{}
	if req.SortKey != "" {
		sortField = sql.NullString{String: req.SortKey, Valid: true}
	}

	err = db.UpdatePlaylistFields(h.DB, userID, playlistID, nameField, sortField)
	if err != nil {
		if db.IsInvalidPlaylistSortKey(err) {
			http.Error(w, "Invalid sort key (allowed: added_at, title, artist, position)", http.StatusBadRequest)
		} else if err == sql.ErrNoRows {
			http.Error(w, "Playlist not found or you don't have permission to update it", http.StatusNotFound)
		} else {
			http.Error(w, "Failed to update playlist", http.StatusInternalServerError)
		}
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"message": "Playlist updated successfully"})
}

// DeletePlaylistHandler handles deleting a playlist.
func (h *PlaylistHandler) DeletePlaylistHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
		return
	}

	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	err = db.DeletePlaylist(h.DB, userID, playlistID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Playlist not found or you don't have permission to delete it", http.StatusNotFound)
		} else {
			http.Error(w, "Failed to delete playlist", http.StatusInternalServerError)
		}
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"message": "Playlist deleted successfully"})
}

// AddSongToPlaylistRequest defines the structure for adding a song to a playlist.
type AddSongToPlaylistRequest struct {
	SongID   int `json:"song_id"`
	Position int `json:"position"` // Optional, defaults to end if 0 or less
}

// AddSongToPlaylistHandler handles adding a song to a playlist.
func (h *PlaylistHandler) AddSongToPlaylistHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
		return
	}

	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	_, err = db.GetOwnedPlaylistByID(h.DB, userID, playlistID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Playlist not found", http.StatusNotFound)
		} else {
			http.Error(w, "Failed to verify playlist", http.StatusInternalServerError)
		}
		return
	}

	var req AddSongToPlaylistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.SongID <= 0 {
		http.Error(w, "Invalid song ID", http.StatusBadRequest)
		return
	}

	err = db.AddSongToPlaylist(h.DB, playlistID, req.SongID, req.Position)
	if err != nil {
		http.Error(w, "Failed to add song to playlist", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"message": "Song added to playlist successfully"})
}

// AddSongsToPlaylistRequest is the body for POST /api/playlists/{id}/songs/batch.
type AddSongsToPlaylistRequest struct {
	SongIDs []int `json:"song_ids"`
}

// AddSongsToPlaylistHandler appends a selection of songs to an owned
// playlist in one request (and one transaction), preserving selection order
// and deduping repeated ids. Ownership guard matches single-song add.
func (h *PlaylistHandler) AddSongsToPlaylistHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
		return
	}

	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	var req AddSongsToPlaylistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Validate and dedupe before any DB work: empty or invalid selections
	// never touch the database. Selection order is preserved.
	seen := make(map[int]bool, len(req.SongIDs))
	songIDs := make([]int, 0, len(req.SongIDs))
	for _, id := range req.SongIDs {
		if id <= 0 {
			http.Error(w, "Invalid song ID", http.StatusBadRequest)
			return
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		songIDs = append(songIDs, id)
	}
	if len(songIDs) == 0 {
		http.Error(w, "No songs selected", http.StatusBadRequest)
		return
	}

	_, err = db.GetOwnedPlaylistByID(h.DB, userID, playlistID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Playlist not found", http.StatusNotFound)
		} else {
			http.Error(w, "Failed to verify playlist", http.StatusInternalServerError)
		}
		return
	}

	added, skipped, err := db.AddSongsToPlaylist(h.DB, playlistID, songIDs)
	if err != nil {
		log.Printf("playlist %d batch add: %v", playlistID, err)
		http.Error(w, "Failed to add songs to playlist", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Songs added to playlist successfully",
		"added":   added,
		"skipped": skipped,
	})
}

// PlaylistMembershipRequest is the body for POST /api/playlists/membership.
type PlaylistMembershipRequest struct {
	SongIDs []int `json:"song_ids"`
}

// PlaylistMembershipHandler reports which of the caller's own playlists
// already contain any of the selected songs, so the client can flag
// already-present selections before adding them.
func (h *PlaylistHandler) PlaylistMembershipHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
		return
	}

	var req PlaylistMembershipRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	seen := make(map[int]bool, len(req.SongIDs))
	songIDs := make([]int, 0, len(req.SongIDs))
	for _, id := range req.SongIDs {
		if id <= 0 {
			http.Error(w, "Invalid song ID", http.StatusBadRequest)
			return
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		songIDs = append(songIDs, id)
	}
	if len(songIDs) == 0 {
		http.Error(w, "No songs selected", http.StatusBadRequest)
		return
	}

	memberships, err := db.PlaylistsContainingSongs(h.DB, userID, songIDs)
	if err != nil {
		log.Printf("playlist membership: %v", err)
		http.Error(w, "Failed to load playlist membership", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"memberships": memberships})
}

// RemoveSongFromPlaylistHandler handles removing a song from a playlist.
func (h *PlaylistHandler) RemoveSongFromPlaylistHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
		return
	}

	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	_, err = db.GetOwnedPlaylistByID(h.DB, userID, playlistID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Playlist not found", http.StatusNotFound)
		} else {
			http.Error(w, "Failed to verify playlist", http.StatusInternalServerError)
		}
		return
	}

	songIDStr := chi.URLParam(r, "songID")
	songID, err := strconv.Atoi(songIDStr)
	if err != nil {
		http.Error(w, "Invalid song ID", http.StatusBadRequest)
		return
	}

	err = db.RemoveSongFromPlaylist(h.DB, playlistID, songID)
	if err != nil {
		http.Error(w, "Failed to remove song from playlist", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"message": "Song removed from playlist successfully"})
}

// ReorderPlaylistSongsRequest represents the request body for reordering songs
type ReorderPlaylistSongsRequest struct {
	SongID      int `json:"song_id"`
	NewPosition int `json:"new_position"`
}

// ReorderPlaylistSongsHandler handles reordering songs within a playlist
func (h *PlaylistHandler) ReorderPlaylistSongsHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
		return
	}

	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	var req ReorderPlaylistSongsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Verify ownership first
	_, err = db.GetOwnedPlaylistByID(h.DB, userID, playlistID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Playlist not found", http.StatusNotFound)
		} else {
			http.Error(w, "Database error", http.StatusInternalServerError)
		}
		return
	}

	// Re-use AddSongToPlaylist logic but it handles reordering correctly because it deletes and re-inserts
	if err := db.AddSongToPlaylist(h.DB, playlistID, req.SongID, req.NewPosition); err != nil {
		log.Printf("Failed to reorder song: %v", err)
		http.Error(w, "Failed to reorder song", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"message": "Playlist reordered successfully"})
}

// ReorderPlaylistOrderRequest carries the full song order of a playlist.
type ReorderPlaylistOrderRequest struct {
	SongIDs []int `json:"song_ids"`
}

// ReorderPlaylistOrderHandler persists a complete song order for a playlist.
// Unlike the single-song reorder endpoint, the provided list must contain
// exactly the playlist's songs, so the display order and stored positions
// always agree (used by the GUI after drag-reorder from a sorted view).
func (h *PlaylistHandler) ReorderPlaylistOrderHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
		return
	}

	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	var req ReorderPlaylistOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if len(req.SongIDs) == 0 {
		http.Error(w, "song_ids is required", http.StatusBadRequest)
		return
	}

	// Verify ownership first
	if _, err := db.GetOwnedPlaylistByID(h.DB, userID, playlistID); err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Playlist not found", http.StatusNotFound)
		} else {
			http.Error(w, "Database error", http.StatusInternalServerError)
		}
		return
	}

	if err := db.ReorderPlaylistSongs(h.DB, playlistID, req.SongIDs); err != nil {
		if errors.Is(err, db.ErrPlaylistOrderMismatch) {
			http.Error(w, "Order does not match the playlist's songs", http.StatusBadRequest)
		} else {
			log.Printf("Failed to reorder playlist: %v", err)
			http.Error(w, "Failed to reorder playlist", http.StatusInternalServerError)
		}
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"message": "Playlist order saved"})
}

// DownloadPlaylistHandler zips and serves the songs in a playlist
func (h *PlaylistHandler) DownloadPlaylistHandler(w http.ResponseWriter, r *http.Request) {
	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	playlist, err := db.GetPlaylistByID(h.DB, playlistID)
	if err != nil {
		http.Error(w, "Playlist not found", http.StatusNotFound)
		return
	}

	songs, err := db.GetPlaylistSongs(h.DB, playlistID, "")
	if err != nil {
		http.Error(w, "Failed to get playlist songs", http.StatusInternalServerError)
		return
	}

	// Set headers for zip download
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fmt.Sprintf("playlist_%s.zip", playlist.Name)))

	zw := zip.NewWriter(w)
	defer zw.Close()

	for _, song := range songs {
		fileStream, err := h.Storage.GetFileStream(r.Context(), song.FilePath)
		if err != nil {
			log.Printf("Failed to get file stream for song %d: %v", song.ID, err)
			continue
		}

		// Create file in zip — Store, not Deflate: audio is already
		// compressed, so compression burns CPU for ~0% size gain.
		filename := fmt.Sprintf("%s - %s%s", song.Artist, song.Title, filepath.Ext(song.FilePath))
		f, err := zw.CreateHeader(&zip.FileHeader{Name: filename, Method: zip.Store})
		if err != nil {
			log.Printf("Failed to create zip entry for song %d: %v", song.ID, err)
			fileStream.Close()
			continue
		}

		_, err = io.Copy(f, fileStream)
		fileStream.Close()
		if err != nil {
			log.Printf("Failed to copy song %d to zip: %v", song.ID, err)
			continue
		}
	}
}
