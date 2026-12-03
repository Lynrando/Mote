package editor

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func buildLargePerfDocument(blockCount int) (*DocumentAST, []model.CommentThread) {
	blocks := make([]*BlockNode, 0, blockCount)
	var threads []model.CommentThread
	now := time.Now().UnixMilli()

	for i := 0; i < blockCount; i++ {
		switch {
		case i%20 == 0:
			blocks = append(blocks, NewHeadingBlock(2, fmt.Sprintf("Section %d — Performance Deep Dive", i/20+1)))
		case i%25 == 5:
			cb := NewCodeBlock("go", fmt.Sprintf("func renderFrame%d(n int) int {\n\tsum := 0\n\tfor i := 0; i < n; i++ {\n\t\tsum += i\n\t}\n\treturn sum\n}", i))
			blocks = append(blocks, cb)
		case i%30 == 10:
			blocks = append(blocks, &BlockNode{
				ID:    fmt.Sprintf("math-%d", i),
				Type:  "blockMath",
				Attrs: map[string]any{"latex": `E = \sum_{i=1}^{n} \frac{x_i^2}{\sigma_i + 1}`},
			})
		case i%35 == 12 && len(threads) < 12:
			thID := fmt.Sprintf("th-perf-%d", len(threads))
			p := NewParagraphBlock("")
			p.Inlines = []InlineNode{
				{Type: "text", Text: "Reviewing inline comment performance on "},
				{
					Type:  "text",
					Text:  fmt.Sprintf("highlighted segment %d", i),
					Marks: []Mark{{Type: "comment", Attrs: map[string]any{"threadId": thID}}},
				},
				{Type: "text", Text: " inside a long document."},
			}
			blocks = append(blocks, p)
			threads = append(threads, model.CommentThread{
				ID:        thID,
				NoteID:    "perf-large-note",
				Scope:     model.CommentScopeInline,
				CreatedAt: now,
				UpdatedAt: now,
				Messages: []model.CommentMessage{{
					ID:        "msg-" + thID,
					ThreadID:  thID,
					Author:    "You",
					Body:      "Check frame latency when scrolling past this thread.",
					CreatedAt: now,
				}},
			})
		default:
			blocks = append(blocks, NewParagraphBlock(fmt.Sprintf("Paragraph %03d: Calm local-first writing with predictable GPU frame times and zero allocation spikes during smooth 120fps scrolling.", i)))
		}
	}
	return &DocumentAST{Blocks: blocks}, threads
}

func BenchmarkEditorLargeNote400BlocksWithComments(b *testing.B) {
	doc, threads := buildLargePerfDocument(400)
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("perf-large-note", EncodeDocument(doc))

	props := contracts.BlockEditorProps{
		NoteID:         "perf-large-note",
		PaperWidth:     740,
		ShowTOC:        true,
		CommentThreads: threads,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt.Frame()
	}
}

func BenchmarkEditorComputeChange200Blocks(b *testing.B) {
	doc, _ := buildLargePerfDocument(200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ComputeEditorChange(doc)
	}
}
