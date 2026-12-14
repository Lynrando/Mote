package design

import (
	"image"
	"math"
	"sync"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
)

// GlassTier selects the calibrated macOS 26 Tahoe Liquid Glass optical depth, clarity,
// refraction bezel width (36–48 DIPs, IOR 1.5), specular Fresnel rim, convex dome sheen,
// and interactive press swell for a floating UI surface.
type GlassTier uint8

const (
	// GlassPill is a floating translucent optical capsule (breadcrumbs, tool containers, counters).
	GlassPill GlassTier = iota
	// GlassPillInteractive is a clickable Liquid Glass capsule or circle button with AppKit-style
	// gelatinous press swell and 120ms hover specular rim chase.
	GlassPillInteractive
	// GlassCard is a refractive translucent glass content card (Home gallery cards, Settings panes).
	GlassCard
	// GlassSidebarFloat is the hover-revealed floating navigation lens hovering over workspace content.
	GlassSidebarFloat
	// GlassSidebarDocked is the pinned freestanding Tahoe glass sidebar island over the living stage.
	GlassSidebarDocked
	// GlassPopover is a floating dropdown menu, quick-create popover, submenu, toolbar, or toast banner.
	GlassPopover
	// GlassDrawer is a floating inset side lens (Version History, Comments, Side-Peek).
	GlassDrawer
	// GlassSheet is a centered elevated modal glass dialog, Onboarding card, or Command Palette panel.
	GlassSheet
	// GlassAccent is a luminous brand-blue tinted Liquid Glass primary action pill.
	GlassAccent
)

const (
	// SurfaceRadiusIsland is the outer squircle corner radius of floating workspace/sidebar islands.
	SurfaceRadiusIsland float32 = 22
	// SurfaceRadiusDrawer is the outer squircle corner radius of floating hover sidebars and drawers.
	SurfaceRadiusDrawer float32 = 24
	// SurfaceRadiusToast is the outer squircle corner radius of notification toast cards.
	SurfaceRadiusToast float32 = 24
	// SurfaceRadiusSheet is the outer squircle corner radius of elevated modal sheets and Command Palette.
	SurfaceRadiusSheet float32 = 26
)

// UseLiquidGlass reports whether real backdrop-refracting Liquid Glass shaders should render.
// Respects both the user's Opaque window accessibility preference and OS Reduce Transparency.
func UseLiquidGlass(c *ui.Context) bool {
	if theme.OpaqueWindow() {
		return false
	}
	if c != nil && c.Preferences().ReduceTransparency {
		return false
	}
	return true
}

// glassSpecFor keeps Tint whisper-sheer so mygo/plugins/glass's built-in Snell-law 1.5 IOR
// lens refraction, curved 48 DIP bezel, rim caustic, and Dark-mode 2.2x chromatic saturation
// stay vividly intact instead of getting washed flat by opaque milky paint.
func glassSpecFor(tier GlassTier, dark bool) (spec glass.Glass, fallback ui.Color, borderW float32, shadows []ShadowSpec) {
	switch tier {
	case GlassPill, GlassPillInteractive:
		inter := tier == GlassPillInteractive
		if dark {
			return glass.Glass{
				Style:       glass.Regular,
				Clarity:     0.74,
				Interactive: inter,
				Tint:        theme.RGBF(195, 224, 255, 0.08),
			}, theme.Hex(0x1e283e), 0.9, shadowTahoePillDark
		}
		return glass.Glass{
			Style:       glass.Regular,
			Clarity:     0.78,
			Interactive: inter,
			Tint:        theme.RGBF(255, 255, 255, 0.14),
		}, theme.Hex(0xf1f6fe), 0.9, shadowTahoePillLight

	case GlassCard:
		if dark {
			return glass.Glass{
				Style:   glass.Regular,
				Clarity: 0.56,
				Tint:    theme.RGBF(14, 22, 42, 0.24),
			}, theme.Hex(0x1a2338), 0.9, shadowTahoeCardDark
		}
		return glass.Glass{
			Style:   glass.Regular,
			Clarity: 0.52,
			Tint:    theme.RGBF(255, 255, 255, 0.36),
		}, theme.Hex(0xf9fcff), 0.9, shadowTahoeCardLight

	case GlassSidebarFloat:
		if dark {
			return glass.Glass{
				Style:   glass.Regular,
				Clarity: 0.38,
				Tint:    theme.RGBF(14, 22, 44, 0.42),
			}, theme.Hex(0x182135), 1.0, shadowTahoeFloatDark
		}
		return glass.Glass{
			Style:   glass.Regular,
			Clarity: 0.46,
			Tint:    theme.RGBF(246, 251, 255, 0.24),
		}, theme.Hex(0xf0f6fe), 1.0, shadowTahoeFloatLight

	case GlassSidebarDocked:
		if dark {
			return glass.Glass{
				Style:   glass.Regular,
				Clarity: 0.64,
				Tint:    theme.RGBF(18, 28, 54, 0.16),
			}, theme.Hex(0x151e32), 0.75, shadowTahoeFloatDark
		}
		return glass.Glass{
			Style:   glass.Regular,
			Clarity: 0.68,
			Tint:    theme.RGBF(248, 252, 255, 0.12),
		}, theme.Hex(0xe8f0fb), 0.75, shadowTahoeFloatLight

	case GlassDrawer:
		if dark {
			return glass.Glass{
				Style:   glass.Regular,
				Clarity: 0.42,
				Tint:    theme.RGBF(15, 22, 40, 0.38),
			}, theme.Hex(0x182032), 1.0, shadowTahoeFloatDark
		}
		return glass.Glass{
			Style:   glass.Regular,
			Clarity: 0.44,
			Tint:    theme.RGBF(250, 253, 255, 0.30),
		}, theme.Hex(0xf6faff), 1.0, shadowTahoeFloatLight

	case GlassSheet:
		if dark {
			return glass.Glass{
				Style:   glass.Regular,
				Clarity: 0.44,
				Tint:    theme.RGBF(14, 21, 39, 0.34),
			}, theme.Hex(0x192236), 1.05, shadowTahoeSheetDark
		}
		return glass.Glass{
			Style:   glass.Regular,
			Clarity: 0.48,
			Tint:    theme.RGBF(252, 254, 255, 0.28),
		}, theme.Hex(0xfafcff), 1.05, shadowTahoeSheetLight

	case GlassAccent:
		if dark {
			return glass.Glass{
				Style:       glass.Regular,
				Interactive: true,
				Tint:        theme.RGBF(46, 148, 255, 0.78),
			}, ColorBrandAccent(), 0.9, shadowTahoeAccentDark
		}
		return glass.Glass{
			Style:       glass.Regular,
			Interactive: true,
			Tint:        theme.RGBF(0, 122, 255, 0.80),
		}, ColorBrandAccent(), 0.9, shadowTahoeAccentLight

	default: // GlassPopover
		if dark {
			return glass.Glass{
				Style:   glass.Regular,
				Clarity: 0.46,
				Tint:    theme.RGBF(16, 24, 44, 0.32),
			}, theme.Hex(0x1c2539), 0.95, shadowTahoeFloatDark
		}
		return glass.Glass{
			Style:   glass.Regular,
			Clarity: 0.50,
			Tint:    theme.RGBF(252, 254, 255, 0.24),
		}, theme.Hex(0xf9fcff), 0.95, shadowTahoeFloatLight
	}
}

var (
	shadowTahoePillLight = []ShadowSpec{
		{Y: 2, Blur: 8, Spread: -1, Color: theme.RGBF(18, 42, 86, 0.08)},
		{Y: 8, Blur: 22, Spread: -5, Color: theme.RGBF(32, 68, 134, 0.12)},
	}
	shadowTahoePillDark = []ShadowSpec{
		{Y: 2, Blur: 8, Spread: -1, Color: theme.RGBF(0, 0, 0, 0.36)},
		{Y: 10, Blur: 26, Spread: -4, Color: theme.RGBF(2, 6, 18, 0.52)},
	}
	shadowTahoeCardLight = []ShadowSpec{
		{Y: 3, Blur: 12, Spread: -2, Color: theme.RGBF(24, 52, 108, 0.075)},
		{Y: 14, Blur: 36, Spread: -10, Color: theme.RGBF(36, 70, 140, 0.13)},
	}
	shadowTahoeCardDark = []ShadowSpec{
		{Y: 4, Blur: 14, Spread: -2, Color: theme.RGBF(0, 0, 0, 0.38)},
		{Y: 16, Blur: 42, Spread: -8, Color: theme.RGBF(2, 6, 20, 0.56)},
	}
	shadowTahoeCardHoverLight = []ShadowSpec{
		{Y: 6, Blur: 18, Spread: -2, Color: theme.RGBF(20, 62, 142, 0.12)},
		{Y: 22, Blur: 48, Spread: -10, Color: theme.RGBF(44, 92, 186, 0.20)},
	}
	shadowTahoeCardHoverDark = []ShadowSpec{
		{Y: 6, Blur: 18, Spread: -2, Color: theme.RGBF(0, 0, 0, 0.48)},
		{Y: 24, Blur: 54, Spread: -8, Color: theme.RGBF(32, 92, 220, 0.26)},
	}
	shadowTahoeFloatLight = []ShadowSpec{
		{Y: 4, Blur: 14, Spread: -2, Color: theme.RGBF(18, 44, 94, 0.10)},
		{Y: 14, Blur: 28, Spread: -6, Color: theme.RGBF(28, 62, 132, 0.18)},
	}
	shadowTahoeFloatDark = []ShadowSpec{
		{Y: 5, Blur: 16, Spread: -2, Color: theme.RGBF(0, 0, 0, 0.48)},
		{Y: 16, Blur: 32, Spread: -6, Color: theme.RGBF(2, 6, 20, 0.66)},
	}
	shadowTahoeSheetLight = []ShadowSpec{
		{Y: 6, Blur: 18, Spread: -3, Color: theme.RGBF(16, 42, 96, 0.12)},
		{Y: 20, Blur: 38, Spread: -8, Color: theme.RGBF(24, 58, 128, 0.24)},
	}
	shadowTahoeSheetDark = []ShadowSpec{
		{Y: 8, Blur: 20, Spread: -3, Color: theme.RGBF(0, 0, 0, 0.58)},
		{Y: 22, Blur: 42, Spread: -8, Color: theme.RGBF(1, 4, 16, 0.76)},
	}
	shadowTahoeAccentLight = []ShadowSpec{
		{Y: 2, Blur: 6, Spread: -1, Color: theme.RGBF(0, 108, 255, 0.18)},
		{Y: 6, Blur: 14, Spread: -3, Color: theme.RGBF(0, 122, 255, 0.24)},
	}
	shadowTahoeAccentDark = []ShadowSpec{
		{Y: 2, Blur: 8, Spread: -1, Color: theme.RGBF(48, 148, 255, 0.20)},
		{Y: 7, Blur: 16, Spread: -3, Color: theme.RGBF(32, 124, 255, 0.28)},
	}
	shadowBubblePillDark = []ShadowSpec{
		{Y: 2, Blur: 8, Spread: -1, Color: theme.RGBF(0, 0, 0, 0.40)},
	}
	shadowBubblePillLight = []ShadowSpec{
		{Y: 2, Blur: 8, Spread: -1, Color: theme.RGBF(24, 56, 120, 0.14)},
	}
	shadowBubblePillOpaqueDark = []ShadowSpec{
		{Y: 2, Blur: 6, Spread: -1, Color: theme.RGBF(0, 0, 0, 0.36)},
	}
	shadowBubblePillOpaqueLight = []ShadowSpec{
		{Y: 2, Blur: 6, Spread: -1, Color: theme.RGBF(24, 56, 120, 0.14)},
	}
)

// ShadowLiquidCardHover returns the luminous lifted hover shadow paired with GlassCard lift.
func ShadowLiquidCardHover() []ShadowSpec {
	if theme.Dark() {
		return shadowTahoeCardHoverDark
	}
	return shadowTahoeCardHoverLight
}

// GlassSpecularGradient returns a 4-stop 132-degree prismatic Fresnel bezel border gradient:
// dazzling sunlit ice-white top-left, cool glacial cyan transition, transparent refractive waist,
// and luminous pearl-iris bounce reflection at bottom-right.
func GlassSpecularGradient(dark, strong bool) ui.LinearGradient {
	if dark {
		hi, tintA, mid, waist, lo := float32(0.46), float32(0.24), float32(0.11), float32(0.20), float32(0.30)
		if strong {
			hi, tintA, mid, waist, lo = 0.62, 0.34, 0.15, 0.27, 0.40
		}
		return ui.LinearGradient{
			Angle: 132,
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(242, 249, 255, hi), At: 0.0},
				{Color: theme.RGBF(158, 214, 255, tintA), At: 0.26},
				{Color: theme.RGBF(170, 200, 250, mid), At: 0.52},
				{Color: theme.RGBF(192, 202, 252, waist), At: 0.76},
				{Color: theme.RGBF(214, 204, 255, lo), At: 1.0},
			},
		}
	}
	hi, tintA, mid, waist, lo := float32(0.98), float32(0.76), float32(0.38), float32(0.64), float32(0.88)
	if strong {
		hi, tintA, mid, waist, lo = 1.0, 0.88, 0.50, 0.74, 0.96
	}
	return ui.LinearGradient{
		Angle: 132,
		Stops: []ui.GradientStop{
			{Color: theme.RGBF(255, 255, 255, hi), At: 0.0},
			{Color: theme.RGBF(228, 244, 255, tintA), At: 0.28},
			{Color: theme.RGBF(196, 218, 248, mid), At: 0.52},
			{Color: theme.RGBF(230, 234, 252, waist), At: 0.76},
			{Color: theme.RGBF(255, 248, 255, lo), At: 1.0},
		},
	}
}

// ApplyGlassPillRim paints a vertically balanced Fresnel rim for low-profile pill tracks and
// active segmented bubbles so upper caustic highlights never make the top inset look tighter
// than the bottom edge. Zero-blur inset shadows keep Metal on the direct coverage path instead
// of the 4-tap continuous-corner regula-falsi boxShadow loop.
func ApplyGlassPillRim(el ui.Element, width float32, strong bool) ui.Element {
	dark := theme.Dark()
	if dark {
		rim := float32(0.20)
		if strong {
			rim = 0.28
		}
		return el.
			Border(width, theme.RGBF(215, 234, 255, 0.22)).
			BorderLinearGradient(GlassSpecularGradient(true, strong)).
			InsetShadow(0, 0.75, 0, 0, theme.RGBF(236, 246, 255, rim)).
			InsetShadow(0, -0.75, 0, 0, theme.RGBF(236, 246, 255, rim))
	}
	rim := float32(0.38)
	if strong {
		rim = 0.48
	}
	return el.
		Border(width, theme.RGBF(255, 255, 255, 0.82)).
		BorderLinearGradient(GlassSpecularGradient(false, false)).
		InsetShadow(0, 0.75, 0, 0, theme.RGBF(255, 255, 255, rim)).
		InsetShadow(0, -0.75, 0, 0, theme.RGBF(255, 255, 255, rim))
}

// GlassSidebarDockedGradient returns the calibrated translucent frosted wash used by
// GlassSidebarDocked over the baked aurora mesh in live Liquid Glass mode, reserving live GPU
// backdrop refraction strictly for GlassSidebarFloat.
func GlassSidebarDockedGradient(dark bool) ui.LinearGradient {
	if dark {
		return ui.LinearGradient{
			Angle: 170,
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(24, 35, 58, 0.72), At: 0.0},
				{Color: theme.RGBF(18, 27, 46, 0.64), At: 0.48},
				{Color: theme.RGBF(16, 24, 42, 0.74), At: 1.0},
			},
		}
	}
	return ui.LinearGradient{
		Angle: 170,
		Stops: []ui.GradientStop{
			{Color: theme.RGBF(248, 252, 255, 0.72), At: 0.0},
			{Color: theme.RGBF(242, 248, 254, 0.64), At: 0.48},
			{Color: theme.RGBF(246, 250, 255, 0.74), At: 1.0},
		},
	}
}

// GlassCardSurfaceGradient returns the calibrated translucent diagonal frosted glass fill used by
// GlassCard in live Liquid Glass mode. Because content cards sit over already-soft ambient meshes
// or flat translucent planes, painting a layered optical wash avoids a per-card Metal backdrop
// readback pass while preserving Fresnel rim luster and ambient hue bleed-through.
func GlassCardSurfaceGradient(dark bool) ui.LinearGradient {
	if dark {
		return ui.LinearGradient{
			Angle: 148,
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(34, 48, 78, 0.68), At: 0.0},
				{Color: theme.RGBF(22, 33, 56, 0.60), At: 0.48},
				{Color: theme.RGBF(18, 28, 49, 0.70), At: 1.0},
			},
		}
	}
	return ui.LinearGradient{
		Angle: 148,
		Stops: []ui.GradientStop{
			{Color: theme.RGBF(255, 255, 255, 0.82), At: 0.0},
			{Color: theme.RGBF(248, 252, 255, 0.74), At: 0.48},
			{Color: theme.RGBF(244, 249, 255, 0.84), At: 1.0},
		},
	}
}

// ApplyGlassSpecularRim paints a sculpted convex Tahoe Liquid Glass optical rim:
// prismatic 5-stop diagonal Fresnel stroke, crisp zero-blur upper caustic meniscus,
// and subtle zero-blur lower internal bounce reflection (avoiding Metal's 4-tap blurred
// continuous-corner inset shadow integration).
func ApplyGlassSpecularRim(el ui.Element, width float32, strong bool) ui.Element {
	dark := theme.Dark()
	if dark {
		topLine := float32(0.28)
		botBounce := float32(0.14)
		if strong {
			topLine = 0.40
			botBounce = 0.20
		}
		return el.
			Border(width, theme.RGBF(215, 234, 255, 0.22)).
			BorderLinearGradient(GlassSpecularGradient(true, strong)).
			InsetShadow(0, 1.0, 0, 0, theme.RGBF(240, 248, 255, topLine)).
			InsetShadow(0, -0.9, 0, 0, theme.RGBF(176, 206, 255, botBounce))
	}
	topLine := float32(0.90)
	botBounce := float32(0.62)
	if strong {
		topLine = 1.0
		botBounce = 0.78
	}
	return el.
		Border(width, theme.RGBF(255, 255, 255, 0.85)).
		BorderLinearGradient(GlassSpecularGradient(false, strong)).
		InsetShadow(0, 1.0, 0, 0, theme.RGBF(255, 255, 255, topLine)).
		InsetShadow(0, -0.9, 0, 0, theme.RGBF(236, 246, 255, botBounce))
}

// ApplyGlassBubblePill styles an active selected segmented pill or droplet capsule so it
// gleams like a raised convex bead of Liquid Glass seated inside its pill container.
// Prefer ApplyGlassBubblePillFor when a *ui.Context is available so OS Reduce Transparency
// triggers the opaque fallback in addition to theme.OpaqueWindow().
func ApplyGlassBubblePill(el ui.Element) ui.Element {
	return ApplyGlassBubblePillFor(nil, el)
}

// ApplyGlassBubblePillFor styles an active selected segmented pill or droplet capsule with a
// softened translucent fill in live Liquid Glass mode (preserving crisp icon legibility on dark
// sidebar rows) and a crisp opaque tinted pill fallback when UseLiquidGlass(c) is false.
func ApplyGlassBubblePillFor(c *ui.Context, el ui.Element) ui.Element {
	el.NoShadow()
	dark := theme.Dark()
	if !UseLiquidGlass(c) {
		if dark {
			el.Background(theme.Hex(0x28354f))
			ApplyGlassSpecularRim(el, 0.8, false)
			el.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.44))
			ApplyShadows(el, shadowBubblePillOpaqueDark)
			return el
		}
		el.Background(theme.Hex(N0))
		ApplyGlassSpecularRim(el, 0.8, false)
		el.Shadow(0, 0, 0, 0.5, theme.RGBF(24, 52, 108, 0.10))
		ApplyShadows(el, shadowBubblePillOpaqueLight)
		return el
	}
	if dark {
		el.Background(theme.RGBF(255, 255, 255, 0.15))
		ApplyGlassPillRim(el, 0.8, false)
		ApplyShadows(el, shadowBubblePillDark)
		return el
	}
	el.Background(theme.RGBF(255, 255, 255, 0.88))
	ApplyGlassPillRim(el, 0.8, false)
	el.Shadow(0, 0, 0, 0.5, theme.RGBF(24, 52, 108, 0.07))
	ApplyShadows(el, shadowBubblePillLight)
	return el
}

// ApplyButtonGlassSheen adds crisp zero-blur upper highlight and lower reflected caustic hairlines
// to prominent filled brand-blue buttons without triggering Metal's blurred inset shadow loop.
func ApplyButtonGlassSheen(el ui.Element, accent bool) ui.Element {
	topLine := float32(0.46)
	botGlow := float32(0.22)
	if accent {
		topLine = 0.72
		botGlow = 0.28
	} else if theme.Dark() {
		topLine = 0.26
		botGlow = 0.20
	}
	return el.
		Border(0.75, theme.RGBF(255, 255, 255, topLine*0.58)).
		InsetShadow(0, 1.0, 0, 0, theme.RGBF(255, 255, 255, topLine)).
		InsetShadow(0, -0.9, 0, 0, theme.RGBF(132, 202, 255, botGlow))
}

// scissoredGlass wraps glass.Glass inside a tight rectangular p.Clip around the element's painted
// box (padded slightly for interactive press swell). In mygo v0.10.0, effect batches inherit the
// enclosing clip scissor (internal/gpu/gpu.go:1137), so clipping right at PaintMaterial narrows
// Batch.Scissor from the window viewport to the glass surface itself—letting disjoint partial
// damage rects skip Metal endEncoding + readBackdrop without altering element child trees,
// border/inset-shadow paint order, idempotency, interactive animations, or ui.Scroll popovers.
type scissoredGlass struct {
	spec  glass.Glass
	built ui.Material
}

func (s scissoredGlass) BuildMaterial(e ui.Element) ui.Material {
	s.built = s.spec.BuildMaterial(e)
	return s
}

func (s scissoredGlass) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	mat := s.built
	if mat == nil {
		mat = s.spec
	}
	clip := box
	if s.spec.Interactive {
		// Accommodate glass.pressed max swell (1.1 DIP horizontal, 0.45 DIP vertical).
		clip.X -= 2
		clip.Y -= 1
		clip.W += 4
		clip.H += 2
	}
	p.Clip(clip, 0, func() {
		mat.PaintMaterial(p, box, radii)
	})
}

func (s scissoredGlass) String() string { return s.spec.String() }

// ApplyLiquidGlass styles el with genuine GPU Liquid Glass refraction (backdrop blur, curved
// squircle 1.5 IOR Snell-law bezel distortion, prismatic Fresnel specular rim, convex upper dome
// caustic glow, and atmospheric drop shadow), gracefully falling back to a crisp opaque tinted
// surface when Opaque window or OS Reduce Transparency is enabled.
func ApplyLiquidGlass(c *ui.Context, el ui.Element, tier GlassTier, radius float32) ui.Element {
	el.NoShadow()
	dark := theme.Dark()
	spec, fallback, borderW, shadows := glassSpecFor(tier, dark)
	el.Radius(radius)
	if UseLiquidGlass(c) {
		switch tier {
		case GlassCard:
			el.LinearGradient(GlassCardSurfaceGradient(dark))
		case GlassSidebarDocked:
			el.LinearGradient(GlassSidebarDockedGradient(dark))
		default:
			el.Material(scissoredGlass{spec: spec})
		}
		if tier == GlassAccent {
			ApplyButtonGlassSheen(el, true)
		} else if tier == GlassPill || tier == GlassPillInteractive {
			ApplyGlassPillRim(el, borderW, true)
			if !dark {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(24, 52, 108, 0.095))
			} else {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.42))
			}
		} else if tier == GlassCard {
			ApplyGlassPillRim(el, borderW, false)
			if !dark {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(24, 52, 108, 0.095))
			} else {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.42))
			}
		} else {
			ApplyGlassSpecularRim(el, borderW, true)
			if !dark {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(24, 52, 108, 0.095))
			} else {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.42))
			}
		}
	} else {
		el.Background(fallback)
		if tier == GlassAccent {
			ApplyButtonGlassSheen(el, true)
		} else if tier == GlassCard || tier == GlassPill || tier == GlassPillInteractive {
			ApplyGlassPillRim(el, borderW, false)
			if !dark {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(18, 36, 70, 0.11))
			} else {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.46))
			}
		} else {
			ApplyGlassSpecularRim(el, borderW, false)
			if !dark {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(18, 36, 70, 0.11))
			} else {
				el.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.46))
			}
		}
	}
	ApplyShadows(el, shadows)
	return el
}

// ApplyGlassCardState styles a GlassCard element across resting, hovered, and selected states
// while keeping a constant 0.9pt border width (0pt horizontal reflow) and clearing prior shadows
// so layers never stack. Selected cards render a crisp outer accent ring via box shadows drawn
// above the soft halo (never masked by the linear-gradient Fresnel border).
func ApplyGlassCardState(c *ui.Context, el ui.Element, radius float32, selected, hovered bool) ui.Element {
	const cardBorderW float32 = 0.9
	ApplyLiquidGlass(c, el, GlassCard, radius)
	dark := theme.Dark()
	if selected {
		_, _, _, restShadows := glassSpecFor(GlassCard, dark)
		el.NoShadow()
		ApplyGlassSpecularRim(el, cardBorderW, false)
		ApplyShadows(el, restShadows)
		// Outer shadows paint in slice order (last on top), so draw the soft halo beneath the crisp accent ring.
		el.Shadow(0, 0, 0, 3.5, ColorBrandAccentSoft())
		el.Shadow(0, 0, 0, 1.6, ColorBrandAccent())
	} else if hovered {
		el.NoShadow()
		ApplyGlassSpecularRim(el, cardBorderW, true)
		if dark {
			el.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.42))
		} else {
			el.Shadow(0, 0, 0, 0.5, theme.RGBF(24, 52, 108, 0.095))
		}
		ApplyShadows(el, ShadowLiquidCardHover())
	}
	return el
}

// ApplyDrawerSurface applies Mote's single-pass floating Liquid Glass drawer treatment
// (GlassDrawer, SurfaceRadiusDrawer = 24pt) without stacking shadows from Popover.
func ApplyDrawerSurface(c *ui.Context, el ui.Element) ui.Element {
	return ApplyLiquidGlass(c, el, GlassDrawer, SurfaceRadiusDrawer)
}

// Drawer is a fluent builder for inset floating side drawers (Version History, Comments, Side-Peek)
// styled directly with ApplyDrawerSurface (single ApplyLiquidGlass pass) and rendered inside InRaised.
type Drawer struct {
	id             string
	width          float32
	minWidth       float32
	maxWidth       float32
	customTrans    *ui.ElementTransition
	onClickOutside func()
}

// NewDrawer starts a floating GlassDrawer container builder.
func NewDrawer(id string) *Drawer {
	return &Drawer{id: id}
}

func (d *Drawer) Width(w float32) *Drawer                   { d.width = w; return d }
func (d *Drawer) MinWidth(w float32) *Drawer                { d.minWidth = w; return d }
func (d *Drawer) MaxWidth(w float32) *Drawer                { d.maxWidth = w; return d }
func (d *Drawer) Transition(t ui.ElementTransition) *Drawer { d.customTrans = &t; return d }
func (d *Drawer) OnClickOutside(fn func()) *Drawer          { d.onClickOutside = fn; return d }

// Render builds the floating Drawer element using a single GlassDrawer pass and executes fn inside InRaised.
func (d *Drawer) Render(c *ui.Context, fn func(c *ui.Context)) ui.Element {
	g := GeoOf()
	kc := c
	if d.id != "" {
		kc = c.Key(d.id)
	}
	el := ui.Column(kc)
	trans := TransitionDrawerRight()
	if d.customTrans != nil {
		trans = *d.customTrans
	}
	el.Font(theme.UIFamily()).
		FontSize(g.Text).
		FixedLineHeight(textSMLineFor(g)).
		TextColor(ColorForeground()).
		Transition(WithMotion(c, trans))
	ApplyDrawerSurface(c, el)

	if d.width > 0 {
		el.Width(d.width)
	}
	if d.minWidth > 0 {
		el.MinWidth(d.minWidth)
	}
	if d.maxWidth > 0 {
		el.MaxWidth(d.maxWidth)
	}
	if fn != nil {
		el.Children(func() {
			InRaised(func() {
				fn(c)
			})
		})
	}
	if d.onClickOutside != nil && el.PressedOutside() {
		d.onClickOutside()
	}
	return el
}

// ApplyGlassIslandSurface frames a freestanding floating workspace or sidebar island with
// concentric squircle curvature, prismatic Fresnel rim, convex dome sheen, and deep ambient lift.
func ApplyGlassIslandSurface(c *ui.Context, el ui.Element, radius float32, bg ui.Color, useShader bool) ui.Element {
	el.Radius(radius).Clip()
	if useShader && UseLiquidGlass(c) {
		ApplyLiquidGlass(c, el, GlassSidebarDocked, radius)
		return el
	}
	el.NoShadow()
	el.Background(bg)
	ApplyGlassSpecularRim(el, 0.75, true)
	if theme.Dark() {
		el.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.46))
		ApplyShadows(el, shadowTahoeFloatDark)
	} else {
		el.Shadow(0, 0, 0, 0.5, theme.RGBF(18, 38, 74, 0.08))
		ApplyShadows(el, shadowTahoeFloatLight)
	}
	return el
}

// NewGlassGroup creates a macOS 26 Tahoe glass.Group container whose adjacent child panes
// fuse optically across narrow gaps with metaball corner bridges (NSGlassEffectContainerView).
func NewGlassGroup(c *ui.Context, radius, merge float32) *glass.Group {
	g := glass.NewGroup(c)
	dark := theme.Dark()
	g.Style = glass.Regular
	g.Radius = radius
	g.Merge = merge
	if dark {
		g.Clarity = 0.72
		g.Tint = theme.RGBF(195, 224, 255, 0.08)
	} else {
		g.Clarity = 0.76
		g.Tint = theme.RGBF(255, 255, 255, 0.14)
	}
	return g
}

// StyleGlassGroupPane decorates a direct child registered with glass.Group.Pane with matching
// balanced 0.9pt Fresnel rim highlights and drop elevation without invoking a second nested refraction pass.
func StyleGlassGroupPane(el ui.Element, radius float32, strong bool) ui.Element {
	el.Radius(radius)
	ApplyGlassPillRim(el, 0.9, strong)
	if theme.Dark() {
		el.Shadow(0, 0, 0, 0.5, theme.RGBF(0, 0, 0, 0.40))
		ApplyShadows(el, shadowTahoePillDark)
	} else {
		el.Shadow(0, 0, 0, 0.5, theme.RGBF(24, 52, 108, 0.09))
		ApplyShadows(el, shadowTahoePillLight)
	}
	return el
}

// PaintLiquidGlassPocket renders a single-pass calibrated Gaussian frost blur (plus translucent
// glass tint) inside rounded Painter geometry (e.g. frosted front folder pockets), letting peeking
// sheets remain visibly diffused without issuing back-to-back backdrop readback passes per folder.
func PaintLiquidGlassPocket(p *ui.Painter, r ui.Rect, radius float32, blurRadius float32, tint ui.Color) {
	if theme.OpaqueWindow() || (p != nil && p.Preferences().ReduceTransparency) {
		return
	}
	if blurRadius > 0 {
		(glass.Blur{Radius: blurRadius}).PaintMaterial(p, r, [4]float32{radius, radius, radius, radius})
		if tint.A > 0 {
			p.Fill(r, tint, radius)
		}
		return
	}
	glass.Paint(p, r, radius, glass.Glass{
		Style:   glass.Regular,
		Clarity: 0.72,
		Tint:    tint,
	})
}

// PaintLiquidGlassRect draws real Liquid Glass refraction clipped inside custom Painter geometry,
// respecting OpaqueWindow and OS Reduce Transparency.
func PaintLiquidGlassRect(p *ui.Painter, r ui.Rect, radius float32, tint ui.Color, clarity float32) {
	if theme.OpaqueWindow() || (p != nil && p.Preferences().ReduceTransparency) {
		return
	}
	glass.Paint(p, r, radius, glass.Glass{
		Style:   glass.Regular,
		Clarity: clarity,
		Tint:    tint,
	})
}

// ApplyScrollEdge applies true macOS 26 Tahoe progressive variable-radius backdrop blur over
// content scrolling beneath a floating bar so scrolled cards dissolve smoothly into optical bokeh
// while preserving vivid underlying hues for the Liquid Glass capsules above to refract.
func ApplyScrollEdge(c *ui.Context, el ui.Element, bottom, hard bool, bg ui.Color) ui.Element {
	angle := float32(180)
	if bottom {
		angle = 0
	}
	if UseLiquidGlass(c) {
		if hard {
			return el.Material(glass.ScrollEdge{Bottom: bottom, Hard: true, Background: bg})
		}
		// Match macOS 26 Tahoe's default soft scroll edge effect (zero Metal backdrop blur passes;
		// floating glass pills layered above still run live GPU refraction and blur).
		if bg.A > 0 {
			return el.LinearGradient(ui.LinearGradient{
				Angle: angle,
				Stops: []ui.GradientStop{
					{Color: Alpha(bg, 0.88), At: 0.0},
					{Color: Alpha(bg, 0.44), At: 0.54},
					{Color: ui.Transparent, At: 1.0},
				},
			})
		}
		mist := theme.RGBF(232, 242, 255, 0.54)
		if theme.Dark() {
			mist = theme.RGBF(14, 22, 42, 0.56)
		}
		return el.LinearGradient(ui.LinearGradient{
			Angle: angle,
			Stops: []ui.GradientStop{
				{Color: mist, At: 0.0},
				{Color: Alpha(mist, 0.44), At: 0.52},
				{Color: ui.Transparent, At: 1.0},
			},
		})
	}
	return el.LinearGradient(ui.LinearGradient{
		Angle: angle,
		Stops: []ui.GradientStop{
			{Color: Alpha(bg, 0.94), At: 0.0},
			{Color: Alpha(bg, 0.72), At: 0.65},
			{Color: ui.Transparent, At: 1.0},
		},
	})
}

// ApplyScrimBlur attaches a soft optical bokeh backdrop blur behind modal dialog scrims when
// transparency effects are enabled.
func ApplyScrimBlur(c *ui.Context, el ui.Element, radius float32) ui.Element {
	if UseLiquidGlass(c) && radius > 0 {
		return el.Material(glass.Blur{Radius: radius})
	}
	return el
}

type meshBackdropKey struct {
	dark   bool
	alphaQ int
}

type meshStop struct {
	lab [3]float32
	a   float32
	at  float32
}

type meshRadial struct {
	cx, cy, rFrac float32
	lut           [256][4]float32 // straight sRGB [r,g,b,a]
}

var (
	meshBackdropMu    sync.Mutex
	meshBackdropCache = make(map[meshBackdropKey]*ui.Bitmap, 8)
)

func buildOklabStopLUT(stops []ui.GradientStop) (lut [256][4]float32) {
	ms := make([]meshStop, len(stops))
	for i, st := range stops {
		ms[i] = meshStop{
			lab: theme.Oklab(float32(st.Color.R)/255.0, float32(st.Color.G)/255.0, float32(st.Color.B)/255.0),
			a:   float32(st.Color.A) / 255.0,
			at:  st.At,
		}
	}
	// Preserve neighbor chroma on fully transparent tail stops (matches CSS premultiplied Oklab).
	for i := range ms {
		if ms[i].a <= 0 {
			if i > 0 && ms[i-1].a > 0 {
				ms[i].lab = ms[i-1].lab
			} else if i+1 < len(ms) && ms[i+1].a > 0 {
				ms[i].lab = ms[i+1].lab
			}
		}
	}
	for i := range lut {
		t := float32(i) / 255.0
		seg := 0
		for seg+1 < len(ms)-1 && t > ms[seg+1].at {
			seg++
		}
		a, b := ms[seg], ms[min(seg+1, len(ms)-1)]
		u := float32(0)
		if span := b.at - a.at; span > 0 {
			u = max(0, min(1, (t-a.at)/span))
		}
		c := theme.Srgb(
			a.lab[0]+(b.lab[0]-a.lab[0])*u,
			a.lab[1]+(b.lab[1]-a.lab[1])*u,
			a.lab[2]+(b.lab[2]-a.lab[2])*u,
			a.a+(b.a-a.a)*u,
		)
		lut[i] = [4]float32{
			float32(c.R) / 255.0,
			float32(c.G) / 255.0,
			float32(c.B) / 255.0,
			float32(c.A) / 255.0,
		}
	}
	return lut
}

func bakeGlassMeshBackdrop(dark bool, alphaMul float32) *ui.Bitmap {
	const (
		bw = 320
		bh = 200
	)
	var baseLUT [256][4]float32
	var radials [5]meshRadial
	if dark {
		baseLUT = buildOklabStopLUT([]ui.GradientStop{
			{Color: Alpha(theme.Hex(0x07132c), alphaMul), At: 0.0},
			{Color: Alpha(theme.Hex(0x0d102a), alphaMul), At: 0.46},
			{Color: Alpha(theme.Hex(0x051a27), alphaMul), At: 1.0},
		})
		radials = [5]meshRadial{
			{0.14, 0.12, 0.62, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(36, 134, 255, 0.52*alphaMul), At: 0.0},
				{Color: theme.RGBF(28, 96, 224, 0.22*alphaMul), At: 0.48},
				{Color: ui.Transparent, At: 1.0},
			})},
			{0.84, 0.16, 0.56, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(148, 86, 255, 0.44*alphaMul), At: 0.0},
				{Color: theme.RGBF(104, 62, 208, 0.18*alphaMul), At: 0.50},
				{Color: ui.Transparent, At: 1.0},
			})},
			{0.50, 0.26, 0.46, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(42, 198, 240, 0.26*alphaMul), At: 0.0},
				{Color: ui.Transparent, At: 1.0},
			})},
			{0.18, 0.88, 0.58, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(22, 196, 188, 0.38*alphaMul), At: 0.0},
				{Color: theme.RGBF(16, 132, 146, 0.14*alphaMul), At: 0.52},
				{Color: ui.Transparent, At: 1.0},
			})},
			{0.86, 0.84, 0.52, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(186, 84, 214, 0.28*alphaMul), At: 0.0},
				{Color: ui.Transparent, At: 1.0},
			})},
		}
	} else {
		baseLUT = buildOklabStopLUT([]ui.GradientStop{
			{Color: Alpha(theme.Hex(0xb8d9fc), alphaMul), At: 0.0},
			{Color: Alpha(theme.Hex(0xdfd8fb), alphaMul), At: 0.48},
			{Color: Alpha(theme.Hex(0xbbece7), alphaMul), At: 1.0},
		})
		radials = [5]meshRadial{
			{0.12, 0.10, 0.62, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(72, 162, 255, 0.62*alphaMul), At: 0.0},
				{Color: theme.RGBF(126, 194, 255, 0.28*alphaMul), At: 0.48},
				{Color: ui.Transparent, At: 1.0},
			})},
			{0.86, 0.14, 0.56, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(176, 142, 255, 0.58*alphaMul), At: 0.0},
				{Color: theme.RGBF(204, 182, 255, 0.24*alphaMul), At: 0.50},
				{Color: ui.Transparent, At: 1.0},
			})},
			{0.49, 0.24, 0.44, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(255, 255, 255, 0.68*alphaMul), At: 0.0},
				{Color: ui.Transparent, At: 1.0},
			})},
			{0.16, 0.90, 0.58, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(82, 222, 210, 0.54*alphaMul), At: 0.0},
				{Color: theme.RGBF(138, 234, 224, 0.22*alphaMul), At: 0.52},
				{Color: ui.Transparent, At: 1.0},
			})},
			{0.88, 0.86, 0.52, buildOklabStopLUT([]ui.GradientStop{
				{Color: theme.RGBF(255, 190, 216, 0.46*alphaMul), At: 0.0},
				{Color: ui.Transparent, At: 1.0},
			})},
		}
	}

	rad := 138.0 * math.Pi / 180.0
	dx := float32(math.Sin(rad))
	dy := float32(-math.Cos(rad))
	projSpan := float32(math.Abs(float64(dx)) + math.Abs(float64(dy)))
	bayer := [4][4]float32{
		{-0.46875, 0.03125, -0.34375, 0.15625},
		{0.28125, -0.21875, 0.40625, -0.09375},
		{-0.28125, 0.21875, -0.40625, 0.09375},
		{0.46875, -0.03125, 0.34375, -0.15625},
	}

	img := image.NewRGBA(image.Rect(0, 0, bw, bh))
	const (
		fw   = float32(bw)
		fh   = float32(bh)
		span = fw
	)
	for y := 0; y < bh; y++ {
		ny := (float32(y) + 0.5) / fh
		rowOff := y * img.Stride
		for x := 0; x < bw; x++ {
			nx := (float32(x) + 0.5) / fw
			lt := ((nx-0.5)*dx+(ny-0.5)*dy)/projSpan + 0.5
			if lt < 0 {
				lt = 0
			} else if lt > 1 {
				lt = 1
			}
			base := baseLUT[int(lt*255+0.5)]
			// Premultiplied source-over accumulation matching software/GPU gradient layers.
			pr, pg, pb, pa := base[0]*base[3], base[1]*base[3], base[2]*base[3], base[3]
			for i := range radials {
				rg := &radials[i]
				rx := (nx - rg.cx) * fw
				ry := (ny - rg.cy) * fh
				invR := 1.0 / (rg.rFrac * span)
				d := float32(math.Sqrt(float64(rx*rx+ry*ry))) * invR
				if d >= 1 {
					continue
				}
				sc := rg.lut[int(d*255+0.5)]
				sa := sc[3]
				inv := 1.0 - sa
				pr = sc[0]*sa + pr*inv
				pg = sc[1]*sa + pg*inv
				pb = sc[2]*sa + pb*inv
				pa = sa + pa*inv
			}
			dith := bayer[y&3][x&3]
			off := rowOff + x*4
			img.Pix[off+0] = uint8(max(0, min(255, pr*255+0.5+dith)))
			img.Pix[off+1] = uint8(max(0, min(255, pg*255+0.5+dith)))
			img.Pix[off+2] = uint8(max(0, min(255, pb*255+0.5+dith)))
			img.Pix[off+3] = uint8(max(0, min(255, pa*255+0.5)))
		}
	}
	return ui.NewBitmap(img)
}

// PaintGlassMeshBackdrop renders Mote's luminous Oklab macOS 26 Tahoe prism-aurora atmosphere
// shared continuously edge-to-edge across the workspace stage, onboarding, and companion windows.
// The smooth low-frequency 6-layer Oklab aurora is baked once per (theme, quantized alpha) into
// a compact dithered bitmap cache so software rendering and live resizes skip millions of
// per-pixel OKLab/sRGB conversions every frame.
func PaintGlassMeshBackdrop(p *ui.Painter, r ui.Rect, alphaMul float32) {
	if r.W <= 0 || r.H <= 0 || alphaMul <= 0 {
		return
	}
	clamped := max(float32(0), min(float32(1), alphaMul))
	key := meshBackdropKey{
		dark:   theme.Dark(),
		alphaQ: int(clamped*100 + 0.5),
	}
	meshBackdropMu.Lock()
	bmp := meshBackdropCache[key]
	if bmp == nil {
		if len(meshBackdropCache) >= 16 {
			clear(meshBackdropCache)
		}
		bmp = bakeGlassMeshBackdrop(key.dark, float32(key.alphaQ)/100.0)
		meshBackdropCache[key] = bmp
	}
	meshBackdropMu.Unlock()
	p.Image(bmp, r, ui.FillBox)
}
