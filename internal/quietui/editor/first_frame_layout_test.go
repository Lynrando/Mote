package editor

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func rgbaDiffRatio(a, b *image.RGBA) float64 {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return 1.0
	}
	diff := 0
	total := a.Bounds().Dx() * a.Bounds().Dy()
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
			diff++
		}
	}
	return float64(diff) / float64(total)
}

// TestBlockEditorFirstFrameMultiLineBlocksSettleWithoutOverlap guards against the Frame 1
// overlapping-text stutter where richtext.Document.ContentHeight() returned (0, false) before
// first paint, falling back to single-line height without scheduling a post-measure settle frame.
func TestBlockEditorFirstFrameMultiLineBlocksSettleWithoutOverlap(t *testing.T) {
	md := `# Long Multi-Line Heading That Wraps Cleanly Across Multiple Lines Inside Standard Page Width

> Authoritative design specification blockquote with inline code ` + "`internal/quietui/editor`" + ` and enough words to wrap onto at least two or three visual lines without overlapping the heading above it.

这是一个包含中英文混排和 ` + "`estimateRichBlockFirstFrameHeight`" + ` 行内代码的长段落，用于验证多行排版在首帧渲染和自动 settle 后完全一致且不会发生文字重叠。

- **Window & Backdrop**: Calm low-saturation misty ambient backdrop with translucent native vibrancy when available across both light and dark surfaces.
- **Floating Chrome**: Pill-shaped glass capsules (` + "`Toolbar`" + `, ` + "`Topbar`" + ` controls, ` + "`Batch Bar`" + `) with crisp concentric inner buttons and zero layout jump.
`
	docJSON := tiptap.MarkdownToDocBytes(md)
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("first-frame-test", docJSON)

	frameCount := 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		frameCount++
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:      "first-frame-test",
			InitialJSON: docJSON,
			PageWidth:   "standard",
			PaperWidth:  680,
		})
	}, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	settledFrames := frameCount
	if settledFrames < 2 || settledFrames > 4 {
		t.Fatalf("expected BlockEditor initial settle in 2..4 frames (no stall and no infinite loop), got %d", settledFrames)
	}
	imgAfterSettle := tt.Image()

	tt.Frame()
	if frameCount != settledFrames+1 {
		t.Fatalf("expected no extra invalidation cascade after initial settle: before=%d after=%d", settledFrames, frameCount)
	}
	imgNext := tt.Image()
	if diff := rgbaDiffRatio(imgAfterSettle, imgNext); diff != 0 {
		t.Fatalf("expected zero visual drift between settled initial frame and next frame, got pixel diff %.4f", diff)
	}
}

// TestBlockEditorImageLoadingPlaceholderPreservesAspectRatio ensures async image decode placeholders
// reserve the exact scaled image dimensions when width/height attrs exist so decoding causes zero layout shift.
func TestBlockEditorImageLoadingPlaceholderPreservesAspectRatio(t *testing.T) {
	doc := NewEmptyDocumentAST()
	imgBlk := &BlockNode{
		ID:   "img-placeholder-1",
		Type: "moteImage",
		Attrs: map[string]any{
			"sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"width":  1200,
			"height": 600,
		},
	}
	doc.Blocks = []*BlockNode{
		NewParagraphBlock("Before image"),
		imgBlk,
		NewParagraphBlock("After image"),
	}
	docJSON := EncodeDocument(doc)

	bmpReady := false
	var readyBmp *ui.Bitmap
	ed := New(contracts.BlockEditorDeps{
		GetBlobBitmap: func(_ string, _ int) *ui.Bitmap {
			if bmpReady {
				return readyBmp
			}
			return nil
		},
	})
	ed.SetDocument("img-cls-test", docJSON)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:      "img-cls-test",
			InitialJSON: docJSON,
			PageWidth:   "standard",
			PaperWidth:  680,
			Footer: func(c *ui.Context) {
				ui.Text(c, "footer-cls-sentinel")
			},
		})
	}, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// While loading, placeholder must reserve scaled 632x316 (PaperWidth 680 - 48 = 632; 1200x600 -> 632x316),
	// NOT collapse to the 120pt fallback height.
	afterLoading, ok := tt.Find("footer-cls-sentinel")
	if !ok {
		t.Fatalf("expected footer sentinel visible, texts=%v", tt.Texts())
	}
	if afterLoading.Y < 420 {
		t.Fatalf("expected loading placeholder to reserve ~316pt height (footer sentinel Y >= 420), got Y=%.1f", afterLoading.Y)
	}

	// Once decoded bitmap arrives, footer sentinel stays at the exact same vertical position (0px shift).
	rgba := image.NewRGBA(image.Rect(0, 0, 1200, 600))
	readyBmp = ui.NewBitmap(rgba)
	bmpReady = true
	tt.Frame()
	tt.Frame()

	afterLoaded, ok := tt.Find("footer-cls-sentinel")
	if !ok {
		t.Fatalf("expected footer sentinel visible after load")
	}
	dy := afterLoaded.Y - afterLoading.Y
	if dy < 0 {
		dy = -dy
	}
	if dy > 1.0 {
		t.Fatalf("expected zero vertical layout shift when async image finishes decoding: loading Y=%.1f loaded Y=%.1f (dy=%.1f)",
			afterLoading.Y, afterLoaded.Y, dy)
	}
}
