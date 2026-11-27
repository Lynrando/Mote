package shell

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

func (a *App) renderSidebar(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	bar := c.TitleBar()
	barH := max(bar.Height, 44)
	trafficSafe := max(bar.Left+6, 76)

	sb := ui.Column(c).Key("mote-sidebar").
		Width(a.sidebarWidth).
		Shrink(0).
		FillHeight().
		Padding(0, 10, 10, 10).
		Gap(2)

	if !c.Vibrancy() {
		sb.Background(pal.BgSidebar)
	}

	sb.Children(func() {
		// 1. Frameless top bar: macOS traffic-light safe drag strip + single restrained [|] collapse icon.
		ui.Row(c).Key("sb-topbar").
			FillWidth().
			Height(barH).
			AlignItems(ui.Center).
			Children(func() {
				ui.Row(c).Key("sb-drag-top").Grow(1).MinWidth(trafficSafe).FillHeight().DragWindow()

				collapseBtn := action.ActionIcon(c.Key("sb-collapse-btn"), lucide.PanelLeftClose(), action.ActionIconProps{
					Size:      lobetheme.Small,
					GlyphSize: 15,
					BlockSize: 28,
					Title:     "收起侧栏 (⌘\\)",
				})
				collapseBtn.TextColor(pal.TextSecondary)
				if collapseBtn.Clicked() {
					a.ToggleSidebar()
				}
			})

		// 2. Primary navigation: ONLY 1 rounded active pill "主页" (also root drop target).
		homeActive := target.Kind == state.NavHome || target.Kind == state.NavWhiteboards
		a.renderSidebarHomePill(c, pal, homeActive)

		// 3. "我的文档" section header with ONLY 2 micro-icons (sort/filter + "+") and root drop target.
		a.renderSidebarDocsHeader(c, pal, prefs)

		// 4. Unified multi-level folder / note / whiteboard tree directly beneath "我的文档".
		ui.Scroll(c).Key("sb-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(2).Padding(2, 0, 8, 0).Children(func() {
				tree := buildWorkspaceTree(snap.Folders, snap.Notes, snap.Whiteboards)
				allDocs := state.BuildUnifiedDocs(snap)
				a.renderSidebarFolderTree(c, pal, snap, prefs, tree, allDocs, target)
			})
		})

		// 5. Bottom fixed area: ONLY single borderless "设置" entry pinned to bottom-left.
		ui.Row(c).Key("sb-bottom").FillWidth().Padding(4, 0, 0, 0).Children(func() {
			settingsBtn := ui.ButtonBase(c.Key("sb-settings-btn")).
				Label("设置").
				FillWidth().
				Height(32).
				PaddingX(10).
				Radius(theme.RadiusPill).
				Row().
				Gap(8).
				Justify(ui.Start).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)
			hovered := settingsBtn.Hovered()
			if a.settingsOpen {
				settingsBtn.Background(pal.BgPillActive)
			} else if hovered {
				settingsBtn.Background(pal.BgHover)
			}
			settingsBtn.Children(func() {
				fg := pal.TextSecondary
				if a.settingsOpen || hovered {
					fg = pal.Text
				}
				ui.Icon(c, lucide.Settings()).FontSize(14).TextColor(fg)
				ui.Text(c, "设置").FontSize(13).FontWeight(400).TextColor(fg).Grow(1).Shrink(1).SingleLine()
			})
			if settingsBtn.Clicked() {
				a.OpenSettings()
			}
		})
	})
}

func (a *App) renderSidebarResizer(c *ui.Context, pal theme.Palette) {
	handle := ui.Box(c).Key("sb-resizer").
		Width(4).
		Shrink(0).
		FillHeight().
		Cursor(ui.CursorResizeEW).
		HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown:
				if ev.Button != 0 {
					return false
				}
				a.sidebarResizing = true
				a.sidebarResizeOriginX = ev.X
				a.sidebarResizeStartW = a.sidebarWidth
				return true
			case ui.InputPointerMove:
				if !a.sidebarResizing {
					return false
				}
				// ev.X is local to the 4px handle which moves with sidebarWidth.
				delta := ev.X - a.sidebarResizeOriginX
				next := clampSidebarWidth(a.sidebarWidth + delta)
				if next != a.sidebarWidth {
					a.sidebarWidth = next
				}
				return true
			case ui.InputPointerUp:
				if !a.sidebarResizing {
					return false
				}
				a.sidebarResizing = false
				finalW := clampSidebarWidth(a.sidebarWidth)
				_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
					p.SidebarWidth = finalW
				})
				return true
			}
			return false
		})

	if handle.Hovered() || a.sidebarResizing {
		handle.Background(pal.Primary.Alpha(0.35))
	} else {
		if !c.Vibrancy() {
			handle.Background(pal.BgSidebar)
		}
		handle.BorderWidth(0, theme.BorderHairline, 0, 0).BorderColor(pal.DividerHairline)
	}
}

func (a *App) wrapSidebarRootDropTarget(c *ui.Context, pal theme.Palette, prefix string, child func()) {
	folderDrop := ui.Box(c).Key(prefix + "-folder").FillWidth().Radius(theme.RadiusPill)
	dropOver := false
	if payload, ok := ui.DragOver[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" {
		dropOver = true
	}
	if payload, ok := ui.Drop[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" {
		a.moveFolderToParent(payload.FolderID, nil)
	}

	folderDrop.Children(func() {
		noteDrop := ui.Box(c).Key(prefix + "-note").FillWidth().Radius(theme.RadiusPill)
		if payload, ok := ui.DragOver[state.DragNotePayload](noteDrop); ok && payload.NoteID != "" {
			dropOver = true
		}
		if payload, ok := ui.Drop[state.DragNotePayload](noteDrop); ok && payload.NoteID != "" {
			a.moveNoteToFolder(payload.NoteID, nil)
		}

		noteDrop.Children(func() {
			wbDrop := ui.Box(c).Key(prefix + "-wb").FillWidth().Radius(theme.RadiusPill)
			if payload, ok := ui.DragOver[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
				dropOver = true
			}
			if payload, ok := ui.Drop[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
				a.moveWhiteboardToFolder(payload.WhiteboardID, nil)
			}
			if dropOver {
				wbDrop.Background(pal.PrimarySoft).Border(1, pal.Primary)
			}
			wbDrop.Children(child)
		})
	})
}

func (a *App) renderSidebarHomePill(c *ui.Context, pal theme.Palette, active bool) {
	a.wrapSidebarRootDropTarget(c, pal, "sb-drop-root", func() {
		row := ui.ButtonBase(c.Key("sb-nav-home")).
			Label("主页").
			FillWidth().
			Height(32).
			PaddingX(10).
			Radius(theme.RadiusPill).
			Row().
			Gap(8).
			Justify(ui.Start).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer)
		hovered := row.Hovered()
		if active {
			row.Background(pal.BgPillActive)
		} else if hovered {
			row.Background(pal.BgHover)
		}
		row.Children(func() {
			icCol := pal.TextSecondary
			fgCol := pal.TextSecondary
			weight := 400
			if active {
				icCol = pal.IconPrimary
				fgCol = pal.Text
				weight = 500
			} else if hovered {
				icCol = pal.Text
				fgCol = pal.Text
			}
			ui.Icon(c, lucide.House()).FontSize(14.5).TextColor(icCol)
			ui.Text(c, "主页").FontSize(13.5).FontWeight(weight).TextColor(fgCol).Grow(1).Shrink(1).SingleLine()
		})
		if row.Clicked() {
			a.selectedFolderID = ""
			a.NavigateTo(state.NavTarget{Kind: state.NavHome})
		}
	})
}

func (a *App) renderSidebarDocsHeader(c *ui.Context, pal theme.Palette, prefs state.UIPrefs) {
	sortMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)
	ui.Box(c).FillWidth().Margin(10, 0, 2, 0).Children(func() {
		a.wrapSidebarRootDropTarget(c, pal, "sb-drop-docs-hdr", func() {
			hdr := ui.Row(c).Key("sb-docs-hdr").
				FillWidth().
				Height(26).
				Padding(0, 2, 0, 10).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween)
			hdr.Children(func() {
				ui.Text(c, "我的文档").
					FontSize(11.5).
					FontWeight(500).
					TextColor(pal.TextTertiary).
					SingleLine()

				ui.Row(c).Key("sb-docs-hdr-actions").Gap(2).AlignItems(ui.Center).Children(func() {
					// Micro-icon 1: Sort & filter toggle
					sortItems := buildSidebarSortFilterMenuItems(sortMode, a.sbTreeFilter)
					if chosen := overlay.DropdownMenu(c.Key("sb-sort-menu"), &a.sbSortMenuOpen, overlay.DropdownMenuProps{
						Items: sortItems,
					}, func(t ui.Element) {
						action.StyleActionIcon(c, t, lucide.ListFilter(), action.ActionIconProps{
							Size:      lobetheme.Small,
							GlyphSize: 13,
							BlockSize: 22,
							Active:    a.sbSortMenuOpen || a.sbTreeFilter != "",
							Title:     "排序与筛选",
						})
					}); chosen != "" {
						a.handleSidebarSortFilterChoice(chosen)
					}

					// Micro-icon 2: "+" create menu (note / whiteboard / folder / from template)
					if chosen := overlay.DropdownMenu(c.Key("sb-add-menu"), &a.sbAddMenuOpen, overlay.DropdownMenuProps{
						Items: chromeNewDocMenuItems(true),
					}, func(t ui.Element) {
						action.StyleActionIcon(c, t, lucide.Plus(), action.ActionIconProps{
							Size:      lobetheme.Small,
							GlyphSize: 14,
							BlockSize: 22,
							Active:    a.sbAddMenuOpen,
							Title:     "新建笔记、白板或目录",
						})
					}); chosen != "" {
						a.handleChromeNewDocChoice(chosen, nil)
					}
				})
			})
			if chosen := overlay.ContextMenu(c.Key("sb-docs-hdr-ctx"), hdr, overlay.DropdownMenuProps{
				Items: chromeNewDocMenuItems(true),
			}); chosen != "" {
				a.handleChromeNewDocChoice(chosen, nil)
			}
		})
	})
}

func buildSidebarSortFilterMenuItems(sortMode, filter string) []overlay.MenuItem {
	check := func(on bool) string {
		if on {
			return "✓"
		}
		return ""
	}
	return []overlay.MenuItem{
		{Key: "sort:" + state.SortModeUpdated, Label: "最近更新", Icon: lucide.ArrowUpDown(), Extra: check(sortMode == state.SortModeUpdated)},
		{Key: "sort:" + state.SortModeCreated, Label: "创建时间", Icon: lucide.ArrowUpDown(), Extra: check(sortMode == state.SortModeCreated)},
		{Key: "sort:" + state.SortModeTitle, Label: "按标题排序", Icon: lucide.ArrowUpDown(), Extra: check(sortMode == state.SortModeTitle)},
		{Key: "sort:" + state.SortModeManual, Label: "手动排序", Icon: lucide.ArrowUpDown(), Extra: check(sortMode == state.SortModeManual)},
		{Divider: true},
		{Key: "filter:all", Label: "全部文档", Icon: lucide.ListFilter(), Extra: check(filter == "")},
		{Key: "filter:note", Label: "仅显示笔记", Icon: lucide.FileText(), Extra: check(filter == "note")},
		{Key: "filter:whiteboard", Label: "仅显示白板", Icon: lucide.PenTool(), Extra: check(filter == "whiteboard")},
		{Key: "filter:favorites", Label: "仅显示收藏", Icon: lucide.Star(), Extra: check(filter == "favorites")},
	}
}

func (a *App) handleSidebarSortFilterChoice(choice string) {
	if strings.HasPrefix(choice, "sort:") {
		mode := state.NormalizeHomeSortMode(strings.TrimPrefix(choice, "sort:"))
		a.homeSortMode = mode
		a.unifiedUI().lastHomeSort = mode
		_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
			p.HomeSortMode = mode
		})
		return
	}
	if strings.HasPrefix(choice, "filter:") {
		next := strings.TrimPrefix(choice, "filter:")
		if next == "all" {
			next = ""
		}
		a.sbTreeFilter = next
		a.st.Invalidate()
	}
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

func chromeNewDocMenuItems(allowFolder bool) []overlay.MenuItem {
	items := []overlay.MenuItem{
		{Key: "new_note", Label: "新建笔记", Icon: lucide.FilePlus(), Hotkey: "mod+n"},
		{Key: "new_wb", Label: "新建白板", Icon: lucide.PenTool()},
	}
	if allowFolder {
		items = append(items, overlay.MenuItem{Key: "new_folder", Label: "新建目录", Icon: lucide.FolderPlus()})
	}
	items = append(items,
		overlay.MenuItem{Divider: true},
		overlay.MenuItem{Key: "from_template", Label: "从模板新建…", Icon: lucide.LayoutTemplate()},
	)
	return items
}

func (a *App) handleChromeNewDocChoice(choice string, folderID *string) {
	if choice == "from_template" {
		a.NavigateTo(state.NavTarget{Kind: state.NavTemplates})
		return
	}
	a.handleNewDocMenuChoice(choice, folderID)
}

func (a *App) renderSidebarFolderTree(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	tree workspaceTree,
	allDocs []state.DocItem,
	target state.NavTarget,
) {
	sortMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)
	filteredAll := filterSidebarDocs(allDocs, a.sbTreeFilter)

	uiTree := ui.TreeBase(c.Key("sb-doc-tree"))
	uiTree.Root.FillWidth().Gap(1).Children(func() {
		var walkFolder func(node *folderTreeNode, depth int)
		walkFolder = func(node *folderTreeNode, depth int) {
			f := node.Info
			openVal := a.folderOpen[f.ID]
			openPtr := &openVal

			// Nested Drop containers for DragFolderPayload, DragNotePayload, and DragWhiteboardPayload
			// so dragging folders, notes, or whiteboards onto a folder row moves them cleanly.
			folderDrop := ui.Box(c).Key("sb-fdrop-f-" + f.ID).FillWidth().Radius(theme.RadiusPill)
			over := false
			if p, ok := ui.DragOver[state.DragFolderPayload](folderDrop); ok && p.FolderID != "" && p.FolderID != f.ID {
				over = true
			}
			if p, ok := ui.Drop[state.DragFolderPayload](folderDrop); ok && p.FolderID != "" && p.FolderID != f.ID {
				id := f.ID
				a.moveFolderToParent(p.FolderID, &id)
			}

			folderDrop.Children(func() {
				noteDrop := ui.Box(c).Key("sb-fdrop-n-" + f.ID).FillWidth().Radius(theme.RadiusPill)
				if p, ok := ui.DragOver[state.DragNotePayload](noteDrop); ok && p.NoteID != "" {
					over = true
				}
				if p, ok := ui.Drop[state.DragNotePayload](noteDrop); ok && p.NoteID != "" {
					id := f.ID
					a.moveNoteToFolder(p.NoteID, &id)
				}

				noteDrop.Children(func() {
					wbDrop := ui.Box(c).Key("sb-fdrop-w-" + f.ID).FillWidth().Radius(theme.RadiusPill)
					if p, ok := ui.DragOver[state.DragWhiteboardPayload](wbDrop); ok && p.WhiteboardID != "" {
						over = true
					}
					if p, ok := ui.Drop[state.DragWhiteboardPayload](wbDrop); ok && p.WhiteboardID != "" {
						id := f.ID
						a.moveWhiteboardToFolder(p.WhiteboardID, &id)
					}
					if over {
						wbDrop.Background(pal.PrimarySoft).Border(1, pal.Primary)
					}

					wbDrop.Children(func() {
						c.Key("sb-folder-row-" + f.ID)
						item := uiTree.Item(openPtr)
						isActiveFolder := target.Kind == state.NavFolder && target.ID == f.ID
						indent := 6 + float32(depth)*14

						row := item.Row.
							FillWidth().
							Height(28).
							Padding(0, 8, 0, indent).
							Radius(theme.RadiusPill).
							Gap(5).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer)

						// Native ui.Drag with state.DragFolderPayload -> works for BOTH sidebar reparenting AND whiteboard Frame drop!
						if a.renamingFolderID != f.ID {
							row.Drag(state.DragFolderPayload{
								FolderID: f.ID,
								Name:     f.Name,
							})
						}

						if isActiveFolder {
							row.Background(pal.BgPillActive)
						} else if row.Hovered() {
							row.Background(pal.BgHover)
						}

						var toggleClicked bool
						row.Children(func() {
							chevBtn := ui.ButtonBase(c.Key("sb-ftog-"+f.ID)).
								Label("展开目录").
								Size(16, 16).
								Radius(4).
								AlignItems(ui.Center).
								Justify(ui.Center)
							chevBtn.Children(func() {
								ic := lucide.ChevronRight()
								if openVal {
									ic = lucide.ChevronDown()
								}
								ui.Icon(c, ic).FontSize(11.5).TextColor(pal.TextTertiary)
							})
							if chevBtn.Clicked() {
								toggleClicked = true
							}

							folderIcon := lucide.Folder()
							if openVal {
								folderIcon = lucide.FolderOpen()
							}
							icCol := pal.TextSecondary
							fgCol := pal.Text
							weight := 400
							if isActiveFolder {
								icCol = pal.IconPrimary
								weight = 500
							}
							ui.Icon(c, folderIcon).FontSize(13.5).TextColor(icCol)

							if a.renamingFolderID == f.ID {
								inp := ui.TextInputBase(c.Key("sb-frename-"+f.ID), &a.renamingFolderText).
									Grow(1).
									Shrink(1).
									MinWidth(40).
									Height(22).
									PaddingX(4).
									Radius(4).
									Background(pal.BgContainer).
									Border(1, pal.Primary).
									FontSize(12.5).
									TextColor(pal.Text).
									FocusRing(false)
								if a.renamingFolderFocus {
									inp.Focus()
									a.renamingFolderFocus = false
								}
								if inp.Shortcut(0, ui.KeyEscape) {
									a.renamingFolderID = ""
									a.renamingFolderText = ""
								} else if inp.Submitted() || inp.FocusLeft() {
									a.commitRenameFolder()
								}
							} else {
								ui.Text(c, f.Name).FontSize(13).FontWeight(weight).TextColor(fgCol).Grow(1).Shrink(1).SingleLine()
								totalItems := state.FolderItemCount(snap, f.ID)
								if totalItems > 0 {
									ui.Text(c, fmt.Sprintf("%d", totalItems)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
								}
							}
						})

						// Context menu on folder row (overlay.ContextMenu)
						chosen := overlay.ContextMenu(c.Key("sb-fctx-"+f.ID), row, overlay.DropdownMenuProps{
							Items: []overlay.MenuItem{
								{Key: "new_note", Label: "在此目录新建笔记", Icon: lucide.FilePlus()},
								{Key: "new_wb", Label: "在此目录新建白板", Icon: lucide.PenTool()},
								{Key: "new_sub", Label: "新建子目录", Icon: lucide.FolderPlus()},
								{Key: "rename", Label: "重命名", Icon: lucide.Pencil(), Hotkey: "f2"},
								{Divider: true},
								{Key: "delete", Label: "删除目录", Icon: lucide.Trash2(), Danger: true},
							},
						})
						switch chosen {
						case "new_note":
							id := f.ID
							a.createNoteInFolderAndOpen(&id)
						case "new_wb":
							id := f.ID
							a.createWhiteboardInFolderAndOpen(&id)
						case "new_sub":
							id := f.ID
							a.openCreateFolderModal(&id)
						case "rename":
							a.startRenameFolder(f.ID, f.Name)
						case "delete":
							a.deleteFolderToTrash(f.ID)
						}

						if toggleClicked {
							openVal = !openVal
						} else if row.Clicked() && a.renamingFolderID != f.ID {
							a.selectedFolderID = f.ID
							a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: f.ID})
						}
						if openVal != a.folderOpen[f.ID] {
							a.folderOpen[f.ID] = openVal
						}

						if openVal {
							item.Group(func() {
								for _, child := range node.Children {
									walkFolder(child, depth+1)
								}
								folderDocs := unifiedDocsInFolder(filteredAll, f.ID, sortMode, prefs.ManualOrder)
								for _, doc := range folderDocs {
									a.renderUnifiedSidebarDocRow(
										c, pal,
										"sb-fdoc-"+string(doc.Kind)+"-"+doc.ID,
										doc,
										depth+1,
										target.Equal(doc.NavTarget()),
									)
								}
							})
						}
					})
				})
			})
		}

		for _, rootF := range tree.RootFolders {
			walkFolder(rootF, 0)
		}
		rootDocs := unifiedDocsInFolder(filteredAll, "", sortMode, prefs.ManualOrder)
		for _, doc := range rootDocs {
			a.renderUnifiedSidebarDocRow(
				c, pal,
				"sb-rdoc-"+string(doc.Kind)+"-"+doc.ID,
				doc,
				0,
				target.Equal(doc.NavTarget()),
			)
		}
		if len(tree.RootFolders) == 0 && len(rootDocs) == 0 {
			emptyHint := "暂无文档"
			if a.sbTreeFilter != "" {
				emptyHint = "无匹配文档"
			}
			ui.Text(c, emptyHint).
				FontSize(12).
				TextColor(pal.TextTertiary).
				Padding(8, 10)
		}
	})
}
