package handlers

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"go-postgres-example/pkg/db"
	"go-postgres-example/pkg/middleware"
	"go-postgres-example/pkg/serato"
)

// ExportSeratoCrateHandler serves a playlist as a Serato portable crate
// file. ?base= is the absolute path on the DJ's machine where the library
// root is mirrored (e.g. /Volumes/toblerone/Playlists); each stored
// file_path is prefixed with the volume-relative subpath under it. Serato
// reads the dropped .crate from <volume root>/_Serato_/Subcrates/ when the
// volume is connected, so the paths must resolve on that volume.
func (h *PlaylistHandler) ExportSeratoCrateHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := middleware.GetUserIDFromContext(r.Context()); !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	playlistIDStr := chi.URLParam(r, "playlistID")
	playlistID, err := strconv.Atoi(playlistIDStr)
	if err != nil {
		http.Error(w, "Invalid playlist ID", http.StatusBadRequest)
		return
	}

	// Validate the base before any DB work: a bad request should not
	// consume a query.
	_, sub, verr := serato.VolumeRoot(r.URL.Query().Get("base"))
	if verr != nil {
		http.Error(w, fmt.Sprintf("Invalid base path: %v", verr), http.StatusBadRequest)
		return
	}

	playlist, err := db.GetPlaylistByID(h.DB, playlistID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Playlist not found", http.StatusNotFound)
			return
		}
		http.Error(w, "Failed to get playlist", http.StatusInternalServerError)
		return
	}

	// The export keeps the playlist's persisted order (same rule as the
	// read handler: the stored sort key decides) and reads only file paths
	// — the full 15-column song rows are not needed.
	filePaths, err := db.GetPlaylistSongFilePaths(h.DB, playlistID, playlist.SortKey)
	if err != nil {
		http.Error(w, "Failed to get playlist songs", http.StatusInternalServerError)
		return
	}

	tracks := make([]string, 0, len(filePaths))
	for _, rawPath := range filePaths {
		filePath := strings.TrimPrefix(rawPath, "/")
		if filePath == "" {
			continue
		}
		tracks = append(tracks, sub+filePath)
	}

	data := serato.Crate{Tracks: tracks}.Encode()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.crate"`,
		serato.SanitizeCrateName(playlist.Name)))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if _, err := w.Write(data); err != nil {
		// The client went away mid-download; nothing more to do.
		return
	}
}
