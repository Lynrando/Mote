package editor

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func TestUXOptimizationsSmartURLPasteAndLiveLinkShortcuts(t *testing.T) {
	// 1. Live [label](https://...) conversion on closing ')'
	inlines := []InlineNode{{Type: "text", Text: "Read [Mote Docs](https://mote.dev/docs)"}}
	out, newCaret, _, changed := ConvertInlineLinkShortcut(inlines, len([]rune("Read [Mote Docs](https://mote.dev/docs)")))
	if !changed {
		t.Fatal("expected ConvertInlineLinkShortcut to convert [Mote Docs](https://mote.dev/docs)")
	}
	if got := InlinesPlainText(out); got != "Read Mote Docs" {
		t.Fatalf("expected converted plain text 'Read Mote Docs', got %q", got)
	}
	if newCaret != len([]rune("Read Mote Docs")) {
		t.Fatalf("expected caret right after link label (%d), got %d", len([]rune("Read Mote Docs")), newCaret)
	}
	foundHref := ""
	for _, n := range out {
		for _, m := range n.Marks {
			if m.Type == "link" {
				if h, _ := m.Attrs["href"].(string); h != "" {
					foundHref = h
				}
			}
		}
	}
	if foundHref != "https://mote.dev/docs" {
		t.Fatalf("expected link mark href https://mote.dev/docs, got %q", foundHref)
	}

	// Image syntax ![alt](https://...) must NOT be hijacked by live link conversion.
	imgIn := []InlineNode{{Type: "text", Text: "![logo](https://mote.dev/logo.png)"}}
	if _, _, _, did := ConvertInlineLinkShortcut(imgIn, len([]rune("![logo](https://mote.dev/logo.png)"))); did {
		t.Fatal("expected image syntax ![alt](url) to be ignored by ConvertInlineLinkShortcut")
	}

	// 2. Smart URL Paste via real ui.Tester clipboard paste command!
	ed := New(contracts.BlockEditorDeps{})
	initial := tiptap.MarkdownToDocBytes("Check Mote site")
	props := contracts.BlockEditorProps{NoteID: "n-paste", InitialJSON: initial}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 900, 500, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	ed.Focus()
	tt.Frame()

	blk := ed.doc.Blocks[0]
	st := ed.richStates[blk.ID]
	// Select "Mote" (runes 6..10) and paste URL -> wraps "Mote" as a link without overwriting it!
	st.doc.Edit(func(e *richtext.Edit) {
		e.Select(6, 10)
	})
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("https://mote.dev")))))
	tt.Command("paste")
	tt.Frame()
	if got := InlinesPlainText(blk.Inlines); got != "Check Mote site" {
		t.Fatalf("expected selected text preserved when wrapping with URL, got %q", got)
	}
	hasMoteLink := false
	for _, n := range blk.Inlines {
		if n.Text == "Mote" && hasLinkMark(n.Marks) {
			hasMoteLink = true
		}
	}
	if !hasMoteLink {
		t.Fatalf("expected 'Mote' span to carry link mark, got %+v", blk.Inlines)
	}

	// Collapsed cursor paste inserts clickable bare URL.
	st = ed.richStates[blk.ID]
	endOff := st.doc.Text().Len()
	st.doc.Edit(func(e *richtext.Edit) {
		e.Select(endOff, endOff)
	})
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte(" https://example.com ")))))
	tt.Command("paste")
	tt.Frame()
	hasBareLink := false
	for _, n := range blk.Inlines {
		if n.Text == "https://example.com" && hasLinkMark(n.Marks) {
			hasBareLink = true
		}
	}
	if !hasBareLink {
		t.Fatalf("expected collapsed pasted URL to carry clickable link mark, got %+v", blk.Inlines)
	}
}

func TestUXOptimizationsLiveWikilinkRankingAndSlashTag(t *testing.T) {
	createdTitles := []string{}
	tagEditorTriggered := false
	notes := []contracts.LinkableNote{
		{ID: "n-1", Title: "Architecture Design"},
		{ID: "n-2", Title: "Weekly Notes"},
	}

	ed := New(contracts.BlockEditorDeps{
		ListLinkableNotes: func() []contracts.LinkableNote { return notes },
		OnCreateAndLink: func(title string) (string, string, error) {
			createdTitles = append(createdTitles, title)
			return "n-created", title, nil
		},
		OnEditTags: func() {
			tagEditorTriggered = true
		},
	})
	props := contracts.BlockEditorProps{NoteID: "n-cur"}

	// 1. Live [[Title]] closing conversion resolves existing note & converts to noteLink atom.
	blk := NewParagraphBlock("See [[Architecture Design]]")
	ed.doc = &DocumentAST{Blocks: []*BlockNode{blk}}
	ed.rebuildRichStateFromAST(blk, len([]rune("See [[Architecture Design]]")))
	st := ed.richStates[blk.ID]
	wl, ok := findClosedWikilinkAtCaret(blk.Inlines, len([]rune("See [[Architecture Design]]")))
	if !ok || wl.target != "Architecture Design" {
		t.Fatalf("expected closed wikilink match, got ok=%v wl=%+v", ok, wl)
	}
	if !ed.tryConvertClosedWikilink(blk, st, ed.doc.Clone(), wl.endRune, wl.endRune, wl, props) {
		t.Fatal("expected tryConvertClosedWikilink to succeed")
	}
	foundNoteLink := false
	for _, in := range blk.Inlines {
		if in.Type == "noteLink" && in.Attrs["targetId"] == "n-1" {
			foundNoteLink = true
		}
	}
	if !foundNoteLink {
		t.Fatalf("expected resolved noteLink to n-1, got %+v", blk.Inlines)
	}

	// 2. Smarter [[ ranking: weak fuzzySubsequence-only query defaults selection to "+ Create" instead of unrelated note.
	blk2 := NewParagraphBlock("[[ad")
	ed.doc = &DocumentAST{Blocks: []*BlockNode{blk2}}
	ed.rebuildRichStateFromAST(blk2, 4)
	ed.updateInlineMenuTrigger(blk2, ed.richStates[blk2.ID])
	if !ed.linkMenu.open {
		t.Fatal("expected wikilink menu open for '[[ad'")
	}
	matched := FilterLinkableNotes(notes, nil, "ad")
	if len(matched) == 0 {
		t.Fatal("expected weak subsequence match for 'ad' against 'Architecture Design'")
	}
	if ed.linkMenu.selectedIdx != len(matched) {
		t.Fatalf("expected weak-only match to pre-select Create row (idx=%d), got selectedIdx=%d", len(matched), ed.linkMenu.selectedIdx)
	}
	ed.handleNoteLinkMenuKey(ui.KeyEnter, props)
	if len(createdTitles) != 1 || createdTitles[0] != "ad" {
		t.Fatalf("expected Enter on weak-match query to create 'ad', got created=%v", createdTitles)
	}

	// 3. /tag slash command strips trigger and invokes OnEditTags.
	items := FilterSlashCommands("tag", nil)
	if len(items) == 0 || items[0].ID != "tag" {
		t.Fatalf("expected /tag command ranked first for query 'tag', got %+v", items)
	}
	blk3 := NewParagraphBlock("/tag")
	ed.doc = &DocumentAST{Blocks: []*BlockNode{blk3}}
	ed.rebuildRichStateFromAST(blk3, 4)
	ed.slashMenu = slashMenuState{open: true, blockID: blk3.ID, startRune: 0, endRune: 4, query: "tag"}
	ed.executeSlashCommand(nil, items[0], props)
	if !tagEditorTriggered {
		t.Fatal("expected /tag slash command to invoke OnEditTags")
	}
	if got := strings.TrimSpace(InlinesPlainText(blk3.Inlines)); got != "" {
		t.Fatalf("expected /tag trigger removed from paragraph, got %q", got)
	}
}
