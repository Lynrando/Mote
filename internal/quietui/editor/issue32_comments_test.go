package editor

import (
	"encoding/json"
	"image"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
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

	// Open thread -> Notion warm amber wash (stronger when active)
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

	// 3. Submit comment -> verify ProseMirror `comment` mark, right-margin pill (0.0pt text reflow!), and amber highlight!
	ed.commentPop.draftText = "Double-check Raft leader lease timeout."
	ed.submitCommentComposer(props)
	// Close popover so we measure amber pixels solely on the document canvas (not popover quote bar)
	ed.closeCommentPopover()
	tt.Frame()
	tt.Frame()

	savedJSON := string(ed.GetDocumentJSON())
	if !strings.Contains(savedJSON, `"type":"comment"`) {
		t.Fatalf("expected comment mark in GetDocumentJSON(): %s", savedJSON)
	}

	if _, okPill := tt.Access("Block comments (1)"); !okPill {
		t.Fatalf("expected right-margin 'Block comments (1)' pill; got %+v", tt.AccessAll())
	}
	bodyAfter, okAfter := findAccessBlock(tt, "paragraph", 1)
	if !okAfter || bodyAfter.W != bodyBefore.W {
		t.Fatalf("expected 0.0pt text reflow when right-margin comment pill appears: width before=%v after=%v", bodyBefore.W, bodyAfter.W)
	}

	openAmber := countAmberPixels(tt.Image())
	if openAmber <= baselineAmber+20 {
		t.Fatalf("expected warm amber highlight + underline pixels on open commented text (baseline=%d, open=%d)", baselineAmber, openAmber)
	}

	// 4. Click right-margin pill -> opens Anchored Comment Thread Popover -> click "Resolve" -> clears amber highlight!
	tt.Click("Block comments (1)")
	tt.Frame()
	if ed.commentPop.mode != commentPopThread {
		t.Fatalf("expected clicking block comment pill to open thread popover, got mode=%v", ed.commentPop.mode)
	}
	if _, okRes := tt.Access("Resolve"); !okRes {
		t.Fatalf("expected 'Resolve' button in thread popover; got %+v", tt.AccessAll())
	}
	tt.Click("Resolve")
	tt.Frame()
	tt.Frame()

	if ed.commentPop.mode != commentPopNone {
		t.Fatalf("expected resolving thread to close popover")
	}
	if _, stillPill := tt.Access("Block comments (1)"); stillPill {
		t.Fatalf("expected right-margin pill to disappear once all threads on block are resolved")
	}
	resolvedAmber := countAmberPixels(tt.Image())
	if resolvedAmber > baselineAmber+5 {
		t.Fatalf("expected resolved comment to have zero yellow wash and zero underline (baseline=%d, afterResolve=%d)", baselineAmber, resolvedAmber)
	}
}
