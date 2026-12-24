import React from 'react';
import { HStack, Button, Text, Select } from '@chakra-ui/react';

// PlaylistPager renders the page-size selector, Prev/Next controls and the
// visible-range summary. PlaylistDetails mounts it above AND below the song
// table so paging is reachable from either end of a long playlist.
const PlaylistPager = ({
    page,
    maxPage,
    perPage,
    totalSongs,
    onPageChange,
    onPerPageChange,
    ...rest
}) => {
    const first = totalSongs === 0 ? 0 : (page - 1) * perPage + 1;
    const last = Math.min(page * perPage, totalSongs);
    return (
        <HStack justify="space-between" flexWrap="wrap" spacing={3} {...rest}>
            <Text fontSize="sm" color="gray.400">
                Showing {first}–{last} of {totalSongs}
            </Text>
            <HStack flexWrap="wrap">
                <Select
                    size="sm"
                    w="120px"
                    aria-label="Songs per page"
                    value={perPage}
                    onChange={(e) => onPerPageChange(Number(e.target.value))}
                >
                    <option value={30}>30 / page</option>
                    <option value={50}>50 / page</option>
                    <option value={100}>100 / page</option>
                </Select>
                <Button size="sm" isDisabled={page <= 1} onClick={() => onPageChange(page - 1)}>
                    Prev
                </Button>
                <Text fontSize="sm" color="gray.400">
                    {page} / {maxPage}
                </Text>
                <Button size="sm" isDisabled={page >= maxPage} onClick={() => onPageChange(page + 1)}>
                    Next
                </Button>
            </HStack>
        </HStack>
    );
};

export default PlaylistPager;
