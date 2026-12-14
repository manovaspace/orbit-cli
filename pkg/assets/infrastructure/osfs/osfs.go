// Package osfs implements the asset filesystem port with the os package.
package osfs

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/manovaspace/orbit-cli/pkg/assets/application"
)

// FS is a filesystem rooted in the real machine.
type FS struct{}

// New builds an FS.
func New() *FS { return &FS{} }

// ReadFile reads path.
func (f *FS) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

// WriteFile atomically writes data to path with perm via a sibling temp file.
func (f *FS) WriteFile(path string, data []byte, perm uint32) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".orbit-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(os.FileMode(perm)); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// MkdirAll creates path and its parents.
func (f *FS) MkdirAll(path string) error { return os.MkdirAll(path, 0o755) }

// Rename replaces newPath with oldPath.
func (f *FS) Rename(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }

// Remove deletes path.
func (f *FS) Remove(path string) error { return os.Remove(path) }

// Stat reports a missing path as exists=false with a nil error without
// following symlinks.
func (f *FS) Stat(path string) (application.FileInfo, bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return application.FileInfo{}, false, nil
		}
		return application.FileInfo{}, false, err
	}
	return application.FileInfo{
		IsDir:     info.IsDir(),
		IsSymlink: info.Mode()&os.ModeSymlink != 0,
	}, true, nil
}

// Open opens path for reading.
func (f *FS) Open(path string) (io.ReadCloser, error) { return os.Open(path) }

// HashFile returns the lowercase hex SHA-256 and size of path.
func (f *FS) HashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}

	h := sha256.New()
	n, err := io.Copy(h, file)
	if err != nil {
		_ = file.Close()
		return "", 0, fmt.Errorf("hash %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return "", 0, fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

type osTempFile struct {
	*os.File
}

func (t *osTempFile) Chmod(perm uint32) error {
	return t.File.Chmod(os.FileMode(perm))
}

// CreateTemp creates a unique temporary file in dir matching pattern.
func (f *FS) CreateTemp(dir, pattern string) (application.TempFile, error) {
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return &osTempFile{File: file}, nil
}

// EvalSymlinks resolves symlinks in an existing path.
func (f *FS) EvalSymlinks(path string) (string, error) {
	return filepath.EvalSymlinks(path)
}
