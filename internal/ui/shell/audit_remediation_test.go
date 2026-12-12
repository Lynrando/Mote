package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
)

func TestAuditSecondaryWindowsNeverLeakToMainHTMLStatePoolOrMainMediaPreview(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	mainStateCalls := 0
	mainPlainCalls := 0
	fx.app.SetMainHTMLRenderer(func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
		mainPlainCalls++
		ui.Box(c).Key("main-html-" + slotKey).Height(40).FillWidth()
		return true
	})
	fx.app.SetMainHTMLStateRenderer(func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
		mainStateCalls++
		ui.Box(c).Key("main-html-state-" + slotKey).Height(40).FillWidth()
		return true
	})

	mainPDFCalls := 0
	mainAudioCalls := 0
	fx.app.SetMainMediaPreview(MainMediaPreviewHooks{
		OnPreviewPDF: func(sha256, filename string, pageCount int) bool {
			mainPDFCalls++
			return true
		},
		RenderPDFView: func(c *ui.Context, sha256 string) bool {
			mainPDFCalls++
			return true
		},
		OnToggleAudio: func(sha256, filename string) bool {
			mainAudioCalls++
			return true
		},
	})

	htmlDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "htmlBlock",
				"attrs": map[string]any{
					"id":    "blk_html_1",
					"html":  "<div>Interactive Widget</div>",
					"state": `{"count":3}`,
				},
			},
		},
	})
	pinnedNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Pinned HTML Note",
		ContentJSON: htmlDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote pinnedNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// 1. PinnedNoteSession with nil RenderHTMLBlockState falls back to its own RenderHTMLBlock, NEVER hitting main window's pool.
	pinnedPlainCalls := 0
	pinSessFallback := fx.app.NewPinnedNoteSession(pinnedNote.ID, PinnedNoteHooks{
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			pinnedPlainCalls++
			ui.Box(c).Key("pin-plain-" + slotKey).Height(36).FillWidth()
			return true
		},
	})
	defer pinSessFallback.Close()

	pinTester1 := ui.NewTesterWith(pinSessFallback.View, 480, 560, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	pinTester1.Frame()
	pinTester1.Frame()

	if mainStateCalls != 0 || mainPlainCalls != 0 {
		t.Fatalf("PinnedNoteSession leaked into main window HTML pool: mainState=%d mainPlain=%d", mainStateCalls, mainPlainCalls)
	}
	if pinnedPlainCalls == 0 {
		t.Fatal("expected PinnedNoteSession with nil RenderHTMLBlockState to fall back to its own RenderHTMLBlock")
	}
	pinDeps := pinSessFallback.buildEditorDeps()
	if pinDeps.RenderPDFView != nil || pinDeps.OnPreviewPDF != nil || pinDeps.OnToggleAudio != nil {
		t.Fatal("expected PinnedNoteSession without per-window media hooks not to inherit mainWin's WebView media hooks")
	}

	// 2. PinnedNoteSession with its own RenderHTMLBlockState routes stateful blocks to its own pool.
	pinnedStateCalls := 0
	var gotPinnedState string
	pinSessStateful := fx.app.NewPinnedNoteSession(pinnedNote.ID, PinnedNoteHooks{
		RenderHTMLBlockState: func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
			pinnedStateCalls++
			gotPinnedState = stateJSON
			ui.Box(c).Key("pin-state-" + slotKey).Height(36).FillWidth()
			return true
		},
	})
	defer pinSessStateful.Close()

	pinTester2 := ui.NewTesterWith(pinSessStateful.View, 480, 560, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	pinTester2.Frame()
	pinTester2.Frame()

	if mainStateCalls != 0 || mainPlainCalls != 0 {
		t.Fatalf("stateful PinnedNoteSession leaked into main window HTML pool: mainState=%d mainPlain=%d", mainStateCalls, mainPlainCalls)
	}
	if pinnedStateCalls == 0 || !strings.Contains(gotPinnedState, `"count":3`) {
		t.Fatalf("expected PinnedNoteSession own RenderHTMLBlockState called with persisted state, calls=%d state=%q", pinnedStateCalls, gotPinnedState)
	}

	// 3. ExternalMDSession never calls main window's RenderHTMLBlockState (both nil fallback and own stateful hook).
	extPath := filepath.Join(t.TempDir(), "external_widget.md")
	// eyJzdGVwIjoyfQ is base64url(`{"step":2}`) per tiptap.ParseMoteHTMLOpenComment.
	extMD := "# External Widget\n\n<!-- mote:html state=eyJzdGVwIjoyfQ -->\n<div>External HTML</div>\n<!-- /mote:html -->\n"
	if err := os.WriteFile(extPath, []byte(extMD), 0o644); err != nil {
		t.Fatalf("WriteFile extPath: %v", err)
	}

	extPlainCalls := 0
	extSessFallback := fx.app.NewExternalMDSession(extPath, ExternalMDHooks{
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			extPlainCalls++
			ui.Box(c).Key("ext-plain-" + slotKey).Height(36).FillWidth()
			return true
		},
	})
	defer extSessFallback.Close()

	extTester1 := ui.NewTesterWith(extSessFallback.View, 820, 700, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	extTester1.Frame()
	extTester1.Frame()

	if mainStateCalls != 0 || mainPlainCalls != 0 {
		t.Fatalf("ExternalMDSession leaked into main window HTML pool: mainState=%d mainPlain=%d", mainStateCalls, mainPlainCalls)
	}
	if extPlainCalls == 0 {
		t.Fatal("expected ExternalMDSession with nil RenderHTMLBlockState to fall back to its own RenderHTMLBlock")
	}
	extDeps := extSessFallback.buildEditorDeps()
	if extDeps.RenderPDFView != nil || extDeps.OnPreviewPDF != nil || extDeps.OnToggleAudio != nil {
		t.Fatal("expected ExternalMDSession without per-window media hooks not to inherit mainWin's WebView media hooks")
	}

	extStateCalls := 0
	extSessStateful := fx.app.NewExternalMDSession(extPath, ExternalMDHooks{
		RenderHTMLBlockState: func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
			extStateCalls++
			ui.Box(c).Key("ext-state-" + slotKey).Height(36).FillWidth()
			return true
		},
	})
	defer extSessStateful.Close()

	extTester2 := ui.NewTesterWith(extSessStateful.View, 820, 700, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	extTester2.Frame()
	extTester2.Frame()

	if mainStateCalls != 0 || mainPlainCalls != 0 || mainPDFCalls != 0 || mainAudioCalls != 0 {
		t.Fatalf("secondary windows leaked to main window hooks: state=%d plain=%d pdf=%d audio=%d",
			mainStateCalls, mainPlainCalls, mainPDFCalls, mainAudioCalls)
	}
	if extStateCalls == 0 {
		t.Fatal("expected ExternalMDSession own RenderHTMLBlockState to be invoked")
	}
}

func TestAuditSplitViewSaveUndoSidePeekAndFilterInheritance(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	leftNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Left Primary Note",
		Content: "Left primary paragraph",
	})
	if err != nil {
		t.Fatalf("CreateNote leftNote: %v", err)
	}
	rightNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Right Split Note",
		Content: "Right split paragraph",
	})
	if err != nil {
		t.Fatalf("CreateNote rightNote: %v", err)
	}

	// Create a Collection with a Status property and an active view filtering Status == "In Progress".
	colDetail, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name: "Roadmap Tasks",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	statusCfg, _ := json.Marshal(map[string]any{
		"options": []any{
			map[string]any{"id": "opt_todo", "label": "Todo", "color": "gray"},
			map[string]any{"id": "opt_prog", "label": "In Progress", "color": "blue"},
		},
	})
	statusProp, err := fx.ops.CreateCollectionProperty(ctx, colDetail.ID, noteops.CreateCollectionPropertyInput{
		Name:       "Status",
		Type:       "status",
		ConfigJSON: statusCfg,
	})
	if err != nil {
		t.Fatalf("CreateCollectionProperty: %v", err)
	}
	rawFilter := json.RawMessage(`{"match":"and","rules":[{"prop":"` + statusProp.ID + `","op":"is","value":"opt_prog"}]}`)
	if len(colDetail.Views) == 0 {
		t.Fatal("expected default view on new collection")
	}
	viewID := colDetail.Views[0].ID
	if _, err := fx.ops.UpdateCollectionView(ctx, colDetail.ID, viewID, noteops.UpdateCollectionViewInput{
		FilterJSON: &rawFilter,
	}); err != nil {
		t.Fatalf("UpdateCollectionView: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// 1. Left pane is Home (browse) AND Graph -> ⌘S saves dirty right-pane Split View note!
	fx.app.OpenWorkspaceRoot()
	fx.app.OpenSplitNote(rightNote.ID)
	tt.Frame()
	tt.Frame()

	fx.app.split.noteTitle = "Saved While Left Is Home"
	fx.app.markSplitNoteDirty(rightNote.ID)
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()

	reloaded1, err := fx.ops.GetNote(ctx, rightNote.ID)
	if err != nil || reloaded1.Title != "Saved While Left Is Home" {
		t.Fatalf("expected ⌘S on Home+SplitNote to save right pane, got %+v err=%v", reloaded1, err)
	}
	if !tt.HasText("Saved") {
		t.Fatalf("expected 'Saved' toast feedback on ⌘S; texts=%v", tt.Texts())
	}

	fx.app.OpenGraphView("")
	tt.Frame()
	fx.app.split.noteTitle = "Saved While Left Is Graph"
	fx.app.markSplitNoteDirty(rightNote.ID)
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()

	reloaded2, err := fx.ops.GetNote(ctx, rightNote.ID)
	if err != nil || reloaded2.Title != "Saved While Left Is Graph" {
		t.Fatalf("expected ⌘S on Graph+SplitNote to save right pane, got %+v err=%v", reloaded2, err)
	}

	// 2. ⌘Z / ⌘⇧Z undoes & redoes right-pane Split View note when splitFocused (leaving left-pane note untouched).
	fx.app.OpenNote(leftNote.ID)
	fx.app.OpenSplitNote(rightNote.ID)
	tt.Frame()
	tt.Frame()

	// Record an undoable edit in leftNote first so leftNote ALSO has a non-empty Undo stack.
	fx.app.noteEditor.Focus()
	tt.Frame()
	tt.Frame()
	tt.Type(" leftEdit")
	tt.Frame()
	if !strings.Contains(string(fx.app.noteEditor.GetDocumentJSON()), "leftEdit") {
		t.Fatalf("expected leftEdit typed into leftNote, got %s", string(fx.app.noteEditor.GetDocumentJSON()))
	}

	// Now focus right Split View editor and type an undoable edit.
	fx.app.ensureSplitNoteEditor().Focus()
	tt.Frame()
	tt.Frame()
	tt.Type(" rightEdit")
	tt.Frame()

	if !fx.app.IsSplitFocused() {
		t.Fatal("expected focusing right split editor to set split.focused = true")
	}
	rightAfterEdit := string(fx.app.ensureSplitNoteEditor().GetDocumentJSON())
	if !strings.Contains(rightAfterEdit, "rightEdit") {
		t.Fatalf("expected rightEdit in right split editor before ⌘Z, json=%s", rightAfterEdit)
	}

	// Click neutral non-text area in the right split header bar to blur text focus while keeping split.focused == true.
	tt.ClickAt(960, 20)
	tt.Frame()
	if !fx.app.IsSplitFocused() {
		t.Fatal("expected clicking right split header background to keep split.focused = true")
	}

	// Press window-level ⌘Z while !FocusTakesText() and split.focused == true -> undoes right pane ONLY!
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()

	rightAfterUndo := string(fx.app.ensureSplitNoteEditor().GetDocumentJSON())
	if strings.Contains(rightAfterUndo, "rightEdit") {
		t.Fatalf("expected ⌘Z while splitFocused to undo rightEdit in right split note, got %s", rightAfterUndo)
	}
	leftAfterUndo := string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(leftAfterUndo, "leftEdit") {
		t.Fatalf("expected left primary note undo stack untouched by right-pane ⌘Z, got %s", leftAfterUndo)
	}

	// Press window-level ⌘⇧Z -> redoes right pane!
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	if !strings.Contains(string(fx.app.ensureSplitNoteEditor().GetDocumentJSON()), "rightEdit") {
		t.Fatalf("expected ⌘⇧Z while splitFocused to redo rightEdit in right split note")
	}

	// Backlinks ⌘Click helper opens target note in Split View, and linkUnlinkedMentionWithUndo flushes Split View!
	fx.app.CloseSplitView()
	fx.app.openReferenceLinkSplit(refLinkItem{TargetID: rightNote.ID})
	if !fx.app.IsSplitOpen() || fx.app.SplitTarget().Kind != state.NavNote || fx.app.SplitTarget().ID != rightNote.ID {
		t.Fatalf("expected openReferenceLinkSplit (⌘Click in Backlinks/References) to open note in Split View, got open=%v target=%+v",
			fx.app.IsSplitOpen(), fx.app.SplitTarget())
	}
	unlinkedDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Discussing Left Primary Note in prose."}},
			},
		},
	})
	mentionSource, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Unlinked Mention Source",
		ContentJSON: unlinkedDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote mentionSource: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	fx.app.OpenNote(leftNote.ID)
	fx.app.OpenSplitNote(mentionSource.ID)
	tt.Frame()
	fx.app.split.noteTitle = "Flushed Before Linking Mention"
	fx.app.markSplitNoteDirty(mentionSource.ID)
	fx.app.linkUnlinkedMentionWithUndo(nil, mentionSource.ID, leftNote.ID, mentionSource.Title)
	flushedMention, err := fx.ops.GetNote(ctx, mentionSource.ID)
	if err != nil || flushedMention.Title != "Flushed Before Linking Mention" {
		t.Fatalf("expected linkUnlinkedMentionWithUndo to flush dirty Split View note first, got %+v err=%v", flushedMention, err)
	}

	// 3. Split Collection opens Side-Peek when left pane is RouteGraph AND RouteWhiteboard,
	// and "+ New" inherits active view filter properties (Status == "opt_prog")!
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.SidebarCollapsed = true
	})
	for _, leftRoute := range []string{"graph", "whiteboard"} {
		fx.app.closeCollectionDialogsOrPeek()
		if leftRoute == "graph" {
			fx.app.OpenGraphView("")
		} else {
			fx.app.OpenWhiteboard(fx.standaloneWBID)
		}
		fx.app.OpenSplitCollection(colDetail.ID)
		tt.Frame()
		tt.Frame()

		if err := tt.Click("New"); err != nil {
			t.Fatalf("[%s] click Split Collection + New: %v", leftRoute, err)
		}
		tt.Frame()
		tt.Frame()

		createdID := fx.app.colState().peekNoteID
		if createdID == "" {
			t.Fatalf("[%s] expected + New in Split Collection to open Side-Peek (peekNoteID non-empty)", leftRoute)
		}
		// Verify Side-Peek drawer actually mounted on screen even when left pane is Graph or Whiteboard!
		if !tt.HasText("Roadmap Tasks") || !tt.HasText("In Progress") {
			t.Fatalf("[%s] expected Side-Peek drawer mounted with inherited 'In Progress' status; texts=%v", leftRoute, tt.Texts())
		}

		// Verify inherited property persisted in SQLite on the newly created record!
		createdDetail, err := fx.ops.GetNote(ctx, createdID)
		if err != nil || createdDetail == nil {
			t.Fatalf("[%s] GetNote(%s): %v", leftRoute, createdID, err)
		}
		gotPropVal, _ := createdDetail.Properties["Status"].(string)
		if gotPropVal != "opt_prog" && gotPropVal != "In Progress" {
			t.Fatalf("[%s] expected new Split Collection record to inherit Status=opt_prog from active view filter, got props=%+v",
				leftRoute, createdDetail.Properties)
		}
	}
}

func TestAuditGraphHashtagMultiTagFilterAndActionableEmptyState(t *testing.T) {
	// 1. Empty workspace -> Graph empty state has zero [[wikilinks]] syntax jargon and offers "+ New Note".
	emptyFx := newEmptyWorkspaceFixture(t)
	defer emptyFx.cleanup()
	_ = emptyFx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
	})

	emptyFx.app.OpenGraphView("")
	emptyTT := ui.NewTesterWith(emptyFx.app.MainView, 1200, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	emptyTT.Frame()
	emptyTT.Frame()

	for _, txt := range emptyTT.Texts() {
		if strings.Contains(txt, "[[") || strings.Contains(txt, "]]") {
			t.Fatalf("expected zero raw [[wikilinks]] syntax jargon in Graph empty state, found %q", txt)
		}
	}
	if !emptyTT.HasText("New Note") {
		t.Fatalf("expected actionable '+ New Note' button in Graph empty state; texts=%v", emptyTT.Texts())
	}
	if err := emptyTT.Click("New Note"); err != nil {
		t.Fatalf("click Graph empty state 'New Note': %v", err)
	}
	emptyTT.Frame()
	if emptyFx.app.route != RouteNote || emptyFx.app.activeNoteID == "" {
		t.Fatalf("expected clicking '+ New Note' in Graph empty state to create and open a note, route=%v id=%q",
			emptyFx.app.route, emptyFx.app.activeNoteID)
	}

	// 2. Multi-tag note matching with "#tag" and plain "tag" queries.
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	multiTagNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Distributed Storage Engine",
		Tags:  []string{"architecture", "sync", "sqlite"},
	})
	if err != nil {
		t.Fatalf("CreateNote multiTagNote: %v", err)
	}
	otherNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Design Tokens",
		Tags:  []string{"ui"},
	})
	if err != nil {
		t.Fatalf("CreateNote otherNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	nodes, _ := fx.app.GraphSnapshot(false)
	var gotMulti, gotOther *GraphNode
	for i := range nodes {
		switch nodes[i].ID {
		case multiTagNote.ID:
			gotMulti = &nodes[i]
		case otherNote.ID:
			gotOther = &nodes[i]
		}
	}
	if gotMulti == nil || len(gotMulti.Tags) != 3 {
		t.Fatalf("expected GraphNode to store all 3 tags, got %+v", gotMulti)
	}
	if gotOther == nil {
		t.Fatal("expected otherNote in GraphSnapshot")
	}

	// Secondary tag "sync" (not PrimaryTag!) must match both "#sync" and "sync", while otherNote does not.
	for _, q := range []string{"#sync", "sync", "#SQLITE", "board"} {
		if q == "board" {
			boardNode := GraphNode{ID: "wb-1", Kind: GraphNodeBoard, Title: "Untitled"}
			if !graphNodeMatchesFilter(boardNode, q) {
				t.Fatalf("expected Kind query %q to match GraphNodeBoard", q)
			}
			continue
		}
		if !graphNodeMatchesFilter(*gotMulti, q) {
			t.Fatalf("expected multi-tag note (tags=%v) to match graph query %q", gotMulti.Tags, q)
		}
		if graphNodeMatchesFilter(*gotOther, q) {
			t.Fatalf("expected unrelated note (tags=%v) NOT to match graph query %q", gotOther.Tags, q)
		}
	}
}

func TestAuditFetchNotePreviewBlockIDWithoutCaretAndNoteExistsOnMissingSection(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	targetDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 2, "id": "blk_h2"},
				"content": []any{map[string]any{"type": "text", "text": "Overview"}},
			},
			map[string]any{
				"type":    "paragraph",
				"attrs":   map[string]any{"id": "blk_target42"},
				"content": []any{map[string]any{"type": "text", "text": "Matched block without leading caret."}},
			},
		},
	})
	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Embed Target Spec",
		ContentJSON: targetDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	deps := fx.app.buildEditorDeps()

	// 1. ![[Embed Target Spec#blk_target42]] passes heading="blk_target42", blockID="" (no leading ^).
	prevBlk, ok := deps.FetchNotePreview(note.Title, "blk_target42", "")
	if !ok || prevBlk == nil || !prevBlk.Found || !prevBlk.NoteExists {
		t.Fatalf("expected #blk_target42 without ^ to match with Found=true NoteExists=true, got ok=%v prev=%+v", ok, prevBlk)
	}
	if !strings.Contains(prevBlk.PlainExcerpt, "Matched block without leading caret.") {
		t.Fatalf("unexpected block preview excerpt: %q", prevBlk.PlainExcerpt)
	}

	// Also verify combined target#blk_... form.
	prevCombined, ok := deps.FetchNotePreview("Embed Target Spec#blk_target42", "", "")
	if !ok || prevCombined == nil || !prevCombined.Found || !prevCombined.NoteExists || !strings.Contains(prevCombined.PlainExcerpt, "Matched block without leading caret.") {
		t.Fatalf("expected combined target#blk_... to match, got ok=%v prev=%+v", ok, prevCombined)
	}

	// 2. Missing section on an existing note MUST set NoteExists: true while Found: false.
	prevMissingSec, ok := deps.FetchNotePreview(note.Title, "Nonexistent Section", "")
	if !ok || prevMissingSec == nil {
		t.Fatalf("expected preview struct returned for existing note with missing section, got ok=%v prev=%+v", ok, prevMissingSec)
	}
	if prevMissingSec.Found || !prevMissingSec.NoteExists {
		t.Fatalf("expected Found=false and NoteExists=true on missing section, got Found=%v NoteExists=%v",
			prevMissingSec.Found, prevMissingSec.NoteExists)
	}

	prevMissingBlk, ok := deps.FetchNotePreview(note.Title, "", "blk_missing999")
	if !ok || prevMissingBlk == nil || prevMissingBlk.Found || !prevMissingBlk.NoteExists {
		t.Fatalf("expected Found=false and NoteExists=true on missing block ID, got ok=%v prev=%+v", ok, prevMissingBlk)
	}
}

func TestAuditDesktopNoteExportCanvasMermaidPresentationAndInAppMediaHooks(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// 1. Verify Note HTML & PDF export via App methods and ⌘K commands when an active note is open.
	var savedFiles []struct {
		name string
		data []byte
	}
	fx.app.SetSaveFileFunc(func(defaultName string, data []byte, _ string, _ []string) (string, error) {
		savedFiles = append(savedFiles, struct {
			name string
			data []byte
		}{name: defaultName, data: append([]byte(nil), data...)})
		return "/tmp/" + defaultName, nil
	})

	fx.app.OpenNote(fx.richNoteID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	fx.app.OpenCommandSearchWithQuery("> Export Note as")
	tt.Frame()
	if !tt.HasText("Export Note as HTML…") || !tt.HasText("Export Note as PDF…") {
		t.Fatalf("expected ⌘K export note HTML/PDF commands when note is open; texts=%v", tt.Texts())
	}
	fx.app.closeCommandSearch()

	fx.app.ExportNoteHTML(fx.richNoteID)
	fx.app.ExportNotePDF(fx.richNoteID)
	if len(savedFiles) != 2 {
		t.Fatalf("expected 2 exported files (HTML + PDF), got %d", len(savedFiles))
	}
	if !strings.HasSuffix(savedFiles[0].name, ".html") || !bytes.Contains(savedFiles[0].data, []byte("<!DOCTYPE html>")) {
		t.Fatalf("unexpected HTML export: name=%q len=%d", savedFiles[0].name, len(savedFiles[0].data))
	}
	if !strings.HasSuffix(savedFiles[1].name, ".pdf") || !bytes.HasPrefix(savedFiles[1].data, []byte("%PDF-")) {
		t.Fatalf("unexpected PDF export: name=%q prefix=%q", savedFiles[1].name, string(savedFiles[1].data[:min(8, len(savedFiles[1].data))]))
	}

	// 2. Verify Canvas -> Mermaid copy/export & Frame Presentation full-chrome immersion + restore.
	scene, err := whiteboard.MermaidToScene("flowchart LR\n  subgraph Slide1[1. Architecture]\n    A[Desktop] --> B[SQLite]\n  end")
	if err != nil {
		t.Fatalf("MermaidToScene: %v", err)
	}
	sceneRaw, err := whiteboard.MarshalScene(scene)
	if err != nil {
		t.Fatalf("MarshalScene: %v", err)
	}
	if _, err := fx.ops.UpdateWhiteboard(ctx, fx.standaloneWBID, noteops.UpdateWhiteboardInput{
		SceneJSON: &sceneRaw,
	}); err != nil {
		t.Fatalf("UpdateWhiteboard: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	fx.app.OpenWhiteboard(fx.standaloneWBID)
	fx.app.OpenSplitNote(fx.richNoteID)
	tt.Frame()
	tt.Frame()

	fx.app.OpenCommandSearchWithQuery("> Mermaid")
	tt.Frame()
	if !tt.HasText("Copy Mermaid") || !tt.HasText("Export Mermaid…") {
		t.Fatalf("expected Copy Mermaid & Export Mermaid… commands on Canvas; texts=%v", tt.Texts())
	}
	fx.app.closeCommandSearch()
	tt.Frame()

	copiedMermaid := fx.app.CopyWhiteboardMermaid(nil, fx.app.wbHandle, fx.standaloneWBID)
	tt.Frame()
	if !strings.Contains(copiedMermaid, "flowchart") || tt.Clipboard() != copiedMermaid || !tt.HasText("Mermaid copied") {
		t.Fatalf("unexpected CopyWhiteboardMermaid: code=%q clip=%q texts=%v", copiedMermaid, tt.Clipboard(), tt.Texts())
	}
	fx.app.ExportWhiteboardMermaid(fx.app.wbHandle, fx.standaloneWBID, "Architecture Canvas")
	lastSaved := savedFiles[len(savedFiles)-1]
	if !strings.HasSuffix(lastSaved.name, ".mmd") || !bytes.Contains(lastSaved.data, []byte("flowchart")) {
		t.Fatalf("unexpected ExportWhiteboardMermaid: name=%q data=%s", lastSaved.name, string(lastSaved.data))
	}

	// Enter Frame Presentation Mode -> hides topbar, sets focusMode=true, hides Split View visual chrome without closing Split View!
	if fx.app.FocusMode() {
		t.Fatal("expected initial FocusMode == false")
	}
	presCtrl, ok := fx.app.wbHandle.(interface {
		EnterPresentation()
		ExitPresentation()
		InPresentation() bool
	})
	if !ok {
		t.Fatal("expected wbHandle to support Frame Presentation Mode")
	}
	presCtrl.EnterPresentation()
	tt.Frame()

	if !presCtrl.InPresentation() || !fx.app.isWhiteboardPresentationActive() || !fx.app.FocusMode() {
		t.Fatalf("expected full-bleed presentation chrome active, inPres=%v appPres=%v focus=%v",
			presCtrl.InPresentation(), fx.app.isWhiteboardPresentationActive(), fx.app.FocusMode())
	}
	if tt.HasText("Close split view") || tt.HasText("Exit focus") {
		t.Fatalf("expected Split View header and Focus topbar hidden during Frame Presentation; texts=%v", tt.Texts())
	}
	if !fx.app.IsSplitOpen() {
		t.Fatal("expected Split View state preserved while temporarily hidden during presentation")
	}

	// ExitPresentation restores prior focusMode=false and restores Split View chrome!
	presCtrl.ExitPresentation()
	tt.Frame()

	if fx.app.isWhiteboardPresentationActive() || fx.app.FocusMode() || !fx.app.IsSplitOpen() {
		t.Fatalf("expected presentation exit to restore focusMode=false and keep Split View open: pres=%v focus=%v split=%v",
			fx.app.isWhiteboardPresentationActive(), fx.app.FocusMode(), fx.app.IsSplitOpen())
	}

	// 3. Verify MainMediaPreviewHooks wire through live NoteView (In-App PDF Preview Modal with Esc + Open externally)
	// and StopMainMediaPreview fires on workspace reset.
	stoppedCount := 0
	closedPDFCount := 0
	renderedPDFCount := 0
	toggledSHA := ""
	seekedRatio := -1.0
	fx.app.SetMainMediaPreview(MainMediaPreviewHooks{
		OnPreviewPDF: func(sha256, filename string, pageCount int) bool { return sha256 != "" },
		RenderPDFView: func(c *ui.Context, sha256 string) bool {
			renderedPDFCount++
			ui.Box(c).Key("test-pdf-" + sha256).Fill()
			return true
		},
		OnClosePDFView: func() {
			closedPDFCount++
		},
		OnToggleAudio: func(sha256, filename string) bool {
			toggledSHA = sha256
			return true
		},
		OnSeekAudio: func(sha256 string, ratio float64) {
			seekedRatio = ratio
		},
		GetAudioState: func(sha256 string) contracts.InlineAudioState {
			return contracts.InlineAudioState{Playing: sha256 == toggledSHA, Progress: 0.5}
		},
		StopAll: func() {
			stoppedCount++
		},
	})
	const sampleSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	pdfDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "moteAttachment",
				"attrs": map[string]any{
					"id":        "blk_pdf_1",
					"sha256":    sampleSHA,
					"filename":  "whitepaper.pdf",
					"mimeType":  "application/pdf",
					"sizeBytes": 4096,
				},
			},
		},
	})
	pdfNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "PDF Attachment Note",
		ContentJSON: pdfDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote pdfNote: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	for fx.app.dismissFrontToast() {
	}
	fx.app.CloseSplitView()
	fx.app.OpenNote(pdfNote.ID)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Preview"); err != nil {
		t.Fatalf("expected PDF attachment card to expose 'Preview' after SetMainMediaPreview: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !fx.app.IsSplitOpen() || fx.app.SplitTarget().Kind != state.NavPDF || fx.app.SplitTarget().ID != sampleSHA {
		t.Fatalf("expected PDF preview to open side-by-side in Split View column (NavPDF), open=%v target=%+v",
			fx.app.IsSplitOpen(), fx.app.SplitTarget())
	}
	if renderedPDFCount == 0 || !tt.HasText("Open externally") {
		t.Fatalf("expected Split View PDF column rendered with 'Open externally' header button, rendered=%d texts=%v",
			renderedPDFCount, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.IsSplitOpen() || closedPDFCount == 0 {
		t.Fatalf("expected Esc to close Split View PDF pane and invoke OnClosePDFView, splitOpen=%v closedPDFCount=%d",
			fx.app.IsSplitOpen(), closedPDFCount)
	}

	deps := fx.app.buildEditorDeps()
	if !deps.OnPreviewPDF(sampleSHA, "paper.pdf", 3) {
		t.Fatal("expected deps.OnPreviewPDF to forward to MainMediaPreviewHooks")
	}
	if !deps.OnToggleAudio(sampleSHA, "clip.mp3") || toggledSHA != sampleSHA {
		t.Fatalf("expected deps.OnToggleAudio to forward %q, got %q", sampleSHA, toggledSHA)
	}
	deps.OnSeekAudio(sampleSHA, 0.75)
	if seekedRatio != 0.75 || !deps.GetAudioState(sampleSHA).Playing {
		t.Fatalf("unexpected audio seek/state: ratio=%v state=%+v", seekedRatio, deps.GetAudioState(sampleSHA))
	}
	fx.app.ResetAfterWorkspaceSwitch(false)
	if stoppedCount == 0 {
		t.Fatal("expected ResetAfterWorkspaceSwitch to stop active media preview / audio playback")
	}
	_ = model.DeepLinkNote
}
