package theme_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

func TestQuietTokensLightAndDark(t *testing.T) {
	lt := theme.Tokens(false)
	if lt.Dark {
		t.Fatal("expected light tokens Dark=false")
	}
	if lt.BgLayout != ui.Hex("#eff0f1") {
		t.Errorf("light BgLayout = %+v, want #eff0f1", lt.BgLayout)
	}
	if lt.BgContainer != ui.Hex("#ffffff") {
		t.Errorf("light BgContainer = %+v, want #ffffff", lt.BgContainer)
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
	if lt.Primary != ui.Hex("#2f6fed") {
		t.Errorf("light Primary = %+v, want #2f6fed", lt.Primary)
	}

	dt := theme.Tokens(true)
	if !dt.Dark {
		t.Fatal("expected dark tokens Dark=true")
	}
	if dt.BgLayout != ui.Hex("#181819") {
		t.Errorf("dark BgLayout = %+v, want #181819", dt.BgLayout)
	}
	if dt.BgContainer != ui.Hex("#1c1c1c") {
		t.Errorf("dark BgContainer = %+v, want #1c1c1c", dt.BgContainer)
	}
	if dt.BgElevated != ui.Hex("#232325") {
		t.Errorf("dark BgElevated = %+v, want #232325", dt.BgElevated)
	}
	if dt.Text != ui.Hex("#ececed") {
		t.Errorf("dark Text = %+v, want #ececed", dt.Text)
	}
	if dt.TextSecondary != ui.Hex("#a1a1aa") {
		t.Errorf("dark TextSecondary = %+v, want #a1a1aa", dt.TextSecondary)
	}
	if dt.TextTertiary != ui.Hex("#71717a") {
		t.Errorf("dark TextTertiary = %+v, want #71717a", dt.TextTertiary)
	}
	if dt.Border != ui.RGBA(255, 255, 255, 0.09) {
		t.Errorf("dark Border = %+v, want rgba(255,255,255,0.09)", dt.Border)
	}
	if dt.Primary != ui.Hex("#5b8ff9") {
		t.Errorf("dark Primary = %+v, want #5b8ff9", dt.Primary)
	}
}

func TestQuietApplyRespectsThemeModes(t *testing.T) {
	mode := theme.ThemeSystem
	var (
		gotDark    bool
		gotPrimary ui.Color
		gotBg      ui.Color
	)
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c, mode)
		tk := theme.TokensOf(c)
		gotDark = tk.Dark
		gotPrimary = tk.Primary
		gotBg = tk.BgLayout
	}, 200, 120)

	// System light
	if gotDark || gotPrimary != ui.Hex("#2f6fed") || gotBg != ui.Hex("#eff0f1") {
		t.Fatalf("system light got dark=%v primary=%+v bg=%+v", gotDark, gotPrimary, gotBg)
	}

	// System dark
	tt.SetDark(true)
	if !gotDark || gotPrimary != ui.Hex("#5b8ff9") || gotBg != ui.Hex("#181819") {
		t.Fatalf("system dark got dark=%v primary=%+v bg=%+v", gotDark, gotPrimary, gotBg)
	}

	// Explicit light override while OS is dark
	mode = theme.ThemeLight
	tt.SetDark(true)
	if gotDark || gotPrimary != ui.Hex("#2f6fed") {
		t.Fatalf("forced light while OS dark got dark=%v primary=%+v", gotDark, gotPrimary)
	}

	// Explicit dark override while OS is light
	mode = theme.ThemeDark
	tt.SetDark(false)
	if !gotDark || gotPrimary != ui.Hex("#5b8ff9") {
		t.Fatalf("forced dark while OS light got dark=%v primary=%+v", gotDark, gotPrimary)
	}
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
