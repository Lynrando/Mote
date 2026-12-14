package design

import (
	"sync"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// Menu geometry constants matching Mote src/design/menu.rs.
const (
	MenuSideOffset float32 = 4
	MenuEdge       float32 = 8
	MenuPad        float32 = 4
	MenuRowH       float32 = 32
	MenuSepW       float32 = 0.5
	MenuSepMY      float32 = 4
	MenuSepH       float32 = MenuSepW + 2*MenuSepMY // 8.5
	MenuLabelH     float32 = 28
	MenuMinW       float32 = 128
	MenuRowHMin    float32 = 64
	MenuGraceMS    int     = 300
	menuGraceBleed float32 = 5
)

// Size represents a 2D extent in DIPs (width × height).
type Size struct {
	W float32
	H float32
}

// MenuAlign specifies whether a trigger's menu aligns to its leading or trailing edge.
type MenuAlign uint8

const (
	AlignStart MenuAlign = iota
	AlignEnd
)

// Hang computes the anchor point and placement side (above=true when flipped above
// the trigger) for a menu of height menuH (0 if unknown) attached to anchor inside
// viewport, flipping above/below and clamping inside viewport margins (MenuEdge).
func Hang(anchor ui.Rect, align MenuAlign, menuH float32, viewport Size) (pos ui.Point, above bool) {
	x := anchor.X
	if align == AlignEnd {
		x = anchor.X + anchor.W
	}
	below := viewport.H - (anchor.Y + anchor.H) - MenuSideOffset - MenuEdge
	aboveRoom := anchor.Y - MenuSideOffset - MenuEdge

	if menuH > 0 {
		above = menuH > below && (menuH <= aboveRoom || aboveRoom > below)
	} else {
		above = below < 160 && aboveRoom > below
	}

	var y float32
	if above {
		y = anchor.Y - MenuSideOffset
	} else {
		y = anchor.Y + anchor.H + MenuSideOffset
	}

	// Clamp inside viewport edge margins when viewport is bounded.
	if viewport.W > 2*MenuEdge {
		if x < MenuEdge {
			x = MenuEdge
		} else if x > viewport.W-MenuEdge {
			x = viewport.W - MenuEdge
		}
	}
	if viewport.H > 2*MenuEdge {
		if y < MenuEdge {
			y = MenuEdge
		} else if y > viewport.H-MenuEdge {
			y = viewport.H - MenuEdge
		}
	}
	return ui.Point{X: x, Y: y}, above
}

// MenuRoom returns the maximum height available for a menu anchored at pos
// (above or below) within a viewport of height viewportH, keeping MenuEdge margin.
func MenuRoom(pos ui.Point, above bool, viewportH float32) float32 {
	var avail float32
	if above {
		avail = pos.Y - MenuEdge
	} else {
		avail = viewportH - pos.Y - MenuEdge
	}
	if avail < MenuRowHMin {
		return MenuRowHMin
	}
	return avail
}

// GraceArea builds Radix's 5-vertex pointer grace polygon from exit toward sub
// (right=true when the submenu opens to the right of the trigger row).
func GraceArea(exit ui.Point, sub ui.Rect, right bool) [5]ui.Point {
	bleed := -menuGraceBleed
	near, far := sub.X, sub.X+sub.W
	if !right {
		bleed = menuGraceBleed
		near, far = sub.X+sub.W, sub.X
	}
	return [5]ui.Point{
		{X: exit.X + bleed, Y: exit.Y},
		{X: near, Y: sub.Y},
		{X: far, Y: sub.Y},
		{X: far, Y: sub.Y + sub.H},
		{X: near, Y: sub.Y + sub.H},
	}
}

// InPolygon reports whether point p lies inside polygon poly (ray casting).
func InPolygon(p ui.Point, poly []ui.Point) bool {
	if len(poly) < 3 {
		return false
	}
	inside := false
	j := len(poly) - 1
	for i := 0; i < len(poly); i++ {
		xi, yi := poly[i].X, poly[i].Y
		xj, yj := poly[j].X, poly[j].Y
		if (yi > p.Y) != (yj > p.Y) && p.X < (xj-xi)*(p.Y-yi)/(yj-yi)+xi {
			inside = !inside
		}
		j = i
	}
	return inside
}

// ---- MenuNav ----

// MenuNav configures optional modal keyboard navigation for a Popover menu:
// .Modal() focus scoping, ↑/↓ wrapping traversal over Count items, Enter activation,
// Esc dismissal (consumed only when OnClose is non-nil), optional →/← submenu callbacks,
// and automatic ScrollIntoView on keyboard-selected MenuItem rows.
type MenuNav struct {
	Count        int
	Index        int
	OnIndex      func(next int)
	OnSelect     func(idx int)
	OnClose      func()
	OnSubmenu    func(idx int)
	OnParentMenu func()
	KeepFocus    bool // skip AutoFocus() when an embedded input retains keyboard focus
	ScrollAnim   bool // animate ScrollIntoView with AnimSmoothScroll when motion is enabled
}

type menuNavLocal struct {
	scrollPending bool
	scrollAnim    bool
}

var activeMenuNavs sync.Map // *ui.Context -> []*menuNavLocal

func withMenuNavState(c *ui.Context, st *menuNavLocal, fn func()) {
	var stack []*menuNavLocal
	if prev, ok := activeMenuNavs.Load(c); ok {
		stack = prev.([]*menuNavLocal)
	}
	activeMenuNavs.Store(c, append(stack, st))
	defer func() {
		if len(stack) == 0 {
			activeMenuNavs.Delete(c)
		} else {
			activeMenuNavs.Store(c, stack)
		}
	}()
	fn()
}

func currentMenuNavState(c *ui.Context) *menuNavLocal {
	if c == nil {
		return nil
	}
	v, ok := activeMenuNavs.Load(c)
	if !ok {
		return nil
	}
	stack := v.([]*menuNavLocal)
	if len(stack) == 0 {
		return nil
	}
	return stack[len(stack)-1]
}

func bindMenuNav(c *ui.Context, scope ui.Element, nav MenuNav) *menuNavLocal {
	st := ui.Local(scope, "design-menu-nav", func() menuNavLocal { return menuNavLocal{} })
	if nav.Count > 0 && nav.OnIndex != nil {
		c.OnWindowShortcut(0, ui.KeyDown, func() {
			next := nav.Index + 1
			if nav.Index < 0 || next >= nav.Count {
				next = 0
			}
			st.scrollPending = true
			st.scrollAnim = nav.ScrollAnim
			nav.OnIndex(next)
		})
		c.OnWindowShortcut(0, ui.KeyUp, func() {
			prev := nav.Index - 1
			if prev < 0 || prev >= nav.Count {
				prev = nav.Count - 1
			}
			st.scrollPending = true
			st.scrollAnim = nav.ScrollAnim
			nav.OnIndex(prev)
		})
	}
	if nav.Count > 0 && nav.Index >= 0 && nav.Index < nav.Count && nav.OnSelect != nil {
		idx := nav.Index
		c.OnWindowShortcut(0, ui.KeyEnter, func() { nav.OnSelect(idx) })
	}
	if nav.OnClose != nil {
		c.OnWindowShortcut(0, ui.KeyEscape, nav.OnClose)
	}
	if nav.Count > 0 && nav.Index >= 0 && nav.Index < nav.Count && nav.OnSubmenu != nil {
		idx := nav.Index
		c.OnWindowShortcut(0, ui.KeyRight, func() { nav.OnSubmenu(idx) })
	}
	if nav.OnParentMenu != nil {
		c.OnWindowShortcut(0, ui.KeyLeft, nav.OnParentMenu)
	}
	return st
}

// ApplyMenuNav marks scope as a focusable modal overlay (auto-focusing unless nav.KeepFocus is true)
// and binds scoped ↑/↓/Enter/Esc and optional →/← keyboard shortcuts.
// Call ApplyMenuNav from inside scope.Children(...) so shortcuts attach within scope's .Modal() boundary.
func ApplyMenuNav(c *ui.Context, scope ui.Element, nav MenuNav) {
	scope.Modal().Focusable().FocusRing(false)
	if !nav.KeepFocus {
		scope.AutoFocus()
	}
	bindMenuNav(c, scope, nav)
}

// ScrollMenuRowIntoView reveals a keyboard-selected menu row within its enclosing scroll container
// using ScrollNearest, omitting smooth animation when ReduceMotion or Instant is active.
func ScrollMenuRowIntoView(c *ui.Context, el ui.Element, animate bool) ui.Element {
	opts := ui.ScrollIntoViewOptions{Block: ui.ScrollNearest}
	if animate && c != nil && !c.Preferences().ReduceMotion && !c.Instant() {
		opts.Animation = &AnimSmoothScroll
	}
	return el.ScrollIntoView(opts)
}

// ---- Popover ----

// Popover is a fluent builder for Mote's floating popover / dropdown menu shell.
type Popover struct {
	id             string
	menu           bool
	padded         bool
	fitMaxH        float32
	width          float32
	minWidth       float32
	maxWidth       float32
	customTrans    *ui.ElementTransition
	onClickOutside func()
	nav            *MenuNav
}

// NewPopover starts a floating Popover container builder.
func NewPopover(id string) *Popover {
	return &Popover{id: id}
}

func (p *Popover) Menu() *Popover                             { p.menu = true; return p }
func (p *Popover) MenuNav(nav MenuNav) *Popover               { p.nav = &nav; return p }
func (p *Popover) Padded() *Popover                           { p.padded = true; return p }
func (p *Popover) Fit(maxH float32) *Popover                  { p.fitMaxH = maxH; return p }
func (p *Popover) Width(w float32) *Popover                   { p.width = w; return p }
func (p *Popover) MinWidth(w float32) *Popover                { p.minWidth = w; return p }
func (p *Popover) MaxWidth(w float32) *Popover                { p.maxWidth = w; return p }
func (p *Popover) Transition(t ui.ElementTransition) *Popover { p.customTrans = &t; return p }
func (p *Popover) OnClickOutside(fn func()) *Popover          { p.onClickOutside = fn; return p }

// Render builds the Popover surface (ColorPopover, SurfaceRadiusPopover, ShadowPopover) and
// runs fn inside InRaised.
func (p *Popover) Render(c *ui.Context, fn func(c *ui.Context)) ui.Element {
	g := GeoOf()

	kc := c
	if p.id != "" {
		kc = c.Key(p.id)
	}
	var el ui.Element
	if p.fitMaxH > 0 {
		el = ui.Scroll(kc).MaxHeight(p.fitMaxH)
		ApplyScrollbar(el, SurfaceRadiusPopover())
	} else {
		el = ui.Column(kc)
	}

	trans := TransitionPopover()
	if p.customTrans != nil {
		trans = *p.customTrans
	}
	el.Font(theme.UIFamily()).
		FontSize(g.Text).
		FixedLineHeight(TextSMLine).
		TextColor(ColorForeground()).
		Transition(WithMotion(c, trans))
	ApplyLiquidGlass(c, el, GlassPopover, SurfaceRadiusPopover())

	if p.menu {
		el.MinWidth(MenuMinW).Padding(MenuPad, 0)
	}
	if p.padded {
		el.Padding(g.PopoverPad).Gap(g.PopoverGap)
	}
	if p.width > 0 {
		el.Width(p.width)
	}
	if p.minWidth > 0 {
		el.MinWidth(p.minWidth)
	}
	if p.maxWidth > 0 {
		el.MaxWidth(p.maxWidth)
	}

	if p.nav != nil {
		el.Modal().Focusable().FocusRing(false)
		if !p.nav.KeepFocus {
			el.AutoFocus()
		}
	}

	if fn != nil || p.nav != nil {
		el.Children(func() {
			InRaised(func() {
				if p.nav != nil {
					st := bindMenuNav(c, el, *p.nav)
					defer func() { st.scrollPending = false }()
					withMenuNavState(c, st, func() {
						if fn != nil {
							fn(c)
						}
					})
					return
				}
				fn(c)
			})
		})
	}

	if p.onClickOutside != nil && el.PressedOutside() {
		p.onClickOutside()
	}

	return el
}

// ---- MenuItem ----

// MenuItem is a fluent builder for a DropdownMenuItem row (h=32, r=8, px=8, gap=8).
type MenuItem struct {
	id           string
	icon         string
	leadingFn    func(c *ui.Context)
	label        string
	description  string
	shortcut     string
	hasCheckSlot bool
	checked      bool
	hasSwitch    bool
	switchOn     bool
	submenu      bool
	inset        bool
	selected     bool
	open         bool
	destructive  bool
	disabled     bool
	keepFocus    bool
	onClick      func()
	extraFn      func(c *ui.Context)
}

// NewMenuItem starts a MenuItem builder.
func NewMenuItem(id string) *MenuItem {
	return &MenuItem{id: id}
}

func (m *MenuItem) Icon(name string) *MenuItem               { m.icon = name; return m }
func (m *MenuItem) Leading(fn func(c *ui.Context)) *MenuItem { m.leadingFn = fn; return m }
func (m *MenuItem) Label(s string) *MenuItem                 { m.label = s; return m }
func (m *MenuItem) Description(s string) *MenuItem           { m.description = s; return m }
func (m *MenuItem) Shortcut(s string) *MenuItem              { m.shortcut = s; return m }
func (m *MenuItem) Checked(on bool) *MenuItem                { m.hasCheckSlot = true; m.checked = on; return m }
func (m *MenuItem) HasCheckSlot() *MenuItem                  { m.hasCheckSlot = true; return m }
func (m *MenuItem) Switch(on bool) *MenuItem                 { m.hasSwitch = true; m.switchOn = on; return m }
func (m *MenuItem) Submenu(on bool) *MenuItem                { m.submenu = on; return m }
func (m *MenuItem) Inset() *MenuItem                         { m.inset = true; return m }
func (m *MenuItem) Selected(on bool) *MenuItem               { m.selected = on; return m }
func (m *MenuItem) Open(on bool) *MenuItem                   { m.open = on; return m }
func (m *MenuItem) Destructive(on bool) *MenuItem            { m.destructive = on; return m }
func (m *MenuItem) Disabled(on bool) *MenuItem               { m.disabled = on; return m }
func (m *MenuItem) KeepFocus() *MenuItem                     { m.keepFocus = true; return m }
func (m *MenuItem) OnClick(fn func()) *MenuItem              { m.onClick = fn; return m }
func (m *MenuItem) Extra(fn func(c *ui.Context)) *MenuItem   { m.extraFn = fn; return m }

// Render builds the MenuItem row element.
func (m *MenuItem) Render(c *ui.Context) ui.Element {
	g := GeoOf()
	twoLines := m.description != ""

	kc := c
	if m.id != "" {
		kc = c.Key(m.id)
	}
	el := ui.ButtonBase(kc)
	el.Margin(0, g.MenuPad).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Gap(g.MenuGap).
		Radius(InnerRadius(SurfaceRadiusPopover(), g.MenuPad)).
		Shrink(0).
		FocusRing(false).
		Font(theme.UIFamily()).
		FontSize(g.Text).
		FixedLineHeight(TextSMLine).
		Transition(WithMotion(c, TransitionColors()))

	if twoLines {
		el.MinHeight(g.MenuRowH).Padding(6, g.MenuRowPx)
	} else {
		el.Height(g.MenuRowH).Padding(0, g.MenuRowPx)
	}
	if m.label != "" {
		el.Label(m.label)
	}
	if m.keepFocus || m.hasSwitch {
		el.KeepFocus()
	}
	if m.disabled {
		el.Disabled(true).DimDisabled(false).Opacity(0.5)
	} else {
		el.Cursor(ui.CursorPointer)
	}

	hovered := !m.disabled && el.Hovered()
	lit := !m.disabled && (hovered || m.selected || m.open)

	var fg ui.Color
	switch {
	case m.destructive:
		fg = ColorDestructive()
	case lit:
		fg = ColorAccentForeground()
	default:
		fg = ColorForeground()
	}

	caption := ColorMutedForeground()
	if lit && !m.destructive {
		caption = fg
	}

	if lit {
		if m.destructive {
			el.Background(ColorDestructiveSoft())
		} else if m.open || m.selected {
			el.Background(ColorWashActive())
		} else {
			el.Background(ColorWashHover())
		}
	}
	if m.selected {
		if st := currentMenuNavState(c); st != nil && st.scrollPending {
			st.scrollPending = false
			ScrollMenuRowIntoView(c, el, st.scrollAnim)
		}
	}
	el.TextColor(fg)

	if !m.disabled && m.onClick != nil {
		el.OnClick(m.onClick)
	}

	el.Children(func() {
		if m.icon != "" {
			Icon(c, m.icon, 16, fg)
		}
		if m.leadingFn != nil {
			m.leadingFn(c)
		}
		if m.inset {
			ui.Box(c).Width(16).Shrink(0)
		}
		if m.label != "" {
			if twoLines {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, m.label).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(g.Text).
						FixedLineHeight(TextSMLine).
						TextColor(fg)
					ui.Text(c, m.description).
						MaxLines(2).
						Font(theme.UIFamily()).
						FontSize(g.TextXS).
						FixedLineHeight(TextXSLine).
						TextColor(caption)
				})
			} else {
				ui.Text(c, m.label).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(g.Text).
					FixedLineHeight(TextSMLine).
					TextColor(fg)
			}
		} else {
			ui.Spacer(c)
		}
		if m.extraFn != nil {
			m.extraFn(c)
		}
		if m.shortcut != "" {
			ui.Text(c, m.shortcut).
				SingleLine().
				Shrink(0).
				Font(theme.UIFamily()).
				FontSize(g.TextXS).
				FixedLineHeight(TextXSLine).
				LetterSpacing(g.TextXS * 0.1).
				TextColor(caption)
		}
		if m.hasCheckSlot {
			ui.Row(c).Width(16).Shrink(0).Center().Children(func() {
				if m.checked {
					Icon(c, "check", 16, fg)
				}
			})
		}
		if m.submenu {
			Icon(c, "chevron-right", 16, fg)
		}
		if m.hasSwitch {
			Switch(c, m.id+":switch", m.switchOn, WithSwitchDisabled(m.disabled))
		}
	})

	return el
}

// ---- MenuLabel & MenuSeparator ----

// MenuLabel renders a muted section header inside a menu (h=28, px=12, TextXS).
func MenuLabel(c *ui.Context, text string) ui.Element {
	g := GeoOf()
	return ui.Row(c).
		Height(MenuLabelH).
		Padding(0, g.MenuPad+g.MenuRowPx).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Text(c, text).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(g.TextXS).
				TextColor(ColorMutedForeground())
		})
}

// MenuSeparator renders Mote's 0.5pt hairline divider inset 12pt from both edges.
func MenuSeparator(c *ui.Context) ui.Element {
	g := GeoOf()
	return ui.Box(c).
		Height(MenuSepW).
		Margin(MenuSepMY, g.RuleInset).
		Background(ColorBorder()).
		Shrink(0)
}
