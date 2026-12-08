package tiptap_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Lynrando/Mote/internal/tiptap"
)

func TestMarkdownToDocAndRoundTrip(t *testing.T) {
	md := strings.Join([]string{
		"# 标题一",
		"## 标题二",
		"### 标题三",
		"",
		"普通段落含 **加粗** 和 `code` 与 [链接](https://example.com)。",
		"",
		"- 列表项 A",
		"- 列表项 B",
		"",
		"1. 第一步",
		"2. 第二步",
		"",
		"- [ ] 待办未完成",
		"- [x] 待办已完成",
		"",
		"> 一段引用文字",
		"",
		"```ts",
		"const x: number = 42;",
		"```",
		"",
		"---",
	}, "\n")

	doc := tiptap.MarkdownToDoc(md)
	if doc["type"] != "doc" {
		t.Fatalf("expected root type doc, got %v", doc["type"])
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Verify code language alias normalization: ts -> typescript
	if !strings.Contains(string(raw), `"language":"typescript"`) {
		t.Fatalf("expected ts alias normalized to typescript, got: %s", string(raw))
	}

	plain, excerpt, cover, blobs := tiptap.ExtractProjection(raw)
	if !strings.Contains(plain, "标题一") || !strings.Contains(plain, "const x: number = 42;") {
		t.Fatalf("unexpected plainText: %q", plain)
	}
	if excerpt == "" || len([]rune(excerpt)) > 200 {
		t.Fatalf("unexpected excerpt: %q", excerpt)
	}
	if cover != "" || len(blobs) != 0 {
		t.Fatalf("expected no blobs, got cover=%q blobs=%v", cover, blobs)
	}

	rendered := tiptap.DocToMarkdown(raw)
	for _, needle := range []string{
		"# 标题一",
		"## 标题二",
		"### 标题三",
		"**加粗**",
		"`code`",
		"[链接](https://example.com)",
		"- 列表项 A",
		"1. 第一步",
		"- [ ] 待办未完成",
		"- [x] 待办已完成",
		"> 一段引用文字",
		"```typescript\nconst x: number = 42;\n```",
		"---",
	} {
		if !strings.Contains(rendered, needle) {
			t.Errorf("expected rendered markdown to contain %q, got:\n%s", needle, rendered)
		}
	}
}

func TestAppendBlocks(t *testing.T) {
	// Appending onto empty doc replaces the empty placeholder paragraph cleanly.
	doc1, err := tiptap.AppendBlocks(tiptap.EmptyDocBytes(), "第一段内容")
	if err != nil {
		t.Fatalf("AppendBlocks empty: %v", err)
	}
	doc2, err := tiptap.AppendBlocks(doc1, "- [ ] 跟进任务\n\n```py\nprint('hi')\n```")
	if err != nil {
		t.Fatalf("AppendBlocks existing: %v", err)
	}
	if !strings.Contains(string(doc2), `"language":"python"`) {
		t.Fatalf("expected py normalized to python, got: %s", string(doc2))
	}
	md := tiptap.DocToMarkdown(doc2)
	if !strings.Contains(md, "第一段内容") || !strings.Contains(md, "- [ ] 跟进任务") || !strings.Contains(md, "```python") {
		t.Fatalf("unexpected appended markdown:\n%s", md)
	}
}

func TestExtractProjectionBlobsAndMediaMarkdown(t *testing.T) {
	shaImg := strings.Repeat("a", 64)
	shaAtt := strings.Repeat("b", 64)
	docJSON := []byte(`{
		"type": "doc",
		"content": [
			{"type":"paragraph","content":[{"type":"text","text":"包含图片的笔记"}]},
			{"type":"moteImage","attrs":{"sha256":"` + shaImg + `","caption":"架构图"}},
			{"type":"moteAttachment","attrs":{"sha256":"` + shaAtt + `","filename":"spec.pdf"}},
			{"type":"callout","attrs":{"variant":"tip","emoji":"💡"},"content":[{"type":"paragraph","content":[{"type":"text","text":"提示正文"}]}]}
		]
	}`)

	plain, _, cover, blobs := tiptap.ExtractProjection(docJSON)
	if cover != shaImg {
		t.Fatalf("expected cover=%s, got %s", shaImg, cover)
	}
	if len(blobs) != 2 || blobs[0] != shaImg || blobs[1] != shaAtt {
		t.Fatalf("unexpected blobs: %v", blobs)
	}
	if !strings.Contains(plain, "架构图") || !strings.Contains(plain, "spec.pdf") || !strings.Contains(plain, "提示正文") {
		t.Fatalf("unexpected plainText: %q", plain)
	}

	md := tiptap.DocToMarkdownWithAssets(docJSON, func(sha string) string { return "../assets/" + sha + ".bin" })
	if !strings.Contains(md, "![架构图](../assets/"+shaImg+".bin)") {
		t.Fatalf("expected rewritten image link, got:\n%s", md)
	}
	if !strings.Contains(md, "[spec.pdf](../assets/"+shaAtt+".bin)") {
		t.Fatalf("expected rewritten attachment link, got:\n%s", md)
	}
	if !strings.Contains(md, "> [!TIP] 💡") {
		t.Fatalf("expected callout GFM alert, got:\n%s", md)
	}
}

func TestNormalizeDocJSONAcceptsObjectOrString(t *testing.T) {
	obj, err := tiptap.NormalizeDocJSON([]byte(`{"type":"doc","content":[{"type":"paragraph"}]}`))
	if err != nil || !strings.Contains(string(obj), `"doc"`) {
		t.Fatalf("object normalize failed: %v %s", err, obj)
	}
	str, err := tiptap.NormalizeDocJSON([]byte(`"{\"type\":\"doc\",\"content\":[{\"type\":\"paragraph\"}]}"`))
	if err != nil || !strings.Contains(string(str), `"doc"`) {
		t.Fatalf("string normalize failed: %v %s", err, str)
	}
	if _, err := tiptap.NormalizeDocJSON([]byte(`{"type":"paragraph"}`)); err == nil {
		t.Fatal("expected error for non-doc root type")
	}
}

func TestExtractProjectionExcerptPreservesParagraphNewlines(t *testing.T) {
	docJSON := []byte(`{
		"type": "doc",
		"content": [
			{"type":"paragraph","content":[{"type":"text","text":"  这是一行   无标题的\t随手记录  "}]},
			{"type":"paragraph"},
			{"type":"paragraph","content":[{"type":"text","text":"第二行\t\t补充说明   正文预览"}]},
			{"type":"paragraph","content":[{"type":"text","text":"第三行细节"}]}
		]
	}`)

	_, excerpt, _, _ := tiptap.ExtractProjection(docJSON)
	want := "这是一行 无标题的 随手记录\n第二行 补充说明 正文预览\n第三行细节"
	if excerpt != want {
		t.Fatalf("excerpt mismatch:\ngot:  %q\nwant: %q", excerpt, want)
	}

	// Verify rune-safe 200-char truncation while preserving line breaks.
	longLine1 := strings.Repeat("中", 120)
	longLine2 := strings.Repeat("文", 120)
	longDoc := tiptap.MarkdownToDocBytes(longLine1 + "\n\n" + longLine2)
	_, longExcerpt, _, _ := tiptap.ExtractProjection(longDoc)
	if len([]rune(longExcerpt)) != 200 {
		t.Fatalf("expected excerpt truncated to 200 runes, got %d", len([]rune(longExcerpt)))
	}
	if !strings.Contains(longExcerpt, "\n") {
		t.Fatalf("expected newline preserved inside truncated excerpt: %q", longExcerpt)
	}
}

func TestH4ToggleHeadingBlockMathInlineMathTextStyleAndMermaid(t *testing.T) {
	md := strings.Join([]string{
		"#### 四级标题",
		"##### 五级标题归并到四级",
		"",
		">## 议程与讨论",
		"  - 议题一",
		"  - [ ] 待办事项",
		"",
		">#### 折叠四级标题",
		"",
		"行内公式 $E = mc^2$ 与 $\\alpha + \\beta$，价格是 $100 到 $200，区间 $100-$200，纯数字 $100$ 不误判。",
		"",
		"$$",
		"\\sum_{i=1}^{n} x_i = S",
		"$$",
		"",
		"$$a^2 + b^2 = c^2$$",
		"",
		"```mermaid",
		"flowchart LR",
		"  A --> B",
		"```",
		"",
		"```mmd",
		"sequenceDiagram",
		"  A->>B: hi",
		"```",
	}, "\n")

	doc := tiptap.MarkdownToDoc(md)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	rawStr := string(raw)

	// 1. H4 level=4
	if !strings.Contains(rawStr, `"level":4`) {
		t.Fatalf("expected level 4 heading in JSON: %s", rawStr)
	}
	if strings.Contains(rawStr, `"level":5`) {
		t.Fatalf("expected H5 clamped to H4, got: %s", rawStr)
	}

	// 2. Toggle heading nodes & schema alignment
	for _, needle := range []string{
		`"type":"toggleHeading"`,
		`"type":"toggleHeadingSummary"`,
		`"type":"toggleHeadingContent"`,
		`"level":2`,
		`"open":true`,
	} {
		if !strings.Contains(rawStr, needle) {
			t.Fatalf("expected %s in toggleHeading JSON: %s", needle, rawStr)
		}
	}

	// 3. Inline math & block math, while currency stays plain text
	if !strings.Contains(rawStr, `"type":"inlineMath","attrs":{"latex":"E = mc^2"}`) &&
		!strings.Contains(rawStr, `"attrs":{"latex":"E = mc^2"},"type":"inlineMath"`) {
		t.Fatalf("expected inlineMath E = mc^2, got: %s", rawStr)
	}
	if strings.Contains(rawStr, `"latex":"100"`) || strings.Contains(rawStr, `"latex":"100-"`) {
		t.Fatalf("currency must not be parsed as inlineMath: %s", rawStr)
	}
	if !strings.Contains(rawStr, `"type":"blockMath"`) {
		t.Fatalf("expected blockMath node, got: %s", rawStr)
	}

	// 4. Mermaid & mmd normalized to mermaid
	if strings.Count(rawStr, `"language":"mermaid"`) != 2 {
		t.Fatalf("expected both mermaid and mmd normalized to mermaid, got: %s", rawStr)
	}

	// 5. ExtractProjection captures summary, nested content, inlineMath & blockMath
	plain, excerpt, _, _ := tiptap.ExtractProjection(raw)
	for _, want := range []string{
		"四级标题",
		"议程与讨论",
		"议题一",
		"待办事项",
		"折叠四级标题",
		"E = mc^2",
		`\sum_{i=1}^{n} x_i = S`,
		"a^2 + b^2 = c^2",
		"$100",
		"flowchart LR",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("expected plainText to contain %q, got:\n%s", want, plain)
		}
	}
	if excerpt == "" {
		t.Fatal("expected non-empty excerpt")
	}

	// 6. DocToMarkdown outputs clean Markdown without losing content
	rendered := tiptap.DocToMarkdown(raw)
	for _, want := range []string{
		"#### 四级标题",
		"<details><summary>议程与讨论</summary>",
		"- 议题一",
		"- [ ] 待办事项",
		"</details>",
		"$E = mc^2$",
		"$$\n\\sum_{i=1}^{n} x_i = S\n$$",
		"$$\na^2 + b^2 = c^2\n$$",
		"```mermaid\nflowchart LR\n  A --> B\n```",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("expected rendered markdown to contain %q, got:\n%s", want, rendered)
		}
	}
}

func TestToggleBlockNestedBlobsAndTextStyleMark(t *testing.T) {
	sha := strings.Repeat("c", 64)
	docJSON := []byte(`{
		"type": "doc",
		"content": [
			{
				"type": "paragraph",
				"content": [
					{
						"type": "text",
						"text": "彩色加粗文本",
						"marks": [
							{"type": "textStyle", "attrs": {"color": "#e11d48"}},
							{"type": "bold"}
						]
					},
					{"type": "text", "text": " 和 "},
					{"type": "inlineMath", "attrs": {"latex": "x_1 + x_2"}}
				]
			},
			{
				"type": "toggleBlock",
				"attrs": {"open": false},
				"content": [
					{
						"type": "toggleHeadingSummary",
						"content": [{"type": "text", "text": "普通折叠块标题"}]
					},
					{
						"type": "toggleHeadingContent",
						"content": [
							{"type": "paragraph", "content": [{"type": "text", "text": "折叠内部段落"}]},
							{"type": "moteImage", "attrs": {"sha256": "` + sha + `", "caption": "内部插图"}}
						]
					}
				]
			}
		]
	}`)

	plain, _, cover, blobs := tiptap.ExtractProjection(docJSON)
	for _, want := range []string{"彩色加粗文本", "x_1 + x_2", "普通折叠块标题", "折叠内部段落", "内部插图"} {
		if !strings.Contains(plain, want) {
			t.Errorf("expected plainText to contain %q, got:\n%s", want, plain)
		}
	}
	if cover != sha || len(blobs) != 1 || blobs[0] != sha {
		t.Fatalf("expected blob extracted inside toggleBlock, got cover=%q blobs=%v", cover, blobs)
	}

	md := tiptap.DocToMarkdown(docJSON)
	for _, want := range []string{
		"**彩色加粗文本** 和 $x_1 + x_2$",
		"<details><summary>普通折叠块标题</summary>",
		"折叠内部段落",
		"![内部插图](assets/" + sha + ")",
		"</details>",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("expected markdown to contain %q, got:\n%s", want, md)
		}
	}
}

func TestNoteLinksMarkdownProjectionExtractAndResolve(t *testing.T) {
	longPrefix := strings.Repeat("前文背景描述", 25) // 150 runes
	md := strings.Join([]string{
		"参考 [[设计文档]] 与 [[Work/Backend/架构方案#存储层]] 以及 [[会议纪要|今日例会]]。",
		"行内代码 `[[CodeLink]]` 与多反引号 ``[[DoubleCode]]`` 和公式 $x + [[MathLink]]$ 不应解析，[外链](https://example.com) 保持原样，空 [[]] 忽略。",
		"",
		"```go",
		"// [[FencedCodeLink]]",
		"```",
		"",
		"$$",
		"[[BlockMathLink]]",
		"$$",
		"",
		longPrefix + " 重点引用 [[目标笔记#小节一]] 继续补充尾部信息。",
	}, "\n")

	doc := tiptap.MarkdownToDoc(md)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// 1. ExtractNoteLinks must find exactly the 4 real wikilinks (never code/math/empty).
	links := tiptap.ExtractNoteLinks(raw)
	if len(links) != 4 {
		t.Fatalf("expected 4 noteLinks, got %d: %+v", len(links), links)
	}
	if links[0].Label != "设计文档" || links[0].RawTarget != "设计文档" || links[0].Heading != "" {
		t.Fatalf("unexpected link[0]: %+v", links[0])
	}
	if links[1].Label != "Work/Backend/架构方案" || links[1].RawTarget != "Work/Backend/架构方案" || links[1].Heading != "存储层" {
		t.Fatalf("unexpected link[1]: %+v", links[1])
	}
	if links[2].Label != "今日例会" || links[2].RawTarget != "会议纪要" || links[2].Heading != "" {
		t.Fatalf("unexpected link[2]: %+v", links[2])
	}
	if links[3].Label != "目标笔记" || links[3].Heading != "小节一" {
		t.Fatalf("unexpected link[3]: %+v", links[3])
	}
	if l := len([]rune(links[3].Context)); l == 0 || l > 160 {
		t.Fatalf("expected context length in (0, 160], got %d: %q", l, links[3].Context)
	}
	if !strings.Contains(links[3].Context, "目标笔记") {
		t.Fatalf("expected long paragraph context window to contain link label, got %q", links[3].Context)
	}

	// 2. ExtractProjection includes noteLink labels in plain_text and excerpt.
	plain, excerpt, _, _ := tiptap.ExtractProjection(raw)
	for _, want := range []string{"设计文档", "Work/Backend/架构方案", "今日例会", "目标笔记"} {
		if !strings.Contains(plain, want) {
			t.Errorf("expected plain_text to contain %q, got:\n%s", want, plain)
		}
	}
	if !strings.Contains(excerpt, "设计文档") || !strings.Contains(excerpt, "今日例会") {
		t.Fatalf("expected excerpt to contain noteLink labels, got %q", excerpt)
	}

	// 3. DocToMarkdown outputs [[label]] and [[label#heading]].
	rendered := tiptap.DocToMarkdown(raw)
	for _, want := range []string{
		"[[设计文档]]",
		"[[Work/Backend/架构方案#存储层]]",
		"[[今日例会]]",
		"[[目标笔记#小节一]]",
		"`[[CodeLink]]`",
		"[外链](https://example.com)",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("expected rendered markdown to contain %q, got:\n%s", want, rendered)
		}
	}

	// 4. ResolveNoteLinks backfills targetId losslessly while preserving other nodes.
	resolvedJSON, resolvedLinks, changed, err := tiptap.ResolveNoteLinks(raw, func(l tiptap.ExtractedNoteLink) (string, bool) {
		if l.RawTarget == "会议纪要" {
			return "0195a3bc-0000-7000-8000-000000000099", true
		}
		return "", false
	})
	if err != nil {
		t.Fatalf("ResolveNoteLinks: %v", err)
	}
	if !changed {
		t.Fatal("expected changed=true after backfilling targetId")
	}
	if resolvedLinks[2].TargetID != "0195a3bc-0000-7000-8000-000000000099" {
		t.Fatalf("expected resolved targetId on link[2], got %+v", resolvedLinks[2])
	}
	if !strings.Contains(string(resolvedJSON), `"targetId":"0195a3bc-0000-7000-8000-000000000099"`) {
		t.Fatalf("expected backfilled targetId in JSON: %s", string(resolvedJSON))
	}
	if !strings.Contains(string(resolvedJSON), `"type":"blockMath"`) || !strings.Contains(string(resolvedJSON), `"type":"codeBlock"`) {
		t.Fatalf("expected sibling nodes preserved after ResolveNoteLinks: %s", string(resolvedJSON))
	}
}

func TestMultiColumnProjectionMarkdownLinksAndTemplateVars(t *testing.T) {
	shaImg := strings.Repeat("c", 64)
	docJSON := []byte(`{
		"type": "doc",
		"content": [
			{
				"type": "heading",
				"attrs": {"level": 1},
				"content": [{"type": "text", "text": "多栏文档 {{date}}"}]
			},
			{
				"type": "columnList",
				"attrs": {"columns": 2},
				"content": [
					{
						"type": "column",
						"attrs": {"width": 50},
						"content": [
							{"type": "heading", "attrs": {"level": 2}, "content": [{"type": "text", "text": "左栏标题"}]},
							{"type": "paragraph", "content": [
								{"type": "text", "text": "今日 {{weekday}} 参考 "},
								{"type": "noteLink", "attrs": {"targetId": null, "label": "架构设计", "rawTarget": "Work/架构设计", "heading": "核心"}}
							]}
						]
					},
					{
						"type": "column",
						"attrs": {"width": 50},
						"content": [
							{"type": "moteImage", "attrs": {"sha256": "` + shaImg + `", "caption": "右栏插图 {{time}}"}},
							{"type": "paragraph", "content": [{"type": "text", "text": "右栏正文 {{datetime}}"}]}
						]
					}
				]
			}
		]
	}`)

	// 1. ApplyTemplateVariables traverses columnList/column, headings, paragraphs, captions.
	fixed := time.Date(2026, 5, 14, 9, 30, 0, 0, time.UTC) // Thursday -> 周四
	expanded, err := tiptap.ApplyTemplateVariables(docJSON, fixed)
	if err != nil {
		t.Fatalf("ApplyTemplateVariables: %v", err)
	}
	if !strings.Contains(string(expanded), "多栏文档 2026-05-14") ||
		!strings.Contains(string(expanded), "今日 周四 参考") ||
		!strings.Contains(string(expanded), "右栏插图 09:30") ||
		!strings.Contains(string(expanded), "右栏正文 2026-05-14 09:30") {
		t.Fatalf("template variables not expanded inside columns: %s", string(expanded))
	}
	if !strings.Contains(string(expanded), `"columns":2`) || !strings.Contains(string(expanded), `"width":50`) {
		t.Fatalf("columnList/column attrs not preserved: %s", string(expanded))
	}

	// 2. ExtractProjection extracts text, cover & blob hashes inside columns.
	plain, excerpt, cover, blobs := tiptap.ExtractProjection(expanded)
	if !strings.Contains(plain, "左栏标题") || !strings.Contains(plain, "架构设计") || !strings.Contains(plain, "右栏正文 2026-05-14 09:30") {
		t.Fatalf("unexpected plainText: %q", plain)
	}
	if excerpt == "" || cover != shaImg || len(blobs) != 1 || blobs[0] != shaImg {
		t.Fatalf("unexpected projection: excerpt=%q cover=%q blobs=%v", excerpt, cover, blobs)
	}

	// 3. ExtractNoteLinks & ResolveNoteLinks penetrate columnList/column losslessly.
	links := tiptap.ExtractNoteLinks(expanded)
	if len(links) != 1 || links[0].RawTarget != "Work/架构设计" || links[0].Heading != "核心" {
		t.Fatalf("unexpected extracted links: %+v", links)
	}
	resolved, resLinks, changed, err := tiptap.ResolveNoteLinks(expanded, func(l tiptap.ExtractedNoteLink) (string, bool) {
		return "target-col-1", true
	})
	if err != nil || !changed || len(resLinks) != 1 || resLinks[0].TargetID != "target-col-1" {
		t.Fatalf("ResolveNoteLinks in columnList failed: changed=%v links=%+v err=%v", changed, resLinks, err)
	}
	if !strings.Contains(string(resolved), `"type":"columnList"`) || !strings.Contains(string(resolved), `"targetId":"target-col-1"`) {
		t.Fatalf("expected columnList preserved and targetId backfilled: %s", string(resolved))
	}

	// 4. DocToMarkdown renders all columns cleanly.
	md := tiptap.DocToMarkdown(resolved)
	for _, want := range []string{
		"# 多栏文档 2026-05-14",
		"## 左栏标题",
		"[[架构设计#核心]]",
		"![右栏插图 09:30](assets/" + shaImg + ")",
		"右栏正文 2026-05-14 09:30",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("expected DocToMarkdown to contain %q, got:\n%s", want, md)
		}
	}
}

func TestExtractHeadingsDocumentOrder(t *testing.T) {
	docJSON := []byte(`{
		"type": "doc",
		"content": [
			{"type": "heading", "attrs": {"level": 1}, "content": [{"type": "text", "text": "总览"}]},
			{"type": "heading", "attrs": {"level": 2}, "content": [{"type": "text", "text": "   "}]},
			{
				"type": "toggleHeading",
				"attrs": {"level": 2, "open": false},
				"content": [
					{"type": "toggleHeadingSummary", "content": [{"type": "text", "text": "索引策略"}]},
					{"type": "toggleHeadingContent", "content": [
						{"type": "heading", "attrs": {"level": 3}, "content": [{"type": "text", "text": "二级索引"}]}
					]}
				]
			},
			{
				"type": "toggleBlock",
				"attrs": {"open": true},
				"content": [
					{"type": "toggleHeadingSummary", "content": [{"type": "text", "text": "普通折叠块不是标题"}]},
					{"type": "toggleHeadingContent", "content": [{"type": "paragraph"}]}
				]
			},
			{
				"type": "columnList",
				"attrs": {"columns": 2},
				"content": [
					{"type": "column", "attrs": {"width": 50}, "content": [
						{"type": "heading", "attrs": {"level": 4}, "content": [{"type": "text", "text": "左栏细节"}]}
					]},
					{"type": "column", "attrs": {"width": 50}, "content": [
						{"type": "toggleHeading", "attrs": {"level": 3, "open": true}, "content": [
							{"type": "toggleHeadingSummary", "content": [{"type": "text", "text": "右栏折叠"}]},
							{"type": "toggleHeadingContent", "content": [{"type": "paragraph"}]}
						]}
					]}
				]
			}
		]
	}`)

	got := tiptap.ExtractHeadings(docJSON)
	want := []tiptap.HeadingItem{
		{Text: "总览", Level: 1, Kind: "heading"},
		{Text: "索引策略", Level: 2, Kind: "toggleHeading"},
		{Text: "二级索引", Level: 3, Kind: "heading"},
		{Text: "左栏细节", Level: 4, Kind: "heading"},
		{Text: "右栏折叠", Level: 3, Kind: "toggleHeading"},
	}
	if len(got) != len(want) {
		t.Fatalf("ExtractHeadings count = %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("heading[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	empty := tiptap.ExtractHeadings(tiptap.EmptyDocBytes())
	if empty == nil || len(empty) != 0 {
		t.Fatalf("expected empty non-nil slice, got %#v", empty)
	}
}

func TestMarkdownToDocWithImages(t *testing.T) {
	sha1 := strings.Repeat("1", 64)
	sha2 := strings.Repeat("2", 64)
	w := 800
	h := 600
	md := "前文 ![架构图](assets/arch.png) 后文\n\n![[photo.webp|240]]\n\n代码中的 `![ignore](assets/arch.png)` 不替换"

	raw := tiptap.MarkdownToDocBytesWithImages(md, func(target, alt string) *tiptap.ImageNodeAttrs {
		switch target {
		case "assets/arch.png":
			return &tiptap.ImageNodeAttrs{SHA256: sha1, Caption: alt, Width: &w, Height: &h}
		case "photo.webp":
			return &tiptap.ImageNodeAttrs{SHA256: sha2, Caption: ""}
		default:
			return nil
		}
	})

	_, _, cover, blobs := tiptap.ExtractProjection(raw)
	if cover != sha1 || len(blobs) != 2 || blobs[0] != sha1 || blobs[1] != sha2 {
		t.Fatalf("unexpected image projection: cover=%q blobs=%v raw=%s", cover, blobs, string(raw))
	}
	rendered := tiptap.DocToMarkdown(raw)
	if !strings.Contains(rendered, "![架构图](assets/"+sha1+")") ||
		!strings.Contains(rendered, "![](assets/"+sha2+")") ||
		!strings.Contains(rendered, "`![ignore](assets/arch.png)`") {
		t.Fatalf("unexpected markdown roundtrip:\n%s", rendered)
	}
}

func TestMoteWhiteboardNodeCompatibility(t *testing.T) {
	docJSON := []byte(`{
		"type": "doc",
		"content": [
			{"type": "paragraph", "content": [{"type": "text", "text": "前文 {{date}}"}]},
			{"type": "moteWhiteboard", "attrs": {"whiteboardId": "0195a3bc-1111-7000-8000-000000000001", "title": "系统架构图 {{date}}", "height": 420}},
			{"type": "moteWhiteboard", "attrs": {"whiteboardId": "0195a3bc-2222-7000-8000-000000000002", "height": 360}},
			{"type": "paragraph", "content": [{"type": "text", "text": "后文总结"}]}
		]
	}`)

	// 1. ApplyTemplateVariables expands regular text but preserves moteWhiteboard node attrs untouched.
	fixed := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	expanded, err := tiptap.ApplyTemplateVariables(docJSON, fixed)
	if err != nil {
		t.Fatalf("ApplyTemplateVariables: %v", err)
	}
	if !strings.Contains(string(expanded), "前文 2026-06-01") {
		t.Fatalf("expected paragraph date expanded: %s", string(expanded))
	}
	if !strings.Contains(string(expanded), `"type":"moteWhiteboard"`) ||
		!strings.Contains(string(expanded), `"title":"系统架构图 {{date}}"`) ||
		!strings.Contains(string(expanded), `"whiteboardId":"0195a3bc-1111-7000-8000-000000000001"`) ||
		!strings.Contains(string(expanded), `"height":420`) {
		t.Fatalf("expected moteWhiteboard node preserved verbatim: %s", string(expanded))
	}

	// 2. ExtractProjection keeps title (if present), skips untitled whiteboardId (no UUID/JSON clutter), and emits no blobs.
	plain, excerpt, cover, blobs := tiptap.ExtractProjection(expanded)
	if !strings.Contains(plain, "前文 2026-06-01") || !strings.Contains(plain, "系统架构图 {{date}}") || !strings.Contains(plain, "后文总结") {
		t.Fatalf("unexpected plainText: %q", plain)
	}
	if strings.Contains(plain, "0195a3bc-2222") || strings.Contains(excerpt, "0195a3bc-2222") {
		t.Fatalf("untitled moteWhiteboard ID should not pollute plainText/excerpt: plain=%q excerpt=%q", plain, excerpt)
	}
	if cover != "" || len(blobs) != 0 {
		t.Fatalf("unexpected cover=%q blobs=%v", cover, blobs)
	}

	// 3. DocToMarkdown outputs clean `> [白板: <title 或 whiteboardId>]` lines.
	md := tiptap.DocToMarkdown(expanded)
	wantTitleLine := "> [白板: 系统架构图 {{date}}]"
	wantIDLine := "> [白板: 0195a3bc-2222-7000-8000-000000000002]"
	if !strings.Contains(md, wantTitleLine) || !strings.Contains(md, wantIDLine) {
		t.Fatalf("unexpected DocToMarkdown output:\n%s", md)
	}
}

func TestUTF8ChineseBoldEdgeSpacesNoTruncation(t *testing.T) {
	// Characters like 内 (E5 86 85), 情 (E6 83 85), 动 (E5 8A A8), 会 (E4 BC 9A),
	// 国 (E5 9B BD), 品 (E5 93 81), 名 (E5 90 8D), 仅/全/定/度/作/值/出/单/图 etc.
	// include trailing UTF-8 bytes 0x85 (U+0085 NEL) or 0xA0 (U+00A0 NBSP), which
	// previously got truncated when byte-indexed with unicode.IsSpace(rune(s[i])).
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "repro1_chinese_bold_ending_with_nei",
			in:   "**单票最大回撤应压在 15% 以内**。",
			want: "**单票最大回撤应压在 15% 以内**。",
		},
		{
			name: "repro2_chinese_bold_ending_with_qing",
			in:   "**独立行情**（中小盘单一主力）",
			want: "**独立行情**（中小盘单一主力）",
		},
		{
			name: "utf8_trailing_0x85_and_0xA0_across_marks",
			in:   "**核心内**、*行情*、~~大作~~、==高估值==、**多维度**。",
			want: "**核心内**、*行情*、~~大作~~、==高估值==、**多维度**。",
		},
		{
			name: "preserve_actual_edge_spaces_around_cjk_bold",
			in:   "前 **独立行情** 后",
			want: "前 **独立行情** 后",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := tiptap.MarkdownToDocBytes(tc.in)
			got := tiptap.DocToMarkdown(doc)
			if !utf8.ValidString(got) {
				t.Fatalf("DocToMarkdown produced invalid UTF-8: %q (hex=%x)", got, []byte(got))
			}
			if strings.ContainsRune(got, utf8.RuneError) {
				t.Fatalf("DocToMarkdown produced replacement rune U+FFFD: %q", got)
			}
			if got != tc.want {
				t.Fatalf("DocToMarkdown(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestTemplateVariableAtMentionsAndEmailSafety(t *testing.T) {
	fixed := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC) // Tuesday (周二)
	rep := tiptap.TemplateVariableReplacer(fixed)

	cases := []struct {
		in   string
		want string
	}{
		{"Weekly Sync — @Today", "Weekly Sync — 2026-12-01"},
		{"@today (@Weekday) @Time", "2026-12-01 (周二) 09:30"},
		{"Logged @Now; next @Tomorrow; prev @Yesterday", "Logged 2026-12-01 09:30; next 2026-12-02; prev 2026-11-30"},
		{"@Today周报", "2026-12-01周报"},
		{"Contact alice@today.com or ops@time.io", "Contact alice@today.com or ops@time.io"},
		{"Keep @TimeZone and @Todayish intact", "Keep @TimeZone and @Todayish intact"},
		{"Legacy {{date}} and {{weekday}}", "Legacy 2026-12-01 and 周二"},
	}
	for _, tc := range cases {
		if got := rep.Replace(tc.in); got != tc.want {
			t.Errorf("Replace(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFindTemplateMentionByteRanges(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"Weekly Sync — @Today", []string{"@Today"}},
		{"@today (@Weekday) @Time", []string{"@today", "@Weekday", "@Time"}},
		{"Logged @Now; next @Tomorrow; prev @Yesterday", []string{"@Now", "@Tomorrow", "@Yesterday"}},
		{"@Today周报 and @DATETIME", []string{"@Today", "@DATETIME"}},
		{"Contact alice@today.com or ops@time.io or a-b@now.org", nil},
		{"Keep @TimeZone and @Todayish and @now_2 intact", nil},
		{"No mentions here", nil},
		{"", nil},
	}
	for _, tc := range cases {
		ranges := tiptap.FindTemplateMentionByteRanges(tc.in)
		var got []string
		for _, rg := range ranges {
			if rg[0] < 0 || rg[1] > len(tc.in) || rg[0] >= rg[1] {
				t.Fatalf("FindTemplateMentionByteRanges(%q) invalid range %v", tc.in, rg)
			}
			got = append(got, tc.in[rg[0]:rg[1]])
		}
		if len(got) != len(tc.want) {
			t.Fatalf("FindTemplateMentionByteRanges(%q) = %v, want %v", tc.in, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("FindTemplateMentionByteRanges(%q)[%d] = %q, want %q", tc.in, i, got[i], tc.want[i])
			}
		}
	}
}

func TestInlineMathToleratesTrailingSpaceWithoutCurrencyFalsePositives(t *testing.T) {
	md := "对于一个 $K $ 维随机向量，变量 $x_1,x_2$ 满足 $E = mc^2 $，而价格 $100 到 $200 或 $5 and $ 10 与 $100$ 保持纯文本。"
	raw, err := json.Marshal(tiptap.MarkdownToDoc(md))
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	rawStr := string(raw)
	if !strings.Contains(rawStr, `"latex":"K"`) {
		t.Fatalf("expected '$K $' to parse as inlineMath K, got: %s", rawStr)
	}
	if !strings.Contains(rawStr, `"latex":"x_1,x_2"`) {
		t.Fatalf("expected '$x_1,x_2$' to parse as inlineMath, got: %s", rawStr)
	}
	if !strings.Contains(rawStr, `"latex":"E = mc^2"`) {
		t.Fatalf("expected '$E = mc^2 $' to parse as inlineMath, got: %s", rawStr)
	}
	if strings.Contains(rawStr, `"latex":"100"`) || strings.Contains(rawStr, `"latex":"5 and"`) || strings.Contains(rawStr, `"latex":"100 到"`) {
		t.Fatalf("currency must not be parsed as inlineMath: %s", rawStr)
	}
}

func TestNormalizeDocJSONCanonicalParity(t *testing.T) {
	refNormalize := func(raw []byte) ([]byte, error) {
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" || trimmed == "null" {
			return tiptap.EmptyDocBytes(), nil
		}
		var b = []byte(trimmed)
		if b[0] == '"' {
			var s string
			if err := json.Unmarshal(b, &s); err != nil {
				return nil, err
			}
			b = []byte(strings.TrimSpace(s))
			if len(b) == 0 || string(b) == "null" {
				return tiptap.EmptyDocBytes(), nil
			}
		}
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, err
		}
		if doc == nil {
			return tiptap.EmptyDocBytes(), nil
		}
		if typ, _ := doc["type"].(string); typ != "doc" {
			return nil, errors.New("not doc")
		}
		if _, ok := doc["content"]; !ok {
			doc["content"] = []any{map[string]any{"type": "paragraph"}}
		}
		return json.Marshal(doc)
	}

	// Build a string containing every ASCII byte 0x00..0x7F plus CJK, emoji, U+2028, U+2029, U+FFFD.
	var allChars strings.Builder
	for i := 0; i < 128; i++ {
		allChars.WriteByte(byte(i))
	}
	allChars.WriteString("中文🚀\u2028\u2029\ufffd")
	richCanonical, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":  "heading",
				"attrs": map[string]any{"level": 2, "zero": 0, "neg": -42, "big": 999999999999999, "flag": true, "off": false, "nil": nil},
				"content": []any{
					map[string]any{"type": "text", "text": "Hello <world> & \"friends\"\n\t\r\\ / 中文🚀\u2028\u2029"},
				},
			},
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": allChars.String()}},
			},
		},
	})

	cases := [][]byte{
		[]byte(`{"content":[{"type":"paragraph"}],"type":"doc"}`),
		[]byte(`{"type":"doc","content":[{"type":"paragraph"}]}`),
		[]byte(`{"type":"doc"}`),
		[]byte(`{"content":[{"attrs":{"n":-0},"type":"paragraph"}],"type":"doc"}`),
		[]byte(`{"content":[{"attrs":{"n":1.5},"type":"paragraph"}],"type":"doc"}`),
		[]byte(`{"content":[{"attrs":{"n":1e2},"type":"paragraph"}],"type":"doc"}`),
		[]byte(`{"content":[{"attrs":{"n":9007199254740993},"type":"paragraph"}],"type":"doc"}`),
		[]byte(`{"content":[{"text":"a<b>c&d","type":"text"}],"type":"doc"}`),
		[]byte(`{"content":[{"text":"a\u003cb\u003ec\u0026d","type":"text"}],"type":"doc"}`),
		[]byte(`{"content":[{"text":"a\u0041b","type":"text"}],"type":"doc"}`),
		[]byte(`{"content":[{"text":"dup","text":"win","type":"text"}],"type":"doc"}`),
		[]byte(`{"content": [ ], "type": "doc"}`),
		[]byte("{\"content\":[{\"text\":\"bad\xffutf8\",\"type\":\"text\"}],\"type\":\"doc\"}"),
		[]byte(`"{\"content\":[{\"type\":\"paragraph\"}],\"type\":\"doc\"}"`),
		[]byte(`""`),
		[]byte(`null`),
		richCanonical,
	}
	for i, tc := range cases {
		got, err := tiptap.NormalizeDocJSON(tc)
		want, wantErr := refNormalize(tc)
		if (err != nil) != (wantErr != nil) {
			t.Fatalf("case %d: err=%v wantErr=%v input=%q", i, err, wantErr, tc)
		}
		if err == nil && string(got) != string(want) {
			t.Fatalf("case %d mismatch:\ngot:  %s\nwant: %s", i, got, want)
		}
	}

	// Verify canonical fast path does not alias caller buffer.
	canon := []byte(`{"content":[{"type":"paragraph"}],"type":"doc"}`)
	out, err := tiptap.NormalizeDocJSON(canon)
	if err != nil {
		t.Fatalf("NormalizeDocJSON canonical: %v", err)
	}
	out[0] = 'X'
	if canon[0] != '{' {
		t.Fatalf("NormalizeDocJSON aliased caller buffer")
	}
}

func TestResolveNoteLinksFastPathAndUnknownMarkRoundTrip(t *testing.T) {
	// 1. Canonical no-noteLink object fast path returns identical bytes and nil links.
	plainDoc := []byte(`{"content":[{"content":[{"marks":[{"type":"bold"},{"type":"italic"},{"type":"code"},{"attrs":{"href":"https://example.com"},"type":"link"}],"text":"hello","type":"text"}],"type":"paragraph"}],"type":"doc"}`)
	got, links, changed, err := tiptap.ResolveNoteLinks(plainDoc, func(l tiptap.ExtractedNoteLink) (string, bool) {
		t.Fatal("resolver should not be invoked when doc has no noteLink")
		return "", false
	})
	if err != nil || changed || len(links) != 0 || string(got) != string(plainDoc) {
		t.Fatalf("unexpected fast-path result: changed=%v links=%v err=%v got=%s", changed, links, err, got)
	}

	// 2. JSON-encoded string containing escaped noteLink is still unwrapped and resolved.
	inner := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"See "},{"type":"noteLink","attrs":{"label":"Target","rawTarget":"Target","targetId":null}}]}]}`
	wrapped, _ := json.Marshal(inner)
	resolved, resLinks, changed, err := tiptap.ResolveNoteLinks(wrapped, func(l tiptap.ExtractedNoteLink) (string, bool) {
		if l.Context != "See Target" {
			t.Errorf("unexpected context %q", l.Context)
		}
		return "id-123", true
	})
	if err != nil || !changed || len(resLinks) != 1 || resLinks[0].TargetID != "id-123" || !strings.Contains(string(resolved), `"targetId":"id-123"`) {
		t.Fatalf("string-wrapped ResolveNoteLinks failed: changed=%v links=%+v err=%v out=%s", changed, resLinks, err, resolved)
	}

	// 3. Unknown custom mark retains exact extra top-level fields across DocToMarkdown round-trip.
	customDoc := []byte(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"annotated","marks":[{"type":"bold"},{"type":"customReview","attrs":{"id":"r1"},"extra":42}]}]}]}`)
	md := tiptap.DocToMarkdown(customDoc)
	if !strings.Contains(md, `<!-- mote:mark {"type":"customReview","attrs":{"id":"r1"},"extra":42} -->`) || !strings.Contains(md, `**annotated**`) {
		t.Fatalf("expected custom mark Raw JSON and built-in bold preserved, got: %s", md)
	}
	reparsed := tiptap.FromMarkdown(md)
	if !strings.Contains(string(reparsed), `"customReview"`) || !strings.Contains(string(reparsed), `"extra":42`) {
		t.Fatalf("expected custom mark extra field preserved after round-trip, got: %s", reparsed)
	}
}

func makeBenchDoc(withLink bool) []byte {
	var content []any
	for i := 0; i < 60; i++ {
		if i%10 == 0 {
			content = append(content, map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 2},
				"content": []any{map[string]any{"type": "text", "text": "Section Heading Overview"}},
			})
		}
		inline := []any{
			map[string]any{"type": "text", "text": "Regular paragraph text with "},
			map[string]any{"type": "text", "text": "bold", "marks": []any{map[string]any{"type": "bold"}}},
			map[string]any{"type": "text", "text": " and "},
			map[string]any{"type": "text", "text": "italic", "marks": []any{map[string]any{"type": "italic"}}},
			map[string]any{"type": "text", "text": " and "},
			map[string]any{"type": "text", "text": "code", "marks": []any{map[string]any{"type": "code"}}},
			map[string]any{"type": "text", "text": " and "},
			map[string]any{"type": "text", "text": "link", "marks": []any{map[string]any{"type": "link", "attrs": map[string]any{"href": "https://example.com"}}}},
		}
		if withLink && i == 30 {
			inline = append(inline, map[string]any{
				"type":  "noteLink",
				"attrs": map[string]any{"label": "Design Doc", "rawTarget": "Design Doc", "targetId": "note-1"},
			})
		}
		content = append(content, map[string]any{"type": "paragraph", "content": inline})
	}
	b, _ := json.Marshal(map[string]any{"type": "doc", "content": content})
	return b
}

func BenchmarkExtractProjectionMarkedDoc(b *testing.B) {
	doc := makeBenchDoc(false)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _, _, _ = tiptap.ExtractProjection(doc)
	}
}

func BenchmarkDocToMarkdownMarkedDoc(b *testing.B) {
	doc := makeBenchDoc(false)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = tiptap.DocToMarkdown(doc)
	}
}

func BenchmarkNormalizeDocJSONCanonical(b *testing.B) {
	doc := makeBenchDoc(false)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = tiptap.NormalizeDocJSON(doc)
	}
}

func BenchmarkResolveNoteLinksNoLinks(b *testing.B) {
	doc := makeBenchDoc(false)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _, _, _ = tiptap.ResolveNoteLinks(doc, nil)
	}
}

func BenchmarkResolveNoteLinksWithLink(b *testing.B) {
	doc := makeBenchDoc(true)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _, _, _ = tiptap.ResolveNoteLinks(doc, func(l tiptap.ExtractedNoteLink) (string, bool) {
			return l.TargetID, false
		})
	}
}

func TestResolveNoteLinksFastPathValidation(t *testing.T) {
	// 1. Broken JSON starting with '{' must return an error.
	if _, _, _, err := tiptap.ResolveNoteLinks([]byte(`{broken`), nil); err == nil {
		t.Fatal("expected error for broken JSON object")
	}

	// 2. Wrong root type must return an error.
	if _, _, _, err := tiptap.ResolveNoteLinks([]byte(`{"content":[],"type":"paragraph"}`), nil); err == nil {
		t.Fatal("expected error for non-doc root type")
	}

	// 3. Missing "content" must be normalized by inserting default paragraph.
	got, links, changed, err := tiptap.ResolveNoteLinks([]byte(`{"type":"doc"}`), nil)
	if err != nil {
		t.Fatalf("missing content: unexpected err=%v", err)
	}
	if changed || len(links) != 0 {
		t.Fatalf("expected changed=false len(links)=0, got changed=%v links=%+v", changed, links)
	}
	var root map[string]any
	if err := json.Unmarshal(got, &root); err != nil {
		t.Fatalf("unmarshal normalized doc: %v", err)
	}
	if _, ok := root["content"]; !ok {
		t.Fatalf("expected default content added, got %s", string(got))
	}

	// 4. Unicode-escaped \u006eoteLink must NOT bypass resolver.
	escaped := []byte(`{"content":[{"content":[{"attrs":{"label":"Target","rawTarget":"Target","targetId":""},"type":"\u006eoteLink"}],"type":"paragraph"}],"type":"doc"}`)
	got, links, changed, err = tiptap.ResolveNoteLinks(escaped, func(l tiptap.ExtractedNoteLink) (string, bool) {
		if l.Label != "Target" {
			t.Errorf("unexpected link label %q", l.Label)
		}
		return "note-target-id", true
	})
	if err != nil {
		t.Fatalf("escaped noteLink resolve: %v", err)
	}
	if !changed || len(links) != 1 || links[0].TargetID != "note-target-id" {
		t.Fatalf("expected escaped noteLink resolved, got changed=%v links=%+v", changed, links)
	}
	if !strings.Contains(string(got), `"noteLink"`) || !strings.Contains(string(got), `"note-target-id"`) {
		t.Fatalf("expected canonical updated JSON with resolved targetId, got %s", string(got))
	}

	// 5. Escaped \u006eoteLink when resolver returns changed=false still returns extracted links and canonical JSON.
	gotUnchanged, linksUnchanged, changedUnchanged, err := tiptap.ResolveNoteLinks(escaped, func(l tiptap.ExtractedNoteLink) (string, bool) {
		return "", false
	})
	if err != nil {
		t.Fatalf("escaped noteLink unchanged: %v", err)
	}
	if changedUnchanged || len(linksUnchanged) != 1 || !strings.Contains(string(gotUnchanged), `"noteLink"`) {
		t.Fatalf("expected canonical doc with extracted link, got changed=%v links=%+v json=%s", changedUnchanged, linksUnchanged, string(gotUnchanged))
	}

	// 6. Canonical doc with no noteLink returns cloned trimmed canonical bytes without mutating input.
	canonical := []byte(`  {"content":[{"content":[{"text":"hello","type":"text"}],"type":"paragraph"}],"type":"doc"}  `)
	fastOut, fastLinks, fastChanged, err := tiptap.ResolveNoteLinks(canonical, nil)
	if err != nil || fastChanged || len(fastLinks) != 0 {
		t.Fatalf("canonical fast path failed: changed=%v links=%+v err=%v", fastChanged, fastLinks, err)
	}
	wantFast := `{"content":[{"content":[{"text":"hello","type":"text"}],"type":"paragraph"}],"type":"doc"}`
	if string(fastOut) != wantFast {
		t.Fatalf("expected %s, got %s", wantFast, string(fastOut))
	}
	fastOut[0] = 'X'
	if canonical[2] != '{' {
		t.Fatal("fast path output aliased caller slice")
	}

	// 7. Non-canonical key order falls through to NormalizeDocJSON and returns canonical bytes.
	nonCanon := []byte(`{"type":"doc","content":[{"type":"paragraph"}]}`)
	ncOut, ncLinks, ncChanged, err := tiptap.ResolveNoteLinks(nonCanon, nil)
	if err != nil || ncChanged || len(ncLinks) != 0 {
		t.Fatalf("non-canonical doc failed: changed=%v links=%+v err=%v", ncChanged, ncLinks, err)
	}
	if string(ncOut) != `{"content":[{"type":"paragraph"}],"type":"doc"}` {
		t.Fatalf("expected canonical normalized output, got %s", string(ncOut))
	}
}

func TestToggleBlockSummaryProjectionAndNoteLinkContext(t *testing.T) {
	docJSON := []byte(`{
		"type": "doc",
		"content": [
			{
				"type": "toggleBlock",
				"attrs": {"open": true},
				"content": [
					{
						"type": "toggleBlockSummary",
						"content": [
							{"type": "text", "text": "Review "},
							{"type": "noteLink", "attrs": {"targetId": "n-spec", "label": "API Spec", "rawTarget": "API Spec"}}
						]
					},
					{
						"type": "toggleBlockContent",
						"content": [
							{"type": "paragraph", "content": [{"type": "text", "text": "Inner detail"}]}
						]
					}
				]
			}
		]
	}`)

	plain, _, _, _ := tiptap.ExtractProjection(docJSON)
	if !strings.Contains(plain, "Review API Spec") || !strings.Contains(plain, "Inner detail") {
		t.Fatalf("ExtractProjection missed toggleBlockSummary text: %q", plain)
	}
	links := tiptap.ExtractNoteLinks(docJSON)
	if len(links) != 1 || links[0].TargetID != "n-spec" || links[0].Context != "Review API Spec" {
		t.Fatalf("ExtractNoteLinks on toggleBlockSummary = %+v, want Context='Review API Spec'", links)
	}
}
