package editor

import (
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/renderers"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestIssue28NotionBlockMathEmptyBarTransparentRestAndSingleSurfacePopover(t *testing.T) {
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewBlockMathBlock(""),
			NewBlockMathBlock(`|x| = \begin{cases} x, &\quad x \geq 0 \\ -x, &\quad x < 0 \end{cases}`),
		},
	}
	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
	})
	ed.SetDocument("n_issue28_bmath", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue28_bmath",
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

	// 1. Empty block math displays Notion's "TeX" + "Add a TeX equation" bar (no legacy "Enter LaTeX formula…").
	if !tt.HasText("TeX") || !tt.HasText("Add a TeX equation") {
		t.Fatalf("expected Notion empty block math bar ('TeX' + 'Add a TeX equation'), texts=%v", tt.Texts())
	}
	if tt.HasText("Enter LaTeX formula…") {
		t.Fatalf("legacy 'Enter LaTeX formula…' placeholder must not appear")
	}

	// Collect both blockMath button bounds on canvas.
	var mathButtons []ui.AccessInfo
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Bounds.W > 200 {
			mathButtons = append(mathButtons, acc)
		}
	}
	if len(mathButtons) != 2 {
		t.Fatalf("expected 2 blockMath buttons on canvas, got %d (%+v)", len(mathButtons), tt.AccessAll())
	}
	emptyBounds := mathButtons[0].Bounds
	formulaBounds := mathButtons[1].Bounds

	imgRest := tt.Image()
	// Sample blank paper far below both blocks.
	paperPx := imgRest.RGBAAt(int(formulaBounds.X+24), int(formulaBounds.Y+formulaBounds.H+40))

	// Empty block math has a subtle translucent wash (differs gently from blank paper, NOT opaque CodeBorder).
	emptyFillPx := imgRest.RGBAAt(int(emptyBounds.X+emptyBounds.W-16), int(emptyBounds.Y+emptyBounds.H/2))
	if emptyFillPx == paperPx {
		t.Fatalf("expected empty block math bar to have subtle wash fill distinct from blank paper (%+v)", paperPx)
	}

	// 2. Non-empty block math has 100% transparent background at rest (outer horizontal margin matches paper)!
	restPadPx := imgRest.RGBAAt(int(formulaBounds.X+12), int(formulaBounds.Y+12))
	if restPadPx != paperPx {
		t.Fatalf("expected non-empty blockMath background at rest (%+v) to match paper (%+v) with zero CodeBg box",
			restPadPx, paperPx)
	}

	// Hovering non-empty block math reveals subtle wash hover.
	tt.Move(formulaBounds.X+12, formulaBounds.Y+12)
	tt.Frame()
	hoverPadPx := tt.Image().RGBAAt(int(formulaBounds.X+12), int(formulaBounds.Y+12))
	if hoverPadPx == paperPx {
		t.Fatalf("expected subtle wash hover highlight when hovering blockMath")
	}

	// 3. Click empty "Add a TeX equation" bar -> opens Notion single-surface popover (420pt wide) with borderless input + Accent "Done ↵".
	if err := tt.Click("Add a TeX equation"); err != nil {
		t.Fatalf("Click 'Add a TeX equation' failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if ed.mathEditBlockID != ed.doc.Blocks[0].ID {
		t.Fatalf("expected mathEditBlockID=%q, got %q", ed.doc.Blocks[0].ID, ed.mathEditBlockID)
	}
	if !tt.HasText("Done") || !tt.HasText("↵") {
		t.Fatalf("expected 'Done' and '↵' in block-math-popover; texts=%v", tt.Texts())
	}

	taAcc, hasTA := tt.Access("LaTeX equation")
	doneAcc, hasDone := tt.Access("Done")
	if !hasTA || !hasDone {
		t.Fatalf("expected accessible 'LaTeX equation' textarea and 'Done' button; hasTA=%v hasDone=%v", hasTA, hasDone)
	}
	if doneAcc.Bounds.H != 28 {
		t.Fatalf("expected compact 28pt Accent Done button height, got %.1f", doneAcc.Bounds.H)
	}

	// Verify single-surface popover: pixel inside textarea background (clear of placeholder text, near right edge)
	// matches outer popover padding pixel (zero nested NewTextarea border/fill box!).
	imgPop := tt.Image()
	outerPopPx := imgPop.RGBAAt(int(taAcc.Bounds.X-6), int(taAcc.Bounds.Y+taAcc.Bounds.H/2))
	innerTAPx := imgPop.RGBAAt(int(taAcc.Bounds.X+taAcc.Bounds.W-8), int(taAcc.Bounds.Y+taAcc.Bounds.H/2))
	if outerPopPx != innerTAPx {
		t.Fatalf("expected single-surface popover (outer=%+v == textarea bg=%+v, zero nested field box)", outerPopPx, innerTAPx)
	}

	// Verify Done button uses Brand Accent fill (blue in default Apple Glass surface, R < B).
	doneFillPx := imgPop.RGBAAt(int(doneAcc.Bounds.X+4), int(doneAcc.Bounds.Y+4))
	if !(doneFillPx.B > doneFillPx.R+80) {
		t.Fatalf("expected Brand Accent blue fill on Done button, got %+v", doneFillPx)
	}

	// 4. Live typing updates blockMath latex; Shift+Enter adds newline and aligns Done button to top; Enter commits & closes.
	tt.Type(`\frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`)
	tt.Frame()
	if got := ed.doc.Blocks[0].AttrString("latex"); got != `\frac{-b \pm \sqrt{b^2 - 4ac}}{2a}` {
		t.Fatalf("expected live blockMath latex update, got %q", got)
	}

	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type(`x \geq 0`)
	tt.Frame()
	if ed.mathEditBlockID == "" {
		t.Fatalf("expected Shift+Enter to keep block-math-popover open")
	}
	if got := ed.doc.Blocks[0].AttrString("latex"); !strings.Contains(got, "\nx \\geq 0") {
		t.Fatalf("expected multi-line latex after Shift+Enter, got %q", got)
	}

	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ed.mathEditBlockID != "" {
		t.Fatalf("expected Enter to commit and close block-math-popover")
	}

	// 5. Verify 2x Retina scale renders the whole editor cleanly without panic or blank output.
	tt.SetScale(2.0)
	tt.Frame()
	img2x := tt.Image()
	if img2x.Bounds().Dx() != 1920 || img2x.Bounds().Dy() != 1280 {
		t.Fatalf("expected 1920x1280 Retina image at 2x scale, got %v", img2x.Bounds())
	}
}

func TestIssue28InlineMathTransparentTeXNewEquationPillAndSingleSurfacePopover(t *testing.T) {
	// 1. Check makeInlineMathAttachment metrics & empty "New equation" pill metadata.
	emptyAtt := makeInlineMathAttachment("im_empty", "   ")
	if emptyAtt.Name != "New equation" || emptyAtt.Height < 20 {
		t.Fatalf("expected empty inlineMath attachment Name='New equation', got Name=%q W=%.1f H=%.1f",
			emptyAtt.Name, emptyAtt.Width, emptyAtt.Height)
	}
	fracAtt := makeInlineMathAttachment("im_frac", `\frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`)
	simpleAtt := makeInlineMathAttachment("im_simple", `x`)
	if fracAtt.Height <= simpleAtt.Height+6 || fracAtt.Width <= simpleAtt.Width+30 {
		t.Fatalf("expected real 2D LayoutMath sizing for fraction attachment (frac=%.1fx%.1f vs simple=%.1fx%.1f)",
			fracAtt.Width, fracAtt.Height, simpleAtt.Width, simpleAtt.Height)
	}

	// 2. Mount editor with empty inlineMath, non-empty inlineMath, and a plain paragraph for selection -> inlineMath conversion.
	p0 := &BlockNode{
		ID:   nextBlockID(),
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "Empty: "},
			{Type: "inlineMath", Attrs: map[string]any{"latex": ""}},
			{Type: "text", Text: " and formula: "},
			{Type: "inlineMath", Attrs: map[string]any{"latex": `E = mc^2`}},
		},
	}
	p1 := NewParagraphBlock("Compute a^2 + b^2 now")

	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
	})
	ed.SetDocument("n_issue28_imath", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{p0, p1}}))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue28_imath",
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

	// Verify live recorded attachment rects in p0's inlineRegistry, and check pixel fills!
	st0 := ed.richStates[ed.doc.Blocks[0].ID]
	if st0 == nil || len(st0.reg.mathRects) != 2 {
		t.Fatalf("expected 2 live inlineMath rects recorded in p0 registry, got %+v", st0)
	}
	var emptyRect, formulaRect ui.Rect
	for k, im := range st0.reg.inlineMaths {
		if strings.TrimSpace(attrStr(im.Attrs, "latex")) == "" {
			emptyRect = st0.reg.mathRects[k]
		} else {
			formulaRect = st0.reg.mathRects[k]
		}
	}
	if emptyRect.W <= 0 || formulaRect.W <= 0 {
		t.Fatalf("expected positive attachment rects: empty=%+v formula=%+v", emptyRect, formulaRect)
	}

	img := tt.Image()
	paperPx := img.RGBAAt(int(formulaRect.X+formulaRect.W+40), int(formulaRect.Y+2))
	// Non-empty inline math top-left corner at rest is 100% transparent (matches paper, ZERO CodeChip box)!
	formulaCornerPx := img.RGBAAt(int(formulaRect.X+1), int(formulaRect.Y+1))
	if formulaCornerPx != paperPx {
		t.Fatalf("expected non-empty inlineMath corner at rest (%+v) to be 100%% transparent matching paper (%+v)",
			formulaCornerPx, paperPx)
	}
	// Empty inline math pill ("√x New equation") has subtle wash pill fill (differs from paper, NOT CodeChipBorder).
	emptyCornerPx := img.RGBAAt(int(emptyRect.X+4), int(emptyRect.Y+2))
	if emptyCornerPx == paperPx {
		t.Fatalf("expected empty inlineMath 'New equation' pill to have subtle wash fill distinct from paper")
	}
	_ = color.RGBA{}

	// 3. Select "a^2 + b^2" in p1 -> click "Inline equation" -> verify single-surface popover & multi-keystroke live editing!
	blk1 := ed.doc.Blocks[1]
	st1 := ed.getOrSyncRichState(blk1)
	ed.focusedBlockID = blk1.ID
	ed.requestFocusBlockID = blk1.ID
	st1.doc.SetSelection(8, 17) // "a^2 + b^2"
	tt.Frame()
	tt.Frame()

	if err := tt.Click("Inline equation"); err != nil {
		t.Fatalf("Click 'Inline equation' failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if ed.inlineMathEditBlockID != blk1.ID {
		t.Fatalf("expected inline-math-popover open for %s, got %q", blk1.ID, ed.inlineMathEditBlockID)
	}
	inpAcc, hasInp := tt.Access("Inline LaTeX equation")
	doneAcc, hasDone := tt.Access("Done")
	if !hasInp || !hasDone {
		t.Fatalf("expected accessible inline math input and Done button; hasInp=%v hasDone=%v", hasInp, hasDone)
	}

	// Verify single-surface popover (zero nested design.NewField box) and popover anchored below inline equation.
	imgInlinePop := tt.Image()
	outerPop := imgInlinePop.RGBAAt(int(inpAcc.Bounds.X-6), int(inpAcc.Bounds.Y+inpAcc.Bounds.H/2))
	innerInp := imgInlinePop.RGBAAt(int(inpAcc.Bounds.X+inpAcc.Bounds.W-6), int(inpAcc.Bounds.Y+inpAcc.Bounds.H/2))
	if outerPop != innerInp {
		t.Fatalf("expected single-surface inline-math-popover (outer=%+v == input=%+v, zero nested NewField)", outerPop, innerInp)
	}
	if doneAcc.Bounds.H != 28 {
		t.Fatalf("expected 28pt Accent Done button in inline-math-popover, got %.1f", doneAcc.Bounds.H)
	}

	// Move caret to end of input and type multiple keystrokes -> must NOT lose focus on first keystroke!
	tt.Key(ui.Cmd, ui.KeyRight)
	tt.Type(` = c^2`)
	tt.Frame()
	if ed.inlineMathEditBlockID != blk1.ID {
		t.Fatalf("expected inline-math-popover to remain open while typing")
	}
	var gotLatex string
	for _, in := range blk1.Inlines {
		if in.Type == "inlineMath" {
			gotLatex = attrStr(in.Attrs, "latex")
		}
	}
	if gotLatex != `a^2 + b^2 = c^2` {
		t.Fatalf("expected multi-keystroke live inlineMath latex 'a^2 + b^2 = c^2', got %q", gotLatex)
	}

	// Press Enter -> closes inline-math-popover and places caret right after the inline equation in blk1!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ed.inlineMathEditBlockID != "" {
		t.Fatalf("expected Enter to close inline-math-popover")
	}
	tt.Type("!")
	tt.Frame()
	if !strings.Contains(blk1.PlainText(), "! now") {
		t.Fatalf("expected typing after closing inline-math-popover to insert right after inline equation, plain=%q", blk1.PlainText())
	}

	// 4. Click existing inline equation on canvas (`formulaRect` in p0) -> opens inline-math-popover anchored right below `formulaRect`!
	tt.ClickAt(formulaRect.X+formulaRect.W/2, formulaRect.Y+formulaRect.H/2)
	tt.Frame()
	tt.Frame()
	if ed.inlineMathEditBlockID != ed.doc.Blocks[0].ID {
		t.Fatalf("expected clicking existing inlineMath attachment to open inline-math-popover, got %q", ed.inlineMathEditBlockID)
	}
	reopenedInp, okInp := tt.Access("Inline LaTeX equation")
	if !okInp {
		t.Fatalf("expected Inline LaTeX equation input after clicking inlineMath attachment")
	}
	if reopenedInp.Bounds.Y < formulaRect.Y+formulaRect.H || reopenedInp.Bounds.Y > formulaRect.Y+formulaRect.H+48 {
		t.Fatalf("expected inline-math-popover hung neatly below clicked inline equation (eqBottom=%.1f, inpY=%.1f)",
			formulaRect.Y+formulaRect.H, reopenedInp.Bounds.Y)
	}
	if err := tt.Click("Done"); err != nil {
		t.Fatalf("Click 'Done' failed: %v", err)
	}
	tt.Frame()
	if ed.inlineMathEditBlockID != "" {
		t.Fatalf("expected clicking Done to close inline-math-popover")
	}

	// Verify Dark mode + 2x Retina rendering as well!
	_ = design.ColorWashSubtle()
	tt.SetDark(true)
	tt.SetScale(2.0)
	tt.Frame()
	if tt.Image().Bounds().Dx() != 1920 {
		t.Fatalf("expected 1920px width at 2x Retina")
	}
}
