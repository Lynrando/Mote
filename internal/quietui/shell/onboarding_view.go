package shell

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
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

// onboardingUIState stores per-*App transient state for the two-step Quiet.md Onboarding flow
// without modifying App's struct layout in app.go and storing ZERO cross-frame ui.Element handles.
type onboardingUIState struct {
	step           int  // 0 = Step 1 (Welcome & Core Preferences), 1 = Step 2 (Bring Existing Notes)
	autoLatched    bool // latches true once auto-shown on fresh empty workspace so Step 2 imports don't dismiss mid-flow
	needsStepFocus bool // focuses primary pill ("下一步 ↵" / "开始使用 ↵") once on step entry

	// Step 1: Language selector popover (pure-value Rect anchor)
	langMenuOpen    bool
	langTriggerRect ui.Rect

	// Step 1: Data directory display & inline fallback editor
	dataDirOverride string
	editingDataDir  bool
	dataDirDraft    string
	dataDirSaved    bool

	// Step 1: Quick Note hotkey recorder
	hotkeyRecording  bool
	hotkeyNeedFocus  bool
	pendingHotkeyAcc string
	hotkeyErr        string

	// Step 2: Copy-only import state
	importing    bool
	importResult *onboardingImportSummary
	importErr    string

	// Pluggable hooks for deterministic headless tests
	pickDataDirFn func() (string, error)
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
		len(snap.Whiteboards) == 0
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

// ReplayOnboarding opens the full-screen onboarding flow from Settings -> About -> 重新查看首次引导.
func (a *App) ReplayOnboarding() {
	a.closeAllMenus()
	a.onboardingReplay = true
	a.onboardingDismissed = false

	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.step = 0
	st.needsStepFocus = true
	st.langMenuOpen = false
	st.editingDataDir = false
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

// SetOnboardingDataDirPicker overrides the native directory picker used by Step 1 "更改..."
// (primarily for deterministic headless tests).
func (a *App) SetOnboardingDataDirPicker(fn func() (string, error)) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.pickDataDirFn = fn
	onboardingStateMu.Unlock()
}

// SetOnboardingImportPicker overrides the native directory/file picker used by Step 2 "选择..."
// (primarily for deterministic headless tests).
func (a *App) SetOnboardingImportPicker(fn func() (string, error)) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.pickImportFn = fn
	onboardingStateMu.Unlock()
}

func (a *App) finishOnboarding(navigateHome bool) {
	a.onboardingReplay = false
	a.onboardingDismissed = true

	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.autoLatched = false
	st.step = 0
	st.needsStepFocus = false
	st.langMenuOpen = false
	st.editingDataDir = false
	st.hotkeyRecording = false
	st.hotkeyNeedFocus = false
	st.pendingHotkeyAcc = ""
	st.hotkeyErr = ""
	onboardingStateMu.Unlock()

	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
	})
	if navigateHome {
		a.selectedFolderID = ""
		a.NavigateTo(state.NavTarget{Kind: state.NavHome})
		a.route = RouteHome
	} else {
		a.route = routeForTarget(a.st.History().Current())
	}
	a.st.Invalidate()
}

// renderOnboardingView renders the Quiet.md two-step full-screen pixel-art Onboarding flow
// built strictly on internal/design + internal/theme + internal/assets.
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
	langMenuOpen := st.langMenuOpen
	langTriggerRect := st.langTriggerRect
	dataDirOverride := st.dataDirOverride
	dataDirSaved := st.dataDirSaved
	editingDataDir := st.editingDataDir
	hotkeyRecording := st.hotkeyRecording
	importing := st.importing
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

	root := ui.Box(c).Key("quiet-onboarding-root").
		Fill().
		Background(theme.Hex(0x1a2b3c))

	root.Children(func() {
		// Full-bleed offline Bayer 4x4 pixel-art landscape + cerulean luminance cushion.
		renderOnboardingBackdropLayer(c)

		// Focus-order invariant:
		//   1) primary CTA ("下一步 ↵" / "开始使用 ↵") first so auto-focus + Enter advances cleanly;
		//   2) centered step hero & dark frosted preference/import cards;
		//   3) bottom-left "‹ 上一步" (Step 2);
		//   4) top-bar "跳过" last so bare Enter never accidentally skips onboarding.

		// 1. Bottom-right primary light pill ("下一步 ↵" / "开始使用 ↵")
		ui.Row(c).Key("onboarding-footer-right").
			Absolute().
			Bottom(28).
			Right(32).
			AlignItems(ui.Center).
			Children(func() {
				if step == 0 {
					if renderOnboardingPrimaryPill(c, "onboarding-next-btn", "下一步 ↵", wantPrimaryFocus) {
						actionHandledThisFrame = true
						onboardingStateMu.Lock()
						st.step = 1
						st.needsStepFocus = true
						st.langMenuOpen = false
						st.editingDataDir = false
						st.hotkeyRecording = false
						st.hotkeyNeedFocus = false
						onboardingStateMu.Unlock()
						a.st.Invalidate()
					}
				} else {
					if renderOnboardingPrimaryPill(c, "onboarding-finish-btn", "开始使用 ↵", wantPrimaryFocus) {
						actionHandledThisFrame = true
						a.finishOnboarding(true)
					}
				}
			})

		// 2. Centered main content stage (Hero + frosted dark glass cards)
		ui.Column(c).Key("onboarding-stage").
			Absolute().
			Top(topPad+40).
			Bottom(78).
			Left(0).
			Right(0).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Padding(0, 32).
			Children(func() {
				if step == 0 {
					a.renderOnboardingStep1(c, snap, prefs, st, langMenuOpen, dataDirOverride, dataDirSaved, editingDataDir)
				} else {
					a.renderOnboardingStep2(c, st, importing, importRes, importErr)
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
					segBg := theme.RGBF(255, 255, 255, 0.38)
					if active {
						segW = 28
						segBg = theme.RGBF(255, 255, 255, 0.96)
					}
					seg := ui.Box(c).
						Key(fmt.Sprintf("onboarding-prog-%d", i)).
						Size(segW, 4).
						Radius(2).
						Background(segBg)
					if active {
						seg.Shadow(0, 1, 4, 0, theme.RGBF(0, 0, 0, 0.32))
					}
				}
			})

		// 3. Bottom-left dark translucent "‹ 上一步" pill on Step 2
		if step == 1 {
			ui.Row(c).Key("onboarding-footer-left").
				Absolute().
				Bottom(28).
				Left(32).
				AlignItems(ui.Center).
				Children(func() {
					if renderOnboardingGlassPill(c, "onboarding-prev-btn", "‹ 上一步", true) {
						actionHandledThisFrame = true
						onboardingStateMu.Lock()
						st.step = 0
						st.needsStepFocus = true
						st.langMenuOpen = false
						onboardingStateMu.Unlock()
						a.st.Invalidate()
					}
				})
		}

		// 4. Top frameless draggable strip + top-right translucent "跳过" pill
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

				if renderOnboardingGlassPill(c, "onboarding-skip-btn", "跳过", false) {
					actionHandledThisFrame = true
					a.finishOnboarding(false)
				}
			})
	})

	// 5. Floating Language Popover Menu (overlay above onboarding cards, below Toaster)
	if step == 0 && langMenuOpen {
		a.renderOnboardingLanguagePopover(c, prefs, st, langTriggerRect)
	}

	// Keyboard shortcuts scoped to Onboarding
	if !actionHandledThisFrame {
		onboardingStateMu.Lock()
		menuOpenNow := st.langMenuOpen
		editingDirNow := st.editingDataDir
		recordingNow := st.hotkeyRecording
		curStep := st.step
		onboardingStateMu.Unlock()

		if c.Shortcut(0, ui.KeyEscape) {
			if menuOpenNow {
				onboardingStateMu.Lock()
				st.langMenuOpen = false
				onboardingStateMu.Unlock()
				a.st.Invalidate()
			} else if editingDirNow {
				onboardingStateMu.Lock()
				st.editingDataDir = false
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
		} else if !menuOpenNow && !editingDirNow && !recordingNow && !hotkeyRecording && !c.FocusTakesText() &&
			c.Shortcut(0, ui.KeyEnter) {
			if curStep == 0 {
				onboardingStateMu.Lock()
				st.step = 1
				st.needsStepFocus = true
				onboardingStateMu.Unlock()
				a.st.Invalidate()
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
	langMenuOpen bool,
	dataDirOverride string,
	dataDirSaved bool,
	editingDataDir bool,
) {
	ui.Column(c).Key("onboarding-step-1").
		AlignItems(ui.Center).
		Gap(26).
		Children(func() {
			// Centered hero: 56x56 Mote monogram tile + bold white "Mote" (34pt) + calm subtitle (14pt).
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
						LetterSpacing(-0.5).
						TextColor(theme.Hex(design.N0)).
						TextShadow(0, 2, 10, theme.RGBF(10, 24, 44, 0.58)).
						SingleLine()

					ui.Text(c, "一个又快又安静的本地笔记应用。").
						Key("onboarding-subtitle").
						Font(theme.UIFamily()).
						FontSize(14).
						FontWeight(500).
						TextColor(theme.RGBF(255, 255, 255, 0.96)).
						TextShadow(0, 1, 5, theme.RGBF(10, 24, 44, 0.78)).
						SingleLine()
				})

			// 3 stacked frosted dark glass preference cards (w=520, Radius 16, dark design tokens).
			theme.WithDark(true, func() {
				ui.Column(c).Key("onboarding-step1-cards").
					Width(onboardingCardWidth).
					Gap(10).
					Children(func() {
						a.renderOnboardingLanguageCard(c, prefs, st, langMenuOpen)
						a.renderOnboardingDataDirCard(c, st, dataDirOverride, dataDirSaved, editingDataDir)
						a.renderOnboardingHotkeyCard(c, snap, st)
					})
			})
		})
}

func (a *App) renderOnboardingLanguageCard(
	c *ui.Context,
	prefs state.UIPrefs,
	st *onboardingUIState,
	langMenuOpen bool,
) {
	lang := state.NormalizeLanguage(prefs.Language)
	langLabel := "简体中文"
	if lang == "en-US" {
		langLabel = "English"
	}

	renderOnboardingGlassCard(
		c,
		"onboarding-card-lang",
		"globe",
		"界面语言",
		nil,
		"默认跟随系统，之后可以在设置里更改",
		func() {
			trigger := design.SelectValueField("onboarding-lang-select", langLabel).
				Width(116).
				Open(langMenuOpen).
				OnClick(func() {
					onboardingStateMu.Lock()
					st.langMenuOpen = !st.langMenuOpen
					st.hotkeyRecording = false
					onboardingStateMu.Unlock()
					a.st.Invalidate()
				}).
				Render(c, nil)
			if b := trigger.Bounds(); b.W > 0 {
				onboardingStateMu.Lock()
				st.langTriggerRect = b
				onboardingStateMu.Unlock()
			}
		},
		nil,
	)
}

func (a *App) renderOnboardingLanguagePopover(
	c *ui.Context,
	prefs state.UIPrefs,
	st *onboardingUIState,
	anchor ui.Rect,
) {
	lang := state.NormalizeLanguage(prefs.Language)
	const menuW float32 = 148
	left, top, fitH, _ := placePopover(c, anchor, design.AlignEnd, menuW, 84, 180)
	if anchor.W <= 0 {
		winW, winH := c.Size()
		if winW <= 0 {
			winW = 1440
		}
		if winH <= 0 {
			winH = 900
		}
		left = (winW+onboardingCardWidth)/2 - menuW - 18
		top = winH/2 - 20
	}

	ui.Overlay(c, func() {
		theme.WithDark(true, func() {
			// Transparent backdrop to dismiss popover when clicking outside.
			ui.Box(c).Key("onboarding-lang-backdrop").
				Absolute().
				Top(0).
				Left(0).
				Right(0).
				Bottom(0).
				OnClick(func() {
					onboardingStateMu.Lock()
					st.langMenuOpen = false
					onboardingStateMu.Unlock()
					a.st.Invalidate()
				})

			pop := design.NewPopover("onboarding-lang-popover").
				Menu().
				Width(menuW).
				Fit(fitH).
				Render(c, func(c *ui.Context) {
					options := []struct {
						code  string
						label string
					}{
						{"zh-CN", "简体中文"},
						{"en-US", "English"},
					}
					for _, opt := range options {
						o := opt
						design.NewMenuItem("onboarding-lang-opt-" + o.code).
							Label(o.label).
							Checked(lang == o.code).
							OnClick(func() {
								onboardingStateMu.Lock()
								st.langMenuOpen = false
								onboardingStateMu.Unlock()
								_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
									p.Language = o.code
								})
							}).
							Render(c)
					}
				}).
				Absolute().
				Left(left).
				Top(top)

			if pop.OverlayShortcut(0, ui.KeyEscape) {
				onboardingStateMu.Lock()
				st.langMenuOpen = false
				onboardingStateMu.Unlock()
				a.st.Invalidate()
			}
		})
	})
}

func (a *App) renderOnboardingDataDirCard(
	c *ui.Context,
	st *onboardingUIState,
	dataDirOverride string,
	dataDirSaved bool,
	editingDataDir bool,
) {
	rawDir := strings.TrimSpace(dataDirOverride)
	if rawDir == "" {
		rawDir = strings.TrimSpace(a.st.DataDir())
	}
	if rawDir == "" {
		rawDir = "~/.mote"
	}
	displayPath := compactOnboardingPath(rawDir)

	var footerFn func()
	if editingDataDir {
		footerFn = func() {
			onboardingStateMu.Lock()
			draft := st.dataDirDraft
			onboardingStateMu.Unlock()

			ui.Column(c).Key("onboarding-datadir-editor").
				FillWidth().
				Padding(10, 0, 0, 0).
				BorderWidth(0.5, 0, 0, 0).
				BorderColor(design.ColorBorder()).
				Gap(8).
				Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
							design.TextField(c, "onboarding-datadir-input", &draft, "~/.mote",
								design.WithFieldSize(design.FieldSm),
								design.WithOnChange(func(v string) {
									onboardingStateMu.Lock()
									st.dataDirDraft = v
									onboardingStateMu.Unlock()
								}),
								design.WithOnSubmit(func(v string) {
									a.applyOnboardingDataDir(v)
								}),
							)
						})

						design.PrimaryButton("onboarding-datadir-confirm").
							Size(design.ButtonSm).
							Label("保存").
							OnClick(func() {
								onboardingStateMu.Lock()
								cur := st.dataDirDraft
								onboardingStateMu.Unlock()
								a.applyOnboardingDataDir(cur)
							}).
							Render(c)

						design.OutlineButton("onboarding-datadir-cancel").
							Size(design.ButtonSm).
							Label("取消").
							OnClick(func() {
								onboardingStateMu.Lock()
								st.editingDataDir = false
								onboardingStateMu.Unlock()
								a.st.Invalidate()
							}).
							Render(c)
					})
				})
		}
	} else if dataDirSaved {
		footerFn = func() {
			ui.Row(c).Key("onboarding-datadir-saved").
				FillWidth().
				Padding(8, 0, 0, 0).
				BorderWidth(0.5, 0, 0, 0).
				BorderColor(design.ColorBorder()).
				Gap(6).
				AlignItems(ui.Center).
				Children(func() {
					design.Icon(c, "check", 13, theme.Hex(0x4ade80))
					ui.Text(c, "已记录新目录（重启或使用 --data 启动时生效）").
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				})
		}
	}

	badgeFn := func() {
		ui.Row(c).Key("onboarding-datadir-pill").
			Height(21).
			MaxWidth(210).
			Padding(0, 7).
			Radius(6).
			Background(theme.RGBF(255, 255, 255, 0.08)).
			Border(0.5, theme.RGBF(255, 255, 255, 0.12)).
			AlignItems(ui.Center).
			Shrink(1).
			Children(func() {
				ui.Text(c, displayPath).
					Font(theme.MonoFamily()).
					FontSize(11).
					TextColor(theme.RGBF(255, 255, 255, 0.84)).
					SingleLine()
			})
	}

	renderOnboardingGlassCard(
		c,
		"onboarding-card-datadir",
		"folder",
		"数据目录",
		badgeFn,
		"笔记与白板保存在这里，支持 CLI 与 AI Agent 离线直连",
		func() {
			design.OutlineButton("onboarding-datadir-change").
				Size(design.ButtonSm).
				Label("更改...").
				OnClick(func() {
					onboardingStateMu.Lock()
					st.langMenuOpen = false
					st.hotkeyRecording = false
					onboardingStateMu.Unlock()
					a.triggerOnboardingDataDirPick(rawDir)
				}).
				Render(c)
		},
		footerFn,
	)
}

func (a *App) triggerOnboardingDataDirPick(currentDir string) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	custom := st.pickDataDirFn
	onboardingStateMu.Unlock()

	if custom != nil {
		dir, err := custom()
		if err != nil {
			a.ToastError("选择数据目录失败", err.Error())
			return
		}
		if strings.TrimSpace(dir) != "" {
			a.applyOnboardingDataDir(dir)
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
				Title:             "选择 Mote 数据目录",
				DefaultPath:       currentDir,
				Directory:         true,
				Multiple:          false,
				CreateDirectories: true,
			})
		}()
		if panicHit || err != nil {
			// Headless / native dialog unavailable fallback: reveal compact inline path field.
			onboardingStateMu.Lock()
			st.editingDataDir = true
			st.dataDirDraft = currentDir
			onboardingStateMu.Unlock()
			a.st.Invalidate()
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		a.applyOnboardingDataDir(paths[0])
	}()
}

func (a *App) applyOnboardingDataDir(raw string) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return
	}
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.dataDirOverride = clean
	st.dataDirDraft = clean
	st.editingDataDir = false
	st.dataDirSaved = true
	onboardingStateMu.Unlock()

	a.ToastSuccess("已设置数据目录", compactOnboardingPath(clean))
}

func (a *App) renderOnboardingHotkeyCard(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	st *onboardingUIState,
) {
	curAcc := strings.TrimSpace(snap.DesktopSettings.QuickNoteHotkey)
	if curAcc == "" {
		curAcc = config.DefaultQuickNoteHotkey
	}

	// Commit any hotkey recorded by HandleInput before this frame built.
	onboardingStateMu.Lock()
	pendingAcc := st.pendingHotkeyAcc
	st.pendingHotkeyAcc = ""
	onboardingStateMu.Unlock()

	if pendingAcc != "" {
		acc := pendingAcc
		if err := a.UpdateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &acc}); err != nil {
			onboardingStateMu.Lock()
			st.hotkeyErr = err.Error()
			onboardingStateMu.Unlock()
		} else {
			curAcc = acc
			onboardingStateMu.Lock()
			st.hotkeyErr = ""
			onboardingStateMu.Unlock()
			a.ToastSuccess("随手记热键已更新", formatOnboardingAccelerator(acc))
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
						TextColor(theme.Hex(0xfca5a5)).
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
					ui.Text(c, "请直接按下新的组合键，或按").
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
					design.Kbd(c, "Esc")
					ui.Text(c, "取消").
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				})
		}
	}

	labelText := formatOnboardingAccelerator(curAcc)
	if recording {
		labelText = "按下热键..."
	}

	renderOnboardingGlassCard(
		c,
		"onboarding-card-hotkey",
		"keyboard",
		"随手记",
		nil,
		"在任何应用里按下，打开一个小窗口记下想法",
		func() {
			hkEl := design.OutlineButton("onboarding-qn-hotkey-btn").
				Size(design.ButtonSm).
				Label(labelText).
				Selected(recording).
				PaddingX(12).
				OnClick(func() {
					onboardingStateMu.Lock()
					st.langMenuOpen = false
					st.hotkeyRecording = !st.hotkeyRecording
					st.hotkeyNeedFocus = st.hotkeyRecording
					st.hotkeyErr = ""
					onboardingStateMu.Unlock()
					a.st.Invalidate()
				}).
				Render(c)

			if recording {
				design.ApplyShadows(hkEl, []design.ShadowSpec{design.ShadowRing(design.ColorFocusRing(), 3)})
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
					st.hotkeyErr = "请包含至少一个修饰键（如 ⌥ / ⌘ / ⌃）"
					onboardingStateMu.Unlock()
					return true
				}
				acc := formatUIModsAndKeyAccelerator(ev.Mods, keyTok)
				if slices.Contains(onboardingHotkeyConflicts, acc) && acc != config.DefaultQuickNoteHotkey {
					onboardingStateMu.Lock()
					st.hotkeyErr = fmt.Sprintf("热键 %s 与应用内快捷键冲突，请换一个组合键", formatOnboardingAccelerator(acc))
					onboardingStateMu.Unlock()
					return true
				}
				onboardingStateMu.Lock()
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

func uiKeyToAcceleratorToken(k ui.Key) (string, bool) {
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('A' + (k - ui.KeyA))), true
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0))), true
	}
	if k >= ui.KeyF1 && k <= ui.KeyF12 {
		return fmt.Sprintf("F%d", int(k-ui.KeyF1)+1), true
	}
	switch k {
	case ui.KeySpace:
		return "Space", true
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

// formatOnboardingAccelerator formats global accelerator syntax (e.g. "Alt+Space", "CmdOrCtrl+Shift+Q")
// into Quiet.md's crisp macOS/desktop keycap label (e.g. "⌥ Space", "⌘ ⇧ Q").
func formatOnboardingAccelerator(acc string) string {
	raw := strings.TrimSpace(acc)
	if raw == "" {
		raw = config.DefaultQuickNoteHotkey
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
	if len(out) == 0 {
		if isMac {
			return "⌥ Space"
		}
		return "Alt Space"
	}
	return strings.Join(out, " ")
}

// --- Step 2: Bring Existing Notes ---

func (a *App) renderOnboardingStep2(
	c *ui.Context,
	st *onboardingUIState,
	importing bool,
	importRes *onboardingImportSummary,
	importErr string,
) {
	ui.Column(c).Key("onboarding-step-2").
		AlignItems(ui.Center).
		Gap(26).
		Children(func() {
			// Centered hero: bold white "带上已有的笔记" (30pt) + reassuring copy-import subtitle (13.5pt).
			ui.Column(c).Key("onboarding-hero-2").
				AlignItems(ui.Center).
				MaxWidth(onboardingCardWidth).
				Gap(10).
				Children(func() {
					ui.Text(c, "带上已有的笔记").
						Key("onboarding-step2-title").
						Font(theme.UIFamily()).
						FontSize(30).
						FontWeight(700).
						LetterSpacing(-0.4).
						TextColor(theme.Hex(design.N0)).
						TextShadow(0, 2, 10, theme.RGBF(10, 24, 44, 0.58)).
						TextAlign(ui.Center)

					ui.Text(c, "导入的是副本，原来的文件不会被改动。也可以跳过，以后从菜单导入。").
						Key("onboarding-step2-subtitle").
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(500).
						LineHeight(1.55).
						TextColor(theme.RGBF(255, 255, 255, 0.96)).
						TextShadow(0, 1, 5, theme.RGBF(10, 24, 44, 0.78)).
						TextAlign(ui.Center)
				})

			// Single centered frosted dark glass import card (w=520, Radius 16).
			theme.WithDark(true, func() {
				var badgeFn func()
				var footerFn func()

				if importRes != nil {
					countLabel := fmt.Sprintf("已导入 %d 篇", importRes.NotesCreated)
					badgeFn = func() {
						design.ColoredBadge(countLabel, theme.RGBF(52, 199, 89, 0.22), theme.Hex(0x86efac)).
							ID("onboarding-import-count-badge").
							Render(c)
					}

					summary := fmt.Sprintf("已导入 %d 篇笔记、%d 个目录、%d 张图片",
						importRes.NotesCreated, importRes.FoldersCreated, importRes.BlobsCreated)
					if importRes.LinksResolved > 0 {
						summary += fmt.Sprintf("，解析 %d 条双链", importRes.LinksResolved)
					}
					srcName := importRes.SourceName
					footerFn = func() {
						ui.Row(c).Key("onboarding-import-result").
							FillWidth().
							Padding(10, 0, 0, 0).
							BorderWidth(0.5, 0, 0, 0).
							BorderColor(design.ColorBorder()).
							Gap(8).
							AlignItems(ui.Center).
							Children(func() {
								ui.Row(c).
									Size(18, 18).
									Radius(design.RadiusPill).
									Background(theme.Hex(0x22c55e)).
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
										ui.Text(c, "来源："+srcName+"（原文件未作任何改动）").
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
							BorderColor(design.ColorBorder()).
							Gap(7).
							AlignItems(ui.Center).
							Children(func() {
								design.Icon(c, "triangle-alert", 13, theme.Hex(0xfbbf24))
								ui.Text(c, errMsg).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(theme.Hex(0xfde68a)).
									Grow(1).
									Shrink(1)
							})
					}
				}

				btnLabel := "选择..."
				if importing {
					btnLabel = "导入中..."
				}

				renderOnboardingGlassCard(
					c,
					"onboarding-card-import",
					"folder-input",
					"导入文件夹",
					badgeFn,
					"Obsidian、Typora 或任何放着 Markdown 的文件夹",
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
			a.ToastError("选择导入目录失败", err.Error())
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
				Title:     "选择 Markdown / Obsidian 文件夹",
				Directory: true,
				Multiple:  false,
			})
		}()
		if panicHit || err != nil {
			a.ToastInfo("无法打开系统目录选择器", "跳过后可随时从设置 → 文档库导入 .md / .zip")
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
			a.setOnboardingImportError(st, "无法读取所选路径："+err.Error())
			return
		}

		var res *noteops.ImportResult
		if info.IsDir() {
			zipBytes, mdCount, zipErr := packDirectoryMarkdownToZipCopy(cleaned)
			if zipErr != nil {
				a.setOnboardingImportError(st, "扫描文件夹失败："+zipErr.Error())
				return
			}
			if mdCount == 0 {
				a.setOnboardingImportError(st, "该目录中没有找到可导入的 Markdown (.md) 文件")
				a.ToastInfo("未找到可导入的 Markdown 文件", filepath.Base(cleaned))
				return
			}
			res, err = ops.ImportZipBytes(context.Background(), a.st.BlobService(), zipBytes, "")
		} else {
			ext := strings.ToLower(filepath.Ext(cleaned))
			data, readErr := os.ReadFile(cleaned)
			if readErr != nil {
				a.setOnboardingImportError(st, "读取文件失败："+readErr.Error())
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
				a.setOnboardingImportError(st, "仅支持导入 Markdown 文件夹、.md 文件或 .zip 归档")
				return
			}
		}

		if err != nil {
			a.setOnboardingImportError(st, "导入失败："+err.Error())
			a.ToastError("导入失败", err.Error())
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

		desc := fmt.Sprintf("已导入 %d 篇笔记、%d 个目录、%d 张图片",
			summary.NotesCreated, summary.FoldersCreated, summary.BlobsCreated)
		a.ToastSuccess("导入完成", desc)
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

// --- Shared Quiet.md Onboarding Glass Primitives ---

// renderOnboardingMoteLogo renders the 56x56 soft-glow rounded Mote app icon tile via pure GPU vectors.
func renderOnboardingMoteLogo(c *ui.Context) {
	ui.Box(c).Key("onboarding-mote-logo").
		Size(56, 56).
		Radius(14).
		Border(0.5, theme.RGBF(255, 255, 255, 0.85)).
		Shadow(0, 0, 22, 2, theme.RGBF(255, 255, 255, 0.28)).
		Shadow(0, 10, 26, -4, theme.RGBF(0, 0, 0, 0.34)).
		Draw(func(p *ui.Painter, r ui.Rect) {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: theme.RGBF(255, 255, 255, 0.98), At: 0.0},
					{Color: theme.RGBF(236, 241, 248, 0.96), At: 1.0},
				},
			}, 14)

			// Subtle inner top sheen line.
			p.Stroke(ui.Rect{X: r.X + 0.75, Y: r.Y + 0.75, W: r.W - 1.5, H: r.H - 1.5},
				theme.RGBF(255, 255, 255, 0.65), 13.25, 0.75)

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
			p.StrokePath(&mPath, 4.4, theme.Hex(0x1e2028))

			// Quiet cerulean accent dot above right shoulder.
			var dot ui.Path
			dot.Circle(r.X+r.W*0.77, r.Y+r.H*0.22, 3.0)
			p.FillPath(&dot, theme.Hex(0x3b78e7))
		})
}

// renderOnboardingGlassCard renders a 520pt frosted dark glass card (Radius 16,
// theme.RGBF(28, 28, 30, 0.86), design.ShadowPopover()) inside an active theme.WithDark(true) scope.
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
	card := ui.Column(c).Key(key).
		Width(onboardingCardWidth).
		Padding(15, 18).
		Gap(10).
		Radius(onboardingCardRad).
		Background(theme.RGBF(28, 28, 30, 0.86))
	design.ApplyShadows(card, design.ShadowPopover())

	card.Children(func() {
		design.InRaised(func() {
			ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(12).AlignItems(ui.Center).Children(func() {
					// Translucent icon well
					ui.Row(c).
						Size(36, 36).
						Radius(10).
						Background(theme.RGBF(255, 255, 255, 0.08)).
						Border(0.5, theme.RGBF(255, 255, 255, 0.10)).
						Center().
						Shrink(0).
						Children(func() {
							design.Icon(c, iconName, 17, design.ColorForeground())
						})

					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, title).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								FontWeight(500).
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
	h := float32(32)
	padX := float32(15)
	if elevated {
		h = 36
		padX = 16
	}
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Height(h).
		PaddingX(padX).
		Radius(design.RadiusPill).
		Row().
		Gap(6).
		Center().
		Cursor(ui.CursorPointer).
		FocusRing(false).
		Shrink(0)

	bg := theme.RGBF(24, 26, 30, 0.72)
	if btn.Pressed() {
		bg = theme.RGBF(18, 20, 24, 0.90)
	} else if btn.Hovered() {
		bg = theme.RGBF(36, 38, 44, 0.84)
	}
	btn.Background(bg).
		Shadow(0, 0, 0, 0.5, theme.RGBF(255, 255, 255, 0.18)).
		Shadow(0, 4, 14, -2, theme.RGBF(0, 0, 0, 0.30))

	btn.Children(func() {
		ui.Text(c, label).
			Font(theme.UIFamily()).
			FontSize(13).
			FontWeight(500).
			TextColor(theme.RGBF(255, 255, 255, 0.94)).
			SingleLine()
	})
	return btn.Clicked()
}

func renderOnboardingPrimaryPill(c *ui.Context, key, label string, autoFocus bool) bool {
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Height(36).
		PaddingX(18).
		Radius(design.RadiusPill).
		Row().
		Gap(5).
		Center().
		Cursor(ui.CursorPointer).
		FocusRing(false).
		Shrink(0)

	if autoFocus {
		btn.Focus()
	}

	bg := theme.RGBF(255, 255, 255, 0.96)
	if btn.Pressed() {
		bg = theme.RGBF(232, 235, 240, 0.96)
	} else if btn.Hovered() {
		bg = theme.Hex(design.N0)
	}
	btn.Background(bg).
		Shadow(0, 6, 18, -2, theme.RGBF(0, 0, 0, 0.32)).
		Shadow(0, 1, 3, 0, theme.RGBF(0, 0, 0, 0.16))

	btn.Children(func() {
		ui.Text(c, label).
			Font(theme.UIFamily()).
			FontSize(13.5).
			FontWeight(600).
			TextColor(theme.Hex(design.N900)).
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
