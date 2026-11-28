package editor

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestIssue26NotionBubbleMenuEquationLinkNoteAndTurnInto(t *testing.T) {
	deps := contracts.BlockEditorDeps{
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{
				{ID: "note_spec", Title: "Architecture Spec", FolderPath: "Engineering"},
				{ID: "note_road", Title: "Product Roadmap", FolderPath: "Product"},
			}
		},
	}

	pTop := NewParagraphBlock("Spacer line at top of document so paragraph two has vertical room above")
	pMain := NewParagraphBlock("Calculate E = mc^2 and reference docs or visit site today")
	bList := NewBulletListBlock("Bullet alpha", "Bullet beta")
	tList := NewTaskListBlock(false, "Todo check item")
	tH2 := NewToggleHeadingBlock(2, "Collapsible H2", true)

	doc := &DocumentAST{
		Blocks: []*BlockNode{pTop, pMain, bList, tList, tH2},
	}
	ed := New(deps)
	ed.SetDocument("n_issue26_bubble", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue26_bubble",
		PaperWidth: contracts.WidthStandard,
	}

	const winW, winH = 1040, 720
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, winW, winH, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	mainBlk := ed.doc.Blocks[1]
	stMain := ed.getOrSyncRichState(mainBlk)

	// 1. Select "E = mc^2" (runes [10, 18]) in pMain -> verify full Notion Bubble Menu & geometry!
	ed.focusedBlockID = mainBlk.ID
	ed.requestFocusBlockID = mainBlk.ID
	tt.Frame()
	stMain.doc.SetSelection(10, 18)
	tt.Frame()

	for _, wantAccess := range []string{
		"Text",
		"Bold",
		"Italic",
		"Underline",
		"Strikethrough",
		"Inline code",
		"Inline equation",
		"Link",
		"Color",
	} {
		if _, ok := tt.Access(wantAccess); !ok {
			t.Fatalf("expected Bubble Menu action %q in accessibility tree; got %+v", wantAccess, tt.AccessAll())
		}
	}

	// Verify Bubble Menu sits above pMain selection without overlapping pMain and stays clamped within window bounds!
	turnAcc, _ := tt.Access("Text")
	colorAcc, _ := tt.Access("Color")
	pMainRect, okPMain := findAccessBlock(tt, "paragraph", 1)
	if !okPMain {
		t.Fatalf("expected pMain paragraph rect in accessibility tree")
	}
	if turnAcc.Bounds.Y+turnAcc.Bounds.H > pMainRect.Y {
		t.Fatalf("expected Bubble Menu above selected line (btnBottom=%.1f <= lineTop=%.1f)",
			turnAcc.Bounds.Y+turnAcc.Bounds.H, pMainRect.Y)
	}
	if turnAcc.Bounds.X < design.MenuEdge || colorAcc.Bounds.X+colorAcc.Bounds.W > winW-design.MenuEdge {
		t.Fatalf("expected Bubble Menu clamped inside window [%v..%v], got left=%.1f right=%.1f",
			design.MenuEdge, winW-design.MenuEdge, turnAcc.Bounds.X, colorAcc.Bounds.X+colorAcc.Bounds.W)
	}

	// 2. Click "Inline equation" -> wraps selected "E = mc^2" into inlineMath & opens inline-math-popover focused!
	if err := tt.Click("Inline equation"); err != nil {
		t.Fatalf("click 'Inline equation' failed: %v", err)
	}
	tt.Frame()

	if ed.inlineMathEditBlockID != mainBlk.ID {
		t.Fatalf("expected inline-math-popover open for %s, got %q", mainBlk.ID, ed.inlineMathEditBlockID)
	}
	if !tt.HasText("Done") {
		t.Fatalf("expected 'Done' button in inline-math-popover; texts=%v", tt.Texts())
	}

	foundMath := false
	for _, in := range mainBlk.Inlines {
		if in.Type == "inlineMath" && attrStr(in.Attrs, "latex") == "E = mc^2" {
			foundMath = true
			break
		}
	}
	if !foundMath {
		t.Fatalf("expected inlineMath with latex='E = mc^2', got inlines=%+v", mainBlk.Inlines)
	}

	// Close inline-math-popover via Done, then verify Undo restores plain text!
	if err := tt.Click("Done"); err != nil {
		t.Fatalf("click 'Done' in inline-math-popover failed: %v", err)
	}
	tt.Frame()
	if ed.inlineMathEditBlockID != "" {
		t.Fatalf("expected inline-math-popover closed after clicking Done")
	}

	ed.Undo()
	tt.Frame()
	for _, in := range ed.doc.Blocks[1].Inlines {
		if in.Type == "inlineMath" {
			t.Fatalf("expected Undo() to revert inlineMath back to plain text, got %+v", ed.doc.Blocks[1].Inlines)
		}
	}
	ed.Redo()
	tt.Frame()

	// 3. Select "docs" in pMain -> click "Link" -> filter & click workspace note "Architecture Spec" -> creates resolved noteLink!
	mainBlk = ed.doc.Blocks[1]
	stMain = ed.getOrSyncRichState(mainBlk)
	plainNow := stMain.doc.Text().String()
	docsStart := len([]rune(plainNow[:strings.Index(plainNow, "docs")]))
	docsEnd := docsStart + 4

	ed.focusedBlockID = mainBlk.ID
	ed.requestFocusBlockID = mainBlk.ID
	stMain.doc.SetSelection(docsStart, docsEnd)
	tt.Frame()

	if err := tt.Click("Link"); err != nil {
		t.Fatalf("click 'Link' in Bubble Menu failed: %v", err)
	}
	tt.Frame()

	if !tt.HasText("Architecture Spec") || !tt.HasText("Product Roadmap") {
		t.Fatalf("expected workspace notes listed in tb-link-menu; texts=%v", tt.Texts())
	}
	// Type query to live-filter notes!
	tt.Type("Arch")
	tt.Frame()
	if !tt.HasText("Architecture Spec") || tt.HasText("Product Roadmap") {
		t.Fatalf("expected live note filter for 'Arch' to keep only 'Architecture Spec'; texts=%v", tt.Texts())
	}
	if err := tt.Click("Architecture Spec"); err != nil {
		t.Fatalf("click 'Architecture Spec' in tb-link-menu failed: %v", err)
	}
	tt.Frame()

	var foundNoteLink bool
	for _, in := range mainBlk.Inlines {
		if in.Type == "noteLink" && attrStr(in.Attrs, "targetId") == "note_spec" && attrStr(in.Attrs, "label") == "Architecture Spec" {
			foundNoteLink = true
			break
		}
	}
	if !foundNoteLink {
		t.Fatalf("expected resolved noteLink to 'note_spec' ('Architecture Spec'), got inlines=%+v", mainBlk.Inlines)
	}

	// 4. Select "site" -> apply standard https:// URL link, then re-open Link -> verify "Remove link" clears it!
	plainNow = stMain.doc.Text().String()
	siteStart := len([]rune(plainNow[:strings.Index(plainNow, "site")]))
	siteEnd := siteStart + 4
	stMain.doc.SetSelection(siteStart, siteEnd)
	tt.Frame()

	if err := tt.Click("Link"); err != nil {
		t.Fatalf("click 'Link' for URL failed: %v", err)
	}
	tt.Frame()
	tt.Type("https://example.com/docs")
	tt.Frame()
	if err := tt.Click("Apply"); err != nil {
		t.Fatalf("click 'Apply' in tb-link-menu failed: %v", err)
	}
	tt.Frame()
	if !strings.Contains(string(ed.GetDocumentJSON()), `"href":"https://example.com/docs"`) {
		t.Fatalf("expected URL link persisted in JSON, got %s", string(ed.GetDocumentJSON()))
	}

	// Re-select "site" -> open Link -> click "Remove link"
	stMain.doc.SetSelection(siteStart, siteEnd)
	tt.Frame()
	if err := tt.Click("Link"); err != nil {
		t.Fatalf("re-open 'Link' failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Remove link") {
		t.Fatalf("expected 'Remove link' when fmtState.Link != ''; texts=%v", tt.Texts())
	}
	if err := tt.Click("Remove link"); err != nil {
		t.Fatalf("click 'Remove link' failed: %v", err)
	}
	tt.Frame()
	if strings.Contains(string(ed.GetDocumentJSON()), `"href":"https://example.com/docs"`) {
		t.Fatalf("expected 'Remove link' to remove URL mark, got %s", string(ed.GetDocumentJSON()))
	}

	// 5. Verify Turn-into trigger labels across Bulleted list, To-do, Toggle H2, and converting a single listItem!
	todoPara := ed.doc.Blocks[3].Children[0].Children[0]
	ed.focusedBlockID = todoPara.ID
	ed.requestFocusBlockID = todoPara.ID
	stTodo := ed.getOrSyncRichState(todoPara)
	stTodo.doc.SetSelection(0, 4)
	tt.Frame()
	if _, ok := tt.Access("To-do"); !ok {
		t.Fatalf("expected Bubble Menu Turn-into label 'To-do' on taskItem; texts=%v", tt.Texts())
	}

	sumH2, _ := ed.doc.Blocks[4].ToggleParts()
	ed.focusedBlockID = sumH2.ID
	ed.requestFocusBlockID = sumH2.ID
	stH2 := ed.getOrSyncRichState(sumH2)
	stH2.doc.SetSelection(0, 5)
	tt.Frame()
	if _, ok := tt.Access("Toggle H2"); !ok {
		t.Fatalf("expected Bubble Menu Turn-into label 'Toggle H2' on toggleHeading(2); texts=%v", tt.Texts())
	}

	bullet2Para := ed.doc.Blocks[2].Children[1].Children[0]
	ed.focusedBlockID = bullet2Para.ID
	ed.requestFocusBlockID = bullet2Para.ID
	stB2 := ed.getOrSyncRichState(bullet2Para)
	stB2.doc.SetSelection(0, 6)
	tt.Frame()
	if err := tt.Click("Bulleted list"); err != nil {
		t.Fatalf("expected clickable 'Bulleted list' Turn-into trigger on bullet item: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Heading 2"); err != nil {
		t.Fatalf("click 'Heading 2' in Turn-into menu failed: %v", err)
	}
	tt.Frame()
	if ed.doc.Blocks[2].Type != "bulletList" || len(ed.doc.Blocks[2].Children) != 1 ||
		ed.doc.Blocks[3].Type != "heading" || ed.doc.Blocks[3].HeadingLevel() != 2 || ed.doc.Blocks[3].PlainText() != "Bullet beta" {
		t.Fatalf("expected 2nd bullet item cleanly converted to H2 after 1-item bulletList; blocks[2]=%+v blocks[3]=%+v",
			ed.doc.Blocks[2], ed.doc.Blocks[3])
	}
}

func TestIssue26TabIndentOutdentAndInlineFormattingShortcuts(t *testing.T) {
	// 1. BulletList Tab / Shift+Tab / Shift+Tab / Undo step-by-step
	bList := NewBulletListBlock("First bullet", "Second bullet", "Third bullet")
	doc := &DocumentAST{Blocks: []*BlockNode{bList}}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue26_tab", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue26_tab",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Tab on 1st item is a clean no-op that never loses focus
	p0 := ed.doc.Blocks[0].Children[0].Children[0]
	st0 := ed.getOrSyncRichState(p0)
	st0.doc.SetSelection(2, 2)
	ed.focusedBlockID = p0.ID
	ed.requestFocusBlockID = p0.ID
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(ed.doc.Blocks[0].Children) != 3 || ed.focusedBlockID != p0.ID {
		t.Fatalf("expected Tab on item 0 to be a no-op keeping focus; children=%d focus=%s",
			len(ed.doc.Blocks[0].Children), ed.focusedBlockID)
	}

	// Focus 2nd item ("Second bullet") at caret offset 3, press Tab -> nests under item 0!
	p1 := ed.doc.Blocks[0].Children[1].Children[0]
	p1ID := p1.ID
	st1 := ed.getOrSyncRichState(p1)
	st1.doc.SetSelection(3, 3)
	ed.focusedBlockID = p1ID
	ed.requestFocusBlockID = p1ID
	tt.Frame()

	tt.Key(0, ui.KeyTab)
	tt.Frame()

	rootList := ed.doc.Blocks[0]
	if len(rootList.Children) != 2 {
		t.Fatalf("expected 2 top-level bullet items after nesting item 1, got %d", len(rootList.Children))
	}
	item0 := rootList.Children[0]
	if len(item0.Children) != 2 || item0.Children[1].Type != "bulletList" || len(item0.Children[1].Children) != 1 {
		t.Fatalf("expected nested bulletList with 1 item inside item 0, got %+v", item0.Children)
	}
	if ed.focusedBlockID != p1ID {
		t.Fatalf("expected focus preserved on %s after Tab indent, got %s", p1ID, ed.focusedBlockID)
	}
	a, z := ed.richStates[p1ID].doc.Selection()
	if a != 3 || z != 3 {
		t.Fatalf("expected caret (3, 3) preserved after Tab indent, got (%d, %d)", a, z)
	}

	// Also indent "Third bullet" so item0's nested list has ["Second bullet", "Third bullet"],
	// then Shift+Tab on "Second bullet" -> lifts "Second bullet" back out AND moves trailing "Third bullet" under "Second bullet"!
	p2 := rootList.Children[1].Children[0]
	st2 := ed.getOrSyncRichState(p2)
	st2.doc.SetSelection(1, 1)
	ed.focusedBlockID = p2.ID
	ed.requestFocusBlockID = p2.ID
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(item0.Children[1].Children) != 2 {
		t.Fatalf("expected 2 nested items under item 0, got %d", len(item0.Children[1].Children))
	}

	// Focus "Second bullet" again and press Shift+Tab -> lifts out to top-level item 1 (with "Third bullet" nested inside it)!
	ed.focusedBlockID = p1ID
	ed.requestFocusBlockID = p1ID
	ed.richStates[p1ID].doc.SetSelection(3, 3)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()

	rootList = ed.doc.Blocks[0]
	if len(rootList.Children) != 2 || len(rootList.Children[0].Children) != 1 {
		t.Fatalf("expected item 1 lifted out to rootList and empty sublist cleaned from item 0; rootList=%+v", rootList.Children)
	}
	liftedItem := rootList.Children[1]
	if liftedItem.Children[0].ID != p1ID || len(liftedItem.Children) != 2 || liftedItem.Children[1].Type != "bulletList" {
		t.Fatalf("expected trailing nested sibling attached as child list of lifted item, got %+v", liftedItem.Children)
	}
	if a, z = ed.richStates[p1ID].doc.Selection(); a != 3 || z != 3 || ed.focusedBlockID != p1ID {
		t.Fatalf("expected focus & caret (3,3) preserved after Shift+Tab lift, got focus=%s sel=(%d,%d)", ed.focusedBlockID, a, z)
	}

	// Press Shift+Tab a second time on top-level "Second bullet" -> unwraps to normal paragraph!
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if len(ed.doc.Blocks) < 2 || ed.doc.Blocks[1].Type != "paragraph" || ed.doc.Blocks[1].PlainText() != "Second bullet" {
		t.Fatalf("expected 2nd Shift+Tab to unwrap 'Second bullet' into top-level paragraph; blocks=%+v", ed.doc.Blocks)
	}
	if a, z = ed.richStates[ed.doc.Blocks[1].ID].doc.Selection(); a != 3 || z != 3 {
		t.Fatalf("expected caret (3,3) preserved on unwrapped paragraph, got (%d,%d)", a, z)
	}

	// Verify Undo() reverses each step cleanly!
	ed.Undo() // reverses unwrap -> back to lifted item in rootList
	tt.Frame()
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "bulletList" || len(ed.doc.Blocks[0].Children) != 2 {
		t.Fatalf("Undo 1 failed: expected 2-item root bulletList, got %+v", ed.doc.Blocks)
	}
	ed.Undo() // reverses lift -> back to 2 nested items under item 0
	tt.Frame()
	if len(ed.doc.Blocks[0].Children) != 1 || len(ed.doc.Blocks[0].Children[0].Children[1].Children) != 2 {
		t.Fatalf("Undo 2 failed: expected 2 nested items under item 0")
	}
	ed.Undo() // reverses indent of Third bullet
	ed.Undo() // reverses indent of Second bullet -> back to 3 flat items!
	tt.Frame()
	if len(ed.doc.Blocks[0].Children) != 3 {
		t.Fatalf("Undo 4 failed: expected original 3 flat bullet items, got %d", len(ed.doc.Blocks[0].Children))
	}

	// 2. TaskList Tab / Shift+Tab / Shift+Tab
	tl := &BlockNode{
		ID:   nextBlockID(),
		Type: "taskList",
		Children: []*BlockNode{
			{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": false}, Children: []*BlockNode{NewParagraphBlock("Task 1")}},
			{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": true}, Children: []*BlockNode{NewParagraphBlock("Task 2")}},
		},
	}
	toggle := NewToggleBlock("Open toggle", true)
	afterToggle := NewParagraphBlock("Indent me into toggle")
	ed.SetDocument("n_issue26_task", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tl, toggle, afterToggle}}))
	props.NoteID = "n_issue26_task"
	tt.Frame()

	tp2 := ed.doc.Blocks[0].Children[1].Children[0]
	ed.focusedBlockID = tp2.ID
	ed.requestFocusBlockID = tp2.ID
	ed.getOrSyncRichState(tp2).doc.SetSelection(4, 4)
	tt.Frame()

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(ed.doc.Blocks[0].Children) != 1 || ed.doc.Blocks[0].Children[0].Children[1].Type != "taskList" {
		t.Fatalf("expected Task 2 nested inside child taskList under Task 1, got %+v", ed.doc.Blocks[0].Children[0].Children)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if len(ed.doc.Blocks[0].Children) != 2 || !ed.doc.Blocks[0].Children[1].AttrBool("checked", false) {
		t.Fatalf("expected Shift+Tab to lift Task 2 back out preserving checked=true")
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if ed.doc.Blocks[1].Type != "paragraph" || ed.doc.Blocks[1].PlainText() != "Task 2" {
		t.Fatalf("expected 2nd Shift+Tab on Task 2 to unwrap to paragraph, got %+v", ed.doc.Blocks[1])
	}

	// 3. Tab on paragraph after open toggle indents into toggle; Shift+Tab lifts back out!
	pToggleCandidate := ed.doc.Blocks[3]
	ed.focusedBlockID = pToggleCandidate.ID
	ed.requestFocusBlockID = pToggleCandidate.ID
	ed.getOrSyncRichState(pToggleCandidate).doc.SetSelection(6, 6)
	tt.Frame()

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	_, togContent := ed.doc.Blocks[2].ToggleParts()
	if len(ed.doc.Blocks) != 3 || len(togContent.Children) != 1 || togContent.Children[0].ID != pToggleCandidate.ID {
		t.Fatalf("expected Tab after open toggle to move paragraph into toggleHeadingContent")
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if len(ed.doc.Blocks) != 4 || ed.doc.Blocks[3].ID != pToggleCandidate.ID || len(togContent.Children) != 0 {
		t.Fatalf("expected Shift+Tab inside toggleHeadingContent to lift paragraph out after toggle")
	}

	// 4. Inline formatting shortcuts: ⌘E (code), ⌘⇧S (strike), ⌘⇧E (inlineMath)
	stCand := ed.getOrSyncRichState(pToggleCandidate)
	stCand.doc.SetSelection(0, 6) // "Indent"
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyE)
	tt.Frame()
	if !strings.Contains(string(ed.GetDocumentJSON()), `"type":"code"`) {
		t.Fatalf("expected ⌘E to toggle inline code mark, got %s", string(ed.GetDocumentJSON()))
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyS)
	tt.Frame()
	if !strings.Contains(string(ed.GetDocumentJSON()), `"type":"strike"`) {
		t.Fatalf("expected ⌘⇧S to toggle strike mark, got %s", string(ed.GetDocumentJSON()))
	}
	stCand.doc.SetSelection(7, 9) // "me"
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	tt.Frame()
	if ed.inlineMathEditBlockID != pToggleCandidate.ID || !strings.Contains(string(ed.GetDocumentJSON()), `"type":"inlineMath"`) {
		t.Fatalf("expected ⌘⇧E to convert selection to inlineMath and open popover")
	}
}

func TestIssue26EnterExitsBlockquoteCalloutAndToggleCleanly(t *testing.T) {
	bq := &BlockNode{
		ID:   nextBlockID(),
		Type: "blockquote",
		Children: []*BlockNode{
			NewParagraphBlock("Quoted wisdom"),
			NewParagraphBlock(""),
		},
	}
	co := &BlockNode{
		ID:    nextBlockID(),
		Type:  "callout",
		Attrs: map[string]any{"variant": "info", "emoji": "ℹ️"},
		Children: []*BlockNode{
			NewParagraphBlock("Callout note"),
			NewParagraphBlock(""),
		},
	}
	tog := NewToggleHeadingBlock(2, "Toggle section", true)
	_, togBody := tog.ToggleParts()
	togBody.Children = []*BlockNode{
		NewParagraphBlock("Inside toggle"),
		NewParagraphBlock(""),
	}

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue26_enter", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{bq, co, tog}}))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue26_enter",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 680, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Enter on empty trailing paragraph inside blockquote -> removes trailing empty child & focuses new sibling paragraph below blockquote!
	bqEmpty := ed.doc.Blocks[0].Children[1]
	ed.focusedBlockID = bqEmpty.ID
	ed.requestFocusBlockID = bqEmpty.ID
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if len(ed.doc.Blocks[0].Children) != 1 || ed.doc.Blocks[0].Children[0].PlainText() != "Quoted wisdom" {
		t.Fatalf("expected blockquote to retain only 'Quoted wisdom', got %+v", ed.doc.Blocks[0].Children)
	}
	if ed.doc.Blocks[1].Type != "paragraph" || ed.focusedBlockID != ed.doc.Blocks[1].ID {
		t.Fatalf("expected new focused sibling paragraph immediately after blockquote; blocks[1]=%+v focus=%s",
			ed.doc.Blocks[1], ed.focusedBlockID)
	}

	// 2. Enter on empty trailing paragraph inside callout -> removes trailing empty child & focuses new sibling paragraph below callout!
	coNode := ed.doc.Blocks[2]
	coEmpty := coNode.Children[1]
	ed.focusedBlockID = coEmpty.ID
	ed.requestFocusBlockID = coEmpty.ID
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if len(coNode.Children) != 1 || coNode.Children[0].PlainText() != "Callout note" {
		t.Fatalf("expected callout to retain only 'Callout note', got %+v", coNode.Children)
	}
	if ed.doc.Blocks[3].Type != "paragraph" || ed.focusedBlockID != ed.doc.Blocks[3].ID {
		t.Fatalf("expected new focused sibling paragraph immediately after callout; blocks[3]=%+v focus=%s",
			ed.doc.Blocks[3], ed.focusedBlockID)
	}

	// 3. Enter on empty trailing paragraph inside toggleHeadingContent -> removes trailing empty child & focuses new sibling paragraph below toggle!
	togNode := ed.doc.Blocks[4]
	_, togContent := togNode.ToggleParts()
	togEmpty := togContent.Children[1]
	ed.focusedBlockID = togEmpty.ID
	ed.requestFocusBlockID = togEmpty.ID
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if len(togContent.Children) != 1 || togContent.Children[0].PlainText() != "Inside toggle" {
		t.Fatalf("expected toggleHeadingContent to retain only 'Inside toggle', got %+v", togContent.Children)
	}
	if len(ed.doc.Blocks) != 6 || ed.doc.Blocks[5].Type != "paragraph" || ed.focusedBlockID != ed.doc.Blocks[5].ID {
		t.Fatalf("expected new focused sibling paragraph immediately after toggle; len=%d focus=%s",
			len(ed.doc.Blocks), ed.focusedBlockID)
	}
}

func TestIssue26ColumnAwareUpDownAndBoundaryLeftRightNavigation(t *testing.T) {
	above := NewParagraphBlock("Paragraph above columns")
	cl := NewColumnList(2)
	cl.Children[0].Children = []*BlockNode{
		NewParagraphBlock("Col0 Top"),
		NewParagraphBlock("Col0 Bottom"),
	}
	cl.Children[1].Children = []*BlockNode{
		NewParagraphBlock("Col1 Top"),
		NewParagraphBlock("Col1 Bottom"),
	}
	below := NewParagraphBlock("Paragraph below columns")

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue26_cols_nav", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{above, cl, below}}))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue26_cols_nav",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1040, 680, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	aboveBlk := ed.doc.Blocks[0]
	clNode := ed.doc.Blocks[1]
	c0Top := clNode.Children[0].Children[0]
	c0Bot := clNode.Children[0].Children[1]
	c1Top := clNode.Children[1].Children[0]
	c1Bot := clNode.Children[1].Children[1]
	belowBlk := ed.doc.Blocks[2]

	// 1. From Col0 Top -> Down moves to Col0 Bottom -> Down moves directly to Below (NOT Col1 Top!)
	ed.focusBlockWithCaret(c0Top, true)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.focusedBlockID != c0Bot.ID {
		t.Fatalf("expected Down from Col0 Top to focus Col0 Bottom (%s), got %s", c0Bot.ID, ed.focusedBlockID)
	}

	ed.focusBlockWithCaret(c0Bot, true)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.focusedBlockID != belowBlk.ID {
		t.Fatalf("expected Down at bottom of Column 0 to move directly to Below (%s), NOT Col1 Top (%s); got %s",
			belowBlk.ID, c1Top.ID, ed.focusedBlockID)
	}

	// 2. From Col1 Bottom -> Up moves to Col1 Top -> Up moves directly to Above (NOT Col0 Bottom!)
	ed.focusBlockWithCaret(c1Bot, false)
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if ed.focusedBlockID != c1Top.ID {
		t.Fatalf("expected Up from Col1 Bottom to focus Col1 Top (%s), got %s", c1Top.ID, ed.focusedBlockID)
	}

	ed.focusBlockWithCaret(c1Top, false)
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if ed.focusedBlockID != aboveBlk.ID {
		t.Fatalf("expected Up at top of Column 1 to move directly to Above (%s), NOT Col0 Bottom (%s); got %s",
			aboveBlk.ID, c0Bot.ID, ed.focusedBlockID)
	}

	// 3. Boundary Right at end of Col0 Bottom steps to start of Col1 Top; Boundary Left steps back to end of Col0 Bottom!
	ed.focusBlockWithCaret(c0Bot, true)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if ed.focusedBlockID != c1Top.ID {
		t.Fatalf("expected Right at end of Col0 Bottom to step to Col1 Top (%s), got %s", c1Top.ID, ed.focusedBlockID)
	}
	if a, z := ed.richStates[c1Top.ID].doc.Selection(); a != 0 || z != 0 {
		t.Fatalf("expected caret at (0,0) on Col1 Top after Right step, got (%d,%d)", a, z)
	}

	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if ed.focusedBlockID != c0Bot.ID {
		t.Fatalf("expected Left at (0,0) of Col1 Top to step back to Col0 Bottom (%s), got %s", c0Bot.ID, ed.focusedBlockID)
	}
	endLen := ed.richStates[c0Bot.ID].doc.Text().Len()
	if a, z := ed.richStates[c0Bot.ID].doc.Selection(); a != endLen || z != endLen {
		t.Fatalf("expected caret at end (%d) of Col0 Bottom after Left step, got (%d,%d)", endLen, a, z)
	}
}
