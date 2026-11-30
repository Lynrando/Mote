package syncfolder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lynrando/Mote/internal/store/db"
)

var errBlobChecksumMismatch = errors.New("blob checksum mismatch")

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func localBlobPath(dataDir, sha string) (string, bool) {
	clean := strings.ToLower(strings.TrimSpace(sha))
	if !isValidSHA256Hex(clean) {
		return "", false
	}
	return filepath.Join(dataDir, "assets", clean[:2], clean[2:4], clean), true
}

func remoteBlobPath(syncDir, sha string) (string, bool) {
	clean := strings.ToLower(strings.TrimSpace(sha))
	if !isValidSHA256Hex(clean) {
		return "", false
	}
	return filepath.Join(syncDir, "blobs", clean[:2], clean[2:4], clean), true
}

// syncBlobs copies immutable CAS assets bidirectionally between <data_dir>/assets/ and <sync_dir>/blobs/
// for every blob row known in SQLite. Partial/corrupt remote cloud-drive blobs are rejected by SHA-256
// verification, counted in malformed, and retried cleanly on the next pass; local write/push errors are
// surfaced honestly.
func syncBlobs(ctx context.Context, store *db.SQLStore, dataDir, syncDir string) (pushed, pulled, malformed int, err error) {
	blobs, err := store.ListBlobs(ctx)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("list blobs for sync: %w", err)
	}
	for _, b := range blobs {
		if err := ctx.Err(); err != nil {
			return pushed, pulled, malformed, err
		}
		lPath, okL := localBlobPath(dataDir, b.SHA256)
		rPath, okR := remoteBlobPath(syncDir, b.SHA256)
		if !okL || !okR {
			continue
		}
		_, lErr := os.Stat(lPath)
		_, rErr := os.Stat(rPath)
		localExists := lErr == nil
		remoteExists := rErr == nil

		switch {
		case localExists && !remoteExists:
			if copyErr := copyVerifiedBlobAtomic(lPath, rPath, b.SHA256); copyErr != nil {
				if errors.Is(copyErr, errBlobChecksumMismatch) {
					malformed++
					continue
				}
				return pushed, pulled, malformed, fmt.Errorf("push blob %s: %w", b.SHA256[:12], copyErr)
			}
			pushed++
		case !localExists && remoteExists:
			if copyErr := copyVerifiedBlobAtomic(rPath, lPath, b.SHA256); copyErr != nil {
				if errors.Is(copyErr, errBlobChecksumMismatch) || errors.Is(copyErr, os.ErrNotExist) {
					// Cloud drive may still be downloading this blob; retry on next pass.
					malformed++
					continue
				}
				return pushed, pulled, malformed, fmt.Errorf("pull blob %s: %w", b.SHA256[:12], copyErr)
			}
			pulled++
		}
	}
	return pushed, pulled, malformed, nil
}

func copyVerifiedBlobAtomic(srcPath, dstPath, expectedSHA string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dstDir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dstDir, ".mote-blob-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), src); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, strings.TrimSpace(expectedSHA)) {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("%w for %s (got %s)", errBlobChecksumMismatch, expectedSHA, actual)
	}
	_ = tmp.Chmod(0o644)
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
