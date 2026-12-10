package db_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"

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

	// 1. Fresh DB must NOT auto-seed legacy global system templates (templates live inside Collections, #40).
	tpls, err := store.ListTemplates(ctx)
	if err != nil {
		t.Fatalf("ListTemplates: %v", err)
	}
	if len(tpls) != 0 {
		t.Fatalf("expected 0 legacy global templates on fresh DB, got %d", len(tpls))
	}

	// 2. Upsert two Collection-scoped templates (one default) and verify database_id + is_default round-trip.
	now := time.Now().UnixMilli()
	colID := model.NewUUIDv7()
	tpl1ID := model.NewUUIDv7()
	tpl2ID := model.NewUUIDv7()
	err = store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertDatabase(ctx, model.Database{
			ID:        colID,
			Name:      "Roadmap",
			SortOrder: "a0",
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			return err
		}
		if err := tx.UpsertTemplate(ctx, model.Template{
			ID:           tpl1ID,
			DatabaseID:   &colID,
			IsDefault:    true,
			Name:         "Feature Spec",
			Icon:         "📐",
			Description:  "Structured spec",
			Scope:        "database",
			TitlePattern: "Feature Spec — {{date}}",
			ContentJSON:  json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"{{weekday}}"}]}]}`),
			Tags:         []string{"spec"},
			Properties: map[string]model.TemplatePropertyDraft{
				"prop-status": {ValueType: "status", ValueJSON: `"opt_todo"`},
			},
			SortOrder: "a0",
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			return err
		}
		return tx.UpsertTemplate(ctx, model.Template{
			ID:           tpl2ID,
			DatabaseID:   &colID,
			IsDefault:    false,
			Name:         "Bug Report",
			Icon:         "🐛",
			Scope:        "database",
			TitlePattern: "Bug — {{date}}",
			ContentJSON:  json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
			Properties:   map[string]model.TemplatePropertyDraft{},
			SortOrder:    "a1",
			CreatedAt:    now + 1,
			UpdatedAt:    now + 1,
		})
	})
	if err != nil {
		t.Fatalf("UpsertTemplate collection templates: %v", err)
	}

	// ClearDefaultTemplateForDatabase keeps only tpl2ID as default when switching default.
	err = store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.ClearDefaultTemplateForDatabase(ctx, colID, tpl2ID, now+10); err != nil {
			return err
		}
		t2, err := tx.GetTemplate(ctx, tpl2ID)
		if err != nil || t2 == nil {
			return err
		}
		t2.IsDefault = true
		t2.UpdatedAt = now + 10
		return tx.UpsertTemplate(ctx, *t2)
	})
	if err != nil {
		t.Fatalf("switch default template: %v", err)
	}
	_ = store.Close()

	// 3. Reopen DB and verify database_id, is_default, and properties persisted cleanly.
	store2, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen sqlite: %v", err)
	}
	defer store2.Close()

	got1, err := store2.GetTemplate(ctx, tpl1ID)
	if err != nil || got1 == nil {
		t.Fatalf("GetTemplate tpl1: %v", err)
	}
	if got1.DatabaseID == nil || *got1.DatabaseID != colID || got1.IsDefault {
		t.Fatalf("expected tpl1 database_id=%s is_default=false, got %+v", colID, got1)
	}
	if got1.Properties["prop-status"].ValueJSON != `"opt_todo"` {
		t.Fatalf("unexpected tpl1 properties: %+v", got1.Properties)
	}

	got2, err := store2.GetTemplate(ctx, tpl2ID)
	if err != nil || got2 == nil {
		t.Fatalf("GetTemplate tpl2: %v", err)
	}
	if got2.DatabaseID == nil || *got2.DatabaseID != colID || !got2.IsDefault {
		t.Fatalf("expected tpl2 database_id=%s is_default=true, got %+v", colID, got2)
	}

	// 4. DeleteTemplatesByDatabase removes all templates belonging to colID.
	if err := store2.WithTx(ctx, func(tx db.Tx) error {
		return tx.DeleteTemplatesByDatabase(ctx, colID)
	}); err != nil {
		t.Fatalf("DeleteTemplatesByDatabase: %v", err)
	}
	remaining, err := store2.ListTemplates(ctx)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected 0 templates after DeleteTemplatesByDatabase, got %d err=%v", len(remaining), err)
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

func TestFTS5TrigramSearchTriggersAndHelpers(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "fts.db")

	// Verify DSN pragmas are present on both writer and reader builders.
	wDSN := sqlite.BuildWriterDSN(dbPath)
	for _, want := range []string{"cache_size", "-65536", "mmap_size", "268435456", "temp_store", "MEMORY", "wal_autocheckpoint", "4000"} {
		if !strings.Contains(wDSN, want) {
			t.Fatalf("writer DSN missing %q: %s", want, wDSN)
		}
	}
	rDSN := sqlite.BuildReaderDSN(dbPath)
	for _, want := range []string{"mode=ro", "cache_size", "-16384", "mmap_size", "268435456", "temp_store", "MEMORY", "query_only"} {
		if !strings.Contains(rDSN, want) {
			t.Fatalf("reader DSN missing %q: %s", want, rDSN)
		}
	}

	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	now := time.Now().UnixMilli()
	idEN := model.NewUUIDv7()
	idCJK := model.NewUUIDv7()
	idDel := model.NewUUIDv7()
	delAt := now + 50
	unresolvedDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"noteLink","attrs":{"targetId":"","label":"Missing","rawTarget":"Missing"}}]}]}`)
	resolvedDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"noteLink","attrs":{"targetId":"` + idCJK + `","label":"架构","rawTarget":"架构"}}]}]}`)
	plainDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"body"}]}]}`)

	// 1. Insert notes.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		for _, n := range []model.Note{
			{ID: idEN, Title: "Distributed Storage", ContentJSON: unresolvedDoc, PlainText: "PostgreSQL and SQLite benchmark notes with Été", CreatedAt: now, UpdatedAt: now},
			{ID: idCJK, Title: "系统架构设计文档", ContentJSON: plainDoc, PlainText: "本地优先笔记应用支持全文检索与双向链接", CreatedAt: now, UpdatedAt: now + 1},
			{ID: idDel, Title: "Archived Substring", ContentJSON: plainDoc, PlainText: "Deleted benchmark secret", CreatedAt: now, UpdatedAt: now + 2, DeletedAt: &delAt},
		} {
			if err := tx.UpsertNote(ctx, n); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("insert notes: %v", err)
	}

	// Verify unresolved link tracking helpers.
	hasUnres, err := store.HasUnresolvedNoteLinks(ctx)
	if err != nil || !hasUnres {
		t.Fatalf("expected HasUnresolvedNoteLinks=true, got %v err=%v", hasUnres, err)
	}
	unresIDs, err := store.ListNoteIDsWithUnresolvedLinks(ctx)
	if err != nil || !reflect.DeepEqual(unresIDs, []string{idEN}) {
		t.Fatalf("expected unresolved IDs [%s], got %v err=%v", idEN, unresIDs, err)
	}

	assertIDs := func(name string, rows []db.NoteSearchRow, err error, want ...string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := make(map[string]bool, len(rows))
		for _, r := range rows {
			got[r.ID] = true
		}
		if len(got) != len(want) {
			t.Fatalf("%s: got %d rows (%+v), want %v", name, len(rows), rows, want)
		}
		for _, w := range want {
			if !got[w] {
				t.Fatalf("%s: missing %s in %+v", name, w, rows)
			}
		}
	}

	// English case-insensitive substring (>= 3 runes -> FTS5 trigram).
	rows, err := store.SearchNoteIDs(ctx, []string{"CHMA"}, false, 0)
	assertIDs("english substring active", rows, err, idEN)
	rows, err = store.SearchNoteIDs(ctx, []string{"chma"}, true, 0)
	assertIDs("english substring incl deleted", rows, err, idEN, idDel)

	// Cross-column multi-term (title + plain_text).
	rows, err = store.SearchNoteIDs(ctx, []string{"distrib", "sqlite"}, false, 0)
	assertIDs("cross-column multi-term", rows, err, idEN)

	// CJK 2-char (instr fallback) and CJK 4-char (FTS5 trigram).
	rows, err = store.SearchNoteIDs(ctx, []string{"架构"}, false, 0)
	assertIDs("CJK 2-char", rows, err, idCJK)
	rows, err = store.SearchNoteIDs(ctx, []string{"架构设计"}, false, 0)
	assertIDs("CJK 4-char title", rows, err, idCJK)
	rows, err = store.SearchNoteIDs(ctx, []string{"全文检索"}, false, 0)
	assertIDs("CJK 4-char body", rows, err, idCJK)

	// 1-2 char ASCII and cased non-ASCII.
	rows, err = store.SearchNoteIDs(ctx, []string{"sq"}, false, 0)
	assertIDs("ASCII 2-char", rows, err, idEN)
	rows, err = store.SearchNoteIDs(ctx, []string{"été"}, false, 0)
	assertIDs("cased non-ASCII", rows, err, idEN)

	// 2. Upsert-update (ON CONFLICT DO UPDATE) twice must not fail UNIQUE constraint or duplicate FTS rows.
	for i, body := range []string{"Updated vector engine v1", "Final vector engine v2"} {
		if err := store.WithTx(ctx, func(tx db.Tx) error {
			return tx.UpsertNote(ctx, model.Note{
				ID:          idEN,
				Title:       "Renamed Canvas",
				ContentJSON: resolvedDoc,
				PlainText:   body,
				CreatedAt:   now,
				UpdatedAt:   now + int64(100+i),
			})
		}); err != nil {
			t.Fatalf("upsert-update %d: %v", i, err)
		}
	}
	// Old text must not match; new text must match exactly once.
	rows, err = store.SearchNoteIDs(ctx, []string{"benchmark"}, false, 0)
	assertIDs("old text cleared", rows, err)
	rows, err = store.SearchNoteIDs(ctx, []string{"vector"}, false, 0)
	assertIDs("new text matched", rows, err, idEN)
	if len(rows) != 1 {
		t.Fatalf("expected exactly 1 FTS row (no duplicates), got %d", len(rows))
	}

	// Unresolved link flag is now cleared by resolved UpsertNote.
	hasUnres, err = store.HasUnresolvedNoteLinks(ctx)
	if err != nil || hasUnres {
		t.Fatalf("expected HasUnresolvedNoteLinks=false after resolving, got %v err=%v", hasUnres, err)
	}

	// Check raw SQL: zero duplicate note_id rows in notes_fts, plus INSERT OR REPLACE and VACUUM stability.
	rawDB, err := sql.Open("sqlite", wDSN)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	defer rawDB.Close()

	if _, err := rawDB.ExecContext(ctx, `
		INSERT OR REPLACE INTO notes (id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, has_unresolved_links, created_at, updated_at)
		VALUES (?, 'Replaced Title', ?, 'Replaced trigram payload', '', '', 0, 0, ?, ?)
	`, idEN, string(plainDoc), now, now+200); err != nil {
		t.Fatalf("INSERT OR REPLACE: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `VACUUM;`); err != nil {
		t.Fatalf("VACUUM: %v", err)
	}
	var ftsRowID int64
	if err := rawDB.QueryRowContext(ctx, `SELECT fts_rowid FROM notes WHERE id = ?`, idEN).Scan(&ftsRowID); err != nil {
		t.Fatalf("select fts_rowid: %v", err)
	}
	var docsizeRowCnt, docsizeTotal, notesTotal, replacedMatchCnt, legacyObjCnt int
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes_fts_docsize WHERE id = ?`, ftsRowID).Scan(&docsizeRowCnt); err != nil {
		t.Fatalf("count notes_fts_docsize row: %v", err)
	}
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes_fts_docsize`).Scan(&docsizeTotal); err != nil {
		t.Fatalf("count notes_fts_docsize total: %v", err)
	}
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes`).Scan(&notesTotal); err != nil {
		t.Fatalf("count notes total: %v", err)
	}
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes_fts WHERE notes_fts MATCH '"Replaced trigram payload"'`).Scan(&replacedMatchCnt); err != nil {
		t.Fatalf("match replaced payload: %v", err)
	}
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name IN ('notes_fts_map', 'notes_fts_content')`).Scan(&legacyObjCnt); err != nil {
		t.Fatalf("check legacy fts shadow objects: %v", err)
	}
	if docsizeRowCnt != 1 || docsizeTotal != notesTotal || replacedMatchCnt != 1 || legacyObjCnt != 0 {
		t.Fatalf("unexpected external-content FTS5 state for %s: docsizeRow=%d docsizeTotal=%d notesTotal=%d replacedMatch=%d legacyObj=%d",
			idEN, docsizeRowCnt, docsizeTotal, notesTotal, replacedMatchCnt, legacyObjCnt)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO notes_fts(notes_fts) VALUES('integrity-check')`); err != nil {
		t.Fatalf("notes_fts integrity-check after replace+vacuum: %v", err)
	}
	rows, err = store.SearchNoteIDs(ctx, []string{"vector"}, false, 0)
	assertIDs("replaced old text cleared", rows, err)

	// Post-VACUUM update and delete must keep notes_fts completely clean and preserve fts_rowid.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:          idEN,
			Title:       "Post Vacuum Title",
			ContentJSON: plainDoc,
			PlainText:   "Quantum vacuum payload",
			CreatedAt:   now,
			UpdatedAt:   now + 300,
		})
	}); err != nil {
		t.Fatalf("post-vacuum upsert: %v", err)
	}
	rows, err = store.SearchNoteIDs(ctx, []string{"Replaced"}, false, 0)
	assertIDs("post-vacuum old cleared", rows, err)
	rows, err = store.SearchNoteIDs(ctx, []string{"Quantum"}, false, 0)
	assertIDs("post-vacuum new matched", rows, err, idEN)

	// 3. Delete note removes row from external-content notes_fts cleanly.
	var postUpdateRowID int64
	if err := rawDB.QueryRowContext(ctx, `SELECT fts_rowid FROM notes WHERE id = ?`, idEN).Scan(&postUpdateRowID); err != nil {
		t.Fatalf("select post-update fts_rowid: %v", err)
	}
	if postUpdateRowID != ftsRowID {
		t.Fatalf("expected UpsertNote ON CONFLICT DO UPDATE to preserve fts_rowid=%d, got %d", ftsRowID, postUpdateRowID)
	}
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.DeleteNoteRow(ctx, idEN)
	}); err != nil {
		t.Fatalf("DeleteNoteRow: %v", err)
	}
	rows, err = store.SearchNoteIDs(ctx, []string{"Quantum"}, false, 0)
	assertIDs("deleted note removed", rows, err)
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes_fts_docsize WHERE id = ?`, ftsRowID).Scan(&docsizeRowCnt); err != nil {
		t.Fatalf("count after delete: %v", err)
	}
	if docsizeRowCnt != 0 {
		t.Fatalf("expected 0 notes_fts_docsize rows after delete, got %d", docsizeRowCnt)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO notes_fts(notes_fts) VALUES('integrity-check')`); err != nil {
		t.Fatalf("notes_fts integrity-check after delete: %v", err)
	}

	// 4. Lightweight revision, outlink batch, comment ID, and whiteboard materialized column helpers.
	revTS, found, err := store.GetLatestNoteRevisionCreatedAt(ctx, idCJK)
	if err != nil || found || revTS != 0 {
		t.Fatalf("expected no revision yet, got ts=%d found=%v err=%v", revTS, found, err)
	}
	wbID := model.NewUUIDv7()
	thID := model.NewUUIDv7()
	msgID := model.NewUUIDv7()
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.InsertNoteRevision(ctx, model.NoteRevision{
			ID:          model.NewUUIDv7(),
			NoteID:      idCJK,
			Title:       "v1",
			ContentJSON: plainDoc,
			PlainText:   "rev plain",
			Reason:      "auto",
			CreatedAt:   now + 500,
		}); err != nil {
			return err
		}
		if err := tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID:        wbID,
			Title:     "Board",
			SceneJSON: json.RawMessage(`{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[{"id":"1","type":"noteCard","noteId":"` + idCJK + `"},{"id":"2","type":"noteCard","noteId":"` + idCJK + `"},{"id":"3","type":"rect"}]}`),
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			return err
		}
		if err := tx.UpsertCommentThread(ctx, model.CommentThread{
			ID:        thID,
			NoteID:    idCJK,
			Scope:     model.CommentScopePage,
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			return err
		}
		return tx.UpsertCommentMessage(ctx, model.CommentMessage{
			ID:        msgID,
			ThreadID:  thID,
			Author:    "You",
			Body:      "Hello",
			CreatedAt: now,
			UpdatedAt: now,
		})
	}); err != nil {
		t.Fatalf("seed helper rows: %v", err)
	}

	revTS, found, err = store.GetLatestNoteRevisionCreatedAt(ctx, idCJK)
	if err != nil || !found || revTS != now+500 {
		t.Fatalf("GetLatestNoteRevisionCreatedAt = (%d, %v, %v)", revTS, found, err)
	}
	revsMeta, err := store.ListNoteRevisionsMetadata(ctx, idCJK, 10)
	if err != nil || len(revsMeta) != 1 || len(revsMeta[0].ContentJSON) != 0 || revsMeta[0].PlainText != "rev plain" {
		t.Fatalf("unexpected ListNoteRevisionsMetadata: %+v err=%v", revsMeta, err)
	}
	wbSums, err := store.ListWhiteboardSummaries(ctx, false, true)
	if err != nil || len(wbSums) != 1 || wbSums[0].ElementCount != 3 || !reflect.DeepEqual(wbSums[0].AttachedNoteIDs, []string{idCJK}) {
		t.Fatalf("unexpected materialized ListWhiteboardSummaries: %+v err=%v", wbSums, err)
	}
	tIDs, mIDs, err := store.ListAllCommentIDs(ctx)
	if err != nil || !reflect.DeepEqual(tIDs, []string{thID}) || !reflect.DeepEqual(mIDs, []string{msgID}) {
		t.Fatalf("unexpected ListAllCommentIDs: threads=%v msgs=%v err=%v", tIDs, mIDs, err)
	}
	gotTh, err := store.GetCommentThreadByID(ctx, thID)
	if err != nil || gotTh == nil || len(gotTh.Messages) != 1 {
		t.Fatalf("unexpected GetCommentThreadByID: %+v err=%v", gotTh, err)
	}
}

func TestSummarizeWhiteboardSceneMalformedElements(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "wb_malformed.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	now := time.Now().UnixMilli()
	wbID := model.NewUUIDv7()
	// Mix valid noteCards, duplicate noteCard, \u-escaped noteCard, and malformed/non-string elements.
	scene := json.RawMessage(`{
		"version": 1,
		"elements": [
			{"id":"e1","type":"noteCard","noteId":"note-1"},
			{"id":"e2","type":123,"noteId":456},
			"dangling-string",
			null,
			42,
			{"id":"e6","type":"noteCard","noteId":999},
			{"id":"e7","type":"noteCard","noteId":["bad"]},
			{"id":"e8","type":"noteCard","noteId":"  note-2  "},
			{"id":"e9","type":"noteCard","noteId":"note-1"},
			{"id":"e10","type":"\u006eoteCard","noteId":"note-3"},
			{"id":"e11","type":"rect"}
		]
	}`)
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID:        wbID,
			Title:     "Mixed Scene",
			SceneJSON: scene,
			CreatedAt: now,
			UpdatedAt: now,
		})
	}); err != nil {
		t.Fatalf("UpsertWhiteboard: %v", err)
	}

	sums, err := store.ListWhiteboardSummaries(ctx, false, true)
	if err != nil || len(sums) != 1 {
		t.Fatalf("ListWhiteboardSummaries: %+v err=%v", sums, err)
	}
	if sums[0].ElementCount != 11 {
		t.Fatalf("expected ElementCount=11 despite malformed elements, got %d", sums[0].ElementCount)
	}
	wantIDs := []string{"note-1", "note-2", "note-3"}
	if !reflect.DeepEqual(sums[0].AttachedNoteIDs, wantIDs) {
		t.Fatalf("expected AttachedNoteIDs=%v, got %v", wantIDs, sums[0].AttachedNoteIDs)
	}
}

func TestClearStaleUnresolvedLinksFlagsSameMillisecondRace(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "stale_flag.db")
	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	now := int64(1700000000000)
	idRace := model.NewUUIDv7()
	idStale := model.NewUUIDv7()
	resolvedDoc := json.RawMessage(`{"content":[{"content":[{"attrs":{"label":"Other","rawTarget":"Other","targetId":"target-1"},"type":"noteLink"}],"type":"paragraph"}],"type":"doc"}`)
	unresolvedDoc := json.RawMessage(`{"content":[{"content":[{"attrs":{"label":"Missing","rawTarget":"Missing","targetId":""},"type":"noteLink"}],"type":"paragraph"}],"type":"doc"}`)

	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertNote(ctx, model.Note{
			ID: idRace, Title: "Race", ContentJSON: resolvedDoc, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
		return tx.UpsertNote(ctx, model.Note{
			ID: idStale, Title: "Stale", ContentJSON: resolvedDoc, CreatedAt: now, UpdatedAt: now,
		})
	}); err != nil {
		t.Fatalf("seed notes: %v", err)
	}

	// Simulate conservative migration backfill flagging both notes with has_unresolved_links = 1.
	rawDB, err := sql.Open("sqlite", sqlite.BuildWriterDSN(dbPath))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer rawDB.Close()
	if _, err := rawDB.ExecContext(ctx, `UPDATE notes SET has_unresolved_links = 1`); err != nil {
		t.Fatalf("force has_unresolved_links=1: %v", err)
	}

	// Concurrent edit updates idRace within the EXACT SAME millisecond (UpdatedAt == now) to add an unresolved link.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID: idRace, Title: "Race", ContentJSON: unresolvedDoc, CreatedAt: now, UpdatedAt: now,
		})
	}); err != nil {
		t.Fatalf("same-ms upsert idRace: %v", err)
	}

	if err := store.ClearStaleUnresolvedLinksFlags(ctx, map[string]int64{
		idRace:  now,
		idStale: now,
	}); err != nil {
		t.Fatalf("ClearStaleUnresolvedLinksFlags: %v", err)
	}

	ids, err := store.ListNoteIDsWithUnresolvedLinks(ctx)
	if err != nil {
		t.Fatalf("ListNoteIDsWithUnresolvedLinks: %v", err)
	}
	if !reflect.DeepEqual(ids, []string{idRace}) {
		t.Fatalf("expected only %s to retain has_unresolved_links=1, got %v", idRace, ids)
	}
}

func TestHasTagPropertyValueSubstring(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "raw_tags.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	now := time.Now().UnixMilli()
	delAt := now + 1
	n1 := model.NewUUIDv7()
	n2 := model.NewUUIDv7()
	plainDoc := json.RawMessage(`{"content":[{"type":"paragraph"}],"type":"doc"}`)
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertNote(ctx, model.Note{ID: n1, Title: "N1", ContentJSON: plainDoc, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, model.Note{ID: n2, Title: "N2", ContentJSON: plainDoc, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID: n1, PropertyID: model.SysPropTagsID, ValueType: "multi_select",
			ValueJSON: `["Proj-Alpha","Übung","a\u0026b"]`, UpdatedAt: now,
		}); err != nil {
			return err
		}
		return tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID: n2, PropertyID: model.SysPropTagsID, ValueType: "multi_select",
			ValueJSON: `["deleted-only-tag"]`, UpdatedAt: now, DeletedAt: &delAt,
		})
	}); err != nil {
		t.Fatalf("seed tags: %v", err)
	}

	for _, tc := range []struct {
		term string
		want bool
	}{
		{"proj-alpha", true},
		{"alpha", true},
		{"übung", true},
		{"a&b", true},
		{"deleted-only", false},
		{"quantumfluxxyzzy", false},
	} {
		got, err := store.HasTagPropertyValueSubstring(ctx, tc.term)
		if err != nil || got != tc.want {
			t.Fatalf("HasTagPropertyValueSubstring(%q) = (%v, %v), want (%v, nil)", tc.term, got, err, tc.want)
		}
	}
}

func TestMigration00011UpDownUpAndNoteIDUpdateTrigger(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mig11.db")
	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}

	sqlDB, err := sql.Open("sqlite", sqlite.BuildWriterDSN(dbPath))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer sqlDB.Close()

	subFS, err := db.MigrationFS()
	if err != nil {
		t.Fatalf("MigrationFS: %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, sqlDB, subFS)
	if err != nil {
		t.Fatalf("goose.NewProvider: %v", err)
	}
	if _, err := provider.DownTo(ctx, 10); err != nil {
		t.Fatalf("goose DownTo(10): %v", err)
	}
	// Re-apply migration 00011 (must succeed cleanly after DROP COLUMN) and verify v0011 trigger contract.
	if _, err := provider.UpTo(ctx, 11); err != nil {
		t.Fatalf("goose UpTo(11) after DownTo(10): %v", err)
	}

	// Verify trg_notes_fts_update fires when ONLY notes.id changes at version 00011.
	now := time.Now().UnixMilli()
	oldID := model.NewUUIDv7()
	newID := model.NewUUIDv7()
	if _, err := sqlDB.ExecContext(ctx, `
		INSERT INTO notes (id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, has_unresolved_links, created_at, updated_at)
		VALUES (?, 'RenamePKTitle', '{"content":[{"type":"paragraph"}],"type":"doc"}', 'UniquePayloadForPKRename', '', '', 0, 0, ?, ?)
	`, oldID, now, now); err != nil {
		t.Fatalf("insert note: %v", err)
	}
	if _, err := sqlDB.ExecContext(ctx, `UPDATE notes SET id = ? WHERE id = ?`, newID, oldID); err != nil {
		t.Fatalf("update note id: %v", err)
	}
	var gotID string
	if err := sqlDB.QueryRowContext(ctx, `SELECT note_id FROM notes_fts WHERE notes_fts MATCH '"UniquePayloadForPKRename"'`).Scan(&gotID); err != nil {
		t.Fatalf("query notes_fts after id update: %v", err)
	}
	if gotID != newID {
		t.Fatalf("expected notes_fts note_id=%s after id update, got %s", newID, gotID)
	}
	var oldMapCnt int
	if err := sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes_fts_map WHERE note_id = ?`, oldID).Scan(&oldMapCnt); err != nil {
		t.Fatalf("count old notes_fts_map: %v", err)
	}
	if oldMapCnt != 0 {
		t.Fatalf("expected old id removed from notes_fts_map, got %d", oldMapCnt)
	}

	// Upgrade back to latest (00013+) and confirm renaming notes.id reflects immediately via fts_rowid join.
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("goose Up after UpTo(11): %v", err)
	}
	renamedV13ID := model.NewUUIDv7()
	var beforeRowID, afterRowID int64
	if err := sqlDB.QueryRowContext(ctx, `SELECT fts_rowid FROM notes WHERE id = ?`, newID).Scan(&beforeRowID); err != nil {
		t.Fatalf("select fts_rowid before v13 rename: %v", err)
	}
	if _, err := sqlDB.ExecContext(ctx, `UPDATE notes SET id = ? WHERE id = ?`, renamedV13ID, newID); err != nil {
		t.Fatalf("update note id at v13: %v", err)
	}
	if err := sqlDB.QueryRowContext(ctx, `
		SELECT n.id, n.fts_rowid
		FROM notes_fts
		INNER JOIN notes n ON n.fts_rowid = notes_fts.rowid
		WHERE notes_fts MATCH '"UniquePayloadForPKRename"'
	`).Scan(&gotID, &afterRowID); err != nil {
		t.Fatalf("query external-content notes_fts after v13 id update: %v", err)
	}
	if gotID != renamedV13ID || afterRowID != beforeRowID {
		t.Fatalf("expected (id=%s, fts_rowid=%d) after v13 rename, got (%s, %d)", renamedV13ID, beforeRowID, gotID, afterRowID)
	}
	if _, err := sqlDB.ExecContext(ctx, `INSERT INTO notes_fts(notes_fts) VALUES('integrity-check')`); err != nil {
		t.Fatalf("notes_fts integrity-check after v13 rename: %v", err)
	}
}

func TestMigration00012UpDownUp(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mig12.db")
	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	if err := store.UpsertWorkspacePref(ctx, model.WorkspacePref{
		Key:       model.PrefKeyHomeViewMode,
		ValueJSON: `"grid"`,
		UpdatedAt: 1700000000000,
	}); err != nil {
		t.Fatalf("UpsertWorkspacePref: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}

	sqlDB, err := sql.Open("sqlite", sqlite.BuildWriterDSN(dbPath))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer sqlDB.Close()

	subFS, err := db.MigrationFS()
	if err != nil {
		t.Fatalf("MigrationFS: %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, sqlDB, subFS)
	if err != nil {
		t.Fatalf("goose.NewProvider: %v", err)
	}
	if _, err := provider.DownTo(ctx, 11); err != nil {
		t.Fatalf("goose DownTo(11): %v", err)
	}
	var tableName string
	err = sqlDB.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'workspace_prefs'`).Scan(&tableName)
	if err != sql.ErrNoRows {
		t.Fatalf("expected workspace_prefs dropped after DownTo(11), got name=%q err=%v", tableName, err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("goose Up after DownTo(11): %v", err)
	}
	if err := sqlDB.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'workspace_prefs'`).Scan(&tableName); err != nil || tableName != "workspace_prefs" {
		t.Fatalf("expected workspace_prefs recreated after Up, got name=%q err=%v", tableName, err)
	}
	if _, err := sqlDB.ExecContext(ctx, `INSERT INTO workspace_prefs (key, value_json, updated_at) VALUES (?, ?, ?)`, model.PrefKeyHomeSortMode, `"updated"`, 1700000000001); err != nil {
		t.Fatalf("insert into recreated workspace_prefs: %v", err)
	}
}

func TestPhaseB1TargetedQueries(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "b1.db")

	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	}()

	// Verify WAL mode is active via writer DSN pragma alone.
	checkDB, err := sql.Open("sqlite", sqlite.BuildReaderDSN(dbPath))
	if err != nil {
		t.Fatalf("sql.Open check: %v", err)
	}
	var journalMode string
	if err := checkDB.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		_ = checkDB.Close()
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	_ = checkDB.Close()
	if strings.ToLower(journalMode) != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	now := time.Now().UnixMilli()
	delAt := now + 10
	colID := model.NewUUIDv7()
	otherColID := model.NewUUIDv7()
	propID := model.NewUUIDv7()
	viewID := model.NewUUIDv7()
	srcActiveID := model.NewUUIDv7()
	srcDeletedID := model.NewUUIDv7()
	targetID := model.NewUUIDv7()

	type flagUpserter interface {
		UpsertNoteWithLinkFlag(ctx context.Context, n model.Note, hasUnresolvedLinks bool) error
	}
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertDatabase(ctx, model.Database{ID: colID, Name: "Tasks", SortOrder: "a0", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, model.Database{ID: otherColID, Name: "Other", SortOrder: "a1", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertPropertyDef(ctx, model.PropertyDefinition{ID: propID, DatabaseID: &colID, Name: "Status", Type: "text", ConfigJSON: `{}`, SortOrder: "a0", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertView(ctx, model.View{ID: viewID, DatabaseID: &colID, Name: "All", ViewType: "table", FilterJSON: `{}`, SortJSON: `[]`, VisiblePropsJSON: `[]`, SortOrder: "a0", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		fu := tx.(flagUpserter)
		if err := fu.UpsertNoteWithLinkFlag(ctx, model.Note{
			ID:         targetID,
			DatabaseID: &colID,
			Title:      "Target",
			Excerpt:    "target excerpt",
			PlainText:  "target plain",
			CreatedAt:  now,
			UpdatedAt:  now,
		}, false); err != nil {
			return err
		}
		if err := fu.UpsertNoteWithLinkFlag(ctx, model.Note{
			ID:          srcActiveID,
			DatabaseID:  &otherColID,
			Title:       "Source Active",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
			Excerpt:     "active excerpt",
			PlainText:   "secret plain body",
			CreatedAt:   now,
			UpdatedAt:   now + 1,
		}, true); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, model.Note{
			ID:        srcDeletedID,
			Title:     "Source Deleted",
			CreatedAt: now,
			UpdatedAt: now + 2,
			DeletedAt: &delAt,
		}); err != nil {
			return err
		}
		if err := tx.ReplaceNoteLinks(ctx, srcActiveID, []model.NoteLink{{
			SourceNoteID: srcActiveID,
			TargetNoteID: targetID,
			Heading:      "H1",
			Context:      "see target",
			CreatedAt:    now,
		}}); err != nil {
			return err
		}
		if err := tx.ReplaceNoteLinks(ctx, srcDeletedID, []model.NoteLink{{
			SourceNoteID: srcDeletedID,
			TargetNoteID: targetID,
			Heading:      "H2",
			Context:      "deleted ref",
			CreatedAt:    now,
		}}); err != nil {
			return err
		}
		if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID: targetID, PropertyID: propID, ValueType: "text", ValueJSON: `"open"`, UpdatedAt: now,
		}); err != nil {
			return err
		}
		if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID: srcActiveID, PropertyID: propID, ValueType: "text", ValueJSON: `"gone"`, UpdatedAt: now, DeletedAt: &delAt,
		}); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("seed tx: %v", err)
	}

	// NoteExists
	if ok, err := store.NoteExists(ctx, targetID); err != nil || !ok {
		t.Fatalf("NoteExists(target) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := store.NoteExists(ctx, srcDeletedID); err != nil || !ok {
		t.Fatalf("NoteExists(deleted) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := store.NoteExists(ctx, "missing-id"); err != nil || ok {
		t.Fatalf("NoteExists(missing) = (%v, %v), want (false, nil)", ok, err)
	}

	// UpsertNoteWithLinkFlag persisted flag=true on srcActiveID without re-parsing content_json.
	unresolvedIDs, err := store.ListNoteIDsWithUnresolvedLinks(ctx)
	if err != nil {
		t.Fatalf("ListNoteIDsWithUnresolvedLinks: %v", err)
	}
	if len(unresolvedIDs) != 1 || unresolvedIDs[0] != srcActiveID {
		t.Fatalf("unresolvedIDs = %v, want [%s]", unresolvedIDs, srcActiveID)
	}

	// ListBacklinkSources excludes soft-deleted source and omits heavy columns.
	blRows, err := store.ListBacklinkSources(ctx, targetID)
	if err != nil {
		t.Fatalf("ListBacklinkSources: %v", err)
	}
	if len(blRows) != 1 || blRows[0].Source.ID != srcActiveID || blRows[0].Link.Heading != "H1" {
		t.Fatalf("ListBacklinkSources = %+v, want 1 row from %s", blRows, srcActiveID)
	}
	if len(blRows[0].Source.ContentJSON) != 0 || blRows[0].Source.PlainText != "" {
		t.Fatalf("ListBacklinkSources leaked heavy columns: content=%d plain=%q", len(blRows[0].Source.ContentJSON), blRows[0].Source.PlainText)
	}

	// Active vs full property values (tombstones preserved for syncfolder).
	allPVs, err := store.ListNotePropertyValues(ctx)
	if err != nil || len(allPVs) != 2 {
		t.Fatalf("ListNotePropertyValues = (len %d, %v), want len 2", len(allPVs), err)
	}
	activePVs, err := store.ListActiveNotePropertyValues(ctx)
	if err != nil || len(activePVs) != 1 || activePVs[0].NoteID != targetID {
		t.Fatalf("ListActiveNotePropertyValues = (%+v, %v), want only %s", activePVs, err, targetID)
	}
	byNotePVs, err := store.ListActiveNotePropertyValuesByNoteID(ctx, srcActiveID)
	if err != nil || len(byNotePVs) != 0 {
		t.Fatalf("ListActiveNotePropertyValuesByNoteID(tombstoned) = (%+v, %v), want empty", byNotePVs, err)
	}
	byDBPVs, err := store.ListActiveNotePropertyValuesByDatabase(ctx, colID)
	if err != nil || len(byDBPVs) != 1 || byDBPVs[0].NoteID != targetID {
		t.Fatalf("ListActiveNotePropertyValuesByDatabase = (%+v, %v), want only %s", byDBPVs, err, targetID)
	}
	byDBNotes, err := store.ListActiveNotesMetadataByDatabase(ctx, colID)
	if err != nil || len(byDBNotes) != 1 || byDBNotes[0].ID != targetID {
		t.Fatalf("ListActiveNotesMetadataByDatabase = (%+v, %v), want only %s", byDBNotes, err, targetID)
	}
	byDBProps, err := store.ListPropertyDefsByDatabase(ctx, colID)
	if err != nil || len(byDBProps) != 1 || byDBProps[0].ID != propID {
		t.Fatalf("ListPropertyDefsByDatabase = (%+v, %v), want only %s", byDBProps, err, propID)
	}
	byDBViews, err := store.ListViewsByDatabase(ctx, colID)
	if err != nil || len(byDBViews) != 1 || byDBViews[0].ID != viewID {
		t.Fatalf("ListViewsByDatabase = (%+v, %v), want only %s", byDBViews, err, viewID)
	}

	// ListNotesByIDs chunking (> 200 IDs).
	bulkIDs := make([]string, 0, 210)
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		for i := 0; i < 210; i++ {
			id := model.NewUUIDv7()
			bulkIDs = append(bulkIDs, id)
			if err := tx.UpsertNote(ctx, model.Note{ID: id, Title: "Bulk", PlainText: "body", CreatedAt: now, UpdatedAt: now}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("bulk insert: %v", err)
	}
	gotBulk, err := store.ListNotesByIDs(ctx, bulkIDs)
	if err != nil || len(gotBulk) != 210 {
		t.Fatalf("ListNotesByIDs(210) = (len %d, %v), want 210", len(gotBulk), err)
	}

	// WithReadTx holds a consistent WAL snapshot across a concurrent writer commit.
	concurrentID := model.NewUUIDv7()
	if err := store.WithReadTx(ctx, func(rctx context.Context) error {
		// Trigger snapshot acquisition via initial read.
		if exists, err := store.NoteExists(rctx, concurrentID); err != nil || exists {
			t.Fatalf("initial NoteExists = (%v, %v), want (false, nil)", exists, err)
		}
		if err := store.WithTx(ctx, func(tx db.Tx) error {
			return tx.UpsertNote(ctx, model.Note{ID: concurrentID, Title: "AfterSnapshot", CreatedAt: now, UpdatedAt: now})
		}); err != nil {
			return err
		}
		// Nested WithReadTx reuses the outer snapshot and still does not see concurrentID.
		return store.WithReadTx(rctx, func(innerCtx context.Context) error {
			exists, err := store.NoteExists(innerCtx, concurrentID)
			if err != nil {
				return err
			}
			if exists {
				t.Fatalf("expected snapshot isolation inside WithReadTx; saw newly committed note %s", concurrentID)
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("WithReadTx: %v", err)
	}
	if exists, err := store.NoteExists(ctx, concurrentID); err != nil || !exists {
		t.Fatalf("post-WithReadTx NoteExists = (%v, %v), want (true, nil)", exists, err)
	}
}

func TestMigration00013UpgradeFrom00012AndPerfInvariants(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mig13_upgrade.db")
	wDSN := sqlite.BuildWriterDSN(dbPath)
	rawDB, err := sql.Open("sqlite", wDSN)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	rawDB.SetMaxOpenConns(1)
	defer rawDB.Close()

	subFS, err := db.MigrationFS()
	if err != nil {
		t.Fatalf("MigrationFS: %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, rawDB, subFS)
	if err != nil {
		t.Fatalf("goose.NewProvider: %v", err)
	}
	if _, err := provider.UpTo(ctx, 12); err != nil {
		t.Fatalf("goose UpTo(12): %v", err)
	}

	const now int64 = 1700001000000
	hidAt := now + 10
	delAt := now + 20
	plainDoc := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"noteLink","attrs":{"targetId":"","label":"TBD","rawTarget":"TBD"}}]}]}`
	htmlDoc := `{"type":"doc","content":[{"type":"htmlBlock","attrs":{"html":"<div>render-me</div>"}}]}`
	wbScene := `{"version":1,"viewport":{"x":4,"y":8,"zoom":1.25},"elements":[{"id":"e1","type":"noteCard","noteId":"n-plain"},{"id":"e2","type":"rect"}]}`
	wbThumb := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><circle cx="5" cy="5" r="4"/></svg>`
	tplContent := `{"type":"doc","content":[{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Template"}]}]}`

	seedStmts := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO folders (id, parent_id, name, icon, sort_order, created_at, updated_at, hidden_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"f-vis", nil, "Visible", "folder", "a0", now, now, nil, nil}},
		{`INSERT INTO folders (id, parent_id, name, icon, sort_order, created_at, updated_at, hidden_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"f-hid-root", nil, "SecretRoot", "lock", "a1", now, now, hidAt, nil}},
		{`INSERT INTO folders (id, parent_id, name, icon, sort_order, created_at, updated_at, hidden_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"f-hid-sub", "f-hid-root", "SecretSub", "", "a0", now, now, nil, nil}},
		{`INSERT INTO databases (id, folder_id, name, icon, description, system_props_json, sort_order, created_at, updated_at, hidden_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"db-vis", "f-vis", "Docs", "table", "Active DB", `{"content":true}`, "a0", now, now, nil, nil}},
		{`INSERT INTO databases (id, folder_id, name, icon, description, system_props_json, sort_order, created_at, updated_at, hidden_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"db-hid", nil, "HiddenDB", "lock", "Hidden DB", `{"content":true}`, "a1", now, now, hidAt, nil}},
		{`INSERT INTO property_definitions (id, database_id, name, type, config_json, sort_order, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{model.SysPropTagsID, nil, "Tags", "multi_select", `{"options":{}}`, "a0", now, now, nil}},
		{`INSERT INTO notes (id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, created_at, updated_at, deleted_at, hidden_at, has_unresolved_links) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"n-plain", "f-vis", nil, "Plain Alpha", plainDoc, "Nebula indexing architecture", "Nebula excerpt", "cover-hash-1", 1, now, now + 1, nil, nil, 1}},
		{`INSERT INTO notes (id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, created_at, updated_at, deleted_at, hidden_at, has_unresolved_links) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"n-html-vis", nil, "db-vis", "HTML Canvas 视图", htmlDoc, "Embedded 渲染组件 diagram", "HTML excerpt", "", 0, now, now + 2, nil, nil, 0}},
		{`INSERT INTO notes (id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, created_at, updated_at, deleted_at, hidden_at, has_unresolved_links) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"n-html-hid", nil, nil, "Direct Hidden HTML", htmlDoc, "secret html direct", "", "", 0, now, now + 3, nil, hidAt, 0}},
		{`INSERT INTO notes (id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, created_at, updated_at, deleted_at, hidden_at, has_unresolved_links) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"n-html-sub", "f-hid-sub", nil, "Subfolder Hidden HTML", htmlDoc, "secret html nested", "", "", 0, now, now + 4, nil, nil, 0}},
		{`INSERT INTO notes (id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, created_at, updated_at, deleted_at, hidden_at, has_unresolved_links) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"n-html-db", nil, "db-hid", "Hidden DB HTML", htmlDoc, "secret html db", "", "", 0, now, now + 5, nil, nil, 0}},
		{`INSERT INTO notes (id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, created_at, updated_at, deleted_at, hidden_at, has_unresolved_links) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"n-html-del", "f-vis", nil, "Deleted HTML", htmlDoc, "trashed html payload", "", "", 0, now, now + 6, delAt, nil, 0}},
		{`INSERT INTO note_links (source_note_id, target_note_id, heading, context, created_at) VALUES (?, ?, ?, ?, ?)`,
			[]any{"n-plain", "n-html-vis", "Overview", "See HTML Canvas", now}},
		{`INSERT INTO note_revisions (id, note_id, title, content_json, plain_text, reason, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			[]any{"rev-1", "n-plain", "Plain Alpha v0", plainDoc, "Initial revision body", "manual", now - 100}},
		{`INSERT INTO whiteboards (id, folder_id, title, scene_json, thumbnail_svg, pinned, is_embedded, created_at, updated_at, deleted_at, hidden_at, element_count, attached_note_ids_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"wb-1", "f-vis", "System Map", wbScene, wbThumb, 1, 0, now, now + 7, nil, nil, 2, `["n-plain"]`}},
		{`INSERT INTO templates (id, name, icon, description, scope, title_pattern, content_json, tags_json, properties_json, sort_order, created_at, updated_at, deleted_at, database_id, is_default) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"tpl-1", "Design Doc", "file", "Spec template", "database", "Spec - {{date}}", tplContent, `["arch"]`, `{"p1":{"value_type":"text","value_json":"\"ok\""}}`, "a0", now, now + 8, nil, "db-vis", 1}},
		{`INSERT INTO comment_threads (id, note_id, scope, block_id, quote_text, resolved_at, resolved_by, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]any{"th-1", "n-plain", "inline", "b1", "Nebula", nil, "", now, now, nil}},
		{`INSERT INTO comment_messages (id, thread_id, author, body, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			[]any{"msg-1", "th-1", "You", "Looks solid", now, now, nil}},
		{`INSERT INTO note_property_values (note_id, property_id, value_type, value_json, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)`,
			[]any{"n-plain", model.SysPropTagsID, "multi_select", `["storage","sqlite"]`, now, nil}},
		{`INSERT INTO note_property_values (note_id, property_id, value_type, value_json, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)`,
			[]any{"n-html-vis", model.SysPropTagsID, "multi_select", `["removed"]`, now, delAt}},
	}
	for i, s := range seedStmts {
		if _, err := rawDB.ExecContext(ctx, s.query, s.args...); err != nil {
			t.Fatalf("seed stmt %d failed: %v", i, err)
		}
	}

	// Migrate from 00012 -> 00013.
	if _, err := provider.UpTo(ctx, 13); err != nil {
		t.Fatalf("goose UpTo(13): %v", err)
	}

	assertIntegrity := func(stage string) {
		t.Helper()
		fkRows, err := rawDB.QueryContext(ctx, `PRAGMA foreign_key_check`)
		if err != nil {
			t.Fatalf("%s foreign_key_check: %v", stage, err)
		}
		defer fkRows.Close()
		if fkRows.Next() {
			t.Fatalf("%s foreign_key_check reported a violation", stage)
		}
		var integrity string
		if err := rawDB.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
			t.Fatalf("%s integrity_check = (%q, %v), want ok", stage, integrity, err)
		}
		if _, err := rawDB.ExecContext(ctx, `INSERT INTO notes_fts(notes_fts) VALUES('integrity-check')`); err != nil {
			t.Fatalf("%s notes_fts integrity-check: %v", stage, err)
		}
		var fkEnabled int
		if err := rawDB.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fkEnabled); err != nil || fkEnabled != 1 {
			t.Fatalf("%s expected PRAGMA foreign_keys=1 after migration, got (%d, %v)", stage, fkEnabled, err)
		}
	}
	assertIntegrity("post-upgrade")

	// Verify FK child referencing notes(id) works cleanly against id TEXT NOT NULL UNIQUE.
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE fk_probe (note_id TEXT NOT NULL REFERENCES notes(id))`); err != nil {
		t.Fatalf("create fk_probe: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO fk_probe(note_id) VALUES ('n-plain')`); err != nil {
		t.Fatalf("insert valid fk_probe: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO fk_probe(note_id) VALUES ('no-such-note')`); err == nil {
		t.Fatal("expected FK constraint error inserting orphan into fk_probe")
	}
	assertIntegrity("with-fk-probe")
	if _, err := rawDB.ExecContext(ctx, `DROP TABLE fk_probe`); err != nil {
		t.Fatalf("drop fk_probe: %v", err)
	}

	// Verify row counts across every populated table.
	wantCounts := map[string]int{
		"folders":              3,
		"databases":            2,
		"property_definitions": 1,
		"notes":                6,
		"notes_fts_docsize":    6,
		"note_links":           1,
		"note_revisions":       1,
		"whiteboards":          1,
		"templates":            1,
		"comment_threads":      1,
		"comment_messages":     1,
		"note_property_values": 2,
	}
	for tbl, want := range wantCounts {
		var got int
		if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+tbl).Scan(&got); err != nil {
			t.Fatalf("count %s: %v", tbl, err)
		}
		if got != want {
			t.Fatalf("table %s count = %d, want %d", tbl, got, want)
		}
	}

	// Verify has_html_block backfill.
	wantHTML := map[string]int{
		"n-plain":    0,
		"n-html-vis": 1,
		"n-html-hid": 1,
		"n-html-sub": 1,
		"n-html-db":  1,
		"n-html-del": 1,
	}
	for id, want := range wantHTML {
		var got int
		if err := rawDB.QueryRowContext(ctx, `SELECT has_html_block FROM notes WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatalf("select has_html_block(%s): %v", id, err)
		}
		if got != want {
			t.Fatalf("note %s has_html_block = %d, want %d", id, got, want)
		}
	}

	// Verify trailing cold column positions via PRAGMA table_info.
	tableCols := func(table string) []string {
		t.Helper()
		rows, err := rawDB.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
		if err != nil {
			t.Fatalf("table_info(%s): %v", table, err)
		}
		defer rows.Close()
		var cols []string
		for rows.Next() {
			var (
				cid     int
				name    string
				colType string
				notNull int
				dflt    sql.NullString
				pk      int
			)
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				t.Fatalf("scan table_info(%s): %v", table, err)
			}
			cols = append(cols, name)
		}
		return cols
	}
	noteCols := tableCols("notes")
	if noteCols[0] != "fts_rowid" || !reflect.DeepEqual(noteCols[len(noteCols)-2:], []string{"plain_text", "content_json"}) {
		t.Fatalf("unexpected notes column layout: %v", noteCols)
	}
	wbCols := tableCols("whiteboards")
	if !reflect.DeepEqual(wbCols[len(wbCols)-2:], []string{"thumbnail_svg", "scene_json"}) {
		t.Fatalf("unexpected whiteboards column layout: %v", wbCols)
	}
	revCols := tableCols("note_revisions")
	if !reflect.DeepEqual(revCols[len(revCols)-2:], []string{"plain_text", "content_json"}) {
		t.Fatalf("unexpected note_revisions column layout: %v", revCols)
	}
	tplCols := tableCols("templates")
	if tplCols[len(tplCols)-1] != "content_json" {
		t.Fatalf("unexpected templates column layout: %v", tplCols)
	}

	// Verify all required indexes exist and redundant idx_whiteboards_deleted was removed.
	for _, idx := range []string{
		"idx_notes_folder_del",
		"idx_notes_db_del",
		"idx_notes_updated",
		"idx_notes_hidden",
		"idx_notes_updated_all",
		"idx_notes_unresolved_links",
		"idx_notes_has_html_block",
		"idx_notes_id_deleted",
		"idx_whiteboards_folder",
		"idx_whiteboards_folder_deleted",
		"idx_whiteboards_updated",
		"idx_whiteboards_hidden",
		"idx_whiteboards_del_emb_upd",
		"idx_note_revisions_note",
		"idx_templates_scope",
		"idx_templates_database",
		"idx_note_links_target",
		"idx_note_links_target_source",
		"idx_npv_active_prop_note_val",
	} {
		var name string
		if err := rawDB.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, idx).Scan(&name); err != nil {
			t.Fatalf("expected index %s to exist: %v", idx, err)
		}
	}
	var removedIdx string
	if err := rawDB.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_whiteboards_deleted'`).Scan(&removedIdx); err != sql.ErrNoRows {
		t.Fatalf("expected redundant idx_whiteboards_deleted removed, got %q err=%v", removedIdx, err)
	}

	// Verify EXPLAIN QUERY PLAN uses partial index idx_notes_has_html_block.
	assertPlanUses := func(label, query, wantIdx string) {
		t.Helper()
		rows, err := rawDB.QueryContext(ctx, `EXPLAIN QUERY PLAN `+query)
		if err != nil {
			t.Fatalf("EXPLAIN QUERY PLAN %s: %v", label, err)
		}
		defer rows.Close()
		var details []string
		for rows.Next() {
			var id, parent, notUsed int
			var detail string
			if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
				t.Fatalf("scan EQP %s: %v", label, err)
			}
			details = append(details, detail)
		}
		joined := strings.Join(details, " | ")
		if !strings.Contains(joined, wantIdx) {
			t.Fatalf("%s query plan did not use %s: %s", label, wantIdx, joined)
		}
	}
	assertPlanUses("exists-html-block",
		`SELECT EXISTS(SELECT 1 FROM notes WHERE has_html_block = 1 AND deleted_at IS NULL AND hidden_at IS NULL)`,
		"idx_notes_has_html_block",
	)
	assertPlanUses("has-visible-html-blocks-cte",
		`WITH RECURSIVE hidden_folders(id) AS (
			SELECT id FROM folders WHERE hidden_at IS NOT NULL
			UNION ALL
			SELECT f.id FROM folders f JOIN hidden_folders hf ON f.parent_id = hf.id
		)
		SELECT 1 FROM notes
		WHERE has_html_block = 1
		  AND deleted_at IS NULL
		  AND hidden_at IS NULL
		  AND (folder_id IS NULL OR folder_id NOT IN (SELECT id FROM hidden_folders))
		  AND (database_id IS NULL OR database_id NOT IN (
		      SELECT id FROM databases WHERE hidden_at IS NOT NULL OR folder_id IN (SELECT id FROM hidden_folders)
		  ))
		LIMIT 1`,
		"idx_notes_has_html_block",
	)

	// Record all fts_rowid assignments and verify VACUUM preserves them verbatim.
	readRowIDs := func() map[string]int64 {
		t.Helper()
		rows, err := rawDB.QueryContext(ctx, `SELECT id, fts_rowid FROM notes`)
		if err != nil {
			t.Fatalf("read fts_rowid map: %v", err)
		}
		defer rows.Close()
		out := make(map[string]int64)
		for rows.Next() {
			var id string
			var rid int64
			if err := rows.Scan(&id, &rid); err != nil {
				t.Fatalf("scan fts_rowid: %v", err)
			}
			out[id] = rid
		}
		return out
	}
	beforeVacuum := readRowIDs()
	if _, err := rawDB.ExecContext(ctx, `VACUUM;`); err != nil {
		t.Fatalf("VACUUM: %v", err)
	}
	afterVacuum := readRowIDs()
	if !reflect.DeepEqual(beforeVacuum, afterVacuum) {
		t.Fatalf("VACUUM changed notes.fts_rowid: before=%v after=%v", beforeVacuum, afterVacuum)
	}
	assertIntegrity("post-vacuum")

	// Open SQLStore to verify lossless field hydration, HasVisibleHTMLBlocks visibility semantics,
	// and post-VACUUM FTS5 updates and deletes.
	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open upgraded db: %v", err)
	}
	defer store.Close()

	gotPlain, err := store.GetNote(ctx, "n-plain")
	if err != nil || gotPlain == nil || gotPlain.Title != "Plain Alpha" || gotPlain.Excerpt != "Nebula excerpt" ||
		gotPlain.CoverBlobHash != "cover-hash-1" || !bool(gotPlain.Pinned) ||
		gotPlain.FolderID == nil || *gotPlain.FolderID != "f-vis" ||
		gotPlain.PlainText != "Nebula indexing architecture" || string(gotPlain.ContentJSON) != plainDoc {
		t.Fatalf("upgraded n-plain mismatch: %+v err=%v", gotPlain, err)
	}
	gotWB, err := store.GetWhiteboard(ctx, "wb-1")
	if err != nil || gotWB == nil || gotWB.Title != "System Map" || gotWB.ThumbnailSVG != wbThumb ||
		string(gotWB.SceneJSON) != wbScene || !gotWB.Pinned || gotWB.ElementCount != 2 ||
		!reflect.DeepEqual(gotWB.AttachedNoteIDs, []string{"n-plain"}) {
		t.Fatalf("upgraded wb-1 mismatch: %+v err=%v", gotWB, err)
	}
	gotRev, err := store.GetNoteRevision(ctx, "n-plain", "rev-1")
	if err != nil || gotRev == nil || gotRev.Title != "Plain Alpha v0" || gotRev.Reason != "manual" ||
		gotRev.PlainText != "Initial revision body" || string(gotRev.ContentJSON) != plainDoc || gotRev.CreatedAt != now-100 {
		t.Fatalf("upgraded rev-1 mismatch: %+v err=%v", gotRev, err)
	}
	gotTpl, err := store.GetTemplate(ctx, "tpl-1")
	if err != nil || gotTpl == nil || gotTpl.Name != "Design Doc" || !gotTpl.IsDefault ||
		gotTpl.DatabaseID == nil || *gotTpl.DatabaseID != "db-vis" ||
		string(gotTpl.ContentJSON) != tplContent || !reflect.DeepEqual(gotTpl.Tags, []string{"arch"}) ||
		gotTpl.Properties["p1"].ValueJSON != `"ok"` {
		t.Fatalf("upgraded tpl-1 mismatch: %+v err=%v", gotTpl, err)
	}

	if has, err := store.HasVisibleHTMLBlocks(ctx); err != nil || !has {
		t.Fatalf("HasVisibleHTMLBlocks with visible html note = (%v, %v), want (true, nil)", has, err)
	}
	// Removing htmlBlock from the sole visible html note clears has_html_block and reports false despite hidden/deleted html notes.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		n, err := tx.GetNote(ctx, "n-html-vis")
		if err != nil {
			return err
		}
		n.ContentJSON = json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`)
		n.PlainText = "Updated 检索索引 payload"
		n.UpdatedAt = now + 50
		return tx.UpsertNote(ctx, *n)
	}); err != nil {
		t.Fatalf("clear htmlBlock on n-html-vis: %v", err)
	}
	if has, err := store.HasVisibleHTMLBlocks(ctx); err != nil || has {
		t.Fatalf("HasVisibleHTMLBlocks with only hidden/deleted html notes = (%v, %v), want (false, nil)", has, err)
	}
	// Re-adding htmlBlock flips has_html_block back to 1.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		n, err := tx.GetNote(ctx, "n-html-vis")
		if err != nil {
			return err
		}
		n.ContentJSON = json.RawMessage(htmlDoc)
		n.UpdatedAt = now + 51
		return tx.UpsertNote(ctx, *n)
	}); err != nil {
		t.Fatalf("restore htmlBlock on n-html-vis: %v", err)
	}
	if has, err := store.HasVisibleHTMLBlocks(ctx); err != nil || !has {
		t.Fatalf("HasVisibleHTMLBlocks after restoring visible html note = (%v, %v), want (true, nil)", has, err)
	}
	// Delete n-plain post-VACUUM and verify FTS5 search + integrity-check.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.DeleteNoteRow(ctx, "n-plain")
	}); err != nil {
		t.Fatalf("DeleteNoteRow(n-plain): %v", err)
	}
	hitsOld, err := store.SearchNoteIDs(ctx, []string{"Nebula"}, true, 0)
	if err != nil || len(hitsOld) != 0 {
		t.Fatalf("expected 0 hits for deleted n-plain, got %+v err=%v", hitsOld, err)
	}
	hitsCJK, err := store.SearchNoteIDs(ctx, []string{"检索索引"}, false, 0)
	if err != nil || len(hitsCJK) != 1 || hitsCJK[0].ID != "n-html-vis" {
		t.Fatalf("expected n-html-vis for updated CJK term, got %+v err=%v", hitsCJK, err)
	}
	assertIntegrity("post-update-and-delete")

	// Verify DownTo(12) -> Up(13) remains lossless.
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}
	if _, err := provider.DownTo(ctx, 12); err != nil {
		t.Fatalf("goose DownTo(12): %v", err)
	}
	var v12Notes, v12Map int
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes`).Scan(&v12Notes); err != nil {
		t.Fatalf("count v12 notes: %v", err)
	}
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes_fts_map`).Scan(&v12Map); err != nil {
		t.Fatalf("count v12 notes_fts_map: %v", err)
	}
	if v12Notes != 5 || v12Map != 5 {
		t.Fatalf("expected 5 notes and 5 notes_fts_map rows after DownTo(12), got notes=%d map=%d", v12Notes, v12Map)
	}
	if _, err := provider.UpTo(ctx, 13); err != nil {
		t.Fatalf("goose re-UpTo(13): %v", err)
	}
	assertIntegrity("post-down-up")
}
