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

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

const (
	settingsSidebarW    float32 = 220
	settingsContentMaxW float32 = 640
	settingsDragBarH    float32 = 28
	defaultMoteVersion          = "0.2.0-dev"

	settingsSecGeneral   = "general"
	settingsSecAppear    = "appearance"
	settingsSecShortcuts = "shortcuts"
	settingsSecLibrary   = "library"
	settingsSecTrash     = "trash"
	settingsSecAbout     = "about"
)

// settingsViewState stores pure-value per-App transient UI state for Settings
// without modifying App's struct layout in app.go. Zero ui.Element handles stored.
type settingsViewState struct {
	lastSection string

	// Open SelectField dropdown popover state (Panel 1: General)
	openDropdown string // "" | "language" | "quick_create"
	dropdownRect ui.Rect

	// Interactive global hotkey recorder state (Panel 3: Shortcuts)
	hotkeyRecording bool
	hotkeyFocusReq  bool
	hotkeyErr       string

	// Directory import hook & busy indicator (Panel 4: Library; guarded by settingsStateMu)
	openImportDirFn func() (string, error)
	importingDir    bool

	// Template creation modal buffer (Panel 4: Library)
	tplDialogOpen   bool
	tplFocusReq     bool
	tplNameDraft    string
	tplDescDraft    string
	tplContentDraft string

	// Empty Trash AlertDialog modal state (Panel 5: Trash)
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

// SetOpenImportDirFunc overrides the native directory picker used by
// Settings -> 文档库 -> 导入文件夹 (primarily for deterministic tests).
func (a *App) SetOpenImportDirFunc(fn func() (string, error)) {
	st := a.settingsUI()
	settingsStateMu.Lock()
	st.openImportDirFn = fn
	settingsStateMu.Unlock()
}

func normalizeSettingsSectionKey(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case settingsSecAppear:
		return settingsSecAppear
	case settingsSecShortcuts:
		return settingsSecShortcuts
	case settingsSecLibrary:
		return settingsSecLibrary
	case settingsSecTrash:
		return settingsSecTrash
	case settingsSecAbout:
		return settingsSecAbout
	default:
		return settingsSecGeneral
	}
}

func (a *App) currentDesktopSettings(snap state.WorkspaceSnapshot) config.DesktopSettings {
	if store := a.st.Settings(); store != nil {
		return store.Get()
	}
	return snap.DesktopSettings
}

// renderSettingsView renders Mote's 1:1 Quiet.md full-page macOS Settings split view
// built exclusively on internal/design, internal/theme, and internal/assets.
func (a *App) renderSettingsView(c *ui.Context) {
	prefs := a.st.Prefs()
	snap := a.st.Snapshot()
	st := a.settingsUI()

	sec := normalizeSettingsSectionKey(a.SettingsSection())
	if st.lastSection != sec {
		st.lastSection = sec
		st.openDropdown = ""
		st.hotkeyRecording = false
		st.hotkeyFocusReq = false
		st.hotkeyErr = ""
		st.confirmEmptyTrash = false
	}

	deletedDocs := state.BuildDeletedUnifiedDocs(snap)
	trashCount := len(deletedDocs) + len(snap.DeletedFolders)

	ui.Row(c).Key("quiet-settings-root").Fill().AlignItems(ui.Stretch).Children(func() {
		a.renderSettingsSidebar(c, st, sec, trashCount)

		// Right opaque full-bleed scrollable canvas casting ShadowPlane() leftward onto the sidebar
		pane := ui.Column(c).Key("settings-pane").
			Grow(1).
			Shrink(1).
			MinWidth(0).
			FillHeight().
			Background(design.ColorBackground())
		design.ApplyShadows(pane, design.ShadowPlane())

		pane.Children(func() {
			// Frameless draggable top strip matching macOS window chrome
			ui.Row(c).Key("settings-pane-drag").
				FillWidth().
				Height(settingsDragBarH).
				Shrink(0).
				DragWindow()

			sc := ui.Scroll(c).Key("settings-scroll-" + sec).
				Grow(1).
				Shrink(1).
				MinHeight(0).
				FillWidth()
			design.ApplyScrollbar(sc, 0)
			sc.Children(func() {
				// Top inset 16 + 28pt drag bar = 44pt visual top margin; px=40, bottom=44
				ui.Column(c).
					FillWidth().
					AlignItems(ui.Center).
					Padding(16, 40, 44, 40).
					Children(func() {
						ui.Column(c).
							FillWidth().
							MaxWidth(settingsContentMaxW).
							Gap(design.G.SectionGap).
							Children(func() {
								switch sec {
								case settingsSecAppear:
									a.renderSettingsAppearance(c, prefs)
								case settingsSecShortcuts:
									a.renderSettingsShortcuts(c, snap, st)
								case settingsSecLibrary:
									a.renderSettingsLibrary(c, snap, st)
								case settingsSecTrash:
									a.renderSettingsTrash(c, snap, deletedDocs, st)
								case settingsSecAbout:
									a.renderSettingsAbout(c)
								default:
									a.renderSettingsGeneral(c, snap, prefs, st)
								}
							})
					})
			})
		})
	})

	// Floating overlays scoped to Settings (Select popovers, Template modal, Empty Trash AlertDialog)
	a.renderSettingsDropdownPopover(c, prefs, st, sec)
	a.renderSettingsTemplateDialog(c, st)
	a.renderSettingsEmptyTrashDialog(c, snap, deletedDocs, st, trashCount)
}

// --- Left 220pt Sunken Frosted Sidebar ---

func (a *App) renderSettingsSidebar(c *ui.Context, st *settingsViewState, activeSec string, trashCount int) {
	sb := ui.Column(c).Key("settings-sidebar").
		Width(settingsSidebarW).
		Shrink(0).
		FillHeight()
	if !c.Vibrancy() || theme.OpaqueWindow() {
		sb.Background(theme.WindowBg())
	}

	sb.Children(func() {
		// Top header row (h=48, clear of macOS traffic lights): draggable gap + single back icon button
		ui.Row(c).Key("settings-sb-hdr").
			FillWidth().
			Height(HeaderH).
			Padding(0, SBX, 0, trafficLightsInset(c)).
			AlignItems(ui.Center).
			Shrink(0).
			Children(func() {
				ui.Box(c).Key("settings-sb-drag").Grow(1).FillHeight().DragWindow()

				design.GhostButton("settings-header-back").
					Icon("arrow-left").
					OnWash().
					Tooltip("返回工作区 (Esc)").
					OnClick(func() { a.CloseSettings() }).
					Render(c).
					Label("返回工作区")
			})

		// Section label "设置" (12pt, ColorMutedForeground(), px=20)
		ui.Text(c, "设置").
			Key("settings-sb-label").
			SingleLine().
			Padding(4, 20, 6, 20).
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			FontWeight(500).
			TextColor(design.ColorMutedForeground())

		// 6 Quiet.md 30pt navigation rows (Radius 9, 1pt gap, 18pt Lucide icons)
		type navSpec struct {
			key   string
			label string
			icon  string
			badge int
		}
		sections := []navSpec{
			{key: settingsSecGeneral, label: "通用", icon: "sliders-horizontal"},
			{key: settingsSecAppear, label: "外观", icon: "palette"},
			{key: settingsSecShortcuts, label: "快捷键", icon: "keyboard"},
			{key: settingsSecLibrary, label: "文档库", icon: "database"},
			{key: settingsSecTrash, label: "回收站", icon: "bin", badge: trashCount},
			{key: settingsSecAbout, label: "关于", icon: "info"},
		}

		ui.Column(c).Key("settings-sb-nav").
			FillWidth().
			Padding(0, SBX).
			Gap(SBRowGap).
			Shrink(0).
			Children(func() {
				for _, sec := range sections {
					s := sec
					active := activeSec == s.key
					row := ui.ButtonBase(c.Key("settings-nav-"+s.key)).
						Label(s.label).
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
						OnClick(func() {
							st.openDropdown = ""
							st.hotkeyRecording = false
							st.hotkeyErr = ""
							st.confirmEmptyTrash = false
							a.SetSettingsSection(s.key)
						})

					if active {
						row.Background(theme.SidebarSelected())
					} else if row.Hovered() {
						row.Background(theme.SidebarHover())
					}

					fg := theme.SidebarText()
					iconCol := theme.IconMuted()
					weight := 400
					if active {
						fg = theme.SidebarTextOn()
						iconCol = theme.IconColor()
						weight = 500
					} else if row.Hovered() {
						iconCol = theme.IconColor()
					}

					row.Children(func() {
						ui.Row(c).Size(20, 20).Center().Shrink(0).Children(func() {
							design.Icon(c, s.icon, SBRowIcon, iconCol)
						})
						ui.Text(c, s.label).
							SingleLine().
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(theme.UIFont()).
							FontWeight(weight).
							FixedLineHeight(20).
							TextColor(fg)
						if s.badge > 0 {
							design.NewBadge(fmt.Sprintf("%d", s.badge)).
								ID("settings-trash-badge").
								Render(c).
								Height(20)
						}
					})
				}
			})

		ui.Spacer(c)

		// Bottom-pinned "← 返回" row exiting Settings back to previous route
		ui.Box(c).Key("settings-sb-footer").
			FillWidth().
			Padding(6, SBX, 10, SBX).
			Shrink(0).
			Children(func() {
				back := ui.ButtonBase(c.Key("settings-back-btn")).
					Label("返回").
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
					OnClick(func() { a.CloseSettings() })

				hovered := back.Hovered()
				if hovered {
					back.Background(theme.SidebarHover())
				}

				fg := theme.SidebarText()
				iconCol := theme.IconMuted()
				if hovered {
					fg = theme.SidebarTextOn()
					iconCol = theme.IconColor()
				}

				back.Children(func() {
					ui.Row(c).Size(20, 20).Center().Shrink(0).Children(func() {
						design.Icon(c, "arrow-left", SBRowIcon, iconCol)
					})
					ui.Text(c, "返回").
						SingleLine().
						Grow(1).
						MinWidth(0).
						Font(theme.UIFamily()).
						FontSize(theme.UIFont()).
						FixedLineHeight(20).
						TextColor(fg)
				})
			})
	})
}

// --- Shared Quiet.md Settings Section & Card Helpers ---

func renderSettingsHeading(c *ui.Context, title string, actionFn func(c *ui.Context)) {
	ui.Row(c).Key("settings-heading-"+title).
		FillWidth().
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(16).
		Padding(0, 4).
		Children(func() {
			ui.Text(c, title).
				SingleLine().
				Grow(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(22).
				FontWeight(600).
				FixedLineHeight(28).
				TextColor(design.ColorForeground())
			if actionFn != nil {
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
					actionFn(c)
				})
			}
		})
}

func renderSettingsGroup(c *ui.Context, id, caption string, rows []func(c *ui.Context)) {
	ui.Column(c).Key(id + "-group").FillWidth().Gap(design.G.LabelGap).Children(func() {
		if strings.TrimSpace(caption) != "" {
			ui.Text(c, caption).
				SingleLine().
				Padding(0, 4).
				Font(theme.UIFamily()).
				FontSize(theme.UIFont()).
				FontWeight(600).
				FixedLineHeight(theme.UIFont() + 5).
				TextColor(theme.SidebarSection())
		}
		design.Card(c, id, func(c *ui.Context) {
			for i, rowFn := range rows {
				if i > 0 {
					design.Separator(c)
				}
				if rowFn != nil {
					rowFn(c)
				}
			}
		}).FillWidth()
	})
}

// --- Panel 1: 通用 (General) ---

func (a *App) renderSettingsGeneral(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	st *settingsViewState,
) {
	ds := a.currentDesktopSettings(snap)

	renderSettingsHeading(c, "通用", nil)

	// Card 1: 语言与启动
	langVal := state.NormalizeLanguage(prefs.Language)
	langLabel := "简体中文"
	if langVal == "en-US" {
		langLabel = "English"
	}

	startupIdx := 1 // 主页
	if state.NormalizeStartupOpen(prefs.StartupOpen) == state.StartupOpenLast {
		startupIdx = 0 // 上次文档
	}

	qcVal := state.NormalizeQuickCreateDefault(prefs.QuickCreateDefault)
	qcLabel := quickCreateLabel(qcVal)

	renderSettingsGroup(c, "settings-card-general-startup", "语言与启动", []func(c *ui.Context){
		func(c *ui.Context) {
			design.Item(c, "界面语言", "选择 Mote 界面显示语言", func(c *ui.Context) {
				var trigger ui.Element
				trigger = design.SelectValueField("settings-lang-select", langLabel).
					Width(148).
					Open(st.openDropdown == "language").
					OnClick(func() {
						if st.openDropdown == "language" {
							st.openDropdown = ""
						} else {
							st.openDropdown = "language"
							st.dropdownRect = trigger.Bounds()
						}
					}).
					Render(c, nil)
				trigger.Label("界面语言：" + langLabel)
				if st.openDropdown == "language" {
					if b := trigger.Bounds(); b.W > 0 {
						st.dropdownRect = b
					}
				}
			})
		},
		func(c *ui.Context) {
			design.Item(c, "启动时打开", "重新打开应用时默认进入上次阅读的文档或主页", func(c *ui.Context) {
				design.SegmentedOf(c, "settings-startup-seg", []string{"上次文档", "主页"}, startupIdx, func(idx int) {
					next := state.StartupOpenHome
					if idx == 0 {
						next = state.StartupOpenLast
					}
					_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
						p.StartupOpen = next
					})
				})
			})
		},
		func(c *ui.Context) {
			design.Item(c, "快捷新建默认类型", "按下 ⌘N 或点击快捷新建时默认创建的文档类型", func(c *ui.Context) {
				var trigger ui.Element
				trigger = design.SelectValueField("settings-quickcreate-select", qcLabel).
					Width(148).
					Open(st.openDropdown == "quick_create").
					OnClick(func() {
						if st.openDropdown == "quick_create" {
							st.openDropdown = ""
						} else {
							st.openDropdown = "quick_create"
							st.dropdownRect = trigger.Bounds()
						}
					}).
					Render(c, nil)
				trigger.Label("快捷新建默认类型：" + qcLabel)
				if st.openDropdown == "quick_create" {
					if b := trigger.Bounds(); b.W > 0 {
						st.dropdownRect = b
					}
				}
			})
		},
	})

	// Card 2: 编辑与桌面
	renderSettingsGroup(c, "settings-card-general-editing", "编辑与桌面", []func(c *ui.Context){
		func(c *ui.Context) {
			design.Item(c, "退格键回到标题", "在正文开头按退格键时回到标题行，关闭后光标留在正文", func(c *ui.Context) {
				design.Switch(c, "settings-backspace-title-sw", prefs.BackspaceToTitle,
					design.WithSwitchOnChange(func(on bool) {
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.BackspaceToTitle = on
						})
					}),
				).Label("切换退格键回到标题")
			})
		},
		func(c *ui.Context) {
			design.Item(c, "自动下载网络图片", "粘贴外链图片时自动本地化保存，关闭后保持完全离线", func(c *ui.Context) {
				design.Switch(c, "settings-auto-localize-sw", ds.AutoLocalizeImages,
					design.WithSwitchOnChange(func(on bool) {
						v := on
						_ = a.UpdateDesktopSettings(config.DesktopSettingsPatch{AutoLocalizeImages: &v})
					}),
				).Label("切换自动下载网络图片")
			})
		},
		func(c *ui.Context) {
			design.Item(c, "关闭窗口时隐藏到托盘", "点击窗口关闭按钮时隐藏到系统托盘，保持后台常驻", func(c *ui.Context) {
				design.Switch(c, "settings-hide-close-sw", ds.HideOnClose,
					design.WithSwitchOnChange(func(on bool) {
						v := on
						_ = a.UpdateDesktopSettings(config.DesktopSettingsPatch{HideOnClose: &v})
					}),
				).Label("切换关闭窗口时隐藏到托盘")
			})
		},
	})
}

func quickCreateLabel(kind string) string {
	switch state.NormalizeQuickCreateDefault(kind) {
	case state.QuickCreateNote:
		return "普通笔记"
	case state.QuickCreateWhiteboard:
		return "白板"
	default:
		return "记住上次"
	}
}

func (a *App) renderSettingsDropdownPopover(
	c *ui.Context,
	prefs state.UIPrefs,
	st *settingsViewState,
	sec string,
) {
	if sec != settingsSecGeneral || st.openDropdown == "" {
		return
	}

	type dropdownOpt struct {
		id    string
		value string
		label string
	}

	var (
		opts     []dropdownOpt
		curVal   string
		onSelect func(string)
	)
	switch st.openDropdown {
	case "language":
		curVal = state.NormalizeLanguage(prefs.Language)
		opts = []dropdownOpt{
			{id: "settings-lang-zh", value: "zh-CN", label: "简体中文"},
			{id: "settings-lang-en", value: "en-US", label: "English"},
		}
		onSelect = func(val string) {
			_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
				p.Language = val
			})
		}
	case "quick_create":
		curVal = state.NormalizeQuickCreateDefault(prefs.QuickCreateDefault)
		opts = []dropdownOpt{
			{id: "settings-qc-last", value: state.QuickCreateLast, label: "记住上次"},
			{id: "settings-qc-note", value: state.QuickCreateNote, label: "普通笔记"},
			{id: "settings-qc-wb", value: state.QuickCreateWhiteboard, label: "白板"},
		}
		onSelect = func(val string) {
			_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
				p.QuickCreateDefault = val
			})
		}
	default:
		st.openDropdown = ""
		return
	}

	estH := float32(len(opts))*design.MenuRowH + 2*design.MenuPad + 4
	left, top, fitH, _ := placePopover(c, st.dropdownRect, design.AlignEnd, design.MenuWSM, estH, 280)

	ui.Overlay(c, func() {
		pop := design.NewPopover("settings-select-popover-"+st.openDropdown).
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			OnClickOutside(func() { st.openDropdown = "" }).
			Render(c, func(c *ui.Context) {
				for _, opt := range opts {
					o := opt
					design.NewMenuItem(o.id).
						Label(o.label).
						Checked(curVal == o.value).
						OnClick(func() {
							st.openDropdown = ""
							onSelect(o.value)
						}).
						Render(c)
				}
			})
		pop.Absolute().Left(left).Top(top)
		if pop.OverlayShortcut(0, ui.KeyEscape) {
			st.openDropdown = ""
		}
	})
}

// --- Panel 2: 外观 (Appearance) ---

func (a *App) renderSettingsAppearance(c *ui.Context, prefs state.UIPrefs) {
	renderSettingsHeading(c, "外观", nil)

	// Card 1: 主题与窗口
	surfaceIdx := 0
	if state.NormalizeSurfaceMaterial(prefs.SurfaceMaterial) == state.SurfaceMaterialMinimal {
		surfaceIdx = 1
	}

	themeIdx := 0
	switch contracts.ParseThemeMode(string(prefs.ThemeMode)) {
	case contracts.ThemeLight:
		themeIdx = 1
	case contracts.ThemeDark:
		themeIdx = 2
	}

	renderSettingsGroup(c, "settings-card-appear-theme", "主题与窗口", []func(c *ui.Context){
		func(c *ui.Context) {
			design.Item(c, "表面材质", "在 Apple Glass 磨砂玻璃与 Crafted Minimal 极简纸面两套预设间实时切换", func(c *ui.Context) {
				design.SegmentedOf(c, "settings-surface-seg", []string{"Apple Glass", "Crafted Minimal"}, surfaceIdx, func(idx int) {
					next := state.SurfaceMaterialGlass
					if idx == 1 {
						next = state.SurfaceMaterialMinimal
					}
					theme.SetSurface(theme.NormalizeSurface(next))
					_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
						p.SurfaceMaterial = next
					})
				})
			})
		},
		func(c *ui.Context) {
			design.Item(c, "外观模式", "跟随系统外观，或固定使用静谧浅色 / 深色模式", func(c *ui.Context) {
				design.SegmentedOf(c, "settings-theme-seg", []string{"跟随系统", "浅色", "深色"}, themeIdx, func(idx int) {
					modes := []contracts.ThemeMode{contracts.ThemeSystem, contracts.ThemeLight, contracts.ThemeDark}
					if idx >= 0 && idx < len(modes) {
						mode := modes[idx]
						theme.SetDark(state.ResolveDark(c, mode))
						a.SetThemeMode(mode)
					}
				})
			})
		},
		func(c *ui.Context) {
			design.Item(c, "不透明窗口背景", "默认侧栏透出 macOS 磨砂玻璃，开启后整个窗口改为实色不透明", func(c *ui.Context) {
				design.Switch(c, "settings-opaque-sw", prefs.OpaqueWindow,
					design.WithSwitchOnChange(func(on bool) {
						theme.SetOpaqueWindow(on)
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.OpaqueWindow = on
						})
					}),
				).Label("切换不透明窗口背景")
			})
		},
	})

	// Card 2: 排版与画布
	fontIdx := 1
	switch state.NormalizeUIFontScale(prefs.UIFontScale) {
	case state.UIFontScaleSmall:
		fontIdx = 0
	case state.UIFontScaleLarge:
		fontIdx = 2
	}

	widthIdx := 0
	switch state.NormalizePageWidth(prefs.PageWidth) {
	case state.PageWidthWide:
		widthIdx = 1
	case state.PageWidthFull:
		widthIdx = 2
	}

	renderSettingsGroup(c, "settings-card-appear-typo", "排版与画布", []func(c *ui.Context){
		func(c *ui.Context) {
			design.Item(c, "界面字号", "调整侧栏、菜单与设置页面的文字大小", func(c *ui.Context) {
				design.SegmentedOf(c, "settings-uifont-seg", []string{"小", "标准", "大"}, fontIdx, func(idx int) {
					scales := []string{state.UIFontScaleSmall, state.UIFontScaleDefault, state.UIFontScaleLarge}
					if idx >= 0 && idx < len(scales) {
						sc := scales[idx]
						if sc == state.UIFontScaleDefault {
							theme.SetUIFontScale("")
						} else {
							theme.SetUIFontScale(sc)
						}
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.UIFontScale = sc
						})
					}
				})
			})
		},
		func(c *ui.Context) {
			design.Item(c, "正文页宽", "控制笔记正文的阅读栏宽，支持标准、宽屏与满宽", func(c *ui.Context) {
				design.SegmentedOf(c, "settings-pagewidth-seg", []string{"标准", "宽屏", "满宽"}, widthIdx, func(idx int) {
					widths := []string{state.PageWidthStandard, state.PageWidthWide, state.PageWidthFull}
					if idx >= 0 && idx < len(widths) {
						a.SetPageWidth(widths[idx])
					}
				})
			})
		},
	})
}

// --- Panel 3: 快捷键 (Shortcuts) ---

func (a *App) renderSettingsShortcuts(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	st *settingsViewState,
) {
	ds := a.currentDesktopSettings(snap)
	curAcc := strings.TrimSpace(ds.QuickNoteHotkey)
	if curAcc == "" {
		curAcc = config.DefaultQuickNoteHotkey
	}

	renderSettingsHeading(c, "快捷键", nil)

	// Card 1: 全局快捷键
	renderSettingsGroup(c, "settings-card-global-shortcuts", "全局快捷键", []func(c *ui.Context){
		func(c *ui.Context) {
			ui.Column(c).Key("settings-global-hotkey-wrap").FillWidth().Children(func() {
				design.Item(c, "随手记", "全局呼出随手记悬浮窗，点击快捷键框后按下新组合键即可录制（默认 ⌥ Space）", func(c *ui.Context) {
					recorder := design.NewField("settings-hotkey-recorder").
						Size(design.FieldSm).
						Width(148).
						Focused(st.hotkeyRecording).
						Invalid(st.hotkeyErr != "").
						OnClick(func() {
							st.hotkeyRecording = true
							st.hotkeyFocusReq = true
							st.hotkeyErr = ""
						}).
						Render(c, func(c *ui.Context) {
							ui.Row(c).Grow(1).Center().Children(func() {
								if st.hotkeyRecording {
									ui.Text(c, "按下新的组合键…").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorMutedForeground())
								} else {
									design.KbdGroup(c, acceleratorToKeyCaps(curAcc))
								}
							})
						})

					recorder.
						Label("随手记快捷键").
						Focusable().
						Cursor(ui.CursorPointer)

					if st.hotkeyRecording {
						if st.hotkeyFocusReq {
							recorder.Focus()
							st.hotkeyFocusReq = false
						}
						// Intercept Esc at focused-element level so Settings stays open when canceling recording
						if recorder.Shortcut(0, ui.KeyEscape) {
							st.hotkeyRecording = false
							st.hotkeyErr = ""
						}
						if recorder.FocusLeft() {
							st.hotkeyRecording = false
						}
						recorder.HandleInput(func(ev ui.InputEvent) bool {
							if ev.Kind != ui.InputKeyDown || ev.Repeat {
								return false
							}
							if ev.Key == ui.KeyEscape {
								st.hotkeyRecording = false
								st.hotkeyErr = ""
								return true
							}
							if ev.Key == ui.KeyUnknown {
								// Ignore standalone modifier key press while recording
								return true
							}
							if ev.Mods == 0 && (ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete) {
								st.hotkeyRecording = false
								st.hotkeyErr = ""
								a.resetQuickNoteHotkey(st)
								return true
							}
							acc, ok := keyEventToAccelerator(ev.Mods, ev.Key)
							if !ok {
								st.hotkeyErr = "请结合修饰键（⌘ / ⌥ / ⌃ / ⇧）或使用功能键 F1–F12"
								return true
							}
							if isReservedAppShortcut(ev.Mods, ev.Key) {
								st.hotkeyErr = fmt.Sprintf("快捷键 %s 与应用内快捷键冲突，请更换其他组合键", acc)
								return true
							}
							if err := a.UpdateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &acc}); err != nil {
								st.hotkeyErr = err.Error()
								return true
							}
							st.hotkeyRecording = false
							st.hotkeyErr = ""
							a.ToastSuccess("随手记快捷键已更新", acc)
							return true
						})
					}

					if st.hotkeyRecording {
						design.GhostButton("settings-hotkey-cancel").
							Size(design.ButtonSm).
							Label("取消").
							OnClick(func() {
								st.hotkeyRecording = false
								st.hotkeyErr = ""
							}).
							Render(c)
					} else {
						design.OutlineButton("settings-hotkey-reset").
							Size(design.ButtonSm).
							Icon("restore").
							Label("重置").
							Disabled(curAcc == config.DefaultQuickNoteHotkey).
							Tooltip("恢复默认快捷键 (⌥ Space)").
							OnClick(func() {
								a.resetQuickNoteHotkey(st)
							}).
							Render(c)
					}
				})

				if st.hotkeyErr != "" {
					ui.Row(c).Key("settings-hotkey-err").
						FillWidth().
						Padding(0, design.G.ItemPx, design.G.ItemPy, design.G.ItemPx).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							design.Icon(c, "circle-alert", 14, design.ColorDestructive())
							ui.Text(c, st.hotkeyErr).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorDestructive()).
								Grow(1).
								MinWidth(0)
						})
				}
			})
		},
	})

	// Card 2: 应用快捷键速查
	type shortcutEntry struct {
		title   string
		desc    string
		strokes [][]string
	}
	entries := []shortcutEntry{
		{title: "全局搜索", desc: "快速搜索笔记、白板、文件夹与标题", strokes: [][]string{{"⌘", "K"}}},
		{title: "新建文档", desc: "按默认新建类型快速创建笔记或白板", strokes: [][]string{{"⌘", "N"}}},
		{title: "切换侧边栏", desc: "收起或展开左侧文件树导航栏", strokes: [][]string{{"⌘", "\\"}}},
		{title: "打开设置", desc: "打开或关闭全页设置面板", strokes: [][]string{{"⌘", ","}}},
		{title: "立即保存", desc: "立即将当前文档与白板改动落盘", strokes: [][]string{{"⌘", "S"}}},
		{title: "文内查找", desc: "在当前文档中搜索并定位关键词", strokes: [][]string{{"⌘", "F"}}},
		{title: "切换浅色 / 深色", desc: "随时在浅色与深色外观之间切换", strokes: [][]string{{"⌃", "⌘", "D"}}},
		{title: "Notion 风格斜杠菜单", desc: "在文档正文输入斜杠快速插入内容块", strokes: [][]string{{"/"}}},
		{title: "插入双链", desc: "输入双左方括号引用或创建关联笔记", strokes: [][]string{{"[["}}},
	}

	rows := make([]func(c *ui.Context), 0, len(entries))
	for _, entry := range entries {
		e := entry
		rows = append(rows, func(c *ui.Context) {
			design.Item(c, e.title, e.desc, func(c *ui.Context) {
				design.KbdGroup(c, e.strokes)
			})
		})
	}
	renderSettingsGroup(c, "settings-card-app-shortcuts", "应用快捷键速查", rows)
}

func (a *App) resetQuickNoteHotkey(st *settingsViewState) {
	defAcc := config.DefaultQuickNoteHotkey
	if err := a.UpdateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &defAcc}); err != nil {
		st.hotkeyErr = err.Error()
		return
	}
	st.hotkeyErr = ""
	a.ToastSuccess("已恢复默认快捷键", defAcc)
}

func acceleratorToKeyCaps(acc string) [][]string {
	raw := strings.TrimSpace(acc)
	if raw == "" {
		raw = config.DefaultQuickNoteHotkey
	}
	parts := strings.Split(raw, "+")
	var (
		hasCtrl  bool
		hasAlt   bool
		hasShift bool
		hasCmd   bool
		keys     []string
	)
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			continue
		}
		switch strings.ToLower(tok) {
		case "ctrl", "control":
			hasCtrl = true
		case "alt", "option":
			hasAlt = true
		case "shift":
			hasShift = true
		case "cmd", "command", "super", "meta", "mod", "cmdorctrl", "commandorcontrol":
			hasCmd = true
		case "space":
			keys = append(keys, "Space")
		case "enter", "return":
			keys = append(keys, "↩")
		case "tab":
			keys = append(keys, "⇥")
		case "backspace":
			keys = append(keys, "⌫")
		case "delete":
			keys = append(keys, "⌦")
		case "escape", "esc":
			keys = append(keys, "Esc")
		case "up":
			keys = append(keys, "↑")
		case "down":
			keys = append(keys, "↓")
		case "left":
			keys = append(keys, "←")
		case "right":
			keys = append(keys, "→")
		default:
			if len(tok) == 1 {
				keys = append(keys, strings.ToUpper(tok))
			} else {
				keys = append(keys, tok)
			}
		}
	}

	mac := runtime.GOOS == "darwin"
	var chord []string
	if hasCtrl {
		if mac {
			chord = append(chord, "⌃")
		} else {
			chord = append(chord, "Ctrl")
		}
	}
	if hasAlt {
		if mac {
			chord = append(chord, "⌥")
		} else {
			chord = append(chord, "Alt")
		}
	}
	if hasShift {
		if mac {
			chord = append(chord, "⇧")
		} else {
			chord = append(chord, "Shift")
		}
	}
	if hasCmd {
		if mac {
			chord = append(chord, "⌘")
		} else {
			chord = append(chord, "Ctrl")
		}
	}
	chord = append(chord, keys...)
	if len(chord) == 0 {
		if mac {
			return [][]string{{"⌥", "Space"}}
		}
		return [][]string{{"Alt", "Space"}}
	}
	return [][]string{chord}
}

func keyEventToAccelerator(mods ui.Modifiers, key ui.Key) (string, bool) {
	keyName, ok := uiKeyToAcceleratorToken(key)
	if !ok {
		return "", false
	}
	isFnKey := key >= ui.KeyF1 && key <= ui.KeyF12
	if mods == 0 && !isFnKey {
		return "", false
	}
	var parts []string
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&ui.Super != 0 {
		parts = append(parts, "Cmd")
	}
	parts = append(parts, keyName)
	return strings.Join(parts, "+"), true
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

func isReservedAppShortcut(mods ui.Modifiers, key ui.Key) bool {
	if mods == ui.Cmd {
		switch key {
		case ui.KeyK, ui.KeyJ, ui.KeyN, ui.KeyComma, ui.KeyBackslash, ui.KeyPeriod, ui.KeyS, ui.KeyF, ui.KeySlash, ui.KeyBracketLeft, ui.KeyBracketRight:
			return true
		}
	}
	if mods == (ui.Ctrl|ui.Cmd) && key == ui.KeyD {
		return true
	}
	return false
}

// --- Panel 4: 文档库 (Library) ---

func (a *App) renderSettingsLibrary(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	st *settingsViewState,
) {
	renderSettingsHeading(c, "文档库", nil)

	dataDir := strings.TrimSpace(a.st.DataDir())
	if dataDir == "" {
		dataDir = "~/.mote"
	}

	settingsStateMu.Lock()
	importingDir := st.importingDir
	settingsStateMu.Unlock()

	// Card 1: 本地数据与 CLI/MCP
	renderSettingsGroup(c, "settings-card-lib-local", "本地数据与 CLI/MCP", []func(c *ui.Context){
		func(c *ui.Context) {
			design.Item(c, "数据目录", dataDir, func(c *ui.Context) {
				design.OutlineButton("settings-copy-datadir").
					Size(design.ButtonSm).
					Icon("copy").
					Label("复制路径").
					OnClick(func() {
						c.WriteClipboard(dataDir)
						a.ToastSuccess("已复制数据目录", dataDir)
					}).
					Render(c)
			})
		},
		func(c *ui.Context) {
			design.Item(c, "离线直连说明", "SQLite WAL 本地单库，无需打开应用也可通过 mote CLI 与 MCP 读写", func(c *ui.Context) {
				design.NewBadge("SQLite WAL · CLI · MCP").Render(c)
			})
		},
	})

	// Card 2: 导入与备份
	renderSettingsGroup(c, "settings-card-lib-io", "导入与备份", []func(c *ui.Context){
		func(c *ui.Context) {
			dirBtnLabel := "导入文件夹"
			if importingDir {
				dirBtnLabel = "导入中…"
			}
			design.Item(c, "导入 Markdown 文件或文件夹", "自动解析 YAML Frontmatter、多级目录、本地图片与 [[双链]]", func(c *ui.Context) {
				design.OutlineButton("settings-import-files").
					Size(design.ButtonSm).
					Icon("upload").
					Label("导入文件").
					Disabled(importingDir).
					OnClick(func() {
						a.TriggerImport()
					}).
					Render(c)
				design.OutlineButton("settings-import-dir").
					Size(design.ButtonSm).
					Icon("folder-open").
					Label(dirBtnLabel).
					Disabled(importingDir).
					OnClick(func() {
						a.triggerSettingsImportDir()
					}).
					Render(c)
			})
		},
		func(c *ui.Context) {
			design.Item(c, "导出全库为 ZIP 备份", "打包全部笔记 Markdown、YAML Frontmatter、CAS 附件与白板数据", func(c *ui.Context) {
				design.OutlineButton("settings-export-zip").
					Size(design.ButtonSm).
					Icon("download").
					Label("导出 ZIP").
					OnClick(func() {
						a.ExportWorkspaceZip()
					}).
					Render(c)
			})
		},
	})

	// Card 3: 内容模板
	var activeTemplates []model.Template
	for _, tpl := range snap.Templates {
		if tpl.DeletedAt == nil {
			activeTemplates = append(activeTemplates, tpl)
		}
	}

	tplRows := make([]func(c *ui.Context), 0, len(activeTemplates)+2)
	tplRows = append(tplRows, func(c *ui.Context) {
		summary := fmt.Sprintf("当前共有 %d 个内容模板，可在斜杠菜单或新建文档时复用", len(activeTemplates))
		design.Item(c, "管理模板", summary, func(c *ui.Context) {
			design.OutlineButton("settings-tpl-create-btn").
				Size(design.ButtonSm).
				Icon("plus").
				Label("新建模板").
				OnClick(func() {
					st.tplNameDraft = ""
					st.tplDescDraft = ""
					st.tplContentDraft = ""
					st.tplFocusReq = true
					st.tplDialogOpen = true
				}).
				Render(c)
		})
	})

	if len(activeTemplates) == 0 {
		tplRows = append(tplRows, func(c *ui.Context) {
			ui.Row(c).Key("settings-tpl-empty").
				FillWidth().
				Padding(design.G.ItemPy, design.G.ItemPx).
				AlignItems(ui.Center).
				Children(func() {
					design.MutedLabel(c, "暂无内容模板，点击右上角「新建模板」创建可复用的文档结构。")
				})
		})
	} else {
		for _, tpl := range activeTemplates {
			t := tpl
			desc := strings.TrimSpace(t.Description)
			if desc == "" {
				desc = "可复用内容模板 · 支持 {{date}} / {{time}} 变量展开"
			}
			tplRows = append(tplRows, func(c *ui.Context) {
				design.Item(c, t.Name, desc, func(c *ui.Context) {
					design.OutlineButton("settings-tpl-use-" + t.ID).
						Size(design.ButtonSm).
						Label("使用").
						OnClick(func() {
							a.instantiateSettingsTemplate(t.ID)
						}).
						Render(c).
						Label("使用模板：" + t.Name)
					design.GhostButton("settings-tpl-del-" + t.ID).
						Size(design.ButtonSm).
						Icon("bin").
						Label("删除").
						Tooltip("删除模板").
						OnClick(func() {
							a.deleteSettingsTemplate(t.ID, t.Name)
						}).
						Render(c).
						Label("删除模板：" + t.Name)
				})
			})
		}
	}

	renderSettingsGroup(c, "settings-card-lib-templates", "内容模板", tplRows)
}

func (a *App) renderSettingsTemplateDialog(c *ui.Context, st *settingsViewState) {
	if !st.tplDialogOpen {
		return
	}
	closeDlg := func() {
		st.tplDialogOpen = false
		st.tplNameDraft = ""
		st.tplDescDraft = ""
		st.tplContentDraft = ""
	}
	submit := func() {
		name := strings.TrimSpace(st.tplNameDraft)
		if name == "" {
			return
		}
		desc := strings.TrimSpace(st.tplDescDraft)
		content := st.tplContentDraft
		closeDlg()
		a.createSettingsTemplate(name, desc, content)
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "settings-tpl-scrim", closeDlg, func(c *ui.Context) {
			design.NewDialog("settings-tpl-dialog").
				Width(460).
				Title("新建内容模板").
				Description("创建可复用的 Markdown 模板，支持 {{date}}、{{time}} 与 {{weekday}} 变量。").
				Closable(closeDlg).
				OnEscape(closeDlg).
				OnEnter(submit).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("settings-tpl-cancel").
							Size(design.ButtonSm).
							Label("取消").
							OnClick(closeDlg).
							Render(c)
						design.PrimaryButton("settings-tpl-submit").
							Size(design.ButtonSm).
							Label("创建模板").
							Disabled(strings.TrimSpace(st.tplNameDraft) == "").
							OnClick(submit).
							Render(c)
					})
				}).
				Render(c, func(c *ui.Context) {
					ui.Column(c).FillWidth().Gap(14).Children(func() {
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.Label(c, "模板名称")
							nameField := design.TextField(c, "settings-tpl-name", &st.tplNameDraft, "例如：周报、会议纪要…",
								design.WithFieldSize(design.FieldSm),
								design.WithOnSubmit(func(string) { submit() }),
							)
							if st.tplFocusReq {
								nameField.Focus()
								st.tplFocusReq = false
							}
						})
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.Label(c, "简介（可选）")
							design.TextField(c, "settings-tpl-desc", &st.tplDescDraft, "简短说明适用场景",
								design.WithFieldSize(design.FieldSm),
							)
						})
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.Label(c, "模板正文（Markdown）")
							design.TextAreaField(c, "settings-tpl-content", &st.tplContentDraft, "## {{date}} 会议纪要\n\n- 议题：\n- 结论：",
								design.WithFieldMinHeight(110),
							)
						})
					})
				})
		})
	})
}

func (a *App) createSettingsTemplate(name, description, content string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	created, err := ops.CreateTemplate(context.Background(), noteops.CreateTemplateInput{
		Name:        name,
		Description: description,
		Content:     content,
		Scope:       "note",
	})
	if err != nil {
		a.ToastError("创建模板失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("已创建模板", created.Name)
}

func (a *App) deleteSettingsTemplate(id, name string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(id) == "" {
		return
	}
	if _, err := ops.DeleteTemplate(context.Background(), id, false); err != nil {
		a.ToastError("删除模板失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("已删除模板", name)
}

func (a *App) instantiateSettingsTemplate(id string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(id) == "" {
		return
	}
	created, err := ops.InstantiateTemplate(context.Background(), id, noteops.InstantiateTemplateInput{
		Target: "note",
	})
	if err != nil {
		a.ToastError("应用模板失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.CloseSettings()
	a.OpenNote(created.ID)
	a.ToastSuccess("已从模板创建笔记", noteDisplayTitle(created.Title, created.Excerpt))
}

func (a *App) triggerSettingsImportDir() {
	st := a.settingsUI()
	settingsStateMu.Lock()
	custom := st.openImportDirFn
	settingsStateMu.Unlock()

	if custom != nil {
		dir, err := custom()
		if err != nil {
			a.ToastError("选择目录失败", err.Error())
			return
		}
		if strings.TrimSpace(dir) != "" {
			a.importSettingsDirectory(dir)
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
				Title:     "选择要导入的 Markdown 文件夹",
				Directory: true,
				Multiple:  false,
			})
		}()
		if panicHit || err != nil {
			a.ToastError("无法打开系统目录选择器", "请尝试使用「导入文件」选择 .md 或 .zip 文件")
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		a.importSettingsDirectory(paths[0])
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

func (a *App) importSettingsDirectory(dirPath string) {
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
			a.ToastError("扫描文件夹失败", walkErr.Error())
			return
		}
		if err := zw.Close(); err != nil {
			a.ToastError("打包目录失败", err.Error())
			return
		}
		if mdCount == 0 {
			a.ToastInfo("未找到可导入的 Markdown 文件", filepath.Base(cleaned))
			return
		}

		res, err := ops.ImportZipBytes(context.Background(), a.st.BlobService(), buf.Bytes(), "")
		if err != nil {
			a.ToastError("导入文件夹失败", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
		if res != nil {
			a.ToastSuccess("导入完成", fmt.Sprintf("新增 %d 篇笔记、%d 个文件夹、%d 张图片，解析 %d 条双链",
				res.NotesCreated, res.FoldersCreated, res.BlobsCreated, res.LinksResolved))
		}
	}()
}

// --- Panel 5: 回收站 (Trash) ---

func (a *App) renderSettingsTrash(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	deletedDocs []state.DocItem,
	st *settingsViewState,
) {
	deletedFolders := snap.DeletedFolders
	totalTrash := len(deletedDocs) + len(deletedFolders)

	var headerAction func(c *ui.Context)
	if totalTrash > 0 {
		headerAction = func(c *ui.Context) {
			design.DestructiveButton("settings-trash-empty-btn").
				Size(design.ButtonSm).
				Icon("bin").
				Label("清空回收站").
				OnClick(func() {
					st.confirmEmptyTrash = true
				}).
				Render(c)
		}
	}
	renderSettingsHeading(c, "回收站", headerAction)

	if totalTrash == 0 {
		design.Card(c, "settings-trash-empty-card", func(c *ui.Context) {
			ui.Column(c).Key("settings-trash-empty").
				FillWidth().
				Padding(44, 24).
				AlignItems(ui.Center).
				Gap(8).
				Children(func() {
					design.Icon(c, "bin", 28, design.ColorMutedForeground())
					ui.Text(c, "回收站为空").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextSM).
						FontWeight(500).
						TextColor(design.ColorForeground())
					design.MutedLabel(c, "删除的笔记、白板和文件夹会暂存于此，可随时恢复或永久清理。")
				})
		}).FillWidth()
		return
	}

	type trashRow struct {
		key       string
		icon      string
		title     string
		subtitle  string
		onRestore func()
		onDelete  func()
	}

	entries := make([]trashRow, 0, totalTrash)
	for _, doc := range deletedDocs {
		item := doc
		var delAt int64
		if item.DeletedAt != nil {
			delAt = *item.DeletedAt
		}
		title := item.DisplayTitle()
		if item.Kind == state.DocKindWhiteboard {
			entries = append(entries, trashRow{
				key:      "settings-trash-wb-" + item.ID,
				icon:     "board",
				title:    title,
				subtitle: fmt.Sprintf("白板 · %d 元素 · 删除于 %s", item.ElementCount, formatDateTime(delAt)),
				onRestore: func() {
					a.RestoreWhiteboard(item.ID)
				},
				onDelete: func() {
					a.settingsPermanentDeleteWhiteboard(item.ID, title)
				},
			})
		} else {
			entries = append(entries, trashRow{
				key:      "settings-trash-note-" + item.ID,
				icon:     "doc",
				title:    title,
				subtitle: "笔记 · 删除于 " + formatDateTime(delAt),
				onRestore: func() {
					a.RestoreNote(item.ID)
				},
				onDelete: func() {
					a.settingsPermanentDeleteNote(item.ID, title)
				},
			})
		}
	}

	for _, f := range deletedFolders {
		item := f
		var delAt int64
		if item.DeletedAt != nil {
			delAt = *item.DeletedAt
		}
		name := item.Name
		entries = append(entries, trashRow{
			key:      "settings-trash-folder-" + item.ID,
			icon:     "folder",
			title:    name,
			subtitle: "文件夹 · 删除于 " + formatDateTime(delAt),
			onRestore: func() {
				a.RestoreFolder(item.ID)
			},
			onDelete: func() {
				a.settingsPermanentDeleteFolder(item.ID, name)
			},
		})
	}

	rows := make([]func(c *ui.Context), 0, len(entries))
	for _, entry := range entries {
		e := entry
		rows = append(rows, func(c *ui.Context) {
			ui.Row(c).Key(e.key).
				FillWidth().
				AlignItems(ui.Center).
				Padding(0, 0, 0, design.G.ItemPx).
				Children(func() {
					design.Icon(c, e.icon, 18, design.ColorMutedForeground())
					design.Item(c, e.title, e.subtitle, func(c *ui.Context) {
						design.OutlineButton(e.key + "-restore").
							Size(design.ButtonSm).
							Icon("restore").
							Label("恢复").
							OnClick(e.onRestore).
							Render(c).
							Label("恢复：" + e.title)
						design.DestructiveButton(e.key + "-delete").
							Size(design.ButtonSm).
							Icon("bin").
							Label("永久删除").
							OnClick(e.onDelete).
							Render(c).
							Label("永久删除：" + e.title)
					}).Grow(1).MinWidth(0)
				})
		})
	}

	renderSettingsGroup(c, "settings-trash-list-card", fmt.Sprintf("已删除内容（%d）", totalTrash), rows)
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
		a.emptyAllSettingsTrash(snap, deletedDocs)
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "settings-trash-scrim", closeDlg, func(c *ui.Context) {
			design.NewAlertDialog("settings-trash-confirm-dialog").
				Title("确认清空回收站？").
				Description(fmt.Sprintf("此操作将永久删除回收站中的全部 %d 项内容，且无法恢复。", totalTrash)).
				OnEscape(closeDlg).
				OnEnter(confirm).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("settings-trash-cancel").
							Size(design.ButtonSm).
							Label("取消").
							OnClick(closeDlg).
							Render(c)
						design.DestructiveButton("settings-trash-confirm").
							Size(design.ButtonSm).
							Label("确认清空").
							OnClick(confirm).
							Render(c)
					})
				}).
				Render(c, nil)
		})
	})
}

func (a *App) settingsPermanentDeleteNote(id, title string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteNote(context.Background(), id, true); err != nil {
		a.ToastError("永久删除失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("已永久删除", title)
}

func (a *App) settingsPermanentDeleteWhiteboard(id, title string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteWhiteboard(context.Background(), id, true); err != nil {
		a.ToastError("永久删除失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("已永久删除", title)
}

func (a *App) settingsPermanentDeleteFolder(id, name string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteFolder(context.Background(), id, true); err != nil {
		a.ToastError("永久删除失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("已永久删除", name)
}

func (a *App) emptyAllSettingsTrash(snap state.WorkspaceSnapshot, deletedDocs []state.DocItem) {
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
		a.ToastError("清空回收站失败", firstErr.Error())
		return
	}
	a.ToastSuccess("已清空回收站", fmt.Sprintf("已永久清理 %d 项", removed))
}

// --- Panel 6: 关于 (About) ---

func (a *App) renderSettingsAbout(c *ui.Context) {
	renderSettingsHeading(c, "关于", nil)

	ver := "v" + strings.TrimPrefix(moteAppVersion(), "v")

	// Card 1: Mote identity + architecture summary
	renderSettingsGroup(c, "settings-card-about-identity", "", []func(c *ui.Context){
		func(c *ui.Context) {
			ui.Row(c).Key("settings-about-hero").
				FillWidth().
				Padding(18, design.G.ItemPx).
				Gap(14).
				AlignItems(ui.Center).
				Children(func() {
					ui.Row(c).
						Size(44, 44).
						Radius(design.R).
						Background(design.ColorPrimary()).
						Center().
						Shrink(0).
						Children(func() {
							ui.Text(c, "M").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(22).
								FontWeight(700).
								TextColor(design.ColorPrimaryForeground())
						})
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "Mote").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(18).
								FontWeight(600).
								TextColor(design.ColorForeground())
							design.NewBadge(ver).Render(c)
						})
						ui.Text(c, fmt.Sprintf("本地优先的个人笔记、白板与 AI 知识库 · %s (%s/%s)",
							runtime.Version(), runtime.GOOS, runtime.GOARCH)).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorMutedForeground())
					})
				})
		},
		func(c *ui.Context) {
			design.Item(c, "纯 Go Metal GPU 渲染", "基于纯原生 Go 与 Metal GPU 直接绘制，Zero-WebView、零 Electron、启动轻快", func(c *ui.Context) {
				design.NewBadge("Metal GPU · Zero-WebView").Render(c)
			})
		},
		func(c *ui.Context) {
			design.Item(c, "SQLite WAL 本地单库", "全部笔记、白板、修订历史与 CAS 附件保存在本地，无需账号与云端依赖", func(c *ui.Context) {
				design.NewBadge("SQLite WAL").Render(c)
			})
		},
		func(c *ui.Context) {
			design.Item(c, "CLI & MCP 离线直连", "支持通过 mote CLI 与 MCP 协议直接读写文档库与白板，应用关闭时同样可用", func(c *ui.Context) {
				design.NewBadge("CLI & MCP").Render(c)
			})
		},
	})

	// Card 2: 入门引导
	renderSettingsGroup(c, "settings-card-about-onboarding", "入门引导", []func(c *ui.Context){
		func(c *ui.Context) {
			design.Item(c, "首次引导", "重新浏览 Mote 欢迎引导与快速开始流程", func(c *ui.Context) {
				design.OutlineButton("settings-replay-onboarding").
					Size(design.ButtonSm).
					Icon("sparkles").
					Label("重新查看首次引导").
					OnClick(func() {
						a.ReplayOnboarding()
					}).
					Render(c)
			})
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
