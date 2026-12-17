-- Manual genre/label override for a song, distinct from the tag-derived
-- genre: the library badge shows this when set, otherwise the song's first
-- playlist name. Tag-derived genre stays untouched for Subsonic clients.
ALTER TABLE songs ADD COLUMN IF NOT EXISTS manual_genre TEXT;
