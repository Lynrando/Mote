package noteops

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Lynrando/Mote/internal/model"
)

var tagPalette = []string{
	"slate",
	"blue",
	"emerald",
	"amber",
	"rose",
	"violet",
	"teal",
	"orange",
}

// PropertyOption mirrors web/src/db/types.ts PropertyOption inside property_definitions.config_json.
type PropertyOption struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Color      string  `json:"color"`
	Order      string  `json:"order"`
	UpdatedHLC string  `json:"updated_hlc"`
	DeletedHLC *string `json:"deleted_hlc"`
}

// PropertyConfig mirrors web/src/db/types.ts PropertyConfig.
type PropertyConfig struct {
	Display string                    `json:"display,omitempty"`
	Options map[string]PropertyOption `json:"options,omitempty"`
}

func parsePropertyConfig(raw string) PropertyConfig {
	var cfg PropertyConfig
	if strings.TrimSpace(raw) == "" {
		return cfg
	}
	_ = json.Unmarshal([]byte(raw), &cfg)
	return cfg
}

func parseMultiSelectMap(raw string) map[string]model.MultiSelectEntry {
	out := make(map[string]model.MultiSelectEntry)
	if strings.TrimSpace(raw) == "" || raw == "null" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func extractActiveMultiSelectIDs(raw string) []string {
	m := parseMultiSelectMap(raw)
	type pair struct {
		id  string
		hlc string
	}
	var pairs []pair
	for id, entry := range m {
		if entry.Present {
			pairs = append(pairs, pair{id: id, hlc: entry.HLC})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if c := model.CompareHLC(pairs[i].hlc, pairs[j].hlc); c != 0 {
			return c < 0
		}
		return pairs[i].id < pairs[j].id
	})
	ids := make([]string, len(pairs))
	for i, p := range pairs {
		ids[i] = p.id
	}
	return ids
}

// ExtractInlineTags extracts inline `#tag` tokens from plain text or Markdown,
// ignoring Markdown headings (`# Heading`), fenced code blocks, inline code spans,
// and URL fragments (`https://example.com#anchor`).
func ExtractInlineTags(text string) []string {
	if text == "" {
		return nil
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")

	seen := make(map[string]struct{})
	var tags []string
	inFence := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		// Strip inline code spans before scanning for #tags.
		cleaned := stripInlineCode(line)
		scanLineForTags(cleaned, seen, &tags)
	}
	return tags
}

func stripInlineCode(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	inCode := false
	for i := 0; i < len(line); i++ {
		if line[i] == '`' {
			inCode = !inCode
			b.WriteByte(' ')
			continue
		}
		if !inCode {
			b.WriteByte(line[i])
		}
	}
	return b.String()
}

func scanLineForTags(line string, seen map[string]struct{}, out *[]string) {
	runes := []rune(line)
	n := len(runes)
	for i := 0; i < n; i++ {
		if runes[i] != '#' {
			continue
		}
		// Must be preceded by start-of-line, whitespace, or opening punctuation.
		if i > 0 && !isTagBoundaryBefore(runes[i-1]) {
			continue
		}
		// Must not be `##` or followed by whitespace/end.
		if i+1 >= n || runes[i+1] == '#' || !isTagStartRune(runes[i+1]) {
			continue
		}
		j := i + 1
		for j < n && isTagBodyRune(runes[j]) {
			j++
		}
		raw := strings.TrimRight(string(runes[i+1:j]), "/-")
		if raw == "" {
			continue
		}
		norm := model.NormalizeTagLabel(raw)
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; !dup {
			seen[norm] = struct{}{}
			*out = append(*out, raw)
		}
		i = j - 1
	}
}

func isTagBoundaryBefore(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '(', '[', '{', '（', '【', ',', '，', '、', ';', '；':
		return true
	}
	return false
}

func isTagStartRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func isTagBodyRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '/'
}

// MergeTagLists combines multiple tag slices while deduplicating by NormalizeTagLabel.
func MergeTagLists(lists ...[]string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, list := range lists {
		for _, raw := range list {
			trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
			norm := model.NormalizeTagLabel(trimmed)
			if norm == "" {
				continue
			}
			if _, ok := seen[norm]; ok {
				continue
			}
			seen[norm] = struct{}{}
			out = append(out, trimmed)
		}
	}
	return out
}

func nextSortOrder(existing []string) string {
	// Lexicographically increasing simple fractional-compatible key ("a0", "a1", ... "a9", "aA", ...)
	if len(existing) == 0 {
		return "a0"
	}
	best := ""
	for _, s := range existing {
		if s > best {
			best = s
		}
	}
	if best == "" {
		return "a0"
	}
	// Increment the last rune cleanly if it's in [0-9A-Za-y], otherwise append '1'.
	r, size := utf8.DecodeLastRuneInString(best)
	prefix := best[:len(best)-size]
	switch {
	case r >= '0' && r < '9':
		return prefix + string(r+1)
	case r == '9':
		return prefix + "A"
	case r >= 'A' && r < 'Z':
		return prefix + string(r+1)
	case r == 'Z':
		return prefix + "a"
	case r >= 'a' && r < 'z':
		return prefix + string(r+1)
	default:
		return best + "1"
	}
}
