package theme

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// Exact Craft palette constants matching Mote src/theme.rs (`mod craft`).
// Neutrals are measured greys; B* is built around the accent (#3A85F7);
// R* / O* are Tailwind v4 ramps.
const (
	N00   uint32 = 0xffffff
	N50   uint32 = 0xfbfbfb // Code block fill
	N100  uint32 = 0xf7f7f7 // Popover / quick-entry body
	N200  uint32 = 0xf1f2f3 // Inactive chrome
	N300  uint32 = 0xeaebeb // Code block border, card hairlines (opaque on white)
	N350  uint32 = 0xdedfe0 // Selected sidebar row, opaque
	N400  uint32 = 0xc9cacb
	N500  uint32 = 0x9c9fa0 // Quaternary text, inactive glyphs
	N600  uint32 = 0x737477 // Secondary text (dates, meta)
	N650  uint32 = 0x5d6064
	N700  uint32 = 0x3f4143 // Sidebar rows (text at 85% on the sidebar)
	N800  uint32 = 0x303335 // Toolbar glyphs
	N900  uint32 = 0x1f2225 // Primary page text
	N950  uint32 = 0x141517
	N1000 uint32 = 0x000000

	B50  uint32 = 0xf0f5fe
	B100 uint32 = 0xe3edfd
	B200 uint32 = 0xc6dafc
	B300 uint32 = 0x9cc0fa
	B350 uint32 = 0x80aef9
	B400 uint32 = 0x5d99f8
	B500 uint32 = 0x3a85f7 // Accent: caret, primary button, menu highlight
	B600 uint32 = 0x2f74e0
	B700 uint32 = 0x2660c0
	B800 uint32 = 0x1d4b96
	B900 uint32 = 0x14356a

	R50  uint32 = 0xfef2f2
	R100 uint32 = 0xffe2e2
	R200 uint32 = 0xffc9c9
	R300 uint32 = 0xffa2a2
	R350 uint32 = 0xff6467
	R400 uint32 = 0xfb2c36
	R500 uint32 = 0xe7000b
	R600 uint32 = 0xc10007
	R700 uint32 = 0x9f0712
	R800 uint32 = 0x82181a
	R900 uint32 = 0x460809

	O50  uint32 = 0xfff7ed
	O100 uint32 = 0xffedd4
	O200 uint32 = 0xffd6a8
	O300 uint32 = 0xffb86a
	O350 uint32 = 0xff8904
	O400 uint32 = 0xff6900
	O500 uint32 = 0xf54900
	O600 uint32 = 0xca3500
	O700 uint32 = 0x9f2d00
	O800 uint32 = 0x7e2a0c
	O900 uint32 = 0x441306

	// Secondary accents (`craft::old`).
	OldB50  uint32 = 0xf0f5fe
	OldB100 uint32 = 0xe3edfd
	OldB200 uint32 = 0xc6dafc
	OldB300 uint32 = 0x9cc0fa
	OldB400 uint32 = 0x5d99f8
	OldB500 uint32 = 0x3a85f7
	OldB600 uint32 = 0x2f74e0
	OldB700 uint32 = 0x2660c0
	OldG500 uint32 = 0x00c950
	OldO500 uint32 = 0xfe9a00

	// Window surfaces.
	Window uint32 = 0xeff0f1 // Sunken sidebar / window surface
	Chrome uint32 = 0xe6e7e8 // Chrome between floating panels

	// Dark-mode neutral foregrounds matching design::color::foreground / muted_foreground
	// (defined directly here to keep internal/theme the dependency-free base layer).
	darkForeground      uint32 = 0xfafafa
	darkMutedForeground uint32 = 0xa1a1a1
)

// CraftPalette groups the Craft hex ramp as a structured namespace mirroring Rust's `craft::*`.
type CraftPalette struct {
	N00, N50, N100, N200, N300, N350, N400, N500, N600, N650, N700, N800, N900, N950, N1000 uint32
	B50, B100, B200, B300, B350, B400, B500, B600, B700, B800, B900                         uint32
	R50, R100, R200, R300, R350, R400, R500, R600, R700, R800, R900                         uint32
	O50, O100, O200, O300, O350, O400, O500, O600, O700, O800, O900                         uint32
	OldB50, OldB100, OldB200, OldB300, OldB400, OldB500, OldB600, OldB700                   uint32
	OldG500, OldO500                                                                        uint32
	Window, Chrome                                                                          uint32
}

// Craft exposes the exact Craft palette via `theme.Craft.N900` as well as top-level constants.
var Craft = CraftPalette{
	N00: N00, N50: N50, N100: N100, N200: N200, N300: N300, N350: N350,
	N400: N400, N500: N500, N600: N600, N650: N650, N700: N700, N800: N800,
	N900: N900, N950: N950, N1000: N1000,
	B50: B50, B100: B100, B200: B200, B300: B300, B350: B350, B400: B400,
	B500: B500, B600: B600, B700: B700, B800: B800, B900: B900,
	R50: R50, R100: R100, R200: R200, R300: R300, R350: R350, R400: R400,
	R500: R500, R600: R600, R700: R700, R800: R800, R900: R900,
	O50: O50, O100: O100, O200: O200, O300: O300, O350: O350, O400: O400,
	O500: O500, O600: O600, O700: O700, O800: O800, O900: O900,
	OldB50: OldB50, OldB100: OldB100, OldB200: OldB200, OldB300: OldB300,
	OldB400: OldB400, OldB500: OldB500, OldB600: OldB600, OldB700: OldB700,
	OldG500: OldG500, OldO500: OldO500,
	Window: Window, Chrome: Chrome,
}

// ---- Semantic Theme colors (1:1 port of `impl Theme` in src/theme.rs) ----

func Text() ui.Color { return C(N900) }

// TextCaption is secondary text (dates, meta, control captions).
func TextCaption() ui.Color {
	if Dark() {
		return Hex(darkMutedForeground)
	}
	return C(N600)
}

func TextPlaceholder() ui.Color { return C(N500) }

// BlockPlaceholder is empty-block hint text (primary text at 25%).
func BlockPlaceholder() ui.Color { return CA(N900, 0.25) }

// TextDisabled is disabled ink (30% in light, 40% in dark).
func TextDisabled() ui.Color {
	if Dark() {
		return CA(N900, 0.4)
	}
	return CA(N900, 0.3)
}

// TextCode is toolbar glyph ink.
func TextCode() ui.Color { return C(N800) }

// Link is content accent (#0087FF) mixed half-way to text, lifted to 4.5:1 in dark mode.
func Link() ui.Color { return Lift(Mix(0x0087ff, N900, 0.5), 4.5) }

// LinkHover is a hovered link or document chip, lifted to 4.5:1 in dark mode.
func LinkHover() ui.Color { return Lift(Mix(0x0087ff, N900, 0.65), 4.5) }

func Primary() ui.Color            { return C(B500) }
func Primary500() ui.Color         { return C(B500) }
func PrimaryFill1() ui.Color       { return C(B50) }
func BgBody() ui.Color             { return C(N00) }
func BgOverlay() ui.Color          { return C(N100) }
func LineDivider() ui.Color        { return CA(N1000, 0.06) }
func LineBorder() ui.Color         { return CA(N1000, 0.08) }
func LineSheet() ui.Color          { return CA(N1000, 0.14) }
func RingSheet() ui.Color          { return CA(N1000, 0.07) }
func FillHover() ui.Color          { return CA(N1000, 0.045) }
func FillHoverStrong() ui.Color    { return CA(N1000, 0.06) }
func FillPressed() ui.Color        { return CA(N1000, 0.09) }
func FillTurnIntoActive() ui.Color { return C(B100) }
// surfaceAccent returns the surface-aware interaction accent:
// Apple Glass blue (#007aff / #409cff) in Apple Glass (no competing Craft #3a85f7),
// or crisp monochrome ink (#18181b / #f1f1f3) in Crafted Minimal.
func surfaceAccent() ui.Color {
	if IsMinimalSurface() {
		if Dark() {
			return Hex(0xf1f1f3)
		}
		return Hex(0x18181b)
	}
	if Dark() {
		return Hex(0x409cff)
	}
	return Hex(0x007aff)
}

func Selection() ui.Color {
	if IsMinimalSurface() {
		if Dark() {
			return surfaceAccent().Alpha(0.20)
		}
		return surfaceAccent().Alpha(0.14)
	}
	if Dark() {
		return surfaceAccent().Alpha(0.28)
	}
	return surfaceAccent().Alpha(0.24)
}

func BlockHover() ui.Color {
	if IsMinimalSurface() {
		if Dark() {
			return surfaceAccent().Alpha(0.06)
		}
		return surfaceAccent().Alpha(0.045)
	}
	return surfaceAccent().Alpha(0.08)
}

func BlockSelected() ui.Color {
	if IsMinimalSurface() {
		if Dark() {
			return surfaceAccent().Alpha(0.11)
		}
		return surfaceAccent().Alpha(0.085)
	}
	return surfaceAccent().Alpha(0.14)
}
func HandleActive() ui.Color       { return CA(N1000, 0.06) }
func SizeCell() ui.Color           { return C(N100) }
func SizeCellBorder() ui.Color     { return C(N300) }
func SizeCellActive() ui.Color     { return C(B300) }
func SizeCellDisabled() ui.Color   { return C(N100) }
func SwatchBorder() ui.Color       { return CA(N1000, 0.08) }
func BlockBgArea() ui.Color        { return CA(N1000, 0.03) }
func TodoDone() ui.Color           { return CA(N900, 0.5) }
func ShadowColor() ui.Color        { return CA(N1000, 0.08) }
func CodeHoverRing() ui.Color {
	if IsMinimalSurface() {
		if Dark() {
			return surfaceAccent().Alpha(0.28)
		}
		return surfaceAccent().Alpha(0.24)
	}
	return surfaceAccent().Alpha(0.35)
}

func QuoteBar() ui.Color {
	if Dark() && IsGlassSurface() {
		return RGBF(180, 200, 235, 0.42)
	}
	return CA(N900, 0.45)
}

func Caret() ui.Color { return surfaceAccent() }
func Pinned() ui.Color { return C(B500) }

func TableHeader() ui.Color {
	if Dark() && IsGlassSurface() {
		return Hex(0x1c2231)
	}
	return C(0xf8f8f8)
}

func TableLine() ui.Color {
	if Dark() && IsGlassSurface() {
		return RGBF(180, 200, 235, 0.11)
	}
	return CA(N1000, 0.09)
}
func TableBarHover() ui.Color      { return C(N350) }
func TableBarSelected() ui.Color   { return C(B200) }
func DangerBar() ui.Color          { return C(R350) }
func DangerCell() ui.Color         { return C(R50) }
func Danger() ui.Color             { return C(R500) }

// WindowBg returns the sunken window/sidebar surface behind the note pane.
func WindowBg() ui.Color {
	if OpaqueWindow() || Fullscreen() {
		return CA(Window, 1.0)
	}
	if NativeHeaderSupported() {
		if Dark() {
			return CA(Window, 0.82)
		}
		return CA(Window, 0.0)
	}
	if Glass() {
		return CA(Window, 0.84)
	}
	return CA(Window, 1.0)
}

func SidebarText() ui.Color {
	if Dark() {
		return Hex(darkForeground)
	}
	return CA(N900, 0.85)
}

func SidebarTextOn() ui.Color {
	if Dark() {
		return Hex(darkForeground)
	}
	return Text()
}

func SidebarHover() ui.Color     { return CA(N1000, 0.045) }
func SidebarSelected() ui.Color  { return CA(N1000, 0.072) }
func SidebarDrop() ui.Color      { return CA(N1000, 0.05) }
func SidebarDropSlot() ui.Color  { return CA(N1000, 0.08) }
func SidebarFieldEdge() ui.Color { return CA(B500, 0.6) }
func SidebarFieldRing() ui.Color { return CA(B500, 0.16) }
func SidebarLanded() ui.Color    { return CA(N1000, 0.07) }

func SidebarChevron() ui.Color {
	if Dark() {
		return Hex(darkForeground)
	}
	return TextCaption()
}

func SidebarSection() ui.Color {
	if Dark() {
		return Hex(darkForeground)
	}
	return C(0x333739)
}

// IconColor is the standard monochrome icon tint (#191919 in light, #fafafa in dark).
func IconColor() ui.Color {
	if Dark() {
		return Hex(darkForeground)
	}
	return Hex(0x191919)
}

// IconMuted is the secondary glyph tint (#191919 in light, #a1a1a1 in dark).
func IconMuted() ui.Color {
	if Dark() {
		return Hex(darkMutedForeground)
	}
	return Hex(0x191919)
}

func ButtonBorder() ui.Color { return CA(N1000, 0.075) }

// CodeChip uses a translucent neutral ink wash (matching mygo/ui/richtext's DefaultTheme
// convention) so text selection painted underneath span fills shows cleanly through inline code
// pills, and chips blend naturally over callouts, comment washes, and find highlights.
func CodeChip() ui.Color {
	if Dark() {
		return CA(N1000, 0.09)
	}
	return CA(N1000, 0.055)
}
func CodeChipBorder() ui.Color { return CA(N1000, 0.11) }
func CodeBg() ui.Color {
	if Dark() && IsGlassSurface() {
		return Hex(0x1a202e)
	}
	return C(0xfbfbfb)
}

func CodeGutter() ui.Color {
	if Dark() && IsGlassSurface() {
		return Hex(0x1e2536)
	}
	return C(0xf8f8f8)
}

func CodeGutterLine() ui.Color {
	if Dark() && IsGlassSurface() {
		return RGBF(180, 200, 235, 0.09)
	}
	return C(0xe8e8e8)
}

func CodeBorder() ui.Color {
	if Dark() && IsGlassSurface() {
		return RGBF(180, 200, 235, 0.12)
	}
	return C(0xeaebeb)
}
func CodeLineNumber() ui.Color { return C(0xc2c2c3) }
func Caption() ui.Color        { return C(0x7e8287) }
func MenuHighlight() ui.Color  { return C(B500) }
func PopoverBg() ui.Color      { return C(0xfafafa) }
func SeparatorDots() ui.Color  { return CA(N900, 0.5) }
func TodoBox() ui.Color        { return CA(N1000, 0.22) }
func CodeText() ui.Color       { return C(0x4c4d50) }

// ---- Document named Hue palette ----

// Hues lists the 7 canonical document color hue names in panel order.
var Hues = [7]string{"gray", "red", "orange", "yellow", "green", "blue", "purple"}

// FontColorSwatch pairs a font color name (empty string = default) with its DocxXML reference hex.
type FontColorSwatch struct {
	Name string
	Hex  uint32
}

// FontColors lists the 8 font color swatches in panel order (first = default).
var FontColors = [8]FontColorSwatch{
	{"", 0x1f2329},
	{"gray", 0x8f959e},
	{"red", 0xd83931},
	{"orange", 0xde7802},
	{"yellow", 0xdc9b04},
	{"green", 0x2ea121},
	{"blue", 0x245bdb},
	{"purple", 0x6425d0},
}

// BgColors lists the 16 text highlight swatches in panel order ("" = none).
var BgColors = [16]string{
	"",
	"light-gray", "light-red", "light-orange", "light-yellow", "light-green", "light-blue", "light-purple",
	"medium-gray", "gray", "red", "orange", "yellow", "green", "blue", "purple",
}

// CalloutBgColors lists the 16 callout fill swatches in panel order ("" = none).
var CalloutBgColors = [16]string{
	"",
	"light-gray", "light-red", "light-orange", "light-yellow", "light-green", "light-blue", "light-purple",
	"medium-gray", "gray", "medium-red", "medium-orange", "medium-yellow", "medium-green", "medium-blue", "medium-purple",
}

// CellBgColors lists the 16 block/cell background swatches in panel order ("" = default).
var CellBgColors = [16]string{
	"",
	"light-gray", "light-red", "light-orange", "light-yellow", "light-green", "light-blue", "light-purple",
	"medium-gray", "gray", "red", "orange", "yellow", "green", "blue", "purple",
}

// BgCanon returns the canonical highlight panel name (`medium-red` -> `red`, keeping `medium-gray`).
func BgCanon(name string) string {
	if h, ok := strings.CutPrefix(name, "medium-"); ok && h != "gray" {
		return h
	}
	return name
}

type hueRamp struct {
	text       uint32
	marker     uint32
	blockLight uint32
	blockMed   uint32
	border     uint32
	swatch     uint32
}

func hueOf(name string) (hueRamp, bool) {
	switch name {
	case "gray":
		return hueRamp{0x868b90, 0xb8c0c5, 0xf5f5f5, 0xebebeb, 0xe0e0e0, 0x9ea4aa}, true
	case "red":
		return hueRamp{0xcb0424, 0xff9898, 0xfef2f2, 0xffe2e2, 0xffc9c9, 0xef052a}, true
	case "orange":
		return hueRamp{0xd97c00, 0xffb86a, 0xfff7ed, 0xffedd4, 0xffd6a8, 0xff9200}, true
	case "yellow":
		return hueRamp{0xd4a100, 0xfcd34d, 0xfefce8, 0xfef9c2, 0xfff085, 0xf9bd00}, true
	case "green":
		return hueRamp{0x008658, 0x39ff91, 0xecfdf5, 0xd0fae5, 0xa4f4cf, 0x009e68}, true
	case "blue":
		return hueRamp{0x003fa1, 0x72c2ff, 0xeff6ff, 0xdbeafe, 0xbedbff, 0x004abd}, true
	case "purple":
		return hueRamp{0x4a00d9, 0xc49bff, 0xf5f3ff, 0xede9fe, 0xddd6ff, 0x5700ff}, true
	default:
		return hueRamp{}, false
	}
}

func splitHue(name string) (hue string, strong bool, ok bool) {
	if h, stripped := strings.CutPrefix(name, "light-"); stripped {
		_, exists := hueOf(h)
		return h, false, exists
	}
	if h, stripped := strings.CutPrefix(name, "medium-"); stripped {
		_, exists := hueOf(h)
		return h, true, exists
	}
	_, exists := hueOf(name)
	return name, true, exists
}

// TextColor returns the lifted display text color for a named hue.
func TextColor(name string) (ui.Color, bool) {
	h, ok := hueOf(name)
	if !ok {
		return ui.Color{}, false
	}
	return Lift(C(h.text), 4.5), true
}

// BgColor returns the text highlight color (35% for light-*, 65% for strong/medium-*;
// warm amber-yellow is softened to 32% / 48% in light mode), passed through Mark so dark
// mode renders a translucent jewel tint that blends cleanly over any canvas.
func BgColor(name string) (ui.Color, bool) {
	hueName, strong, ok := splitHue(name)
	if !ok {
		return ui.Color{}, false
	}
	m, _ := hueOf(hueName)
	alpha := float32(0.35)
	if strong {
		alpha = 0.65
	}
	if !Dark() && hueName == "yellow" {
		if strong {
			alpha = 0.48
		} else {
			alpha = 0.32
		}
	}
	return Mark(RGBF(uint8(m.marker>>16), uint8(m.marker>>8), uint8(m.marker), alpha)), true
}

// BlockBg returns the subtle block/cell decoration tint (7.5% light, 15% strong).
// In Apple Glass Dark it uses a translucent alpha tint so blocks and callouts harmonize
// with the cool deep navy-slate (#151923) canvas instead of opaque warm charcoal.
func BlockBg(name string) (ui.Color, bool) {
	hueName, strong, ok := splitHue(name)
	if !ok {
		return ui.Color{}, false
	}
	m, _ := hueOf(hueName)
	if Dark() && IsGlassSurface() {
		if hueName == "gray" {
			if strong {
				return RGBF(180, 200, 235, 0.11), true
			}
			return RGBF(180, 200, 235, 0.06), true
		}
		a := float32(0.10)
		if strong {
			a = 0.17
		}
		return Adapt(Hex(m.swatch)).Alpha(a), true
	}
	if strong {
		return Mix(m.swatch, N00, 0.85), true
	}
	return Mix(m.swatch, N00, 0.925), true
}

// BgSwatch returns the picker swatch color for a named block background.
func BgSwatch(name string) (ui.Color, bool) {
	hueName, strong, ok := splitHue(name)
	if !ok {
		return ui.Color{}, false
	}
	m, _ := hueOf(hueName)
	if strong {
		return C(m.border), true
	}
	return C(m.blockMed), true
}

// CalloutBg returns the callout fill color (same tint as BlockBg).
func CalloutBg(name string) (ui.Color, bool) {
	return BlockBg(name)
}

// CalloutBorder returns the callout border color, one step deeper than its fill.
func CalloutBorder(name string) (ui.Color, bool) {
	h := name
	if stripped, ok := strings.CutPrefix(name, "light-"); ok {
		h = stripped
	} else if stripped, ok := strings.CutPrefix(name, "medium-"); ok {
		h = stripped
	}
	if h == "neutral" {
		h = "gray"
	}
	m, ok := hueOf(h)
	if !ok {
		return ui.Color{}, false
	}
	if Dark() && IsGlassSurface() {
		if h == "gray" {
			return RGBF(180, 200, 235, 0.15), true
		}
		return Adapt(Hex(m.swatch)).Alpha(0.28), true
	}
	return C(m.border), true
}

// CalloutBorderSwatch returns the border picker swatch color for a named hue.
func CalloutBorderSwatch(name string) (ui.Color, bool) {
	m, ok := hueOf(name)
	if !ok {
		return ui.Color{}, false
	}
	return C(m.swatch), true
}

// ---- Layout & Typography metrics (pt) ----

const (
	SidebarWidth      float32 = 220.0
	SidebarMin        float32 = 180.0
	SidebarMax        float32 = 800.0
	SidebarMinContent float32 = 540.0

	BodySize  float32 = 15.0
	BodyLine  float32 = 22.0
	BlockGap  float32 = 13.0
)

// BlockMetrics holds font size, line height, and vertical margins (in pt) per block.
type BlockMetrics struct {
	Size       float32
	LineHeight float32
	MT         float32
	MB         float32
}

// TitleMetrics is the page title block metrics (34 / 55.25 Bold).
var TitleMetrics = BlockMetrics{Size: 34.0, LineHeight: 55.25, MT: 0.0, MB: 0.0}

// HeadingMetrics returns the Craft heading typography metrics for heading level 1..6.
func HeadingMetrics(level int) BlockMetrics {
	switch level {
	case 1:
		return BlockMetrics{Size: 21.0, LineHeight: 27.0, MT: 48.0, MB: 16.0}
	case 2:
		return BlockMetrics{Size: 19.0, LineHeight: 25.0, MT: 36.0, MB: 16.0}
	case 3:
		return BlockMetrics{Size: 18.0, LineHeight: 24.0, MT: 28.0, MB: 12.0}
	case 4:
		return BlockMetrics{Size: 16.0, LineHeight: 25.0, MT: 16.0, MB: 16.0}
	default:
		return BlockMetrics{Size: 15.0, LineHeight: 22.0, MT: 13.0, MB: 13.0}
	}
}

// HeadingWeight returns the numeric CSS/MyGo font weight per heading level
// (700 Bold for H1/H2, 600 Semibold for H3+).
func HeadingWeight(level int) int {
	if level <= 2 {
		return 700
	}
	return 600
}
