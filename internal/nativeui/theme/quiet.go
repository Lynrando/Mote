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

	// Ink
	Text          ui.Color
	TextSecondary ui.Color
	TextTertiary  ui.Color
	TextFaint     ui.Color
	IconPrimary   ui.Color

	// Hairline borders (0.5px affectUI rings)
	Border       ui.Color
	BorderSubtle ui.Color
	BorderStrong ui.Color
	BorderCode   ui.Color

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

	// Quiet.md Light Paper core tokens
	t.BgLayout = ui.Hex("#eff0f1")
	t.BgBase = ui.Hex("#ffffff")
	t.BgContainer = ui.Hex("#ffffff")
	t.BgContainerSecondary = ui.Hex("#f7f7f7")
	t.BgElevated = ui.Hex("#ffffff")
	t.BgTextHover = ui.RGBA(15, 23, 42, 0.045)
	t.BgTextActive = ui.RGBA(15, 23, 42, 0.075)

	t.Text = ui.Hex("#1f2329")
	t.TextBase = ui.Hex("#1f2329")
	t.TextHeading = ui.Hex("#1f2329")
	t.TextLabel = ui.Hex("#5c6370")
	t.TextSecondary = ui.Hex("#5c6370")
	t.TextDescription = ui.Hex("#5c6370")
	t.TextTertiary = ui.Hex("#8c939f")
	t.TextPlaceholder = ui.Hex("#8c939f")
	t.TextQuaternary = ui.RGBA(31, 35, 41, 0.28)
	t.TextLightSolid = ui.Hex("#ffffff")
	t.Icon = ui.Hex("#5c6370")
	t.IconHover = ui.Hex("#1f2329")

	t.Border = ui.RGBA(15, 23, 42, 0.08)
	t.BorderSecondary = ui.RGBA(15, 23, 42, 0.17)
	t.Split = ui.RGBA(15, 23, 42, 0.07)
	t.Fill = ui.RGBA(15, 23, 42, 0.08)
	t.FillSecondary = ui.RGBA(15, 23, 42, 0.055)
	t.FillTertiary = ui.RGBA(15, 23, 42, 0.035)
	t.FillQuaternary = ui.RGBA(15, 23, 42, 0.02)

	t.Primary = ui.Hex("#2f6fed")
	t.PrimaryHover = ui.Hex("#255dd6")
	t.PrimaryActive = ui.Hex("#1e4fc0")
	t.PrimaryForeground = ui.Hex("#ffffff")
	t.PrimaryText = ui.Hex("#2f6fed")
	t.PrimaryTextHover = ui.Hex("#255dd6")
	t.PrimaryTextActive = ui.Hex("#1e4fc0")
	t.PrimaryBg = ui.RGBA(47, 111, 237, 0.10)
	t.PrimaryBgHover = ui.RGBA(47, 111, 237, 0.16)
	t.PrimaryBorder = ui.RGBA(47, 111, 237, 0.28)
	t.PrimaryBorderHover = ui.RGBA(47, 111, 237, 0.42)

	t.Info = ui.Hex("#2f6fed")
	t.Link = ui.Hex("#105592")
	t.LinkHover = ui.Hex("#144571")
	t.LinkActive = ui.Hex("#0d385c")
	t.Error = ui.Hex("#d93025")
	t.ErrorBg = ui.RGBA(217, 48, 37, 0.09)
	t.Success = ui.Hex("#16a34a")
	t.Warning = ui.Hex("#d97706")
	t.Yellow9 = ui.RGBA(47, 111, 237, 0.20) // text selection highlight

	t.FontSize = 14
	t.BorderRadius = 8
	t.BorderRadiusLG = 12
	t.BorderRadiusSM = 6
	t.BorderRadiusXS = 4
	t.LineWidth = 0.5
	return t
}

func buildQuietDarkTokens() lobetheme.Tokens {
	t := *lobetheme.Dark()
	t.Dark = true

	// Quiet.md Dark Paper core tokens
	t.BgLayout = ui.Hex("#181819")
	t.BgBase = ui.Hex("#181819")
	t.BgContainer = ui.Hex("#1c1c1c")
	t.BgContainerSecondary = ui.Hex("#242426")
	t.BgElevated = ui.Hex("#232325")
	t.BgTextHover = ui.RGBA(255, 255, 255, 0.06)
	t.BgTextActive = ui.RGBA(255, 255, 255, 0.10)

	t.Text = ui.Hex("#ececed")
	t.TextBase = ui.Hex("#ececed")
	t.TextHeading = ui.Hex("#ececed")
	t.TextLabel = ui.Hex("#a1a1aa")
	t.TextSecondary = ui.Hex("#a1a1aa")
	t.TextDescription = ui.Hex("#a1a1aa")
	t.TextTertiary = ui.Hex("#71717a")
	t.TextPlaceholder = ui.Hex("#71717a")
	t.TextQuaternary = ui.RGBA(236, 236, 237, 0.26)
	t.TextLightSolid = ui.Hex("#ffffff")
	t.Icon = ui.Hex("#a1a1aa")
	t.IconHover = ui.Hex("#ececed")

	t.Border = ui.RGBA(255, 255, 255, 0.09)
	t.BorderSecondary = ui.RGBA(255, 255, 255, 0.21)
	t.Split = ui.RGBA(255, 255, 255, 0.08)
	t.Fill = ui.RGBA(255, 255, 255, 0.12)
	t.FillSecondary = ui.RGBA(255, 255, 255, 0.08)
	t.FillTertiary = ui.RGBA(255, 255, 255, 0.05)
	t.FillQuaternary = ui.RGBA(255, 255, 255, 0.03)

	t.Primary = ui.Hex("#5b8ff9")
	t.PrimaryHover = ui.Hex("#74a2fb")
	t.PrimaryActive = ui.Hex("#447be8")
	t.PrimaryForeground = ui.Hex("#ffffff")
	t.PrimaryText = ui.Hex("#5b8ff9")
	t.PrimaryTextHover = ui.Hex("#74a2fb")
	t.PrimaryTextActive = ui.Hex("#447be8")
	t.PrimaryBg = ui.RGBA(91, 143, 249, 0.16)
	t.PrimaryBgHover = ui.RGBA(91, 143, 249, 0.24)
	t.PrimaryBorder = ui.RGBA(91, 143, 249, 0.34)
	t.PrimaryBorderHover = ui.RGBA(91, 143, 249, 0.48)

	t.Info = ui.Hex("#5b8ff9")
	t.Link = ui.Hex("#7ab8f5")
	t.LinkHover = ui.Hex("#a1cdfa")
	t.LinkActive = ui.Hex("#5b8ff9")
	t.Error = ui.Hex("#f87171")
	t.ErrorBg = ui.RGBA(248, 113, 113, 0.14)
	t.Success = ui.Hex("#34d399")
	t.Warning = ui.Hex("#fbbf24")
	t.Yellow9 = ui.RGBA(91, 143, 249, 0.28) // text selection highlight

	t.FontSize = 14
	t.BorderRadius = 8
	t.BorderRadiusLG = 12
	t.BorderRadiusSM = 6
	t.BorderRadiusXS = 4
	t.LineWidth = 0.5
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

		BgLayout:     ui.Hex("#eff0f1"),
		BgSidebar:    ui.Hex("#eff0f1"),
		BgContainer:  ui.Hex("#ffffff"),
		BgPaper:      ui.Hex("#ffffff"),
		BgElevated:   ui.Hex("#ffffff"),
		BgSubtle:     ui.Hex("#f7f7f7"),
		BgCode:       ui.Hex("#fbfbfb"),
		BgCodeHeader: ui.Hex("#f8f8f8"),
		BgInlineCode: ui.Hex("#f8f8f8"),
		BgHover:      ui.RGBA(15, 23, 42, 0.045),
		BgActive:     ui.RGBA(15, 23, 42, 0.072),

		Text:          ui.Hex("#1f2329"),
		TextSecondary: ui.Hex("#5c6370"),
		TextTertiary:  ui.Hex("#8c939f"),
		TextFaint:     ui.RGBA(31, 35, 41, 0.28),
		IconPrimary:   ui.Hex("#191919"),

		Border:       ui.RGBA(15, 23, 42, 0.08),
		BorderSubtle: ui.RGBA(15, 23, 42, 0.06),
		BorderStrong: ui.RGBA(15, 23, 42, 0.16),
		BorderCode:   ui.Hex("#eaebeb"),

		Primary:           ui.Hex("#2f6fed"),
		PrimaryHover:      ui.Hex("#255dd6"),
		PrimaryActive:     ui.Hex("#1e4fc0"),
		PrimarySoft:       ui.RGBA(47, 111, 237, 0.10),
		PrimaryForeground: ui.Hex("#ffffff"),
		Selection:         ui.RGBA(47, 111, 237, 0.20),
		Link:              ui.Hex("#105592"),
		LinkHover:         ui.Hex("#144571"),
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
			"sky":  {Name: "sky", Label: "天青", Bg: ui.Hex("#e1effd"), Border: ui.Hex("#b5d4f5"), Text: ui.Hex("#1a3454"), Accent: ui.Hex("#2f6fed")},
			"rose": {Name: "rose", Label: "柔雾", Bg: ui.Hex("#fce6ea"), Border: ui.Hex("#efc0c9"), Text: ui.Hex("#4c1d28"), Accent: ui.Hex("#e11d48")},
			"sand": {Name: "sand", Label: "米纸", Bg: ui.Hex("#f3efe6"), Border: ui.Hex("#dcd5c6"), Text: ui.Hex("#332f28"), Accent: ui.Hex("#8c7a5b")},
		},

		Callouts: map[string]ToneColors{
			"info": {Name: "info", Label: "信息", Bg: ui.Hex("#f4f7fc"), Border: ui.RGBA(47, 111, 237, 0.16), Text: ui.Hex("#1f2329"), Accent: ui.Hex("#2f6fed")},
			"tip":  {Name: "tip", Label: "提示", Bg: ui.Hex("#f3faf6"), Border: ui.RGBA(22, 163, 74, 0.16), Text: ui.Hex("#1f2329"), Accent: ui.Hex("#22c55e")},
			"warn": {Name: "warn", Label: "注意", Bg: ui.Hex("#fcf8ef"), Border: ui.RGBA(217, 119, 6, 0.18), Text: ui.Hex("#1f2329"), Accent: ui.Hex("#d97706")},
			"note": {Name: "note", Label: "随记", Bg: ui.Hex("#f7f7f7"), Border: ui.RGBA(15, 23, 42, 0.08), Text: ui.Hex("#1f2329"), Accent: ui.Hex("#5c6370")},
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

		BgLayout:     ui.Hex("#181819"),
		BgSidebar:    ui.Hex("#181819"),
		BgContainer:  ui.Hex("#1c1c1c"),
		BgPaper:      ui.Hex("#1c1c1c"),
		BgElevated:   ui.Hex("#232325"),
		BgSubtle:     ui.Hex("#242426"),
		BgCode:       ui.Hex("#212123"),
		BgCodeHeader: ui.Hex("#262629"),
		BgInlineCode: ui.RGBA(255, 255, 255, 0.08),
		BgHover:      ui.RGBA(255, 255, 255, 0.06),
		BgActive:     ui.RGBA(255, 255, 255, 0.10),

		Text:          ui.Hex("#ececed"),
		TextSecondary: ui.Hex("#a1a1aa"),
		TextTertiary:  ui.Hex("#71717a"),
		TextFaint:     ui.RGBA(236, 236, 237, 0.26),
		IconPrimary:   ui.Hex("#e4e4e7"),

		Border:       ui.RGBA(255, 255, 255, 0.09),
		BorderSubtle: ui.RGBA(255, 255, 255, 0.07),
		BorderStrong: ui.RGBA(255, 255, 255, 0.18),
		BorderCode:   ui.RGBA(255, 255, 255, 0.09),

		Primary:           ui.Hex("#5b8ff9"),
		PrimaryHover:      ui.Hex("#74a2fb"),
		PrimaryActive:     ui.Hex("#447be8"),
		PrimarySoft:       ui.RGBA(91, 143, 249, 0.16),
		PrimaryForeground: ui.Hex("#ffffff"),
		Selection:         ui.RGBA(91, 143, 249, 0.28),
		Link:              ui.Hex("#7ab8f5"),
		LinkHover:         ui.Hex("#a1cdfa"),
		Danger:            ui.Hex("#f87171"),
		DangerSoft:        ui.RGBA(248, 113, 113, 0.14),
		Success:           ui.Hex("#34d399"),
		Warning:           ui.Hex("#fbbf24"),

		DiffAddBg:   ui.RGBA(34, 197, 94, 0.16),
		DiffAddText: ui.Hex("#86efac"),
		DiffDelBg:   ui.RGBA(248, 113, 113, 0.16),
		DiffDelText: ui.Hex("#fca5a5"),

		TextColors:      quietTextColors(ui.Hex("#ececed")),
		HighlightColors: quietHighlightColors(true),

		StickyTones: map[string]ToneColors{
			"sun":  {Name: "sun", Label: "暖阳", Bg: ui.Hex("#3c341d"), Border: ui.Hex("#5d502b"), Text: ui.Hex("#f5e7b5"), Accent: ui.Hex("#fbbf24")},
			"mint": {Name: "mint", Label: "薄荷", Bg: ui.Hex("#1e362a"), Border: ui.Hex("#315744"), Text: ui.Hex("#c5edd6"), Accent: ui.Hex("#34d399")},
			"sky":  {Name: "sky", Label: "天青", Bg: ui.Hex("#1d2f45"), Border: ui.Hex("#314f73"), Text: ui.Hex("#c7e0fc"), Accent: ui.Hex("#6096fb")},
			"rose": {Name: "rose", Label: "柔雾", Bg: ui.Hex("#3e222a"), Border: ui.Hex("#633743"), Text: ui.Hex("#f7cad3"), Accent: ui.Hex("#fb7185")},
			"sand": {Name: "sand", Label: "米纸", Bg: ui.Hex("#312e29"), Border: ui.Hex("#4e4941"), Text: ui.Hex("#e6dfd3"), Accent: ui.Hex("#b8a88a")},
		},

		Callouts: map[string]ToneColors{
			"info": {Name: "info", Label: "信息", Bg: ui.RGBA(91, 143, 249, 0.10), Border: ui.RGBA(91, 143, 249, 0.22), Text: ui.Hex("#ececed"), Accent: ui.Hex("#5b8ff9")},
			"tip":  {Name: "tip", Label: "提示", Bg: ui.RGBA(52, 211, 153, 0.09), Border: ui.RGBA(52, 211, 153, 0.20), Text: ui.Hex("#ececed"), Accent: ui.Hex("#34d399")},
			"warn": {Name: "warn", Label: "注意", Bg: ui.RGBA(251, 191, 36, 0.10), Border: ui.RGBA(251, 191, 36, 0.22), Text: ui.Hex("#ececed"), Accent: ui.Hex("#fbbf24")},
			"note": {Name: "note", Label: "随记", Bg: ui.RGBA(255, 255, 255, 0.045), Border: ui.RGBA(255, 255, 255, 0.10), Text: ui.Hex("#ececed"), Accent: ui.Hex("#a1a1aa")},
		},

		WhiteboardBg:  ui.Hex("#161617"),
		WhiteboardDot: ui.RGBA(255, 255, 255, 0.11),

		WhiteboardStrokes: []ColorSwatch{
			{Name: "ink", Label: "墨黑", Hex: "#ececed", Color: ui.Hex("#ececed")},
			{Name: "#64748b", Label: "石板灰", Hex: "#94a3b8", Color: ui.Hex("#94a3b8")},
			{Name: "#336df4", Label: "靛蓝", Hex: "#6096fb", Color: ui.Hex("#6096fb")},
			{Name: "#10b981", Label: "松绿", Hex: "#34d399", Color: ui.Hex("#34d399")},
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
