package shell

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type docShareSubItem struct {
	key       string
	icon      string
	label     string
	sepBefore bool
	run       func()
}

// renderDocMenu renders Mote's streamlined floating "…" document menu with progressive
// submenus for Page width (Standard / Wide / Full) and Share & Export.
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
		a.docMenuSubShare = false
	}
	isHomeNote := !isHidden && !isCollectionRec && strings.TrimSpace(prefs.HomeNoteID) == noteID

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
		a.docMenuSubShare = false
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
	moveIdx := -1
	saveTplIdx := -1
	homeIdx := -1
	if !isHidden {
		moveIdx = addAction(func() {
			closeMenu()
			a.OpenMoveDialog(state.DocKindNote, noteID)
		})
		saveTplIdx = addAction(func() {
			closeMenu()
			if isCollectionRec && recDBID != "" {
				a.SaveRecordAsCollectionTemplate(recDBID, noteID)
			} else {
				a.SaveNoteAsTemplate(noteID)
			}
		})
		if isHomeNote {
			homeIdx = addAction(func() {
				closeMenu()
				a.SetHomeNote("")
			})
		}
	}
	shareIdx := addAction(func() {
		a.docMenuSubWidth = false
		a.docMenuSubShare = !a.docMenuSubShare
		a.st.Invalidate()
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

	shareItems := []docShareSubItem{
		{
			key:   "dm-copy-link",
			icon:  "link",
			label: "Copy Deep Link",
			run: func() {
				closeMenu()
				a.CopyDeepLink(c, model.DeepLinkTarget{Kind: model.DeepLinkNote, Ref: noteID})
			},
		},
		{
			key:   "dm-copy-md",
			icon:  "clipboard",
			label: "Copy Markdown",
			run: func() {
				closeMenu()
				a.CopyNoteMarkdown(c, noteID)
			},
		},
		{
			key:       "dm-export-md",
			icon:      "download",
			label:     "Export Markdown…",
			sepBefore: true,
			run: func() {
				closeMenu()
				a.ExportNoteMarkdown(noteID)
			},
		},
		{
			key:   "dm-export-html",
			icon:  "file-code",
			label: "Export HTML…",
			run: func() {
				closeMenu()
				a.ExportNoteHTML(noteID)
			},
		},
		{
			key:   "dm-export-pdf",
			icon:  "file-text",
			label: "Export PDF…",
			run: func() {
				closeMenu()
				a.ExportNotePDF(noteID)
			},
		},
	}

	estH := float32(368)
	if isHomeNote {
		estH += 32
	}
	if isHidden {
		estH = 272
	}
	left, top, fitH, _ := placePopover(c, a.docMenuRect, design.AlignEnd, design.MenuWMD, estH, 500)

	ui.Overlay(c, func() {
		// Transparent backdrop to close menu when clicking outside main menu and submenus.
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
			if (a.docMenuSubWidth || a.docMenuSubShare) && el.Hovered() {
				a.docMenuSubWidth = false
				a.docMenuSubShare = false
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
				if next != shareIdx && a.docMenuSubShare {
					a.docMenuSubShare = false
				}
				a.st.Invalidate()
			},
			OnSelect: func(idx int) {
				if idx >= 0 && idx < len(actions) {
					actions[idx].run()
				}
			},
			OnClose: func() {
				if a.docMenuSubWidth || a.docMenuSubShare {
					a.docMenuSubWidth = false
					a.docMenuSubShare = false
					a.st.Invalidate()
					return
				}
				closeMenu()
				a.st.Invalidate()
			},
			OnSubmenu: func(idx int) {
				if idx == widthIdx && !a.docMenuSubWidth {
					a.docMenuSubShare = false
					a.docMenuSubWidth = true
					a.st.Invalidate()
				} else if idx == shareIdx && !a.docMenuSubShare {
					a.docMenuSubWidth = false
					a.docMenuSubShare = true
					a.st.Invalidate()
				}
			},
			OnParentMenu: func() {
				if a.docMenuSubWidth || a.docMenuSubShare {
					a.docMenuSubWidth = false
					a.docMenuSubShare = false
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
				// 1. View & Search (3 items)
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
				a.bindSubmenuHoverAndClick(widthEl, "dm-width", widthClicked, a.docMenuSubWidth, func() {
					a.docMenuSubShare = false
					a.docMenuSubWidth = true
				}, func() {
					a.docMenuSubWidth = false
				})

				dismissSubOnHover(design.NewMenuItem("dm-focus").
					Icon("maximize").
					Label("Focus mode").
					Switch(a.focusMode).
					Selected(*navIdx == focusIdx).
					OnClick(actions[focusIdx].run).
					Render(c))

				dismissSubOnHover(design.NewMenuItem("dm-find").
					Icon("search").
					Label("Find in page").
					Shortcut(design.FormatShortcut("⌘F")).
					Selected(*navIdx == findIdx).
					OnClick(actions[findIdx].run).
					Render(c))

				design.MenuSeparator(c)

				// 2. Document Actions & Progressive Share/Export Submenu
				dismissSubOnHover(design.NewMenuItem("dm-dup").
					Icon("copy").
					Label("Duplicate").
					Selected(*navIdx == dupIdx).
					OnClick(actions[dupIdx].run).
					Render(c))

				if !isHidden {
					dismissSubOnHover(design.NewMenuItem("dm-move").
						Icon("folder-input").
						Label("Move to…").
						Selected(*navIdx == moveIdx).
						OnClick(actions[moveIdx].run).
						Render(c))

					dismissSubOnHover(design.NewMenuItem("dm-save-tpl").
						Icon("template").
						Label("Save as template").
						Selected(*navIdx == saveTplIdx).
						OnClick(actions[saveTplIdx].run).
						Render(c))

					if isHomeNote && homeIdx >= 0 {
						dismissSubOnHover(design.NewMenuItem("dm-home-note").
							Icon("home").
							Label("Remove from Home").
							Selected(*navIdx == homeIdx).
							OnClick(actions[homeIdx].run).
							Render(c))
					}
				}

				var shareClicked bool
				shareEl := design.NewMenuItem("dm-share").
					Icon("upload").
					Label("Share & Export").
					Submenu(true).
					Selected(*navIdx == shareIdx).
					Open(a.docMenuSubShare).
					KeepFocus().
					OnClick(func() {
						shareClicked = true
					}).
					Render(c)
				a.docMenuShareRow = shareEl.Bounds()
				a.bindSubmenuHoverAndClick(shareEl, "dm-share", shareClicked, a.docMenuSubShare, func() {
					a.docMenuSubWidth = false
					a.docMenuSubShare = true
				}, func() {
					a.docMenuSubShare = false
				})

				design.MenuSeparator(c)

				// 3. Inspect (2 items)
				dismissSubOnHover(design.NewMenuItem("dm-history").
					Icon("history").
					Label("Version history").
					Selected(*navIdx == historyIdx).
					OnClick(actions[historyIdx].run).
					Render(c))

				dismissSubOnHover(design.NewMenuItem("dm-info").
					Icon("info").
					Label("Document info").
					Selected(*navIdx == infoIdx).
					OnClick(actions[infoIdx].run).
					Render(c))

				design.MenuSeparator(c)

				// 4. Lifecycle (2 items)
				if !isHidden {
					dismissSubOnHover(design.NewMenuItem("dm-hide").
						Icon("eye-off").
						Label("Hide").
						Selected(*navIdx == hideIdx).
						OnClick(actions[hideIdx].run).
						Render(c))
				}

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
		if a.docMenuSubShare {
			a.renderDocShareSubmenu(c, "dm-share-submenu", left, design.MenuWMD, a.docMenuShareRow, shareItems)
		}
	})
}

func (a *App) renderDocShareSubmenu(
	c *ui.Context,
	popoverID string,
	parentLeft, parentW float32,
	rowRect ui.Rect,
	items []docShareSubItem,
) {
	if len(items) == 0 {
		return
	}
	const subW = design.MenuWMD
	sepCount := 0
	for _, it := range items {
		if it.sepBefore {
			sepCount++
		}
	}
	subEstH := float32(12 + len(items)*int(design.MenuRowH) + sepCount*9)
	subLeft, subTop := placeFloatingSubmenu(c, parentLeft, parentW, rowRect, subW, subEstH)

	host := ui.Box(c).Key(popoverID + "-host")
	subIdx := ui.Local(host, popoverID+"-idx", func() int { return -1 })
	if *subIdx >= len(items) {
		*subIdx = len(items) - 1
	}

	subNav := design.MenuNav{
		Count: len(items),
		Index: *subIdx,
		OnIndex: func(next int) {
			*subIdx = next
			a.st.Invalidate()
		},
		OnSelect: func(idx int) {
			if idx >= 0 && idx < len(items) && items[idx].run != nil {
				items[idx].run()
			}
		},
		OnClose: func() {
			a.docMenuSubShare = false
			a.st.Invalidate()
		},
		OnParentMenu: func() {
			a.docMenuSubShare = false
			a.st.Invalidate()
		},
	}

	design.NewPopover(popoverID).
		Menu().
		Width(subW).
		Fit(340).
		MenuNav(subNav).
		Render(c, func(c *ui.Context) {
			for i, it := range items {
				item := it
				idx := i
				if item.sepBefore {
					design.MenuSeparator(c)
				}
				design.NewMenuItem(item.key).
					Icon(item.icon).
					Label(item.label).
					Selected(*subIdx == idx).
					OnClick(item.run).
					Render(c)
			}
		}).
		Absolute().
		Left(subLeft).
		Top(subTop)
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

	closeMenu := func() {
		a.docMenuOpen = false
		a.docMenuSubWidth = false
		a.docMenuSubShare = false
	}
	var actions []func()
	addAction := func(fn func()) int {
		idx := len(actions)
		actions = append(actions, fn)
		return idx
	}
	focusIdx := addAction(func() {
		a.ToggleFocusMode()
	})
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
	shareIdx := addAction(func() {
		a.docMenuSubShare = !a.docMenuSubShare
		a.st.Invalidate()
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

	shareItems := []docShareSubItem{
		{
			key:   "wbm-copy-link",
			icon:  "link",
			label: "Copy Deep Link",
			run: func() {
				closeMenu()
				a.CopyDeepLink(c, model.DeepLinkTarget{Kind: model.DeepLinkBoard, Ref: wbID})
			},
		},
		{
			key:   "wbm-copy-mermaid",
			icon:  "code",
			label: "Copy Mermaid",
			run: func() {
				closeMenu()
				a.CopyWhiteboardMermaid(c, a.wbHandle, wbID)
			},
		},
		{
			key:       "wbm-export-png",
			icon:      "image",
			label:     "Export PNG…",
			sepBefore: true,
			run: func() {
				closeMenu()
				a.exportWhiteboardPNG(a.wbHandle, a.wbTitle)
			},
		},
		{
			key:   "wbm-export-svg",
			icon:  "download",
			label: "Export SVG…",
			run: func() {
				closeMenu()
				a.exportWhiteboardSVG(a.wbHandle, a.wbTitle)
			},
		},
		{
			key:   "wbm-export-mermaid",
			icon:  "file-code",
			label: "Export Mermaid…",
			run: func() {
				closeMenu()
				a.ExportWhiteboardMermaid(a.wbHandle, wbID, a.wbTitle)
			},
		},
	}

	estH := float32(226)
	if isHidden {
		estH = 148
	}
	left, top, fitH, _ := placePopover(c, a.docMenuRect, design.AlignEnd, design.MenuWMD, estH, 420)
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

		dismissSubOnHover := func(el ui.Element) {
			if a.docMenuSubShare && el.Hovered() {
				a.docMenuSubShare = false
				a.st.Invalidate()
			}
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
					if next != shareIdx && a.docMenuSubShare {
						a.docMenuSubShare = false
					}
					a.st.Invalidate()
				},
				OnSelect: func(idx int) {
					if idx >= 0 && idx < len(actions) {
						actions[idx]()
					}
				},
				OnClose: func() {
					if a.docMenuSubShare {
						a.docMenuSubShare = false
						a.st.Invalidate()
						return
					}
					closeMenu()
					a.st.Invalidate()
				},
				OnSubmenu: func(idx int) {
					if idx == shareIdx && !a.docMenuSubShare {
						a.docMenuSubShare = true
						a.st.Invalidate()
					}
				},
				OnParentMenu: func() {
					if a.docMenuSubShare {
						a.docMenuSubShare = false
						a.st.Invalidate()
					}
				},
			}).
			Render(c, func(c *ui.Context) {
				dismissSubOnHover(design.NewMenuItem("wbm-focus").Icon("maximize").Label("Focus mode").Switch(a.focusMode).Selected(*navIdx == focusIdx).OnClick(actions[focusIdx]).Render(c))
				design.MenuSeparator(c)
				if !isHidden {
					dismissSubOnHover(design.NewMenuItem("wbm-copy").Icon("copy").Label("Duplicate").Selected(*navIdx == copyIdx).OnClick(actions[copyIdx]).Render(c))
					dismissSubOnHover(design.NewMenuItem("wbm-move").Icon("folder-input").Label("Move to…").Selected(*navIdx == moveIdx).OnClick(actions[moveIdx]).Render(c))
				}
				var shareClicked bool
				shareEl := design.NewMenuItem("wbm-share").
					Icon("upload").
					Label("Share & Export").
					Submenu(true).
					Selected(*navIdx == shareIdx).
					Open(a.docMenuSubShare).
					KeepFocus().
					OnClick(func() {
						shareClicked = true
					}).
					Render(c)
				a.docMenuShareRow = shareEl.Bounds()
				a.bindSubmenuHoverAndClick(shareEl, "wbm-share", shareClicked, a.docMenuSubShare, func() {
					a.docMenuSubShare = true
				}, func() {
					a.docMenuSubShare = false
				})
				design.MenuSeparator(c)
				if !isHidden {
					dismissSubOnHover(design.NewMenuItem("wbm-hide").Icon("eye-off").Label("Hide").Selected(*navIdx == hideIdx).OnClick(actions[hideIdx]).Render(c))
				}
				dismissSubOnHover(design.NewMenuItem("wbm-trash").Icon("bin").Label("Move to Trash").Destructive(true).Selected(*navIdx == trashIdx).OnClick(actions[trashIdx]).Render(c))
			}).
			Absolute().
			Left(left).
			Top(top)

		if a.docMenuSubShare {
			a.renderDocShareSubmenu(c, "wbm-share-submenu", left, design.MenuWMD, a.docMenuShareRow, shareItems)
		}
	})
}
