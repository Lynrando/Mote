package tiptap

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHTMLBlockMarkdownRoundTripAndContainers(t *testing.T) {
	sampleHTML := `<style>.kpi{color:#2563eb}</style>
<div class="kpi">
  <h2>Q4 Revenue</h2>
  <p>$1.2M (+18%)</p>
  <details><summary>Details</summary><p>Nested details inside html</p></details>
  <hr>
  <!-- internal comment -->
</div>
<script>console.log("hidden_script_token");</script>`

	md := strings.Join([]string{
		"# Dashboard",
		"",
		"<!-- mote:html -->",
		sampleHTML,
		"<!-- /mote:html -->",
		"",
		"```html",
		"<p>Keep fenced html as codeBlock</p>",
		"```",
		"",
		"<!-- mote:html -->",
		"<!-- /mote:html -->",
		"",
		"::: columns",
		"::: column 50%",
		"Left prose",
		":::",
		"::: column 50%",
		"<!-- mote:html -->",
		"<section><h3>Column Widget</h3><p>::: not a column close</p></section>",
		"<!-- /mote:html -->",
		":::",
		":::",
		"",
		"<details><summary>Toggle with HTML</summary><!-- toggle:block -->",
		"",
		"<!-- mote:html -->",
		"<div><details><summary>Inner</summary></details><p>Inside toggle</p></div>",
		"<!-- /mote:html -->",
		"",
		"</details>",
	}, "\n")

	docJSON := FromMarkdown(md)
	var doc struct {
		Type    string           `json:"type"`
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(docJSON, &doc); err != nil {
		t.Fatalf("unmarshal docJSON: %v", err)
	}
	if doc.Type != "doc" {
		t.Fatalf("expected doc root, got %q", doc.Type)
	}

	// Verify top-level htmlBlock, fenced html codeBlock, empty htmlBlock, columnList, and toggleBlock.
	rawStr := string(docJSON)
	if strings.Count(rawStr, `"type":"htmlBlock"`) != 4 {
		t.Fatalf("expected 4 htmlBlock nodes (top, empty, column, toggle), got JSON:\n%s", rawStr)
	}
	if !strings.Contains(rawStr, `"type":"codeBlock"`) || !strings.Contains(rawStr, `"language":"html"`) {
		t.Fatalf("expected fenced ```html to remain codeBlock(language=html), got JSON:\n%s", rawStr)
	}

	// Verify lossless Markdown round-trip.
	outMD := ToMarkdown(docJSON)
	reparsedJSON := FromMarkdown(outMD)
	if string(reparsedJSON) != string(docJSON) {
		t.Fatalf("Markdown round-trip mismatch:\n--- outMD ---\n%s\n--- first ---\n%s\n--- second ---\n%s", outMD, docJSON, reparsedJSON)
	}
}

func TestHTMLBlockProjectionTemplateAndBlobs(t *testing.T) {
	sha := strings.Repeat("a", 64)
	rawHTML := `<style>body { font-family: sans-serif; /* secret_css_token */ }</style>
<article>
  <h1>Quarterly Summary</h1>
  <p>Growth reached {{date}} target of <strong>$2.4M</strong>.</p>
  <img src="assets/` + sha + `.png" alt="Chart" />
  <table><tr><th>Metric</th><th>Value</th></tr><tr><td>ARR</td><td>$2.4M</td></tr></table>
  <svg width="200" height="80"><rect width="200" height="80"/></svg>
</article>
<script>window.__secret_js_token = 42;</script>`

	docJSON, err := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Date: {{date}}"}}},
			map[string]any{"type": "htmlBlock", "attrs": map[string]any{"html": rawHTML}},
		},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	plain, excerpt, _, blobs := ExtractProjection(docJSON)
	if !strings.Contains(plain, "Quarterly Summary") || !strings.Contains(plain, "$2.4M") || !strings.Contains(plain, "ARR") {
		t.Fatalf("expected visible HTML text in plain projection, got %q (excerpt=%q)", plain, excerpt)
	}
	if strings.Contains(plain, "secret_css_token") || strings.Contains(plain, "__secret_js_token") || strings.Contains(plain, "<article>") {
		t.Fatalf("expected style/script/tags stripped from plain projection, got %q", plain)
	}
	if len(blobs) != 1 || blobs[0] != sha {
		t.Fatalf("expected htmlBlock referenced asset sha %q collected, got %v", sha, blobs)
	}

	// Template variable expansion must expand regular text but leave htmlBlock verbatim.
	expanded, err := ApplyTemplateVariables(docJSON, time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ApplyTemplateVariables: %v", err)
	}
	expStr := string(expanded)
	if !strings.Contains(expStr, "Date: 2026-12-02") {
		t.Fatalf("expected regular paragraph template variable expanded: %s", expStr)
	}
	if !strings.Contains(expStr, "Growth reached {{date}} target") {
		t.Fatalf("expected htmlBlock content preserved verbatim across template expansion: %s", expStr)
	}

	// SummarizeHTMLBlock extracts title, table rows, SVG flag, and bounded height.
	sum := SummarizeHTMLBlock(rawHTML)
	if sum.Title != "Quarterly Summary" {
		t.Errorf("summary title = %q, want %q", sum.Title, "Quarterly Summary")
	}
	if !sum.HasSVG || !sum.HasTable || len(sum.TableRows) != 2 {
		t.Errorf("unexpected summary structure: %+v", sum)
	}
	if sum.EstimatedHeight < 72 || sum.EstimatedHeight > 420 {
		t.Errorf("estimated height out of bounds: %d", sum.EstimatedHeight)
	}
}

func TestStripMoteHTMLDelimiters(t *testing.T) {
	wrapped := "<!-- mote:html -->\n<div>Hello</div>\n<!-- /mote:html -->"
	if got := StripMoteHTMLDelimiters(wrapped); got != "<div>Hello</div>" {
		t.Fatalf("StripMoteHTMLDelimiters = %q, want %q", got, "<div>Hello</div>")
	}
	plain := "<div>Hello</div>"
	if got := StripMoteHTMLDelimiters(plain); got != plain {
		t.Fatalf("StripMoteHTMLDelimiters plain = %q, want %q", got, plain)
	}
}

var benchHTMLPayload = `<style>
.grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 12px; }
.card { border: 1px solid var(--mote-border); border-radius: 10px; padding: 14px; background: var(--mote-card); }
</style>
<div class="grid">
  <div class="card"><h3>Active Users</h3><p>48,210 (+12.4%)</p></div>
  <div class="card"><h3>Net Retention</h3><p>118.2% (+2.1pp)</p></div>
  <div class="card"><h3>Latency p95</h3><p>42ms (-9ms)</p></div>
</div>
<table>
  <thead><tr><th>Region</th><th>Requests</th><th>Error Rate</th></tr></thead>
  <tbody>
    <tr><td>US-West</td><td>1.42M</td><td>0.03%</td></tr>
    <tr><td>EU-Central</td><td>980K</td><td>0.02%</td></tr>
    <tr><td>AP-East</td><td>760K</td><td>0.04%</td></tr>
  </tbody>
</table>
<script>document.querySelectorAll('.card').forEach(c => c.dataset.ready = '1');</script>`

func BenchmarkExtractHTMLPlainText(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ExtractHTMLPlainText(benchHTMLPayload)
	}
}

func BenchmarkExtractHTMLPlainTextUncached(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = extractHTMLPlainTextUncached(benchHTMLPayload)
	}
}

func BenchmarkSummarizeHTMLBlock(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = SummarizeHTMLBlock(benchHTMLPayload)
	}
}

func BenchmarkSummarizeHTMLBlockUncached(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = summarizeHTMLBlockUncached(benchHTMLPayload)
	}
}

func BenchmarkHTMLBlockMarkdownRoundTrip(b *testing.B) {
	md := "# Metrics\n\n<!-- mote:html -->\n" + benchHTMLPayload + "\n<!-- /mote:html -->\n\nClosing summary paragraph."
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		doc := FromMarkdown(md)
		_ = ToMarkdown(doc)
	}
}

func TestSummarizeHTMLBlockSinglePassParityAndCacheIsolation(t *testing.T) {
	cases := []struct {
		name string
		html string
	}{
		{"empty", "   \n\t "},
		{"dashboard", benchHTMLPayload},
		{"title_after_intro", `<p>Intro line</p><H2>  Late   Title  </H2><p>Line 2</p><p>Line 3</p><p>Line 4</p><p>Line 5</p><p>Line 6</p><p>Line 7</p>`},
		{"repeated_leading_title", `<h1>Dup</h1><p>Dup</p><p>Dup</p><p>1</p><p>2</p><p>3</p><p>4</p><p>5</p><p>6</p><p>7</p>`},
		{"repeated_leading_not_title", `<p>Same</p><p>Same</p><p>Same</p><p>Same</p><p>Same</p><p>Same</p><p>Same</p><h3>Other</h3><p>Tail</p>`},
		{"self_closing_and_inline_sep", `<div>Alpha<br/>Beta<span> Gamma</span></div><table><tr><th>A</th><th>B</th></tr><tr><td>1</td><td>2</td></tr></table><canvas/><svg/>`},
		{"skipped_elements_and_nbsp", `<STYLE>.x{color:red}</STYLE><noscript>hide1</noscript><template>hide2</template><p>Hello` + "\u00a0\u00a0" + `World</p><SCRIPT>var x = 1;</SCRIPT>`},
		{"inline_continuation_on_line_7", `<p>T</p><p>1</p><p>2</p><p>3</p><p>4</p><p>5</p><p>6 <strong>cont</strong></p><p>7</p><h1>T</h1>`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sum := summarizeHTMLBlockUncached(tc.html)
			// Verify Lines matches deriving lines directly from ExtractHTMLPlainText.
			plain := extractHTMLPlainTextUncached(tc.html)
			var wantLines []string
			if plain != "" {
				for _, rl := range strings.Split(plain, "\n") {
					clean := strings.TrimSpace(rl)
					if clean == "" {
						continue
					}
					if sum.Title != "" && clean == sum.Title && len(wantLines) == 0 {
						continue
					}
					wantLines = append(wantLines, clean)
					if len(wantLines) >= 6 {
						break
					}
				}
			}
			if len(sum.Lines) != len(wantLines) {
				t.Fatalf("Lines len = %d (%v), want %d (%v)", len(sum.Lines), sum.Lines, len(wantLines), wantLines)
			}
			for i := range wantLines {
				if sum.Lines[i] != wantLines[i] {
					t.Fatalf("Lines[%d] = %q, want %q", i, sum.Lines[i], wantLines[i])
				}
			}

			// Verify cached result matches uncached and isolates caller slice mutations.
			s1 := SummarizeHTMLBlock(tc.html)
			if len(s1.Lines) > 0 {
				orig := s1.Lines[0]
				s1.Lines[0] = "MUTATED"
				s2 := SummarizeHTMLBlock(tc.html)
				if s2.Lines[0] != orig {
					t.Fatalf("cache leaked mutation: got %q, want %q", s2.Lines[0], orig)
				}
			}
			if len(s1.TableRows) > 0 && len(s1.TableRows[0]) > 0 {
				orig := s1.TableRows[0][0]
				s1.TableRows[0][0] = "MUTATED"
				s2 := SummarizeHTMLBlock(tc.html)
				if s2.TableRows[0][0] != orig {
					t.Fatalf("cache leaked TableRows mutation: got %q, want %q", s2.TableRows[0][0], orig)
				}
			}
		})
	}

	// Verify bounded cache stays <= htmlBlockCacheCap under >128 distinct inputs.
	for i := 0; i < htmlBlockCacheCap+32; i++ {
		h := "<p>evict-" + strings.Repeat("x", i%17) + "-" + string(rune('a'+i%26)) + string(rune('A'+(i/26)%26)) + "</p>"
		_ = ExtractHTMLPlainText(h)
		_ = SummarizeHTMLBlock(h)
	}
	htmlPlainTextCache.mu.RLock()
	ptLen := len(htmlPlainTextCache.m)
	htmlPlainTextCache.mu.RUnlock()
	htmlSummaryCache.mu.RLock()
	sumLen := len(htmlSummaryCache.m)
	htmlSummaryCache.mu.RUnlock()
	if ptLen > htmlBlockCacheCap || sumLen > htmlBlockCacheCap {
		t.Fatalf("cache exceeded cap %d: plain=%d summary=%d", htmlBlockCacheCap, ptLen, sumLen)
	}
}
