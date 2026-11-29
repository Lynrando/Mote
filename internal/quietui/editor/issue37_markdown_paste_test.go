package editor

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func newIssue37TestHarness(t *testing.T, noteID string, initialJSON []byte, deps contracts.BlockEditorDeps) (*BlockEditor, *ui.Tester, contracts.BlockEditorProps) {
	t.Helper()
	ed := New(deps)
	ed.SetDocument(noteID, initialJSON)
	props := contracts.BlockEditorProps{
		NoteID:     noteID,
		PaperWidth: contracts.WidthStandard,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()
	return ed, tt, props
}

func TestIssue37SingleLineInlineMarkdownPasteEmptyAndMidParagraph(t *testing.T) {
	inlineCases := []struct {
		name     string
		clip     string
		useKey   bool // true => Cmd+V keydown, false => Edit Command("paste")
		check    func(t *testing.T, blk *BlockNode, st *blockRichState)
	}{
		{
			name:   "bold_key",
			clip:   "**bold**",
			useKey: true,
			check: func(t *testing.T, blk *BlockNode, st *blockRichState) {
				if len(blk.Inlines) != 1 || blk.Inlines[0].Text != "bold" || !hasMarkType(blk.Inlines[0].Marks, "bold") {
					t.Fatalf("expected bold inline, got %+v", blk.Inlines)
				}
				if a, z := st.doc.Selection(); a != 4 || z != 4 {
					t.Fatalf("expected caret at 4, got (%d,%d)", a, z)
				}
			},
		},
		{
			name:   "italic_command",
			clip:   "*italic*",
			useKey: false,
			check: func(t *testing.T, blk *BlockNode, st *blockRichState) {
				if len(blk.Inlines) != 1 || blk.Inlines[0].Text != "italic" || !hasMarkType(blk.Inlines[0].Marks, "italic") {
					t.Fatalf("expected italic inline, got %+v", blk.Inlines)
				}
			},
		},
		{
			name:   "strike_key",
			clip:   "~~strike~~",
			useKey: true,
			check: func(t *testing.T, blk *BlockNode, st *blockRichState) {
				if len(blk.Inlines) != 1 || blk.Inlines[0].Text != "strike" || !hasMarkType(blk.Inlines[0].Marks, "strike") {
					t.Fatalf("expected strike inline, got %+v", blk.Inlines)
				}
			},
		},
		{
			name:   "inline_code_key",
			clip:   "`go test ./...`",
			useKey: true,
			check: func(t *testing.T, blk *BlockNode, st *blockRichState) {
				if len(blk.Inlines) != 1 || blk.Inlines[0].Text != "go test ./..." || !hasMarkType(blk.Inlines[0].Marks, "code") {
					t.Fatalf("expected code inline, got %+v", blk.Inlines)
				}
			},
		},
		{
			name:   "link_key",
			clip:   "[Mote](https://example.com)",
			useKey: true,
			check: func(t *testing.T, blk *BlockNode, st *blockRichState) {
				if len(blk.Inlines) != 1 || blk.Inlines[0].Text != "Mote" || !hasMarkType(blk.Inlines[0].Marks, "link") {
					t.Fatalf("expected link inline, got %+v", blk.Inlines)
				}
				if href := attrStr(blk.Inlines[0].Marks[0].Attrs, "href"); href != "https://example.com" {
					t.Fatalf("expected href https://example.com, got %q", href)
				}
			},
		},
		{
			name:   "inline_math_key",
			clip:   "$E=mc^2$",
			useKey: true,
			check: func(t *testing.T, blk *BlockNode, st *blockRichState) {
				if len(blk.Inlines) != 1 || blk.Inlines[0].Type != "inlineMath" || attrStr(blk.Inlines[0].Attrs, "latex") != "E=mc^2" {
					t.Fatalf("expected inlineMath E=mc^2, got %+v", blk.Inlines)
				}
				if a, z := st.doc.Selection(); a != 1 || z != 1 {
					t.Fatalf("expected caret at 1 (after inlineMath object), got (%d,%d)", a, z)
				}
			},
		},
		{
			name:   "wikilink_command",
			clip:   "[[Architecture#Storage]]",
			useKey: false,
			check: func(t *testing.T, blk *BlockNode, st *blockRichState) {
				if len(blk.Inlines) != 1 || blk.Inlines[0].Type != "noteLink" ||
					attrStr(blk.Inlines[0].Attrs, "label") != "Architecture" ||
					attrStr(blk.Inlines[0].Attrs, "heading") != "Storage" {
					t.Fatalf("expected noteLink Architecture#Storage, got %+v", blk.Inlines)
				}
			},
		},
		{
			name:   "mixed_inline_sentence",
			clip:   "See **bold**, *italic*, ~~old~~, `code`, [Mote](https://example.com), and $x^2$.",
			useKey: true,
			check: func(t *testing.T, blk *BlockNode, st *blockRichState) {
				var gotBold, gotItalic, gotStrike, gotCode, gotLink, gotMath bool
				for _, in := range blk.Inlines {
					if in.Type == "inlineMath" && attrStr(in.Attrs, "latex") == "x^2" {
						gotMath = true
					}
					if in.Text == "bold" && hasMarkType(in.Marks, "bold") {
						gotBold = true
					}
					if in.Text == "italic" && hasMarkType(in.Marks, "italic") {
						gotItalic = true
					}
					if in.Text == "old" && hasMarkType(in.Marks, "strike") {
						gotStrike = true
					}
					if in.Text == "code" && hasMarkType(in.Marks, "code") {
						gotCode = true
					}
					if in.Text == "Mote" && hasMarkType(in.Marks, "link") {
						gotLink = true
					}
				}
				if !(gotBold && gotItalic && gotStrike && gotCode && gotLink && gotMath) {
					t.Fatalf("missing inline marks in %+v (bold=%v italic=%v strike=%v code=%v link=%v math=%v)",
						blk.Inlines, gotBold, gotItalic, gotStrike, gotCode, gotLink, gotMath)
				}
			},
		},
	}

	for _, tc := range inlineCases {
		t.Run("empty_"+tc.name, func(t *testing.T) {
			ed, tt, _ := newIssue37TestHarness(t, "n_inline_"+tc.name, tiptap.EmptyDocBytes(), contracts.BlockEditorDeps{})
			p0 := ed.doc.Blocks[0]
			ed.focusBlockWithCaret(p0, false)
			tt.Frame()

			tt.SetClipboard(tc.clip)
			if tc.useKey {
				tt.Key(ui.Cmd, ui.KeyV)
			} else {
				tt.Command("paste")
			}
			tt.Frame()

			if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" {
				t.Fatalf("expected single paragraph, got %+v", ed.doc.Blocks)
			}
			st := ed.getOrSyncRichState(ed.doc.Blocks[0])
			tc.check(t, ed.doc.Blocks[0], st)
			if ed.history.UndoLen() != 1 {
				t.Fatalf("expected strictly 1 undo step, got %d", ed.history.UndoLen())
			}
			ed.Undo()
			tt.Frame()
			if !ed.doc.Blocks[0].IsEmptyParagraph() {
				t.Fatalf("expected single Undo to restore empty paragraph, got %+v", ed.doc.Blocks[0].Inlines)
			}
		})
	}

	// Mid-paragraph insertion preserving surrounding text & exact caret position + 1 Undo step.
	t.Run("mid_paragraph_and_selection_replace", func(t *testing.T) {
		initDoc := EncodeDocument(&DocumentAST{
			Blocks: []*BlockNode{NewParagraphBlock("Hello world!")},
		})
		ed, tt, _ := newIssue37TestHarness(t, "n_inline_mid", initDoc, contracts.BlockEditorDeps{})
		p0 := ed.doc.Blocks[0]
		st0 := ed.getOrSyncRichState(p0)
		ed.focusBlockWithCaret(p0, false)
		st0.doc.SetSelection(6, 6) // "Hello |world!"
		tt.Frame()

		tt.SetClipboard("**bold** and $E=mc^2$ ")
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()

		// Expected: "Hello " + bold("bold") + " and " + inlineMath("E=mc^2") + " world!"
		if len(ed.doc.Blocks) != 1 {
			t.Fatalf("expected 1 block after inline paste, got %d", len(ed.doc.Blocks))
		}
		inlines := ed.doc.Blocks[0].Inlines
		if len(inlines) != 5 ||
			inlines[0].Text != "Hello " ||
			inlines[1].Text != "bold" || !hasMarkType(inlines[1].Marks, "bold") ||
			inlines[2].Text != " and " ||
			inlines[3].Type != "inlineMath" || attrStr(inlines[3].Attrs, "latex") != "E=mc^2" ||
			inlines[4].Text != " world!" {
			t.Fatalf("unexpected mid-paragraph merged inlines: %+v", inlines)
		}
		// Inserted rich rune length: len("bold")=4 + len(" and ")=5 + 1(inlineMath) + len(" ")=1 = 11 => caret at 6+11 = 17!
		stAfter := ed.getOrSyncRichState(ed.doc.Blocks[0])
		if a, z := stAfter.doc.Selection(); a != 17 || z != 17 {
			t.Fatalf("expected caret at 17 immediately after pasted inlines, got (%d,%d)", a, z)
		}
		if ed.history.UndoLen() != 1 {
			t.Fatalf("expected 1 undo step, got %d", ed.history.UndoLen())
		}

		// Undo restores exact "Hello world!"
		ed.Undo()
		tt.Frame()
		if ed.doc.Blocks[0].PlainText() != "Hello world!" {
			t.Fatalf("expected Undo to restore 'Hello world!', got %q", ed.doc.Blocks[0].PlainText())
		}

		// Replace selection ("world" at [6,11)) with a Markdown link!
		stSel := ed.getOrSyncRichState(ed.doc.Blocks[0])
		stSel.doc.SetSelection(6, 11)
		tt.Frame()
		tt.SetClipboard("[Mote](https://example.com)")
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()

		inlines = ed.doc.Blocks[0].Inlines
		if len(inlines) != 3 ||
			inlines[0].Text != "Hello " ||
			inlines[1].Text != "Mote" || !hasMarkType(inlines[1].Marks, "link") ||
			inlines[2].Text != "!" {
			t.Fatalf("unexpected selection-replaced inlines: %+v", inlines)
		}
		if a, z := ed.getOrSyncRichState(ed.doc.Blocks[0]).doc.Selection(); a != 10 || z != 10 {
			t.Fatalf("expected caret at 10 after replacing selection, got (%d,%d)", a, z)
		}
	})

	// Inline paste inside an existing Heading or ListItem keeps its parent block type intact.
	t.Run("inside_heading_and_list_item", func(t *testing.T) {
		initDoc := EncodeDocument(&DocumentAST{
			Blocks: []*BlockNode{
				NewHeadingBlock(2, "Roadmap "),
				NewBulletListBlock("Check "),
			},
		})
		ed, tt, _ := newIssue37TestHarness(t, "n_inline_containers", initDoc, contracts.BlockEditorDeps{})

		// Paste inline bold into H2
		h2 := ed.doc.Blocks[0]
		ed.focusBlockWithCaret(h2, true)
		tt.Frame()
		tt.SetClipboard("**Q4**")
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()

		if ed.doc.Blocks[0].Type != "heading" || ed.doc.Blocks[0].HeadingLevel() != 2 {
			t.Fatalf("expected block[0] to remain H2, got %+v", ed.doc.Blocks[0])
		}
		if len(ed.doc.Blocks[0].Inlines) != 2 || ed.doc.Blocks[0].Inlines[1].Text != "Q4" || !hasMarkType(ed.doc.Blocks[0].Inlines[1].Marks, "bold") {
			t.Fatalf("unexpected H2 inlines: %+v", ed.doc.Blocks[0].Inlines)
		}

		// Paste inline link into bullet list item
		liPara := ed.doc.Blocks[1].Children[0].Children[0]
		ed.focusBlockWithCaret(liPara, true)
		tt.Frame()
		tt.SetClipboard("[Spec](https://example.com/spec)")
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()

		if ed.doc.Blocks[1].Type != "bulletList" || len(ed.doc.Blocks[1].Children) != 1 {
			t.Fatalf("expected bulletList to stay intact, got %+v", ed.doc.Blocks[1])
		}
		liIn := ed.doc.Blocks[1].Children[0].Children[0].Inlines
		if len(liIn) != 2 || liIn[1].Text != "Spec" || !hasMarkType(liIn[1].Marks, "link") {
			t.Fatalf("unexpected listItem inlines: %+v", liIn)
		}
	})
}

func TestIssue37SingleLineBlockMarkdownPaste(t *testing.T) {
	imgSHA := strings.Repeat("a", 64)
	w, h := 640, 360
	deps := contracts.BlockEditorDeps{
		OnFetchExternalImage: func(rawURL string) (*contracts.UploadedBlob, error) {
			return &contracts.UploadedBlob{SHA256: imgSHA, Width: &w, Height: &h}, nil
		},
	}

	cases := []struct {
		name   string
		clip   string
		useKey bool
		check  func(t *testing.T, blocks []*BlockNode)
	}{
		{
			name:   "heading_h2_with_bold",
			clip:   "## Section **Alpha**",
			useKey: true,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "heading" || blocks[0].HeadingLevel() != 2 {
					t.Fatalf("expected single H2, got %+v", blocks)
				}
				if len(blocks[0].Inlines) != 2 || blocks[0].Inlines[0].Text != "Section " ||
					blocks[0].Inlines[1].Text != "Alpha" || !hasMarkType(blocks[0].Inlines[1].Marks, "bold") {
					t.Fatalf("expected H2 inline bold preserved, got %+v", blocks[0].Inlines)
				}
			},
		},
		{
			name:   "task_checked",
			clip:   "- [x] Done",
			useKey: true,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "taskList" || len(blocks[0].Children) != 1 ||
					!blocks[0].Children[0].AttrBool("checked", false) || blocks[0].Children[0].PlainText() != "Done" {
					t.Fatalf("expected checked taskList 'Done', got %+v", blocks)
				}
			},
		},
		{
			name:   "task_unchecked",
			clip:   "- [ ] Follow up",
			useKey: false,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "taskList" || len(blocks[0].Children) != 1 ||
					blocks[0].Children[0].AttrBool("checked", false) || blocks[0].Children[0].PlainText() != "Follow up" {
					t.Fatalf("expected unchecked taskList 'Follow up', got %+v", blocks)
				}
			},
		},
		{
			name:   "bullet_item",
			clip:   "- Bullet *item*",
			useKey: true,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "bulletList" || len(blocks[0].Children) != 1 {
					t.Fatalf("expected bulletList, got %+v", blocks)
				}
				in := blocks[0].Children[0].Children[0].Inlines
				if len(in) != 2 || in[1].Text != "item" || !hasMarkType(in[1].Marks, "italic") {
					t.Fatalf("expected italic inside bullet item, got %+v", in)
				}
			},
		},
		{
			name:   "ordered_item",
			clip:   "1. First step",
			useKey: true,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "orderedList" || blocks[0].Children[0].PlainText() != "First step" {
					t.Fatalf("expected orderedList, got %+v", blocks)
				}
			},
		},
		{
			name:   "blockquote",
			clip:   "> Quote with `code`",
			useKey: true,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "blockquote" {
					t.Fatalf("expected blockquote, got %+v", blocks)
				}
				in := blocks[0].Children[0].Inlines
				if len(in) != 2 || in[1].Text != "code" || !hasMarkType(in[1].Marks, "code") {
					t.Fatalf("expected code mark inside blockquote, got %+v", in)
				}
			},
		},
		{
			name:   "callout_note",
			clip:   "> [!NOTE] Remember local-first",
			useKey: true,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "callout" || blocks[0].AttrString("variant") != "note" ||
					blocks[0].Children[0].PlainText() != "Remember local-first" {
					t.Fatalf("expected note callout, got %+v", blocks)
				}
			},
		},
		{
			name:   "horizontal_rule",
			clip:   "---",
			useKey: true,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "horizontalRule" {
					t.Fatalf("expected horizontalRule, got %+v", blocks)
				}
			},
		},
		{
			name:   "display_math_single_line",
			clip:   "$$a^2 + b^2 = c^2$$",
			useKey: true,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "blockMath" || blocks[0].AttrString("latex") != "a^2 + b^2 = c^2" {
					t.Fatalf("expected blockMath, got %+v", blocks)
				}
			},
		},
		{
			name:   "markdown_external_image",
			clip:   "![Diagram](https://example.com/diagram.png)",
			useKey: true,
			check: func(t *testing.T, blocks []*BlockNode) {
				if len(blocks) != 1 || blocks[0].Type != "moteImage" ||
					blocks[0].AttrString("sha256") != imgSHA ||
					blocks[0].AttrString("caption") != "Diagram" {
					t.Fatalf("expected resolved moteImage, got %+v", blocks)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ed, tt, _ := newIssue37TestHarness(t, "n_single_blk_"+tc.name, tiptap.EmptyDocBytes(), deps)
			ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
			tt.Frame()

			tt.SetClipboard(tc.clip)
			if tc.useKey {
				tt.Key(ui.Cmd, ui.KeyV)
			} else {
				tt.Command("paste")
			}
			tt.Frame()

			tc.check(t, ed.doc.Blocks)
			if ed.history.UndoLen() != 1 {
				t.Fatalf("expected strictly 1 undo step, got %d", ed.history.UndoLen())
			}
			ed.Undo()
			tt.Frame()
			if len(ed.doc.Blocks) != 1 || !ed.doc.Blocks[0].IsEmptyParagraph() {
				t.Fatalf("expected Undo to restore empty paragraph, got %+v", ed.doc.Blocks)
			}
		})
	}
}

func TestIssue37MultiBlockRichMarkdownPasteAndSingleUndo(t *testing.T) {
	ed, tt, _ := newIssue37TestHarness(t, "n_multi_rich", tiptap.EmptyDocBytes(), contracts.BlockEditorDeps{})
	ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
	tt.Frame()

	richMD := strings.Join([]string{
		"# Release Notes",
		"",
		"Supports **bold**, *italic*, ~~strike~~, `inline()`, [Mote](https://example.com), and $E=mc^2$.",
		"",
		"- Parent **feature**",
		"  - Nested bullet",
		"  - [x] Nested task",
		"- Second item",
		"",
		"> [!TIP]",
		"> Use `Cmd+Shift+V` for plain text.",
		"",
		"```go",
		"fmt.Println(\"hello\")",
		"```",
		"",
		"```mermaid",
		"flowchart LR",
		"  A --> B",
		"```",
		"",
		"| Name | Status |",
		"| --- | :---: |",
		"| **Paste** | `Ready` |",
		"",
		"$$",
		`\sum_{i=1}^n i = \frac{n(n+1)}{2}`,
		"$$",
		"",
		"---",
	}, "\n")

	// Simulate VS Code / browser clipboard carrying BOTH syntax-highlighted HTML and Markdown text:
	// Markdown text must win and parse into structured Mote AST blocks.
	tt.SetClipboardData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.HTML, []byte(`<div style="color:#d4d4d4"># Release Notes</div>`)),
		transfer.Bytes(transfer.Text, []byte(richMD)),
	)))
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()

	wantTypes := []string{
		"heading",
		"paragraph",
		"bulletList",
		"callout",
		"codeBlock",
		"codeBlock",
		"table",
		"blockMath",
		"horizontalRule",
	}
	if len(ed.doc.Blocks) != len(wantTypes) {
		var got []string
		for _, b := range ed.doc.Blocks {
			got = append(got, b.Type)
		}
		t.Fatalf("expected blocks %v, got %v", wantTypes, got)
	}
	for i, wt := range wantTypes {
		if ed.doc.Blocks[i].Type != wt {
			t.Fatalf("block[%d] type = %q, want %q", i, ed.doc.Blocks[i].Type, wt)
		}
	}

	// Verify nested list inside block[2] (bulletList)
	bl := ed.doc.Blocks[2]
	if len(bl.Children) != 2 || len(bl.Children[0].Children) != 3 ||
		bl.Children[0].Children[1].Type != "bulletList" ||
		bl.Children[0].Children[2].Type != "taskList" ||
		!bl.Children[0].Children[2].Children[0].AttrBool("checked", false) {
		t.Fatalf("expected nested bulletList + checked taskList under item[0], got %+v", bl.Children[0].Children)
	}

	// Verify callout variant & inline code
	co := ed.doc.Blocks[3]
	if co.AttrString("variant") != "tip" || !strings.Contains(co.PlainText(), "Cmd+Shift+V") {
		t.Fatalf("unexpected callout: %+v", co)
	}

	// Verify Go & Mermaid code blocks
	if ed.doc.Blocks[4].AttrString("language") != "go" || ed.doc.Blocks[5].AttrString("language") != "mermaid" {
		t.Fatalf("unexpected code block languages: %q, %q", ed.doc.Blocks[4].AttrString("language"), ed.doc.Blocks[5].AttrString("language"))
	}

	// Verify GFM table cells keep inline bold & code marks
	tbl := ed.doc.Blocks[6]
	if len(tbl.Children) != 2 || len(tbl.Children[1].Children) != 2 {
		t.Fatalf("unexpected table shape: %+v", tbl)
	}
	cell0 := tbl.Children[1].Children[0].Children[0].Inlines
	cell1 := tbl.Children[1].Children[1].Children[0].Inlines
	if len(cell0) != 1 || cell0[0].Text != "Paste" || !hasMarkType(cell0[0].Marks, "bold") {
		t.Fatalf("expected bold 'Paste' in table cell[1,0], got %+v", cell0)
	}
	if len(cell1) != 1 || cell1[0].Text != "Ready" || !hasMarkType(cell1[0].Marks, "code") {
		t.Fatalf("expected code 'Ready' in table cell[1,1], got %+v", cell1)
	}

	// Verify display math
	if !strings.Contains(ed.doc.Blocks[7].AttrString("latex"), `\sum_{i=1}^n`) {
		t.Fatalf("unexpected blockMath latex: %q", ed.doc.Blocks[7].AttrString("latex"))
	}

	// Strictly 1 Undo step restores the empty document!
	if ed.history.UndoLen() != 1 {
		t.Fatalf("expected strictly 1 undo step, got %d", ed.history.UndoLen())
	}
	ed.Undo()
	tt.Frame()
	if len(ed.doc.Blocks) != 1 || !ed.doc.Blocks[0].IsEmptyParagraph() {
		t.Fatalf("expected single Undo to restore initial empty doc, got %+v", ed.doc.Blocks)
	}
}

func TestIssue37PlainTextNonRegressionAndCmdShiftVPlainPaste(t *testing.T) {
	// 1. Plain text & false-positive traps pasted with normal Cmd+V stay untouched plain text.
	plainTraps := []string{
		"Plain unformatted note text.",
		"foo_bar_baz and my__var__name and _private_var",
		"Budget is $100 to $200 (not $100-$200)",
		"Shell path $HOME/$USER and ${FOO}/${BAR}",
		"Visit https://example.com/_docs_/foo_bar?a=$x&b=$y",
		"if (a == 1 && b == 2) { total = a * b * c; }",
		">= 5 and >100ms",
	}

	for _, trap := range plainTraps {
		t.Run("plain_cmd_v_"+trap[:min(12, len(trap))], func(t *testing.T) {
			ed, tt, _ := newIssue37TestHarness(t, "n_plain_trap", tiptap.EmptyDocBytes(), contracts.BlockEditorDeps{})
			ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
			tt.Frame()

			tt.SetClipboard(trap)
			tt.Key(ui.Cmd, ui.KeyV)
			tt.Frame()
			tt.Frame()

			if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" {
				t.Fatalf("trap %q: expected single paragraph, got %+v", trap, ed.doc.Blocks)
			}
			inlines := ed.doc.Blocks[0].Inlines
			if len(inlines) != 1 || inlines[0].Type != "text" || len(inlines[0].Marks) != 0 || inlines[0].Text != trap {
				t.Fatalf("trap %q: expected untouched plain text with zero marks, got %+v", trap, inlines)
			}
		})
	}

	// 2. Cmd+Shift+V (and pasteAndMatchStyle command) pastes raw Markdown text literally without conversion.
	t.Run("cmd_shift_v_single_line_inline_and_block", func(t *testing.T) {
		ed, tt, _ := newIssue37TestHarness(t, "n_plain_shiftv", tiptap.EmptyDocBytes(), contracts.BlockEditorDeps{})
		ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
		tt.Frame()

		rawInline := "**bold** and *italic* and $E=mc^2$ and [Mote](https://example.com)"
		tt.SetClipboard(rawInline)
		tt.Key(ui.Cmd|ui.Shift, ui.KeyV)
		tt.Frame()
		tt.Frame()

		if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" {
			t.Fatalf("expected paragraph after Cmd+Shift+V, got %+v", ed.doc.Blocks)
		}
		in := ed.doc.Blocks[0].Inlines
		if len(in) != 1 || in[0].Type != "text" || len(in[0].Marks) != 0 || in[0].Text != rawInline {
			t.Fatalf("expected raw literal Markdown after Cmd+Shift+V, got %+v", in)
		}
		if ed.history.UndoLen() != 1 {
			t.Fatalf("expected 1 undo step after Cmd+Shift+V, got %d", ed.history.UndoLen())
		}
		ed.Undo()
		tt.Frame()
		if !ed.doc.Blocks[0].IsEmptyParagraph() {
			t.Fatalf("expected Undo to clear Cmd+Shift+V paste, got %+v", ed.doc.Blocks[0].Inlines)
		}

		// Single-line block syntax (# Heading) pasted via pasteAndMatchStyle stays a literal paragraph!
		tt.SetClipboard("# Heading")
		tt.Command("pasteAndMatchStyle")
		tt.Frame()
		tt.Frame()

		if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" || ed.doc.Blocks[0].PlainText() != "# Heading" {
			t.Fatalf("expected literal '# Heading' paragraph after pasteAndMatchStyle, got %+v", ed.doc.Blocks)
		}
	})

	t.Run("cmd_shift_v_multiline_markdown_stays_raw", func(t *testing.T) {
		ed, tt, _ := newIssue37TestHarness(t, "n_plain_shiftv_multi", tiptap.EmptyDocBytes(), contracts.BlockEditorDeps{})
		ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
		tt.Frame()

		rawMulti := "# Title\n- **item**\n> Quote"
		tt.SetClipboard(rawMulti)
		tt.Key(ui.Cmd|ui.Shift, ui.KeyV)
		tt.Frame()
		tt.Frame()

		if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" {
			t.Fatalf("expected single paragraph with raw plain text after Cmd+Shift+V, got %+v", ed.doc.Blocks)
		}
		for _, in := range ed.doc.Blocks[0].Inlines {
			if len(in.Marks) != 0 || (in.Type != "text" && in.Type != "hardBreak") {
				t.Fatalf("expected zero marks and only text/hardBreak after Cmd+Shift+V, got %+v", ed.doc.Blocks[0].Inlines)
			}
		}
		if ed.doc.Blocks[0].PlainText() != rawMulti {
			t.Fatalf("expected plain text %q, got %q", rawMulti, ed.doc.Blocks[0].PlainText())
		}
	})

	// 3. In-app styled richtext.Format copy/paste preserves colors/highlights/bold losslessly.
	t.Run("in_app_styled_richtext_clipboard_preserved", func(t *testing.T) {
		ed, tt, _ := newIssue37TestHarness(t, "n_rich_clip", tiptap.EmptyDocBytes(), contracts.BlockEditorDeps{})
		ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
		tt.Frame()

		rt := richtext.TextOf(richtext.Paragraph{
			Runs: []richtext.Run{
				{Text: "Styled", Attributes: richtext.Attributes{Weight: 700, Italic: true}},
			},
		})
		rawRT, err := rt.MarshalJSON()
		if err != nil {
			t.Fatalf("marshal richtext: %v", err)
		}
		tt.SetClipboardData(transfer.New(transfer.NewItem(
			transfer.Bytes(richtext.Format, rawRT),
			transfer.Bytes(transfer.Text, []byte("Styled")),
		)))
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()
		tt.Frame()

		in := ed.doc.Blocks[0].Inlines
		if len(in) != 1 || in[0].Text != "Styled" || !hasMarkType(in[0].Marks, "bold") || !hasMarkType(in[0].Marks, "italic") {
			t.Fatalf("expected styled richtext clipboard preserved, got %+v", in)
		}
	})

	// 4. Progressive Cmd+A multi-block selection + Cmd+V replaces selected blocks in 1 Undo step.
	t.Run("multi_block_selection_paste_replaces_blocks", func(t *testing.T) {
		initDoc := EncodeDocument(&DocumentAST{
			Blocks: []*BlockNode{
				NewHeadingBlock(1, "Old Title"),
				NewParagraphBlock("Old Body"),
			},
		})
		ed, tt, _ := newIssue37TestHarness(t, "n_sel_all_paste", initDoc, contracts.BlockEditorDeps{})
		ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
		ed.selectAllBlocks()
		tt.Frame()

		tt.SetClipboard("## New Section\n\nReplaced with **Markdown**.")
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()

		if len(ed.doc.Blocks) != 2 ||
			ed.doc.Blocks[0].Type != "heading" || ed.doc.Blocks[0].PlainText() != "New Section" ||
			ed.doc.Blocks[1].Type != "paragraph" || !hasMarkType(ed.doc.Blocks[1].Inlines[1].Marks, "bold") {
			t.Fatalf("unexpected blocks after replacing multi-block selection: %+v", ed.doc.Blocks)
		}
		if ed.history.UndoLen() != 1 {
			t.Fatalf("expected 1 undo step, got %d", ed.history.UndoLen())
		}
		ed.Undo()
		tt.Frame()
		if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[0].PlainText() != "Old Title" || ed.doc.Blocks[1].PlainText() != "Old Body" {
			t.Fatalf("expected Undo to restore original blocks, got %+v", ed.doc.Blocks)
		}
	})
}
