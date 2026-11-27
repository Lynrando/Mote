package gallery

import (
	"fmt"
	"unicode/utf8"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// ---- Shared layout helpers ----

func sid(scope, name string) string {
	return scope + ":" + name
}

func bodyText(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).
		SingleLine().
		Font(theme.UIFamily()).
		FontSize(design.TextSM).
		FixedLineHeight(design.TextSMLine).
		TextColor(design.ColorForeground())
}

func faintText(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).
		SingleLine().
		Font(theme.UIFamily()).
		FontSize(design.TextSM).
		FixedLineHeight(design.TextSMLine).
		TextColor(design.ColorPlaceholder())
}

func smallText(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).
		SingleLine().
		Font(theme.UIFamily()).
		FontSize(design.TextXS).
		FixedLineHeight(design.TextXSLine).
		TextColor(design.ColorMutedForeground())
}

func monoSmall(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).
		SingleLine().
		Font(theme.MonoFamily()).
		FontSize(11).
		FixedLineHeight(15).
		TextColor(design.ColorMutedForeground())
}

func wrapRow(c *ui.Context, fn func(c *ui.Context)) ui.Element {
	return ui.Row(c).
		FillWidth().
		Wrap().
		AlignItems(ui.Start).
		Gap(24).
		Children(func() { fn(c) })
}

func showcaseItem(c *ui.Context, caption string, fn func(c *ui.Context)) ui.Element {
	return ui.Column(c).
		AlignItems(ui.Start).
		Gap(8).
		Shrink(0).
		Children(func() {
			fn(c)
			ui.Text(c, caption).
				Font(theme.UIFamily()).
				FontSize(11).
				FixedLineHeight(15).
				TextColor(design.ColorMutedForeground())
		})
}

func sectionGroup(c *ui.Context, title string, fn func(c *ui.Context)) ui.Element {
	return ui.Column(c).
		FillWidth().
		Gap(14).
		Children(func() {
			ui.Text(c, title).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FixedLineHeight(design.TextXSLine).
				TextColor(design.ColorMutedForeground())
			fn(c)
		})
}

func twoSections(c *ui.Context, liveFn, stillFn func(c *ui.Context)) {
	ui.Column(c).
		FillWidth().
		Gap(32).
		Children(func() {
			sectionGroup(c, "可操作", liveFn)
			sectionGroup(c, "状态对照", stillFn)
		})
}

// dropMenu renders a trigger button/field and, when active in g.open, floats its
// menu inside a ui.Overlay anchored beneath the trigger with a click-outside backdrop.
func dropMenu(
	g *Gallery,
	c *ui.Context,
	scope, key string,
	triggerFn func(open bool, toggle func()) ui.Element,
	menuFn func(c *ui.Context) ui.Element,
) {
	fullKey := sid(scope, key)
	open := g.open == fullKey
	toggle := func() {
		if g.open == fullKey {
			g.open = ""
		} else {
			g.open = fullKey
		}
	}
	triggerEl := triggerFn(open, toggle)
	if !open {
		return
	}
	dark := theme.Dark()
	ui.Overlay(c, func() {
		ui.Box(c).
			Key("dropdown-backdrop").
			Absolute().
			Top(0).
			Right(0).
			Bottom(0).
			Left(0).
			ZIndex(1).
			OnClick(func() { g.open = "" })

		theme.WithDark(dark, func() {
			pop := menuFn(c)
			pop.AttachTo(triggerEl, ui.AnchorBottomLeft, ui.AnchorTopLeft).
				AttachEdgeMargin(design.MenuEdge).
				Margin(design.MenuSideOffset, 0, 0, 0).
				ZIndex(2).
				OnClick(func() {})
		})
	})
}

type choiceItem struct {
	icon  string
	label string
}

var (
	fieldTypes = []choiceItem{
		{icon: "ft-text", label: "文本"},
		{icon: "ft-select", label: "单选"},
		{icon: "ft-multi", label: "多选"},
		{icon: "ft-number", label: "数字"},
		{icon: "ft-date", label: "日期"},
		{icon: "ft-check", label: "复选框"},
	}
	filterOps = []string{"是", "不是", "包含", "不包含", "为空", "不为空"}
	chipNames = [10]string{"蓝", "绿", "黄", "橙", "红", "粉", "紫", "青", "天蓝", "灰"}
)

func renderChoicePopover(g *Gallery, c *ui.Context, scope, pickKey string, items []choiceItem, w float32) ui.Element {
	return design.NewPopover(sid(scope, "menu:"+pickKey)).
		Menu().
		Width(w).
		Render(c, func(c *ui.Context) {
			for i, it := range items {
				idx := i
				mi := design.NewMenuItem(sid(scope, fmt.Sprintf("opt:%s:%d", pickKey, idx))).
					Label(it.label).
					Checked(g.at(pickKey) == idx).
					OnClick(func() {
						g.setAt(pickKey, idx)
						g.open = ""
					})
				if it.icon != "" {
					mi.Icon(it.icon)
				}
				mi.Render(c)
			}
		})
}

// ---- Page 1: 按钮 ----

func pageButtons(g *Gallery, c *ui.Context, scope string, _ bool) {
	geo := design.GeoOf()

	renderVariants := func(c *ui.Context, sz design.ButtonSize, tag string) {
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
			design.PrimaryButton(sid(scope, tag+"-pri")).Size(sz).Label("确定").OnClick(func() { g.say("点了「确定」") }).Render(c)
			design.OutlineButton(sid(scope, tag+"-out")).Size(sz).Label("取消").OnClick(func() { g.say("点了「取消」") }).Render(c)
			design.SecondaryButton(sid(scope, tag+"-sec")).Size(sz).Label("次要").OnClick(func() { g.say("点了「次要」") }).Render(c)
			design.GhostButton(sid(scope, tag+"-gho")).Size(sz).Icon("plus").Label("添加").OnClick(func() { g.say("点了「添加」") }).Render(c)
			design.DestructiveButton(sid(scope, tag+"-dst")).Size(sz).Label("删除").OnClick(func() { g.say("点了「删除」") }).Render(c)
			design.LinkButton(sid(scope, tag+"-lnk")).Size(sz).Label("了解更多").OnClick(func() { g.say("点了「了解更多」") }).Render(c)
		})
	}

	live := func(c *ui.Context) {
		ui.Column(c).FillWidth().Gap(20).Children(func() {
			showcaseItem(c, "Lg 40 高（主要 / 描边 / 次要 / 文字 / 危险 / 链接）", func(c *ui.Context) {
				renderVariants(c, design.ButtonLg, "bl")
			})
			showcaseItem(c, fmt.Sprintf("默认 %.0f 高", geo.ButtonH), func(c *ui.Context) {
				renderVariants(c, design.ButtonDefault, "bd")
			})
			showcaseItem(c, fmt.Sprintf("Sm %.0f 高", geo.ButtonSmH), func(c *ui.Context) {
				renderVariants(c, design.ButtonSm, "bs")
			})
			showcaseItem(c, fmt.Sprintf("Tool %.0f 高", geo.ToolH), func(c *ui.Context) {
				renderVariants(c, design.ButtonTool, "bt")
			})
			showcaseItem(c, "Xs 24 高（text-xs，图标 12）", func(c *ui.Context) {
				renderVariants(c, design.ButtonXs, "bxs")
			})

			showcaseItem(c, "图标按钮 · icon-lg 40 / icon 36 / icon-sm 32 / 工具栏 28 / icon-xs 24", func(c *ui.Context) {
				sizes := []design.ButtonSize{design.ButtonLg, design.ButtonDefault, design.ButtonSm, design.ButtonTool, design.ButtonXs}
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					for i, sz := range sizes {
						design.OutlineButton(sid(scope, fmt.Sprintf("bis-%d", i))).
							Size(sz).
							Icon("plus").
							OnClick(func() { g.say("点了「图标按钮」") }).
							Render(c)
					}
				})
			})

			wrapRow(c, func(c *ui.Context) {
				showcaseItem(c, fmt.Sprintf("图标按钮 · 工具栏 %.0f 高", geo.ToolH), func(c *ui.Context) {
					ui.Row(c).Gap(4).Children(func() {
						design.GhostButton(sid(scope, "bi-undo")).Icon("undo").OnClick(func() { g.say("点了「撤销」") }).Render(c)
						design.GhostButton(sid(scope, "bi-redo")).Icon("redo").OnClick(func() { g.say("点了「重做」") }).Render(c)
						design.GhostButton(sid(scope, "bi-search")).Icon("search").OnClick(func() { g.say("点了「搜索」") }).Render(c)
						design.GhostButton(sid(scope, "bi-more")).Icon("ellipsis").OnClick(func() { g.say("点了「更多」") }).Render(c)
					})
				})

				showcaseItem(c, "小图标按钮 24（翻页、✕）", func(c *ui.Context) {
					ui.Row(c).Gap(4).Children(func() {
						design.GhostButton(sid(scope, "bx-prev")).Size(design.ButtonXs).Icon("chevron-left").OnClick(func() { g.say("点了「上一个」") }).Render(c)
						design.GhostButton(sid(scope, "bx-next")).Size(design.ButtonXs).Icon("chevron-right").OnClick(func() { g.say("点了「下一个」") }).Render(c)
						design.GhostButton(sid(scope, "bx-close")).Size(design.ButtonXs).Icon("x").OnClick(func() { g.say("点了「关闭」") }).Render(c)
					})
				})

				n := g.at("tool-count")
				toolLabel := "筛选"
				if n > 0 {
					toolLabel = fmt.Sprintf("筛选 %d", n)
				}
				showcaseItem(c, "工具按钮（点一下加一）", func(c *ui.Context) {
					design.GhostButton(sid(scope, "b-tool")).
						Icon("text-search").
						Label(toolLabel).
						Selected(n > 0).
						OnClick(func() {
							g.setAt("tool-count", (g.at("tool-count")+1)%4)
							g.clicks++
						}).
						Render(c)
				})

				showcaseItem(c, "在用 / 不在用（点一下切换）", func(c *ui.Context) {
					design.GhostButton(sid(scope, "b-sel")).
						Icon("view-settings").
						Label("字段配置").
						Selected(g.is("bsel")).
						OnClick(func() {
							g.flip("bsel")
							g.clicks++
						}).
						Render(c)
				})

				showcaseItem(c, "带下拉", func(c *ui.Context) {
					design.OutlineButton(sid(scope, "b-dd")).
						Label("排序").
						IconEnd("chevron-down").
						OnClick(func() { g.say("点了「排序」") }).
						Render(c)
				})
			})
		})
	}

	still := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "悬停（主要 / 描边 / 次要 / 文字 / 危险 / 链接）", func(c *ui.Context) {
				ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
					design.PrimaryButton(sid(scope, "bh-pri")).Label("确定").HoverPreview(true).Render(c)
					design.OutlineButton(sid(scope, "bh-out")).Label("取消").HoverPreview(true).Render(c)
					design.SecondaryButton(sid(scope, "bh-sec")).Label("次要").HoverPreview(true).Render(c)
					design.GhostButton(sid(scope, "bh-gho")).Size(design.ButtonDefault).Icon("plus").Label("添加").HoverPreview(true).Render(c)
					design.DestructiveButton(sid(scope, "bh-dst")).Label("删除").HoverPreview(true).Render(c)
					design.LinkButton(sid(scope, "bh-lnk")).Label("了解更多").HoverPreview(true).Render(c)
				})
			})

			showcaseItem(c, "文字按钮 · 悬停 / 在用（Toggle 按下、菜单展开）", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					design.GhostButton(sid(scope, "bh-g1")).Icon("view-settings").Label("字段配置").HoverPreview(true).Render(c)
					design.GhostButton(sid(scope, "bh-g2")).Icon("view-settings").Label("字段配置").Selected(true).Render(c)
					design.OutlineButton(sid(scope, "bh-o3")).Label("排序").IconEnd("chevron-down").Selected(true).Render(c)
				})
			})

			showcaseItem(c, "弹层上的文字按钮 · 悬停 / 在用（深色 InRaised 提一档）", func(c *ui.Context) {
				design.NewPopover(sid(scope, "bpop")).Padded().Render(c, func(c *ui.Context) {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						design.GhostButton(sid(scope, "bp-hov")).Icon("view-settings").Label("悬停").HoverPreview(true).Render(c)
						design.GhostButton(sid(scope, "bp-sel")).Icon("view-settings").Label("在用").Selected(true).Render(c)
					})
				})
			})

			showcaseItem(c, "不可用", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					design.PrimaryButton(sid(scope, "bx-pri")).Label("确定").Disabled(true).Render(c)
					design.OutlineButton(sid(scope, "bx-out")).Label("取消").Disabled(true).Render(c)
					design.SecondaryButton(sid(scope, "bx-sec")).Label("次要").Disabled(true).Render(c)
					design.GhostButton(sid(scope, "bx-gho")).Size(design.ButtonDefault).Icon("plus").Label("添加").Disabled(true).Render(c)
					design.DestructiveButton(sid(scope, "bx-dst")).Label("删除").Disabled(true).Render(c)
				})
			})
		})
	}

	twoSections(c, live, still)
}

// ---- Page 2: 输入 ----

func renderMirrorField(c *ui.Context, id string, sz design.FieldSize, leading, text, placeholder string, w float32) {
	design.NewField(id).Size(sz).LeadingIcon(leading).Width(w).Render(c, func(c *ui.Context) {
		if text != "" {
			bodyText(c, text)
		} else {
			faintText(c, placeholder)
		}
	})
}

func pageFields(g *Gallery, c *ui.Context, scope string, mirror bool) {
	geo := design.GeoOf()
	typed := utf8.RuneCountInString(g.inputTitle)

	live := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, fmt.Sprintf("Field（%d 个字）", typed), func(c *ui.Context) {
				if mirror {
					renderMirrorField(c, sid(scope, "in-title"), design.FieldDefault, "", g.inputTitle, "请输入标题", 220)
				} else {
					design.TextField(c, sid(scope, "in-title"), &g.inputTitle, "请输入标题", design.WithFieldWidth(220))
				}
			})

			showcaseItem(c, fmt.Sprintf("Field · Sm %.0f 高（搜索框）", geo.FieldSmH), func(c *ui.Context) {
				if mirror {
					renderMirrorField(c, sid(scope, "in-search"), design.FieldSm, "search", g.inputSearch, "查找或创建选项", 220)
				} else {
					design.TextField(c, sid(scope, "in-search"), &g.inputSearch, "查找或创建选项",
						design.WithFieldSize(design.FieldSm),
						design.WithLeadingIcon("search"),
						design.WithFieldWidth(220),
					)
				}
			})

			showcaseItem(c, "Select（点开选择字段类型）", func(c *ui.Context) {
				cur := fieldTypes[g.at("type")%len(fieldTypes)]
				dropMenu(g, c, scope, "select-type",
					func(open bool, toggle func()) ui.Element {
						return design.SelectField(sid(scope, "sel-type")).
							Width(220).
							Open(open).
							Focused(open).
							OnClick(toggle).
							Render(c, func(c *ui.Context) {
								design.Icon(c, cur.icon, 16, design.ColorMutedForeground())
								bodyText(c, cur.label)
							})
					},
					func(c *ui.Context) ui.Element {
						return renderChoicePopover(g, c, scope, "type", fieldTypes, 220)
					},
				)
			})

			showcaseItem(c, fmt.Sprintf("Select · Sm %.0f 高（运算符）", geo.FieldSmH), func(c *ui.Context) {
				opItems := make([]choiceItem, len(filterOps))
				for i, s := range filterOps {
					opItems[i] = choiceItem{label: s}
				}
				curOp := filterOps[g.at("op")%len(filterOps)]
				dropMenu(g, c, scope, "select-op",
					func(open bool, toggle func()) ui.Element {
						return design.SelectValueField(sid(scope, "sel-op"), curOp).
							Width(140).
							Open(open).
							Focused(open).
							OnClick(toggle).
							Render(c, nil)
					},
					func(c *ui.Context) ui.Element {
						return renderChoicePopover(g, c, scope, "op", opItems, 160)
					},
				)
			})

			showcaseItem(c, "Textarea（多行公式）", func(c *ui.Context) {
				if mirror {
					design.NewTextarea(sid(scope, "in-area")).Width(300).Height(76).Render(c, func(c *ui.Context) {
						ui.Text(c, g.inputArea).
							Font(theme.UIFamily()).
							FontSize(design.TextSM).
							FixedLineHeight(design.TextSMLine).
							TextColor(design.ColorForeground())
					})
				} else {
					design.TextAreaField(c, sid(scope, "in-area"), &g.inputArea, "输入公式或正文…",
						design.WithFieldWidth(300),
						design.WithFieldHeight(76),
					)
				}
			})

			showcaseItem(c, "Label + Field + MutedLabel", func(c *ui.Context) {
				ui.Column(c).Width(220).Gap(geo.LabelGap).Children(func() {
					design.Label(c, "文档标题")
					if mirror {
						renderMirrorField(c, sid(scope, "in-rename"), design.FieldDefault, "", g.inputRename, "文档标题", 220)
					} else {
						design.TextField(c, sid(scope, "in-rename"), &g.inputRename, "文档标题", design.WithFieldWidth(220))
					}
					design.MutedLabel(c, "在侧栏和标签页里显示")
				})
			})
		})
	}

	still := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "空", func(c *ui.Context) {
				design.NewField(sid(scope, "f-empty")).Width(220).Render(c, func(c *ui.Context) {
					faintText(c, "请输入标题")
				})
			})

			showcaseItem(c, "有值", func(c *ui.Context) {
				design.NewField(sid(scope, "f-val")).Width(220).Render(c, func(c *ui.Context) {
					bodyText(c, "Reading log")
				})
			})

			showcaseItem(c, "聚焦（蓝灰光环）", func(c *ui.Context) {
				design.NewField(sid(scope, "f-focus")).Focused(true).Width(220).Render(c, func(c *ui.Context) {
					bodyText(c, "Reading log")
					ui.Box(c).Size(1, 16).Background(design.ColorForeground()).Shrink(0)
				})
			})

			showcaseItem(c, "出错（红光环）", func(c *ui.Context) {
				design.NewField(sid(scope, "f-err")).Invalid(true).Width(220).Render(c, func(c *ui.Context) {
					bodyText(c, "Reading log")
				})
			})

			showcaseItem(c, "不可用", func(c *ui.Context) {
				design.NewField(sid(scope, "f-dis")).Disabled(true).Width(220).Render(c, func(c *ui.Context) {
					bodyText(c, "Reading log")
				})
			})

			showcaseItem(c, "Select · 展开", func(c *ui.Context) {
				design.SelectField(sid(scope, "f-sel-open")).Open(true).Focused(true).Width(220).Render(c, func(c *ui.Context) {
					design.Icon(c, "ft-text", 16, design.ColorMutedForeground())
					bodyText(c, "文本")
				})
			})

			showcaseItem(c, "Select · 不可用", func(c *ui.Context) {
				design.SelectField(sid(scope, "f-sel-dis")).Disabled(true).Width(220).Render(c, func(c *ui.Context) {
					bodyText(c, "文本")
				})
			})

			showcaseItem(c, "Textarea · 聚焦 / 出错 / 不可用", func(c *ui.Context) {
				ui.Row(c).Wrap().Gap(8).Children(func() {
					design.NewTextarea(sid(scope, "ta-foc")).Focused(true).Width(150).Render(c, func(c *ui.Context) {
						bodyText(c, "=SUM(A)")
					})
					design.NewTextarea(sid(scope, "ta-inv")).Invalid(true).Width(150).Render(c, func(c *ui.Context) {
						bodyText(c, "=ERR()")
					})
					design.NewTextarea(sid(scope, "ta-dis")).Disabled(true).Width(150).Render(c, func(c *ui.Context) {
						bodyText(c, "=SUM(A)")
					})
				})
			})

			showcaseItem(c, "Label · 正常 / 不可用 / 说明文字", func(c *ui.Context) {
				ui.Column(c).Gap(geo.LabelGap).Children(func() {
					design.Label(c, "正常标签")
					design.DisabledLabel(c, "不可用标签")
					design.MutedLabel(c, "用于表单控件下方的补充说明")
				})
			})
		})
	}

	twoSections(c, live, still)
}

// ---- Page 3: 选择控件 ----

func pageControls(g *Gallery, c *ui.Context, scope string, _ bool) {
	live := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "Checkbox", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					design.Checkbox(c, g.is("chk:0"),
						design.WithCheckboxID(sid(scope, "chk-0")),
						design.WithCheckboxOnClick(func() { g.flip("chk:0"); g.clicks++ }),
					).Label("复选框 1")
					design.Checkbox(c, g.is("chk:1"),
						design.WithCheckboxID(sid(scope, "chk-1")),
						design.WithCheckboxOnClick(func() { g.flip("chk:1"); g.clicks++ }),
					).Label("复选框 2")
				})
			})

			showcaseItem(c, "带文字", func(c *ui.Context) {
				ui.ButtonBase(c).
					Key(sid(scope, "chk-label")).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					AlignItems(ui.Center).
					Gap(8).
					Label("允许多选").
					OnClick(func() { g.flip("chk:2"); g.clicks++ }).
					Children(func() {
						design.Checkbox(c, g.is("chk:2"))
						bodyText(c, "允许多选")
					})
			})

			showcaseItem(c, "Radio", func(c *ui.Context) {
				opts := []string{"仅文本", "所有内容"}
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					for i, lbl := range opts {
						idx := i
						ui.ButtonBase(c).
							Key(sid(scope, fmt.Sprintf("rd-%d", idx))).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							AlignItems(ui.Center).
							Gap(8).
							Label(lbl).
							OnClick(func() { g.setAt("radio", idx); g.clicks++ }).
							Children(func() {
								design.Radio(c, g.at("radio") == idx)
								bodyText(c, lbl)
							})
					}
				})
			})

			showcaseItem(c, "Switch（150ms 滑动动画）", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					design.Switch(c, sid(scope, "sw-0"), g.is("sw:0"),
						design.WithSwitchOnChange(func(on bool) { g.setOn("sw:0", on); g.clicks++ }),
					).Label("开关 1")
					design.Switch(c, sid(scope, "sw-1"), g.is("sw:1"),
						design.WithSwitchOnChange(func(on bool) { g.setOn("sw:1", on); g.clicks++ }),
					).Label("开关 2")
				})
			})

			showcaseItem(c, "Segmented（两段）", func(c *ui.Context) {
				design.NewSegmented(sid(scope, "seg-2")).Width(200).
					Add(design.NewSegment(sid(scope, "seg-2-0"), "A → Z").Selected(g.at("seg:0") == 0).OnClick(func() { g.setAt("seg:0", 0); g.clicks++ })).
					Add(design.NewSegment(sid(scope, "seg-2-1"), "Z → A").Selected(g.at("seg:0") == 1).OnClick(func() { g.setAt("seg:0", 1); g.clicks++ })).
					Render(c)
			})

			showcaseItem(c, "Segmented（四段）", func(c *ui.Context) {
				labels := []string{"低", "中等", "高", "超高"}
				sg := design.NewSegmented(sid(scope, "seg-4")).Width(260)
				for i, lbl := range labels {
					idx := i
					sg.Add(design.NewSegment(sid(scope, fmt.Sprintf("seg-4-%d", idx)), lbl).
						Selected(g.at("seg:1") == idx).
						OnClick(func() { g.setAt("seg:1", idx); g.clicks++ }))
				}
				sg.Render(c)
			})

			showcaseItem(c, "Segmented（宫格 / 列表图标）", func(c *ui.Context) {
				design.NewSegmented(sid(scope, "seg-ic")).
					Add(design.NewSegment(sid(scope, "seg-ic-0"), "").Icon("view-grid").Selected(g.at("seg-ic") == 0).OnClick(func() { g.setAt("seg-ic", 0); g.clicks++ })).
					Add(design.NewSegment(sid(scope, "seg-ic-1"), "").Icon("view-list").Selected(g.at("seg-ic") == 1).OnClick(func() { g.setAt("seg-ic", 1); g.clicks++ })).
					Render(c)
			})

			showcaseItem(c, fmt.Sprintf("Swatch（10 色可点选 · 当前：%s）", chipNames[g.at("swatch")%10]), func(c *ui.Context) {
				ui.Row(c).Width(220).Wrap().Gap(8).Children(func() {
					for i := 0; i < 10; i++ {
						idx := i
						bg, fg := design.ChipColors(idx)
						on := g.at("swatch") == idx
						var checkFn func(c *ui.Context)
						if on {
							checkFn = func(c *ui.Context) {
								design.Icon(c, "check", 12, fg)
							}
						}
						design.Swatch(c, sid(scope, fmt.Sprintf("swatch-%d", idx)), bg, 22, on, func() {
							g.setAt("swatch", idx)
							g.clicks++
						}, checkFn).Label("色块 " + chipNames[idx])
					}
				})
			})

			showcaseItem(c, fmt.Sprintf("Slider（可点击拖动 · %d%%）", int(g.sliderVal*100+0.5)), func(c *ui.Context) {
				design.Slider(c, sid(scope, "sld-live"), g.sliderVal,
					design.WithSliderWidth(200),
					design.WithSliderStep(0.05),
					design.WithSliderOnChange(func(v float32) {
						g.sliderVal = v
					}),
				).Label("实时滑块")
			})
		})
	}

	still := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "Checkbox · 关 / 开 / 部分 / 不可用", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					design.Checkbox(c, false)
					design.Checkbox(c, true)
					design.Checkbox(c, false, design.WithPartial(true))
					design.Checkbox(c, true, design.WithCheckboxDisabled(true))
				})
			})

			showcaseItem(c, "Radio · 关 / 开 / 不可用", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					design.Radio(c, false)
					design.Radio(c, true)
					design.Radio(c, true, design.WithRadioDisabled(true))
				})
			})

			showcaseItem(c, "Switch · 关 / 开 / 不可用", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					design.Switch(c, "", false)
					design.Switch(c, "", true)
					design.Switch(c, "", true, design.WithSwitchDisabled(true))
				})
			})

			showcaseItem(c, "Slider · 0 / 40% / 混合 / 不可用", func(c *ui.Context) {
				ui.Column(c).Width(200).Gap(16).Children(func() {
					design.Slider(c, sid(scope, "sld-0"), 0)
					design.Slider(c, sid(scope, "sld-40"), 0.4)
					design.Slider(c, sid(scope, "sld-mix"), 0.7, design.WithSliderMixed(true))
					design.Slider(c, sid(scope, "sld-dis"), 0.6, design.WithSliderDisabled(true))
				})
			})

			showcaseItem(c, "Segmented · 单段不可用", func(c *ui.Context) {
				design.NewSegmented(sid(scope, "seg-dis")).Width(260).
					Add(design.NewSegment(sid(scope, "seg-dis-0"), "低").Selected(true)).
					Add(design.NewSegment(sid(scope, "seg-dis-1"), "中等")).
					Add(design.NewSegment(sid(scope, "seg-dis-2"), "高").Disabled(true)).
					Render(c)
			})
		})
	}

	twoSections(c, live, still)
}

// ---- Page 4: 标签 ----

var filterChipLabels = [3]string{"Status 是 Reading", "Pages > 300", "Author 不为空"}

func pageBadges(g *Gallery, c *ui.Context, scope string, _ bool) {
	live := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "Badge · 10 种选项色（点一下切换选中）", func(c *ui.Context) {
				ui.Row(c).Width(320).Wrap().Gap(6).Children(func() {
					for i, name := range chipNames {
						idx := i
						lbl := name
						if g.is(fmt.Sprintf("chip:%d", idx)) {
							lbl = name + " ✓"
						}
						design.ChipBadge(lbl, idx).
							ID(sid(scope, fmt.Sprintf("chip-%d", idx))).
							OnClick(func() {
								g.flip(fmt.Sprintf("chip:%d", idx))
								g.say(fmt.Sprintf("点了选项色「%s」", name))
							}).
							Render(c)
					}
				})
			})

			showcaseItem(c, "Badge · 可关闭筛选标签（点一下去掉）", func(c *ui.Context) {
				ui.Row(c).Width(360).Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
					for _, chipID := range g.chips {
						cid := chipID
						label := filterChipLabels[cid]
						design.NewBadge(label).
							ID(sid(scope, fmt.Sprintf("closable-%d", cid))).
							Closable().
							OnClick(func() {
								next := make([]int, 0, len(g.chips))
								for _, v := range g.chips {
									if v != cid {
										next = append(next, v)
									}
								}
								g.chips = next
								g.say("去掉了一个筛选条件")
							}).
							Render(c).
							Label(label)
					}
					if len(g.chips) == 0 {
						design.GhostButton(sid(scope, "chips-reset")).
							Icon("undo").
							Label("恢复").
							OnClick(func() {
								g.chips = []int{0, 1, 2}
								g.say("已恢复筛选标签")
							}).
							Render(c)
					}
				})
			})
		})
	}

	still := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "Badge · secondary / primary / outline / destructive", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					design.NewBadge("草稿").Render(c)
					design.PrimaryBadge("新").Render(c)
					design.OutlineBadge("只读").Render(c)
					design.DestructiveBadge("过期").Render(c)
				})
			})

			showcaseItem(c, "Badge · 可关闭（静止 / 悬停 ×）", func(c *ui.Context) {
				ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
					design.NewBadge("状态 · 进行中").Closable().Render(c)
					design.NewBadge("状态 · 悬停 ×").Closable().HoverPreview(true).Render(c)
					design.ChipBadge("标签 · 设计系统", 0).Closable().Render(c)
					design.ChipBadge("标签 · 悬停 ×", 0).Closable().HoverPreview(true).Render(c)
				})
			})

			showcaseItem(c, "Kbd · 单个按键", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					design.Kbd(c, "⌘")
					design.Kbd(c, "⇧")
					design.Kbd(c, "F")
				})
			})

			showcaseItem(c, "KbdGroup · 快捷键连按", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					design.KbdGroup(c, [][]string{{"⌘", "K"}, {"⌘", "S"}})
					design.KbdGroup(c, [][]string{{"⌘", "⇧", "P"}})
				})
			})
		})
	}

	twoSections(c, live, still)
}

// ---- Page 5: 菜单 ----

func pageMenus(g *Gallery, c *ui.Context, scope string, _ bool) {
	actItem := func(c *ui.Context, id, label string) *design.MenuItem {
		return design.NewMenuItem(sid(scope, id)).Label(label).OnClick(func() {
			g.open = ""
			g.say(fmt.Sprintf("点了「%s」", label))
		})
	}

	modeNames := []string{"编辑", "阅读"}
	modeDescs := []string{"随时修改文档内容", "只看，不会误改"}
	modeIcons := []string{"pen-line", "eye"}
	sortNames := []string{"最近查看", "最近修改", "名称"}

	live := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "「…」文档菜单（子菜单、快捷键、勾选、不可用、危险）", func(c *ui.Context) {
				dropMenu(g, c, scope, "menu-doc",
					func(open bool, toggle func()) ui.Element {
						return design.GhostButton(sid(scope, "doc-btn")).
							Icon("ellipsis").
							Selected(open).
							OnClick(toggle).
							Render(c).
							Label("文档菜单")
					},
					func(c *ui.Context) ui.Element {
						return design.NewPopover(sid(scope, "pop-doc")).Menu().Width(design.MenuWSM).Render(c, func(c *ui.Context) {
							actItem(c, "d1", "页面宽度").Icon("page-width").Submenu(true).Render(c)
							actItem(c, "d2", "查找和替换").Icon("search").Shortcut("⌘F").Render(c)
							design.MenuSeparator(c)
							design.NewMenuItem(sid(scope, "d3")).
								Icon("pin").
								Label("置顶").
								Checked(g.is("menu:pin")).
								OnClick(func() {
									g.flip("menu:pin")
									g.open = ""
									g.clicks++
								}).
								Render(c)
							actItem(c, "d4", "创建副本").Icon("copy").Shortcut("⌘D").Render(c)
							design.MenuSeparator(c)
							actItem(c, "d5", "下载为").Icon("download").Submenu(true).Render(c)
							design.NewMenuItem(sid(scope, "d6")).Icon("info").Label("文档信息").Disabled(true).Render(c)
							design.MenuSeparator(c)
							actItem(c, "d7", "删除").Icon("bin").Destructive(true).Render(c)
						})
					},
				)
			})

			showcaseItem(c, "新建菜单（图标与分组）", func(c *ui.Context) {
				dropMenu(g, c, scope, "menu-new",
					func(open bool, toggle func()) ui.Element {
						return design.OutlineButton(sid(scope, "new-btn")).
							Icon("plus").
							Label("新建").
							IconEnd("chevron-down").
							Selected(open).
							OnClick(toggle).
							Render(c)
					},
					func(c *ui.Context) ui.Element {
						return design.NewPopover(sid(scope, "pop-new")).Menu().Width(200).Render(c, func(c *ui.Context) {
							actItem(c, "n1", "文档").Icon("doc").Render(c)
							actItem(c, "n2", "画板").Icon("board").Render(c)
							actItem(c, "n3", "多维表格").Icon("doc-table").Render(c)
							design.MenuSeparator(c)
							actItem(c, "n4", "文件夹").Icon("folder").Render(c)
						})
					},
				)
			})

			showcaseItem(c, "排序菜单（标题、勾选、开关，选了不收起）", func(c *ui.Context) {
				dropMenu(g, c, scope, "menu-sort",
					func(open bool, toggle func()) ui.Element {
						return design.GhostButton(sid(scope, "sort-btn")).
							Icon("sort-down").
							Label("排序").
							Selected(open).
							OnClick(toggle).
							Render(c)
					},
					func(c *ui.Context) ui.Element {
						return design.NewPopover(sid(scope, "pop-sort")).Menu().Width(design.MenuWSM).Render(c, func(c *ui.Context) {
							design.MenuLabel(c, "排序方式")
							for i, s := range sortNames {
								idx := i
								design.NewMenuItem(sid(scope, fmt.Sprintf("sort-%d", idx))).
									Label(s).
									Checked(g.at("menu:sort") == idx).
									OnClick(func() {
										g.setAt("menu:sort", idx)
										g.clicks++
									}).
									Render(c)
							}
							design.MenuSeparator(c)
							design.NewMenuItem(sid(scope, "sort-folders")).
								Label("文件夹优先").
								Switch(g.is("menu:folders")).
								OnClick(func() {
									g.flip("menu:folders")
									g.clicks++
								}).
								Render(c)
						})
					},
				)
			})

			showcaseItem(c, "模式菜单（双行描述）", func(c *ui.Context) {
				curMode := modeNames[g.at("menu:mode")%len(modeNames)]
				dropMenu(g, c, scope, "menu-mode",
					func(open bool, toggle func()) ui.Element {
						return design.GhostButton(sid(scope, "mode-btn")).
							Label(curMode).
							IconEnd("chevron-down").
							Selected(open).
							OnClick(toggle).
							Render(c)
					},
					func(c *ui.Context) ui.Element {
						return design.NewPopover(sid(scope, "pop-mode")).Menu().Width(design.MenuWMD).Render(c, func(c *ui.Context) {
							for i := range modeNames {
								idx := i
								design.NewMenuItem(sid(scope, fmt.Sprintf("mode-%d", idx))).
									Icon(modeIcons[idx]).
									Label(modeNames[idx]).
									Description(modeDescs[idx]).
									Checked(g.at("menu:mode") == idx).
									OnClick(func() {
										g.setAt("menu:mode", idx)
										g.open = ""
										g.clicks++
									}).
									Render(c)
							}
						})
					},
				)
			})

			showcaseItem(c, "Popover.Padded（内边距浮层面板）", func(c *ui.Context) {
				dropMenu(g, c, scope, "menu-padded",
					func(open bool, toggle func()) ui.Element {
						return design.OutlineButton(sid(scope, "pad-btn")).
							Icon("view-settings").
							Label("视图选项").
							Selected(open).
							OnClick(toggle).
							Render(c)
					},
					func(c *ui.Context) ui.Element {
						return design.NewPopover(sid(scope, "pop-padded")).Padded().Width(design.MenuWMD).Render(c, func(c *ui.Context) {
							ui.Column(c).FillWidth().Gap(design.GeoOf().LabelGap).Children(func() {
								design.Label(c, "布局方式")
								design.NewSegmented(sid(scope, "pop-seg")).
									FillWidth().
									Add(design.NewSegment(sid(scope, "pop-seg:0"), "列表").
										Selected(g.at("menu:view") == 0).
										OnClick(func() { g.setAt("menu:view", 0); g.clicks++ })).
									Add(design.NewSegment(sid(scope, "pop-seg:1"), "卡片").
										Selected(g.at("menu:view") == 1).
										OnClick(func() { g.setAt("menu:view", 1); g.clicks++ })).
									Render(c)
							})
							ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
								bodyText(c, "显示字数统计")
								design.Switch(c, sid(scope, "pop-sw"), g.is("menu:words"), design.WithSwitchOnChange(func(on bool) {
									g.setOn("menu:words", on)
									g.clicks++
								}))
							})
						})
					},
				)
			})
		})
	}

	still := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "文档菜单（标题、高亮、缩进、勾选、子菜单、不可用、0.5pt 发丝线、危险）", func(c *ui.Context) {
				design.NewPopover(sid(scope, "s-doc")).Menu().Width(232).Render(c, func(c *ui.Context) {
					design.MenuLabel(c, "文档操作")
					design.NewMenuItem(sid(scope, "s-d1")).Icon("pen-line").Label("重命名").Shortcut("⌘R").Selected(true).Render(c)
					design.NewMenuItem(sid(scope, "s-d2")).Inset().Label("缩进的一项").Render(c)
					design.NewMenuItem(sid(scope, "s-d3")).Label("显示大纲").Checked(true).Render(c)
					design.NewMenuItem(sid(scope, "s-d4")).Icon("page-width").Label("页面宽度").Submenu(true).Render(c)
					design.NewMenuItem(sid(scope, "s-d5")).Icon("info").Label("文档信息").Disabled(true).Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem(sid(scope, "s-d6")).Icon("bin").Label("删除").Shortcut("⌫").Destructive(true).Render(c)
				})
			})

			showcaseItem(c, "危险项高亮态", func(c *ui.Context) {
				design.NewPopover(sid(scope, "s-danger")).Menu().Width(design.MenuWSM).Render(c, func(c *ui.Context) {
					design.NewMenuItem(sid(scope, "s-dg1")).Icon("copy").Label("创建副本").Shortcut("⌘D").Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem(sid(scope, "s-dg2")).Icon("bin").Label("删除").Shortcut("⌫").Destructive(true).Selected(true).Render(c)
				})
			})

			showcaseItem(c, "双行描述 + 开关行", func(c *ui.Context) {
				design.NewPopover(sid(scope, "s-desc")).Menu().Width(design.MenuWMD).Render(c, func(c *ui.Context) {
					design.NewMenuItem(sid(scope, "s-m0")).Icon("pen-line").Label("编辑").Description("随时修改文档内容").Checked(true).Render(c)
					design.NewMenuItem(sid(scope, "s-m1")).Icon("eye").Label("阅读").Description("只看，不会误改").Checked(false).Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem(sid(scope, "s-m2")).Label("自动保存").Switch(true).Render(c)
					design.NewMenuItem(sid(scope, "s-m3")).Label("专注模式").Switch(false).Render(c)
				})
			})

			showcaseItem(c, "Popover.Padded · 静态对照", func(c *ui.Context) {
				design.NewPopover(sid(scope, "s-pad")).Padded().Width(240).Render(c, func(c *ui.Context) {
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						design.Label(c, "页面宽度")
						design.MutedLabel(c, "控制阅读区左右留白与排版最大列宽。")
					})
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.GhostButton(sid(scope, "s-pad-g")).Size(design.ButtonSm).Label("重置").HoverPreview(true).Render(c)
						design.PrimaryButton(sid(scope, "s-pad-p")).Size(design.ButtonSm).Label("应用").Render(c)
					})
				})
			})
		})
	}

	twoSections(c, live, still)
}
