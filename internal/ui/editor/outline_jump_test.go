package editor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func makeOutlineLongMixedDoc(sections int) []byte {
	var sb strings.Builder
	for s := 0; s < sections; s++ {
		fmt.Fprintf(&sb, "## 第 %d 章 架构与实施方案 (Section %d)\n\n", s+1, s+1)
		for p := 0; p < 3; p++ {
			fmt.Fprintf(&sb, "第 %d-%d 段包含中英文混排说明与 `serviceAccountIdentifier_%d`、`workflowExecutionPipeline_%d` 等字段，用于验证点击 Outline 大纲标题跳转时的虚拟化定位、重型嵌入保护与平滑到达动画。\n\n", s+1, p+1, s, p)
		}
		fmt.Fprintf(&sb, "```go\npackage section%d\n\nfunc ProcessPipeline%d(items []string) int {\n\ttotal := 0\n\tfor idx, item := range items {\n\t\tif len(item) > idx {\n\t\t\ttotal += len(item)\n\t\t}\n\t}\n\treturn total\n}\n```\n\n", s+1, s+1)
		fmt.Fprintf(&sb, "| 字段 | 类型 | 说明 |\n| --- | --- | --- |\n| id_%d | string | 业务主键 |\n| status_%d | enum | 当前状态 |\n| owner_%d | string | 负责人 |\n\n", s, s, s)
	}
	raw := tiptap.MarkdownToDocBytes(sb.String())
	doc := DecodeDocument(raw)
	var out []*BlockNode
	htmlIdx := 0
	for i, b := range doc.Blocks {
		out = append(out, b)
		if i > 0 && i%22 == 0 {
			htmlIdx++
			out = append(out, NewHTMLBlock(fmt.Sprintf(`<div style="padding:16px"><h3>Architecture Diagram %d</h3><p>Metric %d</p></div>`, htmlIdx, htmlIdx*100)))
		}
	}
	return EncodeDocument(&DocumentAST{Blocks: out})
}

func TestOutlineJumpLongAndShortLandsAccuratelyWithoutIntermediateThrash(t *testing.T) {
	docJSON := makeOutlineLongMixedDoc(30) // ~188 blocks + 8 htmlBlocks
	liveHTMLSlots := map[string]int{}
	snapshotOnlyHTMLCalls := 0
	var inv func()

	ed := New(contracts.BlockEditorDeps{
		Invalidate: func() {
			if inv != nil {
				inv()
			}
		},
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			if contracts.IsHTMLBlockSnapshotOnly(c, slotKey) {
				snapshotOnlyHTMLCalls++
			} else {
				liveHTMLSlots[slotKey]++
			}
			contracts.ReportHTMLBlockHeight(c, slotKey, 260)
			ui.Box(c.Key("wv-" + slotKey)).FillWidth().Height(260)
			return true
		},
	})
	ed.SetDocument("outline-jump-regression", docJSON)

	props := contracts.BlockEditorProps{
		NoteID:     "outline-jump-regression",
		PageWidth:  "standard",
		PaperWidth: 680,
		ShowTOC:    true,
	}
	start := time.Date(2026, 12, 14, 12, 20, 0, 0, time.UTC)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		inv = c.Services().Invalidate
		ed.Render(c, props)
	}, 1280, 800, ui.TesterOptions{
		Now:         start,
		Preferences: ui.Preferences{ReduceMotion: false},
	})

	for i := 0; i < 10; i++ {
		tt.Advance(16 * time.Millisecond)
	}

	refs := ed.cachedDocHeadingRefs()
	if len(refs) != 30 {
		t.Fatalf("expected 30 headings, got %d", len(refs))
	}

	assertHeadingJump := func(label string, targetIdx int, maxNewCodeStates int, maxUniqueLiveHTML int) {
		t.Helper()
		target := refs[targetIdx]
		clear(liveHTMLSlots)
		snapshotOnlyHTMLCalls = 0
		codeBefore := len(ed.codeStates)

		ed.scrollToHeadingRef(target, props)

		var sawScrolling bool
		var activeHeadingStrobed bool
		for f := 0; f < 30; f++ {
			tt.Advance(16 * time.Millisecond)
			if ed.scroll.Scrolling() {
				sawScrolling = true
			}
			if ed.programmaticScrollActive && ed.activeHeadingBlockID != target.BlockID {
				activeHeadingStrobed = true
			}
		}

		if !sawScrolling {
			t.Errorf("[%s] expected smooth ScrollTo glide (e.scroll.Scrolling()==true) during jump", label)
		}
		if activeHeadingStrobed {
			t.Errorf("[%s] activeHeadingBlockID strobed away from target during programmatic scroll", label)
		}
		if ed.programmaticScrollActive {
			t.Errorf("[%s] expected programmaticScrollActive=false once jump settled", label)
		}
		if ed.activeHeadingBlockID != target.BlockID {
			t.Errorf("[%s] expected activeHeadingBlockID to remain latched on target %q after landing, got %q", label, target.BlockID, ed.activeHeadingBlockID)
		}

		// Verify heading landed inside the visible viewport [0..800] near center.
		headingY, ok := ed.headingContentY[target.BlockID]
		if !ok {
			if r, hasSel := ed.selectableRects[target.BlockID]; hasSel && (r.W > 0 || r.H > 0) {
				headingY = r.Y
				ok = true
			}
		}
		if !ok {
			t.Fatalf("[%s] target heading %q was never rendered/measured after jump (scrollY=%.1f)", label, target.Item.Text, ed.scroll.Y)
		}
		screenY := headingY - ed.scroll.Y
		if screenY < 60 || screenY > 740 {
			t.Errorf("[%s] target heading %q missed visible viewport: screenY=%.1f (scrollY=%.1f, headingY=%.1f)",
				label, target.Item.Text, screenY, ed.scroll.Y, headingY)
		}

		newCode := len(ed.codeStates) - codeBefore
		if maxNewCodeStates >= 0 && newCode > maxNewCodeStates {
			t.Errorf("[%s] mounted too many intermediate codeBlocks: +%d (max %d)", label, newCode, maxNewCodeStates)
		}
		if len(liveHTMLSlots) > maxUniqueLiveHTML {
			t.Errorf("[%s] mounted too many live HTML WebViews during jump: %d (max %d)", label, len(liveHTMLSlots), maxUniqueLiveHTML)
		}
	}

	// 1. Cold far-down jump from Heading #1 to Heading #25 (~15,000px):
	// must skip intermediate sections (no 17 intermediate code blocks or 3 intermediate HTML blocks)
	// and land accurately on Heading #25.
	assertHeadingJump("cold_far_down_h25", 24, 6, 1)

	// 2. Far-up jump from Heading #25 back to Heading #3 (~13,000px up):
	// must never be killed halfway by commitScrollAnchor and must land accurately on Heading #3.
	assertHeadingJump("far_up_h3", 2, 6, 1)

	// 3. Mid-down jump to Heading #16:
	assertHeadingJump("mid_down_h16", 15, 6, 2)

	// 4. Short-down jump to nearby Heading #18 (~1 viewport away):
	assertHeadingJump("short_down_h18", 17, 6, 2)
}

func TestOutlineJumpDuringGlideDefersNewLiveHeavyEmbeds(t *testing.T) {
	// Non-virtualized doc (30 blocks) with an unmounted htmlBlock positioned halfway down,
	// verifying that a short smooth scroll glide does not spawn a brand-new live WKWebView
	// mid-flight (snapshot-only / deferred until glide settles).
	var blocks []*BlockNode
	blocks = append(blocks, NewHeadingBlock(1, "Top Section"))
	for i := 0; i < 12; i++ {
		blocks = append(blocks, NewParagraphBlock(fmt.Sprintf("Intro line %d with enough text to occupy vertical height cleanly.", i)))
	}
	htmlBlk := NewHTMLBlock(`<div><h3>Mid Chart</h3><p>Payload</p></div>`)
	blocks = append(blocks, htmlBlk)
	for i := 0; i < 14; i++ {
		blocks = append(blocks, NewParagraphBlock(fmt.Sprintf("Lower line %d with enough text to push target heading below fold.", i)))
	}
	targetHeading := NewHeadingBlock(2, "Destination Heading")
	blocks = append(blocks, targetHeading)
	for i := 0; i < 10; i++ {
		blocks = append(blocks, NewParagraphBlock(fmt.Sprintf("Tail line %d.", i)))
	}
	docJSON := EncodeDocument(&DocumentAST{Blocks: blocks})

	var inv func()
	liveMountDuringScroll := 0
	liveMountAtRest := 0
	var ed *BlockEditor
	ed = New(contracts.BlockEditorDeps{
		Invalidate: func() {
			if inv != nil {
				inv()
			}
		},
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			if !contracts.IsHTMLBlockSnapshotOnly(c, slotKey) {
				if ed.programmaticScrollActive {
					liveMountDuringScroll++
				} else {
					liveMountAtRest++
				}
			}
			contracts.ReportHTMLBlockHeight(c, slotKey, 260)
			ui.Box(c.Key("wv-" + slotKey)).FillWidth().Height(260)
			return true
		},
	})
	ed.SetDocument("outline-defer-html", docJSON)

	props := contracts.BlockEditorProps{
		NoteID:     "outline-defer-html",
		PageWidth:  "standard",
		PaperWidth: 680,
		ShowTOC:    true,
	}
	start := time.Date(2026, 12, 14, 12, 20, 0, 0, time.UTC)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		inv = c.Services().Invalidate
		ed.Render(c, props)
	}, 1280, 600, ui.TesterOptions{
		Now:         start,
		Preferences: ui.Preferences{ReduceMotion: false},
	})

	for i := 0; i < 10; i++ {
		tt.Advance(16 * time.Millisecond)
	}
	ed.ScrollToHeading("Destination Heading")
	for i := 0; i < 30; i++ {
		tt.Advance(16 * time.Millisecond)
	}

	if liveMountDuringScroll > 0 {
		t.Fatalf("expected 0 live native HTML WebView mounts during programmatic scroll glide, got %d", liveMountDuringScroll)
	}
	if ed.programmaticScrollActive {
		t.Fatalf("expected programmaticScrollActive=false once glide finished")
	}
	refs := ed.cachedDocHeadingRefs()
	if len(refs) < 2 {
		t.Fatalf("expected 2 headings, got %d", len(refs))
	}
	targetID := refs[1].BlockID
	headingY, ok := ed.headingContentY[targetID]
	if !ok {
		if r, hasSel := ed.selectableRects[targetID]; hasSel && (r.W > 0 || r.H > 0) {
			headingY = r.Y
			ok = true
		}
	}
	if !ok {
		t.Fatalf("expected destination heading measured (scrollY=%.1f)", ed.scroll.Y)
	}
	screenY := headingY - ed.scroll.Y
	if screenY < 40 || screenY > 560 {
		t.Fatalf("expected destination heading visible in 600pt viewport, got screenY=%.1f (scrollY=%.1f)", screenY, ed.scroll.Y)
	}
}
