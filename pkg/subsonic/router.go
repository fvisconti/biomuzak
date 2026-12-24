package subsonic

import (
	"go-postgres-example/pkg/handlers"

	"github.com/go-chi/chi/v5"
)

// NewRouter creates a new chi router and sets up the Subsonic routes
func NewRouter(authHandler *handlers.AuthHandler, subsonicHandler *Handler) *chi.Mux {
	r := chi.NewRouter()

	r.Use(AuthMiddleware(authHandler.DB, subsonicHandler.Cfg))

	r.Get("/ping.view", subsonicHandler.Ping)
	r.Get("/ping", subsonicHandler.Ping)
	r.Get("/getMusicFolders.view", subsonicHandler.GetMusicFolders)
	r.Get("/getSong.view", subsonicHandler.GetSong)
	r.Get("/getSong", subsonicHandler.GetSong)
	r.Get("/getGenres.view", subsonicHandler.GetGenres)
	r.Get("/getGenres", subsonicHandler.GetGenres)
	r.Get("/getLicense.view", subsonicHandler.GetLicense)
	r.Get("/getCoverArt.view", subsonicHandler.GetArtwork)
	r.Get("/getCoverArt", subsonicHandler.GetArtwork)
	r.Get("/scrobble.view", subsonicHandler.Scrobble)
	r.Get("/scrobble", subsonicHandler.Scrobble)
	r.Get("/getLyricsBySongId.view", subsonicHandler.GetLyricsBySongId)
	r.Get("/getLyricsBySongId", subsonicHandler.GetLyricsBySongId)
	r.Get("/getStarred2.view", subsonicHandler.GetStarred2)
	r.Get("/getStarred2", subsonicHandler.GetStarred2)
	r.Get("/getLicense", subsonicHandler.GetLicense)
	r.Get("/getAlbumList.view", subsonicHandler.GetAlbums)
	r.Get("/getAlbumList", subsonicHandler.GetAlbums)
	r.Get("/getAlbumList2.view", subsonicHandler.GetAlbums)
	r.Get("/getAlbumList2", subsonicHandler.GetAlbums)
	r.Get("/getMusicFolders", subsonicHandler.GetMusicFolders)
	r.Get("/getIndexes.view", subsonicHandler.GetIndexes)
	r.Get("/getIndexes", subsonicHandler.GetIndexes)
	r.Get("/search3.view", subsonicHandler.Search3)
	r.Get("/search3", subsonicHandler.Search3)
	r.Get("/stream.view", subsonicHandler.Stream)
	r.Get("/stream", subsonicHandler.Stream)
	r.Get("/getSimilarSongs.view", subsonicHandler.GetSimilarSongs)
	r.Get("/getSimilarSongs", subsonicHandler.GetSimilarSongs)
	r.Get("/getAlbums.view", subsonicHandler.GetAlbums)
	r.Get("/getAlbums", subsonicHandler.GetAlbums)
	r.Get("/getAlbum.view", subsonicHandler.GetAlbum)
	r.Get("/getAlbum", subsonicHandler.GetAlbum)
	r.Get("/getArtists.view", subsonicHandler.GetArtists)
	r.Get("/getArtists", subsonicHandler.GetArtists)
	r.Get("/getArtist.view", subsonicHandler.GetArtist)
	r.Get("/getArtist", subsonicHandler.GetArtist)
	r.Get("/getChildren.view", subsonicHandler.GetChildren)
	r.Get("/getChildren", subsonicHandler.GetChildren)
	r.Get("/getArtwork.view", subsonicHandler.GetArtwork)
	r.Get("/getArtwork", subsonicHandler.GetArtwork)
	r.Get("/getRandomSongs.view", subsonicHandler.GetRandomSongs)
	r.Get("/getRandomSongs", subsonicHandler.GetRandomSongs)
	r.Get("/getPlaylists.view", subsonicHandler.GetPlaylists)
	r.Get("/getPlaylists", subsonicHandler.GetPlaylists)
	r.Get("/getPlaylist.view", subsonicHandler.GetPlaylist)
	r.Get("/getPlaylist", subsonicHandler.GetPlaylist)
	r.Get("/createPlaylist.view", subsonicHandler.CreatePlaylist)
	r.Get("/createPlaylist", subsonicHandler.CreatePlaylist)
	r.Get("/updatePlaylist.view", subsonicHandler.UpdatePlaylist)
	r.Get("/updatePlaylist", subsonicHandler.UpdatePlaylist)
	r.Get("/deletePlaylist.view", subsonicHandler.DeletePlaylist)
	r.Get("/deletePlaylist", subsonicHandler.DeletePlaylist)

	return r
}
