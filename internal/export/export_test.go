package export_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/export"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func makeSamplePNG(t *testing.T) (string, []byte) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 24, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 24; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 58, G: 133, B: 247, A: 220})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return hex.EncodeToString(sum[:]), buf.Bytes()
}

func makeSampleJPEG(t *testing.T) (string, []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 240, G: 160, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return hex.EncodeToString(sum[:]), buf.Bytes()
}

func TestExportNoteHTMLStandaloneRichFeatures(t *testing.T) {
	ctx := context.Background()
	pngSHA, pngBytes := makeSamplePNG(t)

	md := strings.Join([]string{
		"## Architecture Overview",
		"Paragraph with **bold**, *italic*, ~~strike~~, `inline code`, [Mote Site](https://example.com), ==highlighted==, inline math $E = mc^2$, and wikilink [[System Design]].",
		"- Bullet one\n- Bullet two",
		"1. First step\n2. Second step",
		"- [ ] Pending task\n- [x] Completed task",
		"> [!TIP] 💡\n> Local-first zero-CGO storage.",
		"<details open><summary> Collapsible Details</summary>\n\nNested toggle content.\n\n</details>",
		":::columns\n:::column{width=0.5}\nLeft column prose\n:::\n:::column{width=0.5}\nRight column prose\n:::\n:::",
		"| Component | Engine |\n| --- | --- |\n| Search | Hybrid FTS5 + Vector |\n| Export | Pure-Go HTML & PDF |",
		"```mermaid\nflowchart LR\n  A[SQLite WAL] --> B(Hybrid Reranker)\n```",
		"$$\n\\sum_{i=1}^{n} x_i\n$$",
		fmt.Sprintf("![Vault Diagram](assets/%s.png)", pngSHA),
		fmt.Sprintf("<!-- mote:html -->\n<div class=\"dash\"><img src=\"assets/%s.png\" alt=\"inline\"><h4>Widget Metric: 99.9%%</h4></div>\n<!-- /mote:html -->", pngSHA),
	}, "\n\n")

	docBytes := tiptap.MarkdownToDocBytesWithImages(md, func(rawTarget, alt string) *tiptap.ImageNodeAttrs {
		if strings.Contains(rawTarget, pngSHA) {
			return &tiptap.ImageNodeAttrs{SHA256: pngSHA, Caption: alt}
		}
		return nil
	})

	note := model.Note{
		ID:          "0195f8b0-aaaa-7000-8000-000000000001",
		Title:       "Phase 3 Standalone Export & 知识图谱",
		ContentJSON: docBytes,
		UpdatedAt:   1730000000000,
	}

	loader := func(_ context.Context, sha string) (*export.BlobData, error) {
		if sha == pngSHA {
			return &export.BlobData{SHA256: pngSHA, MimeType: "image/png", Data: pngBytes}, nil
		}
		return nil, nil
	}

	htmlBytes, err := export.ExportNoteHTML(ctx, note, export.Options{
		Theme:      export.ThemeAuto,
		Tags:       []string{"architecture", "export"},
		FolderPath: "Engineering/Specs",
		Properties: []export.PropertyItem{{Name: "Status", Value: "Shipped"}},
		BlobLoader: loader,
	})
	if err != nil {
		t.Fatalf("ExportNoteHTML: %v", err)
	}
	htmlStr := string(htmlBytes)

	required := []string{
		"<!DOCTYPE html>",
		`data-theme="auto"`,
		"--mote-bg:",
		"--mote-fg:",
		"--mote-card:",
		"--mote-border:",
		"--mote-accent:",
		"@media print",
		"window.mote",
		"Phase 3 Standalone Export &amp; 知识图谱",
		"#architecture",
		"Engineering/Specs",
		"Status",
		"Shipped",
		"<strong>bold</strong>",
		"<em>italic</em>",
		"<s>strike</s>",
		"<code>inline code</code>",
		"<mark>",
		`class="mote-wikilink"`,
		`href="mote://note/System%20Design"`,
		`class="mote-task-list"`,
		`type="checkbox" disabled checked`,
		`class="mote-callout mote-callout-tip"`,
		"<details",
		`class="mote-columns"`,
		"<table>",
		`class="mote-mermaid"`,
		"<svg",
		"data:image/png;base64,",
		"Widget Metric: 99.9%",
	}
	for _, needle := range required {
		if !strings.Contains(htmlStr, needle) {
			t.Errorf("ExportNoteHTML output missing expected fragment %q", needle)
		}
	}
}

func TestExportNotePDFMultiPageUnicodeImagesAndValidXref(t *testing.T) {
	ctx := context.Background()
	pngSHA, pngBytes := makeSamplePNG(t)
	jpgSHA, jpgBytes := makeSampleJPEG(t)

	var sections []string
	sections = append(sections,
		"# Pure-Go PDF Export Specification",
		"Supports CJK & Unicode safely: 知识图谱与纯 Go 离线矢量导出 (escaped parens (like this) & backslashes \\test).",
		"- [x] Multi-page automatic pagination\n- [ ] Byte-accurate xref verification",
		"> [!INFO]\n> Zero external binaries or CGO dependencies.",
		"| Feature | Implementation |\n| --- | --- |\n| Fonts | WinAnsi + Type0 UniGB-UTF16-H |\n| Images | FlateDecode PNG + DCTDecode JPEG |",
		"```go\nfunc main() {\n    println(\"CGO_ENABLED=0\")\n}\n```",
		fmt.Sprintf("![Sample PNG](assets/%s.png)", pngSHA),
		fmt.Sprintf("![Sample JPEG](assets/%s.jpg)", jpgSHA),
	)
	// Add enough paragraphs to force multi-page (> 1 page) pagination.
	for i := 1; i <= 45; i++ {
		sections = append(sections, fmt.Sprintf("## Section %d\nThis paragraph verifies clean word-wrapping within page margins across multi-page PDF documents without overflowing right bounds or corrupting streams. 第 %d 节跨页排版测试。", i, i))
	}

	docBytes := tiptap.MarkdownToDocBytesWithImages(strings.Join(sections, "\n\n"), func(rawTarget, alt string) *tiptap.ImageNodeAttrs {
		if strings.Contains(rawTarget, pngSHA) {
			return &tiptap.ImageNodeAttrs{SHA256: pngSHA, Caption: alt}
		}
		if strings.Contains(rawTarget, jpgSHA) {
			return &tiptap.ImageNodeAttrs{SHA256: jpgSHA, Caption: alt}
		}
		return nil
	})

	note := model.Note{
		ID:          "0195f8b0-bbbb-7000-8000-000000000002",
		Title:       "Multi-Page PDF & 中文排版验证",
		ContentJSON: docBytes,
		UpdatedAt:   1730000000000,
	}

	loader := func(_ context.Context, sha string) (*export.BlobData, error) {
		switch sha {
		case pngSHA:
			return &export.BlobData{SHA256: pngSHA, MimeType: "image/png", Data: pngBytes}, nil
		case jpgSHA:
			return &export.BlobData{SHA256: jpgSHA, MimeType: "image/jpeg", Data: jpgBytes}, nil
		default:
			return nil, nil
		}
	}

	pdfBytes, err := export.ExportNotePDF(ctx, note, export.Options{
		Theme:      export.ThemeLight,
		Tags:       []string{"pdf", "pure-go"},
		BlobLoader: loader,
	})
	if err != nil {
		t.Fatalf("ExportNotePDF: %v", err)
	}

	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4\n")) {
		t.Fatalf("PDF missing %%PDF-1.4 header")
	}
	if !bytes.HasSuffix(bytes.TrimSpace(pdfBytes), []byte("%%EOF")) {
		t.Fatalf("PDF missing trailing %%%%EOF")
	}
	for _, token := range []string{
		"/Type /Catalog",
		"/Type /Pages",
		"/Subtype /Image",
		"/Filter /FlateDecode",
		"/Filter /DCTDecode",
		"/Encoding /UniGB-UTF16-H",
		"Page 1 of ",
		"Page 2 of ",
	} {
		if !bytes.Contains(pdfBytes, []byte(token)) {
			t.Errorf("PDF missing expected structure/content token %q", token)
		}
	}

	// Mathematically verify startxref and EVERY object offset in the xref table!
	verifyValidPDFStructureAndXref(t, pdfBytes)
}

func verifyValidPDFStructureAndXref(t *testing.T, pdfBytes []byte) {
	t.Helper()
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4\n")) {
		t.Fatalf("PDF missing %%PDF-1.4 header")
	}
	if !bytes.HasSuffix(bytes.TrimSpace(pdfBytes), []byte("%%EOF")) {
		t.Fatalf("PDF missing trailing %%%%EOF")
	}
	sxIdx := bytes.LastIndex(pdfBytes, []byte("startxref\n"))
	if sxIdx < 0 {
		t.Fatalf("missing startxref")
	}
	afterSX := strings.TrimSpace(string(pdfBytes[sxIdx+len("startxref\n"):]))
	offsetLine := strings.SplitN(afterSX, "\n", 2)[0]
	xrefPos, err := strconv.Atoi(strings.TrimSpace(offsetLine))
	if err != nil || xrefPos <= 0 || xrefPos >= len(pdfBytes) {
		t.Fatalf("invalid startxref offset %q: %v", offsetLine, err)
	}
	if !bytes.HasPrefix(pdfBytes[xrefPos:], []byte("xref\n")) {
		t.Fatalf("startxref offset %d does not point to 'xref\\n' (found %q)", xrefPos, string(pdfBytes[xrefPos:min(len(pdfBytes), xrefPos+20)]))
	}

	xrefSection := string(pdfBytes[xrefPos:])
	trailerIdx := strings.Index(xrefSection, "trailer\n")
	if trailerIdx < 0 {
		t.Fatalf("missing trailer after xref")
	}
	xrefLines := strings.Split(strings.TrimSpace(xrefSection[:trailerIdx]), "\n")
	if len(xrefLines) < 5 {
		t.Fatalf("unexpected short xref table: %v", xrefLines)
	}
	for objID, entry := range xrefLines[2:] {
		if strings.HasSuffix(strings.TrimSpace(entry), "f") {
			continue
		}
		fields := strings.Fields(entry)
		if len(fields) != 3 || fields[2] != "n" {
			t.Fatalf("malformed xref entry %d: %q", objID, entry)
		}
		off, pErr := strconv.Atoi(fields[0])
		if pErr != nil || off <= 0 || off >= xrefPos {
			t.Fatalf("invalid object %d offset %q", objID, fields[0])
		}
		expectedObjHeader := fmt.Sprintf("%d 0 obj\n", objID)
		if !bytes.HasPrefix(pdfBytes[off:], []byte(expectedObjHeader)) {
			t.Fatalf("xref offset %d for object %d points to %q instead of %q",
				off, objID, string(pdfBytes[off:min(len(pdfBytes), off+24)]), expectedObjHeader)
		}
	}
}

func TestMoteEmbedTransclusionInHTMLAndPDFAndServiceWiring(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	st, err := sqlite.Open(ctx, filepath.Join(tmpDir, "mote_embed.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ops := noteops.NewService(st, events.NewBroker())
	svc := export.NewService(ops, nil)

	// 1. Target note with headings and explicit block IDs (`attrs.id` + `^blk_` suffix).
	roadmapDoc := []byte(`{
		"type":"doc",
		"content":[
			{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"Product Roadmap"}]},
			{"type":"paragraph","content":[{"type":"text","text":"Top-level intro line."}]},
			{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Q4 Milestones"}]},
			{"type":"paragraph","content":[{"type":"text","text":"Ship pure-Go SVG vector PDF engine."}]},
			{"type":"paragraph","attrs":{"id":"blk_alpha7"},"content":[{"type":"text","text":"Zero-CGO standalone CLI parity."}]},
			{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Backlog"}]},
			{"type":"paragraph","content":[{"type":"text","text":"Future ideas outside Q4."}]}
		]
	}`)
	roadmap, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Product Roadmap",
		ContentJSON: roadmapDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote(Product Roadmap): %v", err)
	}

	// 2. Hidden note that MUST NOT leak when transcluded from a non-hidden note.
	secret, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Classified Vault Note",
		Content: "TOP_SECRET_ALPHA_PAYLOAD",
	})
	if err != nil {
		t.Fatalf("CreateNote(Classified): %v", err)
	}
	if _, err := ops.SetNoteHidden(ctx, secret.ID, true); err != nil {
		t.Fatalf("SetNoteHidden: %v", err)
	}

	// 3. Host note embedding by case-insensitive title + #Heading, ID-prefix + #blk_... (omitted ^!),
	// exact UUID + #^blk_..., and hidden note target.
	prefix := roadmap.ID[:8]
	hostMD := strings.Join([]string{
		"# Release Brief",
		"",
		"![[product roadmap#Q4 Milestones]]",
		"",
		fmt.Sprintf("![[%s#blk_alpha7]]", prefix),
		"",
		fmt.Sprintf("![[%s#^blk_alpha7]]", roadmap.ID),
		"",
		"![[Classified Vault Note]]",
	}, "\n")
	host, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Release Brief",
		Content: hostMD,
	})
	if err != nil {
		t.Fatalf("CreateNote(Release Brief): %v", err)
	}

	// Export HTML via export.Service (verifies automatic ResolveEmbed wiring).
	_, _, _, htmlBytes, err := svc.ExportNote(ctx, host.ID, export.FormatHTML, export.ThemeLight)
	if err != nil {
		t.Fatalf("svc.ExportNote(HTML): %v", err)
	}
	htmlStr := string(htmlBytes)

	for _, want := range []string{
		`<blockquote class="mote-embed">`,
		`class="mote-embed-header"`,
		`Product Roadmap`,
		`#Q4 Milestones`,
		`Ship pure-Go SVG vector PDF engine.`,
		`Zero-CGO standalone CLI parity.`,
		`#^blk_alpha7`,
	} {
		if !strings.Contains(htmlStr, want) {
			t.Errorf("exported HTML missing expected moteEmbed fragment %q", want)
		}
	}
	if strings.Contains(htmlStr, "Future ideas outside Q4.") {
		t.Errorf("heading transclusion leaked content from subsequent heading section")
	}
	if strings.Contains(htmlStr, "TOP_SECRET_ALPHA_PAYLOAD") {
		t.Fatalf("SECURITY: exported HTML leaked hidden note content via moteEmbed!")
	}

	// Export PDF via ExportServiceNote (verifies shaded callout box + bold header + wrapped excerpt lines in PDF).
	_, _, _, pdfBytes, err := export.ExportServiceNote(ctx, ops, nil, host.ID, export.FormatPDF, export.ThemeLight)
	if err != nil {
		t.Fatalf("ExportServiceNote(PDF): %v", err)
	}
	verifyValidPDFStructureAndXref(t, pdfBytes)
	pdfStr := string(pdfBytes)

	for _, wantPDF := range []string{
		"Product Roadmap",
		"#Q4",
		"Milestones",
		"Ship",
		"SVG",
		"Zero-",
		"#^blk_",
		"3.20 ", // left accent stripe width in drawEmbedCard
		"re B",  // shaded card fill + border
	} {
		if !strings.Contains(pdfStr, wantPDF) {
			t.Errorf("exported PDF missing expected moteEmbed token %q", wantPDF)
		}
	}
	if strings.Contains(pdfStr, "TOP_SECRET_ALPHA_PAYLOAD") {
		t.Fatalf("SECURITY: exported PDF leaked hidden note content via moteEmbed!")
	}
}

func TestExportNoteHTMLInjectsPersistedHTMLBlockState(t *testing.T) {
	ctx := context.Background()
	persistedState := `{"filter":"Q4","count":42,"checked":[1,3],"unsafe":"</script><script>evil()</script>"}`
	stateQuoted, err := json.Marshal(persistedState)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	docJSON := []byte(fmt.Sprintf(`{
		"type":"doc",
		"content":[
			{
				"type":"htmlBlock",
				"attrs":{
					"html":"<div id=\"w1\"><button id=\"inc\">+1</button><script>const s = window.mote.getState(); window.mote.setState({ count: s.count + 1 });</script></div>",
					"state":%s
				}
			},
			{
				"type":"htmlBlock",
				"attrs":{
					"html":"<div id=\"w2\">Invalid state fallback</div>",
					"state":"{corrupted-json"
				}
			}
		]
	}`, string(stateQuoted)))

	note := model.Note{
		ID:          "0195f8b0-cccc-7000-8000-000000000003",
		Title:       "Interactive Stateful Dashboard",
		ContentJSON: docJSON,
	}

	htmlBytes, err := export.ExportNoteHTML(ctx, note, export.ExportOptions{Theme: export.ThemeLight})
	if err != nil {
		t.Fatalf("ExportNoteHTML: %v", err)
	}
	htmlStr := string(htmlBytes)

	for _, want := range []string{
		`data-mote-block="hb-0"`,
		`window.__moteInitBlockState("hb-0",{"filter":"Q4","count":42,"checked":[1,3],"unsafe":"\u003c/script\u003e\u003cscript\u003eevil()\u003c/script\u003e"})`,
		`data-mote-block="hb-1"`,
		`window.__moteInitBlockState("hb-1",{})`,
		`getState: function()`,
		`setState: function(patch, opts)`,
	} {
		if !strings.Contains(htmlStr, want) {
			t.Errorf("exported HTML missing expected state bridge fragment %q", want)
		}
	}
	if strings.Contains(htmlStr, "</script><script>evil()</script>") {
		t.Fatalf("unescaped </script> breakout present in exported HTML")
	}

	// Verify the state seeding script appears BEFORE the block's inner HTML inside the container.
	seedIdx := strings.Index(htmlStr, `window.__moteInitBlockState("hb-0"`)
	widgetIdx := strings.Index(htmlStr, `<div id="w1">`)
	if seedIdx < 0 || widgetIdx < 0 || seedIdx >= widgetIdx {
		t.Fatalf("expected __moteInitBlockState script (%d) to precede widget HTML (%d)", seedIdx, widgetIdx)
	}
}

func TestExportNotePDFVectorMermaidMathAndHTMLBlocks(t *testing.T) {
	ctx := context.Background()

	// 1. Verify Mermaid (flowchart, pie, erDiagram), LaTeX blockMath, inline <svg> htmlBlock,
	// structured <table> htmlBlock, and <canvas> htmlBlock all render real vector/card content in PDF.
	docJSON := []byte(`{
		"type":"doc",
		"content":[
			{
				"type":"codeBlock",
				"attrs":{"language":"mermaid"},
				"content":[{"type":"text","text":"flowchart LR\n  A[Ingest Engine] --> B{Vector Index}\n  B -->|hit| C([PDF Stream])"}]
			},
			{
				"type":"codeBlock",
				"attrs":{"language":"mermaid"},
				"content":[{"type":"text","text":"pie title Storage Breakdown\n  \"Vectors\" : 45\n  \"Blobs\" : 35\n  \"FTS5\" : 20"}]
			},
			{
				"type":"codeBlock",
				"attrs":{"language":"mermaid"},
				"content":[{"type":"text","text":"erDiagram\n  NOTE ||--o{ BLOCK : contains\n  NOTE {\n    string id PK\n    string title\n  }"}]
			},
			{
				"type":"blockMath",
				"attrs":{"latex":"\\frac{\\sum_{i=1}^{n} \\sqrt{x_i}}{2\\pi}"}
			},
			{
				"type":"htmlBlock",
				"attrs":{
					"id":"blk_svg1",
					"html":"<svg viewBox=\"0 0 220 90\" xmlns=\"http://www.w3.org/2000/svg\"><g transform=\"translate(10,10)\"><rect x=\"0\" y=\"0\" width=\"200\" height=\"70\" rx=\"8\" fill=\"#eef4ff\" stroke=\"#3a85f7\" stroke-width=\"2\"/><circle cx=\"35\" cy=\"35\" r=\"18\" fill=\"#3a85f7\"/><polyline points=\"70,50 95,22 125,40 165,16\" fill=\"none\" stroke=\"#10b981\" stroke-width=\"2.5\"/><text x=\"125\" y=\"62\" text-anchor=\"middle\" font-size=\"12\" fill=\"#191c24\">Inline Vector Chart</text></g></svg>"
				}
			},
			{
				"type":"htmlBlock",
				"attrs":{
					"id":"blk_tbl1",
					"html":"<div><h3>Latency Matrix</h3><table><tr><th>Tier</th><th>P99</th></tr><tr><td>Local SQLite</td><td>0.4ms</td></tr></table></div>"
				}
			},
			{
				"type":"htmlBlock",
				"attrs":{
					"id":"blk_canvas1",
					"html":"<canvas id=\"oscilloscope\" width=\"480\" height=\"180\"></canvas><script>const ctx = document.getElementById('oscilloscope').getContext('2d');</script>",
					"state":"{\"waveform\":\"sine\",\"hz\":440}"
				}
			}
		]
	}`)

	note := model.Note{
		ID:          "0195f8b0-dddd-7000-8000-000000000004",
		Title:       "Vector Graphics & Headless HTML PDF Verification",
		ContentJSON: docJSON,
	}

	pdfBytes, err := export.ExportNotePDF(ctx, note, export.ExportOptions{Theme: export.ThemeLight})
	if err != nil {
		t.Fatalf("ExportNotePDF: %v", err)
	}
	verifyValidPDFStructureAndXref(t, pdfBytes)
	pdfStr := string(pdfBytes)

	// Must contain native PDF vector curve/line/rect/paint operators and diagram/widget labels!
	for _, wantToken := range []string{
		" c ", // cubic Bezier curves (Mermaid edges, rounded rects, pie arcs, SVG circle, math radicals/delims)
		" l ", // vector line segments
		" m ", // moveto operators
		" re", // rectangles
		" B Q",
		" S Q",
		" f Q",
		"Ingest Engine",
		"Vector Index",
		"Storage Breakdown",
		"Vectors",
		"NOTE",
		"BLOCK",
		"Inline Vector Chart",
		"Latency Matrix",
		"Local SQLite",
		"0.4ms",
		"[Interactive",
		"Canvas",
		"Widget]",
		`hz=440`,
		`waveform="sine"`,
	} {
		if !strings.Contains(pdfStr, wantToken) {
			t.Errorf("PDF missing expected vector/widget token %q", wantToken)
		}
	}

	// Must NOT dump raw Mermaid or LaTeX source syntax as plain monospaced fallback code blocks!
	for _, forbiddenRaw := range []string{
		"flowchart LR",
		"erDiagram",
		`\frac{`,
	} {
		if strings.Contains(pdfStr, forbiddenRaw) {
			t.Errorf("PDF unexpectedly fell back to raw source code %q instead of vector SVG rendering", forbiddenRaw)
		}
	}

	// 2. Verify ResolveHTMLSnapshot embeds 2x Retina PNG image XObject directly into PDF when provided.
	_, snapPNG := makeSamplePNG(t)
	var gotNoteID, gotBlockID, gotState string
	snapNote := model.Note{
		ID:    "0195f8b0-eeee-7000-8000-000000000005",
		Title: "Retina Snapshot HTML PDF",
		ContentJSON: []byte(`{
			"type":"doc",
			"content":[{
				"type":"htmlBlock",
				"attrs":{"id":"blk_snap9","html":"<div>Live WebView Chart</div>","state":"{\"zoom\":2}"}
			}]
		}`),
	}
	snapPDF, err := export.ExportNotePDF(ctx, snapNote, export.ExportOptions{
		Theme: export.ThemeLight,
		ResolveHTMLSnapshot: func(noteID, blockID, rawHTML, stateJSON string) ([]byte, bool) {
			gotNoteID = noteID
			gotBlockID = blockID
			gotState = stateJSON
			return snapPNG, true
		},
	})
	if err != nil {
		t.Fatalf("ExportNotePDF(snapshot): %v", err)
	}
	verifyValidPDFStructureAndXref(t, snapPDF)
	if gotNoteID != snapNote.ID || gotBlockID != "blk_snap9" || gotState != `{"zoom":2}` {
		t.Fatalf("ResolveHTMLSnapshot args = (%q, %q, %q), want (%q, blk_snap9, {\"zoom\":2})",
			gotNoteID, gotBlockID, gotState, snapNote.ID)
	}
	if !bytes.Contains(snapPDF, []byte("/Subtype /Image")) || !bytes.Contains(snapPDF, []byte("/Im1 Do")) {
		t.Fatalf("expected 2x PNG snapshot embedded as PDF Image XObject")
	}
}
