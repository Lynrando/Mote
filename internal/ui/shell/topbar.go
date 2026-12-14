package shell

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func (a *App) renderTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	padLeft := float32(20)
	padRight := float32(28)
	if prefs.SidebarCollapsed || a.focusMode {
		padLeft = 30
		if leftSafe := trafficLightsInset(c); leftSafe > 0 {
			padLeft = max(padLeft, leftSafe)
		}
	}
	if rightSafe := titleBarRightInset(c); rightSafe > 0 {
		padRight = max(padRight, rightSafe)
	}

	topBar := ui.Row(c.Key("mote-topbar")).
		Absolute().
		Top(10.75).
		Left(0).
		Right(0).
		Height(HeaderH).
		ZIndex(4).
		Gap(10).
		AlignItems(ui.Center).
		Shrink(0)
	animPadLeft := padLeft
	if !c.Preferences().ReduceMotion && !c.Instant() {
		animPadLeft = max(0, topBar.AnimateTo("topbar-pad-left", padLeft, design.AnimLayout))
	}
	topBar.Padding(0, padRight, 0, animPadLeft)
	a.layoutMetrics().topBarRect = topBar.Bounds()
	topBar.Children(func() {
		if a.focusMode {
			a.renderFocusTopBar(c)
			return
		}
		switch a.route {
		case RouteNote, RouteWhiteboard:
			a.renderDocTopBar(c, snap, prefs, target)
		case RouteCollection:
			a.renderCollectionTopBar(c, snap, prefs, target)
		case RouteGraph:
			a.renderGraphTopBar(c, prefs)
		case RouteSettings:
			a.renderSettingsTopBar(c, prefs)
		case RouteHidden:
			a.renderHiddenTopBar(c, snap, prefs)
		default:
			a.renderBrowseTopBar(c, snap, prefs, target, padLeft, padRight)
		}
	})
}

// wrapGlassPill wraps topbar breadcrumbs or tool clusters in a sculpted floating Liquid Glass capsule.
func wrapGlassPill(c *ui.Context, key string, padX float32, child func()) {
	wrapGlassPillStyled(c, key, padX, nil, child)
}

func wrapGlassPillStyled(c *ui.Context, key string, padX float32, stylePill func(ui.Element), child func()) {
	pill := ui.Row(c.Key(key)).
		Height(34).
		Padding(0, padX).
		AlignItems(ui.Center).
		Gap(4).
		Shrink(1).
		MinWidth(0)
	if stylePill != nil {
		stylePill(pill)
	} else {
		design.ApplyLiquidGlass(c, pill, design.GlassPill, design.RadiusPill)
	}
	pill.Children(child)
}

func (a *App) renderGraphTopBar(c *ui.Context, prefs state.UIPrefs) {
	ui.Row(c.Key("tb-graph-left")).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderExpandSidebarSlot(c, prefs.SidebarCollapsed, 8)
		wrapGlassPill(c, "tb-graph-crumb-pill", 12, func() {
			ui.Row(c.Key("tb-graph-crumbs")).Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				a.renderCrumbBtn(c, "tb-graph-home", "Workspace", func() { a.OpenWorkspaceRoot() })
				renderCrumbSep(c)
				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
					design.Icon(c, "share", 13, design.ColorBrandAccent())
					ui.Text(c, "Graph").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(600).
						TextColor(design.ColorForeground())
				})
			})
		})
	})

	ui.Box(c.Key("tb-graph-drag")).Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	btnR := design.RadiusPill
	wrapGlassPill(c, "tb-graph-right", 4, func() {
		a.renderTopBarCreateSlot(c, prefs.SidebarCollapsed, btnR, false, false, 0)
		if prefs.SidebarCollapsed {
			gSearchBtn := design.GhostButton("tb-graph-search").
				Size(design.ButtonXs).
				Width(26).Height(26).Radius(btnR).
				Icon("search").
				OnClick(func() { a.OpenCommandSearch() }).
				Render(c).
				Label("Search")
			applyHoverSidebarFade(c, gSearchBtn, "sb-hover-fade", a.isSidebarHoverOpen())
			design.TooltipBelow(c, gSearchBtn, "Search ("+design.FormatShortcut("⌘K")+")")
		}
		splitOpen := a.IsSplitOpen()
		splitTip := "Open Split View (" + design.FormatShortcut("⌘⌥\\") + ")"
		if splitOpen {
			splitTip = "Close Split View (" + design.FormatShortcut("⌘⌥\\") + ")"
		}
		gSplitBtn := design.GhostButton("tb-graph-split").
			Size(design.ButtonXs).
			Width(26).Height(26).Radius(btnR).
			Icon("columns-2").
			Selected(splitOpen).
			OnClick(func() { a.ToggleSplitView() }).
			Render(c).
			Label("Split view")
		styleLightActiveTopBarBtn(gSplitBtn, splitOpen)
		design.TooltipBelow(c, gSplitBtn, splitTip)
	})
}

func (a *App) renderSettingsTopBar(c *ui.Context, prefs state.UIPrefs) {
	btnR := design.RadiusPill
	ui.Row(c.Key("tb-settings-left")).AlignItems(ui.Center).Shrink(0).Children(func() {
		a.renderExpandSidebarSlot(c, prefs.SidebarCollapsed, 8)
		wrapGlassPill(c, "tb-settings-crumb", 6, func() {
			backBtn := design.GhostButton("tb-settings-back").
				Size(design.ButtonXs).
				Height(24).
				Radius(btnR).
				Icon("arrow-left").
				Label("Back").
				OnClick(func() {
					a.resetSettingsTransientUI()
					a.CloseSettings()
				}).
				Render(c)
			design.TooltipBelow(c, backBtn, "Back to workspace (Esc)")
			ui.Box(c.Key("tb-settings-sep")).
				Width(1).
				Height(14).
				Margin(0, 2).
				Shrink(0).
				Background(design.ColorSurfaceRim())
			ui.Text(c, "Settings").
				SingleLine().
				Padding(0, 8, 0, 4).
				Font(theme.UIFamily()).
				FontSize(12.5).
				FontWeight(600).
				TextColor(design.ColorForeground())
		})
	})
	ui.Box(c.Key("tb-settings-drag")).Grow(1).FillHeight().DragWindow()
}

func renderCrumbSep(c *ui.Context) {
	design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
}

func applyHoverSidebarFade(c *ui.Context, el ui.Element, key string, hoverOpen bool) {
	target := float32(1)
	if hoverOpen {
		target = 0
	}
	vis := target
	if !c.Preferences().ReduceMotion && !c.Instant() {
		vis = max(0, min(1, el.AnimateTo(key, target, design.AnimPanel)))
	}
	if vis < 0.999 {
		el.Opacity(vis)
	}
	if hoverOpen || vis < 0.15 {
		el.IgnoreInput(true)
	}
}

func styleLightActiveTopBarBtn(btn ui.Element, active bool) {
	if active && !theme.Dark() {
		btn.Background(theme.RGBF(15, 23, 42, 0.11))
	}
}

func (a *App) renderTopBarCreateBtn(c *ui.Context, btnR float32) {
	var addBtn ui.Element
	addBtn = design.GhostButton("tb-new-btn").
		Size(design.ButtonXs).
		Width(26).
		Height(26).
		Radius(btnR).
		Icon("plus").
		Selected(a.topNewMenuOpen).
		OnClick(func() {
			wasOpen := a.topNewMenuOpen
			a.closeAllMenus()
			if !wasOpen {
				a.topNewMenuRect = outerCapsuleRect(addBtn.Bounds())
				a.topNewAllowDir = true
				a.topNewMenuOpen = true
			}
		}).
		Render(c).
		Label("New")
	styleLightActiveTopBarBtn(addBtn, a.topNewMenuOpen)
	tip := "New in workspace root"
	if a.activeContextFolderID() != nil {
		tip = "New in current folder"
	}
	design.TooltipBelow(c, addBtn, tip)
}

func (a *App) renderFocusTopBar(c *ui.Context) {
	ui.Row(c.Key("tb-focus-wrap")).
		FillWidth().
		FillHeight().
		AlignItems(ui.Center).
		Transition(design.WithMotion(c, design.TransitionOpacity())).
		Children(func() {
			ui.Box(c.Key("tb-focus-drag")).Grow(1).FillHeight().DragWindow()
			design.OutlineButton("tb-exit-focus").
				Size(design.ButtonTool).
				Icon("minimize").
				Label("Exit focus").
				Tooltip("Exit focus mode (" + design.FormatShortcut("⌘.") + ")").
				OnClick(func() { a.ToggleFocusMode() }).
				Render(c)
		})
}

func (a *App) renderExpandSidebarBtn(c *ui.Context) {
	hoverOpen := a.isSidebarHoverOpen()
	expandBtn := ui.ButtonBase(c.Key("tb-expand-sb")).
		Label("Expand sidebar").
		Size(34, 34).
		Center().
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() { a.ToggleSidebar() })
	design.ApplyLiquidGlass(c, expandBtn, design.GlassPillInteractive, design.RadiusPill)
	iconCol := design.ColorForeground()
	if hoverOpen {
		iconCol = design.ColorBrandAccent()
	}
	expandBtn.Children(func() {
		design.Icon(c, "sidebar", 16, iconCol)
	})
	if a.st != nil && a.st.Prefs().SidebarCollapsed && !a.focusMode {
		b := expandBtn.Bounds()
		a.sidebarTriggerRect = b
		if b.W >= 24 && b.H >= 24 {
			a.sidebarTriggerHitReady = true
		}
		if expandBtn.Hovered() {
			a.sidebarTriggerHovered = true
		}
		if expandBtn.Focused() {
			a.sidebarTriggerFocused = true
			expandBtn.Shadow(0, 0, 0, 1.75, design.ColorBrandAccent())
		}
	}
	sbKey := design.FormatShortcut("⌘\\")
	tip := "Sidebar — click to pin (" + sbKey + ")"
	if hoverOpen {
		tip = "Pin sidebar (" + sbKey + ")"
	}
	design.TooltipBelow(c, expandBtn, tip)
}

// renderExpandSidebarSlot animates the collapsed-sidebar toggle button's horizontal slot
// in exact lockstep with topbar-pad-left and mote-sidebar-host so breadcrumbs never snap.
func (a *App) renderExpandSidebarSlot(c *ui.Context, open bool, gapAfter float32) {
	const btnW float32 = 34
	fullW := btnW + gapAfter
	host := ui.Row(c.Key("tb-expand-sb-slot")).AlignItems(ui.Center).Shrink(0)
	target := float32(0)
	if open {
		target = 1
	}
	p := target
	if !c.Preferences().ReduceMotion && !c.Instant() {
		p = max(0, min(1, host.AnimateTo("open", target, design.AnimLayout)))
	}
	if !open && p <= 0.001 {
		host.Width(0)
		return
	}
	host.Width(p * fullW)
	if p < 1 {
		host.ClipX()
		if !open {
			host.IgnoreInput(true)
		}
	}
	host.Children(func() {
		inner := ui.Row(c.Key("tb-expand-sb-inner")).Width(fullW).AlignItems(ui.Center).Shrink(0)
		if p < 1 {
			inner.Opacity(min(1, p*1.65))
		}
		inner.Children(func() {
			a.renderExpandSidebarBtn(c)
		})
	})
}

// renderTopBarCreateSlot animates the collapsed-sidebar "+" button slot in exact lockstep
// with sidebar collapse/expand. When fadeOnHoverSidebar is true, hovering open the floating
// sidebar fades the pill out with IgnoreInput(true) at 0pt layout reflow.
func (a *App) renderTopBarCreateSlot(c *ui.Context, open bool, btnR float32, inGlassPill, fadeOnHoverSidebar bool, gapAfter float32) {
	fullW := float32(26) + gapAfter
	if inGlassPill {
		fullW = 34 + gapAfter
	}
	host := ui.Row(c.Key("tb-create-slot")).AlignItems(ui.Center).Shrink(0)
	target := float32(0)
	if open {
		target = 1
	}
	p := target
	if !c.Preferences().ReduceMotion && !c.Instant() {
		p = max(0, min(1, host.AnimateTo("open", target, design.AnimLayout)))
	}
	if !open && p <= 0.001 {
		host.Width(0)
		return
	}
	host.Width(p * fullW)
	if p < 1 {
		host.ClipX()
		if !open {
			host.IgnoreInput(true)
		}
	}
	if fadeOnHoverSidebar {
		applyHoverSidebarFade(c, host, "sb-hover-fade", a.isSidebarHoverOpen() && !a.topNewMenuOpen)
	}
	host.Children(func() {
		inner := ui.Row(c.Key("tb-create-inner")).Width(fullW).AlignItems(ui.Center).Shrink(0)
		if p < 1 {
			inner.Opacity(min(1, p*1.65))
		}
		inner.Children(func() {
			if inGlassPill {
				pill := ui.Row(c.Key("tb-browse-create-pill")).Size(34, 34).Center()
				design.ApplyLiquidGlass(c, pill, design.GlassPillInteractive, design.RadiusPill)
				pill.Children(func() {
					a.renderTopBarCreateBtn(c, btnR)
				})
			} else {
				a.renderTopBarCreateBtn(c, btnR)
			}
		})
	})
}

// renderBrowseTopBar renders Mote's single-row 54pt (HeaderH) borderless topbar for Home and Folder views:
// left location title/breadcrumb, centered calm search pill (⌘K) when the sidebar is collapsed,
// and right-aligned actions.
func (a *App) renderBrowseTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
	padLeft, padRight float32,
) {
	isHomeRoute := target.Kind == state.NavHome || target.Kind == state.NavWhiteboards
	homeNoteID := ""
	hasPinnedHome := false
	if isHomeRoute {
		if hn, ok := a.validHomeNote(snap, prefs); ok {
			homeNoteID = hn.ID
			hasPinnedHome = true
		}
	}
	hs := a.homeState()
	showingPinnedNote := hasPinnedHome && !hs.showAllBrowse

	// Compute floatCenterSearch from the TARGET net workspace width after subtracting asymmetric
	// left/right window-control insets and side cluster minimums so Search neither overlaps nor
	// teleports mid-animation when collapsing/expanding the sidebar.
	targetTopBarW, _ := c.Size()
	if targetTopBarW > 0 {
		if !prefs.SidebarCollapsed && !a.focusMode {
			targetTopBarW -= a.sidebarWidth + 10
		}
	} else {
		targetTopBarW = a.layoutMetrics().topBarRect.W
	}
	netTopBarW := targetTopBarW - padLeft - padRight
	isTagView := target.Kind == state.NavTag && strings.TrimSpace(target.ID) != ""
	activeTag := ""
	if isTagView {
		activeTag = strings.TrimSpace(strings.TrimLeft(target.ID, "#"))
	}
	isFolderView := target.Kind == state.NavFolder && strings.TrimSpace(target.ID) != ""
	showTopSearch := prefs.SidebarCollapsed
	sortMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)
	if !hs.sortDirInited || hs.lastSortMode != sortMode {
		hs.sortDir = defaultSortDirFor(sortMode)
		hs.lastSortMode = sortMode
		hs.sortDirInited = true
	}
	viewMode := state.NormalizeHomeViewMode(prefs.HomeViewMode)
	itemCount := a.browseItemCountHint(snap, target, hs)

	canMergeBrowse := !showingPinnedNote && target.Kind != state.NavTags && (!isTagView || !strings.EqualFold(hs.renamingTag, activeTag))
	minMergeW := float32(460)
	if showTopSearch {
		minMergeW = 600
	}
	if hasPinnedHome && prefs.SidebarCollapsed {
		minMergeW = 860
	}
	mergeBrowse := canMergeBrowse && netTopBarW >= minMergeW
	hs.controlsInTopBar = mergeBrowse

	leftMinW := float32(200)
	rightMinW := float32(120)
	if mergeBrowse {
		if viewMode == state.HomeViewList {
			rightMinW = 160
		} else {
			rightMinW = 280
		}
		if !showTopSearch {
			rightMinW -= 42
		}
		if hasPinnedHome && prefs.SidebarCollapsed {
			leftMinW = 368
		} else if isFolderView || isTagView {
			leftMinW = 280
		} else {
			leftMinW = 190
		}
	} else {
		if hasPinnedHome {
			leftMinW = 260
		}
		if showingPinnedNote {
			leftMinW = 310
			rightMinW = 140
		}
	}
	sideMinW := max(leftMinW, rightMinW)
	floatCenterSearch := netTopBarW >= 260+2*sideMinW+24
	compactSearch := showTopSearch && !floatCenterSearch && mergeBrowse && netTopBarW < leftMinW+rightMinW+284

	// Compute the available width of the left topbar cluster (accounting for topBar's Gap(10))
	// so deep folder breadcrumbs collapse intermediate ancestors gracefully before crowding Search.
	leftAvailW := netTopBarW - rightMinW - 10
	if showTopSearch {
		if floatCenterSearch {
			leftAvailW = (netTopBarW - 260 - 20) * 0.5
		} else if compactSearch {
			leftAvailW = netTopBarW - rightMinW - 34 - 20
		} else {
			leftAvailW = netTopBarW - rightMinW - 220 - 20
		}
	}

	// Left cluster
	leftRow := ui.Row(c.Key("tb-browse-left")).
		Grow(1).
		Shrink(1).
		MinWidth(88).
		FillHeight().
		AlignItems(ui.Center)
	if floatCenterSearch || !mergeBrowse {
		leftRow.Basis(0)
	}
	leftRow.Children(func() {
		a.renderExpandSidebarSlot(c, prefs.SidebarCollapsed, 6)
		if hasPinnedHome && prefs.SidebarCollapsed {
			// Keep Home <-> Workspace reachable in 1 click when the sidebar is collapsed.
			if mergeBrowse && !isFolderView && !isTagView && design.UseLiquidGlass(c) {
				grp := design.NewGlassGroup(c.Key("tb-browse-left-segs"), design.RadiusPill, 0)
				grp.AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
					stylePane := func(el ui.Element) {
						grp.Pane(design.StyleGlassGroupPane(el, design.RadiusPill, true))
					}
					a.renderPinnedHomeTopSwitcherStyled(c, hs, stylePane)
					a.renderHomeTabSwitcherStyled(c, stylePane)
				})
			} else {
				a.renderPinnedHomeTopSwitcher(c, hs)
				if mergeBrowse && !isFolderView && !isTagView {
					ui.Box(c).Width(8).Shrink(0)
					a.renderHomeTabSwitcher(c)
				}
			}
		} else if showingPinnedNote {
			wrapGlassPill(c, "tb-browse-crumb-pill", 14, func() {
				ui.Row(c.Key("tb-home-note-crumb")).Gap(5).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "home", 12, design.ColorForeground())
					ui.Text(c, "Home").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
				})
			})
		} else if mergeBrowse && !isFolderView && !isTagView {
			// Root Workspace browse: place All | Favorites directly in the single floating topbar row
			// without a redundant "Workspace" pill or a second tier of controls below.
			a.renderHomeTabSwitcher(c)
		} else {
			showCount := mergeBrowse && isFolderView && (!showTopSearch || leftAvailW >= 340)
			crumbAvailW := leftAvailW
			if prefs.SidebarCollapsed {
				crumbAvailW -= 40 // expand sidebar circle + gap
			}
			if showCount {
				crumbAvailW -= 56 // gap + "N items" label
			}
			a.renderBrowseBreadcrumbWithBudget(c, snap, target, crumbAvailW)
			if showCount {
				idx := a.workspaceIdx(snap)
				if node, ok := idx.tree.ByID[target.ID]; ok {
					ui.Box(c).Width(8).Shrink(0)
					ui.Text(c, folderDisplayCountLabel(idx, node.Info.ID)).
						SingleLine().
						Shrink(0).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground())
				}
			} else if mergeBrowse && isTagView {
				tagTag := activeTag
				ui.Box(c).Width(8).Shrink(0)
				wrapGlassPill(c, "tb-tag-actions-pill", 4, func() {
					design.GhostButton("home-tag-rename").
						Size(design.ButtonXs).
						Height(24).
						Radius(design.RadiusPill).
						Icon("pencil").
						Label("Rename tag").
						Tooltip("Rename #" + tagTag).
						OnClick(func() {
							hs.renamingTag = tagTag
							hs.renameTagDraft = tagTag
							hs.renameTagFocus = true
							a.st.Invalidate()
						}).
						Render(c)
					design.DestructiveButton("home-tag-delete").
						Size(design.ButtonXs).
						Height(24).
						Radius(design.RadiusPill).
						Icon("trash-2").
						Label("Delete tag").
						Tooltip("Delete #" + tagTag + " from all notes").
						OnClick(func() { a.deleteWorkspaceTagWithUndo(tagTag) }).
						Render(c)
				})
			}
		}
		ui.Box(c.Key("tb-drag-left")).Grow(1).Shrink(1).MinWidth(0).FillHeight().DragWindow()
	})

	// Show the topbar Search pill only when the sidebar is collapsed; when expanded,
	// sb-search-trigger already provides prominent ⌘K access on the left (avoid duplicate controls).
	// Keep Search in-flow between equal-basis leftRow and rightRow when centered so long breadcrumbs
	// or item counters can never slide underneath an absolute overlay.
	if showTopSearch {
		if floatCenterSearch {
			ui.Row(c.Key("tb-search-center-slot")).
				Shrink(0).
				FillHeight().
				Center().
				Children(func() {
					a.renderSearchPillStyled(c, false)
				})
		} else {
			a.renderSearchPillStyled(c, compactSearch)
		}
	}

	// Right cluster: browse controls (Sort + Select + Grid/List batched in one Merge: 0 glass group),
	// pinned Home note actions when active, and compact "+" when sidebar is collapsed.
	btnR := design.RadiusPill
	rightRow := ui.Row(c.Key("tb-browse-right")).
		FillHeight().
		Gap(HeaderActionsGap).
		AlignItems(ui.Center).
		Justify(ui.End)
	if floatCenterSearch || !mergeBrowse {
		rightRow.Grow(1).Shrink(1).Basis(0).MinWidth(88)
	} else {
		rightRow.Shrink(0).Padding(0, 0, 0, 8)
	}
	rightRow.Children(func() {
		if floatCenterSearch || !mergeBrowse {
			ui.Box(c.Key("tb-drag-right")).Grow(1).Shrink(1).MinWidth(0).FillHeight().DragWindow()
		}
		if mergeBrowse {
			a.renderHomeRightControls(c, sortMode, viewMode, itemCount)
		} else if showingPinnedNote {
			ui.Row(c.Key("tb-home-pinned-actions-wrap")).
				AlignItems(ui.Center).
				Shrink(0).
				Transition(design.WithMotion(c, design.TransitionOpacity())).
				Children(func() {
					wrapGlassPill(c, "tb-home-pinned-actions", 4, func() {
						design.GhostButton("home-pinned-open").
							Size(design.ButtonXs).
							Height(24).
							Radius(btnR).
							Icon("external-link").
							Label("Open note").
							Tooltip("Open in full editor").
							OnClick(func() { a.OpenNote(homeNoteID) }).
							Render(c)
						design.GhostButton("home-pinned-unpin").
							Size(design.ButtonXs).
							Height(24).
							Radius(btnR).
							Icon("x").
							Label("Remove from Home").
							Tooltip("Restore default Home view").
							OnClick(func() { a.SetHomeNote("") }).
							Render(c)
					})
				})
		}
		a.renderTopBarCreateSlot(c, prefs.SidebarCollapsed, btnR, true, true, 0)
	})
}

func (a *App) renderPinnedHomeTopSwitcher(c *ui.Context, hs *homeViewState) {
	a.renderPinnedHomeTopSwitcherStyled(c, hs, nil)
}

func (a *App) renderPinnedHomeTopSwitcherStyled(c *ui.Context, hs *homeViewState, stylePill func(ui.Element)) {
	segR := design.RadiusPill
	tabBar := ui.Row(c.Key("home-pinned-seg")).
		Height(34).
		Padding(2.1).
		Gap(2).
		AlignItems(ui.Center).
		Shrink(0)
	if stylePill != nil {
		stylePill(tabBar)
	} else {
		design.ApplyLiquidGlass(c, tabBar, design.GlassPill, segR)
	}

	pinnedActive := !hs.showAllBrowse
	itemR := design.RadiusPill

	tabBar.Children(func() {
		renderActivePill := func() {
			bg := ui.Box(c.Key("home-pinned-seg-pill")).
				Absolute().Top(0).Right(0).Bottom(0).Left(0).
				ZIndex(-1).
				PassThrough().
				Radius(itemR).
				Transition(design.WithMotion(c, design.TransitionMatchedIndicator("home-pinned-seg")))
			design.ApplyGlassBubblePillFor(c, bg)
		}

		homeBtn := ui.ButtonBase(c.Key("home-seg-pinned")).
			Label("Home page").
			FillHeight().
			Padding(0, 10).
			Radius(itemR).
			Row().
			Gap(5).
			Center().
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				if hs.showAllBrowse {
					hs.showAllBrowse = false
					a.st.Invalidate()
				}
			})
		homeFg := design.ColorMutedForeground()
		if pinnedActive {
			homeFg = design.ColorForeground()
		} else {
			// Keep inactive labels above the active sibling's sliding pill so gliding rightward never occludes them.
			homeBtn.ZIndex(1)
			if homeBtn.Hovered() {
				homeFg = design.ColorForeground()
			}
		}
		homeBtn.Children(func() {
			if pinnedActive {
				renderActivePill()
			}
			design.Icon(c, "home", 12, homeFg)
			ui.Text(c, "Home page").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(500).
				TextColor(homeFg)
		})

		allBtn := ui.ButtonBase(c.Key("home-seg-browse-all")).
			Label("Workspace").
			FillHeight().
			Padding(0, 10).
			Radius(itemR).
			Row().
			Center().
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				if !hs.showAllBrowse {
					_ = a.flushActiveNoteForSwitch()
					hs.showAllBrowse = true
					a.st.Invalidate()
				}
			})
		allFg := design.ColorMutedForeground()
		if !pinnedActive {
			allFg = design.ColorForeground()
		} else {
			allBtn.ZIndex(1)
			if allBtn.Hovered() {
				allFg = design.ColorForeground()
			}
		}
		allBtn.Children(func() {
			if !pinnedActive {
				renderActivePill()
			}
			ui.Text(c, "Workspace").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(500).
				TextColor(allFg)
		})
	})
}

func (a *App) renderSearchPill(c *ui.Context) {
	a.renderSearchPillStyled(c, false)
}

func (a *App) renderSearchPillStyled(c *ui.Context, compact bool) {
	pill := ui.ButtonBase(c.Key("tb-search-pill")).
		Label("Search").
		Height(34).
		Row().
		AlignItems(ui.Center).
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() { a.OpenCommandSearch() })
	if compact {
		pill.Size(34, 34).Center().Shrink(0)
	} else {
		pill.Width(260).MaxWidth(320).MinWidth(160).Shrink(1).Padding(0, 12, 0, 14).Gap(7)
	}

	design.ApplyLiquidGlass(c, pill, design.GlassPillInteractive, design.RadiusPill)
	if pill.Hovered() {
		pill.NoShadow()
		if design.UseLiquidGlass(c) {
			design.ApplyGlassPillRim(pill, 0.9, true)
			if theme.Dark() {
				pill.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.42))
			} else {
				pill.Shadow(0, 0, 0, 0.5, theme.RGBF(24, 52, 108, 0.095))
			}
		} else {
			pill.Background(design.ColorSearchPillFallbackHover())
			design.ApplyGlassPillRim(pill, 0.9, false)
			if theme.Dark() {
				pill.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.46))
			} else {
				pill.Shadow(0, 0, 0, 0.5, theme.RGBF(18, 36, 70, 0.11))
			}
		}
		design.ApplyShadows(pill, design.ShadowRest())
	}
	// Smoothly yield to sb-search-trigger while the floating hover sidebar is open (0pt reflow).
	applyHoverSidebarFade(c, pill, "sb-hover-fade", a.isSidebarHoverOpen())

	if compact {
		design.TooltipBelow(c, pill, "Search ("+design.FormatShortcut("⌘K")+")")
	}
	pill.Children(func() {
		design.Icon(c, "search", 13.5, design.ColorMutedForeground())
		if !compact {
			ui.Text(c, "Search…").
				SingleLine().
				Grow(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())
			ui.Text(c, design.FormatShortcut("⌘K")).
				SingleLine().
				Shrink(0).
				Font(theme.UIFamily()).
				FontSize(11).
				FontWeight(500).
				TextColor(design.ColorMutedForeground())
		}
	})
}

func (a *App) renderBrowseBreadcrumb(c *ui.Context, snap state.WorkspaceSnapshot, target state.NavTarget) {
	a.renderBrowseBreadcrumbWithBudget(c, snap, target, 0)
}

func (a *App) renderBrowseBreadcrumbWithBudget(c *ui.Context, snap state.WorkspaceSnapshot, target state.NavTarget, availW float32) {
	padX := float32(14)
	if target.Kind == state.NavFolder {
		padX = 10
	}
	wrapGlassPill(c, "tb-browse-crumb-pill", padX, func() {
		if target.Kind == state.NavTags {
			ui.Row(c.Key("tb-tags-crumbs")).Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				a.renderCrumbBtn(c, "tb-crumb-home", "Workspace", func() { a.OpenWorkspaceRoot() })
				design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
					design.Icon(c, "hash", 12, design.ColorMutedForeground())
					ui.Text(c, "Tags").
						SingleLine().
						Shrink(1).
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(600).
						TextColor(design.ColorForeground())
				})
			})
			return
		}
		if target.Kind == state.NavTag && strings.TrimSpace(target.ID) != "" {
			tagName := strings.TrimSpace(strings.TrimLeft(target.ID, "#"))
			ui.Row(c.Key("tb-tag-crumbs")).Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				a.renderCrumbBtn(c, "tb-crumb-home", "Workspace", func() { a.OpenWorkspaceRoot() })
				design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
				a.renderCrumbBtn(c, "tb-crumb-tags", "Tags", func() { a.OpenTags() })
				design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
				ui.Row(c).Label("#" + tagName).Gap(3).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
					_, _, tagDot := a.resolveTagColors(snap, tagName)
					design.Icon(c, "hash", 12, tagDot)
					ui.Text(c, truncateRunes(tagName, 24)).
						SingleLine().
						Shrink(1).
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(600).
						TextColor(design.ColorForeground())
				})
			})
			return
		}
		if target.Kind != state.NavFolder {
			hs := a.homeState()
			if hs.tab == homeTabFavorites && hs.scroll.Y >= 24 {
				ui.Row(c.Key("tb-fav-crumbs")).Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
					a.renderCrumbBtn(c, "tb-crumb-home", "Workspace", func() { a.OpenWorkspaceRoot() })
					renderCrumbSep(c)
					ui.Text(c, "Favorites").
						SingleLine().
						Shrink(1).
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(600).
						TextColor(design.ColorForeground())
				})
				return
			}
			if hs.tab == homeTabFavorites {
				ui.ButtonBase(c.Key("tb-crumb-home")).
					Label("Workspace").
					Row().AlignItems(ui.Center).
					Padding(0).
					Radius(6).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() { a.OpenWorkspaceRoot() }).
					Children(func() {
						ui.Text(c, "Workspace").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(12.5).
							FontWeight(500).
							TextColor(design.ColorForeground())
					})
				return
			}
			ui.Text(c, "Workspace").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(12.5).
				FontWeight(500).
				TextColor(design.ColorForeground())
			return
		}

		chain := folderBreadcrumbChainFromMap(a.workspaceIdx(snap).folderByID, target.ID)
		maxAncestors := 3
		if availW > 0 {
			switch {
			case availW < 340:
				maxAncestors = 0
			case availW < 460:
				maxAncestors = 1
			case availW < 560:
				maxAncestors = 2
			}
		}
		ui.Row(c.Key("tb-folder-crumbs")).Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			a.renderFolderDropCrumbBtnShrink(c, "tb-crumb-home", "Workspace", nil, 0, func() { a.OpenWorkspaceRoot() })
			if len(chain) > 1 {
				renderCrumbSep(c)
				a.renderCollapsedFolderAncestorsLimit(c, "tb-crumb-f-", chain[:len(chain)-1], 16, maxAncestors, false)
			}
			if len(chain) > 0 {
				leaf := chain[len(chain)-1]
				renderCrumbSep(c)
				ui.Text(c, truncateRunes(leaf.Name, 24)).
					SingleLine().
					Shrink(1).
					MinWidth(0).
					Padding(0, 2, 0, 0).
					Font(theme.UIFamily()).
					FontSize(12.5).
					FontWeight(600).
					TextColor(design.ColorForeground())
			}
		})
	})
}

// renderDocTopBar renders the clean document/whiteboard topbar matching the approved prototype:
// left glass breadcrumb pill; right single glass capsule with collapsed-sidebar create/search + doc actions + More.
func (a *App) renderDocTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	var activeNote *noteops.NoteDetail
	if a.route == RouteNote {
		_, activeNote = a.currentActiveNote()
	}
	// Left cluster
	ui.Row(c.Key("tb-doc-left")).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderExpandSidebarSlot(c, prefs.SidebarCollapsed, 8)
		wrapGlassPill(c, "tb-doc-crumb-pill", 12, func() {
			if a.route == RouteWhiteboard {
				a.renderWhiteboardBreadcrumb(c, snap, target.ID)
			} else {
				a.renderNoteBreadcrumb(c, snap, target.ID, activeNote)
			}
		})
	})

	// Draggable window spacer
	ui.Box(c.Key("tb-doc-drag")).Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	// Right cluster: Collection Record controls (Details / Layout when viewing a record) + collapsed-sidebar Create/Search (⌘K) + Favorites/Comments/Pin + More (⋯)
	btnR := design.RadiusPill
	var colDB model.Database
	hasRecControls := false
	if a.route == RouteNote {
		colDB, hasRecControls = a.activeNoteCollectionDB()
	}
	renderRecControls := func() {
		cs := a.colState()
		recSys := a.workspaceIdx(snap).dbSystemProps(colDB)
		if recSys.EffectiveRecordLayout() == model.RecordLayoutRightDetails {
			detBtn := ui.ButtonBase(c.Key("tb-rec-details")).
				Label("Details").
				Tooltip("Toggle right properties panel").
				Height(26).Padding(0, 9).Radius(btnR).
				Row().Gap(5).AlignItems(ui.Center).
				FocusRing(false).Cursor(ui.CursorPointer).
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() {
					a.setCollectionDetailsOpen(!cs.rightDetailsOpen)
				})
			if cs.rightDetailsOpen {
				detBtn.Background(design.ColorBrandAccentSoft())
			} else if detBtn.Hovered() {
				detBtn.Background(design.ColorWashHover())
			}
			detFg := design.ColorMutedForeground()
			if cs.rightDetailsOpen {
				detFg = design.ColorBrandAccent()
			}
			detBtn.Children(func() {
				design.Icon(c, "details-panel", 13, detFg)
				ui.Text(c, "Details").Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(detFg).SingleLine()
			})
		}

		var layoutBtn ui.Element
		layoutBtn = design.GhostButton("tb-rec-layout").
			Size(design.ButtonXs).
			Height(26).Radius(btnR).
			Icon("layout-dashboard").
			Label("Layout").
			Selected(cs.layoutMenuOpen).
			OnClick(func() {
				was := cs.layoutMenuOpen
				a.closeAllMenus()
				if !was {
					cs.layoutMenuOpen = true
					cs.layoutMenuDBID = colDB.ID
					cs.layoutMenuRect = layoutBtn.Bounds()
				}
			}).
			Render(c)
		design.TooltipBelow(c, layoutBtn, "Customize record layout")
	}
	renderDocRight := func() {
		a.renderTopBarCreateSlot(c, prefs.SidebarCollapsed, btnR, false, false, 0)

		// Show Global Command Search (⌘K) in topbar only when the sidebar is collapsed;
		// when expanded, sb-search-trigger already provides prominent ⌘K access (avoid duplicate controls).
		if prefs.SidebarCollapsed {
			searchBtn := design.GhostButton("tb-doc-search").
				Size(design.ButtonXs).
				Width(26).Height(26).Radius(btnR).
				Icon("search").
				OnClick(func() { a.OpenCommandSearch() }).
				Render(c).
				Label("Search")
			applyHoverSidebarFade(c, searchBtn, "sb-hover-fade", a.isSidebarHoverOpen())
			design.TooltipBelow(c, searchBtn, "Search ("+design.FormatShortcut("⌘K")+")")
		}

		if a.route == RouteNote {
			isFav := false
			if activeNote != nil && activeNote.ID == target.ID {
				isFav = activeNote.Pinned
			} else if sum, ok := a.st.FindNote(target.ID); ok {
				isFav = sum.Pinned
			}
			starTip := "Add to Favorites"
			if isFav {
				starTip = "Remove from Favorites"
			}
			starBtn := ui.ButtonBase(c.Key("tb-doc-star")).
				Label(starTip).
				Size(26, 26).
				Radius(btnR).
				Center().
				FocusRing(false).
				Cursor(ui.CursorPointer).
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() {
					a.toggleDocFavoriteWithFeedback(state.DocKindNote, target.ID, isFav)
				})
			if starBtn.Hovered() {
				starBtn.Background(design.ColorWashHover())
			}
			starCol := design.ColorForeground()
			starIcon := "star"
			if isFav {
				starCol = favoriteStarColor()
				starIcon = "star-filled"
			}
			starBtn.Children(func() {
				design.Icon(c, starIcon, 16, starCol)
			})
			design.TooltipBelow(c, starBtn, starTip)

			renderTopBarCommentsBtn(c, a, snap, target.ID, btnR)

			isPinnedDesk := a.IsNotePinnedToDesktop(target.ID)
			pinTip := "Pin note to desktop"
			if isPinnedDesk {
				pinTip = "Unpin from desktop"
			}
			pinBtn := design.GhostButton("tb-doc-pin-desktop").
				Size(design.ButtonXs).
				Width(26).Height(26).Radius(btnR).
				Icon("pin").
				Selected(isPinnedDesk).
				OnClick(func() {
					if isPinnedDesk {
						a.UnpinNoteFromDesktop(target.ID)
					} else {
						a.PinNoteToDesktop(target.ID)
					}
				}).
				Render(c).
				Label(pinTip)
			design.TooltipBelow(c, pinBtn, pinTip)
		} else if a.route == RouteWhiteboard {
			isFav := a.wbPinned
			if sum, ok := a.st.FindWhiteboard(target.ID); ok {
				isFav = sum.Pinned
			}
			starTip := "Add to Favorites"
			if isFav {
				starTip = "Remove from Favorites"
			}
			starBtn := ui.ButtonBase(c.Key("tb-doc-star")).
				Label(starTip).
				Size(26, 26).
				Radius(btnR).
				Center().
				FocusRing(false).
				Cursor(ui.CursorPointer).
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() {
					a.toggleDocFavoriteWithFeedback(state.DocKindWhiteboard, target.ID, isFav)
				})
			if starBtn.Hovered() {
				starBtn.Background(design.ColorWashHover())
			}
			starCol := design.ColorForeground()
			starIcon := "star"
			if isFav {
				starCol = favoriteStarColor()
				starIcon = "star-filled"
			}
			starBtn.Children(func() {
				design.Icon(c, starIcon, 16, starCol)
			})
			design.TooltipBelow(c, starBtn, starTip)
		}

		var splitBtn ui.Element
		splitOpen := a.IsSplitOpen()
		splitTip := "Open Split View (" + design.FormatShortcut("⌘⌥\\") + ")"
		if splitOpen {
			splitTip = "Close Split View (" + design.FormatShortcut("⌘⌥\\") + ")"
		}
		splitBtn = design.GhostButton("tb-doc-split").
			Size(design.ButtonXs).
			Width(26).Height(26).Radius(btnR).
			Icon("columns-2").
			Selected(splitOpen).
			OnClick(func() { a.ToggleSplitView() }).
			Render(c).
			Label("Split view")
		styleLightActiveTopBarBtn(splitBtn, splitOpen)
		design.TooltipBelow(c, splitBtn, splitTip)

		var moreBtn ui.Element
		moreBtn = design.GhostButton("tb-doc-more").
			Size(design.ButtonXs).
			Width(26).Height(26).Radius(btnR).
			Icon("ellipsis").
			Selected(a.docMenuOpen).
			OnClick(func() {
				wasOpen := a.docMenuOpen
				a.closeAllMenus()
				if !wasOpen {
					a.docMenuRect = outerCapsuleRect(moreBtn.Bounds())
					a.docMenuOpen = true
					a.docMenuSubWidth = false
					a.docMenuSubShare = false
				}
			}).
			Render(c).
			Label("More actions")
		styleLightActiveTopBarBtn(moreBtn, a.docMenuOpen)
		design.TooltipBelow(c, moreBtn, "More actions")
	}
	if hasRecControls && design.UseLiquidGlass(c) {
		grp := design.NewGlassGroup(c.Key("tb-doc-right-group"), design.RadiusPill, 0)
		grp.AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
			stylePane := func(el ui.Element) {
				grp.Pane(design.StyleGlassGroupPane(el, design.RadiusPill, true))
			}
			wrapGlassPillStyled(c, "tb-rec-controls", 4, stylePane, renderRecControls)
			wrapGlassPillStyled(c, "tb-doc-right", 4, stylePane, renderDocRight)
		})
	} else {
		if hasRecControls {
			wrapGlassPill(c, "tb-rec-controls", 4, renderRecControls)
		}
		wrapGlassPill(c, "tb-doc-right", 4, renderDocRight)
	}
}

func (a *App) renderCrumbBtn(c *ui.Context, id, label string, onClick func()) {
	a.renderCrumbBtnShrink(c, id, label, 1, onClick)
}

func (a *App) renderCrumbBtnShrink(c *ui.Context, id, label string, shrink float32, onClick func()) {
	crumbR := design.RadiusPill
	btn := ui.ButtonBase(c.Key(id)).
		Label(label).
		Height(24).
		Padding(0, 4).
		Shrink(shrink).
		MinWidth(0).
		Radius(crumbR).
		Row().
		Center().
		FocusRing(false).
		Cursor(ui.CursorPointer).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if onClick != nil {
		btn.OnClick(onClick)
	}
	hovered := btn.Hovered()
	fg := design.ColorMutedForeground()
	if hovered {
		btn.Background(design.ColorWashHover())
		fg = design.ColorForeground()
	}
	btn.Children(func() {
		ui.Text(c, label).
			SingleLine().
			Shrink(shrink).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			TextColor(fg)
	})
}

// renderFolderDropCrumbBtn wraps renderCrumbBtn as a multi-payload folder drop target
// so items can be dragged upward into ancestor folders or Workspace root even when the sidebar is collapsed.
func (a *App) renderFolderDropCrumbBtn(c *ui.Context, id, label string, targetFolderID *string, onClick func()) {
	a.renderFolderDropCrumbBtnShrink(c, id, label, targetFolderID, 1, onClick)
}

func (a *App) renderFolderDropCrumbBtnShrink(c *ui.Context, id, label string, targetFolderID *string, shrink float32, onClick func()) {
	var dst *string
	if targetFolderID != nil && strings.TrimSpace(*targetFolderID) != "" {
		cp := strings.TrimSpace(*targetFolderID)
		dst = &cp
	}
	drop := ui.Box(c.Key(id + "-drop")).Shrink(shrink).MinWidth(0).Radius(design.RadiusPill)
	if a.bindFolderDropTarget(drop, dst, func(srcID string) bool {
		return dst == nil || srcID != *dst
	}) {
		drop.Background(design.ColorBrandAccentSoft()).
			Shadow(0, 0, 0, 1.25, design.ColorBrandAccent())
	}
	drop.Children(func() {
		a.renderCrumbBtnShrink(c, id, label, shrink, onClick)
	})
}

func (a *App) renderCollapsedFolderAncestors(c *ui.Context, keyPrefix string, ancestors []noteops.FolderInfo, maxRunes int, trailingSep bool) {
	a.renderCollapsedFolderAncestorsLimit(c, keyPrefix, ancestors, maxRunes, 3, trailingSep)
}

func (a *App) renderCollapsedFolderAncestorsLimit(c *ui.Context, keyPrefix string, ancestors []noteops.FolderInfo, maxRunes, maxVisible int, trailingSep bool) {
	renderOne := func(f noteops.FolderInfo) {
		fid := f.ID
		a.renderFolderDropCrumbBtnShrink(c, keyPrefix+fid, truncateRunes(f.Name, maxRunes), &fid, 2, func() { a.OpenFolder(fid) })
	}
	renderEllipsis := func(hidden []noteops.FolderInfo) {
		hiddenNames := make([]string, 0, len(hidden))
		for _, h := range hidden {
			hiddenNames = append(hiddenNames, h.Name)
		}
		el := ui.Row(c.Key(keyPrefix+"ellipsis")).
			Height(24).
			Padding(0, 4).
			Shrink(0).
			Center().
			Children(func() {
				ui.Text(c, "…").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
			})
		design.TooltipBelow(c, el, strings.Join(hiddenNames, " / "))
	}
	if maxVisible < 0 {
		maxVisible = 0
	}
	if len(ancestors) <= maxVisible {
		for i, f := range ancestors {
			if i > 0 {
				renderCrumbSep(c)
			}
			renderOne(f)
		}
	} else if maxVisible == 0 {
		renderEllipsis(ancestors)
	} else if maxVisible == 1 {
		renderEllipsis(ancestors[:len(ancestors)-1])
		renderCrumbSep(c)
		renderOne(ancestors[len(ancestors)-1])
	} else {
		tailCount := maxVisible - 1
		if tailCount > 2 {
			tailCount = 2
		}
		hiddenStart := 1
		hiddenEnd := len(ancestors) - tailCount
		if hiddenEnd <= hiddenStart {
			renderEllipsis(ancestors[:len(ancestors)-tailCount])
		} else {
			renderOne(ancestors[0])
			renderCrumbSep(c)
			renderEllipsis(ancestors[hiddenStart:hiddenEnd])
		}
		for _, tail := range ancestors[hiddenEnd:] {
			renderCrumbSep(c)
			renderOne(tail)
		}
	}
	if trailingSep && len(ancestors) > 0 {
		renderCrumbSep(c)
	}
}

func (a *App) renderCollectionTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	db, found := a.st.FindDatabase(target.ID)
	ui.Row(c.Key("tb-col-left")).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderExpandSidebarSlot(c, prefs.SidebarCollapsed, 8)
		wrapGlassPill(c, "tb-col-crumb-pill", 12, func() {
			ui.Row(c.Key("tb-col-crumbs")).Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				a.renderFolderDropCrumbBtn(c, "tb-col-home", "Workspace", nil, func() { a.OpenWorkspaceRoot() })
				renderCrumbSep(c)
				if found && db.FolderID != nil && strings.TrimSpace(*db.FolderID) != "" {
					a.renderCollapsedFolderAncestors(c, "tb-col-f-", folderBreadcrumbChainFromMap(a.workspaceIdx(snap).folderByID, *db.FolderID), 18, true)
				}
				ui.Row(c).Padding(0, 2).AlignItems(ui.Center).Shrink(0).Children(func() {
					design.Icon(c, "layers", 13.5, design.ColorBrandAccent())
				})
				name := "Untitled"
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

	ui.Box(c.Key("tb-col-drag")).Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	btnR := design.RadiusPill
	wrapGlassPill(c, "tb-col-right", 4, func() {
		a.renderTopBarCreateSlot(c, prefs.SidebarCollapsed, btnR, false, false, 0)
		if prefs.SidebarCollapsed {
			colSearchBtn := design.GhostButton("tb-col-search").
				Size(design.ButtonXs).
				Width(26).Height(26).Radius(btnR).
				Icon("search").
				OnClick(func() { a.OpenCommandSearch() }).
				Render(c).
				Label("Search")
			applyHoverSidebarFade(c, colSearchBtn, "sb-hover-fade", a.isSidebarHoverOpen())
			design.TooltipBelow(c, colSearchBtn, "Search ("+design.FormatShortcut("⌘K")+")")
		}

		splitOpen := a.IsSplitOpen()
		splitTip := "Open Split View (" + design.FormatShortcut("⌘⌥\\") + ")"
		if splitOpen {
			splitTip = "Close Split View (" + design.FormatShortcut("⌘⌥\\") + ")"
		}
		colSplitBtn := design.GhostButton("tb-col-split").
			Size(design.ButtonXs).
			Width(26).Height(26).Radius(btnR).
			Icon("columns-2").
			Selected(splitOpen).
			OnClick(func() { a.ToggleSplitView() }).
			Render(c).
			Label("Split view")
		styleLightActiveTopBarBtn(colSplitBtn, splitOpen)
		design.TooltipBelow(c, colSplitBtn, splitTip)

		if found {
			var colMoreBtn ui.Element
			colMoreBtn = design.GhostButton("tb-col-more").
				Size(design.ButtonXs).
				Width(26).Height(26).Radius(btnR).
				Icon("ellipsis").
				Selected(a.colTopMoreOpen).
				OnClick(func() {
					wasOpen := a.colTopMoreOpen
					a.closeAllMenus()
					if !wasOpen {
						a.colTopMoreRect = outerCapsuleRect(colMoreBtn.Bounds())
						a.colTopMoreOpen = true
					}
				}).
				Render(c).
				Label("Collection actions")
			styleLightActiveTopBarBtn(colMoreBtn, a.colTopMoreOpen)
			design.TooltipBelow(c, colMoreBtn, "Collection actions")
		}
	})
}

func (a *App) renderNoteBreadcrumb(c *ui.Context, snap state.WorkspaceSnapshot, noteID string, activeNote *noteops.NoteDetail) {
	ui.Row(c.Key("tb-note-crumbs")).Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderFolderDropCrumbBtn(c, "tb-note-home", "Workspace", nil, func() { a.OpenWorkspaceRoot() })
		renderCrumbSep(c)

		var dbID string
		if activeNote != nil && activeNote.DatabaseID != nil {
			dbID = strings.TrimSpace(*activeNote.DatabaseID)
		} else if sum, ok := a.st.FindNote(noteID); ok && sum.DatabaseID != nil {
			dbID = strings.TrimSpace(*sum.DatabaseID)
		}
		if dbID != "" {
			if db, ok := a.st.FindDatabase(dbID); ok {
				if db.FolderID != nil && strings.TrimSpace(*db.FolderID) != "" {
					a.renderCollapsedFolderAncestors(c, "tb-note-f-", folderBreadcrumbChainFromMap(a.workspaceIdx(snap).folderByID, *db.FolderID), 18, true)
				}
				colName := strings.TrimSpace(db.Name)
				if colName == "" {
					colName = "Untitled"
				}
				cid := db.ID
				a.renderCrumbBtn(c, "tb-note-col-"+cid, truncateRunes(colName, 20), func() { a.OpenCollection(cid) })
				renderCrumbSep(c)
			}
		} else {
			var fid string
			if activeNote != nil && activeNote.FolderID != nil {
				fid = *activeNote.FolderID
			} else if sum, ok := a.st.FindNote(noteID); ok && sum.FolderID != nil {
				fid = *sum.FolderID
			}
			if fid != "" {
				a.renderCollapsedFolderAncestors(c, "tb-note-f-", folderBreadcrumbChainFromMap(a.workspaceIdx(snap).folderByID, fid), 18, true)
			}
		}

		title := noteDisplayTitle(a.noteTitle, "")
		if activeNote != nil {
			title = noteDisplayTitle(a.noteTitle, activeNote.Excerpt)
		}
		ui.Text(c, truncateRunes(title, 36)).
			SingleLine().
			Shrink(1).
			Font(theme.UIFamily()).
			FontSize(12.5).
			FontWeight(600).
			TextColor(design.ColorForeground())
	})
}

func (a *App) renderWhiteboardBreadcrumb(c *ui.Context, snap state.WorkspaceSnapshot, wbID string) {
	ui.Row(c.Key("tb-wb-crumbs")).Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderFolderDropCrumbBtn(c, "tb-wb-home", "Workspace", nil, func() { a.OpenWorkspaceRoot() })
		renderCrumbSep(c)

		var fid string
		if sum, ok := a.st.FindWhiteboard(wbID); ok && sum.FolderID != nil {
			fid = *sum.FolderID
		}
		if fid != "" {
			a.renderCollapsedFolderAncestors(c, "tb-wb-f-", folderBreadcrumbChainFromMap(a.workspaceIdx(snap).folderByID, fid), 18, true)
		}

		ui.Row(c).Padding(0, 2).AlignItems(ui.Center).Shrink(0).Children(func() {
			design.Icon(c, "board", 13.5, design.ColorBrandAccent())
		})

		prevTitle := a.wbTitle
		inp := ui.TextInputBase(c.Key("tb-wb-title-"+wbID), &a.wbTitle).
			Label("Canvas title").
			Width(196).
			Height(26).
			Padding(0, 6).
			Radius(design.G.MenuRowR).
			Font(theme.UIFamily()).
			FontSize(12.5).
			FontWeight(600).
			TextColor(design.ColorForeground()).
			Placeholder("Untitled Canvas").
			PlaceholderColor(design.ColorFieldPlaceholder()).
			CaretColor(theme.Caret()).
			SelectionColor(theme.Selection()).
			FocusRing(false).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape {
					a.wbTitleEscCanceled = true
					if sum, ok := a.st.FindWhiteboardAny(wbID); ok {
						reverted := whiteboardDisplayTitle(sum.Title)
						a.wbTitle = reverted
						k.SetText(reverted)
					}
					return true
				}
				return false
			})

		if inp.Focused() {
			design.ApplyFieldSurface(inp, false, true, false)
		} else {
			inp.Cursor(ui.CursorText)
			design.TooltipBelow(c, inp, "Click to rename canvas")
			if inp.Hovered() {
				inp.Background(design.ColorMuted()).Border(0.75, design.ColorSurfaceRim())
			} else {
				inp.Border(0.75, ui.Color{})
			}
		}
		if inp.Shortcut(0, ui.KeyEscape) {
			a.wbTitleEscCanceled = true
			if sum, ok := a.st.FindWhiteboardAny(wbID); ok {
				a.wbTitle = whiteboardDisplayTitle(sum.Title)
			}
		} else if inp.FocusLeft() {
			if a.wbTitleEscCanceled {
				a.wbTitleEscCanceled = false
			} else {
				if strings.TrimSpace(a.wbTitle) == "" {
					a.wbTitle = "Untitled Canvas"
				}
				a.saveWhiteboardTitle(wbID, a.wbTitle)
			}
		} else if inp.Submitted() || (!a.wbTitleEscCanceled && prevTitle != a.wbTitle && !inp.Focused()) {
			a.wbTitleEscCanceled = false
			if strings.TrimSpace(a.wbTitle) == "" {
				a.wbTitle = "Untitled Canvas"
			}
			a.saveWhiteboardTitle(wbID, a.wbTitle)
		} else if inp.Changed() {
			a.wbTitleEscCanceled = false
		}
	})
}

func (a *App) renderTopBarMenus(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	_ state.UIPrefs,
	target state.NavTarget,
) {
	// Collection Topbar "…" More Menu
	if a.colTopMoreOpen && target.Kind == state.NavDatabase && target.ID != "" {
		db, ok := a.st.FindDatabase(target.ID)
		if !ok {
			a.colTopMoreOpen = false
		} else {
			dbID := db.ID
			left, top, fitH, _ := placePopover(c, a.colTopMoreRect, design.AlignEnd, design.MenuWSM, 160, 320)
			ui.Overlay(c, func() {
				ui.Box(c.Key("tb-col-more-backdrop")).
					Absolute().
					Top(0).
					Right(0).
					Bottom(0).
					Left(0).
					OnClick(func() { a.colTopMoreOpen = false })

				design.NewPopover("tb-col-more-popover").
					Menu().
					Width(design.MenuWSM).
					Fit(fitH).
					Render(c, func(c *ui.Context) {
						design.NewMenuItem("tbc-rename").Icon("pencil").Label("Rename").OnClick(func() {
							a.colTopMoreOpen = false
							a.colState().focusCollectionTitle = true
							a.st.Invalidate()
						}).Render(c)
						design.NewMenuItem("tbc-move").Icon("folder-input").Label("Move to…").OnClick(func() {
							a.colTopMoreOpen = false
							a.OpenMoveDialog(state.DocKindCollection, dbID)
						}).Render(c)
						design.NewMenuItem("tbc-copy-link").Icon("link").Label("Copy Deep Link").OnClick(func() {
							a.colTopMoreOpen = false
							a.CopyDeepLink(c, model.DeepLinkTarget{Kind: model.DeepLinkCollection, Ref: dbID})
						}).Render(c)
						design.MenuSeparator(c)
						design.NewMenuItem("tbc-hide").Icon("eye-off").Label("Hide").OnClick(func() {
							a.colTopMoreOpen = false
							a.HideCollection(dbID)
						}).Render(c)
						design.NewMenuItem("tbc-trash").Icon("bin").Label("Move to Trash").Destructive(true).OnClick(func() {
							a.colTopMoreOpen = false
							a.DeleteCollection(dbID)
						}).Render(c)
					}).
					Absolute().
					Left(left).
					Top(top)
			})
		}
	}

	// Topbar "+" New Menu (shown when sidebar is collapsed)
	if a.topNewMenuOpen {
		folderID := a.activeContextFolderID()
		a.renderQuickCreatePopover(c, snap, quickCreateOpts{
			anchorRect: a.topNewMenuRect,
			align:      design.AlignEnd,
			backdropID: "tb-new-backdrop",
			popoverID:  "tb-new-popover",
			prefix:     "tbn",
			tplSource:  "tb",
			folderID:   folderID,
			showFolder: a.topNewAllowDir,
			onClose: func() {
				a.topNewMenuOpen = false
				a.closeNoteTemplateMenus()
			},
		})
	}
}
