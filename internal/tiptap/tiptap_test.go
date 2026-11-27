package tiptap_test

import (
	"encoding/json"
	"strings"
	"testing"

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
