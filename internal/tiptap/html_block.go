package tiptap

import (
	"io"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var htmlAssetSHA256Re = regexp.MustCompile(`(?:^|["'(\s/])assets/([0-9a-fA-F]{64})(?:\.[a-zA-Z0-9]+)?`)

// ExtractHTMLAssetHashes returns all lowercase 64-hex CAS asset SHA-256 hashes referenced inside raw HTML.
func ExtractHTMLAssetHashes(raw string) []string {
	if raw == "" || !strings.Contains(raw, "assets/") {
		return nil
	}
	matches := htmlAssetSHA256Re.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) >= 2 {
			out = append(out, strings.ToLower(m[1]))
		}
	}
	return out
}

const (
	// MoteHTMLOpenComment marks the start of a lossless rendered htmlBlock in Markdown.
	MoteHTMLOpenComment = "<!-- mote:html -->"
	// MoteHTMLCloseComment marks the end of a lossless rendered htmlBlock in Markdown.
	MoteHTMLCloseComment = "<!-- /mote:html -->"
)

// IsMoteHTMLOpenLine reports whether trimmed is a Mote HTML block opening marker (`<!-- mote:html -->`).
func IsMoteHTMLOpenLine(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "<!--") || !strings.HasSuffix(trimmed, "-->") {
		return false
	}
	inner := strings.TrimSpace(trimmed[4 : len(trimmed)-3])
	return strings.EqualFold(inner, "mote:html")
}

// IsMoteHTMLCloseLine reports whether trimmed is a Mote HTML block closing marker (`<!-- /mote:html -->`).
func IsMoteHTMLCloseLine(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "<!--") || !strings.HasSuffix(trimmed, "-->") {
		return false
	}
	inner := strings.TrimSpace(trimmed[4 : len(trimmed)-3])
	return strings.EqualFold(inner, "/mote:html")
}

// StripMoteHTMLDelimiters normalizes CRLF to LF and strips a single outer
// `<!-- mote:html -->` ... `<!-- /mote:html -->` wrapper if present.
func StripMoteHTMLDelimiters(raw string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	lines := strings.Split(norm, "\n")

	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	end := len(lines) - 1
	for end >= start && strings.TrimSpace(lines[end]) == "" {
		end--
	}
	if start <= end && IsMoteHTMLOpenLine(strings.TrimSpace(lines[start])) {
		if end > start && IsMoteHTMLCloseLine(strings.TrimSpace(lines[end])) {
			return strings.Join(lines[start+1:end], "\n")
		}
		if end == start {
			return ""
		}
		return strings.Join(lines[start+1:], "\n")
	}
	return norm
}

func isHTMLSkippedElement(tag string) bool {
	switch tag {
	case "script", "style", "noscript", "template":
		return true
	default:
		return false
	}
}

func isHTMLBlockBreakElement(tag string) bool {
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6",
		"p", "div", "section", "article", "header", "footer", "main", "aside", "nav",
		"ul", "ol", "li", "dl", "table", "thead", "tbody", "tfoot", "tr",
		"blockquote", "pre", "figure", "figcaption", "details", "summary", "br", "hr":
		return true
	default:
		return false
	}
}

func isHTMLInlineSepElement(tag string) bool {
	switch tag {
	case "td", "th", "dt", "dd", "button", "label", "option", "caption":
		return true
	default:
		return false
	}
}

// ExtractHTMLPlainText extracts human-visible plain text from raw HTML while
// skipping <script>, <style>, <noscript>, <template>, and HTML comments.
// Used for FTS5 search indexing (Cmd+K) and in-page Find (Cmd+F).
func ExtractHTMLPlainText(rawHTML string) string {
	if strings.TrimSpace(rawHTML) == "" {
		return ""
	}
	z := html.NewTokenizer(strings.NewReader(rawHTML))
	var out strings.Builder
	var skipStack []string
	pendingBreak := false
	pendingSpace := false

	emitText := func(s string) {
		fields := strings.Fields(s)
		if len(fields) == 0 {
			return
		}
		if out.Len() > 0 {
			if pendingBreak {
				out.WriteByte('\n')
			} else if pendingSpace || strings.HasPrefix(s, " ") || strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\n") {
				out.WriteByte(' ')
			}
		}
		for i, f := range fields {
			if i > 0 {
				out.WriteByte(' ')
			}
			out.WriteString(f)
		}
		pendingBreak = false
		pendingSpace = strings.HasSuffix(s, " ") || strings.HasSuffix(s, "\t") || strings.HasSuffix(s, "\n")
	}

	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			if z.Err() == io.EOF {
				return strings.TrimSpace(out.String())
			}
			return strings.TrimSpace(out.String())

		case html.StartTagToken:
			nameBytes, _ := z.TagName()
			tag := strings.ToLower(string(nameBytes))
			if isHTMLSkippedElement(tag) {
				skipStack = append(skipStack, tag)
				continue
			}
			if len(skipStack) > 0 {
				continue
			}
			if isHTMLBlockBreakElement(tag) {
				if out.Len() > 0 {
					pendingBreak = true
				}
			} else if isHTMLInlineSepElement(tag) {
				if out.Len() > 0 && !pendingBreak {
					pendingSpace = true
				}
			}

		case html.SelfClosingTagToken:
			nameBytes, _ := z.TagName()
			tag := strings.ToLower(string(nameBytes))
			if len(skipStack) > 0 {
				continue
			}
			if isHTMLBlockBreakElement(tag) && out.Len() > 0 {
				pendingBreak = true
			}

		case html.EndTagToken:
			nameBytes, _ := z.TagName()
			tag := strings.ToLower(string(nameBytes))
			if len(skipStack) > 0 {
				if skipStack[len(skipStack)-1] == tag {
					skipStack = skipStack[:len(skipStack)-1]
				}
				continue
			}
			if isHTMLBlockBreakElement(tag) {
				if out.Len() > 0 {
					pendingBreak = true
				}
			} else if isHTMLInlineSepElement(tag) {
				if out.Len() > 0 && !pendingBreak {
					pendingSpace = true
				}
			}

		case html.TextToken:
			if len(skipStack) > 0 {
				continue
			}
			emitText(string(z.Text()))
		}
	}
}

// HTMLPreviewSummary provides a lightweight pure-Go structural summary of an htmlBlock
// for headless tests, pre-first-paint sizing, and Home recent-note mini-previews.
type HTMLPreviewSummary struct {
	Title           string
	Lines           []string
	TableRows       [][]string
	HasSVG          bool
	HasCanvas       bool
	HasTable        bool
	EstimatedHeight int
}

// SummarizeHTMLBlock extracts a concise semantic preview and initial height estimate
// from rawHTML in pure Go (no WebView or GUI dependency).
func SummarizeHTMLBlock(rawHTML string) HTMLPreviewSummary {
	var sum HTMLPreviewSummary
	if strings.TrimSpace(rawHTML) == "" {
		sum.EstimatedHeight = 80
		return sum
	}

	z := html.NewTokenizer(strings.NewReader(rawHTML))
	var (
		skipStack    []string
		inHeading    bool
		headingBuf   strings.Builder
		inTableRow   bool
		inTableCell  bool
		cellBuf      strings.Builder
		curRow       []string
	)

	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			goto finalize

		case html.StartTagToken, html.SelfClosingTagToken:
			nameBytes, _ := z.TagName()
			tag := strings.ToLower(string(nameBytes))
			if tt == html.StartTagToken && isHTMLSkippedElement(tag) {
				skipStack = append(skipStack, tag)
				continue
			}
			if len(skipStack) > 0 {
				continue
			}
			switch tag {
			case "svg":
				sum.HasSVG = true
			case "canvas":
				sum.HasCanvas = true
			case "table":
				sum.HasTable = true
			case "h1", "h2", "h3", "h4", "caption":
				if tt == html.StartTagToken && sum.Title == "" {
					inHeading = true
					headingBuf.Reset()
				}
			case "tr":
				if tt == html.StartTagToken && len(sum.TableRows) < 5 {
					inTableRow = true
					curRow = nil
				}
			case "td", "th":
				if tt == html.StartTagToken && inTableRow && len(curRow) < 4 {
					inTableCell = true
					cellBuf.Reset()
				}
			}

		case html.EndTagToken:
			nameBytes, _ := z.TagName()
			tag := strings.ToLower(string(nameBytes))
			if len(skipStack) > 0 {
				if skipStack[len(skipStack)-1] == tag {
					skipStack = skipStack[:len(skipStack)-1]
				}
				continue
			}
			switch tag {
			case "h1", "h2", "h3", "h4", "caption":
				if inHeading {
					inHeading = false
					if t := strings.Join(strings.Fields(headingBuf.String()), " "); t != "" && sum.Title == "" {
						sum.Title = t
					}
				}
			case "td", "th":
				if inTableCell {
					inTableCell = false
					curRow = append(curRow, strings.Join(strings.Fields(cellBuf.String()), " "))
				}
			case "tr":
				if inTableRow {
					inTableRow = false
					nonEmpty := false
					for _, c := range curRow {
						if c != "" {
							nonEmpty = true
							break
						}
					}
					if nonEmpty && len(sum.TableRows) < 5 {
						sum.TableRows = append(sum.TableRows, curRow)
					}
					curRow = nil
				}
			}

		case html.TextToken:
			if len(skipStack) > 0 {
				continue
			}
			txt := string(z.Text())
			if inHeading {
				headingBuf.WriteString(txt)
			}
			if inTableCell {
				cellBuf.WriteString(txt)
			}
		}
	}

finalize:
	plain := ExtractHTMLPlainText(rawHTML)
	if plain != "" {
		rawLines := strings.Split(plain, "\n")
		for _, rl := range rawLines {
			clean := strings.TrimSpace(rl)
			if clean == "" {
				continue
			}
			if sum.Title != "" && clean == sum.Title && len(sum.Lines) == 0 {
				continue
			}
			sum.Lines = append(sum.Lines, clean)
			if len(sum.Lines) >= 6 {
				break
			}
		}
	}

	// Estimate a calm initial height before ResizeObserver settles.
	est := 48
	if sum.Title != "" {
		est += 32
	}
	if sum.HasTable && len(sum.TableRows) > 0 {
		est += len(sum.TableRows)*34 + 24
	} else {
		est += len(sum.Lines) * 24
	}
	if sum.HasSVG || sum.HasCanvas {
		est += 140
	}
	if est < 72 {
		est = 72
	}
	if est > 420 {
		est = 420
	}
	sum.EstimatedHeight = est
	return sum
}
