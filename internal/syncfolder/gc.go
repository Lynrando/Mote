package syncfolder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const defaultGCKeepSnapshots = 2

type gcTransport interface {
	deleteSnapshot(ctx context.Context, fileName string) error
	deleteChunk(ctx context.Context, deviceID, fileName string) error
	listRemoteBlobs(ctx context.Context) ([]remoteBlobEntry, error)
	deleteRemoteBlob(ctx context.Context, entry remoteBlobEntry) error
}

type loadedGCSnapshot struct {
	fileName string
	size     int64
	shaHex   string
	doc      *SnapshotDoc
}

type loadedGCChunk struct {
	deviceID string
	fileName string
	seq      uint64
	safeHLC  string
	size     int64
	ops      []OpRecord
}

func resolveGCTransport(tr Transport, syncDir string) (gcTransport, error) {
	if gct, ok := tr.(gcTransport); ok {
		return gct, nil
	}
	if strings.TrimSpace(syncDir) != "" {
		return NewLocalDirTransport(syncDir), nil
	}
	return nil, fmt.Errorf("sync transport does not support garbage collection")
}

// GC safely compacts (if needed) and prunes superseded encrypted snapshots (.motesnap),
// fully subsumed OpLog chunks (.moteop), and unreferenced encrypted assets (.moteblob).
// When opts.DryRun is true, GC calculates exact counts and ReclaimedBytes without mutating
// any files on disk or local SQLite state.
func (m *Manager) GC(ctx context.Context, opts GCOptions) (GCReport, error) {
	rep := GCReport{
		DryRun: opts.DryRun,
	}
	keepSnaps := opts.KeepSnapshots
	if keepSnaps <= 0 {
		keepSnaps = defaultGCKeepSnapshots
	}

	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	m.mu.RLock()
	enabled := m.enabled
	locked := m.status.Locked
	syncDir := m.syncDir
	tr := m.transport
	curKR := m.keyring
	preset := m.presetCred
	m.mu.RUnlock()

	if !enabled || tr == nil {
		return rep, fmt.Errorf("sync folder is not configured")
	}
	if locked {
		return rep, ErrSyncLocked
	}

	gcTr, err := resolveGCTransport(tr, syncDir)
	if err != nil {
		return rep, err
	}

	var (
		manifest *Manifest
		kr       *vaultKeyring
		tempKR   *vaultKeyring
	)
	defer func() {
		if tempKR != nil {
			tempKR.zeroize()
		}
	}()

	if opts.DryRun {
		// Strictly read-only vault inspection on dry-run: never create directories or manifest.json.
		if curKR != nil {
			if raw, rErr := tr.ReadManifest(ctx); rErr == nil {
				parsed, pErr := parseAndValidateManifest(raw)
				if pErr != nil {
					return rep, pErr
				}
				if curKR.vaultID == parsed.VaultID && curKR.KeyCommitment() == parsed.Encryption.KeyCommitment {
					manifest = parsed
					kr = curKR
				}
			}
		}
		if manifest == nil || kr == nil {
			insp := inspectVault(ctx, tr, m.dataDir, preset)
			switch insp.State {
			case VaultInvalid:
				if insp.Keyring != nil {
					insp.Keyring.zeroize()
				}
				return rep, insp.Err
			case VaultLocked:
				if insp.Keyring != nil {
					insp.Keyring.zeroize()
				}
				m.setLockedState(insp.VaultID)
				return rep, ErrSyncLocked
			case VaultEmpty:
				if insp.Keyring != nil {
					insp.Keyring.zeroize()
				}
				if _, paired := m.pairedUnlockedVaultID(ctx, syncDir); paired {
					return rep, errPairedSyncFolderMissingManifest
				}
				if preset.IsEmpty() {
					return rep, ErrSyncLocked
				}
				return rep, nil
			case VaultUnlocked:
				manifest = insp.Manifest
				kr = insp.Keyring
				tempKR = insp.Keyring
			default:
				if insp.Keyring != nil {
					insp.Keyring.zeroize()
				}
				return rep, ErrSyncLocked
			}
		}
	} else {
		manifest, kr, err = m.ensureActiveKeyringLocked(ctx, tr)
		if err != nil {
			if errors.Is(err, ErrSyncLocked) {
				vid := ""
				if manifest != nil {
					vid = manifest.VaultID
				}
				m.setLockedState(vid)
				return rep, ErrSyncLocked
			}
			m.recordErrorLocked(err)
			return rep, err
		}
	}

	// 1. Load and authenticate all valid decryptable .motesnap snapshots.
	validSnaps, err := loadValidGCSnapshots(ctx, tr, manifest.VaultID, kr)
	if err != nil {
		return rep, err
	}

	// 2. Load and authenticate all valid decryptable .moteop chunks across devices.
	allChunks, err := loadValidGCChunks(ctx, tr, manifest.VaultID, kr)
	if err != nil {
		return rep, err
	}

	// 3. Ensure at least one compacted snapshot covers current state when chunks exist without any valid snapshot.
	if len(validSnaps) == 0 && len(allChunks) > 0 && !opts.DryRun {
		appliedMap, aErr := m.store.ListSyncAppliedFiles(ctx)
		if aErr != nil {
			return rep, aErr
		}
		hasUnapplied := false
		for _, ch := range allChunks {
			if _, ok := appliedMap[ch.deviceID+"/"+ch.fileName]; !ok {
				hasUnapplied = true
				break
			}
		}
		if hasUnapplied {
			if _, pErr := m.pullRemoteLocked(ctx, tr, manifest.VaultID, kr, &SyncReport{}, newChunkListingCache(tr), nil); pErr != nil {
				return rep, pErr
			}
		}

		snapName, frame, shaHex, snapHLC, snapWatermarks, cErr := encodeEncryptedSnapshotFromStore(ctx, m.store, manifest.VaultID, m.deviceID, kr)
		if cErr != nil {
			return rep, cErr
		}
		if wErr := tr.WriteSnapshot(ctx, snapName, frame); wErr != nil {
			return rep, wErr
		}
		prevWMRaw, _ := m.store.GetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks)
		mergedWM := mergeSnapshotWatermarks(parseSnapshotWatermarks(prevWMRaw), snapWatermarks)
		mergedWMRaw, _ := encodeSnapshotWatermarks(mergedWM)
		if txErr := m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
			syncTx := tx.(db.TxSyncOps)
			if err := syncTx.MarkSyncFileApplied(ctx, "_snapshots", snapName, shaHex, time.Now().UnixMilli()); err != nil {
				return err
			}
			if err := syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC, snapHLC); err != nil {
				return err
			}
			if mergedWMRaw != "" {
				if err := syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks, mergedWMRaw); err != nil {
					return err
				}
			}
			return nil
		}); txErr != nil {
			return rep, txErr
		}

		compactedDoc, _, dErr := decodeVerifiedSnapshot(frame, snapName, manifest.VaultID, kr)
		if dErr != nil {
			return rep, dErr
		}
		validSnaps = append(validSnaps, loadedGCSnapshot{
			fileName: snapName,
			size:     int64(len(frame)),
			shaHex:   shaHex,
			doc:      compactedDoc,
		})
		rep.SnapshotCompacted = true
	}

	// 4. Retain at least the newest KeepSnapshots valid snapshots (never deleting all snapshots).
	var (
		retainedSnaps []loadedGCSnapshot
		toDeleteSnaps []loadedGCSnapshot
	)
	if len(validSnaps) > 0 {
		retainCount := min(len(validSnaps), keepSnaps)
		cutoff := len(validSnaps) - retainCount
		toDeleteSnaps = validSnaps[:cutoff]
		retainedSnaps = validSnaps[cutoff:]
	}

	rep.RetainedSnapshots = len(retainedSnaps)
	rep.DeletedSnapshots = len(toDeleteSnaps)
	for _, sn := range toDeleteSnaps {
		if !opts.DryRun {
			if err := gcTr.deleteSnapshot(ctx, sn.fileName); err != nil {
				return rep, err
			}
		}
		rep.ReclaimedBytes += sn.size
	}

	// 5. Using the oldest retained valid snapshot (anchorSnap), prune .moteop chunk files ONLY when
	// every OpRecord inside the chunk has HLC <= anchorSnap.SnapshotHLC (and <= watermark if DeviceWatermarks applies).
	retainedChunks := make([]loadedGCChunk, 0, len(allChunks))
	if len(retainedSnaps) > 0 {
		anchorSnap := retainedSnaps[0].doc
		for _, ch := range allChunks {
			if canPruneChunkAgainstAnchor(ch, anchorSnap) {
				if !opts.DryRun {
					if err := gcTr.deleteChunk(ctx, ch.deviceID, ch.fileName); err != nil {
						return rep, err
					}
				}
				rep.DeletedChunks++
				rep.ReclaimedBytes += ch.size
			} else {
				retainedChunks = append(retainedChunks, ch)
			}
		}
	} else {
		retainedChunks = append(retainedChunks, allChunks...)
	}

	// 6. Collect all referenced SHA-256 blob hashes across local DB (live & trashed notes,
	// note revisions, whiteboards, templates), all retained snapshots, and all retained chunks.
	refPlainHashes, err := collectReferencedBlobHashes(ctx, m.store, retainedSnaps, retainedChunks)
	if err != nil {
		return rep, err
	}

	keepRemoteBlobIDs := make(map[string]struct{}, len(refPlainHashes)*2)
	for sha := range refPlainHashes {
		keepRemoteBlobIDs[sha] = struct{}{}
		if obfID, ok := kr.ObfuscateBlobID(sha); ok {
			keepRemoteBlobIDs[obfID] = struct{}{}
		}
	}

	remoteBlobs, err := gcTr.listRemoteBlobs(ctx)
	if err != nil {
		return rep, err
	}
	for _, entry := range remoteBlobs {
		if _, keep := keepRemoteBlobIDs[entry.blobID]; keep {
			continue
		}
		if !opts.DryRun {
			if err := gcTr.deleteRemoteBlob(ctx, entry); err != nil {
				return rep, err
			}
		}
		rep.DeletedBlobs++
		rep.ReclaimedBytes += entry.size
	}

	if !opts.DryRun && rep.DeletedBlobs > 0 {
		m.invalidateBlobCacheLocked()
		// Clean up unreferenced local blob metadata rows (without enqueuing outbox tombstones)
		// so subsequent SyncNow passes do not re-upload garbage-collected orphan blobs.
		if localBlobs, lErr := m.store.ListBlobs(ctx); lErr == nil && len(localBlobs) > 0 {
			var orphanSHAs []string
			for _, b := range localBlobs {
				sha := strings.ToLower(strings.TrimSpace(b.SHA256))
				if _, referenced := refPlainHashes[sha]; !referenced {
					orphanSHAs = append(orphanSHAs, b.SHA256)
				}
			}
			if len(orphanSHAs) > 0 {
				_ = m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
					delTx, ok := tx.(txBlobDeleteSyncOps)
					if !ok {
						return nil
					}
					for _, sha := range orphanSHAs {
						if err := delTx.DeleteBlobRow(ctx, sha); err != nil {
							return err
						}
					}
					return nil
				})
			}
		}
	}

	return rep, nil
}

func loadValidGCSnapshots(ctx context.Context, tr Transport, vaultID string, kr *vaultKeyring) ([]loadedGCSnapshot, error) {
	rawNames, err := tr.ListSnapshots(ctx)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var snaps []loadedGCSnapshot
	for _, name := range rawNames {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if strings.HasPrefix(name, ".") {
			continue
		}
		if _, _, ok := parseSnapshotFileName(name); !ok {
			continue
		}
		raw, rErr := tr.ReadSnapshot(ctx, name)
		if rErr != nil {
			continue
		}
		doc, shaHex, dErr := decodeVerifiedSnapshot(raw, name, vaultID, kr)
		if dErr != nil || doc == nil {
			continue
		}
		snaps = append(snaps, loadedGCSnapshot{
			fileName: name,
			size:     int64(len(raw)),
			shaHex:   shaHex,
			doc:      doc,
		})
	}

	sort.Slice(snaps, func(i, j int) bool {
		if cmp := db.CompareHLC(snaps[i].doc.SnapshotHLC, snaps[j].doc.SnapshotHLC); cmp != 0 {
			return cmp < 0
		}
		return snaps[i].fileName < snaps[j].fileName
	})
	return snaps, nil
}

func loadValidGCChunks(ctx context.Context, tr Transport, vaultID string, kr *vaultKeyring) ([]loadedGCChunk, error) {
	devices, err := tr.ListDevices(ctx)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	sort.Strings(devices)

	var chunks []loadedGCChunk
	for _, devID := range devices {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files, lErr := tr.ListDeviceChunks(ctx, devID)
		if lErr != nil {
			if errors.Is(lErr, os.ErrNotExist) {
				continue
			}
			return nil, lErr
		}
		sort.Strings(files)
		for _, chName := range files {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if strings.HasPrefix(chName, ".") {
				continue
			}
			seq, safeHLC, _, ok := parseChunkFileName(chName)
			if !ok {
				continue
			}
			raw, rErr := tr.ReadChunk(ctx, devID, chName)
			if rErr != nil {
				continue
			}
			ops, _, dErr := decodeVerifiedChunk(raw, chName, vaultID, devID, kr)
			if dErr != nil {
				continue
			}
			chunks = append(chunks, loadedGCChunk{
				deviceID: devID,
				fileName: chName,
				seq:      seq,
				safeHLC:  safeHLC,
				size:     int64(len(raw)),
				ops:      ops,
			})
		}
	}
	return chunks, nil
}

func canPruneChunkAgainstAnchor(ch loadedGCChunk, anchorSnap *SnapshotDoc) bool {
	if anchorSnap == nil {
		return false
	}
	snapHLC := strings.TrimSpace(anchorSnap.SnapshotHLC)
	if snapHLC == "" {
		return false
	}
	if len(anchorSnap.DeviceWatermarks) > 0 {
		wm := anchorSnap.DeviceWatermarks[ch.deviceID]
		if ch.seq == 0 || ch.seq > math.MaxInt64 || int64(ch.seq) > wm {
			return false
		}
	}
	if len(ch.ops) == 0 {
		return ch.safeHLC != "" && db.CompareHLC(ch.safeHLC, snapHLC) <= 0
	}
	for _, op := range ch.ops {
		opHLC := strings.TrimSpace(op.HLC)
		if opHLC == "" || db.CompareHLC(opHLC, snapHLC) > 0 {
			return false
		}
	}
	return true
}

func collectReferencedBlobHashes(ctx context.Context, store *db.SQLStore, retainedSnaps []loadedGCSnapshot, retainedChunks []loadedGCChunk) (map[string]struct{}, error) {
	refs := make(map[string]struct{})
	add := func(raw string) {
		clean := strings.ToLower(strings.TrimSpace(raw))
		if isValidSHA256Hex(clean) {
			refs[clean] = struct{}{}
		}
	}

	if store != nil {
		noteIDs, err := walkNotesBatched(ctx, store, entityNoteBatchSize, func(n model.Note) error {
			extractNoteBlobRefs(n, add)
			return nil
		})
		if err != nil {
			return nil, err
		}
		if err := walkNoteRevisionsByNote(ctx, store, noteIDs, func(rev model.NoteRevision) error {
			extractDocBlobHashes(rev.ContentJSON, add)
			return nil
		}); err != nil {
			return nil, err
		}
		boards, err := store.ListWhiteboards(ctx, true, true)
		if err != nil {
			return nil, err
		}
		for _, wb := range boards {
			extractHex64BlobHashes(wb.SceneJSON, add)
		}
		templates, err := store.ListTemplates(ctx)
		if err != nil {
			return nil, err
		}
		for _, tpl := range templates {
			extractDocBlobHashes(tpl.ContentJSON, add)
		}
	}

	for _, sn := range retainedSnaps {
		if sn.doc == nil {
			continue
		}
		for _, n := range sn.doc.Notes {
			extractNoteBlobRefs(n, add)
		}
		for _, rev := range sn.doc.NoteRevisions {
			extractDocBlobHashes(rev.ContentJSON, add)
		}
		for _, wb := range sn.doc.Whiteboards {
			extractHex64BlobHashes(wb.SceneJSON, add)
		}
		for _, tpl := range sn.doc.Templates {
			extractDocBlobHashes(tpl.ContentJSON, add)
		}
	}

	for _, ch := range retainedChunks {
		for _, op := range ch.ops {
			if op.OpType != db.SyncOpUpsert || len(op.Payload) == 0 {
				continue
			}
			switch op.EntityType {
			case db.SyncEntityNote:
				var n model.Note
				if json.Unmarshal(op.Payload, &n) == nil {
					extractNoteBlobRefs(n, add)
				}
			case db.SyncEntityNoteRevision:
				var rev model.NoteRevision
				if json.Unmarshal(op.Payload, &rev) == nil {
					extractDocBlobHashes(rev.ContentJSON, add)
				}
			case db.SyncEntityWhiteboard:
				var wb model.Whiteboard
				if json.Unmarshal(op.Payload, &wb) == nil {
					extractHex64BlobHashes(wb.SceneJSON, add)
				}
			case db.SyncEntityTemplate:
				var tpl model.Template
				if json.Unmarshal(op.Payload, &tpl) == nil {
					extractDocBlobHashes(tpl.ContentJSON, add)
				}
			}
		}
	}

	return refs, nil
}

func extractNoteBlobRefs(n model.Note, add func(string)) {
	add(n.CoverBlobHash)
	extractDocBlobHashes(n.ContentJSON, add)
}

func extractDocBlobHashes(docJSON []byte, add func(string)) {
	if len(docJSON) == 0 {
		return
	}
	_, _, cover, blobs := tiptap.ExtractProjection(docJSON)
	add(cover)
	for _, b := range blobs {
		add(b)
	}
	for _, h := range tiptap.ExtractHTMLAssetHashes(string(docJSON)) {
		add(h)
	}
}

// extractHex64BlobHashes scans raw JSON bytes for standalone 64-character hex SHA-256 digests
// (not part of longer hex strings).
func extractHex64BlobHashes(raw []byte, add func(string)) {
	n := len(raw)
	i := 0
	for i < n {
		if !isASCIIHexByte(raw[i]) {
			i++
			continue
		}
		start := i
		for i < n && isASCIIHexByte(raw[i]) {
			i++
		}
		if i-start == 64 {
			add(string(raw[start:i]))
		}
	}
}

func isASCIIHexByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
