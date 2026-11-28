package design

import (
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// Toolbar geometry and standard item widths (matching Quiet.md src/design/toolbar.rs).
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
// On a dark raised surface (Popover, Card, Dialog, Toolbar), fills step up to
// ColorAccentHover (white 6%) and ColorAccent (#404040) so controls remain legible.
func ghostFills(isToggle bool) (hover, on ui.Color) {
	dark := theme.Dark()
	if dark && IsRaised() {
		return ColorAccentHover(), ColorAccent()
	}
	if dark && !isToggle {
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

	el := ui.ButtonBase(c)
	if t.id != "" {
		el.Key(t.id)
	}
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
		Selected(t.pressed)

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
	el := ui.Row(c).AlignItems(ui.Stretch).Shrink(0)
	if bg.id != "" {
		el.Key(bg.id)
	}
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

// Toolbar is a fluent builder for Quiet.md's floating toolbar: Popover face +
// ShadowPopover, 4pt padding, 4pt gap, 40pt total height, InRaised context,
// and optional dropdown overlays.
type Toolbar struct {
	id       string
	overlays []func(c *ui.Context)
}

// NewToolbar starts a floating Toolbar builder.
func NewToolbar(id string) *Toolbar {
	return &Toolbar{id: id}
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
	el := ui.Box(c)
	if tb.id != "" {
		el.Key(tb.id)
	}
	el.Padding(ToolbarPad).
		Radius(SurfaceRadiusPopover()).
		Background(ColorPopover()).
		Font(theme.UIFamily()).
		FontSize(g.Text).
		FixedLineHeight(TextSMLine).
		TextColor(ColorForeground()).
		Shrink(0)
	ApplyShadows(el, ShadowPopover())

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

// BlockHandle renders Quiet.md's editor block handle:
//   - With glyphName != "": 42x26 outline Xs Still button containing the 12pt
//     type glyph (24pt left slot) + 12pt grip-vertical in ColorMutedForeground
//     with ZERO divider seam, using CursorGrab.
//   - With glyphName == "": 28x26 outline Xs Still button containing a 12pt "+"
//     icon for empty lines, using CursorPointer.
func BlockHandle(c *ui.Context, key string, glyphName string, glyphColor ui.Color, open bool, onClick func()) ui.Element {
	add := glyphName == ""
	w := float32(42)
	cur := ui.CursorGrab
	if add {
		w = 28
		cur = ui.CursorPointer
	}
	if glyphColor == (ui.Color{}) {
		glyphColor = ColorForeground()
	}

	btn := OutlineButton(key).
		Size(ButtonXs).
		Selected(open).
		Width(w).
		Height(HandleH).
		PaddingX(0).
		Gap(0).
		Cursor(cur).
		Still().
		KeepFocus().
		OnClick(onClick)

	if add {
		btn.Child(func(c *ui.Context) {
			Icon(c, "plus", 12, ColorForeground())
		})
	} else {
		btn.Child(func(c *ui.Context) {
			ui.Row(c).Width(HandleGlyphW).FillHeight().Shrink(0).Center().Children(func() {
				Icon(c, glyphName, 12, glyphColor)
			})
			ui.Row(c).Grow(1).FillHeight().Center().Children(func() {
				Icon(c, "grip-vertical", 12, ColorMutedForeground())
			})
		})
	}

	return btn.Render(c)
}
