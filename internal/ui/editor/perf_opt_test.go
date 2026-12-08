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
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestEmitChangeDeferredOnDirtyAndEmitJSONOnly(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n-dirty", json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"hello"}]}]}`))
	if ed.lastRawJSON != nil {
		t.Fatalf("expected SetDocument to skip eager EncodeDocument, got %d bytes", len(ed.lastRawJSON))
	}

	dirtyCalls := 0
	dirtyProps := contracts.BlockEditorProps{
		NoteID:  "n-dirty",
		OnDirty: func() { dirtyCalls++ },
	}
	ed.lastProps = dirtyProps
	ed.hasLastProps = true

	// Unmodified Flush should not trigger OnDirty or encode.
	ed.Flush()
	if dirtyCalls != 0 || ed.lastRawJSON != nil {
		t.Fatalf("unexpected flush on clean doc: dirtyCalls=%d rawLen=%d", dirtyCalls, len(ed.lastRawJSON))
	}

	// OnDirty path bumps docVersion and marks dirtySinceEncode with ZERO JSON encoding.
	verBefore := ed.docVersion
	ed.emitChange(dirtyProps)
	if dirtyCalls != 1 {
		t.Fatalf("expected 1 OnDirty call, got %d", dirtyCalls)
	}
	if ed.docVersion != verBefore+1 || !ed.dirtySinceEncode || ed.lastRawJSON != nil {
		t.Fatalf("expected version bump + dirty without encoding: ver=%d dirty=%v rawLen=%d", ed.docVersion, ed.dirtySinceEncode, len(ed.lastRawJSON))
	}

	// EmitJSONOnly path emits ContentJSON without PlainText/Excerpt projection.
	var gotChange contracts.EditorChange
	changeCalls := 0
	jsonOnlyProps := contracts.BlockEditorProps{
		NoteID:       "n-dirty",
		EmitJSONOnly: true,
		OnChange: func(ch contracts.EditorChange) {
			changeCalls++
			gotChange = ch
		},
	}
	ed.emitChange(jsonOnlyProps)
	if changeCalls != 1 {
		t.Fatalf("expected 1 OnChange call, got %d", changeCalls)
	}
	if len(gotChange.ContentJSON) == 0 {
		t.Fatal("expected ContentJSON populated in EmitJSONOnly mode")
	}
	if gotChange.PlainText != "" || gotChange.Excerpt != "" {
		t.Fatalf("expected skipped projection in EmitJSONOnly mode, got plain=%q excerpt=%q", gotChange.PlainText, gotChange.Excerpt)
	}
	if ed.dirtySinceEncode {
		t.Fatal("expected dirtySinceEncode cleared after EmitJSONOnly emit")
	}

	// mutateStructural with a pending typing buffer edit must emit OnChange ONCE, not twice.
	blk := ed.doc.Blocks[0]
	st := ed.getOrSyncRichState(blk)
	st.doc.Edit(func(r *richtext.Edit) {
		r.ReplaceString(5, 5, " world", richtext.Attributes{})
	})
	changeCalls = 0
	ed.lastProps = jsonOnlyProps
	ok := ed.mutateStructural(jsonOnlyProps, func() bool {
		ed.doc.Blocks = append(ed.doc.Blocks, NewParagraphBlock("second"))
		return true
	})
	if !ok {
		t.Fatal("expected mutateStructural to return true")
	}
	if changeCalls != 1 {
		t.Fatalf("expected mutateStructural to emit change exactly once, got %d", changeCalls)
	}
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "hello world" {
		t.Fatalf("expected flushed typing preserved, got %q", got)
	}
}

func TestDocumentASTFindBlockIndexIntegrityAfterDirectMutations(t *testing.T) {
	p1 := NewParagraphBlock("one")
	p2 := NewParagraphBlock("two")
	bqChild := NewParagraphBlock("quoted")
	bq := &BlockNode{ID: nextBlockID(), Type: "blockquote", Children: []*BlockNode{bqChild}}
	doc := &DocumentAST{Blocks: []*BlockNode{p1, p2, bq}}

	loc, ok := doc.FindBlock(bqChild.ID)
	if !ok || loc.Parent != bq || loc.Index != 0 || len(loc.Ancestors) != 1 || loc.Ancestors[0] != bq {
		t.Fatalf("unexpected initial FindBlock result: ok=%v loc=%+v", ok, loc)
	}

	// Direct mutation without calling InvalidateIndex: swap root blocks and append new block.
	p3 := NewParagraphBlock("three")
	doc.Blocks[0], doc.Blocks[1] = doc.Blocks[1], doc.Blocks[0]
	doc.Blocks = append(doc.Blocks, p3)

	if loc1, ok1 := doc.FindBlock(p1.ID); !ok1 || loc1.Index != 1 {
		t.Fatalf("stale index after swap: ok=%v loc=%+v", ok1, loc1)
	}
	if loc3, ok3 := doc.FindBlock(p3.ID); !ok3 || loc3.Index != 3 {
		t.Fatalf("missed directly appended block: ok=%v loc=%+v", ok3, loc3)
	}

	// Direct move of bqChild into root and removal of bq without InvalidateIndex.
	bq.Children = nil
	doc.Blocks[2] = bqChild
	locMoved, okMoved := doc.FindBlock(bqChild.ID)
	if !okMoved || locMoved.Parent != nil || locMoved.Index != 2 || len(locMoved.Ancestors) != 0 {
		t.Fatalf("stale parent/ancestors after direct move: ok=%v loc=%+v", okMoved, locMoved)
	}
	if _, okOld := doc.FindBlock(bq.ID); okOld {
		t.Fatal("expected deleted blockquote not to be found")
	}
}

func TestDecodeDocumentSinglePassEdgeCases(t *testing.T) {
	raw := json.RawMessage(`{
		"type":"doc",
		"content":[
			null,
			{"type":"paragraph","content":[
				{"type":"text","text":"hi "},
				{"type":"text","text":"noted","marks":[
					{"type":"comment","attrs":{"threadId":"th-1"}},
					{"type":"customMark","attrs":{"k":"v"}}
				]},
				{"type":"customInline","attrs":{"x":7}}
			]},
			{"type":"customBlock","attrs":{"foo":"bar"}},
			{}
		]
	}`)
	doc := DecodeDocument(raw)
	if len(doc.Blocks) != 3 {
		t.Fatalf("expected 3 blocks (skipping null, keeping {} as unknown), got %d", len(doc.Blocks))
	}
	if doc.Blocks[0].Type != "paragraph" || len(doc.Blocks[0].Inlines) != 3 {
		t.Fatalf("unexpected paragraph inlines: %+v", doc.Blocks[0].Inlines)
	}
	if doc.Blocks[1].Type != "customBlock" || len(doc.Blocks[1].RawJSON) == 0 {
		t.Fatalf("expected customBlock with RawJSON preserved, got %+v", doc.Blocks[1])
	}
	if doc.Blocks[2].Type != "unknown" {
		t.Fatalf("expected {} decoded as unknown block, got %q", doc.Blocks[2].Type)
	}

	// Standard doc with unknown block/inline/mark falls back cleanly to lossless raw decode.
	rawStd := json.RawMessage(`{
		"type":"doc",
		"content":[
			{"type":"paragraph","content":[
				{"type":"text","text":"ok","marks":[{"type":"comment","attrs":{"threadId":"t2"}},{"type":"futureMark","attrs":{"flag":true}}]},
				{"type":"futureInline","attrs":{"n":3}}
			]},
			{"type":"futureBlock","attrs":{"v":1}}
		]
	}`)
	docStd := DecodeDocument(rawStd)
	re := EncodeDocument(docStd)
	var s string = string(re)
	for _, want := range []string{`"threadId":"t2"`, `"futureMark"`, `"futureInline"`, `"futureBlock"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("re-encoded JSON missing %s: %s", want, s)
		}
	}
}

func TestIncrementalUndoPreservesUnchangedRichAndCodeStates(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	p1 := NewParagraphBlock("first unchanged")
	p2 := NewParagraphBlock("second edited")
	cb := NewCodeBlock("go", "package main\nfunc main() {}")
	doc := &DocumentAST{Blocks: []*BlockNode{p1, p2, cb}}
	ed.SetDocument("n-undo", EncodeDocument(doc))

	id1 := ed.doc.Blocks[0].ID
	id2 := ed.doc.Blocks[1].ID
	idCode := ed.doc.Blocks[2].ID
	st1 := ed.getOrSyncRichState(ed.doc.Blocks[0])
	st2 := ed.getOrSyncRichState(ed.doc.Blocks[1])
	cs := ed.getOrSyncCodeState(ed.doc.Blocks[2], false)

	// Edit only p2.
	before := ed.doc.Clone()
	oldLen := st2.doc.Text().Len()
	st2.doc.Edit(func(r *richtext.Edit) {
		r.ReplaceString(0, oldLen, "second modified", richtext.Attributes{})
	})
	ed.doc.Blocks[1].Inlines = RichTextToInlines(st2.doc.Text(), st2.reg)
	st2.syncedVer = st2.doc.Version()
	ed.history.PushOwned(before, id2, 0, 0, "", time.Now())

	ed.Undo()

	if ed.richStates[id1] != st1 {
		t.Fatal("expected untouched paragraph richState to be preserved across Undo")
	}
	if ed.codeStates[idCode] != cs {
		t.Fatal("expected untouched codeBlock state to be preserved across Undo")
	}
	if got := InlinesPlainText(ed.doc.Blocks[1].Inlines); got != "second edited" {
		t.Fatalf("expected p2 restored by Undo, got %q", got)
	}
	if ed.richStates[id2] == st2 {
		t.Fatal("expected edited paragraph richState to be rebuilt on Undo")
	}
}

func TestDetectMarkdownBlockShortcutFastPathParity(t *testing.T) {
	cases := []struct {
		line string
		want bool
		kind string
		rem  string
	}{
		{"", false, "", ""},
		{"Hello world", false, "", ""},
		{"# Title", true, "h1", "Title"},
		{"###### Deep", true, "h6", "Deep"},
		{"####### TooDeep", false, "", ""},
		{"># Toggle1", true, "toggleH1", "Toggle1"},
		{">#### Toggle4", true, "toggleH4", "Toggle4"},
		{">##### TooDeep", false, "", ""},
		{"> Quote text", true, "blockquote", "Quote text"},
		{"- item", true, "bulletList", "item"},
		{"* item", true, "bulletList", "item"},
		{"[] todo", true, "taskList", "todo"},
		{"[ ] todo", true, "taskList", "todo"},
		{"[x] done", true, "taskList", "done"},
		{"- [X] done", true, "taskList", "done"},
		{"1. first", true, "orderedList", "first"},
		{"42.   padded", true, "orderedList", "padded"},
		{"42.nospace", false, "", ""},
		{"```go", true, "codeBlock", ""},
		{"  ```  ", true, "codeBlock", ""},
		{"---", true, "horizontalRule", ""},
		{"  *** ", true, "horizontalRule", ""},
		{"$$", true, "blockMath", ""},
		{"  $$ ", true, "blockMath", ""},
	}
	for _, tc := range cases {
		got := DetectMarkdownBlockShortcut(tc.line)
		if got.Matched != tc.want || got.TargetKind != tc.kind || got.Remaining != tc.rem {
			t.Errorf("line=%q: got (%v, %q, %q), want (%v, %q, %q)", tc.line, got.Matched, got.TargetKind, got.Remaining, tc.want, tc.kind, tc.rem)
		}
	}
}

func TestFindMatchesLinearAndBatchedReplaceAll(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	p := NewParagraphBlock("你好 foo 世界 FOO end foo")
	cb := NewCodeBlock("go", "foo := foo + foo")
	bm := NewBlockMathBlock("foo + foo")
	ed.SetDocument("n-find", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{p, cb, bm}}))
	props := contracts.BlockEditorProps{NoteID: "n-find"}

	ed.find.open = true
	ed.find.query = "foo"
	ed.find.replaceWith = "bar"
	ed.recomputeFindMatches()
	if len(ed.find.matches) != 8 {
		t.Fatalf("expected 8 case-insensitive matches, got %d", len(ed.find.matches))
	}
	n := ed.ReplaceAllMatches(props)
	if n != 8 {
		t.Fatalf("expected 8 replacements, got %d", n)
	}
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "你好 bar 世界 bar end bar" {
		t.Fatalf("unexpected paragraph after ReplaceAll: %q", got)
	}
	if got := ed.doc.Blocks[1].CodeText(); got != "bar := bar + bar" {
		t.Fatalf("unexpected codeBlock after ReplaceAll: %q", got)
	}
	if got := ed.doc.Blocks[2].AttrString("latex"); got != "bar + bar" {
		t.Fatalf("unexpected blockMath after ReplaceAll: %q", got)
	}
	// Single Undo reverts all 8 replacements.
	ed.Undo()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "你好 foo 世界 FOO end foo" {
		t.Fatalf("expected single Undo to restore paragraph, got %q", got)
	}
}

func TestLargeNoteCommentRailSkipsVirtualizedOffscreenThreads(t *testing.T) {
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
	if !ed.topLevelVirtActiveThisFrame {
		t.Fatal("expected top-level virtualization active for 400-block note")
	}
	if !ed.useMarginRailThisFrame {
		t.Fatal("expected margin comment rail active at 1280px")
	}
	// Far off-screen thread (near block ~397) must NOT have its card mounted at Y=16.
	last := threads[len(threads)-1]
	if _, ok := ed.marginCardHeights[last.ID]; ok {
		t.Fatalf("expected off-screen thread %s skipped by margin rail virtualization", last.ID)
	}
	// First visible thread (block 12) should be anchored and rendered.
	first := threads[0]
	if _, ok := ed.marginCardHeights[first.ID]; !ok {
		t.Fatalf("expected visible thread %s rendered in margin rail", first.ID)
	}
}

func TestLargeListAndTableVirtualization(t *testing.T) {
	items := make([]*BlockNode, 0, 120)
	for i := 0; i < 120; i++ {
		items = append(items, &BlockNode{
			ID:       fmt.Sprintf("vli-%d", i),
			Type:     "listItem",
			Children: []*BlockNode{NewParagraphBlock(fmt.Sprintf("Item %d", i))},
		})
	}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("v-list", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{{ID: "vbl", Type: "bulletList", Children: items}}}))
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{NoteID: "v-list", PaperWidth: 740})
	}, 1200, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()
	if len(ed.richStates) >= 120 {
		t.Fatalf("expected large flat list virtualized (<120 richStates), got %d", len(ed.richStates))
	}

	rows := make([]*BlockNode, 0, 80)
	for r := 0; r < 80; r++ {
		ct := "tableCell"
		if r == 0 {
			ct = "tableHeader"
		}
		cells := make([]*BlockNode, 4)
		for c := 0; c < 4; c++ {
			cells[c] = &BlockNode{ID: fmt.Sprintf("vtc-%d-%d", r, c), Type: ct, Children: []*BlockNode{NewParagraphBlock(fmt.Sprintf("R%dC%d", r, c))}}
		}
		rows = append(rows, &BlockNode{ID: fmt.Sprintf("vtr-%d", r), Type: "tableRow", Children: cells})
	}
	edTbl := New(contracts.BlockEditorDeps{})
	edTbl.SetDocument("v-tbl", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{{ID: "vtbl", Type: "table", Children: rows}}}))
	ttTbl := ui.NewTesterWith(func(c *ui.Context) {
		edTbl.Render(c, contracts.BlockEditorProps{NoteID: "v-tbl", PaperWidth: 740})
	}, 1200, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttTbl.Frame()
	ttTbl.Frame()
	if len(edTbl.richStates) >= 80*4 {
		t.Fatalf("expected large table rows virtualized (<320 richStates), got %d", len(edTbl.richStates))
	}
	// Verify lazy inlineRegistry allocated zero maps for plain paragraphs.
	for _, st := range ed.richStates {
		if st.reg.noteLinks != nil || st.reg.inlineMaths != nil || st.reg.colorSpec != nil {
			t.Fatal("expected nil lazy maps on plain paragraph inlineRegistry")
		}
		break
	}
}

func BenchmarkEditorKeystroke400BlocksOnDirty(b *testing.B) {
	doc, threads := buildLargePerfDocument(400)
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("perf-key-dirty", EncodeDocument(doc))
	targetID := ed.doc.Blocks[1].ID
	dirtyCount := 0
	props := contracts.BlockEditorProps{
		NoteID:         "perf-key-dirty",
		PaperWidth:     740,
		ShowTOC:        true,
		CommentThreads: threads,
		OnDirty: func() {
			dirtyCount++
		},
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	ed.requestFocusBlockID = targetID
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			tt.Type("a")
		} else {
			tt.Key(0, ui.KeyBackspace)
		}
		tt.Frame()
	}
	_ = dirtyCount
}

func TestDecodeDocumentLosslessUnknownBlockInlineAndMark(t *testing.T) {
	unknownBlock := `{"type":"futureBlock","customMeta":{"big":9007199254740993,"nilVal":null},"attrs":{},"content":[]}`
	unknownInline := `{"type":"futureInline","extraInline":{"id":9007199254740995,"opt":null},"attrs":{}}`
	unknownMark := `{"type":"futureMark","extraMark":{"seq":9007199254740997,"opt":null},"attrs":{}}`

	// Exercise each fallback trigger independently (no null / {} elements in doc).
	t.Run("unknown_block", func(t *testing.T) {
		raw := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"ok"}]},` + unknownBlock + `]}`)
		doc := DecodeDocument(raw)
		if len(doc.Blocks) != 2 {
			t.Fatalf("expected 2 blocks, got %d", len(doc.Blocks))
		}
		if !bytes.Equal(doc.Blocks[1].RawJSON, []byte(unknownBlock)) {
			t.Fatalf("unknown block RawJSON altered:\n got: %s\nwant: %s", doc.Blocks[1].RawJSON, unknownBlock)
		}
		enc := string(EncodeDocument(doc))
		if !strings.Contains(enc, unknownBlock) {
			t.Fatalf("encoded document lost verbatim unknown block:\n got: %s\nwant substring: %s", enc, unknownBlock)
		}
	})

	t.Run("unknown_block_nested", func(t *testing.T) {
		raw := json.RawMessage(`{"type":"doc","content":[{"type":"blockquote","content":[` + unknownBlock + `]}]}`)
		doc := DecodeDocument(raw)
		if len(doc.Blocks) != 1 || len(doc.Blocks[0].Children) != 1 {
			t.Fatalf("expected nested unknown block inside blockquote, got %+v", doc.Blocks)
		}
		if !bytes.Equal(doc.Blocks[0].Children[0].RawJSON, []byte(unknownBlock)) {
			t.Fatalf("nested unknown block RawJSON altered:\n got: %s\nwant: %s", doc.Blocks[0].Children[0].RawJSON, unknownBlock)
		}
		if enc := string(EncodeDocument(doc)); !strings.Contains(enc, unknownBlock) {
			t.Fatalf("encoded document lost nested unknown block: %s", enc)
		}
	})

	t.Run("unknown_inline", func(t *testing.T) {
		raw := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"pre "},` + unknownInline + `]}]}`)
		doc := DecodeDocument(raw)
		if len(doc.Blocks) != 1 || len(doc.Blocks[0].Inlines) != 2 {
			t.Fatalf("expected 2 inlines, got %+v", doc.Blocks)
		}
		if !bytes.Equal(doc.Blocks[0].Inlines[1].RawJSON, []byte(unknownInline)) {
			t.Fatalf("unknown inline RawJSON altered:\n got: %s\nwant: %s", doc.Blocks[0].Inlines[1].RawJSON, unknownInline)
		}
		if enc := string(EncodeDocument(doc)); !strings.Contains(enc, unknownInline) {
			t.Fatalf("encoded document lost verbatim unknown inline: %s", enc)
		}
	})

	t.Run("unknown_mark", func(t *testing.T) {
		raw := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"marked","marks":[{"type":"bold"},` + unknownMark + `]}]}]}`)
		doc := DecodeDocument(raw)
		if len(doc.Blocks) != 1 || len(doc.Blocks[0].Inlines) != 1 || len(doc.Blocks[0].Inlines[0].Marks) != 2 {
			t.Fatalf("expected 2 marks, got %+v", doc.Blocks)
		}
		if !bytes.Equal(doc.Blocks[0].Inlines[0].Marks[1].RawJSON, []byte(unknownMark)) {
			t.Fatalf("unknown mark RawJSON altered:\n got: %s\nwant: %s", doc.Blocks[0].Inlines[0].Marks[1].RawJSON, unknownMark)
		}
		if enc := string(EncodeDocument(doc)); !strings.Contains(enc, unknownMark) {
			t.Fatalf("encoded document lost verbatim unknown mark: %s", enc)
		}
	})
}

func TestBlockPulsePreservedAlongsideBlockComment(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	blk := NewParagraphBlock("Commented and pulsed block")
	blk.ID = "blk-pulse-comment"
	blk.Attrs = map[string]any{"id": blk.ID}
	ed.SetDocument("n-pulse", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{blk}}))

	nowMs := time.Now().UnixMilli()
	thread := model.CommentThread{
		ID:        "th-blk-pulse",
		NoteID:    "n-pulse",
		Scope:     model.CommentScopeBlock,
		BlockID:   blk.ID,
		CreatedAt: nowMs,
		UpdatedAt: nowMs,
		Messages: []model.CommentMessage{{
			ID:        "m-blk-pulse",
			ThreadID:  "th-blk-pulse",
			Author:    "tester",
			Body:      "Check highlight layering",
			CreatedAt: nowMs,
			UpdatedAt: nowMs,
		}},
	}
	props := contracts.BlockEditorProps{NoteID: "n-pulse", PaperWidth: 740}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1280, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// 1. Plain baseline (no comment, no pulse).
	tt.Frame()
	plainPix := bytes.Clone(tt.Image().Pix)

	// 2. Active block comment only (no pulse).
	props = contracts.BlockEditorProps{
		NoteID:                "n-pulse",
		PaperWidth:            740,
		CommentThreads:        []model.CommentThread{thread},
		ActiveCommentThreadID: thread.ID,
	}
	tt.Frame()
	tt.Frame()
	commentOnlyPix := bytes.Clone(tt.Image().Pix)
	if bytes.Equal(plainPix, commentOnlyPix) {
		t.Fatal("expected block comment DrawOver decoration to visibly change rendered pixels")
	}

	// 3. Both active block comment AND active pulse on the same block.
	ed.pulseBlockID = blk.ID
	ed.pulseStart = tt.Now()
	tt.Frame()
	if ed.pulseBlockID != blk.ID {
		t.Fatalf("expected pulseBlockID to remain %q while active, got %q", blk.ID, ed.pulseBlockID)
	}
	pulseT0Pix := bytes.Clone(tt.Image().Pix)
	if bytes.Equal(commentOnlyPix, pulseT0Pix) {
		t.Fatal("expected pulse Draw layer to paint visibly alongside active block comment DrawOver")
	}

	// 4. Advance mid-fade without calling tt.Frame(): proves pt.After(40ms) survived comment DrawOver.
	tt.Advance(600 * time.Millisecond)
	if ed.pulseBlockID != blk.ID {
		t.Fatalf("expected pulseBlockID still active at 600ms, got %q", ed.pulseBlockID)
	}
	pulseMidPix := bytes.Clone(tt.Image().Pix)
	if bytes.Equal(pulseMidPix, pulseT0Pix) {
		t.Fatal("expected pt.After(40ms) timer to repaint faded pulse at 600ms")
	}
	if bytes.Equal(pulseMidPix, commentOnlyPix) {
		t.Fatal("expected pulse highlight still visible alongside comment DrawOver at 600ms")
	}

	// 5. Advance past 1200ms without calling tt.Frame(): pulse finishes, clears pulseBlockID,
	//    and leaves the block comment DrawOver decoration completely intact.
	tt.Advance(700 * time.Millisecond)
	if ed.pulseBlockID != "" {
		t.Fatalf("expected pulseBlockID cleared after 1200ms fade, got %q", ed.pulseBlockID)
	}
	pulseEndPix := bytes.Clone(tt.Image().Pix)
	if !bytes.Equal(pulseEndPix, commentOnlyPix) {
		t.Fatal("expected rendered pixels after pulse completion to match comment-only DrawOver baseline")
	}
}

func TestActiveMarginCommentDoesNotJumpToTopWhenVirtualizedOffscreen(t *testing.T) {
	doc, threads := buildLargePerfDocument(400)
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("perf-active-margin", EncodeDocument(doc))
	last := threads[len(threads)-1]
	props := contracts.BlockEditorProps{
		NoteID:                "perf-active-margin",
		PaperWidth:            740,
		ShowTOC:               true,
		CommentThreads:        threads,
		ActiveCommentThreadID: last.ID,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()
	if !ed.topLevelVirtActiveThisFrame || !ed.useMarginRailThisFrame {
		t.Fatalf("expected virtualization (%v) and margin rail (%v) active", ed.topLevelVirtActiveThisFrame, ed.useMarginRailThisFrame)
	}
	if _, ok := ed.marginCardHeights[last.ID]; ok {
		t.Fatalf("expected off-screen active thread %s NOT to jump to Y=16 when unfocused", last.ID)
	}

	// When actively editing a message inside that thread's card, its anchor block MUST be pinned
	// so it receives its real document Y (far below Y=16).
	ed.commentPop.editingMsgID = last.Messages[0].ID
	ed.commentPop.editingMsgText = last.Messages[0].Body
	tt.Frame()
	tt.Frame()
	anchorRect, hasAnchor := ed.anchorRectForCommentThread(last)
	if !hasAnchor {
		t.Fatalf("expected actively edited thread %s anchor block to be pinned and measured", last.ID)
	}
	if anchorRect.Y < 2000 {
		t.Fatalf("expected pinned anchor block near bottom of 400-block doc (Y>=2000), got Y=%.1f", anchorRect.Y)
	}
	if _, ok := ed.marginCardHeights[last.ID]; !ok {
		t.Fatalf("expected actively edited thread %s card mounted while editing", last.ID)
	}
	ed.commentPop.editingMsgID = ""
	ed.commentPop.editingMsgText = ""

	// Verify listPinnedItemIDs and tablePinnedRowIndices also pin actively focused margin comment anchors.
	items := make([]*BlockNode, 100)
	for i := range items {
		items[i] = &BlockNode{
			ID:       fmt.Sprintf("li-pin-%d", i),
			Type:     "listItem",
			Children: []*BlockNode{{ID: fmt.Sprintf("lip-%d", i), Type: "paragraph", Inlines: []InlineNode{{Type: "text", Text: "item"}}}},
		}
	}
	listBlk := &BlockNode{ID: "bl-pin", Type: "bulletList", Children: items}
	edList := New(contracts.BlockEditorDeps{})
	edList.doc = &DocumentAST{Blocks: []*BlockNode{listBlk}}
	edList.frameCommentIndexReady = true
	edList.frameCommentMarkBlocks = map[string]string{"th-li-88": "lip-88"}
	edList.commentPop.marginFocusedThreadID = "th-li-88"
	if pinned := edList.listPinnedItemIDs(listBlk); !pinned["li-pin-88"] {
		t.Fatalf("expected listPinnedItemIDs to pin li-pin-88 for focused margin comment, got %+v", pinned)
	}

	rows := make([]*BlockNode, 60)
	for r := range rows {
		rows[r] = &BlockNode{
			ID:   fmt.Sprintf("tr-pin-%d", r),
			Type: "tableRow",
			Children: []*BlockNode{{
				ID:       fmt.Sprintf("tc-pin-%d", r),
				Type:     "tableCell",
				Children: []*BlockNode{{ID: fmt.Sprintf("tcp-%d", r), Type: "paragraph", Inlines: []InlineNode{{Type: "text", Text: "cell"}}}},
			}},
		}
	}
	tblBlk := &BlockNode{ID: "tbl-pin", Type: "table", Children: rows}
	edTbl := New(contracts.BlockEditorDeps{})
	edTbl.doc = &DocumentAST{Blocks: []*BlockNode{tblBlk}}
	edTbl.frameCommentIndexReady = true
	edTbl.frameVisibleThreads = []model.CommentThread{{ID: "th-row-47", Scope: model.CommentScopeBlock, BlockID: "tcp-47"}}
	edTbl.commentPop.marginFocusedThreadID = "th-row-47"
	if pinnedRows := edTbl.tablePinnedRowIndices(tblBlk, -1, false); !pinnedRows[47] {
		t.Fatalf("expected tablePinnedRowIndices to pin row 47 for focused margin comment, got %+v", pinnedRows)
	}
}

func TestDigestCommentThreadsCoversAllMetadataFields(t *testing.T) {
	base := func() []model.CommentThread {
		return []model.CommentThread{{
			ID:        "th-1",
			Scope:     model.CommentScopeInline,
			BlockID:   "b-1",
			QuoteText: "original quote",
			CreatedAt: 1000,
			UpdatedAt: 1000,
			Messages: []model.CommentMessage{{
				ID:        "m-1",
				ThreadID:  "th-1",
				Author:    "alice",
				Body:      "hello",
				CreatedAt: 1000,
				UpdatedAt: 1000,
			}},
		}}
	}
	baseSig := digestCommentThreads(base())
	assertChanges := func(name string, mutate func(ts []model.CommentThread)) {
		t.Helper()
		ts := base()
		mutate(ts)
		if got := digestCommentThreads(ts); got == baseSig {
			t.Fatalf("expected digestCommentThreads to change when mutating %s", name)
		}
	}

	assertChanges("QuoteText", func(ts []model.CommentThread) { ts[0].QuoteText = "updated quote" })
	assertChanges("Resolved", func(ts []model.CommentThread) { ts[0].Resolved = true })
	assertChanges("ResolvedBy", func(ts []model.CommentThread) { ts[0].ResolvedBy = "bob" })

	t1, t2 := int64(2000), int64(2001)
	assertChanges("ResolvedAt non-nil", func(ts []model.CommentThread) { ts[0].ResolvedAt = &t1 })
	tsR1, tsR2 := base(), base()
	tsR1[0].ResolvedAt = &t1
	tsR2[0].ResolvedAt = &t2
	if digestCommentThreads(tsR1) == digestCommentThreads(tsR2) {
		t.Fatal("expected digestCommentThreads to distinguish different *ResolvedAt values")
	}

	assertChanges("DeletedAt non-nil", func(ts []model.CommentThread) { ts[0].DeletedAt = &t1 })
	tsD1, tsD2 := base(), base()
	tsD1[0].DeletedAt = &t1
	tsD2[0].DeletedAt = &t2
	if digestCommentThreads(tsD1) == digestCommentThreads(tsD2) {
		t.Fatal("expected digestCommentThreads to distinguish different *DeletedAt values")
	}

	assertChanges("message DeletedAt non-nil", func(ts []model.CommentThread) { ts[0].Messages[0].DeletedAt = &t1 })
	tsM1, tsM2 := base(), base()
	tsM1[0].Messages[0].DeletedAt = &t1
	tsM2[0].Messages[0].DeletedAt = &t2
	if digestCommentThreads(tsM1) == digestCommentThreads(tsM2) {
		t.Fatal("expected digestCommentThreads to distinguish different message *DeletedAt values")
	}

	// Verify prepareFrameCommentIndex invalidates on same-millisecond in-place mutation.
	ed := New(contracts.BlockEditorDeps{})
	p := NewParagraphBlock("")
	p.ID = "b-1"
	p.Inlines = []InlineNode{{Type: "text", Text: "hello", Marks: []Mark{{Type: "comment", Attrs: map[string]any{"threadId": "th-1"}}}}}
	ed.doc = &DocumentAST{Blocks: []*BlockNode{p}}
	threads := base()
	props := contracts.BlockEditorProps{NoteID: "n-dig", CommentThreads: threads}
	ed.prepareFrameCommentIndex(props)
	if len(ed.frameVisibleThreads) != 1 || ed.frameVisibleThreads[0].QuoteText != "original quote" {
		t.Fatalf("unexpected initial frameVisibleThreads: %+v", ed.frameVisibleThreads)
	}
	threads[0].QuoteText = "edited same ms"
	threads[0].Messages[0].DeletedAt = &t1
	ed.prepareFrameCommentIndex(props)
	if len(ed.frameVisibleThreads) != 1 || ed.frameVisibleThreads[0].QuoteText != "edited same ms" {
		t.Fatalf("expected prepareFrameCommentIndex to refresh QuoteText, got %+v", ed.frameVisibleThreads)
	}
	if ed.frameVisibleThreads[0].Messages[0].DeletedAt == nil || *ed.frameVisibleThreads[0].Messages[0].DeletedAt != t1 {
		t.Fatalf("expected prepareFrameCommentIndex to refresh message DeletedAt, got %+v", ed.frameVisibleThreads[0].Messages[0].DeletedAt)
	}
}

func TestMarginRailCullingThreshold(t *testing.T) {
	// Tall non-virtualized note (40 blocks <= editorTopLevelVirtThreshold=48) whose final
	// block sits well below viewportH + 800 regardless of OS font metrics.
	blocks := make([]*BlockNode, 40)
	for i := range blocks {
		blocks[i] = NewParagraphBlock("Filler paragraph line repeating long prose so the block wraps across multiple lines and pushes the lower block far beyond a 600px viewport overscan.")
	}
	docBytes := EncodeDocument(&DocumentAST{Blocks: blocks})

	// 1. Few comments (<= 16) on a non-virtualized note must stay mounted and accessible.
	edSmall := New(contracts.BlockEditorDeps{})
	edSmall.SetDocument("note-rail-small", docBytes)
	lastBlkID := edSmall.doc.Blocks[39].ID
	smallProps := contracts.BlockEditorProps{
		NoteID:     "note-rail-small",
		PaperWidth: contracts.WidthStandard,
		CommentThreads: []model.CommentThread{
			{
				ID:        "th-rail-last",
				NoteID:    "note-rail-small",
				Scope:     model.CommentScopeBlock,
				BlockID:   lastBlkID,
				CreatedAt: 1000,
				UpdatedAt: 1000,
				Messages:  []model.CommentMessage{{ID: "m1", ThreadID: "th-rail-last", Author: "You", Body: "Deep non-virtualized card", CreatedAt: 1000}},
			},
		},
	}
	ttSmall := ui.NewTesterWith(func(c *ui.Context) {
		edSmall.Render(c, smallProps)
	}, 1280, 400, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttSmall.Frame()
	ttSmall.Frame()
	if edSmall.topLevelVirtActiveThisFrame {
		t.Fatal("expected 40-block note to remain non-virtualized")
	}
	if _, ok := ttSmall.Access("Deep non-virtualized card"); !ok {
		t.Fatal("expected margin card on small note with <=16 comments to remain accessible below fold")
	}

	// 2. Many comments (> 16) on the same non-virtualized note still cull far off-screen cards.
	edMany := New(contracts.BlockEditorDeps{})
	edMany.SetDocument("note-rail-many", docBytes)
	manyThreads := make([]model.CommentThread, 24)
	for i := range manyThreads {
		blkIdx := i
		if i == len(manyThreads)-1 {
			blkIdx = 39
		}
		tid := fmt.Sprintf("th-many-%d", i)
		manyThreads[i] = model.CommentThread{
			ID:        tid,
			NoteID:    "note-rail-many",
			Scope:     model.CommentScopeBlock,
			BlockID:   edMany.doc.Blocks[blkIdx].ID,
			CreatedAt: int64(1000 + i),
			UpdatedAt: int64(1000 + i),
			Messages:  []model.CommentMessage{{ID: fmt.Sprintf("mm-%d", i), ThreadID: tid, Author: "You", Body: fmt.Sprintf("Many card %d", i), CreatedAt: int64(1000 + i)}},
		}
	}
	manyProps := contracts.BlockEditorProps{
		NoteID:         "note-rail-many",
		PaperWidth:     contracts.WidthStandard,
		CommentThreads: manyThreads,
	}
	ttMany := ui.NewTesterWith(func(c *ui.Context) {
		edMany.Render(c, manyProps)
	}, 1280, 400, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttMany.Frame()
	ttMany.Frame()
	if _, ok := edMany.marginCardHeights["th-many-23"]; ok {
		t.Fatal("expected far off-screen card culled when comment count exceeds threshold")
	}
}

func TestEditorOffscreenHeavyEmbedGatingOnSmallNote(t *testing.T) {
	// 18 top-level blocks (<= 48, so prose stays unvirtualized), with large code blocks pushing
	// an htmlBlock and embedded whiteboard well beyond viewportH + 500.
	var blocks []*BlockNode
	topHTML := NewHTMLBlock(`<div style="height:180px">Above fold</div>`)
	blocks = append(blocks, topHTML)
	longCode := strings.Repeat("func step() { println(\"work\") }\n", 28)
	for i := 0; i < 8; i++ {
		blocks = append(blocks, &BlockNode{
			ID:      fmt.Sprintf("code-%d", i),
			Type:    "codeBlock",
			Attrs:   map[string]any{"language": "go"},
			Inlines: []InlineNode{{Type: "text", Text: longCode}},
		})
	}
	bottomHTML := NewHTMLBlock(`<div style="height:220px">Far below fold</div>`)
	bottomWB := &BlockNode{
		ID:    "wb-bottom",
		Type:  "moteWhiteboard",
		Attrs: map[string]any{"whiteboardId": "wb-123", "height": float64(280)},
	}
	blocks = append(blocks, bottomHTML, bottomWB)
	raw := EncodeDocument(&DocumentAST{Blocks: blocks})

	var renderedHTML, renderedWB int
	ed := New(contracts.BlockEditorDeps{
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			renderedHTML++
			ui.Box(c).FillWidth().Height(180)
			return true
		},
		RenderEmbeddedWhiteboard: func(c *ui.Context, wbID string, height float32) {
			renderedWB++
			ui.Box(c).FillWidth().Height(height)
		},
	})
	ed.SetDocument("note-small-embeds", raw)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		renderedHTML = 0
		renderedWB = 0
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:     "note-small-embeds",
			PaperWidth: contracts.WidthStandard,
		})
	}, 1280, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	if ed.topLevelVirtActiveThisFrame {
		t.Fatal("expected 11-block note to keep topLevelVirtActiveThisFrame=false")
	}
	if renderedHTML != 1 {
		t.Fatalf("expected only 1 above-the-fold htmlBlock rendered on Frame 1, got %d (frameEstY=%.1f)", renderedHTML, ed.frameEstY)
	}
	if renderedWB != 0 {
		t.Fatalf("expected far off-screen embedded whiteboard gated on Frame 1, got %d", renderedWB)
	}
	if ed.frameEstY < 2000 {
		t.Fatalf("expected frameEstY to accumulate non-richtext blocks, got %.1f", ed.frameEstY)
	}
}

func TestEditorNoteHeightLRUCacheAcrossRotatedBlockIDs(t *testing.T) {
	// Raw JSON WITHOUT attrs.id so every SetDocument assigns brand-new monotonic blk.IDs.
	rawA := []byte(`{"type":"doc","content":[
		{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Architecture Overview"}]},
		{"type":"paragraph","content":[{"type":"text","text":"First long paragraph repeating text to wrap smoothly across multiple lines inside standard paper width so ContentHeight is distinct from minH."}]},
		{"type":"paragraph","content":[{"type":"text","text":"Second paragraph detailing verification, retries, and exact layout settlement across revisits."}]}
	]}`)
	rawB := []byte(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Other note"}]}]}`)

	ed := New(contracts.BlockEditorDeps{})
	buildCalls := 0
	var activeID string
	tt := ui.NewTesterWith(func(c *ui.Context) {
		buildCalls++
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:     activeID,
			PaperWidth: contracts.WidthStandard,
		})
	}, 1280, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	// First visit to A -> measures and caches exact richtext heights.
	activeID = "note-a"
	ed.SetDocument("note-a", rawA)
	firstID0 := ed.doc.Blocks[0].ID
	tt.Frame()
	tt.Frame()

	// Switch to B (snapshots A's measured heights by DFS ordinal).
	activeID = "note-b"
	ed.SetDocument("note-b", rawB)
	tt.Frame()

	// Revisit A -> rotated block IDs, yet restored heights prevent forced measure settle.
	activeID = "note-a"
	ed.SetDocument("note-a", rawA)
	if ed.doc.Blocks[0].ID == firstID0 {
		t.Fatalf("expected rotated transient block ID on reopen, still %q", firstID0)
	}
	if len(ed.restoredRichHeights) == 0 {
		t.Fatal("expected restoredRichHeights populated on revisit")
	}
	buildCalls = 0
	tt.Frame()
	if ed.needsMeasureSettle {
		t.Fatal("expected no forced needsMeasureSettle when revisiting unchanged note at same width")
	}
	if buildCalls > 1 {
		t.Fatalf("expected single-pass revisit frame (buildCalls=1), got %d", buildCalls)
	}
}
