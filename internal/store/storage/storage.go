package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	// ErrNotFound indicates the requested object does not exist in storage.
	ErrNotFound = errors.New("storage object not found")
	// ErrReadOnly indicates a write/delete was attempted on a read-only storage backend.
	ErrReadOnly = errors.New("storage backend is read-only")
	// ErrInvalidSHA256 indicates a malformed SHA-256 hex digest.
	ErrInvalidSHA256 = errors.New("invalid sha256 hex digest")
)

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidateSHA256 returns true if s is a 64-character lowercase hex SHA-256 digest.
func ValidateSHA256(s string) bool {
	return sha256Re.MatchString(s)
}

// KeyForSHA256 returns the canonical CAS sharded object key: blobs/<h[0:2]>/<h[2:4]>/<h>.
func KeyForSHA256(sha string) (string, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !ValidateSHA256(sha) {
		return "", ErrInvalidSHA256
	}
	return fmt.Sprintf("blobs/%s/%s/%s", sha[0:2], sha[2:4], sha), nil
}

// Capabilities describes optional features supported by a BlobStorage driver.
type Capabilities struct {
	PresignPut bool
	PresignGet bool
	RangeRead  bool
}

// PutOptions carries content metadata for Put calls.
type PutOptions struct {
	ContentType string
	SHA256Hex   string
}

// ObjectInfo describes stored object metadata.
type ObjectInfo struct {
	Key         string
	Size        int64
	ContentType string
	ETag        string
}

// BlobStorage is the unified storage interface across Local, S3, and future backends.
type BlobStorage interface {
	ID() string
	Kind() string // "local" | "s3"
	Capabilities() Capabilities

	Put(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) (ObjectInfo, error)
	Get(ctx context.Context, key string) (io.ReadCloser, ObjectInfo, error)
	OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, ObjectInfo, error)
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	Delete(ctx context.Context, key string) error
	HealthCheck(ctx context.Context) error
}

// Presigner is an optional interface for backends that support presigned URLs (reserved for V1/V2).
type Presigner interface {
	PresignPut(ctx context.Context, key string, opts PutOptions, ttl time.Duration) (url string, headers map[string]string, err error)
	PresignGet(ctx context.Context, key string, ttl time.Duration) (url string, err error)
}

type backendEntry struct {
	storage  BlobStorage
	readOnly bool
}

// StorageRegistry manages multiple concurrent storage backends (e.g. read-only local + default S3).
type StorageRegistry struct {
	mu        sync.RWMutex
	backends  map[string]backendEntry
	order     []string
	defaultID string
}

// NewRegistry creates an empty StorageRegistry.
func NewRegistry() *StorageRegistry {
	return &StorageRegistry{
		backends: make(map[string]backendEntry),
	}
}

// Register registers a storage backend by its ID.
func (r *StorageRegistry) Register(b BlobStorage, readOnly bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b == nil || b.ID() == "" {
		return errors.New("storage backend and ID must be non-empty")
	}
	if _, exists := r.backends[b.ID()]; exists {
		return fmt.Errorf("storage backend %q already registered", b.ID())
	}
	r.backends[b.ID()] = backendEntry{storage: b, readOnly: readOnly}
	r.order = append(r.order, b.ID())
	return nil
}

// SetDefault selects the default write storage backend.
func (r *StorageRegistry) SetDefault(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.backends[id]
	if !ok {
		return fmt.Errorf("storage backend %q is not registered", id)
	}
	if entry.readOnly {
		return fmt.Errorf("storage backend %q is read-only and cannot be default", id)
	}
	r.defaultID = id
	return nil
}

// Default returns the active default write backend.
func (r *StorageRegistry) Default() BlobStorage {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.backends[r.defaultID].storage
}

// DefaultID returns the ID of the default storage backend.
func (r *StorageRegistry) DefaultID() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.defaultID
}

// Get retrieves a backend by storage_id (used for routing reads from blobs.storage_id).
func (r *StorageRegistry) Get(id string) (BlobStorage, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.backends[id]
	return e.storage, ok
}

// IsReadOnly reports whether a registered backend is marked read_only.
func (r *StorageRegistry) IsReadOnly(id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.backends[id].readOnly
}

// All returns all registered backends in registration order.
func (r *StorageRegistry) All() []BlobStorage {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]BlobStorage, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.backends[id].storage)
	}
	return out
}

// HealthCheckAll concurrently checks every registered backend and returns a map of id -> error.
func (r *StorageRegistry) HealthCheckAll(ctx context.Context) map[string]error {
	backends := r.All()
	results := make(map[string]error, len(backends))
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, b := range backends {
		b := b
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := b.HealthCheck(ctx)
			mu.Lock()
			results[b.ID()] = err
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results
}
