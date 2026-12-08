package whiteboard

import (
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
	fillLookup   map[string]ui.Color
}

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
				{Name: "#10b981", Label: "Emerald", Hex: "#34d399", Color: ui.Hex("#34d399")},
				{Name: "#d97706", Label: "Amber", Hex: "#fbbf24", Color: ui.Hex("#fbbf24")},
				{Name: "#e11d48", Label: "Rose", Hex: "#fb7185", Color: ui.Hex("#fb7185")},
				{Name: "#7c3aed", Label: "Violet", Hex: "#a78bfa", Color: ui.Hex("#a78bfa")},
			}
			pal.StrokeSwatches = []ColorSwatch{
				pal.Strokes[0],
				pal.Strokes[2],
				pal.Strokes[3],
				pal.Strokes[4],
				pal.Strokes[5],
				pal.Strokes[6],
			}
			pal.Fills = []ColorSwatch{
				{Name: "transparent", Label: "Transparent", Hex: "transparent", Color: ui.Transparent},
				{Name: "paper", Label: "Paper", Hex: ColorToHex(card), Color: card},
				{Name: "tint-gray", Label: "Gray", Hex: "#2c2d31", Color: ui.Hex("#2c2d31")},
				{Name: "tint-blue", Label: "Sky", Hex: "#1e2c44", Color: ui.Hex("#1e2c44")},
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
				{Name: "#10b981", Label: "Emerald", Hex: "#10b981", Color: ui.Hex("#10b981")},
				{Name: "#d97706", Label: "Amber", Hex: "#d97706", Color: ui.Hex("#d97706")},
				{Name: "#e11d48", Label: "Rose", Hex: "#e11d48", Color: ui.Hex("#e11d48")},
				{Name: "#7c3aed", Label: "Violet", Hex: "#7c3aed", Color: ui.Hex("#7c3aed")},
			}
			pal.StrokeSwatches = []ColorSwatch{
				pal.Strokes[0],
				pal.Strokes[2],
				pal.Strokes[3],
				pal.Strokes[4],
				pal.Strokes[5],
				pal.Strokes[6],
			}
			pal.Fills = []ColorSwatch{
				{Name: "transparent", Label: "Transparent", Hex: "transparent", Color: ui.Transparent},
				{Name: "paper", Label: "Paper", Hex: ColorToHex(card), Color: card},
				{Name: "tint-gray", Label: "Gray", Hex: "#f2f3f5", Color: ui.Hex("#f2f3f5")},
				{Name: "tint-blue", Label: "Sky", Hex: "#edf3ff", Color: ui.Hex("#edf3ff")},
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
	pal.strokeLookup = make(map[string]ui.Color, len(pal.Strokes)*2)
	for _, sw := range pal.Strokes {
		pal.strokeLookup[strings.ToLower(sw.Name)] = sw.Color
		pal.strokeLookup[strings.ToLower(sw.Hex)] = sw.Color
	}
	pal.fillLookup = make(map[string]ui.Color, len(pal.Fills)*2)
	for _, sw := range pal.Fills {
		pal.fillLookup[strings.ToLower(sw.Name)] = sw.Color
		pal.fillLookup[strings.ToLower(sw.Hex)] = sw.Color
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
		for _, sw := range p.Strokes {
			if strings.EqualFold(sw.Name, c) || strings.EqualFold(sw.Hex, c) {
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
		for _, sw := range p.Fills {
			if strings.EqualFold(sw.Name, c) || strings.EqualFold(sw.Hex, c) {
				return sw.Color
			}
		}
	}
	if parsed, ok := tryParseHex(c); ok {
		return parsed
	}
	return ui.Transparent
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
