import React, { useState, useEffect } from 'react';
import { useParams, useNavigate } from 'react-router-dom';
import {
    Box, Heading, Text, VStack, Container, Table, Thead, Tbody, Tr, Th, Td,
    HStack, Button, Icon, Spinner, IconButton, useToast, useColorModeValue,
    Badge, Checkbox
} from '@chakra-ui/react';
import { FiMusic, FiUpload, FiTrash2, FiArrowLeft, FiPlay, FiChevronUp, FiChevronDown, FiDownload, FiShare, FiPlusCircle } from 'react-icons/fi';
import { useAuth } from '../context/AuthContext';
import { usePlayer } from '../context/PlayerContext';
import { useDrag } from '../context/DragContext';
import { usePlaylists } from '../context/PlaylistContext';
import {
    arrayMove,
    SortableContext,
    verticalListSortingStrategy,
} from '@dnd-kit/sortable';
import { CSS } from '@dnd-kit/utilities';

import SortableSongRow from '../components/Music/SortableSongRow';
import SeratoExportDialog from '../components/Music/SeratoExportDialog';
import AddToPlaylistDialog from '../components/Music/AddToPlaylistDialog';
import PlaylistPager from '../components/Music/PlaylistPager';
import apiClient from '../api/client';
import { downloadSongs, saveBlobResponse } from '../api/songs';

const PlaylistDetails = () => {
    const { playlistID } = useParams();
    const navigate = useNavigate();
    const [playlist, setPlaylist] = useState(null);
    const [loading, setLoading] = useState(true);
    // Sort is server-side and persisted per playlist (E6): the playlist's
    // stored sort_key decides the order; clicking a column header persists a
    // new key. added_at (most recent first) is the default.
    const [sortKey, setSortKey] = useState('added_at');
    const [sortDir, setSortDir] = useState('asc');
    const sortSyncedRef = React.useRef(false);
    const { token, user } = useAuth();
    const toast = useToast();
    const { playPlaylist } = usePlayer();
    const { setOnDragEnd } = useDrag();
    const [showSeratoExport, setShowSeratoExport] = useState(false);
    const [showAddToPlaylist, setShowAddToPlaylist] = useState(false);
    const [addSongIds, setAddSongIds] = useState([]);
    const { refreshPlaylists } = usePlaylists();
    const emptyBorderColor = useColorModeValue('gray.300', 'gray.700');

    const handleSort = async (column) => {
        if (sortKey === column) {
            // second click on the same column flips direction
            setSortDir((d) => (d === 'asc' ? 'desc' : 'asc'));
            return;
        }
        setSortDir('asc');
        setSortKey(column);
        setPlaylist((p) => (p ? { ...p, sort_key: column } : p));
        try {
            await apiClient.put(`/playlists/${playlistID}`, { sort_key: column });
            fetchPlaylist();
        } catch {
            toast({ title: "Failed to save sort order", status: "error" });
        }
    };

    // The server returns songs in the persisted order; the direction toggle
    // re-orders the in-memory list client-side (playlists load whole).
    const sortedSongs = React.useMemo(() => {
        const songs = playlist && playlist.songs ? [...playlist.songs] : [];
        const comparators = {
            title: (a, b) => (a.title || '').localeCompare(b.title || ''),
            artist: (a, b) => (a.artist || '').localeCompare(b.artist || ''),
            album: (a, b) => (a.album || '').localeCompare(b.album || ''),
            year: (a, b) => (a.year || 0) - (b.year || 0),
            duration: (a, b) => (a.duration || 0) - (b.duration || 0),
        };
        const cmp = comparators[sortKey];
        if (!cmp || sortKey === 'added_at') return songs;
        const dir = sortDir === 'desc' ? -1 : 1;
        songs.sort((a, b) => cmp(a, b) * dir);
        return songs;
    }, [playlist, sortKey, sortDir]);

    // Client-side pagination: the whole playlist is fetched once (drag
    // reordering needs the full id list), but only one page is rendered.
    const [page, setPage] = useState(1);
    const [perPage, setPerPage] = useState(30);
    const totalSongs = sortedSongs.length;
    const maxPage = Math.max(1, Math.ceil(totalSongs / perPage));
    const safePage = Math.min(page, maxPage);
    const pageSongs = sortedSongs.slice((safePage - 1) * perPage, safePage * perPage);

    // Selection mirrors the library page: keyed by song id, persists across
    // pages, and the header checkbox toggles the current page only.
    const [selectedIds, setSelectedIds] = useState({});
    const selectedCount = Object.keys(selectedIds).length;
    const toggleSelect = React.useCallback((id) => {
        setSelectedIds((prev) => {
            const next = { ...prev };
            if (next[id]) delete next[id];
            else next[id] = true;
            return next;
        });
    }, []);
    const allOnPageSelected = pageSongs.length > 0 && pageSongs.every((s) => selectedIds[s.id]);
    const toggleSelectAllOnPage = () => {
        setSelectedIds((prev) => {
            const next = { ...prev };
            const allOn = pageSongs.length > 0 && pageSongs.every((s) => next[s.id]);
            pageSongs.forEach((s) => {
                if (allOn) delete next[s.id];
                else next[s.id] = true;
            });
            return next;
        });
    };

    const handleDownloadSelected = async () => {
        const ids = Object.keys(selectedIds).map(Number);
        if (ids.length === 0) return;
        try {
            const res = await downloadSongs(ids);
            saveBlobResponse(res, 'songs.zip');
            setSelectedIds({});
        } catch (e) {
            toast({ title: e?.message || 'Failed to download songs', status: 'error' });
        }
    };

    const handleAddSelectedToPlaylist = () => {
        const ids = Object.keys(selectedIds).map(Number);
        if (ids.length === 0) return;
        setAddSongIds(ids);
        setShowAddToPlaylist(true);
    };

    // The dialog only adds to another (or a new) playlist — the current
    // playlist's songs cannot change here, so no refetch is needed.
    const handlePlaylistAdded = () => {
        setSelectedIds({});
    };

    const handleDragEnd = async (event) => {
        const { active, over } = event;
        if (!over) return;

        // Internal reordering
        if (active.id !== over.id) {
            const oldIndex = playlist.songs.findIndex((s) => s.id === active.id);
            const newIndex = playlist.songs.findIndex((s) => s.id === over.id);

            if (oldIndex !== -1 && newIndex !== -1) {
                const newSongs = arrayMove(playlist.songs, oldIndex, newIndex);
                setPlaylist({ ...playlist, songs: newSongs });

                try {
                    // Persist the whole displayed order (the playlist may have
                    // been sorted, so a single-song move would not match what
                    // the user just arranged), then switch to position order.
                    await apiClient.put(`/playlists/${playlistID}/order`, {
                        song_ids: newSongs.map((s) => s.id)
                    });
                    await apiClient.put(`/playlists/${playlistID}`, { sort_key: 'position' });
                    setSortKey('position');
                } catch {
                    toast({ title: "Failed to save order", status: "error" });
                }
            }
        }
    };

    // Register the drag handler
    useEffect(() => {
        setOnDragEnd(handleDragEnd);
        return () => setOnDragEnd(null);
    }, [handleDragEnd, setOnDragEnd]);

    const fetchPlaylist = async () => {
        try {
            // No sort override: the server applies the playlist's persisted
            // sort key.
            const res = await apiClient.get(`/playlists/${playlistID}`);
            const data = res.data;
            setPlaylist(data);
            // Sync the persisted sort only on the very first load: later
            // responses (including a stale in-flight one) must not clobber a
            // sort the user just picked.
            if (data.sort_key && !sortSyncedRef.current) {
                sortSyncedRef.current = true;
                setSortKey(data.sort_key);
            }
        } catch (error) {
            console.error(error);
            if (error.response && error.response.status === 404) {
                navigate('/playlists');
            } else {
                toast({ title: "Failed to load playlist", status: "error" });
            }
        } finally {
            setLoading(false);
        }
    };

    useEffect(() => {
        fetchPlaylist();
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [playlistID, token]);

    const handleUploadToPlaylist = () => {
        // Navigate to upload page with state to pre-select this playlist
        navigate('/upload', { state: { playlistID: parseInt(playlistID), playlistName: playlist?.name } });
    };

    // Removes the song from THIS playlist only (DELETE .../songs/{id}); the
    // song row in the catalog and the audio file are never touched.
    const handleRemoveSong = async (songID) => {
        try {
            const res = await fetch(`/api/playlists/${playlistID}/songs/${songID}`, {
                method: 'DELETE',
                headers: { 'Authorization': `Bearer ${token}` }
            });
            if (res.ok) {
                toast({ title: "Removed from playlist", status: "success" });
                fetchPlaylist();
            }
        } catch (error) {
            console.error(error);
        }
    };

    const handleDeletePlaylist = async () => {
        if (!window.confirm("Delete this playlist? Songs stay in your library — audio files are never deleted.")) return;

        try {
            const res = await fetch(`/api/playlists/${playlistID}`, {
                method: 'DELETE',
                headers: { 'Authorization': `Bearer ${token}` }
            });
            if (res.ok) {
                toast({ title: "Playlist deleted", status: "success" });
                refreshPlaylists();
                navigate('/playlists');
            }
        } catch (error) {
            console.error(error);
        }
    };

    const handlePlayAll = () => {
        if (playlist && playlist.songs && playlist.songs.length > 0) {
            playPlaylist(playlist.songs);
        }
    };

    const handlePlaySong = (index) => {
        if (playlist && playlist.songs) {
            playPlaylist(playlist.songs, index);
        }
    };

    if (loading) return <Spinner size="xl" mt={10} ml={10} />;
    if (!playlist) return null;

    // Collections are globally discoverable; ownership gates mutation.
    const isOwner = !!user && playlist.user_id === user.id;

    return (
        <Container maxW="container.xl" py={8} pb={24}>
            <VStack spacing={6} align="stretch">
                <Button
                    leftIcon={<FiArrowLeft />}
                    variant="ghost"
                    alignSelf="start"
                    onClick={() => navigate('/playlists')}
                >
                    Back to Playlists
                </Button>

                <HStack justify="space-between" align="flex-start" spacing={4} flexWrap="wrap">
                    <VStack align="start" spacing={1}>
                        <Heading as="h1" size="xl">{playlist.name}</Heading>
                        {!isOwner && playlist.owner_name && (
                            <Badge colorScheme="purple" variant="subtle">
                                Owned by {playlist.owner_name}
                            </Badge>
                        )}
                        <Text color="gray.500">{playlist.songs ? playlist.songs.length : 0} songs</Text>
                    </VStack>
                    <HStack spacing={2} flexWrap="wrap" justify="flex-end">
                        <Button leftIcon={<FiPlay />} colorScheme="green" onClick={handlePlayAll}>
                            Play All
                        </Button>
                        <Button
                            leftIcon={<FiDownload />}
                            colorScheme="blue"
                            variant="outline"
                            onClick={() => {
                                const url = `/api/playlists/${playlistID}/download?token=${token}`;
                                window.open(url, '_blank');
                            }}
                        >
                            Download All
                        </Button>
                        {selectedCount > 0 && (
                            <Button
                                leftIcon={<FiPlusCircle />}
                                colorScheme="purple"
                                variant="outline"
                                onClick={handleAddSelectedToPlaylist}
                            >
                                Add to playlist
                            </Button>
                        )}
                        {selectedCount > 0 && (
                            <Button
                                leftIcon={<FiDownload />}
                                colorScheme="blue"
                                variant="outline"
                                onClick={handleDownloadSelected}
                            >
                                Download {selectedCount} selected
                            </Button>
                        )}
                        <Button
                            leftIcon={<FiShare />}
                            colorScheme="purple"
                            variant="outline"
                            onClick={() => setShowSeratoExport(true)}
                        >
                            Export to Serato
                        </Button>
                        {isOwner && (
                            <Button leftIcon={<FiUpload />} colorScheme="brand" onClick={handleUploadToPlaylist}>
                                Add Music
                            </Button>
                        )}
                        {isOwner && (
                            <Button leftIcon={<FiTrash2 />} colorScheme="red" variant="outline" onClick={handleDeletePlaylist}>
                                Delete Playlist
                            </Button>
                        )}
                    </HStack>
                </HStack>

                {(!playlist.songs || playlist.songs.length === 0) ? (
                    <Box
                        p={10}
                        border="1px dashed"
                        borderColor={emptyBorderColor}
                        borderRadius="md"
                        textAlign="center"
                    >
                        <Text color="gray.500" fontSize="lg">
                            This playlist is empty.
                        </Text>
                        <Button mt={4} colorScheme="brand" variant="link" onClick={handleUploadToPlaylist}>
                            Upload songs to this playlist
                        </Button>
                    </Box>
                ) : (
                    <Box>
                        <PlaylistPager
                            page={safePage}
                            maxPage={maxPage}
                            perPage={perPage}
                            totalSongs={totalSongs}
                            onPageChange={setPage}
                            onPerPageChange={(n) => { setPerPage(n); setPage(1); }}
                            mb={3}
                        />
                        <Box overflowX="auto">
                            <Table variant="simple" size="sm">
                            <Thead>
                                <Tr>
                                    <Th w="40px">
                                        <Checkbox
                                            isChecked={allOnPageSelected}
                                            onChange={toggleSelectAllOnPage}
                                            colorScheme="blue"
                                            aria-label="Select all on page"
                                        />
                                    </Th>
                                    <Th w="40px"></Th>
                                    <Th w="52px"></Th>
                                    <Th cursor="pointer" onClick={() => handleSort('title')}>
                                        Title {sortKey === 'title' && (sortDir === 'desc' ? <FiChevronDown /> : <FiChevronUp />)}
                                    </Th>
                                    <Th cursor="pointer" onClick={() => handleSort('artist')}>
                                        Artist {sortKey === 'artist' && (sortDir === 'desc' ? <FiChevronDown /> : <FiChevronUp />)}
                                    </Th>
                                    <Th cursor="pointer" onClick={() => handleSort('album')}>
                                        Album {sortKey === 'album' && (sortDir === 'desc' ? <FiChevronDown /> : <FiChevronUp />)}
                                    </Th>
                                    <Th cursor="pointer" onClick={() => handleSort('year')}>
                                        Year {sortKey === 'year' && (sortDir === 'desc' ? <FiChevronDown /> : <FiChevronUp />)}
                                    </Th>
                                    <Th cursor="pointer" onClick={() => handleSort('duration')}>
                                        Duration {sortKey === 'duration' && (sortDir === 'desc' ? <FiChevronDown /> : <FiChevronUp />)}
                                    </Th>
                                    <Th cursor="pointer" onClick={() => handleSort('added_at')}>
                                        Added {sortKey === 'added_at' && (sortDir === 'desc' ? <FiChevronUp /> : <FiChevronDown />)}
                                    </Th>
                                    <Th></Th>
                                </Tr>
                            </Thead>
                            <Tbody>
                                <SortableContext
                                    items={pageSongs.map(s => s.id)}
                                    strategy={verticalListSortingStrategy}
                                >
                                    {pageSongs.map((song, index) => (
                                        <SortableSongRow
                                            key={song.id}
                                            song={song}
                                            index={(safePage - 1) * perPage + index}
                                            token={token}
                                            handlePlaySong={handlePlaySong}
                                            handleRemoveSong={handleRemoveSong}
                                            isSelected={!!selectedIds[song.id]}
                                            onToggleSelect={toggleSelect}
                                        />
                                    ))}
                                </SortableContext>
                            </Tbody>
                        </Table>
                        </Box>
                        <PlaylistPager
                            page={safePage}
                            maxPage={maxPage}
                            perPage={perPage}
                            totalSongs={totalSongs}
                            onPageChange={setPage}
                            onPerPageChange={(n) => { setPerPage(n); setPage(1); }}
                            mt={3}
                        />
                    </Box>
                )}

                <SeratoExportDialog
                    isOpen={showSeratoExport}
                    onClose={() => setShowSeratoExport(false)}
                    playlist={playlist}
                    token={token}
                />
                <AddToPlaylistDialog
                    isOpen={showAddToPlaylist}
                    onClose={() => setShowAddToPlaylist(false)}
                    songIds={addSongIds}
                    onAdded={handlePlaylistAdded}
                />
            </VStack>
        </Container>
    );
};

export default PlaylistDetails;
