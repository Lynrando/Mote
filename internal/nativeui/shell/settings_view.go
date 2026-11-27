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
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/motion"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

const (
	settingsSidebarWidth float32 = 220
	settingsContentMaxW  float32 = 680
	defaultMoteVersion           = "0.2.0-dev"
)

type settingsSection string

const (
	settingsSectionGeneral   settingsSection = "general"
	settingsSectionAppear    settingsSection = "appearance"
	settingsSectionShortcuts settingsSection = "shortcuts"
	settingsSectionLibrary   settingsSection = "library"
	settingsSectionTrash     settingsSection = "trash"
	settingsSectionAbout     settingsSection = "about"
)

// settingsPageState stores per-App transient state for the full-page Settings view
// without modifying App's struct layout in app.go.
type settingsPageState struct {
	section            settingsSection
	trashFilter        string // "all" | "docs" | "folders"
	confirmEmptyTrash  bool
	hotkeyDraft        string
	hotkeySyncedAcc    string
	hotkeyFocused      bool
	hotkeyErr          string
	replayOnboarding   bool
	onReplayOnboarding func()
	openImportDirFn    func() (string, error)
	importingDir       bool
}

var (
	settingsStateMu  sync.Mutex
	settingsStateMap = make(map[*App]*settingsPageState)
)

func (a *App) settingsUI() *settingsPageState {
	settingsStateMu.Lock()
	defer settingsStateMu.Unlock()
	st, ok := settingsStateMap[a]
	if !ok {
		st = &settingsPageState{
			section:     settingsSectionGeneral,
			trashFilter: "all",
		}
		settingsStateMap[a] = st
	}
	return st
}

// OpenSettingsSection opens the full-page Settings view directly on section
// ("general", "appearance", "shortcuts", "library", "trash", or "about").
func (a *App) OpenSettingsSection(section string) {
	st := a.settingsUI()
	st.section = normalizeSettingsSection(section)
	st.confirmEmptyTrash = false
	a.OpenSettings()
}

// CurrentSettingsSection returns the active Settings navigation section key.
func (a *App) CurrentSettingsSection() string {
	return string(a.settingsUI().section)
}

// SetReplayOnboarding registers an optional callback invoked when the user clicks
// "重新查看首次引导" in Settings -> 关于.
func (a *App) SetReplayOnboarding(fn func()) {
	settingsStateMu.Lock()
	st, ok := settingsStateMap[a]
	if !ok {
		st = &settingsPageState{section: settingsSectionGeneral, trashFilter: "all"}
		settingsStateMap[a] = st
	}
	st.onReplayOnboarding = fn
	settingsStateMu.Unlock()
}

// SetOpenImportDirFunc overrides the native directory picker used by Settings -> 文档库 -> 导入文件夹
// (primarily for deterministic headless tests).
func (a *App) SetOpenImportDirFunc(fn func() (string, error)) {
	settingsStateMu.Lock()
	st, ok := settingsStateMap[a]
	if !ok {
		st = &settingsPageState{section: settingsSectionGeneral, trashFilter: "all"}
		settingsStateMap[a] = st
	}
	st.openImportDirFn = fn
	settingsStateMu.Unlock()
}

// replayOnboardingRequested reports whether the user requested replaying the first-run
// Onboarding flow from Settings -> 关于. Consumed by onboarding_view.go (#8).
func (a *App) replayOnboardingRequested() bool {
	settingsStateMu.Lock()
	defer settingsStateMu.Unlock()
	st, ok := settingsStateMap[a]
	return ok && st.replayOnboarding
}

// clearReplayOnboarding resets the Onboarding replay flag once consumed by onboarding_view.go (#8).
func (a *App) clearReplayOnboarding() {
	settingsStateMu.Lock()
	if st, ok := settingsStateMap[a]; ok {
		st.replayOnboarding = false
	}
	settingsStateMu.Unlock()
}

func (a *App) requestReplayOnboarding() {
	settingsStateMu.Lock()
	st, ok := settingsStateMap[a]
	if !ok {
		st = &settingsPageState{section: settingsSectionGeneral, trashFilter: "all"}
		settingsStateMap[a] = st
	}
	st.replayOnboarding = true
	cb := st.onReplayOnboarding
	settingsStateMu.Unlock()

	a.CloseSettings()
	if cb != nil {
		cb()
	}
	a.st.Invalidate()
}

func normalizeSettingsSection(raw string) settingsSection {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(settingsSectionAppear):
		return settingsSectionAppear
	case string(settingsSectionShortcuts):
		return settingsSectionShortcuts
	case string(settingsSectionLibrary):
		return settingsSectionLibrary
	case string(settingsSectionTrash):
		return settingsSectionTrash
	case string(settingsSectionAbout):
		return settingsSectionAbout
	default:
		return settingsSectionGeneral
	}
}

func (a *App) currentDesktopSettings(snap state.WorkspaceSnapshot) config.DesktopSettings {
	if store := a.st.Settings(); store != nil {
		return store.Get()
	}
	return snap.DesktopSettings
}

// renderFullPageSettings renders the Quiet.md / macOS-style full-page Settings view
// in-place inside MainView whenever a.settingsOpen is true.
func (a *App) renderFullPageSettings(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
) bool {
	if !a.settingsOpen {
		return false
	}

	st := a.settingsUI()
	if st.section == "" {
		st.section = settingsSectionGeneral
	}
	if st.trashFilter == "" {
		st.trashFilter = "all"
	}
	if st.section != settingsSectionShortcuts {
		st.hotkeyFocused = false
	}

	deletedDocs := state.BuildDeletedUnifiedDocs(snap)
	trashCount := len(deletedDocs) + len(snap.DeletedFolders)

	bar := c.TitleBar()
	barH := max(bar.Height, 44)

	ui.Row(c).Key("mote-settings-shell").Fill().AlignItems(ui.Stretch).Children(func() {
		a.renderSettingsSidebar(c, pal, prefs, st, bar, barH, trashCount)

		canvas := ui.Column(c).Key("mote-settings-canvas").
			Grow(1).
			Shrink(1).
			MinWidth(0).
			FillHeight().
			Background(pal.BgPaper).
			BorderWidth(0, 0, 0, theme.BorderHairline).
			BorderColor(pal.DividerHairline)
		if pal.Dark {
			canvas.Shadow(-1, 0, 8, 0, ui.RGBA(0, 0, 0, 0.30))
		} else {
			canvas.Shadow(-1, 0, 8, 0, ui.RGBA(15, 23, 42, 0.04))
		}

		canvas.Children(func() {
			// Frameless draggable window strip matching the workspace top bar height.
			ui.Row(c).Key("settings-canvas-drag").
				FillWidth().
				Height(barH).
				Shrink(0).
				DragWindow()

			ui.Scroll(c).Key("settings-scroll-" + string(st.section)).
				Grow(1).
				Shrink(1).
				MinHeight(0).
				FillWidth().
				Children(func() {
					ui.Column(c).
						FillWidth().
						AlignItems(ui.Center).
						Padding(48, 40, 56, 40).
						Children(func() {
							ui.Column(c).
								FillWidth().
								MaxWidth(settingsContentMaxW).
								Gap(20).
								Children(func() {
									switch st.section {
									case settingsSectionAppear:
										a.renderSettingsAppearance(c, pal, prefs)
									case settingsSectionShortcuts:
										a.renderSettingsShortcuts(c, pal, snap, st)
									case settingsSectionLibrary:
										a.renderSettingsLibrary(c, pal, snap, st)
									case settingsSectionTrash:
										a.renderSettingsTrash(c, pal, snap, deletedDocs, st)
									case settingsSectionAbout:
										a.renderSettingsAbout(c, pal)
									default:
										a.renderSettingsGeneral(c, pal, snap, prefs)
									}
								})
						})
				})
		})
	})

	// Keyboard shortcuts inside Settings:
	// Esc closes confirmation banner first, or exits Settings when not recording a hotkey / typing text.
	if st.confirmEmptyTrash && c.Shortcut(0, ui.KeyEscape) {
		st.confirmEmptyTrash = false
	} else if !st.hotkeyFocused && !c.FocusTakesText() && c.Shortcut(0, ui.KeyEscape) {
		a.CloseSettings()
	} else if !st.hotkeyFocused && !c.FocusTakesText() && c.Shortcut(ui.Cmd, ui.KeySlash) {
		st.section = settingsSectionShortcuts
		st.confirmEmptyTrash = false
	}

	return true
}

func (a *App) renderSettingsSidebar(
	c *ui.Context,
	pal theme.Palette,
	prefs state.UIPrefs,
	st *settingsPageState,
	bar ui.TitleBar,
	barH float32,
	trashCount int,
) {
	trafficSafe := max(bar.Left+6, 76)

	sb := ui.Column(c).Key("settings-sidebar").
		Width(settingsSidebarWidth).
		Shrink(0).
		FillHeight().
		Padding(0, 10, 12, 10).
		Gap(2)

	// Always paint Quiet.md BgSidebar when vibrancy isn't transparent behind the sidebar.
	if !c.Vibrancy() || prefs.SidebarCollapsed || a.focusMode {
		sb.Background(pal.BgSidebar)
	}

	sb.Children(func() {
		// Top traffic-light safe drag strip + subtle sidebar / home micro-icons.
		ui.Row(c).Key("settings-sb-topbar").
			FillWidth().
			Height(barH).
			AlignItems(ui.Center).
			Gap(2).
			Children(func() {
				ui.Row(c).Key("settings-sb-drag").Grow(1).MinWidth(trafficSafe).FillHeight().DragWindow()

				wsBtn := action.ActionIcon(c.Key("settings-sb-workspace"), lucide.PanelLeft(), action.ActionIconProps{
					Size:      lobetheme.Small,
					GlyphSize: 14.5,
					BlockSize: 28,
					Title:     "返回工作区",
				})
				wsBtn.TextColor(pal.TextSecondary)
				if wsBtn.Clicked() {
					a.CloseSettings()
				}

				homeBtn := action.ActionIcon(c.Key("settings-sb-home"), lucide.House(), action.ActionIconProps{
					Size:      lobetheme.Small,
					GlyphSize: 14.5,
					BlockSize: 28,
					Title:     "返回主页",
				})
				homeBtn.TextColor(pal.TextSecondary)
				if homeBtn.Clicked() {
					a.CloseSettings()
					a.NavigateTo(state.NavTarget{Kind: state.NavHome})
				}
			})

		// Soft section heading "设置"
		ui.Text(c, "设置").
			Key("settings-sb-heading").
			FontSize(11.5).
			FontWeight(500).
			TextColor(pal.TextTertiary).
			Padding(8, 10, 4, 10).
			SingleLine()

		type navItem struct {
			sec   settingsSection
			label string
			icon  *ui.SVG
			badge int
		}
		items := []navItem{
			{sec: settingsSectionGeneral, label: "通用", icon: lucide.SlidersHorizontal()},
			{sec: settingsSectionAppear, label: "外观", icon: lucide.Palette()},
			{sec: settingsSectionShortcuts, label: "快捷键", icon: lucide.Keyboard()},
			{sec: settingsSectionLibrary, label: "文档库", icon: lucide.Database()},
			{sec: settingsSectionTrash, label: "回收站", icon: lucide.Trash2(), badge: trashCount},
			{sec: settingsSectionAbout, label: "关于", icon: lucide.Info()},
		}

		for _, it := range items {
			item := it
			active := st.section == item.sec
			row := ui.ButtonBase(c.Key("settings-nav-" + string(item.sec))).
				Label(item.label).
				FillWidth().
				Height(32).
				PaddingX(10).
				Radius(theme.RadiusPill).
				Row().
				Gap(9).
				Justify(ui.Start).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)
			hovered := row.Hovered()
			if active {
				row.Background(pal.BgPillActive)
			} else if hovered {
				row.Background(pal.BgHover)
			}
			row.Children(func() {
				icCol := pal.TextSecondary
				fgCol := pal.TextSecondary
				weight := 400
				if active {
					icCol = pal.IconPrimary
					fgCol = pal.Text
					weight = 500
				} else if hovered {
					icCol = pal.Text
					fgCol = pal.Text
				}
				ui.Icon(c, item.icon).FontSize(14.5).TextColor(icCol)
				ui.Text(c, item.label).FontSize(13.5).FontWeight(weight).TextColor(fgCol).Grow(1).Shrink(1).SingleLine()
				if item.badge > 0 {
					badgeBg := ui.RGBA(15, 23, 42, 0.07)
					if pal.Dark {
						badgeBg = ui.RGBA(255, 255, 255, 0.09)
					}
					ui.Row(c).
						Height(18).
						MinWidth(20).
						PaddingX(6).
						Radius(9).
						Background(badgeBg).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Shrink(0).
						Children(func() {
							ui.Text(c, fmt.Sprintf("%d", item.badge)).
								FontSize(11).
								FontWeight(500).
								TextColor(pal.TextSecondary).
								SingleLine()
						})
				}
			})
			if row.Clicked() {
				st.section = item.sec
				st.confirmEmptyTrash = false
				st.hotkeyErr = ""
			}
		}

		ui.Spacer(c)

		// Bottom-left fixed "← 返回" exit button
		ui.Row(c).Key("settings-sb-bottom").FillWidth().Padding(4, 0, 0, 0).Children(func() {
			backBtn := ui.ButtonBase(c.Key("settings-back-btn")).
				Label("返回").
				FillWidth().
				Height(32).
				PaddingX(10).
				Radius(theme.RadiusPill).
				Row().
				Gap(8).
				Justify(ui.Start).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)
			hovered := backBtn.Hovered()
			if hovered {
				backBtn.Background(pal.BgHover)
			}
			backBtn.Children(func() {
				fg := pal.TextSecondary
				if hovered {
					fg = pal.Text
				}
				ui.Icon(c, lucide.ArrowLeft()).FontSize(14).TextColor(fg)
				ui.Text(c, "返回").FontSize(13).FontWeight(400).TextColor(fg).Grow(1).Shrink(1).SingleLine()
			})
			if backBtn.Clicked() {
				a.CloseSettings()
			}
		})
	})
}

// --- Section 1: 通用 ---

func (a *App) renderSettingsGeneral(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
) {
	ds := a.currentDesktopSettings(snap)

	renderSettingsPageHeader(c, pal, "通用", "管理应用界面语言、启动方式与基础偏好设置")

	renderSettingsCard(c, pal, "settings-card-general-basic", "语言与启动", []func(){
		func() {
			lang := state.NormalizeLanguage(prefs.Language)
			prev := lang
			renderSettingsRow(c, pal, "settings-row-lang",
				"界面语言",
				"选择 Mote 界面显示语言",
				func() {
					renderQuietSelect(c, pal, "settings-lang-select", "界面语言", &lang, []field.SelectOption{
						{Value: "zh-CN", Label: "简体中文"},
						{Value: "en-US", Label: "English"},
					}, 136)
					if lang != prev {
						next := lang
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.Language = next
						})
					}
				},
			)
		},
		func() {
			idx := 1 // 主页
			if state.NormalizeStartupOpen(prefs.StartupOpen) == state.StartupOpenLast {
				idx = 0
			}
			renderSettingsRow(c, pal, "settings-row-startup",
				"启动时打开",
				"设置重新打开应用时默认进入的页面",
				func() {
					if renderQuietSegmented(c, pal, "settings-startup-seg", &idx, []string{"上次文档", "主页"}) {
						next := state.StartupOpenHome
						if idx == 0 {
							next = state.StartupOpenLast
						}
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.StartupOpen = next
						})
					}
				},
			)
		},
		func() {
			kind := state.NormalizeQuickCreateDefault(prefs.QuickCreateDefault)
			prev := kind
			renderSettingsRow(c, pal, "settings-row-quickcreate",
				"快捷新建默认类型",
				"点击新建或按下 ⌘N 时默认创建的文档类型",
				func() {
					renderQuietSelect(c, pal, "settings-quickcreate-select", "快捷新建默认类型", &kind, []field.SelectOption{
						{Value: state.QuickCreateLast, Label: "记住上次"},
						{Value: state.QuickCreateNote, Label: "普通笔记"},
						{Value: state.QuickCreateWhiteboard, Label: "无限白板"},
					}, 136)
					if kind != prev {
						next := kind
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.QuickCreateDefault = next
						})
					}
				},
			)
		},
	})

	renderSettingsCard(c, pal, "settings-card-general-behavior", "编辑与桌面行为", []func(){
		func() {
			autoLoc := ds.AutoLocalizeImages
			renderSettingsRow(c, pal, "settings-row-autoloc",
				"自动下载网络图片",
				"关闭后不联网，粘贴外链图时不自动抓取",
				func() {
					if renderQuietSwitch(c, pal, "settings-autoloc-sw", "自动下载网络图片", &autoLoc) {
						v := autoLoc
						_ = a.updateDesktopSettings(config.DesktopSettingsPatch{AutoLocalizeImages: &v})
					}
				},
			)
		},
		func() {
			hideOnClose := ds.HideOnClose
			renderSettingsRow(c, pal, "settings-row-hideclose",
				"关闭窗口时隐藏到托盘",
				"点击窗口红点时最小化到系统托盘继续后台服务",
				func() {
					if renderQuietSwitch(c, pal, "settings-hideclose-sw", "关闭窗口时隐藏到托盘", &hideOnClose) {
						v := hideOnClose
						_ = a.updateDesktopSettings(config.DesktopSettingsPatch{HideOnClose: &v})
					}
				},
			)
		},
		func() {
			backToTitle := prefs.BackspaceToTitle
			renderSettingsRow(c, pal, "settings-row-backtitle",
				"退格键回到标题",
				"在正文开头按退格键时回到标题",
				func() {
					if renderQuietSwitch(c, pal, "settings-backtitle-sw", "退格键回到标题", &backToTitle) {
						next := backToTitle
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.BackspaceToTitle = next
						})
					}
				},
			)
		},
	})
}

// --- Section 2: 外观 ---

func (a *App) renderSettingsAppearance(
	c *ui.Context,
	pal theme.Palette,
	prefs state.UIPrefs,
) {
	renderSettingsPageHeader(c, pal, "外观", "自定义静谧纸面主题、文档排版预设与阅读栏宽")

	renderSettingsCard(c, pal, "settings-card-appearance-core", "主题与排版", []func(){
		func() {
			idx := 0
			switch theme.ParseThemeMode(string(prefs.ThemeMode)) {
			case theme.ThemeLight:
				idx = 1
			case theme.ThemeDark:
				idx = 2
			}
			renderSettingsRow(c, pal, "settings-row-theme",
				"应用主题",
				"跟随系统外观，或固定使用浅色纸面 / 深色暗夜",
				func() {
					if renderQuietSegmented(c, pal, "settings-theme-seg", &idx, []string{"跟随系统", "浅色", "深色"}) {
						mode := theme.ThemeSystem
						if idx == 1 {
							mode = theme.ThemeLight
						} else if idx == 2 {
							mode = theme.ThemeDark
						}
						a.SetThemeMode(mode)
					}
				},
			)
		},
		func() {
			idx := 0
			if theme.ParseTypographyPreset(string(prefs.Typography)) == theme.TypographyCraft {
				idx = 1
			}
			renderSettingsRow(c, pal, "settings-row-typo",
				"文档排版预设",
				"飞书舒朗适合长文沉浸阅读，Craft 精致更紧凑醒目",
				func() {
					if renderQuietSegmented(c, pal, "settings-typo-seg", &idx, []string{"飞书舒朗", "Craft 精致"}) {
						preset := theme.TypographyFeishu
						if idx == 1 {
							preset = theme.TypographyCraft
						}
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.Typography = preset
						})
					}
				},
			)
		},
		func() {
			idx := 0
			if theme.NormalizePaperWidth(prefs.PaperWidth) >= theme.WidthWide {
				idx = 1
			}
			renderSettingsRow(c, pal, "settings-row-width",
				"纸张宽度",
				"控制笔记正文纸张的最大内容宽度",
				func() {
					if renderQuietSegmented(c, pal, "settings-width-seg", &idx, []string{"标准 820px", "宽幅 1120px"}) {
						w := theme.WidthStandard
						if idx == 1 {
							w = theme.WidthWide
						}
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.PaperWidth = w
						})
					}
				},
			)
		},
	})

	// Subtle live typography preview reflecting current preset & paper width.
	metrics := theme.MetricsFor(prefs.Typography)
	presetLabel := "飞书舒朗"
	if theme.ParseTypographyPreset(string(prefs.Typography)) == theme.TypographyCraft {
		presetLabel = "Craft 精致"
	}
	widthLabel := fmt.Sprintf("标准 %dpx", theme.WidthStandard)
	if theme.NormalizePaperWidth(prefs.PaperWidth) >= theme.WidthWide {
		widthLabel = fmt.Sprintf("宽幅 %dpx", theme.WidthWide)
	}
	renderSettingsCard(c, pal, "settings-card-appearance-preview", "纸面效果预览", []func(){
		func() {
			ui.Column(c).Key("settings-typo-preview").FillWidth().Padding(16, 18).Gap(8).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
					ui.Text(c, "静谧纸张，专注书写").
						FontSize(metrics.H2Size - 3).
						FontWeight(int(metrics.HeadingWeight)).
						TextColor(pal.Text).
						SingleLine()
					renderQuietBadge(c, pal, fmt.Sprintf("%s · %s", presetLabel, widthLabel))
				})
				ui.Text(c, fmt.Sprintf("正文 %.0fpx · 行高 %.2f · 段落间距 %.0fpx — 所见即所得，更改外观后实时生效。",
					metrics.BodySize, metrics.LineHeight, metrics.ParagraphGap)).
					FontSize(metrics.BodySize - 2).
					LineHeight(metrics.LineHeight).
					TextColor(pal.TextSecondary)
			})
		},
	})
}

// --- Section 3: 快捷键 ---

func (a *App) renderSettingsShortcuts(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	st *settingsPageState,
) {
	ds := a.currentDesktopSettings(snap)
	curAcc := strings.TrimSpace(ds.QuickNoteHotkey)
	if curAcc == "" {
		curAcc = config.DefaultQuickNoteHotkey
	}
	if st.hotkeySyncedAcc != curAcc {
		st.hotkeyDraft = acceleratorToDisplayHotkey(curAcc)
		st.hotkeySyncedAcc = curAcc
	}
	defaultDisplayHK := acceleratorToDisplayHotkey(config.DefaultQuickNoteHotkey)

	renderSettingsPageHeader(c, pal, "快捷键", "自定义全局随手记热键并查阅应用内快捷操作")

	// Card 1: 全局快捷键
	renderSettingsCard(c, pal, "settings-card-global-hotkey", "全局快捷键", []func(){
		func() {
			ui.Column(c).Key("settings-row-global-qn").FillWidth().Padding(14, 16).Gap(10).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
						ui.Text(c, "随手记（Quick Note）全局热键").
							FontSize(13.5).
							FontWeight(500).
							TextColor(pal.Text).
							SingleLine()
						ui.Text(c, "点击输入框按下新的组合键即可录制并实时生效（默认 ⌥ Space）").
							FontSize(12).
							TextColor(pal.TextSecondary)
					})
					ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
						var hkEl ui.Element
						ui.Box(c).Width(156).Children(func() {
							hkEl = field.HotkeyInput(c.Key("settings-qn-hotkey-input"), &st.hotkeyDraft, field.HotkeyInputProps{
								Placeholder: "点击录制热键",
								ResetValue:  defaultDisplayHK,
								Conflicts:   []string{"mod+k", "mod+n", "mod+.", "mod+\\", "mod+/", "mod+[", "mod+]"},
								OnConflict: func(keys string) {
									st.hotkeyErr = fmt.Sprintf("热键 %s 与应用内快捷键冲突，请更换其他组合键", keys)
								},
							}).Label("随手记全局热键")
						})
						st.hotkeyFocused = hkEl.Focused()

						// Compare against synced accelerator rather than pre-call draft because
						// mygo/ui runs HandleInput (mutating st.hotkeyDraft) before the frame renders.
						syncedDisplay := acceleratorToDisplayHotkey(st.hotkeySyncedAcc)
						if st.hotkeyDraft != syncedDisplay && strings.TrimSpace(st.hotkeyDraft) != "" {
							acc := displayHotkeyToAccelerator(st.hotkeyDraft)
							if err := a.updateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &acc}); err != nil {
								st.hotkeyErr = err.Error()
								st.hotkeyDraft = acceleratorToDisplayHotkey(curAcc)
							} else {
								st.hotkeyErr = ""
								st.hotkeySyncedAcc = acc
								curAcc = acc
								a.pushQuietToast(QuietToastItem{
									Kind:        QuietToastSuccess,
									Message:     "随手记热键已更新",
									Description: acc,
								})
							}
						}

						if curAcc != config.DefaultQuickNoteHotkey {
							if renderQuietButton(c, pal, "settings-qn-hotkey-reset", "重置默认", lucide.RotateCcw(), false, false) {
								defAcc := config.DefaultQuickNoteHotkey
								if err := a.updateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &defAcc}); err != nil {
									st.hotkeyErr = err.Error()
								} else {
									st.hotkeyErr = ""
									st.hotkeyDraft = defaultDisplayHK
									st.hotkeySyncedAcc = defAcc
									a.pushQuietToast(QuietToastItem{
										Kind:        QuietToastSuccess,
										Message:     "已恢复默认热键",
										Description: defAcc,
									})
								}
							}
						}
					})
				})

				if st.hotkeyErr != "" {
					ui.Row(c).FillWidth().Padding(8, 10).Radius(theme.RadiusPill).Background(pal.DangerSoft).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, lucide.TriangleAlert()).FontSize(13).TextColor(pal.Danger)
						ui.Text(c, st.hotkeyErr).FontSize(12).TextColor(pal.Danger).Grow(1).Shrink(1)
					})
				}
			})
		},
	})

	// Card 2: 应用内快捷键速查
	type shortcutGroup struct {
		key   string
		title string
		rows  []shortcutRow
	}
	groups := []shortcutGroup{
		{
			key:   "nav",
			title: "应用内快捷键速查 · 导航与搜索",
			rows: []shortcutRow{
				{label: "搜索与命令面板", keys: "mod+k"},
				{label: "快捷新建文档（遵循默认类型）", keys: "mod+n"},
				{label: "历史后退", keys: "mod+["},
				{label: "历史前进", keys: "mod+]"},
				{label: "打开快捷键速查表", keys: "mod+/"},
			},
		},
		{
			key:   "edit",
			title: "编辑、斜杠、双链与多栏",
			rows: []shortcutRow{
				{label: "页内查找", keys: "mod+f"},
				{label: "页内查找与替换", keys: "mod+alt+f"},
				{label: "撤销", keys: "mod+z"},
				{label: "重做", keys: "mod+shift+z"},
				{label: "斜杠块菜单（多栏 / 公式 / 白板）", keys: "/"},
				{label: "插入双向链接", keys: "[["},
				{label: "Quick Note 保存并新建", keys: "mod+enter"},
			},
		},
		{
			key:   "wb",
			title: "白板画布",
			rows: []shortcutRow{
				{label: "选择 / 抓手工具", keys: "tag:V / H"},
				{label: "画笔 / 矩形 / 便签", keys: "tag:P / R / S"},
				{label: "箭头 / 画框 / 附加笔记", keys: "tag:A / F / N"},
				{label: "创建元素副本", keys: "mod+d"},
				{label: "按住平移画布", keys: "space"},
			},
		},
		{
			key:   "window",
			title: "侧栏与窗口",
			rows: []shortcutRow{
				{label: "折叠 / 展开侧边栏", keys: "mod+\\"},
				{label: "切换专注模式", keys: "mod+."},
				{label: "行内重命名选中目录", keys: "f2"},
				{label: "退出设置并返回工作区", keys: "esc"},
			},
		},
	}

	for _, grp := range groups {
		g := grp
		rowFns := make([]func(), 0, len(g.rows))
		for ri, row := range g.rows {
			r := row
			rowKey := fmt.Sprintf("settings-sc-%s-%d", g.key, ri)
			rowFns = append(rowFns, func() {
				ui.Row(c).Key(rowKey).
					FillWidth().
					MinHeight(44).
					Padding(10, 16).
					Gap(16).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					Children(func() {
						ui.Text(c, r.label).FontSize(13).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()
						renderShortcutKeyCap(c, pal, r.keys)
					})
			})
		}
		renderSettingsCard(c, pal, "settings-sc-card-"+g.key, g.title, rowFns)
	}
}

func renderShortcutKeyCap(c *ui.Context, pal theme.Palette, keys string) {
	switch {
	case strings.HasPrefix(keys, "tag:"):
		renderQuietBadge(c, pal, strings.TrimPrefix(keys, "tag:"))
	case keys == "/" || keys == "[[":
		renderQuietBadge(c, pal, keys)
	default:
		display.Hotkey(c, keys, display.HotkeyProps{Size: lobetheme.Small})
	}
}

// --- Section 4: 文档库 ---

func (a *App) renderSettingsLibrary(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	st *settingsPageState,
) {
	renderSettingsPageHeader(c, pal, "文档库", "本地数据存储位置、Markdown/Obsidian 迁移、模板库与可选单数据库")

	dataDir := strings.TrimSpace(a.st.DataDir())
	if dataDir == "" {
		dataDir = "~/.mote"
	}

	a.mu.Lock()
	importingFiles := a.settingsImporting
	exporting := a.settingsExporting
	a.mu.Unlock()

	settingsStateMu.Lock()
	importingDir := st.importingDir
	settingsStateMu.Unlock()
	importing := importingFiles || importingDir

	// Card 1: 本地存储与迁移
	renderSettingsCard(c, pal, "settings-card-lib-storage", "本地存储与迁移", []func(){
		func() {
			renderSettingsRow(c, pal, "settings-row-datadir",
				"本地数据目录",
				dataDir,
				func() {
					if renderQuietButton(c, pal, "settings-copy-datadir", "复制路径", lucide.Copy(), false, false) {
						copyTextSafely(dataDir)
						a.pushQuietToast(QuietToastItem{
							Kind:        QuietToastSuccess,
							Message:     "已复制数据目录",
							Description: dataDir,
						})
					}
				},
			)
		},
		func() {
			fileBtnLabel := "导入文件 (.md / .zip)"
			dirBtnLabel := "导入文件夹"
			if importing {
				fileBtnLabel = "正在导入…"
			}
			renderSettingsRow(c, pal, "settings-row-import",
				"导入 Markdown / Obsidian（.md 或 .zip）",
				"自动解析 YAML Frontmatter、多级目录、本地图片与 [[双链]]",
				func() {
					if renderQuietButton(c, pal, "settings-import-files", fileBtnLabel, lucide.Upload(), false, importing) {
						a.triggerQuickImport()
					}
					if renderQuietButton(c, pal, "settings-import-dir", dirBtnLabel, lucide.FolderOpen(), false, importing) {
						a.triggerImportDirectory()
					}
				},
			)
		},
		func() {
			expLabel := "导出全库备份 (.zip)"
			if exporting {
				expLabel = "正在打包…"
			}
			renderSettingsRow(c, pal, "settings-row-export",
				"导出全库备份 (.zip)",
				"打包全部笔记 Markdown、YAML Frontmatter、CAS 图片附件与白板数据",
				func() {
					if renderQuietButton(c, pal, "settings-export-zip", expLabel, lucide.Download(), false, exporting) {
						a.exportFullWorkspaceZip()
					}
				},
			)
		},
	})

	// Card 2: 模板与可选单数据库
	activeTemplates := 0
	for _, tpl := range snap.Templates {
		if tpl.DeletedAt == nil {
			activeTemplates++
		}
	}
	dbEnabled := snap.Database != nil
	dbRecordCount := 0
	dbName := "数据表"
	if snap.Database != nil {
		if strings.TrimSpace(snap.Database.Name) != "" {
			dbName = snap.Database.Name
		}
		for _, n := range snap.Notes {
			if n.DeletedAt == nil && n.DatabaseID != nil && *n.DatabaseID == snap.Database.ID {
				dbRecordCount++
			}
		}
	}

	card2Rows := []func(){
		func() {
			renderSettingsRow(c, pal, "settings-row-templates",
				"模板库",
				fmt.Sprintf("当前共有 %d 个可用模板，可在新建文档或斜杠菜单中快速复用", activeTemplates),
				func() {
					if renderQuietButton(c, pal, "settings-open-templates", "管理模板", lucide.LayoutTemplate(), false, false) {
						a.CloseSettings()
						a.NavigateTo(state.NavTarget{Kind: state.NavTemplates})
					}
				},
			)
		},
		func() {
			enabled := dbEnabled
			renderSettingsRow(c, pal, "settings-row-db-toggle",
				"可选单数据库（Database）",
				"按需开启表格 / 看板 / 画廊视图与自定义属性，关闭时保持零心智负担",
				func() {
					if renderQuietSwitch(c, pal, "settings-db-sw", "启用单数据库", &enabled) {
						a.setDatabaseEnabled(enabled)
					}
				},
			)
		},
	}

	if dbEnabled {
		card2Rows = append(card2Rows, func() {
			renderSettingsRow(c, pal, "settings-row-db-open",
				"打开数据库视图",
				fmt.Sprintf("当前数据表「%s」包含 %d 条结构化记录", dbName, dbRecordCount),
				func() {
					if renderQuietButton(c, pal, "settings-open-database", "打开数据库视图", lucide.Database(), false, false) {
						a.CloseSettings()
						a.NavigateTo(state.NavTarget{Kind: state.NavDatabase})
					}
				},
			)
		})
	}

	renderSettingsCard(c, pal, "settings-card-lib-features", "模板与可选单数据库", card2Rows)
}

func (a *App) triggerImportDirectory() {
	st := a.settingsUI()
	settingsStateMu.Lock()
	custom := st.openImportDirFn
	settingsStateMu.Unlock()

	if custom != nil {
		dir, err := custom()
		if err != nil {
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastError,
				Message:     "选择目录失败",
				Description: err.Error(),
			})
			return
		}
		if strings.TrimSpace(dir) != "" {
			a.importDirectoryPath(dir)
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
				Title:     "选择要导入的 Markdown / Obsidian 文件夹",
				Directory: true,
				Multiple:  false,
			})
		}()
		if panicHit || err != nil {
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastWarning,
				Message:     "无法打开系统目录选择器",
				Description: "请尝试导入 .zip 归档或 .md 文件",
			})
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		a.importDirectoryPath(paths[0])
	}()
}

var settingsImportImageExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
	".svg":  true,
}

func (a *App) importDirectoryPath(dirPath string) {
	ops := a.st.NoteOps()
	cleaned := strings.TrimSpace(dirPath)
	if ops == nil || cleaned == "" {
		return
	}

	st := a.settingsUI()
	settingsStateMu.Lock()
	st.importingDir = true
	settingsStateMu.Unlock()
	a.st.Invalidate()

	go func() {
		defer func() {
			settingsStateMu.Lock()
			st.importingDir = false
			settingsStateMu.Unlock()
			a.st.Invalidate()
		}()

		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		mdCount := 0

		walkErr := filepath.WalkDir(cleaned, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == cleaned {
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
			if !isMD && !settingsImportImageExts[ext] {
				return nil
			}
			rel, err := filepath.Rel(cleaned, p)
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
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastError,
				Message:     "扫描文件夹失败",
				Description: walkErr.Error(),
			})
			return
		}
		if err := zw.Close(); err != nil {
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastError,
				Message:     "打包目录失败",
				Description: err.Error(),
			})
			return
		}
		if mdCount == 0 {
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastWarning,
				Message:     "未找到可导入的 Markdown 文件",
				Description: filepath.Base(cleaned),
			})
			return
		}

		res, err := ops.ImportZipBytes(context.Background(), a.st.BlobService(), buf.Bytes(), "")
		if err != nil {
			a.pushQuietToast(QuietToastItem{
				Kind:        QuietToastError,
				Message:     "导入文件夹失败",
				Description: err.Error(),
			})
			return
		}
		_ = a.st.Refresh(context.Background())
		if res != nil {
			a.pushQuietToast(QuietToastItem{
				Kind:    QuietToastSuccess,
				Message: "导入完成",
				Description: fmt.Sprintf("新增 %d 篇笔记、%d 个目录、%d 张图片，解析 %d 条双链",
					res.NotesCreated, res.FoldersCreated, res.BlobsCreated, res.LinksResolved),
			})
		}
	}()
}

// --- Section 5: 回收站 ---

func (a *App) renderSettingsTrash(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	deletedDocs []state.DocItem,
	st *settingsPageState,
) {
	deletedFolders := snap.DeletedFolders
	totalAll := len(deletedDocs) + len(deletedFolders)

	renderSettingsPageHeader(c, pal, "回收站", "统一查看已删除的笔记、白板与文件夹，支持随时还原或永久清理")

	// Filter bar + Empty Trash action
	ui.Row(c).Key("settings-trash-toolbar").
		FillWidth().
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(12).
		Children(func() {
			filterIdx := 0
			switch st.trashFilter {
			case "docs":
				filterIdx = 1
			case "folders":
				filterIdx = 2
			}
			opts := []string{
				fmt.Sprintf("全部 (%d)", totalAll),
				fmt.Sprintf("文档 (%d)", len(deletedDocs)),
				fmt.Sprintf("文件夹 (%d)", len(deletedFolders)),
			}
			if renderQuietSegmented(c, pal, "settings-trash-filter", &filterIdx, opts) {
				switch filterIdx {
				case 1:
					st.trashFilter = "docs"
				case 2:
					st.trashFilter = "folders"
				default:
					st.trashFilter = "all"
				}
			}

			if totalAll > 0 && !st.confirmEmptyTrash {
				if renderQuietButton(c, pal, "settings-trash-empty-btn", "清空回收站", lucide.Trash2(), true, false) {
					st.confirmEmptyTrash = true
				}
			}
		})

	// Inline confirmation banner for "清空回收站"
	if st.confirmEmptyTrash && totalAll > 0 {
		ui.Row(c).Key("settings-trash-confirm").
			FillWidth().
			Padding(12, 16).
			Radius(theme.RadiusSettingsGroup).
			Background(pal.DangerSoft).
			Border(theme.BorderHairline, pal.Danger.Alpha(0.30)).
			Gap(12).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Children(func() {
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.TriangleAlert()).FontSize(15).TextColor(pal.Danger).Shrink(0)
					ui.Text(c, fmt.Sprintf("确认永久清空回收站中的全部 %d 项？此操作不可撤销。", totalAll)).
						FontSize(12.5).
						FontWeight(500).
						TextColor(pal.Text).
						Grow(1).
						Shrink(1)
				})
				ui.Row(c).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
					if renderQuietButton(c, pal, "settings-trash-confirm-cancel", "取消", nil, false, false) {
						st.confirmEmptyTrash = false
					}
					if renderQuietButton(c, pal, "settings-trash-confirm-ok", "确认清空", lucide.Trash2(), true, false) {
						st.confirmEmptyTrash = false
						a.emptyAllTrash(snap, deletedDocs)
					}
				})
			})
	}

	type trashEntry struct {
		key       string
		icon      *ui.SVG
		title     string
		subtitle  string
		onRestore func()
		onDelete  func()
	}

	var entries []trashEntry
	includeDocs := st.trashFilter == "all" || st.trashFilter == "docs"
	includeFolders := st.trashFilter == "all" || st.trashFilter == "folders"

	if includeDocs {
		for _, doc := range deletedDocs {
			item := doc
			var delAt int64
			if item.DeletedAt != nil {
				delAt = *item.DeletedAt
			}
			title := item.DisplayTitle()
			if item.Kind == state.DocKindWhiteboard {
				entries = append(entries, trashEntry{
					key:      "st-trash-wb-" + item.ID,
					icon:     lucide.PenTool(),
					title:    title,
					subtitle: fmt.Sprintf("白板 · %d 元素 · 删除于 %s", item.ElementCount, formatDateTime(delAt)),
					onRestore: func() {
						a.settingsRestoreWhiteboard(item.ID, title)
					},
					onDelete: func() {
						a.settingsPermDeleteWhiteboard(item.ID, title)
					},
				})
			} else {
				entries = append(entries, trashEntry{
					key:      "st-trash-note-" + item.ID,
					icon:     lucide.FileText(),
					title:    title,
					subtitle: "笔记 · 删除于 " + formatDateTime(delAt),
					onRestore: func() {
						a.settingsRestoreNote(item.ID, title)
					},
					onDelete: func() {
						a.settingsPermDeleteNote(item.ID, title)
					},
				})
			}
		}
	}

	if includeFolders {
		for _, f := range deletedFolders {
			item := f
			var delAt int64
			if item.DeletedAt != nil {
				delAt = *item.DeletedAt
			}
			name := item.Name
			entries = append(entries, trashEntry{
				key:      "st-trash-folder-" + item.ID,
				icon:     lucide.Folder(),
				title:    name,
				subtitle: "文件夹 · 删除于 " + formatDateTime(delAt),
				onRestore: func() {
					a.settingsRestoreFolder(item.ID, name)
				},
				onDelete: func() {
					a.settingsPermDeleteFolder(item.ID, name)
				},
			})
		}
	}

	if len(entries) == 0 {
		emptyTitle := "回收站为空"
		emptyDesc := "删除的笔记、独立白板与文件夹会暂存于此，随时可以还原。"
		if st.trashFilter == "docs" {
			emptyTitle = "没有已删除的文档"
		} else if st.trashFilter == "folders" {
			emptyTitle = "没有已删除的文件夹"
		}
		renderSettingsCard(c, pal, "settings-trash-empty-card", "", []func(){
			func() {
				ui.Column(c).Key("settings-trash-empty").
					FillWidth().
					Padding(40, 24).
					AlignItems(ui.Center).
					Gap(8).
					Children(func() {
						ui.Icon(c, lucide.Trash2()).FontSize(26).TextColor(pal.TextTertiary)
						ui.Text(c, emptyTitle).FontSize(14).FontWeight(500).TextColor(pal.Text)
						ui.Text(c, emptyDesc).FontSize(12).TextColor(pal.TextSecondary)
					})
			},
		})
		return
	}

	rowFns := make([]func(), 0, len(entries))
	for _, e := range entries {
		entry := e
		rowFns = append(rowFns, func() {
			ui.Row(c).Key(entry.key).
				FillWidth().
				MinHeight(56).
				Padding(11, 16).
				Gap(12).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Children(func() {
					ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(11).AlignItems(ui.Center).Children(func() {
						iconBg := ui.RGBA(15, 23, 42, 0.05)
						if pal.Dark {
							iconBg = ui.RGBA(255, 255, 255, 0.06)
						}
						ui.Row(c).
							Size(30, 30).
							Radius(8).
							Background(iconBg).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Shrink(0).
							Children(func() {
								ui.Icon(c, entry.icon).FontSize(14.5).TextColor(pal.TextSecondary)
							})
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, entry.title).FontSize(13.5).FontWeight(500).TextColor(pal.Text).SingleLine()
							ui.Text(c, entry.subtitle).FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
						})
					})
					ui.Row(c).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
						if renderQuietButton(c, pal, entry.key+"-restore", "还原", lucide.RotateCcw(), false, false) && entry.onRestore != nil {
							entry.onRestore()
						}
						if renderQuietButton(c, pal, entry.key+"-delete", "永久删除", lucide.Trash2(), true, false) && entry.onDelete != nil {
							entry.onDelete()
						}
					})
				})
		})
	}
	renderSettingsCard(c, pal, "settings-trash-list-card", "", rowFns)
}

func (a *App) settingsRestoreNote(id, title string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.RestoreNote(context.Background(), id); err != nil {
		a.pushQuietToast(QuietToastItem{Kind: QuietToastError, Message: "还原失败", Description: err.Error()})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushQuietToast(QuietToastItem{Kind: QuietToastSuccess, Message: "已还原", Description: title})
}

func (a *App) settingsPermDeleteNote(id, title string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteNote(context.Background(), id, true); err != nil {
		a.pushQuietToast(QuietToastItem{Kind: QuietToastError, Message: "永久删除失败", Description: err.Error()})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushQuietToast(QuietToastItem{Kind: QuietToastSuccess, Message: "删除成功", Description: title})
}

func (a *App) settingsRestoreWhiteboard(id, title string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.RestoreWhiteboard(context.Background(), id); err != nil {
		a.pushQuietToast(QuietToastItem{Kind: QuietToastError, Message: "还原失败", Description: err.Error()})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushQuietToast(QuietToastItem{Kind: QuietToastSuccess, Message: "已还原", Description: title})
}

func (a *App) settingsPermDeleteWhiteboard(id, title string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteWhiteboard(context.Background(), id, true); err != nil {
		a.pushQuietToast(QuietToastItem{Kind: QuietToastError, Message: "永久删除失败", Description: err.Error()})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushQuietToast(QuietToastItem{Kind: QuietToastSuccess, Message: "删除成功", Description: title})
}

func (a *App) settingsRestoreFolder(id, name string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.RestoreFolder(context.Background(), id); err != nil {
		a.pushQuietToast(QuietToastItem{Kind: QuietToastError, Message: "还原失败", Description: err.Error()})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushQuietToast(QuietToastItem{Kind: QuietToastSuccess, Message: "已还原", Description: name})
}

func (a *App) settingsPermDeleteFolder(id, name string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteFolder(context.Background(), id, true); err != nil {
		a.pushQuietToast(QuietToastItem{Kind: QuietToastError, Message: "永久删除失败", Description: err.Error()})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushQuietToast(QuietToastItem{Kind: QuietToastSuccess, Message: "删除成功", Description: name})
}

func (a *App) emptyAllTrash(snap state.WorkspaceSnapshot, deletedDocs []state.DocItem) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	ctx := context.Background()
	removed := 0
	var firstErr error
	for _, doc := range deletedDocs {
		if doc.Kind == state.DocKindWhiteboard {
			if _, err := ops.DeleteWhiteboard(ctx, doc.ID, true); err != nil && firstErr == nil {
				firstErr = err
			} else if err == nil {
				removed++
			}
		} else {
			if _, err := ops.DeleteNote(ctx, doc.ID, true); err != nil && firstErr == nil {
				firstErr = err
			} else if err == nil {
				removed++
			}
		}
	}
	for _, f := range snap.DeletedFolders {
		if _, err := ops.DeleteFolder(ctx, f.ID, true); err != nil && firstErr == nil {
			firstErr = err
		} else if err == nil {
			removed++
		}
	}
	_ = a.st.Refresh(ctx)
	if firstErr != nil && removed == 0 {
		a.pushQuietToast(QuietToastItem{Kind: QuietToastError, Message: "清空回收站失败", Description: firstErr.Error()})
		return
	}
	a.pushQuietToast(QuietToastItem{
		Kind:        QuietToastSuccess,
		Message:     "删除成功",
		Description: fmt.Sprintf("已永久清理 %d 项", removed),
	})
}

// --- Section 6: 关于 ---

func (a *App) renderSettingsAbout(c *ui.Context, pal theme.Palette) {
	renderSettingsPageHeader(c, pal, "关于", "本地优先的纯原生个人笔记、白板与 AI 知识库工作空间")

	ver := moteAppVersion()

	// Card 1: Product Identity
	renderSettingsCard(c, pal, "settings-card-about-hero", "", []func(){
		func() {
			ui.Row(c).Key("settings-about-hero").
				FillWidth().
				Padding(18, 18).
				Gap(14).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Children(func() {
					ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(14).AlignItems(ui.Center).Children(func() {
						// Quiet monogram tile
						tileBg := ui.Hex("#1f2329")
						tileFg := ui.Hex("#ffffff")
						if pal.Dark {
							tileBg = ui.Hex("#f0f0f2")
							tileFg = ui.Hex("#1c1c1c")
						}
						ui.Row(c).
							Size(44, 44).
							Radius(11).
							Background(tileBg).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Shrink(0).
							Children(func() {
								ui.Text(c, "M").FontSize(22).FontWeight(700).TextColor(tileFg).SingleLine()
							})
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Mote").FontSize(17).FontWeight(600).TextColor(pal.Text).SingleLine()
								renderQuietBadge(c, pal, "v"+strings.TrimPrefix(ver, "v"))
							})
							ui.Text(c, fmt.Sprintf("纯原生 Go GPU 桌面端 · %s (%s/%s)", runtime.Version(), runtime.GOOS, runtime.GOARCH)).
								FontSize(12).
								TextColor(pal.TextSecondary).
								SingleLine()
						})
					})
				})
		},
	})

	// Card 2: Architecture & Local-First Capabilities
	renderSettingsCard(c, pal, "settings-card-about-arch", "技术架构与离线能力", []func(){
		func() {
			renderSettingsRow(c, pal, "settings-about-gpu",
				"纯原生 Go GPU 渲染引擎",
				"基于 Go 与 MyGo GPU 直接绘制，零 WebView、零 Electron、零 CGO，启动轻快、内存极低",
				func() {
					renderQuietBadge(c, pal, "Zero WebView · Zero CGO")
				},
			)
		},
		func() {
			renderSettingsRow(c, pal, "settings-about-storage",
				"本地离线存储与资产去重",
				"全部笔记、白板、历史修订与附件保存在本地 SQLite WAL 与 CAS 资产库，100% 隐私可控",
				func() {
					renderQuietBadge(c, pal, "SQLite WAL + CAS")
				},
			)
		},
		func() {
			renderSettingsRow(c, pal, "settings-about-mcp",
				"离线 CLI 与 MCP 本地直连（16 工具）",
				"通过 mote CLI 或 MCP（16 个工具）读写笔记、检索双链、套用模板与操作白板，桌面端未运行时亦可直连",
				func() {
					renderQuietBadge(c, pal, "CLI · 16 MCP Tools")
				},
			)
		},
	})

	// Card 3: Onboarding Replay
	renderSettingsCard(c, pal, "settings-card-about-guide", "入门引导", []func(){
		func() {
			renderSettingsRow(c, pal, "settings-about-onboarding",
				"首次引导 (Onboarding)",
				"重新浏览 Mote 的欢迎引导与快速导入向导",
				func() {
					if renderQuietButton(c, pal, "settings-replay-onboarding", "重新查看首次引导 (Onboarding)", lucide.Sparkles(), false, false) {
						a.requestReplayOnboarding()
					}
				},
			)
		},
	})
}

func moteAppVersion() string {
	var ver string
	func() {
		defer func() { _ = recover() }()
		ver = strings.TrimSpace(mygo.App.Version())
	}()
	if ver == "" {
		return defaultMoteVersion
	}
	return ver
}

func copyTextSafely(text string) {
	defer func() { _ = recover() }()
	mygo.Clipboard.WriteText(text)
}

// --- Shared macOS / Quiet.md Settings Primitives ---

func renderSettingsPageHeader(c *ui.Context, pal theme.Palette, title, subtitle string) {
	ui.Column(c).Key("settings-hdr-"+title).FillWidth().Gap(4).Padding(0, 2, 4, 2).Children(func() {
		ui.Text(c, title).
			FontSize(22).
			FontWeight(600).
			TextColor(pal.Text).
			SingleLine()
		if strings.TrimSpace(subtitle) != "" {
			ui.Text(c, subtitle).
				FontSize(12.5).
				TextColor(pal.TextTertiary)
		}
	})
}

func renderSettingsCard(c *ui.Context, pal theme.Palette, key, caption string, rows []func()) {
	ui.Column(c).Key(key).FillWidth().Gap(6).Children(func() {
		if strings.TrimSpace(caption) != "" {
			ui.Text(c, caption).
				FontSize(12).
				FontWeight(500).
				TextColor(pal.TextSecondary).
				Padding(0, 4, 0, 4).
				SingleLine()
		}
		card := ui.Column(c).
			FillWidth().
			Radius(theme.RadiusSettingsGroup).
			Background(pal.BgCard).
			Border(theme.BorderHairline, pal.RingHairline)
		card.Children(func() {
			for i, rowFn := range rows {
				if i > 0 {
					ui.Box(c).FillWidth().PaddingX(16).Children(func() {
						ui.Box(c).FillWidth().Height(theme.BorderHairline).Background(pal.DividerHairline)
					})
				}
				if rowFn != nil {
					rowFn()
				}
			}
		})
	})
}

func renderSettingsRow(
	c *ui.Context,
	pal theme.Palette,
	key string,
	title string,
	subtitle string,
	right func(),
) {
	ui.Row(c).Key(key).
		FillWidth().
		MinHeight(56).
		Padding(12, 16).
		Gap(18).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, title).
					FontSize(13.5).
					FontWeight(500).
					TextColor(pal.Text).
					SingleLine()
				if strings.TrimSpace(subtitle) != "" {
					ui.Text(c, subtitle).
						FontSize(12).
						TextColor(pal.TextSecondary)
				}
			})
			if right != nil {
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(right)
			}
		})
}

var quietSwitchTransition = ui.ElementTransition{
	Duration: 180 * time.Millisecond,
	Ease:     motion.EaseOut,
	Colors:   true,
	Shadows:  true,
}

// renderQuietSwitch renders a macOS-style blue toggle switch using pal.Primary (#3b78e7 / #4e8ef7).
func renderQuietSwitch(c *ui.Context, pal theme.Palette, key, label string, on *bool) bool {
	prev := *on
	track := ui.SwitchBase(c.Key(key), on).
		Label(label).
		Size(38, 22).
		Padding(2).
		Radius(100).
		Cursor(ui.CursorPointer).
		Transition(quietSwitchTransition)

	hovered := track.Hovered() && !track.IsDisabled()
	pressed := track.Pressed()

	offBg := ui.RGBA(15, 23, 42, 0.14)
	offHover := ui.RGBA(15, 23, 42, 0.21)
	if pal.Dark {
		offBg = ui.RGBA(255, 255, 255, 0.16)
		offHover = ui.RGBA(255, 255, 255, 0.23)
	}

	bg := offBg
	switch {
	case *on && hovered:
		bg = pal.PrimaryHover
	case *on:
		bg = pal.Primary
	case hovered:
		bg = offHover
	}
	track.Background(bg)
	if *on {
		track.InsetShadow(0, 1, 2.5, 0, ui.RGBA(0, 0, 0, 0.16))
	} else {
		track.InsetShadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08))
	}

	const thumbH float32 = 18
	targetX, targetW := float32(0), thumbH
	if pressed {
		targetW = 22
	}
	if *on {
		targetX = 16
		if pressed {
			targetX = 12
		}
	}

	track.Children(func() {
		thumb := ui.Box(c).
			Height(thumbH).
			Radius(thumbH/2).
			Background(ui.Hex("#ffffff")).
			Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.20)).
			Shadow(0, 2, 5, 0, ui.RGBA(0, 0, 0, 0.10))
		thumb.Width(thumb.AnimateTo("w", targetW, motion.SwitchThumb))
		thumb.Translate(thumb.AnimateTo("x", targetX, motion.SwitchThumb), 0)
	})

	return *on != prev
}

// renderQuietSegmented renders a compact macOS segmented capsule with crisp contrast on pal.BgCard.
func renderQuietSegmented(c *ui.Context, pal theme.Palette, key string, selected *int, options []string) bool {
	prev := *selected
	parts := ui.SegmentedBase(c.Key(key), selected, len(options))

	trackBg := ui.RGBA(15, 23, 42, 0.065)
	trackBorder := ui.RGBA(15, 23, 42, 0.05)
	pillBg := ui.Hex("#ffffff")
	pillBorder := ui.RGBA(15, 23, 42, 0.06)
	if pal.Dark {
		trackBg = ui.Hex("#171719")
		trackBorder = ui.RGBA(255, 255, 255, 0.06)
		pillBg = ui.Hex("#3a3a40")
		pillBorder = ui.RGBA(255, 255, 255, 0.10)
	}

	parts.Track.
		Padding(2.5).
		Gap(2).
		Radius(9).
		Background(trackBg).
		Border(theme.BorderHairline, trackBorder).
		Children(func() {
			for i, opt := range options {
				active := i == *selected
				seg := parts.Segment(i).
					Height(25).
					PaddingX(11).
					Radius(7).
					FontSize(12).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer)
				if active {
					seg.FontWeight(500).TextColor(pal.Text).
						Background(pillBg).
						Border(theme.BorderHairline, pillBorder)
					if !pal.Dark {
						seg.Shadow(0, 1, 2, 0, ui.RGBA(15, 23, 42, 0.09))
					}
				} else {
					fg := pal.TextSecondary
					if seg.Hovered() {
						fg = pal.Text
					}
					seg.FontWeight(400).TextColor(fg)
				}
				seg.Children(func() {
					ui.Text(c, opt).SingleLine()
				})
			}
		})

	return *selected != prev
}

func renderQuietSelect(
	c *ui.Context,
	pal theme.Palette,
	key string,
	label string,
	selected *string,
	options []field.SelectOption,
	width float32,
) {
	triggerBg := ui.Hex("#ffffff")
	triggerBorder := ui.RGBA(15, 23, 42, 0.11)
	if pal.Dark {
		triggerBg = ui.Hex("#2e2e32")
		triggerBorder = ui.RGBA(255, 255, 255, 0.10)
	}
	tr := field.Select(c.Key(key), selected, field.SelectProps{
		Options: options,
		Size:    lobetheme.Small,
	}).Label(label).MinWidth(width).MinHeight(28).Padding(0, 10).Radius(theme.RadiusControl).
		Background(triggerBg).Border(theme.BorderHairline, triggerBorder)
	if !pal.Dark {
		tr.Shadow(0, 1, 1.5, 0, ui.RGBA(15, 23, 42, 0.04))
	}
}

func renderQuietButton(
	c *ui.Context,
	pal theme.Palette,
	key string,
	label string,
	icon *ui.SVG,
	danger bool,
	disabled bool,
) bool {
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Height(28).
		PaddingX(11).
		Radius(theme.RadiusControl).
		Row().
		Gap(6).
		AlignItems(ui.Center).
		Justify(ui.Center)

	if disabled {
		btn.Disabled(true).Cursor(ui.CursorNotAllowed).Opacity(0.55)
	} else {
		btn.Cursor(ui.CursorPointer)
	}

	hovered := btn.Hovered() && !disabled
	pressed := btn.Pressed() && !disabled

	var bg, borderCol, fg ui.Color
	if danger {
		fg = pal.Danger
		borderCol = pal.Danger.Alpha(0.28)
		switch {
		case pressed:
			bg = pal.Danger.Alpha(0.22)
		case hovered:
			bg = pal.Danger.Alpha(0.16)
		default:
			bg = pal.DangerSoft
		}
	} else if pal.Dark {
		fg = pal.Text
		borderCol = ui.RGBA(255, 255, 255, 0.10)
		switch {
		case pressed:
			bg = ui.Hex("#45454b")
		case hovered:
			bg = ui.Hex("#3b3b41")
		default:
			bg = ui.Hex("#303035")
		}
	} else {
		fg = pal.Text
		borderCol = ui.RGBA(15, 23, 42, 0.12)
		switch {
		case pressed:
			bg = ui.Hex("#e8eaee")
		case hovered:
			bg = ui.Hex("#f3f4f6")
		default:
			bg = ui.Hex("#ffffff")
		}
	}

	btn.Background(bg).Border(theme.BorderHairline, borderCol)
	if !pal.Dark && !danger {
		btn.Shadow(0, 1, 1.5, 0, ui.RGBA(15, 23, 42, 0.04))
	}

	btn.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(13).TextColor(fg)
		}
		ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(fg).SingleLine()
	})

	return !disabled && btn.Clicked()
}

func renderQuietBadge(c *ui.Context, pal theme.Palette, text string) {
	bg := ui.RGBA(15, 23, 42, 0.06)
	borderCol := ui.RGBA(15, 23, 42, 0.07)
	if pal.Dark {
		bg = ui.RGBA(255, 255, 255, 0.07)
		borderCol = ui.RGBA(255, 255, 255, 0.09)
	}
	ui.Row(c).
		Height(22).
		PaddingX(8).
		Radius(6).
		Background(bg).
		Border(theme.BorderHairline, borderCol).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Text(c, text).FontSize(11.5).FontWeight(500).TextColor(pal.TextSecondary).SingleLine()
		})
}
