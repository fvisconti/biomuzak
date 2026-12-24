package metadata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go-postgres-example/pkg/db"
	"go-postgres-example/pkg/musicbrainz"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/models"

	"go-postgres-example/pkg/storage"

	"github.com/dhowden/tag"
)

// ProcessorAPI defines the interface for a metadata processor.
// ProcessorAPI defines the interface for a metadata processor.
type ProcessorAPI interface {
	ProcessFile(filePath string, userID int, playlistID int) error
	// ProcessFileDeferredEmbedding ingests without calling the embedding
	// service; embeddings are enqueued separately by background jobs.
	ProcessFileDeferredEmbedding(filePath string, userID int, playlistID int) error
	GenerateEmbeddingForSong(ctx context.Context, songID int) error
}

// Processor handles the metadata processing logic.
type Processor struct {
	DB         *sql.DB
	Cfg        *config.Config
	MBClient   musicbrainz.Clienter
	Storage    storage.StorageService
	httpClient *http.Client
}

// NewProcessor creates a new Processor. It returns an error instead of
// calling log.Fatalf so request-path handlers (upload, backfill) can fail
// gracefully with a sanitized message (prime directive: explicit errors).
func NewProcessor(db *sql.DB, cfg *config.Config, storage storage.StorageService) (*Processor, error) {
	mbClient, err := musicbrainz.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create MusicBrainz client: %w", err)
	}
	return &Processor{
		DB:       db,
		Cfg:      cfg,
		MBClient: mbClient,
		Storage:  storage,
		// A bounded timeout prevents a slow/hung audio processor from leaking
		// goroutines and holding temp files on disk indefinitely.
		httpClient: &http.Client{Timeout: 5 * time.Minute},
	}, nil
}

// ProcessFile orchestrates the entire process for a single file.
// refreshDurationIfNeeded fills a stored duration of 0 (older imports never
// recorded one) from the file's container header. Best effort: an unparseable
// file is left alone, and the UPDATE is guarded so a concurrent real value
// wins.
func (p *Processor) refreshDurationIfNeeded(filePath string, songID int) {
	var current int
	if err := p.DB.QueryRow("SELECT duration FROM songs WHERE id = $1", songID).Scan(&current); err != nil {
		return
	}
	if current > 0 {
		return
	}
	d, _ := audioDurationSeconds(filePath)
	if d <= 0 {
		return
	}
	if _, err := p.DB.Exec(
		"UPDATE songs SET duration = $1 WHERE id = $2 AND duration = 0", d, songID,
	); err != nil {
		log.Printf("duration refresh failed for song %d: %v", songID, err)
	}
}

func (p *Processor) getGenre(song *models.Song, filePath string) (string, error) {
	// 1. Try to get genre from MusicBrainz
	if song.Artist != "" {
		genres, err := p.MBClient.GetArtistGenres(song.Artist)
		if err != nil {
			log.Printf("Failed to get genres from MusicBrainz for artist %s: %v", song.Artist, err)
		}
		if len(genres) > 0 {
			// For simplicity, we'll just take the first genre.
			// A more sophisticated approach might involve checking all genres against our internal list.
			return genres[0], nil
		}
	}

	// 2. Fallback to trigram search on the parent folder name
	parentDir := filepath.Base(filepath.Dir(filePath))
	if parentDir != "" && parentDir != "." {
		genre, err := db.FindGenreByTrigramSearch(p.DB, parentDir)
		if err != nil {
			return "", fmt.Errorf("failed to find genre by trigram search: %w", err)
		}
		if genre != "" {
			return genre, nil
		}
	}

	// 3. Fallback to the genre from the file's metadata
	return song.Genre, nil
}

// ProcessFile ingests a file and generates its embedding (upload path).
func (p *Processor) ProcessFile(filePath string, userID int, playlistID int) error {
	_, err := p.processFileInner(filePath, userID, playlistID, true)
	return err
}

// ProcessFileDeferredEmbedding runs the ingest half of ProcessFile — metadata,
// storage, DB row, user link and playlist link — without calling the
// embedding service. Callers enqueue embeddings separately (import/backfill
// jobs) so library writes are not blocked on MAEST inference.
func (p *Processor) ProcessFileDeferredEmbedding(filePath string, userID int, playlistID int) error {
	_, err := p.processFileInner(filePath, userID, playlistID, false)
	return err
}

func (p *Processor) processFileInner(filePath string, userID int, playlistID int, withEmbedding bool) (int, error) {
	// 1. Generate file hash
	hash, err := generateFileHash(filePath)
	if err != nil {
		return 0, fmt.Errorf("failed to generate hash for %s: %w", filePath, err)
	}

	// 2. Check for duplicates
	// 2. Check for duplicates
	exists, existingID, err := p.songExists(hash)
	if err != nil {
		return 0, fmt.Errorf("failed to check for song existence: %w", err)
	}

	var songID int
	if exists {
		log.Printf("Song with hash %s already exists. Using existing ID %d.", hash, existingID)
		songID = existingID
		// Even if it exists, we must link it to the user and playlist!
		// Older imports stored duration 0; refill it from the file header.
		p.refreshDurationIfNeeded(filePath, existingID)
		// Re-home the song onto the file's current location when the
		// backend can reference it in place (no copy).
		if name, ok, rerr := p.Storage.Reference(context.Background(), filePath); rerr == nil && ok {
			if _, uerr := p.DB.Exec(
				"UPDATE songs SET file_path = $1 WHERE id = $2 AND file_path <> $1",
				name, songID,
			); uerr != nil {
				log.Printf("rehome: failed to update song %d: %v", songID, uerr)
			}
		}
	} else {
		// New Song Logic

		// 3. Extract metadata from file
		song, err := extractMetadata(filePath)
		if err != nil {
			return 0, fmt.Errorf("failed to extract metadata from %s: %w", filePath, err)
		}
		song.FingerprintHash = hash

		// 4. Store the file: anything already inside the storage root is
		// referenced in place (no hard copy); everything else is uploaded.
		var permanentPath string
		if name, ok, rerr := p.Storage.Reference(context.Background(), filePath); rerr == nil && ok {
			permanentPath = name
		} else {
			permanentPath, err = p.moveToUploadDir(filePath, hash)
			if err != nil {
				return 0, fmt.Errorf("failed to move file to upload directory: %w", err)
			}
		}
		song.FilePath = permanentPath

		// 5. Enrich metadata with MusicBrainz
		if err := p.MBClient.EnrichMetadata(song); err != nil {
			// Log the error but continue, as MusicBrainz is an enhancement, not a requirement.
			log.Printf("Failed to enrich metadata for %s: %v", filePath, err)
		}

		// 6. Get genre using the new logic
		genreName, err := p.getGenre(song, filePath)
		if err != nil {
			return 0, fmt.Errorf("failed to get genre: %w", err)
		}

		// 7. Find or create genre
		if genreName != "" {
			genreID, err := p.findOrCreateGenre(genreName)
			if err != nil {
				return 0, fmt.Errorf("failed to find or create genre: %w", err)
			}
			song.GenreID = sql.NullInt64{Int64: int64(genreID), Valid: true}
		}

		// 8. Save song to database
		songID, err = p.saveSong(song)
		if err != nil {
			return 0, fmt.Errorf("failed to save song %s: %w", song.Title, err)
		}
		song.ID = songID

		// 8b. Tag the stored object with genre/artist (E4). Best-effort:
		// tags are informational, a tagging failure must not fail the upload.
		p.tagSongObject(permanentPath, song, genreName)

		// 9. Get and save song embedding (using the original temp file path)
		if withEmbedding {
			embedding, err := p.getEmbeddingsFromService(context.Background(), filePath)
			if err != nil {
				// Log the error but don't fail the whole process, as embedding is an enhancement.
				log.Printf("Failed to get embedding for song ID %d: %v", songID, err)
			} else {
				if err := db.SaveSongEmbedding(p.DB, songID, embedding); err != nil {
					log.Printf("Failed to save embedding for song ID %d: %v", songID, err)
				} else {
					log.Printf("Successfully saved embedding for song ID %d", songID)
				}
			}
		}
		log.Printf("Successfully processed and saved NEW song: %s - %s (ID: %d)", song.Artist, song.Title, song.ID)
	}

	// ALWAYS perform these steps (for both new and existing songs)

	// 10. Link to User
	if err := db.AddUserSong(p.DB, userID, songID); err != nil {
		log.Printf("Failed to link song %d to user %d: %v", songID, userID, err)
	} else {
		log.Printf("Linked song %d to user %d", songID, userID)
	}

	// 11. Add to Playlist if requested. The skip-safe insert leaves an
	// existing playlist entry untouched (position and added_at keep their
	// values), so rescanning a folder is incremental and non-destructive.
	if playlistID > 0 {
		added, _, err := db.AddSongsToPlaylist(p.DB, playlistID, []int{songID})
		if err != nil {
			log.Printf("Failed to add song %d to playlist %d: %v", songID, playlistID, err)
		} else if added > 0 {
			log.Printf("Added song %d to playlist %d", songID, playlistID)
		}
	}

	return songID, nil
}

// getEmbeddingsFromService calls the audio processor microservice to generate
// embeddings. ctx aborts an in-flight call (e.g. a cancelled backfill job).
func (p *Processor) getEmbeddingsFromService(ctx context.Context, filePath string) ([]float64, error) {
	// Open the audio file
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	// Create a multipart form body
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	// Create the file part
	part, err := writer.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		return nil, fmt.Errorf("failed to create form file: %w", err)
	}

	// Copy file content to the form
	if _, err := io.Copy(part, file); err != nil {
		return nil, fmt.Errorf("failed to copy file content: %w", err)
	}

	// Close the multipart writer
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("failed to close multipart writer: %w", err)
	}

	url := p.Cfg.AudioProcessorURL + "/process-audio/"

	// Send the request using the shared client (which enforces a timeout).
	// Fall back to a default client if none is configured (e.g. in tests).
	client := p.httpClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	log.Printf("Calling audio processor at %s for file %s", url, filePath)
	payload := body.Bytes()
	var lastErr error
	for attempt := 1; attempt <= embeddingAttempts; attempt++ {
		if attempt > 1 {
			// Give uvicorn a moment to respawn a worker that died mid-request.
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt-1) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("failed to create request: %w", err)
		}
		req.Header.Set("Content-Type", writer.FormDataContentType())

		resp, err := client.Do(req)
		if err != nil {
			// Transport-level failure: a worker died mid-request. Retry.
			lastErr = fmt.Errorf("failed to send request to audio processor: %w", err)
			log.Printf("audio processor attempt %d/%d failed for %s: %v", attempt, embeddingAttempts, filePath, err)
			continue
		}

		if resp.StatusCode != http.StatusOK {
			bodyBytes, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			return nil, fmt.Errorf("audio processor returned status %d: %s", resp.StatusCode, string(bodyBytes))
		}

		var result struct {
			Embedding []float64 `json:"embedding"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if decodeErr != nil {
			return nil, fmt.Errorf("failed to decode response: %w", decodeErr)
		}

		log.Printf("Successfully received embedding of dimension %d from audio processor", len(result.Embedding))
		return result.Embedding, nil
	}
	return nil, lastErr
}

// GenerateEmbeddingForSong generates and persists an embedding for an existing
// song by ID. It downloads the stored audio file from object storage to a temp
// file, sends it to the audio processor, and saves the resulting embedding.
// Used by the cold-start backfill for songs that lack an embedding.
func (p *Processor) GenerateEmbeddingForSong(ctx context.Context, songID int) error {
	filePath, err := db.GetSongFilePath(ctx, p.DB, songID)
	if err != nil {
		return fmt.Errorf("failed to get file path for song %d: %w", songID, err)
	}

	stream, err := p.Storage.GetFileStream(ctx, filePath)
	if err != nil {
		return fmt.Errorf("failed to read song %d from storage: %w", songID, err)
	}
	defer stream.Close()

	// Write to a temp file so the audio processor can read it by path.
	tmp, err := os.CreateTemp("", "biomuzak-backfill-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmp, stream); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to write temp file for song %d: %w", songID, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close temp file: %w", err)
	}

	embedding, err := p.getEmbeddingsFromService(ctx, tmpPath)
	if err != nil {
		return fmt.Errorf("failed to generate embedding for song %d: %w", songID, err)
	}

	if err := db.SaveSongEmbedding(p.DB, songID, embedding); err != nil {
		return fmt.Errorf("failed to save embedding for song %d: %w", songID, err)
	}
	return nil
}

// moveToUploadDir uploads a file from temporary location to MinIO.
// Files are organized by hash to prevent collisions.
func (p *Processor) moveToUploadDir(tempPath string, hash string) (string, error) {
	// Use the file extension from the original file
	ext := filepath.Ext(tempPath)

	// Create the permanent filename (object key) based on hash
	objectName := hash + ext

	// Open the source file
	sourceFile, err := os.Open(tempPath)
	if err != nil {
		return "", fmt.Errorf("failed to open source file: %w", err)
	}
	defer sourceFile.Close()

	// get file info for size
	i, err := sourceFile.Stat()
	if err != nil {
		return "", fmt.Errorf("failed to stat file: %w", err)
	}

	// Detect content type
	header := make([]byte, 512)
	if _, err := sourceFile.Read(header); err != nil {
		return "", fmt.Errorf("failed to read file header: %w", err)
	}
	contentType := http.DetectContentType(header)

	// Seek back to start
	if _, err := sourceFile.Seek(0, 0); err != nil {
		return "", fmt.Errorf("failed to seek file: %w", err)
	}

	// Upload to MinIO
	ctx := context.Background() // Use appropriate context if available
	err = p.Storage.UploadFile(ctx, objectName, sourceFile, i.Size(), contentType)
	if err != nil {
		return "", fmt.Errorf("failed to upload file to storage: %w", err)
	}

	log.Printf("Uploaded file %s to storage as %s", tempPath, objectName)
	return objectName, nil
}

// tagSongObject applies the E4 informational object tags (genre, artist) to
// a stored object. Failures are logged, never returned: tags are metadata
// for browsing/filtering outside the app and must not break the upload path.
func (p *Processor) tagSongObject(objectName string, song *models.Song, genreName string) {
	tagMap := map[string]string{}
	if genreName != "" {
		tagMap["genre"] = genreName
	}
	if song.Artist != "" {
		tagMap["artist"] = song.Artist
	}
	if err := p.Storage.TagObject(context.Background(), objectName, tagMap); err != nil {
		log.Printf("Failed to tag object %s: %v", objectName, err)
	}
}

// filenameFallbackSong derives minimal metadata from the file name for files
// without parsable tags, so untagged uploads are ingested instead of rejected.
func filenameFallbackSong(filePath string, info os.FileInfo) *models.Song {
	base := strings.TrimSuffix(info.Name(), filepath.Ext(info.Name()))
	duration, _ := audioDurationSeconds(filePath)
	return &models.Song{
		Title:        base,
		Duration:     duration,
		FileSize:     info.Size(),
		LastModified: info.ModTime(),
	}
}

// embeddingAttempts is how many times a transient audio-processor transport
// failure (worker death under load) is retried with a growing backoff.
const embeddingAttempts = 3

func generateFileHash(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

func extractMetadata(filePath string) (*models.Song, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	meta, err := tag.ReadFrom(file)
	if err != nil {
		// Navidrome-style: ingest untagged files with filename-derived
		// metadata instead of rejecting them.
		fileInfo, statErr := file.Stat()
		if statErr != nil {
			return nil, statErr
		}
		log.Printf("metadata: %s has no parsable tags (%v); using filename fallback", filePath, err)
		return filenameFallbackSong(filePath, fileInfo), nil
	}

	fileInfo, err := file.Stat()
	if err != nil {
		return nil, err
	}

	durationSec, _ := audioDurationSeconds(filePath)
	song := &models.Song{
		Title:        meta.Title(),
		Artist:       meta.Artist(),
		Album:        meta.Album(),
		Year:         meta.Year(),
		Genre:        meta.Genre(),
		Duration:     durationSec, // no tag API for duration; read the container header
		Bitrate:      0,           // TODO: Extract from MP3 frame headers - library doesn't expose easily
		FileSize:     fileInfo.Size(),
		LastModified: fileInfo.ModTime(),
	}

	return song, nil
}

func (p *Processor) songExists(hash string) (bool, int, error) {
	var songID int
	err := p.DB.QueryRow("SELECT id FROM songs WHERE fingerprint_hash = $1", hash).Scan(&songID)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, 0, nil
		}
		return false, 0, err
	}
	return true, songID, nil
}

func (p *Processor) findOrCreateGenre(name string) (int, error) {
	// Use an atomic upsert to avoid the check-then-insert race where two
	// concurrent uploads of the same new genre both try to INSERT and one
	// fails with a unique-violation.
	var genreID int
	err := p.DB.QueryRow(
		"INSERT INTO genres (name) VALUES ($1) ON CONFLICT (name) DO NOTHING RETURNING id",
		name,
	).Scan(&genreID)
	if err == sql.ErrNoRows {
		// A concurrent insert won the race; fetch the existing row.
		err = p.DB.QueryRow("SELECT id FROM genres WHERE name = $1", name).Scan(&genreID)
		if err != nil {
			return 0, err
		}
	} else if err != nil {
		return 0, err
	}
	return genreID, nil
}

func (p *Processor) saveSong(song *models.Song) (int, error) {
	query := `
		INSERT INTO songs (
			fingerprint_hash, file_path, title, artist, album, year, genre_id,
			duration, bitrate, file_size, last_modified
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id
	`
	var songID int
	err := p.DB.QueryRow(
		query,
		song.FingerprintHash,
		song.FilePath,
		song.Title,
		song.Artist,
		song.Album,
		song.Year,
		song.GenreID,
		song.Duration,
		song.Bitrate,
		song.FileSize,
		song.LastModified,
	).Scan(&songID)

	if err != nil {
		return 0, err
	}
	return songID, nil
}
