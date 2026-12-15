package tiptap

import (
	"testing"
)

func TestExtractPreviewBlocksRichStructure(t *testing.T) {
	md := `# SQL Rules

修改时间：` + "`2026-12-07`" + ` · 参考 [[CDP AI 标签对应关系]]

> Keep **single source** of truth for $N = 75$ tags.

` + "```sql" + `
SELECT base_id, label_value
FROM customer_persona_event
WHERE priority = 1;
` + "```" + `

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| base_id | string | 主键 |
| label_value | string | 标签值 |

- [x] 验证线上 SQL
- [ ] 更新映射表
`
	doc := MarkdownToDocBytes(md)
	blocks, _ := ExtractPreviewBlocks(doc, 10)
	if len(blocks) < 6 {
		t.Fatalf("expected at least 6 structured preview blocks, got %d: %+v", len(blocks), blocks)
	}

	kinds := make([]string, 0, len(blocks))
	for _, b := range blocks {
		kinds = append(kinds, b.Kind)
	}
	wantOrder := []string{"heading", "paragraph", "quote", "code", "table", "task"}
	idx := 0
	for _, k := range kinds {
		if idx < len(wantOrder) && k == wantOrder[idx] {
			idx++
		}
	}
	if idx != len(wantOrder) {
		t.Fatalf("expected block kinds containing %v in order, got %v", wantOrder, kinds)
	}

	// Verify rich inline marks (inline code + wikilink) on paragraph
	p := blocks[1]
	hasCode, hasLink := false, false
	for _, seg := range p.Inlines {
		if seg.Code && seg.Text == "2026-12-07" {
			hasCode = true
		}
		if seg.NoteLink && seg.Text == "CDP AI 标签对应关系" {
			hasLink = true
		}
	}
	if !hasCode || !hasLink {
		t.Fatalf("expected inline code & note_link marks in paragraph, got %+v", p.Inlines)
	}

	// Verify SQL code block preserves language & multiline preview
	var codeBlk *PreviewBlock
	var tblBlk *PreviewBlock
	for i := range blocks {
		if blocks[i].Kind == "code" {
			codeBlk = &blocks[i]
		}
		if blocks[i].Kind == "table" {
			tblBlk = &blocks[i]
		}
	}
	if codeBlk == nil || codeBlk.Variant != "sql" || codeBlk.Text == "" {
		t.Fatalf("unexpected SQL code block preview: %+v", codeBlk)
	}
	if tblBlk == nil || tblBlk.TableRows < 2 || tblBlk.TableCols != 3 || len(tblBlk.TableCells) < 2 {
		t.Fatalf("unexpected miniature table preview: %+v", tblBlk)
	}
}
