package editor

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func findLeafBlockByText(blocks []*BlockNode, substr string) *BlockNode {
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if len(b.Children) == 0 && strings.Contains(b.PlainText(), substr) {
			return b
		}
		if hit := findLeafBlockByText(b.Children, substr); hit != nil {
			return hit
		}
	}
	return nil
}

func TestListLineHeightAndVerticalPitchMatchesParagraph(t *testing.T) {
	for _, cfg := range []struct {
		name    string
		typo    contracts.TypographyPreset
		compact bool
	}{
		{"Feishu_Normal", contracts.TypographyFeishu, false},
		{"Feishu_Compact", contracts.TypographyFeishu, true},
		{"Craft_Normal", contracts.TypographyCraft, false},
		{"Craft_Compact", contracts.TypographyCraft, true},
	} {
		t.Run(cfg.name, func(t *testing.T) {
			p1 := NewParagraphBlock("Plain line one")
			p2 := NewParagraphBlock("Plain line two")
			bList := &BlockNode{
				ID:   nextBlockID(),
				Type: "bulletList",
				Children: []*BlockNode{
					{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Bullet line one")}},
					{
						ID:   nextBlockID(),
						Type: "listItem",
						Children: []*BlockNode{
							NewParagraphBlock("Bullet line two"),
							NewParagraphBlock("Indented child para"),
							{
								ID:   nextBlockID(),
								Type: "bulletList",
								Children: []*BlockNode{
									{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Nested bullet alpha")}},
								},
							},
						},
					},
					{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Bullet line three")}},
				},
			}
			oList := NewOrderedListBlock(1, "Ordered line one", "Ordered line two")
			tList := &BlockNode{
				ID:   nextBlockID(),
				Type: "taskList",
				Children: []*BlockNode{
					{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": false}, Children: []*BlockNode{NewParagraphBlock("Task line one")}},
					{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": true}, Children: []*BlockNode{NewParagraphBlock("Task line two")}},
				},
			}
			pAfter := NewParagraphBlock("Plain line after")

			ed := New(contracts.BlockEditorDeps{})
			ed.SetDocument("note_rhythm_"+cfg.name, EncodeDocument(&DocumentAST{
				Blocks: []*BlockNode{p1, p2, bList, oList, tList, pAfter},
			}))
			props := contracts.BlockEditorProps{
				NoteID:     "note_rhythm_" + cfg.name,
				PaperWidth: contracts.WidthStandard,
				Typography: cfg.typo,
				Compact:    cfg.compact,
			}

			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(false, func() {
					c.Root().Background(theme.BgBody())
					ed.Render(c, props)
				})
			}, 1000, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			tt.Frame()
			tt.Frame()
			tt.Frame()

			labels := []string{
				"Plain line one",
				"Plain line two",
				"Bullet line one",
				"Bullet line two",
				"Indented child para",
				"Nested bullet alpha",
				"Bullet line three",
				"Ordered line one",
				"Ordered line two",
				"Task line one",
				"Task line two",
				"Plain line after",
			}
			rects := make([]ui.Rect, len(labels))
			for i, lbl := range labels {
				blk := findLeafBlockByText(ed.doc.Blocks, lbl)
				if blk == nil {
					t.Fatalf("missing block %q", lbl)
				}
				r, ok := ed.commentBlockRects[blk.ID]
				if !ok || r.H <= 0 {
					t.Fatalf("missing rendered rect for %q: %+v", lbl, r)
				}
				rects[i] = r
			}

			// Verify pitch between every consecutive single-line row matches paragraph-to-paragraph pitch!
			// Note: top-level paragraphs record outer block row rect (topPad+edH+bottomPad) while nested
			// paragraphs inside listItem record ed.Bounds() (shifted +topPad from wrap top). Compare the
			// inner text top Y directly by accounting for topPad on top-level blocks (blocks.go:705).
			topPad := float32(3)
			if cfg.compact {
				topPad = 1.5
			}
			textTop := func(i int) float32 {
				// Blocks rendered via renderBlockItem record line.Bounds() (including wrap topPad).
				if i == 0 || i == 1 || i == 4 || i == len(labels)-1 {
					return rects[i].Y + topPad
				}
				return rects[i].Y
			}
			basePitch := textTop(1) - textTop(0)
			if basePitch <= 16 {
				t.Fatalf("unexpected basePitch=%.2f", basePitch)
			}
			for i := 1; i < len(labels); i++ {
				pitch := textTop(i) - textTop(i-1)
				if absFloat32(pitch-basePitch) > 0.5 {
					t.Errorf("pitch %q -> %q = %.2fpt, want %.2fpt (diff=%.2fpt)",
						labels[i-1], labels[i], pitch, basePitch, pitch-basePitch)
				}
			}
		})
	}
}

func TestTabIndentAndOutdentBlocksIntoListItems(t *testing.T) {
	// 1. Paragraph below bulletList with nested sublist:
	//    1st Tab -> inside Item 1; 2nd Tab -> inside Sub 1.1; Shift+Tab twice -> back to top level!
	bList := &BlockNode{
		ID:   nextBlockID(),
		Type: "bulletList",
		Children: []*BlockNode{
			{
				ID:   nextBlockID(),
				Type: "listItem",
				Children: []*BlockNode{
					NewParagraphBlock("Item 1"),
					{
						ID:   nextBlockID(),
						Type: "bulletList",
						Children: []*BlockNode{
							{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Sub 1.1")}},
						},
					},
				},
			},
		},
	}
	pBelow := NewParagraphBlock("Detail paragraph")
	codeBelow := NewCodeBlock("go", "fmt.Println(42)")
	quoteBelow := NewBlockquoteBlock("Quoted detail")
	toggleBelow := NewToggleBlock("Extra details", false)

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("note_tab_list", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{bList, pBelow, codeBelow, quoteBelow, toggleBelow},
	}))
	props := contracts.BlockEditorProps{NoteID: "note_tab_list", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 760, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	p := findLeafBlockByText(ed.doc.Blocks, "Detail paragraph")
	pID := p.ID
	ed.focusedBlockID = pID
	ed.requestFocusBlockID = pID
	ed.getOrSyncRichState(p).doc.SetSelection(6, 6)
	tt.Frame()

	// 1st Tab: moves "Detail paragraph" into Item 1.Children (index 2, after nested bulletList).
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	item1 := ed.doc.Blocks[0].Children[0]
	if len(item1.Children) != 3 || item1.Children[2].ID != pID {
		t.Fatalf("1st Tab failed to tuck paragraph into Item 1: children=%d", len(item1.Children))
	}
	if a, z := ed.richStates[pID].doc.Selection(); a != 6 || z != 6 || ed.focusedBlockID != pID {
		t.Fatalf("1st Tab lost caret/focus: focus=%s sel=(%d,%d)", ed.focusedBlockID, a, z)
	}

	// Verify Markdown serialization includes 2-space indented child paragraph.
	md := tiptap.DocToMarkdown(ed.GetDocumentJSON())
	if !strings.Contains(md, "  Detail paragraph") {
		t.Fatalf("expected indented child paragraph in markdown export; got:\n%s", md)
	}

	// 2nd Tab: moves "Detail paragraph" into Sub 1.1.Children!
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	sub11 := item1.Children[1].Children[0]
	if len(item1.Children) != 2 || len(sub11.Children) != 2 || sub11.Children[1].ID != pID {
		t.Fatalf("2nd Tab failed to tuck paragraph into Sub 1.1: item1=%d sub11=%d", len(item1.Children), len(sub11.Children))
	}

	// 1st Shift+Tab: lifts "Detail paragraph" back into Item 1.Children!
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if len(sub11.Children) != 1 || len(item1.Children) != 3 || item1.Children[2].ID != pID {
		t.Fatalf("1st Shift+Tab failed to lift paragraph to Item 1: sub11=%d item1=%d", len(sub11.Children), len(item1.Children))
	}

	// Enter inside non-empty indented paragraph splits inside Item 1 (does NOT mutate Item 1's heading text!).
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(item1.Children) != 4 || item1.Children[0].PlainText() != "Item 1" ||
		item1.Children[2].PlainText() != "Detail" || item1.Children[3].PlainText() != " paragraph" {
		t.Fatalf("Enter inside indented paragraph misbehaved: children=%d item0=%q c2=%q",
			len(item1.Children), item1.Children[0].PlainText(), item1.Children[2].PlainText())
	}

	// Clear the new trailing indented paragraph and press Enter -> exits Item 1 cleanly to top level!
	tailP := item1.Children[3]
	ed.getOrSyncRichState(tailP).doc.SetText(InlinesToRichText(nil, ed.getOrSyncRichState(tailP).reg))
	tailP.Inlines = nil
	ed.focusedBlockID = tailP.ID
	ed.requestFocusBlockID = tailP.ID
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(item1.Children) != 3 || ed.doc.Blocks[1].ID != tailP.ID {
		t.Fatalf("Enter on empty trailing indented paragraph did not exit cleanly: item1=%d blk1=%s",
			len(item1.Children), ed.doc.Blocks[1].ID)
	}

	// Undo twice restores single "Detail paragraph" inside Item 1; 2nd Shift+Tab lifts it back to top level.
	ed.Undo()
	ed.Undo()
	tt.Frame()
	p = findLeafBlockByText(ed.doc.Blocks, "Detail paragraph")
	ed.focusedBlockID = p.ID
	ed.requestFocusBlockID = p.ID
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if ed.doc.Blocks[1].ID != p.ID || len(ed.doc.Blocks[0].Children[0].Children) != 2 {
		t.Fatalf("2nd Shift+Tab failed to lift paragraph back to top level")
	}

	// 2. Selected non-text codeBlock right after bulletList -> Tab tucks it into Item 1, Shift+Tab lifts back out!
	// Move paragraph back inside first so codeBlock immediately follows bulletList.
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	cb := ed.doc.Blocks[1]
	if cb.Type != "codeBlock" {
		t.Fatalf("expected codeBlock at Blocks[1], got %s", cb.Type)
	}
	ed.selectBlock(cb.ID)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	item1 = ed.doc.Blocks[0].Children[0]
	if last := item1.Children[len(item1.Children)-1]; last.ID != cb.ID || ed.selectedBlockID != cb.ID {
		t.Fatalf("Tab on selected codeBlock did not tuck into Item 1 (last=%s sel=%s)", last.ID, ed.selectedBlockID)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if ed.doc.Blocks[1].ID != cb.ID || ed.selectedBlockID != cb.ID {
		t.Fatalf("Shift+Tab on selected codeBlock did not lift out of Item 1")
	}
	// Tab blockquote (via first paragraph) and toggleBlock (via summary) when right after bulletList.
	tt.Key(0, ui.KeyTab) // tuck codeBlock back in so blockquote is now Blocks[1]
	tt.Frame()
	qp := findLeafBlockByText(ed.doc.Blocks, "Quoted detail")
	ed.focusedBlockID = qp.ID
	ed.requestFocusBlockID = qp.ID
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	item1 = ed.doc.Blocks[0].Children[0]
	if item1.Children[len(item1.Children)-1].Type != "blockquote" {
		t.Fatalf("Tab on blockquote after list did not tuck blockquote into Item 1")
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if ed.doc.Blocks[1].Type != "blockquote" {
		t.Fatalf("Shift+Tab on blockquote inside listItem did not lift blockquote back out")
	}

	// 3. Mixed list types: orderedList followed by bulletList -> Tab on bullet index 0 nests inside orderedList item!
	ed.SetDocument("note_tab_mixed", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{
			NewOrderedListBlock(1, "Step one", "Step two"),
			NewBulletListBlock("Sub bullet"),
		},
	}))
	props.NoteID = "note_tab_mixed"
	tt.Frame()
	sb := findLeafBlockByText(ed.doc.Blocks, "Sub bullet")
	ed.focusedBlockID = sb.ID
	ed.requestFocusBlockID = sb.ID
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(ed.doc.Blocks) != 1 || len(ed.doc.Blocks[0].Children[1].Children) != 2 ||
		ed.doc.Blocks[0].Children[1].Children[1].Type != "bulletList" {
		t.Fatalf("expected bulletList nested under 'Step two'; blocks=%d", len(ed.doc.Blocks))
	}

	// 4. Shift+Tab on indented child paragraph in a non-last orderedList item splits cleanly with start=2!
	olSplit := &BlockNode{
		ID:    nextBlockID(),
		Type:  "orderedList",
		Attrs: map[string]any{"start": 1},
		Children: []*BlockNode{
			{
				ID:       nextBlockID(),
				Type:     "listItem",
				Children: []*BlockNode{NewParagraphBlock("First"), NewParagraphBlock("Middle note")},
			},
			{
				ID:       nextBlockID(),
				Type:     "listItem",
				Children: []*BlockNode{NewParagraphBlock("Second")},
			},
		},
	}
	ed.SetDocument("note_tab_split", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{olSplit}}))
	props.NoteID = "note_tab_split"
	tt.Frame()
	mid := findLeafBlockByText(ed.doc.Blocks, "Middle note")
	ed.focusedBlockID = mid.ID
	ed.requestFocusBlockID = mid.ID
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if len(ed.doc.Blocks) != 3 ||
		ed.doc.Blocks[0].Type != "orderedList" ||
		ed.doc.Blocks[1].PlainText() != "Middle note" ||
		ed.doc.Blocks[2].Type != "orderedList" ||
		ed.doc.Blocks[2].AttrInt("start", 1) != 2 {
		t.Fatalf("expected split orderedList with start=2; blocks=%d", len(ed.doc.Blocks))
	}

	// 5. Backspace at offset 0 of Item 1 containing indented child paragraph preserves the child paragraph!
	ed.Undo()
	tt.Frame()
	firstP := findLeafBlockByText(ed.doc.Blocks, "First")
	ed.focusedBlockID = firstP.ID
	ed.requestFocusBlockID = firstP.ID
	ed.getOrSyncRichState(firstP).doc.SetSelection(0, 0)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if findLeafBlockByText(ed.doc.Blocks, "Middle note") == nil {
		t.Fatalf("Backspace unwrap on list item dropped its indented child paragraph!")
	}
}

func TestListRhythmAndNestedBlockVisualSnapshot(t *testing.T) {
	if os.Getenv("MOTE_EXPORT_LIST_SHOTS") != "1" {
		t.Skip("set MOTE_EXPORT_LIST_SHOTS=1 to export 2x Retina list screenshots")
	}
	artifactDir := os.Getenv("MOTE_ARTIFACT_DIR")
	if artifactDir == "" {
		t.Fatal("MOTE_ARTIFACT_DIR must be set")
	}

	rawJSON := EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{
			NewHeadingBlock(2, "List Rhythm & Indented Blocks"),
			NewParagraphBlock("Normal paragraph line 1 — baseline reference above the list."),
			NewParagraphBlock("Normal paragraph line 2 — identical vertical rhythm with list items."),
			{
				ID:   nextBlockID(),
				Type: "bulletList",
				Children: []*BlockNode{
					{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("First bullet item matching body pitch")}},
					{
						ID:   nextBlockID(),
						Type: "listItem",
						Children: []*BlockNode{
							NewParagraphBlock("Second bullet item containing nested blocks via Tab"),
							NewParagraphBlock("Indented continuation paragraph tucked inside item 2."),
							NewCodeBlock("sql", "SELECT account_id FROM persona WHERE active = true;"),
							{
								ID:   nextBlockID(),
								Type: "bulletList",
								Children: []*BlockNode{
									{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Nested sub-bullet level 2 (no extra bottom gap)")}},
								},
							},
						},
					},
					{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Third bullet item right after nested list")}},
				},
			},
			NewOrderedListBlock(1, "Ordered step one", "Ordered step two"),
			{
				ID:   nextBlockID(),
				Type: "taskList",
				Children: []*BlockNode{
					{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": true}, Children: []*BlockNode{NewParagraphBlock("Task completed with centered strike")}},
					{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": false}, Children: []*BlockNode{NewParagraphBlock("Task pending at identical pitch")}},
				},
			},
			NewParagraphBlock("Normal paragraph below list — seamless vertical rhythm."),
		},
	})

	for _, tc := range []struct {
		dark bool
		file string
	}{
		{false, "fix_list_rhythm_light.png"},
		{true, "fix_list_rhythm_dark.png"},
	} {
		ed := New(contracts.BlockEditorDeps{})
		ed.SetDocument("note_vis_list", rawJSON)
		props := contracts.BlockEditorProps{NoteID: "note_vis_list", PaperWidth: contracts.WidthStandard}
		darkFlag := tc.dark
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(darkFlag, func() {
				design.ApplyThemeScrollbar(c)
				c.Root().Background(theme.BgBody())
				ed.Render(c, props)
			})
		}, 960, 740, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		tt.Frame()

		img := tt.Image()
		if img == nil {
			t.Fatalf("nil screenshot for %s", tc.file)
		}
		f, err := os.Create(filepath.Join(artifactDir, tc.file))
		if err != nil {
			t.Fatalf("create %s: %v", tc.file, err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatalf("encode %s: %v", tc.file, err)
		}
		_ = f.Close()
	}
}
