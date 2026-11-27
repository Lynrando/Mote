package editor

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func strPtr(s string) *string { return &s }

func richShowcaseDocJSON() json.RawMessage {
	const shaImg = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const shaAtt = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	doc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":  "heading",
				"attrs": map[string]any{"level": 1},
				"content": []any{
					map[string]any{"type": "text", "text": "Quiet.md 原生块级编辑器"},
				},
			},
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "支持 "},
					map[string]any{"type": "text", "text": "粗体", "marks": []any{map[string]any{"type": "bold"}}},
					map[string]any{"type": "text", "text": "、"},
					map[string]any{"type": "text", "text": "斜体", "marks": []any{map[string]any{"type": "italic"}}},
					map[string]any{"type": "text", "text": "、"},
					map[string]any{"type": "text", "text": "删除线", "marks": []any{map[string]any{"type": "strike"}}},
					map[string]any{"type": "text", "text": "、"},
					map[string]any{"type": "text", "text": "下划线", "marks": []any{map[string]any{"type": "underline"}}},
					map[string]any{"type": "text", "text": "、"},
					map[string]any{"type": "text", "text": "inline()", "marks": []any{map[string]any{"type": "code"}}},
					map[string]any{"type": "text", "text": "、"},
					map[string]any{
						"type": "text",
						"text": "外链",
						"marks": []any{
							map[string]any{"type": "link", "attrs": map[string]any{"href": "https://example.com", "target": "_blank"}},
						},
					},
					map[string]any{"type": "text", "text": "、"},
					map[string]any{
						"type": "text",
						"text": "靛蓝高亮",
						"marks": []any{
							map[string]any{"type": "textStyle", "attrs": map[string]any{"color": "#337ea9"}},
							map[string]any{"type": "highlight", "attrs": map[string]any{"color": "#fef08a"}},
						},
					},
					map[string]any{"type": "hardBreak"},
					map[string]any{"type": "text", "text": "行内公式 "},
					map[string]any{"type": "inlineMath", "attrs": map[string]any{"latex": `E = mc^2`}},
					map[string]any{"type": "text", "text": " 与双链 "},
					map[string]any{
						"type": "noteLink",
						"attrs": map[string]any{
							"targetId": "note_arch",
							"label":    "架构设计",
							"heading":  "核心模块",
							"trigger":  "wikilink",
						},
					},
					map[string]any{"type": "text", "text": " / "},
					map[string]any{
						"type": "noteLink",
						"attrs": map[string]any{
							"targetId": nil,
							"label":    "未解析笔记",
							"heading":  "",
							"trigger":  "mention",
						},
					},
					map[string]any{"type": "unknownInlineBadge", "attrs": map[string]any{"badge": "beta"}},
				},
			},
			map[string]any{
				"type":  "heading",
				"attrs": map[string]any{"level": 2},
				"content": []any{
					map[string]any{"type": "text", "text": "折叠标题与多栏"},
				},
			},
			map[string]any{
				"type":  "toggleHeading",
				"attrs": map[string]any{"level": 2, "open": true},
				"content": []any{
					map[string]any{
						"type":    "toggleHeadingSummary",
						"content": []any{map[string]any{"type": "text", "text": "展开态折叠标题 H2"}},
					},
					map[string]any{
						"type": "toggleHeadingContent",
						"content": []any{
							map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "折叠标题内部段落文本"}}},
						},
					},
				},
			},
			map[string]any{
				"type":  "toggleHeading",
				"attrs": map[string]any{"level": 3, "open": false},
				"content": []any{
					map[string]any{
						"type":    "toggleHeadingSummary",
						"content": []any{map[string]any{"type": "text", "text": "折叠态隐藏章节 H3"}},
					},
					map[string]any{
						"type": "toggleHeadingContent",
						"content": []any{
							map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "藏在折叠标题里的关键字 SECRET_NEEDLE"}}},
						},
					},
				},
			},
			map[string]any{
				"type":  "toggleBlock",
				"attrs": map[string]any{"open": false},
				"content": []any{
					map[string]any{
						"type":    "toggleHeadingSummary",
						"content": []any{map[string]any{"type": "text", "text": "普通折叠块"}},
					},
					map[string]any{
						"type": "toggleHeadingContent",
						"content": []any{
							map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "折叠块内部隐藏内容"}}},
						},
					},
				},
			},
			map[string]any{
				"type":  "columnList",
				"attrs": map[string]any{"columns": 2},
				"content": []any{
					map[string]any{
						"type":  "column",
						"attrs": map[string]any{"width": 45.0},
						"content": []any{
							map[string]any{"type": "heading", "attrs": map[string]any{"level": 4}, "content": []any{map[string]any{"type": "text", "text": "左栏标题"}}},
							map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "左栏嵌套正文"}}},
						},
					},
					map[string]any{
						"type":  "column",
						"attrs": map[string]any{"width": 55.0},
						"content": []any{
							map[string]any{
								"type":  "callout",
								"attrs": map[string]any{"variant": "tip", "emoji": "💡"},
								"content": []any{
									map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "右栏提示块内容"}}},
								},
							},
						},
					},
				},
			},
			map[string]any{
				"type": "bulletList",
				"content": []any{
					map[string]any{"type": "listItem", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "无序项一"}}}}},
				},
			},
			map[string]any{
				"type":  "orderedList",
				"attrs": map[string]any{"start": 2},
				"content": []any{
					map[string]any{"type": "listItem", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "有序项二"}}}}},
				},
			},
			map[string]any{
				"type": "taskList",
				"content": []any{
					map[string]any{"type": "taskItem", "attrs": map[string]any{"checked": false}, "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "未完成待办"}}}}},
					map[string]any{"type": "taskItem", "attrs": map[string]any{"checked": true}, "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "已完成待办"}}}}},
				},
			},
			map[string]any{
				"type": "blockquote",
				"content": []any{
					map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "少即是多，静谧书写。"}}},
				},
			},
			map[string]any{
				"type":  "codeBlock",
				"attrs": map[string]any{"language": "go"},
				"content": []any{
					map[string]any{"type": "text", "text": "package main\nfunc main() { println(\"hello\") }"},
				},
			},
			map[string]any{
				"type":  "codeBlock",
				"attrs": map[string]any{"language": "mermaid"},
				"content": []any{
					map[string]any{"type": "text", "text": "flowchart LR\n  A[思考] --> B[记录]"},
				},
			},
			map[string]any{"type": "horizontalRule"},
			map[string]any{
				"type":  "blockMath",
				"attrs": map[string]any{"latex": `\sum_{n=1}^{\infty} \frac{1}{n^2} = \frac{\pi^2}{6}`},
			},
			map[string]any{
				"type": "table",
				"content": []any{
					map[string]any{
						"type": "tableRow",
						"content": []any{
							map[string]any{"type": "tableHeader", "attrs": map[string]any{"colspan": 1}, "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "指标"}}}}},
							map[string]any{"type": "tableHeader", "attrs": map[string]any{"colspan": 1}, "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "结果"}}}}},
						},
					},
					map[string]any{
						"type": "tableRow",
						"content": []any{
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "零 WebView"}}}}},
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "纯原生 GPU"}}}}},
						},
					},
				},
			},
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": shaImg, "width": 320, "height": 180, "caption": "示例配图"},
			},
			map[string]any{
				"type":  "moteAttachment",
				"attrs": map[string]any{"sha256": shaAtt, "filename": "design.pdf", "sizeBytes": 204800, "mimeType": "application/pdf"},
			},
			map[string]any{
				"type":  "moteWhiteboard",
				"attrs": map[string]any{"whiteboardId": "wb_demo", "title": "系统架构白板", "height": 260},
			},
			map[string]any{
				"type":  "customFuturePluginBlock",
				"attrs": map[string]any{"version": 2, "payload": map[string]any{"keep": "lossless"}},
			},
		},
	}
	raw, _ := json.Marshal(doc)
	return raw
}

func TestTiptapJSONLosslessRoundTrip(t *testing.T) {
	original := richShowcaseDocJSON()
	ast := DecodeDocument(original)
	reencoded := EncodeDocument(ast)

	var wantObj, gotObj any
	if err := json.Unmarshal(original, &wantObj); err != nil {
		t.Fatalf("unmarshal original: %v", err)
	}
	if err := json.Unmarshal(reencoded, &gotObj); err != nil {
		t.Fatalf("unmarshal reencoded: %v", err)
	}
	if !reflect.DeepEqual(wantObj, gotObj) {
		t.Fatalf("Tiptap JSON round-trip mismatch!\nwant: %s\ngot:  %s", string(original), string(reencoded))
	}

	// Verify real-time projection extraction via internal/tiptap.ExtractProjection.
	change := ComputeEditorChange(ast)
	if !strings.Contains(change.PlainText, "Quiet.md 原生块级编辑器") {
		t.Fatalf("expected PlainText to contain heading, got %q", change.PlainText)
	}
	if change.CoverBlobHash != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("unexpected CoverBlobHash: %q", change.CoverBlobHash)
	}
	if len(change.BlobHashes) != 2 {
		t.Fatalf("expected 2 blob hashes (image+attachment), got %v", change.BlobHashes)
	}

	// Verify ExtractHeadingRefs matches tiptap.ExtractHeadings count & order.
	wantHeadings := tiptap.ExtractHeadings(reencoded)
	gotRefs := ExtractHeadingRefs(ast)
	if len(gotRefs) != len(wantHeadings) {
		t.Fatalf("heading count mismatch: got %d, want %d", len(gotRefs), len(wantHeadings))
	}
	for i := range wantHeadings {
		if gotRefs[i].Item != wantHeadings[i] {
			t.Fatalf("heading[%d] mismatch: got %+v, want %+v", i, gotRefs[i].Item, wantHeadings[i])
		}
	}
}

func TestRichTextBridgeLosslessMarksAndColors(t *testing.T) {
	inlines := []InlineNode{
		{Type: "text", Text: "BoldItalic", Marks: []Mark{{Type: "bold"}, {Type: "italic"}}},
		{Type: "text", Text: "StrikeUnder", Marks: []Mark{{Type: "strike"}, {Type: "underline"}}},
		{Type: "text", Text: "code()", Marks: []Mark{{Type: "code"}}},
		{Type: "text", Text: "Colored", Marks: []Mark{
			{Type: "textStyle", Attrs: map[string]any{"color": "#d44c47"}},
			{Type: "highlight", Attrs: map[string]any{"color": "#fef08a"}},
		}},
		{Type: "text", Text: "Docs", Marks: []Mark{
			{Type: "link", Attrs: map[string]any{"href": "https://go.dev", "target": "_blank"}},
		}},
		{Type: "hardBreak"},
		{Type: "inlineMath", Attrs: map[string]any{"latex": `\alpha+\beta`}},
		{Type: "noteLink", Attrs: map[string]any{"targetId": "n1", "label": "日报", "heading": "总结", "trigger": "wikilink"}},
		{Type: "noteLink", Attrs: map[string]any{"targetId": nil, "label": "待建笔记", "heading": "", "trigger": "mention"}},
	}

	for _, dark := range []bool{false, true} {
		p := theme.PaletteFor(dark)
		reg := newInlineRegistry()
		rt := InlinesToRichText(inlines, p, reg)
		back := RichTextToInlines(rt, p, reg)
		if len(back) != len(inlines) {
			t.Fatalf("dark=%v: inline count mismatch: got %d, want %d", dark, len(back), len(inlines))
		}
		// Check canonical hex color preserved even in dark mode (adaptive alpha highlight must map back to #fef08a).
		colored := back[3]
		var gotTextHex, gotHlHex string
		for _, m := range colored.Marks {
			if m.Type == "textStyle" {
				gotTextHex = attrStr(m.Attrs, "color")
			}
			if m.Type == "highlight" {
				gotHlHex = attrStr(m.Attrs, "color")
			}
		}
		if gotTextHex != "#d44c47" || gotHlHex != "#fef08a" {
			t.Fatalf("dark=%v: colors mutated across bridge: text=%q hl=%q", dark, gotTextHex, gotHlHex)
		}
		if back[5].Type != "hardBreak" {
			t.Fatalf("dark=%v: expected hardBreak at index 5, got %s", dark, back[5].Type)
		}
		if back[6].Type != "inlineMath" || attrStr(back[6].Attrs, "latex") != `\alpha+\beta` {
			t.Fatalf("dark=%v: inlineMath mismatch: %+v", dark, back[6])
		}
		if back[7].Type != "noteLink" || attrStr(back[7].Attrs, "targetId") != "n1" || attrStr(back[7].Attrs, "heading") != "总结" {
			t.Fatalf("dark=%v: resolved noteLink mismatch: %+v", dark, back[7])
		}
		if back[8].Type != "noteLink" || back[8].Attrs["targetId"] != nil {
			t.Fatalf("dark=%v: unresolved noteLink targetId should remain nil: %+v", dark, back[8])
		}
	}
}

func TestUndoRedoCoalescingAndCap(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	ed := New(contracts.BlockEditorDeps{})
	ed.clock = func() time.Time { return now }
	ed.SetDocument("n1", tiptap.EmptyDocBytes())

	var changes int
	props := contracts.BlockEditorProps{
		NoteID: "n1",
		OnChange: func(c contracts.EditorChange) {
			changes++
		},
	}
	ed.lastProps = props
	ed.hasLastProps = true

	// Typing 3 characters within 1s coalesces into 1 undo step.
	for _, txt := range []string{"a", "ab", "abc"} {
		now = now.Add(150 * time.Millisecond)
		ed.mutateCoalesced(props, "type:"+ed.doc.Blocks[0].ID, func() bool {
			ed.doc.Blocks[0].Inlines = []InlineNode{{Type: "text", Text: txt}}
			return true
		})
	}
	if ed.history.UndoLen() != 1 {
		t.Fatalf("expected typing within 1s to coalesce to 1 undo step, got %d", ed.history.UndoLen())
	}

	// Structural edit creates its own undo step.
	ed.mutateStructural(props, func() bool {
		ed.doc.InsertBlockAfter(ed.doc.Blocks[0].ID, NewParagraphBlock("second"))
		return true
	})
	if ed.history.UndoLen() != 2 || len(ed.doc.Blocks) != 2 {
		t.Fatalf("expected 2 undo steps and 2 blocks, got undo=%d blocks=%d", ed.history.UndoLen(), len(ed.doc.Blocks))
	}

	// Undo structural edit
	ed.Undo()
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].PlainText() != "abc" || !ed.CanRedo() {
		t.Fatalf("undo structural failed: blocks=%d text=%q canRedo=%v", len(ed.doc.Blocks), ed.doc.Blocks[0].PlainText(), ed.CanRedo())
	}
	// Undo coalesced typing
	ed.Undo()
	if ed.doc.Blocks[0].PlainText() != "" || ed.CanUndo() {
		t.Fatalf("undo typing failed: text=%q canUndo=%v", ed.doc.Blocks[0].PlainText(), ed.CanUndo())
	}
	// Redo twice
	ed.Redo()
	ed.Redo()
	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[1].PlainText() != "second" {
		t.Fatalf("redo failed: blocks=%d", len(ed.doc.Blocks))
	}

	// Verify 200-step cap
	for i := 0; i < 230; i++ {
		ed.mutateStructural(props, func() bool {
			ed.doc.Blocks[0].Inlines = []InlineNode{{Type: "text", Text: itoa(i)}}
			return true
		})
	}
	if ed.history.UndoLen() != maxHistorySteps {
		t.Fatalf("expected history cap %d, got %d", maxHistorySteps, ed.history.UndoLen())
	}
	if changes == 0 {
		t.Fatalf("expected OnChange callbacks to fire")
	}
}

func TestMultiColumnAddResizeEqualizeAndSplit(t *testing.T) {
	doc := NewEmptyDocumentAST()
	cl := NewColumnList(2)
	cl.Children[0].Children = []*BlockNode{NewHeadingBlock(2, "左侧"), NewParagraphBlock("内容 A")}
	cl.Children[1].Children = []*BlockNode{NewParagraphBlock("内容 B")}
	doc.Blocks = []*BlockNode{cl}

	w := ColumnWidths(cl)
	if len(w) != 2 || w[0] != 50 || w[1] != 50 {
		t.Fatalf("expected 50/50 initial widths, got %v", w)
	}

	// Add columns up to cap 4
	if !AddColumn(cl) || len(cl.Children) != 3 {
		t.Fatalf("failed to add 3rd column")
	}
	if !AddColumn(cl) || len(cl.Children) != 4 {
		t.Fatalf("failed to add 4th column")
	}
	if AddColumn(cl) {
		t.Fatalf("expected 5th column to be rejected (cap=4)")
	}
	cl.Children[2].Children = []*BlockNode{NewParagraphBlock("内容 C")}
	cl.Children[3].Children = []*BlockNode{NewParagraphBlock("内容 D")}

	// Resize divider with extreme delta -> must clamp neighbor to >= 15%
	ResizeColumnDivider(cl, 0, -40)
	w = ColumnWidths(cl)
	if w[0] < minColumnWidthPct-0.01 {
		t.Fatalf("column 0 breached min 15%% width: %v", w)
	}
	sum := 0.0
	for _, pct := range w {
		sum += pct
	}
	if sum < 99.9 || sum > 100.1 {
		t.Fatalf("column widths should sum to 100%%, got %.2f (%v)", sum, w)
	}

	// Equalize widths
	EqualizeColumnWidths(cl)
	w = ColumnWidths(cl)
	for i, pct := range w {
		if pct < 24.9 || pct > 25.1 {
			t.Fatalf("expected equal 25%% widths, col[%d]=%.2f", i, pct)
		}
	}

	// Split back to single column -> preserves ALL child blocks in order!
	if !SplitColumnsToSingleColumn(doc, cl.ID) {
		t.Fatalf("SplitColumnsToSingleColumn returned false")
	}
	if len(doc.Blocks) != 5 {
		t.Fatalf("expected 5 preserved blocks after split, got %d", len(doc.Blocks))
	}
	wantTexts := []string{"左侧", "内容 A", "内容 B", "内容 C", "内容 D"}
	for i, wt := range wantTexts {
		if doc.Blocks[i].PlainText() != wt {
			t.Fatalf("block[%d] mismatch after split: got %q, want %q", i, doc.Blocks[i].PlainText(), wt)
		}
	}
}

func TestMarkdownShortcutsAndTriggers(t *testing.T) {
	cases := []struct {
		in   string
		kind string
		rem  string
	}{
		{"# 标题一", "h1", "标题一"},
		{"#### 四级标题", "h4", "四级标题"},
		{"># 折叠一", "toggleH1", "折叠一"},
		{">### 折叠三", "toggleH3", "折叠三"},
		{"> 引用文本", "blockquote", "引用文本"},
		{"- 列表项", "bulletList", "列表项"},
		{"1. 有序项", "orderedList", "有序项"},
		{"[] 待办一", "taskList", "待办一"},
		{"[ ] 待办二", "taskList", "待办二"},
		{"[x] 已办", "taskList", "已办"},
		{"```mermaid", "codeBlock", ""},
		{"---", "horizontalRule", ""},
		{"$$", "blockMath", ""},
	}
	for _, tc := range cases {
		res := DetectMarkdownBlockShortcut(tc.in)
		if !res.Matched || res.TargetKind != tc.kind || res.Remaining != tc.rem {
			t.Fatalf("shortcut(%q): got %+v, want kind=%q rem=%q", tc.in, res, tc.kind, tc.rem)
		}
	}

	// Inline math shortcut with currency safety
	inlines, changed := ConvertInlineMathShortcut([]InlineNode{
		{Type: "text", Text: `价格 $100-$200，公式 $a^2 + b^2 = c^2$ 完成`},
	})
	if !changed || len(inlines) != 3 || inlines[1].Type != "inlineMath" || attrStr(inlines[1].Attrs, "latex") != `a^2 + b^2 = c^2` {
		t.Fatalf("inline math conversion unexpected: changed=%v inlines=%+v", changed, inlines)
	}
	if _, currChanged := ConvertInlineMathShortcut([]InlineNode{{Type: "text", Text: "预算 $500 或 $1,200.50"}}); currChanged {
		t.Fatalf("currency amounts must not trigger inlineMath")
	}

	// Inline triggers + email protection
	if tm := DetectInlineTrigger("/2col", 5); tm.Kind != TriggerSlash || tm.Query != "2col" {
		t.Fatalf("expected slash trigger, got %+v", tm)
	}
	if tm := DetectInlineTrigger("参考 [[架构设计#核心", len([]rune("参考 [[架构设计#核心"))); tm.Kind != TriggerWikilink || !tm.HasHeading || tm.NotePart != "架构设计" || tm.HeadingPart != "核心" {
		t.Fatalf("expected wikilink heading trigger, got %+v", tm)
	}
	if tm := DetectInlineTrigger("联系 alice@example.com", len([]rune("联系 alice@example"))); tm.Kind != TriggerNone {
		t.Fatalf("email address must NOT trigger @mention menu, got %+v", tm)
	}
	if tm := DetectInlineTrigger("提及 @周报", len([]rune("提及 @周报"))); tm.Kind != TriggerMention || tm.NotePart != "周报" {
		t.Fatalf("expected @mention trigger, got %+v", tm)
	}
}

func TestSlashCommandsNoteLinksAndTemplates(t *testing.T) {
	tpls := []contracts.TemplateSummary{
		{ID: "tpl_daily", Name: "每日复盘", Description: "自动填充日期与待办"},
	}
	// Verify all 5 groups present when query is empty
	all := FilterSlashCommands("", tpls)
	groups := map[string]bool{}
	for _, it := range all {
		groups[it.Group] = true
	}
	for _, g := range []string{"基础块", "折叠标题", "多栏布局", "媒体与公式", "模板片段"} {
		if !groups[g] {
			t.Fatalf("missing slash group %q", g)
		}
	}

	// Verify Pinyin/alias queries
	for _, q := range []string{"2col", "3col", "4col", "ml", "math", "mermaid", "wb", "mb", "tpl", "zd"} {
		if got := FilterSlashCommands(q, tpls); len(got) == 0 {
			t.Fatalf("expected slash results for query %q", q)
		}
	}

	// Verify same-folder prioritization in NoteLink filtering
	notes := []contracts.LinkableNote{
		{ID: "n_other", Title: "架构方案", FolderID: strPtr("f2"), FolderPath: "归档", UpdatedAt: 200},
		{ID: "n_same", Title: "架构草稿", FolderID: strPtr("f1"), FolderPath: "项目", UpdatedAt: 100},
	}
	filtered := FilterLinkableNotes(notes, strPtr("f1"), "架构")
	if len(filtered) != 2 || filtered[0].ID != "n_same" {
		t.Fatalf("expected same-folder note first, got %+v", filtered)
	}

	// Secondary heading filter
	hs := []tiptap.HeadingItem{
		{Text: "背景介绍", Level: 1, Kind: "heading"},
		{Text: "核心渲染管线", Level: 2, Kind: "toggleHeading"},
	}
	if fh := FilterHeadings(hs, "管线"); len(fh) != 1 || fh[0].Kind != "toggleHeading" {
		t.Fatalf("unexpected heading filter result: %+v", fh)
	}

	// Execute template slash command -> verifies OnInsertTemplate + ApplyTemplateVariables
	tplCalled := false
	ed := New(contracts.BlockEditorDeps{
		OnInsertTemplate: func(templateID string) (json.RawMessage, error) {
			tplCalled = true
			return json.RawMessage(`{"type":"doc","content":[{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"复盘 {{date}}"}]}]}`), nil
		},
	})
	ed.SetDocument("n1", tiptap.EmptyDocBytes())
	ed.slashMenu = slashMenuState{open: true, blockID: ed.doc.Blocks[0].ID, startRune: 0, endRune: 0}
	tplCmd := FilterSlashCommands("每日复盘", tpls)[0]
	ed.executeSlashCommand(tplCmd, contracts.BlockEditorProps{NoteID: "n1", Templates: tpls}, theme.PaletteFor(false))
	if !tplCalled {
		t.Fatalf("expected OnInsertTemplate to be called")
	}
	gotTxt := ed.doc.Blocks[0].PlainText()
	if strings.Contains(gotTxt, "{{date}}") || !strings.HasPrefix(gotTxt, "复盘 ") {
		t.Fatalf("expected template variable substitution, got %q", gotTxt)
	}
}

func TestFindReplaceAutoExpandToggleAndRegex(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n1", richShowcaseDocJSON())
	props := contracts.BlockEditorProps{NoteID: "n1"}
	ed.lastProps = props
	ed.hasLastProps = true

	// Find hidden text inside collapsed toggleHeading ("SECRET_NEEDLE")
	ed.OpenFindReplace(true)
	ed.find.query = "SECRET_NEEDLE"
	ed.recomputeFindMatches()
	if len(ed.find.matches) != 1 {
		t.Fatalf("expected 1 match inside collapsed toggle, got %d", len(ed.find.matches))
	}

	// Verify toggleHeading is still closed before navigation
	var toggleBlk *BlockNode
	for _, b := range ed.doc.Blocks {
		if b.Type == "toggleHeading" && !b.IsToggleOpen() {
			toggleBlk = b
			break
		}
	}
	if toggleBlk == nil {
		t.Fatalf("expected a closed toggleHeading in showcase doc")
	}

	// Navigating to the match must automatically expand the collapsed toggle ancestor!
	ed.FindNavigate(0, props)
	if !toggleBlk.IsToggleOpen() {
		t.Fatalf("expected collapsed toggleHeading to auto-expand on FindNavigate")
	}

	// Replace inside the expanded toggle and verify Undo restores original text
	ed.find.replaceWith = "FOUND_NEEDLE"
	if !ed.ReplaceCurrentMatch(props, theme.PaletteFor(false)) {
		t.Fatalf("ReplaceCurrentMatch returned false")
	}
	if !strings.Contains(string(ed.GetDocumentJSON()), "FOUND_NEEDLE") {
		t.Fatalf("expected replaced text in document JSON")
	}
	ed.Undo()
	if !strings.Contains(string(ed.GetDocumentJSON()), "SECRET_NEEDLE") {
		t.Fatalf("expected Undo to restore SECRET_NEEDLE")
	}

	// Regex search + Replace All across multiple blocks
	ed.find.useRegex = true
	ed.find.query = `待办`
	ed.recomputeFindMatches()
	if len(ed.find.matches) != 2 {
		t.Fatalf("expected 2 regex matches for 待办, got %d", len(ed.find.matches))
	}
	ed.find.replaceWith = "任务"
	if replaced := ed.ReplaceAllMatches(props, theme.PaletteFor(false)); replaced != 2 {
		t.Fatalf("expected 2 replacements, got %d", replaced)
	}
	if strings.Contains(string(ed.GetDocumentJSON()), "未完成待办") {
		t.Fatalf("expected all occurrences replaced")
	}
}

func TestTableAndBlockReorderOperations(t *testing.T) {
	doc := NewEmptyDocumentAST()
	tbl := NewTableBlock(2, 2)
	doc.Blocks = []*BlockNode{NewParagraphBlock("A"), NewParagraphBlock("B"), tbl}

	AddTableRow(tbl)
	AddTableColumn(tbl)
	if len(tbl.Children) != 3 || len(tbl.Children[0].Children) != 3 {
		t.Fatalf("expected 3x3 table, got %dx%d", len(tbl.Children), len(tbl.Children[0].Children))
	}
	DeleteTableRow(tbl, 2)
	DeleteTableColumn(tbl, 2)
	if len(tbl.Children) != 2 || len(tbl.Children[0].Children) != 2 {
		t.Fatalf("expected 2x2 table after delete, got %dx%d", len(tbl.Children), len(tbl.Children[0].Children))
	}

	// Reorder sibling blocks
	if !doc.ReorderSiblingByID(doc.Blocks[1].ID, doc.Blocks[0].ID) {
		t.Fatalf("ReorderSiblingByID failed")
	}
	if doc.Blocks[0].PlainText() != "B" || doc.Blocks[1].PlainText() != "A" {
		t.Fatalf("unexpected order after reorder: %q, %q", doc.Blocks[0].PlainText(), doc.Blocks[1].PlainText())
	}
}

func makeSyntheticBitmap() *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, 64, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 64; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(180 + x), G: uint8(200 + y), B: 235, A: 255})
		}
	}
	return ui.NewBitmap(img)
}

func TestHeadlessGPURenderLightDarkAndInteractions(t *testing.T) {
	bmp := makeSyntheticBitmap()
	wbModalOpened := ""
	noteLinkOpened := ""
	submitCalled := false

	deps := contracts.BlockEditorDeps{
		Renderer: contracts.NoopMathMermaidRenderer{},
		GetBlobBitmap: func(sha256 string, maxSide int) *ui.Bitmap {
			return bmp
		},
		OnOpenNoteLink: func(targetID, label, heading string) {
			noteLinkOpened = targetID + "#" + heading
		},
		OnOpenWhiteboardModal: func(wbID string) {
			wbModalOpened = wbID
		},
		GetWhiteboardSummary: func(wbID string) (*model.WhiteboardSummary, bool) {
			return &model.WhiteboardSummary{
				ID:              wbID,
				Title:           "系统架构白板",
				ElementCount:    12,
				AttachedNoteIDs: []string{"note_arch"},
			}, true
		},
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{
				{ID: "note_arch", Title: "架构设计", FolderPath: "工程", Excerpt: "纯原生 GPU 架构说明"},
			}
		},
		FetchHeadings: func(noteID string) []tiptap.HeadingItem {
			return []tiptap.HeadingItem{{Text: "核心模块", Level: 2, Kind: "heading"}}
		},
		Templates: func() []contracts.TemplateSummary {
			return []contracts.TemplateSummary{{ID: "t1", Name: "会议纪要", Description: "标准模板"}}
		},
	}

	rawDoc := richShowcaseDocJSON()

	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handle := Factory()(deps)
			ed := handle.(*BlockEditor)
			ed.SetDocument("note_demo", rawDoc)
			ed.OpenFindReplace(true)
			ed.find.query = "Quiet"
			ed.recomputeFindMatches()

			// Also verify ScrollToHeading expands collapsed toggle heading
			ed.ScrollToHeading("折叠态隐藏章节 H3")

			props := contracts.BlockEditorProps{
				NoteID:     "note_demo",
				ShowTOC:    true,
				Typography: theme.TypographyFeishu,
				PaperWidth: theme.WidthStandard,
			}

			view := func(c *ui.Context) {
				mode := theme.ThemeLight
				if tc.dark {
					mode = theme.ThemeDark
				}
				theme.Apply(c, mode)
				ed.Render(c, props)
			}

			tt := ui.NewTesterWith(view, 1180, 900, ui.TesterOptions{Dark: tc.dark})

			// Test interactive click on "编辑画板" button inside moteWhiteboard block
			tt.Click("编辑画板")

			// Test opening SlashMenu overlay + BubbleMenu + NoteLinkMenu render cleanly without panic
			ed.focusedBlockID = ed.doc.Blocks[1].ID
			if st, ok := ed.richStates[ed.focusedBlockID]; ok {
				st.doc.SetSelection(0, 4)
			}
			tt.Advance(50 * time.Millisecond)

			// Test SlashMenu render
			ed.slashMenu = slashMenuState{open: true, blockID: ed.doc.Blocks[1].ID, query: ""}
			tt.Advance(50 * time.Millisecond)
			ed.slashMenu.open = false

			// Test NoteLinkMenu render (both note mode & secondary heading mode)
			ed.linkMenu = noteLinkMenuState{open: true, blockID: ed.doc.Blocks[1].ID, trigger: TriggerWikilink, notePart: "架构"}
			tt.Advance(50 * time.Millisecond)
			ed.linkMenu.hasHeading = true
			ed.linkMenu.headingPart = "核心"
			tt.Advance(50 * time.Millisecond)
			ed.linkMenu.open = false

			// Encode final rendered frame to valid PNG and verify non-uniform image
			img := tt.Image()
			if img == nil || img.Bounds().Empty() {
				t.Fatalf("expected non-empty rendered image")
			}
			var pngBuf bytes.Buffer
			if err := png.Encode(&pngBuf, img); err != nil {
				t.Fatalf("png.Encode failed: %v", err)
			}
			if pngBuf.Len() < 1024 {
				t.Fatalf("encoded PNG suspiciously tiny (%d bytes)", pngBuf.Len())
			}
			// Verify non-blank variance (not a single flat color)
			first := img.RGBAAt(0, 0)
			diffs := 0
			for y := 0; y < img.Bounds().Dy(); y += 8 {
				for x := 0; x < img.Bounds().Dx(); x += 8 {
					if img.RGBAAt(x, y) != first {
						diffs++
					}
				}
			}
			if diffs < 50 {
				t.Fatalf("rendered %s image appears blank (only %d differing sampled pixels)", tc.name, diffs)
			}
		})
	}

	// Test Compact mode (used by Quick Note & expanded whiteboard NoteCard):
	// FloatingToc must stay hidden and Cmd+Enter fires OnSubmitShortcut.
	t.Run("compact", func(t *testing.T) {
		ed := New(deps)
		ed.SetDocument("note_quick", tiptap.MarkdownToDocBytes("# 标题一\n\n## 标题二\n\n快速记录"))
		props := contracts.BlockEditorProps{
			NoteID:           "note_quick",
			Compact:          true,
			ShowTOC:          true,
			OnSubmitShortcut: func() { submitCalled = true },
		}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.Apply(c, theme.ThemeLight)
			ed.Render(c, props)
		}, 420, 340, ui.TesterOptions{})

		if tt.HasText("目录大纲") {
			t.Fatalf("FloatingToc must not show in Compact mode")
		}
		ed.Focus()
		tt.Advance(20 * time.Millisecond)
		tt.Key(ui.Cmd, ui.KeyEnter)
		if !submitCalled {
			t.Fatalf("expected Cmd+Enter to invoke OnSubmitShortcut in Compact mode")
		}
	})

	_ = wbModalOpened
	_ = noteLinkOpened
}

type spyMathMermaidRenderer struct {
	inlineCount  int
	blockCount   int
	mermaidCount int
	lastMermaid  string
}

func (s *spyMathMermaidRenderer) RenderInlineMath(c *ui.Context, latex string, fontSize float32, dark bool) {
	s.inlineCount++
	contracts.NoopMathMermaidRenderer{}.RenderInlineMath(c, latex, fontSize, dark)
}

func (s *spyMathMermaidRenderer) RenderBlockMath(c *ui.Context, latex string, maxWidth float32, dark bool) {
	s.blockCount++
	contracts.NoopMathMermaidRenderer{}.RenderBlockMath(c, latex, maxWidth, dark)
}

func (s *spyMathMermaidRenderer) RenderMermaid(c *ui.Context, source string, maxWidth float32, dark bool) {
	s.mermaidCount++
	s.lastMermaid = source
	contracts.NoopMathMermaidRenderer{}.RenderMermaid(c, source, maxWidth, dark)
}

func TestRendererDelegationCallbacksAndFileDrop(t *testing.T) {
	const fakeSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	spy := &spyMathMermaidRenderer{}
	var openedLink string
	var openedWB string
	var uploadedFiles []string

	deps := contracts.BlockEditorDeps{
		OnOpenNoteLink: func(targetID, label, heading string) {
			openedLink = targetID + ":" + label + "#" + heading
		},
		OnOpenWhiteboardModal: func(wbID string) {
			openedWB = wbID
		},
		GetWhiteboardSummary: func(wbID string) (*model.WhiteboardSummary, bool) {
			return &model.WhiteboardSummary{ID: wbID, Title: "测试画板", ElementCount: 5}, true
		},
		OnUploadBlob: func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
			uploadedFiles = append(uploadedFiles, filename+":"+mimeType)
			w, h := 100, 80
			return &contracts.UploadedBlob{SHA256: fakeSHA, MimeType: mimeType, SizeBytes: int64(len(data)), Width: &w, Height: &h}, nil
		},
		OnFetchExternalImage: func(rawURL string) (*contracts.UploadedBlob, error) {
			return &contracts.UploadedBlob{SHA256: fakeSHA, MimeType: "image/png", SizeBytes: 123}, nil
		},
	}

	// Compact doc with inlineMath, blockMath, mermaid, noteLink, collapsed toggleHeading, and moteWhiteboard all visible in viewport.
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			{
				ID:   nextBlockID(),
				Type: "paragraph",
				Inlines: []InlineNode{
					{Type: "inlineMath", Attrs: map[string]any{"latex": "x^2+y^2=r^2"}},
					{Type: "noteLink", Attrs: map[string]any{"targetId": "n_target", "label": "目标笔记", "heading": "概述", "trigger": "wikilink"}},
				},
			},
			NewToggleHeadingBlock(2, "折叠目标标题", false),
			NewBlockMathBlock(`\int_0^1 x\,dx`),
			NewCodeBlock("mermaid", "flowchart TD\n  A --> B"),
			NewWhiteboardBlock("wb_click_test", "点击测试白板", 180),
		},
	}

	ed := New(deps)
	ed.SetDocument("n_cb", EncodeDocument(doc))

	props := contracts.BlockEditorProps{
		NoteID:   "n_cb",
		Renderer: spy, // props.Renderer takes precedence over deps.Renderer
		ShowTOC:  true,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeLight)
		ed.Render(c, props)
	}, 960, 1200, ui.TesterOptions{})

	if spy.blockCount == 0 || spy.mermaidCount == 0 {
		t.Fatalf("expected props.Renderer blockMath & mermaid methods to be invoked: block=%d mermaid=%d", spy.blockCount, spy.mermaidCount)
	}

	// Verify NO duplicate bottom noteLink chip row exists below the paragraph:
	// "目标笔记 › 概述" should NOT appear as a separate button label outside the richtext paragraph.
	if tt.HasText("目标笔记 › 概述") {
		t.Fatalf("expected zero duplicate noteLink chips below paragraph")
	}

	// Click directly on the inline noteLink inside the paragraph (via richtext OnLink) -> invokes deps.OnOpenNoteLink!
	// First click the inlineMath attachment (at left edge of paragraph 0) to open InlineMath Popover -> invokes spy.RenderInlineMath!
	firstBlk := ed.doc.Blocks[0]
	st0 := ed.richStates[firstBlk.ID]
	if st0 == nil {
		t.Fatalf("expected richState for paragraph 0")
	}
	// Open inline math popover (same path as clicking inlineMath attachment in richtext) and render frame.
	ed.openInlineMathPopover(firstBlk.ID, "im_1", "x^2+y^2=r^2")
	tt.Frame()
	if spy.inlineCount == 0 {
		t.Fatalf("expected props.Renderer.RenderInlineMath to be invoked in InlineMath edit popover")
	}
	ed.inlineMathEditBlockID = ""
	tt.Frame()

	// Click directly on the inline noteLink pill inside paragraph 0 via coordinate hit-test.
	// Paragraph 0 contains [inlineMath attachment ~76px wide] immediately followed by [noteLink pill "目标笔记 › 概述"].
	// Find paragraph 0's box via the richtext element and click on the noteLink run!
	if paraRect, ok := tt.Find("paragraph"); ok {
		tt.ClickAt(paraRect.X+115, paraRect.Y+12)
		tt.Frame()
	}
	if openedLink != "n_target:目标笔记#概述" {
		t.Fatalf("expected clicking inline noteLink in richtext to invoke OnOpenNoteLink, got %q", openedLink)
	}

	// Click "编辑画板" -> invokes deps.OnOpenWhiteboardModal
	if err := tt.Click("编辑画板"); err != nil {
		t.Fatalf("Click 编辑画板: %v (texts=%v)", err, tt.Texts())
	}
	if openedWB != "wb_click_test" {
		t.Fatalf("expected OnOpenWhiteboardModal('wb_click_test'), got %q", openedWB)
	}

	// ScrollToHeading on collapsed toggleHeading itself auto-expands it!
	var toggleNode *BlockNode
	for _, b := range ed.doc.Blocks {
		if b.Type == "toggleHeading" {
			toggleNode = b
			break
		}
	}
	if toggleNode == nil || toggleNode.IsToggleOpen() {
		t.Fatalf("expected collapsed toggleHeading before ScrollToHeading")
	}
	ed.ScrollToHeading("折叠目标标题")
	if !toggleNode.IsToggleOpen() {
		t.Fatalf("expected ScrollToHeading to auto-expand collapsed toggleHeading")
	}

	// Test Finder dropped files: PNG becomes moteImage, PDF becomes moteAttachment.
	tmpDir := t.TempDir()
	imgPath := filepath.Join(tmpDir, "shot.png")
	pdfPath := filepath.Join(tmpDir, "spec.pdf")
	if err := os.WriteFile(imgPath, []byte{0x89, 0x50, 0x4e, 0x47}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.7"), 0o644); err != nil {
		t.Fatal(err)
	}
	ed.handleDroppedFiles([]string{imgPath, pdfPath}, props)
	if len(uploadedFiles) != 2 {
		t.Fatalf("expected 2 uploaded files, got %v", uploadedFiles)
	}
	jsonStr := string(ed.GetDocumentJSON())
	if !strings.Contains(jsonStr, `"moteImage"`) || !strings.Contains(jsonStr, `"moteAttachment"`) {
		t.Fatalf("expected moteImage and moteAttachment blocks after file drop: %s", jsonStr)
	}

	// Test clipboard PNG paste (OnUploadBlob) + external image URL paste (OnFetchExternalImage)
	ed.Focus()
	tt.Frame()
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a}))))
	tt.Command("paste")
	tt.Frame()
	if len(uploadedFiles) != 3 {
		t.Fatalf("expected clipboard PNG paste to upload 3rd blob, got %v", uploadedFiles)
	}

	extFetched := ""
	ed.deps.OnFetchExternalImage = func(rawURL string) (*contracts.UploadedBlob, error) {
		extFetched = rawURL
		return &contracts.UploadedBlob{SHA256: fakeSHA, MimeType: "image/png", SizeBytes: 123}, nil
	}
	tt.SetClipboard("https://cdn.example.com/diagram.png")
	tt.Command("paste")
	tt.Frame()
	if extFetched != "https://cdn.example.com/diagram.png" {
		t.Fatalf("expected external image URL paste to invoke OnFetchExternalImage, got %q", extFetched)
	}

	// Test external image URL detector
	if !looksLikeExternalImageURL("https://cdn.example.com/pic.webp?w=800") || looksLikeExternalImageURL("https://example.com/page") {
		t.Fatalf("external image URL detection failed")
	}
}

func TestLiveTypingMarkdownShortcutsAndBubbleFormat(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_live", tiptap.EmptyDocBytes())
	props := contracts.BlockEditorProps{NoteID: "n_live"}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeLight)
		ed.Render(c, props)
	}, 900, 600, ui.TesterOptions{})

	// Focus first paragraph and type "## 实时标题" -> should convert to heading level 2!
	ed.Focus()
	tt.Frame()
	tt.Type("## 实时标题")
	tt.Frame()

	if len(ed.doc.Blocks) == 0 || ed.doc.Blocks[0].Type != "heading" || ed.doc.Blocks[0].HeadingLevel() != 2 || ed.doc.Blocks[0].PlainText() != "实时标题" {
		t.Fatalf("expected live markdown shortcut to create H2 '实时标题', got type=%q lvl=%d text=%q",
			ed.doc.Blocks[0].Type, ed.doc.Blocks[0].HeadingLevel(), ed.doc.Blocks[0].PlainText())
	}

	// Select "实时" and click BubbleMenu "B" button -> should apply bold mark in Tiptap JSON!
	blkID := ed.doc.Blocks[0].ID
	if st, ok := ed.richStates[blkID]; ok {
		st.doc.SetSelection(0, 2)
	}
	tt.Frame()
	if err := tt.Click("B"); err != nil {
		t.Fatalf("Click BubbleMenu B: %v", err)
	}
	tt.Frame()

	if !strings.Contains(string(ed.GetDocumentJSON()), `"type":"bold"`) {
		t.Fatalf("expected BubbleMenu bold click to persist bold mark, got %s", string(ed.GetDocumentJSON()))
	}
}

func TestVisualLayoutPolishRegressions(t *testing.T) {
	// 1. P1-2b: inlineMath TagStyle must strip blue link underline cleanly.
	for _, dark := range []bool{false, true} {
		p := theme.PaletteFor(dark)
		sp := ui.Span{Underline: true, Color: p.Link}
		StyleNoteLinkSpan(inlineMathTag+"im_1", &sp, p)
		if sp.Underline || sp.DottedUnderline {
			t.Fatalf("dark=%v: inlineMath span must not have underline", dark)
		}
		if sp.Color != p.Text {
			t.Fatalf("dark=%v: inlineMath span color should be p.Text, got %v", dark, sp.Color)
		}
	}

	// 2. P1-2a + P2-1 + P2-3: verify Toggle H2 chevron is on the SAME horizontal row as its summary,
	//    FloatingToc items are left-aligned with visible H1 -> H2 -> H3 indentation,
	//    and blockMath opens its Quiet edit popover on click.
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewHeadingBlock(1, "一级标题总览"),
			{
				ID:   nextBlockID(),
				Type: "paragraph",
				Inlines: []InlineNode{
					{Type: "text", Text: "支持行内公式 "},
					{Type: "inlineMath", Attrs: map[string]any{"latex": `E = mc^2`}},
					{Type: "text", Text: " 与双链 "},
					{Type: "noteLink", Attrs: map[string]any{"targetId": "n_gpu", "label": "GPU 渲染管线", "heading": "", "trigger": "wikilink"}},
					{Type: "text", Text: " 无重复渲染。"},
				},
			},
			NewToggleHeadingBlock(2, "核心公式与流程图（折叠标题 H2）", true),
			NewHeadingBlock(3, "三级子章节"),
			NewBlockMathBlock(`\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}`),
		},
	}

	deps := contracts.BlockEditorDeps{
		Renderer: contracts.NoopMathMermaidRenderer{},
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{
				{ID: "n_gpu", Title: "GPU 渲染管线", FolderPath: "工程/渲染", Excerpt: "纯原生 Go GPU 矢量绘制"},
			}
		},
	}
	ed := New(deps)
	ed.SetDocument("n_polish", EncodeDocument(doc))
	ed.tocHoverSticky = true // keep FloatingToc expanded to verify left-aligned indentation

	props := contracts.BlockEditorProps{
		NoteID:     "n_polish",
		ShowTOC:    true,
		Typography: theme.TypographyFeishu,
		PaperWidth: theme.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeLight)
		ed.Render(c, props)
	}, 1200, 760, ui.TesterOptions{})

	// Verify P1-2a: Toggle H2 summary ("toggleHeadingSummary") sits right next to the disclosure button on the SAME row!
	sumRect, okSum := tt.Find("toggleHeadingSummary")
	if !okSum || sumRect.W <= 0 {
		t.Fatalf("expected toggleHeadingSummary element to be laid out")
	}
	// Click the chevron area directly to the left of toggleHeadingSummary (sumRect.X - 18, center Y):
	// if chevron is horizontally aligned on the same row, clicking there toggles open -> false!
	toggleBlk := ed.doc.Blocks[2]
	if !toggleBlk.IsToggleOpen() {
		t.Fatalf("expected toggle H2 initially open")
	}
	tt.ClickAt(sumRect.X-18, sumRect.Y+sumRect.H/2)
	tt.Frame()
	if toggleBlk.IsToggleOpen() {
		t.Fatalf("expected clicking chevron to the left of Toggle H2 summary (x=%.1f, y=%.1f) to collapse it; chevron may be misaligned!", sumRect.X-18, sumRect.Y+sumRect.H/2)
	}
	// Re-open it for clean state
	tt.ClickAt(sumRect.X-18, sumRect.Y+sumRect.H/2)
	tt.Frame()
	if !toggleBlk.IsToggleOpen() {
		t.Fatalf("expected second click on chevron to re-open Toggle H2")
	}

	// Verify P2-1: FloatingToc expanded items are left-aligned so H1 < H2 < H3 in X coordinate!
	rH1, ok1 := tt.Find("一级标题总览")
	rH2, ok2 := tt.Find("核心公式与流程图（折叠标题 H2）")
	rH3, ok3 := tt.Find("三级子章节")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("expected FloatingToc headings to be visible: ok1=%v ok2=%v ok3=%v", ok1, ok2, ok3)
	}
	// H3 (level 3, indent=20) must start further right than H1 (level 1, indent=0)!
	if !(rH3.X > rH1.X+12) {
		t.Fatalf("expected FloatingToc H3 (x=%.1f) to be indented right of H1 (x=%.1f); items may still be centered", rH3.X, rH1.X)
	}
	// H2 has a "▸" prefix icon before its text, so its text starts further right than H1 too.
	if !(rH2.X > rH1.X+8) {
		t.Fatalf("expected FloatingToc Toggle H2 (x=%.1f) to be indented right of H1 (x=%.1f)", rH2.X, rH1.X)
	}

	// Verify P1-2b: zero duplicate chips rendered for inlineMath or noteLink below the paragraph!
	if tt.HasText("GPU 渲染管线") {
		t.Fatalf("expected zero duplicate noteLink chips rendered outside richtext paragraph")
	}

	// Verify 250ms hover preview over inline noteLink pill appears directly under the inline pill!
	if paraRect, ok := tt.Find("paragraph"); ok {
		tt.Move(paraRect.X+230, paraRect.Y+12)
		tt.Advance(300 * time.Millisecond)
		if !tt.HasText("工程/渲染") {
			t.Fatalf("expected 250ms inline noteLink hover preview card showing folder path '工程/渲染'")
		}
	}
}

func TestSlashMenuClickBlankPaperFocusAndNoCrossFrameElementPanic(t *testing.T) {
	deps := contracts.BlockEditorDeps{
		Renderer: contracts.NoopMathMermaidRenderer{},
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{
				{ID: "n_ref", Title: "架构参考手册", FolderPath: "工程", Excerpt: "双链测试目标"},
			}
		},
	}
	ed := New(deps)
	ed.SetDocument("n_stab", tiptap.EmptyDocBytes())
	props := contracts.BlockEditorProps{
		NoteID:     "n_stab",
		PaperWidth: theme.WidthStandard,
	}

	var outsideText string
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeLight)
		ui.Column(c).Fill().Children(func() {
			// Sibling external input to force focus away from the editor across frames.
			ui.TextInputBase(c.Key("ext-focus-stealer"), &outsideText).
				Label("外部输入框").
				Height(28).FillWidth().Placeholder("外部输入框")
			ui.Box(c).Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
				ed.Render(c, props)
			})
		})
	}, 960, 720, ui.TesterOptions{})

	tt.Frame()
	tt.Frame()

	// 1. Click blank paper surface below the empty paragraph -> must focus paragraph 0!
	tt.ClickAt(480, 520)
	tt.Frame()
	tt.Frame()
	tt.Type("alpha /")
	tt.Frame()
	if !tt.HasText("标题 1") {
		t.Fatalf("expected slash menu open with '标题 1', texts=%v", tt.Texts())
	}

	// 2. Deliberately click external input while slash menu is open across multiple passes:
	// previously this panicked with "ui: element from pass N used in pass M" via focusedAnchorEl.Bounds().
	if err := tt.Click("外部输入框"); err != nil {
		t.Fatalf("Click 外部输入框: %v", err)
	}
	tt.Frame()
	tt.Frame()

	// 3. Re-click slash menu item "标题 1" directly while menu is visible -> must convert without panic!
	if err := tt.Click("标题 1"); err != nil {
		t.Fatalf("Click 标题 1: %v", err)
	}
	tt.Frame()
	tt.Frame()
	tt.Type("beta")
	tt.Frame()

	if len(ed.doc.Blocks) == 0 || ed.doc.Blocks[0].Type != "heading" || ed.doc.Blocks[0].HeadingLevel() != 1 {
		t.Fatalf("expected block 0 to be H1 heading, got %+v", ed.doc.Blocks[0])
	}
	if got := ed.doc.Blocks[0].PlainText(); !strings.Contains(got, "alpha ") || !strings.Contains(got, "beta") {
		t.Fatalf("expected H1 text to preserve 'alpha ' and append 'beta', got %q", got)
	}

	// 4. Open InlineMath popover and BubbleMenu LinkInput across passes (focus moves to popover inputs) -> zero panic!
	blkID := ed.doc.Blocks[0].ID
	if st, ok := ed.richStates[blkID]; ok {
		st.doc.SetSelection(0, 5)
	}
	tt.Frame()
	ed.linkInputOpen = true
	ed.linkInputBlockID = blkID
	tt.Frame()
	tt.Frame()
	ed.linkInputOpen = false
	ed.openInlineMathPopover(blkID, "im_test", "a^2+b^2=c^2")
	tt.Frame()
	tt.Frame()
	ed.inlineMathEditBlockID = ""
	tt.Frame()

	// 5. Enter -> "/双栏" -> click "双栏布局" -> click blank paper below columnList -> auto-appends empty paragraph!
	if st, ok := ed.richStates[blkID]; ok {
		end := st.doc.Text().Len()
		st.doc.SetSelection(end, end)
	}
	ed.Focus()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("/双栏")
	tt.Frame()
	if err := tt.Click("双栏布局"); err != nil {
		t.Fatalf("Click 双栏布局: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if len(ed.doc.Blocks) < 2 || ed.doc.Blocks[1].Type != "columnList" {
		t.Fatalf("expected block 1 to be columnList, got %+v", ed.doc.Blocks)
	}

	// Click blank area below the trailing columnList -> must append a new paragraph and focus it.
	blocksBefore := len(ed.doc.Blocks)
	tt.ClickAt(480, 620)
	tt.Frame()
	tt.Frame()
	if len(ed.doc.Blocks) != blocksBefore+1 || ed.doc.Blocks[len(ed.doc.Blocks)-1].Type != "paragraph" {
		t.Fatalf("expected blank-paper click below columnList to append trailing paragraph, got %d blocks (last=%v)",
			len(ed.doc.Blocks), ed.doc.Blocks[len(ed.doc.Blocks)-1].Type)
	}

	// 6. Type "[[" in the newly appended trailing paragraph and real-click "架构参考手册".
	tt.Type("[[架构")
	tt.Frame()
	if err := tt.Click("架构参考手册"); err != nil {
		t.Fatalf("Click 架构参考手册: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !strings.Contains(string(ed.GetDocumentJSON()), `"type":"noteLink"`) {
		t.Fatalf("expected noteLink in JSON after clicking link menu item, got %s", string(ed.GetDocumentJSON()))
	}
}

func TestQuietEditorInlineLinkStyleLeftTOCBlockHandleAndBackspaceToTitle(t *testing.T) {
	// 1. Verify Quiet.md inline noteLink styling: crisp blue link text with reserved icon PaddingStart and ZERO heavy pill background.
	for _, dark := range []bool{false, true} {
		p := theme.PaletteFor(dark)
		res := ui.Span{}
		StyleNoteLinkSpan(noteLinkTagRes+"nl_1", &res, p)
		if res.Background != ui.Transparent {
			t.Fatalf("dark=%v: resolved noteLink must have transparent background (no heavy pill), got %+v", dark, res.Background)
		}
		if res.Color != p.Link {
			t.Fatalf("dark=%v: resolved noteLink color = %+v, want pal.Link %+v", dark, res.Color, p.Link)
		}
		if res.PaddingStart < 12 {
			t.Fatalf("dark=%v: resolved noteLink PaddingStart=%v too small for leading micro icon", dark, res.PaddingStart)
		}

		unres := ui.Span{}
		StyleNoteLinkSpan(noteLinkTagUnres+"nl_2", &unres, p)
		if unres.Background != ui.Transparent || !unres.DottedUnderline || unres.PaddingStart < 12 {
			t.Fatalf("dark=%v: unresolved noteLink should have transparent bg, dotted underline, and icon PaddingStart: %+v", dark, unres)
		}
	}

	// 2. Verify Backspace at offset 0 of the very first top-level paragraph invokes SetOnBackspaceAtStart callback.
	backToTitleHits := 0
	ed := New(contracts.BlockEditorDeps{})
	ed.SetOnBackspaceAtStart(func() {
		backToTitleHits++
	})
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("第一段正文"),
			NewHeadingBlock(1, "一级大纲标题"),
			NewToggleHeadingBlock(2, "可折叠二级章节", false),
		},
	}
	ed.SetDocument("n_quiet", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_quiet",
		ShowTOC:    true,
		PaperWidth: theme.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeDark)
		ed.Render(c, props)
	}, 1120, 760, ui.TesterOptions{Dark: true})
	tt.Frame()

	// Focus first paragraph with caret at 0 and press Backspace.
	firstID := ed.doc.Blocks[0].ID
	if st, ok := ed.richStates[firstID]; ok {
		st.doc.SetSelection(0, 0)
	}
	ed.focusedBlockID = firstID
	ed.requestFocusBlockID = firstID
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if backToTitleHits != 1 {
		t.Fatalf("expected Backspace at offset 0 of first paragraph to invoke OnBackspaceAtStart once, got %d", backToTitleHits)
	}

	// 3. Verify left-edge ≡ outline trigger exists near left margin, opens on click, and expands collapsed Toggle H2!
	tocNode, ok := tt.Access("文档大纲")
	if !ok {
		t.Fatalf("expected left-edge '文档大纲' trigger button to render")
	}
	if tocNode.Bounds.X > 48 {
		t.Fatalf("expected '文档大纲' trigger anchored on left edge (X<=48), got X=%v", tocNode.Bounds.X)
	}
	if err := tt.Click("文档大纲"); err != nil {
		t.Fatalf("click '文档大纲' failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("目录大纲") || !tt.HasText("可折叠二级章节") {
		t.Fatalf("expected clicking ≡ trigger to open outline card with headings, texts=%v", tt.Texts())
	}
	if err := tt.Click("可折叠二级章节"); err != nil {
		t.Fatalf("click outline heading '可折叠二级章节' failed: %v", err)
	}
	tt.Frame()
	if !ed.doc.Blocks[2].IsToggleOpen() {
		t.Fatalf("expected clicking collapsed Toggle H2 in left outline to auto-expand it")
	}

	// 4. Verify [Type ::] floating block handle renders on focused paragraph ("T") and opens block menu with KeepFocus!
	if !tt.HasText("T") {
		t.Fatalf("expected focused paragraph's [T ::] handle badge 'T' to render, texts=%v", tt.Texts())
	}
	if err := tt.Click("块操作手柄"); err != nil {
		t.Fatalf("click [T ::] block handle failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("转换为") || !tt.HasText("复制块") {
		t.Fatalf("expected clicking [T ::] handle to open block action menu, texts=%v", tt.Texts())
	}
}

func TestLightModeUncheckedTaskCheckboxBorderVisibilityAndToggle(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	taskDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "taskList",
				"content": []any{
					map[string]any{
						"type":  "taskItem",
						"attrs": map[string]any{"checked": false},
						"content": []any{
							map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "可见边框待办项"}}},
						},
					},
				},
			},
		},
	}
	raw, _ := json.Marshal(taskDoc)
	ed.SetDocument("n_task_cb", raw)

	var lastSaved []byte
	props := contracts.BlockEditorProps{
		NoteID:     "n_task_cb",
		PaperWidth: theme.WidthStandard,
		OnChange: func(ch contracts.EditorChange) {
			lastSaved = append([]byte(nil), ch.ContentJSON...)
		},
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeLight)
		ed.Render(c, props)
	}, 900, 320, ui.TesterOptions{Dark: false})
	tt.Frame()

	var cbBounds ui.Rect
	found := false
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleCheckBox {
			cbBounds = acc.Bounds
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected accessible task checkbox node")
	}

	// Verify the unchecked square border in Light mode is clearly distinct from pure #ffffff paper.
	img := tt.Image()
	if img == nil {
		t.Fatal("nil rendered image")
	}
	minLuma := 255
	x0 := max(0, int(cbBounds.X)-1)
	y0 := max(0, int(cbBounds.Y)-1)
	x1 := min(img.Bounds().Dx()-1, int(cbBounds.X+cbBounds.W)+1)
	y1 := min(img.Bounds().Dy()-1, int(cbBounds.Y+cbBounds.H)+1)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			px := img.RGBAAt(x, y)
			luma := (int(px.R) + int(px.G) + int(px.B)) / 3
			if luma < minLuma {
				minLuma = luma
			}
		}
	}
	if minLuma > 210 {
		t.Fatalf("unchecked Light-mode task checkbox border too faint on white paper: darkest pixel luma=%d (want <= 210)", minLuma)
	}

	// Clicking the checkbox toggles checked=true and fires OnChange.
	tt.ClickAt(cbBounds.X+cbBounds.W/2, cbBounds.Y+cbBounds.H/2)
	tt.Frame()
	if !strings.Contains(string(lastSaved), `"checked":true`) {
		t.Fatalf("expected clicking task checkbox to persist checked=true, got %s", string(lastSaved))
	}
}
