package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

// renderDocMenu renders Quiet.md's floating "…" document menu (1:1 port of quiet-md/src/docmenu.rs)
// with the floating 3-card Page Width submenu (默认 / 较宽 / 全宽).
func (a *App) renderDocMenu(
	c *ui.Context,
	_ state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	if !a.docMenuOpen {
		return
	}
	if a.route == RouteWhiteboard {
		a.renderWhiteboardDocMenu(c, target.ID)
		return
	}
	if a.route != RouteNote || target.ID == "" {
		a.docMenuOpen = false
		return
	}

	noteID := target.ID
	pinned := false
	if _, active := a.currentActiveNote(); active != nil && active.ID == noteID {
		pinned = active.Pinned
	} else if sum, ok := a.st.FindNote(noteID); ok {
		pinned = sum.Pinned
	}

	pinLabel := "收藏"
	pinIcon := "star"
	if pinned {
		pinLabel = "取消收藏"
		pinIcon = "pin-off"
	}

	left, top, fitH, _ := placePopover(c, a.docMenuRect, design.AlignEnd, design.MenuWMD, 420, 560)

	ui.Overlay(c, func() {
		// Transparent backdrop to close menu when clicking outside both main menu and width submenu.
		ui.Box(c).Key("docmenu-backdrop").
			Absolute().
			Top(0).
			Right(0).
			Bottom(0).
			Left(0).
			OnClick(func() {
				a.docMenuOpen = false
				a.docMenuSubWidth = false
			})

		design.NewPopover("docmenu-popover").
			Menu().
			Width(design.MenuWMD).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				// 1. 收藏 / 取消收藏
				design.NewMenuItem("dm-pin").
					Icon(pinIcon).
					Label(pinLabel).
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.ToggleNotePin(noteID, pinned)
					}).
					Render(c)

				// 2. 专注模式 (Switch keeps menu open, matching Quiet.md!)
				design.NewMenuItem("dm-focus").
					Icon("maximize").
					Label("专注模式").
					Switch(a.focusMode).
					OnClick(func() {
						a.ToggleFocusMode()
					}).
					Render(c)

				// 3. 页面宽度 (Submenu trigger)
				widthRow := design.NewMenuItem("dm-width").
					Icon("page-width").
					Label("页面宽度").
					Submenu(true).
					Open(a.docMenuSubWidth).
					OnClick(func() {
						a.docMenuSubWidth = !a.docMenuSubWidth
					}).
					Render(c)
				if widthRow.Hovered() && !a.docMenuSubWidth {
					a.docMenuSubWidth = true
				}
				if b := widthRow.Bounds(); b.W > 0 {
					a.docMenuWidthRow = b
				}

				design.MenuSeparator(c)

				// 4. 版本历史 & 文档信息
				design.NewMenuItem("dm-history").
					Icon("restore").
					Label("版本历史").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.OpenHistory(noteID)
					}).
					Render(c)

				design.NewMenuItem("dm-info").
					Icon("info").
					Label("文档信息").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.OpenDocInfo(noteID)
					}).
					Render(c)

				design.MenuSeparator(c)

				// 5. 移动到 / 创建副本 / 复制 Markdown / 导出 Markdown
				design.NewMenuItem("dm-move").
					Icon("folder-input").
					Label("移动到").
					OnClick(func() {
						a.OpenMoveDialog(state.DocKindNote, noteID)
					}).
					Render(c)

				design.NewMenuItem("dm-copy").
					Icon("copy").
					Label("创建副本").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.DuplicateNote(noteID)
					}).
					Render(c)

				design.NewMenuItem("dm-copy-md").
					Icon("doc-md").
					Label("复制 Markdown").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.CopyNoteMarkdown(c, noteID)
					}).
					Render(c)

				design.NewMenuItem("dm-export-md").
					Icon("export").
					Label("导出 Markdown").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.ExportNoteMarkdown(noteID)
					}).
					Render(c)

				design.MenuSeparator(c)

				// 6. 移入回收站 (Destructive)
				design.NewMenuItem("dm-trash").
					Icon("bin").
					Label("移入回收站").
					Destructive(true).
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.DeleteNoteToTrash(noteID)
					}).
					Render(c)
			}).
			Absolute().
			Left(left).
			Top(top)

		// Floating Page Width 3-card submenu (默认 / 较宽 / 全宽) to the left of main menu
		if a.docMenuSubWidth {
			a.renderPageWidthSubmenu(c, prefs, left, top)
		}
	})
}

func (a *App) renderPageWidthSubmenu(c *ui.Context, prefs state.UIPrefs, menuLeft, menuTop float32) {
	const subW float32 = 248
	subLeft := menuLeft - subW - 4
	if subLeft < design.MenuEdge {
		subLeft = design.MenuEdge
	}
	subTop := menuTop + 2*design.MenuRowH
	if a.docMenuWidthRow.Y > 0 {
		subTop = a.docMenuWidthRow.Y - design.MenuPad
	}
	if subTop < design.MenuEdge {
		subTop = design.MenuEdge
	}

	curWidth := state.NormalizePageWidth(prefs.PageWidth)

	renderCard := func(id, label, value string, barW float32) {
		on := curWidth == value
		lineCol := design.ColorMutedForeground()
		textCol := design.ColorMutedForeground()
		if on {
			lineCol = design.ColorForeground()
			textCol = design.ColorForeground()
		}

		card := ui.ButtonBase(c.Key(id)).
			Label(label).
			Grow(1).
			MinWidth(64).
			Height(66).
			Padding(6, 8, 4, 8).
			Radius(design.G.ButtonR).
			Column().
			AlignItems(ui.Center).
			Background(design.ColorPopover()).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			OnClick(func() {
				a.SetPageWidth(value)
			})

		if on {
			card.Border(1, design.ColorRing())
			design.ApplyShadows(card, []design.ShadowSpec{design.ShadowRing(design.ColorFocusRing(), 3)})
		} else {
			card.Border(1, design.ColorBorder())
			if card.Hovered() {
				card.Background(design.ColorAccent())
			}
		}

		card.Children(func() {
			ui.Column(c).
				Width(46).
				Height(28).
				Padding(7, 0, 0, 0).
				AlignItems(ui.Center).
				Gap(2).
				Radius(2).
				Background(design.ColorMuted()).
				Children(func() {
					for range 4 {
						ui.Box(c).Width(barW).Height(2).Shrink(0).Background(lineCol)
					}
				})
			ui.Text(c, label).
				SingleLine().
				Margin(6, 0, 0, 0).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FixedLineHeight(18).
				TextColor(textCol)
		})
	}

	design.NewPopover("dm-width-submenu").
		Padded().
		Width(subW).
		Render(c, func(c *ui.Context) {
			ui.Text(c, "为当前窗口选择合适页宽").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FixedLineHeight(18).
				TextColor(design.ColorMutedForeground())
			ui.Row(c).FillWidth().Gap(10).Children(func() {
				renderCard("pw-standard", "默认", state.PageWidthStandard, 20)
				renderCard("pw-wide", "较宽", state.PageWidthWide, 28)
				renderCard("pw-full", "全宽", state.PageWidthFull, 38)
			})
		}).
		Absolute().
		Left(subLeft).
		Top(subTop)
}

func (a *App) renderWhiteboardDocMenu(c *ui.Context, wbID string) {
	if wbID == "" {
		a.docMenuOpen = false
		return
	}
	canUndo := a.wbHandle != nil && a.wbHandle.CanUndo()
	canRedo := a.wbHandle != nil && a.wbHandle.CanRedo()

	pinLabel := "收藏"
	pinIcon := "star"
	if a.wbPinned {
		pinLabel = "取消收藏"
		pinIcon = "pin-off"
	}

	left, top, fitH, _ := placePopover(c, a.docMenuRect, design.AlignEnd, design.MenuWMD, 360, 500)
	ui.Overlay(c, func() {
		design.NewPopover("wb-docmenu-popover").
			Menu().
			Width(design.MenuWMD).
			Fit(fitH).
			OnClickOutside(func() { a.docMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				design.NewMenuItem("wbm-attach").Icon("file-plus").Label("附加笔记").OnClick(func() {
					a.docMenuOpen = false
					if a.wbHandle != nil {
						a.wbHandle.OpenNotePicker()
					}
				}).Render(c)
				design.NewMenuItem("wbm-undo").Icon("undo-2").Label("撤销").Shortcut("⌘Z").Disabled(!canUndo).OnClick(func() {
					a.docMenuOpen = false
					if a.wbHandle != nil {
						a.wbHandle.Undo()
					}
				}).Render(c)
				design.NewMenuItem("wbm-redo").Icon("redo-2").Label("重做").Shortcut("⌘⇧Z").Disabled(!canRedo).OnClick(func() {
					a.docMenuOpen = false
					if a.wbHandle != nil {
						a.wbHandle.Redo()
					}
				}).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("wbm-svg").Icon("download").Label("导出 SVG 矢量图").OnClick(func() {
					a.docMenuOpen = false
					a.exportWhiteboardSVG(a.wbHandle, a.wbTitle)
				}).Render(c)
				design.NewMenuItem("wbm-png").Icon("export").Label("导出 PNG 高清图").OnClick(func() {
					a.docMenuOpen = false
					a.exportWhiteboardPNG(a.wbHandle, a.wbTitle)
				}).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("wbm-pin").Icon(pinIcon).Label(pinLabel).OnClick(func() {
					a.docMenuOpen = false
					a.ToggleWhiteboardPin(wbID, a.wbPinned)
				}).Render(c)
				design.NewMenuItem("wbm-move").Icon("folder-input").Label("移动到").OnClick(func() {
					a.OpenMoveDialog(state.DocKindWhiteboard, wbID)
				}).Render(c)
				design.NewMenuItem("wbm-copy").Icon("copy").Label("创建副本").OnClick(func() {
					a.docMenuOpen = false
					a.DuplicateWhiteboard(wbID)
				}).Render(c)
				design.NewMenuItem("wbm-focus").Icon("maximize").Label("专注模式").Switch(a.focusMode).OnClick(func() {
					a.ToggleFocusMode()
				}).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("wbm-trash").Icon("bin").Label("移入回收站").Destructive(true).OnClick(func() {
					a.docMenuOpen = false
					a.DeleteWhiteboardToTrash(wbID)
				}).Render(c)
			}).
			Absolute().
			Left(left).
			Top(top)
	})
}
