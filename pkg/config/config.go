package config

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

// Config holds the application's configuration
type Config struct {
	// Computed DSN for the database connection
	DatabaseURL string

	// Optional raw components (useful for debugging and future features)
	DatabaseHost     string
	DatabasePort     string
	DatabaseName     string
	DatabaseUser     string
	DatabasePassword string
	DatabaseSSLMode  string

	JWTSecret        string
	Port             string
	MusicBrainzEmail string

	// Upload & Audio Processing
	UploadDir         string
	AudioProcessorURL string

	// Registration & bootstrap
	AllowRegistration bool
	AdminUsername     string
	AdminPassword     string
	AdminEmail        string

	// MinIO Configuration
	MinIOEndpoint  string
	MinIOAccessKey string
	MinIOSecretKey string
	MinIOBucket    string
	MinIOUseSSL    bool

	// Storage backend: "filesystem" (library on disk, references in place)
	// or "minio" (object storage). The filesystem backend needs StorageRoot
	// (library root) and StorageUploadDir (where browser uploads land); the
	// minio backend needs the credentials above.
	StorageBackend   string
	StorageRoot      string
	StorageUploadDir string

	// CORS: comma-separated list of allowed origins. Empty means "allow all"
	// (dev convenience); set it to the frontend origin(s) in production.
	CORSAllowedOrigins string

	// Tidal OAuth (Device Authorization flow)
	TidalClientID     string
	TidalClientSecret string
	// TidalRedirectURI is the OAuth redirect registered on the Tidal
	// developer app; TidalScopes are requested at login, space-joined.
	TidalRedirectURI string
	TidalScopes      string
	// TidalAuthFlow selects the pairing flow: "redirect" (authorization
	// code + PKCE, default) or "device" (device authorization via go-tiddl,
	// used when the developer app cannot do interactive login).
	TidalAuthFlow string
	// TidalDeviceClientID/Secret override the main credentials for the
	// device flow only (e.g. a client Tidal authorizes for it).
	TidalDeviceClientID     string
	TidalDeviceClientSecret string
	// SubsonicAuthCacheTTL is how long a verified Subsonic password verdict
	// is reused without re-running bcrypt (seconds). Legacy-mode clients send
	// the password on every request; bcrypt at cost 14 costs ~1 s per check.
	SubsonicAuthCacheTTL int
	// TidalPairingEnabled gates the pairing endpoints and the UI button:
	// Tidal currently rejects both known client types upstream, so pairing
	// ships disabled until an operator confirms it works again.
	TidalPairingEnabled bool

	// Export concurrency: max parallel workers for the export job.
	ExportConcurrency int

	// SimilarSongsLimit: how many similar tracks to return for the playing song.
	// Falls back to DefaultSimilarSongsLimit when unset or invalid.
	SimilarSongsLimit int

	// MaxArchiveSongs caps how many songs a single selection-download request
	// (POST /api/songs/download) may hold. Falls back to
	// DefaultMaxArchiveSongs when unset or invalid.
	MaxArchiveSongs int

	// DownloadPrefetch is how many file streams the archive downloader opens
	// ahead of the writer (bounded; hides object-store open latency). Falls
	// back to DefaultDownloadPrefetch when unset or invalid.
	DownloadPrefetch int
}

// DefaultSimilarSongsLimit is the documented default for SIMILAR_SONGS_LIMIT
// (.env.example, docs/DOCKER.md). Referenced by New() and by the similar-
// songs handler's defensive clamp so the value is not duplicated.
const DefaultSimilarSongsLimit = 3

// DefaultMaxArchiveSongs is the documented default for MAX_ARCHIVE_SONGS.
const DefaultMaxArchiveSongs = 200

// DefaultDownloadPrefetch is the documented default for DOWNLOAD_PREFETCH.
const DefaultDownloadPrefetch = 2

// New creates a new Config struct
func New() *Config {
	// Although this is not a hard requirement, it's a good practice to use a .env file for local development
	if os.Getenv("ENV") != "production" {
		if err := godotenv.Load(); err != nil {
			log.Println("No .env file found")
		}
	}

	cfg := &Config{
		JWTSecret:        getEnv("JWT_SECRET", "default-secret"),
		Port:             getEnv("PORT", "8080"),
		MusicBrainzEmail: getEnv("MUSICBRAINZ_EMAIL", "youremail@example.com"),

		UploadDir:         getEnv("UPLOAD_DIR", "./uploads"),
		AudioProcessorURL: getEnv("AUDIO_PROCESSOR_URL", "http://localhost:8000"),

		AllowRegistration: getEnv("ALLOW_REGISTRATION", "false") == "true",
		AdminUsername:     getEnv("ADMIN_USERNAME", ""),
		AdminPassword:     getEnv("ADMIN_PASSWORD", ""),
		AdminEmail:        getEnv("ADMIN_EMAIL", "admin@local"),

		MinIOEndpoint:  getEnv("MINIO_ENDPOINT", "localhost:9000"),
		MinIOAccessKey: getEnv("MINIO_ACCESS_KEY", ""),
		MinIOSecretKey: getEnv("MINIO_SECRET_KEY", ""),
		MinIOBucket:    getEnv("MINIO_BUCKET", "music"),
		MinIOUseSSL:    getEnv("MINIO_USE_SSL", "false") == "true",

		StorageBackend:   getEnv("STORAGE_BACKEND", "minio"),
		StorageRoot:      getEnv("STORAGE_ROOT", ""),
		StorageUploadDir: getEnv("STORAGE_UPLOAD_DIR", ""),

		CORSAllowedOrigins: getEnv("CORS_ALLOWED_ORIGINS", ""),

		TidalClientID:           getEnv("TIDAL_CLIENT_ID", ""),
		TidalClientSecret:       getEnv("TIDAL_CLIENT_SECRET", ""),
		TidalRedirectURI:        getEnv("TIDAL_REDIRECT_URI", ""),
		TidalAuthFlow:           getEnv("TIDAL_AUTH_FLOW", "redirect"),
		TidalDeviceClientID:     getEnv("TIDAL_DEVICE_CLIENT_ID", ""),
		TidalDeviceClientSecret: getEnv("TIDAL_DEVICE_CLIENT_SECRET", ""),
		TidalScopes:             getEnv("TIDAL_SCOPES", "search.read"),

		ExportConcurrency: getEnvInt("EXPORT_CONCURRENCY", 4),

		SimilarSongsLimit: getEnvInt("SIMILAR_SONGS_LIMIT", DefaultSimilarSongsLimit),

		MaxArchiveSongs:  getEnvInt("MAX_ARCHIVE_SONGS", DefaultMaxArchiveSongs),
		DownloadPrefetch: getEnvInt("DOWNLOAD_PREFETCH", DefaultDownloadPrefetch),
	}

	// Prefer explicit DATABASE_URL if provided
	if dsn := getEnv("DATABASE_URL", ""); dsn != "" {
		cfg.DatabaseURL = dsn
		return cfg
	}

	// Otherwise, construct DSN from individual env vars
	cfg.DatabaseHost = getEnv("DB_HOST", getEnv("POSTGRES_HOST", "localhost"))
	cfg.DatabasePort = getEnv("DB_PORT", getEnv("POSTGRES_PORT", "5432"))
	cfg.DatabaseName = getEnv("POSTGRES_DB", "musicdb")
	cfg.DatabaseUser = getEnv("POSTGRES_USER", "musicuser")
	cfg.DatabasePassword = getEnv("POSTGRES_PASSWORD", "musicpass")
	cfg.DatabaseSSLMode = getEnv("DB_SSLMODE", "disable")

	// Build a properly URL-encoded DSN
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.DatabaseUser, cfg.DatabasePassword),
		Host:   fmt.Sprintf("%s:%s", cfg.DatabaseHost, cfg.DatabasePort),
		Path:   "/" + cfg.DatabaseName,
	}
	q := u.Query()
	if cfg.DatabaseSSLMode != "" {
		q.Set("sslmode", cfg.DatabaseSSLMode)
	}
	u.RawQuery = q.Encode()
	cfg.DatabaseURL = u.String()

	return cfg
}

// getEnv is a helper function to read an environment variable or return a default value
func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultValue
}

// getEnvInt reads an integer environment variable or returns a default.
func getEnvBool(key string, defaultValue bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return defaultValue
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return defaultValue
	}
	return b
}

func getEnvInt(key string, defaultValue int) int {
	if value, exists := os.LookupEnv(key); exists {
		var n int
		if _, err := fmt.Sscanf(value, "%d", &n); err == nil && n > 0 {
			return n
		}
	}
	return defaultValue
}
