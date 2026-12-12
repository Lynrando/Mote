package syncfolder

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Transport abstracts byte-level storage operations against the encrypted remote sync store.
// Today LocalDirTransport targets a mounted local/cloud-drive directory (Google Drive, iCloud,
// Dropbox, Syncthing); future cloud deployments can plug in an HTTPS/S3 relay implementing
// this exact interface without modifying encryption, framing, or merge code.
type Transport interface {
	EnsureLayout(ctx context.Context) error
	ReadManifest(ctx context.Context) ([]byte, error)
	WriteManifest(ctx context.Context, data []byte) error
	HasAnySyncArtifacts(ctx context.Context) (bool, error)

	ListDevices(ctx context.Context) ([]string, error)
	ListDeviceChunks(ctx context.Context, deviceID string) ([]string, error)
	ReadChunk(ctx context.Context, deviceID, fileName string) ([]byte, error)
	WriteChunk(ctx context.Context, deviceID, fileName string, data []byte) error

	ListSnapshots(ctx context.Context) ([]string, error)
	ReadSnapshot(ctx context.Context, fileName string) ([]byte, error)
	WriteSnapshot(ctx context.Context, fileName string, data []byte) error

	StatBlob(ctx context.Context, blobIDHex string) (bool, error)
	OpenBlob(ctx context.Context, blobIDHex string) (io.ReadCloser, error)
	WriteBlobStream(ctx context.Context, blobIDHex string, writeFn func(w io.Writer) error) error
}

// LocalDirTransport implements Transport over a mounted local or cloud-drive folder.
type LocalDirTransport struct {
	root    string
	ignored ignoredFileLogger
}

// NewLocalDirTransport constructs a LocalDirTransport rooted at syncDir.
func NewLocalDirTransport(syncDir string) *LocalDirTransport {
	return &LocalDirTransport{root: syncDir}
}

func (t *LocalDirTransport) EnsureLayout(_ context.Context) error {
	for _, sub := range []string{"ops", "snapshots", "blobs"} {
		if err := os.MkdirAll(filepath.Join(t.root, sub), 0o755); err != nil {
			return fmt.Errorf("create sync subdirectory %s: %w", sub, err)
		}
	}
	return nil
}

type manifestStat struct {
	modTimeUnixNano int64
	size            int64
}

type blobDirStat struct {
	exists          bool
	modTimeUnixNano int64
	size            int64
	entryCount      int
}

type blobDirStatter interface {
	statBlobDir() (blobDirStat, error)
}

func (t *LocalDirTransport) statBlobDir() (blobDirStat, error) {
	dir := filepath.Join(t.root, "blobs")
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return blobDirStat{exists: false}, nil
		}
		return blobDirStat{}, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return blobDirStat{exists: false}, nil
		}
		return blobDirStat{}, err
	}
	return blobDirStat{
		exists:          true,
		modTimeUnixNano: info.ModTime().UnixNano(),
		size:            info.Size(),
		entryCount:      len(entries),
	}, nil
}

func (t *LocalDirTransport) statManifest() (manifestStat, error) {
	info, err := os.Stat(filepath.Join(t.root, "manifest.json"))
	if err != nil {
		return manifestStat{}, err
	}
	return manifestStat{
		modTimeUnixNano: info.ModTime().UnixNano(),
		size:            info.Size(),
	}, nil
}

func (t *LocalDirTransport) readManifestWithStat() ([]byte, manifestStat, error) {
	f, err := os.Open(filepath.Join(t.root, "manifest.json"))
	if err != nil {
		return nil, manifestStat{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, manifestStat{}, err
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, manifestStat{}, err
	}
	return raw, manifestStat{
		modTimeUnixNano: info.ModTime().UnixNano(),
		size:            info.Size(),
	}, nil
}

func (t *LocalDirTransport) ReadManifest(_ context.Context) ([]byte, error) {
	return os.ReadFile(filepath.Join(t.root, "manifest.json"))
}

func (t *LocalDirTransport) WriteManifest(_ context.Context, data []byte) error {
	return writeFileAtomic(filepath.Join(t.root, "manifest.json"), data, 0o644)
}

func (t *LocalDirTransport) HasAnySyncArtifacts(_ context.Context) (bool, error) {
	rootEntries, err := os.ReadDir(t.root)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	for _, ent := range rootEntries {
		if isRootICloudSyncArtifact(ent.Name()) {
			return true, nil
		}
	}
	for _, sub := range []string{"ops", "snapshots", "blobs"} {
		entries, err := os.ReadDir(filepath.Join(t.root, sub))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false, err
		}
		for _, ent := range entries {
			name := ent.Name()
			if isICloudPlaceholderName(name) {
				return true, nil
			}
			if strings.HasPrefix(name, ".") || isOSJunkFileName(name) {
				continue
			}
			return true, nil
		}
	}
	return false, nil
}

func (t *LocalDirTransport) ListDevices(_ context.Context) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(t.root, "ops"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		out = append(out, ent.Name())
	}
	return out, nil
}

func (t *LocalDirTransport) ListDeviceChunks(_ context.Context, deviceID string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(t.root, "ops", deviceID))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		if _, _, _, ok := parseChunkFileName(name); !ok {
			if !isOSJunkFileName(name) {
				t.ignored.logOnce("chunk", deviceID+"/"+name)
			}
			continue
		}
		out = append(out, name)
	}
	return out, nil
}

func (t *LocalDirTransport) ReadChunk(_ context.Context, deviceID, fileName string) ([]byte, error) {
	return os.ReadFile(filepath.Join(t.root, "ops", deviceID, fileName))
}

func (t *LocalDirTransport) WriteChunk(_ context.Context, deviceID, fileName string, data []byte) error {
	devDir := filepath.Join(t.root, "ops", deviceID)
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		return fmt.Errorf("create device ops dir: %w", err)
	}
	return writeFileAtomic(filepath.Join(devDir, fileName), data, 0o644)
}

func (t *LocalDirTransport) ListSnapshots(_ context.Context) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(t.root, "snapshots"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		if _, _, ok := parseSnapshotFileName(name); !ok {
			if !isOSJunkFileName(name) {
				t.ignored.logOnce("snapshot", name)
			}
			continue
		}
		out = append(out, name)
	}
	return out, nil
}

func (t *LocalDirTransport) ReadSnapshot(_ context.Context, fileName string) ([]byte, error) {
	return os.ReadFile(filepath.Join(t.root, "snapshots", fileName))
}

func (t *LocalDirTransport) WriteSnapshot(_ context.Context, fileName string, data []byte) error {
	snapsDir := filepath.Join(t.root, "snapshots")
	if err := os.MkdirAll(snapsDir, 0o755); err != nil {
		return fmt.Errorf("create snapshots dir: %w", err)
	}
	return writeFileAtomic(filepath.Join(snapsDir, fileName), data, 0o644)
}

func (t *LocalDirTransport) deleteSnapshot(_ context.Context, fileName string) error {
	if _, _, ok := parseSnapshotFileName(fileName); !ok {
		return fmt.Errorf("refusing to delete non-canonical snapshot filename %q", fileName)
	}
	err := os.Remove(filepath.Join(t.root, "snapshots", filepath.Base(fileName)))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (t *LocalDirTransport) deleteChunk(_ context.Context, deviceID, fileName string) error {
	cleanDev := strings.TrimSpace(deviceID)
	if cleanDev == "" || cleanDev == "." || cleanDev == ".." || strings.ContainsAny(cleanDev, `/\`) {
		return fmt.Errorf("refusing to delete chunk from invalid device dir %q", deviceID)
	}
	if _, _, _, ok := parseChunkFileName(fileName); !ok {
		return fmt.Errorf("refusing to delete non-canonical chunk filename %q", fileName)
	}
	err := os.Remove(filepath.Join(t.root, "ops", cleanDev, filepath.Base(fileName)))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

type remoteBlobEntry struct {
	relPath string
	blobID  string
	size    int64
}

func (t *LocalDirTransport) listRemoteBlobs(ctx context.Context) ([]remoteBlobEntry, error) {
	blobsRoot := filepath.Join(t.root, "blobs")
	if _, err := os.Stat(blobsRoot); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var out []remoteBlobEntry
	walkErr := filepath.WalkDir(blobsRoot, func(path string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if path == blobsRoot {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		lowerName := strings.ToLower(name)
		if !strings.HasSuffix(lowerName, BlobFileExt) {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			if os.IsNotExist(infoErr) {
				return nil
			}
			return infoErr
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, relErr := filepath.Rel(blobsRoot, path)
		if relErr != nil {
			return relErr
		}
		stem := strings.TrimSuffix(lowerName, BlobFileExt)
		out = append(out, remoteBlobEntry{
			relPath: rel,
			blobID:  stem,
			size:    info.Size(),
		})
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].relPath < out[j].relPath
	})
	return out, nil
}

func (t *LocalDirTransport) deleteRemoteBlob(_ context.Context, entry remoteBlobEntry) error {
	cleanRel := filepath.Clean(entry.relPath)
	if cleanRel == "" || cleanRel == "." || filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
		return fmt.Errorf("refusing to delete invalid remote blob path %q", entry.relPath)
	}
	if !strings.HasSuffix(strings.ToLower(cleanRel), BlobFileExt) {
		return fmt.Errorf("refusing to delete non-moteblob path %q", entry.relPath)
	}
	blobsRoot := filepath.Join(t.root, "blobs")
	fullPath := filepath.Join(blobsRoot, cleanRel)
	if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	sep := string(filepath.Separator)
	for dir := filepath.Dir(fullPath); dir != blobsRoot && strings.HasPrefix(dir, blobsRoot+sep); dir = filepath.Dir(dir) {
		if rErr := os.Remove(dir); rErr != nil {
			break
		}
	}
	return nil
}

func (t *LocalDirTransport) blobPath(blobIDHex string) (string, bool) {
	clean := strings.ToLower(strings.TrimSpace(blobIDHex))
	if !isValidSHA256Hex(clean) {
		return "", false
	}
	return filepath.Join(t.root, "blobs", clean[:2], clean[2:4], clean+BlobFileExt), true
}

func (t *LocalDirTransport) StatBlob(_ context.Context, blobIDHex string) (bool, error) {
	p, ok := t.blobPath(blobIDHex)
	if !ok {
		return false, fmt.Errorf("invalid remote blob id")
	}
	info, err := os.Stat(p)
	if err == nil {
		return !info.IsDir() && info.Size() >= minValidBlobFileSize, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func (t *LocalDirTransport) OpenBlob(_ context.Context, blobIDHex string) (io.ReadCloser, error) {
	p, ok := t.blobPath(blobIDHex)
	if !ok {
		return nil, fmt.Errorf("invalid remote blob id")
	}
	return os.Open(p)
}

func (t *LocalDirTransport) WriteBlobStream(_ context.Context, blobIDHex string, writeFn func(w io.Writer) error) error {
	dstPath, ok := t.blobPath(blobIDHex)
	if !ok {
		return fmt.Errorf("invalid remote blob id")
	}
	dstDir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dstDir, ".mote-blob-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := writeFn(tmp); err != nil {
		cleanup()
		return err
	}
	_ = tmp.Chmod(0o644)
	if err := syncFileTolerant(tmp); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := renameWithRetry(tmpName, dstPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
