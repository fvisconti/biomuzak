import React, { useState } from 'react';
import { Box, VStack, Link, Icon, Text, Divider, IconButton, HStack, useColorModeValue } from '@chakra-ui/react';
import { FiMusic, FiList, FiDisc, FiUploadCloud, FiCloud, FiChevronLeft, FiChevronRight } from 'react-icons/fi';
import { Link as RouterLink, useLocation } from 'react-router-dom';
import { useAuth } from '../../context/AuthContext';
import { usePlaylists } from '../../context/PlaylistContext';
import { useDroppable } from '@dnd-kit/core';

const SIDEBAR_COLLAPSED_KEY = 'sidebar-collapsed';

const NavItem = ({ icon, children, to, collapsed }) => {
    const location = useLocation();
    const isActive = location.pathname === to;
    const hoverBg = useColorModeValue('gray.100', 'gray.800');
    const activeBg = useColorModeValue('gray.200', 'gray.700');
    const activeTextColor = useColorModeValue('blue.600', 'white');

    return (
        <Link
            as={RouterLink}
            to={to}
            style={{ textDecoration: 'none' }}
            _focus={{ boxShadow: 'none' }}
            title={collapsed ? children : undefined}
            aria-label={collapsed ? children : undefined}
        >
            <Box
                p={3}
                cursor="pointer"
                bg={isActive ? activeBg : 'transparent'}
                _hover={{ bg: hoverBg, color: activeTextColor }}
                display="flex"
                alignItems="center"
                justifyContent={collapsed ? 'center' : 'flex-start'}
                borderLeft={isActive ? '4px solid' : '4px solid transparent'}
                borderColor={isActive ? 'blue.400' : 'transparent'}
                color={isActive ? activeTextColor : 'inherit'}
            >
                <Icon as={icon} mr={collapsed ? 0 : 3} boxSize={5} flexShrink={0} />
                {!collapsed && <Text fontWeight="bold">{children}</Text>}
            </Box>
        </Link>
    );
};

const DroppablePlaylistLink = ({ pl }) => {
    const { isOver, setNodeRef } = useDroppable({
        id: `playlist-${pl.id}`,
        data: { type: 'playlist', id: pl.id, name: pl.name }
    });

    // Subscribe to the router: a render-time window.location read goes stale
    // on client-side navigation, which left the old playlist highlighted.
    const location = useLocation();
    const isActive = location.pathname === `/playlists/${pl.id}`;
    const activeColor = useColorModeValue('blue.600', 'white');
    const inactiveColor = useColorModeValue('gray.600', 'gray.500');
    const hoverBg = useColorModeValue('gray.100', 'gray.800');
    const activeBg = useColorModeValue('gray.200', 'gray.800');

    return (
        <Link
            ref={setNodeRef}
            as={RouterLink}
            to={`/playlists/${pl.id}`}
            p={2}
            fontSize="sm"
            _hover={{ color: activeColor, bg: hoverBg }}
            borderRadius="md"
            color={isActive ? activeColor : inactiveColor}
            bg={isOver ? 'blue.900' : (isActive ? activeBg : 'transparent')}
            border={isOver ? '1px dashed' : 'none'}
            borderColor="blue.400"
        >
            {pl.name}
        </Link>
    );
};

const Sidebar = () => {
    const { playlists } = usePlaylists();
    const { user } = useAuth();
    const [collapsed, setCollapsed] = useState(() => {
        try {
            return localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === '1';
        } catch {
            return false;
        }
    });
    const bg = useColorModeValue('gray.50', 'gray.900');
    const color = useColorModeValue('gray.600', 'gray.400');
    const borderColor = useColorModeValue('gray.200', 'gray.800');
    const logoColor = useColorModeValue('blue.600', 'white');

    const toggleCollapsed = () => {
        setCollapsed((prev) => {
            const next = !prev;
            try {
                localStorage.setItem(SIDEBAR_COLLAPSED_KEY, next ? '1' : '0');
            } catch {
                // storage unavailable (private mode) — keep the in-memory state
            }
            return next;
        });
    };

    const toggleLabel = collapsed ? 'Expand sidebar' : 'Collapse sidebar';

    return (
        <Box
            w={collapsed ? '64px' : '250px'}
            flexShrink={0}
            h="100%"
            bg={bg}
            color={color}
            borderRight="1px solid"
            borderColor={borderColor}
            py={5}
            overflowY="auto"
            overflowX="hidden"
            transition="width 0.15s ease"
        >
            <HStack
                px={collapsed ? 2 : 5}
                mb={8}
                align="center"
                justify={collapsed ? 'center' : 'space-between'}
                spacing={1}
            >
                {!collapsed && (
                    /* The logo is the home link: "/" redirects to the library,
                       so the old separate Home entry was a duplicate. */
                    <Text
                        as={RouterLink}
                        to="/"
                        fontSize="2xl"
                        fontWeight="bold"
                        color={logoColor}
                        letterSpacing="tight"
                        _hover={{ opacity: 0.8, textDecoration: 'none' }}
                        noOfLines={1}
                    >
                        BIOMUZAK
                    </Text>
                )}
                <IconButton
                    icon={collapsed ? <FiChevronRight /> : <FiChevronLeft />}
                    aria-label={toggleLabel}
                    title={toggleLabel}
                    size="sm"
                    variant="ghost"
                    onClick={toggleCollapsed}
                />
            </HStack>

            <VStack align="stretch" spacing={1}>
                {!collapsed && (
                    <Text px={5} fontSize="xs" fontWeight="bold" textTransform="uppercase" letterSpacing="widest" mb={2}>
                        Menu
                    </Text>
                )}
                <NavItem icon={FiMusic} to="/library" collapsed={collapsed}>Library</NavItem>
                <NavItem icon={FiCloud} to="/tidal" collapsed={collapsed}>Tidal</NavItem>

                <Divider my={4} borderColor="gray.700" />

                {!collapsed && (
                    <Text px={5} fontSize="xs" fontWeight="bold" textTransform="uppercase" letterSpacing="widest" mb={2}>
                        Your Collection
                    </Text>
                )}
                <NavItem icon={FiList} to="/playlists" collapsed={collapsed}>Playlists</NavItem>

                {/* Exploded Playlist Submenu (hidden on the collapsed rail) */}
                {!collapsed && (
                    <VStack align="stretch" spacing={0} pl={4} mb={2}>
                        {playlists.map(pl => (
                            <DroppablePlaylistLink key={pl.id} pl={pl} />
                        ))}
                    </VStack>
                )}

                <NavItem icon={FiUploadCloud} to="/upload" collapsed={collapsed}>Upload</NavItem>
                {user?.is_admin && (
                    <NavItem icon={FiDisc} to="/admin/users" collapsed={collapsed}>Admin Users</NavItem>
                )}
            </VStack>
        </Box>
    );
};

export default Sidebar;
