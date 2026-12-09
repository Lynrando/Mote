package design

import (
	"fmt"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// ---- Checkbox ----

// CheckboxOption configures Checkbox rendering and optional click handling.
type CheckboxOption func(*checkboxOpts)

type checkboxOpts struct {
	id           string
	partial      bool
	disabled     bool
	surfaceStyle bool
	onClick      func()
}

func WithPartial(on bool) CheckboxOption          { return func(o *checkboxOpts) { o.partial = on } }
func WithCheckboxDisabled(on bool) CheckboxOption { return func(o *checkboxOpts) { o.disabled = on } }
func WithCheckboxID(id string) CheckboxOption     { return func(o *checkboxOpts) { o.id = id } }
func WithSurfaceStyle() CheckboxOption            { return func(o *checkboxOpts) { o.surfaceStyle = true } }
func WithCheckboxOnClick(fn func()) CheckboxOption {
	return func(o *checkboxOpts) { o.onClick = fn }
}

// Checkbox renders shadcn's 16x16 checkbox (Radius 4 by default; circular RadiusPill + BrandAccent
// in Apple Glass when WithSurfaceStyle() is passed).
func Checkbox(c *ui.Context, on bool, opts ...CheckboxOption) ui.Element {
	var cfg checkboxOpts
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	g := GeoOf()

	var el ui.Element
	if cfg.onClick != nil {
		el = ui.ButtonBase(c).FocusRing(false).Role(ui.RoleCheckBox).Checked(on)
		if cfg.id != "" {
			el.Key(cfg.id)
		}
		if !cfg.disabled {
			el.Cursor(ui.CursorPointer).OnClick(cfg.onClick)
		}
	} else {
		el = ui.Row(c)
		if cfg.id != "" {
			el.Key(cfg.id)
		}
	}

	cbR := g.CheckboxR
	if cfg.surfaceStyle && theme.IsGlassSurface() {
		cbR = RadiusPill
	}
	el.Size(g.Checkbox, g.Checkbox).
		Shrink(0).
		Center().
		Radius(cbR).
		Transition(WithMotion(c, TransitionColors()))

	if cfg.disabled {
		el.Disabled(true).DimDisabled(false).Opacity(0.5)
	}

	activeBg := ColorPrimary()
	activeFg := ColorPrimaryForeground()
	if cfg.surfaceStyle {
		activeBg = ColorBrandAccent()
		activeFg = ColorBrandAccentForeground()
	}

	switch {
	case on:
		el.Background(activeBg).Children(func() {
			Icon(c, "todo-check", 12, activeFg)
		})
	case cfg.partial:
		el.Background(activeBg).Children(func() {
			ui.Box(c).Size(8, 2).Radius(1).Background(activeFg)
		})
	default:
		if cfg.surfaceStyle {
			el.Border(1.25, Alpha(ColorMutedForeground(), 0.55)).Background(ui.Transparent)
		} else {
			el.Border(1, ColorInput()).Background(ColorField())
			ApplyShadows(el, ShadowXs())
		}
	}

	return el
}

// ---- Radio ----

// RadioOption configures Radio rendering and optional click handling.
type RadioOption func(*radioOpts)

type radioOpts struct {
	id       string
	disabled bool
	onClick  func()
}

func WithRadioDisabled(on bool) RadioOption { return func(o *radioOpts) { o.disabled = on } }
func WithRadioID(id string) RadioOption     { return func(o *radioOpts) { o.id = id } }
func WithRadioOnClick(fn func()) RadioOption {
	return func(o *radioOpts) { o.onClick = fn }
}

// Radio renders shadcn's 16x16 radio disc with an 8x8 inner dot when selected.
func Radio(c *ui.Context, on bool, opts ...RadioOption) ui.Element {
	var cfg radioOpts
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	g := GeoOf()

	var el ui.Element
	if cfg.onClick != nil {
		el = ui.ButtonBase(c).FocusRing(false).Role(ui.RoleRadio).Checked(on)
		if cfg.id != "" {
			el.Key(cfg.id)
		}
		if !cfg.disabled {
			el.Cursor(ui.CursorPointer).OnClick(cfg.onClick)
		}
	} else {
		el = ui.Row(c)
		if cfg.id != "" {
			el.Key(cfg.id)
		}
	}

	el.Size(g.Checkbox, g.Checkbox).
		Shrink(0).
		Center().
		Radius(RadiusPill).
		Transition(WithMotion(c, TransitionColors()))

	if cfg.disabled {
		el.Disabled(true).DimDisabled(false).Opacity(0.5)
	}

	if on {
		el.Border(1, ColorPrimary()).
			Background(ColorPrimary()).
			Children(func() {
				ui.Box(c).Size(8, 8).Radius(RadiusPill).Background(ColorPrimaryForeground())
			})
	} else {
		el.Border(1, ColorInput()).Background(ColorField())
	}

	return el
}

// ---- Switch ----

const switchSlideDuration = 150 * time.Millisecond

// SwitchOption configures Switch rendering and interaction.
type SwitchOption func(*switchOpts)

type switchOpts struct {
	disabled bool
	onClick  func()
	onChange func(bool)
}

func WithSwitchDisabled(on bool) SwitchOption { return func(o *switchOpts) { o.disabled = on } }
func WithSwitchOnClick(fn func()) SwitchOption {
	return func(o *switchOpts) { o.onClick = fn }
}
func WithSwitchOnChange(fn func(bool)) SwitchOption {
	return func(o *switchOpts) { o.onChange = fn }
}

// Switch renders shadcn's 32x18.4 toggle switch with a 16pt thumb that smoothly
// eases over 150ms when toggled, keyed by id.
func Switch(c *ui.Context, id string, on bool, opts ...SwitchOption) ui.Element {
	var cfg switchOpts
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	g := GeoOf()
	dark := theme.Dark()

	interactive := cfg.onClick != nil || cfg.onChange != nil
	var el ui.Element
	if interactive {
		el = ui.ButtonBase(c).FocusRing(false).Role(ui.RoleSwitch).Checked(on)
		if !cfg.disabled {
			el.Cursor(ui.CursorPointer).OnClick(func() {
				if cfg.onChange != nil {
					cfg.onChange(!on)
				}
				if cfg.onClick != nil {
					cfg.onClick()
				}
			})
		}
	} else {
		el = ui.Row(c)
	}
	if id != "" {
		el.Key(id)
	}

	target := float32(0)
	if on {
		target = 1
	}
	t := target
	if id != "" && (c == nil || (!c.Preferences().ReduceMotion && !c.Instant())) {
		t = el.AnimateWith("switch-slide", target, switchSlideDuration, ui.EaseOut)
	}

	thumbOff := ColorPopover()
	thumbOn := ColorPopover()
	if dark {
		thumbOff = ColorForeground()
		thumbOn = ColorPrimaryForeground()
	}
	trackCol := mixColor(ColorSwitchOff(), ColorPrimary(), t)
	thumbCol := mixColor(thumbOff, thumbOn, t)
	travel := g.SwitchW - 2 - g.Thumb

	el.Size(g.SwitchW, g.SwitchH).
		Shrink(0).
		Padding(0, 1).
		Radius(RadiusPill).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Background(trackCol)
	ApplyShadows(el, ShadowXs())

	if cfg.disabled {
		el.Disabled(true).DimDisabled(false).Opacity(0.5)
	}

	el.Children(func() {
		ui.Box(c).
			Margin(0, 0, 0, travel*t).
			Size(g.Thumb, g.Thumb).
			Shrink(0).
			Radius(RadiusPill).
			Background(thumbCol)
	})

	return el
}

// ---- Segmented & Segment ----

// Segment represents one selectable option inside a Segmented track.
type Segment struct {
	id        string
	label     string
	ariaLabel string
	tooltip   string
	icon      string
	selected  bool
	disabled  bool
	onClick   func()
}

// NewSegment creates a segment with id and label (empty label with Icon makes an icon-only segment).
func NewSegment(id, label string) *Segment {
	return &Segment{id: id, label: label}
}

func (s *Segment) Icon(name string) *Segment      { s.icon = name; return s }
func (s *Segment) Tooltip(text string) *Segment   { s.tooltip = text; return s }
func (s *Segment) AriaLabel(text string) *Segment { s.ariaLabel = text; return s }
func (s *Segment) Selected(on bool) *Segment      { s.selected = on; return s }
func (s *Segment) Disabled(on bool) *Segment      { s.disabled = on; return s }
func (s *Segment) OnClick(fn func()) *Segment     { s.onClick = fn; return s }

// Compact segmented control dimensions matching ButtonXs (24pt) inside 32pt block headers.
const (
	SegSmH   float32 = 24
	SegSmPad float32 = 2
	SegSmR   float32 = 8
)

// Render builds the Segment button element sized naturally to its content.
func (s *Segment) Render(c *ui.Context) ui.Element {
	return s.render(c, false, "", false)
}

func (s *Segment) render(c *ui.Context, equalWidth bool, groupID string, compact bool) ui.Element {
	g := GeoOf()
	dark := theme.Dark()
	trackH, trackPad, trackR := g.SegH, g.SegPad, g.SegR
	fontSize := g.Text
	iconSize := float32(16)
	gap := float32(6)
	if compact {
		trackH, trackPad, trackR = SegSmH, SegSmPad, SegSmR
		fontSize = TextXS
		iconSize = 12
		gap = 4
	}
	segH := trackH - 2*trackPad - 1

	el := ui.ButtonBase(c)
	if s.id != "" {
		el.Key(s.id)
	}
	padX := float32(8)
	if compact {
		padX = 6
	}
	if equalWidth {
		el.Grow(1)
	} else {
		el.Shrink(0)
		if s.label != "" {
			if compact {
				padX = 8
			} else {
				padX = g.ButtonPx
			}
		}
	}
	segR := InnerRadius(trackR, trackPad)
	if theme.IsGlassSurface() {
		segR = RadiusPill
	}
	el.Height(segH).
		Padding(0, padX).
		Center().
		Gap(gap).
		Radius(segR).
		FocusRing(false).
		Font(theme.UIFamily()).
		FontSize(fontSize).
		Selected(s.selected).
		Transition(WithMotion(c, TransitionColors()))

	if s.label != "" {
		el.Label(s.label)
	} else if s.ariaLabel != "" {
		el.Label(s.ariaLabel)
	} else if s.tooltip != "" {
		el.Label(s.tooltip)
	}
	if s.tooltip != "" {
		el.Tooltip(s.tooltip)
	}
	if s.disabled {
		el.Disabled(true).DimDisabled(false).Opacity(0.5)
	} else {
		el.Cursor(ui.CursorPointer)
	}

	hovered := !s.disabled && el.Hovered()
	var fg ui.Color
	switch {
	case s.selected || hovered:
		fg = ColorForeground()
	case dark:
		fg = ColorMutedForeground()
	default:
		fg = Alpha(ColorForeground(), 0.6)
	}
	el.TextColor(fg)

	useMatchedPill := groupID != ""
	if useMatchedPill {
		// Suppress ButtonBase's built-in Selected(true) accent background so only the matched
		// sliding pill renders the active surface (critical in dark mode where the pill is translucent).
		el.Background(ui.Transparent)
		// Keep inactive segment labels painted above the active segment's sliding pill so gliding
		// rightward from an earlier sibling never occludes earlier labels.
		if !s.selected {
			el.ZIndex(1)
		}
	} else {
		if s.selected {
			if dark {
				if theme.IsGlassSurface() {
					el.Background(Alpha(theme.Hex(N0), 0.16)).Border(0.5, Alpha(theme.Hex(N0), 0.14))
				} else {
					el.Background(Alpha(ColorInput(), 0.3)).Border(1, ColorInput())
				}
			} else {
				el.Background(theme.Hex(N0)).Border(0.5, ColorSurfaceRim())
				ApplyShadows(el, ShadowXs())
			}
		} else {
			el.Border(0.5, ui.Transparent)
		}
	}

	if !s.disabled && s.onClick != nil {
		el.OnClick(s.onClick)
	}

	el.Children(func() {
		if useMatchedPill && s.selected {
			pill := ui.Box(c).Key("seg-pill:" + groupID).
				Absolute().
				Top(0).
				Right(0).
				Bottom(0).
				Left(0).
				ZIndex(-1).
				Radius(segR).
				PassThrough().
				Transition(WithMotion(c, TransitionMatchedIndicator("seg:"+groupID)))
			if dark {
				if theme.IsGlassSurface() {
					pill.Background(Alpha(theme.Hex(N0), 0.16)).Border(0.5, Alpha(theme.Hex(N0), 0.14))
				} else {
					pill.Background(Alpha(ColorInput(), 0.3)).Border(1, ColorInput())
				}
			} else {
				pill.Background(theme.Hex(N0)).Border(0.5, ColorSurfaceRim())
				ApplyShadows(pill, ShadowXs())
			}
		}
		if s.icon != "" {
			Icon(c, s.icon, iconSize, fg)
		}
		if s.label != "" {
			txt := ui.Text(c, s.label).
				Font(theme.UIFamily()).
				FontSize(fontSize).
				TextColor(fg)
			if compact {
				txt.FixedLineHeight(TextXSLine)
			}
			if equalWidth {
				txt.SingleLine()
			} else {
				txt.NoWrap()
			}
		}
	})

	return el
}

// segmentedTrackBg returns the track background for a Segmented control.
// In dark mode, ColorCard()/ColorPopover() and ColorMuted() are both #262626 (N800),
// so a Segmented inside a raised surface steps down to the recessed page surface
// (ColorBackground()) instead of disappearing into the card.
func segmentedTrackBg() ui.Color {
	if theme.Dark() && IsRaised() {
		return ColorBackground()
	}
	return ColorMuted()
}

// Segmented is a fluent builder for shadcn TabsList used as a segmented control.
type Segmented struct {
	id        string
	width     float32
	fillWidth bool
	compact   bool
	segments  []*Segment
}

// NewSegmented creates a segmented control container.
func NewSegmented(id string) *Segmented {
	return &Segmented{id: id}
}

func (sg *Segmented) Width(w float32) *Segmented    { sg.width = w; return sg }
func (sg *Segmented) FillWidth() *Segmented         { sg.fillWidth = true; return sg }
func (sg *Segmented) Compact() *Segmented           { sg.compact = true; return sg }
func (sg *Segmented) Add(seg *Segment) *Segmented   { sg.segments = append(sg.segments, seg); return sg }
func (sg *Segmented) Child(seg *Segment) *Segmented { return sg.Add(seg) }

// Render builds the Segmented track and all added segments.
func (sg *Segmented) Render(c *ui.Context) ui.Element {
	g := GeoOf()
	el := ui.Row(c)
	if sg.id != "" {
		el.Key(sg.id)
	}
	trackH, trackPad, trackR := g.SegH, g.SegPad, g.SegR
	if sg.compact {
		trackH, trackPad, trackR = SegSmH, SegSmPad, SegSmR
	}
	if theme.IsGlassSurface() {
		trackR = RadiusPill
	}
	el.Height(trackH).
		Padding(trackPad).
		Radius(trackR).
		Background(segmentedTrackBg()).
		AlignItems(ui.Center).
		Shrink(0)
	if theme.IsGlassSurface() {
		el.Border(0.5, ColorSurfaceRim())
	}
	equalWidth := sg.width > 0 || sg.fillWidth
	if sg.width > 0 {
		el.Width(sg.width)
	} else if sg.fillWidth {
		el.FillWidth()
	}
	el.Children(func() {
		for _, seg := range sg.segments {
			if seg != nil {
				seg.render(c, equalWidth, sg.id, sg.compact)
			}
		}
	})
	return el
}

// SegmentedOf builds a Segmented control from plain string labels, marking picked
// as selected and invoking onSelect(index) on clicks.
func SegmentedOf(c *ui.Context, id string, opts []string, picked int, onSelect func(int)) ui.Element {
	sg := NewSegmented(id)
	for i, label := range opts {
		idx := i
		seg := NewSegment(fmt.Sprintf("%s:%d", id, idx), label).Selected(idx == picked)
		if onSelect != nil {
			seg.OnClick(func() { onSelect(idx) })
		}
		sg.Add(seg)
	}
	return sg.Render(c)
}

// SegmentedCompactOf builds a compact 24pt Segmented control (TextXS=12pt, tight padding)
// sized to sit alongside ButtonXs inside 32pt single-height block headers.
func SegmentedCompactOf(c *ui.Context, id string, opts []string, picked int, onSelect func(int)) ui.Element {
	sg := NewSegmented(id).Compact()
	for i, label := range opts {
		idx := i
		seg := NewSegment(fmt.Sprintf("%s:%d", id, idx), label).Selected(idx == picked)
		if onSelect != nil {
			seg.OnClick(func() { onSelect(idx) })
		}
		sg.Add(seg)
	}
	return sg.Render(c)
}

// ---- Swatch ----

// Swatch renders a color picker tile (default 22x22, MenuRowR=8, 1px border / 2px ring when selected).
func Swatch(c *ui.Context, id string, fill ui.Color, size float32, selected bool, onClick func(), childFn func(c *ui.Context)) ui.Element {
	if size <= 0 {
		size = 22
	}
	g := GeoOf()
	el := ui.ButtonBase(c)
	if id != "" {
		el.Key(id)
	}
	el.Size(size, size).
		Shrink(0).
		Center().
		Radius(g.MenuRowR).
		Background(fill).
		Cursor(ui.CursorPointer).
		FocusRing(false).
		Transition(WithMotion(c, TransitionColors()))

	// Keep constant 1pt border width across unselected/selected states so toggling a swatch
	// causes 0pt layout reflow; paint the extra outer selection ring via ShadowRing.
	if selected {
		ringCol := ColorRing()
		ring := ShadowRing(ringCol, 1)
		el.Border(1, ringCol).Shadow(ring.X, ring.Y, ring.Blur, ring.Spread, ring.Color)
	} else {
		el.Border(1, ColorBorder())
	}
	if onClick != nil {
		el.OnClick(onClick)
	}
	if childFn != nil {
		el.Children(func() { childFn(c) })
	}
	return el
}

// ---- Slider ----

// SliderThumb is the thumb diameter in DIPs (16pt).
const SliderThumb float32 = 16

// SliderOption configures Slider behavior and appearance.
type SliderOption func(*sliderOpts)

type sliderOpts struct {
	mixed    bool
	disabled bool
	width    float32
	step     float32
	onChange func(float32)
}

func WithSliderMixed(on bool) SliderOption         { return func(o *sliderOpts) { o.mixed = on } }
func WithSliderDisabled(on bool) SliderOption      { return func(o *sliderOpts) { o.disabled = on } }
func WithSliderWidth(w float32) SliderOption       { return func(o *sliderOpts) { o.width = w } }
func WithSliderStep(step float32) SliderOption     { return func(o *sliderOpts) { o.step = step } }
func WithSliderOnChange(fn func(float32)) SliderOption {
	return func(o *sliderOpts) { o.onChange = fn }
}

// Slider renders shadcn's Slider for a normalized value in [0, 1]:
// 6pt muted track, primary filled range (hidden when mixed), 16pt background thumb
// with 1px primary border, ShadowSm, and a 4pt focus_ring halo on hover/drag.
func Slider(c *ui.Context, id string, value float32, opts ...SliderOption) ui.Element {
	var cfg sliderOpts
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if value < 0 {
		value = 0
	} else if value > 1 {
		value = 1
	}

	val64 := float64(value)
	sc := c
	if id != "" {
		sc = c.Key(id)
	}
	s := ui.SliderBase(sc, &val64, 0, 1).
		Height(SliderThumb).
		Padding(0, SliderThumb/2).
		FocusRing(false)

	if cfg.width > 0 {
		s.Width(cfg.width)
	} else {
		s.FillWidth()
	}
	if cfg.step > 0 {
		s.Step(float64(cfg.step))
	}
	if cfg.disabled {
		s.Disabled(true).DimDisabled(false).Opacity(0.5)
	} else {
		s.Cursor(ui.CursorPointer)
	}
	if !cfg.disabled && cfg.onChange != nil {
		s.OnChange(func() {
			v := float32(val64)
			if v < 0 {
				v = 0
			} else if v > 1 {
				v = 1
			}
			cfg.onChange(v)
		})
	}

	curVal := float32(val64)
	if curVal < 0 {
		curVal = 0
	} else if curVal > 1 {
		curVal = 1
	}
	hovered := !cfg.disabled && (s.Hovered() || s.Pressed() || s.Dragging())
	mixed := cfg.mixed
	trackCol := ColorMuted()
	rangeCol := ColorPrimary()
	thumbBg := ColorBackground()
	thumbBorder := ColorPrimary()
	haloCol := ColorFocusRing()
	thumbShadows := ShadowSm()

	s.Draw(func(p *ui.Painter, r ui.Rect) {
		const trackH float32 = 6
		cy := r.Y + r.H/2
		track := ui.Rect{X: r.X, Y: cy - trackH/2, W: r.W, H: trackH}
		p.Fill(track, trackCol, trackH/2)

		span := r.W - SliderThumb
		if span < 0 {
			span = 0
		}
		cx := r.X + SliderThumb/2 + span*curVal
		if !mixed && curVal > 0 {
			fillW := cx - r.X
			if fillW > r.W {
				fillW = r.W
			}
			if fillW > 0 {
				p.Fill(ui.Rect{X: r.X, Y: track.Y, W: fillW, H: trackH}, rangeCol, trackH/2)
			}
		}

		thumb := ui.Rect{X: cx - SliderThumb/2, Y: cy - SliderThumb/2, W: SliderThumb, H: SliderThumb}
		tr := SliderThumb / 2
		if hovered {
			p.Shadow(thumb, tr, 0, 0, 0, 4, haloCol)
		}
		for _, sh := range thumbShadows {
			p.Shadow(thumb, tr, sh.X, sh.Y, sh.Blur, sh.Spread, sh.Color)
		}
		p.Fill(thumb, thumbBg, tr)
		p.Stroke(thumb, thumbBorder, tr, 1)
	})

	return s
}

// TooltipBelow attaches a Mote-styled tooltip strictly BELOW anchor so controls near
// the top edge or macOS window traffic lights are never occluded by native window chrome.
// Visual tokens match Tooltip (TipPy=6, TipPx=12, TipR=10, TextXS=12, TextXSLine=16).
func TooltipBelow(c *ui.Context, anchor ui.Element, text string) {
	if c == nil || text == "" {
		return
	}
	anchor.Description(text)
	g := GeoOf()
	lines := strings.Split(text, "\n")
	ui.TooltipBase(c, anchor, func(tip ui.Element) {
		tip.AttachTo(anchor, ui.AnchorBottom, ui.AnchorTop).
			Margin(6, 0, 0, 0).
			MaxWidth(320).
			Padding(g.TipPy, g.TipPx).
			Radius(g.TipR).
			Background(ColorForeground()).
			TextColor(ColorBackground()).
			Font(theme.UIFamily()).
			FontSize(TextXS).
			FixedLineHeight(TextXSLine).
			Transition(WithMotion(c, TransitionOpacity()))
		ApplyShadows(tip, ShadowSm())
		tip.Children(func() {
			for _, line := range lines {
				ui.Text(c, line).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(TextXS).
					FixedLineHeight(TextXSLine).
					TextColor(ColorBackground())
			}
		})
	})
}
