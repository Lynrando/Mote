package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lynrando/Mote/internal/store/storage"
)

// Store implements storage.BlobStorage on the local filesystem using atomic temp+rename writes.
// Keys are stored relative to rootDir (typically ~/.mote, with keys under assets/<h[0:2]>/<h[2:4]>/<h>).
type Store struct {
	rootDir string
}

// New creates a local filesystem BlobStorage rooted at rootDir.
func New(rootDir string) (*Store, error) {
	if strings.TrimSpace(rootDir) == "" {
		return nil, errors.New("local storage rootDir must not be empty")
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve local storage root: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(absRoot, "assets", ".tmp"), 0o755); err != nil {
		return nil, fmt.Errorf("create local assets directory: %w", err)
	}
	return &Store{rootDir: absRoot}, nil
}

// RootDir returns the absolute root directory.
func (s *Store) RootDir() string { return s.rootDir }

func (s *Store) resolvePath(key string) (string, error) {
	clean := filepath.Clean("/" + key)
	rel := strings.TrimPrefix(clean, "/")
	if rel == "" || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("invalid storage key %q", key)
	}
	full := filepath.Join(s.rootDir, filepath.FromSlash(rel))
	if !strings.HasPrefix(full, s.rootDir+string(filepath.Separator)) {
		return "", fmt.Errorf("storage key escapes root: %q", key)
	}
	return full, nil
}

// CreateTemp creates a temporary file in assets/.tmp for streaming SHA-256 uploads.
func (s *Store) CreateTemp() (*os.File, error) {
	tmpDir := filepath.Join(s.rootDir, "assets", ".tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir tmp: %w", err)
	}
	return os.CreateTemp(tmpDir, "upload-*")
}

// CommitTemp atomically moves a written temp file into the final CAS object key location.
func (s *Store) CommitTemp(tmpPath, key string) error {
	dstPath, err := s.resolvePath(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return fmt.Errorf("mkdir for blob: %w", err)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return fmt.Errorf("rename temp blob into place: %w", err)
	}
	return nil
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader, _ int64, opts storage.PutOptions) (storage.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return storage.ObjectInfo{}, err
	}
	tmpFile, err := s.CreateTemp()
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("create temp blob: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	n, err := io.Copy(tmpFile, r)
	if err != nil {
		_ = tmpFile.Close()
		return storage.ObjectInfo{}, fmt.Errorf("write temp blob: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return storage.ObjectInfo{}, fmt.Errorf("sync temp blob: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("close temp blob: %w", err)
	}
	if err := s.CommitTemp(tmpPath, key); err != nil {
		return storage.ObjectInfo{}, err
	}
	cleanup = false

	return storage.ObjectInfo{
		Key:         key,
		Size:        n,
		ContentType: opts.ContentType,
		ETag:        opts.SHA256Hex,
	}, nil
}

func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, storage.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, storage.ObjectInfo{}, err
	}
	full, err := s.resolvePath(key)
	if err != nil {
		return nil, storage.ObjectInfo{}, err
	}
	f, err := os.Open(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, storage.ObjectInfo{}, storage.ErrNotFound
		}
		return nil, storage.ObjectInfo{}, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, storage.ObjectInfo{}, err
	}
	return f, storage.ObjectInfo{
		Key:  key,
		Size: st.Size(),
	}, nil
}

type rangeReadCloser struct {
	io.Reader
	io.Closer
}

func (s *Store) OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, storage.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, storage.ObjectInfo{}, err
	}
	if offset < 0 || length < 0 {
		return nil, storage.ObjectInfo{}, errors.New("invalid range offset or length")
	}
	full, err := s.resolvePath(key)
	if err != nil {
		return nil, storage.ObjectInfo{}, err
	}
	f, err := os.Open(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, storage.ObjectInfo{}, storage.ErrNotFound
		}
		return nil, storage.ObjectInfo{}, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, storage.ObjectInfo{}, err
	}
	if offset > st.Size() {
		_ = f.Close()
		return nil, storage.ObjectInfo{}, errors.New("range offset beyond EOF")
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, storage.ObjectInfo{}, err
	}
	remaining := st.Size() - offset
	if length == 0 || length > remaining {
		length = remaining
	}
	return &rangeReadCloser{
		Reader: io.LimitReader(f, length),
		Closer: f,
	}, storage.ObjectInfo{Key: key, Size: st.Size()}, nil
}

func (s *Store) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return storage.ObjectInfo{}, err
	}
	full, err := s.resolvePath(key)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	st, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return storage.ObjectInfo{}, storage.ErrNotFound
		}
		return storage.ObjectInfo{}, err
	}
	return storage.ObjectInfo{Key: key, Size: st.Size()}, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	full, err := s.resolvePath(key)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Store) HealthCheck(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	st, err := os.Stat(s.rootDir)
	if err != nil {
		return fmt.Errorf("local storage root %q unavailable: %w", s.rootDir, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("local storage root %q is not a directory", s.rootDir)
	}
	tmpFile, err := s.CreateTemp()
	if err != nil {
		return fmt.Errorf("local storage not writable: %w", err)
	}
	name := tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Remove(name)
	return nil
}
