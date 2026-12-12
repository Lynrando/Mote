package tiptap

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHTMLBlockStateLosslessRoundTrip(t *testing.T) {
	// 1. Empty or "{}" state emits plain <!-- mote:html --> (100% backward compatible).
	docEmptyState := []byte(`{
		"type":"doc",
		"content":[{
			"type":"htmlBlock",
			"attrs":{"html":"<div class=\"kpi\">42</div>","state":"{}"}
		}]
	}`)
	mdPlain := DocToMarkdown(docEmptyState)
	if !strings.HasPrefix(mdPlain, "<!-- mote:html -->\n") {
		t.Fatalf("expected plain <!-- mote:html --> for empty/{} state, got:\n%s", mdPlain)
	}

	// 2. Non-empty valid JSON state round-trips losslessly via base64url state marker.
	wantState := `{"filter":"Q4","checked":[1,3],"title":"季度看板"}`
	docWithState := []byte(`{
		"type":"doc",
		"content":[{
			"type":"htmlBlock",
			"attrs":{"html":"<div id=\"chart\">Revenue</div>","state":` + mustJSONQuote(wantState) + `}
		}]
	}`)
	mdWithState := DocToMarkdown(docWithState)
	if !strings.Contains(mdWithState, "<!-- mote:html state=") || !strings.HasSuffix(mdWithState, "<!-- /mote:html -->") {
		t.Fatalf("expected state=<base64url> comment marker, got:\n%s", mdWithState)
	}

	lines := strings.Split(mdWithState, "\n")
	if !IsMoteHTMLOpenLine(lines[0]) {
		t.Fatalf("expected IsMoteHTMLOpenLine true for %q", lines[0])
	}
	parsedState, ok := ParseMoteHTMLOpenComment(lines[0])
	if !ok || parsedState != wantState {
		t.Fatalf("ParseMoteHTMLOpenComment = (%q, %v), want (%q, true)", parsedState, ok, wantState)
	}
	if stripped := StripMoteHTMLDelimiters(mdWithState); stripped != `<div id="chart">Revenue</div>` {
		t.Fatalf("StripMoteHTMLDelimiters = %q", stripped)
	}

	roundTrippedDoc := MarkdownToDocBytes(mdWithState)
	var root struct {
		Content []struct {
			Type  string         `json:"type"`
			Attrs map[string]any `json:"attrs"`
		} `json:"content"`
	}
	if err := json.Unmarshal(roundTrippedDoc, &root); err != nil {
		t.Fatalf("unmarshal roundTrippedDoc: %v", err)
	}
	if len(root.Content) != 1 || root.Content[0].Type != "htmlBlock" {
		t.Fatalf("unexpected content after round-trip: %+v", root.Content)
	}
	if gotHTML, _ := root.Content[0].Attrs["html"].(string); gotHTML != `<div id="chart">Revenue</div>` {
		t.Fatalf("html attr = %q", gotHTML)
	}
	if gotState, _ := root.Content[0].Attrs["state"].(string); gotState != wantState {
		t.Fatalf("state attr = %q, want %q", gotState, wantState)
	}
}

func TestMoteEmbedMarkdownRoundTripAndImageNonInterference(t *testing.T) {
	src := strings.Join([]string{
		"# Overview",
		"",
		"![[Architecture Spec]]",
		"",
		"![[Product Roadmap#Q4 Milestones]]",
		"",
		"![[Research Notes#^blk_alpha1]]",
		"",
		"![diagram](https://example.com/arch.png)",
	}, "\n")

	docBytes := MarkdownToDocBytes(src)
	var root struct {
		Content []struct {
			Type  string         `json:"type"`
			Attrs map[string]any `json:"attrs"`
		} `json:"content"`
	}
	if err := json.Unmarshal(docBytes, &root); err != nil {
		t.Fatalf("unmarshal docBytes: %v", err)
	}
	if len(root.Content) != 5 {
		t.Fatalf("expected 5 top-level blocks, got %d:\n%s", len(root.Content), string(docBytes))
	}

	cases := []struct {
		idx     int
		target  string
		heading string
		blockID string
	}{
		{1, "Architecture Spec", "", ""},
		{2, "Product Roadmap", "Q4 Milestones", ""},
		{3, "Research Notes", "", "blk_alpha1"},
	}
	for _, tc := range cases {
		blk := root.Content[tc.idx]
		if blk.Type != "moteEmbed" {
			t.Fatalf("block[%d].Type = %q, want moteEmbed", tc.idx, blk.Type)
		}
		if got, _ := blk.Attrs["target"].(string); got != tc.target {
			t.Fatalf("block[%d] target = %q, want %q", tc.idx, got, tc.target)
		}
		if got, _ := blk.Attrs["heading"].(string); got != tc.heading {
			t.Fatalf("block[%d] heading = %q, want %q", tc.idx, got, tc.heading)
		}
		if got, _ := blk.Attrs["blockId"].(string); got != tc.blockID {
			t.Fatalf("block[%d] blockId = %q, want %q", tc.idx, got, tc.blockID)
		}
	}

	// Standard Markdown image ![diagram](https://...) must NOT become moteEmbed.
	if root.Content[4].Type == "moteEmbed" {
		t.Fatalf("standard Markdown image must not parse as moteEmbed: %+v", root.Content[4])
	}

	// Round-trip back to Markdown preserves ![[...]] syntax verbatim.
	outMD := DocToMarkdown(docBytes)
	for _, wantLine := range []string{
		"![[Architecture Spec]]",
		"![[Product Roadmap#Q4 Milestones]]",
		"![[Research Notes#^blk_alpha1]]",
	} {
		if !strings.Contains(outMD, wantLine) {
			t.Fatalf("serialized Markdown missing %q:\n%s", wantLine, outMD)
		}
	}

	// Plain-text projection and template variables handle moteEmbed cleanly.
	plain, _, _, _ := ExtractProjection(docBytes)
	if !strings.Contains(plain, "Product Roadmap#Q4 Milestones") {
		t.Fatalf("expected plain text to include moteEmbed target#heading, got %q", plain)
	}
	tplDoc := MarkdownToDocBytes("![[Daily Log @Today]]")
	applied, err := ApplyTemplateVariables(tplDoc, time.Date(2026, 12, 11, 9, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ApplyTemplateVariables: %v", err)
	}
	if !strings.Contains(DocToMarkdown(applied), "![[Daily Log 2026-12-11]]") {
		t.Fatalf("expected template variable expansion in moteEmbed, got:\n%s", DocToMarkdown(applied))
	}
}

func TestExtractNoteLinksMoteEmbedTargetsHeadingsAndDeduplication(t *testing.T) {
	// 1. Document with ONLY moteEmbed nodes (no inline noteLink): target, heading, and #^blockId.
	embedOnlyMD := strings.Join([]string{
		"# Summary",
		"",
		"![[Architecture Spec]]",
		"",
		"![[Product Roadmap#Q4 Milestones]]",
		"",
		"![[Research Notes#^blk_alpha1]]",
		"",
		"![[Research Notes#^blk_beta2]]",
	}, "\n")
	embedOnlyDoc := MarkdownToDocBytes(embedOnlyMD)

	links := ExtractNoteLinks(embedOnlyDoc)
	if len(links) != 3 {
		t.Fatalf("expected 3 deduplicated links from moteEmbed-only doc, got %d: %+v", len(links), links)
	}
	if links[0].RawTarget != "Architecture Spec" || links[0].Label != "Architecture Spec" || links[0].Heading != "" {
		t.Fatalf("unexpected links[0]: %+v", links[0])
	}
	if links[1].RawTarget != "Product Roadmap" || links[1].Label != "Product Roadmap" || links[1].Heading != "Q4 Milestones" {
		t.Fatalf("unexpected links[1]: %+v", links[1])
	}
	if links[2].RawTarget != "Research Notes" || links[2].Label != "Research Notes" || links[2].Heading != "" {
		t.Fatalf("unexpected links[2]: %+v", links[2])
	}

	// 2. Deduplication alongside inline noteLink nodes + attrs["id"] fallback + empty placeholder ignore.
	const roadmapUUID = "0195a3bc-2222-7000-8000-000000000042"
	mixedDoc := []byte(`{
		"type": "doc",
		"content": [
			{
				"type": "paragraph",
				"content": [
					{"type": "text", "text": "See "},
					{"type": "noteLink", "attrs": {"targetId": "note-arch-1", "label": "Arch", "rawTarget": "Architecture Spec", "heading": ""}},
					{"type": "text", "text": " before reviewing."}
				]
			},
			{
				"type": "moteEmbed",
				"attrs": {"id": "blk_comment9", "target": "Architecture Spec", "heading": "", "blockId": ""}
			},
			{
				"type": "moteEmbed",
				"attrs": {"target": "Architecture Spec", "heading": "Storage Engine", "blockId": ""}
			},
			{
				"type": "moteEmbed",
				"attrs": {"id": "` + roadmapUUID + `", "heading": "Milestones"}
			},
			{
				"type": "moteEmbed",
				"attrs": {"id": "Legacy Spec", "heading": "API"}
			},
			{
				"type": "moteEmbed",
				"attrs": {"id": "blk_empty1", "target": "", "heading": "", "blockId": ""}
			}
		]
	}`)

	mixedLinks := ExtractNoteLinks(mixedDoc)
	if len(mixedLinks) != 4 {
		t.Fatalf("expected 4 deduplicated links from mixed doc, got %d: %+v", len(mixedLinks), mixedLinks)
	}
	// [0]: Architecture Spec (deduplicated inline noteLink + moteEmbed; keeps targetId & paragraph context)
	if mixedLinks[0].TargetID != "note-arch-1" || mixedLinks[0].RawTarget != "Architecture Spec" ||
		mixedLinks[0].Heading != "" || mixedLinks[0].Context != "See Arch before reviewing." {
		t.Fatalf("unexpected mixedLinks[0]: %+v", mixedLinks[0])
	}
	// [1]: Architecture Spec#Storage Engine (distinct heading preserved)
	if mixedLinks[1].RawTarget != "Architecture Spec" || mixedLinks[1].Heading != "Storage Engine" {
		t.Fatalf("unexpected mixedLinks[1]: %+v", mixedLinks[1])
	}
	// [2]: attrs["id"] with UUID sets TargetID & RawTarget
	if mixedLinks[2].TargetID != roadmapUUID || mixedLinks[2].RawTarget != roadmapUUID || mixedLinks[2].Heading != "Milestones" {
		t.Fatalf("unexpected mixedLinks[2]: %+v", mixedLinks[2])
	}
	// [3]: attrs["id"] with title sets RawTarget/Label without bogus TargetID
	if mixedLinks[3].TargetID != "" || mixedLinks[3].RawTarget != "Legacy Spec" || mixedLinks[3].Heading != "API" {
		t.Fatalf("unexpected mixedLinks[3]: %+v", mixedLinks[3])
	}

	// 3. ResolveNoteLinks resolves moteEmbed targets and preserves Markdown serialization.
	resolvedDoc, resolvedLinks, changed, err := ResolveNoteLinks(embedOnlyDoc, func(l ExtractedNoteLink) (string, bool) {
		switch l.RawTarget {
		case "Architecture Spec":
			return "0195a3bc-0000-7000-8000-000000000001", true
		case "Product Roadmap":
			return "0195a3bc-0000-7000-8000-000000000002", true
		default:
			return "", false
		}
	})
	if err != nil {
		t.Fatalf("ResolveNoteLinks on moteEmbed doc: %v", err)
	}
	if !changed || len(resolvedLinks) != 3 {
		t.Fatalf("expected changed=true and 3 links, got changed=%v links=%+v", changed, resolvedLinks)
	}
	if resolvedLinks[0].TargetID != "0195a3bc-0000-7000-8000-000000000001" ||
		resolvedLinks[1].TargetID != "0195a3bc-0000-7000-8000-000000000002" ||
		resolvedLinks[2].TargetID != "" {
		t.Fatalf("unexpected resolvedLinks: %+v", resolvedLinks)
	}
	reExtracted := ExtractNoteLinks(resolvedDoc)
	if len(reExtracted) != 3 || reExtracted[0].TargetID != "0195a3bc-0000-7000-8000-000000000001" || reExtracted[1].Heading != "Q4 Milestones" {
		t.Fatalf("unexpected re-extracted links after ResolveNoteLinks: %+v", reExtracted)
	}
	if md := DocToMarkdown(resolvedDoc); !strings.Contains(md, "![[Product Roadmap#Q4 Milestones]]") {
		t.Fatalf("expected DocToMarkdown preserved after ResolveNoteLinks, got:\n%s", md)
	}
}

func mustJSONQuote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}
