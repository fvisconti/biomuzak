import apiClient from './client';

// Create a new playlist owned by the caller. Resolves to the created playlist
// ({id, name, user_id, ...}); ownership is taken from the JWT, never the body.
export const createPlaylist = (name) =>
    apiClient.post('/playlists', { name }).then((r) => r.data);

// Append a selection of songs to an owned playlist in one request (one
// transaction server-side, order preserved, duplicates collapsed). The
// server answers 404 when the playlist is not owned by the caller.
export const addSongsToPlaylist = (playlistId, songIds) =>
    apiClient
        .post(`/playlists/${playlistId}/songs/batch`, { song_ids: songIds })
        .then((r) => r.data);

// Which of the caller's own playlists already contain any of the selected
// songs, keyed by playlist id ("3": [songIds...]). Lets the dialog flag
// already-present songs before the user clicks Add.
export const getPlaylistMembership = (songIds) =>
    apiClient
        .post('/playlists/membership', { song_ids: songIds })
        .then((r) => (r.data && r.data.memberships) || {});
