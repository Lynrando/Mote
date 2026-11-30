package tiptap_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/tiptap"
)

func TestLosslessRichMarkdownFullRoundTrip(t *testing.T) {
	shaImg := strings.Repeat("d", 64)
	shaAtt := strings.Repeat("e", 64)

	sourceDoc := map[string]any{
		"type": "doc",
		"content": []any{
			// Toggle Heading H1 (open=true) + nested callout & math
			map[string]any{
				"type":  "toggleHeading",
				"attrs": map[string]any{"level": 1, "open": true},
				"content": []any{
					map[string]any{
						"type":    "toggleHeadingSummary",
						"content": []any{map[string]any{"type": "text", "text": "Toggle H1 Overview"}},
					},
					map[string]any{
						"type": "toggleHeadingContent",
						"content": []any{
							map[string]any{
								"type":  "callout",
								"attrs": map[string]any{"variant": "info", "emoji": "ℹ️", "hue": "blue"},
								"content": []any{
									map[string]any{
										"type": "paragraph",
										"content": []any{
											map[string]any{"type": "text", "text": "Inline math "},
											map[string]any{"type": "inlineMath", "attrs": map[string]any{"latex": "E=mc^2"}},
											map[string]any{"type": "text", "text": " and link "},
											map[string]any{"type": "noteLink", "attrs": map[string]any{
												"targetId":  "0195a3bc-0000-7000-8000-000000000111",
												"rawTarget": "Architecture Spec",
												"heading":   "Storage",
												"label":     "Arch Alias",
												"trigger":   "wikilink",
											}},
										},
									},
								},
							},
						},
					},
				},
			},
			// Toggle Heading H3 (open=false)
			map[string]any{
				"type":  "toggleHeading",
				"attrs": map[string]any{"level": 3, "open": false},
				"content": []any{
					map[string]any{
						"type":    "toggleHeadingSummary",
						"content": []any{map[string]any{"type": "text", "text": "Closed Toggle H3"}},
					},
					map[string]any{
						"type": "toggleHeadingContent",
						"content": []any{
							map[string]any{
								"type":    "paragraph",
								"content": []any{map[string]any{"type": "text", "text": "Hidden details"}},
							},
						},
					},
				},
			},
			// Toggle Block (open=false)
			map[string]any{
				"type":  "toggleBlock",
				"attrs": map[string]any{"open": false},
				"content": []any{
					map[string]any{
						"type":    "toggleHeadingSummary",
						"content": []any{map[string]any{"type": "text", "text": "Collapsible FAQ"}},
					},
					map[string]any{
						"type": "toggleHeadingContent",
						"content": []any{
							map[string]any{
								"type": "taskList",
								"content": []any{
									map[string]any{
										"type":  "taskItem",
										"attrs": map[string]any{"checked": true},
										"content": []any{
											map[string]any{
												"type":    "paragraph",
												"content": []any{map[string]any{"type": "text", "text": "Verify WAL mode"}},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			// Multi-Columns with custom 0.4 / 0.6 ratios
			map[string]any{
				"type":  "columnList",
				"attrs": map[string]any{"columns": 2},
				"content": []any{
					map[string]any{
						"type":  "column",
						"attrs": map[string]any{"width": 40.0},
						"content": []any{
							map[string]any{
								"type":    "heading",
								"attrs":   map[string]any{"level": 2},
								"content": []any{map[string]any{"type": "text", "text": "Left Column"}},
							},
							map[string]any{
								"type":  "callout",
								"attrs": map[string]any{"variant": "warn", "emoji": "⚠️"},
								"content": []any{
									map[string]any{
										"type":    "paragraph",
										"content": []any{map[string]any{"type": "text", "text": "Be careful"}},
									},
								},
							},
						},
					},
					map[string]any{
						"type":  "column",
						"attrs": map[string]any{"width": 60.0},
						"content": []any{
							map[string]any{
								"type":  "blockMath",
								"attrs": map[string]any{"latex": `\int_0^1 x^2 dx = \frac{1}{3}`},
							},
							map[string]any{
								"type":  "codeBlock",
								"attrs": map[string]any{"language": "mermaid"},
								"content": []any{
									map[string]any{"type": "text", "text": "flowchart LR\n  Client --> Server"},
								},
							},
						},
					},
				},
			},
			// GFM Table
			map[string]any{
				"type": "table",
				"content": []any{
					map[string]any{
						"type": "tableRow",
						"content": []any{
							map[string]any{"type": "tableHeader", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Feature"}}}}},
							map[string]any{"type": "tableHeader", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Status"}}}}},
						},
					},
					map[string]any{
						"type": "tableRow",
						"content": []any{
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Rich Blocks"}}}}},
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{
								map[string]any{"type": "text", "text": "Done", "marks": []any{map[string]any{"type": "bold"}}},
							}}}},
						},
					},
				},
			},
			// Paragraph with unknown "comment" mark + highlight + underline
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "Prefix "},
					map[string]any{
						"type": "text",
						"text": "annotated phrase",
						"marks": []any{
							map[string]any{"type": "bold"},
							map[string]any{"type": "comment", "attrs": map[string]any{"commentId": "cmt_42", "thread": "t--1"}},
						},
					},
					map[string]any{"type": "text", "text": " with "},
					map[string]any{"type": "text", "text": "highlighted", "marks": []any{map[string]any{"type": "highlight"}}},
					map[string]any{"type": "text", "text": " and "},
					map[string]any{"type": "text", "text": "underlined", "marks": []any{map[string]any{"type": "underline"}}},
				},
			},
			// Embedded Collection & Whiteboard & CAS Media & Divider
			map[string]any{
				"type":  "moteCollection",
				"attrs": map[string]any{"databaseId": "db-roadmap-01", "title": "Product Roadmap"},
			},
			map[string]any{
				"type":  "moteWhiteboard",
				"attrs": map[string]any{"whiteboardId": "wb-arch-01", "title": "System Canvas", "height": 380},
			},
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": shaImg, "caption": "Diagram"},
			},
			map[string]any{
				"type":  "moteAttachment",
				"attrs": map[string]any{"sha256": shaAtt, "filename": "report.pdf"},
			},
			map[string]any{"type": "horizontalRule"},
		},
	}

	raw1, err := json.Marshal(sourceDoc)
	if err != nil {
		t.Fatalf("marshal sourceDoc: %v", err)
	}

	md1 := tiptap.ToMarkdown(raw1)
	for _, needle := range []string{
		"::: columns",
		"::: column width=0.4",
		"::: column width=0.6",
		"> [!INFO] ℹ️",
		"> [!WARNING] ⚠️",
		"```mermaid",
		"| Feature | Status |",
		`::: collection id="db-roadmap-01" title="Product Roadmap" :::`,
		"> [白板: System Canvas]",
		`"commentId":"cmt_42"`,
	} {
		if !strings.Contains(md1, needle) {
			t.Fatalf("expected ToMarkdown output to contain %q, got:\n%s", needle, md1)
		}
	}

	raw2 := tiptap.FromMarkdown(md1)
	md2 := tiptap.ToMarkdown(raw2)
	if md1 != md2 {
		t.Fatalf("expected idempotent Markdown round-trip:\n--- md1 ---\n%s\n--- md2 ---\n%s", md1, md2)
	}

	// Verify key structural details in raw2 JSON:
	s2 := string(raw2)
	for _, wantJSON := range []string{
		`"type":"toggleHeading"`,
		`"level":1`,
		`"level":3`,
		`"open":false`,
		`"type":"toggleBlock"`,
		`"type":"columnList"`,
		`"width":40`,
		`"width":60`,
		`"type":"callout"`,
		`"variant":"info"`,
		`"hue":"blue"`,
		`"variant":"warn"`,
		`"type":"table"`,
		`"type":"tableHeader"`,
		`"type":"tableCell"`,
		`"type":"moteCollection"`,
		`"databaseId":"db-roadmap-01"`,
		`"type":"moteWhiteboard"`,
		`"whiteboardId":"wb-arch-01"`,
		`"height":380`,
		`"commentId":"cmt_42"`,
		`"thread":"t--1"`,
		`"rawTarget":"Architecture Spec"`,
		`"targetId":"0195a3bc-0000-7000-8000-000000000111"`,
	} {
		if !strings.Contains(s2, wantJSON) {
			t.Errorf("expected round-tripped JSON to contain %s, got:\n%s", wantJSON, s2)
		}
	}
}

func TestDirectiveAndShorthandAuthoringSyntax(t *testing.T) {
	authored := strings.Join([]string{
		"::: toggle-h2 Roadmap Summary open=false",
		"- Phase 1",
		"  - Subtask 1.1",
		":::",
		"",
		"::: toggle Quick Notes",
		"> [!NOTE] 📝",
		"> Remember to sync WAL.",
		":::",
		"",
		"::: columns",
		"::: column width=0.25",
		"Left quarter",
		"::: column width=0.75",
		"Right three-quarters",
		":::",
	}, "\n")

	raw := tiptap.FromMarkdown(authored)
	s := string(raw)
	for _, want := range []string{
		`"type":"toggleHeading"`,
		`"level":2`,
		`"open":false`,
		`"type":"toggleBlock"`,
		`"variant":"note"`,
		`"width":25`,
		`"width":75`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("expected authored directive JSON to contain %s, got:\n%s", want, s)
		}
	}
}

func TestEmojiCalloutAndMultilineDetailsToggleParsing(t *testing.T) {
	md := strings.Join([]string{
		"> 💡 **核心原则**：单票最大回撤控制在 15% 以内。",
		"",
		"> ⚠️ 风险提示",
		"> - 严格执行止损",
		"> - 避免重仓单押",
		"",
		"> 📌 交易备忘",
		"",
		"> → 普通箭头引用不应误判为 Callout",
		"",
		"<details>",
		"<summary>点击展开完整仓位表</summary>",
		"",
		"- 仓位上限 30%",
		"- 分批建仓",
		"</details>",
		"",
		"<details open>",
		"<summary>## 折叠二级标题</summary>",
		"",
		"二级标题内容",
		"</details>",
	}, "\n")

	raw := tiptap.FromMarkdown(md)
	var doc struct {
		Content []struct {
			Type    string         `json:"type"`
			Attrs   map[string]any `json:"attrs"`
			Content []any          `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal parsed doc: %v", err)
	}
	if len(doc.Content) != 6 {
		t.Fatalf("expected 6 blocks, got %d: %s", len(doc.Content), string(raw))
	}

	// 0: > 💡 ... -> callout (tip)
	if doc.Content[0].Type != "callout" || doc.Content[0].Attrs["variant"] != "tip" || doc.Content[0].Attrs["emoji"] != "💡" {
		t.Fatalf("block 0 = %+v, want tip callout with 💡", doc.Content[0])
	}
	// 1: > ⚠️ ... -> callout (warn) with nested list
	if doc.Content[1].Type != "callout" || doc.Content[1].Attrs["variant"] != "warn" || doc.Content[1].Attrs["emoji"] != "⚠️" {
		t.Fatalf("block 1 = %+v, want warn callout with ⚠️", doc.Content[1])
	}
	if len(doc.Content[1].Content) < 2 {
		t.Fatalf("expected multi-block warn callout content, got %+v", doc.Content[1].Content)
	}
	// 2: > 📌 ... -> callout (note)
	if doc.Content[2].Type != "callout" || doc.Content[2].Attrs["variant"] != "note" || doc.Content[2].Attrs["emoji"] != "📌" {
		t.Fatalf("block 2 = %+v, want note callout with 📌", doc.Content[2])
	}
	// 3: > → ... -> plain blockquote
	if doc.Content[3].Type != "blockquote" {
		t.Fatalf("block 3 = %+v, want plain blockquote for arrow quote", doc.Content[3])
	}
	// 4: multi-line <details>\n<summary>...</summary> -> toggleBlock
	if doc.Content[4].Type != "toggleBlock" {
		t.Fatalf("block 4 = %+v, want toggleBlock", doc.Content[4])
	}
	// 5: multi-line <details open>\n<summary>## ...</summary> -> toggleHeading level=2
	if doc.Content[5].Type != "toggleHeading" || doc.Content[5].Attrs["level"] != float64(2) {
		t.Fatalf("block 5 = %+v, want toggleHeading level=2", doc.Content[5])
	}
}
