package editor

import (
	"encoding/json"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
)

func newWikilinkTestEditor(t *testing.T, rawJSON string) (*BlockEditor, contracts.BlockEditorProps, *ui.Tester) {
	t.Helper()
	docJSON := json.RawMessage(rawJSON)
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("note-wl-test", docJSON)
	props := contracts.BlockEditorProps{
		NoteID:      "note-wl-test",
		InitialJSON: docJSON,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()
	return ed, props, tt
}

func countNoteLinks(inlines []InlineNode) int {
	n := 0
	for _, in := range inlines {
		if in.Type == "noteLink" {
			n++
		}
	}
	return n
}

func TestNoteLinkAtomicBackspaceAndUndo(t *testing.T) {
	ed, props, tt := newWikilinkTestEditor(t, `{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[
				{"type":"text","text":"See "},
				{"type":"noteLink","attrs":{"targetId":"target-1","label":"Architecture Overview"}},
				{"type":"text","text":" here"}
			]
		}]
	}`)

	blk := ed.doc.Blocks[0]
	linkStart := utf8.RuneCountInString("See ")
	linkEnd := linkStart + utf8.RuneCountInString("Architecture Overview")

	// Focus editor and place caret right after the wikilink.
	ed.focusedBlockID = blk.ID
	ed.requestFocusBlockID = blk.ID
	tt.Frame()
	st := ed.richStates[blk.ID]
	st.doc.SetSelection(linkEnd, linkEnd)
	tt.Frame()

	// Single Backspace must delete the entire wikilink atomically in one keystroke.
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()

	if got := countNoteLinks(blk.Inlines); got != 0 {
		t.Fatalf("expected 0 noteLinks after single Backspace, got %d (inlines=%+v)", got, blk.Inlines)
	}
	if plain := InlinesPlainText(blk.Inlines); plain != "See  here" {
		t.Fatalf("expected remaining plain text %q, got %q", "See  here", plain)
	}
	if len(blk.Inlines) != 1 || blk.Inlines[0].Type != "text" {
		t.Fatalf("expected adjacent plain text runs to coalesce, got %+v", blk.Inlines)
	}
	if a, z := ed.richStates[blk.ID].doc.Selection(); a != linkStart || z != linkStart {
		t.Fatalf("expected caret at %d after atomic delete, got (%d,%d)", linkStart, a, z)
	}

	// Undo must restore the exact noteLink node intact.
	_ = props
	ed.Undo()
	tt.Frame()
	blk = ed.doc.Blocks[0]
	if got := countNoteLinks(blk.Inlines); got != 1 {
		t.Fatalf("expected 1 noteLink restored after Undo, got %d (inlines=%+v)", got, blk.Inlines)
	}
	if plain := InlinesPlainText(blk.Inlines); plain != "See Architecture Overview here" {
		t.Fatalf("expected full text restored after Undo, got %q", plain)
	}
}

func TestNoteLinkAtomicForwardDelete(t *testing.T) {
	ed, _, tt := newWikilinkTestEditor(t, `{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[
				{"type":"text","text":"Open "},
				{"type":"noteLink","attrs":{"targetId":"target-2","label":"Welcome to Mote"}},
				{"type":"text","text":"!"}
			]
		}]
	}`)

	blk := ed.doc.Blocks[0]
	linkStart := utf8.RuneCountInString("Open ")

	ed.focusedBlockID = blk.ID
	ed.requestFocusBlockID = blk.ID
	tt.Frame()
	ed.richStates[blk.ID].doc.SetSelection(linkStart, linkStart)
	tt.Frame()

	// Single forward Delete right before wikilink removes the whole link atomically.
	tt.Key(0, ui.KeyDelete)
	tt.Frame()

	if got := countNoteLinks(blk.Inlines); got != 0 {
		t.Fatalf("expected 0 noteLinks after single Delete, got %d (inlines=%+v)", got, blk.Inlines)
	}
	if plain := InlinesPlainText(blk.Inlines); plain != "Open !" {
		t.Fatalf("expected remaining plain text %q, got %q", "Open !", plain)
	}
}

func TestNoteLinkAtomicPartialSelectionDelete(t *testing.T) {
	ed, _, tt := newWikilinkTestEditor(t, `{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[
				{"type":"text","text":"Prefix "},
				{"type":"noteLink","attrs":{"targetId":"target-3","label":"Design System"}},
				{"type":"text","text":" suffix"}
			]
		}]
	}`)

	blk := ed.doc.Blocks[0]
	// Select from the middle of "Design System" ("Sign") through " suf".
	selStart := utf8.RuneCountInString("Prefix Des")
	selEnd := utf8.RuneCountInString("Prefix Design System suf")

	ed.focusedBlockID = blk.ID
	ed.requestFocusBlockID = blk.ID
	tt.Frame()
	ed.richStates[blk.ID].doc.SetSelection(selStart, selEnd)
	tt.Frame()

	// Backspace must expand across the entire overlapping wikilink and remove it cleanly.
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()

	if got := countNoteLinks(blk.Inlines); got != 0 {
		t.Fatalf("expected 0 noteLinks after partial selection delete, got %d (inlines=%+v)", got, blk.Inlines)
	}
	if plain := InlinesPlainText(blk.Inlines); plain != "Prefix fix" {
		t.Fatalf("expected %q after expanded atomic deletion, got %q", "Prefix fix", plain)
	}
}

func TestNoteLinkAtomicArrowSkip(t *testing.T) {
	ed, _, tt := newWikilinkTestEditor(t, `{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[
				{"type":"text","text":"Go "},
				{"type":"noteLink","attrs":{"targetId":"target-4","label":"Roadmap"}},
				{"type":"text","text":" now"}
			]
		}]
	}`)

	blk := ed.doc.Blocks[0]
	linkStart := utf8.RuneCountInString("Go ")
	linkEnd := linkStart + utf8.RuneCountInString("Roadmap")

	ed.focusedBlockID = blk.ID
	ed.requestFocusBlockID = blk.ID
	tt.Frame()
	st := ed.richStates[blk.ID]
	st.doc.SetSelection(linkEnd, linkEnd)
	tt.Frame()

	// Single Left arrow jumps over the entire wikilink in one press.
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if a, z := st.doc.Selection(); a != linkStart || z != linkStart {
		t.Fatalf("expected single Left arrow to jump from %d to %d, got (%d,%d)", linkEnd, linkStart, a, z)
	}

	// Single Right arrow jumps back over the entire wikilink in one press.
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if a, z := st.doc.Selection(); a != linkEnd || z != linkEnd {
		t.Fatalf("expected single Right arrow to jump from %d to %d, got (%d,%d)", linkStart, linkEnd, a, z)
	}
}

func TestNoteLinkBoundaryTypingPeelsPlainText(t *testing.T) {
	ed, props, tt := newWikilinkTestEditor(t, `{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[
				{"type":"text","text":"Ref "},
				{"type":"noteLink","attrs":{"targetId":"target-5","label":"Alpha"}}
			]
		}]
	}`)

	blk := ed.doc.Blocks[0]
	st := ed.richStates[blk.ID]
	linkEnd := utf8.RuneCountInString("Ref Alpha")

	// Simulate richtext appending typed text "!" onto the trailing noteLink run.
	st.doc.SetSelection(linkEnd, linkEnd)
	st.doc.InsertText("!")
	ed.syncRichDocToAST(blk, st, props)
	tt.Frame()

	if got := countNoteLinks(blk.Inlines); got != 1 {
		t.Fatalf("expected noteLink to remain intact when typing at end, got %d (inlines=%+v)", got, blk.Inlines)
	}
	if len(blk.Inlines) != 3 || blk.Inlines[2].Type != "text" || blk.Inlines[2].Text != "!" || len(blk.Inlines[2].Marks) != 0 {
		t.Fatalf("expected trailing typed text to peel off as unstyled plain text, got %+v", blk.Inlines)
	}
	// Verify rich text run for "!" does not carry noteLink link attribute.
	nextSt := ed.richStates[blk.ID]
	for _, para := range nextSt.doc.Text().Paragraphs() {
		for _, r := range para.Runs {
			if r.Text == "!" && r.Attributes.Link != "" {
				t.Fatalf("expected peeled trailing text not to inherit noteLink styling, attrs=%+v", r.Attributes)
			}
		}
	}

	// Also verify typing right BEFORE a noteLink peels off as plain text.
	ed2, props2, tt2 := newWikilinkTestEditor(t, `{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[
				{"type":"noteLink","attrs":{"targetId":"target-5","label":"Alpha"}}
			]
		}]
	}`)
	blk2 := ed2.doc.Blocks[0]
	st2 := ed2.richStates[blk2.ID]
	// Insert "Hi " with the noteLink's own attributes to test prefix peeling directly.
	var nlAttrs richtext.Attributes
	for _, para := range st2.doc.Text().Paragraphs() {
		if len(para.Runs) > 0 {
			nlAttrs = para.Runs[0].Attributes
		}
	}
	st2.doc.SetSelection(0, 0)
	st2.doc.SetTypingAttributes(nlAttrs)
	st2.doc.InsertText("Hi ")
	ed2.syncRichDocToAST(blk2, st2, props2)
	tt2.Frame()
	if len(blk2.Inlines) != 2 || blk2.Inlines[0].Type != "text" || blk2.Inlines[0].Text != "Hi " || blk2.Inlines[1].Type != "noteLink" {
		t.Fatalf("expected leading typed text to peel off before noteLink, got %+v", blk2.Inlines)
	}
}

func TestNoteLinkPartialTruncationDropsAtomically(t *testing.T) {
	ed, props, tt := newWikilinkTestEditor(t, `{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[
				{"type":"text","text":"Check "},
				{"type":"noteLink","attrs":{"targetId":"target-6","label":"Welcome to Mote"}},
				{"type":"text","text":" today"}
			]
		}]
	}`)

	blk := ed.doc.Blocks[0]
	st := ed.richStates[blk.ID]
	linkStart := utf8.RuneCountInString("Check ")
	// Simulate Option+Backspace deleting only the last word ("Mote") from the noteLink run.
	delFrom := utf8.RuneCountInString("Check Welcome to ")
	delTo := utf8.RuneCountInString("Check Welcome to Mote")
	st.doc.SetSelection(delFrom, delTo)
	st.doc.InsertText("")

	ed.syncRichDocToAST(blk, st, props)
	tt.Frame()

	if got := countNoteLinks(blk.Inlines); got != 0 {
		t.Fatalf("expected truncated noteLink to drop cleanly instead of resurrecting, got %d (inlines=%+v)", got, blk.Inlines)
	}
	if plain := InlinesPlainText(blk.Inlines); plain != "Check  today" {
		t.Fatalf("expected %q after truncated link drop, got %q", "Check  today", plain)
	}
	if a, z := ed.richStates[blk.ID].doc.Selection(); a != linkStart || z != linkStart {
		t.Fatalf("expected caret snapped to %d after atomic drop, got (%d,%d)", linkStart, a, z)
	}

	// Undo restores the complete wikilink.
	ed.Undo()
	tt.Frame()
	if got := countNoteLinks(ed.doc.Blocks[0].Inlines); got != 1 {
		t.Fatalf("expected Undo to restore full wikilink, got %+v", ed.doc.Blocks[0].Inlines)
	}
}

func TestNoteLinkAtomicUnresolvedAndCJK(t *testing.T) {
	ed, _, tt := newWikilinkTestEditor(t, `{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[
				{"type":"text","text":"参考 "},
				{"type":"noteLink","attrs":{"label":"架构设计文档"}},
				{"type":"text","text":" 结束"}
			]
		}]
	}`)

	blk := ed.doc.Blocks[0]
	linkStart := utf8.RuneCountInString("参考 ")
	linkEnd := linkStart + utf8.RuneCountInString("架构设计文档")

	ed.focusedBlockID = blk.ID
	ed.requestFocusBlockID = blk.ID
	tt.Frame()
	ed.richStates[blk.ID].doc.SetSelection(linkEnd, linkEnd)
	tt.Frame()

	// Single Left arrow jumps over all 6 CJK runes atomically.
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if a, z := ed.richStates[blk.ID].doc.Selection(); a != linkStart || z != linkStart {
		t.Fatalf("expected CJK Left jump to %d, got (%d,%d)", linkStart, a, z)
	}

	// Single Delete removes entire unresolved CJK wikilink in one keystroke.
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if got := countNoteLinks(blk.Inlines); got != 0 {
		t.Fatalf("expected 0 noteLinks after CJK unresolved Delete, got %d (inlines=%+v)", got, blk.Inlines)
	}
	if plain := InlinesPlainText(blk.Inlines); plain != "参考  结束" {
		t.Fatalf("expected %q, got %q", "参考  结束", plain)
	}
}
