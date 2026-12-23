package tiptap

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMarkdownSVGBlockParsingAndRoundTrip(t *testing.T) {
	md := strings.Join([]string{
		"# Architecture",
		"",
		`<svg viewBox="0 0 120 40" xmlns="http://www.w3.org/2000/svg"><title>Single Line</title><rect width="120" height="40"/></svg>`,
		"",
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<svg viewBox="0 0 200 100" xmlns="http://www.w3.org/2000/svg">`,
		`  <title>Multi   Line Diagram</title>`,
		`  <g>`,
		`    <svg x="10" y="10" width="20" height="20"></svg>`,
		`  </g>`,
		`</svg>`,
		"",
		"```svg",
		`<svg viewBox="0 0 60 60"><circle cx="30" cy="30" r="20"/></svg>`,
		"```",
		"",
		`Inline mention <svg width="10" height="10"></svg> inside prose stays a paragraph.`,
		"",
		`<svg viewBox="0 0 100 100"><rect width="50" height="50"/>`,
	}, "\n")

	doc := MarkdownToDoc(md)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("Marshal doc: %v", err)
	}
	content := doc["content"].([]any)
	if len(content) != 6 {
		t.Fatalf("expected 6 blocks (heading, 3 svg codeBlocks, 2 paragraphs), got %d: %s", len(content), string(raw))
	}

	for _, idx := range []int{1, 2, 3} {
		blk := content[idx].(map[string]any)
		if blk["type"] != "codeBlock" {
			t.Fatalf("block %d type = %v, want codeBlock", idx, blk["type"])
		}
		attrs := blk["attrs"].(map[string]any)
		if attrs["language"] != "svg" {
			t.Fatalf("block %d language = %v, want svg", idx, attrs["language"])
		}
	}
	multiSVG := content[2].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(multiSVG, "<?xml") {
		t.Fatalf("expected <?xml declaration stripped, got %q", multiSVG)
	}

	inlineBlk := content[4].(map[string]any)
	if inlineBlk["type"] != "paragraph" {
		t.Fatalf("expected inline svg prose to remain paragraph, got %v", inlineBlk["type"])
	}
	unclosedBlk := content[5].(map[string]any)
	if unclosedBlk["type"] != "paragraph" {
		t.Fatalf("expected unclosed svg to remain paragraph, got %v", unclosedBlk["type"])
	}

	// Verify preview extraction
	previews, _ := ExtractPreviewBlocks(raw, 10)
	var svgPreviews []PreviewBlock
	for _, p := range previews {
		if p.Kind == "svg" {
			svgPreviews = append(svgPreviews, p)
		}
	}
	if len(svgPreviews) != 3 {
		t.Fatalf("expected 3 svg preview blocks, got %+v", previews)
	}
	if svgPreviews[0].Text != "Single Line" || svgPreviews[1].Text != "Multi Line Diagram" || svgPreviews[2].Text != "SVG Diagram" {
		t.Fatalf("unexpected svg preview labels: %+v", svgPreviews)
	}

	// Verify DocToMarkdown round-trips as ```svg fenced blocks
	outMD := DocToMarkdown(raw)
	if strings.Count(outMD, "```svg") != 3 {
		t.Fatalf("expected 3 ```svg fences in round-trip markdown:\n%s", outMD)
	}
}
