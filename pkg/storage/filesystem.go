package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// FileSystemStorage serves library objects straight from the filesystem:
// existing files under the library root are referenced in place (no copies),
// while new content (browser uploads, Tidal imports) is written into a
// separate, admin-provided upload directory. Object names are root-relative
// paths for references; uploads use hash-style names inside the upload dir.
type FileSystemStorage struct {
	root      string
	uploadDir string
}

// NewFileSystemStorage builds a FileSystemStorage. The root must exist; the
// upload dir is created if missing.
func NewFileSystemStorage(root, uploadDir string) (*FileSystemStorage, error) {
	if root == "" {
		return nil, errors.New("filesystem storage requires a root directory")
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("filesystem storage root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("filesystem storage root %s is not a directory", root)
	}
	if uploadDir == "" {
		return nil, errors.New("filesystem storage requires an upload directory")
	}
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return nil, fmt.Errorf("filesystem storage upload dir: %w", err)
	}
	return &FileSystemStorage{root: root, uploadDir: uploadDir}, nil
}

// unsafeObjectName reports whether an object name escapes the storage root.
// A naive ".." substring check false-positives on real library filenames
// ("Fred again.., Floating Points - Ambery.flac"), so only true path
// escapes (and absolute paths) are rejected.
func unsafeObjectName(name string) bool {
	if name == "" || filepath.IsAbs(name) {
		return true
	}
	cleaned := filepath.Clean(filepath.FromSlash(name))
	return cleaned == ".." ||
		strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) ||
		filepath.IsAbs(cleaned)
}

// resolve maps a relative object name to a path under the root, rejecting
// anything that would escape it.
func (s *FileSystemStorage) resolve(name string) (string, error) {
	if unsafeObjectName(name) {
		return "", fmt.Errorf("invalid object name %q", name)
	}
	return filepath.Join(s.root, filepath.FromSlash(name)), nil
}

// Reference reports whether absPath is a library file that can be used in
// place: files under the root resolve to their relative path and are never
// copied. Anything else (including missing files) reports ok=false.
func (s *FileSystemStorage) Reference(_ context.Context, absPath string) (string, bool, error) {
	clean := filepath.Clean(absPath)
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() {
		return "", false, nil
	}
	rel, err := filepath.Rel(s.root, clean)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false, nil
	}
	return filepath.ToSlash(rel), true, nil
}

// UploadFile writes new content into the upload directory.
func (s *FileSystemStorage) UploadFile(_ context.Context, objectName string, reader io.Reader, _ int64, _ string) error {
	if unsafeObjectName(objectName) {
		return fmt.Errorf("invalid object name %q", objectName)
	}
	path := filepath.Join(s.uploadDir, filepath.FromSlash(objectName))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(f, reader); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

// GetFileStream opens a library reference (root-relative) first, then an
// upload (upload-dir-relative).
func (s *FileSystemStorage) GetFileStream(_ context.Context, objectName string) (ReadSeekCloser, error) {
	for _, base := range []string{s.root, s.uploadDir} {
		path := filepath.Join(base, filepath.FromSlash(objectName))
		if unsafeObjectName(objectName) {
			return nil, fmt.Errorf("invalid object name %q", objectName)
		}
		f, err := os.Open(path)
		if err == nil {
			return &osFile{File: f}, nil
		}
	}
	return nil, fmt.Errorf("object %q not found in filesystem storage", objectName)
}

// DeleteObject removes an app-owned upload. Library references (the user's
// own files under the root) are never deleted here: removing a song from the
// library must not destroy the original file on disk.
func (s *FileSystemStorage) DeleteObject(_ context.Context, objectName string) error {
	if unsafeObjectName(objectName) {
		return fmt.Errorf("invalid object name %q", objectName)
	}
	path := filepath.Join(s.uploadDir, filepath.FromSlash(objectName))
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// TagObject is a no-op: object tags are an object-store concept; the
// filesystem carries metadata in the files themselves and the database.
func (s *FileSystemStorage) TagObject(_ context.Context, _ string, _ map[string]string) error {
	return nil
}

// GetObjectTags reports no tags on the filesystem backend.
func (s *FileSystemStorage) GetObjectTags(_ context.Context, _ string) (map[string]string, error) {
	return map[string]string{}, nil
}

// osFile adapts *os.File to ReadSeekCloser.
type osFile struct{ *os.File }
