package shell

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

func (a *App) renderTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	padLeft := float32(16)
	if prefs.SidebarCollapsed || a.focusMode {
		padLeft = trafficLightsInset(c)
	}

	barBg := design.ColorSurfaceCanvas()
	if a.route == RouteHome || a.route == RouteFolder {
		barBg = design.ColorSurfaceHomeCanvas()
	}

	ui.Row(c).Key("quiet-topbar").
		FillWidth().
		Height(HeaderH).
		Padding(0, 14, 0, padLeft).
		Gap(8).
		AlignItems(ui.Center).
		Background(barBg).
		Shrink(0).
		Children(func() {
			if a.focusMode {
				a.renderFocusTopBar(c)
				return
			}
			switch a.route {
			case RouteNote, RouteWhiteboard:
				a.renderDocTopBar(c, snap, prefs, target)
			case RouteCollection:
				a.renderCollectionTopBar(c, snap, prefs, target)
			default:
				a.renderBrowseTopBar(c, snap, prefs, target)
			}
		})
}

func (a *App) renderFocusTopBar(c *ui.Context) {
	ui.Box(c).Key("tb-focus-drag").Grow(1).FillHeight().DragWindow()
	design.OutlineButton("tb-exit-focus").
		Size(design.ButtonTool).
		Icon("minimize").
		Label("退出专注").
		Tooltip("退出专注模式 (⌘.)").
		OnClick(func() { a.ToggleFocusMode() }).
		Render(c)
}

func (a *App) renderExpandSidebarBtn(c *ui.Context) {
	design.GhostButton("tb-expand-sb").
		Icon("sidebar").
		Tooltip("展开侧栏 (⌘\\)").
		OnClick(func() { a.ToggleSidebar() }).
		Render(c).
		Label("展开侧栏")
}

// renderBrowseTopBar renders Quiet.md's single-row 48pt borderless topbar for Home and Folder views:
// left location title/breadcrumb, centered quiet search pill (⌘K), right 3 GhostButtons (… / import / +).
func (a *App) renderBrowseTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	// Left cluster (equal flex weight with right cluster so center search pill stays mathematically centered).
	ui.Row(c).Key("tb-browse-left").
		Grow(1).
		Shrink(1).
		Basis(0).
		MinWidth(88).
		FillHeight().
		Gap(6).
		AlignItems(ui.Center).
		Children(func() {
			if prefs.SidebarCollapsed {
				a.renderExpandSidebarBtn(c)
			}
			a.renderBrowseBreadcrumb(c, snap, target)
			ui.Box(c).Key("tb-drag-left").Grow(1).Shrink(1).MinWidth(8).FillHeight().DragWindow()
		})

	// Centered quiet search pill ("搜索文档..." + ⌘ K)
	a.renderSearchPill(c)

	// Right cluster: keep Home topbar minimal (no redundant "..." / "import" / "+" buttons).
	ui.Row(c).Key("tb-browse-right").
		Grow(1).
		Shrink(1).
		Basis(0).
		MinWidth(88).
		FillHeight().
		Gap(HeaderActionsGap).
		AlignItems(ui.Center).
		Justify(ui.End).
		Children(func() {
			ui.Box(c).Key("tb-drag-right").Grow(1).Shrink(1).MinWidth(8).FillHeight().DragWindow()
		})
}

func (a *App) renderSearchPill(c *ui.Context) {
	isGlass := theme.IsGlassSurface()
	pillR := design.G.FieldSmR
	pillBg := design.ColorSurfaceSubtle()
	pillBorder := design.ColorBorder()
	if isGlass {
		pillR = design.RadiusPill
		if theme.Dark() {
			pillBg = design.Alpha(theme.Hex(design.N0), 0.075)
		} else {
			pillBg = design.Alpha(theme.Hex(design.N0), 0.88)
		}
		pillBorder = design.ColorCardBorder()
	}

	pill := ui.ButtonBase(c.Key("tb-search-pill")).
		Label("搜索文档").
		Width(308).
		MaxWidth(360).
		MinWidth(180).
		Shrink(1).
		Height(30).
		Padding(0, 8, 0, 12).
		Radius(pillR).
		Row().
		Gap(6).
		AlignItems(ui.Center).
		Background(pillBg).
		Border(0.75, pillBorder).
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() { a.OpenCommandSearch() })

	if isGlass {
		design.ApplyShadows(pill, design.ShadowXs())
	}
	if pill.Hovered() {
		pill.Background(design.ColorCard()).Border(0.75, design.ColorRing())
	}

	pill.Children(func() {
		design.Icon(c, "search", 14, design.ColorMutedForeground())
		ui.Text(c, "搜索文档...").
			SingleLine().
			Grow(1).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			TextColor(design.ColorMutedForeground())
		ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
			design.Kbd(c, "⌘")
			design.Kbd(c, "K")
		})
	})
}

func (a *App) renderBrowseBreadcrumb(c *ui.Context, snap state.WorkspaceSnapshot, target state.NavTarget) {
	if target.Kind != state.NavFolder {
		ui.Text(c, "主页").
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(design.TextSM).
			FontWeight(500).
			TextColor(design.ColorForeground())
		return
	}

	chain := folderBreadcrumbChain(snap.Folders, target.ID)
	ui.Row(c).Key("tb-folder-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderCrumbBtn(c, "tb-crumb-home", "主页", func() { a.OpenHome() })
		for i, f := range chain {
			design.Icon(c, "chevron-right", 13, design.ColorMutedForeground())
			if i == len(chain)-1 {
				ui.Text(c, truncateRunes(f.Name, 24)).
					SingleLine().
					Shrink(1).
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FontWeight(600).
					TextColor(design.ColorForeground())
			} else {
				fid := f.ID
				a.renderCrumbBtn(c, "tb-crumb-f-"+fid, truncateRunes(f.Name, 16), func() { a.OpenFolder(fid) })
			}
		}
	})
}

// renderDocTopBar renders Quiet.md's single-row 48pt document/whiteboard topbar:
// left sidebar toggle (when collapsed) + Home button + VerticalSeparator + clickable breadcrumbs;
// right 3 quiet GhostButtons (ellipsis docmenu / search / plus).
func (a *App) renderDocTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	// Left cluster
	ui.Row(c).Key("tb-doc-left").Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if prefs.SidebarCollapsed {
			a.renderExpandSidebarBtn(c)
		}

		design.GhostButton("tb-doc-home").
			Icon("home").
			Tooltip("返回主页").
			OnClick(func() { a.OpenHome() }).
			Render(c).
			Label("主页")

		ui.Box(c).Height(14).Margin(0, 4).Shrink(0).Children(func() {
			design.VerticalSeparator(c)
		})

		if a.route == RouteWhiteboard {
			a.renderWhiteboardBreadcrumb(c, snap, target.ID)
		} else {
			a.renderNoteBreadcrumb(c, snap, target.ID)
		}
	})

	// Draggable window spacer
	ui.Box(c).Key("tb-doc-drag").Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	// Right cluster: ellipsis (docmenu) / search / plus
	ui.Row(c).Key("tb-doc-right").Gap(HeaderActionsGap).AlignItems(ui.Center).Shrink(0).Children(func() {
		var moreBtn ui.Element
		moreBtn = design.GhostButton("tb-doc-more").
			Icon("ellipsis").
			Selected(a.docMenuOpen).
			Tooltip("更多操作").
			OnClick(func() {
				wasOpen := a.docMenuOpen
				a.closeAllMenus()
				if !wasOpen {
					a.docMenuRect = moreBtn.Bounds()
					a.docMenuOpen = true
					a.docMenuSubWidth = false
				}
			}).
			Render(c).
			Label("更多操作")

		if a.route == RouteNote {
			design.GhostButton("tb-doc-find").
				Icon("search").
				Tooltip("页内查找 (⌘F)").
				OnClick(func() {
					if a.noteEditor != nil {
						a.noteEditor.OpenFindReplace(false)
					}
				}).
				Render(c).
				Label("查找")
		} else {
			design.GhostButton("tb-doc-search").
				Icon("search").
				Tooltip("搜索文档 (⌘K)").
				OnClick(func() { a.OpenCommandSearch() }).
				Render(c).
				Label("搜索")
		}

		var newBtn ui.Element
		newBtn = design.GhostButton("tb-doc-new").
			Icon("plus").
			Selected(a.topNewMenuOpen).
			Tooltip("新建文档").
			OnClick(func() {
				wasOpen := a.topNewMenuOpen
				a.closeAllMenus()
				if !wasOpen {
					a.topNewMenuRect = newBtn.Bounds()
					a.topNewAllowDir = false
					a.topNewMenuOpen = true
				}
			}).
			Render(c).
			Label("新建")
	})
}

func (a *App) renderCrumbBtn(c *ui.Context, id, label string, onClick func()) {
	btn := ui.ButtonBase(c.Key(id)).
		Label(label).
		Height(24).
		Padding(0, 6).
		Radius(design.G.MenuRowR).
		Row().
		Center().
		FocusRing(false).
		Cursor(ui.CursorPointer)
	if onClick != nil {
		btn.OnClick(onClick)
	}
	hovered := btn.Hovered()
	fg := design.ColorMutedForeground()
	if hovered {
		btn.Background(design.ColorMuted())
		fg = design.ColorForeground()
	}
	btn.Children(func() {
		ui.Text(c, label).
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			TextColor(fg)
	})
}

func (a *App) renderCollectionTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	db, found := a.st.FindDatabase(target.ID)
	ui.Row(c).Key("tb-col-left").Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if prefs.SidebarCollapsed {
			a.renderExpandSidebarBtn(c)
		}
		design.GhostButton("tb-col-home").
			Icon("home").
			Tooltip("返回主页").
			OnClick(func() { a.OpenHome() }).
			Render(c).
			Label("主页")

		ui.Box(c).Height(14).Margin(0, 4).Shrink(0).Children(func() {
			design.VerticalSeparator(c)
		})

		ui.Row(c).Key("tb-col-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			a.renderCrumbBtn(c, "tb-col-root", "工作区", func() { a.OpenHome() })
			if found && db.FolderID != nil && strings.TrimSpace(*db.FolderID) != "" {
				for _, f := range folderBreadcrumbChain(snap.Folders, *db.FolderID) {
					fid := f.ID
					design.Icon(c, "chevron-right", 13, design.ColorMutedForeground())
					a.renderCrumbBtn(c, "tb-col-f-"+fid, truncateRunes(f.Name, 18), func() { a.OpenFolder(fid) })
				}
			}
			design.Icon(c, "chevron-right", 13, design.ColorMutedForeground())
			name := "未命名集合"
			if found && strings.TrimSpace(db.Name) != "" {
				name = db.Name
			}
			ui.Text(c, truncateRunes(name, 32)).
				SingleLine().
				Shrink(1).
				Font(theme.UIFamily()).
				FontSize(design.TextSM).
				FontWeight(600).
				TextColor(design.ColorForeground())
		})
	})

	ui.Box(c).Key("tb-col-drag").Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	ui.Row(c).Key("tb-col-right").Gap(HeaderActionsGap).AlignItems(ui.Center).Shrink(0).Children(func() {
		design.GhostButton("tb-col-search").
			Icon("search").
			Tooltip("搜索文档 (⌘K)").
			OnClick(func() { a.OpenCommandSearch() }).
			Render(c).
			Label("搜索")
	})
}

func (a *App) renderNoteBreadcrumb(c *ui.Context, snap state.WorkspaceSnapshot, noteID string) {
	_, activeNote := a.currentActiveNote()
	ui.Row(c).Key("tb-note-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderCrumbBtn(c, "tb-note-root", "工作区", func() { a.OpenHome() })

		var dbID string
		if activeNote != nil && activeNote.DatabaseID != nil {
			dbID = strings.TrimSpace(*activeNote.DatabaseID)
		} else if sum, ok := a.st.FindNote(noteID); ok && sum.DatabaseID != nil {
			dbID = strings.TrimSpace(*sum.DatabaseID)
		}
		if dbID != "" {
			if db, ok := a.st.FindDatabase(dbID); ok {
				if db.FolderID != nil && strings.TrimSpace(*db.FolderID) != "" {
					for _, f := range folderBreadcrumbChain(snap.Folders, *db.FolderID) {
						fid := f.ID
						design.Icon(c, "chevron-right", 13, design.ColorMutedForeground())
						a.renderCrumbBtn(c, "tb-note-f-"+fid, truncateRunes(f.Name, 18), func() { a.OpenFolder(fid) })
					}
				}
				design.Icon(c, "chevron-right", 13, design.ColorMutedForeground())
				colName := strings.TrimSpace(db.Name)
				if colName == "" {
					colName = "未命名集合"
				}
				cid := db.ID
				a.renderCrumbBtn(c, "tb-note-col-"+cid, truncateRunes(colName, 20), func() { a.OpenCollection(cid) })
			}
		} else {
			var fid string
			if activeNote != nil && activeNote.FolderID != nil {
				fid = *activeNote.FolderID
			} else if sum, ok := a.st.FindNote(noteID); ok && sum.FolderID != nil {
				fid = *sum.FolderID
			}
			if fid != "" {
				for _, f := range folderBreadcrumbChain(snap.Folders, fid) {
					id := f.ID
					design.Icon(c, "chevron-right", 13, design.ColorMutedForeground())
					a.renderCrumbBtn(c, "tb-note-f-"+id, truncateRunes(f.Name, 18), func() { a.OpenFolder(id) })
				}
			}
		}

		design.Icon(c, "chevron-right", 13, design.ColorMutedForeground())
		title := noteDisplayTitle(a.noteTitle, "")
		if activeNote != nil {
			title = noteDisplayTitle(a.noteTitle, activeNote.Excerpt)
		}
		ui.Text(c, truncateRunes(title, 36)).
			SingleLine().
			Shrink(1).
			Font(theme.UIFamily()).
			FontSize(design.TextSM).
			FontWeight(500).
			TextColor(design.ColorForeground())
	})
}

func (a *App) renderWhiteboardBreadcrumb(c *ui.Context, snap state.WorkspaceSnapshot, wbID string) {
	ui.Row(c).Key("tb-wb-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderCrumbBtn(c, "tb-wb-root", "工作区", func() { a.OpenHome() })

		var fid string
		if sum, ok := a.st.FindWhiteboard(wbID); ok && sum.FolderID != nil {
			fid = *sum.FolderID
		}
		if fid != "" {
			for _, f := range folderBreadcrumbChain(snap.Folders, fid) {
				id := f.ID
				design.Icon(c, "chevron-right", 13, design.ColorMutedForeground())
				a.renderCrumbBtn(c, "tb-wb-f-"+id, truncateRunes(f.Name, 18), func() { a.OpenFolder(id) })
			}
		}

		design.Icon(c, "chevron-right", 13, design.ColorMutedForeground())
		ui.Row(c).Padding(0, 4).AlignItems(ui.Center).Shrink(0).Children(func() {
			design.Icon(c, "board", 14, design.ColorMutedForeground())
		})

		prevTitle := a.wbTitle
		inp := ui.TextInputBase(c.Key("tb-wb-title-"+wbID), &a.wbTitle).
			Label("白板标题").
			Width(196).
			Height(26).
			Padding(0, 6).
			Radius(design.G.MenuRowR).
			Font(theme.UIFamily()).
			FontSize(design.TextSM).
			FontWeight(500).
			TextColor(design.ColorForeground()).
			Placeholder("未命名白板").
			PlaceholderColor(design.ColorPlaceholder()).
			CaretColor(theme.Caret()).
			SelectionColor(theme.Selection()).
			FocusRing(false)

		if inp.Focused() {
			inp.Background(design.ColorField()).Border(1, design.ColorRing())
		} else if inp.Hovered() {
			inp.Background(design.ColorMuted())
		}
		if inp.Submitted() || inp.FocusLeft() || (prevTitle != a.wbTitle && !inp.Focused()) {
			if strings.TrimSpace(a.wbTitle) != "" {
				a.saveWhiteboardTitle(wbID, a.wbTitle)
			}
		}
	})
}

func (a *App) renderTopBarMenus(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	_ state.UIPrefs,
	target state.NavTarget,
) {
	// 1. Browse "…" More Menu
	if a.topHomeMoreOpen {
		left, top, fitH, _ := placePopover(c, a.topHomeMoreRect, design.AlignEnd, design.MenuWSM, 200, 320)
		ui.Overlay(c, func() {
			design.NewPopover("tb-home-more-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				OnClickOutside(func() { a.topHomeMoreOpen = false }).
				Render(c, func(c *ui.Context) {
					darkLabel := "切换深色外观"
					darkIcon := "moon"
					if theme.Dark() {
						darkLabel = "切换浅色外观"
						darkIcon = "sun"
					}
					design.NewMenuItem("thm-dark").Icon(darkIcon).Label(darkLabel).Shortcut("⌃⌘D").OnClick(func() {
						a.topHomeMoreOpen = false
						a.ToggleDarkMode()
					}).Render(c)
					design.MenuSeparator(c)
					trashCnt := len(snap.DeletedNotes) + len(snap.DeletedFolders) + len(snap.DeletedWhiteboards)
					trashLabel := "回收站"
					if trashCnt > 0 {
						trashLabel = "回收站"
					}
					design.NewMenuItem("thm-trash").Icon("bin").Label(trashLabel).OnClick(func() {
						a.topHomeMoreOpen = false
						a.OpenSettingsSection("trash")
					}).Render(c)
					design.NewMenuItem("thm-shortcuts").Icon("keyboard").Label("快捷键").Shortcut("⌘/").OnClick(func() {
						a.topHomeMoreOpen = false
						a.OpenShortcuts()
					}).Render(c)
					design.NewMenuItem("thm-settings").Icon("settings").Label("设置").Shortcut("⌘,").OnClick(func() {
						a.topHomeMoreOpen = false
						a.OpenSettings()
					}).Render(c)
				}).
				Absolute().
				Left(left).
				Top(top)
		})
	}

	// 2. Topbar "+" New Menu
	if a.topNewMenuOpen {
		folderID := currentTargetFolderID(target)
		left, top, fitH, _ := placePopover(c, a.topNewMenuRect, design.AlignEnd, design.MenuWSM, 160, 320)
		ui.Overlay(c, func() {
			design.NewPopover("tb-new-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				OnClickOutside(func() { a.topNewMenuOpen = false }).
				Render(c, func(c *ui.Context) {
					design.NewMenuItem("tbn-note").Icon("file-plus").Label("新建笔记").Shortcut("⌘N").OnClick(func() {
						a.topNewMenuOpen = false
						a.CreateNoteAndOpen(folderID)
					}).Render(c)
					design.NewMenuItem("tbn-wb").Icon("board").Label("新建白板").OnClick(func() {
						a.topNewMenuOpen = false
						a.CreateWhiteboardAndOpen(folderID)
					}).Render(c)
					if a.topNewAllowDir {
						design.NewMenuItem("tbn-folder").Icon("folder-plus").Label("新建文件夹").OnClick(func() {
							a.topNewMenuOpen = false
							a.OpenCreateFolderDialog(folderID)
						}).Render(c)
					}
				}).
				Absolute().
				Left(left).
				Top(top)
		})
	}
}
