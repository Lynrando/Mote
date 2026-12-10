// Package theme implements Mote's OKLab dark-mode adaptation engine,
// Craft neutral/accent palette, semantic color tokens, document hue ramps,
// and layout/typography metrics on top of pure MyGo (github.com/egoist/mygo/ui).
package theme

import (
	"math"
	"sync"

	"github.com/egoist/mygo/ui"
)

const (
	colorCacheShards      = 16
	colorCacheMaxPerShard = 256 // 16 * 256 = 4096 total entries max per cache
)

type colorContrastKey struct {
	color       uint32
	minContrast uint32 // exact math.Float32bits representation
}

type liftOnKey struct {
	fg          uint32
	bg          uint32
	minContrast uint32 // exact math.Float32bits representation
}

type colorCacheShard[K comparable] struct {
	mu sync.RWMutex
	m  map[K]ui.Color
	_  [32]byte // reduce false sharing across adjacent shards
}

type shardedColorCache[K comparable] struct {
	shards [colorCacheShards]colorCacheShard[K]
}

func (c *shardedColorCache[K]) get(shard uint32, key K) (ui.Color, bool) {
	s := &c.shards[shard&(colorCacheShards-1)]
	s.mu.RLock()
	v, ok := s.m[key]
	s.mu.RUnlock()
	return v, ok
}

func (c *shardedColorCache[K]) set(shard uint32, key K, val ui.Color) {
	s := &c.shards[shard&(colorCacheShards-1)]
	s.mu.Lock()
	if s.m == nil {
		s.m = make(map[K]ui.Color, 16)
	} else if len(s.m) >= colorCacheMaxPerShard {
		if _, exists := s.m[key]; !exists {
			clear(s.m)
		}
	}
	s.m[key] = val
	s.mu.Unlock()
}

func shardHash32(x uint32) uint32 {
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	return x & (colorCacheShards - 1)
}

func colorContrastShard(k colorContrastKey) uint32 {
	return shardHash32(k.color ^ (k.minContrast * 0x9e3779b1))
}

func liftOnShard(k liftOnKey) uint32 {
	return shardHash32(k.fg ^ (k.bg * 0x85ebca6b) ^ (k.minContrast * 0x9e3779b1))
}

var (
	adaptCache      shardedColorCache[uint32]
	liftCache       shardedColorCache[colorContrastKey]
	liftOnCache     shardedColorCache[liftOnKey]
	underWhiteCache shardedColorCache[colorContrastKey]

	darkPageColor = ToDark(ui.RGB(255, 255, 255))
	darkPageLum   = Luminance(darkPageColor)
)

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampRange(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func floatToByte(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(float64(v) * 255.0))
}

func colorPack(c ui.Color) uint32 {
	return uint32(c.R)<<24 | uint32(c.G)<<16 | uint32(c.B)<<8 | uint32(c.A)
}

func srgbToLinear(v float32) float32 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return float32(math.Pow(float64((v+0.055)/1.055), 2.4))
}

func linearToSrgb(v float32) float32 {
	v = clamp01(v)
	if v <= 0.0031308 {
		return v * 12.92
	}
	return float32(1.055*math.Pow(float64(v), 1.0/2.4) - 0.055)
}

// Oklab converts sRGB channels in [0, 1] to OKLab [L, a, b] using
// Björn Ottosson's exact matrices, kept digit-for-digit from Mote.
func Oklab(r, g, b float32) [3]float32 {
	lr, lg, lb := srgbToLinear(r), srgbToLinear(g), srgbToLinear(b)
	l := float32(math.Cbrt(float64(0.4122214708*lr + 0.5363325363*lg + 0.0514459929*lb)))
	m := float32(math.Cbrt(float64(0.2119034982*lr + 0.6806995451*lg + 0.1073969566*lb)))
	s := float32(math.Cbrt(float64(0.0883024619*lr + 0.2817188376*lg + 0.6299787005*lb)))
	return [3]float32{
		0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s,
	}
}

// Lrgb converts OKLab [L, a, b] to unclamped linear sRGB [r, g, b].
// Values outside [0, 1] indicate out-of-gamut colors.
func Lrgb(l, oa, ob float32) [3]float32 {
	l_ := l + 0.3963377774*oa + 0.2158037573*ob
	m_ := l - 0.1055613458*oa - 0.0638541728*ob
	s_ := l - 0.0894841775*oa - 1.2914855480*ob
	l_ = l_ * l_ * l_
	m_ = m_ * m_ * m_
	s_ = s_ * s_ * s_
	return [3]float32{
		4.0767416621*l_ - 3.3077115913*m_ + 0.2309699292*s_,
		-1.2684380046*l_ + 2.6097574011*m_ - 0.3413193965*s_,
		-0.0041960863*l_ - 0.7034186147*m_ + 1.7076147010*s_,
	}
}

// Srgb converts OKLab [L, a, b] and alpha in [0, 1] to a gamut-clamped sRGB ui.Color.
func Srgb(l, oa, ob, a float32) ui.Color {
	rgb := Lrgb(l, oa, ob)
	return ui.Color{
		R: floatToByte(linearToSrgb(rgb[0])),
		G: floatToByte(linearToSrgb(rgb[1])),
		B: floatToByte(linearToSrgb(rgb[2])),
		A: floatToByte(a),
	}
}

// ToDark mirrors lightness in OKLab: white -> L 0.23 (the page, ~#1c1c1c),
// text (L 0.25) -> L 0.91, black -> white. Chroma and hue are preserved; vivid
// colors (chroma >= 0.14) keep their own lightness within 0.62..0.86, pale ones
// follow the mirror, with a smoothstep blend between.
func ToDark(c ui.Color) ui.Color {
	r := float32(c.R) / 255.0
	g := float32(c.G) / 255.0
	b := float32(c.B) / 255.0
	a := float32(c.A) / 255.0
	lab := Oklab(r, g, b)
	ll, oa, ob := lab[0], lab[1], lab[2]
	chroma := float32(math.Sqrt(float64(oa*oa + ob*ob)))
	mirror := clamp01(1.137 - 0.907*ll)
	t := clamp01((chroma - 0.04) / 0.10)
	t = t * t * (3.0 - 2.0*t)
	l2 := mirror + (clampRange(ll, 0.62, 0.86)-mirror)*t
	return Srgb(l2, oa, ob, a)
}

// Adapt returns c unchanged in light mode, or its cached OKLab dark-mode
// counterpart when Dark() is true.
func Adapt(c ui.Color) ui.Color {
	if !Dark() {
		return c
	}
	key := colorPack(c)
	shard := shardHash32(key)
	if d, ok := adaptCache.get(shard, key); ok {
		return d
	}
	d := ToDark(c)
	adaptCache.set(shard, key, d)
	return d
}

// Luminance returns the WCAG 2.x relative luminance of an opaque color.
func Luminance(c ui.Color) float32 {
	ch := func(v float32) float32 {
		if v <= 0.03928 {
			return v / 12.92
		}
		return float32(math.Pow(float64((v+0.055)/1.055), 2.4))
	}
	return 0.2126*ch(float32(c.R)/255.0) + 0.7152*ch(float32(c.G)/255.0) + 0.0722*ch(float32(c.B)/255.0)
}

// Contrast returns the WCAG contrast ratio of two opaque colors (>= 1.0).
func Contrast(a, b ui.Color) float32 {
	x, y := Luminance(a), Luminance(b)
	if x < y {
		x, y = y, x
	}
	return (x + 0.05) / (y + 0.05)
}

// Lift raises a colored ink (link, font color, list marker) in OKLab lightness
// in dark mode until it reads at minContrast (with a 1.15x antialiasing margin
// when lifted) against the adapted dark page. In light mode, c is returned unchanged.
func Lift(c ui.Color, minContrast float32) ui.Color {
	if !Dark() {
		return c
	}
	key := colorContrastKey{
		color:       colorPack(c),
		minContrast: math.Float32bits(minContrast),
	}
	shard := colorContrastShard(key)
	if v, ok := liftCache.get(shard, key); ok {
		return v
	}
	v := computeLift(c, minContrast)
	liftCache.set(shard, key, v)
	return v
}

func computeLift(c ui.Color, minContrast float32) ui.Color {
	pc := darkPageColor
	page := darkPageLum
	a := float32(c.A) / 255.0
	over := func(v, p uint8) uint8 {
		fv, fp := float32(v)/255.0, float32(p)/255.0
		return floatToByte(fp + (fv-fp)*a)
	}
	comp := ui.Color{
		R: over(c.R, pc.R),
		G: over(c.G, pc.G),
		B: over(c.B, pc.B),
		A: 255,
	}
	reads := func(x ui.Color, m float32) bool {
		return (Luminance(x)+0.05)/(page+0.05) >= m
	}
	if reads(comp, minContrast) {
		return comp
	}
	target := minContrast * 1.15
	lab := Oklab(float32(comp.R)/255.0, float32(comp.G)/255.0, float32(comp.B)/255.0)
	up, oa, ob := lab[0], lab[1], lab[2]
	for up < 0.98 {
		up += 0.01
		if up > 0.98 {
			up = 0.98
		}
		x := Srgb(up, oa, ob, 1.0)
		if reads(x, target) {
			return x
		}
	}
	return Srgb(0.98, oa, ob, 1.0)
}

// LiftOn raises fg in OKLab lightness (hue and chroma preserved) until its
// WCAG contrast against bg reaches minContrast * 1.15 (or leaves fg unchanged
// if it already meets minContrast).
func LiftOn(fg, bg ui.Color, minContrast float32) ui.Color {
	key := liftOnKey{
		fg:          colorPack(fg),
		bg:          colorPack(bg),
		minContrast: math.Float32bits(minContrast),
	}
	shard := liftOnShard(key)
	if v, ok := liftOnCache.get(shard, key); ok {
		return v
	}
	v := computeLiftOn(fg, bg, minContrast)
	liftOnCache.set(shard, key, v)
	return v
}

func computeLiftOn(fg, bg ui.Color, minContrast float32) ui.Color {
	if Contrast(fg, bg) >= minContrast {
		return fg
	}
	lab := Oklab(float32(fg.R)/255.0, float32(fg.G)/255.0, float32(fg.B)/255.0)
	up, oa, ob := lab[0], lab[1], lab[2]
	a := float32(fg.A) / 255.0
	target := minContrast * 1.15
	for up < 0.98 {
		up += 0.01
		if up > 0.98 {
			up = 0.98
		}
		x := Srgb(up, oa, ob, a)
		if Contrast(x, bg) >= target {
			return x
		}
	}
	return Srgb(0.98, oa, ob, a)
}

// UnderWhite lowers a literal fill in OKLab lightness until white text on it
// reads at minContrast * 1.1 (or leaves fill unchanged if it already meets minContrast).
func UnderWhite(fill ui.Color, minContrast float32) ui.Color {
	key := colorContrastKey{
		color:       colorPack(fill),
		minContrast: math.Float32bits(minContrast),
	}
	shard := colorContrastShard(key)
	if v, ok := underWhiteCache.get(shard, key); ok {
		return v
	}
	v := computeUnderWhite(fill, minContrast)
	underWhiteCache.set(shard, key, v)
	return v
}

func computeUnderWhite(fill ui.Color, minContrast float32) ui.Color {
	w := ui.RGB(255, 255, 255)
	if Contrast(fill, w) >= minContrast {
		return fill
	}
	lab := Oklab(float32(fill.R)/255.0, float32(fill.G)/255.0, float32(fill.B)/255.0)
	down, oa, ob := lab[0], lab[1], lab[2]
	a := float32(fill.A) / 255.0
	target := minContrast * 1.1
	for down > 0.2 {
		down -= 0.01
		x := Srgb(down, oa, ob, a)
		if Contrast(x, w) >= target {
			return x
		}
	}
	return Srgb(0.2, oa, ob, a)
}

// Mark returns the text highlight to draw for light-look marker highlight c:
//   - In light mode, harsh neon yellows (e.g. #ffff00, #fff100) are softened to a
//     warm editorial amber-yellow (#fcd34d) at <= 0.48 alpha; other colors are unchanged.
//   - In dark mode, returns a translucent muted jewel tint (0.19..0.34 alpha) so
//     highlights blend naturally over Mote's dark Liquid Glass canvas (#151a26),
//     adapted page token (~#1c1c1c), callouts, and table headers without obscuring text selection.
func Mark(c ui.Color) ui.Color {
	if c.A == 0 {
		return c
	}
	a := float32(c.A) / 255.0
	if !Dark() {
		if c.R >= 245 && c.G >= 225 && c.B <= 45 {
			softA := a
			if softA > 0.48 {
				softA = 0.42 + 0.06*clamp01((softA-0.48)/0.52)
			}
			return RGBF(0xfc, 0xd3, 0x4d, softA)
		}
		return c
	}
	lab := Oklab(float32(c.R)/255.0, float32(c.G)/255.0, float32(c.B)/255.0)
	ll := clampRange(lab[0], 0.52, 0.70)
	oa, ob := lab[1]*0.82, lab[2]*0.82
	outA := clampRange(0.19+0.15*a, 0.19, 0.34)
	return Srgb(ll, oa, ob, outA)
}

// OnMark adapts text drawn over a highlight: unchanged in light mode, lifted
// to at least 4.5:1 against the dark page in dark mode.
func OnMark(c ui.Color) ui.Color {
	if !Dark() {
		return c
	}
	return Lift(c, 4.5)
}

// Hex constructs a literal opaque ui.Color from a 24-bit 0xRRGGBB integer (never adapted).
func Hex(v uint32) ui.Color {
	return ui.RGB(uint8(v>>16), uint8(v>>8), uint8(v))
}

// Alpha multiplies c's alpha channel by a (clamped to [0, 1]).
func Alpha(c ui.Color, a float32) ui.Color {
	return c.Alpha(a)
}

// RGBF constructs a literal color that is never adapted (for shadows, scrims, overlays over images).
func RGBF(r, g, b uint8, a float32) ui.Color {
	return ui.RGBA(r, g, b, a)
}

// C returns the adapted color for a 24-bit 0xRRGGBB hex literal.
func C(hex uint32) ui.Color {
	return Adapt(Hex(hex))
}

// TA returns RGBF(r, g, b, a) adapted for the current dark/light scheme.
func TA(r, g, b uint8, a float32) ui.Color {
	return Adapt(RGBF(r, g, b, a))
}

// CA returns hex at opacity a, adapted for the current dark/light scheme.
func CA(hex uint32, a float32) ui.Color {
	return TA(uint8(hex>>16), uint8(hex>>8), uint8(hex), a)
}

// Mix blends 24-bit hex a toward b by fraction t (opaque) and adapts the result.
func Mix(a, b uint32, t float32) ui.Color {
	ch := func(shift uint) uint8 {
		x := float64((a >> shift) & 0xff)
		y := float64((b >> shift) & 0xff)
		v := math.Round(x + (y-x)*float64(t))
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v)
	}
	return TA(ch(16), ch(8), ch(0), 1.0)
}

// Raised returns a surface raised above the page: light in light mode,
// literal #2c2c2e in dark mode.
func Raised(light ui.Color) ui.Color {
	if Dark() {
		return RGBF(0x2c, 0x2c, 0x2e, 1.0)
	}
	return light
}
