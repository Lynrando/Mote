package syncfolder

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type faultBlobTransport struct {
	inner Transport

	mu               sync.Mutex
	failWriteBlobIDs map[string]error
	failOpenBlobIDs  map[string]error
	failStatBlobIDs  map[string]error
	statCallsByID    map[string]int
}

func newFaultBlobTransport(inner Transport) *faultBlobTransport {
	return &faultBlobTransport{
		inner:            inner,
		failWriteBlobIDs: make(map[string]error),
		failOpenBlobIDs:  make(map[string]error),
		failStatBlobIDs:  make(map[string]error),
		statCallsByID:    make(map[string]int),
	}
}

func (f *faultBlobTransport) EnsureLayout(ctx context.Context) error {
	return f.inner.EnsureLayout(ctx)
}
func (f *faultBlobTransport) ReadManifest(ctx context.Context) ([]byte, error) {
	return f.inner.ReadManifest(ctx)
}
func (f *faultBlobTransport) WriteManifest(ctx context.Context, data []byte) error {
	return f.inner.WriteManifest(ctx, data)
}
func (f *faultBlobTransport) HasAnySyncArtifacts(ctx context.Context) (bool, error) {
	return f.inner.HasAnySyncArtifacts(ctx)
}
func (f *faultBlobTransport) ListDevices(ctx context.Context) ([]string, error) {
	return f.inner.ListDevices(ctx)
}
func (f *faultBlobTransport) ListDeviceChunks(ctx context.Context, deviceID string) ([]string, error) {
	return f.inner.ListDeviceChunks(ctx, deviceID)
}
func (f *faultBlobTransport) ReadChunk(ctx context.Context, deviceID, fileName string) ([]byte, error) {
	return f.inner.ReadChunk(ctx, deviceID, fileName)
}
func (f *faultBlobTransport) WriteChunk(ctx context.Context, deviceID, fileName string, data []byte) error {
	return f.inner.WriteChunk(ctx, deviceID, fileName, data)
}
func (f *faultBlobTransport) ListSnapshots(ctx context.Context) ([]string, error) {
	return f.inner.ListSnapshots(ctx)
}
func (f *faultBlobTransport) ReadSnapshot(ctx context.Context, fileName string) ([]byte, error) {
	return f.inner.ReadSnapshot(ctx, fileName)
}
func (f *faultBlobTransport) WriteSnapshot(ctx context.Context, fileName string, data []byte) error {
	return f.inner.WriteSnapshot(ctx, fileName, data)
}
func (f *faultBlobTransport) StatBlob(ctx context.Context, blobIDHex string) (bool, error) {
	f.mu.Lock()
	f.statCallsByID[blobIDHex]++
	err := f.failStatBlobIDs[blobIDHex]
	f.mu.Unlock()
	if err != nil {
		return false, err
	}
	return f.inner.StatBlob(ctx, blobIDHex)
}
func (f *faultBlobTransport) OpenBlob(ctx context.Context, blobIDHex string) (io.ReadCloser, error) {
	f.mu.Lock()
	err := f.failOpenBlobIDs[blobIDHex]
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return f.inner.OpenBlob(ctx, blobIDHex)
}
func (f *faultBlobTransport) WriteBlobStream(ctx context.Context, blobIDHex string, writeFn func(w io.Writer) error) error {
	f.mu.Lock()
	err := f.failWriteBlobIDs[blobIDHex]
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.inner.WriteBlobStream(ctx, blobIDHex, writeFn)
}

func makeInlineCommentDoc(threadID, prefix, quoted, suffix string) json.RawMessage {
	content := make([]map[string]any, 0, 3)
	if prefix != "" {
		content = append(content, map[string]any{"type": "text", "text": prefix})
	}
	if quoted != "" {
		content = append(content, map[string]any{
			"type": "text",
			"text": quoted,
			"marks": []map[string]any{
				{"type": "comment", "attrs": map[string]any{"threadId": threadID}},
			},
		})
	}
	if suffix != "" {
		content = append(content, map[string]any{"type": "text", "text": suffix})
	}
	doc := map[string]any{
		"type": "doc",
		"content": []map[string]any{
			{"type": "paragraph", "content": content},
		},
	}
	raw, _ := json.Marshal(doc)
	return raw
}

func TestSyncSnapshotWatermarksApplyDelayedOfflineChunkAndSkipCovered(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "watermark-passphrase-1234"
	syncDir := filepath.Join(t.TempDir(), "WatermarkVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 1)

	nInit, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Init", Content: "Shared base"})
	if err != nil {
		t.Fatalf("CreateNote init: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 1: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 1: %v", err)
	}

	// Device A writes chunk 2 with an EARLIER HLC, then we hold that file back (simulating delayed offline cloud upload).
	nDelayed, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Delayed Offline Note", Content: "Must NOT be dropped!"})
	if err != nil {
		t.Fatalf("CreateNote delayed: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 2: %v", err)
	}
	devADir := filepath.Join(syncDir, "ops", "dev_a")
	entriesA, err := os.ReadDir(devADir)
	if err != nil || len(entriesA) != 2 {
		t.Fatalf("expected 2 chunks in ops/dev_a, got %d err=%v", len(entriesA), err)
	}
	var chunk1Name, chunk2Name string
	for _, e := range entriesA {
		seq, _, _, ok := parseChunkFileName(e.Name())
		if !ok {
			continue
		}
		if seq == 1 {
			chunk1Name = e.Name()
		} else if seq == 2 {
			chunk2Name = e.Name()
		}
	}
	if chunk1Name == "" || chunk2Name == "" {
		t.Fatalf("expected seq 1 and seq 2 chunks, got %q %q", chunk1Name, chunk2Name)
	}
	delayedHoldPath := filepath.Join(t.TempDir(), chunk2Name)
	if err := os.Rename(filepath.Join(devADir, chunk2Name), delayedHoldPath); err != nil {
		t.Fatalf("hold back chunk 2: %v", err)
	}

	// Device B advances clock past chunk 2, creates a note, and compacts a snapshot whose SnapshotHLC > chunk2.HLC
	// while DeviceWatermarks["dev_a"] == 1 (chunk 2 is NOT included!).
	time.Sleep(15 * time.Millisecond)
	nB, err := devB.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Note B", Content: "Compacts snapshot"})
	if err != nil {
		t.Fatalf("CreateNote B: %v", err)
	}
	repB, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB sync 2: %v", err)
	}
	if !repB.SnapshotWritten {
		t.Fatalf("expected devB to write snapshot, got %+v", repB)
	}

	// Verify chunk 2's HLC is strictly earlier than devB's compacted snapshot HLC.
	_, chunk2HLC, _, _ := parseChunkFileName(chunk2Name)
	snapHLC, _ := devB.store.GetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC)
	if db.CompareHLC(chunk2HLC, snapHLC) >= 0 {
		t.Fatalf("test invariant failed: expected chunk2 HLC %s < snap HLC %s", chunk2HLC, snapHLC)
	}

	// Now verify contiguous watermark computation with an out-of-order gap (seq 1 & 3 applied, seq 2 missing -> watermark 1!).
	if err := devB.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
		return tx.(db.TxSyncOps).MarkSyncFileApplied(ctx, "dev_a", "000003_9999999999999-0000-dev_a_12345678.moteop", strings.Repeat("a", 64), time.Now().UnixMilli())
	}); err != nil {
		t.Fatalf("seed gap seq 3: %v", err)
	}
	gapWM, err := computeSnapshotDeviceWatermarks(ctx, devB.store, "dev_b")
	if err != nil {
		t.Fatalf("computeSnapshotDeviceWatermarks: %v", err)
	}
	if gapWM["dev_a"] != 1 {
		t.Fatalf("expected contiguous watermark for dev_a == 1 with seq 2 missing (seq 3 applied), got %d (full=%v)", gapWM["dev_a"], gapWM)
	}

	// Now delayed chunk 2 finally arrives in the sync folder (while snapshot still has dev_a watermark == 1)!
	if err := os.Rename(delayedHoldPath, filepath.Join(devADir, chunk2Name)); err != nil {
		t.Fatalf("restore delayed chunk 2: %v", err)
	}

	// Brand-new Device C joins against the watermark=1 snapshot: skips covered seq 1 chunk as subsumed-by-snapshot,
	// AND still applies delayed seq 2 chunk even though chunk2.HLC < snap.SnapshotHLC!
	devC := newE2EEDevice(t, "dev_c", syncDir, pass, fastKDF, 200)
	repC, err := devC.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devC sync: %v", err)
	}
	if repC.PulledSnapshots != 1 || repC.PulledChunks != 1 || repC.ConflictsSaved != 0 {
		t.Fatalf("expected devC to pull 1 snapshot + 1 delayed chunk with 0 conflicts, got %+v", repC)
	}
	for _, id := range []string{nInit.ID, nB.ID, nDelayed.ID} {
		if _, err := devC.ops.GetNote(ctx, id); err != nil {
			t.Fatalf("expected note %s hydrated on devC: %v", id, err)
		}
	}
	appliedC, err := devC.store.ListSyncAppliedFiles(ctx)
	if err != nil {
		t.Fatalf("devC ListSyncAppliedFiles: %v", err)
	}
	if got := appliedC["dev_a/"+chunk1Name].SHA256; got != "subsumed-by-snapshot" {
		t.Fatalf("expected covered chunk 1 marked subsumed-by-snapshot on devC, got %q", got)
	}
	if got := appliedC["dev_a/"+chunk2Name].SHA256; got == "" || got == "subsumed-by-snapshot" {
		t.Fatalf("expected delayed chunk 2 actually applied with real SHA-256 on devC, got %q", got)
	}

	// Existing Device B (which compacted the snapshot) must also apply delayed chunk 2 (NOT drop it!).
	repB3, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB sync 3: %v", err)
	}
	if repB3.PulledChunks != 1 {
		t.Fatalf("expected devB to pull delayed chunk 2, got %+v", repB3)
	}
	if got, err := devB.ops.GetNote(ctx, nDelayed.ID); err != nil || got.Title != "Delayed Offline Note" {
		t.Fatalf("delayed note missing on devB: got=%+v err=%v", got, err)
	}
}

func TestSyncLegacySnapshotWithoutWatermarksDoesNotDropOlderChunks(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "legacy-snap-passphrase-123"
	syncDir := filepath.Join(t.TempDir(), "LegacySnapVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

	nA, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "From A", Content: "v1"})
	if err != nil {
		t.Fatalf("CreateNote A: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 1: %v", err)
	}
	v2 := "v2 from A"
	if _, err := devA.ops.UpdateNote(ctx, nA.ID, noteops.UpdateNoteInput{Content: &v2}); err != nil {
		t.Fatalf("UpdateNote A v2: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 2: %v", err)
	}

	// Hold devB's chunk aside while building a v0.0.13-style snapshot on devA (DeviceWatermarks == nil).
	nB, err := devB.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "From B Earlier", Content: "Older than legacy snap"})
	if err != nil {
		t.Fatalf("CreateNote B: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync: %v", err)
	}

	time.Sleep(15 * time.Millisecond)
	devA.mgr.syncMu.Lock()
	manifest, kr, err := devA.mgr.ensureActiveKeyringLocked(ctx, devA.mgr.transport)
	if err != nil {
		devA.mgr.syncMu.Unlock()
		t.Fatalf("ensureActiveKeyringLocked: %v", err)
	}
	legacySnap, err := buildSnapshotDoc(ctx, devA.store, manifest.VaultID, "dev_a")
	if err != nil {
		devA.mgr.syncMu.Unlock()
		t.Fatalf("buildSnapshotDoc: %v", err)
	}
	// Simulate v0.0.13 snapshot format: no DeviceWatermarks, NoteRevisions, or WorkspacePrefs.
	legacySnap.DeviceWatermarks = nil
	legacySnap.NoteRevisions = nil
	legacySnap.WorkspacePrefs = nil
	snapName, snapFrame, _, err := encodeEncryptedSnapshot(*legacySnap, kr)
	if err != nil {
		devA.mgr.syncMu.Unlock()
		t.Fatalf("encodeEncryptedSnapshot: %v", err)
	}
	if err := devA.mgr.transport.WriteSnapshot(ctx, snapName, snapFrame); err != nil {
		devA.mgr.syncMu.Unlock()
		t.Fatalf("WriteSnapshot: %v", err)
	}
	devA.mgr.syncMu.Unlock()

	// Fresh Device C applies legacy snapshot AND must NOT drop devB's older chunk or create bogus same-device conflicts on devA's v1 chunk.
	devC := newE2EEDevice(t, "dev_c", syncDir, pass, fastKDF, 200)
	repC, err := devC.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devC SyncNow: %v", err)
	}
	if repC.PulledSnapshots != 1 {
		t.Fatalf("expected 1 legacy snapshot pulled, got %+v", repC)
	}
	if repC.ConflictsSaved != 0 {
		t.Fatalf("expected 0 bogus conflicts when replaying same-device earlier chunk after legacy snapshot, got %+v", repC)
	}
	gotA, err := devC.ops.GetNote(ctx, nA.ID)
	if err != nil || gotA.PlainText != "v2 from A" {
		t.Fatalf("expected nA at v2 on devC, got %+v err=%v", gotA, err)
	}
	gotB, err := devC.ops.GetNote(ctx, nB.ID)
	if err != nil || gotB.Title != "From B Earlier" {
		t.Fatalf("expected older nB chunk preserved with legacy snapshot, got %+v err=%v", gotB, err)
	}
}

func TestSyncNoteRevisionsConflictDeterministicAndPruneTombstone(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "note-rev-passphrase-12345"
	syncDir := filepath.Join(t.TempDir(), "NoteRevVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

	note, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Versioned Doc", Content: "Base body"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	now := time.Now().UnixMilli()
	rev1ID := model.NewUUIDv7()
	rev2ID := model.NewUUIDv7()
	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.InsertNoteRevision(ctx, model.NoteRevision{
			ID:          rev1ID,
			NoteID:      note.ID,
			Title:       "Versioned Doc",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Manual rev one"}]}]}`),
			PlainText:   "Manual rev one",
			Reason:      "manual",
			CreatedAt:   now + 1,
		}); err != nil {
			return err
		}
		return tx.InsertNoteRevision(ctx, model.NoteRevision{
			ID:          rev2ID,
			NoteID:      note.ID,
			Title:       "Versioned Doc",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Manual rev two"}]}]}`),
			PlainText:   "Manual rev two",
			Reason:      "manual",
			CreatedAt:   now + 2,
		})
	}); err != nil {
		t.Fatalf("insert revisions: %v", err)
	}

	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 1: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 1: %v", err)
	}

	// Verify revisions synced and PlainText was recomputed on devB.
	revsB, err := devB.store.ListNoteRevisions(ctx, note.ID, 20)
	if err != nil {
		t.Fatalf("devB ListNoteRevisions: %v", err)
	}
	revByID := make(map[string]model.NoteRevision, len(revsB))
	for _, r := range revsB {
		revByID[r.ID] = r
	}
	if revByID[rev1ID].PlainText != "Manual rev one" || revByID[rev2ID].PlainText != "Manual rev two" {
		t.Fatalf("expected synced revisions with recomputed PlainText on devB, got %+v", revsB)
	}

	// Verify snapshot strips PlainText from Note and NoteRevision entries when ContentJSON is non-empty.
	snapDoc, err := buildSnapshotDoc(ctx, devA.store, "v", "dev_a")
	if err != nil {
		t.Fatalf("buildSnapshotDoc: %v", err)
	}
	for _, n := range snapDoc.Notes {
		if n.ID == note.ID && n.PlainText != "" {
			t.Fatalf("expected snapshot Note.PlainText stripped, got %q", n.PlainText)
		}
	}
	for _, r := range snapDoc.NoteRevisions {
		if (r.ID == rev1ID || r.ID == rev2ID) && r.PlainText != "" {
			t.Fatalf("expected snapshot NoteRevision.PlainText stripped, got %q", r.PlainText)
		}
	}

	// Concurrent offline edits on A and B -> deterministic single sync_conflict revision synced to both devices!
	bodyA := "Concurrent edit from A"
	if _, err := devA.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Content: &bodyA}); err != nil {
		t.Fatalf("devA UpdateNote: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	bodyB := "Concurrent edit from B"
	if _, err := devB.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Content: &bodyB}); err != nil {
		t.Fatalf("devB UpdateNote: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync conflict push: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync conflict merge: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync conflict pull: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync final: %v", err)
	}

	var conflictsA, conflictsB []model.NoteRevision
	allA, _ := devA.store.ListNoteRevisions(ctx, note.ID, 50)
	allB, _ := devB.store.ListNoteRevisions(ctx, note.ID, 50)
	for _, r := range allA {
		if r.Reason == "sync_conflict" {
			conflictsA = append(conflictsA, r)
		}
	}
	for _, r := range allB {
		if r.Reason == "sync_conflict" {
			conflictsB = append(conflictsB, r)
		}
	}
	if len(conflictsA) != 1 || len(conflictsB) != 1 {
		t.Fatalf("expected exactly 1 deterministic sync_conflict revision on both devices; A=%d B=%d", len(conflictsA), len(conflictsB))
	}
	if conflictsA[0].ID != conflictsB[0].ID || !strings.HasPrefix(conflictsA[0].ID, "conflict_") {
		t.Fatalf("expected matching deterministic conflict_ IDs, got A=%q B=%q", conflictsA[0].ID, conflictsB[0].ID)
	}

	// Brand-new Device C also receives the synced conflict revision!
	devC := newE2EEDevice(t, "dev_c", syncDir, pass, fastKDF, 200)
	if _, err := devC.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devC sync: %v", err)
	}
	allC, _ := devC.store.ListNoteRevisions(ctx, note.ID, 50)
	foundOnC := false
	for _, r := range allC {
		if r.ID == conflictsA[0].ID {
			foundOnC = true
			break
		}
	}
	if !foundOnC {
		t.Fatalf("expected conflict revision %q synced to devC, got %+v", conflictsA[0].ID, allC)
	}

	// PruneNoteRevisions(keep=1) on Device A -> tombstones propagate and prune old revisions on Device B!
	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.PruneNoteRevisions(ctx, note.ID, 1)
	}); err != nil {
		t.Fatalf("PruneNoteRevisions: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync prune: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync prune: %v", err)
	}
	afterA, _ := devA.store.ListNoteRevisions(ctx, note.ID, 50)
	afterB, _ := devB.store.ListNoteRevisions(ctx, note.ID, 50)
	if len(afterA) != 1 || len(afterB) != 1 || afterA[0].ID != afterB[0].ID {
		t.Fatalf("expected prune tombstones to leave same 1 revision on both devices: A=%+v B=%+v", afterA, afterB)
	}

	// Out-of-order note_revision defers cleanly when parent note hasn't arrived yet.
	orphanNote, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Deferred Parent", Content: "Parent"})
	if err != nil {
		t.Fatalf("CreateNote orphan parent: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync parent: %v", err)
	}
	devADir := filepath.Join(syncDir, "ops", "dev_a")
	aFiles, _ := os.ReadDir(devADir)
	sort.Slice(aFiles, func(i, j int) bool { return aFiles[i].Name() < aFiles[j].Name() })
	parentChunk := aFiles[len(aFiles)-1].Name()
	heldParent := filepath.Join(t.TempDir(), parentChunk)
	if err := os.Rename(filepath.Join(devADir, parentChunk), heldParent); err != nil {
		t.Fatalf("hide parent chunk: %v", err)
	}
	deferredRevID := model.NewUUIDv7()
	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.InsertNoteRevision(ctx, model.NoteRevision{
			ID:          deferredRevID,
			NoteID:      orphanNote.ID,
			Title:       "Deferred Parent",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Arrived early"}]}]}`),
			Reason:      "manual",
			CreatedAt:   time.Now().UnixMilli(),
		})
	}); err != nil {
		t.Fatalf("insert deferred revision: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync deferred rev: %v", err)
	}
	repDef, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB sync with missing parent note should defer, got err: %v", err)
	}
	if repDef.SkippedMalformed < 1 {
		t.Fatalf("expected deferred revision counted in SkippedMalformed, got %+v", repDef)
	}
	if err := os.Rename(heldParent, filepath.Join(devADir, parentChunk)); err != nil {
		t.Fatalf("restore parent chunk: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync after parent restored: %v", err)
	}
	revsOrphan, _ := devB.store.ListNoteRevisions(ctx, orphanNote.ID, 10)
	if len(revsOrphan) != 1 || revsOrphan[0].ID != deferredRevID || revsOrphan[0].PlainText != "Arrived early" {
		t.Fatalf("expected deferred revision applied once parent arrived, got %+v", revsOrphan)
	}
}

func TestSyncWorkspacePrefsRoundTripConflictFreeAndTombstone(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "workspace-prefs-pass-1234"
	syncDir := filepath.Join(t.TempDir(), "PrefsVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 1)

	widthKey := model.PrefKeyNotePageWidthPrefix + "note_123"
	if _, err := devA.ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: widthKey, ValueJSON: `"wide"`},
		{Key: model.PrefKeyHomeNoteID, ValueJSON: `"note_home_a"`},
	}, nil); err != nil {
		t.Fatalf("devA ApplyWorkspacePrefChanges: %v", err)
	}
	// Concurrent write to a disjoint key on Device B -> merges conflict-free!
	if _, err := devB.ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyManualOrder, ValueJSON: `["f1","n2"]`},
	}, nil); err != nil {
		t.Fatalf("devB ApplyWorkspacePrefChanges: %v", err)
	}

	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 1: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 1: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 2: %v", err)
	}

	for name, dev := range map[string]*e2eeDevice{"devA": devA, "devB": devB} {
		prefs, err := dev.ops.ListWorkspacePrefs(ctx)
		if err != nil {
			t.Fatalf("%s ListWorkspacePrefs: %v", name, err)
		}
		if prefs[widthKey].ValueJSON != `"wide"` ||
			prefs[model.PrefKeyHomeNoteID].ValueJSON != `"note_home_a"` ||
			prefs[model.PrefKeyManualOrder].ValueJSON != `["f1","n2"]` {
			t.Fatalf("%s unexpected merged prefs: %+v", name, prefs)
		}
	}

	// Delete home_note_id on Device A -> tombstone deletes it on Device B and in Device C's snapshot hydration.
	if _, err := devA.ops.ApplyWorkspacePrefChanges(ctx, nil, []string{model.PrefKeyHomeNoteID}); err != nil {
		t.Fatalf("devA delete pref: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync delete: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync delete: %v", err)
	}
	prefsB, _ := devB.ops.ListWorkspacePrefs(ctx)
	if _, exists := prefsB[model.PrefKeyHomeNoteID]; exists {
		t.Fatalf("expected deleted pref %q removed on devB, got %+v", model.PrefKeyHomeNoteID, prefsB)
	}

	devC := newE2EEDevice(t, "dev_c", syncDir, pass, fastKDF, 200)
	if _, err := devC.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devC sync: %v", err)
	}
	prefsC, _ := devC.ops.ListWorkspacePrefs(ctx)
	if prefsC[widthKey].ValueJSON != `"wide"` || prefsC[model.PrefKeyManualOrder].ValueJSON != `["f1","n2"]` {
		t.Fatalf("expected devC to hydrate surviving prefs via snapshot, got %+v", prefsC)
	}
	if _, exists := prefsC[model.PrefKeyHomeNoteID]; exists {
		t.Fatalf("expected tombstoned pref %q absent on devC, got %+v", model.PrefKeyHomeNoteID, prefsC)
	}
}

func TestSyncBlobTombstoneDeletesRowAndLocalFile(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "blob-tombstone-pass-12345"
	syncDir := filepath.Join(t.TempDir(), "BlobTombstoneVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

	up, err := devA.blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader([]byte("ephemeral-blob-payload-xyz")), nil, nil)
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 1: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 1: %v", err)
	}

	localPathB, ok := localBlobPath(devB.dataDir, up.SHA256)
	if !ok {
		t.Fatalf("invalid localBlobPath for %s", up.SHA256)
	}
	if _, err := os.Stat(localPathB); err != nil {
		t.Fatalf("expected local CAS file on devB before tombstone: %v", err)
	}

	// Hard-delete blob row on Device A -> emits SyncEntityBlob tombstone.
	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.(txBlobDeleteSyncOps).DeleteBlobRow(ctx, up.SHA256)
	}); err != nil {
		t.Fatalf("devA DeleteBlobRow: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 2: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 2: %v", err)
	}

	if got, err := devB.store.GetBlob(ctx, up.SHA256); err != nil || got != nil {
		t.Fatalf("expected blob row deleted on devB, got %+v err=%v", got, err)
	}
	if _, err := os.Stat(localPathB); !os.IsNotExist(err) {
		t.Fatalf("expected local CAS file removed on devB, stat err=%v", err)
	}
	devB.mgr.syncMu.Lock()
	_, stillCached := devB.mgr.syncedBlobs[strings.ToLower(up.SHA256)]
	devB.mgr.syncMu.Unlock()
	if stillCached {
		t.Fatal("expected deleted blob SHA evicted from devB.mgr.syncedBlobs")
	}

	// Subsequent sync must NOT re-pull the deleted blob.
	repB3, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB sync 3: %v", err)
	}
	if repB3.BlobsPulled != 0 {
		t.Fatalf("expected 0 blobs re-pulled after tombstone, got %+v", repB3)
	}
}

func TestSyncConcurrentHiddenAtFailClosedAndCausalUnhide(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "hidden-fail-closed-12345"
	syncDir := filepath.Join(t.TempDir(), "HiddenFailClosedVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

	now := time.Now().UnixMilli()
	fID := model.NewUUIDv7()
	dID := model.NewUUIDv7()
	nID := model.NewUUIDv7()
	wbID := model.NewUUIDv7()

	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertFolder(ctx, model.Folder{ID: fID, Name: "Dir", SortOrder: "001", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, model.Database{ID: dID, Name: "Col", SortOrder: "001", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, model.Note{
			ID: nID, Title: "Doc", ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"initial"}]}]}`),
			CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID: wbID, Title: "Board", SceneJSON: json.RawMessage(model.DefaultWhiteboardSceneJSON),
			CreatedAt: now, UpdatedAt: now,
		})
	}); err != nil {
		t.Fatalf("seed entities: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 1: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 1: %v", err)
	}

	// Device A hides all 4 entities offline (EARLIER HLC).
	hidAtA := now + 500
	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		f, _ := tx.GetFolder(ctx, fID)
		f.HiddenAt = &hidAtA
		f.UpdatedAt = hidAtA
		d, _ := tx.GetDatabase(ctx, dID)
		d.HiddenAt = &hidAtA
		d.UpdatedAt = hidAtA
		n, _ := tx.GetNote(ctx, nID)
		n.HiddenAt = &hidAtA
		n.UpdatedAt = hidAtA
		wb, _ := tx.GetWhiteboard(ctx, wbID)
		wb.HiddenAt = &hidAtA
		wb.UpdatedAt = hidAtA
		if err := tx.UpsertFolder(ctx, *f); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, *d); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, *n); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, *wb)
	}); err != nil {
		t.Fatalf("devA hide: %v", err)
	}

	// Device B concurrently edits metadata/body with HIGHER HLC and HiddenAt == nil!
	time.Sleep(15 * time.Millisecond)
	editAtB := now + 1000
	if err := devB.store.WithTx(ctx, func(tx db.Tx) error {
		f, _ := tx.GetFolder(ctx, fID)
		f.Name = "Dir Renamed By B"
		f.HiddenAt = nil
		f.UpdatedAt = editAtB
		d, _ := tx.GetDatabase(ctx, dID)
		d.Name = "Col Renamed By B"
		d.HiddenAt = nil
		d.UpdatedAt = editAtB
		n, _ := tx.GetNote(ctx, nID)
		n.ContentJSON = json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"edited by B"}]}]}`)
		n.PlainText = "edited by B"
		n.Pinned = true
		n.HiddenAt = nil
		n.UpdatedAt = editAtB
		wb, _ := tx.GetWhiteboard(ctx, wbID)
		wb.Title = "Board Renamed By B"
		wb.HiddenAt = nil
		wb.UpdatedAt = editAtB
		if err := tx.UpsertFolder(ctx, *f); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, *d); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, *n); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, *wb)
	}); err != nil {
		t.Fatalf("devB concurrent edit: %v", err)
	}

	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 2: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 2: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 3: %v", err)
	}

	// BOTH devices must adopt Device B's winning edits AND keep HiddenAt == hidAtA (fail-closed!).
	for label, dev := range map[string]*e2eeDevice{"devA": devA, "devB": devB} {
		f, _ := dev.store.GetFolder(ctx, fID)
		d, _ := dev.store.GetDatabase(ctx, dID)
		n, _ := dev.store.GetNote(ctx, nID)
		wb, _ := dev.store.GetWhiteboard(ctx, wbID)
		if f.HiddenAt == nil || *f.HiddenAt != hidAtA || f.Name != "Dir Renamed By B" {
			t.Fatalf("%s folder did not fail-closed keep HiddenAt: %+v", label, f)
		}
		if d.HiddenAt == nil || *d.HiddenAt != hidAtA || d.Name != "Col Renamed By B" {
			t.Fatalf("%s database did not fail-closed keep HiddenAt: %+v", label, d)
		}
		if n.HiddenAt == nil || *n.HiddenAt != hidAtA || n.PlainText != "edited by B" {
			t.Fatalf("%s note did not fail-closed keep HiddenAt: %+v", label, n)
		}
		if wb.HiddenAt == nil || *wb.HiddenAt != hidAtA || wb.Title != "Board Renamed By B" {
			t.Fatalf("%s whiteboard did not fail-closed keep HiddenAt: %+v", label, wb)
		}
	}

	// Now Device B performs a CAUSAL unhide (BaseHLC == shared winning head) -> MUST unhide on both devices!
	unhideAt := now + 2000
	if err := devB.store.WithTx(ctx, func(tx db.Tx) error {
		f, _ := tx.GetFolder(ctx, fID)
		f.HiddenAt = nil
		f.UpdatedAt = unhideAt
		d, _ := tx.GetDatabase(ctx, dID)
		d.HiddenAt = nil
		d.UpdatedAt = unhideAt
		n, _ := tx.GetNote(ctx, nID)
		n.HiddenAt = nil
		n.UpdatedAt = unhideAt
		wb, _ := tx.GetWhiteboard(ctx, wbID)
		wb.HiddenAt = nil
		wb.UpdatedAt = unhideAt
		if err := tx.UpsertFolder(ctx, *f); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, *d); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, *n); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, *wb)
	}); err != nil {
		t.Fatalf("devB causal unhide: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync unhide: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync unhide: %v", err)
	}
	fA, _ := devA.store.GetFolder(ctx, fID)
	dA, _ := devA.store.GetDatabase(ctx, dID)
	nA, _ := devA.store.GetNote(ctx, nID)
	wbA, _ := devA.store.GetWhiteboard(ctx, wbID)
	if fA.HiddenAt != nil || dA.HiddenAt != nil || nA.HiddenAt != nil || wbA.HiddenAt != nil {
		t.Fatalf("expected causal unhide to clear HiddenAt on devA: f=%v d=%v n=%v wb=%v", fA.HiddenAt, dA.HiddenAt, nA.HiddenAt, wbA.HiddenAt)
	}
}

func TestSyncConcurrentWhiteboardConflictPreservesBackupCopy(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "wb-conflict-passphrase-123"
	syncDir := filepath.Join(t.TempDir(), "WBConflictVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

	folder, err := devA.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Design"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	now := time.Now().UnixMilli()
	wbID := model.NewUUIDv7()
	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID:         wbID,
			FolderID:   &folder.ID,
			Title:      "System Diagram",
			SceneJSON:  json.RawMessage(model.DefaultWhiteboardSceneJSON),
			IsEmbedded: true,
			CreatedAt:  now,
			UpdatedAt:  now,
		})
	}); err != nil {
		t.Fatalf("create whiteboard: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 1: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 1: %v", err)
	}

	sceneA := json.RawMessage(`{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[{"id":"el_a","type":"rect"}]}`)
	sceneB := json.RawMessage(`{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[{"id":"el_b","type":"ellipse"}]}`)
	hidAt := now + 300

	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		wb, _ := tx.GetWhiteboard(ctx, wbID)
		wb.SceneJSON = sceneA
		wb.HiddenAt = &hidAt
		wb.UpdatedAt = hidAt
		return tx.UpsertWhiteboard(ctx, *wb)
	}); err != nil {
		t.Fatalf("devA edit wb: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	if err := devB.store.WithTx(ctx, func(tx db.Tx) error {
		wb, _ := tx.GetWhiteboard(ctx, wbID)
		wb.SceneJSON = sceneB
		wb.UpdatedAt = now + 600
		return tx.UpsertWhiteboard(ctx, *wb)
	}); err != nil {
		t.Fatalf("devB edit wb: %v", err)
	}

	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 2: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 2: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 3: %v", err)
	}

	devC := newE2EEDevice(t, "dev_c", syncDir, pass, fastKDF, 200)
	if _, err := devC.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devC sync: %v", err)
	}

	var backupID string
	for label, dev := range map[string]*e2eeDevice{"devA": devA, "devB": devB, "devC": devC} {
		boards, err := dev.store.ListWhiteboards(ctx, true, true)
		if err != nil {
			t.Fatalf("%s ListWhiteboards: %v", label, err)
		}
		if len(boards) != 2 {
			t.Fatalf("%s expected 2 whiteboards (winner + deterministic conflict copy), got %d: %+v", label, len(boards), boards)
		}
		var winner, backup *model.Whiteboard
		for i := range boards {
			if boards[i].ID == wbID {
				winner = &boards[i]
			} else if strings.HasPrefix(boards[i].ID, "wbconflict_") {
				backup = &boards[i]
			}
		}
		if winner == nil || backup == nil {
			t.Fatalf("%s missing winner or wbconflict_ backup: %+v", label, boards)
		}
		if !jsonBytesEquivalent(winner.SceneJSON, sceneB) {
			t.Fatalf("%s unexpected winner scene: %s", label, string(winner.SceneJSON))
		}
		if !jsonBytesEquivalent(backup.SceneJSON, sceneA) {
			t.Fatalf("%s unexpected backup scene: %s", label, string(backup.SceneJSON))
		}
		if backup.Title != "System Diagram (Conflict)" || backup.IsEmbedded || backup.DeletedAt != nil {
			t.Fatalf("%s unexpected backup metadata: %+v", label, backup)
		}
		if backup.FolderID == nil || *backup.FolderID != folder.ID {
			t.Fatalf("%s expected backup FolderID=%q, got %v", label, folder.ID, backup.FolderID)
		}
		if backup.HiddenAt == nil || *backup.HiddenAt != hidAt {
			t.Fatalf("%s expected backup fail-closed HiddenAt=%d, got %v", label, hidAt, backup.HiddenAt)
		}
		if backupID == "" {
			backupID = backup.ID
		} else if backup.ID != backupID {
			t.Fatalf("%s backup ID mismatch: got %q want %q", label, backup.ID, backupID)
		}
	}
}

func TestSyncConcurrentNoteCommentAnchorReconciliation(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "comment-anchor-pass-12345"

	t.Run("RevivesAnchorDeletedThreadWhenMarkSurvives", func(t *testing.T) {
		syncDir := filepath.Join(t.TempDir(), "CommentReviveVault")
		devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
		devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

		now := time.Now().UnixMilli()
		noteID := model.NewUUIDv7()
		thReviveID := model.NewUUIDv7()
		thManualID := model.NewUUIDv7()
		msgLiveID := model.NewUUIDv7()
		msgOldDelID := model.NewUUIDv7()
		oldDelAt := now - 5000
		manualDelAt := now - 3000

		baseDoc := json.RawMessage(fmt.Sprintf(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Alpha "},{"type":"text","text":"important span","marks":[{"type":"comment","attrs":{"threadId":%q}}]},{"type":"text","text":" and "},{"type":"text","text":"manual span","marks":[{"type":"comment","attrs":{"threadId":%q}}]}]}]}`, thReviveID, thManualID))
		if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
			if err := tx.UpsertNote(ctx, model.Note{
				ID: noteID, Title: "Anchor Doc", ContentJSON: baseDoc, CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				return err
			}
			if err := tx.UpsertCommentThread(ctx, model.CommentThread{
				ID: thReviveID, NoteID: noteID, Scope: model.CommentScopeInline, QuoteText: "important span",
				ResolvedBy: "alice", CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				return err
			}
			if err := tx.UpsertCommentMessage(ctx, model.CommentMessage{
				ID: msgLiveID, ThreadID: thReviveID, Author: "alice", Body: "Keep me!", CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				return err
			}
			if err := tx.UpsertCommentMessage(ctx, model.CommentMessage{
				ID: msgOldDelID, ThreadID: thReviveID, Author: "alice", Body: "Manually deleted earlier",
				CreatedAt: now - 6000, UpdatedAt: oldDelAt, DeletedAt: &oldDelAt,
			}); err != nil {
				return err
			}
			return tx.UpsertCommentThread(ctx, model.CommentThread{
				ID: thManualID, NoteID: noteID, Scope: model.CommentScopeInline, QuoteText: "manual span",
				ResolvedBy: "bob", CreatedAt: now - 4000, UpdatedAt: manualDelAt, DeletedAt: &manualDelAt,
			})
		}); err != nil {
			t.Fatalf("seed note+comments: %v", err)
		}
		_, _ = devA.mgr.SyncNow(ctx)
		_, _ = devB.mgr.SyncNow(ctx)

		// Device A deletes highlighted span -> soft-deletes thRevive & msgLive with __mote_anchor_deleted__: sentinel.
		anchorDelAt := now + 500
		if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
			n, _ := tx.GetNote(ctx, noteID)
			n.ContentJSON = json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Alpha removed"}]}]}`)
			n.UpdatedAt = anchorDelAt
			if err := tx.UpsertNote(ctx, *n); err != nil {
				return err
			}
			th, _ := tx.GetCommentThread(ctx, thReviveID)
			th.ResolvedBy = anchorDeletedResolvedByPrefix + "alice"
			th.DeletedAt = &anchorDelAt
			th.UpdatedAt = anchorDelAt
			if err := tx.UpsertCommentThread(ctx, *th); err != nil {
				return err
			}
			m, _ := tx.GetCommentMessage(ctx, msgLiveID)
			m.DeletedAt = &anchorDelAt
			m.UpdatedAt = anchorDelAt
			return tx.UpsertCommentMessage(ctx, *m)
		}); err != nil {
			t.Fatalf("devA delete span: %v", err)
		}

		// Device B concurrently edits text while KEEPING both marks (higher HLC -> wins!).
		time.Sleep(15 * time.Millisecond)
		winDoc := json.RawMessage(fmt.Sprintf(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Beta "},{"type":"text","text":"important span","marks":[{"type":"comment","attrs":{"threadId":%q}}]},{"type":"text","text":" and "},{"type":"text","text":"manual span","marks":[{"type":"comment","attrs":{"threadId":%q}}]}]}]}`, thReviveID, thManualID))
		if err := devB.store.WithTx(ctx, func(tx db.Tx) error {
			n, _ := tx.GetNote(ctx, noteID)
			n.ContentJSON = winDoc
			n.UpdatedAt = now + 1000
			return tx.UpsertNote(ctx, *n)
		}); err != nil {
			t.Fatalf("devB concurrent edit: %v", err)
		}

		if _, err := devA.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devA sync 2: %v", err)
		}
		if _, err := devB.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devB sync 2: %v", err)
		}
		if _, err := devA.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devA sync 3: %v", err)
		}

		for label, dev := range map[string]*e2eeDevice{"devA": devA, "devB": devB} {
			thR, _ := dev.store.GetCommentThread(ctx, thReviveID)
			if thR == nil || thR.DeletedAt != nil || thR.ResolvedBy != "alice" {
				t.Fatalf("%s expected anchor-deleted thread revived with sentinel stripped, got %+v", label, thR)
			}
			mLive, _ := dev.store.GetCommentMessage(ctx, msgLiveID)
			if mLive == nil || mLive.DeletedAt != nil {
				t.Fatalf("%s expected same-timestamp message revived, got %+v", label, mLive)
			}
			mOld, _ := dev.store.GetCommentMessage(ctx, msgOldDelID)
			if mOld == nil || mOld.DeletedAt == nil || *mOld.DeletedAt != oldDelAt {
				t.Fatalf("%s expected previously deleted message to stay deleted, got %+v", label, mOld)
			}
			thM, _ := dev.store.GetCommentThread(ctx, thManualID)
			if thM == nil || thM.DeletedAt == nil {
				t.Fatalf("%s manually deleted thread must NOT be revived, got %+v", label, thM)
			}
		}
	})

	t.Run("SoftDeletesOrphanedActiveInlineThreadWhenMarkRemoved", func(t *testing.T) {
		syncDir := filepath.Join(t.TempDir(), "CommentOrphanVault")
		devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
		devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

		note, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Orphan Doc", Content: "Hello world"})
		if err != nil {
			t.Fatalf("CreateNote: %v", err)
		}
		_, _ = devA.mgr.SyncNow(ctx)
		_, _ = devB.mgr.SyncNow(ctx)

		now := time.Now().UnixMilli()
		thID := model.NewUUIDv7()
		msgID := model.NewUUIDv7()
		// Device A adds an inline comment offline (earlier HLC).
		if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
			n, _ := tx.GetNote(ctx, note.ID)
			n.ContentJSON = makeInlineCommentDoc(thID, "Hello ", "world", "!")
			n.UpdatedAt = now + 200
			if err := tx.UpsertNote(ctx, *n); err != nil {
				return err
			}
			if err := tx.UpsertCommentThread(ctx, model.CommentThread{
				ID: thID, NoteID: note.ID, Scope: model.CommentScopeInline, QuoteText: "world",
				CreatedAt: now + 200, UpdatedAt: now + 200,
			}); err != nil {
				return err
			}
			return tx.UpsertCommentMessage(ctx, model.CommentMessage{
				ID: msgID, ThreadID: thID, Author: "You", Body: "Inline note",
				CreatedAt: now + 200, UpdatedAt: now + 200,
			})
		}); err != nil {
			t.Fatalf("devA add inline comment: %v", err)
		}

		// Device B concurrently replaces body WITHOUT the comment mark (higher HLC -> wins!).
		time.Sleep(15 * time.Millisecond)
		newBody := "Completely rewritten body"
		if _, err := devB.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Content: &newBody}); err != nil {
			t.Fatalf("devB rewrite: %v", err)
		}

		if _, err := devA.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devA sync 2: %v", err)
		}
		if _, err := devB.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devB sync 2: %v", err)
		}
		if _, err := devA.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devA sync 3: %v", err)
		}

		for label, dev := range map[string]*e2eeDevice{"devA": devA, "devB": devB} {
			th, _ := dev.store.GetCommentThread(ctx, thID)
			if th == nil || th.DeletedAt == nil || !strings.HasPrefix(th.ResolvedBy, anchorDeletedResolvedByPrefix) {
				t.Fatalf("%s expected orphaned inline thread auto-soft-deleted with sentinel, got %+v", label, th)
			}
			m, _ := dev.store.GetCommentMessage(ctx, msgID)
			if m == nil || m.DeletedAt == nil || *m.DeletedAt != *th.DeletedAt {
				t.Fatalf("%s expected message soft-deleted with matching timestamp, got %+v (thread del=%v)", label, m, th.DeletedAt)
			}
		}
	})
}

func TestSyncExplicitCoverBlobHashClearPreserved(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "cover-clear-passphrase-123"
	syncDir := filepath.Join(t.TempDir(), "CoverClearVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

	imgSum := sha256.Sum256([]byte("inline-image"))
	imgSHA := hex.EncodeToString(imgSum[:])
	docWithImage := json.RawMessage(fmt.Sprintf(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Look at this photo"}]},{"type":"image","attrs":{"src":"/api/v1/blobs/%s","blobHash":%q}}]}`, imgSHA, imgSHA))

	now := time.Now().UnixMilli()
	noteID := model.NewUUIDv7()
	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:            noteID,
			Title:         "Photo Note",
			ContentJSON:   docWithImage,
			PlainText:     "Look at this photo",
			Excerpt:       "Look at this photo",
			CoverBlobHash: imgSHA,
			CreatedAt:     now,
			UpdatedAt:     now,
		})
	}); err != nil {
		t.Fatalf("create photo note: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 1: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 1: %v", err)
	}
	gotB1, _ := devB.store.GetNote(ctx, noteID)
	if gotB1 == nil || gotB1.CoverBlobHash != imgSHA {
		t.Fatalf("expected initial CoverBlobHash=%q on devB, got %+v", imgSHA, gotB1)
	}

	// Explicitly clear CoverBlobHash while keeping the inline image inside ContentJSON.
	if err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		n, _ := tx.GetNote(ctx, noteID)
		n.CoverBlobHash = ""
		n.UpdatedAt = now + 500
		return tx.UpsertNote(ctx, *n)
	}); err != nil {
		t.Fatalf("clear cover: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync 2: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync 2: %v", err)
	}
	gotB2, _ := devB.store.GetNote(ctx, noteID)
	if gotB2 == nil || gotB2.CoverBlobHash != "" {
		t.Fatalf("expected explicitly cleared CoverBlobHash to stay empty on devB, got %q", gotB2.CoverBlobHash)
	}
	if gotB2.PlainText != "Look at this photo" {
		t.Fatalf("expected PlainText recomputed on devB, got %q", gotB2.PlainText)
	}
}

func TestSyncResilienceCloudDriveDuplicatesStatBlobTransientIOAndICloud(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "resilience-passphrase-1234"

	t.Run("IgnoresConflictDuplicatesWithZeroStateSyncing", func(t *testing.T) {
		syncDir := filepath.Join(t.TempDir(), "ConflictDupVault")
		dev := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
		if _, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Clean", Content: "Body"}); err != nil {
			t.Fatalf("CreateNote: %v", err)
		}
		if _, err := dev.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("initial SyncNow: %v", err)
		}

		// Drop Google Drive / Dropbox / Windows junk duplicates.
		devADir := filepath.Join(syncDir, "ops", "dev_a")
		snapsDir := filepath.Join(syncDir, "snapshots")
		_ = os.WriteFile(filepath.Join(devADir, "000001_1796050000001-0000-dev_a_a1b2c3d4 (1).moteop"), []byte("dup"), 0o644)
		_ = os.WriteFile(filepath.Join(devADir, "000001_1796050000001-0000-dev_a_a1b2c3d4 (conflicted copy).moteop"), []byte("dup2"), 0o644)
		_ = os.WriteFile(filepath.Join(devADir, "desktop.ini"), []byte("[.ShellClassInfo]"), 0o644)
		_ = os.WriteFile(filepath.Join(snapsDir, "snap_1796050000001-0000-dev_a_a1b2c3d4 (1).motesnap"), []byte("dup-snap"), 0o644)

		var statusCalls atomic.Int64
		dev.mgr.SetOnStatusChange(func(st SyncStatus) {
			statusCalls.Add(1)
		})

		for i := 0; i < 2; i++ {
			rep, err := dev.mgr.SyncNow(ctx)
			if err != nil {
				t.Fatalf("idle SyncNow %d: %v", i, err)
			}
			if rep.SkippedMalformed != 0 || rep.PulledChunks != 0 {
				t.Fatalf("expected conflict duplicates silently ignored, got %+v", rep)
			}
		}
		if got := statusCalls.Load(); got != 0 {
			t.Fatalf("expected 0 status/StateSyncing callbacks on duplicate files, got %d", got)
		}
	})

	t.Run("ZeroByteAndTruncatedRemoteBlobFailsStatBlobAndReuploads", func(t *testing.T) {
		syncDir := filepath.Join(t.TempDir(), "TruncBlobVault")
		devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
		payload := []byte("intact-blob-content-for-reupload")
		up, err := devA.blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader(payload), nil, nil)
		if err != nil {
			t.Fatalf("Upload: %v", err)
		}
		if _, err := devA.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devA sync 1: %v", err)
		}

		var remoteBlobPath string
		_ = filepath.WalkDir(filepath.Join(syncDir, "blobs"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), BlobFileExt) {
				remoteBlobPath = p
			}
			return nil
		})
		if remoteBlobPath == "" {
			t.Fatal("missing remote .moteblob file")
		}
		obfID := strings.TrimSuffix(filepath.Base(remoteBlobPath), BlobFileExt)
		tr := NewLocalDirTransport(syncDir)

		for _, truncBytes := range [][]byte{{}, make([]byte, minValidBlobFileSize-1)} {
			if err := os.WriteFile(remoteBlobPath, truncBytes, 0o644); err != nil {
				t.Fatalf("truncate remote blob to %d: %v", len(truncBytes), err)
			}
			exists, err := tr.StatBlob(ctx, obfID)
			if err != nil || exists {
				t.Fatalf("expected StatBlob=false for %d-byte truncated blob (< %d), got exists=%v err=%v", len(truncBytes), minValidBlobFileSize, exists, err)
			}

			devA.mgr.InvalidateBlobCache()
			rep, err := devA.mgr.SyncNow(ctx)
			if err != nil {
				t.Fatalf("reupload SyncNow (%d bytes): %v", len(truncBytes), err)
			}
			if rep.BlobsPushed != 1 {
				t.Fatalf("expected truncated %d-byte blob re-uploaded, got %+v", len(truncBytes), rep)
			}
			exists, err = tr.StatBlob(ctx, obfID)
			if err != nil || !exists {
				t.Fatalf("expected StatBlob=true after re-upload, got exists=%v err=%v", exists, err)
			}
		}

		devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)
		if _, err := devB.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devB sync: %v", err)
		}
		got, _, err := devB.blobSvc.ReadBytes(ctx, up.SHA256)
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("devB decrypted blob mismatch: err=%v got=%q", err, string(got))
		}
	})

	t.Run("TransientBlobIOErrorDefersSingleBlobAndFlushOutboxRetriesWhenOutboxEmpty", func(t *testing.T) {
		syncDir := filepath.Join(t.TempDir(), "DeferredBlobVault")
		dataDir := filepath.Join(t.TempDir(), "dev_fault")
		store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
		if err != nil {
			t.Fatalf("sqlite.Open: %v", err)
		}
		defer store.Close()
		bs, err := local.New(dataDir)
		if err != nil {
			t.Fatalf("local.New: %v", err)
		}
		blobSvc := blob.NewService(store, bs, 20<<20, filepath.Join(dataDir, "thumbs"), 32)
		ft := newFaultBlobTransport(NewLocalDirTransport(syncDir))
		mgr, err := New(Options{
			Store:             store,
			DataDir:           dataDir,
			SyncDir:           syncDir,
			DeviceID:          "dev_fault",
			Passphrase:        pass,
			Transport:         ft,
			KDFParams:         fastKDF,
			SnapshotThreshold: 200,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer mgr.Close()

		// Initialize vault first so we can compute obfuscated blob IDs.
		if _, err := mgr.SyncNow(ctx); err != nil {
			t.Fatalf("init SyncNow: %v", err)
		}

		b1, err := blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader([]byte("blob-one-transient")), nil, nil)
		if err != nil {
			t.Fatalf("Upload b1: %v", err)
		}
		b2, err := blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader([]byte("blob-two-healthy")), nil, nil)
		if err != nil {
			t.Fatalf("Upload b2: %v", err)
		}

		mgr.mu.RLock()
		obf1, _ := mgr.keyring.ObfuscateBlobID(b1.SHA256)
		obf2, _ := mgr.keyring.ObfuscateBlobID(b2.SHA256)
		mgr.mu.RUnlock()

		// Inject transient per-blob timeout on b1 while b2 succeeds.
		ft.mu.Lock()
		ft.failWriteBlobIDs[obf1] = context.DeadlineExceeded
		ft.mu.Unlock()

		rep1, err := mgr.FlushOutbox(ctx)
		if err != nil {
			t.Fatalf("FlushOutbox with transient single-blob error should defer cleanly: %v", err)
		}
		if rep1.BlobsPushed != 1 || rep1.SkippedMalformed != 1 {
			t.Fatalf("expected b2 pushed and b1 deferred, got %+v", rep1)
		}
		pending, _ := store.CountSyncOutbox(ctx)
		if pending != 0 {
			t.Fatalf("expected sync_outbox empty after chunk push, got %d", pending)
		}

		// Clear fault on b1 and call FlushOutbox while sync_outbox pending == 0 -> MUST retry b1 without re-statting cached b2!
		ft.mu.Lock()
		delete(ft.failWriteBlobIDs, obf1)
		ft.statCallsByID[obf2] = 0
		ft.mu.Unlock()

		rep2, err := mgr.FlushOutbox(ctx)
		if err != nil {
			t.Fatalf("FlushOutbox retry: %v", err)
		}
		if rep2.BlobsPushed != 1 || rep2.SkippedMalformed != 0 {
			t.Fatalf("expected deferred b1 pushed on retry FlushOutbox (pending==0), got %+v", rep2)
		}
		ft.mu.Lock()
		b2Restats := ft.statCallsByID[obf2]
		ft.mu.Unlock()
		if b2Restats != 0 {
			t.Fatalf("expected already-verified b2 preserved in syncedBlobs (0 restats), got %d", b2Restats)
		}

		// Subsequent FlushOutbox clears blobsPendingSync and exits in O(1) with 0 stats.
		ft.mu.Lock()
		ft.statCallsByID[obf1] = 0
		ft.mu.Unlock()
		rep3, err := mgr.FlushOutbox(ctx)
		if err != nil || rep3.BlobsPushed != 0 {
			t.Fatalf("expected idle FlushOutbox no-op, got %+v err=%v", rep3, err)
		}
	})

	t.Run("HasAnySyncArtifactsOSJunkAndICloudPlaceholders", func(t *testing.T) {
		junkDir := filepath.Join(t.TempDir(), "JunkOnly")
		for _, sub := range []string{"ops", "snapshots", "blobs"} {
			_ = os.MkdirAll(filepath.Join(junkDir, sub), 0o755)
		}
		_ = os.WriteFile(filepath.Join(junkDir, "ops", "desktop.ini"), []byte("x"), 0o644)
		_ = os.WriteFile(filepath.Join(junkDir, "blobs", "Icon\r"), []byte("x"), 0o644)
		_ = os.WriteFile(filepath.Join(junkDir, "snapshots", "Thumbs.db"), []byte("x"), 0o644)
		_ = os.WriteFile(filepath.Join(junkDir, "ops", ".DS_Store"), []byte("x"), 0o644)

		trJunk := NewLocalDirTransport(junkDir)
		has, err := trJunk.HasAnySyncArtifacts(ctx)
		if err != nil || has {
			t.Fatalf("expected OS junk ignored (has=false), got has=%v err=%v", has, err)
		}

		// Root .manifest.json.icloud placeholder MUST report existing sync artifacts -> VaultInvalid (never VaultEmpty!).
		icloudRoot := filepath.Join(t.TempDir(), "ICloudRoot")
		_ = os.MkdirAll(icloudRoot, 0o755)
		_ = os.WriteFile(filepath.Join(icloudRoot, ".manifest.json.icloud"), []byte("placeholder"), 0o644)
		trIC := NewLocalDirTransport(icloudRoot)
		if has, err := trIC.HasAnySyncArtifacts(ctx); err != nil || !has {
			t.Fatalf("expected .manifest.json.icloud detected as sync artifact, got has=%v err=%v", has, err)
		}
		if insp := InspectSyncFolder(t.TempDir(), icloudRoot); insp.State != VaultInvalid {
			t.Fatalf("expected VaultInvalid for unmaterialized .manifest.json.icloud, got state=%v err=%v", insp.State, insp.Err)
		}

		// Subdirectory evicted .icloud placeholder MUST also be detected.
		icloudSub := filepath.Join(t.TempDir(), "ICloudSub")
		_ = os.MkdirAll(filepath.Join(icloudSub, "snapshots"), 0o755)
		_ = os.WriteFile(filepath.Join(icloudSub, "snapshots", ".snap_123_a1b2c3d4.motesnap.icloud"), []byte("placeholder"), 0o644)
		if has, err := NewLocalDirTransport(icloudSub).HasAnySyncArtifacts(ctx); err != nil || !has {
			t.Fatalf("expected evicted snapshot .icloud detected, got has=%v err=%v", has, err)
		}
	})

	t.Run("OpRecordLineCapEncodeAndDecode", func(t *testing.T) {
		// Exact maxBytes + CRLF accepted; maxBytes + 1 rejected.
		rOK := bufio.NewReaderSize(strings.NewReader("1234567890\r\n"), 16)
		line, eof, err := readLineCapped(rOK, 10)
		if err != nil || eof || string(bytes.TrimRight(line, "\r\n")) != "1234567890" {
			t.Fatalf("expected exact maxBytes+CRLF accepted, got line=%q eof=%v err=%v", string(line), eof, err)
		}
		rBig := bufio.NewReaderSize(strings.NewReader("12345678901\n"), 16)
		if _, _, err := readLineCapped(rBig, 10); err == nil {
			t.Fatal("expected maxBytes+1 rejected by readLineCapped")
		}

		// Verify encoder rejects single OpRecord exceeding opRecordMaxBytes before writing an unreadable chunk.
		origCap := opRecordMaxBytes
		opRecordMaxBytes = 256
		t.Cleanup(func() { opRecordMaxBytes = origCap })

		vek, _ := generateVEK()
		kr, err := newVaultKeyring(vek, "vault_cap_test")
		if err != nil {
			t.Fatalf("newVaultKeyring: %v", err)
		}
		defer kr.zeroize()

		bigPayload := json.RawMessage(fmt.Sprintf(`{"text":%q}`, strings.Repeat("a", 512)))
		if _, _, _, err := encodeEncryptedChunk("vault_cap_test", "dev_a", 1, "1796050000001-0000-dev_a", []OpRecord{{
			HLC:        "1796050000001-0000-dev_a",
			DeviceID:   "dev_a",
			EntityType: db.SyncEntityNote,
			EntityID:   "n1",
			OpType:     db.SyncOpUpsert,
			Payload:    bigPayload,
		}}, kr); err == nil {
			t.Fatal("expected encodeEncryptedChunk to reject oversized OpRecord")
		}

		// Verify production default cap is 128 MiB (> old 32 MiB bufio.Scanner limit).
		if origCap != 128<<20 {
			t.Fatalf("expected default maxOpRecordBytes == 128 MiB, got %d", origCap)
		}
	})

	t.Run("SnapshotPruningKeepsLatestThreeAndAllChunks", func(t *testing.T) {
		syncDir := filepath.Join(t.TempDir(), "SnapPruneVault")
		dev := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 1)
		for i := 1; i <= 5; i++ {
			if _, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{
				Title:   fmt.Sprintf("Note %d", i),
				Content: fmt.Sprintf("Body %d", i),
			}); err != nil {
				t.Fatalf("CreateNote %d: %v", i, err)
			}
			if _, err := dev.mgr.SyncNow(ctx); err != nil {
				t.Fatalf("SyncNow %d: %v", i, err)
			}
		}
		snaps, err := NewLocalDirTransport(syncDir).ListSnapshots(ctx)
		if err != nil {
			t.Fatalf("ListSnapshots: %v", err)
		}
		if len(snaps) != maxRetainedSnapshots {
			t.Fatalf("expected %d retained snapshots after 5 compactions, got %d: %v", maxRetainedSnapshots, len(snaps), snaps)
		}
		chunks, err := NewLocalDirTransport(syncDir).ListDeviceChunks(ctx, "dev_a")
		if err != nil || len(chunks) != 5 {
			t.Fatalf("expected all 5 .moteop chunks preserved, got %d err=%v", len(chunks), err)
		}
	})

	t.Run("FsyncErrorClassification", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("unix errno classification test")
		}
		if !isIgnorableFsyncError(syscall.EINVAL) || !isIgnorableFsyncError(syscall.ENOSYS) {
			t.Fatal("expected EINVAL and ENOSYS to be ignorable fsync errors")
		}
		if isIgnorableFsyncError(syscall.ENOSPC) || isIgnorableFsyncError(syscall.EIO) || isIgnorableFsyncError(syscall.EACCES) {
			t.Fatal("expected ENOSPC, EIO, and EACCES NOT to be ignored on fsync")
		}
		if !isTransientCloudIOError(syscall.EIO) || !isTransientCloudIOError(syscall.ETIMEDOUT) || !isTransientCloudIOError(syscall.EAGAIN) || !isTransientCloudIOError(syscall.EBUSY) {
			t.Fatal("expected EIO/ETIMEDOUT/EAGAIN/EBUSY classified as transient cloud IO errors")
		}
		if isTransientCloudIOError(errors.New("permanent failure")) || isTransientCloudIOError(syscall.EACCES) || isTransientCloudIOError(syscall.ENOSPC) {
			t.Fatal("expected permanent errors NOT classified as transient cloud IO errors")
		}
	})
}

func TestSyncSetOnRemoteNotesAppliedFiresOutsideSyncMu(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "remote-notes-hook-123456"
	syncDir := filepath.Join(t.TempDir(), "HookVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

	var (
		calls         atomic.Int64
		lockAvailable atomic.Bool
	)
	devB.mgr.SetOnRemoteNotesApplied(func(cbCtx context.Context) {
		calls.Add(1)
		if devB.mgr.syncMu.TryLock() {
			lockAvailable.Store(true)
			devB.mgr.syncMu.Unlock()
		}
	})

	// Non-note remote write (workspace_pref only) must NOT trigger SetOnRemoteNotesApplied.
	if _, err := devA.ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyHomeViewMode, ValueJSON: `"grid"`},
	}, nil); err != nil {
		t.Fatalf("ApplyWorkspacePrefChanges: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync pref: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync pref: %v", err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("expected 0 callbacks for non-note sync, got %d", got)
	}

	// Remote note upsert chunk MUST trigger SetOnRemoteNotesApplied outside syncMu!
	if _, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Remote Note", Content: "Hello B"}); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA sync note: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB sync note: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 callback after remote note upsert, got %d", got)
	}
	if !lockAvailable.Load() {
		t.Fatal("expected syncMu to be UNLOCKED when onRemoteNotesApplied runs")
	}

	// Idle sync must NOT re-trigger callback.
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB idle sync: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected idle sync not to trigger callback, got %d", got)
	}

	// Snapshot containing notes MUST trigger callback on fresh Device C outside syncMu!
	devA.mgr.snapshotThreshold = 1
	if _, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Snap Note", Content: "Triggers compaction"}); err != nil {
		t.Fatalf("CreateNote snap: %v", err)
	}
	repSnap, err := devA.mgr.SyncNow(ctx)
	if err != nil || !repSnap.SnapshotWritten {
		t.Fatalf("expected snapshot written on devA, got %+v err=%v", repSnap, err)
	}
	devC := newE2EEDevice(t, "dev_c", syncDir, pass, fastKDF, 200)
	var cCalls atomic.Int64
	var cUnlocked atomic.Bool
	devC.mgr.SetOnRemoteNotesApplied(func(_ context.Context) {
		cCalls.Add(1)
		if devC.mgr.syncMu.TryLock() {
			cUnlocked.Store(true)
			devC.mgr.syncMu.Unlock()
		}
	})
	if _, err := devC.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devC sync snapshot: %v", err)
	}
	if cCalls.Load() != 1 || !cUnlocked.Load() {
		t.Fatalf("expected snapshot note apply callback once outside syncMu, calls=%d unlocked=%v", cCalls.Load(), cUnlocked.Load())
	}
}
