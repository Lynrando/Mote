package editor

import (
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/theme"
)

func countAmberPixels(img *image.RGBA) int {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	cnt := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			off := img.PixOffset(x, y)
			r, g, bl := img.Pix[off], img.Pix[off+1], img.Pix[off+2]
			// Warm amber wash / underline has high R & G and noticeably lower B on white canvas.
			if r >= 200 && g >= 135 && int(r)-int(bl) >= 35 && int(g)-int(bl) >= 20 {
				cnt++
			}
		}
	}
	return cnt
}

func TestIssue32CommentMarkLosslessRoundTripWithBoldItalicAndNoteLink(t *testing.T) {
	inlines := []InlineNode{
		{Type: "text", Text: "Plain lead, "},
		{
			Type: "text",
			Text: "bold commented phrase",
			Marks: []Mark{
				{Type: "bold"},
				{Type: "italic"},
				{Type: "comment", Attrs: map[string]any{"threadId": "th_alpha"}},
			},
		},
		{Type: "text", Text: " and "},
		{
			Type:  "noteLink",
			Attrs: map[string]any{"targetId": "note_123", "label": "Spec Doc", "heading": "", "trigger": "wikilink"},
		},
		{
			Type: "text",
			Text: " overlapping comments",
			Marks: []Mark{
				{Type: "comment", Attrs: map[string]any{"threadId": "th_alpha"}},
				{Type: "comment", Attrs: map[string]any{"threadId": "th_beta"}},
			},
		},
	}

	for _, dark := range []bool{false, true} {
		theme.WithDark(dark, func() {
			reg := newInlineRegistry()
			rt := InlinesToRichText(inlines, reg)
			round := RichTextToInlines(rt, reg)
			if len(round) != len(inlines) {
				t.Fatalf("dark=%v: len(round)=%d, want %d (%+v)", dark, len(round), len(inlines), round)
			}
			// Verify bold + italic + comment preserved together on span 1
			m1 := round[1].Marks
			hasBold, hasItalic, hasAlpha := false, false, false
			for _, m := range m1 {
				switch m.Type {
				case "bold":
					hasBold = true
				case "italic":
					hasItalic = true
				case "comment":
					if m.Attrs["threadId"] == "th_alpha" {
						hasAlpha = true
					}
				}
			}
			if !hasBold || !hasItalic || !hasAlpha {
				t.Fatalf("dark=%v: expected bold+italic+comment(th_alpha), got %+v", dark, m1)
			}
			// Verify noteLink preserved verbatim
			if round[3].Type != "noteLink" || round[3].Attrs["targetId"] != "note_123" {
				t.Fatalf("dark=%v: expected noteLink preserved, got %+v", dark, round[3])
			}
			// Verify overlapping comment marks preserved
			var cIDs []string
			for _, m := range round[4].Marks {
				if m.Type == "comment" {
					cIDs = append(cIDs, attrStr(m.Attrs, "threadId"))
				}
			}
			if strings.Join(cIDs, ",") != "th_alpha,th_beta" {
				t.Fatalf("dark=%v: expected overlapping comment IDs th_alpha,th_beta, got %v", dark, cIDs)
			}
		})
	}

	// Verify full ProseMirror JSON encode -> decode round-trip
	doc := &DocumentAST{
		Blocks: []*BlockNode{{
			ID:      "blk_test",
			Type:    "paragraph",
			Inlines: inlines,
		}},
	}
	encoded := EncodeDocument(doc)
	if !strings.Contains(string(encoded), `"type":"comment"`) || !strings.Contains(string(encoded), `"th_alpha"`) {
		t.Fatalf("expected comment marks in encoded JSON: %s", string(encoded))
	}
	decoded := DecodeDocument(encoded)
	reEncoded := EncodeDocument(decoded)
	var a, b any
	_ = json.Unmarshal(encoded, &a)
	_ = json.Unmarshal(reEncoded, &b)
	rawA, _ := json.Marshal(a)
	rawB, _ := json.Marshal(b)
	if string(rawA) != string(rawB) {
		t.Fatalf("JSON round-trip mismatch:\n got: %s\nwant: %s", string(rawB), string(rawA))
	}
}

func TestIssue32StyleCommentSpanOpenVsResolvedParity(t *testing.T) {
	openSet := map[string]bool{"th_open": true, "th_resolved": false}
	isOpen := func(id string) bool { return openSet[id] }

	// Resolved thread -> zero wash, zero underline
	var resolvedSpan ui.Span
	theme.WithDark(false, func() {
		StyleCommentSpan("cm:th_resolved", &resolvedSpan, isOpen, "")
	})
	if resolvedSpan.Background.A != 0 || resolvedSpan.Underline {
		t.Fatalf("expected resolved span to have 0 wash and 0 underline, got %+v", resolvedSpan)
	}

	// Open thread -> Mote warm amber wash (stronger when active)
	var openLight, activeLight, openDark ui.Span
	theme.WithDark(false, func() {
		StyleCommentSpan("cm:th_open", &openLight, isOpen, "")
		StyleCommentSpan("cm:th_open", &activeLight, isOpen, "th_open")
	})
	theme.WithDark(true, func() {
		StyleCommentSpan("cm:th_open", &openDark, isOpen, "")
	})
	if openLight.Background.R != 255 || openLight.Background.G != 212 || openLight.Background.A == 0 {
		t.Fatalf("unexpected light open wash: %+v", openLight.Background)
	}
	if activeLight.Background.A <= openLight.Background.A {
		t.Fatalf("expected active wash alpha (%d) > normal open wash alpha (%d)", activeLight.Background.A, openLight.Background.A)
	}
	if openDark.Background.R != 255 || openDark.Background.G != 204 || openDark.Background.A == 0 {
		t.Fatalf("unexpected dark open wash: %+v", openDark.Background)
	}
}

func TestIssue32BubbleMenuCommentShortcutHighlightAndResolve(t *testing.T) {
	pTop := NewParagraphBlock("Header spacer paragraph so bubble toolbar has room")
	pBody := NewParagraphBlock("Review the critical consensus algorithm before shipping.")
	doc := &DocumentAST{Blocks: []*BlockNode{pTop, pBody}}

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("note_comments_ui", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "note_comments_ui",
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

	baselineAmber := countAmberPixels(tt.Image())

	bodyBlk := ed.doc.Blocks[1]
	bodyBefore, okBefore := findAccessBlock(tt, "paragraph", 1)
	if !okBefore {
		t.Fatal("expected second paragraph in accessibility tree")
	}

	// 1. Select "critical consensus" -> verify Bubble Menu includes "Comment" button alongside "Link"
	stBody := ed.getOrSyncRichState(bodyBlk)
	ed.focusedBlockID = bodyBlk.ID
	ed.requestFocusBlockID = bodyBlk.ID
	tt.Frame()
	stBody.doc.SetSelection(11, 29)
	tt.Frame()

	if _, okCommentBtn := tt.Access("Comment"); !okCommentBtn {
		t.Fatalf("expected 'Comment' button in Selection Bubble Menu; got %+v", tt.AccessAll())
	}

	// 2. Click Bubble Menu "Comment" button -> opens Comment Composer with quoted text
	tt.Click("Comment")
	tt.Frame()
	if ed.commentPop.mode != commentPopCompose || ed.commentPop.quoteText != "critical consensus" {
		t.Fatalf("expected inline comment composer with quote 'critical consensus', got %+v", ed.commentPop)
	}

	// Close with Esc (dismissOverlays) and re-open via ⌘⇧M keyboard shortcut to verify both entry paths!
	if !ed.dismissOverlays() {
		t.Fatalf("expected dismissOverlays to return true when comment composer is open")
	}
	tt.Frame()
	if ed.commentPop.mode != commentPopNone {
		t.Fatalf("expected Esc to close comment composer")
	}

	ed.focusedBlockID = bodyBlk.ID
	ed.requestFocusBlockID = bodyBlk.ID
	stBody.doc.SetSelection(11, 29)
	tt.Frame()
	ed.handleRichBlockKey(nil, bodyBlk, stBody, ui.KeyM, ui.Cmd|ui.Shift, props)
	tt.Frame()
	if ed.commentPop.mode != commentPopCompose || ed.commentPop.quoteText != "critical consensus" {
		t.Fatalf("expected ⌘⇧M to open inline comment composer, got %+v", ed.commentPop)
	}

	// 3. Submit comment -> verify ProseMirror `comment` mark, side-by-side right-margin card (0.0pt text reflow!), and amber highlight!
	ed.commentPop.draftText = "Double-check Raft leader lease timeout."
	ed.submitCommentComposer(props)
	ed.closeCommentPopover()
	tt.Frame()
	tt.Frame()

	savedJSON := string(ed.GetDocumentJSON())
	if !strings.Contains(savedJSON, `"type":"comment"`) {
		t.Fatalf("expected comment mark in GetDocumentJSON(): %s", savedJSON)
	}

	bodyAfter, okAfter := findAccessBlock(tt, "paragraph", 1)
	if !okAfter || bodyAfter.W != bodyBefore.W {
		t.Fatalf("expected 0.0pt text reflow when right-margin comment card appears: width before=%v after=%v", bodyBefore.W, bodyAfter.W)
	}
	commentBodyAcc, okBody := tt.Access("Double-check Raft leader lease timeout.")
	if !okBody {
		t.Fatalf("expected side-by-side right-margin comment card visible at 1040pt width; texts=%v", tt.Texts())
	}
	if commentBodyAcc.Bounds.X <= bodyAfter.X+bodyAfter.W {
		t.Fatalf("expected margin comment card strictly to the right of prose (proseRight=%.1f, cardX=%.1f)",
			bodyAfter.X+bodyAfter.W, commentBodyAcc.Bounds.X)
	}
	if _, hasResolve := tt.Access("Resolve"); hasResolve {
		t.Fatalf("Resolve button must not appear in simplified comment card")
	}
	if _, hasDupDel := tt.Access("Delete thread"); hasDupDel {
		t.Fatalf("duplicate header 'Delete thread' button must not appear in comment card")
	}

	openAmber := countAmberPixels(tt.Image())
	if openAmber <= baselineAmber+20 {
		t.Fatalf("expected warm amber highlight + underline pixels on commented text (baseline=%d, open=%d)", baselineAmber, openAmber)
	}

	// 4. Hover comment message in margin card -> single Edit + Delete button -> delete clears card & amber highlight!
	tt.Move(commentBodyAcc.Bounds.X+12, commentBodyAcc.Bounds.Y+8)
	tt.Frame()
	delCount := 0
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && strings.Contains(acc.Name, "Delete") {
			delCount++
		}
	}
	if delCount != 1 {
		t.Fatalf("expected exactly 1 delete button on hover (no duplicate header trash), got %d; accs=%+v", delCount, tt.AccessAll())
	}
	if err := tt.Click("Delete comment"); err != nil {
		t.Fatalf("click Delete comment: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if tt.HasText("Double-check Raft leader lease timeout.") {
		t.Fatalf("expected margin comment card to disappear after Delete comment")
	}
	afterDeleteAmber := countAmberPixels(tt.Image())
	if afterDeleteAmber > baselineAmber+5 {
		t.Fatalf("expected deleted comment to have zero yellow wash and zero underline (baseline=%d, afterDelete=%d)", baselineAmber, afterDeleteAmber)
	}
}

func TestFindEnterNavigationCalloutGutterNoOverlapMarginRailAndHoverPreview(t *testing.T) {
	// 1. In-page Find (⌘F): Enter advances match counter, Shift+Enter steps backward.
	findDoc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("Bo one alpha"),
			NewParagraphBlock("Bo two beta"),
			NewParagraphBlock("Bo three gamma"),
			NewParagraphBlock("Bo four delta"),
		},
	}
	edFind := New(contracts.BlockEditorDeps{})
	edFind.SetDocument("note_find_enter", EncodeDocument(findDoc))
	findProps := contracts.BlockEditorProps{NoteID: "note_find_enter", PaperWidth: contracts.WidthStandard}
	ttFind := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { edFind.Render(c, findProps) })
	}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttFind.Frame()
	edFind.OpenFindReplace(false)
	ttFind.Frame()
	ttFind.Type("Bo")
	ttFind.Frame()
	if !ttFind.HasText("1 / 4") {
		t.Fatalf("expected initial find counter '1 / 4'; texts=%v", ttFind.Texts())
	}
	ttFind.Key(0, ui.KeyEnter)
	ttFind.Frame()
	if !ttFind.HasText("2 / 4") {
		t.Fatalf("expected Enter in Find input to jump to '2 / 4'; texts=%v", ttFind.Texts())
	}
	ttFind.Key(0, ui.KeyEnter)
	ttFind.Frame()
	if !ttFind.HasText("3 / 4") {
		t.Fatalf("expected second Enter in Find input to jump to '3 / 4'; texts=%v", ttFind.Texts())
	}
	ttFind.Key(ui.Shift, ui.KeyEnter)
	ttFind.Frame()
	if !ttFind.HasText("2 / 4") {
		t.Fatalf("expected Shift+Enter in Find input to jump back to '2 / 4'; texts=%v", ttFind.Texts())
	}

	// 2. Narrow viewport (900x640): Callout inline comment pill sits strictly OUTSIDE callout text,
	//    and hovering the pill reveals the floating comment preview card without duplicate buttons.
	calloutChild := &BlockNode{
		ID:   "blk_callout_p",
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "Auto-direct transport: When Mote desktop is open, CLI & MCP commands sync over local HTTP + SSE; "},
			{Type: "text", Text: "when closed, they fall back seamlessly", Marks: []Mark{{Type: "comment", Attrs: map[string]any{"threadId": "th_callout"}}}},
			{Type: "text", Text: "."},
		},
	}
	calloutBlk := &BlockNode{
		ID:       "blk_callout",
		Type:     "callout",
		Attrs:    map[string]any{"variant": "info", "emoji": "🤖"},
		Children: []*BlockNode{calloutChild},
	}
	nowMs := time.Now().UnixMilli()
	calloutThreads := []model.CommentThread{
		{
			ID: "th_callout", NoteID: "note_callout_cm", Scope: model.CommentScopeInline,
			BlockID: calloutChild.ID, QuoteText: "when closed, they fall back seamlessly",
			CreatedAt: nowMs, UpdatedAt: nowMs,
			Messages: []model.CommentMessage{{ID: "m_c1", ThreadID: "th_callout", Author: "You", Body: "Verify fallback path", CreatedAt: nowMs}},
		},
	}
	edNarrow := New(contracts.BlockEditorDeps{})
	edNarrow.SetDocument("note_callout_cm", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{calloutBlk}}))
	narrowProps := contracts.BlockEditorProps{
		NoteID:         "note_callout_cm",
		PaperWidth:     contracts.WidthStandard,
		CommentThreads: calloutThreads,
	}
	ttNarrow := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { edNarrow.Render(c, narrowProps) })
	}, 900, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttNarrow.Frame()
	ttNarrow.Frame()

	pillAcc, okPill := ttNarrow.Access("Block comments (1)")
	if !okPill {
		t.Fatalf("expected outer-gutter 'Block comments (1)' badge in narrow viewport; accs=%+v", ttNarrow.AccessAll())
	}
	paraAcc, okPara := findAccessBlock(ttNarrow, "paragraph", 0)
	if !okPara {
		t.Fatalf("expected callout child paragraph in accessibility tree")
	}
	if pillAcc.Bounds.X < paraAcc.X+paraAcc.W {
		t.Fatalf("gutter comment badge MUST NOT overlap callout text: pill.X=%.1f, paraRight=%.1f",
			pillAcc.Bounds.X, paraAcc.X+paraAcc.W)
	}
	// Hover the gutter badge -> floating comment preview appears!
	ttNarrow.Move(pillAcc.Bounds.X+pillAcc.Bounds.W/2, pillAcc.Bounds.Y+pillAcc.Bounds.H/2)
	ttNarrow.Frame()
	ttNarrow.Frame()
	if !ttNarrow.HasText("Verify fallback path") {
		t.Fatalf("expected hovering gutter badge to show floating comment preview; texts=%v", ttNarrow.Texts())
	}
	if ttNarrow.HasText("Resolve") || ttNarrow.HasText("Delete thread") {
		t.Fatalf("hover preview card must not show Resolve or duplicate Delete thread; texts=%v", ttNarrow.Texts())
	}

	// 3. Wide viewport (1280x800): Multiple inline comments render directly side-by-side in right margin with zero overlap!
	p1 := &BlockNode{
		ID:   "blk_wide_1",
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "First paragraph with "},
			{Type: "text", Text: "alpha highlight", Marks: []Mark{{Type: "comment", Attrs: map[string]any{"threadId": "th_w1"}}}},
			{Type: "text", Text: "."},
		},
	}
	p2 := &BlockNode{
		ID:   "blk_wide_2",
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "Second paragraph with "},
			{Type: "text", Text: "beta highlight", Marks: []Mark{{Type: "comment", Attrs: map[string]any{"threadId": "th_w2"}}}},
			{Type: "text", Text: "."},
		},
	}
	wideThreads := []model.CommentThread{
		{
			ID: "th_w1", NoteID: "note_wide_cm", Scope: model.CommentScopeInline,
			BlockID: p1.ID, QuoteText: "alpha highlight", CreatedAt: nowMs, UpdatedAt: nowMs,
			Messages: []model.CommentMessage{{ID: "m_w1", ThreadID: "th_w1", Author: "You", Body: "Margin comment alpha", CreatedAt: nowMs}},
		},
		{
			ID: "th_w2", NoteID: "note_wide_cm", Scope: model.CommentScopeInline,
			BlockID: p2.ID, QuoteText: "beta highlight", CreatedAt: nowMs + 1, UpdatedAt: nowMs + 1,
			Messages: []model.CommentMessage{{ID: "m_w2", ThreadID: "th_w2", Author: "You", Body: "Margin comment beta", CreatedAt: nowMs + 1}},
		},
	}
	edWide := New(contracts.BlockEditorDeps{})
	edWide.SetDocument("note_wide_cm", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{p1, p2}}))
	wideProps := contracts.BlockEditorProps{
		NoteID:         "note_wide_cm",
		PaperWidth:     contracts.WidthStandard,
		CommentThreads: wideThreads,
	}
	ttWide := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { edWide.Render(c, wideProps) })
	}, 1280, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttWide.Frame()
	ttWide.Frame()
	ttWide.Frame()

	c1Acc, ok1 := ttWide.Access("Margin comment alpha")
	c2Acc, ok2 := ttWide.Access("Margin comment beta")
	if !ok1 || !ok2 {
		t.Fatalf("expected both margin comment cards visible directly at 1280pt width; texts=%v", ttWide.Texts())
	}
	wideP1, _ := findAccessBlock(ttWide, "paragraph", 0)
	if c1Acc.Bounds.X <= wideP1.X+wideP1.W || c2Acc.Bounds.X <= wideP1.X+wideP1.W {
		t.Fatalf("expected margin cards strictly to the right of prose (proseRight=%.1f, c1.X=%.1f, c2.X=%.1f)",
			wideP1.X+wideP1.W, c1Acc.Bounds.X, c2Acc.Bounds.X)
	}
	if c2Acc.Bounds.Y <= c1Acc.Bounds.Y+c1Acc.Bounds.H+20 {
		t.Fatalf("expected non-overlapping stacked margin cards (c1.Y=%.1f H=%.1f, c2.Y=%.1f)",
			c1Acc.Bounds.Y, c1Acc.Bounds.H, c2Acc.Bounds.Y)
	}
}

func TestMarginRailZeroJumpBlockHighlightAndNoDuplicateQuote(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	p1 := &BlockNode{
		ID:   "blk_zero_jump_1",
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "First line with "},
			{Type: "text", Text: "inline phrase", Marks: []Mark{{Type: "comment", Attrs: map[string]any{"threadId": "th_zj1"}}}},
			{Type: "text", Text: " right here."},
		},
	}
	p2 := NewParagraphBlock("Second paragraph carrying a block-level comment.")
	p2.ID = "blk_zero_jump_2"
	p2.SetAttr("id", p2.ID)

	threads := []model.CommentThread{
		{
			ID: "th_zj1", NoteID: "note_zj", Scope: model.CommentScopeInline,
			BlockID: p1.ID, QuoteText: "UNIQUE_UNRENDERED_QUOTE_SNIPPET",
			CreatedAt: nowMs, UpdatedAt: nowMs,
			Messages: []model.CommentMessage{
				{ID: "m_zj1", ThreadID: "th_zj1", Author: "You", Body: "Inline note alpha", CreatedAt: nowMs},
			},
		},
		{
			ID: "th_zj2", NoteID: "note_zj", Scope: model.CommentScopeBlock,
			BlockID: p2.ID,
			CreatedAt: nowMs + 1, UpdatedAt: nowMs + 1,
			Messages: []model.CommentMessage{
				{ID: "m_zj2", ThreadID: "th_zj2", Author: "You", Body: "Block note beta", CreatedAt: nowMs + 1},
			},
		},
	}

	activeID := ""
	ed := New(contracts.BlockEditorDeps{
		OnActiveCommentChange: func(tid string) {
			activeID = tid
		},
	})
	ed.SetDocument("note_zj", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{p1, p2}}))
	renderProps := func() contracts.BlockEditorProps {
		return contracts.BlockEditorProps{
			NoteID:                "note_zj",
			PaperWidth:            contracts.WidthStandard,
			CommentThreads:        threads,
			ActiveCommentThreadID: activeID,
		}
	}

	// Capture baseline amber pixels on p2's region BEFORE adding the block comment.
	ttBase := ui.NewTesterWith(func(c *ui.Context) {
		p := renderProps()
		p.CommentThreads = threads[:1]
		theme.WithDark(false, func() { ed.Render(c, p) })
	}, 1280, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttBase.Frame()
	ttBase.Frame()
	p2BaseRect, okP2Base := findAccessBlock(ttBase, "paragraph", 1)
	if !okP2Base {
		t.Fatal("expected second paragraph in baseline tester")
	}
	countRegionAmber := func(img *image.RGBA, r ui.Rect) int {
		if img == nil {
			return 0
		}
		b := img.Bounds()
		x0 := max(b.Min.X, int(r.X)-8)
		x1 := min(b.Max.X, int(r.X+r.W)+12)
		y0 := max(b.Min.Y, int(r.Y)-6)
		y1 := min(b.Max.Y, int(r.Y+r.H)+6)
		cnt := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				off := img.PixOffset(x, y)
				rd, gr, bl := img.Pix[off], img.Pix[off+1], img.Pix[off+2]
				if rd >= 200 && gr >= 135 && int(rd)-int(bl) >= 25 && int(gr)-int(bl) >= 15 {
					cnt++
				}
			}
		}
		return cnt
	}
	baseP2Amber := countRegionAmber(ttBase.Image(), p2BaseRect)

	// Now render with BOTH inline comment (th_zj1) and block comment (th_zj2).
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { ed.Render(c, renderProps()) })
	}, 1280, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()
	tt.Frame()

	// 1. Verify redundant QuoteText is NOT rendered inside the inline comment card!
	if tt.HasText("UNIQUE_UNRENDERED_QUOTE_SNIPPET") {
		t.Fatalf("expected inline comment card NOT to repeat QuoteText; texts=%v", tt.Texts())
	}

	// 2. Verify zero vertical jump and zero hover flicker across Card 1, gap boundary, lower half of Card 2, and active clicks!
	c1, ok1 := tt.Access("Inline note alpha")
	c2, ok2 := tt.Access("Block note beta")
	if !ok1 || !ok2 {
		t.Fatalf("expected both margin cards visible; texts=%v", tt.Texts())
	}
	origY1, origY2 := c1.Bounds.Y, c2.Bounds.Y

	// Verify block comment on p2 already has subtle warm amber indicator at rest.
	p2Rect, _ := findAccessBlock(tt, "paragraph", 1)
	restP2Amber := countRegionAmber(tt.Image(), p2Rect)
	if restP2Amber <= baseP2Amber {
		t.Fatalf("expected block-level comment to render subtle warm amber indicator at rest (base=%d, rest=%d)", baseP2Amber, restP2Amber)
	}

	// Move across Card 1, mid-gap boundary, top of Card 2, lower half of Card 2, and click both cards.
	probePoints := [][2]float32{
		{c1.Bounds.X + 20, c1.Bounds.Y + 8},
		{c1.Bounds.X + 20, (c1.Bounds.Y + c2.Bounds.Y) / 2},
		{c2.Bounds.X + 20, c2.Bounds.Y + 4},
		{c2.Bounds.X + 20, c2.Bounds.Y + c2.Bounds.H + 24},
	}
	for idx, pt := range probePoints {
		tt.Move(pt[0], pt[1])
		tt.Frame()
		tt.Frame()
		cur1, _ := tt.Access("Inline note alpha")
		cur2, _ := tt.Access("Block note beta")
		if absFloat32(cur1.Bounds.Y-origY1) > 0.5 || absFloat32(cur2.Bounds.Y-origY2) > 0.5 {
			t.Fatalf("probe %d caused vertical jump: c1.Y %.1f->%.1f, c2.Y %.1f->%.1f",
				idx, origY1, cur1.Bounds.Y, origY2, cur2.Bounds.Y)
		}
	}

	// Click Card 2 (block comment) -> 0.0pt vertical jump AND bright warm amber highlight ring on p2!
	tt.ClickAt(c2.Bounds.X+20, c2.Bounds.Y+8)
	tt.Frame()
	tt.Frame()
	if activeID != "th_zj2" {
		t.Fatalf("expected clicking Card 2 to activate th_zj2, got %q", activeID)
	}
	afterClick1, _ := tt.Access("Inline note alpha")
	afterClick2, _ := tt.Access("Block note beta")
	if absFloat32(afterClick1.Bounds.Y-origY1) > 0.5 || absFloat32(afterClick2.Bounds.Y-origY2) > 0.5 {
		t.Fatalf("clicking Card 2 caused vertical jump: c1.Y %.1f->%.1f, c2.Y %.1f->%.1f",
			origY1, afterClick1.Bounds.Y, origY2, afterClick2.Bounds.Y)
	}
	activeP2Amber := countRegionAmber(tt.Image(), p2Rect)
	if activeP2Amber <= restP2Amber+30 {
		t.Fatalf("expected active/hovered block comment card to draw bright amber highlight on target block (rest=%d, active=%d)",
			restP2Amber, activeP2Amber)
	}
}

func TestMarginCommentsStaySyncedAcrossDeepScroll(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	blocks := make([]*BlockNode, 0, 26)
	blocks = append(blocks, NewHeadingBlock(1, "Long Scrollable Document"))
	for i := 0; i < 25; i++ {
		switch i {
		case 10:
			p := &BlockNode{
				ID:   nextBlockID(),
				Type: "paragraph",
				Inlines: []InlineNode{
					{Type: "text", Text: "Mid-document paragraph with "},
					{
						Type:  "text",
						Text:  "anchored inline phrase",
						Marks: []Mark{{Type: "comment", Attrs: map[string]any{"threadId": "th_scroll_inline"}}},
					},
					{Type: "text", Text: " for scroll sync testing."},
				},
			}
			blocks = append(blocks, p)
		case 18:
			blocks = append(blocks, NewParagraphBlock("Lower target block for deep scroll comment sync."))
		default:
			blocks = append(blocks, NewParagraphBlock("Filler paragraph line to make the note tall enough for deep vertical scrolling beyond spreadTopY <= 0."))
		}
	}
	ed.SetDocument("note_scroll_sync", EncodeDocument(&DocumentAST{Blocks: blocks}))

	inlineBlk := ed.doc.Blocks[11]
	blockTarget := ed.doc.Blocks[19]
	now := time.Now().UnixMilli()
	threads := []model.CommentThread{
		{
			ID:        "th_scroll_inline",
			NoteID:    "note_scroll_sync",
			Scope:     model.CommentScopeInline,
			BlockID:   inlineBlk.ID,
			QuoteText: "anchored inline phrase",
			CreatedAt: now - 2000,
			UpdatedAt: now - 2000,
			Messages: []model.CommentMessage{
				{ID: "m_si", ThreadID: "th_scroll_inline", Author: "You", Body: "Inline scroll sync card", CreatedAt: now - 2000},
			},
		},
		{
			ID:        "th_scroll_block",
			NoteID:    "note_scroll_sync",
			Scope:     model.CommentScopeBlock,
			BlockID:   blockTarget.ID,
			CreatedAt: now - 1000,
			UpdatedAt: now - 1000,
			Messages: []model.CommentMessage{
				{ID: "m_sb", ThreadID: "th_scroll_block", Author: "You", Body: "Block scroll sync card", CreatedAt: now - 1000},
			},
		},
	}

	props := contracts.BlockEditorProps{
		NoteID:         "note_scroll_sync",
		PaperWidth:     contracts.WidthStandard,
		CommentThreads: threads,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1280, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()
	tt.Frame()

	measureOffsets := func(scrollY float32, assertZeroSingleFrameJump bool) (inlineCard, blockCard ui.AccessInfo, inlineAnchor, blockAnchor ui.Rect) {
		ed.scroll.Y = scrollY
		tt.Frame()
		inlineCard1, ok1 := tt.Access("Inline scroll sync card")
		blockCard1, ok2 := tt.Access("Block scroll sync card")
		if !ok1 || !ok2 {
			t.Fatalf("at scrollY=%.0f (frame 1) expected both margin cards accessible (ok1=%v ok2=%v)", scrollY, ok1, ok2)
		}
		card1YBefore := inlineCard1.Bounds.Y
		card2YBefore := blockCard1.Bounds.Y

		tt.Frame()
		inlineCard, _ = tt.Access("Inline scroll sync card")
		blockCard, _ = tt.Access("Block scroll sync card")
		if assertZeroSingleFrameJump {
			if absFloat32(inlineCard.Bounds.Y-card1YBefore) > 0.5 || absFloat32(blockCard.Bounds.Y-card2YBefore) > 0.5 {
				t.Fatalf("at scrollY=%.0f detected 1-frame scroll lag/jump: inline %.1f->%.1f, block %.1f->%.1f",
					scrollY, card1YBefore, inlineCard.Bounds.Y, card2YBefore, blockCard.Bounds.Y)
			}
		}
		var okA1, okA2 bool
		inlineAnchor, okA1 = ed.commentSpanRects["th_scroll_inline"]
		blockAnchor, okA2 = ed.commentBlockRects[blockTarget.ID]
		if !okA1 || !okA2 {
			t.Fatalf("at scrollY=%.0f expected live anchor rects (okA1=%v okA2=%v)", scrollY, okA1, okA2)
		}
		return inlineCard, blockCard, inlineAnchor, blockAnchor
	}

	// First pass across the document so lazy offscreen blocks settle to exact richtext heights.
	for _, sy := range []float32{0, 240, 360, 520, 0} {
		_, _, _, _ = measureOffsets(sy, false)
	}
	baseInCard, baseBlkCard, baseInAnchor, baseBlkAnchor := measureOffsets(0, true)
	baseInlineDelta := baseInCard.Bounds.Y - baseInAnchor.Y
	baseBlockDelta := baseBlkCard.Bounds.Y - baseBlkAnchor.Y
	baseInlineH := baseInCard.Bounds.H
	baseBlockH := baseBlkCard.Bounds.H

	// In mygo v0.11+, Tester.Access().Bounds is clipped to ancestor scroll viewports.
	assertSynced := func(kind string, sy float32, card ui.AccessInfo, anchor ui.Rect, baseDelta, baseH float32) {
		t.Helper()
		wantTop := anchor.Y + baseDelta
		wantBot := wantTop + baseH
		if card.Offscreen || card.Bounds.H <= 0 {
			if wantBot > 1.0 && wantTop < 599.0 {
				t.Fatalf("%s comment unexpectedly offscreen at scrollY=%.0f: wantTop=%.1f wantBot=%.1f bounds=%+v", kind, sy, wantTop, wantBot, card.Bounds)
			}
			return
		}
		if card.Bounds.Y <= 0.5 && card.Bounds.H < baseH-0.5 {
			gotBot := card.Bounds.Y + card.Bounds.H
			if absFloat32(gotBot-wantBot) > 1.0 {
				t.Fatalf("%s comment drifted while top-clipped at scrollY=%.0f: bottom=%.1f want=%.1f", kind, sy, gotBot, wantBot)
			}
			return
		}
		if gotD := card.Bounds.Y - anchor.Y; absFloat32(gotD-baseDelta) > 1.0 {
			t.Fatalf("%s comment drifted out of sync at scrollY=%.0f: delta=%.1f (baseline=%.1f)", kind, sy, gotD, baseDelta)
		}
	}

	// Scroll across spreadTopY == 0 (scrollY=48), negative (scrollY=240, 360), deep (scrollY=520), and back up (scrollY=120, 0).
	for _, sy := range []float32{48, 240, 360, 520, 120, 0} {
		inCard, blkCard, inAnchor, blkAnchor := measureOffsets(sy, true)
		if sy == 360 && (inCard.Offscreen || inCard.Bounds.H < baseInlineH-0.5) {
			t.Fatalf("expected inline comment unclipped at scrollY=360, got bounds=%+v offscreen=%v", inCard.Bounds, inCard.Offscreen)
		}
		assertSynced("inline", sy, inCard, inAnchor, baseInlineDelta, baseInlineH)
		assertSynced("block", sy, blkCard, blkAnchor, baseBlockDelta, baseBlockH)
	}
}
