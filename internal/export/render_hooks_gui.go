//go:build !cli

package export

import "github.com/Lynrando/Mote/internal/ui/renderers"

func init() {
	mermaidSVGRenderer = renderers.RenderMermaidSVG
	mathSVGRenderer = renderers.RenderMathSVG
}
