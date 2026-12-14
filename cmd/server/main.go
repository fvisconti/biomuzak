package main

import (
	"context"
	"database/sql"
	"fmt"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/router"
	"go-postgres-example/pkg/subsonic"
	"log"
	"net/http"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/db"
	"go-postgres-example/pkg/storage"
)

func main() {
	// Initialize configuration
	cfg := config.New()
	if cfg.DatabaseURL == "" {
		log.Fatal("DATABASE_URL is not set")
	}

	// Refuse to start with the insecure default JWT secret: anyone could forge
	// valid tokens and impersonate any user.
	// Reject every known placeholder so a forgotten .env cannot silently
	// weaken the whole auth scheme (JWT signing and the derived Subsonic
	// tokens both hang on this secret).
	for _, forbidden := range []string{
		"", "default-secret", "default-secret-change-in-production",
		"your-super-secret-jwt-key-change-in-production", "secret", "changeme",
	} {
		if strings.EqualFold(strings.TrimSpace(cfg.JWTSecret), forbidden) {
			log.Fatal("JWT_SECRET must be set to a strong, unique value (known defaults are not allowed)")
		}
	}
	if len(cfg.JWTSecret) < 16 {
		log.Fatal("JWT_SECRET must be at least 16 characters")
	}

	// Object-storage credentials are secrets for the minio backend: there is
	// no meaningful default (directive 3). Missing credentials fail fast at
	// boot instead of silently trying well-known credentials.
	if cfg.StorageBackend == "minio" && (cfg.MinIOAccessKey == "" || cfg.MinIOSecretKey == "") {
		log.Fatal("MINIO_ACCESS_KEY and MINIO_SECRET_KEY are required for STORAGE_BACKEND=minio")
	}

	// Connect to the database
	conn, err := db.NewConnection(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("Failed to connect to the database: %v", err)
	}
	defer conn.Close()

	// Initialize storage according to the configured backend.
	var store storage.StorageService
	switch cfg.StorageBackend {
	case "minio":
		minioStorage, err := storage.NewMinIOStorage(
			cfg.MinIOEndpoint,
			cfg.MinIOAccessKey,
			cfg.MinIOSecretKey,
			cfg.MinIOBucket,
			cfg.MinIOUseSSL,
		)
		if err != nil {
			log.Fatalf("Failed to initialize storage: %v", err)
		}
		store = minioStorage
	case "filesystem":
		fsStore, err := storage.NewFileSystemStorage(cfg.StorageRoot, cfg.StorageUploadDir)
		if err != nil {
			log.Fatalf("Failed to initialize filesystem storage: %v", err)
		}
		store = fsStore
	default:
		log.Fatalf("unknown STORAGE_BACKEND %q (want filesystem or minio)", cfg.StorageBackend)
	}

	// Run migrations in explicit version order
	if err = db.MigrateAll(conn, "db/migrations"); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	// Ensure an admin user exists on first deployment
	if err := ensureAdminUser(conn, cfg); err != nil {
		log.Fatalf("Admin bootstrap failed: %v", err)
	}

	// Initialize handlers
	authHandler := handlers.NewAuthHandler(conn, cfg, store)
	uploadHandler := handlers.NewUploadHandler(conn, cfg, store)
	libraryHandler := handlers.NewLibraryHandler(conn, cfg, store)
	playlistHandler := handlers.NewPlaylistHandler(conn, cfg, store)
	songHandler := handlers.NewSongHandler(conn, cfg, store)
	streamHandler := handlers.NewStreamHandler(conn, cfg, store)
	tidalHandler := handlers.NewTidalHandler(conn, cfg, store)
	exportHandler := handlers.NewExportHandler(conn, cfg, store, cfg.ExportConcurrency)
	backfillHandler := handlers.NewBackfillHandler(conn, cfg, store)
	importFolderHandler := handlers.NewImportFolderHandler(conn, cfg, store, nil)
	artworkHandler := handlers.NewArtworkHandler(conn, store)
	genreHandler := handlers.NewGenreHandler(conn)

	// Initialize the Subsonic handler
	subsonicHandler := subsonic.NewHandler(conn, cfg, store)

	// Initialize the router
	r := router.New(authHandler, uploadHandler, libraryHandler, playlistHandler, songHandler, streamHandler, subsonicHandler, tidalHandler, exportHandler, backfillHandler, genreHandler, importFolderHandler, artworkHandler, cfg.CORSAllowedOrigins)

	// Start server with explicit timeouts to mitigate Slowloris and
	// connection-exhaustion attacks.
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%s", cfg.Port),
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      10 * time.Minute, // generous: large downloads/streams
		IdleTimeout:       2 * time.Minute,
	}
	log.Printf("Server starting on port %s", cfg.Port)

	// Graceful shutdown: on SIGINT/SIGTERM stop accepting connections, cancel
	// any running backfill job (its detached goroutine needs a clear exit
	// path), and let in-flight requests drain within a bounded timeout.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("Failed to start server: %v", err)
		}
	case <-ctx.Done():
		log.Printf("Shutdown signal received; stopping server and cancelling backfill")
		handlers.CancelBackfill()
		handlers.CancelImportJobs()
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancelShutdown()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("Server shutdown error: %v", err)
		}
		<-errCh // ListenAndServe returns http.ErrServerClosed
	}
}

// ensureAdminUser creates the initial admin user if the users table is empty
func ensureAdminUser(conn *sql.DB, cfg *config.Config) error {
	var count int
	if err := conn.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return fmt.Errorf("failed counting users: %w", err)
	}
	if count > 0 {
		return nil
	}

	if cfg.AdminUsername == "" || cfg.AdminPassword == "" {
		log.Printf("No admin credentials provided; skipping admin bootstrap")
		return nil
	}

	// Hash password
	hashed, err := auth.HashPassword(cfg.AdminPassword)
	if err != nil {
		return fmt.Errorf("failed to hash admin password: %w", err)
	}

	// Insert admin user
	_, err = conn.Exec("INSERT INTO users (username, email, password_hash, is_admin) VALUES ($1, $2, $3, TRUE)", cfg.AdminUsername, cfg.AdminEmail, hashed)
	if err != nil {
		return fmt.Errorf("failed inserting admin user: %w", err)
	}
	log.Printf("Bootstrap admin user '%s' created", cfg.AdminUsername)
	return nil
}
