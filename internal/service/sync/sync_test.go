package sync_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/gc"
	"github.com/Lynrando/Mote/internal/service/hub"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func strPtr(s string) *string { return &s }
func i64Ptr(v int64) *int64   { return &v }

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}

func openTestSync(t *testing.T) (*db.SQLStore, *syncsvc.Service, *hub.Hub) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "sync.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := hub.New()
	svc := syncsvc.NewService(store, h, 30)
	return store, svc, h
}

func TestResolveFolderTreeTwoPhaseWithDeletedCycleTrap(t *testing.T) {
	// 1. Live cycle A <-> B: A has older parent_hlc, so A's edge is detached (arg min(parent_hlc, id)).
	folders1 := []model.Folder{
		{ID: "f-b", ParentID: strPtr("f-a"), ParentHLC: "1764201600002-0000-devb0000"},
		{ID: "f-a", ParentID: strPtr("f-b"), ParentHLC: "1764201600001-0000-deva0000"},
	}
	tree1 := syncsvc.ResolveFolderTree(folders1)
	if !tree1.DetachedCycles["f-a"] || tree1.DetachedCycles["f-b"] {
		t.Fatalf("expected only f-a detached, got %+v", tree1.DetachedCycles)
	}
	if tree1.EffectiveParent["f-a"] != nil {
		t.Fatalf("expected f-a effective parent nil, got %v", *tree1.EffectiveParent["f-a"])
	}
	if tree1.EffectiveParent["f-b"] == nil || *tree1.EffectiveParent["f-b"] != "f-a" {
		t.Fatalf("expected f-b effective parent f-a, got %v", tree1.EffectiveParent["f-b"])
	}

	// Reversing input order must yield identical result (order-independent convergence).
	folders1Rev := []model.Folder{folders1[1], folders1[0]}
	tree1Rev := syncsvc.ResolveFolderTree(folders1Rev)
	if !tree1Rev.DetachedCycles["f-a"] || tree1Rev.EffectiveParent["f-a"] != nil || *tree1Rev.EffectiveParent["f-b"] != "f-a" {
		t.Fatalf("ResolveFolderTree not order-independent: %+v", tree1Rev)
	}

	// 2. Deleted cycle trap: D1 <-> D2 (both soft-deleted) with alive child C and alive note N pointing to D1!
	// Phase 1 breaks cycle across ALL non-purged folders (including soft-deleted), so Phase 2 terminates cleanly!
	folders2 := []model.Folder{
		{ID: "d1", ParentID: strPtr("d2"), ParentHLC: "1764201600001-0000-deva0000", DeletedAt: i64Ptr(100)},
		{ID: "d2", ParentID: strPtr("d1"), ParentHLC: "1764201600002-0000-devb0000", DeletedAt: i64Ptr(100)},
		{ID: "alive-child", ParentID: strPtr("d1"), ParentHLC: "1764201600003-0000-devc0000"},
	}
	tree2 := syncsvc.ResolveFolderTree(folders2)
	if !tree2.DetachedCycles["d1"] {
		t.Fatalf("expected d1 detached in deleted cycle, got %+v", tree2.DetachedCycles)
	}
	if tree2.EffectiveParent["alive-child"] != nil {
		t.Fatalf("expected alive-child to fall back to root nil, got %v", *tree2.EffectiveParent["alive-child"])
	}
	if noteParent := tree2.ResolveNoteFolder(strPtr("d1")); noteParent != nil {
		t.Fatalf("expected note in deleted cycle to fall back to Inbox nil, got %v", *noteParent)
	}

	// 3. Nearest living ancestor: AliveRoot -> DeletedMid -> AliveLeaf.
	folders3 := []model.Folder{
		{ID: "root-alive", ParentID: nil, ParentHLC: "100-0000-a"},
		{ID: "mid-deleted", ParentID: strPtr("root-alive"), ParentHLC: "101-0000-a", DeletedAt: i64Ptr(500)},
		{ID: "leaf-alive", ParentID: strPtr("mid-deleted"), ParentHLC: "102-0000-a"},
	}
	tree3 := syncsvc.ResolveFolderTree(folders3)
	if got := tree3.EffectiveParent["leaf-alive"]; got == nil || *got != "root-alive" {
		t.Fatalf("expected leaf-alive effective parent root-alive, got %v", got)
	}
	if got := tree3.ResolveNoteFolder(strPtr("mid-deleted")); got == nil || *got != "root-alive" {
		t.Fatalf("expected note under mid-deleted to resolve to root-alive, got %v", got)
	}
}

func TestPushPlacementMutualExclusionAndLWW(t *testing.T) {
	ctx := context.Background()
	store, svc, _ := openTestSync(t)

	// 1. Reject note_meta with BOTH folder_id and database_id -> BadRequestError (400).
	_, err := svc.Push(ctx, "dev-a", []syncsvc.PushOp{
		{
			OpID:       "op-invalid-both",
			EntityType: "note_meta",
			EntityID:   "note-1",
			HLC:        "1764201600001-0000-deva0000",
			Payload: mustJSON(t, model.Note{
				ID:           "note-1",
				FolderID:     strPtr("folder-1"),
				DatabaseID:   strPtr(model.SysDefaultDatabaseID),
				PlacementHLC: "1764201600001-0000-deva0000",
				UpdatedHLC:   "1764201600001-0000-deva0000",
			}),
		},
	})
	if !syncsvc.IsBadRequest(err) {
		t.Fatalf("expected BadRequestError for dual placement, got %v", err)
	}

	// 2. Device A moves note-1 to folder-1 at HLC 100; Device B moves note-1 to Database at HLC 200.
	// Atomic placement_hlc must overwrite (folder_id, database_id) as one pair -> (nil, SysDefaultDatabaseID).
	res, err := svc.Push(ctx, "dev-a", []syncsvc.PushOp{
		{
			OpID:       "op-folder-create",
			EntityType: "folder",
			EntityID:   "folder-1",
			HLC:        "1764201600001-0000-deva0000",
			Payload: mustJSON(t, model.Folder{
				ID:         "folder-1",
				Name:       "Work",
				SortOrder:  "a0",
				UpdatedHLC: "1764201600001-0000-deva0000",
				NameHLC:    "1764201600001-0000-deva0000",
				SortHLC:    "1764201600001-0000-deva0000",
			}),
		},
		{
			OpID:       "op-move-folder",
			EntityType: "note_meta",
			EntityID:   "note-1",
			HLC:        "1764201600100-0000-deva0000",
			Payload: mustJSON(t, model.Note{
				ID:           "note-1",
				FolderID:     strPtr("folder-1"),
				DatabaseID:   nil,
				PlacementHLC: "1764201600100-0000-deva0000",
				Title:        "Title A",
				TitleHLC:     "1764201600300-0000-deva0000", // newer title on A
				UpdatedHLC:   "1764201600300-0000-deva0000",
			}),
		},
	})
	if err != nil || len(res.Accepted) != 2 {
		t.Fatalf("push 1 failed: res=%+v err=%v", res, err)
	}

	// Device B moves note-1 to database at HLC 200, with older Title B at HLC 150.
	_, err = svc.Push(ctx, "dev-b", []syncsvc.PushOp{
		{
			OpID:       "op-move-db",
			EntityType: "note_meta",
			EntityID:   "note-1",
			HLC:        "1764201600200-0000-devb0000",
			Payload: mustJSON(t, model.Note{
				ID:           "note-1",
				FolderID:     nil,
				DatabaseID:   strPtr(model.SysDefaultDatabaseID),
				PlacementHLC: "1764201600200-0000-devb0000",
				Title:        "Title B Old",
				TitleHLC:     "1764201600150-0000-devb0000",
				Pinned:       true,
				PinnedHLC:    "1764201600200-0000-devb0000",
				UpdatedHLC:   "1764201600200-0000-devb0000",
			}),
		},
	})
	if err != nil {
		t.Fatalf("push 2 failed: %v", err)
	}

	var merged *model.Note
	_ = store.WithTx(ctx, func(tx db.Tx) error {
		merged, err = tx.GetNote(ctx, "note-1")
		return err
	})
	if merged.FolderID != nil {
		t.Fatalf("expected folder_id=nil after atomic placement overwrite, got %q", *merged.FolderID)
	}
	if merged.DatabaseID == nil || *merged.DatabaseID != model.SysDefaultDatabaseID {
		t.Fatalf("expected database_id=%s, got %v", model.SysDefaultDatabaseID, merged.DatabaseID)
	}
	if merged.Title != "Title A" {
		t.Fatalf("expected field-level title_hlc to keep Title A, got %q", merged.Title)
	}
	if !merged.Pinned {
		t.Fatal("expected field-level pinned_hlc to set pinned=true")
	}

	// Idempotent replay of op-move-db must return identical server_seq without adding new events.
	seqBefore, _ := store.GetLatestSeq(ctx)
	replay, err := svc.Push(ctx, "dev-b", []syncsvc.PushOp{
		{
			OpID:       "op-move-db",
			EntityType: "note_meta",
			EntityID:   "note-1",
			HLC:        "1764201600200-0000-devb0000",
			Payload:    mustJSON(t, model.Note{ID: "note-1"}),
		},
	})
	if err != nil {
		t.Fatalf("idempotent replay failed: %v", err)
	}
	seqAfter, _ := store.GetLatestSeq(ctx)
	if seqBefore != seqAfter || replay.Accepted[0].ServerSeq != seqBefore {
		t.Fatalf("idempotent op incremented seq: before=%d after=%d accepted=%+v", seqBefore, seqAfter, replay.Accepted)
	}
}

func TestFolderRawLWWCycleWarningDeleteWinsAndPurgeReparent(t *testing.T) {
	ctx := context.Background()
	store, svc, _ := openTestSync(t)

	// Push cycle: folder-a -> folder-b (older HLC), folder-b -> folder-a (newer HLC).
	res, err := svc.Push(ctx, "dev-a", []syncsvc.PushOp{
		{
			OpID:       "op-f-a",
			EntityType: "folder",
			EntityID:   "folder-a",
			HLC:        "1764201600001-0000-deva0000",
			Payload: mustJSON(t, model.Folder{
				ID:         "folder-a",
				ParentID:   strPtr("folder-b"),
				Name:       "Folder A",
				SortOrder:  "a0",
				ParentHLC:  "1764201600001-0000-deva0000",
				NameHLC:    "1764201600001-0000-deva0000",
				SortHLC:    "1764201600001-0000-deva0000",
				UpdatedHLC: "1764201600001-0000-deva0000",
			}),
		},
		{
			OpID:       "op-f-b",
			EntityType: "folder",
			EntityID:   "folder-b",
			HLC:        "1764201600002-0000-devb0000",
			Payload: mustJSON(t, model.Folder{
				ID:         "folder-b",
				ParentID:   strPtr("folder-a"),
				Name:       "Folder B",
				SortOrder:  "a1",
				ParentHLC:  "1764201600002-0000-devb0000",
				NameHLC:    "1764201600002-0000-devb0000",
				SortHLC:    "1764201600002-0000-devb0000",
				UpdatedHLC: "1764201600002-0000-devb0000",
			}),
		},
	})
	if err != nil {
		t.Fatalf("push cycle failed: %v", err)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Code != "folder_cycle_detached" || res.Warnings[0].FolderID != "folder-a" {
		t.Fatalf("expected warning folder_cycle_detached for folder-a, got %+v", res.Warnings)
	}

	// Verify Raw LWW: DB still holds raw parent_id="folder-b" on folder-a (no fabricated HLC mutation!).
	var rawA *model.Folder
	_ = store.WithTx(ctx, func(tx db.Tx) error {
		rawA, err = tx.GetFolder(ctx, "folder-a")
		return err
	})
	if rawA.ParentID == nil || *rawA.ParentID != "folder-b" {
		t.Fatalf("expected Raw LWW parent_id=folder-b preserved in DB, got %v", rawA.ParentID)
	}

	// Delete-Wins on folder: soft-delete folder-b, then push a rename with higher updated_hlc -> stays deleted!
	delAt := int64(1_000_000)
	_, err = svc.Push(ctx, "dev-a", []syncsvc.PushOp{
		{
			OpID:       "op-del-fb",
			EntityType: "folder",
			EntityID:   "folder-b",
			HLC:        "1764201600010-0000-deva0000",
			Payload: mustJSON(t, model.Folder{
				ID:         "folder-b",
				DeletedAt:  &delAt,
				DeletedHLC: strPtr("1764201600010-0000-deva0000"),
				UpdatedHLC: "1764201600010-0000-deva0000",
			}),
		},
		{
			OpID:       "op-rename-fb-after-del",
			EntityType: "folder",
			EntityID:   "folder-b",
			HLC:        "1764201600020-0000-devb0000",
			Payload: mustJSON(t, model.Folder{
				ID:         "folder-b",
				Name:       "Renamed Offline",
				NameHLC:    "1764201600020-0000-devb0000",
				UpdatedHLC: "1764201600020-0000-devb0000",
			}),
		},
	})
	if err != nil {
		t.Fatalf("delete+rename folder failed: %v", err)
	}
	var fb *model.Folder
	_ = store.WithTx(ctx, func(tx db.Tx) error {
		fb, err = tx.GetFolder(ctx, "folder-b")
		return err
	})
	if fb.DeletedAt == nil {
		t.Fatal("expected Delete-Wins: rename must NOT revive soft-deleted folder")
	}

	// Explicit Trash restore via revived_hlc > deleted_hlc revives folder-b.
	_, err = svc.Push(ctx, "dev-a", []syncsvc.PushOp{
		{
			OpID:       "op-revive-fb",
			EntityType: "folder",
			EntityID:   "folder-b",
			HLC:        "1764201600030-0000-deva0000",
			Payload: mustJSON(t, model.Folder{
				ID:         "folder-b",
				RevivedHLC: strPtr("1764201600030-0000-deva0000"),
				UpdatedHLC: "1764201600030-0000-deva0000",
			}),
		},
	})
	if err != nil {
		t.Fatalf("revive folder failed: %v", err)
	}
	_ = store.WithTx(ctx, func(tx db.Tx) error {
		fb, err = tx.GetFolder(ctx, "folder-b")
		return err
	})
	if fb.DeletedAt != nil {
		t.Fatal("expected explicit revived_hlc to revive folder-b")
	}

	// Test PurgeExpiredFolders reparents surviving child & note to nearest alive ancestor before deletion!
	baseTime := time.UnixMilli(1_764_201_600_000)
	svc.SetNowFunc(func() time.Time { return baseTime })

	oldDeletedAt := baseTime.Add(-31 * 24 * time.Hour).UnixMilli()
	_, err = svc.Push(ctx, "dev-a", []syncsvc.PushOp{
		{
			OpID: "op-root", EntityType: "folder", EntityID: "root-alive", HLC: "1764201600100-0000-deva0000",
			Payload: mustJSON(t, model.Folder{ID: "root-alive", Name: "Root", SortOrder: "a0", UpdatedHLC: "1764201600100-0000-deva0000", NameHLC: "1764201600100-0000-deva0000"}),
		},
		{
			OpID: "op-mid-exp", EntityType: "folder", EntityID: "mid-expired", HLC: "1764201600101-0000-deva0000",
			Payload: mustJSON(t, model.Folder{
				ID: "mid-expired", ParentID: strPtr("root-alive"), Name: "Old", SortOrder: "a0",
				ParentHLC: "1764201600101-0000-deva0000", UpdatedHLC: "1764201600101-0000-deva0000",
				DeletedAt: &oldDeletedAt, DeletedHLC: strPtr("1764201600102-0000-deva0000"),
			}),
		},
		{
			OpID: "op-child", EntityType: "folder", EntityID: "child-alive", HLC: "1764201600103-0000-deva0000",
			Payload: mustJSON(t, model.Folder{
				ID: "child-alive", ParentID: strPtr("mid-expired"), Name: "Child", SortOrder: "a0",
				ParentHLC: "1764201600103-0000-deva0000", UpdatedHLC: "1764201600103-0000-deva0000",
			}),
		},
		{
			OpID: "op-note-in-mid", EntityType: "note_meta", EntityID: "note-in-mid", HLC: "1764201600104-0000-deva0000",
			Payload: mustJSON(t, model.Note{
				ID: "note-in-mid", FolderID: strPtr("mid-expired"), PlacementHLC: "1764201600104-0000-deva0000",
				Title: "Surviving Note", TitleHLC: "1764201600104-0000-deva0000", UpdatedHLC: "1764201600104-0000-deva0000",
			}),
		},
	})
	if err != nil {
		t.Fatalf("seed purge test: %v", err)
	}

	purged, err := svc.PurgeExpiredFolders(ctx)
	if err != nil || purged != 1 {
		t.Fatalf("PurgeExpiredFolders: purged=%d err=%v", purged, err)
	}

	var child *model.Folder
	var note *model.Note
	var gone *model.Folder
	_ = store.WithTx(ctx, func(tx db.Tx) error {
		child, _ = tx.GetFolder(ctx, "child-alive")
		note, _ = tx.GetNote(ctx, "note-in-mid")
		gone, _ = tx.GetFolder(ctx, "mid-expired")
		return nil
	})
	if gone != nil {
		t.Fatal("expected mid-expired physically deleted")
	}
	if child.ParentID == nil || *child.ParentID != "root-alive" {
		t.Fatalf("expected child-alive reparented to root-alive, got %v", child.ParentID)
	}
	if note.FolderID == nil || *note.FolderID != "root-alive" {
		t.Fatalf("expected note-in-mid reparented to root-alive, got %v", note.FolderID)
	}
}

func TestMultiSelectAddWinsBootstrapAnd410Gone(t *testing.T) {
	ctx := context.Background()
	store, svc, _ := openTestSync(t)

	t0 := time.UnixMilli(1_764_201_600_000)
	svc.SetNowFunc(func() time.Time { return t0 })

	// Push entities across all 6 bootstrap stages + concurrent multi_select tags.
	_, err := svc.Push(ctx, "dev-a", []syncsvc.PushOp{
		{
			OpID: "op-db", EntityType: "database", EntityID: model.SysDefaultDatabaseID, HLC: "1764201600001-0000-deva0000",
			Payload: mustJSON(t, model.Database{ID: model.SysDefaultDatabaseID, Name: "Table", SortOrder: "a0", UpdatedHLC: "1764201600001-0000-deva0000"}),
		},
		{
			OpID: "op-fl", EntityType: "folder", EntityID: "fl-1", HLC: "1764201600002-0000-deva0000",
			Payload: mustJSON(t, model.Folder{ID: "fl-1", Name: "Journal", SortOrder: "a0", UpdatedHLC: "1764201600002-0000-deva0000"}),
		},
		{
			OpID: "op-pd", EntityType: "property_def", EntityID: model.SysPropTagsID, HLC: "1764201600003-0000-deva0000",
			Payload: mustJSON(t, model.PropertyDefinition{ID: model.SysPropTagsID, Name: "Tags", Type: "multi_select", ConfigJSON: `{"options":{}}`, SortOrder: "a0", UpdatedHLC: "1764201600003-0000-deva0000"}),
		},
		{
			OpID: "op-vw", EntityType: "view", EntityID: "vw-1", HLC: "1764201600004-0000-deva0000",
			Payload: mustJSON(t, model.View{ID: "vw-1", Name: "All", ViewType: "list", SortOrder: "a0", UpdatedHLC: "1764201600004-0000-deva0000"}),
		},
		{
			OpID: "op-n1", EntityType: "note_meta", EntityID: "n-1", HLC: "1764201600005-0000-deva0000",
			Payload: mustJSON(t, model.Note{ID: "n-1", Title: "Note 1", TitleHLC: "1764201600005-0000-deva0000", UpdatedHLC: "1764201600005-0000-deva0000"}),
		},
		{
			OpID: "op-pv-a", EntityType: "property_val", EntityID: "n-1:" + model.SysPropTagsID, HLC: "1764201600006-0000-deva0000",
			Payload: mustJSON(t, model.NotePropertyValue{
				NoteID: "n-1", PropertyID: model.SysPropTagsID, ValueType: "multi_select",
				ValueJSON:  `{"opt-a":{"present":true,"hlc":"1764201600006-0000-deva0000"},"opt-tie":{"present":false,"hlc":"1764201600006-0000-same0000"}}`,
				UpdatedHLC: "1764201600006-0000-deva0000",
			}),
		},
	})
	if err != nil {
		t.Fatalf("seed push failed: %v", err)
	}

	// Device B concurrently adds opt-b and adds opt-tie with SAME HLC -> Add-Wins keeps opt-a, opt-b, AND opt-tie=true!
	_, err = svc.Push(ctx, "dev-b", []syncsvc.PushOp{
		{
			OpID: "op-pv-b", EntityType: "property_val", EntityID: "n-1:" + model.SysPropTagsID, HLC: "1764201600006-0000-devb0000",
			Payload: mustJSON(t, model.NotePropertyValue{
				NoteID: "n-1", PropertyID: model.SysPropTagsID, ValueType: "multi_select",
				ValueJSON:  `{"opt-b":{"present":true,"hlc":"1764201600006-0000-devb0000"},"opt-tie":{"present":true,"hlc":"1764201600006-0000-same0000"}}`,
				UpdatedHLC: "1764201600006-0000-devb0000",
			}),
		},
	})
	if err != nil {
		t.Fatalf("push multi_select B failed: %v", err)
	}

	var pv *model.NotePropertyValue
	_ = store.WithTx(ctx, func(tx db.Tx) error {
		pv, err = tx.GetNotePropertyValue(ctx, "n-1", model.SysPropTagsID)
		return err
	})
	var set map[string]model.MultiSelectEntry
	if err := json.Unmarshal([]byte(pv.ValueJSON), &set); err != nil {
		t.Fatalf("unmarshal multi_select: %v", err)
	}
	if !set["opt-a"].Present || !set["opt-b"].Present || !set["opt-tie"].Present {
		t.Fatalf("Add-Wins merge failed: %+v", set)
	}

	// Walk full Bootstrap sequence and verify strict stage order.
	var visitedStages []string
	stage := ""
	afterID := ""
	var firstBootstrapSeq int64
	for {
		page, err := svc.Bootstrap(ctx, stage, afterID, 50)
		if err != nil {
			t.Fatalf("Bootstrap(%s): %v", stage, err)
		}
		if firstBootstrapSeq == 0 {
			firstBootstrapSeq = page.BootstrapSeq
		}
		visitedStages = append(visitedStages, page.Stage)
		if !page.HasMore {
			break
		}
		stage = page.NextStage
		afterID = page.NextAfterID
	}
	if len(visitedStages) != len(syncsvc.BootstrapStages) {
		t.Fatalf("visited stages %v, want %v", visitedStages, syncsvc.BootstrapStages)
	}
	for i, want := range syncsvc.BootstrapStages {
		if visitedStages[i] != want {
			t.Fatalf("stage[%d] = %q, want %q", i, visitedStages[i], want)
		}
	}

	// Advance clock by 65 days and run GC to prune old sync_events -> advances min_available_seq.
	gcRunner := gc.NewRunner(store, svc, nil, nil, nil)
	gcRunner.SetNowFunc(func() time.Time { return t0.Add(65 * 24 * time.Hour) })
	rep, err := gcRunner.RunOnce(ctx)
	if err != nil {
		t.Fatalf("gc RunOnce: %v", err)
	}
	if rep.EventsPruned == 0 || rep.NewMinSeq < firstBootstrapSeq {
		t.Fatalf("expected pruned events and advanced min_available_seq, got %+v", rep)
	}

	// Pull with stale cursor (since=1 < min_available_seq) must return CursorExpiredError (410 Gone).
	_, err = svc.Pull(ctx, "dev-c", 1, 50)
	ce, ok := syncsvc.AsCursorExpired(err)
	if !ok || ce.MinAvailableSeq != rep.NewMinSeq {
		t.Fatalf("expected CursorExpiredError(min=%d), got err=%v", rep.NewMinSeq, err)
	}

	// Pull at since == min_available_seq must succeed!
	pullRes, err := svc.Pull(ctx, "dev-c", rep.NewMinSeq, 50)
	if err != nil || len(pullRes.Events) != 0 {
		t.Fatalf("expected valid pull at min_available_seq, got res=%+v err=%v", pullRes, err)
	}
}
