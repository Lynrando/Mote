package shell

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

type stubAttachmentPickerEditor struct {
	contracts.BlockEditorHandle
	wiredFn func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error))
}

func (s *stubAttachmentPickerEditor) SetOnPickAttachmentFile(fn func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error))) {
	s.wiredFn = fn
}

func TestStage2CNoteTitleMultilineWrapAndEnterSanitize(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	shortTitle := "Short"
	longTitle := "Block Audit — Part 2 (Math, Table, Media, Embedded Collection, and Long Title Wrapping Parity Check)"

	fx.app.OpenNote(fx.richNoteID)
	tt := ui.NewTesterWith(fx.app.MainView, 1180, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	fx.app.noteTitle = shortTitle
	tt.Frame()
	tt.Frame()
	shortRect, ok := tt.Find("Document title")
	if !ok {
		t.Fatal("expected Document title for short title")
	}

	fx.app.noteTitle = longTitle
	tt.Frame()
	tt.Frame()
	longRect, ok := tt.Find("Document title")
	if !ok {
		t.Fatal("expected Document title for long title")
	}
	if longRect.H <= shortRect.H+10 {
		t.Fatalf("expected long title to wrap onto multiple lines: shortH=%.1f longH=%.1f", shortRect.H, longRect.H)
	}

	// Sanitize embedded newlines cleanly without persisting literal '\n'.
	fx.app.noteTitle = "Line One\r\nLine Two\nLine Three"
	tt.Frame()
	if strings.ContainsAny(fx.app.noteTitle, "\r\n") {
		t.Fatalf("expected newlines stripped from noteTitle, got %q", fx.app.noteTitle)
	}
	if fx.app.noteTitle != "Line One Line Two Line Three" {
		t.Fatalf("unexpected sanitized title: %q", fx.app.noteTitle)
	}

	// Pressing Enter in Document title focuses block 0 without inserting '\n' into noteTitle.
	fx.app.noteFocusRequest = true
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if strings.ContainsAny(fx.app.noteTitle, "\r\n") {
		t.Fatalf("Enter in Document title must not insert newline, got %q", fx.app.noteTitle)
	}
}

func TestStage2CEmbeddedCollectionReadOnlyHiddenAndDefaultDBFilter(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	db1, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Sprint Tasks",
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("create db1: %v", err)
	}
	if _, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Second Tracker",
		Template: "tasks",
	}); err != nil {
		t.Fatalf("create db2: %v", err)
	}
	hiddenDB, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Secret Vault DB",
		Template: "tasks",
		Hidden:   model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("create hiddenDB: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("refresh: %v", err)
	}

	// Verify unnamed default & sys default DBs are hidden by isVisibleCollection.
	if isVisibleCollection(model.Database{ID: model.DefaultDatabaseID, Name: ""}) {
		t.Fatal("unnamed default DB must not be visible")
	}
	if isVisibleCollection(model.Database{ID: model.SysDefaultDatabaseID, Name: "   "}) {
		t.Fatal("unnamed system default DB must not be visible")
	}
	if !isVisibleCollection(model.Database{ID: model.DefaultDatabaseID, Name: "Named Default"}) {
		t.Fatal("named default DB should be visible")
	}

	// Render read-only embedded collection -> mutating controls are absent.
	ttRO := ui.NewTesterWith(func(c *ui.Context) {
		fx.app.renderEmbeddedCollectionBlock(c, "blk-ro", db1.ID, true, false)
	}, 900, 600, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttRO.Frame()
	for _, forbidden := range []string{
		"Filter embedded view",
		"Sort embedded view",
		"Properties shown in embedded view",
		"Add embedded view",
		"Open collection",
		"New record",
		"Add a property",
	} {
		if _, found := ttRO.Find(forbidden); found {
			t.Fatalf("readOnly embedded collection must hide mutating control %q", forbidden)
		}
	}
	if !ttRO.HasText("Sprint Tasks") {
		t.Fatalf("expected embedded collection title rendered in readOnly mode, texts=%v", ttRO.Texts())
	}

	// Render editable embedded collection -> mutating controls are present.
	ttRW := ui.NewTesterWith(func(c *ui.Context) {
		fx.app.renderEmbeddedCollectionBlock(c, "blk-rw", db1.ID, false, false)
	}, 900, 600, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttRW.Frame()
	for _, want := range []string{
		"Filter embedded view",
		"Sort embedded view",
		"Properties shown in embedded view",
		"Add embedded view",
		"Open collection",
	} {
		if _, found := ttRW.Find(want); !found {
			t.Fatalf("editable embedded collection missing control %q", want)
		}
	}

	// Hidden Space collection resolves via findDatabaseForSnap when snapshot marks IncludesHidden=true.
	snapWithHidden := fx.st.Snapshot()
	snapWithHidden.IncludesHidden = true
	snapWithHidden.HiddenDatabases = append(snapWithHidden.HiddenDatabases, *hiddenDB)
	fx.app.frameSnap = snapWithHidden
	fx.app.hasFrameSnap = true
	defer func() { fx.app.hasFrameSnap = false }()

	ttHidden := ui.NewTesterWith(func(c *ui.Context) {
		fx.app.renderEmbeddedCollectionBlock(c, "blk-hidden", hiddenDB.ID, false, false)
	}, 900, 600, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttHidden.Frame()
	if !ttHidden.HasText("Secret Vault DB") {
		t.Fatalf("expected hidden embedded collection resolved via findDatabaseForSnap, texts=%v", ttHidden.Texts())
	}

	// removeEmbeddedCollectionInDocJSON removes broken moteCollection node cleanly.
	docJSON, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Keep"}}},
			map[string]any{"type": "moteCollection", "attrs": map[string]any{"databaseId": "missing-id"}},
		},
	})
	nextBytes, removed := removeEmbeddedCollectionInDocJSON(docJSON, "missing-id", 0)
	if !removed {
		t.Fatal("expected removeEmbeddedCollectionInDocJSON to remove moteCollection")
	}
	if strings.Contains(string(nextBytes), "missing-id") || !strings.Contains(string(nextBytes), "Keep") {
		t.Fatalf("unexpected doc after removal: %s", string(nextBytes))
	}
}

func TestStage2CQuickNoteToasterAndSecondaryWindowIsolation(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	// Empty Quick Note save emits info toast on qnToaster, NOT main a.toaster.
	_, ok := fx.app.saveQuickNote(false)
	if ok {
		t.Fatal("expected empty saveQuickNote to fail")
	}
	if fx.app.quickNoteToaster().Count() != 1 {
		t.Fatalf("expected qnToaster count=1, got %d", fx.app.quickNoteToaster().Count())
	}
	if fx.app.Toaster().Count() != 0 {
		t.Fatalf("expected main toaster isolated (count=0), got %d", fx.app.Toaster().Count())
	}
	closedOnEsc := false
	fx.app.SetQuickNoteCloser(func() { closedOnEsc = true })
	fx.app.handleQuickNoteEscape()
	if closedOnEsc {
		t.Fatal("expected first Esc in Quick Note to dismiss qnToaster without closing window")
	}
	if fx.app.quickNoteToaster().DismissFront() {
		t.Fatal("expected Esc in Quick Note to have already dismissed qnToaster front toast")
	}
	fx.app.SetQuickNoteCloser(nil)

	// Save & New (closeAfter=false) routes "Saved to Mote" to qnToaster.
	fx.app.qnTitle = "Stay Open Thought"
	if _, saved := fx.app.saveQuickNote(false); !saved {
		t.Fatal("expected saveQuickNote(false) to succeed")
	}
	if !fx.app.quickNoteToaster().DismissFront() || fx.app.Toaster().Count() != 0 {
		t.Fatalf("expected Save & New toast strictly on qnToaster (qn=%d main=%d)",
			fx.app.quickNoteToaster().Count(), fx.app.Toaster().Count())
	}

	// Save & Close (closeAfter=true with closer wired) routes "Saved to Mote" to main toaster.
	closed := false
	fx.app.SetQuickNoteCloser(func() { closed = true })
	fx.app.qnTitle = "Close After Thought"
	if _, saved := fx.app.saveQuickNote(true); !saved || !closed {
		t.Fatalf("expected saveQuickNote(true) saved=%v closed=%v", saved, closed)
	}
	if fx.app.Toaster().Count() != 1 || fx.app.quickNoteToaster().DismissFront() {
		t.Fatalf("expected Save & Close toast routed strictly to main toaster (qn=%d main=%d)",
			fx.app.quickNoteToaster().Count(), fx.app.Toaster().Count())
	}

	// PinnedNoteSession isolates OnEditTags / comments / hidden main overlays when OpenInMainWindow is nil.
	fx.app.OpenNote(fx.richNoteID)
	pn := fx.app.NewPinnedNoteSession(fx.richNoteID, PinnedNoteHooks{})
	defer pn.Close()
	pnDeps := pn.buildEditorDeps()
	if pnDeps.OnCreateComment != nil || pnDeps.OnReplyComment != nil || pnDeps.OnEditCommentMessage != nil ||
		pnDeps.OnResolveComment != nil || pnDeps.OnDeleteComment != nil {
		t.Fatal("expected PinnedNoteSession comment mutation callbacks to be nil")
	}
	pnDeps.OnEditTags()
	if fx.app.isNoteTagEditorOpen() {
		t.Fatal("PinnedNoteSession OnEditTags must not mutate main window tag editor state when OpenInMainWindow is nil")
	}
	if pn.toaster.Count() == 0 {
		t.Fatal("expected polite feedback toast on PinnedNoteSession toaster")
	}

	// ExternalMDSession isolates workspace embeds & comments, routing comment error toast to s.toaster.
	extPath := filepath.Join(t.TempDir(), "standalone.md")
	if err := os.WriteFile(extPath, []byte("# Standalone\n"), 0o644); err != nil {
		t.Fatalf("write standalone.md: %v", err)
	}
	ext := fx.app.NewExternalMDSession(extPath, ExternalMDHooks{})
	defer ext.Close()
	extDeps := ext.buildEditorDeps()
	if extDeps.ListCollections != nil || extDeps.OnCreateCollection != nil || extDeps.OnOpenCollection != nil ||
		extDeps.OnCreateWhiteboard != nil || extDeps.OnOpenWhiteboardModal != nil || extDeps.OnEditTags != nil ||
		extDeps.OnReplyComment != nil || extDeps.OnEditCommentMessage != nil || extDeps.OnDeleteComment != nil ||
		extDeps.OnResolveComment != nil || extDeps.OnActiveCommentChange != nil {
		t.Fatal("expected ExternalMDSession workspace/comment callbacks to be nil")
	}
	if _, cErr := extDeps.OnCreateComment("x", noteops.CreateCommentInput{Body: "hi"}); cErr == nil {
		t.Fatal("expected ExternalMDSession OnCreateComment to return error")
	}
	if ext.toaster.Count() == 0 {
		t.Fatal("expected ExternalMDSession OnCreateComment to show toast on s.toaster")
	}
}

func TestStage2CGeometryBlockingDialogAndAttachmentPicker(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	// Drawer insets match Apple Glass island vs Crafted Minimal.
	origSurface := theme.Surface()
	defer theme.SetSurface(origSurface)

	theme.SetSurface(theme.SurfaceGlass)
	if top, edge := floatingDrawerInsets(); top != 74 || edge != 18 {
		t.Fatalf("Glass drawer insets = (%.0f, %.0f), want (74, 18)", top, edge)
	}
	if got := popoverMinTop(800, 220); got != 68 {
		t.Fatalf("Glass popoverMinTop(800, 220) = %.0f, want 68", got)
	}
	if got := popoverMinTop(180, 220); got != design.MenuEdge {
		t.Fatalf("Glass tiny viewport popoverMinTop = %.0f, want MenuEdge (%.0f)", got, design.MenuEdge)
	}

	theme.SetSurface("minimal")
	if top, edge := floatingDrawerInsets(); top != 74 || edge != 18 {
		t.Fatalf("Normalized minimal drawer insets = (%.0f, %.0f), want (74, 18)", top, edge)
	}
	if got := popoverMinTop(800, 220); got != 68 {
		t.Fatalf("Normalized minimal popoverMinTop(800, 220) = %.0f, want 68", got)
	}

	// hasBlockingDialog tracks home batchMoveOpen.
	if fx.app.hasBlockingDialog() {
		t.Fatal("expected hasBlockingDialog=false initially")
	}
	fx.app.homeState().batchMoveOpen = true
	if !fx.app.hasBlockingDialog() {
		t.Fatal("expected hasBlockingDialog=true when batchMoveOpen is true")
	}
	if !fx.app.closeActiveDialog() || fx.app.homeState().batchMoveOpen {
		t.Fatal("expected closeActiveDialog to dismiss batchMoveOpen")
	}

	// Optional attachmentPickerSetter wired cleanly via wireNoteEditorDirectActions.
	var gotName string
	fx.app.SetPickAttachmentFunc(func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error)) {
		onPicked(&contracts.UploadedBlob{SHA256: "abc123", MimeType: "application/pdf", SizeBytes: 42}, "spec.pdf", nil)
	})
	stub := &stubAttachmentPickerEditor{}
	fx.app.wireNoteEditorDirectActions(stub)
	if stub.wiredFn == nil {
		t.Fatal("expected wireNoteEditorDirectActions to wire SetOnPickAttachmentFile")
	}
	stub.wiredFn(func(uploaded *contracts.UploadedBlob, filename string, err error) {
		if err != nil || uploaded == nil || uploaded.SHA256 != "abc123" {
			t.Fatalf("unexpected callback payload: up=%+v err=%v", uploaded, err)
		}
		gotName = filename
	})
	if gotName != "spec.pdf" {
		t.Fatalf("expected filename spec.pdf, got %q", gotName)
	}

	qnEd := fx.app.ensureQuickNoteEditor()
	if qnEd == nil {
		t.Fatal("expected Quick Note editor initialized")
	}

	// Comments drawer formatting button slot reserves constant layout geometry (0pt reflow on focus).
	fx.app.OpenNote(fx.richNoteID)
	fx.app.ToggleCommentsDrawer()
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()
	before, ok := tt.Find("Add a page comment…")
	if !ok {
		t.Fatal("expected comments drawer add input before focus")
	}
	fx.app.drawerNewCommentDraft = "Draft text"
	tt.Frame()
	after, ok := tt.Find("Add a page comment…")
	if !ok {
		t.Fatal("expected comments drawer add input with draft")
	}
	if before.W != after.W {
		t.Fatalf("expected 0pt horizontal reflow on comments composer when formatting slot activates: before=%.1f after=%.1f", before.W, after.W)
	}
}
