package models

import (
	"time"
)

// Playlist represents a playlist in the database
// SortKey is the persisted column the GUI sorts by (added_at, title, artist
// or position); the server defaults to added_at when unset/unknown.
type Playlist struct {
	ID        int       `json:"id"`
	UserID    int       `json:"user_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	SongCount int       `json:"song_count"`
	SortKey   string    `json:"sort_key"`
	// OwnerName is the display name of the owning user, surfaced so clients
	// can label globally-discoverable collections.
	OwnerName string `json:"owner_name,omitempty"`
}

// PlaylistSong represents a song in a playlist, with its position.
// It embeds the Song model to include all song details.
type PlaylistSong struct {
	Song
	Position int       `json:"position"`
	AddedAt  time.Time `json:"added_at"`
}

// FullPlaylist represents a playlist along with its songs.
// This is likely what we'll return from the GetPlaylist handler.
type FullPlaylist struct {
	ID        int            `json:"id"`
	UserID    int            `json:"user_id"`
	Name      string         `json:"name"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	SortKey   string         `json:"sort_key"`
	OwnerName string         `json:"owner_name,omitempty"`
	Songs     []PlaylistSong `json:"songs"`
}
