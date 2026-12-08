package editor

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func makeTestBitmap(w, h int, fill color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, fill)
		}
	}
	return ui.NewBitmap(img)
}

func makeAllNonTextBlockSpecs() []struct {
	name      string
	wantLabel string
	build     func() *BlockNode
} {
	w, h := 160, 80
	return []struct {
		name      string
		wantLabel string
		build     func() *BlockNode
	}{
		{"horizontalRule", "Divider", func() *BlockNode { return NewHorizontalRuleBlock() }},
		{"blockMath", "Math equation", func() *BlockNode { return NewBlockMathBlock(`E = mc^2`) }},
		{"codeBlock_go", "Code block", func() *BlockNode { return NewCodeBlock("go", "fmt.Println(\"hi\")") }},
		{"codeBlock_mermaid", "Code block", func() *BlockNode { return NewCodeBlock("mermaid", "flowchart LR\n  A --> B") }},
		{"table", "Table", func() *BlockNode { return NewTableBlock(2, 2) }},
		{"moteImage_loaded", "Image", func() *BlockNode { return NewImageBlock("sha_test_img", &w, &h, "Diagram") }},
		{"moteImage_placeholder", "Image", func() *BlockNode { return NewImageBlock("", nil, nil, "") }},
		{"moteAttachment", "Attachment", func() *BlockNode { return NewAttachmentBlock("sha_att", "spec.pdf", 4096, "application/pdf") }},
		{"moteWhiteboard", "Canvas", func() *BlockNode { return NewWhiteboardBlock("wb_1", "System Map", 200) }},
		{"moteCollection", "Collection", func() *BlockNode { return NewCollectionBlock("db_1", "Roadmap") }},
	}
}

func TestIssue38TwoStepBackspaceAndUndoAcrossAllNonTextBlocks(t *testing.T) {
	testBmp := makeTestBitmap(160, 80, color.RGBA{R: 220, G: 230, B: 245, A: 255})

	for _, tc := range makeAllNonTextBlockSpecs() {
		for _, trailingEmpty := range []bool{false, true} {
			subName := tc.name + "/nonEmptyAfter"
			if trailingEmpty {
				subName = tc.name + "/emptyAfter"
			}
			t.Run(subName, func(t *testing.T) {
				var deletedLabels []string
				var lastUndo func()
				ed := New(contracts.BlockEditorDeps{
					Renderer: renderers.New(),
					GetBlobBitmap: func(sha string, maxSide int) *ui.Bitmap {
						if sha == "sha_test_img" {
							return testBmp
						}
						return nil
					},
					OnBlockDeleted: func(label string, undo func()) {
						deletedLabels = append(deletedLabels, label)
						lastUndo = undo
					},
				})

				pBefore := NewParagraphBlock("Before")
				target := tc.build()
				afterText := "After"
				if trailingEmpty {
					afterText = ""
				}
				pAfter := NewParagraphBlock(afterText)

				ed.SetDocument("n_bs_"+tc.name, EncodeDocument(&DocumentAST{
					Blocks: []*BlockNode{pBefore, target, pAfter},
				}))
				props := contracts.BlockEditorProps{
					NoteID:     "n_bs_" + tc.name,
					PaperWidth: contracts.WidthStandard,
				}

				tt := ui.NewTesterWith(func(c *ui.Context) {
					theme.WithDark(false, func() {
						ed.Render(c, props)
					})
				}, 1000, 760, ui.TesterOptions{
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				tt.Move(4, 4)
				tt.Frame()
				tt.Frame()

				beforeID := ed.doc.Blocks[0].ID
				targetID := ed.doc.Blocks[1].ID
				afterBlk := ed.doc.Blocks[2]

				// Focus trailing paragraph at caret (0, 0).
				ed.focusBlockWithCaret(afterBlk, false)
				tt.Frame()
				tt.Frame()

				imgBeforeSel := tt.Image()

				// 1st Backspace: selects target non-text block WITHOUT deleting it, and selection MUST survive frame renders!
				tt.Key(0, ui.KeyBackspace)
				tt.Frame()
				tt.Frame()

				if ed.selectedBlockID != targetID {
					t.Fatalf("after 1st Backspace: expected selectedBlockID=%q, got %q", targetID, ed.selectedBlockID)
				}
				if len(ed.doc.Blocks) != 3 {
					t.Fatalf("after 1st Backspace: block must NOT be deleted yet; len=%d", len(ed.doc.Blocks))
				}

				// Visual check: selection ring stays strictly on body and NEVER bleeds into left gutter!
				if r := ed.selectedBlockAnchorRect; r.W > 0 && r.H > 0 {
					gutterX := int(r.X - 24)
					midY := int(r.Y + r.H/2)
					if gutterX >= 4 && midY >= 4 && midY < imgBeforeSel.Bounds().Dy()-4 {
						if imgBeforeSel.RGBAAt(gutterX, midY) != tt.Image().RGBAAt(gutterX, midY) {
							t.Fatalf("selection ring bled into left gutter at (%d,%d)", gutterX, midY)
						}
					}
				}

				// 2nd Backspace: deletes target completely in 1 Undo step + fires OnBlockDeleted + focuses neighbor!
				tt.Key(0, ui.KeyBackspace)
				tt.Frame()
				tt.Frame()

				if ed.selectedBlockID != "" {
					t.Fatalf("after 2nd Backspace: expected selectedBlockID cleared, got %q", ed.selectedBlockID)
				}
				if len(ed.doc.Blocks) != 2 {
					t.Fatalf("after 2nd Backspace: expected 2 remaining blocks, got %d (%+v)", len(ed.doc.Blocks), ed.doc.Blocks)
				}
				if ed.doc.Blocks[0].ID != beforeID || ed.doc.Blocks[1].PlainText() != afterText {
					t.Fatalf("unexpected remaining blocks: [%q, %q]", ed.doc.Blocks[0].PlainText(), ed.doc.Blocks[1].PlainText())
				}
				if ed.focusedBlockID != beforeID {
					t.Fatalf("expected focus restored to preceding block %q, got %q", beforeID, ed.focusedBlockID)
				}
				if ed.history.UndoLen() != 1 {
					t.Fatalf("expected strictly 1 Undo step, got %d", ed.history.UndoLen())
				}
				if len(deletedLabels) != 1 || deletedLabels[0] != tc.wantLabel || lastUndo == nil {
					t.Fatalf("expected OnBlockDeleted(%q, undo), got labels=%v undo=%v", tc.wantLabel, deletedLabels, lastUndo != nil)
				}

				// Cmd+Z restores the deleted block in 1 step and re-selects it cleanly!
				tt.Key(ui.Cmd, ui.KeyZ)
				tt.Frame()
				tt.Frame()

				if len(ed.doc.Blocks) != 3 || ed.doc.Blocks[1].ID != targetID {
					t.Fatalf("expected Cmd+Z to restore deleted block %q, got %+v", targetID, ed.doc.Blocks)
				}
				if ed.selectedBlockID != targetID {
					t.Fatalf("expected Undo to re-select restored block %q, got %q", targetID, ed.selectedBlockID)
				}

				// Cmd+Shift+Z (Redo) deletes it again!
				tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
				tt.Frame()
				if len(ed.doc.Blocks) != 2 {
					t.Fatalf("expected Redo to re-delete block, got len=%d", len(ed.doc.Blocks))
				}

				// Toast undo callback also restores it cleanly!
				lastUndo()
				tt.Frame()
				if len(ed.doc.Blocks) != 3 || ed.doc.Blocks[1].ID != targetID {
					t.Fatalf("expected toast undo callback to restore block %q", targetID)
				}
			})
		}
	}
}

func TestIssue38TwoStepForwardDeleteAndUndoAcrossAllNonTextBlocks(t *testing.T) {
	testBmp := makeTestBitmap(160, 80, color.RGBA{R: 210, G: 235, B: 220, A: 255})

	for _, tc := range makeAllNonTextBlockSpecs() {
		t.Run(tc.name, func(t *testing.T) {
			var deletedLabels []string
			ed := New(contracts.BlockEditorDeps{
				Renderer: renderers.New(),
				GetBlobBitmap: func(sha string, maxSide int) *ui.Bitmap {
					if sha == "sha_test_img" {
						return testBmp
					}
					return nil
				},
				OnBlockDeleted: func(label string, undo func()) {
					deletedLabels = append(deletedLabels, label)
				},
			})

			pBefore := NewParagraphBlock("Before")
			target := tc.build()
			pAfter := NewParagraphBlock("After")

			ed.SetDocument("n_del_"+tc.name, EncodeDocument(&DocumentAST{
				Blocks: []*BlockNode{pBefore, target, pAfter},
			}))
			props := contracts.BlockEditorProps{
				NoteID:     "n_del_" + tc.name,
				PaperWidth: contracts.WidthStandard,
			}

			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(false, func() {
					ed.Render(c, props)
				})
			}, 1000, 760, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.Move(4, 4)
			tt.Frame()
			tt.Frame()

			beforeBlk := ed.doc.Blocks[0]
			targetID := ed.doc.Blocks[1].ID

			// Focus preceding paragraph at END of text.
			ed.focusBlockWithCaret(beforeBlk, true)
			tt.Frame()
			tt.Frame()

			// 1st Delete: selects following block and survives render frames!
			tt.Key(0, ui.KeyDelete)
			tt.Frame()
			tt.Frame()

			if ed.selectedBlockID != targetID || len(ed.doc.Blocks) != 3 {
				t.Fatalf("after 1st Delete: expected selectedBlockID=%q and len=3, got sel=%q len=%d",
					targetID, ed.selectedBlockID, len(ed.doc.Blocks))
			}

			// 2nd Delete: deletes target completely in 1 Undo step and focuses preceding paragraph!
			tt.Key(0, ui.KeyDelete)
			tt.Frame()
			tt.Frame()

			if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[0].ID != beforeBlk.ID || ed.doc.Blocks[1].PlainText() != "After" {
				t.Fatalf("after 2nd Delete: unexpected blocks=%+v", ed.doc.Blocks)
			}
			if ed.focusedBlockID != beforeBlk.ID {
				t.Fatalf("expected focus restored to %q after Delete, got %q", beforeBlk.ID, ed.focusedBlockID)
			}
			if len(deletedLabels) != 1 || deletedLabels[0] != tc.wantLabel {
				t.Fatalf("expected OnBlockDeleted(%q), got %v", tc.wantLabel, deletedLabels)
			}

			// Cmd+Z restores target!
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Frame()
			if len(ed.doc.Blocks) != 3 || ed.doc.Blocks[1].ID != targetID {
				t.Fatalf("expected Cmd+Z to restore %q, got %+v", targetID, ed.doc.Blocks)
			}
		})
	}
}

func TestIssue38ClickNonTextBlocksAndDirectDeleteWithoutTextFocus(t *testing.T) {
	testBmp := makeTestBitmap(160, 80, color.RGBA{R: 230, G: 220, B: 245, A: 255})
	w, h := 160, 80

	clickCases := []struct {
		name    string
		build   func() *BlockNode
		clickPt func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32)
		delKey  ui.Key
	}{
		{
			name:  "horizontalRule",
			build: func() *BlockNode { return NewHorizontalRuleBlock() },
			clickPt: func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32) {
				// HR sits right below paragraph 0.
				r0, _ := findAccessBlock(tt, "paragraph", 0)
				return r0.X + r0.W/2, r0.Y + r0.H + 12
			},
			delKey: ui.KeyBackspace,
		},
		{
			name:  "moteAttachment",
			build: func() *BlockNode { return NewAttachmentBlock("sha_a", "design.pdf", 2048, "application/pdf") },
			clickPt: func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32) {
				r0, _ := findAccessBlock(tt, "paragraph", 0)
				return r0.X + 80, r0.Y + r0.H + 30
			},
			delKey: ui.KeyDelete,
		},
		{
			name:  "moteImage_placeholder",
			build: func() *BlockNode { return NewImageBlock("", nil, nil, "") },
			clickPt: func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32) {
				r0, _ := findAccessBlock(tt, "paragraph", 0)
				return r0.X + r0.W/2, r0.Y + r0.H + 50
			},
			delKey: ui.KeyBackspace,
		},
		{
			name:  "moteImage_loaded",
			build: func() *BlockNode { return NewImageBlock("sha_test_img", &w, &h, "Caption text") },
			clickPt: func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32) {
				r0, _ := findAccessBlock(tt, "paragraph", 0)
				return r0.X + r0.W/2, r0.Y + r0.H + 45
			},
			delKey: ui.KeyBackspace,
		},
		{
			name:  "moteWhiteboard",
			build: func() *BlockNode { return NewWhiteboardBlock("wb_click", "Architecture", 200) },
			clickPt: func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32) {
				r0, _ := findAccessBlock(tt, "paragraph", 0)
				return r0.X + r0.W/2, r0.Y + r0.H + 80
			},
			delKey: ui.KeyBackspace,
		},
		{
			name:  "moteCollection",
			build: func() *BlockNode { return NewCollectionBlock("db_click", "Tasks") },
			clickPt: func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32) {
				r0, _ := findAccessBlock(tt, "paragraph", 0)
				return r0.X + 80, r0.Y + r0.H + 30
			},
			delKey: ui.KeyDelete,
		},
		{
			name:  "codeBlock_mermaid_preview",
			build: func() *BlockNode { return NewCodeBlock("mermaid", "flowchart TD\n  A --> B") },
			clickPt: func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32) {
				r0, _ := findAccessBlock(tt, "paragraph", 0)
				return r0.X + r0.W/2, r0.Y + r0.H + 60
			},
			delKey: ui.KeyBackspace,
		},
		{
			name:  "codeBlock_header",
			build: func() *BlockNode { return NewCodeBlock("go", "var x = 1") },
			clickPt: func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32) {
				r0, _ := findAccessBlock(tt, "paragraph", 0)
				// Click middle of codeBlock header bar (clear of language button on left and Copy button on right).
				return r0.X + r0.W/2, r0.Y + r0.H + 20
			},
			delKey: ui.KeyBackspace,
		},
		{
			name:  "table_top_strip",
			build: func() *BlockNode { return NewTableBlock(2, 2) },
			clickPt: func(ed *BlockEditor, tt *ui.Tester, blk *BlockNode) (float32, float32) {
				r0, _ := findAccessBlock(tt, "paragraph", 0)
				// Click left side of table's top control strip (clear of right-aligned action buttons).
				return r0.X + 40, r0.Y + r0.H + 18
			},
			delKey: ui.KeyBackspace,
		},
	}

	for _, tc := range clickCases {
		t.Run(tc.name, func(t *testing.T) {
			ed := New(contracts.BlockEditorDeps{
				Renderer: renderers.New(),
				GetBlobBitmap: func(sha string, maxSide int) *ui.Bitmap {
					if sha == "sha_test_img" {
						return testBmp
					}
					return nil
				},
			})
			pTop := NewParagraphBlock("Top paragraph")
			target := tc.build()
			ed.SetDocument("n_clk_"+tc.name, EncodeDocument(&DocumentAST{
				Blocks: []*BlockNode{pTop, target},
			}))
			props := contracts.BlockEditorProps{
				NoteID:     "n_clk_" + tc.name,
				PaperWidth: contracts.WidthStandard,
			}

			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(false, func() {
					ed.Render(c, props)
				})
			}, 1000, 760, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			// Deliberately NO text input focused before clicking the non-text block!
			tt.Move(4, 4)
			tt.Frame()
			tt.Frame()
			if ed.focusedBlockID != "" || ed.selectedBlockID != "" {
				t.Fatalf("expected clean unfocused start, got focused=%q selected=%q", ed.focusedBlockID, ed.selectedBlockID)
			}

			targetBlk := ed.doc.Blocks[1]
			cx, cy := tc.clickPt(ed, tt, targetBlk)
			tt.ClickAt(cx, cy)
			tt.Frame()
			tt.Frame()

			if ed.selectedBlockID != targetBlk.ID {
				t.Fatalf("clicking %s at (%.1f,%.1f) failed to select block %q; got selected=%q focused=%q",
					tc.name, cx, cy, targetBlk.ID, ed.selectedBlockID, ed.focusedBlockID)
			}

			// Press Backspace/Delete directly -> immediately deletes the clicked block!
			tt.Key(0, tc.delKey)
			tt.Frame()

			if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].PlainText() != "Top paragraph" {
				t.Fatalf("expected clicked %s deleted by %v; remaining=%+v", tc.name, tc.delKey, ed.doc.Blocks)
			}
			if ed.focusedBlockID != ed.doc.Blocks[0].ID {
				t.Fatalf("expected focus on surviving paragraph %q, got %q", ed.doc.Blocks[0].ID, ed.focusedBlockID)
			}
		})
	}

	// Verify deleting the SOLE non-text block in a document creates & focuses a clean empty paragraph ready for typing!
	t.Run("sole_block_delete_creates_focused_paragraph", func(t *testing.T) {
		ed := New(contracts.BlockEditorDeps{Renderer: renderers.New()})
		ed.SetDocument("n_sole_hr", EncodeDocument(&DocumentAST{
			Blocks: []*BlockNode{NewHorizontalRuleBlock()},
		}))
		props := contracts.BlockEditorProps{NoteID: "n_sole_hr", PaperWidth: contracts.WidthStandard}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(false, func() {
				ed.Render(c, props)
			})
		}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()
		tt.Frame()

		// FocusStart lands directly on sole HR (selected), then Backspace deletes it and creates focused empty paragraph!
		ed.FocusStart()
		tt.Frame()
		if ed.selectedBlockID != ed.doc.Blocks[0].ID {
			t.Fatalf("expected FocusStart on sole HR to select it, got %q", ed.selectedBlockID)
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if len(ed.doc.Blocks) != 1 || !ed.doc.Blocks[0].IsEmptyParagraph() {
			t.Fatalf("expected 1 empty paragraph after deleting sole HR, got %+v", ed.doc.Blocks)
		}
		tt.Type("Fresh start")
		tt.Frame()
		if ed.doc.Blocks[0].PlainText() != "Fresh start" {
			t.Fatalf("expected immediate typing into surviving paragraph, got %q", ed.doc.Blocks[0].PlainText())
		}
	})

	// Verify image caption editing does NOT delete the image on Backspace, and Esc in caption selects the image!
	t.Run("image_caption_backspace_and_esc_to_delete", func(t *testing.T) {
		ed := New(contracts.BlockEditorDeps{
			GetBlobBitmap: func(sha string, maxSide int) *ui.Bitmap { return testBmp },
		})
		ed.SetDocument("n_img_cap", EncodeDocument(&DocumentAST{
			Blocks: []*BlockNode{
				NewParagraphBlock("Intro"),
				NewImageBlock("sha_test_img", &w, &h, "AB"),
			},
		}))
		props := contracts.BlockEditorProps{NoteID: "n_img_cap", PaperWidth: contracts.WidthStandard}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(false, func() {
				ed.Render(c, props)
			})
		}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()
		tt.Frame()

		// Click the caption text field ("AB")
		var capBounds ui.Rect
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleTextField && acc.Value == "AB" {
				capBounds = acc.Bounds
				break
			}
		}
		if capBounds.W == 0 {
			t.Fatalf("expected image caption text field in accessibility tree; access=%+v", tt.AccessAll())
		}
		tt.ClickAt(capBounds.X+capBounds.W-4, capBounds.Y+capBounds.H/2)
		tt.Frame()
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()

		// Image MUST still exist and caption should now be "A"!
		if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[1].Type != "moteImage" {
			t.Fatalf("Backspace inside caption must NOT delete image block")
		}
		if got := ed.doc.Blocks[1].AttrString("caption"); got != "A" {
			t.Fatalf("expected caption edited to 'A', got %q", got)
		}

		// Press Esc in caption -> selects the image block -> Backspace deletes the image!
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if ed.selectedBlockID != ed.doc.Blocks[1].ID {
			t.Fatalf("expected Esc in caption to select image block %q, got %q", ed.doc.Blocks[1].ID, ed.selectedBlockID)
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].PlainText() != "Intro" {
			t.Fatalf("expected Backspace after caption Esc to delete image, got %+v", ed.doc.Blocks)
		}
	})
}

func TestIssue38FullTopToBottomAndBottomToTopKeyboardTraversal(t *testing.T) {
	testBmp := makeTestBitmap(120, 60, color.RGBA{R: 200, G: 215, B: 235, A: 255})
	w, h := 120, 60

	togOpen := NewToggleBlock("Open toggle", true)
	_, openBody := togOpen.ToggleParts()
	openBody.Children = []*BlockNode{NewParagraphBlock("Inside open toggle")}

	togClosed := NewToggleHeadingBlock(2, "Closed toggle H2", false)
	_, closedBody := togClosed.ToggleParts()
	closedBody.Children = []*BlockNode{NewParagraphBlock("Hidden child")}

	cl := NewColumnList(2)
	cl.Children[0].Children = []*BlockNode{NewParagraphBlock("Col 0 text")}
	cl.Children[1].Children = []*BlockNode{NewParagraphBlock("Col 1 text")}

	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("Start para"),
			NewHeadingBlock(2, "Section Heading"),
			NewHorizontalRuleBlock(),
			NewBlockMathBlock(`a^2 + b^2 = c^2`),
			NewCodeBlock("go", "line 1\nline 2"),
			NewCodeBlock("mermaid", "flowchart LR\n  A --> B"),
			NewTableBlock(2, 2),
			NewImageBlock("sha_nav", &w, &h, "Nav pic"),
			NewAttachmentBlock("sha_att", "notes.pdf", 1024, "application/pdf"),
			NewWhiteboardBlock("wb_nav", "Board", 180),
			NewCollectionBlock("db_nav", "Database"),
			NewCalloutBlock("info", "ℹ️", "Callout text"),
			NewBlockquoteBlock("Quote text"),
			togOpen,
			togClosed,
			NewBulletListBlock("Bullet 1"),
			NewOrderedListBlock(1, "Ordered 1"),
			NewTaskListBlock(false, "Task 1"),
			cl,
			NewParagraphBlock("End para"),
		},
	}

	upAtStartHits := 0
	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		GetBlobBitmap: func(sha string, maxSide int) *ui.Bitmap {
			if sha == "sha_nav" {
				return testBmp
			}
			return nil
		},
	})
	ed.SetDocument("n_nav_all", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_nav_all",
		PaperWidth: contracts.WidthStandard,
		OnUpAtDocStart: func() {
			upAtStartHits++
		},
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1040, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	activeID := func() string {
		if ed.focusedBlockID != "" {
			return ed.focusedBlockID
		}
		return ed.selectedBlockID
	}

	startID := ed.doc.Blocks[0].ID
	endID := ed.doc.Blocks[len(ed.doc.Blocks)-1].ID

	// 1. Traverse top -> bottom purely via KeyDown!
	ed.FocusStart()
	tt.Frame()
	if activeID() != startID {
		t.Fatalf("expected FocusStart on %q, got %q", startID, activeID())
	}

	visitedDown := map[string]bool{activeID(): true}
	reachedEnd := false
	for step := 0; step < 60; step++ {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		cur := activeID()
		if cur == "" {
			t.Fatalf("downward step %d lost keyboard focus completely!", step)
		}
		visitedDown[cur] = true
		if cur == endID {
			reachedEnd = true
			break
		}
	}
	if !reachedEnd {
		t.Fatalf("KeyDown traversal got trapped before reaching End para %q; last active=%q", endID, activeID())
	}

	// Verify EVERY non-text block was visited on the way down (none skipped or trapped)!
	for _, idx := range []int{2, 3, 4, 5, 7, 8, 9, 10} {
		id := ed.doc.Blocks[idx].ID
		if !visitedDown[id] {
			t.Fatalf("expected KeyDown traversal to visit block[%d] type=%q (%s)", idx, ed.doc.Blocks[idx].Type, id)
		}
	}
	// Verify hidden child of closed toggle was NOT visited!
	_, hiddenBody := ed.doc.Blocks[14].ToggleParts()
	if visitedDown[hiddenBody.Children[0].ID] {
		t.Fatalf("KeyDown traversal must NOT enter collapsed toggle children")
	}

	// 2. Traverse bottom -> top purely via KeyUp!
	visitedUp := map[string]bool{activeID(): true}
	reachedStart := false
	for step := 0; step < 60; step++ {
		tt.Key(0, ui.KeyUp)
		tt.Frame()
		cur := activeID()
		if cur == "" {
			t.Fatalf("upward step %d lost keyboard focus completely!", step)
		}
		visitedUp[cur] = true
		if cur == startID {
			reachedStart = true
			break
		}
	}
	if !reachedStart {
		t.Fatalf("KeyUp traversal got trapped before returning to Start para %q; last active=%q", startID, activeID())
	}
	for _, idx := range []int{2, 3, 4, 5, 7, 8, 9, 10} {
		id := ed.doc.Blocks[idx].ID
		if !visitedUp[id] {
			t.Fatalf("expected KeyUp traversal to visit block[%d] type=%q (%s)", idx, ed.doc.Blocks[idx].Type, id)
		}
	}

	// One more KeyUp at Start para invokes OnUpAtDocStart!
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if upAtStartHits != 1 {
		t.Fatalf("expected KeyUp at doc start to invoke OnUpAtDocStart once, got %d", upAtStartHits)
	}

	// 3. Verify KeyLeft / KeyRight smoothly step onto and past non-text blocks (e.g. Heading -> HR -> BlockMath -> HR -> Heading)!
	headingBlk := ed.doc.Blocks[1]
	hrID := ed.doc.Blocks[2].ID
	mathID := ed.doc.Blocks[3].ID
	ed.focusBlockWithCaret(headingBlk, true)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if ed.selectedBlockID != hrID {
		t.Fatalf("expected KeyRight at end of heading to select HR (%s), got %q", hrID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if ed.selectedBlockID != mathID {
		t.Fatalf("expected KeyRight on selected HR to select blockMath (%s), got %q", mathID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if ed.selectedBlockID != hrID {
		t.Fatalf("expected KeyLeft on selected blockMath to step back to HR (%s), got %q", hrID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if ed.focusedBlockID != headingBlk.ID {
		t.Fatalf("expected KeyLeft on selected HR to focus end of heading (%s), got %q", headingBlk.ID, ed.focusedBlockID)
	}
}

func TestIssue38SelectedBlockEnterEscDuplicateReorderAndSecondaryActions(t *testing.T) {
	testBmp := makeTestBitmap(120, 60, color.RGBA{R: 225, G: 225, B: 240, A: 255})
	w, h := 120, 60
	var openedWB, openedCol string

	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		GetBlobBitmap: func(sha string, maxSide int) *ui.Bitmap {
			if sha == "sha_act" {
				return testBmp
			}
			return nil
		},
		OnOpenWhiteboardModal: func(wbID string) { openedWB = wbID },
		OnOpenCollection:      func(dbID string) { openedCol = dbID },
	})

	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("Top"),
			NewBlockMathBlock(`x`),
			NewCodeBlock("go", "a := 1"),
			NewCodeBlock("mermaid", "flowchart LR\n  A --> B"),
			NewTableBlock(2, 2),
			NewImageBlock("sha_act", &w, &h, "Pic"),
			NewWhiteboardBlock("wb_act", "Flow", 180),
			NewCollectionBlock("db_act", "Items"),
			NewHorizontalRuleBlock(),
			NewTaskListBlock(false, "Keyboard todo"),
		},
	}
	ed.SetDocument("n_actions", EncodeDocument(doc))
	props := contracts.BlockEditorProps{NoteID: "n_actions", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1040, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. blockMath: select -> Enter opens math popover -> type -> Enter commits & re-selects -> Cmd+Enter inserts para below!
	mathBlk := ed.doc.Blocks[1]
	ed.selectBlock(mathBlk.ID)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if ed.mathEditBlockID != mathBlk.ID {
		t.Fatalf("expected Enter on selected blockMath to open math popover, got %q", ed.mathEditBlockID)
	}
	tt.Key(ui.Cmd, ui.KeyRight)
	tt.Type(` + y`)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ed.mathEditBlockID != "" || ed.selectedBlockID != mathBlk.ID || mathBlk.AttrString("latex") != "x + y" {
		t.Fatalf("expected Enter in math popover to commit 'x + y' and re-select blockMath; edit=%q sel=%q latex=%q",
			ed.mathEditBlockID, ed.selectedBlockID, mathBlk.AttrString("latex"))
	}
	// Re-open and test Esc returns to selecting blockMath!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.mathEditBlockID != "" || ed.selectedBlockID != mathBlk.ID {
		t.Fatalf("expected Esc in math popover to close popover and re-select blockMath; edit=%q sel=%q",
			ed.mathEditBlockID, ed.selectedBlockID)
	}
	// Cmd+Enter on selected blockMath inserts & focuses a paragraph right below!
	countBefore := len(ed.doc.Blocks)
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if len(ed.doc.Blocks) != countBefore+1 || ed.doc.Blocks[2].Type != "paragraph" || ed.focusedBlockID != ed.doc.Blocks[2].ID {
		t.Fatalf("expected Cmd+Enter on selected blockMath to insert & focus paragraph below; len=%d focus=%q",
			len(ed.doc.Blocks), ed.focusedBlockID)
	}
	// Clean up inserted paragraph via Undo
	ed.Undo()
	tt.Frame()

	// 2. codeBlock: Esc inside codeBlock selects it -> Cmd+D duplicates -> Cmd+Shift+Up reorders -> Enter re-enters -> Esc -> Backspace deletes!
	codeBlk := ed.doc.Blocks[2]
	ed.focusBlockWithCaret(codeBlk, true)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.selectedBlockID != codeBlk.ID {
		t.Fatalf("expected Esc inside codeBlock to select codeBlock %q, got %q", codeBlk.ID, ed.selectedBlockID)
	}
	// Cmd+D duplicates selected codeBlock and selects the duplicate!
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Frame()
	if len(ed.doc.Blocks) != countBefore+1 || ed.doc.Blocks[3].Type != "codeBlock" || ed.selectedBlockID != ed.doc.Blocks[3].ID {
		t.Fatalf("expected Cmd+D on selected codeBlock to duplicate & select clone; len=%d sel=%q", len(ed.doc.Blocks), ed.selectedBlockID)
	}
	dupCodeID := ed.doc.Blocks[3].ID
	// Cmd+Shift+Up moves duplicated codeBlock from index 3 to index 2!
	tt.Key(ui.Cmd|ui.Shift, ui.KeyUp)
	tt.Frame()
	if ed.doc.Blocks[2].ID != dupCodeID || ed.selectedBlockID != dupCodeID {
		t.Fatalf("expected Cmd+Shift+Up to move selected codeBlock to index 2 keeping selection; idx2=%q sel=%q",
			ed.doc.Blocks[2].ID, ed.selectedBlockID)
	}
	// Cmd+Shift+Down moves it back to index 3!
	tt.Key(ui.Cmd|ui.Shift, ui.KeyDown)
	tt.Frame()
	if ed.doc.Blocks[3].ID != dupCodeID || ed.selectedBlockID != dupCodeID {
		t.Fatalf("expected Cmd+Shift+Down to move selected codeBlock back to index 3")
	}
	// Enter on selected codeBlock focuses code editor; Esc selects it again; Backspace deletes it!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ed.focusedBlockID != dupCodeID || ed.selectedBlockID != "" {
		t.Fatalf("expected Enter on selected codeBlock to focus editor; focus=%q sel=%q", ed.focusedBlockID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.selectedBlockID != dupCodeID {
		t.Fatalf("expected Esc in code editor to re-select %q, got %q", dupCodeID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(ed.doc.Blocks) != countBefore {
		t.Fatalf("expected Backspace on selected codeBlock to delete it, len=%d want %d", len(ed.doc.Blocks), countBefore)
	}

	// 3. Mermaid Preview block: select -> Enter switches to Split mode & focuses code editor!
	mmdBlk := ed.doc.Blocks[3]
	if ed.codeStates[mmdBlk.ID].mermaidMode != 1 {
		t.Fatalf("expected Mermaid block initially in Preview mode (1)")
	}
	ed.selectBlock(mmdBlk.ID)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ed.codeStates[mmdBlk.ID].mermaidMode != 0 || ed.focusedBlockID != mmdBlk.ID {
		t.Fatalf("expected Enter on selected Mermaid Preview block to switch to Split (0) and focus editor; mode=%d focus=%q",
			ed.codeStates[mmdBlk.ID].mermaidMode, ed.focusedBlockID)
	}

	// 4. Table: focus cell (1,1) -> Esc selects whole table -> Enter focuses cell (0,0) -> Esc -> Backspace deletes entire table -> Undo restores!
	tblBlk := ed.doc.Blocks[4]
	ed.focusTableCell(tblBlk, 1, 1, false)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.selectedBlockID != tblBlk.ID {
		t.Fatalf("expected Esc inside table cell to select table %q, got %q", tblBlk.ID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	cell00ID := tblBlk.Children[0].Children[0].Children[0].ID
	if ed.focusedBlockID != cell00ID {
		t.Fatalf("expected Enter on selected table to focus cell (0,0) (%q), got %q", cell00ID, ed.focusedBlockID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(ed.doc.Blocks) != countBefore-1 {
		t.Fatalf("expected Backspace on selected table to delete entire table; len=%d", len(ed.doc.Blocks))
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if len(ed.doc.Blocks) != countBefore || ed.doc.Blocks[4].Type != "table" {
		t.Fatalf("expected Cmd+Z to restore deleted table")
	}

	// 5. Image: Space opens lightbox, Esc closes lightbox keeping selection, 2nd Esc clears selection (and Backspace does NOT delete!), Enter inserts para below!
	imgBlk := ed.doc.Blocks[5]
	ed.selectBlock(imgBlk.ID)
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if ed.lightboxImageSHA != "sha_act" {
		t.Fatalf("expected Space on selected image to open lightbox, got %q", ed.lightboxImageSHA)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.lightboxImageSHA != "" || ed.selectedBlockID != imgBlk.ID {
		t.Fatalf("expected 1st Esc to close lightbox while keeping image selected; lb=%q sel=%q", ed.lightboxImageSHA, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.selectedBlockID != "" {
		t.Fatalf("expected 2nd Esc to clear image selection, got %q", ed.selectedBlockID)
	}
	// Backspace when deselected via Esc must NOT delete the image!
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(ed.doc.Blocks) != countBefore {
		t.Fatalf("Backspace after Esc cleared selection must NOT delete image")
	}

	// 6. Whiteboard & Collection: Space/Cmd+Enter opens canvas/collection; Enter inserts paragraph below!
	wbBlk := ed.doc.Blocks[6]
	ed.selectBlock(wbBlk.ID)
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if openedWB != "wb_act" {
		t.Fatalf("expected Space on selected whiteboard to call OnOpenWhiteboardModal('wb_act'), got %q", openedWB)
	}

	colBlk := ed.doc.Blocks[7]
	ed.selectBlock(colBlk.ID)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if openedCol != "db_act" {
		t.Fatalf("expected Cmd+Enter on selected collection to call OnOpenCollection('db_act'), got %q", openedCol)
	}

	// HorizontalRule: Enter inserts & focuses empty paragraph right below!
	hrBlk := ed.doc.Blocks[8]
	ed.selectBlock(hrBlk.ID)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(ed.doc.Blocks) != countBefore+1 || ed.doc.Blocks[9].Type != "paragraph" || ed.focusedBlockID != ed.doc.Blocks[9].ID {
		t.Fatalf("expected Enter on selected HR to insert & focus paragraph below; len=%d focus=%q", len(ed.doc.Blocks), ed.focusedBlockID)
	}
	tt.Type("After divider")
	tt.Frame()
	if ed.doc.Blocks[9].PlainText() != "After divider" {
		t.Fatalf("expected typing after Enter on HR, got %q", ed.doc.Blocks[9].PlainText())
	}

	// 7. TaskList: Cmd+Enter toggles taskItem checked state purely by keyboard!
	taskBlk := ed.doc.Blocks[len(ed.doc.Blocks)-1]
	taskItem := taskBlk.Children[0]
	taskPara := taskItem.Children[0]
	ed.focusBlockWithCaret(taskPara, true)
	tt.Frame()
	if taskItem.AttrBool("checked", false) {
		t.Fatalf("expected task initially unchecked")
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if !taskItem.AttrBool("checked", false) {
		t.Fatalf("expected Cmd+Enter inside taskItem to toggle checked=true")
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if taskItem.AttrBool("checked", false) {
		t.Fatalf("expected second Cmd+Enter inside taskItem to toggle checked=false")
	}
}

func TestIssue38NonTextBlocksInsideColumnAndToggleAndContainers(t *testing.T) {
	// Verify non-text blocks nested inside columns and toggles support 2-step Backspace,
	// auto-cleanup of empty column -> unwrap columnList, and arrow traversal without dead-ends!
	cl := NewColumnList(2)
	cl.Children[0].Children = []*BlockNode{NewParagraphBlock("Left col")}
	cl.Children[1].Children = []*BlockNode{NewHorizontalRuleBlock(), NewParagraphBlock("")}

	tog := NewToggleBlock("Details", true)
	_, togBody := tog.ToggleParts()
	togBody.Children = []*BlockNode{NewBlockMathBlock(`\pi`), NewParagraphBlock("After math")}

	ed := New(contracts.BlockEditorDeps{Renderer: renderers.New()})
	ed.SetDocument("n_nested", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{cl, tog},
	}))
	props := contracts.BlockEditorProps{NoteID: "n_nested", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	// 1. Inside Column 1: 2-step Backspace from empty paragraph below HR deletes the HR!
	col1 := ed.doc.Blocks[0].Children[1]
	hrInCol := col1.Children[0]
	emptyInCol := col1.Children[1]
	ed.focusBlockWithCaret(emptyInCol, false)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if ed.selectedBlockID != hrInCol.ID {
		t.Fatalf("expected 1st Backspace inside column to select HR %q, got %q", hrInCol.ID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(col1.Children) != 1 || col1.Children[0].ID != emptyInCol.ID {
		t.Fatalf("expected 2nd Backspace inside column to delete HR leaving empty paragraph; got %+v", col1.Children)
	}
	// Backspace on the now-sole empty paragraph in Column 1 removes empty Column 1 and auto-unwraps columnList!
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if ed.doc.Blocks[0].Type != "paragraph" || ed.doc.Blocks[0].PlainText() != "Left col" {
		t.Fatalf("expected deleting empty column to auto-unwrap columnList to 'Left col', got %+v", ed.doc.Blocks[0])
	}

	// 2. Inside open Toggle: 2-step Backspace from paragraph after blockMath deletes blockMath cleanly!
	togNode := ed.doc.Blocks[1]
	_, body := togNode.ToggleParts()
	mathInTog := body.Children[0]
	paraInTog := body.Children[1]
	ed.focusBlockWithCaret(paraInTog, false)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if ed.selectedBlockID != mathInTog.ID {
		t.Fatalf("expected 1st Backspace inside toggle to select blockMath %q, got %q", mathInTog.ID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(body.Children) != 1 || body.Children[0].ID != paraInTog.ID {
		t.Fatalf("expected 2nd Backspace inside toggle to delete blockMath; got %+v", body.Children)
	}
}

func TestIssue38SlashMenuKeyboardCreationForEveryBlockType(t *testing.T) {
	cases := []struct {
		query    string
		wantType string
		verify   func(t *testing.T, ed *BlockEditor, tt *ui.Tester)
	}{
		{
			query:    "h1",
			wantType: "heading",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Title 1")
				tt.Frame()
				if ed.doc.Blocks[0].HeadingLevel() != 1 || ed.doc.Blocks[0].PlainText() != "Title 1" {
					t.Fatalf("expected focused H1 'Title 1', got %+v", ed.doc.Blocks[0])
				}
			},
		},
		{
			query:    "h2",
			wantType: "heading",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Title 2")
				tt.Frame()
				if ed.doc.Blocks[0].HeadingLevel() != 2 || ed.doc.Blocks[0].PlainText() != "Title 2" {
					t.Fatalf("expected focused H2 'Title 2', got %+v", ed.doc.Blocks[0])
				}
			},
		},
		{
			query:    "h3",
			wantType: "heading",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Title 3")
				tt.Frame()
				if ed.doc.Blocks[0].HeadingLevel() != 3 || ed.doc.Blocks[0].PlainText() != "Title 3" {
					t.Fatalf("expected focused H3 'Title 3', got %+v", ed.doc.Blocks[0])
				}
			},
		},
		{
			query:    "togglelist",
			wantType: "toggleBlock",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Summary")
				tt.Frame()
				sum, _ := ed.doc.Blocks[0].ToggleParts()
				if sum.PlainText() != "Summary" {
					t.Fatalf("expected focused toggleBlock summary 'Summary', got %q", sum.PlainText())
				}
			},
		},
		{
			query:    "toggleh1",
			wantType: "toggleHeading",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("TH1")
				tt.Frame()
				sum, _ := ed.doc.Blocks[0].ToggleParts()
				if ed.doc.Blocks[0].HeadingLevel() != 1 || sum.PlainText() != "TH1" {
					t.Fatalf("expected focused toggleHeading(1) 'TH1'")
				}
			},
		},
		{
			query:    "todo",
			wantType: "taskList",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Ship fix")
				tt.Frame()
				if ed.doc.Blocks[0].PlainText() != "Ship fix" {
					t.Fatalf("expected focused taskList 'Ship fix', got %q", ed.doc.Blocks[0].PlainText())
				}
			},
		},
		{
			query:    "ul",
			wantType: "bulletList",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Item A")
				tt.Frame()
				if ed.doc.Blocks[0].PlainText() != "Item A" {
					t.Fatalf("expected focused bulletList 'Item A', got %q", ed.doc.Blocks[0].PlainText())
				}
			},
		},
		{
			query:    "ol",
			wantType: "orderedList",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Step 1")
				tt.Frame()
				if ed.doc.Blocks[0].PlainText() != "Step 1" {
					t.Fatalf("expected focused orderedList 'Step 1', got %q", ed.doc.Blocks[0].PlainText())
				}
			},
		},
		{
			query:    "quote",
			wantType: "blockquote",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Wisdom")
				tt.Frame()
				if ed.doc.Blocks[0].PlainText() != "Wisdom" {
					t.Fatalf("expected focused blockquote 'Wisdom', got %q", ed.doc.Blocks[0].PlainText())
				}
			},
		},
		{
			query:    "callout",
			wantType: "callout",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Heads up")
				tt.Frame()
				if ed.doc.Blocks[0].PlainText() != "Heads up" {
					t.Fatalf("expected focused callout 'Heads up', got %q", ed.doc.Blocks[0].PlainText())
				}
			},
		},
		{
			query:    "divider",
			wantType: "horizontalRule",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				if len(ed.doc.Blocks) != 2 || ed.focusedBlockID != ed.doc.Blocks[1].ID {
					t.Fatalf("expected trailing paragraph focused after /divider")
				}
				// Immediate 2-step Backspace deletes the divider!
				tt.Key(0, ui.KeyBackspace)
				tt.Frame()
				if ed.selectedBlockID != ed.doc.Blocks[0].ID {
					t.Fatalf("expected 1st Backspace to select newly inserted divider")
				}
				tt.Key(0, ui.KeyBackspace)
				tt.Frame()
				if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" {
					t.Fatalf("expected 2nd Backspace to delete newly inserted divider")
				}
			},
		},
		{
			query:    "2col",
			wantType: "columnList",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("Col1")
				tt.Frame()
				if len(ed.doc.Blocks[0].Children) != 2 || ed.doc.Blocks[0].Children[0].Children[0].PlainText() != "Col1" {
					t.Fatalf("expected focused Col 0 in 2-col layout")
				}
			},
		},
		{
			query:    "3col",
			wantType: "columnList",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("First")
				tt.Frame()
				if len(ed.doc.Blocks[0].Children) != 3 || ed.doc.Blocks[0].Children[0].Children[0].PlainText() != "First" {
					t.Fatalf("expected focused Col 0 in 3-col layout")
				}
			},
		},
		{
			query:    "table",
			wantType: "table",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("HeaderA")
				tt.Frame()
				if ed.doc.Blocks[0].Children[0].Children[0].Children[0].PlainText() != "HeaderA" {
					t.Fatalf("expected cell (0,0) focused immediately after /table")
				}
			},
		},
		{
			query:    "col",
			wantType: "moteCollection",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				if len(ed.doc.Blocks) != 2 || ed.focusedBlockID != ed.doc.Blocks[1].ID {
					t.Fatalf("expected trailing paragraph focused after /col")
				}
			},
		},
		{
			query:    "code",
			wantType: "codeBlock",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				tt.Type("let x = 42")
				tt.Frame()
				if strings.TrimSpace(ed.doc.Blocks[0].CodeText()) != "let x = 42" {
					t.Fatalf("expected codeBlock editor focused immediately after /code, got %q", ed.doc.Blocks[0].CodeText())
				}
			},
		},
		{
			query:    "board",
			wantType: "moteWhiteboard",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				if len(ed.doc.Blocks) != 2 || ed.focusedBlockID != ed.doc.Blocks[1].ID {
					t.Fatalf("expected trailing paragraph focused after /board")
				}
			},
		},
		{
			query:    "math",
			wantType: "blockMath",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				if ed.mathEditBlockID != ed.doc.Blocks[0].ID {
					t.Fatalf("expected /math to open blockMath popover focused")
				}
				tt.Type(`\sum_{i=1}^n i`)
				tt.Frame()
				tt.Key(0, ui.KeyEnter)
				tt.Frame()
				if ed.mathEditBlockID != "" || ed.doc.Blocks[0].AttrString("latex") != `\sum_{i=1}^n i` || ed.selectedBlockID != ed.doc.Blocks[0].ID {
					t.Fatalf("expected Enter to commit math and select blockMath; latex=%q sel=%q",
						ed.doc.Blocks[0].AttrString("latex"), ed.selectedBlockID)
				}
			},
		},
		{
			query:    "mermaid",
			wantType: "codeBlock",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				cs := ed.codeStates[ed.doc.Blocks[0].ID]
				if cs == nil || cs.mermaidMode != 0 || ed.focusedBlockID != ed.doc.Blocks[0].ID {
					t.Fatalf("expected /mermaid to open Split mode (0) with code editor focused; cs=%+v focus=%q", cs, ed.focusedBlockID)
				}
			},
		},
		{
			query:    "img",
			wantType: "moteImage",
			verify: func(t *testing.T, ed *BlockEditor, tt *ui.Tester) {
				if len(ed.doc.Blocks) != 2 || ed.focusedBlockID != ed.doc.Blocks[1].ID {
					t.Fatalf("expected trailing paragraph focused after /img")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run("slash_"+tc.query, func(t *testing.T) {
			ed := New(contracts.BlockEditorDeps{
				Renderer: renderers.New(),
				ListCollections: func() []contracts.CollectionSummary {
					return []contracts.CollectionSummary{{ID: "db_slash", Name: "Tasks"}}
				},
				OnCreateWhiteboard: func() (string, string, error) {
					return "wb_slash", "Sketch", nil
				},
			})
			ed.SetDocument("n_slash_"+tc.query, tiptap.EmptyDocBytes())
			props := contracts.BlockEditorProps{NoteID: "n_slash_" + tc.query, PaperWidth: contracts.WidthStandard}

			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(false, func() {
					ed.Render(c, props)
				})
			}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			tt.Frame()

			ed.FocusStart()
			tt.Frame()
			tt.Type("/" + tc.query)
			tt.Frame()
			if !ed.slashMenu.open {
				t.Fatalf("expected slash menu open for /%s", tc.query)
			}
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			tt.Frame()

			if len(ed.doc.Blocks) == 0 || ed.doc.Blocks[0].Type != tc.wantType {
				t.Fatalf("/%s + Enter: expected block[0].Type=%q, got %+v", tc.query, tc.wantType, ed.doc.Blocks)
			}
			tc.verify(t, ed, tt)
		})
	}

	// Also verify ArrowDown / ArrowUp inside Slash Menu + Enter selects the highlighted item!
	t.Run("slash_arrow_navigation", func(t *testing.T) {
		ed := New(contracts.BlockEditorDeps{Renderer: renderers.New()})
		ed.SetDocument("n_slash_arrows", tiptap.EmptyDocBytes())
		props := contracts.BlockEditorProps{NoteID: "n_slash_arrows", PaperWidth: contracts.WidthStandard}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(false, func() {
				ed.Render(c, props)
			})
		}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()
		ed.FocusStart()
		tt.Frame()
		tt.Type("/")
		tt.Frame()
		// baseSlashCommands[0]=paragraph, [1]=h1, [2]=h2 -> Down, Down, Up -> selects [1]=h1!
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		tt.Key(0, ui.KeyUp)
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if ed.doc.Blocks[0].Type != "heading" || ed.doc.Blocks[0].HeadingLevel() != 1 {
			t.Fatalf("expected Slash Menu Down,Down,Up,Enter to insert H1, got %+v", ed.doc.Blocks[0])
		}
	})
}

func TestIssue38HeaderIsolationEmbeddedCollectionInputAndDeletionChains(t *testing.T) {
	// 1. Header Note Title input isolation + embedded collection input isolation
	t.Run("header_and_embedded_collection_input_isolation", func(t *testing.T) {
		titleVal := "My Note"
		filterVal := "todo"
		ed := New(contracts.BlockEditorDeps{
			Renderer: renderers.New(),
			RenderEmbeddedCollection: func(c *ui.Context, blockID, dbID string, _, _ bool) {
				ui.Column(c).Key("emb-col-" + blockID).Padding(12).Gap(8).Children(func() {
					ui.Text(c, "Embedded Collection Header").FontSize(13)
					ui.TextInputBase(c.Key("emb-col-filter-"+blockID), &filterVal).
						Label("Collection filter").
						Width(180).
						Height(26)
				})
			},
		})
		ed.SetDocument("n_iso", EncodeDocument(&DocumentAST{
			Blocks: []*BlockNode{
				NewHorizontalRuleBlock(),
				NewCollectionBlock("db_iso", "Sprint"),
				NewParagraphBlock("After"),
			},
		}))
		props := contracts.BlockEditorProps{
			NoteID:     "n_iso",
			PaperWidth: contracts.WidthStandard,
			Header: func(c *ui.Context) {
				ui.Box(c).FillWidth().Padding(8, 24).Children(func() {
					ui.TextInputBase(c.Key("note-title-input"), &titleVal).
						Label("Note title").
						Width(300).
						Height(32)
				})
			},
		}

		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(false, func() {
				ed.Render(c, props)
			})
		}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()
		tt.Frame()

		// Select HR, then click Note Title -> HR selection clears and Backspace edits title (NOT HR)!
		ed.selectBlock(ed.doc.Blocks[0].ID)
		tt.Frame()
		if ed.selectedBlockID != ed.doc.Blocks[0].ID {
			t.Fatalf("expected HR selected")
		}
		titleAcc, okTitle := tt.Access("Note title")
		if !okTitle {
			t.Fatalf("expected Note title input in accessibility tree")
		}
		tt.ClickAt(titleAcc.Bounds.X+titleAcc.Bounds.W-4, titleAcc.Bounds.Y+titleAcc.Bounds.H/2)
		tt.Frame()
		tt.Frame()
		if ed.selectedBlockID != "" {
			t.Fatalf("expected HR selection cleared after clicking Note title, got %q", ed.selectedBlockID)
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if len(ed.doc.Blocks) != 3 || titleVal != "My Not" {
			t.Fatalf("expected Backspace in Note title to edit title ('My Not') and keep all 3 blocks; title=%q len=%d", titleVal, len(ed.doc.Blocks))
		}

		// Click embedded collection filter input -> Backspace edits filter (NOT deleting collection block)!
		fltAcc, okFlt := tt.Access("Collection filter")
		if !okFlt {
			t.Fatalf("expected Collection filter input in accessibility tree")
		}
		tt.ClickAt(fltAcc.Bounds.X+fltAcc.Bounds.W-4, fltAcc.Bounds.Y+fltAcc.Bounds.H/2)
		tt.Frame()
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if len(ed.doc.Blocks) != 3 || filterVal != "tod" {
			t.Fatalf("expected Backspace in embedded collection input to edit filter ('tod') and keep all 3 blocks; filter=%q len=%d", filterVal, len(ed.doc.Blocks))
		}

		// Now 2-step Backspace from paragraph after collection selects & deletes the collection cleanly!
		ed.focusBlockWithCaret(ed.doc.Blocks[2], false)
		tt.Frame()
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if ed.selectedBlockID != ed.doc.Blocks[1].ID {
			t.Fatalf("expected 1st Backspace to select embedded collection block %q, got %q", ed.doc.Blocks[1].ID, ed.selectedBlockID)
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[1].PlainText() != "After" {
			t.Fatalf("expected 2nd Backspace to delete embedded collection block; blocks=%+v", ed.doc.Blocks)
		}
	})

	// 2. Deleting block[0] (no preceding block) focuses block[1] at caret offset (0, 0)
	t.Run("delete_first_block_focuses_next_at_start", func(t *testing.T) {
		ed := New(contracts.BlockEditorDeps{Renderer: renderers.New()})
		ed.SetDocument("n_first_del", EncodeDocument(&DocumentAST{
			Blocks: []*BlockNode{
				NewHorizontalRuleBlock(),
				NewParagraphBlock("Keep me"),
			},
		}))
		props := contracts.BlockEditorProps{NoteID: "n_first_del", PaperWidth: contracts.WidthStandard}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(false, func() {
				ed.Render(c, props)
			})
		}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()

		afterBlk := ed.doc.Blocks[1]
		ed.focusBlockWithCaret(afterBlk, false)
		tt.Frame()
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()

		if len(ed.doc.Blocks) != 1 || ed.focusedBlockID != afterBlk.ID {
			t.Fatalf("expected surviving 'Keep me' focused, blocks=%d focus=%q", len(ed.doc.Blocks), ed.focusedBlockID)
		}
		a, z := ed.richStates[afterBlk.ID].doc.Selection()
		if a != 0 || z != 0 {
			t.Fatalf("expected caret at offset (0,0) on next block after deleting block[0], got (%d,%d)", a, z)
		}
	})

	// 3. Consecutive non-text block deletion chain + multi-step Undo + Cmd+D / Cmd+Shift+Up/Down on rich text blocks
	t.Run("consecutive_non_text_chain_and_rich_block_shortcuts", func(t *testing.T) {
		ed := New(contracts.BlockEditorDeps{Renderer: renderers.New()})
		ed.SetDocument("n_chain", EncodeDocument(&DocumentAST{
			Blocks: []*BlockNode{
				NewHorizontalRuleBlock(),
				NewBlockMathBlock(`a+b`),
				NewImageBlock("", nil, nil, ""),
				NewParagraphBlock(""),
			},
		}))
		props := contracts.BlockEditorProps{NoteID: "n_chain", PaperWidth: contracts.WidthStandard}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(false, func() {
				ed.Render(c, props)
			})
		}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()

		hrID := ed.doc.Blocks[0].ID
		mathID := ed.doc.Blocks[1].ID
		imgID := ed.doc.Blocks[2].ID
		tailID := ed.doc.Blocks[3].ID

		ed.focusBlockWithCaret(ed.doc.Blocks[3], false)
		tt.Frame()

		// 1st Backspace selects img; 2nd deletes img -> selects math; 3rd deletes math -> selects hr; 4th deletes hr -> focuses tail!
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if ed.selectedBlockID != imgID {
			t.Fatalf("step 1: expected img %q selected, got %q", imgID, ed.selectedBlockID)
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if len(ed.doc.Blocks) != 3 || ed.selectedBlockID != mathID {
			t.Fatalf("step 2: expected img deleted and math %q selected; len=%d sel=%q", mathID, len(ed.doc.Blocks), ed.selectedBlockID)
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if len(ed.doc.Blocks) != 2 || ed.selectedBlockID != hrID {
			t.Fatalf("step 3: expected math deleted and hr %q selected; len=%d sel=%q", hrID, len(ed.doc.Blocks), ed.selectedBlockID)
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if len(ed.doc.Blocks) != 1 || ed.focusedBlockID != tailID {
			t.Fatalf("step 4: expected hr deleted and tail %q focused; len=%d focus=%q", tailID, len(ed.doc.Blocks), ed.focusedBlockID)
		}

		// 3x Cmd+Z restores all 3 deleted blocks!
		for i := 0; i < 3; i++ {
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Frame()
		}
		if len(ed.doc.Blocks) != 4 || ed.doc.Blocks[0].ID != hrID || ed.doc.Blocks[1].ID != mathID || ed.doc.Blocks[2].ID != imgID {
			t.Fatalf("expected 3x Cmd+Z to restore [hr, math, img, tail], got %+v", ed.doc.Blocks)
		}

		// Test Cmd+D and Cmd+Shift+Up/Down on rich paragraph block!
		ed.focusBlockWithCaret(ed.doc.Blocks[3], false)
		tt.Frame()
		tt.Type("Line X")
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyD)
		tt.Frame()
		if len(ed.doc.Blocks) != 5 || ed.doc.Blocks[4].PlainText() != "Line X" {
			t.Fatalf("expected Cmd+D on paragraph to duplicate 'Line X', got len=%d", len(ed.doc.Blocks))
		}
		dupID := ed.doc.Blocks[4].ID
		tt.Key(ui.Cmd|ui.Shift, ui.KeyUp)
		tt.Frame()
		if ed.doc.Blocks[3].ID != dupID {
			t.Fatalf("expected Cmd+Shift+Up on paragraph to move it to index 3")
		}
		tt.Key(ui.Cmd|ui.Shift, ui.KeyDown)
		tt.Frame()
		if ed.doc.Blocks[4].ID != dupID {
			t.Fatalf("expected Cmd+Shift+Down on paragraph to move it back to index 4")
		}
	})
}
