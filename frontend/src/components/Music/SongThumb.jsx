import React from 'react';
import { Image } from '@chakra-ui/react';

// Neutral gray square shown when a song has no embedded cover art.
const PLACEHOLDER =
    "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='40' height='40'%3E%3Crect width='40' height='40' rx='4' fill='%232d3748'/%3E%3C/svg%3E";

// SongThumb renders a song's embedded cover art as a tiny thumbnail. The
// artwork endpoint is keyed by fingerprint hash (an unguessable capability
// URL), so a plain <img> works without auth headers; songs without art swap
// to the neutral placeholder on error.
const SongThumb = ({ hash, size = 40 }) => {
    const [src, setSrc] = React.useState(`/api/artwork/${hash}`);
    // The same component instance can outlive a song change (e.g. the
    // persistent player bar), so reset on a new hash instead of showing the
    // previous track's art or its placeholder.
    React.useEffect(() => {
        setSrc(`/api/artwork/${hash}`);
    }, [hash]);
    return (
        <Image
            src={src}
            onError={() => setSrc(PLACEHOLDER)}
            boxSize={`${size}px`}
            objectFit="cover"
            borderRadius="sm"
            loading="lazy"
        />
    );
};

export default SongThumb;