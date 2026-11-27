package theme

import (
	"strings"

	"github.com/egoist/mygo/ui"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"
)

// ThemeMode selects light, dark, or system-following appearance.
type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeLight  ThemeMode = "light"
	ThemeDark   ThemeMode = "dark"
)

// ParseThemeMode normalizes a persisted or user-supplied theme mode string.
func ParseThemeMode(raw string) ThemeMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ThemeLight):
		return ThemeLight
	case string(ThemeDark):
		return ThemeDark
	default:
		return ThemeSystem
	}
}

// TypographyPreset selects the Quiet.md document typography scale.
type TypographyPreset string

const (
	TypographyFeishu TypographyPreset = "feishu"
	TypographyCraft  TypographyPreset = "craft"
)

// ParseTypographyPreset normalizes a typography preset name.
func ParseTypographyPreset(raw string) TypographyPreset {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(TypographyCraft):
		return TypographyCraft
	default:
		return TypographyFeishu
	}
}

// Paper width presets in logical DIPs.
const (
	WidthStandard = 820
	WidthWide     = 1120
)

// Quiet.md geometry, corner radius, hairline border, and spacing constants (in logical DIPs).
const (
	RadiusCard          = 12
	RadiusFolder        = 14
	RadiusPill          = 8
	RadiusSettingsGroup = 12
	RadiusToast         = 999
	RadiusControl       = 7

	BorderHairline = 0.5

	SpacingXS = 4
	SpacingSM = 8
	SpacingMD = 12
	SpacingLG = 16
	SpacingXL = 24

	// ToastTopOffset places Quiet.md's centered capsule toast directly beneath the search bar.
	ToastTopOffset = 52
)

// NormalizePaperWidth clamps/snaps a persisted width to one of the supported presets.
func NormalizePaperWidth(w int) int {
	if w >= (WidthStandard+WidthWide)/2 {
		return WidthWide
	}
	return WidthStandard
}

// TypographyMetrics describes font sizes, line height, weights, and spacing for a preset.
type TypographyMetrics struct {
	BodySize      float32
	LineHeight    float32
	ParagraphGap  float32
	H1Size        float32
	H2Size        float32
	H3Size        float32
	H4Size        float32
	HeadingWeight float32
	TitleWeight   float32
}

// MetricsFor returns the Quiet.md typography metrics for preset.
func MetricsFor(preset TypographyPreset) TypographyMetrics {
	if ParseTypographyPreset(string(preset)) == TypographyCraft {
		return TypographyMetrics{
			BodySize:      15,
			LineHeight:    1.467,
			ParagraphGap:  13,
			H1Size:        21,
			H2Size:        19,
			H3Size:        18,
			H4Size:        16.5,
			HeadingWeight: 700,
			TitleWeight:   700,
		}
	}
	return TypographyMetrics{
		BodySize:      16,
		LineHeight:    1.625,
		ParagraphGap:  8,
		H1Size:        26,
		H2Size:        22,
		H3Size:        20,
		H4Size:        18,
		HeadingWeight: 500,
		TitleWeight:   500,
	}
}

// ColorSwatch describes a named color option in text/highlight/whiteboard pickers.
type ColorSwatch struct {
	Name  string
	Label string
	Hex   string
	Color ui.Color
}

// ToneColors groups harmonious background, border, ink, and accent colors for a semantic tone.
type ToneColors struct {
	Name   string
	Label  string
	Bg     ui.Color
	Border ui.Color
	Text   ui.Color
	Accent ui.Color
}

// StickyToneOrder defines the canonical display order of Quiet.md whiteboard sticky notes.
var StickyToneOrder = []string{"sun", "mint", "sky", "rose", "sand"}

// CalloutVariantOrder defines the canonical display order of Quiet.md callout variants.
var CalloutVariantOrder = []string{"info", "tip", "warn", "note"}

// Palette holds the complete Quiet.md semantic color palette for native GPU rendering.
type Palette struct {
	Dark bool

	// Surfaces
	BgLayout     ui.Color
	BgSidebar    ui.Color
	BgContainer  ui.Color
	BgPaper      ui.Color
	BgElevated   ui.Color
	BgSubtle     ui.Color
	BgCode       ui.Color
	BgCodeHeader ui.Color
	BgInlineCode ui.Color
	BgHover      ui.Color
	BgActive     ui.Color

	// Quiet.md card, pill, and search surfaces
	BgCard       ui.Color
	BgCardHover  ui.Color
	BgPillActive ui.Color
	BgSearchPill ui.Color

	// Quiet.md frosted pocket folder surfaces
	FolderBack   ui.Color
	FolderFront  ui.Color
	FolderBorder ui.Color

	// Quiet.md floating capsule toast colors
	ToastBg      ui.Color
	ToastText    ui.Color
	ToastSuccess ui.Color
	ToastError   ui.Color
	ToastInfo    ui.Color

	// Ink
	Text          ui.Color
	TextSecondary ui.Color
	TextTertiary  ui.Color
	TextFaint     ui.Color
	IconPrimary   ui.Color

	// Hairline borders & rings (0.5px Quiet rings)
	Border          ui.Color
	BorderSubtle    ui.Color
	BorderStrong    ui.Color
	BorderCode      ui.Color
	DividerHairline ui.Color
	RingHairline    ui.Color

	// Accents & status
	Primary           ui.Color
	PrimaryHover      ui.Color
	PrimaryActive     ui.Color
	PrimarySoft       ui.Color
	PrimaryForeground ui.Color
	Selection         ui.Color
	Link              ui.Color
	LinkHover         ui.Color
	Danger            ui.Color
	DangerSoft        ui.Color
	Success           ui.Color
	Warning           ui.Color

	// Revision diff highlights
	DiffAddBg   ui.Color
	DiffAddText ui.Color
	DiffDelBg   ui.Color
	DiffDelText ui.Color

	// Rich editor & whiteboard palettes
	TextColors        []ColorSwatch         // Quiet 9-color text ink palette
	HighlightColors   []ColorSwatch         // Quiet 6-color soft highlight palette
	StickyTones       map[string]ToneColors // 5 paper sticky note tones: sun/mint/sky/rose/sand
	Callouts          map[string]ToneColors // 4 callout states: info/tip/warn/note
	WhiteboardBg      ui.Color              // Canvas background
	WhiteboardDot     ui.Color              // Canvas dot-grid color
	WhiteboardStrokes []ColorSwatch         // Whiteboard stroke swatches
	WhiteboardFills   []ColorSwatch         // Whiteboard fill swatches
}

// ApplyHairlineRing applies the standard 0.5px Quiet.md border ring to e.
func (p Palette) ApplyHairlineRing(e ui.Element) ui.Element {
	return e.Border(BorderHairline, p.RingHairline)
}

// ApplyCardShadow applies a restrained, low-noise elevation shadow suited for Quiet.md cards.
func (p Palette) ApplyCardShadow(e ui.Element) ui.Element {
	if p.Dark {
		return e.Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.28)).
			Shadow(0, 4, 12, -2, ui.RGBA(0, 0, 0, 0.22))
	}
	return e.Shadow(0, 1, 2, 0, ui.RGBA(15, 23, 42, 0.04)).
		Shadow(0, 4, 10, -2, ui.RGBA(15, 23, 42, 0.035))
}

// ApplyFloatingShadow applies a smooth floating shadow suited for Quiet.md capsules and popovers.
func (p Palette) ApplyFloatingShadow(e ui.Element) ui.Element {
	if p.Dark {
		return e.Shadow(0, 8, 24, -4, ui.RGBA(0, 0, 0, 0.42)).
			Shadow(0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.24))
	}
	return e.Shadow(0, 8, 22, -4, ui.RGBA(15, 23, 42, 0.18)).
		Shadow(0, 2, 6, 0, ui.RGBA(15, 23, 42, 0.10))
}

// StickyTone looks up one of the 5 sticky note tones (defaults to "sun").
func (p Palette) StickyTone(name string) ToneColors {
	if tone, ok := p.StickyTones[strings.ToLower(strings.TrimSpace(name))]; ok {
		return tone
	}
	return p.StickyTones["sun"]
}

// CalloutTone looks up one of the 4 callout variants (defaults to "info").
func (p Palette) CalloutTone(variant string) ToneColors {
	if tone, ok := p.Callouts[strings.ToLower(strings.TrimSpace(variant))]; ok {
		return tone
	}
	return p.Callouts["info"]
}

// ResolveWhiteboardStroke maps a persisted stroke color token ("ink" or hex) to a theme-aware ui.Color.
func (p Palette) ResolveWhiteboardStroke(raw string) ui.Color {
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" || c == "ink" || c == "#1f2329" || c == "#191919" || c == "#000000" {
		return p.Text
	}
	for _, sw := range p.WhiteboardStrokes {
		if strings.EqualFold(sw.Name, c) || strings.EqualFold(sw.Hex, c) {
			return sw.Color
		}
	}
	if parsed, ok := tryParseHex(c); ok {
		return parsed
	}
	return p.Text
}

// ResolveWhiteboardFill maps a persisted fill color token ("transparent", "paper", "tint-*", or hex) to a theme-aware ui.Color.
func (p Palette) ResolveWhiteboardFill(raw string) ui.Color {
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" || c == "transparent" || c == "none" {
		return ui.Transparent
	}
	if c == "#ffffff" || c == "#fff" {
		c = "paper"
	}
	for _, sw := range p.WhiteboardFills {
		if strings.EqualFold(sw.Name, c) || strings.EqualFold(sw.Hex, c) {
			return sw.Color
		}
	}
	if parsed, ok := tryParseHex(c); ok {
		return parsed
	}
	return ui.Transparent
}

var (
	quietLightTokens = buildQuietLightTokens()
	quietDarkTokens  = buildQuietDarkTokens()
	quietConfig      = lobetheme.NewConfig(quietLightTokens, quietDarkTokens)
	lightPalette     = buildLightPalette()
	darkPalette      = buildDarkPalette()
)

func buildQuietLightTokens() lobetheme.Tokens {
	t := *lobetheme.Light()
	t.Dark = false

	// Quiet.md Light Paper core surfaces: warm soft-gray sidebar (#eceeef) paired with crisp white paper (#ffffff)
	t.BgLayout = ui.Hex("#eceeef")
	t.BgBase = ui.Hex("#ffffff")
	t.BgContainer = ui.Hex("#ffffff")
	t.BgContainerSecondary = ui.Hex("#f7f7f8")
	t.BgElevated = ui.Hex("#ffffff")
	t.BgMask = ui.RGBA(15, 23, 42, 0.28)
	t.BgSolid = ui.Hex("#1f2329")
	t.BgSpotlight = ui.RGBA(31, 35, 41, 0.92)
	t.BgTextHover = ui.RGBA(15, 23, 42, 0.045)
	t.BgTextActive = ui.RGBA(15, 23, 42, 0.075)

	// Ink hierarchy
	t.Text = ui.Hex("#1f2329")
	t.TextBase = ui.Hex("#1f2329")
	t.TextHeading = ui.Hex("#1f2329")
	t.TextLabel = ui.Hex("#5c6370")
	t.TextSecondary = ui.Hex("#5c6370")
	t.TextDescription = ui.Hex("#5c6370")
	t.TextTertiary = ui.Hex("#8c939f")
	t.TextPlaceholder = ui.Hex("#8c939f")
	t.TextQuaternary = ui.RGBA(31, 35, 41, 0.28)
	t.TextDisabled = ui.RGBA(31, 35, 41, 0.34)
	t.TextLightSolid = ui.Hex("#ffffff")
	t.Icon = ui.Hex("#5c6370")
	t.IconHover = ui.Hex("#1f2329")

	// 0.5px hairline borders & low-noise neutral fills
	t.Border = ui.RGBA(15, 23, 42, 0.08)
	t.BorderSecondary = ui.RGBA(15, 23, 42, 0.06)
	t.Split = ui.RGBA(15, 23, 42, 0.07)
	t.Fill = ui.RGBA(15, 23, 42, 0.085)
	t.FillSecondary = ui.RGBA(15, 23, 42, 0.055)
	t.FillTertiary = ui.RGBA(15, 23, 42, 0.035)
	t.FillQuaternary = ui.RGBA(15, 23, 42, 0.02)

	// Restrained low-saturation neutral primary for everyday buttons, switches, and focus states
	t.Primary = ui.Hex("#2c2f36")
	t.PrimaryHover = ui.Hex("#3d414a")
	t.PrimaryActive = ui.Hex("#1e2026")
	t.PrimaryForeground = ui.Hex("#ffffff")
	t.PrimaryText = ui.Hex("#2c2f36")
	t.PrimaryTextHover = ui.Hex("#3d414a")
	t.PrimaryTextActive = ui.Hex("#1e2026")
	t.PrimaryBg = ui.RGBA(15, 23, 42, 0.07)
	t.PrimaryBgHover = ui.RGBA(15, 23, 42, 0.11)
	t.PrimaryBorder = ui.RGBA(15, 23, 42, 0.20)
	t.PrimaryBorderHover = ui.RGBA(15, 23, 42, 0.32)

	// Calm blue reserved for links, info accents, and text selection
	t.Info = ui.Hex("#3b78e7")
	t.Link = ui.Hex("#2b6ce6")
	t.LinkHover = ui.Hex("#1f59c9")
	t.LinkActive = ui.Hex("#1949a8")
	t.Error = ui.Hex("#d93025")
	t.ErrorBg = ui.RGBA(217, 48, 37, 0.09)
	t.Success = ui.Hex("#16a34a")
	t.Warning = ui.Hex("#d97706")
	t.Yellow9 = ui.RGBA(59, 120, 231, 0.18) // text selection highlight

	t.FontSize = 14
	t.BorderRadius = RadiusPill
	t.BorderRadiusLG = RadiusCard
	t.BorderRadiusSM = 6
	t.BorderRadiusXS = 4
	t.LineWidth = BorderHairline
	return t
}

func buildQuietDarkTokens() lobetheme.Tokens {
	t := *lobetheme.Dark()
	t.Dark = true

	// Quiet.md Dark Paper core surfaces:
	// Warm frosted charcoal sidebar (#343436) clearly elevated over deep matte charcoal canvas (#1c1c1c),
	// with #242426 group/card panels.
	t.BgLayout = ui.Hex("#343436")
	t.BgBase = ui.Hex("#1c1c1c")
	t.BgContainer = ui.Hex("#1c1c1c")
	t.BgContainerSecondary = ui.Hex("#242426")
	t.BgElevated = ui.Hex("#242426")
	t.BgMask = ui.RGBA(0, 0, 0, 0.48)
	t.BgSolid = ui.Hex("#f0f0f2")
	t.BgSpotlight = ui.RGBA(40, 40, 43, 0.92)
	t.BgTextHover = ui.RGBA(255, 255, 255, 0.06)
	t.BgTextActive = ui.RGBA(255, 255, 255, 0.11)

	// Quiet.md Dark text hierarchy
	t.Text = ui.Hex("#f0f0f2")
	t.TextBase = ui.Hex("#f0f0f2")
	t.TextHeading = ui.Hex("#f0f0f2")
	t.TextLabel = ui.Hex("#9d9da3")
	t.TextSecondary = ui.Hex("#9d9da3")
	t.TextDescription = ui.Hex("#9d9da3")
	t.TextTertiary = ui.Hex("#6e6e75")
	t.TextPlaceholder = ui.Hex("#6e6e75")
	t.TextQuaternary = ui.RGBA(240, 240, 242, 0.26)
	t.TextDisabled = ui.RGBA(240, 240, 242, 0.32)
	t.TextLightSolid = ui.Hex("#ffffff")
	t.Icon = ui.Hex("#9d9da3")
	t.IconHover = ui.Hex("#f0f0f2")

	// 0.5px hairline borders & quiet translucent neutral fills
	t.Border = ui.RGBA(255, 255, 255, 0.10)
	t.BorderSecondary = ui.RGBA(255, 255, 255, 0.07)
	t.Split = ui.RGBA(255, 255, 255, 0.07)
	t.Fill = ui.RGBA(255, 255, 255, 0.13)
	t.FillSecondary = ui.RGBA(255, 255, 255, 0.08)
	t.FillTertiary = ui.RGBA(255, 255, 255, 0.05)
	t.FillQuaternary = ui.RGBA(255, 255, 255, 0.03)

	// Restrained low-saturation monochrome primary for controls (eliminates garish saturated blue slabs;
	// keeps high-contrast matte silver thumb contrast on switches with #1c1c1c BgContainer thumb)
	t.Primary = ui.Hex("#d8d8dc")
	t.PrimaryHover = ui.Hex("#e8e8ec")
	t.PrimaryActive = ui.Hex("#c4c4ca")
	t.PrimaryForeground = ui.Hex("#1c1c1c")
	t.PrimaryText = ui.Hex("#e4e4e7")
	t.PrimaryTextHover = ui.Hex("#f0f0f2")
	t.PrimaryTextActive = ui.Hex("#c4c4ca")
	t.PrimaryBg = ui.RGBA(255, 255, 255, 0.10)
	t.PrimaryBgHover = ui.RGBA(255, 255, 255, 0.15)
	t.PrimaryBorder = ui.RGBA(255, 255, 255, 0.20)
	t.PrimaryBorderHover = ui.RGBA(255, 255, 255, 0.32)

	// Quiet.md crisp blue link & semantic statuses
	t.Info = ui.Hex("#4e8ef7")
	t.Link = ui.Hex("#4e8ef7")
	t.LinkHover = ui.Hex("#74a8fa")
	t.LinkActive = ui.Hex("#3a7be8")
	t.Error = ui.Hex("#f87171")
	t.ErrorBg = ui.RGBA(248, 113, 113, 0.14)
	t.Success = ui.Hex("#34c759")
	t.Warning = ui.Hex("#fbbf24")
	t.Yellow9 = ui.RGBA(78, 142, 247, 0.26) // text selection highlight

	t.FontSize = 14
	t.BorderRadius = RadiusPill
	t.BorderRadiusLG = RadiusCard
	t.BorderRadiusSM = 6
	t.BorderRadiusXS = 4
	t.LineWidth = BorderHairline
	return t
}

func quietTextColors(defaultInk ui.Color) []ColorSwatch {
	return []ColorSwatch{
		{Name: "default", Label: "默认", Hex: "", Color: defaultInk},
		{Name: "gray", Label: "灰色", Hex: "#787774", Color: ui.Hex("#787774")},
		{Name: "brown", Label: "棕色", Hex: "#9f6b53", Color: ui.Hex("#9f6b53")},
		{Name: "orange", Label: "橙色", Hex: "#d9730d", Color: ui.Hex("#d9730d")},
		{Name: "yellow", Label: "暖黄", Hex: "#cb912f", Color: ui.Hex("#cb912f")},
		{Name: "green", Label: "墨绿", Hex: "#448361", Color: ui.Hex("#448361")},
		{Name: "blue", Label: "靛蓝", Hex: "#337ea9", Color: ui.Hex("#337ea9")},
		{Name: "purple", Label: "雅紫", Hex: "#9065b0", Color: ui.Hex("#9065b0")},
		{Name: "red", Label: "朱红", Hex: "#d44c47", Color: ui.Hex("#d44c47")},
	}
}

func quietHighlightColors(dark bool) []ColorSwatch {
	if dark {
		return []ColorSwatch{
			{Name: "sun", Label: "柔和黄", Hex: "#fef08a", Color: ui.RGBA(254, 240, 138, 0.34)},
			{Name: "mint", Label: "淡薄荷", Hex: "#bbf7d0", Color: ui.RGBA(187, 247, 208, 0.30)},
			{Name: "sky", Label: "静谧蓝", Hex: "#bfdbfe", Color: ui.RGBA(191, 219, 254, 0.32)},
			{Name: "rose", Label: "柔雾粉", Hex: "#fbcfe8", Color: ui.RGBA(251, 207, 232, 0.30)},
			{Name: "amber", Label: "暖杏橙", Hex: "#fed7aa", Color: ui.RGBA(254, 215, 170, 0.32)},
			{Name: "lavender", Label: "浅丁香", Hex: "#e9d5ff", Color: ui.RGBA(233, 213, 255, 0.30)},
		}
	}
	return []ColorSwatch{
		{Name: "sun", Label: "柔和黄", Hex: "#fef08a", Color: ui.Hex("#fef08a")},
		{Name: "mint", Label: "淡薄荷", Hex: "#bbf7d0", Color: ui.Hex("#bbf7d0")},
		{Name: "sky", Label: "静谧蓝", Hex: "#bfdbfe", Color: ui.Hex("#bfdbfe")},
		{Name: "rose", Label: "柔雾粉", Hex: "#fbcfe8", Color: ui.Hex("#fbcfe8")},
		{Name: "amber", Label: "暖杏橙", Hex: "#fed7aa", Color: ui.Hex("#fed7aa")},
		{Name: "lavender", Label: "浅丁香", Hex: "#e9d5ff", Color: ui.Hex("#e9d5ff")},
	}
}

func buildLightPalette() Palette {
	return Palette{
		Dark: false,

		BgLayout:     ui.Hex("#eceeef"),
		BgSidebar:    ui.Hex("#eceeef"),
		BgContainer:  ui.Hex("#ffffff"),
		BgPaper:      ui.Hex("#ffffff"),
		BgElevated:   ui.Hex("#ffffff"),
		BgSubtle:     ui.Hex("#f7f7f8"),
		BgCode:       ui.Hex("#fbfbfc"),
		BgCodeHeader: ui.Hex("#f7f7f8"),
		BgInlineCode: ui.Hex("#f4f5f7"),
		BgHover:      ui.RGBA(15, 23, 42, 0.045),
		BgActive:     ui.RGBA(15, 23, 42, 0.075),

		BgCard:       ui.Hex("#f7f7f8"),
		BgCardHover:  ui.Hex("#eff0f2"),
		BgPillActive: ui.Hex("#e3e5e8"),
		BgSearchPill: ui.Hex("#f2f3f5"),

		FolderBack:   ui.Hex("#e5e7eb"),
		FolderFront:  ui.RGBA(244, 245, 247, 0.88),
		FolderBorder: ui.RGBA(15, 23, 42, 0.09),

		ToastBg:      ui.RGBA(31, 35, 41, 0.92),
		ToastText:    ui.Hex("#f5f6f8"),
		ToastSuccess: ui.Hex("#34c759"),
		ToastError:   ui.Hex("#ff6961"),
		ToastInfo:    ui.Hex("#5c9aff"),

		Text:          ui.Hex("#1f2329"),
		TextSecondary: ui.Hex("#5c6370"),
		TextTertiary:  ui.Hex("#8c939f"),
		TextFaint:     ui.RGBA(31, 35, 41, 0.28),
		IconPrimary:   ui.Hex("#262930"),

		Border:          ui.RGBA(15, 23, 42, 0.08),
		BorderSubtle:    ui.RGBA(15, 23, 42, 0.06),
		BorderStrong:    ui.RGBA(15, 23, 42, 0.15),
		BorderCode:      ui.Hex("#eaebeb"),
		DividerHairline: ui.RGBA(15, 23, 42, 0.07),
		RingHairline:    ui.RGBA(15, 23, 42, 0.08),

		Primary:           ui.Hex("#3b78e7"),
		PrimaryHover:      ui.Hex("#2b6ce6"),
		PrimaryActive:     ui.Hex("#1f59c9"),
		PrimarySoft:       ui.RGBA(59, 120, 231, 0.10),
		PrimaryForeground: ui.Hex("#ffffff"),
		Selection:         ui.RGBA(59, 120, 231, 0.18),
		Link:              ui.Hex("#2b6ce6"),
		LinkHover:         ui.Hex("#1f59c9"),
		Danger:            ui.Hex("#d93025"),
		DangerSoft:        ui.RGBA(217, 48, 37, 0.09),
		Success:           ui.Hex("#16a34a"),
		Warning:           ui.Hex("#d97706"),

		DiffAddBg:   ui.RGBA(34, 197, 94, 0.11),
		DiffAddText: ui.Hex("#166534"),
		DiffDelBg:   ui.RGBA(239, 68, 68, 0.10),
		DiffDelText: ui.Hex("#991b1b"),

		TextColors:      quietTextColors(ui.Hex("#1f2329")),
		HighlightColors: quietHighlightColors(false),

		StickyTones: map[string]ToneColors{
			"sun":  {Name: "sun", Label: "暖阳", Bg: ui.Hex("#fdf4cf"), Border: ui.Hex("#e8d896"), Text: ui.Hex("#3f3415"), Accent: ui.Hex("#cb912f")},
			"mint": {Name: "mint", Label: "薄荷", Bg: ui.Hex("#dff5e8"), Border: ui.Hex("#b2dfc6"), Text: ui.Hex("#193b29"), Accent: ui.Hex("#16a34a")},
			"sky":  {Name: "sky", Label: "天青", Bg: ui.Hex("#e1effd"), Border: ui.Hex("#b5d4f5"), Text: ui.Hex("#1a3454"), Accent: ui.Hex("#3b78e7")},
			"rose": {Name: "rose", Label: "柔雾", Bg: ui.Hex("#fce6ea"), Border: ui.Hex("#efc0c9"), Text: ui.Hex("#4c1d28"), Accent: ui.Hex("#e11d48")},
			"sand": {Name: "sand", Label: "米纸", Bg: ui.Hex("#f3efe6"), Border: ui.Hex("#dcd5c6"), Text: ui.Hex("#332f28"), Accent: ui.Hex("#8c7a5b")},
		},

		Callouts: map[string]ToneColors{
			"info": {Name: "info", Label: "信息", Bg: ui.Hex("#f4f7fc"), Border: ui.RGBA(59, 120, 231, 0.16), Text: ui.Hex("#1f2329"), Accent: ui.Hex("#3b78e7")},
			"tip":  {Name: "tip", Label: "提示", Bg: ui.Hex("#f3faf6"), Border: ui.RGBA(22, 163, 74, 0.16), Text: ui.Hex("#1f2329"), Accent: ui.Hex("#22c55e")},
			"warn": {Name: "warn", Label: "注意", Bg: ui.Hex("#fcf8ef"), Border: ui.RGBA(217, 119, 6, 0.18), Text: ui.Hex("#1f2329"), Accent: ui.Hex("#d97706")},
			"note": {Name: "note", Label: "随记", Bg: ui.Hex("#f7f7f8"), Border: ui.RGBA(15, 23, 42, 0.08), Text: ui.Hex("#1f2329"), Accent: ui.Hex("#5c6370")},
		},

		WhiteboardBg:  ui.Hex("#f7f7f8"),
		WhiteboardDot: ui.RGBA(15, 23, 42, 0.12),

		WhiteboardStrokes: []ColorSwatch{
			{Name: "ink", Label: "墨黑", Hex: "#1f2329", Color: ui.Hex("#1f2329")},
			{Name: "#64748b", Label: "石板灰", Hex: "#64748b", Color: ui.Hex("#64748b")},
			{Name: "#336df4", Label: "靛蓝", Hex: "#336df4", Color: ui.Hex("#336df4")},
			{Name: "#10b981", Label: "松绿", Hex: "#10b981", Color: ui.Hex("#10b981")},
			{Name: "#d97706", Label: "琥珀", Hex: "#d97706", Color: ui.Hex("#d97706")},
			{Name: "#e11d48", Label: "朱红", Hex: "#e11d48", Color: ui.Hex("#e11d48")},
			{Name: "#7c3aed", Label: "雅紫", Hex: "#7c3aed", Color: ui.Hex("#7c3aed")},
		},
		WhiteboardFills: []ColorSwatch{
			{Name: "transparent", Label: "透明", Hex: "transparent", Color: ui.Transparent},
			{Name: "paper", Label: "纸白", Hex: "#ffffff", Color: ui.Hex("#ffffff")},
			{Name: "tint-gray", Label: "浅灰", Hex: "#f2f3f5", Color: ui.Hex("#f2f3f5")},
			{Name: "tint-blue", Label: "淡蓝", Hex: "#edf3ff", Color: ui.Hex("#edf3ff")},
			{Name: "tint-green", Label: "淡绿", Hex: "#eaf7f0", Color: ui.Hex("#eaf7f0")},
			{Name: "tint-amber", Label: "暖米", Hex: "#fcf4e3", Color: ui.Hex("#fcf4e3")},
			{Name: "tint-rose", Label: "柔粉", Hex: "#fcecef", Color: ui.Hex("#fcecef")},
			{Name: "tint-violet", Label: "浅紫", Hex: "#f3effd", Color: ui.Hex("#f3effd")},
		},
	}
}

func buildDarkPalette() Palette {
	return Palette{
		Dark: true,

		BgLayout:     ui.Hex("#343436"),
		BgSidebar:    ui.Hex("#343436"),
		BgContainer:  ui.Hex("#1c1c1c"),
		BgPaper:      ui.Hex("#1c1c1c"),
		BgElevated:   ui.Hex("#242426"),
		BgSubtle:     ui.Hex("#242426"),
		BgCode:       ui.Hex("#222225"),
		BgCodeHeader: ui.Hex("#28282b"),
		BgInlineCode: ui.RGBA(255, 255, 255, 0.08),
		BgHover:      ui.RGBA(255, 255, 255, 0.06),
		BgActive:     ui.RGBA(255, 255, 255, 0.11),

		BgCard:       ui.Hex("#242426"),
		BgCardHover:  ui.Hex("#2b2b2e"),
		BgPillActive: ui.Hex("#3c3c40"),
		BgSearchPill: ui.Hex("#28282b"),

		FolderBack:   ui.Hex("#2d2d30"),
		FolderFront:  ui.RGBA(62, 62, 66, 0.82),
		FolderBorder: ui.RGBA(255, 255, 255, 0.10),

		ToastBg:      ui.RGBA(40, 40, 43, 0.92),
		ToastText:    ui.Hex("#f0f0f2"),
		ToastSuccess: ui.Hex("#34c759"),
		ToastError:   ui.Hex("#ff5f57"),
		ToastInfo:    ui.Hex("#4e8ef7"),

		Text:          ui.Hex("#f0f0f2"),
		TextSecondary: ui.Hex("#9d9da3"),
		TextTertiary:  ui.Hex("#6e6e75"),
		TextFaint:     ui.RGBA(240, 240, 242, 0.26),
		IconPrimary:   ui.Hex("#e4e4e7"),

		Border:          ui.RGBA(255, 255, 255, 0.09),
		BorderSubtle:    ui.RGBA(255, 255, 255, 0.06),
		BorderStrong:    ui.RGBA(255, 255, 255, 0.16),
		BorderCode:      ui.RGBA(255, 255, 255, 0.08),
		DividerHairline: ui.RGBA(255, 255, 255, 0.07),
		RingHairline:    ui.RGBA(255, 255, 255, 0.10),

		Primary:           ui.Hex("#4e8ef7"),
		PrimaryHover:      ui.Hex("#74a8fa"),
		PrimaryActive:     ui.Hex("#3a7be8"),
		PrimarySoft:       ui.RGBA(78, 142, 247, 0.14),
		PrimaryForeground: ui.Hex("#ffffff"),
		Selection:         ui.RGBA(78, 142, 247, 0.26),
		Link:              ui.Hex("#4e8ef7"),
		LinkHover:         ui.Hex("#74a8fa"),
		Danger:            ui.Hex("#f87171"),
		DangerSoft:        ui.RGBA(248, 113, 113, 0.14),
		Success:           ui.Hex("#34c759"),
		Warning:           ui.Hex("#fbbf24"),

		DiffAddBg:   ui.RGBA(34, 197, 94, 0.16),
		DiffAddText: ui.Hex("#86efac"),
		DiffDelBg:   ui.RGBA(248, 113, 113, 0.16),
		DiffDelText: ui.Hex("#fca5a5"),

		TextColors:      quietTextColors(ui.Hex("#f0f0f2")),
		HighlightColors: quietHighlightColors(true),

		StickyTones: map[string]ToneColors{
			"sun":  {Name: "sun", Label: "暖阳", Bg: ui.Hex("#3c341d"), Border: ui.Hex("#5d502b"), Text: ui.Hex("#f5e7b5"), Accent: ui.Hex("#fbbf24")},
			"mint": {Name: "mint", Label: "薄荷", Bg: ui.Hex("#1e362a"), Border: ui.Hex("#315744"), Text: ui.Hex("#c5edd6"), Accent: ui.Hex("#34c759")},
			"sky":  {Name: "sky", Label: "天青", Bg: ui.Hex("#1d2f45"), Border: ui.Hex("#314f73"), Text: ui.Hex("#c7e0fc"), Accent: ui.Hex("#4e8ef7")},
			"rose": {Name: "rose", Label: "柔雾", Bg: ui.Hex("#3e222a"), Border: ui.Hex("#633743"), Text: ui.Hex("#f7cad3"), Accent: ui.Hex("#fb7185")},
			"sand": {Name: "sand", Label: "米纸", Bg: ui.Hex("#312e29"), Border: ui.Hex("#4e4941"), Text: ui.Hex("#e6dfd3"), Accent: ui.Hex("#b8a88a")},
		},

		Callouts: map[string]ToneColors{
			"info": {Name: "info", Label: "信息", Bg: ui.RGBA(78, 142, 247, 0.10), Border: ui.RGBA(78, 142, 247, 0.22), Text: ui.Hex("#f0f0f2"), Accent: ui.Hex("#4e8ef7")},
			"tip":  {Name: "tip", Label: "提示", Bg: ui.RGBA(52, 199, 89, 0.09), Border: ui.RGBA(52, 199, 89, 0.20), Text: ui.Hex("#f0f0f2"), Accent: ui.Hex("#34c759")},
			"warn": {Name: "warn", Label: "注意", Bg: ui.RGBA(251, 191, 36, 0.10), Border: ui.RGBA(251, 191, 36, 0.22), Text: ui.Hex("#f0f0f2"), Accent: ui.Hex("#fbbf24")},
			"note": {Name: "note", Label: "随记", Bg: ui.RGBA(255, 255, 255, 0.045), Border: ui.RGBA(255, 255, 255, 0.10), Text: ui.Hex("#f0f0f2"), Accent: ui.Hex("#9d9da3")},
		},

		WhiteboardBg:  ui.Hex("#171718"),
		WhiteboardDot: ui.RGBA(255, 255, 255, 0.11),

		WhiteboardStrokes: []ColorSwatch{
			{Name: "ink", Label: "墨黑", Hex: "#f0f0f2", Color: ui.Hex("#f0f0f2")},
			{Name: "#64748b", Label: "石板灰", Hex: "#94a3b8", Color: ui.Hex("#94a3b8")},
			{Name: "#336df4", Label: "靛蓝", Hex: "#4e8ef7", Color: ui.Hex("#4e8ef7")},
			{Name: "#10b981", Label: "松绿", Hex: "#34c759", Color: ui.Hex("#34c759")},
			{Name: "#d97706", Label: "琥珀", Hex: "#fbbf24", Color: ui.Hex("#fbbf24")},
			{Name: "#e11d48", Label: "朱红", Hex: "#fb7185", Color: ui.Hex("#fb7185")},
			{Name: "#7c3aed", Label: "雅紫", Hex: "#a78bfa", Color: ui.Hex("#a78bfa")},
		},
		WhiteboardFills: []ColorSwatch{
			{Name: "transparent", Label: "透明", Hex: "transparent", Color: ui.Transparent},
			{Name: "paper", Label: "纸白", Hex: "#242426", Color: ui.Hex("#242426")},
			{Name: "tint-gray", Label: "浅灰", Hex: "#2a2b2f", Color: ui.Hex("#2a2b2f")},
			{Name: "tint-blue", Label: "淡蓝", Hex: "#1e2c44", Color: ui.Hex("#1e2c44")},
			{Name: "tint-green", Label: "淡绿", Hex: "#1c3328", Color: ui.Hex("#1c3328")},
			{Name: "tint-amber", Label: "暖米", Hex: "#382f1e", Color: ui.Hex("#382f1e")},
			{Name: "tint-rose", Label: "柔粉", Hex: "#3a2229", Color: ui.Hex("#3a2229")},
			{Name: "tint-violet", Label: "浅紫", Hex: "#2c233f", Color: ui.Hex("#2c233f")},
		},
	}
}

// Config returns the singleton Quiet.md lobe-mygo theme Config.
func Config() *lobetheme.Config {
	return quietConfig
}

// Tokens returns a copy of the Quiet.md lobe-mygo Tokens for light or dark mode.
func Tokens(dark bool) *lobetheme.Tokens {
	return quietConfig.Tokens(dark)
}

// TokensOf returns the active lobe-mygo Tokens for the current frame context.
func TokensOf(c *ui.Context) *lobetheme.Tokens {
	return lobetheme.TokensOf(c)
}

// IsDark resolves whether the effective appearance for mode is dark.
func IsDark(c *ui.Context, mode ThemeMode) bool {
	switch ParseThemeMode(string(mode)) {
	case ThemeLight:
		return false
	case ThemeDark:
		return true
	default:
		return c != nil && c.Theme().Dark
	}
}

// Apply sets the Quiet.md lobe-mygo theme on the current MyGo UI frame according to mode.
func Apply(c *ui.Context, mode ThemeMode) {
	if c == nil {
		return
	}
	switch ParseThemeMode(string(mode)) {
	case ThemeLight:
		c.SetTheme(quietConfig.Theme(false))
	case ThemeDark:
		c.SetTheme(quietConfig.Theme(true))
	default:
		quietConfig.Apply(c)
	}
}

// PaletteFor returns the full Quiet.md Palette for light or dark appearance.
func PaletteFor(dark bool) Palette {
	if dark {
		return darkPalette
	}
	return lightPalette
}

// PaletteOf returns the Quiet.md Palette matching the current context theme.
func PaletteOf(c *ui.Context) Palette {
	if c != nil && c.Theme().Dark {
		return darkPalette
	}
	return lightPalette
}

func tryParseHex(s string) (ui.Color, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	var v [8]uint8
	for i := 0; i < len(h) && i < len(v); i++ {
		c := h[i]
		switch {
		case '0' <= c && c <= '9':
			v[i] = c - '0'
		case 'a' <= c && c <= 'f':
			v[i] = c - 'a' + 10
		case 'A' <= c && c <= 'F':
			v[i] = c - 'A' + 10
		default:
			return ui.Color{}, false
		}
	}
	switch len(h) {
	case 3, 4:
		a := uint8(15)
		if len(h) == 4 {
			a = v[3]
		}
		return ui.Color{R: v[0] * 17, G: v[1] * 17, B: v[2] * 17, A: a * 17}, true
	case 6, 8:
		a := uint8(255)
		if len(h) == 8 {
			a = v[6]<<4 | v[7]
		}
		return ui.Color{R: v[0]<<4 | v[1], G: v[2]<<4 | v[3], B: v[4]<<4 | v[5], A: a}, true
	default:
		return ui.Color{}, false
	}
}
