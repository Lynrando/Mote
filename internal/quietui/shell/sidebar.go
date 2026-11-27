package shell

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

func (a *App) renderSidebar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	sb := ui.Column(c).Key("quiet-sidebar").
		Width(a.sidebarWidth).
		Shrink(0).
		FillHeight()

	if !c.Vibrancy() || theme.OpaqueWindow() {
		sb.Background(theme.WindowBg())
	}

	sb.Children(func() {
		// 1. Top header row (h=48, clear of macOS traffic lights): draggable gap + single sidebar collapse toggle.
		ui.Row(c).Key("sb-header").
			FillWidth().
			Height(HeaderH).
			Padding(0, SBX+4, 0, trafficLightsInset(c)).
			AlignItems(ui.Center).
			Shrink(0).
			Children(func() {
				ui.Box(c).Key("sb-drag-gap").Grow(1).FillHeight().DragWindow()

				design.GhostButton("sb-toggle").
					Icon("sidebar").
					OnWash().
					Tooltip("收起侧栏 (⌘\\)").
					OnClick(func() { a.ToggleSidebar() }).
					Render(c).
					Label("收起侧栏")
			})

		// 2. Single "主页" navigation row (h=30, r=9, 18pt home icon, root drop target).
		ui.Column(c).Key("sb-nav-wrap").FillWidth().Padding(0, SBX).Gap(SBRowGap).Shrink(0).Children(func() {
			a.renderSidebarHomeRow(c, target.Kind == state.NavHome || target.Kind == state.NavWhiteboards)
			a.renderSidebarDocsHeader(c, prefs)
		})

		// 3. Unified collapsible multi-level Folder + Note + Whiteboard tree.
		sc := ui.Scroll(c).Key("sb-tree-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth()
		design.ApplyScrollbar(sc, 0)
		sc.Children(func() {
			ui.Column(c).Key("sb-tree-list").
				FillWidth().
				Padding(2, SBX, 12, SBX).
				Gap(SBRowGap).
				Children(func() {
					tree := buildWorkspaceTree(snap.Folders, snap.Notes, snap.Whiteboards)
					allDocs := state.BuildUnifiedDocs(snap)
					a.renderSidebarTree(c, snap, prefs, tree, allDocs, target)
				})
		})

		// 4. Bottom-pinned single "设置" footer row (px=14, pt=6, pb=10, h=30, r=9, zero banners).
		ui.Box(c).Key("sb-footer").
			FillWidth().
			Padding(6, SBX, 10, SBX).
			Shrink(0).
			Children(func() {
				a.renderSidebarFooterRow(c)
			})
	})
}

func (a *App) renderSidebarFooterRow(c *ui.Context) {
	active := a.route == RouteSettings
	btn := ui.ButtonBase(c.Key("sb-settings-btn")).
		Label("设置").
		FillWidth().
		Height(SBRowH).
		Padding(0, 6, 0, 6).
		Radius(SBRowR).
		Row().
		Gap(9).
		Justify(ui.Start).
		AlignItems(ui.Center).
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() { a.OpenSettings() })

	if active {
		btn.Background(theme.SidebarSelected())
	} else if btn.Hovered() {
		btn.Background(theme.SidebarHover())
	}

	fg := theme.SidebarText()
	if active {
		fg = theme.SidebarTextOn()
	}

	btn.Children(func() {
		ui.Row(c).Size(20, 20).Center().Shrink(0).Children(func() {
			design.Icon(c, "settings", SBRowIcon, theme.IconColor())
		})
		ui.Text(c, "设置").
			SingleLine().
			Grow(1).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(theme.UIFont()).
			FixedLineHeight(20).
			TextColor(fg)
	})
}

func (a *App) renderSidebarResizer(c *ui.Context) {
	winW, _ := c.Size()
	handle := ui.Box(c).Key("sb-resizer").
		Absolute().
		Top(0).
		Bottom(0).
		Left(a.sidebarWidth - 6).
		Width(15).
		Cursor(ui.CursorResizeEW).
		HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown:
				if ev.Button != 0 {
					return false
				}
				a.sidebarResizing = true
				a.sidebarResizeStartX = ev.X
				a.sidebarResizeStartW = a.sidebarWidth
				return true
			case ui.InputPointerMove:
				if !a.sidebarResizing {
					return false
				}
				delta := ev.X - a.sidebarResizeStartX
				next := clampSidebarWidthForWindow(a.sidebarWidth+delta, winW)
				if next != a.sidebarWidth {
					a.sidebarWidth = next
				}
				return true
			case ui.InputPointerUp:
				if !a.sidebarResizing {
					return false
				}
				a.sidebarResizing = false
				finalW := clampSidebarWidthForWindow(a.sidebarWidth, winW)
				a.sidebarWidth = finalW
				_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
					p.SidebarWidth = finalW
				})
				a.sidebarPrefSynced = a.st.Prefs().SidebarWidth
				return true
			}
			return false
		})

	lit := handle.Hovered() || a.sidebarResizing
	handle.Children(func() {
		bar := ui.Box(c).
			Absolute().
			Top(0).
			Bottom(0).
			Left(5).
			Width(2).
			Radius(1)
		if lit {
			bar.Background(theme.Primary())
		}
	})
}

func (a *App) wrapSidebarRootDropTarget(c *ui.Context, prefix string, child func()) {
	fDrop := ui.Box(c).Key(prefix + "-fdrop").FillWidth().Radius(SBRowR)
	over := false
	if p, ok := ui.DragOver[state.DragFolderPayload](fDrop); ok && p.FolderID != "" {
		over = true
	}
	if p, ok := ui.Drop[state.DragFolderPayload](fDrop); ok && p.FolderID != "" {
		a.MoveFolderToParent(p.FolderID, nil)
	}
	fDrop.Children(func() {
		nDrop := ui.Box(c).Key(prefix + "-ndrop").FillWidth().Radius(SBRowR)
		if p, ok := ui.DragOver[state.DragNotePayload](nDrop); ok && p.NoteID != "" {
			over = true
		}
		if p, ok := ui.Drop[state.DragNotePayload](nDrop); ok && p.NoteID != "" {
			a.MoveNoteToFolder(p.NoteID, nil)
		}
		nDrop.Children(func() {
			wDrop := ui.Box(c).Key(prefix + "-wdrop").FillWidth().Radius(SBRowR)
			if p, ok := ui.DragOver[state.DragWhiteboardPayload](wDrop); ok && p.WhiteboardID != "" {
				over = true
			}
			if p, ok := ui.Drop[state.DragWhiteboardPayload](wDrop); ok && p.WhiteboardID != "" {
				a.MoveWhiteboardToFolder(p.WhiteboardID, nil)
			}
			if over {
				wDrop.Background(theme.SidebarDrop()).Border(1, theme.SidebarFieldEdge())
			}
			wDrop.Children(child)
		})
	})
}

func (a *App) renderSidebarHomeRow(c *ui.Context, active bool) {
	a.wrapSidebarRootDropTarget(c, "sb-root-home", func() {
		row := ui.ButtonBase(c.Key("sb-nav-home")).
			Label("主页").
			FillWidth().
			Height(SBRowH).
			Padding(0, 6, 0, 6).
			Radius(SBRowR).
			Row().
			Gap(9).
			Justify(ui.Start).
			AlignItems(ui.Center).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			OnClick(func() { a.OpenHome() })

		if active {
			row.Background(theme.SidebarSelected())
		} else if row.Hovered() {
			row.Background(theme.SidebarHover())
		}

		fg := theme.SidebarText()
		weight := 400
		if active {
			fg = theme.SidebarTextOn()
			weight = 500
		}

		row.Children(func() {
			ui.Row(c).Size(20, 20).Center().Shrink(0).Children(func() {
				design.Icon(c, "home", SBRowIcon, theme.IconColor())
			})
			ui.Text(c, "主页").
				SingleLine().
				Grow(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(theme.UIFont()).
				FontWeight(weight).
				FixedLineHeight(20).
				TextColor(fg)
		})
	})
}

func (a *App) renderSidebarDocsHeader(c *ui.Context, _ state.UIPrefs) {
	ui.Box(c).FillWidth().Margin(10, 0, 2, 0).Children(func() {
		a.wrapSidebarRootDropTarget(c, "sb-root-docs", func() {
			ui.Row(c).Key("sb-docs-header").
				FillWidth().
				Height(SBRowH).
				Padding(0, 2, 0, 8).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Children(func() {
					ui.Text(c, "我的文档").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(theme.UIFontSmall()).
						FontWeight(500).
						TextColor(theme.SidebarSection())

					ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
						var sortBtn ui.Element
						sortBtn = design.GhostButton("sb-sort-btn").
							Size(design.ButtonXs).
							OnWash().
							Icon("list-filter").
							Selected(a.sbSortMenuOpen || a.sbTreeFilter != "").
							Tooltip("排序与筛选").
							OnClick(func() {
								wasOpen := a.sbSortMenuOpen
								a.closeAllMenus()
								if !wasOpen {
									a.sbSortMenuRect = sortBtn.Bounds()
									a.sbSortMenuOpen = true
								}
							}).
							Render(c).
							Label("排序与筛选")

						var addBtn ui.Element
						addBtn = design.GhostButton("sb-add-btn").
							Size(design.ButtonXs).
							OnWash().
							Icon("plus").
							Selected(a.sbAddMenuOpen).
							Tooltip("新建笔记、白板或文件夹").
							OnClick(func() {
								wasOpen := a.sbAddMenuOpen
								a.closeAllMenus()
								if !wasOpen {
									a.sbAddMenuRect = addBtn.Bounds()
									a.sbAddMenuOpen = true
								}
							}).
							Render(c).
							Label("新建")
					})
				})
		})
	})
}

func filterSidebarDocs(docs []state.DocItem, filter string) []state.DocItem {
	switch filter {
	case "note":
		return state.FilterUnifiedDocs(docs, state.DocFilterOptions{Kind: state.DocKindNote})
	case "whiteboard":
		return state.FilterUnifiedDocs(docs, state.DocFilterOptions{Kind: state.DocKindWhiteboard})
	case "favorites":
		return state.FilterUnifiedDocs(docs, state.DocFilterOptions{FavoritesOnly: true})
	default:
		return docs
	}
}

func (a *App) renderSidebarTree(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	tree workspaceTree,
	allDocs []state.DocItem,
	target state.NavTarget,
) {
	sortMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)
	filteredAll := filterSidebarDocs(allDocs, a.sbTreeFilter)

	var walkFolder func(node *folderTreeNode, depth int)
	walkFolder = func(node *folderTreeNode, depth int) {
		f := node.Info
		openVal := a.folderOpen[f.ID]
		isActive := target.Kind == state.NavFolder && target.ID == f.ID
		renaming := a.inlineRenameKind == rowMenuFolder && a.inlineRenameID == f.ID

		// Drop target for dragging folders, notes, or whiteboards into this folder.
		fDrop := ui.Box(c).Key("sb-fdrop-f-" + f.ID).FillWidth().Radius(SBRowR)
		over := false
		if p, ok := ui.DragOver[state.DragFolderPayload](fDrop); ok && p.FolderID != "" && p.FolderID != f.ID {
			over = true
		}
		if p, ok := ui.Drop[state.DragFolderPayload](fDrop); ok && p.FolderID != "" && p.FolderID != f.ID {
			id := f.ID
			a.MoveFolderToParent(p.FolderID, &id)
		}
		fDrop.Children(func() {
			nDrop := ui.Box(c).Key("sb-fdrop-n-" + f.ID).FillWidth().Radius(SBRowR)
			if p, ok := ui.DragOver[state.DragNotePayload](nDrop); ok && p.NoteID != "" {
				over = true
			}
			if p, ok := ui.Drop[state.DragNotePayload](nDrop); ok && p.NoteID != "" {
				id := f.ID
				a.MoveNoteToFolder(p.NoteID, &id)
			}
			nDrop.Children(func() {
				wDrop := ui.Box(c).Key("sb-fdrop-w-" + f.ID).FillWidth().Radius(SBRowR)
				if p, ok := ui.DragOver[state.DragWhiteboardPayload](wDrop); ok && p.WhiteboardID != "" {
					over = true
				}
				if p, ok := ui.Drop[state.DragWhiteboardPayload](wDrop); ok && p.WhiteboardID != "" {
					id := f.ID
					a.MoveWhiteboardToFolder(p.WhiteboardID, &id)
				}
				if over {
					wDrop.Background(theme.SidebarDrop()).Border(1, theme.SidebarFieldEdge())
				}

				wDrop.Children(func() {
					indent := 6 + float32(depth)*SBIndent
					row := ui.Row(c).Key("sb-folder-" + f.ID).
						FillWidth().
						Height(SBRowH).
						Padding(0, 4, 0, indent).
						Gap(4).
						Radius(SBRowR).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer)

					if !renaming {
						row.Drag(state.DragFolderPayload{FolderID: f.ID, Name: f.Name})
					}

					hovered := row.Hovered()
					menuOpen := a.rowMenuKind == rowMenuFolder && a.rowMenuID == f.ID
					if isActive {
						row.Background(theme.SidebarSelected())
					} else if hovered || menuOpen {
						row.Background(theme.SidebarHover())
					}

					var childAction bool
					row.Children(func() {
						// Expand/collapse chevron
						chev := ui.ButtonBase(c.Key("sb-ftog-" + f.ID)).
							Label("展开或收起文件夹").
							Size(18, 18).
							Radius(4).
							Center().
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Shrink(0)
						chevIcon := "chevron-right"
						if openVal {
							chevIcon = "chevron-down"
						}
						chev.Children(func() {
							design.Icon(c, chevIcon, 12, theme.SidebarChevron())
						})
						if chev.Clicked() {
							childAction = true
							a.folderOpen[f.ID] = !openVal
						}

						// Folder icon (18pt)
						folderIcon := "folder"
						if openVal {
							folderIcon = "folder-open"
						}
						ui.Row(c).Size(20, 20).Center().Shrink(0).Children(func() {
							design.Icon(c, folderIcon, SBRowIcon, theme.IconColor())
						})

						if renaming {
							childAction = true
							a.renderSidebarInlineRenameInput(c, "sb-frename-"+f.ID)
						} else {
							fg := theme.SidebarText()
							weight := 400
							if isActive {
								fg = theme.SidebarTextOn()
								weight = 500
							}
							ui.Text(c, f.Name).
								SingleLine().
								Grow(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(theme.UIFont()).
								FontWeight(weight).
								FixedLineHeight(20).
								TextColor(fg)

							if hovered || menuOpen {
								var moreBtn ui.Element
								moreBtn = design.GhostButton("sb-fmore-" + f.ID).
									Size(design.ButtonXs).
									OnWash().
									Icon("ellipsis").
									Selected(menuOpen).
									OnClick(func() {
										childAction = true
										a.openSidebarRowMenu(rowMenuFolder, f.ID, f.Name, false, f.ParentID != nil && *f.ParentID != "", moreBtn.Bounds())
									}).
									Render(c).
									Label("文件夹操作")
							} else if cnt := state.FolderItemCount(snap, f.ID); cnt > 0 {
								ui.Text(c, fmt.Sprintf("%d", cnt)).
									SingleLine().
									Shrink(0).
									Padding(0, 4).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
							}
						}
					})

					if row.RightClicked() {
						a.openSidebarRowMenu(rowMenuFolder, f.ID, f.Name, false, f.ParentID != nil && *f.ParentID != "", row.Bounds())
					} else if !childAction && !renaming && row.Clicked() {
						a.OpenFolder(f.ID)
					}
				})
			})
		})

		if a.folderOpen[f.ID] {
			for _, child := range node.Children {
				walkFolder(child, depth+1)
			}
			folderDocs := unifiedDocsInFolder(filteredAll, f.ID, sortMode, prefs.ManualOrder)
			for _, doc := range folderDocs {
				a.renderSidebarDocRow(c, "sb-fdoc-"+string(doc.Kind)+"-"+doc.ID, doc, depth+1, target.Equal(doc.NavTarget()))
			}
		}
	}

	for _, rootF := range tree.RootFolders {
		walkFolder(rootF, 0)
	}

	rootDocs := unifiedDocsInFolder(filteredAll, "", sortMode, prefs.ManualOrder)
	for _, doc := range rootDocs {
		a.renderSidebarDocRow(c, "sb-rdoc-"+string(doc.Kind)+"-"+doc.ID, doc, 0, target.Equal(doc.NavTarget()))
	}

	if len(tree.RootFolders) == 0 && len(rootDocs) == 0 {
		hint := "暂无文档"
		if a.sbTreeFilter != "" {
			hint = "无匹配文档"
		}
		ui.Text(c, hint).
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			TextColor(design.ColorMutedForeground()).
			Padding(10, 8)
	}
}

func (a *App) renderSidebarDocRow(
	c *ui.Context,
	key string,
	doc state.DocItem,
	depth int,
	active bool,
) {
	title := doc.DisplayTitle()
	targetKind := rowMenuNote
	if doc.Kind == state.DocKindWhiteboard {
		targetKind = rowMenuWhiteboard
	}
	renaming := a.inlineRenameKind == targetKind && a.inlineRenameID == doc.ID
	indent := 6 + float32(depth)*SBIndent
	hasFolder := doc.FolderID != nil && strings.TrimSpace(*doc.FolderID) != ""

	row := ui.Row(c).Key(key).
		FillWidth().
		Height(SBRowH).
		Padding(0, 4, 0, indent+18).
		Gap(6).
		Radius(SBRowR).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)

	if !renaming {
		if doc.Kind == state.DocKindWhiteboard {
			row.Drag(state.DragWhiteboardPayload{
				WhiteboardID: doc.ID,
				Title:        title,
				FolderPath:   doc.FolderPath,
			})
		} else {
			row.Drag(state.DragNotePayload{
				NoteID:     doc.ID,
				Title:      title,
				FolderPath: doc.FolderPath,
				Excerpt:    doc.Excerpt,
			})
		}
	}

	hovered := row.Hovered()
	menuOpen := a.rowMenuKind == targetKind && a.rowMenuID == doc.ID
	if active {
		row.Background(theme.SidebarSelected())
	} else if hovered || menuOpen {
		row.Background(theme.SidebarHover())
	}

	var childAction bool
	row.Children(func() {
		iconCol := theme.IconMuted()
		fg := theme.SidebarText()
		weight := 400
		if active {
			iconCol = theme.IconColor()
			fg = theme.SidebarTextOn()
			weight = 500
		}

		ui.Row(c).Size(20, 20).Center().Shrink(0).Children(func() {
			design.Icon(c, docKindIconName(doc.Kind), SBRowIcon, iconCol)
		})

		if renaming {
			childAction = true
			a.renderSidebarInlineRenameInput(c, key+":rename")
		} else {
			ui.Text(c, title).
				SingleLine().
				Grow(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(theme.UIFont()).
				FontWeight(weight).
				FixedLineHeight(20).
				TextColor(fg)

			if hovered || menuOpen {
				var moreBtn ui.Element
				moreBtn = design.GhostButton(key + ":more").
					Size(design.ButtonXs).
					OnWash().
					Icon("ellipsis").
					Selected(menuOpen).
					OnClick(func() {
						childAction = true
						a.openSidebarRowMenu(targetKind, doc.ID, title, doc.Pinned, hasFolder, moreBtn.Bounds())
					}).
					Render(c).
					Label("文档操作")
			} else if doc.Pinned {
				ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
					design.Icon(c, "pin", 12, theme.Pinned())
				})
			}
		}
	})

	if row.RightClicked() {
		a.openSidebarRowMenu(targetKind, doc.ID, title, doc.Pinned, hasFolder, row.Bounds())
	} else if !childAction && !renaming && row.Clicked() {
		if doc.Kind == state.DocKindWhiteboard {
			a.OpenWhiteboard(doc.ID)
		} else {
			a.OpenNote(doc.ID)
		}
	}
}

func (a *App) startInlineRename(kind rowMenuTargetKind, id, current string) {
	a.closeAllMenus()
	a.inlineRenameKind = kind
	a.inlineRenameID = id
	a.inlineRenameText = strings.TrimSpace(current)
	a.inlineRenameFocus = true
	a.st.Invalidate()
}

func (a *App) commitInlineRename() {
	kind := a.inlineRenameKind
	id := a.inlineRenameID
	next := strings.TrimSpace(a.inlineRenameText)
	a.inlineRenameKind = rowMenuNone
	a.inlineRenameID = ""
	a.inlineRenameText = ""
	a.inlineRenameFocus = false
	if kind == rowMenuNone || id == "" || next == "" {
		return
	}
	switch kind {
	case rowMenuFolder:
		a.RenameFolder(id, next)
	case rowMenuWhiteboard:
		a.saveWhiteboardTitle(id, next)
	case rowMenuNote:
		a.RenameNote(id, next)
	}
}

func (a *App) cancelInlineRename() {
	a.inlineRenameKind = rowMenuNone
	a.inlineRenameID = ""
	a.inlineRenameText = ""
	a.inlineRenameFocus = false
}

func (a *App) renderSidebarInlineRenameInput(c *ui.Context, id string) {
	fieldEl := design.TextField(c, id, &a.inlineRenameText, "输入名称…",
		design.WithFieldSize(design.FieldSm),
		design.WithOnSubmit(func(string) { a.commitInlineRename() }),
	)
	fieldEl.Grow(1).MinWidth(40).Height(24)
	if a.inlineRenameFocus {
		fieldEl.Focus()
		a.inlineRenameFocus = false
	}
	if fieldEl.Shortcut(0, ui.KeyEscape) {
		a.cancelInlineRename()
	} else if fieldEl.FocusLeft() {
		a.commitInlineRename()
	}
}

func (a *App) openSidebarRowMenu(kind rowMenuTargetKind, id, title string, pinned, hasParent bool, rect ui.Rect) {
	wasSame := a.rowMenuKind == kind && a.rowMenuID == id
	a.closeAllMenus()
	if wasSame {
		return
	}
	a.rowMenuKind = kind
	a.rowMenuID = id
	a.rowMenuTitle = title
	a.rowMenuPinned = pinned
	a.rowMenuHasParent = hasParent
	a.rowMenuAnchorRect = rect
	a.st.Invalidate()
}

func (a *App) renderSidebarMenus(c *ui.Context, _ state.WorkspaceSnapshot, prefs state.UIPrefs) {
	// 1. Sort & Filter Popover Menu
	if a.sbSortMenuOpen {
		sortMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)
		left, top, fitH, _ := placePopover(c, a.sbSortMenuRect, design.AlignStart, design.MenuWSM, 320, 420)
		ui.Overlay(c, func() {
			design.NewPopover("sb-sort-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				OnClickOutside(func() { a.sbSortMenuOpen = false }).
				Render(c, func(c *ui.Context) {
					design.MenuLabel(c, "排序方式")
					setSort := func(mode string) {
						a.sbSortMenuOpen = false
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) { p.HomeSortMode = mode })
					}
					design.NewMenuItem("sbs-updated").Label("最近更新").Checked(sortMode == state.SortModeUpdated).OnClick(func() { setSort(state.SortModeUpdated) }).Render(c)
					design.NewMenuItem("sbs-created").Label("创建时间").Checked(sortMode == state.SortModeCreated).OnClick(func() { setSort(state.SortModeCreated) }).Render(c)
					design.NewMenuItem("sbs-title").Label("按标题排序").Checked(sortMode == state.SortModeTitle).OnClick(func() { setSort(state.SortModeTitle) }).Render(c)
					design.NewMenuItem("sbs-manual").Label("手动排序").Checked(sortMode == state.SortModeManual).OnClick(func() { setSort(state.SortModeManual) }).Render(c)
					design.MenuSeparator(c)
					design.MenuLabel(c, "筛选类型")
					setFilter := func(f string) {
						a.sbTreeFilter = f
						a.sbSortMenuOpen = false
					}
					design.NewMenuItem("sbf-all").Icon("list-filter").Label("全部文档").Checked(a.sbTreeFilter == "").OnClick(func() { setFilter("") }).Render(c)
					design.NewMenuItem("sbf-note").Icon("doc").Label("仅显示笔记").Checked(a.sbTreeFilter == "note").OnClick(func() { setFilter("note") }).Render(c)
					design.NewMenuItem("sbf-wb").Icon("board").Label("仅显示白板").Checked(a.sbTreeFilter == "whiteboard").OnClick(func() { setFilter("whiteboard") }).Render(c)
					design.NewMenuItem("sbf-fav").Icon("star").Label("仅显示收藏").Checked(a.sbTreeFilter == "favorites").OnClick(func() { setFilter("favorites") }).Render(c)
				}).
				Absolute().
				Left(left).
				Top(top)
		})
	}

	// 2. "+" Create Popover Menu (新建笔记 / 新建白板 / 新建文件夹 / 导入)
	if a.sbAddMenuOpen {
		left, top, fitH, _ := placePopover(c, a.sbAddMenuRect, design.AlignStart, design.MenuWSM, 160, 320)
		ui.Overlay(c, func() {
			design.NewPopover("sb-add-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				OnClickOutside(func() { a.sbAddMenuOpen = false }).
				Render(c, func(c *ui.Context) {
					design.NewMenuItem("sba-note").Icon("file-plus").Label("新建笔记").Shortcut("⌘N").OnClick(func() {
						a.sbAddMenuOpen = false
						a.CreateNoteAndOpen(nil)
					}).Render(c)
					design.NewMenuItem("sba-wb").Icon("board").Label("新建白板").OnClick(func() {
						a.sbAddMenuOpen = false
						a.CreateWhiteboardAndOpen(nil)
					}).Render(c)
					design.NewMenuItem("sba-folder").Icon("folder-plus").Label("新建文件夹").OnClick(func() {
						a.sbAddMenuOpen = false
						a.OpenCreateFolderDialog(nil)
					}).Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem("sba-import").Icon("import").Label("导入").OnClick(func() {
						a.sbAddMenuOpen = false
						a.TriggerImport()
					}).Render(c)
				}).
				Absolute().
				Left(left).
				Top(top)
		})
	}

	// 3. Per-row "…" Popover Menu
	if a.rowMenuKind != rowMenuNone && a.rowMenuID != "" {
		kind := a.rowMenuKind
		id := a.rowMenuID
		title := a.rowMenuTitle
		pinned := a.rowMenuPinned
		left, top, fitH, _ := placePopover(c, a.rowMenuAnchorRect, design.AlignStart, design.MenuWSM, 210, 360)
		ui.Overlay(c, func() {
			design.NewPopover("sb-row-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				OnClickOutside(func() {
					a.rowMenuKind = rowMenuNone
					a.rowMenuID = ""
				}).
				Render(c, func(c *ui.Context) {
					if kind == rowMenuFolder {
						design.NewMenuItem("rm-f-note").Icon("file-plus").Label("新建笔记").OnClick(func() {
							a.closeAllMenus()
							fid := id
							a.CreateNoteAndOpen(&fid)
						}).Render(c)
						design.NewMenuItem("rm-f-wb").Icon("board").Label("新建白板").OnClick(func() {
							a.closeAllMenus()
							fid := id
							a.CreateWhiteboardAndOpen(&fid)
						}).Render(c)
						design.NewMenuItem("rm-f-sub").Icon("folder-plus").Label("新建子文件夹").OnClick(func() {
							a.closeAllMenus()
							fid := id
							a.OpenCreateFolderDialog(&fid)
						}).Render(c)
						design.MenuSeparator(c)
						design.NewMenuItem("rm-f-rename").Icon("pencil").Label("重命名").Shortcut("F2").OnClick(func() {
							a.startInlineRename(rowMenuFolder, id, title)
						}).Render(c)
						design.MenuSeparator(c)
						design.NewMenuItem("rm-f-del").Icon("bin").Label("删除").Destructive(true).OnClick(func() {
							a.closeAllMenus()
							a.DeleteFolderToTrash(id)
						}).Render(c)
						return
					}

					pinLabel := "收藏"
					pinIcon := "star"
					if pinned {
						pinLabel = "取消收藏"
						pinIcon = "pin-off"
					}
					docKind := state.DocKindNote
					if kind == rowMenuWhiteboard {
						docKind = state.DocKindWhiteboard
					}

					design.NewMenuItem("rm-rename").Icon("pencil").Label("重命名").OnClick(func() {
						a.startInlineRename(kind, id, title)
					}).Render(c)
					design.NewMenuItem("rm-pin").Icon(pinIcon).Label(pinLabel).OnClick(func() {
						a.closeAllMenus()
						if kind == rowMenuWhiteboard {
							a.ToggleWhiteboardPin(id, pinned)
						} else {
							a.ToggleNotePin(id, pinned)
						}
					}).Render(c)
					design.NewMenuItem("rm-move").Icon("folder-input").Label("移动到").OnClick(func() {
						a.OpenMoveDialog(docKind, id)
					}).Render(c)
					design.NewMenuItem("rm-copy").Icon("copy").Label("创建副本").OnClick(func() {
						a.closeAllMenus()
						if kind == rowMenuWhiteboard {
							a.DuplicateWhiteboard(id)
						} else {
							a.DuplicateNote(id)
						}
					}).Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem("rm-del").Icon("bin").Label("删除").Destructive(true).OnClick(func() {
						a.closeAllMenus()
						if kind == rowMenuWhiteboard {
							a.DeleteWhiteboardToTrash(id)
						} else {
							a.DeleteNoteToTrash(id)
						}
					}).Render(c)
				}).
				Absolute().
				Left(left).
				Top(top)
		})
	}
}
