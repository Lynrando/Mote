package shell

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/syncfolder"
	"github.com/Lynrando/Mote/internal/theme"
)

const (
	sbRightRailW float32 = 24
	sbCrispIcon  float32 = 14.5
)

// applySidebarRowStyle styles active and hovered sidebar navigation rows distinctly
// per surface preset: floating luminous white pill in Apple Glass Light, frosted
// highlight in Glass Dark, and understated warm wash in Crafted Minimal.
func applySidebarRowStyle(c *ui.Context, el ui.Element, active, hovered bool) {
	isGlassLight := theme.IsGlassSurface() && !theme.Dark()
	if isGlassLight {
		// Reserve constant 0.5pt border at rest so activating a row causes 0.0pt text shift
		// and animate shadows smoothly alongside fill/border colors.
		el.Border(0.5, ui.Transparent).
			Transition(design.WithMotion(c, design.TransitionCardHover()))
	} else {
		el.Transition(design.WithMotion(c, design.TransitionColors()))
	}
	if active {
		el.Background(design.ColorSidebarActivePill())
		if isGlassLight {
			el.Border(0.5, design.ColorCardBorder())
			design.ApplyShadows(el, design.ShadowXs())
		}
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

func (a *App) renderSidebar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
	openProgress float32,
) {
	isGlass := theme.IsGlassSurface()
	sb := ui.Column(c).Key("mote-sidebar").
		Width(a.sidebarWidth).
		Shrink(0).
		FillHeight()
	if !a.sidebarResizing {
		sb.Transition(design.WithMotion(c, design.TransitionCardHover()))
	}
	if openProgress < 1 {
		sb.Translate(-12*(1-openProgress), 0).Opacity(min(1, openProgress*1.65))
	}

	if isGlass {
		// Standalone floating 18pt frosted glass island (matching approved Apple Glass spec).
		sb.Radius(18).
			Background(design.ColorSurfaceIslandSidebar()).
			Border(0.75, design.ColorSurfaceIslandRim()).
			Clip()
		design.ApplyShadows(sb, design.ShadowIsland())
	} else {
		sb.Background(design.ColorSurfaceSidebar()).
			BorderWidth(0, 0.5, 0, 0).
			BorderColor(design.ColorSurfaceRim())
	}

	leftInset := trafficLightsInset(c)
	if isGlass && leftInset > 10 {
		leftInset -= 10
	}
	metrics := a.layoutMetrics()

	sb.Children(func() {
		// 1. Top 48pt header row (clear of macOS traffic lights): draggable gap + single sidebar collapse toggle.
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
				Icon("sidebar").
				OnWash().
				OnClick(func() { a.ToggleSidebar() }).
				Render(c).
				Label("Collapse sidebar")
			design.TooltipBelow(c, collapseBtn, "Collapse sidebar (⌘\\)")
		})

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
		})

		// 3. Scrollable Favorites (shown only when >= 1 favorited item exists) + unified Workspace tree.
		sc := ui.Scroll(c).Key("sb-tree-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth()
		design.ApplyScrollbar(sc, 0)
		sc.Children(func() {
			ui.Column(c).Key("sb-tree-list").
				FillWidth().
				Padding(2, SBX, 10, SBX).
				Gap(SBRowGap).
				Children(func() {
					idx := a.workspaceIdx(snap)
					ui.Column(c).Key("sb-tree-top-sections").FillWidth().Gap(0).Children(func() {
						a.renderSidebarFavoritesSection(c, idx.favDocs, target, showingFavorites)
						a.renderSidebarDocsHeader(c, prefs, showingWorkspaceAll)
					})
					a.renderSidebarTree(c, snap, prefs, idx.tree, idx.unifiedDocs, target)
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
	row := ui.ButtonBase(c.Key("sb-search-trigger")).
		Label("Quick search").
		FillWidth().
		Height(30).
		Padding(0, 8, 0, 8).
		Margin(0, 0, 4, 0).
		Radius(SBRowR).
		Row().
		Gap(7).
		AlignItems(ui.Center).
		Background(design.ColorSurfaceSubtle()).
		Border(0.5, design.ColorSurfaceRim()).
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() { a.OpenCommandSearch() })
	row.Transition(design.WithMotion(c, design.TransitionColors()))
	if row.Hovered() {
		row.Background(design.ColorWashHover())
	}
	row.Children(func() {
		design.Icon(c, "search", 13.5, theme.IconMuted())
		ui.Text(c, "Search…").
			SingleLine().
			Grow(1).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(theme.UIFont() - 0.5).
			TextColor(theme.SidebarSection())
		ui.Text(c, "⌘K").
			SingleLine().
			Shrink(0).
			Font(theme.UIFamily()).
			FontSize(10.5).
			FontWeight(500).
			TextColor(theme.SidebarSection())
	})
	// Attach tooltip below the search bar so macOS window traffic lights above never occlude it.
	design.TooltipBelow(c, row, "Quick search (⌘K)")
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
				FontSize(11).
				TextColor(theme.SidebarSection())
		}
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
	favSlot := ui.Box(c).Key("sb-favorites-slot").FillWidth().Shrink(0)
	lastFavDocs := ui.Local(favSlot, "docs", func() []state.DocItem { return nil })
	if len(pinnedDocs) > 0 {
		copied := make([]state.DocItem, len(pinnedDocs))
		copy(copied, pinnedDocs)
		state.SortUnifiedDocs(copied, state.SortModeUpdated, nil)
		*lastFavDocs = copied
	}
	favSlot.Children(func() {
		design.Disclosure(c, "sb-favorites-section", len(pinnedDocs) > 0, func() {
			favDocs := *lastFavDocs
			ui.Column(c).FillWidth().Padding(10, 0, 0, 0).Gap(SBRowGap).Children(func() {
				hdr := ui.ButtonBase(c.Key("sb-favorites-header")).
					Label("Favorites").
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

			for _, doc := range favDocs {
				d := doc
				active := (d.Kind == state.DocKindNote && a.route == RouteNote && target.ID == d.ID) ||
					(d.Kind == state.DocKindWhiteboard && a.route == RouteWhiteboard && target.ID == d.ID)
				title := d.DisplayTitle()

				row := ui.Row(c).Key("sb-fav-"+string(d.Kind)+"-"+d.ID).
					Role(ui.RoleListItem).
					Label(title).
					FillWidth().
					Height(SBRowH).
					Padding(0, 6, 0, 8).
					Gap(7).
					Radius(SBRowR).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer)
				if active {
					row.Current(ui.CurrentPage)
				}
				applySidebarRowStyle(c, row, active, row.Hovered())

				fg := theme.SidebarText()
				iconCol := theme.IconMuted()
				weight := 400
				if active {
					fg = theme.SidebarTextOn()
					iconCol = theme.IconColor()
					weight = 500
				}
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
					ui.Row(c).Size(16, 16).Center().Shrink(0).Children(func() {
						design.Icon(c, "star", 11, favoriteStarColor())
					})
				})
					if row.Clicked() {
						if d.Kind == state.DocKindWhiteboard {
							a.OpenWhiteboard(d.ID)
						} else {
							a.OpenNote(d.ID)
						}
					}
				}
			})
		})
	})
}

func (a *App) renderSidebarFooterRow(c *ui.Context, snap state.WorkspaceSnapshot) {
	settingsActive := a.route == RouteSettings && normalizeSettingsSectionKey(a.SettingsSection()) != settingsSecTrash
	trashActive := a.route == RouteSettings && normalizeSettingsSectionKey(a.SettingsSection()) == settingsSecTrash
	syncSt := a.SyncStatus()
	hasSyncErr := syncSt.Enabled && syncSt.State == syncfolder.StateError
	hasSyncLocked := syncSt.Enabled && (syncSt.State == syncfolder.StateLocked || syncSt.Locked)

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
				OnClick(func() { a.OpenSettings() })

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
					errBg := theme.RGBF(239, 68, 68, 0.14)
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
				} else if badge := a.sidebarUpdateBadge(); badge != "" {
					ui.Row(c).Key("sb-settings-update-badge").
						Shrink(0).
						Padding(1, 6).
						Radius(design.RadiusPill).
						Background(design.ColorBrandAccentSoft()).
						Center().
						Children(func() {
							ui.Text(c, badge).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(design.ColorBrandAccent())
						})
				}
			})

			trashBtn := ui.ButtonBase(c.Key("sb-trash-btn")).
				Label("Trash").
				Tooltip(trashTip).
				Size(28, SBRowH).
				Radius(SBRowR).
				Center().
				Shrink(0).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() { a.OpenSettingsSection(settingsSecTrash) })

			applySidebarRowStyle(c, trashBtn, trashActive, trashBtn.Hovered())
			trashIconCol := theme.IconColor()
			if trashActive {
				trashIconCol = theme.SidebarTextOn()
			}
			trashBtn.Children(func() {
				design.Icon(c, "bin", sbCrispIcon, trashIconCol)
			})
		})
}

func (a *App) renderSidebarResizer(c *ui.Context) {
	winW, _ := c.Size()
	resizerLeft := a.sidebarWidth - 6
	if theme.IsGlassSurface() {
		resizerLeft = a.sidebarWidth + 8
	}
	handle := ui.Box(c).Key("sb-resizer").
		Absolute().
		Top(0).
		Bottom(0).
		Left(resizerLeft).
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
			wDrop.Children(func() {
				cDrop := ui.Box(c).Key(prefix + "-cdrop").FillWidth().Radius(SBRowR)
				if p, ok := ui.DragOver[state.DragCollectionPayload](cDrop); ok && p.DatabaseID != "" {
					over = true
				}
				if p, ok := ui.Drop[state.DragCollectionPayload](cDrop); ok && p.DatabaseID != "" {
					a.MoveCollectionToFolder(p.DatabaseID, nil)
				}
				if over {
					cDrop.Background(theme.SidebarDrop()).Border(1, theme.SidebarFieldEdge())
				} else {
					cDrop.Border(1, ui.Color{})
				}
				cDrop.Children(child)
			})
		})
	})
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

			// Collapse-all & Filter stay calm on hover; "+" stays gently visible at rest.
			collapseOpacity := float32(0)
			if hovered {
				collapseOpacity = 1
			}
			filterOpacity := float32(0)
			if hovered || a.sbFilterMenuOpen || filterActive {
				filterOpacity = 1
			}
			addOpacity := float32(0.6)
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
									Tooltip("Filter workspace").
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
									Label("Filter workspace")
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
									Tooltip("New Note, Canvas, Collection, or Folder").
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

func sidebarVisibleCollections(snap state.WorkspaceSnapshot, filter string) []model.Database {
	if filter == "note" || filter == "whiteboard" || filter == "favorites" {
		return nil
	}
	out := make([]model.Database, 0, len(snap.Databases))
	for _, db := range snap.Databases {
		if db.DeletedAt != nil {
			continue
		}
		if db.ID == model.DefaultDatabaseID && strings.TrimSpace(db.Name) == "" {
			continue
		}
		out = append(out, db)
	}
	return out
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

func countFilteredFolderItems(node *folderTreeNode, filteredDocs []state.DocItem, filteredCols []model.Database) int {
	if node == nil {
		return 0
	}
	total := 0
	for _, doc := range filteredDocs {
		if doc.FolderID != nil && *doc.FolderID == node.Info.ID {
			total++
		}
	}
	for _, db := range filteredCols {
		if db.FolderID != nil && *db.FolderID == node.Info.ID {
			total++
		}
	}
	for _, child := range node.Children {
		total += countFilteredFolderItems(child, filteredDocs, filteredCols)
	}
	return total
}

func (a *App) renderSidebarTree(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	tree workspaceTree,
	allDocs []state.DocItem,
	target state.NavTarget,
) {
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
	filteredAll := filterSidebarDocs(allDocs, a.sbTreeFilter)
	filteredCols := sidebarVisibleCollections(snap, a.sbTreeFilter)
	visibleCount := 0

	collectionsInFolder := func(folderID string) []model.Database {
		var out []model.Database
		for _, db := range filteredCols {
			fid := ""
			if db.FolderID != nil {
				fid = strings.TrimSpace(*db.FolderID)
			}
			if fid == folderID {
				out = append(out, db)
			}
		}
		return out
	}

	var walkFolder func(node *folderTreeNode, depth int)
	walkFolder = func(node *folderTreeNode, depth int) {
		f := node.Info
		filteredCnt := countFilteredFolderItems(node, filteredAll, filteredCols)
		if filterActive && filteredCnt == 0 {
			// Auto-hide empty/non-matching folders when filtering is active.
			return
		}
		visibleCount++
		openVal := a.folderOpen[f.ID]
		if filterActive && filteredCnt > 0 {
			openVal = true
		}
		isActive := a.route != RouteSettings && a.route != RouteHidden && target.Kind == state.NavFolder && target.ID == f.ID
		renaming := a.inlineRenameKind == rowMenuFolder && a.inlineRenameID == f.ID

		ui.Column(c).Key("sb-fnode-" + f.ID).FillWidth().Gap(0).Children(func() {
			// Drop target for dragging folders, notes, or whiteboards into this folder.
			fDrop := ui.Box(c).Key("sb-fdrop-f-" + f.ID).FillWidth().Radius(SBRowR)
		over := false
		if p, ok := ui.DragOver[state.DragFolderPayload](fDrop); ok && p.FolderID != "" && !folderSelfAndDescendants(snap.Folders, p.FolderID)[f.ID] {
			over = true
		}
		if p, ok := ui.Drop[state.DragFolderPayload](fDrop); ok && p.FolderID != "" && !folderSelfAndDescendants(snap.Folders, p.FolderID)[f.ID] {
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
				wDrop.Children(func() {
					cDrop := ui.Box(c).Key("sb-fdrop-c-" + f.ID).FillWidth().Radius(SBRowR)
					if p, ok := ui.DragOver[state.DragCollectionPayload](cDrop); ok && p.DatabaseID != "" {
						over = true
					}
					if p, ok := ui.Drop[state.DragCollectionPayload](cDrop); ok && p.DatabaseID != "" {
						id := f.ID
						a.MoveCollectionToFolder(p.DatabaseID, &id)
					}
					if over {
						cDrop.Background(theme.SidebarDrop()).Border(1, theme.SidebarFieldEdge())
					} else {
						cDrop.Border(1, ui.Color{})
					}

					cDrop.Children(func() {
					indent := 6 + float32(depth)*SBIndent
					row := ui.Row(c).Key("sb-folder-" + f.ID).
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
					}

					hovered := row.Hovered()
					menuOpen := a.rowMenuKind == rowMenuFolder && a.rowMenuID == f.ID
					applySidebarRowStyle(c, row, isActive, hovered || menuOpen)

					var childAction bool
					row.Children(func() {
						// Expand/collapse chevron with smooth 0° -> 90° rotation
						chev := ui.ButtonBase(c.Key("sb-ftog-" + f.ID)).
							Label("Toggle folder").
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
							a.folderOpen[f.ID] = !openVal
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
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(theme.UIFont()).
								FontWeight(weight).
								FixedLineHeight(20).
								TextColor(fg)

							// Fixed 24pt right rail: count at rest, "..." crossfades in exact same slot on hover.
							ui.Box(c).Key("sb-frail-" + f.ID).Size(sbRightRailW, sbRightRailW).Shrink(0).Children(func() {
								if hovered || menuOpen {
									ui.Box(c).Key("sb-fmore-slot-" + f.ID).
										Absolute().Fill().Center().
										Transition(design.WithMotion(c, design.TransitionOpacity())).
										Children(func() {
											var moreBtn ui.Element
											moreBtn = design.GhostButton("sb-fmore-" + f.ID).
												Size(design.ButtonXs).
												Width(sbRightRailW).
												Height(sbRightRailW).
												OnWash().
												Icon("ellipsis").
												Selected(menuOpen).
												OnClick(func() {
													childAction = true
													a.openSidebarRowMenu(rowMenuFolder, f.ID, f.Name, false, f.ParentID != nil && *f.ParentID != "", moreBtn.Bounds())
												}).
												Render(c).
												Label("Folder actions")
										})
								} else if filteredCnt > 0 {
									ui.Box(c).Key("sb-fcnt-slot-" + f.ID).
										Absolute().Fill().Center().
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
						}
					})

					if row.RightClicked() {
						a.openSidebarRowMenu(rowMenuFolder, f.ID, f.Name, false, f.ParentID != nil && *f.ParentID != "", row.Bounds())
					} else if !childAction && !renaming && row.Clicked() {
						if isActive {
							a.folderOpen[f.ID] = !openVal
							a.persistExpandedFolders()
						} else {
							a.OpenFolder(f.ID)
						}
					}
					})
				})
			})
		})

			visibleChildFolders := node.Children
			if filterActive && len(node.Children) > 0 {
				visibleChildFolders = make([]*folderTreeNode, 0, len(node.Children))
				for _, child := range node.Children {
					if countFilteredFolderItems(child, filteredAll, filteredCols) > 0 {
						visibleChildFolders = append(visibleChildFolders, child)
					}
				}
			}
			folderCols := collectionsInFolder(f.ID)
			folderDocs := unifiedDocsInFolder(filteredAll, f.ID, sortMode, prefs.ManualOrder)
			hasVisibleChildren := len(visibleChildFolders) > 0 || len(folderCols) > 0 || len(folderDocs) > 0

			// Keep empty folders at exact 0pt child height when expanded (no phantom SBRowGap padding shift).
			design.Disclosure(c, "sb-fsub-"+f.ID, openVal && hasVisibleChildren, func() {
				if !hasVisibleChildren {
					return
				}
				ui.Column(c).
					FillWidth().
					Padding(SBRowGap, 0, 0, 0).
					Gap(SBRowGap).
					Children(func() {
						for _, child := range visibleChildFolders {
							walkFolder(child, depth+1)
						}
						for _, db := range folderCols {
							a.renderSidebarCollectionRow(c, snap, db, depth+1, a.route != RouteSettings && a.route != RouteHidden && target.Kind == state.NavDatabase && target.ID == db.ID)
						}
						for _, doc := range folderDocs {
							a.renderSidebarDocRow(c, "sb-fdoc-"+string(doc.Kind)+"-"+doc.ID, doc, depth+1, a.route != RouteSettings && a.route != RouteHidden && target.Equal(doc.NavTarget()))
						}
					})
			})
		})
	}

	for _, rootF := range tree.RootFolders {
		walkFolder(rootF, 0)
	}

	// Root-level Collections, Notes, and Whiteboards coexist calmly in the unified Workspace tree.
	rootCols := collectionsInFolder("")
	for _, db := range rootCols {
		visibleCount++
		a.renderSidebarCollectionRow(c, snap, db, 0, a.route != RouteSettings && a.route != RouteHidden && target.Kind == state.NavDatabase && target.ID == db.ID)
	}

	rootDocs := unifiedDocsInFolder(filteredAll, "", sortMode, prefs.ManualOrder)
	for _, doc := range rootDocs {
		visibleCount++
		a.renderSidebarDocRow(c, "sb-rdoc-"+string(doc.Kind)+"-"+doc.ID, doc, 0, a.route != RouteSettings && a.route != RouteHidden && target.Equal(doc.NavTarget()))
	}

	if visibleCount == 0 {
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
	}
}

func (a *App) renderSidebarCollectionRow(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	depth int,
	active bool,
) {
	title := strings.TrimSpace(db.Name)
	if title == "" {
		title = "Untitled"
	}
	renaming := !a.inlineRenameFromHome && a.inlineRenameKind == rowMenuCollection && a.inlineRenameID == db.ID
	indent := 6 + float32(depth)*SBIndent
	hasFolder := db.FolderID != nil && strings.TrimSpace(*db.FolderID) != ""

	row := ui.Row(c).Key("sb-col-" + db.ID).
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
			ui.Box(c).Key("sb-crail-" + db.ID).Size(sbRightRailW, sbRightRailW).Shrink(0).Children(func() {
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
								Selected(menuOpen).
								OnClick(func() {
									childAction = true
									a.openSidebarRowMenu(rowMenuCollection, db.ID, title, false, hasFolder, moreBtn.Bounds())
								}).
								Render(c).
								Label("Collection actions")
						})
				} else {
					cnt := a.workspaceIdx(snap).colRowCounts[db.ID]
					ui.Box(c).Key("sb-ccnt-slot-" + db.ID).
						Absolute().Fill().Center().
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
		a.OpenCollection(db.ID)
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
						Selected(menuOpen).
						OnClick(func() {
							childAction = true
							a.openSidebarRowMenu(targetKind, doc.ID, title, doc.Pinned, hasFolder, moreBtn.Bounds())
						}).
						Render(c).
						Label("Document actions")
				} else if doc.Pinned {
					ui.Row(c).Key(key + ":fav").Label("Favorited").Center().Children(func() {
						design.Icon(c, "star", 12, favoriteStarColor())
					})
				}
			})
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
	// Ensure the renamed item's ancestor folders are expanded and incompatible sidebar filters
	// don't hide the inline rename input.
	snap := a.st.Snapshot()
	expandAncestors := func(folderID *string) {
		if folderID == nil || strings.TrimSpace(*folderID) == "" {
			return
		}
		for _, anc := range folderBreadcrumbChain(snap.Folders, strings.TrimSpace(*folderID)) {
			a.folderOpen[anc.ID] = true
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

func (a *App) renderSidebarInlineRenameInput(c *ui.Context, id string) {
	wantFocus := a.inlineRenameFocus
	if wantFocus {
		a.inlineRenameFocus = false
	}
	canceled := false
	submitted := false
	var inp ui.Element
	fieldEl := design.NewField(id).
		Size(design.FieldSm).
		Render(c, func(c *ui.Context) {
			g := design.GeoOf()
			inp = ui.TextInputBase(c.Key(id+":input"), &a.inlineRenameText).
				Label("Enter name…").
				Grow(1).
				FillHeight().
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(g.Text).
				TextColor(design.ColorForeground()).
				Placeholder("Enter name…").
				PlaceholderColor(design.ColorFieldPlaceholder()).
				CaretColor(theme.Caret()).
				SelectionColor(theme.Selection()).
				FocusRing(false).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape {
						canceled = true
						k.SetText("")
						a.cancelInlineRename()
						return true
					}
					return false
				}).
				OnSubmit(func() {
					submitted = true
					a.commitInlineRename()
				})
			inp.Bind(&a.inlineRenameHandle)
			if wantFocus {
				design.FocusSelectAll(c, &a.inlineRenameHandle, inp)
			}
		})
	fieldEl.Grow(1).MinWidth(40).Height(24)
	design.AttachFieldFocus(fieldEl, inp)
	if !canceled && !submitted {
		if inp.Shortcut(0, ui.KeyEscape) {
			a.cancelInlineRename()
		} else if !wantFocus && inp.FocusLeft() {
			a.commitInlineRename()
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

	// 2. Unified "+" Create Popover Menu (New Note / New from template / New Canvas / New Collection / New Folder / Import)
	if a.sbAddMenuOpen {
		curFolder := a.activeContextFolderID()
		left, top, fitH, _ := placePopover(c, a.sbAddMenuRect, design.AlignStart, design.MenuWSM, 252, 340)
		ui.Overlay(c, func() {
			ui.Box(c).Key("sb-add-backdrop").
				Absolute().Top(0).Right(0).Bottom(0).Left(0).
				OnClick(func() {
					a.sbAddMenuOpen = false
					a.closeNoteTemplateMenus()
				})

			design.NewPopover("sb-add-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				Render(c, func(c *ui.Context) {
					design.NewMenuItem("sba-note").Icon("file-plus").Label("New Note").Shortcut("⌘N").OnClick(func() {
						a.sbAddMenuOpen = false
						a.closeNoteTemplateMenus()
						a.CreateNoteAndOpen(curFolder)
					}).Render(c)
					tplSubOpen := a.noteTplSubOpen && a.noteTplSubSource == "sb"
					tplRow := design.NewMenuItem("sba-from-tpl").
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
								a.noteTplSubSource = "sb"
								a.noteTplSubFolderID = curFolder
								a.noteTplActionID = ""
								a.noteTplActionRect = ui.Rect{}
							}
							a.st.Invalidate()
						}).
						Render(c)
					a.noteTplSubRect = tplRow.Bounds()
					design.NewMenuItem("sba-wb").Icon("board").Label("New Canvas").OnClick(func() {
						a.sbAddMenuOpen = false
						a.closeNoteTemplateMenus()
						a.CreateWhiteboardAndOpen(curFolder)
					}).Render(c)
					design.NewMenuItem("sba-col").Icon("layers").Label("New Collection").OnClick(func() {
						a.sbAddMenuOpen = false
						a.closeNoteTemplateMenus()
						a.OpenCreateCollectionDialog(curFolder)
					}).Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem("sba-folder").Icon("folder-plus").Label("New Folder").OnClick(func() {
						a.sbAddMenuOpen = false
						a.closeNoteTemplateMenus()
						a.OpenCreateFolderDialog(curFolder)
					}).Render(c)
					design.NewMenuItem("sba-import").Icon("folder-input").Label("Import").OnClick(func() {
						a.sbAddMenuOpen = false
						a.closeNoteTemplateMenus()
						a.TriggerImport()
					}).Render(c)
				}).
				Absolute().
				Left(left).
				Top(top)

			if a.noteTplSubOpen && a.noteTplSubSource == "sb" {
				a.renderNoteTemplatesSubmenuPopover(c, snap, left, design.MenuWSM)
			}
		})
	}

	// 3. Per-row "…" Popover Menu
	if a.rowMenuKind != rowMenuNone && a.rowMenuID != "" {
		kind := a.rowMenuKind
		id := a.rowMenuID
		title := a.rowMenuTitle
		pinned := a.rowMenuPinned
		hasParent := a.rowMenuHasParent
		left, top, fitH, _ := placePopover(c, a.rowMenuAnchorRect, design.AlignStart, design.MenuWSM, 288, 410)
		ui.Overlay(c, func() {
			ui.Box(c).Key("sb-row-backdrop").
				Absolute().Top(0).Right(0).Bottom(0).Left(0).
				OnClick(func() {
					a.rowMenuKind = rowMenuNone
					a.rowMenuID = ""
					a.closeNoteTemplateMenus()
				})

			design.NewPopover("sb-row-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				Render(c, func(c *ui.Context) {
					if kind == rowMenuFolder {
						design.NewMenuItem("rm-f-note").Icon("file-plus").Label("New Note").OnClick(func() {
							a.closeAllMenus()
							fid := id
							a.CreateNoteAndOpen(&fid)
						}).Render(c)
						tplSubOpen := a.noteTplSubOpen && a.noteTplSubSource == "folder"
						tplRow := design.NewMenuItem("rm-f-from-tpl").
							Icon("template").
							Label("New from template").
							Submenu(true).
							Open(tplSubOpen).
							KeepFocus().
							OnClick(func() {
								if tplSubOpen {
									a.closeNoteTemplateMenus()
								} else {
									fid := id
									a.noteTplSubOpen = true
									a.noteTplSubSource = "folder"
									a.noteTplSubFolderID = &fid
									a.noteTplActionID = ""
									a.noteTplActionRect = ui.Rect{}
								}
								a.st.Invalidate()
							}).
							Render(c)
						a.noteTplSubRect = tplRow.Bounds()
						design.NewMenuItem("rm-f-wb").Icon("board").Label("New Canvas").OnClick(func() {
							a.closeAllMenus()
							fid := id
							a.CreateWhiteboardAndOpen(&fid)
						}).Render(c)
						design.NewMenuItem("rm-f-col").Icon("layers").Label("New Collection").OnClick(func() {
							a.closeAllMenus()
							fid := id
							a.OpenCreateCollectionDialog(&fid)
						}).Render(c)
						design.NewMenuItem("rm-f-sub").Icon("folder-plus").Label("New Subfolder").OnClick(func() {
							a.closeAllMenus()
							fid := id
							a.OpenCreateFolderDialog(&fid)
						}).Render(c)
						design.MenuSeparator(c)
						design.NewMenuItem("rm-f-rename").Icon("pencil").Label("Rename").Shortcut("F2").OnClick(func() {
							a.startInlineRename(rowMenuFolder, id, title)
						}).Render(c)
						design.NewMenuItem("rm-f-move").Icon("folder-input").Label("Move to…").OnClick(func() {
							a.OpenMoveDialog(state.DocKindFolder, id)
						}).Render(c)
						if hasParent {
							design.NewMenuItem("rm-f-root").Icon("home").Label("Move to root").OnClick(func() {
								a.closeAllMenus()
								a.MoveFolderToParent(id, nil)
							}).Render(c)
						}
						design.MenuSeparator(c)
						design.NewMenuItem("rm-f-hide").Icon("eye-off").Label("Hide").OnClick(func() {
							a.closeAllMenus()
							a.HideFolder(id)
						}).Render(c)
						design.NewMenuItem("rm-f-del").Icon("bin").Label("Move to Trash").Destructive(true).OnClick(func() {
							a.closeAllMenus()
							a.DeleteFolderToTrash(id)
						}).Render(c)
						return
					}

					if kind == rowMenuCollection {
						design.NewMenuItem("rm-col-rename").Icon("pencil").Label("Rename").OnClick(func() {
							a.startInlineRename(rowMenuCollection, id, title)
						}).Render(c)
						design.NewMenuItem("rm-col-move").Icon("folder-input").Label("Move to…").OnClick(func() {
							a.OpenMoveDialog(state.DocKindCollection, id)
						}).Render(c)
						if hasParent {
							design.NewMenuItem("rm-col-root").Icon("home").Label("Move to root").OnClick(func() {
								a.closeAllMenus()
								a.MoveCollectionToFolder(id, nil)
							}).Render(c)
						}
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
							design.Icon(c, "star", 16, favoriteStarColor())
						})
					} else {
						favItem.Icon("star")
					}
					favItem.Render(c)
					design.NewMenuItem("rm-move").Icon("folder-input").Label("Move to…").OnClick(func() {
						a.OpenMoveDialog(docKind, id)
					}).Render(c)
					if hasParent {
						design.NewMenuItem("rm-move-root").Icon("home").Label("Move to root").OnClick(func() {
							a.closeAllMenus()
							if kind == rowMenuWhiteboard {
								a.MoveWhiteboardToFolder(id, nil)
							} else {
								a.MoveNoteToFolder(id, nil)
							}
						}).Render(c)
					}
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

			if kind == rowMenuFolder && a.noteTplSubOpen && a.noteTplSubSource == "folder" {
				a.renderNoteTemplatesSubmenuPopover(c, snap, left, design.MenuWSM)
			}
		})
	}
}
