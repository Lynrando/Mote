package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

// renderDocMenu renders Quiet.md's floating "…" document menu (1:1 port of quiet-md/src/docmenu.rs)
// with the floating 3-card Page Width submenu (Standard / Wide / Full).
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
	_ = prefs

	left, top, fitH, _ := placePopover(c, a.docMenuRect, design.AlignEnd, design.MenuWSM, 196, 280)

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
			Width(design.MenuWSM).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				// 1. Pin to desktop
				design.NewMenuItem("dm-pin-desktop").
					Icon("pin").
					Label("Pin to desktop").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.PinNoteToDesktop(noteID)
					}).
					Render(c)

				// 2. Find in page (⌘F)
				design.NewMenuItem("dm-find").
					Icon("search").
					Label("Find in page").
					Shortcut("⌘F").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						if a.noteEditor != nil {
							a.noteEditor.OpenFindReplace(false)
						}
					}).
					Render(c)

				// 2. Comments
				design.NewMenuItem("dm-comments").
					Icon("message-square").
					Label("Comments").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.OpenCommentsDrawer()
					}).
					Render(c)

				// 3. Version history
				design.NewMenuItem("dm-history").
					Icon("restore").
					Label("Version history").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.OpenHistory(noteID)
					}).
					Render(c)

				design.MenuSeparator(c)

				// 3. Move to Trash (Destructive)
				design.NewMenuItem("dm-trash").
					Icon("bin").
					Label("Move to Trash").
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
			ui.Text(c, "Page width").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FixedLineHeight(18).
				TextColor(design.ColorMutedForeground())
			ui.Row(c).FillWidth().Gap(10).Children(func() {
				renderCard("pw-standard", "Standard", state.PageWidthStandard, 20)
				renderCard("pw-wide", "Wide", state.PageWidthWide, 28)
				renderCard("pw-full", "Full", state.PageWidthFull, 38)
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

	pinLabel := "Add to Favorites"
	pinIcon := "star"
	if a.wbPinned {
		pinLabel = "Remove from Favorites"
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
				design.NewMenuItem("wbm-attach").Icon("file-plus").Label("Attach Note").OnClick(func() {
					a.docMenuOpen = false
					if a.wbHandle != nil {
						a.wbHandle.OpenNotePicker()
					}
				}).Render(c)
				design.NewMenuItem("wbm-undo").Icon("undo-2").Label("Undo").Shortcut("⌘Z").Disabled(!canUndo).OnClick(func() {
					a.docMenuOpen = false
					if a.wbHandle != nil {
						a.wbHandle.Undo()
					}
				}).Render(c)
				design.NewMenuItem("wbm-redo").Icon("redo-2").Label("Redo").Shortcut("⌘⇧Z").Disabled(!canRedo).OnClick(func() {
					a.docMenuOpen = false
					if a.wbHandle != nil {
						a.wbHandle.Redo()
					}
				}).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("wbm-pin").Icon(pinIcon).Label(pinLabel).OnClick(func() {
					a.docMenuOpen = false
					a.ToggleWhiteboardPin(wbID, a.wbPinned)
				}).Render(c)
				design.NewMenuItem("wbm-move").Icon("folder-input").Label("Move to…").OnClick(func() {
					a.OpenMoveDialog(state.DocKindWhiteboard, wbID)
				}).Render(c)
				design.NewMenuItem("wbm-copy").Icon("copy").Label("Duplicate").OnClick(func() {
					a.docMenuOpen = false
					a.DuplicateWhiteboard(wbID)
				}).Render(c)
				design.NewMenuItem("wbm-focus").Icon("maximize").Label("Focus mode").Switch(a.focusMode).OnClick(func() {
					a.ToggleFocusMode()
				}).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("wbm-trash").Icon("bin").Label("Move to Trash").Destructive(true).OnClick(func() {
					a.docMenuOpen = false
					a.DeleteWhiteboardToTrash(wbID)
				}).Render(c)
			}).
			Absolute().
			Left(left).
			Top(top)
	})
}
