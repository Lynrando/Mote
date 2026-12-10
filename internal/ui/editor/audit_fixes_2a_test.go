package editor

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestAuditA01ExternalReloadResetsState(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	doc1 := &DocumentAST{Blocks: []*BlockNode{NewParagraphBlock("First"), NewParagraphBlock("Second")}}
	raw1 := EncodeDocument(doc1)
	props := contracts.BlockEditorProps{NoteID: "n1", InitialJSON: raw1, ExternalVersion: 1}

	tt := ui.NewTesterWith(func(c *ui.Context) { ed.Render(c, props) }, 900, 600, ui.TesterOptions{})
	tt.Frame()

	ed.mutateStructural(props, func() bool {
		ed.doc.Blocks = append(ed.doc.Blocks, NewParagraphBlock("Local edit"))
		return true
	})
	if !ed.CanUndo() {
		t.Fatal("expected undo history before external reload")
	}
	ed.focusedBlockID = ed.doc.Blocks[0].ID
	ed.selectedBlockID = ed.doc.Blocks[1].ID
	ed.commentSpanRects["th-stale"] = ui.Rect{X: 10, Y: 20, W: 30, H: 14}
	ed.pendingImagePicks = append(ed.pendingImagePicks, pendingImagePick{blockID: "b1"})

	doc2 := &DocumentAST{Blocks: []*BlockNode{NewParagraphBlock("Reloaded")}}
	raw2 := EncodeDocument(doc2)
	wantHash, wantLen := hashNoteJSONBytes(raw2)
	props.ExternalJSON = raw2
	props.ExternalVersion = 2
	tt.Frame()

	if ed.CanUndo() {
		t.Fatal("expected undo stack cleared on same-NoteID ExternalVersion reload")
	}
	if ed.focusedBlockID != "" || ed.selectedBlockID != "" {
		t.Fatalf("expected focus/selection cleared, got focus=%q sel=%q", ed.focusedBlockID, ed.selectedBlockID)
	}
	if len(ed.commentSpanRects) != 0 {
		t.Fatalf("expected commentSpanRects cleared, got %v", ed.commentSpanRects)
	}
	if len(ed.pendingImagePicks) != 0 {
		t.Fatalf("expected pendingImagePicks cleared, got %d", len(ed.pendingImagePicks))
	}
	if ed.lastDecodedHash != wantHash || ed.lastDecodedLen != wantLen || ed.lastDecodedDocVer != ed.docVersion {
		t.Fatalf("expected lastDecoded metadata refreshed (hash=%d len=%d ver=%d), got (%d, %d, %d)",
			wantHash, wantLen, ed.docVersion, ed.lastDecodedHash, ed.lastDecodedLen, ed.lastDecodedDocVer)
	}
}

func TestAuditA01MoveBlockToTargetAtomicOnInvalidTarget(t *testing.T) {
	p1 := NewParagraphBlock("One")
	p2 := NewParagraphBlock("Two")
	cl := NewColumnList(2)
	c0 := NewParagraphBlock("Col0")
	c1 := NewParagraphBlock("Col1")
	cl.Children[0].Children = []*BlockNode{c0}
	cl.Children[1].Children = []*BlockNode{c1}
	doc := &DocumentAST{Blocks: []*BlockNode{p1, p2, cl}}

	cases := []struct {
		name  string
		srcID string
		dstID string
		side  blockDropSide
	}{
		{"missing target", p1.ID, "nonexistent", dropAfter},
		{"self target", p1.ID, p1.ID, dropBefore},
		{"into own descendant", cl.ID, c0.ID, dropAfter},
		{"columnList vertical into column", cl.ID, c1.ID, dropBefore},
		{"column node directly", cl.Children[0].ID, p1.ID, dropAfter},
		{"no-op adjacent", p1.ID, p2.ID, dropBefore},
		{"dropNone", p1.ID, p2.ID, dropNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if doc.MoveBlockToTarget(tc.srcID, tc.dstID, tc.side) {
				t.Fatalf("expected MoveBlockToTarget(%s -> %s) to fail", tc.srcID, tc.dstID)
			}
			for _, id := range []string{p1.ID, p2.ID, cl.ID, c0.ID, c1.ID} {
				if _, ok := doc.FindBlock(id); !ok {
					t.Fatalf("block %s was lost from AST after failed move %q", id, tc.name)
				}
			}
		})
	}
}

func TestAuditA01RemoveColumnZeroPreservesReadingOrderAndWidthRatios(t *testing.T) {
	cl := NewColumnList(3)
	cl.Children[0].SetAttr("width", 20.0)
	cl.Children[1].SetAttr("width", 30.0)
	cl.Children[2].SetAttr("width", 50.0)
	cl.Children[0].Children = []*BlockNode{NewParagraphBlock("First"), NewParagraphBlock("Second")}
	cl.Children[1].Children = []*BlockNode{NewParagraphBlock("Third")}
	cl.Children[2].Children = []*BlockNode{NewParagraphBlock("Fourth")}
	doc := &DocumentAST{Blocks: []*BlockNode{cl}}

	if !RemoveColumn(doc, cl.ID, 0) {
		t.Fatal("expected RemoveColumn(0) to succeed")
	}
	if len(cl.Children) != 2 {
		t.Fatalf("expected 2 remaining columns, got %d", len(cl.Children))
	}
	var gotOrder []string
	for _, b := range cl.Children[0].Children {
		gotOrder = append(gotOrder, b.PlainText())
	}
	if strings.Join(gotOrder, ",") != "First,Second,Third" {
		t.Fatalf("reading order corrupted on RemoveColumn(0): got %v", gotOrder)
	}
	widths := ColumnWidths(cl)
	if math.Abs(widths[0]-37.5) > 0.2 || math.Abs(widths[1]-62.5) > 0.2 {
		t.Fatalf("expected proportional widths [37.5, 62.5], got %v", widths)
	}
}

func TestAuditA17ReplaceCurrentMatchSelfContainingAndRegexAndAll(t *testing.T) {
	p := NewParagraphBlock("foo bar foo")
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n1", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{p}}))
	props := contracts.BlockEditorProps{NoteID: "n1"}

	ed.find.open = true
	ed.find.query = "foo"
	ed.find.replaceWith = "foobar"
	ed.recomputeFindMatches()
	if len(ed.find.matches) != 2 {
		t.Fatalf("expected 2 matches, got %d", len(ed.find.matches))
	}

	if !ed.ReplaceCurrentMatch(props) {
		t.Fatal("first ReplaceCurrentMatch failed")
	}
	if got := ed.doc.Blocks[0].PlainText(); got != "foobar bar foo" {
		t.Fatalf("after 1st replace got %q, want %q", got, "foobar bar foo")
	}
	if ed.find.Current != 1 {
		t.Fatalf("expected active match to advance to index 1 (second foo), got %d", ed.find.Current)
	}

	if !ed.ReplaceCurrentMatch(props) {
		t.Fatal("second ReplaceCurrentMatch failed")
	}
	if got := ed.doc.Blocks[0].PlainText(); got != "foobar bar foobar" {
		t.Fatalf("after 2nd replace got %q, want %q", got, "foobar bar foobar")
	}

	// Regex capture expansion + skipping non-replaceable collapsed embed without expanding toggle + ToastUndo.
	pReg := NewParagraphBlock("item-12 item-34")
	tog := NewToggleBlock("Hidden embed", false)
	_, content := tog.ToggleParts()
	att := NewAttachmentBlock("sha1", "item-99.pdf", 42, "application/pdf")
	content.Children = []*BlockNode{att}
	ed.SetDocument("n2", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{pReg, tog}}))

	var toastMsg string
	var toastUndo func()
	props2 := contracts.BlockEditorProps{
		NoteID: "n2",
		OnToastUndo: func(msg, undoLabel string, undo func()) {
			toastMsg = msg
			toastUndo = undo
		},
	}
	ed.find.open = true
	ed.find.query = `(item)-(\d+)`
	ed.find.replaceWith = `$2:$1`
	ed.find.useRegex = true
	ed.recomputeFindMatches()
	replaced := ed.ReplaceAllMatches(props2)
	if replaced != 2 {
		t.Fatalf("expected 2 replaced matches, got %d", replaced)
	}
	if got := ed.doc.Blocks[0].PlainText(); got != "12:item 34:item" {
		t.Fatalf("regex expansion failed: got %q, want %q", got, "12:item 34:item")
	}
	if ed.doc.Blocks[1].IsToggleOpen() {
		t.Fatal("ReplaceAllMatches must not expand collapsed toggle containing only non-replaceable block")
	}
	if !strings.Contains(toastMsg, "2") || !strings.Contains(toastMsg, "1 skipped") || toastUndo == nil {
		t.Fatalf("expected honest ToastUndo with skipped count, got msg=%q undo=%v", toastMsg, toastUndo != nil)
	}
	ed.lastProps = props2
	ed.hasLastProps = true
	toastUndo()
	if got := ed.doc.Blocks[0].PlainText(); got != "item-12 item-34" {
		t.Fatalf("expected ToastUndo to restore previous text, got %q", got)
	}

	// Whole-word matching filters partial substring hits.
	ed.SetDocument("n3", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{NewParagraphBlock("cat scatter cat")}}))
	ms, err := FindMatchesInDocumentWithOptions(ed.doc, "cat", false, false, true)
	if err != nil || len(ms) != 2 {
		t.Fatalf("expected 2 whole-word matches for 'cat', got %d (err=%v)", len(ms), err)
	}

	// closeFindReplace prioritizes active match block and survives nil doc safely.
	ed.find.open = true
	ed.find.query = "cat"
	ed.find.useRegex = false
	ed.find.wholeWord = true
	ed.recomputeFindMatches()
	ed.closeFindReplace()
	if ed.focusedBlockID != ed.doc.Blocks[0].ID {
		t.Fatalf("expected closeFindReplace to focus matched block %s, got %q", ed.doc.Blocks[0].ID, ed.focusedBlockID)
	}
	ed.doc = nil
	ed.closeFindReplace()
}

func TestAuditA21ResolvedCommentsSuppressedAndThreadIDRewrite(t *testing.T) {
	p := &BlockNode{
		ID:   "p1",
		Type: "paragraph",
		Inlines: []InlineNode{{
			Type: "text",
			Text: "hello",
			Marks: []Mark{{
				Type:  "comment",
				Attrs: map[string]any{"threadId": "local-id"},
			}},
		}},
	}
	ed := New(contracts.BlockEditorDeps{})
	ed.doc = &DocumentAST{Blocks: []*BlockNode{p}}
	props := contracts.BlockEditorProps{
		CommentThreads: []model.CommentThread{
			{ID: "open-1", Scope: model.CommentScopeBlock, BlockID: "p1", Resolved: false},
			{ID: "res-1", Scope: model.CommentScopeBlock, BlockID: "p1", Resolved: true},
		},
	}
	if !ed.isOpenCommentThread("open-1", props) {
		t.Fatal("expected unresolved thread to be open")
	}
	if ed.isOpenCommentThread("res-1", props) {
		t.Fatal("expected resolved thread to be suppressed")
	}
	if ed.isVisibleCommentThread(props.CommentThreads[1], props) {
		t.Fatal("expected resolved thread hidden from visible comment threads")
	}

	ed.rewriteInlineCommentThreadID("p1", "local-id", "server-id", props)
	gotTID := attrStr(ed.doc.Blocks[0].Inlines[0].Marks[0].Attrs, "threadId")
	if gotTID != "server-id" {
		t.Fatalf("expected inline comment threadId rewritten to server-id, got %q", gotTID)
	}
}

func TestAuditA30AndA35Helpers(t *testing.T) {
	// "db" keyword must belong to collection (not taskList) and rank collection first.
	for _, cmd := range baseSlashCommands {
		if cmd.ID == "taskList" {
			for _, kw := range cmd.Keywords {
				if kw == "db" {
					t.Fatal("taskList must not declare the 'db' alias keyword")
				}
			}
		}
	}
	if got := FilterSlashCommands("db", nil); len(got) == 0 || got[0].ID != "collection" {
		t.Fatalf("expected 'db' to prioritize collection, got %+v", got)
	}
	// Full-width Chinese slash triggers slash menu.
	tm := DetectInlineTrigger("／biaoge", 7)
	if tm.Kind != TriggerSlash || tm.Query != "biaoge" {
		t.Fatalf("expected full-width slash TriggerSlash with query 'biaoge', got %+v", tm)
	}
	// Shared list drop hysteresis helper.
	i0 := &BlockNode{ID: "i0", Type: "listItem"}
	i1 := &BlockNode{ID: "i1", Type: "listItem"}
	list := &BlockNode{ID: "ul", Type: "bulletList", Children: []*BlockNode{i0, i1}}
	doc := &DocumentAST{Blocks: []*BlockNode{list}}
	if got := listItemDropSide(doc, &list.Children, "i0", 1, 10, 26); got != dropAfter {
		t.Fatalf("expected downward drag past 35%% (10/26) to yield dropAfter, got %v", got)
	}
	// Code language alias filter.
	if langs := filterSupportedCodeLanguages("ts"); len(langs) == 0 || langs[0].Value != "typescript" {
		t.Fatalf("expected 'ts' to match typescript first, got %+v", langs)
	}
	if langs := filterSupportedCodeLanguages("yml"); len(langs) == 0 || langs[0].Value != "yaml" {
		t.Fatalf("expected 'yml' to match yaml first, got %+v", langs)
	}
	// Block math syntax validation.
	if validateBlockMathLatex(`\frac{1}{2}`, nil) != "" {
		t.Fatal("expected valid LaTeX to report no error")
	}
	if validateBlockMathLatex(`\frac{1}{2`, nil) == "" {
		t.Fatal("expected unbalanced brace LaTeX to report error")
	}
	if validateBlockMathLatex(`\begin{aligned}x`, nil) == "" {
		t.Fatal("expected unclosed environment LaTeX to report error")
	}
	// Table sort (preserving header row), column alignment, and 1xN header-column no-op detection.
	tbl := NewTableBlock(3, 2)
	tbl.Children[0].Children[0].Children[0] = NewParagraphBlock("Name")
	tbl.Children[0].Children[1].Children[0] = NewParagraphBlock("Score")
	tbl.Children[1].Children[0].Children[0] = NewParagraphBlock("Beta")
	tbl.Children[1].Children[1].Children[0] = NewParagraphBlock("20")
	tbl.Children[2].Children[0].Children[0] = NewParagraphBlock("Alpha")
	tbl.Children[2].Children[1].Children[0] = NewParagraphBlock("3")
	if !SortTableByColumn(tbl, 1, true) {
		t.Fatal("expected numeric ascending sort to succeed")
	}
	if got := tbl.Children[0].Children[0].PlainText(); got != "Name" {
		t.Fatalf("header row moved during sort: got %q", got)
	}
	if got := tbl.Children[1].Children[1].PlainText(); got != "3" {
		t.Fatalf("expected numeric sort putting 3 before 20, got %q", got)
	}
	if !SetTableColumnAlign(tbl, 1, "right") || TableColumnAlign(tbl, 1) != "right" {
		t.Fatalf("expected column 1 alignment 'right', got %q", TableColumnAlign(tbl, 1))
	}
	oneRow := NewTableBlock(2, 3)
	oneRow.Children = oneRow.Children[:1]
	if toggleTableHeaderColumnChanged(oneRow) {
		t.Fatal("expected toggling header column on 1x3 header-row table to report no change")
	}
}
