package shell

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

const (
	settingsContentMaxW float32 = 780

	settingsSecAppear    = "appearance"
	settingsSecShortcuts = "shortcuts"
	settingsSecTrash     = "trash"
)

type settingsViewState struct {
	confirmEmptyTrash bool
}

var (
	settingsStateMu  sync.Mutex
	settingsStateMap = make(map[*App]*settingsViewState)
)

func (a *App) settingsUI() *settingsViewState {
	settingsStateMu.Lock()
	defer settingsStateMu.Unlock()
	st, ok := settingsStateMap[a]
	if !ok {
		st = &settingsViewState{}
		settingsStateMap[a] = st
	}
	return st
}

func (a *App) SetSurfaceMaterial(preset theme.SurfacePreset) {
	theme.SetSurface(preset)
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.SurfaceMaterial = string(preset)
	})
	a.st.Invalidate()
}

func normalizeSettingsSectionKey(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case settingsSecShortcuts:
		return settingsSecShortcuts
	case settingsSecTrash:
		return settingsSecTrash
	default:
		return settingsSecAppear
	}
}

// renderSettingsView renders the approved minimal 3-tab Settings view (Appearance / Shortcuts / Trash)
// inside the main workspace canvas — preserving the main workspace sidebar with zero legacy clutter.
func (a *App) renderSettingsView(c *ui.Context) {
	prefs := a.st.Prefs()
	snap := a.st.Snapshot()
	st := a.settingsUI()
	sec := normalizeSettingsSectionKey(a.SettingsSection())

	deletedDocs := state.BuildDeletedUnifiedDocs(snap)
	trashCount := len(deletedDocs) + len(snap.DeletedFolders)

	sc := ui.Scroll(c).Key("settings-scroll-" + sec).Fill()
	design.ApplyScrollbar(sc, 0)
	sc.Children(func() {
		ui.Column(c).Key("quiet-settings-root").
			FillWidth().
			AlignItems(ui.Center).
			Padding(20, 32, 48, 32).
			Children(func() {
				ui.Column(c).Key("settings-content").
					FillWidth().
					MaxWidth(settingsContentMaxW).
					Gap(24).
					Children(func() {
						// Header row: "Settings" (24pt bold) on left + 3 clean pill tabs on right
						ui.Row(c).Key("settings-header").
							FillWidth().
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Gap(16).
							Children(func() {
								ui.Text(c, "Settings").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(24).
									FontWeight(700).
									FixedLineHeight(30).
									TextColor(design.ColorForeground())

								type tabSpec struct {
									key   string
									label string
								}
								tabs := []tabSpec{
									{key: settingsSecAppear, label: "Appearance"},
									{key: settingsSecShortcuts, label: "Shortcuts"},
									{key: settingsSecTrash, label: "Trash"},
								}
								ui.Row(c).Key("settings-tabs").Gap(4).AlignItems(ui.Center).Children(func() {
									for _, tab := range tabs {
										t := tab
										active := sec == t.key
										btn := ui.ButtonBase(c.Key("settings-nav-"+t.key)).
											Label(t.label).
											Height(30).
											Padding(0, 14).
											Radius(design.RadiusPill).
											Row().
											Center().
											Gap(5).
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												st.confirmEmptyTrash = false
												a.SetSettingsSection(t.key)
											})
										fg := design.ColorMutedForeground()
										weight := 500
										if active {
											fg = design.ColorForeground()
											btn.Background(design.ColorSidebarActivePill())
											if theme.IsGlassSurface() && !theme.Dark() {
												btn.Border(0.5, design.ColorCardBorder())
												design.ApplyShadows(btn, design.ShadowXs())
											}
										} else if btn.Hovered() {
											fg = design.ColorForeground()
											btn.Background(design.ColorWashHover())
										}
										btn.Children(func() {
											ui.Text(c, t.label).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												FontWeight(weight).
												TextColor(fg)
											if t.key == settingsSecTrash && trashCount > 0 {
												ui.Text(c, fmt.Sprintf("%d", trashCount)).
													SingleLine().
													Font(theme.UIFamily()).
													FontSize(10.5).
													TextColor(design.ColorMutedForeground())
											}
										})
									}
								})
							})

						// Active Settings Card (1:1 to approved prototype)
						switch sec {
						case settingsSecShortcuts:
							a.renderSettingsShortcutsCard(c)
						case settingsSecTrash:
							a.renderSettingsTrashCard(c, snap, deletedDocs, st, trashCount)
						default:
							a.renderSettingsAppearanceCard(c, prefs)
						}
					})
			})
	})

	a.renderSettingsEmptyTrashDialog(c, snap, deletedDocs, st, trashCount)
}

func renderSettingsCardShell(c *ui.Context, id string, body func()) {
	card := ui.Column(c).Key(id).
		FillWidth().
		Radius(design.SurfaceRadiusCard()).
		Background(design.ColorSurfaceCard()).
		Border(0.75, design.ColorCardBorder()).
		Clip()
	design.ApplyShadows(card, design.ShadowCardRest())
	card.Children(func() {
		design.InRaised(body)
	})
}

func (a *App) renderSettingsAppearanceCard(c *ui.Context, prefs state.UIPrefs) {
	isGlass := theme.IsGlassSurface()
	isDark := theme.Dark()

	renderToggleSeg := func(id string, opts []struct {
		key   string
		label string
		on    bool
		click func()
	}) {
		trackR := design.SurfaceRadiusControl() + 3
		btnR := design.SurfaceRadiusControl()
		if isGlass {
			trackR = design.RadiusPill
			btnR = design.RadiusPill
		}
		ui.Row(c).Key(id).
			Padding(3).
			Gap(2).
			Radius(trackR).
			Background(design.ColorSurfaceSubtle()).
			AlignItems(ui.Center).
			Shrink(0).
			Children(func() {
				for _, o := range opts {
					opt := o
					btn := ui.ButtonBase(c.Key(opt.key)).
						Label(opt.label).
						Height(28).
						Padding(0, 12).
						Radius(btnR).
						Row().Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(opt.click)
					fg := design.ColorMutedForeground()
					weight := 400
					if opt.on {
						fg = design.ColorForeground()
						weight = 500
						btn.Background(design.ColorSidebarActivePill())
						if !theme.Dark() {
							btn.Border(0.5, design.ColorCardBorder())
							design.ApplyShadows(btn, design.ShadowXs())
						}
					} else if btn.Hovered() {
						fg = design.ColorForeground()
					}
					btn.Children(func() {
						ui.Text(c, opt.label).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(weight).
							TextColor(fg)
					})
				}
			})
	}

	renderSettingsCardShell(c, "settings-card-appearance", func() {
		// Row 1: Surface style (Apple Glass | Crafted Minimal)
		ui.Row(c).Key("settings-row-surface").
			FillWidth().
			Padding(16, 18).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(16).
			Children(func() {
				ui.Text(c, "Surface style").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13.5).
					FontWeight(500).
					TextColor(design.ColorForeground())

				renderToggleSeg("settings-surface-seg", []struct {
					key   string
					label string
					on    bool
					click func()
				}{
					{
						key:   "settings-surface-glass",
						label: "Apple Glass",
						on:    isGlass,
						click: func() { a.SetSurfaceMaterial(theme.SurfaceGlass) },
					},
					{
						key:   "settings-surface-minimal",
						label: "Crafted Minimal",
						on:    !isGlass,
						click: func() { a.SetSurfaceMaterial(theme.SurfaceMinimal) },
					},
				})
			})

		design.Separator(c)

		// Row 2: Theme (Light | Dark | System)
		sysMode := contracts.ParseThemeMode("system")
		curMode := contracts.ParseThemeMode(string(prefs.ThemeMode))
		ui.Row(c).Key("settings-row-theme").
			FillWidth().
			Padding(16, 18).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(16).
			Children(func() {
				ui.Text(c, "Theme").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13.5).
					FontWeight(500).
					TextColor(design.ColorForeground())

				renderToggleSeg("settings-theme-seg", []struct {
					key   string
					label string
					on    bool
					click func()
				}{
					{
						key:   "settings-theme-light",
						label: "Light",
						on:    curMode == contracts.ThemeLight || (curMode != contracts.ThemeDark && curMode != sysMode && !isDark),
						click: func() { a.SetThemeMode(contracts.ThemeLight) },
					},
					{
						key:   "settings-theme-dark",
						label: "Dark",
						on:    curMode == contracts.ThemeDark || (curMode != contracts.ThemeLight && curMode != sysMode && isDark),
						click: func() { a.SetThemeMode(contracts.ThemeDark) },
					},
					{
						key:   "settings-theme-system",
						label: "System",
						on:    curMode == sysMode,
						click: func() { a.SetThemeMode(sysMode) },
					},
				})
			})

		design.Separator(c)

		// Row 3: Page width (Standard | Wide | Full)
		curWidth := state.NormalizePageWidth(prefs.PageWidth)
		ui.Row(c).Key("settings-row-width").
			FillWidth().
			Padding(16, 18).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(16).
			Children(func() {
				ui.Text(c, "Page width").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13.5).
					FontWeight(500).
					TextColor(design.ColorForeground())

				renderToggleSeg("settings-width-seg", []struct {
					key   string
					label string
					on    bool
					click func()
				}{
					{
						key:   "settings-width-standard",
						label: "Standard",
						on:    curWidth == state.PageWidthStandard,
						click: func() { a.SetPageWidth(state.PageWidthStandard) },
					},
					{
						key:   "settings-width-wide",
						label: "Wide",
						on:    curWidth == state.PageWidthWide,
						click: func() { a.SetPageWidth(state.PageWidthWide) },
					},
					{
						key:   "settings-width-full",
						label: "Full",
						on:    curWidth == state.PageWidthFull,
						click: func() { a.SetPageWidth(state.PageWidthFull) },
					},
				})
			})

		design.Separator(c)

		// Row 4: Demo workspace ("Load demo")
		ui.Row(c).Key("settings-row-demo").
			FillWidth().
			Padding(16, 18).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(16).
			Children(func() {
				ui.Text(c, "Demo workspace").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13.5).
					FontWeight(500).
					TextColor(design.ColorForeground())

				design.OutlineButton("settings-load-demo").
					Size(design.ButtonSm).
					Label("Load demo").
					OnClick(func() {
						ops := a.st.NoteOps()
						if ops == nil {
							return
						}
						ctx := context.Background()
						if _, err := ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{}); err != nil {
							a.ToastError("Failed to load demo workspace", err.Error())
							return
						}
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.DemoSeeded = true
						})
						_ = a.st.Refresh(ctx)
						a.ToastSuccess("Demo workspace loaded")
					}).
					Render(c)
			})
	})
}

func (a *App) renderSettingsShortcutsCard(c *ui.Context) {
	items := []struct {
		label string
		kbd   string
	}{
		{"Global Quick Note", "⌥ Space"},
		{"Command Search", "⌘ K"},
		{"Find in Page", "⌘ F"},
		{"Toggle Sidebar", "⌘ \\"},
		{"Delete Selected Block", "Delete / ⌫"},
	}

	renderSettingsCardShell(c, "settings-card-shortcuts", func() {
		ui.Row(c).FillWidth().Padding(12, 18, 4, 18).Children(func() {
			ui.Text(c, "Navigation & Editing").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(600).
				TextColor(design.ColorMutedForeground())
		})
		for i, item := range items {
			if i > 0 {
				design.Separator(c)
			}
			ui.Row(c).Key(fmt.Sprintf("settings-sc-%d", i)).
				FillWidth().
				Padding(13, 18).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Gap(16).
				Children(func() {
					ui.Text(c, item.label).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(13).
						TextColor(design.ColorForeground())
					ui.Row(c).
						Padding(3, 8).
						Radius(6).
						Background(design.ColorSurfaceSubtle()).
						Children(func() {
							ui.Text(c, item.kbd).
								SingleLine().
								Font(theme.MonoFamily()).
								FontSize(11.5).
								TextColor(design.ColorMutedForeground())
						})
				})
		}
	})
}

func (a *App) renderSettingsTrashCard(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	deletedDocs []state.DocItem,
	st *settingsViewState,
	trashCount int,
) {
	renderSettingsCardShell(c, "settings-card-trash", func() {
		if trashCount == 0 {
			ui.Column(c).Key("settings-trash-empty").
				FillWidth().
				Padding(32, 18).
				Center().
				Children(func() {
					ui.Text(c, "Trash is empty").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground())
				})
			return
		}

		idx := 0
		for _, d := range deletedDocs {
			doc := d
			if idx > 0 {
				design.Separator(c)
			}
			idx++
			kindLabel := "Note"
			if doc.Kind == state.DocKindWhiteboard {
				kindLabel = "Canvas"
			}
			ui.Row(c).Key("settings-trash-doc-"+string(doc.Kind)+"-"+doc.ID).
				FillWidth().
				Padding(12, 18).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Gap(12).
				Children(func() {
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, doc.DisplayTitle()).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(13).
							FontWeight(500).
							TextColor(design.ColorForeground())
						sub := kindLabel
						if doc.UpdatedAt > 0 {
							sub = fmt.Sprintf("%s · Deleted %s", kindLabel, formatRelativeTime(doc.UpdatedAt))
						}
						ui.Text(c, sub).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(11).
							TextColor(design.ColorMutedForeground())
					})
					design.GhostButton("trash-restore-doc-"+doc.ID).
						Size(design.ButtonXs).
						Label("Restore").
						OnClick(func() {
							if doc.Kind == state.DocKindWhiteboard {
								a.RestoreWhiteboard(doc.ID)
							} else {
								a.RestoreNote(doc.ID)
							}
						}).
						Render(c)
				})
		}

		for _, f := range snap.DeletedFolders {
			fld := f
			if idx > 0 {
				design.Separator(c)
			}
			idx++
			ui.Row(c).Key("settings-trash-folder-"+fld.ID).
				FillWidth().
				Padding(12, 18).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Gap(12).
				Children(func() {
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, fld.Name).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(13).
							FontWeight(500).
							TextColor(design.ColorForeground())
						ui.Text(c, "Folder").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(11).
							TextColor(design.ColorMutedForeground())
					})
					design.GhostButton("trash-restore-folder-"+fld.ID).
						Size(design.ButtonXs).
						Label("Restore").
						OnClick(func() {
							a.RestoreFolder(fld.ID)
						}).
						Render(c)
				})
		}

		design.Separator(c)
		ui.Row(c).FillWidth().Padding(10, 18).Justify(ui.End).Children(func() {
			design.DestructiveButton("settings-empty-trash-btn").
				Size(design.ButtonXs).
				Label("Empty Trash").
				OnClick(func() {
					st.confirmEmptyTrash = true
				}).
				Render(c)
		})
	})
}

func (a *App) renderSettingsEmptyTrashDialog(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	deletedDocs []state.DocItem,
	st *settingsViewState,
	totalTrash int,
) {
	if !st.confirmEmptyTrash || totalTrash <= 0 {
		return
	}
	closeDlg := func() { st.confirmEmptyTrash = false }
	confirm := func() {
		st.confirmEmptyTrash = false
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		ctx := context.Background()
		for _, doc := range deletedDocs {
			if doc.Kind == state.DocKindWhiteboard {
				_, _ = ops.DeleteWhiteboard(ctx, doc.ID, true)
			} else {
				_, _ = ops.DeleteNote(ctx, doc.ID, true)
			}
		}
		for _, fld := range snap.DeletedFolders {
			_, _ = ops.DeleteFolder(ctx, fld.ID, true)
		}
		_ = a.st.Refresh(ctx)
		a.ToastSuccess("Trash emptied")
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "settings-empty-trash-scrim", closeDlg, func(c *ui.Context) {
			design.NewAlertDialog("settings-empty-trash-dlg").
				Title("Empty Trash?").
				Description(fmt.Sprintf("Permanently delete %s in Trash? This action cannot be undone.", formatItemCount(totalTrash))).
				OnEscape(closeDlg).
				OnEnter(confirm).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("settings-empty-cancel").
							Size(design.ButtonSm).
							Label("Cancel").
							OnClick(closeDlg).
							Render(c)
						design.DestructiveButton("settings-empty-confirm").
							Size(design.ButtonSm).
							Label("Delete permanently").
							OnClick(confirm).
							Render(c)
					})
				}).
				Render(c, nil)
		})
	})
}

func uiKeyToAcceleratorToken(key ui.Key) (string, bool) {
	switch {
	case key >= ui.KeyA && key <= ui.KeyZ:
		return string(rune('A' + (key - ui.KeyA))), true
	case key >= ui.Key0 && key <= ui.Key9:
		return string(rune('0' + (key - ui.Key0))), true
	case key >= ui.KeyF1 && key <= ui.KeyF12:
		return fmt.Sprintf("F%d", int(key-ui.KeyF1)+1), true
	}
	switch key {
	case ui.KeySpace:
		return "Space", true
	case ui.KeyEnter:
		return "Enter", true
	case ui.KeyTab:
		return "Tab", true
	case ui.KeyUp:
		return "Up", true
	case ui.KeyDown:
		return "Down", true
	case ui.KeyLeft:
		return "Left", true
	case ui.KeyRight:
		return "Right", true
	case ui.KeyMinus:
		return "-", true
	case ui.KeyEqual:
		return "=", true
	case ui.KeyComma:
		return ",", true
	case ui.KeyPeriod:
		return ".", true
	case ui.KeySlash:
		return "/", true
	case ui.KeySemicolon:
		return ";", true
	case ui.KeyQuote:
		return "'", true
	case ui.KeyBracketLeft:
		return "[", true
	case ui.KeyBracketRight:
		return "]", true
	case ui.KeyBackslash:
		return "\\", true
	case ui.KeyBackquote:
		return "`", true
	default:
		return "", false
	}
}
