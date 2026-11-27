package noteops_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func setupNoteOps(t *testing.T) (*noteops.Service, *blob.Service, *events.Broker) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ls, err := local.New(dataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(store, ls, 10<<20, filepath.Join(dataDir, "cache", "thumbs"), 16)
	return noteops.NewService(store, broker), blobSvc, broker
}

func TestNoteLifecycleInlineTagsAndSearch(t *testing.T) {
	ctx := context.Background()
	ops, _, broker := setupNoteOps(t)

	evCh, unsub := broker.Subscribe()
	defer unsub()

	created, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Sprint Kickoff",
		Content: "# Goals\n\nShip local desktop shell #go #desktop\n\n```ts\nconst ok = true;\n```",
		Tags:    []string{"v2"},
		Pinned:  true,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if !created.Pinned || len(created.Tags) != 3 {
		t.Fatalf("expected pinned + 3 tags, got pinned=%v tags=%v", created.Pinned, created.Tags)
	}
	if !strings.Contains(string(created.ContentJSON), `"language":"typescript"`) {
		t.Fatalf("expected normalized language in content_json: %s", created.ContentJSON)
	}

	select {
	case ev := <-evCh:
		if ev.Entity != "note" || ev.ID != created.ID || ev.Action != "upsert" {
			t.Fatalf("unexpected SSE event: %+v", ev)
		}
	default:
		t.Fatal("expected SSE event on note creation")
	}

	// Prefix lookup + Append
	appended, err := ops.AppendNote(ctx, created.ShortID, "- [ ] Polish UI #quiet")
	if err != nil {
		t.Fatalf("AppendNote: %v", err)
	}
	if !strings.Contains(appended.Markdown, "- [ ] Polish UI") || len(appended.Tags) != 4 {
		t.Fatalf("unexpected appended note: md=%q tags=%v", appended.Markdown, appended.Tags)
	}

	// Search with snippet
	searchRes, err := ops.SearchDetailed(ctx, "desktop", 10)
	if err != nil || len(searchRes.Results) != 1 {
		t.Fatalf("SearchDetailed: res=%+v err=%v", searchRes, err)
	}
	if !strings.Contains(strings.ToLower(searchRes.Results[0].Snippet), "desktop") {
		t.Fatalf("expected snippet containing term, got %q", searchRes.Results[0].Snippet)
	}

	// Soft delete -> Trash -> Restore
	if _, err := ops.DeleteNote(ctx, created.ID, false); err != nil {
		t.Fatalf("DeleteNote soft: %v", err)
	}
	trash, err := ops.ListNotes(ctx, noteops.ListNotesInput{Scope: "trash"})
	if err != nil || len(trash.Notes) != 1 {
		t.Fatalf("expected 1 trashed note, got %+v err=%v", trash, err)
	}
	restored, err := ops.RestoreNote(ctx, created.ShortID)
	if err != nil || restored.DeletedAt != nil {
		t.Fatalf("RestoreNote: %+v err=%v", restored, err)
	}

	// Permanent delete
	if _, err := ops.DeleteNote(ctx, created.ID, true); err != nil {
		t.Fatalf("DeleteNote permanent: %v", err)
	}
	if _, err := ops.GetNote(ctx, created.ID); !errors.Is(err, noteops.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after permanent delete, got %v", err)
	}
}

func TestFolderCyclePreventionAndNonCascadingDelete(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	root, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Work"})
	if err != nil {
		t.Fatalf("CreateFolder root: %v", err)
	}
	child, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Backend", ParentID: &root.ID})
	if err != nil {
		t.Fatalf("CreateFolder child: %v", err)
	}
	grand, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "SQLite", ParentID: &child.ID})
	if err != nil {
		t.Fatalf("CreateFolder grandchild: %v", err)
	}

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "WAL Notes",
		Content:  "Dual pool details",
		FolderID: &child.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote in child: %v", err)
	}

	// Moving root under its own descendant grand must be rejected with folder_cycle!
	_, err = ops.UpdateFolder(ctx, root.ID, noteops.UpdateFolderInput{
		ParentID:  &grand.ID,
		SetParent: true,
	})
	if !noteops.IsBadRequest(err) || noteops.BadRequestCode(err) != "folder_cycle" {
		t.Fatalf("expected folder_cycle error, got %v", err)
	}

	// Non-cascading delete of middle folder "Backend":
	// grandchild "SQLite" and note "WAL Notes" must safely fall back to parent "Work"!
	if _, err := ops.DeleteFolder(ctx, child.ID, false); err != nil {
		t.Fatalf("DeleteFolder: %v", err)
	}

	gotNote, err := ops.GetNote(ctx, note.ID)
	if err != nil {
		t.Fatalf("GetNote after folder delete: %v", err)
	}
	if gotNote.DeletedAt != nil || gotNote.FolderID == nil || *gotNote.FolderID != root.ID {
		t.Fatalf("expected note safely reparented to Work (%s), got folder=%v deleted=%v", root.ID, gotNote.FolderID, gotNote.DeletedAt)
	}

	folders, err := ops.ListFolders(ctx, false)
	if err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	var foundGrand *noteops.FolderInfo
	for i := range folders {
		if folders[i].ID == grand.ID {
			foundGrand = &folders[i]
		}
	}
	if foundGrand == nil || foundGrand.ParentID == nil || *foundGrand.ParentID != root.ID {
		t.Fatalf("expected grandchild reparented to Work, got %+v", foundGrand)
	}

	// Restore deleted folder
	restored, err := ops.RestoreFolder(ctx, child.ID)
	if err != nil || restored.DeletedAt != nil {
		t.Fatalf("RestoreFolder: %+v err=%v", restored, err)
	}
}

func TestDatabasePropertiesViewsAndZipExport(t *testing.T) {
	ctx := context.Background()
	ops, blobSvc, _ := setupNoteOps(t)

	// Enable idempotent single database
	db1, err := ops.EnableDatabase(ctx, noteops.EnableDatabaseInput{Name: "项目清单", Icon: "📋"})
	if err != nil || db1.ID != model.SysDefaultDatabaseID {
		t.Fatalf("EnableDatabase: %+v err=%v", db1, err)
	}
	db2, err := ops.EnableDatabase(ctx, noteops.EnableDatabaseInput{})
	if err != nil || db2.ID != db1.ID {
		t.Fatalf("EnableDatabase idempotency: %+v err=%v", db2, err)
	}

	// Create custom property + set value
	prop, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &db1.ID,
		Name:       "Priority",
		Type:       "select",
		ConfigJSON: json.RawMessage(`{"options":{"p1":{"id":"p1","label":"High","color":"rose","order":"a0"}}}`),
	})
	if err != nil {
		t.Fatalf("CreateProperty: %v", err)
	}
	// Built-in Tags cannot be deleted
	if err := ops.DeleteProperty(ctx, model.SysPropTagsID, false); !noteops.IsBadRequest(err) {
		t.Fatalf("expected BadRequest deleting builtin Tags, got %v", err)
	}

	// Upload a blob and reference it in a database note
	up, err := blobSvc.Upload(ctx, "text/plain", strings.NewReader("attachment payload"), nil, nil)
	if err != nil {
		t.Fatalf("blob Upload: %v", err)
	}
	docJSON := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"DB Row"}]},{"type":"moteAttachment","attrs":{"sha256":"` + up.SHA256 + `","filename":"spec.txt"}}]}`)
	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Task One",
		ContentJSON: docJSON,
		DatabaseID:  &db1.ID,
		Tags:        []string{"launch"},
	})
	if err != nil {
		t.Fatalf("CreateNote in DB: %v", err)
	}

	pv, err := ops.SetNotePropertyValue(ctx, note.ID, prop.ID, noteops.SetPropertyValueInput{
		Value:    json.RawMessage(`"p1"`),
		HasValue: true,
	})
	if err != nil || pv.ValueType != "select" {
		t.Fatalf("SetNotePropertyValue: %+v err=%v", pv, err)
	}

	// Export workspace ZIP
	var zipBuf bytes.Buffer
	if err := ops.ExportWorkspaceZip(ctx, blobSvc, &zipBuf, false); err != nil {
		t.Fatalf("ExportWorkspaceZip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	names := make(map[string]bool)
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["Database/Task One.md"] || !names["assets/"+up.SHA256+".txt"] {
		t.Fatalf("unexpected zip entries: %v", names)
	}
}
