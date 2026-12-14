package subsonic

import (
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/db"
	"go-postgres-example/pkg/storage"
)

// Handler holds the dependencies for the subsonic handlers
type Handler struct {
	DB      *sql.DB
	Cfg     *config.Config
	Storage storage.StorageService
}

// NewHandler creates a new Handler
func NewHandler(db *sql.DB, cfg *config.Config, storage storage.StorageService) *Handler {
	return &Handler{DB: db, Cfg: cfg, Storage: storage}
}

// Ping is a handler for the /rest/ping.view endpoint
func (h *Handler) Ping(w http.ResponseWriter, r *http.Request) {
	respond(w, r, NewOkResponse())
}

// GetMusicFolders is a handler for the /rest/getMusicFolders.view endpoint
func (h *Handler) GetMusicFolders(w http.ResponseWriter, r *http.Request) {
	response := NewOkResponse()
	response.MusicFolders = &MusicFolders{
		MusicFolders: []MusicFolder{
			{ID: 1, Name: "Music"},
		},
	}
	respond(w, r, response)
}

// GetIndexes is a handler for the /rest/getIndexes.view endpoint
func (h *Handler) GetIndexes(w http.ResponseWriter, r *http.Request) {
	artists, err := db.GetAllArtists(h.DB)
	if err != nil {
		respond(w, r, &Response{
			Status: "failed",
			Error: &Error{
				Code:    0,
				Message: "Failed to get artists",
			},
		})
		return
	}

	indexMap := make(map[string][]Artist)
	for _, artist := range artists {
		if artist.Name == "" {
			continue
		}
		firstLetter := strings.ToUpper(string(artist.Name[0]))
		indexMap[firstLetter] = append(indexMap[firstLetter], Artist{
			ID:         makeArtistID(artist.Name),
			Name:       artist.Name,
			AlbumCount: artist.AlbumCount,
		})
	}

	var indexes []Index
	for name, artists := range indexMap {
		indexes = append(indexes, Index{
			Name:    name,
			Artists: artists,
		})
	}

	// Sort indexes by name
	sort.Slice(indexes, func(i, j int) bool {
		return indexes[i].Name < indexes[j].Name
	})

	response := NewOkResponse()
	response.Indexes = &Indexes{
		Indexes: indexes,
	}

	respond(w, r, response)
}

// Search3 is a handler for the /rest/search3.view endpoint
func (h *Handler) Search3(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("query")
	if query == "" {
		respond(w, r, &Response{
			Status: "failed",
			Error: &Error{
				Code:    10,
				Message: "Required parameter 'query' is missing",
			},
		})
		return
	}

	artists, albums, songs, err := db.Search(h.DB, query)
	if err != nil {
		respond(w, r, &Response{
			Status: "failed",
			Error: &Error{
				Code:    0,
				Message: "Search failed",
			},
		})
		return
	}

	response := NewOkResponse()
	response.SearchResult3 = &SearchResult3{}

	for _, artist := range artists {
		response.SearchResult3.Artists = append(response.SearchResult3.Artists, Artist{
			ID:   strconv.Itoa(artist.ID),
			Name: artist.Name,
		})
	}

	for _, album := range albums {
		response.SearchResult3.Albums = append(response.SearchResult3.Albums, Album{
			ID:       makeAlbumID(album.Artist, album.Name),
			Name:     album.Name,
			Artist:   album.Artist,
			ArtistID: makeArtistID(album.Artist),
		})
	}

	for _, song := range songs {
		// db.Search returns full song rows; enrich into the Subsonic model.
		response.SearchResult3.Songs = append(response.SearchResult3.Songs, toSong(song, r))
	}

	respond(w, r, response)
}

// Stream is a handler for the /rest/stream.view endpoint
func (h *Handler) Stream(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		respond(w, r, &Response{
			Status: "failed",
			Error: &Error{
				Code:    10,
				Message: "Required parameter 'id' is missing",
			},
		})
		return
	}

	songID, err := strconv.Atoi(id)
	if err != nil {
		respond(w, r, &Response{
			Status: "failed",
			Error: &Error{
				Code:    70,
				Message: "Song not found",
			},
		})
		return
	}

	// Auth check. The catalog is shared, so any authenticated user can stream
	// any track.
	if _, ok := GetUserIDFromContext(r.Context()); !ok {
		respond(w, r, &Response{
			Status: "failed",
			Error: &Error{
				Code:    40,
				Message: "Unauthorized",
			},
		})
		return
	}

	filePath, err := db.GetSongFilePath(r.Context(), h.DB, songID)
	if err != nil {
		respond(w, r, &Response{
			Status: "failed",
			Error: &Error{
				Code:    70,
				Message: "Song not found",
			},
		})
		return
	}

	// Stream from storage service
	fileStream, err := h.Storage.GetFileStream(r.Context(), filePath)
	if err != nil {
		// Log the error
		http.Error(w, "Failed to open file stream", http.StatusInternalServerError)
		return
	}
	defer fileStream.Close()

	http.ServeContent(w, r, filePath, time.Time{}, fileStream)
}

// respond writes a Subsonic response in the format the client asked for:
// f=json yields JSON ({"subsonic-response": ...}); anything else stays XML.
func respond(w http.ResponseWriter, r *http.Request, data interface{}) {
	if r.URL.Query().Get("f") == "json" {
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		if err := json.NewEncoder(w).Encode(struct {
			SubsonicResponse interface{} `json:"subsonic-response"`
		}{data}); err != nil {
			http.Error(w, "Failed to encode JSON", http.StatusInternalServerError)
		}
		return
	}
	respondWithXML(w, data)
}

func respondWithXML(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "text/xml; charset=UTF-8")
	err := xml.NewEncoder(w).Encode(data)
	if err != nil {
		log.Printf("subsonic: XML encode failed: %v", err)
		http.Error(w, "Failed to encode XML", http.StatusInternalServerError)
	}
}

// NewOkResponse creates a new SubsonicResponse with status "ok"
func NewOkResponse() *Response {
	return &Response{
		Status:  "ok",
		Version: "1.16.1",
		XMLNS:   "http://subsonic.org/restapi",
	}
}
