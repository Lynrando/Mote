// Package gallery is a 1:1 pure-MyGo port of Quiet.md's interactive component
// gallery (src/gallery/): every component in internal/design and internal/theme
// rendered live with interactive controls ("可操作") and still state matrices
// ("状态对照"), plus real-time Light / Dark / Light+Dark side-by-side comparison.
package gallery

import (
	"fmt"
	"runtime"
	"time"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// LookMode controls whether the gallery renders in light, dark, or side-by-side
// light+dark comparison mode.
type LookMode uint8

const (
	LookLight LookMode = iota
	LookDark
	LookPair
)

const (
	headerHeight  float32 = 52
	sidebarWidth  float32 = 200
	noticeLife            = 1800 * time.Millisecond
)

type pageDef struct {
	name   string
	note   string
	render func(g *Gallery, c *ui.Context, scope string, mirror bool)
}

var pages = []pageDef{
	{
		name:   "按钮",
		note:   "Button：六种变体、五种尺寸、图标按钮、在用态、深色弹层提档、不可用态",
		render: pageButtons,
	},
	{
		name:   "输入",
		note:   "Field、Select、Textarea、Label",
		render: pageFields,
	},
	{
		name:   "选择控件",
		note:   "Checkbox、Radio、Switch、Segmented、Swatch、Slider",
		render: pageControls,
	},
	{
		name:   "标签",
		note:   "Badge、Kbd、KbdGroup",
		render: pageBadges,
	},
	{
		name:   "菜单",
		note:   "Popover、MenuItem、MenuLabel、MenuSeparator",
		render: pageMenus,
	},
	{
		name:   "对话框",
		note:   "Dialog、AlertDialog、Scrim",
		render: pageDialogs,
	},
	{
		name:   "卡片",
		note:   "Card、Item、Separator、ScrollArea",
		render: pageCards,
	},
	{
		name:   "提示",
		note:   "Toast、Toaster：堆叠露边、悬停展开暂停、操作按钮、关闭与 Esc",
		render: pageToasts,
	},
	{
		name:   "编辑器工具条",
		note:   "Toggle、ButtonGroup、Toolbar、BlockHandle",
		render: pageToolbars,
	},
	{
		name:   "色彩与阴影",
		note:   "Neutral 灰阶、语义色卡、OKLab 亮暗适配、affectUI 五档阴影阶梯",
		render: pageTokens,
	},
}

// PageCount returns the total number of component pages in the gallery.
func PageCount() int {
	return len(pages)
}

// PageNames returns a copy of all gallery page titles in navigation order.
func PageNames() []string {
	out := make([]string, len(pages))
	for i, p := range pages {
		out[i] = p.name
	}
	return out
}

// Gallery holds the interactive state for the standalone component gallery.
// It stores zero ui.Element handles across frames.
type Gallery struct {
	page int
	mode LookMode
	dark bool

	clicks        int
	notice        string
	noticeUntil   time.Time
	noticePending bool

	on        map[string]bool
	pick      map[string]int
	sliderVal float32
	chips     []int

	open       string
	dialog     string
	dialogDark bool

	inputTitle      string
	inputSearch     string
	inputArea       string
	inputRename     string
	inputDialogName string
	inputCollection string

	toaster      *design.Toaster
	onModeChange func(LookMode)
}

// New constructs a Gallery populated with realistic sample data and defaults.
func New() *Gallery {
	return &Gallery{
		page: 0,
		mode: LookLight,
		dark: false,
		on: map[string]bool{
			"chk:1":        true,
			"sw:1":         true,
			"card-sw:0":    true,
			"card-sw:1":    true,
			"menu:folders": true,
			"dlg:pin":      true,
			"tbm:0":        true,
		},
		pick: map[string]int{
			"type":         1,
			"op":           2,
			"seg:0":        0,
			"seg:1":        1,
			"seg-ic":       0,
			"radio":        0,
			"swatch":       2,
			"menu:sort":    0,
			"menu:mode":    0,
			"menu:view":    0,
			"card:theme":   0,
			"card:density": 1,
			"tb:block":     0,
		},
		sliderVal:       0.6,
		chips:           []int{0, 1, 2},
		inputTitle:      "",
		inputSearch:     "",
		inputArea:       `IF([Pages] > 300, "long", "short")`,
		inputRename:     "周报 · 第 47 周",
		inputDialogName: "周报 · 第 47 周",
		inputCollection: "读书笔记",
		toaster:         design.NewToaster(),
	}
}

// SetPage selects page idx (clamped to valid range) and dismisses any open dropdown or dialog.
func (g *Gallery) SetPage(idx int) {
	if idx < 0 {
		idx = 0
	} else if idx >= len(pages) {
		idx = len(pages) - 1
	}
	g.page = idx
	g.open = ""
	g.dialog = ""
}

// Page returns the active page index.
func (g *Gallery) Page() int {
	return g.page
}

// SetMode switches between LookLight, LookDark, and LookPair.
func (g *Gallery) SetMode(mode LookMode) {
	g.mode = mode
	switch mode {
	case LookLight:
		g.dark = false
		theme.SetDark(false)
	case LookDark:
		g.dark = true
		theme.SetDark(true)
	}
	if g.onModeChange != nil {
		g.onModeChange(mode)
	}
}

// Mode returns the current LookMode.
func (g *Gallery) Mode() LookMode {
	return g.mode
}

// Clicks returns the total number of recorded interactive clicks.
func (g *Gallery) Clicks() int {
	return g.clicks
}

// Toaster returns the gallery's live Toaster stack.
func (g *Gallery) Toaster() *design.Toaster {
	return g.toaster
}

// OpenDropdown returns the currently open dropdown key, or "" if none is open.
func (g *Gallery) OpenDropdown() string {
	return g.open
}

// OpenDialog returns the currently open modal dialog identifier, or "" if none is open.
func (g *Gallery) OpenDialog() string {
	return g.dialog
}

func (g *Gallery) say(msg string) {
	g.clicks++
	g.notice = msg
	g.noticePending = true
}

func (g *Gallery) is(key string) bool {
	return g.on[key]
}

func (g *Gallery) flip(key string) {
	g.on[key] = !g.on[key]
}

func (g *Gallery) setOn(key string, v bool) {
	g.on[key] = v
}

func (g *Gallery) at(key string) int {
	return g.pick[key]
}

func (g *Gallery) setAt(key string, v int) {
	g.pick[key] = v
}

func (g *Gallery) handleEscape() {
	// Front toast first, then open dropdown, then open dialog.
	if g.toaster.DismissFront() {
		return
	}
	if g.open != "" {
		g.open = ""
		return
	}
	if g.dialog != "" {
		g.dialog = ""
	}
}

func headerLeftPad(c *ui.Context) float32 {
	if runtime.GOOS == "darwin" {
		bar := c.TitleBar()
		if bar.Left+12 > 84 {
			return bar.Left + 12
		}
		return 84
	}
	return 16
}

// View renders the complete gallery window for the current frame.
func (g *Gallery) View(c *ui.Context) {
	now := c.Now()
	if g.noticePending {
		g.noticeUntil = now.Add(noticeLife)
		g.noticePending = false
	}
	if g.notice != "" {
		if !now.Before(g.noticeUntil) {
			g.notice = ""
		} else {
			c.After(g.noticeUntil.Sub(now))
		}
	}

	c.OnWindowShortcut(0, ui.KeyEscape, g.handleEscape)

	shellDark := g.dark
	if g.mode == LookLight {
		shellDark = false
	} else if g.mode == LookDark {
		shellDark = true
	}

	theme.WithDark(shellDark, func() {
		c.Root().Background(design.ColorBackground())

		ui.Column(c).
			Key("gallery-root").
			Fill().
			Background(design.ColorBackground()).
			Font(theme.UIFamily()).
			TextColor(design.ColorForeground()).
			Children(func() {
				g.renderTopBar(c)

				ui.Row(c).
					Key("gallery-body").
					Grow(1).
					MinHeight(0).
					FillWidth().
					AlignItems(ui.Stretch).
					Children(func() {
						g.renderSidebar(c)
						g.renderContent(c)
					})
			})

		// Active modal dialog over Scrim.
		if g.dialog != "" {
			dlgDark := shellDark
			if g.mode == LookPair {
				dlgDark = g.dialogDark
			}
			ui.Overlay(c, func() {
				theme.WithDark(dlgDark, func() {
					renderActiveDialog(g, c, g.dialog)
				})
			})
		}

		// Transient click-feedback toast at bottom center.
		if g.notice != "" {
			ui.Overlay(c, func() {
				ui.Row(c).
					Key("gallery-notice").
					Absolute().
					Bottom(24).
					Left(0).
					Right(0).
					Justify(ui.Center).
					PassThrough().
					Children(func() {
						design.NewToast(design.ToastSuccess, g.notice).Render(c)
					})
			})
		}

		// Live Sonner Toaster stack on top of everything.
		g.toaster.Render(c)
	})
}

func (g *Gallery) renderTopBar(c *ui.Context) {
	pl := headerLeftPad(c)
	ui.Row(c).
		Key("gallery-topbar").
		FillWidth().
		Height(headerHeight).
		Shrink(0).
		Padding(0, 16, 0, pl).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Background(design.ColorBackground()).
		BorderWidth(0, 0, 1, 0).
		BorderColor(design.ColorBorder()).
		DragWindow().
		Children(func() {
			ui.Row(c).
				AlignItems(ui.Center).
				Gap(10).
				Shrink(0).
				Children(func() {
					ui.Text(c, "组件库").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(15).
						FixedLineHeight(20).
						TextColor(design.ColorForeground())
					ui.Text(c, fmt.Sprintf("点了 %d 次", g.clicks)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12).
						FixedLineHeight(16).
						TextColor(design.ColorMutedForeground())
				})

			design.NewSegmented("gallery-look").
				Add(design.NewSegment("look-light", "浅色").
					Selected(g.mode == LookLight).
					OnClick(func() { g.SetMode(LookLight) })).
				Add(design.NewSegment("look-dark", "深色").
					Selected(g.mode == LookDark).
					OnClick(func() { g.SetMode(LookDark) })).
				Add(design.NewSegment("look-pair", "浅深对照").
					Selected(g.mode == LookPair).
					OnClick(func() { g.SetMode(LookPair) })).
				Render(c)
		})
}

func (g *Gallery) renderSidebar(c *ui.Context) {
	nav := ui.Scroll(c).
		Key("gallery-nav").
		Width(sidebarWidth).
		Shrink(0).
		FillHeight().
		Background(design.ColorBackground()).
		BorderWidth(0, 1, 0, 0).
		BorderColor(design.ColorBorder())
	design.ApplyScrollbar(nav, 0)

	nav.Children(func() {
		ui.Column(c).
			FillWidth().
			Padding(12, 8).
			Gap(2).
			Children(func() {
				for i, p := range pages {
					idx := i
					design.GhostButton(fmt.Sprintf("nav-page-%d", idx)).
						Size(design.ButtonSm).
						JustifyStart().
						Label(p.name).
						Selected(idx == g.page).
						OnClick(func() { g.SetPage(idx) }).
						Render(c).
						FillWidth()
				}
			})
	})
}

func (g *Gallery) renderContent(c *ui.Context) {
	p := pages[g.page]
	_, winH := c.Size()
	minPaneH := winH - headerHeight
	if minPaneH < 0 {
		minPaneH = 0
	}

	content := ui.Scroll(c).
		Key("gallery-content").
		Grow(1).
		MinWidth(0).
		FillHeight()
	design.ApplyScrollbar(content, 0)

	bottomPad := float32(80)
	if g.mode == LookPair {
		bottomPad = 0
	}

	content.Children(func() {
		ui.Column(c).
			Key(fmt.Sprintf("page-wrap-%d", g.page)).
			FillWidth().
			MinHeight(minPaneH).
			Padding(24, 0, bottomPad, 0).
			Gap(24).
			Children(func() {
				// Page title + subtitle.
				ui.Column(c).
					FillWidth().
					Padding(0, 32).
					Gap(4).
					Children(func() {
						ui.Text(c, p.name).
							Font(theme.UIFamily()).
							FontSize(20).
							FixedLineHeight(28).
							TextColor(design.ColorForeground())
						ui.Text(c, p.note).
							Font(theme.UIFamily()).
							FontSize(13).
							FixedLineHeight(20).
							TextColor(design.ColorMutedForeground())
					})

				// Active page body: single scheme or Light|Dark side-by-side comparison.
				if g.mode == LookPair {
					ui.Row(c).
						Key("pair-columns").
						FillWidth().
						Grow(1).
						AlignItems(ui.Stretch).
						Children(func() {
							g.renderPairColumn(c, p, false)
							g.renderPairColumn(c, p, true)
						})
				} else {
					ui.Column(c).
						Key("single-column").
						FillWidth().
						Padding(0, 32).
						Children(func() {
							p.render(g, c.Key("single"), "single", false)
						})
				}
			})
	})
}

func (g *Gallery) renderPairColumn(c *ui.Context, p pageDef, dark bool) {
	scope := "pair-light"
	heading := "浅色"
	mirror := false
	if dark {
		scope = "pair-dark"
		heading = "深色"
		mirror = true
	}

	theme.WithDark(dark, func() {
		sc := c.Key(scope)
		col := ui.Column(sc).
			Key(scope).
			Grow(1).
			MinWidth(0).
			Padding(24, 24, 80, 24).
			Gap(16).
			Background(design.ColorBackground()).
			Font(theme.UIFamily()).
			TextColor(design.ColorForeground())
		if dark {
			col.BorderWidth(0, 0, 0, 1).BorderColor(design.ColorBorder())
		}
		col.Children(func() {
			ui.Text(sc, heading).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(13).
				FixedLineHeight(18).
				TextColor(design.ColorMutedForeground())
			p.render(g, sc, scope, mirror)
		})
	})
}
