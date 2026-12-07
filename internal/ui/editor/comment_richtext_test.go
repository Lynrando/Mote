package editor

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/design"
)

func TestCommentMarkdownRoundTripAndURLSanitization(t *testing.T) {
	urlCases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"https://example.com/docs?q=1#top", "https://example.com/docs?q=1#top", true},
		{"http://localhost:8080/test", "http://localhost:8080/test", true},
		{"mailto:alice@example.com", "mailto:alice@example.com", true},
		{"tel:+14155550100", "tel:+14155550100", true},
		{"example.com/spec", "https://example.com/spec", true},
		{"  docs.mote.app/guide  ", "https://docs.mote.app/guide", true},
		{"javascript:alert(1)", "", false},
		{"JAVASCRIPT:void(0)", "", false},
		{"data:text/html,<script>alert(1)</script>", "", false},
		{"file:///etc/passwd", "", false},
		{"vbscript:msgbox(1)", "", false},
		{"", "", false},
		{"   ", "", false},
		{"not-a-url", "", false},
	}
	for _, tc := range urlCases {
		got, ok := NormalizeCommentLinkURL(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("NormalizeCommentLinkURL(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}

	// Legacy plain-text Shift+Enter comments preserve single newline breaks across paragraphs.
	legacy := "Line 1\nLine 2\nLine 3"
	parsedLegacy := ParseCommentMarkdown(legacy)
	var legacyParas []string
	for _, p := range parsedLegacy.Paragraphs() {
		var sb strings.Builder
		for _, r := range p.Runs {
			sb.WriteString(r.Text)
		}
		legacyParas = append(legacyParas, sb.String())
	}
	if len(legacyParas) != 3 || legacyParas[0] != "Line 1" || legacyParas[1] != "Line 2" || legacyParas[2] != "Line 3" {
		t.Fatalf("legacy single-newline comment lost line breaks: got %q", legacyParas)
	}

	// Rich GFM / Notion-style comment body parses into structured runs & paragraph styles.
	richMD := strings.Join([]string{
		"Review **bold**, *italic*, <u>under</u>, ~~strike~~, `IsPersonAccount = true`, and [spec](https://example.com/spec).",
		"",
		"- Bullet alpha",
		"- Bullet beta",
		"",
		"1. First step",
		"2. Second step",
		"",
		"- [x] Checked item",
		"- [ ] Pending item",
		"",
		"> Quoted note on 中文 **加粗**",
		"",
		"```go",
		"x := 1 + 2",
		"```",
	}, "\n")
	rt := ParseCommentMarkdown(richMD)
	var (
		sawBold, sawItalic, sawUnderline, sawStrike, sawCode, sawLink bool
		sawBullet, sawNum, sawChecked, sawUnchecked, sawQuote, sawCB  bool
	)
	for _, p := range rt.Paragraphs() {
		if p.Style.List == richtext.Bullets {
			sawBullet = true
		}
		if p.Style.List == richtext.Numbers {
			sawNum = true
		}
		if p.Style.List == richtext.Tasks {
			if p.Style.Checked {
				sawChecked = true
			} else {
				sawUnchecked = true
			}
		}
		if p.Style.Quote {
			sawQuote = true
		}
		if p.Style.CodeBlock {
			sawCB = true
		}
		for _, r := range p.Runs {
			if r.Attributes.Weight >= 600 && strings.Contains(r.Text, "bold") {
				sawBold = true
			}
			if r.Attributes.Italic && strings.Contains(r.Text, "italic") {
				sawItalic = true
			}
			if r.Attributes.Underline && strings.Contains(r.Text, "under") {
				sawUnderline = true
			}
			if r.Attributes.Strikethrough && strings.Contains(r.Text, "strike") {
				sawStrike = true
			}
			if r.Attributes.Code && strings.Contains(r.Text, "IsPersonAccount = true") {
				sawCode = true
			}
			if r.Attributes.Link == "https://example.com/spec" && r.Text == "spec" {
				sawLink = true
			}
		}
	}
	if !sawBold || !sawItalic || !sawUnderline || !sawStrike || !sawCode || !sawLink {
		t.Fatalf("missing inline rich formats: bold=%v italic=%v under=%v strike=%v code=%v link=%v",
			sawBold, sawItalic, sawUnderline, sawStrike, sawCode, sawLink)
	}
	if !sawBullet || !sawNum || !sawChecked || !sawUnchecked || !sawQuote || !sawCB {
		t.Fatalf("missing block rich formats: bullet=%v num=%v checked=%v unchecked=%v quote=%v codeBlock=%v",
			sawBullet, sawNum, sawChecked, sawUnchecked, sawQuote, sawCB)
	}

	serialized := SerializeCommentMarkdown(rt)
	for _, needle := range []string{"**bold**", "IsPersonAccount = true", "https://example.com/spec", "Bullet alpha", "Quoted note", "x := 1 + 2"} {
		if !strings.Contains(serialized, needle) {
			t.Errorf("SerializeCommentMarkdown dropped %q; got:\n%s", needle, serialized)
		}
	}
	if got := SerializeCommentMarkdown(ParseCommentMarkdown("   \n\t  ")); got != "" {
		t.Errorf("whitespace-only serialized to %q, want empty", got)
	}

	preview := CommentBodyPlainPreview("Check **bold** and [docs](https://example.com) with `cmd`")
	if strings.Contains(preview, "**") || strings.Contains(preview, "[docs]") || !strings.Contains(preview, "bold") || !strings.Contains(preview, "docs") {
		t.Errorf("unexpected plain preview: %q", preview)
	}
}

func TestInlineCommentAnchorInNestedBlocksAndScrolledDocument(t *testing.T) {
	// Build a document with filler paragraphs pushing nested blocks well below y=360pt
	// so any regression that falls back to natY=16 immediately fails by >300pt.
	blocks := make([]*BlockNode, 0, 20)
	for i := 0; i < 12; i++ {
		blocks = append(blocks, NewParagraphBlock(fmt.Sprintf("Intro filler paragraph %02d for vertical offset verification.", i+1)))
	}

	bulletPara := NewParagraphBlock("Bullet target phrase inline here")
	bulletBlk := &BlockNode{
		ID:   "blk_bullet_list",
		Type: "bulletList",
		Children: []*BlockNode{{
			ID:       "blk_bullet_item",
			Type:     "listItem",
			Children: []*BlockNode{bulletPara},
		}},
	}
	blocks = append(blocks, bulletBlk)

	taskPara := NewParagraphBlock("Task target phrase inline here")
	taskBlk := &BlockNode{
		ID:   "blk_task_list",
		Type: "taskList",
		Children: []*BlockNode{{
			ID:       "blk_task_item",
			Type:     "taskItem",
			Attrs:    map[string]any{"checked": false},
			Children: []*BlockNode{taskPara},
		}},
	}
	blocks = append(blocks, taskBlk)

	cellPara := NewParagraphBlock("Cell target phrase inline here")
	tableBlk := &BlockNode{
		ID:   "blk_table",
		Type: "table",
		Children: []*BlockNode{{
			ID:   "blk_tr",
			Type: "tableRow",
			Children: []*BlockNode{
				{ID: "blk_tc1", Type: "tableCell", Children: []*BlockNode{NewParagraphBlock("Col A")}},
				{ID: "blk_tc2", Type: "tableCell", Children: []*BlockNode{cellPara}},
			},
		}},
	}
	blocks = append(blocks, tableBlk)

	quotePara := NewParagraphBlock("Quote target phrase inline here")
	quoteBlk := &BlockNode{
		ID:       "blk_quote",
		Type:     "blockquote",
		Children: []*BlockNode{quotePara},
	}
	blocks = append(blocks, quoteBlk)

	calloutPara := NewParagraphBlock("Callout target phrase inline here")
	calloutBlk := &BlockNode{
		ID:       "blk_callout",
		Type:     "callout",
		Attrs:    map[string]any{"icon": "info"},
		Children: []*BlockNode{calloutPara},
	}
	blocks = append(blocks, calloutBlk)

	toggleSummary := &BlockNode{
		ID:      "blk_toggle_summary",
		Type:    "toggleHeadingSummary",
		Attrs:   map[string]any{"level": 2},
		Inlines: []InlineNode{{Type: "text", Text: "Toggle heading target phrase"}},
	}
	toggleBlk := &BlockNode{
		ID:    "blk_toggle_heading",
		Type:  "toggleHeading",
		Attrs: map[string]any{"open": true, "level": 2},
		Children: []*BlockNode{
			toggleSummary,
			{ID: "blk_toggle_body", Type: "toggleContent", Children: []*BlockNode{NewParagraphBlock("Inside toggle")}},
		},
	}
	blocks = append(blocks, toggleBlk)

	rawJSON := EncodeDocument(&DocumentAST{Blocks: blocks})
	var threads []model.CommentThread

	ed := New(contracts.BlockEditorDeps{
		OnCreateComment: func(noteID string, in noteops.CreateCommentInput) (*model.CommentThread, error) {
			now := time.Now().UnixMilli()
			th := model.CommentThread{
				ID:        in.ID,
				NoteID:    noteID,
				Scope:     in.Scope,
				BlockID:   in.BlockID,
				QuoteText: in.Quote,
				CreatedAt: now,
				UpdatedAt: now,
				Messages: []model.CommentMessage{{
					ID:        model.NewUUIDv7(),
					ThreadID:  in.ID,
					Author:    "Tester",
					Body:      in.Body,
					CreatedAt: now,
					UpdatedAt: now,
				}},
			}
			threads = append(threads, th)
			return &th, nil
		},
	})
	ed.SetDocument("note_anchor_nested", rawJSON)

	makeProps := func() contracts.BlockEditorProps {
		return contracts.BlockEditorProps{
			NoteID:         "note_anchor_nested",
			PaperWidth:     contracts.WidthStandard,
			CommentThreads: threads,
		}
	}

	// Wide viewport: Margin Rail mode (1360x1000 so all nested blocks are rendered cleanly).
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			c.Root().Background(theme.BgBody())
			ed.Render(c, makeProps())
		})
	}, 1360, 1100, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	findByText := func(substr string) *BlockNode {
		var walk func([]*BlockNode) *BlockNode
		walk = func(nodes []*BlockNode) *BlockNode {
			for _, n := range nodes {
				if n == nil {
					continue
				}
				if strings.Contains(n.PlainText(), substr) && len(n.Children) == 0 {
					return n
				}
				if hit := walk(n.Children); hit != nil {
					return hit
				}
			}
			return nil
		}
		return walk(ed.doc.Blocks)
	}

	targets := []struct {
		name   string
		substr string
		lo     int
		hi     int
	}{
		{"bulletItem", "Bullet target phrase", 7, 13},
		{"taskItem", "Task target phrase", 5, 11},
		{"tableCell", "Cell target phrase", 5, 11},
		{"blockquote", "Quote target phrase", 6, 12},
		{"callout", "Callout target phrase", 8, 14},
		{"toggleHeadingSummary", "Toggle heading target phrase", 15, 21},
	}

	for _, tc := range targets {
		targetBlk := findByText(tc.substr)
		if targetBlk == nil {
			t.Fatalf("%s: block containing %q not found", tc.name, tc.substr)
		}
		loc, ok := ed.doc.FindBlock(targetBlk.ID)
		if !ok || loc.Block == nil {
			t.Fatalf("%s: block %q not found", tc.name, targetBlk.ID)
		}
		br, hasRect := ed.commentBlockRects[targetBlk.ID]
		if !hasRect || br.Y < 320 {
			t.Fatalf("%s: expected recorded block rect below y=320, got ok=%v rect=%+v", tc.name, hasRect, br)
		}
		st := ed.getOrSyncRichState(loc.Block)
		st.doc.SetSelection(tc.lo, tc.hi)
		ed.focusedBlockID = targetBlk.ID
		ed.focusedAnchorBounds = br

		ed.openInlineCommentComposer(loc.Block, loc, st, makeProps())
		tt.Frame()
		tt.Frame()

		if !ed.useMarginRailThisFrame {
			t.Fatalf("%s: expected wide margin rail active", tc.name)
		}
		compAcc, okComp := tt.Access("Add a comment…")
		if !okComp {
			t.Fatalf("%s: margin comment composer not found in access tree", tc.name)
		}
		compRect := compAcc.Bounds
		curBlkRect := ed.commentBlockRects[targetBlk.ID]
		diff := absFloat32(compRect.Y - curBlkRect.Y)
		if compRect.Y < 200 || diff > 48 {
			t.Fatalf("%s: composer jumped away from selection: compY=%.1f blockY=%.1f diff=%.1f",
				tc.name, compRect.Y, curBlkRect.Y, diff)
		}
		ed.closeCommentPopover()
		tt.Frame()
	}

	// Submit a rich inline comment on the lower table cell and confirm the persisted card stays beside it.
	decodedCell := findByText("Cell target phrase")
	locCell, _ := ed.doc.FindBlock(decodedCell.ID)
	stCell := ed.getOrSyncRichState(locCell.Block)
	stCell.doc.SetSelection(5, 11)
	ed.focusedBlockID = decodedCell.ID
	ed.focusedAnchorBounds = ed.commentBlockRects[decodedCell.ID]
	ed.openInlineCommentComposer(locCell.Block, locCell, stCell, makeProps())
	ed.commentPop.draftText = "Check **table** cell `value`"
	ed.submitCommentComposer(makeProps())
	tt.Frame()
	tt.Frame()

	if len(threads) != 1 {
		t.Fatalf("expected 1 created thread, got %d", len(threads))
	}
	cardRect, okCard := tt.Find("Check table cell value")
	if !okCard {
		t.Fatalf("persisted margin comment card text not found; texts=%v", tt.Texts())
	}
	cellRect := ed.commentBlockRects[decodedCell.ID]
	if diff := absFloat32(cardRect.Y - cellRect.Y); cardRect.Y < 250 || diff > 80 {
		t.Fatalf("submitted inline thread card jumped away from table cell: cardY=%.1f cellY=%.1f diff=%.1f",
			cardRect.Y, cellRect.Y, diff)
	}

	// Narrow viewport: floating popover anchors beside the lower bullet selection, not at y=16.
	threads = nil
	ttNarrow := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			c.Root().Background(theme.BgBody())
			ed.Render(c, makeProps())
		})
	}, 780, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttNarrow.Frame()
	ttNarrow.Frame()

	decodedBullet := findByText("Bullet target phrase")
	locBullet, _ := ed.doc.FindBlock(decodedBullet.ID)
	stBullet := ed.getOrSyncRichState(locBullet.Block)
	stBullet.doc.SetSelection(7, 13)
	ed.focusedBlockID = decodedBullet.ID
	ed.focusedAnchorBounds = ed.commentBlockRects[decodedBullet.ID]
	ed.openInlineCommentComposer(locBullet.Block, locBullet, stBullet, makeProps())
	ttNarrow.Frame()
	ttNarrow.Frame()

	if ed.useMarginRailThisFrame {
		t.Fatalf("expected narrow viewport to use floating popover, not margin rail")
	}
	popAcc, okPop := ttNarrow.Access("Add a comment…")
	if !okPop {
		t.Fatalf("narrow viewport floating comment composer not found")
	}
	bRect := ed.commentBlockRects[decodedBullet.ID]
	if diff := absFloat32(popAcc.Bounds.Y - bRect.Y); popAcc.Bounds.Y < 160 || diff > 160 {
		t.Fatalf("narrow floating composer jumped away from bullet selection: popY=%.1f blockY=%.1f diff=%.1f",
			popAcc.Bounds.Y, bRect.Y, diff)
	}
}

func TestCommentRichComposerShortcutsAndFloatingToolbar(t *testing.T) {
	draft := ""
	autoFocus := true
	submitCount := 0
	submitted := ""
	escCount := 0
	var lastRes CommentComposerResult

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			c.Root().Background(theme.BgBody()).Padding(80, 40)
			ui.Box(c).Width(320).Children(func() {
				lastRes = RenderCommentRichComposer(c, CommentComposerConfig{
					Key:         "test-rt-comp",
					Draft:       &draft,
					Label:       "Add a comment…",
					Placeholder: "Add a comment…",
					FontSize:    13,
					LineHeight:  18,
					MinLines:    1,
					MaxLines:    6,
					WrapWidth:   320,
					AutoFocus:   &autoFocus,
					OnSubmit: func() {
						submitCount++
						submitted = draft
						draft = ""
					},
					OnEscape: func() {
						escCount++
					},
				})
			})
		})
	}, 640, 420, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	// Type text and select "world" (5 chars from end).
	tt.Type("hello world")
	tt.Frame()
	for range 5 {
		tt.Key(ui.Shift, ui.KeyLeft)
	}
	tt.Frame()
	tt.Frame()

	// Floating mini formatting toolbar appears while text is selected.
	if !lastRes.OverlayOpen {
		t.Fatalf("expected floating formatting toolbar open during text selection")
	}
	for _, label := range []string{"Bold", "Italic", "Underline", "Strikethrough", "Inline code", "Bulleted list", "Quote", "Link"} {
		if _, ok := tt.Access(label); !ok {
			t.Errorf("floating toolbar missing %q button", label)
		}
	}

	// Bold via Cmd+B.
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	if !strings.Contains(draft, "**world**") {
		t.Fatalf("Cmd+B did not apply bold markdown; draft=%q", draft)
	}

	// Strikethrough via Notion shortcut Cmd+Shift+S.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyS)
	tt.Frame()
	if !strings.Contains(draft, "~~") {
		t.Fatalf("Cmd+Shift+S did not apply strikethrough markdown; draft=%q", draft)
	}

	// Toggle bold & strike off, apply cross-platform inline code Cmd+E.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyS)
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Key(ui.Cmd, ui.KeyE)
	tt.Frame()
	if !strings.Contains(draft, "`world`") {
		t.Fatalf("Cmd+E did not apply inline code markdown; draft=%q", draft)
	}

	// Open inline link prompt via Cmd+K; Escape closes ONLY the link prompt (not outer composer).
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Access("Comment link URL"); !ok {
		t.Fatalf("Cmd+K did not open inline link URL input")
	}
	tt.Type("javascript:alert(1)")
	tt.Frame()
	tt.Key(0, ui.KeyEnter) // rejected invalid scheme
	tt.Frame()
	if _, ok := tt.Access("Comment link URL"); !ok {
		t.Fatalf("invalid javascript: URL should keep link bar open instead of applying")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if escCount != 0 {
		t.Fatalf("Escape inside link bar fired outer OnEscape (%d times)", escCount)
	}
	if _, ok := tt.Access("Comment link URL"); ok {
		t.Fatalf("Escape did not close inline link bar")
	}

	// Re-open link bar, apply normalized bare domain.
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Frame()
	tt.Type("example.com/spec")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !strings.Contains(draft, "https://example.com/spec") {
		t.Fatalf("applying bare link failed; draft=%q", draft)
	}

	// Move to end, Shift+Enter adds a newline without submitting.
	tt.Key(0, ui.KeyRight)
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("second line")
	tt.Frame()
	if submitCount != 0 {
		t.Fatalf("Shift+Enter should not submit; submitCount=%d", submitCount)
	}
	if !strings.Contains(draft, "second line") {
		t.Fatalf("expected second line in draft, got %q", draft)
	}

	// Plain Enter submits and clears the composer.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if submitCount != 1 {
		t.Fatalf("Enter did not submit; submitCount=%d", submitCount)
	}
	if !strings.Contains(submitted, "https://example.com/spec") || !strings.Contains(submitted, "second line") {
		t.Fatalf("unexpected submitted markdown: %q", submitted)
	}
	if draft != "" {
		t.Fatalf("expected draft cleared after submit, got %q", draft)
	}

	// Escape on composer invokes outer OnEscape.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if escCount != 1 {
		t.Fatalf("expected OnEscape called once, got %d", escCount)
	}
}

func TestCommentRichVisualSnapshot(t *testing.T) {
	if os.Getenv("MOTE_EXPORT_COMMENT_SHOTS") != "1" {
		t.Skip("set MOTE_EXPORT_COMMENT_SHOTS=1 to export 2x Retina comment screenshots")
	}
	artifactDir := os.Getenv("MOTE_ARTIFACT_DIR")
	if artifactDir == "" {
		t.Fatal("MOTE_ARTIFACT_DIR must be set")
	}

	now := time.Now().UnixMilli()
	pIntro := NewParagraphBlock("Top overview: inline comment anchors follow nested blocks across long notes instead of jumping to the top.")
	pFiller1 := NewParagraphBlock("Sync architecture keeps SQLite and JSON AST cleanly separated with zero schema migrations needed for rich comments.")
	pFiller2 := NewParagraphBlock("Comment bodies store portable GFM Markdown rendered directly via mygo/ui/richtext.")

	bulletCommented := NewParagraphBlock("Keep ")
	bulletCommented.Inlines = []InlineNode{
		{Type: "text", Text: "Verify "},
		{
			Type:  "text",
			Text:  "IsPersonAccount = true",
			Marks: []Mark{{Type: "code"}, {Type: "comment", Attrs: map[string]any{"threadId": "th_rich_1"}}},
		},
		{Type: "text", Text: " filter before writing to CDP."},
	}
	bulletCompose := NewParagraphBlock("Validate retry backoff threshold for batch sync worker.")
	bulletList := &BlockNode{
		ID:   "blk_vis_list",
		Type: "bulletList",
		Children: []*BlockNode{
			{ID: "blk_vis_li1", Type: "listItem", Children: []*BlockNode{bulletCommented}},
			{ID: "blk_vis_li2", Type: "listItem", Children: []*BlockNode{bulletCompose}},
		},
	}

	rawJSON := EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{
			NewHeadingBlock(2, "Customer Persona Sync"),
			pIntro,
			pFiller1,
			pFiller2,
			bulletList,
		},
	})

	threads := []model.CommentThread{{
		ID:        "th_rich_1",
		NoteID:    "note_vis",
		Scope:     model.CommentScopeInline,
		BlockID:   bulletCommented.ID,
		QuoteText: "IsPersonAccount = true",
		CreatedAt: now - 3600_000,
		UpdatedAt: now - 600_000,
		Messages: []model.CommentMessage{
			{
				ID:       "msg_1",
				ThreadID: "th_rich_1",
				Author:   "Shaw",
				Body: strings.Join([]string{
					"Should keep **strict** filter with `IsPersonAccount = true` and see [CDP spec](https://example.com/cdp).",
					"",
					"- Skip *archived* records",
					"- ~~Legacy unionId fallback~~",
					"",
					"- [x] Service pipeline updated",
					"- [ ] Sales cold-start verified",
					"",
					"> Confirm with VOC daily report owner.",
					"",
					"```sql",
					"WHERE IsPersonAccount = true",
					"```",
				}, "\n"),
				CreatedAt: now - 3600_000,
				UpdatedAt: now - 3600_000,
			},
		},
	}}

	for _, tc := range []struct {
		dark bool
		file string
	}{
		{false, "fix_comment_rich_light.png"},
		{true, "fix_comment_rich_dark.png"},
	} {
		ed := New(contracts.BlockEditorDeps{})
		ed.SetDocument("note_vis", rawJSON)
		props := contracts.BlockEditorProps{
			NoteID:         "note_vis",
			PaperWidth:     contracts.WidthStandard,
			CommentThreads: threads,
		}
		darkFlag := tc.dark
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(darkFlag, func() {
				design.ApplyThemeScrollbar(c)
				c.Root().Background(theme.BgBody())
				ed.Render(c, props)
			})
		}, 1280, 760, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()

		// Open inline comment composer on the second bullet item with selected word so floating bar is visible.
		var decodedCompose *BlockNode
		var findCompose func([]*BlockNode)
		findCompose = func(nodes []*BlockNode) {
			for _, n := range nodes {
				if n == nil {
					continue
				}
				if strings.Contains(n.PlainText(), "Validate retry backoff") && len(n.Children) == 0 {
					decodedCompose = n
					return
				}
				findCompose(n.Children)
			}
		}
		findCompose(ed.doc.Blocks)
		loc2, _ := ed.doc.FindBlock(decodedCompose.ID)
		st2 := ed.getOrSyncRichState(loc2.Block)
		st2.doc.SetSelection(9, 22) // "retry backoff"
		ed.focusedBlockID = decodedCompose.ID
		ed.focusedAnchorBounds = ed.commentBlockRects[decodedCompose.ID]
		ed.openInlineCommentComposer(loc2.Block, loc2, st2, props)
		tt.Frame()
		tt.Frame()
		tt.Type("Use exponential backoff")
		tt.Frame()
		for range 7 {
			tt.Key(ui.Shift, ui.KeyLeft) // select "backoff" -> floating mini toolbar shows!
		}
		tt.Frame()
		tt.Frame()

		img := tt.Image()
		if img == nil {
			t.Fatalf("nil screenshot for %s", tc.file)
		}
		f, err := os.Create(filepath.Join(artifactDir, tc.file))
		if err != nil {
			t.Fatalf("create %s: %v", tc.file, err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatalf("encode %s: %v", tc.file, err)
		}
		_ = f.Close()
	}
}

func TestInlineCommentNotionDeleteUndoAndPaste(t *testing.T) {
	now := time.Now().UnixMilli()
	p := &BlockNode{
		ID:   "blk_notion_p",
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "Before "},
			{Type: "text", Text: "target", Marks: []Mark{{Type: "comment", Attrs: map[string]any{"threadId": "th_n1"}}}},
			{Type: "text", Text: " after."},
		},
	}
	pBlockCm := NewParagraphBlock("Block comment paragraph.")
	pBlockCm.ID = "blk_notion_b"
	pBlockCm.SetAttr("id", "blk_notion_b")

	threads := []model.CommentThread{
		{
			ID:        "th_n1",
			NoteID:    "note_notion",
			Scope:     model.CommentScopeInline,
			BlockID:   p.ID,
			QuoteText: "target",
			CreatedAt: now,
			UpdatedAt: now,
			Messages:  []model.CommentMessage{{ID: "m_n1", ThreadID: "th_n1", Author: "Alice", Body: "Inline card text", CreatedAt: now}},
		},
		{
			ID:        "th_b1",
			NoteID:    "note_notion",
			Scope:     model.CommentScopeBlock,
			BlockID:   "blk_notion_b",
			CreatedAt: now + 1,
			UpdatedAt: now + 1,
			Messages:  []model.CommentMessage{{ID: "m_b1", ThreadID: "th_b1", Author: "Bob", Body: "Block card text", CreatedAt: now + 1}},
		},
	}

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("note_notion", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{p, pBlockCm}}))
	props := contracts.BlockEditorProps{
		NoteID:         "note_notion",
		PaperWidth:     contracts.WidthStandard,
		CommentThreads: threads,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			c.Root().Background(theme.BgBody())
			ed.Render(c, props)
		})
	}, 1280, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Inline card text") || !tt.HasText("Block card text") {
		t.Fatalf("expected both comment cards initially visible; texts=%v", tt.Texts())
	}

	// 1. Replacing the entire highlighted span via plain-text paste keeps the inline comment attached!
	blk := ed.doc.Blocks[0]
	st := ed.getOrSyncRichState(blk)
	st.doc.SetSelection(7, 13) // "target"
	ed.pastePlainTextInBlock(blk, st, "replaced", props)
	tt.Frame()
	if !tt.HasText("Inline card text") {
		t.Fatalf("pasting replacement directly over commented word should preserve inline comment card")
	}

	// 2. Pasting at the outer right edge does NOT bleed the comment highlight onto pasted text.
	st = ed.getOrSyncRichState(blk)
	st.doc.SetSelection(15, 15) // right after "replaced"
	ed.pastePlainTextInBlock(blk, st, " extra", props)
	tt.Frame()
	var marked string
	for _, in := range blk.Inlines {
		for _, m := range in.Marks {
			if m.Type == "comment" && attrStr(m.Attrs, "threadId") == "th_n1" {
				marked += in.Text
			}
		}
	}
	if marked != "replaced" {
		t.Fatalf("comment mark bled onto outer-edge paste: marked=%q, want %q", marked, "replaced")
	}

	// 3. Deleting the ENTIRE highlighted span hides the inline comment IMMEDIATELY (0ms) and does NOT promote it to a block comment!
	st = ed.getOrSyncRichState(blk)
	ed.focusedBlockID = blk.ID
	ed.requestFocusBlockID = blk.ID
	tt.Frame()
	st.doc.SetSelection(7, 15) // select "replaced"
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	tt.Frame()

	if tt.HasText("Inline card text") {
		t.Fatalf("deleted inline quote must hide margin comment card immediately (Notion behavior)")
	}
	if len(ed.frameBlockCommentMap[blk.ID]) != 0 {
		t.Fatalf("deleted inline quote must NOT degrade to full-paragraph block comment wash")
	}

	// 4. Undo (⌘Z) immediately brings back BOTH the text and the inline comment card!
	ed.Undo()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Inline card text") {
		t.Fatalf("expected Undo to immediately restore inline comment card alongside restored text")
	}

	// 5. Deleting the block carrying a block comment hides its margin card; Undo brings it back!
	ed.mutateStructural(props, func() bool {
		_, ok := ed.doc.DeleteBlock(ed.doc.Blocks[1].ID)
		return ok
	})
	tt.Frame()
	tt.Frame()
	if tt.HasText("Block card text") {
		t.Fatalf("deleting block must hide its block comment card immediately")
	}
	ed.Undo()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Block card text") {
		t.Fatalf("Undo deleting block must restore its block comment card immediately")
	}
}
