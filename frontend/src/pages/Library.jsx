import React, { useState, useEffect } from 'react';
import { useNavigate, useLocation } from 'react-router-dom';
import {
    Box, Heading, VStack, Container, Table, Thead, Tbody, Tr, Th, Td,
    Badge, Editable, EditablePreview, EditableInput, HStack, Icon, IconButton, Spinner, Menu, MenuButton, MenuList, MenuItem,
    Button, Checkbox, useToast, Text, useColorModeValue
} from '@chakra-ui/react';
import { FiMusic, FiRefreshCw, FiPlay, FiMoreVertical, FiPlusCircle, FiDownload } from 'react-icons/fi';
import { useAuth } from '../context/AuthContext';
import { downloadSongs, saveBlobResponse } from '../api/songs';
import { usePlayer } from '../context/PlayerContext';
import SongThumb from '../components/Music/SongThumb';
import AddToPlaylistDialog from '../components/Music/AddToPlaylistDialog';
import { useDraggable } from '@dnd-kit/core';
import { CSS } from '@dnd-kit/utilities';

// Rows are paginated: painting 2,275 table rows costs ~1.3 s per interaction
// in-browser; 100 rows keep DOM, commit and paint trivial at any catalog size.
const PAGE_SIZE = 100;

// Module-level pure helper: keeps the row prop identity stable across renders.
const formatDuration = (seconds) => {
    const mins = Math.floor(seconds / 60);
    const secs = seconds % 60;
    return `${mins}:${secs.toString().padStart(2, '0')}`;
};

// Memoized: a checkbox click re-renders only the toggled row, not all 2,275.
const DraggableSongRow = React.memo(({ song, songs, token, playPlaylist, onAddToPlaylist, isSelected, onToggleSelect, isAdmin, onGenreOverride }) => {
    const { attributes, listeners, setNodeRef, transform } = useDraggable({
        id: `track-${song.id}`,
        data: { id: song.id, ...song },
    });

    const style = {
        transform: CSS.Translate.toString(transform),
    };

    return (
        <Tr
            key={song.id}
            ref={setNodeRef}
            style={style}
            {...listeners}
            {...attributes}
            _hover={{ bg: 'whiteAlpha.50', cursor: 'grab' }}
            bg={transform ? 'gray.700' : 'transparent'}
        >
            <Td w="40px">
                <Checkbox
                    isChecked={!!isSelected}
                    onChange={() => onToggleSelect(song.id)}
                    colorScheme="blue"
                    onPointerDown={(e) => e.stopPropagation()}
                />
            </Td>
            <Td>
                <IconButton
                    icon={<FiPlay />}
                    size="xs"
                    colorScheme="brand"
                    variant="ghost"
                    aria-label="Play song"
                    onClick={(e) => { e.stopPropagation(); playPlaylist(songs, songs.indexOf(song)); }}
                    onPointerDown={(e) => e.stopPropagation()}
                />
            </Td>
            <Td w="52px" p={1}>
                <SongThumb hash={song.fingerprint_hash} />
            </Td>
            <Td fontWeight="bold">
                <Text>{song.title || 'Unknown Title'}</Text>
            </Td>
            <Td>{song.artist || 'Unknown Artist'}</Td>
            <Td>{song.album || 'Unknown Album'}</Td>
            <Td>{song.year || '-'}</Td>
            <Td>
                {isAdmin ? (
                    <Editable
                        defaultValue={song.manual_genre || (song.playlists && song.playlists[0]) || ''}
                        onSubmit={(value) => onGenreOverride(song.id, value)}
                    >
                        <EditablePreview
                            as={Badge}
                            colorScheme="purple"
                            variant="subtle"
                            cursor="text"
                            _hover={{ bg: 'purple.600' }}
                        >
                            {song.manual_genre || (song.playlists && song.playlists[0]) || '—'}
                        </EditablePreview>
                        <EditableInput />
                    </Editable>
                ) : song.playlists && song.playlists.length > 0 ? (
                    <Badge colorScheme="purple" variant="subtle">{song.playlists[0]}</Badge>
                ) : (
                    <Text color="gray.500">—</Text>
                )}
            </Td>
            <Td isNumeric fontFamily="monospace">{formatDuration(song.duration)}</Td>
            <Td>
                <Menu>
                    <MenuButton
                        as={IconButton}
                        icon={<FiMoreVertical />}
                        variant="ghost"
                        size="sm"
                        aria-label="Actions"
                        onPointerDown={(e) => e.stopPropagation()}
                    />
                    <MenuList>
                        <MenuItem
                            icon={<FiPlusCircle />}
                            onClick={() => onAddToPlaylist(song)}
                        >
                            Add to Playlist
                        </MenuItem>
                        <MenuItem
                            icon={<FiDownload />}
                            onClick={() => {
                                const url = `/api/songs/${song.id}/download?token=${token}`;
                                window.open(url, '_blank');
                            }}
                        >
                            Download Song
                        </MenuItem>
                    </MenuList>
                </Menu>
            </Td>
        </Tr>
    );
});

const Library = () => {
    const navigate = useNavigate();
    const location = useLocation();
    const queryParams = new URLSearchParams(location.search);
    const searchQuery = queryParams.get('q') || '';

    const [songs, setSongs] = useState([]);
    const [loading, setLoading] = useState(true);
    const [fetchError, setFetchError] = useState(null);
    const [sortBy, setSortBy] = useState('title');
    const [sortDir, setSortDir] = useState('asc');
    const [showAddToPlaylist, setShowAddToPlaylist] = useState(false);
    const [addSongIds, setAddSongIds] = useState([]);
    const [selectedIds, setSelectedIds] = useState({});
    const [page, setPage] = useState(1);
    const [total, setTotal] = useState(0);
    const [totalPages, setTotalPages] = useState(1);
    const { token, user } = useAuth();
    const { playPlaylist } = usePlayer();
    const toast = useToast();

    const toggleSelect = React.useCallback((id) => {
        setSelectedIds((prev) => {
            const next = { ...prev };
            if (next[id]) delete next[id];
            else next[id] = true;
            return next;
        });
    }, []);

    // Select-all applies to the current page; selections persist across
    // pages because selectedIds is keyed by song id.
    const allSelected = songs.length > 0 && songs.every((s) => selectedIds[s.id]);
    const toggleSelectAll = React.useCallback(() => {
        setSelectedIds((prev) => {
            const next = { ...prev };
            const allOnPage = songs.length > 0 && songs.every((s) => next[s.id]);
            songs.forEach((s) => {
                if (allOnPage) delete next[s.id];
                else next[s.id] = true;
            });
            return next;
        });
    }, [songs]);

    // The selection leaves the browser as one zip archive — a plain
    // download, not a server-side folder export.
    const handleDownloadSelected = async () => {
        const ids = Object.keys(selectedIds).map(Number);
        if (ids.length === 0) {
            toast({ title: 'Select at least one song to download', status: 'warning', duration: 2000 });
            return;
        }
        try {
            const res = await downloadSongs(ids);
            saveBlobResponse(res, 'songs.zip');
            setSelectedIds({});
        } catch (e) {
            toast({ title: e?.message || 'Failed to download songs', status: 'error', duration: 3000 });
        }
    };
    const emptyBorderColor = useColorModeValue('gray.300', 'gray.700');

    const handleSortClick = React.useCallback((col) => {
        if (sortBy === col) {
            setSortDir((d) => (d === 'asc' ? 'desc' : 'asc'));
        } else {
            setSortBy(col);
            setSortDir('asc');
        }
    }, [sortBy]);

    const fetchAbortRef = React.useRef(null);
    const fetchLibrary = React.useCallback(async () => {
        // Cancel an in-flight fetch so rapid sort clicks cannot race.
        if (fetchAbortRef.current) fetchAbortRef.current.abort();
        const controller = new AbortController();
        fetchAbortRef.current = controller;
        setLoading(true);
        setFetchError(null);
        try {
            const url = new URL('/api/library', window.location.origin);
            url.searchParams.append('sort_by', sortBy);
            url.searchParams.append('sort_dir', sortDir);
            url.searchParams.append('page', String(page));
            url.searchParams.append('per_page', String(PAGE_SIZE));
            if (searchQuery) {
                url.searchParams.append('q', searchQuery);
            }

            const res = await fetch(url, {
                headers: { 'Authorization': `Bearer ${token}` },
                signal: controller.signal,
            });
            if (res.ok) {
                const data = await res.json();
                setSongs(data.songs || []);
                setTotal(data.total || 0);
                setTotalPages(data.total_pages || 1);
            } else {
                // An error must never masquerade as an empty library.
                setSongs([]);
                setTotal(0);
                setTotalPages(1);
                setFetchError('Failed to load the library.');
            }
        } catch (error) {
            if (error.name !== 'AbortError') {
                console.error("Failed to fetch library", error);
                setFetchError('Failed to load the library.');
            }
        } finally {
            if (fetchAbortRef.current === controller) {
                setLoading(false);
            }
        }
    }, [token, sortBy, sortDir, searchQuery, page]);

    // Playlist fetching is now handled by PlaylistContext

    useEffect(() => {
        fetchLibrary();
        return () => {
            if (fetchAbortRef.current) fetchAbortRef.current.abort();
        };
    }, [fetchLibrary]);

    // A new search or sort starts from the first page.
    useEffect(() => {
        setPage(1);
    }, [searchQuery, sortBy]);

    const handleGenreOverride = React.useCallback(async (songId, value) => {
        const trimmed = (value || '').trim();
        if (!trimmed) return;
        try {
            const res = await fetch(`/api/songs/${songId}/genre`, {
                method: 'PUT',
                headers: { 'Authorization': `Bearer ${token}`, 'Content-Type': 'application/json' },
                body: JSON.stringify({ genre: trimmed }),
            });
            if (res.ok) {
                setSongs((prev) => prev.map((s) => (s.id === songId ? { ...s, manual_genre: trimmed } : s)));
            } else {
                toast({ title: 'Failed to update label', status: 'error', duration: 3000 });
            }
        } catch (e) {
            toast({ title: 'Failed to update label', status: 'error', duration: 3000 });
        }
    }, [token, toast]);

    // Songs are never deleted from the shared catalog or from disk; the
    // library menu only offers Add to Playlist and Download Song.

    // Batch "Add to playlist": the dialog lets the user pick an owned
    // playlist or create a new one (which gets the selection automatically).
    const handleAddSelectedToPlaylist = () => {
        const ids = Object.keys(selectedIds).map(Number);
        if (ids.length === 0) return;
        setAddSongIds(ids);
        setShowAddToPlaylist(true);
    };

    // Stable row callback: keeps the memoized row from re-rendering on every
    // library render.
    const handleAddSongToPlaylist = React.useCallback((song) => {
        setAddSongIds([song.id]);
        setShowAddToPlaylist(true);
    }, []);

    const handlePlaylistAdded = () => {
        setSelectedIds({});
        fetchLibrary();
    };


    return (
        <Container maxW="container.xl" py={8}>
            <VStack spacing={6} align="stretch">
                <HStack justify="space-between" flexWrap="wrap" spacing={3}>
                    <Heading as="h1" size="xl">
                        {searchQuery ? `Search Results for "${searchQuery}"` : `Library (${songs.length})`}
                    </Heading>
                    <HStack spacing={2} flexWrap="wrap">
                        <Button
                            size="sm"
                            variant="outline"
                            leftIcon={<FiPlusCircle />}
                            isDisabled={Object.keys(selectedIds).length === 0}
                            onClick={handleAddSelectedToPlaylist}
                        >
                            Add to playlist
                        </Button>
                        <Button
                            size="sm"
                            variant="outline"
                            leftIcon={<FiDownload />}
                            isDisabled={Object.keys(selectedIds).length === 0}
                            onClick={handleDownloadSelected}
                        >
                            Download {Object.keys(selectedIds).length > 0 ? `${Object.keys(selectedIds).length} ` : ''}selected
                        </Button>
                        <IconButton
                            icon={<FiRefreshCw />}
                            onClick={fetchLibrary}
                            aria-label="Refresh Library"
                            variant="ghost"
                        />
                    </HStack>
                </HStack>

                {loading ? (
                    <Spinner size="xl" alignSelf="center" mt={10} />
                ) : fetchError ? (
                    <Box
                        p={10}
                        border="1px dashed"
                        borderColor={emptyBorderColor}
                        borderRadius="md"
                        textAlign="center"
                    >
                        <Text color="red.400" fontSize="lg">{fetchError}</Text>
                        <Button mt={4} colorScheme="brand" variant="link" onClick={fetchLibrary}>
                            Retry
                        </Button>
                    </Box>
                ) : songs.length === 0 ? (
                    <Box
                        p={10}
                        border="1px dashed"
                        borderColor={emptyBorderColor}
                        borderRadius="md"
                        textAlign="center"
                    >
                        <Text color="gray.500" fontSize="lg">
                            {searchQuery
                                ? `No songs match "${searchQuery}".`
                                : 'Your library is empty. Upload some music!'}
                        </Text>
                        {searchQuery && (
                            <Button mt={4} colorScheme="brand" variant="link" onClick={() => navigate('/library')}>
                                Clear search
                            </Button>
                        )}
                    </Box>
                ) : (
                    <Box overflowX="auto">
                        <Table variant="simple" size="sm">
                            <Thead>
                                <Tr>
                                    <Th w="40px">
                                        <Checkbox
                                            isChecked={allSelected}
                                            onChange={toggleSelectAll}
                                            colorScheme="blue"
                                            aria-label="Select all"
                                        />
                                    </Th>
                                    <Th w="40px"></Th>
                                    <Th w="52px"></Th>
                                    <Th cursor="pointer" onClick={() => handleSortClick('title')}>
                                        Title {sortBy === 'title' && (sortDir === 'desc' ? '↓' : '↑')}
                                    </Th>
                                    <Th cursor="pointer" onClick={() => handleSortClick('artist')}>
                                        Artist {sortBy === 'artist' && (sortDir === 'desc' ? '↓' : '↑')}
                                    </Th>
                                    <Th cursor="pointer" onClick={() => handleSortClick('album')}>
                                        Album {sortBy === 'album' && (sortDir === 'desc' ? '↓' : '↑')}
                                    </Th>
                                    <Th cursor="pointer" onClick={() => handleSortClick('year')}>
                                        Year {sortBy === 'year' && (sortDir === 'desc' ? '↓' : '↑')}
                                    </Th>
                                    <Th>Playlists</Th>
                                    <Th isNumeric cursor="pointer" onClick={() => handleSortClick('duration')}>
                                        Duration {sortBy === 'duration' && (sortDir === 'desc' ? '↓' : '↑')}
                                    </Th>
                                    <Th>Action</Th>
                                </Tr>
                            </Thead>
                            <Tbody>
                                {songs.map((song) => (
                                    <DraggableSongRow
                                        key={song.id}
                                        song={song}
                                        songs={songs}
                                        token={token}
                                        playPlaylist={playPlaylist}
                                        onAddToPlaylist={handleAddSongToPlaylist}
                                        isSelected={!!selectedIds[song.id]}
                                        onToggleSelect={toggleSelect}
                                        isAdmin={!!user?.is_admin}
                                        onGenreOverride={handleGenreOverride}
                                    />
                                ))}
                            </Tbody>
                        </Table>
                        <HStack justify="center" spacing={3} mt={4}>
                            <Button
                                size="sm"
                                variant="outline"
                                isDisabled={page <= 1}
                                onClick={() => setPage(page - 1)}
                            >
                                Previous
                            </Button>
                            <Text fontSize="sm" color="gray.400">
                                Page {page} of {totalPages} · showing {songs.length} of {total}
                            </Text>
                            <Button
                                size="sm"
                                variant="outline"
                                isDisabled={page >= totalPages}
                                onClick={() => setPage(page + 1)}
                            >
                                Next
                            </Button>
                        </HStack>
                    </Box>
                )}
            </VStack>

            <AddToPlaylistDialog
                isOpen={showAddToPlaylist}
                onClose={() => setShowAddToPlaylist(false)}
                songIds={addSongIds}
                onAdded={handlePlaylistAdded}
            />
        </Container>
    );
};

export default Library;
