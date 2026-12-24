package handlers

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"

	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/db"
	"go-postgres-example/pkg/models"
	"go-postgres-example/pkg/storage"
)

// maxDownloadPrefetch bounds DOWNLOAD_PREFETCH even if configured absurdly.
const maxDownloadPrefetch = 16

// downloadSongsRequest is the body for POST /api/songs/download.
type downloadSongsRequest struct {
	SongIDs []int `json:"song_ids"`
}

// DownloadSongsHandler zips the requested songs and streams them as one
// archive, so a library or playlist selection leaves the browser as a single
// download instead of one request per song. The catalog is shared (prime
// directive 1): any authenticated user may download any song, exactly like
// the single-song download route. The selection size is capped by
// MAX_ARCHIVE_SONGS so an oversized archive is never built. Songs missing
// from the catalog are skipped; a selection where nothing exists is a 404
// rather than an empty archive.
func (h *SongHandler) DownloadSongsHandler(w http.ResponseWriter, r *http.Request) {
	var req downloadSongsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if len(req.SongIDs) == 0 {
		http.Error(w, "No songs selected", http.StatusBadRequest)
		return
	}
	limit := config.DefaultMaxArchiveSongs
	if h.Cfg != nil && h.Cfg.MaxArchiveSongs > 0 {
		limit = h.Cfg.MaxArchiveSongs
	}
	if len(req.SongIDs) > limit {
		http.Error(w, fmt.Sprintf("Too many songs selected (max %d)", limit), http.StatusBadRequest)
		return
	}

	songs, err := db.GetSongsByIDs(h.DB, req.SongIDs)
	if err != nil {
		log.Printf("songs download: lookup failed: %v", err)
		http.Error(w, "Failed to load songs", http.StatusInternalServerError)
		return
	}

	// Resolve the selection before writing any header: an all-missing
	// selection must still be able to answer 404.
	found := make([]*models.Song, 0, len(req.SongIDs))
	for _, id := range req.SongIDs {
		if song, ok := songs[id]; ok {
			found = append(found, song)
		}
	}
	if len(found) == 0 {
		http.Error(w, "No songs found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="songs.zip"`)

	zw := zip.NewWriter(w)
	streams := openAudioStreams(r.Context(), h.Storage, found, downloadPrefetchDepth(h.Cfg))
	for _, song := range found {
		item, ok := <-streams
		if !ok {
			break
		}
		if item.err != nil {
			// A missing or unreadable file must not sink the whole archive;
			// the playlist download behaves the same way.
			log.Printf("songs download: song %d: %v", song.ID, item.err)
			continue
		}
		if err := writeSongStreamToZip(zw, item.stream, song); err != nil {
			log.Printf("songs download: song %d: %v", song.ID, err)
		}
	}
	if err := zw.Close(); err != nil {
		log.Printf("songs download: finalize zip: %v", err)
	}
}

// downloadPrefetchDepth resolves the bounded stream prefetch depth.
func downloadPrefetchDepth(cfg *config.Config) int {
	depth := config.DefaultDownloadPrefetch
	if cfg != nil && cfg.DownloadPrefetch > 0 {
		depth = cfg.DownloadPrefetch
	}
	if depth > maxDownloadPrefetch {
		depth = maxDownloadPrefetch
	}
	return depth
}

// audioStream is one prefetched file stream (or the error opening it).
type audioStream struct {
	stream storage.ReadSeekCloser
	err    error
}

// openAudioStreams opens the selected files in order on one goroutine and
// buffers up to depth opened streams so the next object-store open overlaps
// with copying the current one. Bounded by depth — never by selection size.
func openAudioStreams(ctx context.Context, st storage.StorageService, songs []*models.Song, depth int) <-chan audioStream {
	if depth < 1 {
		depth = 1
	}
	out := make(chan audioStream, depth)
	go func() {
		defer close(out)
		for _, song := range songs {
			stream, err := st.GetFileStream(ctx, song.FilePath)
			select {
			case out <- audioStream{stream: stream, err: err}:
			case <-ctx.Done():
				if stream != nil {
					stream.Close()
				}
				return
			}
		}
	}()
	return out
}

// writeSongStreamToZip adds one song's already-open audio stream to the
// archive under an "Artist - Title" name. Audio is stored (not deflated)
// because it is already compressed, and the stream is closed when done.
func writeSongStreamToZip(zw *zip.Writer, stream storage.ReadSeekCloser, song *models.Song) error {
	defer stream.Close()
	entry, err := zw.CreateHeader(&zip.FileHeader{
		Name:   fmt.Sprintf("%s - %s%s", song.Artist, song.Title, filepath.Ext(song.FilePath)),
		Method: zip.Store,
	})
	if err != nil {
		return fmt.Errorf("create zip entry: %w", err)
	}
	if _, err := io.Copy(entry, stream); err != nil {
		return fmt.Errorf("copy audio: %w", err)
	}
	return nil
}
