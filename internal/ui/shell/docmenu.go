package shell

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

// renderDocMenu renders Mote's floating "…" document menu (1:1 port of mote/src/docmenu.rs)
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
	isCollectionRec := false
	recDBID := ""
	if _, active := a.currentActiveNote(); active != nil && active.ID == noteID {
		if active.DatabaseID != nil && *active.DatabaseID != "" {
			isCollectionRec = true
			recDBID = *active.DatabaseID
		}
	} else if sum, ok := a.st.FindNote(noteID); ok {
		if sum.DatabaseID != nil && *sum.DatabaseID != "" {
			isCollectionRec = true
			recDBID = *sum.DatabaseID
		}
	}

	left, top, fitH, _ := placePopover(c, a.docMenuRect, design.AlignEnd, design.MenuWMD, 372, 480)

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
				// 1. Page width visual 3-card submenu (Standard / Wide / Full) —
				// Favorites star lives directly in the adjacent Topbar pill (no duplicate here).
				// Supports both hover-open and click-open/close cleanly without fighting each other.
				var widthClicked bool
				widthEl := design.NewMenuItem("dm-width").
					Icon("page-width").
					Label("Page width").
					Submenu(true).
					Open(a.docMenuSubWidth).
					KeepFocus().
					OnClick(func() {
						widthClicked = true
					}).
					Render(c)
				a.docMenuWidthRow = widthEl.Bounds()
				wasHover := ui.Local(widthEl, "dm-width-hov", func() bool { return false })
				openedByHover := ui.Local(widthEl, "dm-width-hov-open", func() bool { return false })
				isHover := widthEl.Hovered()
				if widthClicked {
					if !a.docMenuSubWidth {
						a.docMenuSubWidth = true
						*openedByHover = false
					} else if *openedByHover {
						// User hovered to preview then clicked; keep submenu open.
						*openedByHover = false
					} else {
						a.docMenuSubWidth = false
					}
				} else if isHover && !*wasHover && !a.docMenuSubWidth {
					a.docMenuSubWidth = true
					*openedByHover = true
					a.st.Invalidate()
				}
				if !isHover {
					*openedByHover = false
				}
				*wasHover = isHover

				// 2. Focus mode toggle switch (parity with Whiteboard's "⋯" menu).
				design.NewMenuItem("dm-focus").
					Icon("maximize").
					Label("Focus mode").
					Switch(a.focusMode).
					OnClick(func() {
						a.ToggleFocusMode()
					}).
					Render(c)

				// 3. Find in page (⌘F) — topbar magnifying glass is now consistently Global Search (⌘K)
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

				design.MenuSeparator(c)

				// 4. Duplicate
				design.NewMenuItem("dm-dup").
					Icon("copy").
					Label("Duplicate").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.DuplicateNote(noteID)
					}).
					Render(c)

				design.NewMenuItem("dm-save-tpl").
					Icon("template").
					Label("Save as template").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						if isCollectionRec && recDBID != "" {
							a.SaveRecordAsCollectionTemplate(recDBID, noteID)
						} else {
							a.SaveNoteAsTemplate(noteID)
						}
					}).
					Render(c)

				// 4b. Pin / unpin as custom Home page (only for non-collection-record notes or any note)
				isHomeNote := strings.TrimSpace(prefs.HomeNoteID) == noteID
				homeLabel := "Set as Home page"
				if isHomeNote {
					homeLabel = "Remove from Home"
				}
				design.NewMenuItem("dm-home-note").
					Icon("home").
					Label(homeLabel).
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						if isHomeNote {
							a.SetHomeNote("")
						} else {
							a.SetHomeNote(noteID)
						}
					}).
					Render(c)

				// 5. Move to…
				design.NewMenuItem("dm-move").
					Icon("folder-input").
					Label("Move to…").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.OpenMoveDialog(state.DocKindNote, noteID)
					}).
					Render(c)

				// 6. Copy Markdown
				design.NewMenuItem("dm-copy-md").
					Icon("clipboard").
					Label("Copy Markdown").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.CopyNoteMarkdown(c, noteID)
					}).
					Render(c)

				// 7. Export Markdown…
				design.NewMenuItem("dm-export-md").
					Icon("download").
					Label("Export Markdown…").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.ExportNoteMarkdown(noteID)
					}).
					Render(c)

				design.MenuSeparator(c)

				// 8. Version history
				design.NewMenuItem("dm-history").
					Icon("history").
					Label("Version history").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.OpenHistory(noteID)
					}).
					Render(c)

				// 9. Document info
				design.NewMenuItem("dm-info").
					Icon("info").
					Label("Document info").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.OpenDocInfo(noteID)
					}).
					Render(c)

				design.MenuSeparator(c)

				// 10. Hide (one-step with ToastUndo)
				design.NewMenuItem("dm-hide").
					Icon("eye-off").
					Label("Hide").
					OnClick(func() {
						a.docMenuOpen = false
						a.docMenuSubWidth = false
						a.HideNote(noteID)
					}).
					Render(c)

				// 11. Move to Trash (Destructive)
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

		if a.docMenuSubWidth {
			a.renderPageWidthSubmenu(c, prefs, noteID, left, top)
		}
	})
}

func (a *App) renderPageWidthSubmenu(c *ui.Context, prefs state.UIPrefs, noteID string, menuLeft, menuTop float32) {
	const subW float32 = 272
	const subEstH float32 = 114
	subLeft := menuLeft - subW - 4
	if subLeft < design.MenuEdge {
		if winW, _ := c.Size(); winW > 0 {
			rightCandidate := menuLeft + design.MenuWMD + 4
			if rightCandidate+subW <= winW-design.MenuEdge {
				subLeft = rightCandidate
			} else {
				subLeft = max(design.MenuEdge, winW-subW-design.MenuEdge)
			}
		} else {
			subLeft = design.MenuEdge
		}
	}
	subTop := menuTop + design.MenuRowH
	if a.docMenuWidthRow.Y > 0 {
		subTop = a.docMenuWidthRow.Y - design.MenuPad
	}
	_, winH := c.Size()
	minTop := popoverMinTop(winH, subEstH)
	if winH > 0 && subTop+subEstH > winH-design.MenuEdge {
		subTop = winH - subEstH - design.MenuEdge
	}
	if subTop < minTop {
		subTop = minTop
	}

	curWidth := prefs.PageWidthForNote(noteID)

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
			MinWidth(74).
			Height(66).
			Padding(6, 6, 4, 6).
			Radius(design.G.ButtonR).
			Column().
			AlignItems(ui.Center).
			Background(design.ColorPopover()).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			OnClick(func() {
				a.SetNotePageWidth(noteID, value)
			})

		if on {
			card.Background(design.ColorWashActive())
			design.ApplyFieldEdge(card, false, true, false)
		} else {
			card.Border(0.75, design.ColorBorder())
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
				Background(design.ColorSurfaceRecessedOnRaised()).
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
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, "Page width").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FixedLineHeight(18).
					TextColor(design.ColorMutedForeground())
				ui.Text(c, "This note").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(11).
					FixedLineHeight(18).
					TextColor(design.ColorMutedForeground())
			})
			ui.Row(c).FillWidth().Gap(8).Children(func() {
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

	left, top, fitH, _ := placePopover(c, a.docMenuRect, design.AlignEnd, design.MenuWMD, 250, 460)
	ui.Overlay(c, func() {
		ui.Box(c).Key("wb-docmenu-backdrop").
			Absolute().
			Top(0).
			Right(0).
			Bottom(0).
			Left(0).
			OnClick(func() { a.docMenuOpen = false })

		design.NewPopover("wb-docmenu-popover").
			Menu().
			Width(design.MenuWMD).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				design.NewMenuItem("wbm-copy").Icon("copy").Label("Duplicate").OnClick(func() {
					a.docMenuOpen = false
					a.DuplicateWhiteboard(wbID)
				}).Render(c)
				design.NewMenuItem("wbm-move").Icon("folder-input").Label("Move to…").OnClick(func() {
					a.docMenuOpen = false
					a.OpenMoveDialog(state.DocKindWhiteboard, wbID)
				}).Render(c)
				design.NewMenuItem("wbm-export-png").Icon("image").Label("Export PNG…").OnClick(func() {
					a.docMenuOpen = false
					a.exportWhiteboardPNG(a.wbHandle, a.wbTitle)
				}).Render(c)
				design.NewMenuItem("wbm-export-svg").Icon("download").Label("Export SVG…").OnClick(func() {
					a.docMenuOpen = false
					a.exportWhiteboardSVG(a.wbHandle, a.wbTitle)
				}).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("wbm-focus").Icon("maximize").Label("Focus mode").Switch(a.focusMode).OnClick(func() {
					a.ToggleFocusMode()
				}).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("wbm-hide").Icon("eye-off").Label("Hide").OnClick(func() {
					a.docMenuOpen = false
					a.HideWhiteboard(wbID)
				}).Render(c)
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
