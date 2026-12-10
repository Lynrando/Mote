package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
)

// drawOnboardingAtmosphere paints Mote's luminous Oklab multi-bloom Apple Liquid Glass backdrop
// behind the floating Onboarding glass sheet.
func drawOnboardingAtmosphere(p *ui.Painter, r ui.Rect) {
	design.PaintGlassMeshBackdrop(p, r, 1.0)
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
