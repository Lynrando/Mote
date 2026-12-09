package editor

import (
	"errors"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
)

func TestIssue50OverlayCoordinationAPI(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{
				{ID: "n_spec", Title: "Architecture Spec"},
			}
		},
		ListCollections: func() []contracts.CollectionSummary {
			return []contracts.CollectionSummary{
				{ID: "db_1", Name: "Tasks"},
				{ID: "db_2", Name: "Roadmap"},
			}
		},
	})
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("Hello world selection target"),
			NewTableBlock(2, 2),
			NewBlockMathBlock(`a^2 + b^2`),
			NewCodeBlock("go", "fmt.Println(1)"),
		},
	}
	ed.SetDocument("n_ov_api", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_ov_api",
		PaperWidth: contracts.WidthStandard,
	}

	// Host Side-Peek drawer simulation: verifies BOTH HasOpenOverlay() and OverlayInteractedThisFrame()
	// on every single frame (including PointerDown and PointerUp frames inside tt.Click) so a real
	// Side-Peek checking `drawer.PressedOutside() && !ed.HasOpenOverlay() && !ed.OverlayInteractedThisFrame()`
	// NEVER mistakenly closes when clicking any BlockEditor overlay!
	var (
		drawerClosedByClick bool
		sawInteractedFrame  bool
		sawOutsideNoOverlay bool
	)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Row(c).Fill().Justify(ui.End).Children(func() {
				drawer := ui.Column(c).Key("sim-side-peek").Width(640).FillHeight().Children(func() {
					ed.Render(c, props)
				})
				if ed.OverlayInteractedThisFrame() {
					sawInteractedFrame = true
				}
				if drawer.PressedOutside() {
					if !ed.HasOpenOverlay() && !ed.OverlayInteractedThisFrame() {
						drawerClosedByClick = true
						sawOutsideNoOverlay = true
					}
				}
			})
		})
	}, 1040, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	if ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay() == false at rest")
	}
	if ed.OverlayInteractedThisFrame() {
		t.Fatal("expected OverlayInteractedThisFrame() == false at rest")
	}

	// 1. Slash menu: HasOpenOverlay()==true while open, clicking an item closes it AND triggers OverlayInteractedThisFrame()==true
	// so Side-Peek NEVER closes!
	p0 := ed.doc.Blocks[0]
	ed.slashMenu = slashMenuState{
		open:       true,
		blockID:    p0.ID,
		fromHandle: true,
		handleAnchorRect: ui.Rect{
			X: 460, Y: 80, W: 24, H: 24,
		},
	}
	tt.Frame()
	if !ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay()==true when slash menu is open")
	}
	sawInteractedFrame = false
	drawerClosedByClick = false
	if err := tt.Click("Heading 1"); err != nil {
		t.Fatalf("click Heading 1 in slash menu failed: %v", err)
	}
	if ed.HasOpenOverlay() {
		t.Fatal("expected slash menu closed after clicking item")
	}
	if !sawInteractedFrame {
		t.Fatal("expected OverlayInteractedThisFrame()==true during slash command click")
	}
	if drawerClosedByClick {
		t.Fatal("Side-Peek must NEVER close when clicking a Slash menu item")
	}
	tt.Frame()
	if ed.OverlayInteractedThisFrame() {
		t.Fatal("expected OverlayInteractedThisFrame() to reset to false on next idle frame")
	}

	// 2. Selection toolbar formatting button click sets OverlayInteractedThisFrame()==true and keeps Side-Peek open!
	blk0 := ed.doc.Blocks[0]
	st0 := ed.getOrSyncRichState(blk0)
	ed.focusedBlockID = blk0.ID
	ed.requestFocusBlockID = blk0.ID
	st0.doc.SetSelection(0, 5)
	tt.Frame()
	tt.Frame()
	sawInteractedFrame = false
	drawerClosedByClick = false
	if err := tt.Click("Bold"); err != nil {
		t.Fatalf("click Bold on selection toolbar failed: %v", err)
	}
	if !sawInteractedFrame {
		t.Fatal("expected OverlayInteractedThisFrame()==true when clicking selection toolbar Bold button")
	}
	if drawerClosedByClick {
		t.Fatal("Side-Peek must NEVER close when clicking selection toolbar formatting button")
	}
	st0.doc.SetSelection(0, 0)
	tt.Frame()
	tt.Frame()

	// 3. Block menu: HasOpenOverlay()==true, clicking Duplicate closes menu, triggers OverlayInteractedThisFrame()==true, keeps Side-Peek open!
	ed.blockMenuID = blk0.ID
	ed.blockMenuAnchorRect = ui.Rect{X: 460, Y: 100, W: 24, H: 24}
	tt.Frame()
	if !ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay()==true when block menu is open")
	}
	sawInteractedFrame = false
	drawerClosedByClick = false
	if err := tt.Click("Duplicate"); err != nil {
		t.Fatalf("click Duplicate in block menu failed: %v", err)
	}
	if ed.HasOpenOverlay() {
		t.Fatal("expected block menu closed after Duplicate")
	}
	if !sawInteractedFrame {
		t.Fatal("expected OverlayInteractedThisFrame()==true after clicking block menu item")
	}
	if drawerClosedByClick {
		t.Fatal("Side-Peek must NEVER close when clicking a Block menu item")
	}
	tt.Frame()

	// 4. Table menu: HasOpenOverlay()==true, clicking Insert below closes menu, triggers OverlayInteractedThisFrame()==true, keeps Side-Peek open!
	var tblBlk *BlockNode
	for _, b := range ed.doc.Blocks {
		if b.Type == "table" {
			tblBlk = b
			break
		}
	}
	ed.tableMenuID = tblBlk.ID
	ed.tableMenuKind = tableMenuRow
	ed.tableMenuRow = 0
	ed.tableMenuCol = 0
	ed.tableMenuAnchorRect = ui.Rect{X: 460, Y: 160, W: 24, H: 24}
	tt.Frame()
	if !ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay()==true when table menu is open")
	}
	sawInteractedFrame = false
	drawerClosedByClick = false
	if err := tt.Click("Insert below"); err != nil {
		t.Fatalf("click Insert below in table menu failed: %v", err)
	}
	if ed.HasOpenOverlay() {
		t.Fatal("expected table menu closed after Insert below")
	}
	if !sawInteractedFrame {
		t.Fatal("expected OverlayInteractedThisFrame()==true after clicking table menu item")
	}
	if drawerClosedByClick {
		t.Fatal("Side-Peek must NEVER close when clicking a Table menu item")
	}
	tt.Frame()

	// 5. Block Math popover: HasOpenOverlay()==true, clicking Done closes popover, triggers OverlayInteractedThisFrame()==true, keeps Side-Peek open!
	var mathBlk *BlockNode
	for _, b := range ed.doc.Blocks {
		if b.Type == "blockMath" {
			mathBlk = b
			break
		}
	}
	ed.openBlockMathEditor(mathBlk)
	ed.mathEditAnchorRect = ui.Rect{X: 460, Y: 220, W: 300, H: 40}
	tt.Frame()
	if !ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay()==true when block math popover is open")
	}
	sawInteractedFrame = false
	drawerClosedByClick = false
	if err := tt.Click("Done"); err != nil {
		t.Fatalf("click Done on math popover failed: %v", err)
	}
	if ed.HasOpenOverlay() {
		t.Fatal("expected math popover closed after Done")
	}
	if !sawInteractedFrame {
		t.Fatal("expected OverlayInteractedThisFrame()==true when clicking Math Done")
	}
	if drawerClosedByClick {
		t.Fatal("Side-Peek must NEVER close when clicking Math Done")
	}
	tt.Frame()

	// 5b. Genuine outside click with NO overlay open DOES trigger drawer close!
	sawOutsideNoOverlay = false
	tt.ClickAt(80, 300)
	tt.Frame()
	if !sawOutsideNoOverlay {
		t.Fatal("expected genuine outside click with no overlay open to allow Side-Peek dismissal")
	}

	// 6. Verify remaining overlays toggle HasOpenOverlay() cleanly (Link, Comment, Find, Collection picker)
	ed.toolbarDropdown = tbDropLink
	if !ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay()==true for tbDropLink")
	}
	ed.toolbarDropdown = tbDropNone

	ed.openBlockCommentComposer(blk0.ID, ui.Rect{X: 120, Y: 120, W: 100, H: 24})
	if !ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay()==true for comment popover")
	}
	ed.closeCommentPopover()

	ed.OpenFindReplace(false)
	if !ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay()==true for Find & Replace")
	}
	ed.closeFindReplace()

	ed.collectionPicker.open = true
	if !ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay()==true for collection picker")
	}
	ed.collectionPicker.open = false
	if ed.HasOpenOverlay() {
		t.Fatal("expected HasOpenOverlay()==false after closing all overlays")
	}
}

func TestIssue50CanvasDirectEditImagePickerErrorCaptionAndAttachment(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	validBmp := makeTestBitmap(160, 80, color.RGBA{R: 120, G: 170, B: 230, A: 255})

	var openedWBID string
	var pickedCount int
	var openedAttSHA string
	var openedAttAction AttachmentAction
	var toastKind, toastTitle string

	wbEmptyCount := 0
	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		GetBlobBitmap: func(sha string, maxSide int) *ui.Bitmap {
			if sha == "sha_valid" || sha == "sha_picked" {
				return validBmp
			}
			return nil
		},
		OnOpenWhiteboardModal: func(wbID string) {
			openedWBID = wbID
		},
		GetWhiteboardSummary: func(wbID string) (*model.WhiteboardSummary, bool) {
			return &model.WhiteboardSummary{
				ID:           wbID,
				Title:        "Architecture",
				ElementCount: wbEmptyCount,
			}, true
		},
	})
	ed.clock = func() time.Time { return now }
	ed.SetOnPickImageFile(func(onPicked func(uploaded *contracts.UploadedBlob, err error)) {
		pickedCount++
		w, h := 160, 80
		onPicked(&contracts.UploadedBlob{
			SHA256:   "sha_picked",
			MimeType: "image/png",
			Width:    &w,
			Height:   &h,
		}, nil)
	})
	ed.SetOnOpenAttachment(func(sha, filename, mimeType string, action AttachmentAction) error {
		openedAttSHA = sha
		openedAttAction = action
		if sha == "sha_bad_att" {
			return errors.New("missing blob")
		}
		return nil
	})
	ed.SetOnToast(func(kind, title, detail string) {
		toastKind = kind
		toastTitle = title
	})

	w, h := 160, 80
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewWhiteboardBlock("wb_empty_1", "Empty Board", 200),
			NewImageBlock("", nil, nil, ""),
			NewImageBlock("sha_missing_404", nil, nil, ""),
			NewImageBlock("sha_valid", &w, &h, ""),
			NewAttachmentBlock("sha_att_ok", "report.pdf", 4096, "application/pdf"),
		},
	}
	ed.SetDocument("n_direct_manip", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_direct_manip",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 980, 960, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Move(4, 4)
	tt.Frame()
	tt.Frame()

	// 1. Empty embedded Canvas: single click opens Canvas editor directly (NOT read-only Lightbox)!
	if !tt.HasText("Empty canvas · Click to edit") {
		t.Fatalf("expected 'Empty canvas · Click to edit' label, texts=%v", tt.Texts())
	}
	if err := tt.Click("Empty canvas · Click to edit"); err != nil {
		t.Fatalf("click empty canvas failed: %v", err)
	}
	tt.Frame()
	if openedWBID != "wb_empty_1" {
		t.Fatalf("expected 1-step OnOpenWhiteboardModal('wb_empty_1'), got %q", openedWBID)
	}
	if ed.previewWhiteboardID != "" {
		t.Fatalf("expected empty canvas click NOT to open read-only lightbox, got %q", ed.previewWhiteboardID)
	}

	// 2. Uncaptioned loaded image hides "Write a caption…" at rest!
	if tt.HasText("Write a caption…") {
		t.Fatalf("expected 'Write a caption…' hidden at rest on uncaptioned image; texts=%v", tt.Texts())
	}

	// 3. Empty /image placeholder renders interactive "Choose image…" button + "or paste / drop here"; clicking picks image!
	if !tt.HasText("Choose image…") || !tt.HasText("or paste / drop here") {
		t.Fatalf("expected interactive empty image card, texts=%v", tt.Texts())
	}
	if err := tt.Click("Choose image…"); err != nil {
		t.Fatalf("click 'Choose image…' failed: %v", err)
	}
	tt.Frame()
	if pickedCount != 1 {
		t.Fatalf("expected image picker callback count=1, got %d", pickedCount)
	}
	if got := ed.doc.Blocks[1].AttrString("sha256"); got != "sha_picked" {
		t.Fatalf("expected picked image sha256='sha_picked', got %q", got)
	}

	// 4. Broken image transitions from "Loading image…" to "Image unavailable" with Replace/Remove after load timeout!
	if !tt.HasText("Loading image…") {
		t.Fatalf("expected initial loading state before timeout")
	}
	now = now.Add(2 * time.Second)
	tt.Frame()
	tt.Frame()
	if tt.HasText("Loading image…") {
		t.Fatalf("expected broken image NOT to spin 'Loading image…' forever")
	}
	if !tt.HasText("Image unavailable") || !tt.HasText("Replace") || !tt.HasText("Delete") {
		t.Fatalf("expected 'Image unavailable' error state with Replace/Delete actions; texts=%v", tt.Texts())
	}

	// 5. Attachment card reveals Open & Reveal on hover/select and invokes callback cleanly!
	for _, b := range ed.doc.Blocks {
		if b.Type == "moteAttachment" {
			ed.selectBlock(b.ID)
			break
		}
	}
	tt.Frame()
	if err := tt.Click("Open"); err != nil {
		t.Fatalf("click attachment Open failed: %v", err)
	}
	tt.Frame()
	if openedAttSHA != "sha_att_ok" || openedAttAction != AttachmentActionOpen {
		t.Fatalf("expected Open callback for sha_att_ok, got sha=%q action=%q", openedAttSHA, openedAttAction)
	}
	if err := tt.Click("Reveal"); err != nil {
		t.Fatalf("click attachment Reveal failed: %v", err)
	}
	tt.Frame()
	if openedAttSHA != "sha_att_ok" || openedAttAction != AttachmentActionReveal {
		t.Fatalf("expected Reveal callback for sha_att_ok, got sha=%q action=%q", openedAttSHA, openedAttAction)
	}

	// Attachment error triggers error toast cleanly
	ed.openAttachment("sha_bad_att", "broken.pdf", "application/pdf", AttachmentActionOpen)
	if toastKind != "error" || !strings.Contains(toastTitle, "Failed to open attachment") {
		t.Fatalf("expected error toast on failed attachment open, got kind=%q title=%q", toastKind, toastTitle)
	}
}

func TestIssue50LinkMathFindCodeLangTurnIntoCopyLinkAndCollectionPicker(t *testing.T) {
	var toastKind, toastTitle string
	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{
				{ID: "n_first", Title: "Alpha First Note"},
				{ID: "n_arch", Title: "Architecture Spec"},
			}
		},
		ListCollections: func() []contracts.CollectionSummary {
			return []contracts.CollectionSummary{
				{ID: "col_tasks", Name: "Tasks", RecordCount: 4},
				{ID: "col_bugs", Name: "Bug Tracker", RecordCount: 9},
			}
		},
	})
	ed.SetOnToast(func(kind, title, detail string) {
		toastKind = kind
		toastTitle = title
	})

	pLink := NewParagraphBlock("Check alpha word and beta word here.")
	pInlineMath := &BlockNode{
		ID:   nextBlockID(),
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "Inline "},
			{Type: "inlineMath", Attrs: map[string]any{"latex": `x + 1`}},
		},
	}
	bMath := NewBlockMathBlock(`E = mc^2`)
	cBlk := NewCodeBlock("plaintext", "x = 1")
	pFind := NewParagraphBlock("foo bar foo baz")
	pCol := NewParagraphBlock("")

	ed.SetDocument("n_popovers", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{pLink, pInlineMath, bMath, cBlk, pFind, pCol},
	}))
	// Reference the decoded blocks inside ed.doc (SetDocument decodes fresh block IDs).
	pLink = ed.doc.Blocks[0]
	pInlineMath = ed.doc.Blocks[1]
	bMath = ed.doc.Blocks[2]
	cBlk = ed.doc.Blocks[3]
	pFind = ed.doc.Blocks[4]
	pCol = ed.doc.Blocks[5]
	props := contracts.BlockEditorProps{
		NoteID:     "n_popovers",
		PaperWidth: contracts.WidthStandard,
	}

	const winW, winH = 960, 760
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, winW, winH, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Link Popover: empty input + Enter on unlinked text closes cleanly (NEVER replaces text with Note #0!)
	stLink := ed.getOrSyncRichState(pLink)
	ed.focusedBlockID = pLink.ID
	ed.requestFocusBlockID = pLink.ID
	stLink.doc.SetSelection(6, 11) // "alpha"
	tt.Frame()
	if err := tt.Click("Link"); err != nil {
		t.Fatalf("click Link failed: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ed.toolbarDropdown != tbDropNone {
		t.Fatalf("expected Link popover closed after empty Enter")
	}
	if !strings.Contains(pLink.PlainText(), "Check alpha word") {
		t.Fatalf("empty Enter in Link popover must NEVER replace text with unhighlighted Note #0; got %q", pLink.PlainText())
	}

	// 2. Link Popover: typing query "Arch" highlights "Architecture Spec" -> clicking Apply links that highlighted note!
	ed.focusedBlockID = pLink.ID
	ed.requestFocusBlockID = pLink.ID
	stLink.doc.SetSelection(6, 11)
	tt.Frame()
	if err := tt.Click("Link"); err != nil {
		t.Fatalf("re-open Link failed: %v", err)
	}
	tt.Frame()
	tt.Type("Arch")
	tt.Frame()
	if err := tt.Click("Apply"); err != nil {
		t.Fatalf("click Apply failed: %v", err)
	}
	tt.Frame()
	var linkedArch bool
	for _, in := range pLink.Inlines {
		if in.Type == "noteLink" && attrStr(in.Attrs, "targetId") == "n_arch" {
			linkedArch = true
			break
		}
	}
	if !linkedArch {
		t.Fatalf("expected clicking Apply with highlighted note to link n_arch; inlines=%+v", pLink.Inlines)
	}

	// 3. Link Popover: empty input + Enter on an existing URL link must NOT silently delete it;
	// removal requires clicking the explicit "Remove link" button!
	plainNow := stLink.doc.Text().String()
	betaIdx := strings.Index(plainNow, "beta")
	stLink.doc.SetSelection(betaIdx, betaIdx+4)
	stLink.doc.SetLink("https://example.com")
	pLink.Inlines = RichTextToInlines(stLink.doc.Text(), stLink.reg)
	stLink.syncedVer = stLink.doc.Version()
	tt.Frame()
	if err := tt.Click("Link"); err != nil {
		t.Fatalf("open Link on existing URL failed: %v", err)
	}
	tt.Frame()
	ed.linkInputText = ""
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !strings.Contains(string(ed.GetDocumentJSON()), "https://example.com") {
		t.Fatalf("expected empty Enter on existing link NOT to silently delete it, json=%s", string(ed.GetDocumentJSON()))
	}
	if err := tt.Click("Remove link"); err != nil {
		t.Fatalf("click explicit Remove link failed: %v", err)
	}
	tt.Frame()
	if strings.Contains(string(ed.GetDocumentJSON()), "https://example.com") {
		t.Fatalf("expected explicit Remove link to remove link, json=%s", string(ed.GetDocumentJSON()))
	}

	// 4. Block Math Popover: typing + Esc reverts to original LaTeX ("E = mc^2")!
	ed.openBlockMathEditor(bMath)
	ed.mathEditAnchorRect = ui.Rect{X: 160, Y: 200, W: 300, H: 40}
	tt.Frame()
	tt.Frame()
	tt.Type(" + wrong")
	tt.Frame()
	if bMath.AttrString("latex") == `E = mc^2` {
		t.Fatalf("expected live preview edit before Esc")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.mathEditBlockID != "" {
		t.Fatalf("expected block math popover closed after Esc")
	}
	if got := bMath.AttrString("latex"); got != `E = mc^2` {
		t.Fatalf("expected Esc in block math popover to revert to 'E = mc^2', got %q", got)
	}

	// 5. Inline Math Popover: typing + Esc reverts to original LaTeX ("x + 1")!
	stIM := ed.getOrSyncRichState(pInlineMath)
	var imKey string
	for k := range stIM.reg.inlineMaths {
		imKey = k
	}
	ed.openInlineMathPopover(pInlineMath.ID, imKey, `x + 1`)
	ed.inlineMathAnchorRect = ui.Rect{X: 160, Y: 140, W: 80, H: 24}
	tt.Frame()
	tt.Frame()
	tt.Type(" + 999")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.inlineMathEditBlockID != "" {
		t.Fatalf("expected inline math popover closed after Esc")
	}
	var gotInlineLatex string
	for _, in := range pInlineMath.Inlines {
		if in.Type == "inlineMath" {
			gotInlineLatex = attrStr(in.Attrs, "latex")
		}
	}
	if gotInlineLatex != `x + 1` {
		t.Fatalf("expected Esc in inline math popover to revert to 'x + 1', got %q", gotInlineLatex)
	}

	// 6. Find & Replace: offset below Topbar (>= 58) AND Replace input handles Enter (replace) and Esc (close)!
	ed.OpenFindReplace(true)
	ed.find.query = "foo"
	ed.recomputeFindMatches()
	tt.Frame()
	tt.Frame()
	findAcc, okFind := tt.Access("Find in page…")
	if !okFind {
		t.Fatalf("expected Find input in accessibility tree")
	}
	if findAcc.Bounds.Y < 58 {
		t.Fatalf("expected find-box offset cleanly below Topbar (Y >= 58), got Y=%.1f", findAcc.Bounds.Y)
	}
	if err := tt.Click("Replace with…"); err != nil {
		t.Fatalf("click Replace with… failed: %v", err)
	}
	tt.Frame()
	tt.Type("qux")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := pFind.PlainText(); got != "qux bar foo baz" {
		t.Fatalf("expected Enter on Replace input to replace current match ('qux bar foo baz'), got %q", got)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.find.open {
		t.Fatalf("expected Esc on Replace input to close Find & Replace")
	}

	// 7. Code Language picker: row 0 highlighted on open, ArrowDown moves selection, Enter applies selected lang!
	ed.codeLangMenuID = cBlk.ID
	ed.codeLangQuery = ""
	ed.codeLangSelectedIdx = 0
	ed.codeLangFocusSearch = true
	ed.codeLangAnchorRect = ui.Rect{X: 140, Y: 280, W: 100, H: 24}
	tt.Frame()
	tt.Frame()
	// Verify row 0 inside code-lang-popover (MenuRowH=32) is visually highlighted relative to row 1!
	var row0Bounds, row1Bounds ui.Rect
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Bounds.H >= 30 {
			if acc.Name == supportedCodeLanguages[0].Label && row0Bounds.W == 0 {
				row0Bounds = acc.Bounds
			} else if acc.Name == supportedCodeLanguages[1].Label && row1Bounds.W == 0 {
				row1Bounds = acc.Bounds
			}
		}
	}
	if row0Bounds.W == 0 || row1Bounds.W == 0 {
		t.Fatalf("expected row 0 and row 1 in code-lang-popover; r0=%+v r1=%+v", row0Bounds, row1Bounds)
	}
	imgLang := tt.Image()
	row0Px := imgLang.RGBAAt(int(row0Bounds.X+4), int(row0Bounds.Y+row0Bounds.H/2))
	row1Px := imgLang.RGBAAt(int(row1Bounds.X+4), int(row1Bounds.Y+row1Bounds.H/2))
	if row0Px == row1Px {
		t.Fatalf("expected row 0 visually highlighted differently from row 1 (row0=%+v row1=%+v)", row0Px, row1Px)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.codeLangSelectedIdx != 1 {
		t.Fatalf("expected ArrowDown to move codeLangSelectedIdx to 1, got %d", ed.codeLangSelectedIdx)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := cBlk.AttrString("language"); got != supportedCodeLanguages[1].Value {
		t.Fatalf("expected Enter to select language %q, got %q", supportedCodeLanguages[1].Value, got)
	}

	// 8. "Turn into" submenu clamps inside viewport right edge (opens left when near right edge)!
	ed.blockMenuID = pLink.ID
	ed.blockMenuSubTurn = true
	ed.blockMenuAnchorRect = ui.Rect{X: winW - 80, Y: 160, W: 24, H: 24}
	tt.Frame()
	tt.Frame()
	subAcc, okSub := tt.Access("Heading 2")
	if !okSub {
		t.Fatalf("expected Turn-into submenu item 'Heading 2'")
	}
	if subAcc.Bounds.X < 8 || subAcc.Bounds.X+subAcc.Bounds.W > winW-8 {
		t.Fatalf("expected Turn-into submenu clamped inside [8, %d], got bounds=%+v", winW-8, subAcc.Bounds)
	}

	// 9. Block "Copy link" emits "Link copied" toast!
	if err := tt.Click("Copy link"); err != nil {
		t.Fatalf("click Copy link failed: %v", err)
	}
	tt.Frame()
	if toastKind != "info" || toastTitle != "Link copied" {
		t.Fatalf("expected info toast 'Link copied', got kind=%q title=%q", toastKind, toastTitle)
	}

	// 10. Slash menu OnClickOutside dismissal!
	ed.slashMenu = slashMenuState{
		open:             true,
		blockID:          pCol.ID,
		fromHandle:       true,
		handleAnchorRect: ui.Rect{X: 120, Y: 120, W: 24, H: 24},
	}
	tt.Frame()
	tt.Frame()
	tt.ClickAt(880, 680)
	tt.Frame()
	if ed.slashMenu.open {
		t.Fatalf("expected clicking outside slash menu to dismiss it")
	}

	// 11. /collection with multiple collections opens inline Collection picker (ArrowDown + Enter selects 2nd collection)!
	ed.slashMenu = slashMenuState{
		open:             true,
		blockID:          pCol.ID,
		fromHandle:       true,
		handleAnchorRect: ui.Rect{X: 120, Y: 360, W: 24, H: 24},
	}
	ed.executeSlashCommand(nil, SlashCommandItem{ID: "collection"}, props)
	tt.Frame()
	tt.Frame()
	if !ed.collectionPicker.open {
		t.Fatalf("expected /collection with multiple collections to open collection picker popover")
	}
	if !tt.HasText("Tasks") || !tt.HasText("Bug Tracker") {
		t.Fatalf("expected both collections listed in collection picker; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ed.collectionPicker.open {
		t.Fatalf("expected collection picker closed after Enter")
	}
	var embeddedBugTracker bool
	for _, b := range ed.doc.Blocks {
		if b.Type == "moteCollection" && b.AttrString("databaseId") == "col_bugs" {
			embeddedBugTracker = true
		}
	}
	if !embeddedBugTracker {
		t.Fatalf("expected 2nd collection 'col_bugs' embedded instead of blindly embedding cols[0]")
	}
}

func TestIssue50MultiThreadBlockPillSwitcherAndPreserveEditedComment(t *testing.T) {
	blk := NewParagraphBlock("Paragraph with three block comments.")
	blk.SetAttr("id", blk.ID)
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_multi_cm", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{blk}}))
	nowMs := time.Now().UnixMilli()

	threads := []model.CommentThread{
		{
			ID: "th_1", NoteID: "n_multi_cm", Scope: model.CommentScopeBlock, BlockID: blk.ID,
			CreatedAt: nowMs, UpdatedAt: nowMs,
			Messages: []model.CommentMessage{{ID: "m_1", ThreadID: "th_1", Author: "Alice", Body: "First thread note", CreatedAt: nowMs}},
		},
		{
			ID: "th_2", NoteID: "n_multi_cm", Scope: model.CommentScopeBlock, BlockID: blk.ID,
			CreatedAt: nowMs, UpdatedAt: nowMs,
			Messages: []model.CommentMessage{{ID: "m_2", ThreadID: "th_2", Author: "Bob", Body: "Second thread note", CreatedAt: nowMs}},
		},
		{
			ID: "th_3", NoteID: "n_multi_cm", Scope: model.CommentScopeBlock, BlockID: blk.ID,
			CreatedAt: nowMs, UpdatedAt: nowMs,
			Messages: []model.CommentMessage{{ID: "m_3", ThreadID: "th_3", Author: "Cara", Body: "Third thread note", CreatedAt: nowMs}},
		},
	}

	props := contracts.BlockEditorProps{
		NoteID:         "n_multi_cm",
		PaperWidth:     contracts.WidthStandard,
		CommentThreads: threads,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 980, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Click right-margin block comment pill ("Block comments (3)") -> shows "1 / 3" switcher!
	if err := tt.Click("Block comments (3)"); err != nil {
		t.Fatalf("click Block comments (3) failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !tt.HasText("1 / 3") || !tt.HasText("First thread note") {
		t.Fatalf("expected thread switcher '1 / 3' showing first thread; texts=%v", tt.Texts())
	}

	// Click Next thread -> advances to "2 / 3" ("Second thread note")!
	if err := tt.Click("Next thread"); err != nil {
		t.Fatalf("click Next thread failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2 / 3") || !tt.HasText("Second thread note") {
		t.Fatalf("expected '2 / 3' showing second thread; texts=%v", tt.Texts())
	}

	// Click Next thread again -> advances to "3 / 3" ("Third thread note")!
	if err := tt.Click("Next thread"); err != nil {
		t.Fatalf("click Next thread (2nd) failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("3 / 3") || !tt.HasText("Third thread note") {
		t.Fatalf("expected '3 / 3' showing third thread; texts=%v", tt.Texts())
	}

	// Start editing message m_3, modify draft, then click outside -> MUST preserve modified edit!
	ed.commentPop.editingMsgID = "m_3"
	ed.commentPop.editingMsgText = "Third thread note (edited unsaved)"
	tt.Frame()
	tt.ClickAt(40, 580)
	tt.Frame()
	if ed.commentPop.mode != commentPopThread || ed.commentPop.editingMsgID != "m_3" {
		t.Fatalf("expected accidental outside click NOT to discard modified comment edit; pop=%+v", ed.commentPop)
	}
	if ed.commentPop.editingMsgText != "Third thread note (edited unsaved)" {
		t.Fatalf("expected modified edit draft preserved, got %q", ed.commentPop.editingMsgText)
	}
}

var _ = tiptap.EmptyDocBytes
