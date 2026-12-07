package design

import (
	"sync"
	"testing"

	"github.com/Lynrando/Mote/internal/theme"
)

func TestConcentricInnerRadiusLaw(t *testing.T) {
	cases := []struct {
		outer, pad, want float32
	}{
		{14, 4, 10},
		{12, 4, 8},
		{12, 3, 9},
		{10, 4, 6},
		{6, 4, 4},  // clamped at min 4
		{4, 10, 4}, // clamped at min 4
	}
	for _, tc := range cases {
		if got := InnerRadius(tc.outer, tc.pad); got != tc.want {
			t.Errorf("InnerRadius(%v, %v) = %v, want %v", tc.outer, tc.pad, got, tc.want)
		}
	}
}

func TestDualSurfacePresetsLightAndDark(t *testing.T) {
	origSurface := theme.Surface()
	defer theme.SetSurface(origSurface)

	for _, preset := range []theme.SurfacePreset{theme.SurfaceGlass, theme.SurfaceMinimal} {
		theme.SetSurface(preset)
		for _, dark := range []bool{false, true} {
			theme.WithDark(dark, func() {
				// Concentric popover & control radii strictly obey R_inner = max(4, R_outer - MenuPad).
				outer := SurfaceRadiusPopover()
				inner := SurfaceRadiusControl()
				if inner != InnerRadius(outer, MenuPad) {
					t.Errorf("preset=%s dark=%v: SurfaceRadiusControl=%v != InnerRadius(%v,%v)", preset, dark, inner, outer, MenuPad)
				}

				// OnWash ghost button fills must be translucent, never stark solid #ffffff.
				hover := ColorWashHover()
				active := ColorWashActive()
				if hover.A == 255 || active.A == 255 {
					t.Errorf("preset=%s dark=%v: wash fills must be translucent (hover.A=%d, active.A=%d)", preset, dark, hover.A, active.A)
				}
				if active.A <= hover.A {
					t.Errorf("preset=%s dark=%v: active wash alpha (%d) should exceed hover (%d)", preset, dark, active.A, hover.A)
				}

				// Surface accents and hover rings resolve non-empty.
				if ColorBrandAccent().A == 0 || ColorBrandAccentSoft().A == 0 || ColorBrandAccentForeground().A == 0 {
					t.Errorf("preset=%s dark=%v: brand accent tokens must be non-transparent", preset, dark)
				}
				if len(ShadowCardHover()) == 0 {
					t.Errorf("preset=%s dark=%v: ShadowCardHover must return shadow specs", preset, dark)
				}

				// All 6 semantic tag hues resolve cleanly.
				for _, hue := range []string{"blue", "green", "amber", "purple", "rose", "gray"} {
					bg, fg, dot := SemanticTagColors(hue)
					if bg.A == 0 || fg.A == 0 || dot.A == 0 {
						t.Errorf("preset=%s dark=%v hue=%s: tag colors must be visible", preset, dark, hue)
					}
				}
			})
		}
	}

	// Verify distinct radii & accents between Apple Glass and Crafted Minimal.
	theme.SetSurface(theme.SurfaceGlass)
	glassCardR := SurfaceRadiusCard()
	glassAccent := ColorBrandAccent()
	theme.SetSurface(theme.SurfaceMinimal)
	minCardR := SurfaceRadiusCard()
	minAccent := ColorBrandAccent()
	if glassCardR == minCardR {
		t.Errorf("expected distinct card radii for Glass (%v) vs Minimal (%v)", glassCardR, minCardR)
	}
	if glassAccent == minAccent {
		t.Errorf("expected distinct brand accents for Glass vs Minimal")
	}
}

func TestShadowHelpersReuseBackingSlices(t *testing.T) {
	origSurface := theme.Surface()
	defer theme.SetSurface(origSurface)

	for _, preset := range []theme.SurfacePreset{theme.SurfaceGlass, theme.SurfaceMinimal} {
		theme.SetSurface(preset)
		for _, dark := range []bool{false, true} {
			theme.WithDark(dark, func() {
				checkSame := func(name string, fn func() []ShadowSpec) {
					a, b := fn(), fn()
					if len(a) != len(b) {
						t.Fatalf("preset=%s dark=%v %s len mismatch: %d vs %d", preset, dark, name, len(a), len(b))
					}
					if len(a) > 0 && &a[0] != &b[0] {
						t.Errorf("preset=%s dark=%v %s returned distinct backing arrays (%p vs %p)", preset, dark, name, &a[0], &b[0])
					}
				}
				checkSame("ShadowPlane", ShadowPlane)
				checkSame("ShadowXs", ShadowXs)
				checkSame("ShadowSm", ShadowSm)
				checkSame("ShadowRest", ShadowRest)
				checkSame("ShadowFrame", ShadowFrame)
				checkSame("ShadowSheet", ShadowSheet)
				checkSame("ShadowToast", ShadowToast)
				checkSame("ShadowPopover", ShadowPopover)
				checkSame("ShadowDialog", ShadowDialog)
				checkSame("ShadowIsland", ShadowIsland)
				checkSame("ShadowGlassPill", ShadowGlassPill)
				checkSame("ShadowCardRest", ShadowCardRest)
				checkSame("ShadowCardHover", ShadowCardHover)
				checkSame("ShadowSticky", ShadowSticky)
			})
		}
	}
}

func TestInRaisedConcurrentRaceFree(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if id%2 == 0 {
					InRaised(func() {
						if !IsRaised() {
							t.Errorf("IsRaised() was false inside InRaised")
						}
					})
				} else {
					_ = IsRaised()
				}
			}
		}(g)
	}
	wg.Wait()
	if IsRaised() {
		t.Fatal("IsRaised() leaked after concurrent InRaised calls")
	}
	InRaised(nil)
	if IsRaised() {
		t.Fatal("IsRaised() leaked after InRaised(nil)")
	}
}
