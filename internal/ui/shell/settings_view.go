package shell

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/syncfolder"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	settingsContentMaxW float32 = 780

	settingsPreviewThumbH float32 = 104
	settingsPreviewCardR  float32 = 14
	settingsPreviewCardP  float32 = 6

	settingsSecAppear    = "appearance"
	settingsSecSyncData  = "sync_data"
	settingsSecShortcuts = "shortcuts"
	settingsSecCLIMCP    = "cli_mcp" // legacy alias routed to Sync & Data → Developer tools
	settingsSecTrash     = "trash"
)

type settingsViewState struct {
	confirmEmptyTrash bool
	hotkeyRecording   bool
	hotkeyNeedFocus   bool
	pendingHotkeySet  bool
	pendingHotkeyAcc  string
	hotkeyErr         string

	syncDirDraft     string
	syncDirErr       string
	editingSyncDir   bool
	syncDirFocus     bool
	pickSyncDirFn    func() (string, error)
	syncAuth         syncAuthForm
	syncMoreMenuOpen bool
	syncMoreMenuIdx  int
	syncMoreMenuRect ui.Rect
	devToolsExpanded bool
	lastRawSec       string

	scroll        ui.ScrollState
	viewportH     float32
	trashRowH     float32
	lastScrollSec string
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

// SetSettingsSyncDirPicker overrides the native directory picker used by Settings → Sync folder
// (primarily for deterministic headless testing).
func (a *App) SetSettingsSyncDirPicker(fn func() (string, error)) {
	st := a.settingsUI()
	settingsStateMu.Lock()
	st.pickSyncDirFn = fn
	settingsStateMu.Unlock()
}

// cancelSettingsInlineEdit cancels an active inline editor or shortcut recorder inside the
// currently visible Settings tab (for layered Esc dismissal before closing Settings).
func (a *App) cancelSettingsInlineEdit() bool {
	sec := normalizeSettingsSectionKey(a.SettingsSection())
	st := a.settingsUI()
	settingsStateMu.Lock()
	handled := false
	switch sec {
	case settingsSecSyncData:
		if st.syncMoreMenuOpen {
			st.syncMoreMenuOpen = false
			st.syncMoreMenuIdx = -1
			handled = true
		} else if st.syncAuth.Active() {
			st.syncAuth.Reset()
			handled = true
		} else if st.editingSyncDir {
			st.editingSyncDir = false
			st.syncDirFocus = false
			st.syncDirErr = ""
			handled = true
		}
	case settingsSecShortcuts:
		if st.hotkeyRecording {
			st.hotkeyRecording = false
			st.hotkeyNeedFocus = false
			st.hotkeyErr = ""
			handled = true
		}
	}
	settingsStateMu.Unlock()
	if handled && a.st != nil {
		a.st.Invalidate()
	}
	return handled
}

func (a *App) resetSettingsTransientUI() {
	st := a.settingsUI()
	settingsStateMu.Lock()
	st.hotkeyRecording = false
	st.hotkeyNeedFocus = false
	st.hotkeyErr = ""
	st.confirmEmptyTrash = false
	st.editingSyncDir = false
	st.syncDirFocus = false
	st.syncDirErr = ""
	st.syncMoreMenuOpen = false
	st.syncMoreMenuIdx = -1
	st.syncAuth.Reset()
	settingsStateMu.Unlock()
}

func (a *App) SetSurfaceMaterial(preset theme.SurfacePreset) {
	norm := theme.NormalizeSurface(string(preset))
	theme.SetSurface(norm)
	if err := a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.SurfaceMaterial = string(norm)
	}); err != nil {
		a.ToastError("Failed to save appearance setting", err.Error())
	}
	a.st.Invalidate()
}

// SetOpaqueWindow toggles Mote's accessible reduced-transparency solid window surface immediately.
func (a *App) SetOpaqueWindow(on bool) {
	theme.SetOpaqueWindow(on)
	if err := a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OpaqueWindow = on
	}); err != nil {
		a.ToastError("Failed to save appearance setting", err.Error())
	}
	a.st.Invalidate()
}

// SetUIFontScale applies and persists Mote's interface text scale ("small" | "default" | "large") immediately.
func (a *App) SetUIFontScale(scale string) {
	norm := state.NormalizeUIFontScale(scale)
	if norm == state.UIFontScaleDefault {
		theme.SetUIFontScale("")
	} else {
		theme.SetUIFontScale(norm)
	}
	if err := a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.UIFontScale = norm
	}); err != nil {
		a.ToastError("Failed to save text size", err.Error())
	}
	a.st.Invalidate()
}

// SetTypography applies and persists Mote's document reading typography preset ("feishu" | "craft") immediately.
func (a *App) SetTypography(preset contracts.TypographyPreset) {
	norm := contracts.ParseTypographyPreset(string(preset))
	if err := a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.Typography = norm
	}); err != nil {
		a.ToastError("Failed to save reading style", err.Error())
	}
	a.st.Invalidate()
}

// updateQuickNoteHotkeyQuiet persists a Quick Note hotkey patch without firing a duplicate Toast,
// for callers (Settings → Shortcuts and Onboarding Step 1) that already surface errors inline.
func (a *App) updateQuickNoteHotkeyQuiet(acc string) error {
	store := a.st.Settings()
	if store == nil {
		return nil
	}
	val := acc
	if _, err := store.Update(config.DesktopSettingsPatch{QuickNoteHotkey: &val}); err != nil {
		return err
	}
	a.SetGlobalHotkeyError("")
	_ = a.st.Refresh(context.Background())
	return nil
}

// RestoreDatabase restores a soft-deleted Collection from Trash.
func (a *App) RestoreDatabase(dbID string) {
	if strings.TrimSpace(dbID) == "" {
		return
	}
	if err := a.st.RestoreDatabase(context.Background(), dbID); err != nil {
		a.ToastError("Failed to restore collection", err.Error())
		return
	}
	a.ToastSuccess("Collection restored")
}

// PurgeDatabase permanently deletes a soft-deleted Collection and its records.
func (a *App) PurgeDatabase(dbID string) {
	if strings.TrimSpace(dbID) == "" {
		return
	}
	if err := a.st.PurgeDatabase(context.Background(), dbID); err != nil {
		a.ToastError("Failed to delete collection", err.Error())
		return
	}
	a.ToastSuccess("Collection permanently deleted")
}

func (a *App) purgeNotePermanent(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	if _, err := ops.DeleteNote(context.Background(), noteID, true); err != nil {
		a.ToastError("Failed to delete note", err.Error())
		return
	}
	a.pruneNotePageWidth(noteID)
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("Note permanently deleted")
}

func (a *App) purgeWhiteboardPermanent(wbID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(wbID) == "" {
		return
	}
	if _, err := ops.DeleteWhiteboard(context.Background(), wbID, true); err != nil {
		a.ToastError("Failed to delete canvas", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("Canvas permanently deleted")
}

func (a *App) purgeFolderPermanent(folderID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(folderID) == "" {
		return
	}
	if _, err := ops.DeleteFolder(context.Background(), folderID, true); err != nil {
		a.ToastError("Failed to delete folder", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("Folder permanently deleted")
}

func normalizeSettingsSectionKey(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case settingsSecSyncData, "sync", "data", "general", settingsSecCLIMCP, "cli", "mcp", "advanced":
		return settingsSecSyncData
	case settingsSecShortcuts:
		return settingsSecShortcuts
	case settingsSecTrash:
		return settingsSecTrash
	default:
		return settingsSecAppear
	}
}

func isLegacyCLIMCPSection(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case settingsSecCLIMCP, "cli", "mcp":
		return true
	default:
		return false
	}
}

func friendlySyncError(raw string) string {
	msg := strings.TrimSpace(raw)
	if msg == "" {
		return ""
	}
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "wrong passphrase"),
		strings.Contains(low, "invalid passphrase"),
		strings.Contains(low, "invalid recovery"),
		strings.Contains(low, "incorrect passphrase"),
		strings.Contains(low, "passphrase mismatch"),
		strings.Contains(low, "key slot") && strings.Contains(low, "decrypt"),
		strings.Contains(low, "cipher: message authentication failed"):
		return "Incorrect passphrase or recovery key. Check your entry and try again."
	case strings.Contains(low, "malformed passphrase key slot"),
		strings.Contains(low, "missing key_commitment"),
		strings.Contains(low, "missing vault_id"),
		strings.Contains(low, "invalid manifest.json"):
		return "This sync folder looks damaged or isn't a valid Mote sync folder."
	case strings.Contains(low, "chunk checksum mismatch"),
		strings.Contains(low, "partial download"),
		strings.Contains(low, "blob checksum or authentication mismatch"):
		return "Some sync files haven't finished downloading yet. Wait for cloud sync to finish, then retry."
	case strings.Contains(low, "authenticate/decrypt"):
		return "Couldn't decrypt synced data. Try unlocking again or verify your cloud folder finished syncing."
	case strings.Contains(low, "permission denied"):
		return "Mote doesn't have permission to read or write this folder."
	case strings.Contains(low, "no such file or directory"):
		return "Sync folder could not be found. Reconnect or choose a new location."
	default:
		return msg
	}
}

func defaultSyncDirPlaceholder() string {
	switch runtime.GOOS {
	case "darwin":
		return "~/Library/CloudStorage/GoogleDrive/Mote"
	case "windows":
		return `C:\Users\you\OneDrive\Mote`
	default:
		return "~/Sync/Mote"
	}
}

// renderSettingsView renders the 4-tab Settings view (Appearance / Sync & Data / Shortcuts / Trash)
// inside the main workspace canvas — preserving the main workspace sidebar with a direct Back button.
func (a *App) renderSettingsView(c *ui.Context) {
	a.mu.Lock()
	pendingSec := strings.TrimSpace(a.pendingSettingsSection)
	a.pendingSettingsSection = ""
	a.mu.Unlock()
	if pendingSec == "sync" || pendingSec == settingsSecSyncData {
		a.SetSettingsSection(settingsSecSyncData)
	} else if pendingSec != "" {
		a.SetSettingsSection(normalizeSettingsSectionKey(pendingSec))
	}

	prefs := a.st.Prefs()
	snap := a.st.Snapshot()
	st := a.settingsUI()
	rawSec := a.SettingsSection()
	sec := normalizeSettingsSectionKey(rawSec)
	settingsStateMu.Lock()
	if st.lastRawSec != rawSec {
		st.lastRawSec = rawSec
		if isLegacyCLIMCPSection(rawSec) {
			st.devToolsExpanded = true
		}
	}
	settingsStateMu.Unlock()
	syncSt := a.SyncStatus()
	syncHasError := syncSt.State == syncfolder.StateError
	syncHasWarning := (syncSt.Enabled && (syncSt.Locked || syncSt.State == syncfolder.StateLocked)) ||
		strings.TrimSpace(syncSt.PendingRecoveryKey) != ""
	updateAvailable := a.sidebarUpdateBadge() != ""
	syncNeedsAttention := syncHasError || syncHasWarning || updateAvailable
	syncBadgeCol := design.ColorBrandAccent()
	if syncHasError {
		syncBadgeCol = design.ColorDestructive()
	} else if syncHasWarning {
		_, _, syncBadgeCol = syncLockedColors()
	}

	trashCount := snap.TrashCount()
	var deletedDocs []state.DocItem
	if sec == settingsSecTrash {
		deletedDocs = a.workspaceIdx(snap).getDeletedDocs(snap)
	}

	if st.lastScrollSec != sec {
		st.lastScrollSec = sec
		st.scroll = ui.ScrollState{}
	}
	sc := ui.Scroll(c).Key("settings-scroll").TrackScroll(&st.scroll).Fill()
	if vh := sc.Bounds().H; vh > 0 {
		st.viewportH = vh
	} else if _, winH := c.Size(); winH > 0 {
		st.viewportH = max(320, winH-HeaderH)
	} else {
		st.viewportH = 680
	}
	design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
	sc.Children(func() {
		ui.Column(c).Key("mote-settings-root").
			FillWidth().
			AlignItems(ui.Center).
			Padding(HeaderH+26, 32, 36, 32).
			Children(func() {
				ui.Column(c).Key("settings-content").
					FillWidth().
					MaxWidth(settingsContentMaxW).
					Gap(18).
					Children(func() {
						// Header row: "Settings" (24pt bold) on left + clean pill tabs on right
						// (Topbar already provides the single "← Back > Settings" navigation pill.)
						// Fade smoothly 1:1 with scroll before the tab pill meets mote-topbar.
						settingsHdr := ui.Row(c).Key("settings-header").
							FillWidth().
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Gap(16)
						if st.scroll.Y > 2 {
							fade := max(float32(0), min(float32(1), 1-(st.scroll.Y-2)/24))
							settingsHdr.Opacity(fade)
							if fade < 0.15 {
								settingsHdr.IgnoreInput(true)
							}
						}
						settingsHdr.Children(func() {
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
								{key: settingsSecSyncData, label: "Sync & Data"},
								{key: settingsSecShortcuts, label: "Shortcuts"},
								{key: settingsSecTrash, label: "Trash"},
							}
							tabR := design.RadiusPill
							tabBar := ui.Row(c).Key("settings-tabs").Height(36).Padding(3).Gap(2).AlignItems(ui.Center)
							design.ApplyLiquidGlass(c, tabBar, design.GlassPill, tabR)
							tabBar.Children(func() {
								for _, tab := range tabs {
									t := tab
									active := sec == t.key
									btn := ui.ButtonBase(c.Key("settings-nav-"+t.key)).
										Label(t.label).
										Height(30).
										Padding(0, 14).
										Radius(tabR).
										Row().
										Center().
										Gap(5).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											settingsStateMu.Lock()
											st.confirmEmptyTrash = false
											st.hotkeyRecording = false
											st.hotkeyNeedFocus = false
											st.hotkeyErr = ""
											st.editingSyncDir = false
											st.syncDirFocus = false
											st.syncDirErr = ""
											st.syncMoreMenuOpen = false
											st.syncMoreMenuIdx = -1
											st.syncAuth.Reset()
											settingsStateMu.Unlock()
											a.SetSettingsSection(t.key)
										})
									fg := design.ColorMutedForeground()
									weight := 500
									if active {
										fg = design.ColorForeground()
									} else {
										btn.ZIndex(1)
										if btn.Hovered() {
											fg = design.ColorForeground()
											btn.Background(design.ColorWashHover())
										}
									}
									btn.Children(func() {
										if active {
											pill := ui.Box(c).Key("settings-tab-active-pill").
												Absolute().Top(0).Right(0).Bottom(0).Left(0).
												ZIndex(-1).
												PassThrough().
												Radius(tabR).
												Background(design.ColorSidebarActivePill()).
												Transition(design.WithMotion(c, design.TransitionMatchedIndicator("settings-tabs")))
											design.ApplyGlassBubblePillFor(c, pill)
										}
										ui.Text(c, t.label).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											FontWeight(weight).
											TextColor(fg)
										if t.key == settingsSecSyncData && syncNeedsAttention {
											ui.Box(c).Size(6, 6).Radius(3).Background(syncBadgeCol)
										}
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

						// Active Settings Card (soft 55%->100% settle synced with tab pill glide, zero blank flash)
						ui.Column(c).Key("settings-stage-" + sec).
							FillWidth().
							Transition(design.WithMotion(c, design.TransitionRouteFade())).
							Children(func() {
								switch sec {
								case settingsSecSyncData:
									a.renderSettingsSyncDataCard(c, snap, st)
								case settingsSecShortcuts:
									a.renderSettingsShortcutsCard(c, snap, st)
								case settingsSecTrash:
									a.renderSettingsTrashCard(c, snap, deletedDocs, st, trashCount)
								default:
									a.renderSettingsAppearanceCard(c, prefs)
								}
							})
					})
			})
	})

	a.renderSettingsEmptyTrashDialog(c, st, trashCount)
}

func renderSettingsCardShell(c *ui.Context, id string, body func()) {
	card := ui.Column(c).Key(id).
		FillWidth().
		Clip()
	design.ApplyLiquidGlass(c, card, design.GlassCard, design.SurfaceRadiusIsland)
	card.Children(func() {
		design.InRaised(body)
	})
}

// --- Appearance: Visual Preview Cards (Theme / Page width) ---

func (a *App) renderSettingsAppearanceCard(c *ui.Context, prefs state.UIPrefs) {
	isDark := theme.Dark()
	curMode := contracts.ParseThemeMode(string(prefs.ThemeMode))
	curWidth := state.NormalizePageWidth(prefs.PageWidth)

	renderSettingsCardShell(c, "settings-card-appearance", func() {
		// Section 1: Theme (System | Light | Dark)
		ui.Column(c).Key("settings-row-theme").
			FillWidth().
			Padding(13, 20).
			Gap(10).
			Children(func() {
				ui.Text(c, "Theme").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13.5).
					FontWeight(500).
					TextColor(design.ColorForeground())

				ui.Row(c).Key("settings-theme-cards").
					FillWidth().
					Gap(14).
					AlignItems(ui.Start).
					Children(func() {
						renderAppearancePreviewCard(c, "settings-theme-system", "System", curMode == contracts.ThemeSystem,
							func() { a.SetThemeMode(contracts.ThemeSystem) },
							func(p *ui.Painter, r ui.Rect) {
								drawThemePreviewSystem(p, r)
							},
						)
						renderAppearancePreviewCard(c, "settings-theme-light", "Light", curMode == contracts.ThemeLight,
							func() { a.SetThemeMode(contracts.ThemeLight) },
							func(p *ui.Painter, r ui.Rect) {
								drawThemeMiniWindow(p, r, false)
							},
						)
						renderAppearancePreviewCard(c, "settings-theme-dark", "Dark", curMode == contracts.ThemeDark,
							func() { a.SetThemeMode(contracts.ThemeDark) },
							func(p *ui.Painter, r ui.Rect) {
								drawThemeMiniWindow(p, r, true)
							},
						)
					})
			})

		design.Separator(c)

		// Section 3: Page width (Standard | Wide | Full)
		ui.Column(c).Key("settings-row-width").
			FillWidth().
			Padding(13, 20).
			Gap(10).
			Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "Page width").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
					ui.Text(c, "Default for new notes").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground())
				})

				ui.Row(c).Key("settings-width-cards").
					FillWidth().
					Gap(14).
					AlignItems(ui.Start).
					Children(func() {
						renderAppearancePreviewCard(c, "settings-width-standard", "Standard", curWidth == state.PageWidthStandard,
							func() { a.SetPageWidth(state.PageWidthStandard) },
							func(p *ui.Painter, r ui.Rect) {
								drawPageWidthPreview(p, r, isDark, true, state.PageWidthStandard)
							},
						)
						renderAppearancePreviewCard(c, "settings-width-wide", "Wide", curWidth == state.PageWidthWide,
							func() { a.SetPageWidth(state.PageWidthWide) },
							func(p *ui.Painter, r ui.Rect) {
								drawPageWidthPreview(p, r, isDark, true, state.PageWidthWide)
							},
						)
						renderAppearancePreviewCard(c, "settings-width-full", "Full", curWidth == state.PageWidthFull,
							func() { a.SetPageWidth(state.PageWidthFull) },
							func(p *ui.Painter, r ui.Rect) {
								drawPageWidthPreview(p, r, isDark, true, state.PageWidthFull)
							},
						)
					})
			})

		design.Separator(c)

		// Section 3: Text size (Small | Default | Large)
		curScale := state.NormalizeUIFontScale(prefs.UIFontScale)
		ui.Row(c).Key("settings-row-text-size").
			FillWidth().
			Padding(14, 20).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(16).
			Children(func() {
				ui.Column(c).Gap(3).AlignItems(ui.Start).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, "Text size").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
					ui.Text(c, "Adjust interface controls and sidebar scale.").
						Font(theme.UIFamily()).
						FontSize(11.5).
						TextColor(design.ColorMutedForeground())
				})

				type scaleOpt struct {
					val   string
					label string
				}
				scaleOpts := []scaleOpt{
					{val: state.UIFontScaleSmall, label: "Small"},
					{val: state.UIFontScaleDefault, label: "Default"},
					{val: state.UIFontScaleLarge, label: "Large"},
				}
				seg := ui.Row(c).Key("settings-text-size-seg").
					Height(32).
					Padding(2.5).
					Gap(2).
					Radius(design.RadiusPill).
					Background(design.ColorSurfaceSubtle()).
					Border(0.5, design.ColorBorder()).
					AlignItems(ui.Center).
					Shrink(0)
				seg.Children(func() {
					for _, opt := range scaleOpts {
						o := opt
						active := curScale == o.val
						btn := ui.ButtonBase(c.Key("settings-font-scale-"+o.val)).
							Label(o.label).
							Height(27).
							Padding(0, 12).
							Radius(design.RadiusPill).
							Center().
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() { a.SetUIFontScale(o.val) })
						fg := design.ColorMutedForeground()
						fw := 500
						if active {
							fg = design.ColorForeground()
							fw = 600
						} else if btn.Hovered() {
							fg = design.ColorForeground()
							btn.Background(design.ColorWashHover())
						}
						btn.Children(func() {
							if active {
								pill := ui.Box(c).Key("settings-text-size-active-pill").
									Absolute().Top(0).Right(0).Bottom(0).Left(0).
									ZIndex(-1).
									PassThrough().
									Radius(design.RadiusPill).
									Background(design.ColorSidebarActivePill()).
									Transition(design.WithMotion(c, design.TransitionMatchedIndicator("settings-text-size-seg")))
								design.ApplyGlassBubblePillFor(c, pill)
							}
							ui.Text(c, o.label).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(fw).
								TextColor(fg)
						})
					}
				})
			})

		design.Separator(c)

		// Section 4: Reading style (feishu -> "Clean Sans" | craft -> "Editorial")
		curTypo := contracts.ParseTypographyPreset(string(prefs.Typography))
		ui.Row(c).Key("settings-row-typography").
			FillWidth().
			Padding(14, 20).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(16).
			Children(func() {
				ui.Column(c).Gap(3).AlignItems(ui.Start).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, "Reading style").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
					ui.Text(c, "Choose heading rhythm and paragraph spacing inside notes.").
						Font(theme.UIFamily()).
						FontSize(11.5).
						TextColor(design.ColorMutedForeground())
				})

				type typoOpt struct {
					val      contracts.TypographyPreset
					label    string
					sampleFW int
					sampleLS float32
				}
				typoOpts := []typoOpt{
					{val: state.TypographyFeishu, label: "Clean Sans", sampleFW: 500, sampleLS: 0},
					{val: state.TypographyCraft, label: "Editorial", sampleFW: 700, sampleLS: -0.35},
				}
				ui.Row(c).Key("settings-typography-seg").Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
					for _, opt := range typoOpts {
						o := opt
						active := curTypo == o.val
						btn := ui.ButtonBase(c.Key("settings-typography-"+string(o.val))).
							Label(o.label).
							Height(32).
							Padding(0, 11).
							Radius(design.RadiusPill).
							Row().
							Gap(6).
							AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() { a.SetTypography(o.val) })
						fg := design.ColorMutedForeground()
						if active {
							fg = design.ColorForeground()
							btn.Background(design.ColorBrandAccentSoft()).Border(1, design.ColorBrandAccent())
						} else if btn.Hovered() {
							fg = design.ColorForeground()
							btn.Background(design.ColorWashHover()).Border(1, design.ColorBorder())
						} else {
							btn.Background(design.ColorSurfaceSubtle()).Border(1, design.ColorBorder())
						}
						btn.Children(func() {
							ui.Text(c, "Aa").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(12.5).
								FontWeight(o.sampleFW).
								LetterSpacing(o.sampleLS).
								TextColor(fg)
							ui.Text(c, o.label).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(fg)
						})
					}
				})
			})

		design.Separator(c)

		// Section 5: Accessibility — Reduce transparency (binds directly to prefs.OpaqueWindow)
		opaqueOn := prefs.OpaqueWindow
		ui.Row(c).Key("settings-row-reduce-transparency").
			FillWidth().
			Padding(14, 20).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(16).
			Children(func() {
				ui.Column(c).Gap(3).AlignItems(ui.Start).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, "Reduce transparency").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
					ui.Text(c, "Use solid window backgrounds instead of translucent glass.").
						Font(theme.UIFamily()).
						FontSize(11.5).
						TextColor(design.ColorMutedForeground())
				})

				ui.ButtonBase(c.Key("settings-reduce-transparency-toggle")).
					Label("Reduce transparency").
					Role(ui.RoleSwitch).
					Checked(opaqueOn).
					Padding(2).
					Radius(design.RadiusPill).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(0).
					OnClick(func() { a.SetOpaqueWindow(!opaqueOn) }).
					Children(func() {
						design.Switch(c, "settings-reduce-transparency-switch", opaqueOn)
					})
			})
	})
}

// --- Sync & Data: Sync folder, Backup, Hidden Space, Updates, Demo, Developer tools ---

func (a *App) renderSettingsSyncDataCard(c *ui.Context, snap state.WorkspaceSnapshot, st *settingsViewState) {
	settingsStateMu.Lock()
	devOpen := st.devToolsExpanded
	settingsStateMu.Unlock()

	renderSettingsCardShell(c, "settings-card-sync-data", func() {
		// Section 1: Sync folder (cloud-drive-safe folder sync while local SQLite stays in ~/.mote)
		a.renderSettingsSyncDirRow(c, st)

		design.Separator(c)

		// Section 2: Data & backup (Import files/folder + Export .zip backup anytime)
		a.renderSettingsDataBackupRow(c)

		design.Separator(c)

		// Section 3: Hidden Space (visibility, stealth sidebar toggle)
		a.renderSettingsHiddenRow(c, snap)

		design.Separator(c)

		// Section 4: Updates (version, auto-check toggle, check/install/restart)
		a.renderSettingsUpdatesRow(c)

		design.Separator(c)

		// Section 5: Demo workspace ("Load demo")
		ui.Row(c).Key("settings-row-demo").
			FillWidth().
			Padding(14, 20).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(16).
			Children(func() {
				ui.Column(c).Gap(3).AlignItems(ui.Start).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, "Demo workspace").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
					ui.Text(c, "Add sample notes, a collection, and a canvas without replacing your existing notes.").
						Font(theme.UIFamily()).
						FontSize(11.5).
						TextColor(design.ColorMutedForeground())
				})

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
						if err := a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.DemoSeeded = true
						}); err != nil {
							a.ToastError("Failed to save demo state", err.Error())
						}
						_ = a.st.Refresh(ctx)
						a.ToastSuccess("Demo workspace loaded")
					}).
					Render(c)
			})

		design.Separator(c)

		// Section 6: Developer tools (collapsible CLI, Agent Skill, and MCP setup reference)
		ui.Column(c).Key("settings-row-devtools").
			FillWidth().
			Children(func() {
				togBtn := ui.ButtonBase(c.Key("settings-devtools-toggle")).
					Label("Developer tools").
					FillWidth().
					Padding(14, 20).
					Row().
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					Gap(12).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						settingsStateMu.Lock()
						st.devToolsExpanded = !st.devToolsExpanded
						settingsStateMu.Unlock()
						a.st.Invalidate()
					})
				if togBtn.Hovered() {
					togBtn.Background(design.ColorWashHover())
				}
				togBtn.Children(func() {
					ui.Column(c).Gap(3).AlignItems(ui.Start).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Text(c, "Developer tools").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(13.5).
							FontWeight(500).
							TextColor(design.ColorForeground())
						ui.Text(c, "Optional command-line tools and external assistant integrations.").
							Font(theme.UIFamily()).
							FontSize(11.5).
							TextColor(design.ColorMutedForeground())
					})
					chev := "chevron-right"
					if devOpen {
						chev = "chevron-down"
					}
					design.Icon(c, chev, 15, design.ColorMutedForeground())
				})

				design.Disclosure(c, "settings-devtools-disclosure", devOpen, func() {
					design.Separator(c)
					a.renderSettingsCLIMCPSections(c)
				})
			})

		design.Separator(c)

		// Section 7: Subtle entry point to revisit the initial welcome setup guide
		ui.Row(c).Key("settings-row-replay-onboarding").
			FillWidth().
			Padding(12, 20).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(16).
			Children(func() {
				ui.Text(c, "Welcome setup").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13).
					FontWeight(500).
					TextColor(design.ColorMutedForeground())
				design.GhostButton("settings-replay-onboarding").
					Size(design.ButtonSm).
					Label("Replay welcome setup").
					OnClick(func() { a.ReplayOnboarding() }).
					Render(c)
			})
	})
}

func (a *App) renderSettingsSyncDirRow(c *ui.Context, st *settingsViewState) {
	settingsStateMu.Lock()
	editingDir := st.editingSyncDir
	draftDir := st.syncDirDraft
	syncDirErr := st.syncDirErr
	focusDir := st.syncDirFocus
	st.syncDirFocus = false
	authSnap := st.syncAuth
	st.syncAuth.focusInput = false
	st.syncAuth.focusConfirm = false
	moreOpen := st.syncMoreMenuOpen
	moreIdx := st.syncMoreMenuIdx
	moreRect := st.syncMoreMenuRect
	settingsStateMu.Unlock()

	syncSt := a.SyncStatus()
	syncEnabled := syncSt.Enabled && strings.TrimSpace(syncSt.SyncDir) != ""
	syncLocked := syncEnabled && (syncSt.Locked || syncSt.State == syncfolder.StateLocked)
	syncPaused := syncEnabled && !syncLocked && a.IsSyncPaused()
	recentConflicts := a.RecentSyncConflictNoteIDs()
	if !syncEnabled && moreOpen {
		settingsStateMu.Lock()
		st.syncMoreMenuOpen = false
		settingsStateMu.Unlock()
		moreOpen = false
	}

	_, amberFg, amberDot := syncLockedColors()
	dotCol := design.ColorSuccess()
	lockCol := design.ColorMutedForeground()
	pillIcon := "lock"
	pillLabel := formatSettingsSyncPillLabel(syncSt)
	switch {
	case syncSt.State == syncfolder.StateError:
		dotCol = design.ColorDestructive()
	case syncLocked:
		dotCol = amberDot
		lockCol = amberFg
	case syncSt.State == syncfolder.StateSyncing:
		dotCol = design.ColorBrandAccent()
	case syncPaused:
		dotCol = design.ColorMutedForeground()
		pillIcon = "pause"
		pillLabel = "Paused"
	}

	ui.Column(c).Key("settings-row-syncdir").
		FillWidth().
		Padding(14, 20).
		Gap(10).
		Children(func() {
			ui.Row(c).
				FillWidth().
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Gap(16).
				Children(func() {
					ui.Column(c).Gap(4).AlignItems(ui.Start).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "Sync folder").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(13.5).
								FontWeight(500).
								TextColor(design.ColorForeground())

							if syncEnabled {
								syncDetail := formatSyncStatusLabel(syncSt, time.Now())
								pillEl := ui.Row(c).Key("settings-sync-status-pill").
									Height(20).
									Padding(0, 8).
									Radius(design.RadiusPill).
									Background(design.ColorSurfaceSubtle()).
									Border(0.5, design.ColorBorder()).
									AlignItems(ui.Center).
									Gap(5)
								if syncDetail != "" {
									pillEl.Tooltip(syncDetail)
								}
								pillEl.Children(func() {
									ui.Box(c).Size(6, 6).Radius(3).Background(dotCol)
									design.Icon(c, pillIcon, 10.5, lockCol)
									ui.Text(c, pillLabel).
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(11).
										FontWeight(500).
										TextColor(design.ColorMutedForeground())
								})
							}
						})

						if syncEnabled {
							inlineDetail := formatSettingsSyncInlineDetail(syncSt, syncPaused, time.Now())
							ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								pathBtn := ui.ButtonBase(c.Key("settings-syncdir-reveal")).
									Label(compactOnboardingPath(syncSt.SyncDir)).
									Row().
									Justify(ui.Start).
									AlignItems(ui.Center).
									Gap(5).
									Padding(2, 6, 2, 0).
									Radius(6).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									Tooltip(revealInFinderLabel()).
									OnClick(func() {
										a.revealSettingsFolder(syncSt.SyncDir)
									})
								if pathBtn.Hovered() {
									pathBtn.Background(design.ColorWashHover())
								}
								pathBtn.Children(func() {
									design.Icon(c, "folder", 12, design.ColorMutedForeground())
									ui.Text(c, compactOnboardingPath(syncSt.SyncDir)).
										SingleLine().
										Font(theme.MonoFamily()).
										FontSize(11.5).
										TextColor(design.ColorMutedForeground())
								})
								if inlineDetail != "" {
									ui.Text(c, "·").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(11.5).
										TextColor(design.ColorMutedForeground())
									ui.Text(c, inlineDetail).
										Key("settings-sync-inline-detail").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(11.5).
										TextColor(design.ColorMutedForeground())
								}
							})
						} else {
							ui.Text(c, "End-to-end encrypted sync via Google Drive, iCloud, or any folder.").
								Font(theme.UIFamily()).
								FontSize(12).
								TextColor(design.ColorMutedForeground())
						}
					})

					ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
						if syncEnabled {
							design.OutlineButton("settings-syncdir-change").
								Size(design.ButtonSm).
								Label("Change…").
								OnClick(func() {
									settingsStateMu.Lock()
									st.syncMoreMenuOpen = false
									settingsStateMu.Unlock()
									a.triggerSettingsSyncDirPick(syncSt.SyncDir)
								}).
								Render(c)

							if syncLocked {
								design.GhostButton("settings-sync-disconnect-btn").
									Size(design.ButtonSm).
									Label("Disconnect").
									OnClick(func() {
										a.confirmDisconnectSync(st)
									}).
									Render(c)
							} else {
								moreEl := design.GhostButton("settings-sync-more").
									Size(design.ButtonSm).
									Icon("ellipsis").
									Tooltip("Sync options").
									Selected(moreOpen).
									OnClick(func() {
										settingsStateMu.Lock()
										st.syncMoreMenuOpen = !st.syncMoreMenuOpen
										st.syncMoreMenuIdx = 0
										settingsStateMu.Unlock()
										a.st.Invalidate()
									}).
									Render(c)
								moreEl.Label("Sync options")
								if b := moreEl.Bounds(); b.W > 0 && b.H > 0 {
									settingsStateMu.Lock()
									st.syncMoreMenuRect = b
									settingsStateMu.Unlock()
									moreRect = b
								}
							}
						} else {
							design.OutlineButton("settings-syncdir-choose").
								Size(design.ButtonSm).
								Label("Choose…").
								OnClick(func() {
									a.triggerSettingsSyncDirPick("")
								}).
								Render(c)
						}
					})
				})

			if strings.TrimSpace(syncSt.LastError) != "" {
				ui.Row(c).Key("settings-sync-error").
					FillWidth().
					Gap(8).
					AlignItems(ui.Center).
					Children(func() {
						design.Icon(c, "triangle-alert", 13, design.ColorDestructive())
						ui.Text(c, friendlySyncError(syncSt.LastError)).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorDestructive()).
							Grow(1).
							Shrink(1)
						if syncEnabled && !syncLocked {
							design.OutlineButton("settings-sync-retry-btn").
								Size(design.ButtonXs).
								Icon("rotate-cw").
								Label("Retry").
								OnClick(func() {
									a.TriggerSyncNow()
								}).
								Render(c)
						}
					})
			}

			if syncEnabled && (len(recentConflicts) > 0 || syncSt.LastConflicts > 0) {
				ui.Column(c).Key("settings-sync-conflicts").
					FillWidth().
					Padding(8, 10).
					Gap(5).
					Radius(design.SurfaceRadiusControl()).
					Background(design.ColorSurfaceSubtle()).
					Border(0.5, design.ColorBorder()).
					Children(func() {
						if len(recentConflicts) > 0 {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
								ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
									design.Icon(c, "history", 12, design.ColorWarningIcon())
									ui.Text(c, "Recent conflict copies").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(11.5).
										FontWeight(500).
										TextColor(design.ColorForeground())
								})
								design.GhostButton("settings-sync-conflicts-clear").
									Size(design.ButtonXs).
									Height(20).
									Label("Dismiss").
									OnClick(func() { a.ClearRecentSyncConflicts() }).
									Render(c)
							})
							ui.Row(c).FillWidth().Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
								for _, cid := range recentConflicts {
									noteID := cid
									label := truncateRunes(noteID, 20)
									if a.st != nil {
										if meta, ok := a.st.FindNote(noteID); ok {
											label = truncateRunes(noteDisplayTitle(meta.Title, meta.Excerpt), 28)
										}
									}
									itemBtn := ui.ButtonBase(c.Key("settings-sync-conflict-"+noteID)).
										Label(label).
										Height(24).
										Padding(0, 8).
										Radius(design.RadiusPill).
										Row().
										Gap(5).
										AlignItems(ui.Center).
										Background(design.ColorWashSubtle()).
										Border(0.5, design.ColorBorder()).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Tooltip("Open Version History for " + label).
										OnClick(func() {
											a.OpenNote(noteID)
											a.OpenHistory(noteID)
										})
									if itemBtn.Hovered() {
										itemBtn.Background(design.ColorWashHover())
									}
									itemBtn.Children(func() {
										design.Icon(c, "file-text", 11, design.ColorMutedForeground())
										ui.Text(c, label).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(11.5).
											TextColor(design.ColorForeground())
									})
								}
							})
						} else {
							msg := fmt.Sprintf("%d conflict copies saved in Version History during the last sync.", syncSt.LastConflicts)
							if syncSt.LastConflicts == 1 {
								msg = "1 conflict copy saved in Version History during the last sync."
							}
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								design.Icon(c, "history", 12, design.ColorWarningIcon())
								ui.Text(c, msg).
									Font(theme.UIFamily()).
									FontSize(11.5).
									TextColor(design.ColorMutedForeground())
							})
						}
					})
			}

			// Inline E2EE setup / unlock / passphrase-change panel (smooth pre-layout height glide with latched closing kind).
			showActiveLockedUnlock := syncLocked && authSnap.mode == syncAuthNone
			showSetup := authSnap.mode == syncAuthSetupNew
			showUnlock := !showSetup && (authSnap.mode == syncAuthUnlockExisting || showActiveLockedUnlock)
			showChangePass := !showSetup && !showUnlock && authSnap.mode == syncAuthChangePass && syncEnabled && !syncLocked
			authPanelOpen := showSetup || showUnlock || showChangePass
			authSlot := ui.Box(c).Key("settings-sync-auth-slot").FillWidth().Shrink(0)
			lastAuthKind := ui.Local(authSlot, "kind", func() int { return 0 })
			lastTargetDir := ui.Local(authSlot, "targetDir", func() string { return "" })
			lastSwitching := ui.Local(authSlot, "switching", func() bool { return false })
			switch {
			case showSetup:
				*lastAuthKind = 1
			case showUnlock:
				*lastAuthKind = 2
				td := syncSt.SyncDir
				sw := authSnap.mode == syncAuthUnlockExisting
				if sw && authSnap.pendingDir != "" {
					td = authSnap.pendingDir
				}
				*lastTargetDir = td
				*lastSwitching = sw
			case showChangePass:
				*lastAuthKind = 3
			}
			authSlot.Children(func() {
				design.Disclosure(c, "settings-sync-auth-disclosure", authPanelOpen, func() {
					switch *lastAuthKind {
					case 1:
						a.renderSettingsSyncSetupPanel(c, st, authSnap)
					case 2:
						a.renderSettingsSyncUnlockPanel(c, st, *lastTargetDir, *lastSwitching, authSnap)
					case 3:
						a.renderSettingsSyncChangePassPanel(c, st, authSnap)
					}
				})
			})

			// Persistent one-time Recovery Key banner (remains visible until user clicks "I've saved it").
			if syncSt.PendingRecoveryKey != "" {
				a.renderSyncRecoveryCard(c, "settings-sync", syncSt.PendingRecoveryKey, false)
			}

			if editingDir {
				ui.Column(c).Key("settings-syncdir-inline").
					FillWidth().
					Gap(6).
					Children(func() {
						ui.Row(c).
							FillWidth().
							Gap(8).
							AlignItems(ui.Center).
							Children(func() {
								ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
									design.TextField(c, "settings-syncdir-input", &draftDir, defaultSyncDirPlaceholder(),
										design.WithFieldSize(design.FieldSm),
										design.WithFieldInvalid(syncDirErr != ""),
										design.WithAutoFocus(focusDir),
										design.WithOnChange(func(v string) {
											settingsStateMu.Lock()
											st.syncDirDraft = v
											st.syncDirErr = ""
											settingsStateMu.Unlock()
										}),
										design.WithOnSubmit(func(v string) {
											a.applySettingsSyncDir(v, "Sync folder updated")
										}),
									)
								})
								design.PrimaryButton("settings-syncdir-save").
									Size(design.ButtonSm).
									Label("Save").
									OnClick(func() {
										settingsStateMu.Lock()
										cur := st.syncDirDraft
										settingsStateMu.Unlock()
										a.applySettingsSyncDir(cur, "Sync folder updated")
									}).
									Render(c)
								design.GhostButton("settings-syncdir-cancel").
									Size(design.ButtonSm).
									Label("Cancel").
									OnClick(func() {
										settingsStateMu.Lock()
										st.editingSyncDir = false
										st.syncDirFocus = false
										st.syncDirErr = ""
										settingsStateMu.Unlock()
										a.st.Invalidate()
									}).
									Render(c)
							})
						if syncDirErr != "" {
							ui.Row(c).Key("settings-syncdir-err").Gap(6).AlignItems(ui.Center).
								Children(func() {
									design.Icon(c, "triangle-alert", 12, design.ColorDestructive())
									ui.Text(c, syncDirErr).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorDestructive()).
										Grow(1).
										Shrink(1)
								})
						}
					})
			}
		})

	if moreOpen && syncEnabled && !syncLocked {
		closeMenu := func() {
			settingsStateMu.Lock()
			st.syncMoreMenuOpen = false
			settingsStateMu.Unlock()
			a.st.Invalidate()
		}
		runSyncNow := func() {
			closeMenu()
			a.TriggerSyncNow()
			a.ToastInfo("Syncing folder…")
		}
		runTogglePause := func() {
			closeMenu()
			if syncPaused {
				a.ResumeSync()
				a.ToastInfo("Sync resumed")
			} else {
				a.PauseSync()
				a.ToastInfo("Sync paused")
			}
		}
		openChangePass := func() {
			settingsStateMu.Lock()
			st.syncMoreMenuOpen = false
			st.syncAuth.ToggleChangePass()
			settingsStateMu.Unlock()
			a.st.Invalidate()
		}
		runLock := func() {
			closeMenu()
			if err := a.LockSync(); err != nil {
				a.ToastError("Failed to lock sync folder", friendlySyncError(err.Error()))
				return
			}
			a.ToastInfo("Sync folder locked")
		}
		runDisconnect := func() {
			closeMenu()
			a.confirmDisconnectSync(st)
		}

		const itemCount = 5
		if moreIdx < 0 || moreIdx >= itemCount {
			moreIdx = 0
		}
		pauseIcon := "pause"
		pauseLabel := "Pause sync"
		if syncPaused {
			pauseIcon = "play"
			pauseLabel = "Resume sync"
		}

		left, top, fitH, _ := placePopover(c, moreRect, design.AlignEnd, design.MenuWSM, 204, 280)
		ui.Overlay(c, func() {
			pop := design.NewPopover("settings-sync-more-popover").
				Menu().
				Width(design.MenuWSM).
				Fit(fitH).
				OnClickOutside(closeMenu).
				Render(c, func(c *ui.Context) {
					if c.Shortcut(0, ui.KeyEscape) {
						closeMenu()
						return
					}
					if c.Shortcut(0, ui.KeyDown) {
						next := (moreIdx + 1) % itemCount
						settingsStateMu.Lock()
						st.syncMoreMenuIdx = next
						settingsStateMu.Unlock()
						a.st.Invalidate()
						return
					}
					if c.Shortcut(0, ui.KeyUp) {
						prev := (moreIdx - 1 + itemCount) % itemCount
						settingsStateMu.Lock()
						st.syncMoreMenuIdx = prev
						settingsStateMu.Unlock()
						a.st.Invalidate()
						return
					}
					if c.Shortcut(0, ui.KeyEnter) {
						switch moreIdx {
						case 0:
							runSyncNow()
						case 1:
							runTogglePause()
						case 2:
							openChangePass()
						case 3:
							runLock()
						case 4:
							runDisconnect()
						}
						return
					}

					design.NewMenuItem("settings-sync-menu-now").
						Icon("rotate-cw").
						Label("Sync now").
						Selected(moreIdx == 0).
						OnClick(runSyncNow).
						Render(c)
					design.NewMenuItem("settings-sync-menu-pause").
						Icon(pauseIcon).
						Label(pauseLabel).
						Selected(moreIdx == 1).
						OnClick(runTogglePause).
						Render(c)
					design.NewMenuItem("settings-sync-menu-pass").
						Icon("pencil").
						Label("Change passphrase…").
						Selected(moreIdx == 2).
						OnClick(openChangePass).
						Render(c)
					design.NewMenuItem("settings-sync-menu-lock").
						Icon("lock").
						Label("Lock sync").
						Selected(moreIdx == 3).
						OnClick(runLock).
						Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem("settings-sync-menu-disconnect").
						Icon("x").
						Label("Disconnect…").
						Destructive(true).
						Selected(moreIdx == 4).
						OnClick(runDisconnect).
						Render(c)
				})
			pop.Modal().Focusable().FocusRing(false).AutoFocus().
				Absolute().
				Left(left).
				Top(top)
		})
	}
}

func (a *App) confirmDisconnectSync(st *settingsViewState) {
	a.OpenConfirmDialog(
		"Disconnect sync folder?",
		"Mote will stop syncing with this folder. Your local notes stay safe on this device.",
		"Disconnect sync",
		true,
		func() {
			if err := a.DisconnectSync(); err != nil {
				a.ToastError("Failed to disconnect sync folder", friendlySyncError(err.Error()))
				return
			}
			settingsStateMu.Lock()
			st.syncAuth.Reset()
			st.syncMoreMenuOpen = false
			settingsStateMu.Unlock()
			a.ToastSuccess("Sync folder disconnected", "Notes stay stored locally.")
		},
	)
}

func (a *App) renderSettingsDataBackupRow(c *ui.Context) {
	ui.Row(c).Key("settings-row-data-backup").
		FillWidth().
		Padding(14, 20).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(16).
		Children(func() {
			ui.Column(c).Gap(3).AlignItems(ui.Start).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, "Data & backup").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13.5).
					FontWeight(500).
					TextColor(design.ColorForeground())
				ui.Text(c, "Import Markdown files or folders, or export a full .zip backup.").
					Font(theme.UIFamily()).
					FontSize(11.5).
					TextColor(design.ColorMutedForeground())
			})

			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				design.OutlineButton("settings-import-files").
					Size(design.ButtonSm).
					Label("Import files…").
					OnClick(func() { a.TriggerImport() }).
					Render(c)
				design.OutlineButton("settings-import-folder").
					Size(design.ButtonSm).
					Label("Import folder…").
					OnClick(func() { a.TriggerImportFolder() }).
					Render(c)
				design.OutlineButton("settings-export-zip").
					Size(design.ButtonSm).
					Label("Export .zip…").
					OnClick(func() { a.ExportWorkspaceZip() }).
					Render(c)
			})
		})
}

func (a *App) revealSettingsFolder(dir string) {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return
	}
	go func() {
		defer func() { _ = recover() }()
		mygo.Shell.ShowItemInFolder(clean)
	}()
}

func (a *App) triggerSettingsSyncDirPick(currentDir string) {
	st := a.settingsUI()
	settingsStateMu.Lock()
	custom := st.pickSyncDirFn
	settingsStateMu.Unlock()

	a.openSyncDirPicker(
		currentDir,
		custom,
		false,
		"Sync folder updated",
		func(dir string) {
			a.applySettingsSyncDir(dir, "Sync folder updated")
		},
		func() {
			settingsStateMu.Lock()
			st.editingSyncDir = true
			st.syncDirDraft = currentDir
			st.syncDirErr = ""
			st.syncDirFocus = true
			settingsStateMu.Unlock()
		},
	)
}

func (a *App) applySettingsSyncDir(raw string, toastTitle string) {
	st := a.settingsUI()
	reportErr := func(title, msg string) {
		settingsStateMu.Lock()
		inline := st.editingSyncDir
		if inline {
			st.syncDirErr = msg
		}
		settingsStateMu.Unlock()
		if !inline {
			a.ToastError(title, msg)
		}
		if a.st != nil {
			a.st.Invalidate()
		}
	}

	clean := strings.TrimSpace(raw)
	if clean == "" {
		reportErr("Sync folder path cannot be empty", "Enter a folder path or click Cancel.")
		return
	}
	localDir := a.ActiveOrProposedDataDir()
	validDir, err := config.ValidateSyncDirCandidate(localDir, clean)
	if err != nil {
		reportErr("Failed to update sync folder", friendlySyncError(err.Error()))
		return
	}

	insp := syncfolder.InspectSyncFolder(localDir, validDir)
	switch insp.State {
	case syncfolder.VaultInvalid:
		reportErr("Unsupported sync folder", "Choose an empty folder or an existing encrypted Mote sync folder.")
		return
	case syncfolder.VaultUnlocked:
		savedDir, _, _, cErr := a.ConfigureSyncDirWithCredential(validDir, "")
		if cErr != nil {
			reportErr("Failed to connect sync folder", friendlySyncError(cErr.Error()))
			return
		}
		settingsStateMu.Lock()
		st.syncDirDraft = savedDir
		st.syncDirErr = ""
		st.editingSyncDir = false
		st.syncAuth.Reset()
		settingsStateMu.Unlock()
		if toastTitle == "" {
			toastTitle = "Sync folder updated"
		}
		a.ToastSuccess(toastTitle, compactOnboardingPath(savedDir))
		return
	case syncfolder.VaultLocked:
		settingsStateMu.Lock()
		st.syncDirErr = ""
		st.editingSyncDir = false
		st.syncAuth.OpenUnlock(validDir, toastTitle)
		settingsStateMu.Unlock()
	case syncfolder.VaultEmpty:
		settingsStateMu.Lock()
		st.syncDirErr = ""
		st.editingSyncDir = false
		st.syncAuth.OpenSetup(validDir, toastTitle)
		settingsStateMu.Unlock()
	}
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) submitSettingsSyncSetup(st *settingsViewState) {
	settingsStateMu.Lock()
	targetDir := st.syncAuth.pendingDir
	toastTitle := st.syncAuth.pendingToast
	pass, errMsg, ok := st.syncAuth.ValidatePassphrasePair()
	if !ok {
		st.syncAuth.errText = errMsg
		settingsStateMu.Unlock()
		a.st.Invalidate()
		return
	}
	settingsStateMu.Unlock()

	savedDir, _, _, err := a.ConfigureSyncDirWithCredential(targetDir, pass)
	if err != nil {
		settingsStateMu.Lock()
		st.syncAuth.errText = friendlySyncError(err.Error())
		settingsStateMu.Unlock()
		a.st.Invalidate()
		return
	}

	settingsStateMu.Lock()
	st.syncDirDraft = savedDir
	st.syncAuth.Reset()
	settingsStateMu.Unlock()

	if toastTitle == "" {
		toastTitle = "Encrypted sync enabled"
	}
	a.ToastSuccess(toastTitle, compactOnboardingPath(savedDir))
}

func (a *App) submitSettingsSyncUnlock(st *settingsViewState, isSwitching bool) {
	settingsStateMu.Lock()
	targetDir := st.syncAuth.pendingDir
	cred := st.syncAuth.passDraft
	toastTitle := st.syncAuth.pendingToast
	settingsStateMu.Unlock()

	if strings.TrimSpace(cred) == "" {
		settingsStateMu.Lock()
		st.syncAuth.errText = "Enter your sync passphrase or recovery key."
		settingsStateMu.Unlock()
		a.st.Invalidate()
		return
	}

	var savedDir string
	var err error
	if isSwitching && targetDir != "" {
		savedDir, _, _, err = a.ConfigureSyncDirWithCredential(targetDir, cred)
	} else {
		_, err = a.UnlockSync(cred)
		savedDir = a.SyncStatus().SyncDir
	}
	if err != nil {
		settingsStateMu.Lock()
		st.syncAuth.errText = friendlySyncError(err.Error())
		settingsStateMu.Unlock()
		a.st.Invalidate()
		return
	}

	settingsStateMu.Lock()
	st.syncDirDraft = savedDir
	st.syncAuth.Reset()
	settingsStateMu.Unlock()

	if toastTitle == "" {
		toastTitle = "Sync folder unlocked"
	}
	a.ToastSuccess(toastTitle, compactOnboardingPath(savedDir))
}

func (a *App) submitSettingsSyncChangePass(st *settingsViewState) {
	settingsStateMu.Lock()
	rotate := st.syncAuth.rotateRecovery
	pass, errMsg, ok := st.syncAuth.ValidatePassphrasePair()
	if !ok {
		st.syncAuth.errText = errMsg
		settingsStateMu.Unlock()
		a.st.Invalidate()
		return
	}
	settingsStateMu.Unlock()

	if _, err := a.ChangeSyncPassphrase(pass, rotate); err != nil {
		settingsStateMu.Lock()
		st.syncAuth.errText = friendlySyncError(err.Error())
		settingsStateMu.Unlock()
		a.st.Invalidate()
		return
	}

	settingsStateMu.Lock()
	st.syncAuth.Reset()
	settingsStateMu.Unlock()

	a.ToastSuccess("Sync passphrase updated")
}

func (a *App) renderSettingsSyncSetupPanel(c *ui.Context, st *settingsViewState, snap syncAuthForm) {
	outerR, pad, innerR := syncSubpanelRadii()
	ui.Column(c).Key("settings-sync-setup-panel").
		FillWidth().
		Padding(pad, 12).
		Radius(outerR).
		Background(design.ColorSurfaceSubtle()).
		Border(0.5, design.ColorBorder()).
		Gap(8).
		Children(func() {
			renderSyncSetupBody(c, syncSetupCallbacks{
				keyPrefix:        "settings-sync",
				targetDir:        snap.pendingDir,
				passDraft:        snap.passDraft,
				confirmDraft:     snap.confirmDraft,
				errText:          snap.errText,
				autoFocus:        snap.focusInput,
				autoFocusConfirm: snap.focusConfirm,
				showPass:         snap.showPass,
				showConfirm:      snap.showConfirm,
				innerRadius:      innerR,
				onPassChange: func(v string) {
					settingsStateMu.Lock()
					st.syncAuth.passDraft = v
					st.syncAuth.errText = ""
					settingsStateMu.Unlock()
				},
				onConfirmChange: func(v string) {
					settingsStateMu.Lock()
					st.syncAuth.confirmDraft = v
					st.syncAuth.errText = ""
					settingsStateMu.Unlock()
				},
				onTogglePass: func(show bool) {
					settingsStateMu.Lock()
					st.syncAuth.showPass = show
					settingsStateMu.Unlock()
					a.st.Invalidate()
				},
				onToggleConfirm: func(show bool) {
					settingsStateMu.Lock()
					st.syncAuth.showConfirm = show
					settingsStateMu.Unlock()
					a.st.Invalidate()
				},
				onPassSubmit: func() {
					settingsStateMu.Lock()
					st.syncAuth.focusConfirm = true
					settingsStateMu.Unlock()
					a.st.Invalidate()
				},
				onSubmit: func() { a.submitSettingsSyncSetup(st) },
				onCancel: func() { a.cancelSettingsInlineEdit() },
			})
		})
}

func (a *App) renderSettingsSyncUnlockPanel(c *ui.Context, st *settingsViewState, targetDir string, isSwitching bool, snap syncAuthForm) {
	outerR, pad, innerR := syncSubpanelRadii()
	ui.Column(c).Key("settings-sync-unlock-panel").
		FillWidth().
		Padding(pad, 12).
		Radius(outerR).
		Background(design.ColorSurfaceSubtle()).
		Border(0.5, design.ColorBorder()).
		Gap(8).
		Children(func() {
			renderSyncUnlockBody(c, syncUnlockCallbacks{
				keyPrefix:   "settings-sync",
				targetDir:   targetDir,
				credDraft:   snap.passDraft,
				errText:     snap.errText,
				autoFocus:   snap.focusInput,
				showCred:    snap.showPass,
				showCancel:  isSwitching,
				innerRadius: innerR,
				onChange: func(v string) {
					settingsStateMu.Lock()
					st.syncAuth.passDraft = v
					st.syncAuth.errText = ""
					settingsStateMu.Unlock()
				},
				onToggleCred: func(show bool) {
					settingsStateMu.Lock()
					st.syncAuth.showPass = show
					settingsStateMu.Unlock()
					a.st.Invalidate()
				},
				onSubmit: func() { a.submitSettingsSyncUnlock(st, isSwitching) },
				onCancel: func() { a.cancelSettingsInlineEdit() },
			})
		})
}

func (a *App) renderSettingsSyncChangePassPanel(c *ui.Context, st *settingsViewState, snap syncAuthForm) {
	outerR, pad, innerR := syncSubpanelRadii()
	passDraft := snap.passDraft
	passConfirm := snap.confirmDraft

	ui.Column(c).Key("settings-sync-changepass-panel").
		FillWidth().
		Padding(pad, 12).
		Radius(outerR).
		Background(design.ColorSurfaceSubtle()).
		Border(0.5, design.ColorBorder()).
		Gap(8).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				design.Icon(c, "pencil", 13, design.ColorBrandAccent())
				ui.Text(c, "Change passphrase").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(12.5).
					FontWeight(600).
					TextColor(design.ColorForeground())
			})

			showPass := snap.showPass
			showConfirm := snap.showConfirm
			passInvalid := snap.errText != ""
			confirmInvalid := snap.errText != "" && (strings.Contains(strings.ToLower(snap.errText), "match") || passConfirm != "")
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					design.TextField(c, "settings-sync-newpass-input", &passDraft, "New passphrase (8+ characters)",
						design.WithFieldSize(design.FieldSm),
						design.WithFieldPassword(true),
						design.WithPasswordVisible(&showPass),
						design.WithOnPasswordToggle(func(show bool) {
							settingsStateMu.Lock()
							st.syncAuth.showPass = show
							settingsStateMu.Unlock()
							a.st.Invalidate()
						}),
						design.WithFieldInvalid(passInvalid),
						design.WithAutoFocus(snap.focusInput),
						design.WithFieldRadius(innerR),
						design.WithOnChange(func(v string) {
							settingsStateMu.Lock()
							st.syncAuth.passDraft = v
							st.syncAuth.errText = ""
							settingsStateMu.Unlock()
						}),
						design.WithOnSubmit(func(v string) {
							if v == "" {
								return
							}
							settingsStateMu.Lock()
							st.syncAuth.focusConfirm = true
							settingsStateMu.Unlock()
							a.st.Invalidate()
						}),
					)
				})
				ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					design.TextField(c, "settings-sync-newpass-confirm", &passConfirm, "Confirm new passphrase",
						design.WithFieldSize(design.FieldSm),
						design.WithFieldPassword(true),
						design.WithPasswordVisible(&showConfirm),
						design.WithOnPasswordToggle(func(show bool) {
							settingsStateMu.Lock()
							st.syncAuth.showConfirm = show
							settingsStateMu.Unlock()
							a.st.Invalidate()
						}),
						design.WithFieldInvalid(confirmInvalid),
						design.WithAutoFocus(snap.focusConfirm),
						design.WithFieldRadius(innerR),
						design.WithOnChange(func(v string) {
							settingsStateMu.Lock()
							st.syncAuth.confirmDraft = v
							st.syncAuth.errText = ""
							settingsStateMu.Unlock()
						}),
						design.WithOnSubmit(func(_ string) {
							a.submitSettingsSyncChangePass(st)
						}),
					)
				})
			})

			if snap.errText != "" {
				ui.Text(c, snap.errText).
					Key("settings-sync-auth-err").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorDestructive())
			}

			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
				ui.Text(c, "Other synced devices will ask for the new passphrase next time they unlock.").
					Font(theme.UIFamily()).
					FontSize(11).
					TextColor(design.ColorMutedForeground()).
					Grow(1).
					Shrink(1)
				ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
					ui.Text(c, "Rotate recovery key").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11.5).
						TextColor(design.ColorMutedForeground())
					design.Switch(c, "settings-sync-rotate-recovery", snap.rotateRecovery,
						design.WithSwitchOnChange(func(next bool) {
							settingsStateMu.Lock()
							st.syncAuth.rotateRecovery = next
							settingsStateMu.Unlock()
							a.st.Invalidate()
						}),
					)
				})
			})

			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				design.PrimaryButton("settings-sync-changepass-save").
					Size(design.ButtonSm).
					Radius(innerR).
					Label("Save").
					OnClick(func() {
						a.submitSettingsSyncChangePass(st)
					}).
					Render(c)
				design.GhostButton("settings-sync-auth-cancel").
					Size(design.ButtonSm).
					Radius(innerR).
					Label("Cancel").
					OnClick(func() {
						a.cancelSettingsInlineEdit()
					}).
					Render(c)
			})
		})
}

// renderAppearancePreviewCard renders an equal-width visual preview card with concentric rounded
// framing matching Onboarding, reserved 1.5pt border geometry (0pt hover/active reflow), and label beneath.
func renderAppearancePreviewCard(
	c *ui.Context,
	key string,
	label string,
	active bool,
	onClick func(),
	paintFn func(p *ui.Painter, r ui.Rect),
) {
	innerR := design.InnerRadius(settingsPreviewCardR, settingsPreviewCardP)
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Grow(1).
		Shrink(1).
		MinWidth(0).
		Padding(settingsPreviewCardP).
		Radius(settingsPreviewCardR).
		Column().
		AlignItems(ui.Center).
		Gap(7).
		FocusRing(false).
		Cursor(ui.CursorPointer).
		Transition(design.WithMotion(c, design.TransitionCardHover())).
		OnClick(onClick)

	hovered := btn.Hovered()
	if active {
		btn.Background(design.ColorBrandAccentSoft()).
			Border(1.5, design.ColorBrandAccent())
		design.ApplyShadows(btn, []design.ShadowSpec{
			design.ShadowRing(design.Alpha(design.ColorBrandAccent(), 0.18), 2),
		})
	} else {
		btn.Background(design.ColorSurfaceSubtle())
		design.ApplyGlassSpecularRim(btn, 1.5, hovered)
	}

	labelCol := design.ColorMutedForeground()
	labelWeight := 500
	if active {
		labelCol = design.ColorForeground()
		labelWeight = 600
	} else if hovered {
		labelCol = design.ColorForeground()
	}

	btn.Children(func() {
		thumb := ui.Box(c).
			FillWidth().
			Height(settingsPreviewThumbH).
			Radius(innerR).
			Clip()
		if !theme.Dark() {
			design.ApplyShadows(thumb, []design.ShadowSpec{
				{X: 0, Y: 1, Blur: 3, Spread: 0, Color: theme.RGBF(15, 23, 42, 0.08)},
			})
		}
		thumb.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Clip(r, innerR, func() {
				paintFn(p, r)
			})
			borderCol := theme.RGBF(0, 0, 0, 0.11)
			if theme.Dark() {
				borderCol = theme.RGBF(255, 255, 255, 0.13)
			}
			p.Stroke(r, borderCol, innerR, 0.75)
		})

		ui.Text(c, label).
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			FontWeight(labelWeight).
			FixedLineHeight(16).
			TextColor(labelCol)
	})
}

func drawTrafficLights(p *ui.Painter, x, y float32, muted bool) {
	const dotD float32 = 4.2
	const step float32 = 6.5
	cols := [3]ui.Color{theme.Hex(0xff5f57), theme.Hex(0xfebc2e), theme.Hex(0x28c840)}
	if muted {
		for i := range cols {
			cols[i] = design.Alpha(cols[i], 0.72)
		}
	}
	for i, col := range cols {
		p.Fill(ui.Rect{X: x + float32(i)*step, Y: y, W: dotD, H: dotD}, col, dotD/2)
	}
}

// drawSurfacePreviewGlass renders the miniature Apple Glass workspace preview:
// atmospheric backdrop + frosted tinted floating sidebar island + elevated translucent paper island.
func drawSurfacePreviewGlass(p *ui.Painter, r ui.Rect, dark bool) {
	if dark {
		p.FillGradient(r, ui.LinearGradient{
			Angle: 135,
			Stops: []ui.GradientStop{
				{Color: theme.Hex(0x0b101c), At: 0.0},
				{Color: theme.Hex(0x16223a), At: 0.55},
				{Color: theme.Hex(0x101728), At: 1.0},
			},
		}, 0)
		p.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: 0.25, Y: 0.22},
			Radius: 0.65,
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(64, 156, 255, 0.22), At: 0.0},
				{Color: theme.RGBF(64, 156, 255, 0.0), At: 1.0},
			},
		}, 0)
	} else {
		p.FillGradient(r, ui.LinearGradient{
			Angle: 135,
			Stops: []ui.GradientStop{
				{Color: theme.Hex(0xc9dcf5), At: 0.0},
				{Color: theme.Hex(0xe3ecf9), At: 0.52},
				{Color: theme.Hex(0xd4e5f7), At: 1.0},
			},
		}, 0)
		p.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: 0.18, Y: 0.2},
			Radius: 0.70,
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(255, 255, 255, 0.65), At: 0.0},
				{Color: theme.RGBF(255, 255, 255, 0.0), At: 1.0},
			},
		}, 0)
	}

	const pad float32 = 6.5
	const gap float32 = 5
	const islandR float32 = 6.5
	sbW := float32(45)
	sbRect := ui.Rect{X: r.X + pad, Y: r.Y + pad, W: sbW, H: r.H - 2*pad}
	mainRect := ui.Rect{X: sbRect.X + sbRect.W + gap, Y: r.Y + pad, W: r.W - 2*pad - sbW - gap, H: r.H - 2*pad}

	// Frosted tinted floating sidebar island
	if dark {
		p.Shadow(sbRect, islandR, 0, 3, 8, -2, theme.RGBF(0, 0, 0, 0.45))
		p.Fill(sbRect, theme.RGBF(30, 43, 72, 0.78), islandR)
		p.Stroke(sbRect, theme.RGBF(255, 255, 255, 0.18), islandR, 0.75)
	} else {
		p.Shadow(sbRect, islandR, 0, 2, 7, -2, theme.RGBF(22, 42, 78, 0.12))
		p.Fill(sbRect, theme.RGBF(240, 246, 255, 0.76), islandR)
		p.Stroke(sbRect, theme.RGBF(255, 255, 255, 0.92), islandR, 0.85)
	}

	drawTrafficLights(p, sbRect.X+6, sbRect.Y+6, false)

	// Sidebar active pill + items
	activePillBg := theme.Hex(0xffffff)
	activeBarCol := theme.Hex(0x007aff)
	itemBarCol := theme.RGBF(15, 23, 42, 0.16)
	if dark {
		activePillBg = theme.RGBF(255, 255, 255, 0.14)
		activeBarCol = theme.Hex(0x409cff)
		itemBarCol = theme.RGBF(255, 255, 255, 0.22)
	}
	pillRect := ui.Rect{X: sbRect.X + 5, Y: sbRect.Y + 18, W: sbRect.W - 10, H: 11}
	p.Fill(pillRect, activePillBg, 3.5)
	p.Fill(ui.Rect{X: pillRect.X + 4, Y: pillRect.Y + 4, W: 20, H: 3}, activeBarCol, 1.5)
	for i, w := range []float32{24, 18, 22} {
		y := sbRect.Y + 35 + float32(i)*10
		p.Fill(ui.Rect{X: sbRect.X + 8, Y: y, W: w, H: 2.8}, itemBarCol, 1.4)
	}

	// Elevated rounded translucent paper pane with subtle specular edge
	if dark {
		p.Shadow(mainRect, islandR, 0, 4, 10, -2, theme.RGBF(0, 0, 0, 0.52))
		p.Fill(mainRect, theme.RGBF(22, 27, 40, 0.93), islandR)
		p.Stroke(mainRect, theme.RGBF(255, 255, 255, 0.16), islandR, 0.75)
	} else {
		p.Shadow(mainRect, islandR, 0, 3, 10, -2, theme.RGBF(15, 28, 52, 0.14))
		p.Fill(mainRect, theme.RGBF(254, 255, 255, 0.94), islandR)
		p.Stroke(mainRect, theme.RGBF(255, 255, 255, 0.95), islandR, 0.85)
	}

	// Glass top pill + document skeleton inside main paper
	topPill := ui.Rect{X: mainRect.X + 8, Y: mainRect.Y + 6, W: 28, H: 7}
	titleCol := theme.Hex(0x181b22)
	lineCol := theme.RGBF(15, 23, 42, 0.15)
	tagBg := theme.RGBF(0, 122, 255, 0.14)
	tagFg := theme.Hex(0x007aff)
	topPillBg := theme.RGBF(226, 236, 249, 0.75)
	if dark {
		titleCol = theme.Hex(0xf1f5f9)
		lineCol = theme.RGBF(255, 255, 255, 0.17)
		tagBg = theme.RGBF(64, 156, 255, 0.22)
		tagFg = theme.Hex(0x409cff)
		topPillBg = theme.RGBF(255, 255, 255, 0.09)
	}
	p.Fill(topPill, topPillBg, 3.5)
	p.Fill(ui.Rect{X: mainRect.X + 10, Y: mainRect.Y + 21, W: 48, H: 5}, titleCol, 2.5)
	p.Fill(ui.Rect{X: mainRect.X + 10, Y: mainRect.Y + 30, W: 22, H: 6}, tagBg, 3)
	p.Fill(ui.Rect{X: mainRect.X + 14, Y: mainRect.Y + 32, W: 14, H: 2}, tagFg, 1)

	bodyW := mainRect.W - 20
	for i, frac := range []float32{0.96, 0.84, 0.90, 0.62} {
		y := mainRect.Y + 42 + float32(i)*8
		p.Fill(ui.Rect{X: mainRect.X + 10, Y: y, W: bodyW * frac, H: 3}, lineCol, 1.5)
	}
}

// drawThemeMiniWindow renders a refined Light or Dark Apple Liquid Glass miniature app window.
func drawThemeMiniWindow(p *ui.Painter, r ui.Rect, dark bool) {
	drawSurfacePreviewGlass(p, r, dark)
}

// drawThemePreviewSystem renders a crisp split Light / Dark miniature Liquid Glass window preview.
func drawThemePreviewSystem(p *ui.Painter, r ui.Rect) {
	splitTop := r.X + r.W*0.56
	splitBot := r.X + r.W*0.44

	var leftClip ui.Path
	leftClip.MoveTo(r.X, r.Y)
	leftClip.LineTo(splitTop, r.Y)
	leftClip.LineTo(splitBot, r.Y+r.H)
	leftClip.LineTo(r.X, r.Y+r.H)
	leftClip.Close()
	p.ClipPath(&leftClip, func() {
		drawThemeMiniWindow(p, r, false)
	})

	var rightClip ui.Path
	rightClip.MoveTo(splitTop, r.Y)
	rightClip.LineTo(r.X+r.W, r.Y)
	rightClip.LineTo(r.X+r.W, r.Y+r.H)
	rightClip.LineTo(splitBot, r.Y+r.H)
	rightClip.Close()
	p.ClipPath(&rightClip, func() {
		drawThemeMiniWindow(p, r, true)
	})

	// Subtle crisp seam along the light/dark diagonal split
	p.Line(splitTop, r.Y, splitBot, r.Y+r.H, 1.0, theme.RGBF(148, 163, 184, 0.45))
}

// drawPageWidthPreview renders a miniature document page frame illustrating Standard (narrow centered),
// Wide (expansive), or Full (edge-to-edge) reading measure.
func drawPageWidthPreview(p *ui.Painter, r ui.Rect, dark bool, glass bool, mode string) {
	bg := theme.Hex(0xffffff)
	headerBg := theme.Hex(0xf8fafc)
	ruleCol := theme.RGBF(15, 23, 42, 0.08)
	guideCol := theme.RGBF(15, 23, 42, 0.07)
	headCol := theme.Hex(0x181b22)
	lineCol := theme.RGBF(15, 23, 42, 0.18)
	blockBg := theme.RGBF(15, 23, 42, 0.05)
	blockAccent := theme.Hex(0x007aff)

	if !glass {
		headerBg = theme.Hex(0xfafaf8)
		blockAccent = theme.Hex(0x27272a)
	}
	if dark {
		bg = theme.Hex(0x1a1f2c)
		headerBg = theme.Hex(0x141824)
		if !glass {
			bg = theme.Hex(0x1b1b1e)
			headerBg = theme.Hex(0x151517)
			blockAccent = theme.Hex(0xd4d4d8)
		} else {
			blockAccent = theme.Hex(0x409cff)
		}
		ruleCol = theme.RGBF(255, 255, 255, 0.09)
		guideCol = theme.RGBF(255, 255, 255, 0.07)
		headCol = theme.Hex(0xf4f4f5)
		lineCol = theme.RGBF(255, 255, 255, 0.22)
		blockBg = theme.RGBF(255, 255, 255, 0.06)
	}

	p.Fill(r, bg, 0)
	// Subtle document header strip
	const hdrH float32 = 16
	p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: hdrH}, headerBg, 0)
	p.Line(r.X, r.Y+hdrH, r.X+r.W, r.Y+hdrH, 0.6, ruleCol)
	p.Fill(ui.Rect{X: r.X + 8, Y: r.Y + 6.5, W: 22, H: 3}, lineCol, 1.5)
	p.Fill(ui.Rect{X: r.X + r.W - 18, Y: r.Y + 6.5, W: 10, H: 3}, lineCol, 1.5)

	colFrac := float32(0.46)
	switch state.NormalizePageWidth(mode) {
	case state.PageWidthWide:
		colFrac = 0.72
	case state.PageWidthFull:
		colFrac = 0.88
	}

	colW := r.W * colFrac
	colX := r.X + (r.W-colW)/2

	// Subtle vertical margin guides on Standard & Wide to emphasize breathing margins
	if state.NormalizePageWidth(mode) != state.PageWidthFull {
		p.Line(colX-4, r.Y+hdrH+4, colX-4, r.Y+r.H-5, 0.6, guideCol)
		p.Line(colX+colW+4, r.Y+hdrH+4, colX+colW+4, r.Y+r.H-5, 0.6, guideCol)
	}

	// Heading bar
	p.Fill(ui.Rect{X: colX, Y: r.Y + hdrH + 9, W: colW * 0.58, H: 5}, headCol, 2.5)

	// Text lines
	for i, frac := range []float32{1.0, 0.92, 0.82} {
		y := r.Y + hdrH + 20 + float32(i)*7.5
		p.Fill(ui.Rect{X: colX, Y: y, W: colW * frac, H: 3}, lineCol, 1.5)
	}

	// Miniature callout/media block spanning the exact active column width
	blkY := r.Y + hdrH + 45
	blkH := float32(21)
	p.Fill(ui.Rect{X: colX, Y: blkY, W: colW, H: blkH}, blockBg, 4)
	p.Fill(ui.Rect{X: colX + 4, Y: blkY + 4, W: 2.5, H: blkH - 8}, blockAccent, 1.25)
	p.Fill(ui.Rect{X: colX + 11, Y: blkY + 6, W: colW * 0.52, H: 2.8}, lineCol, 1.4)
	p.Fill(ui.Rect{X: colX + 11, Y: blkY + 12, W: colW * 0.72, H: 2.8}, design.Alpha(lineCol, 0.75), 1.4)
}

// --- Unified Shortcuts Source of Truth & Live Inline Hotkey Rebinding ---

type shortcutEntry struct {
	id         string
	label      string
	keyGroups  [][]string
	rebindable bool
}

type shortcutGroup struct {
	title string
	items []shortcutEntry
}

func effectiveQuickNoteAccelerator(snap state.WorkspaceSnapshot) string {
	return strings.TrimSpace(snap.DesktopSettings.QuickNoteHotkey)
}

// formatAcceleratorTokens splits a global accelerator string (e.g. "Alt+Space", "CmdOrCtrl+Shift+Q")
// into individual keycap tokens (e.g. ["⌥", "Space"] on macOS, ["Alt", "Space"] elsewhere).
// Returns nil when the accelerator is empty/disabled.
func formatAcceleratorTokens(acc string) []string {
	raw := strings.TrimSpace(acc)
	if raw == "" {
		return nil
	}
	isMac := runtime.GOOS == "darwin"
	parts := strings.Split(raw, "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.ToLower(strings.TrimSpace(p))
		if tok == "" {
			continue
		}
		switch tok {
		case "cmdorctrl", "commandorcontrol", "mod", "meta", "cmd", "command", "super":
			if isMac {
				out = append(out, "⌘")
			} else {
				out = append(out, "Ctrl")
			}
		case "alt", "option":
			if isMac {
				out = append(out, "⌥")
			} else {
				out = append(out, "Alt")
			}
		case "ctrl", "control":
			if isMac {
				out = append(out, "⌃")
			} else {
				out = append(out, "Ctrl")
			}
		case "shift":
			if isMac {
				out = append(out, "⇧")
			} else {
				out = append(out, "Shift")
			}
		case "space":
			out = append(out, "Space")
		case "enter", "return":
			out = append(out, "↵")
		case "escape", "esc":
			out = append(out, "Esc")
		case "tab":
			out = append(out, "Tab")
		default:
			if len(tok) == 1 {
				out = append(out, strings.ToUpper(tok))
			} else {
				out = append(out, strings.ToUpper(tok[:1])+tok[1:])
			}
		}
	}
	return out
}

// buildUnifiedShortcutGroups is the single source of truth shared by Settings → Shortcuts
// and the ⌘/ Shortcuts modal dialog.
func buildUnifiedShortcutGroups(snap state.WorkspaceSnapshot) []shortcutGroup {
	qnTokens := formatAcceleratorTokens(effectiveQuickNoteAccelerator(snap))
	var qnGroups [][]string
	if len(qnTokens) > 0 {
		qnGroups = [][]string{qnTokens}
	}
	sc := design.FormatShortcutTokens
	return []shortcutGroup{
		{
			title: "Global & Navigation",
			items: []shortcutEntry{
				{id: "quick-note", label: "Global Quick Note", keyGroups: qnGroups, rebindable: true},
				{id: "hidden-space", label: "Open Hidden Space", keyGroups: [][]string{sc("⌘⇧H")}},
				{id: "command-palette", label: "Command Palette", keyGroups: [][]string{sc("⌘K")}},
				{id: "new-note", label: "New Note", keyGroups: [][]string{sc("⌘N")}},
				{id: "toggle-sidebar", label: "Toggle Sidebar", keyGroups: [][]string{sc("⌘\\")}},
				{id: "focus-mode", label: "Focus Mode", keyGroups: [][]string{sc("⌘.")}},
				{id: "save-now", label: "Save Now", keyGroups: [][]string{sc("⌘S")}},
				{id: "nav-history", label: "Navigate Back / Forward", keyGroups: [][]string{sc("⌘["), sc("⌘]")}},
				{id: "toggle-dark", label: "Toggle Dark Mode", keyGroups: [][]string{sc("⌃⌘D")}},
				{id: "open-settings", label: "Settings", keyGroups: [][]string{sc("⌘,")}},
				{id: "open-shortcuts", label: "Shortcuts", keyGroups: [][]string{sc("⌘/")}},
			},
		},
		{
			title: "Editing",
			items: []shortcutEntry{
				{id: "find-in-page", label: "Find in Page", keyGroups: [][]string{sc("⌘F")}},
				{id: "find-replace", label: "Find & Replace", keyGroups: [][]string{sc("⌘⌥F")}},
				{id: "undo-redo", label: "Undo / Redo", keyGroups: [][]string{sc("⌘Z"), sc("⌘⇧Z")}},
				{id: "add-comment", label: "Add Comment", keyGroups: [][]string{sc("⌘⇧M")}},
				{id: "delete-block", label: "Delete Selected Block", keyGroups: [][]string{{design.FormatShortcut("⌫") + " ×2"}}},
				{id: "slash-cmd", label: "Slash Commands", keyGroups: [][]string{{"/"}}},
				{id: "note-link", label: "Note Link", keyGroups: [][]string{{"[["}}},
				{id: "rename-folder", label: "Rename Selected Folder", keyGroups: [][]string{{"F2"}}},
			},
		},
		{
			title: "Canvas",
			items: []shortcutEntry{
				{id: "canvas-select-pan", label: "Select / Pan Tool", keyGroups: [][]string{{"V"}, {"H"}}},
				{id: "canvas-shapes", label: "Rectangle / Diamond / Ellipse", keyGroups: [][]string{{"R"}, {"D"}, {"O"}}},
				{id: "canvas-connect", label: "Connector / Line", keyGroups: [][]string{{"A"}, {"L"}}},
				{id: "canvas-draw-text", label: "Draw / Text / Sticky Note", keyGroups: [][]string{{"P"}, {"T"}, {"S"}}},
				{id: "canvas-attach", label: "Attach Note", keyGroups: [][]string{{"N"}}},
				{id: "canvas-pan-temp", label: "Temporary Pan", keyGroups: [][]string{{"Space", "Drag"}}},
				{id: "canvas-fit", label: "Fit to Canvas", keyGroups: [][]string{sc("⇧1")}},
				{id: "canvas-help", label: "All Canvas Shortcuts", keyGroups: [][]string{{"?"}}},
			},
		},
	}
}

func renderShortcutKeyGroups(c *ui.Context, groups [][]string) {
	if len(groups) == 0 {
		ui.Text(c, "Not set").
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			TextColor(design.ColorMutedForeground())
		return
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		for gi, grp := range groups {
			if gi > 0 {
				ui.Text(c, "/").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
			}
			ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
				for _, k := range grp {
					design.Kbd(c, k)
				}
			})
		}
	})
}

func (a *App) renderSettingsShortcutsCard(c *ui.Context, snap state.WorkspaceSnapshot, st *settingsViewState) {
	// Commit any hotkey recorded or cleared by HandleInput before building this frame.
	settingsStateMu.Lock()
	pendingSet := st.pendingHotkeySet
	pendingAcc := st.pendingHotkeyAcc
	st.pendingHotkeySet = false
	st.pendingHotkeyAcc = ""
	settingsStateMu.Unlock()

	if pendingSet {
		acc := pendingAcc
		if err := a.updateQuickNoteHotkeyQuiet(acc); err != nil {
			settingsStateMu.Lock()
			st.hotkeyErr = err.Error()
			settingsStateMu.Unlock()
		} else {
			snap = a.st.Snapshot()
			settingsStateMu.Lock()
			st.hotkeyErr = ""
			settingsStateMu.Unlock()
			if acc == "" {
				a.ToastSuccess("Quick Note shortcut disabled")
			} else {
				a.ToastSuccess("Quick Note shortcut updated", formatOnboardingAccelerator(acc))
			}
		}
	}

	curAcc := effectiveQuickNoteAccelerator(snap)
	groups := buildUnifiedShortcutGroups(snap)

	ui.Column(c).Key("settings-shortcuts-groups").FillWidth().Gap(16).Children(func() {
		for gi, grp := range groups {
			group := grp
			renderSettingsCardShell(c, fmt.Sprintf("settings-card-shortcuts-%d", gi), func() {
				ui.Row(c).FillWidth().Padding(12, 18, 6, 18).Children(func() {
					ui.Text(c, group.title).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())
				})

				for ri, item := range group.items {
					entry := item
					if ri > 0 {
						design.Separator(c)
					}
					if entry.rebindable {
						a.renderSettingsQuickNoteHotkeyRow(c, st, entry, curAcc)
						continue
					}
					ui.Row(c).Key("settings-sc-"+entry.id).
						FillWidth().
						Padding(11, 18).
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						Gap(16).
						Children(func() {
							ui.Text(c, entry.label).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(13).
								TextColor(design.ColorForeground())
							renderShortcutKeyGroups(c, entry.keyGroups)
						})
				}
			})
		}
	})
}

func (a *App) renderSettingsQuickNoteHotkeyRow(
	c *ui.Context,
	st *settingsViewState,
	entry shortcutEntry,
	curAcc string,
) {
	settingsStateMu.Lock()
	recording := st.hotkeyRecording
	needFocus := st.hotkeyNeedFocus
	st.hotkeyNeedFocus = false
	hkErr := st.hotkeyErr
	settingsStateMu.Unlock()

	isCustom := !strings.EqualFold(strings.TrimSpace(curAcc), config.DefaultQuickNoteHotkey)
	hasShortcut := strings.TrimSpace(curAcc) != ""
	globalErr := strings.TrimSpace(a.GlobalHotkeyError())
	showInactive := !recording && hasShortcut && globalErr != ""
	displayErr := hkErr
	if displayErr == "" && showInactive {
		displayErr = "Shortcut inactive: " + globalErr
	}

	clearHotkey := func() {
		if err := a.updateQuickNoteHotkeyQuiet(""); err != nil {
			settingsStateMu.Lock()
			st.hotkeyErr = err.Error()
			settingsStateMu.Unlock()
			return
		}
		settingsStateMu.Lock()
		st.hotkeyRecording = false
		st.hotkeyNeedFocus = false
		st.hotkeyErr = ""
		settingsStateMu.Unlock()
		a.ToastSuccess("Quick Note shortcut disabled")
	}

	ui.Column(c).Key("settings-sc-"+entry.id).
		FillWidth().
		Padding(11, 18).
		Gap(6).
		Children(func() {
			ui.Row(c).
				FillWidth().
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Gap(12).
				Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Text(c, entry.label).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(13).
							FontWeight(500).
							TextColor(design.ColorForeground())
						if showInactive {
							warnBg, warnFg, warnDot := syncLockedColors()
							ui.Row(c).Key("settings-qn-hotkey-inactive").
								Height(20).
								Padding(0, 7).
								Radius(design.RadiusPill).
								Background(warnBg).
								AlignItems(ui.Center).
								Gap(4).
								Tooltip(globalErr).
								Children(func() {
									ui.Box(c).Size(5, 5).Radius(design.RadiusPill).Background(warnDot)
									ui.Text(c, "Inactive").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(10.5).
										FontWeight(500).
										TextColor(warnFg)
								})
						}
					})

					ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
						if isCustom && !recording {
							design.GhostButton("settings-qn-hotkey-reset").
								Size(design.ButtonXs).
								Label("Reset").
								OnClick(func() {
									def := config.DefaultQuickNoteHotkey
									if err := a.updateQuickNoteHotkeyQuiet(def); err != nil {
										settingsStateMu.Lock()
										st.hotkeyErr = err.Error()
										settingsStateMu.Unlock()
										return
									}
									settingsStateMu.Lock()
									st.hotkeyErr = ""
									settingsStateMu.Unlock()
									a.ToastSuccess("Quick Note shortcut reset", formatOnboardingAccelerator(def))
								}).
								Render(c)
						}

						var hkEl ui.Element
						if recording {
							hkEl = ui.ButtonBase(c.Key("settings-qn-hotkey-btn")).
								Label("Press shortcut…").
								Height(28).
								MinWidth(128).
								Padding(0, 10).
								Radius(design.SurfaceRadiusControl()).
								Row().
								Center().
								Gap(4).
								Background(design.ColorBrandAccentSoft()).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									settingsStateMu.Lock()
									st.hotkeyRecording = false
									st.hotkeyNeedFocus = false
									st.hotkeyErr = ""
									settingsStateMu.Unlock()
									a.st.Invalidate()
								})
							design.ApplyFieldEdge(hkEl, false, true, false)
							hkEl.Children(func() {
								ui.Text(c, "Press shortcut…").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(500).
									TextColor(design.ColorBrandAccent())
							})
						} else {
							btnLabel := "Not set"
							if hasShortcut {
								btnLabel = formatOnboardingAccelerator(curAcc)
							}
							hkEl = ui.ButtonBase(c.Key("settings-qn-hotkey-btn")).
								Label(btnLabel).
								Height(28).
								MinWidth(128).
								Padding(0, 8).
								Radius(design.SurfaceRadiusControl()).
								Row().
								Center().
								Gap(3).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								Tooltip("Click to change (" + design.FormatShortcut("⌫") + " to remove)").
								OnClick(func() {
									settingsStateMu.Lock()
									st.hotkeyRecording = true
									st.hotkeyNeedFocus = true
									st.hotkeyErr = ""
									settingsStateMu.Unlock()
									a.st.Invalidate()
								})
							design.ApplyFieldSurface(hkEl, hkEl.Hovered(), false, false)
							hkEl.Children(func() {
								renderShortcutKeyGroups(c, entry.keyGroups)
							})
						}

						if hasShortcut {
							design.GhostButton("settings-qn-hotkey-clear").
								Size(design.ButtonXs).
								Icon("x").
								Tooltip("Disable shortcut").
								OnClick(clearHotkey).
								Render(c).
								Label("Clear")
						}

						if recording {
							hkEl.OnShortcut(0, ui.KeyEscape, func() {
								settingsStateMu.Lock()
								st.hotkeyRecording = false
								st.hotkeyNeedFocus = false
								st.hotkeyErr = ""
								settingsStateMu.Unlock()
								a.st.Invalidate()
							})
							if hkEl.PressedOutside() {
								settingsStateMu.Lock()
								st.hotkeyRecording = false
								st.hotkeyNeedFocus = false
								st.hotkeyErr = ""
								settingsStateMu.Unlock()
								a.st.Invalidate()
							}
						}
						if needFocus {
							hkEl.Focus()
						}

						hkEl.HandleInput(func(ev ui.InputEvent) bool {
							if ev.Kind != ui.InputKeyDown {
								return false
							}
							settingsStateMu.Lock()
							isRec := st.hotkeyRecording
							settingsStateMu.Unlock()
							if !isRec {
								return false
							}
							if ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
								settingsStateMu.Lock()
								st.hotkeyRecording = false
								settingsStateMu.Unlock()
								return false
							}
							if ev.Key == ui.KeyEscape && ev.Mods == 0 {
								settingsStateMu.Lock()
								st.hotkeyRecording = false
								st.hotkeyNeedFocus = false
								st.hotkeyErr = ""
								settingsStateMu.Unlock()
								a.st.Invalidate()
								return true
							}
							if (ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete) && ev.Mods == 0 {
								settingsStateMu.Lock()
								st.pendingHotkeySet = true
								st.pendingHotkeyAcc = ""
								st.hotkeyRecording = false
								st.hotkeyNeedFocus = false
								st.hotkeyErr = ""
								settingsStateMu.Unlock()
								a.st.Invalidate()
								return true
							}
							if ev.Key == ui.KeyEnter && ev.Mods == 0 {
								return true
							}
							acc, errMsg, ok := validateRecordedQuickNoteHotkey(ev.Mods, ev.Key)
							if !ok {
								if errMsg != "" {
									settingsStateMu.Lock()
									st.hotkeyErr = errMsg
									settingsStateMu.Unlock()
									a.st.Invalidate()
								}
								return true
							}
							settingsStateMu.Lock()
							st.pendingHotkeySet = true
							st.pendingHotkeyAcc = acc
							st.hotkeyRecording = false
							st.hotkeyNeedFocus = false
							st.hotkeyErr = ""
							settingsStateMu.Unlock()
							a.st.Invalidate()
							return true
						})
					})
				})

			hkSlot := ui.Box(c).Key("settings-qn-hotkey-status-slot").FillWidth().Shrink(0)
			lastHkErr := ui.Local(hkSlot, "err", func() string { return "" })
			lastHkRec := ui.Local(hkSlot, "rec", func() bool { return false })
			if displayErr != "" {
				*lastHkErr = displayErr
				*lastHkRec = false
			} else if recording {
				*lastHkErr = ""
				*lastHkRec = true
			}
			hkSlot.Children(func() {
				design.Disclosure(c, "settings-qn-hotkey-status", displayErr != "" || recording, func() {
					if *lastHkErr != "" {
						ui.Row(c).Key("settings-qn-hotkey-err").FillWidth().Gap(6).AlignItems(ui.Center).
							Children(func() {
								design.Icon(c, "triangle-alert", 12, design.ColorDestructive())
								ui.Text(c, *lastHkErr).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorDestructive()).
									Grow(1).
									Shrink(1)
							})
					} else if *lastHkRec {
						ui.Row(c).Key("settings-qn-hotkey-hint").Gap(5).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, "Press a shortcut combination,").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
								design.Kbd(c, design.FormatShortcut("⌫"))
								ui.Text(c, "to clear, or").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
								design.Kbd(c, "Esc")
								ui.Text(c, "to cancel").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
							})
					}
				})
			})
		})
}

// --- Trash: Notes, Canvases, Collections, and Folders ---

func renderSettingsTrashRow(
	c *ui.Context,
	rowKey string,
	iconName string,
	title string,
	subtitle string,
	restoreKey string,
	onRestore func(),
	purgeKey string,
	onPurge func(),
) ui.Element {
	row := ui.Row(c).Key(rowKey).
		FillWidth().
		Padding(11, 18).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(12)
	row.Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(11).AlignItems(ui.Center).Children(func() {
			ui.Row(c).
				Size(28, 28).
				Radius(8).
				Background(design.ColorSurfaceSubtle()).
				Center().
				Shrink(0).
				Children(func() {
					design.Icon(c, iconName, 14, design.ColorMutedForeground())
				})

			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, title).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13).
					FontWeight(500).
					TextColor(design.ColorForeground())
				ui.Text(c, subtitle).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(11).
					TextColor(design.ColorMutedForeground())
			})
		})

		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			design.GhostButton(restoreKey).
				Size(design.ButtonXs).
				Label("Restore").
				OnClick(onRestore).
				Render(c)

			purgeBtn := ui.ButtonBase(c.Key(purgeKey)).
				Label("Delete permanently").
				Height(24).
				Padding(0, 8).
				Radius(design.SurfaceRadiusControl()).
				Row().
				Center().
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(onPurge)
			purgeFg := design.ColorMutedForeground()
			if purgeBtn.Pressed() {
				purgeBtn.Background(design.ColorDestructiveHover())
				purgeFg = design.ColorDestructive()
			} else if purgeBtn.Hovered() {
				purgeBtn.Background(design.ColorDestructiveSoft())
				purgeFg = design.ColorDestructive()
			}
			purgeBtn.Children(func() {
				ui.Text(c, "Delete permanently").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(500).
					TextColor(purgeFg)
			})
		})
	})
	return row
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
				Gap(4).
				Center().
				Children(func() {
					ui.Text(c, "Trash is empty").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextSM).
						FontWeight(500).
						TextColor(design.ColorForeground())
					ui.Text(c, "Deleted items stay here until you restore or remove them permanently.").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground())
				})
			return
		}

		// Header row keeps Empty Trash reachable without scrolling past long lists (mirrors Hidden Trash).
		ui.Row(c).Key("settings-trash-header").
			FillWidth().
			Padding(10, 18).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(12).
			Children(func() {
				ui.Text(c, fmt.Sprintf("%s · Kept until you restore or remove them permanently.", formatItemCount(trashCount))).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground()).
					Grow(1).
					Shrink(1)
				design.DestructiveButton("settings-empty-trash-btn").
					Size(design.ButtonXs).
					Label("Empty Trash").
					OnClick(func() {
						settingsStateMu.Lock()
						st.confirmEmptyTrash = true
						settingsStateMu.Unlock()
					}).
					Render(c)
			})
		design.Separator(c)

		nDocs := len(deletedDocs)
		nDBs := len(snap.DeletedDatabases)
		nFolders := len(snap.DeletedFolders)
		totalRows := nDocs + nDBs + nFolders

		const trashVirtThreshold = 40
		const trashVirtOverscan = 10
		firstIdx := 0
		lastIdx := totalRows
		var topSpacerH, botSpacerH float32
		virtualized := totalRows > trashVirtThreshold
		if virtualized {
			rowH := st.trashRowH
			if rowH <= 0 {
				rowH = 56
			}
			stride := rowH + 1 // row + 1pt separator
			scrollY := st.scroll.Y - 64
			if scrollY < 0 {
				scrollY = 0
			}
			vh := st.viewportH
			if vh <= 0 {
				vh = 680
			}
			firstIdx = max(0, int(scrollY/stride)-trashVirtOverscan)
			lastIdx = min(totalRows, int((scrollY+vh)/stride)+1+trashVirtOverscan)
			if firstIdx > lastIdx {
				firstIdx = lastIdx
			}
			topSpacerH = float32(firstIdx) * stride
			botSpacerH = float32(totalRows-lastIdx) * stride
		}

		if topSpacerH > 0 {
			ui.Box(c).Key("settings-trash-virt-top").FillWidth().Height(topSpacerH).Shrink(0)
		}

		var measuredRowH float32
		for i := firstIdx; i < lastIdx; i++ {
			if i > 0 && (i > firstIdx || topSpacerH == 0) {
				design.Separator(c)
			}
			var rowEl ui.Element
			switch {
			case i < nDocs:
				doc := deletedDocs[i]
				kindLabel := "Note"
				iconName := "doc"
				if doc.Kind == state.DocKindWhiteboard {
					kindLabel = "Canvas"
					iconName = "board"
				}
				sub := kindLabel
				if doc.DeletedAt != nil && *doc.DeletedAt > 0 {
					sub = fmt.Sprintf("%s · Deleted %s", kindLabel, formatRelativeTime(*doc.DeletedAt))
				} else if doc.UpdatedAt > 0 {
					sub = fmt.Sprintf("%s · Deleted %s", kindLabel, formatRelativeTime(doc.UpdatedAt))
				}
				title := doc.DisplayTitle()
				rowEl = renderSettingsTrashRow(
					c,
					"settings-trash-doc-"+string(doc.Kind)+"-"+doc.ID,
					iconName,
					title,
					sub,
					"trash-restore-doc-"+doc.ID,
					func() {
						if doc.Kind == state.DocKindWhiteboard {
							a.RestoreWhiteboard(doc.ID)
						} else {
							a.RestoreNote(doc.ID)
						}
					},
					"trash-purge-doc-"+doc.ID,
					func() {
						a.OpenConfirmDialog(
							fmt.Sprintf("Delete %s permanently?", strings.ToLower(kindLabel)),
							fmt.Sprintf("Permanently delete %q? This action cannot be undone.", title),
							"Delete permanently",
							true,
							func() {
								if doc.Kind == state.DocKindWhiteboard {
									a.purgeWhiteboardPermanent(doc.ID)
								} else {
									a.purgeNotePermanent(doc.ID)
								}
							},
						)
					},
				)
			case i < nDocs+nDBs:
				col := snap.DeletedDatabases[i-nDocs]
				name := strings.TrimSpace(col.Name)
				if name == "" {
					name = "Untitled Collection"
				}
				sub := "Collection"
				if col.DeletedAt != nil && *col.DeletedAt > 0 {
					sub = fmt.Sprintf("Collection · Deleted %s", formatRelativeTime(*col.DeletedAt))
				}
				rowEl = renderSettingsTrashRow(
					c,
					"settings-trash-col-"+col.ID,
					"layers",
					name,
					sub,
					"trash-restore-col-"+col.ID,
					func() {
						a.RestoreDatabase(col.ID)
					},
					"trash-purge-col-"+col.ID,
					func() {
						a.OpenConfirmDialog(
							"Delete collection permanently?",
							fmt.Sprintf("Permanently delete %q and all of its records? This action cannot be undone.", name),
							"Delete permanently",
							true,
							func() {
								a.PurgeDatabase(col.ID)
							},
						)
					},
				)
			default:
				fld := snap.DeletedFolders[i-nDocs-nDBs]
				sub := "Folder"
				if fld.DeletedAt != nil && *fld.DeletedAt > 0 {
					sub = fmt.Sprintf("Folder · Deleted %s", formatRelativeTime(*fld.DeletedAt))
				}
				rowEl = renderSettingsTrashRow(
					c,
					"settings-trash-folder-"+fld.ID,
					"folder",
					fld.Name,
					sub,
					"trash-restore-folder-"+fld.ID,
					func() {
						a.RestoreFolder(fld.ID)
					},
					"trash-purge-folder-"+fld.ID,
					func() {
						a.OpenConfirmDialog(
							"Delete folder permanently?",
							fmt.Sprintf("Permanently delete %q? This action cannot be undone.", fld.Name),
							"Delete permanently",
							true,
							func() {
								a.purgeFolderPermanent(fld.ID)
							},
						)
					},
				)
			}
			if measuredRowH == 0 {
				if h := rowEl.Bounds().H; h > 24 {
					measuredRowH = h
				}
			}
		}
		if virtualized && measuredRowH > 0 {
			st.trashRowH = measuredRowH
		}
		if botSpacerH > 0 {
			ui.Box(c).Key("settings-trash-virt-bot").FillWidth().Height(botSpacerH).Shrink(0)
		}
	})
}

func (a *App) renderSettingsEmptyTrashDialog(
	c *ui.Context,
	st *settingsViewState,
	totalTrash int,
) {
	settingsStateMu.Lock()
	open := st.confirmEmptyTrash
	settingsStateMu.Unlock()
	if !open || totalTrash <= 0 {
		return
	}
	closeDlg := func() {
		settingsStateMu.Lock()
		st.confirmEmptyTrash = false
		settingsStateMu.Unlock()
	}
	confirm := func() {
		closeDlg()
		if err := a.st.EmptyTrash(context.Background()); err != nil {
			a.ToastError("Failed to empty Trash", err.Error())
			return
		}
		a.ToastSuccess("Trash emptied")
	}

	// Destructive safety: bare Enter is intentionally NOT bound to permanent deletion.
	ui.Overlay(c, func() {
		design.Scrim(c, "settings-empty-trash-scrim", closeDlg, func(c *ui.Context) {
			design.NewAlertDialog("settings-empty-trash-dlg").
				Title("Empty Trash?").
				Description(fmt.Sprintf("Permanently delete %s in Trash? This action cannot be undone.", formatItemCount(totalTrash))).
				OnEscape(closeDlg).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("settings-empty-cancel").
							Size(design.ButtonSm).
							Label("Cancel").
							OnClick(closeDlg).
							Render(c).
							AutoFocus()
						design.DestructiveButton("settings-empty-confirm").
							Size(design.ButtonSm).
							Label("Delete permanently").
							OnClick(confirm).
							Render(c).
							TabStop(false)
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

const (
	cliInstallScriptCmd = "curl -fsSL https://raw.githubusercontent.com/Lynrando/Mote/main/scripts/install_cli.sh | bash"
	cliGoInstallCmd     = "go install -tags cli github.com/Lynrando/Mote/cmd/mote@latest"
	cliSkillInstallCmd  = "mote skill install"
	mcpStdioConfigJSON  = "{\n  \"mcpServers\": {\n    \"mote\": {\n      \"command\": \"mote\",\n      \"args\": [\"mcp\"]\n    }\n  }\n}"
)

// renderSettingsCLIMCPSections renders the strictly read-only CLI & MCP setup reference inside
// Sync & Data → Developer tools so desktop chrome stays calm while power users still have one-click copy.
func (a *App) renderSettingsCLIMCPSections(c *ui.Context) {
	mcpEndpoint := a.localMCPEndpoint()

	renderCodeSnippet := func(id, title, copyLabel, code string) {
		ui.Column(c).Key(id).FillWidth().Gap(6).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
				ui.Text(c, title).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(12.5).
					FontWeight(500).
					TextColor(design.ColorForeground())

				design.GhostButton(id + "-copy").
					Size(design.ButtonXs).
					Height(24).
					Icon("copy").
					Label("Copy").
					Tooltip(copyLabel).
					OnClick(func() {
						c.WriteClipboard(code)
						a.ToastInfo("Copied to clipboard")
					}).
					Render(c).
					Label(copyLabel)
			})

			ui.Box(c).Key(id+"-box").
				FillWidth().
				Padding(10, 12).
				Radius(design.SurfaceRadiusControl()).
				Background(design.ColorSurfaceSubtle()).
				Border(0.75, design.ColorCardBorder()).
				Children(func() {
					ui.Text(c, code).
						Font(theme.MonoFamily()).
						FontSize(12).
						FixedLineHeight(18).
						TextColor(design.ColorForeground())
				})
		})
	}

	ui.Column(c).Key("settings-card-cli-mcp").FillWidth().Children(func() {
		// Section 1: CLI & Agent Skill (read-only setup reference)
		ui.Column(c).Key("settings-cli-section").
			FillWidth().
			Padding(16, 20).
			Gap(12).
			Children(func() {
				ui.Column(c).FillWidth().Gap(3).Children(func() {
					ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
						design.Icon(c, "terminal", 14.5, design.ColorMutedForeground())
						ui.Text(c, "CLI & Agent Skill").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(13.5).
							FontWeight(600).
							TextColor(design.ColorForeground())
					})
					ui.Text(c, "Install the standalone mote CLI and Agent skill to read, edit, and build rich notes from your terminal or external agents.").
						Font(theme.UIFamily()).
						FontSize(12).
						FixedLineHeight(17).
						TextColor(design.ColorMutedForeground())
				})

				renderCodeSnippet("settings-cli-install", "Install CLI", "Copy CLI install", cliInstallScriptCmd)
				renderCodeSnippet("settings-skill-install", "Install Agent Skill", "Copy skill install", cliSkillInstallCmd)
				renderCodeSnippet("settings-cli-go-install", "Alternative via Go", "Copy Go install", cliGoInstallCmd)
			})

		design.Separator(c)

		// Section 2: MCP Server (read-only stdio + local HTTP reference)
		ui.Column(c).Key("settings-mcp-section").
			FillWidth().
			Padding(16, 20).
			Gap(12).
			Children(func() {
				ui.Column(c).FillWidth().Gap(3).Children(func() {
					ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
						design.Icon(c, "code", 14.5, design.ColorMutedForeground())
						ui.Text(c, "MCP Server").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(13.5).
							FontWeight(600).
							TextColor(design.ColorForeground())
					})
					ui.Text(c, "Add Mote to any MCP-compatible client via stdio, or connect over local HTTP while Mote is running.").
						Font(theme.UIFamily()).
						FontSize(12).
						FixedLineHeight(17).
						TextColor(design.ColorMutedForeground())
				})

				renderCodeSnippet("settings-mcp-stdio", "Stdio config (Claude Desktop, Cursor, Codex)", "Copy MCP config", mcpStdioConfigJSON)
				renderCodeSnippet("settings-mcp-http", "Local Streamable HTTP endpoint", "Copy MCP endpoint", mcpEndpoint)
			})
	})
}
