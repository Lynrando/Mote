package syncfolder

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	chunkFrameMagic    = "MOTEOP01"
	snapshotFrameMagic = "MOTESN01"
	frameFormatVersion = byte(0x01)
	frameHeaderSize    = 8 + 1 + chacha20poly1305.NonceSizeX // 33 bytes
	maxOpRecordBytes   = 128 << 20                           // 128 MiB hard cap per JSONL OpRecord line
)

// opRecordMaxBytes is the active per-OpRecord JSONL byte cap (overridable in unit tests).
var opRecordMaxBytes = maxOpRecordBytes

// parseAndValidateManifest decodes and strictly validates an E2EE v2 manifest.json.
// Rejects 0-byte cloud placeholders, unencrypted manifests, unsupported versions, and malformed slots.
func parseAndValidateManifest(raw []byte) (*Manifest, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("manifest.json is empty (waiting for cloud sync)")
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse manifest.json: %w", err)
	}
	if m.SchemaVersion != ManifestSchemaVersion {
		return nil, fmt.Errorf("unsupported sync manifest schema v%d (expected encrypted v%d)", m.SchemaVersion, ManifestSchemaVersion)
	}
	if strings.TrimSpace(m.VaultID) == "" {
		return nil, fmt.Errorf("invalid manifest.json: missing vault_id")
	}
	if m.Encryption == nil {
		return nil, fmt.Errorf("invalid manifest.json: encryption metadata is required")
	}
	if m.Encryption.Mode != EncryptionModeV1 {
		return nil, fmt.Errorf("unsupported sync encryption mode %q", m.Encryption.Mode)
	}
	if strings.TrimSpace(m.Encryption.KeyCommitment) == "" {
		return nil, fmt.Errorf("invalid manifest.json: missing key_commitment")
	}
	ps := m.Encryption.Slots.Passphrase
	if ps.KDF != kdfArgon2id || strings.TrimSpace(ps.Salt) == "" || strings.TrimSpace(ps.Nonce) == "" || strings.TrimSpace(ps.WrappedVEK) == "" {
		return nil, fmt.Errorf("invalid manifest.json: malformed passphrase key slot")
	}
	if err := validateArgon2Params(Argon2Params{Time: ps.Time, MemoryKiB: ps.MemoryKiB, Threads: ps.Threads}); err != nil {
		return nil, fmt.Errorf("invalid manifest.json: %w", err)
	}
	rs := m.Encryption.Slots.Recovery
	if rs.KDF != kdfHKDFSHA256 || strings.TrimSpace(rs.Salt) == "" || strings.TrimSpace(rs.Nonce) == "" || strings.TrimSpace(rs.WrappedVEK) == "" {
		return nil, fmt.Errorf("invalid manifest.json: malformed recovery key slot")
	}
	return &m, nil
}

func encodeManifestBytes(m *Manifest) ([]byte, error) {
	encoded, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

func parseChunkFileName(fileName string) (seq uint64, safeHLC, sha8 string, ok bool) {
	base := filepath.Base(fileName)
	if !strings.HasSuffix(base, ChunkFileExt) || strings.ContainsAny(base, " \t\r\n") {
		return 0, "", "", false
	}
	stem := strings.TrimSuffix(base, ChunkFileExt)
	first := strings.IndexByte(stem, '_')
	last := strings.LastIndexByte(stem, '_')
	if first <= 0 || last <= first+1 || last+1 >= len(stem) {
		return 0, "", "", false
	}
	parsedSeq, err := strconv.ParseUint(stem[:first], 10, 64)
	if err != nil {
		return 0, "", "", false
	}
	candSHA := strings.ToLower(stem[last+1:])
	if !isHex8(candSHA) {
		return 0, "", "", false
	}
	return parsedSeq, stem[first+1 : last], candSHA, true
}

func parseSnapshotFileName(fileName string) (safeHLC, sha8 string, ok bool) {
	base := filepath.Base(fileName)
	if !strings.HasPrefix(base, "snap_") || !strings.HasSuffix(base, SnapshotFileExt) || strings.ContainsAny(base, " \t\r\n") {
		return "", "", false
	}
	body := strings.TrimSuffix(strings.TrimPrefix(base, "snap_"), SnapshotFileExt)
	last := strings.LastIndexByte(body, '_')
	if last <= 0 || last+1 >= len(body) {
		return "", "", false
	}
	candSHA := strings.ToLower(body[last+1:])
	if !isHex8(candSHA) {
		return "", "", false
	}
	return body[:last], candSHA, true
}

func chunkAAD(vaultID, deviceID string, seq uint64, safeHLC string) []byte {
	return []byte(fmt.Sprintf("mote-op-v1|%s|%s|%06d|%s", vaultID, deviceID, seq, safeHLC))
}

func snapshotAAD(vaultID, safeHLC string) []byte {
	return []byte(fmt.Sprintf("mote-snap-v1|%s|%s", vaultID, safeHLC))
}

// encodeEncryptedChunk gzip-compresses ops as JSONL and encrypts with XChaCha20-Poly1305 bound
// to (vaultID, deviceID, seq, safeHLC) via AAD.
func encodeEncryptedChunk(vaultID, deviceID string, seq uint64, maxHLC string, ops []OpRecord, kr *vaultKeyring) (fileName string, frame []byte, fullHex string, err error) {
	if kr == nil {
		return "", nil, "", ErrSyncLocked
	}
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	for _, op := range ops {
		line, err := json.Marshal(op)
		if err != nil {
			_ = gz.Close()
			return "", nil, "", fmt.Errorf("marshal op record: %w", err)
		}
		if len(line) > opRecordMaxBytes {
			_ = gz.Close()
			return "", nil, "", fmt.Errorf("op record %s/%s exceeds max size (%d > %d bytes)", op.EntityType, op.EntityID, len(line), opRecordMaxBytes)
		}
		if _, err := gz.Write(line); err != nil {
			_ = gz.Close()
			return "", nil, "", err
		}
		if _, err := gz.Write([]byte("\n")); err != nil {
			_ = gz.Close()
			return "", nil, "", err
		}
	}
	if err := gz.Close(); err != nil {
		return "", nil, "", fmt.Errorf("finalize gzip chunk: %w", err)
	}

	safeHLC := sanitizeFilenameToken(maxHLC)
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		return "", nil, "", fmt.Errorf("generate chunk nonce: %w", err)
	}

	aad := chunkAAD(vaultID, deviceID, seq, safeHLC)
	ct := kr.opsAEAD.Seal(nil, nonce, gzBuf.Bytes(), aad)

	frame = make([]byte, 0, frameHeaderSize+len(ct))
	frame = append(frame, chunkFrameMagic...)
	frame = append(frame, frameFormatVersion)
	frame = append(frame, nonce...)
	frame = append(frame, ct...)

	sum := sha256.Sum256(frame)
	fullHex = hex.EncodeToString(sum[:])
	fileName = fmt.Sprintf("%06d_%s_%s%s", seq, safeHLC, fullHex[:8], ChunkFileExt)
	return fileName, frame, fullHex, nil
}

// decodeVerifiedChunk verifies the filename sha8 prefix, authenticates and decrypts the .moteop
// frame with context-bound AAD, and decodes the gzipped JSONL OpRecords.
func decodeVerifiedChunk(raw []byte, fileName, vaultID, deviceID string, kr *vaultKeyring) ([]OpRecord, string, error) {
	if kr == nil {
		return nil, "", ErrSyncLocked
	}
	if len(raw) == 0 {
		return nil, "", fmt.Errorf("empty chunk file")
	}
	seq, safeHLC, wantPrefix, ok := parseChunkFileName(fileName)
	if !ok {
		return nil, "", fmt.Errorf("invalid encrypted chunk filename %q", fileName)
	}
	sum := sha256.Sum256(raw)
	fullHex := hex.EncodeToString(sum[:])
	if !strings.HasPrefix(fullHex, wantPrefix) {
		return nil, "", fmt.Errorf("chunk checksum mismatch (partial download?): want prefix %s got %s", wantPrefix, fullHex[:8])
	}
	if len(raw) < frameHeaderSize+chacha20poly1305.Overhead {
		return nil, "", fmt.Errorf("truncated encrypted chunk frame")
	}
	if string(raw[:8]) != chunkFrameMagic || raw[8] != frameFormatVersion {
		return nil, "", fmt.Errorf("unrecognized encrypted chunk header")
	}

	nonce := raw[9:frameHeaderSize]
	ct := raw[frameHeaderSize:]
	aad := chunkAAD(vaultID, deviceID, seq, safeHLC)
	gzPlain, err := kr.opsAEAD.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, "", fmt.Errorf("authenticate/decrypt chunk %s: %w", fileName, err)
	}

	gz, err := gzip.NewReader(bytes.NewReader(gzPlain))
	if err != nil {
		return nil, "", fmt.Errorf("open chunk gzip: %w", err)
	}
	defer gz.Close()

	var ops []OpRecord
	reader := bufio.NewReaderSize(gz, 64*1024)
	for {
		rawLine, eof, rErr := readLineCapped(reader, opRecordMaxBytes)
		if rErr != nil {
			return nil, "", fmt.Errorf("scan chunk: %w", rErr)
		}
		line := bytes.TrimSpace(rawLine)
		if len(line) > 0 {
			var op OpRecord
			if err := json.Unmarshal(line, &op); err != nil {
				return nil, "", fmt.Errorf("decode chunk op: %w", err)
			}
			if op.HLC == "" || op.EntityType == "" || op.EntityID == "" || op.OpType == "" {
				return nil, "", fmt.Errorf("malformed op record missing required fields")
			}
			ops = append(ops, op)
		}
		if eof {
			break
		}
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, "", fmt.Errorf("verify chunk gzip trailer: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, "", fmt.Errorf("close chunk gzip: %w", err)
	}
	return ops, fullHex, nil
}

func sealEncryptedSnapshotGzip(vaultID, snapshotHLC string, gzBytes []byte, kr *vaultKeyring) (fileName string, frame []byte, fullHex string, err error) {
	safeHLC := sanitizeFilenameToken(snapshotHLC)
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		return "", nil, "", fmt.Errorf("generate snapshot nonce: %w", err)
	}
	aad := snapshotAAD(vaultID, safeHLC)
	ct := kr.snapAEAD.Seal(nil, nonce, gzBytes, aad)

	frame = make([]byte, 0, frameHeaderSize+len(ct))
	frame = append(frame, snapshotFrameMagic...)
	frame = append(frame, frameFormatVersion)
	frame = append(frame, nonce...)
	frame = append(frame, ct...)

	sum := sha256.Sum256(frame)
	fullHex = hex.EncodeToString(sum[:])
	fileName = fmt.Sprintf("snap_%s_%s%s", safeHLC, fullHex[:8], SnapshotFileExt)
	return fileName, frame, fullHex, nil
}

// encodeEncryptedSnapshot gzip-compresses SnapshotDoc JSON and encrypts it into a .motesnap frame.
func encodeEncryptedSnapshot(snap SnapshotDoc, kr *vaultKeyring) (fileName string, frame []byte, fullHex string, err error) {
	if kr == nil {
		return "", nil, "", ErrSyncLocked
	}
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if err := json.NewEncoder(gz).Encode(snap); err != nil {
		_ = gz.Close()
		return "", nil, "", fmt.Errorf("marshal snapshot: %w", err)
	}
	if err := gz.Close(); err != nil {
		return "", nil, "", err
	}
	return sealEncryptedSnapshotGzip(snap.VaultID, snap.SnapshotHLC, gzBuf.Bytes(), kr)
}

type snapshotJSONWriter struct {
	w         io.Writer
	wroteAny  bool
}

func (sw *snapshotJSONWriter) writeKey(name string) error {
	if sw.wroteAny {
		if _, err := sw.w.Write([]byte{','}); err != nil {
			return err
		}
	}
	sw.wroteAny = true
	_, err := io.WriteString(sw.w, `"`+name+`":`)
	return err
}

func (sw *snapshotJSONWriter) writeValue(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := sw.writeKey(name); err != nil {
		return err
	}
	_, err = sw.w.Write(raw)
	return err
}

func (sw *snapshotJSONWriter) writeStreamArray(name string, stream func(emit func(any) error) error) error {
	opened := false
	err := stream(func(item any) error {
		raw, mErr := json.Marshal(item)
		if mErr != nil {
			return mErr
		}
		if !opened {
			if kErr := sw.writeKey(name); kErr != nil {
				return kErr
			}
			if _, wErr := sw.w.Write([]byte{'['}); wErr != nil {
				return wErr
			}
			opened = true
		} else {
			if _, wErr := sw.w.Write([]byte{','}); wErr != nil {
				return wErr
			}
		}
		_, wErr := sw.w.Write(raw)
		return wErr
	})
	if err != nil {
		return err
	}
	if opened {
		_, err = sw.w.Write([]byte{']'})
	}
	return err
}

// encodeEncryptedSnapshotFromStore streams canonical SQLite state straight into the gzipped
// SnapshotDoc JSON payload, fetching notes in bounded batches and note_revisions one note at a
// time so compaction never materializes all vault revisions or a full uncompressed JSON copy in RAM.
func encodeEncryptedSnapshotFromStore(ctx context.Context, store *db.SQLStore, vaultID, deviceID string, kr *vaultKeyring) (fileName string, frame []byte, fullHex string, snapHLC string, watermarks map[string]int64, err error) {
	if kr == nil {
		return "", nil, "", "", nil, ErrSyncLocked
	}
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	nowMs := time.Now().UnixMilli()
	snapHLC = store.NextHLC(nowMs)

	streamErr := store.WithReadTx(ctx, func(rctx context.Context) error {
		watermarks, err = computeSnapshotDeviceWatermarks(rctx, store, deviceID)
		if err != nil {
			return err
		}
		if _, err := gz.Write([]byte{'{'}); err != nil {
			return err
		}
		sw := &snapshotJSONWriter{w: gz}
		if err := sw.writeValue("schema_version", ManifestSchemaVersion); err != nil {
			return err
		}
		if err := sw.writeValue("vault_id", vaultID); err != nil {
			return err
		}
		if err := sw.writeValue("snapshot_hlc", snapHLC); err != nil {
			return err
		}
		if err := sw.writeValue("created_by", deviceID); err != nil {
			return err
		}
		if err := sw.writeValue("created_at", nowMs); err != nil {
			return err
		}
		if len(watermarks) > 0 {
			if err := sw.writeValue("device_watermarks", watermarks); err != nil {
				return err
			}
		}
		if folders, err := store.ListFolders(rctx); err != nil {
			return err
		} else if len(folders) > 0 {
			if err := sw.writeValue("folders", folders); err != nil {
				return err
			}
		}
		if dbs, err := store.ListDatabases(rctx); err != nil {
			return err
		} else if len(dbs) > 0 {
			if err := sw.writeValue("databases", dbs); err != nil {
				return err
			}
		}
		if props, err := store.ListPropertyDefs(rctx); err != nil {
			return err
		} else if len(props) > 0 {
			if err := sw.writeValue("property_defs", props); err != nil {
				return err
			}
		}
		if views, err := store.ListViews(rctx); err != nil {
			return err
		} else if len(views) > 0 {
			if err := sw.writeValue("views", views); err != nil {
				return err
			}
		}
		var noteIDs []string
		if err := sw.writeStreamArray("notes", func(emit func(any) error) error {
			var wErr error
			noteIDs, wErr = walkNotesBatched(rctx, store, entityNoteBatchSize, func(n model.Note) error {
				if len(bytes.TrimSpace(n.ContentJSON)) > 0 {
					n.PlainText = ""
				}
				return emit(n)
			})
			return wErr
		}); err != nil {
			return err
		}
		if err := sw.writeStreamArray("note_revisions", func(emit func(any) error) error {
			return walkNoteRevisionsByNote(rctx, store, noteIDs, func(rev model.NoteRevision) error {
				if len(bytes.TrimSpace(rev.ContentJSON)) > 0 {
					rev.PlainText = ""
				}
				return emit(rev)
			})
		}); err != nil {
			return err
		}
		noteIDs = nil
		if npvs, err := store.ListNotePropertyValues(rctx); err != nil {
			return err
		} else if len(npvs) > 0 {
			if err := sw.writeValue("note_prop_values", npvs); err != nil {
				return err
			}
		}
		if blobs, err := store.ListBlobs(rctx); err != nil {
			return err
		} else if len(blobs) > 0 {
			if err := sw.writeValue("blobs", blobs); err != nil {
				return err
			}
		}
		if templates, err := store.ListTemplates(rctx); err != nil {
			return err
		} else if len(templates) > 0 {
			if err := sw.writeValue("templates", templates); err != nil {
				return err
			}
		}
		if boards, err := store.ListWhiteboards(rctx, true, true); err != nil {
			return err
		} else if len(boards) > 0 {
			for i := range boards {
				boards[i].ElementCount = 0
				boards[i].AttachedNoteIDs = nil
				boards[i].Hidden = false
				boards[i].EffectiveHidden = false
			}
			if err := sw.writeValue("whiteboards", boards); err != nil {
				return err
			}
		}
		if threads, err := store.ListCommentThreads(rctx, true); err != nil {
			return err
		} else if len(threads) > 0 {
			messages := extractCommentMessages(threads)
			for i := range threads {
				threads[i].ShortID = ""
				threads[i].Resolved = false
			}
			if err := sw.writeValue("comment_threads", threads); err != nil {
				return err
			}
			if len(messages) > 0 {
				if err := sw.writeValue("comment_messages", messages); err != nil {
					return err
				}
			}
		}
		if prefs, err := store.ListWorkspacePrefs(rctx); err != nil {
			return err
		} else if len(prefs) > 0 {
			if err := sw.writeValue("workspace_prefs", prefs); err != nil {
				return err
			}
		}
		if heads, err := store.ListAllSyncEntityHeads(rctx); err != nil {
			return err
		} else if len(heads) > 0 {
			if err := sw.writeValue("entity_heads", heads); err != nil {
				return err
			}
		}
		if tombstones, err := store.ListAllSyncTombstones(rctx); err != nil {
			return err
		} else if len(tombstones) > 0 {
			if err := sw.writeValue("tombstones", tombstones); err != nil {
				return err
			}
		}
		_, err = gz.Write([]byte{'}'})
		return err
	})
	if streamErr != nil {
		_ = gz.Close()
		return "", nil, "", "", nil, fmt.Errorf("marshal snapshot: %w", streamErr)
	}
	if err := gz.Close(); err != nil {
		return "", nil, "", "", nil, err
	}
	fileName, frame, fullHex, err = sealEncryptedSnapshotGzip(vaultID, snapHLC, gzBuf.Bytes(), kr)
	if err != nil {
		return "", nil, "", "", nil, err
	}
	return fileName, frame, fullHex, snapHLC, watermarks, nil
}

// decodeVerifiedSnapshot verifies checksum, AEAD authentication, and vault binding for a .motesnap file.
func decodeVerifiedSnapshot(raw []byte, fileName, expectedVaultID string, kr *vaultKeyring) (*SnapshotDoc, string, error) {
	if kr == nil {
		return nil, "", ErrSyncLocked
	}
	if len(raw) == 0 {
		return nil, "", fmt.Errorf("empty snapshot file")
	}
	safeHLC, wantPrefix, ok := parseSnapshotFileName(fileName)
	if !ok {
		return nil, "", fmt.Errorf("invalid encrypted snapshot filename %q", fileName)
	}
	sum := sha256.Sum256(raw)
	fullHex := hex.EncodeToString(sum[:])
	if !strings.HasPrefix(fullHex, wantPrefix) {
		return nil, "", fmt.Errorf("snapshot checksum mismatch: want %s got %s", wantPrefix, fullHex[:8])
	}
	if len(raw) < frameHeaderSize+chacha20poly1305.Overhead {
		return nil, "", fmt.Errorf("truncated encrypted snapshot frame")
	}
	if string(raw[:8]) != snapshotFrameMagic || raw[8] != frameFormatVersion {
		return nil, "", fmt.Errorf("unrecognized encrypted snapshot header")
	}

	nonce := raw[9:frameHeaderSize]
	ct := raw[frameHeaderSize:]
	aad := snapshotAAD(expectedVaultID, safeHLC)
	gzPlain, err := kr.snapAEAD.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, "", fmt.Errorf("authenticate/decrypt snapshot %s: %w", fileName, err)
	}

	gz, err := gzip.NewReader(bytes.NewReader(gzPlain))
	if err != nil {
		return nil, "", fmt.Errorf("open snapshot gzip: %w", err)
	}
	defer gz.Close()

	var snap SnapshotDoc
	dec := json.NewDecoder(gz)
	if err := dec.Decode(&snap); err != nil {
		return nil, "", fmt.Errorf("unmarshal snapshot: %w", err)
	}
	var trailing struct{}
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, "", fmt.Errorf("unmarshal snapshot: unexpected trailing data")
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, "", fmt.Errorf("decompress snapshot: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, "", fmt.Errorf("verify snapshot gzip trailer: %w", err)
	}
	if snap.SchemaVersion != ManifestSchemaVersion {
		return nil, "", fmt.Errorf("unsupported snapshot schema version %d", snap.SchemaVersion)
	}
	if snap.VaultID != expectedVaultID {
		return nil, "", fmt.Errorf("snapshot vault_id mismatch")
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
	if err := syncFileTolerant(tmp); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := renameWithRetry(tmpName, targetPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func readLineCapped(r *bufio.Reader, maxBytes int) (line []byte, eof bool, err error) {
	var buf []byte
	for {
		frag, rErr := r.ReadSlice('\n')
		if len(buf)+len(frag) > maxBytes+2 {
			return nil, false, fmt.Errorf("op record exceeds max size (%d bytes)", maxBytes)
		}
		if len(buf) == 0 && !errors.Is(rErr, bufio.ErrBufferFull) {
			line = frag
		} else {
			buf = append(buf, frag...)
			line = buf
		}
		if errors.Is(rErr, bufio.ErrBufferFull) {
			continue
		}
		if rErr != nil && !errors.Is(rErr, io.EOF) {
			return nil, false, rErr
		}
		if len(bytes.TrimRight(line, "\r\n")) > maxBytes {
			return nil, false, fmt.Errorf("op record exceeds max size (%d bytes)", maxBytes)
		}
		return line, errors.Is(rErr, io.EOF), nil
	}
}

func isHex8(s string) bool {
	if len(s) != 8 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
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
