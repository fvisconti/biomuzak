import React, { useEffect, useRef, useState } from 'react';
import {
    Box, Heading, VStack, HStack, Text, Button, Input, Progress,
    useToast,
} from '@chakra-ui/react';
import { FiFolder, FiPlay, FiX } from 'react-icons/fi';
import { startFolderImport, getImportStatus, cancelFolderImport, getActiveImport } from '../../api/client';

// ImportFolderCard lets an admin ingest a server-side music root: every
// supported audio file is added to the library, and files under a top-level
// folder are filed into a playlist named after that folder.
const ImportFolderCard = () => {
    const toast = useToast();
    const [path, setPath] = useState('');
    const [job, setJob] = useState(null);
    const pollRef = useRef(null);

    useEffect(() => () => {
        if (pollRef.current) clearInterval(pollRef.current);
    }, []);

    // Resume showing a job started elsewhere (or by an earlier session):
    // the server keeps exactly one running job.
    useEffect(() => {
        let cancelled = false;
        getActiveImport()
            .then((j) => {
                if (cancelled || !j || !j.id) return;
                setJob(j);
                if (j.status === 'running') startPolling(j.id);
            })
            .catch(() => { /* no job running: fine */ });
        return () => { cancelled = true; };
    }, []);

    const stopPolling = () => {
        if (pollRef.current) {
            clearInterval(pollRef.current);
            pollRef.current = null;
        }
    };

    const startPolling = (jobId) => {
        stopPolling();
        pollRef.current = setInterval(async () => {
            try {
                const s = await getImportStatus(jobId);
                setJob(s);
                if (s.status !== 'running') {
                    stopPolling();
                    if (s.status === 'done') {
                        toast({
                            status: 'success',
                            title: 'Import finished',
                            description: `${s.processed} ingested, ${s.failed} failed.`,
                        });
                    }
                }
            } catch {
                stopPolling();
            }
        }, 2000);
    };

    const onStart = async () => {
        try {
            const res = await startFolderImport(path.trim());
            setJob({ ...res, status: 'running', processed: 0, failed: 0, total: 0, current: '' });
            startPolling(res.jobId);
        } catch (e) {
            toast({
                status: 'error',
                title: 'Import failed to start',
                description: e.message,
            });
        }
    };

    const onCancel = async () => {
        try {
            await cancelFolderImport();
        } catch {
            // the job may have finished between click and request
        }
    };

    const running = job?.status === 'running';
    const doneCount = job ? job.processed + job.failed : 0;
    const pct = job && job.total > 0 ? Math.round((doneCount / job.total) * 100) : 0;

    return (
        <Box p={6} border="1px solid" borderColor="gray.700" borderRadius="md" bg="gray.800">
            <VStack spacing={4} align="stretch">
                <HStack>
                    <FiFolder color="blue.400" />
                    <Heading as="h2" size="md">Import a server folder</Heading>
                </HStack>
                <Text color="gray.400" fontSize="sm">
                    Point at a music directory on the server (e.g. /bigd/muzak). Every
                    supported audio file is ingested; files inside a top-level folder are
                    added to a playlist with that folder&apos;s name. Files already in the
                    library are matched by content and never stored twice.
                </Text>
                <HStack>
                    <Input
                        placeholder="/path/to/music"
                        value={path}
                        onChange={(e) => setPath(e.target.value)}
                        isDisabled={running}
                    />
                    {running ? (
                        <Button colorScheme="red" onClick={onCancel} leftIcon={<FiX />}>
                            Cancel
                        </Button>
                    ) : (
                        <Button
                            colorScheme="blue"
                            onClick={onStart}
                            isDisabled={!path.trim() || running}
                            leftIcon={<FiPlay />}
                        >
                            Import
                        </Button>
                    )}
                </HStack>
                {job && (
                    <VStack spacing={2} align="stretch">
                        <Progress
                            value={pct}
                            colorScheme="blue"
                            hasStripe
                            isAnimated={running}
                        />
                        <Text fontSize="sm" color="gray.400">
                            {job.status === 'running' &&
                                `Processing… ${job.processed}/${job.total} done, ${job.failed} failed`}
                            {job.status === 'done' &&
                                `Done: ${job.processed} ingested, ${job.failed} failed.`}
                            {job.status === 'cancelled' &&
                                `Cancelled after ${job.processed} files.`}
                        </Text>
                        {job.to_embed > 0 && (
                            <Text fontSize="sm" color="gray.400">
                                Embeddings: {job.embedded}/{job.to_embed}
                                {job.embed_failed > 0 && ` (${job.embed_failed} failed)`}
                                {job.status === 'running' && ' (background)'}
                            </Text>
                        )}
                        {running && job.current && (
                            <Text fontSize="xs" color="gray.500" isTruncated>
                                {job.current}
                            </Text>
                        )}
                    </VStack>
                )}
            </VStack>
        </Box>
    );
};

export default ImportFolderCard;