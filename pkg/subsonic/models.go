package subsonic

import "encoding/xml"

// Response is the top-level response object for all Subsonic API calls
type Response struct {
	XMLName          xml.Name            `xml:"subsonic-response" json:"-"`
	Status           string              `xml:"status,attr" json:"status"`
	Version          string              `xml:"version,attr" json:"version"`
	XMLNS            string              `xml:"xmlns,attr" json:"xmlns"`
	Error            *Error              `xml:"error,omitempty" json:"error,omitempty"`
	MusicFolders     *MusicFolders       `xml:"musicFolders,omitempty" json:"musicFolders,omitempty"`
	Indexes          *Indexes            `xml:"indexes,omitempty" json:"indexes,omitempty"`
	SearchResult3    *SearchResult3      `xml:"searchResult3,omitempty" json:"searchResult3,omitempty"`
	AlbumList        *AlbumList          `xml:"albumList,omitempty" json:"albumList,omitempty"`
	AlbumList2       *AlbumList          `xml:"albumList2,omitempty" json:"albumList2,omitempty"`
	Song             *Song               `xml:"song,omitempty" json:"song,omitempty"`
	Genres           *Genres             `xml:"genres,omitempty" json:"genres,omitempty"`
	License          *License            `xml:"license,omitempty" json:"license,omitempty"`
	Album            *Album              `xml:"album,omitempty" json:"album,omitempty"`
	ArtistList       *ArtistList         `xml:"artists,omitempty" json:"artists,omitempty"`
	Artist           *Artist             `xml:"artist,omitempty" json:"artist,omitempty"`
	SimilarSongs     *SimilarSongsResult `xml:"similarSongs,omitempty" json:"similarSongs,omitempty"`
	RandomSongs      *RandomSongsResult  `xml:"randomSongs,omitempty" json:"randomSongs,omitempty"`
	PlaylistList     *PlaylistList       `xml:"playlists,omitempty" json:"playlists,omitempty"`
	SubsonicPlaylist *SubsonicPlaylist   `xml:"playlist,omitempty" json:"playlist,omitempty"`
}

// Error represents an error returned by the Subsonic API
type Error struct {
	Code    int    `xml:"code,attr" json:"code"`
	Message string `xml:"message,attr" json:"message"`
}

// MusicFolders is a container for MusicFolder elements
type MusicFolders struct {
	XMLName      xml.Name      `xml:"musicFolders" json:"-"`
	MusicFolders []MusicFolder `xml:"musicFolder" json:"musicFolder"`
}

// MusicFolder represents a single music folder
type MusicFolder struct {
	ID   int    `xml:"id,attr" json:"id"`
	Name string `xml:"name,attr" json:"name"`
}

// Indexes is a container for Index elements
type Indexes struct {
	XMLName xml.Name `xml:"indexes" json:"-"`
	Indexes []Index  `xml:"index" json:"index"`
}

// Index represents a single index (e.g., "A", "B", "C")
type Index struct {
	Name    string   `xml:"name,attr" json:"name"`
	Artists []Artist `xml:"artist" json:"artist"`
}

// Artist represents a single artist. For getArtist it carries its albums.
type Artist struct {
	ID         string  `xml:"id,attr" json:"id"`
	Name       string  `xml:"name,attr" json:"name"`
	SongsCount int     `xml:"songsCount,attr,omitempty" json:"songsCount,omitempty"`
	AlbumCount int     `xml:"albumCount,attr,omitempty" json:"albumCount,omitempty"`
	Albums     []Album `xml:"album,omitempty" json:"album,omitempty"`
}

// SearchResult3 is a container for search results
type SearchResult3 struct {
	XMLName xml.Name `xml:"searchResult3" json:"-"`
	Artists []Artist `xml:"artist" json:"artist"`
	Albums  []Album  `xml:"album" json:"album"`
	Songs   []Song   `xml:"song" json:"song"`
}

// Album represents a single album
type Album struct {
	ID            string `xml:"id,attr" json:"id"`
	Name          string `xml:"name,attr" json:"name"`
	Artist        string `xml:"artist,attr" json:"artist"`
	ArtistID      string `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	SongCount     int    `xml:"songCount,attr,omitempty" json:"songCount,omitempty"`
	Duration      int    `xml:"duration,attr,omitempty" json:"duration,omitempty"`
	AlbumCoverArt string `xml:"albumCoverArt,attr,omitempty" json:"albumCoverArt,omitempty"`
	Songs         []Song `xml:"song,omitempty" json:"song,omitempty"`
}

// Song represents a single song (Subsonic Song model).
type Song struct {
	ID        string `xml:"id,attr" json:"id"`
	Parent    string `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	IsDir     bool   `xml:"isDir,attr" json:"isDir"`
	Title     string `xml:"title,attr" json:"title"`
	Album     string `xml:"album,attr" json:"album"`
	Artist    string `xml:"artist,attr" json:"artist"`
	AlbumID   string `xml:"albumId,attr,omitempty" json:"albumId,omitempty"`
	Year      int    `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre     string `xml:"genre,attr,omitempty" json:"genre,omitempty"`
	Duration  int    `xml:"duration,attr" json:"duration"`
	Bitrate   int    `xml:"bitrate,attr,omitempty" json:"bitrate,omitempty"`
	Size      int64  `xml:"size,attr,omitempty" json:"size,omitempty"`
	Created   string `xml:"created,attr,omitempty" json:"created,omitempty"`
	StreamURL string `xml:"streamUrl,attr,omitempty" json:"streamUrl,omitempty"`
	IsVideo   bool   `xml:"isVideo,attr" json:"isVideo"`
	CoverArt  string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	Suffix    string `xml:"suffix,attr,omitempty" json:"suffix,omitempty"`
	// ContentType lets clients pick a decoder without inspecting bytes.
	ContentType string `xml:"contentType,attr,omitempty" json:"contentType,omitempty"`
}

// --- Response containers for the browse / playlist endpoints ---

// AlbumList is the getAlbums result.
type AlbumList struct {
	// No XMLName: the same type serves both albumList and albumList2,
	// and the response field tags supply the element name.
	Albums []Album `xml:"album" json:"album"`
	// AlbumsAlt mirrors Albums under the second JSON key clients use.
	AlbumsAlt []Album `xml:"-" json:"albums,omitempty"`
}

// Genre is one entry of a getGenres response.
type Genre struct {
	Value      string `xml:",chardata" json:"value"`
	SongCount  int    `xml:"songCount,attr" json:"songCount"`
	AlbumCount int    `xml:"albumCount,attr" json:"albumCount"`
}

// Genres is the getGenres result.
type Genres struct {
	XMLName xml.Name `xml:"genres" json:"-"`
	Genre   []Genre  `xml:"genre" json:"genre"`
}

// License is the getLicense result.
type License struct {
	Text  string `xml:",chardata" json:"license"`
	Valid bool   `xml:"valid,attr" json:"valid"`
}

// ArtistList is the getArtists result.
type ArtistList struct {
	XMLName xml.Name `xml:"artists" json:"-"`
	Artists []Artist `xml:"artist" json:"artist"`
}

// SimilarSongsResult is the getSimilarSongs result.
type SimilarSongsResult struct {
	XMLName xml.Name `xml:"similarSongs" json:"-"`
	Songs   []Song   `xml:"song" json:"song"`
}

// RandomSongsResult is the getRandomSongs result.
type RandomSongsResult struct {
	XMLName xml.Name `xml:"randomSongs" json:"-"`
	Songs   []Song   `xml:"song" json:"song"`
}

// SubsonicPlaylist is one playlist entry (Subsonic playlist model).
type SubsonicPlaylist struct {
	ID        string `xml:"id,attr" json:"id"`
	Name      string `xml:"name,attr" json:"name"`
	Public    bool   `xml:"public,attr" json:"public"`
	Comment   string `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	SongCount int    `xml:"songCount,attr" json:"songCount"`
	Duration  int    `xml:"duration,attr,omitempty" json:"duration,omitempty"`
	Created   string `xml:"created,attr,omitempty" json:"created,omitempty"`
	Songs     []Song `xml:"song" json:"song"`
	// Entries mirrors Songs under the JSON key the Subsonic spec and
	// JSON clients (Tempo) expect for getPlaylist; XML stays <song>.
	Entries []Song `xml:"-" json:"entry,omitempty"`
}

// PlaylistList is the getPlaylists result.
type PlaylistList struct {
	XMLName   xml.Name           `xml:"playlists" json:"-"`
	Playlists []SubsonicPlaylist `xml:"playlist" json:"playlist"`
}
