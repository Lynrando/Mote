package db_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestSQLiteOpenDualPoolAndSchemaConstraints(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mote.db")
	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	if err := store.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	// Built-in global Tags property must exist immediately after Open.
	tagsDef, err := store.GetPropertyDef(ctx, model.SysPropTagsID)
	if err != nil || tagsDef == nil {
		t.Fatalf("expected builtin Tags property, got %v err=%v", tagsDef, err)
	}
	if tagsDef.Name != "Tags" || tagsDef.Type != "multi_select" {
		t.Fatalf("unexpected builtin Tags def: %+v", tagsDef)
	}

	// CHECK constraint: folder_id and database_id are mutually exclusive.
	now := time.Now().UnixMilli()
	fID := model.NewUUIDv7()
	dID := model.SysDefaultDatabaseID
	err = store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:          model.NewUUIDv7(),
			FolderID:    &fID,
			DatabaseID:  &dID,
			Title:       "Bad placement",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
			CreatedAt:   now,
			UpdatedAt:   now,
		})
	})
	if err == nil {
		t.Fatal("expected SQLite CHECK constraint error when both folder_id and database_id are set")
	}

	// Valid note roundtrip with content_json.
	noteID := model.NewUUIDv7()
	err = store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertFolder(ctx, model.Folder{
			ID:        fID,
			Name:      "Work",
			SortOrder: "a0",
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			return err
		}
		return tx.UpsertNote(ctx, model.Note{
			ID:          noteID,
			FolderID:    &fID,
			Title:       "Local Note",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"hello"}]}]}`),
			PlainText:   "hello",
			Excerpt:     "hello",
			Pinned:      true,
			CreatedAt:   now,
			UpdatedAt:   now,
		})
	})
	if err != nil {
		t.Fatalf("valid insert: %v", err)
	}

	got, err := store.GetNote(ctx, noteID)
	if err != nil || got == nil {
		t.Fatalf("GetNote: %v", err)
	}
	if got.Title != "Local Note" || !bool(got.Pinned) || got.FolderID == nil || *got.FolderID != fID {
		t.Fatalf("unexpected note: %+v", got)
	}
}

func TestBuiltinTemplatesSeedingAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mote.db")

	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}

	// 1. Fresh DB must seed exactly 3 Chinese built-in templates.
	tpls, err := store.ListTemplates(ctx)
	if err != nil {
		t.Fatalf("ListTemplates: %v", err)
	}
	if len(tpls) != 3 {
		t.Fatalf("expected 3 seeded built-in templates, got %d", len(tpls))
	}
	names := []string{tpls[0].Name, tpls[1].Name, tpls[2].Name}
	if names[0] != "会议纪要" || names[1] != "读书笔记" || names[2] != "技术方案" {
		t.Fatalf("unexpected built-in template names: %v", names)
	}
	for _, tpl := range tpls {
		if tpl.Scope != "any" || tpl.Icon == "" || len(tpl.ContentJSON) == 0 {
			t.Fatalf("unexpected built-in template metadata: %+v", tpl)
		}
	}

	// 2. Soft-delete all 3 built-in templates, close & reopen DB -> MUST NOT re-seed deleted built-ins!
	now := time.Now().UnixMilli()
	err = store.WithTx(ctx, func(tx db.Tx) error {
		for _, tpl := range tpls {
			tpl.DeletedAt = &now
			tpl.UpdatedAt = now
			if err := tx.UpsertTemplate(ctx, tpl); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("soft delete built-ins: %v", err)
	}
	_ = store.Close()

	store2, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen sqlite: %v", err)
	}
	defer store2.Close()

	afterReopen, err := store2.ListTemplates(ctx)
	if err != nil {
		t.Fatalf("ListTemplates after reopen: %v", err)
	}
	if len(afterReopen) != 3 {
		t.Fatalf("expected 3 soft-deleted rows (not re-seeded), got %d", len(afterReopen))
	}
	for _, tpl := range afterReopen {
		if tpl.DeletedAt == nil {
			t.Fatalf("expected soft-deleted template %q to stay deleted after reopen", tpl.Name)
		}
	}

	// 3. Upsert & Get custom template with tags and properties.
	customID := model.NewUUIDv7()
	err = store2.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertTemplate(ctx, model.Template{
			ID:           customID,
			Name:         "自定义周报",
			Icon:         "🗓️",
			Description:  "每周总结",
			Scope:        "database",
			TitlePattern: "{{date}} 周报",
			ContentJSON:  json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"{{weekday}}"}]}]}`),
			Tags:         []string{"周报", "复盘"},
			Properties: map[string]model.TemplatePropertyDraft{
				"prop-status": {ValueType: "select", ValueJSON: `"doing"`},
			},
			SortOrder: "a3",
			CreatedAt: now,
			UpdatedAt: now,
		})
	})
	if err != nil {
		t.Fatalf("UpsertTemplate custom: %v", err)
	}

	got, err := store2.GetTemplate(ctx, customID)
	if err != nil || got == nil {
		t.Fatalf("GetTemplate: %v", err)
	}
	if got.Name != "自定义周报" || got.Scope != "database" || len(got.Tags) != 2 || got.Properties["prop-status"].ValueJSON != `"doing"` {
		t.Fatalf("unexpected custom template round-trip: %+v", got)
	}
}

func TestNoteLinksRepositoryLifecycleAndTrashFiltering(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mote.db")
	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	now := time.Now().UnixMilli()
	noteA := model.NewUUIDv7()
	noteB := model.NewUUIDv7()
	noteC := model.NewUUIDv7()

	err = store.WithTx(ctx, func(tx db.Tx) error {
		for _, n := range []model.Note{
			{ID: noteA, Title: "Source A", ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`), CreatedAt: now, UpdatedAt: now + 10},
			{ID: noteB, Title: "Target B", ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`), CreatedAt: now, UpdatedAt: now + 20},
			{ID: noteC, Title: "Source C", ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`), CreatedAt: now, UpdatedAt: now + 30},
		} {
			if err := tx.UpsertNote(ctx, n); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed notes: %v", err)
	}

	// ReplaceNoteLinks: supports multiple headings, deduplicates duplicate (source, target, heading), skips self-links.
	if err := store.ReplaceNoteLinks(ctx, noteA, []model.NoteLink{
		{TargetNoteID: noteB, Heading: "Intro", Context: "See B#Intro", CreatedAt: now},
		{TargetNoteID: noteB, Heading: "Intro", Context: "Duplicate ignored", CreatedAt: now},
		{TargetNoteID: noteB, Heading: "Summary", Context: "See B#Summary", CreatedAt: now},
		{TargetNoteID: noteA, Heading: "", Context: "Self link ignored", CreatedAt: now},
	}); err != nil {
		t.Fatalf("ReplaceNoteLinks A: %v", err)
	}
	if err := store.ReplaceNoteLinks(ctx, noteC, []model.NoteLink{
		{TargetNoteID: noteB, Heading: "", Context: "C references B", CreatedAt: now},
	}); err != nil {
		t.Fatalf("ReplaceNoteLinks C: %v", err)
	}

	outA, err := store.ListOutlinks(ctx, noteA)
	if err != nil || len(outA) != 2 {
		t.Fatalf("expected 2 outlinks for A, got %+v err=%v", outA, err)
	}
	blB, err := store.ListBacklinks(ctx, noteB)
	if err != nil || len(blB) != 3 {
		t.Fatalf("expected 3 backlinks for B, got %+v err=%v", blB, err)
	}
	// Source C has newer UpdatedAt than Source A so C comes first.
	if blB[0].SourceNoteID != noteC {
		t.Fatalf("expected newest source C first, got %+v", blB)
	}
	counts, err := store.GetBacklinkCounts(ctx)
	if err != nil || counts[noteB] != 3 {
		t.Fatalf("expected backlink count 3 for B, got %v err=%v", counts, err)
	}

	// Soft-delete Source A -> ListBacklinks & GetBacklinkCounts immediately hide A's links.
	delAt := now + 100
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		n, err := tx.GetNote(ctx, noteA)
		if err != nil {
			return err
		}
		n.DeletedAt = &delAt
		return tx.UpsertNote(ctx, *n)
	}); err != nil {
		t.Fatalf("soft-delete A: %v", err)
	}
	blB, err = store.ListBacklinks(ctx, noteB)
	if err != nil || len(blB) != 1 || blB[0].SourceNoteID != noteC {
		t.Fatalf("expected only C backlink after soft-deleting A, got %+v err=%v", blB, err)
	}
	counts, err = store.GetBacklinkCounts(ctx)
	if err != nil || counts[noteB] != 1 {
		t.Fatalf("expected backlink count 1 after soft-deleting A, got %v err=%v", counts, err)
	}

	// Permanently delete Target B -> all note_links referencing B are physically removed.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.DeleteNoteRow(ctx, noteB)
	}); err != nil {
		t.Fatalf("DeleteNoteRow B: %v", err)
	}
	outC, err := store.ListOutlinks(ctx, noteC)
	if err != nil || len(outC) != 0 {
		t.Fatalf("expected 0 outlinks on C after permanently deleting B, got %+v err=%v", outC, err)
	}
}

func TestNoteRevisionsStorePruneAndDeleteCascade(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	noteID := model.NewUUIDv7()
	base := time.Now().UnixMilli()
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:          noteID,
			Title:       "Draft",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
			CreatedAt:   base,
			UpdatedAt:   base,
		})
	}); err != nil {
		t.Fatalf("insert note: %v", err)
	}

	// Insert 45 revisions and prune to keep 40.
	var newestID, oldestID string
	for i := 0; i < 45; i++ {
		revID := model.NewUUIDv7()
		if i == 0 {
			oldestID = revID
		}
		newestID = revID
		if err := store.WithTx(ctx, func(tx db.Tx) error {
			if err := tx.InsertNoteRevision(ctx, model.NoteRevision{
				ID:          revID,
				NoteID:      noteID,
				Title:       "Version",
				ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
				PlainText:   "body",
				Reason:      "auto",
				CreatedAt:   base + int64(i*1000),
			}); err != nil {
				return err
			}
			return tx.PruneNoteRevisions(ctx, noteID, 40)
		}); err != nil {
			t.Fatalf("insert/prune rev %d: %v", i, err)
		}
	}

	revs, err := store.ListNoteRevisions(ctx, noteID, 100)
	if err != nil {
		t.Fatalf("ListNoteRevisions: %v", err)
	}
	if len(revs) != 40 {
		t.Fatalf("expected 40 retained revisions after prune, got %d", len(revs))
	}
	if revs[0].ID != newestID {
		t.Fatalf("expected newest revision first (%s), got %s", newestID, revs[0].ID)
	}

	latest, err := store.GetLatestNoteRevision(ctx, noteID)
	if err != nil || latest == nil || latest.ID != newestID {
		t.Fatalf("GetLatestNoteRevision = %+v, err=%v", latest, err)
	}
	prunedOld, err := store.GetNoteRevision(ctx, noteID, oldestID)
	if err != nil || prunedOld != nil {
		t.Fatalf("expected oldest revision pruned, got %+v err=%v", prunedOld, err)
	}

	// Permanent DeleteNoteRow cascades removal of note_revisions.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.DeleteNoteRow(ctx, noteID)
	}); err != nil {
		t.Fatalf("DeleteNoteRow: %v", err)
	}
	afterDel, err := store.ListNoteRevisions(ctx, noteID, 40)
	if err != nil || len(afterDel) != 0 {
		t.Fatalf("expected 0 revisions after DeleteNoteRow, got %d err=%v", len(afterDel), err)
	}
}

func TestWhiteboardsStoreLifecycleAndFiltering(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	now := time.Now().UnixMilli()
	folderA := model.NewUUIDv7()
	folderB := model.NewUUIDv7()
	wbStandalone := model.NewUUIDv7()
	wbEmbedded := model.NewUUIDv7()
	wbDeleted := model.NewUUIDv7()
	delAt := now + 50

	scene2 := json.RawMessage(`{"version":1,"viewport":{"x":10,"y":20,"zoom":1.5},"elements":[{"id":"e1","type":"rect"},{"id":"e2","type":"arrow"}]}`)
	thumb := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 60"><rect width="40" height="20"/></svg>`

	err = store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertFolder(ctx, model.Folder{ID: folderA, Name: "A", SortOrder: "a0", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertFolder(ctx, model.Folder{ID: folderB, Name: "B", SortOrder: "a1", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID:           wbStandalone,
			FolderID:     &folderA,
			Title:        "Architecture",
			SceneJSON:    scene2,
			ThumbnailSVG: thumb,
			Pinned:       true,
			IsEmbedded:   false,
			CreatedAt:    now,
			UpdatedAt:    now + 30,
		}); err != nil {
			return err
		}
		if err := tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID:         wbEmbedded,
			FolderID:   &folderA,
			Title:      "Embedded Sketch",
			SceneJSON:  json.RawMessage(`{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[{"id":"e3"}]}`),
			IsEmbedded: true,
			CreatedAt:  now,
			UpdatedAt:  now + 20,
		}); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID:        wbDeleted,
			FolderID:  &folderA,
			Title:     "Trashed Board",
			CreatedAt: now,
			UpdatedAt: now + 10,
			DeletedAt: &delAt,
		})
	})
	if err != nil {
		t.Fatalf("seed whiteboards: %v", err)
	}

	// GetWhiteboard computes element_count and restores default scene_json if empty.
	got, err := store.GetWhiteboard(ctx, wbStandalone)
	if err != nil || got == nil {
		t.Fatalf("GetWhiteboard standalone: %v", err)
	}
	if got.Title != "Architecture" || !got.Pinned || got.IsEmbedded || got.ElementCount != 2 || got.ThumbnailSVG != thumb {
		t.Fatalf("unexpected standalone whiteboard: %+v", got)
	}

	// ListWhiteboardSummaries filtering matrix
	onlyActiveStandalone, err := store.ListWhiteboardSummaries(ctx, false, false)
	if err != nil || len(onlyActiveStandalone) != 1 || onlyActiveStandalone[0].ID != wbStandalone || onlyActiveStandalone[0].ElementCount != 2 {
		t.Fatalf("ListWhiteboardSummaries(false,false) = %+v, err=%v", onlyActiveStandalone, err)
	}
	activeAll, err := store.ListWhiteboardSummaries(ctx, false, true)
	if err != nil || len(activeAll) != 2 {
		t.Fatalf("ListWhiteboardSummaries(false,true) = %+v, err=%v", activeAll, err)
	}
	allIncludingDeleted, err := store.ListWhiteboardSummaries(ctx, true, true)
	if err != nil || len(allIncludingDeleted) != 3 {
		t.Fatalf("ListWhiteboardSummaries(true,true) = %+v, err=%v", allIncludingDeleted, err)
	}

	// ListWhiteboards returns full SceneJSON
	fullList, err := store.ListWhiteboards(ctx, false, true)
	if err != nil || len(fullList) != 2 || len(fullList[0].SceneJSON) == 0 {
		t.Fatalf("ListWhiteboards(false,true) = %+v, err=%v", fullList, err)
	}

	// ReparentActiveWhiteboardsInFolder moves active boards to folderB, leaving soft-deleted board untouched.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.ReparentActiveWhiteboardsInFolder(ctx, folderA, &folderB, now+100)
	}); err != nil {
		t.Fatalf("ReparentActiveWhiteboardsInFolder: %v", err)
	}
	gotS, _ := store.GetWhiteboard(ctx, wbStandalone)
	gotD, _ := store.GetWhiteboard(ctx, wbDeleted)
	if gotS.FolderID == nil || *gotS.FolderID != folderB {
		t.Fatalf("expected active board reparented to folderB, got %v", gotS.FolderID)
	}
	if gotD.FolderID == nil || *gotD.FolderID != folderA {
		t.Fatalf("expected deleted board folder_id preserved as folderA, got %v", gotD.FolderID)
	}

	// ClearWhiteboardsFolder clears folder_id to NULL across all boards referencing folderB.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.ClearWhiteboardsFolder(ctx, folderB, now+200)
	}); err != nil {
		t.Fatalf("ClearWhiteboardsFolder: %v", err)
	}
	gotS, _ = store.GetWhiteboard(ctx, wbStandalone)
	if gotS.FolderID != nil {
		t.Fatalf("expected folder_id cleared to nil, got %v", *gotS.FolderID)
	}

	// Permanent DeleteWhiteboardRow
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.DeleteWhiteboardRow(ctx, wbDeleted)
	}); err != nil {
		t.Fatalf("DeleteWhiteboardRow: %v", err)
	}
	gone, err := store.GetWhiteboard(ctx, wbDeleted)
	if err != nil || gone != nil {
		t.Fatalf("expected deleted row gone, got %+v err=%v", gone, err)
	}
}
