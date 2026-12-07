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
	for _, want := range []string{"mode=ro", "cache_size", "-32768", "mmap_size", "268435456", "temp_store", "MEMORY", "query_only"} {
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
	var ftsCnt, mapCnt int
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes_fts WHERE note_id = ?`, idEN).Scan(&ftsCnt); err != nil {
		t.Fatalf("count notes_fts: %v", err)
	}
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes_fts_map WHERE note_id = ?`, idEN).Scan(&mapCnt); err != nil {
		t.Fatalf("count notes_fts_map: %v", err)
	}
	if ftsCnt != 1 || mapCnt != 1 {
		t.Fatalf("expected 1 notes_fts and 1 notes_fts_map row for %s, got fts=%d map=%d", idEN, ftsCnt, mapCnt)
	}

	// Post-VACUUM update and delete must keep notes_fts completely clean.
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

	// 3. Delete note removes from notes_fts & notes_fts_map.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.DeleteNoteRow(ctx, idEN)
	}); err != nil {
		t.Fatalf("DeleteNoteRow: %v", err)
	}
	rows, err = store.SearchNoteIDs(ctx, []string{"Quantum"}, false, 0)
	assertIDs("deleted note removed", rows, err)
	if err := rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes_fts WHERE note_id = ?`, idEN).Scan(&ftsCnt); err != nil {
		t.Fatalf("count after delete: %v", err)
	}
	if ftsCnt != 0 {
		t.Fatalf("expected 0 notes_fts rows after delete, got %d", ftsCnt)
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
	// Re-apply migration 00011 (must succeed cleanly after DROP COLUMN).
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("goose Up after DownTo(10): %v", err)
	}

	// Verify trg_notes_fts_update fires when ONLY notes.id changes.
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
