package whiteboard

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
)

func newTestCanvasTester(cv *Canvas, wbID string) *ui.Tester {
	return ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: wbID})
		})
	}, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
}

func selectCanvasIDs(cv *Canvas, ids ...string) {
	sel := make(map[string]bool, len(ids))
	for _, id := range ids {
		sel[id] = true
	}
	cv.selected = sel
}

func orthoSegmentIntersectsBox(a, b Point, box RectBounds) bool {
	minX := math.Min(a.X, b.X)
	maxX := math.Max(a.X, b.X)
	minY := math.Min(a.Y, b.Y)
	maxY := math.Max(a.Y, b.Y)
	return maxX > box.X && minX < box.X+box.Width && maxY > box.Y && minY < box.Y+box.Height
}

func TestOrthogonalConnectorRoutingGeometryRenderSVGAndChrome(t *testing.T) {
	// 1. SceneJSON round-trip (both canonical fast-path and fallback map path) + normalization.
	if got := NormalizeConnectorRouting("ORTHOGONAL"); got != RoutingOrthogonal {
		t.Fatalf("NormalizeConnectorRouting(ORTHOGONAL) = %q, want %q", got, RoutingOrthogonal)
	}
	srcBounds := RectBounds{X: 300, Y: 100, Width: 140, Height: 80}
	dstBounds := RectBounds{X: 80, Y: 260, Width: 140, Height: 80}
	start := Point{X: srcBounds.X + srcBounds.Width, Y: srcBounds.Y + srcBounds.Height/2} // (440, 140) right anchor
	end := Point{X: dstBounds.X, Y: dstBounds.Y + dstBounds.Height/2}                      // (80, 300) left anchor

	// Target is behind source (right -> left wrap-around): waypoints must step outward by >=24pt
	// and detour around srcBounds/dstBounds without cutting straight back through either box.
	pts := ComputeOrthogonalConnectorPoints(start, end, AnchorRight, AnchorLeft, &srcBounds, &dstBounds)
	if len(pts) < 4 {
		t.Fatalf("expected multi-segment orthogonal wrap-around path, got %d points: %+v", len(pts), pts)
	}
	if pts[0] != start || pts[len(pts)-1] != end {
		t.Fatalf("endpoints mismatch: got start=%+v end=%+v, want %+v -> %+v", pts[0], pts[len(pts)-1], start, end)
	}
	// Outward stub checks: first point after start steps right (+X), penultimate point approaches end from left (-X).
	if pts[1].X < start.X+23.9 || math.Abs(pts[1].Y-start.Y) > 1e-6 {
		t.Fatalf("expected outward right stub from %+v, got pts[1]=%+v", start, pts[1])
	}
	penult := pts[len(pts)-2]
	if penult.X > end.X-23.9 || math.Abs(penult.Y-end.Y) > 1e-6 {
		t.Fatalf("expected outward left approach into %+v, got penult=%+v", end, penult)
	}
	// Verify every segment is strictly horizontal or vertical, non-collinear, and avoids box interiors.
	shrunkSrc := RectBounds{X: srcBounds.X + 1, Y: srcBounds.Y + 1, Width: srcBounds.Width - 2, Height: srcBounds.Height - 2}
	shrunkDst := RectBounds{X: dstBounds.X + 1, Y: dstBounds.Y + 1, Width: dstBounds.Width - 2, Height: dstBounds.Height - 2}
	for i := 0; i < len(pts)-1; i++ {
		a, b := pts[i], pts[i+1]
		dx := math.Abs(b.X - a.X)
		dy := math.Abs(b.Y - a.Y)
		if dx > 1e-6 && dy > 1e-6 {
			t.Fatalf("segment %d (%+v -> %+v) is diagonal, expected orthogonal", i, a, b)
		}
		if orthoSegmentIntersectsBox(a, b, shrunkSrc) {
			t.Fatalf("orthogonal segment %d (%+v -> %+v) cuts through source box %+v", i, a, b, srcBounds)
		}
		if orthoSegmentIntersectsBox(a, b, shrunkDst) {
			t.Fatalf("orthogonal segment %d (%+v -> %+v) cuts through target box %+v", i, a, b, dstBounds)
		}
		if i > 0 {
			prev := pts[i-1]
			prevHoriz := math.Abs(a.Y-prev.Y) <= 1e-6
			curHoriz := math.Abs(b.Y-a.Y) <= 1e-6
			if prevHoriz == curHoriz {
				t.Fatalf("collinear consecutive segments not collapsed at %d: %+v -> %+v -> %+v", i, prev, a, b)
			}
		}
	}

	// Aligned straight case collapses collinear segments cleanly into 2 points.
	alignedPts := ComputeOrthogonalConnectorPoints(
		Point{X: 200, Y: 150},
		Point{X: 400, Y: 150},
		AnchorRight,
		AnchorLeft,
		&RectBounds{X: 60, Y: 110, Width: 140, Height: 80},
		&RectBounds{X: 400, Y: 110, Width: 140, Height: 80},
	)
	if len(alignedPts) != 2 {
		t.Fatalf("expected collinear horizontal orthogonal path to collapse to 2 points, got %+v", alignedPts)
	}

	// 2. Scene serialization, hit-testing, bounds, SVG <path> export, and 3-mode chrome selector.
	scene := DefaultScene()
	scene.Elements = []Element{
		{
			ID: "r_src", Type: ElementRect, X: srcBounds.X, Y: srcBounds.Y, Width: srcBounds.Width, Height: srcBounds.Height,
			StrokeColor: "blue", FillColor: "tint-blue", StrokeWidth: 2, StrokeStyle: StrokeSolid, Opacity: 1, Text: "Source",
		},
		{
			ID: "r_dst", Type: ElementRect, X: dstBounds.X, Y: dstBounds.Y, Width: dstBounds.Width, Height: dstBounds.Height,
			StrokeColor: "emerald", FillColor: "tint-green", StrokeWidth: 2, StrokeStyle: StrokeSolid, Opacity: 1, Text: "Target",
		},
		{
			ID: "arr_ortho", Type: ElementArrow,
			StartPoint:     start,
			EndPoint:       end,
			StartBinding:   &ArrowBinding{ElementID: "r_src", Anchor: AnchorRight},
			EndBinding:     &ArrowBinding{ElementID: "r_dst", Anchor: AnchorLeft},
			Routing:        RoutingOrthogonal,
			StartArrowhead: ArrowheadNone,
			EndArrowhead:   ArrowheadArrow,
			StrokeColor:    "ink",
			StrokeWidth:    2,
			StrokeStyle:    StrokeSolid,
			Opacity:        1,
			Label:          "Ortho Flow",
		},
	}
	b := ComputeConnectorBounds(start, end)
	scene.Elements[2].X, scene.Elements[2].Y, scene.Elements[2].Width, scene.Elements[2].Height = b.X, b.Y, b.Width, b.Height

	raw, err := MarshalScene(scene)
	if err != nil {
		t.Fatalf("MarshalScene: %v", err)
	}
	parsed, err := ParseSceneStrict(raw)
	if err != nil {
		t.Fatalf("ParseSceneStrict: %v", err)
	}
	if parsed.Elements[2].Routing != RoutingOrthogonal {
		t.Fatalf("expected RoutingOrthogonal after round-trip, got %q", parsed.Elements[2].Routing)
	}

	byID := map[string]Element{
		"r_src":     parsed.Elements[0],
		"r_dst":     parsed.Elements[1],
		"arr_ortho": parsed.Elements[2],
	}
	midSegPt := Point{X: (pts[1].X + pts[2].X) * 0.5, Y: (pts[1].Y + pts[2].Y) * 0.5}
	if !HitTestElement(midSegPt, parsed.Elements[2], byID, 6) {
		t.Fatalf("expected HitTestElement true along orthogonal elbow segment at %+v (pts=%+v)", midSegPt, pts)
	}
	orthoBounds := ElementBounds(parsed.Elements[2], byID)
	if orthoBounds.X > penult.X || orthoBounds.X+orthoBounds.Width < pts[1].X {
		t.Fatalf("expected ElementBounds %+v to enclose detoured orthogonal stubs (%+v .. %+v)", orthoBounds, penult, pts[1])
	}

	svg := SceneToSVG(parsed, false)
	if !strings.Contains(svg, "<path d=\"M ") || !strings.Contains(svg, "Ortho Flow") {
		t.Fatalf("expected orthogonal <path> and label in exported SVG:\n%s", svg)
	}

	// Verify chrome 3-option routing picker switches between Straight, Curved, and Orthogonal.
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-ortho-chrome", parsed)
	cv.selected = map[string]bool{"arr_ortho": true}
	tt := newTestCanvasTester(cv, "wb-ortho-chrome")
	tt.Frame()

	if err := tt.Click("Connector style"); err != nil {
		t.Fatalf("open Connector style popover: %v", err)
	}
	tt.Frame()
	for _, want := range []struct {
		label   string
		routing ConnectorRouting
	}{
		{"Straight", RoutingStraight},
		{"Curved", RoutingCurved},
		{"Orthogonal", RoutingOrthogonal},
	} {
		if err := tt.Click(want.label); err != nil {
			t.Fatalf("click routing %q: %v", want.label, err)
		}
		tt.Frame()
		if got := cv.Scene().Elements[2].Routing; got != want.routing {
			t.Fatalf("after clicking %q: got routing %q, want %q", want.label, got, want.routing)
		}
	}
}

func TestElementGroupingAndLockingProtection(t *testing.T) {
	orig := Element{
		ID:      "r_clone",
		Type:    ElementRect,
		X:       40,
		Y:       60,
		Width:   140,
		Height:  80,
		Text:    "Cloneable",
		GroupID: "grp_abc",
		Locked:  true,
	}
	cloned := orig.Clone()
	if cloned.GroupID != "grp_abc" || !cloned.Locked {
		t.Fatalf("Element.Clone() lost GroupID or Locked: %+v", cloned)
	}

	scene := DefaultScene()
	scene.Elements = []Element{
		{ID: "r1", Type: ElementRect, X: 100, Y: 120, Width: 140, Height: 80, StrokeColor: "ink", FillColor: "paper", StrokeWidth: 2, StrokeStyle: StrokeSolid, Opacity: 1, Text: "Box One"},
		{ID: "r2", Type: ElementRect, X: 300, Y: 120, Width: 140, Height: 80, StrokeColor: "ink", FillColor: "paper", StrokeWidth: 2, StrokeStyle: StrokeSolid, Opacity: 1, Text: "Box Two"},
		{ID: "r3", Type: ElementRect, X: 500, Y: 120, Width: 140, Height: 80, StrokeColor: "ink", FillColor: "paper", StrokeWidth: 2, StrokeStyle: StrokeSolid, Opacity: 1, Text: "Unlocked Neighbor"},
	}

	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-group-lock", scene)
	tt := newTestCanvasTester(cv, "wb-group-lock")
	tt.Frame()

	// 1. Group r1 & r2 via ⌘G (and verify shapes Group/Ungroup button appears in multi-selection bar).
	selectCanvasIDs(cv, "r1", "r2")
	tt.Frame()
	if _, ok := tt.Access("Group"); !ok {
		t.Fatalf("expected 'Group' button in multi-selection bar; access=%+v", tt.AccessAll())
	}
	tt.Key(ui.Cmd, ui.KeyG)
	tt.Frame()

	g1 := cv.Scene().Elements[0].GroupID
	g2 := cv.Scene().Elements[1].GroupID
	if !strings.HasPrefix(g1, "grp_") || g1 != g2 {
		t.Fatalf("expected shared grp_* ID on r1 & r2, got %q and %q", g1, g2)
	}
	if _, ok := tt.Access("Ungroup"); !ok {
		t.Fatalf("expected 'Ungroup' button once grouped; access=%+v", tt.AccessAll())
	}

	// Verify SceneJSON round-trip preserves groupId and locked.
	rawGrouped, err := MarshalScene(cv.Scene())
	if err != nil {
		t.Fatalf("MarshalScene grouped: %v", err)
	}
	var decodedGrouped Scene
	if err := json.Unmarshal(rawGrouped, &decodedGrouped); err != nil {
		t.Fatalf("Unmarshal grouped scene: %v", err)
	}
	if decodedGrouped.Elements[0].GroupID != g1 || decodedGrouped.Elements[1].GroupID != g1 {
		t.Fatalf("expected GroupID %q preserved in JSON, got %+v", g1, decodedGrouped.Elements)
	}

	// 2. Deselect, then single-click r1 -> selects BOTH r1 and r2!
	selectCanvasIDs(cv)
	tt.Frame()
	r1CenterScreen := WorldToScreen(Point{X: 170, Y: 160}, cv.Scene().Viewport)
	tt.ClickAt(float32(r1CenterScreen.X), float32(r1CenterScreen.Y))
	tt.Frame()
	if !cv.selected["r1"] || !cv.selected["r2"] || cv.selected["r3"] {
		t.Fatalf("clicking grouped r1 should select {r1, r2}, got %+v", cv.selected)
	}

	// Double-click r1 -> enters inline text editing on r1 alone!
	cv.handleCanvasInput(ui.InputEvent{
		Kind:   ui.InputPointerDown,
		Button: 0,
		Clicks: 2,
		X:      float32(r1CenterScreen.X),
		Y:      float32(r1CenterScreen.Y),
	})
	tt.Frame()
	if cv.inlineEdit == nil || cv.inlineEdit.elementID != "r1" {
		t.Fatalf("expected double-click on grouped r1 to enter inline edit on r1, got %+v", cv.inlineEdit)
	}
	cv.cancelInlineEdit()
	tt.Frame()

	// Ungroup via ⌘⇧G -> clears GroupID and supports Undo.
	selectCanvasIDs(cv, "r1", "r2")
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	tt.Frame()
	if cv.Scene().Elements[0].GroupID != "" || cv.Scene().Elements[1].GroupID != "" {
		t.Fatalf("expected UngroupSelected to clear GroupID, got %q / %q", cv.Scene().Elements[0].GroupID, cv.Scene().Elements[1].GroupID)
	}
	cv.Undo()
	if cv.Scene().Elements[0].GroupID != g1 || cv.Scene().Elements[1].GroupID != g1 {
		t.Fatalf("expected Undo after UngroupSelected to restore GroupID %q", g1)
	}
	cv.UngroupSelected()
	tt.Frame()

	// 3. Locking: select r1 and press ⌘⇧L -> prevents drag, resize, inline edit, style mutation, and delete!
	selectCanvasIDs(cv, "r1")
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyL)
	tt.Frame()
	if !cv.Scene().Elements[0].Locked {
		t.Fatal("expected r1 to be locked after ⌘⇧L")
	}
	if _, ok := tt.Access("Unlock"); !ok {
		t.Fatalf("expected 'Unlock' button in selection bar for locked element; access=%+v", tt.AccessAll())
	}

	// Attempt drag-move on locked r1 -> position must not change.
	origX, origY := cv.Scene().Elements[0].X, cv.Scene().Elements[0].Y
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 1, X: float32(r1CenterScreen.X), Y: float32(r1CenterScreen.Y)})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: float32(r1CenterScreen.X + 80), Y: float32(r1CenterScreen.Y + 60)})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: float32(r1CenterScreen.X + 80), Y: float32(r1CenterScreen.Y + 60)})
	if cv.Scene().Elements[0].X != origX || cv.Scene().Elements[0].Y != origY {
		t.Fatalf("locked element moved to (%.1f, %.1f), want (%.1f, %.1f)", cv.Scene().Elements[0].X, cv.Scene().Elements[0].Y, origX, origY)
	}

	// Attempt resize on locked r1 bottom-right corner -> size must not change.
	brScreen := WorldToScreen(Point{X: origX + 140, Y: origY + 80}, cv.Scene().Viewport)
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 1, X: float32(brScreen.X), Y: float32(brScreen.Y)})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: float32(brScreen.X + 50), Y: float32(brScreen.Y + 40)})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: float32(brScreen.X + 50), Y: float32(brScreen.Y + 40)})
	if cv.Scene().Elements[0].Width != 140 || cv.Scene().Elements[0].Height != 80 {
		t.Fatalf("locked element resized to %.1fx%.1f, want 140x80", cv.Scene().Elements[0].Width, cv.Scene().Elements[0].Height)
	}

	// Attempt inline edit & style mutation on locked r1 -> blocked.
	selectCanvasIDs(cv, "r1")
	cv.startInlineEdit("r1")
	if cv.inlineEdit != nil {
		t.Fatal("expected inline text editing to be blocked on locked element")
	}
	cv.applyFillColor("tint-rose")
	cv.applyStrokeColor("rose")
	if cv.Scene().Elements[0].FillColor != "paper" || cv.Scene().Elements[0].StrokeColor != "ink" {
		t.Fatalf("locked element style mutated: fill=%q stroke=%q", cv.Scene().Elements[0].FillColor, cv.Scene().Elements[0].StrokeColor)
	}

	// Select locked r1 + unlocked r3 and press Backspace -> r3 is deleted while locked r1 survives!
	selectCanvasIDs(cv, "r1", "r3")
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if cv.findElementIndex("r1") < 0 {
		t.Fatal("locked element r1 was deleted by Backspace!")
	}
	if cv.findElementIndex("r3") >= 0 {
		t.Fatal("expected unlocked element r3 to be deleted by Backspace")
	}

	// Click Unlock button -> unlocks r1 so it can be edited again.
	selectCanvasIDs(cv, "r1")
	tt.Frame()
	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("click Unlock button: %v", err)
	}
	tt.Frame()
	if cv.Scene().Elements[0].Locked {
		t.Fatal("expected r1 to be unlocked after clicking Unlock")
	}
}

func TestMindmapTabEnterBranchesAndLayeredAutoLayout(t *testing.T) {
	scene := DefaultScene()
	scene.Elements = []Element{
		{
			ID: "root", Type: ElementRect, X: 100, Y: 220, Width: 160, Height: 72,
			StrokeColor: "blue", FillColor: "tint-blue", StrokeWidth: 2, StrokeStyle: StrokeSolid, Opacity: 1,
			Text: "Core Topic",
		},
	}

	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-mindmap", scene)
	selectCanvasIDs(cv, "root")
	tt := newTestCanvasTester(cv, "wb-mindmap")
	tt.Frame()

	// 1. Root has NO incoming parent connector -> pressing Enter opens inline text edit on root (standard behavior).
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cv.inlineEdit == nil || cv.inlineEdit.elementID != "root" {
		t.Fatalf("expected Enter on root node without parent connector to start inline edit on root, got %+v", cv.inlineEdit)
	}
	cv.cancelInlineEdit()
	tt.Frame()

	// 2. Press Tab on root -> creates child1 at root.X + root.Width + 96 (356), bound curved arrow root:right -> child1:left,
	// selects child1, and immediately opens inline text editing on child1!
	selectCanvasIDs(cv, "root")
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if cv.inlineEdit == nil {
		t.Fatal("expected Tab on root to open inline text editing on new child")
	}
	child1ID := cv.inlineEdit.elementID
	if child1ID == "root" || !cv.selected[child1ID] {
		t.Fatalf("expected new child selected & editing, got id=%q selected=%+v", child1ID, cv.selected)
	}
	cv.inlineEdit.value = "Branch A"
	cv.commitInlineEdit()
	tt.Frame()

	c1Idx := cv.findElementIndex(child1ID)
	if c1Idx < 0 {
		t.Fatalf("child1 %q not found", child1ID)
	}
	c1 := cv.Scene().Elements[c1Idx]
	if math.Abs(c1.X-(100+160+96)) > 1e-6 {
		t.Fatalf("expected child1.X = 356, got %.1f", c1.X)
	}
	// Verify bound curved arrow root:right -> child1:left exists.
	foundArrow := false
	for _, el := range cv.Scene().Elements {
		if el.Type == ElementArrow && el.Routing == RoutingCurved &&
			el.StartBinding != nil && el.StartBinding.ElementID == "root" && el.StartBinding.Anchor == AnchorRight &&
			el.EndBinding != nil && el.EndBinding.ElementID == child1ID && el.EndBinding.Anchor == AnchorLeft {
			foundArrow = true
			break
		}
	}
	if !foundArrow {
		t.Fatalf("expected bound RoutingCurved arrow root:right -> %s:left in %+v", child1ID, cv.Scene().Elements)
	}

	// 3. With child1 selected (which HAS an incoming bound connector from root), press Enter ->
	// creates sibling child2 below child1 bound to root, re-centers both siblings vertically around root,
	// selects child2, and opens inline text edit!
	selectCanvasIDs(cv, child1ID)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cv.inlineEdit == nil || cv.inlineEdit.elementID == child1ID {
		t.Fatalf("expected Enter on child1 to create & edit new sibling, got %+v", cv.inlineEdit)
	}
	child2ID := cv.inlineEdit.elementID
	cv.inlineEdit.value = "Branch B"
	cv.commitInlineEdit()
	tt.Frame()

	c1 = cv.Scene().Elements[cv.findElementIndex(child1ID)]
	c2 := cv.Scene().Elements[cv.findElementIndex(child2ID)]
	rootEl := cv.Scene().Elements[cv.findElementIndex("root")]
	if c2.Y < c1.Y+c1.Height+20 {
		t.Fatalf("expected non-overlapping vertical sibling spacing: c1.Y=%.1f h=%.1f, c2.Y=%.1f", c1.Y, c1.Height, c2.Y)
	}
	midSiblingsY := (c1.Y + (c2.Y + c2.Height)) * 0.5
	rootCY := rootEl.Y + rootEl.Height*0.5
	if math.Abs(midSiblingsY-rootCY) > 1.0 {
		t.Fatalf("expected siblings centered around rootCY=%.1f, got mid=%.1f", rootCY, midSiblingsY)
	}

	// 4. Scramble node positions so they overlap, then run AutoLayoutSelectedOrAll via ⌘⇧A!
	selectCanvasIDs(cv)
	cv.scene.Elements[cv.findElementIndex("root")].X = 600
	cv.scene.Elements[cv.findElementIndex("root")].Y = 500
	cv.scene.Elements[cv.findElementIndex(child1ID)].X = 80
	cv.scene.Elements[cv.findElementIndex(child1ID)].Y = 80
	cv.scene.Elements[cv.findElementIndex(child2ID)].X = 80
	cv.scene.Elements[cv.findElementIndex(child2ID)].Y = 85
	tt.Frame()

	tt.Key(ui.Cmd|ui.Shift, ui.KeyA)
	tt.Frame()

	rootAfter := cv.Scene().Elements[cv.findElementIndex("root")]
	c1After := cv.Scene().Elements[cv.findElementIndex(child1ID)]
	c2After := cv.Scene().Elements[cv.findElementIndex(child2ID)]
	if !(rootAfter.X+rootAfter.Width < c1After.X && rootAfter.X+rootAfter.Width < c2After.X) {
		t.Fatalf("expected AutoLayout to place root rank left of children: root=%+v c1=%+v c2=%+v", rootAfter, c1After, c2After)
	}
	if math.Abs(c1After.Y-c2After.Y) < c1After.Height+20 {
		t.Fatalf("expected AutoLayout to separate children vertically: c1.Y=%.1f c2.Y=%.1f", c1After.Y, c2After.Y)
	}

	// Undo restores scrambled positions cleanly.
	cv.Undo()
	if cv.Scene().Elements[cv.findElementIndex("root")].X != 600 {
		t.Fatalf("expected Undo after AutoLayout to restore root.X=600, got %.1f", cv.Scene().Elements[cv.findElementIndex("root")].X)
	}
}

func TestMermaidBidirectionalConversionRoundTrip(t *testing.T) {
	flowchartSrc := `flowchart LR
  subgraph Backend["Backend Services"]
    API[API Gateway]
    Auth{Token Valid?}
    DB((SQLite WAL))
  end
  Client(Desktop Shell) -->|"HTTPS"| API
  API --> Auth
  Auth -.->|"Audit"| DB`

	scene, err := MermaidToScene(flowchartSrc)
	if err != nil {
		t.Fatalf("MermaidToScene(flowchart): %v", err)
	}

	var frames, rects, diamonds, ellipses, arrows, dashedArrows int
	for _, el := range scene.Elements {
		switch el.Type {
		case ElementFrame:
			frames++
			if el.Title != "Backend Services" {
				t.Fatalf("unexpected frame title %q", el.Title)
			}
		case ElementRect:
			rects++
		case ElementDiamond:
			diamonds++
		case ElementEllipse:
			ellipses++
		case ElementArrow:
			arrows++
			if el.StartBinding == nil || el.EndBinding == nil {
				t.Fatalf("expected bound connector in MermaidToScene, got %+v", el)
			}
			if el.StrokeStyle == StrokeDashed {
				dashedArrows++
			}
		}
	}
	if frames != 1 || diamonds != 1 || ellipses != 1 || rects < 2 || arrows != 3 || dashedArrows != 1 {
		t.Fatalf("unexpected element breakdown: frames=%d rects=%d diamonds=%d ellipses=%d arrows=%d dashed=%d",
			frames, rects, diamonds, ellipses, arrows, dashedArrows)
	}

	// Export back to Mermaid and verify subgraphs, shapes, labels, and dashed edges survive round-trip.
	exported := SceneToMermaid(scene)
	for _, token := range []string{"flowchart LR", "subgraph ", "Backend Services", "Desktop Shell", "API Gateway", "Token Valid?", "SQLite WAL", "-.->", "HTTPS", "Audit"} {
		if !strings.Contains(exported, token) {
			t.Fatalf("expected %q in SceneToMermaid output:\n%s", token, exported)
		}
	}

	roundTripped, err := MermaidToScene(exported)
	if err != nil {
		t.Fatalf("MermaidToScene(SceneToMermaid(scene)) failed: %v\nMermaid:\n%s", err, exported)
	}
	if len(roundTripped.Elements) != len(scene.Elements) {
		t.Fatalf("round-trip element count = %d, want %d\nMermaid:\n%s", len(roundTripped.Elements), len(scene.Elements), exported)
	}

	// Also verify stateDiagram-v2 and mindmap conversion.
	stateScene, err := MermaidToScene("stateDiagram-v2\n  [*] --> Idle\n  Idle --> Running : start\n  Running --> [*]")
	if err != nil || len(stateScene.Elements) < 5 {
		t.Fatalf("MermaidToScene(stateDiagram-v2): err=%v count=%d", err, len(stateScene.Elements))
	}

	mindScene, err := MermaidToScene("mindmap\n  root((Mote))\n    Canvas\n      Vectors\n    Notes")
	if err != nil || len(mindScene.Elements) < 7 {
		t.Fatalf("MermaidToScene(mindmap): err=%v count=%d", err, len(mindScene.Elements))
	}
}

func TestFramePresentationModeOrderingNavigationAndEscapeRestore(t *testing.T) {
	scene := DefaultScene()
	scene.Viewport = Viewport{X: -45, Y: 30, Zoom: 0.85}
	scene.Elements = []Element{
		// Spatial row 2, right
		{ID: "fr_bottom_right", Type: ElementFrame, X: 700, Y: 600, Width: 420, Height: 280, Title: "Summary"},
		// Spatial row 1, right
		{ID: "fr_top_right", Type: ElementFrame, X: 700, Y: 80, Width: 420, Height: 280, Title: "Architecture"},
		// Spatial row 1, left
		{ID: "fr_top_left", Type: ElementFrame, X: 80, Y: 85, Width: 420, Height: 280, Title: "Overview"},
		// Spatial row 2, left
		{ID: "fr_bottom_left", Type: ElementFrame, X: 80, Y: 610, Width: 420, Height: 280, Title: "Implementation"},
		{ID: "r_inside", Type: ElementRect, X: 140, Y: 140, Width: 140, Height: 70, Text: "Slide Node"},
	}

	ordered := OrderedFrames(scene.Elements)
	if len(ordered) != 4 {
		t.Fatalf("expected 4 ordered frames, got %d", len(ordered))
	}
	wantIDs := []string{"fr_top_left", "fr_top_right", "fr_bottom_left", "fr_bottom_right"}
	for i, want := range wantIDs {
		if ordered[i].ID != want {
			t.Fatalf("OrderedFrames[%d] = %s (%s), want %s", i, ordered[i].ID, ordered[i].Title, want)
		}
	}

	// Verify explicit numeric title prefixes override raw coordinates when present.
	numbered := OrderedFrames([]Element{
		{ID: "f2", Type: ElementFrame, X: 50, Y: 50, Width: 300, Height: 200, Title: "2. Second Slide"},
		{ID: "f1", Type: ElementFrame, X: 600, Y: 500, Width: 300, Height: 200, Title: "1. First Slide"},
	})
	if len(numbered) != 2 || numbered[0].ID != "f1" || numbered[1].ID != "f2" {
		t.Fatalf("expected numeric prefix ordering [f1, f2], got %+v", numbered)
	}

	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-present", scene)
	cv.SetTool(ToolRect)
	selectCanvasIDs(cv, "r_inside")
	origVP := cv.Scene().Viewport

	tt := newTestCanvasTester(cv, "wb-present")
	tt.Frame()

	// Top-right Present frames button is visible when !Embedded && len(frames) > 0.
	if _, ok := tt.Access("Present frames"); !ok {
		t.Fatalf("expected 'Present frames' button in top-right bar; access=%+v", tt.AccessAll())
	}
	if err := tt.Click("Present frames"); err != nil {
		t.Fatalf("click Present frames: %v", err)
	}
	tt.Frame()

	if !cv.InPresentation() || cv.PresentationFrameIndex() != 0 || cv.PresentationFrameCount() != 4 {
		t.Fatalf("unexpected presentation state: active=%v idx=%d count=%d", cv.InPresentation(), cv.PresentationFrameIndex(), cv.PresentationFrameCount())
	}
	// Editing dock must be hidden and bottom presentation pill visible ("Overview · 1 / 4").
	if _, ok := tt.Access("Shapes"); ok {
		t.Fatal("expected editing tool dock to be hidden in Presentation Mode")
	}
	foundPill := false
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Overview · 1 / 4") {
			foundPill = true
			break
		}
	}
	if !foundPill {
		t.Fatalf("expected 'Overview · 1 / 4' in presentation pill, texts=%v", tt.Texts())
	}

	// Navigate forward with ArrowRight and Space, then backward with ArrowLeft.
	vp0 := cv.Scene().Viewport
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if cv.PresentationFrameIndex() != 1 || cv.Scene().Viewport == vp0 {
		t.Fatalf("expected ArrowRight to advance to frame 1 and update viewport; idx=%d vp=%+v", cv.PresentationFrameIndex(), cv.Scene().Viewport)
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if cv.PresentationFrameIndex() != 2 {
		t.Fatalf("expected Space to advance to frame 2, got %d", cv.PresentationFrameIndex())
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if cv.PresentationFrameIndex() != 1 {
		t.Fatalf("expected ArrowLeft to return to frame 1, got %d", cv.PresentationFrameIndex())
	}

	// Escape exits Presentation Mode and restores saved Viewport, active tool, and selection!
	if !cv.HasEscapeTarget() {
		t.Fatal("expected HasEscapeTarget() == true while in Presentation Mode")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.InPresentation() {
		t.Fatal("expected Escape to exit Presentation Mode")
	}
	if cv.Scene().Viewport != origVP {
		t.Fatalf("expected Escape to restore saved viewport %+v, got %+v", origVP, cv.Scene().Viewport)
	}
	if cv.tool != ToolRect {
		t.Fatalf("expected Escape to restore saved tool ToolRect, got %q", cv.tool)
	}
	if !cv.selected["r_inside"] {
		t.Fatalf("expected Escape to restore saved selection {r_inside}, got %+v", cv.selected)
	}
}

func TestPresentationChangeCallbackLifecycleAndResize(t *testing.T) {
	boardAScene := DefaultScene()
	boardAScene.Viewport = Viewport{X: -20, Y: 15, Zoom: 0.9}
	boardAScene.Elements = []Element{
		{ID: "fr_1", Type: ElementFrame, X: 100, Y: 100, Width: 440, Height: 280, Title: "1. Intro"},
		{ID: "fr_2", Type: ElementFrame, X: 640, Y: 100, Width: 440, Height: 280, Title: "2. Details"},
	}
	rawA, err := MarshalScene(boardAScene)
	if err != nil {
		t.Fatalf("MarshalScene(boardA): %v", err)
	}

	boardBScene := DefaultScene()
	boardBScene.Viewport = Viewport{X: 120, Y: -80, Zoom: 1.25}
	boardBScene.Elements = []Element{
		{ID: "r_b", Type: ElementRect, X: 80, Y: 80, Width: 160, Height: 90, Text: "Board B Node"},
	}
	rawB, err := MarshalScene(boardBScene)
	if err != nil {
		t.Fatalf("MarshalScene(boardB): %v", err)
	}

	boards := map[string]*model.Whiteboard{
		"wb-a": {ID: "wb-a", Title: "Board A", SceneJSON: rawA},
		"wb-b": {ID: "wb-b", Title: "Board B", SceneJSON: rawB},
	}

	cv := New(contracts.WhiteboardDeps{
		LoadWhiteboard: func(wbID string) (*model.Whiteboard, error) {
			return boards[wbID], nil
		},
	})

	var events []bool
	hostImmersed := false
	cv.SetOnPresentationChange(func(active bool) {
		events = append(events, active)
		hostImmersed = active
		if cv.InPresentation() != active {
			t.Errorf("inside onPresentationChange(%v): cv.InPresentation() = %v", active, cv.InPresentation())
		}
	})

	// 1. Entering presentation on a frameless scene must be a no-op and fire zero callbacks.
	cv.LoadScene("wb-empty", DefaultScene())
	cv.EnterPresentation()
	cv.ExitPresentation()
	if len(events) != 0 {
		t.Fatalf("expected zero callbacks on frameless enter/exit, got %v", events)
	}

	// 2. Render wb-a inside simulated host shell where hiding sidebar/topbar grows canvas width 1000 -> 1280.
	activeBoardID := "wb-a"
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			w := float32(1000)
			if hostImmersed {
				w = 1280
			}
			ui.Box(c).Key("host-shell").Width(w).Height(820).Children(func() {
				cv.Render(c, contracts.WhiteboardProps{WhiteboardID: activeBoardID})
			})
		})
	}, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	cv.SetTool(ToolDiamond)
	cv.EnterPresentation()
	if len(events) != 1 || !events[0] {
		t.Fatalf("expected [true] on EnterPresentation, got %v", events)
	}
	// Re-invoking EnterPresentation while already active must NOT re-fire callback.
	cv.EnterPresentation()
	if len(events) != 1 {
		t.Fatalf("expected idempotent EnterPresentation not to re-fire callback, got %v", events)
	}

	// Next frame measures expanded 1280x820 full-window host dimensions and re-centers active slide.
	tt.Frame()
	wantFullVP := ComputePresentationViewport(boardAScene.Elements[0], 1280, 820)
	if got := cv.Scene().Viewport; got != wantFullVP {
		t.Fatalf("expected presentation viewport to re-center for 1280x820 full-window immersion: got %+v, want %+v", got, wantFullVP)
	}

	// 3. ExitPresentation transitions true -> false once; repeat ExitPresentation does not re-fire.
	cv.ExitPresentation()
	cv.ExitPresentation()
	if len(events) != 2 || events[1] != false {
		t.Fatalf("expected [true, false] after ExitPresentation, got %v", events)
	}
	if cv.ActiveTool() != ToolDiamond {
		t.Fatalf("expected saved tool ToolDiamond restored on ExitPresentation, got %q", cv.ActiveTool())
	}

	// 4. When frames become empty during active presentation, Canvas exits and fires onPresentationChange(false).
	cv.EnterPresentation()
	if len(events) != 3 || !events[2] {
		t.Fatalf("expected [true, false, true], got %v", events)
	}
	cv.scene.Elements = nil
	cv.bumpSceneVersion()
	tt.Frame()
	if cv.InPresentation() {
		t.Fatal("expected presentation mode to exit automatically when frames become empty")
	}
	if len(events) != 4 || events[3] != false {
		t.Fatalf("expected onPresentationChange(false) when frames became empty, got %v", events)
	}

	// 5. Reload wb-a, enter presentation, then switch boards via LoadWhiteboard ("wb-a" -> "wb-b"):
	// must fire onPresentationChange(false), restore tool from ToolHand, and preserve wb-b's own viewport!
	cv.RetryLoad()
	tt.Frame()
	cv.SetTool(ToolRect)
	cv.EnterPresentation()
	if len(events) != 5 || !events[4] {
		t.Fatalf("expected 5th event true on re-entering presentation, got %v", events)
	}
	activeBoardID = "wb-b"
	tt.Frame()
	if cv.InPresentation() {
		t.Fatal("expected switching whiteboards via LoadWhiteboard to exit presentation mode")
	}
	if len(events) != 6 || events[5] != false {
		t.Fatalf("expected onPresentationChange(false) when LoadWhiteboard switches boards, got %v", events)
	}
	if cv.ActiveTool() != ToolRect {
		t.Fatalf("expected switching boards during presentation to restore pre-presentation tool ToolRect, got %q", cv.ActiveTool())
	}
	if gotVP := cv.Scene().Viewport; gotVP != boardBScene.Viewport {
		t.Fatalf("expected switched board B to keep its own viewport %+v, got %+v", boardBScene.Viewport, gotVP)
	}
}

func TestCopyAsMermaidContextMenuAndOrthogonalMermaidRoundTrip(t *testing.T) {
	var toasts []string
	var lastClipboard string
	cv := New(contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary {
			return []noteops.NoteSummary{
				{ID: "note-arch", Title: "System Architecture Spec"},
			}
		},
	})
	cv.SetOnToastInfo(func(msg string) {
		toasts = append(toasts, msg)
	})

	tt := ui.NewTesterWith(func(c *ui.Context) {
		lastClipboard = c.Services().ReadClipboard()
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-mermaid-copy"})
		})
	}, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// 1. Empty canvas: right-clicking blank canvas exposes "Copy as Mermaid" disabled.
	cv.LoadScene("wb-mermaid-copy", DefaultScene())
	tt.Frame()
	tt.RightClickAt(400, 300)
	tt.Frame()
	if !tt.HasText("Copy as Mermaid") {
		t.Fatalf("expected 'Copy as Mermaid' in blank-canvas context menu; texts=%v", tt.Texts())
	}
	cv.closeContextMenu()
	tt.Frame()

	// 2. Populate scene with top-to-bottom orthogonal connectors (both bound & endpoint-adjacent unbound),
	// a frame subgraph, and an attached NoteCard whose live note title should hydrate cleanly.
	scene := DefaultScene()
	scene.Elements = []Element{
		{
			ID: "fr_core", Type: ElementFrame, X: 60, Y: 40, Width: 560, Height: 420, Title: "Core Pipeline",
		},
		{
			ID: "n_ingest", Type: ElementRect, X: 100, Y: 100, Width: 240, Height: 76,
			StrokeColor: "blue", FillColor: "tint-blue", StrokeWidth: 2, StrokeStyle: StrokeSolid, Opacity: 1,
			Text: "Ingest Queue",
		},
		{
			ID: "n_worker", Type: ElementDiamond, X: 320, Y: 280, Width: 180, Height: 96,
			StrokeColor: "amber", FillColor: "tint-amber", StrokeWidth: 2, StrokeStyle: StrokeSolid, Opacity: 1,
			Text: "Validate Payload",
		},
		{
			ID: "nc_spec", Type: ElementNoteCard, NoteID: "note-arch", Title: "Stale Title",
			X: 700, Y: 280, Width: NoteCardCompactWidth, Height: NoteCardCompactHeight,
			DisplayMode: NoteCardCompact, Opacity: 1,
		},
		// Bound orthogonal connector (bottom -> top across wide X spread -> should vote TD cleanly).
		{
			ID: "arr_ortho_bound", Type: ElementArrow,
			StartPoint:     Point{X: 220, Y: 176},
			EndPoint:       Point{X: 410, Y: 280},
			StartBinding:   &ArrowBinding{ElementID: "n_ingest", Anchor: AnchorBottom},
			EndBinding:     &ArrowBinding{ElementID: "n_worker", Anchor: AnchorTop},
			Routing:        RoutingOrthogonal,
			StartArrowhead: ArrowheadNone,
			EndArrowhead:   ArrowheadArrow,
			StrokeStyle:    StrokeSolid,
			StrokeWidth:    2,
			Opacity:        1,
			Label:          "Dispatch",
		},
		// Unbound orthogonal dashed connector touching near the corner of wide n_ingest (>24pt from center anchor) -> nc_spec.
		{
			ID: "arr_ortho_unbound", Type: ElementArrow,
			StartPoint:     Point{X: 336, Y: 176},
			EndPoint:       Point{X: 700, Y: 320},
			Routing:        "ORTHOGONAL",
			StartArrowhead: ArrowheadNone,
			EndArrowhead:   ArrowheadArrow,
			StrokeStyle:    StrokeDashed,
			StrokeWidth:    2,
			Opacity:        1,
			Label:          "Trace Ref",
		},
	}
	cv.LoadScene("wb-mermaid-copy", scene)
	tt.Frame()

	// Ensure zero resting duplicate "Copy as Mermaid" controls before opening context menu.
	if tt.HasText("Copy as Mermaid") {
		t.Fatal("expected 'Copy as Mermaid' not to clutter resting canvas chrome")
	}

	// Open blank-canvas context menu and click "Copy as Mermaid".
	tt.RightClickAt(900, 650)
	tt.Frame()
	if !cv.ContextMenuOpen() {
		t.Fatal("expected blank-canvas context menu to open")
	}
	if err := tt.Click("Copy as Mermaid"); err != nil {
		t.Fatalf("click 'Copy as Mermaid': %v", err)
	}
	tt.Frame()

	if cv.ContextMenuOpen() {
		t.Fatal("expected context menu to close after clicking 'Copy as Mermaid'")
	}
	if len(toasts) != 1 || toasts[0] != "Copied as Mermaid" {
		t.Fatalf("expected single 'Copied as Mermaid' toast, got %v", toasts)
	}
	for _, want := range []string{
		"%%{init: {'flowchart': {'curve': 'stepBefore'}}}%%",
		"flowchart ",
		"Core Pipeline",
		"Ingest Queue",
		"Validate Payload",
		"System Architecture Spec",
		`-->|"Dispatch"|`,
		`-.->|"Trace Ref"|`,
	} {
		if !strings.Contains(lastClipboard, want) {
			t.Fatalf("expected %q in copied Mermaid clipboard:\n%s", want, lastClipboard)
		}
	}

	// Verify Mote's own Mermaid parser accepts the exported orthogonal Mermaid with zero errors.
	diag := renderers.ParseMermaid(lastClipboard)
	if diag == nil || diag.Error != "" {
		t.Fatalf("renderers.ParseMermaid failed on orthogonal SceneToMermaid output: diag=%+v\nMermaid:\n%s", diag, lastClipboard)
	}

	// Verify MermaidToScene round-trips the stepBefore directive back into RoutingOrthogonal connectors!
	roundTripped, err := MermaidToScene(lastClipboard)
	if err != nil {
		t.Fatalf("MermaidToScene(lastClipboard) failed: %v\nMermaid:\n%s", err, lastClipboard)
	}
	orthoArrows := 0
	for _, el := range roundTripped.Elements {
		if el.Type == ElementArrow {
			if el.Routing != RoutingOrthogonal {
				t.Fatalf("expected round-tripped connector %s to preserve RoutingOrthogonal, got %q", el.ID, el.Routing)
			}
			orthoArrows++
		}
	}
	if orthoArrows != 2 {
		t.Fatalf("expected 2 orthogonal arrows after round-trip, got %d", orthoArrows)
	}
}
