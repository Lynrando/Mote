package shell

import (
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func TestUXOptimizationsSyncHistoryTrashAndContextCreation(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// 1. History revisionReasonLabel & word count helper for sync_conflict
	if got := revisionReasonLabel("sync_conflict"); got != "Sync conflict" {
		t.Fatalf("expected 'Sync conflict', got %q", got)
	}
	if got := revisionWordCountLabel("alpha beta gamma", ""); got != "3 words" {
		t.Fatalf("expected '3 words', got %q", got)
	}
	if got := revisionWordCountLabel("", ""); got != "Empty" {
		t.Fatalf("expected 'Empty', got %q", got)
	}

	// Background sync:conflict event triggers non-blocking conflict toast with History action!
	fx.app.OpenNote(fx.richNoteID)
	fx.app.onWorkspaceChangeEvent(model.ChangeEvent{
		Entity: "workspace",
		ID:     "sync:conflict:1",
		Action: "sync",
	})
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if !tt.HasText("Sync conflict copy saved") {
		t.Fatalf("expected conflict toast in UI, texts=%v", tt.Texts())
	}

	// Sidebar footer has Trash button directly reachable & opens Settings Trash tab.
	if err := tt.Click("Trash"); err != nil {
		t.Fatalf("click sidebar Trash button failed: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteSettings || fx.app.SettingsSection() != settingsSecTrash {
		t.Fatalf("expected Settings Trash tab open, route=%v sec=%q", fx.app.CurrentRoute(), fx.app.SettingsSection())
	}
	fx.app.CloseSettings()

	// 2. Context-aware creation: activeContextFolderID resolves folder from active Note/Canvas/Collection/Folder!
	fx.app.OpenNote(fx.richNoteID)
	curFolder := fx.app.activeContextFolderID()
	if curFolder == nil || *curFolder != fx.subFolderID {
		t.Fatalf("expected activeContextFolderID() from nested note to be %q, got %v", fx.subFolderID, curFolder)
	}

	// 3. Auto-clean untouched blank note when navigating away, while preserving edited notes!
	notesBefore := len(fx.st.Snapshot().Notes)
	fx.app.CreateNoteAndOpen(curFolder)
	blankID := fx.app.CurrentTarget().ID
	if blankID == "" {
		t.Fatal("expected blank note created and opened")
	}
	if n, ok := fx.st.FindNote(blankID); !ok || n.FolderID == nil || *n.FolderID != fx.subFolderID {
		t.Fatalf("expected blank note created inside context folder %q, got %+v ok=%v", fx.subFolderID, n, ok)
	}
	fx.app.OpenHome()
	if _, stillExists := fx.st.FindNote(blankID); stillExists {
		t.Fatalf("expected untouched blank note %s to be auto-cleaned on navigate-away", blankID)
	}
	if len(fx.st.Snapshot().Notes) != notesBefore {
		t.Fatalf("expected note count restored to %d, got %d", notesBefore, len(fx.st.Snapshot().Notes))
	}

	// Create another blank note, type a title, navigate away -> MUST be preserved!
	fx.app.CreateNoteAndOpen(curFolder)
	keptID := fx.app.CurrentTarget().ID
	fx.app.noteTitle = "Kept Thought"
	fx.app.scheduleNoteSave(keptID, "Kept Thought", tiptap.EmptyDocBytes())
	fx.app.OpenHome()
	fx.app.FlushAll()
	_ = fx.st.Refresh(ctx)
	if n, ok := fx.st.FindNote(keptID); !ok || n.Title != "Kept Thought" {
		t.Fatalf("expected edited note %s to be preserved, ok=%v note=%+v", keptID, ok, n)
	}

	// 4. ExpandedFolderIDs spatial memory persisted & restored on fresh App instance!
	if !fx.app.folderOpen[fx.rootFolderID] || !fx.app.folderOpen[fx.subFolderID] {
		t.Fatalf("expected ancestor folders auto-expanded, folderOpen=%+v", fx.app.folderOpen)
	}
	reloadedApp := NewApp(fx.st)
	defer reloadedApp.Close()
	if !reloadedApp.folderOpen[fx.rootFolderID] || !reloadedApp.folderOpen[fx.subFolderID] {
		t.Fatalf("expected ExpandedFolderIDs hydrated on new App, got %+v", reloadedApp.folderOpen)
	}

	// 5. TriggerImportFolder recursively imports Markdown folder!
	importDir := filepath.Join(t.TempDir(), "vault")
	if err := os.MkdirAll(importDir, 0o755); err != nil {
		t.Fatalf("mkdir importDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(importDir, "Imported Idea.md"), []byte("# Imported Idea\n\nBody from folder."), 0o644); err != nil {
		t.Fatalf("write md: %v", err)
	}
	fx.app.SetOpenImportFolderFunc(func() (string, error) { return importDir, nil })
	fx.app.TriggerImportFolder()
	waitUntil(t, 2*time.Second, "TriggerImportFolder to import Imported Idea", func() bool {
		for _, n := range fx.st.Snapshot().Notes {
			if strings.Contains(n.Title, "Imported Idea") {
				return true
			}
		}
		return false
	})

	// 6. Note Topbar Star & active desktop Pin state + Collection Topbar More menu + Move Collection!
	fx.app.OpenNote(fx.richNoteID)
	tt.Frame()
	if !tt.HasText("Remove from Favorites") && !tt.HasText("Add to Favorites") {
		t.Fatalf("expected Star favorite toggle in Note topbar, texts=%v", tt.Texts())
	}
	pinnedClosed := false
	sess := fx.app.NewPinnedNoteSession(fx.richNoteID, PinnedNoteHooks{
		CloseWindow: func() { pinnedClosed = true },
	})
	if !fx.app.IsNotePinnedToDesktop(fx.richNoteID) {
		t.Fatal("expected IsNotePinnedToDesktop=true while PinnedNoteSession is active")
	}
	fx.app.UnpinNoteFromDesktop(fx.richNoteID)
	sess.Close()
	if !pinnedClosed {
		t.Fatal("expected UnpinNoteFromDesktop to close pinned session window")
	}

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Project Hub"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	if err := tt.Click("Collection actions"); err != nil {
		t.Fatalf("click Collection topbar More button failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Move to…") || !tt.HasText("Rename") {
		t.Fatalf("expected Collection topbar popover actions, texts=%v", tt.Texts())
	}
	fx.app.MoveCollectionToFolder(col.ID, &fx.rootFolderID)
	if movedCol, ok := fx.st.FindDatabase(col.ID); !ok || movedCol.FolderID == nil || *movedCol.FolderID != fx.rootFolderID {
		t.Fatalf("expected Collection moved to %q, got %+v", fx.rootFolderID, movedCol)
	}
}

func TestUXOptimizationsQuickNoteDraftPinTemplateAndStandaloneTemplates(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// 1. Quick Note blank Pin toggle does NOT error-toast and pins upon subsequent save!
	var pinnedID string
	fx.app.SetOnPinNoteToDesktop(func(noteID string) { pinnedID = noteID })
	fx.app.handleQuickNotePinClick()
	if !fx.app.qnPinToDesktopOnSave {
		t.Fatal("expected clicking Pin on blank Quick Note to arm qnPinToDesktopOnSave without error")
	}
	if fx.app.toaster.DismissFront() {
		t.Fatal("expected zero error toast when toggling Pin on blank Quick Note")
	}

	// 2. Quick Note draft persists to quick_note_draft.json across FlushAll / restart!
	fx.app.qnTitle = "Unsaved Capture"
	fx.app.setQuickNoteBodyMarkdown("Remember to check metrics")
	fx.app.qnTags = []string{"capture"}
	fx.app.FlushAll()

	restoredApp := NewApp(fx.st)
	defer restoredApp.Close()
	if restoredApp.qnTitle != "Unsaved Capture" || !restoredApp.qnPinToDesktopOnSave || len(restoredApp.qnTags) != 1 {
		t.Fatalf("expected Quick Note draft restored across restart, got title=%q pinOnSave=%v tags=%v",
			restoredApp.qnTitle, restoredApp.qnPinToDesktopOnSave, restoredApp.qnTags)
	}

	// 3. Quick Note saving into a Collection applies its default template while keeping Quick Note body!
	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Issue Tracker", Template: "tasks"})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	_, err = fx.ops.CreateCollectionTemplate(ctx, col.ID, noteops.CreateCollectionTemplateInput{
		Name:         "Default Bug",
		TitlePattern: "Bug Report",
		Content:      "## Template Checklist\n\n- [ ] Reproduce",
		IsDefault:    true,
	})
	if err != nil {
		t.Fatalf("CreateCollectionTemplate: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.qnDestKind = qnDestCollection
	fx.app.qnDestID = col.ID
	created, ok := fx.app.saveQuickNote(false)
	if !ok || created == nil {
		t.Fatal("expected saveQuickNote into Collection to succeed")
	}
	if pinnedID != created.ID {
		t.Fatalf("expected armed qnPinToDesktopOnSave to pin created note %s, got %q", created.ID, pinnedID)
	}
	md := tiptap.DocToMarkdown(created.ContentJSON)
	if !strings.Contains(md, "Template Checklist") || !strings.Contains(md, "Remember to check metrics") {
		t.Fatalf("expected merged default template + Quick Note body, got:\n%s", md)
	}

	// 4. Standalone Note Templates: Save as template -> shows blank-note chips & Cmd+K action!
	fx.app.SaveNoteAsTemplate(fx.richNoteID)
	snap := fx.st.Snapshot()
	if len(snap.NoteTemplates) != 1 {
		t.Fatalf("expected 1 standalone NoteTemplate, got %d", len(snap.NoteTemplates))
	}
	for _, tpl := range snap.Templates {
		if tpl.DatabaseID == nil {
			t.Fatalf("expected snap.Templates to remain Collection-only, found %+v", tpl)
		}
	}
	fx.app.CreateNoteAndOpen(nil)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if !tt.HasText("Templates") || !tt.HasText("Use template "+snap.NoteTemplates[0].Name) {
		t.Fatalf("expected standalone template chip on blank note, texts=%v", tt.Texts())
	}

	// 5. Sticky CollectionDetailsOpen & Ghost DefaultDatabaseID filtered from /collection!
	deps := fx.app.buildEditorDeps()
	for _, cSum := range deps.ListCollections() {
		if cSum.ID == model.DefaultDatabaseID {
			t.Fatalf("expected ghost DefaultDatabaseID filtered from /collection ListCollections, got %+v", cSum)
		}
	}
	fx.app.setCollectionDetailsOpen(true)
	if !fx.st.Prefs().CollectionDetailsOpen {
		t.Fatal("expected CollectionDetailsOpen persisted in UIPrefs")
	}
	rec1, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Rec 1", DatabaseID: &col.ID})
	rec2, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Rec 2", DatabaseID: &col.ID})
	_ = fx.st.Refresh(ctx)
	fx.app.openCollectionSidePeek(rec1.ID, false)
	fx.app.openCollectionSidePeek(rec2.ID, false)
	if !fx.app.colState().rightDetailsOpen {
		t.Fatal("expected rightDetailsOpen to remain open across record switches")
	}

	// 6. Comment Resolve ToastUndo + ShowTOC outline trigger!
	th, err := fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: fx.richNoteID,
		Scope:  model.CommentScopePage,
		Body:   "Verify resolve undo",
	})
	if err != nil {
		t.Fatalf("CreateCommentThread: %v", err)
	}
	if _, err := fx.app.resolveCommentThread(th.ID, true); err != nil {
		t.Fatalf("resolveCommentThread: %v", err)
	}
	fx.app.OpenNote(fx.richNoteID)
	tt.Frame()
	if !tt.HasText("Comment resolved") {
		t.Fatalf("expected 'Comment resolved' ToastUndo, texts=%v", tt.Texts())
	}
	if !tt.HasText("Outline") {
		t.Fatalf("expected ShowTOC 'Outline' trigger on headed note, texts=%v", tt.Texts())
	}
}

func TestUXOptimizations2xRetinaVisualDump(t *testing.T) {
	outDir := os.Getenv("MOTE_UX_VISUAL_DUMP")
	if strings.TrimSpace(outDir) == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Create a Collection with a tagged record for Side-Peek verification.
	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Product Roadmap", Template: "tasks"})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	rec, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Ship UX Polish",
		DatabaseID: &col.ID,
		Tags:       []string{"ux", "v1"},
	})
	if err != nil {
		t.Fatalf("CreateNote rec: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	saveShot := func(tt *ui.Tester, filename string) {
		tt.Frame()
		tt.Frame()
		f, err := os.Create(filepath.Join(outDir, filename))
		if err != nil {
			t.Fatalf("create %s: %v", filename, err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode %s: %v", filename, err)
		}
	}

	for _, mode := range []struct {
		name  string
		theme state.ThemeMode
	}{
		{"light", state.ThemeLight},
		{"dark", state.ThemeDark},
	} {
		fx.app.SetThemeMode(mode.theme)
		tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
			Dark:        mode.theme == state.ThemeDark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetScale(2)

		// 1. NoteView with TOC Outline, Topbar Star/Pin, Backlinks context & History drawer with Sync Conflict badge
		fx.app.OpenNote(fx.richNoteID)
		fx.app.OpenHistory(fx.richNoteID)
		// Inject a sync_conflict revision entry into historyList for 2x Retina visual check of the amber conflict badge + word count.
		fx.app.historyList = append([]noteops.NoteRevisionSummary{{
			ID:        "rev-sync-conflict-visual",
			NoteID:    fx.richNoteID,
			Title:     "Mote 原生桌面总纲（修订版）",
			PlainText: "Remote device edits preserved safely before syncing across devices.",
			Excerpt:   "Remote device edits preserved safely before syncing.",
			Reason:    "sync_conflict",
			CreatedAt: 1796000000000,
		}}, fx.app.historyList...)
		saveShot(tt, "note_history_"+mode.name+".png")
		fx.app.closeHistory()

		// 2. Settings with Data & Backup row + Sidebar footer Trash icon
		fx.app.OpenSettings()
		saveShot(tt, "settings_data_"+mode.name+".png")
		fx.app.CloseSettings()

		// 3. Collection Side-Peek with visible inline #tags + Details panel open + Topbar "…"
		fx.app.OpenCollection(col.ID)
		fx.app.setCollectionDetailsOpen(true)
		fx.app.openCollectionSidePeek(rec.ID, false)
		saveShot(tt, "collection_peek_"+mode.name+".png")
		fx.app.colState().peekNoteID = ""
		fx.app.colState().peekLoadedID = ""

		_ = json.RawMessage(nil)
	}
}
