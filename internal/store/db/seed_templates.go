package db

import (
	"context"
	"encoding/json"

	"github.com/Lynrando/Mote/internal/model"
)

// EnsureBuiltinTemplates seeds the 3 built-in Chinese templates once when the templates table has no rows at all.
// Users may freely edit or soft-delete these templates; deleted rows keep COUNT(*) > 0 so they are not re-seeded.
func (s *SQLStore) EnsureBuiltinTemplates(ctx context.Context, nowMs int64) error {
	return s.WithTx(ctx, func(tx Tx) error {
		existing, err := tx.ListTemplates(ctx)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			return nil
		}
		for _, tpl := range builtinTemplates(nowMs) {
			if err := tx.UpsertTemplate(ctx, tpl); err != nil {
				return err
			}
		}
		return nil
	})
}

func builtinTemplates(nowMs int64) []model.Template {
	return []model.Template{
		{
			ID:           model.SysTemplateMeetingID,
			Name:         "会议纪要",
			Icon:         "📝",
			Description:  "记录会议时间、参会人、议程讨论与会后待办",
			Scope:        "any",
			TitlePattern: "{{date}} 会议纪要",
			ContentJSON:  mustMarshalDoc(meetingTemplateDoc()),
			Tags:         []string{"会议"},
			Properties:   map[string]model.TemplatePropertyDraft{},
			SortOrder:    "a0",
			CreatedAt:    nowMs,
			UpdatedAt:    nowMs,
			DeletedAt:    nil,
		},
		{
			ID:           model.SysTemplateReadingID,
			Name:         "读书笔记",
			Icon:         "📚",
			Description:  "提炼核心观点、一句话收获与金句摘录",
			Scope:        "any",
			TitlePattern: "《书名》读书笔记",
			ContentJSON:  mustMarshalDoc(readingTemplateDoc()),
			Tags:         []string{"读书"},
			Properties:   map[string]model.TemplatePropertyDraft{},
			SortOrder:    "a1",
			CreatedAt:    nowMs,
			UpdatedAt:    nowMs,
			DeletedAt:    nil,
		},
		{
			ID:           model.SysTemplateTechSpecID,
			Name:         "技术方案",
			Icon:         "📐",
			Description:  "结构化编写背景目标、架构图、指标公式与任务清单",
			Scope:        "any",
			TitlePattern: "{{date}} 技术方案",
			ContentJSON:  mustMarshalDoc(techSpecTemplateDoc()),
			Tags:         []string{"技术方案"},
			Properties:   map[string]model.TemplatePropertyDraft{},
			SortOrder:    "a2",
			CreatedAt:    nowMs,
			UpdatedAt:    nowMs,
			DeletedAt:    nil,
		},
	}
}

func mustMarshalDoc(doc map[string]any) json.RawMessage {
	raw, err := json.Marshal(doc)
	if err != nil {
		return json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`)
	}
	return json.RawMessage(raw)
}

func tplText(s string) map[string]any {
	return map[string]any{"type": "text", "text": s}
}

func tplParagraph(s string) map[string]any {
	if s == "" {
		return map[string]any{"type": "paragraph"}
	}
	return map[string]any{
		"type":    "paragraph",
		"content": []any{tplText(s)},
	}
}

func tplHeading(level int, s string) map[string]any {
	return map[string]any{
		"type":    "heading",
		"attrs":   map[string]any{"level": level},
		"content": []any{tplText(s)},
	}
}

func tplToggleHeading(level int, open bool, summary string, body ...any) map[string]any {
	if len(body) == 0 {
		body = []any{tplParagraph("")}
	}
	return map[string]any{
		"type":  "toggleHeading",
		"attrs": map[string]any{"level": level, "open": open},
		"content": []any{
			map[string]any{
				"type":    "toggleHeadingSummary",
				"content": []any{tplText(summary)},
			},
			map[string]any{
				"type":    "toggleHeadingContent",
				"content": body,
			},
		},
	}
}

func tplBulletList(items ...string) map[string]any {
	nodes := make([]any, 0, len(items))
	for _, item := range items {
		nodes = append(nodes, map[string]any{
			"type":    "listItem",
			"content": []any{tplParagraph(item)},
		})
	}
	return map[string]any{
		"type":    "bulletList",
		"content": nodes,
	}
}

func tplTaskList(items ...string) map[string]any {
	nodes := make([]any, 0, len(items))
	for _, item := range items {
		nodes = append(nodes, map[string]any{
			"type":    "taskItem",
			"attrs":   map[string]any{"checked": false},
			"content": []any{tplParagraph(item)},
		})
	}
	return map[string]any{
		"type":    "taskList",
		"content": nodes,
	}
}

func meetingTemplateDoc() map[string]any {
	return map[string]any{
		"type": "doc",
		"content": []any{
			tplParagraph("时间：{{date}}（{{weekday}}） {{time}}"),
			tplParagraph("参会人："),
			tplToggleHeading(2, true, "议程与讨论",
				tplBulletList("议题一：背景与进展同步", "议题二：关键问题与方案讨论"),
			),
			tplToggleHeading(2, true, "结论与待办",
				tplTaskList("明确核心结论并同步给相关成员", "跟进负责人与截止时间"),
			),
		},
	}
}

func readingTemplateDoc() map[string]any {
	return map[string]any{
		"type": "doc",
		"content": []any{
			tplParagraph("作者：  阅读日期：{{date}}"),
			map[string]any{
				"type":  "callout",
				"attrs": map[string]any{"variant": "tip", "emoji": "💡"},
				"content": []any{
					tplParagraph("一句话收获：用一句话提炼本书最打动你的核心洞察。"),
				},
			},
			tplHeading(2, "核心观点"),
			tplBulletList("观点一：", "观点二：", "观点三："),
			tplToggleHeading(3, true, "金句摘录",
				map[string]any{
					"type":    "blockquote",
					"content": []any{tplParagraph("“在这里摘录让你停下来反复思考的原句。”")},
				},
			),
		},
	}
}

func techSpecTemplateDoc() map[string]any {
	mermaidDiagram := "flowchart LR\n  Client[客户端] --> API[本地服务]\n  API --> DB[(SQLite)]"
	return map[string]any{
		"type": "doc",
		"content": []any{
			tplHeading(2, "背景与目标"),
			tplParagraph("说明当前痛点、边界约束与量化收益（创建于 {{datetime}}）。"),
			tplHeading(2, "架构设计"),
			map[string]any{
				"type":    "codeBlock",
				"attrs":   map[string]any{"language": "mermaid"},
				"content": []any{tplText(mermaidDiagram)},
			},
			tplHeading(2, "性能与指标估算"),
			map[string]any{
				"type":  "blockMath",
				"attrs": map[string]any{"latex": `\text{Throughput} = \frac{N_{\text{req}}}{T_{\text{total}}}`},
			},
			tplHeading(2, "任务清单"),
			tplTaskList("完成接口契约与数据模型评审", "实现核心逻辑并补齐单测覆盖", "回归验证并发布上线"),
		},
	}
}
