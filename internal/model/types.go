package model

import (
	"encoding/json"
	"fmt"
	"strings"
)

// FlexBool unmarshals JSON booleans as well as numeric 0/1 values, and always marshals as JSON boolean.
type FlexBool bool

func (b *FlexBool) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "true", "1":
		*b = true
		return nil
	case "false", "0", "null":
		*b = false
		return nil
	default:
		return fmt.Errorf("invalid boolean value: %s", string(data))
	}
}

func (b FlexBool) MarshalJSON() ([]byte, error) {
	if b {
		return []byte("true"), nil
	}
	return []byte("false"), nil
}

// Folder represents a hierarchical folder for non-database notes.
type Folder struct {
	ID        string  `json:"id"`
	ParentID  *string `json:"parent_id"`
	Name      string  `json:"name"`
	Icon      string  `json:"icon"`
	SortOrder string  `json:"sort_order"`
	CreatedAt int64   `json:"created_at"`
	UpdatedAt int64   `json:"updated_at"`
	HiddenAt  *int64  `json:"hidden_at"`
	DeletedAt *int64  `json:"deleted_at"`
}

// Database represents a flat database collection (0 or 1 optional database in local mode).
// DefaultDatabaseID aliases SysDefaultDatabaseID for unified workspace Collection handling.
const DefaultDatabaseID = SysDefaultDatabaseID

// Collection record layout, per-property visibility, property type, and Status group constants.
const (
	RecordLayoutRightDetails = "right_details"
	RecordLayoutTopInline    = "top_inline"

	PropVisibilityAlwaysShow    = "always_show"
	PropVisibilityHideWhenEmpty = "hide_when_empty"
	PropVisibilityAlwaysHide    = "always_hide"

	PropTypeText        = "text"
	PropTypeNumber      = "number"
	PropTypeSelect      = "select"
	PropTypeMultiSelect = "multi_select"
	PropTypeStatus      = "status"
	PropTypeDate        = "date"
	PropTypeCheckbox    = "checkbox"
	PropTypeURL         = "url"
	PropTypeEmail       = "email"
	PropTypePhone       = "phone"
	PropTypeCreatedTime = "created_time"
	PropTypeUpdatedTime = "updated_time"

	StatusGroupTodo       = "todo"
	StatusGroupInProgress = "in_progress"
	StatusGroupComplete   = "complete"
)

// IsComputedTimestampPropType reports whether t is a read-only system timestamp property ("created_time" or "updated_time").
func IsComputedTimestampPropType(t string) bool {
	return t == PropTypeCreatedTime || t == PropTypeUpdatedTime || t == "last_edited_time"
}

// CollectionSystemProps toggles optional built-in system properties and record page layout on a Collection.
// Title is always locked on; Content toggles the full Block Editor note body per record.
type CollectionSystemProps struct {
	Content      bool   `json:"content"`
	Edited       bool   `json:"edited"`
	Created      bool   `json:"created"`
	RecordLayout string `json:"record_layout,omitempty"`
	IsEmbedded   bool   `json:"is_embedded,omitempty"`
}

// EffectiveRecordLayout returns the normalized record page layout ("right_details" default or "top_inline").
func (sp CollectionSystemProps) EffectiveRecordLayout() string {
	if strings.TrimSpace(sp.RecordLayout) == RecordLayoutTopInline {
		return RecordLayoutTopInline
	}
	return RecordLayoutRightDetails
}

// DefaultCollectionSystemProps returns the default system property visibility for a new Collection.
func DefaultCollectionSystemProps() CollectionSystemProps {
	return CollectionSystemProps{
		Content:      true,
		Edited:       true,
		Created:      false,
		RecordLayout: RecordLayoutRightDetails,
	}
}

type Database struct {
	ID              string  `json:"id"`
	FolderID        *string `json:"folder_id,omitempty"`
	Name            string  `json:"name"`
	Icon            string  `json:"icon"`
	Description     string  `json:"description"`
	SystemPropsJSON string  `json:"system_props_json,omitempty"`
	SortOrder       string  `json:"sort_order"`
	CreatedAt       int64   `json:"created_at"`
	UpdatedAt       int64   `json:"updated_at"`
	HiddenAt        *int64  `json:"hidden_at"`
	DeletedAt       *int64  `json:"deleted_at"`
}

// ParseSystemProps parses SystemPropsJSON with safe defaults when empty or invalid.
func (d Database) ParseSystemProps() CollectionSystemProps {
	sp := DefaultCollectionSystemProps()
	raw := strings.TrimSpace(d.SystemPropsJSON)
	if raw == "" || raw == "{}" {
		return sp
	}
	_ = json.Unmarshal([]byte(raw), &sp)
	return sp
}

// EncodeCollectionSystemProps marshals sp into canonical JSON for databases.system_props_json.
func EncodeCollectionSystemProps(sp CollectionSystemProps) string {
	b, err := json.Marshal(sp)
	if err != nil {
		return `{"content":true,"edited":true,"created":false}`
	}
	return string(b)
}

// PropertyDefinition defines a global (DatabaseID == nil) or database-scoped property.
type PropertyDefinition struct {
	ID         string  `json:"id"`
	DatabaseID *string `json:"database_id"`
	Name       string  `json:"name"`
	Type       string  `json:"type"`
	ConfigJSON string  `json:"config_json"`
	SortOrder  string  `json:"sort_order"`
	CreatedAt  int64   `json:"created_at"`
	UpdatedAt  int64   `json:"updated_at"`
	DeletedAt  *int64  `json:"deleted_at"`
}

// Inbox lifecycle stage constants.
const (
	InboxStateNone   = ""
	InboxStateActive = "active"
	InboxStateStale  = "stale"
)

// Note represents a note stored with native Tiptap ProseMirror JSON content.
type Note struct {
	ID                  string          `json:"id"`
	FolderID            *string         `json:"folder_id"`
	DatabaseID          *string         `json:"database_id"`
	Title               string          `json:"title"`
	ContentJSON         json.RawMessage `json:"content_json"`
	PlainText           string          `json:"plain_text"`
	Excerpt             string          `json:"excerpt"`
	CoverBlobHash       string          `json:"cover_blob_hash"`
	Pinned              FlexBool        `json:"pinned"`
	InboxState          string          `json:"inbox_state,omitempty"`
	InboxEnteredAt      *int64          `json:"inbox_entered_at,omitempty"`
	InboxStageChangedAt *int64          `json:"inbox_stage_changed_at,omitempty"`
	CreatedAt           int64           `json:"created_at"`
	UpdatedAt           int64           `json:"updated_at"`
	HiddenAt            *int64          `json:"hidden_at"`
	DeletedAt           *int64          `json:"deleted_at"`
}

// InboxPolicy configures the mandatory two-stage automatic lifecycle for items inside the Inbox system folder.
// Automatic transitions (Active -> Stale -> Trash) are always enabled and cannot be turned off.
type InboxPolicy struct {
	Enabled             bool   `json:"enabled"`                // Always true (retained for JSON/sync compatibility; cannot be disabled)
	QuickNoteDefault    bool   `json:"quick_note_default"`
	StaleAfterDays      int    `json:"stale_after_days"`       // Stage 1 -> Stage 2 (minimum 1 day; cannot be disabled)
	StaleTargetState    string `json:"stale_target_state"`     // "stale" (displayed as Stale / Pending Archive)
	AutoDeleteAfterDays int    `json:"auto_delete_after_days"` // Stage 2 -> Trash (minimum 1 day; cannot be disabled)
	DeleteMode          string `json:"delete_mode"`            // "trash" (default, reversible) | "permanent"
	ResetTimerOnEdit    bool   `json:"reset_timer_on_edit"`    // Editing an inbox memo resets its age timer
	ExemptFavorites     bool   `json:"exempt_favorites"`       // Starred/pinned inbox memos do not auto-expire
}

// DefaultInboxPolicy returns safe, reversible defaults for the Inbox two-stage lifecycle.
func DefaultInboxPolicy() InboxPolicy {
	return InboxPolicy{
		Enabled:             true,
		QuickNoteDefault:    true,
		StaleAfterDays:      7,
		StaleTargetState:    InboxStateStale,
		AutoDeleteAfterDays: 30,
		DeleteMode:          "trash",
		ResetTimerOnEdit:    true,
		ExemptFavorites:     true,
	}
}

// SkillSyncConfig persists workspace-wide Skills sync target preferences (stored in workspace_prefs).
type SkillSyncConfig struct {
	EnabledTargets []string `json:"enabled_targets"`
	CustomDirs     []string `json:"custom_dirs,omitempty"`
	AutoSync       bool     `json:"auto_sync"`
}

// DefaultSkillSyncConfig returns sensible default external Agent skill target selections.
func DefaultSkillSyncConfig() SkillSyncConfig {
	return SkillSyncConfig{
		EnabledTargets: []string{"agents", "claude", "codex", "cursor", "agy"},
		AutoSync:       false,
	}
}

// SkillMeta stores lightweight per-skill metadata in workspace_prefs (E2EE synced alongside notes).
type SkillMeta struct {
	Slug           string   `json:"slug"`
	Description    string   `json:"description,omitempty"`
	Enabled        bool     `json:"enabled"`
	Targets        []string `json:"targets,omitempty"`
	BuiltinID      string   `json:"builtin_id,omitempty"`
	BuiltinVersion string   `json:"builtin_version,omitempty"`
	LastSyncedAt   int64    `json:"last_synced_at,omitempty"`
}

// NotePropertyValue represents one (note_id, property_id) cell value.
type NotePropertyValue struct {
	NoteID     string `json:"note_id"`
	PropertyID string `json:"property_id"`
	ValueType  string `json:"value_type"`
	ValueJSON  string `json:"value_json"`
	UpdatedAt  int64  `json:"updated_at"`
	DeletedAt  *int64 `json:"deleted_at"`
}

// View represents a saved filter/sort view.
type View struct {
	ID               string  `json:"id"`
	DatabaseID       *string `json:"database_id"`
	Name             string  `json:"name"`
	ViewType         string  `json:"view_type"`
	FilterJSON       string  `json:"filter_json"`
	SortJSON         string  `json:"sort_json"`
	VisiblePropsJSON string  `json:"visible_props_json"`
	SortOrder        string  `json:"sort_order"`
	CreatedAt        int64   `json:"created_at"`
	UpdatedAt        int64   `json:"updated_at"`
	DeletedAt        *int64  `json:"deleted_at"`
}

// Blob represents a content-addressed binary attachment record stored in local assets/.
type Blob struct {
	SHA256    string `json:"sha256"`
	ObjectKey string `json:"object_key"`
	SizeBytes int64  `json:"size_bytes"`
	MimeType  string `json:"mime_type"`
	Width     *int   `json:"width"`
	Height    *int   `json:"height"`
	CreatedAt int64  `json:"created_at"`
}

// TemplatePropertyDraft represents a default property value stored on a template.
type TemplatePropertyDraft struct {
	ValueType string `json:"value_type"`
	ValueJSON string `json:"value_json"`
}

// Template represents a reusable Collection record template stored in SQLite.
type Template struct {
	ID           string                           `json:"id"`
	DatabaseID   *string                          `json:"database_id,omitempty"`
	IsDefault    bool                             `json:"is_default"`
	Name         string                           `json:"name"`
	Icon         string                           `json:"icon"`
	Description  string                           `json:"description"`
	Scope        string                           `json:"scope"` // database (Collection-scoped) | note | any
	TitlePattern string                           `json:"title_pattern"`
	ContentJSON  json.RawMessage                  `json:"content_json"`
	Tags         []string                         `json:"tags"`
	Properties   map[string]TemplatePropertyDraft `json:"properties"`
	SortOrder    string                           `json:"sort_order"`
	CreatedAt    int64                            `json:"created_at"`
	UpdatedAt    int64                            `json:"updated_at"`
	DeletedAt    *int64                           `json:"deleted_at"`
}

// NoteLink represents an indexed directional link edge from one note to another.
type NoteLink struct {
	SourceNoteID string `json:"source_note_id"`
	TargetNoteID string `json:"target_note_id"`
	Heading      string `json:"heading"`
	Context      string `json:"context"`
	CreatedAt    int64  `json:"created_at"`
}

// UnlinkedMention represents an active note whose plain text mentions another note's title
// without yet having an explicit link edge in note_links.
type UnlinkedMention struct {
	SourceNoteID string `json:"source_note_id"`
	SourceTitle  string `json:"source_title"`
	MatchedText  string `json:"matched_text"`
	Context      string `json:"context"`
	Count        int    `json:"count"`
	UpdatedAt    int64  `json:"updated_at"`
}

// NoteRevision represents a point-in-time local version snapshot of a note.
type NoteRevision struct {
	ID          string          `json:"id"`
	NoteID      string          `json:"note_id"`
	Title       string          `json:"title"`
	ContentJSON json.RawMessage `json:"content_json"`
	PlainText   string          `json:"plain_text"`
	Reason      string          `json:"reason"` // auto | manual | before_restore
	CreatedAt   int64           `json:"created_at"`
}

// DefaultWhiteboardSceneJSON is the canonical empty whiteboard scene payload.
const DefaultWhiteboardSceneJSON = `{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[]}`

// Whiteboard represents a local infinite whiteboard (standalone or embedded inside a note).
type Whiteboard struct {
	ID              string          `json:"id"`
	FolderID        *string         `json:"folder_id"`
	Title           string          `json:"title"`
	SceneJSON       json.RawMessage `json:"scene_json"`
	ThumbnailSVG    string          `json:"thumbnail_svg"`
	Pinned          bool            `json:"pinned"`
	IsEmbedded      bool            `json:"is_embedded"`
	ElementCount    int             `json:"element_count"`
	AttachedNoteIDs []string        `json:"attached_note_ids"`
	CreatedAt       int64           `json:"created_at"`
	UpdatedAt       int64           `json:"updated_at"`
	HiddenAt        *int64          `json:"hidden_at"`
	Hidden          bool            `json:"hidden"`
	EffectiveHidden bool            `json:"effective_hidden"`
	DeletedAt       *int64          `json:"deleted_at"`
}

// WhiteboardSummary is a compact whiteboard representation without scene_json
// so workspace snapshots and list endpoints stay fast even with large canvases.
type WhiteboardSummary struct {
	ID              string   `json:"id"`
	FolderID        *string  `json:"folder_id"`
	Title           string   `json:"title"`
	ThumbnailSVG    string   `json:"thumbnail_svg"`
	Pinned          bool     `json:"pinned"`
	IsEmbedded      bool     `json:"is_embedded"`
	ElementCount    int      `json:"element_count"`
	AttachedNoteIDs []string `json:"attached_note_ids"`
	CreatedAt       int64    `json:"created_at"`
	UpdatedAt       int64    `json:"updated_at"`
	HiddenAt        *int64   `json:"hidden_at"`
	Hidden          bool     `json:"hidden"`
	EffectiveHidden bool     `json:"effective_hidden"`
	DeletedAt       *int64   `json:"deleted_at"`
}

// Summary returns the compact summary projection of a Whiteboard without SceneJSON.
func (w Whiteboard) Summary() WhiteboardSummary {
	attached := make([]string, len(w.AttachedNoteIDs))
	copy(attached, w.AttachedNoteIDs)
	return WhiteboardSummary{
		ID:              w.ID,
		FolderID:        w.FolderID,
		Title:           w.Title,
		ThumbnailSVG:    w.ThumbnailSVG,
		Pinned:          w.Pinned,
		IsEmbedded:      w.IsEmbedded,
		ElementCount:    w.ElementCount,
		AttachedNoteIDs: attached,
		CreatedAt:       w.CreatedAt,
		UpdatedAt:       w.UpdatedAt,
		HiddenAt:        w.HiddenAt,
		Hidden:          w.Hidden || w.HiddenAt != nil,
		EffectiveHidden: w.EffectiveHidden || w.Hidden || w.HiddenAt != nil,
		DeletedAt:       w.DeletedAt,
	}
}

// CountWhiteboardElements extracts len(scene.elements) from raw scene_json, returning 0 if absent or invalid.
func CountWhiteboardElements(raw []byte) int {
	if len(raw) == 0 {
		return 0
	}
	var env struct {
		Elements []json.RawMessage `json:"elements"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0
	}
	return len(env.Elements)
}

// ExtractWhiteboardAttachedNoteIDs scans scene_json.elements for type == "noteCard"
// and returns deduplicated non-empty noteId values in element order (never nil).
func ExtractWhiteboardAttachedNoteIDs(raw []byte) []string {
	out := make([]string, 0)
	if len(raw) == 0 {
		return out
	}
	var env struct {
		Elements []struct {
			Type   string `json:"type"`
			NoteID string `json:"noteId"`
		} `json:"elements"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return out
	}
	seen := make(map[string]struct{}, len(env.Elements))
	for _, el := range env.Elements {
		if el.Type != "noteCard" {
			continue
		}
		id := strings.TrimSpace(el.NoteID)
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

// WorkspacePref represents a synced workspace-scoped UI preference entry stored in workspace_prefs.
type WorkspacePref struct {
	Key       string `json:"key"`
	ValueJSON string `json:"value_json"`
	UpdatedAt int64  `json:"updated_at"`
}

// Canonical synced workspace preference keys persisted in workspace_prefs.
const (
	PrefKeyNotePageWidthPrefix   = "note_page_width:"
	PrefKeyManualOrder           = "manual_order"
	PrefKeyHomeNoteID            = "home_note_id"
	PrefKeyHomeViewMode          = "home_view_mode"
	PrefKeyHomeSortMode          = "home_sort_mode"
	PrefKeyLastCodeLanguage      = "last_code_language"
	PrefKeyExpandedFolderIDs     = "expanded_folder_ids"
	PrefKeyRecentNoteIDs         = "recent_note_ids"
	PrefKeyShowHiddenInSidebar   = "show_hidden_in_sidebar"
	PrefKeyQuickNoteDraft        = "quick_note_draft"
	PrefKeyThemeMode             = "theme_mode"
	PrefKeySurfaceMaterial       = "surface_material"
	PrefKeyPaperWidth            = "paper_width"
	PrefKeyPageWidth             = "page_width"
	PrefKeyLanguage              = "language"
	PrefKeyStartupOpen           = "startup_open"
	PrefKeyBackspaceToTitle      = "backspace_to_title"
	PrefKeyQuickCreateDefault    = "quick_create_default"
	PrefKeyLastCreatedKind       = "last_created_kind"
	PrefKeyUIFontScale           = "ui_font_scale"
	PrefKeyCollectionDetailsOpen = "collection_details_open"
	PrefKeyShortcuts             = "shortcuts"
)

// ChangeEvent is the real-time notification payload published on GET /api/v1/events (SSE).
type ChangeEvent struct {
	Entity string `json:"entity"`        // note | folder | database | property | property_value | view | blob | template | whiteboard | desktop_settings | workspace
	ID     string `json:"id"`
	Action string `json:"action"`        // upsert | delete | resync
	Seq    uint64 `json:"seq,omitempty"` // monotonic broker publish sequence when emitted locally
}
