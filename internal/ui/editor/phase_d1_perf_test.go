package editor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	mygoeditor "github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestPhaseD1CoWUndoIsolationSharingAndJSONCache(t *testing.T) {
	now := time.Unix(10_000, 0)
	ed := New(contracts.BlockEditorDeps{})
	ed.clock = func() time.Time { return now }
	props := contracts.BlockEditorProps{NoteID: "n-cow"}

	blocks := make([]*BlockNode, 20)
	for i := range blocks {
		blocks[i] = NewParagraphBlock(fmt.Sprintf("para-%d", i))
	}
	nested0 := NewParagraphBlock("nested-0")
	nested1 := NewParagraphBlock("nested-1")
	bq := &BlockNode{ID: nextBlockID(), Type: "blockquote", Children: []*BlockNode{nested0, nested1}}
	blocks = append(blocks, bq)
	ed.SetDocument("n-cow", EncodeDocument(&DocumentAST{Blocks: blocks}))

	// Warm per-node cachedJSON across the entire tree.
	initialEncoded := EncodeDocument(ed.doc)
	if uncached := encodeDocumentWithOptions(ed.doc, 0, false); !bytes.Equal(initialEncoded, uncached) {
		t.Fatalf("initial encoded mismatch with uncached output")
	}
	origSib0 := ed.doc.Blocks[0]
	origEdited := ed.doc.Blocks[5]
	origSib19 := ed.doc.Blocks[19]
	origBQ := ed.doc.Blocks[20]
	origNested0 := origBQ.Children[0]
	if len(origSib0.cachedJSON) == 0 || len(origEdited.cachedJSON) == 0 || len(origBQ.cachedJSON) == 0 {
		t.Fatal("expected EncodeDocument to populate per-node cachedJSON")
	}

	// Non-coalesced single-block typing edit on block 5 must use structural sharing.
	st5 := ed.getOrSyncRichState(origEdited)
	len5 := st5.doc.Text().Len()
	st5.doc.Edit(func(r *richtext.Edit) {
		r.ReplaceString(0, len5, "para-5-v1", richtext.Attributes{})
		r.Select(9, 9)
	})
	ed.syncRichDocToAST(origEdited, st5, props)

	if ed.history.UndoLen() != 1 {
		t.Fatalf("expected 1 undo entry, got %d", ed.history.UndoLen())
	}
	snap0 := ed.history.undo[0].Doc
	if snap0.Blocks[0] != origSib0 || ed.doc.Blocks[0] != origSib0 {
		t.Fatal("expected untouched sibling 0 pointer to be structurally shared")
	}
	if snap0.Blocks[19] != origSib19 || ed.doc.Blocks[19] != origSib19 {
		t.Fatal("expected untouched sibling 19 pointer to be structurally shared")
	}
	if len(origSib0.cachedJSON) == 0 || len(origSib19.cachedJSON) == 0 {
		t.Fatal("expected untouched sibling cachedJSON to remain warm after single-block CoW edit")
	}
	if ed.doc.Blocks[5] == snap0.Blocks[5] {
		t.Fatal("expected modified block 5 to be cloned away from undo snapshot")
	}
	if len(ed.doc.Blocks[5].cachedJSON) != 0 {
		t.Fatal("expected modified block 5 cachedJSON to be invalidated")
	}
	if got := snap0.Blocks[5].PlainText(); got != "para-5" {
		t.Fatalf("expected undo snapshot block 5 intact as %q, got %q", "para-5", got)
	}
	if got, want := EncodeDocument(ed.doc), encodeDocumentWithOptions(ed.doc, 0, false); !bytes.Equal(got, want) {
		t.Fatalf("cached encode mismatch after CoW edit:\n got: %s\nwant: %s", got, want)
	}

	// Coalesced typing edit within coalesceWindow mutates only the newly owned node in place.
	now = now.Add(150 * time.Millisecond)
	cur5 := ed.doc.Blocks[5]
	len5v1 := st5.doc.Text().Len()
	st5.doc.Edit(func(r *richtext.Edit) {
		r.ReplaceString(0, len5v1, "para-5-v2", richtext.Attributes{})
		r.Select(9, 9)
	})
	ed.syncRichDocToAST(cur5, st5, props)
	if ed.history.UndoLen() != 1 {
		t.Fatalf("expected coalesced edit to stay at 1 undo entry, got %d", ed.history.UndoLen())
	}
	if got := snap0.Blocks[5].PlainText(); got != "para-5" {
		t.Fatalf("coalesced edit corrupted undo snapshot: got %q", got)
	}
	if len(ed.doc.Blocks[5].cachedJSON) != 0 {
		t.Fatal("expected coalesced edit to clear block 5 cachedJSON")
	}
	v2Encoded := EncodeDocument(ed.doc)
	if want := encodeDocumentWithOptions(ed.doc, 0, false); !bytes.Equal(v2Encoded, want) {
		t.Fatalf("cached encode mismatch after coalesced edit:\n got: %s\nwant: %s", v2Encoded, want)
	}

	// Nested CoW edit inside blockquote after coalesce window clones only ancestor path.
	now = now.Add(2 * time.Second)
	curNested1 := ed.doc.Blocks[20].Children[1]
	stN1 := ed.getOrSyncRichState(curNested1)
	lenN1 := stN1.doc.Text().Len()
	stN1.doc.Edit(func(r *richtext.Edit) {
		r.ReplaceString(0, lenN1, "nested-1-v1", richtext.Attributes{})
		r.Select(11, 11)
	})
	ed.syncRichDocToAST(curNested1, stN1, props)
	if ed.history.UndoLen() != 2 {
		t.Fatalf("expected 2 undo entries, got %d", ed.history.UndoLen())
	}
	snap1 := ed.history.undo[1].Doc
	if ed.doc.Blocks[20] != origBQ || snap1.Blocks[20] == origBQ {
		t.Fatal("expected blockquote ancestor snapshotted to distinct pointer on nested edit while keeping live pointer stable")
	}
	if ed.doc.Blocks[20].Children[0] != origNested0 || snap1.Blocks[20].Children[0] != origNested0 {
		t.Fatal("expected untouched nested sibling to remain shared")
	}
	if len(ed.doc.Blocks[20].cachedJSON) != 0 || len(ed.doc.Blocks[20].Children[1].cachedJSON) != 0 {
		t.Fatal("expected ancestor blockquote and edited child cachedJSON cleared")
	}
	if len(origNested0.cachedJSON) == 0 {
		t.Fatal("expected untouched nested sibling cachedJSON to remain warm")
	}
	v3Encoded := EncodeDocument(ed.doc)
	if want := encodeDocumentWithOptions(ed.doc, 0, false); !bytes.Equal(v3Encoded, want) {
		t.Fatalf("cached encode mismatch after nested CoW edit")
	}

	// Subsequent arbitrary mutateStructural capturing a previously shared sibling pointer must not
	// corrupt any existing CoW snapshot in history.
	capturedSib0 := ed.doc.Blocks[0]
	ed.mutateStructural(props, func() bool {
		capturedSib0.Inlines = []InlineNode{{Type: "text", Text: "para-0-structural"}}
		return true
	})
	if got := ed.doc.Blocks[0].PlainText(); got != "para-0-structural" {
		t.Fatalf("expected live doc block 0 updated via captured pointer, got %q", got)
	}
	if got := ed.history.undo[0].Doc.Blocks[0].PlainText(); got != "para-0" {
		t.Fatalf("mutateStructural corrupted snap0 block 0: got %q", got)
	}
	if got := ed.history.undo[1].Doc.Blocks[0].PlainText(); got != "para-0" {
		t.Fatalf("mutateStructural corrupted snap1 block 0: got %q", got)
	}
	if got := ed.history.undo[2].Doc.Blocks[0].PlainText(); got != "para-0" {
		t.Fatalf("mutateStructural corrupted snap2 block 0: got %q", got)
	}
	v4Encoded := EncodeDocument(ed.doc)
	if want := encodeDocumentWithOptions(ed.doc, 0, false); !bytes.Equal(v4Encoded, want) {
		t.Fatalf("cached encode mismatch after mutateStructural")
	}

	// Full undo/redo round-trip reproduces exact JSON at every step.
	ed.Undo()
	if got := EncodeDocument(ed.doc); !bytes.Equal(got, v3Encoded) {
		t.Fatalf("undo #1 mismatch")
	}
	ed.Undo()
	if got := EncodeDocument(ed.doc); !bytes.Equal(got, v2Encoded) {
		t.Fatalf("undo #2 mismatch")
	}
	ed.Undo()
	if got := EncodeDocument(ed.doc); !bytes.Equal(got, initialEncoded) {
		t.Fatalf("undo #3 mismatch")
	}
	ed.Redo()
	ed.Redo()
	ed.Redo()
	if got := EncodeDocument(ed.doc); !bytes.Equal(got, v4Encoded) {
		t.Fatalf("redo round-trip mismatch")
	}

	// Undo once, then apply a new CoW edit to a previously shared sibling inside blockquote and
	// verify every remaining undo entry stays isolated.
	ed.Undo()
	now = now.Add(2 * time.Second)
	curNested0 := ed.doc.Blocks[20].Children[0]
	stN0 := ed.getOrSyncRichState(curNested0)
	lenN0 := stN0.doc.Text().Len()
	stN0.doc.Edit(func(r *richtext.Edit) {
		r.ReplaceString(0, lenN0, "nested-0-after-undo", richtext.Attributes{})
		r.Select(19, 19)
	})
	ed.syncRichDocToAST(curNested0, stN0, props)
	if got := ed.history.undo[0].Doc.Blocks[20].Children[0].PlainText(); got != "nested-0" {
		t.Fatalf("edit after undo corrupted snap0 nested-0: got %q", got)
	}
	if got := ed.history.undo[1].Doc.Blocks[20].Children[0].PlainText(); got != "nested-0" {
		t.Fatalf("edit after undo corrupted snap1 nested-0: got %q", got)
	}
	if got := ed.history.undo[2].Doc.Blocks[20].Children[0].PlainText(); got != "nested-0" {
		t.Fatalf("edit after undo corrupted snap2 nested-0: got %q", got)
	}
}

func TestPhaseD1HistoryMemoryBudgetEvictionAndCompaction(t *testing.T) {
	h := HistoryStack{maxBytes: 4096}
	base := time.Unix(20_000, 0)
	payload := strings.Repeat("x", 1024)
	for i := 0; i < 12; i++ {
		doc := &DocumentAST{Blocks: []*BlockNode{NewParagraphBlock(fmt.Sprintf("%02d:%s", i, payload))}}
		h.PushOwned(doc, "", 0, 0, "", base.Add(time.Duration(i)*2*time.Second))
	}
	if h.UndoLen() == 0 || h.UndoLen() >= 12 {
		t.Fatalf("expected soft memory budget to evict oldest entries, got UndoLen=%d", h.UndoLen())
	}
	if h.undoBytes > h.maxBytes {
		t.Fatalf("expected undoBytes <= %d, got %d", h.maxBytes, h.undoBytes)
	}
	// Newest entry (11) must be popped first; oldest entry (00) must have been evicted.
	latest, ok := h.Undo(NewEmptyDocumentAST(), "", 0, 0)
	if !ok || !strings.HasPrefix(latest.Doc.Blocks[0].PlainText(), "11:") {
		t.Fatalf("expected newest entry 11, ok=%v got=%q", ok, latest.Doc.Blocks[0].PlainText())
	}
	for h.CanUndo() {
		ent, _ := h.Undo(NewEmptyDocumentAST(), "", 0, 0)
		if strings.HasPrefix(ent.Doc.Blocks[0].PlainText(), "00:") {
			t.Fatal("expected oldest entry 00 to have been evicted by memory budget")
		}
	}

	// Pushing far beyond maxHistorySteps preserves exact newest window and compacts backing slice.
	var h2 HistoryStack
	total := maxHistorySteps + 250
	for i := 0; i < total; i++ {
		doc := &DocumentAST{Blocks: []*BlockNode{NewParagraphBlock(fmt.Sprintf("step-%d", i))}}
		h2.PushOwnedBytes(doc, "", 0, 0, "", base.Add(time.Duration(i)*2*time.Second), 128)
	}
	if h2.UndoLen() != maxHistorySteps {
		t.Fatalf("expected UndoLen=%d, got %d", maxHistorySteps, h2.UndoLen())
	}
	if cap(h2.undoBase) > 4*maxHistorySteps {
		t.Fatalf("expected compacted undo backing array, got cap=%d", cap(h2.undoBase))
	}
	top, ok := h2.Undo(NewEmptyDocumentAST(), "", 0, 0)
	if !ok || top.Doc.Blocks[0].PlainText() != fmt.Sprintf("step-%d", total-1) {
		t.Fatalf("unexpected top undo entry: %q", top.Doc.Blocks[0].PlainText())
	}
}

func TestPhaseD1BlockStateLRUEviction(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.frameSeq = 200

	for i := 0; i < maxCachedRichStates+20; i++ {
		id := fmt.Sprintf("r-%03d", i)
		st := newBlockRichState([]InlineNode{{Type: "text", Text: id}})
		st.lastUsedFrame = uint64(i + 1)
		ed.richStates[id] = st
	}
	// Protect several of the oldest rich entries via focus, dirty set, unsynced doc version,
	// active popover pin, and current-frame render timestamp.
	ed.focusedBlockID = "r-000"
	ed.markRichBlockDirty("r-001")
	ed.richStates["r-002"].doc.Edit(func(r *richtext.Edit) {
		r.ReplaceString(0, 0, "!", richtext.Attributes{})
	})
	ed.blockMenuID = "r-003"
	ed.richStates["r-004"].lastUsedFrame = ed.frameSeq

	for i := 0; i < maxCachedCodeStates+15; i++ {
		id := fmt.Sprintf("c-%03d", i)
		buf := mygoeditor.NewBuffer("x := 1")
		ed.codeStates[id] = &codeBlockState{
			edState:       &mygoeditor.State{Buffer: buf},
			lastCode:      "x := 1",
			lastBufVer:    buf.Version(),
			lastUsedFrame: uint64(i + 1),
		}
	}
	ed.markCodeBlockDirty("c-000")
	ed.codeStates["c-001"].edState.Buffer.Reset("x := 2")
	ed.codeLangMenuID = "c-002"
	ed.codeStates["c-003"].lastUsedFrame = ed.frameSeq

	ed.evictBlockStatesLRU()

	if len(ed.richStates) != maxCachedRichStates {
		t.Fatalf("expected richStates trimmed to %d, got %d", maxCachedRichStates, len(ed.richStates))
	}
	for _, keep := range []string{"r-000", "r-001", "r-002", "r-003", "r-004", fmt.Sprintf("r-%03d", maxCachedRichStates+19)} {
		if _, ok := ed.richStates[keep]; !ok {
			t.Fatalf("expected protected/recent richState %s to be preserved", keep)
		}
	}
	if _, evicted := ed.richStates["r-005"]; evicted {
		t.Fatal("expected oldest unprotected richState r-005 to be evicted")
	}

	if len(ed.codeStates) != maxCachedCodeStates {
		t.Fatalf("expected codeStates trimmed to %d, got %d", maxCachedCodeStates, len(ed.codeStates))
	}
	for _, keep := range []string{"c-000", "c-001", "c-002", "c-003", fmt.Sprintf("c-%03d", maxCachedCodeStates+14)} {
		if _, ok := ed.codeStates[keep]; !ok {
			t.Fatalf("expected protected/recent codeState %s to be preserved", keep)
		}
	}
	if _, evicted := ed.codeStates["c-004"]; evicted {
		t.Fatal("expected oldest unprotected codeState c-004 to be evicted")
	}
}

func TestPhaseD1FenwickTreeParityWithLinear(t *testing.T) {
	const (
		n   = 250
		gap = float32(2)
	)
	heights := make([]float32, n)
	for i := range heights {
		heights[i] = float32(24 + (i*37)%180)
	}
	var bit heightFenwick
	bit.build(n, gap, false, func(i int) float64 {
		return float64(heights[i]) + float64(gap)
	})
	for i := 0; i < 40; i++ {
		idx := (i * 19 + 3) % n
		heights[idx] = float32(18+(i*53)%320) + 0.25
		bit.set(idx, float64(heights[idx])+float64(gap))
	}

	prefix := make([]float64, n+1)
	for i := 0; i < n; i++ {
		prefix[i+1] = prefix[i] + float64(heights[i]) + float64(gap)
	}
	for i := 0; i <= n; i++ {
		if diff := math.Abs(bit.prefixSum(i) - prefix[i]); diff > 1e-6 {
			t.Fatalf("prefixSum(%d) diff=%.9f (got %.6f want %.6f)", i, diff, bit.prefixSum(i), prefix[i])
		}
	}

	queries := [][2]float32{
		{-600, 800},
		{-200, -10},
		{0, 0},
		{heights[0] + 0.5, heights[0] + 1.5}, // strictly inside the inter-block gap
		{float32(prefix[50]) - 2, float32(prefix[50])},
		{float32(prefix[40]) - 600, float32(prefix[40]) + 1400},
		{float32(prefix[180]), float32(prefix[220])},
		{float32(prefix[n]) + 100, float32(prefix[n]) + 900},
	}
	for _, q := range queries {
		viewTop, viewBot := q[0], q[1]
		wantFirst, wantLast := n, -1
		for i := 0; i < n; i++ {
			curY := float32(prefix[i])
			if curY+heights[i] >= viewTop && curY <= viewBot {
				if wantFirst == n {
					wantFirst = i
				}
				wantLast = i
			}
		}
		gotFirst, gotLast := bit.visibleRange(viewTop, viewBot)
		gotEmpty := gotFirst > gotLast
		wantEmpty := wantFirst > wantLast
		if gotEmpty != wantEmpty || (!wantEmpty && (gotFirst != wantFirst || gotLast != wantLast)) {
			t.Fatalf("visibleRange(%.2f, %.2f) = [%d, %d], want [%d, %d]", viewTop, viewBot, gotFirst, gotLast, wantFirst, wantLast)
		}
		if !wantEmpty && wantFirst > 0 {
			var wantSpacer float32
			for i := 0; i < wantFirst; i++ {
				wantSpacer += heights[i]
			}
			wantSpacer += float32(wantFirst-1) * gap
			gotSpacer := float32(bit.rangeSum(0, gotFirst)) - gap
			if diff := math.Abs(float64(gotSpacer - wantSpacer)); diff > 0.01 {
				t.Fatalf("top spacer mismatch for query %v: got %.3f want %.3f", q, gotSpacer, wantSpacer)
			}
		}
	}

	// Render a large document scrolled mid-way and verify topBIT initializes lazily and updates on height record.
	blocks := make([]*BlockNode, 120)
	for i := range blocks {
		blocks[i] = NewParagraphBlock(fmt.Sprintf("line %d", i))
	}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n-bit", EncodeDocument(&DocumentAST{Blocks: blocks}))
	ed.scroll.Y = 1200
	props := contracts.BlockEditorProps{NoteID: "n-bit", PaperWidth: contracts.WidthStandard}
	tt := ui.NewTesterWith(func(c *ui.Context) { ed.Render(c, props) }, 900, 500, ui.TesterOptions{})
	tt.Frame()
	if !ed.topBITValid || ed.topBIT.n != 120 {
		t.Fatalf("expected valid topBIT for 120 blocks, valid=%v n=%d", ed.topBITValid, ed.topBIT.n)
	}
	beforeTotal := ed.topBIT.prefixSum(120)
	oldSlot := ed.topBIT.values[10]
	ed.recordTopBlockHeightAt(10, ed.doc.Blocks[10].ID, 0, float32(oldSlot)-ed.topBIT.gap, 140)
	wantDelta := (140 + float64(ed.topBIT.gap)) - oldSlot
	if diff := math.Abs((ed.topBIT.prefixSum(120) - beforeTotal) - wantDelta); diff > 1e-6 {
		t.Fatalf("expected BIT incremental delta %.3f, got %.3f", wantDelta, ed.topBIT.prefixSum(120)-beforeTotal)
	}
}

func TestPhaseD1SingleNodeLosslessDecode(t *testing.T) {
	unknownBlock := `{"type":"vendorWidget","attrs":{"big":9007199254740993,"empty":{},"nilVal":null},"extra":[1,true,"z"]}`
	nestedUnknown := `{"type":"nestedCard","meta":{"k":"v","n":9007199254740995},"content":[]}`
	unknownInline := `{"type":"mentionChip","attrs":{"id":9007199254740997},"extra":"keep"}`
	unknownMark := `{"type":"vendorMark","attrs":{"score":42,"flag":null},"rawTag":"ok"}`
	raw := json.RawMessage(fmt.Sprintf(
		`{"type":"doc","content":[`+
			`{"type":"paragraph","content":[{"type":"text","text":"intro","marks":[{"type":"bold"}]}]},`+
			`%s,`+
			`null,`+
			`{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"quoted"}]},%s]},`+
			`{"type":"paragraph","content":[{"type":"text","text":"hi "},%s]},`+
			`{"type":"paragraph","content":[{"type":"text","text":"tagged","marks":[{"type":"italic"},%s]}]}`+
			`]}`,
		unknownBlock, nestedUnknown, unknownInline, unknownMark,
	))

	fallbacksBefore := decodeFullLosslessFallbackCount.Load()
	doc := DecodeDocument(raw)
	if got := decodeFullLosslessFallbackCount.Load() - fallbacksBefore; got != 0 {
		t.Fatalf("expected 0 full-document lossless fallbacks, got %d", got)
	}
	wantDoc := decodeDocumentLosslessRaw(raw)
	if got, want := EncodeDocument(doc), EncodeDocument(wantDoc); !bytes.Equal(got, want) {
		t.Fatalf("single-node lossless encode mismatch:\n got: %s\nwant: %s", got, want)
	}
	if !bytes.Equal(doc.Blocks[1].RawJSON, []byte(unknownBlock)) {
		t.Fatalf("top-level unknown block RawJSON altered: %s", doc.Blocks[1].RawJSON)
	}
	if !bytes.Equal(doc.Blocks[2].Children[1].RawJSON, []byte(nestedUnknown)) {
		t.Fatalf("nested unknown block RawJSON altered: %s", doc.Blocks[2].Children[1].RawJSON)
	}
	if !bytes.Equal(doc.Blocks[3].Inlines[1].RawJSON, []byte(unknownInline)) {
		t.Fatalf("unknown inline RawJSON altered: %s", doc.Blocks[3].Inlines[1].RawJSON)
	}
	if !bytes.Equal(doc.Blocks[4].Inlines[0].Marks[1].RawJSON, []byte(unknownMark)) {
		t.Fatalf("unknown mark RawJSON altered: %s", doc.Blocks[4].Inlines[0].Marks[1].RawJSON)
	}
}

func TestPhaseD1UpwardScrollAnchor(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	blocks := make([]*BlockNode, 10)
	for i := range blocks {
		blocks[i] = NewParagraphBlock(fmt.Sprintf("b%d", i))
	}
	blocks[2] = NewHeadingBlock(2, "Target Heading")
	ed.SetDocument("n-anchor", EncodeDocument(&DocumentAST{Blocks: blocks}))

	// 1. At scroll.Y == 0 (initial top-of-doc load), height change must never shift scroll.Y.
	ed.scroll.Y = 0
	ed.updateScrollAnchorTracking()
	ed.recordTopBlockHeightAt(0, ed.doc.Blocks[0].ID, -20, 32, 112)
	ed.commitScrollAnchor()
	if ed.scroll.Y != 0 {
		t.Fatalf("expected no shift at scrollY==0, got %.2f", ed.scroll.Y)
	}

	// 2. Non-top continuous downward scroll also anchors height changes above scroll.Y.
	// Jump cleanly to 1200 (draining disjoint-teleport grace), then step down to 1500.
	ed.scroll.Y = 1200
	ed.updateScrollAnchorTracking()
	ed.updateScrollAnchorTracking()
	ed.scroll.Y = 1500
	ed.updateScrollAnchorTracking()
	ed.recordTopBlockHeightAt(0, ed.doc.Blocks[0].ID, 900, 112, 192)
	ed.commitScrollAnchor()
	if ed.scroll.Y != 1580 {
		t.Fatalf("expected scroll.Y compensated to 1580 while scrolled downward, got %.2f", ed.scroll.Y)
	}

	// 3. Upward scroll ignores sub-pixel deltas (< 0.5).
	ed.topBlockHeights[ed.doc.Blocks[1].ID] = 40
	ed.scroll.Y = 1200
	ed.updateScrollAnchorTracking()
	ed.recordTopBlockHeightAt(1, ed.doc.Blocks[1].ID, 900, 40, 40.3)
	ed.commitScrollAnchor()
	if ed.scroll.Y != 1200 {
		t.Fatalf("expected sub-pixel delta ignored, got %.2f", ed.scroll.Y)
	}

	// 4. Follow-up settle frame after scrolling upward compensates blocks strictly above scroll.Y only.
	ed.updateScrollAnchorTracking()
	ed.recordTopBlockHeightAt(3, ed.doc.Blocks[3].ID, 850, 32, 92)   // +60 above viewport top
	ed.recordTopBlockHeightAt(4, ed.doc.Blocks[4].ID, 1300, 32, 220) // below viewport top -> ignored
	ed.commitScrollAnchor()
	if ed.scroll.Y != 1260 {
		t.Fatalf("expected scroll.Y compensated to 1260, got %.2f", ed.scroll.Y)
	}

	// 5. Large upward shrink clamps scroll.Y >= 0.
	ed.updateScrollAnchorTracking()
	ed.recordTopBlockHeightAt(5, ed.doc.Blocks[5].ID, 400, 2000, 40)
	ed.commitScrollAnchor()
	if ed.scroll.Y != 0 {
		t.Fatalf("expected scroll.Y clamped to 0, got %.2f", ed.scroll.Y)
	}

	// 6. Programmatic ScrollToHeading suppresses anchoring.
	ed.scroll.Y = 1400
	ed.updateScrollAnchorTracking()
	ed.ScrollToHeading("Target Heading")
	ed.scroll.Y = 900
	ed.updateScrollAnchorTracking()
	ed.recordTopBlockHeightAt(6, ed.doc.Blocks[6].ID, 300, 32, 160)
	ed.commitScrollAnchor()
	if ed.scroll.Y != 900 {
		t.Fatalf("expected ScrollToHeading to suppress anchor shift, got %.2f", ed.scroll.Y)
	}
}

func TestPhaseD1NestedLargeToggleVirtAndMultiColumnHeavyEmbed(t *testing.T) {
	tog := NewToggleBlock("Big section", true)
	_, body := tog.ToggleParts()
	children := make([]*BlockNode, 80)
	for i := range children {
		children[i] = NewParagraphBlock(fmt.Sprintf("toggle child %d", i))
	}
	body.Children = children

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n-tog-virt", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tog}}))
	_, liveBody := ed.doc.Blocks[0].ToggleParts()
	pinnedID := liveBody.Children[70].ID
	ed.focusedBlockID = pinnedID

	props := contracts.BlockEditorProps{NoteID: "n-tog-virt", PaperWidth: contracts.WidthStandard}
	tt := ui.NewTesterWith(func(c *ui.Context) { ed.Render(c, props) }, 900, 500, ui.TesterOptions{})
	tt.Frame()

	if len(ed.richStates) >= 75 {
		t.Fatalf("expected nested toggle with 80 children to virtualize, mounted %d richStates", len(ed.richStates))
	}
	for _, mustExist := range []string{liveBody.Children[0].ID, pinnedID, liveBody.Children[79].ID} {
		if _, ok := ed.richStates[mustExist]; !ok {
			t.Fatalf("expected toggle child %s to remain rendered", mustExist)
		}
	}

	// Non-compact multi-column layout uses tracked frameEstY rather than unconditionally returning true.
	col0 := &BlockNode{ID: "col0", Type: "column"}
	cl := &BlockNode{ID: "cl0", Type: "columnList", Children: []*BlockNode{col0}}
	embed := NewWhiteboardBlock("wb-1", "Board", 280)
	ed.renderingColList = cl
	ed.renderingColIdx = 0
	ed.frameViewportH = 600
	ed.scroll.Y = 0
	ed.curBlockBodyBounds = ui.Rect{}
	ed.frameEstY = 3000
	if ed.isHeavyEmbedNearViewport(embed, props, 280) {
		t.Fatal("expected far-offscreen heavy embed inside non-compact column layout to be gated")
	}
	ed.frameEstY = 200
	if !ed.isHeavyEmbedNearViewport(embed, props, 280) {
		t.Fatal("expected near-viewport heavy embed inside non-compact column layout to mount")
	}
	ed.frameEstY = 3000
	if !ed.isHeavyEmbedNearViewport(embed, contracts.BlockEditorProps{Compact: true}, 280) {
		t.Fatal("expected compact layout to conservatively keep heavy embed mounted")
	}
	ed.renderingColIdx = -1
	if !ed.isHeavyEmbedNearViewport(embed, props, 280) {
		t.Fatal("expected untracked column index (<0) to conservatively keep heavy embed mounted")
	}
}
