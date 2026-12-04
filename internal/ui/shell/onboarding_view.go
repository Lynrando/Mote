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
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	onboardingCardWidth float32 = 520
	onboardingCardRad   float32 = 16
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
	st.syncDirSaved = activeSyncDir != ""
	st.syncDirExisting = false
	st.syncDirTouched = false
	st.editingSyncDir = false
	st.syncAuth.Reset()
	st.syncStagedCredential = ""
	st.hotkeyRecording = false
	st.hotkeyNeedFocus = false
	st.pendingHotkeyAcc = ""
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
		_ = a.UpdateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &acc})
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
	st.hotkeyRecording = false
	st.hotkeyNeedFocus = false
	onboardingStateMu.Unlock()
	a.st.Invalidate()
}

func (a *App) finishOnboarding(navigateHome bool) {
	if !a.activateOnboardingWorkspace() {
		return
	}

	a.onboardingReplay = false
	a.onboardingDismissed = true

	st := a.onboardingUI()
	onboardingStateMu.Lock()
	wantSeedDemo := navigateHome && st.seedDemoAllowed && st.seedDemoEnabled
	st.seedDemoAllowed = false
	st.autoLatched = false
	st.step = 0
	st.needsStepFocus = false
	st.editingSyncDir = false
	st.hotkeyRecording = false
	st.hotkeyNeedFocus = false
	st.pendingHotkeyAcc = ""
	st.hotkeyErr = ""
	onboardingStateMu.Unlock()

	prefs := a.st.Prefs()
	seededDemo := false
	if wantSeedDemo && !prefs.DemoSeeded {
		if ops := a.st.NoteOps(); ops != nil {
			if _, err := ops.SeedDemoWorkspace(context.Background(), noteops.SeedDemoInput{}); err == nil {
				seededDemo = true
				_ = a.st.Refresh(context.Background())
			}
		}
	}

	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.DemoSeeded = true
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
	topPad := max(bar.Height-28, 16)
	trafficSafe := max(bar.Left+8, 76)
	actionHandledThisFrame := false

	root := ui.Box(c).Key("calm-onboarding-root").
		Fill().
		Background(design.ColorSurfaceWindowBackdrop())

	root.Children(func() {
		renderOnboardingBackdropLayer(c)

		// Focus-order invariant:
		//   1) primary CTA ("Next ↵" / "Get started ↵") first so auto-focus + Enter advances cleanly;
		//   2) centered step hero & surface-adaptive preference/import cards;
		//   3) bottom-left "Back" (Step 2);
		//   4) top-bar "Skip" last so bare Enter never accidentally skips onboarding.

		// 1. Bottom-right primary accent pill ("Next ↵" / "Get started ↵")
		ui.Row(c).Key("onboarding-footer-right").
			Absolute().
			Bottom(28).
			Right(32).
			AlignItems(ui.Center).
			Children(func() {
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

		// 2. Top-anchored main content stage (Hero + Apple Glass / Minimal cards).
		// Using viewport-derived top padding instead of Justify(ui.Center) prevents the logo,
		// title, and cards from jumping vertically whenever inline editors/recorders expand.
		_, winH := c.Size()
		stageTop := topPad + 36
		availH := winH - stageTop - 78
		stagePadTop := float32(56)
		if availH > 380 {
			stagePadTop = min(max((availH-380)*0.46, 56), 184)
		}
		ui.Column(c).Key("onboarding-stage").
			Absolute().
			Top(stageTop).
			Bottom(78).
			Left(0).
			Right(0).
			AlignItems(ui.Center).
			Justify(ui.Start).
			Padding(stagePadTop, 32, 0, 32).
			Children(func() {
				if step == 0 {
					a.renderOnboardingStep1(c, snap, st, syncDirOverride, syncDirSaved, editingSyncDir)
				} else {
					a.renderOnboardingStep2(c, st, importing, importRes, importErr, seedDemoAllowed, seedDemoEnabled)
				}
			})

		// Centered 2-dash step indicator (— —)
		ui.Row(c).Key("onboarding-progress").
			Absolute().
			Bottom(44).
			Left(0).
			Right(0).
			PassThrough().
			Gap(6).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Children(func() {
				for i := 0; i < 2; i++ {
					active := i == step
					segW := float32(20)
					segBg := design.Alpha(design.ColorMutedForeground(), 0.28)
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

		// 3. Bottom-left glass/subtle "Back" pill on Step 2
		if step == 1 {
			ui.Row(c).Key("onboarding-footer-left").
				Absolute().
				Bottom(28).
				Left(32).
				AlignItems(ui.Center).
				Transition(design.WithMotion(c, design.TransitionRouteFade())).
				Children(func() {
					if renderOnboardingGlassPill(c, "onboarding-prev-btn", "Back", true) {
						actionHandledThisFrame = true
						onboardingStateMu.Lock()
						st.step = 0
						st.needsStepFocus = true
						onboardingStateMu.Unlock()
						a.st.Invalidate()
					}
				})
		}

		// 4. Top frameless draggable strip + top-right "Skip" pill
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

				if renderOnboardingGlassPill(c, "onboarding-skip-btn", "Skip", false) {
					actionHandledThisFrame = true
					a.finishOnboarding(false)
				}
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
	st *onboardingUIState,
	syncDirOverride string,
	syncDirSaved bool,
	editingSyncDir bool,
) {
	ui.Column(c).Key("onboarding-step-1").
		AlignItems(ui.Center).
		Gap(26).
		Transition(design.WithMotion(c, design.TransitionOnboardingStep(false))).
		Children(func() {
			// Centered hero: 56x56 Mote monogram tile + bold "Mote" (34pt) + calm subtitle (14pt).
			ui.Column(c).Key("onboarding-hero-1").
				AlignItems(ui.Center).
				Gap(10).
				Children(func() {
					renderOnboardingMoteLogo(c)

					ui.Text(c, "Mote").
						Key("onboarding-title").
						Font(theme.UIFamily()).
						FontSize(34).
						FontWeight(700).
						LetterSpacing(-0.6).
						TextColor(design.ColorForeground()).
						SingleLine()

					ui.Text(c, "A fast, calm local workspace for your notes.").
						Key("onboarding-subtitle").
						Font(theme.UIFamily()).
						FontSize(14).
						FontWeight(400).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				})

			// 2 stacked Apple Glass / Crafted Minimal preference cards (w=520).
			ui.Column(c).Key("onboarding-step1-cards").
				Width(onboardingCardWidth).
				Gap(10).
				Children(func() {
					a.renderOnboardingSyncDirCard(c, st, syncDirOverride, syncDirSaved, editingSyncDir)
					a.renderOnboardingHotkeyCard(c, snap, st)
				})
		})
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
								keyPrefix:       "onboarding-sync",
								passPlaceholder: "Passphrase (8+ chars)",
								targetDir:       authSnap.pendingDir,
								passDraft:       authSnap.passDraft,
								confirmDraft:    authSnap.confirmDraft,
								errText:         authSnap.errText,
								autoFocus:       authSnap.focusInput,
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
								credDraft:  authSnap.passDraft,
								errText:    authSnap.errText,
								autoFocus:  authSnap.focusInput,
								showCancel: true,
								onChange: func(v string) {
									onboardingStateMu.Lock()
									st.syncAuth.passDraft = v
									st.syncAuth.errText = ""
									onboardingStateMu.Unlock()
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
					wantFocus := st.syncDirFocus
					st.syncDirFocus = false
					onboardingStateMu.Unlock()

					edCol := ui.Column(c).Key("onboarding-syncdir-editor").
						FillWidth().
						Padding(10, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorSurfaceRim()).
						Gap(8)
					edCol.Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
								design.TextField(c, "onboarding-syncdir-input", &draft, "~/Library/CloudStorage/GoogleDrive/Mote",
									design.WithFieldSize(design.FieldSm),
									design.WithAutoFocus(wantFocus),
									design.WithOnChange(func(v string) {
										onboardingStateMu.Lock()
										st.syncDirDraft = v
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
						})
					})
					if edCol.PressedOutside() {
						onboardingStateMu.Lock()
						st.editingSyncDir = false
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
							design.Icon(c, "check", 13, theme.Hex(0x16a34a))
							ui.Text(c, "Encrypted sync folder unlocked — ready to sync.").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
				case obFooterSaved:
					ui.Row(c).Key("onboarding-syncdir-saved").
						FillWidth().
						Padding(8, 0, 0, 0).
						BorderWidth(0.5, 0, 0, 0).
						BorderColor(design.ColorSurfaceRim()).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							design.Icon(c, "lock", 12, theme.Hex(0x16a34a))
							ui.Text(c, "Encrypted sync enabled.").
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
			st.syncDirFocus = true
			onboardingStateMu.Unlock()
		},
	)
}

func (a *App) applyOnboardingSyncDir(raw string) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		a.ToastError("Sync folder path cannot be empty", "Enter a folder path or press Esc to cancel.")
		return
	}

	st := a.onboardingUI()
	localDataDir := a.ActiveOrProposedDataDir()

	validatedDir, err := config.ValidateSyncDirCandidate(localDataDir, clean)
	if err != nil {
		a.ToastError("Failed to select sync folder", err.Error())
		return
	}
	insp := syncfolder.InspectSyncFolder(localDataDir, validatedDir)
	switch insp.State {
	case syncfolder.VaultInvalid:
		a.ToastError("Unsupported sync folder", "Choose an empty folder or an existing encrypted Mote sync folder.")
		return
	case syncfolder.VaultUnlocked:
		if a.IsWorkspaceDeferred() && a.HasWorkspaceSwitcher() {
			onboardingStateMu.Lock()
			st.syncDirOverride = validatedDir
			st.syncDirDraft = validatedDir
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
			a.ToastError("Failed to connect sync folder", cErr.Error())
			return
		}
		onboardingStateMu.Lock()
		st.syncDirOverride = savedDir
		st.syncDirDraft = savedDir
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
		st.editingSyncDir = false
		st.syncAuth.OpenUnlock(validatedDir, "")
		onboardingStateMu.Unlock()
	case syncfolder.VaultEmpty:
		onboardingStateMu.Lock()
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
		st.syncAuth.errText = err.Error()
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
		st.syncAuth.errText = err.Error()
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

	var footerFn func()
	if hkErr != "" {
		msg := hkErr
		footerFn = func() {
			ui.Row(c).Key("onboarding-hotkey-err").
				FillWidth().
				Padding(8, 0, 0, 0).
				BorderWidth(0.5, 0, 0, 0).
				BorderColor(design.ColorBorder()).
				Gap(6).
				AlignItems(ui.Center).
				Children(func() {
					design.Icon(c, "triangle-alert", 13, design.ColorDestructive())
					ui.Text(c, msg).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorDestructive()).
						Grow(1).
						Shrink(1)
				})
		}
	} else if recording {
		footerFn = func() {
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
	}

	labelText := formatOnboardingAccelerator(curAcc)
	if recording {
		labelText = "Press shortcut…"
	}

	renderOnboardingGlassCard(
		c,
		"onboarding-card-hotkey",
		"keyboard",
		"Quick Note",
		nil,
		"Capture a quick thought from any app.",
		func() {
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

			if recording {
				design.ApplyShadows(hkEl, []design.ShadowSpec{design.ShadowRing(design.ColorFocusRing(), 3)})
				if hkEl.PressedOutside() {
					onboardingStateMu.Lock()
					st.hotkeyRecording = false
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
					onboardingStateMu.Unlock()
					return false
				}
				if ev.Key == ui.KeyEscape && ev.Mods == 0 {
					onboardingStateMu.Lock()
					st.hotkeyRecording = false
					st.hotkeyErr = ""
					onboardingStateMu.Unlock()
					return true
				}
				if (ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete) && ev.Mods == 0 {
					onboardingStateMu.Lock()
					st.pendingHotkeySet = true
					st.pendingHotkeyAcc = ""
					st.hotkeyRecording = false
					st.hotkeyErr = ""
					onboardingStateMu.Unlock()
					return true
				}
				if ev.Key == ui.KeyEnter && ev.Mods == 0 {
					// Absorb bare Enter while recording so Step 1 doesn't advance prematurely.
					return true
				}
				if ev.Key == ui.KeyUnknown {
					return true
				}
				keyTok, ok := uiKeyToAcceleratorToken(ev.Key)
				if !ok {
					return true
				}
				if ev.Mods == 0 {
					onboardingStateMu.Lock()
					st.hotkeyErr = "Include at least one modifier key (⌥, ⌘, or ⌃)"
					onboardingStateMu.Unlock()
					return true
				}
				acc := formatUIModsAndKeyAccelerator(ev.Mods, keyTok)
				if slices.Contains(onboardingHotkeyConflicts, acc) && acc != config.DefaultQuickNoteHotkey {
					onboardingStateMu.Lock()
					st.hotkeyErr = fmt.Sprintf("Shortcut %s conflicts with an in-app shortcut", formatOnboardingAccelerator(acc))
					onboardingStateMu.Unlock()
					return true
				}
				onboardingStateMu.Lock()
				st.pendingHotkeySet = true
				st.pendingHotkeyAcc = acc
				st.hotkeyRecording = false
				st.hotkeyErr = ""
				onboardingStateMu.Unlock()
				return true
			})
		},
		footerFn,
	)
}

func formatUIModsAndKeyAccelerator(mods ui.Modifiers, keyTok string) string {
	parts := make([]string, 0, 5)
	if mods&ui.Cmd != 0 {
		parts = append(parts, "CmdOrCtrl")
	}
	if mods&ui.Ctrl != 0 {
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
		AlignItems(ui.Center).
		Gap(26).
		Transition(design.WithMotion(c, design.TransitionOnboardingStep(true))).
		Children(func() {
			// Centered hero: bold "Bring your existing notes" (30pt) + reassuring copy-import subtitle (13.5pt).
			ui.Column(c).Key("onboarding-hero-2").
				AlignItems(ui.Center).
				MaxWidth(onboardingCardWidth).
				Gap(10).
				Children(func() {
					ui.Text(c, "Bring your existing notes").
						Key("onboarding-step2-title").
						Font(theme.UIFamily()).
						FontSize(30).
						FontWeight(700).
						LetterSpacing(-0.5).
						TextColor(design.ColorForeground()).
						TextAlign(ui.Center)

					ui.Text(c, "Originals stay untouched.").
						Key("onboarding-step2-subtitle").
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(400).
						LineHeight(1.55).
						TextColor(design.ColorMutedForeground()).
						TextAlign(ui.Center)
				})

			// Centered Apple Glass / Minimal Step 2 cards (w=520).
			ui.Column(c).Key("onboarding-step2-cards").
				Width(onboardingCardWidth).
				Gap(10).
				Children(func() {
					if recKey := a.SyncStatus().PendingRecoveryKey; recKey != "" {
						a.renderSyncRecoveryCard(c, "onboarding-step2-sync", recKey, true)
					}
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
										Background(theme.Hex(0x16a34a)).
										Center().
										Shrink(0).
										Children(func() {
											design.Icon(c, "check", 11, theme.Hex(design.N0))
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
						renderOnboardingGlassCard(
							c,
							"onboarding-card-demo",
							"layers",
							"Sample workspace",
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
			a.ToastInfo("Could not open folder picker", "You can import .md or .zip files later from the workspace menu.")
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
				a.ToastInfo("No Markdown files found", filepath.Base(cleaned))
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
			a.ToastError("Import failed", err.Error())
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

		desc := fmt.Sprintf("Imported %d notes, %d folders, %d images",
			summary.NotesCreated, summary.FoldersCreated, summary.BlobsCreated)
		a.ToastSuccess("Import complete", desc)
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

// renderOnboardingMoteLogo renders the 56x56 Mote app icon squircle matched to the active surface & theme.
func renderOnboardingMoteLogo(c *ui.Context) {
	isGlass := theme.IsGlassSurface()
	dark := theme.Dark()
	tile := ui.Box(c).Key("onboarding-mote-logo").
		Size(56, 56).
		Radius(15).
		Border(0.75, design.ColorCardBorder())
	if isGlass {
		design.ApplyShadows(tile, design.ShadowIsland())
	} else {
		design.ApplyShadows(tile, design.ShadowCardRest())
	}
	tile.Draw(func(p *ui.Painter, r ui.Rect) {
		if dark {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: theme.Hex(0x252d40), At: 0.0},
					{Color: theme.Hex(0x1b2130), At: 1.0},
				},
			}, 15)
		} else {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: theme.Hex(0xffffff), At: 0.0},
					{Color: theme.Hex(0xf3f6fc), At: 1.0},
				},
			}, 15)
		}

		// Pure vector geometric Mote "M" monogram with calm rounded joints.
		var mPath ui.Path
		leftX := r.X + r.W*0.26
		rightX := r.X + r.W*0.74
		midX := r.X + r.W*0.50
		topY := r.Y + r.H*0.29
		botY := r.Y + r.H*0.72
		midY := r.Y + r.H*0.56

		mPath.MoveTo(leftX, botY)
		mPath.LineTo(leftX, topY)
		mPath.LineTo(midX, midY)
		mPath.LineTo(rightX, topY)
		mPath.LineTo(rightX, botY)
		mPath.Cap(ui.RoundCap).Join(ui.RoundJoin)
		inkCol := theme.Hex(0x181b22)
		if dark {
			inkCol = theme.Hex(0xf4f6fb)
		}
		p.StrokePath(&mPath, 4.4, inkCol)

		// Signature Brand Accent dot above right shoulder.
		var dot ui.Path
		dot.Circle(r.X+r.W*0.77, r.Y+r.H*0.22, 3.2)
		p.FillPath(&dot, design.ColorBrandAccent())
	})
}

// renderOnboardingGlassCard renders a 520pt card natively styled for Apple Glass or Crafted Minimal.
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
	isGlass := theme.IsGlassSurface()
	cardR := design.SurfaceRadiusCard()
	if isGlass {
		cardR = onboardingCardRad
	}
	card := ui.Column(c).Key(key).
		Width(onboardingCardWidth).
		Padding(15, 18).
		Gap(10).
		Radius(cardR).
		Background(design.ColorSurfaceCard()).
		Border(0.75, design.ColorCardBorder())
	if isGlass {
		design.ApplyShadows(card, design.ShadowIsland())
	} else {
		design.ApplyShadows(card, design.ShadowCardRest())
	}

	card.Children(func() {
		design.InRaised(func() {
			ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(12).AlignItems(ui.Center).Children(func() {
					// Tinted brand-accent icon well matching Collection & Settings cards
					ui.Row(c).
						Size(36, 36).
						Radius(10).
						Background(design.ColorBrandAccentSoft()).
						Center().
						Shrink(0).
						Children(func() {
							design.Icon(c, iconName, 17, design.ColorBrandAccent())
						})

					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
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
							LineHeight(1.42).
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
	})
}

func renderOnboardingGlassPill(c *ui.Context, key, label string, elevated bool) bool {
	isGlass := theme.IsGlassSurface()
	h := float32(32)
	padX := float32(15)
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

	bg := design.ColorSurfaceGlassPill()
	fg := design.ColorMutedForeground()
	if btn.Pressed() {
		bg = design.ColorWashActive()
		fg = design.ColorForeground()
	} else if btn.Hovered() {
		bg = design.ColorWashHover()
		fg = design.ColorForeground()
	}
	btn.Background(bg).Border(0.5, design.ColorCardBorder())
	if isGlass {
		design.ApplyShadows(btn, design.ShadowGlassPill())
	}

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
		btn.Shadow(0, 6, 16, -4, design.Alpha(design.ColorBrandAccent(), 0.36))
	}

	btn.Children(func() {
		ui.Text(c, label).
			Font(theme.UIFamily()).
			FontSize(13.5).
			FontWeight(600).
			TextColor(theme.Hex(design.N0)).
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
