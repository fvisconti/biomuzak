package subsonic

import (
	"net/http"
	"strconv"

	"go-postgres-example/pkg/db"
)

// licenseText is the payload of getLicense; a personal instance ships no
// commercial license, so the text states that plainly.
const licenseText = "biomuzak personal instance: no license required."

// GetSong is the /rest/getSong handler: one song by id.
func (h *Handler) GetSong(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil {
		failWith(w, r, 10, "Required parameter 'id' is missing or invalid")
		return
	}
	song, err := db.GetSongByID(h.DB, id)
	if err != nil {
		failWith(w, r, 70, "Song not found")
		return
	}
	songValue := toSong(song, r)
	response := NewOkResponse()
	response.Song = &songValue
	respond(w, r, response)
}

// GetGenres is the /rest/getGenres handler: genre list with song/album counts.
func (h *Handler) GetGenres(w http.ResponseWriter, r *http.Request) {
	genres, err := db.GetGenreCounts(r.Context(), h.DB)
	if err != nil {
		failWith(w, r, 0, "Failed to get genres")
		return
	}
	list := &Genres{}
	for _, g := range genres {
		list.Genre = append(list.Genre, Genre{
			Value:      g.Name,
			SongCount:  g.SongCount,
			AlbumCount: g.AlbumCount,
		})
	}
	response := NewOkResponse()
	response.Genres = list
	respond(w, r, response)
}

// GetLicense is the /rest/getLicense handler: static license payload.
func (h *Handler) GetLicense(w http.ResponseWriter, r *http.Request) {
	response := NewOkResponse()
	response.License = &License{Text: licenseText, Valid: true}
	respond(w, r, response)
}

// Scrobble is the /rest/scrobble handler: playback reports are accepted and
// ignored (no listening-stats feature yet); answering 200 keeps clients happy.
func (h *Handler) Scrobble(w http.ResponseWriter, r *http.Request) {
	respond(w, r, NewOkResponse())
}

// GetLyricsBySongId is the /rest/getLyricsBySongId handler: no lyrics are
// stored, so an empty successful response is the honest answer.
func (h *Handler) GetLyricsBySongId(w http.ResponseWriter, r *http.Request) {
	respond(w, r, NewOkResponse())
}

// GetStarred2 is the /rest/getStarred2 handler: no favourites feature yet,
// so an empty successful list is returned.
func (h *Handler) GetStarred2(w http.ResponseWriter, r *http.Request) {
	respond(w, r, NewOkResponse())
}
