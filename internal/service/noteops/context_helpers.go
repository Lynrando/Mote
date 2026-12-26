package noteops

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
)

// NoteHeading represents one ATX heading entry in a note outline.
type NoteHeading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
}

// ExtractMarkdownHeadings parses ATX headings (# .. ######) outside fenced code blocks.
func ExtractMarkdownHeadings(md string) []NoteHeading {
	lines := strings.Split(md, "\n")
	var headings []NoteHeading
	inFence := false
	fenceChar := byte(0)

	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if isFenceLine(trimmed, &inFence, &fenceChar) {
			continue
		}
		if inFence {
			continue
		}
		if lvl, text, ok := parseATXHeading(trimmed); ok {
			headings = append(headings, NoteHeading{Level: lvl, Text: text})
		}
	}
	return headings
}

// SliceMarkdownSection extracts the section starting at the first heading matching headingQuery
// (exact case-insensitive match preferred over substring match) up to the next heading of equal or
// higher level (smaller or equal # count).
func SliceMarkdownSection(md string, headingQuery string) (section string, matchedHeading string, found bool) {
	needle := strings.ToLower(strings.TrimSpace(strings.TrimLeft(headingQuery, "# ")))
	if needle == "" {
		return "", "", false
	}

	lines := strings.Split(md, "\n")
	type headingPos struct {
		lineIdx int
		level   int
		text    string
	}
	var positions []headingPos
	inFence := false
	fenceChar := byte(0)

	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if isFenceLine(trimmed, &inFence, &fenceChar) {
			continue
		}
		if inFence {
			continue
		}
		if lvl, text, ok := parseATXHeading(trimmed); ok {
			positions = append(positions, headingPos{lineIdx: i, level: lvl, text: text})
		}
	}
	if len(positions) == 0 {
		return "", "", false
	}

	matchIdx := -1
	for i, hp := range positions {
		if strings.ToLower(hp.text) == needle {
			matchIdx = i
			break
		}
	}
	if matchIdx < 0 {
		for i, hp := range positions {
			if strings.Contains(strings.ToLower(hp.text), needle) {
				matchIdx = i
				break
			}
		}
	}
	if matchIdx < 0 {
		return "", "", false
	}

	startLine := positions[matchIdx].lineIdx
	targetLevel := positions[matchIdx].level
	endLine := len(lines)
	for i := matchIdx + 1; i < len(positions); i++ {
		if positions[i].level <= targetLevel {
			endLine = positions[i].lineIdx
			break
		}
	}

	sliced := strings.TrimSpace(strings.Join(lines[startLine:endLine], "\n"))
	return sliced, positions[matchIdx].text, true
}

func isFenceLine(trimmed string, inFence *bool, fenceChar *byte) bool {
	if len(trimmed) < 3 {
		return false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return false
	}
	if trimmed[1] != ch || trimmed[2] != ch {
		return false
	}
	if !*inFence {
		*inFence = true
		*fenceChar = ch
		return true
	}
	if ch == *fenceChar {
		*inFence = false
		*fenceChar = 0
		return true
	}
	return false
}

func parseATXHeading(trimmed string) (int, string, bool) {
	if !strings.HasPrefix(trimmed, "#") {
		return 0, "", false
	}
	lvl := 0
	for lvl < len(trimmed) && lvl < 6 && trimmed[lvl] == '#' {
		lvl++
	}
	if lvl == 0 || lvl >= len(trimmed) || (trimmed[lvl] != ' ' && trimmed[lvl] != '\t') {
		return 0, "", false
	}
	text := strings.TrimSpace(trimmed[lvl:])
	text = strings.TrimRight(text, " #")
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, "", false
	}
	return lvl, text, true
}

// FindMatchedHeadingInContentJSON walks top-level TipTap ProseMirror blocks and returns the
// nearest preceding heading (or toggle summary) under which any query term first matches.
func FindMatchedHeadingInContentJSON(contentJSON []byte, terms []string) string {
	if len(contentJSON) == 0 || len(terms) == 0 {
		return ""
	}
	normTerms := make([]string, 0, len(terms))
	for _, t := range terms {
		if s := strings.ToLower(strings.TrimSpace(t)); s != "" {
			normTerms = append(normTerms, s)
		}
	}
	if len(normTerms) == 0 {
		return ""
	}

	var doc struct {
		Content []pmLiteNode `json:"content"`
	}
	if err := json.Unmarshal(contentJSON, &doc); err != nil || len(doc.Content) == 0 {
		return ""
	}

	currentHeading := ""
	bestHeading := ""
	bestHits := 0

	for _, block := range doc.Content {
		blockHeading := ""
		switch block.Type {
		case "heading":
			h := strings.TrimSpace(block.extractText())
			if h != "" {
				currentHeading = h
				blockHeading = h
			}
		case "toggleHeading", "toggleBlock":
			if len(block.Content) > 0 {
				h := strings.TrimSpace(block.Content[0].extractText())
				if h != "" {
					blockHeading = h
				}
			}
		}

		txt := strings.ToLower(block.extractText())
		if txt == "" {
			continue
		}
		hits := 0
		for _, tok := range normTerms {
			if strings.Contains(txt, tok) {
				hits++
			}
		}
		if hits > 0 {
			candidate := currentHeading
			if blockHeading != "" {
				candidate = blockHeading
			}
			if candidate != "" && hits > bestHits {
				bestHits = hits
				bestHeading = candidate
				if bestHits == len(normTerms) {
					return bestHeading
				}
			}
		}
	}
	return bestHeading
}

type pmLiteNode struct {
	Type    string       `json:"type"`
	Text    string       `json:"text"`
	Content []pmLiteNode `json:"content"`
}

func (n pmLiteNode) extractText() string {
	if len(n.Content) == 0 {
		return n.Text
	}
	var b strings.Builder
	n.writeText(&b)
	return b.String()
}

func (n pmLiteNode) writeText(b *strings.Builder) {
	if n.Text != "" {
		b.WriteString(n.Text)
	}
	for i, c := range n.Content {
		if i > 0 && b.Len() > 0 {
			b.WriteByte(' ')
		}
		c.writeText(b)
	}
}

func (s *Service) resolveMatchedHeading(ctx context.Context, note model.Note, terms []string) string {
	if len(terms) == 0 {
		return ""
	}
	raw := []byte(note.ContentJSON)
	if len(raw) == 0 && s != nil && s.store != nil {
		if full, err := s.store.GetNote(ctx, note.ID); err == nil && full != nil {
			raw = []byte(full.ContentJSON)
		}
	}
	return FindMatchedHeadingInContentJSON(raw, terms)
}
