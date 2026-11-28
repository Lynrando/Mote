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
	isGlass := theme.IsGlassSurface()
	padLeft := float32(20)
	padRight := float32(20)
	if !isGlass {
		padLeft = 28
		padRight = 24
	}
	if prefs.SidebarCollapsed || a.focusMode {
		padLeft = trafficLightsInset(c)
		if isGlass && padLeft > 10 {
			padLeft -= 10
		}
	}

	barH := HeaderH
	if isGlass {
		barH = 52
	}

	ui.Row(c).Key("quiet-topbar").
		FillWidth().
		Height(barH).
		Padding(0, padRight, 0, padLeft).
		Gap(10).
		AlignItems(ui.Center).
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
			case RouteSettings:
				a.renderSettingsTopBar(c, prefs)
			default:
				a.renderBrowseTopBar(c, snap, prefs, target)
			}
		})
}

// wrapGlassPill wraps topbar breadcrumbs or tool clusters in a floating frosted capsule
// in Apple Glass, or renders them bare in Crafted Minimal.
func wrapGlassPill(c *ui.Context, key string, padX float32, child func()) {
	if !theme.IsGlassSurface() {
		ui.Row(c).Key(key).AlignItems(ui.Center).Gap(4).Shrink(1).MinWidth(0).Children(child)
		return
	}
	pill := ui.Row(c).Key(key).
		Height(32).
		Padding(0, padX).
		Radius(design.RadiusPill).
		Background(design.ColorSurfaceGlassPill()).
		Border(0.5, design.ColorCardBorder()).
		AlignItems(ui.Center).
		Gap(4).
		Shrink(1).
		MinWidth(0)
	design.ApplyShadows(pill, design.ShadowGlassPill())
	pill.Children(child)
}

func (a *App) renderSettingsTopBar(c *ui.Context, prefs state.UIPrefs) {
	ui.Row(c).Key("tb-settings-left").Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
		if prefs.SidebarCollapsed {
			a.renderExpandSidebarBtn(c)
		}
		wrapGlassPill(c, "tb-settings-crumb", 14, func() {
			ui.Text(c, "设置").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(12.5).
				FontWeight(500).
				TextColor(design.ColorForeground())
		})
	})
	ui.Box(c).Key("tb-settings-drag").Grow(1).FillHeight().DragWindow()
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
	pillR := design.SurfaceRadiusControl()
	pillBg := design.ColorSurfaceSubtle()
	pillBorder := ui.Transparent
	if isGlass {
		pillR = design.RadiusPill
		pillBg = design.ColorSurfaceGlassPill()
		pillBorder = design.ColorCardBorder()
	}

	pill := ui.ButtonBase(c.Key("tb-search-pill")).
		Label("搜索文档").
		Width(264).
		MaxWidth(320).
		MinWidth(180).
		Shrink(1).
		Height(32).
		Padding(0, 10, 0, 12).
		Radius(pillR).
		Row().
		Gap(6).
		AlignItems(ui.Center).
		Background(pillBg).
		Border(0.5, pillBorder).
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() { a.OpenCommandSearch() })

	if isGlass {
		design.ApplyShadows(pill, design.ShadowGlassPill())
	}
	if pill.Hovered() {
		pill.Background(design.ColorCard()).Border(0.5, design.ColorRing())
	}

	pill.Children(func() {
		design.Icon(c, "search", 13.5, design.ColorMutedForeground())
		ui.Text(c, "搜索…").
			SingleLine().
			Grow(1).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			TextColor(design.ColorMutedForeground())
		ui.Text(c, "⌘K").
			SingleLine().
			Shrink(0).
			Font(theme.UIFamily()).
			FontSize(11).
			FontWeight(500).
			TextColor(design.ColorMutedForeground())
	})
}

func (a *App) renderBrowseBreadcrumb(c *ui.Context, snap state.WorkspaceSnapshot, target state.NavTarget) {
	wrapGlassPill(c, "tb-browse-crumb-pill", 14, func() {
		if target.Kind != state.NavFolder {
			ui.Text(c, "主页").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(12.5).
				FontWeight(500).
				TextColor(design.ColorForeground())
			return
		}

		chain := folderBreadcrumbChain(snap.Folders, target.ID)
		ui.Row(c).Key("tb-folder-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			a.renderCrumbBtn(c, "tb-crumb-home", "主页", func() { a.OpenHome() })
			for i, f := range chain {
				design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
				if i == len(chain)-1 {
					ui.Text(c, truncateRunes(f.Name, 24)).
						SingleLine().
						Shrink(1).
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(600).
						TextColor(design.ColorForeground())
				} else {
					fid := f.ID
					a.renderCrumbBtn(c, "tb-crumb-f-"+fid, truncateRunes(f.Name, 16), func() { a.OpenFolder(fid) })
				}
			}
		})
	})
}

// renderDocTopBar renders the clean document/whiteboard topbar matching the approved prototype:
// left glass breadcrumb pill; right single glass capsule with Search + More (no extra '+').
func (a *App) renderDocTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	isGlass := theme.IsGlassSurface()
	// Left cluster
	ui.Row(c).Key("tb-doc-left").Gap(8).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if prefs.SidebarCollapsed {
			a.renderExpandSidebarBtn(c)
		}
		wrapGlassPill(c, "tb-doc-crumb-pill", 12, func() {
			if a.route == RouteWhiteboard {
				a.renderWhiteboardBreadcrumb(c, snap, target.ID)
			} else {
				a.renderNoteBreadcrumb(c, snap, target.ID)
			}
		})
	})

	// Draggable window spacer
	ui.Box(c).Key("tb-doc-drag").Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	// Right cluster: Search (⌘K/⌘F) + More (⋯) inside a concentric glass pill in Apple Glass
	btnR := design.SurfaceRadiusControl()
	if isGlass {
		btnR = design.RadiusPill
	}
	wrapGlassPill(c, "tb-doc-right", 4, func() {
		if a.route == RouteNote {
			design.GhostButton("tb-doc-find").
				Size(design.ButtonXs).
				Width(26).Height(26).Radius(btnR).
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
				Size(design.ButtonXs).
				Width(26).Height(26).Radius(btnR).
				Icon("search").
				Tooltip("搜索文档 (⌘K)").
				OnClick(func() { a.OpenCommandSearch() }).
				Render(c).
				Label("搜索")
		}

		var moreBtn ui.Element
		moreBtn = design.GhostButton("tb-doc-more").
			Size(design.ButtonXs).
			Width(26).Height(26).Radius(btnR).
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
	isGlass := theme.IsGlassSurface()
	db, found := a.st.FindDatabase(target.ID)
	ui.Row(c).Key("tb-col-left").Gap(8).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if prefs.SidebarCollapsed {
			a.renderExpandSidebarBtn(c)
		}
		wrapGlassPill(c, "tb-col-crumb-pill", 12, func() {
			ui.Row(c).Key("tb-col-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				if found && db.FolderID != nil && strings.TrimSpace(*db.FolderID) != "" {
					for _, f := range folderBreadcrumbChain(snap.Folders, *db.FolderID) {
						fid := f.ID
						a.renderCrumbBtn(c, "tb-col-f-"+fid, truncateRunes(f.Name, 18), func() { a.OpenFolder(fid) })
						design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
					}
				}
				name := "未命名集合"
				if found && strings.TrimSpace(db.Name) != "" {
					name = db.Name
				}
				ui.Text(c, truncateRunes(name, 32)).
					SingleLine().
					Shrink(1).
					Font(theme.UIFamily()).
					FontSize(12.5).
					FontWeight(600).
					TextColor(design.ColorForeground())
			})
		})
	})

	ui.Box(c).Key("tb-col-drag").Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	btnR := design.SurfaceRadiusControl()
	if isGlass {
		btnR = design.RadiusPill
	}
	wrapGlassPill(c, "tb-col-right", 4, func() {
		design.GhostButton("tb-col-search").
			Size(design.ButtonXs).
			Width(26).Height(26).Radius(btnR).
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
