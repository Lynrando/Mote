package syncfolder

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"
)

const maxLoggedIgnoredFiles = 512

var renameRetryBackoffs = []time.Duration{
	10 * time.Millisecond,
	30 * time.Millisecond,
	80 * time.Millisecond,
}

// ignoredFileLogger logs each non-canonical file (such as Google Drive or Dropbox
// conflict duplicates) at most once so idle periodic polls remain silent.
type ignoredFileLogger struct {
	mu   sync.Mutex
	seen map[string]struct{}
}

func (l *ignoredFileLogger) logOnce(kind, name string) {
	key := kind + ":" + name
	l.mu.Lock()
	if l.seen == nil {
		l.seen = make(map[string]struct{})
	}
	if _, ok := l.seen[key]; ok {
		l.mu.Unlock()
		return
	}
	if len(l.seen) >= maxLoggedIgnoredFiles {
		l.mu.Unlock()
		return
	}
	l.seen[key] = struct{}{}
	l.mu.Unlock()
	slog.Debug("syncfolder: ignoring non-canonical file (likely cloud-drive conflict copy)", "kind", kind, "file", name)
}

// isIgnorableFsyncError reports whether an fsync error comes from a virtual/FUSE mount
// that does not implement Sync (ENOTSUP/EINVAL/ENOSYS), while never masking real I/O
// or quota failures such as ENOSPC, EIO, or EACCES.
func isIgnorableFsyncError(err error) bool {
	if err == nil {
		return false
	}
	return isPlatformIgnorableFsyncError(err)
}

// syncFileTolerant calls f.Sync() and ignores only unsupported-fsync errors typical of
// FUSE/virtual cloud-drive filesystems (Google DriveFS, WinFsp, etc.).
func syncFileTolerant(f *os.File) error {
	if err := f.Sync(); err != nil && !isIgnorableFsyncError(err) {
		return err
	}
	return nil
}

// renameWithRetry retries os.Rename up to 3 times with short backoff (10ms, 30ms, 80ms)
// to ride out transient file-handle locks on virtual cloud-drive mounts.
func renameWithRetry(oldPath, newPath string) error {
	err := os.Rename(oldPath, newPath)
	if err == nil {
		return nil
	}
	for _, d := range renameRetryBackoffs {
		if errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(d)
		err = os.Rename(oldPath, newPath)
		if err == nil {
			return nil
		}
	}
	return err
}

// isTransientCloudIOError reports whether err is a transient virtual-filesystem or
// cloud-streaming error (e.g. Google Drive Stream placeholder hydration timeout/EIO,
// partial download checksum mismatch, or temporary lock) that should defer a single
// blob for retry on the next pass without aborting sync or wiping verified blob cache.
func isTransientCloudIOError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, errBlobChecksumMismatch) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	return isPlatformTransientCloudIOError(err)
}

func isOSJunkFileName(name string) bool {
	switch strings.ToLower(name) {
	case "desktop.ini", "thumbs.db", "icon\r", ".ds_store":
		return true
	default:
		return false
	}
}

func isICloudPlaceholderName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, ".") &&
		strings.HasSuffix(lower, ".icloud") &&
		len(lower) > len("..icloud")
}

func isRootICloudSyncArtifact(name string) bool {
	switch strings.ToLower(name) {
	case ".manifest.json.icloud", ".ops.icloud", ".blobs.icloud", ".snapshots.icloud":
		return true
	default:
		return false
	}
}
