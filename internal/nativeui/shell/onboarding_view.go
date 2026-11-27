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
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

const (
	onboardingCardWidth float32 = 460
	onboardingCardRad   float32 = 14
)

var onboardingHotkeyConflicts = []string{
	"mod+k", "mod+n", "mod+.", "mod+\\", "mod+/", "mod+[", "mod+]",
}

type onboardingImportSummary struct {
	NotesCreated   int
	FoldersCreated int
	BlobsCreated   int
	LinksResolved  int
	SourceName     string
}

// onboardingUIState stores per-App transient state for the two-step Quiet.md Onboarding flow
// without modifying App's struct layout in app.go.
type onboardingUIState struct {
	open           bool
	replayActive   bool
	autoTriggered  bool
	dismissed      bool
	step           int  // 0 = Step 1 (Welcome & Setup), 1 = Step 2 (Import Notes)
	needsStepFocus bool // focuses primary pill ("下一步 ↵" / "开始使用 ↵") on step entry so Enter never triggers "跳过"

	// Step 1: Data directory display & inline fallback editor
	dataDirOverride string
	editingDataDir  bool
	dataDirDraft    string
	dataDirSaved    bool

	// Step 1: Quick Note hotkey recorder state (UI-thread fields synchronized via onboardingStateMu when mutated)
	hotkeyDraft     string
	hotkeySyncedAcc string
	hotkeyFocused   bool
	hotkeyErr       string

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
		st = &onboardingUIState{}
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

// OpenOnboarding explicitly opens the two-step full-screen Onboarding guide at Step 1.
func (a *App) OpenOnboarding() {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.open = true
	st.dismissed = false
	st.step = 0
	st.needsStepFocus = true
	st.editingDataDir = false
	st.hotkeyFocused = false
	st.hotkeyErr = ""
	st.importErr = ""
	st.importResult = nil
	onboardingStateMu.Unlock()

	a.settingsOpen = false
	a.st.Invalidate()
}

// OnboardingOpen reports whether the full-screen Onboarding flow is currently active
// (either explicitly opened, replayed from Settings -> About, or auto-triggered on a fresh empty workspace).
func (a *App) OnboardingOpen() bool {
	if a == nil || a.st == nil {
		return false
	}
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	open := st.open || st.autoTriggered
	dismissed := st.dismissed
	onboardingStateMu.Unlock()

	if open || a.replayOnboardingRequested() {
		return true
	}
	if dismissed {
		return false
	}
	return isFirstRunEmptyWorkspace(a.st.Snapshot(), a.st.Prefs())
}

// OnboardingStep returns the 1-based current step (1 or 2) when Onboarding is open, or 0 when closed.
func (a *App) OnboardingStep() int {
	if !a.OnboardingOpen() {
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

// SetOnboardingDataDirPicker overrides the native directory picker used by Step 1 "更改…"
// (primarily for deterministic headless tests).
func (a *App) SetOnboardingDataDirPicker(fn func() (string, error)) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.pickDataDirFn = fn
	onboardingStateMu.Unlock()
}

// SetOnboardingImportPicker overrides the native folder/file picker used by Step 2 "选择…"
// (primarily for deterministic headless tests).
func (a *App) SetOnboardingImportPicker(fn func() (string, error)) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.pickImportFn = fn
	onboardingStateMu.Unlock()
}

func (a *App) completeOnboarding(navigateHome bool) {
	st := a.onboardingUI()
	onboardingStateMu.Lock()
	st.open = false
	st.autoTriggered = false
	st.replayActive = false
	st.dismissed = true
	st.step = 0
	st.needsStepFocus = false
	st.editingDataDir = false
	st.hotkeyFocused = false
	st.hotkeyErr = ""
	onboardingStateMu.Unlock()

	a.clearReplayOnboarding()
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
	})
	if navigateHome {
		a.NavigateTo(state.NavTarget{Kind: state.NavHome})
	}
	a.st.Invalidate()
}

// renderOnboardingOverlay renders the two-step Quiet.md pixel-art full-screen Onboarding overlay
// above MainView via ui.Overlay while keeping QuietToastHost visible on top.
func (a *App) renderOnboardingOverlay(
	c *ui.Context,
	_ theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
) {
	st := a.onboardingUI()
	replayReq := a.replayOnboardingRequested()

	onboardingStateMu.Lock()
	if replayReq && !st.replayActive {
		// Enter manual replay cleanly from Settings -> About.
		// Keep replayOnboardingRequested() true until the user closes/skips/finishes
		// (or an external caller invokes clearReplayOnboarding), preserving compatibility
		// with Settings About replay hook tests while preventing repeated resets on step changes.
		st.open = true
		st.replayActive = true
		st.dismissed = false
		st.step = 0
		st.needsStepFocus = true
		st.editingDataDir = false
		st.hotkeyFocused = false
		st.hotkeyErr = ""
		st.importErr = ""
		st.importResult = nil
		a.settingsOpen = false
	} else if !replayReq && st.replayActive {
		st.replayActive = false
	}

	if !st.open && !st.autoTriggered && !st.dismissed && isFirstRunEmptyWorkspace(snap, prefs) {
		// Latch autoTriggered so importing notes on Step 2 doesn't dismiss the overlay mid-flow.
		st.autoTriggered = true
		st.step = 0
		st.needsStepFocus = true
	}

	active := st.open || st.autoTriggered
	step := st.step
	wantPrimaryFocus := st.needsStepFocus
	st.needsStepFocus = false
	importing := st.importing
	var importRes *onboardingImportSummary
	if st.importResult != nil {
		cp := *st.importResult
		importRes = &cp
	}
	importErr := st.importErr
	dataDirOverride := st.dataDirOverride
	dataDirSaved := st.dataDirSaved
	editingDataDir := st.editingDataDir
	onboardingStateMu.Unlock()

	if !active {
		return
	}

	bar := c.TitleBar()
	topPad := max(bar.Height-28, 16)
	trafficSafe := max(bar.Left+8, 76)
	actionHandledThisFrame := false

	ui.Overlay(c, func() {
		// Always render Onboarding cards and dropdown controls with Quiet Dark tokens so the
		// translucent dark frosted cards retain crisp typography regardless of Light/Dark app mode.
		overlayRoot := ui.Themed(c, theme.Config().Theme(true)).
			Key("mote-onboarding-overlay").
			Absolute().
			Top(0).
			Left(0).
			Right(0).
			Bottom(0).
			Fill().
			Modal().
			Background(ui.Hex("#1a2b3c")).
			Draw(func(p *ui.Painter, r ui.Rect) {
				drawOnboardingBackdrop(p, r)
			})

		overlayRoot.Children(func() {
			// Regions are geometrically disjoint (top [topPad..topPad+36], stage [topPad+42..H-74],
			// bottom [H-62..H-26]) with uniform ZIndex=0 so focusOrder strictly follows child order:
			//   1) primary CTA ("下一步 ↵" / "开始使用 ↵") is always focusOrder[0], so whenever ui.Modal
			//      auto-focuses (on open or after clicking the sky backdrop), Enter activates the primary CTA;
			//   2) main cards; 3) "‹ 上一步"; 4) top-bar "跳过" last.
			ui.Row(c).Key("onboarding-footer-right").
				Absolute().
				Bottom(26).
				Right(28).
				AlignItems(ui.Center).
				Children(func() {
					if step == 0 {
						if renderOnboardingPrimaryPill(c, "onboarding-next-btn", "下一步 ↵", wantPrimaryFocus) {
							actionHandledThisFrame = true
							onboardingStateMu.Lock()
							st.step = 1
							st.needsStepFocus = true
							st.editingDataDir = false
							st.hotkeyFocused = false
							onboardingStateMu.Unlock()
							a.st.Invalidate()
						}
					} else {
						if renderOnboardingPrimaryPill(c, "onboarding-finish-btn", "开始使用 ↵", wantPrimaryFocus) {
							actionHandledThisFrame = true
							a.completeOnboarding(true)
						}
					}
				})

			ui.Column(c).Key("onboarding-stage").
				Absolute().
				Top(topPad+42).
				Bottom(74).
				Left(0).
				Right(0).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Padding(0, 32).
				Children(func() {
					if step == 0 {
						a.renderOnboardingStep1(c, snap, prefs, st, dataDirOverride, dataDirSaved, editingDataDir)
					} else {
						a.renderOnboardingStep2(c, st, importing, importRes, importErr)
					}
				})

			// Bottom-center 2-segment progress indicator (mathematically centered horizontally).
			ui.Row(c).Key("onboarding-progress").
				Absolute().
				Bottom(42).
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
						segBg := ui.RGBA(255, 255, 255, 0.36)
						if active {
							segW = 28
							segBg = ui.RGBA(255, 255, 255, 0.96)
						}
						seg := ui.Box(c).
							Key(fmt.Sprintf("onboarding-prog-%d", i)).
							Size(segW, 4).
							Radius(2).
							Background(segBg)
						if active {
							seg.Shadow(0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.30))
						}
					}
				})

			// Bottom-left "‹ 上一步" pill on Step 2.
			if step == 1 {
				ui.Row(c).Key("onboarding-footer-left").
					Absolute().
					Bottom(26).
					Left(28).
					AlignItems(ui.Center).
					Children(func() {
						if renderOnboardingGlassPill(c, "onboarding-prev-btn", "‹ 上一步", nil, true) {
							actionHandledThisFrame = true
							onboardingStateMu.Lock()
							st.step = 0
							st.needsStepFocus = true
							onboardingStateMu.Unlock()
							a.st.Invalidate()
						}
					})
			}

			// Top frameless draggable strip + top-right translucent "跳过" capsule (last in focus order).
			ui.Row(c).Key("onboarding-top-bar").
				Absolute().
				Top(topPad).
				Left(24).
				Right(24).
				AlignItems(ui.Center).
				Children(func() {
					ui.Row(c).Key("onboarding-drag-strip").
						Grow(1).
						MinWidth(trafficSafe).
						Height(34).
						DragWindow()

					if renderOnboardingGlassPill(c, "onboarding-skip-btn", "跳过", nil, false) {
						actionHandledThisFrame = true
						a.completeOnboarding(false)
					}
				})

			// Keyboard shortcuts evaluated inside .Modal() scope (also via OverlayShortcut fallback).
			if !actionHandledThisFrame {
				onboardingStateMu.Lock()
				hkFocused := st.hotkeyFocused
				editingDirNow := st.editingDataDir
				curStep := st.step
				stillActive := st.open || st.autoTriggered
				onboardingStateMu.Unlock()

				if stillActive {
					if editingDirNow && (c.Shortcut(0, ui.KeyEscape) || overlayRoot.OverlayShortcut(0, ui.KeyEscape)) {
						onboardingStateMu.Lock()
						st.editingDataDir = false
						onboardingStateMu.Unlock()
						a.st.Invalidate()
					} else if !hkFocused && !editingDirNow && !c.FocusTakesText() &&
						(c.Shortcut(0, ui.KeyEnter) || overlayRoot.OverlayShortcut(0, ui.KeyEnter)) {
						if curStep == 0 {
							onboardingStateMu.Lock()
							st.step = 1
							st.needsStepFocus = true
							onboardingStateMu.Unlock()
							a.st.Invalidate()
						} else {
							a.completeOnboarding(true)
						}
					}
				}
			}
		})
	})
}

// --- Step 1: Welcome & Basic Setup ---

func (a *App) renderOnboardingStep1(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	st *onboardingUIState,
	dataDirOverride string,
	dataDirSaved bool,
	editingDataDir bool,
) {
	ui.Column(c).Key("onboarding-step-1").
		AlignItems(ui.Center).
		Gap(26).
		Children(func() {
			// Hero: 56x56 soft-glow Mote icon tile + bold white title + crisp subtitle.
			ui.Column(c).Key("onboarding-hero-1").
				AlignItems(ui.Center).
				Gap(10).
				Children(func() {
					renderOnboardingMoteLogo(c)

					ui.Text(c, "Mote").
						Key("onboarding-title").
						FontSize(36).
						FontWeight(700).
						LetterSpacing(-0.5).
						TextColor(ui.Hex("#ffffff")).
						TextShadow(0, 2, 10, ui.RGBA(10, 24, 44, 0.56)).
						SingleLine()

					ui.Text(c, "一个又快又安静的本地笔记应用。").
						Key("onboarding-subtitle").
						FontSize(15).
						FontWeight(500).
						TextColor(ui.RGBA(255, 255, 255, 0.97)).
						TextShadow(0, 1, 4, ui.RGBA(10, 24, 44, 0.72)).
						SingleLine()
				})

			// 3 vertically stacked dark frosted cards (Width 460, Radius 14, rgba(32,33,36,0.88)).
			ui.Column(c).Key("onboarding-step1-cards").
				Width(onboardingCardWidth).
				Gap(10).
				Children(func() {
					// Card 1: 界面语言
					a.renderOnboardingLanguageCard(c, prefs)

					// Card 2: 数据目录
					a.renderOnboardingDataDirCard(c, st, dataDirOverride, dataDirSaved, editingDataDir)

					// Card 3: 随手记全局热键
					a.renderOnboardingHotkeyCard(c, snap, st)
				})
		})
}

func (a *App) renderOnboardingLanguageCard(c *ui.Context, prefs state.UIPrefs) {
	lang := state.NormalizeLanguage(prefs.Language)
	prev := lang

	renderOnboardingCard(c, "onboarding-card-lang", lucide.Globe(), "界面语言", "", "默认跟随系统，之后可以在设置里更改", func() {
		tr := field.Select(c.Key("onboarding-lang-select"), &lang, field.SelectProps{
			Options: []field.SelectOption{
				{Value: "zh-CN", Label: "简体中文"},
				{Value: "en-US", Label: "English"},
			},
			Size: lobetheme.Small,
		}).
			Label("界面语言").
			MinWidth(108).
			MinHeight(30).
			Padding(0, 10).
			Radius(8).
			Background(ui.RGBA(255, 255, 255, 0.09)).
			Border(theme.BorderHairline, ui.RGBA(255, 255, 255, 0.15))
		_ = tr

		if lang != prev {
			next := lang
			_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
				p.Language = next
			})
		}
	}, nil)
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
				BorderWidth(theme.BorderHairline, 0, 0, 0).
				BorderColor(ui.RGBA(255, 255, 255, 0.10)).
				Gap(8).
				Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						inp := field.Input(c.Key("onboarding-datadir-input"), &draft, field.InputProps{
							Placeholder: "~/.mote",
							Size:        lobetheme.Small,
						}).Label("数据目录路径").Grow(1).Shrink(1)
						onboardingStateMu.Lock()
						st.dataDirDraft = draft
						onboardingStateMu.Unlock()

						confirmNow := inp.Submitted()
						if renderOnboardingCardButton(c, "onboarding-datadir-confirm", "保存", true, false) || confirmNow {
							a.applyOnboardingDataDir(draft)
						}
						if renderOnboardingCardButton(c, "onboarding-datadir-cancel", "取消", false, false) {
							onboardingStateMu.Lock()
							st.editingDataDir = false
							onboardingStateMu.Unlock()
						}
					})
				})
		}
	} else if dataDirSaved {
		footerFn = func() {
			ui.Row(c).Key("onboarding-datadir-saved").
				FillWidth().
				Padding(8, 0, 0, 0).
				BorderWidth(theme.BorderHairline, 0, 0, 0).
				BorderColor(ui.RGBA(255, 255, 255, 0.08)).
				Gap(6).
				AlignItems(ui.Center).
				Children(func() {
					ui.Icon(c, lucide.Check()).FontSize(12).TextColor(ui.Hex("#34c759"))
					ui.Text(c, "已记录新目录（重启或使用 --data 启动时生效）").
						FontSize(11.5).
						TextColor(ui.RGBA(255, 255, 255, 0.72)).
						SingleLine()
				})
		}
	}

	renderOnboardingCard(
		c,
		"onboarding-card-datadir",
		lucide.Folder(),
		"数据目录",
		displayPath,
		"笔记与白板保存在这里，支持 CLI 与 AI Agent 离线直连",
		func() {
			if renderOnboardingCardButton(c, "onboarding-datadir-change", "更改…", false, false) {
				a.triggerOnboardingDataDirPick(rawDir)
			}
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
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastError,
				Message:     "选择数据目录失败",
				Description: err.Error(),
			})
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
			// Headless / dialog unavailable fallback: reveal compact inline path input.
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

	a.pushQuietToast(QuietToastItem{
		Kind:        QuietToastSuccess,
		Message:     "已设置数据目录",
		Description: compactOnboardingPath(clean),
	})
	a.st.Invalidate()
}

func (a *App) renderOnboardingHotkeyCard(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	st *onboardingUIState,
) {
	ds := a.currentDesktopSettings(snap)
	curAcc := strings.TrimSpace(ds.QuickNoteHotkey)
	if curAcc == "" {
		curAcc = config.DefaultQuickNoteHotkey
	}

	onboardingStateMu.Lock()
	if st.hotkeySyncedAcc == "" || st.hotkeySyncedAcc != curAcc {
		if st.hotkeyDraft == "" || st.hotkeySyncedAcc != curAcc {
			// Keep any newly recorded hotkeyDraft that HandleInput wrote before this frame built.
			syncedDisp := acceleratorToDisplayHotkey(st.hotkeySyncedAcc)
			if st.hotkeySyncedAcc == "" || st.hotkeyDraft == syncedDisp {
				st.hotkeyDraft = acceleratorToDisplayHotkey(curAcc)
			}
		}
		st.hotkeySyncedAcc = curAcc
	}
	hkErr := st.hotkeyErr
	onboardingStateMu.Unlock()

	var footerFn func()
	if hkErr != "" {
		footerFn = func() {
			ui.Row(c).Key("onboarding-hotkey-err").
				FillWidth().
				Padding(8, 0, 0, 0).
				BorderWidth(theme.BorderHairline, 0, 0, 0).
				BorderColor(ui.RGBA(255, 255, 255, 0.08)).
				Gap(6).
				AlignItems(ui.Center).
				Children(func() {
					ui.Icon(c, lucide.TriangleAlert()).FontSize(12.5).TextColor(ui.Hex("#f87171"))
					ui.Text(c, hkErr).FontSize(11.5).TextColor(ui.Hex("#fca5a5")).Grow(1).Shrink(1)
				})
		}
	}

	renderOnboardingCard(
		c,
		"onboarding-card-hotkey",
		lucide.Keyboard(),
		"随手记",
		"",
		"在任何应用里按下，打开一个小窗口记下想法",
		func() {
			hkEl := ui.ButtonBase(c.Key("onboarding-qn-hotkey-input")).
				Role(ui.RoleTextField).
				Label("随手记全局热键").
				MinWidth(92).
				Height(30).
				PaddingX(11).
				Radius(8).
				Row().
				Gap(5).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				FocusRing(false)

			hkEl.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind != ui.InputKeyDown {
					return false
				}
				if ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
					return false
				}
				// Absorb bare Enter / Escape while focused so Step 1 doesn't advance while recording.
				if (ev.Key == ui.KeyEnter || ev.Key == ui.KeyEscape) && ev.Mods == 0 {
					return true
				}
				keys, ok := display.FormatHotkey(ev.Mods, ev.Key, 0)
				if !ok {
					return true
				}
				mods, _, _ := display.HotkeyBinding(keys, 0)
				if mods == 0 {
					onboardingStateMu.Lock()
					st.hotkeyErr = "请包含至少一个修饰键（如 ⌥ / ⌘ / ⌃）"
					onboardingStateMu.Unlock()
					return true
				}
				if slices.Contains(onboardingHotkeyConflicts, keys) && keys != acceleratorToDisplayHotkey(config.DefaultQuickNoteHotkey) {
					onboardingStateMu.Lock()
					st.hotkeyErr = fmt.Sprintf("热键 %s 与应用内快捷键冲突，请换一个组合键", formatOnboardingHotkeyLabel(keys))
					onboardingStateMu.Unlock()
					return true
				}
				onboardingStateMu.Lock()
				st.hotkeyDraft = keys
				st.hotkeyErr = ""
				onboardingStateMu.Unlock()
				return true
			})

			focused := hkEl.Focused()
			hovered := hkEl.Hovered()

			onboardingStateMu.Lock()
			st.hotkeyFocused = focused
			draft := st.hotkeyDraft
			syncedAcc := st.hotkeySyncedAcc
			onboardingStateMu.Unlock()

			// Persist any newly recorded hotkey captured in HandleInput before this frame built.
			syncedDisplay := acceleratorToDisplayHotkey(syncedAcc)
			if draft != syncedDisplay && strings.TrimSpace(draft) != "" {
				acc := displayHotkeyToAccelerator(draft)
				if err := a.updateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &acc}); err != nil {
					onboardingStateMu.Lock()
					st.hotkeyErr = err.Error()
					st.hotkeyDraft = acceleratorToDisplayHotkey(curAcc)
					onboardingStateMu.Unlock()
				} else {
					onboardingStateMu.Lock()
					st.hotkeyErr = ""
					st.hotkeySyncedAcc = acc
					st.hotkeyDraft = acceleratorToDisplayHotkey(acc)
					draft = st.hotkeyDraft
					onboardingStateMu.Unlock()
					a.pushQuietToast(QuietToastItem{
						Kind:        QuietToastSuccess,
						Message:     "随手记热键已更新",
						Description: formatOnboardingHotkeyLabel(draft),
					})
				}
			}

			bg := ui.RGBA(255, 255, 255, 0.09)
			borderCol := ui.RGBA(255, 255, 255, 0.16)
			if focused {
				bg = ui.RGBA(78, 142, 247, 0.18)
				borderCol = ui.RGBA(78, 142, 247, 0.72)
			} else if hovered {
				bg = ui.RGBA(255, 255, 255, 0.15)
			}
			hkEl.Background(bg).Border(theme.BorderHairline, borderCol)

			labelText := formatOnboardingHotkeyLabel(draft)
			textCol := ui.RGBA(255, 255, 255, 0.92)
			if focused {
				labelText = "按下热键…"
				textCol = ui.Hex("#93c5fd")
			}

			hkEl.Children(func() {
				ui.Text(c, labelText).
					FontSize(12.5).
					FontWeight(500).
					TextColor(textCol).
					SingleLine()
			})
		},
		footerFn,
	)
}

// formatOnboardingHotkeyLabel formats display hotkey syntax (e.g. "alt+space", "mod+shift+q")
// into Quiet.md's crisp macOS keycap notation (e.g. "⌥ Space", "⌘ ⇧ Q").
func formatOnboardingHotkeyLabel(keys string) string {
	raw := strings.TrimSpace(keys)
	if raw == "" {
		return "⌥ Space"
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
		case "mod", "meta", "cmd", "command":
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
		return "⌥ Space"
	}
	return strings.Join(out, " ")
}

// --- Step 2: Import Existing Notes ---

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
			// Hero: Centered calm white headline + reassuring copy-import subtitle.
			ui.Column(c).Key("onboarding-hero-2").
				AlignItems(ui.Center).
				MaxWidth(onboardingCardWidth).
				Gap(10).
				Children(func() {
					ui.Text(c, "带上已有的笔记").
						Key("onboarding-step2-title").
						FontSize(34).
						FontWeight(700).
						LetterSpacing(-0.4).
						TextColor(ui.Hex("#ffffff")).
						TextShadow(0, 2, 10, ui.RGBA(10, 24, 44, 0.56)).
						TextAlign(ui.Center)

					ui.Text(c, "导入的是副本，原来的文件不会被改动。也可以跳过，以后从菜单导入。").
						Key("onboarding-step2-subtitle").
						FontSize(14.5).
						FontWeight(500).
						LineHeight(1.55).
						TextColor(ui.RGBA(255, 255, 255, 0.97)).
						TextShadow(0, 1, 4, ui.RGBA(10, 24, 44, 0.74)).
						TextAlign(ui.Center)
				})

			// Single centered dark frosted card (Width 460, Radius 14).
			var footerFn func()
			if importRes != nil {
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
						BorderWidth(theme.BorderHairline, 0, 0, 0).
						BorderColor(ui.RGBA(255, 255, 255, 0.10)).
						Gap(8).
						AlignItems(ui.Center).
						Children(func() {
							ui.Row(c).
								Size(18, 18).
								Radius(9).
								Background(ui.Hex("#34c759")).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Shrink(0).
								Children(func() {
									ui.Icon(c, lucide.Check()).FontSize(11).TextColor(ui.Hex("#ffffff"))
								})
							ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).Children(func() {
								ui.Text(c, summary).
									FontSize(12.5).
									FontWeight(500).
									TextColor(ui.Hex("#eef2f6"))
								if srcName != "" {
									ui.Text(c, "来源："+srcName+"（原文件未作任何改动）").
										FontSize(11).
										TextColor(ui.RGBA(255, 255, 255, 0.56)).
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
						BorderWidth(theme.BorderHairline, 0, 0, 0).
						BorderColor(ui.RGBA(255, 255, 255, 0.10)).
						Gap(7).
						AlignItems(ui.Center).
						Children(func() {
							ui.Icon(c, lucide.TriangleAlert()).FontSize(13).TextColor(ui.Hex("#fbbf24")).Shrink(0)
							ui.Text(c, errMsg).FontSize(12).TextColor(ui.Hex("#fde68a")).Grow(1).Shrink(1)
						})
				}
			}

			btnLabel := "选择…"
			if importing {
				btnLabel = "导入中…"
			}
			renderOnboardingCard(
				c,
				"onboarding-card-import",
				lucide.FolderInput(),
				"导入文件夹",
				"",
				"Obsidian、Typora 或任何放着 Markdown 的文件夹",
				func() {
					if renderOnboardingCardButton(c, "onboarding-import-choose", btnLabel, false, importing) {
						a.triggerOnboardingImport(st)
					}
				},
				footerFn,
			)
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
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastError,
				Message:     "选择导入目录失败",
				Description: err.Error(),
			})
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
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastWarning,
				Message:     "无法打开系统目录选择器",
				Description: "跳过后可随时从设置 → 文档库导入 .md / .zip",
			})
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		a.importOnboardingSourcePath(st, paths[0])
	}()
}

// importOnboardingSourcePath performs a strictly read-only copy import of a local Markdown
// directory, .zip archive, or .md file into Mote's local SQLite & CAS store without touching
// any original files on disk.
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
				a.pushQuietToast(QuietToastItem{
					Kind:        QuietToastWarning,
					Message:     "未找到可导入的 Markdown 文件",
					Description: filepath.Base(cleaned),
				})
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
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastError,
				Message:     "导入失败",
				Description: err.Error(),
			})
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
		a.pushQuietToast(QuietToastItem{
			Kind:        QuietToastSuccess,
			Message:     "导入完成",
			Description: desc,
		})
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

// --- Shared Quiet.md Onboarding Primitives ---

// renderOnboardingMoteLogo renders the 56x56 soft-glow rounded Mote app icon tile via pure GPU vectors.
func renderOnboardingMoteLogo(c *ui.Context) {
	ui.Box(c).Key("onboarding-mote-logo").
		Size(56, 56).
		Radius(14).
		Border(0.5, ui.RGBA(255, 255, 255, 0.85)).
		Shadow(0, 0, 22, 2, ui.RGBA(255, 255, 255, 0.28)).
		Shadow(0, 10, 26, -4, ui.RGBA(0, 0, 0, 0.34)).
		Draw(func(p *ui.Painter, r ui.Rect) {
			// Luminous pearlescent icon tile backdrop.
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(255, 255, 255, 0.98), At: 0.0},
					{Color: ui.RGBA(236, 241, 248, 0.96), At: 1.0},
				},
			}, 14)

			// Subtle inner top sheen line.
			p.Stroke(ui.Rect{X: r.X + 0.75, Y: r.Y + 0.75, W: r.W - 1.5, H: r.H - 1.5},
				ui.RGBA(255, 255, 255, 0.65), 13.25, 0.75)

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
			p.StrokePath(&mPath, 4.4, ui.Hex("#1e2028"))

			// Quiet cerulean accent dot above right shoulder.
			var dot ui.Path
			dot.Circle(r.X+r.W*0.77, r.Y+r.H*0.22, 3.0)
			p.FillPath(&dot, ui.Hex("#3b78e7"))
		})
}

func renderOnboardingCard(
	c *ui.Context,
	key string,
	icon *ui.SVG,
	title string,
	badge string,
	subtitle string,
	right func(),
	footer func(),
) {
	ui.Column(c).Key(key).
		Width(onboardingCardWidth).
		Padding(14, 16).
		Gap(8).
		Radius(onboardingCardRad).
		Background(ui.RGBA(32, 33, 36, 0.88)).
		Border(theme.BorderHairline, ui.RGBA(255, 255, 255, 0.14)).
		Shadow(0, 10, 28, -6, ui.RGBA(0, 0, 0, 0.38)).
		Shadow(0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.22)).
		Children(func() {
			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(12).AlignItems(ui.Center).Children(func() {
					// Translucent icon well
					ui.Row(c).
						Size(36, 36).
						Radius(10).
						Background(ui.RGBA(255, 255, 255, 0.08)).
						Border(theme.BorderHairline, ui.RGBA(255, 255, 255, 0.09)).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Shrink(0).
						Children(func() {
							ui.Icon(c, icon).FontSize(16).TextColor(ui.RGBA(255, 255, 255, 0.90))
						})

					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
							ui.Text(c, title).
								FontSize(14).
								FontWeight(500).
								TextColor(ui.Hex("#f4f5f7")).
								SingleLine()
							if strings.TrimSpace(badge) != "" {
								ui.Row(c).
									Height(19).
									MaxWidth(176).
									PaddingX(6).
									Radius(5).
									Background(ui.RGBA(255, 255, 255, 0.08)).
									Border(theme.BorderHairline, ui.RGBA(255, 255, 255, 0.10)).
									AlignItems(ui.Center).
									Shrink(1).
									Children(func() {
										ui.Text(c, badge).
											FontSize(11).
											TextColor(ui.RGBA(255, 255, 255, 0.78)).
											SingleLine()
									})
							}
						})
						ui.Text(c, subtitle).
							FontSize(11.5).
							LineHeight(1.38).
							TextColor(ui.RGBA(255, 255, 255, 0.62))
					})
				})

				if right != nil {
					ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(right)
				}
			})

			if footer != nil {
				footer()
			}
		})
}

func renderOnboardingCardButton(c *ui.Context, key, label string, primary bool, disabled bool) bool {
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Height(30).
		PaddingX(13).
		Radius(8).
		Row().
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0)

	if disabled {
		btn.Disabled(true).Cursor(ui.CursorNotAllowed).Opacity(0.55)
	} else {
		btn.Cursor(ui.CursorPointer)
	}

	hovered := btn.Hovered() && !disabled
	pressed := btn.Pressed() && !disabled

	var bg, borderCol, fg ui.Color
	if primary {
		fg = ui.Hex("#18191c")
		borderCol = ui.RGBA(255, 255, 255, 0.90)
		switch {
		case pressed:
			bg = ui.RGBA(228, 231, 236, 0.96)
		case hovered:
			bg = ui.Hex("#ffffff")
		default:
			bg = ui.RGBA(248, 249, 251, 0.94)
		}
	} else {
		fg = ui.RGBA(255, 255, 255, 0.92)
		borderCol = ui.RGBA(255, 255, 255, 0.15)
		switch {
		case pressed:
			bg = ui.RGBA(255, 255, 255, 0.22)
		case hovered:
			bg = ui.RGBA(255, 255, 255, 0.16)
		default:
			bg = ui.RGBA(255, 255, 255, 0.10)
		}
	}

	btn.Background(bg).Border(theme.BorderHairline, borderCol)
	btn.Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(fg).SingleLine()
	})
	return !disabled && btn.Clicked()
}

func renderOnboardingGlassPill(c *ui.Context, key, label string, icon *ui.SVG, elevated bool) bool {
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
		Radius(999).
		Row().
		Gap(6).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		FocusRing(false).
		Shrink(0)

	bg := ui.RGBA(24, 26, 30, 0.72)
	if btn.Pressed() {
		bg = ui.RGBA(18, 20, 24, 0.90)
	} else if btn.Hovered() {
		bg = ui.RGBA(36, 38, 44, 0.84)
	}
	btn.Background(bg).
		Border(theme.BorderHairline, ui.RGBA(255, 255, 255, 0.18)).
		Shadow(0, 4, 14, -2, ui.RGBA(0, 0, 0, 0.30))

	btn.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(14).TextColor(ui.RGBA(255, 255, 255, 0.92))
		}
		ui.Text(c, label).
			FontSize(13).
			FontWeight(500).
			TextColor(ui.RGBA(255, 255, 255, 0.94)).
			SingleLine()
	})
	return btn.Clicked()
}

func renderOnboardingPrimaryPill(c *ui.Context, key, label string, autoFocus bool) bool {
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Height(36).
		PaddingX(18).
		Radius(999).
		Row().
		Gap(5).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		FocusRing(false).
		Shrink(0)

	if autoFocus {
		btn.Focus()
	}

	bg := ui.RGBA(255, 255, 255, 0.96)
	if btn.Pressed() {
		bg = ui.RGBA(232, 235, 240, 0.96)
	} else if btn.Hovered() {
		bg = ui.Hex("#ffffff")
	}
	btn.Background(bg).
		Shadow(0, 6, 18, -2, ui.RGBA(0, 0, 0, 0.32)).
		Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.16))

	btn.Children(func() {
		ui.Text(c, label).
			FontSize(13.5).
			FontWeight(600).
			TextColor(ui.Hex("#18191c")).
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
