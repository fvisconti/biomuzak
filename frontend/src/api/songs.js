import apiClient from './client';

// Similar songs for the currently playing track. Returns an array of
// { song fields..., similarity } sorted by similarity (highest first).
export const getSimilarSongs = (songId) =>
    apiClient.get(`/songs/${songId}/similar`);

// Download the given songs as a single zip archive (one request, capped by
// MAX_ARCHIVE_SONGS server-side). Returns the raw axios response so the
// caller can save the blob with the server-chosen filename.
export const downloadSongs = async (songIds) => {
    try {
        return await apiClient.post(
            '/songs/download',
            { song_ids: songIds },
            { responseType: 'blob' },
        );
    } catch (err) {
        // With responseType "blob" an error body arrives as a Blob, so the
        // shared interceptor cannot read the server's message; decode it
        // here so callers can show e.g. "Too many songs selected (max 200)".
        const data = err && err.response && err.response.data;
        if (data && typeof data.text === 'function') {
            let text = '';
            try {
                text = await data.text();
            } catch {
                text = '';
            }
            if (text) {
                const shaped = new Error(text);
                shaped.status = err.status;
                throw shaped;
            }
        }
        throw err;
    }
};

// Save a blob response as a browser download, preferring the filename from
// Content-Disposition. Revokes the object URL right after the click.
export const saveBlobResponse = (res, fallbackName = 'download') => {
    let name = fallbackName;
    const disposition = (res.headers && res.headers['content-disposition']) || '';
    const match = disposition.match(/filename="?([^";]+)"?/);
    if (match) name = match[1].trim();
    const url = URL.createObjectURL(res.data);
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = name;
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
    URL.revokeObjectURL(url);
};
