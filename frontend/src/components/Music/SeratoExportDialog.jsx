import React, { useEffect, useState } from 'react';
import {
    Modal, ModalOverlay, ModalContent, ModalHeader, ModalBody, ModalFooter, ModalCloseButton,
    Text, Input, Button, VStack, Code, HStack,
} from '@chakra-ui/react';
import { FiDownload } from 'react-icons/fi';

const STORAGE_KEY = 'serato-export-base';

// Where Serato expects the crate file to live, from the archive's base
// path: on the same volume as the tracks (_Serato_ at the volume root),
// or in the home library folder otherwise.
const crateDir = (base) => {
    const mac = base.trim().match(/^\/Volumes\/([^/]+)/);
    if (mac) return `/Volumes/${mac[1]}/_Serato_/Subcrates/`;
    const win = base.trim().match(/^([A-Za-z]):/);
    if (win) return `${win[1]}:\\_Serato_\\Subcrates\\`;
    return '~/Music/_Serato_/Subcrates/';
};

const looksAbsolute = (base) =>
    base.trim().startsWith('/') || /^[A-Za-z]:\\/.test(base.trim());

// SeratoExportDialog exports a playlist as a Serato portable crate (.crate).
// Serato has no playlist import, but it reads crate files dropped into the
// _Serato_ folder of the volume holding the tracks, so the user only has to
// download the file and place it on the drive.
const SeratoExportDialog = ({ isOpen, onClose, playlist, token }) => {
    const [base, setBase] = useState('');

    useEffect(() => {
        if (isOpen) {
            setBase(localStorage.getItem(STORAGE_KEY) || '');
        }
    }, [isOpen]);

    const canDownload = looksAbsolute(base);
    const filename = `${(playlist?.name || 'playlist').replace(/["\\/:|?*%]/g, '-')}.crate`;

    const handleDownload = () => {
        const b = base.trim();
        localStorage.setItem(STORAGE_KEY, b);
        const url = `/api/playlists/${playlist.id}/export/serato?base=${encodeURIComponent(b)}&token=${token}`;
        window.open(url, '_blank');
    };

    return (
        <Modal isOpen={isOpen} onClose={onClose} size="lg">
            <ModalOverlay />
            <ModalContent>
                <ModalHeader>Export to Serato</ModalHeader>
                <ModalCloseButton />
                <ModalBody>
                    <VStack align="stretch" spacing={4}>
                        <Text fontSize="sm" color="gray.500">
                            Serato does not import playlist files, but it reads crate files (
                            <Code as="span">.crate</Code>) from the volume that holds the
                            tracks. Enter the path where this machine's library root is
                            mirrored on your drive, and the download will remap every track
                            to that path.
                        </Text>
                        <VStack align="stretch" spacing={1}>
                            <Text fontSize="sm" fontWeight="medium">
                                Archive path on the drive
                            </Text>
                            <Input
                                placeholder="/Volumes/toblerone/Playlists"
                                value={base}
                                onChange={(e) => setBase(e.target.value)}
                                fontFamily="mono"
                                size="sm"
                            />
                            <Text fontSize="xs" color="gray.500">
                                Example: the library folder is <Code as="span">/bigd/muzak</Code>
                                on the server; if your drive mirrors it at{' '}
                                <Code as="span">/Volumes/toblerone/Playlists</Code>, enter that.
                            </Text>
                        </VStack>
                        {canDownload && (
                            <Text fontSize="sm">
                                After downloading, put the file in{' '}
                                <Code as="span" fontSize="sm">
                                    {crateDir(base)}
                                </Code>{' '}
                                (create the folders if missing) and close Serato while you
                                copy it. Restart Serato with the drive connected and the
                                crate appears with its tracks.
                            </Text>
                        )}
                        <Text fontSize="sm" color="gray.500">
                            File: <Code as="span">{filename}</Code>
                        </Text>
                    </VStack>
                </ModalBody>
                <ModalFooter>
                    <Button variant="ghost" mr={3} onClick={onClose}>
                        Cancel
                    </Button>
                    <Button
                        colorScheme="brand"
                        leftIcon={<FiDownload />}
                        isDisabled={!canDownload}
                        onClick={handleDownload}
                    >
                        Download .crate
                    </Button>
                </ModalFooter>
            </ModalContent>
        </Modal>
    );
};

export default SeratoExportDialog;
