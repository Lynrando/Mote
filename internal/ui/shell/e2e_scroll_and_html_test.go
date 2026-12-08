package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func absF32(v float32) float32 {
	return float32(math.Abs(float64(v)))
}

// TestE2ENoteHTMLBlockAndMultiViewScrollStability verifies end-to-end scroll and layout stability
// across the full desktop shell (SQLite -> NoteOps -> AppState -> App.MainView -> BlockEditor):
//   - Small (<= 48 block) note with top, mid, and nested (depth > 0) htmlBlocks, real embedded
//     SQLite collection, embedded whiteboard, and simulated async WKWebView height settlement.
//   - Slow inertia scroll & idle hover/caret redraws right past heavy-embed unmount boundaries
//     (regression guard against the v0.0.16 +12pt/frame breathing-padding sawtooth oscillation).
//   - Large (> 48 block) top-level virtualized note round-trip & A -> B -> A noteHeightCache revisit.
//   - Virtualized standalone Collection views (Table, Board, Gallery) and Home view (60+ records).
func TestE2ENoteHTMLBlockAndMultiViewScrollStability(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Seed a real collection with 60 rows (used both embedded inside Note A and in standalone views).
	contentOn := true
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:           "E2E Roadmap",
		Template:       "instant",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID
	for i := 0; i < 60; i++ {
		if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title:      fmt.Sprintf("Roadmap Item %02d", i+1),
			Content:    fmt.Sprintf("Summary text for roadmap record %d.", i+1),
			DatabaseID: &dbID,
		}); err != nil {
			t.Fatalf("CreateNote record %d: %v", i, err)
		}
	}
	boardView, err := fx.ops.CreateView(ctx, noteops.CreateViewInput{
		DatabaseID: &dbID,
		Name:       "Board",
		ViewType:   "board",
	})
	if err != nil {
		t.Fatalf("CreateView board: %v", err)
	}
	galleryView, err := fx.ops.CreateView(ctx, noteops.CreateViewInput{
		DatabaseID: &dbID,
		Name:       "Gallery",
		ViewType:   "gallery",
	})
	if err != nil {
		t.Fatalf("CreateView gallery: %v", err)
	}
	wb, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "E2E Architecture"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}

	// Build Note A (<= 48 blocks): top htmlBlock, code blocks, nested htmlBlock inside toggleBlock,
	// middle htmlBlock, real embedded collection, and embedded whiteboard.
	codeSample := strings.Repeat("func process(step int) error { return nil }\n", 14)
	makeCode := func() map[string]any {
		return map[string]any{
			"type":    "codeBlock",
			"attrs":   map[string]any{"language": "go"},
			"content": []any{map[string]any{"type": "text", "text": codeSample}},
		}
	}
	noteABlocks := []any{
		map[string]any{
			"type":  "htmlBlock",
			"attrs": map[string]any{"html": `<div data-id="top-flow">Top Flowchart</div>`},
		},
		makeCode(),
		makeCode(),
		makeCode(),
		map[string]any{
			"type":  "toggleBlock",
			"attrs": map[string]any{"open": true},
			"content": []any{
				map[string]any{
					"type":    "toggleBlockSummary",
					"content": []any{map[string]any{"type": "text", "text": "Nested Diagram"}},
				},
				map[string]any{
					"type": "toggleBlockContent",
					"content": []any{
						map[string]any{
							"type":  "htmlBlock",
							"attrs": map[string]any{"html": `<div data-id="nested-flow">Nested Flowchart</div>`},
						},
					},
				},
			},
		},
		makeCode(),
		makeCode(),
		map[string]any{
			"type":  "htmlBlock",
			"attrs": map[string]any{"html": `<div data-id="mid-flow">Middle Flowchart</div>`},
		},
		makeCode(),
		makeCode(),
		map[string]any{
			"type":  "moteCollection",
			"attrs": map[string]any{"databaseId": col.ID, "title": col.Name},
		},
		map[string]any{
			"type":  "moteWhiteboard",
			"attrs": map[string]any{"whiteboardId": wb.ID, "title": wb.Title, "height": 260},
		},
	}
	noteAJSON, err := json.Marshal(map[string]any{"type": "doc", "content": noteABlocks})
	if err != nil {
		t.Fatalf("marshal Note A: %v", err)
	}
	noteA, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "E2E HTML Flowcharts",
		ContentJSON: noteAJSON,
		Tags:        []string{"e2e", "architecture"},
	})
	if err != nil {
		t.Fatalf("CreateNote A: %v", err)
	}

	// Build Note B (> 48 blocks) so top-level virtualization activates alongside htmlBlock gating.
	noteBBlocks := make([]any, 0, 62)
	for i := 0; i < 60; i++ {
		if i == 1 || i == 20 || i == 40 || i == 55 {
			noteBBlocks = append(noteBBlocks, map[string]any{
				"type":  "htmlBlock",
				"attrs": map[string]any{"html": fmt.Sprintf(`<div data-id="b-%d">Diagram %d</div>`, i, i)},
			})
		} else {
			noteBBlocks = append(noteBBlocks, map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf("Virtualized paragraph %d with consistent width.", i)}},
			})
		}
	}
	noteBJSON, err := json.Marshal(map[string]any{"type": "doc", "content": noteBBlocks})
	if err != nil {
		t.Fatalf("marshal Note B: %v", err)
	}
	noteB, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "E2E Large Virtualized Note",
		ContentJSON: noteBJSON,
	})
	if err != nil {
		t.Fatalf("CreateNote B: %v", err)
	}

	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Simulate an async WKWebView renderer where top-flow expands from 120 -> 340pt once measured.
	topHTMLHeight := float32(120)
	frameRenderedHTML := make(map[string]bool)
	fx.app.SetMainHTMLRenderer(func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
		h := float32(240)
		switch {
		case strings.Contains(rawHTML, "top-flow"):
			frameRenderedHTML["top"] = true
			h = topHTMLHeight
		case strings.Contains(rawHTML, "nested-flow"):
			frameRenderedHTML["nested"] = true
			h = 380
		case strings.Contains(rawHTML, "mid-flow"):
			frameRenderedHTML["mid"] = true
			h = 280
		default:
			frameRenderedHTML[slotKey] = true
		}
		ui.Box(c).Key("e2e-html-wv-" + slotKey).FillWidth().Height(h)
		return true
	})

	fx.app.OpenNote(noteA.ID)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		clear(frameRenderedHTML)
		fx.app.MainView(c)
	}, 1280, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	// Initial render: only above-the-fold top-flow mounts; far below-fold mid-flow is gated.
	tt.Frame()
	tt.Frame()
	if !frameRenderedHTML["top"] {
		t.Fatal("expected above-the-fold top htmlBlock mounted on Note A open")
	}
	if frameRenderedHTML["mid"] {
		t.Fatal("expected far below-fold mid htmlBlock gated offscreen on initial open")
	}

	// Simulate async OnPageTitleUpdated height settle (120 -> 340pt).
	topHTMLHeight = 340
	fx.st.Invalidate()
	tt.Frame()
	tt.Frame()

	// Scroll X hits the main editor pane (past sidebar).
	const editorX, editorY = 760, 420
	editorScroll := func() ui.ScrollState {
		getter, ok := fx.app.noteEditor.(interface{ ScrollState() ui.ScrollState })
		if !ok {
			t.Fatalf("noteEditor does not expose ScrollState()")
		}
		return getter.ScrollState()
	}

	// 1) Idle redraws at scrollY=0 must NOT inflate scroll.MaxY.
	baseMaxY := editorScroll().MaxY
	if baseMaxY <= 1500 {
		t.Fatalf("expected scrollable Note A (MaxY > 1500), got %.1f", baseMaxY)
	}
	for i := 0; i < 15; i++ {
		tt.Frame()
		if got := editorScroll().MaxY; absF32(got-baseMaxY) > 0.5 {
			t.Fatalf("Note A idle frame %d inflated MaxY: %.1f -> %.1f", i, baseMaxY, got)
		}
	}

	// 2) Walk full document down once so every embed settles its real height, then scroll back to top.
	for step := 0; step < 180; step++ {
		tt.Scroll(editorX, editorY, 0, 28)
		tt.Frame()
	}
	if !frameRenderedHTML["mid"] && editorScroll().Y == 0 {
		t.Fatal("expected scrolling at editorX to actually scroll Note A")
	}
	for step := 0; step < 180; step++ {
		tt.Scroll(editorX, editorY, 0, -28)
		tt.Frame()
	}
	tt.Frame()

	// 3) Settled slow-inertia scroll pass (dy = +6pt/frame) across top-flow & nested-flow unmount gates.
	settledMaxY := editorScroll().MaxY
	topFlips := 0
	nestedFlips := 0
	lastTop := frameRenderedHTML["top"]
	lastNested := frameRenderedHTML["nested"]
	prevY := editorScroll().Y
	for step := 1; step <= 420; step++ {
		tt.Scroll(editorX, editorY, 0, 6)
		tt.Frame()
		ss := editorScroll()
		if absF32(ss.MaxY-settledMaxY) > 1.0 {
			t.Fatalf("Note A settled scroll step %d mutated MaxY: %.1f -> %.1f (scrollY=%.1f)",
				step, settledMaxY, ss.MaxY, ss.Y)
		}
		if prevY < ss.MaxY && ss.Y <= prevY {
			t.Fatalf("Note A scroll got stuck at step %d: scrollY %.1f -> %.1f (MaxY=%.1f)",
				step, prevY, ss.Y, ss.MaxY)
		}
		if frameRenderedHTML["top"] != lastTop {
			topFlips++
			lastTop = frameRenderedHTML["top"]
		}
		if frameRenderedHTML["nested"] != lastNested {
			nestedFlips++
			lastNested = frameRenderedHTML["nested"]
		}
		prevY = ss.Y
	}
	if topFlips != 1 {
		t.Fatalf("expected top htmlBlock to transition live->offscreen exactly once, got %d flips", topFlips)
	}
	if nestedFlips > 2 {
		t.Fatalf("expected nested htmlBlock to avoid boundary flapping (<=2 transitions), got %d flips", nestedFlips)
	}

	// 4) Hold scroll steady near mid-document across 20 idle redraws (mouse move / caret blink).
	steadyMaxY := editorScroll().MaxY
	for i := 0; i < 20; i++ {
		tt.Frame()
		if got := editorScroll().MaxY; absF32(got-steadyMaxY) > 0.5 {
			t.Fatalf("Note A mid-doc idle frame %d drifted MaxY: %.1f -> %.1f", i, steadyMaxY, got)
		}
	}

	// 5) Switch Note A -> Note B (large virtualized note) -> scroll -> back to Note A (cached heights).
	fx.app.OpenNote(noteB.ID)
	tt.Frame()
	tt.Frame()
	for step := 0; step < 120; step++ {
		tt.Scroll(editorX, editorY, 0, 32)
		tt.Frame()
	}
	noteBIdleMaxY := editorScroll().MaxY
	for i := 0; i < 15; i++ {
		tt.Frame()
		if got := editorScroll().MaxY; absF32(got-noteBIdleMaxY) > 0.5 {
			t.Fatalf("Note B idle frame %d drifted MaxY: %.1f -> %.1f", i, noteBIdleMaxY, got)
		}
	}

	fx.app.OpenNote(noteA.ID)
	tt.Frame()
	tt.Frame()
	revisitMaxY := editorScroll().MaxY
	if absF32(revisitMaxY-settledMaxY) > 4.0 {
		t.Fatalf("Note A revisit restored mismatched MaxY: got %.1f, want ~%.1f (possible height cache drift)",
			revisitMaxY, settledMaxY)
	}
	for i := 0; i < 15; i++ {
		tt.Frame()
		if got := editorScroll().MaxY; absF32(got-revisitMaxY) > 0.5 {
			t.Fatalf("Note A revisit idle frame %d drifted MaxY: %.1f -> %.1f", i, revisitMaxY, got)
		}
	}

	// 6) Verify other virtualized views in the app (Collection Table / Board / Gallery & Home)
	// have zero height-feedback runaway across scroll + idle redraw frames.
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	defaultTableViewID := fx.app.colState().activeViewID
	for _, viewCase := range []struct {
		name   string
		viewID string
	}{
		{name: "table", viewID: defaultTableViewID},
		{name: "board", viewID: boardView.ID},
		{name: "gallery", viewID: galleryView.ID},
	} {
		fx.app.colState().activeViewID = viewCase.viewID
		fx.app.colState().viewScroll = ui.ScrollState{}
		fx.st.Invalidate()
		tt.Frame()
		tt.Frame()
		for step := 0; step < 30; step++ {
			tt.Scroll(editorX, editorY, 0, 24)
			tt.Frame()
		}
		idleMaxY := fx.app.colState().viewScroll.MaxY
		for i := 0; i < 15; i++ {
			tt.Frame()
			if got := fx.app.colState().viewScroll.MaxY; absF32(got-idleMaxY) > 0.5 {
				t.Fatalf("Collection %s idle frame %d drifted viewScroll.MaxY: %.1f -> %.1f",
					viewCase.name, i, idleMaxY, got)
			}
		}
	}

	fx.app.OpenHome()
	tt.Frame()
	tt.Frame()
	for step := 0; step < 30; step++ {
		tt.Scroll(editorX, editorY, 0, 24)
		tt.Frame()
	}
	homeIdleMaxY := fx.app.homeState().scroll.MaxY
	for i := 0; i < 15; i++ {
		tt.Frame()
		if got := fx.app.homeState().scroll.MaxY; absF32(got-homeIdleMaxY) > 0.5 {
			t.Fatalf("Home idle frame %d drifted scroll.MaxY: %.1f -> %.1f", i, homeIdleMaxY, got)
		}
	}
}
