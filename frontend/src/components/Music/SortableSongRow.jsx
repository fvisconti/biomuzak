import React from 'react';
import { Tr, Td, IconButton, Icon, Text, HStack, Checkbox } from '@chakra-ui/react';
import { FiPlay, FiMusic, FiX, FiDownload } from 'react-icons/fi';
import { useSortable } from '@dnd-kit/sortable';
import { CSS } from '@dnd-kit/utilities';
import SongThumb from './SongThumb';

const SortableSongRow = ({ song, index, token, handlePlaySong, handleRemoveSong, isSelected, onToggleSelect }) => {
    const {
        attributes,
        listeners,
        setNodeRef,
        transform,
        transition,
    } = useSortable({
        id: song.id,
        data: { id: song.id, ...song }
    });

    const style = {
        transform: CSS.Transform.toString(transform),
        transition,
    };

    return (
        <Tr ref={setNodeRef} style={style} {...attributes} {...listeners} _hover={{ bg: 'whiteAlpha.50' }}>
            <Td w="40px">
                <Checkbox
                    isChecked={!!isSelected}
                    onChange={() => onToggleSelect(song.id)}
                    colorScheme="blue"
                    aria-label={`Select ${song.title || 'song'}`}
                    onPointerDown={(e) => e.stopPropagation()}
                />
            </Td>
            <Td>
                <IconButton
                    icon={<FiPlay />}
                    size="xs"
                    variant="ghost"
                    colorScheme="brand"
                    onClick={(e) => { e.stopPropagation(); handlePlaySong(index); }}
                    aria-label="Play"
                    onPointerDown={(e) => e.stopPropagation()}
                />
            </Td>
            <Td w="52px" p={1}>
                <SongThumb hash={song.fingerprint_hash} />
            </Td>
            <Td fontWeight="bold">
                <HStack>
                    <Icon as={FiMusic} color="brand.400" />
                    <Text>{song.title || 'Unknown Title'}</Text>
                </HStack>
            </Td>
            <Td>{song.artist || '-'}</Td>
            <Td>{song.album || '-'}</Td>
            <Td>{song.year || '-'}</Td>
            <Td fontFamily="monospace">
                {Math.floor(song.duration / 60)}:{(song.duration % 60).toString().padStart(2, '0')}
            </Td>
            <Td fontSize="sm" color="gray.500">
                {song.added_at ? new Date(song.added_at).toLocaleDateString() : '-'}
            </Td>
            <Td>
                <HStack spacing={1}>
                    <IconButton
                        icon={<FiDownload />}
                        size="sm"
                        variant="ghost"
                        colorScheme="blue"
                        onClick={(e) => {
                            e.stopPropagation();
                            const url = `/api/songs/${song.id}/download?token=${token}`;
                            window.open(url, '_blank');
                        }}
                        aria-label="Download song"
                        onPointerDown={(e) => e.stopPropagation()}
                    />
                    <IconButton
                        icon={<FiX />}
                        size="sm"
                        colorScheme="gray"
                        variant="ghost"
                        onClick={(e) => { e.stopPropagation(); handleRemoveSong(song.id); }}
                        aria-label="Remove from playlist"
                        title="Remove from playlist"
                        onPointerDown={(e) => e.stopPropagation()}
                    />
                </HStack>
            </Td>
        </Tr>
    );
};

export default SortableSongRow;
