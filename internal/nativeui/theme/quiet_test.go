package theme_test

import (
	"bytes"
	"image/png"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

func compositeOver(fg, bg ui.Color) ui.Color {
	a := float64(fg.A) / 255.0
	inv := 1.0 - a
	return ui.Color{
		R: uint8(math.Round(float64(fg.R)*a + float64(bg.R)*inv)),
		G: uint8(math.Round(float64(fg.G)*a + float64(bg.G)*inv)),
		B: uint8(math.Round(float64(fg.B)*a + float64(bg.B)*inv)),
		A: 255,
	}
}

func relativeLuminance(c ui.Color) float64 {
	ch := func(v uint8) float64 {
		s := float64(v) / 255.0
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

func contrastRatio(fg, bg ui.Color) float64 {
	if fg.A < 255 {
		fg = compositeOver(fg, bg)
	}
	l1 := relativeLuminance(fg)
	l2 := relativeLuminance(bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func hslSaturation(c ui.Color) float64 {
	r := float64(c.R) / 255.0
	g := float64(c.G) / 255.0
	b := float64(c.B) / 255.0
	mx := math.Max(r, math.Max(g, b))
	mn := math.Min(r, math.Min(g, b))
	d := mx - mn
	if d == 0 {
		return 0
	}
	l := (mx + mn) / 2.0
	return d / (1.0 - math.Abs(2.0*l-1.0))
}

func TestQuietTokensLightAndDark(t *testing.T) {
	lt := theme.Tokens(false)
	if lt.Dark {
		t.Fatal("expected light tokens Dark=false")
	}
	if lt.BgLayout != ui.Hex("#eceeef") {
		t.Errorf("light BgLayout = %+v, want #eceeef", lt.BgLayout)
	}
	if lt.BgContainer != ui.Hex("#ffffff") {
		t.Errorf("light BgContainer = %+v, want #ffffff", lt.BgContainer)
	}
	if lt.BgContainerSecondary != ui.Hex("#f7f7f8") {
		t.Errorf("light BgContainerSecondary = %+v, want #f7f7f8", lt.BgContainerSecondary)
	}
	if lt.BgElevated != ui.Hex("#ffffff") {
		t.Errorf("light BgElevated = %+v, want #ffffff", lt.BgElevated)
	}
	if lt.Text != ui.Hex("#1f2329") {
		t.Errorf("light Text = %+v, want #1f2329", lt.Text)
	}
	if lt.TextSecondary != ui.Hex("#5c6370") {
		t.Errorf("light TextSecondary = %+v, want #5c6370", lt.TextSecondary)
	}
	if lt.TextTertiary != ui.Hex("#8c939f") {
		t.Errorf("light TextTertiary = %+v, want #8c939f", lt.TextTertiary)
	}
	if lt.Border != ui.RGBA(15, 23, 42, 0.08) {
		t.Errorf("light Border = %+v, want rgba(15,23,42,0.08)", lt.Border)
	}
	if lt.Primary != ui.Hex("#2c2f36") {
		t.Errorf("light Primary = %+v, want #2c2f36", lt.Primary)
	}
	if lt.Link != ui.Hex("#2b6ce6") {
		t.Errorf("light Link = %+v, want #2b6ce6", lt.Link)
	}
	if lt.LineWidth != theme.BorderHairline {
		t.Errorf("light LineWidth = %v, want %v", lt.LineWidth, theme.BorderHairline)
	}

	dt := theme.Tokens(true)
	if !dt.Dark {
		t.Fatal("expected dark tokens Dark=true")
	}
	if dt.BgLayout != ui.Hex("#343436") {
		t.Errorf("dark BgLayout = %+v, want #343436", dt.BgLayout)
	}
	if dt.BgContainer != ui.Hex("#1c1c1c") {
		t.Errorf("dark BgContainer = %+v, want #1c1c1c", dt.BgContainer)
	}
	if dt.BgElevated != ui.Hex("#242426") {
		t.Errorf("dark BgElevated = %+v, want #242426", dt.BgElevated)
	}
	if dt.Text != ui.Hex("#f0f0f2") {
		t.Errorf("dark Text = %+v, want #f0f0f2", dt.Text)
	}
	if dt.TextSecondary != ui.Hex("#9d9da3") {
		t.Errorf("dark TextSecondary = %+v, want #9d9da3", dt.TextSecondary)
	}
	if dt.TextTertiary != ui.Hex("#6e6e75") {
		t.Errorf("dark TextTertiary = %+v, want #6e6e75", dt.TextTertiary)
	}
	if dt.Border != ui.RGBA(255, 255, 255, 0.10) {
		t.Errorf("dark Border = %+v, want rgba(255,255,255,0.10)", dt.Border)
	}
	if dt.Primary != ui.Hex("#d8d8dc") {
		t.Errorf("dark Primary = %+v, want #d8d8dc", dt.Primary)
	}
	if dt.PrimaryForeground != ui.Hex("#1c1c1c") {
		t.Errorf("dark PrimaryForeground = %+v, want #1c1c1c", dt.PrimaryForeground)
	}
	if dt.Link != ui.Hex("#4e8ef7") {
		t.Errorf("dark Link = %+v, want #4e8ef7", dt.Link)
	}
	if dt.LineWidth != theme.BorderHairline {
		t.Errorf("dark LineWidth = %v, want %v", dt.LineWidth, theme.BorderHairline)
	}
}

func TestQuietPaletteSemanticTokensAndConstants(t *testing.T) {
	if theme.RadiusCard != 12 || theme.RadiusFolder != 14 || theme.RadiusPill != 8 || theme.RadiusSettingsGroup != 12 {
		t.Fatalf("unexpected Quiet radius constants: card=%v folder=%v pill=%v group=%v",
			theme.RadiusCard, theme.RadiusFolder, theme.RadiusPill, theme.RadiusSettingsGroup)
	}
	if theme.BorderHairline != 0.5 || theme.ToastTopOffset != 52 {
		t.Fatalf("unexpected hairline/toast constants: hairline=%v toastTop=%v", theme.BorderHairline, theme.ToastTopOffset)
	}

	lp := theme.PaletteFor(false)
	if lp.BgSidebar != ui.Hex("#eceeef") || lp.BgPaper != ui.Hex("#ffffff") {
		t.Errorf("light sidebar/paper mismatch: sidebar=%+v paper=%+v", lp.BgSidebar, lp.BgPaper)
	}
	if lp.BgCard != ui.Hex("#f7f7f8") || lp.BgCardHover != ui.Hex("#eff0f2") || lp.BgPillActive != ui.Hex("#e3e5e8") || lp.BgSearchPill != ui.Hex("#f2f3f5") {
		t.Errorf("light card/pill tokens unexpected: card=%+v hover=%+v active=%+v search=%+v",
			lp.BgCard, lp.BgCardHover, lp.BgPillActive, lp.BgSearchPill)
	}
	if lp.FolderBack != ui.Hex("#e5e7eb") || lp.FolderFront != ui.RGBA(244, 245, 247, 0.88) || lp.FolderBorder != ui.RGBA(15, 23, 42, 0.09) {
		t.Errorf("light folder tokens unexpected: back=%+v front=%+v border=%+v", lp.FolderBack, lp.FolderFront, lp.FolderBorder)
	}
	if lp.ToastBg != ui.RGBA(31, 35, 41, 0.92) || lp.ToastText != ui.Hex("#f5f6f8") || lp.ToastSuccess != ui.Hex("#34c759") {
		t.Errorf("light toast tokens unexpected: bg=%+v text=%+v ok=%+v", lp.ToastBg, lp.ToastText, lp.ToastSuccess)
	}
	if lp.ToastError.A == 0 || lp.ToastInfo.A == 0 || lp.DividerHairline.A == 0 || lp.RingHairline != ui.RGBA(15, 23, 42, 0.08) {
		t.Errorf("light toast/hairline tokens incomplete: err=%+v info=%+v div=%+v ring=%+v",
			lp.ToastError, lp.ToastInfo, lp.DividerHairline, lp.RingHairline)
	}

	dp := theme.PaletteFor(true)
	if dp.BgSidebar != ui.Hex("#343436") || dp.BgPaper != ui.Hex("#1c1c1c") {
		t.Errorf("dark sidebar/paper mismatch: sidebar=%+v paper=%+v", dp.BgSidebar, dp.BgPaper)
	}
	if dp.BgCard != ui.Hex("#242426") || dp.BgCardHover != ui.Hex("#2b2b2e") || dp.BgPillActive != ui.Hex("#3c3c40") || dp.BgSearchPill != ui.Hex("#28282b") {
		t.Errorf("dark card/pill tokens unexpected: card=%+v hover=%+v active=%+v search=%+v",
			dp.BgCard, dp.BgCardHover, dp.BgPillActive, dp.BgSearchPill)
	}
	if dp.FolderBack != ui.Hex("#2d2d30") || dp.FolderFront != ui.RGBA(62, 62, 66, 0.82) || dp.FolderBorder != ui.RGBA(255, 255, 255, 0.10) {
		t.Errorf("dark folder tokens unexpected: back=%+v front=%+v border=%+v", dp.FolderBack, dp.FolderFront, dp.FolderBorder)
	}
	if dp.ToastBg != ui.RGBA(40, 40, 43, 0.92) || dp.ToastText != ui.Hex("#f0f0f2") || dp.ToastSuccess != ui.Hex("#34c759") {
		t.Errorf("dark toast tokens unexpected: bg=%+v text=%+v ok=%+v", dp.ToastBg, dp.ToastText, dp.ToastSuccess)
	}
	if dp.Link != ui.Hex("#4e8ef7") || dp.ToastError.A == 0 || dp.ToastInfo != ui.Hex("#4e8ef7") || dp.DividerHairline.A == 0 || dp.RingHairline != ui.RGBA(255, 255, 255, 0.10) {
		t.Errorf("dark link/toast/hairline tokens unexpected: link=%+v err=%+v info=%+v div=%+v ring=%+v",
			dp.Link, dp.ToastError, dp.ToastInfo, dp.DividerHairline, dp.RingHairline)
	}
}

func TestQuietContrastAndSurfaceHierarchy(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		p := theme.PaletteFor(dark)
		tk := theme.Tokens(dark)

		// 1. Sidebar and main paper must be clearly differentiated (no flat dark slab or washed white-on-white).
		lumSidebar := relativeLuminance(p.BgSidebar)
		lumPaper := relativeLuminance(p.BgPaper)
		if dark {
			if lumSidebar <= lumPaper {
				t.Errorf("[%s] expected frosted sidebar (%+v, L=%.4f) lighter than matte canvas (%+v, L=%.4f)",
					mode, p.BgSidebar, lumSidebar, p.BgPaper, lumPaper)
			}
			if !(relativeLuminance(p.BgPaper) < relativeLuminance(p.BgCard) &&
				relativeLuminance(p.BgCard) < relativeLuminance(p.BgCardHover) &&
				relativeLuminance(p.BgCardHover) < relativeLuminance(p.BgPillActive)) {
				t.Errorf("[%s] expected monotonic dark surface elevation: paper < card < cardHover < pillActive", mode)
			}
		} else {
			if lumPaper <= lumSidebar {
				t.Errorf("[%s] expected white paper (%+v, L=%.4f) brighter than warm-gray sidebar (%+v, L=%.4f)",
					mode, p.BgPaper, lumPaper, p.BgSidebar, lumSidebar)
			}
		}

		// 2. Primary text must exceed WCAG AAA (7.0) on paper, sidebar, and card surfaces.
		for surfaceName, surface := range map[string]ui.Color{
			"BgPaper":   p.BgPaper,
			"BgSidebar": p.BgSidebar,
			"BgCard":    p.BgCard,
		} {
			if cr := contrastRatio(p.Text, surface); cr < 7.0 {
				t.Errorf("[%s] Text contrast on %s = %.2f, want >= 7.0", mode, surfaceName, cr)
			}
			if cr := contrastRatio(p.TextSecondary, surface); cr < 4.5 {
				t.Errorf("[%s] TextSecondary contrast on %s = %.2f, want >= 4.5", mode, surfaceName, cr)
			}
		}

		// 3. Links must meet WCAG AA (>= 4.5) on main paper.
		if cr := contrastRatio(p.Link, p.BgPaper); cr < 4.5 {
			t.Errorf("[%s] Link contrast on BgPaper = %.2f, want >= 4.5", mode, cr)
		}

		// 4. Capsule toast text must exceed WCAG AAA (>= 7.0) against its composited backdrop.
		toastBgComposited := compositeOver(p.ToastBg, p.BgPaper)
		if cr := contrastRatio(p.ToastText, toastBgComposited); cr < 7.0 {
			t.Errorf("[%s] ToastText contrast on ToastBg = %.2f, want >= 7.0", mode, cr)
		}

		// 5. Restrained control primary: low saturation (no garish high-saturation blocks) + AAA label & switch thumb contrast.
		if sat := hslSaturation(tk.Primary); sat > 0.20 {
			t.Errorf("[%s] Tokens.Primary HSL saturation = %.2f, want restrained <= 0.20", mode, sat)
		}
		if cr := contrastRatio(tk.PrimaryForeground, tk.Primary); cr < 7.0 {
			t.Errorf("[%s] Tokens PrimaryForeground/Primary contrast = %.2f, want >= 7.0", mode, cr)
		}
		// choice.Switch renders its thumb with tk.BgContainer on top of tk.Primary track when ON.
		if cr := contrastRatio(tk.BgContainer, tk.Primary); cr < 7.0 {
			t.Errorf("[%s] Switch thumb (BgContainer) on Primary track contrast = %.2f, want >= 7.0", mode, cr)
		}
	}
}

func TestQuietApplyRespectsThemeModes(t *testing.T) {
	mode := theme.ThemeSystem
	var (
		gotDark    bool
		gotPrimary ui.Color
		gotBg      ui.Color
		gotLink    ui.Color
	)
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c, mode)
		tk := theme.TokensOf(c)
		gotDark = tk.Dark
		gotPrimary = tk.Primary
		gotBg = tk.BgLayout
		gotLink = tk.Link
	}, 200, 120)

	// System light
	if gotDark || gotPrimary != ui.Hex("#2c2f36") || gotBg != ui.Hex("#eceeef") || gotLink != ui.Hex("#2b6ce6") {
		t.Fatalf("system light got dark=%v primary=%+v bg=%+v link=%+v", gotDark, gotPrimary, gotBg, gotLink)
	}

	// System dark
	tt.SetDark(true)
	if !gotDark || gotPrimary != ui.Hex("#d8d8dc") || gotBg != ui.Hex("#343436") || gotLink != ui.Hex("#4e8ef7") {
		t.Fatalf("system dark got dark=%v primary=%+v bg=%+v link=%+v", gotDark, gotPrimary, gotBg, gotLink)
	}

	// Explicit light override while OS is dark
	mode = theme.ThemeLight
	tt.SetDark(true)
	if gotDark || gotPrimary != ui.Hex("#2c2f36") || gotBg != ui.Hex("#eceeef") {
		t.Fatalf("forced light while OS dark got dark=%v primary=%+v bg=%+v", gotDark, gotPrimary, gotBg)
	}

	// Explicit dark override while OS is light
	mode = theme.ThemeDark
	tt.SetDark(false)
	if !gotDark || gotPrimary != ui.Hex("#d8d8dc") || gotBg != ui.Hex("#343436") {
		t.Fatalf("forced dark while OS light got dark=%v primary=%+v bg=%+v", gotDark, gotPrimary, gotBg)
	}
}

func TestQuietDesignTokensHeadlessRenderLightAndDark(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
		mode theme.ThemeMode
	}{
		{name: "light", dark: false, mode: theme.ThemeLight},
		{name: "dark", dark: true, mode: theme.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seg := 0
			swOn := true
			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.Apply(c, tc.mode)
				pal := theme.PaletteOf(c)

				ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
					// Left sidebar surface
					ui.Column(c).Width(180).FillHeight().Background(pal.BgSidebar).Padding(16).Gap(8).Children(func() {
						ui.Text(c, "我的文档").FontSize(13).FontWeight(500).TextColor(pal.Text)
						ui.Row(c).FillWidth().Padding(6, 10).Radius(theme.RadiusPill).Background(pal.BgPillActive).Children(func() {
							ui.Text(c, "工作空间").FontSize(12.5).TextColor(pal.Text)
						})
					})

					// Main paper canvas with card, pocket folder, and restrained controls
					ui.Column(c).Grow(1).FillHeight().Background(pal.BgPaper).Padding(20).Gap(14).Children(func() {
						ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
							action.Button(c.Key("primary-btn"), "保存", action.ButtonProps{Variant: action.Primary, Size: lobetheme.Small})
							action.Segmented(c.Key("seg"), &seg, []string{"全部", "最近"}, action.SegmentedProps{Size: lobetheme.Small})
							choice.Switch(c.Key("sw"), &swOn, choice.SwitchProps{})
							ui.Text(c, "[[Quiet.md 双链]]").FontSize(13).TextColor(pal.Link)
						})

						card := ui.Column(c).Width(240).Padding(12).Gap(6).
							Radius(theme.RadiusCard).
							Background(pal.BgCard)
						pal.ApplyHairlineRing(card)
						pal.ApplyCardShadow(card)
						card.Children(func() {
							ui.Text(c, "Quiet 卡片").FontSize(13.5).FontWeight(500).TextColor(pal.Text)
							ui.Box(c).FillWidth().Height(theme.BorderHairline).Background(pal.DividerHairline)
							ui.Text(c, "低噪极细边框与温润暗灰分层").FontSize(12).TextColor(pal.TextSecondary)
						})

						// Frosted pocket folder preview
						ui.Box(c).Size(120, 92).Radius(theme.RadiusFolder).Background(pal.FolderBack).
							Border(theme.BorderHairline, pal.FolderBorder).Children(func() {
							ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(62).
								Radius(theme.RadiusFolder).Background(pal.FolderFront).
								Border(theme.BorderHairline, pal.FolderBorder)
						})
					})
				})
			}, 640, 360, ui.TesterOptions{
				Dark:        tc.dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})

			tt.Frame()
			img := tt.Image()
			if img == nil {
				t.Fatalf("[%s] nil rendered image", tc.name)
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				t.Fatalf("[%s] png.Encode: %v", tc.name, err)
			}
			if buf.Len() == 0 {
				t.Fatalf("[%s] empty PNG buffer", tc.name)
			}

			// Verify sidebar pixel (x=20, y=300) and main paper pixel (x=560, y=300) actually differ in color.
			sbPx := img.RGBAAt(20, 300)
			paperPx := img.RGBAAt(560, 300)
			if sbPx == paperPx {
				t.Errorf("[%s] sidebar pixel %+v and paper pixel %+v should be visibly distinct", tc.name, sbPx, paperPx)
			}
			pal := theme.PaletteFor(tc.dark)
			if absDiffU8(sbPx.R, pal.BgSidebar.R) > 3 || absDiffU8(paperPx.R, pal.BgPaper.R) > 3 {
				t.Errorf("[%s] unexpected rendered tones: sidebar=%+v (want ~%+v), paper=%+v (want ~%+v)",
					tc.name, sbPx, pal.BgSidebar, paperPx, pal.BgPaper)
			}
		})
	}
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func TestQuietPalettesTypographyAndPresets(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.PaletteFor(dark)
		if len(p.TextColors) != 9 {
			t.Errorf("dark=%v len(TextColors)=%d, want 9", dark, len(p.TextColors))
		}
		if len(p.HighlightColors) != 6 {
			t.Errorf("dark=%v len(HighlightColors)=%d, want 6", dark, len(p.HighlightColors))
		}
		if len(p.StickyTones) != 5 {
			t.Errorf("dark=%v len(StickyTones)=%d, want 5", dark, len(p.StickyTones))
		}
		for _, k := range theme.StickyToneOrder {
			tone := p.StickyTone(k)
			if tone.Name != k || tone.Bg.A == 0 || tone.Border.A == 0 || tone.Text.A == 0 {
				t.Errorf("dark=%v invalid sticky tone %q: %+v", dark, k, tone)
			}
		}
		if len(p.Callouts) != 4 {
			t.Errorf("dark=%v len(Callouts)=%d, want 4", dark, len(p.Callouts))
		}
		for _, v := range theme.CalloutVariantOrder {
			co := p.CalloutTone(v)
			if co.Name != v || co.Bg.A == 0 || co.Border.A == 0 {
				t.Errorf("dark=%v invalid callout tone %q: %+v", dark, v, co)
			}
		}
		if p.WhiteboardBg.A == 0 || p.WhiteboardDot.A == 0 {
			t.Errorf("dark=%v whiteboard bg/dot must be non-zero", dark)
		}
		if p.ResolveWhiteboardStroke("ink") != p.Text {
			t.Errorf("dark=%v ResolveWhiteboardStroke(ink) != Text", dark)
		}
		if p.ResolveWhiteboardFill("transparent") != ui.Transparent {
			t.Errorf("dark=%v ResolveWhiteboardFill(transparent) != Transparent", dark)
		}
	}

	feishu := theme.MetricsFor(theme.TypographyFeishu)
	craft := theme.MetricsFor(theme.TypographyCraft)
	if feishu.BodySize != 16 || feishu.HeadingWeight != 500 {
		t.Errorf("unexpected feishu metrics: %+v", feishu)
	}
	if craft.BodySize != 15 || craft.HeadingWeight != 700 {
		t.Errorf("unexpected craft metrics: %+v", craft)
	}
	if theme.WidthStandard != 820 || theme.WidthWide != 1120 {
		t.Errorf("unexpected paper width constants: %d / %d", theme.WidthStandard, theme.WidthWide)
	}
	if theme.NormalizePaperWidth(800) != theme.WidthStandard || theme.NormalizePaperWidth(1120) != theme.WidthWide {
		t.Errorf("NormalizePaperWidth failed")
	}
}
