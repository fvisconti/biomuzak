package db

import (
	"context"
	"database/sql"
	"fmt"

	"go-postgres-example/pkg/models"
)

// fullSongSelect is the shared column list for subsonic browsing queries.
// Genre is COALESCEd so songs without a genre scan cleanly into a string.
const fullSongSelect = `
	SELECT s.id, s.title, s.artist, s.album, s.year,
	       COALESCE(g.name, ''), s.duration, s.bitrate, s.file_size, s.last_modified,
	       s.fingerprint_hash, s.file_path
	FROM songs s
	LEFT JOIN genres g ON s.genre_id = g.id`

// scanFullSong scans one full-song row.
func scanFullSong(row interface{ Scan(...any) error }) (*models.Song, error) {
	var song models.Song
	err := row.Scan(&song.ID, &song.Title, &song.Artist, &song.Album, &song.Year,
		&song.Genre, &song.Duration, &song.Bitrate, &song.FileSize, &song.LastModified,
		&song.FingerprintHash, &song.FilePath)
	if err != nil {
		return nil, err
	}
	return &song, nil
}

// GetSongFull retrieves a song with all fields needed for the Subsonic Song
// model (id, year, genre, duration, bitrate, size, last_modified).
func GetSongFull(ctx context.Context, db *sql.DB, songID int) (*models.Song, error) {
	row := db.QueryRowContext(ctx, fullSongSelect+" WHERE s.id = $1", songID)
	return scanFullSong(row)
}

// GetAllAlbums lists distinct (artist, album) pairs, ordered for stable
// Subsonic getAlbums responses.
func GetAllAlbums(ctx context.Context, db *sql.DB) ([]*models.Album, error) {
	rows, err := db.QueryContext(ctx,
		"SELECT DISTINCT artist, album FROM songs WHERE album IS NOT NULL AND album != '' ORDER BY artist, album")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var albums []*models.Album
	for rows.Next() {
		var album models.Album
		if err := rows.Scan(&album.Artist, &album.Name); err != nil {
			return nil, err
		}
		albums = append(albums, &album)
	}
	return albums, rows.Err()
}

// GetSongsByAlbum lists the songs of one album, ordered by id for stable
// playback order.
func GetSongsByAlbum(ctx context.Context, db *sql.DB, artist, album string) ([]*models.Song, error) {
	rows, err := db.QueryContext(ctx, fullSongSelect+" WHERE s.artist = $1 AND s.album = $2 ORDER BY s.id", artist, album)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var songs []*models.Song
	for rows.Next() {
		song, err := scanFullSong(rows)
		if err != nil {
			return nil, err
		}
		songs = append(songs, song)
	}
	return songs, rows.Err()
}

// GetSongsByArtist lists all songs by one artist.
func GetSongsByArtist(ctx context.Context, db *sql.DB, artist string) ([]*models.Song, error) {
	rows, err := db.QueryContext(ctx, fullSongSelect+" WHERE s.artist = $1 ORDER BY s.album, s.id", artist)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var songs []*models.Song
	for rows.Next() {
		song, err := scanFullSong(rows)
		if err != nil {
			return nil, err
		}
		songs = append(songs, song)
	}
	return songs, rows.Err()
}

// GetAlbumsByArtist lists the distinct albums of one artist.
func GetAlbumsByArtist(ctx context.Context, db *sql.DB, artist string) ([]*models.Album, error) {
	rows, err := db.QueryContext(ctx,
		"SELECT DISTINCT album FROM songs WHERE artist = $1 AND album IS NOT NULL AND album != '' ORDER BY album", artist)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var albums []*models.Album
	for rows.Next() {
		var album models.Album
		if err := rows.Scan(&album.Name); err != nil {
			return nil, err
		}
		album.Artist = artist
		albums = append(albums, &album)
	}
	return albums, rows.Err()
}

// GetArtistList lists distinct artists with their album count (Subsonic
// getArtists/getIndexes enrichment).
func GetArtistList(ctx context.Context, db *sql.DB) ([]*models.Artist, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT artist, COUNT(DISTINCT album)
		   FROM songs
		  WHERE artist IS NOT NULL AND artist != ''
		  GROUP BY artist
		  ORDER BY artist`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var artists []*models.Artist
	for rows.Next() {
		var a models.Artist
		var albumCount int
		if err := rows.Scan(&a.Name, &albumCount); err != nil {
			return nil, err
		}
		a.AlbumCount = albumCount
		artists = append(artists, &a)
	}
	return artists, rows.Err()
}

// GetRandomSongs picks up to limit random songs (Subsonic getRandomSongs).
func GetRandomSongs(ctx context.Context, db *sql.DB, limit int) ([]*models.Song, error) {
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := db.QueryContext(ctx, fullSongSelect+" ORDER BY random() LIMIT $1", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var songs []*models.Song
	for rows.Next() {
		song, err := scanFullSong(rows)
		if err != nil {
			return nil, err
		}
		songs = append(songs, song)
	}
	return songs, rows.Err()
}

// GenreCount is one genre with library counts.
type GenreCount struct {
	Name       string
	SongCount  int
	AlbumCount int
}

// GetGenreCounts returns every genre with the number of songs and albums in it.
func GetGenreCounts(ctx context.Context, db *sql.DB) ([]GenreCount, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT g.name, COUNT(DISTINCT s.id) AS song_count, COUNT(DISTINCT s.album) AS album_count
		FROM genres g
		LEFT JOIN songs s ON s.genre_id = g.id
		GROUP BY g.name
		ORDER BY g.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []GenreCount
	for rows.Next() {
		var g GenreCount
		if err := rows.Scan(&g.Name, &g.SongCount, &g.AlbumCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// AlbumListQuery carries the getAlbumList2 contract parameters.
type AlbumListQuery struct {
	Type     string
	Size     int
	Offset   int
	YearFrom int
	YearTo   int
	HasYears bool
	UserID   int
}

// GetAlbumList returns one page of the album directory, honouring the
// Subsonic size/offset/type contract with parameterized SQL only.
func GetAlbumList(ctx context.Context, db *sql.DB, q AlbumListQuery) ([]*models.Album, error) {
	// Play counts are not tracked, so frequent falls back to last_modified.
	orderBy := "MAX(last_modified) DESC"
	switch q.Type {
	case "random":
		orderBy = "RANDOM()"
	case "alphabeticalByName":
		orderBy = "album ASC, artist ASC"
	case "alphabeticalByArtist":
		orderBy = "artist ASC, album ASC"
	}

	from := "SELECT artist, album FROM songs WHERE album IS NOT NULL AND album != ''"
	args := []interface{}{}
	col := ""
	if q.Type == "star" {
		from = "SELECT s.artist, s.album FROM songs s" +
			" JOIN user_songs us ON us.song_id = s.id" +
			" WHERE us.user_id = $1 AND us.rating > 0" +
			" AND s.album IS NOT NULL AND s.album != ''"
		args = append(args, q.UserID)
		col = "s."
	}
	if q.HasYears {
		from += fmt.Sprintf(" AND %syear BETWEEN $%d AND $%d", col, len(args)+1, len(args)+2)
		args = append(args, q.YearFrom, q.YearTo)
	}
	query := from + " GROUP BY artist, album ORDER BY " + orderBy +
		fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	args = append(args, q.Size, q.Offset)

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var albums []*models.Album
	for rows.Next() {
		var album models.Album
		if err := rows.Scan(&album.Artist, &album.Name); err != nil {
			return nil, err
		}
		albums = append(albums, &album)
	}
	return albums, rows.Err()
}

// GetArtistIndex lists every artist with its song/album counts (the
// getArtist-without-id directory some clients expect).
func GetArtistIndex(ctx context.Context, db *sql.DB) ([]*models.ArtistCount, error) {
	rows, err := db.QueryContext(ctx,
		"SELECT artist, COUNT(*) AS songs_count, COUNT(DISTINCT album) AS album_count"+
			" FROM songs WHERE artist IS NOT NULL AND artist != ''"+
			" GROUP BY artist ORDER BY artist")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*models.ArtistCount
	for rows.Next() {
		var a models.ArtistCount
		if err := rows.Scan(&a.Name, &a.Songs, &a.Albums); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}
