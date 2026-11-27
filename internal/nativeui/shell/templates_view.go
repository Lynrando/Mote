package shell

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func (a *App) renderTemplatesView(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	filtered := make([]model.Template, 0, len(snap.Templates))
	for _, tpl := range snap.Templates {
		if tpl.DeletedAt != nil {
			continue
		}
		switch a.tplScopeFilter {
		case "note":
			if tpl.Scope != "note" && tpl.Scope != "any" {
				continue
			}
		case "database":
			if tpl.Scope != "database" && tpl.Scope != "any" {
				continue
			}
		}
		filtered = append(filtered, tpl)
	}

	ui.Scroll(c).Key("tpl-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 32, 48, 32).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(1080).Gap(20).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.End).Justify(ui.SpaceBetween).Gap(12).Wrap().Children(func() {
					ui.Column(c).Gap(3).Children(func() {
						ui.Text(c, "模板").FontSize(26).FontWeight(600).TextColor(pal.Text)
						ui.Text(c, "支持 {{date}}、{{time}}、{{datetime}}、{{weekday}} 动态变量展开，亦可将任意笔记存为模板").
							FontSize(12.5).TextColor(pal.TextTertiary)
					})

					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						filterIdx := 0
						switch a.tplScopeFilter {
						case "note":
							filterIdx = 1
						case "database":
							filterIdx = 2
						}
						nextFilter := filterIdx
						action.Segmented(c.Key("tpl-scope-filter"), &nextFilter, []string{"全部", "笔记模板", "数据库模板"}, action.SegmentedProps{
							Size: lobetheme.Small,
						})
						if nextFilter != filterIdx {
							switch nextFilter {
							case 1:
								a.tplScopeFilter = "note"
							case 2:
								a.tplScopeFilter = "database"
							default:
								a.tplScopeFilter = ""
							}
						}

						if action.Button(c.Key("tpl-create-btn"), "+ 新建模板", action.ButtonProps{
							Variant: action.Primary,
							Size:    lobetheme.Small,
						}).Clicked() {
							a.openCreateTemplateModal()
						}
					})
				})

				if len(filtered) == 0 {
					display.Empty(c.Key("tpl-empty"), display.EmptyProps{
						Icon:        lucide.LayoutTemplate(),
						Title:       "暂无匹配模板",
						Description: "可以新建自定义模板，或在任意笔记右上角菜单选择「存为模板」。",
					})
					return
				}

				ui.Row(c).Key("tpl-grid").FillWidth().Gap(16).Wrap().AlignItems(ui.Start).Children(func() {
					for _, tpl := range filtered {
						a.renderTemplateCard(c, pal, tpl, snap.Database != nil)
					}
				})
			})
		})
	})
}

func templateScopeBadge(scope string) string {
	switch scope {
	case "note":
		return "笔记"
	case "database":
		return "数据库"
	default:
		return "通用"
	}
}

func (a *App) renderTemplateCard(c *ui.Context, pal theme.Palette, tpl model.Template, hasDB bool) {
	t := tpl
	card := ui.Column(c).Key("tpl-card-"+t.ID).
		Width(332).
		MinHeight(192).
		Padding(16).
		Radius(12).
		Gap(10).
		Background(pal.BgContainer).
		Border(0.75, pal.Border)

	if card.Hovered() {
		card.Border(1, pal.Primary.Alpha(0.5))
	}

	card.Children(func() {
		// Header: icon + name + scope badge + edit/delete
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			iconText := strings.TrimSpace(t.Icon)
			if iconText != "" {
				ui.Text(c, iconText).FontSize(18)
			} else {
				display.Icon(c, lucide.LayoutTemplate(), display.IconProps{Size: display.IconMiddle}).TextColor(pal.Primary)
			}
			ui.Text(c, t.Name).FontSize(15).FontWeight(600).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()
			display.Tag(c, templateScopeBadge(t.Scope), display.TagProps{
				Variant: display.TagFilled,
				Size:    lobetheme.Small,
			})
		})

		desc := strings.TrimSpace(t.Description)
		if desc == "" {
			_, ex, _, _ := tiptap.ExtractProjection(t.ContentJSON)
			desc = truncateRunes(ex, 80)
		}
		if desc == "" {
			desc = "无描述"
		}
		ui.Text(c, desc).FontSize(12.5).LineHeight(1.5).TextColor(pal.TextSecondary).Grow(1)

		if len(t.Tags) > 0 {
			ui.Row(c).FillWidth().Gap(4).Wrap().Children(func() {
				for idx, tg := range t.Tags {
					display.Tag(c.Key(fmt.Sprintf("tpl-tg-%s-%d", t.ID, idx)), "#"+tg, display.TagProps{
						Variant: display.TagFilled,
						Size:    lobetheme.Small,
					})
				}
			})
		}

		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Padding(4, 0, 0, 0).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if action.Button(c.Key("tpl-use-"+t.ID), "从模板创建", action.ButtonProps{
					Variant: action.Primary,
					Size:    lobetheme.Small,
				}).Clicked() {
					target := "note"
					if t.Scope == "database" && hasDB {
						target = "database"
					}
					a.instantiateTemplateAndOpen(t.ID, target)
				}
				if hasDB && t.Scope == "any" {
					if action.Button(c.Key("tpl-use-db-"+t.ID), "建入数据表", action.ButtonProps{
						Variant: action.Default,
						Size:    lobetheme.Small,
					}).Clicked() {
						a.instantiateTemplateAndOpen(t.ID, "database")
					}
				}
			})

			ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
				if action.ActionIcon(c.Key("tpl-edit-"+t.ID), lucide.Pencil(), action.ActionIconProps{
					Size:  lobetheme.Small,
					Title: "编辑模板",
				}).Clicked() {
					a.openEditTemplateModal(t)
				}
				if action.ActionIcon(c.Key("tpl-del-"+t.ID), lucide.Trash2(), action.ActionIconProps{
					Size:   lobetheme.Small,
					Danger: true,
					Title:  "删除模板",
				}).Clicked() {
					a.deleteTemplateNow(t.ID)
				}
			})
		})
	})
}

func (a *App) instantiateTemplateAndOpen(tplID, target string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.flushActiveWork()
	created, err := ops.InstantiateTemplate(context.Background(), tplID, noteops.InstantiateTemplateInput{
		Target: target,
	})
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "从模板创建失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.loadNoteDetailIntoEditor(created)
	a.st.Navigate(state.NavTarget{Kind: state.NavNote, ID: created.ID})
	a.lastNavTarget = state.NavTarget{Kind: state.NavNote, ID: created.ID}
	a.pushToast(feedback.ToastProps{Title: "已从模板创建文档", Description: created.Title, Type: feedback.ToastSuccess})
}

func (a *App) openCreateTemplateModal() {
	a.tplEditID = ""
	a.tplName = ""
	a.tplIcon = "📝"
	a.tplDesc = ""
	a.tplScope = "any"
	a.tplTitlePat = "{{date}} "
	a.tplContent = "## 背景\n\n## 要点\n- "
	a.tplTags = ""
	a.tplModalOpen = true
	a.st.Invalidate()
}

func (a *App) openEditTemplateModal(tpl model.Template) {
	a.tplEditID = tpl.ID
	a.tplName = tpl.Name
	a.tplIcon = tpl.Icon
	a.tplDesc = tpl.Description
	a.tplScope = tpl.Scope
	if a.tplScope == "" {
		a.tplScope = "any"
	}
	a.tplTitlePat = tpl.TitlePattern
	a.tplContent = tiptap.DocToMarkdown(tpl.ContentJSON)
	a.tplTags = strings.Join(tpl.Tags, ", ")
	a.tplModalOpen = true
	a.st.Invalidate()
}

func (a *App) deleteTemplateNow(tplID string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteTemplate(context.Background(), tplID, false); err != nil {
		a.pushToast(feedback.ToastProps{Title: "删除模板失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "已删除模板", Type: feedback.ToastInfo})
}

func (a *App) renderTemplateEditModal(c *ui.Context, pal theme.Palette) {
	if !a.tplModalOpen {
		return
	}
	modalTitle := "新建模板"
	okText := "创建模板"
	if a.tplEditID != "" {
		modalTitle = "编辑模板"
		okText = "保存修改"
	}

	confirmed := feedback.Modal(c.Key("tpl-edit-modal"), &a.tplModalOpen, feedback.ModalProps{
		Title:      modalTitle,
		Width:      560,
		OkText:     okText,
		CancelText: "取消",
	}, func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			ui.Row(c).FillWidth().Gap(8).Children(func() {
				ui.Column(c).Width(72).Gap(4).Children(func() {
					ui.Text(c, "图标").FontSize(12).TextColor(pal.TextSecondary)
					field.Input(c.Key("tpl-f-icon"), &a.tplIcon, field.InputProps{Placeholder: "📝"})
				})
				ui.Column(c).Grow(1).Gap(4).Children(func() {
					ui.Text(c, "模板名称").FontSize(12).TextColor(pal.TextSecondary)
					field.Input(c.Key("tpl-f-name"), &a.tplName, field.InputProps{Placeholder: "例如：周报、项目复盘"})
				})
			})

			ui.Row(c).FillWidth().Gap(8).Children(func() {
				ui.Column(c).Grow(1).Gap(4).Children(func() {
					ui.Text(c, "标题模板（支持 {{date}} / {{weekday}}）").FontSize(12).TextColor(pal.TextSecondary)
					field.Input(c.Key("tpl-f-titlepat"), &a.tplTitlePat, field.InputProps{Placeholder: "{{date}} 会议纪要"})
				})
				ui.Column(c).Width(150).Gap(4).Children(func() {
					ui.Text(c, "适用范围").FontSize(12).TextColor(pal.TextSecondary)
					field.Select(c.Key("tpl-f-scope"), &a.tplScope, field.SelectProps{
						Options: []field.SelectOption{
							{Value: "any", Label: "通用"},
							{Value: "note", Label: "仅笔记"},
							{Value: "database", Label: "仅数据库"},
						},
					})
				})
			})

			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "简介").FontSize(12).TextColor(pal.TextSecondary)
				field.Input(c.Key("tpl-f-desc"), &a.tplDesc, field.InputProps{Placeholder: "简短说明用途…"})
			})

			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "默认标签（逗号分隔）").FontSize(12).TextColor(pal.TextSecondary)
				field.Input(c.Key("tpl-f-tags"), &a.tplTags, field.InputProps{Placeholder: "会议, 工作"})
			})

			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "模板正文（Markdown）").FontSize(12).TextColor(pal.TextSecondary)
				field.TextArea(c.Key("tpl-f-content"), &a.tplContent, field.TextAreaProps{
					Placeholder: "## 议题\n- ",
					MinRows:     5,
					MaxRows:     10,
				})
			})
		})
	})

	if confirmed {
		a.submitTemplateModal()
	}
}

func (a *App) submitTemplateModal() {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	name := strings.TrimSpace(a.tplName)
	if name == "" {
		a.pushToast(feedback.ToastProps{Title: "请输入模板名称", Type: feedback.ToastWarning})
		return
	}
	var tags []string
	for _, raw := range strings.Split(a.tplTags, ",") {
		if t := strings.TrimSpace(raw); t != "" {
			tags = append(tags, t)
		}
	}

	if a.tplEditID == "" {
		_, err := ops.CreateTemplate(context.Background(), noteops.CreateTemplateInput{
			Name:         name,
			Icon:         strings.TrimSpace(a.tplIcon),
			Description:  strings.TrimSpace(a.tplDesc),
			Scope:        a.tplScope,
			TitlePattern: strings.TrimSpace(a.tplTitlePat),
			Content:      a.tplContent,
			Tags:         &tags,
		})
		if err != nil {
			a.pushToast(feedback.ToastProps{Title: "创建模板失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		a.pushToast(feedback.ToastProps{Title: "模板已创建", Description: name, Type: feedback.ToastSuccess})
	} else {
		icon := strings.TrimSpace(a.tplIcon)
		desc := strings.TrimSpace(a.tplDesc)
		scope := a.tplScope
		pat := strings.TrimSpace(a.tplTitlePat)
		content := a.tplContent
		_, err := ops.UpdateTemplate(context.Background(), a.tplEditID, noteops.UpdateTemplateInput{
			Name:         &name,
			Icon:         &icon,
			Description:  &desc,
			Scope:        &scope,
			TitlePattern: &pat,
			Content:      &content,
			Tags:         &tags,
		})
		if err != nil {
			a.pushToast(feedback.ToastProps{Title: "更新模板失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		a.pushToast(feedback.ToastProps{Title: "模板已更新", Description: name, Type: feedback.ToastSuccess})
	}
	a.tplModalOpen = false
	_ = a.st.Refresh(context.Background())
}

func (a *App) openSaveAsTemplateModal() {
	if _, active := a.currentActiveNote(); active == nil {
		return
	}
	a.flushActiveNote()
	title := strings.TrimSpace(a.noteTitle)
	if title == "" {
		title = "未命名模板"
	}
	a.saveAsTplName = title
	a.saveAsTplDesc = ""
	a.saveAsTplScope = "any"
	a.saveAsTplTitlePat = title
	a.saveAsTplOpen = true
	a.st.Invalidate()
}

func (a *App) renderSaveAsTemplateModal(c *ui.Context, pal theme.Palette) {
	_, active := a.currentActiveNote()
	if !a.saveAsTplOpen || active == nil {
		return
	}
	confirmed := feedback.Modal(c.Key("save-as-tpl-modal"), &a.saveAsTplOpen, feedback.ModalProps{
		Title:      "将当前笔记存为模板",
		Width:      460,
		OkText:     "保存为模板",
		CancelText: "取消",
	}, func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "模板名称").FontSize(12).TextColor(pal.TextSecondary)
				field.Input(c.Key("sat-name"), &a.saveAsTplName, field.InputProps{Placeholder: "模板名称"})
			})
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "标题模板（支持 {{date}} 等变量）").FontSize(12).TextColor(pal.TextSecondary)
				field.Input(c.Key("sat-titlepat"), &a.saveAsTplTitlePat, field.InputProps{Placeholder: "{{date}} 笔记"})
			})
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "适用范围").FontSize(12).TextColor(pal.TextSecondary)
				field.Select(c.Key("sat-scope"), &a.saveAsTplScope, field.SelectProps{
					Options: []field.SelectOption{
						{Value: "any", Label: "通用"},
						{Value: "note", Label: "笔记"},
						{Value: "database", Label: "数据库"},
					},
				})
			})
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "简介（可选）").FontSize(12).TextColor(pal.TextSecondary)
				field.Input(c.Key("sat-desc"), &a.saveAsTplDesc, field.InputProps{Placeholder: "简短说明…"})
			})
		})
	})

	if confirmed {
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		_, err := ops.CreateTemplate(context.Background(), noteops.CreateTemplateInput{
			FromNoteID:   active.ID,
			Name:         strings.TrimSpace(a.saveAsTplName),
			Description:  strings.TrimSpace(a.saveAsTplDesc),
			Scope:        a.saveAsTplScope,
			TitlePattern: strings.TrimSpace(a.saveAsTplTitlePat),
		})
		if err != nil {
			a.pushToast(feedback.ToastProps{Title: "存为模板失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		a.saveAsTplOpen = false
		_ = a.st.Refresh(context.Background())
		a.pushToast(feedback.ToastProps{Title: "已保存为模板", Description: a.saveAsTplName, Type: feedback.ToastSuccess})
	}
}
