package contracts_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

func TestNoopMathMermaidRenderer(t *testing.T) {
	var r contracts.MathMermaidRenderer = contracts.NoopMathMermaidRenderer{}
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeLight)
		ui.Column(c).Fill().Gap(8).Padding(12).Children(func() {
			r.RenderInlineMath(c, `E = mc^2`, 14, false)
			r.RenderBlockMath(c, `\int_0^1 x^2\,dx = \frac{1}{3}`, 640, false)
			r.RenderMermaid(c, "graph TD\nA-->B", 640, false)
		})
	}, 800, 400)
	tt.SetDark(true)
}
