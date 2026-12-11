package editor

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func absScrollDelta(v float32) float32 {
	return float32(math.Abs(float64(v)))
}

func makeScrollAnchorMixedDoc(n int) []byte {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&sb, "## Section %d Heading\n\n", i)
		case 1:
			fmt.Fprintf(&sb, "Short single-line paragraph %d.\n\n", i)
		case 2:
			fmt.Fprintf(&sb, "第 %d 段是一个包含中英文混排和 `inlineCodeIdentifier` 的较长段落，用于在标准页面宽度下自动折行成三行甚至四行，验证首次滚动停止后的布局稳定。\n\n", i)
		case 3:
			fmt.Fprintf(&sb, "```go\nfunc fn%d() {\n\tprintln(%d)\n\tprintln(%d)\n\tprintln(%d)\n\tprintln(%d)\n}\n```\n\n", i, i, i+1, i+2, i+3)
		}
	}
	return tiptap.MarkdownToDocBytes(sb.String())
}

func TestSingleLineFirstFrameEstimateMatchesContentHeight(t *testing.T) {
	var blocks []*BlockNode
	for i := 0; i < 30; i++ {
		if i%2 == 0 {
			blocks = append(blocks, NewParagraphBlock(fmt.Sprintf("Line %d", i)))
		} else {
			blocks = append(blocks, NewParagraphBlock(""))
		}
	}
	docJSON := EncodeDocument(&DocumentAST{Blocks: blocks})
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("single-line-no-extra-h", docJSON)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:     "single-line-no-extra-h",
			PageWidth:  "standard",
			PaperWidth: 680,
		})
	}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	maxYBefore := ed.scroll.MaxY
	b25 := ed.doc.Blocks[25]
	estBefore := ed.richStates[b25.ID].estH

	tt.Scroll(500, 360, 0, 500)
	tt.Frame()
	tt.Frame()

	contentH, ok := ed.richStates[b25.ID].doc.ContentHeight()
	if !ok {
		t.Fatal("expected block 25 ContentHeight populated after scrolling into view")
	}
	if absScrollDelta(estBefore-contentH) > 0.5 {
		t.Fatalf("expected pre-paint first-frame estimate %.2f to match ContentHeight %.2f", estBefore, contentH)
	}
	if absScrollDelta(ed.scroll.MaxY-maxYBefore) > 0.5 {
		t.Fatalf("expected scroll.MaxY stable when scrolling un-painted single-line paragraphs into view: %.2f -> %.2f", maxYBefore, ed.scroll.MaxY)
	}
}

func TestRichBlockSettleRequestedDeferredUntilVisibleClip(t *testing.T) {
	var blocks []*BlockNode
	for i := 0; i < 40; i++ {
		blocks = append(blocks, NewParagraphBlock(fmt.Sprintf("Paragraph row %d", i)))
	}
	docJSON := EncodeDocument(&DocumentAST{Blocks: blocks})
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("defer-settle-clip", docJSON)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:     "defer-settle-clip",
			PageWidth:  "standard",
			PaperWidth: 680,
		})
	}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	// Pick a block inside nearViewport overscan (720..1220) that is still clipped below the 720pt viewport.
	var overscanBlk *BlockNode
	for _, b := range ed.doc.Blocks {
		r := ed.selectableRects[b.ID]
		if r.Y > 820 && r.Y < 1120 {
			overscanBlk = b
			break
		}
	}
	if overscanBlk == nil {
		t.Fatal("expected to locate a block inside the below-fold nearViewport overscan band")
	}
	st := ed.richStates[overscanBlk.ID]
	if st == nil {
		t.Fatalf("expected richState created for overscan block %s", overscanBlk.ID)
	}
	if _, painted := st.doc.ContentHeight(); painted {
		t.Fatalf("expected overscan block %s to remain unpainted below viewport clip", overscanBlk.ID)
	}
	if st.settleRequested {
		t.Fatalf("expected settleRequested to stay false while overscan block %s is outside visible clip", overscanBlk.ID)
	}

	// Scrolling the block into the visible viewport marks settleRequested and populates ContentHeight.
	tt.Scroll(500, 360, 0, 500)
	tt.Frame()
	if !st.settleRequested {
		t.Fatalf("expected settleRequested to flip true once block %s enters visible clip", overscanBlk.ID)
	}
	if _, painted := st.doc.ContentHeight(); !painted {
		t.Fatalf("expected ContentHeight settled once block %s enters visible clip", overscanBlk.ID)
	}
}

func TestColdVirtualizedScrollStopHasNoBounceOrSwallowedBITDelta(t *testing.T) {
	docJSON := makeScrollAnchorMixedDoc(120)
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("cold-virt-anchor", docJSON)

	type frameRec struct {
		seq       uint64
		endSY     float32
		prevBlk59 float32
		prevBlk56 float32
	}
	var recs []frameRec
	var trace bool
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:     "cold-virt-anchor",
			PageWidth:  "standard",
			PaperWidth: 680,
		})
		if trace {
			recs = append(recs, frameRec{
				seq:       ed.frameSeq,
				endSY:     ed.scroll.Y,
				prevBlk59: ed.selectableRects[ed.doc.Blocks[59].ID].Y,
				prevBlk56: ed.selectableRects[ed.doc.Blocks[56].ID].Y,
			})
		}
	}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	// Jump deep into the unmeasured document and verify subsequent displayed frames don't jump.
	trace = true
	tt.Scroll(500, 360, 0, 4200)
	tt.Frame()
	tt.Frame()
	if len(recs) < 2 {
		t.Fatalf("expected >= 2 traced frames after downward jump, got %d", len(recs))
	}
	baseDown59 := recs[1].prevBlk59 - recs[0].endSY
	for i := 2; i < len(recs); i++ {
		got := recs[i].prevBlk59 - recs[i-1].endSY
		if absScrollDelta(got-baseDown59) > 0.5 {
			t.Fatalf("post-DOWN jump on frame %d: blk59 screenY %.2f -> %.2f (delta=%.2f)",
				recs[i-1].seq, baseDown59, got, got-baseDown59)
		}
	}
	settled56BeforeUp := recs[len(recs)-1].prevBlk56 - recs[len(recs)-2].endSY

	// Scroll up by 240pt into unmeasured top blocks (paragraphs + heading): blk56 must land at
	// settled56BeforeUp + 240 immediately on the scroll frame and stay locked on follow-up frames.
	recs = nil
	tt.Scroll(500, 360, 0, -240)
	tt.Frame()
	tt.Frame()
	want56 := settled56BeforeUp + 240
	for i := 1; i < len(recs); i++ {
		got := recs[i].prevBlk56 - recs[i-1].endSY
		if absScrollDelta(got-want56) > 0.5 {
			t.Fatalf("post-UP jump on frame %d: blk56 screenY=%.2f, want %.2f (delta=%.2f, scrollY=%.2f)",
				recs[i-1].seq, got, want56, got-want56, recs[i-1].endSY)
		}
	}
}

func TestAsyncHTMLBlockResizeAnchorsSameFrameBothDirections(t *testing.T) {
	htmlH := float32(140)
	var blocks []*BlockNode
	blocks = append(blocks, NewHTMLBlock(`<div>chart</div>`))
	for i := 0; i < 30; i++ {
		blocks = append(blocks, NewParagraphBlock(fmt.Sprintf("Paragraph %d with steady single-line content.", i)))
	}
	docJSON := EncodeDocument(&DocumentAST{Blocks: blocks})
	var inv func()
	ed := New(contracts.BlockEditorDeps{
		Invalidate: func() {
			if inv != nil {
				inv()
			}
		},
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			contracts.ReportHTMLBlockHeight(c, slotKey, htmlH)
			ui.Box(c).Key("wv-" + slotKey).FillWidth().Height(htmlH)
			return true
		},
	})
	ed.SetDocument("html-same-frame-anchor", docJSON)

	type frameRec struct {
		seq   uint64
		endSY float32
		prevY float32
	}
	var recs []frameRec
	var trace bool
	tt := ui.NewTesterWith(func(c *ui.Context) {
		inv = c.Services().Invalidate
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:     "html-same-frame-anchor",
			PageWidth:  "standard",
			PaperWidth: 680,
		})
		if trace {
			recs = append(recs, frameRec{
				seq:   ed.frameSeq,
				endSY: ed.scroll.Y,
				prevY: ed.selectableRects[ed.doc.Blocks[15].ID].Y,
			})
		}
	}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	assertLocked := func(label string, nextH float32) {
		t.Helper()
		recs = nil
		trace = true
		tt.Frame()
		htmlH = nextH
		inv()
		tt.Frame()
		tt.Frame()
		trace = false
		if len(recs) < 3 {
			t.Fatalf("%s: expected >= 3 traced frames, got %d", label, len(recs))
		}
		base := recs[1].prevY - recs[0].endSY
		for i := 2; i < len(recs); i++ {
			got := recs[i].prevY - recs[i-1].endSY
			if absScrollDelta(got-base) > 0.5 {
				t.Fatalf("%s: frame %d shifted visible block screenY %.2f -> %.2f (delta=%.2f, scrollY=%.2f)",
					label, recs[i-1].seq, base, got, got-base, recs[i-1].endSY)
			}
		}
	}

	// After scrolling DOWN past the htmlBlock (still within top unmount hysteresis band).
	tt.Scroll(500, 360, 0, 360)
	tt.Frame()
	assertLocked("after-DOWN htmlBlock 140->340", 340)

	// After scrolling UP slightly.
	tt.Scroll(500, 360, 0, -40)
	tt.Frame()
	assertLocked("after-UP htmlBlock 340->480", 480)
}

func TestImageAsyncDecodeZeroLayoutShiftAndSameFrameAnchor(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{name: "unscaled_600x300", w: 600, h: 300},
		{name: "scaled_1200x600", w: 1200, h: 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bmp *ui.Bitmap
			blocks := []*BlockNode{
				NewParagraphBlock("Before image"),
				{
					ID:    "img-sized",
					Type:  "moteImage",
					Attrs: map[string]any{"sha256": "deadbeef", "width": tc.w, "height": tc.h},
				},
				NewParagraphBlock("After image"),
			}
			docJSON := EncodeDocument(&DocumentAST{Blocks: blocks})
			ed := New(contracts.BlockEditorDeps{
				GetBlobBitmap: func(string, int) *ui.Bitmap { return bmp },
			})
			ed.SetDocument("img-sized-"+tc.name, docJSON)
			tt := ui.NewTesterWith(func(c *ui.Context) {
				ed.Render(c, contracts.BlockEditorProps{
					NoteID:     "img-sized-" + tc.name,
					PageWidth:  "standard",
					PaperWidth: 680,
				})
			}, 1000, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			tt.Frame()
			tt.Frame()

			afterID := ed.doc.Blocks[2].ID
			loadingY := ed.selectableRects[afterID].Y

			bmp = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, tc.w, tc.h)))
			tt.Frame()
			tt.Frame()

			loadedY := ed.selectableRects[afterID].Y
			if absScrollDelta(loadedY-loadingY) > 0.5 {
				t.Fatalf("expected 0pt shift for %s image with dimensions: loading Y=%.2f loaded Y=%.2f (delta=%.2f)",
					tc.name, loadingY, loadedY, loadedY-loadingY)
			}
		})
	}

	t.Run("unsized_above_viewport_anchors_same_frame", func(t *testing.T) {
		var bmp *ui.Bitmap
		blocks := []*BlockNode{
			{
				ID:    "img-unsized",
				Type:  "moteImage",
				Attrs: map[string]any{"sha256": "cafebabe"},
			},
		}
		for i := 0; i < 30; i++ {
			blocks = append(blocks, NewParagraphBlock(fmt.Sprintf("Line %d below unsized image.", i)))
		}
		docJSON := EncodeDocument(&DocumentAST{Blocks: blocks})
		var inv func()
		ed := New(contracts.BlockEditorDeps{
			Invalidate: func() {
				if inv != nil {
					inv()
				}
			},
			GetBlobBitmap: func(string, int) *ui.Bitmap { return bmp },
		})
		ed.SetDocument("img-unsized", docJSON)

		type frameRec struct {
			seq   uint64
			endSY float32
			prevY float32
		}
		var recs []frameRec
		var trace bool
		tt := ui.NewTesterWith(func(c *ui.Context) {
			inv = c.Services().Invalidate
			ed.Render(c, contracts.BlockEditorProps{
				NoteID:     "img-unsized",
				PageWidth:  "standard",
				PaperWidth: 680,
			})
			if trace {
				recs = append(recs, frameRec{
					seq:   ed.frameSeq,
					endSY: ed.scroll.Y,
					prevY: ed.selectableRects[ed.doc.Blocks[15].ID].Y,
				})
			}
		}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()
		tt.Frame()

		tt.Scroll(500, 360, 0, 360)
		tt.Frame()
		trace = true
		tt.Frame()
		bmp = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 500, 380)))
		inv()
		tt.Frame()
		tt.Frame()
		base := recs[1].prevY - recs[0].endSY
		for i := 2; i < len(recs); i++ {
			got := recs[i].prevY - recs[i-1].endSY
			if absScrollDelta(got-base) > 0.5 {
				t.Fatalf("frame %d shifted visible block screenY %.2f -> %.2f (delta=%.2f)",
					recs[i-1].seq, base, got, got-base)
			}
		}
	})
}

func TestStraddlingContainerGrowthDoesNotShiftScrollY(t *testing.T) {
	listBlk := &BlockNode{
		ID:       "list-0",
		Type:     "bulletList",
		Children: []*BlockNode{{ID: "li-0", Type: "listItem", Children: []*BlockNode{NewParagraphBlock("item")}}},
	}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("straddling-container", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{listBlk}}))
	liveID := ed.doc.Blocks[0].ID
	ed.topBlockHeights = map[string]float32{liveID: 2000}

	ed.scroll.Y = 1000
	ed.updateScrollAnchorTracking()
	// Container spans [18, 2018), straddling scroll.Y=1000: growth could come from below viewport.
	ed.recordTopBlockHeightAt(0, liveID, 18, 2000, 2060)
	ed.commitScrollAnchor()
	if ed.scroll.Y != 1000 {
		t.Fatalf("expected straddling container height change not to shift scroll.Y, got %.2f", ed.scroll.Y)
	}

	// Once scrolled strictly below the container (18 + 2060 = 2078 <= 2200), growth must anchor.
	ed.scroll.Y = 2200
	ed.updateScrollAnchorTracking()
	ed.recordTopBlockHeightAt(0, liveID, 18, 2060, 2120)
	ed.commitScrollAnchor()
	if ed.scroll.Y != 2260 {
		t.Fatalf("expected container strictly above scroll.Y to shift scroll.Y to 2260, got %.2f", ed.scroll.Y)
	}
}
