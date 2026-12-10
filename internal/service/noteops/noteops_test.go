package noteops_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"reflect"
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
	if !created.Pinned || len(created.Tags) != 1 || created.Tags[0] != "v2" {
		t.Fatalf("expected pinned + explicit tag [v2] only, got pinned=%v tags=%v", created.Pinned, created.Tags)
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
	appended, err := ops.AppendNote(ctx, created.ShortID, "- [ ] Polish UI #calm")
	if err != nil {
		t.Fatalf("AppendNote: %v", err)
	}
	if !strings.Contains(appended.Markdown, "- [ ] Polish UI") || len(appended.Tags) != 1 || appended.Tags[0] != "v2" {
		t.Fatalf("unexpected appended note (inline #calm must not be auto-extracted): md=%q tags=%v", appended.Markdown, appended.Tags)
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

func TestTemplatesLifecycleFromNoteVariableSubstitutionAndInstantiate(t *testing.T) {
	ctx := context.Background()
	ops, _, broker := setupNoteOps(t)

	// Pin deterministic clock: 2026-11-27 is a Friday (周五)
	fixedTime := time.Date(2026, 11, 27, 9, 5, 0, 0, time.UTC)
	ops.SetNowFunc(func() time.Time { return fixedTime })

	evCh, unsub := broker.Subscribe()
	defer unsub()

	// 1. Fresh workspace starts clean with 0 legacy global templates (templates live inside Collections, #40).
	ws, err := ops.GetWorkspace(ctx)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	if len(ws.Templates) != 0 {
		t.Fatalf("expected 0 legacy global templates in fresh workspace, got %d", len(ws.Templates))
	}

	// 2. Create two Collections with identically-named properties to prove strict Collection-scoping.
	colA, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Roadmap", Template: "blank"})
	if err != nil {
		t.Fatalf("CreateCollection A: %v", err)
	}
	colB, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Bugs", Template: "blank"})
	if err != nil {
		t.Fatalf("CreateCollection B: %v", err)
	}
	statusA, err := ops.CreateCollectionProperty(ctx, colA.ID, noteops.CreateCollectionPropertyInput{
		Name: "Status",
		Type: model.PropTypeStatus,
	})
	if err != nil {
		t.Fatalf("CreateCollectionProperty Status A: %v", err)
	}
	priorityA, err := ops.CreateCollectionProperty(ctx, colA.ID, noteops.CreateCollectionPropertyInput{
		Name: "Priority",
		Type: model.PropTypeSelect,
		Options: []noteops.CollectionPropertyOption{
			{ID: "p0", Label: "P0", Color: "rose"},
			{ID: "p1", Label: "P1", Color: "amber"},
		},
	})
	if err != nil {
		t.Fatalf("CreateCollectionProperty Priority A: %v", err)
	}
	areaA, err := ops.CreateCollectionProperty(ctx, colA.ID, noteops.CreateCollectionPropertyInput{
		Name: "Area",
		Type: model.PropTypeMultiSelect,
		Options: []noteops.CollectionPropertyOption{
			{ID: "a_ed", Label: "Editor", Color: "blue"},
			{ID: "a_col", Label: "Collections", Color: "purple"},
		},
	})
	if err != nil {
		t.Fatalf("CreateCollectionProperty Area A: %v", err)
	}
	dueA, err := ops.CreateCollectionProperty(ctx, colA.ID, noteops.CreateCollectionPropertyInput{
		Name: "Start Date",
		Type: model.PropTypeDate,
	})
	if err != nil {
		t.Fatalf("CreateCollectionProperty Date A: %v", err)
	}
	if _, err := ops.CreateCollectionProperty(ctx, colB.ID, noteops.CreateCollectionPropertyInput{
		Name: "Status",
		Type: model.PropTypeStatus,
	}); err != nil {
		t.Fatalf("CreateCollectionProperty Status B: %v", err)
	}

	// Drain prior events.
	for len(evCh) > 0 {
		<-evCh
	}

	// 3. Create default Collection template "Feature Spec" with pre-filled properties & variable-substituted title/body.
	tpl1, err := ops.CreateCollectionTemplate(ctx, colA.ID, noteops.CreateCollectionTemplateInput{
		Name:         "Feature Spec",
		Icon:         "📐",
		Description:  "Structured feature design",
		TitlePattern: "Feature Spec — {{date}}",
		Content:      "## Summary\n\nDrafted on {{date}} ({{weekday}}) at {{time}} / {{datetime}}\n\n- [ ] Write design\n- [ ] Ship",
		PropertyValues: map[string]any{
			"Status":     "Not started",
			"Priority":   "P1",
			"Area":       []string{"Editor", "Collections"},
			"Start Date": "{{date}}",
		},
		IsDefault: true,
	})
	if err != nil {
		t.Fatalf("CreateCollectionTemplate tpl1: %v", err)
	}
	if tpl1.DatabaseID == nil || *tpl1.DatabaseID != colA.ID || !tpl1.IsDefault {
		t.Fatalf("unexpected tpl1 metadata: %+v", tpl1)
	}
	if tpl1.Properties[statusA.ID].ValueJSON == "" || tpl1.Properties[priorityA.ID].ValueJSON != `"p1"` || tpl1.Properties[areaA.ID].ValueJSON == "" || tpl1.Properties[dueA.ID].ValueJSON != `"{{date}}"` {
		t.Fatalf("unexpected tpl1 properties: %+v", tpl1.Properties)
	}

	// Verify SSE event emitted for template upsert.
	select {
	case ev := <-evCh:
		if ev.Entity != "template" || ev.ID != tpl1.ID || ev.Action != "upsert" {
			t.Fatalf("unexpected SSE event: %+v", ev)
		}
	default:
		t.Fatal("expected template upsert SSE event")
	}

	// Workspace snapshot must include Collection template reactively.
	ws, err = ops.GetWorkspace(ctx)
	if err != nil || len(ws.Templates) != 1 || ws.Templates[0].ID != tpl1.ID {
		t.Fatalf("expected 1 Collection template in workspace snapshot, got %+v err=%v", ws.Templates, err)
	}

	// 4. Create second template with IsDefault=true -> atomically clears tpl1.IsDefault!
	tpl2, err := ops.CreateCollectionTemplate(ctx, colA.ID, noteops.CreateCollectionTemplateInput{
		Name:         "Bug Report",
		Icon:         "🐛",
		TitlePattern: "Bug — {{date}}",
		Content:      "## Steps\n\n1. Repro",
		PropertyValues: map[string]any{
			"Status":   "In progress",
			"Priority": "P0",
		},
		IsDefault: true,
	})
	if err != nil {
		t.Fatalf("CreateCollectionTemplate tpl2: %v", err)
	}
	listedA, err := ops.ListCollectionTemplates(ctx, colA.ID)
	if err != nil || len(listedA) != 2 {
		t.Fatalf("ListCollectionTemplates A: %+v err=%v", listedA, err)
	}
	if listedA[0].IsDefault || !listedA[1].IsDefault {
		t.Fatalf("expected only tpl2 to be default after atomic swap, got tpl1=%v tpl2=%v", listedA[0].IsDefault, listedA[1].IsDefault)
	}
	// Collection B must still have 0 templates.
	listedB, err := ops.ListCollectionTemplates(ctx, colB.ID)
	if err != nil || len(listedB) != 0 {
		t.Fatalf("expected 0 templates in Collection B, got %+v err=%v", listedB, err)
	}

	// 5. Switch default back to tpl1, then instantiate default (empty tplRef) with property override.
	if _, err := ops.SetDefaultCollectionTemplate(ctx, colA.ID, tpl1.ID); err != nil {
		t.Fatalf("SetDefaultCollectionTemplate: %v", err)
	}
	inst1, err := ops.InstantiateCollectionTemplate(ctx, colA.ID, "", noteops.InstantiateCollectionTemplateInput{
		Properties: map[string]any{
			"Priority": "P0", // overrides template P1!
		},
	})
	if err != nil {
		t.Fatalf("InstantiateCollectionTemplate default: %v", err)
	}
	if inst1.DatabaseID == nil || *inst1.DatabaseID != colA.ID {
		t.Fatalf("expected note inside colA, got %+v", inst1.DatabaseID)
	}
	if inst1.Title != "Feature Spec — 2026-11-27" {
		t.Fatalf("expected expanded title 'Feature Spec — 2026-11-27', got %q", inst1.Title)
	}
	if !strings.Contains(inst1.PlainText, "2026-11-27 (周五) at 09:05 / 2026-11-27 09:05") {
		t.Fatalf("expected expanded template variables in body, got %q", inst1.PlainText)
	}
	if inst1.Properties["Status"] != "Not started" || inst1.Properties["Priority"] != "P0" || inst1.Properties["Start Date"] != "2026-11-27" {
		t.Fatalf("unexpected instantiated properties: %+v", inst1.Properties)
	}

	// 6. Clone existing record into a template (FromNoteID) & Duplicate template.
	cloned, err := ops.CreateCollectionTemplate(ctx, colA.ID, noteops.CreateCollectionTemplateInput{
		FromNoteID: inst1.ID,
		Name:       "Cloned From Record",
	})
	if err != nil {
		t.Fatalf("CreateCollectionTemplate FromNoteID: %v", err)
	}
	if cloned.Properties[priorityA.ID].ValueJSON != `"p0"` {
		t.Fatalf("expected cloned template to preserve P0 property, got %+v", cloned.Properties)
	}

	dup, err := ops.DuplicateCollectionTemplate(ctx, colA.ID, tpl1.ID)
	if err != nil {
		t.Fatalf("DuplicateCollectionTemplate: %v", err)
	}
	if dup.Name != "Feature Spec (Copy)" || dup.IsDefault {
		t.Fatalf("unexpected duplicated template: %+v", dup)
	}

	// 7. Clear default template back to blank record -> instantiating "" returns ErrNotFound.
	if _, err := ops.SetDefaultCollectionTemplate(ctx, colA.ID, ""); err != nil {
		t.Fatalf("clear default: %v", err)
	}
	if _, err := ops.InstantiateCollectionTemplate(ctx, colA.ID, "", noteops.InstantiateCollectionTemplateInput{}); !errors.Is(err, noteops.ErrNotFound) {
		t.Fatalf("expected ErrNotFound when no default template is set, got %v", err)
	}

	// 8. Update & soft-delete template -> verify SSE delete event.
	newName := "Bug Report v2"
	updatedTpl, err := ops.UpdateCollectionTemplate(ctx, colA.ID, tpl2.ID, noteops.UpdateCollectionTemplateInput{
		Name:            &newName,
		UnsetProperties: []string{"Priority"},
	})
	if err != nil || updatedTpl.Name != "Bug Report v2" {
		t.Fatalf("UpdateCollectionTemplate: %+v err=%v", updatedTpl, err)
	}
	if _, stillHas := updatedTpl.Properties[priorityA.ID]; stillHas {
		t.Fatalf("expected Priority unset on template, got %+v", updatedTpl.Properties)
	}

	for len(evCh) > 0 {
		<-evCh
	}
	if _, err := ops.DeleteCollectionTemplate(ctx, colA.ID, tpl2.ID, false); err != nil {
		t.Fatalf("DeleteCollectionTemplate: %v", err)
	}
	select {
	case ev := <-evCh:
		if ev.Entity != "template" || ev.ID != tpl2.ID || ev.Action != "delete" {
			t.Fatalf("unexpected delete SSE event: %+v", ev)
		}
	default:
		t.Fatal("expected template delete SSE event")
	}
	if _, err := ops.GetCollectionTemplate(ctx, colA.ID, tpl2.ID); !errors.Is(err, noteops.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for deleted template, got %v", err)
	}
}

func TestBidirectionalLinksResolutionPriorityBacklinksAndLifecycle(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	// Create folders: Work/Backend and Personal
	workBackend, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Work/Backend"})
	if err != nil {
		t.Fatalf("CreateFolder Work/Backend: %v", err)
	}
	personal, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Personal"})
	if err != nil {
		t.Fatalf("CreateFolder Personal: %v", err)
	}

	// Create homonym notes "Design Spec" in both folders + an untitled note with derived first-line title.
	workSpec, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Design Spec",
		Content:  "# Storage\n\nSQLite WAL design.",
		FolderID: &workBackend.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote workSpec: %v", err)
	}
	personalSpec, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Design Spec",
		Content:  "Personal home office plan.",
		FolderID: &personal.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote personalSpec: %v", err)
	}
	untitledTarget, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "",
		Content: "灵感草稿本\n第二行详细补充。",
	})
	if err != nil {
		t.Fatalf("CreateNote untitledTarget: %v", err)
	}

	// 1. Same-folder priority + case-insensitive + folder/note#heading + alias + untitled first-line + unresolved link + inline #tag safety.
	workSource, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Sprint Review",
		FolderID: &workBackend.ID,
		Content: strings.Join([]string{
			"同目录大小写不敏感引用 [[design spec#Storage]] 与显式路径 [[personal/design spec|个人方案]]。",
			"同时关联无标题笔记 [[灵感草稿本]]、未创建链接 [[未来计划]]，以及真实标签 #review。",
		}, "\n"),
	})
	if err != nil {
		t.Fatalf("CreateNote workSource: %v", err)
	}

	// Verify neither #Storage inside [[design spec#Storage]] nor body #review became an auto-extracted tag.
	if len(workSource.Tags) != 0 {
		t.Fatalf("expected no auto-extracted inline tags, got %v", workSource.Tags)
	}
	// Verify backfilled targetIds are persisted in content_json.
	if !strings.Contains(string(workSource.ContentJSON), workSpec.ID) ||
		!strings.Contains(string(workSource.ContentJSON), personalSpec.ID) ||
		!strings.Contains(string(workSource.ContentJSON), untitledTarget.ID) {
		t.Fatalf("expected resolved targetIds backfilled into content_json: %s", string(workSource.ContentJSON))
	}
	// Verify outlinks include resolved (exists=true) and unresolved (exists=false).
	if len(workSource.Outlinks) != 4 {
		t.Fatalf("expected 4 outlinks on workSource, got %+v", workSource.Outlinks)
	}
	if workSource.Outlinks[0].NoteID != workSpec.ID || workSource.Outlinks[0].Heading != "Storage" || !workSource.Outlinks[0].Exists || workSource.Outlinks[0].FolderPath != "Work/Backend" {
		t.Fatalf("expected same-folder workSpec outlink first, got %+v", workSource.Outlinks[0])
	}
	if workSource.Outlinks[1].NoteID != personalSpec.ID || !workSource.Outlinks[1].Exists || workSource.Outlinks[1].FolderPath != "Personal" {
		t.Fatalf("expected explicit Personal/Design Spec outlink second, got %+v", workSource.Outlinks[1])
	}
	if workSource.Outlinks[2].NoteID != untitledTarget.ID || !workSource.Outlinks[2].Exists {
		t.Fatalf("expected untitled first-line target outlink third, got %+v", workSource.Outlinks[2])
	}
	if workSource.Outlinks[3].NoteID != "" || workSource.Outlinks[3].Title != "未来计划" || workSource.Outlinks[3].Exists {
		t.Fatalf("expected unresolved outlink fourth, got %+v", workSource.Outlinks[3])
	}

	// Verify Backlinks on workSpec (via GetNote and GetBacklinks with short prefix) and workspace backlink_counts.
	gotWorkSpec, err := ops.GetNote(ctx, workSpec.ID[:18])
	if err != nil {
		t.Fatalf("GetNote workSpec: %v", err)
	}
	if len(gotWorkSpec.Backlinks) != 1 || gotWorkSpec.Backlinks[0].NoteID != workSource.ID || gotWorkSpec.Backlinks[0].Heading != "Storage" || gotWorkSpec.Backlinks[0].FolderPath != "Work/Backend" {
		t.Fatalf("unexpected backlinks on workSpec: %+v", gotWorkSpec.Backlinks)
	}
	if !strings.Contains(gotWorkSpec.Backlinks[0].Context, "design spec") {
		t.Fatalf("expected context preview on backlink, got %q", gotWorkSpec.Backlinks[0].Context)
	}

	wsSnap, err := ops.GetWorkspace(ctx)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	if wsSnap.BacklinkCounts[workSpec.ID] != 1 || wsSnap.BacklinkCounts[personalSpec.ID] != 1 || wsSnap.BacklinkCounts[untitledTarget.ID] != 1 {
		t.Fatalf("unexpected workspace backlink_counts: %+v", wsSnap.BacklinkCounts)
	}

	// 2. AppendNote adds a second heading link to workSpec + self-link is skipped!
	if _, err := ops.AppendNote(ctx, workSource.ID[:18], "追加引用 [[Backend/Design Spec#Benchmarks]] 以及自链 [[Sprint Review]]"); err != nil {
		t.Fatalf("AppendNote: %v", err)
	}
	blRes, err := ops.GetBacklinks(ctx, workSpec.ID[:18])
	if err != nil || len(blRes.Backlinks) != 2 {
		t.Fatalf("expected 2 backlinks on workSpec (#Storage & #Benchmarks), got %+v err=%v", blRes, err)
	}
	selfBl, err := ops.GetBacklinks(ctx, workSource.ID[:18])
	if err != nil || len(selfBl.Backlinks) != 0 {
		t.Fatalf("expected self-link skipped (0 backlinks on workSource), got %+v err=%v", selfBl, err)
	}

	// 3. Soft-delete source note -> backlinks immediately hidden; RestoreNote -> backlinks immediately reappear!
	if _, err := ops.DeleteNote(ctx, workSource.ID, false); err != nil {
		t.Fatalf("soft-delete workSource: %v", err)
	}
	blAfterTrash, err := ops.GetBacklinks(ctx, workSpec.ID)
	if err != nil || len(blAfterTrash.Backlinks) != 0 {
		t.Fatalf("expected 0 backlinks after source moved to Trash, got %+v err=%v", blAfterTrash, err)
	}
	wsAfterTrash, err := ops.GetWorkspace(ctx)
	if err != nil || wsAfterTrash.BacklinkCounts[workSpec.ID] != 0 {
		t.Fatalf("expected backlink_counts[workSpec]=0 after trash, got %+v", wsAfterTrash.BacklinkCounts)
	}

	if _, err := ops.RestoreNote(ctx, workSource.ID); err != nil {
		t.Fatalf("RestoreNote workSource: %v", err)
	}
	blAfterRestore, err := ops.GetBacklinks(ctx, workSpec.ID)
	if err != nil || len(blAfterRestore.Backlinks) != 2 {
		t.Fatalf("expected 2 backlinks restored after RestoreNote, got %+v err=%v", blAfterRestore, err)
	}

	// 4. UpdateNote removing links deletes stale backlinks cleanly; existing targetId stays valid even after target rename.
	renamedTitle := "Design Spec V2"
	if _, err := ops.UpdateNote(ctx, personalSpec.ID, noteops.UpdateNoteInput{Title: &renamedTitle}); err != nil {
		t.Fatalf("rename personalSpec: %v", err)
	}
	// Replace workSource content with only an explicit targetId link to personalSpec (using stale label "旧名称").
	onlyPersonalDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"仅保留 "},{"type":"noteLink","attrs":{"targetId":"` + personalSpec.ID + `","label":"旧名称","heading":"","trigger":"mention"}}]}]}`)
	updatedSource, err := ops.UpdateNote(ctx, workSource.ID, noteops.UpdateNoteInput{ContentJSON: &onlyPersonalDoc})
	if err != nil {
		t.Fatalf("UpdateNote workSource: %v", err)
	}
	if len(updatedSource.Outlinks) != 1 || updatedSource.Outlinks[0].NoteID != personalSpec.ID || updatedSource.Outlinks[0].Title != "Design Spec V2" {
		t.Fatalf("expected outlink resolved by existing targetId with live renamed title, got %+v", updatedSource.Outlinks)
	}
	blWorkAfterUpdate, err := ops.GetBacklinks(ctx, workSpec.ID)
	if err != nil || len(blWorkAfterUpdate.Backlinks) != 0 {
		t.Fatalf("expected stale backlinks removed from workSpec after edit, got %+v err=%v", blWorkAfterUpdate, err)
	}

	// 5. InstantiateTemplate automatically resolves and indexes wikilinks inside template body.
	tpl, err := ops.CreateTemplate(ctx, noteops.CreateTemplateInput{
		Name:    "链接模板",
		Scope:   "note",
		Content: "模板自动关联 [[Work/Backend/Design Spec V2]] 与 [[Work/Backend/Design Spec]]",
	})
	if err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}
	instNote, err := ops.InstantiateTemplate(ctx, tpl.ID, noteops.InstantiateTemplateInput{
		Title:    "实例化链接笔记",
		FolderID: &workBackend.ID,
	})
	if err != nil {
		t.Fatalf("InstantiateTemplate: %v", err)
	}
	blWorkFromTpl, err := ops.GetBacklinks(ctx, workSpec.ID)
	if err != nil || len(blWorkFromTpl.Backlinks) != 1 || blWorkFromTpl.Backlinks[0].NoteID != instNote.ID {
		t.Fatalf("expected backlink from instantiated template note, got %+v err=%v", blWorkFromTpl, err)
	}
}

func TestResolvePendingLinksOnCreateAndRename(t *testing.T) {
	ctx := context.Background()
	ops, _, broker := setupNoteOps(t)

	workDir, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Work"})
	if err != nil {
		t.Fatalf("CreateFolder Work: %v", err)
	}
	otherDir, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Other"})
	if err != nil {
		t.Fatalf("CreateFolder Other: %v", err)
	}

	// Create source notes referencing not-yet-existing notes (dashed/unresolved links).
	srcInWork, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Index",
		FolderID: &workDir.ID,
		Content:  "参考 [[future spec]] 以及 [[Work/Design Guide#Storage]]",
	})
	if err != nil {
		t.Fatalf("CreateNote srcInWork: %v", err)
	}
	if len(srcInWork.Outlinks) != 2 || srcInWork.Outlinks[0].Exists || srcInWork.Outlinks[1].Exists {
		t.Fatalf("expected 2 unresolved outlinks initially, got %+v", srcInWork.Outlinks)
	}

	evCh, unsub := broker.Subscribe()
	defer unsub()

	// 1. Creating "Future Spec" (case-insensitive) in Work automatically resolves srcInWork's pending link!
	futureSpec, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Future Spec",
		FolderID: &workDir.ID,
		Content:  "Newly created spec",
	})
	if err != nil {
		t.Fatalf("CreateNote futureSpec: %v", err)
	}
	if len(futureSpec.Backlinks) != 1 || futureSpec.Backlinks[0].NoteID != srcInWork.ID {
		t.Fatalf("expected immediate backlink from srcInWork on CreateNote, got %+v", futureSpec.Backlinks)
	}

	// Verify srcInWork's content_json has targetId backfilled and SSE event was emitted for srcInWork.
	reloadedSrc, err := ops.GetNote(ctx, srcInWork.ID)
	if err != nil {
		t.Fatalf("GetNote srcInWork: %v", err)
	}
	if !strings.Contains(string(reloadedSrc.ContentJSON), `"targetId":"`+futureSpec.ID+`"`) {
		t.Fatalf("expected backfilled targetId in srcInWork content_json: %s", string(reloadedSrc.ContentJSON))
	}

	sawSrcSSE := false
	for drained := 0; drained < 8; drained++ {
		select {
		case ev := <-evCh:
			if ev.Entity == "note" && ev.ID == srcInWork.ID && ev.Action == "upsert" {
				sawSrcSSE = true
			}
		default:
			drained = 8
		}
	}
	if !sawSrcSSE {
		t.Fatal("expected SSE upsert broadcast for backfilled source note")
	}

	// 2. Rename an existing note in Work to "Design Guide" -> lights up [[Work/Design Guide#Storage]]!
	draft, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Untitled Draft",
		FolderID: &workDir.ID,
		Content:  "## Storage\nDetails",
	})
	if err != nil {
		t.Fatalf("CreateNote draft: %v", err)
	}
	// Also create a note in Other with same title later to ensure path-qualified link targets Work.
	_, err = ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Design Guide",
		FolderID: &otherDir.ID,
		Content:  "Other dir guide",
	})
	if err != nil {
		t.Fatalf("CreateNote otherGuide: %v", err)
	}
	newTitle := "Design Guide"
	renamed, err := ops.UpdateNote(ctx, draft.ID, noteops.UpdateNoteInput{Title: &newTitle})
	if err != nil {
		t.Fatalf("UpdateNote rename: %v", err)
	}
	if len(renamed.Backlinks) != 1 || renamed.Backlinks[0].NoteID != srcInWork.ID || renamed.Backlinks[0].Heading != "Storage" {
		t.Fatalf("expected backlink with heading Storage after rename, got %+v", renamed.Backlinks)
	}
}

func TestNoteRevisionsThrottlePruneAndRestore(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	curTime := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	ops.SetNowFunc(func() time.Time { return curTime })
	ops.SetRevisionInterval(5 * time.Minute)

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "V1 Title",
		Content: "Initial version body",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	// Pin-only update (no title/content change) must NOT create a revision.
	pinTrue := model.FlexBool(true)
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Pinned: &pinTrue}); err != nil {
		t.Fatalf("pin update: %v", err)
	}
	revs, err := ops.ListNoteRevisions(ctx, note.ID)
	if err != nil || len(revs) != 0 {
		t.Fatalf("expected 0 revisions on pin-only update, got %d err=%v", len(revs), err)
	}

	// First substantive edit creates a snapshot of V1 immediately.
	curTime = curTime.Add(1 * time.Minute)
	v2Title := "V2 Title"
	v2Doc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Second version"}]}]}`)
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &v2Title, ContentJSON: &v2Doc}); err != nil {
		t.Fatalf("update to V2: %v", err)
	}
	revs, err = ops.ListNoteRevisions(ctx, note.ID)
	if err != nil || len(revs) != 1 || revs[0].Title != "V1 Title" || revs[0].Reason != "auto" || !strings.Contains(revs[0].Excerpt, "Initial version") {
		t.Fatalf("expected 1 auto revision of V1, got %+v err=%v", revs, err)
	}
	revV1ID := revs[0].ID

	// Edit 2 minutes later (< 5m throttle) must NOT create a new snapshot.
	curTime = curTime.Add(2 * time.Minute)
	v3Title := "V3 Title"
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &v3Title}); err != nil {
		t.Fatalf("update to V3: %v", err)
	}
	revs, err = ops.ListNoteRevisions(ctx, note.ID)
	if err != nil || len(revs) != 1 {
		t.Fatalf("expected throttle to keep 1 revision within 5m, got %d", len(revs))
	}

	// AppendNote 6 minutes after last snapshot (>= 5m) snapshots V3 before appending.
	curTime = curTime.Add(4 * time.Minute) // total 6m since revV1
	if _, err := ops.AppendNote(ctx, note.ID, "Appended paragraph"); err != nil {
		t.Fatalf("AppendNote: %v", err)
	}
	revs, err = ops.ListNoteRevisions(ctx, note.ID)
	if err != nil || len(revs) != 2 || revs[0].Title != "V3 Title" {
		t.Fatalf("expected 2 revisions after AppendNote >=5m, got %+v err=%v", revs, err)
	}

	// GetNoteRevision returns full content_json.
	detailRev, err := ops.GetNoteRevision(ctx, note.ID, revV1ID)
	if err != nil || detailRev.Title != "V1 Title" || !strings.Contains(string(detailRev.ContentJSON), "Initial version body") {
		t.Fatalf("unexpected GetNoteRevision: %+v err=%v", detailRev, err)
	}

	// RestoreNoteRevision saves current state as before_restore and restores V1!
	curTime = curTime.Add(1 * time.Minute)
	restored, err := ops.RestoreNoteRevision(ctx, note.ID, revV1ID)
	if err != nil {
		t.Fatalf("RestoreNoteRevision: %v", err)
	}
	if restored.Title != "V1 Title" || !strings.Contains(restored.PlainText, "Initial version body") {
		t.Fatalf("unexpected restored note: %+v", restored)
	}
	revsAfterRestore, err := ops.ListNoteRevisions(ctx, note.ID)
	if err != nil || len(revsAfterRestore) != 3 || revsAfterRestore[0].Reason != "before_restore" || revsAfterRestore[0].Title != "V3 Title" {
		t.Fatalf("expected before_restore snapshot at head, got %+v err=%v", revsAfterRestore, err)
	}

	// Prune cap at 40 snapshots.
	ops.SetRevisionInterval(0)
	for i := 0; i < 45; i++ {
		curTime = curTime.Add(time.Second)
		tStr := "Loop " + string(rune('A'+(i%26))) + strings.Repeat("!", i%5)
		if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &tStr}); err != nil {
			t.Fatalf("loop update %d: %v", i, err)
		}
	}
	prunedRevs, err := ops.ListNoteRevisions(ctx, note.ID)
	if err != nil || len(prunedRevs) != 40 {
		t.Fatalf("expected 40 pruned revisions, got %d err=%v", len(prunedRevs), err)
	}
}

func TestRestoreNoteRevisionWithBackupAndCreateManualRevision(t *testing.T) {
	ops, _, _ := setupNoteOpsWithStore(t)
	ctx := context.Background()

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Draft Alpha",
		Content: "Alpha body",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	manual, err := ops.CreateNoteRevision(ctx, note.ID)
	if err != nil {
		t.Fatalf("CreateNoteRevision: %v", err)
	}
	if manual.ID == "" || manual.Reason != "manual" || manual.Title != "Draft Alpha" {
		t.Fatalf("unexpected manual revision summary: %+v", manual)
	}

	nextTitle := "Draft Beta"
	nextDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Beta body"}]}]}`)
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &nextTitle, ContentJSON: &nextDoc}); err != nil {
		t.Fatalf("UpdateNote: %v", err)
	}

	restored, backupID, err := ops.RestoreNoteRevisionWithBackup(ctx, note.ID, manual.ID)
	if err != nil {
		t.Fatalf("RestoreNoteRevisionWithBackup: %v", err)
	}
	if restored.Title != "Draft Alpha" || !strings.Contains(restored.PlainText, "Alpha body") {
		t.Fatalf("expected Draft Alpha restored, got %+v", restored)
	}
	if backupID == "" {
		t.Fatal("expected non-empty backupRevisionID")
	}
	backupRev, err := ops.GetNoteRevision(ctx, note.ID, backupID)
	if err != nil {
		t.Fatalf("GetNoteRevision(backupID): %v", err)
	}
	if backupRev.Reason != "before_restore" || backupRev.Title != "Draft Beta" {
		t.Fatalf("unexpected backup revision: %+v", backupRev)
	}

	reverted, err := ops.RestoreNoteRevision(ctx, note.ID, backupID)
	if err != nil {
		t.Fatalf("undo via RestoreNoteRevision(backupID): %v", err)
	}
	if reverted.Title != "Draft Beta" || !strings.Contains(reverted.PlainText, "Beta body") {
		t.Fatalf("expected Draft Beta after undo, got %+v", reverted)
	}
}

func makeSmallPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestImportMarkdownAndZipObsidianVault(t *testing.T) {
	ctx := context.Background()
	ops, blobSvc, _ := setupNoteOps(t)

	// Pre-existing note with a pending link to a note that will be imported.
	existingNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Existing Hub",
		Content: "等待导入 [[Engineering/Architecture]]",
	})
	if err != nil {
		t.Fatalf("CreateNote existing: %v", err)
	}

	// 1. ImportMarkdown with frontmatter + forward cross-note wikilink.
	mdRes, err := ops.ImportMarkdown(ctx, noteops.ImportMarkdownInput{
		Files: []noteops.ImportMarkdownFile{
			{
				Path: "Engineering/Overview.md",
				Content: strings.Join([]string{
					"---",
					"title: System Overview",
					"tags:",
					"  - go",
					"  - \"backend\"",
					"pinned: true",
					"---",
					"参见 [[Architecture#Database]] 与 [[Existing Hub]] #imported",
				}, "\n"),
			},
			{
				Path:    "Engineering/Architecture.md",
				Content: "---\ntags: [sqlite, cas]\n---\n## Database\n\n回链到 [[System Overview]]。",
			},
		},
	})
	if err != nil {
		t.Fatalf("ImportMarkdown: %v", err)
	}
	if mdRes.FoldersCreated != 1 || mdRes.NotesCreated != 2 || len(mdRes.NoteIDs) != 2 {
		t.Fatalf("unexpected ImportMarkdown result: %+v", mdRes)
	}
	// Overview -> Architecture, Overview -> Existing Hub, Architecture -> Overview, Existing Hub -> Architecture = 4 resolved links!
	if mdRes.LinksResolved != 4 {
		t.Fatalf("expected 4 resolved links across imported + existing notes, got %+v", mdRes)
	}

	overview, err := ops.GetNote(ctx, mdRes.NoteIDs[0])
	if err != nil {
		t.Fatalf("GetNote overview: %v", err)
	}
	// Only explicit YAML frontmatter tags ([go backend]) are imported; body #imported stays literal.
	if overview.Title != "System Overview" || !overview.Pinned || overview.FolderPath != "Engineering" || len(overview.Tags) != 2 {
		t.Fatalf("unexpected imported overview note: %+v", overview)
	}
	arch, err := ops.GetNote(ctx, mdRes.NoteIDs[1])
	if err != nil {
		t.Fatalf("GetNote arch: %v", err)
	}
	if arch.Title != "Architecture" || len(arch.Backlinks) != 2 {
		t.Fatalf("expected Architecture with 2 backlinks (Overview + Existing Hub), got title=%q backlinks=%+v", arch.Title, arch.Backlinks)
	}
	_ = existingNote

	// 2. ImportZipBytes simulating an Obsidian vault with local images (.png + .svg), hidden .obsidian dir, and folder reuse.
	pngData := makeSmallPNGBytes(t)
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><circle cx="12" cy="12" r="10"/></svg>`)

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	addZip := func(name string, data []byte) {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := fw.Write(data); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	addZip(".obsidian/app.json", []byte(`{"ignored":true}`))
	addZip("__MACOSX/._Guide.md", []byte("junk"))
	addZip("assets/arch.png", pngData)
	addZip("attachments/badge.svg", svgData)
	addZip("Engineering/Guide.md", []byte("---\ntitle: \"Guide: Local First\"\ntags: [guide]\n---\n![架构图](../assets/arch.png)\n\n![[badge.svg|200]]\n\n链接到 [[Architecture]]"))
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}

	zipRes, err := ops.ImportZipBytes(ctx, blobSvc, zipBuf.Bytes(), "")
	if err != nil {
		t.Fatalf("ImportZipBytes: %v", err)
	}
	// Engineering folder already exists -> FoldersCreated == 0; 1 note; 2 unique blobs; 1 link resolved!
	if zipRes.FoldersCreated != 0 || zipRes.NotesCreated != 1 || zipRes.BlobsCreated != 2 || zipRes.LinksResolved != 1 {
		t.Fatalf("unexpected ImportZipBytes result: %+v", zipRes)
	}

	guide, err := ops.GetNote(ctx, zipRes.NoteIDs[0])
	if err != nil {
		t.Fatalf("GetNote guide: %v", err)
	}
	if guide.Title != "Guide: Local First" || guide.FolderPath != "Engineering" {
		t.Fatalf("unexpected guide metadata: title=%q folder=%q", guide.Title, guide.FolderPath)
	}
	if guide.CoverBlobHash == "" || len(guide.BlobHashes) != 2 {
		t.Fatalf("expected 2 localized CAS blobs + cover hash, got cover=%q blobs=%v content=%s", guide.CoverBlobHash, guide.BlobHashes, string(guide.ContentJSON))
	}
	if !strings.Contains(string(guide.ContentJSON), `"type":"moteImage"`) {
		t.Fatalf("expected moteImage nodes in content_json: %s", string(guide.ContentJSON))
	}
}

func TestWhiteboardLifecycleValidationFolderSafetySSEAndZipExport(t *testing.T) {
	ctx := context.Background()
	ops, blobSvc, broker := setupNoteOps(t)

	evCh, unsub := broker.Subscribe()
	defer unsub()

	expectEvent := func(wantEntity, wantID, wantAction string) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			select {
			case ev := <-evCh:
				if ev.Entity == wantEntity && ev.ID == wantID && ev.Action == wantAction {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE event entity=%q id=%q action=%q", wantEntity, wantID, wantAction)
			}
		}
	}

	// Empty workspace must return non-nil empty whiteboards slice.
	ws0, err := ops.GetWorkspace(ctx)
	if err != nil {
		t.Fatalf("GetWorkspace empty: %v", err)
	}
	if ws0.Whiteboards == nil || len(ws0.Whiteboards) != 0 {
		t.Fatalf("expected empty non-nil Whiteboards slice, got %#v", ws0.Whiteboards)
	}

	// Setup folder hierarchy: Work -> Work/Arch
	work, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Work"})
	if err != nil {
		t.Fatalf("CreateFolder Work: %v", err)
	}
	arch, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Arch", ParentID: &work.ID})
	if err != nil {
		t.Fatalf("CreateFolder Arch: %v", err)
	}

	// Validation: scene_json must be valid JSON object, <= 16 MiB, elements must be array.
	if _, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:     "Bad array",
		SceneJSON: json.RawMessage(`[1,2,3]`),
	}); !noteops.IsBadRequest(err) {
		t.Fatalf("expected BadRequest for array scene_json, got %v", err)
	}
	if _, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:     "Bad elements",
		SceneJSON: json.RawMessage(`{"version":1,"elements":"not-array"}`),
	}); !noteops.IsBadRequest(err) {
		t.Fatalf("expected BadRequest for non-array elements, got %v", err)
	}
	oversizedScene := []byte(`{"version":1,"elements":[],"pad":"` + strings.Repeat("a", noteops.MaxWhiteboardSceneBytes+1) + `"}`)
	if _, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:     "Too big",
		SceneJSON: json.RawMessage(oversizedScene),
	}); !noteops.IsBadRequest(err) {
		t.Fatalf("expected BadRequest for >16MiB scene_json, got %v", err)
	}

	// Validation: thumbnail_svg XSS & size checks.
	badSVGs := []string{
		`<div>not svg</div>`,
		`<svg><script>alert(1)</script></svg>`,
		`<svg onload="alert(1)"></svg>`,
		`<svg><image href="x" onerror="alert(1)"/></svg>`,
		`<svg/onload=alert(1)></svg>`,
		`<svg><a href="javascript:alert(1)">x</a></svg>`,
		`<svg><a href="&#x6a;avascript:alert(1)">x</a></svg>`,
		`<svg>` + strings.Repeat("a", noteops.MaxWhiteboardThumbnailBytes+1) + `</svg>`,
	}
	for _, bad := range badSVGs {
		if _, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
			Title:        "Bad SVG",
			ThumbnailSVG: bad,
		}); !noteops.IsBadRequest(err) {
			t.Fatalf("expected BadRequest for unsafe/invalid thumbnail_svg %q, got %v", bad[:min(48, len(bad))], err)
		}
	}

	// Validation: nonexistent folder_id rejected.
	missingFolder := "00000000-0000-7000-8000-ffffffffffff"
	if _, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:    "Bad Folder",
		FolderID: &missingFolder,
	}); !errors.Is(err, noteops.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown folder_id, got %v", err)
	}

	// Valid creation with benign SVG (including attributes like version=, stroke-linejoin=, &lt;script&gt; text) and 2 elements.
	validSVG := `<svg xmlns="http://www.w3.org/2000/svg" version="1.1" viewBox="0 0 200 100"><rect x="10" y="10" width="80" height="40" stroke-linejoin="round"/><text dominant-baseline="middle">&lt;script&gt;</text></svg>`
	validScene := json.RawMessage(`{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[{"id":"1","type":"rect"},{"id":"2","type":"text"}]}`)

	wb1, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:        "System / Flow",
		FolderID:     &arch.ID,
		SceneJSON:    validScene,
		ThumbnailSVG: validSVG,
		Pinned:       true,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard wb1: %v", err)
	}
	if wb1.ElementCount != 2 || !wb1.Pinned || wb1.IsEmbedded || wb1.FolderID == nil || *wb1.FolderID != arch.ID {
		t.Fatalf("unexpected wb1: %+v", wb1)
	}
	expectEvent("whiteboard", wb1.ID, "upsert")

	// Create an embedded whiteboard with default scene_json (no thumbnail).
	wbEmb, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:      "Inline Sketch",
		IsEmbedded: true,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard wbEmb: %v", err)
	}
	if wbEmb.ElementCount != 0 || !wbEmb.IsEmbedded || string(wbEmb.SceneJSON) != model.DefaultWhiteboardSceneJSON {
		t.Fatalf("unexpected wbEmb: %+v", wbEmb)
	}
	expectEvent("whiteboard", wbEmb.ID, "upsert")

	// Prefix lookup via GetWhiteboard
	gotPrefix, err := ops.GetWhiteboard(ctx, wb1.ID[:18])
	if err != nil || gotPrefix.ID != wb1.ID {
		t.Fatalf("GetWhiteboard prefix failed: wb=%+v err=%v", gotPrefix, err)
	}

	// Partial update: updating title without HasFolderID preserves FolderID.
	newTitle := "System Flow v2"
	upd1, err := ops.UpdateWhiteboard(ctx, wb1.ID, noteops.UpdateWhiteboardInput{
		Title: &newTitle,
	})
	if err != nil {
		t.Fatalf("UpdateWhiteboard title: %v", err)
	}
	if upd1.Title != newTitle || upd1.FolderID == nil || *upd1.FolderID != arch.ID {
		t.Fatalf("expected FolderID preserved on title-only patch, got %+v", upd1)
	}
	expectEvent("whiteboard", wb1.ID, "upsert")

	// Workspace snapshot returns both standalone & embedded active whiteboards.
	ws1, err := ops.GetWorkspace(ctx)
	if err != nil || len(ws1.Whiteboards) != 2 {
		t.Fatalf("expected 2 whiteboards in workspace, got %+v err=%v", ws1.Whiteboards, err)
	}

	// Soft-deleting folder Arch reparents active wb1 to parent Work (matching notes strategy).
	if _, err := ops.DeleteFolder(ctx, arch.ID, false); err != nil {
		t.Fatalf("DeleteFolder Arch soft: %v", err)
	}
	afterSoftFolderDel, err := ops.GetWhiteboard(ctx, wb1.ID)
	if err != nil || afterSoftFolderDel.FolderID == nil || *afterSoftFolderDel.FolderID != work.ID {
		t.Fatalf("expected wb1 reparented to Work (%s) on soft folder delete, got %+v err=%v", work.ID, afterSoftFolderDel, err)
	}
	// Attempting to assign a whiteboard to the soft-deleted Arch folder must fail.
	if _, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:    "Into Deleted Folder",
		FolderID: &arch.ID,
	}); !errors.Is(err, noteops.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for soft-deleted folder_id, got %v", err)
	}

	// Permanently deleting Work clears wb1.FolderID to nil.
	if _, err := ops.DeleteFolder(ctx, work.ID, true); err != nil {
		t.Fatalf("DeleteFolder Work permanent: %v", err)
	}
	afterPermFolderDel, err := ops.GetWhiteboard(ctx, wb1.ID)
	if err != nil || afterPermFolderDel.FolderID != nil {
		t.Fatalf("expected wb1.FolderID cleared to nil after permanent folder delete, got %+v err=%v", afterPermFolderDel, err)
	}

	// Explicitly setting folder then clearing via HasFolderID=true, FolderID=nil
	fNew, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Boards"})
	if err != nil {
		t.Fatalf("CreateFolder Boards: %v", err)
	}
	updMoved, err := ops.UpdateWhiteboard(ctx, wb1.ID, noteops.UpdateWhiteboardInput{
		FolderID:    &fNew.ID,
		HasFolderID: true,
	})
	if err != nil || updMoved.FolderID == nil || *updMoved.FolderID != fNew.ID {
		t.Fatalf("expected wb1 moved to Boards, got %+v err=%v", updMoved, err)
	}
	updRoot, err := ops.UpdateWhiteboard(ctx, wb1.ID, noteops.UpdateWhiteboardInput{
		FolderID:    nil,
		HasFolderID: true,
	})
	if err != nil || updRoot.FolderID != nil {
		t.Fatalf("expected wb1 cleared to root via HasFolderID=true, got %+v err=%v", updRoot, err)
	}

	// Soft-delete wbEmb -> excluded from ListWhiteboards(false,true), GetWorkspace, and ExportWorkspaceZip.
	deletedEmb, err := ops.DeleteWhiteboard(ctx, wbEmb.ID, false)
	if err != nil || deletedEmb.DeletedAt == nil {
		t.Fatalf("DeleteWhiteboard soft: wb=%+v err=%v", deletedEmb, err)
	}
	expectEvent("whiteboard", wbEmb.ID, "delete")

	listActive, err := ops.ListWhiteboards(ctx, false, true)
	if err != nil || len(listActive) != 1 || listActive[0].ID != wb1.ID {
		t.Fatalf("expected 1 active whiteboard, got %+v err=%v", listActive, err)
	}

	// ExportWorkspaceZip exports active wb1 (.mote-board.json + .svg) and skips soft-deleted wbEmb.
	var zipBuf bytes.Buffer
	if err := ops.ExportWorkspaceZip(ctx, blobSvc, &zipBuf, false); err != nil {
		t.Fatalf("ExportWorkspaceZip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	var jsonEntry, svgEntry string
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "_whiteboards/") && strings.HasSuffix(f.Name, ".mote-board.json") {
			jsonEntry = f.Name
		}
		if strings.HasPrefix(f.Name, "_whiteboards/") && strings.HasSuffix(f.Name, ".svg") {
			svgEntry = f.Name
		}
		if strings.Contains(f.Name, "Inline Sketch") {
			t.Fatalf("soft-deleted whiteboard must not appear in ExportWorkspaceZip: %s", f.Name)
		}
	}
	if jsonEntry == "" || svgEntry == "" {
		t.Fatalf("expected both .mote-board.json and .svg in _whiteboards/, got json=%q svg=%q", jsonEntry, svgEntry)
	}
	if strings.TrimSuffix(jsonEntry, ".mote-board.json") != strings.TrimSuffix(svgEntry, ".svg") {
		t.Fatalf("expected matching basenames, got json=%q svg=%q", jsonEntry, svgEntry)
	}

	// Restore wbEmb -> SSE upsert & visible again.
	restoredEmb, err := ops.RestoreWhiteboard(ctx, wbEmb.ID)
	if err != nil || restoredEmb.DeletedAt != nil {
		t.Fatalf("RestoreWhiteboard: wb=%+v err=%v", restoredEmb, err)
	}
	expectEvent("whiteboard", wbEmb.ID, "upsert")

	// Permanent delete wbEmb -> SSE delete & ErrNotFound.
	if _, err := ops.DeleteWhiteboard(ctx, wbEmb.ID, true); err != nil {
		t.Fatalf("DeleteWhiteboard permanent: %v", err)
	}
	expectEvent("whiteboard", wbEmb.ID, "delete")
	if _, err := ops.GetWhiteboard(ctx, wbEmb.ID); !errors.Is(err, noteops.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after permanent delete, got %v", err)
	}
}

func TestWhiteboardAttachDetachAndAttachedNoteIDs(t *testing.T) {
	ctx := context.Background()
	ops, _, broker := setupNoteOps(t)

	eventsCh, unsub := broker.Subscribe()
	defer unsub()

	folder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Work/Arch"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	n1, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Storage Engine",
		Content: "SQLite WAL dual pool design.",
		Folder:  folder.Path,
	})
	if err != nil {
		t.Fatalf("CreateNote n1: %v", err)
	}
	n2, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Sync Protocol",
		Content: "REST and SSE updates.",
	})
	if err != nil {
		t.Fatalf("CreateNote n2: %v", err)
	}

	// Empty whiteboard must have non-nil empty AttachedNoteIDs
	wb, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Architecture Map"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	if wb.AttachedNoteIDs == nil || len(wb.AttachedNoteIDs) != 0 {
		t.Fatalf("expected empty non-nil AttachedNoteIDs, got %#v", wb.AttachedNoteIDs)
	}

	// Drain prior events
	for len(eventsCh) > 0 {
		<-eventsCh
	}

	// Attach n1 (compact default, auto placement)
	wb, err = ops.AttachNoteToWhiteboard(ctx, wb.ID[:18], noteops.AttachNoteToWhiteboardInput{
		NoteID: n1.ID[:18],
	})
	if err != nil {
		t.Fatalf("AttachNoteToWhiteboard n1: %v", err)
	}
	if wb.ElementCount != 1 || !reflect.DeepEqual(wb.AttachedNoteIDs, []string{n1.ID}) {
		t.Fatalf("unexpected wb after n1 attach: count=%d attached=%v", wb.ElementCount, wb.AttachedNoteIDs)
	}

	select {
	case evt := <-eventsCh:
		if evt.Entity != "whiteboard" || evt.ID != wb.ID || evt.Action != "upsert" {
			t.Fatalf("unexpected SSE event: %+v", evt)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for whiteboard attach SSE event")
	}

	// Idempotent re-attach of n1 with expanded mode updates card in place (no duplicate element)
	wb, err = ops.AttachNoteToWhiteboard(ctx, wb.ID, noteops.AttachNoteToWhiteboardInput{
		NoteID:      n1.ID,
		DisplayMode: "expanded",
	})
	if err != nil {
		t.Fatalf("re-attach n1 expanded: %v", err)
	}
	if wb.ElementCount != 1 || !reflect.DeepEqual(wb.AttachedNoteIDs, []string{n1.ID}) {
		t.Fatalf("expected idempotent re-attach to keep 1 element, got count=%d attached=%v", wb.ElementCount, wb.AttachedNoteIDs)
	}

	// Attach n2 with auto placement -> must not overlap n1
	wb, err = ops.AttachNoteToWhiteboard(ctx, wb.ID, noteops.AttachNoteToWhiteboardInput{
		NoteID: n2.ID,
	})
	if err != nil {
		t.Fatalf("AttachNoteToWhiteboard n2: %v", err)
	}
	if wb.ElementCount != 2 || !reflect.DeepEqual(wb.AttachedNoteIDs, []string{n1.ID, n2.ID}) {
		t.Fatalf("expected 2 attached notes in order, got count=%d attached=%v", wb.ElementCount, wb.AttachedNoteIDs)
	}

	// Verify exact NoteCardElement fields and non-overlapping coordinates
	var scene struct {
		Elements []struct {
			ID          string  `json:"id"`
			Type        string  `json:"type"`
			X           float64 `json:"x"`
			Y           float64 `json:"y"`
			Width       float64 `json:"width"`
			Height      float64 `json:"height"`
			StrokeColor string  `json:"strokeColor"`
			FillColor   string  `json:"fillColor"`
			StrokeWidth float64 `json:"strokeWidth"`
			StrokeStyle string  `json:"strokeStyle"`
			Opacity     float64 `json:"opacity"`
			NoteID      string  `json:"noteId"`
			Title       string  `json:"title"`
			FolderPath  string  `json:"folderPath"`
			Excerpt     string  `json:"excerpt"`
			DisplayMode string  `json:"displayMode"`
		} `json:"elements"`
	}
	if err := json.Unmarshal(wb.SceneJSON, &scene); err != nil || len(scene.Elements) != 2 {
		t.Fatalf("decode scene_json: err=%v elems=%d", err, len(scene.Elements))
	}
	c1, c2 := scene.Elements[0], scene.Elements[1]
	if c1.Type != "noteCard" || c1.Width != 420 || c1.Height != 360 || c1.DisplayMode != "expanded" ||
		c1.StrokeColor != "ink" || c1.FillColor != "paper" || c1.StrokeWidth != 1 || c1.StrokeStyle != "solid" || c1.Opacity != 1 ||
		c1.Title != "Storage Engine" || c1.FolderPath != "Work/Arch" || c1.Excerpt == "" {
		t.Fatalf("unexpected noteCard 1 fields: %+v", c1)
	}
	if c2.Type != "noteCard" || c2.Width != 280 || c2.Height != 160 || c2.DisplayMode != "compact" || c2.NoteID != n2.ID {
		t.Fatalf("unexpected noteCard 2 fields: %+v", c2)
	}
	overlaps := c1.X < c2.X+c2.Width && c1.X+c1.Width > c2.X && c1.Y < c2.Y+c2.Height && c1.Y+c1.Height > c2.Y
	if overlaps {
		t.Fatalf("expected auto-placed cards not to overlap: c1=%+v c2=%+v", c1, c2)
	}

	// Verify ListWhiteboards, GetWhiteboard, and GetWorkspace all carry deduplicated attached_note_ids
	listRes, err := ops.ListWhiteboards(ctx, false, false)
	if err != nil || len(listRes) != 1 || !reflect.DeepEqual(listRes[0].AttachedNoteIDs, []string{n1.ID, n2.ID}) {
		t.Fatalf("ListWhiteboards attached_note_ids mismatch: %+v err=%v", listRes, err)
	}
	wsRes, err := ops.GetWorkspace(ctx)
	if err != nil || len(wsRes.Whiteboards) != 1 || !reflect.DeepEqual(wsRes.Whiteboards[0].AttachedNoteIDs, []string{n1.ID, n2.ID}) {
		t.Fatalf("GetWorkspace whiteboards attached_note_ids mismatch: %+v err=%v", wsRes.Whiteboards, err)
	}

	// UpdateWhiteboard with duplicate noteCards in scene_json deduplicates AttachedNoteIDs
	dupScene := json.RawMessage(`{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[{"id":"a","type":"noteCard","noteId":"` + n2.ID + `"},{"id":"b","type":"rect"},{"id":"c","type":"noteCard","noteId":"` + n1.ID + `"},{"id":"d","type":"noteCard","noteId":"` + n2.ID + `"}]}`)
	updWB, err := ops.UpdateWhiteboard(ctx, wb.ID, noteops.UpdateWhiteboardInput{SceneJSON: &dupScene})
	if err != nil {
		t.Fatalf("UpdateWhiteboard dupScene: %v", err)
	}
	if !reflect.DeepEqual(updWB.AttachedNoteIDs, []string{n2.ID, n1.ID}) {
		t.Fatalf("expected deduplicated order [%s %s], got %v", n2.ID, n1.ID, updWB.AttachedNoteIDs)
	}
	wsRes2, _ := ops.GetWorkspace(ctx)
	if !reflect.DeepEqual(wsRes2.Whiteboards[0].AttachedNoteIDs, []string{n2.ID, n1.ID}) {
		t.Fatalf("expected workspace summary deduplicated order [%s %s], got %v", n2.ID, n1.ID, wsRes2.Whiteboards[0].AttachedNoteIDs)
	}

	// Detach n2 removes both duplicate noteCards for n2
	detWB, err := ops.DetachNoteFromWhiteboard(ctx, wb.ID[:18], n2.ID[:18])
	if err != nil {
		t.Fatalf("DetachNoteFromWhiteboard: %v", err)
	}
	if detWB.ElementCount != 2 || !reflect.DeepEqual(detWB.AttachedNoteIDs, []string{n1.ID}) {
		t.Fatalf("expected n2 removed keeping rect+n1, got count=%d attached=%v", detWB.ElementCount, detWB.AttachedNoteIDs)
	}
}

func TestUpdateNoteMarkdownContentLinksAndAutoSnapshot(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	target, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Target Spec",
		Content: "## Section\n\nDetails.",
	})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}
	src, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Draft",
		Content: "Old draft body #old",
	})
	if err != nil {
		t.Fatalf("CreateNote src: %v", err)
	}

	newTitle := "Final Spec"
	newBody := "See [[Target Spec#Section]] for details #revised"
	updated, err := ops.UpdateNote(ctx, src.ID[:18], noteops.UpdateNoteInput{
		Title:   &newTitle,
		Content: &newBody,
	})
	if err != nil {
		t.Fatalf("UpdateNote content: %v", err)
	}
	if updated.Title != "Final Spec" || !strings.Contains(updated.PlainText, "Target Spec") {
		t.Fatalf("unexpected updated note: %+v", updated)
	}
	if len(updated.Outlinks) != 1 || updated.Outlinks[0].NoteID != target.ID || updated.Outlinks[0].Heading != "Section" {
		t.Fatalf("expected updated wikilink indexed, got %+v", updated.Outlinks)
	}
	revs, err := ops.ListNoteRevisions(ctx, src.ID)
	if err != nil || len(revs) != 1 || revs[0].Title != "Draft" {
		t.Fatalf("expected automatic revision snapshot of prior Draft state, got revs=%+v err=%v", revs, err)
	}
}

func TestExpandedCollectionPropertyTypesAndStatusDefaults(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	fixedTime := time.Date(2026, 11, 28, 9, 41, 0, 0, time.UTC)
	ops.SetNowFunc(func() time.Time { return fixedTime })

	col, err := ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "CRM & Tasks",
		Template: "blank",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID

	// 1. Create Status property with empty ConfigJSON -> auto-populates Not started / In progress / Done lifecycle options!
	statusProp, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Status",
		Type:       "status",
	})
	if err != nil {
		t.Fatalf("CreateProperty status: %v", err)
	}
	var statusCfg struct {
		Options []noteops.PropertyOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(statusProp.ConfigJSON), &statusCfg); err != nil {
		t.Fatalf("unmarshal status ConfigJSON (%s): %v", statusProp.ConfigJSON, err)
	}
	if len(statusCfg.Options) != 3 ||
		statusCfg.Options[0].Label != "Not started" || statusCfg.Options[0].Color != "slate" || statusCfg.Options[0].Group != "todo" ||
		statusCfg.Options[1].Label != "In progress" || statusCfg.Options[1].Color != "blue" || statusCfg.Options[1].Group != "in_progress" ||
		statusCfg.Options[2].Label != "Done" || statusCfg.Options[2].Color != "green" || statusCfg.Options[2].Group != "complete" {
		t.Fatalf("unexpected default status options: %+v", statusCfg.Options)
	}

	// 2. Create Multi-select, Email, Phone, Created time, and Last edited time properties (plus remaining Mote types).
	msProp, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Skills",
		Type:       "multi_select",
		ConfigJSON: json.RawMessage(`{"options":[{"id":"opt_go","label":"Go","color":"blue"},{"id":"opt_ui","label":"UI","color":"purple"},{"id":"opt_sql","label":"SQLite","color":"green"}]}`),
	})
	if err != nil {
		t.Fatalf("CreateProperty multi_select: %v", err)
	}
	emailProp, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Email",
		Type:       "email",
	})
	if err != nil {
		t.Fatalf("CreateProperty email: %v", err)
	}
	phoneProp, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Phone",
		Type:       "phone",
	})
	if err != nil {
		t.Fatalf("CreateProperty phone: %v", err)
	}
	createdProp, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Created time",
		Type:       "created_time",
	})
	if err != nil {
		t.Fatalf("CreateProperty created_time: %v", err)
	}
	updatedProp, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Last edited time",
		Type:       "updated_time",
	})
	if err != nil {
		t.Fatalf("CreateProperty updated_time: %v", err)
	}
	for _, extraType := range []string{"text", "number", "select", "date", "checkbox", "url"} {
		if _, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
			DatabaseID: &dbID,
			Name:       "Prop " + extraType,
			Type:       extraType,
		}); err != nil {
			t.Fatalf("CreateProperty %s: %v", extraType, err)
		}
	}

	// 3. Create record and set Status, Multi-select (canonical array), Email, and Phone values.
	rec, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Ada Lovelace",
		DatabaseID: &dbID,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	statusValJSON := `"opt_in_progress"`
	pvStatus, err := ops.SetNotePropertyValue(ctx, rec.ID, statusProp.ID, noteops.SetPropertyValueInput{
		ValueJSON: &statusValJSON,
	})
	if err != nil || pvStatus.ValueType != "status" || pvStatus.ValueJSON != `"opt_in_progress"` {
		t.Fatalf("SetNotePropertyValue status: pv=%+v err=%v", pvStatus, err)
	}

	msRaw := `["opt_go", "opt_ui", "opt_go"]`
	pvMS, err := ops.SetNotePropertyValue(ctx, rec.ID, msProp.ID, noteops.SetPropertyValueInput{
		ValueJSON: &msRaw,
	})
	if err != nil || pvMS.ValueType != "multi_select" || pvMS.ValueJSON != `["opt_go","opt_ui"]` {
		t.Fatalf("expected deduplicated canonical multi_select JSON array, got pv=%+v err=%v", pvMS, err)
	}

	emailJSON := `"ada@example.com"`
	if _, err := ops.SetNotePropertyValue(ctx, rec.ID, emailProp.ID, noteops.SetPropertyValueInput{
		ValueJSON: &emailJSON,
	}); err != nil {
		t.Fatalf("SetNotePropertyValue email: %v", err)
	}
	phoneJSON := `"+1 (555) 010-2026"`
	if _, err := ops.SetNotePropertyValue(ctx, rec.ID, phoneProp.ID, noteops.SetPropertyValueInput{
		ValueJSON: &phoneJSON,
	}); err != nil {
		t.Fatalf("SetNotePropertyValue phone: %v", err)
	}

	detail, err := ops.GetNote(ctx, rec.ID)
	if err != nil {
		t.Fatalf("GetNote: %v", err)
	}
	if detail.Properties["Status"] != "In progress" {
		t.Fatalf("expected Status resolved to 'In progress', got %#v", detail.Properties["Status"])
	}
	if !reflect.DeepEqual(detail.Properties["Skills"], []string{"Go", "UI"}) {
		t.Fatalf("expected Skills=['Go','UI'], got %#v", detail.Properties["Skills"])
	}
	if detail.Properties["Email"] != "ada@example.com" || detail.Properties["Phone"] != "+1 (555) 010-2026" {
		t.Fatalf("unexpected Email/Phone properties: %#v", detail.Properties)
	}

	_, md, err := ops.ExportNoteMarkdown(ctx, rec.ID)
	if err != nil {
		t.Fatalf("ExportNoteMarkdown: %v", err)
	}
	if !strings.Contains(md, "Status: In progress") || !strings.Contains(md, "Skills: [Go, UI]") {
		t.Fatalf("expected Status & Multi-select labels in exported frontmatter:\n%s", md)
	}
	_ = createdProp
	_ = updatedProp
}

func TestSearchFTSMultiTermFolderTagAndSnippetWindow(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	folder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Engineering"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	longPrefix := strings.Repeat("alpha beta gamma delta ", 1200) // ~27 KiB > 16 KiB chunk boundary
	longSuffix := strings.Repeat(" omega psi chi phi", 50)
	n1, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Storage Spec",
		Content:  longPrefix + "  sqlite\n\ttrigram   acceleration  " + longSuffix,
		FolderID: &folder.ID,
		Tags:     []string{"backend", "数据库"},
	})
	if err != nil {
		t.Fatalf("CreateNote n1: %v", err)
	}
	n2, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "前端笔记",
		Content: "系统架构设计与全文检索测试",
		Tags:    []string{"frontend"},
	})
	if err != nil {
		t.Fatalf("CreateNote n2: %v", err)
	}

	// Folder + body multi-term query (where "engineering" is only in folder path).
	res, err := ops.SearchNotes(ctx, noteops.SearchNotesInput{Query: "engineering trigram"})
	if err != nil || res.Total != 1 || res.Notes[0].ID != n1.ID {
		t.Fatalf("expected n1 for folder+body search, got %+v err=%v", res, err)
	}

	// Tag-only query ("backend" not in title or plain_text).
	res, err = ops.SearchNotes(ctx, noteops.SearchNotesInput{Query: "backend"})
	if err != nil || res.Total != 1 || res.Notes[0].ID != n1.ID {
		t.Fatalf("expected n1 for tag-only search, got %+v err=%v", res, err)
	}

	// Tag + folder query (both terms only in metadata).
	res, err = ops.SearchNotes(ctx, noteops.SearchNotesInput{Query: "engineering backend"})
	if err != nil || res.Total != 1 || res.Notes[0].ID != n1.ID {
		t.Fatalf("expected n1 for folder+tag search, got %+v err=%v", res, err)
	}

	// CJK 2-char and 4-char queries.
	res, err = ops.SearchNotes(ctx, noteops.SearchNotesInput{Query: "架构"})
	if err != nil || res.Total != 1 || res.Notes[0].ID != n2.ID {
		t.Fatalf("expected n2 for CJK 2-char search, got %+v err=%v", res, err)
	}
	res, err = ops.SearchNotes(ctx, noteops.SearchNotesInput{Query: "全文检索"})
	if err != nil || res.Total != 1 || res.Notes[0].ID != n2.ID {
		t.Fatalf("expected n2 for CJK 4-char search, got %+v err=%v", res, err)
	}

	// Bounded snippet window across >16 KiB boundary collapses whitespace and adds ellipses.
	detailed, err := ops.SearchDetailed(ctx, "trigram", 10)
	if err != nil || len(detailed.Results) != 1 {
		t.Fatalf("SearchDetailed: %+v err=%v", detailed, err)
	}
	snip := detailed.Results[0].Snippet
	if !strings.HasPrefix(snip, "…") || !strings.HasSuffix(snip, "…") {
		t.Fatalf("expected bounded snippet with ellipses, got %q", snip)
	}
	if !strings.Contains(snip, "sqlite trigram acceleration") {
		t.Fatalf("expected collapsed whitespace around match, got %q", snip)
	}
	if len([]rune(snip)) > 142 { // 40 before + 100 after + 2 ellipses
		t.Fatalf("snippet too long (%d runes): %q", len([]rune(snip)), snip)
	}

	// UpdateNote with SkipMarkdown omits Markdown without altering persistence; default populates Markdown.
	newBody := "Updated body content"
	updSkip, err := ops.UpdateNote(ctx, n2.ID, noteops.UpdateNoteInput{
		Content:      &newBody,
		SkipMarkdown: true,
	})
	if err != nil {
		t.Fatalf("UpdateNote SkipMarkdown: %v", err)
	}
	if updSkip.Markdown != "" || updSkip.PlainText != "Updated body content" {
		t.Fatalf("unexpected SkipMarkdown result: md=%q plain=%q", updSkip.Markdown, updSkip.PlainText)
	}
	fetched, err := ops.GetNote(ctx, n2.ID)
	if err != nil || !strings.Contains(fetched.Markdown, "Updated body content") {
		t.Fatalf("expected persisted body via GetNote, got %+v err=%v", fetched, err)
	}
}

func TestGetWorkspacePreservesDeletedHiddenWhiteboardFolderID(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	hiddenFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{
		Name:   "Secret Vault",
		Hidden: true,
	})
	if err != nil {
		t.Fatalf("CreateFolder hidden: %v", err)
	}
	wbTrashed, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:    "Secret Trashed Board",
		FolderID: &hiddenFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard trashed: %v", err)
	}
	wbActive, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:    "Surviving Board",
		FolderID: &hiddenFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard active: %v", err)
	}

	// Soft-delete wbTrashed first, then soft-delete its parent hidden folder.
	if _, err := ops.DeleteWhiteboard(ctx, wbTrashed.ID, false); err != nil {
		t.Fatalf("DeleteWhiteboard: %v", err)
	}
	if _, err := ops.DeleteFolder(ctx, hiddenFolder.ID, false); err != nil {
		t.Fatalf("DeleteFolder: %v", err)
	}

	ws, err := ops.GetWorkspace(ctx)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	listed, err := ops.ListWhiteboardsWithVisibility(ctx, true, true, noteops.VisibilityAll)
	if err != nil {
		t.Fatalf("ListWhiteboardsWithVisibility: %v", err)
	}

	var listedTrashed *model.WhiteboardSummary
	for i := range listed {
		if listed[i].ID == wbTrashed.ID {
			listedTrashed = &listed[i]
			break
		}
	}
	if listedTrashed == nil || listedTrashed.FolderID == nil || *listedTrashed.FolderID != hiddenFolder.ID {
		t.Fatalf("expected ListWhiteboardsWithVisibility to preserve raw hidden FolderID=%s, got %+v", hiddenFolder.ID, listedTrashed)
	}

	var wsTrashed *model.WhiteboardSummary
	for i := range ws.DeletedWhiteboards {
		if ws.DeletedWhiteboards[i].ID == wbTrashed.ID {
			wsTrashed = &ws.DeletedWhiteboards[i]
			break
		}
	}
	if wsTrashed == nil {
		t.Fatalf("expected %s in ws.DeletedWhiteboards, got %+v", wbTrashed.ID, ws.DeletedWhiteboards)
	}
	if wsTrashed.FolderID == nil || *wsTrashed.FolderID != hiddenFolder.ID {
		t.Fatalf("expected GetWorkspace DeletedWhiteboards to preserve raw hidden FolderID=%s (matching ListWhiteboardsWithVisibility), got %v",
			hiddenFolder.ID, wsTrashed.FolderID)
	}

	// Active whiteboard whose parent folder was deleted should still have its resolved FolderID (nil at root).
	for _, wb := range ws.Whiteboards {
		if wb.ID == wbActive.ID && wb.FolderID != nil {
			t.Fatalf("expected active whiteboard FolderID resolved to nil after folder delete, got %q", *wb.FolderID)
		}
	}
}

func TestUpsertCollectionRecordsUpdatesInMemoryNotesSliceForWikilinks(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	col, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name: "Specs",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	keyProp, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &col.ID,
		Name:       "ExtKey",
		Type:       "text",
	})
	if err != nil {
		t.Fatalf("CreateProperty: %v", err)
	}
	orig, err := ops.CreateCollectionRecord(ctx, col.ID, noteops.CreateCollectionRecordInput{
		Title:      "Old Spec Title",
		Properties: map[string]any{keyProp.Name: "SPEC-1"},
	})
	if err != nil {
		t.Fatalf("CreateCollectionRecord: %v", err)
	}

	// In ONE UpsertCollectionRecords batch:
	//   1. Rename SPEC-1 from "Old Spec Title" -> "Renamed Spec Title"
	//   2. Create SPEC-2 linking via wikilink [[Renamed Spec Title]]
	// Before the noteIdxByID fix, ws.notes retained "Old Spec Title" so SPEC-2's wikilink stayed unresolved during the batch!
	linkBody := "See [[Renamed Spec Title]] for details."
	res, err := ops.UpsertCollectionRecords(ctx, col.ID, noteops.UpsertCollectionRecordsInput{
		MatchBy:       "property",
		MatchProperty: keyProp.Name,
		Records: []noteops.UpsertCollectionRecordItem{
			{
				Title:      "Renamed Spec Title",
				Properties: map[string]any{keyProp.Name: "SPEC-1"},
			},
			{
				Title:      "Consumer Spec",
				Content:    &linkBody,
				Properties: map[string]any{keyProp.Name: "SPEC-2"},
			},
		},
	})
	if err != nil {
		t.Fatalf("UpsertCollectionRecords: %v", err)
	}
	if len(res.Records) != 2 {
		t.Fatalf("expected 2 results, got %d", len(res.Records))
	}
	consumerID := res.Records[1].Record.ID
	detail, err := ops.GetNote(ctx, consumerID)
	if err != nil {
		t.Fatalf("GetNote consumer: %v", err)
	}
	if len(detail.Outlinks) != 1 || !detail.Outlinks[0].Exists || detail.Outlinks[0].NoteID != orig.ID {
		t.Fatalf("expected [[Renamed Spec Title]] to resolve to %s, got outlinks=%+v", orig.ID, detail.Outlinks)
	}
}

func TestSearchScoredUncataloguedRawTagID(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()
	ops := noteops.NewService(store, events.NewBroker())

	now := time.Now().UnixMilli()
	nTagged, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Weekly Meeting",
		Content: "Discuss roadmap milestones",
	})
	if err != nil {
		t.Fatalf("CreateNote nTagged: %v", err)
	}
	nPlain, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Weekly Meeting",
		Content: "Unrelated meeting mentioning nothing",
	})
	if err != nil {
		t.Fatalf("CreateNote nPlain: %v", err)
	}
	nBodyOnly, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Weekly Meeting",
		Content: "Mentions proj-alpha only in body text",
	})
	if err != nil {
		t.Fatalf("CreateNote nBodyOnly: %v", err)
	}
	nEmptyLabel, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Empty Label Host",
		Content: "Plain notes",
	})
	if err != nil {
		t.Fatalf("CreateNote nEmptyLabel: %v", err)
	}

	// Register an empty-label tag option "raw-empty-opt", leave "proj-alpha" completely uncatalogued.
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		def, err := tx.GetPropertyDef(ctx, model.SysPropTagsID)
		if err != nil {
			return err
		}
		def.ConfigJSON = `{"options":{"raw-empty-opt":{"id":"raw-empty-opt","label":"","color":"blue"}}}`
		def.UpdatedAt = now + 10
		if err := tx.UpsertPropertyDef(ctx, *def); err != nil {
			return err
		}
		if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID:     nTagged.ID,
			PropertyID: model.SysPropTagsID,
			ValueType:  "multi_select",
			ValueJSON:  `["proj-alpha"]`,
			UpdatedAt:  now + 10,
		}); err != nil {
			return err
		}
		return tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID:     nEmptyLabel.ID,
			PropertyID: model.SysPropTagsID,
			ValueType:  "multi_select",
			ValueJSON:  `["raw-empty-opt"]`,
			UpdatedAt:  now + 10,
		})
	}); err != nil {
		t.Fatalf("seed raw tag values: %v", err)
	}

	// 1. Single-term search on uncatalogued raw tag ID "proj-alpha" finds both tag match (+6) and body match (+3), ranked tag-first.
	single, err := ops.SearchNotes(ctx, noteops.SearchNotesInput{Query: "proj-alpha"})
	if err != nil {
		t.Fatalf("SearchNotes single raw tag: %v", err)
	}
	if single.Total != 2 || single.Notes[0].ID != nTagged.ID || single.Notes[1].ID != nBodyOnly.ID {
		t.Fatalf("expected [nTagged, nBodyOnly], got %+v", single.Notes)
	}

	// 2. Multi-term search "meeting proj-alpha" hits selective fast path (mandatoryTerms=["meeting"])
	//    and scores uncatalogued tag (+6) above body-only (+3), excluding nPlain.
	multi, err := ops.SearchNotes(ctx, noteops.SearchNotesInput{Query: "meeting proj-alpha"})
	if err != nil {
		t.Fatalf("SearchNotes multi raw tag: %v", err)
	}
	if multi.Total != 2 || multi.Notes[0].ID != nTagged.ID || multi.Notes[1].ID != nBodyOnly.ID {
		t.Fatalf("expected [nTagged, nBodyOnly] ranked tag(+6) > body(+3), got %+v (nPlain=%s)", multi.Notes, nPlain.ID)
	}

	// 3. Empty-label catalogued tag option still matches by its raw ID.
	emptyRes, err := ops.SearchNotes(ctx, noteops.SearchNotesInput{Query: "raw-empty-opt"})
	if err != nil {
		t.Fatalf("SearchNotes empty-label tag id: %v", err)
	}
	if emptyRes.Total != 1 || emptyRes.Notes[0].ID != nEmptyLabel.ID {
		t.Fatalf("expected [nEmptyLabel], got %+v", emptyRes.Notes)
	}
}

type backlinkCountingStore struct {
	*db.SQLStore
	listBacklinksCalls int
}

func (b *backlinkCountingStore) ListBacklinks(ctx context.Context, targetNoteID string) ([]model.NoteLink, error) {
	b.listBacklinksCalls++
	return b.SQLStore.ListBacklinks(ctx, targetNoteID)
}

func TestGetNoteReusesSingleNoteContextBacklinks(t *testing.T) {
	ctx := context.Background()
	rawStore, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "snc_bl.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer rawStore.Close()
	wrapped := &backlinkCountingStore{SQLStore: rawStore}
	ops := noteops.NewService(wrapped, events.NewBroker())

	target, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Target Note",
		Content: "Plain note with no outgoing wikilinks",
	})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}
	src, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Source Note",
		Content: "Points to [[Target Note]]",
	})
	if err != nil {
		t.Fatalf("CreateNote src: %v", err)
	}

	wrapped.listBacklinksCalls = 0
	detail, err := ops.GetNote(ctx, target.ID)
	if err != nil {
		t.Fatalf("GetNote target: %v", err)
	}
	if len(detail.Backlinks) != 1 || detail.Backlinks[0].NoteID != src.ID {
		t.Fatalf("expected backlink from %s, got %+v", src.ID, detail.Backlinks)
	}
	if wrapped.listBacklinksCalls != 0 {
		t.Fatalf("expected GetNote fast path to reuse snc.Backlinks with 0 extra ListBacklinks calls, got %d", wrapped.listBacklinksCalls)
	}
}

func TestUpdateNoteCommentsChangedFlag(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	docWithBlock := json.RawMessage(`{"content":[{"attrs":{"id":"blk-1"},"content":[{"text":"Alpha block","type":"text"}],"type":"paragraph"},{"attrs":{"id":"blk-2"},"content":[{"text":"Keep me","type":"text"}],"type":"paragraph"}],"type":"doc"}`)
	docWithoutBlock := json.RawMessage(`{"content":[{"attrs":{"id":"blk-2"},"content":[{"text":"Keep me","type":"text"}],"type":"paragraph"}],"type":"doc"}`)
	docEditedOther := json.RawMessage(`{"content":[{"attrs":{"id":"blk-1"},"content":[{"text":"Alpha block","type":"text"}],"type":"paragraph"},{"attrs":{"id":"blk-2"},"content":[{"text":"Keep me edited","type":"text"}],"type":"paragraph"}],"type":"doc"}`)

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Comment Flag Note",
		ContentJSON: docWithBlock,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID:  note.ID,
		Scope:   model.CommentScopeBlock,
		BlockID: "blk-1",
		Body:    "Block note comment",
	}); err != nil {
		t.Fatalf("CreateCommentThread block: %v", err)
	}

	// Unrelated edit does not change comments.
	d1, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{ContentJSON: &docEditedOther})
	if err != nil {
		t.Fatalf("UpdateNote unrelated: %v", err)
	}
	if d1.CommentsChanged {
		t.Fatal("expected CommentsChanged=false for unrelated edit")
	}

	// Deleting blk-1 soft-deletes block comment -> CommentsChanged=true.
	d2, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{ContentJSON: &docWithoutBlock})
	if err != nil {
		t.Fatalf("UpdateNote delete block: %v", err)
	}
	if !d2.CommentsChanged {
		t.Fatal("expected CommentsChanged=true when deleting commented block")
	}

	// Restoring blk-1 (undo) revives block comment (even with NO "comment" mark in ContentJSON) -> CommentsChanged=true.
	d3, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{ContentJSON: &docWithBlock})
	if err != nil {
		t.Fatalf("UpdateNote revive block: %v", err)
	}
	if !d3.CommentsChanged {
		t.Fatal("expected CommentsChanged=true when reviving block comment via undo")
	}
}

func TestShortIDExactLengthCollisionAndUnicodeCommentIDs(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()
	ops := noteops.NewService(store, events.NewBroker())

	now := time.Now().UnixMilli()
	plainDoc := json.RawMessage(`{"content":[{"type":"paragraph"}],"type":"doc"}`)
	// Seed exact 8-char ID alongside a longer ID sharing that exact 8-char prefix (plus >=4 notes to trigger prefix index).
	ids := []string{"12345678", "12345678-aaaa-bbbb", "abcdefgh-1111", "abcdefgh-2222", "zzzzzzzz-3333"}
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		for _, id := range ids {
			if err := tx.UpsertNote(ctx, model.Note{
				ID: id, Title: id, ContentJSON: plainDoc, CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				return err
			}
		}
		// Seed 5 comment threads including an ID containing Kelvin sign U+212A (3 bytes upper, 1 byte lower 'k')
		// so len(id) > 8 while len(strings.ToLower(id)) <= 8 to ensure enrichCommentShortIDs never panics.
		for _, tid := range []string{"\u212A\u212Aab1", "th-id-0001-aaaa", "th-id-0002-bbbb", "th-id-0003-cccc", "th-id-0004-dddd"} {
			if err := tx.UpsertCommentThread(ctx, model.CommentThread{
				ID: tid, NoteID: "zzzzzzzz-3333", Scope: model.CommentScopePage, CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed ids: %v", err)
	}

	listed, err := ops.ListNotes(ctx, noteops.ListNotesInput{Scope: "all"})
	if err != nil {
		t.Fatalf("ListNotes: %v", err)
	}
	shortByID := make(map[string]string, len(listed.Notes))
	for _, n := range listed.Notes {
		shortByID[n.ID] = n.ShortID
	}
	if shortByID["12345678-aaaa-bbbb"] == "12345678" {
		t.Fatalf("expected 12345678-aaaa-bbbb not to collide with exact 8-char ID 12345678, got short_id=%q", shortByID["12345678-aaaa-bbbb"])
	}

	// Must not panic on Kelvin sign shrinking strings.ToLower byte length.
	threads, err := ops.ListComments(ctx, "zzzzzzzz-3333", "")
	if err != nil || len(threads) != 5 {
		t.Fatalf("ListComments: len=%d err=%v", len(threads), err)
	}
}

func setupNoteOpsWithStore(t *testing.T) (*noteops.Service, *db.SQLStore, *events.Broker) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.EnsureBuiltinTagsProperty(ctx, time.Now().UnixMilli()); err != nil {
		t.Fatalf("EnsureBuiltinTagsProperty: %v", err)
	}
	broker := events.NewBroker()
	return noteops.NewService(store, broker), store, broker
}

func TestWorkspacePrefsServiceAndSnapshot(t *testing.T) {
	ctx := context.Background()
	ops, store, broker := setupNoteOpsWithStore(t)
	if err := store.EnableSyncCapture(ctx, "dev_test"); err != nil {
		t.Fatalf("EnableSyncCapture: %v", err)
	}

	evCh, unsub := broker.Subscribe()
	defer unsub()

	changed, err := ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyHomeViewMode, ValueJSON: `"cards"`},
		{Key: model.PrefKeyLastCodeLanguage, ValueJSON: `"go"`},
	}, []string{"missing_key"})
	if err != nil || !changed {
		t.Fatalf("ApplyWorkspacePrefChanges initial: changed=%v err=%v", changed, err)
	}
	select {
	case ev := <-evCh:
		if ev.Entity != "workspace" || ev.ID != "prefs" || ev.Action != "upsert" {
			t.Fatalf("unexpected SSE event: %+v", ev)
		}
	default:
		t.Fatal("expected workspace/prefs upsert SSE event on change")
	}

	// Re-applying identical values must return changed=false and publish no SSE event.
	changed, err = ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyHomeViewMode, ValueJSON: `"cards"`},
	}, []string{"missing_key"})
	if err != nil || changed {
		t.Fatalf("ApplyWorkspacePrefChanges no-op: changed=%v err=%v", changed, err)
	}
	select {
	case ev := <-evCh:
		t.Fatalf("expected no SSE event on idempotent pref write, got %+v", ev)
	default:
	}

	prefs, err := ops.ListWorkspacePrefs(ctx)
	if err != nil || len(prefs) != 2 || prefs[model.PrefKeyHomeViewMode].ValueJSON != `"cards"` || prefs[model.PrefKeyLastCodeLanguage].ValueJSON != `"go"` {
		t.Fatalf("unexpected ListWorkspacePrefs: %+v err=%v", prefs, err)
	}

	snap, err := ops.GetWorkspace(ctx)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	if len(snap.WorkspacePrefs) != 2 || snap.WorkspacePrefs[model.PrefKeyHomeViewMode].ValueJSON != `"cards"` {
		t.Fatalf("expected WorkspacePrefs populated in GetWorkspace, got %+v", snap.WorkspacePrefs)
	}
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal(snap): %v", err)
	}
	if strings.Contains(string(rawJSON), "workspace_prefs") || strings.Contains(string(rawJSON), "WorkspacePrefs") {
		t.Fatalf("expected WorkspacePrefs omitted from HTTP JSON schema: %s", string(rawJSON))
	}
}

func TestResolveAllPendingLinksAndUpdatedAtBump(t *testing.T) {
	ctx := context.Background()
	ops, store, broker := setupNoteOpsWithStore(t)

	fixedTime := time.UnixMilli(1700000010000)
	ops.SetNowFunc(func() time.Time { return fixedTime })

	// No unresolved links yet -> fast O(1) no-op.
	if n, err := ops.ResolveAllPendingLinks(ctx); err != nil || n != 0 {
		t.Fatalf("expected (0, nil) when no unresolved links exist, got (%d, %v)", n, err)
	}

	src, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Offline Source",
		Content: "See [[Remote Arrived Target]] for details.",
	})
	if err != nil {
		t.Fatalf("CreateNote src: %v", err)
	}
	initialUpdatedAt := src.UpdatedAt

	// Simulate remote sync delivering the target note via WithSyncReplayTx (without calling CreateNote).
	targetID := model.NewUUIDv7()
	if err := store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:          targetID,
			Title:       "Remote Arrived Target",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Synced"}]}]}`),
			PlainText:   "Synced",
			CreatedAt:   initialUpdatedAt,
			UpdatedAt:   initialUpdatedAt,
		})
	}); err != nil {
		t.Fatalf("replay remote target note: %v", err)
	}

	evCh, unsub := broker.Subscribe()
	defer unsub()

	// Even when wall clock stays identical to src.UpdatedAt, UpdatedAt must bump by at least +1.
	resolved, err := ops.ResolveAllPendingLinks(ctx)
	if err != nil || resolved != 1 {
		t.Fatalf("ResolveAllPendingLinks = (%d, %v), want (1, nil)", resolved, err)
	}

	reloaded, err := ops.GetNote(ctx, src.ID)
	if err != nil {
		t.Fatalf("GetNote src: %v", err)
	}
	if !strings.Contains(string(reloaded.ContentJSON), `"targetId":"`+targetID+`"`) {
		t.Fatalf("expected targetId=%s resolved in content_json: %s", targetID, string(reloaded.ContentJSON))
	}
	if reloaded.UpdatedAt <= initialUpdatedAt {
		t.Fatalf("expected UpdatedAt strictly bumped (> %d), got %d", initialUpdatedAt, reloaded.UpdatedAt)
	}
	if len(reloaded.Outlinks) != 1 || !reloaded.Outlinks[0].Exists || reloaded.Outlinks[0].NoteID != targetID {
		t.Fatalf("expected resolved outlink to %s, got %+v", targetID, reloaded.Outlinks)
	}
	select {
	case ev := <-evCh:
		if ev.Entity != "note" || ev.ID != src.ID || ev.Action != "upsert" {
			t.Fatalf("unexpected SSE event: %+v", ev)
		}
	default:
		t.Fatal("expected SSE upsert event for resolved source note")
	}

	hasAny, err := store.HasUnresolvedNoteLinks(ctx)
	if err != nil || hasAny {
		t.Fatalf("expected HasUnresolvedNoteLinks=false after resolution, got (%v, %v)", hasAny, err)
	}
	if again, err := ops.ResolveAllPendingLinks(ctx); err != nil || again != 0 {
		t.Fatalf("expected second ResolveAllPendingLinks=(0, nil), got (%d, %v)", again, err)
	}
}

func TestDeleteDatabaseByIDPermanentCascade(t *testing.T) {
	ctx := context.Background()
	ops, store, _ := setupNoteOpsWithStore(t)

	col, err := ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Cascade DB",
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	rec, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Task 1",
		DatabaseID: &col.ID,
		Content:    "body",
		Tags:       []string{"urgent"},
	})
	if err != nil {
		t.Fatalf("CreateNote record: %v", err)
	}
	if _, err := ops.CreateCollectionTemplate(ctx, col.ID, noteops.CreateCollectionTemplateInput{
		Name: "Default Task",
	}); err != nil {
		t.Fatalf("CreateCollectionTemplate: %v", err)
	}

	deleted, err := ops.DeleteDatabaseByID(ctx, col.ID, true)
	if err != nil || deleted == nil || deleted.ID != col.ID {
		t.Fatalf("DeleteDatabaseByID permanent: (%+v, %v)", deleted, err)
	}

	if got, _ := store.GetDatabase(ctx, col.ID); got != nil {
		t.Fatalf("expected database deleted, got %+v", got)
	}
	if got, _ := store.GetNote(ctx, rec.ID); got != nil {
		t.Fatalf("expected child record deleted, got %+v", got)
	}
	if pvs, _ := store.ListNotePropertyValuesByNote(ctx, rec.ID); len(pvs) != 0 {
		t.Fatalf("expected child record prop values deleted, got %+v", pvs)
	}
	views, _ := store.ListViews(ctx)
	for _, v := range views {
		if v.DatabaseID != nil && *v.DatabaseID == col.ID {
			t.Fatalf("orphaned view remained after permanent delete: %+v", v)
		}
	}
	props, _ := store.ListPropertyDefs(ctx)
	for _, p := range props {
		if p.DatabaseID != nil && *p.DatabaseID == col.ID {
			t.Fatalf("orphaned property_def remained after permanent delete: %+v", p)
		}
	}
	tpls, _ := store.ListTemplates(ctx)
	for _, tpl := range tpls {
		if tpl.DatabaseID != nil && *tpl.DatabaseID == col.ID {
			t.Fatalf("orphaned template remained after permanent delete: %+v", tpl)
		}
	}
}
