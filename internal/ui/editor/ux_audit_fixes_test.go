package editor

import (
	"errors"
	"image"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func makeAuditTestBitmap(w, h int) *ui.Bitmap {
	return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, w, h)))
}

// [P0-3] Find & Replace must refresh stale matches on text mutations and flush unsynced buffers before replace.
func TestUXAudit_P0_3_FindReplaceRecomputesOnEditAndFlushes(t *testing.T) {
	doc := &DocumentAST{Blocks: []*BlockNode{
		NewParagraphBlock("hello target world target"),
	}}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_p03", EncodeDocument(doc))
	props := contracts.BlockEditorProps{NoteID: "n_p03", PaperWidth: contracts.WidthStandard}
	ed.lastProps = props
	ed.hasLastProps = true

	ed.OpenFindReplace(true)
	ed.find.query = "target"
	ed.find.replaceWith = "REPLACED"
	ed.recomputeFindMatches()
	if len(ed.find.matches) != 2 || ed.find.matches[0].StartRune != 6 {
		t.Fatalf("expected initial match at rune 6, got %+v", ed.find.matches)
	}

	// 1. Rich-text edit synced via emitChange shifts offsets forward by 10 runes.
	blk := ed.doc.Blocks[0]
	st := ed.getOrSyncRichState(blk)
	st.doc.Edit(func(edit *richtext.Edit) {
		edit.ReplaceString(0, 0, "PREFIX1234", richtext.Attributes{})
	})
	ed.syncRichDocToAST(blk, st, props)
	if len(ed.find.matches) != 2 || ed.find.matches[0].StartRune != 16 {
		t.Fatalf("expected syncRichDocToAST/emitChange to recompute match at rune 16, got %+v", ed.find.matches)
	}

	// 2. Unsynced pending edit directly in st.doc BEFORE ReplaceCurrentMatch must flush + recompute first!
	st.doc.Edit(func(edit *richtext.Edit) {
		edit.ReplaceString(0, 0, "ZZZZZ", richtext.Attributes{})
	})
	if !ed.ReplaceCurrentMatch(props) {
		t.Fatal("ReplaceCurrentMatch returned false")
	}
	got := InlinesPlainText(ed.doc.Blocks[0].Inlines)
	want := "ZZZZZPREFIX1234hello REPLACED world target"
	if got != want {
		t.Fatalf("ReplaceCurrentMatch overwrote wrong text:\n got=%q\nwant=%q", got, want)
	}

	// 3. Another unsynced edit before ReplaceAllMatches must flush + recompute cleanly.
	st = ed.getOrSyncRichState(ed.doc.Blocks[0])
	st.doc.Edit(func(edit *richtext.Edit) {
		edit.ReplaceString(0, 0, "!!", richtext.Attributes{})
	})
	if n := ed.ReplaceAllMatches(props); n != 1 {
		t.Fatalf("expected ReplaceAllMatches=1, got %d", n)
	}
	got = InlinesPlainText(ed.doc.Blocks[0].Inlines)
	want = "!!ZZZZZPREFIX1234hello REPLACED world REPLACED"
	if got != want {
		t.Fatalf("ReplaceAllMatches overwrote wrong text:\n got=%q\nwant=%q", got, want)
	}
}

// [P0-13] Wide margin-rail comment submission must not leave commentPop.mode == commentPopThread stuck;
// transitioning from narrow commentPopThread to wide margin rail clears commentPopThread while keeping composer untouched.
func TestUXAudit_P0_13_MarginRailSubmitAndTransitionClearPopoverThread(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_p013", tiptap.MarkdownToDocBytes("Alpha beta gamma"))
	blk := ed.doc.Blocks[0]

	var activeID string
	ed.deps.OnActiveCommentChange = func(id string) { activeID = id }

	props := contracts.BlockEditorProps{
		NoteID:     "n_p013",
		PaperWidth: contracts.WidthStandard,
	}
	ed.useMarginRailThisFrame = true
	ed.commentPop = commentPopoverState{
		mode:      commentPopCompose,
		blockID:   blk.ID,
		scope:     model.CommentScopeBlock,
		draftText: "Margin comment",
	}
	ed.submitCommentComposer(props)

	if ed.commentPop.mode != commentPopNone {
		t.Fatalf("expected commentPop.mode==commentPopNone after wide margin submit, got %v", ed.commentPop.mode)
	}
	if activeID == "" {
		t.Fatal("expected notifyActiveComment called with created thread ID")
	}

	// Simulate narrow -> wide transition with an open commentPopThread holding a reply draft.
	ed.commentPop = commentPopoverState{
		mode:      commentPopThread,
		blockID:   blk.ID,
		threadID:  activeID,
		draftText: "unsent reply",
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1440, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	if !ed.useMarginRailThisFrame {
		t.Fatal("expected wide 1440pt viewport to enable margin rail")
	}
	if ed.commentPop.mode != commentPopNone {
		t.Fatalf("expected stale commentPopThread cleared in wide margin rail, got %v", ed.commentPop.mode)
	}
	if got := *ed.marginReplyDraftPtr(activeID); got != "unsent reply" {
		t.Fatalf("expected unsent reply preserved in margin draft map, got %q", got)
	}

	// Transitioning with commentPopCompose must leave composer mode untouched.
	ed.commentPop = commentPopoverState{
		mode:      commentPopCompose,
		blockID:   blk.ID,
		scope:     model.CommentScopeBlock,
		draftText: "still composing",
	}
	tt.Frame()
	if ed.commentPop.mode != commentPopCompose || ed.commentPop.draftText != "still composing" {
		t.Fatalf("expected commentPopCompose preserved in wide margin rail, got mode=%v draft=%q", ed.commentPop.mode, ed.commentPop.draftText)
	}
}

// [P0-14] Element-scoped Esc on comment textareas and block math must consume Esc before outer window shortcut.
func TestUXAudit_P0_14_ElementScopedEscOnCommentAndMathTextareas(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	doc := &DocumentAST{Blocks: []*BlockNode{
		NewParagraphBlock("Hello comments"),
		{ID: "bm1", Type: "blockMath", Attrs: map[string]any{"latex": "x^2"}},
	}}
	ed.SetDocument("n_p014", EncodeDocument(doc))
	blk := ed.doc.Blocks[0]

	outerEscCount := 0
	props := contracts.BlockEditorProps{
		NoteID:     "n_p014",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
		if c.Shortcut(0, ui.KeyEscape) {
			outerEscCount++
		}
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	// 1. Block math textarea Esc cancels edit without leaking to outer c.Shortcut.
	mathBlk := ed.doc.Blocks[1]
	ed.mathEditBlockID = mathBlk.ID
	ed.mathEditOrigLatex = "x^2"
	ed.mathEditLatex = "y^3"
	ed.mathEditFocusInput = true
	tt.Frame()
	if ed.mathEditBlockID != mathBlk.ID {
		t.Fatalf("expected block math editor open before Esc, got %q", ed.mathEditBlockID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.mathEditBlockID != "" {
		t.Fatalf("expected Esc to cancel block math edit, got mathEditBlockID=%q", ed.mathEditBlockID)
	}
	if outerEscCount != 0 {
		t.Fatalf("expected block math textarea Esc not to leak to outer window shortcut, got %d", outerEscCount)
	}

	// 2. Comment composer textarea Esc closes popover without leaking to outer c.Shortcut.
	ed.commentPop = commentPopoverState{
		mode:       commentPopCompose,
		blockID:    blk.ID,
		scope:      model.CommentScopeBlock,
		draftText:  "draft",
		focusDraft: true,
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.commentPop.mode != commentPopNone {
		t.Fatalf("expected Esc to close comment composer popover, got mode=%v", ed.commentPop.mode)
	}
	if outerEscCount != 0 {
		t.Fatalf("expected comment composer Esc not to leak to outer window shortcut, got %d", outerEscCount)
	}

	// 3. Comment message edit textarea Esc cancels ONLY editing (keeps thread popover open & no leak).
	th := model.CommentThread{
		ID:      "th-1",
		NoteID:  "n_p014",
		Scope:   model.CommentScopeBlock,
		BlockID: blk.ID,
		Messages: []model.CommentMessage{{
			ID:     "m-1",
			Author: "You",
			Body:   "Original text",
		}},
	}
	props.CommentThreads = []model.CommentThread{th}
	ed.commentPop = commentPopoverState{
		mode:           commentPopThread,
		blockID:        blk.ID,
		threadID:       th.ID,
		editingMsgID:   "m-1",
		editingMsgText: "Modified",
		focusEditMsg:   true,
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.commentPop.editingMsgID != "" {
		t.Fatalf("expected Esc to cancel message edit, got editingMsgID=%q", ed.commentPop.editingMsgID)
	}
	if ed.commentPop.mode != commentPopThread {
		t.Fatalf("expected thread popover to stay open after canceling inline edit, got mode=%v", ed.commentPop.mode)
	}
	if outerEscCount != 0 {
		t.Fatalf("expected comment edit Esc not to leak to outer window shortcut, got %d", outerEscCount)
	}

	// 4. Margin-rail reply composer Esc clears active comment and returns focus cleanly to thread block.
	clearedActive := "unset"
	ed.deps.OnActiveCommentChange = func(id string) { clearedActive = id }
	ed.commentPop = commentPopoverState{}
	ttWide := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1440, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttWide.Frame()
	ttWide.Frame()
	if !ed.useMarginRailThisFrame {
		t.Fatal("expected wide margin rail enabled for reply Esc check")
	}
	if err := ttWide.Click("Reply…"); err != nil {
		t.Fatalf("failed to focus margin reply textarea: %v", err)
	}
	ttWide.Frame()
	ttWide.Key(0, ui.KeyEscape)
	ttWide.Frame()
	if clearedActive != "" {
		t.Fatalf("expected Esc in margin reply composer to clear active comment, got %q", clearedActive)
	}
	if ed.focusedBlockID != blk.ID {
		t.Fatalf("expected Esc in margin reply composer to return focus to block %q, got %q", blk.ID, ed.focusedBlockID)
	}
}

// [P0-16] Image Lightbox must fall back to 1600px on cold 2400px miss, show loading if both nil, and only close on failure.
func TestUXAudit_P0_16_ImageLightboxColdCacheFallbackAndLoading(t *testing.T) {
	var bmp2400, bmp1600 *ui.Bitmap
	failed := false
	ed := New(contracts.BlockEditorDeps{
		GetBlobBitmap: func(_ string, maxSide int) *ui.Bitmap {
			if maxSide >= 2400 {
				return bmp2400
			}
			return bmp1600
		},
	})
	ed.onCheckBlobFailed = func(string) bool { return failed }
	ed.SetDocument("n_p016", tiptap.MarkdownToDocBytes("Hello"))
	props := contracts.BlockEditorProps{NoteID: "n_p016", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	// Case 1: Both 2400 and 1600 nil, not failed -> stays open with loading label.
	ed.lightboxImageSHA = "sha-cold"
	ed.lightboxImageCaption = "Diagram"
	tt.Frame()
	if ed.lightboxImageSHA != "sha-cold" {
		t.Fatal("lightbox self-closed on cold cache miss while loading")
	}
	if !tt.HasText("Loading image…") {
		t.Fatalf("expected calm loading label while decoding, texts=%v", tt.Texts())
	}

	// Case 2: 2400 nil, 1600 ready -> stays open and displays 1600 fallback without loading label.
	bmp1600 = makeAuditTestBitmap(400, 300)
	tt.Frame()
	if ed.lightboxImageSHA != "sha-cold" {
		t.Fatal("lightbox closed with 1600px fallback bitmap available")
	}
	if tt.HasText("Loading image…") {
		t.Fatal("expected 1600px fallback bitmap instead of loading placeholder")
	}

	// Case 3: Both nil and failed -> stays open with honest error state and Retry action (A-35).
	bmp1600 = nil
	failed = true
	tt.Frame()
	if ed.lightboxImageSHA != "sha-cold" {
		t.Fatalf("expected failed blob lightbox to remain open showing error card, got sha=%q", ed.lightboxImageSHA)
	}
	if !tt.HasText("Failed to load image") || !tt.HasText("Retry") {
		t.Fatalf("expected error state and Retry button in lightbox; texts=%v", tt.Texts())
	}
}

// [P1-10] Find & Replace bar shifts left by props.RightOverlayWidth so right-side drawers never obscure it.
func TestUXAudit_P1_10_FindBarOffsetByRightOverlayWidth(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_p110", tiptap.MarkdownToDocBytes("Find me here"))
	ed.OpenFindReplace(false)

	rightOverlay := float32(0)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:            "n_p110",
			PaperWidth:        contracts.WidthStandard,
			RightOverlayWidth: rightOverlay,
		})
	}, 1280, 760, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	tt.Frame()
	n0, ok := tt.Find("Find in page…")
	if !ok {
		t.Fatal("expected Find in page… input when Find is open")
	}

	rightOverlay = 320
	tt.Frame()
	n1, ok := tt.Find("Find in page…")
	if !ok {
		t.Fatal("expected Find in page… input with RightOverlayWidth=320")
	}

	if n0.X-n1.X < 319 || n0.X-n1.X > 321 {
		t.Fatalf("expected find-box shifted left by 320pt, got delta=%.1f (no-drawer X=%.1f, drawer X=%.1f)", n0.X-n1.X, n0.X, n1.X)
	}
	if n1.X+n1.W > 1280-320 {
		t.Fatalf("expected find input inside unobstructed viewport <= 960, got right=%.1f", n1.X+n1.W)
	}
}

// [P1-11] Wide Margin Rail is disabled when props.RightOverlayWidth > 0 to avoid overlapping/duplicating drawers.
func TestUXAudit_P1_11_MarginRailDisabledWhenDrawerOpen(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_p111", tiptap.MarkdownToDocBytes("Wide document line"))
	blk := ed.doc.Blocks[0]
	th := model.CommentThread{
		ID:      "th-wide",
		NoteID:  "n_p111",
		Scope:   model.CommentScopeBlock,
		BlockID: blk.ID,
		Messages: []model.CommentMessage{{
			ID:     "m-wide",
			Author: "You",
			Body:   "Comment body",
		}},
	}

	drawerW := float32(0)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:            "n_p111",
			PaperWidth:        contracts.WidthStandard,
			CommentThreads:    []model.CommentThread{th},
			RightOverlayWidth: drawerW,
		})
	}, 1600, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	tt.Frame()
	tt.Frame()
	if !ed.useMarginRailThisFrame {
		t.Fatal("expected margin rail active on 1600pt viewport with no drawer")
	}

	drawerW = 320
	tt.Frame()
	tt.Frame()
	if ed.useMarginRailThisFrame {
		t.Fatal("expected margin rail disabled when RightOverlayWidth=320")
	}
}

// [P1-12] Images must not collapse to 240pt max width when props.PaperWidth == 0, and must stay stable across frames.
func TestUXAudit_P1_12_ImageNotCrushedWhenPaperWidthZero(t *testing.T) {
	var bmp *ui.Bitmap
	ed := New(contracts.BlockEditorDeps{
		GetBlobBitmap: func(string, int) *ui.Bitmap { return bmp },
	})
	doc := &DocumentAST{Blocks: []*BlockNode{
		{
			ID:   "img1",
			Type: "image",
			Attrs: map[string]any{
				"sha256": "sha-wide",
				"width":  1200,
				"height": 600,
			},
		},
	}}
	ed.SetDocument("n_p112", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_p112",
		PageWidth:  "full",
		PaperWidth: 0,
		Footer: func(c *ui.Context) {
			ui.Text(c, "after-img-sentinel")
		},
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1100, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	// Loading placeholder for 1200x600 (2:1) when PaperWidth == 0 must NOT crush to 240x120.
	tt.Frame()
	tt.Frame()
	if gotMaxW := ed.imageBlockMaxWidth(props, 0); gotMaxW <= 600 {
		t.Fatalf("expected imageBlockMaxWidth > 600pt on 1100pt full-width viewport, got %.1f", gotMaxW)
	}
	loadSent, ok := tt.Find("after-img-sentinel")
	if !ok {
		t.Fatal("expected after-img-sentinel below loading image")
	}
	if loadSent.Y <= 340 {
		t.Fatalf("expected loading image height > 300pt (sentinel Y > 340) instead of crushed 240x120, got Y=%.1f", loadSent.Y)
	}

	// Loaded image keeps the exact same large geometry across repeated frames (zero shrink feedback loop).
	bmp = makeAuditTestBitmap(1200, 600)
	tt.Frame()
	s1, ok := tt.Find("after-img-sentinel")
	if !ok {
		t.Fatal("expected after-img-sentinel below loaded image")
	}
	tt.Frame()
	tt.Frame()
	s2, _ := tt.Find("after-img-sentinel")
	if s1.Y <= 340 {
		t.Fatalf("expected loaded image height > 300pt (sentinel Y > 340), got Y=%.1f", s1.Y)
	}
	if absFloat32(s1.Y-s2.Y) > 1 {
		t.Fatalf("expected loaded image height stable across frames, got Y %.1f -> %.1f", s1.Y, s2.Y)
	}
}

// [P1-13] Comment mutation errors preserve edited drafts, keep popover open, and roll back orphaned inline comment marks.
func TestUXAudit_P1_13_CommentMutationErrorsPreserveDraftAndRollbackMark(t *testing.T) {
	failErr := errors.New("db failure")
	var lastEmittedJSON string
	ed := New(contracts.BlockEditorDeps{
		OnCreateComment: func(string, noteops.CreateCommentInput) (*model.CommentThread, error) {
			return nil, failErr
		},
		OnEditCommentMessage: func(string, string) (*model.CommentThread, error) {
			return nil, failErr
		},
		OnDeleteComment: func(string) error {
			return failErr
		},
	})
	ed.SetDocument("n_p113", tiptap.MarkdownToDocBytes("Annotate this word please"))
	blk := ed.doc.Blocks[0]
	props := contracts.BlockEditorProps{
		NoteID:     "n_p113",
		PaperWidth: contracts.WidthStandard,
		OnChange: func(ch contracts.EditorChange) {
			lastEmittedJSON = string(ch.ContentJSON)
		},
	}

	// 1. Failed inline OnCreateComment rolls back inline comment mark & undo step, keeping composer draft.
	undoBefore := len(ed.history.undo)
	ed.commentPop = commentPopoverState{
		mode:      commentPopCompose,
		blockID:   blk.ID,
		scope:     model.CommentScopeInline,
		quoteText: "word",
		startRune: 14,
		endRune:   18,
		draftText: "Keep my draft",
	}
	ed.submitCommentComposer(props)

	if ed.commentPop.mode != commentPopCompose || ed.commentPop.draftText != "Keep my draft" {
		t.Fatalf("expected composer kept open with draft on error, got mode=%v draft=%q", ed.commentPop.mode, ed.commentPop.draftText)
	}
	if len(ed.history.undo) != undoBefore {
		t.Fatalf("expected undo stack rolled back to %d, got %d", undoBefore, len(ed.history.undo))
	}
	if strings.Contains(lastEmittedJSON, `"comment"`) {
		t.Fatalf("expected no orphaned comment mark in emitted JSON, got %s", lastEmittedJSON)
	}
	for _, in := range blk.Inlines {
		for _, mk := range in.Marks {
			if mk.Type == "comment" {
				t.Fatalf("found orphaned inline comment mark on AST: %+v", in)
			}
		}
	}

	// 2. Failed OnEditCommentMessage preserves editingMsgID & editingMsgText.
	ed.commentPop = commentPopoverState{
		mode:           commentPopThread,
		blockID:        blk.ID,
		threadID:       "th-err",
		editingMsgID:   "m-err",
		editingMsgText: "Important revision",
	}
	ed.saveEditedCommentMessage("m-err")
	if ed.commentPop.editingMsgID != "m-err" || ed.commentPop.editingMsgText != "Important revision" {
		t.Fatalf("expected failed edit to preserve draft, got id=%q text=%q", ed.commentPop.editingMsgID, ed.commentPop.editingMsgText)
	}

	// 3. Failed OnDeleteComment keeps popover open.
	ed.deleteCommentFromPopover("th-err", true)
	if ed.commentPop.mode != commentPopThread {
		t.Fatalf("expected failed delete to keep popover open, got mode=%v", ed.commentPop.mode)
	}

	// 4. Whitespace-only edit text disables the Save button.
	props.CommentThreads = []model.CommentThread{{
		ID:      "th-err",
		NoteID:  "n_p113",
		Scope:   model.CommentScopeBlock,
		BlockID: blk.ID,
		Messages: []model.CommentMessage{{
			ID:     "m-err",
			Author: "You",
			Body:   "Original",
		}},
	}}
	ed.commentPop.editingMsgID = "m-err"
	ed.commentPop.editingMsgText = "   "
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	saveNode, okSave := tt.Access("Save")
	if !okSave {
		t.Fatal("expected Save button in comment edit form")
	}
	if !saveNode.Disabled {
		t.Fatal("expected Save button disabled when editingMsgText is whitespace-only")
	}
}

// [P1-14] Fast same-frame typing + Enter in pickers must use the live post-input query.
func TestUXAudit_P1_14_SameFrameTypeAndEnterPickers(t *testing.T) {
	// 1. Code language picker: type "py" + Enter -> selects python (not plaintext/first item).
	doc := &DocumentAST{Blocks: []*BlockNode{
		{ID: "cb1", Type: "codeBlock", Attrs: map[string]any{"language": "plaintext"}, Inlines: []InlineNode{{Type: "text", Text: "print(1)"}}},
	}}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_p114_code", EncodeDocument(doc))
	props := contracts.BlockEditorProps{NoteID: "n_p114_code", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ed.codeLangMenuID = ed.doc.Blocks[0].ID
	ed.codeLangFocusSearch = true
	tt.Frame()
	if ed.codeLangMenuID == "" {
		t.Fatal("expected code language menu open before typing")
	}
	tt.Type("py")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := ed.doc.Blocks[0].AttrString("language"); got != "python" {
		t.Fatalf("expected same-frame 'py'+Enter to select python, got %q", got)
	}

	// 2. Link popover: type "Roadmap" + Enter -> inserts internal noteLink, not href="Roadmap".
	ed2 := New(contracts.BlockEditorDeps{
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{
				{ID: "note-alpha", Title: "Alpha Notes"},
				{ID: "note-road", Title: "Roadmap Q4"},
			}
		},
	})
	ed2.SetDocument("n_p114_link", tiptap.MarkdownToDocBytes("See doc here"))
	pBlk := ed2.doc.Blocks[0]
	st := ed2.getOrSyncRichState(pBlk)
	st.doc.SetSelection(4, 7) // "doc"
	ed2.focusedBlockID = pBlk.ID
	ed2.toolbarDropdown = tbDropLink
	ed2.linkInputBlock = pBlk.ID
	ed2.linkInputFocus = true
	props2 := contracts.BlockEditorProps{NoteID: "n_p114_link", PaperWidth: contracts.WidthStandard}

	tt2 := ui.NewTesterWith(func(c *ui.Context) {
		ed2.Render(c, props2)
	}, 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt2.Frame()
	tt2.Type("Roadmap")
	tt2.Key(0, ui.KeyEnter)
	tt2.Frame()

	foundNoteLink := false
	for _, in := range pBlk.Inlines {
		if in.Type == "noteLink" && attrStr(in.Attrs, "targetId") == "note-road" {
			foundNoteLink = true
		}
		for _, mk := range in.Marks {
			if mk.Type == "link" && attrStr(mk.Attrs, "href") == "Roadmap" {
				t.Fatalf("same-frame 'Roadmap'+Enter created raw href='Roadmap' instead of noteLink")
			}
		}
	}
	if !foundNoteLink {
		t.Fatalf("expected noteLink to note-road, got inlines=%+v", pBlk.Inlines)
	}

	// 3. Collection picker: type "Roadmap" + Enter -> embeds Roadmap collection (not first item).
	ed3 := New(contracts.BlockEditorDeps{
		ListCollections: func() []contracts.CollectionSummary {
			return []contracts.CollectionSummary{
				{ID: "col-alpha", Name: "Alpha Board"},
				{ID: "col-road", Name: "Roadmap Tracker"},
			}
		},
	})
	ed3.SetDocument("n_p114_col", tiptap.MarkdownToDocBytes(""))
	cBlk := ed3.doc.Blocks[0]
	ed3.collectionPicker = collectionPickerState{
		open:        true,
		blockID:     cBlk.ID,
		focusSearch: true,
	}
	props3 := contracts.BlockEditorProps{NoteID: "n_p114_col", PaperWidth: contracts.WidthStandard}
	tt3 := ui.NewTesterWith(func(c *ui.Context) {
		ed3.Render(c, props3)
	}, 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt3.Frame()
	tt3.Type("Roadmap")
	tt3.Key(0, ui.KeyEnter)
	tt3.Frame()
	foundCol := false
	for _, b := range ed3.doc.Blocks {
		if b.Type == "moteCollection" && b.AttrString("databaseId") == "col-road" {
			foundCol = true
		}
	}
	if !foundCol {
		t.Fatalf("expected same-frame 'Roadmap'+Enter to embed moteCollection col-road, got %+v", ed3.doc.Blocks[0])
	}
}

// [P1-15] Wrapped CJK/long lines auto-grow comment textarea height; click-outside keeps unsent draft open.
func TestUXAudit_P1_15_CommentTextareaWrapsCJKAndClickOutsidePreservesDraft(t *testing.T) {
	singleH := editorCommentTextareaHeight("Hi", 20, 18, 1, 5, 220, 13)
	longCJK := strings.Repeat("这是一个很长的中文评论用来测试自动换行高度", 4)
	wrapH := editorCommentTextareaHeight(longCJK, 20, 18, 1, 5, 220, 13)
	maxH := float32(20 + 4*18)
	if wrapH <= singleH {
		t.Fatalf("expected wrapped CJK height > single-line %.1f, got %.1f", singleH, wrapH)
	}
	if wrapH > maxH {
		t.Fatalf("expected height clamped to %.1f, got %.1f", maxH, wrapH)
	}

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_p115", tiptap.MarkdownToDocBytes("Paragraph text"))
	ed.commentPop = commentPopoverState{
		mode:       commentPopCompose,
		blockID:    ed.doc.Blocks[0].ID,
		scope:      model.CommentScopeBlock,
		anchorRect: ui.Rect{X: 300, Y: 120, W: 80, H: 20},
		draftText:  "Unsent draft",
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{NoteID: "n_p115", PaperWidth: contracts.WidthStandard})
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.ClickAt(20, 650)
	tt.Frame()
	if ed.commentPop.mode != commentPopCompose || ed.commentPop.draftText != "Unsent draft" {
		t.Fatalf("expected click-outside with unsent draft to keep popover open, got mode=%v draft=%q", ed.commentPop.mode, ed.commentPop.draftText)
	}
}

// [P1-16] Selection toolbar dropdowns clamp vertically and flip above when near the bottom edge.
func TestUXAudit_P1_16_SelectionToolbarDropdownsStayInViewport(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_p116", tiptap.MarkdownToDocBytes("Bottom line text"))
	blk := ed.doc.Blocks[0]
	st := ed.getOrSyncRichState(blk)
	st.doc.SetSelection(0, 6)
	ed.focusedBlockID = blk.ID
	ed.toolbarDropdown = tbDropColor
	// Force selection anchor near bottom of a 420pt viewport.
	ed.focusedAnchorBounds = ui.Rect{X: 120, Y: 390, W: 400, H: 24}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.renderSelectionToolbarOverlay(c, contracts.BlockEditorProps{NoteID: "n_p116", PaperWidth: contracts.WidthStandard})
	}, 900, 420, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tbNode, okTB := tt.Access("Color")
	topLbl, okTop := tt.Find("Text color")
	botBtn, okBot := tt.Find("Reset to default")
	if !okTB || !okTop || !okBot {
		t.Fatalf("expected selection toolbar and tb-color-menu rendered, okTB=%v okTop=%v okBot=%v", okTB, okTop, okBot)
	}
	if botBtn.Y+botBtn.H > 420 {
		t.Fatalf("tb-color-menu overflowed viewport bottom: Y=%.1f H=%.1f (winH=420)", botBtn.Y, botBtn.H)
	}
	if topLbl.Y < 0 {
		t.Fatalf("tb-color-menu overflowed viewport top: Y=%.1f", topLbl.Y)
	}
	if botBtn.Y >= tbNode.Bounds.Y {
		t.Fatalf("expected tb-color-menu flipped above toolbar near bottom edge (botY=%.1f tbY=%.1f)", botBtn.Y, tbNode.Bounds.Y)
	}
}

// [P1-17] dismissOverlays closes strictly ONE topmost layer per call; lightboxes beat outer drawer Esc via Modal().
func TestUXAudit_P1_17_LayeredDismissAndLightboxModalEsc(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_p117", tiptap.MarkdownToDocBytes("# Heading\n\nBody"))
	blk := ed.doc.Blocks[1]

	ed.blockMenuID = blk.ID
	ed.blockMenuSubTurn = true
	ed.find.open = true
	ed.tocOpen = true

	if !ed.dismissOverlays() || ed.blockMenuSubTurn || ed.blockMenuID != blk.ID || !ed.find.open || !ed.tocOpen {
		t.Fatalf("1st dismiss should step back only blockMenuSubTurn: sub=%v menu=%q find=%v toc=%v",
			ed.blockMenuSubTurn, ed.blockMenuID, ed.find.open, ed.tocOpen)
	}
	if !ed.dismissOverlays() || ed.blockMenuID != "" || !ed.find.open || !ed.tocOpen {
		t.Fatalf("2nd dismiss should close only blockMenuID: menu=%q find=%v toc=%v",
			ed.blockMenuID, ed.find.open, ed.tocOpen)
	}
	if !ed.dismissOverlays() || ed.find.open || !ed.tocOpen {
		t.Fatalf("3rd dismiss should close only find: find=%v toc=%v", ed.find.open, ed.tocOpen)
	}
	if !ed.dismissOverlays() || ed.tocOpen {
		t.Fatalf("4th dismiss should close tocOpen: toc=%v", ed.tocOpen)
	}

	// Modal lightbox Esc beats outer host drawer c.Shortcut(0, ui.KeyEscape).
	bmp := makeAuditTestBitmap(200, 200)
	edModal := New(contracts.BlockEditorDeps{
		GetBlobBitmap: func(string, int) *ui.Bitmap { return bmp },
	})
	edModal.SetDocument("n_p117_m", tiptap.MarkdownToDocBytes("# Heading\n\nBody"))
	edModal.lightboxImageSHA = "sha-modal"
	drawerOpen := true
	tt := ui.NewTesterWith(func(c *ui.Context) {
		rightW := float32(0)
		if drawerOpen {
			rightW = 320
		}
		edModal.Render(c, contracts.BlockEditorProps{
			NoteID:            "n_p117_m",
			PaperWidth:        contracts.WidthStandard,
			ShowTOC:           true,
			RightOverlayWidth: rightW,
		})
		if drawerOpen && c.Shortcut(0, ui.KeyEscape) {
			drawerOpen = false
		}
	}, 1100, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if edModal.lightboxImageSHA != "" {
		t.Fatal("expected Esc to close image lightbox")
	}
	if !drawerOpen {
		t.Fatal("expected background drawer to stay open when Esc closes modal image lightbox")
	}

	// Hover-only TOC must NOT steal Esc when a right-side drawer is open.
	tt.Frame()
	tocTrig, okTOC := tt.Access("Outline")
	if !okTOC {
		t.Fatal("expected Outline trigger visible when ShowTOC=true")
	}
	tt.Move(tocTrig.Bounds.X+tocTrig.Bounds.W/2, tocTrig.Bounds.Y+tocTrig.Bounds.H/2)
	tt.Frame()
	if !edModal.tocHoverSticky || edModal.tocOpen {
		t.Fatalf("expected hover-only TOC active, sticky=%v open=%v", edModal.tocHoverSticky, edModal.tocOpen)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if drawerOpen {
		t.Fatal("expected drawer to receive Esc instead of hover-only TOC stealing it")
	}
}

// [P1-18] Read-only Version History preview allows local toggle expand/collapse without OnChange,
// and hides wb-lightbox-edit in whiteboard lightbox.
func TestUXAudit_P1_18_ReadOnlyToggleAndWhiteboardLightboxEditGated(t *testing.T) {
	doc := &DocumentAST{Blocks: []*BlockNode{{
		ID:    "tg1",
		Type:  "toggleBlock",
		Attrs: map[string]any{"open": false},
		Children: []*BlockNode{
			{ID: "tgs1", Type: "toggleBlockSummary", Inlines: []InlineNode{{Type: "text", Text: "Summary"}}},
			NewParagraphBlock("Hidden inside toggle"),
		},
	}}}
	changeCount := 0
	ed := New(contracts.BlockEditorDeps{
		OnOpenWhiteboardModal: func(string) {},
	})
	ed.SetDocument("n_p118", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_p118",
		PaperWidth: contracts.WidthStandard,
		ReadOnly:   true,
		OnChange:   func(contracts.EditorChange) { changeCount++ },
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	if err := tt.Click("Expand toggle"); err != nil {
		t.Fatalf("failed to click read-only toggle trigger: %v", err)
	}
	tt.Frame()
	if !ed.doc.Blocks[0].IsToggleOpen() {
		t.Fatal("expected toggle to expand locally in ReadOnly preview")
	}
	if changeCount != 0 {
		t.Fatalf("expected ReadOnly toggle not to emit OnChange, got %d", changeCount)
	}

	// Open whiteboard lightbox in ReadOnly mode -> wb-lightbox-edit must be hidden.
	ed.previewWhiteboardID = "wb-ro"
	ed.previewWhiteboardTitle = "Architecture"
	tt.Frame()
	if _, found := tt.Access("Edit canvas"); found {
		t.Fatal("expected wb-lightbox-edit button hidden in ReadOnly mode")
	}
	if _, found := tt.Access("Close"); !found {
		t.Fatal("expected wb-lightbox-close button visible in ReadOnly mode")
	}
}
