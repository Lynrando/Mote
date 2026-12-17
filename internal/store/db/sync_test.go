package db_test

import (
	"context"
	"encoding/json"
	"errors"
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

func TestNoteRevisionsOutboxCapturePruneDeleteAndPlainTextStrip(t *testing.T) {
	ctx := context.Background()
	store := openSyncTestStore(t)

	doc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"rev body"}]}]}`)
	type revTxExt interface {
		UpsertNoteRevision(ctx context.Context, rev model.NoteRevision) error
		DeleteNoteRevisionRow(ctx context.Context, id string) error
	}

	if err := store.WithTx(ctx, func(tx db.Tx) error {
		for i, id := range []string{"rev-1", "rev-2", "rev-3"} {
			if err := tx.InsertNoteRevision(ctx, model.NoteRevision{
				ID:          id,
				NoteID:      "note-r",
				Title:       "T" + id,
				ContentJSON: doc,
				PlainText:   "rev body",
				CreatedAt:   int64(1000 + i),
			}); err != nil {
				return err
			}
		}
		ext := tx.(revTxExt)
		if err := ext.UpsertNoteRevision(ctx, model.NoteRevision{
			ID:          "rev-3",
			NoteID:      "note-r",
			Title:       "Trev-3-updated",
			ContentJSON: doc,
			PlainText:   "rev body updated",
			Reason:      "manual",
			CreatedAt:   1002,
		}); err != nil {
			return err
		}
		// Keep 2 newest (rev-2, rev-3) -> rev-1 must be pruned and tombstoned.
		return tx.PruneNoteRevisions(ctx, "note-r", 2)
	}); err != nil {
		t.Fatalf("insert/upsert/prune revisions: %v", err)
	}

	all, err := store.ListAllNoteRevisions(ctx)
	if err != nil || len(all) != 2 || all[0].ID != "rev-2" || all[1].ID != "rev-3" || all[1].Title != "Trev-3-updated" {
		t.Fatalf("unexpected ListAllNoteRevisions: %+v err=%v", all, err)
	}

	// Verify PlainText is preserved on legacy empty-ContentJSON payload and stripped on non-empty ContentJSON.
	legacyPtr := &model.NoteRevision{ID: "rev-legacy", NoteID: "note-r", PlainText: "only text", CreatedAt: 900}
	if err := store.EnqueueSyncOutboxEntry(ctx, db.SyncEntityNoteRevision, legacyPtr.ID, db.SyncOpUpsert, legacyPtr); err != nil {
		t.Fatalf("EnqueueSyncOutboxEntry legacy rev: %v", err)
	}
	nonEmptyPtr := &model.NoteRevision{ID: "rev-ptr", NoteID: "note-r", ContentJSON: doc, PlainText: "should strip", CreatedAt: 901}
	if err := store.EnqueueSyncOutboxEntry(ctx, db.SyncEntityNoteRevision, nonEmptyPtr.ID, db.SyncOpUpsert, nonEmptyPtr); err != nil {
		t.Fatalf("EnqueueSyncOutboxEntry ptr rev: %v", err)
	}
	if nonEmptyPtr.PlainText != "should strip" {
		t.Fatalf("caller *NoteRevision.PlainText was mutated: %q", nonEmptyPtr.PlainText)
	}

	// DeleteNoteRevisionsByNote emits tombstones for remaining rows (rev-2, rev-3).
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.DeleteNoteRevisionsByNote(ctx, "note-r"); err != nil {
			return err
		}
		// Second call is a no-op with zero extra tombstones.
		if err := tx.DeleteNoteRevisionsByNote(ctx, "note-r"); err != nil {
			return err
		}
		// Direct DeleteNoteRevisionRow records a tombstone.
		return tx.(revTxExt).DeleteNoteRevisionRow(ctx, "rev-direct")
	}); err != nil {
		t.Fatalf("delete revisions: %v", err)
	}

	entries, err := store.ListSyncOutbox(ctx, 50)
	if err != nil {
		t.Fatalf("ListSyncOutbox: %v", err)
	}
	// Expected sequence: insert rev-1, rev-2, rev-3, upsert rev-3, prune tombstone rev-1,
	// legacy rev-legacy, ptr rev-ptr, deleteByNote tombstones rev-2, rev-3, direct tombstone rev-direct.
	if len(entries) != 10 {
		t.Fatalf("expected 10 outbox entries, got %d: %+v", len(entries), entries)
	}
	var decFirst model.NoteRevision
	if err := json.Unmarshal(entries[0].PayloadJSON, &decFirst); err != nil {
		t.Fatalf("unmarshal rev-1: %v", err)
	}
	if decFirst.PlainText != "" || decFirst.Reason != "auto" {
		t.Fatalf("expected stripped PlainText and normalized reason=auto, got %+v", decFirst)
	}
	if entries[4].EntityType != db.SyncEntityNoteRevision || entries[4].EntityID != "rev-1" || entries[4].OpType != db.SyncOpTombstone {
		t.Fatalf("expected prune tombstone for rev-1 at index 4, got %+v", entries[4])
	}
	var decLegacy, decPtr model.NoteRevision
	_ = json.Unmarshal(entries[5].PayloadJSON, &decLegacy)
	_ = json.Unmarshal(entries[6].PayloadJSON, &decPtr)
	if decLegacy.PlainText != "only text" {
		t.Fatalf("expected legacy revision PlainText preserved, got %q", decLegacy.PlainText)
	}
	if decPtr.PlainText != "" {
		t.Fatalf("expected pointer revision PlainText stripped, got %q", decPtr.PlainText)
	}
	if entries[7].EntityID != "rev-2" || entries[7].OpType != db.SyncOpTombstone ||
		entries[8].EntityID != "rev-3" || entries[8].OpType != db.SyncOpTombstone ||
		entries[9].EntityID != "rev-direct" || entries[9].OpType != db.SyncOpTombstone {
		t.Fatalf("unexpected delete tombstones: %+v", entries[7:])
	}
}

func TestWorkspacePrefsBatchIdempotencyAndNoteCascade(t *testing.T) {
	ctx := context.Background()
	store := openSyncTestStore(t)

	var hookCalls atomic.Int32
	store.SetOnLocalSyncWrite(func() { hookCalls.Add(1) })

	// Batch insert two prefs + delete nonexistent key -> only 2 outbox entries.
	changed, err := store.UpsertWorkspacePrefsBatchChanged(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyHomeViewMode, ValueJSON: `"list"`, UpdatedAt: 100},
		{Key: model.PrefKeyHomeSortMode, ValueJSON: `"updated"`, UpdatedAt: 100},
	}, []string{"nonexistent_key"})
	if err != nil || !changed {
		t.Fatalf("initial batch: changed=%v err=%v", changed, err)
	}
	if cnt, _ := store.CountSyncOutbox(ctx); cnt != 2 {
		t.Fatalf("expected 2 outbox entries after initial batch, got %d", cnt)
	}
	if hookCalls.Load() != 1 {
		t.Fatalf("expected 1 hook call, got %d", hookCalls.Load())
	}

	// Re-applying identical ValueJSON (even with newer UpdatedAt) + deleting nonexistent key -> 0 writes, 0 hook calls.
	changed, err = store.UpsertWorkspacePrefsBatchChanged(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyHomeViewMode, ValueJSON: `"list"`, UpdatedAt: 200},
		{Key: model.PrefKeyHomeSortMode, ValueJSON: `"updated"`, UpdatedAt: 200},
	}, []string{"still_missing"})
	if err != nil || changed {
		t.Fatalf("idempotent batch: changed=%v err=%v", changed, err)
	}
	if err := store.UpsertWorkspacePrefsBatch(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyHomeViewMode, ValueJSON: `"list"`, UpdatedAt: 300},
	}, nil); err != nil {
		t.Fatalf("UpsertWorkspacePrefsBatch no-op: %v", err)
	}
	if cnt, _ := store.CountSyncOutbox(ctx); cnt != 2 || hookCalls.Load() != 1 {
		t.Fatalf("expected zero spurious sync writes: outbox=%d hooks=%d", cnt, hookCalls.Load())
	}

	// Update one pref and delete one existing pref -> 2 new outbox entries.
	changed, err = store.UpsertWorkspacePrefsBatchChanged(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyHomeViewMode, ValueJSON: `"grid"`, UpdatedAt: 400},
	}, []string{model.PrefKeyHomeSortMode})
	if err != nil || !changed {
		t.Fatalf("update/delete batch: changed=%v err=%v", changed, err)
	}
	if got, err := store.GetWorkspacePref(ctx, model.PrefKeyHomeViewMode); err != nil || got == nil || got.ValueJSON != `"grid"` {
		t.Fatalf("unexpected GetWorkspacePref: %+v err=%v", got, err)
	}
	if got, err := store.GetWorkspacePref(ctx, model.PrefKeyHomeSortMode); err != nil || got != nil {
		t.Fatalf("expected deleted pref nil, got %+v err=%v", got, err)
	}

	// Single-row helpers + DeleteNoteRow cascade on note_property_values and note_page_width:<id> + DeleteBlobRow.
	noteID := "note-cascade"
	noteNoWidth := "note-no-width"
	widthKey := model.PrefKeyNotePageWidthPrefix + noteID
	if err := store.UpsertWorkspacePref(ctx, model.WorkspacePref{
		Key: widthKey, ValueJSON: `"wide"`, UpdatedAt: 500,
	}); err != nil {
		t.Fatalf("UpsertWorkspacePref width: %v", err)
	}
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertNote(ctx, model.Note{ID: noteID, Title: "Cascade", CreatedAt: 500, UpdatedAt: 500}); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, model.Note{ID: noteNoWidth, Title: "NoWidth", CreatedAt: 500, UpdatedAt: 500}); err != nil {
			return err
		}
		if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID: noteID, PropertyID: "prop-1", ValueType: "text", ValueJSON: `"abc"`, UpdatedAt: 500,
		}); err != nil {
			return err
		}
		return tx.UpsertBlob(ctx, model.Blob{
			SHA256: "deadbeef", ObjectKey: "blobs/de/deadbeef", SizeBytes: 4, MimeType: "image/png", CreatedAt: 500,
		})
	}); err != nil {
		t.Fatalf("seed cascade entities: %v", err)
	}
	// Clear prior outbox entries so we can inspect exact cascade entries.
	prevEntries, _ := store.ListSyncOutbox(ctx, 100)
	if err := store.DeleteSyncOutboxUpTo(ctx, prevEntries[len(prevEntries)-1].Seq); err != nil {
		t.Fatalf("DeleteSyncOutboxUpTo: %v", err)
	}

	type blobDelTx interface {
		DeleteBlobRow(ctx context.Context, sha256 string) error
	}
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.DeleteNoteRow(ctx, noteID); err != nil {
			return err
		}
		if err := tx.DeleteNoteRow(ctx, noteNoWidth); err != nil {
			return err
		}
		return tx.(blobDelTx).DeleteBlobRow(ctx, "deadbeef")
	}); err != nil {
		t.Fatalf("cascade delete: %v", err)
	}

	pvs, err := store.ListNotePropertyValuesByNote(ctx, noteID)
	if err != nil || len(pvs) != 0 {
		t.Fatalf("expected note_property_values cascaded, got %+v err=%v", pvs, err)
	}
	if got, err := store.GetWorkspacePref(ctx, widthKey); err != nil || got != nil {
		t.Fatalf("expected note_page_width pref cascaded, got %+v err=%v", got, err)
	}
	if got, err := store.GetBlob(ctx, "deadbeef"); err != nil || got != nil {
		t.Fatalf("expected blob deleted, got %+v err=%v", got, err)
	}

	out, err := store.ListSyncOutbox(ctx, 50)
	if err != nil {
		t.Fatalf("ListSyncOutbox after cascade: %v", err)
	}
	wantKeys := []string{
		db.SyncEntityKey(db.SyncEntityNotePropVal, db.NotePropValSyncID(noteID, "prop-1")),
		db.SyncEntityKey(db.SyncEntityWorkspacePref, widthKey),
		db.SyncEntityKey(db.SyncEntityNote, noteID),
		db.SyncEntityKey(db.SyncEntityNote, noteNoWidth),
		db.SyncEntityKey(db.SyncEntityBlob, "deadbeef"),
	}
	if len(out) != len(wantKeys) {
		t.Fatalf("expected %d cascade tombstones, got %d: %+v", len(wantKeys), len(out), out)
	}
	for i, wk := range wantKeys {
		gotKey := db.SyncEntityKey(out[i].EntityType, out[i].EntityID)
		if gotKey != wk || out[i].OpType != db.SyncOpTombstone {
			t.Fatalf("entry %d = (%s, %s), want (%s, tombstone)", i, gotKey, out[i].OpType, wk)
		}
	}
}

func TestCommentThreadAndWhiteboardOutboxStripDerivedFields(t *testing.T) {
	ctx := context.Background()
	store := openSyncTestStore(t)
	now := time.Now().UnixMilli()

	resolvedAt := now
	hiddenAt := now
	scene := json.RawMessage(`{"version":1,"elements":[{"id":"e1","type":"noteCard","noteId":"n-1"},{"id":"e2","type":"rect"}]}`)

	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertNote(ctx, model.Note{ID: "n-1", Title: "N1", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertCommentThread(ctx, model.CommentThread{
			ID:         "thread-12345678",
			ShortID:    "thread-1",
			NoteID:     "n-1",
			Scope:      model.CommentScopePage,
			Resolved:   true,
			ResolvedAt: &resolvedAt,
			Messages: []model.CommentMessage{
				{ID: "msg-1", ThreadID: "thread-12345678", Author: "Alice", Body: "Huge message body"},
			},
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID:              "wb-1",
			Title:           "Board",
			SceneJSON:       scene,
			ElementCount:    99,
			AttachedNoteIDs: []string{"n-1"},
			HiddenAt:        &hiddenAt,
			Hidden:          true,
			EffectiveHidden: true,
			CreatedAt:       now,
			UpdatedAt:       now,
		})
	}); err != nil {
		t.Fatalf("upsert thread & whiteboard: %v", err)
	}

	entries, err := store.ListSyncOutbox(ctx, 20)
	if err != nil || len(entries) != 3 {
		t.Fatalf("expected 3 outbox entries, got %d err=%v", len(entries), err)
	}

	var th model.CommentThread
	if err := json.Unmarshal(entries[1].PayloadJSON, &th); err != nil {
		t.Fatalf("unmarshal thread outbox: %v", err)
	}
	if th.Messages != nil || th.ShortID != "" || th.Resolved || th.ResolvedAt == nil || *th.ResolvedAt != resolvedAt {
		t.Fatalf("expected derived thread fields stripped while preserving ResolvedAt, got %+v raw=%s", th, string(entries[1].PayloadJSON))
	}

	var wb model.Whiteboard
	if err := json.Unmarshal(entries[2].PayloadJSON, &wb); err != nil {
		t.Fatalf("unmarshal whiteboard outbox: %v", err)
	}
	if wb.ElementCount != 0 || wb.AttachedNoteIDs != nil || wb.Hidden || wb.EffectiveHidden || wb.HiddenAt == nil || *wb.HiddenAt != hiddenAt {
		t.Fatalf("expected derived whiteboard fields stripped while preserving HiddenAt, got %+v raw=%s", wb, string(entries[2].PayloadJSON))
	}
}

func TestEnqueueSyncOutboxEntryInTxDuringReplay(t *testing.T) {
	ctx := context.Background()
	store := openSyncTestStore(t)

	var hookCalls atomic.Int32
	store.SetOnLocalSyncWrite(func() { hookCalls.Add(1) })

	now := time.Now().UnixMilli()
	rev := model.NoteRevision{
		ID:          "conflict-rev-1",
		NoteID:      "note-1",
		Title:       "Conflict",
		ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
		PlainText:   "strip me",
		Reason:      "sync_conflict",
		CreatedAt:   now,
	}

	// Rolled-back replay tx must NOT insert outbox entry or fire onLocalSyncWrite.
	boom := errors.New("abort replay")
	err := store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
		if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityNoteRevision, rev.ID, db.SyncOpUpsert, rev); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("expected boom error, got %v", err)
	}
	if hookCalls.Load() != 0 {
		t.Fatalf("expected 0 hook calls on rollback, got %d", hookCalls.Load())
	}
	if cnt, _ := store.CountSyncOutbox(ctx); cnt != 0 {
		t.Fatalf("expected 0 outbox rows on rollback, got %d", cnt)
	}

	// Committed replay tx: normal writes stay suppressed before & after EnqueueSyncOutboxEntryInTx,
	// only the explicit entry is queued, and onLocalSyncWrite fires once after commit.
	if err := store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertNote(ctx, model.Note{ID: "note-1", Title: "Remote", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityNoteRevision, rev.ID, db.SyncOpUpsert, rev); err != nil {
			return err
		}
		return tx.UpsertFolder(ctx, model.Folder{ID: "f-remote", Name: "RemoteDir", CreatedAt: now, UpdatedAt: now})
	}); err != nil {
		t.Fatalf("WithSyncReplayTx commit: %v", err)
	}
	if hookCalls.Load() != 1 {
		t.Fatalf("expected 1 post-commit hook call, got %d", hookCalls.Load())
	}
	entries, err := store.ListSyncOutbox(ctx, 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected exactly 1 outbox entry from replay tx, got %+v err=%v", entries, err)
	}
	if entries[0].EntityType != db.SyncEntityNoteRevision || entries[0].EntityID != rev.ID || entries[0].OpType != db.SyncOpUpsert {
		t.Fatalf("unexpected outbox entry: %+v", entries[0])
	}
	var decoded model.NoteRevision
	if err := json.Unmarshal(entries[0].PayloadJSON, &decoded); err != nil {
		t.Fatalf("unmarshal conflict rev: %v", err)
	}
	if decoded.PlainText != "" || decoded.Reason != "sync_conflict" {
		t.Fatalf("unexpected decoded conflict rev: %+v", decoded)
	}

	// Verify SyncMetaLastSnapshotWatermarks is cleared by ResetSyncBookkeeping.
	if err := store.SetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks, `{"dev_a":3}`); err != nil {
		t.Fatalf("SetSyncMeta watermarks: %v", err)
	}
	if err := store.ResetSyncBookkeeping(ctx); err != nil {
		t.Fatalf("ResetSyncBookkeeping: %v", err)
	}
	if got, err := store.GetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks); err != nil || got != "" {
		t.Fatalf("expected last_snapshot_watermarks cleared, got %q err=%v", got, err)
	}
}

func TestAddOnLocalSyncWriteMultiListenersAndReplaceWipe(t *testing.T) {
	ctx := context.Background()
	store := openSyncTestStore(t)

	var primaryCalls, listener1Calls, listener2Calls atomic.Int32
	store.SetOnLocalSyncWrite(func() { primaryCalls.Add(1) })
	store.AddOnLocalSyncWrite(func() { listener1Calls.Add(1) })
	store.AddOnLocalSyncWrite(func() { listener2Calls.Add(1) })

	now := time.Now().UnixMilli()
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertFolder(ctx, model.Folder{ID: model.SysFolderInboxID, Name: "Inbox", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		return tx.UpsertNote(ctx, model.Note{ID: "user-note-1", Title: "Local", CreatedAt: now, UpdatedAt: now})
	}); err != nil {
		t.Fatalf("WithTx write: %v", err)
	}
	if primaryCalls.Load() != 1 || listener1Calls.Load() != 1 || listener2Calls.Load() != 1 {
		t.Fatalf("expected all 3 hooks called once, got primary=%d l1=%d l2=%d", primaryCalls.Load(), listener1Calls.Load(), listener2Calls.Load())
	}

	// Clearing primary SetOnLocalSyncWrite must NOT clobber AddOnLocalSyncWrite listeners.
	store.SetOnLocalSyncWrite(nil)
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{ID: "user-note-2", Title: "Second", CreatedAt: now, UpdatedAt: now})
	}); err != nil {
		t.Fatalf("WithTx second write: %v", err)
	}
	if primaryCalls.Load() != 1 || listener1Calls.Load() != 2 || listener2Calls.Load() != 2 {
		t.Fatalf("expected listeners to survive SetOnLocalSyncWrite(nil), got primary=%d l1=%d l2=%d", primaryCalls.Load(), listener1Calls.Load(), listener2Calls.Load())
	}

	// WipeNonBuiltinDataForSyncReplace preserves built-in system IDs and emits zero tombstones/outbox rows.
	if err := store.WipeNonBuiltinDataForSyncReplace(ctx, "00000000-0000-7000-8000-"); err != nil {
		t.Fatalf("WipeNonBuiltinDataForSyncReplace: %v", err)
	}
	if f, err := store.GetFolder(ctx, model.SysFolderInboxID); err != nil || f == nil {
		t.Fatalf("expected built-in Inbox folder preserved, got %+v err=%v", f, err)
	}
	if n, err := store.GetNote(ctx, "user-note-1"); err != nil || n != nil {
		t.Fatalf("expected user note wiped, got %+v err=%v", n, err)
	}
	if cnt, err := store.CountSyncOutbox(ctx); err != nil || cnt != 0 {
		t.Fatalf("expected 0 outbox entries after wipe, got %d err=%v", cnt, err)
	}
	if tombs, err := store.ListAllSyncTombstones(ctx); err != nil || len(tombs) != 0 {
		t.Fatalf("expected 0 tombstones after wipe, got %+v err=%v", tombs, err)
	}
}
