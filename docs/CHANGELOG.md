# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- **Overridable library badge**: the playlist-name badge is editable for
  admins (migration 0011 adds `songs.manual_genre`); the manual label wins
  over the playlist name, tag-derived genres stay untouched for Subsonic.
- **Playlist pages**: a YEAR column plus sortable Album/Year/Duration headers
  (whitelisted ORDER BY literals, persisted per playlist like the existing
  sorts); the library's Title/Artist/Album/Year/Duration headers sort on
  click, verified end to end.
- **Shared collections**: playlists are now discoverable by every user (web
  UI and Subsonic `getPlaylists`/`getPlaylist`), each labeled with its owner;
  ownership still gates rename/delete/track changes, and ratings stay
  per-user private. The account menu carries a working Admin Users entry.
- **API documentation**: OpenAPI 3.0 spec at `/api/openapi.yaml` (canonical
  copy embedded at `pkg/apidocs/openapi.yaml`) plus a Swagger UI page at
  `/api/docs`; a build-time test fails if any registered `/api` route is
  missing from the spec or vice versa.

### Fixed
- **Sort direction toggle**: clicking the already-active sort column now flips
  to descending (library sorts server-side via `sort_dir`, playlist pages
  re-order client-side); a stale in-flight playlist fetch could clobber the
  sort the user just picked, and a stray ">" rendered next to the Title
  header — both fixed.
### Fixed
- **Library playlist column**: the badge column now shows the first playlist
  each song belongs to (your genre-by-playlist organization) instead of the
  tag-derived genre label, which many files carried as noise; songs in no
  playlist show a dash. The sidebar playlist highlight follows navigation
  again — it used to read `window.location` at render time and went stale on
  client-side routing.
### Fixed
- **Account menu**: the Profile and Settings entries were stubs with no
  handlers (dead clicks); they are gone, and admins now get a working
  "Admin Users" entry in the same menu next to Logout.
- **Admin Users page**: the only screen that talked to the API with raw
  axios (no Bearer token), so it rendered an empty list with no error after a
  silent 401; it now uses the shared authenticated client and shows a toast
  on failures. User guide now points at the sidebar entry.
- **Subsonic auth performance**: verified password verdicts are now cached
  (`SUBSONIC_AUTH_CACHE_TTL`, default 300 s) instead of running bcrypt at
  cost 14 on every request. Legacy-mode clients send the password per
  request; each check cost ~1 s on this host and throttled syncs to ~1 req/s.
  Measured getAlbum p50: 1.07 s → 2.3 ms under concurrency 8. The cache
  stores only a SHA-256 of (user, password), is bounded at 1024 entries, and
  the TTL bounds how long a changed password would still be accepted.
- **Subsonic contract**: the shared browse query (`fullSongSelect`) now carries
  `fingerprint_hash`/`file_path`, so random songs, album track lists and artist
  tracks include `coverArt`, `suffix` and `contentType` again — clients were
  receiving half-empty song objects on home screens and album pages.
- **Subsonic contract**: `getAlbumList2` now honours `size`/`offset`/`type`
  (it returned the whole 2,018-album catalog for `size=20`, a 589 KB payload
  clients like Tempo must page through); `getArtist` without an id returns the
  artist index instead of "Artist not found".
- **Storage**: the filesystem traversal guard rejected legitimate filenames
  containing ".." as a substring (e.g. "Fred again.., Floating Points"),
  404-ing their artwork and blocking their streams; only true path escapes
  are rejected now.

### Changed
- **Server-side library pagination**: `GET /api/library` accepts `page` and
  `per_page` (default 100, capped at 500) and returns `{songs, total, page,
  per_page, total_pages}`; the web library pages through the server instead of
  loading the whole catalog. Select-all applies to the current page and
  selections persist across pages by song id. The Subsonic API is untouched —
  it keeps its own size/offset contract for clients like Linthra.
- **Performance pass**: playback now streams straight from the server (Range
  requests, playback starts on first buffered chunks instead of after a full
  file download, server-side seeking) and media responses clear the server-wide
  write deadline so long tracks are not cut off; the SPA is code-split per
  route with cacheable vendor chunks; nginx compresses API/JS payloads
  (library JSON 748 KB -> 242 KB) and serves hashed assets immutable with
  no-cache HTML; library rows are memoized with optimistic single-row updates
  (checkbox clicks and genre/delete edits no longer re-render/refetch the
  whole table); the library table is paginated 100 rows per page so paint
  cost stays flat as the catalog grows; a new error boundary recovers from
  failed chunk loads.

### Added
- **Tidal device-flow fallback** behind `TIDAL_AUTH_FLOW=device`: pairing via
  a native device-authorization implementation (user code + approval link +
  background wait; go-tiddl's was broken against current Tidal auth) for deployments whose Tidal client cannot do interactive login;
  `TIDAL_DEVICE_CLIENT_ID/SECRET` optionally override the credentials for the
  device flow only. Pairing is gated behind `TIDAL_PAIRING_ENABLED` (default
  off): Tidal currently rejects both known client types upstream (11102 on the
  authorize surface, revoked device client), so the button ships greyed out
  with an explanation until an operator re-enables it.
- **Tidal pairing moved to the sanctioned authorization-code + PKCE flow**:
  the device flow is officially reserved for Tidal-internal apps (error 1002),
  so pairing now redirects through `login.tidal.com/authorize` (S256 PKCE,
  state cookie) and exchanges the code at `/api/tidal/callback`; configure
  `TIDAL_REDIRECT_URI` (must match the redirect registered on the Tidal
  developer app) and `TIDAL_SCOPES` (default `search.read`). Token refresh and
  rotation are unchanged.
- **More Subsonic endpoints for third-party clients** (e.g. Tempo): `getSong`,
  `getGenres`, `getLicense`, `getAlbumList`/`getAlbumList2`, `getCoverArt`,
  `scrobble`, `getLyricsBySongId` and `getStarred2`; playlist tracks now
  serialize under the JSON key JSON clients read (`entry`); songs carry
  `suffix`/`contentType`/`coverArt` so players pick decoders and fetch art;
  `getCoverArt` streams the picture embedded in the audio file (the same
  extractor as the web thumbnails, moved to `pkg/metadata`);
  `GetSongByID` returns the full song row.
- **Subsonic API compatibility for third-party clients** (e.g. Tempo): all
  `/rest` endpoints answer `f=json` in addition to XML (JSON shaped to the
  OpenSubsonic/Tempo models), every endpoint is routable with and without the
  `.view` suffix, and auth accepts a password, an API token, or both —
  previously a client sending both was rejected outright.
- **Pluggable storage backends**: `STORAGE_BACKEND=filesystem|minio`. The
  filesystem backend serves the library straight from disk and **references
  files in place — no hard copies**; browser uploads and Tidal imports go to
  the admin-provided `STORAGE_UPLOAD_DIR`. MinIO stays available as an
  option under the compose profile `minio`. The dead `GetPresignedURL`
  method left the storage interface; a new `Reference` operation lets
  backends expose existing files without copying.
- **Song thumbnails**: `GET /api/artwork/{fingerprint_hash}` streams the cover
  picture embedded in a song's audio file (FLAC/MP3/M4A/OGG via dhowden/tag,
  cached in-process). Library and playlist rows render a 40 px thumbnail;
  songs without embedded art show a neutral placeholder. The hash is an
  unguessable capability URL, so plain `<img>` tags work without auth
  headers; `fingerprint_hash` is now part of the song JSON.
- **`GET /api/admin/import-folder/active`**: the Upload page card now resumes
  showing a running import job (progress and Cancel) when it is opened
  mid-import, instead of failing with "an import job is already running".
- **Playlist pagination**: playlists render 30 rows at a time with a
  30/50/100 selector and Prev/Next paging; drag-to-reorder still operates on
  the full song list, so order stays intact across pages.
- **Admins can import a server-side music folder** (`POST /api/admin/import-folder`,
  status + cancel alongside, and an "Import a server folder" card on the Upload
  page): the app walks the given root, ingests every supported audio file
  through the normal pipeline (metadata, MinIO, embedding), and files each song
  into a playlist named after its **top-level folder** (loose files get no
  playlist). Content-hash dedup means re-importing never stores a song twice;
  existing songs are linked to the playlist instead. The tree reaches the
  backend through a read-only bind mount (`MUSIC_ROOT_HOST` /
  `MUSIC_ROOT_CONTAINER`, default `/bigd` on both sides). Progress and
  cancellation follow the same job model as the embedding backfill.
- **BREAKING** — **MAEST embeddings replace the hand-rolled 38-dim features**
  ("similar songs" quality upgrade, done while the local database was empty
  so no re-embed was needed): the audio-processor now runs Essentia's MAEST
  v2
  model (`discogs-maest-10s-pw-2`, 3.3M-track training set) and returns a
  single 768-dim, L2-normalized per-track embedding (mean of the model's
  per-10s-window token vectors). The model is loudness-robust by design and
  does its own feature extraction, so the old MusicExtractor profile /
  EQ-loudness preprocessing is gone. The `.pb` graph is pre-downloaded in
  the Docker build, loaded once per process, and its location is overridable
  via `MAEST_MODEL_PATH` (`.env` → compose). Inference now runs in the
  threadpool (sync handler) instead of blocking the event loop. The model
  download is pinned by sha256 in the Docker build, and 500s no longer
  echo internal error text to the caller (logged server-side).
- Migration `0010_maest_embedding_768.sql`: `song_embeddings` is now
  `VECTOR(768)` with a rebuilt `vchordrq` cosine index.

### Changed
- **Deleting a song never destroys library files**: with the filesystem
  backend a song's path is a reference to the user's own file, so
  `DeleteObject` now removes only app-owned uploads (the upload directory).
  Removing a song unlinks it from the library; the original file stays put.
- **Folder walks skip hidden entries**: `._*` AppleDouble artifacts,
  `.DS_Store` and hidden directories are not music and are no longer
  ingested (566 junk rows and 570 artifact files cleaned from a live
  library during the rollout).
- **Untagged files are ingested Navidrome-style**: a file without parsable
  tags is stored with a filename-derived title instead of being rejected
  with "no tags found"; duration still comes from the container header.
- **Embedding calls retry transient worker deaths**: under parallel load an
  audio-processor worker can die mid-request (EOF / connection reset);
  the client now retries up to three times with a growing backoff, and
  backfill failures are logged with the song id instead of vanishing.
- **The embedding backfill runs four embeddings concurrently** (matching the
  audio-processor's uvicorn worker count) instead of one at a time.
- **The UI font is now self-hosted JetBrains Mono**: the Iosevka webfont was
  loaded from an external CDN (github.io), making the app depend on a third
  party for its look; the font now ships with the build and the theme uses a
  JetBrains Mono → system-monospace stack.
- **The Tidal connect button is disabled until the server has credentials**:
  `/api/config` now reports `tidal_configured`, so the UI explains the missing
  `TIDAL_CLIENT_ID`/`TIDAL_CLIENT_SECRET` upfront instead of letting the user
  click into a 503.
- **Folder import is now two-phase and parallel**: phase 1 ingests every file
  (metadata, storage, playlist links) with four concurrent workers and no
  embedding calls, so a big library is browsable in minutes instead of hours;
  phase 2 then generates embeddings in the background for every song missing
  one — this run's songs plus leftovers from interrupted runs — with the same
  four-way pool. The audio-processor runs four uvicorn workers with capped
  CPU threads to serve them.
- `EmbeddingDim` is 768 (was 38) — the Go guard rejects any other width
  before SQL. Existing deployments with 38-dim rows must re-run the
  embedding backfill after the migration.
- **Tidal downloads now run through go-tiddl (E8)**: track imports resolve the
  playback manifest (BTS or MPEG-DASH) and stitch/decrypt segments via
  `github.com/binozo/go-tiddl` — the Go port of `oskvr37/tiddl`, the package
  the plan named (which is Python-only). Uses each user's stored OAuth tokens
  and persists refreshed/rotated tokens automatically. Import behaviour
  (link-paste, dedup, genre matching, tagging) is unchanged.
- **Deployment hardening**: every host port docker compose publishes
  (Postgres, backend, audio-processor, frontend, MinIO) is now bound to
  `127.0.0.1` only — the stack is meant to sit behind a reverse proxy, and
  nothing but the proxy should be reachable. The MinIO API/console host
  ports are configurable (`MINIO_API_PORT`, `MINIO_CONSOLE_PORT`). Added
  `deploy/nginx/biomuzak.mangrovia.io.conf` and a reverse-proxy section in
  `docs/DOCKER.md` for publishing the app under a dedicated subdomain.
- **audio-processor now uses [uv](https://docs.astral.sh/uv/) instead of
  Poetry**: dependencies live in PEP 621 `pyproject.toml` with a committed
  `uv.lock`, so Docker builds (`uv sync --frozen`) are reproducible for the
  first time; dev tools (pytest, httpx, pytest-asyncio, ruff) moved to the
  `[dependency-groups]` dev group. Local workflow: `uv sync`, then
  `uv run pytest` / `uv run ruff check`.
- **Postgres volume moved to `/var/lib/postgresql`** in docker compose —
  the `tensorchord/vchord-suite:pg18` image (postgres 18+) rejects the legacy
  `/var/lib/postgresql/data` mount at startup. Fresh volumes initialise
  cleanly; an existing data directory at the old path must be moved into a
  major-version subdirectory (or dumped/restored) before starting the new
  image.

### Removed
- The 38-dim MFCC/spectral-contrast pipeline (`es.Extractor` + min-max
  `normalize`) from the audio-processor — superseded by MAEST, which does
  its own feature extraction and is loudness-robust by design.
- The hand-rolled Tidal stream path (E8): `DecryptStream` (AES-128-CBC keyed
  by SHA1(trackID)), `IsFLAC`, and `Client.GetStreamURL` — superseded by
  go-tiddl (see Changed above).

### Fixed
- **The sidebar no longer collapses**: it was a flex item without
  `flex-shrink: 0`, so wide pages (the library table) squeezed it from 250 px
  to nothing — "the sidebar disappears". The content column now has
  `min-width: 0`, so tables scroll inside their column instead.
- **Song durations are stored again**: dhowden/tag exposes no duration API,
  so imports saved 0 and the library showed 0:00 (the player hid it by
  reading the browser's audio metadata). A small container-header parser
  (FLAC STREAMINFO, MP3 frame, M4A mvhd) fills duration at ingest, and
  re-imports refill older rows that stored 0.
- **Duplicate player bar removed**: App and MainLayout each rendered one.
- **Docker build context no longer carries the music tree**: `.dockerignore`
  now excludes `minio_data/` and `audio-processor/`; backend builds were
  transferring tens of GB of object-storage data on every run.
- **Uploads failed at the embedding step (500)**: the PyPI `essentia` wheels
  ship without TensorFlow bindings, so `es.TensorflowPredictMAEST` did not
  exist in any published wheel and MAEST inference could never run inside the
  container. Masked until now because the unit tests mock essentia; the
  Poetry setup had the same gap (no lockfile, same wheel). The
  audio-processor now depends on `essentia-tensorflow` — the TF-enabled build
  of the same module, pinned by `uv.lock` — verified end-to-end: upload →
  768-dim L2-normalized embedding stored and indexed.
- **Migration 0010's vchord index options were unparseable by vchord 1.1.1**
  (`tensorchord/vchord-suite:pg18-latest`): the options string was a JSON-style
  object, but the engine parses it as TOML, and the options live in nested
  positions (`build.internal.spherical_centroids`, top-level
  `residual_quantization`). The migration never applied successfully on this
  stack, so it is fixed in place; fresh databases now reach the 768-dim
  embeddings table and the vchordrq index builds. The verified option shape is
  documented in `.github/instructions/vchord.instructions.md`.
- The backend Dockerfile built with `golang:1.24-alpine`, which cannot compile
  a module whose `go` directive is 1.25 (`GOTOOLCHAIN=local`): the builder
  image is now `golang:1.25-alpine`, matching `go.mod`.
- **Export jobs now actually export**: two bugs made `POST /api/export` fail
  or silently export nothing. Song resolution passed a Go slice as a single
  SQL array parameter, which the driver cannot convert — every export died
  with "resolve songs"; it now binds one placeholder per id. And export
  workers were tied to the HTTP request context, so the job aborted the
  moment the response was sent; jobs now run to completion and their progress
  is readable from `GET /api/export/status`.
- **Subsonic API completeness (E7)**: any third-party Subsonic client can now
  connect and use the library — token auth (`t=`) via a per-user derived token
  (`GET /api/subsonic/token`, revocable by rotating `JWT_SECRET`), enriched
  song metadata (`duration`, `bitrate`, `size`, `streamUrl`, `year`, `genre`),
  `getSimilarSongs` (E2 vector search), browse endpoints (`getAlbums`,
  `getAlbum`, `getArtists`, `getArtist`, `getChildren`, `getRandomSongs`,
  `getArtwork`), and playlist endpoints (`getPlaylists`, `getPlaylist`,
  `createPlaylist`, `updatePlaylist`, `deletePlaylist`) — all playlist
  endpoints stay scoped to the authenticated Subsonic user.

### Fixed
- The server now refuses to start when `JWT_SECRET` is short (<16 chars) or
  one of the known placeholders (the compose fallback default is gone, so an
  unset secret fails `docker compose up`). The derived Subsonic tokens and
  the JWTs both depend on this secret, so a weak value would let anyone
  compute valid credentials for every user.
- `getChildren?id=1` (the Subsonic root folder) now correctly lists all
  albums instead of being swallowed by the song-id branch; missing cover art
  reports Subsonic error 70.

### Changed
- **Object tags for genre/artist** (E4, single-bucket design): uploaded and
  Tidal-imported audio objects are tagged in MinIO with `genre` and `artist`
  (`StorageService.TagObject`/`GetObjectTags`); changing a song's genre
  (`PUT /api/songs/{id}/genre`) refreshes the `genre` tag while preserving
  the others. Tagging is best-effort (logged, never fails the upload or the
  genre update). No bucket layout change, no re-key migration.

### Added
- **Tidal link-paste import** (E5): `POST /api/tidal/import/link` accepts a
  Tidal playlist/album/track URL (`pkg/tidal/url.go` parser), resolves it
  through the existing Tidal client lookups (video items skipped, lists
  paginated with a 2000-track cap), and starts the same background batch
  import as the browse flow. `POST /api/tidal/import` behaviour is unchanged
  (shared `startImportJob`). The Tidal page gains a "paste a Tidal link" box
  that reuses the existing job progress view; album/playlist links feed the
  source name into E3 genre auto-matching.
- **Genre catalogue + playlist-name matching** (E3): Tidal imports now match the
  source playlist/album name against the genre catalogue with an index-backed
  pg_trgm query; imported songs and the import playlist inherit the matched
  genre. New migration `0007` (GIN `gin_trgm_ops` index on `genres.name`) and
  `0008` (seed of 30 starter genres). Admin endpoints `GET/POST/DELETE
  /api/admin/genres` manage the catalogue (admin-only; deleting a genre leaves
  songs intact via `ON DELETE SET NULL`).
- `docs/PLAN.md`: a living development plan for the Tidal-first feature set
  (global catalog visibility, similar-track suggestions, genre catalogue +
  playlist-name matching, per-genre MinIO buckets + object tagging, Tidal
  link-paste download, sortable playlists, and Subsonic API completeness).
  Developer-process only; no runtime behaviour change.
- **Tidal integration** (`pkg/tidal`, `pkg/handlers/tidal.go`, `frontend/src/pages/Tidal.jsx`):
  per-user Tidal account pairing via the OAuth2 device flow, library browsing
  (tracks / albums / playlists), and batch import of selected tracks into the
  biomuzak library. Downloads are parallelized (configurable concurrency, 1–8)
  with a random human-like pause between each download. Audio is fetched from
  Tidal's stream endpoint, AES-128-CBC decrypted, deduplicated by SHA-256, and
  stored in MinIO. Import jobs run in the background with live per-track status.
- **Export to local folder** (`pkg/export`, `pkg/handlers/export.go`): copy any
  selected library songs out of MinIO to a per-user, GUI-configured absolute
  path on the server, using a tiddl-style `{artist}/{album}/{title}` template.
  Existing files are skipped; FLAC exports get Vorbis Comment tags embedded.
  Path-traversal is guarded so output always stays under the export path.
- `TIDAL_CLIENT_ID` / `TIDAL_CLIENT_SECRET` config (optional; the Tidal section
  is disabled and shows a "not configured" notice when unset).
- `tidal_credentials` table (migration `0006`) storing per-user Tidal tokens and
  import/export config.
- Frontend: new **Tidal** page (pairing card, settings panel, browse/import with
  live progress) and an **Export selected** action on the Library page.

- `CORS_ALLOWED_ORIGINS` config: CORS now honors an origin allow-list (reflects a
  matching `Origin`) instead of always sending `Access-Control-Allow-Origin: *`.
  Falls back to `*` only when unset (dev convenience).
- `StorageService.DeleteObject` for removing objects from MinIO.
- Server timeouts (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`)
  to mitigate Slowloris / connection-exhaustion.
- Bounded concurrency for background upload processing (semaphore, max 4).
- HTTP client timeout (5 min) for calls to the audio processor.
- **Similar tracks** (E2): the player bar now shows a "Similar" panel with the
  top similar tracks for the currently playing song (click-to-play). A song with
  no embedding (or no matches) shows a graceful empty state, not an error.
- **Embedding backfill** (E2): admin endpoints `POST /api/admin/embeddings/backfill`
  and `GET /api/admin/embeddings/backfill/status` generate embeddings for every
  song that lacks one (pre-existing library, Tidal imports, past processor
  failures) as a background job, so "similar songs" works across the whole catalog.
  The job is single-flight (a second start while one runs returns `409`), is
  cancellable (a shutdown signal stops the worker goroutine), and finished jobs
  are evicted from the in-memory store after a 1-hour retention TTL.
- New offline test suites (E2 review): `pkg/config` (env resolution,
  table-driven), `pkg/metadata` (`GenerateEmbeddingForSong` happy/failure paths
  via `httptest` + `go-sqlmock`), and `pkg/handlers` backfill tests for the
  admin gate (`AdminOnly` 403), status happy path, per-song Done/Failed
  accounting, and the single-flight 409.
- Security-review test suites: upload playlist-ownership rejection
  (`pkg/handlers/upload_playlist_test.go`), migration renumbering
  (`pkg/db/db_test.go`), export-job owner scoping
  (`pkg/export/export_owner_test.go`, `pkg/handlers/export_status_test.go`),
  MinIO credential defaults (`pkg/config/config_test.go`), and internal-field
  JSON redaction (`pkg/models/models_test.go`).

### Changed
- **Playlists sort server-side, newest first by default** (E6): playlist tracks
  now default to most-recently-added first. The Title, Artist, and Added
  column headers sort server-side and the choice persists per playlist
  (`playlists.sort_key`, `PUT /api/playlists/{id}` with `sort_key`); plain
  `GET /api/playlists/{id}` now honours the persisted key, `?sort_by=` remains
  an explicit override. Drag-reordering a playlist persists the whole
  on-screen order via `PUT /api/playlists/{id}/order` and switches it to
  position order. Migration `0009` adds `playlist_songs.added_at` and
  `playlists.sort_key`.
- **Migration renumbering repair**: `db.MigrateAll` rewrites legacy
  `schema_migrations` rows whose filenames were renumbered when
  `0002_add_playlist_genre` was inserted (old `0002`-`0004` → `0003`-`0005`),
  so an applied database never re-executes a renamed file — notably the
  destructive `0005_fix_embedding_dimensions` (`DROP TABLE song_embeddings`).
  Migration files themselves remain immutable.
- **MinIO secrets have no defaults**: `MINIO_ACCESS_KEY` / `MINIO_SECRET_KEY`
  no longer fall back to `minioadmin`; the server fails fast at boot when they
  are unset (directive 3). `.env.example` and `README.md` document them as
  required. The compose bootstrap no longer marks the MinIO bucket
  world-readable (`mc anonymous set public` removed) — audio is served through
  the authenticated stream/download endpoints.
- **Embedding dimension guard**: `db.SaveSongEmbedding` and `db.FindSimilarSongs`
  now reject vectors whose width is not exactly 38 in Go, before building any
  SQL (`db.EmbeddingDim` is the single source of the contract).
- `metadata.NewProcessor` returns an error instead of calling `log.Fatalf`, so
  a MusicBrainz client failure on an upload or backfill request returns a
  sanitized 500 rather than killing the server process.
- Finished export and Tidal-import jobs are evicted from their in-memory
  stores after a 1-hour retention TTL (previously they leaked for the process
  lifetime).
- The server now shuts down gracefully on SIGINT/SIGTERM: in-flight requests
  drain within a 30-second timeout and any running backfill job is cancelled.
- `config.DefaultSimilarSongsLimit` is the single definition of the default
  similar-songs count (used by `New()` and the handler clamp).
- `docker-compose.yml` passes `SIMILAR_SONGS_LIMIT` (default 3) and
  `EXPORT_CONCURRENCY` (default 4) through to the backend container.
- **Similar songs limit** (E2): the number of similar tracks returned by
  `GET /api/songs/{id}/similar` is now configurable via `SIMILAR_SONGS_LIMIT`
  (default 3) instead of a hardcoded value.
- **Shared catalog** (E1): the song catalog is now global — any authenticated user
  can list, stream, and download any track. Library listing, streaming, and
  download are no longer gated on per-user `user_songs` membership; a user's
  rating is still shown via a `LEFT JOIN`. Playlists and ratings remain per-user.
  Deleting a user no longer garbage-collects shared songs (only their ratings
  and playlists are removed).
- **Security hardening** (E1 follow-up): genre editing (`PUT /api/songs/{id}/genre`)
  is now admin-only to prevent a compromised account from corrupting shared
  metadata. Added `DELETE /api/admin/songs/{songID}` for admins to purge a song
  from the catalog (DB row + MinIO object), addressing monotonic storage growth.
- **Export performance** (E1 follow-up): song resolution in the export path is
  now a single batched `WHERE id = ANY($1)` query instead of one query per song
  (N+1 eliminated). The export worker uses a bounded worker pool
  (`EXPORT_CONCURRENCY`, default 4) so independent MinIO reads + disk writes run
  in parallel. `DELETE /api/admin/songs/{id}` now deletes the DB row and the
  storage object concurrently.
- Rewrote the `.github` Copilot configuration (agents, instructions, skills,
  PR template, CI) to a modernized layout, and added a repo-root `REVIEW.md`
  capturing the project's hard invariants. Added dedicated instruction files
  and scoped review skills (`/audio-processor-review`, `/frontend-review`) for
  the audio-processor (Essentia/FastAPI) and the frontend (React/Vite/Chakra),
  plus a VectorChord docs-grounding section. Developer-process only; no
  runtime behaviour change.
- Subsonic password auth now verifies the password against the stored bcrypt hash.
- Subsonic token auth fails closed (not supported with one-way bcrypt storage).
- `GetAllArtists` and `Search` aggregate from the `songs` table (the `artists`/
  `albums` tables do not exist in the schema).
- Audio processor (`audio-processor/audio_processor/main.py`) rewritten to use
  `es.Extractor`, producing the 38-dim embedding the DB column expects; rejects
  non-audio uploads with 400; uses a unique temp file per request.
- Auth middleware requires the `Bearer ` prefix when an `Authorization` header is
  present (query-param `?token=` fallback retained for audio streaming).

### Fixed
- **Security:** IDOR on upload — `POST /api/upload` accepted an arbitrary
  `playlist_id` from the form body without an ownership check, letting a user
  add songs to (and learn the existence of) another user's playlist. The ID is
  now parsed strictly and verified against the JWT user
  (`WHERE id = $1 AND user_id = $2`): foreign or unknown ids → 404, malformed
  → 400, DB failure → sanitized 500.
- **Security:** Export job status (`GET /api/export/status?jobId=...`) returned
  any user's job snapshot to any authenticated user who knew or guessed the
  id. Jobs now record their owner (from the JWT at start) and the status route
  answers 403 for non-owners, mirroring the Tidal import-status route.
- **Security:** Song responses leaked the absolute MinIO object path
  (`file_path`) and the content-derived `fingerprint_hash` to every client;
  both are server-internal and now serialize as `json:"-"` on `models.Song`
  and `models.LibrarySong` (no frontend or Subsonic consumer uses them).
- Docs: `README.md` documented the similar-songs response as
  `{"similar_songs": [...]}`; the endpoint actually returns a bare JSON array.
  `docs/USER_GUIDE.md` still described a "••• → Find Similar Songs" flow that no
  longer exists (the feature lives in the player bar). Both corrected, and the
  three review docs/agents citations of the deleted
  `code-review-generic.instructions.md` now point at
  `code-review-biomuzak.instructions.md`.
- Frontend `npm run lint` crashed on load: `eslint.config.js` referenced  `reactHooks.configs.flat.recommended`, which does not exist in the installed
  `eslint-plugin-react-hooks` v5. Now uses the flat-compatible
  `configs['recommended-latest']`.
- **Security:** Subsonic auth bypass — any non-empty password previously
  authenticated successfully.
- **Security:** Path traversal in upload temp-file writer (now sanitized via
  `filepath.Base`).
- **Security:** IDOR on stream/download — any authenticated user could access any
  other user's uploads (now scoped to the requesting user).
- **Security:** Server refuses to start with the default/empty `JWT_SECRET`.
- `GetIndexes` panic on empty artist names.
- Race conditions in genre creation (`findOrCreateGenre`, `UpdateSongGenre`) and
  user registration (unique-violation now returns 409).
- Embedding dimension mismatch (processor now emits 38 dims, matching `VECTOR(38)`).
- Orphaned songs and their MinIO objects are garbage-collected on user deletion.
