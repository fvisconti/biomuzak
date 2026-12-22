package router

import (
	"encoding/json"
	"go-postgres-example/pkg/apidocs"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/middleware"
	"go-postgres-example/pkg/subsonic"
	"net/http"
	"os"
	"path/filepath"

	"github.com/go-chi/chi/v5"
)

// New creates a new chi router and sets up the routes
func New(authHandler *handlers.AuthHandler, uploadHandler *handlers.UploadHandler, libraryHandler *handlers.LibraryHandler, playlistHandler *handlers.PlaylistHandler, songHandler *handlers.SongHandler, streamHandler *handlers.StreamHandler, subsonicHandler *subsonic.Handler, tidalHandler *handlers.TidalHandler, exportHandler *handlers.ExportHandler, backfillHandler *handlers.BackfillHandler, genreHandler *handlers.GenreHandler, importFolderHandler *handlers.ImportFolderHandler, artworkHandler *handlers.ArtworkHandler, corsAllowedOrigins string) *chi.Mux {
	r := chi.NewRouter()

	// Enable CORS for cross-origin requests from the frontend
	r.Use(middleware.CORS(corsAllowedOrigins))

	// Health check endpoint (no auth required)
	r.Get("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	// Mount the Subsonic router
	r.Mount("/rest", subsonic.NewRouter(authHandler, subsonicHandler))

	// API routes
	// Public routes
	r.Post("/api/auth/register", authHandler.Register)
	r.Post("/api/auth/login", authHandler.Login)
	r.Get("/api/config", authHandler.PublicConfig)
	// Embedded cover art, keyed by fingerprint hash (unguessable capability;
	// <img> tags cannot send bearer tokens).
	r.Get("/api/artwork/{hash}", artworkHandler.ArtworkHandler)
	r.Get("/api/openapi.yaml", apidocs.SpecHandler)
	r.Get("/api/docs", apidocs.DocsHandler)

	// Protected routes
	// Tidal OAuth redirect target: unauthenticated (the browser arrives
	// from Tidal); identity comes from the one-time PKCE cookie.
	r.Get("/api/tidal/callback", tidalHandler.TidalCallbackHandler)

	r.Group(func(r chi.Router) {
		r.Use(middleware.Authenticator(authHandler.Cfg.JWTSecret))

		r.Get("/protected", func(w http.ResponseWriter, r *http.Request) {
			userID, ok := middleware.GetUserIDFromContext(r.Context())
			if !ok {
				http.Error(w, "Failed to get user ID from context", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{"message": "This is a protected route", "user_id": userID})
		})

		// Current user info
		r.Get("/api/auth/me", authHandler.Me)
		r.Get("/api/search", libraryHandler.SearchHandler)

		// Subsonic API token for the authenticated user (third-party clients).
		r.Get("/api/subsonic/token", subsonic.NewTokenHandler(authHandler.DB, authHandler.Cfg).GetSubsonicTokenHandler)

		r.Post("/api/upload", uploadHandler.Upload)

		// Library and Song routes
		r.Get("/api/library", libraryHandler.GetLibraryHandler)
		r.Post("/api/songs/{songID}/rate", libraryHandler.RateSongHandler)
		r.Get("/api/songs/{songID}/similar", songHandler.GetSimilarSongsHandler)
		r.Post("/api/songs/download", songHandler.DownloadSongsHandler)
		r.Get("/api/songs/{songID}/stream", streamHandler.StreamSongHandler)
		r.Get("/api/songs/{songID}/download", streamHandler.DownloadSongHandler)

		// Playlist routes
		r.Route("/api/playlists", func(r chi.Router) {
			r.Post("/", playlistHandler.CreatePlaylistHandler)
			r.Get("/", playlistHandler.GetUserPlaylistsHandler)
			// Preview which of the caller's playlists already hold the selected songs.
			r.Post("/membership", playlistHandler.PlaylistMembershipHandler)

			r.Route("/{playlistID}", func(r chi.Router) {
				r.Get("/", playlistHandler.GetPlaylistHandler)
				r.Get("/download", playlistHandler.DownloadPlaylistHandler)
				r.Get("/export/serato", playlistHandler.ExportSeratoCrateHandler)
				r.Put("/", playlistHandler.UpdatePlaylistHandler)
				r.Delete("/", playlistHandler.DeletePlaylistHandler)

				// Playlist songs routes
				r.Post("/songs", playlistHandler.AddSongToPlaylistHandler)
				r.Post("/songs/batch", playlistHandler.AddSongsToPlaylistHandler)
				r.Put("/reorder", playlistHandler.ReorderPlaylistSongsHandler)
				r.Put("/order", playlistHandler.ReorderPlaylistOrderHandler)
				r.Delete("/songs/{songID}", playlistHandler.RemoveSongFromPlaylistHandler)
			})

		})

		// Tidal routes
		r.Route("/api/tidal", func(r chi.Router) {
			if authHandler.Cfg.TidalAuthFlow == "device" {
				r.Post("/pair/start", tidalHandler.DevicePairStartHandler)
				r.Get("/pair/status", tidalHandler.DevicePairStatusHandler)
			} else {
				r.Post("/login", tidalHandler.TidalLoginHandler)
			}
			r.Get("/status", tidalHandler.StatusHandler)
			r.Put("/settings", tidalHandler.SettingsHandler)
			r.Delete("/connection", tidalHandler.DisconnectHandler)

			r.Get("/library/{kind}", tidalHandler.LibraryHandler)
			r.Get("/albums/{albumID}", tidalHandler.AlbumHandler)
			r.Get("/playlists/{playlistID}", tidalHandler.PlaylistHandler)

			r.Post("/import", tidalHandler.ImportHandler)
			r.Post("/import/link", tidalHandler.LinkImportHandler)
			r.Get("/import/status", tidalHandler.ImportStatusHandler)
		})

		// Export routes
		r.Route("/api/export", func(r chi.Router) {
			r.Post("/", exportHandler.StartHandler)
			r.Get("/status", exportHandler.StatusHandler)
		})

		// Admin-only routes (root under /api/admin)
		r.Group(func(r chi.Router) {
			r.Use(middleware.AdminOnly(authHandler.DB))
			r.Get("/api/admin/users", authHandler.AdminListUsers)
			r.Post("/api/admin/users", authHandler.AdminCreateUser)
			r.Delete("/api/admin/users/{id}", authHandler.DeleteUser)
			r.Put("/api/songs/{songID}/genre", libraryHandler.UpdateSongGenreHandler)
			r.Delete("/api/admin/songs/{songID}", songHandler.DeleteSongHandler)

			// Genre catalogue (E3c): list / create / delete, admin-only.
			r.Get("/api/admin/genres", genreHandler.ListHandler)
			r.Post("/api/admin/genres", genreHandler.CreateHandler)
			r.Delete("/api/admin/genres/{genreID}", genreHandler.DeleteHandler)

			// Embedding backfill (cold-start): generate embeddings for songs
			// that lack them so "similar songs" works for the whole catalog.
			r.Post("/api/admin/embeddings/backfill", backfillHandler.StartBackfillHandler)
			r.Get("/api/admin/embeddings/backfill/status", backfillHandler.BackfillStatusHandler)

			// Local folder import: ingest a server-side music root, one
			// playlist per top-level folder.
			r.Post("/api/admin/import-folder", importFolderHandler.StartImportFolderHandler)
			r.Get("/api/admin/import-folder/status", importFolderHandler.ImportStatusHandler)
			r.Get("/api/admin/import-folder/active", importFolderHandler.ActiveImportFolderHandler)
			r.Post("/api/admin/import-folder/cancel", importFolderHandler.CancelImportFolderHandler)
		})

	})

	// Serve static files from frontend/build directory
	staticDir := "./frontend/build"
	if _, err := os.Stat(staticDir); err == nil {
		// Serve static files (CSS, JS, images, etc.)
		fileServer := http.FileServer(http.Dir(staticDir))
		r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
			// Check if the requested file exists
			path := filepath.Join(staticDir, r.URL.Path)

			// If the file doesn't exist or is a directory, serve index.html for SPA routing
			if info, err := os.Stat(path); err != nil || info.IsDir() {
				http.ServeFile(w, r, filepath.Join(staticDir, "index.html"))
				return
			}

			// Otherwise serve the file
			fileServer.ServeHTTP(w, r)
		})
	}

	return r
}
