package syncfolder_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

type testDevice struct {
	name    string
	dataDir string
	store   *db.SQLStore
	blobSvc *blob.Service
	ops     *noteops.Service
	mgr     *syncfolder.Manager
}

func newTestDevice(t *testing.T, devID, syncDir string, snapThresh int) *testDevice {
	t.Helper()
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), devID)
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open(%s): %v", devID, err)
	}
	blobStore, err := local.New(dataDir)
	if err != nil {
		_ = store.Close()
		t.Fatalf("local.New(%s): %v", devID, err)
	}
	blobSvc := blob.NewService(store, blobStore, 20<<20, filepath.Join(dataDir, "thumbs"), 32)
	broker := events.NewBroker()
	ops := noteops.NewService(store, broker)

	mgr, err := syncfolder.New(syncfolder.Options{
		Store:             store,
		DataDir:           dataDir,
		SyncDir:           syncDir,
		DeviceID:          devID,
		SnapshotThreshold: snapThresh,
	})
	if err != nil {
		_ = store.Close()
		t.Fatalf("syncfolder.New(%s): %v", devID, err)
	}

	d := &testDevice{
		name:    devID,
		dataDir: dataDir,
		store:   store,
		blobSvc: blobSvc,
		ops:     ops,
		mgr:     mgr,
	}
	t.Cleanup(func() {
		mgr.Close()
		_ = store.Close()
	})
	return d
}

func makeTestPNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 32, G: 120, B: 230, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestSyncFolderMultiDeviceFullWorkflowBlobsTombstoneAndSnapshot(t *testing.T) {
	ctx := context.Background()
	syncDir := filepath.Join(t.TempDir(), "GoogleDrive-MoteSync")

	// Device A starts with pre-existing local data BEFORE enabling sync (tests baseline seeding too).
	devA := newTestDevice(t, "dev_mac_a", "", 2)
	folder, err := devA.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Engineering"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	note1, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Sync Spec",
		Content:  "Local SQLite stays in ~/.mote and links to [[Roadmap]].",
		FolderID: &folder.ID,
		Tags:     []string{"sync", "architecture"},
	})
	if err != nil {
		t.Fatalf("CreateNote 1: %v", err)
	}
	note2, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Roadmap",
		Content:  "Q4 milestone linked from [[Sync Spec]].",
		FolderID: &folder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote 2: %v", err)
	}
	pngBytes := makeTestPNGBytes(t, 24, 24)
	upBlob, err := devA.blobSvc.Upload(ctx, "image/png", bytes.NewReader(pngBytes), nil, nil)
	if err != nil {
		t.Fatalf("blob Upload: %v", err)
	}
	col, err := devA.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:     "Tasks",
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if _, err := devA.ops.CreateCollectionRecord(ctx, col.ID, noteops.CreateCollectionRecordInput{
		Title:      "Ship folder sync",
		Properties: map[string]any{"Status": "In progress"},
	}); err != nil {
		t.Fatalf("CreateCollectionRecord: %v", err)
	}
	wb, err := devA.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title: "Architecture Board",
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	if _, err := devA.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: note1.ID,
		Scope:  model.CommentScopePage,
		Body:   "Looks solid!",
	}); err != nil {
		t.Fatalf("CreateCommentThread: %v", err)
	}

	// Now connect Device A to the empty Google Drive sync folder.
	repA, err := devA.mgr.Reconfigure(ctx, syncDir)
	if err != nil {
		t.Fatalf("devA Reconfigure: %v", err)
	}
	if repA.BaselineSeeded == 0 || repA.PushedChunks != 1 || repA.BlobsPushed != 1 {
		t.Fatalf("unexpected devA initial sync report: %+v", repA)
	}

	// CRITICAL INVARIANT: ZERO SQLite files inside syncDir!
	for _, forbidden := range []string{"mote.db", "mote.db-wal", "mote.db-shm"} {
		if _, err := os.Stat(filepath.Join(syncDir, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("syncDir MUST NOT contain SQLite file %s", forbidden)
		}
	}
	if _, err := os.Stat(filepath.Join(syncDir, "manifest.json")); err != nil {
		t.Fatalf("expected manifest.json in syncDir: %v", err)
	}

	// Device B joins the same Sync Folder with a fresh empty local SQLite.
	devB := newTestDevice(t, "dev_mac_b", syncDir, 2)
	repB, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB SyncNow: %v", err)
	}
	if repB.PulledChunks != 1 || repB.BlobsPulled != 1 {
		t.Fatalf("unexpected devB pull report: %+v", repB)
	}

	// Verify Device B hydrated notes, tags, backlinks, collection records, whiteboard, comments, and blob bytes!
	gotNote1B, err := devB.ops.GetNote(ctx, note1.ID)
	if err != nil {
		t.Fatalf("devB GetNote(note1): %v", err)
	}
	if gotNote1B.Title != "Sync Spec" || len(gotNote1B.Tags) != 2 {
		t.Fatalf("unexpected hydrated note1 on B: title=%q tags=%v", gotNote1B.Title, gotNote1B.Tags)
	}
	blB, err := devB.ops.GetBacklinks(ctx, note2.ID)
	if err != nil || len(blB.Backlinks) == 0 {
		t.Fatalf("expected hydrated backlinks for Roadmap on B, got %+v err=%v", blB, err)
	}
	blobBytesB, _, err := devB.blobSvc.ReadBytes(ctx, upBlob.SHA256)
	if err != nil || !bytes.Equal(blobBytesB, pngBytes) {
		t.Fatalf("expected synced blob bytes on B to match, err=%v len=%d", err, len(blobBytesB))
	}
	wbB, err := devB.ops.GetWhiteboard(ctx, wb.ID)
	if err != nil || wbB.Title != "Architecture Board" {
		t.Fatalf("expected synced whiteboard on B, got %+v err=%v", wbB, err)
	}
	commentsB, err := devB.ops.ListComments(ctx, note1.ID, "all")
	if err != nil || len(commentsB) != 1 {
		t.Fatalf("expected 1 synced comment thread on B, got %d err=%v", len(commentsB), err)
	}
	colRecsB, err := devB.ops.ListCollectionRecords(ctx, col.ID, "", 20, 0)
	if err != nil || len(colRecsB.Records) != 1 || colRecsB.Records[0].Title != "Ship folder sync" {
		t.Fatalf("expected synced collection record on B, got %+v err=%v", colRecsB, err)
	}

	// Device B permanently deletes note2 -> tombstone propagates to Device A and does NOT resurrect.
	if _, err := devB.ops.DeleteNote(ctx, note2.ID, true); err != nil {
		t.Fatalf("devB DeleteNote permanent: %v", err)
	}
	repB2, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB SyncNow 2: %v", err)
	}
	if repB2.PushedChunks != 1 || !repB2.SnapshotWritten {
		t.Fatalf("expected devB chunk push + snapshot compaction (threshold=2), got %+v", repB2)
	}

	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA SyncNow 2: %v", err)
	}
	if _, err := devA.ops.GetNote(ctx, note2.ID); err == nil {
		t.Fatal("expected permanently deleted note2 to be deleted on Device A via tombstone")
	}

	// Brand-new Device C joins AFTER snapshot compaction: hydrates from snapshot cleanly and sees tombstone.
	devC := newTestDevice(t, "dev_mac_c", syncDir, 200)
	repC, err := devC.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devC SyncNow: %v", err)
	}
	if repC.PulledSnapshots != 1 {
		t.Fatalf("expected devC to hydrate via compacted snapshot, got %+v", repC)
	}
	if _, err := devC.ops.GetNote(ctx, note1.ID); err != nil {
		t.Fatalf("expected note1 on devC: %v", err)
	}
	if _, err := devC.ops.GetNote(ctx, note2.ID); err == nil {
		t.Fatal("expected permanently deleted note2 to remain deleted on devC")
	}
}

func TestSyncFolderConcurrentNoteConflictPreservesLoserRevisionAndMergesTags(t *testing.T) {
	ctx := context.Background()
	syncDir := filepath.Join(t.TempDir(), "SyncConflicts")

	devA := newTestDevice(t, "dev_a", syncDir, 200)
	devB := newTestDevice(t, "dev_b", syncDir, 200)

	note, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Shared Plan",
		Content: "Initial paragraph.",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA initial sync: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB initial sync: %v", err)
	}

	// Offline concurrent edits on BOTH devices to the same note AND concurrent new tags!
	bodyA := "Edited offline on Mac A."
	if _, err := devA.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{
		Content: &bodyA,
		AddTags: []string{"alpha"},
	}); err != nil {
		t.Fatalf("devA offline edit: %v", err)
	}

	time.Sleep(5 * time.Millisecond)
	bodyB := "Edited offline on Mac B."
	if _, err := devB.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{
		Content: &bodyB,
		AddTags: []string{"beta"},
	}); err != nil {
		t.Fatalf("devB offline edit: %v", err)
	}

	// Both devices push and pull.
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA push: %v", err)
	}
	repB, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB sync: %v", err)
	}
	repA, err := devA.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devA pull: %v", err)
	}

	if repA.ConflictsSaved+repB.ConflictsSaved == 0 {
		t.Fatalf("expected concurrent note edit conflict recorded into note_revisions, repA=%+v repB=%+v", repA, repB)
	}

	// Both devices MUST converge on the exact same winning text AND have the loser saved in note_revisions!
	gotA, _ := devA.ops.GetNote(ctx, note.ID)
	gotB, _ := devB.ops.GetNote(ctx, note.ID)
	if gotA.PlainText != gotB.PlainText {
		t.Fatalf("devices did not converge on note content: A=%q vs B=%q", gotA.PlainText, gotB.PlainText)
	}
	revsA, err := devA.store.ListNoteRevisions(ctx, note.ID, 20)
	if err != nil {
		t.Fatalf("devA ListNoteRevisions: %v", err)
	}
	foundConflictRev := false
	for _, r := range revsA {
		if r.Reason == "sync_conflict" && strings.Contains(r.PlainText, "Mac A") {
			foundConflictRev = true
		}
	}
	if !foundConflictRev {
		t.Fatalf("expected loser edit preserved in note_revisions with reason=sync_conflict on devA, got %+v", revsA)
	}

	// Global Tags property_definition MUST preserve BOTH #alpha and #beta via options union merge!
	propA, err := devA.store.GetPropertyDef(ctx, model.SysPropTagsID)
	if err != nil || propA == nil {
		t.Fatalf("devA GetPropertyDef(Tags): %v", err)
	}
	var cfgA struct {
		Options map[string]struct {
			Label string `json:"label"`
		} `json:"options"`
	}
	if err := json.Unmarshal([]byte(propA.ConfigJSON), &cfgA); err != nil {
		t.Fatalf("unmarshal Tags config_json: %v", err)
	}
	labels := make(map[string]bool)
	for _, opt := range cfgA.Options {
		labels[opt.Label] = true
	}
	if !labels["alpha"] || !labels["beta"] {
		t.Fatalf("expected union of concurrent tags {alpha, beta}, got %v", labels)
	}
}

func TestSyncFolderBreaksConcurrentFolderCyclesAndSkipsPartialChunks(t *testing.T) {
	ctx := context.Background()
	syncDir := filepath.Join(t.TempDir(), "SyncCyclesAndPartial")

	devA := newTestDevice(t, "dev_a", syncDir, 200)
	devB := newTestDevice(t, "dev_b", syncDir, 200)

	fX, err := devA.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "FolderX"})
	if err != nil {
		t.Fatalf("CreateFolder X: %v", err)
	}
	fY, err := devA.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "FolderY"})
	if err != nil {
		t.Fatalf("CreateFolder Y: %v", err)
	}
	_, _ = devA.mgr.SyncNow(ctx)
	_, _ = devB.mgr.SyncNow(ctx)

	// Offline cycle: A moves X under Y; B moves Y under X.
	if _, err := devA.ops.UpdateFolder(ctx, fX.ID, noteops.UpdateFolderInput{ParentID: &fY.ID, HasParentID: true}); err != nil {
		t.Fatalf("devA move X->Y: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := devB.ops.UpdateFolder(ctx, fY.ID, noteops.UpdateFolderInput{ParentID: &fX.ID, HasParentID: true}); err != nil {
		t.Fatalf("devB move Y->X: %v", err)
	}

	_, _ = devA.mgr.SyncNow(ctx)
	_, _ = devB.mgr.SyncNow(ctx)
	_, _ = devA.mgr.SyncNow(ctx)

	// Verify no cycle exists on Device A!
	gotX, _ := devA.store.GetFolder(ctx, fX.ID)
	gotY, _ := devA.store.GetFolder(ctx, fY.ID)
	if gotX.ParentID != nil && *gotX.ParentID == fY.ID && gotY.ParentID != nil && *gotY.ParentID == fX.ID {
		t.Fatalf("folder cycle X<->Y was NOT broken: X.Parent=%v Y.Parent=%v", gotX.ParentID, gotY.ParentID)
	}

	// Drop a truncated/partial cloud-drive chunk into ops/dev_partial/ -> must be skipped, NOT marked applied!
	partialDir := filepath.Join(syncDir, "ops", "dev_partial")
	if err := os.MkdirAll(partialDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	badFile := filepath.Join(partialDir, "000001_9999999999999-0000-dev_partial_deadbeef.jsonl.gz")
	if err := os.WriteFile(badFile, []byte("truncated-not-valid-gzip"), 0o644); err != nil {
		t.Fatalf("write partial chunk: %v", err)
	}
	rep, err := devA.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("SyncNow with partial file should not fail hard: %v", err)
	}
	if rep.SkippedMalformed != 1 {
		t.Fatalf("expected SkippedMalformed == 1, got %+v", rep)
	}
	applied, _ := devA.store.ListSyncAppliedFiles(ctx)
	if _, marked := applied["dev_partial/"+filepath.Base(badFile)]; marked {
		t.Fatal("partial/corrupt chunk must NOT be marked as applied")
	}
}
