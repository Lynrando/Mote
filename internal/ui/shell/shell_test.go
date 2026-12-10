package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
)

type shellFixture struct {
	app            *App
	st             *state.AppState
	ops            *noteops.Service
	blobSvc        *blob.Service
	settings       *config.DesktopSettingsStore
	rootFolderID   string
	subFolderID    string
	richNoteID     string
	otherNoteID    string
	backlinkSrcID  string
	standaloneWBID string
	embeddedWBID   string
	cleanup        func()
}

func makeSamplePNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
	return buf.Bytes()
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out after %v waiting for: %s", timeout, desc)
}

func newShellFixture(t *testing.T) *shellFixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	cfg := config.Defaults()
	cfg.DataDir = dir

	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	localStore, err := local.New(dir)
	if err != nil {
		_ = dbStore.Close()
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(dbStore, localStore, 20<<20, filepath.Join(dir, "cache", "thumbs"), 64)
	ops := noteops.NewService(dbStore, broker)
	ops.SetRevisionInterval(0) // capture revision on every update for testing
	settings := config.NewDesktopSettingsStore(cfg)

	rootFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "工作"})
	if err != nil {
		t.Fatalf("create root folder: %v", err)
	}
	subFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "架构设计", ParentID: &rootFolder.ID})
	if err != nil {
		t.Fatalf("create sub folder: %v", err)
	}

	coverBytes := makeSamplePNG(t, 32, 24, color.RGBA{R: 58, G: 133, B: 247, A: 255})
	uploaded, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(coverBytes), nil, nil)
	if err != nil {
		t.Fatalf("blob upload: %v", err)
	}

	otherNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "GPU 渲染引擎说明",
		Content:  "使用 MyGo 原生绘制管线实现零 WebView 渲染。",
		FolderID: &rootFolder.ID,
		Tags:     []string{"图形学"},
	})
	if err != nil {
		t.Fatalf("create other note: %v", err)
	}

	embeddedWB, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:      "内嵌架构草图",
		IsEmbedded: model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("create embedded wb: %v", err)
	}

	richDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 1},
				"content": []any{map[string]any{"type": "text", "text": "核心设计概览"}},
			},
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "本文包含公式与双链引用 "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId":  otherNote.ID,
						"label":     otherNote.Title,
						"rawTarget": otherNote.Title,
					}},
					map[string]any{"type": "text", "text": "。"},
				},
			},
			map[string]any{
				"type": "moteImage",
				"attrs": map[string]any{
					"sha256":  uploaded.SHA256,
					"caption": "纯原生 GPU 架构封面",
				},
			},
			map[string]any{
				"type": "moteWhiteboard",
				"attrs": map[string]any{
					"whiteboardId": embeddedWB.ID,
					"title":        embeddedWB.Title,
					"height":       220,
				},
			},
		},
	}
	richJSON, _ := json.Marshal(richDoc)
	richNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Mote 原生桌面总纲",
		ContentJSON: richJSON,
		FolderID:    &subFolder.ID,
		Tags:        []string{"架构", "原生GPU"},
		Pinned:      model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("create rich note: %v", err)
	}

	// Trigger a revision update so Version History has at least one snapshot!
	updatedTitle := "Mote 原生桌面总纲（修订版）"
	if _, err := ops.UpdateNote(ctx, richNote.ID, noteops.UpdateNoteInput{Title: &updatedTitle}); err != nil {
		t.Fatalf("update rich note for revision: %v", err)
	}

	// Incoming backlink note pointing to richNote
	blDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "详细方案参考 "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId":  richNote.ID,
						"label":     updatedTitle,
						"rawTarget": updatedTitle,
					}},
				},
			},
		},
	}
	blJSON, _ := json.Marshal(blDoc)
	backlinkSrc, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "周会讨论记录",
		ContentJSON: blJSON,
		FolderID:    &rootFolder.ID,
	})
	if err != nil {
		t.Fatalf("create backlink src: %v", err)
	}

	// Standalone whiteboard attaching richNote (appears in sidebar tree & richNote's backlinks)
	sampleScene := whiteboard.Scene{
		Version:  whiteboard.SceneVersion,
		Viewport: whiteboard.Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []whiteboard.Element{
			{
				ID:          "el-nc-1",
				Type:        whiteboard.ElementNoteCard,
				X:           100,
				Y:           100,
				Width:       280,
				Height:      160,
				NoteID:      richNote.ID,
				DisplayMode: whiteboard.NoteCardCompact,
			},
		},
	}
	sceneBytes, _ := json.Marshal(sampleScene)
	standaloneWB, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:     "系统架构白板",
		FolderID:  &rootFolder.ID,
		SceneJSON: sceneBytes,
	})
	if err != nil {
		t.Fatalf("create standalone wb: %v", err)
	}
	xVal, yVal := 100.0, 100.0
	if _, err := ops.AttachNoteToWhiteboard(ctx, standaloneWB.ID, noteops.AttachNoteToWhiteboardInput{
		NoteID:      richNote.ID,
		X:           &xVal,
		Y:           &yVal,
		DisplayMode: "compact",
	}); err != nil {
		t.Fatalf("attach note to whiteboard: %v", err)
	}

	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.ThemeMode = contracts.ThemeLight
		// Pin sidebar docked for legacy two-pane shell tests; default collapsed + hover-floating
		// behavior is verified directly in TestFloatingHoverSidebarDefaultPeekGraceAndPin.
		p.SidebarCollapsed = false
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	app := NewApp(st)
	cleanup := func() {
		app.Close()
		st.Close()
		_ = dbStore.Close()
	}

	return &shellFixture{
		app:            app,
		st:             st,
		ops:            ops,
		blobSvc:        blobSvc,
		settings:       settings,
		rootFolderID:   rootFolder.ID,
		subFolderID:    subFolder.ID,
		richNoteID:     richNote.ID,
		otherNoteID:    otherNote.ID,
		backlinkSrcID:  backlinkSrc.ID,
		standaloneWBID: standaloneWB.ID,
		embeddedWBID:   embeddedWB.ID,
		cleanup:        cleanup,
	}
}

// --- 1. P0 Stability Test: Blank-Paper Click -> Typing -> Autosave -> SSE Guard -> Slash Menu Click ---

func TestEditorSlashMenuAutosaveAndFocusStability(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	// Start real in-process event broker loop so every ops.UpdateNote delivers ChangeEvent -> App.onWorkspaceChangeEvent!
	fx.st.Start(context.Background())

	fx.app.CreateNoteAndOpen(nil)
	noteID := fx.app.CurrentTarget().ID
	if noteID == "" {
		t.Fatal("expected active note ID after CreateNoteAndOpen")
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Click blank paper surface below the first empty paragraph -> must focus body paragraph!
	tt.ClickAt(780, 540)
	tt.Frame()
	tt.Frame()

	tt.Type("hello")
	tt.Frame()

	gotJSON := string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, "hello") {
		t.Fatalf("expected blank-paper click to focus body paragraph and accept 'hello', got JSON: %s", gotJSON)
	}

	// 2. Wait >700ms debounced autosave -> persists to SQLite WAL -> noteExtVer MUST remain 0!
	time.Sleep(720 * time.Millisecond)
	waitUntil(t, 2*time.Second, "first autosave to persist 'hello'", func() bool {
		fx.app.mu.Lock()
		idle := !fx.app.noteDirty && !fx.app.noteSaving && fx.app.noteSavingCount == 0
		fx.app.mu.Unlock()
		if !idle {
			return false
		}
		detail, err := fx.ops.GetNote(context.Background(), noteID)
		return err == nil && detail != nil && strings.Contains(string(detail.ContentJSON), "hello")
	})
	time.Sleep(60 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	if fx.app.noteExtVer != 0 {
		t.Fatalf("expected autosave NOT to self-trigger external reload, but noteExtVer=%d", fx.app.noteExtVer)
	}

	// Continue typing WITHOUT clicking again -> focus must remain intact!
	tt.Type(" world")
	tt.Frame()

	gotJSON = string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, "hello world") {
		t.Fatalf("expected uninterrupted typing after autosave to yield 'hello world', got JSON: %s", gotJSON)
	}

	// 3. Type " /" to open Mote slash menu and REAL-CLICK "Heading 1" -> zero panic & converts to H1!
	tt.Type(" /")
	tt.Frame()
	if !tt.HasText("Heading 1") {
		t.Fatalf("expected SlashMenu to open and render 'Heading 1' (texts=%v)", tt.Texts())
	}
	if err := tt.Click("Heading 1"); err != nil {
		t.Fatalf("Click SlashMenu 'Heading 1' failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	tt.Type("核心标题")
	tt.Frame()

	gotJSON = string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, `"type":"heading"`) || !strings.Contains(gotJSON, `"level":1`) {
		t.Fatalf("expected block to convert to H1 heading after clicking 'Heading 1', got JSON: %s", gotJSON)
	}
	if !strings.Contains(gotJSON, "hello world") || !strings.Contains(gotJSON, "核心标题") {
		t.Fatalf("expected H1 heading to keep existing + newly typed text, got JSON: %s", gotJSON)
	}

	// Press Enter -> insert "/Two" -> click "Two columns" -> type inside left column.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("/Two")
	tt.Frame()
	if !tt.HasText("Two columns") {
		t.Fatalf("expected filtered SlashMenu to show 'Two columns' (texts=%v)", tt.Texts())
	}
	if err := tt.Click("Two columns"); err != nil {
		t.Fatalf("Click SlashMenu 'Two columns' failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	tt.Type("左栏正文")
	tt.Frame()
	gotJSON = string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, `"type":"columnList"`) || !strings.Contains(gotJSON, "左栏正文") {
		t.Fatalf("expected columnList with '左栏正文', got JSON: %s", gotJSON)
	}

	// Wait for autosave to settle and confirm noteExtVer is still 0.
	time.Sleep(720 * time.Millisecond)
	waitUntil(t, 2*time.Second, "final autosave to persist heading and columnList", func() bool {
		fx.app.mu.Lock()
		idle := !fx.app.noteDirty && !fx.app.noteSaving && fx.app.noteSavingCount == 0
		fx.app.mu.Unlock()
		if !idle {
			return false
		}
		detail, err := fx.ops.GetNote(context.Background(), noteID)
		if err != nil || detail == nil {
			return false
		}
		s := string(detail.ContentJSON)
		return strings.Contains(s, `"type":"heading"`) && strings.Contains(s, `"type":"columnList"`)
	})
	time.Sleep(60 * time.Millisecond)
	tt.Frame()
	if fx.app.noteExtVer != 0 {
		t.Fatalf("expected zero self-triggered reloads across editing session, got noteExtVer=%d", fx.app.noteExtVer)
	}

	// 4. Genuine external CLI/MCP edit MUST still reload seamlessly into active editor!
	extTitle := "外部 CLI 更新标题"
	extContent := "这是来自 MCP/CLI 的外部更新内容。"
	if _, err := fx.ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
		Title:   &extTitle,
		Content: &extContent,
	}); err != nil {
		t.Fatalf("external ops.UpdateNote failed: %v", err)
	}
	waitUntil(t, 2*time.Second, "external UpdateNote to reload active editor", func() bool {
		tt.Frame()
		return fx.app.noteExtVer > 0 && strings.Contains(string(fx.app.noteEditor.GetDocumentJSON()), "外部更新内容")
	})
	if fx.app.noteTitle != extTitle {
		t.Fatalf("expected app.noteTitle to reload to %q, got %q", extTitle, fx.app.noteTitle)
	}
}

func TestFlushActiveNoteDoesNotSelfTriggerReload(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	fx.st.Start(context.Background())

	fx.app.CreateNoteAndOpen(nil)
	noteID := fx.app.CurrentTarget().ID

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	doc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "flush safety payload"}},
			},
		},
	}
	raw, _ := json.Marshal(doc)
	fx.app.scheduleNoteSave(noteID, "手动刷新标题 ", raw)
	fx.app.flushActiveNote()

	time.Sleep(80 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	if fx.app.noteExtVer != 0 {
		t.Fatalf("expected flushActiveNote NOT to self-trigger reload, got noteExtVer=%d", fx.app.noteExtVer)
	}
	detail, err := fx.ops.GetNote(context.Background(), noteID)
	if err != nil || detail == nil {
		t.Fatalf("GetNote after flush: %v", err)
	}
	if detail.Title != "手动刷新标题" || !strings.Contains(string(detail.ContentJSON), "flush safety payload") {
		t.Fatalf("expected flushed note in DB, got title=%q json=%s", detail.Title, string(detail.ContentJSON))
	}
}

// --- 2. Sidebar Toggle, Unified Whiteboard Open, Light & Dark Renders ---

func TestSidebarToggleUnifiedWhiteboardAndDarkMode(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	// Expand root folder in sidebar so nested notes and standalone whiteboards appear together.
	fx.app.folderOpen[fx.rootFolderID] = true
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Tags") || !tt.HasText("Workspace") || !tt.HasText("Settings") {
		t.Fatalf("expected Unified Workspace sidebar rows (Tags, Workspace, Settings), texts=%v", tt.Texts())
	}
	if !tt.HasText("系统架构白板") || !tt.HasText("GPU 渲染引擎说明") {
		t.Fatalf("expected unified folder tree with both whiteboard and note, texts=%v", tt.Texts())
	}

	// Open unified whiteboard directly from sidebar!
	if err := tt.Click("系统架构白板"); err != nil {
		t.Fatalf("Click whiteboard in sidebar failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fx.app.CurrentRoute() != RouteWhiteboard || fx.app.CurrentTarget().ID != fx.standaloneWBID {
		t.Fatalf("expected RouteWhiteboard(%s), got route=%v target=%+v", fx.standaloneWBID, fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}

	// Toggle sidebar via ⌘\
	tt.Key(ui.Cmd, ui.KeyBackslash)
	tt.Frame()
	if !fx.st.Prefs().SidebarCollapsed {
		t.Fatal("expected Cmd+\\ to collapse sidebar")
	}
	tt.Key(ui.Cmd, ui.KeyBackslash)
	tt.Frame()
	if fx.st.Prefs().SidebarCollapsed {
		t.Fatal("expected second Cmd+\\ to expand sidebar")
	}

	// Toggle Dark Mode via ⌃⌘D and render cleanly in Dark mode
	tt.Key(ui.Ctrl|ui.Cmd, ui.KeyD)
	tt.Frame()
	if !theme.Dark() {
		t.Fatal("expected Ctrl+Cmd+D to switch into Dark mode")
	}
	tt.Frame()

	// Switch back to Light mode cleanly
	tt.Key(ui.Ctrl|ui.Cmd, ui.KeyD)
	tt.Frame()
	if theme.Dark() {
		t.Fatal("expected second Ctrl+Cmd+D to return to Light mode")
	}
}

// --- 3. ⌘K / ⌘J Command & Search Palette + Esc Layered Dismiss ---

func TestCommandSearchAndEscLayeredDismiss(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Open Search via ⌘K
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !fx.app.CommandSearchOpen() {
		t.Fatal("expected Cmd+K to open search dialog")
	}

	// Query matching a note, heading, folder, and whiteboard
	fx.app.searchQuery = "核心设计"
	tt.Frame()
	if !tt.HasText("核心设计概览") {
		t.Fatalf("expected heading match '核心设计概览' in search dialog, texts=%v", tt.Texts())
	}

	fx.app.searchQuery = "架构"
	tt.Frame()
	if !tt.HasText("系统架构白板") || !tt.HasText("架构设计") {
		t.Fatalf("expected unified whiteboard + folder hits for '架构', texts=%v", tt.Texts())
	}

	// Esc dismisses dialog
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.CommandSearchOpen() {
		t.Fatal("expected Esc to dismiss search dialog")
	}

	// 2. Open Search via ⌘J as well
	tt.Key(ui.Cmd, ui.KeyJ)
	tt.Frame()
	if !fx.app.CommandSearchOpen() {
		t.Fatal("expected Cmd+J to open search dialog")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 3. Verify layered Esc order: front Toaster -> open menu -> dialog -> Settings return!
	fx.app.OpenSettings()
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("expected RouteSettings to be active")
	}
	fx.app.ToastInfo("测试提示")
	tt.Frame()
	if fx.app.Toaster().Count() == 0 {
		t.Fatal("expected active toast")
	}

	// First Esc dismisses front toast while remaining in Settings!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("expected first Esc to dismiss front toast BEFORE leaving Settings")
	}

	// Second Esc returns from Settings to workspace!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.SettingsOpen() {
		t.Fatal("expected second Esc to leave Settings and return to workspace")
	}
}

// --- 4. Backlinks & Outlinks Card ---

func TestBacklinksAndOutlinksCard(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenNote(fx.richNoteID)
	// Collapse the sidebar so Backlinks card collapse assertions don't match auto-expanded sibling notes in the Sidebar tree.
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = true })
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// richNote has 2 incoming references (周会讨论记录 + 系统架构白板) and 1 outgoing reference (GPU 渲染引擎说明).
	if !tt.HasText("Backlinks (2)") || !tt.HasText("References (1)") {
		t.Fatalf("expected backlinks card tabs 'Backlinks (2)' and 'References (1)', texts=%v", tt.Texts())
	}
	if !tt.HasText("周会讨论记录") || !tt.HasText("系统架构白板") || !tt.HasText("Canvas") {
		t.Fatalf("expected incoming note and whiteboard with 'Canvas' badge, texts=%v", tt.Texts())
	}

	// Switch to References (1)
	if err := tt.Click("References (1)"); err != nil {
		t.Fatalf("click References tab failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("GPU 渲染引擎说明") {
		t.Fatalf("expected outgoing link 'GPU 渲染引擎说明', texts=%v", tt.Texts())
	}

	// Collapse backlinks card -> stays full-width with header tabs intact, hides body items.
	if err := tt.Click("Collapse references"); err != nil {
		t.Fatalf("click collapse backlinks button failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Backlinks (2)") || !tt.HasText("References (1)") {
		t.Fatalf("expected same-width collapsed header tabs to remain visible, texts=%v", tt.Texts())
	}
	if tt.HasText("GPU 渲染引擎说明") {
		t.Fatalf("expected body list hidden when collapsed, texts=%v", tt.Texts())
	}

	// Clicking a tab while collapsed auto-expands and switches to that tab.
	if err := tt.Click("Backlinks (2)"); err != nil {
		t.Fatalf("click tab while collapsed failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("周会讨论记录") {
		t.Fatalf("expected clicking tab while collapsed to auto-expand backlinks list, texts=%v", tt.Texts())
	}

	// Collapse again and expand via chevron toggle.
	if err := tt.Click("Collapse references"); err != nil {
		t.Fatalf("click collapse again failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Expand references"); err != nil {
		t.Fatalf("click expand chevron failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("周会讨论记录") {
		t.Fatalf("expected expanded backlinks list after clicking chevron, texts=%v", tt.Texts())
	}
}

// --- 5. DocMenu, PageWidth, DocInfo, History Slide-Over Drawer, Delete+Undo ---

func TestDocMenuDocInfoAndHistoryDrawer(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenNote(fx.richNoteID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Open docmenu via topbar "…" button
	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("click topbar More actions failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Find in page") || !tt.HasText("Version history") || !tt.HasText("Move to Trash") {
		t.Fatalf("expected streamlined docmenu items, texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Open Version history right-docked drawer
	fx.app.OpenHistory(fx.richNoteID)
	tt.Frame()
	tt.Frame()
	if !fx.app.HistoryOpen() {
		t.Fatal("expected History drawer to be open")
	}
	if !tt.HasText("Version history") || !tt.HasText("Restore this version") || !tt.HasText("Back to current") {
		t.Fatalf("expected history drawer + in-place preview banner, texts=%v", tt.Texts())
	}

	// Restore selected historical version (reverts title back to pre-revision title!)
	if err := tt.Click("Restore this version"); err != nil {
		t.Fatalf("click Restore this version failed: %v", err)
	}
	tt.Frame()
	if fx.app.HistoryOpen() {
		t.Fatal("expected history drawer to close after restore")
	}
	if fx.app.noteTitle != "Mote 原生桌面总纲" {
		t.Fatalf("expected restored title 'Mote 原生桌面总纲', got %q", fx.app.noteTitle)
	}

	// Test CopyNoteMarkdown and ExportNoteMarkdown
	var exportedName string
	var exportedBytes []byte
	fx.app.SetSaveFileFunc(func(defaultName string, data []byte, _ string, _ []string) (string, error) {
		exportedName = defaultName
		exportedBytes = append([]byte(nil), data...)
		return "/tmp/" + defaultName, nil
	})
	fx.app.ExportNoteMarkdown(fx.richNoteID)
	if !strings.HasSuffix(exportedName, ".md") || len(exportedBytes) == 0 {
		t.Fatalf("expected markdown export, got name=%q len=%d", exportedName, len(exportedBytes))
	}

	// Test soft delete + undo restore
	fx.app.DeleteNoteToTrash(fx.otherNoteID)
	tt.Frame()
	if _, ok := fx.st.FindNote(fx.otherNoteID); ok {
		t.Fatal("expected deleted note to be removed from active notes")
	}
	fx.app.RestoreNote(fx.otherNoteID)
	if _, ok := fx.st.FindNote(fx.otherNoteID); !ok {
		t.Fatal("expected RestoreNote to bring note back to active notes")
	}
}

// --- 6. Floating Quick Note Window ---

func TestQuickNoteViewSavesAndCloses(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	closed := false
	fx.app.SetQuickNoteCloser(func() { closed = true })

	tt := ui.NewTesterWith(fx.app.QuickNoteView, 560, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if !tt.HasText("Workspace") || !tt.HasText("Save") || !tt.HasText("Save & New") {
		t.Fatalf("expected redesigned QuickNoteView chrome, texts=%v", tt.Texts())
	}

	fx.app.qnTitle = "随手记灵感"
	fx.app.setQuickNoteBodyMarkdown("记录一条 **Markdown** 想法。")
	tt.Frame()

	// Add inline tags via borderless + Tag pill trigger.
	if err := tt.Click("Add tag"); err != nil {
		t.Fatalf("click Quick Note Add tag trigger failed: %v", err)
	}
	tt.Frame()
	tt.Type("灵感, 随手记")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.HasText("#灵感") || !tt.HasText("#随手记") {
		t.Fatalf("expected Quick Note tag chips '#灵感' and '#随手记', texts=%v", tt.Texts())
	}

	// Render in dark mode too to verify zero panics
	fx.app.SetThemeMode(contracts.ThemeDark)
	tt.Frame()

	if err := tt.Click("Save"); err != nil {
		t.Fatalf("click Quick Note Save failed: %v", err)
	}
	tt.Frame()

	if !closed {
		t.Fatal("expected QuickNoteCloser to fire after saving")
	}

	res, err := fx.ops.SearchDetailed(context.Background(), "随手记灵感", 5)
	if err != nil || res == nil || len(res.Results) == 0 {
		t.Fatalf("expected saved Quick Note in SQLite, err=%v res=%+v", err, res)
	}
	saved, err := fx.ops.GetNote(context.Background(), res.Results[0].ID)
	if err != nil || saved == nil {
		t.Fatalf("GetNote saved quick note: %v", err)
	}
	if len(saved.Tags) != 2 {
		t.Fatalf("expected 2 parsed tags on saved Quick Note, got %v", saved.Tags)
	}
}

// --- 7. Onboarding Hook & Replay ---

func TestOnboardingHookAndReplay(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer dbStore.Close()
	broker := events.NewBroker()
	ops := noteops.NewService(dbStore, broker)
	st := state.New(state.Deps{DataDir: dir, NoteOps: ops, Broker: broker})
	defer st.Close()
	_ = st.Refresh(ctx)

	app := NewApp(st)
	defer app.Close()

	tt := ui.NewTesterWith(app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if !app.shouldShowOnboarding() || !tt.HasText("Mote") || !tt.HasText("Next "+design.FormatShortcut("↵")) {
		t.Fatalf("expected fresh empty workspace to show onboarding Step 1, texts=%v", tt.Texts())
	}

	if err := tt.Click("Next " + design.FormatShortcut("↵")); err != nil {
		t.Fatalf("click Next ↵ failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Bring your existing notes") || !tt.HasText("Get started "+design.FormatShortcut("↵")) {
		t.Fatalf("expected onboarding Step 2 after Next ↵, texts=%v", tt.Texts())
	}

	if err := tt.Click("Get started " + design.FormatShortcut("↵")); err != nil {
		t.Fatalf("click Get started ↵ failed: %v", err)
	}
	tt.Frame()
	if app.shouldShowOnboarding() || !st.Prefs().OnboardingCompleted {
		t.Fatal("expected onboarding to complete and persist OnboardingCompleted=true")
	}

	// ReplayOnboarding triggers onboarding again at Step 1
	app.ReplayOnboarding()
	tt.Frame()
	if !app.shouldShowOnboarding() || !tt.HasText("Mote") || !tt.HasText("Next "+design.FormatShortcut("↵")) {
		t.Fatalf("expected ReplayOnboarding to display onboarding Step 1, texts=%v", tt.Texts())
	}
}

func TestNoteTitleBodyAndBacklinksColumnAlignment(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenNote(fx.richNoteID)

	tt := ui.NewTesterWith(fx.app.MainView, 1480, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	for _, tc := range []struct {
		name      string
		pageWidth string
		wantColW  float32
	}{
		{"standard", state.PageWidthStandard, NoteStandardMaxW},
		{"wide", state.PageWidthWide, NoteWideMaxW},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx.app.SetPageWidth(tc.pageWidth)
			// Render two frames so scroll container Bounds().W settles and sideW gutters compute.
			tt.Frame()
			tt.Frame()

			var (
				titleRect    ui.Rect
				headingRect  ui.Rect
				paraRect     ui.Rect
				backTabRect  ui.Rect
				foundTitle   bool
				foundHeading bool
				foundPara    bool
				foundBackTab bool
			)
			for _, node := range tt.AccessAll() {
				switch {
				case !foundTitle && node.Name == "Document title":
					titleRect = node.Bounds
					foundTitle = true
				case !foundHeading && node.Name == "heading":
					headingRect = node.Bounds
					foundHeading = true
				case !foundPara && node.Name == "paragraph":
					paraRect = node.Bounds
					foundPara = true
				case !foundBackTab && strings.HasPrefix(node.Name, "Backlinks ("):
					backTabRect = node.Bounds
					foundBackTab = true
				}
			}
			if !foundTitle || !foundHeading || !foundPara || !foundBackTab {
				t.Fatalf("%s: missing layout nodes (title=%v heading=%v para=%v backlinks=%v)",
					tc.name, foundTitle, foundHeading, foundPara, foundBackTab)
			}

			if diff := math.Abs(float64(titleRect.X - headingRect.X)); diff > 1.0 {
				t.Fatalf("%s: title left edge (%.2f) misaligned with H1 body text left edge (%.2f), diff=%.2f",
					tc.name, titleRect.X, headingRect.X, diff)
			}
			if diff := math.Abs(float64(titleRect.X - paraRect.X)); diff > 1.0 {
				t.Fatalf("%s: title left edge (%.2f) misaligned with paragraph body text left edge (%.2f), diff=%.2f",
					tc.name, titleRect.X, paraRect.X, diff)
			}
			if diff := math.Abs(float64(titleRect.W - headingRect.W)); diff > 1.0 {
				t.Fatalf("%s: title width (%.2f) != H1 body width (%.2f), diff=%.2f",
					tc.name, titleRect.W, headingRect.W, diff)
			}
			if diff := math.Abs(float64(titleRect.W - tc.wantColW)); diff > 1.0 {
				t.Fatalf("%s: title width = %.2f, want %.2f", tc.name, titleRect.W, tc.wantColW)
			}

			// Transparent structured in-flow backlinks section aligns its left edge directly with Title & Body (0.0pt delta).
			if diff := math.Abs(float64(titleRect.X - backTabRect.X)); diff > 1.0 {
				t.Fatalf("%s: title left edge (%.2f) misaligned with backlinks section left edge (%.2f), diff=%.2f",
					tc.name, titleRect.X, backTabRect.X, diff)
			}
		})
	}
}

func TestCollapsedSidebarTopbarTrafficLightClearance(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	// Collapse sidebar and verify expand button sits cleanly past macOS traffic lights (window X >= 90).
	fx.app.ToggleSidebar()
	tt := ui.NewTesterWith(fx.app.MainView, 1240, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
	tt.Frame()
	tt.Frame()

	var expandBounds ui.Rect
	found := false
	for _, n := range tt.AccessAll() {
		if strings.Contains(n.Name, "侧栏") || strings.Contains(strings.ToLower(n.Name), "sidebar") {
			expandBounds = n.Bounds
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected expand-sidebar button when sidebar is collapsed, nodes=%v", tt.Texts())
	}
	if expandBounds.X < 90 {
		t.Fatalf("expected expand-sidebar button X >= 90 (clear of macOS traffic lights), got %.1f", expandBounds.X)
	}
}

func TestUnified48ptSidebarAndTopBarHeaderAlignment(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	defer theme.SetSurface(theme.SurfaceGlass)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	for _, preset := range []struct {
		name string
		mat  theme.SurfacePreset
	}{
		{"glass", theme.SurfaceGlass},
	} {
		t.Run(preset.name, func(t *testing.T) {
			fx.app.SetSurfaceMaterial(preset.mat)
			_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
				p.SidebarCollapsed = false
			})
			fx.app.OpenHome()
			// Two frames so layoutMetrics capture settled Bounds() from the previous frame.
			tt.Frame()
			tt.Frame()

			metrics := fx.app.layoutMetrics()
			if diff := math.Abs(float64(metrics.sbHeaderRect.H - 54)); diff > 0.01 {
				t.Fatalf("%s: sb-header height = %.2f, want 54", preset.name, metrics.sbHeaderRect.H)
			}
			if diff := math.Abs(float64(metrics.topBarRect.H - 54)); diff > 0.01 {
				t.Fatalf("%s: mote-topbar height = %.2f, want 54", preset.name, metrics.topBarRect.H)
			}
			if diff := math.Abs(float64(metrics.sbHeaderRect.Y - metrics.topBarRect.Y)); diff > 0.01 {
				t.Fatalf("%s: sb-header Y (%.2f) != mote-topbar Y (%.2f), diff=%.2f",
					preset.name, metrics.sbHeaderRect.Y, metrics.topBarRect.Y, diff)
			}
			if diff := math.Abs(float64(metrics.sbDocsHdrRect.H - 28)); diff > 0.01 {
				t.Fatalf("%s: sb-docs-header height = %.2f, want 28", preset.name, metrics.sbDocsHdrRect.H)
			}
			if diff := math.Abs(float64(metrics.sbFooterRect.H - 46)); diff > 0.01 {
				t.Fatalf("%s: sb-footer height = %.2f, want 46", preset.name, metrics.sbFooterRect.H)
			}

			sbToggleRect, ok := tt.Find("Collapse sidebar")
			if !ok {
				t.Fatalf("%s: missing 'Collapse sidebar' button", preset.name)
			}
			if diff := math.Abs(float64(sbToggleRect.W-28)) + math.Abs(float64(sbToggleRect.H-28)); diff > 0.01 {
				t.Fatalf("%s: sb-toggle size = %.2fx%.2f, want 28x28", preset.name, sbToggleRect.W, sbToggleRect.H)
			}

			// When sidebar is expanded, the duplicate topbar 'Search' pill is omitted
			// (sb-search-trigger is already visible in the sidebar); check alignment against topBarRect center
			// and verify the topbar 'Search' pill appears aligned when the sidebar collapses.
			if _, dupSearch := tt.Find("Search"); dupSearch {
				t.Fatalf("%s: expected duplicate topbar 'Search' pill hidden while sidebar is expanded", preset.name)
			}
			sbToggleCenterY := sbToggleRect.Y + sbToggleRect.H/2
			topBarCenterY := metrics.topBarRect.Y + metrics.topBarRect.H/2
			if diff := math.Abs(float64(sbToggleCenterY - topBarCenterY)); diff > 0.5 {
				t.Fatalf("%s: sb-toggle centerY (%.2f) != topbar centerY (%.2f), diff=%.2f",
					preset.name, sbToggleCenterY, topBarCenterY, diff)
			}

			tagsRowRect, ok := tt.Find("Tags")
			if !ok {
				t.Fatalf("%s: missing sidebar 'Tags' row", preset.name)
			}
			if diff := math.Abs(float64(tagsRowRect.H - 32)); diff > 0.01 {
				t.Fatalf("%s: sidebar Tags row height = %.2f, want 32 (SBRowH)", preset.name, tagsRowRect.H)
			}

			// Collapse sidebar -> topbar 'Search' pill appears and aligns vertically with the header band.
			fx.app.ToggleSidebar()
			tt.Frame()
			tt.Frame()
			searchPillRect, ok := tt.Find("Search")
			if !ok {
				t.Fatalf("%s: expected topbar 'Search' pill visible when sidebar is collapsed", preset.name)
			}
			topPillCenterY := searchPillRect.Y + searchPillRect.H/2
			if diff := math.Abs(float64(sbToggleCenterY - topPillCenterY)); diff > 0.5 {
				t.Fatalf("%s: sb-toggle centerY (%.2f) != collapsed topbar Search pill centerY (%.2f), diff=%.2f",
					preset.name, sbToggleCenterY, topPillCenterY, diff)
			}
			fx.app.ToggleSidebar()
			tt.Frame()
		})
	}
}

func TestIssue27CompactSidebarDefaultMinAndPersistedWidths(t *testing.T) {
	// 1. Fresh workspace opens at compact 220pt sidebar width.
	dir := t.TempDir()
	stFresh := state.New(state.Deps{DataDir: dir})
	defer stFresh.Close()
	_ = stFresh.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.SidebarCollapsed = false
	})

	appFresh := NewApp(stFresh)
	defer appFresh.Close()
	if appFresh.sidebarWidth != 220 {
		t.Fatalf("fresh NewApp sidebarWidth = %.1f, want 220", appFresh.sidebarWidth)
	}

	ttFresh := ui.NewTesterWith(appFresh.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttFresh.Frame()
	ttFresh.Frame()
	if diff := math.Abs(float64(appFresh.layoutMetrics().sbHeaderRect.W - 220)); diff > 1.5 {
		t.Fatalf("fresh rendered sb-header width = %.2f, want ~220", appFresh.layoutMetrics().sbHeaderRect.W)
	}

	// 2. Minimum resize clamp is 180pt (never snaps back to 240 or 280).
	if got := clampSidebarWidthForWindow(120, 1280); got != 180 {
		t.Fatalf("clampSidebarWidthForWindow(120, 1280) = %.1f, want 180", got)
	}
	if got := clampSidebarWidthForWindow(180, 1280); got != 180 {
		t.Fatalf("clampSidebarWidthForWindow(180, 1280) = %.1f, want 180", got)
	}

	// 3. Persisted custom widths (e.g. 195pt, 180pt, 260pt) are respected on NewApp and across frames.
	for _, customW := range []float32{195, 180, 260} {
		customDir := t.TempDir()
		prefs := state.DefaultUIPrefs()
		prefs.OnboardingCompleted = true
		prefs.SidebarWidth = customW
		if err := state.SaveUIPrefs(customDir, prefs); err != nil {
			t.Fatalf("SaveUIPrefs(%.0f): %v", customW, err)
		}
		stCustom := state.New(state.Deps{DataDir: customDir})
		appCustom := NewApp(stCustom)
		if appCustom.sidebarWidth != customW {
			appCustom.Close()
			stCustom.Close()
			t.Fatalf("persisted SidebarWidth %.0f overridden on NewApp: got %.1f", customW, appCustom.sidebarWidth)
		}
		ttCustom := ui.NewTesterWith(appCustom.MainView, 1280, 840, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		ttCustom.Frame()
		ttCustom.Frame()
		if appCustom.sidebarWidth != customW {
			appCustom.Close()
			stCustom.Close()
			t.Fatalf("persisted SidebarWidth %.0f drifted after MainView frames: got %.1f", customW, appCustom.sidebarWidth)
		}
		appCustom.Close()
		stCustom.Close()
	}
}

func TestIssue27UnifiedPageScrollTransparentBacklinksAndTitleFocusHandoff(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	defer func() {
		theme.SetSurface(theme.SurfaceGlass)
		theme.SetDark(false)
	}()

	// Create a long multi-paragraph note with outgoing + incoming links so we can verify:
	// (a) Title, body blocks, and Backlinks all live inside the unified full-page scroll flow
	// (b) Backlinks is NOT sticky/docked to the bottom on long notes, and scrolls cleanly into view
	// (c) Backlinks background is 100% transparent (zero strip/box mismatch in Glass/Minimal Light/Dark)
	// (d) Enter/Down in Title <-> Up at block 0 line 1 focus handoff works seamlessly.
	var blocks []any
	for i := 1; i <= 32; i++ {
		text := "Paragraph line content for unified scroll verification."
		if i == 1 {
			text = "FirstLineText"
		}
		if i == 2 {
			blocks = append(blocks, map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "Outgoing reference to "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId":  fx.otherNoteID,
						"label":     "GPU 渲染引擎说明",
						"rawTarget": "GPU 渲染引擎说明",
					}},
				},
			})
			continue
		}
		blocks = append(blocks, map[string]any{
			"type":    "paragraph",
			"content": []any{map[string]any{"type": "text", "text": text}},
		})
	}
	longJSON, _ := json.Marshal(map[string]any{"type": "doc", "content": blocks})
	longNote, err := fx.ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:       "UnifiedScrollTitle",
		ContentJSON: longJSON,
	})
	if err != nil {
		t.Fatalf("create long note: %v", err)
	}
	// Create an incoming backlink to longNote
	inJSON, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId":  longNote.ID,
						"label":     longNote.Title,
						"rawTarget": longNote.Title,
					}},
				},
			},
		},
	})
	if _, err := fx.ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:       "IncomingRefSource",
		ContentJSON: inJSON,
	}); err != nil {
		t.Fatalf("create incoming ref note: %v", err)
	}
	if err := fx.st.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	fx.app.OpenNote(longNote.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	findNode := func(pred func(name string) bool) (ui.Rect, bool) {
		for _, n := range tt.AccessAll() {
			if pred(n.Name) {
				return n.Bounds, true
			}
		}
		return ui.Rect{}, false
	}

	titleBefore, okTitle := findNode(func(name string) bool { return name == "Document title" })
	if !okTitle {
		t.Fatal("expected Document title node")
	}
	backTabBefore, okBack := findNode(func(name string) bool { return strings.HasPrefix(name, "Backlinks (") })
	if !okBack {
		t.Fatal("expected Backlinks tab node in accessibility tree")
	}
	// Because the note has 32 paragraphs on a 760pt window, Backlinks MUST sit in-flow below the fold (>760pt),
	// NOT docked/sticky inside the visible viewport!
	if backTabBefore.Y < 760 {
		t.Fatalf("expected Backlinks section to sit in-flow below 760pt viewport on long note, got Y=%.1f", backTabBefore.Y)
	}

	// Scroll down inside the note canvas -> Title MUST scroll UP with the document, and Backlinks MUST scroll UP into view!
	tt.Scroll(760, 420, 0, 1400)
	tt.Frame()
	tt.Frame()

	titleAfter, okTitleAfter := findNode(func(name string) bool { return name == "Document title" })
	if okTitleAfter && titleAfter.Y >= titleBefore.Y-100 {
		t.Fatalf("expected Document title to scroll up with document body: before Y=%.1f, after Y=%.1f", titleBefore.Y, titleAfter.Y)
	}
	backTabAfter, okBackAfter := findNode(func(name string) bool { return strings.HasPrefix(name, "Backlinks (") })
	if !okBackAfter || backTabAfter.Y >= backTabBefore.Y-200 || backTabAfter.Y > 720 {
		t.Fatalf("expected Backlinks section to scroll into viewport at bottom of document: before Y=%.1f, after Y=%.1f",
			backTabBefore.Y, backTabAfter.Y)
	}

	// Scroll back to top and test Title <-> Block 0 focus handoff (Down, Up, Enter).
	tt.Scroll(760, 420, 0, -2000)
	fx.app.noteFocusRequest = true
	tt.Frame()
	tt.Frame()

	// Press Down arrow in Document title -> focus lands at offset 0 of block 0!
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Type("A")
	tt.Frame()
	if gotJSON := string(fx.app.noteEditor.GetDocumentJSON()); !strings.Contains(gotJSON, "AFirstLineText") {
		t.Fatalf("expected Down from Title + typing 'A' to insert at offset 0 of first block, got JSON: %s", gotJSON)
	}

	// Move caret back to offset 0 (Left arrow) and press Up arrow -> jumps straight back into Document title!
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	tt.Frame()
	tt.Type("!")
	tt.Frame()
	if !strings.Contains(fx.app.noteTitle, "!") {
		t.Fatalf("expected Up at block 0 line 1 to focus Document title and accept '!', got noteTitle=%q", fx.app.noteTitle)
	}

	// Press Enter in Document title -> focus lands at offset 0 of block 0 again!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("B")
	tt.Frame()
	if gotJSON := string(fx.app.noteEditor.GetDocumentJSON()); !strings.Contains(gotJSON, "BAFirstLineText") {
		t.Fatalf("expected Enter from Title + typing 'B' to insert at offset 0 of first block, got JSON: %s", gotJSON)
	}

	// Verify pixel-level transparency (zero opaque card/strip mismatch) on short note `richNoteID`
	// across Minimal Light & Dark modes (uniform canvas surface).
	fx.app.OpenNote(fx.richNoteID)
	fx.app.SetSurfaceMaterial(theme.SurfaceGlass)
	for _, mode := range []contracts.ThemeMode{contracts.ThemeLight, contracts.ThemeDark} {
		fx.app.SetThemeMode(mode)
		tt.Frame()
		tt.Frame()

		btRect, ok := findNode(func(name string) bool { return strings.HasPrefix(name, "Backlinks (") })
		if !ok {
			t.Fatalf("minimal/%s: missing Backlinks tab", mode)
		}
		img := tt.Image()
		// Sample a background pixel inside the empty gap of links-tab-bar (to the right of tabs, left of chevron)
		// and compare against the editor canvas background pixel 40pt above the backlinks divider.
		sampleX := int(btRect.X) + 320
		aboveY := int(btRect.Y) - 40
		insideBarY := int(btRect.Y + btRect.H/2)
		cAbove := img.RGBAAt(sampleX, aboveY)
		cInside := img.RGBAAt(sampleX, insideBarY)
		absU8 := func(a, b uint8) int {
			if a > b {
				return int(a - b)
			}
			return int(b - a)
		}
		if absU8(cAbove.R, cInside.R) > 3 || absU8(cAbove.G, cInside.G) > 3 || absU8(cAbove.B, cInside.B) > 3 {
			t.Fatalf("glass/%s: backlinks background pixel (%+v at %d,%d) != canvas pixel (%+v at %d,%d) — expected transparent!",
				mode, cInside, sampleX, insideBarY, cAbove, sampleX, aboveY)
		}
	}
}
