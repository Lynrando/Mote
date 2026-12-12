package editor

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/renderers"
)

const (
	noteLinkScheme       = "mote-notelink:"
	inlineMathScheme     = "mote-inlinemath:"
	noteLinkTagRes       = "nl:res:"
	noteLinkTagUnres     = "nl:unres:"
	inlineMathTag        = "im:"
	commentTagPrefix     = "cm:"
	noteLinkIconPadStart = float32(15)
)

// inlineMathMetric records baseline-relative vertical metrics for an inlineMath attachment so
// mygo/ui/richtext places its baseline squarely on the surrounding text line baseline.
type inlineMathMetric struct {
	ascent  float32 // height above text baseline (Span.ObjectHeight)
	descent float32 // depth below text baseline (Span.ObjectDescent)
}

// inlineRegistry preserves rich metadata (noteLink attrs, inlineMath latex, extra mark attrs,
// unknown inline nodes, and canonical persisted color strings) across richtext.Document round-trips.
type inlineRegistry struct {
	noteLinks      map[string]InlineNode
	inlineMaths    map[string]InlineNode
	unknownNodes   map[string]InlineNode
	linkExtra      map[string]map[string]any   // href -> extra attrs
	commentExtra   map[string]map[string]any   // threadId -> extra attrs
	colorSpec      map[ui.Color]string         // rendered ui.Color -> canonical persisted color
	bgSpec         map[ui.Color]string         // rendered highlight ui.Color -> canonical persisted color
	mathRects      map[string]ui.Rect          // key -> live window-space attachment rect
	mathMetrics    map[string]inlineMathMetric // key -> baseline ascent/descent metrics
	mathMetricsVer uint32
	mathFontSize   float32
	activeMathKey  string // key currently open in inline-math-popover
	seq            int
}

func newInlineRegistry() *inlineRegistry {
	return &inlineRegistry{}
}

func (r *inlineRegistry) setNoteLink(k string, v InlineNode) {
	if r.noteLinks == nil {
		r.noteLinks = make(map[string]InlineNode, 2)
	}
	r.noteLinks[k] = v
}

func (r *inlineRegistry) setInlineMath(k string, v InlineNode) {
	if r.inlineMaths == nil {
		r.inlineMaths = make(map[string]InlineNode, 2)
	}
	r.inlineMaths[k] = v
}

func (r *inlineRegistry) setUnknownNode(k string, v InlineNode) {
	if r.unknownNodes == nil {
		r.unknownNodes = make(map[string]InlineNode, 1)
	}
	r.unknownNodes[k] = v
}

func (r *inlineRegistry) setLinkExtra(k string, v map[string]any) {
	if r.linkExtra == nil {
		r.linkExtra = make(map[string]map[string]any, 2)
	}
	r.linkExtra[k] = v
}

func (r *inlineRegistry) setCommentExtra(k string, v map[string]any) {
	if r.commentExtra == nil {
		r.commentExtra = make(map[string]map[string]any, 2)
	}
	r.commentExtra[k] = v
}

func (r *inlineRegistry) setColorSpec(k ui.Color, v string) {
	if r.colorSpec == nil {
		r.colorSpec = make(map[ui.Color]string, 2)
	}
	r.colorSpec[k] = v
}

func (r *inlineRegistry) setBgSpec(k ui.Color, v string) {
	if r.bgSpec == nil {
		r.bgSpec = make(map[ui.Color]string, 2)
	}
	r.bgSpec[k] = v
}

func (r *inlineRegistry) setMathRect(k string, v ui.Rect) {
	if r.mathRects == nil {
		r.mathRects = make(map[string]ui.Rect, 2)
	}
	r.mathRects[k] = v
}

func (r *inlineRegistry) setMathMetric(k string, v inlineMathMetric) {
	if r.mathMetrics == nil {
		r.mathMetrics = make(map[string]inlineMathMetric, 2)
	}
	if prev, ok := r.mathMetrics[k]; !ok || prev != v {
		r.mathMetrics[k] = v
		r.mathMetricsVer++
	}
}

func (r *inlineRegistry) nextKey(prefix string) string {
	r.seq++
	return prefix + strconv.Itoa(r.seq)
}

// blockRichState caches the mygo/ui/richtext.Document for an inline-bearing BlockNode.
type blockRichState struct {
	doc                *richtext.Document
	reg                *inlineRegistry
	syncedVer          uint64
	lastSelAnchor      int
	lastSelCaret       int
	darkCached         bool
	spansVersion       int
	hadCommentMarks    bool
	hadFindMatches     bool
	hadActiveFindMatch bool
	estH               float32
	estW               float32
	estFontSize        float32
	mathFontSize       float32
	estVer             uint64
	estExact           bool
	settleRequested    bool
	lastUsedFrame      uint64

	// Per-block cached shaped layouts for inline comments, note links, todo strike, and selection anchor.
	commentLayoutValid    bool
	commentLayoutVer      uint64
	commentLayoutWidthBkt int32
	commentLayoutFontSz   float32
	commentLayoutLineH    float32
	commentLayoutFamily   string
	commentLayoutWeight   int
	commentLayoutStyleVer int
	commentLayoutDark     bool
	commentLayoutMathVer  uint32
	commentLayout         *ui.TextLayout
	commentLayoutHits     []inlineCommentSpanHit

	noteLinkLayoutValid    bool
	noteLinkLayoutVer      uint64
	noteLinkLayoutWidthBkt int32
	noteLinkLayoutFontSz   float32
	noteLinkLayoutLineH    float32
	noteLinkLayoutFamily   string
	noteLinkLayoutWeight   int
	noteLinkLayoutDark     bool
	noteLinkLayoutMathVer  uint32
	noteLinkLayout         *ui.TextLayout
	noteLinkLayoutHits     []inlineNoteLinkHit

	todoStrikeValid    bool
	todoStrikeVer      uint64
	todoStrikeWidthBkt int32
	todoStrikeFontSz   float32
	todoStrikeLineH    float32
	todoStrikeFamily   string
	todoStrikeWeight   int
	todoStrikeRects    []ui.Rect
}

func layoutWidthBucket(w float32) int32 {
	if w <= 0 {
		return 0
	}
	return int32(w*2 + 0.5)
}

// richtextWrapWidth mirrors mygo/ui/richtext's view.paraLayout wrap width (v0.11+),
// which subtracts 1 DIP on the trailing edge to keep the rightmost column for the caret.
func richtextWrapWidth(contentWidth float32) float32 {
	if contentWidth <= 0 {
		return 0
	}
	return max(contentWidth-1, 1)
}

func newBlockRichState(inlines []InlineNode) *blockRichState {
	reg := newInlineRegistry()
	txt := InlinesToRichText(inlines, reg)
	doc := richtext.NewDocument(txt)
	doc.SetSelection(0, 0)
	return &blockRichState{
		doc:        doc,
		reg:        reg,
		syncedVer:  doc.Version(),
		darkCached: theme.Dark(),
	}
}

// InlinesToRichText converts Mote ProseMirror InlineNodes into a mygo/ui/richtext.Text
// while recording exact metadata in reg so RichTextToInlines is lossless across Light & Dark modes.
func InlinesToRichText(inlines []InlineNode, reg *inlineRegistry) richtext.Text {
	if reg == nil {
		reg = newInlineRegistry()
	}
	if len(inlines) == 0 {
		return richtext.Text{}
	}
	var runs []richtext.Run
	for _, in := range inlines {
		switch in.Type {
		case "text":
			if in.Text == "" {
				continue
			}
			attrs := marksToRichAttrs(in.Marks, reg)
			runs = append(runs, richtext.Run{Text: in.Text, Attributes: attrs})
		case "hardBreak":
			runs = append(runs, richtext.Run{Text: "\n"})
		case "noteLink":
			key := reg.nextKey("nl_")
			reg.setNoteLink(key, in.Clone())
			display := noteLinkDisplayLabel(in.Attrs)
			if display == "" {
				display = "Untitled"
			}
			resolved := strings.TrimSpace(attrStr(in.Attrs, "targetId")) != ""
			tag := noteLinkTagUnres + key
			if resolved {
				tag = noteLinkTagRes + key
			}
			runs = append(runs, richtext.Run{
				Text: display,
				Attributes: richtext.Attributes{
					Tag:  tag,
					Link: noteLinkScheme + key,
				},
			})
		case "inlineMath":
			key := reg.nextKey("im_")
			cp := in.Clone()
			reg.setInlineMath(key, cp)
			latex := strings.TrimSpace(attrStr(cp.Attrs, "latex"))
			att := makeInlineMathAttachmentWithReg(reg, key, latex)
			runs = append(runs, richtext.Run{
				Text: string(richtext.ObjectReplacement),
				Attributes: richtext.Attributes{
					Tag:        inlineMathTag + key,
					Link:       inlineMathScheme + key,
					Attachment: att,
				},
			})
		default:
			if len(in.RawJSON) > 0 {
				key := reg.nextKey("uk_")
				reg.setUnknownNode(key, in.Clone())
				bgCol := design.ColorMuted()
				borderCol := design.ColorBorder()
				fgCol := design.ColorMutedForeground()
				typLabel := in.Type
				badgeFont := ui.Font{Family: theme.UIFamily(), Size: 11}
				tl := ui.ShapeText(typLabel, badgeFont, 0)
				tw, th := tl.Size()
				att := &richtext.Attachment{
					Width:  max(float32(48), min(float32(220), tw+12)),
					Height: max(float32(20), th+4),
					Name:   typLabel,
					Data:   key,
					Draw: func(pt *ui.Painter, r ui.Rect) {
						pt.Fill(r, bgCol, 4)
						pt.Stroke(r, borderCol, 4, 0.5)
						pt.TextLayout(tl, r.X+max(float32(4), (r.W-tw)/2), r.Y+max(float32(1), (r.H-th)/2), fgCol)
					},
				}
				runs = append(runs, richtext.Run{
					Text:       string(richtext.ObjectReplacement),
					Attributes: richtext.Attributes{Attachment: att},
				})
			}
		}
	}
	if len(runs) == 0 {
		return richtext.Text{}
	}
	return richtext.TextOf(richtext.Paragraph{Runs: runs})
}

// InlinesDisplayPlainText flattens inlines into the exact rendered display string produced by
// InlinesToRichText, matching rune-for-rune (including U+FFFC placeholders for inlineMath and
// unknown raw inline nodes, and the resolved display label or "Untitled" for noteLink).
func InlinesDisplayPlainText(inlines []InlineNode) string {
	if len(inlines) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, in := range inlines {
		switch in.Type {
		case "text":
			if in.Text != "" {
				sb.WriteString(in.Text)
			}
		case "hardBreak":
			sb.WriteByte('\n')
		case "noteLink":
			display := noteLinkDisplayLabel(in.Attrs)
			if display == "" {
				display = "Untitled"
			}
			sb.WriteString(display)
		case "inlineMath":
			sb.WriteRune(richtext.ObjectReplacement)
		default:
			if len(in.RawJSON) > 0 {
				sb.WriteRune(richtext.ObjectReplacement)
			}
		}
	}
	return sb.String()
}

func makeInlineMathAttachment(key, latex string) *richtext.Attachment {
	return makeInlineMathAttachmentWithReg(nil, key, latex)
}

func makeInlineMathAttachmentWithReg(reg *inlineRegistry, key, latex string) *richtext.Attachment {
	mathSize := float32(15)
	if reg != nil && reg.mathFontSize > 0 {
		mathSize = reg.mathFontSize
	}
	trimmed := strings.TrimSpace(latex)
	if trimmed == "" {
		const pillLabel = "√x New equation"
		pillSize := float32(12.5)
		if mathSize != 15 {
			pillSize = clampFloat32(mathSize*(12.5/15.0), 10.5, 22)
		}
		measureFont := ui.Font{Family: theme.UIFamily(), Size: pillSize}
		tl := ui.ShapeText(pillLabel, measureFont, 0)
		tw, th := tl.Size()
		w := max(float32(36), min(float32(220), tw+12))
		totalH := max(float32(20), th+4)
		var textBaseline float32
		if lines := tl.Lines(); len(lines) > 0 && lines[0].Baseline > 0 {
			textBaseline = lines[0].Baseline
		} else {
			textBaseline = measureFont.Metrics().Ascent
		}
		dy := (totalH - th) / 2
		ascent := dy + textBaseline
		descent := max(float32(2), totalH-ascent)
		ascent = max(float32(10), totalH-descent)
		if reg != nil {
			reg.setMathMetric(key, inlineMathMetric{ascent: ascent, descent: descent})
		}
		return &richtext.Attachment{
			Width:  w,
			Height: totalH,
			Name:   "New equation",
			Data:   key,
			Draw: func(pt *ui.Painter, r ui.Rect) {
				if reg != nil {
					reg.setMathRect(key, r)
				}
				fill := design.ColorWashSubtle()
				if reg != nil && reg.activeMathKey == key {
					fill = design.Alpha(design.ColorBrandAccent(), 0.12)
				}
				pt.Fill(r, fill, 4)
				curTL := ui.ShapeText(pillLabel, ui.Font{Family: theme.UIFamily(), Size: pillSize}, 0)
				cw, ch := curTL.Size()
				dx := r.X + max(float32(4), (r.W-cw)/2)
				py := r.Y + (r.H-ch)/2
				pt.TextLayout(curTL, dx, py, design.ColorMutedForeground())
			},
		}
	}

	box, _ := renderers.LayoutMathCached(trimmed, mathSize, false)
	w := max(float32(12), min(float32(420), box.Width+6))
	// Split total vertical extent into baseline-relative ascent (ObjectHeight) and descent
	// (ObjectDescent) so surrounding body text and task checkboxes stay on the exact same
	// visual baseline and line height without lifting inline equations above the baseline.
	ascent := max(float32(10), box.Ascent+1)
	descent := max(float32(2), box.Descent+1)
	totalH := ascent + descent
	if reg != nil {
		reg.setMathMetric(key, inlineMathMetric{ascent: ascent, descent: descent})
	}
	return &richtext.Attachment{
		Width:  w,
		Height: totalH,
		Name:   "$" + trimmed + "$",
		Data:   key,
		Draw: func(pt *ui.Painter, r ui.Rect) {
			if reg != nil {
				reg.setMathRect(key, r)
			}
			if reg != nil && reg.activeMathKey == key {
				pt.Fill(r, design.Alpha(design.ColorBrandAccent(), 0.10), 4)
			}
			ink := theme.Text()
			baselineY := r.Y + ascent
			if diff := r.H - totalH; totalH > 0 && (diff < -0.5 || diff > 0.5) {
				baselineY = r.Y + r.H*(ascent/totalH)
			}
			if box.Width > r.W-4 {
				pt.Clip(r, 0, func() {
					renderers.PaintMathBox(pt, box, r.X+3, baselineY, ink)
				})
			} else {
				dx := r.X + max(float32(3), (r.W-box.Width)/2)
				renderers.PaintMathBox(pt, box, dx, baselineY, ink)
			}
		},
	}
}

type noteLinkRuneRange struct {
	start int
	end   int
	key   string
}

func noteLinkRunKey(r richtext.Run) (string, bool) {
	if strings.HasPrefix(r.Attributes.Link, noteLinkScheme) {
		return strings.TrimPrefix(r.Attributes.Link, noteLinkScheme), true
	}
	if strings.HasPrefix(r.Attributes.Tag, noteLinkTagRes) {
		return strings.TrimPrefix(r.Attributes.Tag, noteLinkTagRes), true
	}
	if strings.HasPrefix(r.Attributes.Tag, noteLinkTagUnres) {
		return strings.TrimPrefix(r.Attributes.Tag, noteLinkTagUnres), true
	}
	return "", false
}

// findNoteLinkRuneRanges returns all noteLink run spans as [start, end) rune offsets within t.
func findNoteLinkRuneRanges(t richtext.Text, reg *inlineRegistry) []noteLinkRuneRange {
	if t.Len() == 0 || reg == nil || len(reg.noteLinks) == 0 {
		return nil
	}
	var ranges []noteLinkRuneRange
	for paraStart, para := range t.Paragraphs() {
		pos := paraStart
		for _, r := range para.Runs {
			rLen := utf8.RuneCountInString(r.Text)
			if rLen == 0 {
				continue
			}
			if key, ok := noteLinkRunKey(r); ok {
				if _, exists := reg.noteLinks[key]; exists {
					ranges = append(ranges, noteLinkRuneRange{
						start: pos,
						end:   pos + rLen,
						key:   key,
					})
				}
			}
			pos += rLen
		}
	}
	return ranges
}

func noteLinkExpectedDisplay(nl InlineNode) string {
	display := noteLinkDisplayLabel(nl.Attrs)
	if display == "" {
		return "Untitled"
	}
	return display
}

// hasModifiedNoteLinkRun reports whether any noteLink run in t no longer matches its exact
// expected display text (e.g. boundary typing inherited link attributes, or a system shortcut
// like Option+Backspace partially deleted characters inside the wikilink).
func hasModifiedNoteLinkRun(t richtext.Text, reg *inlineRegistry) (modified bool, deletedCaretPos int) {
	deletedCaretPos = -1
	if t.Len() == 0 || reg == nil || len(reg.noteLinks) == 0 {
		return false, -1
	}
	for paraStart, para := range t.Paragraphs() {
		pos := paraStart
		for _, r := range para.Runs {
			rLen := utf8.RuneCountInString(r.Text)
			if rLen == 0 {
				continue
			}
			if key, ok := noteLinkRunKey(r); ok {
				if nl, exists := reg.noteLinks[key]; exists {
					expected := noteLinkExpectedDisplay(nl)
					if r.Text != expected {
						modified = true
						if !strings.HasPrefix(r.Text, expected) && !strings.HasSuffix(r.Text, expected) {
							deletedCaretPos = pos
						}
					}
				}
			}
			pos += rLen
		}
	}
	return modified, deletedCaretPos
}

func appendPlainTextInline(out []InlineNode, text string) []InlineNode {
	if text == "" {
		return out
	}
	if n := len(out); n > 0 && out[n-1].Type == "text" && len(out[n-1].Marks) == 0 {
		out[n-1].Text += text
		return out
	}
	return append(out, InlineNode{Type: "text", Text: text})
}

func emitNoteLinkOrSplit(r richtext.Run, nl InlineNode, out []InlineNode) []InlineNode {
	expected := noteLinkExpectedDisplay(nl)
	switch {
	case r.Text == expected:
		return append(out, nl.Clone())
	case strings.HasPrefix(r.Text, expected):
		// User typed directly after the wikilink: preserve the atomic wikilink and peel off
		// the newly typed suffix as regular unstyled text.
		out = append(out, nl.Clone())
		return appendPlainTextInline(out, r.Text[len(expected):])
	case strings.HasSuffix(r.Text, expected):
		// User typed directly before the wikilink: peel off the prefix as regular text.
		out = appendPlainTextInline(out, r.Text[:len(r.Text)-len(expected)])
		return append(out, nl.Clone())
	default:
		// Any character inside the wikilink was deleted or overwritten (e.g. Option+Backspace,
		// Cmd+Backspace, or partial replacement): remove the entire atomic wikilink cleanly.
		return out
	}
}

// RichTextToInlines converts an edited richtext.Text back into lossless Mote ProseMirror InlineNodes.
func RichTextToInlines(t richtext.Text, reg *inlineRegistry) []InlineNode {
	if t.Len() == 0 {
		return nil
	}
	var out []InlineNode
	firstPara := true
	for _, para := range t.Paragraphs() {
		if !firstPara {
			out = append(out, InlineNode{Type: "hardBreak"})
		}
		firstPara = false
		for _, r := range para.Runs {
			if r.Text == "" {
				continue
			}
			if r.Attributes.Attachment != nil {
				if key, ok := r.Attributes.Attachment.Data.(string); ok && reg != nil {
					if im, exists := reg.inlineMaths[key]; exists {
						out = append(out, im.Clone())
						continue
					}
					if uk, exists := reg.unknownNodes[key]; exists {
						out = append(out, uk.Clone())
						continue
					}
				}
				continue
			}
			if key, ok := noteLinkRunKey(r); ok && reg != nil {
				if nl, exists := reg.noteLinks[key]; exists {
					out = emitNoteLinkOrSplit(r, nl, out)
					continue
				}
			}
			marks := richAttrsToMarks(r.Attributes, reg)
			if n := len(out); n > 0 && out[n-1].Type == "text" && marksEqual(out[n-1].Marks, marks) {
				out[n-1].Text += r.Text
				continue
			}
			out = append(out, InlineNode{
				Type:  "text",
				Text:  r.Text,
				Marks: marks,
			})
		}
	}
	return out
}

func marksToRichAttrs(marks []Mark, reg *inlineRegistry) richtext.Attributes {
	var (
		a          richtext.Attributes
		commentIDs []string
	)
	for _, m := range marks {
		switch m.Type {
		case "bold":
			a.Weight = 700
		case "italic":
			a.Italic = true
		case "underline":
			a.Underline = true
		case "strike":
			a.Strikethrough = true
		case "code":
			a.Code = true
		case "link":
			href := attrStr(m.Attrs, "href")
			if href != "" {
				a.Link = href
				if len(m.Attrs) > 1 && reg != nil {
					reg.setLinkExtra(href, cloneAttrMap(m.Attrs))
				}
			}
		case "textStyle":
			if spec := strings.TrimSpace(attrStr(m.Attrs, "color")); spec != "" {
				col := resolveTextColor(spec)
				a.Color = col
				if reg != nil {
					reg.setColorSpec(col, spec)
				}
			}
		case "highlight":
			spec := strings.TrimSpace(attrStr(m.Attrs, "color"))
			if spec == "" {
				spec = "light-yellow"
			}
			col := resolveHighlightColor(spec)
			a.Background = col
			if reg != nil {
				reg.setBgSpec(col, spec)
			}
		case "comment":
			tid := strings.TrimSpace(attrStr(m.Attrs, "threadId"))
			if tid != "" {
				dup := false
				for _, ex := range commentIDs {
					if ex == tid {
						dup = true
						break
					}
				}
				if !dup {
					commentIDs = append(commentIDs, tid)
				}
				if len(m.Attrs) > 1 && reg != nil {
					reg.setCommentExtra(tid, cloneAttrMap(m.Attrs))
				}
			}
		}
	}
	if len(commentIDs) > 0 {
		a.Tag = commentTagPrefix + strings.Join(commentIDs, ",")
	}
	return a
}

func richAttrsToMarks(a richtext.Attributes, reg *inlineRegistry) []Mark {
	var marks []Mark
	if a.Bold() {
		marks = append(marks, Mark{Type: "bold"})
	}
	if a.Italic {
		marks = append(marks, Mark{Type: "italic"})
	}
	if a.Strikethrough {
		marks = append(marks, Mark{Type: "strike"})
	}
	if a.Underline {
		marks = append(marks, Mark{Type: "underline"})
	}
	if a.Code {
		marks = append(marks, Mark{Type: "code"})
	}
	if a.Link != "" && !strings.HasPrefix(a.Link, noteLinkScheme) && !strings.HasPrefix(a.Link, inlineMathScheme) {
		attrs := map[string]any{"href": a.Link}
		if reg != nil {
			if extra, ok := reg.linkExtra[a.Link]; ok {
				attrs = cloneAttrMap(extra)
				attrs["href"] = a.Link
			}
		}
		marks = append(marks, Mark{Type: "link", Attrs: attrs})
	}
	if a.Color.A > 0 {
		spec := canonicalColorSpec(a.Color, reg, false)
		if spec != "" {
			marks = append(marks, Mark{Type: "textStyle", Attrs: map[string]any{"color": spec}})
		}
	}
	if a.Background.A > 0 {
		spec := canonicalColorSpec(a.Background, reg, true)
		if spec != "" {
			marks = append(marks, Mark{Type: "highlight", Attrs: map[string]any{"color": spec}})
		}
	}
	for _, tid := range ParseCommentTagIDs(a.Tag) {
		attrs := map[string]any{"threadId": tid}
		if reg != nil {
			if extra, ok := reg.commentExtra[tid]; ok {
				attrs = cloneAttrMap(extra)
				attrs["threadId"] = tid
			}
		}
		marks = append(marks, Mark{Type: "comment", Attrs: attrs})
	}
	return marks
}

// ParseCommentTagIDs extracts ordered thread IDs from a richtext Tag prefixed with "cm:".
func ParseCommentTagIDs(tag string) []string {
	if !strings.HasPrefix(tag, commentTagPrefix) {
		return nil
	}
	rest := strings.TrimPrefix(tag, commentTagPrefix)
	if rest == "" {
		return nil
	}
	parts := strings.Split(rest, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" {
			continue
		}
		dup := false
		for _, ex := range out {
			if ex == t {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, t)
		}
	}
	return out
}

func appendCommentTag(existingTag, threadID string) string {
	tid := strings.TrimSpace(threadID)
	if tid == "" {
		return existingTag
	}
	if strings.HasPrefix(existingTag, noteLinkTagRes) ||
		strings.HasPrefix(existingTag, noteLinkTagUnres) ||
		strings.HasPrefix(existingTag, inlineMathTag) {
		return existingTag
	}
	ids := ParseCommentTagIDs(existingTag)
	for _, id := range ids {
		if id == tid {
			return commentTagPrefix + strings.Join(ids, ",")
		}
	}
	ids = append(ids, tid)
	return commentTagPrefix + strings.Join(ids, ",")
}

// CommentAmberWashColor returns Mote's signature warm amber/yellow translucent wash for open comments:
// Light mode: rgba(255, 212, 0, 0.18) normal / rgba(255, 212, 0, 0.32) active.
// Dark mode:  rgba(255, 204, 0, 0.22) normal / rgba(255, 204, 0, 0.32) active.
func CommentAmberWashColor(active bool) ui.Color {
	return design.ColorCommentAmberFill(active)
}

// CommentAmberUnderlineColor returns Mote's crisp warm amber bottom underline color.
func CommentAmberUnderlineColor(active bool) ui.Color {
	stroke := design.ColorCommentAmberStroke()
	if active {
		return stroke
	}
	return design.Alpha(stroke, 0.78)
}

// StyleCommentSpan applies Mote's warm amber highlight wash to spans belonging to an OPEN comment thread,
// while leaving resolved or deleted comment spans 100% clean (zero wash, zero underline).
func StyleCommentSpan(tag string, s *ui.Span, isOpen func(threadID string) bool, activeThreadID string) {
	if isOpen == nil {
		return
	}
	ids := ParseCommentTagIDs(tag)
	if len(ids) == 0 {
		return
	}
	anyOpen := false
	isActive := false
	for _, id := range ids {
		if isOpen(id) {
			anyOpen = true
			if activeThreadID != "" && id == activeThreadID {
				isActive = true
			}
		}
	}
	if !anyOpen {
		return
	}
	s.Background = CommentAmberWashColor(isActive)
	s.Radius = 2
}

func canonicalColorSpec(c ui.Color, reg *inlineRegistry, isBg bool) string {
	if reg != nil {
		if isBg {
			if h, ok := reg.bgSpec[c]; ok && h != "" {
				return h
			}
		} else {
			if h, ok := reg.colorSpec[c]; ok && h != "" {
				return h
			}
		}
	}
	if !isBg {
		for _, fc := range theme.FontColors {
			if fc.Name == "" {
				continue
			}
			if col, ok := theme.TextColor(fc.Name); ok && col == c {
				return fmt.Sprintf("#%06x", fc.Hex)
			}
		}
	} else {
		for _, name := range theme.BgColors {
			if name == "" {
				continue
			}
			if col, ok := theme.BgColor(name); ok && col == c {
				return name
			}
		}
	}
	if c.A == 0 {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func resolveTextColor(spec string) ui.Color {
	low := strings.ToLower(strings.TrimSpace(spec))
	if col, ok := theme.TextColor(low); ok {
		return col
	}
	// Map canonical theme.FontColors hexes to their theme.TextColor hue so dark mode auto-lifts cleanly.
	for _, fc := range theme.FontColors {
		if fc.Name == "" {
			continue
		}
		if strings.EqualFold(fmt.Sprintf("#%06x", fc.Hex), low) {
			if col, ok := theme.TextColor(fc.Name); ok {
				return col
			}
		}
	}
	if c, ok := parseHexColor(low); ok {
		return theme.Lift(c, 4.5)
	}
	return theme.Text()
}

func resolveHighlightColor(spec string) ui.Color {
	low := strings.ToLower(strings.TrimSpace(spec))
	if col, ok := theme.BgColor(low); ok {
		return col
	}
	if c, ok := parseHexColor(low); ok {
		if !theme.Dark() {
			return c
		}
		return theme.Mark(c)
	}
	if col, ok := theme.BgColor("light-yellow"); ok {
		return col
	}
	return theme.Selection()
}

func parseHexColor(s string) (ui.Color, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(h) != 3 && len(h) != 6 && len(h) != 8 {
		return ui.Color{}, false
	}
	var vals [8]uint8
	for i := 0; i < len(h); i++ {
		ch := h[i]
		switch {
		case '0' <= ch && ch <= '9':
			vals[i] = ch - '0'
		case 'a' <= ch && ch <= 'f':
			vals[i] = ch - 'a' + 10
		case 'A' <= ch && ch <= 'F':
			vals[i] = ch - 'A' + 10
		default:
			return ui.Color{}, false
		}
	}
	switch len(h) {
	case 3:
		return ui.Color{R: vals[0] * 17, G: vals[1] * 17, B: vals[2] * 17, A: 255}, true
	case 6:
		return ui.Color{R: vals[0]<<4 | vals[1], G: vals[2]<<4 | vals[3], B: vals[4]<<4 | vals[5], A: 255}, true
	default:
		return ui.Color{R: vals[0]<<4 | vals[1], G: vals[2]<<4 | vals[3], B: vals[4]<<4 | vals[5], A: vals[6]<<4 | vals[7]}, true
	}
}

func marksEqual(a, b []Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || string(a[i].RawJSON) != string(b[i].RawJSON) {
			return false
		}
		if len(a[i].Attrs) == 0 && len(b[i].Attrs) == 0 {
			continue
		}
		if len(a[i].Attrs) != len(b[i].Attrs) {
			return false
		}
		for k, v := range a[i].Attrs {
			vb, ok := b[i].Attrs[k]
			if !ok || !attrValuesEqual(v, vb) {
				return false
			}
		}
	}
	return true
}

func attrStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func noteLinkDisplayLabel(attrs map[string]any) string {
	label := strings.TrimSpace(attrStr(attrs, "label"))
	if label == "" {
		label = strings.TrimSpace(attrStr(attrs, "rawTarget"))
	}
	heading := strings.TrimSpace(attrStr(attrs, "heading"))
	if heading != "" {
		return label + " › " + heading
	}
	return label
}

func unresolvedNoteLinkColors() (fg ui.Color, deco ui.Color) {
	link := theme.Link()
	return design.Alpha(link, 0.74), design.Alpha(link, 0.48)
}

// StyleNoteLinkSpan styles a richtext Tag span for Mote clean inline [[wikilink]] / @mention links
// (theme.Link() blue text with reserved leading room for a micro doc/board icon, zero heavy pill fill)
// and suppresses link underlines on inlineMath attachments.
func StyleNoteLinkSpan(tag string, s *ui.Span) {
	switch {
	case strings.HasPrefix(tag, inlineMathTag):
		s.Underline = false
		s.DottedUnderline = false
		s.Color = theme.Text()
		s.Background = ui.Transparent
	case strings.HasPrefix(tag, noteLinkTagRes):
		s.Underline = false
		s.DottedUnderline = false
		s.Color = theme.Link()
		s.Background = ui.Transparent
		s.Radius = 0
		s.PaddingX = 1
		s.PaddingY = 0
		s.PaddingStart = noteLinkIconPadStart
	case strings.HasPrefix(tag, noteLinkTagUnres):
		fg, deco := unresolvedNoteLinkColors()
		s.Underline = false
		s.DottedUnderline = true
		s.DecorationColor = deco
		s.Color = fg
		s.Background = ui.Transparent
		s.Radius = 0
		s.PaddingX = 1
		s.PaddingY = 0
		s.PaddingStart = noteLinkIconPadStart
	}
}

// StyleInlineMathSpan populates ObjectDescent on inlineMath attachment spans from reg so
// NormalizeAttachmentBaselineSpans splits Attachment.Height (= ascent + descent) into pure
// baseline-above ObjectHeight (= ascent) and baseline-below ObjectDescent (= descent).
func StyleInlineMathSpan(tag string, s *ui.Span, reg *inlineRegistry) {
	if reg == nil || !strings.HasPrefix(tag, inlineMathTag) {
		return
	}
	key := strings.TrimPrefix(tag, inlineMathTag)
	if m, ok := reg.mathMetrics[key]; ok && m.descent > 0 {
		s.ObjectDescent = m.descent
	}
}

// NormalizeAttachmentBaselineSpans splits mygo/ui/richtext's default Attachment span metrics
// (where Attachment.Height is assigned to ObjectHeight above the baseline) into true
// ascent/descent pairs whenever ObjectDescent has been populated by StyleInlineMathSpan.
func NormalizeAttachmentBaselineSpans(spans []ui.Span) []ui.Span {
	for i := range spans {
		sp := &spans[i]
		if sp.ObjectWidth <= 0 || sp.ObjectDescent <= 0 {
			continue
		}
		if sp.ObjectDescent < sp.ObjectHeight {
			sp.ObjectHeight -= sp.ObjectDescent
		} else {
			d := sp.ObjectHeight * 0.25
			sp.ObjectHeight -= d
			sp.ObjectDescent = d
		}
	}
	return spans
}

// --- Markdown Instant Shortcuts ---

var (
	inlineCurrencyRe = regexp.MustCompile(`^\d+(?:,\d{3})*(?:\.\d+)?$`)
)

var (
	shortcutHeadingKinds       = [7]string{"", "h1", "h2", "h3", "h4", "h5", "h6"}
	shortcutToggleHeadingKinds = [5]string{"", "toggleH1", "toggleH2", "toggleH3", "toggleH4"}
)

func isShortcutCodeLangByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '_' || c == '+' || c == '#' || c == '.' || c == '-'
}

func isShortcutASCIIWhite(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func matchTrimmedMarkdownShortcut(trimmed string) MarkdownShortcutResult {
	if len(trimmed) < 2 {
		return MarkdownShortcutResult{}
	}
	switch trimmed[0] {
	case '`':
		if len(trimmed) >= 3 && trimmed[1] == '`' && trimmed[2] == '`' {
			lang := trimmed[3:]
			for i := 0; i < len(lang); i++ {
				if !isShortcutCodeLangByte(lang[i]) {
					return MarkdownShortcutResult{}
				}
			}
			return MarkdownShortcutResult{
				Matched:          true,
				TargetKind:       "codeBlock",
				Language:         tiptap.NormalizeCodeLanguage(lang),
				LanguageExplicit: lang != "",
			}
		}
	case '-':
		if trimmed == "---" {
			return MarkdownShortcutResult{Matched: true, TargetKind: "horizontalRule"}
		}
	case '*':
		if trimmed == "***" {
			return MarkdownShortcutResult{Matched: true, TargetKind: "horizontalRule"}
		}
	case '$':
		if trimmed == "$$" {
			return MarkdownShortcutResult{Matched: true, TargetKind: "blockMath"}
		}
	}
	return MarkdownShortcutResult{}
}

// MarkdownShortcutResult describes an instant Markdown block conversion triggered by user input.
type MarkdownShortcutResult struct {
	Matched          bool
	TargetKind       string // "h1".."h6", "toggleH1".."toggleH4", "blockquote", "bulletList", "orderedList", "taskList", "codeBlock", "horizontalRule", "blockMath"
	Remaining        string
	Language         string
	LanguageExplicit bool
	StartNum         int
	Checked          bool
}

// DetectMarkdownBlockShortcut checks whether a paragraph's line-start text matches one of
// Mote's instant Markdown shortcuts (# .. ######, ># .. >####, > , - / * , 1. , [] , ```lang, ---, $$).
func DetectMarkdownBlockShortcut(line string) MarkdownShortcutResult {
	if len(line) < 2 {
		return MarkdownShortcutResult{}
	}
	switch line[0] {
	case '>':
		if line[1] == ' ' {
			return MarkdownShortcutResult{
				Matched:    true,
				TargetKind: "blockquote",
				Remaining:  line[2:],
			}
		}
		if line[1] == '#' {
			lvl := 0
			for 1+lvl < len(line) && line[1+lvl] == '#' && lvl < 4 {
				lvl++
			}
			if lvl >= 1 && 1+lvl < len(line) && line[1+lvl] == ' ' {
				return MarkdownShortcutResult{
					Matched:    true,
					TargetKind: shortcutToggleHeadingKinds[lvl],
					Remaining:  line[2+lvl:],
				}
			}
		}
		return MarkdownShortcutResult{}
	case '#':
		lvl := 0
		for lvl < len(line) && line[lvl] == '#' && lvl < 6 {
			lvl++
		}
		if lvl >= 1 && lvl < len(line) && line[lvl] == ' ' {
			return MarkdownShortcutResult{
				Matched:    true,
				TargetKind: shortcutHeadingKinds[lvl],
				Remaining:  line[lvl+1:],
			}
		}
		return MarkdownShortcutResult{}
	case '[':
		switch {
		case strings.HasPrefix(line, "[] "):
			return MarkdownShortcutResult{Matched: true, TargetKind: "taskList", Remaining: line[3:], Checked: false}
		case strings.HasPrefix(line, "[ ] "):
			return MarkdownShortcutResult{Matched: true, TargetKind: "taskList", Remaining: line[4:], Checked: false}
		case strings.HasPrefix(line, "[x] "), strings.HasPrefix(line, "[X] "):
			return MarkdownShortcutResult{Matched: true, TargetKind: "taskList", Remaining: line[4:], Checked: true}
		}
		return MarkdownShortcutResult{}
	case '-':
		switch {
		case line[1] == ' ':
			if strings.HasPrefix(line, "- [ ] ") {
				return MarkdownShortcutResult{Matched: true, TargetKind: "taskList", Remaining: line[6:], Checked: false}
			}
			if strings.HasPrefix(line, "- [x] ") || strings.HasPrefix(line, "- [X] ") {
				return MarkdownShortcutResult{Matched: true, TargetKind: "taskList", Remaining: line[6:], Checked: true}
			}
			return MarkdownShortcutResult{Matched: true, TargetKind: "bulletList", Remaining: line[2:]}
		case line[1] == '-':
			return matchTrimmedMarkdownShortcut(strings.TrimSpace(line))
		}
		return MarkdownShortcutResult{}
	case '*':
		if line[1] == ' ' {
			return MarkdownShortcutResult{Matched: true, TargetKind: "bulletList", Remaining: line[2:]}
		}
		if line[1] == '*' {
			return matchTrimmedMarkdownShortcut(strings.TrimSpace(line))
		}
		return MarkdownShortcutResult{}
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		i := 1
		for i < len(line) && line[i] >= '0' && line[i] <= '9' {
			i++
		}
		if i+1 < len(line) && line[i] == '.' && isShortcutASCIIWhite(line[i+1]) {
			j := i + 1
			for j < len(line) && isShortcutASCIIWhite(line[j]) {
				j++
			}
			start, err := strconv.Atoi(line[:i])
			if err != nil || start < 1 {
				start = 1
			}
			return MarkdownShortcutResult{
				Matched:    true,
				TargetKind: "orderedList",
				StartNum:   start,
				Remaining:  line[j:],
			}
		}
		return MarkdownShortcutResult{}
	case '`', '$':
		return matchTrimmedMarkdownShortcut(strings.TrimSpace(line))
	case ' ', '\t', '\r', '\n', '\f', '\v':
		return matchTrimmedMarkdownShortcut(strings.TrimSpace(line))
	default:
		if line[0] >= 0x80 {
			if r, _ := utf8.DecodeRuneInString(line); unicode.IsSpace(r) {
				return matchTrimmedMarkdownShortcut(strings.TrimSpace(line))
			}
		}
		return MarkdownShortcutResult{}
	}
}

// ConvertInlineMathShortcut scans inlines for completed $latex$ spans (avoiding $$ and pure currency $100)
// and converts them into inlineMath InlineNodes.
func ConvertInlineMathShortcut(inlines []InlineNode) ([]InlineNode, bool) {
	hasDollar := false
	for _, in := range inlines {
		if in.Type == "text" && strings.IndexByte(in.Text, '$') >= 0 && !hasCodeMark(in.Marks) {
			hasDollar = true
			break
		}
	}
	if !hasDollar {
		return inlines, false
	}
	changed := false
	var out []InlineNode
	for idx, in := range inlines {
		if in.Type != "text" || strings.IndexByte(in.Text, '$') < 0 || hasCodeMark(in.Marks) {
			if changed {
				out = append(out, in)
			}
			continue
		}
		parts, did := splitInlineMathText(in.Text, in.Marks)
		if did {
			if !changed {
				changed = true
				out = make([]InlineNode, 0, len(inlines)+len(parts))
				out = append(out, inlines[:idx]...)
			}
			out = append(out, parts...)
		} else if changed {
			out = append(out, in)
		}
	}
	if !changed {
		return inlines, false
	}
	return out, true
}

func hasCodeMark(marks []Mark) bool {
	for _, m := range marks {
		if m.Type == "code" {
			return true
		}
	}
	return false
}

func splitInlineMathText(s string, marks []Mark) ([]InlineNode, bool) {
	var out []InlineNode
	changed := false
	n := len(s)
	last := 0
	for i := 0; i < n; i++ {
		if s[i] != '$' {
			continue
		}
		if i > 0 && (s[i-1] == '\\' || isASCIIWordByte(s[i-1])) {
			continue
		}
		if i+1 >= n || s[i+1] == '$' || isInlineMDSpaceByte(s[i+1]) {
			continue
		}
		closeIdx := -1
		for j := i + 1; j < n; j++ {
			if s[j] == '\n' || s[j] == '\r' {
				break
			}
			if s[j] == '\\' {
				j++
				continue
			}
			if s[j] == '$' {
				if j > i+1 && !isInlineMDSpaceByte(s[j-1]) &&
					(j+1 >= n || (s[j+1] != '$' && !isASCIIWordByte(s[j+1]) && s[j+1] != '{')) {
					closeIdx = j
				}
				break
			}
		}
		if closeIdx <= i+1 {
			continue
		}
		inner := s[i+1 : closeIdx]
		if inlineCurrencyRe.MatchString(inner) {
			continue
		}
		if i > last {
			out = append(out, InlineNode{Type: "text", Text: s[last:i], Marks: cloneMarks(marks)})
		}
		out = append(out, InlineNode{
			Type:  "inlineMath",
			Attrs: map[string]any{"latex": inner},
		})
		changed = true
		i = closeIdx
		last = closeIdx + 1
	}
	if !changed {
		return nil, false
	}
	if last < n {
		out = append(out, InlineNode{Type: "text", Text: s[last:], Marks: cloneMarks(marks)})
	}
	return out, true
}

// hasStyledRichClipboard reports whether a mygo/ui/richtext clipboard payload carries
// any inline formatting attributes or attachments (bold, color, highlight, link, math, etc.).
func hasStyledRichClipboard(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	var rt richtext.Text
	if err := json.Unmarshal(raw, &rt); err != nil {
		return false
	}
	for _, para := range rt.Paragraphs() {
		for _, r := range para.Runs {
			if r.Attributes != (richtext.Attributes{}) {
				return true
			}
		}
	}
	return false
}

func cloneMarks(ms []Mark) []Mark {
	if len(ms) == 0 {
		return nil
	}
	out := make([]Mark, len(ms))
	for i, m := range ms {
		out[i] = m.Clone()
	}
	return out
}

func hasMarkType(marks []Mark, typ string) bool {
	for _, m := range marks {
		if m.Type == typ {
			return true
		}
	}
	return false
}

func inlineRichRuneLen(in InlineNode) int {
	switch in.Type {
	case "text":
		return utf8.RuneCountInString(in.Text)
	case "hardBreak":
		return 1
	case "noteLink":
		display := noteLinkDisplayLabel(in.Attrs)
		if display == "" {
			display = "Untitled"
		}
		return utf8.RuneCountInString(display)
	case "inlineMath":
		return 1
	default:
		if len(in.RawJSON) > 0 {
			return 1
		}
		return 0
	}
}

type inlineDelimMatch struct {
	openByte   int
	openBytes  int
	closeByte  int
	closeBytes int
	markType   string
}

func isInlineMDSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func findFirstInlineMarkdownMatch(s string, marks []Mark) (inlineDelimMatch, bool) {
	if hasMarkType(marks, "code") {
		return inlineDelimMatch{}, false
	}
	isLink := hasMarkType(marks, "link")
	n := len(s)
	for i := 0; i < n; i++ {
		// 1. Inline code: `code` (strictly single backtick so ``` code fence is never intercepted)
		if s[i] == '`' && (i == 0 || (s[i-1] != '`' && s[i-1] != '\\')) && i+1 < n && s[i+1] != '`' && s[i+1] != '\n' {
			for j := i + 1; j < n; j++ {
				if s[j] == '\n' {
					break
				}
				if s[j] == '`' {
					if s[j-1] != '`' && (j+1 >= n || s[j+1] != '`') && j > i+1 {
						return inlineDelimMatch{
							openByte:   i,
							openBytes:  1,
							closeByte:  j,
							closeBytes: 1,
							markType:   "code",
						}, true
					}
					break
				}
			}
		}

		if isLink {
			continue
		}

		// 2. Bold: **text**
		if !hasMarkType(marks, "bold") && i+2 < n && s[i] == '*' && s[i+1] == '*' &&
			(i == 0 || (s[i-1] != '*' && s[i-1] != '\\')) &&
			s[i+2] != '*' && !isInlineMDSpaceByte(s[i+2]) {
			for j := i + 3; j+1 < n; j++ {
				if s[j] == '\n' {
					break
				}
				if s[j] == '*' && s[j+1] == '*' {
					if !isInlineMDSpaceByte(s[j-1]) && s[j-1] != '\\' && s[j-1] != '*' && (j+2 >= n || s[j+2] != '*') {
						return inlineDelimMatch{
							openByte:   i,
							openBytes:  2,
							closeByte:  j,
							closeBytes: 2,
							markType:   "bold",
						}, true
					}
					break
				}
			}
		}

		// 3. Bold: __text__
		if !hasMarkType(marks, "bold") && i+2 < n && s[i] == '_' && s[i+1] == '_' &&
			(i == 0 || (s[i-1] != '_' && s[i-1] != '\\' && !isASCIIWordByte(s[i-1]))) &&
			s[i+2] != '_' && !isInlineMDSpaceByte(s[i+2]) {
			for j := i + 3; j+1 < n; j++ {
				if s[j] == '\n' {
					break
				}
				if s[j] == '_' && s[j+1] == '_' {
					if !isInlineMDSpaceByte(s[j-1]) && s[j-1] != '\\' && s[j-1] != '_' &&
						(j+2 >= n || (s[j+2] != '_' && !isASCIIWordByte(s[j+2]))) {
						return inlineDelimMatch{
							openByte:   i,
							openBytes:  2,
							closeByte:  j,
							closeBytes: 2,
							markType:   "bold",
						}, true
					}
					break
				}
			}
		}

		// 4. Strikethrough: ~~text~~
		if !hasMarkType(marks, "strike") && i+2 < n && s[i] == '~' && s[i+1] == '~' &&
			(i == 0 || (s[i-1] != '~' && s[i-1] != '\\')) &&
			s[i+2] != '~' && !isInlineMDSpaceByte(s[i+2]) {
			for j := i + 3; j+1 < n; j++ {
				if s[j] == '\n' {
					break
				}
				if s[j] == '~' && s[j+1] == '~' {
					if !isInlineMDSpaceByte(s[j-1]) && s[j-1] != '\\' && s[j-1] != '~' && (j+2 >= n || s[j+2] != '~') {
						return inlineDelimMatch{
							openByte:   i,
							openBytes:  2,
							closeByte:  j,
							closeBytes: 2,
							markType:   "strike",
						}, true
					}
					break
				}
			}
		}

		// 5. Italic: *text* (strictly single '*', NOT preceded or followed by '*', so '**bold*' never misfires!)
		if !hasMarkType(marks, "italic") && s[i] == '*' &&
			(i == 0 || (s[i-1] != '*' && s[i-1] != '\\')) &&
			i+1 < n && s[i+1] != '*' && !isInlineMDSpaceByte(s[i+1]) {
			for j := i + 2; j < n; j++ {
				if s[j] == '\n' {
					break
				}
				if s[j] == '*' {
					if j+1 < n && s[j+1] == '*' {
						break
					}
					if !isInlineMDSpaceByte(s[j-1]) && s[j-1] != '\\' && s[j-1] != '*' {
						return inlineDelimMatch{
							openByte:   i,
							openBytes:  1,
							closeByte:  j,
							closeBytes: 1,
							markType:   "italic",
						}, true
					}
					break
				}
			}
		}
	}
	return inlineDelimMatch{}, false
}

// ConvertInlineMarkdownShortcut detects completed live inline Markdown delimiters (**bold**, __bold__,
// *italic*, `code`, ~~strike~~) outside existing code marks, strips the delimiters, applies the mark,
// computes the adjusted caret offset right after the formatted text, and returns baseMarks so typing
// attributes after the closing delimiter do not inherit the closed mark.
func hasInlineMDTriggerByte(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '`', '*', '_', '~':
			return true
		}
	}
	return false
}

func byteBeforeRuneOffsetIs(s string, rLen, runeOffset int, target byte) bool {
	if runeOffset <= 0 || runeOffset > rLen {
		return false
	}
	if rLen == len(s) {
		return s[runeOffset-1] == target
	}
	byteIdx := 0
	for r := 0; r < runeOffset-1 && byteIdx < len(s); r++ {
		if s[byteIdx] < utf8.RuneSelf {
			byteIdx++
		} else {
			_, sz := utf8.DecodeRuneInString(s[byteIdx:])
			byteIdx += sz
		}
	}
	return byteIdx < len(s) && s[byteIdx] == target
}

func ConvertInlineMarkdownShortcut(inlines []InlineNode, caret int) (out []InlineNode, newCaret int, baseMarks []Mark, changed bool) {
	newCaret = caret
	hasTrigger := false
	for _, in := range inlines {
		if in.Type == "text" && hasInlineMDTriggerByte(in.Text) && !hasCodeMark(in.Marks) {
			hasTrigger = true
			break
		}
	}
	if !hasTrigger {
		return inlines, caret, nil, false
	}
	runeBase := 0
	for idx, in := range inlines {
		rLen := inlineRichRuneLen(in)
		if in.Type != "text" || !hasInlineMDTriggerByte(in.Text) || hasCodeMark(in.Marks) {
			runeBase += rLen
			continue
		}
		m, ok := findFirstInlineMarkdownMatch(in.Text, in.Marks)
		if !ok {
			runeBase += rLen
			continue
		}

		prefix := in.Text[:m.openByte]
		inner := in.Text[m.openByte+m.openBytes : m.closeByte]
		suffix := in.Text[m.closeByte+m.closeBytes:]

		openStartRune := runeBase + utf8.RuneCountInString(prefix)
		openRunes := m.openBytes // ASCII delimiters ('*', '_', '`', '~') are 1 byte per rune
		innerRunes := utf8.RuneCountInString(inner)
		closeRunes := m.closeBytes
		closeEndRune := openStartRune + openRunes + innerRunes + closeRunes

		switch {
		case caret <= openStartRune:
			newCaret = caret
		case caret <= openStartRune+openRunes:
			newCaret = openStartRune
		case caret <= openStartRune+openRunes+innerRunes:
			newCaret = caret - openRunes
		case caret <= closeEndRune:
			newCaret = openStartRune + innerRunes
		default:
			newCaret = caret - openRunes - closeRunes
		}

		baseMarks = cloneMarks(in.Marks)
		innerMarks := append(cloneMarks(in.Marks), Mark{Type: m.markType})

		out = make([]InlineNode, 0, len(inlines)+2)
		out = append(out, inlines[:idx]...)
		appendTextNode := func(txt string, ms []Mark) {
			if txt == "" {
				return
			}
			if n := len(out); n > 0 && out[n-1].Type == "text" && marksEqual(out[n-1].Marks, ms) {
				out[n-1].Text += txt
				return
			}
			out = append(out, InlineNode{Type: "text", Text: txt, Marks: ms})
		}
		appendTextNode(prefix, cloneMarks(in.Marks))
		appendTextNode(inner, innerMarks)
		appendTextNode(suffix, cloneMarks(in.Marks))
		for _, tail := range inlines[idx+1:] {
			if tail.Type == "text" && len(out) > 0 && out[len(out)-1].Type == "text" && marksEqual(out[len(out)-1].Marks, tail.Marks) {
				out[len(out)-1].Text += tail.Text
				continue
			}
			out = append(out, tail)
		}
		return out, newCaret, baseMarks, true
	}
	return inlines, caret, nil, false
}

// ConvertInlineLinkShortcut converts a newly closed Markdown link `[label](https://...)`
// right before caret (excluding `![alt](src)` image syntax and code-marked runs) into a
// formatted link InlineNode, returning baseMarks so subsequent typing stays unlinked.
func ConvertInlineLinkShortcut(inlines []InlineNode, caret int) (out []InlineNode, newCaret int, baseMarks []Mark, changed bool) {
	newCaret = caret
	if caret < 6 {
		return inlines, caret, nil, false
	}
	hasCloseParen := false
	for _, in := range inlines {
		if in.Type == "text" && len(in.Text) >= 6 && strings.IndexByte(in.Text, ')') >= 0 && !hasCodeMark(in.Marks) && !hasLinkMark(in.Marks) {
			hasCloseParen = true
			break
		}
	}
	if !hasCloseParen {
		return inlines, caret, nil, false
	}
	runeBase := 0
	for idx, in := range inlines {
		rLen := inlineRichRuneLen(in)
		if in.Type != "text" || hasCodeMark(in.Marks) || hasLinkMark(in.Marks) {
			runeBase += rLen
			continue
		}
		if caret <= runeBase || caret > runeBase+rLen {
			runeBase += rLen
			continue
		}
		localCaret := caret - runeBase
		if localCaret < 6 || !byteBeforeRuneOffsetIs(in.Text, rLen, localCaret, ')') {
			return inlines, caret, nil, false
		}
		runes := []rune(in.Text)
		if localCaret > len(runes) || runes[localCaret-1] != ')' {
			return inlines, caret, nil, false
		}
		// Scan backwards from localCaret-1 for matching "](" and then "[".
		midIdx := -1
		for i := localCaret - 2; i >= 1; i-- {
			if runes[i] == '(' && runes[i-1] == ']' {
				midIdx = i - 1
				break
			}
			if runes[i] == '\n' || runes[i] == ' ' || runes[i] == '\t' || runes[i] == ')' {
				break
			}
		}
		if midIdx < 2 {
			runeBase += rLen
			continue
		}
		openIdx := -1
		for i := midIdx - 1; i >= 0; i-- {
			if runes[i] == '[' {
				openIdx = i
				break
			}
			if runes[i] == '\n' || runes[i] == ']' {
				break
			}
		}
		if openIdx < 0 || (openIdx > 0 && runes[openIdx-1] == '!') {
			runeBase += rLen
			continue
		}
		label := string(runes[openIdx+1 : midIdx])
		rawURL := strings.TrimSpace(string(runes[midIdx+2 : localCaret-1]))
		if strings.TrimSpace(label) == "" || rawURL == "" || !looksLikeLinkURL(rawURL) {
			runeBase += rLen
			continue
		}

		prefix := string(runes[:openIdx])
		suffix := string(runes[localCaret:])
		baseMarks = cloneMarks(in.Marks)
		linkMarks := setLinkMark(cloneMarks(in.Marks), rawURL)

		out = make([]InlineNode, 0, len(inlines)+2)
		out = append(out, inlines[:idx]...)
		appendNode := func(txt string, ms []Mark) {
			if txt == "" {
				return
			}
			if n := len(out); n > 0 && out[n-1].Type == "text" && marksEqual(out[n-1].Marks, ms) {
				out[n-1].Text += txt
				return
			}
			out = append(out, InlineNode{Type: "text", Text: txt, Marks: ms})
		}
		appendNode(prefix, cloneMarks(in.Marks))
		appendNode(label, linkMarks)
		appendNode(suffix, cloneMarks(in.Marks))
		for _, tail := range inlines[idx+1:] {
			if tail.Type == "text" && len(out) > 0 && out[len(out)-1].Type == "text" && marksEqual(out[len(out)-1].Marks, tail.Marks) {
				out[len(out)-1].Text += tail.Text
				continue
			}
			out = append(out, tail)
		}
		newCaret = runeBase + openIdx + utf8.RuneCountInString(label)
		return out, newCaret, baseMarks, true
	}
	return inlines, caret, nil, false
}

func hasLinkMark(ms []Mark) bool {
	for _, m := range ms {
		if m.Type == "link" {
			return true
		}
	}
	return false
}

func setLinkMark(ms []Mark, href string) []Mark {
	out := make([]Mark, 0, len(ms)+1)
	for _, m := range ms {
		if m.Type == "link" {
			continue
		}
		out = append(out, m)
	}
	out = append(out, Mark{Type: "link", Attrs: map[string]any{"href": href}})
	return out
}

// closedWikilinkMatch describes a freshly closed `[[Target]]` / `[[Target#Heading]]` / `[[Target|Alias]]`
// sequence ending right at caret inside a non-code text inline node.
type closedWikilinkMatch struct {
	startRune int
	endRune   int
	target    string
	heading   string
	alias     string
}

func findClosedWikilinkAtCaret(inlines []InlineNode, caret int) (closedWikilinkMatch, bool) {
	runeBase := 0
	for _, in := range inlines {
		rLen := inlineRichRuneLen(in)
		if in.Type != "text" || hasCodeMark(in.Marks) {
			runeBase += rLen
			continue
		}
		if caret <= runeBase || caret > runeBase+rLen {
			runeBase += rLen
			continue
		}
		localCaret := caret - runeBase
		runes := []rune(in.Text)
		if localCaret < 5 || localCaret > len(runes) || runes[localCaret-1] != ']' || runes[localCaret-2] != ']' {
			return closedWikilinkMatch{}, false
		}
		openIdx := -1
		for i := localCaret - 3; i >= 1; i-- {
			if runes[i] == '[' && runes[i-1] == '[' {
				openIdx = i - 1
				break
			}
			if runes[i] == '\n' || runes[i] == ']' {
				return closedWikilinkMatch{}, false
			}
		}
		if openIdx < 0 || (openIdx > 0 && runes[openIdx-1] == '!') {
			return closedWikilinkMatch{}, false
		}
		inner := strings.TrimSpace(string(runes[openIdx+2 : localCaret-2]))
		if inner == "" || strings.ContainsAny(inner, "[]\n") {
			return closedWikilinkMatch{}, false
		}
		targetPart := inner
		alias := ""
		if pipeIdx := strings.IndexByte(inner, '|'); pipeIdx >= 0 {
			targetPart = strings.TrimSpace(inner[:pipeIdx])
			alias = strings.TrimSpace(inner[pipeIdx+1:])
		}
		target := targetPart
		heading := ""
		if hashIdx := strings.IndexByte(targetPart, '#'); hashIdx >= 0 {
			target = strings.TrimSpace(targetPart[:hashIdx])
			heading = strings.TrimSpace(targetPart[hashIdx+1:])
		}
		if target == "" {
			return closedWikilinkMatch{}, false
		}
		return closedWikilinkMatch{
			startRune: runeBase + openIdx,
			endRune:   runeBase + localCaret,
			target:    target,
			heading:   heading,
			alias:     alias,
		}, true
	}
	return closedWikilinkMatch{}, false
}

// --- Trigger detection for "/", "[[", and "@" ---

// MenuTriggerKind identifies an inline completion trigger at the caret.
type MenuTriggerKind uint8

const (
	TriggerNone MenuTriggerKind = iota
	TriggerSlash
	TriggerWikilink
	TriggerMention
)

// TriggerMatch locates a completion trigger right before the caret (rune offsets).
type TriggerMatch struct {
	Kind        MenuTriggerKind
	StartRune   int
	EndRune     int
	Query       string
	NotePart    string
	HeadingPart string
	HasHeading  bool
}

// DetectInlineTrigger examines plain text before caretRune for active "/", "[[", or "@" triggers.
// "@" includes email protection so "alice@example.com" does NOT pop up the mention menu.
func DetectInlineTrigger(plain string, caretRune int) TriggerMatch {
	runes := []rune(plain)
	if caretRune <= 0 || caretRune > len(runes) {
		return TriggerMatch{}
	}
	before := runes[:caretRune]
	lineStart := 0
	for i := len(before) - 1; i >= 0; i-- {
		if before[i] == '\n' {
			lineStart = i + 1
			break
		}
	}
	line := before[lineStart:]

	// 1. Check "[[" wikilink trigger.
	for i := len(line) - 1; i >= 1; i-- {
		if line[i] == ']' && i > 0 && line[i-1] == ']' {
			break
		}
		if line[i] == '[' && line[i-1] == '[' {
			if i-1 > 0 && line[i-2] == '!' {
				break
			}
			q := string(line[i+1:])
			if !strings.ContainsAny(q, "[]\n\r") {
				m := TriggerMatch{
					Kind:      TriggerWikilink,
					StartRune: lineStart + i - 1,
					EndRune:   caretRune,
					Query:     q,
				}
				if noteP, headP, ok := strings.Cut(q, "#"); ok {
					m.HasHeading = true
					m.NotePart = strings.TrimSpace(noteP)
					m.HeadingPart = strings.TrimSpace(headP)
				} else {
					m.NotePart = q
				}
				return m
			}
			break
		}
	}

	// 2. Check "@" mention trigger with email protection.
	for i := len(line) - 1; i >= 0; i-- {
		r := line[i]
		if unicode.IsSpace(r) {
			break
		}
		if r == '@' {
			if i > 0 && isEmailLocalChar(line[i-1]) {
				break
			}
			q := string(line[i+1:])
			m := TriggerMatch{
				Kind:      TriggerMention,
				StartRune: lineStart + i,
				EndRune:   caretRune,
				Query:     q,
			}
			if noteP, headP, ok := strings.Cut(q, "#"); ok {
				m.HasHeading = true
				m.NotePart = strings.TrimSpace(noteP)
				m.HeadingPart = strings.TrimSpace(headP)
			} else {
				m.NotePart = q
			}
			return m
		}
	}

	// 3. Check "/" slash command trigger (at line start or after whitespace, single token).
	for i := len(line) - 1; i >= 0; i-- {
		r := line[i]
		if unicode.IsSpace(r) {
			break
		}
		if r == '/' || r == '／' {
			if i == 0 || unicode.IsSpace(line[i-1]) {
				return TriggerMatch{
					Kind:      TriggerSlash,
					StartRune: lineStart + i,
					EndRune:   caretRune,
					Query:     string(line[i+1:]),
				}
			}
			break
		}
	}

	return TriggerMatch{}
}

func isEmailLocalChar(r rune) bool {
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
		return true
	}
	switch r {
	case '.', '_', '%', '+', '-':
		return true
	}
	return false
}

// HighlightSpansForMatches splits spans across find-match rune ranges [Start, End) and applies
// OKLab-adapted Mote search highlights from internal/theme.
func HighlightSpansForMatches(spans []ui.Span, paraStartRune int, matches []FindMatch, activeMatchIdx int) []ui.Span {
	if len(matches) == 0 || len(spans) == 0 {
		return spans
	}
	normalBg, okN := theme.BgColor("light-yellow")
	if !okN {
		normalBg = theme.Selection()
	}
	activeBg, okA := theme.BgColor("orange")
	if !okA {
		activeBg = theme.Selection()
	}

	var out []ui.Span
	cursor := paraStartRune
	for _, sp := range spans {
		runes := []rune(sp.Text)
		n := len(runes)
		spanStart := cursor
		spanEnd := cursor + n
		cursor = spanEnd

		type seg struct {
			a, b   int
			active bool
		}
		var hits []seg
		for _, m := range matches {
			if m.EndRune <= spanStart || m.StartRune >= spanEnd {
				continue
			}
			a := max(m.StartRune, spanStart) - spanStart
			b := min(m.EndRune, spanEnd) - spanStart
			if a < b {
				hits = append(hits, seg{a: a, b: b, active: m.GlobalIndex == activeMatchIdx})
			}
		}
		if len(hits) == 0 {
			out = append(out, sp)
			continue
		}
		pos := 0
		for _, h := range hits {
			if h.a > pos {
				piece := sp
				piece.Text = string(runes[pos:h.a])
				out = append(out, piece)
			}
			if h.b > h.a {
				piece := sp
				piece.Text = string(runes[max(pos, h.a):h.b])
				if h.active {
					piece.Background = activeBg
				} else {
					piece.Background = normalBg
				}
				piece.Radius = 3
				out = append(out, piece)
			}
			if h.b > pos {
				pos = h.b
			}
		}
		if pos < n {
			piece := sp
			piece.Text = string(runes[pos:])
			out = append(out, piece)
		}
	}
	return out
}

// StyleTemplateMentionSpans splits eligible text spans around natural template date/time
// mention tokens (@Today, @Now, @Time, @Weekday, @Tomorrow, @Yesterday, etc.) and styles each
// token as a subtle brand-accent pill. Inline code spans and attachment/noteLink spans are left untouched.
func StyleTemplateMentionSpans(spans []ui.Span) []ui.Span {
	if len(spans) == 0 {
		return spans
	}
	accent := design.ColorBrandAccent()
	accentSoft := design.ColorBrandAccentSoft()
	codeFont := theme.MonoFamily()
	codeBg := theme.CodeChip()

	var out []ui.Span
	changed := false
	for _, sp := range spans {
		isCode := (codeFont != "" && sp.Font == codeFont) ||
			strings.Contains(strings.ToLower(sp.Font), "mono") ||
			(codeBg.A > 0 && sp.Background == codeBg)
		if isCode || sp.ObjectWidth > 0 || sp.PaddingStart > 0 || sp.Text == "" || !strings.ContainsRune(sp.Text, '@') {
			out = append(out, sp)
			continue
		}
		ranges := tiptap.FindTemplateMentionByteRanges(sp.Text)
		if len(ranges) == 0 {
			out = append(out, sp)
			continue
		}
		changed = true
		pos := 0
		for _, rg := range ranges {
			if rg[0] > pos {
				piece := sp
				piece.Text = sp.Text[pos:rg[0]]
				out = append(out, piece)
			}
			piece := sp
			piece.Text = sp.Text[rg[0]:rg[1]]
			piece.Color = accent
			piece.Background = accentSoft
			piece.Radius = 4
			piece.PaddingX = 2
			out = append(out, piece)
			pos = rg[1]
		}
		if pos < len(sp.Text) {
			piece := sp
			piece.Text = sp.Text[pos:]
			out = append(out, piece)
		}
	}
	if !changed {
		return spans
	}
	return out
}
