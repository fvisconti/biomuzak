package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"go-postgres-example/pkg/models"
)

// playlistSortColumns maps the allowed playlist sort keys to their ORDER BY
// expressions. Only these literal values ever reach query text (whitelist —
// the same pattern as GetSongsByUserID's sortBy).
var playlistSortColumns = map[string]string{
	"added_at": `ps.added_at DESC, ps.position ASC`,
	"title":    `s.title COLLATE "C" ASC, ps.position ASC`,
	"artist":   `s.artist COLLATE "C" ASC, s.title COLLATE "C" ASC, ps.position ASC`,
	"position": `ps.position ASC`,
	"album":    `s.album COLLATE "C" ASC, ps.position ASC`,
	"year":     `s.year ASC, ps.position ASC`,
	"duration": `s.duration ASC, ps.position ASC`,
}

// playlistSortKeyError is returned for sort keys outside the whitelist.
var playlistSortKeyError = errors.New("invalid playlist sort key")

// IsInvalidPlaylistSortKey reports whether err marks an unknown sort key.
func IsInvalidPlaylistSortKey(err error) bool { return errors.Is(err, playlistSortKeyError) }

// CreatePlaylist inserts a new playlist for a user into the database.
func CreatePlaylist(db *sql.DB, userID int, name string) (*models.Playlist, error) {
	query := `
		INSERT INTO playlists (user_id, name)
		VALUES ($1, $2)
		RETURNING id, user_id, name, created_at, updated_at, sort_key
	`
	playlist := &models.Playlist{}
	err := db.QueryRow(query, userID, name).Scan(
		&playlist.ID,
		&playlist.UserID,
		&playlist.Name,
		&playlist.CreatedAt,
		&playlist.UpdatedAt,
		&playlist.SortKey,
	)
	if err != nil {
		return nil, err
	}
	return playlist, nil
}

// GetUserPlaylists retrieves all playlists owned by a specific user.
// GetAllPlaylists lists every playlist in the household, each with its
// owner's display name: collections are globally discoverable by policy.
func GetAllPlaylists(db *sql.DB) ([]models.Playlist, error) {
	query := `
		SELECT p.id, p.user_id, p.name, p.created_at, p.updated_at, p.sort_key,
		       COUNT(ps.song_id) as song_count, COALESCE(u.username, '') AS owner_name
		FROM playlists p
		LEFT JOIN users u ON u.id = p.user_id
		LEFT JOIN playlist_songs ps ON p.id = ps.playlist_id
		GROUP BY p.id, u.username
		ORDER BY p.created_at DESC
	`
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var playlists []models.Playlist
	for rows.Next() {
		var p models.Playlist
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.CreatedAt, &p.UpdatedAt, &p.SortKey, &p.SongCount, &p.OwnerName); err != nil {
			return nil, err
		}
		playlists = append(playlists, p)
	}
	return playlists, nil
}

// GetPlaylistByID retrieves a single playlist by ID for reading: any
// authenticated user may open any collection.
func GetPlaylistByID(db *sql.DB, playlistID int) (*models.Playlist, error) {
	query := `
		SELECT p.id, p.user_id, p.name, p.created_at, p.updated_at, p.sort_key,
		       COALESCE(u.username, '') AS owner_name
		FROM playlists p
		LEFT JOIN users u ON u.id = p.user_id
		WHERE p.id = $1
	`
	playlist := &models.Playlist{}
	err := db.QueryRow(query, playlistID).Scan(
		&playlist.ID,
		&playlist.UserID,
		&playlist.Name,
		&playlist.CreatedAt,
		&playlist.UpdatedAt,
		&playlist.SortKey,
		&playlist.OwnerName,
	)
	if err != nil {
		// Return the error, the handler can check for sql.ErrNoRows
		return nil, err
	}
	return playlist, nil
}

// GetOwnedPlaylistByID is the mutation guard: it returns the playlist only
// when it belongs to userID, so non-owners get sql.ErrNoRows (404).
func GetOwnedPlaylistByID(db *sql.DB, userID int, playlistID int) (*models.Playlist, error) {
	query := `
		SELECT id, user_id, name, created_at, updated_at, sort_key
		FROM playlists
		WHERE id = $1 AND user_id = $2
	`
	playlist := &models.Playlist{}
	err := db.QueryRow(query, playlistID, userID).Scan(
		&playlist.ID,
		&playlist.UserID,
		&playlist.Name,
		&playlist.CreatedAt,
		&playlist.UpdatedAt,
		&playlist.SortKey,
	)
	if err != nil {
		return nil, err
	}
	return playlist, nil
}

// GetPlaylistSongs retrieves all songs for a given playlist. Without a sort
// key (or with one outside the whitelist) they are ordered most-recent first
// (E6 default); otherwise by the whitelisted column.
func GetPlaylistSongs(db *sql.DB, playlistID int, sortBy string) ([]models.PlaylistSong, error) {
	order, ok := playlistSortColumns[sortBy]
	if !ok {
		order = playlistSortColumns["added_at"]
	}
	query := `
		SELECT
			s.id, s.fingerprint_hash, s.file_path, s.title, s.artist, s.album, s.year,
			s.genre_id, COALESCE(g.name, '') as genre, s.duration, s.bitrate, s.file_size, s.last_modified,
			ps.position, ps.added_at
		FROM songs s
		LEFT JOIN genres g ON s.genre_id = g.id
		JOIN playlist_songs ps ON s.id = ps.song_id
		WHERE ps.playlist_id = $1
		ORDER BY ` + order
	rows, err := db.Query(query, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var songs []models.PlaylistSong
	for rows.Next() {
		var song models.PlaylistSong
		// Scan into the embedded Song struct's fields directly
		if err := rows.Scan(
			&song.Song.ID, &song.Song.FingerprintHash, &song.Song.FilePath, &song.Song.Title, &song.Song.Artist, &song.Song.Album, &song.Song.Year,
			&song.Song.GenreID, &song.Song.Genre, &song.Song.Duration, &song.Song.Bitrate, &song.Song.FileSize, &song.Song.LastModified,
			&song.Position, &song.AddedAt,
		); err != nil {
			return nil, err
		}
		songs = append(songs, song)
	}
	return songs, nil
}

// GetPlaylistSongFilePaths returns only the stored file paths of a
// playlist's songs, in the playlist's persisted order. Used by exports that
// need paths but not the full song payload (e.g. the Serato crate), avoiding
// a 15-column scan per song.
func GetPlaylistSongFilePaths(db *sql.DB, playlistID int, sortBy string) ([]string, error) {
	order, ok := playlistSortColumns[sortBy]
	if !ok {
		order = playlistSortColumns["added_at"]
	}
	query := `
		SELECT s.file_path
		FROM songs s
		JOIN playlist_songs ps ON s.id = ps.song_id
		WHERE ps.playlist_id = $1
		ORDER BY ` + order
	rows, err := db.Query(query, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

// ErrPlaylistOrderMismatch marks a bulk order whose song set doesn't match
// the playlist's contents (wrong count or a duplicated song ID).
var ErrPlaylistOrderMismatch = errors.New("playlist order mismatch")

// UpdatePlaylistFields updates a playlist's name and/or sort key in a single
// statement, checking user ownership. NULL fields leave the existing value
// untouched (COALESCE). A sort key outside the whitelist is rejected before
// any DB access.
func UpdatePlaylistFields(db *sql.DB, userID int, playlistID int, name, sortKey sql.NullString) error {
	if sortKey.Valid {
		if _, ok := playlistSortColumns[sortKey.String]; !ok {
			return playlistSortKeyError
		}
	}
	query := `
		UPDATE playlists
		SET name = COALESCE($3, name), sort_key = COALESCE($4, sort_key), updated_at = NOW()
		WHERE id = $1 AND user_id = $2
	`
	res, err := db.Exec(query, playlistID, userID, name, sortKey)
	if err != nil {
		return err
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows // Not found or not authorized
	}
	return nil
}

// ReorderPlaylistSongs rewrites the positions of a playlist's songs to match
// the given full order (songIDs[0] becomes position 1, and so on). The list
// must contain exactly the playlist's songs, otherwise
// ErrPlaylistOrderMismatch is returned. Runs in one transaction.
func ReorderPlaylistSongs(db *sql.DB, playlistID int, songIDs []int) error {
	if len(songIDs) == 0 {
		return nil // empty playlist: nothing to order
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var count int
	err = tx.QueryRow("SELECT COUNT(*) FROM playlist_songs WHERE playlist_id = $1", playlistID).Scan(&count)
	if err != nil {
		return err
	}
	if count != len(songIDs) {
		return fmt.Errorf("%w: playlist has %d songs, got %d", ErrPlaylistOrderMismatch, count, len(songIDs))
	}
	seen := make(map[int]bool, len(songIDs))
	for _, songID := range songIDs {
		if seen[songID] {
			return fmt.Errorf("%w: duplicate song id %d", ErrPlaylistOrderMismatch, songID)
		}
		seen[songID] = true
	}

	for i, songID := range songIDs {
		res, err := tx.Exec("UPDATE playlist_songs SET position = $1 WHERE playlist_id = $2 AND song_id = $3", i+1, playlistID, songID)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return fmt.Errorf("%w: song %d not in playlist %d", ErrPlaylistOrderMismatch, songID, playlistID)
		}
	}

	return tx.Commit()
}

// DeletePlaylist deletes a playlist, checking for user ownership.
func DeletePlaylist(db *sql.DB, userID int, playlistID int) error {
	query := `
		DELETE FROM playlists
		WHERE id = $1 AND user_id = $2
	`
	res, err := db.Exec(query, playlistID, userID)
	if err != nil {
		return err
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows // Not found or not authorized
	}
	return nil
}

// AddSongsToPlaylist appends many songs to a playlist in ONE SQL statement,
// preserving the given order. Songs already in the playlist are skipped
// untouched (their position and added_at stay) and counted in skipped; no
// per-song round trip happens. A database error leaves the playlist
// unchanged. Returns (added, skipped, err).
func AddSongsToPlaylist(db *sql.DB, playlistID int, songIDs []int) (int, int, error) {
	if len(songIDs) == 0 {
		return 0, 0, nil
	}

	// Explicit VALUES rows with bound placeholders: database/sql cannot bind
	// a Go slice to one array parameter, and one statement keeps the whole
	// selection to a single round trip. $1 is the playlist id, $2..$N+1 the
	// song ids; the ordinal makes the insertion order deterministic.
	values := make([]string, len(songIDs))
	args := make([]any, 0, len(songIDs)+1)
	args = append(args, playlistID)
	for i, songID := range songIDs {
		// The cast pins the parameter type: without it the CTE column is
		// inferred as text and the integer join fails at runtime.
		values[i] = fmt.Sprintf("($%d::int, %d)", i+2, i+1)
		args = append(args, songID)
	}

	// fresh keeps only songs not already in the playlist; numbered assigns
	// dense positions (1..k) in selection order after the current max so a
	// skipped song leaves no gap; ON CONFLICT is the safety net for a
	// concurrent add of the same song.
	query := `
		WITH base AS (
			SELECT COALESCE(MAX(position), 0) AS max_pos
			FROM playlist_songs
			WHERE playlist_id = $1
		), wanted(song_id, ord) AS (
			VALUES ` + strings.Join(values, ", ") + `
		), fresh AS (
			SELECT w.song_id, w.ord
			FROM wanted w
			WHERE NOT EXISTS (
				SELECT 1 FROM playlist_songs ps
				WHERE ps.playlist_id = $1 AND ps.song_id = w.song_id
			)
		), numbered AS (
			SELECT song_id, ROW_NUMBER() OVER (ORDER BY ord) AS ord
			FROM fresh
		)
		INSERT INTO playlist_songs (playlist_id, song_id, position, added_at)
		SELECT $1, n.song_id, b.max_pos + n.ord, NOW()
		FROM numbered n CROSS JOIN base b
		ON CONFLICT (playlist_id, song_id) DO NOTHING
	`

	res, err := db.Exec(query, args...)
	if err != nil {
		return 0, 0, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, 0, err
	}
	added := int(affected)
	if added > len(songIDs) {
		added = len(songIDs)
	}
	return added, len(songIDs) - added, nil
}

// PlaylistsContainingSongs maps each of the caller's playlists to the
// selected song ids it already contains (only playlists with at least one
// match appear). Used by the add-to-playlist dialog to flag already-present
// songs before adding.
func PlaylistsContainingSongs(db *sql.DB, userID int, songIDs []int) (map[int][]int, error) {
	result := make(map[int][]int)
	if len(songIDs) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(songIDs))
	args := make([]any, 0, len(songIDs)+1)
	args = append(args, userID)
	for i, id := range songIDs {
		placeholders[i] = fmt.Sprintf("$%d", i+2)
		args = append(args, id)
	}
	query := "SELECT ps.playlist_id, ps.song_id FROM playlist_songs ps JOIN playlists p ON p.id = ps.playlist_id WHERE p.user_id = $1 AND ps.song_id IN (" +
		strings.Join(placeholders, ", ") + ") ORDER BY ps.playlist_id, ps.song_id"
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var playlistID, songID int
		if err := rows.Scan(&playlistID, &songID); err != nil {
			return nil, err
		}
		result[playlistID] = append(result[playlistID], songID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// AddSongToPlaylist adds a song to a playlist.
func AddSongToPlaylist(db *sql.DB, playlistID int, songID int, position int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Remove the song if it's already in the playlist to handle re-ordering.
	_, err = tx.Exec("DELETE FROM playlist_songs WHERE playlist_id = $1 AND song_id = $2", playlistID, songID)
	if err != nil {
		return err
	}

	// If position is not specified (<= 0), append to the end.
	if position <= 0 {
		err = tx.QueryRow("SELECT COALESCE(MAX(position), 0) + 1 FROM playlist_songs WHERE playlist_id = $1", playlistID).Scan(&position)
		if err != nil {
			return err
		}
	} else {
		// Shift existing songs to make space.
		_, err = tx.Exec("UPDATE playlist_songs SET position = position + 1 WHERE playlist_id = $1 AND position >= $2", playlistID, position)
		if err != nil {
			return err
		}
	}

	// Insert the song at the desired position (added_at marks the add time).
	_, err = tx.Exec("INSERT INTO playlist_songs (playlist_id, song_id, position, added_at) VALUES ($1, $2, $3, NOW())", playlistID, songID, position)
	if err != nil {
		return err
	}

	return tx.Commit()
}

// RemoveSongFromPlaylist removes a song from a playlist and re-orders the remaining songs.
func RemoveSongFromPlaylist(db *sql.DB, playlistID int, songID int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var removedPosition int
	err = tx.QueryRow("SELECT position FROM playlist_songs WHERE playlist_id = $1 AND song_id = $2", playlistID, songID).Scan(&removedPosition)
	if err != nil {
		if err == sql.ErrNoRows {
			// Song isn't in the playlist, so there's nothing to do.
			return nil
		}
		return err
	}

	_, err = tx.Exec("DELETE FROM playlist_songs WHERE playlist_id = $1 AND song_id = $2", playlistID, songID)
	if err != nil {
		return err
	}

	// Shift subsequent songs to close the gap.
	_, err = tx.Exec("UPDATE playlist_songs SET position = position - 1 WHERE playlist_id = $1 AND position > $2", playlistID, removedPosition)
	if err != nil {
		return err
	}

	return tx.Commit()
}

// GetOrCreatePlaylist retrieves a playlist by name for a user, or creates it if it doesn't exist.
func GetOrCreatePlaylist(db *sql.DB, userID int, name string) (*models.Playlist, error) {
	// Try to find existing playlist
	query := `SELECT id, user_id, name, created_at, updated_at, sort_key FROM playlists WHERE user_id = $1 AND name = $2`
	playlist := &models.Playlist{}
	err := db.QueryRow(query, userID, name).Scan(
		&playlist.ID,
		&playlist.UserID,
		&playlist.Name,
		&playlist.CreatedAt,
		&playlist.UpdatedAt,
		&playlist.SortKey,
	)
	if err == nil {
		return playlist, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}

	// Create new playlist if not found
	return CreatePlaylist(db, userID, name)
}

// GetSongPlaylistNames maps song IDs to the names of the playlists that
// contain them, sorted by name.
func GetSongPlaylistNames(ctx context.Context, db *sql.DB) (map[int][]string, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT ps.song_id, p.name
		FROM playlist_songs ps
		JOIN playlists p ON p.id = ps.playlist_id
		ORDER BY ps.song_id, p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[int][]string{}
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = append(out[id], name)
	}
	return out, rows.Err()
}
