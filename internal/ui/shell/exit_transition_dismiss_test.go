package shell

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func clickAccessAndSettle(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	node, ok := tt.Access(label)
	if !ok {
		t.Fatalf("expected accessible element %q; access=%+v", label, tt.AccessAll())
	}
	cx, cy := node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2
	tt.Move(cx, cy)
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	tt.Press(cx, cy)
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	tt.Release(cx, cy)
	for i := 0; i < 45; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
}

func TestCollectionSidePeekCloseButtonWithMotionDoesNotCrash(t *testing.T) {
	scenarios := []struct {
		name         string
		openDetails  bool
		hoverTooltip bool
		dirtyTitle   bool
		inNoteEmbed  bool
		richBlocks   bool
		closeViaEsc  bool
	}{
		{name: "clean_close_button"},
		{name: "details_tooltip_dirty_rich_blocks", openDetails: true, hoverTooltip: true, dirtyTitle: true, richBlocks: true},
		{name: "embedded_collection_in_note", openDetails: true, inNoteEmbed: true, richBlocks: true},
		{name: "escape_key_dismiss", openDetails: true, richBlocks: true, closeViaEsc: true},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			fx := newShellFixture(t)
			defer fx.cleanup()
			ctx := context.Background()

			col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
				Name:     "业务资产台账",
				Template: "tasks",
			})
			if err != nil {
				t.Fatalf("CreateCollection: %v", err)
			}
			dbID := col.ID

			body := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello body"}]}]}`)
			if sc.richBlocks {
				body = json.RawMessage(`{"type":"doc","content":[` +
					`{"type":"paragraph","content":[{"type":"text","text":"Intro paragraph"}]},` +
					`{"type":"codeBlock","attrs":{"language":"go"},"content":[{"type":"text","text":"func main() { println(1) }"}]},` +
					`{"type":"htmlBlock","attrs":{"html":"<div><h3>Dashboard</h3><p>Metric 42</p></div>"}}` +
					`]}`)
			}
			r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
				Title:       "火山引擎营销互动助手智能体 V3.2.0",
				DatabaseID:  &dbID,
				ContentJSON: body,
			})
			if err != nil {
				t.Fatalf("CreateNote r1: %v", err)
			}
			if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
				Title:       "第二条资产",
				DatabaseID:  &dbID,
				ContentJSON: body,
			}); err != nil {
				t.Fatalf("CreateNote r2: %v", err)
			}

			var hostNoteID string
			if sc.inNoteEmbed {
				embedDoc, _ := json.Marshal(map[string]any{
					"type": "doc",
					"content": []any{
						map[string]any{"type": "moteCollection", "attrs": map[string]any{"databaseId": dbID, "title": "业务资产台账"}},
					},
				})
				hn, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
					Title:       "Host Note",
					ContentJSON: embedDoc,
				})
				if err != nil {
					t.Fatalf("CreateNote host: %v", err)
				}
				hostNoteID = hn.ID
			}
			_ = fx.st.Refresh(ctx)

			start := time.Date(2026, 12, 14, 11, 27, 0, 0, time.UTC)
			tt := ui.NewTesterWith(fx.app.MainView, 1280, 800, ui.TesterOptions{
				Now:         start,
				Preferences: ui.Preferences{ReduceMotion: false},
			})
			tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
			if sc.inNoteEmbed {
				fx.app.OpenNote(hostNoteID)
			} else {
				fx.app.OpenCollection(dbID)
			}
			for i := 0; i < 10; i++ {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}

			fx.app.openCollectionSidePeek(r1.ID, false)
			if sc.openDetails {
				fx.app.setCollectionDetailsOpen(true)
			}
			for i := 0; i < 20; i++ {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}

			if sc.dirtyTitle {
				cs := fx.app.colState()
				cs.peekTitle = "Edited Title V3.2.1"
				cs.peekDirty = true
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}

			if sc.hoverTooltip {
				if stNode, ok := tt.Access("Save as template"); ok {
					tt.Move(stNode.Bounds.X+stNode.Bounds.W/2, stNode.Bounds.Y+stNode.Bounds.H/2)
					for i := 0; i < 35; i++ {
						tt.Advance(20 * time.Millisecond)
						tt.Frame()
					}
				}
			}

			if sc.closeViaEsc {
				tt.Key(0, ui.KeyEscape)
				for i := 0; i < 45; i++ {
					tt.Advance(16 * time.Millisecond)
					tt.Frame()
				}
			} else {
				clickAccessAndSettle(t, tt, "Close")
			}

			if fx.app.colState().peekNoteID != "" {
				t.Fatalf("expected Collection Side-Peek to close, still open for %q", fx.app.colState().peekNoteID)
			}
		})
	}
}

func TestCommentsAndHistoryDrawersCloseButtonWithMotionDoesNotCrash(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	n, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Drawer Motion Note",
		ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Alpha paragraph"}]}]}`),
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: n.ID,
		Body:   "Please review this section",
	}); err != nil {
		t.Fatalf("CreateCommentThread: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	start := time.Date(2026, 12, 14, 11, 27, 0, 0, time.UTC)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 800, ui.TesterOptions{
		Now:         start,
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
	fx.app.OpenNote(n.ID)
	for i := 0; i < 10; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}

	// 1. Comments drawer (populated with thread card) -> settle -> click Close -> settle.
	fx.app.OpenCommentsDrawer()
	for i := 0; i < 20; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	clickAccessAndSettle(t, tt, "Close")
	if fx.app.CommentsDrawerOpen() {
		t.Fatalf("expected Comments drawer to close")
	}

	// 2. Version History drawer (populated with snapshot) -> settle -> click Close -> settle.
	fx.app.OpenHistory(n.ID)
	fx.app.saveManualHistorySnapshot()
	for i := 0; i < 20; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	clickAccessAndSettle(t, tt, "Close")
	if fx.app.HistoryOpen() {
		t.Fatalf("expected Version History drawer to close")
	}
}
