package syncfolder

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type countingTransport struct {
	inner            Transport
	ensureLayout     atomic.Int64
	readManifest     atomic.Int64
	listDevices      atomic.Int64
	listDeviceChunks atomic.Int64
	listSnapshots    atomic.Int64
	statBlob         atomic.Int64
	writeChunk       atomic.Int64
}

func (c *countingTransport) reset() {
	c.ensureLayout.Store(0)
	c.readManifest.Store(0)
	c.listDevices.Store(0)
	c.listDeviceChunks.Store(0)
	c.listSnapshots.Store(0)
	c.statBlob.Store(0)
	c.writeChunk.Store(0)
}

func (c *countingTransport) EnsureLayout(ctx context.Context) error {
	c.ensureLayout.Add(1)
	return c.inner.EnsureLayout(ctx)
}

func (c *countingTransport) ReadManifest(ctx context.Context) ([]byte, error) {
	c.readManifest.Add(1)
	return c.inner.ReadManifest(ctx)
}

func (c *countingTransport) WriteManifest(ctx context.Context, data []byte) error {
	return c.inner.WriteManifest(ctx, data)
}

func (c *countingTransport) HasAnySyncArtifacts(ctx context.Context) (bool, error) {
	return c.inner.HasAnySyncArtifacts(ctx)
}

func (c *countingTransport) ListDevices(ctx context.Context) ([]string, error) {
	c.listDevices.Add(1)
	return c.inner.ListDevices(ctx)
}

func (c *countingTransport) ListDeviceChunks(ctx context.Context, deviceID string) ([]string, error) {
	c.listDeviceChunks.Add(1)
	return c.inner.ListDeviceChunks(ctx, deviceID)
}

func (c *countingTransport) ReadChunk(ctx context.Context, deviceID, fileName string) ([]byte, error) {
	return c.inner.ReadChunk(ctx, deviceID, fileName)
}

func (c *countingTransport) WriteChunk(ctx context.Context, deviceID, fileName string, data []byte) error {
	c.writeChunk.Add(1)
	return c.inner.WriteChunk(ctx, deviceID, fileName, data)
}

func (c *countingTransport) ListSnapshots(ctx context.Context) ([]string, error) {
	c.listSnapshots.Add(1)
	return c.inner.ListSnapshots(ctx)
}

func (c *countingTransport) ReadSnapshot(ctx context.Context, fileName string) ([]byte, error) {
	return c.inner.ReadSnapshot(ctx, fileName)
}

func (c *countingTransport) WriteSnapshot(ctx context.Context, fileName string, data []byte) error {
	return c.inner.WriteSnapshot(ctx, fileName, data)
}

func (c *countingTransport) StatBlob(ctx context.Context, blobIDHex string) (bool, error) {
	c.statBlob.Add(1)
	return c.inner.StatBlob(ctx, blobIDHex)
}

func (c *countingTransport) OpenBlob(ctx context.Context, blobIDHex string) (io.ReadCloser, error) {
	return c.inner.OpenBlob(ctx, blobIDHex)
}

func (c *countingTransport) WriteBlobStream(ctx context.Context, blobIDHex string, writeFn func(w io.Writer) error) error {
	return c.inner.WriteBlobStream(ctx, blobIDHex, writeFn)
}

func TestSyncIdleTickZeroStatusCallbacksAndInMemoryLastSyncedAt(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "IdleTickVault")

	dev := newE2EEDevice(t, "dev_idle", syncDir, "idle-tick-passphrase-123", fastKDF, 200)
	if _, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Seeded Note",
		Content: "Initial body",
	}); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := dev.blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader([]byte("cached-blob-bytes")), nil, nil); err != nil {
		t.Fatalf("blob Upload: %v", err)
	}
	if _, err := dev.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}

	var (
		mu     sync.Mutex
		states []SyncState
	)
	dev.mgr.SetOnStatusChange(func(st SyncStatus) {
		mu.Lock()
		states = append(states, st.State)
		mu.Unlock()
	})

	dbTSBefore, err := dev.store.GetSyncMeta(ctx, db.SyncMetaLastSyncedAt)
	if err != nil || dbTSBefore == "" {
		t.Fatalf("expected persisted last_synced_at after initial sync, got %q err=%v", dbTSBefore, err)
	}
	memTSBefore := dev.mgr.Status().LastSyncedAt
	if memTSBefore <= 0 {
		t.Fatalf("expected positive in-memory LastSyncedAt, got %d", memTSBefore)
	}

	// Run two consecutive idle SyncNow ticks -> must emit 0 status callbacks,
	// skip rewriting sync_meta('last_synced_at'), and still advance in-memory LastSyncedAt.
	time.Sleep(5 * time.Millisecond)
	if _, err := dev.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("idle SyncNow 1: %v", err)
	}
	memTSAfter1 := dev.mgr.Status().LastSyncedAt
	if memTSAfter1 <= memTSBefore {
		t.Fatalf("expected in-memory LastSyncedAt to advance on idle tick: before=%d after=%d", memTSBefore, memTSAfter1)
	}

	time.Sleep(5 * time.Millisecond)
	if _, err := dev.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("idle SyncNow 2: %v", err)
	}
	memTSAfter2 := dev.mgr.Status().LastSyncedAt
	if memTSAfter2 <= memTSAfter1 {
		t.Fatalf("expected in-memory LastSyncedAt to advance on 2nd idle tick: after1=%d after2=%d", memTSAfter1, memTSAfter2)
	}

	mu.Lock()
	idleCalls := len(states)
	mu.Unlock()
	if idleCalls != 0 {
		t.Fatalf("expected 0 status-change callbacks during idle SyncNow ticks, got %d (%v)", idleCalls, states)
	}

	dbTSAfterIdle, _ := dev.store.GetSyncMeta(ctx, db.SyncMetaLastSyncedAt)
	if dbTSAfterIdle != dbTSBefore {
		t.Fatalf("expected idle ticks not to rewrite sync_meta last_synced_at: before=%q after=%q", dbTSBefore, dbTSAfterIdle)
	}

	// Verify a real write DOES emit StateSyncing -> StateIdle and updates persisted last_synced_at.
	time.Sleep(5 * time.Millisecond)
	if _, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Active Note",
		Content: "Triggers real sync transition",
	}); err != nil {
		t.Fatalf("CreateNote active: %v", err)
	}
	if _, err := dev.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("active SyncNow: %v", err)
	}

	mu.Lock()
	gotStates := append([]SyncState(nil), states...)
	mu.Unlock()
	if len(gotStates) != 2 || gotStates[0] != StateSyncing || gotStates[1] != StateIdle {
		t.Fatalf("expected [syncing idle] callbacks on active transfer, got %v", gotStates)
	}
	dbTSAfterWork, _ := dev.store.GetSyncMeta(ctx, db.SyncMetaLastSyncedAt)
	if dbTSAfterWork == dbTSBefore {
		t.Fatalf("expected persisted last_synced_at updated after real sync, still %q", dbTSAfterWork)
	}
}

func TestSyncOfflineReconcileSkipsUnchangedNotePropertyValues(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "ReconcilePropValVault")

	dev := newE2EEDevice(t, "dev_prop", syncDir, "reconcile-prop-passphrase-123", fastKDF, 200)
	col, err := dev.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:     "Tasks",
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	rec1, err := dev.ops.CreateCollectionRecord(ctx, col.ID, noteops.CreateCollectionRecordInput{
		Title:      "Unchanged Task",
		Properties: map[string]any{"Status": "Todo"},
	})
	if err != nil {
		t.Fatalf("CreateCollectionRecord 1: %v", err)
	}
	rec2, err := dev.ops.CreateCollectionRecord(ctx, col.ID, noteops.CreateCollectionRecordInput{
		Title:      "Edited Task",
		Properties: map[string]any{"Status": "Todo"},
	})
	if err != nil {
		t.Fatalf("CreateCollectionRecord 2: %v", err)
	}
	if _, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Tagged Note",
		Content: "Has tags prop value",
		Tags:    []string{"keep"},
	}); err != nil {
		t.Fatalf("CreateNote tagged: %v", err)
	}

	// Seed a legacy row with UpdatedAt == 0 to verify backward-safe fallback.
	legacyNote, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Legacy Row", Content: "Body"})
	if err != nil {
		t.Fatalf("CreateNote legacy: %v", err)
	}
	if err := dev.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID:     legacyNote.ID,
			PropertyID: model.SysPropTagsID,
			ValueType:  "multi_select",
			ValueJSON:  "[]",
			UpdatedAt:  0,
		})
	}); err != nil {
		t.Fatalf("UpsertNotePropertyValue legacy: %v", err)
	}

	if _, err := dev.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}

	// Disconnect and set disconnectedAt 10s ahead of the initial rows so they are strictly outside the 2s skew window.
	if err := dev.mgr.Disconnect(ctx); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	discAt := time.Now().UnixMilli() + 10_000
	if err := dev.store.SetSyncMeta(ctx, db.SyncMetaDisconnectedAt, strconv.FormatInt(discAt, 10)); err != nil {
		t.Fatalf("SetSyncMeta disconnected_at: %v", err)
	}

	// Update ONLY rec2's property value with a timestamp >= discAt while disconnected (capture disabled).
	npvs, err := dev.store.ListNotePropertyValuesByNote(ctx, rec2.ID)
	if err != nil || len(npvs) == 0 {
		t.Fatalf("ListNotePropertyValuesByNote(rec2): len=%d err=%v", len(npvs), err)
	}
	editedPV := npvs[0]
	editedPV.UpdatedAt = discAt + 500
	if err := dev.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNotePropertyValue(ctx, editedPV)
	}); err != nil {
		t.Fatalf("offline update rec2 prop val: %v", err)
	}

	// Run offline reconcile directly and inspect queued note_prop_val entries.
	dev.mgr.syncMu.Lock()
	err = dev.mgr.reconcileOfflineChangesLocked(ctx, discAt, nil)
	dev.mgr.syncMu.Unlock()
	if err != nil {
		t.Fatalf("reconcileOfflineChangesLocked: %v", err)
	}

	entries, err := dev.store.ListSyncOutbox(ctx, 500)
	if err != nil {
		t.Fatalf("ListSyncOutbox: %v", err)
	}
	enqueuedPropIDs := make(map[string]bool)
	for _, e := range entries {
		if e.EntityType == db.SyncEntityNotePropVal {
			enqueuedPropIDs[e.EntityID] = true
		}
	}

	wantEdited := db.NotePropValSyncID(editedPV.NoteID, editedPV.PropertyID)
	wantLegacy := db.NotePropValSyncID(legacyNote.ID, model.SysPropTagsID)
	if !enqueuedPropIDs[wantEdited] {
		t.Fatalf("expected offline-edited property value %q to be enqueued, got %v", wantEdited, enqueuedPropIDs)
	}
	if !enqueuedPropIDs[wantLegacy] {
		t.Fatalf("expected legacy UpdatedAt==0 property value %q to still be enqueued, got %v", wantLegacy, enqueuedPropIDs)
	}
	for id := range enqueuedPropIDs {
		if strings.HasPrefix(id, rec1.ID+":") {
			t.Fatalf("unchanged property value %q for rec1 must NOT be re-enqueued", id)
		}
	}
	if len(enqueuedPropIDs) != 2 {
		t.Fatalf("expected exactly 2 note_prop_val entries (1 edited + 1 legacy), got %d: %v", len(enqueuedPropIDs), enqueuedPropIDs)
	}
}

func TestSyncChunkListingBlobCacheSingleStartupAndLocalDebounce(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "CountingVault")
	dataDir := filepath.Join(t.TempDir(), "dev_count")

	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	blobStore, err := local.New(dataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	blobSvc := blob.NewService(store, blobStore, 20<<20, filepath.Join(dataDir, "thumbs"), 32)
	ops := noteops.NewService(store, events.NewBroker())
	ct := &countingTransport{inner: NewLocalDirTransport(syncDir)}

	mgr, err := New(Options{
		Store:             store,
		DataDir:           dataDir,
		SyncDir:           syncDir,
		DeviceID:          "dev_count",
		Passphrase:        "counting-passphrase-1234",
		Transport:         ct,
		KDFParams:         fastKDF,
		DebounceDelay:     60 * time.Millisecond,
		PollInterval:      10 * time.Second,
		SnapshotThreshold: 200,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer mgr.Close()

	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "First", Content: "Body"}); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader([]byte("immutable-blob-1")), nil, nil); err != nil {
		t.Fatalf("blob Upload: %v", err)
	}

	// Start() must perform exactly ONE initial sync pass (not two back-to-back within debounceDelay).
	ct.reset()
	loopCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mgr.Start(loopCtx)

	// Wait past 3x debounceDelay to confirm no redundant second startup sync occurs.
	time.Sleep(220 * time.Millisecond)
	if got := ct.listDevices.Load(); got != 1 {
		t.Fatalf("expected exactly 1 ListDevices call from single startup sync (cached across pull/compact), got %d", got)
	}

	// Idle SyncNow: 1 ListDevices, 1 ListDeviceChunks, and 0 StatBlob (blob cached as verified).
	ct.reset()
	if _, err := mgr.SyncNow(ctx); err != nil {
		t.Fatalf("idle SyncNow: %v", err)
	}
	if ct.listDevices.Load() != 1 {
		t.Fatalf("expected 1 ListDevices in idle SyncNow, got %d", ct.listDevices.Load())
	}
	if ct.listDeviceChunks.Load() != 1 {
		t.Fatalf("expected 1 ListDeviceChunks in idle SyncNow, got %d", ct.listDeviceChunks.Load())
	}
	if ct.statBlob.Load() != 0 {
		t.Fatalf("expected 0 StatBlob calls for already-verified immutable blob, got %d", ct.statBlob.Load())
	}

	// Local write debounce must push chunk WITHOUT full remote snapshot/device listing rescan!
	ct.reset()
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Debounced Note", Content: "Typed locally"}); err != nil {
		t.Fatalf("CreateNote debounced: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ct.writeChunk.Load() >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if ct.writeChunk.Load() != 1 {
		t.Fatalf("expected 1 chunk pushed by local-write debounce, got %d", ct.writeChunk.Load())
	}
	if ct.listSnapshots.Load() != 0 || ct.listDevices.Load() != 0 {
		t.Fatalf("expected local debounce flush to skip remote snapshot/device rescans, got snapshots=%d devices=%d",
			ct.listSnapshots.Load(), ct.listDevices.Load())
	}
	if ct.statBlob.Load() != 0 {
		t.Fatalf("expected 0 StatBlob calls for previously cached blob during debounce push, got %d", ct.statBlob.Load())
	}
}

func TestSyncBatchedBaselineSeedAndCommentMessagesRoundTrip(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "BatchedSeedVault")

	devA := newE2EEDevice(t, "dev_seed_a", "", "batched-seed-passphrase-123", fastKDF, 200)
	now := time.Now().UnixMilli()

	// Seed 525 notes (> outboxBatchSize=500) before connecting sync.
	const noteCount = 525
	var firstNoteID string
	err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		for i := 0; i < noteCount; i++ {
			id := model.NewUUIDv7()
			if i == 0 {
				firstNoteID = id
			}
			body := fmt.Sprintf("Body number %d", i)
			content := json.RawMessage(fmt.Sprintf(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":%q}]}]}`, body))
			if err := tx.UpsertNote(ctx, model.Note{
				ID:          id,
				Title:       fmt.Sprintf("Note %03d", i),
				ContentJSON: content,
				PlainText:   body,
				CreatedAt:   now + int64(i),
				UpdatedAt:   now + int64(i),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed notes: %v", err)
	}
	th, err := devA.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: firstNoteID,
		Scope:  model.CommentScopePage,
		Body:   "First message",
	})
	if err != nil {
		t.Fatalf("CreateCommentThread: %v", err)
	}
	if _, err := devA.ops.ReplyCommentThread(ctx, th.ID, "Alice", "Second message"); err != nil {
		t.Fatalf("ReplyCommentThread: %v", err)
	}

	repA, err := devA.mgr.Reconfigure(ctx, syncDir)
	if err != nil {
		t.Fatalf("devA Reconfigure: %v", err)
	}
	if repA.BaselineSeeded < noteCount+3 {
		t.Fatalf("expected >= %d baseline-seeded entities, got %d", noteCount+3, repA.BaselineSeeded)
	}

	devB := newE2EEDevice(t, "dev_seed_b", syncDir, "batched-seed-passphrase-123", fastKDF, 200)
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB SyncNow: %v", err)
	}
	notesB, err := devB.store.ListNotes(ctx)
	if err != nil || len(notesB) != noteCount {
		t.Fatalf("expected %d notes hydrated on devB, got %d err=%v", noteCount, len(notesB), err)
	}
	gotFirst, err := devB.store.GetNote(ctx, firstNoteID)
	if err != nil || gotFirst == nil || gotFirst.PlainText != "Body number 0" {
		t.Fatalf("expected PlainText recomputed on devB from ContentJSON, got %+v err=%v", gotFirst, err)
	}
	msgsB, err := devB.store.ListCommentMessages(ctx, true)
	if err != nil || len(msgsB) != 2 {
		t.Fatalf("expected 2 comment messages hydrated on devB via extractCommentMessages, got %d err=%v", len(msgsB), err)
	}
}

func TestSyncLocalManifestStatFastPathAndInvalidation(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "ManifestStatVault")

	dev := newE2EEDevice(t, "dev_mstat", syncDir, "manifest-stat-passphrase-123", fastKDF, 200)
	if _, err := dev.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}

	dev.mgr.syncMu.Lock()
	tr := dev.mgr.transport
	m1, _, err := dev.mgr.ensureActiveKeyringLocked(ctx, tr)
	if err != nil {
		dev.mgr.syncMu.Unlock()
		t.Fatalf("ensureActiveKeyringLocked 1: %v", err)
	}
	m2, _, err := dev.mgr.ensureActiveKeyringLocked(ctx, tr)
	dev.mgr.syncMu.Unlock()
	if err != nil {
		t.Fatalf("ensureActiveKeyringLocked 2: %v", err)
	}
	if m1 != m2 {
		t.Fatalf("expected stat-only fast path to reuse cached *Manifest pointer, got %p vs %p", m1, m2)
	}

	// Truncating manifest.json to 0 bytes (cloud placeholder) must invalidate cache and return an error.
	manifestPath := filepath.Join(syncDir, "manifest.json")
	origRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("ReadFile manifest: %v", err)
	}
	if err := os.WriteFile(manifestPath, nil, 0o644); err != nil {
		t.Fatalf("truncate manifest: %v", err)
	}
	if _, err := dev.mgr.SyncNow(ctx); err == nil {
		t.Fatal("expected SyncNow error on truncated 0-byte manifest.json")
	}

	// Restoring manifest.json recovers cleanly on next SyncNow.
	if err := os.WriteFile(manifestPath, origRaw, 0o644); err != nil {
		t.Fatalf("restore manifest: %v", err)
	}
	if _, err := dev.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("expected SyncNow recovery after restoring manifest.json: %v", err)
	}
}

func TestChunkListingCacheRecordWrittenExistingUnlistedDevice(t *testing.T) {
	ctx := context.Background()
	syncDir := filepath.Join(t.TempDir(), "CacheVault")
	tr := NewLocalDirTransport(syncDir)
	if err := tr.EnsureLayout(ctx); err != nil {
		t.Fatalf("EnsureLayout: %v", err)
	}
	chunk1 := "000001_1796050000001-0000-dev_existing_a1b2c3d4.moteop"
	chunk2 := "000002_1796050000002-0000-dev_existing_b2c3d4e5.moteop"
	chunkNew := "000001_1796050000001-0000-dev_brand_new_c3d4e5f6.moteop"

	if err := tr.WriteChunk(ctx, "dev_existing", chunk1, []byte("old")); err != nil {
		t.Fatalf("WriteChunk old: %v", err)
	}

	cache := newChunkListingCache(tr)
	devs, err := cache.listDevices(ctx)
	if err != nil || len(devs) != 1 || devs[0] != "dev_existing" {
		t.Fatalf("listDevices: %v err=%v", devs, err)
	}

	// Device exists on disk (found == true) but its chunks have NOT been listed yet.
	if err := tr.WriteChunk(ctx, "dev_existing", chunk2, []byte("new")); err != nil {
		t.Fatalf("WriteChunk new: %v", err)
	}
	cache.recordWrittenChunk("dev_existing", chunk2)

	// listDeviceChunks MUST still list from transport so chunk1 is not hidden!
	got, err := cache.listDeviceChunks(ctx, "dev_existing")
	if err != nil {
		t.Fatalf("listDeviceChunks existing: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected both [%s %s], got %v", chunk1, chunk2, got)
	}

	// Brand-new device (found == false when devicesKnown == true) IS initialized directly without extra listing.
	cache.recordWrittenChunk("dev_brand_new", chunkNew)
	gotNew, err := cache.listDeviceChunks(ctx, "dev_brand_new")
	if err != nil {
		t.Fatalf("listDeviceChunks new: %v", err)
	}
	if len(gotNew) != 1 || gotNew[0] != chunkNew {
		t.Fatalf("expected [%s] for brand-new device, got %v", chunkNew, gotNew)
	}
}

