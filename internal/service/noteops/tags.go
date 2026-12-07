package noteops

import (
	"encoding/json"
	"sort"
	"strings"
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
