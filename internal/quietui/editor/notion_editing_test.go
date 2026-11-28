package editor

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestNotionBackspaceUnwrapMergeAndNonTextBlockDelete(t *testing.T) {
	deletedLabels := []string{}
	var lastUndo func()
	ed := New(contracts.BlockEditorDeps{
		OnBlockDeleted: func(label string, undo func()) {
			deletedLabels = append(deletedLabels, label)
			lastUndo = undo
		},
	})
	props := contracts.BlockEditorProps{NoteID: "n_notion_edit"}

	// 1. Backspace at start of heading degrades to paragraph.
	h1 := NewHeadingBlock(1, "标题文本")
	p2 := NewParagraphBlock("第二段")
	ed.doc = &DocumentAST{Blocks: []*BlockNode{h1, p2}}
	ed.lastProps = props
	ed.hasLastProps = true

	if !ed.handleBackspaceAtStart(h1, props) {
		t.Fatalf("expected Backspace on heading to succeed")
	}
	if ed.doc.Blocks[0].Type != "paragraph" || ed.doc.Blocks[0].PlainText() != "标题文本" {
		t.Fatalf("expected heading to degrade to paragraph preserving text, got type=%q text=%q", ed.doc.Blocks[0].Type, ed.doc.Blocks[0].PlainText())
	}

	// 2. Backspace at start of non-empty paragraph merges into previous paragraph.
	if !ed.handleBackspaceAtStart(p2, props) {
		t.Fatalf("expected Backspace on second paragraph to merge")
	}
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].PlainText() != "标题文本第二段" {
		t.Fatalf("expected merged text '标题文本第二段', got len=%d text=%q", len(ed.doc.Blocks), ed.doc.Blocks[0].PlainText())
	}

	// 3. Backspace at start of taskList first item unwraps to paragraph.
	tl := NewTaskListBlock(false, "待办一")
	ed.doc = &DocumentAST{Blocks: []*BlockNode{tl}}
	taskPara := tl.Children[0].Children[0]
	if !ed.handleBackspaceAtStart(taskPara, props) {
		t.Fatalf("expected Backspace on taskItem to unwrap")
	}
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" || ed.doc.Blocks[0].PlainText() != "待办一" {
		t.Fatalf("expected unwrapped paragraph '待办一', got type=%q text=%q", ed.doc.Blocks[0].Type, ed.doc.Blocks[0].PlainText())
	}

	// 4. Backspace at start of blockquote unwraps to paragraph.
	bq := NewBlockquoteBlock("引用内容")
	ed.doc = &DocumentAST{Blocks: []*BlockNode{bq}}
	if !ed.handleBackspaceAtStart(bq.Children[0], props) {
		t.Fatalf("expected Backspace on blockquote to unwrap")
	}
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" || ed.doc.Blocks[0].PlainText() != "引用内容" {
		t.Fatalf("expected unwrapped blockquote paragraph, got type=%q text=%q", ed.doc.Blocks[0].Type, ed.doc.Blocks[0].PlainText())
	}

	// 5. Backspace before a non-text block (horizontalRule) selects it first, second Backspace deletes with Undo toast!
	hr := NewHorizontalRuleBlock()
	after := NewParagraphBlock("分割线之后")
	ed.doc = &DocumentAST{Blocks: []*BlockNode{hr, after}}
	if !ed.handleBackspaceAtStart(after, props) {
		t.Fatalf("expected first Backspace before HR to select HR")
	}
	if ed.selectedBlockID != hr.ID || len(ed.doc.Blocks) != 2 {
		t.Fatalf("expected HR selected without deleting yet; selected=%q len=%d", ed.selectedBlockID, len(ed.doc.Blocks))
	}
	// Esc clears selection.
	if !ed.dismissOverlays() || ed.selectedBlockID != "" {
		t.Fatalf("expected Esc/dismissOverlays to clear selectedBlockID")
	}
	// Re-select and delete via second Backspace.
	ed.handleBackspaceAtStart(after, props)
	if !ed.handleBackspaceAtStart(after, props) {
		t.Fatalf("expected second Backspace to delete selected HR")
	}
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].ID != after.ID {
		t.Fatalf("expected HR deleted; remaining blocks=%d", len(ed.doc.Blocks))
	}
	if len(deletedLabels) != 1 || deletedLabels[0] != "Divider" || lastUndo == nil {
		t.Fatalf("expected OnBlockDeleted('Divider', undo), got labels=%v undo=%v", deletedLabels, lastUndo != nil)
	}
	// Undo restores the HR block!
	lastUndo()
	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[0].Type != "horizontalRule" {
		t.Fatalf("expected Undo to restore HR, got blocks=%d", len(ed.doc.Blocks))
	}
}

func TestNotionDeleteAtEndAndCrossBlockUpDownNavigation(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	props := contracts.BlockEditorProps{NoteID: "n_del_nav"}

	p1 := NewParagraphBlock("第一行")
	p2 := NewParagraphBlock("第二行")
	wb := NewWhiteboardBlock("wb_1", "系统图", 320)
	p3 := NewParagraphBlock("第三行")
	ed.doc = &DocumentAST{Blocks: []*BlockNode{p1, p2, wb, p3}}

	// Delete at end of p1 merges p2 into p1.
	if !ed.handleDeleteAtEnd(p1, props) {
		t.Fatalf("expected Delete at end of p1 to merge p2")
	}
	if len(ed.doc.Blocks) != 3 || p1.PlainText() != "第一行第二行" {
		t.Fatalf("expected merged '第一行第二行', got len=%d text=%q", len(ed.doc.Blocks), p1.PlainText())
	}

	// Delete at end of p1 before whiteboard selects whiteboard first, then deletes it on second Delete.
	if !ed.handleDeleteAtEnd(p1, props) || ed.selectedBlockID != wb.ID {
		t.Fatalf("expected first Delete before whiteboard to select whiteboard, selected=%q", ed.selectedBlockID)
	}
	if !ed.handleDeleteAtEnd(p1, props) || len(ed.doc.Blocks) != 2 {
		t.Fatalf("expected second Delete to remove whiteboard, len=%d", len(ed.doc.Blocks))
	}

	// Cross-block Up/Down navigation between p1 and p3.
	st1 := ed.getOrSyncRichState(p1)
	st1.doc.SetSelection(st1.doc.Text().Len(), st1.doc.Text().Len())
	if !ed.handleUpDownCrossBlock(p1, st1, ui.KeyDown, props) {
		t.Fatalf("expected KeyDown at end of p1 to move to p3")
	}
	if ed.focusedBlockID != p3.ID {
		t.Fatalf("expected focus on p3 (%s), got %s", p3.ID, ed.focusedBlockID)
	}

	st3 := ed.getOrSyncRichState(p3)
	st3.doc.SetSelection(0, 0)
	if !ed.handleUpDownCrossBlock(p3, st3, ui.KeyUp, props) {
		t.Fatalf("expected KeyUp at start of p3 to move back to p1")
	}
	if ed.focusedBlockID != p1.ID {
		t.Fatalf("expected focus on p1 (%s), got %s", p1.ID, ed.focusedBlockID)
	}
}

func TestTodoCenteredStrikethroughGeometryCJKAndMixed(t *testing.T) {
	font := ui.Font{Family: theme.UIFamily(), Size: 15, LineHeight: 1.72}
	for _, sample := range []string{
		"完成中文待办事项",
		"Finish English task item",
		"中英混排 Todo 任务：验证删除线是否居中且不沉底",
	} {
		rects := computeTodoStrikeLines(sample, font, 420)
		if len(rects) == 0 {
			t.Fatalf("expected non-empty strike rects for %q", sample)
		}
		for _, r := range rects {
			if r.W <= 0 || r.H <= 0 {
				t.Fatalf("invalid strike rect %+v for %q", r, sample)
			}
			// Ensure line sits optically inside the upper-middle band, not at the very bottom baseline/descent.
			if r.Y < 2 || r.Y > 22 {
				t.Fatalf("expected optically centered strike Y in [2,22] for 15pt text, got %.2f (%q)", r.Y, sample)
			}
		}
	}
}

func TestFormatBarColorAndHighlightRoundTripLightAndDark(t *testing.T) {
	for _, dark := range []bool{false, true} {
		theme.WithDark(dark, func() {
			reg := newInlineRegistry()
			doc := richtext.NewDocument(richtext.TextOf(richtext.Paragraph{
				Runs: []richtext.Run{{Text: "重点段落"}},
			}))
			doc.SetSelection(0, 4)

			ink, ok := theme.TextColor("blue")
			if !ok {
				t.Fatalf("missing blue text color")
			}
			bg, ok := theme.BgColor("light-yellow")
			if !ok {
				t.Fatalf("missing light-yellow bg color")
			}
			doc.Format(func(at *richtext.Attributes) {
				at.Color = ink
				at.Background = bg
			})
			reg.colorSpec[ink] = "#245bdb"
			reg.bgSpec[bg] = "light-yellow"

			inlines := RichTextToInlines(doc.Text(), reg)
			if len(inlines) != 1 || len(inlines[0].Marks) < 2 {
				t.Fatalf("dark=%v: expected textStyle + highlight marks, got %+v", dark, inlines)
			}
			var hasTextColor, hasHighlight bool
			for _, m := range inlines[0].Marks {
				if m.Type == "textStyle" && attrStr(m.Attrs, "color") == "#245bdb" {
					hasTextColor = true
				}
				if m.Type == "highlight" && attrStr(m.Attrs, "color") == "light-yellow" {
					hasHighlight = true
				}
			}
			if !hasTextColor || !hasHighlight {
				t.Fatalf("dark=%v: expected both textStyle and highlight marks preserved, got %+v", dark, inlines[0].Marks)
			}
		})
	}
}
