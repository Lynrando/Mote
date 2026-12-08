package editor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestStage2ABlockHighlightRadiusParity(t *testing.T) {
	prev := theme.Surface()
	defer theme.SetSurface(prev)

	for _, preset := range []theme.SurfacePreset{theme.SurfaceGlass, theme.SurfaceMinimal} {
		theme.SetSurface(preset)
		tier1 := []string{"paragraph", "heading", "toggleHeading", "toggleBlock", "bulletList", "orderedList", "taskList", "blockquote", "columnList", "horizontalRule"}
		for _, typ := range tier1 {
			if got, want := blockHighlightRadius(&BlockNode{Type: typ}), design.SurfaceRadiusControl(); got != want {
				t.Errorf("[%s] tier-1 %s radius = %v, want %v", preset, typ, got, want)
			}
		}
		tier23 := []string{"callout", "codeBlock", "blockMath", "table", "moteImage", "moteAttachment", "customUnknownBlock"}
		for _, typ := range tier23 {
			if got, want := blockHighlightRadius(&BlockNode{Type: typ}), design.SurfaceRadiusBlock(); got != want {
				t.Errorf("[%s] tier-2/3 %s radius = %v, want %v", preset, typ, got, want)
			}
		}
		tier4 := []string{"htmlBlock", "moteWhiteboard", "moteCollection"}
		for _, typ := range tier4 {
			if got, want := blockHighlightRadius(&BlockNode{Type: typ}), design.SurfaceRadiusCard(); got != want {
				t.Errorf("[%s] tier-4 %s radius = %v, want %v", preset, typ, got, want)
			}
		}
	}
}

func TestStage2AMinimalDarkContrastAndUnfocusedCodeTheme(t *testing.T) {
	prevSurf := theme.Surface()
	defer theme.SetSurface(prevSurf)

	theme.SetSurface(theme.SurfaceMinimal)
	theme.WithDark(true, func() {
		wantFg := design.ColorBrandAccentForeground()
		rt := commentRichThemeCached(4, 4)
		if rt.Checkmark != wantFg {
			t.Fatalf("Minimal Dark comment checkbox Checkmark = %+v, want ColorBrandAccentForeground %+v", rt.Checkmark, wantFg)
		}
		unfoc := moteCodeTheme(false)
		if unfoc.ActiveLine == (ui.Color{}) || unfoc.ActiveLine.A != 0 {
			t.Fatalf("unfocused code theme ActiveLine must be transparent non-zero sentinel, got %+v", unfoc.ActiveLine)
		}
		if unfoc.MatchingBracket == (ui.Color{}) || unfoc.MatchingBracket.A != 0 {
			t.Fatalf("unfocused code theme MatchingBracket must be transparent non-zero sentinel, got %+v", unfoc.MatchingBracket)
		}
		foc := moteCodeTheme(true)
		if foc.ActiveLine != (ui.Color{}) || foc.MatchingBracket != (ui.Color{}) {
			t.Fatalf("focused code theme should allow mygoeditor defaults, got active=%+v bracket=%+v", foc.ActiveLine, foc.MatchingBracket)
		}
	})
}

func TestStage2ACombinedDrawOverSelectionAndBlockComment(t *testing.T) {
	cb := NewCodeBlock("go", "fmt.Println(1)")
	cb.SetAttr("id", "persisted-cb")
	tbl := NewTableBlock(2, 2)
	cellP := tbl.Children[0].Children[0].Children[0]
	cellP.SetAttr("id", "persisted-cell")
	tb := NewToggleBlock("Summary", true)
	sum, _ := tb.ToggleParts()
	sum.SetAttr("id", "persisted-sum")

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_cmt", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{cb, tbl, tb}}))
	cb, tbl, tb = ed.doc.Blocks[0], ed.doc.Blocks[1], ed.doc.Blocks[2]
	props := contracts.BlockEditorProps{
		NoteID:     "n_cmt",
		PaperWidth: contracts.WidthStandard,
		CommentThreads: []model.CommentThread{
			{ID: "th_cb", NoteID: "n_cmt", Scope: model.CommentScopeBlock, BlockID: "persisted-cb"},
			{ID: "th_tbl", NoteID: "n_cmt", Scope: model.CommentScopeBlock, BlockID: "persisted-cell"},
			{ID: "th_tb", NoteID: "n_cmt", Scope: model.CommentScopeBlock, BlockID: "persisted-sum"},
		},
		ActiveCommentThreadID: "th_cb",
	}
	ed.selectedBlockID = cb.ID

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	// Verify computeBlockCommentDecoration matches persisted ID, nested table cell ID, and toggle summary ID.
	if dec := ed.computeBlockCommentDecoration(cb, nil, 3, false, props); !dec.hasComment || !dec.active {
		t.Fatalf("expected active block comment on codeBlock, got %+v", dec)
	}
	if dec := ed.computeBlockCommentDecoration(tbl, nil, 3, false, props); !dec.hasComment {
		t.Fatalf("expected table block comment matched from inner cell paragraph, got %+v", dec)
	}
	if dec := ed.computeBlockCommentDecoration(tb, nil, 3, false, props); !dec.hasComment {
		t.Fatalf("expected toggleBlock comment matched from summary child[0], got %+v", dec)
	}
	if threads := ed.openThreadsForBlock(tbl, props); len(threads) != 1 || threads[0].ID != "th_tbl" {
		t.Fatalf("openThreadsForBlock(table) = %+v, want [th_tbl]", threads)
	}
}

func TestStage2ADestructiveTurnIntoBlockedAndConvertPreservation(t *testing.T) {
	blocked := []string{"moteImage", "moteAttachment", "moteWhiteboard", "moteCollection", "table", "blockMath", "horizontalRule", "htmlBlock"}
	for _, typ := range blocked {
		if isTurnIntoSupported(typ) {
			t.Errorf("isTurnIntoSupported(%q) = true, want false", typ)
		}
	}
	allowed := []string{"paragraph", "heading", "toggleHeading", "toggleBlock", "bulletList", "orderedList", "taskList", "blockquote", "callout", "codeBlock"}
	for _, typ := range allowed {
		if !isTurnIntoSupported(typ) {
			t.Errorf("isTurnIntoSupported(%q) = false, want true", typ)
		}
	}

	// Render block menu on moteImage -> "Turn into" must NOT appear.
	img := NewImageBlock("", nil, nil, "")
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_ti", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{img}}))
	img = ed.doc.Blocks[0]
	ed.blockMenuID = img.ID
	ed.blockMenuAnchorRect = ui.Rect{X: 60, Y: 60, W: 40, H: 24}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{NoteID: "n_ti", PaperWidth: contracts.WidthStandard})
	}, 900, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	if tt.HasText("Turn into") {
		t.Fatalf("expected Turn into hidden for moteImage; texts=%v", tt.Texts())
	}

	// ConvertBlock(codeBlock -> columns2) preserves intact codeBlock inside Column 0.
	cb := NewCodeBlock("rust", "fn main() {\n  println!(\"hi\");\n}")
	cb.SetAttr("id", "cb-keep-id")
	doc := &DocumentAST{Blocks: []*BlockNode{cb}}
	if _, ok := doc.ConvertBlock(cb.ID, "columns2"); !ok {
		t.Fatal("ConvertBlock codeBlock -> columns2 failed")
	}
	if doc.Blocks[0].Type != "columnList" {
		t.Fatalf("expected columnList, got %s", doc.Blocks[0].Type)
	}
	col0 := doc.Blocks[0].Children[0]
	if len(col0.Children) != 1 || col0.Children[0].Type != "codeBlock" || col0.Children[0].AttrString("language") != "rust" {
		t.Fatalf("expected intact rust codeBlock in column 0, got %+v", col0.Children)
	}
	if doc.Blocks[0].AttrString("id") != "cb-keep-id" {
		t.Fatalf("expected persisted Attrs[id] preserved on ConvertBlock, got %q", doc.Blocks[0].AttrString("id"))
	}

	// Nesting guard: disallow columns2 inside column, disallow table/callout/codeBlock inside tableCell.
	if _, ok := doc.ConvertBlock(col0.Children[0].ID, "columns2"); ok {
		t.Fatal("expected ConvertBlock(columns2) inside column to be rejected")
	}
	tbl := NewTableBlock(2, 2)
	cellP := tbl.Children[0].Children[0].Children[0]
	docTbl := &DocumentAST{Blocks: []*BlockNode{tbl}}
	for _, forbidden := range []string{"columns2", "table", "callout", "codeBlock", "mermaid"} {
		if _, ok := docTbl.ConvertBlock(cellP.ID, forbidden); ok {
			t.Errorf("expected ConvertBlock(%q) inside tableCell to be rejected", forbidden)
		}
	}

	// Callout hue preserved on ConvertBlock.
	co := &BlockNode{
		ID:       nextBlockID(),
		Type:     "callout",
		Attrs:    map[string]any{"variant": "tip", "emoji": "💡", "hue": "purple", "id": "co-id-1"},
		Children: []*BlockNode{NewParagraphBlock("Hello")},
	}
	docCo := &DocumentAST{Blocks: []*BlockNode{co}}
	if _, ok := docCo.ConvertBlock(co.ID, "callout"); !ok {
		t.Fatal("callout -> callout convert failed")
	}
	if got := docCo.Blocks[0].AttrString("hue"); got != "purple" {
		t.Fatalf("callout hue = %q, want purple", got)
	}
	if got := docCo.Blocks[0].AttrString("id"); got != "co-id-1" {
		t.Fatalf("callout id = %q, want co-id-1", got)
	}

	// Heading Backspace degrade preserves Attrs["id"].
	h := NewHeadingBlock(2, "Title")
	h.SetAttr("id", "h-keep")
	edH := New(contracts.BlockEditorDeps{})
	edH.SetDocument("n_hd", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{h}}))
	edH.handleBackspaceAtStart(edH.doc.Blocks[0], contracts.BlockEditorProps{NoteID: "n_hd"})
	if edH.doc.Blocks[0].Type != "paragraph" || edH.doc.Blocks[0].AttrString("id") != "h-keep" {
		t.Fatalf("heading backspace degrade got type=%q id=%q, want paragraph/h-keep", edH.doc.Blocks[0].Type, edH.doc.Blocks[0].AttrString("id"))
	}
}

func TestStage2AToggleSummarySlashRedirectAndEmptyToggleDropSafety(t *testing.T) {
	// 1. Toggle summary slash command redirects to toggle parent (never displaces slot 0 summary).
	tb := NewToggleHeadingBlock(2, "Section ", true)
	sum, body := tb.ToggleParts()
	body.Children = []*BlockNode{NewParagraphBlock("Keep child")}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_tog", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tb}}))
	sum, _ = ed.doc.Blocks[0].ToggleParts()
	props := contracts.BlockEditorProps{NoteID: "n_tog"}
	ed.slashMenu = slashMenuState{open: true, blockID: sum.ID, startRune: 0, endRune: 0}
	ed.executeSlashCommand(nil, SlashCommandItem{ID: "image"}, props)

	if ed.doc.Blocks[0].Type != "toggleHeading" {
		t.Fatalf("expected toggleHeading preserved at slot 0, got %s", ed.doc.Blocks[0].Type)
	}
	if s0, b0 := ed.doc.Blocks[0].ToggleParts(); s0 == nil || s0.Type != "toggleHeadingSummary" || b0 == nil || len(b0.Children) != 1 {
		t.Fatalf("toggle structure corrupted: children=%+v", ed.doc.Blocks[0].Children)
	}
	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[1].Type != "moteImage" {
		t.Fatalf("expected moteImage inserted after toggleHeading, got %d blocks (%v)", len(ed.doc.Blocks), ed.doc.Blocks)
	}

	// 2. Empty-toggle drop via MoveBlockIntoContainer wraps listItem & cleans up emptied source column.
	cl := NewColumnList(2)
	li := &BlockNode{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Bullet item")}}
	bl := &BlockNode{ID: nextBlockID(), Type: "bulletList", Children: []*BlockNode{li}}
	cl.Children[0].Children = []*BlockNode{bl}
	cl.Children[1].Children = []*BlockNode{NewParagraphBlock("Right col text")}
	emptyTog := NewToggleBlock("Bucket", true)
	_, emptyContent := emptyTog.ToggleParts()
	emptyContent.Children = nil

	doc := &DocumentAST{Blocks: []*BlockNode{cl, emptyTog}}
	// Ancestor into descendant must fail.
	if doc.MoveBlockIntoContainer(emptyTog.ID, emptyContent.ID) {
		t.Fatal("expected moving toggle into its own content to fail")
	}
	if !doc.MoveBlockIntoContainer(li.ID, emptyContent.ID) {
		t.Fatal("MoveBlockIntoContainer(listItem -> emptyToggle) failed")
	}
	if len(emptyContent.Children) != 1 || emptyContent.Children[0].Type != "bulletList" || len(emptyContent.Children[0].Children) != 1 {
		t.Fatalf("expected moved listItem wrapped in bulletList inside toggle, got %+v", emptyContent.Children)
	}
	if len(bl.Children) != 0 {
		t.Fatalf("expected original bulletList emptied")
	}
	// Dropping single child from col 0 cleans up emptied column & unwraps columnList!
	pSolo := NewParagraphBlock("Solo")
	cl2 := NewColumnList(2)
	cl2.Children[0].Children = []*BlockNode{pSolo}
	cl2.Children[1].Children = []*BlockNode{NewParagraphBlock("Survivor")}
	tog2 := NewToggleBlock("Drop here", true)
	_, c2 := tog2.ToggleParts()
	c2.Children = nil
	doc2 := &DocumentAST{Blocks: []*BlockNode{cl2, tog2}}
	if !doc2.MoveBlockIntoContainer(pSolo.ID, c2.ID) {
		t.Fatal("MoveBlockIntoContainer from column 0 failed")
	}
	if doc2.Blocks[0].Type == "columnList" {
		t.Fatalf("expected 1-remaining-column columnList to unwrap cleanly after move")
	}
}

func TestStage2ADuplicateStripsPersistedIDAndCommentMarks(t *testing.T) {
	p := &BlockNode{
		ID:    nextBlockID(),
		Type:  "paragraph",
		Attrs: map[string]any{"id": "block-persist-1"},
		Inlines: []InlineNode{
			{
				Type: "text",
				Text: "annotated",
				Marks: []Mark{
					{Type: "bold"},
					{Type: "comment", Attrs: map[string]any{"threadId": "th-1"}},
				},
			},
		},
	}
	doc := &DocumentAST{Blocks: []*BlockNode{p}}
	dupID, ok := doc.DuplicateBlock(p.ID)
	if !ok || dupID == p.ID {
		t.Fatalf("DuplicateBlock failed: ok=%v dupID=%q", ok, dupID)
	}
	dup := doc.Blocks[1]
	if got := dup.AttrString("id"); got != "" {
		t.Fatalf("duplicate still carries Attrs[id]=%q", got)
	}
	if p.AttrString("id") != "block-persist-1" {
		t.Fatalf("original lost Attrs[id]")
	}
	if len(dup.Inlines[0].Marks) != 1 || dup.Inlines[0].Marks[0].Type != "bold" {
		t.Fatalf("duplicate marks = %+v, want only [bold] (comment stripped)", dup.Inlines[0].Marks)
	}
	if len(p.Inlines[0].Marks) != 2 {
		t.Fatalf("original lost comment mark: %+v", p.Inlines[0].Marks)
	}
}

func TestStage2ATableTabUndoAndListMergeSublists(t *testing.T) {
	// 1. Table Tab flushes pending cell edit to history so Undo restores it.
	tbl := NewTableBlock(2, 2)
	c00 := tbl.Children[0].Children[0].Children[0]
	c00.Inlines = []InlineNode{{Type: "text", Text: "Before"}}
	ed := New(contracts.BlockEditorDeps{})
	props := contracts.BlockEditorProps{NoteID: "n_tbl_tab"}
	ed.lastProps = props
	ed.hasLastProps = true
	ed.SetDocument("n_tbl_tab", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tbl}}))
	cell00 := ed.doc.Blocks[0].Children[0].Children[0].Children[0]
	st := ed.getOrSyncRichState(cell00)
	origLen := st.doc.Text().Len()
	st.doc.Edit(func(edit *richtext.Edit) {
		edit.ReplaceString(0, origLen, "After", richtext.Attributes{})
	})
	ed.handleRichBlockKey(nil, cell00, st, ui.KeyTab, 0, props)
	if got := cell00.PlainText(); got != "After" {
		t.Fatalf("expected cell00 synced to After on Tab, got %q", got)
	}
	ed.Undo()
	if got := ed.doc.Blocks[0].Children[0].Children[0].Children[0].PlainText(); got != "Before" {
		t.Fatalf("expected Undo after Tab to restore 'Before', got %q", got)
	}

	// 2. List item merge on Backspace preserves nested sublists (and coalesces same-type sublists).
	sub1 := &BlockNode{ID: nextBlockID(), Type: "bulletList", Children: []*BlockNode{
		{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Sub A")}},
	}}
	sub2 := &BlockNode{ID: nextBlockID(), Type: "bulletList", Children: []*BlockNode{
		{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Sub B")}},
	}}
	item1 := &BlockNode{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("One"), sub1}}
	item2 := &BlockNode{ID: nextBlockID(), Type: "listItem", Children: []*BlockNode{NewParagraphBlock("Two"), sub2}}
	list := &BlockNode{ID: nextBlockID(), Type: "bulletList", Children: []*BlockNode{item1, item2}}
	edL := New(contracts.BlockEditorDeps{})
	edL.SetDocument("n_lm", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{list}}))
	p2 := edL.doc.Blocks[0].Children[1].Children[0]
	edL.handleBackspaceAtStart(p2, contracts.BlockEditorProps{NoteID: "n_lm"})
	if len(edL.doc.Blocks[0].Children) != 1 {
		t.Fatalf("expected 1 merged listItem, got %d", len(edL.doc.Blocks[0].Children))
	}
	mergedSub := edL.doc.Blocks[0].Children[0].Children[1]
	if mergedSub.Type != "bulletList" || len(mergedSub.Children) != 2 {
		t.Fatalf("expected coalesced 2-item sublist preserved on merge, got %+v", mergedSub)
	}
}

func TestStage2AFindReplaceHTMLAdvanceAndMetadataIndexing(t *testing.T) {
	htmlBlk := NewHTMLBlock("<p>target in html</p>")
	pBlk := NewParagraphBlock("target in para")
	imgBlk := NewImageBlock("sha_i", nil, nil, "target caption")
	attBlk := NewAttachmentBlock("sha_a", "target-spec.pdf", 120, "application/pdf")
	wbBlk := NewWhiteboardBlock("wb_1", "target board", 240)
	colBlk := NewCollectionBlock("col_1", "target collection")

	var lastToastKind string
	ed := New(contracts.BlockEditorDeps{})
	ed.SetOnToast(func(kind, title, detail string) { lastToastKind = kind })
	ed.SetDocument("n_fr", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{htmlBlk, pBlk, imgBlk, attBlk, wbBlk, colBlk},
	}))
	props := contracts.BlockEditorProps{NoteID: "n_fr"}
	ed.find = findReplaceState{open: true, withReplace: true, query: "target", replaceWith: "REPLACED"}
	ed.recomputeFindMatches()
	if len(ed.find.matches) != 6 {
		t.Fatalf("expected 6 matches across html/para/img/att/wb/col, got %d (%+v)", len(ed.find.matches), ed.find.matches)
	}
	// Current match is index 0 (htmlBlock) -> ReplaceCurrentMatch skips & advances instead of getting stuck!
	if replaced := ed.ReplaceCurrentMatch(props); replaced {
		t.Fatal("expected htmlBlock match not to be replaced inline")
	}
	if ed.find.Current != 1 {
		t.Fatalf("expected find.Current advanced to 1 after skipping htmlBlock, got %d", ed.find.Current)
	}
	if lastToastKind != "info" {
		t.Fatalf("expected info toast when skipping htmlBlock match, got %q", lastToastKind)
	}
	// Next ReplaceCurrentMatch replaces paragraph match cleanly.
	if replaced := ed.ReplaceCurrentMatch(props); !replaced {
		t.Fatal("expected paragraph match replaced")
	}
	if got := ed.doc.Blocks[1].PlainText(); got != "REPLACED in para" {
		t.Fatalf("paragraph text = %q, want 'REPLACED in para'", got)
	}
}

func TestStage2AAttachmentSelectOpenEmptyAndSlashCommand(t *testing.T) {
	openCount := 0
	pickCount := 0
	ed := New(contracts.BlockEditorDeps{})
	ed.SetOnOpenAttachment(func(sha, filename, mime string, action AttachmentAction) error {
		openCount++
		return nil
	})
	ed.SetOnPickAttachmentFile(func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error)) {
		pickCount++
		onPicked(&contracts.UploadedBlob{SHA256: "sha_new_att", SizeBytes: 512, MimeType: "text/plain"}, "notes.txt", nil)
	})

	attPop := NewAttachmentBlock("sha_pop", "zero.bin", 0, "application/octet-stream")
	attEmpty := NewAttachmentBlock("", "", 0, "")
	pSlash := NewParagraphBlock("")
	ed.SetDocument("n_att", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{attPop, attEmpty, pSlash}}))
	attPop = ed.doc.Blocks[0]
	props := contracts.BlockEditorProps{NoteID: "n_att", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	if tt.HasText("Untitled attachment") || tt.HasText("0 B") {
		t.Fatalf("expected empty attachment not to render 'Untitled attachment' and size=0 to omit '0 B'; texts=%v", tt.Texts())
	}
	if !tt.HasText("Attach a file…") {
		t.Fatalf("expected empty attachment CTA 'Attach a file…'; texts=%v", tt.Texts())
	}

	// 1× click on populated attachment in edit mode selects block without opening OS handler!
	if err := tt.Click("zero.bin"); err != nil {
		t.Fatalf("click zero.bin failed: %v", err)
	}
	tt.Frame()
	if ed.selectedBlockID != attPop.ID {
		t.Fatalf("expected 1× click to select attPop %q, got %q", attPop.ID, ed.selectedBlockID)
	}
	if openCount != 0 {
		t.Fatalf("expected 1× click in edit mode NOT to open attachment, got openCount=%d", openCount)
	}

	// /attachment slash command inserts attachment block & invokes SetOnPickAttachmentFile.
	items := FilterSlashCommands("file", nil)
	foundAtt := false
	for _, it := range items {
		if it.ID == "attachment" {
			foundAtt = true
			break
		}
	}
	if !foundAtt {
		t.Fatalf("expected /attachment matched by query 'file', got %+v", items)
	}
	ed.slashMenu = slashMenuState{open: true, blockID: ed.doc.Blocks[2].ID}
	ed.executeSlashCommand(nil, SlashCommandItem{ID: "attachment"}, props)
	if pickCount != 1 {
		t.Fatalf("expected attachment picker called once, got %d", pickCount)
	}
	if ed.doc.Blocks[2].Type != "moteAttachment" || ed.doc.Blocks[2].AttrString("sha256") != "sha_new_att" || ed.doc.Blocks[2].AttrString("filename") != "notes.txt" {
		t.Fatalf("unexpected /attachment block: %+v", ed.doc.Blocks[2])
	}
}

func TestStage2AColumnPaperInnerWClampingAndCapabilities(t *testing.T) {
	// 1. Column curPaperInnerW narrows & imageBlockMaxWidth clamps inside columns.
	ed := New(contracts.BlockEditorDeps{})
	props := contracts.BlockEditorProps{NoteID: "n_colw", PaperWidth: 740}
	ed.curPaperInnerW = 300
	if got := ed.imageBlockMaxWidth(props, 700); got != 300 {
		t.Fatalf("imageBlockMaxWidth with curPaperInnerW=300 got %v, want 300", got)
	}
	if got := ed.imageBlockMaxWidth(props, 210); got != 210 {
		t.Fatalf("imageBlockMaxWidth with narrower containerW=210 got %v, want 210", got)
	}

	// 2. DisableComments & DisableWorkspaceEmbeds + callback error toasts (no fake col_local/wb_local on error).
	var toasts []string
	edCap := New(contracts.BlockEditorDeps{
		OnCreateCollection: func() (string, string, error) { return "", "", errors.New("col boom") },
		OnCreateWhiteboard: func() (string, string, error) { return "", "", errors.New("wb boom") },
		OnCreateAndLink:    func(string) (string, string, error) { return "", "", errors.New("note boom") },
		OnCreateComment:    func(string, noteops.CreateCommentInput) (*model.CommentThread, error) { return nil, errors.New("cmt boom") },
	})
	edCap.SetOnToast(func(kind, title, detail string) {
		toasts = append(toasts, kind+":"+title)
	})
	p := NewParagraphBlock("hello")
	edCap.SetDocument("n_cap", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{p}}))
	p = edCap.doc.Blocks[0]
	disProps := contracts.BlockEditorProps{
		NoteID:                 "n_cap",
		PaperWidth:             contracts.WidthStandard,
		DisableComments:        true,
		DisableWorkspaceEmbeds: true,
	}
	edCap.focusedBlockID = p.ID
	if edCap.OpenSelectionOrBlockComment(disProps) {
		t.Fatal("expected OpenSelectionOrBlockComment blocked when DisableComments=true")
	}
	edCap.slashMenu = slashMenuState{open: true, blockID: p.ID}
	for _, it := range edCap.filteredSlashCommands(disProps) {
		if it.ID == "collection" || it.ID == "whiteboard" || it.ID == "tag" {
			t.Fatalf("workspace slash item %q leaked when DisableWorkspaceEmbeds=true", it.ID)
		}
	}

	enProps := contracts.BlockEditorProps{NoteID: "n_cap", PaperWidth: contracts.WidthStandard}
	edCap.slashMenu = slashMenuState{open: true, blockID: p.ID}
	edCap.executeSlashCommand(nil, SlashCommandItem{ID: "collection"}, enProps)
	edCap.slashMenu = slashMenuState{open: true, blockID: p.ID}
	edCap.executeSlashCommand(nil, SlashCommandItem{ID: "whiteboard"}, enProps)
	edCap.createAndInsertNoteLink("Broken", enProps)
	if len(edCap.doc.Blocks) != 1 || edCap.doc.Blocks[0].Type != "paragraph" {
		t.Fatalf("expected no fake col_local/wb_local inserted on callback errors, got %+v", edCap.doc.Blocks)
	}
	if len(toasts) < 3 {
		t.Fatalf("expected 3 error toasts for collection/whiteboard/note errors, got %v", toasts)
	}

	// 3. English weekdays in filterMentionDateItems.
	items := filterMentionDateItems("weekday", true, time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	if len(items) == 0 || items[0].preview != "Monday" {
		t.Fatalf("expected English weekday 'Monday', got %+v", items)
	}

	// 4. Dropped image file populates selected empty moteImage in place & bad path toasts error.
	tmpFile := filepath.Join(t.TempDir(), "pic.png")
	if err := os.WriteFile(tmpFile, []byte{0x89, 'P', 'N', 'G'}, 0o600); err != nil {
		t.Fatal(err)
	}
	var dropToasts []string
	edDrop := New(contracts.BlockEditorDeps{
		OnUploadBlob: func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
			return &contracts.UploadedBlob{SHA256: "sha_dropped", MimeType: "image/png", SizeBytes: int64(len(data))}, nil
		},
	})
	edDrop.SetOnToast(func(kind, title, detail string) { dropToasts = append(dropToasts, kind+":"+title) })
	emptyImg := NewImageBlock("", nil, nil, "")
	edDrop.SetDocument("n_drop", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{emptyImg}}))
	emptyImg = edDrop.doc.Blocks[0]
	edDrop.selectedBlockID = emptyImg.ID
	edDrop.handleDroppedFiles([]string{"/nonexistent/path/missing.png", tmpFile}, contracts.BlockEditorProps{NoteID: "n_drop"})
	if len(edDrop.doc.Blocks) != 1 || edDrop.doc.Blocks[0].AttrString("sha256") != "sha_dropped" {
		t.Fatalf("expected dropped image to populate selected empty moteImage in place, got %d blocks (%+v)", len(edDrop.doc.Blocks), edDrop.doc.Blocks)
	}
	if len(dropToasts) == 0 || !strings.HasPrefix(dropToasts[0], "error:") {
		t.Fatalf("expected error toast for unreadable dropped file, got %v", dropToasts)
	}
}

func TestStage2AToastUndoBlankTailAndMarqueeCommentGuard(t *testing.T) {
	var deletedLabels []string
	ed := New(contracts.BlockEditorDeps{
		OnBlockDeleted: func(label string, undo func()) { deletedLabels = append(deletedLabels, label) },
	})
	props := contracts.BlockEditorProps{NoteID: "n_tu"}
	tbl := NewTableBlock(2, 2)
	p1 := NewParagraphBlock("A")
	p2 := NewParagraphBlock("B")
	cb := NewCodeBlock("go", "x := 1")
	ed.SetDocument("n_tu", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tbl, p1, p2, cb}}))

	// deleteWholeTable emits OnBlockDeleted.
	ed.deleteWholeTable(ed.doc.Blocks[0], props)
	// deleteSelectedBlocks emits OnBlockDeleted.
	ed.selectedBlockIDs = map[string]bool{ed.doc.Blocks[0].ID: true, ed.doc.Blocks[1].ID: true}
	ed.deleteSelectedBlocks(props)
	if len(deletedLabels) != 2 || deletedLabels[0] != "Table" || deletedLabels[1] != "2 blocks" {
		t.Fatalf("deletedLabels = %v, want [Table, '2 blocks']", deletedLabels)
	}

	// Trailing codeBlock blank-tail click appends a new paragraph.
	if ed.doc.Blocks[len(ed.doc.Blocks)-1].Type != "codeBlock" {
		t.Fatalf("expected trailing codeBlock, got %s", ed.doc.Blocks[len(ed.doc.Blocks)-1].Type)
	}
	ed.focusTrailingEditableBlock(props)
	if got := ed.doc.Blocks[len(ed.doc.Blocks)-1].Type; got != "paragraph" {
		t.Fatalf("expected trailing paragraph appended below codeBlock, got %s", got)
	}

	// Marquee selection without focused/selected block does not silently comment on Blocks[0].
	ed.focusedBlockID = ""
	ed.selectedBlockID = ""
	ed.selectedBlockIDs = map[string]bool{ed.doc.Blocks[0].ID: true}
	if ed.OpenSelectionOrBlockComment(props) {
		t.Fatal("expected OpenSelectionOrBlockComment to return false during marquee selection")
	}

	// Selected block anchors comment composer to selectedBlockAnchorRect.
	ed.selectedBlockIDs = nil
	ed.selectedBlockID = ed.doc.Blocks[0].ID
	ed.selectedBlockAnchorRect = ui.Rect{X: 250, Y: 380, W: 400, H: 80}
	if !ed.OpenSelectionOrBlockComment(props) {
		t.Fatal("expected OpenSelectionOrBlockComment to open for selectedBlockID")
	}
	if ed.commentPop.anchorRect.Y != 380 || ed.commentPop.anchorRect.X != 250 {
		t.Fatalf("commentPop.anchorRect = %+v, want X=250 Y=380", ed.commentPop.anchorRect)
	}

	// ScrollToCommentThread in ReadOnly must NOT call OnChange when expanding a collapsed toggle.
	changes := 0
	tog := NewToggleBlock("Collapsed", false)
	_, body := tog.ToggleParts()
	child := NewParagraphBlock("inside")
	child.SetAttr("id", "child-ro")
	body.Children = []*BlockNode{child}
	edRO := New(contracts.BlockEditorDeps{})
	edRO.lastProps = contracts.BlockEditorProps{
		NoteID:   "n_ro",
		ReadOnly: true,
		OnChange: func(contracts.EditorChange) { changes++ },
	}
	edRO.hasLastProps = true
	edRO.SetDocument("n_ro", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tog}}))
	edRO.ScrollToCommentThread("th_ro", "child-ro", false)
	if changes != 0 {
		t.Fatalf("expected ScrollToCommentThread in ReadOnly not to emit OnChange, got %d", changes)
	}
}
