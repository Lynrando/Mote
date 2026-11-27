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
