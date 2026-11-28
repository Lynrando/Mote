package editor

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/renderers"
	"github.com/Lynrando/Mote/internal/theme"
)

type countingMathRenderer struct {
	base           contracts.MathMermaidRenderer
	blockMathCalls int
}

func (r *countingMathRenderer) RenderBlockMath(c *ui.Context, latex string, maxWidth float32, dark bool) {
	r.blockMathCalls++
	r.base.RenderBlockMath(c, latex, maxWidth, dark)
}

func (r *countingMathRenderer) RenderInlineMath(c *ui.Context, latex string, fontSize float32, dark bool) {
	r.base.RenderInlineMath(c, latex, fontSize, dark)
}

func (r *countingMathRenderer) RenderMermaid(c *ui.Context, source string, maxWidth float32, dark bool) {
	r.base.RenderMermaid(c, source, maxWidth, dark)
}

func findAccessBlock(tt *ui.Tester, name string, nth int) (ui.Rect, bool) {
	seen := 0
	for _, acc := range tt.AccessAll() {
		if acc.Name == name {
			if seen == nth {
				return acc.Bounds, true
			}
			seen++
		}
	}
	return ui.Rect{}, false
}

func countAccessByName(tt *ui.Tester, name string) int {
	n := 0
	for _, acc := range tt.AccessAll() {
		if acc.Name == name {
			n++
		}
	}
	return n
}

func TestQuietHoverGutterHandlesHideOnTypeAndInsertSlashBelow(t *testing.T) {
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("First block text"),
			NewParagraphBlock("Second block text"),
		},
	}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_gutter", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_gutter",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// 1. At rest — even when focusedBlockID is set — ZERO block handles are visible!
	firstID := ed.doc.Blocks[0].ID
	ed.focusedBlockID = firstID
	ed.requestFocusBlockID = firstID
	tt.Move(8, 8)
	tt.Frame()
	tt.Frame()
	if countAccessByName(tt, "Add block below") != 0 || countAccessByName(tt, "Drag or click for options") != 0 {
		t.Fatalf("expected zero gutter handles when focused at rest without hover; access=%+v", tt.AccessAll())
	}

	// 2. Hovering first block reveals borderless '+' and '⋮⋮' side-by-side inside the 44pt gutter.
	r1, ok := findAccessBlock(tt, "paragraph", 0)
	if !ok {
		t.Fatalf("First paragraph block not found in accessibility tree")
	}
	tt.Move(r1.X+24, r1.Y+8)
	tt.Frame()
	addAcc, hasAdd := tt.Access("Add block below")
	gripAcc, hasGrip := tt.Access("Drag or click for options")
	if !hasAdd || !hasGrip {
		t.Fatalf("expected both '+' and '⋮⋮' handles on hover; hasAdd=%v hasGrip=%v", hasAdd, hasGrip)
	}
	if addAcc.Bounds.W != 20 || addAcc.Bounds.H != 22 || gripAcc.Bounds.W != 18 || gripAcc.Bounds.H != 22 {
		t.Fatalf("unexpected handle button geometry: add=%+v grip=%+v", addAcc.Bounds, gripAcc.Bounds)
	}
	if gripAcc.Bounds.X <= addAcc.Bounds.X {
		t.Fatalf("expected '+' to the left of '⋮⋮': add=%+v grip=%+v", addAcc.Bounds, gripAcc.Bounds)
	}

	// 3. Typing hides hover handles immediately, and moving pointer reveals them again!
	tt.ClickAt(r1.X+30, r1.Y+8)
	tt.Frame()
	tt.Type("!")
	tt.Frame()
	if !ed.typingHideHandles {
		t.Fatalf("expected typingHideHandles=true right after typing")
	}
	if countAccessByName(tt, "Add block below") != 0 || countAccessByName(tt, "Drag or click for options") != 0 {
		t.Fatalf("expected gutter handles hidden while typing")
	}

	// Pointer move resets typingHideHandles and brings handles right back.
	tt.Move(r1.X+44, r1.Y+10)
	tt.Frame()
	if ed.typingHideHandles {
		t.Fatalf("expected pointer move to reset typingHideHandles=false")
	}
	if countAccessByName(tt, "Add block below") != 1 || countAccessByName(tt, "Drag or click for options") != 1 {
		t.Fatalf("expected gutter handles revealed again after pointer move")
	}

	// 4. Clicking '+' on a non-empty block inserts a new empty paragraph below, focuses it, and opens Slash menu!
	if err := tt.Click("Add block below"); err != nil {
		t.Fatalf("click 'Add block below' failed: %v", err)
	}
	tt.Frame()
	if len(ed.doc.Blocks) != 3 || !ed.doc.Blocks[1].IsEmptyParagraph() {
		t.Fatalf("expected new empty paragraph inserted at index 1; blocks=%d", len(ed.doc.Blocks))
	}
	insertedID := ed.doc.Blocks[1].ID
	if ed.focusedBlockID != insertedID {
		t.Fatalf("expected focus on newly inserted paragraph %s, got %s", insertedID, ed.focusedBlockID)
	}
	if !ed.slashMenu.open || !ed.slashMenu.fromHandle || ed.slashMenu.blockID != insertedID {
		t.Fatalf("expected slashMenu open fromHandle on %s, got %+v", insertedID, ed.slashMenu)
	}
	if !tt.HasText("Toggle list") || !tt.HasText("Toggle heading 1") || !tt.HasText("Toggle heading 2") || !tt.HasText("Toggle heading 3") {
		t.Fatalf("expected Slash menu with Toggle list and Toggle heading 1..3; texts=%v", tt.Texts())
	}
}

func TestToggleHeadingShortcutSplitEnterEmptyPromptNestedHandlesAndUnwrap(t *testing.T) {
	// 1. Verify Slash & Turn-into items include Toggle list + Toggle heading 1..3.
	for _, want := range []struct {
		q, id, label string
	}{
		{"toggle list", "toggleBlock", "Toggle list"},
		{">#", "toggleH1", "Toggle heading 1"},
		{">##", "toggleH2", "Toggle heading 2"},
		{">###", "toggleH3", "Toggle heading 3"},
	} {
		items := FilterSlashCommands(want.q, nil)
		if len(items) == 0 || items[0].ID != want.id || items[0].Label != want.label {
			t.Fatalf("FilterSlashCommands(%q) = %+v, want top ID=%q Label=%q", want.q, items, want.id, want.label)
		}
	}

	tb := NewToggleBlock("Plain toggle", true)
	th2 := NewToggleHeadingBlock(2, "H2 toggle", true)
	if !blockMatchesTurnKind(tb, "toggleBlock") || blockMatchesTurnKind(tb, "toggleH2") {
		t.Fatalf("expected toggleBlock to match only toggleBlock")
	}
	if !blockMatchesTurnKind(th2, "toggleH2") || blockMatchesTurnKind(th2, "toggleBlock") || blockMatchesTurnKind(th2, "toggleH1") {
		t.Fatalf("expected toggleHeading(2) to match only toggleH2")
	}

	// 2. Mount an open empty toggleBlock in UI Tester:
	//    - Shows "Empty toggle. Click or drop blocks inside."
	//    - Typing "## Section" inside summary converts parent in-place to toggleHeading (level 2) with summary "Section"
	//    - Pressing Enter at end of summary inserts/focuses inside toggleHeadingContent without corrupting [summary, content]!
	ed := New(contracts.BlockEditorDeps{})
	toggle := NewToggleBlock("", true)
	ed.SetDocument("n_toggle", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{toggle}}))
	props := contracts.BlockEditorProps{
		NoteID:     "n_toggle",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Empty toggle. Click or drop blocks inside.") {
		t.Fatalf("expected empty open toggle to render 'Empty toggle. Click or drop blocks inside.', texts=%v", tt.Texts())
	}

	// Focus the toggle summary and type "## Section".
	sum, _ := ed.doc.Blocks[0].ToggleParts()
	ed.focusedBlockID = sum.ID
	ed.requestFocusBlockID = sum.ID
	tt.Frame()
	tt.Type("## Section")
	tt.Frame()

	rootToggle := ed.doc.Blocks[0]
	if rootToggle.Type != "toggleHeading" || rootToggle.HeadingLevel() != 2 {
		t.Fatalf("expected typing '## Section' in toggle summary to convert to toggleHeading(level=2), got type=%q level=%d",
			rootToggle.Type, rootToggle.HeadingLevel())
	}
	sum, content := rootToggle.ToggleParts()
	if got := sum.PlainText(); got != "Section" {
		t.Fatalf("expected summary text 'Section' with no literal '##', got %q", got)
	}
	if len(rootToggle.Children) != 2 {
		t.Fatalf("expected [summary, content] 2-child invariant preserved, got %d", len(rootToggle.Children))
	}

	// Press Enter at end of open toggle summary -> creates/focuses child inside toggleHeadingContent!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("Child item")
	tt.Frame()

	if len(rootToggle.Children) != 2 {
		t.Fatalf("expected [summary, content] 2-child structure intact after Enter, got %d", len(rootToggle.Children))
	}
	_, content = rootToggle.ToggleParts()
	if content == nil || len(content.Children) != 1 || content.Children[0].PlainText() != "Child item" {
		t.Fatalf("expected 'Child item' inside toggleHeadingContent, got %+v", content)
	}
	if tt.HasText("Empty toggle. Click or drop blocks inside.") {
		t.Fatalf("expected empty toggle prompt hidden once child block exists")
	}

	// Hovering nested child block shows ONLY the nested child's single handle pair (not duplicate parent+child handles).
	childRect, okChild := findAccessBlock(tt, "paragraph", 0)
	if !okChild {
		t.Fatalf("expected nested paragraph inside toggleHeadingContent")
	}
	tt.Move(childRect.X+20, childRect.Y+8)
	tt.Frame()
	if got := countAccessByName(tt, "Drag or click for options"); got != 1 {
		t.Fatalf("expected strictly 1 'Drag or click for options' handle when hovering nested toggle child, got %d", got)
	}

	// Pressing Enter on a CLOSED toggle summary inserts a sibling paragraph AFTER the toggle.
	rootToggle.SetToggleOpen(false)
	stSum := ed.getOrSyncRichState(sum)
	stSum.doc.SetSelection(stSum.doc.Text().Len(), stSum.doc.Text().Len())
	ed.splitRichBlockAtCaret(sum, stSum, props)
	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[1].Type != "paragraph" {
		t.Fatalf("expected Enter on closed toggle summary to insert sibling paragraph after toggle, got %d blocks", len(ed.doc.Blocks))
	}

	// Backspace at (0, 0) of toggleHeadingSummary unwraps toggleHeading(2) into heading(2) while preserving child blocks below it!
	stSum = ed.getOrSyncRichState(sum)
	stSum.doc.SetSelection(0, 0)
	if !ed.handleBackspaceAtStart(sum, props) {
		t.Fatalf("expected Backspace at start of toggleHeadingSummary to unwrap")
	}
	if ed.doc.Blocks[0].Type != "heading" || ed.doc.Blocks[0].HeadingLevel() != 2 || ed.doc.Blocks[0].PlainText() != "Section" {
		t.Fatalf("expected unwrapped H2 'Section', got type=%q lvl=%d text=%q",
			ed.doc.Blocks[0].Type, ed.doc.Blocks[0].HeadingLevel(), ed.doc.Blocks[0].PlainText())
	}
	if ed.doc.Blocks[1].PlainText() != "Child item" {
		t.Fatalf("expected child block 'Child item' preserved immediately below unwrapped heading, got %q", ed.doc.Blocks[1].PlainText())
	}
}

func TestStreamlinedSinglePreviewBlockMathPopover(t *testing.T) {
	counter := &countingMathRenderer{base: renderers.New()}
	ed := New(contracts.BlockEditorDeps{
		Renderer: counter,
	})
	mathBlk := NewBlockMathBlock(`a^2 + b^2 = c^2`)
	ed.SetDocument("n_math", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{mathBlk}}))
	props := contracts.BlockEditorProps{
		NoteID:     "n_math",
		Renderer:   counter,
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		counter.blockMathCalls = 0
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if counter.blockMathCalls != 1 {
		t.Fatalf("expected 1 RenderBlockMath call at rest, got %d", counter.blockMathCalls)
	}

	// Click the blockMath block on canvas -> opens compact block-math-popover.
	var mathBounds ui.Rect
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Bounds.W > 200 {
			mathBounds = acc.Bounds
			break
		}
	}
	if mathBounds.W == 0 {
		t.Fatalf("expected clickable blockMath button on canvas")
	}
	tt.ClickAt(mathBounds.X+mathBounds.W/2, mathBounds.Y+mathBounds.H/2)
	tt.Frame()
	tt.Frame()

	if ed.mathEditBlockID != ed.doc.Blocks[0].ID {
		t.Fatalf("expected mathEditBlockID=%q, got %q", ed.doc.Blocks[0].ID, ed.mathEditBlockID)
	}
	if !tt.HasText("Done") {
		t.Fatalf("expected compact 'Done' button in math popover; texts=%v", tt.Texts())
	}
	// CRITICAL: Must NOT render a second duplicate RenderBlockMath preview inside the popover!
	if counter.blockMathCalls != 1 {
		t.Fatalf("expected strictly 1 RenderBlockMath call on screen while popover is open (no duplicate preview), got %d", counter.blockMathCalls)
	}

	// Typing updates blk.AttrString("latex") live while keeping strictly 1 preview!
	tt.Type(` + \lambda`)
	tt.Frame()
	if got := ed.doc.Blocks[0].AttrString("latex"); !strings.Contains(got, `\lambda`) {
		t.Fatalf("expected live-updated latex containing \\lambda, got %q", got)
	}
	if counter.blockMathCalls != 1 {
		t.Fatalf("expected strictly 1 RenderBlockMath call after live edit, got %d", counter.blockMathCalls)
	}

	// Shift+Enter inserts a newline without closing the popover!
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Frame()
	if ed.mathEditBlockID == "" {
		t.Fatalf("expected Shift+Enter to keep math popover open for multi-line LaTeX")
	}
	tt.Type(`x = 1`)
	tt.Frame()
	if got := ed.doc.Blocks[0].AttrString("latex"); !strings.Contains(got, "\nx = 1") {
		t.Fatalf("expected Shift+Enter newline in latex, got %q", got)
	}

	// Plain Enter commits and closes the popover cleanly!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ed.mathEditBlockID != "" {
		t.Fatalf("expected Enter (without Shift) to commit and close math popover, mathEditBlockID=%q", ed.mathEditBlockID)
	}
}
