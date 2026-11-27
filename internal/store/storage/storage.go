package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

var (
	// ErrNotFound indicates the requested object does not exist in storage.
	ErrNotFound = errors.New("storage object not found")
	// ErrInvalidSHA256 indicates a malformed SHA-256 hex digest.
	ErrInvalidSHA256 = errors.New("invalid sha256 hex digest")
)

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidateSHA256 returns true if s is a 64-character lowercase hex SHA-256 digest.
func ValidateSHA256(s string) bool {
	return sha256Re.MatchString(s)
}

// KeyForSHA256 returns the canonical local CAS sharded object key: assets/<h[0:2]>/<h[2:4]>/<h>.
func KeyForSHA256(sha string) (string, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !ValidateSHA256(sha) {
		return "", ErrInvalidSHA256
	}
	return fmt.Sprintf("assets/%s/%s/%s", sha[0:2], sha[2:4], sha), nil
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

// BlobStorage defines the clean CAS storage boundary (implemented by local filesystem today,
// ready for remote object storage later).
type BlobStorage interface {
	Put(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) (ObjectInfo, error)
	Get(ctx context.Context, key string) (io.ReadCloser, ObjectInfo, error)
	OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, ObjectInfo, error)
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	Delete(ctx context.Context, key string) error
	HealthCheck(ctx context.Context) error
}
