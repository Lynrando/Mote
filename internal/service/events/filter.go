package events

import (
	"strings"

	"github.com/Lynrando/Mote/internal/model"
)

// Filter matches ChangeEvent payloads against optional entity categories and note identifiers.
type Filter struct {
	categories   map[string]bool
	targetNoteID string
	rawNoteRef   string
}

// ParseFilter builds an event Filter from a comma-separated events list
// (e.g. "comment,note,collection,board,sync") and optional resolved/raw note reference.
func ParseFilter(rawEvents, targetNoteID, rawNoteRef string) Filter {
	var cats map[string]bool
	for _, part := range strings.Split(rawEvents, ",") {
		tok := normalizeEventCategory(part)
		if tok == "" {
			continue
		}
		if cats == nil {
			cats = make(map[string]bool, 4)
		}
		cats[tok] = true
	}
	return Filter{
		categories:   cats,
		targetNoteID: strings.TrimSpace(targetNoteID),
		rawNoteRef:   strings.TrimSpace(rawNoteRef),
	}
}

func normalizeEventCategory(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "note", "notes":
		return "note"
	case "comment", "comments":
		return "comment"
	case "collection", "collections", "database", "databases", "db":
		return "collection"
	case "board", "boards", "canvas", "canvases", "whiteboard", "whiteboards":
		return "board"
	case "folder", "folders":
		return "folder"
	case "template", "templates":
		return "template"
	case "sync":
		return "sync"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// IsEmpty reports whether no category or note filter constraints are active.
func (f Filter) IsEmpty() bool {
	return len(f.categories) == 0 && f.targetNoteID == "" && f.rawNoteRef == ""
}

// Matches reports whether ev satisfies both the category filter and note filter (when set).
func (f Filter) Matches(ev model.ChangeEvent) bool {
	if len(f.categories) > 0 && !f.matchesCategory(ev) {
		return false
	}
	if (f.targetNoteID != "" || f.rawNoteRef != "") && !f.matchesNote(ev) {
		return false
	}
	return true
}

func (f Filter) matchesCategory(ev model.ChangeEvent) bool {
	ent := strings.ToLower(strings.TrimSpace(ev.Entity))
	act := strings.ToLower(strings.TrimSpace(ev.Action))
	if f.categories[ent] {
		return true
	}
	switch ent {
	case "database", "property", "property_value", "view":
		return f.categories["collection"]
	case "whiteboard":
		return f.categories["board"]
	case "workspace":
		if act == "sync" || strings.HasPrefix(strings.ToLower(ev.ID), "sync") {
			return f.categories["sync"]
		}
	}
	return false
}

func (f Filter) matchesNote(ev model.ChangeEvent) bool {
	ent := strings.ToLower(strings.TrimSpace(ev.Entity))
	switch ent {
	case "note", "comment":
		return matchNoteIdentifier(ev.ID, f.targetNoteID, f.rawNoteRef)
	case "property_value":
		notePart := ev.ID
		if idx := strings.IndexByte(notePart, ':'); idx >= 0 {
			notePart = notePart[:idx]
		}
		return matchNoteIdentifier(notePart, f.targetNoteID, f.rawNoteRef)
	case "workspace":
		// Format: sync:conflict:<count>:<id1>,<id2>...
		if strings.HasPrefix(ev.ID, "sync:conflict:") {
			parts := strings.SplitN(ev.ID, ":", 4)
			if len(parts) == 4 {
				for _, cid := range strings.Split(parts[3], ",") {
					if matchNoteIdentifier(cid, f.targetNoteID, f.rawNoteRef) {
						return true
					}
				}
			}
		}
		return false
	default:
		return false
	}
}

func matchNoteIdentifier(eventNoteID, resolvedID, rawRef string) bool {
	eventNoteID = strings.TrimSpace(eventNoteID)
	if eventNoteID == "" {
		return false
	}
	if resolvedID != "" && eventNoteID == resolvedID {
		return true
	}
	if rawRef != "" {
		if eventNoteID == rawRef || strings.HasPrefix(eventNoteID, rawRef) {
			return true
		}
	}
	return false
}
