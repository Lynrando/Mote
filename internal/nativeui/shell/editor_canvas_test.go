package shell

import (
	"bytes"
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
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func saveCanvasShot(t *testing.T, name string, tt *ui.Tester) {
	t.Helper()
	tt.Frame()
	img := tt.Image()
	if img == nil {
		t.Fatalf("[%s] tester.Image() returned nil", name)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("[%s] png.Encode failed: %v", name, err)
	}
	if buf.Len() < 1024 {
		t.Fatalf("[%s] encoded PNG suspiciously small (%d bytes)", name, buf.Len())
	}
	if dir := os.Getenv("EDITOR_CANVAS_SHOTS_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		if err := os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644); err != nil {
			t.Fatalf("[%s] write shot failed: %v", name, err)
		}
	}
}

func TestQuietEditorCanvasPurifiedHeaderAndBackspaceToTitle(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	for _, tc := range []struct {
		name string
		dark bool
		mode theme.ThemeMode
	}{
		{"light", false, theme.ThemeLight},
		{"dark", true, theme.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx.app.SetThemeMode(tc.mode)
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: fx.richNoteID})

			tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
				Dark:        tc.dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
			tt.Frame()

			// 1. Borderless 34px title input exists cleanly.
			if _, ok := tt.Access("文档标题"); !ok {
				t.Fatalf("[%s] expected accessible borderless title input '文档标题'", tc.name)
			}

			// 2. Old cluttered metadata row below title MUST be completely gone!
			if _, hasAddTag := tt.Access("添加标签"); hasAddTag {
				t.Errorf("[%s] legacy inline '添加标签' metadata button must be removed from paper header", tc.name)
			}
			for _, forbidden := range []string{"更新于 ", "所在白板：", "#架构", "#原生GPU"} {
				if tt.HasText(forbidden) {
					t.Errorf("[%s] legacy metadata noise %q must not render under note title", tc.name, forbidden)
				}
			}

			// 3. Topbar "…" menu still exposes directory placement, tags, revisions, template, and export.
			if _, ok := tt.Access("更多操作"); !ok {
				t.Errorf("[%s] expected topbar '更多操作' (…) menu button", tc.name)
			}
		})
	}

	// 4. Verify UIPrefs.BackspaceToTitle behavior:
	//    - Enabled: Backspace at offset 0 of the first body paragraph focuses the title input.
	//    - Disabled: Backspace at offset 0 of the first body paragraph keeps focus in body.
	fx.app.SetThemeMode(theme.ThemeDark)
	bodyDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "首段文本"}},
			},
		},
	}
	bodyRaw, _ := json.Marshal(bodyDoc)
	note, err := fx.ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:       "退格回标题测试",
		ContentJSON: bodyRaw,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	_ = fx.st.Refresh(context.Background())

	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.BackspaceToTitle = true
	})
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: note.ID})

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	tt.Frame()

	// Focus first body paragraph, move caret to offset 0 (Cmd+Left), and press Backspace -> jumps focus to title!
	fx.app.noteEditor.Focus()
	tt.Frame()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyLeft)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	tt.Frame()
	tt.Type("X")
	tt.Frame()

	if !strings.Contains(fx.app.noteTitle, "X") {
		t.Fatalf("expected BackspaceToTitle=true to refocus title so typing 'X' updates noteTitle, got %q (body=%s)",
			fx.app.noteTitle, string(fx.app.noteEditor.GetDocumentJSON()))
	}

	// Now disable BackspaceToTitle and repeat at offset 0 -> focus must remain in the body editor!
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.BackspaceToTitle = false
	})
	titleBefore := fx.app.noteTitle
	fx.app.noteEditor.Focus()
	tt.Frame()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyLeft)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	tt.Frame()
	tt.Type("Y")
	tt.Frame()

	if fx.app.noteTitle != titleBefore {
		t.Fatalf("expected BackspaceToTitle=false NOT to refocus title, but title changed %q -> %q", titleBefore, fx.app.noteTitle)
	}
	if !strings.Contains(string(fx.app.noteEditor.GetDocumentJSON()), "Y") {
		t.Fatalf("expected typing 'Y' with BackspaceToTitle=false to stay inside body paragraph, got %s", string(fx.app.noteEditor.GetDocumentJSON()))
	}
}

func TestQuietBottomReferencesCardTabsJumpCollapseAndQuietEmpty(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()

	// Create a second linked target note with a heading to verify outgoing #heading anchor jump + dedupe.
	targetWithHeading, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "渲染管线指南",
		Content:  "# 概述\n\n第一段\n\n## 阴影与圆角\n\n精细阴影规格说明。",
		FolderID: &fx.rootFolderID,
	})
	if err != nil {
		t.Fatalf("CreateNote targetWithHeading: %v", err)
	}

	// Create a showcase note that has:
	// - Incoming: 1 backlink note + 1 attached standalone whiteboard => 反向引用 (2)
	// - Outgoing: 2 links to GPU note (duplicate -> deduped to 1) + 1 link to targetWithHeading#阴影与圆角 + 1 unresolved link (ignored) => 本文引用 (2)
	showcaseDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 1},
				"content": []any{map[string]any{"type": "text", "text": "核心设计理念"}},
			},
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "安静的写作体验建立在原生渲染之上，详见 "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId": fx.otherNoteID,
						"label":    "GPU 渲染引擎说明",
						"trigger":  "wikilink",
					}},
					map[string]any{"type": "text", "text": " 与 "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId": targetWithHeading.ID,
						"label":    targetWithHeading.Title,
						"heading":  "阴影与圆角",
						"trigger":  "wikilink",
					}},
					map[string]any{"type": "text", "text": "，也可记录未建双链 "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId": nil,
						"label":    "待补充草稿",
						"trigger":  "wikilink",
					}},
					map[string]any{"type": "text", "text": "。"},
				},
			},
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "再次引用去重校验："},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId": fx.otherNoteID,
						"label":    "GPU 渲染引擎说明",
						"trigger":  "wikilink",
					}},
					map[string]any{"type": "text", "text": "。"},
				},
			},
			map[string]any{
				"type":  "toggleHeading",
				"attrs": map[string]any{"level": 2, "open": false},
				"content": []any{
					map[string]any{"type": "toggleHeadingSummary", "content": []any{map[string]any{"type": "text", "text": "折叠架构细节"}}},
					map[string]any{"type": "toggleHeadingContent", "content": []any{
						map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "折叠内容段落"}}},
					}},
				},
			},
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 2},
				"content": []any{map[string]any{"type": "text", "text": "键盘与交互清单"}},
			},
			map[string]any{
				"type": "taskList",
				"content": []any{
					map[string]any{"type": "taskItem", "attrs": map[string]any{"checked": true}, "content": []any{
						map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "清除标题下方元信息噪音"}}},
					}},
					map[string]any{"type": "taskItem", "attrs": map[string]any{"checked": false}, "content": []any{
						map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "统一底部反向引用与本文引用卡片"}}},
					}},
				},
			},
		},
	}
	showcaseJSON, _ := json.Marshal(showcaseDoc)
	showcaseNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Quiet.md 静谧文档画布",
		ContentJSON: showcaseJSON,
		FolderID:    &fx.subFolderID,
		Tags:        []string{"设计", "画布"},
	})
	if err != nil {
		t.Fatalf("CreateNote showcaseNote: %v", err)
	}

	// Create incoming backlink note pointing to showcaseNote.
	inDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "参考设计文档 "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId": showcaseNote.ID,
						"label":    showcaseNote.Title,
					}},
				},
			},
		},
	}
	inJSON, _ := json.Marshal(inDoc)
	incomingNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "设计评审纪要",
		ContentJSON: inJSON,
		FolderID:    &fx.rootFolderID,
	})
	if err != nil {
		t.Fatalf("CreateNote incomingNote: %v", err)
	}

	// Attach showcaseNote onto standalone whiteboard fx.standaloneWBID!
	if _, err := fx.ops.AttachNoteToWhiteboard(ctx, fx.standaloneWBID, noteops.AttachNoteToWhiteboardInput{
		NoteID: showcaseNote.ID,
	}); err != nil {
		t.Fatalf("AttachNoteToWhiteboard: %v", err)
	}

	// Also create a completely isolated empty note (N==0 && M==0) to verify zero-footprint rule.
	emptyNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "空白静谧草稿",
		Content: "没有任何反向引用或本文引用。",
	})
	if err != nil {
		t.Fatalf("CreateNote emptyNote: %v", err)
	}

	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// --- Render & verify in BOTH Dark and Light modes (plus capture PNG shots for visual inspection) ---
	for _, tc := range []struct {
		name string
		dark bool
		mode theme.ThemeMode
	}{
		{"dark", true, theme.ThemeDark},
		{"light", false, theme.ThemeLight},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx.app.SetThemeMode(tc.mode)
			_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
				p.SidebarCollapsed = true // Matches Quiet.md Screenshot 2 reading/writing view
			})
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: showcaseNote.ID})

			tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
				Dark:        tc.dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
			tt.Frame()

			// Focus paragraph 1 (index 1) so [T ::] floating handle shows nicely in Screenshot 2 pose!
			fx.app.noteEditor.Focus()
			tt.Frame()
			saveCanvasShot(t, "note-canvas-"+tc.name, tt)

			// Verify unified bottom references card counts: 反向引用 (2) & 本文引用 (2)
			if !tt.HasText("反向引用 (2)") {
				t.Fatalf("[%s] expected '反向引用 (2)' tab (1 backlink + 1 attached whiteboard), texts=%v", tc.name, tt.Texts())
			}
			if !tt.HasText("本文引用 (2)") {
				t.Fatalf("[%s] expected '本文引用 (2)' tab (deduped outgoing links), texts=%v", tc.name, tt.Texts())
			}
			// Default tab is 反向引用 showing BOTH incomingNote and attached standalone whiteboard!
			if !tt.HasText(incomingNote.Title) {
				t.Errorf("[%s] expected incoming backlink %q in 反向引用 list", tc.name, incomingNote.Title)
			}
			if !tt.HasText("系统全景白板") {
				t.Errorf("[%s] expected attached standalone whiteboard '系统全景白板' in 反向引用 list", tc.name)
			}

			// Verify left-edge ≡ outline button renders on left margin and opens outline on click.
			tocBtn, ok := tt.Access("文档大纲")
			if !ok {
				t.Fatalf("[%s] expected left-edge '文档大纲' trigger", tc.name)
			}
			if tocBtn.Bounds.X > 48 {
				t.Errorf("[%s] expected '文档大纲' on left edge (X<=48), got X=%v", tc.name, tocBtn.Bounds.X)
			}
			if err := tt.Click("文档大纲"); err != nil {
				t.Fatalf("[%s] click '文档大纲' failed: %v", tc.name, err)
			}
			tt.Frame()
			if !tt.HasText("目录大纲") || !tt.HasText("折叠架构细节") {
				t.Errorf("[%s] expected outline card to list headings after clicking ≡", tc.name)
			}
			if tc.dark {
				saveCanvasShot(t, "note-canvas-toc-dark", tt)
			}
			// Click collapsed Toggle H2 in outline -> expands it and closes outline popover.
			if err := tt.Click("折叠架构细节"); err != nil {
				t.Fatalf("[%s] click outline item '折叠架构细节' failed: %v", tc.name, err)
			}
			tt.Frame()
			if !strings.Contains(string(fx.app.noteEditor.GetDocumentJSON()), `"open":true`) {
				t.Errorf("[%s] expected clicking collapsed toggle heading in outline to auto-expand it, got JSON: %s",
					tc.name, string(fx.app.noteEditor.GetDocumentJSON()))
			}

			// Switch to "本文引用 (2)" tab!
			if err := tt.Click("本文引用 (2)"); err != nil {
				t.Fatalf("[%s] click '本文引用 (2)' tab failed: %v", tc.name, err)
			}
			tt.Frame()
			if !tt.HasText("GPU 渲染引擎说明") || !tt.HasText("渲染管线指南") || !tt.HasText("#阴影与圆角") {
				t.Errorf("[%s] expected outgoing links with #heading anchor in 本文引用 tab, texts=%v", tc.name, tt.Texts())
			}
			if tc.dark {
				saveCanvasShot(t, "note-canvas-refs-outgoing-dark", tt)
			}

			// Collapse bottom card via top-right "×" button -> becomes compact trigger strip!
			if err := tt.Click("收起引用面板"); err != nil {
				t.Fatalf("[%s] click '收起引用面板' (×) failed: %v", tc.name, err)
			}
			tt.Frame()
			if !tt.HasText("反向引用 (2) · 本文引用 (2)") {
				t.Errorf("[%s] expected collapsed single-line trigger '反向引用 (2) · 本文引用 (2)', texts=%v", tc.name, tt.Texts())
			}
			if tc.dark {
				saveCanvasShot(t, "note-canvas-refs-collapsed-dark", tt)
			}

			// Re-expand via clicking the collapsed trigger strip!
			if err := tt.Click("展开引用面板"); err != nil {
				t.Fatalf("[%s] click '展开引用面板' failed: %v", tc.name, err)
			}
			tt.Frame()
			if !tt.HasText("本文引用 (2)") || !tt.HasText("渲染管线指南") {
				t.Errorf("[%s] expected card to re-expand cleanly on click", tc.name)
			}

			// Also capture with sidebar expanded for full workspace layout verification!
			_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
				p.SidebarCollapsed = false
			})
			tt.Frame()
			saveCanvasShot(t, "note-canvas-sidebar-"+tc.name, tt)

			// Click outgoing note with #heading anchor -> navigates to targetWithHeading and records NavHistory!
			if err := tt.Click("渲染管线指南"); err != nil {
				t.Fatalf("[%s] click outgoing reference '渲染管线指南' failed: %v", tc.name, err)
			}
			tt.Frame()
			if cur := fx.app.CurrentTarget(); cur.Kind != state.NavNote || cur.ID != targetWithHeading.ID {
				t.Fatalf("[%s] expected NavNote(%s) after clicking outgoing link, got %+v", tc.name, targetWithHeading.ID, cur)
			}
			// NavigateBack (⌘[) returns immediately to showcaseNote!
			if !fx.app.NavigateBack() || fx.app.CurrentTarget().ID != showcaseNote.ID {
				t.Fatalf("[%s] expected NavigateBack to return to showcaseNote %s, got %+v", tc.name, showcaseNote.ID, fx.app.CurrentTarget())
			}
			tt.Frame()

			// Switch back to 反向引用 (2) and click attached whiteboard "系统全景白板" -> opens NavWhiteboard!
			if err := tt.Click("反向引用 (2)"); err != nil {
				t.Fatalf("[%s] click '反向引用 (2)' tab failed: %v", tc.name, err)
			}
			tt.Frame()
			if err := tt.Click("系统全景白板"); err != nil {
				t.Fatalf("[%s] click attached whiteboard '系统全景白板' failed: %v", tc.name, err)
			}
			tt.Frame()
			if cur := fx.app.CurrentTarget(); cur.Kind != state.NavWhiteboard || cur.ID != fx.standaloneWBID {
				t.Fatalf("[%s] expected NavWhiteboard(%s) after clicking whiteboard reference, got %+v", tc.name, fx.standaloneWBID, cur)
			}
			if !fx.app.NavigateBack() || fx.app.CurrentTarget().ID != showcaseNote.ID {
				t.Fatalf("[%s] expected NavigateBack from whiteboard to return to showcaseNote, got %+v", tc.name, fx.app.CurrentTarget())
			}
		})
	}

	// --- Verify Quiet zero-footprint when N == 0 && M == 0 ---
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: emptyNote.ID})
	ttEmpty := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttEmpty.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	ttEmpty.Frame()
	if ttEmpty.HasText("反向引用") || ttEmpty.HasText("本文引用") {
		t.Fatalf("expected zero-footprint bottom panel when N==0 && M==0, got texts=%v", ttEmpty.Texts())
	}

	// --- Verify smart default tab when N == 0 && M > 0 (defaults to 本文引用 tab) ---
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: fx.backlinkSrcID})
	ttEmpty.Frame()
	if !ttEmpty.HasText("反向引用 (0)") || !ttEmpty.HasText("本文引用 (1)") {
		t.Fatalf("expected '反向引用 (0)' and '本文引用 (1)' on backlinkSrc note, texts=%v", ttEmpty.Texts())
	}
	if !ttEmpty.HasText("Quiet.md 原生桌面总纲（修订版）") {
		t.Fatalf("expected N==0 && M>0 note to auto-select 本文引用 tab showing outgoing note title, texts=%v", ttEmpty.Texts())
	}

	// Verify model import stays used for attachedBoards invariant sanity
	var _ model.WhiteboardSummary
	_ = time.Second
}
