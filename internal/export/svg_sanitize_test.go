package export

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
)

func TestSanitizeSVGForExport(t *testing.T) {
	dirty := `<?xml version="1.0"?>
<svg viewBox="0 0 200 100" onload="alert(1)">
  <title>Clean Chart</title>
  <defs><linearGradient id="g1"><stop offset="0%" stop-color="#3b82f6"/></linearGradient></defs>
  <style>@import url(https://evil.test/x.css); rect { fill: url(#g1); stroke: url(https://evil.test/s.svg#x); }</style>
  <script>alert('xss')</script>
  <foreignObject width="100" height="40"><div>bad</div></foreignObject>
  <a href="javascript:alert(1)"><rect x="10" y="10" width="80" height="40" fill="url(#g1)" onclick="evil()"/></a>
  <use xlink:href="https://evil.test/icon.svg#bad" xmlns:xlink="http://www.w3.org/1999/xlink"/>
  <use href="#g1"/>
  <circle cx="120" cy="40" r="10" style="fill: #10b981; background: url(https://evil.test/bg.png);"/>
</svg>`

	out, ok := SanitizeSVGForExport(dirty)
	if !ok {
		t.Fatalf("expected valid SVG after sanitization")
	}
	for _, forbidden := range []string{"<script", "onload", "onclick", "foreignObject", "javascript:", "@import", "evil.test", "<a "} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("sanitized SVG still contains %q:\n%s", forbidden, out)
		}
	}
	for _, want := range []string{`xmlns="http://www.w3.org/2000/svg"`, "<title>Clean Chart</title>", `url(#g1)`, `href="#g1"`, `fill: #10b981`} {
		if !strings.Contains(out, want) {
			t.Fatalf("sanitized SVG missing %q:\n%s", want, out)
		}
	}

	if _, ok := SanitizeSVGForExport("<div>not svg</div>"); ok {
		t.Fatalf("expected non-SVG rejected")
	}
}

func TestExportHTMLAndPDFRenderInlineSVGCodeBlock(t *testing.T) {
	ctx := context.Background()
	docJSON := []byte(`{
		"type":"doc",
		"content":[
			{
				"type":"codeBlock",
				"attrs":{"language":"svg"},
				"content":[{"type":"text","text":"<svg viewBox=\"0 0 180 80\" xmlns=\"http://www.w3.org/2000/svg\"><title>Pipeline</title><rect x=\"5\" y=\"5\" width=\"170\" height=\"70\" rx=\"8\" fill=\"#eef4ff\" stroke=\"#3b82f6\" stroke-width=\"2\"/><script>alert(1)</script></svg>"}]
			}
		]
	}`)
	note := model.Note{
		ID:          "0195f8b0-eeee-7000-8000-000000000009",
		Title:       "SVG Export Test",
		ContentJSON: docJSON,
	}

	htmlBytes, err := ExportNoteHTML(ctx, note, ExportOptions{Theme: ThemeLight})
	if err != nil {
		t.Fatalf("ExportNoteHTML: %v", err)
	}
	htmlStr := string(htmlBytes)
	if !strings.Contains(htmlStr, `class="mote-mermaid mote-svg-diagram"`) || !strings.Contains(htmlStr, "<title>Pipeline</title>") {
		t.Fatalf("expected sanitized SVG figure in HTML export, got snippet:\n%s", htmlStr)
	}
	if strings.Contains(htmlStr, "alert(1)") {
		t.Fatalf("expected script stripped from HTML export SVG")
	}

	pdfBytes, err := ExportNotePDF(ctx, note, ExportOptions{Theme: ThemeLight})
	if err != nil {
		t.Fatalf("ExportNotePDF: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) || len(pdfBytes) < 1000 {
		t.Fatalf("expected valid non-trivial PDF output, got %d bytes", len(pdfBytes))
	}
}
