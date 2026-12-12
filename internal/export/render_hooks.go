package export

import (
	"fmt"
	"html"
	"math"
	"strings"

	"github.com/Lynrando/Mote/internal/mermaid"
)

var (
	mermaidSVGRenderer = headlessRenderMermaidSVG
	mathSVGRenderer    = headlessRenderMathSVG
)

func renderMermaidSVG(source string, maxWidth float32, dark bool) (string, bool) {
	if mermaidSVGRenderer != nil {
		return mermaidSVGRenderer(source, maxWidth, dark)
	}
	return headlessRenderMermaidSVG(source, maxWidth, dark)
}

func renderMathSVG(latex string, display, dark bool) (string, bool) {
	if mathSVGRenderer != nil {
		return mathSVGRenderer(latex, display, dark)
	}
	return headlessRenderMathSVG(latex, display, dark)
}

func headlessRenderMermaidSVG(source string, maxWidth float32, dark bool) (string, bool) {
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return "", false
	}
	diag := mermaid.ParseMermaid(trimmed)
	if diag == nil || diag.Error != "" || diag.Kind == mermaid.MermaidUnknown {
		return "", false
	}

	bgNode := "#f8fafc"
	stroke := "#64748b"
	ink := "#0f172a"
	muted := "#475569"
	accent := "#2563eb"
	if dark {
		bgNode = "#1e293b"
		stroke = "#94a3b8"
		ink = "#f1f5f9"
		muted = "#94a3b8"
		accent = "#60a5fa"
	}

	var labels []string
	if diag.Title != "" {
		labels = append(labels, diag.Title)
	}
	for _, n := range diag.Nodes {
		lbl := strings.TrimSpace(n.Label)
		if lbl == "" {
			lbl = n.ID
		}
		if lbl != "" {
			labels = append(labels, lbl)
		}
	}
	for _, p := range diag.Participants {
		lbl := strings.TrimSpace(p.Label)
		if lbl == "" {
			lbl = p.ID
		}
		if lbl != "" {
			labels = append(labels, lbl)
		}
	}
	for _, t := range diag.GanttTasks {
		if strings.TrimSpace(t.Label) != "" {
			labels = append(labels, t.Label)
		}
	}
	for _, sl := range diag.PieSlices {
		labels = append(labels, fmt.Sprintf("%s (%.1f)", sl.Label, sl.Value))
	}
	if diag.MindmapRoot != nil {
		var walk func(m *mermaid.MindmapNode)
		walk = func(m *mermaid.MindmapNode) {
			if m == nil {
				return
			}
			if strings.TrimSpace(m.Label) != "" {
				labels = append(labels, m.Label)
			}
			for _, ch := range m.Children {
				walk(ch)
			}
		}
		walk(diag.MindmapRoot)
	}
	if len(labels) == 0 {
		labels = append(labels, diag.Kind.Label())
	}

	w := float32(640)
	if maxWidth > 120 && maxWidth < w {
		w = maxWidth
	}
	cols := min(3, max(1, len(labels)))
	rows := (len(labels) + cols - 1) / cols
	h := float32(48 + rows*58)

	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%.0f" height="%.0f" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`,
		w, h, w, h, html.EscapeString(diag.Kind.Label()))

	cellW := (w - 32) / float32(cols)
	type pt struct{ x, y float32 }
	posByIdx := make([]pt, len(labels))
	for i, lbl := range labels {
		r := i / cols
		c := i % cols
		bx := 16 + float32(c)*cellW + 8
		by := 24 + float32(r)*58
		bw := max(80, cellW-16)
		bh := float32(38)
		posByIdx[i] = pt{x: bx + bw*0.5, y: by + bh*0.5}
		fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="8" fill="%s" stroke="%s" stroke-width="1.2"/>`,
			bx, by, bw, bh, bgNode, stroke)
		fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="system-ui,sans-serif" font-size="12" fill="%s">%s</text>`,
			bx+bw*0.5, by+23, ink, html.EscapeString(lbl))
	}
	for i := 0; i+1 < len(posByIdx) && i < len(diag.Edges); i++ {
		a, b := posByIdx[i], posByIdx[i+1]
		fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.4"/>`,
			a.x, a.y+19, b.x, b.y-19, accent)
	}
	if len(diag.PieSlices) > 0 {
		var total float64
		for _, sl := range diag.PieSlices {
			if sl.Value > 0 {
				total += sl.Value
			}
		}
		if total > 0 {
			fmt.Fprintf(&sb, `<circle cx="%.1f" cy="%.1f" r="14" fill="none" stroke="%s" stroke-width="2"/>`, w-28, float32(22), muted)
		}
	}
	sb.WriteString(`</svg>`)
	return sb.String(), true
}

func readBracedArg(s string, start int) (content string, next int, ok bool) {
	for start < len(s) && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	if start >= len(s) || s[start] != '{' {
		return "", start, false
	}
	depth := 0
	for i := start; i < len(s); i++ {
		if s[i] == '{' {
			depth++
		} else if s[i] == '}' {
			depth--
			if depth == 0 {
				return s[start+1 : i], i + 1, true
			}
		}
	}
	return "", start, false
}

func formatHeadlessLaTeXExpr(raw string) string {
	s := cleanLaTeXForPDF(raw)
	for {
		idx := strings.Index(s, `\frac`)
		if idx < 0 {
			break
		}
		num, p1, ok1 := readBracedArg(s, idx+5)
		if !ok1 {
			break
		}
		den, p2, ok2 := readBracedArg(s, p1)
		if !ok2 {
			break
		}
		s = s[:idx] + "(" + formatHeadlessLaTeXExpr(num) + ")/(" + formatHeadlessLaTeXExpr(den) + ")" + s[p2:]
	}
	for _, cmd := range []string{`\sqrt`, `\text`, `\mathrm`, `\mathbf`, `\mathit`, `\mathcal`, `\overline`, `\hat`, `\vec`, `\bar`} {
		for {
			idx := strings.Index(s, cmd)
			if idx < 0 {
				break
			}
			inner, nextPos, ok := readBracedArg(s, idx+len(cmd))
			if !ok {
				break
			}
			prefix := ""
			if cmd == `\sqrt` {
				prefix = "√("
				inner += ")"
			}
			s = s[:idx] + prefix + formatHeadlessLaTeXExpr(inner) + s[nextPos:]
		}
	}
	s = strings.NewReplacer("{", "", "}", "", `\left`, "", `\right`, "", `\,`, " ", `\;`, " ", `\quad`, "  ").Replace(s)
	return strings.TrimSpace(s)
}

func headlessRenderMathSVG(latex string, display, dark bool) (string, bool) {
	trimmed := strings.TrimSpace(latex)
	if trimmed == "" {
		return "", false
	}
	ink := "#0f172a"
	if dark {
		ink = "#f1f5f9"
	}
	fontSize := 15.0
	if display {
		fontSize = 17.0
	}

	// Render top-level \frac{num}{den} as a true 2D vector fraction bar when display math starts with \frac.
	if idx := strings.Index(trimmed, `\frac`); display && idx >= 0 {
		if num, p1, ok1 := readBracedArg(trimmed, idx+5); ok1 {
			if den, p2, ok2 := readBracedArg(trimmed, p1); ok2 {
				pre := formatHeadlessLaTeXExpr(trimmed[:idx])
				numTxt := formatHeadlessLaTeXExpr(num)
				denTxt := formatHeadlessLaTeXExpr(den)
				post := formatHeadlessLaTeXExpr(trimmed[p2:])
				barW := math.Max(42, float64(max(len([]rune(numTxt)), len([]rune(denTxt))))*fontSize*0.56+16)
				preW := float64(len([]rune(pre))) * fontSize * 0.56
				postW := float64(len([]rune(post))) * fontSize * 0.56
				totalW := preW + barW + postW + 32
				h := fontSize*2.6 + 18
				barX := 16 + preW
				barY := h * 0.52
				var sb strings.Builder
				fmt.Fprintf(&sb,
					`<svg xmlns="http://www.w3.org/2000/svg" width="%.1f" height="%.1f" viewBox="0 0 %.1f %.1f" role="math" aria-label="%s" style="display:block;margin:0.5em auto;max-width:100%%;height:auto;overflow:visible;">`,
					totalW, h, totalW, h, html.EscapeString(trimmed))
				if pre != "" {
					fmt.Fprintf(&sb, `<text x="14" y="%.1f" font-family="Georgia,'Times New Roman',serif" font-style="italic" font-size="%.1f" fill="%s">%s</text>`,
						barY+5, fontSize, ink, html.EscapeString(pre))
				}
				fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="Georgia,'Times New Roman',serif" font-style="italic" font-size="%.1f" fill="%s">%s</text>`,
					barX+barW*0.5, barY-7, fontSize*0.92, ink, html.EscapeString(numTxt))
				fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.2"/>`,
					barX, barY, barX+barW, barY, ink)
				fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="Georgia,'Times New Roman',serif" font-style="italic" font-size="%.1f" fill="%s">%s</text>`,
					barX+barW*0.5, barY+fontSize+3, fontSize*0.92, ink, html.EscapeString(denTxt))
				if post != "" {
					fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" font-family="Georgia,'Times New Roman',serif" font-style="italic" font-size="%.1f" fill="%s">%s</text>`,
						barX+barW+6, barY+5, fontSize, ink, html.EscapeString(post))
				}
				sb.WriteString(`</svg>`)
				return sb.String(), true
			}
		}
	}

	cleaned := formatHeadlessLaTeXExpr(trimmed)
	if cleaned == "" {
		return "", false
	}
	w := math.Max(48, float64(len([]rune(cleaned)))*fontSize*0.58+20)
	h := fontSize + 14
	style := "vertical-align:-4px;overflow:visible;"
	if display {
		style = "display:block;margin:0.5em auto;max-width:100%;height:auto;overflow:visible;"
	}
	svg := fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%.1f" height="%.1f" viewBox="0 0 %.1f %.1f" role="math" aria-label="%s" style="%s"><text x="%.1f" y="%.1f" text-anchor="middle" font-family="Georgia,'Times New Roman',serif" font-style="italic" font-size="%.1f" fill="%s">%s</text></svg>`,
		w, h, w, h, html.EscapeString(trimmed), style, w*0.5, fontSize+4, fontSize, ink, html.EscapeString(cleaned),
	)
	return svg, true
}
