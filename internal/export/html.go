package export

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	FormatHTML = "html"
	FormatPDF  = "pdf"

	ThemeAuto  = "auto"
	ThemeLight = "light"
	ThemeDark  = "dark"
)

var (
	sha256HexRe        = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	htmlAssetPathRe    = regexp.MustCompile(`assets/([0-9a-fA-F]{64})(?:\.[a-zA-Z0-9]+)?`)
	filenameUnsafeRe   = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]+`)
	filenameSpacesRe   = regexp.MustCompile(`\s+`)
	cssSafeColorRe     = regexp.MustCompile(`^(#[0-9a-fA-F]{3,8}|rgb\([0-9,\s.%]+\)|rgba\([0-9,\s.%]+\)|hsl\([0-9,\s.%deg]+\)|var\(--[a-zA-Z0-9_-]+\)|[a-zA-Z]{3,20})$`)
	headingSlugStripRe = regexp.MustCompile(`[^\p{L}\p{N}\-_]+`)
)

// BlobData holds a loaded content-addressed attachment's raw bytes and MIME type.
type BlobData struct {
	SHA256   string
	MimeType string
	Data     []byte
}

// BlobLoader fetches a local vault blob by its 64-hex SHA-256 hash.
type BlobLoader func(ctx context.Context, sha256 string) (*BlobData, error)

// PropertyItem represents one formatted custom property for note export headers.
type PropertyItem struct {
	Name  string
	Value string
}

// EmbedContent carries resolved transcluded note, heading-section, or block preview content for `moteEmbed`.
type EmbedContent struct {
	NoteID  string
	Title   string
	Heading string
	BlockID string
	Lines   []string
	Excerpt string
}

// Options configures single-note HTML or PDF export.
type Options struct {
	Theme               string // "auto" (default), "light", or "dark"
	Tags                []string
	FolderPath          string
	DatabaseName        string
	Properties          []PropertyItem
	BlobLoader          BlobLoader
	WhiteboardSVGLoader func(ctx context.Context, whiteboardID string) (title string, svg string)
	ResolveEmbed        func(ctx context.Context, target, heading, blockID string) (*EmbedContent, bool)
	ResolveHTMLSnapshot func(noteID, blockID, rawHTML, stateJSON string) (pngBytes []byte, ok bool)
}

// ExportOptions aliases Options for callers referencing ExportOptions.
type ExportOptions = Options

// NormalizeFormat validates and normalizes an export format ("html" or "pdf").
func NormalizeFormat(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", FormatHTML, "htm":
		return FormatHTML, nil
	case FormatPDF:
		return FormatPDF, nil
	default:
		return "", fmt.Errorf("invalid export format %q (expected html or pdf)", raw)
	}
}

// NormalizeTheme validates and normalizes an export theme ("auto", "light", or "dark").
func NormalizeTheme(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ThemeAuto:
		return ThemeAuto, nil
	case ThemeLight:
		return ThemeLight, nil
	case ThemeDark:
		return ThemeDark, nil
	default:
		return "", fmt.Errorf("invalid export theme %q (expected auto, light, or dark)", raw)
	}
}

// SafeExportFilename builds a clean cross-platform filename for an exported note.
func SafeExportFilename(title, fallbackStem, ext string) string {
	s := filenameUnsafeRe.ReplaceAllString(strings.TrimSpace(title), "_")
	s = filenameSpacesRe.ReplaceAllString(s, " ")
	s = strings.TrimRight(strings.TrimSpace(s), ".")
	if s == "" {
		s = strings.TrimSpace(fallbackStem)
		if s == "" {
			s = "note"
		}
	}
	ext = strings.TrimPrefix(strings.TrimSpace(ext), ".")
	if ext == "" {
		return s
	}
	return s + "." + ext
}

// Internal ProseMirror AST representation for HTML & PDF rendering.
type exportPMMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs"`
}

type exportPMNode struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs"`
	Content []exportPMNode `json:"content"`
	Marks   []exportPMMark `json:"marks"`
	Text    string         `json:"text"`
}

func parseExportDoc(note model.Note) exportPMNode {
	raw := bytes.TrimSpace(note.ContentJSON)
	if len(raw) > 0 && string(raw) != "null" {
		if norm, err := tiptap.NormalizeDocJSON(raw); err == nil {
			var doc exportPMNode
			if json.Unmarshal(norm, &doc) == nil && doc.Type == "doc" {
				return doc
			}
		}
	}
	if strings.TrimSpace(note.PlainText) != "" {
		mdBytes := tiptap.MarkdownToDocBytes(note.PlainText)
		var doc exportPMNode
		if json.Unmarshal(mdBytes, &doc) == nil && doc.Type == "doc" {
			return doc
		}
	}
	return exportPMNode{Type: "doc"}
}

// ExportNoteHTML renders note into a standalone, self-contained HTML5 document with
// responsive Light/Dark --mote-* CSS tokens, @media print stylesheet, SVG Mermaid diagrams,
// SVG LaTeX math, base64 data-URI images, and interactive htmlBlock support.
func ExportNoteHTML(ctx context.Context, note model.Note, opts Options) ([]byte, error) {
	themeMode, err := NormalizeTheme(opts.Theme)
	if err != nil {
		return nil, err
	}
	doc := parseExportDoc(note)

	blobCache := make(map[string]*BlobData)
	loadDataURI := func(sha string) (dataURI string, mimeType string, ok bool) {
		sha = strings.ToLower(strings.TrimSpace(sha))
		if !sha256HexRe.MatchString(sha) || opts.BlobLoader == nil {
			return "", "", false
		}
		bd, cached := blobCache[sha]
		if !cached {
			loaded, lErr := opts.BlobLoader(ctx, sha)
			if lErr == nil && loaded != nil && len(loaded.Data) > 0 {
				bd = loaded
			}
			blobCache[sha] = bd
		}
		if bd == nil || len(bd.Data) == 0 {
			return "", "", false
		}
		mt := strings.TrimSpace(bd.MimeType)
		if mt == "" || mt == "application/octet-stream" {
			mt = http.DetectContentType(bd.Data)
		}
		if semi := strings.IndexByte(mt, ';'); semi >= 0 {
			mt = strings.TrimSpace(mt[:semi])
		}
		b64 := base64.StdEncoding.EncodeToString(bd.Data)
		return "data:" + mt + ";base64," + b64, mt, true
	}

	pageTitle := strings.TrimSpace(note.Title)
	if pageTitle == "" {
		pageTitle = "Untitled Note"
	}

	var sb strings.Builder
	sb.Grow(16384)

	sb.WriteString("<!DOCTYPE html>\n")
	fmt.Fprintf(&sb, `<html lang="en" data-theme="%s">`+"\n<head>\n", html.EscapeString(themeMode))
	sb.WriteString(`  <meta charset="utf-8">` + "\n")
	sb.WriteString(`  <meta name="viewport" content="width=device-width, initial-scale=1">` + "\n")
	fmt.Fprintf(&sb, "  <title>%s</title>\n", html.EscapeString(pageTitle))
	sb.WriteString("  <style>\n")
	sb.WriteString(buildExportHTMLCSS(themeMode))
	sb.WriteString("\n  </style>\n")
	sb.WriteString(standaloneMoteBridgeScript)
	sb.WriteString("</head>\n<body>\n")
	sb.WriteString(`  <main class="mote-page">` + "\n")

	// Optional cover image (skip if the very first content block is already the same moteImage).
	firstImgSHA := ""
	if len(doc.Content) > 0 && doc.Content[0].Type == "moteImage" {
		firstImgSHA = strings.ToLower(strings.TrimSpace(attrString(doc.Content[0].Attrs, "sha256")))
	}
	coverSHA := strings.ToLower(strings.TrimSpace(note.CoverBlobHash))
	if sha256HexRe.MatchString(coverSHA) && coverSHA != firstImgSHA {
		if uri, _, ok := loadDataURI(coverSHA); ok {
			fmt.Fprintf(&sb, `    <div class="mote-cover"><img src="%s" alt="Cover"></div>`+"\n", uri)
		}
	}

	// Document header (title, location, updated date, tags, custom properties).
	sb.WriteString(`    <header class="mote-doc-header">` + "\n")
	if strings.TrimSpace(note.Title) != "" {
		fmt.Fprintf(&sb, `      <h1 class="mote-doc-title">%s</h1>`+"\n", html.EscapeString(strings.TrimSpace(note.Title)))
	}
	var metaItems []string
	if strings.TrimSpace(opts.DatabaseName) != "" {
		metaItems = append(metaItems, html.EscapeString(strings.TrimSpace(opts.DatabaseName)))
	} else if strings.TrimSpace(opts.FolderPath) != "" {
		metaItems = append(metaItems, html.EscapeString(strings.TrimSpace(opts.FolderPath)))
	}
	if note.UpdatedAt > 0 {
		ts := time.UnixMilli(note.UpdatedAt).UTC().Format("2006-01-02 15:04 UTC")
		metaItems = append(metaItems, `<time datetime="`+time.UnixMilli(note.UpdatedAt).UTC().Format(time.RFC3339)+`">`+ts+`</time>`)
	}
	if len(metaItems) > 0 || len(opts.Tags) > 0 {
		sb.WriteString(`      <div class="mote-meta-bar">`)
		if len(metaItems) > 0 {
			sb.WriteString(`<span class="mote-meta-info">` + strings.Join(metaItems, " · ") + `</span>`)
		}
		if len(opts.Tags) > 0 {
			sb.WriteString(`<span class="mote-tags">`)
			for _, tg := range opts.Tags {
				tg = strings.TrimSpace(tg)
				if tg != "" {
					fmt.Fprintf(&sb, `<span class="mote-tag">#%s</span>`, html.EscapeString(tg))
				}
			}
			sb.WriteString(`</span>`)
		}
		sb.WriteString("</div>\n")
	}
	if len(opts.Properties) > 0 {
		sb.WriteString(`      <dl class="mote-props">` + "\n")
		for _, p := range opts.Properties {
			if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.Value) == "" {
				continue
			}
			fmt.Fprintf(&sb, `        <div class="mote-prop-row"><dt>%s</dt><dd>%s</dd></div>`+"\n",
				html.EscapeString(p.Name), html.EscapeString(p.Value))
		}
		sb.WriteString("      </dl>\n")
	}
	sb.WriteString("    </header>\n")

	sb.WriteString(`    <article class="mote-content">` + "\n")
	rctx := &htmlRenderCtx{
		ctx:          ctx,
		themeMode:    themeMode,
		loadDataURI:  loadDataURI,
		wbLoader:     opts.WhiteboardSVGLoader,
		resolveEmbed: opts.ResolveEmbed,
		usedSlugs:    make(map[string]int),
	}
	rctx.renderBlocks(&sb, doc.Content)
	sb.WriteString("    </article>\n")
	sb.WriteString("  </main>\n</body>\n</html>\n")

	return []byte(sb.String()), nil
}

const standaloneMoteBridgeScript = `  <script>
  (function() {
    var blockStates = {};
    var activeBlock = "default";
    function cloneVal(v) {
      if (v === undefined) return {};
      try { return JSON.parse(JSON.stringify(v)); } catch (_) { return {}; }
    }
    function isPlainObj(v) {
      return !!v && typeof v === "object" && !Array.isArray(v);
    }
    function currentBlockKey() {
      try {
        if (typeof document !== "undefined" && document.currentScript && document.currentScript.closest) {
          var cs = document.currentScript.closest("[data-mote-block]");
          if (cs) return cs.getAttribute("data-mote-block") || activeBlock;
        }
      } catch (_) {}
      return activeBlock;
    }
    function trackBlockEvent(ev) {
      try {
        var t = ev && ev.target;
        if (t && t.closest) {
          var el = t.closest("[data-mote-block]");
          if (el) activeBlock = el.getAttribute("data-mote-block") || activeBlock;
        }
      } catch (_) {}
    }
    if (typeof document !== "undefined" && document.addEventListener) {
      ["pointerdown", "mousedown", "click", "input", "change", "keydown", "focusin"].forEach(function(evt) {
        document.addEventListener(evt, trackBlockEvent, true);
      });
    }
    window.__moteInitBlockState = function(id, init) {
      var key = String(id || "default");
      blockStates[key] = cloneVal(init);
      activeBlock = key;
    };
    if (window.mote) return;
    window.mote = {
      getState: function() {
        var key = currentBlockKey();
        if (!(key in blockStates)) blockStates[key] = {};
        return cloneVal(blockStates[key]);
      },
      setState: function(patch, opts) {
        var key = currentBlockKey();
        var cur = (key in blockStates) ? blockStates[key] : {};
        var replace = !!(opts && opts.replace);
        var next;
        if (replace || !isPlainObj(cur) || !isPlainObj(patch)) {
          next = (patch === undefined) ? {} : cloneVal(patch);
        } else {
          next = Object.assign(cloneVal(cur), cloneVal(patch));
        }
        blockStates[key] = next;
        return cloneVal(next);
      },
      navigate: function(target) {
        if (typeof target === "string" && target.trim()) window.location.href = target.trim();
      },
      queryCollection: function() { return Promise.resolve([]); },
      onDataChange: function() { return function() {}; },
      onThemeChange: function() { return function() {}; }
    };
  })();
  </script>
`

type htmlRenderCtx struct {
	ctx          context.Context
	themeMode    string
	loadDataURI  func(sha string) (string, string, bool)
	wbLoader     func(ctx context.Context, wbID string) (string, string)
	resolveEmbed func(ctx context.Context, target, heading, blockID string) (*EmbedContent, bool)
	usedSlugs    map[string]int
	htmlBlockSeq int
}

func (r *htmlRenderCtx) uniqueSlug(text string) string {
	base := strings.ToLower(strings.TrimSpace(text))
	base = filenameSpacesRe.ReplaceAllString(base, "-")
	base = headingSlugStripRe.ReplaceAllString(base, "")
	base = strings.Trim(base, "-")
	if base == "" {
		base = "section"
	}
	r.usedSlugs[base]++
	if r.usedSlugs[base] == 1 {
		return base
	}
	return fmt.Sprintf("%s-%d", base, r.usedSlugs[base])
}

func (r *htmlRenderCtx) renderBlocks(sb *strings.Builder, nodes []exportPMNode) {
	for _, n := range nodes {
		r.renderBlock(sb, n)
	}
}

func (r *htmlRenderCtx) renderBlock(sb *strings.Builder, n exportPMNode) {
	switch n.Type {
	case "paragraph":
		sb.WriteString("<p>")
		r.renderInlines(sb, n.Content)
		sb.WriteString("</p>\n")

	case "heading":
		lvl := clampIntVal(attrInt(n.Attrs, "level", 1), 1, 6)
		slug := r.uniqueSlug(plainTextOfNode(n))
		fmt.Fprintf(sb, `<h%d id="%s">`, lvl, html.EscapeString(slug))
		r.renderInlines(sb, n.Content)
		fmt.Fprintf(sb, "</h%d>\n", lvl)

	case "bulletList":
		sb.WriteString("<ul>\n")
		for _, item := range n.Content {
			sb.WriteString("  <li>")
			r.renderBlocks(sb, item.Content)
			sb.WriteString("</li>\n")
		}
		sb.WriteString("</ul>\n")

	case "orderedList":
		start := attrInt(n.Attrs, "start", 1)
		if start > 1 {
			fmt.Fprintf(sb, `<ol start="%d">`+"\n", start)
		} else {
			sb.WriteString("<ol>\n")
		}
		for _, item := range n.Content {
			sb.WriteString("  <li>")
			r.renderBlocks(sb, item.Content)
			sb.WriteString("</li>\n")
		}
		sb.WriteString("</ol>\n")

	case "taskList":
		sb.WriteString(`<ul class="mote-task-list">` + "\n")
		for _, item := range n.Content {
			checked := attrBool(item.Attrs, "checked", false)
			chkAttr := ""
			cls := "mote-task-item"
			if checked {
				chkAttr = " checked"
				cls += " is-checked"
			}
			fmt.Fprintf(sb, `  <li class="%s"><input type="checkbox" disabled%s><div class="mote-task-body">`, cls, chkAttr)
			r.renderBlocks(sb, item.Content)
			sb.WriteString("</div></li>\n")
		}
		sb.WriteString("</ul>\n")

	case "blockquote":
		sb.WriteString("<blockquote>\n")
		r.renderBlocks(sb, n.Content)
		sb.WriteString("</blockquote>\n")

	case "callout":
		variant := strings.ToLower(strings.TrimSpace(attrString(n.Attrs, "variant")))
		if variant == "" {
			variant = "info"
		}
		emoji := strings.TrimSpace(attrString(n.Attrs, "emoji"))
		if emoji == "" {
			switch variant {
			case "tip":
				emoji = "💡"
			case "warn", "warning":
				emoji = "⚠️"
			case "note":
				emoji = "📝"
			default:
				emoji = "ℹ️"
			}
		}
		hue := strings.ToLower(strings.TrimSpace(attrString(n.Attrs, "hue")))
		hueAttr := ""
		if hue != "" {
			hueAttr = ` data-hue="` + html.EscapeString(hue) + `"`
		}
		fmt.Fprintf(sb, `<aside class="mote-callout mote-callout-%s"%s><span class="mote-callout-icon" aria-hidden="true">%s</span><div class="mote-callout-body">`+"\n",
			html.EscapeString(variant), hueAttr, html.EscapeString(emoji))
		r.renderBlocks(sb, n.Content)
		sb.WriteString("</div></aside>\n")

	case "toggleHeading", "toggleBlock":
		open := attrBool(n.Attrs, "open", true)
		openAttr := ""
		if open {
			openAttr = " open"
		}
		cls := "mote-toggle"
		if n.Type == "toggleHeading" {
			lvl := clampIntVal(attrInt(n.Attrs, "level", 2), 1, 4)
			cls += fmt.Sprintf(" mote-toggle-h%d", lvl)
		}
		fmt.Fprintf(sb, `<details class="%s"%s>`+"\n", cls, openAttr)
		var summaryNodes []exportPMNode
		var bodyNodes []exportPMNode
		for _, ch := range n.Content {
			switch ch.Type {
			case "toggleHeadingSummary", "toggleBlockSummary":
				summaryNodes = ch.Content
			case "toggleHeadingContent", "toggleBlockContent":
				bodyNodes = append(bodyNodes, ch.Content...)
			default:
				bodyNodes = append(bodyNodes, ch)
			}
		}
		sb.WriteString("  <summary>")
		r.renderInlines(sb, summaryNodes)
		sb.WriteString("</summary>\n  <div class=\"mote-toggle-body\">\n")
		r.renderBlocks(sb, bodyNodes)
		sb.WriteString("  </div>\n</details>\n")

	case "columnList":
		if len(n.Content) == 0 {
			return
		}
		cols := make([]string, 0, len(n.Content))
		for _, col := range n.Content {
			w := attrFloat(col.Attrs, "width", 0)
			if w <= 0 {
				w = attrFloat(col.Attrs, "ratio", 1.0)
			}
			if w <= 0 {
				w = 1.0
			}
			cols = append(cols, fmt.Sprintf("minmax(0, %.4ffr)", w))
		}
		fmt.Fprintf(sb, `<div class="mote-columns" style="--mote-col-template: %s;">`+"\n", strings.Join(cols, " "))
		for _, col := range n.Content {
			sb.WriteString(`  <div class="mote-column">` + "\n")
			r.renderBlocks(sb, col.Content)
			sb.WriteString("  </div>\n")
		}
		sb.WriteString("</div>\n")

	case "column":
		r.renderBlocks(sb, n.Content)

	case "table":
		if len(n.Content) == 0 {
			return
		}
		sb.WriteString(`<div class="mote-table-wrap"><table>` + "\n")
		for rIdx, row := range n.Content {
			isHeaderRow := rIdx == 0 && len(row.Content) > 0 && row.Content[0].Type == "tableHeader"
			if rIdx == 0 && isHeaderRow {
				sb.WriteString("<thead>")
			} else if (rIdx == 0 && !isHeaderRow) || (rIdx == 1 && len(n.Content[0].Content) > 0 && n.Content[0].Content[0].Type == "tableHeader") {
				sb.WriteString("<tbody>")
			}
			sb.WriteString("<tr>")
			for _, cell := range row.Content {
				tag := "td"
				if cell.Type == "tableHeader" {
					tag = "th"
				}
				var spanAttrs strings.Builder
				if cs := attrInt(cell.Attrs, "colspan", 1); cs > 1 {
					fmt.Fprintf(&spanAttrs, ` colspan="%d"`, cs)
				}
				if rs := attrInt(cell.Attrs, "rowspan", 1); rs > 1 {
					fmt.Fprintf(&spanAttrs, ` rowspan="%d"`, rs)
				}
				fmt.Fprintf(sb, "<%s%s>", tag, spanAttrs.String())
				if len(cell.Content) == 1 && cell.Content[0].Type == "paragraph" {
					r.renderInlines(sb, cell.Content[0].Content)
				} else {
					r.renderBlocks(sb, cell.Content)
				}
				fmt.Fprintf(sb, "</%s>", tag)
			}
			sb.WriteString("</tr>\n")
			if rIdx == 0 && isHeaderRow {
				sb.WriteString("</thead>")
			}
		}
		if !(len(n.Content) == 1 && len(n.Content[0].Content) > 0 && n.Content[0].Content[0].Type == "tableHeader") {
			sb.WriteString("</tbody>")
		}
		sb.WriteString("</table></div>\n")

	case "codeBlock":
		lang := tiptap.NormalizeCodeLanguage(attrString(n.Attrs, "language"))
		code := plainTextOfNode(n)
		if lang == "mermaid" {
			if r.renderMermaidDiagram(sb, code) {
				return
			}
		}
		if lang == "svg" {
			if cleanSVG, ok := SanitizeSVGForExport(code); ok {
				fmt.Fprintf(sb, `<figure class="mote-mermaid mote-svg-diagram">%s</figure>`+"\n", cleanSVG)
				return
			}
		}
		sb.WriteString(`<div class="mote-code-block">`)
		if lang != "" && lang != "plaintext" {
			fmt.Fprintf(sb, `<div class="mote-code-header">%s</div>`, html.EscapeString(lang))
		}
		fmt.Fprintf(sb, `<pre><code class="language-%s">%s</code></pre></div>`+"\n",
			html.EscapeString(lang), html.EscapeString(code))

	case "blockMath":
		latex := strings.TrimSpace(attrString(n.Attrs, "latex"))
		if latex == "" {
			return
		}
		r.renderMathDiagram(sb, latex, true)

	case "horizontalRule":
		sb.WriteString("<hr>\n")

	case "moteImage":
		sha := strings.ToLower(strings.TrimSpace(attrString(n.Attrs, "sha256")))
		caption := strings.TrimSpace(attrString(n.Attrs, "caption"))
		if uri, _, ok := r.loadDataURI(sha); ok {
			sb.WriteString(`<figure class="mote-image">`)
			var dimAttrs strings.Builder
			if w := attrInt(n.Attrs, "width", 0); w > 0 {
				fmt.Fprintf(&dimAttrs, ` width="%d"`, w)
			}
			fmt.Fprintf(sb, `<img src="%s" alt="%s"%s>`, uri, html.EscapeString(caption), dimAttrs.String())
			if caption != "" {
				fmt.Fprintf(sb, `<figcaption>%s</figcaption>`, html.EscapeString(caption))
			}
			sb.WriteString("</figure>\n")
		} else if sha != "" {
			label := caption
			if label == "" {
				label = "Image " + sha[:min(12, len(sha))]
			}
			fmt.Fprintf(sb, `<figure class="mote-image mote-image-missing"><div class="mote-missing-box">%s</div></figure>`+"\n",
				html.EscapeString(label))
		}

	case "moteAttachment":
		sha := strings.ToLower(strings.TrimSpace(attrString(n.Attrs, "sha256")))
		filename := strings.TrimSpace(attrString(n.Attrs, "filename"))
		if filename == "" {
			filename = "Attachment"
		}
		if uri, _, ok := r.loadDataURI(sha); ok && len(uri) <= 1024*1024 {
			fmt.Fprintf(sb, `<div class="mote-attachment"><a href="%s" download="%s">%s</a></div>`+"\n",
				uri, html.EscapeString(filename), html.EscapeString(filename))
		} else {
			fmt.Fprintf(sb, `<div class="mote-attachment"><span>%s</span></div>`+"\n", html.EscapeString(filename))
		}

	case "moteWhiteboard":
		wbID := strings.TrimSpace(attrString(n.Attrs, "whiteboardId"))
		title := strings.TrimSpace(attrString(n.Attrs, "title"))
		if r.wbLoader != nil && wbID != "" {
			wbTitle, svg := r.wbLoader(r.ctx, wbID)
			if title == "" {
				title = wbTitle
			}
			if strings.TrimSpace(svg) != "" {
				fmt.Fprintf(sb, `<figure class="mote-whiteboard">%s`, svg)
				if title != "" {
					fmt.Fprintf(sb, `<figcaption>%s</figcaption>`, html.EscapeString(title))
				}
				sb.WriteString("</figure>\n")
				return
			}
		}
		if title == "" {
			title = "Canvas"
		}
		dl := model.FormatDeepLink(model.DeepLinkTarget{Kind: model.DeepLinkBoard, Ref: wbID})
		if dl != "" {
			fmt.Fprintf(sb, `<div class="mote-embed-card"><a href="%s">Canvas: %s</a></div>`+"\n",
				html.EscapeString(dl), html.EscapeString(title))
		} else {
			fmt.Fprintf(sb, `<div class="mote-embed-card">Canvas: %s</div>`+"\n", html.EscapeString(title))
		}

	case "moteCollection":
		dbID := strings.TrimSpace(attrString(n.Attrs, "databaseId"))
		title := strings.TrimSpace(attrString(n.Attrs, "title"))
		if title == "" {
			title = "Collection"
		}
		dl := model.FormatDeepLink(model.DeepLinkTarget{Kind: model.DeepLinkCollection, Ref: dbID})
		if dl != "" {
			fmt.Fprintf(sb, `<div class="mote-embed-card"><a href="%s">Collection: %s</a></div>`+"\n",
				html.EscapeString(dl), html.EscapeString(title))
		} else {
			fmt.Fprintf(sb, `<div class="mote-embed-card">Collection: %s</div>`+"\n", html.EscapeString(title))
		}

	case "moteEmbed":
		resolved := resolveMoteEmbedNode(r.ctx, r.resolveEmbed, n)
		if resolved.title == "" && resolved.frag == "" {
			return
		}
		cls := "mote-embed"
		if !resolved.found {
			cls += " mote-embed-missing"
		}
		fmt.Fprintf(sb, `<blockquote class="%s">`+"\n", cls)
		sb.WriteString(`  <div class="mote-embed-header">`)
		if resolved.deepLink != "" {
			fmt.Fprintf(sb, `<a class="mote-embed-title" href="%s">%s</a>`,
				html.EscapeString(resolved.deepLink), html.EscapeString(resolved.title))
		} else {
			fmt.Fprintf(sb, `<span class="mote-embed-title">%s</span>`, html.EscapeString(resolved.title))
		}
		if resolved.frag != "" {
			fmt.Fprintf(sb, ` <span class="mote-embed-heading">%s</span>`, html.EscapeString(resolved.frag))
		}
		sb.WriteString("</div>\n")
		sb.WriteString(`  <div class="mote-embed-body">` + "\n")
		if len(resolved.lines) > 0 {
			for _, ln := range resolved.lines {
				fmt.Fprintf(sb, "    <p>%s</p>\n", html.EscapeString(ln))
			}
		} else if !resolved.found && r.resolveEmbed != nil {
			sb.WriteString("    <p class=\"mote-embed-empty\">Referenced note or section unavailable.</p>\n")
		}
		sb.WriteString("  </div>\n</blockquote>\n")

	case "htmlBlock":
		rawAttrHTML := attrString(n.Attrs, "html")
		rawHTML := tiptap.StripMoteHTMLDelimiters(rawAttrHTML)
		if strings.TrimSpace(rawHTML) == "" {
			rawAttrHTML = plainTextOfNode(n)
			rawHTML = tiptap.StripMoteHTMLDelimiters(rawAttrHTML)
		}
		if strings.TrimSpace(rawHTML) == "" {
			return
		}
		rewritten := htmlAssetPathRe.ReplaceAllStringFunc(rawHTML, func(match string) string {
			sub := htmlAssetPathRe.FindStringSubmatch(match)
			if len(sub) >= 2 {
				if uri, _, ok := r.loadDataURI(sub[1]); ok {
					return uri
				}
			}
			return match
		})
		stateJSON := normalizeHTMLBlockStateJSON(n.Attrs, rawAttrHTML)
		blockKey := fmt.Sprintf("hb-%d", r.htmlBlockSeq)
		r.htmlBlockSeq++
		fmt.Fprintf(sb, `<div class="mote-html-block" data-mote-block="%s">`+"\n", blockKey)
		fmt.Fprintf(sb, `<script>window.__moteInitBlockState&&window.__moteInitBlockState(%q,%s);</script>`+"\n",
			blockKey, escapeJSONForInlineScript(stateJSON))
		sb.WriteString(rewritten)
		sb.WriteString("\n</div>\n")

	default:
		if len(n.Content) > 0 {
			r.renderBlocks(sb, n.Content)
		}
	}
}

func (r *htmlRenderCtx) renderMermaidDiagram(sb *strings.Builder, source string) bool {
	switch r.themeMode {
	case ThemeLight:
		svg, ok := renderMermaidSVG(source, 760, false)
		if !ok {
			return false
		}
		fmt.Fprintf(sb, `<figure class="mote-mermaid">%s</figure>`+"\n", svg)
		return true
	case ThemeDark:
		svg, ok := renderMermaidSVG(source, 760, true)
		if !ok {
			return false
		}
		fmt.Fprintf(sb, `<figure class="mote-mermaid">%s</figure>`+"\n", svg)
		return true
	default:
		svgLight, okL := renderMermaidSVG(source, 760, false)
		svgDark, okD := renderMermaidSVG(source, 760, true)
		if !okL && !okD {
			return false
		}
		sb.WriteString(`<figure class="mote-mermaid">`)
		if okL {
			fmt.Fprintf(sb, `<div class="mote-theme-light-only">%s</div>`, svgLight)
		}
		if okD {
			fmt.Fprintf(sb, `<div class="mote-theme-dark-only">%s</div>`, svgDark)
		}
		sb.WriteString("</figure>\n")
		return true
	}
}

func (r *htmlRenderCtx) renderMathDiagram(sb *strings.Builder, latex string, display bool) {
	wrapTag := "span"
	wrapCls := "mote-math-inline"
	if display {
		wrapTag = "div"
		wrapCls = "mote-math-block"
	}

	switch r.themeMode {
	case ThemeLight:
		if svg, ok := renderMathSVG(latex, display, false); ok {
			fmt.Fprintf(sb, `<%s class="%s">%s</%s>`, wrapTag, wrapCls, svg, wrapTag)
			if display {
				sb.WriteByte('\n')
			}
			return
		}
	case ThemeDark:
		if svg, ok := renderMathSVG(latex, display, true); ok {
			fmt.Fprintf(sb, `<%s class="%s">%s</%s>`, wrapTag, wrapCls, svg, wrapTag)
			if display {
				sb.WriteByte('\n')
			}
			return
		}
	default:
		svgL, okL := renderMathSVG(latex, display, false)
		svgD, okD := renderMathSVG(latex, display, true)
		if okL || okD {
			fmt.Fprintf(sb, `<%s class="%s">`, wrapTag, wrapCls)
			if okL {
				fmt.Fprintf(sb, `<span class="mote-theme-light-only">%s</span>`, svgL)
			}
			if okD {
				fmt.Fprintf(sb, `<span class="mote-theme-dark-only">%s</span>`, svgD)
			}
			fmt.Fprintf(sb, `</%s>`, wrapTag)
			if display {
				sb.WriteByte('\n')
			}
			return
		}
	}

	if display {
		fmt.Fprintf(sb, `<div class="mote-math-block mote-math-fallback"><code>$$%s$$</code></div>`+"\n", html.EscapeString(latex))
	} else {
		fmt.Fprintf(sb, `<code class="mote-math-inline mote-math-fallback">$%s$</code>`, html.EscapeString(latex))
	}
}

func (r *htmlRenderCtx) renderInlines(sb *strings.Builder, nodes []exportPMNode) {
	for _, n := range nodes {
		switch n.Type {
		case "text":
			sb.WriteString(renderMarkedHTMLText(n.Text, n.Marks))
		case "hardBreak":
			sb.WriteString("<br>")
		case "inlineMath":
			latex := strings.TrimSpace(attrString(n.Attrs, "latex"))
			if latex != "" {
				r.renderMathDiagram(sb, latex, false)
			}
		case "noteLink":
			label := strings.TrimSpace(attrString(n.Attrs, "label"))
			rawTarget := strings.TrimSpace(attrString(n.Attrs, "rawTarget"))
			if label == "" {
				label = rawTarget
			}
			targetID := strings.TrimSpace(attrString(n.Attrs, "targetId"))
			if targetID == "" {
				targetID = strings.TrimSpace(attrString(n.Attrs, "id"))
			}
			heading := strings.TrimSpace(attrString(n.Attrs, "heading"))
			ref := targetID
			if ref == "" {
				ref = rawTarget
			}
			if ref == "" {
				ref = label
			}
			href := model.FormatDeepLink(model.DeepLinkTarget{
				Kind:    model.DeepLinkNote,
				Ref:     ref,
				Heading: heading,
			})
			display := label
			if display == "" {
				display = ref
			}
			if heading != "" && !strings.Contains(display, "#") {
				display += "#" + heading
			}
			if href != "" {
				fmt.Fprintf(sb, `<a class="mote-wikilink" href="%s">[[%s]]</a>`,
					html.EscapeString(href), html.EscapeString(display))
			} else {
				fmt.Fprintf(sb, `<span class="mote-wikilink">[[%s]]</span>`, html.EscapeString(display))
			}
		default:
			if len(n.Content) > 0 {
				r.renderInlines(sb, n.Content)
			}
		}
	}
}

func renderMarkedHTMLText(raw string, marks []exportPMMark) string {
	out := html.EscapeString(raw)
	if len(marks) == 0 {
		return out
	}
	for _, m := range marks {
		switch m.Type {
		case "code":
			out = "<code>" + out + "</code>"
		case "bold":
			out = "<strong>" + out + "</strong>"
		case "italic":
			out = "<em>" + out + "</em>"
		case "strike":
			out = "<s>" + out + "</s>"
		case "underline":
			out = "<u>" + out + "</u>"
		case "textStyle":
			if col := sanitizeCSSColor(attrString(m.Attrs, "color")); col != "" {
				out = `<span style="color:` + html.EscapeString(col) + `;">` + out + `</span>`
			}
		case "highlight":
			if col := sanitizeCSSColor(attrString(m.Attrs, "color")); col != "" {
				out = `<mark style="background-color:` + html.EscapeString(col) + `;">` + out + `</mark>`
			} else {
				out = "<mark>" + out + "</mark>"
			}
		case "link":
			href := sanitizeExportHref(attrString(m.Attrs, "href"))
			if href != "" {
				out = `<a href="` + html.EscapeString(href) + `" rel="noopener noreferrer">` + out + `</a>`
			}
		}
	}
	return out
}

func sanitizeCSSColor(raw string) string {
	c := strings.TrimSpace(raw)
	if c == "" {
		return ""
	}
	if cssSafeColorRe.MatchString(c) {
		return c
	}
	return ""
}

func sanitizeExportHref(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if strings.HasPrefix(h, "#") || strings.HasPrefix(h, "/") {
		return h
	}
	u, err := url.Parse(h)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto", "mote":
		return h
	default:
		return ""
	}
}

func plainTextOfNode(n exportPMNode) string {
	var b strings.Builder
	var walk func(exportPMNode)
	walk = func(cur exportPMNode) {
		switch cur.Type {
		case "text":
			b.WriteString(cur.Text)
		case "hardBreak":
			b.WriteByte('\n')
		case "noteLink":
			lbl := attrString(cur.Attrs, "label")
			if lbl == "" {
				lbl = attrString(cur.Attrs, "rawTarget")
			}
			b.WriteString(lbl)
		case "inlineMath", "blockMath":
			b.WriteString(attrString(cur.Attrs, "latex"))
		default:
			for _, ch := range cur.Content {
				walk(ch)
			}
		}
	}
	walk(n)
	return b.String()
}

func attrString(attrs map[string]any, key string) string {
	if attrs == nil {
		return ""
	}
	v, ok := attrs[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func attrInt(attrs map[string]any, key string, def int) int {
	if attrs == nil {
		return def
	}
	v, ok := attrs[key]
	if !ok || v == nil {
		return def
	}
	switch val := v.(type) {
	case float64:
		return int(val)
	case int:
		return val
	case int64:
		return int(val)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			return n
		}
	}
	return def
}

func attrFloat(attrs map[string]any, key string, def float64) float64 {
	if attrs == nil {
		return def
	}
	v, ok := attrs[key]
	if !ok || v == nil {
		return def
	}
	switch val := v.(type) {
	case float64:
		return val
	case int:
		return float64(val)
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err == nil {
			return f
		}
	}
	return def
}

func attrBool(attrs map[string]any, key string, def bool) bool {
	if attrs == nil {
		return def
	}
	v, ok := attrs[key]
	if !ok || v == nil {
		return def
	}
	switch val := v.(type) {
	case bool:
		return val
	case string:
		switch strings.ToLower(strings.TrimSpace(val)) {
		case "true", "1":
			return true
		case "false", "0":
			return false
		}
	case float64:
		return val != 0
	}
	return def
}

func clampIntVal(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type resolvedMoteEmbed struct {
	noteID   string
	title    string
	frag     string // e.g. "#Heading" or "#^blk_123"
	deepLink string
	lines    []string
	found    bool
}

func resolveMoteEmbedNode(
	ctx context.Context,
	resolver func(ctx context.Context, target, heading, blockID string) (*EmbedContent, bool),
	n exportPMNode,
) resolvedMoteEmbed {
	rawTarget := attrString(n.Attrs, "target")
	if strings.TrimSpace(rawTarget) == "" {
		rawTarget = attrString(n.Attrs, "noteId")
	}
	if strings.TrimSpace(rawTarget) == "" {
		rawTarget = attrString(n.Attrs, "rawTarget")
	}
	target, heading, blockID := normalizeEmbedQuery(
		rawTarget,
		attrString(n.Attrs, "heading"),
		attrString(n.Attrs, "blockId"),
	)
	if target == "" && heading == "" && blockID == "" {
		return resolvedMoteEmbed{}
	}

	var (
		ec *EmbedContent
		ok bool
	)
	if resolver != nil && target != "" {
		ec, ok = resolver(ctx, target, heading, blockID)
		if !ok && blockID == "" && isBlockIDToken(heading) {
			ec, ok = resolver(ctx, target, "", heading)
		}
	}

	title := target
	dispHeading := heading
	dispBlockID := blockID
	noteRef := target
	var lines []string

	if ec != nil {
		if t := strings.TrimSpace(ec.Title); t != "" {
			title = t
		}
		if id := strings.TrimSpace(ec.NoteID); id != "" {
			noteRef = id
		}
		if b := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(ec.BlockID, "#"), "^")); b != "" {
			dispBlockID = b
			if strings.EqualFold(dispHeading, b) {
				dispHeading = ""
			}
		}
		if h := strings.TrimSpace(strings.TrimPrefix(ec.Heading, "#")); h != "" {
			dispHeading = h
		}
		for _, ln := range ec.Lines {
			if t := strings.TrimSpace(ln); t != "" {
				lines = append(lines, t)
			}
		}
		if len(lines) == 0 && strings.TrimSpace(ec.Excerpt) != "" {
			for _, ln := range strings.Split(ec.Excerpt, "\n") {
				if t := strings.TrimSpace(ln); t != "" {
					lines = append(lines, t)
				}
			}
		}
	}
	if title == "" {
		title = "Embedded Note"
	}

	frag := ""
	if dispBlockID != "" {
		frag = "#^" + dispBlockID
	} else if dispHeading != "" {
		frag = "#" + dispHeading
	}

	dl := ""
	if noteRef != "" {
		dl = model.FormatDeepLink(model.DeepLinkTarget{
			Kind:    model.DeepLinkNote,
			Ref:     noteRef,
			Heading: dispHeading,
			Block:   dispBlockID,
		})
	}

	return resolvedMoteEmbed{
		noteID:   noteRef,
		title:    title,
		frag:     frag,
		deepLink: dl,
		lines:    lines,
		found:    ok && ec != nil,
	}
}

func normalizeHTMLBlockStateJSON(attrs map[string]any, rawAttrHTML string) string {
	var candidate string
	if attrs != nil {
		if rawVal, exists := attrs["state"]; exists && rawVal != nil {
			switch typed := rawVal.(type) {
			case string:
				candidate = strings.TrimSpace(typed)
			default:
				if marshaled, err := json.Marshal(typed); err == nil {
					candidate = string(marshaled)
				}
			}
		}
	}
	if candidate == "" && strings.Contains(rawAttrHTML, "<!--") {
		for _, ln := range strings.Split(strings.ReplaceAll(rawAttrHTML, "\r\n", "\n"), "\n") {
			trimmed := strings.TrimSpace(ln)
			if trimmed == "" {
				continue
			}
			if parsed, ok := tiptap.ParseMoteHTMLOpenComment(trimmed); ok && parsed != "" {
				candidate = parsed
			}
			break
		}
	}
	if candidate == "" || !json.Valid([]byte(candidate)) {
		return "{}"
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(candidate)); err != nil {
		return "{}"
	}
	if compact.Len() == 0 {
		return "{}"
	}
	return compact.String()
}

var inlineScriptJSONEscaper = strings.NewReplacer(
	"<", `\u003c`,
	">", `\u003e`,
	"&", `\u0026`,
	"\u2028", `\u2028`,
	"\u2029", `\u2029`,
)

func escapeJSONForInlineScript(canonJSON string) string {
	if strings.TrimSpace(canonJSON) == "" {
		return "{}"
	}
	return inlineScriptJSONEscaper.Replace(canonJSON)
}

func buildExportHTMLCSS(themeMode string) string {
	const lightVars = `
  --mote-bg: #ffffff;
  --mote-page-bg: #f5f7fb;
  --mote-fg: #191c24;
  --mote-muted: #646e82;
  --mote-card: #f4f6fa;
  --mote-border: #dfe4ee;
  --mote-accent: #3a85f7;
  --mote-link: #2563eb;
  --mote-mark-bg: rgba(250, 204, 21, 0.36);`

	const darkVars = `
  --mote-bg: #151a26;
  --mote-page-bg: #0f131d;
  --mote-fg: #e6ebf5;
  --mote-muted: #8f9bb3;
  --mote-card: #1d2434;
  --mote-border: #2a3347;
  --mote-accent: #5b9cf9;
  --mote-link: #70a9ff;
  --mote-mark-bg: rgba(250, 204, 21, 0.25);`

	var themeBlock strings.Builder
	themeBlock.WriteString(`:root {
  --mote-font-sans: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif;
  --mote-font-mono: "SF Mono", ui-monospace, Menlo, Consolas, monospace;`)

	switch themeMode {
	case ThemeDark:
		themeBlock.WriteString("\n  color-scheme: dark;" + darkVars + "\n}\n")
		themeBlock.WriteString(".mote-theme-light-only { display: none !important; }\n")
	case ThemeLight:
		themeBlock.WriteString("\n  color-scheme: light;" + lightVars + "\n}\n")
		themeBlock.WriteString(".mote-theme-dark-only { display: none !important; }\n")
	default:
		themeBlock.WriteString("\n  color-scheme: light dark;" + lightVars + "\n}\n")
		themeBlock.WriteString(".mote-theme-dark-only { display: none; }\n")
		themeBlock.WriteString("@media (prefers-color-scheme: dark) {\n  :root {" + darkVars + "\n  }\n")
		themeBlock.WriteString("  .mote-theme-light-only { display: none !important; }\n")
		themeBlock.WriteString("  .mote-theme-dark-only { display: block !important; }\n")
		themeBlock.WriteString("  span.mote-theme-dark-only { display: inline !important; }\n}\n")
	}

	return themeBlock.String() + `
*, *::before, *::after { box-sizing: border-box; }
html { background: var(--mote-page-bg); color: var(--mote-fg); }
body {
  margin: 0;
  padding: 32px 18px 64px;
  font-family: var(--mote-font-sans);
  font-size: 15.5px;
  line-height: 1.68;
  color: var(--mote-fg);
  -webkit-font-smoothing: antialiased;
}
.mote-page {
  max-width: 780px;
  margin: 0 auto;
  background: var(--mote-bg);
  border: 1px solid var(--mote-border);
  border-radius: 16px;
  padding: 40px 48px 52px;
  box-shadow: 0 8px 30px rgba(0, 0, 0, 0.04);
}
@media (max-width: 640px) {
  body { padding: 0; }
  .mote-page { border-radius: 0; border: none; padding: 24px 18px 40px; }
}
.mote-cover { margin: -40px -48px 28px; overflow: hidden; border-radius: 15px 15px 0 0; max-height: 260px; }
.mote-cover img { width: 100%; height: 240px; object-fit: cover; display: block; }
.mote-doc-header { margin-bottom: 28px; padding-bottom: 18px; border-bottom: 1px solid var(--mote-border); }
.mote-doc-title { margin: 0 0 10px; font-size: 2rem; line-height: 1.24; letter-spacing: -0.02em; }
.mote-meta-bar { display: flex; flex-wrap: wrap; gap: 10px 14px; align-items: center; color: var(--mote-muted); font-size: 0.86rem; }
.mote-tags { display: inline-flex; flex-wrap: wrap; gap: 6px; }
.mote-tag { background: var(--mote-card); border: 1px solid var(--mote-border); border-radius: 999px; padding: 1px 9px; font-size: 0.8rem; color: var(--mote-fg); }
.mote-props { margin: 14px 0 0; display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 6px 16px; font-size: 0.86rem; }
.mote-prop-row { display: flex; gap: 8px; padding: 4px 0; }
.mote-prop-row dt { color: var(--mote-muted); font-weight: 500; min-width: 72px; }
.mote-prop-row dd { margin: 0; color: var(--mote-fg); }
.mote-content > *:first-child { margin-top: 0; }
h1, h2, h3, h4, h5, h6 { line-height: 1.3; margin: 1.5em 0 0.55em; font-weight: 650; letter-spacing: -0.01em; }
h1 { font-size: 1.65rem; }
h2 { font-size: 1.38rem; }
h3 { font-size: 1.16rem; }
h4 { font-size: 1.02rem; }
p { margin: 0.7em 0; }
a { color: var(--mote-link); text-decoration: underline; text-underline-offset: 2px; }
a.mote-wikilink, span.mote-wikilink {
  display: inline-block;
  padding: 0 5px;
  border-radius: 5px;
  background: color-mix(in srgb, var(--mote-accent) 12%, transparent);
  color: var(--mote-link);
  text-decoration: none;
  font-weight: 500;
}
code {
  font-family: var(--mote-font-mono);
  font-size: 0.88em;
  background: var(--mote-card);
  border: 1px solid var(--mote-border);
  border-radius: 5px;
  padding: 0.12em 0.38em;
}
mark { background: var(--mote-mark-bg); color: inherit; padding: 0.05em 0.2em; border-radius: 3px; }
.mote-code-block { margin: 1em 0; background: var(--mote-card); border: 1px solid var(--mote-border); border-radius: 10px; overflow: hidden; }
.mote-code-header { padding: 5px 14px; font-size: 0.76rem; font-family: var(--mote-font-mono); color: var(--mote-muted); border-bottom: 1px solid var(--mote-border); text-transform: lowercase; }
.mote-code-block pre { margin: 0; padding: 14px 16px; overflow-x: auto; line-height: 1.52; }
.mote-code-block pre code { background: none; border: none; padding: 0; font-size: 0.87rem; }
blockquote { margin: 1em 0; padding: 2px 0 2px 16px; border-left: 3px solid var(--mote-accent); color: var(--mote-muted); }
ul, ol { margin: 0.65em 0; padding-left: 1.5em; }
li > p { margin: 0.25em 0; }
.mote-task-list { list-style: none; padding-left: 0.2em; }
.mote-task-item { display: flex; align-items: flex-start; gap: 9px; margin: 0.35em 0; }
.mote-task-item input[type="checkbox"] { margin-top: 0.36em; accent-color: var(--mote-accent); }
.mote-task-item.is-checked > .mote-task-body { color: var(--mote-muted); text-decoration: line-through; }
.mote-task-body { flex: 1; min-width: 0; }
.mote-task-body > p:first-child { margin-top: 0; }
.mote-callout {
  display: flex;
  gap: 12px;
  align-items: flex-start;
  margin: 1em 0;
  padding: 13px 16px;
  border-radius: 10px;
  background: var(--mote-card);
  border: 1px solid var(--mote-border);
  border-left: 4px solid var(--mote-accent);
}
.mote-callout-tip { border-left-color: #10b981; }
.mote-callout-warn, .mote-callout-warning { border-left-color: #f59e0b; }
.mote-callout-note { border-left-color: #8b5cf6; }
.mote-callout-icon { font-size: 1.15rem; line-height: 1.4; flex-shrink: 0; }
.mote-callout-body { flex: 1; min-width: 0; }
.mote-callout-body > *:first-child { margin-top: 0; }
.mote-callout-body > *:last-child { margin-bottom: 0; }
.mote-toggle { margin: 0.85em 0; border: 1px solid var(--mote-border); border-radius: 9px; padding: 8px 14px; background: var(--mote-bg); }
.mote-toggle > summary { cursor: pointer; font-weight: 600; padding: 2px 0; }
.mote-toggle-h1 > summary { font-size: 1.45rem; }
.mote-toggle-h2 > summary { font-size: 1.25rem; }
.mote-toggle-h3 > summary { font-size: 1.1rem; }
.mote-toggle-body { padding: 8px 0 4px 14px; }
.mote-columns { display: grid; grid-template-columns: var(--mote-col-template, 1fr 1fr); gap: 20px; margin: 1em 0; }
@media (max-width: 640px) { .mote-columns { grid-template-columns: 1fr; } }
.mote-column { min-width: 0; }
.mote-table-wrap { margin: 1em 0; overflow-x: auto; }
table { width: 100%; border-collapse: collapse; font-size: 0.92rem; }
th, td { border: 1px solid var(--mote-border); padding: 8px 12px; text-align: left; vertical-align: top; }
th { background: var(--mote-card); font-weight: 600; }
hr { border: none; border-top: 1px solid var(--mote-border); margin: 1.6em 0; }
.mote-image, .mote-mermaid, .mote-whiteboard { margin: 1.2em 0; text-align: center; }
.mote-image img { max-width: 100%; height: auto; border-radius: 8px; border: 1px solid var(--mote-border); }
figcaption { margin-top: 6px; font-size: 0.83rem; color: var(--mote-muted); }
.mote-math-block { margin: 1em 0; text-align: center; overflow-x: auto; }
.mote-html-block { margin: 1.1em 0; padding: 14px; border: 1px solid var(--mote-border); border-radius: 10px; background: var(--mote-bg); overflow-x: auto; }
.mote-attachment, .mote-embed-card { margin: 0.8em 0; padding: 10px 14px; border: 1px solid var(--mote-border); border-radius: 8px; background: var(--mote-card); font-size: 0.9rem; }
blockquote.mote-embed {
  margin: 1.05em 0;
  padding: 12px 16px;
  border: 1px solid var(--mote-border);
  border-left: 4px solid var(--mote-accent);
  border-radius: 10px;
  background: var(--mote-card);
  color: var(--mote-fg);
}
blockquote.mote-embed.mote-embed-missing { border-left-color: var(--mote-muted); }
.mote-embed-header { display: flex; flex-wrap: wrap; align-items: baseline; gap: 6px; margin-bottom: 6px; font-size: 0.92rem; line-height: 1.4; }
.mote-embed-title { font-weight: 650; color: var(--mote-fg); text-decoration: none; }
a.mote-embed-title:hover { color: var(--mote-link); text-decoration: underline; }
.mote-embed-heading { font-family: var(--mote-font-mono); font-size: 0.8rem; color: var(--mote-muted); background: var(--mote-bg); border: 1px solid var(--mote-border); border-radius: 5px; padding: 0 6px; }
.mote-embed-body > p { margin: 0.35em 0; font-size: 0.94rem; color: var(--mote-fg); }
.mote-embed-body > p:first-child { margin-top: 0; }
.mote-embed-body > p:last-child { margin-bottom: 0; }
.mote-embed-empty { color: var(--mote-muted) !important; font-style: italic; }
@media print {
  :root {
    --mote-bg: #ffffff !important;
    --mote-page-bg: #ffffff !important;
    --mote-fg: #111111 !important;
    --mote-muted: #555555 !important;
    --mote-card: #f6f7f9 !important;
    --mote-border: #d0d5dd !important;
  }
  .mote-theme-dark-only { display: none !important; }
  .mote-theme-light-only { display: block !important; }
  span.mote-theme-light-only { display: inline !important; }
  body { padding: 0; background: #ffffff; }
  .mote-page { max-width: none; border: none; box-shadow: none; padding: 0; }
  pre, blockquote, .mote-callout, .mote-embed, figure, table { break-inside: avoid; }
}`
}
