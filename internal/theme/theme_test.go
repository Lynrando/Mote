package theme_test

import (
	"math"
	"runtime"
	"sync"
	"testing"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func resetThemeState() {
	theme.SetDark(false)
	theme.SetFullscreen(false)
	theme.SetOpaqueWindow(false)
	theme.SetNativeHeaderSupported(false)
	theme.SetSurface(theme.SurfaceGlass)
	theme.SetUIFontScale("")
	theme.SetUIFamily("")
}

func TestOklabRoundTrip(t *testing.T) {
	cases := []ui.Color{
		theme.Hex(0x000000),
		theme.Hex(0xffffff),
		theme.Hex(theme.N900),
		theme.Hex(theme.B500),
		theme.Hex(theme.R500),
		theme.Hex(theme.O500),
		theme.Hex(theme.OldG500),
	}
	for _, c := range cases {
		lab := theme.Oklab(float32(c.R)/255, float32(c.G)/255, float32(c.B)/255)
		got := theme.Srgb(lab[0], lab[1], lab[2], 1.0)
		if absDiff(got.R, c.R) > 1 || absDiff(got.G, c.G) > 1 || absDiff(got.B, c.B) > 1 {
			t.Errorf("Oklab->Srgb round-trip mismatch for %v: got %v (lab=%v)", c, got, lab)
		}
	}
}

func TestToDarkMirror(t *testing.T) {
	// White (#ffffff) -> dark page ~#1c1c1c (L=0.23) within ±2 RGB.
	darkWhite := theme.ToDark(theme.Hex(0xffffff))
	if absDiff(darkWhite.R, 0x1c) > 2 || absDiff(darkWhite.G, 0x1c) > 2 || absDiff(darkWhite.B, 0x1c) > 2 || darkWhite.A != 255 {
		t.Errorf("ToDark(#ffffff) = #%02x%02x%02x (a=%d), want ~#1c1c1c (±2)", darkWhite.R, darkWhite.G, darkWhite.B, darkWhite.A)
	}

	// Black (#000000) -> pure white (#ffffff).
	darkBlack := theme.ToDark(theme.Hex(0x000000))
	if darkBlack != ui.RGB(255, 255, 255) {
		t.Errorf("ToDark(#000000) = %v, want white", darkBlack)
	}

	// Primary text N900 (#1f2225, L~0.25) -> near white (L~0.91).
	darkText := theme.ToDark(theme.Hex(theme.N900))
	lab := theme.Oklab(float32(darkText.R)/255, float32(darkText.G)/255, float32(darkText.B)/255)
	if math.Abs(float64(lab[0]-0.91)) > 0.03 {
		t.Errorf("ToDark(N900) OKLab L = %.4f, want ~0.91 (rgb=%v)", lab[0], darkText)
	}

	// Vivid accent blue keeps hue & lightness within [0.62, 0.86].
	darkBlue := theme.ToDark(theme.Hex(theme.B500))
	blueLab := theme.Oklab(float32(darkBlue.R)/255, float32(darkBlue.G)/255, float32(darkBlue.B)/255)
	if blueLab[0] < 0.60 || blueLab[0] > 0.87 {
		t.Errorf("ToDark(B500) OKLab L = %.4f, want in [0.60, 0.87]", blueLab[0])
	}
	if darkBlue.B <= darkBlue.R {
		t.Errorf("ToDark(B500) lost blue hue: %v", darkBlue)
	}

	// Alpha is preserved.
	semi := theme.ToDark(theme.RGBF(0, 0, 0, 0.25))
	if absDiff(semi.A, 64) > 1 || semi.R != 255 || semi.G != 255 || semi.B != 255 {
		t.Errorf("ToDark(black@0.25) = %v, want white@~64", semi)
	}
}

func TestLuminanceContrastAndLift(t *testing.T) {
	resetThemeState()
	defer resetThemeState()

	if l := theme.Luminance(theme.Hex(0x000000)); l != 0 {
		t.Errorf("Luminance(black) = %v, want 0", l)
	}
	if l := theme.Luminance(theme.Hex(0xffffff)); math.Abs(float64(l-1.0)) > 1e-4 {
		t.Errorf("Luminance(white) = %v, want 1", l)
	}
	if cr := theme.Contrast(theme.Hex(0x000000), theme.Hex(0xffffff)); math.Abs(float64(cr-21.0)) > 0.05 {
		t.Errorf("Contrast(black, white) = %.3f, want 21.0", cr)
	}

	theme.WithDark(true, func() {
		page := theme.BgBody()

		// Lift raises low-contrast blue on dark page to >= 4.5:1 (with 1.15x margin).
		dimBlue := theme.Hex(0x14356a)
		lifted := theme.Lift(dimBlue, 4.5)
		if cr := theme.Contrast(lifted, page); cr < 4.5 {
			t.Errorf("Lift(0x14356a, 4.5) contrast %.2f < 4.5 (fg=%v, bg=%v)", cr, lifted, page)
		}

		// Translucent color composited over page and lifted to opaque.
		faint := theme.RGBF(100, 120, 150, 0.35)
		liftedFaint := theme.Lift(faint, 4.5)
		if liftedFaint.A != 255 {
			t.Errorf("Lift(translucent) alpha = %d, want 255", liftedFaint.A)
		}
		if cr := theme.Contrast(liftedFaint, page); cr < 4.5 {
			t.Errorf("Lift(translucent) contrast %.2f < 4.5", cr)
		}

		// Link and LinkHover both read >= 4.5:1 on dark page.
		if cr := theme.Contrast(theme.Link(), page); cr < 4.5 {
			t.Errorf("dark Link() contrast %.2f < 4.5 (link=%v, page=%v)", cr, theme.Link(), page)
		}
		if cr := theme.Contrast(theme.LinkHover(), page); cr < 4.5 {
			t.Errorf("dark LinkHover() contrast %.2f < 4.5 (linkHover=%v, page=%v)", cr, theme.LinkHover(), page)
		}

		// All 7 document TextColor hues read >= 4.5:1 on dark page.
		for _, h := range theme.Hues {
			col, ok := theme.TextColor(h)
			if !ok {
				t.Fatalf("TextColor(%q) returned !ok", h)
			}
			if cr := theme.Contrast(col, page); cr < 4.5 {
				t.Errorf("dark TextColor(%q) contrast %.2f < 4.5 (col=%v, page=%v)", h, cr, col, page)
			}
		}
	})

	// Lift is a no-op in light mode.
	orig := theme.Hex(0x14356a)
	if got := theme.Lift(orig, 4.5); got != orig {
		t.Errorf("light Lift changed color: got %v, want %v", got, orig)
	}

	// LiftOn raises fg against arbitrary dark bg.
	bg := theme.Hex(0x262626)
	fg := theme.Hex(0x4a4a6a)
	liftedOn := theme.LiftOn(fg, bg, 4.5)
	if cr := theme.Contrast(liftedOn, bg); cr < 4.5 {
		t.Errorf("LiftOn contrast %.2f < 4.5", cr)
	}

	// UnderWhite darkens bright fill so white text reads >= 4.5:1.
	brightYellow := theme.Hex(0xfff085)
	darkened := theme.UnderWhite(brightYellow, 4.5)
	if cr := theme.Contrast(darkened, theme.Hex(0xffffff)); cr < 4.5 {
		t.Errorf("UnderWhite contrast %.2f < 4.5 (got=%v)", cr, darkened)
	}
	// Already dark fill stays unchanged.
	darkFill := theme.Hex(0x14356a)
	if got := theme.UnderWhite(darkFill, 4.5); got != darkFill {
		t.Errorf("UnderWhite modified passing fill: got %v, want %v", got, darkFill)
	}
}

func TestMarkAndOnMark(t *testing.T) {
	resetThemeState()
	defer resetThemeState()

	// Non-neon colors pass through Mark unchanged in light mode.
	blue35 := theme.RGBF(0x72, 0xc2, 0xff, 0.35)
	if got := theme.Mark(blue35); got != blue35 {
		t.Errorf("light Mark changed non-neon color: got %v, want %v", got, blue35)
	}
	// Harsh neon yellows (#ffff00, #fff100) are softened to warm translucent amber-yellow in light mode.
	neonFull := theme.Hex(0xffff00)
	softFull := theme.Mark(neonFull)
	if softFull == neonFull || softFull.A >= 255 || softFull.B == 0 {
		t.Errorf("light Mark(#ffff00) = %v, want softened warm translucent amber-yellow", softFull)
	}
	if a := float32(softFull.A) / 255.0; a < 0.40 || a > 0.50 {
		t.Errorf("light Mark(#ffff00) alpha = %.2f, want in [0.40, 0.50]", a)
	}
	lightY, _ := theme.BgColor("light-yellow")
	strongY, _ := theme.BgColor("yellow")
	if lightY == strongY || strongY.A <= lightY.A || strongY.A > 130 {
		t.Errorf("light yellow highlights invalid: light=%v strong=%v", lightY, strongY)
	}

	if got := theme.OnMark(theme.Hex(theme.N900)); got != theme.Hex(theme.N900) {
		t.Errorf("light OnMark changed color: got %v", got)
	}

	theme.WithDark(true, func() {
		yellow35 := theme.RGBF(0xff, 0xf1, 0x00, 0.35)
		marked := theme.Mark(yellow35)
		if marked.A == 0 || marked.A == 255 {
			t.Errorf("dark Mark alpha = %d, want translucent (0 < A < 255)", marked.A)
		}
		if a := float32(marked.A) / 255.0; a < 0.18 || a > 0.35 {
			t.Errorf("dark Mark alpha = %.2f, want in [0.18, 0.35]", a)
		}

		// Dark text ink must read >= 4.5:1 on every highlight composited over
		// default dark page (#1c1c1c), Minimal Dark (#19191b), and Glass Dark (#151923).
		ink := theme.Text()
		canvases := []struct {
			name string
			bg   ui.Color
		}{
			{"BgBody", theme.BgBody()},
			{"MinimalDark", theme.Hex(0x19191b)},
			{"GlassDark", theme.Hex(0x151923)},
		}
		for _, name := range theme.BgColors {
			if name == "" {
				continue
			}
			hl, ok := theme.BgColor(name)
			if !ok {
				t.Fatalf("BgColor(%q) returned !ok", name)
			}
			if hl.A == 0 || hl.A == 255 {
				t.Errorf("dark BgColor(%q) alpha = %d, want translucent (0 < A < 255)", name, hl.A)
			}
			for _, cv := range canvases {
				comp := hl.Over(cv.bg)
				if cr := theme.Contrast(ink, comp); cr < 4.5 {
					t.Errorf("dark ink contrast on highlight %q over %s is %.2f < 4.5 (ink=%v, hl=%v, comp=%v)",
						name, cv.name, cr, ink, hl, comp)
				}
			}
		}
		// Distinct light-* vs strong variants for every hue in both schemes.
		for _, h := range theme.Hues {
			lo, _ := theme.BgColor("light-" + h)
			hi, _ := theme.BgColor(h)
			if lo == hi {
				t.Errorf("dark light-%s and %s highlights collided: %v", h, h, lo)
			}
		}

		// OnMark lifts colored text to >= 4.5:1 against dark page.
		dimRed := theme.Hex(0x82181a)
		lifted := theme.OnMark(dimRed)
		if cr := theme.Contrast(lifted, theme.BgBody()); cr < 4.5 {
			t.Errorf("dark OnMark contrast %.2f < 4.5", cr)
		}
	})
}

func TestGlassDarkAndMinimalSurfaceTokens(t *testing.T) {
	resetThemeState()
	defer resetThemeState()

	// Light mode: Glass uses Apple blue #007aff; Minimal uses crisp neutral #18181b.
	theme.SetSurface(theme.SurfaceGlass)
	if got := theme.Caret(); got != theme.Hex(0x007aff) {
		t.Errorf("Glass light Caret() = %v, want #007aff", got)
	}
	if sel := theme.Selection(); sel.R != 0x00 || sel.G != 0x7a || sel.B != 0xff || sel.A == 0 || sel.A == 255 {
		t.Errorf("Glass light Selection() = %v, want translucent #007aff", sel)
	}
	if bh := theme.BlockHover(); bh.R != 0x00 || bh.G != 0x7a || bh.B != 0xff || bh.A == 0 || bh.A == 255 {
		t.Errorf("Glass light BlockHover() = %v, want translucent #007aff", bh)
	}
	theme.SetSurface(theme.SurfaceMinimal)
	if got := theme.Caret(); got != theme.Hex(0x18181b) {
		t.Errorf("Minimal light Caret() = %v, want #18181b", got)
	}
	if qb := theme.QuoteBar(); qb.A > 130 {
		t.Errorf("QuoteBar alpha = %d, expected softened ~45%% (<=130)", qb.A)
	}

	// Dark mode: switching Glass <-> Minimal immediately toggles cool slate vs neutral charcoal.
	theme.WithDark(true, func() {
		theme.SetSurface(theme.SurfaceGlass)
		glassCodeBg := theme.CodeBg()
		glassGutter := theme.CodeGutter()
		glassBorder := theme.CodeBorder()
		glassGutterLine := theme.CodeGutterLine()
		glassTableHdr := theme.TableHeader()
		glassTableLine := theme.TableLine()

		if glassCodeBg.B <= glassCodeBg.R || glassGutter.B <= glassGutter.R || glassTableHdr.B <= glassTableHdr.R {
			t.Errorf("Glass Dark code/table fills should be cool slate (B > R): code=%v gutter=%v table=%v",
				glassCodeBg, glassGutter, glassTableHdr)
		}
		if glassBorder.A == 255 || glassGutterLine.A == 255 || glassTableLine.A == 255 {
			t.Errorf("Glass Dark hairline borders should be translucent cool slate: border=%v gutterLine=%v tableLine=%v",
				glassBorder, glassGutterLine, glassTableLine)
		}
		if got := theme.Caret(); got != theme.Hex(0x409cff) {
			t.Errorf("Glass dark Caret() = %v, want #409cff", got)
		}
		for _, h := range theme.Hues {
			bg, ok := theme.CalloutBg("light-" + h)
			if !ok || bg.A == 0 || bg.A == 255 {
				t.Errorf("Glass dark CalloutBg(light-%s) = (%v, %v), want translucent tint", h, bg, ok)
			}
			bd, ok := theme.CalloutBorder("light-" + h)
			if !ok || bd.A == 0 || bd.A == 255 {
				t.Errorf("Glass dark CalloutBorder(light-%s) = (%v, %v), want translucent border", h, bd, ok)
			}
			comp := bg.Over(theme.Hex(0x151923))
			if cr := theme.Contrast(theme.Text(), comp); cr < 4.5 {
				t.Errorf("Glass dark text contrast on CalloutBg(light-%s) = %.2f < 4.5", h, cr)
			}
		}

		// Flip to Minimal Dark: no stale cache, neutral charcoal restored.
		theme.SetSurface(theme.SurfaceMinimal)
		minCodeBg := theme.CodeBg()
		if minCodeBg == glassCodeBg {
			t.Errorf("Minimal dark CodeBg (%v) must differ from Glass dark CodeBg (%v)", minCodeBg, glassCodeBg)
		}
		if absDiff(minCodeBg.R, minCodeBg.B) > 1 {
			t.Errorf("Minimal dark CodeBg (%v) should be neutral charcoal", minCodeBg)
		}
		if got := theme.Caret(); got != theme.Hex(0xf1f1f3) {
			t.Errorf("Minimal dark Caret() = %v, want #f1f1f3", got)
		}
	})
}

func TestSchemeStateNestingAndPanicSafety(t *testing.T) {
	resetThemeState()
	defer resetThemeState()

	if theme.Dark() {
		t.Fatal("default Dark() should be false")
	}
	if !theme.SetDark(true) {
		t.Error("SetDark(true) from false should return changed=true")
	}
	if theme.SetDark(true) {
		t.Error("SetDark(true) when already true should return changed=false")
	}
	if !theme.Dark() {
		t.Error("Dark() should be true after SetDark(true)")
	}

	// Nested WithDark restoration.
	theme.WithDark(false, func() {
		if theme.Dark() {
			t.Error("WithDark(false) should set Dark()=false")
		}
		theme.WithDark(true, func() {
			if !theme.Dark() {
				t.Error("nested WithDark(true) should set Dark()=true")
			}
			theme.ForceLight(func() {
				if theme.Dark() {
					t.Error("ForceLight inside WithDark(true) should force Dark()=false")
				}
			})
			if !theme.Dark() {
				t.Error("after ForceLight, nested WithDark(true) should resume")
			}
		})
		if theme.Dark() {
			t.Error("after inner WithDark(true), outer WithDark(false) should resume")
		}
	})
	if !theme.Dark() {
		t.Error("after WithDark returns, base SetDark(true) should resume")
	}

	// Panic safety for WithDark and ForceLight.
	func() {
		defer func() { _ = recover() }()
		theme.WithDark(false, func() {
			panic("boom")
		})
	}()
	if !theme.Dark() {
		t.Error("WithDark did not restore state after panic")
	}

	func() {
		defer func() { _ = recover() }()
		theme.ForceLight(func() {
			panic("boom")
		})
	}()
	if !theme.Dark() {
		t.Error("ForceLight did not restore state after panic")
	}
}

func TestConcurrentAdaptAndState(t *testing.T) {
	resetThemeState()
	defer resetThemeState()
	theme.SetDark(true)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = theme.Dark()
				_ = theme.BgBody()
				_ = theme.Text()
				_ = theme.Link()
				_ = theme.Adapt(theme.Hex(uint32(0x102030 + id*0x101 + j)))
			}
		}(i)
	}
	wg.Wait()
}

func TestWindowChromeAndFontState(t *testing.T) {
	resetThemeState()
	defer resetThemeState()

	// WindowBg with opaque / fullscreen / native header.
	theme.SetOpaqueWindow(true)
	if !theme.OpaqueWindow() {
		t.Error("OpaqueWindow() should be true")
	}
	if bg := theme.WindowBg(); bg.A != 255 {
		t.Errorf("opaque WindowBg alpha = %d, want 255", bg.A)
	}

	theme.SetOpaqueWindow(false)
	if !theme.SetFullscreen(true) {
		t.Error("SetFullscreen(true) should report changed=true")
	}
	if theme.SetFullscreen(true) {
		t.Error("SetFullscreen(true) repeat should report changed=false")
	}
	if bg := theme.WindowBg(); bg.A != 255 {
		t.Errorf("fullscreen WindowBg alpha = %d, want 255", bg.A)
	}

	theme.SetFullscreen(false)
	theme.SetNativeHeaderSupported(true)
	if bg := theme.WindowBg(); bg.A != 0 {
		t.Errorf("native-header light WindowBg alpha = %d, want 0", bg.A)
	}
	theme.WithDark(true, func() {
		bg := theme.WindowBg()
		if absDiff(bg.A, uint8(math.Round(0.82*255))) > 1 {
			t.Errorf("native-header dark WindowBg alpha = %d, want ~209", bg.A)
		}
	})
	theme.SetNativeHeaderSupported(false)
	if runtime.GOOS == "darwin" {
		if !theme.Glass() {
			t.Error("darwin Glass() should be true")
		}
		if bg := theme.WindowBg(); absDiff(bg.A, uint8(math.Round(0.84*255))) > 1 {
			t.Errorf("darwin glass WindowBg alpha = %d, want ~214", bg.A)
		}
	}

	// Font scales & families.
	if theme.UIFont() != 13 || theme.UIFontSmall() != 12 {
		t.Errorf("default UIFont/UIFontSmall = %v/%v, want 13/12", theme.UIFont(), theme.UIFontSmall())
	}
	theme.SetUIFontScale("small")
	if theme.UIFont() != 12 || theme.UIFontSmall() != 11 {
		t.Errorf("small UIFont/UIFontSmall = %v/%v, want 12/11", theme.UIFont(), theme.UIFontSmall())
	}
	theme.SetUIFontScale("large")
	if theme.UIFont() != 15 || theme.UIFontSmall() != 14 {
		t.Errorf("large UIFont/UIFontSmall = %v/%v, want 15/14", theme.UIFont(), theme.UIFontSmall())
	}
	if theme.UIFamily() != theme.SystemFont {
		t.Errorf("default UIFamily = %q, want %q", theme.UIFamily(), theme.SystemFont)
	}
	theme.SetUIFamily("Inter")
	if theme.UIFamily() != "Inter" {
		t.Errorf("SetUIFamily('Inter') got %q", theme.UIFamily())
	}
	theme.SetUIFamily("")
	if theme.UIFamily() != theme.SystemFont {
		t.Errorf("reset UIFamily got %q, want %q", theme.UIFamily(), theme.SystemFont)
	}
	if theme.MonoFamily() != theme.MonoFont || theme.MonoFamily() == "" {
		t.Errorf("MonoFamily = %q, MonoFont = %q", theme.MonoFamily(), theme.MonoFont)
	}
}

func TestCraftPaletteAndSemanticTokens(t *testing.T) {
	resetThemeState()
	defer resetThemeState()

	if theme.Craft.N00 != 0xffffff || theme.Craft.N900 != 0x1f2225 || theme.Craft.B500 != 0x3a85f7 ||
		theme.Craft.R500 != 0xe7000b || theme.Craft.O500 != 0xf54900 ||
		theme.Craft.Window != 0xeff0f1 || theme.Craft.Chrome != 0xe6e7e8 ||
		theme.Craft.OldG500 != 0x00c950 || theme.Craft.OldO500 != 0xfe9a00 {
		t.Fatal("Craft palette constants mismatch")
	}

	// Light mode checks.
	if theme.Text() != theme.Hex(theme.N900) {
		t.Errorf("light Text() = %v, want %v", theme.Text(), theme.Hex(theme.N900))
	}
	if theme.BgBody() != theme.Hex(theme.N00) {
		t.Errorf("light BgBody() = %v, want white", theme.BgBody())
	}
	if theme.IconColor() != theme.Hex(0x191919) || theme.IconMuted() != theme.Hex(0x191919) {
		t.Errorf("light IconColor/IconMuted mismatch")
	}
	if theme.Raised(theme.Hex(0xffffff)) != theme.Hex(0xffffff) {
		t.Errorf("light Raised mismatch")
	}
	if absDiff(theme.TextDisabled().A, uint8(math.Round(0.3*255))) > 1 {
		t.Errorf("light TextDisabled alpha = %d, want ~77", theme.TextDisabled().A)
	}
	if theme.Alpha(theme.Hex(0xffffff), 0.5).A != 128 {
		t.Errorf("Alpha(white, 0.5).A = %d, want 128", theme.Alpha(theme.Hex(0xffffff), 0.5).A)
	}

	// Dark mode semantic overrides.
	theme.WithDark(true, func() {
		if theme.IconColor() != theme.Hex(0xfafafa) {
			t.Errorf("dark IconColor = %v, want #fafafa", theme.IconColor())
		}
		if theme.IconMuted() != theme.Hex(0xa1a1a1) {
			t.Errorf("dark IconMuted = %v, want #a1a1a1", theme.IconMuted())
		}
		if theme.TextCaption() != theme.Hex(0xa1a1a1) {
			t.Errorf("dark TextCaption = %v, want #a1a1a1", theme.TextCaption())
		}
		if theme.SidebarText() != theme.Hex(0xfafafa) || theme.SidebarTextOn() != theme.Hex(0xfafafa) ||
			theme.SidebarChevron() != theme.Hex(0xfafafa) || theme.SidebarSection() != theme.Hex(0xfafafa) {
			t.Error("dark sidebar foreground tokens should resolve to #fafafa")
		}
		if theme.Raised(theme.Hex(0xffffff)) != theme.Hex(0x2c2c2e) {
			t.Errorf("dark Raised = %v, want #2c2c2e", theme.Raised(theme.Hex(0xffffff)))
		}
		if absDiff(theme.TextDisabled().A, uint8(math.Round(0.4*255))) > 1 {
			t.Errorf("dark TextDisabled alpha = %d, want ~102", theme.TextDisabled().A)
		}
		// RGBF stays literal even in dark mode.
		if got := theme.RGBF(0x10, 0x20, 0x30, 0.5); got.R != 0x10 || got.G != 0x20 || got.B != 0x30 {
			t.Errorf("RGBF was adapted in dark mode: %v", got)
		}
	})

	// Touch all semantic color helpers to guarantee zero panics in both schemes.
	checkAll := func() {
		_ = []ui.Color{
			theme.Text(), theme.TextCaption(), theme.TextPlaceholder(), theme.BlockPlaceholder(),
			theme.TextDisabled(), theme.TextCode(), theme.Link(), theme.LinkHover(),
			theme.Primary(), theme.Primary500(), theme.PrimaryFill1(),
			theme.BgBody(), theme.BgOverlay(),
			theme.LineDivider(), theme.LineBorder(), theme.LineSheet(), theme.RingSheet(),
			theme.FillHover(), theme.FillHoverStrong(), theme.FillPressed(), theme.FillTurnIntoActive(),
			theme.Selection(), theme.BlockHover(), theme.BlockSelected(), theme.HandleActive(),
			theme.SizeCell(), theme.SizeCellBorder(), theme.SizeCellActive(), theme.SizeCellDisabled(),
			theme.SwatchBorder(), theme.BlockBgArea(), theme.TodoDone(), theme.ShadowColor(),
			theme.CodeHoverRing(), theme.QuoteBar(), theme.Caret(), theme.Pinned(),
			theme.TableHeader(), theme.TableLine(), theme.TableBarHover(), theme.TableBarSelected(),
			theme.Danger(), theme.DangerBar(), theme.DangerCell(),
			theme.WindowBg(), theme.SidebarText(), theme.SidebarTextOn(), theme.SidebarHover(),
			theme.SidebarSelected(), theme.SidebarDrop(), theme.SidebarDropSlot(),
			theme.SidebarFieldEdge(), theme.SidebarFieldRing(), theme.SidebarLanded(),
			theme.SidebarChevron(), theme.SidebarSection(),
			theme.IconColor(), theme.IconMuted(), theme.ButtonBorder(),
			theme.CodeChip(), theme.CodeChipBorder(), theme.CodeBg(), theme.CodeGutter(),
			theme.CodeGutterLine(), theme.CodeBorder(), theme.CodeLineNumber(),
			theme.Caption(), theme.MenuHighlight(), theme.PopoverBg(), theme.SeparatorDots(),
			theme.TodoBox(), theme.CodeText(),
		}
	}
	checkAll()
	theme.WithDark(true, checkAll)
}

func TestDocumentHuesAndMetrics(t *testing.T) {
	resetThemeState()
	defer resetThemeState()

	for _, h := range theme.Hues {
		if _, ok := theme.TextColor(h); !ok {
			t.Errorf("TextColor(%q) missing", h)
		}
		for _, variant := range []string{h, "light-" + h, "medium-" + h} {
			if _, ok := theme.BgColor(variant); !ok {
				t.Errorf("BgColor(%q) missing", variant)
			}
			if _, ok := theme.BlockBg(variant); !ok {
				t.Errorf("BlockBg(%q) missing", variant)
			}
			if _, ok := theme.BgSwatch(variant); !ok {
				t.Errorf("BgSwatch(%q) missing", variant)
			}
			if _, ok := theme.CalloutBg(variant); !ok {
				t.Errorf("CalloutBg(%q) missing", variant)
			}
			if _, ok := theme.CalloutBorder(variant); !ok {
				t.Errorf("CalloutBorder(%q) missing", variant)
			}
		}
		if _, ok := theme.CalloutBorderSwatch(h); !ok {
			t.Errorf("CalloutBorderSwatch(%q) missing", h)
		}
	}

	// "neutral" alias for CalloutBorder maps to "gray".
	neutralBorder, ok := theme.CalloutBorder("neutral")
	grayBorder, _ := theme.CalloutBorder("gray")
	if !ok || neutralBorder != grayBorder {
		t.Errorf("CalloutBorder('neutral') = (%v, %v), want %v", neutralBorder, ok, grayBorder)
	}

	// Unknown hue returns !ok.
	if _, ok := theme.TextColor("magenta"); ok {
		t.Error("TextColor('magenta') should return false")
	}
	if _, ok := theme.BgColor("light-magenta"); ok {
		t.Error("BgColor('light-magenta') should return false")
	}

	// BgCanon behavior.
	if got := theme.BgCanon("medium-red"); got != "red" {
		t.Errorf("BgCanon('medium-red') = %q, want 'red'", got)
	}
	if got := theme.BgCanon("medium-gray"); got != "medium-gray" {
		t.Errorf("BgCanon('medium-gray') = %q, want 'medium-gray'", got)
	}

	// Layout & Typography metrics.
	if theme.SidebarWidth != 220 || theme.SidebarMin != 180 || theme.SidebarMax != 800 || theme.SidebarMinContent != 540 {
		t.Error("sidebar layout constants mismatch")
	}
	if runtime.GOOS == "darwin" && theme.TrafficLightsW != 92 {
		t.Errorf("darwin TrafficLightsW = %v, want 92", theme.TrafficLightsW)
	}
	if theme.BodySize != 15 || theme.BodyLine != 22 || theme.BlockGap != 13 {
		t.Error("body typography constants mismatch")
	}
	if theme.TitleMetrics != (theme.BlockMetrics{Size: 34, LineHeight: 55.25, MT: 0, MB: 0}) {
		t.Errorf("TitleMetrics = %+v, unexpected", theme.TitleMetrics)
	}

	expectedHeadings := []struct {
		level  int
		m      theme.BlockMetrics
		weight int
	}{
		{1, theme.BlockMetrics{Size: 21, LineHeight: 27, MT: 48, MB: 16}, 700},
		{2, theme.BlockMetrics{Size: 19, LineHeight: 25, MT: 36, MB: 16}, 700},
		{3, theme.BlockMetrics{Size: 18, LineHeight: 24, MT: 28, MB: 12}, 600},
		{4, theme.BlockMetrics{Size: 16, LineHeight: 25, MT: 16, MB: 16}, 600},
		{5, theme.BlockMetrics{Size: 15, LineHeight: 22, MT: 13, MB: 13}, 600},
		{6, theme.BlockMetrics{Size: 15, LineHeight: 22, MT: 13, MB: 13}, 600},
	}
	for _, tc := range expectedHeadings {
		if got := theme.HeadingMetrics(tc.level); got != tc.m {
			t.Errorf("HeadingMetrics(%d) = %+v, want %+v", tc.level, got, tc.m)
		}
		if got := theme.HeadingWeight(tc.level); got != tc.weight {
			t.Errorf("HeadingWeight(%d) = %d, want %d", tc.level, got, tc.weight)
		}
	}
}
