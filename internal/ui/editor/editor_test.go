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

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
	"github.com/Lynrando/Mote/internal/theme"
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
					map[string]any{"type": "text", "text": "Mote 纯原生块级编辑器"},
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
						"text": "高亮文本",
						"marks": []any{
							map[string]any{"type": "textStyle", "attrs": map[string]any{"color": "#245bdb"}},
							map[string]any{"type": "highlight", "attrs": map[string]any{"color": "light-yellow"}},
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

	change := ComputeEditorChange(ast)
	if !strings.Contains(change.PlainText, "Mote 纯原生块级编辑器") {
		t.Fatalf("expected PlainText to contain heading, got %q", change.PlainText)
	}
	if change.CoverBlobHash != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("unexpected CoverBlobHash: %q", change.CoverBlobHash)
	}
	if len(change.BlobHashes) != 2 {
		t.Fatalf("expected 2 blob hashes (image+attachment), got %v", change.BlobHashes)
	}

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

	// Verify H5 and H6 round-trip cleanly without clamping to H4.
	h56 := DecodeDocument(json.RawMessage(`{"type":"doc","content":[{"type":"heading","attrs":{"level":5},"content":[{"type":"text","text":"五级"}]},{"type":"heading","attrs":{"level":6},"content":[{"type":"text","text":"六级"}]}]}`))
	if h56.Blocks[0].HeadingLevel() != 5 || h56.Blocks[1].HeadingLevel() != 6 {
		t.Fatalf("expected H5/H6 heading levels preserved, got %d/%d", h56.Blocks[0].HeadingLevel(), h56.Blocks[1].HeadingLevel())
	}
}

func TestRichTextBridgeLosslessMarksAndColors(t *testing.T) {
	inlines := []InlineNode{
		{Type: "text", Text: "BoldItalic", Marks: []Mark{{Type: "bold"}, {Type: "italic"}}},
		{Type: "text", Text: "StrikeUnder", Marks: []Mark{{Type: "strike"}, {Type: "underline"}}},
		{Type: "text", Text: "code()", Marks: []Mark{{Type: "code"}}},
		{Type: "text", Text: "Colored", Marks: []Mark{
			{Type: "textStyle", Attrs: map[string]any{"color": "#d83931"}},
			{Type: "highlight", Attrs: map[string]any{"color": "light-yellow"}},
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
		theme.WithDark(dark, func() {
			reg := newInlineRegistry()
			rt := InlinesToRichText(inlines, reg)
			back := RichTextToInlines(rt, reg)
			if len(back) != len(inlines) {
				t.Fatalf("dark=%v: inline count mismatch: got %d, want %d", dark, len(back), len(inlines))
			}
			colored := back[3]
			var gotTextHex, gotHlSpec string
			for _, m := range colored.Marks {
				if m.Type == "textStyle" {
					gotTextHex = attrStr(m.Attrs, "color")
				}
				if m.Type == "highlight" {
					gotHlSpec = attrStr(m.Attrs, "color")
				}
			}
			if gotTextHex != "#d83931" || gotHlSpec != "light-yellow" {
				t.Fatalf("dark=%v: colors mutated across bridge: text=%q hl=%q", dark, gotTextHex, gotHlSpec)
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
		})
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

	ed.mutateStructural(props, func() bool {
		ed.doc.InsertBlockAfter(ed.doc.Blocks[0].ID, NewParagraphBlock("second"))
		return true
	})
	if ed.history.UndoLen() != 2 || len(ed.doc.Blocks) != 2 {
		t.Fatalf("expected 2 undo steps and 2 blocks, got undo=%d blocks=%d", ed.history.UndoLen(), len(ed.doc.Blocks))
	}

	ed.Undo()
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].PlainText() != "abc" || !ed.CanRedo() {
		t.Fatalf("undo structural failed")
	}
	ed.Undo()
	if ed.doc.Blocks[0].PlainText() != "" || ed.CanUndo() {
		t.Fatalf("undo typing failed")
	}
	ed.Redo()
	ed.Redo()
	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[1].PlainText() != "second" {
		t.Fatalf("redo failed")
	}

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

	EqualizeColumnWidths(cl)
	w = ColumnWidths(cl)
	for i, pct := range w {
		if pct < 24.9 || pct > 25.1 {
			t.Fatalf("expected equal 25%% widths, col[%d]=%.2f", i, pct)
		}
	}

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
		{"##### 五级标题", "h5", "五级标题"},
		{"###### 六级标题", "h6", "六级标题"},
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

	inlines, changed := ConvertInlineMathShortcut([]InlineNode{
		{Type: "text", Text: `价格 $100-$200，公式 $a^2 + b^2 = c^2$ 完成`},
	})
	if !changed || len(inlines) != 3 || inlines[1].Type != "inlineMath" || attrStr(inlines[1].Attrs, "latex") != `a^2 + b^2 = c^2` {
		t.Fatalf("inline math conversion unexpected: changed=%v inlines=%+v", changed, inlines)
	}
	if _, currChanged := ConvertInlineMathShortcut([]InlineNode{{Type: "text", Text: "预算 $500 或 $1,200.50"}}); currChanged {
		t.Fatalf("currency amounts must not trigger inlineMath")
	}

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

func TestSlashMenuGroupsFuzzyFilteringAndTemplates(t *testing.T) {
	// Legacy global templates must NOT appear inside "/" slash command menu (templates live exclusively in Collections, #40).
	tpls := []contracts.TemplateSummary{
		{ID: "tpl_daily", Name: "每日复盘", Description: "自动填充日期与待办"},
	}
	all := FilterSlashCommands("", tpls)
	groups := map[string]bool{}
	for _, it := range all {
		groups[it.Group] = true
		if it.TemplateID != "" {
			t.Fatalf("expected zero legacy template items in slash menu, found %+v", it)
		}
	}
	for _, g := range []string{"Basic", "Lists & Quotes", "Layout & Data", "Diagrams & Media"} {
		if !groups[g] {
			t.Fatalf("missing Mote slash group %q", g)
		}
	}
	if groups["Templates"] {
		t.Fatalf("legacy global Templates group must be retired from '/' slash menu")
	}

	// Verify exact fuzzy queries across English labels, CJK keywords, markdown triggers & pinyin.
	queries := []struct {
		q      string
		wantID string
	}{
		{"h1", "h1"},
		{"heading 1", "h1"},
		{"two columns", "columns2"},
		{"canvas", "whiteboard"},
		{"to-do", "taskList"},
		{"divider", "horizontalRule"},
		{"双栏", "columns2"},
		{"白板", "whiteboard"},
		{"table", "table"},
		{"callout", "callout"},
		{"mermaid", "mermaid"},
		{"$$", "blockMath"},
		{"img", "image"},
		{"3col", "columns3"},
		{"bg", "table"},
		{"dmk", "codeBlock"},
	}
	for _, tc := range queries {
		got := FilterSlashCommands(tc.q, tpls)
		if len(got) == 0 || got[0].ID != tc.wantID {
			t.Fatalf("FilterSlashCommands(%q) top=%v, want ID=%q", tc.q, got, tc.wantID)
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

	hs := []tiptap.HeadingItem{
		{Text: "背景介绍", Level: 1, Kind: "heading"},
		{Text: "核心渲染管线", Level: 2, Kind: "toggleHeading"},
	}
	if fh := FilterHeadings(hs, "管线"); len(fh) != 1 || fh[0].Kind != "toggleHeading" {
		t.Fatalf("unexpected heading filter result: %+v", fh)
	}
}

func TestFindReplaceAutoExpandToggleAndRegex(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n1", richShowcaseDocJSON())
	props := contracts.BlockEditorProps{NoteID: "n1"}
	ed.lastProps = props
	ed.hasLastProps = true

	ed.OpenFindReplace(true)
	ed.find.query = "SECRET_NEEDLE"
	ed.recomputeFindMatches()
	if len(ed.find.matches) != 1 {
		t.Fatalf("expected 1 match inside collapsed toggle, got %d", len(ed.find.matches))
	}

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

	ed.FindNavigate(0, props)
	if !toggleBlk.IsToggleOpen() {
		t.Fatalf("expected collapsed toggleHeading to auto-expand on FindNavigate")
	}

	ed.find.replaceWith = "FOUND_NEEDLE"
	if !ed.ReplaceCurrentMatch(props) {
		t.Fatalf("ReplaceCurrentMatch returned false")
	}
	if !strings.Contains(string(ed.GetDocumentJSON()), "FOUND_NEEDLE") {
		t.Fatalf("expected replaced text in document JSON")
	}
	ed.Undo()
	if !strings.Contains(string(ed.GetDocumentJSON()), "SECRET_NEEDLE") {
		t.Fatalf("expected Undo to restore SECRET_NEEDLE")
	}

	ed.find.useRegex = true
	ed.find.query = `待办`
	ed.recomputeFindMatches()
	if len(ed.find.matches) != 2 {
		t.Fatalf("expected 2 regex matches for 待办, got %d", len(ed.find.matches))
	}
	ed.find.replaceWith = "任务"
	if replaced := ed.ReplaceAllMatches(props); replaced != 2 {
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
	ToggleTableHeaderRow(tbl)
	if tbl.Children[0].Children[0].Type != "tableCell" {
		t.Fatalf("expected ToggleTableHeaderRow to switch tableHeader -> tableCell")
	}
	ToggleTableHeaderRow(tbl)
	if tbl.Children[0].Children[0].Type != "tableHeader" {
		t.Fatalf("expected second ToggleTableHeaderRow to restore tableHeader")
	}
	DeleteTableRow(tbl, 2)
	DeleteTableColumn(tbl, 2)
	if len(tbl.Children) != 2 || len(tbl.Children[0].Children) != 2 {
		t.Fatalf("expected 2x2 table after delete, got %dx%d", len(tbl.Children), len(tbl.Children[0].Children))
	}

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

func TestSlashMenuClickFocusStabilityAndHangFlip(t *testing.T) {
	wbCreated := 0
	deps := contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		OnCreateWhiteboard: func() (string, string, error) {
			wbCreated++
			return "wb_new_1", "新建白板", nil
		},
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
		PaperWidth: contracts.WidthStandard,
	}

	var outsideText string
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Column(c).Fill().Children(func() {
				ui.TextInputBase(c.Key("ext-focus-stealer"), &outsideText).
					Label("外部输入框").
					Height(28).FillWidth().Placeholder("外部输入框")
				ui.Box(c).Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
					ed.Render(c, props)
				})
			})
		})
	}, 960, 720, ui.TesterOptions{})

	tt.Frame()
	tt.Frame()

	// 1. Click blank paper below empty paragraph -> focuses paragraph 0 cleanly.
	tt.ClickAt(480, 520)
	tt.Frame()
	tt.Frame()
	tt.Type("alpha /")
	tt.Frame()
	if !tt.HasText("Basic") || !tt.HasText("Heading 1") || !tt.HasText("Lists & Quotes") {
		t.Fatalf("expected Mote grouped slash menu open with groups & 'Heading 1', texts=%v", tt.Texts())
	}

	// 2. Click external input while slash menu is open across frames -> ZERO cross-frame ui.Element panic
	// and OnClickOutside dismisses the slash menu cleanly!
	if err := tt.Click("外部输入框"); err != nil {
		t.Fatalf("Click 外部输入框: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ed.slashMenu.open {
		t.Fatalf("expected clicking outside slash menu to dismiss it")
	}

	// Re-open slash menu on paragraph 0 via '/' so step 3 clicks "Heading 1" cleanly.
	tt.ClickAt(480, 520)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Type("/")
	tt.Frame()

	// 3. Real mouse click on Mote slash row "Heading 1" -> converts to H1 & keeps focus!
	if err := tt.Click("Heading 1"); err != nil {
		t.Fatalf("Click Heading 1: %v (texts=%v)", err, tt.Texts())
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

	// 4. Enter -> "/双栏" -> click "Two columns" -> click blank paper below columnList -> appends paragraph!
	blkID := ed.doc.Blocks[0].ID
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
	if err := tt.Click("Two columns"); err != nil {
		t.Fatalf("Click Two columns: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if len(ed.doc.Blocks) < 2 || ed.doc.Blocks[1].Type != "columnList" {
		t.Fatalf("expected block 1 to be columnList, got %+v", ed.doc.Blocks)
	}

	// Click blank area below trailing columnList -> appends new paragraph and focuses it.
	blocksBefore := len(ed.doc.Blocks)
	tt.ClickAt(480, 620)
	tt.Frame()
	tt.Frame()
	if len(ed.doc.Blocks) != blocksBefore+1 || ed.doc.Blocks[len(ed.doc.Blocks)-1].Type != "paragraph" {
		t.Fatalf("expected blank-paper click below columnList to append trailing paragraph")
	}

	// 5. Type "/白板" and click "Canvas" -> calls OnCreateWhiteboard & inserts moteWhiteboard!
	tt.Type("/白板")
	tt.Frame()
	if err := tt.Click("Canvas"); err != nil {
		t.Fatalf("Click Canvas: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if wbCreated != 1 || !strings.Contains(string(ed.GetDocumentJSON()), `"moteWhiteboard"`) {
		t.Fatalf("expected whiteboard inserted via slash menu, wbCreated=%d json=%s", wbCreated, string(ed.GetDocumentJSON()))
	}

	// 6. Type "[[" in trailing paragraph and real-click "架构参考手册" -> inserts noteLink!
	tt.Type("[[架构")
	tt.Frame()
	if err := tt.Click("架构参考手册"); err != nil {
		t.Fatalf("Click 架构参考手册: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !strings.Contains(string(ed.GetDocumentJSON()), `"type":"noteLink"`) {
		t.Fatalf("expected noteLink in JSON after clicking wikilink item")
	}

	// 7. Verify design.Hang flips slash menu above caret near window bottom!
	pos, above := design.Hang(ui.Rect{X: 120, Y: 660, W: 2, H: 22}, design.AlignStart, 380, design.Size{W: 960, H: 720})
	if !above || pos.Y >= 660 {
		t.Fatalf("expected design.Hang near bottom of 720px window to flip above caret, got pos=%+v above=%v", pos, above)
	}
}

func TestSelectionToolbarBlockHandleTOCTaskCheckboxAndBackspaceToTitle(t *testing.T) {
	// 1. Verify Mote inline noteLink styling (transparent background, theme.Link() color, icon space).
	for _, dark := range []bool{false, true} {
		theme.WithDark(dark, func() {
			res := ui.Span{}
			StyleNoteLinkSpan(noteLinkTagRes+"nl_1", &res)
			if res.Background != ui.Transparent || res.Color != theme.Link() || res.PaddingStart < 12 {
				t.Fatalf("dark=%v: resolved noteLink style unexpected: %+v", dark, res)
			}
			unres := ui.Span{}
			StyleNoteLinkSpan(noteLinkTagUnres+"nl_2", &unres)
			if unres.Background != ui.Transparent || !unres.DottedUnderline || unres.PaddingStart < 12 {
				t.Fatalf("dark=%v: unresolved noteLink style unexpected: %+v", dark, unres)
			}
		})
	}

	// 1b. Verify shadow-layout wrap width mirrors mygo/ui/richtext's 1-DIP trailing caret reserve.
	if got := richtextWrapWidth(0); got != 0 {
		t.Fatalf("richtextWrapWidth(0) = %v, want 0", got)
	}
	if got := richtextWrapWidth(0.5); got != 1 {
		t.Fatalf("richtextWrapWidth(0.5) = %v, want 1", got)
	}
	if got := richtextWrapWidth(640); got != 639 {
		t.Fatalf("richtextWrapWidth(640) = %v, want 639", got)
	}

	// 2. Verify Backspace at offset 0 of first paragraph triggers SetOnBackspaceToTitle.
	backToTitleHits := 0
	ed := New(contracts.BlockEditorDeps{})
	ed.SetOnBackspaceToTitle(func() {
		backToTitleHits++
	})
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("第一段正文内容"),
			NewHeadingBlock(1, "一级大纲标题"),
			NewToggleHeadingBlock(2, "可折叠二级章节", false),
			NewTaskListBlock(false, "设计系统待办项"),
		},
	}
	ed.SetDocument("n_mote", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_mote",
		ShowTOC:    true,
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1120, 760, ui.TesterOptions{Dark: false})
	tt.Frame()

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
		t.Fatalf("expected Backspace at start of first paragraph to invoke OnBackspaceToTitle once, got %d", backToTitleHits)
	}

	// 3. Select text in first paragraph -> Floating design.Toolbar appears -> click Bold & Color!
	if st, ok := ed.richStates[firstID]; ok {
		st.doc.SetSelection(0, 3)
	}
	tt.Frame()
	if err := tt.Click("Bold"); err != nil {
		t.Fatalf("Click floating toolbar Bold failed: %v", err)
	}
	tt.Frame()
	if !strings.Contains(string(ed.GetDocumentJSON()), `"type":"bold"`) {
		t.Fatalf("expected floating selection toolbar Bold to persist bold mark, got %s", string(ed.GetDocumentJSON()))
	}
	if err := tt.Click("Color"); err != nil {
		t.Fatalf("Click floating toolbar Color failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Text color") || !tt.HasText("Background color") {
		t.Fatalf("expected color swatch popover with Text color & Background color, texts=%v", tt.Texts())
	}
	// Collapse selection to hide selection toolbar before testing handle/TOC
	if st, ok := ed.richStates[firstID]; ok {
		st.doc.SetSelection(0, 0)
	}
	tt.Frame()

	// 4. Verify left-edge ≡ TOC trigger opens floating design.Popover and auto-expands collapsed Toggle H2!
	tocNode, ok := tt.Access("Outline")
	if !ok || tocNode.Bounds.X > 48 {
		t.Fatalf("expected left-edge 'Outline' trigger at X<=48, ok=%v bounds=%+v", ok, tocNode.Bounds)
	}
	if err := tt.Click("Outline"); err != nil {
		t.Fatalf("click 'Outline' failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Outline") || !tt.HasText("可折叠二级章节") {
		t.Fatalf("expected TOC popover with headings, texts=%v", tt.Texts())
	}
	if err := tt.Click("可折叠二级章节"); err != nil {
		t.Fatalf("click TOC heading failed: %v", err)
	}
	tt.Frame()
	if !ed.doc.Blocks[2].IsToggleOpen() {
		t.Fatalf("expected clicking collapsed Toggle H2 in TOC to auto-expand it")
	}

	// 5. Verify hover-revealed calm block handle click opens block action popover (Turn into / Move up / Move down / Duplicate / Copy link / Delete)
	ed.focusedBlockID = firstID
	ed.requestFocusBlockID = firstID
	tt.Frame()
	for _, acc := range tt.AccessAll() {
		if acc.Name == "paragraph" {
			tt.Move(acc.Bounds.X+20, acc.Bounds.Y+8)
			break
		}
	}
	tt.Frame()
	if err := tt.Click("Drag or click for options"); err != nil {
		t.Fatalf("click block handle failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Turn into") || !tt.HasText("Duplicate") || !tt.HasText("Delete") {
		t.Fatalf("expected block action popover rows, texts=%v", tt.Texts())
	}
	// Click "Turn into" submenu and convert paragraph -> "Callout"
	if err := tt.Click("Turn into"); err != nil {
		t.Fatalf("click Turn into failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Callout"); err != nil {
		t.Fatalf("click Callout in turn-into submenu failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if ed.doc.Blocks[0].Type != "callout" {
		t.Fatalf("expected block 0 converted to callout, got %s", ed.doc.Blocks[0].Type)
	}

	// 6. Verify task list uses design.Checkbox (RoleCheckBox) and toggles cleanly!
	var cbBounds ui.Rect
	foundCB := false
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleCheckBox {
			cbBounds = acc.Bounds
			foundCB = true
			break
		}
	}
	if !foundCB {
		t.Fatalf("expected accessible design.Checkbox node for taskList")
	}
	tt.ClickAt(cbBounds.X+cbBounds.W/2, cbBounds.Y+cbBounds.H/2)
	tt.Frame()
	if !strings.Contains(string(ed.GetDocumentJSON()), `"checked":true`) {
		t.Fatalf("expected clicking design.Checkbox to toggle checked=true, got %s", string(ed.GetDocumentJSON()))
	}
}

func TestLightAndDarkPNGSanityWithOpenSlashMenu(t *testing.T) {
	bmp := makeSyntheticBitmap()
	deps := contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		GetBlobBitmap: func(sha256 string, maxSide int) *ui.Bitmap {
			return bmp
		},
		OnOpenWhiteboardModal: func(wbID string) {},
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
	outDir := os.Getenv("MOTE_EDITOR_PNG_DIR")

	var lightMeanLuma, darkMeanLuma float64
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
			ed.OpenFindReplace(false)
			ed.find.query = "Calm"
			ed.recomputeFindMatches()

			props := contracts.BlockEditorProps{
				NoteID:     "note_demo",
				ShowTOC:    true,
				PaperWidth: contracts.WidthStandard,
			}

			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(tc.dark, func() {
					ed.Render(c, props)
				})
			}, 1180, 900, ui.TesterOptions{Dark: tc.dark})

			// Open the structured grouped Slash Command Menu over the editor so the PNG captures both!
			ed.focusedBlockID = ed.doc.Blocks[1].ID
			ed.requestFocusBlockID = ed.doc.Blocks[1].ID
			tt.Frame()
			ed.slashMenu = slashMenuState{
				open:        true,
				blockID:     ed.doc.Blocks[1].ID,
				query:       "",
				selectedIdx: 1,
			}
			tt.Frame()

			if !tt.HasText("Basic") || !tt.HasText("Heading 1") || !tt.HasText("To-do list") {
				t.Fatalf("%s: expected open Mote slash menu text, got %v", tc.name, tt.Texts())
			}

			img := tt.Image()
			if img == nil || img.Bounds().Empty() {
				t.Fatalf("%s: expected non-empty rendered image", tc.name)
			}
			var pngBuf bytes.Buffer
			if err := png.Encode(&pngBuf, img); err != nil {
				t.Fatalf("%s: png.Encode failed: %v", tc.name, err)
			}
			if pngBuf.Len() < 2048 {
				t.Fatalf("%s: encoded PNG too small (%d bytes)", tc.name, pngBuf.Len())
			}

			if outDir != "" {
				_ = os.MkdirAll(outDir, 0o755)
				_ = os.WriteFile(filepath.Join(outDir, "mote_editor_"+tc.name+".png"), pngBuf.Bytes(), 0o644)
			}

			// Verify pixel variance and Light vs Dark luminance separation.
			first := img.RGBAAt(0, 0)
			diffs := 0
			var lumaSum float64
			samples := 0
			for y := 0; y < img.Bounds().Dy(); y += 8 {
				for x := 0; x < img.Bounds().Dx(); x += 8 {
					px := img.RGBAAt(x, y)
					if px != first {
						diffs++
					}
					lumaSum += 0.299*float64(px.R) + 0.587*float64(px.G) + 0.114*float64(px.B)
					samples++
				}
			}
			if diffs < 100 {
				t.Fatalf("%s: rendered image appears blank (only %d differing sampled pixels)", tc.name, diffs)
			}
			mean := lumaSum / float64(max(1, samples))
			if tc.dark {
				darkMeanLuma = mean
			} else {
				lightMeanLuma = mean
			}
		})
	}

	if lightMeanLuma <= darkMeanLuma+80 {
		t.Fatalf("expected clear Light vs Dark luminance contrast, got light=%.1f dark=%.1f", lightMeanLuma, darkMeanLuma)
	}
}

func TestRendererDelegationCallbacksFileDropAndClipboard(t *testing.T) {
	const fakeSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var uploadedFiles []string
	var openedWB string

	deps := contracts.BlockEditorDeps{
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

	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("粘贴目标段落"),
			NewWhiteboardBlock("wb_click_test", "点击测试白板", 180),
		},
	}
	ed := New(deps)
	ed.SetDocument("n_cb", EncodeDocument(doc))
	props := contracts.BlockEditorProps{NoteID: "n_cb"}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 720, ui.TesterOptions{})

	// Select whiteboard block to reveal hover/active concentric icon bar ("Preview canvas" + "Edit canvas").
	ed.selectedBlockID = ed.doc.Blocks[1].ID
	tt.Frame()
	if err := tt.Click("Edit canvas"); err != nil {
		t.Fatalf("Click Edit canvas: %v (texts=%v)", err, tt.Texts())
	}
	if openedWB != "wb_click_test" {
		t.Fatalf("expected OnOpenWhiteboardModal('wb_click_test'), got %q", openedWB)
	}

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

	ed.Focus()
	tt.Frame()
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a}))))
	tt.Command("paste")
	tt.Frame()
	if len(uploadedFiles) != 3 {
		t.Fatalf("expected clipboard PNG paste to upload 3rd blob, got %v", uploadedFiles)
	}
}

func TestResolvePaperWidthHonorsExplicitPaperWidth(t *testing.T) {
	w, full := resolvePaperWidth(contracts.BlockEditorProps{PageWidth: "standard"})
	if full || w != 740 {
		t.Fatalf("standard = (%.1f, %v), want (740, false)", w, full)
	}
	w, full = resolvePaperWidth(contracts.BlockEditorProps{PageWidth: "wide"})
	if full || w != 960 {
		t.Fatalf("wide = (%.1f, %v), want (960, false)", w, full)
	}
	w, full = resolvePaperWidth(contracts.BlockEditorProps{PageWidth: "full", PaperWidth: 720})
	if !full || w != 0 {
		t.Fatalf("full = (%.1f, %v), want (0, true)", w, full)
	}
	w, full = resolvePaperWidth(contracts.BlockEditorProps{PageWidth: "standard", PaperWidth: 680})
	if full || w != 680 {
		t.Fatalf("explicit PaperWidth 680 = (%.1f, %v), want (680, false)", w, full)
	}
}

func TestSlashAndWikilinkMenuSingleLitRowAndScrollbarLane(t *testing.T) {
	deps := contracts.BlockEditorDeps{
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{
				{ID: "n1", Title: "架构设计总纲", FolderPath: "工程"},
				{ID: "n2", Title: "渲染管线规范", FolderPath: "工程"},
				{ID: "n3", Title: "发布清单", FolderPath: "产品"},
			}
		},
	}

	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("测试段落"),
		},
	}
	ed := New(deps)
	ed.SetDocument("n_menu", EncodeDocument(doc))
	blkID := ed.doc.Blocks[0].ID
	props := contracts.BlockEditorProps{NoteID: "n_menu", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(true, func() {
			ed.Render(c, props)
		})
	}, 960, 720, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// Open Mote slash menu with row 0 selected.
	ed.focusedBlockID = blkID
	ed.focusedAnchorBounds = ui.Rect{X: 120, Y: 80, W: 400, H: 26}
	ed.slashMenu = slashMenuState{
		open:        true,
		blockID:     blkID,
		query:       "",
		selectedIdx: 0,
	}
	tt.Frame()

	findLabel := func(label string) (ui.Rect, bool) {
		for _, node := range tt.AccessAll() {
			if node.Name == label {
				return node.Bounds, true
			}
		}
		return ui.Rect{}, false
	}

	sampleRowBg := func(img *image.RGBA, r ui.Rect) color.RGBA {
		// Sample top-right interior of the row pill (clear of left icon tile, middle text, and right shortcut).
		px := int(r.X + r.W - 3)
		py := int(r.Y + 4)
		return img.RGBAAt(px, py)
	}

	r0, ok0 := findLabel("Text")
	r1, ok1 := findLabel("Heading 1")
	r2, ok2 := findLabel("Heading 2")
	r3, ok3 := findLabel("Heading 3")
	if !ok0 || !ok1 || !ok2 || !ok3 {
		t.Fatalf("expected slash menu rows accessible: ok0=%v ok1=%v ok2=%v ok3=%v", ok0, ok1, ok2, ok3)
	}

	// Verify dedicated right scrollbar lane: popover width is slashMenuW (312), row starts at popLeft + MenuPad (4),
	// so popRight - rowRight = slashMenuW - MenuPad - r0.W must clear ScrollBarW + ScrollPad (11pt) cleanly.
	rightClearance := slashMenuW - design.GeoOf().MenuPad - r0.W
	if rightClearance < design.ScrollBarW+design.ScrollPad+2 {
		t.Fatalf("slash menu row right clearance = %.1fpt, want >= %.1fpt to clear scrollbar lane",
			rightClearance, design.ScrollBarW+design.ScrollPad+2)
	}

	// Initially only row 0 is lit; row 1/2/3 share unlit popover background.
	img0 := tt.Image()
	litCol := sampleRowBg(img0, r0)
	unlitCol := sampleRowBg(img0, r2)
	if litCol == unlitCol {
		t.Fatalf("expected row 0 (lit %+v) to differ visibly from row 2 (unlit %+v)", litCol, unlitCol)
	}

	// Hover row 2 ("二级标题"): single-lit-row rule must transfer highlight from row 0 to row 2 immediately.
	tt.Move(r2.X+r2.W/2, r2.Y+r2.H/2)
	imgHover := tt.Image()
	if ed.slashMenu.selectedIdx != 2 {
		t.Fatalf("expected hover on row 2 to update selectedIdx=2, got %d", ed.slashMenu.selectedIdx)
	}
	litCount := 0
	for i, r := range []ui.Rect{r0, r1, r2, r3} {
		px := sampleRowBg(imgHover, r)
		if px != unlitCol {
			litCount++
			if i != 2 {
				t.Errorf("row %d unexpectedly lit (%+v) while hovering row 2 (unlit=%+v)", i, px, unlitCol)
			}
		}
	}
	if litCount != 1 {
		t.Fatalf("expected strictly 1 lit slash menu row while hovering row 2, got %d", litCount)
	}

	// Keyboard Down while pointer remains stationary over row 2 moves single highlight to row 3.
	ed.handleSlashMenuKey(ui.KeyDown, props)
	tt.Frame()
	imgKey := tt.Image()
	if ed.slashMenu.selectedIdx != 3 {
		t.Fatalf("expected KeyDown to move selectedIdx=3 while pointer stationary on row 2, got %d", ed.slashMenu.selectedIdx)
	}
	litCount = 0
	for i, r := range []ui.Rect{r0, r1, r2, r3} {
		px := sampleRowBg(imgKey, r)
		if px != unlitCol {
			litCount++
			if i != 3 {
				t.Errorf("row %d unexpectedly lit (%+v) after KeyDown to row 3", i, px)
			}
		}
	}
	if litCount != 1 {
		t.Fatalf("expected strictly 1 lit slash menu row after KeyDown, got %d", litCount)
	}

	// Move pointer clear of overlays before opening Wikilink "[[" menu, then verify
	// the same single-lit-row discipline on hover and keyboard navigation.
	tt.Move(4, 4)
	ed.slashMenu.open = false
	ed.linkMenu = noteLinkMenuState{
		open:        true,
		blockID:     blkID,
		trigger:     TriggerWikilink,
		selectedIdx: 0,
	}
	tt.Frame()

	n0, hasN0 := findLabel("架构设计总纲")
	n1, hasN1 := findLabel("渲染管线规范")
	n2, hasN2 := findLabel("发布清单")
	if !hasN0 || !hasN1 || !hasN2 {
		t.Fatalf("expected wikilink menu rows accessible: n0=%v n1=%v n2=%v", hasN0, hasN1, hasN2)
	}
	imgWL0 := tt.Image()
	wlLit := sampleRowBg(imgWL0, n0)
	wlUnlit := sampleRowBg(imgWL0, n2)
	if wlLit == wlUnlit {
		t.Fatalf("expected wikilink row 0 (%+v) to differ from unlit row 2 (%+v)", wlLit, wlUnlit)
	}

	tt.Move(n2.X+n2.W/2, n2.Y+n2.H/2)
	imgWLHover := tt.Image()
	if ed.linkMenu.selectedIdx != 2 {
		t.Fatalf("expected wikilink hover on row 2 to update selectedIdx=2, got %d", ed.linkMenu.selectedIdx)
	}
	wlLitCount := 0
	for i, r := range []ui.Rect{n0, n1, n2} {
		if sampleRowBg(imgWLHover, r) != wlUnlit {
			wlLitCount++
			if i != 2 {
				t.Errorf("wikilink row %d unexpectedly lit while hovering row 2", i)
			}
		}
	}
	if wlLitCount != 1 {
		t.Fatalf("expected strictly 1 lit wikilink row on hover, got %d", wlLitCount)
	}

	// Keyboard Down while pointer remains stationary on row 2 wraps cleanly to row 0.
	ed.handleNoteLinkMenuKey(ui.KeyDown, props)
	tt.Frame()
	imgWLKey := tt.Image()
	if ed.linkMenu.selectedIdx != 0 {
		t.Fatalf("expected wikilink KeyDown wrap to selectedIdx=0, got %d", ed.linkMenu.selectedIdx)
	}
	wlLitCount = 0
	for i, r := range []ui.Rect{n0, n1, n2} {
		if sampleRowBg(imgWLKey, r) != wlUnlit {
			wlLitCount++
			if i != 0 {
				t.Errorf("wikilink row %d unexpectedly lit after KeyDown to row 0", i)
			}
		}
	}
	if wlLitCount != 1 {
		t.Fatalf("expected strictly 1 lit wikilink row after KeyDown, got %d", wlLitCount)
	}
}

func TestMentionDateCompletionInTemplateAndNormalNote(t *testing.T) {
	fixed := time.Date(2026, 12, 1, 9, 45, 0, 0, time.UTC)

	// 1. In Template mode ("tpl:..."), typing "@tod" + Enter inserts dynamic "@Today".
	edTpl := New(contracts.BlockEditorDeps{
		Now: func() time.Time { return fixed },
	})
	edTpl.SetDocument("tpl:demo", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{NewParagraphBlock("")},
	}))
	propsTpl := contracts.BlockEditorProps{NoteID: "tpl:demo"}
	ttTpl := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			edTpl.Render(c, propsTpl)
		})
	}, 960, 640, ui.TesterOptions{})
	edTpl.FocusStart()
	ttTpl.Frame()
	ttTpl.Type("Review @tod")
	ttTpl.Frame()
	if !edTpl.linkMenu.open || !ttTpl.HasText("@Today") || !ttTpl.HasText("Date when created") {
		t.Fatalf("expected @Today in template mention menu, open=%v texts=%v", edTpl.linkMenu.open, ttTpl.Texts())
	}
	edTpl.handleNoteLinkMenuKey(ui.KeyEnter, propsTpl)
	ttTpl.Frame()
	if got := edTpl.doc.Blocks[0].PlainText(); got != "Review @Today" {
		t.Fatalf("expected 'Review @Today' in template body, got %q", got)
	}

	// 2. In normal Note mode, typing "@tod" + Enter inserts resolved ISO date "2026-12-01".
	edNote := New(contracts.BlockEditorDeps{
		Now: func() time.Time { return fixed },
	})
	edNote.SetDocument("note:1", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{NewParagraphBlock("")},
	}))
	propsNote := contracts.BlockEditorProps{NoteID: "note:1"}
	ttNote := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			edNote.Render(c, propsNote)
		})
	}, 960, 640, ui.TesterOptions{})
	edNote.FocusStart()
	ttNote.Frame()
	ttNote.Type("Meeting @tod")
	ttNote.Frame()
	if !edNote.linkMenu.open || !ttNote.HasText("@Today") {
		t.Fatalf("expected @Today in normal note mention menu, open=%v texts=%v", edNote.linkMenu.open, ttNote.Texts())
	}
	edNote.handleNoteLinkMenuKey(ui.KeyEnter, propsNote)
	ttNote.Frame()
	if got := edNote.doc.Blocks[0].PlainText(); got != "Meeting 2026-12-01" {
		t.Fatalf("expected 'Meeting 2026-12-01' in normal note body, got %q", got)
	}
}

func TestStyleTemplateMentionSpans(t *testing.T) {
	theme.WithDark(false, func() {
		accent := design.ColorBrandAccent()
		accentSoft := design.ColorBrandAccentSoft()
		in := []ui.Span{
			{Text: "Plan @Today周报 for alice@today.com at @Now (@TimeZone)"},
			{Text: "@Today", Font: theme.MonoFamily()},
			{Text: "@Now", Background: theme.CodeChip()},
		}
		out := StyleTemplateMentionSpans(in)

		var pillTexts []string
		var codeUntouched int
		for _, sp := range out {
			if sp.Background == accentSoft && sp.Color == accent && sp.Radius == 4 {
				pillTexts = append(pillTexts, sp.Text)
			}
			if sp.Font == theme.MonoFamily() && sp.Text == "@Today" && sp.Background != accentSoft {
				codeUntouched++
			}
			if sp.Background == theme.CodeChip() && sp.Text == "@Now" && sp.Color != accent {
				codeUntouched++
			}
		}
		wantPills := []string{"@Today", "@Now"}
		if !reflect.DeepEqual(pillTexts, wantPills) {
			t.Fatalf("expected styled template pills %v, got %v (spans=%+v)", wantPills, pillTexts, out)
		}
		if codeUntouched != 2 {
			t.Fatalf("expected both inline code spans to remain untouched, got %d", codeUntouched)
		}
	})
}

func TestFindAndReplaceAlignmentWithInlineMathAndNoteLink(t *testing.T) {
	p := &BlockNode{
		ID:   "blk_find_align",
		Type: "paragraph",
		Inlines: []InlineNode{
			{Type: "text", Text: "See "},
			{Type: "inlineMath", Attrs: map[string]any{"latex": "x^2 + foo"}},
			{Type: "text", Text: " and "},
			{Type: "noteLink", Attrs: map[string]any{"targetId": "n_target_1", "label": "foo guide"}},
			{Type: "text", Text: " then foo!"},
		},
	}
	reg := newInlineRegistry()
	rtStr := InlinesToRichText(p.Inlines, reg).String()
	dispStr := InlinesDisplayPlainText(p.Inlines)
	if dispStr != rtStr {
		t.Fatalf("InlinesDisplayPlainText mismatch:\ngot:  %q\nwant: %q", dispStr, rtStr)
	}

	doc := &DocumentAST{Blocks: []*BlockNode{p}}
	matches, err := FindMatchesInDocument(doc, "foo", false, false)
	if err != nil {
		t.Fatalf("FindMatchesInDocument: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("expected 2 matches (inside noteLink and trailing text, skipping inlineMath latex), got %d: %+v", len(matches), matches)
	}
	rtRunes := []rune(rtStr)
	for i, m := range matches {
		if m.GlobalIndex != i {
			t.Fatalf("match %d GlobalIndex=%d, want %d", i, m.GlobalIndex, i)
		}
		if got := string(rtRunes[m.StartRune:m.EndRune]); got != "foo" {
			t.Fatalf("match %d rune range [%d,%d) on richtext = %q, want \"foo\"", i, m.StartRune, m.EndRune, got)
		}
	}

	// Regex "." must never emit matches containing U+FFFC.
	dotMatches, err := FindMatchesInDocument(doc, ".", false, true)
	if err != nil {
		t.Fatalf("FindMatchesInDocument regex: %v", err)
	}
	for i, m := range dotMatches {
		if strings.ContainsRune(m.Matched, '\uFFFC') {
			t.Fatalf("regex match %d unexpectedly contains U+FFFC: %+v", i, m)
		}
		if m.GlobalIndex != i {
			t.Fatalf("regex match %d GlobalIndex=%d, want %d (contiguous)", i, m.GlobalIndex, i)
		}
	}

	// ReplaceAllMatches must update noteLink label without losing targetId and leave inlineMath intact.
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_find_replace", EncodeDocument(doc))
	props := contracts.BlockEditorProps{NoteID: "n_find_replace"}
	ed.find.open = true
	ed.find.query = "foo"
	ed.find.replaceWith = "bar"
	ed.recomputeFindMatches()
	if replaced := ed.ReplaceAllMatches(props); replaced != 2 {
		t.Fatalf("expected ReplaceAllMatches=2, got %d", replaced)
	}
	live := ed.doc.Blocks[0]
	var foundMath, foundNoteLink bool
	for _, in := range live.Inlines {
		switch in.Type {
		case "inlineMath":
			foundMath = true
			if got := attrStr(in.Attrs, "latex"); got != "x^2 + foo" {
				t.Fatalf("expected inlineMath latex preserved, got %q", got)
			}
		case "noteLink":
			foundNoteLink = true
			if got := attrStr(in.Attrs, "targetId"); got != "n_target_1" {
				t.Fatalf("expected noteLink targetId preserved, got %q", got)
			}
			if got := attrStr(in.Attrs, "label"); got != "bar guide" {
				t.Fatalf("expected noteLink label updated to 'bar guide', got %q", got)
			}
		}
	}
	if !foundMath || !foundNoteLink {
		t.Fatalf("expected both inlineMath and noteLink preserved, math=%v noteLink=%v inlines=%+v", foundMath, foundNoteLink, live.Inlines)
	}
	if got := InlinesDisplayPlainText(live.Inlines); got != "See \uFFFC and bar guide then bar!" {
		t.Fatalf("unexpected display text after ReplaceAll: %q", got)
	}
}

func TestFindCodeBlockTextBackgroundsUTF8AndScroll(t *testing.T) {
	codeText := "// 你好世界\nfunc alpha() {}\n// 再见 alpha\n"
	cBlk := NewCodeBlock("go", codeText)
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_code_find", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{cBlk}}))
	props := contracts.BlockEditorProps{NoteID: "n_code_find", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 640, ui.TesterOptions{})

	ed.find.open = true
	ed.find.query = "alpha"
	ed.recomputeFindMatches()
	tt.Frame()

	liveCode := ed.doc.Blocks[0]
	st := ed.codeStates[liveCode.ID]
	if st == nil || st.edState == nil {
		t.Fatalf("expected codeBlockState after render")
	}
	bgs := st.edState.TextBackgrounds
	if len(bgs) != 2 {
		t.Fatalf("expected 2 TextBackgrounds on codeBlock, got %d", len(bgs))
	}
	cur := st.edState.Buffer.String()
	activeCol, _ := theme.BgColor("orange")
	normalCol, _ := theme.BgColor("light-yellow")
	for i, bg := range bgs {
		if bg.Start < 0 || bg.End > len(cur) || cur[bg.Start:bg.End] != "alpha" {
			t.Fatalf("bg[%d] byte range [%d,%d) sliced %q, want \"alpha\"", i, bg.Start, bg.End, cur[bg.Start:bg.End])
		}
	}
	if bgs[0].Color != activeCol || bgs[1].Color != normalCol {
		t.Fatalf("expected bg[0]=active orange and bg[1]=normal light-yellow, got %+v", bgs)
	}
	if st.lastFindScrolledMatch != 0 {
		t.Fatalf("expected lastFindScrolledMatch=0, got %d", st.lastFindScrolledMatch)
	}

	// Step to match 1 -> colors swap and lastFindScrolledMatch updates to 1.
	ed.FindNavigate(1, props)
	tt.Frame()
	if len(st.edState.TextBackgrounds) != 2 || st.edState.TextBackgrounds[0].Color != normalCol || st.edState.TextBackgrounds[1].Color != activeCol {
		t.Fatalf("expected active highlight to swap to match 1, got %+v", st.edState.TextBackgrounds)
	}
	if st.lastFindScrolledMatch != 1 {
		t.Fatalf("expected lastFindScrolledMatch=1, got %d", st.lastFindScrolledMatch)
	}

	// Closing find clears TextBackgrounds.
	ed.closeFindReplace()
	tt.Frame()
	if st.edState.TextBackgrounds != nil {
		t.Fatalf("expected TextBackgrounds cleared when find closes, got %+v", st.edState.TextBackgrounds)
	}
}

func TestMoveTableRowAndColumnHeaderPreservationAndColWidths(t *testing.T) {
	tbl := NewTableBlock(3, 3)
	vals := [][]string{
		{"H0", "H1", "H2"},
		{"R1C0", "R1C1", "R1C2"},
		{"R2C0", "R2C1", "R2C2"},
	}
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			tbl.Children[r].Children[c].Children = []*BlockNode{NewParagraphBlock(vals[r][c])}
		}
	}
	ToggleTableHeaderColumn(tbl) // Both Header Row & Header Column ON
	SetTableColumnWidths(tbl, []int{100, 180, 260})

	// 1. Move row 0 down to index 2: row 0 must remain tableHeader, old row 0 becomes data row (col 0 still header).
	if !MoveTableRow(tbl, 0, 2) {
		t.Fatalf("expected MoveTableRow(0, 2) to return true")
	}
	if got := tbl.Children[0].Children[1].PlainText(); got != "R1C1" {
		t.Fatalf("expected R1C1 promoted to row 0, got %q", got)
	}
	if got := tbl.Children[2].Children[1].PlainText(); got != "H1" {
		t.Fatalf("expected H1 moved to row 2, got %q", got)
	}
	if !TableHasHeaderRow(tbl) || !TableHasHeaderColumn(tbl) {
		t.Fatalf("expected HeaderRow & HeaderCol preserved after MoveTableRow")
	}
	for r, row := range tbl.Children {
		for c, cell := range row.Children {
			want := "tableCell"
			if r == 0 || c == 0 {
				want = "tableHeader"
			}
			if cell.Type != want {
				t.Fatalf("after MoveTableRow cell(%d,%d) type=%q, want %q", r, c, cell.Type, want)
			}
		}
	}
	if gotW := TableColumnWidths(tbl); !reflect.DeepEqual(gotW, []int{100, 180, 260}) {
		t.Fatalf("expected colWidths unchanged after MoveTableRow, got %v", gotW)
	}

	// 2. Move column 2 to index 0: column contents and colWidths must permute together, preserving header row/col.
	if !MoveTableColumn(tbl, 2, 0) {
		t.Fatalf("expected MoveTableColumn(2, 0) to return true")
	}
	if got := tbl.Children[0].Children[0].PlainText(); got != "R1C2" {
		t.Fatalf("expected R1C2 moved to col 0, got %q", got)
	}
	if got := tbl.Children[2].Children[0].PlainText(); got != "H2" {
		t.Fatalf("expected H2 moved to col 0, got %q", got)
	}
	if gotW := TableColumnWidths(tbl); !reflect.DeepEqual(gotW, []int{260, 100, 180}) {
		t.Fatalf("expected colWidths permuted to [260 100 180], got %v", gotW)
	}
	if !TableHasHeaderRow(tbl) || !TableHasHeaderColumn(tbl) {
		t.Fatalf("expected HeaderRow & HeaderCol preserved after MoveTableColumn")
	}
	for r, row := range tbl.Children {
		for c, cell := range row.Children {
			want := "tableCell"
			if r == 0 || c == 0 {
				want = "tableHeader"
			}
			if cell.Type != want {
				t.Fatalf("after MoveTableColumn cell(%d,%d) type=%q, want %q", r, c, cell.Type, want)
			}
		}
	}

	// 3. Axis menu Move actions in UI + Undo.
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_tbl_move", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tbl}}))
	props := contracts.BlockEditorProps{NoteID: "n_tbl_move", PaperWidth: contracts.WidthStandard}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 980, 680, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	liveTbl := ed.doc.Blocks[0]
	ed.focusTableCell(liveTbl, 0, 0, false)
	tt.Frame()
	tt.Frame()
	rh, ok := tt.Access("Row options")
	if !ok {
		t.Fatalf("missing Row options handle")
	}
	tt.ClickAt(rh.Bounds.X+rh.Bounds.W/2, rh.Bounds.Y+rh.Bounds.H/2)
	tt.Frame()
	if !tt.HasText("Move row up") || !tt.HasText("Move row down") {
		t.Fatalf("expected Move row up/down in row axis menu; texts=%v", tt.Texts())
	}
	if err := tt.Click("Move row down"); err != nil {
		t.Fatalf("click Move row down failed: %v", err)
	}
	tt.Frame()
	if got := ed.doc.Blocks[0].Children[1].Children[0].PlainText(); got != "R1C2" {
		t.Fatalf("expected Move row down to shift row 0 ('R1C2') to row 1, got %q", got)
	}

	// Open column menu on col 0 and click Move column right.
	ed.focusTableCell(ed.doc.Blocks[0], 0, 0, false)
	tt.Frame()
	tt.Frame()
	ch, ok := tt.Access("Column options")
	if !ok {
		t.Fatalf("missing Column options handle")
	}
	tt.ClickAt(ch.Bounds.X+ch.Bounds.W/2, ch.Bounds.Y+ch.Bounds.H/2)
	tt.Frame()
	if !tt.HasText("Move column left") || !tt.HasText("Move column right") {
		t.Fatalf("expected Move column left/right in col axis menu; texts=%v", tt.Texts())
	}
	if err := tt.Click("Move column right"); err != nil {
		t.Fatalf("click Move column right failed: %v", err)
	}
	tt.Frame()
	if gotW := TableColumnWidths(ed.doc.Blocks[0]); !reflect.DeepEqual(gotW, []int{100, 260, 180}) {
		t.Fatalf("expected Move column right to permute colWidths to [100 260 180], got %v", gotW)
	}

	// 4. Pointer drag-reorder (> 4pt threshold) on row handle drags row 0 past row 2 without opening menu.
	ed.focusTableCell(ed.doc.Blocks[0], 0, 0, false)
	tt.Frame()
	tt.Frame()
	beforeRow0 := ed.doc.Blocks[0].Children[0].Children[0].PlainText()
	rhDrag, ok := tt.Access("Row options")
	if !ok {
		t.Fatalf("missing Row options handle for drag test")
	}
	startX := rhDrag.Bounds.X + rhDrag.Bounds.W/2
	startY := rhDrag.Bounds.Y + rhDrag.Bounds.H/2
	tt.Press(startX, startY)
	tt.Move(startX, startY+140)
	tt.Frame()
	if !ed.tableDrag.dragging || ed.tableMenuID != "" {
		t.Fatalf("expected active row drag with menu closed, dragging=%v menuID=%q", ed.tableDrag.dragging, ed.tableMenuID)
	}
	tt.Release(startX, startY+140)
	tt.Frame()
	if ed.tableMenuID != "" {
		t.Fatalf("expected drag release NOT to open row menu, got menuID=%q", ed.tableMenuID)
	}
	if got := ed.doc.Blocks[0].Children[2].Children[0].PlainText(); got != beforeRow0 {
		t.Fatalf("expected dragged row 0 (%q) to land at row 2, got %q", beforeRow0, got)
	}
}

func TestPopoverKeyboardScrollIntoViewState(t *testing.T) {
	notes := make([]contracts.LinkableNote, 0, 20)
	for i := 0; i < 20; i++ {
		notes = append(notes, contracts.LinkableNote{
			ID:    "n_" + itoa(i),
			Title: "Note Item " + itoa(i),
		})
	}
	cols := make([]contracts.CollectionSummary, 0, 15)
	for i := 0; i < 15; i++ {
		cols = append(cols, contracts.CollectionSummary{
			ID:   "c_" + itoa(i),
			Name: "Collection " + itoa(i),
		})
	}

	pBlk := NewParagraphBlock("hello world")
	cBlk := NewCodeBlock("go", "fmt.Println(1)")
	ed := New(contracts.BlockEditorDeps{
		ListLinkableNotes: func() []contracts.LinkableNote { return notes },
		ListCollections:   func() []contracts.CollectionSummary { return cols },
	})
	ed.SetDocument("n_scroll_menus", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{pBlk, cBlk}}))
	props := contracts.BlockEditorProps{NoteID: "n_scroll_menus", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 640, ui.TesterOptions{})
	tt.Frame()

	liveP := ed.doc.Blocks[0]
	liveC := ed.doc.Blocks[1]

	// 1. Slash menu: KeyDown sets scrollToSelected=true, render consumes & resets to false.
	ed.slashMenu = slashMenuState{open: true, blockID: liveP.ID}
	ed.handleSlashMenuKey(ui.KeyDown, props)
	if !ed.slashMenu.scrollToSelected {
		t.Fatalf("expected slashMenu.scrollToSelected=true after KeyDown")
	}
	tt.Frame()
	if ed.slashMenu.scrollToSelected {
		t.Fatalf("expected slashMenu.scrollToSelected reset to false after render")
	}
	ed.slashMenu.open = false

	// 2. NoteLink menu: KeyDown sets scrollToSelected=true, render consumes & resets to false.
	ed.linkMenu = noteLinkMenuState{open: true, blockID: liveP.ID, trigger: TriggerWikilink}
	ed.handleNoteLinkMenuKey(ui.KeyDown, props)
	if !ed.linkMenu.scrollToSelected {
		t.Fatalf("expected linkMenu.scrollToSelected=true after KeyDown")
	}
	tt.Frame()
	if ed.linkMenu.scrollToSelected {
		t.Fatalf("expected linkMenu.scrollToSelected reset to false after render")
	}
	ed.linkMenu.open = false

	// 3. Collection picker: KeyDown sets scrollToSelected=true, next render resets to false.
	ed.collectionPicker = collectionPickerState{
		open:        true,
		blockID:     liveP.ID,
		anchorRect:  ui.Rect{X: 100, Y: 100, W: 40, H: 24},
		focusSearch: true,
	}
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.collectionPicker.selectedIdx != 1 {
		t.Fatalf("expected collectionPicker.selectedIdx=1 after KeyDown, got %d", ed.collectionPicker.selectedIdx)
	}
	if ed.collectionPicker.scrollToSelected {
		t.Fatalf("expected collectionPicker.scrollToSelected consumed and reset to false after render")
	}
	ed.collectionPicker = collectionPickerState{}

	// 4. Code language popover: KeyDown sets codeLangScrollToSel=true and render resets it to false.
	ed.codeLangMenuID = liveC.ID
	ed.codeLangFocusSearch = true
	ed.codeLangAnchorRect = ui.Rect{X: 120, Y: 220, W: 100, H: 24}
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.codeLangSelectedIdx != 1 {
		t.Fatalf("expected codeLangSelectedIdx=1 after KeyDown, got %d", ed.codeLangSelectedIdx)
	}
	if ed.codeLangScrollToSel {
		t.Fatalf("expected codeLangScrollToSel consumed and reset to false after render")
	}
	ed.codeLangMenuID = ""

	// 5. Toolbar link popover: KeyDown highlights note & consumes linkScrollToSelected.
	st := ed.getOrSyncRichState(liveP)
	st.doc.SetSelection(0, 5)
	ed.focusedBlockID = liveP.ID
	ed.toolbarDropdown = tbDropLink
	ed.linkInputBlock = liveP.ID
	ed.linkInputFocus = true
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !ed.linkNoteNavigated || ed.linkSelectedIdx != 0 {
		t.Fatalf("expected link popover KeyDown to select note 0, nav=%v idx=%d", ed.linkNoteNavigated, ed.linkSelectedIdx)
	}
	if ed.linkScrollToSelected {
		t.Fatalf("expected linkScrollToSelected consumed and reset to false after render")
	}
}

func TestFloatingTocHoverRevealAndDismiss(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("Intro paragraph"),
			NewHeadingBlock(1, "一级大纲标题"),
			NewToggleHeadingBlock(2, "可折叠二级章节", false),
			NewHeadingBlock(2, "第三节总结"),
		},
	}
	ed.SetDocument("n_toc_hover", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_toc_hover",
		ShowTOC:    true,
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1120, 760, ui.TesterOptions{Dark: false})
	tt.Frame()

	// 1. At rest, Outline card is closed (trigger exists, headings are not duplicated in TOC card yet).
	tocNode, ok := tt.Access("Outline")
	if !ok {
		t.Fatalf("expected Outline trigger in accessibility tree")
	}
	if ed.tocHoverSticky || ed.tocOpen {
		t.Fatalf("expected Outline closed at rest, sticky=%v open=%v", ed.tocHoverSticky, ed.tocOpen)
	}

	// 2. Moving pointer onto Outline trigger opens TOC card immediately WITHOUT clicking!
	tt.Move(tocNode.Bounds.X+tocNode.Bounds.W/2, tocNode.Bounds.Y+tocNode.Bounds.H/2)
	tt.Frame()
	if !ed.tocHoverSticky {
		t.Fatalf("expected hovering Outline trigger to reveal TOC immediately without click")
	}
	if ed.tocOpen {
		t.Fatalf("expected hover reveal not to set click-pin tocOpen")
	}
	if !tt.HasText("一级大纲标题") || !tt.HasText("可折叠二级章节") {
		t.Fatalf("expected TOC headings visible on hover; texts=%v", tt.Texts())
	}

	// 3. Moving across the 6pt gap and diagonally into the TOC card keeps it open!
	tt.Move(tocNode.Bounds.X+tocNode.Bounds.W+3, tocNode.Bounds.Y+tocNode.Bounds.H+16)
	tt.Frame()
	if !ed.tocHoverSticky {
		t.Fatalf("expected TOC card to remain open while moving across gap/diagonally into card")
	}
	tt.Move(tocNode.Bounds.X+tocNode.Bounds.W+60, tocNode.Bounds.Y+72)
	tt.Frame()
	if !ed.tocHoverSticky {
		t.Fatalf("expected TOC card to remain open while pointer is over TOC items")
	}

	// 4. Moving pointer away into document body closes the hover TOC immediately without clicking.
	tt.Move(600, 360)
	tt.Frame()
	if ed.tocHoverSticky || ed.tocOpen {
		t.Fatalf("expected moving pointer away from TOC to close it, sticky=%v open=%v", ed.tocHoverSticky, ed.tocOpen)
	}

	// 5. Re-hovering trigger opens it again, and clicking a collapsed Toggle H2 expands it and closes TOC!
	tt.Move(tocNode.Bounds.X+tocNode.Bounds.W/2, tocNode.Bounds.Y+tocNode.Bounds.H/2)
	tt.Frame()
	if !ed.tocHoverSticky {
		t.Fatalf("expected re-hovering Outline trigger to re-open TOC")
	}
	if err := tt.Click("可折叠二级章节"); err != nil {
		t.Fatalf("click TOC heading failed: %v", err)
	}
	tt.Frame()
	if !ed.doc.Blocks[2].IsToggleOpen() {
		t.Fatalf("expected clicking collapsed Toggle H2 in hover TOC to auto-expand it")
	}
	if ed.tocHoverSticky || ed.tocOpen {
		t.Fatalf("expected TOC to close cleanly after clicking heading, sticky=%v open=%v", ed.tocHoverSticky, ed.tocOpen)
	}

	// 6. Pressing Esc while hovered dismisses TOC and suppresses immediate re-open until pointer leaves trigger.
	tt.Move(tocNode.Bounds.X+tocNode.Bounds.W/2, tocNode.Bounds.Y+tocNode.Bounds.H/2)
	tt.Frame()
	if !ed.tocHoverSticky {
		t.Fatalf("expected TOC open on hover before Esc")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.tocHoverSticky || ed.tocOpen {
		t.Fatalf("expected Esc to dismiss hover TOC, sticky=%v open=%v", ed.tocHoverSticky, ed.tocOpen)
	}
	// Another frame with pointer still on trigger stays closed until pointer leaves.
	tt.Frame()
	if ed.tocHoverSticky {
		t.Fatalf("expected TOC to stay dismissed after Esc until pointer leaves trigger")
	}
	// Leaving and re-entering trigger opens it again.
	tt.Move(600, 360)
	tt.Frame()
	tt.Move(tocNode.Bounds.X+tocNode.Bounds.W/2, tocNode.Bounds.Y+tocNode.Bounds.H/2)
	tt.Frame()
	if !ed.tocHoverSticky {
		t.Fatalf("expected TOC to re-open on hover after pointer left and re-entered trigger")
	}
}
