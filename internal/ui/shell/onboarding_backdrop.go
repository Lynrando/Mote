package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

// drawOnboardingAtmosphere paints a serene, zero-bitmap vector atmospheric backdrop
// tailored to Mote's active surface preset (Apple Glass vs Crafted Minimal) and Light/Dark mode.
func drawOnboardingAtmosphere(p *ui.Painter, r ui.Rect) {
	if theme.IsMinimalSurface() {
		p.Fill(r, design.ColorSurfaceWindowBackdrop(), 0)
		return
	}

	if theme.Dark() {
		p.FillGradient(r, ui.LinearGradient{
			Angle: 165,
			Stops: []ui.GradientStop{
				{Color: theme.Hex(0x0d111a), At: 0.0},
				{Color: theme.Hex(0x131928), At: 0.52},
				{Color: theme.Hex(0x0f1420), At: 1.0},
			},
		}, 0)
		p.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: 0.28, Y: 0.24},
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(48, 98, 212, 0.16), At: 0.0},
				{Color: theme.RGBF(36, 72, 168, 0.06), At: 0.45},
				{Color: theme.RGBF(13, 17, 26, 0.0), At: 1.0},
			},
		}, 0)
		p.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: 0.76, Y: 0.78},
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(98, 76, 196, 0.12), At: 0.0},
				{Color: theme.RGBF(13, 17, 26, 0.0), At: 0.85},
			},
		}, 0)
		return
	}

	// Apple Glass Light: airy cool frost-sky & soft periwinkle-lavender mesh matching the two-island shell.
	p.FillGradient(r, ui.LinearGradient{
		Angle: 168,
		Stops: []ui.GradientStop{
			{Color: theme.Hex(0xeaf0fb), At: 0.0},
			{Color: theme.Hex(0xf4f7fd), At: 0.48},
			{Color: theme.Hex(0xe4ecf8), At: 1.0},
		},
	}, 0)
	p.FillRadialGradient(r, ui.RadialGradient{
		Center: ui.Point{X: 0.24, Y: 0.22},
		Stops: []ui.GradientStop{
			{Color: theme.RGBF(120, 166, 255, 0.20), At: 0.0},
			{Color: theme.RGBF(156, 190, 255, 0.08), At: 0.48},
			{Color: theme.RGBF(244, 247, 253, 0.0), At: 1.0},
		},
	}, 0)
	p.FillRadialGradient(r, ui.RadialGradient{
		Center: ui.Point{X: 0.78, Y: 0.76},
		Stops: []ui.GradientStop{
			{Color: theme.RGBF(168, 148, 238, 0.16), At: 0.0},
			{Color: theme.RGBF(244, 247, 253, 0.0), At: 0.85},
		},
	}, 0)
}

// renderOnboardingBackdropLayer mounts the full-bleed vector atmospheric canvas behind the Onboarding stage.
func renderOnboardingBackdropLayer(c *ui.Context) {
	ui.Box(c).
		Key("onboarding-backdrop-scrim").
		Absolute().
		Top(0).
		Left(0).
		Right(0).
		Bottom(0).
		PassThrough().
		Draw(drawOnboardingAtmosphere)
}
