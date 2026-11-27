package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

// renderSettingsView is the clean extension hook for Wave 3B (`p2-settings-dev`).
// It renders a functional Quiet.md full-page macOS Settings placeholder built strictly on
// internal/design + internal/theme so RouteSettings and Esc-return work seamlessly.
func (a *App) renderSettingsView(c *ui.Context) {
	prefs := a.st.Prefs()

	ui.Row(c).Key("quiet-settings-root").Fill().AlignItems(ui.Stretch).Children(func() {
		// Left frosted Settings sidebar
		sb := ui.Column(c).Key("settings-sidebar").
			Width(220).
			Shrink(0).
			FillHeight()
		if !c.Vibrancy() || theme.OpaqueWindow() {
			sb.Background(theme.WindowBg())
		}
		sb.Children(func() {
			ui.Row(c).Key("settings-sb-hdr").
				FillWidth().
				Height(HeaderH).
				Padding(0, SBX, 0, trafficLightsInset(c)).
				AlignItems(ui.Center).
				DragWindow().
				Children(func() {
					ui.Spacer(c)
					design.GhostButton("settings-back-btn").
						Icon("settings-back").
						Label("返回").
						OnWash().
						Tooltip("返回工作区 (Esc)").
						OnClick(func() { a.CloseSettings() }).
						Render(c)
				})

			ui.Column(c).FillWidth().Padding(8, SBX).Gap(SBRowGap).Children(func() {
				sections := []struct {
					key   string
					label string
					icon  string
				}{
					{"general", "通用", "settings"},
					{"appearance", "外观", "palette"},
					{"shortcuts", "快捷键", "keyboard"},
					{"library", "文档库", "folder"},
					{"trash", "回收站", "bin"},
					{"about", "关于", "info"},
				}
				cur := a.SettingsSection()
				for _, sec := range sections {
					s := sec
					active := cur == s.key
					row := ui.ButtonBase(c.Key("settings-nav-"+s.key)).
						Label(s.label).
						FillWidth().
						Height(SBRowH).
						Padding(0, 8).
						Radius(SBRowR).
						Row().
						Gap(8).
						Justify(ui.Start).
						AlignItems(ui.Center).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() { a.SetSettingsSection(s.key) })
					if active {
						row.Background(theme.SidebarSelected())
					} else if row.Hovered() {
						row.Background(theme.SidebarHover())
					}
					row.Children(func() {
						design.Icon(c, s.icon, 16, theme.IconColor())
						ui.Text(c, s.label).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(theme.UIFont()).
							TextColor(theme.SidebarText())
					})
				}
			})
		})

		// Right opaque Settings plane
		pane := ui.Column(c).Key("settings-pane").
			Grow(1).
			Shrink(1).
			MinWidth(0).
			FillHeight().
			Background(design.ColorBackground())
		design.ApplyShadows(pane, design.ShadowPlane())

		pane.Children(func() {
			sc := ui.Scroll(c).Key("settings-scroll").Fill()
			design.ApplyScrollbar(sc, 0)
			sc.Children(func() {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(48, 32, 64, 32).Children(func() {
					ui.Column(c).FillWidth().MaxWidth(640).Gap(20).Children(func() {
						ui.Text(c, "设置").
							Font(theme.UIFamily()).
							FontSize(22).
							FontWeight(600).
							TextColor(design.ColorForeground())

						design.Card(c, "settings-appearance-card", func(c *ui.Context) {
							themeIdx := 0
							switch prefs.ThemeMode {
							case contracts.ThemeLight:
								themeIdx = 1
							case contracts.ThemeDark:
								themeIdx = 2
							}
							design.Item(c, "外观模式", "跟随系统或手动选择浅色 / 深色主题", func(c *ui.Context) {
								design.SegmentedOf(c, "settings-theme-seg", []string{"跟随系统", "浅色", "深色"}, themeIdx, func(idx int) {
									modes := []contracts.ThemeMode{contracts.ThemeSystem, contracts.ThemeLight, contracts.ThemeDark}
									if idx >= 0 && idx < len(modes) {
										a.SetThemeMode(modes[idx])
									}
								})
							})
							design.Separator(c)
							design.Item(c, "不透明窗口", "关闭侧栏半透明磨砂背景", func(c *ui.Context) {
								design.Switch(c, "settings-opaque-sw", prefs.OpaqueWindow, design.WithSwitchOnChange(func(on bool) {
									_ = a.st.UpdatePrefs(func(p *state.UIPrefs) { p.OpaqueWindow = on })
								}))
							})
							design.Separator(c)
							design.Item(c, "首次引导", "重新查看欢迎引导流程", func(c *ui.Context) {
								design.OutlineButton("settings-replay-onboarding").
									Size(design.ButtonSm).
									Label("重新查看").
									OnClick(func() { a.ReplayOnboarding() }).
									Render(c)
							})
						}).FillWidth()
					})
				})
			})
		})
	})
}
