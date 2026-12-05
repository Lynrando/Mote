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
			Angle: 168,
			Stops: []ui.GradientStop{
				{Color: theme.Hex(0x0c1018), At: 0.0},
				{Color: theme.Hex(0x111725), At: 0.50},
				{Color: theme.Hex(0x0b0f17), At: 1.0},
			},
		}, 0)
		p.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: 0.50, Y: 0.30},
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(46, 108, 224, 0.16), At: 0.0},
				{Color: theme.RGBF(32, 74, 172, 0.06), At: 0.48},
				{Color: theme.RGBF(12, 16, 24, 0.0), At: 1.0},
			},
		}, 0)
		return
	}

	// Apple Glass Light: airy cool frost-sky atmosphere with subtle top-center ambient lift.
	p.FillGradient(r, ui.LinearGradient{
		Angle: 170,
		Stops: []ui.GradientStop{
			{Color: theme.Hex(0xe9effa), At: 0.0},
			{Color: theme.Hex(0xf3f6fc), At: 0.50},
			{Color: theme.Hex(0xe5edf9), At: 1.0},
		},
	}, 0)
	p.FillRadialGradient(r, ui.RadialGradient{
		Center: ui.Point{X: 0.50, Y: 0.26},
		Stops: []ui.GradientStop{
			{Color: theme.RGBF(122, 174, 255, 0.18), At: 0.0},
			{Color: theme.RGBF(158, 194, 255, 0.07), At: 0.48},
			{Color: theme.RGBF(243, 246, 252, 0.0), At: 1.0},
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
