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
	"blue",
	"emerald",
	"amber",
	"rose",
	"violet",
	"teal",
	"orange",
	"indigo",
}

// PropertyOption describes a select, multi_select, or status option inside property_definitions.config_json.
type PropertyOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Color string `json:"color"`
	Order string `json:"order,omitempty"`
	Group string `json:"group,omitempty"`
}

// PropertyConfig describes property_definitions.config_json.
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
	// Also tolerate array-shaped options if a client sends {"options":[...]}
	if len(cfg.Options) == 0 {
		var alt struct {
			Display string           `json:"display,omitempty"`
			Options []PropertyOption `json:"options,omitempty"`
		}
		if err := json.Unmarshal([]byte(raw), &alt); err == nil && len(alt.Options) > 0 {
			cfg.Display = alt.Display
			cfg.Options = make(map[string]PropertyOption, len(alt.Options))
			for _, o := range alt.Options {
				if o.ID != "" {
					cfg.Options[o.ID] = o
				}
			}
		}
	}
	return cfg
}

// extractActiveMultiSelectIDs reads a multi_select value_json, supporting both:
// - canonical JSON array of option IDs: ["opt1","opt2"]
// - legacy map format: {"opt1":{"present":true}}
func extractActiveMultiSelectIDs(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	// Canonical string array format
	if strings.HasPrefix(trimmed, "[") {
		var ids []string
		if err := json.Unmarshal([]byte(trimmed), &ids); err == nil {
			out := make([]string, 0, len(ids))
			seen := make(map[string]struct{}, len(ids))
			for _, id := range ids {
				id = strings.TrimSpace(id)
				if id == "" {
					continue
				}
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
				out = append(out, id)
			}
			return out
		}
	}
	// Legacy map format compatibility: {"id": {"present": true}}
	if strings.HasPrefix(trimmed, "{") {
		var m map[string]struct {
			Present bool `json:"present"`
		}
		if err := json.Unmarshal([]byte(trimmed), &m); err == nil {
			var ids []string
			for id, entry := range m {
				if entry.Present && strings.TrimSpace(id) != "" {
					ids = append(ids, id)
				}
			}
			sort.Strings(ids)
			return ids
		}
	}
	// Single JSON string fallback: "\"opt_1\""
	var single string
	if err := json.Unmarshal([]byte(trimmed), &single); err == nil {
		if s := strings.TrimSpace(single); s != "" {
			return []string{s}
		}
		return []string{}
	}
	return nil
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
		cleaned := stripInlineCodeAndWikilinks(line)
		scanLineForTags(cleaned, seen, &tags)
	}
	return tags
}

func stripInlineCodeAndWikilinks(line string) string {
	cleaned := stripInlineCode(line)
	if !strings.Contains(cleaned, "[[") {
		return cleaned
	}
	var b strings.Builder
	b.Grow(len(cleaned))
	for i := 0; i < len(cleaned); {
		if i+1 < len(cleaned) && cleaned[i] == '[' && cleaned[i+1] == '[' {
			if closeRel := strings.Index(cleaned[i+2:], "]]"); closeRel > 0 {
				inner := cleaned[i+2 : i+2+closeRel]
				if !strings.ContainsAny(inner, "[]") {
					b.WriteByte(' ')
					i += 2 + closeRel + 2
					continue
				}
			}
		}
		b.WriteByte(cleaned[i])
		i++
	}
	return b.String()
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
		if i > 0 && !isTagBoundaryBefore(runes[i-1]) {
			continue
		}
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
