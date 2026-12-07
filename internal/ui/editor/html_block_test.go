package editor

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

const sampleAgentDashboardHTML = `<style>
.kpis { display: grid; grid-template-columns: repeat(3, 1fr); gap: 12px; }
</style>
<section>
  <h3>Q4 Growth Snapshot</h3>
  <table>
    <thead><tr><th>Metric</th><th>Current</th><th>Delta</th></tr></thead>
    <tbody>
      <tr><td>Active Teams</td><td>14,280</td><td>+18.4%</td></tr>
      <tr><td>Net Retention</td><td>121.5%</td><td>+3.2pp</td></tr>
      <tr><td>Latency p95</td><td>38ms</td><td>-11ms</td></tr>
    </tbody>
  </table>
</section>
<script>window.__ignored_js_symbol = "secret_not_searchable";</script>`

func TestHTMLBlockPurePreviewUXMenuCommentsAndKeyboard(t *testing.T) {
	theme.SetDark(false)
	t.Cleanup(func() { theme.SetDark(false) })

	var deletedLabel string
	var undoFn func()
	ed := New(contracts.BlockEditorDeps{
		OnBlockDeleted: func(label string, undo func()) {
			deletedLabel = label
			undoFn = undo
		},
	})

	htmlBlk := NewHTMLBlock(sampleAgentDashboardHTML)
	paraAfter := NewParagraphBlock("")
	colList := NewColumnList(2)
	colList.Children[0].Children = []*BlockNode{NewParagraphBlock("Narrative summary alongside embedded HTML widget.")}
	colList.Children[1].Children = []*BlockNode{NewHTMLBlock(`<div><h4>Region Status</h4><p>All 6 regions healthy (99.98% uptime)</p></div>`)}

	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewHeadingBlock(1, "Agent Collaboration Brief"),
			NewParagraphBlock("Below is a rendered HTML block updated directly by an agent."),
			htmlBlk,
			paraAfter,
			colList,
		},
	}
	ed.SetDocument("note_html_ux", EncodeDocument(doc))
	htmlBlk = ed.doc.Blocks[2]
	paraAfter = ed.doc.Blocks[3]

	now := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC).UnixMilli()
	threads := []model.CommentThread{
		{
			ID:        "th_html_block",
			NoteID:    "note_html_ux",
			Scope:     "block",
			BlockID:   htmlBlk.ID,
			CreatedAt: now - 15*60*1000,
			UpdatedAt: now - 10*60*1000,
			Messages: []model.CommentMessage{
				{
					ID:        "msg_html_1",
					ThreadID:  "th_html_block",
					Author:    "You",
					Body:      "Can you add a 4th row for EU latency?",
					CreatedAt: now - 15*60*1000,
				},
			},
		},
	}

	props := contracts.BlockEditorProps{
		NoteID:                "note_html_ux",
		PaperWidth:            contracts.WidthStandard,
		CommentThreads:        threads,
		ActiveCommentThreadID: "th_html_block",
	}

	// 1. Verify FindMatchesInDocument searches visible text in htmlBlock and excludes <script>/<style>.
	matches, err := FindMatchesInDocument(ed.doc, "Active Teams", false, false)
	if err != nil || len(matches) != 1 || matches[0].BlockID != htmlBlk.ID {
		t.Fatalf("expected 1 find match in htmlBlock (%s), got err=%v matches=%+v", htmlBlk.ID, err, matches)
	}
	scriptMatches, err := FindMatchesInDocument(ed.doc, "secret_not_searchable", false, false)
	if err != nil || len(scriptMatches) != 0 {
		t.Fatalf("expected 0 matches for script internals, got err=%v matches=%+v", err, scriptMatches)
	}

	// 2. Render in 1280x820 Light mode at 2x Retina and assert zero code/edit/split chrome + 0pt selection jitter.
	darkMode := false
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(darkMode, func() {
			design.ApplyThemeScrollbar(c)
			c.Root().Background(theme.BgBody())
			ed.Render(c, props)
		})
	}, 1280, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.SetScale(2.0)
	tt.Frame()
	tt.Frame()

	// Ensure NO code/split/preview/edit buttons exist anywhere for htmlBlock.
	for _, n := range tt.AccessAll() {
		lbl := strings.TrimSpace(n.Name)
		switch lbl {
		case "Code", "Split", "Edit HTML", "Preview":
			t.Fatalf("pure-preview htmlBlock must not expose developer mode button %q", lbl)
		}
	}

	beforeNode, okBefore := tt.Access("Q4 Growth Snapshot")
	if !okBefore || beforeNode.Bounds.H <= 0 {
		t.Fatalf("expected rendered Q4 Growth Snapshot text inside htmlBlock; texts=%v", tt.Texts())
	}

	// Verify both Light and Dark frames render cleanly.
	if img := tt.Image(); img == nil {
		t.Fatal("expected non-nil light render")
	}
	darkMode = true
	tt.Frame()
	if img := tt.Image(); img == nil {
		t.Fatal("expected non-nil dark render")
	}
	darkMode = false
	tt.Frame()

	// Select htmlBlock and assert 0pt vertical/horizontal reflow.
	ed.selectBlock(htmlBlk.ID)
	tt.Frame()
	afterNode, _ := tt.Access("Q4 Growth Snapshot")
	if math.Abs(float64(afterNode.Bounds.Y-beforeNode.Bounds.Y)) > 0.5 || math.Abs(float64(afterNode.Bounds.H-beforeNode.Bounds.H)) > 0.5 {
		t.Fatalf("expected 0pt layout jitter on htmlBlock selection: before=%+v after=%+v", beforeNode.Bounds, afterNode.Bounds)
	}

	// 3. Verify ⋮⋮ block action menu omits "Turn into" and keeps Comment / Delete.
	ed.blockMenuID = htmlBlk.ID
	ed.blockMenuAnchorRect = ui.Rect{X: 160, Y: beforeNode.Bounds.Y, W: 24, H: 24}
	tt.Frame()
	var sawTurnInto, sawComment, sawDelete bool
	for _, n := range tt.AccessAll() {
		switch strings.TrimSpace(n.Name) {
		case "Turn into":
			sawTurnInto = true
		case "Comment":
			sawComment = true
		case "Delete":
			sawDelete = true
		}
	}
	if sawTurnInto {
		t.Fatal("expected htmlBlock ⋮⋮ menu to omit 'Turn into' for pure-preview UX")
	}
	if !sawComment || !sawDelete {
		t.Fatalf("expected htmlBlock ⋮⋮ menu to include Comment (%v) and Delete (%v)", sawComment, sawDelete)
	}
	ed.blockMenuID = ""
	tt.Frame()

	// 4. Verify two-step Backspace from following paragraph selects htmlBlock -> deletes with Undo restoring it.
	ed.selectedBlockID = ""
	ed.focusedBlockID = paraAfter.ID
	ed.handleBackspaceAtStart(paraAfter, props)
	if ed.selectedBlockID != htmlBlk.ID {
		t.Fatalf("expected 1st Backspace from following paragraph to select htmlBlock %q, got %q", htmlBlk.ID, ed.selectedBlockID)
	}
	ed.deleteSelectedBlock(props)
	if deletedLabel != "HTML block" || undoFn == nil {
		t.Fatalf("expected OnBlockDeleted('HTML block', undo), got label=%q undo=%v", deletedLabel, undoFn != nil)
	}
	if _, stillThere := ed.doc.FindBlock(htmlBlk.ID); stillThere {
		t.Fatal("expected htmlBlock deleted after 2nd Backspace")
	}
	undoFn()
	if _, restored := ed.doc.FindBlock(htmlBlk.ID); !restored {
		t.Fatal("expected Undo to restore deleted htmlBlock")
	}
}

func TestHTMLBlockRetinaVisualArtifacts(t *testing.T) {
	artifactDir := "/Users/shaw/.gemini/antigravity/brain/ffa77b36-ec8a-454a-aadf-bc653a68f350"
	if _, err := os.Stat(artifactDir); err != nil {
		return
	}

	ed := New(contracts.BlockEditorDeps{})
	htmlBlk := NewHTMLBlock(sampleAgentDashboardHTML)
	colList := NewColumnList(2)
	colList.Children[0].Children = []*BlockNode{
		NewHeadingBlock(3, "Human Context"),
		NewParagraphBlock("Comment directly on any rendered HTML block so your agent can iterate without exposing source code."),
	}
	colList.Children[1].Children = []*BlockNode{
		NewHTMLBlock(`<div><h4>Live Latency</h4><p>US-West: 34ms · EU-Central: 41ms · AP-East: 49ms</p></div>`),
	}
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewHeadingBlock(1, "Q4 Architecture & Metrics"),
			NewParagraphBlock("Agent-generated visual blocks render inline alongside Markdown prose with zero developer chrome."),
			htmlBlk,
			colList,
		},
	}
	ed.SetDocument("note_html_visual", EncodeDocument(doc))
	htmlBlk = ed.doc.Blocks[2]

	now := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC).UnixMilli()
	props := contracts.BlockEditorProps{
		NoteID:                "note_html_visual",
		PaperWidth:            contracts.WidthStandard,
		ActiveCommentThreadID: "th_vis_1",
		CommentThreads: []model.CommentThread{
			{
				ID:        "th_vis_1",
				NoteID:    "note_html_visual",
				Scope:     "block",
				BlockID:   htmlBlk.ID,
				CreatedAt: now - 12*60*1000,
				UpdatedAt: now - 5*60*1000,
				Messages: []model.CommentMessage{
					{
						ID:        "m_vis_1",
						ThreadID:  "th_vis_1",
						Author:    "You",
						Body:      "Add EU-Central row and highlight p95 under 40ms.",
						CreatedAt: now - 12*60*1000,
					},
				},
			},
		},
	}

	for _, tc := range []struct {
		dark bool
		file string
	}{
		{false, "html_block_editor_light.png"},
		{true, "html_block_editor_dark.png"},
	} {
		darkFlag := tc.dark
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(darkFlag, func() {
				design.ApplyThemeScrollbar(c)
				c.Root().Background(theme.BgBody())
				ed.Render(c, props)
			})
		}, 1280, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil render for %s", tc.file)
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

func TestHTMLBlockPreservesSmallerInnerCornerBorders(t *testing.T) {
	prevSurface := theme.Surface()
	theme.SetSurface(theme.SurfaceGlass) // SurfaceRadiusCard() == 16pt
	defer theme.SetSurface(prevSurface)
	htmlBlk := NewHTMLBlock(`<div style="border:1px solid #2563eb;border-radius:8px">Card</div>`)
	rawJSON := EncodeDocument(&DocumentAST{Blocks: []*BlockNode{htmlBlk}})

	var innerBounds ui.Rect
	ed := New(contracts.BlockEditorDeps{
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			card := ui.Box(c).Key("mock-wv-card-" + slotKey).
				FillWidth().
				Height(120).
				Background(ui.Hex("#ffffff")).
				Radius(8).
				Border(1.5, ui.Hex("#2563eb"))
			innerBounds = card.Bounds()
			return true
		},
	})
	ed.SetDocument("note_html_corner", rawJSON)

	props := contracts.BlockEditorProps{
		NoteID:     "note_html_corner",
		PaperWidth: contracts.WidthStandard,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			c.Root().Background(ui.Hex("#f6f7fb"))
			ed.Render(c, props)
		})
	}, 900, 300, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.SetScale(2.0)
	tt.Frame()
	tt.Frame()

	img := tt.Image()
	if img == nil || innerBounds.W <= 0 || innerBounds.H <= 0 {
		t.Fatalf("expected non-empty rendered image and card bounds, got bounds=%+v", innerBounds)
	}

	// For a radius-8pt card at 2x scale (16px radius), the corner arc crosses the diagonal at
	// d = r * (1 - sqrt(2)/2) ≈ 4.7px from the corner (whereas a 15pt/30px clip would chop up to 8.8px).
	const scale = 2.0
	hasBlueNear := func(cx, cy int) bool {
		for dy := -2; dy <= 2; dy++ {
			for dx := -2; dx <= 2; dx++ {
				r, g, b, _ := img.At(cx+dx, cy+dy).RGBA()
				// Strong blue channel relative to red indicates intact #2563eb border stroke.
				if int(b>>8)-int(r>>8) > 60 && int(g>>8) < 220 {
					return true
				}
			}
		}
		return false
	}

	left := int(math.Round(float64(innerBounds.X * scale)))
	right := int(math.Round(float64((innerBounds.X + innerBounds.W) * scale))) - 1
	top := int(math.Round(float64(innerBounds.Y * scale)))
	bottom := int(math.Round(float64((innerBounds.Y + innerBounds.H) * scale))) - 1
	const diagOff = 5 // ~4.7px diagonal intersection for 8pt radius at 2x scale

	corners := []struct {
		name string
		x, y int
	}{
		{"top-left", left + diagOff, top + diagOff},
		{"top-right", right - diagOff, top + diagOff},
		{"bottom-left", left + diagOff, bottom - diagOff},
		{"bottom-right", right - diagOff, bottom - diagOff},
	}
	for _, corner := range corners {
		if !hasBlueNear(corner.x, corner.y) {
			t.Fatalf("htmlBlock clipped %s corner border arc near (%d,%d); bounds=%+v", corner.name, corner.x, corner.y, innerBounds)
		}
	}
}

func TestInlineCodeSelectionShowsThroughTranslucentChip(t *testing.T) {
	// Ensure CodeChip stays translucent in both light and dark modes so underlying text selection
	// (painted before span backgrounds in mygo/ui/richtext) shines through inline code pills.
	theme.WithDark(false, func() {
		if c := theme.CodeChip(); c.A == 0 || c.A >= 64 {
			t.Fatalf("expected translucent light CodeChip alpha in (0,64), got %+v", c)
		}
	})
	theme.WithDark(true, func() {
		if c := theme.CodeChip(); c.A == 0 || c.A >= 64 {
			t.Fatalf("expected translucent dark CodeChip alpha in (0,64), got %+v", c)
		}
	})

	md := "保留 `IsPersonAccount = true` 且继续处理\n\n仅选中代码 `IsPersonAccount = true` 对比"
	raw := tiptap.MarkdownToDocBytes(md)

	for _, tc := range []struct {
		name string
		dark bool
		file string
	}{
		{"light", false, "fix_inline_code_sel_light.png"},
		{"dark", true, "fix_inline_code_sel_dark.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ed := New(contracts.BlockEditorDeps{})
			ed.SetDocument("note_code_sel_"+tc.name, raw)
			blk := ed.doc.Blocks[1]
			st := ed.getOrSyncRichState(blk)
			// Select "IsPersonAccount = true" inside paragraph 2 ("仅选中代码 " = 6 runes).
			st.doc.SetSelection(6, 6+len("IsPersonAccount = true"))
			ed.focusedBlockID = blk.ID
			ed.requestFocusBlockID = blk.ID

			props := contracts.BlockEditorProps{
				NoteID:     "note_code_sel_" + tc.name,
				PaperWidth: contracts.WidthStandard,
			}
			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(tc.dark, func() {
					c.Root().Background(theme.BgBody())
					ed.Render(c, props)
				})
			}, 760, 220, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			tt.SetScale(2.0)
			tt.Frame()
			tt.Frame()
			tt.Frame()

			img := tt.Image()
			if img == nil {
				t.Fatal("expected non-nil rendered image")
			}

			if outDir := strings.TrimSpace(os.Getenv("MOTE_CODE_SEL_VERIFY_DIR")); outDir != "" {
				_ = os.MkdirAll(outDir, 0o755)
				if f, err := os.Create(filepath.Join(outDir, tc.file)); err == nil {
					_ = png.Encode(f, img)
					_ = f.Close()
				}
			}

			// Sample inside the vertical center of the second paragraph's selected inline code band.
			// With translucent CodeChip over blue Selection, there must be many pixels with strong B-R tint
			// right along the mid-glyph height (not only thin strips above/below an opaque gray chip).
			blueMidPixels := 0
			b := img.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				rowBlue := 0
				for x := b.Min.X; x < b.Max.X; x++ {
					px := img.RGBAAt(x, y)
					if int(px.B)-int(px.R) >= 18 {
						rowBlue++
					}
				}
				if rowBlue >= 120 {
					blueMidPixels++
				}
			}
			// At 2x scale, an inline code font line (~15pt * 1.6 = 24pt = 48px) must show blue across
			// most of its vertical height (including through the chip body), not just ~8px top/bottom strips.
			if blueMidPixels < 26 {
				t.Fatalf("%s: expected selection blue visible through inline code pill across >=26 scanlines, got %d", tc.name, blueMidPixels)
			}
		})
	}
}

func makeBenchEditorDoc(htmlCount int) []byte {
	blocks := make([]*BlockNode, 0, 20+htmlCount)
	blocks = append(blocks, NewHeadingBlock(1, "Performance Benchmark Note"))
	for i := 0; i < 19; i++ {
		blocks = append(blocks, NewParagraphBlock("Benchmark paragraph measuring native GPU BlockEditor layout and paint overhead per frame."))
	}
	for i := 0; i < htmlCount; i++ {
		blocks = append(blocks, NewHTMLBlock(sampleAgentDashboardHTML))
	}
	return EncodeDocument(&DocumentAST{Blocks: blocks})
}

func benchmarkEditorRenderHTML(b *testing.B, htmlCount int) {
	ed := New(contracts.BlockEditorDeps{})
	rawJSON := makeBenchEditorDoc(htmlCount)
	ed.SetDocument("bench_note", rawJSON)
	_ = tiptap.ToMarkdown(rawJSON)
	props := contracts.BlockEditorProps{
		NoteID:     "bench_note",
		PaperWidth: contracts.WidthStandard,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1280, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt.Frame()
	}
}

func BenchmarkEditorRenderPlainNote(b *testing.B)   { benchmarkEditorRenderHTML(b, 0) }
func BenchmarkEditorRender1HTMLBlock(b *testing.B)  { benchmarkEditorRenderHTML(b, 1) }
func BenchmarkEditorRender4HTMLBlocks(b *testing.B) { benchmarkEditorRenderHTML(b, 4) }
func BenchmarkEditorRender10HTMLBlocks(b *testing.B) { benchmarkEditorRenderHTML(b, 10) }
