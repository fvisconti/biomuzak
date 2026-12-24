import React, { useEffect, useState } from 'react';
import {
    Modal, ModalOverlay, ModalContent, ModalHeader, ModalBody, ModalFooter, ModalCloseButton,
    Button, Input, HStack, VStack, Text, Box, Badge, useToast,
} from '@chakra-ui/react';
import { FiPlus, FiList } from 'react-icons/fi';
import { useAuth } from '../../context/AuthContext';
import { usePlaylists } from '../../context/PlaylistContext';
import { createPlaylist, addSongsToPlaylist, getPlaylistMembership } from '../../api/playlists';

// AddToPlaylistDialog adds a selection of songs (one or many) to an existing
// owned playlist or to a new playlist created right here — creation adds the
// selection automatically. Shared by the library and playlist pages so
// checking songs anywhere gives the same contextual add flow.
const AddToPlaylistDialog = ({ isOpen, onClose, songIds = [], onAdded }) => {
    const { user } = useAuth();
    const { playlists, refreshPlaylists } = usePlaylists();
    const toast = useToast();
    const [newName, setNewName] = useState('');
    const [busyId, setBusyId] = useState(null); // playlist id, or 'new'
    // playlist id -> selected song ids already present in it, fetched when
    // the dialog opens so the picker can flag already-present selections.
    const [memberships, setMemberships] = useState({});

    useEffect(() => {
        if (isOpen) {
            setNewName('');
            setBusyId(null);
            setMemberships({});
        }
    }, [isOpen]);

    useEffect(() => {
        if (!isOpen || songIds.length === 0) return undefined;
        let cancelled = false;
        getPlaylistMembership(songIds)
            .then((m) => {
                if (!cancelled) setMemberships(m || {});
            })
            .catch(() => {
                if (!cancelled) setMemberships({});
            });
        return () => {
            cancelled = true;
        };
    }, [isOpen, songIds]);

    const count = songIds.length;
    const busy = busyId !== null;
    // Mutations are owner-only (the server enforces the same rule via the
    // scoped ownership guard), so only the caller's own playlists are offered.
    const ownPlaylists = playlists.filter((pl) => user && pl.user_id === user.id);

    const presentCountFor = (playlistId) => {
        const present = memberships[playlistId];
        return Array.isArray(present) ? present.length : 0;
    };

    const attach = async (playlistId, playlistName) => {
        const res = await addSongsToPlaylist(playlistId, songIds);
        const added = typeof res?.added === 'number' ? res.added : count;
        const skipped = typeof res?.skipped === 'number' ? res.skipped : 0;
        if (added === 0) {
            toast({
                title: `Already in ${playlistName} — ${skipped} selected song${skipped === 1 ? '' : 's'} there`,
                status: 'info',
                duration: 3000,
            });
        } else {
            const extra = skipped > 0 ? ` (${skipped} already in playlist)` : '';
            toast({
                title: `Added ${added} song${added === 1 ? '' : 's'} to ${playlistName}${extra}`,
                status: 'success',
                duration: 3000,
            });
        }
        await refreshPlaylists();
        if (onAdded) onAdded(playlistId);
        onClose();
    };

    const handleAddToExisting = async (pl) => {
        if (busy) return;
        setBusyId(pl.id);
        try {
            await attach(pl.id, pl.name);
        } catch {
            toast({ title: 'Failed to add to playlist', status: 'error', duration: 3000 });
            setBusyId(null);
        }
    };

    const handleCreateAndAdd = async () => {
        const name = newName.trim();
        if (!name || busy) return;
        setBusyId('new');
        try {
            const created = await createPlaylist(name);
            await attach(created.id, created.name || name);
        } catch {
            toast({ title: 'Failed to create playlist', status: 'error', duration: 3000 });
            setBusyId(null);
        }
    };

    return (
        <Modal isOpen={isOpen} onClose={onClose} size="md">
            <ModalOverlay />
            <ModalContent>
                <ModalHeader>Add to playlist</ModalHeader>
                <ModalCloseButton />
                <ModalBody>
                    <VStack align="stretch" spacing={4}>
                        <Text fontSize="sm" color="gray.500">
                            {count} song{count === 1 ? '' : 's'} selected. Pick a playlist
                            or create a new one — it will contain the selection right away.
                        </Text>
                        <Box>
                            <Text fontSize="xs" fontWeight="bold" textTransform="uppercase"
                                letterSpacing="wide" color="gray.500" mb={2}>
                                Your playlists
                            </Text>
                            {ownPlaylists.length === 0 ? (
                                <Text fontSize="sm" color="gray.500">
                                    You don't have any playlists yet. Create one below.
                                </Text>
                            ) : (
                                <VStack align="stretch" spacing={2} maxH="280px" overflowY="auto">
                                    {ownPlaylists.map((pl) => {
                                        const present = presentCountFor(pl.id);
                                        const allPresent = present >= count;
                                        const somePresent = present > 0 && !allPresent;
                                        return (
                                            <Button
                                                key={pl.id}
                                                variant="outline"
                                                justifyContent="space-between"
                                                leftIcon={<FiList />}
                                                isDisabled={busy || allPresent}
                                                isLoading={busyId === pl.id}
                                                onClick={() => handleAddToExisting(pl)}
                                            >
                                                <Text as="span" flex="1" textAlign="left" noOfLines={1}>
                                                    {pl.name}
                                                </Text>
                                                {allPresent && (
                                                    <Badge colorScheme="green" variant="subtle" textTransform="none">
                                                        Already in playlist
                                                    </Badge>
                                                )}
                                                {somePresent && (
                                                    <Badge colorScheme="orange" variant="subtle" textTransform="none">
                                                        {present} of {count} already in
                                                    </Badge>
                                                )}
                                            </Button>
                                        );
                                    })}
                                </VStack>
                            )}
                        </Box>
                        <Box>
                            <Text fontSize="xs" fontWeight="bold" textTransform="uppercase"
                                letterSpacing="wide" color="gray.500" mb={2}>
                                New playlist
                            </Text>
                            <HStack>
                                <Input
                                    size="sm"
                                    placeholder="New playlist name"
                                    value={newName}
                                    onChange={(e) => setNewName(e.target.value)}
                                    isDisabled={busy}
                                    onKeyDown={(e) => {
                                        if (e.key === 'Enter') handleCreateAndAdd();
                                    }}
                                />
                                <Button
                                    size="sm"
                                    colorScheme="brand"
                                    leftIcon={<FiPlus />}
                                    isDisabled={!newName.trim() || busy}
                                    isLoading={busyId === 'new'}
                                    onClick={handleCreateAndAdd}
                                >
                                    Create & add
                                </Button>
                            </HStack>
                        </Box>
                    </VStack>
                </ModalBody>
                <ModalFooter>
                    <Button variant="ghost" onClick={onClose} isDisabled={busy}>
                        Cancel
                    </Button>
                </ModalFooter>
            </ModalContent>
        </Modal>
    );
};

export default AddToPlaylistDialog;
