package gallery

import (
	"fmt"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// ---- Page 6: 对话框 ----

func renderActiveDialog(g *Gallery, c *ui.Context, which string) {
	closeDlg := func() { g.dialog = "" }
	design.Scrim(c, "gallery-scrim", closeDlg, func(c *ui.Context) {
		switch which {
		case "delete":
			design.NewAlertDialog("gallery-dlg-delete").
				Title("删除「周报」？").
				Description("文档会移到回收站，30 天内可以恢复。").
				OnEscape(g.handleEscape).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("dlg-del-cancel").Label("取消").OnClick(closeDlg).Render(c)
						design.DestructiveButton("dlg-del-ok").Label("删除").OnClick(func() {
							g.dialog = ""
							g.say("已将「周报」移到回收站（演示）")
						}).Render(c)
					})
				}).
				Render(c, nil)

		case "rename":
			design.NewDialog("gallery-dlg-rename").
				Title("重命名").
				Closable(closeDlg).
				OnEscape(g.handleEscape).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("dlg-ren-cancel").Label("取消").OnClick(closeDlg).Render(c)
						design.PrimaryButton("dlg-ren-ok").Label("确定").OnClick(func() {
							name := g.inputDialogName
							g.dialog = ""
							g.say(fmt.Sprintf("已重命名为「%s」", name))
						}).Render(c)
					})
				}).
				Render(c, func(c *ui.Context) {
					design.TextField(c, "dlg-ren-input", &g.inputDialogName, "文档标题")
				})

		default:
			geo := design.GeoOf()
			design.NewDialog("gallery-dlg-create").
				Width(420).
				Title("新建集合").
				Description("在当前工作区创建一个新的笔记集合。").
				Closable(closeDlg).
				OnEscape(g.handleEscape).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("dlg-cr-cancel").Label("取消").OnClick(closeDlg).Render(c)
						design.PrimaryButton("dlg-cr-ok").Label("创建").OnClick(func() {
							name := g.inputCollection
							g.dialog = ""
							g.say(fmt.Sprintf("已创建集合「%s」", name))
						}).Render(c)
					})
				}).
				Render(c, func(c *ui.Context) {
					ui.Column(c).FillWidth().Gap(geo.PopoverGap).Children(func() {
						ui.Column(c).FillWidth().Gap(geo.LabelGap).Children(func() {
							design.Label(c, "集合名称")
							design.TextField(c, "dlg-cr-input", &g.inputCollection, "请输入集合名称")
						})
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							bodyText(c, "固定在侧栏顶部")
							design.Switch(c, "dlg-cr-pin", g.is("dlg:pin"), design.WithSwitchOnChange(func(on bool) {
								g.setOn("dlg:pin", on)
							}))
						})
					})
				})
		}
	})
}

func pageDialogs(g *Gallery, c *ui.Context, scope string, _ bool) {
	openDialog := func(which string) func() {
		dark := theme.Dark()
		return func() {
			g.dialog = which
			g.dialogDark = dark
			g.open = ""
			g.clicks++
		}
	}

	live := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "AlertDialog · 危险确认（无 ×，点遮罩或 Esc 关闭）", func(c *ui.Context) {
				design.DestructiveButton(sid(scope, "open-delete")).
					Label("删除文档…").
					OnClick(openDialog("delete")).
					Render(c)
			})

			showcaseItem(c, "Dialog · 可关闭表单（重命名）", func(c *ui.Context) {
				design.OutlineButton(sid(scope, "open-rename")).
					Label("重命名…").
					OnClick(openDialog("rename")).
					Render(c)
			})

			showcaseItem(c, "Dialog · 带描述与开关表单", func(c *ui.Context) {
				design.PrimaryButton(sid(scope, "open-create")).
					Label("新建集合…").
					OnClick(openDialog("create")).
					Render(c)
			})
		})
	}

	still := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "AlertDialog · 确认结构（不带 ×，18pt 标题）", func(c *ui.Context) {
				design.NewAlertDialog(sid(scope, "s-dg-alert")).
					Width(400).
					Title("删除「周报」？").
					Description("文档会移到回收站，30 天内可以恢复。").
					Footer(func(c *ui.Context) {
						ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
							design.OutlineButton(sid(scope, "s-dga-n")).Label("取消").Render(c)
							design.DestructiveButton(sid(scope, "s-dga-y")).Label("删除").Render(c)
						})
					}).
					Render(c, nil)
			})

			showcaseItem(c, "Dialog · 表单结构（右上角带 ×，聚焦输入框）", func(c *ui.Context) {
				design.NewDialog(sid(scope, "s-dg-form")).
					Width(400).
					Title("重命名").
					Closable(func() {}).
					Footer(func(c *ui.Context) {
						ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
							design.OutlineButton(sid(scope, "s-dgf-n")).Label("取消").Render(c)
							design.PrimaryButton(sid(scope, "s-dgf-y")).Label("确定").Render(c)
						})
					}).
					Render(c, func(c *ui.Context) {
						design.NewField(sid(scope, "s-dgf-in")).Focused(true).Render(c, func(c *ui.Context) {
							bodyText(c, "周报 · 第 47 周")
						})
					})
			})
		})
	}

	twoSections(c, live, still)
}

// ---- Page 7: 卡片 ----

func pageCards(g *Gallery, c *ui.Context, scope string, _ bool) {
	themeOpts := []choiceItem{
		{icon: "monitor", label: "跟随系统"},
		{icon: "sun", label: "浅色"},
		{icon: "moon", label: "深色"},
	}

	live := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "Card + Item + Separator（macOS 设置分组卡片）", func(c *ui.Context) {
				design.Card(c, sid(scope, "card-settings"), func(c *ui.Context) {
					design.Item(c, "外观主题", "选择组件与文档界面的明暗风格", func(c *ui.Context) {
						cur := themeOpts[g.at("card:theme")%len(themeOpts)]
						dropMenu(g, c, scope, "card-theme",
							func(open bool, toggle func()) ui.Element {
								return design.SelectValueField(sid(scope, "card-theme-sel"), cur.label).
									Width(120).
									Open(open).
									Focused(open).
									OnClick(toggle).
									Render(c, nil)
							},
							func(c *ui.Context) ui.Element {
								return renderChoicePopover(g, c, scope, "card:theme", themeOpts, 156)
							},
						)
					})
					design.Separator(c)
					design.Item(c, "列表密度", "切换笔记列表的间距紧凑程度", func(c *ui.Context) {
						design.NewSegmented(sid(scope, "card-density")).Width(132).
							Add(design.NewSegment(sid(scope, "cd-0"), "紧凑").Selected(g.at("card:density") == 0).OnClick(func() { g.setAt("card:density", 0); g.clicks++ })).
							Add(design.NewSegment(sid(scope, "cd-1"), "舒适").Selected(g.at("card:density") == 1).OnClick(func() { g.setAt("card:density", 1); g.clicks++ })).
							Render(c)
					})
					design.Separator(c)
					design.Item(c, "拼写检查", "输入时在拼错的词下画波浪线", func(c *ui.Context) {
						design.Switch(c, sid(scope, "card-sw-0"), g.is("card-sw:0"), design.WithSwitchOnChange(func(on bool) {
							g.setOn("card-sw:0", on)
							g.clicks++
						})).Label("拼写检查")
					})
					design.Separator(c)
					design.Item(c, "自动配对括号", "输入左括号时补上右括号", func(c *ui.Context) {
						design.Switch(c, sid(scope, "card-sw-1"), g.is("card-sw:1"), design.WithSwitchOnChange(func(on bool) {
							g.setOn("card-sw:1", on)
							g.clicks++
						})).Label("自动配对括号")
					})
					design.Separator(c)
					design.Item(c, "本地备份", "将当前工作区导出为 ZIP 归档", func(c *ui.Context) {
						design.OutlineButton(sid(scope, "card-export")).
							Size(design.ButtonSm).
							Icon("download").
							Label("立即导出").
							OnClick(func() { g.say("已触发本地备份（演示）") }).
							Render(c)
					})
				}).Width(440)
			})

			showcaseItem(c, "ScrollArea · 限高菜单（Quiet 无轨道圆角滚动条）", func(c *ui.Context) {
				design.NewPopover(sid(scope, "sa-menu")).Menu().Fit(216).Width(204).Render(c, func(c *ui.Context) {
					for i := 0; i < 14; i++ {
						idx := i + 1
						design.NewMenuItem(sid(scope, fmt.Sprintf("sa-m-%d", idx))).
							Icon("doc").
							Label(fmt.Sprintf("第 %d 篇文档", idx)).
							OnClick(func() { g.say(fmt.Sprintf("打开了「第 %d 篇文档」", idx)) }).
							Render(c)
					}
				})
			})

			showcaseItem(c, "ScrollArea · 独立可滚列表区", func(c *ui.Context) {
				geo := design.GeoOf()
				box := ui.Scroll(c).
					Key(sid(scope, "sa-list")).
					Width(232).
					Height(216).
					Radius(geo.CardR).
					Background(design.ColorCard())
				design.ApplyShadows(box, design.ShadowFrame())
				design.ApplyScrollbar(box, geo.CardR)
				box.Children(func() {
					ui.Column(c).FillWidth().Padding(12, 16, 12, 14).Gap(8).Children(func() {
						for i := 1; i <= 18; i++ {
							bodyText(c, fmt.Sprintf("第 %02d 行笔记正文示例", i))
						}
					})
				})
			})
		})
	}

	still := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "Separator · 横向 / 纵向", func(c *ui.Context) {
				ui.Column(c).Width(200).Gap(12).Children(func() {
					bodyText(c, "上方区块")
					design.Separator(c)
					ui.Row(c).Height(20).AlignItems(ui.Center).Gap(12).Children(func() {
						bodyText(c, "左侧")
						design.VerticalSeparator(c)
						bodyText(c, "右侧")
					})
				})
			})
		})
	}

	twoSections(c, live, still)
}

// ---- Page 8: 提示 ----

const longToastSample = "已原位打开「我的笔记库（2019—2026 年的读书笔记、工作日志和旅行计划都在这里）」，以后在本地文件夹改的内容会直接同步显示在这里，在这里改的也会写回原来的文件"

func makeToastSample(g *Gallery, which int) *design.Toast {
	switch which {
	case 0:
		return design.NewToast(design.ToastSuccess, "已复制为 Markdown")
	case 1:
		return design.NewToast(design.ToastError, "导出失败，请重试")
	case 2:
		return design.NewToast(design.ToastInfo, "正在导入…")
	case 3:
		return design.NewToast(design.ToastSuccess, "已复制「周报」到「工作」").
			Description("原文件夹保持原样")
	case 4:
		return design.NewToast(design.ToastSuccess, "已删除「周报」").
			Action("撤销", func() {
				if g != nil {
					g.say("撤销了「已删除「周报」」")
				}
			})
	case 5:
		return design.NewToast(design.ToastInfo, longToastSample)
	default:
		return design.NewToast(design.ToastInfo, "正在同步 3 个文件").
			Description("点左上角的 × 可以先关掉").
			CloseButton()
	}
}

func pageToasts(g *Gallery, c *ui.Context, scope string, _ bool) {
	pushBtn := func(c *ui.Context, id, label string, which ...int) {
		design.OutlineButton(sid(scope, id)).
			Label(label).
			OnClick(func() {
				g.clicks++
				for _, w := range which {
					g.toaster.Show(makeToastSample(g, w))
				}
			}).
			Render(c)
	}

	live := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, fmt.Sprintf("弹出到窗口顶部（当前栈内 %d 条 · 最多堆叠 3 张露边 · 悬停展开暂停计时 · Esc 逐条关闭）", g.toaster.Count()), func(c *ui.Context) {
				ui.Row(c).Width(560).Wrap().Gap(8).Children(func() {
					pushBtn(c, "tp-ok", "成功", 0)
					pushBtn(c, "tp-err", "出错", 1)
					pushBtn(c, "tp-info", "提示", 2)
					pushBtn(c, "tp-desc", "带描述", 3)
					pushBtn(c, "tp-act", "带撤销（6 秒）", 4)
					pushBtn(c, "tp-long", "长文案", 5)
					pushBtn(c, "tp-close", "带关闭按钮", 6)
					pushBtn(c, "tp-stack", "连出三条（堆叠）", 0, 3, 4)
					design.GhostButton(sid(scope, "tp-dismiss")).
						Size(design.ButtonDefault).
						Icon("x").
						Label("关闭最前一条").
						OnClick(func() {
							g.toaster.DismissFront()
							g.clicks++
						}).
						Render(c)
				})
			})
		})
	}

	renderStaticToast := func(c *ui.Context, key string, which int) {
		ui.Box(c).Key(sid(scope, key)).Shrink(0).Children(func() {
			makeToastSample(nil, which).Render(c)
		})
	}

	still := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "Toast · 成功 / 出错 / 提示", func(c *ui.Context) {
				ui.Column(c).Gap(14).Children(func() {
					renderStaticToast(c, "st-0", 0)
					renderStaticToast(c, "st-1", 1)
					renderStaticToast(c, "st-2", 2)
				})
			})

			showcaseItem(c, "带描述 / 带操作按钮 / 带关闭按钮", func(c *ui.Context) {
				ui.Column(c).Gap(14).Children(func() {
					renderStaticToast(c, "st-3", 3)
					renderStaticToast(c, "st-4", 4)
					renderStaticToast(c, "st-6", 6)
				})
			})

			showcaseItem(c, "长文案：自动换行，超过三行省略", func(c *ui.Context) {
				renderStaticToast(c, "st-5", 5)
			})
		})
	}

	twoSections(c, live, still)
}

// ---- Page 9: 编辑器工具条 ----

var toolbarMarks = [6]struct {
	icon  string
	label string
}{
	{icon: "bold", label: "粗体"},
	{icon: "italic", label: "斜体"},
	{icon: "underline", label: "下划线"},
	{icon: "strikethrough", label: "删除线"},
	{icon: "code", label: "行内代码"},
	{icon: "link", label: "链接"},
}

func renderSelectionToolbar(g *Gallery, c *ui.Context, scope, id string, pressed [6]bool, openSlot int, live bool) {
	tb := design.NewToolbar(sid(scope, id))
	if live && openSlot == 0 {
		tb.Overlay(func(c *ui.Context) {
			design.NewPopover(sid(scope, id+"-turn-menu")).Menu().Width(192).Render(c, func(c *ui.Context) {
				blockOpts := []choiceItem{
					{icon: "type", label: "正文"},
					{icon: "heading-1", label: "一级标题"},
					{icon: "heading-2", label: "二级标题"},
					{icon: "list", label: "无序列表"},
				}
				for i, opt := range blockOpts {
					idx := i
					design.NewMenuItem(sid(scope, fmt.Sprintf("%s-turn-%d", id, idx))).
						Icon(opt.icon).
						Label(opt.label).
						Checked(g.at("tb:block") == idx).
						OnClick(func() {
							g.setAt("tb:block", idx)
							g.setOn("tb:turn", false)
							g.say(fmt.Sprintf("已转换为「%s」", opt.label))
						}).
						Render(c)
				}
			}).Absolute().Top(design.ToolbarH + 4).Left(4).ZIndex(3)
		})
	}

	tb.Render(c, func(c *ui.Context) {
		turnBtn := design.GhostButton(sid(scope, id+"-turn")).
			Size(design.ButtonSm).
			Icon("type").
			IconEnd("chevron-down").
			Selected(openSlot == 0)
		if live {
			turnBtn.OnClick(func() { g.flip("tb:turn"); g.clicks++ })
		}
		turnBtn.Render(c).Label("转换块类型")

		design.ButtonGroupSeparator(c)

		alignBtn := design.GhostButton(sid(scope, id+"-align")).
			Size(design.ButtonSm).
			Icon("align-left").
			IconEnd("chevron-down").
			Selected(openSlot == 1)
		if live {
			alignBtn.OnClick(func() { g.say("点了「对齐方式」") })
		}
		alignBtn.Render(c).Label("对齐方式")

		design.ButtonGroupSeparator(c)

		for i, mk := range toolbarMarks {
			idx := i
			on := pressed[idx]
			if live {
				on = g.is(fmt.Sprintf("tbm:%d", idx))
			}
			tgl := design.NewToggle(sid(scope, fmt.Sprintf("%s-mk-%d", id, idx))).
				Icon(mk.icon).
				Pressed(on).
				Tooltip(mk.label)
			if live {
				tgl.OnClick(func() {
					g.flip(fmt.Sprintf("tbm:%d", idx))
					g.clicks++
				})
			}
			tgl.Render(c).Label(mk.label)
		}

		hlBg, ok := theme.BgColor("light-yellow")
		if !ok {
			hlBg = design.ColorMuted()
		}
		hlFg := theme.OnMark(design.ColorForeground())

		colorMain := design.GhostButton(sid(scope, id+"-col-a")).
			Size(design.ButtonSm).
			Child(func(c *ui.Context) {
				ui.Row(c).Size(20, 20).Radius(2).Background(hlBg).Center().Children(func() {
					ui.Text(c, "A").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(15).
						FixedLineHeight(18).
						TextColor(hlFg)
				})
			})
		colorArrow := design.GhostButton(sid(scope, id+"-col-dd")).
			Size(design.ButtonSm).
			Icon("chevron-down").
			Selected(openSlot == 2)
		if live {
			colorMain.OnClick(func() { g.say("应用了上次文字高亮") })
			colorArrow.OnClick(func() { g.say("打开文字颜色面板") })
		}
		design.NewButtonGroup(sid(scope, id+"-col-grp")).
			Button(colorMain).
			Button(colorArrow).
			Render(c)

		design.ButtonGroupSeparator(c)

		blockAct := design.GhostButton(sid(scope, id+"-more")).
			Size(design.ButtonSm).
			Icon("layout-grid").
			Selected(openSlot == 3)
		if live {
			blockAct.OnClick(func() { g.say("点了「块操作」") })
		}
		blockAct.Render(c).Label("块操作")
	})
}

func pageToolbars(g *Gallery, c *ui.Context, scope string, _ bool) {
	openSlot := -1
	if g.is("tb:turn") {
		openSlot = 0
	}
	accentGlyph, ok := theme.TextColor("blue")
	if !ok {
		accentGlyph = design.ColorForeground()
	}

	live := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			bottomPad := float32(0)
			if openSlot == 0 {
				bottomPad = 148
			}
			showcaseItem(c, "Toolbar（选中文字浮动工具条：T▾ 可展开，6 项格式可点按切换）", func(c *ui.Context) {
				ui.Box(c).Padding(0, 0, bottomPad, 0).Children(func() {
					renderSelectionToolbar(g, c, scope, "tbl-live", [6]bool{}, openSlot, true)
				})
			})

			showcaseItem(c, "Toggle（sm，点按切换）", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					for i, ic := range []string{"bold", "italic", "underline"} {
						idx := i
						key := fmt.Sprintf("tgl:%d", idx)
						design.NewToggle(sid(scope, fmt.Sprintf("tgl-live-%d", idx))).
							Icon(ic).
							Pressed(g.is(key)).
							OnClick(func() {
								g.flip(key)
								g.clicks++
							}).
							Render(c)
					}
				})
			})

			showcaseItem(c, "块手柄 BlockHandle（42×26 类型+抓手 / 28×26 空行 +，点一下切换打开态）", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					design.BlockHandle(c, sid(scope, "hdl-0"), "list-ordered", accentGlyph, g.is("hdl:0"), func() {
						g.flip("hdl:0")
						g.clicks++
					}).Label("块手柄")
					design.BlockHandle(c, sid(scope, "hdl-1"), "", ui.Color{}, g.is("hdl:1"), func() {
						g.flip("hdl:1")
						g.clicks++
					}).Label("空行加号手柄")
				})
			})
		})
	}

	still := func(c *ui.Context) {
		wrapRow(c, func(c *ui.Context) {
			showcaseItem(c, "Toggle sm · 关 / 开 / 不可用 / 开且不可用", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					design.NewToggle(sid(scope, "ts0")).Icon("bold").Render(c)
					design.NewToggle(sid(scope, "ts1")).Icon("bold").Pressed(true).Render(c)
					design.NewToggle(sid(scope, "ts2")).Icon("bold").Disabled(true).Render(c)
					design.NewToggle(sid(scope, "ts3")).Icon("bold").Pressed(true).Disabled(true).Render(c)
				})
			})

			showcaseItem(c, "Toggle default / lg · 带文字", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					design.NewToggle(sid(scope, "td0")).Size(design.ToggleDefault).Icon("bold").Pressed(true).Render(c)
					design.NewToggle(sid(scope, "tl0")).Size(design.ToggleLg).Icon("bold").Render(c)
					design.NewToggle(sid(scope, "tlb")).Size(design.ToggleDefault).Icon("italic").Label("斜体").Render(c)
				})
			})

			showcaseItem(c, "Toggle outline · 关 / 开", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					design.NewToggle(sid(scope, "to0")).Outline().Icon("bold").Render(c)
					design.NewToggle(sid(scope, "to1")).Outline().Icon("bold").Pressed(true).Render(c)
				})
			})

			showcaseItem(c, "ButtonGroup · outline / ghost 分体按钮", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					design.NewButtonGroup(sid(scope, "bg-out")).
						Button(design.OutlineButton(sid(scope, "bg-o0")).Size(design.ButtonSm).Label("合并")).
						Button(design.OutlineButton(sid(scope, "bg-o1")).Size(design.ButtonSm).Icon("chevron-down")).
						Render(c)
					design.NewButtonGroup(sid(scope, "bg-gho")).
						Button(design.GhostButton(sid(scope, "bg-g0")).Size(design.ButtonSm).Label("应用")).
						Button(design.GhostButton(sid(scope, "bg-g1")).Size(design.ButtonSm).Icon("chevron-down").Selected(true)).
						Render(c)
				})
			})

			showcaseItem(c, "工具条 · 粗体开着", func(c *ui.Context) {
				renderSelectionToolbar(g, c, scope, "tbs-bold", [6]bool{true}, -1, false)
			})

			showcaseItem(c, "工具条 · T▾ 展开", func(c *ui.Context) {
				renderSelectionToolbar(g, c, scope, "tbs-turn", [6]bool{}, 0, false)
			})

			showcaseItem(c, "工具条 · A▾ 展开", func(c *ui.Context) {
				renderSelectionToolbar(g, c, scope, "tbs-col", [6]bool{}, 2, false)
			})

			showcaseItem(c, "块手柄 · 42×26 静止 / 打开 · 28×26 空行 + 静止 / 打开", func(c *ui.Context) {
				ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
					design.BlockHandle(c, sid(scope, "shdl-0"), "list", accentGlyph, false, nil)
					design.BlockHandle(c, sid(scope, "shdl-1"), "list", accentGlyph, true, nil)
					design.BlockHandle(c, sid(scope, "shdl-2"), "", ui.Color{}, false, nil)
					design.BlockHandle(c, sid(scope, "shdl-3"), "", ui.Color{}, true, nil)
				})
			})
		})
	}

	twoSections(c, live, still)
}

// ---- Page 10: 色彩与阴影 ----

func formatColorSpec(col ui.Color) string {
	if col.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B)
	}
	pct := int(float32(col.A)/255.0*100 + 0.5)
	return fmt.Sprintf("#%02x%02x%02x / %d%%", col.R, col.G, col.B, pct)
}

func pageTokens(_ *Gallery, c *ui.Context, scope string, _ bool) {
	geo := design.GeoOf()

	neutrals := []struct {
		name string
		hex  uint32
	}{
		{"N0", design.N0},
		{"N50", design.N50},
		{"N100", design.N100},
		{"N200", design.N200},
		{"N300", design.N300},
		{"N400", design.N400},
		{"N500", design.N500},
		{"N600", design.N600},
		{"N700", design.N700},
		{"N800", design.N800},
		{"N900", design.N900},
		{"N950", design.N950},
	}

	semantics := []struct {
		name string
		col  ui.Color
	}{
		{"Background", design.ColorBackground()},
		{"Foreground", design.ColorForeground()},
		{"Card", design.ColorCard()},
		{"Popover", design.ColorPopover()},
		{"Primary", design.ColorPrimary()},
		{"PrimaryFg", design.ColorPrimaryForeground()},
		{"Secondary", design.ColorSecondary()},
		{"Muted", design.ColorMuted()},
		{"MutedFg", design.ColorMutedForeground()},
		{"Accent", design.ColorAccent()},
		{"AccentHover", design.ColorAccentHover()},
		{"Destructive", design.ColorDestructive()},
		{"DestructiveSoft", design.ColorDestructiveSoft()},
		{"Border", design.ColorBorder()},
		{"Input", design.ColorInput()},
		{"Ring", design.ColorRing()},
		{"FocusRing", design.ColorFocusRing()},
		{"Field", design.ColorField()},
		{"FieldHover", design.ColorFieldHover()},
		{"SwitchOff", design.ColorSwitchOff()},
		{"Overlay", design.ColorOverlay()},
	}

	oklabSamples := []struct {
		name  string
		light ui.Color
	}{
		{"BgBody (N00)", theme.Hex(theme.N00)},
		{"CodeBg (N50)", theme.Hex(theme.N50)},
		{"Window", theme.Hex(theme.Window)},
		{"TextCaption (N600)", theme.Hex(theme.N600)},
		{"Text (N900)", theme.Hex(theme.N900)},
		{"Primary (B500)", theme.Hex(theme.B500)},
		{"Danger (R500)", theme.Hex(theme.R500)},
		{"Warning (O500)", theme.Hex(theme.O500)},
	}

	shadows := []struct {
		level string
		name  string
		desc  string
		specs []design.ShadowSpec
		face  ui.Color
	}{
		{"Level 0", "plane", "笔记页左边缘轻影", design.ShadowPlane(), design.ColorBackground()},
		{"Level 1", "xs", "输入框 / 描边按钮", design.ShadowXs(), design.ColorCard()},
		{"Level 1", "sm", "分段控件 / 滑块拇指", design.ShadowSm(), design.ColorCard()},
		{"Level 1", "rest", "静止不透明面", design.ShadowRest(), design.ColorCard()},
		{"Level 1", "frame", "卡片 / 表格外框（0.5pt 环）", design.ShadowFrame(), design.ColorCard()},
		{"Level 1", "sheet", "文档卡片 / 浮页", design.ShadowSheet(), design.ColorCard()},
		{"Level 2", "toast", "Toast 浮卡 / 拖拽态", design.ShadowToast(), design.ColorPopover()},
		{"Level 3", "popover", "菜单 / 弹层 / 工具条", design.ShadowPopover(), design.ColorPopover()},
		{"Level 4", "dialog", "模态对话框", design.ShadowDialog(), design.ColorPopover()},
	}

	ui.Column(c).FillWidth().Gap(32).Children(func() {
		// 1. Neutral ramp N0..N950
		sectionGroup(c, "Neutral 灰阶色带（N0 – N950）", func(c *ui.Context) {
			ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
				for _, n := range neutrals {
					col := theme.Hex(n.hex)
					ui.Column(c).Width(78).Gap(6).Shrink(0).Children(func() {
						ui.Box(c).
							Size(78, 44).
							Radius(geo.MenuRowR).
							Background(col).
							Border(1, design.ColorBorder())
						ui.Text(c, n.name).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FixedLineHeight(design.TextXSLine).
							TextColor(design.ColorForeground())
						monoSmall(c, formatColorSpec(col))
					})
				}
			})
		})

		// 2. Semantic color cards
		sectionGroup(c, "语义色卡（随浅色 / 深色实时切换）", func(c *ui.Context) {
			ui.Row(c).FillWidth().Wrap().Gap(12).Children(func() {
				for _, s := range semantics {
					ui.Row(c).
						Width(196).
						Padding(8, 10).
						Gap(10).
						AlignItems(ui.Center).
						Radius(geo.ButtonR).
						Background(design.ColorCard()).
						Border(1, design.ColorBorder()).
						Shrink(0).
						Children(func() {
							ui.Box(c).
								Size(32, 32).
								Radius(geo.MenuRowR).
								Background(s.col).
								Border(1, design.ColorBorder()).
								Shrink(0)
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, s.name).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FixedLineHeight(design.TextXSLine).
									TextColor(design.ColorForeground())
								monoSmall(c, formatColorSpec(s.col))
							})
						})
				}
			})
		})

		// 3. OKLab light -> dark adaptation + Document hue highlights
		sectionGroup(c, "OKLab 亮→暗自动适配对照（原色 vs ToDark）", func(c *ui.Context) {
			ui.Column(c).FillWidth().Gap(16).Children(func() {
				ui.Row(c).FillWidth().Wrap().Gap(12).Children(func() {
					for _, s := range oklabSamples {
						darkCol := theme.ToDark(s.light)
						ui.Column(c).
							Width(176).
							Padding(10).
							Gap(8).
							Radius(geo.ButtonR).
							Background(design.ColorCard()).
							Border(1, design.ColorBorder()).
							Shrink(0).
							Children(func() {
								ui.Text(c, s.name).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FixedLineHeight(design.TextXSLine).
									TextColor(design.ColorForeground())
								ui.Row(c).FillWidth().Gap(6).Children(func() {
									ui.Column(c).Grow(1).Gap(4).Children(func() {
										ui.Box(c).FillWidth().Height(28).Radius(6).Background(s.light).Border(1, design.ColorBorder())
										monoSmall(c, formatColorSpec(s.light))
									})
									ui.Column(c).Grow(1).Gap(4).Children(func() {
										ui.Box(c).FillWidth().Height(28).Radius(6).Background(darkCol).Border(1, design.ColorBorder())
										monoSmall(c, formatColorSpec(darkCol))
									})
								})
							})
					}
				})

				ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
					for _, hue := range theme.Hues {
						ink, _ := theme.TextColor(hue)
						markBg, _ := theme.BgColor("light-" + hue)
						ratio := theme.Contrast(ink, design.ColorBackground())
						ui.Row(c).
							Padding(6, 10).
							Gap(6).
							AlignItems(ui.Center).
							Radius(geo.MenuRowR).
							Background(markBg).
							Border(1, design.ColorBorder()).
							Shrink(0).
							Children(func() {
								ui.Text(c, hue).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FixedLineHeight(design.TextXSLine).
									TextColor(ink)
								monoSmall(c, fmt.Sprintf("%.1f:1", ratio))
							})
					}
				})
			})
		})

		// 4. affectUI 5-level elevation shadow ladder
		sectionGroup(c, "affectUI 五档阴影阶梯（plane / xs / sm / rest / frame / sheet / toast / popover / dialog）", func(c *ui.Context) {
			ui.Row(c).FillWidth().Wrap().Gap(24).Padding(12, 8, 24, 8).Children(func() {
				for i, sh := range shadows {
					card := ui.Column(c).
						Key(sid(scope, fmt.Sprintf("sh-%d-%s", i, sh.name))).
						Width(188).
						Height(104).
						Padding(14, 16).
						Justify(ui.SpaceBetween).
						Radius(geo.CardR).
						Background(sh.face).
						Shrink(0)
					design.ApplyShadows(card, sh.specs)
					card.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Text(c, sh.name).
								SingleLine().
								Font(theme.MonoFamily()).
								FontSize(13).
								FixedLineHeight(18).
								TextColor(design.ColorForeground())
							design.NewBadge(sh.level).Render(c)
						})
						ui.Column(c).Gap(2).Children(func() {
							smallText(c, sh.desc)
							monoSmall(c, fmt.Sprintf("%d 层阴影", len(sh.specs)))
						})
					})
				}
			})
		})
	})
}
