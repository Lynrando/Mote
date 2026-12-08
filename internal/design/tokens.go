// Package design is a 1:1 pure-MyGo port of Mote's 12-module design system:
// shadcn/ui Nova Neutral colors + Vega geometry anchored on R=12 + affectUI's
// 5-level elevation shadow ladder, built solely on stdlib + github.com/egoist/mygo/ui
// + internal/theme + internal/assets.
package design

import (
	"math"
	"strings"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// Neutral ramp (Tailwind Neutral / shadcn Neutral theme, sRGB equivalents of OKLCH).
const (
	N0   uint32 = 0xffffff // white
	N50  uint32 = 0xfafafa // oklch(0.985 0 0)
	N100 uint32 = 0xf5f5f5 // oklch(0.97 0 0)
	N200 uint32 = 0xe5e5e5 // oklch(0.922 0 0)
	N300 uint32 = 0xd4d4d4
	N400 uint32 = 0xa1a1a1 // oklch(0.708 0 0)
	N500 uint32 = 0x737373 // oklch(0.556 0 0)
	N600 uint32 = 0x525252 // oklch(0.439 0 0)
	N700 uint32 = 0x404040 // oklch(0.371 0 0)
	N800 uint32 = 0x262626 // oklch(0.269 0 0)
	N900 uint32 = 0x171717 // oklch(0.205 0 0)
	N950 uint32 = 0x0a0a0a // oklch(0.145 0 0)
)

// Alpha scales c's alpha channel multiplicatively by a (clamped to [0, 1]),
// matching Tailwind's `c / a` and Mote's `alpha(h, a)`.
func Alpha(c ui.Color, a float32) ui.Color {
	if a <= 0 {
		c.A = 0
		return c
	}
	if a > 1 {
		a = 1
	}
	scaled := math.Round(float64(c.A) * float64(a))
	if scaled < 0 {
		scaled = 0
	} else if scaled > 255 {
		scaled = 255
	}
	c.A = uint8(scaled)
	return c
}

// Pick returns light (as literal sRGB) in light mode or dark in dark mode.
func Pick(light, dark uint32) ui.Color {
	if theme.Dark() {
		return theme.Hex(dark)
	}
	return theme.Hex(light)
}

// ---- Semantic colors (shadcn/ui Neutral theme with Mote dark elevation adjustment) ----

// ColorForeground returns body text, labels, and header text color (#0a0a0a / #fafafa).
func ColorForeground() ui.Color { return Pick(N950, N50) }

// ColorBackground returns the page surface color under everything (theme.BgBody()).
func ColorBackground() ui.Color { return theme.BgBody() }

// ColorPopover returns the floating surface color (#ffffff / #262626).
func ColorPopover() ui.Color { return Pick(N0, N800) }

// ColorCard returns the raised card surface color (#ffffff / #262626).
func ColorCard() ui.Color { return ColorPopover() }

// ColorPrimary returns primary action fill (#171717 / #e5e5e5).
func ColorPrimary() ui.Color { return Pick(N900, N200) }

// ColorPrimaryForeground returns ink on primary fills (#fafafa / #171717).
func ColorPrimaryForeground() ui.Color { return Pick(N50, N900) }

// ColorSecondary returns secondary fill (#f5f5f5 / #262626).
func ColorSecondary() ui.Color { return Pick(N100, N800) }

// ColorSecondaryForeground returns ink on secondary fills (#171717 / #fafafa).
func ColorSecondaryForeground() ui.Color { return Pick(N900, N50) }

// ColorMuted returns muted/selected surface fill (#f5f5f5 / #262626).
func ColorMuted() ui.Color { return Pick(N100, N800) }

// ColorMutedForeground returns captions, icons, and row numbers (#737373 / #a1a1a1).
func ColorMutedForeground() ui.Color { return Pick(N500, N400) }

// ColorPlaceholder returns input placeholder text color (same as ColorMutedForeground).
func ColorPlaceholder() ui.Color { return ColorMutedForeground() }

// ColorAccent returns hovered menu item fill and active ghost fill on dark raised surfaces (#f5f5f5 / #404040).
func ColorAccent() ui.Color { return Pick(N100, N700) }

// ColorAccentHover returns ghost hover fill on raised dark surfaces (white 6%); ColorAccent in light mode.
func ColorAccentHover() ui.Color {
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.06)
	}
	return ColorAccent()
}

// ColorAccentForeground returns text/icon ink on accent fills (#171717 / #fafafa).
func ColorAccentForeground() ui.Color { return Pick(N900, N50) }

// ColorDestructive returns destructive action ink/border (#e7000b / #ff6467).
func ColorDestructive() ui.Color { return Pick(0xe7000b, 0xff6467) }

// ColorDestructiveSoft returns destructive button/row fill (10% light / 20% dark).
func ColorDestructiveSoft() ui.Color {
	if theme.Dark() {
		return Alpha(ColorDestructive(), 0.2)
	}
	return Alpha(ColorDestructive(), 0.1)
}

// ColorDestructiveHover returns hovered destructive fill (20% light / 30% dark).
func ColorDestructiveHover() ui.Color {
	if theme.Dark() {
		return Alpha(ColorDestructive(), 0.3)
	}
	return Alpha(ColorDestructive(), 0.2)
}

// ColorSuccess returns semantic success text/icon ink (#16a34a / #4ade80).
func ColorSuccess() ui.Color { return Pick(0x16a34a, 0x4ade80) }

// ColorSuccessSoft returns soft tinted success badge/row fill (12% light / 18% dark).
func ColorSuccessSoft() ui.Color {
	if theme.Dark() {
		return Alpha(ColorSuccess(), 0.18)
	}
	return Alpha(ColorSuccess(), 0.12)
}

// ColorWarning returns readable amber warning text ink (#b45309 / #fcd34d).
func ColorWarning() ui.Color { return Pick(0xb45309, 0xfcd34d) }

// ColorWarningIcon returns warm amber warning icon/dot ink (#d97706 / #fbbf24).
func ColorWarningIcon() ui.Color { return Pick(0xd97706, 0xfbbf24) }

// ColorWarningSoft returns soft tinted amber warning fill (12% light / 16% dark).
func ColorWarningSoft() ui.Color {
	if theme.Dark() {
		return Alpha(theme.Hex(0xfbbf24), 0.16)
	}
	return Alpha(theme.Hex(0xf59e0b), 0.12)
}

// ColorCommentAmberStroke returns the active comment highlight border/underline stroke (#ca8a04 / #eab308).
func ColorCommentAmberStroke() ui.Color { return Pick(0xca8a04, 0xeab308) }

// ColorCommentAmberFill returns Mote's unified translucent warm amber highlight fill for open comments
// (soft at rest, vivid when active; blends cleanly over Light/Dark Apple Glass and Crafted Minimal canvases).
// Light: rgba(255, 212, 0, 0.18) rest / rgba(255, 212, 0, 0.32) active.
// Dark:  rgba(255, 204, 0, 0.22) rest / rgba(255, 204, 0, 0.32) active.
func ColorCommentAmberFill(active bool) ui.Color {
	if theme.Dark() {
		if active {
			return theme.RGBF(255, 204, 0, 0.32)
		}
		return theme.RGBF(255, 204, 0, 0.22)
	}
	if active {
		return theme.RGBF(255, 212, 0, 0.32)
	}
	return theme.RGBF(255, 212, 0, 0.18)
}

// ColorBorder returns hairline divider and border color (#e5e5e5 / white 10%).
func ColorBorder() ui.Color {
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.10)
	}
	return theme.Hex(N200)
}

// ColorInput returns form control border color (#e5e5e5 / white 15%).
func ColorInput() ui.Color {
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.15)
	}
	return theme.Hex(N200)
}

// ColorRing returns keyboard focus ring and selection outline color (#a1a1a1 / #737373).
func ColorRing() ui.Color { return Pick(N400, N500) }

// ColorField returns form field background (#ffffff in light, input/30 in dark).
func ColorField() ui.Color {
	if theme.Dark() {
		return Alpha(ColorInput(), 0.30)
	}
	return theme.Hex(N0)
}

// ColorFieldHover returns hovered select/outline field background (input/50 in dark, ColorField in light).
func ColorFieldHover() ui.Color {
	if theme.Dark() {
		return Alpha(ColorInput(), 0.50)
	}
	return ColorField()
}

// ColorMutedHalf returns muted/50 (hovered table row / dark ghost button hover).
func ColorMutedHalf() ui.Color { return Alpha(ColorMuted(), 0.5) }

// ColorPrimaryHover returns primary/80 (hovered primary button).
func ColorPrimaryHover() ui.Color { return Alpha(ColorPrimary(), 0.8) }

// ColorSecondaryHover returns secondary mixed 5% toward foreground.
func ColorSecondaryHover() ui.Color {
	s := ColorSecondary()
	f := ColorForeground()
	blend := func(a, b uint8) uint8 {
		return uint8(math.Round(float64(a)*0.95 + float64(b)*0.05))
	}
	return ui.Color{
		R: blend(s.R, f.R),
		G: blend(s.G, f.G),
		B: blend(s.B, f.B),
		A: s.A,
	}
}

// ColorFocusRing returns ring/50 (focus halo around focused fields and hovered slider thumbs).
func ColorFocusRing() ui.Color { return Alpha(ColorRing(), 0.5) }

// ColorSwitchOff returns an off switch track fill (input in light, input/80 in dark).
func ColorSwitchOff() ui.Color {
	if theme.Dark() {
		return Alpha(ColorInput(), 0.8)
	}
	return ColorInput()
}

// ColorDisabled returns muted-foreground/50 for disabled control text.
func ColorDisabled() ui.Color { return Alpha(ColorMutedForeground(), 0.5) }

// ColorOverlay returns dialog backdrop veil (black/10 in both schemes).
func ColorOverlay() ui.Color { return theme.RGBF(0, 0, 0, 0.1) }

// ---- Option chip colors (single/multi-select tags) ----

// Chip defines a single option tag color pair in light and dark schemes:
// Tailwind 200 fill + 800 text in light, 950 at DarkFillAlpha + 400/500 text in dark.
type Chip struct {
	LightFill     uint32
	LightText     uint32
	DarkFill      uint32
	DarkFillAlpha float32
	DarkText      uint32
}

var (
	ChipBlue   = Chip{0xbedbff, 0x193cb8, 0x162456, 0.6, 0x8ec5ff}
	ChipLime   = Chip{0xd8f999, 0x3c6300, 0x192e03, 0.6, 0x7ccf00}
	ChipYellow = Chip{0xfff085, 0x894b00, 0x432004, 0.6, 0xf0b100}
	ChipOrange = Chip{0xffd6a7, 0x9f2d00, 0x441306, 0.6, 0xff6900}
	ChipRose   = Chip{0xffccd3, 0xa50036, 0x4d0218, 0.6, 0xff637e}
	ChipPink   = Chip{0xfccee8, 0xa3004c, 0x510424, 0.6, 0xfb64b6}
	ChipPurple = Chip{0xe9d4ff, 0x6e11b0, 0x3c0366, 0.6, 0xc27aff}
	ChipCyan   = Chip{0xa2f4fd, 0x005f78, 0x053345, 0.6, 0x00d3f2}
	ChipSky    = Chip{0xb8e6fe, 0x00598a, 0x052f4a, 0.6, 0x00bcff}

	// ChipAll holds the 9 option colors in canonical Mote order.
	ChipAll = [9]Chip{
		ChipBlue, ChipLime, ChipYellow, ChipOrange, ChipRose,
		ChipPink, ChipPurple, ChipCyan, ChipSky,
	}
)

// ChipColors returns the (fill, text) colors for option index i (0..8),
// falling back to ChipNeutral for out-of-range indices.
func ChipColors(i int) (fill, text ui.Color) {
	if i < 0 || i >= len(ChipAll) {
		return ChipNeutral()
	}
	c := ChipAll[i]
	if theme.Dark() {
		return Alpha(theme.Hex(c.DarkFill), c.DarkFillAlpha), theme.Hex(c.DarkText)
	}
	return theme.Hex(c.LightFill), theme.Hex(c.LightText)
}

// ChipNeutral returns the neutral grey option (fill, text) pair.
// In light mode text is #6b6b6b (slightly darker than muted-foreground for >=4.5:1 on secondary).
func ChipNeutral() (fill, text ui.Color) {
	if theme.Dark() {
		return ColorSecondary(), ColorMutedForeground()
	}
	return ColorSecondary(), theme.Hex(0x6b6b6b)
}

// ---- Standard menu widths, radii, and type scale ----

const (
	// Menu widths matching shadcn w-56 / w-64 / w-72.
	MenuWSM float32 = 224
	MenuWMD float32 = 256
	MenuWLG float32 = 288

	// RadiusPill rounds badges and switches to full capsules.
	RadiusPill float32 = 999

	// Chrome 4-step type scale in DIPs/pt:
	//   TextXXS     (11pt) — micro badges, meta timestamps, compact hints
	//   TextXS      (12pt) — captions, menu labels, shortcuts, compact controls (Tailwind text-xs)
	//   TextCompact (13pt) — secondary labels, code/mono body, inputs, toasts
	//   TextSM      (14pt) — primary UI body, buttons, menu rows (Tailwind text-sm)
	TextSM          float32 = 14
	TextSMLine      float32 = 20
	TextCompact     float32 = 13
	TextCompactLine float32 = 18
	TextXS          float32 = 12
	TextXSLine      float32 = 16
	TextXXS         float32 = 11
	TextXXSLine     float32 = 14

	// R is the base corner radius from which every component radius steps off.
	R float32 = 12

	// PageInset is the horizontal/bottom margin of a page surface under the 54pt header (HeaderH).
	PageInset float32 = 8
)

// Geo holds every Vega geometry dimension in DIPs/pt.
type Geo struct {
	Text   float32
	TextXS float32

	ButtonH   float32
	ButtonR   float32
	ButtonPx  float32
	ButtonSmH float32

	FieldH   float32
	FieldR   float32
	FieldSmH float32
	FieldSmR float32
	FieldPx  float32

	AreaR   float32
	AreaPad float32

	MenuR      float32
	MenuPad    float32
	MenuRowH   float32
	MenuRowR   float32
	MenuRowPx  float32
	MenuGap    float32
	RuleInset  float32
	SidebarGap float32

	PopoverPad float32
	PopoverGap float32
	PanelGap   float32
	LabelGap   float32
	SectionGap float32

	DialogR   float32
	DialogPad float32
	DialogGap float32

	BadgeH  float32
	BadgeR  float32
	BadgePx float32

	Checkbox  float32
	CheckboxR float32
	SwitchW   float32
	SwitchH   float32
	Thumb     float32

	ToolH float32
	ToolR float32

	SegH   float32
	SegPad float32
	SegR   float32

	TableHead float32
	RowShort  float32
	RowMedium float32
	CellPx    float32
	FrameR    float32
	CardR     float32
	ItemH     float32
	ItemPx    float32
	ItemPy    float32

	ToastR  float32
	ToastPx float32
	ToastPy float32
	TipR    float32
	TipPx   float32
	TipPy   float32

	AddRowH float32
	FooterH float32
	GroupH  float32
}

// G is Mote's exact Vega geometry table anchored on R = 12.
var G = Geo{
	Text:   TextSM,
	TextXS: TextXS,

	ButtonH:   36,
	ButtonR:   R - 2,
	ButtonPx:  10,
	ButtonSmH: 32,

	FieldH:   36,
	FieldR:   R - 2,
	FieldSmH: 32,
	FieldSmR: R - 2,
	FieldPx:  10,

	AreaR:   R - 2,
	AreaPad: 10,

	MenuR:      R - 2,
	MenuPad:    4,
	MenuRowH:   32,
	MenuRowR:   R - 4,
	MenuRowPx:  8,
	MenuGap:    8,
	RuleInset:  12,
	SidebarGap: 1,

	PopoverPad: 16,
	PopoverGap: 16,
	PanelGap:   8,
	LabelGap:   8,
	SectionGap: 32,

	DialogR:   R + 4,
	DialogPad: 24,
	DialogGap: 24,

	BadgeH:  24,
	BadgeR:  RadiusPill,
	BadgePx: 9,

	Checkbox:  16,
	CheckboxR: 4,
	SwitchW:   32,
	SwitchH:   18.4,
	Thumb:     16,

	ToolH: 28,
	ToolR: R - 2,

	SegH:   36,
	SegPad: 3,
	SegR:   R,

	TableHead: 40,
	RowShort:  36,
	RowMedium: 44,
	CellPx:    8,
	FrameR:    R + 4,
	CardR:     R + 4,
	ItemH:     48,
	ItemPx:    16,
	ItemPy:    14,

	ToastR:  R + 8,
	ToastPx: 16,
	ToastPy: 16,
	TipR:    R - 2,
	TipPx:   12,
	TipPy:   6,

	AddRowH: 36,
	FooterH: 40,
	GroupH:  36,
}

// GeoOf returns the active geometry table.
func GeoOf() Geo { return G }

// ---- affectUI 5-level elevation shadow ladder ----

// ShadowSpec describes a single box shadow layer.
type ShadowSpec struct {
	X      float32
	Y      float32
	Blur   float32
	Spread float32
	Color  ui.Color
}

// ApplyShadows applies every shadow layer in specs to el in order.
func ApplyShadows(el ui.Element, specs []ShadowSpec) ui.Element {
	for _, s := range specs {
		el.Shadow(s.X, s.Y, s.Blur, s.Spread, s.Color)
	}
	return el
}

func dropShadowFor(dark bool, a, y, blur, spread float32) ShadowSpec {
	if dark {
		a *= 3
		if a > 0.6 {
			a = 0.6
		}
	}
	return ShadowSpec{
		X:      0,
		Y:      y,
		Blur:   blur,
		Spread: spread,
		Color:  theme.RGBF(0, 0, 0, a),
	}
}

func sideShadowFor(dark bool, a, x, blur, spread float32) ShadowSpec {
	d := dropShadowFor(dark, a, 0, blur, spread)
	d.X = x
	return d
}

func shadowLayer(c ui.Color, y, blur, spread float32) ShadowSpec {
	return ShadowSpec{X: 0, Y: y, Blur: blur, Spread: spread, Color: c}
}

// Pre-allocated read-only shadow spec slices shared across frames to avoid
// per-call slice allocations. Callers must treat returned slices as immutable.
var (
	shadowPlaneLight = []ShadowSpec{
		dropShadowFor(false, 0.012, 0, 1, 0),
		sideShadowFor(false, 0.014, -1, 6, 0),
	}
	shadowPlaneDark = []ShadowSpec{
		dropShadowFor(true, 0.012, 0, 1, 0),
		sideShadowFor(true, 0.014, -1, 6, 0),
	}
	shadowSmLight = []ShadowSpec{
		dropShadowFor(false, 0.1, 1, 3, 0),
		dropShadowFor(false, 0.1, 1, 2, -1),
	}
	shadowRestLight = []ShadowSpec{dropShadowFor(false, 0.05, 1, 2, 0)}
	shadowRestDark  = []ShadowSpec{dropShadowFor(true, 0.05, 1, 2, 0)}
	shadowFrameDark = []ShadowSpec{
		ShadowRing(theme.RGBF(255, 255, 255, 0.12), 0.5),
		shadowLayer(theme.RGBF(0, 0, 0, 0.4), 1, 2, 0),
	}
	shadowFrameLight = []ShadowSpec{
		ShadowRing(theme.RGBF(0, 0, 0, 0.10), 0.5),
		shadowLayer(theme.RGBF(0, 0, 0, 0.1), 1, 1, -1),
		shadowLayer(theme.RGBF(0, 0, 0, 0.05), 1, 2, 0),
	}
	shadowSheetLight = []ShadowSpec{dropShadowFor(false, 0.035, 8, 22, -2)}
	shadowSheetDark  = []ShadowSpec{dropShadowFor(true, 0.035, 8, 22, -2)}
	shadowToastDark  = []ShadowSpec{
		ShadowRing(theme.RGBF(255, 255, 255, 0.14), 0.5),
		shadowLayer(theme.RGBF(0, 0, 0, 0.42), 4, 12, -2),
		shadowLayer(theme.RGBF(0, 0, 0, 0.25), 1, 3, 0),
	}
	shadowToastLight = []ShadowSpec{
		ShadowRing(theme.RGBF(0, 0, 0, 0.08), 0.5),
		shadowLayer(theme.RGBF(0, 0, 0, 0.10), 4, 12, -2),
		shadowLayer(theme.RGBF(0, 0, 0, 0.06), 1, 3, 0),
	}
	shadowPopoverDark = []ShadowSpec{
		ShadowRing(theme.RGBF(255, 255, 255, 0.14), 0.5),
		shadowLayer(theme.RGBF(0, 0, 0, 0.6), 12, 32, -8),
	}
	shadowPopoverLight = []ShadowSpec{
		ShadowRing(theme.RGBF(0, 0, 0, 0.08), 0.5),
		shadowLayer(theme.RGBF(0, 0, 0, 0.14), 8, 24, -6),
		shadowLayer(theme.RGBF(0, 0, 0, 0.06), 2, 6, -2),
	}
	shadowDialogDark = []ShadowSpec{
		ShadowRing(theme.RGBF(255, 255, 255, 0.14), 0.5),
		shadowLayer(theme.RGBF(0, 0, 0, 0.6), 24, 48, -12),
	}
	shadowDialogLight = []ShadowSpec{
		ShadowRing(theme.RGBF(0, 0, 0, 0.08), 0.5),
		shadowLayer(theme.RGBF(0, 0, 0, 0.18), 24, 48, -12),
		shadowLayer(theme.RGBF(0, 0, 0, 0.06), 4, 12, -4),
	}
	shadowIslandGlassDark = []ShadowSpec{
		shadowLayer(theme.RGBF(0, 0, 0, 0.48), 10, 28, -10),
	}
	shadowIslandGlassLight = []ShadowSpec{
		shadowLayer(theme.RGBF(15, 25, 45, 0.07), 0, 1, 0),
		shadowLayer(theme.RGBF(15, 25, 45, 0.10), 8, 24, -10),
	}
	shadowGlassPillDark = []ShadowSpec{
		shadowLayer(theme.RGBF(0, 0, 0, 0.34), 4, 14, -4),
	}
	shadowGlassPillLight = []ShadowSpec{
		shadowLayer(theme.RGBF(15, 25, 45, 0.055), 0, 1, 0),
		shadowLayer(theme.RGBF(15, 25, 45, 0.085), 4, 14, -4),
	}
	shadowCardRestMinDark = []ShadowSpec{
		shadowLayer(theme.RGBF(0, 0, 0, 0.34), 1, 3, 0),
	}
	shadowCardRestMinLight = []ShadowSpec{
		shadowLayer(theme.RGBF(24, 24, 27, 0.045), 1, 2, 0),
	}
	shadowCardRestGlassDark = []ShadowSpec{
		shadowLayer(theme.RGBF(0, 0, 0, 0.44), 4, 14, -4),
	}
	shadowCardRestGlassLight = []ShadowSpec{
		shadowLayer(theme.RGBF(15, 25, 45, 0.045), 1, 2, 0),
		shadowLayer(theme.RGBF(15, 25, 45, 0.065), 6, 16, -4),
	}
	shadowCardHoverMinDark = []ShadowSpec{
		ShadowRing(Alpha(theme.Hex(N0), 0.20), 1),
		ShadowRing(Alpha(theme.Hex(N0), 0.05), 4),
		shadowLayer(theme.RGBF(0, 0, 0, 0.48), 10, 26, -8),
	}
	shadowCardHoverMinLight = []ShadowSpec{
		ShadowRing(Alpha(theme.Hex(0x18181b), 0.16), 1),
		ShadowRing(Alpha(theme.Hex(0x18181b), 0.04), 4),
		shadowLayer(theme.RGBF(0, 0, 0, 0.10), 10, 24, -8),
	}
	shadowCardHoverGlassDark = []ShadowSpec{
		ShadowRing(Alpha(theme.Hex(0x409cff), 0.52), 1.5),
		ShadowRing(Alpha(theme.Hex(0x409cff), 0.14), 4.5),
		shadowLayer(theme.RGBF(0, 0, 0, 0.48), 14, 34, -8),
	}
	shadowCardHoverGlassLight = []ShadowSpec{
		ShadowRing(Alpha(theme.Hex(0x007aff), 0.34), 1.5),
		ShadowRing(Alpha(theme.Hex(0x007aff), 0.09), 4.5),
		shadowLayer(theme.RGBF(15, 25, 45, 0.15), 14, 32, -8),
	}
	shadowStickyLight = []ShadowSpec{
		sideShadowFor(false, 0.1, 1, 3, 0),
		sideShadowFor(false, 0.1, 1, 2, -1),
	}
	shadowStickyDark = []ShadowSpec{
		sideShadowFor(true, 0.1, 1, 3, 0),
		sideShadowFor(true, 0.1, 1, 2, -1),
	}
)

// ShadowRing returns an affectUI crisp ring shadow of color c and spread width w.
func ShadowRing(c ui.Color, w float32) ShadowSpec {
	return shadowLayer(c, 0, 0, w)
}

// ShadowPlane is Level 0: the note plane's faint leftward shade over the sidebar.
// Callers must treat the returned slice as read-only.
func ShadowPlane() []ShadowSpec {
	if theme.Dark() {
		return shadowPlaneDark
	}
	return shadowPlaneLight
}

// ShadowXs is Level 1 shadow-xs for fields and outline buttons (omitted in dark mode).
// Callers must treat the returned slice as read-only.
func ShadowXs() []ShadowSpec {
	if theme.Dark() {
		return nil
	}
	return shadowRestLight
}

// ShadowSm is Level 1 shadow-sm for active segmented items and slider thumbs (omitted in dark mode).
// Callers must treat the returned slice as read-only.
func ShadowSm() []ShadowSpec {
	if theme.Dark() {
		return nil
	}
	return shadowSmLight
}

// ShadowRest is Level 1 shadow-xs kept in both schemes on opaque resting surfaces.
// Callers must treat the returned slice as read-only.
func ShadowRest() []ShadowSpec {
	if theme.Dark() {
		return shadowRestDark
	}
	return shadowRestLight
}

// ShadowFrame is Level 1 card edge: 0.5pt ring + subtle 1-2pt drop.
// Callers must treat the returned slice as read-only.
func ShadowFrame() []ShadowSpec {
	if theme.Dark() {
		return shadowFrameDark
	}
	return shadowFrameLight
}

// ShadowSheet is Level 1 loose sheet shadow for document cards and full-pane sheets.
// Callers must treat the returned slice as read-only.
func ShadowSheet() []ShadowSpec {
	if theme.Dark() {
		return shadowSheetDark
	}
	return shadowSheetLight
}

// ShadowToast is Level 2 transient lift for toasts, dragged items, and hovered inline buttons.
// Callers must treat the returned slice as read-only.
func ShadowToast() []ShadowSpec {
	if theme.Dark() {
		return shadowToastDark
	}
	return shadowToastLight
}

// ShadowPopover is Level 3 floating elevation for menus, popovers, and toolbars.
// Callers must treat the returned slice as read-only.
func ShadowPopover() []ShadowSpec {
	if theme.Dark() {
		return shadowPopoverDark
	}
	return shadowPopoverLight
}

// ShadowDialog is Level 4 modal elevation over a dimmed backdrop.
// Callers must treat the returned slice as read-only.
func ShadowDialog() []ShadowSpec {
	if theme.Dark() {
		return shadowDialogDark
	}
	return shadowDialogLight
}

// InnerRadius enforces the global Concentric Radius Law:
// R_inner = max(4, R_outer - pad).
func InnerRadius(outer, pad float32) float32 {
	r := outer - pad
	if r < 4 {
		return 4
	}
	return r
}

// SurfaceRadiusCard returns the card corner radius for the active surface preset
// (16pt in Apple Glass, 12pt in Crafted Minimal).
func SurfaceRadiusCard() float32 {
	if theme.IsMinimalSurface() {
		return 12
	}
	return 16
}

// SurfaceRadiusPopover returns the floating popover/menu/toolbar outer radius
// (14pt in Apple Glass, 12pt in Crafted Minimal).
func SurfaceRadiusPopover() float32 {
	if theme.IsMinimalSurface() {
		return 12
	}
	return 14
}

// SurfaceRadiusControl returns the standard nested control radius inside a 4pt-padded surface.
func SurfaceRadiusControl() float32 {
	return InnerRadius(SurfaceRadiusPopover(), MenuPad)
}

// SurfaceRadiusBlock returns the canonical corner radius for Tier 2/3 document blocks
// (callout, codeBlock, mermaid, blockMath, table, moteImage, moteAttachment, default):
// 12pt in Apple Glass, 10pt in Crafted Minimal.
func SurfaceRadiusBlock() float32 {
	if theme.IsMinimalSurface() {
		return 10
	}
	return 12
}

// SurfaceHeaderBottom returns the Y offset where the main window topbar ends:
// 64pt in Apple Glass (10pt outer island padding + 54pt HeaderH),
// 54pt in Crafted Minimal (0pt outer padding + 54pt HeaderH).
func SurfaceHeaderBottom() float32 {
	if theme.IsMinimalSurface() {
		return 54
	}
	return 64
}

// SurfaceToastTop returns the surface-aware top Y coordinate of the front toast card
// so neither the card nor its 6pt close-button overhang overlaps the topbar:
// 74pt in Apple Glass (overhang starts at 68pt > 64pt),
// 64pt in Crafted Minimal (overhang starts at 58pt > 54pt).
func SurfaceToastTop() float32 {
	return SurfaceHeaderBottom() + 10
}

// ColorBrandAccent returns Mote's surface-aware primary brand accent
// (#007aff / #409cff in Apple Glass; #18181b / #f1f1f3 in Crafted Minimal).
func ColorBrandAccent() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0x18181b, 0xf1f1f3)
	}
	return Pick(0x007aff, 0x409cff)
}

// ColorBrandAccentSoft returns the soft tinted fill paired with ColorBrandAccent.
func ColorBrandAccentSoft() ui.Color {
	if theme.IsMinimalSurface() {
		if theme.Dark() {
			return Alpha(theme.Hex(N0), 0.09)
		}
		return Alpha(theme.Hex(0x18181b), 0.065)
	}
	if theme.Dark() {
		return Alpha(theme.Hex(0x409cff), 0.20)
	}
	return Alpha(theme.Hex(0x007aff), 0.11)
}

// ColorBrandAccentHover returns the hover fill for ColorBrandAccent.
func ColorBrandAccentHover() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0x27272a, 0xe4e4e7)
	}
	return Pick(0x0066d6, 0x5cacff)
}

// ColorBrandAccentForeground returns readable ink over ColorBrandAccent.
func ColorBrandAccentForeground() ui.Color {
	if theme.IsMinimalSurface() && theme.Dark() {
		return theme.Hex(0x141416)
	}
	return theme.Hex(N0)
}

// ColorSurfaceWindowBackdrop returns the outer window stage backdrop behind the two floating
// glass islands in Apple Glass, or the warm stone paper backdrop in Crafted Minimal.
func ColorSurfaceWindowBackdrop() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0xf7f7f5, 0x141416)
	}
	return Pick(0xdce5f1, 0x0d111a)
}

// ColorSurfaceIslandSidebar returns the floating frosted sky-glass sidebar island fill in Apple Glass,
// or the warm stone flat sidebar fill in Crafted Minimal.
func ColorSurfaceIslandSidebar() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0xf7f7f5, 0x141416)
	}
	if theme.Dark() {
		return theme.RGBF(28, 39, 64, 0.72)
	}
	return theme.RGBF(236, 243, 253, 0.62)
}

// ColorSurfaceIslandCanvas returns the floating glass workspace canvas fill in Apple Glass,
// or pure paper in Crafted Minimal.
func ColorSurfaceIslandCanvas() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0xffffff, 0x19191b)
	}
	if theme.Dark() {
		return theme.RGBF(21, 25, 35, 0.90)
	}
	return theme.RGBF(253, 254, 255, 0.91)
}

// ColorSurfaceIslandRim returns the crisp specular edge border for floating glass islands.
func ColorSurfaceIslandRim() ui.Color {
	if theme.IsMinimalSurface() {
		return ColorSurfaceRim()
	}
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.14)
	}
	return theme.RGBF(255, 255, 255, 0.90)
}

// ColorSurfaceGlassPill returns the floating glass pill fill used by Apple Glass breadcrumbs,
// search bars, and icon tool capsules.
func ColorSurfaceGlassPill() ui.Color {
	if theme.IsMinimalSurface() {
		return ColorSurfaceSubtle()
	}
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.10)
	}
	return theme.RGBF(255, 255, 255, 0.82)
}

// ShadowIsland returns the atmospheric elevation shadow for floating Apple Glass islands.
// Callers must treat the returned slice as read-only.
func ShadowIsland() []ShadowSpec {
	if theme.IsMinimalSurface() {
		return nil
	}
	if theme.Dark() {
		return shadowIslandGlassDark
	}
	return shadowIslandGlassLight
}

// ShadowGlassPill returns the soft elevation shadow for floating Apple Glass pill controls.
// Callers must treat the returned slice as read-only.
func ShadowGlassPill() []ShadowSpec {
	if theme.IsMinimalSurface() {
		return nil
	}
	if theme.Dark() {
		return shadowGlassPillDark
	}
	return shadowGlassPillLight
}

// ColorSurfaceSidebar returns the sidebar fill for the active surface preset
// (cool atmospheric glass tint in Apple Glass; warm off-white #f7f7f5 / #141416 in Crafted Minimal).
func ColorSurfaceSidebar() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0xf7f7f5, 0x141416)
	}
	if theme.Dark() {
		return theme.RGBF(17, 22, 32, 0.88)
	}
	return theme.RGBF(232, 238, 246, 0.92)
}

// ColorSidebarActivePill returns the selected navigation row fill in the sidebar:
// elevated crisp white pill in Apple Glass Light, frosted highlight in Glass Dark,
// and understated stone wash in Crafted Minimal.
func ColorSidebarActivePill() ui.Color {
	if theme.IsMinimalSurface() {
		if theme.Dark() {
			return Alpha(theme.Hex(N0), 0.09)
		}
		return Alpha(theme.Hex(0x18181b), 0.068)
	}
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.14)
	}
	return theme.Hex(N0)
}

// ColorSurfaceCanvas returns the main workspace/document paper background.
func ColorSurfaceCanvas() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0xffffff, 0x19191b)
	}
	if theme.Dark() {
		return theme.Hex(0x161a24)
	}
	return theme.Hex(0xffffff)
}

// ColorSurfaceHomeCanvas returns the Home gallery backdrop: soft cool glass mist in Apple Glass
// so pure-white floating glass cards pop with clear figure-ground depth, and pure editorial paper
// in Crafted Minimal.
func ColorSurfaceHomeCanvas() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0xffffff, 0x19191b)
	}
	return Pick(0xf4f7fb, 0x131722)
}

// ColorSurfaceCard returns the elevated card fill for the active surface preset:
// crisp white / cool slate-indigo glass in Apple Glass, and neutral card paper in Crafted Minimal.
func ColorSurfaceCard() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0xffffff, 0x1f1f22)
	}
	if theme.Dark() {
		return theme.Hex(0x202636)
	}
	return theme.Hex(0xffffff)
}

// ColorCardBorder returns a crisp resting card border calibrated for both surface presets
// so cards never dissolve invisibly into the canvas.
func ColorCardBorder() ui.Color {
	if theme.IsMinimalSurface() {
		if theme.Dark() {
			return Alpha(theme.Hex(N0), 0.09)
		}
		return Alpha(theme.Hex(0x18181b), 0.085)
	}
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.12)
	}
	return theme.RGBF(15, 25, 45, 0.06)
}

// ShadowCardRest returns the resting elevation shadow for gallery cards.
// Callers must treat the returned slice as read-only.
func ShadowCardRest() []ShadowSpec {
	if theme.IsMinimalSurface() {
		if theme.Dark() {
			return shadowCardRestMinDark
		}
		return shadowCardRestMinLight
	}
	if theme.Dark() {
		return shadowCardRestGlassDark
	}
	return shadowCardRestGlassLight
}

// ColorSurfaceSubtle returns a calm recessed fill for chips, inputs, and subtle callouts.
func ColorSurfaceSubtle() ui.Color {
	if theme.IsMinimalSurface() {
		return Pick(0xf4f4f2, 0x252529)
	}
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.055)
	}
	return theme.RGBF(15, 25, 45, 0.042)
}

// ColorSurfaceRecessedOnRaised returns a subtle contrasting fill for stat tiles, shortcut groups,
// thumbnail frames, and count pills placed inside raised popovers, dialogs, and drawers.
// In Dark mode it lifts gently over #262626 (white 6.5%) so nested surfaces never collapse 1.00:1.
func ColorSurfaceRecessedOnRaised() ui.Color {
	if theme.Dark() {
		return theme.RGBF(255, 255, 255, 0.065)
	}
	return ColorSurfaceSubtle()
}

// ColorSurfaceRim returns the subtle 1px specular rim in Apple Glass or crisp hairline border in Minimal.
func ColorSurfaceRim() ui.Color {
	if theme.IsMinimalSurface() {
		if theme.Dark() {
			return Alpha(theme.Hex(N0), 0.08)
		}
		return Alpha(theme.Hex(0x18181b), 0.08)
	}
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.13)
	}
	return theme.RGBF(15, 25, 45, 0.08)
}

// ColorWashSubtle returns an ultra-subtle translucent wash fill (foreground 4%)
// for empty structured equation bars and subtle surface placeholders.
func ColorWashSubtle() ui.Color {
	return Alpha(ColorForeground(), 0.04)
}

// ColorWashHover returns the subtle translucent hover fill for ghost controls sitting on the sidebar wash.
func ColorWashHover() ui.Color {
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.075)
	}
	return theme.RGBF(15, 25, 45, 0.055)
}

// ColorWashActive returns the active/selected fill for ghost controls sitting on the sidebar wash.
func ColorWashActive() ui.Color {
	if theme.Dark() {
		return Alpha(theme.Hex(N0), 0.13)
	}
	return theme.RGBF(15, 25, 45, 0.09)
}

// ShadowCardHover returns the 360-degree uninterrupted hover ring & lift shadow for gallery cards.
// Callers must treat the returned slice as read-only.
func ShadowCardHover() []ShadowSpec {
	if theme.IsMinimalSurface() {
		if theme.Dark() {
			return shadowCardHoverMinDark
		}
		return shadowCardHoverMinLight
	}
	if theme.Dark() {
		return shadowCardHoverGlassDark
	}
	return shadowCardHoverGlassLight
}

// TagHueCycle lists the chromatic semantic hues used for automatic #tag coloring.
var TagHueCycle = []string{
	"blue",
	"emerald",
	"amber",
	"purple",
	"rose",
	"teal",
	"orange",
	"indigo",
}

// SemanticTagColors returns (bg, fg, dot) colors for semantic tag color keys
// ("blue", "green"/"emerald", "teal"/"cyan", "amber", "orange", "purple"/"violet",
// "indigo", "rose"/"red", "pink", "gray"/"slate") with WCAG-legible Light/Dark contrast.
func SemanticTagColors(name string) (bg, fg, dot ui.Color) {
	dark := theme.Dark()
	switch name {
	case "blue":
		if dark {
			return Alpha(theme.Hex(0x409cff), 0.20), theme.Hex(0x7cc0ff), theme.Hex(0x409cff)
		}
		return Alpha(theme.Hex(0x007aff), 0.12), theme.Hex(0x0066d6), theme.Hex(0x007aff)
	case "green", "emerald":
		if dark {
			return Alpha(theme.Hex(0x34d399), 0.18), theme.Hex(0x6ee7b7), theme.Hex(0x34d399)
		}
		return Alpha(theme.Hex(0x10b981), 0.12), theme.Hex(0x047857), theme.Hex(0x10b981)
	case "teal", "cyan":
		if dark {
			return Alpha(theme.Hex(0x2dd4bf), 0.18), theme.Hex(0x5eead4), theme.Hex(0x2dd4bf)
		}
		return Alpha(theme.Hex(0x0d9488), 0.12), theme.Hex(0x0f766e), theme.Hex(0x0d9488)
	case "amber":
		if dark {
			return Alpha(theme.Hex(0xfbbf24), 0.18), theme.Hex(0xfcd34d), theme.Hex(0xfbbf24)
		}
		return Alpha(theme.Hex(0xf59e0b), 0.13), theme.Hex(0xb45309), theme.Hex(0xf59e0b)
	case "orange":
		if dark {
			return Alpha(theme.Hex(0xfb923c), 0.19), theme.Hex(0xfdba74), theme.Hex(0xfb923c)
		}
		return Alpha(theme.Hex(0xf97316), 0.13), theme.Hex(0xc2410c), theme.Hex(0xf97316)
	case "purple", "violet":
		if dark {
			return Alpha(theme.Hex(0xa78bfa), 0.20), theme.Hex(0xc4b5fd), theme.Hex(0xa78bfa)
		}
		return Alpha(theme.Hex(0x8b5cf6), 0.13), theme.Hex(0x6d28d9), theme.Hex(0x8b5cf6)
	case "indigo":
		if dark {
			return Alpha(theme.Hex(0x818cf8), 0.20), theme.Hex(0xa5b4fc), theme.Hex(0x818cf8)
		}
		return Alpha(theme.Hex(0x6366f1), 0.13), theme.Hex(0x4338ca), theme.Hex(0x6366f1)
	case "rose", "red":
		if dark {
			return Alpha(theme.Hex(0xfb7185), 0.20), theme.Hex(0xfda4af), theme.Hex(0xfb7185)
		}
		return Alpha(theme.Hex(0xf43f5e), 0.13), theme.Hex(0xbe123c), theme.Hex(0xf43f5e)
	case "pink":
		if dark {
			return Alpha(theme.Hex(0xf472b6), 0.19), theme.Hex(0xf9a8d4), theme.Hex(0xf472b6)
		}
		return Alpha(theme.Hex(0xec4899), 0.12), theme.Hex(0xbe185d), theme.Hex(0xec4899)
	default:
		return ColorSurfaceSubtle(), ColorMutedForeground(), ColorMutedForeground()
	}
}

// TagColors resolves a consistent, always-chromatic semantic color triple (bg, fg, dot)
// for a note/template #tag. If colorHint names a chromatic hue, it is used directly;
// otherwise (empty or neutral "slate"/"gray"), a deterministic FNV-1a hash of the
// normalized tag label selects a hue from TagHueCycle.
func TagColors(label, colorHint string) (bg, fg, dot ui.Color) {
	hint := strings.ToLower(strings.TrimSpace(colorHint))
	switch hint {
	case "", "slate", "gray", "grey", "default":
		norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(label), "#"))
		var h uint32 = 2166136261
		for i := 0; i < len(norm); i++ {
			h ^= uint32(norm[i])
			h *= 16777619
		}
		hint = TagHueCycle[int(h%uint32(len(TagHueCycle)))]
	}
	return SemanticTagColors(hint)
}

// ShadowSticky is the rightward shadow-sm cast by frozen table columns.
// Callers must treat the returned slice as read-only.
func ShadowSticky() []ShadowSpec {
	if theme.Dark() {
		return shadowStickyDark
	}
	return shadowStickyLight
}
