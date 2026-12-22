package tiptap

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

var htmlAssetSHA256Re = regexp.MustCompile(`(?:^|["'(\s/])(?:assets/|mote-asset://|(?:https?://[^"')\s/]+)?(?:/api/v1/blobs/|/blobs/[a-zA-Z0-9_-]{1,64}/))([0-9a-fA-F]{64})(?:\.[a-zA-Z0-9]+)?`)

// ExtractHTMLAssetHashes returns all unique lowercase 64-hex CAS asset SHA-256 hashes referenced inside raw HTML.
func ExtractHTMLAssetHashes(raw string) []string {
	if raw == "" ||
		(!strings.Contains(raw, "assets/") &&
			!strings.Contains(raw, "mote-asset://") &&
			!strings.Contains(raw, "/blobs/")) {
		return nil
	}
	matches := htmlAssetSHA256Re.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) >= 2 {
			sha := strings.ToLower(m[1])
			if _, ok := seen[sha]; !ok {
				seen[sha] = struct{}{}
				out = append(out, sha)
			}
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

// ParseMoteHTMLOpenComment parses a Mote HTML block opening marker (`<!-- mote:html -->`
// or `<!-- mote:html state=<base64url-raw-json> -->`). When no state attribute is present
// or the decoded JSON is empty/`"{}"`, stateJSON is `""` and ok is true.
func ParseMoteHTMLOpenComment(trimmed string) (stateJSON string, ok bool) {
	if !strings.HasPrefix(trimmed, "<!--") || !strings.HasSuffix(trimmed, "-->") {
		return "", false
	}
	inner := strings.TrimSpace(trimmed[4 : len(trimmed)-3])
	if strings.EqualFold(inner, "mote:html") {
		return "", true
	}
	const prefix = "mote:html"
	if len(inner) > len(prefix) && strings.EqualFold(inner[:len(prefix)], prefix) {
		rest := inner[len(prefix):]
		if rest[0] != ' ' && rest[0] != '\t' {
			return "", false
		}
		rest = strings.TrimSpace(rest)
		const stateKey = "state="
		if len(rest) >= len(stateKey) && strings.EqualFold(rest[:len(stateKey)], stateKey) {
			b64 := strings.TrimSpace(rest[len(stateKey):])
			b64 = strings.Trim(b64, `"'`)
			if b64 == "" {
				return "", true
			}
			decoded, err := base64.RawURLEncoding.DecodeString(b64)
			if err != nil {
				decoded, err = base64.URLEncoding.DecodeString(b64)
			}
			if err != nil || !json.Valid(decoded) {
				return "", false
			}
			norm := strings.TrimSpace(string(decoded))
			if norm == "" || norm == "{}" {
				return "", true
			}
			return norm, true
		}
	}
	return "", false
}

// FormatMoteHTMLOpenComment serializes the opening HTML block comment marker.
// When stateJSON is empty, `"{}"`, or invalid JSON, it emits plain `<!-- mote:html -->`.
func FormatMoteHTMLOpenComment(stateJSON string) string {
	norm := strings.TrimSpace(stateJSON)
	if norm == "" || norm == "{}" || !json.Valid([]byte(norm)) {
		return MoteHTMLOpenComment
	}
	return "<!-- mote:html state=" + base64.RawURLEncoding.EncodeToString([]byte(norm)) + " -->"
}

// IsMoteHTMLOpenLine reports whether trimmed is a Mote HTML block opening marker
// (`<!-- mote:html -->` or `<!-- mote:html state=<base64url-raw-json> -->`).
func IsMoteHTMLOpenLine(trimmed string) bool {
	_, ok := ParseMoteHTMLOpenComment(trimmed)
	return ok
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
	norm := raw
	if strings.IndexByte(norm, '\r') >= 0 {
		norm = strings.ReplaceAll(norm, "\r\n", "\n")
		norm = strings.ReplaceAll(norm, "\r", "\n")
	}
	if !strings.Contains(norm, "<!--") {
		return norm
	}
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

const (
	htmlBlockCacheCap  = 128
	maxCachedHTMLBytes = 64 * 1024
)

// htmlRingCache is a small concurrency-safe bounded cache (read-lock on hits,
// FIFO ring eviction on insert) keeping repeated per-frame HTML summaries and
// plain-text extractions cheap without pinning unbounded memory.
type htmlRingCache[V any] struct {
	mu   sync.RWMutex
	m    map[string]V
	ring [htmlBlockCacheCap]string
	idx  int
}

func (c *htmlRingCache[V]) get(key string) (V, bool) {
	c.mu.RLock()
	v, ok := c.m[key]
	c.mu.RUnlock()
	return v, ok
}

func (c *htmlRingCache[V]) put(key string, val V) {
	c.mu.Lock()
	if c.m == nil {
		c.m = make(map[string]V, 16)
	}
	if _, exists := c.m[key]; !exists {
		if len(c.m) >= htmlBlockCacheCap {
			delete(c.m, c.ring[c.idx])
		}
		c.ring[c.idx] = key
		c.idx = (c.idx + 1) % htmlBlockCacheCap
		c.m[key] = val
	}
	c.mu.Unlock()
}

var (
	htmlPlainTextCache htmlRingCache[string]
	htmlSummaryCache   htmlRingCache[HTMLPreviewSummary]
)

func skippedHTMLTag(name []byte) (string, bool) {
	switch string(name) {
	case "script":
		return "script", true
	case "style":
		return "style", true
	case "noscript":
		return "noscript", true
	case "template":
		return "template", true
	default:
		return "", false
	}
}

func isHTMLBlockBreakBytes(name []byte) bool {
	switch string(name) {
	case "h1", "h2", "h3", "h4", "h5", "h6",
		"p", "div", "section", "article", "header", "footer", "main", "aside", "nav",
		"ul", "ol", "li", "dl", "table", "thead", "tbody", "tfoot", "tr",
		"blockquote", "pre", "figure", "figcaption", "details", "summary", "br", "hr":
		return true
	default:
		return false
	}
}

func isHTMLInlineSepBytes(name []byte) bool {
	switch string(name) {
	case "td", "th", "dt", "dd", "button", "label", "option", "caption":
		return true
	default:
		return false
	}
}

func isHTMLSpaceAt(b []byte, i int) (isSpace bool, size int) {
	c := b[i]
	if c < utf8.RuneSelf {
		return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r', 1
	}
	r, sz := utf8.DecodeRune(b[i:])
	return unicode.IsSpace(r), sz
}

func skipHTMLSpaces(b []byte, i int) int {
	for i < len(b) {
		sp, sz := isHTMLSpaceAt(b, i)
		if !sp {
			break
		}
		i += sz
	}
	return i
}

func appendCollapsedFields(dst *strings.Builder, b []byte, i int) {
	first := true
	for i < len(b) {
		start := i
		for i < len(b) {
			sp, sz := isHTMLSpaceAt(b, i)
			if sp {
				break
			}
			i += sz
		}
		if !first {
			dst.WriteByte(' ')
		}
		dst.Write(b[start:i])
		first = false
		i = skipHTMLSpaces(b, i)
	}
}

func collapseHTMLWhitespaceBytes(b []byte) string {
	i := skipHTMLSpaces(b, 0)
	if i >= len(b) {
		return ""
	}
	var out strings.Builder
	out.Grow(len(b) - i)
	appendCollapsedFields(&out, b, i)
	return out.String()
}

// htmlPlainTextEmitter writes normalized plain text directly from Tokenizer.Text()
// byte slices without per-token string or strings.Fields allocations.
type htmlPlainTextEmitter struct {
	out          strings.Builder
	pendingBreak bool
	pendingSpace bool
}

func (e *htmlPlainTextEmitter) markBreak() {
	if e.out.Len() > 0 {
		e.pendingBreak = true
	}
}

func (e *htmlPlainTextEmitter) markSpace() {
	if e.out.Len() > 0 && !e.pendingBreak {
		e.pendingSpace = true
	}
}

func (e *htmlPlainTextEmitter) emit(b []byte) {
	if len(b) == 0 {
		return
	}
	i := skipHTMLSpaces(b, 0)
	if i >= len(b) {
		return
	}
	if e.out.Len() > 0 {
		if e.pendingBreak {
			e.out.WriteByte('\n')
		} else if e.pendingSpace || b[0] == ' ' || b[0] == '\t' || b[0] == '\n' {
			e.out.WriteByte(' ')
		}
	}
	appendCollapsedFields(&e.out, b, i)
	e.pendingBreak = false
	last := b[len(b)-1]
	e.pendingSpace = last == ' ' || last == '\t' || last == '\n'
}

// htmlPreviewLineEmitter collects just enough leading plain-text lines in a single
// tokenizer pass to reproduce SummarizeHTMLBlock's 6-line excerpt exactly (even when
// multiple leading lines repeat sum.Title).
type htmlPreviewLineEmitter struct {
	cur            strings.Builder
	lines          []string
	allSameAsFirst bool
	afterLeading   int
	pendingBreak   bool
	pendingSpace   bool
	hasAny         bool
	full           bool
}

func (e *htmlPreviewLineEmitter) markBreak() {
	if !e.full && e.hasAny {
		e.pendingBreak = true
	}
}

func (e *htmlPreviewLineEmitter) markSpace() {
	if !e.full && e.hasAny && !e.pendingBreak {
		e.pendingSpace = true
	}
}

func (e *htmlPreviewLineEmitter) flushLine() {
	if e.cur.Len() == 0 {
		return
	}
	line := e.cur.String()
	e.cur.Reset()
	if len(e.lines) == 0 {
		e.lines = append(e.lines, line)
		e.allSameAsFirst = true
		return
	}
	if e.allSameAsFirst {
		if line == e.lines[0] {
			if len(e.lines) < 6 {
				e.lines = append(e.lines, line)
			}
			return
		}
		e.allSameAsFirst = false
	}
	e.lines = append(e.lines, line)
	e.afterLeading++
	if e.afterLeading >= 6 {
		e.full = true
	}
}

func (e *htmlPreviewLineEmitter) emit(b []byte) {
	if e.full || len(b) == 0 {
		return
	}
	i := skipHTMLSpaces(b, 0)
	if i >= len(b) {
		return
	}
	if e.hasAny {
		if e.pendingBreak {
			e.flushLine()
			if e.full {
				return
			}
		} else if e.pendingSpace || b[0] == ' ' || b[0] == '\t' || b[0] == '\n' {
			e.cur.WriteByte(' ')
		}
	}
	e.hasAny = true
	appendCollapsedFields(&e.cur, b, i)
	e.pendingBreak = false
	last := b[len(b)-1]
	e.pendingSpace = last == ' ' || last == '\t' || last == '\n'
}

// ExtractHTMLPlainText extracts human-visible plain text from raw HTML while
// skipping <script>, <style>, <noscript>, <template>, and HTML comments.
// Used for FTS5 search indexing (Cmd+K) and in-page Find (Cmd+F).
func ExtractHTMLPlainText(rawHTML string) string {
	if strings.TrimSpace(rawHTML) == "" {
		return ""
	}
	if len(rawHTML) <= maxCachedHTMLBytes {
		if cached, ok := htmlPlainTextCache.get(rawHTML); ok {
			return cached
		}
	}
	res := extractHTMLPlainTextUncached(rawHTML)
	if len(rawHTML) <= maxCachedHTMLBytes {
		htmlPlainTextCache.put(rawHTML, res)
	}
	return res
}

func extractHTMLPlainTextUncached(rawHTML string) string {
	if strings.TrimSpace(rawHTML) == "" {
		return ""
	}
	z := html.NewTokenizer(strings.NewReader(rawHTML))
	var (
		emitter htmlPlainTextEmitter
		skipBuf [8]string
	)
	skipStack := skipBuf[:0]
	emitter.out.Grow(min(len(rawHTML)/2, 1024))

	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return emitter.out.String()

		case html.StartTagToken:
			nameBytes, _ := z.TagName()
			if skipTag, ok := skippedHTMLTag(nameBytes); ok {
				skipStack = append(skipStack, skipTag)
				continue
			}
			if len(skipStack) > 0 {
				continue
			}
			if isHTMLBlockBreakBytes(nameBytes) {
				emitter.markBreak()
			} else if isHTMLInlineSepBytes(nameBytes) {
				emitter.markSpace()
			}

		case html.SelfClosingTagToken:
			if len(skipStack) > 0 {
				continue
			}
			nameBytes, _ := z.TagName()
			if isHTMLBlockBreakBytes(nameBytes) {
				emitter.markBreak()
			}

		case html.EndTagToken:
			nameBytes, _ := z.TagName()
			if len(skipStack) > 0 {
				if skipStack[len(skipStack)-1] == string(nameBytes) {
					skipStack = skipStack[:len(skipStack)-1]
				}
				continue
			}
			if isHTMLBlockBreakBytes(nameBytes) {
				emitter.markBreak()
			} else if isHTMLInlineSepBytes(nameBytes) {
				emitter.markSpace()
			}

		case html.TextToken:
			if len(skipStack) > 0 {
				continue
			}
			emitter.emit(z.Text())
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

func cloneHTMLSummary(s HTMLPreviewSummary) HTMLPreviewSummary {
	if len(s.Lines) > 0 {
		s.Lines = slices.Clone(s.Lines)
	}
	if len(s.TableRows) > 0 {
		rows := make([][]string, len(s.TableRows))
		for i, r := range s.TableRows {
			rows[i] = slices.Clone(r)
		}
		s.TableRows = rows
	}
	return s
}

// SummarizeHTMLBlock extracts a concise semantic preview and initial height estimate
// from rawHTML in pure Go (no WebView or GUI dependency) using a single tokenizer pass.
func SummarizeHTMLBlock(rawHTML string) HTMLPreviewSummary {
	if strings.TrimSpace(rawHTML) == "" {
		return HTMLPreviewSummary{EstimatedHeight: 80}
	}
	if len(rawHTML) <= maxCachedHTMLBytes {
		if cached, ok := htmlSummaryCache.get(rawHTML); ok {
			return cloneHTMLSummary(cached)
		}
	}
	sum := summarizeHTMLBlockUncached(rawHTML)
	if len(rawHTML) <= maxCachedHTMLBytes {
		htmlSummaryCache.put(rawHTML, cloneHTMLSummary(sum))
	}
	return sum
}

func summarizeHTMLBlockUncached(rawHTML string) HTMLPreviewSummary {
	var sum HTMLPreviewSummary
	if strings.TrimSpace(rawHTML) == "" {
		sum.EstimatedHeight = 80
		return sum
	}

	z := html.NewTokenizer(strings.NewReader(rawHTML))
	var (
		skipBuf     [8]string
		inHeading   bool
		headingBuf  []byte
		inTableRow  bool
		inTableCell bool
		cellBuf     []byte
		curRow      []string
		lineEmitter htmlPreviewLineEmitter
	)
	skipStack := skipBuf[:0]
	lineEmitter.lines = make([]string, 0, 7)

	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			goto finalize

		case html.StartTagToken:
			nameBytes, _ := z.TagName()
			if skipTag, ok := skippedHTMLTag(nameBytes); ok {
				skipStack = append(skipStack, skipTag)
				continue
			}
			if len(skipStack) > 0 {
				continue
			}
			if isHTMLBlockBreakBytes(nameBytes) {
				lineEmitter.markBreak()
			} else if isHTMLInlineSepBytes(nameBytes) {
				lineEmitter.markSpace()
			}
			switch string(nameBytes) {
			case "svg":
				sum.HasSVG = true
			case "canvas":
				sum.HasCanvas = true
			case "table":
				sum.HasTable = true
			case "h1", "h2", "h3", "h4", "caption":
				if sum.Title == "" {
					inHeading = true
					headingBuf = headingBuf[:0]
				}
			case "tr":
				if len(sum.TableRows) < 5 {
					inTableRow = true
					curRow = nil
				}
			case "td", "th":
				if inTableRow && len(curRow) < 4 {
					inTableCell = true
					cellBuf = cellBuf[:0]
				}
			}

		case html.SelfClosingTagToken:
			if len(skipStack) > 0 {
				continue
			}
			nameBytes, _ := z.TagName()
			if isHTMLBlockBreakBytes(nameBytes) {
				lineEmitter.markBreak()
			}
			switch string(nameBytes) {
			case "svg":
				sum.HasSVG = true
			case "canvas":
				sum.HasCanvas = true
			case "table":
				sum.HasTable = true
			}

		case html.EndTagToken:
			nameBytes, _ := z.TagName()
			if len(skipStack) > 0 {
				if skipStack[len(skipStack)-1] == string(nameBytes) {
					skipStack = skipStack[:len(skipStack)-1]
				}
				continue
			}
			if isHTMLBlockBreakBytes(nameBytes) {
				lineEmitter.markBreak()
			} else if isHTMLInlineSepBytes(nameBytes) {
				lineEmitter.markSpace()
			}
			switch string(nameBytes) {
			case "h1", "h2", "h3", "h4", "caption":
				if inHeading {
					inHeading = false
					if t := collapseHTMLWhitespaceBytes(headingBuf); t != "" && sum.Title == "" {
						sum.Title = t
					}
				}
			case "td", "th":
				if inTableCell {
					inTableCell = false
					curRow = append(curRow, collapseHTMLWhitespaceBytes(cellBuf))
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
			txt := z.Text()
			if inHeading {
				headingBuf = append(headingBuf, txt...)
			}
			if inTableCell {
				cellBuf = append(cellBuf, txt...)
			}
			if !lineEmitter.full {
				lineEmitter.emit(txt)
			}
		}
	}

finalize:
	if !lineEmitter.full {
		lineEmitter.flushLine()
	}
	for _, clean := range lineEmitter.lines {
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

const maxHTMLBlockStateBytes = 64 * 1024

// HTMLBlockContentHash returns the canonical SHA-256 content hash for an htmlBlock's
// raw HTML and optional JSON state, matching the desktop HTMLBlockPool snapshot cache key.
func HTMLBlockContentHash(rawHTML, stateJSON string) [32]byte {
	trimmed := strings.TrimSpace(stateJSON)
	if trimmed != "" && trimmed != "{}" && len(trimmed) <= maxHTMLBlockStateBytes && json.Valid([]byte(trimmed)) {
		return sha256.Sum256([]byte(rawHTML + "\x00__mote_state:" + trimmed))
	}
	return sha256.Sum256([]byte(rawHTML))
}
