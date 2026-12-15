// Tests for the filesystem storage backend.
//
// Objective: FileSystemStorage serves library objects from a root directory
// (references resolve in place, no copies) and accepts new uploads into a
// separate, admin-provided upload directory.
//
// Given/When/Then: given a root with a file and an upload dir, when objects
// are put / referenced / read / deleted, then references resolve to relative
// paths under the root without copying, uploads land in the upload dir, and
// traversal attempts are rejected.
//
// Edge cases: names escaping the root are rejected; missing files report not
// found; tags are informational no-ops.
package storage

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestFS(t *testing.T) (*FileSystemStorage, string, string) {
	t.Helper()
	root := t.TempDir()
	upload := t.TempDir()
	s, err := NewFileSystemStorage(root, upload)
	require.NoError(t, err)
	return s, root, upload
}

func TestFileSystemStorageReferenceResolvesInPlace(t *testing.T) {
	s, root, _ := newTestFS(t)
	album := filepath.Join(root, "album")
	require.NoError(t, os.MkdirAll(album, 0o755))
	file := filepath.Join(album, "song.flac")
	require.NoError(t, os.WriteFile(file, []byte("audio"), 0o644))

	name, ok, err := s.Reference(context.Background(), file)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "album/song.flac", name)

	// The reference resolves to a readable stream with no copy anywhere.
	rc, err := s.GetFileStream(context.Background(), name)
	require.NoError(t, err)
	defer rc.Close()
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Equal(t, []byte("audio"), got)
}

func TestFileSystemStorageReferenceOutsideRoot(t *testing.T) {
	s, _, _ := newTestFS(t)
	outside := filepath.Join(t.TempDir(), "elsewhere.flac")
	require.NoError(t, os.WriteFile(outside, []byte("x"), 0o644))

	_, ok, err := s.Reference(context.Background(), outside)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestFileSystemStorageUploadLandsInUploadDir(t *testing.T) {
	s, root, upload := newTestFS(t)

	require.NoError(t, s.UploadFile(context.Background(), "abc123.flac",
		bytes.NewReader([]byte("audio")), 5, "audio/flac"))

	// Written under the upload dir, not the library root.
	require.FileExists(t, filepath.Join(upload, "abc123.flac"))
	require.NoDirExists(t, filepath.Join(root, "album")) // root untouched

	rc, err := s.GetFileStream(context.Background(), "abc123.flac")
	require.NoError(t, err)
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	require.Equal(t, []byte("audio"), got)
}

func TestFileSystemStorageDelete(t *testing.T) {
	s, root, upload := newTestFS(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "ref.flac"), []byte("x"), 0o644))
	require.NoError(t, s.UploadFile(context.Background(), "new.flac",
		bytes.NewReader([]byte("y")), 1, "audio/flac"))

	// App-owned uploads are removable...
	require.NoError(t, s.DeleteObject(context.Background(), "new.flac"))
	require.NoFileExists(t, filepath.Join(upload, "new.flac"))
	// ...but library references (the user's own files) are not.
	require.NoError(t, s.DeleteObject(context.Background(), "ref.flac"))
	require.FileExists(t, filepath.Join(root, "ref.flac"))
}

func TestFileSystemStorageRejectsTraversal(t *testing.T) {
	s, _, _ := newTestFS(t)
	for _, bad := range []string{"../escape.flac", "/abs/escape.flac", "a/../../b.flac"} {
		err := s.UploadFile(context.Background(), bad, bytes.NewReader([]byte("x")), 1, "x")
		require.Error(t, err, "name %q must be rejected", bad)
		_, err = s.GetFileStream(context.Background(), bad)
		require.Error(t, err, "name %q must be rejected", bad)
	}
}

func TestFileSystemStorageMissingObject(t *testing.T) {
	s, _, _ := newTestFS(t)
	_, err := s.GetFileStream(context.Background(), "nope.flac")
	require.Error(t, err)
}

// TestFileSystemStorageDeleteNeverTouchesLibraryRoot: deleting an object must
// only remove app-owned uploads; a library reference (the user's original
// file) must survive song deletion.
func TestFileSystemStorageDeleteNeverTouchesLibraryRoot(t *testing.T) {
	s, root, upload := newTestFS(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "keep.flac"), []byte("x"), 0o644))
	require.NoError(t, s.UploadFile(context.Background(), "drop.flac",
		bytes.NewReader([]byte("y")), 1, "audio/flac"))

	require.NoError(t, s.DeleteObject(context.Background(), "keep.flac"))
	require.FileExists(t, filepath.Join(root, "keep.flac"), "library file must survive")

	require.NoError(t, s.DeleteObject(context.Background(), "drop.flac"))
	require.NoFileExists(t, filepath.Join(upload, "drop.flac"))
}

// TestFileSystemAllowsDotDotSubstringInNames: a traversal guard must reject
// names that ESCAPE the root, not names that merely contain ".." — real
// library files look like "Fred again.., Floating Points - Ambery.flac".
func TestFileSystemAllowsDotDotSubstringInNames(t *testing.T) {
	s, _, _ := newTestFS(t)

	_, err := s.GetFileStream(context.Background(), "hardTechno/Fred again.., X.flac")
	if err != nil {
		assert.NotContains(t, err.Error(), "invalid object name",
			"legit filename with '..' substring must not be rejected as traversal")
	}

	for _, bad := range []string{"../escape.flac", "a/../../b.flac", ".."} {
		_, err := s.GetFileStream(context.Background(), bad)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid object name",
			"true traversal %q must stay rejected", bad)
	}
}
