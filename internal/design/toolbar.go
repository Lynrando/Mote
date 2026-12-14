package design

import (
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// Toolbar geometry and standard item widths (matching Mote src/design/toolbar.rs).
const (
	ToolbarPad float32 = 4
	ToolbarGap float32 = 4
	ToolbarH   float32 = 32 + 2*ToolbarPad // 40

	ToolbarWToggle    float32 = 10 + 16 + 10 // 36
	ToolbarWButton    float32 = 32
	ToolbarWDropdown  float32 = 6 + 16 + 4 + 16 + 6 // 48
	ToolbarWSplit     float32 = 2 * ToolbarWButton  // 64
	ToolbarWSeparator float32 = 1

	HandleH      float32 = 26
	HandleGlyphW float32 = 24
)

// ToolbarLayout returns the left offset of each item (from the toolbar's left edge)
// and the total toolbar width, given item widths.
func ToolbarLayout(widths []float32) (offsets []float32, totalW float32) {
	x := ToolbarPad
	offsets = make([]float32, len(widths))
	for i, w := range widths {
		if i > 0 {
			x += ToolbarGap
		}
		offsets[i] = x
		x += w
	}
	return offsets, x + ToolbarPad
}

// ghostFills returns (hoverFill, activeFill) for Ghost buttons and Toggles.
// Inside raised Liquid Glass surfaces (Popover, Card, Dialog, Toolbar), translucent
// ColorWashHover / ColorWashActive preserve backdrop refraction in both Light and Dark modes
// while maintaining crisp legibility against ColorForeground.
func ghostFills(isToggle bool) (hover, on ui.Color) {
	if IsRaised() {
		return ColorWashHover(), ColorWashActive()
	}
	if theme.Dark() && !isToggle {
		return ColorMutedHalf(), ColorMuted()
	}
	return ColorMuted(), ColorMuted()
}

// ---- Toggle ----

// ToggleSize selects one of shadcn Toggle's three heights.
type ToggleSize uint8

const (
	ToggleSm      ToggleSize = iota // 32pt (toolbar default)
	ToggleDefault                   // 36pt
	ToggleLg                        // 40pt
)

func (s ToggleSize) height() float32 {
	switch s {
	case ToggleDefault:
		return 36
	case ToggleLg:
		return 40
	default:
		return 32
	}
}

// Toggle is a fluent builder for shadcn's two-state Toggle button.
type Toggle struct {
	id        string
	size      ToggleSize
	outline   bool
	pressed   bool
	disabled  bool
	icon      string
	label     string
	keepFocus bool
	tooltip   string
	onClick   func()

	// Group edge overrides (used by ButtonGroup).
	hasRadii     bool
	radii        [4]float32
	noLeftBorder bool
}

// NewToggle creates a Toggle defaulting to ToggleSm (32pt).
func NewToggle(id string) *Toggle {
	return &Toggle{id: id, size: ToggleSm}
}

func (t *Toggle) Size(sz ToggleSize) *Toggle { t.size = sz; return t }
func (t *Toggle) Outline() *Toggle           { t.outline = true; return t }
func (t *Toggle) Pressed(on bool) *Toggle    { t.pressed = on; return t }
func (t *Toggle) Disabled(on bool) *Toggle   { t.disabled = on; return t }
func (t *Toggle) Icon(name string) *Toggle   { t.icon = name; return t }
func (t *Toggle) Label(s string) *Toggle     { t.label = s; return t }
func (t *Toggle) KeepFocus() *Toggle         { t.keepFocus = true; return t }
func (t *Toggle) Tooltip(s string) *Toggle   { t.tooltip = s; return t }
func (t *Toggle) OnClick(fn func()) *Toggle  { t.onClick = fn; return t }

func (t *Toggle) applyGroupEdges(first, last bool) {
	r := InnerRadius(SurfaceRadiusPopover(), ToolbarPad)
	tl, tr, br, bl := r, r, r, r
	if !first {
		tl, bl = 0, 0
		t.noLeftBorder = true
	}
	if !last {
		tr, br = 0, 0
	}
	t.hasRadii = true
	t.radii = [4]float32{tl, tr, br, bl}
}

// Render builds the Toggle element.
func (t *Toggle) Render(c *ui.Context) ui.Element {
	g := GeoOf()
	h := t.size.height()
	hoverFill, onFill := ghostFills(true)

	pl := float32(10)
	if t.icon != "" && t.label != "" {
		if t.size == ToggleSm {
			pl = 6
		} else {
			pl = 8
		}
	}
	fg := ColorForeground()

	kc := c
	if t.id != "" {
		kc = c.Key(t.id)
	}
	el := ui.ButtonBase(kc)
	el.Height(h).
		MinWidth(h).
		Padding(0, 10, 0, pl).
		Center().
		Gap(4).
		Shrink(0).
		FocusRing(false).
		Font(theme.UIFamily()).
		FontSize(g.Text).
		TextColor(fg).
		Selected(t.pressed).
		Transition(WithMotion(c, TransitionColors()))

	if t.hasRadii {
		el.Radius(t.radii[0], t.radii[1], t.radii[2], t.radii[3])
	} else {
		el.Radius(InnerRadius(SurfaceRadiusPopover(), ToolbarPad))
	}
	if t.label != "" {
		el.Label(t.label)
	}
	if t.keepFocus {
		el.KeepFocus()
	}
	if t.tooltip != "" {
		el.Tooltip(t.tooltip)
	}
	if t.disabled {
		el.Disabled(true).DimDisabled(false).Opacity(0.5)
	} else {
		el.Cursor(ui.CursorPointer)
	}

	if t.outline {
		if t.noLeftBorder {
			el.BorderWidth(1, 1, 1, 0).BorderColor(ColorInput())
		} else {
			el.Border(1, ColorInput())
		}
		ApplyShadows(el, ShadowXs())
	}

	hovered := !t.disabled && el.Hovered()
	switch {
	case t.pressed:
		el.Background(onFill)
	case hovered:
		el.Background(hoverFill)
	case t.outline && !theme.Dark():
		el.Background(ColorBackground())
	}

	if !t.disabled && t.onClick != nil {
		el.OnClick(t.onClick)
	}

	el.Children(func() {
		if t.icon != "" {
			Icon(c, t.icon, 16, fg)
		}
		if t.label != "" {
			ui.Text(c, t.label).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(g.Text).
				TextColor(fg)
		}
	})

	return el
}

// ---- ButtonGroup & ButtonGroupSeparator ----

type buttonGroupEntry struct {
	btn *Button
	tog *Toggle
	sep bool
}

// ButtonGroup joins Buttons and Toggles side-by-side with square inner corners
// and shared inner borders.
type ButtonGroup struct {
	id      string
	entries []buttonGroupEntry
}

// NewButtonGroup starts a ButtonGroup builder.
func NewButtonGroup(id string) *ButtonGroup {
	return &ButtonGroup{id: id}
}

func (bg *ButtonGroup) Button(b *Button) *ButtonGroup {
	if b != nil {
		bg.entries = append(bg.entries, buttonGroupEntry{btn: b})
	}
	return bg
}

func (bg *ButtonGroup) Toggle(t *Toggle) *ButtonGroup {
	if t != nil {
		bg.entries = append(bg.entries, buttonGroupEntry{tog: t})
	}
	return bg
}

func (bg *ButtonGroup) Separator() *ButtonGroup {
	bg.entries = append(bg.entries, buttonGroupEntry{sep: true})
	return bg
}

// Render builds the joined ButtonGroup row.
func (bg *ButtonGroup) Render(c *ui.Context) ui.Element {
	kc := c
	if bg.id != "" {
		kc = c.Key(bg.id)
	}
	el := ui.Row(kc).AlignItems(ui.Stretch).Shrink(0)
	n := len(bg.entries)
	el.Children(func() {
		for i, entry := range bg.entries {
			first := i == 0
			last := i == n-1
			switch {
			case entry.sep:
				ButtonGroupSeparator(c)
			case entry.btn != nil:
				b := *entry.btn
				b.applyGroupEdges(first, last)
				b.Render(c)
			case entry.tog != nil:
				t := *entry.tog
				t.applyGroupEdges(first, last)
				t.Render(c)
			}
		}
	})
	return el
}

// ButtonGroupSeparator renders a 1px ColorInput vertical divider stretched to
// the toolbar row's height, inset 1pt at top and bottom.
func ButtonGroupSeparator(c *ui.Context) ui.Element {
	return ui.Box(c).
		Width(ToolbarWSeparator).
		AlignSelf(ui.Stretch).
		Margin(1, 0).
		Background(ColorInput()).
		Shrink(0)
}

// ---- Toolbar ----

// Toolbar is a fluent builder for Mote's floating toolbar: Popover face +
// ShadowPopover, 4pt padding, 4pt gap, 40pt total height, InRaised context,
// and optional dropdown overlays.
type Toolbar struct {
	id          string
	customTrans *ui.ElementTransition
	overlays    []func(c *ui.Context)
}

// NewToolbar starts a floating Toolbar builder.
func NewToolbar(id string) *Toolbar {
	return &Toolbar{id: id}
}

// Transition overrides the default floating toolbar enter/exit transition.
func (tb *Toolbar) Transition(t ui.ElementTransition) *Toolbar {
	tb.customTrans = &t
	return tb
}

// Overlay attaches a dropdown/floating child rendered inside the Toolbar container.
func (tb *Toolbar) Overlay(fn func(c *ui.Context)) *Toolbar {
	if fn != nil {
		tb.overlays = append(tb.overlays, fn)
	}
	return tb
}

// Render builds the floating Toolbar surface and its item row + overlays inside InRaised.
func (tb *Toolbar) Render(c *ui.Context, itemsFn func(c *ui.Context)) ui.Element {
	g := GeoOf()
	kc := c
	if tb.id != "" {
		kc = c.Key(tb.id)
	}
	el := ui.Box(kc)
	trans := TransitionFloatingToolbar()
	if tb.customTrans != nil {
		trans = *tb.customTrans
	}
	el.Padding(ToolbarPad).
		Font(theme.UIFamily()).
		FontSize(g.Text).
		FixedLineHeight(TextSMLine).
		TextColor(ColorForeground()).
		Shrink(0).
		Transition(WithMotion(c, trans))
	ApplyLiquidGlass(c, el, GlassPopover, SurfaceRadiusPopover())

	el.Children(func() {
		InRaised(func() {
			ui.Row(c).
				Height(ToolbarH - 2*ToolbarPad).
				AlignItems(ui.Center).
				Gap(ToolbarGap).
				Children(func() {
					if itemsFn != nil {
						itemsFn(c)
					}
				})
			for _, ov := range tb.overlays {
				ov(c)
			}
		})
	})

	return el
}

// ---- BlockHandle ----

// BlockHandle renders a calm, borderless, shadowless structured block gutter button:
//   - With glyphName != "": compact 18x22 muted grip-vertical ghost button using CursorGrab.
//   - With glyphName == "": compact 20x22 muted "+" ghost button using CursorPointer.
func BlockHandle(c *ui.Context, key string, glyphName string, _ ui.Color, open bool, onClick func()) ui.Element {
	add := glyphName == ""
	w := float32(18)
	cur := ui.CursorGrab
	iconName := "grip-vertical"
	if add {
		w = 20
		cur = ui.CursorPointer
		iconName = "plus"
	}

	btn := GhostButton(key).
		Size(ButtonXs).
		OnWash().
		Selected(open).
		Width(w).
		Height(22).
		Radius(5).
		PaddingX(0).
		Gap(0).
		Cursor(cur).
		Still().
		KeepFocus().
		OnClick(onClick).
		Child(func(c *ui.Context) {
			Icon(c, iconName, 13, ColorMutedForeground())
		})

	return btn.Render(c)
}
