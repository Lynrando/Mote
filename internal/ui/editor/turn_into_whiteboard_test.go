package editor

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestLosslessConvertBlockRoundTrips(t *testing.T) {
	// 1. Multi-item bulletList with bold inline mark -> taskList -> orderedList -> callout -> blockquote -> bulletList -> paragraph
	item1 := &BlockNode{
		ID:   nextBlockID(),
		Type: "listItem",
		Children: []*BlockNode{
			{
				ID:   nextBlockID(),
				Type: "paragraph",
				Inlines: []InlineNode{
					{Type: "text", Text: "重要", Marks: []Mark{{Type: "bold"}}},
					{Type: "text", Text: "第一项"},
				},
			},
		},
	}
	item2 := &BlockNode{
		ID:       nextBlockID(),
		Type:     "listItem",
		Children: []*BlockNode{NewParagraphBlock("第二项")},
	}
	item3 := &BlockNode{
		ID:       nextBlockID(),
		Type:     "listItem",
		Children: []*BlockNode{NewParagraphBlock("第三项")},
	}
	list := &BlockNode{
		ID:       nextBlockID(),
		Type:     "bulletList",
		Children: []*BlockNode{item1, item2, item3},
	}
	doc := &DocumentAST{Blocks: []*BlockNode{list}}

	// bulletList -> taskList preserves all 3 items and bold mark
	focusID, ok := doc.ConvertBlock(list.ID, "taskList")
	if !ok || focusID == "" {
		t.Fatalf("bulletList -> taskList failed")
	}
	tl := doc.Blocks[0]
	if tl.Type != "taskList" || len(tl.Children) != 3 {
		t.Fatalf("expected 3 taskItems, got type=%q len=%d", tl.Type, len(tl.Children))
	}
	tl.Children[1].SetAttr("checked", true)
	if len(tl.Children[0].Children[0].Inlines) != 2 || tl.Children[0].Children[0].Inlines[0].Marks[0].Type != "bold" {
		t.Fatalf("expected bold mark preserved in taskList item 0, got %+v", tl.Children[0].Children[0].Inlines)
	}

	// taskList -> orderedList preserves all 3 items
	if _, ok := doc.ConvertBlock(tl.ID, "orderedList"); !ok {
		t.Fatalf("taskList -> orderedList failed")
	}
	ol := doc.Blocks[0]
	if ol.Type != "orderedList" || len(ol.Children) != 3 {
		t.Fatalf("expected 3 ordered listItems, got type=%q len=%d", ol.Type, len(ol.Children))
	}

	// orderedList -> callout preserves all 3 paragraphs & bold mark
	if _, ok := doc.ConvertBlock(ol.ID, "callout"); !ok {
		t.Fatalf("orderedList -> callout failed")
	}
	co := doc.Blocks[0]
	if co.Type != "callout" || len(co.Children) != 3 {
		t.Fatalf("expected callout with 3 children, got type=%q len=%d", co.Type, len(co.Children))
	}
	if co.Children[0].Inlines[0].Marks[0].Type != "bold" {
		t.Fatalf("expected bold mark preserved inside callout")
	}

	// callout -> blockquote preserves all 3 paragraphs
	if _, ok := doc.ConvertBlock(co.ID, "blockquote"); !ok {
		t.Fatalf("callout -> blockquote failed")
	}
	bq := doc.Blocks[0]
	if bq.Type != "blockquote" || len(bq.Children) != 3 {
		t.Fatalf("expected blockquote with 3 children, got type=%q len=%d", bq.Type, len(bq.Children))
	}

	// blockquote -> paragraph splits cleanly into 3 sibling paragraphs without flattening!
	if _, ok := doc.ConvertBlock(bq.ID, "paragraph"); !ok {
		t.Fatalf("blockquote -> paragraph failed")
	}
	if len(doc.Blocks) != 3 {
		t.Fatalf("expected 3 paragraphs after unwrapping blockquote, got %d", len(doc.Blocks))
	}
	if doc.Blocks[0].PlainText() != "重要第一项" || doc.Blocks[1].PlainText() != "第二项" || doc.Blocks[2].PlainText() != "第三项" {
		t.Fatalf("unexpected paragraph texts: %q, %q, %q", doc.Blocks[0].PlainText(), doc.Blocks[1].PlainText(), doc.Blocks[2].PlainText())
	}
	if doc.Blocks[0].Inlines[0].Marks[0].Type != "bold" {
		t.Fatalf("expected bold mark preserved after blockquote -> paragraph")
	}

	// Multi-line codeBlock -> bulletList preserves every line as a list item.
	cb := NewCodeBlock("go", "line A\nline B\nline C")
	doc2 := &DocumentAST{Blocks: []*BlockNode{cb}}
	if _, ok := doc2.ConvertBlock(cb.ID, "bulletList"); !ok {
		t.Fatalf("codeBlock -> bulletList failed")
	}
	if doc2.Blocks[0].Type != "bulletList" || len(doc2.Blocks[0].Children) != 3 {
		t.Fatalf("expected 3 bullet items from 3-line codeBlock, got %d", len(doc2.Blocks[0].Children))
	}
	// Back to codeBlock preserves newlines!
	if _, ok := doc2.ConvertBlock(doc2.Blocks[0].ID, "codeBlock"); !ok {
		t.Fatalf("bulletList -> codeBlock failed")
	}
	if got := doc2.Blocks[0].CodeText(); got != "line A\nline B\nline C" {
		t.Fatalf("codeBlock round-trip text = %q, want %q", got, "line A\nline B\nline C")
	}
}

func TestBlockHandleIconsNoDoubleChevronOrAISparkles(t *testing.T) {
	if got := blockKindIcon(NewToggleHeadingBlock(2, "章节", true)); got == "chevron-right" {
		t.Fatalf("toggleHeading handle icon must not conflict with toggle chevron: got %q", got)
	}
	if got := blockKindIcon(NewToggleBlock("详情", true)); got != "chevron-right" {
		t.Fatalf("toggleBlock canonical icon = %q, want chevron-right", got)
	}
	if got := blockKindIcon(NewHTMLBlock("<div>hi</div>")); got != "code" {
		t.Fatalf("htmlBlock canonical icon = %q, want code", got)
	}
	if got := blockKindIcon(NewCodeBlock("mermaid", "graph TD\nA-->B")); got != "list-tree" || got == "sparkles" {
		t.Fatalf("mermaid canonical icon = %q, want list-tree (never sparkles)", got)
	}
}

func TestEmbeddedWhiteboardTransparentAndLightboxPreview(t *testing.T) {
	var modalOpenedID string
	var embeddedCalls int
	ed := New(contracts.BlockEditorDeps{
		OnOpenWhiteboardModal: func(wbID string) {
			modalOpenedID = wbID
		},
		RenderEmbeddedWhiteboard: func(c *ui.Context, wbID string, height float32) {
			embeddedCalls++
			ui.Text(c, "CANVAS:"+wbID).Font(theme.UIFamily()).FontSize(12).TextColor(theme.Text())
		},
	})
	wb := NewWhiteboardBlock("wb_clean", "架构图", 280)
	docJSON := EncodeDocument(&DocumentAST{Blocks: []*BlockNode{wb}})
	props := contracts.BlockEditorProps{NoteID: "n_wb", InitialJSON: docJSON, PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Must NOT render old redundant height preset buttons or "Edit canvas" text in resting state.
	if tt.HasText("240") || tt.HasText("360") || tt.HasText("480") || tt.HasText("Edit canvas") {
		t.Fatalf("expected clean transparent embedded whiteboard with no Expand buttons or duplicate Edit text; texts=%v", tt.Texts())
	}
	if embeddedCalls == 0 {
		t.Fatalf("expected embedded whiteboard renderer to be invoked")
	}

	// Opening lightbox preview renders the floating preview overlay and Esc dismisses it.
	ed.previewWhiteboardID = "wb_clean"
	ed.previewWhiteboardTitle = "架构图"
	tt.Frame()
	if !tt.HasText("架构图") {
		t.Fatalf("expected whiteboard lightbox preview header '架构图'; texts=%v", tt.Texts())
	}
	if err := tt.Click("Edit canvas"); err != nil {
		t.Fatalf("click lightbox edit failed: %v", err)
	}
	tt.Frame()
	if modalOpenedID != "wb_clean" || ed.previewWhiteboardID != "" {
		t.Fatalf("expected fullscreen modal opened for wb_clean and lightbox closed; modal=%q preview=%q", modalOpenedID, ed.previewWhiteboardID)
	}
}
