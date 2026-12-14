package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/db"
	"go-postgres-example/pkg/metadata"
	"go-postgres-example/pkg/middleware"
	"go-postgres-example/pkg/storage"
)

// importRetentionTTL is how long a finished import job stays queryable
// before the store evicts it (same rationale as backfillRetentionTTL).
const importRetentionTTL = 1 * time.Hour

// importWorkers is how many files are ingested (and how many embeddings are
// generated) concurrently. The audio-processor runs one worker process per
// concurrent request, so this matches its worker count.
const importWorkers = 4

// ImportJob tracks an in-flight folder-import job.
type ImportJob struct {
	ID          string `json:"id"`
	Root        string `json:"root"`
	Total       int    `json:"total"`
	Processed   int    `json:"processed"`
	Failed      int    `json:"failed"`
	ToEmbed     int    `json:"to_embed"`
	Embedded    int    `json:"embedded"`
	EmbedFailed int    `json:"embed_failed"`
	Current     string `json:"current"`
	Status      string `json:"status"` // running | done | cancelled

	finishedAt time.Time
	cancel     context.CancelFunc

	mu sync.Mutex
}

func (j *ImportJob) incProcessed() {
	j.mu.Lock()
	j.Processed++
	j.mu.Unlock()
}

func (j *ImportJob) incFailed() {
	j.mu.Lock()
	j.Failed++
	j.mu.Unlock()
}

func (j *ImportJob) incEmbedded() {
	j.mu.Lock()
	j.Embedded++
	j.mu.Unlock()
}

func (j *ImportJob) incEmbedFailed() {
	j.mu.Lock()
	j.EmbedFailed++
	j.mu.Unlock()
}

func (j *ImportJob) setToEmbed(n int) {
	j.mu.Lock()
	j.ToEmbed = n
	j.mu.Unlock()
}

func (j *ImportJob) setCurrent(path string) {
	j.mu.Lock()
	j.Current = path
	j.mu.Unlock()
}

func (j *ImportJob) finish(status string) {
	j.mu.Lock()
	j.Status = status
	j.Current = ""
	j.finishedAt = time.Now()
	j.mu.Unlock()
}

func (j *ImportJob) isRunning() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Status == "running"
}

func (j *ImportJob) expired(now time.Time) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Status != "running" && !j.finishedAt.IsZero() &&
		now.Sub(j.finishedAt) > importRetentionTTL
}

// Snapshot returns a copy of the job for safe serialization.
func (j *ImportJob) Snapshot() ImportJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	return ImportJob{
		ID: j.ID, Root: j.Root, Total: j.Total, Processed: j.Processed,
		Failed: j.Failed, Current: j.Current, Status: j.Status,
		ToEmbed: j.ToEmbed, Embedded: j.Embedded, EmbedFailed: j.EmbedFailed,
	}
}

// importStore holds in-flight import jobs (single-instance, in-memory).
type importStore struct {
	mu   sync.Mutex
	jobs map[string]*ImportJob
}

var importJobs = &importStore{jobs: make(map[string]*ImportJob)}

func (s *importStore) sweepLocked(now time.Time) {
	for id, j := range s.jobs {
		if j.expired(now) {
			delete(s.jobs, id)
		}
	}
}

// add inserts a job unless another import job is still running (single-flight).
func (s *importStore) add(job *ImportJob) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(time.Now())
	for _, j := range s.jobs {
		if j.isRunning() {
			return false
		}
	}
	s.jobs[job.ID] = job
	return true
}

func (s *importStore) get(id string) (*ImportJob, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.sweepLocked(now)
	j, ok := s.jobs[id]
	return j, ok && !j.expired(now)
}

func (s *importStore) hasRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.isRunning() {
			return true
		}
	}
	return false
}

// running returns the currently running job, if any (the /active endpoint).
func (s *importStore) running() (*ImportJob, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.isRunning() {
			return j, true
		}
	}
	return nil, false
}

func (s *importStore) cancelRunning() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.isRunning() && j.cancel != nil {
			j.cancel()
		}
	}
}

// importTarget is one audio file discovered under the import root, plus the
// playlist it belongs to (the top-level folder name; "" for loose files).
type importTarget struct {
	Path     string
	Playlist string
}

// collectImportTargets walks root and returns every supported audio file with
// its playlist. Files directly under the root get no playlist; nested files
// inherit the top-level folder name. Non-audio files are ignored.
func collectImportTargets(root string) ([]importTarget, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}

	var targets []importTarget
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			// Hidden directories (e.g. .Trashes, .biomuzak-uploads) hold no
			// music to ingest; do not descend.
			if path != root && strings.HasPrefix(info.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		// Filesystem artifacts (._* AppleDouble, .DS_Store) are not music.
		if strings.HasPrefix(info.Name(), ".") {
			return nil
		}
		if !isSupportedAudioFile(path) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		playlist := ""
		if len(parts) > 1 {
			playlist = parts[0]
		}
		targets = append(targets, importTarget{Path: path, Playlist: playlist})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return targets, nil
}

// ImportFolderHandler handles the admin "import a server-side folder" job.
type ImportFolderHandler struct {
	DB      *sql.DB
	Cfg     *config.Config
	Storage storage.StorageService

	// processorFactory builds the metadata processor; overridable in tests.
	processorFactory func() (metadata.ProcessorAPI, error)
}

// NewImportFolderHandler builds an ImportFolderHandler.
func NewImportFolderHandler(db *sql.DB, cfg *config.Config, s storage.StorageService,
	factory func() (metadata.ProcessorAPI, error)) *ImportFolderHandler {
	if factory == nil {
		factory = func() (metadata.ProcessorAPI, error) {
			return metadata.NewProcessor(db, cfg, s)
		}
	}
	return &ImportFolderHandler{DB: db, Cfg: cfg, Storage: s, processorFactory: factory}
}

// StartImportFolderHandler kicks off a background job that ingests every
// supported audio file under the given root. Admin-only, single-flight.
func (h *ImportFolderHandler) StartImportFolderHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if importJobs.hasRunning() {
		http.Error(w, "An import job is already running", http.StatusConflict)
		return
	}

	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
		http.Error(w, "A non-empty path is required", http.StatusBadRequest)
		return
	}

	targets, err := collectImportTargets(req.Path)
	if err != nil {
		log.Printf("import: bad path %q: %v", req.Path, err)
		http.Error(w, "Path does not exist or is not a readable directory", http.StatusBadRequest)
		return
	}

	processor, err := h.processorFactory()
	if err != nil {
		log.Printf("import: failed to create metadata processor: %v", err)
		http.Error(w, "Failed to start import", http.StatusInternalServerError)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	job := &ImportJob{
		ID: newImportJobID(), Root: req.Path,
		Total: len(targets), Status: "running", cancel: cancel,
	}
	if !importJobs.add(job) {
		cancel()
		http.Error(w, "An import job is already running", http.StatusConflict)
		return
	}

	go func() {
		defer cancel()

		// Stage 0: resolve playlists serially so parallel workers never race
		// on GetOrCreatePlaylist for the same folder name.
		playlistIDs := make(map[string]int, len(targets))
		for _, tgt := range targets {
			if tgt.Playlist == "" {
				continue
			}
			if _, ok := playlistIDs[tgt.Playlist]; ok {
				continue
			}
			pl, err := db.GetOrCreatePlaylist(h.DB, userID, tgt.Playlist)
			if err != nil {
				log.Printf("import: failed to resolve playlist %q: %v", tgt.Playlist, err)
				continue
			}
			playlistIDs[tgt.Playlist] = pl.ID
		}

		// Stage 1: ingest every file without embeddings, importWorkers at a
		// time. Library writes stay fast; embeddings follow in stage 2.
		tgCh := make(chan importTarget)
		var wg sync.WaitGroup
		for w := 0; w < importWorkers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for tgt := range tgCh {
					if ctx.Err() != nil {
						continue
					}
					job.setCurrent(tgt.Path)
					if err := processor.ProcessFileDeferredEmbedding(
						tgt.Path, userID, playlistIDs[tgt.Playlist],
					); err != nil {
						log.Printf("import: failed to process %s: %v", tgt.Path, err)
						job.incFailed()
						continue
					}
					job.incProcessed()
				}
			}()
		}
		go func() {
			defer close(tgCh)
			for _, tgt := range targets {
				select {
				case <-ctx.Done():
					return
				case tgCh <- tgt:
				}
			}
		}()
		wg.Wait()
		if ctx.Err() != nil {
			job.finish("cancelled")
			return
		}

		// Stage 2: embeddings for every song still missing one — this run's
		// songs plus leftovers from interrupted runs. Parallel workers hide
		// MAEST's CPU inference behind each other.
		missing, err := db.GetSongsMissingEmbeddings(ctx, h.DB)
		if err != nil {
			log.Printf("import: failed to list songs missing embeddings: %v", err)
			job.finish("done")
			return
		}
		job.setToEmbed(len(missing))
		idCh := make(chan int)
		var ewg sync.WaitGroup
		for w := 0; w < importWorkers; w++ {
			ewg.Add(1)
			go func() {
				defer ewg.Done()
				for id := range idCh {
					if ctx.Err() != nil {
						continue
					}
					if err := processor.GenerateEmbeddingForSong(ctx, id); err != nil {
						log.Printf("import: failed to embed song %d: %v", id, err)
						job.incEmbedFailed()
						continue
					}
					job.incEmbedded()
				}
			}()
		}
		go func() {
			defer close(idCh)
			for _, id := range missing {
				select {
				case <-ctx.Done():
					return
				case idCh <- id:
				}
			}
		}()
		ewg.Wait()
		if ctx.Err() != nil {
			job.finish("cancelled")
			return
		}
		job.finish("done")
	}()

	writeJSON(w, http.StatusAccepted, map[string]string{"jobId": job.ID})
}

// ImportStatusHandler returns the status of an import job. Admin-only.
func (h *ImportFolderHandler) ImportStatusHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := middleware.GetUserIDFromContext(r.Context()); !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	jobID := r.URL.Query().Get("jobId")
	job, exists := importJobs.get(jobID)
	if !exists {
		http.Error(w, "Job not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, job.Snapshot())
}

// ActiveImportFolderHandler returns the running import job so a freshly
// loaded UI can resume showing its progress; 404 when none is running.
func (h *ImportFolderHandler) ActiveImportFolderHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := middleware.GetUserIDFromContext(r.Context()); !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	job, ok := importJobs.running()
	if !ok {
		http.Error(w, "No import job is running", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, job.Snapshot())
}

// CancelImportFolderHandler stops the running import job, if any.
func (h *ImportFolderHandler) CancelImportFolderHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := middleware.GetUserIDFromContext(r.Context()); !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if !importJobs.hasRunning() {
		http.Error(w, "No import job is running", http.StatusNotFound)
		return
	}
	importJobs.cancelRunning()
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelling"})
}

// CancelImportJobs stops the running import job on server shutdown.
func CancelImportJobs() { importJobs.cancelRunning() }

// ResetImportJobs clears the in-memory job store (tests).
func ResetImportJobs() {
	importJobs.mu.Lock()
	defer importJobs.mu.Unlock()
	importJobs.jobs = make(map[string]*ImportJob)
}

var importJobSeq atomic.Int64

func newImportJobID() string {
	return fmt.Sprintf("import-%d-%d", time.Now().UnixNano(), importJobSeq.Add(1))
}
