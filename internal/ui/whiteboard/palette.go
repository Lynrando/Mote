package whiteboard

import (
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

// StickyToneOrder defines the canonical display order of Mote sticky notes.
var StickyToneOrder = []string{"sun", "mint", "sky", "rose", "sand"}

// ColorSwatch describes a named stroke or fill swatch in the whiteboard palette.
type ColorSwatch struct {
	Name  string
	Label string
	Hex   string
	Color ui.Color
}

// ToneColors holds the background, border, text, and accent colors for a sticky note tone.
type ToneColors struct {
	Name   string
	Label  string
	Bg     ui.Color
	Border ui.Color
	Text   ui.Color
	Accent ui.Color
}

// BoardPalette bundles the theme-aware Mote canvas and element colors resolved
// exclusively through internal/theme and internal/design tokens.
type BoardPalette struct {
	Dark bool

	CanvasBg     ui.Color
	CanvasDot    ui.Color
	CardBg       ui.Color
	CardSubtle   ui.Color
	Text         ui.Color
	TextMuted    ui.Color
	TextSubtle   ui.Color
	Border       ui.Color
	BorderStrong ui.Color
	Primary      ui.Color
	PrimaryFg    ui.Color
	PrimarySoft  ui.Color
	Selection    ui.Color
	Danger       ui.Color
	DangerSoft   ui.Color

	Strokes        []ColorSwatch
	StrokeSwatches []ColorSwatch
	Fills          []ColorSwatch
	StickyTones    map[string]ToneColors

	strokeLookup map[string]ui.Color
	textLookup   map[string]ui.Color
	fillLookup   map[string]ui.Color
}

var (
	// strokePresetAliases maps both Light and Dark preset stroke hexes to their canonical stroke Name.
	strokePresetAliases = map[string]string{
		"#64748b": "#64748b",
		"#94a3b8": "#64748b",
		"#336df4": "#336df4",
		"#60a5fa": "#336df4",
		"#10b981": "#10b981",
		"#047857": "#10b981",
		"#34d399": "#10b981",
		"#d97706": "#d97706",
		"#b45309": "#d97706",
		"#fbbf24": "#d97706",
		"#e11d48": "#e11d48",
		"#fb7185": "#e11d48",
		"#7c3aed": "#7c3aed",
		"#a78bfa": "#7c3aed",
	}
	// lightTextOverrides darkens vivid Light-mode strokes used as standalone ElementText so every
	// preset swatch clears WCAG AA (>= 4.5:1) contrast on a pure white canvas.
	lightTextOverrides = map[string]ui.Color{
		"#10b981": ui.Hex("#047857"), // 5.48:1 on #ffffff
		"#d97706": ui.Hex("#b45309"), // 5.02:1 on #ffffff
	}
	// fillPresetAliases maps both Light and Dark preset fill hexes to their semantic token name.
	fillPresetAliases = map[string]string{
		"#f2f3f5": "tint-gray",
		"#2c2d31": "tint-gray",
		"#edf3ff": "tint-blue",
		"#1e2c44": "tint-blue",
		"#eaf7f0": "tint-green",
		"#1c3328": "tint-green",
		"#fcf4e3": "tint-amber",
		"#382f1e": "tint-amber",
		"#fcecef": "tint-rose",
		"#3a2229": "tint-rose",
		"#f3effd": "tint-violet",
		"#2c233f": "tint-violet",
	}
)

type paletteCacheKey struct {
	dark        bool
	bgBody      ui.Color
	primary     ui.Color
	primaryFg   ui.Color
	primarySoft ui.Color
	fg          ui.Color
	card        ui.Color
	border      ui.Color
}

var (
	paletteCacheMu sync.RWMutex
	paletteCache   = make(map[paletteCacheKey]BoardPalette, 8)
)

// PaletteFor resolves the Mote whiteboard palette for light (dark=false) or dark (dark=true).
func PaletteFor(dark bool) BoardPalette {
	var key paletteCacheKey
	theme.WithDark(dark, func() {
		key = paletteCacheKey{
			dark:        dark,
			bgBody:      theme.BgBody(),
			primary:     design.ColorBrandAccent(),
			primaryFg:   design.ColorBrandAccentForeground(),
			primarySoft: design.ColorBrandAccentSoft(),
			fg:          design.ColorForeground(),
			card:        design.ColorCard(),
			border:      design.ColorBorder(),
		}
	})
	paletteCacheMu.RLock()
	if cached, ok := paletteCache[key]; ok {
		paletteCacheMu.RUnlock()
		return cached
	}
	paletteCacheMu.RUnlock()

	var pal BoardPalette
	theme.WithDark(dark, func() {
		primary := key.primary
		fg := key.fg
		mutedFg := design.ColorMutedForeground()
		card := key.card
		border := key.border
		inputBorder := design.ColorInput()

		// Subtle dot grid adapted cleanly to theme.BgBody() and design.ColorBorder().
		dot := border
		if dark {
			dot = design.Alpha(fg, 0.12)
		}

		// Subtle secondary surface inside cards (folder chips, compact action pills).
		subtle := design.ColorMuted()
		if dark {
			subtle = design.Alpha(fg, 0.08)
		}

		pal = BoardPalette{
			Dark:         dark,
			CanvasBg:     theme.BgBody(),
			CanvasDot:    dot,
			CardBg:       card,
			CardSubtle:   subtle,
			Text:         fg,
			TextMuted:    mutedFg,
			TextSubtle:   design.Alpha(mutedFg, 0.85),
			Border:       border,
			BorderStrong: inputBorder,
			Primary:      primary,
			PrimaryFg:    key.primaryFg,
			PrimarySoft:  key.primarySoft,
			Selection:    key.primarySoft,
			Danger:       design.ColorDestructive(),
			DangerSoft:   design.ColorDestructiveSoft(),
		}

		if dark {
			pal.Strokes = []ColorSwatch{
				{Name: "ink", Label: "Ink", Hex: ColorToHex(fg), Color: fg},
				{Name: "#64748b", Label: "Slate", Hex: "#94a3b8", Color: ui.Hex("#94a3b8")},
				{Name: "#336df4", Label: "Blue", Hex: "#60a5fa", Color: ui.Hex("#60a5fa")},
				{Name: "#10b981", Label: "Green", Hex: "#34d399", Color: ui.Hex("#34d399")},
				{Name: "#d97706", Label: "Amber", Hex: "#fbbf24", Color: ui.Hex("#fbbf24")},
				{Name: "#e11d48", Label: "Pink", Hex: "#fb7185", Color: ui.Hex("#fb7185")},
				{Name: "#7c3aed", Label: "Purple", Hex: "#a78bfa", Color: ui.Hex("#a78bfa")},
			}
			pal.StrokeSwatches = append([]ColorSwatch(nil), pal.Strokes...)
			pal.Fills = []ColorSwatch{
				{Name: "transparent", Label: "Transparent", Hex: "transparent", Color: ui.Transparent},
				{Name: "paper", Label: "Paper", Hex: ColorToHex(card), Color: card},
				{Name: "tint-gray", Label: "Gray", Hex: "#2c2d31", Color: ui.Hex("#2c2d31")},
				{Name: "tint-blue", Label: "Blue", Hex: "#1e2c44", Color: ui.Hex("#1e2c44")},
				{Name: "tint-green", Label: "Green", Hex: "#1c3328", Color: ui.Hex("#1c3328")},
				{Name: "tint-amber", Label: "Amber", Hex: "#382f1e", Color: ui.Hex("#382f1e")},
				{Name: "tint-rose", Label: "Pink", Hex: "#3a2229", Color: ui.Hex("#3a2229")},
				{Name: "tint-violet", Label: "Purple", Hex: "#2c233f", Color: ui.Hex("#2c233f")},
			}
			pal.StickyTones = map[string]ToneColors{
				"sun":  {Name: "sun", Label: "Yellow", Bg: ui.Hex("#3c341d"), Border: ui.Hex("#5d502b"), Text: ui.Hex("#f5e7b5"), Accent: ui.Hex("#fbbf24")},
				"mint": {Name: "mint", Label: "Green", Bg: ui.Hex("#1e362a"), Border: ui.Hex("#315744"), Text: ui.Hex("#c5edd6"), Accent: ui.Hex("#34c759")},
				"sky":  {Name: "sky", Label: "Sky", Bg: ui.Hex("#1d2f45"), Border: ui.Hex("#314f73"), Text: ui.Hex("#c7e0fc"), Accent: ui.Hex("#60a5fa")},
				"rose": {Name: "rose", Label: "Pink", Bg: ui.Hex("#3e222a"), Border: ui.Hex("#633743"), Text: ui.Hex("#f7cad3"), Accent: ui.Hex("#fb7185")},
				"sand": {Name: "sand", Label: "Gray", Bg: ui.Hex("#312e29"), Border: ui.Hex("#4e4941"), Text: ui.Hex("#e6dfd3"), Accent: ui.Hex("#b8a88a")},
			}
		} else {
			pal.Strokes = []ColorSwatch{
				{Name: "ink", Label: "Ink", Hex: ColorToHex(fg), Color: fg},
				{Name: "#64748b", Label: "Slate", Hex: "#64748b", Color: ui.Hex("#64748b")},
				{Name: "#336df4", Label: "Blue", Hex: "#336df4", Color: ui.Hex("#336df4")},
				{Name: "#10b981", Label: "Green", Hex: "#10b981", Color: ui.Hex("#10b981")},
				{Name: "#d97706", Label: "Amber", Hex: "#d97706", Color: ui.Hex("#d97706")},
				{Name: "#e11d48", Label: "Pink", Hex: "#e11d48", Color: ui.Hex("#e11d48")},
				{Name: "#7c3aed", Label: "Purple", Hex: "#7c3aed", Color: ui.Hex("#7c3aed")},
			}
			pal.StrokeSwatches = append([]ColorSwatch(nil), pal.Strokes...)
			pal.Fills = []ColorSwatch{
				{Name: "transparent", Label: "Transparent", Hex: "transparent", Color: ui.Transparent},
				{Name: "paper", Label: "Paper", Hex: ColorToHex(card), Color: card},
				{Name: "tint-gray", Label: "Gray", Hex: "#f2f3f5", Color: ui.Hex("#f2f3f5")},
				{Name: "tint-blue", Label: "Blue", Hex: "#edf3ff", Color: ui.Hex("#edf3ff")},
				{Name: "tint-green", Label: "Green", Hex: "#eaf7f0", Color: ui.Hex("#eaf7f0")},
				{Name: "tint-amber", Label: "Amber", Hex: "#fcf4e3", Color: ui.Hex("#fcf4e3")},
				{Name: "tint-rose", Label: "Pink", Hex: "#fcecef", Color: ui.Hex("#fcecef")},
				{Name: "tint-violet", Label: "Purple", Hex: "#f3effd", Color: ui.Hex("#f3effd")},
			}
			pal.StickyTones = map[string]ToneColors{
				"sun":  {Name: "sun", Label: "Yellow", Bg: ui.Hex("#fdf4cf"), Border: ui.Hex("#e8d896"), Text: ui.Hex("#3f3415"), Accent: ui.Hex("#cb912f")},
				"mint": {Name: "mint", Label: "Green", Bg: ui.Hex("#dff5e8"), Border: ui.Hex("#b2dfc6"), Text: ui.Hex("#193b29"), Accent: ui.Hex("#16a34a")},
				"sky":  {Name: "sky", Label: "Sky", Bg: ui.Hex("#e1effd"), Border: ui.Hex("#b5d4f5"), Text: ui.Hex("#1a3454"), Accent: ui.Hex("#3b78e7")},
				"rose": {Name: "rose", Label: "Pink", Bg: ui.Hex("#fce6ea"), Border: ui.Hex("#efc0c9"), Text: ui.Hex("#4c1d28"), Accent: ui.Hex("#e11d48")},
				"sand": {Name: "sand", Label: "Gray", Bg: ui.Hex("#f3efe6"), Border: ui.Hex("#dcd5c6"), Text: ui.Hex("#332f28"), Accent: ui.Hex("#8c7a5b")},
			}
		}
	})
	var oppositeCard ui.Color
	theme.WithDark(!dark, func() {
		oppositeCard = design.ColorCard()
	})
	pal.strokeLookup = make(map[string]ui.Color, len(pal.Strokes)*2+len(strokePresetAliases))
	pal.textLookup = make(map[string]ui.Color, len(pal.Strokes)*2+len(strokePresetAliases))
	for _, sw := range pal.Strokes {
		nameKey := strings.ToLower(sw.Name)
		hexKey := strings.ToLower(sw.Hex)
		pal.strokeLookup[nameKey] = sw.Color
		pal.strokeLookup[hexKey] = sw.Color
		textCol := sw.Color
		if !dark {
			if override, ok := lightTextOverrides[nameKey]; ok {
				textCol = override
			}
		}
		pal.textLookup[nameKey] = textCol
		pal.textLookup[hexKey] = textCol
	}
	for alias, canonical := range strokePresetAliases {
		if col, ok := pal.strokeLookup[canonical]; ok {
			pal.strokeLookup[alias] = col
		}
		if col, ok := pal.textLookup[canonical]; ok {
			pal.textLookup[alias] = col
		}
	}
	pal.fillLookup = make(map[string]ui.Color, len(pal.Fills)*2+len(fillPresetAliases)+1)
	for _, sw := range pal.Fills {
		pal.fillLookup[strings.ToLower(sw.Name)] = sw.Color
		pal.fillLookup[strings.ToLower(sw.Hex)] = sw.Color
	}
	pal.fillLookup[strings.ToLower(ColorToHex(oppositeCard))] = pal.CardBg
	for alias, canonical := range fillPresetAliases {
		if col, ok := pal.fillLookup[canonical]; ok {
			pal.fillLookup[alias] = col
		}
	}

	paletteCacheMu.Lock()
	if len(paletteCache) >= 16 {
		clear(paletteCache)
	}
	paletteCache[key] = pal
	paletteCacheMu.Unlock()
	return pal
}

// StickyTone looks up one of the 5 Mote sticky note tones (defaults to "sun").
func (p BoardPalette) StickyTone(name string) ToneColors {
	if tc, ok := p.StickyTones[strings.ToLower(strings.TrimSpace(name))]; ok {
		return tc
	}
	return p.StickyTones["sun"]
}

// ResolveStroke maps a persisted stroke color token ("ink" or hex) to a theme-aware ui.Color.
func (p BoardPalette) ResolveStroke(raw string) ui.Color {
	if raw == "" || raw == "ink" {
		return p.Text
	}
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" || c == "ink" || c == "#1f2329" || c == "#191919" || c == "#000000" || c == "#0a0a0a" {
		return p.Text
	}
	if p.strokeLookup != nil {
		if col, ok := p.strokeLookup[c]; ok {
			return col
		}
	} else {
		canonical := strokePresetAliases[c]
		for _, sw := range p.Strokes {
			if strings.EqualFold(sw.Name, c) || strings.EqualFold(sw.Hex, c) || (canonical != "" && strings.EqualFold(sw.Name, canonical)) {
				return sw.Color
			}
		}
	}
	if parsed, ok := tryParseHex(c); ok {
		return parsed
	}
	return p.Text
}

// ResolveTextColor maps a persisted stroke color token for standalone ElementText to an
// accessible, theme-aware ui.Color. In Light mode, preset Green and Amber map to darkened
// variants (#047857 and #b45309) meeting WCAG AA (>= 4.5:1) against white surfaces.
func (p BoardPalette) ResolveTextColor(raw string) ui.Color {
	if raw == "" || raw == "ink" {
		return p.Text
	}
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" || c == "ink" || c == "#1f2329" || c == "#191919" || c == "#000000" || c == "#0a0a0a" {
		return p.Text
	}
	if p.textLookup != nil {
		if col, ok := p.textLookup[c]; ok {
			return col
		}
	} else {
		canonical := c
		if mapped, ok := strokePresetAliases[c]; ok {
			canonical = mapped
		}
		if !p.Dark {
			if override, ok := lightTextOverrides[canonical]; ok {
				return override
			}
		}
		for _, sw := range p.Strokes {
			if strings.EqualFold(sw.Name, c) || strings.EqualFold(sw.Hex, c) || strings.EqualFold(sw.Name, canonical) {
				return sw.Color
			}
		}
	}
	if parsed, ok := tryParseHex(c); ok {
		return parsed
	}
	return p.Text
}

// ResolveFill maps a persisted fill color token ("transparent", "paper", "tint-*", or hex)
// to a theme-aware ui.Color.
func (p BoardPalette) ResolveFill(raw string) ui.Color {
	if raw == "" || raw == "transparent" || raw == "none" {
		return ui.Transparent
	}
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" || c == "transparent" || c == "none" {
		return ui.Transparent
	}
	if c == "#ffffff" || c == "#fff" {
		c = "paper"
	}
	if p.fillLookup != nil {
		if col, ok := p.fillLookup[c]; ok {
			return col
		}
	} else {
		canonical := fillPresetAliases[c]
		for _, sw := range p.Fills {
			if strings.EqualFold(sw.Name, c) || strings.EqualFold(sw.Hex, c) || (canonical != "" && strings.EqualFold(sw.Name, canonical)) {
				return sw.Color
			}
		}
	}
	if parsed, ok := tryParseHex(c); ok {
		return parsed
	}
	return ui.Transparent
}

func (p BoardPalette) isPresetFill(raw string) bool {
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" || c == "transparent" || c == "none" || c == "paper" || c == "#ffffff" || c == "#fff" {
		return true
	}
	if p.fillLookup != nil {
		_, ok := p.fillLookup[c]
		return ok
	}
	if _, ok := fillPresetAliases[c]; ok {
		return true
	}
	for _, sw := range p.Fills {
		if strings.EqualFold(sw.Name, c) || strings.EqualFold(sw.Hex, c) {
			return true
		}
	}
	return false
}

// RelativeLuminance computes the WCAG 2.1 relative luminance of c in [0, 1].
func RelativeLuminance(c ui.Color) float64 {
	linear := func(ch uint8) float64 {
		v := float64(ch) / 255.0
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}

// ContrastTextForFill picks an accessible foreground text color (dark ink or light ink)
// for a custom opaque/semi-opaque fill color, falling back to fallback for transparent fills.
func ContrastTextForFill(fill, fallback ui.Color) ui.Color {
	if fill.A < 140 {
		return fallback
	}
	if RelativeLuminance(fill) > 0.179 {
		return ui.Hex("#111827")
	}
	return ui.Hex("#f8fafc")
}

// ResolveShapeTextColor returns p.Text for transparent or theme-mapped preset fills, and selects
// a luminance-contrasting ink color when a shape carries a custom opaque fill hex.
func (p BoardPalette) ResolveShapeTextColor(rawFill string, resolvedFill ui.Color) ui.Color {
	if resolvedFill.A == 0 || p.isPresetFill(rawFill) {
		return p.Text
	}
	return ContrastTextForFill(resolvedFill, p.Text)
}

func tryParseHex(raw string) (ui.Color, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	switch len(s) {
	case 3:
		r, err1 := strconv.ParseUint(s[0:1]+s[0:1], 16, 8)
		g, err2 := strconv.ParseUint(s[1:2]+s[1:2], 16, 8)
		b, err3 := strconv.ParseUint(s[2:3]+s[2:3], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return ui.Color{}, false
		}
		return ui.RGB(uint8(r), uint8(g), uint8(b)), true
	case 6:
		r, err1 := strconv.ParseUint(s[0:2], 16, 8)
		g, err2 := strconv.ParseUint(s[2:4], 16, 8)
		b, err3 := strconv.ParseUint(s[4:6], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return ui.Color{}, false
		}
		return ui.RGB(uint8(r), uint8(g), uint8(b)), true
	case 8:
		r, err1 := strconv.ParseUint(s[0:2], 16, 8)
		g, err2 := strconv.ParseUint(s[2:4], 16, 8)
		b, err3 := strconv.ParseUint(s[4:6], 16, 8)
		a, err4 := strconv.ParseUint(s[6:8], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			return ui.Color{}, false
		}
		return ui.Color{R: uint8(r), G: uint8(g), B: uint8(b), A: uint8(a)}, true
	default:
		return ui.Color{}, false
	}
}
