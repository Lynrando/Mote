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
	isGlass := theme.IsGlassSurface()
	padLeft := float32(20)
	padRight := float32(20)
	if !isGlass {
		padLeft = 28
		padRight = 24
	}
	if prefs.SidebarCollapsed || a.focusMode {
		if isGlass {
			padLeft = max(trafficLightsInset(c)+4, 82)
		} else {
			padLeft = max(trafficLightsInset(c)+14, 92)
		}
	}

	topBar := ui.Row(c).Key("mote-topbar").
		FillWidth().
		Height(HeaderH).
		Gap(10).
		AlignItems(ui.Center).
		Shrink(0)
	animPadLeft := padLeft
	if !c.Preferences().ReduceMotion && !c.Instant() {
		animPadLeft = topBar.AnimateTo("topbar-pad-left", padLeft, design.AnimPanel)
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
		case RouteSettings:
			a.renderSettingsTopBar(c, prefs)
		case RouteHidden:
			a.renderHiddenTopBar(c, snap, prefs)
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
	btnR := design.SurfaceRadiusControl()
	if theme.IsGlassSurface() {
		btnR = design.RadiusPill
	}
	ui.Row(c).Key("tb-settings-left").AlignItems(ui.Center).Shrink(0).Children(func() {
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
			ui.Box(c).Key("tb-settings-sep").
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
	ui.Box(c).Key("tb-settings-drag").Grow(1).FillHeight().DragWindow()
}

func renderCrumbSep(c *ui.Context) {
	design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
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
				a.topNewMenuRect = addBtn.Bounds()
				a.topNewAllowDir = true
				a.topNewMenuOpen = true
			}
		}).
		Render(c).
		Label("New")
	design.TooltipBelow(c, addBtn, "New or import")
}

func (a *App) renderFocusTopBar(c *ui.Context) {
	ui.Row(c).Key("tb-focus-wrap").
		FillWidth().
		FillHeight().
		AlignItems(ui.Center).
		Transition(design.WithMotion(c, design.TransitionOpacity())).
		Children(func() {
			ui.Box(c).Key("tb-focus-drag").Grow(1).FillHeight().DragWindow()
			design.OutlineButton("tb-exit-focus").
				Size(design.ButtonTool).
				Icon("minimize").
				Label("Exit focus").
				Tooltip("Exit focus mode (⌘.)").
				OnClick(func() { a.ToggleFocusMode() }).
				Render(c)
		})
}

func (a *App) renderExpandSidebarBtn(c *ui.Context) {
	btnR := design.SurfaceRadiusControl()
	if theme.IsGlassSurface() {
		btnR = design.RadiusPill
	}
	expandBtn := design.GhostButton("tb-expand-sb").
		Radius(btnR).
		Icon("sidebar").
		OnClick(func() { a.ToggleSidebar() }).
		Render(c).
		Label("Expand sidebar")
	design.TooltipBelow(c, expandBtn, "Expand sidebar (⌘\\)")
}

// renderExpandSidebarSlot animates the collapsed-sidebar toggle button's horizontal slot
// in exact lockstep with topbar-pad-left and mote-sidebar-host so breadcrumbs never snap.
func (a *App) renderExpandSidebarSlot(c *ui.Context, open bool, gapAfter float32) {
	const btnW float32 = 28
	fullW := btnW + gapAfter
	host := ui.Row(c).Key("tb-expand-sb-slot").AlignItems(ui.Center).Shrink(0)
	target := float32(0)
	if open {
		target = 1
	}
	p := target
	if !c.Preferences().ReduceMotion && !c.Instant() {
		p = host.AnimateTo("open", target, design.AnimPanel)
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
		inner := ui.Row(c).Key("tb-expand-sb-inner").Width(fullW).AlignItems(ui.Center).Shrink(0)
		if p < 1 {
			inner.Opacity(min(1, p*1.65))
		}
		inner.Children(func() {
			a.renderExpandSidebarBtn(c)
		})
	})
}

// renderTopBarCreateSlot animates the collapsed-sidebar "+" button slot in exact lockstep
// with sidebar collapse/expand.
func (a *App) renderTopBarCreateSlot(c *ui.Context, open bool, btnR float32, inGlassPill bool, gapAfter float32) {
	fullW := float32(26) + gapAfter
	if inGlassPill && theme.IsGlassSurface() {
		fullW = 34 + gapAfter
	}
	host := ui.Row(c).Key("tb-create-slot").AlignItems(ui.Center).Shrink(0)
	target := float32(0)
	if open {
		target = 1
	}
	p := target
	if !c.Preferences().ReduceMotion && !c.Instant() {
		p = host.AnimateTo("open", target, design.AnimPanel)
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
		inner := ui.Row(c).Key("tb-create-inner").Width(fullW).AlignItems(ui.Center).Shrink(0)
		if p < 1 {
			inner.Opacity(min(1, p*1.65))
		}
		inner.Children(func() {
			if inGlassPill {
				wrapGlassPill(c, "tb-browse-create-pill", 4, func() {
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

	// Compute floatCenterSearch from the TARGET workspace width (not mid-flight topBar.Bounds().W)
	// so collapsing/expanding the sidebar never crosses 820pt mid-animation and teleports Search.
	targetTopBarW, _ := c.Size()
	if targetTopBarW > 0 {
		if theme.IsGlassSurface() {
			targetTopBarW -= 20
		}
		if !prefs.SidebarCollapsed && !a.focusMode {
			targetTopBarW -= a.sidebarWidth
			if theme.IsGlassSurface() {
				targetTopBarW -= 10
			}
		}
	} else {
		targetTopBarW = a.layoutMetrics().topBarRect.W
	}
	floatCenterSearch := targetTopBarW >= 820

	// Left cluster
	ui.Row(c).Key("tb-browse-left").
		Grow(1).
		Shrink(1).
		Basis(0).
		MinWidth(88).
		FillHeight().
		AlignItems(ui.Center).
		Children(func() {
			a.renderExpandSidebarSlot(c, prefs.SidebarCollapsed, 6)
			if hasPinnedHome && prefs.SidebarCollapsed {
				// Keep Home <-> Workspace reachable in 1 click when the sidebar is collapsed.
				a.renderPinnedHomeTopSwitcher(c, hs)
			} else if showingPinnedNote {
				wrapGlassPill(c, "tb-browse-crumb-pill", 14, func() {
					ui.Row(c).Key("tb-home-note-crumb").Gap(5).AlignItems(ui.Center).Children(func() {
						design.Icon(c, "home", 12, design.ColorForeground())
						ui.Text(c, "Home").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(12.5).
							FontWeight(500).
							TextColor(design.ColorForeground())
					})
				})
			} else {
				a.renderBrowseBreadcrumb(c, snap, target)
			}
			ui.Box(c).Key("tb-drag-left").Grow(1).Shrink(1).MinWidth(8).FillHeight().DragWindow()
		})

	// Show the topbar Search pill only when the sidebar is collapsed; when expanded,
	// sb-search-trigger already provides prominent ⌘K access on the left (avoid duplicate controls).
	showTopSearch := prefs.SidebarCollapsed
	if showTopSearch && !floatCenterSearch {
		a.renderSearchPill(c)
	}

	// Right cluster: pinned Home note actions when active, plus compact "+" when sidebar is collapsed.
	btnR := design.SurfaceRadiusControl()
	if theme.IsGlassSurface() {
		btnR = design.RadiusPill
	}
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
			if showingPinnedNote {
				ui.Row(c).Key("tb-home-pinned-actions-wrap").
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
			a.renderTopBarCreateSlot(c, prefs.SidebarCollapsed, btnR, true, 0)
		})

	if showTopSearch && floatCenterSearch {
		ui.Row(c).Key("tb-search-center-layer").
			Absolute().Left(0).Right(0).Top(0).Bottom(0).
			Justify(ui.Center).AlignItems(ui.Center).
			PassThrough().
			Children(func() {
				a.renderSearchPill(c)
			})
	}
}

func (a *App) renderPinnedHomeTopSwitcher(c *ui.Context, hs *homeViewState) {
	isGlass := theme.IsGlassSurface()
	segR := design.SurfaceRadiusControl()
	bg := design.ColorSurfaceSubtle()
	border := design.ColorCardBorder()
	if isGlass {
		segR = design.RadiusPill
		bg = design.ColorSurfaceGlassPill()
	}

	tabBar := ui.Row(c).Key("home-pinned-seg").
		Height(32).
		Padding(3).
		Gap(2).
		Radius(segR).
		Background(bg).
		Border(0.5, border).
		AlignItems(ui.Center).
		Shrink(0)
	if isGlass {
		design.ApplyShadows(tabBar, design.ShadowGlassPill())
	}

	pinnedActive := !hs.showAllBrowse
	itemR := design.InnerRadius(segR, 3)
	if isGlass {
		itemR = design.RadiusPill
	}

	tabBar.Children(func() {
		renderActivePill := func() {
			bg := ui.Box(c).Key("home-pinned-seg-pill").
				Absolute().Top(0).Right(0).Bottom(0).Left(0).
				ZIndex(-1).
				PassThrough().
				Radius(itemR).
				Background(design.ColorSidebarActivePill()).
				Transition(design.WithMotion(c, design.TransitionMatchedIndicator("home-pinned-seg")))
			if !theme.Dark() {
				design.ApplyShadows(bg, design.ShadowXs())
			}
		}

		homeBtn := ui.ButtonBase(c.Key("home-seg-pinned")).
			Label("Home page").
			Height(26).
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
			Height(26).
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
		Label("Search").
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
		Transition(design.WithMotion(c, design.TransitionColors())).
		OnClick(func() { a.OpenCommandSearch() })

	if isGlass {
		design.ApplyShadows(pill, design.ShadowGlassPill())
	}
	if pill.Hovered() {
		pill.Background(design.ColorCard()).Border(0.5, design.ColorRing())
	}

	pill.Children(func() {
		design.Icon(c, "search", 13.5, design.ColorMutedForeground())
		ui.Text(c, "Search…").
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
		if target.Kind == state.NavTags {
			ui.Row(c).Key("tb-tags-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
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
			ui.Row(c).Key("tb-tag-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				a.renderCrumbBtn(c, "tb-crumb-home", "Workspace", func() { a.OpenWorkspaceRoot() })
				design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
				a.renderCrumbBtn(c, "tb-crumb-tags", "Tags", func() { a.OpenTags() })
				design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
				ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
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
			if a.homeState().tab == homeTabFavorites {
				ui.Row(c).Key("tb-fav-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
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
			ui.Text(c, "Workspace").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(12.5).
				FontWeight(500).
				TextColor(design.ColorForeground())
			return
		}

		chain := folderBreadcrumbChain(snap.Folders, target.ID)
		ui.Row(c).Key("tb-folder-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			a.renderCrumbBtn(c, "tb-crumb-home", "Workspace", func() { a.OpenWorkspaceRoot() })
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
// left glass breadcrumb pill; right single glass capsule with collapsed-sidebar create/search + doc actions + More.
func (a *App) renderDocTopBar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	isGlass := theme.IsGlassSurface()
	var activeNote *noteops.NoteDetail
	if a.route == RouteNote {
		_, activeNote = a.currentActiveNote()
	}
	// Left cluster
	ui.Row(c).Key("tb-doc-left").AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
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
	ui.Box(c).Key("tb-doc-drag").Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	// Right cluster: Collection Record controls (Details / Layout when viewing a record) + collapsed-sidebar Create/Search (⌘K) + Favorites/Comments/Pin + More (⋯)
	btnR := design.SurfaceRadiusControl()
	if isGlass {
		btnR = design.RadiusPill
	}
	if a.route == RouteNote {
		if colDB, ok := a.activeNoteCollectionDB(); ok {
			cs := a.colState()
			recSys := colDB.ParseSystemProps()
			wrapGlassPill(c, "tb-rec-controls", 4, func() {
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
			})
		}
	}
	wrapGlassPill(c, "tb-doc-right", 4, func() {
		a.renderTopBarCreateSlot(c, prefs.SidebarCollapsed, btnR, false, 0)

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
			design.TooltipBelow(c, searchBtn, "Search (⌘K)")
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
					a.docMenuRect = moreBtn.Bounds()
					a.docMenuOpen = true
					a.docMenuSubWidth = false
				}
			}).
			Render(c).
			Label("More actions")
		design.TooltipBelow(c, moreBtn, "More actions")
	})
}

func (a *App) renderCrumbBtn(c *ui.Context, id, label string, onClick func()) {
	crumbR := design.G.MenuRowR
	if theme.IsGlassSurface() {
		crumbR = design.RadiusPill
	}
	btn := ui.ButtonBase(c.Key(id)).
		Label(label).
		Height(24).
		Padding(0, 6).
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
	ui.Row(c).Key("tb-col-left").AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderExpandSidebarSlot(c, prefs.SidebarCollapsed, 8)
		wrapGlassPill(c, "tb-col-crumb-pill", 12, func() {
			ui.Row(c).Key("tb-col-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				a.renderCrumbBtn(c, "tb-col-home", "Workspace", func() { a.OpenWorkspaceRoot() })
				renderCrumbSep(c)
				if found && db.FolderID != nil && strings.TrimSpace(*db.FolderID) != "" {
					for _, f := range folderBreadcrumbChain(snap.Folders, *db.FolderID) {
						fid := f.ID
						a.renderCrumbBtn(c, "tb-col-f-"+fid, truncateRunes(f.Name, 18), func() { a.OpenFolder(fid) })
						renderCrumbSep(c)
					}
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

	ui.Box(c).Key("tb-col-drag").Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	btnR := design.SurfaceRadiusControl()
	if isGlass {
		btnR = design.RadiusPill
	}
	wrapGlassPill(c, "tb-col-right", 4, func() {
		a.renderTopBarCreateSlot(c, prefs.SidebarCollapsed, btnR, false, 0)
		if prefs.SidebarCollapsed {
			colSearchBtn := design.GhostButton("tb-col-search").
				Size(design.ButtonXs).
				Width(26).Height(26).Radius(btnR).
				Icon("search").
				OnClick(func() { a.OpenCommandSearch() }).
				Render(c).
				Label("Search")
			design.TooltipBelow(c, colSearchBtn, "Search (⌘K)")
		}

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
						a.colTopMoreRect = colMoreBtn.Bounds()
						a.colTopMoreOpen = true
					}
				}).
				Render(c).
				Label("Collection actions")
			design.TooltipBelow(c, colMoreBtn, "Collection actions")
		}
	})
}

func (a *App) renderNoteBreadcrumb(c *ui.Context, snap state.WorkspaceSnapshot, noteID string, activeNote *noteops.NoteDetail) {
	ui.Row(c).Key("tb-note-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderCrumbBtn(c, "tb-note-home", "Workspace", func() { a.OpenWorkspaceRoot() })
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
					for _, f := range folderBreadcrumbChain(snap.Folders, *db.FolderID) {
						fid := f.ID
						a.renderCrumbBtn(c, "tb-note-f-"+fid, truncateRunes(f.Name, 18), func() { a.OpenFolder(fid) })
						renderCrumbSep(c)
					}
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
				for _, f := range folderBreadcrumbChain(snap.Folders, fid) {
					id := f.ID
					a.renderCrumbBtn(c, "tb-note-f-"+id, truncateRunes(f.Name, 18), func() { a.OpenFolder(id) })
					renderCrumbSep(c)
				}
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
	ui.Row(c).Key("tb-wb-crumbs").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderCrumbBtn(c, "tb-wb-home", "Workspace", func() { a.OpenWorkspaceRoot() })
		renderCrumbSep(c)

		var fid string
		if sum, ok := a.st.FindWhiteboard(wbID); ok && sum.FolderID != nil {
			fid = *sum.FolderID
		}
		if fid != "" {
			for _, f := range folderBreadcrumbChain(snap.Folders, fid) {
				id := f.ID
				a.renderCrumbBtn(c, "tb-wb-f-"+id, truncateRunes(f.Name, 18), func() { a.OpenFolder(id) })
				renderCrumbSep(c)
			}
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
				ui.Box(c).Key("tb-col-more-backdrop").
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
		left, top, fitH, _ := placePopover(c, a.topNewMenuRect, design.AlignEnd, design.MenuWSM, 252, 340)
		ui.Overlay(c, func() {
			ui.Box(c).Key("tb-new-backdrop").
				Absolute().Top(0).Right(0).Bottom(0).Left(0).
				OnClick(func() {
					a.topNewMenuOpen = false
					a.closeNoteTemplateMenus()
				})

			design.NewPopover("tb-new-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				Render(c, func(c *ui.Context) {
					design.NewMenuItem("tbn-note").Icon("file-plus").Label("New Note").Shortcut("⌘N").OnClick(func() {
						a.topNewMenuOpen = false
						a.closeNoteTemplateMenus()
						a.CreateNoteAndOpen(folderID)
					}).Render(c)
					tplSubOpen := a.noteTplSubOpen && a.noteTplSubSource == "tb"
					tplRow := design.NewMenuItem("tbn-from-tpl").
						Icon("template").
						Label("New from template").
						Submenu(true).
						Open(tplSubOpen).
						KeepFocus().
						OnClick(func() {
							if tplSubOpen {
								a.closeNoteTemplateMenus()
							} else {
								a.noteTplSubOpen = true
								a.noteTplSubSource = "tb"
								a.noteTplSubFolderID = folderID
								a.noteTplActionID = ""
								a.noteTplActionRect = ui.Rect{}
							}
							a.st.Invalidate()
						}).
						Render(c)
					a.noteTplSubRect = tplRow.Bounds()
					design.NewMenuItem("tbn-wb").Icon("board").Label("New Canvas").OnClick(func() {
						a.topNewMenuOpen = false
						a.closeNoteTemplateMenus()
						a.CreateWhiteboardAndOpen(folderID)
					}).Render(c)
					design.NewMenuItem("tbn-col").Icon("layers").Label("New Collection").OnClick(func() {
						a.topNewMenuOpen = false
						a.closeNoteTemplateMenus()
						a.OpenCreateCollectionDialog(folderID)
					}).Render(c)
					design.MenuSeparator(c)
					if a.topNewAllowDir {
						design.NewMenuItem("tbn-folder").Icon("folder-plus").Label("New Folder").OnClick(func() {
							a.topNewMenuOpen = false
							a.closeNoteTemplateMenus()
							a.OpenCreateFolderDialog(folderID)
						}).Render(c)
					}
					design.NewMenuItem("tbn-import").Icon("upload").Label("Import").OnClick(func() {
						a.topNewMenuOpen = false
						a.closeNoteTemplateMenus()
						a.TriggerImport()
					}).Render(c)
				}).
				Absolute().
				Left(left).
				Top(top)

			if a.noteTplSubOpen && a.noteTplSubSource == "tb" {
				a.renderNoteTemplatesSubmenuPopover(c, snap, left, design.MenuWSM)
			}
		})
	}
}
