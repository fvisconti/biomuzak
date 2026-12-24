# biomuzak User Guide

Welcome to biomuzak! This guide will help you get started with your self-hosted music manager.

## Table of Contents

1. [Installation](#installation)
2. [Getting Started](#getting-started)
3. [Uploading Music](#uploading-music)
4. [Importing a local folder](#importing-a-local-folder)
5. [Browsing Your Library](#browsing-your-library)
6. [Creating Playlists](#creating-playlists)
7. [Discovering Similar Songs](#discovering-similar-songs)
8. [Importing from Tidal](#importing-from-tidal)
9. [Using Mobile Apps](#using-mobile-apps)
10. [Tips & Tricks](#tips--tricks)
11. [Troubleshooting](#troubleshooting)

## Installation

### Option 1: Docker (Recommended)

The easiest way to install biomuzak is using Docker:

1. **Install Docker and Docker Compose**:
   - Docker Desktop (Windows/Mac): https://www.docker.com/products/docker-desktop
   - Docker Engine (Linux): https://docs.docker.com/engine/install/

2. **Download biomuzak**:
   ```bash
   git clone https://github.com/fvisconti/biomuzak.git
   cd biomuzak
   ```

3. **Configure the application**:
   ```bash
   cp .env.example .env
   nano .env  # Edit with your preferred editor
   ```
   
   **Important**: Change these settings:
   - `POSTGRES_PASSWORD`: Choose a strong password
   - `JWT_SECRET`: Generate a random string (run `openssl rand -base64 32`)

4. **Start biomuzak**:
   ```bash
   docker compose up -d
   ```

5. **Access the web interface**:
   Open your browser and go to http://localhost:3000

### Option 2: Manual Installation

See the [Development Setup](README.md#development-setup) section in the main README.

## Getting Started

### Getting Access

biomuzak supports two onboarding modes:

1. **Invite-only (default)**
   - Public registration is disabled by default.
   - An administrator creates user accounts from the Admin page.
   - Ask your administrator for your username and password.

2. **Public registration (optional)**
   - If enabled by the server (`ALLOW_REGISTRATION=true`), a Register page is available.
   - You can create your own account by providing username, email, and password.

### Logging In

1. Enter your username and password
2. Click **Login**
3. You'll be taken to your music library

### Admin: Inviting Users

If you are an administrator:

1. Login with your admin account
2. Open the Admin page (the **Admin Users** entry in the sidebar)
3. Review existing users and delete users from the table
   - Deletion asks for confirmation first

Creating users is currently available only through the admin API
(`POST /api/admin/users` with `{username, password, email?, is_admin?}`;
passwords are hashed on the server, email is optional). The web form for
this step is not built yet — the page lists and deletes, nothing more.

## Uploading Music

biomuzak supports common audio formats including MP3, FLAC, AAC, OGG, and more.

Files **without embedded tags** are still accepted: they are ingested with the
filename as title (Navidrome-style) instead of being rejected, so nothing in
your library is silently skipped.

### Web Upload

1. **Navigate to the upload page**:
   - Click the **Upload** button in the navigation bar
   - Or drag and drop files anywhere on the library page

2. **Select your music files**:
   - Click **Choose Files** or drag files into the upload area
   - You can select multiple files at once
   - Folders are processed recursively

3. **Wait for processing**:
   - Files are uploaded to the server
   - Metadata is extracted automatically
   - Audio features are analyzed (this may take a moment)
   - Progress is shown for each file

4. **View your music**:
   - Once uploaded, songs appear in your library immediately

### Metadata

biomuzak automatically extracts metadata from your audio files:
- **Title** - from ID3 tags or filename
- **Artist** - from ID3 tags
- **Album** - from ID3 tags
- **Year** - from ID3 tags
- **Genre** - enhanced using MusicBrainz database when available
- **Duration** - calculated from file
- **Bitrate** - extracted from file

### Bulk Upload Tips

- Upload entire albums or folders at once
- Well-tagged files provide better organization
- Genre detection works best when artist names are accurate
- Large files (FLAC) take longer to process

## Importing a local folder

If your music already lives on the server, admins can ingest a whole directory
tree in one go from **Upload → Import a server folder**:

1. Enter an absolute path (e.g. `/bigd/muzak`) and press **Import**.
2. The app walks the tree and ingests every supported audio file
   (MP3, FLAC, WAV, M4A, OGG, case-insensitive; everything else is ignored).
3. Each **top-level folder becomes a playlist** named after the folder; files
   in subfolders join that playlist as well. Files sitting directly in the
   root are ingested without a playlist.
4. Files already in the library (matched by content hash) are never stored
   twice; an existing song is simply linked to the folder's playlist.

Progress (processed / total / failed and the file being processed) is shown
live, and the job can be cancelled while it runs. Only one import job runs at
a time; a second start returns an error until the first finishes.

Embeddings are computed **in the background**: the import finishes once the
files are ingested and linked, then a second phase fills in the 768-dim
vectors for every song missing one (including songs left behind by an
cancelled run). The card shows `Embeddings: X/Y` while that phase runs, and
the library is fully usable before it ends — "similar songs" simply gets
better as embeddings land. The same phase can be re-run on demand with the
admin embedding-backfill endpoint.

## Browsing Your Library

### Library View

The sidebar can be collapsed to a narrow icon rail with the chevron in its
header (the choice is remembered between visits).

The library displays all your music in a sortable, filterable table:

- **Search**: Type in the search box to filter by any field
- **Cover art**: each row shows a small thumbnail of the file's embedded
  cover art; files without artwork get a neutral placeholder
- **Sort**: Click column headers to sort
- **Play**: Click the play button on a row
- **Select & download**: Tick the row checkboxes to select songs (the header
  checkbox selects the current page; selections survive page changes), then
  **Download N selected** saves them as one zip archive. Selections larger
  than `MAX_ARCHIVE_SONGS` (default 200) are refused with a message
- **Select & add to playlist**: With songs selected, click **Add to playlist**,
  pick one of your playlists, or type a new name and click **Create & add** —
  the new playlist is created with the selected songs already in it.
  Playlists that already contain the selection are flagged ("Already in
  playlist" / "k of n already in"); songs already in the target playlist are
  skipped, never duplicated or moved
- **Rate**: Click stars to rate songs (1-5 stars)
- **Pagination**: the table shows 100 rows per page — use **Previous/Next**
  below it; selections and sort order survive page changes

### Filters

Use the filter options to find music:
- **Artist**: View all songs by an artist
- **Album**: Browse complete albums
- **Genre**: Filter by musical genre. Each stored audio file also carries
  `genre`/`artist` tags on the file itself, so the library can be browsed from
  outside the app; changing a song's genre keeps the tag in sync.
- **Year**: Find music from specific years
- **Rating**: Show only your favorite songs

### Playing Music

1. **Click on a song** to start playback
2. Use the **player controls** at the bottom:
   - Play/Pause
   - Previous/Next track
   - Volume slider and mute button (the level is remembered in the browser)
   - Progress bar (click to seek)
3. The player continues playing as you browse
4. Playback **streams** from the server: audio starts as soon as the first
   chunks buffer and seeking issues range requests — nothing is downloaded in
   full before playback, however long the track

## Creating Playlists

Playlists are **shared across the household**: every user on the server can
see and open every playlist (also from Subsonic apps), and each shows its
owner. Only the owner can rename it, delete it, or change its tracks; ratings
stay personal to each user.

Playlists help you organize your favorite music.

### Creating a New Playlist

1. Click **Playlists** in the navigation
2. Click **New Playlist**
3. Enter a name and optional description
4. Click **Create**

### Adding Songs to Playlists

**Method 1: From the song**
1. Find a song in your library
2. Click the **•••** (more) button
3. Select **Add to Playlist**
4. Choose the playlist

**Method 2: From the playlist**
1. Open the playlist
2. Click **Add Songs**
3. Select songs from your library
4. Click **Add Selected**

### Managing Playlists

- **Rename**: Click the playlist name to edit
- **Sort**: Click the **Title**, **Artist**, **Album**, **Year**, or **Duration**
  column header to sort; the choice is saved with the playlist (new songs
  appear most-recent first by default)
- **Reorder songs**: Drag and drop songs in the playlist — a manual order switches the playlist to that arrangement and keeps it
- **Select & download**: Tick row checkboxes (header checkbox selects the
  current page), then **Download N selected** saves them as one zip archive
- **Select & add to playlist**: Check songs here or in the library, click
  **Add to playlist**, choose a playlist you own, or create a new one via
  **Create & add** — the selection lands in the new playlist automatically.
  Playlists that already contain the selection are flagged and skipped songs
  are left untouched
- **Remove from playlist**: Click the **X** next to a song — this only removes
  the playlist entry; the song stays in the shared library and its audio file
  is never touched
- **Delete playlist**: Click **Delete Playlist** — deletes the playlist only;
  songs stay in your library and audio files are never deleted

Songs are **never deleted physically** anywhere in biomuzak: no playlist
button or library action removes an audio file from disk or object storage.

Playlists with many songs render 30 rows at a time; use the page-size
selector (30/50/100) and Prev/Next above or below the table to page through
them. Drag-to-reorder works within the loaded pages and preserves the full
order.

### Exporting a Playlist to Serato

Serato DJ cannot import playlist files, but it reads crate files
(`.crate`) from the volume that holds the music (its portable-library
mechanism). The **Export to Serato** button on a playlist produces such a
crate with the tracks remapped to your drive:

1. On the playlist page, click **Export to Serato**.
2. Enter the path where the library root is mirrored on your drive (for
   example `/Volumes/toblerone/Playlists` if the server's library folder is
   mirrored there). The dialog shows where the crate must be dropped.
3. Download the `.crate` file and copy it into the shown `_Serato_/Subcrates/`
   folder on the drive (create the folders if they don't exist yet).
   Close Serato while you copy it — it rewrites its library on exit.
4. Restart Serato with the drive connected: the crate appears and its
   tracks link to the files on the drive. Tracks whose files are not on the
   drive show as missing.

The crate keeps the playlist's current sort order.

## Discovering Similar Songs

biomuzak uses AI to find songs similar to ones you love.

### How It Works

When you upload a song, biomuzak:
1. Analyzes the audio characteristics
2. Computes a 768-dim audio fingerprint (MAEST, Essentia) — a learned
   representation of the track's musical character
3. Stores this fingerprint
4. Compares fingerprints to find similar songs

### Finding Similar Songs

Similar tracks are tied to whatever is currently playing:

1. **Play any song** (from the library, a playlist, or an album).
2. In the **player bar** at the bottom, click **Similar**.
3. A panel lists the closest tracks to the playing song, sorted by similarity
   score. Click a row to play it.

The number of tracks shown is configured by `SIMILAR_SONGS_LIMIT` (default 3).

### Tips for Better Recommendations

- Upload more music for better matches
- Similar songs work best with 50+ tracks in your library
- Works across genres (finds similar sounds, not just genre matches)

### For Admins: Embedding Backfill

New uploads generate their embedding automatically, but songs imported before
this feature (or uploads whose audio-processor call failed) have none, so they
never appear as "similar". An admin can generate the missing embeddings in one
shot:

```bash
# Start the job (admin token required). Returns a jobId immediately.
curl -X POST -H "Authorization: Bearer $ADMIN_TOKEN" \
  http://localhost:8080/api/admin/embeddings/backfill

# Poll progress until "status" is "done".
curl -H "Authorization: Bearer $ADMIN_TOKEN" \
  "http://localhost:8080/api/admin/embeddings/backfill/status?jobId=<jobId>"
```

Only one backfill can run at a time — a second start while one is running
returns `409 Conflict`. The job walks every song without an embedding and
records per-song success/failure counts in the status snapshot.

## Importing from Tidal

The **Tidal** page imports audio from Tidal straight into your library.

### Pairing and the operator gate

Tidal access needs a server-side pairing: an operator signs in to Tidal once
(OAuth redirect or device flow, chosen by `TIDAL_AUTH_FLOW`). Pairing is
**disabled by default** (`TIDAL_PAIRING_ENABLED=false`) because Tidal's auth
service currently rejects the client credentials available to self-hosted
apps; while disabled the connect button is greyed out with an explanation.
Once an operator enables the gate, the page walks you through approval and
stores the credentials server-side — they never leave the server.

### How It Works

1. Open the **Tidal** page and search for an artist, playlist, or track.
2. Pick the tracks you want (you can edit title/artist/year per track in the table).
3. Optionally enter a **playlist name** — imported songs are collected into a playlist with that name.
4. Choose download quality and whether to include singles, then start the import.
5. The import runs in the background — progress (done/failed) is shown until complete. Downloaded tracks are processed by the audio-processor service (Tidal credentials must be configured on the server).

### Paste a Link

Instead of browsing, paste a Tidal **playlist**, **album**, or **track** link
(e.g. `https://tidal.com/playlist/pl…`) into the box below the import bar and
press **Import link** — the linked tracks are resolved, downloaded, and
imported with the same progress view (video items are skipped; album and
playlist links feed the name into genre auto-matching).

### Genre Auto-Matching

If you give the import a playlist name that resembles a known genre
(e.g. **“Deep House Mix”**), the server matches it against the genre catalogue
and stamps the matched genre on the imported songs and the playlist. You can
refine it afterwards from the library. The genre itself is matched by name
similarity — “deep house mix” → “Deep House”.

## Using Mobile Apps

biomuzak is compatible with Subsonic mobile clients, letting you stream your music on the go.

### Recommended Apps

**Android:**
- **DSub** (Google Play) - Full-featured, active development
- **Ultrasonic** (F-Droid) - Open source, privacy-focused

**iOS:**
- **play:Sub** (App Store) - Native iOS design
- **Amperfy** (App Store) - Modern interface

### Setting Up a Mobile App

1. **Install a Subsonic-compatible app** from your app store

2. **Add your server**:
   - Server Address: `http://your-server-ip:8080/rest`
     - Replace `your-server-ip` with your server's IP address
     - If using a domain: `https://music.yourdomain.com/rest`
   - Username: Your biomuzak username
   - Password: Your biomuzak password — or use **token auth** (supported by
     most apps): get your token by calling `GET /api/subsonic/token` with
     your biomuzak JWT. Tokens are derived from your username and the
     server's `JWT_SECRET`, so rotating the secret revokes them.
   - **Self-hosters**: the server refuses to start with a short or well-known
     `JWT_SECRET` — set a random 32+ character value in your `.env`
     (e.g. `openssl rand -hex 32`).
   - Server Name: "biomuzak" (or any name you prefer)

3. **Test the connection**:
   - The app will test connectivity
   - If successful, you'll see your music library

### Remote Access

To access biomuzak outside your home network:

**Option 1: VPN (Recommended)**
- Set up a VPN (WireGuard, Tailscale, etc.)
- Connect to your VPN, then access biomuzak normally
- Most secure option

**Option 2: Reverse Proxy with HTTPS**
- Use nginx or Caddy as a reverse proxy
- Obtain an SSL certificate (Let's Encrypt)
- Configure DNS to point to your server
- Enable authentication

**Option 3: Port Forwarding**
- Forward port 8080 on your router
- Access via public IP: `http://public-ip:8080`
- ⚠️ Less secure - use strong passwords

## Tips & Tricks

### Organizing Your Library

- **Use consistent metadata**: Edit tags before uploading
- **Album folders**: Keep albums in separate folders
- **Naming convention**: `Artist - Album (Year)` folder structure
- **Cover art**: Embed album art in files for best results

### Performance

- **Large libraries**: biomuzak handles thousands of songs
- **First upload**: Initial processing is slower (audio analysis)
- **Subsequent uploads**: Faster as embeddings are generated
- **Search**: Near-instant search even with 10,000+ songs

### Backup Your Data

Your music data is stored in two places:

1. **Audio files**: In the upload directory (default: `./uploads`)
2. **Database**: PostgreSQL database

**Docker backup**:
```bash
# Backup database
docker compose exec postgres pg_dump -U musicuser musicdb > backup.sql

# Backup audio files
cp -r ./uploads /path/to/backup/
```

### Keyboard Shortcuts

- **Space**: Play/Pause
- **Arrow Right**: Next track
- **Arrow Left**: Previous track
- **Arrow Up**: Volume up
- **Arrow Down**: Volume down
- **/** or **Ctrl+F**: Focus search

## Troubleshooting

### Cannot access biomuzak after installation

1. **Check if services are running**:
   ```bash
   docker compose ps
   ```
   All services should be "Up"

2. **Check logs**:
   ```bash
   docker compose logs backend
   docker compose logs frontend
   ```

3. **Verify ports**:
   - Frontend: http://localhost:3000
   - Backend: http://localhost:8080
   - Ensure ports aren't used by other applications

### Upload fails or hangs

1. **Check file format**: Ensure it's a supported audio format
2. **File size**: Very large files (>500MB) may timeout
3. **Check audio processor**:
   ```bash
   docker compose logs audio-processor
   ```
4. **Disk space**: Ensure sufficient space for uploads

### Mobile app cannot connect

1. **Verify server address**: Include `/rest` at the end
2. **Check firewall**: Ensure port 8080 is accessible
3. **Test in browser**: Try http://your-server-ip:8080/rest/ping.view
4. **Check credentials**: Username and password are correct

### Similar songs not working

1. **Minimum songs**: Need at least 10-20 songs for good results
2. **Wait for processing**: Embeddings generate after upload
3. **Check audio processor**: Ensure microservice is running
4. **View logs**: Check for errors in processing

### Songs not playing

1. **Check browser console**: Look for JavaScript errors
2. **Audio format**: Browser may not support the codec
3. **File exists**: Verify file wasn't moved or deleted
4. **Permissions**: Check file permissions in upload directory

### Database errors

1. **Check PostgreSQL is running**:
   ```bash
   docker compose logs postgres
   ```

2. **Verify credentials in .env**:
   - POSTGRES_USER
   - POSTGRES_PASSWORD
   - POSTGRES_DB

3. **Reset database** (⚠️ destroys all data):
   ```bash
   docker compose down -v
   docker compose up -d
   ```

### Getting Help

If you encounter issues:

1. **Check the logs**: `docker compose logs` shows all service logs
2. **GitHub Issues**: https://github.com/fvisconti/biomuzak/issues
3. **Documentation**: Review README.md for configuration details

## Support

For questions, bug reports, or feature requests:
- GitHub Issues: https://github.com/fvisconti/biomuzak/issues
- Read the [Developer Documentation](README.md)

Enjoy your music! 🎵
