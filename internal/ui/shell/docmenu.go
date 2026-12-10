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
		a.renderWhiteboardDocMenu(c, target.ID, false)
		return
	}
	if hidWB, ok := a.isHiddenOpenWhiteboard(); ok {
		a.renderWhiteboardDocMenu(c, hidWB, true)
		return
	}
	noteID := target.ID
	isHidden := false
	if hidNote, ok := a.isHiddenOpenNote(); ok {
		noteID = hidNote
		isHidden = true
	} else if a.route != RouteNote || target.ID == "" {
		a.docMenuOpen = false
		return
	}

	isCollectionRec := false
	recDBID := ""
	if _, active := a.currentActiveNote(); active != nil && active.ID == noteID {
		if active.DatabaseID != nil && *active.DatabaseID != "" {
			isCollectionRec = true
			recDBID = *active.DatabaseID
		}
	} else if sum, ok := a.st.FindNoteAny(noteID); ok {
		if sum.DatabaseID != nil && *sum.DatabaseID != "" {
			isCollectionRec = true
			recDBID = *sum.DatabaseID
		}
	}

	closeMenu := func() {
		a.docMenuOpen = false
		a.docMenuSubWidth = false
	}
	isHomeNote := strings.TrimSpace(prefs.HomeNoteID) == noteID
	homeLabel := "Set as Home page"
	if isHomeNote {
		homeLabel = "Remove from Home"
	}

	type dmAction struct {
		run func()
	}
	var actions []dmAction
	addAction := func(fn func()) int {
		idx := len(actions)
		actions = append(actions, dmAction{run: fn})
		return idx
	}
	widthIdx := addAction(func() {
		a.docMenuSubWidth = !a.docMenuSubWidth
		a.st.Invalidate()
	})
	focusIdx := addAction(func() {
		a.ToggleFocusMode()
	})
	findIdx := addAction(func() {
		closeMenu()
		if a.noteEditor != nil {
			a.noteEditor.OpenFindReplace(false)
		}
	})
	dupIdx := addAction(func() {
		closeMenu()
		a.DuplicateNote(noteID)
	})
	saveTplIdx := -1
	homeIdx := -1
	moveIdx := -1
	if !isHidden {
		saveTplIdx = addAction(func() {
			closeMenu()
			if isCollectionRec && recDBID != "" {
				a.SaveRecordAsCollectionTemplate(recDBID, noteID)
			} else {
				a.SaveNoteAsTemplate(noteID)
			}
		})
		homeIdx = addAction(func() {
			closeMenu()
			if isHomeNote {
				a.SetHomeNote("")
			} else {
				a.SetHomeNote(noteID)
			}
		})
		moveIdx = addAction(func() {
			closeMenu()
			a.OpenMoveDialog(state.DocKindNote, noteID)
		})
	}
	copyMDIdx := addAction(func() {
		closeMenu()
		a.CopyNoteMarkdown(c, noteID)
	})
	exportMDIdx := addAction(func() {
		closeMenu()
		a.ExportNoteMarkdown(noteID)
	})
	historyIdx := addAction(func() {
		closeMenu()
		a.OpenHistory(noteID)
	})
	infoIdx := addAction(func() {
		closeMenu()
		a.OpenDocInfo(noteID)
	})
	hideIdx := -1
	if !isHidden {
		hideIdx = addAction(func() {
			closeMenu()
			a.HideNote(noteID)
		})
	}
	trashIdx := addAction(func() {
		closeMenu()
		a.DeleteNoteToTrash(noteID)
		if isHidden {
			a.clearHiddenOpenItem("note", noteID)
		}
	})

	estH := float32(372)
	if isHidden {
		estH = 264
	}
	left, top, fitH, _ := placePopover(c, a.docMenuRect, design.AlignEnd, design.MenuWMD, estH, 480)

	ui.Overlay(c, func() {
		// Transparent backdrop to close menu when clicking outside both main menu and width submenu.
		backdrop := ui.Box(c).Key("docmenu-backdrop").
			Absolute().
			Top(0).
			Right(0).
			Bottom(0).
			Left(0).
			OnClick(closeMenu)
		navIdx := ui.Local(backdrop, "dm-nav-idx", func() int { return -1 })
		if *navIdx >= len(actions) {
			*navIdx = len(actions) - 1
		}

		dismissSubOnHover := func(el ui.Element) {
			if a.docMenuSubWidth && el.Hovered() {
				a.docMenuSubWidth = false
				a.st.Invalidate()
			}
		}

		nav := design.MenuNav{
			Count: len(actions),
			Index: *navIdx,
			OnIndex: func(next int) {
				*navIdx = next
				if next != widthIdx && a.docMenuSubWidth {
					a.docMenuSubWidth = false
				}
				a.st.Invalidate()
			},
			OnSelect: func(idx int) {
				if idx >= 0 && idx < len(actions) {
					actions[idx].run()
				}
			},
			OnClose: func() {
				if a.docMenuSubWidth {
					a.docMenuSubWidth = false
					a.st.Invalidate()
					return
				}
				closeMenu()
				a.st.Invalidate()
			},
			OnSubmenu: func(idx int) {
				if idx == widthIdx && !a.docMenuSubWidth {
					a.docMenuSubWidth = true
					a.st.Invalidate()
				}
			},
			OnParentMenu: func() {
				if a.docMenuSubWidth {
					a.docMenuSubWidth = false
					a.st.Invalidate()
				}
			},
		}

		design.NewPopover("docmenu-popover").
			Menu().
			Width(design.MenuWMD).
			Fit(fitH).
			MenuNav(nav).
			Render(c, func(c *ui.Context) {
				// 1. Page width visual 3-card submenu (Standard / Wide / Full) —
				// Favorites star lives directly in the adjacent Topbar pill (no duplicate here).
				// Supports both hover-open and click-open/close cleanly without fighting each other.
				var widthClicked bool
				widthEl := design.NewMenuItem("dm-width").
					Icon("page-width").
					Label("Page width").
					Submenu(true).
					Selected(*navIdx == widthIdx).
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
				dismissSubOnHover(design.NewMenuItem("dm-focus").
					Icon("maximize").
					Label("Focus mode").
					Switch(a.focusMode).
					Selected(*navIdx == focusIdx).
					OnClick(actions[focusIdx].run).
					Render(c))

				// 3. Find in page (⌘F) — topbar magnifying glass is now consistently Global Search (⌘K)
				dismissSubOnHover(design.NewMenuItem("dm-find").
					Icon("search").
					Label("Find in page").
					Shortcut(design.FormatShortcut("⌘F")).
					Selected(*navIdx == findIdx).
					OnClick(actions[findIdx].run).
					Render(c))

				design.MenuSeparator(c)

				// 4. Duplicate
				dismissSubOnHover(design.NewMenuItem("dm-dup").
					Icon("copy").
					Label("Duplicate").
					Selected(*navIdx == dupIdx).
					OnClick(actions[dupIdx].run).
					Render(c))

				if !isHidden {
					dismissSubOnHover(design.NewMenuItem("dm-save-tpl").
						Icon("template").
						Label("Save as template").
						Selected(*navIdx == saveTplIdx).
						OnClick(actions[saveTplIdx].run).
						Render(c))

					// 4b. Pin / unpin as custom Home page
					dismissSubOnHover(design.NewMenuItem("dm-home-note").
						Icon("home").
						Label(homeLabel).
						Selected(*navIdx == homeIdx).
						OnClick(actions[homeIdx].run).
						Render(c))

					// 5. Move to…
					dismissSubOnHover(design.NewMenuItem("dm-move").
						Icon("folder-input").
						Label("Move to…").
						Selected(*navIdx == moveIdx).
						OnClick(actions[moveIdx].run).
						Render(c))
				}

				// 6. Copy Markdown
				dismissSubOnHover(design.NewMenuItem("dm-copy-md").
					Icon("clipboard").
					Label("Copy Markdown").
					Selected(*navIdx == copyMDIdx).
					OnClick(actions[copyMDIdx].run).
					Render(c))

				// 7. Export Markdown…
				dismissSubOnHover(design.NewMenuItem("dm-export-md").
					Icon("download").
					Label("Export Markdown…").
					Selected(*navIdx == exportMDIdx).
					OnClick(actions[exportMDIdx].run).
					Render(c))

				design.MenuSeparator(c)

				// 8. Version history
				dismissSubOnHover(design.NewMenuItem("dm-history").
					Icon("history").
					Label("Version history").
					Selected(*navIdx == historyIdx).
					OnClick(actions[historyIdx].run).
					Render(c))

				// 9. Document info
				dismissSubOnHover(design.NewMenuItem("dm-info").
					Icon("info").
					Label("Document info").
					Selected(*navIdx == infoIdx).
					OnClick(actions[infoIdx].run).
					Render(c))

				design.MenuSeparator(c)

				if !isHidden {
					// 10. Hide (one-step with ToastUndo)
					dismissSubOnHover(design.NewMenuItem("dm-hide").
						Icon("eye-off").
						Label("Hide").
						Selected(*navIdx == hideIdx).
						OnClick(actions[hideIdx].run).
						Render(c))
				}

				// 11. Move to Trash (Destructive)
				dismissSubOnHover(design.NewMenuItem("dm-trash").
					Icon("bin").
					Label("Move to Trash").
					Destructive(true).
					Selected(*navIdx == trashIdx).
					OnClick(actions[trashIdx].run).
					Render(c))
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
				card.Background(design.ColorWashHover())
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

func (a *App) renderWhiteboardDocMenu(c *ui.Context, wbID string, isHidden bool) {
	if wbID == "" {
		a.docMenuOpen = false
		return
	}

	closeMenu := func() { a.docMenuOpen = false }
	var actions []func()
	addAction := func(fn func()) int {
		idx := len(actions)
		actions = append(actions, fn)
		return idx
	}
	copyIdx := -1
	moveIdx := -1
	if !isHidden {
		copyIdx = addAction(func() {
			closeMenu()
			a.DuplicateWhiteboard(wbID)
		})
		moveIdx = addAction(func() {
			closeMenu()
			a.OpenMoveDialog(state.DocKindWhiteboard, wbID)
		})
	}
	pngIdx := addAction(func() {
		closeMenu()
		a.exportWhiteboardPNG(a.wbHandle, a.wbTitle)
	})
	svgIdx := addAction(func() {
		closeMenu()
		a.exportWhiteboardSVG(a.wbHandle, a.wbTitle)
	})
	focusIdx := addAction(func() {
		a.ToggleFocusMode()
	})
	hideIdx := -1
	if !isHidden {
		hideIdx = addAction(func() {
			closeMenu()
			a.HideWhiteboard(wbID)
		})
	}
	trashIdx := addAction(func() {
		closeMenu()
		a.DeleteWhiteboardToTrash(wbID)
		if isHidden {
			a.clearHiddenOpenItem("whiteboard", wbID)
		}
	})

	estH := float32(250)
	if isHidden {
		estH = 160
	}
	left, top, fitH, _ := placePopover(c, a.docMenuRect, design.AlignEnd, design.MenuWMD, estH, 460)
	ui.Overlay(c, func() {
		backdrop := ui.Box(c).Key("wb-docmenu-backdrop").
			Absolute().
			Top(0).
			Right(0).
			Bottom(0).
			Left(0).
			OnClick(closeMenu)
		navIdx := ui.Local(backdrop, "wbm-nav-idx", func() int { return -1 })
		if *navIdx >= len(actions) {
			*navIdx = len(actions) - 1
		}

		design.NewPopover("wb-docmenu-popover").
			Menu().
			Width(design.MenuWMD).
			Fit(fitH).
			MenuNav(design.MenuNav{
				Count: len(actions),
				Index: *navIdx,
				OnIndex: func(next int) {
					*navIdx = next
					a.st.Invalidate()
				},
				OnSelect: func(idx int) {
					if idx >= 0 && idx < len(actions) {
						actions[idx]()
					}
				},
				OnClose: func() {
					closeMenu()
					a.st.Invalidate()
				},
			}).
			Render(c, func(c *ui.Context) {
				if !isHidden {
					design.NewMenuItem("wbm-copy").Icon("copy").Label("Duplicate").Selected(*navIdx == copyIdx).OnClick(actions[copyIdx]).Render(c)
					design.NewMenuItem("wbm-move").Icon("folder-input").Label("Move to…").Selected(*navIdx == moveIdx).OnClick(actions[moveIdx]).Render(c)
				}
				design.NewMenuItem("wbm-export-png").Icon("image").Label("Export PNG…").Selected(*navIdx == pngIdx).OnClick(actions[pngIdx]).Render(c)
				design.NewMenuItem("wbm-export-svg").Icon("download").Label("Export SVG…").Selected(*navIdx == svgIdx).OnClick(actions[svgIdx]).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("wbm-focus").Icon("maximize").Label("Focus mode").Switch(a.focusMode).Selected(*navIdx == focusIdx).OnClick(actions[focusIdx]).Render(c)
				design.MenuSeparator(c)
				if !isHidden {
					design.NewMenuItem("wbm-hide").Icon("eye-off").Label("Hide").Selected(*navIdx == hideIdx).OnClick(actions[hideIdx]).Render(c)
				}
				design.NewMenuItem("wbm-trash").Icon("bin").Label("Move to Trash").Destructive(true).Selected(*navIdx == trashIdx).OnClick(actions[trashIdx]).Render(c)
			}).
			Absolute().
			Left(left).
			Top(top)
	})
}
