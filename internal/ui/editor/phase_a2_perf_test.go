package editor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestPhaseA2EstimateRichBlockWidthNoDoubleNarrow(t *testing.T) {
	col0 := &BlockNode{ID: "c0", Type: "column", Attrs: map[string]any{"width": 50.0}}
	col1 := &BlockNode{ID: "c1", Type: "column", Attrs: map[string]any{"width": 50.0}}
	cl := &BlockNode{ID: "cl", Type: "columnList", Children: []*BlockNode{col0, col1}}
	ed := New(contracts.BlockEditorDeps{})
	ed.renderingColList = cl
	ed.renderingColIdx = 0
	ed.curPaperInnerW = 310

	if got := ed.estimateRichBlockWidth(richBlockRenderOpts{}); got != 310 {
		t.Fatalf("expected already-narrowed column width 310, got %.1f", got)
	}
	ed.curPaperInnerW = 210
	if got := ed.estimateRichBlockWidth(richBlockRenderOpts{tableCell: true}); got != 210 {
		t.Fatalf("expected already-narrowed table cell width 210, got %.1f", got)
	}
	ed.curPaperInnerW = 0
	if got := ed.estimateRichBlockWidth(richBlockRenderOpts{}); got >= 600 {
		t.Fatalf("expected fallback column narrowing when curPaperInnerW is 0, got %.1f", got)
	}
}

func TestPhaseA2SetDocumentSkipsUnchangedDecodeAndRevertsAfterEdit(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	raw := EncodeDocument(&DocumentAST{Blocks: []*BlockNode{NewParagraphBlock("hello")}})
	props := contracts.BlockEditorProps{NoteID: "n-same", InitialJSON: raw, ExternalVersion: 1}
	ed.SetDocument("n-same", raw)
	origDoc := ed.doc
	origVer := ed.docVersion

	// Matching Render ExternalVersion reload must not decode again.
	props.ExternalJSON = raw
	tt := ui.NewTesterWith(func(c *ui.Context) { ed.Render(c, props) }, 800, 500, ui.TesterOptions{})
	tt.Frame()
	if ed.doc != origDoc || ed.docVersion != origVer || ed.lastExternalVer != 1 {
		t.Fatalf("expected unchanged SetDocument to reuse AST (sameDoc=%v ver=%d/%d extVer=%d)",
			ed.doc == origDoc, ed.docVersion, origVer, ed.lastExternalVer)
	}

	// After a local edit (even once encoded via OnChange so dirtySinceEncode==false), reverting to raw must decode.
	props.OnChange = func(contracts.EditorChange) {}
	props.EmitJSONOnly = true
	ed.mutateStructural(props, func() bool {
		ed.doc.Blocks[0].Inlines = []InlineNode{{Type: "text", Text: "edited"}}
		return true
	})
	ed.SetDocument("n-same", raw)
	if got := ed.doc.Blocks[0].PlainText(); got != "hello" {
		t.Fatalf("expected revert SetDocument to reload original text, got %q", got)
	}
}

func TestPhaseA2EncodeDocumentWithCapMatchesEncodeDocument(t *testing.T) {
	doc := &DocumentAST{Blocks: []*BlockNode{
		NewParagraphBlock(strings.Repeat("alpha ", 64)),
		NewCodeBlock("go", "fmt.Println(1)\nfmt.Println(2)\n"),
	}}
	want := EncodeDocument(doc)
	got := EncodeDocumentWithCap(doc, 4096)
	if !bytes.Equal(got, want) {
		t.Fatalf("EncodeDocumentWithCap mismatch: got %q, want %q", got, want)
	}
	if cap(got) < 4096 {
		t.Fatalf("expected buffer capacity >= 4096, got %d", cap(got))
	}
}

func TestPhaseA2CommentIndexVersionFastPathAndOpenSuppressionOnHit(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	p := NewParagraphBlock("")
	p.ID = "b-1"
	p.Inlines = []InlineNode{{Type: "text", Text: "hello", Marks: []Mark{
		{Type: "comment", Attrs: map[string]any{"threadId": "th-open"}},
		{Type: "comment", Attrs: map[string]any{"threadId": "th-resolved"}},
	}}}
	ed.doc = &DocumentAST{Blocks: []*BlockNode{p}}
	threads := []model.CommentThread{
		{ID: "th-open", Scope: model.CommentScopeInline, QuoteText: "v1"},
		{ID: "th-resolved", Scope: model.CommentScopeInline, QuoteText: "done", Resolved: true},
	}
	openMap := map[string]bool{"th-open": true, "th-resolved": true}
	props := contracts.BlockEditorProps{
		NoteID:                "n-cmt",
		CommentThreads:        threads,
		CommentThreadsVersion: 7,
		OpenCommentThreads:    openMap,
	}

	ed.prepareFrameCommentIndex(props)
	if !ed.frameOpenCommentSet["th-open"] || ed.frameOpenCommentSet["th-resolved"] {
		t.Fatalf("expected resolved thread filtered on miss, got %+v", ed.frameOpenCommentSet)
	}

	// Mutate thread body in place with the same CommentThreadsVersion: fast path must hit without re-digesting,
	// and cached filtered open map must continue suppressing th-resolved.
	threads[0].QuoteText = "mutated-without-version-bump"
	ed.prepareFrameCommentIndex(props)
	if !ed.frameOpenCommentSet["th-open"] || ed.frameOpenCommentSet["th-resolved"] {
		t.Fatalf("expected resolved thread to stay filtered on cache hit, got %+v", ed.frameOpenCommentSet)
	}
	if len(ed.frameVisibleThreads) != 1 || ed.frameVisibleThreads[0].QuoteText != "v1" {
		t.Fatalf("expected CommentThreadsVersion fast path to skip body re-digest, got %+v", ed.frameVisibleThreads)
	}

	// Advancing CommentThreadsVersion must rebuild.
	props.CommentThreadsVersion = 8
	ed.prepareFrameCommentIndex(props)
	if len(ed.frameVisibleThreads) != 1 || ed.frameVisibleThreads[0].QuoteText != "mutated-without-version-bump" {
		t.Fatalf("expected refresh after CommentThreadsVersion bump, got %+v", ed.frameVisibleThreads)
	}
}

func TestPhaseA2DocBlockOrderCachedAcrossInlineTyping(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	props := contracts.BlockEditorProps{NoteID: "n-ord"}
	ed.SetDocument("n-ord", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{
		NewHeadingBlock(1, "Title"),
		NewParagraphBlock("Body"),
	}}))
	ord1 := ed.documentBlockOrder()
	ver1 := ed.docBlockOrderVer
	p := ed.doc.Blocks[1]
	p.Inlines = []InlineNode{{Type: "text", Text: "Body updated"}}
	ed.emitInlineTypingChange(p, false, props)
	ord2 := ed.documentBlockOrder()
	if ed.docBlockOrderVer != ver1 || ord2[p.ID] != ord1[p.ID] {
		t.Fatalf("expected docBlockOrder to remain cached across inline typing (ver %d -> %d)", ver1, ed.docBlockOrderVer)
	}
	ed.emitChange(props)
	ed.documentBlockOrder()
	if ed.docBlockOrderVer == ver1 {
		t.Fatal("expected docBlockOrder version to advance after structural emitChange")
	}
}

func TestPhaseA2InlineShortcutZeroAllocFastPathsAndUnicodeLink(t *testing.T) {
	plain := []InlineNode{{Type: "text", Text: "Just ordinary typing with no shortcut delimiters here"}}
	if a := testing.AllocsPerRun(100, func() {
		if _, ok := ConvertInlineMathShortcut(plain); ok {
			t.Fatal("unexpected math match")
		}
	}); a != 0 {
		t.Fatalf("expected 0 allocs for ConvertInlineMathShortcut fast path, got %.1f", a)
	}
	if a := testing.AllocsPerRun(100, func() {
		if _, _, _, ok := ConvertInlineMarkdownShortcut(plain, 20); ok {
			t.Fatal("unexpected markdown match")
		}
	}); a != 0 {
		t.Fatalf("expected 0 allocs for ConvertInlineMarkdownShortcut fast path, got %.1f", a)
	}
	withParenNotAtCaret := []InlineNode{{Type: "text", Text: "See note (draft) and keep typing"}}
	if a := testing.AllocsPerRun(100, func() {
		if _, _, _, ok := ConvertInlineLinkShortcut(withParenNotAtCaret, len(withParenNotAtCaret[0].Text)); ok {
			t.Fatal("unexpected link match")
		}
	}); a != 0 {
		t.Fatalf("expected 0 allocs for ConvertInlineLinkShortcut fast path, got %.1f", a)
	}

	uni := []InlineNode{{Type: "text", Text: "你好[Mote](https://mote.dev)"}}
	out, _, _, ok := ConvertInlineLinkShortcut(uni, len([]rune(uni[0].Text)))
	if !ok || len(out) != 2 || !hasLinkMark(out[1].Marks) {
		t.Fatalf("expected unicode-prefixed link shortcut to convert, ok=%v out=%+v", ok, out)
	}
}

func TestPhaseA2UncoalescedInlineMarkdownSingleUndoSnapshot(t *testing.T) {
	now := time.Unix(1000, 0)
	ed := New(contracts.BlockEditorDeps{})
	ed.clock = func() time.Time { return now }
	props := contracts.BlockEditorProps{NoteID: "n-md-undo"}
	ed.SetDocument("n-md-undo", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{NewParagraphBlock("**bold*")}}))
	blk := ed.doc.Blocks[0]
	st := ed.getOrSyncRichState(blk)
	st.doc.Edit(func(r *richtext.Edit) {
		r.ReplaceString(7, 7, "*", richtext.Attributes{})
		r.Select(8, 8)
	})
	ed.syncRichDocToAST(blk, st, props)
	if got := len(ed.history.undo); got != 1 {
		t.Fatalf("expected exactly 1 undo snapshot on uncoalesced markdown shortcut, got %d", got)
	}
	ed.Undo()
	if got := ed.doc.Blocks[0].PlainText(); got != "**bold**" {
		t.Fatalf("expected undo to restore literal markdown, got %q", got)
	}
}

type recordingMermaidRenderer struct {
	sources []string
}

func (r *recordingMermaidRenderer) RenderBlockMath(*ui.Context, string, float32, bool)  {}
func (r *recordingMermaidRenderer) RenderInlineMath(*ui.Context, string, float32, bool) {}
func (r *recordingMermaidRenderer) RenderMermaid(_ *ui.Context, source string, _ float32, _ bool) {
	r.sources = append(r.sources, source)
}

func TestPhaseA2MermaidSplitPreviewDebounced150ms(t *testing.T) {
	now := time.Unix(2000, 0)
	rec := &recordingMermaidRenderer{}
	ed := New(contracts.BlockEditorDeps{Renderer: rec})
	ed.clock = func() time.Time { return now }
	cb := NewCodeBlock("mermaid", "graph TD\nA-->B")
	ed.SetDocument("n-mmd", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{cb}}))
	blk := ed.doc.Blocks[0]
	st := ed.getOrSyncCodeState(blk, false)
	st.mermaidMode = 0
	props := contracts.BlockEditorProps{NoteID: "n-mmd", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) { ed.Render(c, props) }, 900, 600, ui.TesterOptions{})
	tt.Frame()
	if len(rec.sources) == 0 || rec.sources[len(rec.sources)-1] != "graph TD\nA-->B" {
		t.Fatalf("expected initial split preview source, got %v", rec.sources)
	}

	st.edState.Buffer.Reset("graph TD\nA-->C")
	now = now.Add(40 * time.Millisecond)
	tt.Frame()
	if got := rec.sources[len(rec.sources)-1]; got != "graph TD\nA-->B" {
		t.Fatalf("expected debounced preview to hold previous source at 40ms, got %q", got)
	}

	now = now.Add(150 * time.Millisecond)
	tt.Frame()
	if got := rec.sources[len(rec.sources)-1]; got != "graph TD\nA-->C" {
		t.Fatalf("expected debounced preview to settle after 150ms, got %q", got)
	}
}

func TestPhaseA2HeavyEmbedSweepNestedFindThrottleEstimatesAndEditedHeightCache(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n-sweep", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{NewParagraphBlock("hi")}}))
	ed.heavyEmbedMounted = map[string]bool{"stale-embed": true}
	props := contracts.BlockEditorProps{NoteID: "n-sweep"}
	tt := ui.NewTesterWith(func(c *ui.Context) { ed.Render(c, props) }, 800, 500, ui.TesterOptions{})
	tt.Frame()
	if len(ed.heavyEmbedMounted) != 0 {
		t.Fatalf("expected unrendered heavy embed swept at end of Render, got %+v", ed.heavyEmbedMounted)
	}

	// Nested >80 blocks inside a single bulletList should still exceed findThrottleBlockLimit.
	items := make([]*BlockNode, 85)
	for i := range items {
		items[i] = &BlockNode{
			ID:       fmt.Sprintf("li-%d", i),
			Type:     "listItem",
			Children: []*BlockNode{NewParagraphBlock("item")},
		}
	}
	ed.doc = &DocumentAST{Blocks: []*BlockNode{{ID: "ul-1", Type: "bulletList", Children: items}}}
	ed.structureVersion++
	if got := ed.cachedTotalBlockCount(); got <= findThrottleBlockLimit {
		t.Fatalf("expected nested totalBlockCount > %d, got %d", findThrottleBlockLimit, got)
	}

	// Unmeasured height estimates for moteImage and tall codeBlock.
	ed.curPaperInnerW = 600
	imgBlk := &BlockNode{ID: "img-1", Type: "moteImage", Attrs: map[string]any{"width": 1200, "height": 800}}
	if got := ed.estimateTopLevelBlockHeight(imgBlk); got != 406 {
		t.Fatalf("expected scaled moteImage height 406, got %.1f", got)
	}
	tallCode := NewCodeBlock("go", strings.Repeat("x := 1\n", 80))
	if got := ed.estimateTopLevelBlockHeight(tallCode); got <= 480 || got > 2400 {
		t.Fatalf("expected tall codeBlock height in (480, 2400], got %.1f", got)
	}

	// Edited note heights persist when already encoded via GetDocumentJSON().
	ed.SetDocument("n-edit-h", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{NewParagraphBlock("v1")}}))
	dirtyCalls := 0
	dirtyProps := contracts.BlockEditorProps{NoteID: "n-edit-h", OnDirty: func() { dirtyCalls++ }}
	ed.mutateStructural(dirtyProps, func() bool {
		ed.doc.Blocks[0].Inlines = []InlineNode{{Type: "text", Text: "v2"}}
		return true
	})
	if dirtyCalls != 1 || !ed.dirtySinceEncode || ed.lastRawJSON != nil {
		t.Fatalf("expected zero-encode OnDirty notification, dirtyCalls=%d dirty=%v rawLen=%d", dirtyCalls, ed.dirtySinceEncode, len(ed.lastRawJSON))
	}
	ed.topBlockHeights = map[string]float32{ed.doc.Blocks[0].ID: 142}
	savedJSON := ed.GetDocumentJSON()
	ed.SetDocument("n-other", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{NewParagraphBlock("other")}}))
	ed.SetDocument("n-edit-h", json.RawMessage(savedJSON))
	if got := ed.topBlockHeights[ed.doc.Blocks[0].ID]; got != 142 {
		t.Fatalf("expected restored height 142 for edited encoded note, got %.1f", got)
	}

	// FIFO cache strictly respects capacity and evicts oldest entry.
	cache := newBoundedFIFOCache[int, int](3)
	cache.Set(1, 10)
	cache.Set(2, 20)
	cache.Set(3, 30)
	cache.Set(4, 40)
	if _, ok := cache.Get(1); ok {
		t.Fatal("expected oldest FIFO key 1 to be evicted")
	}
	if v, ok := cache.Get(4); !ok || v != 40 {
		t.Fatalf("expected newest FIFO key 4=40, got %d (ok=%v)", v, ok)
	}
}
