import React, { createContext, useContext, useState, useRef, useEffect, useCallback, useMemo } from 'react';
import { getSimilarSongs } from '../api/songs';

const PlayerContext = createContext();

export const usePlayer = () => useContext(PlayerContext);

export const PlayerProvider = ({ children }) => {
    const [currentSong, setCurrentSong] = useState(null);
    const [isPlaying, setIsPlaying] = useState(false);
    const [queue, setQueue] = useState([]);
    const [currentIndex, setCurrentIndex] = useState(-1);
    const [progress, setProgress] = useState(0);
    const [duration, setDuration] = useState(0);
    const [loading, setLoading] = useState(false);
    const [similarSongs, setSimilarSongs] = useState([]);

    const audioRef = useRef(new Audio());

    useEffect(() => {
        const audio = audioRef.current;

        const handleTimeUpdate = () => setProgress(audio.currentTime);
        const handleDurationChange = () => setDuration(audio.duration);
        const handleEnded = () => playNext();
        // A cut or stalled stream must not leave the UI stuck on "playing".
        const handleError = () => {
            setIsPlaying(false);
            setLoading(false);
        };

        audio.addEventListener('timeupdate', handleTimeUpdate);
        audio.addEventListener('durationchange', handleDurationChange);
        audio.addEventListener('ended', handleEnded);
        audio.addEventListener('error', handleError);

        return () => {
            audio.removeEventListener('timeupdate', handleTimeUpdate);
            audio.removeEventListener('durationchange', handleDurationChange);
            audio.removeEventListener('ended', handleEnded);
            audio.removeEventListener('error', handleError);
        };
    }, [queue, currentIndex]);

    // Fetch similar tracks whenever the current song changes. A song with no
    // embedding (or no similar matches) yields an empty list — a graceful
    // empty state, never an error.
    useEffect(() => {
        if (!currentSong) {
            setSimilarSongs([]);
            return;
        }
        let cancelled = false;
        getSimilarSongs(currentSong.id)
            .then((res) => {
                if (cancelled) return;
                const list = Array.isArray(res.data) ? res.data : [];
                setSimilarSongs(list);
            })
            .catch(() => {
                if (!cancelled) setSimilarSongs([]);
            });
        return () => {
            cancelled = true;
        };
    }, [currentSong]);

    const loadAndPlay = useCallback(async (song) => {
        if (!song) return;
        setCurrentSong(song);
        setLoading(true);

        try {
            // Stream straight from the API: the media element issues Range
            // requests and starts playing once the first chunks buffer, instead
            // of downloading the whole file into memory first. The stream
            // middleware accepts ?token= for <audio> elements that cannot set
            // headers (same pattern as the download links).
            const token = localStorage.getItem('token');
            audioRef.current.src = `/api/songs/${song.id}/stream?token=${encodeURIComponent(token || '')}`;
            await audioRef.current.play();
            setIsPlaying(true);
        } catch (e) {
            console.error('[PlayerContext] Playback failed:', e);
            setIsPlaying(false);
        } finally {
            setLoading(false);
        }
    }, []);

    const playSong = useCallback((song) => {
        setQueue([song]);
        setCurrentIndex(0);
        loadAndPlay(song);
    }, [loadAndPlay]);

    const playPlaylist = useCallback((songs, startIndex = 0) => {
        setQueue(songs);
        setCurrentIndex(startIndex);
        loadAndPlay(songs[startIndex]);
    }, [loadAndPlay]);

    const togglePlay = useCallback(() => {
        if (isPlaying) {
            audioRef.current.pause();
            setIsPlaying(false);
        } else {
            audioRef.current.play()
                .then(() => setIsPlaying(true))
                .catch(e => console.error('Play failed:', e));
        }
    }, [isPlaying]);

    const playNext = useCallback(() => {
        if (currentIndex < queue.length - 1) {
            const nextIndex = currentIndex + 1;
            setCurrentIndex(nextIndex);
            loadAndPlay(queue[nextIndex]);
        } else {
            setIsPlaying(false);
            setCurrentSong(null);
        }
    }, [currentIndex, queue, loadAndPlay]);

    const playPrev = useCallback(() => {
        if (currentIndex > 0) {
            const prevIndex = currentIndex - 1;
            setCurrentIndex(prevIndex);
            loadAndPlay(queue[prevIndex]);
        }
    }, [currentIndex, queue, loadAndPlay]);

    const seek = useCallback((time) => {
        audioRef.current.currentTime = time;
        setProgress(time);
    }, []);

    // Memoized so consumers (rows, player bar) do not re-render on every
    // progress tick with fresh callback identities.
    const value = useMemo(() => ({
        currentSong,
        isPlaying,
        progress,
        duration,
        loading,
        similarSongs,
        togglePlay,
        playNext,
        playPrev,
        playSong,
        playPlaylist,
        seek
    }), [currentSong, isPlaying, progress, duration, loading, similarSongs, togglePlay, playNext, playPrev, playSong, playPlaylist, seek]);

    return (
        <PlayerContext.Provider value={value}>
            {children}
        </PlayerContext.Provider>
    );
};
