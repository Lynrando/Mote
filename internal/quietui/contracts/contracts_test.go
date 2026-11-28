package contracts_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestNoopMathMermaidRendererLightAndDark(t *testing.T) {
	var r contracts.MathMermaidRenderer = contracts.NoopMathMermaidRenderer{}
	for _, dark := range []bool{false, true} {
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(dark, func() {
				ui.Column(c).Fill().Background(theme.BgBody()).Gap(8).Padding(12).Children(func() {
					r.RenderInlineMath(c, `E = mc^2`, 14, dark)
					r.RenderBlockMath(c, `\int_0^1 x^2\,dx = \frac{1}{3}`, 640, dark)
					r.RenderMermaid(c, "graph TD\nA-->B", 640, dark)
				})
			})
		}, 800, 400, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		if tt.Image() == nil {
			t.Fatalf("dark=%v: expected non-nil rendered image", dark)
		}
		if !tt.HasText("Mermaid") {
			t.Fatalf("dark=%v: expected fallback Mermaid label", dark)
		}
	}
}

func TestThemeAndTypographyParsers(t *testing.T) {
	if got := contracts.ParseThemeMode("DARK"); got != contracts.ThemeDark {
		t.Fatalf("ParseThemeMode(DARK) = %q, want %q", got, contracts.ThemeDark)
	}
	if got := contracts.ParseThemeMode("light"); got != contracts.ThemeLight {
		t.Fatalf("ParseThemeMode(light) = %q, want %q", got, contracts.ThemeLight)
	}
	if got := contracts.ParseThemeMode("unknown"); got != contracts.ThemeSystem {
		t.Fatalf("ParseThemeMode(unknown) = %q, want %q", got, contracts.ThemeSystem)
	}

	if got := contracts.ParseTypographyPreset("craft"); got != contracts.TypographyCraft {
		t.Fatalf("ParseTypographyPreset(craft) = %q, want %q", got, contracts.TypographyCraft)
	}
	if got := contracts.ParseTypographyPreset("other"); got != contracts.TypographyFeishu {
		t.Fatalf("ParseTypographyPreset(other) = %q, want %q", got, contracts.TypographyFeishu)
	}

	if contracts.WidthStandard != 740 || contracts.WidthWide != 960 {
		t.Fatalf("paper width constants = (%d, %d), want (740, 960)", contracts.WidthStandard, contracts.WidthWide)
	}
	if contracts.NormalizePaperWidth(740) != contracts.WidthStandard {
		t.Fatalf("NormalizePaperWidth(740) != %d", contracts.WidthStandard)
	}
	if contracts.NormalizePaperWidth(800) != contracts.WidthStandard {
		t.Fatalf("NormalizePaperWidth(800) != %d", contracts.WidthStandard)
	}
	if contracts.NormalizePaperWidth(960) != contracts.WidthWide {
		t.Fatalf("NormalizePaperWidth(960) != %d", contracts.WidthWide)
	}
	if contracts.NormalizePaperWidth(1120) != contracts.WidthWide {
		t.Fatalf("NormalizePaperWidth(1120) != %d", contracts.WidthWide)
	}

	feishu := contracts.MetricsFor(contracts.TypographyFeishu)
	craft := contracts.MetricsFor(contracts.TypographyCraft)
	if feishu.BodySize != 15 || feishu.LineHeight != 1.72 || feishu.ParagraphGap != 14 || craft.BodySize != 15 {
		t.Fatalf("unexpected typography metrics: feishu=%+v craft=%+v", feishu, craft)
	}
}
