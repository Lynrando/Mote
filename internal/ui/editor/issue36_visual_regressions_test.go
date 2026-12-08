package editor

import (
	"image"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestIssue36InlineMathBaselineAlignmentAndTaskCheckbox(t *testing.T) {
	// 1. Unit-level check of baseline-split metrics across all inline math shapes.
	reg := newInlineRegistry()
	emcAtt := makeInlineMathAttachmentWithReg(reg, "im_emc", `E = mc^2`)
	fracAtt := makeInlineMathAttachmentWithReg(reg, "im_frac", `\frac{a}{b}`)
	subAtt := makeInlineMathAttachmentWithReg(reg, "im_sub", `x_i`)
	supAtt := makeInlineMathAttachmentWithReg(reg, "im_sup", `x^2`)
	emptyAtt := makeInlineMathAttachmentWithReg(reg, "im_empty", "")

	for _, tc := range []struct {
		key string
		att *richtextAttachmentCheck
	}{
		{"im_emc", &richtextAttachmentCheck{w: emcAtt.Width, h: emcAtt.Height}},
		{"im_frac", &richtextAttachmentCheck{w: fracAtt.Width, h: fracAtt.Height}},
		{"im_sub", &richtextAttachmentCheck{w: subAtt.Width, h: subAtt.Height}},
		{"im_sup", &richtextAttachmentCheck{w: supAtt.Width, h: supAtt.Height}},
		{"im_empty", &richtextAttachmentCheck{w: emptyAtt.Width, h: emptyAtt.Height}},
	} {
		m, ok := reg.mathMetrics[tc.key]
		if !ok {
			t.Fatalf("missing mathMetrics entry for %s", tc.key)
		}
		if m.ascent <= 0 || m.descent <= 0 {
			t.Fatalf("%s expected positive baseline ascent & descent, got %+v", tc.key, m)
		}
		if math.Abs(float64((m.ascent+m.descent)-tc.att.h)) > 0.01 {
			t.Fatalf("%s ascent(%.2f)+descent(%.2f) != attachment.Height(%.2f)", tc.key, m.ascent, m.descent, tc.att.h)
		}
	}

	// Verify fractions extend both above and below the baseline, and subscripts add descent.
	if reg.mathMetrics["im_frac"].descent <= 5 {
		t.Fatalf("expected fraction \\frac{a}{b} descent > 5pt below baseline, got %.2f", reg.mathMetrics["im_frac"].descent)
	}
	if reg.mathMetrics["im_sub"].descent <= reg.mathMetrics["im_sup"].descent {
		t.Fatalf("expected subscript x_i descent (%.2f) > superscript x^2 descent (%.2f)",
			reg.mathMetrics["im_sub"].descent, reg.mathMetrics["im_sup"].descent)
	}

	// Verify StyleInlineMathSpan + NormalizeAttachmentBaselineSpans split ObjectHeight into pure ascent.
	sp := ui.Span{Text: "\uFFFC", ObjectWidth: emcAtt.Width, ObjectHeight: emcAtt.Height}
	StyleInlineMathSpan(inlineMathTag+"im_emc", &sp, reg)
	if sp.ObjectDescent != reg.mathMetrics["im_emc"].descent {
		t.Fatalf("StyleInlineMathSpan ObjectDescent = %.2f, want %.2f", sp.ObjectDescent, reg.mathMetrics["im_emc"].descent)
	}
	out := NormalizeAttachmentBaselineSpans([]ui.Span{sp})
	if math.Abs(float64(out[0].ObjectHeight-reg.mathMetrics["im_emc"].ascent)) > 0.01 {
		t.Fatalf("NormalizeAttachmentBaselineSpans ObjectHeight = %.2f, want ascent %.2f",
			out[0].ObjectHeight, reg.mathMetrics["im_emc"].ascent)
	}
	if math.Abs(float64(out[0].ObjectDescent-reg.mathMetrics["im_emc"].descent)) > 0.01 {
		t.Fatalf("NormalizeAttachmentBaselineSpans ObjectDescent = %.2f, want descent %.2f",
			out[0].ObjectDescent, reg.mathMetrics["im_emc"].descent)
	}

	// 2. Render a taskList with plain text vs inline $E = mc^2$, empty pill, and fraction inside BlockEditor.
	plainPara := NewParagraphBlock("Type E = mc2 or /math for equations")
	mathPara := &BlockNode{
		ID:   nextBlockID(),
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "Type "},
			{Type: "inlineMath", Attrs: map[string]any{"latex": `E = mc^2`}},
			{Type: "text", Text: " or /math for equations"},
		},
	}
	emptyPara := &BlockNode{
		ID:   nextBlockID(),
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "Insert "},
			{Type: "inlineMath", Attrs: map[string]any{"latex": ""}},
			{Type: "text", Text: " inline"},
		},
	}
	fracPara := &BlockNode{
		ID:   nextBlockID(),
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "Ratio "},
			{Type: "inlineMath", Attrs: map[string]any{"latex": `\frac{a}{b}`}},
			{Type: "text", Text: " done"},
		},
	}

	taskList := &BlockNode{
		ID:   nextBlockID(),
		Type: "taskList",
		Children: []*BlockNode{
			{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": false}, Children: []*BlockNode{plainPara}},
			{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": false}, Children: []*BlockNode{mathPara}},
			{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": false}, Children: []*BlockNode{emptyPara}},
			{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": false}, Children: []*BlockNode{fracPara}},
		},
	}

	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
	})
	ed.SetDocument("n_issue36_math", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{taskList}}))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue36_math",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Move(4, 4)
	tt.Frame()
	tt.Frame()

	// Locate all 4 task checkboxes in top-to-bottom order.
	var cbRects []ui.Rect
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleCheckBox {
			cbRects = append(cbRects, acc.Bounds)
		}
	}
	if len(cbRects) != 4 {
		t.Fatalf("expected 4 task checkboxes, got %d", len(cbRects))
	}

	// Confirm the inline $E = mc^2$ task item did NOT inflate row height relative to the plain text task item
	// (accounting for the slight baseline shift that centers cbRects[1] onto the math row's optical midpoint).
	plainRowStep := cbRects[1].Y - cbRects[0].Y
	mathRowStep := cbRects[2].Y - cbRects[1].Y
	avgStep := (plainRowStep + mathRowStep) / 2
	if math.Abs(float64(plainRowStep-avgStep)) > 2.5 || math.Abs(float64(mathRowStep-avgStep)) > 2.5 {
		t.Fatalf("inline $E = mc^2$ inflated taskItem height: plainStep=%.1f mathStep=%.1f", plainRowStep, mathRowStep)
	}

	// Inspect rendered pixels in Task 1 ("Type " + $E = mc^2$ + " or /math...") to verify visual vertical alignment!
	img := tt.Image()
	liveTasks := ed.doc.Blocks[0].Children
	mathParaID := liveTasks[1].Children[0].ID
	emptyParaID := liveTasks[2].Children[0].ID
	fracParaID := liveTasks[3].Children[0].ID

	stMath := ed.richStates[mathParaID]
	if stMath == nil || len(stMath.reg.mathRects) != 1 {
		t.Fatalf("expected 1 recorded inline math rect in mathPara (%s), got %+v", mathParaID, stMath)
	}
	var mathKey string
	var mathRect ui.Rect
	for k, r := range stMath.reg.mathRects {
		mathKey = k
		mathRect = r
	}
	mathAscent := stMath.reg.mathMetrics[mathKey].ascent
	mathBaselineY := mathRect.Y + mathAscent

	// Measure ink bounding Y range of "Type" (just left of mathRect) vs "$E = mc^2$" (inside mathRect) vs "or /math" (just right of mathRect).
	rowTop := int(cbRects[1].Y - 8)
	rowBot := int(cbRects[1].Y + cbRects[1].H + 12)
	scanInkY := func(x0, x1 int) (minY, maxY, count int) {
		minY = 1 << 30
		maxY = -1
		b := img.Bounds()
		x0 = max(b.Min.X, x0)
		x1 = min(b.Max.X, x1)
		y0 := max(b.Min.Y, rowTop)
		y1 := min(b.Max.Y, rowBot)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if px.R < 180 && px.G < 180 && px.B < 180 {
					count++
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}
		return minY, maxY, count
	}

	// "Type" sits between the checkbox right edge + 8pt gap and mathRect.X - 2.
	typeMinY, typeMaxY, typeCnt := scanInkY(int(cbRects[1].X+cbRects[1].W+8), int(mathRect.X-2))
	mathMinY, mathMaxY, mathCnt := scanInkY(int(mathRect.X+2), int(mathRect.X+mathRect.W-2))
	afterMinY, afterMaxY, afterCnt := scanInkY(int(mathRect.X+mathRect.W+2), int(mathRect.X+mathRect.W+80))

	if typeCnt < 10 || mathCnt < 10 || afterCnt < 10 {
		t.Fatalf("expected ink in Type(%d), math(%d), and after(%d)", typeCnt, mathCnt, afterCnt)
	}

	// "E = mc^2" has no descenders, so its bottommost ink pixel sits squarely on the text baseline,
	// matching "or /math" (which also starts with "or" on the baseline, plus "/" extending slightly below).
	// Previously E = mc^2 floated 5.5+ pt ABOVE "Type" & "or /math". Now their ink bottoms align tightly!
	mathInkBottom := float32(mathMaxY)
	if math.Abs(float64(mathInkBottom-mathBaselineY)) > 2.5 {
		t.Fatalf("expected E=mc^2 ink bottom (%.1f) close to mathBaselineY (%.1f)", mathInkBottom, mathBaselineY)
	}
	// Compare visual vertical midpoint of "E = mc^2" vs "Type" and checkbox center.
	typeMidY := float32(typeMinY+typeMaxY) / 2
	mathMidY := float32(mathMinY+mathMaxY) / 2
	afterMidY := float32(afterMinY+afterMaxY) / 2
	cbMidY := cbRects[1].Y + cbRects[1].H/2

	if math.Abs(float64(mathMidY-afterMidY)) > 3.0 {
		t.Fatalf("inline math vertical midpoint (%.1f, y=%d..%d) misaligned with trailing text (%.1f, y=%d..%d)",
			mathMidY, mathMinY, mathMaxY, afterMidY, afterMinY, afterMaxY)
	}
	if math.Abs(float64(cbMidY-typeMidY)) > 3.5 {
		t.Fatalf("task checkbox center (%.1f) misaligned with 'Type' text ink center (%.1f, y=%d..%d)",
			cbMidY, typeMidY, typeMinY, typeMaxY)
	}
	// Checkbox centers optically on the text baseline/x-height ("Type"), while "E = mc^2" has
	// no descenders plus a superscript ^2 shifting its bounding-box midpoint ~3.5-3.8pt upward
	// depending on OS font metrics (macOS SF Pro vs Linux DejaVu/Liberation).
	if math.Abs(float64(cbMidY-mathMidY)) > 4.5 {
		t.Fatalf("task checkbox center (%.1f) misaligned with inline math ink center (%.1f, y=%d..%d)",
			cbMidY, mathMidY, mathMinY, mathMaxY)
	}

	// Also verify Task 2 (empty "√x New equation" pill) and Task 3 (\frac{a}{b}) recorded valid baseline-aligned rects.
	stEmpty := ed.richStates[emptyParaID]
	stFrac := ed.richStates[fracParaID]
	if stEmpty == nil || len(stEmpty.reg.mathRects) != 1 || stFrac == nil || len(stFrac.reg.mathRects) != 1 {
		t.Fatalf("expected recorded rects for empty pill and fraction")
	}
	for k, r := range stEmpty.reg.mathRects {
		cb2Mid := cbRects[2].Y + cbRects[2].H/2
		pillMid := r.Y + r.H/2
		if math.Abs(float64(pillMid-cb2Mid)) > 4.0 {
			t.Fatalf("empty equation pill %s vertical center (%.1f) misaligned with task checkbox (%.1f)", k, pillMid, cb2Mid)
		}
	}
	for k, r := range stFrac.reg.mathRects {
		m := stFrac.reg.mathMetrics[k]
		if r.H < m.ascent+m.descent-1 {
			t.Fatalf("fraction rect height %.1f smaller than ascent+descent (%.1f)", r.H, m.ascent+m.descent)
		}
	}
	_ = image.Rect
	_ = strings.TrimSpace
}

type richtextAttachmentCheck struct {
	w, h float32
}

func TestIssue36BlockMenuAndSelectionNoLeftGutterBleed(t *testing.T) {
	colBlk := NewCollectionBlock("db-embed-1", "Embedded Roadmap")
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("Intro paragraph"),
			colBlk,
		},
	}

	var cardBounds ui.Rect
	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		RenderEmbeddedCollection: func(c *ui.Context, blockID, databaseID string, _, _ bool) {
			card := ui.Column(c).Key("test-embed-card-"+blockID).
				FillWidth().
				Height(120).
				Radius(design.SurfaceRadiusCard()).
				Background(design.ColorCard()).
				Border(1, design.ColorBorder()).
				Padding(12)
			card.Children(func() {
				ui.Text(c, "Embedded Roadmap").Font(theme.UIFamily()).FontSize(13).TextColor(design.ColorForeground())
			})
			cardBounds = card.Bounds()
		},
	})
	ed.SetDocument("n_issue36_gutter", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue36_gutter",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Box(c).Fill().Background(theme.BgBody()).Children(func() {
				ed.Render(c, props)
			})
		})
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Move(4, 4)
	tt.Frame()
	tt.Frame()

	if cardBounds.W < 200 || cardBounds.X < EditorTopHandleGutterWidth {
		t.Fatalf("unexpected embedded card bounds: %+v", cardBounds)
	}

	// Sample a pixel strictly inside the left gutter (halfway across the 48pt handle gutter, below handle icons).
	gutterX := int(cardBounds.X - 24)
	gutterY := int(cardBounds.Y + cardBounds.H - 16)
	restImg := tt.Image()
	paperPx := restImg.RGBAAt(gutterX, gutterY)

	// 1. Opening the ⋮⋮ block action menu on the Collection block must NOT paint BlockHover() into the left gutter!
	ed.blockMenuID = colBlk.ID
	tt.Frame()
	tt.Frame()
	menuImg := tt.Image()
	menuGutterPx := menuImg.RGBAAt(gutterX, gutterY)
	if menuGutterPx != paperPx {
		t.Fatalf("blockMenuOpen bled tint into left gutter at (%d,%d): rest=%+v menuOpen=%+v",
			gutterX, gutterY, paperPx, menuGutterPx)
	}

	// 2. Selecting the Collection block must NOT bleed into the left gutter AND must stroke snugly on cardBounds!
	ed.blockMenuID = ""
	ed.selectedBlockID = colBlk.ID
	tt.Frame()
	tt.Frame()
	selImg := tt.Image()
	selGutterPx := selImg.RGBAAt(gutterX, gutterY)
	if selGutterPx != paperPx {
		t.Fatalf("selectedBlockID bled highlight into left gutter at (%d,%d): rest=%+v selected=%+v",
			gutterX, gutterY, paperPx, selGutterPx)
	}
	// Check BrandAccent selection ring right on the card's left edge (snug alignment with card border).
	ringFound := false
	for dx := -1; dx <= 1; dx++ {
		px := selImg.RGBAAt(int(cardBounds.X)+dx, int(cardBounds.Y+cardBounds.H/2))
		if px.B > px.R+60 {
			ringFound = true
			break
		}
	}
	if !ringFound {
		t.Fatalf("expected BrandAccent selection ring aligned snugly along card left border x=%.1f", cardBounds.X)
	}
}
