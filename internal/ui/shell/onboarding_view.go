package shell

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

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
	onboardingSheetWidth float32 = 604
	onboardingCardWidth  float32 = 548
	onboardingCardRad    float32 = 14
)

var onboardingHotkeyConflicts = []string{
	"CmdOrCtrl+K",
	"CmdOrCtrl+J",
	"CmdOrCtrl+N",
	"CmdOrCtrl+.",
	"CmdOrCtrl+\\",
	"CmdOrCtrl+/",
	"CmdOrCtrl+[",
	"CmdOrCtrl+]",
	"CmdOrCtrl+,",
	"CmdOrCtrl+S",
	"CmdOrCtrl+F",
	"CmdOrCtrl+Shift+H",
	"CmdOrCtrl+D",
	"Ctrl+CmdOrCtrl+D",
	"CmdOrCtrl+Ctrl+D",
	"CmdOrCtrl+Z",
	"CmdOrCtrl+Shift+Z",
	"CmdOrCtrl+Shift+M",
}

// validateRecordedQuickNoteHotkey validates a chord captured by the Settings or Onboarding
// Quick Note hotkey recorder. Returns (acc, errMsg, ok). When ok is false and errMsg is empty,
// the pressed key has no accelerator token and should be silently ignored.
func validateRecordedQuickNoteHotkey(mods ui.Modifiers, key ui.Key) (string, string, bool) {
	if key == ui.KeyUnknown {
		return "", "", false
	}
	keyTok, ok := uiKeyToAcceleratorToken(key)
	if !ok {
		return "", "", false
	}
	if mods&(ui.Cmd|ui.Ctrl|ui.Alt) == 0 {
		return "", "Include at least one modifier key (⌥, ⌘, or ⌃)", false
	}
	acc := formatUIModsAndKeyAccelerator(mods, keyTok)
	if slices.Contains(onboardingHotkeyConflicts, acc) && acc != config.DefaultQuickNoteHotkey {
		return "", fmt.Sprintf("Shortcut %s conflicts with an in-app shortcut", formatOnboardingAccelerator(acc)), false
	}
	return acc, "", true
}

type onboardingImportSummary struct {
	NotesCreated   int
	FoldersCreated int
	BlobsCreated   int
	LinksResolved  int
	SourceName     string
}

// onboardingUIState stores per-*App transient state for the two-step Mote Onboarding flow
// without modifying App's struct layout in app.go and storing ZERO cross-frame ui.Element handles.
type onboardingUIState struct {
	step           int  // 0 = Step 1 (Welcome & Core Preferences), 1 = Step 2 (Bring Existing Notes)
	autoLatched    bool // latches true once auto-shown on fresh empty workspace so Step 2 imports don't dismiss mid-flow
	needsStepFocus bool // focuses primary pill ("Next ↵" / "Get started ↵") once on step entry

	// Step 1: Sync folder selection & shared inline E2EE passphrase/unlock form (local SQLite stays in ~/.mote)
	syncDirOverride      string
	editingSyncDir       bool
	syncDirDraft         string
	syncDirErr           string
	syncDirSaved         bool
	syncDirExisting      bool
	syncDirTouched       bool
	syncDirFocus         bool
	syncAuth             syncAuthForm
	syncStagedCredential string

	// Step 1: Quick Note hotkey recorder
	hotkeyRecording   bool
	hotkeyNeedFocus   bool
	pendingHotkeySet  bool
	pendingHotkeyAcc  string
	hotkeyModified    bool
	hotkeyOverrideVal string
	hotkeyErr         string

	// Step 2: Copy-only import & starter sample workspace state
	importing       bool
	importResult    *onboardingImportSummary
	importErr       string
	seedDemoAllowed bool
	seedDemoEnabled bool

	// Pluggable hooks for deterministic headless tests
	pickSyncDirFn func() (string, error)
	pickImportFn  func() (string, error)
}

var (
	onboardingStateMu  sync.Mutex
	onboardingStateMap = make(map[*App]*onboardingUIState)
)

func (a *App) onboardingUI() *onboardingUIState {
	onboardingStateMu.Lock()
	defer onboardingStateMu.Unlock()
	st, ok := onboardingStateMap[a]
	if !ok {
		st = &onboardingUIState{needsStepFocus: true}
		onboardingStateMap[a] = st
	}
	return st
}

func isFirstRunEmptyWorkspace(snap state.WorkspaceSnapshot, prefs state.UIPrefs) bool {
	return !prefs.OnboardingCompleted &&
		len(snap.Notes) == 0 &&
		len(snap.Folders) == 0 &&
		len(snap.Whiteboards) == 0 &&
		len(userDatabasesInSnapshot(snap)) == 0
}

func userDatabasesInSnapshot(snap state.WorkspaceSnapshot) []string {
	var ids []string
	for _, db := range snap.Databases {
		if db.DeletedAt != nil {
			continue
		}
		if db.ID == "default" && strings.TrimSpace(db.Name) == "" {
			continue
		}
		ids = append(ids, db.ID)
	}
	return ids
}

// SetSeedDemoOnFirstOnboarding enables the starter sample workspace toggle on Step 2 (default ON)
// so a brand-new desktop launch seeds the rich demo dataset upon finishing onboarding.
func (a *App) SetSeedDemoOnFirstOnboarding(enable bool) {
	if a == nil {
		return
	}
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.seedDemoAllowed = enable
	st.seedDemoEnabled = enable
	onboardingStateMu.Unlock()
}

// shouldShowOnboarding reports whether the full-screen first-run / replayed onboarding flow
// should be displayed instead of the two-pane workspace shell.
func (a *App) shouldShowOnboarding() bool {
	if a == nil || a.st == nil {
		return false
	}
	if a.onboardingReplay {
		return true
	}
	if a.onboardingDismissed {
		return false
	}
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	latched := st.autoLatched
	onboardingStateMu.Unlock()
	if latched {
		return true
	}
	prefs := a.st.Prefs()
	if prefs.OnboardingCompleted {
		return false
	}
	return isFirstRunEmptyWorkspace(a.st.Snapshot(), prefs)
}

// OnboardingStep returns the 1-based active onboarding step (1 or 2), or 0 when closed.
func (a *App) OnboardingStep() int {
	if !a.shouldShowOnboarding() {
		return 0
	}
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	step := st.step
	onboardingStateMu.Unlock()
	if step == 1 {
		return 2
	}
	return 1
}

// ReplayOnboarding opens the full-screen onboarding flow from step 1.
func (a *App) ReplayOnboarding() {
	a.closeAllMenus()
	a.onboardingReplay = true
	a.onboardingDismissed = false

	activeSyncDir := strings.TrimSpace(a.SyncStatus().SyncDir)
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.step = 0
	st.needsStepFocus = true
	st.syncDirOverride = activeSyncDir
	st.syncDirDraft = activeSyncDir
	st.syncDirErr = ""
	st.syncDirSaved = activeSyncDir != ""
	st.syncDirExisting = false
	st.syncDirTouched = false
	st.editingSyncDir = false
	st.syncAuth.Reset()
	st.syncStagedCredential = ""
	st.hotkeyRecording = false
	st.hotkeyNeedFocus = false
	st.pendingHotkeySet = false
	st.pendingHotkeyAcc = ""
	st.hotkeyModified = false
	st.hotkeyOverrideVal = ""
	st.hotkeyErr = ""
	st.importErr = ""
	st.importResult = nil
	onboardingStateMu.Unlock()

	if a.route == RouteSettings {
		a.route = routeForTarget(a.st.History().Current())
	}
	a.st.Invalidate()
}

// SetOnboardingSyncDirPicker overrides the native directory picker used by Step 1 "Choose…" / "Change…"
// (primarily for deterministic headless tests).
func (a *App) SetOnboardingSyncDirPicker(fn func() (string, error)) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.pickSyncDirFn = fn
	onboardingStateMu.Unlock()
}

// SetOnboardingImportPicker overrides the native directory/file picker used by Step 2 "Import folder…"
// (primarily for deterministic headless tests).
func (a *App) SetOnboardingImportPicker(fn func() (string, error)) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.pickImportFn = fn
	onboardingStateMu.Unlock()
}

// stagedOnboardingSwitchOpts snapshots staged Step 1 hotkey and encrypted sync folder choices
// into a single WorkspaceSwitchOptions used identically by activateOnboardingWorkspace and EnsureWorkspaceActive.
func (a *App) stagedOnboardingSwitchOpts(keepOnboardingOpen bool) (opts WorkspaceSwitchOptions, clearStaged func()) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	stagedSyncDir := strings.TrimSpace(st.syncDirOverride)
	stagedCred := st.syncStagedCredential
	syncTouched := st.syncDirTouched
	var hkOverride *string
	if st.hotkeyModified {
		val := st.hotkeyOverrideVal
		hkOverride = &val
	}
	onboardingStateMu.Unlock()

	opts = WorkspaceSwitchOptions{
		KeepOnboardingOpen:      keepOnboardingOpen,
		OverrideQuickNoteHotkey: hkOverride,
		SyncDirSet:              syncTouched || stagedSyncDir != "",
		SyncDir:                 stagedSyncDir,
		SyncPassphrase:          stagedCred,
	}
	clearStaged = func() {
		onboardingStateMu.Lock()
		st.editingSyncDir = false
		st.syncDirErr = ""
		st.syncDirTouched = false
		st.syncStagedCredential = ""
		st.hotkeyModified = false
		st.hotkeyOverrideVal = ""
		onboardingStateMu.Unlock()
	}
	return opts, clearStaged
}

func (a *App) activateOnboardingWorkspace() bool {
	if !a.HasWorkspaceSwitcher() {
		return true
	}
	st := a.onboardingUI()
	localDataDir := a.ActiveOrProposedDataDir()

	if a.IsWorkspaceDeferred() {
		opts, clearStaged := a.stagedOnboardingSwitchOpts(true)
		_, err := a.switchWorkspaceLive(localDataDir, opts)
		if err != nil {
			a.ToastError("Failed to initialize workspace", err.Error())
			return false
		}
		clearStaged()
		return true
	}

	onboardingStateMu.Lock()
	stagedSyncDir := strings.TrimSpace(st.syncDirOverride)
	stagedCred := st.syncStagedCredential
	syncTouched := st.syncDirTouched
	var hkOverride *string
	if st.hotkeyModified {
		val := st.hotkeyOverrideVal
		hkOverride = &val
	}
	onboardingStateMu.Unlock()

	if hkOverride != nil {
		acc := *hkOverride
		if err := a.UpdateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &acc}); err != nil {
			a.ToastError("Failed to save Quick Note shortcut", err.Error())
			return false
		}
		onboardingStateMu.Lock()
		st.hotkeyModified = false
		st.hotkeyOverrideVal = ""
		onboardingStateMu.Unlock()
	}
	if syncTouched {
		if stagedSyncDir == "" {
			if err := a.DisconnectSync(); err != nil {
				a.ToastError("Failed to disconnect sync folder", err.Error())
				return false
			}
		} else if _, _, _, err := a.ConfigureSyncDirWithCredential(stagedSyncDir, stagedCred); err != nil {
			a.ToastError("Failed to connect sync folder", err.Error())
			return false
		}
		onboardingStateMu.Lock()
		st.syncDirTouched = false
		st.syncStagedCredential = ""
		onboardingStateMu.Unlock()
	}
	return true
}

func (a *App) advanceOnboardingToStep2() {
	if !a.activateOnboardingWorkspace() {
		return
	}
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.step = 1
	st.needsStepFocus = true
	st.editingSyncDir = false
	st.syncDirErr = ""
	st.hotkeyRecording = false
	st.hotkeyNeedFocus = false
	onboardingStateMu.Unlock()
	a.st.Invalidate()
}

func (a *App) finishOnboarding(navigateHome bool) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	stagedSync := strings.TrimSpace(st.syncStagedCredential) != "" && st.syncDirTouched
	curStep := st.step
	onboardingStateMu.Unlock()

	// If user clicks Skip on Step 1 after staging an encrypted sync passphrase, advance to
	// Step 2 so the newly generated one-time recovery key can be shown and saved instead of lost.
	if !navigateHome && curStep == 0 && stagedSync {
		a.advanceOnboardingToStep2()
		if strings.TrimSpace(a.SyncStatus().PendingRecoveryKey) != "" {
			a.ToastInfo("Save your recovery key before continuing", "Store this one-time key safely in case you forget your passphrase.")
			return
		}
	}

	if !a.activateOnboardingWorkspace() {
		return
	}

	// Never let bare Skip/Enter silently walk past an unacknowledged one-time recovery key.
	if strings.TrimSpace(a.SyncStatus().PendingRecoveryKey) != "" {
		onboardingStateMu.Lock()
		st.step = 1
		onboardingStateMu.Unlock()
		a.ToastInfo("Save your recovery key first", "Click \"I've saved it\" after storing your one-time recovery key.")
		a.st.Invalidate()
		return
	}

	a.onboardingReplay = false
	a.onboardingDismissed = true

	onboardingStateMu.Lock()
	wantSeedDemo := navigateHome && st.seedDemoAllowed && st.seedDemoEnabled
	st.seedDemoAllowed = false
	st.autoLatched = false
	st.step = 0
	st.needsStepFocus = false
	st.editingSyncDir = false
	st.syncDirErr = ""
	st.hotkeyRecording = false
	st.hotkeyNeedFocus = false
	st.pendingHotkeySet = false
	st.pendingHotkeyAcc = ""
	st.hotkeyErr = ""
	onboardingStateMu.Unlock()

	prefs := a.st.Prefs()
	seededDemo := false
	seedFailed := false
	if wantSeedDemo && !prefs.DemoSeeded {
		if ops := a.st.NoteOps(); ops != nil {
			if _, err := ops.SeedDemoWorkspace(context.Background(), noteops.SeedDemoInput{}); err == nil {
				seededDemo = true
				_ = a.st.Refresh(context.Background())
			} else {
				seedFailed = true
				a.ToastError("Could not load demo workspace", err.Error())
			}
		}
	}

	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		if !seedFailed {
			p.DemoSeeded = true
		}
	})
	if navigateHome || seededDemo {
		a.selectedFolderID = ""
		a.NavigateTo(state.NavTarget{Kind: state.NavHome})
		a.route = RouteHome
	} else {
		a.route = routeForTarget(a.st.History().Current())
	}
	a.st.Invalidate()
}

// renderOnboardingView renders the two-step full-screen Calm Onboarding flow
// styled natively with Mote's Apple Glass & Crafted Minimal design system.
func (a *App) renderOnboardingView(c *ui.Context) {
	snap := a.st.Snapshot()
	prefs := a.st.Prefs()
	st := a.onboardingUI()

	onboardingStateMu.Lock()
	if !a.onboardingReplay && !a.onboardingDismissed && !st.autoLatched && isFirstRunEmptyWorkspace(snap, prefs) {
		// Latch auto-triggered onboarding so importing notes on Step 2 doesn't dismiss mid-flow.
		st.autoLatched = true
		st.step = 0
		st.needsStepFocus = true
	}
	step := st.step
	wantPrimaryFocus := st.needsStepFocus
	st.needsStepFocus = false
	syncDirOverride := st.syncDirOverride
	syncDirSaved := st.syncDirSaved
	editingSyncDir := st.editingSyncDir
	hotkeyRecording := st.hotkeyRecording
	importing := st.importing
	seedDemoAllowed := st.seedDemoAllowed && !prefs.DemoSeeded
	seedDemoEnabled := st.seedDemoEnabled
	var importRes *onboardingImportSummary
	if st.importResult != nil {
		cp := *st.importResult
		importRes = &cp
	}
	importErr := st.importErr
	onboardingStateMu.Unlock()

	bar := c.TitleBar()
	topPad := max(bar.Height-28, 14)
	trafficSafe := max(bar.Left+8, 76)
	actionHandledThisFrame := false

	isGlass := theme.IsGlassSurface()
	sheetRad := design.SurfaceRadiusCard() + 2
	if isGlass {
		sheetRad = 22
	}

	root := ui.Box(c).Key("calm-onboarding-root").
		Fill().
		Background(design.ColorSurfaceWindowBackdrop())

	root.Children(func() {
		renderOnboardingBackdropLayer(c)

		// Frameless top drag strip clearing macOS traffic lights.
		ui.Row(c).Key("onboarding-top-bar").
			Absolute().
			Top(topPad).
			Left(24).
			Right(28).
			AlignItems(ui.Center).
			Children(func() {
				ui.Row(c).Key("onboarding-drag-strip").
					Grow(1).
					MinWidth(trafficSafe).
					Height(34).
					DragWindow()
			})

		// Top-anchored centered macOS Welcome Sheet.
		// Using viewport-derived top padding instead of Justify(ui.Center) keeps the hero
		// and top preference row at exact 0pt vertical displacement when inline editors expand.
		_, winH := c.Size()
		stageTop := topPad + 28
		availH := winH - stageTop - 28
		stagePadTop := float32(20)
		if availH > 620 {
			stagePadTop = min(max((availH-600)*0.40, 20), 96)
		}

		ui.Scroll(c).Key("onboarding-stage-scroll").
			Absolute().
			Top(stageTop).
			Bottom(16).
			Left(0).
			Right(0).
			Children(func() {
				ui.Column(c).Key("onboarding-stage").
					FillWidth().
					AlignItems(ui.Center).
					Justify(ui.Start).
					Padding(stagePadTop, 28, 28, 28).
					Children(func() {
						sheet := ui.Column(c).Key("onboarding-welcome-sheet").
							Width(onboardingSheetWidth).
							Radius(sheetRad).
							Background(design.ColorSurfaceCard()).
							Border(0.75, design.ColorCardBorder())
						if isGlass {
							design.ApplyShadows(sheet, design.ShadowIsland())
						} else {
							design.ApplyShadows(sheet, design.ShadowCardRest())
						}

						sheet.Children(func() {
							design.InRaised(func() {
								// Integrated sheet top bar: subtle step indicator left + quiet Skip right.
								ui.Row(c).Key("onboarding-sheet-header").
									FillWidth().
									Padding(16, 24, 0, 24).
									AlignItems(ui.Center).
									Justify(ui.SpaceBetween).
									Children(func() {
										renderOnboardingStepDots(c, step)
										if renderOnboardingSubtleAction(c, "onboarding-skip-btn", "Skip") {
											actionHandledThisFrame = true
											a.finishOnboarding(false)
										}
									})

								// Main step body
								ui.Column(c).Key("onboarding-sheet-body").
									FillWidth().
									Padding(12, 28, 24, 28).
									AlignItems(ui.Center).
									Children(func() {
										if step == 0 {
											a.renderOnboardingStep1(c, snap, prefs, st, syncDirOverride, syncDirSaved, editingSyncDir)
										} else {
											a.renderOnboardingStep2(c, st, importing, importRes, importErr, seedDemoAllowed, seedDemoEnabled)
										}
									})

								// Integrated sheet footer with hairline divider: Back (Step 2) left + Primary CTA right.
								ui.Row(c).Key("onboarding-sheet-footer").
									FillWidth().
									Padding(14, 28, 18, 28).
									BorderWidth(0.5, 0, 0, 0).
									BorderColor(design.ColorSurfaceRim()).
									AlignItems(ui.Center).
									Justify(ui.SpaceBetween).
									Children(func() {
										if step == 1 {
											if renderOnboardingGlassPill(c, "onboarding-prev-btn", "Back", false) {
												actionHandledThisFrame = true
												onboardingStateMu.Lock()
												st.step = 0
												st.needsStepFocus = true
												onboardingStateMu.Unlock()
												a.st.Invalidate()
											}
										} else {
											ui.Box(c).Key("onboarding-step-spacer").Width(1)
										}

										if step == 0 {
											if renderOnboardingPrimaryPill(c, "onboarding-next-btn", "Next ↵", wantPrimaryFocus) {
												actionHandledThisFrame = true
												a.advanceOnboardingToStep2()
											}
										} else {
											if renderOnboardingPrimaryPill(c, "onboarding-finish-btn", "Get started ↵", wantPrimaryFocus) {
												actionHandledThisFrame = true
												a.finishOnboarding(true)
											}
										}
									})
							})
						})
					})
			})
	})

	// Keyboard shortcuts scoped to Onboarding
	if !actionHandledThisFrame {
		onboardingStateMu.Lock()
		editingDirNow := st.editingSyncDir
		authOpenNow := st.syncAuth.Active()
		recordingNow := st.hotkeyRecording
		curStep := st.step
		onboardingStateMu.Unlock()

		if c.Shortcut(0, ui.KeyEscape) {
			if authOpenNow {
				onboardingStateMu.Lock()
				st.syncAuth.Reset()
				onboardingStateMu.Unlock()
				a.st.Invalidate()
			} else if editingDirNow {
				onboardingStateMu.Lock()
				st.editingSyncDir = false
				st.syncDirFocus = false
				st.syncDirErr = ""
				onboardingStateMu.Unlock()
				a.st.Invalidate()
			} else if recordingNow {
				onboardingStateMu.Lock()
				st.hotkeyRecording = false
				st.hotkeyNeedFocus = false
				st.hotkeyErr = ""
				onboardingStateMu.Unlock()
				a.st.Invalidate()
			}
		} else if !editingDirNow && !authOpenNow && !recordingNow && !hotkeyRecording && !c.FocusTakesText() &&
			c.Shortcut(0, ui.KeyEnter) {
			if curStep == 0 {
				a.advanceOnboardingToStep2()
			} else {
				a.finishOnboarding(true)
			}
		}
	}
}

// --- Step 1: Welcome & Core Preferences ---

func (a *App) renderOnboardingStep1(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	st *onboardingUIState,
	syncDirOverride string,
	syncDirSaved bool,
	editingSyncDir bool,
) {
	ui.Column(c).Key("onboarding-step-1").
		FillWidth().
		AlignItems(ui.Center).
		Gap(22).
		Transition(design.WithMotion(c, design.TransitionOnboardingStep(false))).
		Children(func() {
			// Centered hero: new 60x60 P3 Mind Flow icon + bold "Mote" + calm subtitle.
			ui.Column(c).Key("onboarding-hero-1").
				AlignItems(ui.Center).
				Gap(8).
				Children(func() {
					renderOnboardingMoteLogo(c, 60)

					ui.Text(c, "Mote").
						Key("onboarding-title").
						Font(theme.UIFamily()).
						FontSize(30).
						FontWeight(700).
						LetterSpacing(-0.6).
						TextColor(design.ColorForeground()).
						SingleLine()

					ui.Text(c, "A fast, calm local workspace for your notes.").
						Key("onboarding-subtitle").
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(400).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				})

			// Grouped Essentials panel (Sync folder + Quick Note shortcut).
			renderOnboardingGroupedPanel(c, "onboarding-step1-cards", func() {
				a.renderOnboardingSyncDirCard(c, st, syncDirOverride, syncDirSaved, editingSyncDir)
				renderOnboardingRowDivider(c)
				a.renderOnboardingHotkeyCard(c, snap, st)
			})

			// Live Visual Appearance section (Surface style thumbnails + Theme mode).
			a.renderOnboardingAppearanceSection(c, prefs)
		})
}

func (a *App) renderOnboardingAppearanceSection(c *ui.Context, prefs state.UIPrefs) {
	isGlass := theme.IsGlassSurface()
	isDark := theme.Dark()
	curMode := contracts.ParseThemeMode(string(prefs.ThemeMode))

	ui.Column(c).Key("onboarding-appearance-section").
		FillWidth().
		Gap(10).
		Children(func() {
			// Header row: "Appearance" left + segmented System / Light / Dark switcher right.
			ui.Row(c).Key("onboarding-appearance-header").
				FillWidth().
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Children(func() {
					ui.Text(c, "Appearance").
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground()).
						SingleLine()

					ui.Row(c).Key("onboarding-theme-segment").
						Padding(2.5).
						Radius(9).
						Background(design.ColorSurfaceSubtle()).
						Border(0.5, design.ColorBorder()).
						Gap(2).
						AlignItems(ui.Center).
						Children(func() {
							modes := []struct {
								mode  contracts.ThemeMode
								label string
								key   string
							}{
								{contracts.ThemeSystem, "System", "onboarding-theme-system"},
								{contracts.ThemeLight, "Light", "onboarding-theme-light"},
								{contracts.ThemeDark, "Dark", "onboarding-theme-dark"},
							}
							for _, m := range modes {
								active := curMode == m.mode
								seg := ui.ButtonBase(c.Key(m.key)).
									Label(m.label).
									Height(24).
									PaddingX(10).
									Radius(7).
									Center().
									Cursor(ui.CursorPointer).
									FocusRing(false)
								if active {
									seg.Background(design.ColorSurfaceCard()).
										Border(0.5, design.ColorCardBorder())
								} else if seg.Hovered() {
									seg.Background(design.ColorWashHover())
								}
								fg := design.ColorMutedForeground()
								fw := 500
								if active {
									fg = design.ColorForeground()
									fw = 600
								} else if seg.Hovered() {
									fg = design.ColorForeground()
								}
								seg.Children(func() {
									ui.Text(c, m.label).
										Font(theme.UIFamily()).
										FontSize(11.5).
										FontWeight(fw).
										TextColor(fg).
										SingleLine()
								})
								if seg.Clicked() {
									a.SetThemeMode(m.mode)
								}
							}
						})
				})

			// Two live miniature workspace surface preview cards side-by-side.
			ui.Row(c).Key("onboarding-surface-grid").
				FillWidth().
				Gap(12).
				Children(func() {
					renderOnboardingSurfaceOption(
						c,
						"onboarding-surface-glass",
						"Apple Glass",
						"Frosted floating layers",
						isGlass,
						func() { a.SetSurfaceMaterial(theme.SurfaceGlass) },
						func(p *ui.Painter, r ui.Rect) { drawOnboardingSurfaceThumb(p, r, true, isDark) },
					)
					renderOnboardingSurfaceOption(
						c,
						"onboarding-surface-minimal",
						"Crafted Minimal",
						"Warm neutral paper",
						!isGlass,
						func() { a.SetSurfaceMaterial(theme.SurfaceMinimal) },
						func(p *ui.Painter, r ui.Rect) { drawOnboardingSurfaceThumb(p, r, false, isDark) },
					)
				})
		})
}

func renderOnboardingSurfaceOption(
	c *ui.Context,
	key, title, subtitle string,
	active bool,
	onClick func(),
	paintFn func(p *ui.Painter, r ui.Rect),
) {
	btn := ui.ButtonBase(c.Key(key)).
		Label(title).
		Grow(1).
		Shrink(1).
		MinWidth(0).
		Padding(10, 12).
		Radius(12).
		Row().
		Gap(12).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		FocusRing(false).
		OnClick(onClick)

	hovered := btn.Hovered()
	borderCol := design.ColorBorder()
	const borderW = float32(1.5) // Constant border width across rest/hover/active for 0pt layout jitter.
	bg := design.ColorSurfaceSubtle()
	if active {
		borderCol = design.ColorBrandAccent()
		bg = design.ColorSurfaceCard()
	} else if hovered {
		borderCol = design.Alpha(design.ColorForeground(), 0.22)
		bg = design.ColorWashHover()
	}
	btn.Background(bg).Border(borderW, borderCol).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if active {
		design.ApplyShadows(btn, []design.ShadowSpec{
			design.ShadowRing(design.Alpha(design.ColorBrandAccent(), 0.16), 2),
		})
	}

	btn.Children(func() {
		// Miniature proportional live workspace thumbnail (84x54)
		thumb := ui.Box(c).
			Size(84, 54).
			Radius(7).
			Shrink(0).
			Clip()
		thumb.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Clip(r, 7, func() {
				paintFn(p, r)
			})
			strokeCol := theme.RGBF(0, 0, 0, 0.10)
			if theme.Dark() {
				strokeCol = theme.RGBF(255, 255, 255, 0.12)
			}
			p.Stroke(r, strokeCol, 7, 0.75)
		})

		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
				ui.Text(c, title).
					Font(theme.UIFamily()).
					FontSize(13).
					FontWeight(600).
					TextColor(design.ColorForeground()).
					SingleLine()

				// Reserve fixed 14x14 slot for active check indicator (0pt layout jitter).
				ui.Row(c).Size(14, 14).Radius(design.RadiusPill).Center().Shrink(0).
					Background(func() ui.Color {
						if active {
							return design.ColorBrandAccent()
						}
						return ui.Transparent
					}()).
					Children(func() {
						if active {
							design.Icon(c, "check", 9, design.ColorBrandAccentForeground())
						}
					})
			})
			ui.Text(c, subtitle).
				Font(theme.UIFamily()).
				FontSize(11).
				TextColor(design.ColorMutedForeground()).
				SingleLine()
		})
	})
}

func drawOnboardingSurfaceThumb(p *ui.Painter, r ui.Rect, isGlass, dark bool) {
	if isGlass {
		if dark {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 140,
				Stops: []ui.GradientStop{
					{Color: theme.Hex(0x101726), At: 0.0},
					{Color: theme.Hex(0x0b0f19), At: 1.0},
				},
			}, 0)
		} else {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 140,
				Stops: []ui.GradientStop{
					{Color: theme.Hex(0xdce8fa), At: 0.0},
					{Color: theme.Hex(0xe8effb), At: 1.0},
				},
			}, 0)
		}
		pad := float32(4.5)
		gap := float32(3.5)
		islandR := float32(4.5)
		sbW := r.W * 0.31
		sbRect := ui.Rect{X: r.X + pad, Y: r.Y + pad, W: sbW, H: r.H - 2*pad}
		mainRect := ui.Rect{X: sbRect.X + sbRect.W + gap, Y: r.Y + pad, W: r.W - 2*pad - sbW - gap, H: r.H - 2*pad}

		if dark {
			p.Fill(sbRect, theme.RGBF(32, 46, 76, 0.82), islandR)
			p.Stroke(sbRect, theme.RGBF(255, 255, 255, 0.16), islandR, 0.6)
			p.Fill(mainRect, theme.RGBF(22, 28, 42, 0.94), islandR)
			p.Stroke(mainRect, theme.RGBF(255, 255, 255, 0.14), islandR, 0.6)
		} else {
			p.Fill(sbRect, theme.RGBF(242, 247, 255, 0.82), islandR)
			p.Stroke(sbRect, theme.RGBF(255, 255, 255, 0.92), islandR, 0.7)
			p.Fill(mainRect, theme.RGBF(255, 255, 255, 0.96), islandR)
			p.Stroke(mainRect, theme.RGBF(255, 255, 255, 0.96), islandR, 0.7)
		}

		// Tiny traffic lights inside sidebar island
		drawOnboardingMiniTrafficLights(p, sbRect.X+4, sbRect.Y+4.5)

		pillBg := theme.Hex(0xffffff)
		accentCol := theme.Hex(0x007aff)
		mutedBar := theme.RGBF(15, 23, 42, 0.16)
		titleCol := theme.Hex(0x181b22)
		if dark {
			pillBg = theme.RGBF(255, 255, 255, 0.13)
			accentCol = theme.Hex(0x409cff)
			mutedBar = theme.RGBF(255, 255, 255, 0.20)
			titleCol = theme.Hex(0xf1f5f9)
		}
		p.Fill(ui.Rect{X: sbRect.X + 3.5, Y: sbRect.Y + 12, W: sbRect.W - 7, H: 7}, pillBg, 2.5)
		p.Fill(ui.Rect{X: sbRect.X + 6, Y: sbRect.Y + 14.5, W: sbRect.W * 0.48, H: 2}, accentCol, 1)
		p.Fill(ui.Rect{X: sbRect.X + 5.5, Y: sbRect.Y + 23, W: sbRect.W * 0.56, H: 2}, mutedBar, 1)
		p.Fill(ui.Rect{X: sbRect.X + 5.5, Y: sbRect.Y + 29, W: sbRect.W * 0.42, H: 2}, mutedBar, 1)

		// Main pane prose skeleton
		p.Fill(ui.Rect{X: mainRect.X + 6, Y: mainRect.Y + 8, W: mainRect.W * 0.46, H: 3.5}, titleCol, 1.75)
		p.Fill(ui.Rect{X: mainRect.X + 6, Y: mainRect.Y + 15, W: mainRect.W * 0.28, H: 4}, design.Alpha(accentCol, 0.22), 2)
		for i, frac := range []float32{0.78, 0.66, 0.52} {
			y := mainRect.Y + 23 + float32(i)*5.5
			p.Fill(ui.Rect{X: mainRect.X + 6, Y: y, W: mainRect.W * frac, H: 2.2}, mutedBar, 1.1)
		}
		return
	}

	// Crafted Minimal thumbnail: warm stone flat sidebar + crisp hairline + paper canvas.
	sbBg := theme.Hex(0xf4f3ee)
	paperBg := theme.Hex(0xffffff)
	divCol := theme.Hex(0xe5e4de)
	pillBg := theme.RGBF(24, 24, 27, 0.08)
	inkCol := theme.Hex(0x18181b)
	mutedBar := theme.RGBF(24, 24, 27, 0.16)
	if dark {
		sbBg = theme.Hex(0x141416)
		paperBg = theme.Hex(0x1c1c20)
		divCol = theme.RGBF(255, 255, 255, 0.10)
		pillBg = theme.RGBF(255, 255, 255, 0.11)
		inkCol = theme.Hex(0xf4f4f5)
		mutedBar = theme.RGBF(255, 255, 255, 0.20)
	}
	sbW := r.W * 0.34
	p.Fill(ui.Rect{X: r.X, Y: r.Y, W: sbW, H: r.H}, sbBg, 0)
	p.Fill(ui.Rect{X: r.X + sbW, Y: r.Y, W: r.W - sbW, H: r.H}, paperBg, 0)
	p.Fill(ui.Rect{X: r.X + sbW, Y: r.Y, W: 0.75, H: r.H}, divCol, 0)

	drawOnboardingMiniTrafficLights(p, r.X+5, r.Y+5.5)
	p.Fill(ui.Rect{X: r.X + 4, Y: r.Y + 14, W: sbW - 8, H: 7.5}, pillBg, 2.5)
	p.Fill(ui.Rect{X: r.X + 6.5, Y: r.Y + 16.7, W: sbW * 0.48, H: 2}, inkCol, 1)
	p.Fill(ui.Rect{X: r.X + 6.5, Y: r.Y + 26, W: sbW * 0.52, H: 2}, mutedBar, 1)
	p.Fill(ui.Rect{X: r.X + 6.5, Y: r.Y + 32, W: sbW * 0.38, H: 2}, mutedBar, 1)

	mainX := r.X + sbW + 8
	mainW := r.W - sbW - 16
	p.Fill(ui.Rect{X: mainX, Y: r.Y + 11, W: mainW * 0.56, H: 3.5}, inkCol, 1.75)
	for i, frac := range []float32{0.88, 0.74, 0.60, 0.44} {
		y := r.Y + 20 + float32(i)*6
		p.Fill(ui.Rect{X: mainX, Y: y, W: mainW * frac, H: 2.2}, mutedBar, 1.1)
	}
}

func drawOnboardingMiniTrafficLights(p *ui.Painter, x, y float32) {
	cols := [3]ui.Color{theme.Hex(0xff5f57), theme.Hex(0xfebc2e), theme.Hex(0x28c840)}
	for i, col := range cols {
		p.Fill(ui.Rect{X: x + float32(i)*4.8, Y: y, W: 3.2, H: 3.2}, col, 1.6)
	}
}

func (a *App) renderOnboardingSyncDirCard(
	c *ui.Context,
	st *onboardingUIState,
	syncDirOverride string,
	syncDirSaved bool,
	editingSyncDir bool,
) {
	rawSyncDir := strings.TrimSpace(syncDirOverride)
	if rawSyncDir == "" && !a.IsWorkspaceDeferred() {
		if active := strings.TrimSpace(a.SyncStatus().SyncDir); active != "" {
			rawSyncDir = active
		}
	}

	onboardingStateMu.Lock()
	syncDirExisting := st.syncDirExisting
	authSnap := st.syncAuth
	st.syncAuth.focusInput = false
	st.syncAuth.focusConfirm = false
	onboardingStateMu.Unlock()

	pendingRecKey := ""
	if !a.IsWorkspaceDeferred() {
		pendingRecKey = a.SyncStatus().PendingRecoveryKey
	}

	const (
		obFooterNone = iota
		obFooterSetup
		obFooterUnlock
		obFooterEditDir
		obFooterRecovery
		obFooterExisting
		obFooterSaved
	)
	activeFooterKind := obFooterNone
	switch {
	case authSnap.mode == syncAuthSetupNew:
		activeFooterKind = obFooterSetup
	case authSnap.mode == syncAuthUnlockExisting:
		activeFooterKind = obFooterUnlock
	case editingSyncDir:
		activeFooterKind = obFooterEditDir
	case pendingRecKey != "":
		activeFooterKind = obFooterRecovery
	case syncDirExisting && rawSyncDir != "":
		activeFooterKind = obFooterExisting
	case syncDirSaved && rawSyncDir != "":
		activeFooterKind = obFooterSaved
	}

	footerFn := func() {
		slot := ui.Box(c).Key("onboarding-sync-footer-slot").FillWidth().Shrink(0)
		lastKind := ui.Local(slot, "kind", func() int { return obFooterNone })
		lastRecKey := ui.Local(slot, "recKey", func() string { return "" })
		if activeFooterKind != obFooterNone {
			*lastKind = activeFooterKind
		}
		if pendingRecKey != "" {
			*lastRecKey = pendingRecKey
		}
		renderKind := *lastKind
		slot.Children(func() {
			design.Disclosure(c, "onboarding-sync-footer-disclosure", activeFooterKind != obFooterNone, func() {
				switch renderKind {
				case obFooterSetup:
					ui.Column(c).Key("onboarding-sync-setup").
						FillWidth().
						Padding(10, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorSurfaceRim()).
						Gap(8).
						Children(func() {
							renderSyncSetupBody(c, syncSetupCallbacks{
								keyPrefix:        "onboarding-sync",
								passPlaceholder:  "Passphrase (8+ chars)",
								targetDir:        authSnap.pendingDir,
								passDraft:        authSnap.passDraft,
								confirmDraft:     authSnap.confirmDraft,
								errText:          authSnap.errText,
								autoFocus:        authSnap.focusInput,
								autoFocusConfirm: authSnap.focusConfirm,
								showPass:         authSnap.showPass,
								showConfirm:      authSnap.showConfirm,
								onPassChange: func(v string) {
									onboardingStateMu.Lock()
									st.syncAuth.passDraft = v
									st.syncAuth.errText = ""
									onboardingStateMu.Unlock()
								},
								onConfirmChange: func(v string) {
									onboardingStateMu.Lock()
									st.syncAuth.confirmDraft = v
									st.syncAuth.errText = ""
									onboardingStateMu.Unlock()
								},
								onTogglePass: func(show bool) {
									onboardingStateMu.Lock()
									st.syncAuth.showPass = show
									onboardingStateMu.Unlock()
									a.st.Invalidate()
								},
								onToggleConfirm: func(show bool) {
									onboardingStateMu.Lock()
									st.syncAuth.showConfirm = show
									onboardingStateMu.Unlock()
									a.st.Invalidate()
								},
								onPassSubmit: func() {
									onboardingStateMu.Lock()
									st.syncAuth.focusConfirm = true
									onboardingStateMu.Unlock()
									a.st.Invalidate()
								},
								onSubmit: func() { a.submitOnboardingSyncSetup(st) },
								onCancel: func() {
									onboardingStateMu.Lock()
									st.syncAuth.Reset()
									onboardingStateMu.Unlock()
									a.st.Invalidate()
								},
							})
						})
				case obFooterUnlock:
					ui.Column(c).Key("onboarding-sync-unlock").
						FillWidth().
						Padding(10, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorSurfaceRim()).
						Gap(8).
						Children(func() {
							renderSyncUnlockBody(c, syncUnlockCallbacks{
								keyPrefix:  "onboarding-sync",
								targetDir:  authSnap.pendingDir,
								credDraft:  authSnap.passDraft,
								errText:    authSnap.errText,
								autoFocus:  authSnap.focusInput,
								showCred:   authSnap.showPass,
								showCancel: true,
								onChange: func(v string) {
									onboardingStateMu.Lock()
									st.syncAuth.passDraft = v
									st.syncAuth.errText = ""
									onboardingStateMu.Unlock()
								},
								onToggleCred: func(show bool) {
									onboardingStateMu.Lock()
									st.syncAuth.showPass = show
									onboardingStateMu.Unlock()
									a.st.Invalidate()
								},
								onSubmit: func() { a.submitOnboardingSyncUnlock(st) },
								onCancel: func() {
									onboardingStateMu.Lock()
									st.syncAuth.Reset()
									onboardingStateMu.Unlock()
									a.st.Invalidate()
								},
							})
						})
				case obFooterEditDir:
					onboardingStateMu.Lock()
					draft := st.syncDirDraft
					syncDirErr := st.syncDirErr
					wantFocus := st.syncDirFocus
					st.syncDirFocus = false
					onboardingStateMu.Unlock()

					edCol := ui.Column(c).Key("onboarding-syncdir-editor").
						FillWidth().
						Padding(10, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorSurfaceRim()).
						Gap(6)
					edCol.Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
								design.TextField(c, "onboarding-syncdir-input", &draft, defaultSyncDirPlaceholder(),
									design.WithFieldSize(design.FieldSm),
									design.WithFieldInvalid(syncDirErr != ""),
									design.WithAutoFocus(wantFocus),
									design.WithOnChange(func(v string) {
										onboardingStateMu.Lock()
										st.syncDirDraft = v
										st.syncDirErr = ""
										onboardingStateMu.Unlock()
									}),
									design.WithOnSubmit(func(v string) {
										a.applyOnboardingSyncDir(v)
									}),
								)
							})

							design.PrimaryButton("onboarding-syncdir-confirm").
								Size(design.ButtonSm).
								Label("Save").
								OnClick(func() {
									onboardingStateMu.Lock()
									cur := st.syncDirDraft
									onboardingStateMu.Unlock()
									a.applyOnboardingSyncDir(cur)
								}).
								Render(c)
							design.GhostButton("onboarding-syncdir-cancel").
								Size(design.ButtonSm).
								Label("Cancel").
								OnClick(func() {
									onboardingStateMu.Lock()
									st.editingSyncDir = false
									st.syncDirFocus = false
									st.syncDirErr = ""
									onboardingStateMu.Unlock()
									a.st.Invalidate()
								}).
								Render(c)
						})
						if syncDirErr != "" {
							ui.Row(c).Key("onboarding-syncdir-err").Gap(6).AlignItems(ui.Center).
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
					if edCol.PressedOutside() {
						onboardingStateMu.Lock()
						st.editingSyncDir = false
						st.syncDirFocus = false
						st.syncDirErr = ""
						onboardingStateMu.Unlock()
						a.st.Invalidate()
					}
				case obFooterRecovery:
					ui.Column(c).Key("onboarding-sync-recovery").
						FillWidth().
						Padding(10, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorSurfaceRim()).
						Children(func() {
							a.renderSyncRecoveryCard(c, "onboarding-sync", *lastRecKey, false)
						})
				case obFooterExisting:
					ui.Row(c).Key("onboarding-syncdir-existing").
						FillWidth().
						Padding(8, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorSurfaceRim()).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							design.Icon(c, "check", 13, design.ColorSuccess())
							ui.Text(c, "Encrypted sync folder unlocked — ready to sync.").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
				case obFooterSaved:
					savedMsg := "Encrypted sync enabled."
					if a.IsWorkspaceDeferred() && a.HasWorkspaceSwitcher() {
						savedMsg = "Encrypted sync ready — will activate when you finish."
					}
					ui.Row(c).Key("onboarding-syncdir-saved").
						FillWidth().
						Padding(8, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorSurfaceRim()).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							design.Icon(c, "lock", 12, design.ColorSuccess())
							ui.Text(c, savedMsg).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
				}
			})
		})
	}

	var badgeFn func()
	if rawSyncDir != "" {
		pillText := compactOnboardingPath(rawSyncDir)
		badgeFn = func() {
			ui.Row(c).Key("onboarding-syncdir-pill").
				Height(21).
				MaxWidth(210).
				Padding(0, 7).
				Radius(6).
				Background(design.ColorSurfaceSubtle()).
				Border(0.5, design.ColorBorder()).
				AlignItems(ui.Center).
				Shrink(1).
				Children(func() {
					ui.Text(c, pillText).
						Font(theme.MonoFamily()).
						FontSize(11).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				})
		}
	}

	subtitle := "Sync via Google Drive, iCloud, or any folder."
	if rawSyncDir != "" {
		subtitle = "End-to-end encrypted sync folder."
	}

	renderOnboardingGlassCard(
		c,
		"onboarding-card-syncdir",
		"folder",
		"Sync folder",
		badgeFn,
		subtitle,
		func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if rawSyncDir != "" {
					design.GhostButton("onboarding-syncdir-clear").
						Size(design.ButtonSm).
						Label("Clear").
						OnClick(func() {
							a.clearOnboardingSyncDir()
						}).
						Render(c)
				}
				btnLabel := "Choose…"
				if rawSyncDir != "" {
					btnLabel = "Change…"
				}
				design.OutlineButton("onboarding-syncdir-change").
					Size(design.ButtonSm).
					Label(btnLabel).
					OnClick(func() {
						onboardingStateMu.Lock()
						st.hotkeyRecording = false
						onboardingStateMu.Unlock()
						a.triggerOnboardingSyncDirPick(rawSyncDir)
					}).
					Render(c)
			})
		},
		footerFn,
	)
}

func (a *App) clearOnboardingSyncDir() {
	st := a.onboardingUI()
	clearFields := func() {
		st.syncDirOverride = ""
		st.syncDirDraft = ""
		st.syncDirErr = ""
		st.editingSyncDir = false
		st.syncDirSaved = false
		st.syncDirExisting = false
		st.syncDirTouched = false
		st.syncAuth.Reset()
		st.syncStagedCredential = ""
	}
	if a.IsWorkspaceDeferred() {
		onboardingStateMu.Lock()
		clearFields()
		onboardingStateMu.Unlock()
		a.st.Invalidate()
		return
	}
	if err := a.DisconnectSync(); err != nil {
		a.ToastError("Failed to disconnect sync folder", err.Error())
		return
	}
	onboardingStateMu.Lock()
	clearFields()
	onboardingStateMu.Unlock()
	a.ToastSuccess("Sync folder cleared")
}

func (a *App) triggerOnboardingSyncDirPick(currentDir string) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	custom := st.pickSyncDirFn
	onboardingStateMu.Unlock()

	a.openSyncDirPicker(
		currentDir,
		custom,
		true,
		"Sync folder selected",
		a.applyOnboardingSyncDir,
		func() {
			onboardingStateMu.Lock()
			st.editingSyncDir = true
			st.syncDirDraft = currentDir
			st.syncDirErr = ""
			st.syncDirFocus = true
			onboardingStateMu.Unlock()
		},
	)
}

func (a *App) applyOnboardingSyncDir(raw string) {
	st := a.onboardingUI()
	reportErr := func(title, msg string) {
		onboardingStateMu.Lock()
		inline := st.editingSyncDir
		if inline {
			st.syncDirErr = msg
		}
		onboardingStateMu.Unlock()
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

	localDataDir := a.ActiveOrProposedDataDir()

	validatedDir, err := config.ValidateSyncDirCandidate(localDataDir, clean)
	if err != nil {
		reportErr("Failed to select sync folder", friendlySyncError(err.Error()))
		return
	}
	insp := syncfolder.InspectSyncFolder(localDataDir, validatedDir)
	switch insp.State {
	case syncfolder.VaultInvalid:
		reportErr("Unsupported sync folder", "Choose an empty folder or an existing encrypted Mote sync folder.")
		return
	case syncfolder.VaultUnlocked:
		if a.IsWorkspaceDeferred() && a.HasWorkspaceSwitcher() {
			onboardingStateMu.Lock()
			st.syncDirOverride = validatedDir
			st.syncDirDraft = validatedDir
			st.syncDirErr = ""
			st.editingSyncDir = false
			st.syncDirSaved = true
			st.syncDirExisting = true
			st.syncDirTouched = true
			st.syncAuth.Reset()
			st.syncStagedCredential = ""
			onboardingStateMu.Unlock()
			a.ToastSuccess("Sync folder selected", compactOnboardingPath(validatedDir))
			return
		}
		savedDir, _, _, cErr := a.ConfigureSyncDirWithCredential(validatedDir, "")
		if cErr != nil {
			reportErr("Failed to connect sync folder", friendlySyncError(cErr.Error()))
			return
		}
		onboardingStateMu.Lock()
		st.syncDirOverride = savedDir
		st.syncDirDraft = savedDir
		st.syncDirErr = ""
		st.editingSyncDir = false
		st.syncDirSaved = true
		st.syncDirExisting = true
		st.syncDirTouched = false
		st.syncAuth.Reset()
		st.seedDemoAllowed = false
		st.seedDemoEnabled = false
		onboardingStateMu.Unlock()
		a.ToastSuccess("Sync folder updated", compactOnboardingPath(savedDir))
		return
	case syncfolder.VaultLocked:
		onboardingStateMu.Lock()
		st.syncDirErr = ""
		st.editingSyncDir = false
		st.syncAuth.OpenUnlock(validatedDir, "")
		onboardingStateMu.Unlock()
	case syncfolder.VaultEmpty:
		onboardingStateMu.Lock()
		st.syncDirErr = ""
		st.editingSyncDir = false
		st.syncAuth.OpenSetup(validatedDir, "")
		onboardingStateMu.Unlock()
	}
	a.st.Invalidate()
}

func (a *App) submitOnboardingSyncSetup(st *onboardingUIState) {
	onboardingStateMu.Lock()
	targetDir := st.syncAuth.pendingDir
	pass, errMsg, ok := st.syncAuth.ValidatePassphrasePair()
	if !ok {
		st.syncAuth.errText = errMsg
		onboardingStateMu.Unlock()
		a.st.Invalidate()
		return
	}
	onboardingStateMu.Unlock()

	if a.IsWorkspaceDeferred() && a.HasWorkspaceSwitcher() {
		onboardingStateMu.Lock()
		st.syncDirOverride = targetDir
		st.syncDirDraft = targetDir
		st.syncStagedCredential = pass
		st.syncDirSaved = true
		st.syncDirExisting = false
		st.syncDirTouched = true
		st.syncAuth.Reset()
		onboardingStateMu.Unlock()
		a.ToastSuccess("Sync folder selected", compactOnboardingPath(targetDir))
		return
	}

	savedDir, _, _, err := a.ConfigureSyncDirWithCredential(targetDir, pass)
	if err != nil {
		onboardingStateMu.Lock()
		st.syncAuth.errText = friendlySyncError(err.Error())
		onboardingStateMu.Unlock()
		a.st.Invalidate()
		return
	}
	onboardingStateMu.Lock()
	st.syncDirOverride = savedDir
	st.syncDirDraft = savedDir
	st.syncDirSaved = true
	st.syncDirExisting = false
	st.syncDirTouched = false
	st.syncAuth.Reset()
	onboardingStateMu.Unlock()
	a.ToastSuccess("Sync folder updated", compactOnboardingPath(savedDir))
}

func (a *App) submitOnboardingSyncUnlock(st *onboardingUIState) {
	onboardingStateMu.Lock()
	targetDir := st.syncAuth.pendingDir
	cred := st.syncAuth.passDraft
	onboardingStateMu.Unlock()

	if strings.TrimSpace(cred) == "" {
		onboardingStateMu.Lock()
		st.syncAuth.errText = "Enter your sync passphrase or recovery key."
		onboardingStateMu.Unlock()
		a.st.Invalidate()
		return
	}

	if a.IsWorkspaceDeferred() && a.HasWorkspaceSwitcher() {
		if err := syncfolder.VerifyVaultCredential(targetDir, syncfolder.AutoCredential(cred)); err != nil {
			onboardingStateMu.Lock()
			st.syncAuth.errText = err.Error()
			onboardingStateMu.Unlock()
			a.st.Invalidate()
			return
		}
		onboardingStateMu.Lock()
		st.syncDirOverride = targetDir
		st.syncDirDraft = targetDir
		st.syncStagedCredential = cred
		st.syncDirSaved = true
		st.syncDirExisting = true
		st.syncDirTouched = true
		st.syncAuth.Reset()
		st.seedDemoAllowed = false
		st.seedDemoEnabled = false
		onboardingStateMu.Unlock()
		a.ToastSuccess("Sync folder unlocked", compactOnboardingPath(targetDir))
		return
	}

	savedDir, _, _, err := a.ConfigureSyncDirWithCredential(targetDir, cred)
	if err != nil {
		onboardingStateMu.Lock()
		st.syncAuth.errText = friendlySyncError(err.Error())
		onboardingStateMu.Unlock()
		a.st.Invalidate()
		return
	}
	onboardingStateMu.Lock()
	st.syncDirOverride = savedDir
	st.syncDirDraft = savedDir
	st.syncDirSaved = true
	st.syncDirExisting = true
	st.syncDirTouched = false
	st.syncAuth.Reset()
	st.seedDemoAllowed = false
	st.seedDemoEnabled = false
	onboardingStateMu.Unlock()
	a.ToastSuccess("Sync folder updated", compactOnboardingPath(savedDir))
}

func (a *App) renderOnboardingHotkeyCard(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	st *onboardingUIState,
) {
	curAcc := strings.TrimSpace(snap.DesktopSettings.QuickNoteHotkey)

	// Commit any hotkey recorded or cleared by HandleInput before this frame built.
	onboardingStateMu.Lock()
	pendingSet := st.pendingHotkeySet
	pendingAcc := st.pendingHotkeyAcc
	st.pendingHotkeySet = false
	st.pendingHotkeyAcc = ""
	onboardingStateMu.Unlock()

	if pendingSet {
		acc := pendingAcc
		if err := a.UpdateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &acc}); err != nil {
			onboardingStateMu.Lock()
			st.hotkeyErr = err.Error()
			onboardingStateMu.Unlock()
		} else {
			curAcc = acc
			onboardingStateMu.Lock()
			st.hotkeyErr = ""
			if a.IsWorkspaceDeferred() {
				st.hotkeyModified = true
				st.hotkeyOverrideVal = acc
			}
			onboardingStateMu.Unlock()
			if acc == "" {
				a.ToastSuccess("Quick Note shortcut disabled")
			} else {
				a.ToastSuccess("Quick Note shortcut updated", formatOnboardingAccelerator(acc))
			}
		}
	}

	onboardingStateMu.Lock()
	recording := st.hotkeyRecording
	needFocus := st.hotkeyNeedFocus
	st.hotkeyNeedFocus = false
	hkErr := st.hotkeyErr
	onboardingStateMu.Unlock()

	footerFn := func() {
		hkSlot := ui.Box(c).Key("onboarding-hotkey-status-slot").FillWidth().Shrink(0)
		lastErr := ui.Local(hkSlot, "err", func() string { return "" })
		lastRec := ui.Local(hkSlot, "rec", func() bool { return false })
		if hkErr != "" {
			*lastErr = hkErr
			*lastRec = false
		} else if recording {
			*lastErr = ""
			*lastRec = true
		}
		hkSlot.Children(func() {
			design.Disclosure(c, "onboarding-hotkey-status", hkErr != "" || recording, func() {
				if *lastErr != "" {
					ui.Row(c).Key("onboarding-hotkey-err").
						FillWidth().
						Padding(8, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorBorder()).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							design.Icon(c, "triangle-alert", 13, design.ColorDestructive())
							ui.Text(c, *lastErr).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorDestructive()).
								Grow(1).
								Shrink(1)
						})
				} else if *lastRec {
					ui.Row(c).Key("onboarding-hotkey-hint").
						FillWidth().
						Padding(8, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorBorder()).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							ui.Text(c, "Press a shortcut,").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
							design.Kbd(c, "⌫")
							ui.Text(c, "to remove, or").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
							design.Kbd(c, "Esc")
							ui.Text(c, "to cancel").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
				}
			})
		})
	}

	labelText := formatOnboardingAccelerator(curAcc)
	if recording {
		labelText = "Press shortcut…"
	}
	hasShortcut := curAcc != ""

	renderOnboardingGlassCard(
		c,
		"onboarding-card-hotkey",
		"keyboard",
		"Quick Note",
		nil,
		"Capture a quick thought from any app.",
		func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				hkEl := design.OutlineButton("onboarding-qn-hotkey-btn").
					Size(design.ButtonSm).
					Label(labelText).
					Selected(recording).
					PaddingX(12).
					OnClick(func() {
						onboardingStateMu.Lock()
						st.hotkeyRecording = !st.hotkeyRecording
						st.hotkeyNeedFocus = st.hotkeyRecording
						st.hotkeyErr = ""
						onboardingStateMu.Unlock()
						a.st.Invalidate()
					}).
					Render(c)
				hkEl.MinWidth(156)

				if hasShortcut {
					design.GhostButton("onboarding-qn-hotkey-clear").
						Size(design.ButtonXs).
						Icon("x").
						Tooltip("Disable shortcut").
						OnClick(func() {
							onboardingStateMu.Lock()
							st.pendingHotkeySet = true
							st.pendingHotkeyAcc = ""
							st.hotkeyRecording = false
							st.hotkeyNeedFocus = false
							st.hotkeyErr = ""
							onboardingStateMu.Unlock()
							a.st.Invalidate()
						}).
						Render(c).
						Label("Clear shortcut")
				}

				if recording {
					hkEl.Background(design.ColorBrandAccentSoft())
					design.ApplyFieldEdge(hkEl, false, true, false)
					if hkEl.PressedOutside() {
						onboardingStateMu.Lock()
						st.hotkeyRecording = false
						st.hotkeyNeedFocus = false
						st.hotkeyErr = ""
						onboardingStateMu.Unlock()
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
					onboardingStateMu.Lock()
					isRec := st.hotkeyRecording
					onboardingStateMu.Unlock()
					if !isRec {
						return false
					}
					if ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
						onboardingStateMu.Lock()
						st.hotkeyRecording = false
						st.hotkeyNeedFocus = false
						onboardingStateMu.Unlock()
						a.st.Invalidate()
						return false
					}
					if ev.Key == ui.KeyEscape && ev.Mods == 0 {
						onboardingStateMu.Lock()
						st.hotkeyRecording = false
						st.hotkeyNeedFocus = false
						st.hotkeyErr = ""
						onboardingStateMu.Unlock()
						a.st.Invalidate()
						return true
					}
					if (ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete) && ev.Mods == 0 {
						onboardingStateMu.Lock()
						st.pendingHotkeySet = true
						st.pendingHotkeyAcc = ""
						st.hotkeyRecording = false
						st.hotkeyNeedFocus = false
						st.hotkeyErr = ""
						onboardingStateMu.Unlock()
						a.st.Invalidate()
						return true
					}
					if ev.Key == ui.KeyEnter && ev.Mods == 0 {
						// Absorb bare Enter while recording so Step 1 doesn't advance prematurely.
						return true
					}
					acc, errMsg, ok := validateRecordedQuickNoteHotkey(ev.Mods, ev.Key)
					if !ok {
						if errMsg != "" {
							onboardingStateMu.Lock()
							st.hotkeyErr = errMsg
							onboardingStateMu.Unlock()
							a.st.Invalidate()
						}
						return true
					}
					onboardingStateMu.Lock()
					st.pendingHotkeySet = true
					st.pendingHotkeyAcc = acc
					st.hotkeyRecording = false
					st.hotkeyNeedFocus = false
					st.hotkeyErr = ""
					onboardingStateMu.Unlock()
					a.st.Invalidate()
					return true
				})
			})
		},
		footerFn,
	)
}

func formatUIModsAndKeyAccelerator(mods ui.Modifiers, keyTok string) string {
	return formatUIModsAndKeyAcceleratorWithCmd(mods, ui.Cmd, keyTok)
}

func formatUIModsAndKeyAcceleratorWithCmd(mods, cmdMod ui.Modifiers, keyTok string) string {
	parts := make([]string, 0, 5)
	if mods&cmdMod != 0 {
		parts = append(parts, "CmdOrCtrl")
	}
	if mods&ui.Ctrl != 0 && ui.Ctrl != cmdMod {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	parts = append(parts, keyTok)
	return strings.Join(parts, "+")
}

// formatOnboardingAccelerator formats global accelerator syntax (e.g. "Alt+Space", "CmdOrCtrl+Shift+Q")
// into crisp macOS/desktop keycap labels (e.g. "⌥ Space", "⌘ ⇧ Q"), or "Not set" when disabled.
func formatOnboardingAccelerator(acc string) string {
	tokens := formatAcceleratorTokens(acc)
	if len(tokens) == 0 {
		return "Not set"
	}
	return strings.Join(tokens, " ")
}

// --- Step 2: Bring Existing Notes ---

func (a *App) renderOnboardingStep2(
	c *ui.Context,
	st *onboardingUIState,
	importing bool,
	importRes *onboardingImportSummary,
	importErr string,
	seedDemoAllowed bool,
	seedDemoEnabled bool,
) {
	ui.Column(c).Key("onboarding-step-2").
		FillWidth().
		AlignItems(ui.Center).
		Gap(22).
		Transition(design.WithMotion(c, design.TransitionOnboardingStep(true))).
		Children(func() {
			// Centered hero: compact 44x44 P3 Mote emblem + bold title + concise subtitle.
			ui.Column(c).Key("onboarding-hero-2").
				AlignItems(ui.Center).
				FillWidth().
				Gap(8).
				Children(func() {
					renderOnboardingMoteLogo(c, 44)

					ui.Text(c, "Bring your existing notes").
						Key("onboarding-step2-title").
						Font(theme.UIFamily()).
						FontSize(26).
						FontWeight(700).
						LetterSpacing(-0.5).
						TextColor(design.ColorForeground()).
						TextAlign(ui.Center)

					ui.Text(c, "Originals stay untouched.").
						Key("onboarding-step2-subtitle").
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(400).
						LineHeight(1.5).
						TextColor(design.ColorMutedForeground()).
						TextAlign(ui.Center)
				})

			if recKey := a.SyncStatus().PendingRecoveryKey; recKey != "" {
				ui.Box(c).FillWidth().Children(func() {
					a.renderSyncRecoveryCard(c, "onboarding-step2-sync", recKey, true)
				})
			}

			// Grouped Import & Starter panel.
			renderOnboardingGroupedPanel(c, "onboarding-step2-cards", func() {
				var badgeFn func()
				var footerFn func()

				if importRes != nil {
					countLabel := fmt.Sprintf("%d imported", importRes.NotesCreated)
					bg, fg, _ := design.SemanticTagColors("green")
					badgeFn = func() {
						design.ColoredBadge(countLabel, bg, fg).
							ID("onboarding-import-count-badge").
							Render(c)
					}

					summary := fmt.Sprintf("Imported %d notes, %d folders, %d images",
						importRes.NotesCreated, importRes.FoldersCreated, importRes.BlobsCreated)
					if importRes.LinksResolved > 0 {
						summary += fmt.Sprintf(", %d links resolved", importRes.LinksResolved)
					}
					srcName := importRes.SourceName
					footerFn = func() {
						ui.Row(c).Key("onboarding-import-result").
							FillWidth().
							Padding(10, 0, 0, 0).
							BorderWidth(0.5, 0, 0, 0).
							BorderColor(design.ColorSurfaceRim()).
							Gap(8).
							AlignItems(ui.Center).
							Children(func() {
								ui.Row(c).
									Size(18, 18).
									Radius(design.RadiusPill).
									Background(design.ColorSuccess()).
									Center().
									Shrink(0).
									Children(func() {
										design.Icon(c, "check", 11, design.Pick(design.N0, 0x052e16))
									})
								ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, summary).
										Font(theme.UIFamily()).
										FontSize(12.5).
										FontWeight(500).
										TextColor(design.ColorForeground())
									if srcName != "" {
										ui.Text(c, "Source: "+srcName).
											Font(theme.UIFamily()).
											FontSize(11).
											TextColor(design.ColorMutedForeground()).
											SingleLine()
									}
								})
							})
					}
				} else if importErr != "" {
					errMsg := importErr
					footerFn = func() {
						ui.Row(c).Key("onboarding-import-err").
							FillWidth().
							Padding(10, 0, 0, 0).
							BorderWidth(0.5, 0, 0, 0).
							BorderColor(design.ColorSurfaceRim()).
							Gap(7).
							AlignItems(ui.Center).
							Children(func() {
								design.Icon(c, "triangle-alert", 13, design.ColorDestructive())
								ui.Text(c, errMsg).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorDestructive()).
									Grow(1).
									Shrink(1)
							})
					}
				}

				btnLabel := "Import folder…"
				if importing {
					btnLabel = "Importing…"
				}

				renderOnboardingGlassCard(
					c,
					"onboarding-card-import",
					"folder-input",
					"Markdown folder",
					badgeFn,
					"Obsidian, Typora, or any folder of Markdown files",
					func() {
						design.OutlineButton("onboarding-import-choose").
							Size(design.ButtonSm).
							Label(btnLabel).
							Disabled(importing).
							OnClick(func() {
								a.triggerOnboardingImport(st)
							}).
							Render(c)
					},
					footerFn,
				)

				if seedDemoAllowed {
					renderOnboardingRowDivider(c)
					renderOnboardingGlassCard(
						c,
						"onboarding-card-demo",
						"layers",
						"Demo workspace",
						nil,
						"Include starter notes, a Product Roadmap collection, and an Architecture canvas",
						func() {
							design.Switch(c, "onboarding-demo-switch", seedDemoEnabled,
								design.WithSwitchOnClick(func() {
									onboardingStateMu.Lock()
									st.seedDemoEnabled = !st.seedDemoEnabled
									onboardingStateMu.Unlock()
									a.st.Invalidate()
								}),
							)
						},
						nil,
					)
				}
			})

			// Calm capability highlights strip (zero jargon, zero sparkles icon).
			renderOnboardingCapabilityStrip(c)
		})
}

func renderOnboardingCapabilityStrip(c *ui.Context) {
	items := []struct {
		key      string
		icon     string
		title    string
		subtitle string
	}{
		{"onboarding-cap-notes", "file-text", "Notes", "Markdown & equations"},
		{"onboarding-cap-collections", "layers", "Collections", "Table, board & gallery"},
		{"onboarding-cap-canvas", "shapes", "Canvases", "Spatial notes & ink"},
	}

	ui.Row(c).Key("onboarding-capability-strip").
		FillWidth().
		AlignItems(ui.Stretch).
		Gap(10).
		Children(func() {
			for _, it := range items {
				ui.Column(c).Key(it.key).
					Grow(1).
					Shrink(1).
					MinWidth(0).
					Padding(11, 12).
					Gap(5).
					Radius(11).
					Background(design.ColorSurfaceSubtle()).
					Border(0.5, design.ColorBorder()).
					Children(func() {
						ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
							design.Icon(c, it.icon, 14, design.ColorBrandAccent())
							ui.Text(c, it.title).
								Font(theme.UIFamily()).
								FontSize(12).
								FontWeight(600).
								TextColor(design.ColorForeground()).
								SingleLine()
						})
						ui.Text(c, it.subtitle).
							Font(theme.UIFamily()).
							FontSize(11).
							LineHeight(1.35).
							TextColor(design.ColorMutedForeground()).
							SingleLine()
					})
			}
		})
}

func (a *App) triggerOnboardingImport(st *onboardingUIState) {
	onboardingStateMu.Lock()
	custom := st.pickImportFn
	onboardingStateMu.Unlock()

	if custom != nil {
		chosen, err := custom()
		if err != nil {
			onboardingStateMu.Lock()
			st.importErr = err.Error()
			onboardingStateMu.Unlock()
			a.ToastError("Failed to select import folder", err.Error())
			return
		}
		if strings.TrimSpace(chosen) != "" {
			a.importOnboardingSourcePath(st, chosen)
		}
		return
	}

	go func() {
		var (
			paths    []string
			err      error
			panicHit bool
		)
		func() {
			defer func() {
				if recover() != nil {
					panicHit = true
				}
			}()
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:     "Choose Markdown or Obsidian Folder",
				Directory: true,
				Multiple:  false,
			})
		}()
		if panicHit || err != nil {
			a.ToastInfo("Could not open folder picker", "You can import .md or .zip files later from Settings → Sync & Data.")
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		a.importOnboardingSourcePath(st, paths[0])
	}()
}

// importOnboardingSourcePath performs a strictly read-only copy import of a local Markdown
// directory, .zip archive, or .md file into Mote's local SQLite WAL & CAS store via noteops
// without modifying any original files on disk.
func (a *App) importOnboardingSourcePath(st *onboardingUIState, rawPath string) {
	ops := a.st.NoteOps()
	cleaned := strings.TrimSpace(rawPath)
	if ops == nil || cleaned == "" {
		return
	}

	onboardingStateMu.Lock()
	st.importing = true
	st.importErr = ""
	onboardingStateMu.Unlock()
	a.st.Invalidate()

	go func() {
		defer func() {
			onboardingStateMu.Lock()
			st.importing = false
			onboardingStateMu.Unlock()
			a.st.Invalidate()
		}()

		info, err := os.Stat(cleaned)
		if err != nil {
			a.setOnboardingImportError(st, "Could not read selected path: "+err.Error())
			return
		}

		var res *noteops.ImportResult
		if info.IsDir() {
			zipBytes, mdCount, zipErr := packDirectoryMarkdownToZipCopy(cleaned)
			if zipErr != nil {
				a.setOnboardingImportError(st, "Failed to scan folder: "+zipErr.Error())
				return
			}
			if mdCount == 0 {
				a.setOnboardingImportError(st, "No Markdown (.md) files found in the selected folder")
				return
			}
			res, err = ops.ImportZipBytes(context.Background(), a.st.BlobService(), zipBytes, "")
		} else {
			ext := strings.ToLower(filepath.Ext(cleaned))
			data, readErr := os.ReadFile(cleaned)
			if readErr != nil {
				a.setOnboardingImportError(st, "Failed to read file: "+readErr.Error())
				return
			}
			switch ext {
			case ".zip":
				res, err = ops.ImportZipBytes(context.Background(), a.st.BlobService(), data, "")
			case ".md", ".markdown":
				res, err = ops.ImportMarkdown(context.Background(), noteops.ImportMarkdownInput{
					Files: []noteops.ImportMarkdownFile{{
						Path:    filepath.Base(cleaned),
						Content: string(data),
					}},
				})
			default:
				a.setOnboardingImportError(st, "Only Markdown folders, .md files, and .zip archives are supported")
				return
			}
		}

		if err != nil {
			a.setOnboardingImportError(st, "Import failed: "+err.Error())
			return
		}

		_ = a.st.Refresh(context.Background())

		summary := &onboardingImportSummary{
			SourceName: filepath.Base(cleaned),
		}
		if res != nil {
			summary.NotesCreated = res.NotesCreated
			summary.FoldersCreated = res.FoldersCreated
			summary.BlobsCreated = res.BlobsCreated
			summary.LinksResolved = res.LinksResolved
		}

		onboardingStateMu.Lock()
		st.importResult = summary
		st.importErr = ""
		onboardingStateMu.Unlock()
	}()
}

func (a *App) setOnboardingImportError(st *onboardingUIState, msg string) {
	onboardingStateMu.Lock()
	st.importErr = msg
	onboardingStateMu.Unlock()
}

var onboardingImportImageExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
	".svg":  true,
}

func packDirectoryMarkdownToZipCopy(dirPath string) ([]byte, int, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mdCount := 0

	walkErr := filepath.WalkDir(dirPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dirPath {
			return nil
		}
		name := d.Name()
		if name == "__MACOSX" || strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		isMD := ext == ".md" || ext == ".markdown"
		if !isMD && !onboardingImportImageExts[ext] {
			return nil
		}
		rel, err := filepath.Rel(dirPath, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fw, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		if _, err := fw.Write(data); err != nil {
			return err
		}
		if isMD {
			mdCount++
		}
		return nil
	})
	if walkErr != nil {
		_ = zw.Close()
		return nil, 0, walkErr
	}
	if err := zw.Close(); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), mdCount, nil
}

// --- Shared Calm Apple Glass & Crafted Minimal Onboarding Primitives ---

// renderOnboardingMoteLogo renders Mote's P3 Mind Flow app icon squircle (warm stone paper
// with four crisp vertical rhythm capsules: muted stone, twin deep ink heroes, and Mote Blue accent).
func renderOnboardingMoteLogo(c *ui.Context, size float32) {
	rad := size * 0.255
	dark := theme.Dark()
	borderCol := theme.RGBF(24, 24, 27, 0.10)
	if dark {
		borderCol = theme.RGBF(255, 255, 255, 0.16)
	}
	tile := ui.Box(c).Key("onboarding-mote-logo").
		Size(size, size).
		Radius(rad).
		Border(0.75, borderCol)
	if theme.IsGlassSurface() {
		design.ApplyShadows(tile, design.ShadowIsland())
	} else {
		design.ApplyShadows(tile, design.ShadowCardRest())
	}
	tile.Draw(func(p *ui.Painter, r ui.Rect) {
		// Warm archival stone-paper squircle matching Mote's official macOS App Icon 1:1.
		p.Fill(r, theme.Hex(0xf6f5f0), rad)

		type logoBar struct {
			xFrac, yFrac, hFrac float32
			col                 ui.Color
		}
		barW := r.W * 0.0872
		barR := barW * 0.5
		bars := []logoBar{
			{xFrac: 0.242, yFrac: 0.418, hFrac: 0.242, col: theme.Hex(0xc0c5cf)}, // left stone bar
			{xFrac: 0.385, yFrac: 0.212, hFrac: 0.508, col: theme.Hex(0x18181b)}, // center-left ink hero
			{xFrac: 0.528, yFrac: 0.280, hFrac: 0.508, col: theme.Hex(0x18181b)}, // center-right ink hero
			{xFrac: 0.671, yFrac: 0.340, hFrac: 0.242, col: theme.Hex(0x0f6eff)}, // right Mote Blue accent
		}
		for _, b := range bars {
			p.Fill(ui.Rect{
				X: r.X + r.W*b.xFrac,
				Y: r.Y + r.H*b.yFrac,
				W: barW,
				H: r.H * b.hFrac,
			}, b.col, barR)
		}
	})
}

func renderOnboardingStepDots(c *ui.Context, step int) {
	ui.Row(c).Key("onboarding-progress").
		Gap(6).
		AlignItems(ui.Center).
		Children(func() {
			for i := 0; i < 2; i++ {
				active := i == step
				segW := float32(18)
				segBg := design.Alpha(design.ColorMutedForeground(), 0.24)
				if active {
					segW = 28
					segBg = design.ColorBrandAccent()
				}
				ui.Box(c).
					Key(fmt.Sprintf("onboarding-prog-%d", i)).
					Size(segW, 4).
					Radius(2).
					Background(segBg).
					Transition(design.WithMotion(c, ui.ElementTransition{
						Duration: design.MotionDisclosure,
						Ease:     ui.EaseOut,
						Width:    true,
						Colors:   true,
					}))
			}
		})
}

func renderOnboardingSubtleAction(c *ui.Context, key, label string) bool {
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Height(28).
		PaddingX(11).
		Radius(8).
		Center().
		Cursor(ui.CursorPointer).
		FocusRing(false).
		Shrink(0)
	fg := design.ColorMutedForeground()
	if btn.Pressed() {
		btn.Background(design.ColorWashActive())
		fg = design.ColorForeground()
	} else if btn.Hovered() {
		btn.Background(design.ColorWashHover())
		fg = design.ColorForeground()
	}
	btn.Children(func() {
		ui.Text(c, label).
			Font(theme.UIFamily()).
			FontSize(12.5).
			FontWeight(500).
			TextColor(fg).
			SingleLine()
	})
	return btn.Clicked()
}

func renderOnboardingGroupedPanel(c *ui.Context, key string, body func()) {
	ui.Column(c).Key(key).
		FillWidth().
		Radius(onboardingCardRad).
		Background(design.ColorSurfaceSubtle()).
		Border(0.5, design.ColorBorder()).
		Children(body)
}

func renderOnboardingRowDivider(c *ui.Context) {
	ui.Box(c).
		FillWidth().
		Height(0.5).
		Background(design.ColorSurfaceRim())
}

// renderOnboardingGlassCard renders a grouped preference/import row inside the Welcome Sheet.
func renderOnboardingGlassCard(
	c *ui.Context,
	key string,
	iconName string,
	title string,
	badgeFn func(),
	subtitle string,
	rightFn func(),
	footerFn func(),
) {
	ui.Column(c).Key(key).
		FillWidth().
		Padding(14, 16).
		Gap(10).
		Children(func() {
			ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(12).AlignItems(ui.Center).Children(func() {
					// Tinted brand-accent icon well matching Collection & Settings cards
					ui.Row(c).
						Size(34, 34).
						Radius(9).
						Background(design.ColorBrandAccentSoft()).
						Center().
						Shrink(0).
						Children(func() {
							design.Icon(c, iconName, 16, design.ColorBrandAccent())
						})

					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, title).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								FontWeight(600).
								TextColor(design.ColorForeground()).
								SingleLine()
							if badgeFn != nil {
								badgeFn()
							}
						})
						ui.Text(c, subtitle).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							LineHeight(1.4).
							TextColor(design.ColorMutedForeground())
					})
				})

				if rightFn != nil {
					ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(rightFn)
				}
			})

			if footerFn != nil {
				footerFn()
			}
		})
}

func renderOnboardingGlassPill(c *ui.Context, key, label string, elevated bool) bool {
	isGlass := theme.IsGlassSurface()
	h := float32(32)
	padX := float32(14)
	if elevated {
		h = 36
		padX = 16
	}
	pillR := design.SurfaceRadiusControl()
	if isGlass {
		pillR = design.RadiusPill
	}
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Height(h).
		PaddingX(padX).
		Radius(pillR).
		Row().
		Gap(6).
		Center().
		Cursor(ui.CursorPointer).
		FocusRing(false).
		Shrink(0)

	bg := design.ColorSurfaceSubtle()
	fg := design.ColorMutedForeground()
	if btn.Pressed() {
		bg = design.ColorWashActive()
		fg = design.ColorForeground()
	} else if btn.Hovered() {
		bg = design.ColorWashHover()
		fg = design.ColorForeground()
	}
	btn.Background(bg).Border(0.5, design.ColorBorder())

	btn.Children(func() {
		ui.Text(c, label).
			Font(theme.UIFamily()).
			FontSize(13).
			FontWeight(500).
			TextColor(fg).
			SingleLine()
	})
	return btn.Clicked()
}

func renderOnboardingPrimaryPill(c *ui.Context, key, label string, autoFocus bool) bool {
	isGlass := theme.IsGlassSurface()
	pillR := design.SurfaceRadiusControl()
	if isGlass {
		pillR = design.RadiusPill
	}
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Height(36).
		PaddingX(18).
		Radius(pillR).
		Row().
		Gap(5).
		Center().
		Cursor(ui.CursorPointer).
		FocusRing(false).
		Shrink(0)

	if autoFocus {
		btn.Focus()
	}

	bg := design.ColorBrandAccent()
	if btn.Pressed() {
		bg = design.Alpha(bg, 0.86)
	} else if btn.Hovered() {
		bg = design.Alpha(bg, 0.93)
	}
	btn.Background(bg)
	if isGlass {
		btn.Shadow(0, 6, 16, -4, design.Alpha(design.ColorBrandAccent(), 0.34))
	}

	btn.Children(func() {
		ui.Text(c, label).
			Font(theme.UIFamily()).
			FontSize(13.5).
			FontWeight(600).
			TextColor(design.ColorBrandAccentForeground()).
			SingleLine()
	})
	return btn.Clicked()
}

// compactOnboardingPath shortens a home-prefixed path to "~/.mote" style and keeps long paths legible.
func compactOnboardingPath(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "~/.mote"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		home = filepath.Clean(home)
		cleanNorm := filepath.Clean(clean)
		if cleanNorm == home {
			return "~"
		}
		prefix := home + string(filepath.Separator)
		if strings.HasPrefix(cleanNorm, prefix) {
			return "~/" + filepath.ToSlash(strings.TrimPrefix(cleanNorm, prefix))
		}
	}
	slashed := filepath.ToSlash(clean)
	if len([]rune(slashed)) > 26 {
		base := filepath.Base(clean)
		parent := filepath.Base(filepath.Dir(clean))
		if parent != "" && parent != "." && parent != "/" {
			return "…/" + parent + "/" + base
		}
		return "…/" + base
	}
	return slashed
}
