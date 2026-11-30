package syncfolder

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
)

func ensureSyncLayout(syncDir string) error {
	for _, sub := range []string{"ops", "snapshots", "blobs"} {
		if err := os.MkdirAll(filepath.Join(syncDir, sub), 0o755); err != nil {
			return fmt.Errorf("create sync subdirectory %s: %w", sub, err)
		}
	}
	return nil
}

// ensureManifest reads <sync_dir>/manifest.json if present, or atomically initializes a fresh one
// ONLY when manifest.json genuinely does not exist and no existing ops/snapshots are present.
// Transient read errors, 0-byte cloud placeholders, or malformed manifests return an error and
// NEVER overwrite manifest.json with a new VaultID.
func ensureManifest(syncDir, deviceID string) (*Manifest, error) {
	if err := ensureSyncLayout(syncDir); err != nil {
		return nil, err
	}
	manifestPath := filepath.Join(syncDir, "manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err == nil {
		if len(bytes.TrimSpace(raw)) == 0 {
			return nil, fmt.Errorf("manifest.json in %s is empty (waiting for cloud sync)", syncDir)
		}
		var m Manifest
		if uErr := json.Unmarshal(raw, &m); uErr != nil {
			return nil, fmt.Errorf("parse manifest.json: %w", uErr)
		}
		if m.SchemaVersion <= 0 || strings.TrimSpace(m.VaultID) == "" {
			return nil, fmt.Errorf("invalid manifest.json in %s", syncDir)
		}
		if m.SchemaVersion > ManifestSchemaVersion {
			return nil, fmt.Errorf("sync folder requires newer Mote sync schema v%d (this build supports v%d)", m.SchemaVersion, ManifestSchemaVersion)
		}
		return &m, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read manifest.json: %w", err)
	}

	// Guard against cloud drives syncing ops/ or snapshots/ before manifest.json arrives:
	// never mint a conflicting brand-new VaultID when sync data already exists.
	for _, sub := range []string{"ops", "snapshots"} {
		if entries, rErr := os.ReadDir(filepath.Join(syncDir, sub)); rErr == nil {
			for _, ent := range entries {
				if !strings.HasPrefix(ent.Name(), ".") {
					return nil, fmt.Errorf("manifest.json is missing while %s/ already contains sync files (waiting for cloud sync)", sub)
				}
			}
		}
	}

	m := Manifest{
		SchemaVersion: ManifestSchemaVersion,
		VaultID:       model.NewUUIDv7(),
		CreatedAt:     time.Now().UnixMilli(),
		CreatedBy:     deviceID,
	}
	encoded, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if err := writeFileAtomic(manifestPath, encoded, 0o644); err != nil {
		return nil, fmt.Errorf("write manifest.json: %w", err)
	}
	return &m, nil
}

// writeChunkAtomic writes ops as a gzip-compressed JSONL file under <sync_dir>/ops/<device_id>/
// using an atomic temp-file + rename so cloud drives never observe a partial file.
// Returns (fileName, fullSHA256Hex, error).
func writeChunkAtomic(syncDir, deviceID string, seq uint64, maxHLC string, ops []OpRecord) (string, string, error) {
	devDir := filepath.Join(syncDir, "ops", deviceID)
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create device ops dir: %w", err)
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	for _, op := range ops {
		line, err := json.Marshal(op)
		if err != nil {
			_ = gz.Close()
			return "", "", fmt.Errorf("marshal op record: %w", err)
		}
		if _, err := gz.Write(line); err != nil {
			_ = gz.Close()
			return "", "", err
		}
		if _, err := gz.Write([]byte("\n")); err != nil {
			_ = gz.Close()
			return "", "", err
		}
	}
	if err := gz.Close(); err != nil {
		return "", "", fmt.Errorf("finalize gzip chunk: %w", err)
	}

	compressed := buf.Bytes()
	sum := sha256.Sum256(compressed)
	fullHex := hex.EncodeToString(sum[:])
	shortHash := fullHex[:8]
	safeHLC := sanitizeFilenameToken(maxHLC)
	fileName := fmt.Sprintf("%06d_%s_%s.jsonl.gz", seq, safeHLC, shortHash)
	targetPath := filepath.Join(devDir, fileName)

	if err := writeFileAtomic(targetPath, compressed, 0o644); err != nil {
		return "", "", fmt.Errorf("write chunk %s: %w", fileName, err)
	}
	return fileName, fullHex, nil
}

// readVerifiedChunk reads, verifies the filename's sha8 prefix + gzip integrity, and decodes OpRecords.
// Returns (ops, fullSHA256Hex, err). Any error indicates a partial/corrupted cloud-drive file that
// should NOT advance the applied watermark.
func readVerifiedChunk(fullPath string) ([]OpRecord, string, error) {
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, "", err
	}
	if len(raw) == 0 {
		return nil, "", fmt.Errorf("empty chunk file")
	}
	sum := sha256.Sum256(raw)
	fullHex := hex.EncodeToString(sum[:])

	base := filepath.Base(fullPath)
	if wantPrefix := extractFileSHA8(base, ".jsonl.gz"); wantPrefix != "" {
		if !strings.HasPrefix(fullHex, wantPrefix) {
			return nil, "", fmt.Errorf("chunk checksum mismatch (partial download?): want prefix %s got %s", wantPrefix, fullHex[:8])
		}
	}

	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("open chunk gzip: %w", err)
	}
	defer gz.Close()

	var ops []OpRecord
	scanner := bufio.NewScanner(gz)
	scanner.Buffer(make([]byte, 64*1024), 32*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var op OpRecord
		if err := json.Unmarshal(line, &op); err != nil {
			return nil, "", fmt.Errorf("decode chunk op: %w", err)
		}
		if op.HLC == "" || op.EntityType == "" || op.EntityID == "" || op.OpType == "" {
			return nil, "", fmt.Errorf("malformed op record missing required fields")
		}
		ops = append(ops, op)
	}
	if err := scanner.Err(); err != nil {
		return nil, "", fmt.Errorf("scan chunk: %w", err)
	}
	// Ensure gzip CRC32/ISIZE trailer is explicitly validated.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, "", fmt.Errorf("verify chunk gzip trailer: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, "", fmt.Errorf("close chunk gzip: %w", err)
	}
	return ops, fullHex, nil
}

// writeSnapshotAtomic writes a full compacted SnapshotDoc to <sync_dir>/snapshots/snap_<hlc>_<sha8>.json.gz.
func writeSnapshotAtomic(syncDir string, snap SnapshotDoc) (string, string, error) {
	snapsDir := filepath.Join(syncDir, "snapshots")
	if err := os.MkdirAll(snapsDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create snapshots dir: %w", err)
	}
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		return "", "", fmt.Errorf("marshal snapshot: %w", err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(rawJSON); err != nil {
		_ = gz.Close()
		return "", "", err
	}
	if err := gz.Close(); err != nil {
		return "", "", err
	}
	compressed := buf.Bytes()
	sum := sha256.Sum256(compressed)
	fullHex := hex.EncodeToString(sum[:])
	safeHLC := sanitizeFilenameToken(snap.SnapshotHLC)
	fileName := fmt.Sprintf("snap_%s_%s.json.gz", safeHLC, fullHex[:8])
	targetPath := filepath.Join(snapsDir, fileName)
	if err := writeFileAtomic(targetPath, compressed, 0o644); err != nil {
		return "", "", fmt.Errorf("write snapshot %s: %w", fileName, err)
	}
	return fileName, fullHex, nil
}

func readVerifiedSnapshot(fullPath string) (*SnapshotDoc, string, error) {
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, "", err
	}
	if len(raw) == 0 {
		return nil, "", fmt.Errorf("empty snapshot file")
	}
	sum := sha256.Sum256(raw)
	fullHex := hex.EncodeToString(sum[:])

	base := filepath.Base(fullPath)
	if wantPrefix := extractFileSHA8(base, ".json.gz"); wantPrefix != "" {
		if !strings.HasPrefix(fullHex, wantPrefix) {
			return nil, "", fmt.Errorf("snapshot checksum mismatch: want %s got %s", wantPrefix, fullHex[:8])
		}
	}

	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("open snapshot gzip: %w", err)
	}
	defer gz.Close()

	plain, err := io.ReadAll(gz)
	if err != nil {
		return nil, "", fmt.Errorf("decompress snapshot: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, "", fmt.Errorf("verify snapshot gzip trailer: %w", err)
	}

	var snap SnapshotDoc
	if err := json.Unmarshal(plain, &snap); err != nil {
		return nil, "", fmt.Errorf("unmarshal snapshot: %w", err)
	}
	if snap.SchemaVersion <= 0 || snap.SchemaVersion > ManifestSchemaVersion {
		return nil, "", fmt.Errorf("unsupported snapshot schema version %d", snap.SchemaVersion)
	}
	return &snap, fullHex, nil
}

func writeFileAtomic(targetPath string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mote-sync-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if mode != 0 {
		_ = tmp.Chmod(mode)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func extractFileSHA8(fileName, suffix string) string {
	if !strings.HasSuffix(fileName, suffix) {
		return ""
	}
	stem := strings.TrimSuffix(fileName, suffix)
	idx := strings.LastIndexByte(stem, '_')
	if idx < 0 || idx+1 >= len(stem) {
		return ""
	}
	cand := strings.ToLower(stem[idx+1:])
	if len(cand) != 8 {
		return ""
	}
	for _, c := range cand {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	return cand
}

func sanitizeFilenameToken(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "0"
	}
	return b.String()
}
