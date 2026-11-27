package shell

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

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

func TestEditorSlashMenuAutosaveAndFocusStability(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	// Start AppState's real in-process event broker loop so every ops.UpdateNote
	// delivers ChangeEvent -> App.onWorkspaceChangeEvent just like production!
	fx.st.Start(context.Background())

	// Create a blank note and open it in NoteView.
	fx.app.createBlankNoteAndOpen(nil, nil)
	noteID := fx.app.CurrentTarget().ID
	if noteID == "" {
		t.Fatal("expected active note ID after createBlankNoteAndOpen")
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Click blank paper surface below the first empty paragraph -> must auto-focus the body paragraph!
	// Sidebar is ~240px wide, workspace is x=[240..1280], title header is top ~150px;
	// y=540 is well inside the blank editor paper surface below the single empty paragraph.
	tt.ClickAt(760, 540)
	tt.Frame()
	tt.Frame()

	// Type "hello" into the focused paragraph.
	tt.Type("hello")
	tt.Frame()

	gotJSON := string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, "hello") {
		t.Fatalf("expected blank-paper click to focus body paragraph and accept 'hello', got JSON: %s", gotJSON)
	}

	// 2. Wait > 600ms debounce so real autosave persists to SQLite and publishes ChangeEvent -> SSE/broker.
	// Assert noteExtVer does NOT increment (no self-triggered external reload / resetAllRichStates!).
	time.Sleep(720 * time.Millisecond)
	waitUntil(t, 2*time.Second, "first autosave to finish and persist 'hello'", func() bool {
		fx.app.mu.Lock()
		idle := !fx.app.noteDirty && !fx.app.noteSaving && fx.app.noteSavingCount == 0
		fx.app.mu.Unlock()
		if !idle {
			return false
		}
		detail, err := fx.ops.GetNote(context.Background(), noteID)
		return err == nil && detail != nil && strings.Contains(string(detail.ContentJSON), "hello")
	})
	// Give the broker goroutine time to deliver the ChangeEvent and advance UI frames.
	time.Sleep(60 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	if fx.app.noteExtVer != 0 {
		t.Fatalf("expected autosave NOT to self-trigger external reload, but noteExtVer=%d", fx.app.noteExtVer)
	}

	// Continue typing " world" WITHOUT clicking again -> focus must still be intact!
	tt.Type(" world")
	tt.Frame()

	gotJSON = string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, "hello world") {
		t.Fatalf("expected uninterrupted typing after autosave to yield 'hello world', got JSON: %s", gotJSON)
	}

	// Wait for second autosave too and confirm noteExtVer remains 0.
	time.Sleep(720 * time.Millisecond)
	waitUntil(t, 2*time.Second, "second autosave to persist 'hello world'", func() bool {
		fx.app.mu.Lock()
		idle := !fx.app.noteDirty && !fx.app.noteSaving && fx.app.noteSavingCount == 0
		fx.app.mu.Unlock()
		if !idle {
			return false
		}
		detail, err := fx.ops.GetNote(context.Background(), noteID)
		return err == nil && detail != nil && strings.Contains(string(detail.ContentJSON), "hello world")
	})
	time.Sleep(60 * time.Millisecond)
	tt.Frame()
	if fx.app.noteExtVer != 0 {
		t.Fatalf("expected second autosave NOT to self-trigger reload, got noteExtVer=%d", fx.app.noteExtVer)
	}

	// 3. Type " /" to open SlashMenu and REAL-CLICK "标题 1" -> must NOT panic and must convert to H1!
	tt.Type(" /")
	tt.Frame()
	if !tt.HasText("标题 1") {
		t.Fatalf("expected SlashMenu to open and render '标题 1' (texts=%v)", tt.Texts())
	}
	if err := tt.Click("标题 1"); err != nil {
		t.Fatalf("Click SlashMenu '标题 1' failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	// Continue typing heading text immediately after clicking "标题 1".
	tt.Type("核心标题")
	tt.Frame()

	gotJSON = string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, `"type":"heading"`) || !strings.Contains(gotJSON, `"level":1`) {
		t.Fatalf("expected block to convert to H1 heading after clicking '标题 1', got JSON: %s", gotJSON)
	}
	if !strings.Contains(gotJSON, "hello world") || !strings.Contains(gotJSON, "核心标题") {
		t.Fatalf("expected H1 heading to contain both existing text and newly typed '核心标题', got JSON: %s", gotJSON)
	}

	// Press Enter to create a new paragraph below H1, type "/双栏", and REAL-CLICK "双栏布局".
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("/双栏")
	tt.Frame()
	if !tt.HasText("双栏布局") {
		t.Fatalf("expected filtered SlashMenu to show '双栏布局' (texts=%v)", tt.Texts())
	}
	if err := tt.Click("双栏布局"); err != nil {
		t.Fatalf("Click SlashMenu '双栏布局' failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	// Continue typing inside left column of the newly inserted columnList.
	tt.Type("左栏正文")
	tt.Frame()

	gotJSON = string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, `"type":"columnList"`) {
		t.Fatalf("expected columnList block after clicking '双栏布局', got JSON: %s", gotJSON)
	}
	if !strings.Contains(gotJSON, "左栏正文") {
		t.Fatalf("expected typing after inserting columnList to populate column paragraph, got JSON: %s", gotJSON)
	}

	// 4. Click blank paper below the trailing columnList -> must append an empty paragraph and focus it!
	// Then type "[[" to open NoteLinkMenu and REAL-CLICK an existing note!
	tt.ClickAt(760, 680)
	tt.Frame()
	tt.Frame()
	tt.Type("关联 [[GPU")
	tt.Frame()
	if !tt.HasText("GPU 渲染引擎说明") {
		t.Fatalf("expected NoteLinkMenu to show 'GPU 渲染引擎说明' (texts=%v)", tt.Texts())
	}
	if err := tt.Click("GPU 渲染引擎说明"); err != nil {
		t.Fatalf("Click NoteLinkMenu 'GPU 渲染引擎说明' failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	gotJSON = string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, `"type":"noteLink"`) || !strings.Contains(gotJSON, "GPU 渲染引擎说明") {
		t.Fatalf("expected noteLink inserted after clicking link menu item, got JSON: %s", gotJSON)
	}

	// Wait for autosave to settle and verify full content persisted in SQLite with zero self-reload!
	time.Sleep(720 * time.Millisecond)
	waitUntil(t, 2*time.Second, "final autosave to persist heading, columnList, and noteLink", func() bool {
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
		return strings.Contains(s, `"type":"heading"`) &&
			strings.Contains(s, `"type":"columnList"`) &&
			strings.Contains(s, `"type":"noteLink"`)
	})
	time.Sleep(60 * time.Millisecond)
	tt.Frame()
	if fx.app.noteExtVer != 0 {
		t.Fatalf("expected zero self-triggered external reloads across entire editing session, got noteExtVer=%d", fx.app.noteExtVer)
	}

	// 5. Verify genuine external edit (simulating CLI / MCP calling ops.UpdateNote while user is idle)
	// still properly reloads into the active editor!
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

	fx.app.createBlankNoteAndOpen(nil, nil)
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
