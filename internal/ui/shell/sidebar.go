package shell

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/syncfolder"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	sbRightRailW       float32 = 24
	sbCrispIcon        float32 = 14.5
	sbVirtThreshold            = 60
	sbVirtOverscan             = 8
	sbFavVirtThreshold         = 24
	sbFavVirtOverscan          = 4
	sbFolderRowH       float32 = SBRowH + 2 // 1pt top + 1pt bottom drop-target border
)

type sbFlatRowKind uint8

const (
	sbFlatFolder sbFlatRowKind = iota
	sbFlatNewFolder
	sbFlatCollection
	sbFlatDoc
)

type sbFlatRow struct {
	kind       sbFlatRowKind
	depth      int
	yOffset    float32
	height     float32
	folder     noteops.FolderInfo
	folderCnt  int
	folderOpen bool
	col        model.Database
	doc        state.DocItem
	docKey     string
}

type sbFilteredCache struct {
	ver          uint64
	hidden       bool
	filter       string
	sortMode     string
	ephNoteID    string
	ephWBID      string
	ephColID     string
	docsByFolder map[string][]state.DocItem
	colsByFolder map[string][]model.Database
	totalItems   map[string]int
}

type sidebarViewState struct {
	treeScroll          ui.ScrollState
	topSectionsH        float32
	viewportH           float32
	lastFavDocs         []state.DocItem
	folderOpenVer       uint64
	filtered            sbFilteredCache
	flatVer             uint64
	flatHidden          bool
	flatFilter          string
	flatSortMode        string
	flatEphNoteID       string
	flatEphWBID         string
	flatEphColID        string
	flatNewFolderActive bool
	flatNewFolderParent string
	flatOpenValid       bool
	flatOpenVer         uint64
	flatOpenMapLen      int
	flatOpenCount       int
	flatOpenXOR         uint64
	flatOpenSUM         uint64
	flatRows            []sbFlatRow
	flatTotalH          float32
}

// setFolderOpen updates a folder's expansion state without inserting false tombstones
// into a.folderOpen, and advances sidebarViewState.folderOpenVer when mutated.
func (a *App) setFolderOpen(id string, open bool) {
	if a == nil || id == "" {
		return
	}
	sbs := a.sidebarState()
	if open {
		if a.folderOpen == nil {
			a.folderOpen = make(map[string]bool)
		}
		if a.folderOpen[id] {
			return
		}
		a.folderOpen[id] = true
		sbs.folderOpenVer++
		return
	}
	if _, exists := a.folderOpen[id]; !exists {
		return
	}
	delete(a.folderOpen, id)
	sbs.folderOpenVer++
}

// calcUniformVirtRange computes the visible [first, last) item range (including overscan)
// and exact top/bottom spacer heights for a uniform-height vertical list with spacing gap.
func calcUniformVirtRange(count int, scrollY, viewportH, rowH, gap float32, overscan int) (first, last int, topH, bottomH float32) {
	if count <= 0 || rowH <= 0 {
		return 0, 0, 0, 0
	}
	step := rowH + gap
	if step <= 0 {
		return 0, count, 0, 0
	}
	totalH := float32(count-1)*step + rowH
	if viewportH <= 0 {
		viewportH = 600
	}
	visTop := scrollY
	visBottom := scrollY + viewportH
	if visBottom < 0 {
		return 0, 0, 0, totalH
	}
	if visTop < 0 {
		visTop = 0
	}
	if overscan < 0 {
		overscan = 0
	}
	first = int(visTop/step) - overscan
	if first < 0 {
		first = 0
	}
	last = int(visBottom/step) + 1 + overscan
	if last > count {
		last = count
	}
	if first >= count || last <= first {
		return count, count, totalH, 0
	}
	topH = float32(first) * step
	bottomH = float32(count-last) * step
	return first, last, topH, bottomH
}

var sidebarViewStates sync.Map // *App -> *sidebarViewState

func (a *App) sidebarState() *sidebarViewState {
	if v, ok := sidebarViewStates.Load(a); ok {
		return v.(*sidebarViewState)
	}
	st := &sidebarViewState{}
	actual, _ := sidebarViewStates.LoadOrStore(a, st)
	return actual.(*sidebarViewState)
}

func fnv1aString64(s string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime64
	}
	return h
}

func hashExpandedFolders(openMap map[string]bool) (count int, xorH, sumH uint64) {
	for id, open := range openMap {
		if !open {
			continue
		}
		count++
		h := fnv1aString64(id)
		xorH ^= h
		sumH += h * 11400714819323198485
	}
	return count, xorH, sumH
}

// applySidebarRowStyle styles active and hovered sidebar navigation rows as floating luminous
// pills with crisp diagonal Fresnel specular rims over the live Liquid Glass sidebar.
func applySidebarRowStyle(c *ui.Context, el ui.Element, active, hovered bool) {
	// Reserve constant 0.8pt border at rest so activating a row causes 0.0pt text shift.
	el.Border(0.8, ui.Transparent).
		Transition(design.WithMotion(c, design.TransitionCardHover()))
	if active {
		design.ApplyGlassBubblePillFor(c, el)
	} else if hovered {
		el.Background(design.ColorWashHover())
	}
}

// favoriteStarColor returns the warm amber tint used exclusively for favorited items
// across Sidebar rows, Home cards/list rows, and menus.
func favoriteStarColor() ui.Color {
	_, _, dot := design.SemanticTagColors("amber")
	return dot
}

// toggleDocFavoriteWithFeedback toggles a note/whiteboard favorite state and shows
// honest visual feedback only when persistence succeeds.
func (a *App) toggleDocFavoriteWithFeedback(kind state.DocKind, id string, currentlyFav bool) {
	want := !currentlyFav
	if kind == state.DocKindWhiteboard {
		a.ToggleWhiteboardPin(id, currentlyFav)
		if wb, ok := a.st.FindWhiteboard(id); !ok || wb.Pinned != want {
			return
		}
	} else {
		a.ToggleNotePin(id, currentlyFav)
		if n, ok := a.st.FindNote(id); !ok || n.Pinned != want {
			return
		}
	}
	if want {
		a.ToastSuccess("Added to Favorites")
	} else {
		a.ToastInfo("Removed from Favorites")
	}
}

func (a *App) renderFloatingSidebarOverlay(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
	onPostRender func(),
) {
	// When the user explicitly pins the sidebar docked, exit before creating animHost so
	// its spring resets cleanly to 0 and docked/floating sidebars never overlap simultaneously.
	if !prefs.SidebarCollapsed {
		if a.isSidebarHoverOpen() {
			a.closeFloatingSidebar(false)
		}
		return
	}

	animHost := ui.Box(c).Key("mote-sidebar-float-anim").
		Absolute().Top(0).Left(0).Width(0).Height(0).
		IgnoreInput(true)

	canFloat := !a.focusMode && !a.hasBlockingDialog()
	if !canFloat {
		if a.isSidebarHoverOpen() {
			a.closeFloatingSidebar(false)
		}
	} else {
		if a.sidebarTriggerHitReady && !a.sidebarTriggerHovered && !a.sidebarTriggerFocused {
			a.sidebarSuppressHoverUntilLeave = false
		}
		if !a.isSidebarHoverOpen() && (a.sidebarTriggerHovered || a.sidebarTriggerFocused) && !a.sidebarSuppressHoverUntilLeave {
			a.setSidebarHoverOpen(true)
		}
	}

	open := canFloat && a.isSidebarHoverOpen()
	floatTarget := float32(0)
	if open {
		floatTarget = 1
	}
	floatP := floatTarget
	if !c.Preferences().ReduceMotion && !c.Instant() {
		floatP = animHost.AnimateTo("sb-float-open", floatTarget, design.AnimPanel)
	}
	if !open && floatP <= 0.001 {
		return
	}

	const (
		floatLeft   float32 = 14
		floatTop    float32 = 11 + HeaderH + 2
		floatBottom float32 = 14
	)

	panelHovered := false
	bridgeHovered := false
	ui.Overlay(c, func() {
		// Invisible hover bridge spanning the small vertical gap strictly below the topbar
		// sidebar toggle button down to the floating card so moving straight or diagonally
		// from button to card never trips the close timer (and never steals button clicks).
		if open && a.sidebarTriggerRect.H > 0 {
			trigBottom := a.sidebarTriggerRect.Y + a.sidebarTriggerRect.H
			bridgeH := floatTop - trigBottom + 2
			if bridgeH > 0 {
				bridgeLeft := min(floatLeft, a.sidebarTriggerRect.X)
				bridgeRight := max(a.sidebarTriggerRect.X+a.sidebarTriggerRect.W+20, floatLeft+a.sidebarWidth)
				bridge := ui.Box(c).Key("mote-sidebar-hover-bridge").
					Absolute().
					Left(bridgeLeft).
					Top(trigBottom).
					Width(bridgeRight - bridgeLeft).
					Height(bridgeH)
				bridgeHovered = bridge.Hovered()
			}
		}

		wrap := ui.Box(c).Key("mote-sidebar-float-wrap").
			Absolute().
			Left(floatLeft).
			Top(floatTop).
			Bottom(floatBottom).
			Width(a.sidebarWidth)
		if !open {
			wrap.IgnoreInput(true)
		}
		a.sidebarDragging = false
		wrap.Children(func() {
			a.renderSidebar(c, snap, prefs, target, floatP, true)
			if onPostRender != nil {
				onPostRender()
			}
		})
		panelHovered = wrap.Hovered()
	})

	if open {
		keepOpen := a.sidebarTriggerHovered || a.sidebarTriggerFocused || bridgeHovered || panelHovered || a.sidebarHasActiveInteraction()
		if keepOpen {
			a.cancelSidebarHoverCloseTimer()
		} else {
			a.scheduleSidebarHoverClose()
		}
	}
}

func (a *App) renderSidebar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
	openProgress float32,
	floating bool,
) {
	prevFloating := a.sidebarRenderingFloating
	a.sidebarRenderingFloating = floating
	defer func() { a.sidebarRenderingFloating = prevFloating }()

	sbKey := "mote-sidebar"
	if floating {
		sbKey = "mote-sidebar-float"
	}
	sb := ui.Column(c).Key(sbKey).
		Width(a.sidebarWidth).
		Shrink(0).
		FillHeight()
	if !a.sidebarResizing {
		sb.Transition(design.WithMotion(c, design.TransitionCardHover()))
	}
	if floating {
		if math.Abs(float64(openProgress-1)) > 0.0005 {
			op := max(float32(0), min(float32(1), openProgress*1.55))
			sb.Translate(-20*(1-openProgress), 0).Opacity(op)
		}
	} else {
		clamped := max(float32(0), min(float32(1), openProgress))
		if clamped < 1 {
			sb.Translate(-20*(1-clamped), 0).Opacity(min(1, clamped*1.55))
		}
	}

	if floating {
		sb.Padding(12, 0, 0, 0).Clip()
		design.ApplyLiquidGlass(c, sb, design.GlassSidebarFloat, design.SurfaceRadiusDrawer)
	} else {
		// Freestanding floating 24pt Tahoe Liquid Glass sidebar lens hovering above the continuous stage.
		sb.Clip()
		design.ApplyLiquidGlass(c, sb, design.GlassSidebarDocked, design.SurfaceRadiusDrawer)
	}

	leftInset := trafficLightsInset(c)
	if leftInset > 10 {
		leftInset -= 10
	}
	if leftInset < 12 {
		leftInset = 12
	}
	metrics := a.layoutMetrics()

	sb.Children(func() {
		// 1. Top 54pt (HeaderH) header row when docked (clear of macOS traffic lights); omitted on
		// the below-topbar floating card because traffic lights and the toggle button stay visible above.
		if !floating {
			sbHdr := ui.Row(c).Key("sb-header").
				FillWidth().
				Height(HeaderH).
				Padding(0, 12, 0, leftInset).
				AlignItems(ui.Center).
				Shrink(0)
			metrics.sbHeaderRect = sbHdr.Bounds()
			sbHdr.Children(func() {
				ui.Box(c).Key("sb-drag-gap").Grow(1).FillHeight().DragWindow()

				collapseBtn := design.GhostButton("sb-toggle").
					Width(28).
					Height(28).
					Radius(design.RadiusPill).
					Icon("sidebar").
					OnWash().
					OnClick(func() { a.ToggleSidebar() }).
					Render(c).
					Label("Collapse sidebar")
				design.TooltipBelow(c, collapseBtn, "Collapse sidebar ("+design.FormatShortcut("⌘\\")+")")
			})
		}

		hs := a.homeState()
		_, hasCustomHome := a.validHomeNote(snap, prefs)
		isRootBrowse := a.route != RouteSettings && a.route != RouteHidden && (target.Kind == state.NavHome || target.Kind == state.NavWhiteboards)
		showingPinnedHome := hasCustomHome && isRootBrowse && !hs.showAllBrowse
		showingWorkspaceAll := isRootBrowse && hs.tab == homeTabAll && (!hasCustomHome || hs.showAllBrowse)
		showingFavorites := isRootBrowse && hs.tab == homeTabFavorites && (!hasCustomHome || hs.showAllBrowse)

		// 2. Primary navigation rows: Search… (⌘K), optional custom Home page (only when pinned), and single-row # Tags.
		ui.Column(c).Key("sb-nav-wrap").FillWidth().Padding(0, SBX).Gap(SBRowGap).Shrink(0).Children(func() {
			a.renderSidebarSearchRow(c)
			design.Disclosure(c, "sb-home-slot", hasCustomHome, func() {
				a.renderSidebarHomeRow(c, showingPinnedHome)
			})
			tagsActive := a.route != RouteSettings && a.route != RouteHidden && (target.Kind == state.NavTags || target.Kind == state.NavTag)
			a.renderSidebarTagsNavRow(c, snap, tagsActive)
			graphActive := a.route == RouteGraph
			a.renderSidebarGraphNavRow(c, graphActive)
		})

		// 3. Scrollable Favorites (shown only when >= 1 favorited item exists) + unified Workspace tree.
		sbs := a.sidebarState()
		sc := ui.Scroll(c).Key("sb-tree-scroll").TrackScroll(&sbs.treeScroll).Grow(1).Shrink(1).MinHeight(0).FillWidth()
		if vh := sc.Bounds().H; vh > 0 {
			sbs.viewportH = vh
		} else if _, winH := c.Size(); winH > 0 {
			sbs.viewportH = max(240, winH-HeaderH-140)
		} else {
			sbs.viewportH = 600
		}
		design.ApplyScrollbar(sc, 0)
		sc.Children(func() {
			ui.Column(c).Key("sb-tree-list").
				FillWidth().
				Padding(2, SBX, 10, SBX).
				Gap(SBRowGap).
				Children(func() {
					idx := a.workspaceIdx(snap)
					topSec := ui.Column(c).Key("sb-tree-top-sections").FillWidth().Gap(0)
					if th := topSec.Bounds().H; th > 0 {
						sbs.topSectionsH = th
					} else {
						est := float32(40)
						if len(idx.favDocs) > 0 {
							est += 38 + float32(len(idx.favDocs))*(SBRowH+SBRowGap)
						}
						sbs.topSectionsH = est
					}
					topSec.Children(func() {
						a.renderSidebarFavoritesSection(c, idx.favDocs, target, showingFavorites)
						a.renderSidebarDocsHeader(c, prefs, showingWorkspaceAll)
					})
					a.renderSidebarTree(c, snap, idx, sbs, target)
				})
		})

		// 3b. Optional Apple Photos-style stealth "Hidden" utility row (0pt footprint when disabled in Settings).
		// Shares the single bottom utility divider with Settings/Trash (no double-line sandwich).
		if snap.DesktopSettings.ShowHiddenInSidebar {
			ui.Column(c).Key("sb-hidden-utility-wrap").
				FillWidth().
				Padding(6, SBX, 0, SBX).
				BorderWidth(0.5, 0, 0, 0).
				BorderColor(design.ColorSurfaceRim()).
				Shrink(0).
				Children(func() {
					hiddenActive := a.route == RouteHidden
					iconName := "eye-off"
					row := ui.ButtonBase(c.Key("sb-nav-hidden")).
						Label("Hidden").
						FillWidth().
						Height(SBRowH).
						Padding(0, 8, 0, 6).
						Radius(SBRowR).
						Row().
						Gap(9).
						Justify(ui.Start).
						AlignItems(ui.Center).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() { a.OpenHidden() })
					applySidebarRowStyle(c, row, hiddenActive, row.Hovered())
					fg := theme.SidebarText()
					iconCol := theme.IconMuted()
					weight := 400
					if hiddenActive {
						fg = theme.SidebarTextOn()
						iconCol = theme.IconColor()
						weight = 500
					}
					row.Children(func() {
						ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
							design.Icon(c, iconName, sbCrispIcon, iconCol)
						})
						ui.Text(c, "Hidden").
							SingleLine().
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(theme.UIFont()).
							FontWeight(weight).
							FixedLineHeight(20).
							TextColor(fg)
						// Never display an item count badge while locked (anti-peeking guarantee).
					})
				})
		}

		// 4. Bottom-pinned single "Settings" footer row (46pt height matching approved prototype).
		sbFooter := ui.Row(c).Key("sb-footer").
			FillWidth().
			Height(46).
			Padding(0, SBX).
			AlignItems(ui.Center).
			Shrink(0)
		if !snap.DesktopSettings.ShowHiddenInSidebar {
			sbFooter.BorderWidth(0.5, 0, 0, 0).
				BorderColor(design.ColorSurfaceRim())
		}
		metrics.sbFooterRect = sbFooter.Bounds()
		sbFooter.Children(func() {
			a.renderSidebarFooterRow(c, snap)
		})
	})
}

// renderSidebarSearchRow renders a calm Search… ⌘K trigger at the top of the sidebar
// so fast jump-to-anything is always one click away even on document views.
func (a *App) renderSidebarSearchRow(c *ui.Context) {
	useGlass := design.UseLiquidGlass(c)
	searchBg := theme.RGBF(255, 255, 255, 0.44)
	if !useGlass {
		searchBg = theme.Hex(0xffffff)
		if theme.Dark() {
			searchBg = theme.Hex(0x232f47)
		}
	} else if theme.Dark() {
		searchBg = theme.RGBF(255, 255, 255, 0.10)
	}
	row := ui.ButtonBase(c.Key("sb-search-trigger")).
		Label("Quick search").
		FillWidth().
		Height(33).
		Padding(0, 11, 0, 11).
		Margin(0, 0, 6, 0).
		Radius(design.RadiusPill).
		Row().
		Gap(7).
		AlignItems(ui.Center).
		Background(searchBg).
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() { a.OpenCommandSearch() })
	if useGlass {
		design.ApplyGlassSpecularRim(row, 0.75, false)
	} else {
		row.Border(0.8, design.ColorBorder())
	}
	row.Transition(design.WithMotion(c, design.TransitionColors()))
	if row.Hovered() {
		if useGlass {
			row.Background(design.ColorSidebarActivePill())
		} else {
			row.Background(design.ColorSearchPillFallbackHover())
		}
	}
	searchKey := design.FormatShortcut("⌘K")
	mutedFg := design.ColorMutedForeground()
	row.Children(func() {
		design.Icon(c, "search", 13.5, mutedFg)
		ui.Text(c, "Search…").
			SingleLine().
			Grow(1).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(theme.UIFont() - 0.5).
			TextColor(mutedFg)
		ui.Text(c, searchKey).
			SingleLine().
			Shrink(0).
			Font(theme.UIFamily()).
			FontSize(10.5).
			FontWeight(500).
			TextColor(mutedFg)
	})
	// Attach tooltip below the search bar so macOS window traffic lights above never occlude it.
	design.TooltipBelow(c, row, "Quick search ("+searchKey+")")
}

func activeTagInfos(snap state.WorkspaceSnapshot) []noteops.TagInfo {
	out := make([]noteops.TagInfo, 0, len(snap.Tags))
	for _, ti := range snap.Tags {
		if strings.TrimSpace(ti.Label) == "" || ti.Count <= 0 {
			continue
		}
		out = append(out, ti)
	}
	return out
}

// renderSidebarTagsNavRow renders the calm single-row "# Tags" entry (Option A)
// with a muted total tag count badge so large tag lists never crowd Workspace.
func (a *App) renderSidebarTagsNavRow(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	active bool,
) {
	tagCount := a.workspaceIdx(snap).activeTagCount
	row := ui.ButtonBase(c.Key("sb-nav-tags")).
		Label("Tags").
		FillWidth().
		Height(SBRowH).
		Padding(0, 8, 0, 6).
		Radius(SBRowR).
		Row().
		Gap(9).
		Justify(ui.Start).
		AlignItems(ui.Center).
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() { a.OpenTags() })

	applySidebarRowStyle(c, row, active, row.Hovered())

	fg := theme.SidebarText()
	weight := 400
	iconCol := theme.IconMuted()
	if active {
		fg = theme.SidebarTextOn()
		weight = 500
		iconCol = theme.IconColor()
	}

	row.Children(func() {
		ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
			design.Icon(c, "hash", sbCrispIcon, iconCol)
		})
		ui.Text(c, "Tags").
			SingleLine().
			Grow(1).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(theme.UIFont()).
			FontWeight(weight).
			FixedLineHeight(20).
			TextColor(fg)
		if tagCount > 0 {
			ui.Text(c, fmt.Sprintf("%d", tagCount)).
				SingleLine().
				Shrink(0).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())
		}
	})
}

func (a *App) renderSidebarGraphNavRow(c *ui.Context, active bool) {
	row := ui.ButtonBase(c.Key("sb-nav-graph")).
		Label("Graph").
		FillWidth().
		Height(SBRowH).
		Padding(0, 8, 0, 6).
		Radius(SBRowR).
		Row().
		Gap(9).
		Justify(ui.Start).
		AlignItems(ui.Center).
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() { a.OpenGraphView("") })

	applySidebarRowStyle(c, row, active, row.Hovered())

	fg := theme.SidebarText()
	weight := 400
	iconCol := theme.IconMuted()
	if active {
		fg = theme.SidebarTextOn()
		weight = 500
		iconCol = theme.IconColor()
	}

	row.Children(func() {
		ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
			design.Icon(c, "share", sbCrispIcon, iconCol)
		})
		ui.Text(c, "Graph").
			SingleLine().
			Grow(1).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(theme.UIFont()).
			FontWeight(weight).
			FixedLineHeight(20).
			TextColor(fg)
	})
}

// renderSidebarFavoritesSection renders a dedicated Favorites section above Workspace
// strictly when at least 1 note or canvas is favorited (0pt footprint when empty).
func (a *App) renderSidebarFavoritesSection(
	c *ui.Context,
	pinnedDocs []state.DocItem,
	target state.NavTarget,
	favActive bool,
) {
	sbs := a.sidebarState()
	favSlot := ui.Box(c).Key("sb-favorites-slot").FillWidth().Shrink(0)
	if len(pinnedDocs) > 0 {
		// pinnedDocs (idx.favDocs) is already pre-filtered and sorted by SortModeUpdated once per snapshot.
		sbs.lastFavDocs = pinnedDocs
	}
	rendered := false
	favSlot.Children(func() {
		design.Disclosure(c, "sb-favorites-section", len(pinnedDocs) > 0, func() {
			rendered = true
			favDocs := sbs.lastFavDocs
			ui.Column(c).FillWidth().Padding(10, 0, 0, 0).Gap(SBRowGap).Children(func() {
				hdr := ui.ButtonBase(c.Key("sb-favorites-header")).
					Label("Favorites").
					Tooltip("View Favorites").
					FillWidth().
					Height(26).
					Padding(0, 8, 0, 8).
					Radius(SBRowR).
					Row().
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() { a.OpenHomeFavorites() })
				applySidebarRowStyle(c, hdr, favActive, hdr.Hovered())
				hdrFg := theme.SidebarSection()
				hdrWeight := 500
				if favActive {
					hdrFg = theme.SidebarTextOn()
					hdrWeight = 600
				}
				hdr.Children(func() {
					ui.Text(c, "Favorites").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(hdrWeight).
						TextColor(hdrFg)
				})

				renderFavRow := func(d state.DocItem) {
					isCurrentDoc := (d.Kind == state.DocKindNote && a.route == RouteNote && target.ID == d.ID) ||
						(d.Kind == state.DocKindWhiteboard && a.route == RouteWhiteboard && target.ID == d.ID)
					title := d.DisplayTitle()
					targetKind := rowMenuNote
					if d.Kind == state.DocKindWhiteboard {
						targetKind = rowMenuWhiteboard
					}
					hasFolder := d.FolderID != nil && strings.TrimSpace(*d.FolderID) != ""
					favKey := "sb-fav-" + string(d.Kind) + "-" + d.ID

					row := ui.Row(c).Key(favKey).
						Role(ui.RoleListItem).
						Label(title).
						FillWidth().
						Height(SBRowH).
						Shrink(0).
						Padding(0, 4, 0, 8).
						Gap(6).
						Radius(SBRowR).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer)
					// Primary active pill & CurrentPage live in the Workspace tree so opening a
					// favorited document never renders dual simultaneous active pills.
					hovered := row.Hovered()
					menuOpen := a.rowMenuKind == targetKind && a.rowMenuID == d.ID
					applySidebarRowStyle(c, row, false, hovered || menuOpen)

					fg := theme.SidebarText()
					iconCol := theme.IconMuted()
					weight := 400
					if isCurrentDoc {
						fg = theme.SidebarTextOn()
						iconCol = theme.IconColor()
						weight = 500
					}
					var childAction bool
					row.Children(func() {
						ui.Row(c).Size(16, 16).Center().Shrink(0).Children(func() {
							design.Icon(c, docKindIconName(d.Kind), 13.5, iconCol)
						})
						ui.Text(c, title).
							SingleLine().
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(theme.UIFont() - 0.5).
							FontWeight(weight).
							FixedLineHeight(19).
							TextColor(fg)
						// Reserved 20pt hover "…" slot + 20pt clickable star for 0pt jitter.
						ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
							ui.Row(c).Size(20, 20).Center().Shrink(0).Children(func() {
								if hovered || menuOpen {
									var moreBtn ui.Element
									moreBtn = design.GhostButton(favKey + ":more").
										Size(design.ButtonXs).
										Width(20).
										Height(20).
										OnWash().
										Icon("ellipsis").
										Tooltip("More options").
										Selected(menuOpen).
										OnClick(func() {
											childAction = true
											a.openSidebarRowMenu(targetKind, d.ID, title, true, hasFolder, moreBtn.Bounds())
										}).
										Render(c).
										Label("Document actions")
								}
							})
							unstarBtn := ui.ButtonBase(c.Key(favKey+":unstar")).
								Label("Remove "+title+" from Favorites").
								Tooltip("Remove from Favorites").
								Size(20, 20).
								Radius(4).
								Center().
								Shrink(0).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									childAction = true
									a.toggleDocFavoriteWithFeedback(d.Kind, d.ID, true)
								})
							if unstarBtn.Hovered() {
								unstarBtn.Background(design.ColorWashHover())
							}
							unstarBtn.Children(func() {
								design.Icon(c, "star-filled", 11, favoriteStarColor())
							})
						})
					})
					if row.RightClicked() {
						a.openSidebarRowMenu(targetKind, d.ID, title, true, hasFolder, row.Bounds())
					} else if !childAction && row.Clicked() {
						if isSplitModifierClick(c, row) {
							if d.Kind == state.DocKindWhiteboard {
								a.OpenSplitWhiteboard(d.ID)
							} else {
								a.OpenSplitNote(d.ID)
							}
						} else if d.Kind == state.DocKindWhiteboard {
							a.OpenWhiteboard(d.ID)
						} else {
							a.OpenNote(d.ID)
						}
					}
				}

				if len(favDocs) > sbFavVirtThreshold {
					// Offset of the first favorite row relative to sb-tree-scroll content origin:
					// tree-list top pad (2) + favorites column top pad (10) + header height (26) + gap.
					favListTopY := float32(2+10+26) + SBRowGap
					firstIdx, lastIdx, topH, bottomH := calcUniformVirtRange(
						len(favDocs),
						sbs.treeScroll.Y-favListTopY,
						sbs.viewportH,
						SBRowH,
						SBRowGap,
						sbFavVirtOverscan,
					)
					ui.Column(c).Key("sb-fav-virt-col").FillWidth().Gap(0).Children(func() {
						if firstIdx >= lastIdx {
							if totalH := topH + bottomH; totalH > 0 {
								ui.Box(c).Key("sb-fav-virt-top").FillWidth().Height(totalH).Shrink(0)
							}
							return
						}
						if topH > 0 {
							ui.Box(c).Key("sb-fav-virt-top").FillWidth().Height(topH).Shrink(0)
						}
						ui.Column(c).Key("sb-fav-virt-items").FillWidth().Gap(SBRowGap).Children(func() {
							for i := firstIdx; i < lastIdx; i++ {
								renderFavRow(favDocs[i])
							}
						})
						if bottomH > 0 {
							ui.Box(c).Key("sb-fav-virt-bot").FillWidth().Height(bottomH).Shrink(0)
						}
					})
				} else {
					for _, doc := range favDocs {
						renderFavRow(doc)
					}
				}
			})
		})
	})
	if len(pinnedDocs) == 0 && !rendered {
		sbs.lastFavDocs = nil
	}
}

func (a *App) renderSidebarFooterRow(c *ui.Context, snap state.WorkspaceSnapshot) {
	settingsActive := a.route == RouteSettings && normalizeSettingsSectionKey(a.SettingsSection()) != settingsSecTrash
	trashActive := a.route == RouteSettings && normalizeSettingsSectionKey(a.SettingsSection()) == settingsSecTrash
	syncSt := a.SyncStatus()
	hasSyncErr := syncSt.Enabled && syncSt.State == syncfolder.StateError
	hasSyncLocked := syncSt.Enabled && (syncSt.State == syncfolder.StateLocked || syncSt.Locked)
	hasPendingRecKey := strings.TrimSpace(syncSt.PendingRecoveryKey) != ""
	updateBadge := a.sidebarUpdateBadge()

	deletedCount := len(snap.DeletedNotes) + len(snap.DeletedWhiteboards) + len(snap.DeletedFolders) + len(snap.DeletedDatabases)
	trashTip := "Trash"
	if deletedCount > 0 {
		trashTip = fmt.Sprintf("Trash (%d)", deletedCount)
	}

	ui.Row(c).Key("sb-footer-row").
		FillWidth().
		Gap(4).
		AlignItems(ui.Center).
		Children(func() {
			btn := ui.ButtonBase(c.Key("sb-settings-btn")).
				Label("Settings").
				Grow(1).
				Shrink(1).
				MinWidth(0).
				Height(SBRowH).
				Padding(0, 6, 0, 6).
				Radius(SBRowR).
				Row().
				Gap(9).
				Justify(ui.Start).
				AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					if hasSyncErr || hasSyncLocked || hasPendingRecKey {
						a.OpenSettingsSection("sync_data")
						return
					}
					if updateBadge != "" {
						a.pendingSettingsSection = "sync"
						a.OpenSettingsSection("sync_data")
						return
					}
					a.OpenSettings()
				})

			applySidebarRowStyle(c, btn, settingsActive, btn.Hovered())

			fg := theme.SidebarText()
			if settingsActive {
				fg = theme.SidebarTextOn()
			}

			btn.Children(func() {
				ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
					design.Icon(c, "settings", sbCrispIcon, theme.IconColor())
				})
				ui.Text(c, "Settings").
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(theme.UIFont()).
					FixedLineHeight(20).
					TextColor(fg)
				if hasSyncErr {
					errBg := design.ColorDestructiveSoft()
					errFg := design.ColorDestructive()
					ui.Row(c).Key("sb-sync-error-badge").
						Shrink(0).
						Padding(1, 5).
						Radius(design.RadiusPill).
						Background(errBg).
						Gap(3).
						AlignItems(ui.Center).
						Tooltip(syncSt.LastError).
						Children(func() {
							design.Icon(c, "triangle-alert", 10.5, errFg)
							ui.Text(c, "Sync").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(errFg)
						})
				} else if hasSyncLocked {
					lockBg, lockFg, _ := syncLockedColors()
					ui.Row(c).Key("sb-sync-locked-badge").
						Shrink(0).
						Padding(1, 5).
						Radius(design.RadiusPill).
						Background(lockBg).
						Gap(3).
						AlignItems(ui.Center).
						Tooltip("Encrypted sync folder is locked — click to unlock in Settings").
						Children(func() {
							design.Icon(c, "lock", 10.5, lockFg)
							ui.Text(c, "Locked").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(lockFg)
						})
				} else if hasPendingRecKey {
					keyBg, keyFg, _ := syncLockedColors()
					ui.Row(c).Key("sb-sync-recovery-badge").
						Shrink(0).
						Padding(1, 5).
						Radius(design.RadiusPill).
						Background(keyBg).
						Gap(3).
						AlignItems(ui.Center).
						Tooltip("Save your sync recovery key").
						Children(func() {
							design.Icon(c, "triangle-alert", 10.5, keyFg)
							ui.Text(c, "Key").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(keyFg)
						})
				} else if badge := updateBadge; badge != "" {
					updTip := "Update available: " + badge
					updDisp := badge
					if badge == "Restart" {
						updTip = "Restart Mote to finish updating"
					} else if a.sidebarWidth >= 252 {
						updDisp = "Update " + badge
					}
					ui.Row(c).Key("sb-settings-update-badge").
						Shrink(0).
						Padding(1, 6).
						Radius(design.RadiusPill).
						Background(design.ColorBrandAccentSoft()).
						Tooltip(updTip).
						Center().
						Children(func() {
							ui.Text(c, updDisp).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(design.ColorBrandAccent())
						})
				}
			})

			vaultName := a.CurrentVaultDisplayName()
			activeDir := a.ActiveOrProposedDataDir()
			isCustomVault := !a.IsWorkspaceDeferred() && strings.TrimSpace(activeDir) != "" && !config.SameDataDirPath(activeDir, config.DefaultDataDir())
			vaultOpen := a.IsVaultSwitcherOpen()
			vaultBtn := ui.ButtonBase(c.Key("sb-vault-btn")).
				Label("Switch vault").
				Tooltip("Switch vault (" + vaultName + ")").
				Height(SBRowH).
				MinWidth(28).
				Radius(SBRowR).
				Row().
				Gap(4).
				Center().
				Shrink(0).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() { a.OpenVaultSwitcher() })
			if isCustomVault {
				vaultBtn.Padding(0, 6).MaxWidth(84)
			} else {
				vaultBtn.Width(28)
			}
			applySidebarRowStyle(c, vaultBtn, vaultOpen, vaultBtn.Hovered())
			vaultIconCol := theme.IconColor()
			vaultTxtCol := theme.SidebarText()
			if vaultOpen {
				vaultIconCol = theme.SidebarTextOn()
				vaultTxtCol = theme.SidebarTextOn()
			}
			vaultBtn.Children(func() {
				design.Icon(c, "folder-open", sbCrispIcon, vaultIconCol)
				if isCustomVault {
					ui.Text(c, truncateRunes(vaultName, 10)).
						SingleLine().
						Shrink(1).
						MinWidth(0).
						Font(theme.UIFamily()).
						FontSize(11).
						FontWeight(500).
						TextColor(vaultTxtCol)
				}
			})

			trashBtn := ui.ButtonBase(c.Key("sb-trash-btn")).
				Label("Trash").
				Tooltip(trashTip).
				Height(SBRowH).
				MinWidth(28).
				Radius(SBRowR).
				Row().
				Gap(3).
				Center().
				Shrink(0).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() { a.OpenSettingsSection(settingsSecTrash) })
			if deletedCount > 0 {
				trashBtn.Padding(0, 6)
			} else {
				trashBtn.Width(28)
			}

			applySidebarRowStyle(c, trashBtn, trashActive, trashBtn.Hovered())
			trashIconCol := theme.IconColor()
			trashCntCol := theme.SidebarSection()
			if trashActive {
				trashIconCol = theme.SidebarTextOn()
				trashCntCol = theme.SidebarTextOn()
			}
			trashBtn.Children(func() {
				design.Icon(c, "bin", sbCrispIcon, trashIconCol)
				if deletedCount > 0 {
					cntStr := fmt.Sprintf("%d", deletedCount)
					if deletedCount > 99 {
						cntStr = "99+"
					}
					ui.Text(c, cntStr).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(10.5).
						FontWeight(500).
						TextColor(trashCntCol)
				}
			})
		})
}

func (a *App) beginSidebarResize(frameResizerX, localX float32) {
	a.sidebarResizing = true
	a.sidebarResizeStartX = frameResizerX + localX
	a.sidebarResizeStartW = a.sidebarWidth
}

func (a *App) updateSidebarResize(frameResizerX, localX, winW float32) {
	if !a.sidebarResizing {
		return
	}
	delta := (frameResizerX + localX) - a.sidebarResizeStartX
	next := clampSidebarWidthForWindow(float32(math.Round(float64(a.sidebarResizeStartW+delta))), winW)
	if next != a.sidebarWidth {
		a.sidebarWidth = next
	}
}

func (a *App) endSidebarResize(winW float32) bool {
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

func (a *App) renderSidebarResizer(c *ui.Context) {
	winW, _ := c.Size()
	resizerLeft := a.sidebarWidth + 3
	frameResizerX := resizerLeft
	handle := ui.Box(c).Key("sb-resizer").
		Absolute().
		Top(10).
		Bottom(10).
		Left(resizerLeft).
		Width(14).
		ZIndex(6).
		Cursor(ui.CursorResizeEW).
		HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown:
				if ev.Button != 0 {
					return false
				}
				a.beginSidebarResize(frameResizerX, ev.X)
				return true
			case ui.InputPointerMove:
				if !a.sidebarResizing {
					return false
				}
				a.updateSidebarResize(frameResizerX, ev.X, winW)
				return true
			case ui.InputPointerUp:
				return a.endSidebarResize(winW)
			}
			return false
		})

	lit := handle.Hovered() || a.sidebarResizing
	handle.Children(func() {
		bar := ui.Box(c).
			Absolute().
			Top(design.SurfaceRadiusDrawer).
			Bottom(design.SurfaceRadiusDrawer).
			Left(6).
			Width(2).
			Radius(1)
		if lit {
			bar.Background(design.ColorBrandAccent())
		}
	})
}

// bindFolderDropTarget registers drag-over and drop handlers for all workspace item payload types
// on a single element and reports whether an accepted payload is currently hovering over it.
func (a *App) bindFolderDropTarget(el ui.Element, targetFolderID *string, allowFolder func(string) bool) bool {
	dst := func() *string {
		if targetFolderID == nil {
			return nil
		}
		cp := *targetFolderID
		return &cp
	}
	over := false
	if p, ok := ui.DragOver[state.DragFolderPayload](el); ok && p.FolderID != "" && (allowFolder == nil || allowFolder(p.FolderID)) {
		over = true
	}
	if p, ok := ui.Drop[state.DragFolderPayload](el); ok && p.FolderID != "" && (allowFolder == nil || allowFolder(p.FolderID)) {
		a.MoveFolderToParent(p.FolderID, dst())
	}
	if p, ok := ui.DragOver[state.DragNotePayload](el); ok && p.NoteID != "" {
		over = true
	}
	if p, ok := ui.Drop[state.DragNotePayload](el); ok && p.NoteID != "" {
		a.MoveNoteToFolder(p.NoteID, dst())
	}
	if p, ok := ui.DragOver[state.DragWhiteboardPayload](el); ok && p.WhiteboardID != "" {
		over = true
	}
	if p, ok := ui.Drop[state.DragWhiteboardPayload](el); ok && p.WhiteboardID != "" {
		a.MoveWhiteboardToFolder(p.WhiteboardID, dst())
	}
	if p, ok := ui.DragOver[state.DragCollectionPayload](el); ok && p.DatabaseID != "" {
		over = true
	}
	if p, ok := ui.Drop[state.DragCollectionPayload](el); ok && p.DatabaseID != "" {
		a.MoveCollectionToFolder(p.DatabaseID, dst())
	}
	return over
}

func (a *App) wrapSidebarRootDropTarget(c *ui.Context, prefix string, child func()) {
	drop := ui.Box(c.Key(prefix + "-drop")).FillWidth().Radius(SBRowR)
	if a.bindFolderDropTarget(drop, nil, nil) {
		drop.Background(theme.SidebarDrop()).Border(1, theme.SidebarFieldEdge())
	} else {
		drop.Border(1, ui.Color{})
	}
	drop.Children(child)
}

func (a *App) renderSidebarHomeRow(c *ui.Context, active bool) {
	a.wrapSidebarRootDropTarget(c, "sb-root-home", func() {
		row := ui.ButtonBase(c.Key("sb-nav-home")).
			Label("Home").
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

		applySidebarRowStyle(c, row, active, row.Hovered())

		fg := theme.SidebarText()
		weight := 400
		if active {
			fg = theme.SidebarTextOn()
			weight = 500
		}

		row.Children(func() {
			ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
				design.Icon(c, "home", sbCrispIcon, theme.IconColor())
			})
			ui.Text(c, "Home").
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

func (a *App) sidebarFilterLabel(filter string) string {
	switch filter {
	case "note":
		return "Notes only"
	case "whiteboard":
		return "Canvases only"
	case "collection":
		return "Collections only"
	case "favorites":
		return "Favorites only"
	default:
		return "All items"
	}
}

func (a *App) renderSidebarDocsHeader(c *ui.Context, _ state.UIPrefs, active bool) {
	filterActive := a.sbTreeFilter != ""
	hasExpanded := a.HasAnyExpandedFolder()
	ui.Column(c).FillWidth().Gap(0).Children(func() {
		a.wrapSidebarRootDropTarget(c, "sb-root-docs", func() {
			hdr := ui.Row(c).Key("sb-docs-header").
				FillWidth().
				Margin(10, 0, 2, 0).
				Height(28).
				Padding(0, 4, 0, 8).
				Radius(SBRowR).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Cursor(ui.CursorPointer)
			a.layoutMetrics().sbDocsHdrRect = hdr.Bounds()
			hovered := hdr.Hovered()
			applySidebarRowStyle(c, hdr, active, hovered)

			// Collapse-all & Filter stay softly discoverable at rest and crisp on hover; lift resting
			// contrast when Workspace is active so controls remain clearly legible over the glass bubble pill.
			restSecondary := float32(0.32)
			restAdd := float32(0.6)
			if active {
				restSecondary = 0.65
				restAdd = 0.80
			}
			collapseOpacity := restSecondary
			if hovered {
				collapseOpacity = 1
			}
			filterOpacity := restSecondary
			if hovered || a.sbFilterMenuOpen || filterActive {
				filterOpacity = 1
			}
			addOpacity := restAdd
			if hovered || a.sbAddMenuOpen {
				addOpacity = 1
			}

			hdrFg := theme.SidebarSection()
			hdrWeight := 500
			if active {
				hdrFg = theme.SidebarTextOn()
				hdrWeight = 600
			}

			var actionClicked bool
			hdr.Children(func() {
				wsBtn := ui.ButtonBase(c.Key("sb-nav-workspace")).
					Label("Workspace").
					Tooltip("View Workspace root").
					Grow(1).
					MinWidth(0).
					FillHeight().
					Row().
					Justify(ui.Start).
					AlignItems(ui.Center).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						actionClicked = true
						a.OpenWorkspaceRoot()
					})
				wsBtn.Children(func() {
					ui.Text(c, "Workspace").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(hdrWeight).
						TextColor(hdrFg)
				})

				ui.Row(c).Key("sb-docs-actions").
					Gap(2).
					AlignItems(ui.Center).
					Shrink(0).
					Children(func() {
						if hasExpanded {
							ui.Box(c).Key("sb-collapse-all-wrap").
								Size(sbRightRailW, sbRightRailW).
								Center().
								Opacity(collapseOpacity).
								Children(func() {
									design.GhostButton("sb-collapse-all-btn").
										Size(design.ButtonXs).
										Width(sbRightRailW).
										Height(sbRightRailW).
										OnWash().
										Icon("list-collapse").
										Tooltip("Collapse all folders").
										OnClick(func() {
											actionClicked = true
											a.CollapseAllFolders()
										}).
										Render(c).
										Label("Collapse all folders")
								})
						}

						ui.Box(c).Key("sb-filter-wrap").
							Size(sbRightRailW, sbRightRailW).
							Center().
							Opacity(filterOpacity).
							Children(func() {
								var filterBtn ui.Element
								filterBtn = design.GhostButton("sb-filter-btn").
									Size(design.ButtonXs).
									Width(sbRightRailW).
									Height(sbRightRailW).
									OnWash().
									Icon("list-filter").
									Selected(a.sbFilterMenuOpen || filterActive).
									Tooltip("Filter sidebar").
									OnClick(func() {
										actionClicked = true
										wasOpen := a.sbFilterMenuOpen
										a.closeAllMenus()
										if !wasOpen {
											a.sbFilterMenuRect = filterBtn.Bounds()
											a.sbFilterMenuOpen = true
										}
									}).
									Render(c).
									Label("Filter sidebar")
							})

						ui.Box(c).Key("sb-add-wrap").
							Size(sbRightRailW, sbRightRailW).
							Center().
							Opacity(addOpacity).
							Children(func() {
								var addBtn ui.Element
								addBtn = design.GhostButton("sb-add-btn").
									Size(design.ButtonXs).
									Width(sbRightRailW).
									Height(sbRightRailW).
									OnWash().
									Icon("plus").
									Selected(a.sbAddMenuOpen).
									Tooltip("New in workspace root").
									OnClick(func() {
										actionClicked = true
										wasOpen := a.sbAddMenuOpen
										a.closeAllMenus()
										if !wasOpen {
											a.sbAddMenuRect = addBtn.Bounds()
											a.sbAddMenuOpen = true
										}
									}).
									Render(c).
									Label("New")
							})
					})
			})
			if !actionClicked && hdr.Clicked() {
				a.OpenWorkspaceRoot()
			}
		})

		// Active filter pill with one-click clear button (latches label while closing smoothly).
		fltSlot := ui.Box(c).Key("sb-filter-pill-slot").FillWidth().Shrink(0)
		lastFltLabel := ui.Local(fltSlot, "label", func() string { return "" })
		if filterActive {
			*lastFltLabel = a.sidebarFilterLabel(a.sbTreeFilter)
		}
		fltSlot.Children(func() {
			design.Disclosure(c, "sb-filter-pill", filterActive, func() {
				ui.Row(c).FillWidth().Padding(4, 0, 0, 0).Children(func() {
					ui.Row(c).
						FillWidth().
						Height(24).
						Padding(0, 6, 0, 10).
						Radius(design.RadiusPill).
						Background(design.ColorBrandAccentSoft()).
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						Children(func() {
							ui.Text(c, *lastFltLabel).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(11).
								FontWeight(500).
								TextColor(design.ColorBrandAccent())
							clearBtn := ui.ButtonBase(c.Key("sb-filter-clear")).
								Label("Clear filter").
								Tooltip("Clear filter").
								Size(18, 18).
								Radius(design.RadiusPill).
								Center().
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() { a.sbTreeFilter = "" })
							clearBtn.Children(func() {
								design.Icon(c, "x", 11, design.ColorBrandAccent())
							})
						})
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
	case "collection":
		return nil
	case "favorites":
		return state.FilterUnifiedDocs(docs, state.DocFilterOptions{FavoritesOnly: true})
	default:
		return docs
	}
}

func countCollectionRows(snap state.WorkspaceSnapshot, dbID string) int {
	n := 0
	for _, note := range snap.Notes {
		if note.DatabaseID != nil && *note.DatabaseID == dbID {
			n++
		}
	}
	return n
}

func isEphemeralDocHidden(d state.DocItem, ephNoteID, ephWBID string) bool {
	if d.Kind == state.DocKindNote && ephNoteID != "" && d.ID == ephNoteID {
		return strings.TrimSpace(d.Title) == "" && strings.TrimSpace(d.Excerpt) == "" && !d.Pinned && len(d.Tags) == 0
	}
	if d.Kind == state.DocKindWhiteboard && ephWBID != "" && d.ID == ephWBID {
		return isDefaultUntitled(d.Title) && !d.Pinned && d.ElementCount == 0 && len(d.AttachedNoteIDs) == 0
	}
	return false
}

func isEphemeralColHidden(db model.Database, rowCount int, ephColID string) bool {
	if ephColID == "" || db.ID != ephColID {
		return false
	}
	return isDefaultUntitled(db.Name) && strings.TrimSpace(db.Icon) == "" && strings.TrimSpace(db.Description) == "" && rowCount == 0 && db.UpdatedAt == db.CreatedAt
}

func (a *App) effectiveHiddenEphemeralIDs() (noteID, wbID, colID string) {
	noteID, wbID, colID = a.ephemeralDraftIDs()
	if wbID != "" && a.wbID == wbID && !isDefaultUntitled(a.wbTitle) {
		wbID = ""
	}
	if colID != "" {
		cs := a.colState()
		if cs.titleDBID == colID && !isDefaultUntitled(cs.collectionTitle) {
			colID = ""
		}
	}
	return noteID, wbID, colID
}

func (sbs *sidebarViewState) getFilteredMaps(
	snap state.WorkspaceSnapshot,
	idx *workspaceIndex,
	filter string,
	sortMode string,
	ephNoteID, ephWBID, ephColID string,
) (docsByFolder map[string][]state.DocItem, colsByFolder map[string][]model.Database, totalItems map[string]int) {
	if snap.Version > 0 &&
		sbs.filtered.ver == snap.Version &&
		sbs.filtered.hidden == snap.IncludesHidden &&
		sbs.filtered.filter == filter &&
		sbs.filtered.sortMode == sortMode &&
		sbs.filtered.ephNoteID == ephNoteID &&
		sbs.filtered.ephWBID == ephWBID &&
		sbs.filtered.ephColID == ephColID &&
		sbs.filtered.totalItems != nil {
		return sbs.filtered.docsByFolder, sbs.filtered.colsByFolder, sbs.filtered.totalItems
	}

	filteredAll := filterSidebarDocs(idx.unifiedDocs, filter)
	docsMap := make(map[string][]state.DocItem, len(idx.tree.ByID)+1)
	for _, d := range filteredAll {
		if isEphemeralDocHidden(d, ephNoteID, ephWBID) {
			continue
		}
		fid := ""
		if d.FolderID != nil {
			fid = strings.TrimSpace(*d.FolderID)
		}
		docsMap[fid] = append(docsMap[fid], d)
	}
	for fid := range docsMap {
		list := docsMap[fid]
		if len(list) > 1 {
			state.SortUnifiedDocs(list, sortMode, nil)
		}
		docsMap[fid] = list
	}

	var colsMap map[string][]model.Database
	if filter != "note" && filter != "whiteboard" && filter != "favorites" {
		if ephColID == "" {
			colsMap = idx.colsByFolder
		} else {
			colsMap = make(map[string][]model.Database, len(idx.colsByFolder))
			for fid, list := range idx.colsByFolder {
				for _, db := range list {
					if isEphemeralColHidden(db, idx.colRowCounts[db.ID], ephColID) {
						continue
					}
					colsMap[fid] = append(colsMap[fid], db)
				}
			}
		}
	}

	totals := make(map[string]int, len(idx.tree.ByID))
	var compute func(node *folderTreeNode) int
	compute = func(node *folderTreeNode) int {
		if node == nil {
			return 0
		}
		if v, done := totals[node.Info.ID]; done {
			return v
		}
		totals[node.Info.ID] = 0
		tot := len(docsMap[node.Info.ID]) + len(colsMap[node.Info.ID])
		for _, ch := range node.Children {
			tot += compute(ch)
		}
		totals[node.Info.ID] = tot
		return tot
	}
	for _, rf := range idx.tree.RootFolders {
		compute(rf)
	}

	if snap.Version > 0 {
		sbs.filtered = sbFilteredCache{
			ver:          snap.Version,
			hidden:       snap.IncludesHidden,
			filter:       filter,
			sortMode:     sortMode,
			ephNoteID:    ephNoteID,
			ephWBID:      ephWBID,
			ephColID:     ephColID,
			docsByFolder: docsMap,
			colsByFolder: colsMap,
			totalItems:   totals,
		}
	}
	return docsMap, colsMap, totals
}

func (a *App) inlineCreateFolderParentKey() string {
	if !a.inlineCreateFolderActive || a.inlineCreateFolderParentID == nil {
		return ""
	}
	return strings.TrimSpace(*a.inlineCreateFolderParentID)
}

func (a *App) getFlattenedSidebarRows(
	snap state.WorkspaceSnapshot,
	idx *workspaceIndex,
	sbs *sidebarViewState,
	filter string,
	sortMode string,
	ephNoteID, ephWBID, ephColID string,
	docsByFolder map[string][]state.DocItem,
	colsByFolder map[string][]model.Database,
	totalItems map[string]int,
) ([]sbFlatRow, float32) {
	filterActive := filter != ""
	newFolderActive := a.inlineCreateFolderActive
	newFolderParent := a.inlineCreateFolderParentKey()
	baseMatches := snap.Version > 0 &&
		sbs.flatVer == snap.Version &&
		sbs.flatHidden == snap.IncludesHidden &&
		sbs.flatFilter == filter &&
		sbs.flatSortMode == sortMode &&
		sbs.flatEphNoteID == ephNoteID &&
		sbs.flatEphWBID == ephWBID &&
		sbs.flatEphColID == ephColID &&
		sbs.flatNewFolderActive == newFolderActive &&
		sbs.flatNewFolderParent == newFolderParent

	openMapLen := len(a.folderOpen)
	var openCnt int
	var openXOR, openSUM uint64
	if filterActive {
		if baseMatches {
			return sbs.flatRows, sbs.flatTotalH
		}
	} else {
		// Skip scanning/hashing a.folderOpen when neither sidebar helpers (folderOpenVer)
		// nor external insert/clear writers (openMapLen) mutated the tombstone-free map.
		if baseMatches &&
			sbs.flatOpenValid &&
			sbs.flatOpenVer == sbs.folderOpenVer &&
			sbs.flatOpenMapLen == openMapLen &&
			sbs.flatOpenCount == openMapLen {
			return sbs.flatRows, sbs.flatTotalH
		}
		openCnt, openXOR, openSUM = hashExpandedFolders(a.folderOpen)
		if baseMatches &&
			sbs.flatOpenValid &&
			sbs.flatOpenCount == openCnt &&
			sbs.flatOpenXOR == openXOR &&
			sbs.flatOpenSUM == openSUM {
			sbs.flatOpenVer = sbs.folderOpenVer
			sbs.flatOpenMapLen = openMapLen
			return sbs.flatRows, sbs.flatTotalH
		}
	}

	prevRows := sbs.flatRows
	rows := prevRows[:0]
	var y float32
	pushRow := func(r sbFlatRow) {
		if len(rows) > 0 {
			y += SBRowGap
		}
		r.yOffset = y
		y += r.height
		rows = append(rows, r)
	}

	var flattenFolder func(node *folderTreeNode, depth int)
	flattenFolder = func(node *folderTreeNode, depth int) {
		f := node.Info
		cnt := totalItems[f.ID]
		if filterActive && cnt == 0 {
			return
		}
		openVal := a.folderOpen[f.ID]
		if (filterActive && cnt > 0) || (newFolderActive && newFolderParent == f.ID) {
			openVal = true
		}
		pushRow(sbFlatRow{
			kind:       sbFlatFolder,
			depth:      depth,
			height:     sbFolderRowH,
			folder:     f,
			folderCnt:  cnt,
			folderOpen: openVal,
		})
		if !openVal {
			// Never iterate children of collapsed folders!
			return
		}
		for _, child := range node.Children {
			flattenFolder(child, depth+1)
		}
		if newFolderActive && newFolderParent == f.ID {
			pushRow(sbFlatRow{
				kind:   sbFlatNewFolder,
				depth:  depth + 1,
				height: SBRowH,
			})
		}
		for _, db := range colsByFolder[f.ID] {
			pushRow(sbFlatRow{
				kind:   sbFlatCollection,
				depth:  depth + 1,
				height: SBRowH,
				col:    db,
			})
		}
		for _, doc := range docsByFolder[f.ID] {
			pushRow(sbFlatRow{
				kind:   sbFlatDoc,
				depth:  depth + 1,
				height: SBRowH,
				doc:    doc,
				docKey: "sb-fdoc-" + string(doc.Kind) + "-" + doc.ID,
			})
		}
	}

	for _, rootF := range idx.tree.RootFolders {
		flattenFolder(rootF, 0)
	}
	if newFolderActive && newFolderParent == "" {
		pushRow(sbFlatRow{
			kind:   sbFlatNewFolder,
			depth:  0,
			height: SBRowH,
		})
	}
	for _, db := range colsByFolder[""] {
		pushRow(sbFlatRow{
			kind:   sbFlatCollection,
			depth:  0,
			height: SBRowH,
			col:    db,
		})
	}
	for _, doc := range docsByFolder[""] {
		pushRow(sbFlatRow{
			kind:   sbFlatDoc,
			depth:  0,
			height: SBRowH,
			doc:    doc,
			docKey: "sb-rdoc-" + string(doc.Kind) + "-" + doc.ID,
		})
	}

	if len(rows) < len(prevRows) {
		clear(prevRows[len(rows):])
	}
	sbs.flatRows = rows
	sbs.flatTotalH = y
	if snap.Version > 0 {
		sbs.flatVer = snap.Version
		sbs.flatHidden = snap.IncludesHidden
		sbs.flatFilter = filter
		sbs.flatSortMode = sortMode
		sbs.flatEphNoteID = ephNoteID
		sbs.flatEphWBID = ephWBID
		sbs.flatEphColID = ephColID
		sbs.flatNewFolderActive = newFolderActive
		sbs.flatNewFolderParent = newFolderParent
		if !filterActive {
			sbs.flatOpenValid = true
			sbs.flatOpenVer = sbs.folderOpenVer
			sbs.flatOpenMapLen = openMapLen
			sbs.flatOpenCount = openCnt
			sbs.flatOpenXOR = openXOR
			sbs.flatOpenSUM = openSUM
		} else {
			sbs.flatOpenValid = false
		}
	} else {
		sbs.flatVer = 0
		sbs.flatOpenValid = false
	}
	return rows, y
}

func (a *App) renderSidebarFolderRow(
	c *ui.Context,
	idx *workspaceIndex,
	f noteops.FolderInfo,
	depth int,
	filteredCnt int,
	openVal bool,
	isActive bool,
	renaming bool,
) ui.Element {
	drop := ui.Box(c.Key("sb-fdrop-" + f.ID)).FillWidth().Radius(SBRowR)
	if a.bindFolderDropTarget(drop, &f.ID, func(srcID string) bool {
		return !idx.getFolderDescendants(srcID)[f.ID]
	}) {
		drop.Background(theme.SidebarDrop()).Border(1, theme.SidebarFieldEdge())
	} else {
		drop.Border(1, ui.Color{})
	}

	var row ui.Element
	drop.Children(func() {
		indent := 6 + float32(depth)*SBIndent
		row = ui.Row(c).Key("sb-folder-"+f.ID).
			Role(ui.RoleListItem).
			Label(f.Name).
			Expanded(openVal).
			FillWidth().
			Height(SBRowH).
			Padding(0, 4, 0, indent).
			Gap(4).
			Radius(SBRowR).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer)
		if isActive {
			row.Current(ui.CurrentPage)
		}

		if !renaming {
			row.Drag(state.DragFolderPayload{FolderID: f.ID, Name: f.Name})
			if row.Dragging() {
				a.sidebarDragging = true
			}
		}

		hovered := row.Hovered()
		menuOpen := a.rowMenuKind == rowMenuFolder && a.rowMenuID == f.ID
		applySidebarRowStyle(c, row, isActive, hovered || menuOpen)

		var childAction bool
		row.Children(func() {
			// Expand/collapse chevron with smooth 0° -> 90° rotation
			chevTip := "Expand folder"
			if openVal {
				chevTip = "Collapse folder"
			}
			chev := ui.ButtonBase(c.Key("sb-ftog-"+f.ID)).
				Label("Toggle folder").
				Tooltip(chevTip).
				Size(18, 18).
				Radius(4).
				Center().
				FocusRing(false).
				Cursor(ui.CursorPointer).
				Shrink(0)
			targetDeg := float32(0)
			if openVal {
				targetDeg = 90
			}
			rotDeg := targetDeg
			if !c.Preferences().ReduceMotion && !c.Instant() {
				chevAnim := design.AnimDisclosure
				if !openVal {
					chevAnim = design.AnimDisclosureOut
				}
				rotDeg = chev.AnimateTo("chev-rot", targetDeg, chevAnim)
			}
			chev.Children(func() {
				ui.Box(c).Size(12, 12).Center().TransformOrigin(0.5, 0.5).Rotate(rotDeg).Children(func() {
					design.Icon(c, "chevron-right", 12, theme.SidebarChevron())
				})
			})
			if chev.Clicked() {
				childAction = true
				a.setFolderOpen(f.ID, !openVal)
				a.persistExpandedFolders()
			}

			// Folder icon (18pt)
			folderIcon := "folder"
			if openVal {
				folderIcon = "folder-open"
			}
			ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
				design.Icon(c, folderIcon, sbCrispIcon, theme.IconMuted())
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
					Shrink(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(theme.UIFont()).
					FontWeight(weight).
					FixedLineHeight(20).
					TextColor(fg)

				// Fixed 24pt right rail: count at rest (cleared on hover so title never shifts 0.0pt).
				ui.Box(c).Key("sb-frail-"+f.ID).Size(sbRightRailW, sbRightRailW).Shrink(0).Children(func() {
					if !hovered && !menuOpen && filteredCnt > 0 {
						// Offset right padding by 3pt (plus cDrop's 1pt border + 4pt row pad + 0.8pt rim = 8.8pt)
						// so folder counts align flush with the Tags and Collection count column.
						ui.Row(c).Key("sb-fcnt-slot-"+f.ID).
							Absolute().Top(0).Bottom(0).Right(0).
							Padding(0, 3, 0, 0).
							AlignItems(ui.Center).
							Justify(ui.End).
							Transition(design.WithMotion(c, design.TransitionOpacity())).
							Children(func() {
								ui.Text(c, fmt.Sprintf("%d", filteredCnt)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
							})
					}
				})

				// Zero-reflow overlaid [ + | … ] quick-action buttons floating directly over Liquid Glass.
				if hovered || menuOpen {
					ui.Row(c).Key("sb-fhover-actions-" + f.ID).
						Absolute().Right(4).Top(1).Bottom(1).ZIndex(2).
						Gap(2).
						AlignItems(ui.Center).
						Transition(design.WithMotion(c, design.TransitionOpacity())).
						Children(func() {
							design.GhostButton("sb-fadd-" + f.ID).
								Size(design.ButtonXs).
								Width(22).
								Height(22).
								OnWash().
								Icon("plus").
								Tooltip("New note in " + f.Name).
								OnClick(func() {
									childAction = true
									fid := f.ID
									a.closeAllMenus()
									a.CreateNoteAndOpen(&fid)
								}).
								Render(c).
								Label("New note in " + f.Name)

							var moreBtn ui.Element
							moreBtn = design.GhostButton("sb-fmore-" + f.ID).
								Size(design.ButtonXs).
								Width(22).
								Height(22).
								OnWash().
								Icon("ellipsis").
								Tooltip("Folder options").
								Selected(menuOpen).
								OnClick(func() {
									childAction = true
									a.openSidebarRowMenu(rowMenuFolder, f.ID, f.Name, false, f.ParentID != nil && *f.ParentID != "", moreBtn.Bounds())
								}).
								Render(c).
								Label("Folder actions")
						})
				}
			}
		})

		if row.RightClicked() {
			a.openSidebarRowMenu(rowMenuFolder, f.ID, f.Name, false, f.ParentID != nil && *f.ParentID != "", row.Bounds())
		} else if !childAction && !renaming && row.Clicked() {
			if isActive {
				a.setFolderOpen(f.ID, !openVal)
				a.persistExpandedFolders()
			} else {
				a.OpenFolder(f.ID)
			}
		}
	})
	return drop
}

func (a *App) renderSidebarTree(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	idx *workspaceIndex,
	sbs *sidebarViewState,
	target state.NavTarget,
) {
	tree := idx.tree
	// Clear orphaned inline rename state if the target disappeared so F2 is never blocked.
	if a.inlineRenameKind != rowMenuNone {
		exists := false
		switch a.inlineRenameKind {
		case rowMenuFolder:
			_, exists = tree.ByID[a.inlineRenameID]
		case rowMenuCollection:
			if db, ok := a.st.FindDatabase(a.inlineRenameID); ok && db.DeletedAt == nil {
				exists = true
			}
		case rowMenuNote:
			_, exists = a.st.FindNote(a.inlineRenameID)
		case rowMenuWhiteboard:
			_, exists = a.st.FindWhiteboard(a.inlineRenameID)
		}
		if !exists {
			a.cancelInlineRename()
		}
	}

	// Sidebar navigation tree stays calm and predictable: folders keep stable order, docs sort by last edited.
	const sortMode = state.SortModeUpdated
	filterActive := a.sbTreeFilter != ""
	ephNoteID, ephWBID, ephColID := a.effectiveHiddenEphemeralIDs()
	hasEphemeral := ephNoteID != "" || ephWBID != "" || ephColID != ""
	var (
		docsByFolder map[string][]state.DocItem
		colsByFolder map[string][]model.Database
		totalItems   map[string]int
	)
	if !filterActive && !hasEphemeral {
		docsByFolder = idx.docsByFolder
		colsByFolder = idx.colsByFolder
		totalItems = idx.folderTotalItems
	} else {
		docsByFolder, colsByFolder, totalItems = sbs.getFilteredMaps(snap, idx, a.sbTreeFilter, sortMode, ephNoteID, ephWBID, ephColID)
	}

	flatRows, totalH := a.getFlattenedSidebarRows(snap, idx, sbs, a.sbTreeFilter, sortMode, ephNoteID, ephWBID, ephColID, docsByFolder, colsByFolder, totalItems)
	if len(flatRows) == 0 {
		ui.Column(c).FillWidth().Padding(14, 8).Gap(6).AlignItems(ui.Center).Children(func() {
			hint := "No items yet"
			if filterActive {
				hint = "No matching items"
			}
			ui.Text(c, hint).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())
			if filterActive {
				design.LinkButton("sb-empty-clear-filter").
					Size(design.ButtonXs).
					Label("Clear filter").
					OnClick(func() { a.sbTreeFilter = "" }).
					Render(c)
			}
		})
		return
	}

	allowActive := a.route != RouteSettings && a.route != RouteHidden

	// Virtualize large visible trees (> 60 flattened rows) with exact prefix-Y spacers.
	if len(flatRows) > sbVirtThreshold {
		scrollY := sbs.treeScroll.Y - sbs.topSectionsH
		if scrollY < 0 {
			scrollY = 0
		}
		vh := sbs.viewportH
		if vh <= 0 {
			vh = 600
		}
		firstIdx := sort.Search(len(flatRows), func(i int) bool {
			return flatRows[i].yOffset+flatRows[i].height >= scrollY
		}) - sbVirtOverscan
		if firstIdx < 0 {
			firstIdx = 0
		}
		visBottom := scrollY + vh
		lastIdx := sort.Search(len(flatRows), func(i int) bool {
			return flatRows[i].yOffset > visBottom
		}) + sbVirtOverscan
		if lastIdx > len(flatRows) {
			lastIdx = len(flatRows)
		}
		if firstIdx > lastIdx {
			firstIdx = lastIdx
		}

		// Always keep active inline-rename or inline-create-folder row mounted so focus is never lost.
		renameIdx := -1
		if a.inlineCreateFolderActive {
			for i := range flatRows {
				if flatRows[i].kind == sbFlatNewFolder {
					renameIdx = i
					break
				}
			}
		} else if a.inlineRenameKind != rowMenuNone && a.inlineRenameID != "" && !a.inlineRenameFromHome {
			for i := range flatRows {
				r := &flatRows[i]
				if (a.inlineRenameKind == rowMenuFolder && r.kind == sbFlatFolder && r.folder.ID == a.inlineRenameID) ||
					(a.inlineRenameKind == rowMenuCollection && r.kind == sbFlatCollection && r.col.ID == a.inlineRenameID) ||
					(a.inlineRenameKind == rowMenuNote && r.kind == sbFlatDoc && r.doc.Kind == state.DocKindNote && r.doc.ID == a.inlineRenameID) ||
					(a.inlineRenameKind == rowMenuWhiteboard && r.kind == sbFlatDoc && r.doc.Kind == state.DocKindWhiteboard && r.doc.ID == a.inlineRenameID) {
					renameIdx = i
					break
				}
			}
		}

		renderFlat := func(r sbFlatRow) {
			switch r.kind {
			case sbFlatFolder:
				isActive := allowActive && target.Kind == state.NavFolder && target.ID == r.folder.ID
				renaming := a.inlineRenameKind == rowMenuFolder && a.inlineRenameID == r.folder.ID
				wantScroll := renaming && a.inlineRenameFocus
				ui.Column(c).Key("sb-fnode-" + r.folder.ID).FillWidth().Gap(0).Children(func() {
					el := a.renderSidebarFolderRow(c, idx, r.folder, r.depth, r.folderCnt, r.folderOpen, isActive, renaming)
					if wantScroll {
						el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
					}
				})
			case sbFlatNewFolder:
				wantScroll := a.inlineCreateFolderFocus
				el := a.renderSidebarNewFolderRow(c, r.depth)
				if wantScroll {
					el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
				}
			case sbFlatCollection:
				isActive := allowActive && target.Kind == state.NavDatabase && target.ID == r.col.ID
				renaming := !a.inlineRenameFromHome && a.inlineRenameKind == rowMenuCollection && a.inlineRenameID == r.col.ID
				wantScroll := renaming && a.inlineRenameFocus
				el := a.renderSidebarCollectionRow(c, idx, r.col, r.depth, isActive)
				if wantScroll {
					el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
				}
			case sbFlatDoc:
				isActive := allowActive && target.Equal(r.doc.NavTarget())
				targetKind := rowMenuNote
				if r.doc.Kind == state.DocKindWhiteboard {
					targetKind = rowMenuWhiteboard
				}
				renaming := a.inlineRenameKind == targetKind && a.inlineRenameID == r.doc.ID
				wantScroll := renaming && a.inlineRenameFocus
				el := a.renderSidebarDocRow(c, r.docKey, r.doc, r.depth, isActive)
				if wantScroll {
					el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
				}
			}
		}

		ui.Column(c).Key("sb-tree-virt-col").FillWidth().Gap(0).Children(func() {
			var cursorY float32
			emitSpacer := func(key string, toY float32) {
				if h := toY - cursorY; h > 0 {
					ui.Box(c).Key(key).FillWidth().Height(h).Shrink(0)
					cursorY = toY
				}
			}
			if renameIdx >= 0 && renameIdx < firstIdx {
				rr := flatRows[renameIdx]
				emitSpacer("sb-virt-top-pre", rr.yOffset)
				renderFlat(rr)
				cursorY = rr.yOffset + rr.height
			}
			if firstIdx < lastIdx {
				emitSpacer("sb-virt-top", flatRows[firstIdx].yOffset)
				ui.Column(c).Key("sb-tree-virt-window").FillWidth().Gap(SBRowGap).Children(func() {
					for i := firstIdx; i < lastIdx; i++ {
						renderFlat(flatRows[i])
					}
				})
				last := flatRows[lastIdx-1]
				cursorY = last.yOffset + last.height
			}
			if renameIdx >= lastIdx && renameIdx < len(flatRows) {
				rr := flatRows[renameIdx]
				emitSpacer("sb-virt-bot-pre", rr.yOffset)
				renderFlat(rr)
				cursorY = rr.yOffset + rr.height
			}
			emitSpacer("sb-virt-bot", totalH)
		})
		return
	}

	newFolderActive := a.inlineCreateFolderActive
	newFolderParent := a.inlineCreateFolderParentKey()
	var walkFolder func(node *folderTreeNode, depth int)
	walkFolder = func(node *folderTreeNode, depth int) {
		f := node.Info
		filteredCnt := totalItems[f.ID]
		hasDraftChild := newFolderActive && newFolderParent == f.ID
		if filterActive && filteredCnt == 0 && !hasDraftChild {
			// Auto-hide empty/non-matching folders when filtering is active.
			return
		}
		openVal := a.folderOpen[f.ID]
		if (filterActive && filteredCnt > 0) || hasDraftChild {
			openVal = true
		}
		isActive := allowActive && target.Kind == state.NavFolder && target.ID == f.ID
		renaming := a.inlineRenameKind == rowMenuFolder && a.inlineRenameID == f.ID

		ui.Column(c).Key("sb-fnode-" + f.ID).FillWidth().Gap(0).Children(func() {
			a.renderSidebarFolderRow(c, idx, f, depth, filteredCnt, openVal, isActive, renaming)

			hasVisibleChildren := filteredCnt > 0 || hasDraftChild || (!filterActive && len(node.Children) > 0)
			// Keep empty folders at exact 0pt child height when expanded (no phantom SBRowGap padding shift).
			design.Disclosure(c, "sb-fsub-"+f.ID, openVal && hasVisibleChildren, func() {
				if !hasVisibleChildren {
					return
				}
				folderCols := colsByFolder[f.ID]
				folderDocs := docsByFolder[f.ID]
				ui.Column(c).
					FillWidth().
					Padding(SBRowGap, 0, 0, 0).
					Gap(SBRowGap).
					Children(func() {
						for _, child := range node.Children {
							if filterActive && totalItems[child.Info.ID] == 0 {
								continue
							}
							walkFolder(child, depth+1)
						}
						if hasDraftChild {
							a.renderSidebarNewFolderRow(c, depth+1)
						}
						for _, db := range folderCols {
							a.renderSidebarCollectionRow(c, idx, db, depth+1, allowActive && target.Kind == state.NavDatabase && target.ID == db.ID)
						}
						for _, doc := range folderDocs {
							a.renderSidebarDocRow(c, "sb-fdoc-"+string(doc.Kind)+"-"+doc.ID, doc, depth+1, allowActive && target.Equal(doc.NavTarget()))
						}
					})
			})
		})
	}

	for _, rootF := range tree.RootFolders {
		walkFolder(rootF, 0)
	}
	if newFolderActive && newFolderParent == "" {
		a.renderSidebarNewFolderRow(c, 0)
	}

	// Root-level Collections, Notes, and Whiteboards coexist calmly in the unified Workspace tree.
	for _, db := range colsByFolder[""] {
		a.renderSidebarCollectionRow(c, idx, db, 0, allowActive && target.Kind == state.NavDatabase && target.ID == db.ID)
	}

	for _, doc := range docsByFolder[""] {
		a.renderSidebarDocRow(c, "sb-rdoc-"+string(doc.Kind)+"-"+doc.ID, doc, 0, allowActive && target.Equal(doc.NavTarget()))
	}
}

func (a *App) renderSidebarCollectionRow(
	c *ui.Context,
	idx *workspaceIndex,
	db model.Database,
	depth int,
	active bool,
) ui.Element {
	title := strings.TrimSpace(db.Name)
	if title == "" {
		title = "Untitled"
	}
	renaming := !a.inlineRenameFromHome && a.inlineRenameKind == rowMenuCollection && a.inlineRenameID == db.ID
	indent := 6 + float32(depth)*SBIndent
	hasFolder := db.FolderID != nil && strings.TrimSpace(*db.FolderID) != ""

	row := ui.Row(c).Key("sb-col-"+db.ID).
		Role(ui.RoleListItem).
		Label(title).
		FillWidth().
		Height(SBRowH).
		Padding(0, 4, 0, indent+18).
		Gap(6).
		Radius(SBRowR).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)
	if active {
		row.Current(ui.CurrentPage)
	}

	if !renaming {
		row.Drag(state.DragCollectionPayload{DatabaseID: db.ID, Name: title})
		if row.Dragging() {
			a.sidebarDragging = true
		}
	}

	hovered := row.Hovered()
	menuOpen := a.rowMenuKind == rowMenuCollection && a.rowMenuID == db.ID
	applySidebarRowStyle(c, row, active, hovered || menuOpen)

	var childAction bool
	row.Children(func() {
		iconCol := theme.IconMuted()
		fg := theme.SidebarText()
		weight := 400
		if active {
			iconCol = design.ColorBrandAccent()
			fg = theme.SidebarTextOn()
			weight = 500
		}

		ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
			design.Icon(c, "layers", sbCrispIcon, iconCol)
		})

		if renaming {
			childAction = true
			a.renderSidebarInlineRenameInput(c, "sb-crename-"+db.ID)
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

			// Fixed 24pt right rail: live record count at rest, "..." crossfades on hover.
			ui.Box(c).Key("sb-crail-"+db.ID).Size(sbRightRailW, sbRightRailW).Shrink(0).Children(func() {
				if hovered || menuOpen {
					ui.Box(c).Key("sb-cmore-slot-" + db.ID).
						Absolute().Fill().Center().
						Transition(design.WithMotion(c, design.TransitionOpacity())).
						Children(func() {
							var moreBtn ui.Element
							moreBtn = design.GhostButton("sb-cmore-" + db.ID).
								Size(design.ButtonXs).
								Width(sbRightRailW).
								Height(sbRightRailW).
								OnWash().
								Icon("ellipsis").
								Tooltip("Collection options").
								Selected(menuOpen).
								OnClick(func() {
									childAction = true
									a.openSidebarRowMenu(rowMenuCollection, db.ID, title, false, hasFolder, moreBtn.Bounds())
								}).
								Render(c).
								Label("Collection actions")
						})
				} else {
					cnt := idx.colRowCounts[db.ID]
					ui.Row(c).Key("sb-ccnt-slot-"+db.ID).
						Absolute().Top(0).Bottom(0).Right(0).
						Padding(0, 4, 0, 0).
						AlignItems(ui.Center).
						Justify(ui.End).
						Transition(design.WithMotion(c, design.TransitionOpacity())).
						Children(func() {
							ui.Text(c, fmt.Sprintf("%d", cnt)).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground())
						})
				}
			})
		}
	})

	if row.RightClicked() {
		a.openSidebarRowMenu(rowMenuCollection, db.ID, title, false, hasFolder, row.Bounds())
	} else if !childAction && !renaming && row.Clicked() {
		if isSplitModifierClick(c, row) {
			a.OpenSplitCollection(db.ID)
		} else {
			a.OpenCollection(db.ID)
		}
	}
	return row
}

func (a *App) renderSidebarDocRow(
	c *ui.Context,
	key string,
	doc state.DocItem,
	depth int,
	active bool,
) ui.Element {
	title := doc.DisplayTitle()
	targetKind := rowMenuNote
	if doc.Kind == state.DocKindWhiteboard {
		targetKind = rowMenuWhiteboard
	}
	renaming := a.inlineRenameKind == targetKind && a.inlineRenameID == doc.ID
	indent := 6 + float32(depth)*SBIndent
	hasFolder := doc.FolderID != nil && strings.TrimSpace(*doc.FolderID) != ""

	row := ui.Row(c).Key(key).
		Role(ui.RoleListItem).
		Label(title).
		FillWidth().
		Height(SBRowH).
		Padding(0, 4, 0, indent+18).
		Gap(6).
		Radius(SBRowR).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)
	if active {
		row.Current(ui.CurrentPage)
	}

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
		if row.Dragging() {
			a.sidebarDragging = true
		}
	}

	hovered := row.Hovered()
	menuOpen := a.rowMenuKind == targetKind && a.rowMenuID == doc.ID
	applySidebarRowStyle(c, row, active, hovered || menuOpen)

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

		ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
			design.Icon(c, docKindIconName(doc.Kind), sbCrispIcon, iconCol)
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

			// Fixed 24pt right rail for hover "..." or favorite star indicator.
			ui.Row(c).Size(sbRightRailW, sbRightRailW).Center().Shrink(0).Children(func() {
				if hovered || menuOpen {
					var moreBtn ui.Element
					moreBtn = design.GhostButton(key + ":more").
						Size(design.ButtonXs).
						Width(sbRightRailW).
						Height(sbRightRailW).
						OnWash().
						Icon("ellipsis").
						Tooltip("More options").
						Selected(menuOpen).
						OnClick(func() {
							childAction = true
							a.openSidebarRowMenu(targetKind, doc.ID, title, doc.Pinned, hasFolder, moreBtn.Bounds())
						}).
						Render(c).
						Label("Document actions")
				} else if doc.Pinned {
					ui.Row(c).Key(key + ":fav").Label("Favorited").Center().Children(func() {
						design.Icon(c, "star-filled", 12, favoriteStarColor())
					})
				}
			})
		}
	})

	if row.RightClicked() {
		a.openSidebarRowMenu(targetKind, doc.ID, title, doc.Pinned, hasFolder, row.Bounds())
	} else if !childAction && !renaming && row.Clicked() {
		if isSplitModifierClick(c, row) {
			if doc.Kind == state.DocKindWhiteboard {
				a.OpenSplitWhiteboard(doc.ID)
			} else {
				a.OpenSplitNote(doc.ID)
			}
		} else if doc.Kind == state.DocKindWhiteboard {
			a.OpenWhiteboard(doc.ID)
		} else {
			a.OpenNote(doc.ID)
		}
	}
	return row
}

func (a *App) startInlineRename(kind rowMenuTargetKind, id, current string) {
	a.closeAllMenus()
	// Ensure the renamed item's ancestor folders are expanded and incompatible sidebar filters
	// don't hide the inline rename input.
	snap := a.st.Snapshot()
	idx := a.workspaceIdx(snap)
	expandAncestors := func(folderID *string) {
		if folderID == nil || strings.TrimSpace(*folderID) == "" {
			return
		}
		for _, anc := range folderBreadcrumbChainFromMap(idx.folderByID, strings.TrimSpace(*folderID)) {
			a.setFolderOpen(anc.ID, true)
		}
	}
	switch kind {
	case rowMenuCollection:
		if db, ok := a.st.FindDatabase(id); ok {
			expandAncestors(db.FolderID)
		}
		if a.sbTreeFilter == "note" || a.sbTreeFilter == "whiteboard" || a.sbTreeFilter == "favorites" {
			a.sbTreeFilter = ""
		}
	case rowMenuFolder:
		if f, ok := a.st.FindFolder(id); ok {
			expandAncestors(f.ParentID)
		}
		if a.sbTreeFilter != "" {
			a.sbTreeFilter = ""
		}
	case rowMenuNote:
		if n, ok := a.st.FindNote(id); ok {
			expandAncestors(n.FolderID)
			if a.sbTreeFilter == "favorites" && !n.Pinned {
				a.sbTreeFilter = ""
			}
		}
		if a.sbTreeFilter == "whiteboard" || a.sbTreeFilter == "collection" {
			a.sbTreeFilter = ""
		}
	case rowMenuWhiteboard:
		if wb, ok := a.st.FindWhiteboard(id); ok {
			expandAncestors(wb.FolderID)
			if a.sbTreeFilter == "favorites" && !wb.Pinned {
				a.sbTreeFilter = ""
			}
		}
		if a.sbTreeFilter == "note" || a.sbTreeFilter == "collection" {
			a.sbTreeFilter = ""
		}
	}

	a.inlineRenameKind = kind
	a.inlineRenameID = id
	a.inlineRenameText = strings.TrimSpace(current)
	a.inlineRenameFocus = true
	a.inlineRenameFromHome = a.rowMenuFromHome
	a.rowMenuFromHome = false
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
	a.inlineRenameFromHome = false
	if kind == rowMenuNone || id == "" || next == "" {
		return
	}
	switch kind {
	case rowMenuFolder:
		a.RenameFolder(id, next)
	case rowMenuWhiteboard:
		a.saveWhiteboardTitle(id, next)
	case rowMenuCollection:
		a.RenameCollection(id, next)
	case rowMenuNote:
		a.RenameNote(id, next)
	}
}

func (a *App) cancelInlineRename() {
	a.inlineRenameKind = rowMenuNone
	a.inlineRenameID = ""
	a.inlineRenameText = ""
	a.inlineRenameFocus = false
	a.inlineRenameFromHome = false
}

// BeginCreateFolder inserts a zero-persistence inline draft folder row inside the sidebar when
// the sidebar is visible, falling back to the modal folder dialog otherwise (collapsed sidebar,
// focus mode, or Hidden Space).
func (a *App) BeginCreateFolder(parentID *string) {
	sidebarVisible := a.st != nil && a.isSidebarVisible(a.st.Prefs()) && a.route != RouteHidden && a.st.NoteOps() != nil
	if !sidebarVisible {
		a.OpenCreateFolderDialog(parentID)
		return
	}
	a.closeAllMenus()
	if a.inlineRenameKind != rowMenuNone {
		a.commitInlineRename()
	}
	if a.inlineCreateFolderActive {
		a.commitInlineCreateFolder()
	}
	var cleanParent *string
	if parentID != nil {
		if trimmed := strings.TrimSpace(*parentID); trimmed != "" {
			if _, ok := a.st.FindFolder(trimmed); ok {
				cp := trimmed
				cleanParent = &cp
				a.expandFolderAncestors(cleanParent)
			}
		}
	}
	a.sbTreeFilter = ""
	a.inlineCreateFolderActive = true
	a.inlineCreateFolderParentID = cleanParent
	a.inlineCreateFolderText = ""
	a.inlineCreateFolderFocus = true
	a.st.Invalidate()
}

func (a *App) commitInlineCreateFolder() {
	if !a.inlineCreateFolderActive {
		return
	}
	name := strings.TrimSpace(a.inlineCreateFolderText)
	parent := a.inlineCreateFolderParentID
	a.inlineCreateFolderActive = false
	a.inlineCreateFolderParentID = nil
	a.inlineCreateFolderText = ""
	a.inlineCreateFolderFocus = false
	if name == "" || a.st == nil {
		if a.st != nil {
			a.st.Invalidate()
		}
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	created, err := ops.CreateFolder(context.Background(), noteops.CreateFolderInput{
		Name:     name,
		ParentID: parent,
	})
	if err != nil {
		a.ToastError("Failed to create folder", err.Error())
		return
	}
	if parent != nil && *parent != "" {
		a.setFolderOpen(*parent, true)
		a.persistExpandedFolders()
	}
	_ = a.st.Refresh(context.Background())
	a.selectedFolderID = created.ID
}

func (a *App) cancelInlineCreateFolder() {
	if !a.inlineCreateFolderActive {
		return
	}
	a.inlineCreateFolderActive = false
	a.inlineCreateFolderParentID = nil
	a.inlineCreateFolderText = ""
	a.inlineCreateFolderFocus = false
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) renderSidebarNewFolderRow(c *ui.Context, depth int) ui.Element {
	indent := 6 + float32(depth)*SBIndent
	row := ui.Row(c).Key("sb-new-folder-draft").
		Role(ui.RoleListItem).
		Label("New folder").
		FillWidth().
		Height(SBRowH).
		Padding(0, 4, 0, indent).
		Gap(4).
		Radius(SBRowR).
		AlignItems(ui.Center).
		Background(design.ColorWashHover())
	row.Children(func() {
		ui.Box(c).Size(18, 18).Shrink(0)
		ui.Row(c).Size(18, 18).Center().Shrink(0).Children(func() {
			design.Icon(c, "folder", sbCrispIcon, theme.IconMuted())
		})
		a.renderSidebarInlineTextInput(
			c,
			"sb-fcreate",
			&a.inlineCreateFolderText,
			&a.inlineCreateFolderFocus,
			&a.inlineCreateFolderHandle,
			"Folder name…",
			a.commitInlineCreateFolder,
			a.cancelInlineCreateFolder,
		)
	})
	return row
}

func (a *App) renderSidebarInlineRenameInput(c *ui.Context, id string) {
	a.renderSidebarInlineTextInput(
		c,
		id,
		&a.inlineRenameText,
		&a.inlineRenameFocus,
		&a.inlineRenameHandle,
		"Enter name…",
		a.commitInlineRename,
		a.cancelInlineRename,
	)
}

func (a *App) renderSidebarInlineTextInput(
	c *ui.Context,
	id string,
	value *string,
	focusFlag *bool,
	handle *ui.Handle,
	placeholder string,
	onCommit func(),
	onCancel func(),
) {
	wantFocus := *focusFlag
	if wantFocus {
		*focusFlag = false
	}
	canceled := false
	submitted := false
	var inp ui.Element
	fieldEl := design.NewField(id).
		Size(design.FieldSm).
		Render(c, func(c *ui.Context) {
			g := design.GeoOf()
			inp = ui.TextInputBase(c.Key(id+":input"), value).
				Label(placeholder).
				Grow(1).
				FillHeight().
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(g.Text).
				TextColor(design.ColorForeground()).
				Placeholder(placeholder).
				PlaceholderColor(design.ColorFieldPlaceholder()).
				CaretColor(theme.Caret()).
				SelectionColor(theme.Selection()).
				FocusRing(false).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape {
						canceled = true
						k.SetText("")
						onCancel()
						return true
					}
					return false
				}).
				OnSubmit(func() {
					submitted = true
					onCommit()
				})
			inp.Bind(handle)
			if wantFocus {
				design.FocusSelectAll(c, handle, inp)
			}
		})
	fieldEl.Grow(1).MinWidth(40).Height(24)
	design.AttachFieldFocus(fieldEl, inp)
	if !canceled && !submitted {
		if inp.Shortcut(0, ui.KeyEscape) {
			onCancel()
		} else if !wantFocus && inp.FocusLeft() {
			onCommit()
		}
	}
}

func (a *App) openSidebarRowMenu(kind rowMenuTargetKind, id, title string, pinned, hasParent bool, rect ui.Rect) {
	a.openSidebarRowMenuWithSource(kind, id, title, pinned, hasParent, rect, false)
}

func (a *App) openSidebarRowMenuWithSource(kind rowMenuTargetKind, id, title string, pinned, hasParent bool, rect ui.Rect, fromHome bool) {
	wasSame := a.rowMenuKind == kind && a.rowMenuID == id && a.rowMenuFromHome == fromHome
	a.closeAllMenus()
	if wasSame {
		return
	}
	a.rowMenuKind = kind
	a.rowMenuID = id
	a.rowMenuTitle = title
	a.rowMenuPinned = pinned
	a.rowMenuHasParent = hasParent
	a.rowMenuFromHome = fromHome
	a.rowMenuAnchorRect = rect
	a.st.Invalidate()
}

func (a *App) renderSidebarMenus(c *ui.Context, snap state.WorkspaceSnapshot, _ state.UIPrefs) {
	// 1. Calm Type Filter Popover Menu (sorting lives once in the main gallery/folder view).
	if a.sbFilterMenuOpen {
		left, top, fitH, _ := placePopover(c, a.sbFilterMenuRect, design.AlignStart, design.MenuWSM, 230, 320)
		ui.Overlay(c, func() {
			ui.Box(c).Key("sb-filter-backdrop").
				Absolute().
				Top(0).
				Right(0).
				Bottom(0).
				Left(0).
				OnClick(func() { a.sbFilterMenuOpen = false })

			design.NewPopover("sb-filter-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				Render(c, func(c *ui.Context) {
					design.MenuLabel(c, "Filter")
					setFilter := func(f string) {
						a.sbTreeFilter = f
						a.sbFilterMenuOpen = false
					}
					design.NewMenuItem("sbf-all").Icon("list-filter").Label("All items").Checked(a.sbTreeFilter == "").OnClick(func() { setFilter("") }).Render(c)
					design.NewMenuItem("sbf-note").Icon("doc").Label("Notes only").Checked(a.sbTreeFilter == "note").OnClick(func() { setFilter("note") }).Render(c)
					design.NewMenuItem("sbf-wb").Icon("board").Label("Canvases only").Checked(a.sbTreeFilter == "whiteboard").OnClick(func() { setFilter("whiteboard") }).Render(c)
					design.NewMenuItem("sbf-col").Icon("layers").Label("Collections only").Checked(a.sbTreeFilter == "collection").OnClick(func() { setFilter("collection") }).Render(c)
					design.NewMenuItem("sbf-fav").Icon("star").Label("Favorites only").Checked(a.sbTreeFilter == "favorites").OnClick(func() { setFilter("favorites") }).Render(c)
				}).
				Absolute().
				Left(left).
				Top(top)
		})
	}

	// 2. Workspace header "+" Quick-Create Popover Menu — always targets Workspace root (nil) to match
	// its visual anchor on the Workspace row (each folder row exposes its own hover "+" and "…" → More).
	if a.sbAddMenuOpen {
		a.renderQuickCreatePopover(c, snap, quickCreateOpts{
			anchorRect: a.sbAddMenuRect,
			align:      design.AlignStart,
			backdropID: "sb-add-backdrop",
			popoverID:  "sb-add-popover",
			prefix:     "sba",
			tplSource:  "sb",
			folderID:   nil,
			showFolder: true,
			onClose: func() {
				a.sbAddMenuOpen = false
				a.closeNoteTemplateMenus()
			},
		})
	}

	// 3. Per-row "…" Popover Menu
	if a.rowMenuKind != rowMenuNone && a.rowMenuID != "" {
		kind := a.rowMenuKind
		id := a.rowMenuID
		title := a.rowMenuTitle
		pinned := a.rowMenuPinned
		estH := float32(288)
		if kind == rowMenuFolder {
			estH = 224
		}
		left, top, fitH, _ := placePopover(c, a.rowMenuAnchorRect, design.AlignStart, design.MenuWSM, estH, 410)
		ui.Overlay(c, func() {
			ui.Box(c).Key("sb-row-backdrop").
				Absolute().Top(0).Right(0).Bottom(0).Left(0).
				OnClick(func() {
					a.rowMenuKind = rowMenuNone
					a.rowMenuID = ""
					a.closeFolderMoreSubmenu()
					a.closeNoteTemplateMenus()
				})

			design.NewPopover("sb-row-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				Render(c, func(c *ui.Context) {
					if kind == rowMenuFolder {
						a.renderFolderContextMenuBody(c, folderMenuOpts{
							folderID:           id,
							prefix:             "rm-f",
							source:             "sb-folder",
							showRenameShortcut: true,
							onRename: func() {
								a.startInlineRename(rowMenuFolder, id, title)
							},
							onClose: func() {
								a.closeAllMenus()
							},
						})
						return
					}

					if kind == rowMenuCollection {
						design.NewMenuItem("rm-col-rename").Icon("pencil").Label("Rename").OnClick(func() {
							a.startInlineRename(rowMenuCollection, id, title)
						}).Render(c)
						design.NewMenuItem("rm-col-move").Icon("folder-input").Label("Move to…").OnClick(func() {
							a.OpenMoveDialog(state.DocKindCollection, id)
						}).Render(c)
						design.MenuSeparator(c)
						design.NewMenuItem("rm-col-hide").Icon("eye-off").Label("Hide").OnClick(func() {
							a.closeAllMenus()
							a.HideCollection(id)
						}).Render(c)
						design.NewMenuItem("rm-col-del").Icon("bin").Label("Move to Trash").Destructive(true).OnClick(func() {
							a.closeAllMenus()
							a.DeleteCollection(id)
						}).Render(c)
						return
					}

					favLabel := "Add to Favorites"
					if pinned {
						favLabel = "Remove from Favorites"
					}
					docKind := state.DocKindNote
					if kind == rowMenuWhiteboard {
						docKind = state.DocKindWhiteboard
					}

					if kind == rowMenuNote {
						isPinnedDesk := a.IsNotePinnedToDesktop(id)
						pinDeskLabel := "Pin to desktop"
						if isPinnedDesk {
							pinDeskLabel = "Unpin from desktop"
						}
						design.NewMenuItem("rm-pin-desktop").Icon("pin").Label(pinDeskLabel).OnClick(func() {
							a.closeAllMenus()
							if isPinnedDesk {
								a.UnpinNoteFromDesktop(id)
							} else {
								a.PinNoteToDesktop(id)
							}
						}).Render(c)
					}
					design.NewMenuItem("rm-rename").Icon("pencil").Label("Rename").OnClick(func() {
						a.startInlineRename(kind, id, title)
					}).Render(c)
					favItem := design.NewMenuItem("rm-pin").Label(favLabel).OnClick(func() {
						a.closeAllMenus()
						a.toggleDocFavoriteWithFeedback(docKind, id, pinned)
					})
					if pinned {
						favItem.Leading(func(c *ui.Context) {
							design.Icon(c, "star-filled", 16, favoriteStarColor())
						})
					} else {
						favItem.Icon("star")
					}
					favItem.Render(c)
					design.NewMenuItem("rm-move").Icon("folder-input").Label("Move to…").OnClick(func() {
						a.OpenMoveDialog(docKind, id)
					}).Render(c)
					design.NewMenuItem("rm-copy").Icon("copy").Label("Duplicate").OnClick(func() {
						a.closeAllMenus()
						if kind == rowMenuWhiteboard {
							a.DuplicateWhiteboard(id)
						} else {
							a.DuplicateNote(id)
						}
					}).Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem("rm-hide").Icon("eye-off").Label("Hide").OnClick(func() {
						a.closeAllMenus()
						if kind == rowMenuWhiteboard {
							a.HideWhiteboard(id)
						} else {
							a.HideNote(id)
						}
					}).Render(c)
					design.NewMenuItem("rm-del").Icon("bin").Label("Move to Trash").Destructive(true).OnClick(func() {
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

			if kind == rowMenuFolder && a.folderMoreSubOpen && a.folderMoreSubSource == "sb-folder" && a.folderMoreSubFolderID == id {
				a.renderFolderMoreSubmenuPopover(c, snap, left, design.MenuWSM, a.folderMoreSubRect, id, func() {
					a.closeAllMenus()
				})
			}
		})
	}
}

type quickCreateOpts struct {
	anchorRect ui.Rect
	align      design.MenuAlign
	backdropID string
	popoverID  string
	prefix     string
	tplSource  string
	folderID   *string
	showFolder bool
	onClose    func()
}

type folderMenuOpts struct {
	folderID           string
	prefix             string
	source             string
	showRenameShortcut bool
	onRename           func()
	onClose            func()
}

func (a *App) closeFolderMoreSubmenu() {
	a.folderMoreSubOpen = false
	a.folderMoreSubSource = ""
	a.folderMoreSubRect = ui.Rect{}
	a.folderMoreSubFolderID = ""
}

// bindSubmenuHoverAndClick wires edge-triggered hover preview and click toggle on a submenu row
// so hovering to preview followed by clicking keeps the submenu open instead of closing it.
func (a *App) bindSubmenuHoverAndClick(el ui.Element, keyPrefix string, clicked, isOpen bool, openFn, closeFn func()) {
	wasHover := ui.Local(el, keyPrefix+"-hov", func() bool { return false })
	openedByHover := ui.Local(el, keyPrefix+"-hov-open", func() bool { return false })
	isHover := el.Hovered()
	if clicked {
		if !isOpen {
			openFn()
			*openedByHover = false
		} else if *openedByHover {
			*openedByHover = false
		} else {
			closeFn()
		}
		a.st.Invalidate()
	} else if isHover && !*wasHover && !isOpen {
		openFn()
		*openedByHover = true
		a.st.Invalidate()
	}
	if !isHover {
		*openedByHover = false
	}
	*wasHover = isHover
}

func (a *App) renderQuickCreatePopover(c *ui.Context, snap state.WorkspaceSnapshot, opts quickCreateOpts) {
	hasTemplates := len(snap.NoteTemplates) > 0
	estH := float32(150)
	if hasTemplates {
		estH += 42
	}
	left, top, fitH, _ := placePopover(c, opts.anchorRect, opts.align, design.MenuWSM, estH, 340)
	g := design.GeoOf()
	pad := g.MenuPad
	rowR := design.InnerRadius(design.SurfaceRadiusPopover(), pad)
	tplSubOpen := hasTemplates && a.noteTplSubOpen && a.noteTplSubSource == opts.tplSource
	if !hasTemplates && a.noteTplSubOpen && a.noteTplSubSource == opts.tplSource {
		a.closeNoteTemplateMenus()
	}

	openTplSub := func() {
		a.noteTplSubOpen = true
		a.noteTplSubSource = opts.tplSource
		a.noteTplSubFolderID = opts.folderID
		a.noteTplActionID = ""
		a.noteTplActionRect = ui.Rect{}
	}
	var actions []func()
	noteIdx := len(actions)
	actions = append(actions, func() {
		opts.onClose()
		a.CreateNoteAndOpen(opts.folderID)
	})
	folderIdx := -1
	if opts.showFolder {
		folderIdx = len(actions)
		actions = append(actions, func() {
			opts.onClose()
			a.BeginCreateFolder(opts.folderID)
		})
	}
	wbIdx := len(actions)
	actions = append(actions, func() {
		opts.onClose()
		a.CreateWhiteboardAndOpen(opts.folderID)
	})
	colIdx := len(actions)
	actions = append(actions, func() {
		opts.onClose()
		a.OpenCreateCollectionDialog(opts.folderID)
	})
	tplIdx := -1
	if hasTemplates {
		tplIdx = len(actions)
		actions = append(actions, openTplSub)
	}

	ui.Overlay(c, func() {
		backdrop := ui.Box(c).Key(opts.backdropID).
			Absolute().Top(0).Right(0).Bottom(0).Left(0).
			OnClick(opts.onClose)
		navIdx := ui.Local(backdrop, "qc-nav-idx", func() int { return 0 })
		if *navIdx < 0 || *navIdx >= len(actions) {
			*navIdx = 0
		}

		nav := design.MenuNav{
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
			OnClose: opts.onClose,
			OnSubmenu: func(idx int) {
				if hasTemplates && idx == tplIdx {
					openTplSub()
					a.st.Invalidate()
				}
			},
		}
		if tplSubOpen {
			nav = design.MenuNav{
				OnClose: func() {
					a.closeNoteTemplateMenus()
					a.st.Invalidate()
				},
				OnParentMenu: func() {
					a.closeNoteTemplateMenus()
					a.st.Invalidate()
				},
				KeepFocus: true,
			}
		}

		pop := design.NewPopover(opts.popoverID).
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			MenuNav(nav).
			Render(c, func(c *ui.Context) {
				// Primary borderless highlighted row: New Note (⌘N / Enter), aligned to the exact MenuItem axis.
				noteBtn := ui.ButtonBase(c.Key(opts.prefix+"-note")).
					Label("New Note").
					Margin(0, pad, 2, pad).
					Height(34).
					Padding(0, g.MenuRowPx).
					Gap(g.MenuGap).
					Radius(rowR).
					Row().
					AlignItems(ui.Center).
					Justify(ui.Start).
					Shrink(0).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(actions[noteIdx])

				accent := design.ColorBrandAccent()
				if noteBtn.Hovered() {
					hoverAlpha := float32(0.18)
					if theme.Dark() {
						hoverAlpha = 0.29
					}
					noteBtn.Background(design.Alpha(accent, hoverAlpha))
				} else if *navIdx == noteIdx {
					noteBtn.Background(design.ColorBrandAccentSoft())
				} else {
					noteBtn.Background(design.Alpha(accent, 0.08))
				}
				shortcutFg := design.Alpha(design.ColorForeground(), 0.62)
				if theme.Dark() {
					shortcutFg = design.Alpha(design.ColorForeground(), 0.70)
				}
				noteBtn.Children(func() {
					design.Icon(c, "file-plus", 16, accent)
					ui.Text(c, "New Note").
						SingleLine().
						Grow(1).
						MinWidth(0).
						Font(theme.UIFamily()).
						FontSize(g.Text).
						FontWeight(600).
						FixedLineHeight(design.TextSMLine).
						TextColor(design.ColorForeground())
					ui.Text(c, design.FormatShortcut("⌘N")).
						SingleLine().
						Shrink(0).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FixedLineHeight(design.TextXSLine).
						TextColor(shortcutFg)
				})

				design.MenuSeparator(c)

				// Quiet native vertical menu rows (no nested boxes, no repeated "New " prefix).
				if opts.showFolder {
					design.NewMenuItem(opts.prefix + "-folder").
						Icon("folder-plus").
						Label("Folder").
						Selected(*navIdx == folderIdx).
						OnClick(actions[folderIdx]).
						Render(c)
				}
				design.NewMenuItem(opts.prefix + "-wb").
					Icon("board").
					Label("Canvas").
					Selected(*navIdx == wbIdx).
					OnClick(actions[wbIdx]).
					Render(c)
				design.NewMenuItem(opts.prefix + "-col").
					Icon("layers").
					Label("Collection").
					Selected(*navIdx == colIdx).
					OnClick(actions[colIdx]).
					Render(c)

				// Progressive disclosure: only surface "From template" when saved note templates exist.
				if hasTemplates {
					design.MenuSeparator(c)
					var tplClicked bool
					tplRow := design.NewMenuItem(opts.prefix + "-from-tpl").
						Icon("template").
						Label("From template").
						Submenu(true).
						Selected(*navIdx == tplIdx).
						Open(tplSubOpen).
						KeepFocus().
						OnClick(func() {
							tplClicked = true
						}).
						Render(c)
					a.noteTplSubRect = tplRow.Bounds()
					a.bindSubmenuHoverAndClick(tplRow, opts.prefix+"-tpl", tplClicked, tplSubOpen, openTplSub, func() {
						a.closeNoteTemplateMenus()
					})
				}
			})
		pop.Absolute().
			Left(left).
			Top(top)

		if tplSubOpen {
			a.renderNoteTemplatesSubmenuPopover(c, snap, left, design.MenuWSM)
		}
	})
}

func (a *App) renderFolderContextMenuBody(c *ui.Context, opts folderMenuOpts) {
	fid := opts.folderID
	design.NewMenuItem(opts.prefix + "-note").
		Icon("file-plus").
		Label("New Note").
		OnClick(func() {
			opts.onClose()
			id := fid
			a.CreateNoteAndOpen(&id)
		}).
		Render(c)

	moreOpen := a.folderMoreSubOpen && a.folderMoreSubSource == opts.source && a.folderMoreSubFolderID == fid
	var moreClicked bool
	moreRow := design.NewMenuItem(opts.prefix + "-more").
		Icon("plus").
		Label("More").
		Submenu(true).
		Open(moreOpen).
		KeepFocus().
		OnClick(func() {
			moreClicked = true
		}).
		Render(c)
	a.folderMoreSubRect = moreRow.Bounds()
	a.bindSubmenuHoverAndClick(moreRow, opts.prefix+"-more", moreClicked, moreOpen, func() {
		a.folderMoreSubOpen = true
		a.folderMoreSubSource = opts.source
		a.folderMoreSubFolderID = fid
	}, func() {
		a.closeFolderMoreSubmenu()
	})

	design.MenuSeparator(c)
	renameItem := design.NewMenuItem(opts.prefix + "-rename").
		Icon("pencil").
		Label("Rename").
		OnClick(opts.onRename)
	if opts.showRenameShortcut {
		renameItem.Shortcut("F2")
	}
	renameItem.Render(c)
	design.NewMenuItem(opts.prefix + "-move").
		Icon("folder-input").
		Label("Move to…").
		OnClick(func() {
			opts.onClose()
			a.OpenMoveDialog(state.DocKindFolder, fid)
		}).
		Render(c)

	design.MenuSeparator(c)
	design.NewMenuItem(opts.prefix + "-hide").
		Icon("eye-off").
		Label("Hide").
		OnClick(func() {
			opts.onClose()
			a.HideFolder(fid)
		}).
		Render(c)
	design.NewMenuItem(opts.prefix + "-del").
		Icon("bin").
		Label("Move to Trash").
		Destructive(true).
		OnClick(func() {
			opts.onClose()
			a.DeleteFolderToTrash(fid)
		}).
		Render(c)
}

func (a *App) renderFolderMoreSubmenuPopover(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	parentLeft, parentW float32,
	anchorRect ui.Rect,
	folderID string,
	onClose func(),
) ui.Element {
	templates := snap.NoteTemplates
	estH := float32(16 + 3*int(design.MenuRowH))
	if len(templates) > 0 {
		estH += 36 + float32(len(templates)*int(design.MenuRowH))
	}
	if estH > 360 {
		estH = 360
	}
	subLeft, subTop := placeFloatingSubmenu(c, parentLeft, parentW, anchorRect, design.MenuWSM, estH)
	_, winH := c.Size()
	fitH := float32(360)
	if winH > 0 {
		if avail := winH - subTop - 12; avail > 120 && avail < fitH {
			fitH = avail
		}
	}

	pop := design.NewPopover("folder-more-submenu").
		Menu().
		Width(design.MenuWSM).
		Fit(fitH).
		Render(c, func(c *ui.Context) {
			design.NewMenuItem("fm-sub").
				Icon("folder-plus").
				Label("Subfolder").
				OnClick(func() {
					onClose()
					id := folderID
					a.BeginCreateFolder(&id)
				}).
				Render(c)
			design.NewMenuItem("fm-wb").
				Icon("board").
				Label("Canvas").
				OnClick(func() {
					onClose()
					id := folderID
					a.CreateWhiteboardAndOpen(&id)
				}).
				Render(c)
			design.NewMenuItem("fm-col").
				Icon("layers").
				Label("Collection").
				OnClick(func() {
					onClose()
					id := folderID
					a.OpenCreateCollectionDialog(&id)
				}).
				Render(c)

			if len(templates) > 0 {
				design.MenuSeparator(c)
				design.MenuLabel(c, "Templates")
				for _, t := range templates {
					tpl := t
					tplName := strings.TrimSpace(tpl.Name)
					if tplName == "" {
						tplName = "Untitled"
					}
					design.NewMenuItem("fm-tpl-" + tpl.ID).
						Icon("template").
						Label(tplName).
						OnClick(func() {
							onClose()
							id := folderID
							a.InstantiateNoteTemplateAndOpen(tpl.ID, &id)
						}).
						Render(c)
				}
			}
		})
	pop.Absolute().Left(subLeft).Top(subTop)
	return pop
}
