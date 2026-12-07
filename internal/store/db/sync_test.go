package db_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func openSyncTestStore(t *testing.T) *db.SQLStore {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.EnableSyncCapture(ctx, "dev_test"); err != nil {
		t.Fatalf("EnableSyncCapture: %v", err)
	}
	return store
}

func TestSyncOutboxBatchAtomicityAndOrdering(t *testing.T) {
	ctx := context.Background()
	store := openSyncTestStore(t)

	var hookCalls atomic.Int32
	store.SetOnLocalSyncWrite(func() {
		hookCalls.Add(1)
	})

	// Empty batch must return early without firing hook or inserting rows.
	if err := store.EnqueueSyncOutboxBatch(ctx, nil); err != nil {
		t.Fatalf("empty batch: %v", err)
	}
	if err := store.EnqueueSyncOutboxBatch(ctx, []db.SyncOutboxEnqueueItem{}); err != nil {
		t.Fatalf("empty slice batch: %v", err)
	}
	if hookCalls.Load() != 0 {
		t.Fatalf("expected 0 hook calls for empty batch, got %d", hookCalls.Load())
	}

	now := time.Now().UnixMilli()
	noteContent := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"hello world"}]}]}`)
	note := model.Note{
		ID:          "note-1",
		Title:       "First",
		ContentJSON: noteContent,
		PlainText:   "hello world",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	noteUpdated := note
	noteUpdated.Title = "Second"
	noteEmptyJSON := model.Note{
		ID:        "note-legacy",
		Title:     "Legacy",
		PlainText: "legacy plaintext only",
		CreatedAt: now,
		UpdatedAt: now,
	}

	items := []db.SyncOutboxEnqueueItem{
		{EntityType: db.SyncEntityFolder, EntityID: "folder-1", OpType: db.SyncOpUpsert, Payload: model.Folder{ID: "folder-1", Name: "Work"}},
		{EntityType: db.SyncEntityNote, EntityID: "note-1", OpType: db.SyncOpUpsert, Payload: note},
		{EntityType: db.SyncEntityNote, EntityID: "note-1", OpType: db.SyncOpUpsert, Payload: &noteUpdated},
		{EntityType: db.SyncEntityNote, EntityID: "note-legacy", OpType: db.SyncOpUpsert, Payload: noteEmptyJSON},
		{EntityType: db.SyncEntityFolder, EntityID: "folder-old", OpType: db.SyncOpTombstone},
	}
	if err := store.EnqueueSyncOutboxBatch(ctx, items); err != nil {
		t.Fatalf("EnqueueSyncOutboxBatch: %v", err)
	}
	if hookCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 hook call for batch tx, got %d", hookCalls.Load())
	}
	// Caller's pointer payload must not be mutated.
	if noteUpdated.PlainText != "hello world" {
		t.Fatalf("expected caller Note.PlainText preserved, got %q", noteUpdated.PlainText)
	}

	entries, err := store.ListSyncOutbox(ctx, 20)
	if err != nil {
		t.Fatalf("ListSyncOutbox: %v", err)
	}
	if len(entries) != len(items) {
		t.Fatalf("expected %d outbox entries, got %d", len(items), len(entries))
	}

	// Verify strict seq ordering, strictly monotonic HLCs, and base_hlc chaining on duplicate entity.
	for i := range entries {
		if entries[i].EntityType != items[i].EntityType || entries[i].EntityID != items[i].EntityID || entries[i].OpType != items[i].OpType {
			t.Fatalf("entry %d mismatch: got %+v want %+v", i, entries[i], items[i])
		}
		if i > 0 {
			if entries[i].Seq <= entries[i-1].Seq {
				t.Fatalf("seq not strictly ascending at %d: %d <= %d", i, entries[i].Seq, entries[i-1].Seq)
			}
			if db.CompareHLC(entries[i].HLC, entries[i-1].HLC) <= 0 {
				t.Fatalf("HLC not strictly ascending at %d: %s <= %s", i, entries[i].HLC, entries[i-1].HLC)
			}
		}
	}
	if entries[1].BaseHLC != "" || entries[2].BaseHLC != entries[1].HLC {
		t.Fatalf("expected second note-1 entry to chain BaseHLC=%q, got first=%q second=%q", entries[1].HLC, entries[1].BaseHLC, entries[2].BaseHLC)
	}

	// Verify PlainText is omitted for notes with ContentJSON and kept when ContentJSON is empty.
	var decodedNote1, decodedNote1Ptr, decodedLegacy model.Note
	if err := json.Unmarshal(entries[1].PayloadJSON, &decodedNote1); err != nil {
		t.Fatalf("unmarshal note1: %v", err)
	}
	if decodedNote1.PlainText != "" {
		t.Fatalf("expected PlainText stripped from model.Note outbox payload, got %q", decodedNote1.PlainText)
	}
	if err := json.Unmarshal(entries[2].PayloadJSON, &decodedNote1Ptr); err != nil {
		t.Fatalf("unmarshal *note1: %v", err)
	}
	if decodedNote1Ptr.PlainText != "" {
		t.Fatalf("expected PlainText stripped from *model.Note outbox payload, got %q", decodedNote1Ptr.PlainText)
	}
	if err := json.Unmarshal(entries[3].PayloadJSON, &decodedLegacy); err != nil {
		t.Fatalf("unmarshal legacy note: %v", err)
	}
	if decodedLegacy.PlainText != "legacy plaintext only" {
		t.Fatalf("expected PlainText preserved when ContentJSON is empty, got %q", decodedLegacy.PlainText)
	}

	// Verify last_hlc sync_meta equals the final item's HLC and tombstone was persisted.
	lastHLC, err := store.GetSyncMeta(ctx, db.SyncMetaLastHLC)
	if err != nil || lastHLC != entries[len(entries)-1].HLC {
		t.Fatalf("expected last_hlc=%q, got %q err=%v", entries[len(entries)-1].HLC, lastHLC, err)
	}
	tombs, err := store.ListAllSyncTombstones(ctx)
	if err != nil || len(tombs) != 1 || tombs[0].EntityID != "folder-old" {
		t.Fatalf("expected tombstone for folder-old, got %+v err=%v", tombs, err)
	}

	// Atomicity check: an invalid payload mid-batch must roll back the entire batch.
	badBatch := []db.SyncOutboxEnqueueItem{
		{EntityType: db.SyncEntityFolder, EntityID: "should-rollback-1", OpType: db.SyncOpUpsert, Payload: model.Folder{ID: "should-rollback-1", Name: "Temp"}},
		{EntityType: db.SyncEntityFolder, EntityID: "bad-payload", OpType: db.SyncOpUpsert, Payload: make(chan int)},
		{EntityType: db.SyncEntityFolder, EntityID: "should-rollback-2", OpType: db.SyncOpTombstone},
	}
	if err := store.EnqueueSyncOutboxBatch(ctx, badBatch); err == nil {
		t.Fatal("expected error for unmarshalable payload in batch")
	}
	if hookCalls.Load() != 1 {
		t.Fatalf("failed batch must not invoke onLocalSyncWrite; calls=%d", hookCalls.Load())
	}
	afterEntries, err := store.ListSyncOutbox(ctx, 20)
	if err != nil || len(afterEntries) != len(items) {
		t.Fatalf("expected rolled-back batch to leave %d rows, got %d err=%v", len(items), len(afterEntries), err)
	}
	afterLastHLC, _ := store.GetSyncMeta(ctx, db.SyncMetaLastHLC)
	if afterLastHLC != lastHLC {
		t.Fatalf("expected last_hlc unchanged after rollback: got %q want %q", afterLastHLC, lastHLC)
	}
	heads, err := store.ListAllSyncEntityHeads(ctx)
	if err != nil {
		t.Fatalf("ListAllSyncEntityHeads: %v", err)
	}
	for _, h := range heads {
		if h.EntityID == "should-rollback-1" || h.EntityID == "should-rollback-2" {
			t.Fatalf("rolled-back entity head leaked: %+v", h)
		}
	}
}

func TestSyncOutboxKeysMetaAndAppliedFilesBatchHelpers(t *testing.T) {
	ctx := context.Background()
	store := openSyncTestStore(t)

	items := []db.SyncOutboxEnqueueItem{
		{EntityType: db.SyncEntityFolder, EntityID: "f1", OpType: db.SyncOpUpsert, Payload: model.Folder{ID: "f1"}},
		{EntityType: db.SyncEntityNote, EntityID: "n1", OpType: db.SyncOpUpsert, Payload: model.Note{ID: "n1"}},
		{EntityType: db.SyncEntityNote, EntityID: "n1", OpType: db.SyncOpUpsert, Payload: model.Note{ID: "n1"}},
		{EntityType: db.SyncEntityView, EntityID: "v1", OpType: db.SyncOpUpsert, Payload: model.View{ID: "v1"}},
	}
	if err := store.EnqueueSyncOutboxBatch(ctx, items); err != nil {
		t.Fatalf("EnqueueSyncOutboxBatch: %v", err)
	}

	allKeys, err := store.ListSyncOutboxKeys(ctx, 0)
	if err != nil {
		t.Fatalf("ListSyncOutboxKeys(0): %v", err)
	}
	if len(allKeys) != 3 {
		t.Fatalf("expected 3 distinct outbox keys, got %v", allKeys)
	}
	for _, want := range []string{
		db.SyncEntityKey(db.SyncEntityFolder, "f1"),
		db.SyncEntityKey(db.SyncEntityNote, "n1"),
		db.SyncEntityKey(db.SyncEntityView, "v1"),
	} {
		if _, ok := allKeys[want]; !ok {
			t.Fatalf("missing expected key %q in %v", want, allKeys)
		}
	}

	limitedKeys, err := store.ListSyncOutboxKeys(ctx, 2)
	if err != nil {
		t.Fatalf("ListSyncOutboxKeys(2): %v", err)
	}
	if len(limitedKeys) != 2 {
		t.Fatalf("expected 2 keys for limit=2, got %v", limitedKeys)
	}

	// SetSyncMetaBatch: empty is a no-op, populated writes all keys in one tx.
	if err := store.SetSyncMetaBatch(ctx, nil); err != nil {
		t.Fatalf("SetSyncMetaBatch(nil): %v", err)
	}
	if err := store.SetSyncMetaBatch(ctx, map[db.SyncMetaKey]string{
		db.SyncMetaVaultID:      "vault-xyz",
		db.SyncMetaLastSyncDir:  "/tmp/sync",
		db.SyncMetaLastSyncedAt: "1700000000000",
	}); err != nil {
		t.Fatalf("SetSyncMetaBatch: %v", err)
	}
	if got, _ := store.GetSyncMeta(ctx, db.SyncMetaVaultID); got != "vault-xyz" {
		t.Fatalf("vault_id mismatch: %q", got)
	}
	if got, _ := store.GetSyncMeta(ctx, db.SyncMetaLastSyncDir); got != "/tmp/sync" {
		t.Fatalf("last_sync_dir mismatch: %q", got)
	}
	if got, _ := store.GetSyncMeta(ctx, db.SyncMetaLastSyncedAt); got != "1700000000000" {
		t.Fatalf("last_synced_at mismatch: %q", got)
	}

	// MarkSyncAppliedFilesBatch: empty is a no-op, populated inserts and upserts cleanly.
	if err := store.MarkSyncAppliedFilesBatch(ctx, nil); err != nil {
		t.Fatalf("MarkSyncAppliedFilesBatch(nil): %v", err)
	}
	batch := []db.SyncAppliedFile{
		{DeviceID: "dev_a", FileName: "000001.moteop", SHA256: "subsumed-by-snapshot", AppliedAt: 100},
		{DeviceID: "dev_a", FileName: "000002.moteop", SHA256: "subsumed-by-snapshot", AppliedAt: 101},
		{DeviceID: "dev_b", FileName: "000001.moteop", SHA256: "abc123", AppliedAt: 102},
	}
	if err := store.MarkSyncAppliedFilesBatch(ctx, batch); err != nil {
		t.Fatalf("MarkSyncAppliedFilesBatch: %v", err)
	}
	applied, err := store.ListSyncAppliedFiles(ctx)
	if err != nil {
		t.Fatalf("ListSyncAppliedFiles: %v", err)
	}
	if len(applied) != 3 || applied["dev_a/000002.moteop"].SHA256 != "subsumed-by-snapshot" || applied["dev_b/000001.moteop"].AppliedAt != 102 {
		t.Fatalf("unexpected applied files: %+v", applied)
	}
	// Upsert conflict updates sha256 + applied_at.
	if err := store.MarkSyncAppliedFilesBatch(ctx, []db.SyncAppliedFile{
		{DeviceID: "dev_b", FileName: "000001.moteop", SHA256: "def456", AppliedAt: 200},
	}); err != nil {
		t.Fatalf("MarkSyncAppliedFilesBatch upsert: %v", err)
	}
	applied, _ = store.ListSyncAppliedFiles(ctx)
	if applied["dev_b/000001.moteop"].SHA256 != "def456" || applied["dev_b/000001.moteop"].AppliedAt != 200 {
		t.Fatalf("expected upsert update, got %+v", applied["dev_b/000001.moteop"])
	}
}
