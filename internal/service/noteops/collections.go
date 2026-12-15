package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	colViewSysPropTitle   = "__title__"
	colViewSysPropEdited  = "__edited__"
	colViewSysPropCreated = "__created__"
)

var collectionSemanticPalette = []string{"blue", "green", "amber", "purple", "rose", "slate"}

var validCollectionViewTypes = map[string]bool{
	"table":    true,
	"board":    true,
	"gallery":  true,
	"list":     true,
	"calendar": true,
}

var validCollectionFilterOps = map[string]bool{
	"contains":     true,
	"not_contains": true,
	"is":           true,
	"is_not":       true,
	"starts_with":  true,
	"eq":           true,
	"neq":          true,
	"gt":           true,
	"lt":           true,
	"gte":          true,
	"lte":          true,
	"before":       true,
	"after":        true,
	"checked":      true,
	"unchecked":    true,
	"is_empty":     true,
	"is_not_empty": true,
}

// --- Collection DTOs & Inputs ---

// CollectionPropertyOption matches desktop collection_view.go collectionPropDraftOption 100%.
// UnmarshalJSON accepts either a JSON string ("In progress") or an object ({"id":...,"label":...,"color":...,"group":...}).
type CollectionPropertyOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Color string `json:"color"`
	Group string `json:"group,omitempty"`
}

func (o *CollectionPropertyOption) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	if trimmed[0] == '"' {
		var label string
		if err := json.Unmarshal(trimmed, &label); err != nil {
			return err
		}
		o.Label = strings.TrimSpace(label)
		return nil
	}
	var raw struct {
		ID    string `json:"id"`
		Label string `json:"label"`
		Name  string `json:"name"`
		Color string `json:"color"`
		Group string `json:"group"`
	}
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	lbl := strings.TrimSpace(raw.Label)
	if lbl == "" {
		lbl = strings.TrimSpace(raw.Name)
	}
	o.ID = strings.TrimSpace(raw.ID)
	o.Label = lbl
	o.Color = strings.TrimSpace(raw.Color)
	o.Group = strings.TrimSpace(raw.Group)
	return nil
}

// CollectionPropertyInfo represents a resolved Collection property with 3-state visibility and ordered options.
type CollectionPropertyInfo struct {
	ID         string                     `json:"id"`
	ShortID    string                     `json:"short_id"`
	DatabaseID *string                    `json:"database_id"`
	Name       string                     `json:"name"`
	Type       string                     `json:"type"`
	Visibility string                     `json:"visibility"` // always_show | hide_when_empty | always_hide
	Options    []CollectionPropertyOption `json:"options,omitempty"`
	ConfigJSON string                     `json:"config_json"`
	SortOrder  string                     `json:"sort_order"`
	CreatedAt  int64                      `json:"created_at"`
	UpdatedAt  int64                      `json:"updated_at"`
	DeletedAt  *int64                     `json:"deleted_at"`
}

// CollectionViewFilterRule matches desktop collection_view.go viewFilterRule 100%.
type CollectionViewFilterRule struct {
	ID     string `json:"id"`
	PropID string `json:"prop"`
	Op     string `json:"op"`
	Value  string `json:"value"`
}

func (r *CollectionViewFilterRule) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID       string          `json:"id"`
		Prop     string          `json:"prop"`
		Property string          `json:"property"`
		PropID   string          `json:"prop_id"`
		Op       string          `json:"op"`
		Operator string          `json:"operator"`
		Value    json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.ID = strings.TrimSpace(raw.ID)
	prop := strings.TrimSpace(raw.Prop)
	if prop == "" {
		prop = strings.TrimSpace(raw.Property)
	}
	if prop == "" {
		prop = strings.TrimSpace(raw.PropID)
	}
	r.PropID = prop
	op := strings.TrimSpace(raw.Op)
	if op == "" {
		op = strings.TrimSpace(raw.Operator)
	}
	r.Op = op
	if len(raw.Value) > 0 && string(raw.Value) != "null" {
		var s string
		if err := json.Unmarshal(raw.Value, &s); err == nil {
			r.Value = s
		} else {
			r.Value = strings.TrimSpace(string(raw.Value))
		}
	}
	return nil
}

// CollectionViewFilterConfig matches desktop collection_view.go viewFilterConfig 100%.
type CollectionViewFilterConfig struct {
	GroupBy   string                     `json:"groupBy,omitempty"`
	MatchMode string                     `json:"match,omitempty"` // "and" | "or"
	Rules     []CollectionViewFilterRule `json:"rules,omitempty"`
}

// CollectionViewSortRule matches desktop collection_view.go viewSortRule 100%.
type CollectionViewSortRule struct {
	PropID string `json:"prop"`
	Dir    string `json:"dir"` // "asc" | "desc"
}

func (r *CollectionViewSortRule) UnmarshalJSON(data []byte) error {
	var raw struct {
		Prop      string `json:"prop"`
		Property  string `json:"property"`
		PropID    string `json:"prop_id"`
		Dir       string `json:"dir"`
		Direction string `json:"direction"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	prop := strings.TrimSpace(raw.Prop)
	if prop == "" {
		prop = strings.TrimSpace(raw.Property)
	}
	if prop == "" {
		prop = strings.TrimSpace(raw.PropID)
	}
	r.PropID = prop
	dir := strings.TrimSpace(raw.Dir)
	if dir == "" {
		dir = strings.TrimSpace(raw.Direction)
	}
	r.Dir = dir
	return nil
}

type collectionVisiblePropsConfig struct {
	Hidden       []string           `json:"hidden,omitempty"`
	Shown        []string           `json:"shown,omitempty"`
	ColumnWidths map[string]float32 `json:"columnWidths,omitempty"`
}

// CollectionViewInfo represents a Collection view with decoded filters, sorts, group_by, and visible_props.
type CollectionViewInfo struct {
	ID               string                     `json:"id"`
	ShortID          string                     `json:"short_id"`
	DatabaseID       *string                    `json:"database_id"`
	Name             string                     `json:"name"`
	ViewType         string                     `json:"view_type"`
	GroupBy          string                     `json:"group_by,omitempty"`
	FilterMatch      string                     `json:"filter_match,omitempty"`
	Filters          []CollectionViewFilterRule `json:"filters"`
	Sorts            []CollectionViewSortRule   `json:"sorts"`
	VisibleProps     []string                   `json:"visible_props"`
	FilterJSON       string                     `json:"filter_json"`
	SortJSON         string                     `json:"sort_json"`
	VisiblePropsJSON string                     `json:"visible_props_json"`
	SortOrder        string                     `json:"sort_order"`
	CreatedAt        int64                      `json:"created_at"`
	UpdatedAt        int64                      `json:"updated_at"`
	DeletedAt        *int64                     `json:"deleted_at"`
}

// CollectionDetail represents full Collection metadata, schema properties, views, and active record count.
type CollectionDetail struct {
	ID              string                   `json:"id"`
	ShortID         string                   `json:"short_id"`
	Name            string                   `json:"name"`
	Icon            string                   `json:"icon"`
	Description     string                   `json:"description"`
	FolderID        *string                  `json:"folder_id"`
	FolderPath      string                   `json:"folder_path,omitempty"`
	IsEmbedded      bool                     `json:"is_embedded"`
	RecordLayout    string                   `json:"record_layout"`
	ContentEnabled  bool                     `json:"content_enabled"`
	RecordCount     int                      `json:"record_count"`
	Properties      []CollectionPropertyInfo `json:"properties"`
	Views           []CollectionViewInfo     `json:"views"`
	Templates       []model.Template         `json:"templates,omitempty"`
	SystemPropsJSON string                   `json:"system_props_json,omitempty"`
	SortOrder       string                   `json:"sort_order"`
	CreatedAt       int64                    `json:"created_at"`
	UpdatedAt       int64                    `json:"updated_at"`
	HiddenAt        *int64                   `json:"hidden_at"`
	Hidden          bool                     `json:"hidden"`
	EffectiveHidden bool                     `json:"effective_hidden"`
	DeletedAt       *int64                   `json:"deleted_at"`
}

// CollectionRecord represents one record (note row) in a Collection with resolved property values.
type CollectionRecord struct {
	NoteSummary
	Properties     map[string]any                     `json:"properties"`
	PropertyValues map[string]model.NotePropertyValue `json:"property_values"`
	Markdown       string                             `json:"markdown,omitempty"`
	PlainText      string                             `json:"plain_text,omitempty"`
}

// CollectionRecordListResult wraps filtered, sorted, and paginated Collection records.
type CollectionRecordListResult struct {
	CollectionID   string             `json:"collection_id"`
	CollectionName string             `json:"collection_name"`
	ViewID         string             `json:"view_id,omitempty"`
	ViewName       string             `json:"view_name,omitempty"`
	ViewType       string             `json:"view_type,omitempty"`
	Records        []CollectionRecord `json:"records"`
	Total          int                `json:"total"`
	Limit          int                `json:"limit"`
	Offset         int                `json:"offset"`
	HasMore        bool               `json:"has_more"`
}

type CreateCollectionInput struct {
	ID             string                          `json:"id,omitempty"`
	Name           string                          `json:"name"`
	Icon           string                          `json:"icon,omitempty"`
	Description    string                          `json:"description,omitempty"`
	FolderID       *string                         `json:"folder_id,omitempty"`
	Folder         string                          `json:"folder,omitempty"`
	RecordLayout   string                          `json:"record_layout,omitempty"`
	IsEmbedded     model.FlexBool                  `json:"is_embedded,omitempty"`
	Hidden         model.FlexBool                  `json:"hidden,omitempty"`
	ContentEnabled *bool                           `json:"content_enabled,omitempty"`
	Template       string                          `json:"template,omitempty"` // blank (default) | instant | tasks | reading | tracker
	Properties     []CreateCollectionPropertyInput `json:"properties,omitempty"`
	Views          []CreateCollectionViewInput     `json:"views,omitempty"`
}

type CreateCollectionPropertyInput struct {
	ID         string                     `json:"id,omitempty"`
	Name       string                     `json:"name"`
	Type       string                     `json:"type"`
	Options    []CollectionPropertyOption `json:"options,omitempty"`
	Visibility string                     `json:"visibility,omitempty"` // always_show | hide_when_empty | always_hide
	ConfigJSON json.RawMessage            `json:"config_json,omitempty"`
	SortOrder  string                     `json:"sort_order,omitempty"`
}

type UpdateCollectionPropertyInput struct {
	Name       *string                     `json:"name,omitempty"`
	Type       *string                     `json:"type,omitempty"`
	Options    *[]CollectionPropertyOption `json:"options,omitempty"`
	AddOptions []CollectionPropertyOption  `json:"add_options,omitempty"`
	Visibility *string                     `json:"visibility,omitempty"`
	ConfigJSON *json.RawMessage            `json:"config_json,omitempty"`
	SortOrder  *string                     `json:"sort_order,omitempty"`
}

type CreateCollectionViewInput struct {
	ID               string                     `json:"id,omitempty"`
	Name             string                     `json:"name"`
	ViewType         string                     `json:"view_type,omitempty"` // table | board | gallery | list
	TypeAlias        string                     `json:"type,omitempty"`      // convenience alias for view_type
	GroupBy          string                     `json:"group_by,omitempty"`
	FilterMatch      string                     `json:"filter_match,omitempty"` // and | or
	Filters          []CollectionViewFilterRule `json:"filters,omitempty"`
	Sorts            []CollectionViewSortRule   `json:"sorts,omitempty"`
	VisibleProps     *[]string                  `json:"visible_props,omitempty"`
	FilterJSON       json.RawMessage            `json:"filter_json,omitempty"`
	SortJSON         json.RawMessage            `json:"sort_json,omitempty"`
	VisiblePropsJSON json.RawMessage            `json:"visible_props_json,omitempty"`
	SortOrder        string                     `json:"sort_order,omitempty"`
}

type UpdateCollectionViewInput struct {
	Name             *string                     `json:"name,omitempty"`
	ViewType         *string                     `json:"view_type,omitempty"`
	GroupBy          *string                     `json:"group_by,omitempty"`
	ClearGroupBy     bool                        `json:"clear_group_by,omitempty"`
	FilterMatch      *string                     `json:"filter_match,omitempty"`
	Filters          *[]CollectionViewFilterRule `json:"filters,omitempty"`
	ClearFilters     bool                        `json:"clear_filters,omitempty"`
	Sorts            *[]CollectionViewSortRule   `json:"sorts,omitempty"`
	ClearSorts       bool                        `json:"clear_sorts,omitempty"`
	VisibleProps     *[]string                   `json:"visible_props,omitempty"`
	FilterJSON       *json.RawMessage            `json:"filter_json,omitempty"`
	SortJSON         *json.RawMessage            `json:"sort_json,omitempty"`
	VisiblePropsJSON *json.RawMessage            `json:"visible_props_json,omitempty"`
	SortOrder        *string                     `json:"sort_order,omitempty"`
}

type CreateCollectionRecordInput struct {
	ID          string          `json:"id,omitempty"`
	Title       string          `json:"title"`
	Content     string          `json:"content,omitempty"`
	ContentJSON json.RawMessage `json:"content_json,omitempty"`
	Pinned      model.FlexBool  `json:"pinned,omitempty"`
	Hidden      model.FlexBool  `json:"hidden,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	Properties  map[string]any  `json:"properties,omitempty"`
}

type UpdateCollectionRecordInput struct {
	Title           *string          `json:"title,omitempty"`
	Content         *string          `json:"content,omitempty"`
	ContentJSON     *json.RawMessage `json:"content_json,omitempty"`
	Pinned          *model.FlexBool  `json:"pinned,omitempty"`
	Hidden          *model.FlexBool  `json:"hidden,omitempty"`
	Tags            *[]string        `json:"tags,omitempty"`
	Properties      map[string]any   `json:"properties,omitempty"`
	UnsetProperties []string         `json:"unset_properties,omitempty"`
}

// UpsertCollectionRecordItem describes one record to create or update inside UpsertCollectionRecords.
type UpsertCollectionRecordItem struct {
	ID              string          `json:"id,omitempty"`
	Title           string          `json:"title"`
	Content         *string         `json:"content,omitempty"`
	ContentJSON     json.RawMessage `json:"content_json,omitempty"`
	Pinned          *model.FlexBool `json:"pinned,omitempty"`
	Tags            *[]string       `json:"tags,omitempty"`
	Properties      map[string]any  `json:"properties,omitempty"`
	UnsetProperties []string        `json:"unset_properties,omitempty"`
}

// UpsertCollectionRecordsInput configures a batch idempotent upsert into a Collection.
type UpsertCollectionRecordsInput struct {
	MatchBy       string                       `json:"match_by,omitempty"`       // "title" (default) | "property"
	MatchProperty string                       `json:"match_property,omitempty"` // Property name or ID when matching by external unique key
	Records       []UpsertCollectionRecordItem `json:"records"`
}

// UpsertCollectionRecordOutcome pairs the action ("created" | "updated") with the resulting record.
type UpsertCollectionRecordOutcome struct {
	Action string           `json:"action"` // "created" | "updated"
	Record CollectionRecord `json:"record"`
}

// UpsertCollectionRecordsResult summarizes a batch idempotent Collection upsert.
type UpsertCollectionRecordsResult struct {
	CollectionID   string                          `json:"collection_id"`
	CollectionName string                          `json:"collection_name"`
	MatchBy        string                          `json:"match_by"`
	MatchProperty  string                          `json:"match_property,omitempty"`
	Total          int                             `json:"total"`
	Created        int                             `json:"created"`
	Updated        int                             `json:"updated"`
	Records        []UpsertCollectionRecordOutcome `json:"records"`
}

// --- Resolution Helpers ---

func uuidShortIDCandidateLengths(id string) []int {
	// Standard UUIDv7 encodes a 48-bit millisecond timestamp in chars 0..13 and version '7' at char 14;
	// random bits begin at char 15, so >=18 chars is required to stay unique across items created in the same minute.
	if len(id) == 36 && id[8] == '-' && id[13] == '-' && id[14] == '7' {
		return []int{18, 23, 28, len(id)}
	}
	return []int{8, 12, 18, 23, len(id)}
}

func (ws *workspaceSnapshot) uniqueCollectionShortID(id string) string {
	for _, length := range uuidShortIDCandidateLengths(id) {
		if length >= len(id) {
			return id
		}
		prefix := id[:length]
		count := 0
		for _, d := range ws.databases {
			if strings.HasPrefix(d.ID, prefix) {
				count++
				if count > 1 {
					break
				}
			}
		}
		if count <= 1 {
			return prefix
		}
	}
	return id
}

func uniqueShortIDAmong[T any](id string, items []T, getID func(T) string) string {
	for _, length := range uuidShortIDCandidateLengths(id) {
		if length >= len(id) {
			return id
		}
		prefix := id[:length]
		count := 0
		for _, it := range items {
			if strings.HasPrefix(getID(it), prefix) {
				count++
				if count > 1 {
					break
				}
			}
		}
		if count <= 1 {
			return prefix
		}
	}
	return id
}

func (ws *workspaceSnapshot) resolveCollectionRef(ref string, allowDeleted bool) (*model.Database, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "collection reference is required"}
	}
	// 1. Exact ID match
	if d, ok := ws.dbByID[trimmed]; ok && (allowDeleted || d.DeletedAt == nil) {
		cp := d
		return &cp, nil
	}
	lower := strings.ToLower(trimmed)

	// 2. Case-insensitive Collection name match (prefer active over deleted when allowDeleted is true)
	var activeNameMatches, deletedNameMatches []model.Database
	for _, d := range ws.databases {
		if d.DeletedAt != nil {
			if allowDeleted && strings.ToLower(strings.TrimSpace(d.Name)) == lower {
				deletedNameMatches = append(deletedNameMatches, d)
			}
			continue
		}
		if strings.ToLower(strings.TrimSpace(d.Name)) == lower {
			activeNameMatches = append(activeNameMatches, d)
		}
	}
	if len(activeNameMatches) == 1 {
		cp := activeNameMatches[0]
		return &cp, nil
	}
	if len(activeNameMatches) > 1 {
		return nil, fmt.Errorf("%w: collection name %q matched %d collections", ErrAmbiguousID, ref, len(activeNameMatches))
	}
	if allowDeleted {
		if len(deletedNameMatches) == 1 {
			cp := deletedNameMatches[0]
			return &cp, nil
		}
		if len(deletedNameMatches) > 1 {
			return nil, fmt.Errorf("%w: deleted collection name %q matched %d collections", ErrAmbiguousID, ref, len(deletedNameMatches))
		}
	}

	// 3. Unique UUID prefix match
	var prefixMatches []model.Database
	for _, d := range ws.databases {
		if !allowDeleted && d.DeletedAt != nil {
			continue
		}
		if strings.HasPrefix(strings.ToLower(d.ID), lower) {
			prefixMatches = append(prefixMatches, d)
		}
	}
	if len(prefixMatches) == 1 {
		cp := prefixMatches[0]
		return &cp, nil
	}
	if len(prefixMatches) > 1 {
		return nil, fmt.Errorf("%w: collection prefix %q matched %d collections", ErrAmbiguousID, ref, len(prefixMatches))
	}
	return nil, fmt.Errorf("%w: collection %q", ErrNotFound, ref)
}

func (ws *workspaceSnapshot) collectionProperties(dbID string) []model.PropertyDefinition {
	var out []model.PropertyDefinition
	for _, p := range ws.propDefs {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID {
			continue
		}
		if p.DatabaseID != nil && *p.DatabaseID == dbID {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func (ws *workspaceSnapshot) collectionViews(dbID string) []model.View {
	var out []model.View
	for _, v := range ws.views {
		if v.DeletedAt != nil {
			continue
		}
		if v.DatabaseID != nil && *v.DatabaseID == dbID {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func resolveCollectionPropertyFromList(props []model.PropertyDefinition, ref string) (*model.PropertyDefinition, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "property reference is required"}
	}
	for _, p := range props {
		if p.ID == trimmed {
			cp := p
			return &cp, nil
		}
	}
	lower := strings.ToLower(trimmed)
	var nameMatches []model.PropertyDefinition
	for _, p := range props {
		if strings.ToLower(strings.TrimSpace(p.Name)) == lower {
			nameMatches = append(nameMatches, p)
		}
	}
	if len(nameMatches) == 1 {
		cp := nameMatches[0]
		return &cp, nil
	}
	if len(nameMatches) > 1 {
		return nil, fmt.Errorf("%w: property name %q matched %d properties", ErrAmbiguousID, ref, len(nameMatches))
	}
	var prefixMatches []model.PropertyDefinition
	for _, p := range props {
		if strings.HasPrefix(strings.ToLower(p.ID), lower) {
			prefixMatches = append(prefixMatches, p)
		}
	}
	if len(prefixMatches) == 1 {
		cp := prefixMatches[0]
		return &cp, nil
	}
	if len(prefixMatches) > 1 {
		return nil, fmt.Errorf("%w: property prefix %q matched %d properties", ErrAmbiguousID, ref, len(prefixMatches))
	}
	return nil, fmt.Errorf("%w: property %q", ErrNotFound, ref)
}

func resolveCollectionViewFromList(views []model.View, ref string) (*model.View, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "view reference is required"}
	}
	for _, v := range views {
		if v.ID == trimmed {
			cp := v
			return &cp, nil
		}
	}
	lower := strings.ToLower(trimmed)
	var nameMatches []model.View
	for _, v := range views {
		if strings.ToLower(strings.TrimSpace(v.Name)) == lower {
			nameMatches = append(nameMatches, v)
		}
	}
	if len(nameMatches) == 1 {
		cp := nameMatches[0]
		return &cp, nil
	}
	if len(nameMatches) > 1 {
		return nil, fmt.Errorf("%w: view name %q matched %d views", ErrAmbiguousID, ref, len(nameMatches))
	}
	var prefixMatches []model.View
	for _, v := range views {
		if strings.HasPrefix(strings.ToLower(v.ID), lower) {
			prefixMatches = append(prefixMatches, v)
		}
	}
	if len(prefixMatches) == 1 {
		cp := prefixMatches[0]
		return &cp, nil
	}
	if len(prefixMatches) > 1 {
		return nil, fmt.Errorf("%w: view prefix %q matched %d views", ErrAmbiguousID, ref, len(prefixMatches))
	}
	return nil, fmt.Errorf("%w: view %q", ErrNotFound, ref)
}

func (ws *workspaceSnapshot) resolveCollectionRecordRef(dbID, ref string, allowDeleted bool) (*model.Note, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "record reference is required"}
	}
	var candidates []model.Note
	for _, n := range ws.notes {
		if !allowDeleted && n.DeletedAt != nil {
			continue
		}
		if n.DatabaseID != nil && *n.DatabaseID == dbID {
			candidates = append(candidates, n)
		}
	}
	for _, n := range candidates {
		if n.ID == trimmed {
			cp := n
			return &cp, nil
		}
	}
	lower := strings.ToLower(trimmed)
	var prefixMatches []model.Note
	for _, n := range candidates {
		if strings.HasPrefix(strings.ToLower(n.ID), lower) {
			prefixMatches = append(prefixMatches, n)
		}
	}
	if len(prefixMatches) == 1 {
		cp := prefixMatches[0]
		return &cp, nil
	}
	if len(prefixMatches) > 1 {
		return nil, fmt.Errorf("%w: record prefix %q matched %d records", ErrAmbiguousID, ref, len(prefixMatches))
	}
	var titleMatches []model.Note
	for _, n := range candidates {
		if strings.ToLower(strings.TrimSpace(n.Title)) == lower {
			titleMatches = append(titleMatches, n)
		}
	}
	if len(titleMatches) == 1 {
		cp := titleMatches[0]
		return &cp, nil
	}
	if len(titleMatches) > 1 {
		return nil, fmt.Errorf("%w: record title %q matched %d records", ErrAmbiguousID, ref, len(titleMatches))
	}
	return nil, fmt.Errorf("%w: record %q in collection", ErrNotFound, ref)
}

// --- Desktop-Identical Property & View Schema Encoding/Decoding ---

func isOptionBasedColPropType(t string) bool {
	return t == model.PropTypeSelect || t == model.PropTypeMultiSelect || t == model.PropTypeStatus
}

func newCollectionOptionID() string {
	raw := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
	if len(raw) >= 16 {
		return "opt_" + raw[len(raw)-12:]
	}
	return "opt_" + raw
}

func newCollectionFilterRuleID() string {
	raw := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
	if len(raw) >= 12 {
		return "fr_" + raw[len(raw)-10:]
	}
	return "fr_" + raw
}

func defaultCollectionStatusOptions() []CollectionPropertyOption {
	return []CollectionPropertyOption{
		{ID: "opt_not_started", Label: "Not started", Color: "slate", Group: model.StatusGroupTodo},
		{ID: "opt_in_progress", Label: "In progress", Color: "blue", Group: model.StatusGroupInProgress},
		{ID: "opt_done", Label: "Done", Color: "green", Group: model.StatusGroupComplete},
	}
}

func inferCollectionStatusGroup(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	switch {
	case strings.Contains(l, "done") || strings.Contains(l, "complete") || strings.Contains(l, "finish") || strings.Contains(l, "closed"):
		return model.StatusGroupComplete
	case strings.Contains(l, "not started") || strings.Contains(l, "todo") || strings.Contains(l, "to-do") || strings.Contains(l, "to do") || strings.Contains(l, "backlog"):
		return model.StatusGroupTodo
	default:
		return model.StatusGroupInProgress
	}
}

func effectiveCollectionStatusGroup(opt CollectionPropertyOption) string {
	switch strings.TrimSpace(opt.Group) {
	case model.StatusGroupTodo, model.StatusGroupInProgress, model.StatusGroupComplete:
		return strings.TrimSpace(opt.Group)
	default:
		return inferCollectionStatusGroup(opt.Label)
	}
}

func parseCollectionPropertyOptionsOrdered(cfgJSON string) []CollectionPropertyOption {
	raw := strings.TrimSpace(cfgJSON)
	if raw == "" || raw == "{}" {
		return nil
	}
	var arrForm struct {
		Options []CollectionPropertyOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &arrForm); err == nil && len(arrForm.Options) > 0 {
		for i := range arrForm.Options {
			if arrForm.Options[i].Color == "" {
				arrForm.Options[i].Color = collectionSemanticPalette[i%len(collectionSemanticPalette)]
			}
			if arrForm.Options[i].ID == "" {
				arrForm.Options[i].ID = "opt_" + strconv.Itoa(i+1)
			}
		}
		return arrForm.Options
	}
	var mapForm struct {
		Options map[string]CollectionPropertyOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &mapForm); err == nil && len(mapForm.Options) > 0 {
		out := make([]CollectionPropertyOption, 0, len(mapForm.Options))
		for k, opt := range mapForm.Options {
			if opt.ID == "" {
				opt.ID = k
			}
			if opt.Label == "" {
				opt.Label = k
			}
			if opt.Color == "" {
				opt.Color = "slate"
			}
			out = append(out, opt)
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Label < out[j].Label })
		return out
	}
	return nil
}

func parseCollectionPropertyVisibility(cfgJSON string) string {
	raw := strings.TrimSpace(cfgJSON)
	if raw == "" || raw == "{}" {
		return model.PropVisibilityAlwaysShow
	}
	var obj struct {
		Visibility string `json:"visibility"`
	}
	if json.Unmarshal([]byte(raw), &obj) == nil {
		switch strings.TrimSpace(obj.Visibility) {
		case model.PropVisibilityHideWhenEmpty:
			return model.PropVisibilityHideWhenEmpty
		case model.PropVisibilityAlwaysHide:
			return model.PropVisibilityAlwaysHide
		case model.PropVisibilityAlwaysShow:
			return model.PropVisibilityAlwaysShow
		}
	}
	return model.PropVisibilityAlwaysShow
}

func validateCollectionPropertyVisibility(v string) (string, error) {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return model.PropVisibilityAlwaysShow, nil
	}
	switch trimmed {
	case model.PropVisibilityAlwaysShow, model.PropVisibilityHideWhenEmpty, model.PropVisibilityAlwaysHide:
		return trimmed, nil
	default:
		return "", &BadRequestError{Message: fmt.Sprintf("invalid property visibility %q (expected always_show, hide_when_empty, or always_hide)", v)}
	}
}

func validateRecordLayout(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return model.RecordLayoutRightDetails, nil
	}
	switch trimmed {
	case model.RecordLayoutRightDetails, model.RecordLayoutTopInline:
		return trimmed, nil
	default:
		return "", &BadRequestError{Message: fmt.Sprintf("invalid record_layout %q (expected right_details or top_inline)", raw)}
	}
}

func normalizeCollectionPropertyOptions(propType string, desired []CollectionPropertyOption, existing []CollectionPropertyOption) []CollectionPropertyOption {
	existingByID := make(map[string]CollectionPropertyOption, len(existing))
	existingByLabel := make(map[string]CollectionPropertyOption, len(existing))
	for _, ex := range existing {
		if ex.ID != "" {
			existingByID[ex.ID] = ex
		}
		if lbl := strings.ToLower(strings.TrimSpace(ex.Label)); lbl != "" {
			existingByLabel[lbl] = ex
		}
	}

	out := make([]CollectionPropertyOption, 0, len(desired))
	seenID := make(map[string]bool, len(desired))
	seenLbl := make(map[string]bool, len(desired))
	for i, d := range desired {
		lbl := strings.TrimSpace(d.Label)
		id := strings.TrimSpace(d.ID)
		if lbl == "" && id != "" {
			if ex, ok := existingByID[id]; ok {
				lbl = ex.Label
			} else {
				lbl = id
			}
		}
		if lbl == "" {
			continue
		}
		lowerLbl := strings.ToLower(lbl)
		if seenLbl[lowerLbl] {
			continue
		}

		var matched CollectionPropertyOption
		hasMatch := false
		if id != "" {
			if ex, ok := existingByID[id]; ok {
				matched = ex
				hasMatch = true
			}
		}
		if !hasMatch {
			if ex, ok := existingByLabel[lowerLbl]; ok {
				matched = ex
				hasMatch = true
			}
		}
		if id == "" {
			if hasMatch && matched.ID != "" && !seenID[matched.ID] {
				id = matched.ID
			} else {
				id = newCollectionOptionID()
			}
		}
		for seenID[id] {
			id = newCollectionOptionID()
		}

		color := strings.TrimSpace(d.Color)
		if color == "" {
			if hasMatch && matched.Color != "" {
				color = matched.Color
			} else {
				color = collectionSemanticPalette[i%len(collectionSemanticPalette)]
			}
		}

		opt := CollectionPropertyOption{
			ID:    id,
			Label: lbl,
			Color: color,
			Group: strings.TrimSpace(d.Group),
		}
		if opt.Group == "" && hasMatch && matched.Group != "" {
			opt.Group = matched.Group
		}
		if propType == model.PropTypeStatus {
			opt.Group = effectiveCollectionStatusGroup(opt)
		} else {
			opt.Group = ""
		}

		seenID[opt.ID] = true
		seenLbl[lowerLbl] = true
		out = append(out, opt)
	}
	return out
}

func encodeCollectionPropertyConfig(propType string, opts []CollectionPropertyOption, visibility string) string {
	payload := make(map[string]any, 2)
	if isOptionBasedColPropType(propType) {
		if opts == nil {
			opts = []CollectionPropertyOption{}
		}
		payload["options"] = opts
	}
	if visibility != "" && visibility != model.PropVisibilityAlwaysShow {
		payload["visibility"] = visibility
	}
	if len(payload) == 0 {
		return "{}"
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func buildCollectionPropertyInfo(p model.PropertyDefinition, siblings []model.PropertyDefinition) CollectionPropertyInfo {
	vis := parseCollectionPropertyVisibility(p.ConfigJSON)
	var opts []CollectionPropertyOption
	if isOptionBasedColPropType(p.Type) {
		opts = parseCollectionPropertyOptionsOrdered(p.ConfigJSON)
		if opts == nil {
			opts = []CollectionPropertyOption{}
		}
	}
	return CollectionPropertyInfo{
		ID:         p.ID,
		ShortID:    uniqueShortIDAmong(p.ID, siblings, func(x model.PropertyDefinition) string { return x.ID }),
		DatabaseID: p.DatabaseID,
		Name:       p.Name,
		Type:       p.Type,
		Visibility: vis,
		Options:    opts,
		ConfigJSON: p.ConfigJSON,
		SortOrder:  p.SortOrder,
		CreatedAt:  p.CreatedAt,
		UpdatedAt:  p.UpdatedAt,
		DeletedAt:  p.DeletedAt,
	}
}

func parseCollectionViewFilterConfig(rawJSON string) CollectionViewFilterConfig {
	raw := strings.TrimSpace(rawJSON)
	if raw == "" || raw == "{}" || raw == "[]" || raw == "null" {
		return CollectionViewFilterConfig{MatchMode: "and"}
	}
	var cfg CollectionViewFilterConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return CollectionViewFilterConfig{MatchMode: "and"}
	}
	if strings.ToLower(strings.TrimSpace(cfg.MatchMode)) == "or" {
		cfg.MatchMode = "or"
	} else {
		cfg.MatchMode = "and"
	}
	for i := range cfg.Rules {
		if strings.TrimSpace(cfg.Rules[i].ID) == "" {
			cfg.Rules[i].ID = fmt.Sprintf("fr_%d", i+1)
		}
	}
	return cfg
}

func encodeCollectionViewFilterConfig(cfg CollectionViewFilterConfig) string {
	out := CollectionViewFilterConfig{
		GroupBy: strings.TrimSpace(cfg.GroupBy),
		Rules:   cfg.Rules,
	}
	if strings.ToLower(strings.TrimSpace(cfg.MatchMode)) == "or" {
		out.MatchMode = "or"
	} else if len(out.Rules) > 0 {
		out.MatchMode = "and"
	}
	if out.GroupBy == "" && len(out.Rules) == 0 {
		return "{}"
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func parseCollectionViewSortRules(rawJSON string) []CollectionViewSortRule {
	raw := strings.TrimSpace(rawJSON)
	if raw == "" || raw == "[]" || raw == "{}" || raw == "null" {
		return []CollectionViewSortRule{}
	}
	var rules []CollectionViewSortRule
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return []CollectionViewSortRule{}
	}
	out := make([]CollectionViewSortRule, 0, len(rules))
	for _, r := range rules {
		pid := strings.TrimSpace(r.PropID)
		if pid == "" {
			continue
		}
		dir := "asc"
		if strings.ToLower(strings.TrimSpace(r.Dir)) == "desc" {
			dir = "desc"
		}
		out = append(out, CollectionViewSortRule{PropID: pid, Dir: dir})
	}
	return out
}

func encodeCollectionViewSortRules(rules []CollectionViewSortRule) string {
	if len(rules) == 0 {
		return "[]"
	}
	b, err := json.Marshal(rules)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func parseCollectionVisiblePropsState(
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
) (visiblePropIDs []string, hiddenSet map[string]bool, showEdited bool, showCreated bool, colWidths map[string]float32) {
	hiddenSet = make(map[string]bool)
	showEdited = sysProps.Edited
	showCreated = sysProps.Created

	raw := strings.TrimSpace(view.VisiblePropsJSON)
	if raw == "" || raw == "[]" || raw == "{}" || raw == "null" {
		for _, p := range allProps {
			visiblePropIDs = append(visiblePropIDs, p.ID)
		}
		if visiblePropIDs == nil {
			visiblePropIDs = []string{}
		}
		return visiblePropIDs, hiddenSet, showEdited, showCreated, nil
	}

	if strings.HasPrefix(raw, "{") {
		var cfg collectionVisiblePropsConfig
		if json.Unmarshal([]byte(raw), &cfg) == nil {
			for _, id := range cfg.Hidden {
				hiddenSet[id] = true
			}
			shownSet := make(map[string]bool, len(cfg.Shown))
			for _, id := range cfg.Shown {
				shownSet[id] = true
			}
			for _, p := range allProps {
				if !hiddenSet[p.ID] {
					visiblePropIDs = append(visiblePropIDs, p.ID)
				}
			}
			if hiddenSet[colViewSysPropEdited] {
				showEdited = false
			} else if shownSet[colViewSysPropEdited] {
				showEdited = true
			}
			if hiddenSet[colViewSysPropCreated] {
				showCreated = false
			} else if shownSet[colViewSysPropCreated] {
				showCreated = true
			}
			if visiblePropIDs == nil {
				visiblePropIDs = []string{}
			}
			return visiblePropIDs, hiddenSet, showEdited, showCreated, cfg.ColumnWidths
		}
	}

	if strings.HasPrefix(raw, "[") {
		var legacyIDs []string
		if json.Unmarshal([]byte(raw), &legacyIDs) == nil {
			if len(legacyIDs) == 0 {
				for _, p := range allProps {
					visiblePropIDs = append(visiblePropIDs, p.ID)
				}
				if visiblePropIDs == nil {
					visiblePropIDs = []string{}
				}
				return visiblePropIDs, hiddenSet, showEdited, showCreated, nil
			}
			allow := make(map[string]bool, len(legacyIDs))
			for _, id := range legacyIDs {
				allow[id] = true
			}
			for _, p := range allProps {
				if allow[p.ID] {
					visiblePropIDs = append(visiblePropIDs, p.ID)
				} else {
					hiddenSet[p.ID] = true
				}
			}
			showEdited = allow[colViewSysPropEdited]
			showCreated = allow[colViewSysPropCreated]
			if visiblePropIDs == nil {
				visiblePropIDs = []string{}
			}
			return visiblePropIDs, hiddenSet, showEdited, showCreated, nil
		}
	}

	for _, p := range allProps {
		visiblePropIDs = append(visiblePropIDs, p.ID)
	}
	if visiblePropIDs == nil {
		visiblePropIDs = []string{}
	}
	return visiblePropIDs, hiddenSet, showEdited, showCreated, nil
}

func encodeCollectionVisiblePropsCfg(
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	hiddenSet map[string]bool,
	showEdited bool,
	showCreated bool,
	colWidths map[string]float32,
) string {
	var cfg collectionVisiblePropsConfig
	for _, p := range allProps {
		if hiddenSet[p.ID] {
			cfg.Hidden = append(cfg.Hidden, p.ID)
		}
	}
	if !showEdited && sysProps.Edited {
		cfg.Hidden = append(cfg.Hidden, colViewSysPropEdited)
	} else if showEdited && !sysProps.Edited {
		cfg.Shown = append(cfg.Shown, colViewSysPropEdited)
	}
	if !showCreated && sysProps.Created {
		cfg.Hidden = append(cfg.Hidden, colViewSysPropCreated)
	} else if showCreated && !sysProps.Created {
		cfg.Shown = append(cfg.Shown, colViewSysPropCreated)
	}
	if len(colWidths) > 0 {
		cfg.ColumnWidths = make(map[string]float32, len(colWidths))
		for k, v := range colWidths {
			if v > 0 {
				cfg.ColumnWidths[k] = float32(math.Round(float64(v)))
			}
		}
	}
	if len(cfg.Hidden) == 0 && len(cfg.Shown) == 0 && len(cfg.ColumnWidths) == 0 {
		return "[]"
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func buildCollectionViewInfo(v model.View, sysProps model.CollectionSystemProps, props []model.PropertyDefinition, siblings []model.View) CollectionViewInfo {
	fCfg := parseCollectionViewFilterConfig(v.FilterJSON)
	sorts := parseCollectionViewSortRules(v.SortJSON)
	visIDs, _, _, _, _ := parseCollectionVisiblePropsState(v, sysProps, props)
	filters := fCfg.Rules
	if filters == nil {
		filters = []CollectionViewFilterRule{}
	}
	matchMode := ""
	if len(filters) > 0 {
		matchMode = fCfg.MatchMode
	}
	return CollectionViewInfo{
		ID:               v.ID,
		ShortID:          uniqueShortIDAmong(v.ID, siblings, func(x model.View) string { return x.ID }),
		DatabaseID:       v.DatabaseID,
		Name:             v.Name,
		ViewType:         v.ViewType,
		GroupBy:          fCfg.GroupBy,
		FilterMatch:      matchMode,
		Filters:          filters,
		Sorts:            sorts,
		VisibleProps:     visIDs,
		FilterJSON:       v.FilterJSON,
		SortJSON:         v.SortJSON,
		VisiblePropsJSON: v.VisiblePropsJSON,
		SortOrder:        v.SortOrder,
		CreatedAt:        v.CreatedAt,
		UpdatedAt:        v.UpdatedAt,
		DeletedAt:        v.DeletedAt,
	}
}

func (ws *workspaceSnapshot) buildCollectionDetail(d model.Database) CollectionDetail {
	sysProps := d.ParseSystemProps()
	rawProps := ws.collectionProperties(d.ID)
	rawViews := ws.collectionViews(d.ID)

	propInfos := make([]CollectionPropertyInfo, 0, len(rawProps))
	for _, p := range rawProps {
		propInfos = append(propInfos, buildCollectionPropertyInfo(p, rawProps))
	}
	viewInfos := make([]CollectionViewInfo, 0, len(rawViews))
	for _, v := range rawViews {
		viewInfos = append(viewInfos, buildCollectionViewInfo(v, sysProps, rawProps, rawViews))
	}

	effFolder := ws.resolveNoteFolder(d.FolderID)
	folderPath := ""
	if effFolder != nil {
		folderPath = ws.folderPaths[*effFolder]
	}

	recCount := ws.collectionRecordCount(d.ID)

	return CollectionDetail{
		ID:              d.ID,
		ShortID:         ws.uniqueCollectionShortID(d.ID),
		Name:            d.Name,
		Icon:            d.Icon,
		Description:     d.Description,
		FolderID:        effFolder,
		FolderPath:      folderPath,
		IsEmbedded:      sysProps.IsEmbedded,
		RecordLayout:    sysProps.EffectiveRecordLayout(),
		ContentEnabled:  sysProps.Content,
		RecordCount:     recCount,
		Properties:      propInfos,
		Views:           viewInfos,
		Templates:       ws.collectionTemplates(d.ID),
		SystemPropsJSON: d.SystemPropsJSON,
		SortOrder:       d.SortOrder,
		CreatedAt:       d.CreatedAt,
		UpdatedAt:       d.UpdatedAt,
		HiddenAt:        d.HiddenAt,
		Hidden:          d.HiddenAt != nil,
		EffectiveHidden: ws.isDatabaseEffectiveHidden(d.ID),
		DeletedAt:       d.DeletedAt,
	}
}

// resolveViewFieldRef resolves a property reference inside a view's filter/sort/visible_props:
// accepts "__title__"/"__created__"/"__edited__", custom property UUID/prefix/name, or friendly system field aliases.
func resolveViewFieldRef(props []model.PropertyDefinition, ref string) (string, *model.PropertyDefinition, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return "", nil, &BadRequestError{Message: "view field reference cannot be empty"}
	}
	switch trimmed {
	case colViewSysPropTitle, colViewSysPropCreated, colViewSysPropEdited:
		return trimmed, nil, nil
	}
	if p, err := resolveCollectionPropertyFromList(props, trimmed); err == nil {
		return p.ID, p, nil
	}
	switch strings.ToLower(trimmed) {
	case "title", "name":
		return colViewSysPropTitle, nil, nil
	case "created", "created_time", "created time":
		return colViewSysPropCreated, nil, nil
	case "edited", "updated", "updated_time", "last_edited", "last_edited_time", "last edited", "last edited time":
		return colViewSysPropEdited, nil, nil
	}
	return "", nil, fmt.Errorf("%w: property %q", ErrNotFound, ref)
}

func normalizeFilterOp(raw string) (string, error) {
	op := strings.ToLower(strings.TrimSpace(raw))
	switch op {
	case "=":
		op = "eq"
	case "!=", "<>":
		op = "neq"
	case ">":
		op = "gt"
	case "<":
		op = "lt"
	case ">=":
		op = "gte"
	case "<=":
		op = "lte"
	}
	if !validCollectionFilterOps[op] {
		return "", &BadRequestError{Message: fmt.Sprintf("unsupported filter operator %q", raw)}
	}
	return op, nil
}

func isUnaryColFilterOp(op string) bool {
	switch op {
	case "is_empty", "is_not_empty", "checked", "unchecked":
		return true
	default:
		return false
	}
}

func resolveFilterRulesForCollection(props []model.PropertyDefinition, rules []CollectionViewFilterRule) ([]CollectionViewFilterRule, error) {
	out := make([]CollectionViewFilterRule, 0, len(rules))
	for _, r := range rules {
		propID, propDef, err := resolveViewFieldRef(props, r.PropID)
		if err != nil {
			return nil, err
		}
		op, err := normalizeFilterOp(r.Op)
		if err != nil {
			return nil, err
		}
		val := strings.TrimSpace(r.Value)
		if isUnaryColFilterOp(op) {
			val = ""
		} else if propDef != nil && isOptionBasedColPropType(propDef.Type) && val != "" {
			for _, o := range parseCollectionPropertyOptionsOrdered(propDef.ConfigJSON) {
				if o.ID == val || strings.EqualFold(o.Label, val) {
					val = o.ID
					break
				}
			}
		}
		ruleID := strings.TrimSpace(r.ID)
		if ruleID == "" {
			ruleID = newCollectionFilterRuleID()
		}
		out = append(out, CollectionViewFilterRule{
			ID:     ruleID,
			PropID: propID,
			Op:     op,
			Value:  val,
		})
	}
	return out, nil
}

func resolveSortRulesForCollection(props []model.PropertyDefinition, rules []CollectionViewSortRule) ([]CollectionViewSortRule, error) {
	out := make([]CollectionViewSortRule, 0, len(rules))
	for _, r := range rules {
		propID, _, err := resolveViewFieldRef(props, r.PropID)
		if err != nil {
			return nil, err
		}
		dir := strings.ToLower(strings.TrimSpace(r.Dir))
		if dir == "" {
			dir = "asc"
		}
		if dir != "asc" && dir != "desc" {
			return nil, &BadRequestError{Message: fmt.Sprintf("invalid sort direction %q (expected asc or desc)", r.Dir)}
		}
		out = append(out, CollectionViewSortRule{
			PropID: propID,
			Dir:    dir,
		})
	}
	return out, nil
}

func resolveVisiblePropsJSONForCollection(
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	existingWidths map[string]float32,
	visibleRefs []string,
) (string, error) {
	allow := make(map[string]bool, len(visibleRefs))
	mentionedEdited := false
	mentionedCreated := false
	for _, ref := range visibleRefs {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		id, _, err := resolveViewFieldRef(props, ref)
		if err != nil {
			return "", err
		}
		allow[id] = true
		if id == colViewSysPropEdited {
			mentionedEdited = true
		}
		if id == colViewSysPropCreated {
			mentionedCreated = true
		}
	}
	hiddenSet := make(map[string]bool)
	for _, p := range props {
		if !allow[p.ID] {
			hiddenSet[p.ID] = true
		}
	}
	showEdited := sysProps.Edited
	if mentionedEdited {
		showEdited = true
	}
	showCreated := sysProps.Created
	if mentionedCreated {
		showCreated = true
	}
	return encodeCollectionVisiblePropsCfg(sysProps, props, hiddenSet, showEdited, showCreated, existingWidths), nil
}

// --- 1. Collection CRUD ---

// ListCollections lists Collections ordered by sort_order, optionally including deleted or embedded Collections.
func (s *Service) ListCollections(ctx context.Context, includeDeleted, includeEmbedded bool) ([]CollectionDetail, error) {
	return s.ListCollectionsWithVisibility(ctx, includeDeleted, includeEmbedded, VisibilityAll)
}

// ListCollectionsWithVisibility lists Collections filtered by includeDeleted, includeEmbedded, and visibility.
func (s *Service) ListCollectionsWithVisibility(ctx context.Context, includeDeleted, includeEmbedded bool, vis VisibilityFilter) ([]CollectionDetail, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CollectionDetail, 0, len(ws.databases))
	for _, d := range ws.databases {
		if !includeDeleted && d.DeletedAt != nil {
			continue
		}
		if d.ID == model.DefaultDatabaseID && strings.TrimSpace(d.Name) == "" {
			continue
		}
		sp := d.ParseSystemProps()
		if !includeEmbedded && sp.IsEmbedded {
			continue
		}
		if d.DeletedAt == nil && !vis.Matches(ws.isDatabaseEffectiveHidden(d.ID)) {
			continue
		}
		out = append(out, ws.buildCollectionDetail(d))
	}
	return out, nil
}

// GetCollection fetches a single Collection by UUID, short UUID prefix, or case-insensitive name.
func (s *Service) GetCollection(ctx context.Context, ref string) (*CollectionDetail, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	d, err := ws.resolveCollectionRef(ref, true)
	if err != nil {
		return nil, err
	}
	detail := ws.buildCollectionDetail(*d)
	return &detail, nil
}

// CreateCollection creates a structured blank Collection by default (with 1 default Table view and right_details layout),
// publishing SSE events for both "database" and "view" (plus any starter "property" definitions).
func (s *Service) CreateCollection(ctx context.Context, in CreateCollectionInput) (*CollectionDetail, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "Untitled"
	}
	layout, err := validateRecordLayout(in.RecordLayout)
	if err != nil {
		return nil, err
	}

	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}

	var folderID *string
	folderRef := ""
	if in.FolderID != nil && strings.TrimSpace(*in.FolderID) != "" {
		folderRef = strings.TrimSpace(*in.FolderID)
	} else if strings.TrimSpace(in.Folder) != "" {
		folderRef = strings.TrimSpace(in.Folder)
	}
	if folderRef != "" {
		f, err := ws.resolveFolderRef(folderRef, false)
		if err != nil {
			return nil, err
		}
		id := f.ID
		folderID = &id
	}

	sp := model.DefaultCollectionSystemProps()
	sp.RecordLayout = layout
	sp.IsEmbedded = bool(in.IsEmbedded)
	if in.ContentEnabled != nil {
		sp.Content = *in.ContentEnabled
	}
	sysJSON := model.EncodeCollectionSystemProps(sp)

	tpl := strings.TrimSpace(in.Template)
	if tpl == "" {
		tpl = "blank"
	}

	nowMs := s.nowMs()
	colID := strings.TrimSpace(in.ID)
	if colID == "" {
		colID = model.NewUUIDv7()
	}

	// Prepare & validate all properties (template starter props + inline custom properties) before mutating SQLite.
	var (
		preparedProps []model.PropertyDefinition
		propOrders    []string
	)
	for _, spDef := range starterPropsForTemplate(tpl) {
		cfgJSON := "{}"
		if len(spDef.Options) > 0 {
			raw, _ := json.Marshal(map[string]any{"options": spDef.Options})
			cfgJSON = string(raw)
		}
		so := nextSortOrder(propOrders)
		propOrders = append(propOrders, so)
		dbID := colID
		preparedProps = append(preparedProps, model.PropertyDefinition{
			ID:         model.NewUUIDv7(),
			DatabaseID: &dbID,
			Name:       spDef.Name,
			Type:       spDef.Type,
			ConfigJSON: cfgJSON,
			SortOrder:  so,
			CreatedAt:  nowMs,
			UpdatedAt:  nowMs,
			DeletedAt:  nil,
		})
	}
	for _, propIn := range in.Properties {
		so := strings.TrimSpace(propIn.SortOrder)
		if so == "" {
			so = nextSortOrder(propOrders)
		}
		propDef, err := prepareCollectionPropertyDef(colID, name, propIn, preparedProps, nowMs, so)
		if err != nil {
			return nil, err
		}
		propOrders = append(propOrders, propDef.SortOrder)
		preparedProps = append(preparedProps, propDef)
	}

	// Prepare & validate all views (inline custom views, or default Table view when omitted) before mutating SQLite.
	var (
		preparedViews []model.View
		viewOrders    []string
	)
	if len(in.Views) == 0 {
		dbID := colID
		preparedViews = append(preparedViews, model.View{
			ID:               model.NewUUIDv7(),
			DatabaseID:       &dbID,
			Name:             "Table",
			ViewType:         "table",
			FilterJSON:       "{}",
			SortJSON:         "[]",
			VisiblePropsJSON: "[]",
			SortOrder:        "a0",
			CreatedAt:        nowMs,
			UpdatedAt:        nowMs,
			DeletedAt:        nil,
		})
	} else {
		for _, viewIn := range in.Views {
			so := strings.TrimSpace(viewIn.SortOrder)
			if so == "" {
				so = nextSortOrder(viewOrders)
			}
			vw, err := prepareCollectionView(colID, sp, preparedProps, viewIn, nowMs, so)
			if err != nil {
				return nil, err
			}
			viewOrders = append(viewOrders, vw.SortOrder)
			preparedViews = append(preparedViews, vw)
		}
	}

	var createdDB model.Database
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		dbs, err := tx.ListDatabases(ctx)
		if err != nil {
			return err
		}
		var orders []string
		for _, d := range dbs {
			if d.DeletedAt == nil {
				orders = append(orders, d.SortOrder)
			}
		}
		var hiddenAt *int64
		if bool(in.Hidden) {
			ts := nowMs
			hiddenAt = &ts
		}
		createdDB = model.Database{
			ID:              colID,
			FolderID:        folderID,
			Name:            name,
			Icon:            strings.TrimSpace(in.Icon),
			Description:     strings.TrimSpace(in.Description),
			SystemPropsJSON: sysJSON,
			SortOrder:       nextSortOrder(orders),
			CreatedAt:       nowMs,
			UpdatedAt:       nowMs,
			HiddenAt:        hiddenAt,
			DeletedAt:       nil,
		}
		if err := tx.UpsertDatabase(ctx, createdDB); err != nil {
			return err
		}
		for _, p := range preparedProps {
			if err := tx.UpsertPropertyDef(ctx, p); err != nil {
				return err
			}
		}
		for _, vw := range preparedViews {
			if err := tx.UpsertView(ctx, vw); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.publish("database", createdDB.ID, "upsert")
	for _, p := range preparedProps {
		s.publish("property", p.ID, "upsert")
	}
	for _, vw := range preparedViews {
		s.publish("view", vw.ID, "upsert")
	}
	return s.GetCollection(ctx, createdDB.ID)
}

func prepareCollectionPropertyDef(
	colID, colName string,
	in CreateCollectionPropertyInput,
	existingProps []model.PropertyDefinition,
	nowMs int64,
	sortOrder string,
) (model.PropertyDefinition, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return model.PropertyDefinition{}, &BadRequestError{Message: "property name is required"}
	}
	propType := normalizePropertyTypeKey(in.Type)
	if propType == "" {
		propType = model.PropTypeText
	}
	if !validPropertyTypes[propType] {
		return model.PropertyDefinition{}, &BadRequestError{Message: fmt.Sprintf("unsupported property type %q", in.Type)}
	}
	vis, err := validateCollectionPropertyVisibility(in.Visibility)
	if err != nil {
		return model.PropertyDefinition{}, err
	}
	for _, p := range existingProps {
		if strings.EqualFold(strings.TrimSpace(p.Name), name) {
			return model.PropertyDefinition{}, &BadRequestError{Message: fmt.Sprintf("property %q already exists in collection %q", name, colName)}
		}
	}

	var cfgJSON string
	if len(in.ConfigJSON) > 0 && string(bytes.TrimSpace(in.ConfigJSON)) != "null" {
		rawCfg, err := normalizeJSONStringField(in.ConfigJSON, "{}")
		if err != nil {
			return model.PropertyDefinition{}, &BadRequestError{Message: "invalid config_json: " + err.Error()}
		}
		parsedOpts := parseCollectionPropertyOptionsOrdered(rawCfg)
		parsedVis := parseCollectionPropertyVisibility(rawCfg)
		if strings.TrimSpace(in.Visibility) != "" {
			parsedVis = vis
		}
		if len(in.Options) > 0 {
			parsedOpts = in.Options
		}
		opts := normalizeCollectionPropertyOptions(propType, parsedOpts, nil)
		if propType == model.PropTypeStatus && len(opts) == 0 {
			opts = defaultCollectionStatusOptions()
		}
		cfgJSON = encodeCollectionPropertyConfig(propType, opts, parsedVis)
	} else {
		opts := normalizeCollectionPropertyOptions(propType, in.Options, nil)
		if propType == model.PropTypeStatus && len(opts) == 0 {
			opts = defaultCollectionStatusOptions()
		}
		cfgJSON = encodeCollectionPropertyConfig(propType, opts, vis)
	}

	pid := strings.TrimSpace(in.ID)
	if pid == "" {
		pid = model.NewUUIDv7()
	}
	dbID := colID
	return model.PropertyDefinition{
		ID:         pid,
		DatabaseID: &dbID,
		Name:       name,
		Type:       propType,
		ConfigJSON: cfgJSON,
		SortOrder:  sortOrder,
		CreatedAt:  nowMs,
		UpdatedAt:  nowMs,
		DeletedAt:  nil,
	}, nil
}

func prepareCollectionView(
	colID string,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	in CreateCollectionViewInput,
	nowMs int64,
	sortOrder string,
) (model.View, error) {
	rawVT := strings.TrimSpace(in.ViewType)
	if rawVT == "" {
		rawVT = strings.TrimSpace(in.TypeAlias)
	}
	vt, err := validateCollectionViewType(rawVT)
	if err != nil {
		return model.View{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = defaultViewNameForType(vt)
	}

	fCfg := CollectionViewFilterConfig{MatchMode: "and"}
	if len(in.FilterJSON) > 0 && string(bytes.TrimSpace(in.FilterJSON)) != "null" {
		rawF, err := normalizeJSONStringField(in.FilterJSON, "{}")
		if err != nil {
			return model.View{}, &BadRequestError{Message: "invalid filter_json: " + err.Error()}
		}
		fCfg = parseCollectionViewFilterConfig(rawF)
		if len(fCfg.Rules) > 0 {
			resolved, err := resolveFilterRulesForCollection(props, fCfg.Rules)
			if err != nil {
				return model.View{}, err
			}
			fCfg.Rules = resolved
		}
		if fCfg.GroupBy != "" {
			gp, err := resolveCollectionPropertyFromList(props, fCfg.GroupBy)
			if err != nil {
				return model.View{}, err
			}
			fCfg.GroupBy = gp.ID
		}
	}
	if strings.TrimSpace(in.GroupBy) != "" {
		gp, err := resolveCollectionPropertyFromList(props, in.GroupBy)
		if err != nil {
			return model.View{}, err
		}
		fCfg.GroupBy = gp.ID
	}
	if strings.TrimSpace(in.FilterMatch) != "" {
		m := strings.ToLower(strings.TrimSpace(in.FilterMatch))
		if m != "and" && m != "or" {
			return model.View{}, &BadRequestError{Message: fmt.Sprintf("invalid filter_match %q (expected and or or)", in.FilterMatch)}
		}
		fCfg.MatchMode = m
	}
	if len(in.Filters) > 0 {
		resolved, err := resolveFilterRulesForCollection(props, in.Filters)
		if err != nil {
			return model.View{}, err
		}
		fCfg.Rules = resolved
	}
	filterStr := encodeCollectionViewFilterConfig(fCfg)

	var sortRules []CollectionViewSortRule
	if len(in.SortJSON) > 0 && string(bytes.TrimSpace(in.SortJSON)) != "null" {
		rawS, err := normalizeJSONStringField(in.SortJSON, "[]")
		if err != nil {
			return model.View{}, &BadRequestError{Message: "invalid sort_json: " + err.Error()}
		}
		parsedS := parseCollectionViewSortRules(rawS)
		resolvedS, err := resolveSortRulesForCollection(props, parsedS)
		if err != nil {
			return model.View{}, err
		}
		sortRules = resolvedS
	}
	if len(in.Sorts) > 0 {
		resolvedS, err := resolveSortRulesForCollection(props, in.Sorts)
		if err != nil {
			return model.View{}, err
		}
		sortRules = resolvedS
	}
	sortStr := encodeCollectionViewSortRules(sortRules)

	visStr := "[]"
	if len(in.VisiblePropsJSON) > 0 && string(bytes.TrimSpace(in.VisiblePropsJSON)) != "null" {
		rawV, err := normalizeJSONStringField(in.VisiblePropsJSON, "[]")
		if err != nil {
			return model.View{}, &BadRequestError{Message: "invalid visible_props_json: " + err.Error()}
		}
		visStr = rawV
	}
	if in.VisibleProps != nil {
		encV, err := resolveVisiblePropsJSONForCollection(sysProps, props, nil, *in.VisibleProps)
		if err != nil {
			return model.View{}, err
		}
		visStr = encV
	}

	vid := strings.TrimSpace(in.ID)
	if vid == "" {
		vid = model.NewUUIDv7()
	}
	dbID := colID
	return model.View{
		ID:               vid,
		DatabaseID:       &dbID,
		Name:             name,
		ViewType:         vt,
		FilterJSON:       filterStr,
		SortJSON:         sortStr,
		VisiblePropsJSON: visStr,
		SortOrder:        sortOrder,
		CreatedAt:        nowMs,
		UpdatedAt:        nowMs,
		DeletedAt:        nil,
	}, nil
}

// UpdateCollection updates metadata, folder placement (or root), record_layout, is_embedded, or sort_order on a Collection.
func (s *Service) UpdateCollection(ctx context.Context, ref string, in UpdateDatabaseInput) (*CollectionDetail, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := ws.resolveCollectionRef(ref, false)
	if err != nil {
		return nil, err
	}

	updated := *existing
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" {
			n = "Untitled"
		}
		updated.Name = n
	}
	if in.Icon != nil {
		updated.Icon = strings.TrimSpace(*in.Icon)
	}
	if in.Description != nil {
		updated.Description = strings.TrimSpace(*in.Description)
	}

	if in.MoveToRoot {
		updated.FolderID = nil
	} else if in.Folder != nil {
		fRef := strings.TrimSpace(*in.Folder)
		if fRef == "" {
			updated.FolderID = nil
		} else {
			f, err := ws.resolveFolderRef(fRef, false)
			if err != nil {
				return nil, err
			}
			id := f.ID
			updated.FolderID = &id
		}
	} else if in.HasFolderID {
		if in.FolderID == nil || strings.TrimSpace(*in.FolderID) == "" {
			updated.FolderID = nil
		} else {
			f, err := ws.resolveFolderRef(*in.FolderID, false)
			if err != nil {
				return nil, err
			}
			id := f.ID
			updated.FolderID = &id
		}
	}

	if in.SystemPropsJSON != nil {
		updated.SystemPropsJSON = strings.TrimSpace(*in.SystemPropsJSON)
	}
	if in.RecordLayout != nil || in.IsEmbedded != nil || in.ContentEnabled != nil {
		sp := updated.ParseSystemProps()
		if in.RecordLayout != nil {
			layout, err := validateRecordLayout(*in.RecordLayout)
			if err != nil {
				return nil, err
			}
			sp.RecordLayout = layout
		}
		if in.IsEmbedded != nil {
			sp.IsEmbedded = bool(*in.IsEmbedded)
		}
		if in.ContentEnabled != nil {
			sp.Content = bool(*in.ContentEnabled)
		}
		updated.SystemPropsJSON = model.EncodeCollectionSystemProps(sp)
	}

	if in.SortOrder != nil && strings.TrimSpace(*in.SortOrder) != "" {
		updated.SortOrder = strings.TrimSpace(*in.SortOrder)
	}

	nowMs := s.nowMs()
	if in.Hidden != nil {
		if bool(*in.Hidden) {
			if updated.HiddenAt == nil {
				ts := nowMs
				updated.HiddenAt = &ts
			}
		} else {
			updated.HiddenAt = nil
		}
	}
	updated.UpdatedAt = nowMs
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertDatabase(ctx, updated)
	})
	if err != nil {
		return nil, err
	}
	s.publish("database", updated.ID, "upsert")
	return s.GetCollection(ctx, updated.ID)
}

// DeleteCollection soft-deletes (or permanently deletes) a Collection resolved by ID, prefix, or name.
func (s *Service) DeleteCollection(ctx context.Context, ref string, permanent bool) (*CollectionDetail, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := ws.resolveCollectionRef(ref, permanent)
	if err != nil {
		return nil, err
	}
	if existing.ID == model.SysCollectionMemoryID {
		return nil, &BadRequestError{Code: "system_collection_protected", Message: "built-in Memory collection cannot be deleted"}
	}

	nowMs := s.nowMs()
	snapshot := ws.buildCollectionDetail(*existing)

	if permanent {
		var deletedViewIDs, deletedPropIDs, deletedNoteIDs, deletedTplIDs []string
		err = s.store.WithTx(ctx, func(tx db.Tx) error {
			for _, v := range ws.views {
				if v.DatabaseID != nil && *v.DatabaseID == existing.ID {
					if err := tx.DeleteViewRow(ctx, v.ID); err != nil {
						return err
					}
					deletedViewIDs = append(deletedViewIDs, v.ID)
				}
			}
			for _, p := range ws.propDefs {
				if p.ID != model.SysPropTagsID && p.DatabaseID != nil && *p.DatabaseID == existing.ID {
					if err := tx.DeleteNotePropertyValuesByProp(ctx, p.ID); err != nil {
						return err
					}
					if err := tx.DeletePropertyDefRow(ctx, p.ID); err != nil {
						return err
					}
					deletedPropIDs = append(deletedPropIDs, p.ID)
				}
			}
			for _, n := range ws.notes {
				if n.DatabaseID != nil && *n.DatabaseID == existing.ID {
					if err := tx.DeleteNotePropertyValuesByNote(ctx, n.ID); err != nil {
						return err
					}
					if err := tx.DeleteNoteRow(ctx, n.ID); err != nil {
						return err
					}
					deletedNoteIDs = append(deletedNoteIDs, n.ID)
				}
			}
			for _, tpl := range ws.templates {
				if tpl.DatabaseID != nil && *tpl.DatabaseID == existing.ID {
					deletedTplIDs = append(deletedTplIDs, tpl.ID)
				}
			}
			if err := tx.DeleteTemplatesByDatabase(ctx, existing.ID); err != nil {
				return err
			}
			return tx.DeleteDatabaseRow(ctx, existing.ID)
		})
		if err != nil {
			return nil, err
		}
		for _, nid := range deletedNoteIDs {
			s.publish("note", nid, "delete")
		}
		for _, pid := range deletedPropIDs {
			s.publish("property", pid, "delete")
		}
		for _, vid := range deletedViewIDs {
			s.publish("view", vid, "delete")
		}
		for _, tid := range deletedTplIDs {
			s.publish("template", tid, "delete")
		}
		s.publish("database", existing.ID, "delete")
		snapshot.DeletedAt = &nowMs
		return &snapshot, nil
	}

	updated := *existing
	updated.DeletedAt = &nowMs
	updated.UpdatedAt = nowMs
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertDatabase(ctx, updated)
	})
	if err != nil {
		return nil, err
	}
	s.publish("database", existing.ID, "delete")
	return s.GetCollection(ctx, existing.ID)
}

// RestoreCollection restores a soft-deleted Collection from Trash (falling back to root if its folder was deleted).
func (s *Service) RestoreCollection(ctx context.Context, ref string) (*CollectionDetail, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := ws.resolveCollectionRef(ref, true)
	if err != nil {
		return nil, err
	}
	nowMs := s.nowMs()
	restored := *existing
	restored.DeletedAt = nil
	restored.FolderID = ws.resolveNoteFolder(existing.FolderID)
	restored.UpdatedAt = nowMs
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertDatabase(ctx, restored)
	})
	if err != nil {
		return nil, err
	}
	s.publish("database", restored.ID, "upsert")
	return s.GetCollection(ctx, restored.ID)
}

// --- 2. Property CRUD (All 12 Types + Options + 3-State Visibility) ---

func (s *Service) ListCollectionProperties(ctx context.Context, colRef string) ([]CollectionPropertyInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	props := ws.collectionProperties(col.ID)
	out := make([]CollectionPropertyInfo, 0, len(props))
	for _, p := range props {
		out = append(out, buildCollectionPropertyInfo(p, props))
	}
	return out, nil
}

func (s *Service) CreateCollectionProperty(ctx context.Context, colRef string, in CreateCollectionPropertyInput) (*CollectionPropertyInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, &BadRequestError{Message: "property name is required"}
	}
	propType := normalizePropertyTypeKey(in.Type)
	if propType == "" {
		propType = model.PropTypeText
	}
	if !validPropertyTypes[propType] {
		return nil, &BadRequestError{Message: fmt.Sprintf("unsupported property type %q", in.Type)}
	}
	vis, err := validateCollectionPropertyVisibility(in.Visibility)
	if err != nil {
		return nil, err
	}

	existingProps := ws.collectionProperties(col.ID)
	for _, p := range existingProps {
		if strings.EqualFold(strings.TrimSpace(p.Name), name) {
			return nil, &BadRequestError{Message: fmt.Sprintf("property %q already exists in collection %q", name, col.Name)}
		}
	}

	var cfgJSON string
	if len(in.ConfigJSON) > 0 && string(bytes.TrimSpace(in.ConfigJSON)) != "null" {
		rawCfg, err := normalizeJSONStringField(in.ConfigJSON, "{}")
		if err != nil {
			return nil, &BadRequestError{Message: "invalid config_json: " + err.Error()}
		}
		parsedOpts := parseCollectionPropertyOptionsOrdered(rawCfg)
		parsedVis := parseCollectionPropertyVisibility(rawCfg)
		if strings.TrimSpace(in.Visibility) != "" {
			parsedVis = vis
		}
		if len(in.Options) > 0 {
			parsedOpts = in.Options
		}
		opts := normalizeCollectionPropertyOptions(propType, parsedOpts, nil)
		if propType == model.PropTypeStatus && len(opts) == 0 {
			opts = defaultCollectionStatusOptions()
		}
		cfgJSON = encodeCollectionPropertyConfig(propType, opts, parsedVis)
	} else {
		opts := normalizeCollectionPropertyOptions(propType, in.Options, nil)
		if propType == model.PropTypeStatus && len(opts) == 0 {
			opts = defaultCollectionStatusOptions()
		}
		cfgJSON = encodeCollectionPropertyConfig(propType, opts, vis)
	}

	dbID := col.ID
	created, err := s.CreateProperty(ctx, CreatePropertyInput{
		ID:         in.ID,
		DatabaseID: &dbID,
		Name:       name,
		Type:       propType,
		ConfigJSON: json.RawMessage(cfgJSON),
		SortOrder:  in.SortOrder,
	})
	if err != nil {
		return nil, err
	}
	allAfter := append(existingProps, *created)
	info := buildCollectionPropertyInfo(*created, allAfter)
	return &info, nil
}

func (s *Service) UpdateCollectionProperty(ctx context.Context, colRef, propRef string, in UpdateCollectionPropertyInput) (*CollectionPropertyInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	props := ws.collectionProperties(col.ID)
	existing, err := resolveCollectionPropertyFromList(props, propRef)
	if err != nil {
		return nil, err
	}

	nextName := existing.Name
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" {
			return nil, &BadRequestError{Message: "property name cannot be empty"}
		}
		for _, p := range props {
			if p.ID != existing.ID && strings.EqualFold(strings.TrimSpace(p.Name), n) {
				return nil, &BadRequestError{Message: fmt.Sprintf("property %q already exists in collection %q", n, col.Name)}
			}
		}
		nextName = n
	}

	nextType := existing.Type
	if in.Type != nil {
		t := normalizePropertyTypeKey(*in.Type)
		if !validPropertyTypes[t] {
			return nil, &BadRequestError{Message: fmt.Sprintf("unsupported property type %q", *in.Type)}
		}
		nextType = t
	}

	curOpts := parseCollectionPropertyOptionsOrdered(existing.ConfigJSON)
	curVis := parseCollectionPropertyVisibility(existing.ConfigJSON)

	if in.ConfigJSON != nil {
		rawCfg, err := normalizeJSONStringField(*in.ConfigJSON, "{}")
		if err != nil {
			return nil, &BadRequestError{Message: "invalid config_json: " + err.Error()}
		}
		curOpts = parseCollectionPropertyOptionsOrdered(rawCfg)
		curVis = parseCollectionPropertyVisibility(rawCfg)
	}

	if in.Visibility != nil {
		vis, err := validateCollectionPropertyVisibility(*in.Visibility)
		if err != nil {
			return nil, err
		}
		curVis = vis
	}

	nextOpts := curOpts
	if in.Options != nil {
		nextOpts = normalizeCollectionPropertyOptions(nextType, *in.Options, curOpts)
	} else if len(in.AddOptions) > 0 {
		combined := append(append([]CollectionPropertyOption(nil), curOpts...), in.AddOptions...)
		nextOpts = normalizeCollectionPropertyOptions(nextType, combined, curOpts)
	} else if isOptionBasedColPropType(nextType) {
		nextOpts = normalizeCollectionPropertyOptions(nextType, curOpts, curOpts)
	}
	if nextType == model.PropTypeStatus && len(nextOpts) == 0 && in.Options == nil {
		nextOpts = defaultCollectionStatusOptions()
	}

	cfgRaw := json.RawMessage(encodeCollectionPropertyConfig(nextType, nextOpts, curVis))
	updated, err := s.UpdateProperty(ctx, existing.ID, UpdatePropertyInput{
		Name:       &nextName,
		Type:       &nextType,
		ConfigJSON: &cfgRaw,
		SortOrder:  in.SortOrder,
	})
	if err != nil {
		return nil, err
	}

	for i := range props {
		if props[i].ID == updated.ID {
			props[i] = *updated
		}
	}
	info := buildCollectionPropertyInfo(*updated, props)
	return &info, nil
}

func (s *Service) DeleteCollectionProperty(ctx context.Context, colRef, propRef string, permanent bool) (*CollectionPropertyInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	props := ws.collectionProperties(col.ID)
	existing, err := resolveCollectionPropertyFromList(props, propRef)
	if err != nil {
		return nil, err
	}
	info := buildCollectionPropertyInfo(*existing, props)
	if err := s.DeleteProperty(ctx, existing.ID, permanent); err != nil {
		return nil, err
	}
	nowMs := s.nowMs()
	info.DeletedAt = &nowMs
	return &info, nil
}

// --- 3. Custom View CRUD (table, board, gallery, list, calendar + Filter + Sort + Duplicate + Reorder) ---

func defaultViewNameForType(viewType string) string {
	switch viewType {
	case "board":
		return "Board"
	case "gallery":
		return "Gallery"
	case "list":
		return "List"
	case "calendar":
		return "Calendar"
	default:
		return "Table"
	}
}

func validateCollectionViewType(raw string) (string, error) {
	vt := strings.ToLower(strings.TrimSpace(raw))
	if vt == "" {
		return "table", nil
	}
	if !validCollectionViewTypes[vt] {
		return "", &BadRequestError{Message: fmt.Sprintf("unsupported view_type %q (expected table, board, gallery, list, or calendar)", raw)}
	}
	return vt, nil
}

func (s *Service) ListCollectionViews(ctx context.Context, colRef string) ([]CollectionViewInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	sysProps := col.ParseSystemProps()
	props := ws.collectionProperties(col.ID)
	views := ws.collectionViews(col.ID)
	out := make([]CollectionViewInfo, 0, len(views))
	for _, v := range views {
		out = append(out, buildCollectionViewInfo(v, sysProps, props, views))
	}
	return out, nil
}

func (s *Service) CreateCollectionView(ctx context.Context, colRef string, in CreateCollectionViewInput) (*CollectionViewInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	rawVT := strings.TrimSpace(in.ViewType)
	if rawVT == "" {
		rawVT = strings.TrimSpace(in.TypeAlias)
	}
	vt, err := validateCollectionViewType(rawVT)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = defaultViewNameForType(vt)
	}

	sysProps := col.ParseSystemProps()
	props := ws.collectionProperties(col.ID)
	views := ws.collectionViews(col.ID)

	fCfg := CollectionViewFilterConfig{MatchMode: "and"}
	if len(in.FilterJSON) > 0 && string(bytes.TrimSpace(in.FilterJSON)) != "null" {
		rawF, err := normalizeJSONStringField(in.FilterJSON, "{}")
		if err != nil {
			return nil, &BadRequestError{Message: "invalid filter_json: " + err.Error()}
		}
		fCfg = parseCollectionViewFilterConfig(rawF)
		if len(fCfg.Rules) > 0 {
			resolved, err := resolveFilterRulesForCollection(props, fCfg.Rules)
			if err != nil {
				return nil, err
			}
			fCfg.Rules = resolved
		}
		if fCfg.GroupBy != "" {
			gp, err := resolveCollectionPropertyFromList(props, fCfg.GroupBy)
			if err != nil {
				return nil, err
			}
			fCfg.GroupBy = gp.ID
		}
	}
	if strings.TrimSpace(in.GroupBy) != "" {
		gp, err := resolveCollectionPropertyFromList(props, in.GroupBy)
		if err != nil {
			return nil, err
		}
		fCfg.GroupBy = gp.ID
	}
	if strings.TrimSpace(in.FilterMatch) != "" {
		m := strings.ToLower(strings.TrimSpace(in.FilterMatch))
		if m != "and" && m != "or" {
			return nil, &BadRequestError{Message: fmt.Sprintf("invalid filter_match %q (expected and or or)", in.FilterMatch)}
		}
		fCfg.MatchMode = m
	}
	if len(in.Filters) > 0 {
		resolved, err := resolveFilterRulesForCollection(props, in.Filters)
		if err != nil {
			return nil, err
		}
		fCfg.Rules = resolved
	}
	filterStr := encodeCollectionViewFilterConfig(fCfg)

	var sortRules []CollectionViewSortRule
	if len(in.SortJSON) > 0 && string(bytes.TrimSpace(in.SortJSON)) != "null" {
		rawS, err := normalizeJSONStringField(in.SortJSON, "[]")
		if err != nil {
			return nil, &BadRequestError{Message: "invalid sort_json: " + err.Error()}
		}
		parsedS := parseCollectionViewSortRules(rawS)
		resolvedS, err := resolveSortRulesForCollection(props, parsedS)
		if err != nil {
			return nil, err
		}
		sortRules = resolvedS
	}
	if len(in.Sorts) > 0 {
		resolvedS, err := resolveSortRulesForCollection(props, in.Sorts)
		if err != nil {
			return nil, err
		}
		sortRules = resolvedS
	}
	sortStr := encodeCollectionViewSortRules(sortRules)

	visStr := "[]"
	if len(in.VisiblePropsJSON) > 0 && string(bytes.TrimSpace(in.VisiblePropsJSON)) != "null" {
		rawV, err := normalizeJSONStringField(in.VisiblePropsJSON, "[]")
		if err != nil {
			return nil, &BadRequestError{Message: "invalid visible_props_json: " + err.Error()}
		}
		visStr = rawV
	}
	if in.VisibleProps != nil {
		encV, err := resolveVisiblePropsJSONForCollection(sysProps, props, nil, *in.VisibleProps)
		if err != nil {
			return nil, err
		}
		visStr = encV
	}

	dbID := col.ID
	created, err := s.CreateView(ctx, CreateViewInput{
		ID:               in.ID,
		DatabaseID:       &dbID,
		Name:             name,
		ViewType:         vt,
		FilterJSON:       json.RawMessage(filterStr),
		SortJSON:         json.RawMessage(sortStr),
		VisiblePropsJSON: json.RawMessage(visStr),
		SortOrder:        in.SortOrder,
	})
	if err != nil {
		return nil, err
	}
	allViews := append(views, *created)
	info := buildCollectionViewInfo(*created, sysProps, props, allViews)
	return &info, nil
}

func (s *Service) UpdateCollectionView(ctx context.Context, colRef, viewRef string, in UpdateCollectionViewInput) (*CollectionViewInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	sysProps := col.ParseSystemProps()
	props := ws.collectionProperties(col.ID)
	views := ws.collectionViews(col.ID)
	existing, err := resolveCollectionViewFromList(views, viewRef)
	if err != nil {
		return nil, err
	}

	patch := UpdateViewInput{
		SortOrder: in.SortOrder,
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" {
			return nil, &BadRequestError{Message: "view name cannot be empty"}
		}
		patch.Name = &n
	}
	if in.ViewType != nil {
		vt, err := validateCollectionViewType(*in.ViewType)
		if err != nil {
			return nil, err
		}
		patch.ViewType = &vt
	}

	filterTouched := in.FilterJSON != nil || in.GroupBy != nil || in.ClearGroupBy || in.FilterMatch != nil || in.Filters != nil || in.ClearFilters
	if filterTouched {
		fCfg := parseCollectionViewFilterConfig(existing.FilterJSON)
		if in.FilterJSON != nil {
			rawF, err := normalizeJSONStringField(*in.FilterJSON, "{}")
			if err != nil {
				return nil, &BadRequestError{Message: "invalid filter_json: " + err.Error()}
			}
			fCfg = parseCollectionViewFilterConfig(rawF)
			if len(fCfg.Rules) > 0 {
				resolved, err := resolveFilterRulesForCollection(props, fCfg.Rules)
				if err != nil {
					return nil, err
				}
				fCfg.Rules = resolved
			}
			if fCfg.GroupBy != "" {
				gp, err := resolveCollectionPropertyFromList(props, fCfg.GroupBy)
				if err != nil {
					return nil, err
				}
				fCfg.GroupBy = gp.ID
			}
		}
		if in.ClearGroupBy {
			fCfg.GroupBy = ""
		} else if in.GroupBy != nil {
			gb := strings.TrimSpace(*in.GroupBy)
			if gb == "" {
				fCfg.GroupBy = ""
			} else {
				gp, err := resolveCollectionPropertyFromList(props, gb)
				if err != nil {
					return nil, err
				}
				fCfg.GroupBy = gp.ID
			}
		}
		if in.ClearFilters {
			fCfg.Rules = nil
			fCfg.MatchMode = "and"
		} else if in.Filters != nil {
			resolved, err := resolveFilterRulesForCollection(props, *in.Filters)
			if err != nil {
				return nil, err
			}
			fCfg.Rules = resolved
		}
		if in.FilterMatch != nil {
			m := strings.ToLower(strings.TrimSpace(*in.FilterMatch))
			if m != "and" && m != "or" {
				return nil, &BadRequestError{Message: fmt.Sprintf("invalid filter_match %q (expected and or or)", *in.FilterMatch)}
			}
			fCfg.MatchMode = m
		}
		encF := json.RawMessage(encodeCollectionViewFilterConfig(fCfg))
		patch.FilterJSON = &encF
	}

	if in.ClearSorts {
		emptyS := json.RawMessage("[]")
		patch.SortJSON = &emptyS
	} else if in.Sorts != nil {
		resolvedS, err := resolveSortRulesForCollection(props, *in.Sorts)
		if err != nil {
			return nil, err
		}
		encS := json.RawMessage(encodeCollectionViewSortRules(resolvedS))
		patch.SortJSON = &encS
	} else if in.SortJSON != nil {
		rawS, err := normalizeJSONStringField(*in.SortJSON, "[]")
		if err != nil {
			return nil, &BadRequestError{Message: "invalid sort_json: " + err.Error()}
		}
		resolvedS, err := resolveSortRulesForCollection(props, parseCollectionViewSortRules(rawS))
		if err != nil {
			return nil, err
		}
		encS := json.RawMessage(encodeCollectionViewSortRules(resolvedS))
		patch.SortJSON = &encS
	}

	if in.VisibleProps != nil {
		_, _, _, _, curWidths := parseCollectionVisiblePropsState(*existing, sysProps, props)
		encV, err := resolveVisiblePropsJSONForCollection(sysProps, props, curWidths, *in.VisibleProps)
		if err != nil {
			return nil, err
		}
		rawV := json.RawMessage(encV)
		patch.VisiblePropsJSON = &rawV
	} else if in.VisiblePropsJSON != nil {
		rawV, err := normalizeJSONStringField(*in.VisiblePropsJSON, "[]")
		if err != nil {
			return nil, &BadRequestError{Message: "invalid visible_props_json: " + err.Error()}
		}
		encV := json.RawMessage(rawV)
		patch.VisiblePropsJSON = &encV
	}

	updated, err := s.UpdateView(ctx, existing.ID, patch)
	if err != nil {
		return nil, err
	}
	for i := range views {
		if views[i].ID == updated.ID {
			views[i] = *updated
		}
	}
	info := buildCollectionViewInfo(*updated, sysProps, props, views)
	return &info, nil
}

func (s *Service) DuplicateCollectionView(ctx context.Context, colRef, viewRef, newName string) (*CollectionViewInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	sysProps := col.ParseSystemProps()
	props := ws.collectionProperties(col.ID)
	views := ws.collectionViews(col.ID)
	src, err := resolveCollectionViewFromList(views, viewRef)
	if err != nil {
		return nil, err
	}

	name := strings.TrimSpace(newName)
	if name == "" {
		base := strings.TrimSpace(src.Name)
		if base == "" {
			base = defaultViewNameForType(src.ViewType)
		}
		name = base + " copy"
	}

	dbID := col.ID
	created, err := s.CreateView(ctx, CreateViewInput{
		DatabaseID:       &dbID,
		Name:             name,
		ViewType:         src.ViewType,
		FilterJSON:       json.RawMessage(src.FilterJSON),
		SortJSON:         json.RawMessage(src.SortJSON),
		VisiblePropsJSON: json.RawMessage(src.VisiblePropsJSON),
	})
	if err != nil {
		return nil, err
	}
	allViews := append(views, *created)
	info := buildCollectionViewInfo(*created, sysProps, props, allViews)
	return &info, nil
}

func (s *Service) ReorderCollectionViews(ctx context.Context, colRef string, orderedViewRefs []string) ([]CollectionViewInfo, error) {
	if len(orderedViewRefs) == 0 {
		return nil, &BadRequestError{Message: "ordered view references are required"}
	}
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	sysProps := col.ParseSystemProps()
	props := ws.collectionProperties(col.ID)
	views := ws.collectionViews(col.ID)

	ordered := make([]model.View, 0, len(views))
	seen := make(map[string]bool, len(views))
	for _, ref := range orderedViewRefs {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		v, err := resolveCollectionViewFromList(views, ref)
		if err != nil {
			return nil, err
		}
		if seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		ordered = append(ordered, *v)
	}
	for _, v := range views {
		if !seen[v.ID] {
			ordered = append(ordered, v)
		}
	}

	nowMs := s.nowMs()
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		for i := range ordered {
			ordered[i].SortOrder = fmt.Sprintf("a%04d", i)
			ordered[i].UpdatedAt = nowMs
			if err := tx.UpsertView(ctx, ordered[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	out := make([]CollectionViewInfo, 0, len(ordered))
	for _, v := range ordered {
		s.publish("view", v.ID, "upsert")
		out = append(out, buildCollectionViewInfo(v, sysProps, props, ordered))
	}
	s.publish("database", col.ID, "upsert")
	return out, nil
}

func (s *Service) DeleteCollectionView(ctx context.Context, colRef, viewRef string, permanent bool) (*CollectionViewInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	sysProps := col.ParseSystemProps()
	props := ws.collectionProperties(col.ID)
	views := ws.collectionViews(col.ID)
	existing, err := resolveCollectionViewFromList(views, viewRef)
	if err != nil {
		return nil, err
	}
	if len(views) <= 1 {
		return nil, &BadRequestError{Code: "last_view", Message: "cannot delete the last remaining view of a collection"}
	}
	info := buildCollectionViewInfo(*existing, sysProps, props, views)
	if err := s.DeleteView(ctx, existing.ID, permanent); err != nil {
		return nil, err
	}
	nowMs := s.nowMs()
	info.DeletedAt = &nowMs
	return &info, nil
}

// --- 4. Collection Record Operations & View Filter/Sort Evaluation ---

func decodeColCellRaw(propType, valueJSON string) (textVal string, boolVal bool) {
	raw := strings.TrimSpace(valueJSON)
	if raw == "" || raw == "null" {
		return "", false
	}
	switch propType {
	case model.PropTypeCheckbox:
		var b bool
		if json.Unmarshal([]byte(raw), &b) == nil {
			return "", b
		}
		return "", raw == "true" || raw == "1"
	case model.PropTypeNumber:
		var f float64
		if json.Unmarshal([]byte(raw), &f) == nil {
			return strconv.FormatFloat(f, 'f', -1, 64), false
		}
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	default:
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	}
}

func formatColDayKey(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02")
}

func normalizeColFilterDateKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[:10]
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006/01/02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return s
}

func colSelectOptionMatchesFilter(opts []CollectionPropertyOption, cellRaw, wantRaw string) bool {
	c := strings.TrimSpace(cellRaw)
	w := strings.TrimSpace(wantRaw)
	if c == "" || w == "" {
		return false
	}
	if strings.EqualFold(c, w) {
		return true
	}
	var cellID, cellLbl, wantID, wantLbl string
	for _, o := range opts {
		if o.ID == c || strings.EqualFold(o.Label, c) {
			cellID = o.ID
			cellLbl = o.Label
		}
		if o.ID == w || strings.EqualFold(o.Label, w) {
			wantID = o.ID
			wantLbl = o.Label
		}
	}
	if cellID != "" && wantID != "" && cellID == wantID {
		return true
	}
	if cellLbl != "" && wantLbl != "" && strings.EqualFold(cellLbl, wantLbl) {
		return true
	}
	return false
}

func resolveColOptionLabel(opts []CollectionPropertyOption, val string) string {
	v := strings.TrimSpace(val)
	if v == "" {
		return ""
	}
	for _, o := range opts {
		if o.ID == v || o.Label == v {
			return o.Label
		}
	}
	return v
}

func isColFilterRuleEffective(r CollectionViewFilterRule) bool {
	if strings.TrimSpace(r.PropID) == "" || strings.TrimSpace(r.Op) == "" {
		return false
	}
	if isUnaryColFilterOp(r.Op) {
		return true
	}
	return strings.TrimSpace(r.Value) != ""
}

func evalColFilterRule(
	row NoteSummary,
	propByID map[string]model.PropertyDefinition,
	optsByID map[string][]CollectionPropertyOption,
	rowVals map[string]model.NotePropertyValue,
	rule CollectionViewFilterRule,
) bool {
	op := strings.TrimSpace(rule.Op)
	want := strings.TrimSpace(rule.Value)

	evalText := func(raw string) bool {
		trimmed := strings.TrimSpace(raw)
		switch op {
		case "is_empty":
			return trimmed == ""
		case "is_not_empty":
			return trimmed != ""
		}
		vl := strings.ToLower(trimmed)
		wl := strings.ToLower(want)
		switch op {
		case "contains":
			return strings.Contains(vl, wl)
		case "not_contains":
			return !strings.Contains(vl, wl)
		case "is", "eq":
			return vl == wl
		case "is_not", "neq":
			return vl != wl
		case "starts_with":
			return strings.HasPrefix(vl, wl)
		default:
			return true
		}
	}

	evalDate := func(dateKey string) bool {
		switch op {
		case "is_empty":
			return dateKey == ""
		case "is_not_empty":
			return dateKey != ""
		}
		wantKey := normalizeColFilterDateKey(want)
		if wantKey == "" {
			return true
		}
		if dateKey == "" {
			return false
		}
		switch op {
		case "is", "eq":
			return dateKey == wantKey
		case "before", "lt":
			return dateKey < wantKey
		case "after", "gt":
			return dateKey > wantKey
		case "lte":
			return dateKey <= wantKey
		case "gte":
			return dateKey >= wantKey
		default:
			return true
		}
	}

	switch rule.PropID {
	case colViewSysPropTitle:
		return evalText(row.Title)
	case colViewSysPropCreated:
		return evalDate(formatColDayKey(row.CreatedAt))
	case colViewSysPropEdited:
		return evalDate(formatColDayKey(row.UpdatedAt))
	}

	prop, ok := propByID[rule.PropID]
	if !ok {
		return true
	}
	pv := rowVals[prop.ID]

	switch prop.Type {
	case model.PropTypeCreatedTime:
		return evalDate(formatColDayKey(row.CreatedAt))
	case model.PropTypeUpdatedTime, "last_edited_time":
		return evalDate(formatColDayKey(row.UpdatedAt))
	case model.PropTypeDate:
		txt, _ := decodeColCellRaw("date", pv.ValueJSON)
		return evalDate(normalizeColFilterDateKey(txt))
	case model.PropTypeCheckbox:
		_, b := decodeColCellRaw("checkbox", pv.ValueJSON)
		switch op {
		case "checked":
			return b
		case "unchecked":
			return !b
		case "is", "eq":
			return (strings.EqualFold(want, "true") && b) || (strings.EqualFold(want, "false") && !b)
		default:
			return true
		}
	case model.PropTypeSelect, model.PropTypeStatus:
		txt, _ := decodeColCellRaw(prop.Type, pv.ValueJSON)
		trimmed := strings.TrimSpace(txt)
		switch op {
		case "is_empty":
			return trimmed == ""
		case "is_not_empty":
			return trimmed != ""
		}
		opts := optsByID[prop.ID]
		matched := colSelectOptionMatchesFilter(opts, trimmed, want)
		if op == "is_not" || op == "neq" {
			return !matched
		}
		return matched
	case model.PropTypeMultiSelect:
		ids := extractActiveMultiSelectIDs(pv.ValueJSON)
		switch op {
		case "is_empty":
			return len(ids) == 0
		case "is_not_empty":
			return len(ids) > 0
		}
		opts := optsByID[prop.ID]
		hasOpt := false
		for _, id := range ids {
			if colSelectOptionMatchesFilter(opts, id, want) {
				hasOpt = true
				break
			}
		}
		if op == "not_contains" {
			return !hasOpt
		}
		return hasOpt
	case model.PropTypeNumber:
		txt, _ := decodeColCellRaw("number", pv.ValueJSON)
		trimmed := strings.TrimSpace(txt)
		switch op {
		case "is_empty":
			return trimmed == ""
		case "is_not_empty":
			return trimmed != ""
		}
		wantNum, errWant := strconv.ParseFloat(want, 64)
		if errWant != nil {
			return true
		}
		gotNum, errGot := strconv.ParseFloat(trimmed, 64)
		if trimmed == "" || errGot != nil {
			return op == "neq" || op == "is_not"
		}
		switch op {
		case "eq", "is":
			return gotNum == wantNum
		case "neq", "is_not":
			return gotNum != wantNum
		case "gt":
			return gotNum > wantNum
		case "lt":
			return gotNum < wantNum
		case "gte":
			return gotNum >= wantNum
		case "lte":
			return gotNum <= wantNum
		default:
			return true
		}
	default:
		txt, _ := decodeColCellRaw(prop.Type, pv.ValueJSON)
		return evalText(txt)
	}
}

func filterColRows(
	rows []NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	cfg CollectionViewFilterConfig,
) []NoteSummary {
	var effective []CollectionViewFilterRule
	for _, r := range cfg.Rules {
		if isColFilterRuleEffective(r) {
			effective = append(effective, r)
		}
	}
	if len(effective) == 0 {
		return rows
	}
	propByID := make(map[string]model.PropertyDefinition, len(props))
	optsByID := make(map[string][]CollectionPropertyOption, len(props))
	for _, p := range props {
		propByID[p.ID] = p
		if isOptionBasedColPropType(p.Type) {
			optsByID[p.ID] = parseCollectionPropertyOptionsOrdered(p.ConfigJSON)
		}
	}
	isOR := strings.ToLower(strings.TrimSpace(cfg.MatchMode)) == "or"
	out := make([]NoteSummary, 0, len(rows))
	for _, row := range rows {
		rowVals := valMap[row.ID]
		matched := !isOR
		for _, rule := range effective {
			ok := evalColFilterRule(row, propByID, optsByID, rowVals, rule)
			if isOR {
				if ok {
					matched = true
					break
				}
			} else if !ok {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, row)
		}
	}
	return out
}

type colSortKind uint8

const (
	colSortNone colSortKind = iota
	colSortTitle
	colSortInt64
	colSortBool
	colSortNumber
	colSortString
)

type colSortKey struct {
	kind  colSortKind
	empty bool
	i64   int64
	b     bool
	num   float64
	numOK bool
	s     string
	raw   string
}

func sortColRows(
	rows []NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	sortRules []CollectionViewSortRule,
) []NoteSummary {
	if len(sortRules) == 0 {
		out := append([]NoteSummary(nil), rows...)
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].UpdatedAt != out[j].UpdatedAt {
				return out[i].UpdatedAt > out[j].UpdatedAt
			}
			return out[i].CreatedAt > out[j].CreatedAt
		})
		return out
	}

	propByID := make(map[string]model.PropertyDefinition, len(props))
	optsByID := make(map[string][]CollectionPropertyOption, len(props))
	for _, p := range props {
		propByID[p.ID] = p
		if isOptionBasedColPropType(p.Type) {
			optsByID[p.ID] = parseCollectionPropertyOptionsOrdered(p.ConfigJSON)
		}
	}

	// Precompute sort keys once per row (Schwartzian transform) to avoid O(R log R) JSON decoding.
	type sortEntry struct {
		row  NoteSummary
		keys []colSortKey
	}
	nRules := len(sortRules)
	keySlab := make([]colSortKey, len(rows)*nRules)
	entries := make([]sortEntry, len(rows))

	for i, row := range rows {
		keys := keySlab[i*nRules : (i+1)*nRules]
		rowVals := valMap[row.ID]
		for rIdx, sr := range sortRules {
			switch sr.PropID {
			case colViewSysPropTitle:
				keys[rIdx] = colSortKey{
					kind: colSortTitle,
					s:    strings.ToLower(strings.TrimSpace(row.Title)),
					raw:  row.Title,
				}
				continue
			case colViewSysPropCreated:
				keys[rIdx] = colSortKey{kind: colSortInt64, i64: row.CreatedAt}
				continue
			case colViewSysPropEdited:
				keys[rIdx] = colSortKey{kind: colSortInt64, i64: row.UpdatedAt}
				continue
			}

			prop, ok := propByID[sr.PropID]
			if !ok {
				continue
			}
			pv := rowVals[prop.ID]
			switch prop.Type {
			case model.PropTypeCreatedTime:
				keys[rIdx] = colSortKey{kind: colSortInt64, i64: row.CreatedAt}
			case model.PropTypeUpdatedTime, "last_edited_time":
				keys[rIdx] = colSortKey{kind: colSortInt64, i64: row.UpdatedAt}
			case model.PropTypeCheckbox:
				_, bv := decodeColCellRaw("checkbox", pv.ValueJSON)
				keys[rIdx] = colSortKey{kind: colSortBool, b: bv}
			case model.PropTypeNumber:
				txt, _ := decodeColCellRaw("number", pv.ValueJSON)
				txt = strings.TrimSpace(txt)
				if txt == "" {
					keys[rIdx] = colSortKey{kind: colSortNumber, empty: true}
				} else {
					f, fErr := strconv.ParseFloat(txt, 64)
					keys[rIdx] = colSortKey{kind: colSortNumber, num: f, numOK: fErr == nil, s: txt}
				}
			case model.PropTypeDate:
				dv, _ := decodeColCellRaw("date", pv.ValueJSON)
				dv = normalizeColFilterDateKey(dv)
				keys[rIdx] = colSortKey{kind: colSortString, empty: dv == "", s: dv}
			case model.PropTypeSelect, model.PropTypeStatus:
				txt, _ := decodeColCellRaw(prop.Type, pv.ValueJSON)
				lbl := resolveColOptionLabel(optsByID[prop.ID], txt)
				keys[rIdx] = colSortKey{kind: colSortString, empty: lbl == "", s: strings.ToLower(lbl)}
			case model.PropTypeMultiSelect:
				ids := extractActiveMultiSelectIDs(pv.ValueJSON)
				if len(ids) == 0 {
					keys[rIdx] = colSortKey{kind: colSortString, empty: true}
				} else {
					opts := optsByID[prop.ID]
					lbls := make([]string, 0, len(ids))
					for _, id := range ids {
						if l := resolveColOptionLabel(opts, id); l != "" {
							lbls = append(lbls, strings.ToLower(l))
						}
					}
					keys[rIdx] = colSortKey{kind: colSortString, s: strings.Join(lbls, ",")}
				}
			default:
				txt, _ := decodeColCellRaw(prop.Type, pv.ValueJSON)
				txt = strings.TrimSpace(txt)
				keys[rIdx] = colSortKey{kind: colSortString, empty: txt == "", s: strings.ToLower(txt)}
			}
		}
		entries[i] = sortEntry{row: row, keys: keys}
	}

	sort.SliceStable(entries, func(i, j int) bool {
		ea, eb := &entries[i], &entries[j]
		for rIdx, sr := range sortRules {
			ka, kb := ea.keys[rIdx], eb.keys[rIdx]
			cmp := 0
			switch ka.kind {
			case colSortTitle:
				if ka.s != kb.s {
					cmp = strings.Compare(ka.s, kb.s)
				} else {
					cmp = strings.Compare(ka.raw, kb.raw)
				}
			case colSortInt64:
				if ka.i64 < kb.i64 {
					cmp = -1
				} else if ka.i64 > kb.i64 {
					cmp = 1
				}
			case colSortBool:
				if ka.b != kb.b {
					if !ka.b {
						cmp = -1
					} else {
						cmp = 1
					}
				}
			case colSortNumber:
				if ka.empty != kb.empty {
					return !ka.empty
				}
				if !ka.empty {
					if ka.numOK && kb.numOK {
						if ka.num < kb.num {
							cmp = -1
						} else if ka.num > kb.num {
							cmp = 1
						}
					} else {
						cmp = strings.Compare(ka.s, kb.s)
					}
				}
			case colSortString:
				if ka.empty != kb.empty {
					return !ka.empty
				}
				if !ka.empty {
					cmp = strings.Compare(ka.s, kb.s)
				}
			}
			if cmp != 0 {
				if sr.Dir == "desc" {
					return cmp > 0
				}
				return cmp < 0
			}
		}
		if ea.row.UpdatedAt != eb.row.UpdatedAt {
			return ea.row.UpdatedAt > eb.row.UpdatedAt
		}
		return ea.row.ID < eb.row.ID
	})

	out := make([]NoteSummary, len(entries))
	for i := range entries {
		out[i] = entries[i].row
	}
	return out
}

type collectionRecordSchema struct {
	propByID map[string]model.PropertyDefinition
	optsByID map[string][]CollectionPropertyOption
}

func newCollectionRecordSchema(props []model.PropertyDefinition) collectionRecordSchema {
	s := collectionRecordSchema{
		propByID: make(map[string]model.PropertyDefinition, len(props)),
		optsByID: make(map[string][]CollectionPropertyOption, len(props)),
	}
	for _, p := range props {
		s.propByID[p.ID] = p
		if isOptionBasedColPropType(p.Type) {
			s.optsByID[p.ID] = parseCollectionPropertyOptionsOrdered(p.ConfigJSON)
		}
	}
	return s
}

func (ws *workspaceSnapshot) buildCollectionRecord(
	n model.Note,
	props []model.PropertyDefinition,
	includeBody bool,
) CollectionRecord {
	return ws.buildCollectionRecordWithSchema(n, props, newCollectionRecordSchema(props), includeBody)
}

func (ws *workspaceSnapshot) buildCollectionRecordWithSchema(
	n model.Note,
	props []model.PropertyDefinition,
	schema collectionRecordSchema,
	includeBody bool,
) CollectionRecord {
	summary := ws.buildNoteSummary(n)
	summary.ShortID = ws.uniqueRecordShortID(n.ID)
	propByID := schema.propByID
	optsByID := schema.optsByID

	propMap := make(map[string]any)
	valByID := make(map[string]model.NotePropertyValue)

	for _, pv := range ws.valsByNote[n.ID] {
		if pv.DeletedAt != nil || pv.PropertyID == model.SysPropTagsID {
			continue
		}
		p, ok := propByID[pv.PropertyID]
		if !ok {
			continue
		}
		valByID[p.ID] = pv
		switch p.Type {
		case model.PropTypeCheckbox:
			_, b := decodeColCellRaw("checkbox", pv.ValueJSON)
			propMap[p.Name] = b
		case model.PropTypeNumber:
			txt, _ := decodeColCellRaw("number", pv.ValueJSON)
			if f, err := strconv.ParseFloat(strings.TrimSpace(txt), 64); err == nil {
				propMap[p.Name] = f
			} else if strings.TrimSpace(txt) != "" {
				propMap[p.Name] = txt
			}
		case model.PropTypeSelect, model.PropTypeStatus:
			txt, _ := decodeColCellRaw(p.Type, pv.ValueJSON)
			if lbl := resolveColOptionLabel(optsByID[p.ID], txt); lbl != "" {
				propMap[p.Name] = lbl
			}
		case model.PropTypeMultiSelect:
			ids := extractActiveMultiSelectIDs(pv.ValueJSON)
			if len(ids) > 0 {
				lbls := make([]string, 0, len(ids))
				for _, id := range ids {
					if lbl := resolveColOptionLabel(optsByID[p.ID], id); lbl != "" {
						lbls = append(lbls, lbl)
					}
				}
				propMap[p.Name] = lbls
			}
		default:
			txt, _ := decodeColCellRaw(p.Type, pv.ValueJSON)
			if strings.TrimSpace(txt) != "" {
				propMap[p.Name] = txt
			}
		}
	}

	// Populate read-only computed timestamp properties defined on this Collection.
	for _, p := range props {
		switch p.Type {
		case model.PropTypeCreatedTime:
			propMap[p.Name] = time.UnixMilli(n.CreatedAt).UTC().Format(time.RFC3339)
		case model.PropTypeUpdatedTime, "last_edited_time":
			propMap[p.Name] = time.UnixMilli(n.UpdatedAt).UTC().Format(time.RFC3339)
		}
	}

	rec := CollectionRecord{
		NoteSummary:    summary,
		Properties:     propMap,
		PropertyValues: valByID,
	}
	if includeBody {
		content := n.ContentJSON
		if len(content) == 0 {
			content = tiptap.EmptyDocBytes()
		}
		md := tiptap.DocToMarkdown(content)
		if md == "" && n.PlainText != "" {
			md = n.PlainText
		}
		rec.Markdown = md
		rec.PlainText = n.PlainText
	}
	return rec
}

// ListCollectionRecords lists active records in a Collection, optionally evaluating a view's filter_json and sort_json.
func (s *Service) ListCollectionRecords(ctx context.Context, colRef, viewRef string, limit, offset int) (*CollectionRecordListResult, error) {
	if scoped, ok := s.store.(collectionRecordsScopedStore); ok {
		var out *CollectionRecordListResult
		err := s.withReadTx(ctx, func(rctx context.Context) error {
			trimmedRef := strings.TrimSpace(colRef)
			if trimmedRef == "" {
				emptyWS := buildWorkspaceSnapshot(nil, nil, nil, nil, nil, nil, nil)
				_, err := emptyWS.resolveCollectionRef(colRef, false)
				return err
			}
			var col *model.Database
			dbRec, err := s.store.GetDatabase(rctx, trimmedRef)
			if err != nil {
				return err
			}
			if dbRec != nil && dbRec.DeletedAt == nil {
				col = dbRec
			} else {
				dbs, err := s.store.ListDatabases(rctx)
				if err != nil {
					return err
				}
				colWS := buildWorkspaceSnapshot(dbs, nil, nil, nil, nil, nil, nil)
				col, err = colWS.resolveCollectionRef(colRef, false)
				if err != nil {
					return err
				}
			}
			dbProps, err := scoped.ListPropertyDefsByDatabase(rctx, col.ID)
			if err != nil {
				return err
			}
			tagsDef, err := s.store.GetPropertyDef(rctx, model.SysPropTagsID)
			if err != nil {
				return err
			}
			propDefs := dbProps
			if tagsDef != nil {
				propDefs = append(propDefs, *tagsDef)
			}
			dbViews, err := scoped.ListViewsByDatabase(rctx, col.ID)
			if err != nil {
				return err
			}
			notes, err := scoped.ListActiveNotesMetadataByDatabase(rctx, col.ID)
			if err != nil {
				return err
			}
			propVals, err := scoped.ListActiveNotePropertyValuesByDatabase(rctx, col.ID)
			if err != nil {
				return err
			}
			var folders []model.Folder
			if col.FolderID != nil && *col.FolderID != "" {
				folders, err = s.store.ListFolders(rctx)
				if err != nil {
					return err
				}
			}
			ws := buildWorkspaceSnapshot([]model.Database{*col}, folders, propDefs, dbViews, notes, propVals, nil)
			res, err := buildCollectionRecordListResult(ws, col, viewRef, limit, offset)
			if err != nil {
				return err
			}
			for i := range res.Records {
				sid, err := scoped.UniqueNoteShortIDWithLengths(rctx, res.Records[i].ID, uuidShortIDCandidateLengths(res.Records[i].ID))
				if err != nil {
					return err
				}
				res.Records[i].ShortID = sid
			}
			out = res
			return nil
		})
		if err != nil {
			return nil, err
		}
		return out, nil
	}

	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	return buildCollectionRecordListResult(ws, col, viewRef, limit, offset)
}

func buildCollectionRecordListResult(ws *workspaceSnapshot, col *model.Database, viewRef string, limit, offset int) (*CollectionRecordListResult, error) {
	props := ws.collectionProperties(col.ID)
	views := ws.collectionViews(col.ID)

	var (
		selectedView *model.View
		fCfg         = CollectionViewFilterConfig{MatchMode: "and"}
		sRules       []CollectionViewSortRule
	)
	if strings.TrimSpace(viewRef) != "" {
		vw, err := resolveCollectionViewFromList(views, viewRef)
		if err != nil {
			return nil, err
		}
		selectedView = vw
		fCfg = parseCollectionViewFilterConfig(vw.FilterJSON)
		sRules = parseCollectionViewSortRules(vw.SortJSON)
	}

	var rows []NoteSummary
	valMap := make(map[string]map[string]model.NotePropertyValue)
	for _, n := range ws.notes {
		if n.DeletedAt != nil || n.DatabaseID == nil || *n.DatabaseID != col.ID {
			continue
		}
		rows = append(rows, ws.buildNoteSummary(n))
		m := make(map[string]model.NotePropertyValue)
		for _, pv := range ws.valsByNote[n.ID] {
			if pv.DeletedAt == nil {
				m[pv.PropertyID] = pv
			}
		}
		valMap[n.ID] = m
	}

	filtered := filterColRows(rows, props, valMap, fCfg)
	sorted := sortColRows(filtered, props, valMap, sRules)

	clampedLimit, clampedOffset := clampPagination(limit, offset)
	total := len(sorted)
	start := min(clampedOffset, total)
	end := min(clampedOffset+clampedLimit, total)

	schema := newCollectionRecordSchema(props)
	records := make([]CollectionRecord, 0, end-start)
	for _, sum := range sorted[start:end] {
		if n, ok := ws.noteByID[sum.ID]; ok {
			records = append(records, ws.buildCollectionRecordWithSchema(n, props, schema, false))
		}
	}

	out := &CollectionRecordListResult{
		CollectionID:   col.ID,
		CollectionName: col.Name,
		Records:        records,
		Total:          total,
		Limit:          clampedLimit,
		Offset:         clampedOffset,
		HasMore:        end < total,
	}
	if selectedView != nil {
		out.ViewID = selectedView.ID
		out.ViewName = selectedView.Name
		out.ViewType = selectedView.ViewType
	}
	return out, nil
}

// GetCollectionRecord fetches a single CollectionRecord (including Markdown body) by UUID, short prefix, or title.
func (s *Service) GetCollectionRecord(ctx context.Context, colRef, recordRef string) (*CollectionRecord, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	noteMeta, err := ws.resolveCollectionRecordRef(col.ID, recordRef, true)
	if err != nil {
		return nil, err
	}
	fullNote, err := s.store.GetNote(ctx, noteMeta.ID)
	if err != nil {
		return nil, err
	}
	if fullNote == nil {
		return nil, fmt.Errorf("%w: record %q", ErrNotFound, recordRef)
	}
	props := ws.collectionProperties(col.ID)
	rec := ws.buildCollectionRecord(*fullNote, props, true)
	return &rec, nil
}

func encodeRecordPropertyValueTx(
	ctx context.Context,
	tx db.Tx,
	prop *model.PropertyDefinition,
	rawVal any,
	nowMs int64,
) (valueJSON string, clearVal bool, propDefMutated bool, err error) {
	if rawVal == nil {
		return "", true, false, nil
	}
	if model.IsComputedTimestampPropType(prop.Type) {
		return "", false, false, &BadRequestError{Message: fmt.Sprintf("property %q (%s) is a read-only system timestamp", prop.Name, prop.Type)}
	}

	ensureOptionID := func(token string, opts *[]CollectionPropertyOption) string {
		trimmed := strings.TrimSpace(token)
		if trimmed == "" {
			return ""
		}
		for _, o := range *opts {
			if o.ID == trimmed || strings.EqualFold(o.Label, trimmed) {
				return o.ID
			}
		}
		newOpt := CollectionPropertyOption{
			ID:    newCollectionOptionID(),
			Label: trimmed,
			Color: collectionSemanticPalette[len(*opts)%len(collectionSemanticPalette)],
		}
		if prop.Type == model.PropTypeStatus {
			newOpt.Group = inferCollectionStatusGroup(trimmed)
		}
		*opts = append(*opts, newOpt)
		propDefMutated = true
		return newOpt.ID
	}

	switch prop.Type {
	case model.PropTypeCheckbox:
		switch v := rawVal.(type) {
		case bool:
			if v {
				return "true", false, false, nil
			}
			return "false", false, false, nil
		case float64:
			if v != 0 {
				return "true", false, false, nil
			}
			return "false", false, false, nil
		case int:
			if v != 0 {
				return "true", false, false, nil
			}
			return "false", false, false, nil
		case string:
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "true", "1", "yes", "y", "on", "checked":
				return "true", false, false, nil
			case "false", "0", "no", "n", "off", "unchecked", "":
				return "false", false, false, nil
			default:
				return "", false, false, &BadRequestError{Message: fmt.Sprintf("invalid checkbox value %q for property %q", v, prop.Name)}
			}
		default:
			return "", false, false, &BadRequestError{Message: fmt.Sprintf("invalid checkbox value for property %q", prop.Name)}
		}

	case model.PropTypeNumber:
		switch v := rawVal.(type) {
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64), false, false, nil
		case float32:
			return strconv.FormatFloat(float64(v), 'f', -1, 64), false, false, nil
		case int:
			return strconv.Itoa(v), false, false, nil
		case int64:
			return strconv.FormatInt(v, 10), false, false, nil
		case json.Number:
			f, err := v.Float64()
			if err != nil {
				return "", false, false, &BadRequestError{Message: fmt.Sprintf("invalid number %q for property %q", v.String(), prop.Name)}
			}
			return strconv.FormatFloat(f, 'f', -1, 64), false, false, nil
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return "", true, false, nil
			}
			f, err := strconv.ParseFloat(trimmed, 64)
			if err != nil {
				return "", false, false, &BadRequestError{Message: fmt.Sprintf("invalid number %q for property %q", v, prop.Name)}
			}
			return strconv.FormatFloat(f, 'f', -1, 64), false, false, nil
		default:
			return "", false, false, &BadRequestError{Message: fmt.Sprintf("invalid number value for property %q", prop.Name)}
		}

	case model.PropTypeSelect, model.PropTypeStatus:
		var token string
		switch v := rawVal.(type) {
		case string:
			token = strings.TrimSpace(v)
		default:
			token = strings.TrimSpace(fmt.Sprint(v))
		}
		if token == "" {
			return "", true, false, nil
		}
		opts := parseCollectionPropertyOptionsOrdered(prop.ConfigJSON)
		vis := parseCollectionPropertyVisibility(prop.ConfigJSON)
		optID := ensureOptionID(token, &opts)
		if propDefMutated {
			prop.ConfigJSON = encodeCollectionPropertyConfig(prop.Type, opts, vis)
			prop.UpdatedAt = nowMs
			if err := tx.UpsertPropertyDef(ctx, *prop); err != nil {
				return "", false, false, err
			}
		}
		b, _ := json.Marshal(optID)
		return string(b), false, propDefMutated, nil

	case model.PropTypeMultiSelect:
		var rawTokens []string
		switch v := rawVal.(type) {
		case []string:
			rawTokens = v
		case []any:
			for _, item := range v {
				if item != nil {
					rawTokens = append(rawTokens, fmt.Sprint(item))
				}
			}
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed == "" || trimmed == "[]" {
				return "", true, false, nil
			}
			if strings.HasPrefix(trimmed, "[") {
				var parsed []string
				if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
					rawTokens = parsed
				} else {
					rawTokens = strings.Split(trimmed, ",")
				}
			} else {
				rawTokens = strings.Split(trimmed, ",")
			}
		default:
			rawTokens = []string{fmt.Sprint(v)}
		}

		opts := parseCollectionPropertyOptionsOrdered(prop.ConfigJSON)
		vis := parseCollectionPropertyVisibility(prop.ConfigJSON)
		var ids []string
		for _, tok := range rawTokens {
			optID := ensureOptionID(tok, &opts)
			if optID != "" && !slices.Contains(ids, optID) {
				ids = append(ids, optID)
			}
		}
		if propDefMutated {
			prop.ConfigJSON = encodeCollectionPropertyConfig(prop.Type, opts, vis)
			prop.UpdatedAt = nowMs
			if err := tx.UpsertPropertyDef(ctx, *prop); err != nil {
				return "", false, false, err
			}
		}
		if len(ids) == 0 {
			return "", true, propDefMutated, nil
		}
		b, _ := json.Marshal(ids)
		return string(b), false, propDefMutated, nil

	case model.PropTypeDate:
		s := strings.TrimSpace(fmt.Sprint(rawVal))
		if s == "" {
			return "", true, false, nil
		}
		b, _ := json.Marshal(s)
		return string(b), false, false, nil

	default:
		// text, url, email, phone
		s := strings.TrimSpace(fmt.Sprint(rawVal))
		if s == "" {
			return "", true, false, nil
		}
		b, _ := json.Marshal(s)
		return string(b), false, false, nil
	}
}

// CreateCollectionRecord creates a new record note in the Collection and sets initial typed property values.
func (s *Service) CreateCollectionRecord(ctx context.Context, colRef string, in CreateCollectionRecordInput) (*CollectionRecord, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}

	// Pre-validate property references before creating the note so typos fail cleanly without leaving orphan rows.
	props := ws.collectionProperties(col.ID)
	for propKey := range in.Properties {
		p, err := resolveCollectionPropertyFromList(props, propKey)
		if err != nil {
			return nil, err
		}
		if model.IsComputedTimestampPropType(p.Type) {
			return nil, &BadRequestError{Message: fmt.Sprintf("property %q (%s) is a read-only system timestamp", p.Name, p.Type)}
		}
	}

	schema := newCollectionRecordSchema(props)
	rec, _, err := s.createCollectionRecordInWS(ctx, ws, col.ID, props, &schema, in, true, true)
	if err != nil {
		return nil, err
	}
	return rec, nil
}

func (s *Service) createCollectionRecordInWS(
	ctx context.Context,
	ws *workspaceSnapshot,
	colID string,
	props []model.PropertyDefinition,
	schema *collectionRecordSchema,
	in CreateCollectionRecordInput,
	resolvePending bool,
	includeBody bool,
) (*CollectionRecord, *model.Note, error) {
	dbID := colID
	noteDetail, err := s.createNoteWithWS(ctx, ws, CreateNoteInput{
		ID:          in.ID,
		Title:       in.Title,
		Content:     in.Content,
		ContentJSON: in.ContentJSON,
		DatabaseID:  &dbID,
		Tags:        in.Tags,
		Pinned:      in.Pinned,
		Hidden:      in.Hidden,
	}, resolvePending, true)
	if err != nil {
		return nil, nil, err
	}
	fullNote := &model.Note{
		ID:            noteDetail.ID,
		FolderID:      noteDetail.FolderID,
		DatabaseID:    noteDetail.DatabaseID,
		Title:         noteDetail.Title,
		ContentJSON:   noteDetail.ContentJSON,
		PlainText:     noteDetail.PlainText,
		Excerpt:       noteDetail.Excerpt,
		CoverBlobHash: noteDetail.CoverBlobHash,
		Pinned:        model.FlexBool(noteDetail.Pinned),
		CreatedAt:     noteDetail.CreatedAt,
		UpdatedAt:     noteDetail.UpdatedAt,
		HiddenAt:      noteDetail.HiddenAt,
		DeletedAt:     noteDetail.DeletedAt,
	}

	if len(in.Properties) > 0 {
		return s.updateCollectionRecordInWS(ctx, ws, colID, fullNote.ID, props, schema, UpdateCollectionRecordInput{
			Properties: in.Properties,
		}, resolvePending, includeBody, fullNote)
	}
	rec := ws.buildCollectionRecordWithSchema(*fullNote, props, *schema, includeBody)
	return &rec, fullNote, nil
}

// UpdateCollectionRecord updates a record's title/content/pinned state and atomically sets/unsets typed property values.
func (s *Service) UpdateCollectionRecord(ctx context.Context, colRef, recordRef string, in UpdateCollectionRecordInput) (*CollectionRecord, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveCollectionRecordRef(col.ID, recordRef, false)
	if err != nil {
		return nil, err
	}
	props := ws.collectionProperties(col.ID)
	schema := newCollectionRecordSchema(props)
	rec, _, err := s.updateCollectionRecordInWS(ctx, ws, col.ID, note.ID, props, &schema, in, true, true, nil)
	if err != nil {
		return nil, err
	}
	return rec, nil
}

func (s *Service) updateCollectionRecordInWS(
	ctx context.Context,
	ws *workspaceSnapshot,
	colID string,
	noteID string,
	props []model.PropertyDefinition,
	schema *collectionRecordSchema,
	in UpdateCollectionRecordInput,
	resolvePending bool,
	includeBody bool,
	knownNote *model.Note,
) (*CollectionRecord, *model.Note, error) {
	type resolvedSetOp struct {
		propID string
		val    any
	}
	var setOps []resolvedSetOp
	for k, v := range in.Properties {
		p, err := resolveCollectionPropertyFromList(props, k)
		if err != nil {
			return nil, nil, err
		}
		setOps = append(setOps, resolvedSetOp{propID: p.ID, val: v})
	}
	sort.Slice(setOps, func(i, j int) bool { return setOps[i].propID < setOps[j].propID })

	var unsetIDs []string
	for _, k := range in.UnsetProperties {
		if strings.TrimSpace(k) == "" {
			continue
		}
		p, err := resolveCollectionPropertyFromList(props, k)
		if err != nil {
			return nil, nil, err
		}
		if model.IsComputedTimestampPropType(p.Type) {
			return nil, nil, &BadRequestError{Message: fmt.Sprintf("property %q (%s) is a read-only system timestamp", p.Name, p.Type)}
		}
		unsetIDs = append(unsetIDs, p.ID)
	}

	fullNote := knownNote
	if in.Title != nil || in.Content != nil || in.ContentJSON != nil || in.Pinned != nil || in.Hidden != nil || in.Tags != nil {
		nd, err := s.updateNoteWithWS(ctx, ws, noteID, UpdateNoteInput{
			Title:        in.Title,
			Content:      in.Content,
			ContentJSON:  in.ContentJSON,
			Pinned:       in.Pinned,
			Hidden:       in.Hidden,
			Tags:         in.Tags,
			SkipMarkdown: true,
		}, resolvePending)
		if err != nil {
			return nil, nil, err
		}
		fullNote = &model.Note{
			ID:            nd.ID,
			FolderID:      nd.FolderID,
			DatabaseID:    nd.DatabaseID,
			Title:         nd.Title,
			ContentJSON:   nd.ContentJSON,
			PlainText:     nd.PlainText,
			Excerpt:       nd.Excerpt,
			CoverBlobHash: nd.CoverBlobHash,
			Pinned:        model.FlexBool(nd.Pinned),
			CreatedAt:     nd.CreatedAt,
			UpdatedAt:     nd.UpdatedAt,
			HiddenAt:      nd.HiddenAt,
			DeletedAt:     nd.DeletedAt,
		}
	}

	if len(setOps) > 0 || len(unsetIDs) > 0 {
		nowMs := s.nowMs()
		var (
			mutatedProps []string
			mutatedDefs  []model.PropertyDefinition
			upsertedPVs  []string
			deletedPVs   []string
			updatedNote  *model.Note
		)
		err := s.store.WithTx(ctx, func(tx db.Tx) error {
			for _, pid := range unsetIDs {
				if err := tx.DeleteNotePropertyValueRow(ctx, noteID, pid); err != nil {
					return err
				}
				deletedPVs = append(deletedPVs, pid)
			}
			for _, op := range setOps {
				def, err := tx.GetPropertyDef(ctx, op.propID)
				if err != nil {
					return err
				}
				if def == nil || def.DeletedAt != nil {
					return fmt.Errorf("%w: property %q", ErrNotFound, op.propID)
				}
				valJSON, clearVal, propMutated, err := encodeRecordPropertyValueTx(ctx, tx, def, op.val, nowMs)
				if err != nil {
					return err
				}
				if propMutated {
					mutatedProps = append(mutatedProps, def.ID)
					mutatedDefs = append(mutatedDefs, *def)
				}
				if clearVal {
					if err := tx.DeleteNotePropertyValueRow(ctx, noteID, def.ID); err != nil {
						return err
					}
					deletedPVs = append(deletedPVs, def.ID)
					continue
				}
				if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
					NoteID:     noteID,
					PropertyID: def.ID,
					ValueType:  def.Type,
					ValueJSON:  valJSON,
					UpdatedAt:  nowMs,
					DeletedAt:  nil,
				}); err != nil {
					return err
				}
				upsertedPVs = append(upsertedPVs, def.ID)
			}
			curNote, err := tx.GetNote(ctx, noteID)
			if err != nil {
				return err
			}
			if curNote != nil {
				curNote.UpdatedAt = nowMs
				if err := tx.UpsertNote(ctx, *curNote); err != nil {
					return err
				}
				cp := *curNote
				updatedNote = &cp
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}

		for _, pid := range mutatedProps {
			s.publish("property", pid, "upsert")
		}
		for _, pid := range deletedPVs {
			s.publish("property_value", noteID+":"+pid, "delete")
		}
		for _, pid := range upsertedPVs {
			s.publish("property_value", noteID+":"+pid, "upsert")
		}
		s.publish("note", noteID, "upsert")

		for _, md := range mutatedDefs {
			ws.propDefByID[md.ID] = md
			schema.propByID[md.ID] = md
			if isOptionBasedColPropType(md.Type) {
				schema.optsByID[md.ID] = parseCollectionPropertyOptionsOrdered(md.ConfigJSON)
			}
			for i := range props {
				if props[i].ID == md.ID {
					props[i] = md
					break
				}
			}
		}
		pvs, err := s.store.ListNotePropertyValuesByNote(ctx, noteID)
		if err != nil {
			return nil, nil, err
		}
		ws.setNotePropValsInMemory(noteID, pvs)
		if updatedNote != nil {
			fullNote = updatedNote
			metaCopy := *updatedNote
			metaCopy.ContentJSON = nil
			metaCopy.PlainText = ""
			ws.upsertNoteInMemory(metaCopy)
		}
	}

	if fullNote == nil {
		if !includeBody {
			if meta, ok := ws.noteByID[noteID]; ok {
				cp := meta
				rec := ws.buildCollectionRecordWithSchema(cp, props, *schema, false)
				return &rec, nil, nil
			}
		}
		loaded, err := s.store.GetNote(ctx, noteID)
		if err != nil {
			return nil, nil, err
		}
		if loaded == nil {
			return nil, nil, fmt.Errorf("%w: record %q", ErrNotFound, noteID)
		}
		fullNote = loaded
	}
	rec := ws.buildCollectionRecordWithSchema(*fullNote, props, *schema, includeBody)
	return &rec, fullNote, nil
}

// UpdateCollectionRecordValues atomically sets and/or clears typed property values on a Collection record.
func (s *Service) UpdateCollectionRecordValues(ctx context.Context, colRef, recordRef string, setProps map[string]any, unsetProps []string) (*CollectionRecord, error) {
	return s.UpdateCollectionRecord(ctx, colRef, recordRef, UpdateCollectionRecordInput{
		Properties:      setProps,
		UnsetProperties: unsetProps,
	})
}

// DeleteCollectionRecord soft-deletes (or permanently deletes) a record inside a Collection.
func (s *Service) DeleteCollectionRecord(ctx context.Context, colRef, recordRef string, permanent bool) (*CollectionRecord, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveCollectionRecordRef(col.ID, recordRef, permanent)
	if err != nil {
		return nil, err
	}
	props := ws.collectionProperties(col.ID)
	rec := ws.buildCollectionRecord(*note, props, false)
	if _, err := s.DeleteNote(ctx, note.ID, permanent); err != nil {
		return nil, err
	}
	nowMs := s.nowMs()
	rec.DeletedAt = &nowMs
	return &rec, nil
}

func normalizeUpsertMatchValue(val any) string {
	switch v := val.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case json.Number:
		return strings.TrimSpace(v.String())
	case []string:
		if len(v) == 0 {
			return ""
		}
		parts := make([]string, 0, len(v))
		for _, s := range v {
			if t := strings.TrimSpace(s); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, ",")
	case []any:
		if len(v) == 0 {
			return ""
		}
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if s := normalizeUpsertMatchValue(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ",")
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func extractUpsertMatchPropKey(propsMap map[string]any, matchProp model.PropertyDefinition) string {
	if len(propsMap) == 0 {
		return ""
	}
	if v, ok := propsMap[matchProp.Name]; ok {
		return normalizeUpsertMatchValue(v)
	}
	if v, ok := propsMap[matchProp.ID]; ok {
		return normalizeUpsertMatchValue(v)
	}
	for k, v := range propsMap {
		if strings.EqualFold(strings.TrimSpace(k), strings.TrimSpace(matchProp.Name)) ||
			strings.EqualFold(strings.TrimSpace(k), strings.TrimSpace(matchProp.ID)) {
			return normalizeUpsertMatchValue(v)
		}
	}
	return ""
}

// UpsertCollectionRecords batch-creates or idempotently updates up to 200 records in a Collection,
// deduplicating by explicit id, a unique property (match_property, e.g. Source URL / External ID),
// or case-insensitive title, followed by a cross-link resolution pass across all touched records.
func (s *Service) UpsertCollectionRecords(ctx context.Context, colRef string, in UpsertCollectionRecordsInput) (*UpsertCollectionRecordsResult, error) {
	if len(in.Records) == 0 {
		return nil, &BadRequestError{Message: "records must contain at least 1 item"}
	}
	if len(in.Records) > maxListLimit {
		return nil, &BadRequestError{Message: fmt.Sprintf("records batch size cannot exceed %d", maxListLimit)}
	}

	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	props := ws.collectionProperties(col.ID)

	matchBy := strings.ToLower(strings.TrimSpace(in.MatchBy))
	matchPropRef := strings.TrimSpace(in.MatchProperty)
	if matchBy == "" {
		if matchPropRef != "" {
			matchBy = "property"
		} else {
			matchBy = "title"
		}
	}

	var matchProp *model.PropertyDefinition
	switch matchBy {
	case "title":
		if matchPropRef != "" {
			matchBy = "property"
			p, err := resolveCollectionPropertyFromList(props, matchPropRef)
			if err != nil {
				return nil, err
			}
			if model.IsComputedTimestampPropType(p.Type) {
				return nil, &BadRequestError{Message: fmt.Sprintf("match_property %q (%s) cannot be a system timestamp", p.Name, p.Type)}
			}
			matchProp = p
		}
	case "property":
		if matchPropRef == "" {
			return nil, &BadRequestError{Message: "match_property is required when match_by is \"property\""}
		}
		p, err := resolveCollectionPropertyFromList(props, matchPropRef)
		if err != nil {
			return nil, err
		}
		if model.IsComputedTimestampPropType(p.Type) {
			return nil, &BadRequestError{Message: fmt.Sprintf("match_property %q (%s) cannot be a system timestamp", p.Name, p.Type)}
		}
		matchProp = p
	default:
		return nil, &BadRequestError{Message: fmt.Sprintf("invalid match_by %q (expected title or property)", in.MatchBy)}
	}

	// Pre-validate every item's property names and read-only constraints before mutating anything.
	for idx, item := range in.Records {
		for propKey := range item.Properties {
			p, err := resolveCollectionPropertyFromList(props, propKey)
			if err != nil {
				return nil, &BadRequestError{Message: fmt.Sprintf("records[%d]: %v", idx, err)}
			}
			if model.IsComputedTimestampPropType(p.Type) {
				return nil, &BadRequestError{Message: fmt.Sprintf("records[%d]: property %q (%s) is a read-only system timestamp", idx, p.Name, p.Type)}
			}
		}
		for _, unsetKey := range item.UnsetProperties {
			if strings.TrimSpace(unsetKey) == "" {
				continue
			}
			p, err := resolveCollectionPropertyFromList(props, unsetKey)
			if err != nil {
				return nil, &BadRequestError{Message: fmt.Sprintf("records[%d]: %v", idx, err)}
			}
			if model.IsComputedTimestampPropType(p.Type) {
				return nil, &BadRequestError{Message: fmt.Sprintf("records[%d]: property %q (%s) is a read-only system timestamp", idx, p.Name, p.Type)}
			}
		}
	}

	// Build lookup tables over existing active records in this Collection using one shared schema cache.
	schema := newCollectionRecordSchema(props)
	byID := make(map[string]string)
	byTitle := make(map[string]string)
	byPropKey := make(map[string]string)
	for _, n := range ws.notes {
		if n.DeletedAt != nil || n.DatabaseID == nil || *n.DatabaseID != col.ID {
			continue
		}
		byID[n.ID] = n.ID
		if tKey := strings.ToLower(strings.TrimSpace(n.Title)); tKey != "" {
			if _, exists := byTitle[tKey]; !exists {
				byTitle[tKey] = n.ID
			}
		}
		if matchProp != nil {
			rec := ws.buildCollectionRecordWithSchema(n, props, schema, false)
			if pKey := normalizeUpsertMatchValue(rec.Properties[matchProp.Name]); pKey != "" {
				if _, exists := byPropKey[pKey]; !exists {
					byPropKey[pKey] = n.ID
				}
			}
		}
	}

	type pendingOutcome struct {
		action string
		recID  string
	}
	outcomes := make([]pendingOutcome, 0, len(in.Records))
	touchedSet := make(map[string]struct{}, len(in.Records))
	fullNotesByID := make(map[string]*model.Note, len(in.Records))
	var touchedIDs []string
	createdCnt := 0
	updatedCnt := 0

	for _, item := range in.Records {
		targetID := ""
		if id := strings.TrimSpace(item.ID); id != "" {
			if matched, ok := byID[id]; ok {
				targetID = matched
			}
		}
		if targetID == "" && matchProp != nil {
			if key := extractUpsertMatchPropKey(item.Properties, *matchProp); key != "" {
				targetID = byPropKey[key]
			}
		}
		if targetID == "" && matchBy == "title" {
			if tKey := strings.ToLower(strings.TrimSpace(item.Title)); tKey != "" {
				targetID = byTitle[tKey]
			}
		}

		if targetID != "" {
			upd := UpdateCollectionRecordInput{
				Content:         item.Content,
				Pinned:          item.Pinned,
				Tags:            item.Tags,
				Properties:      item.Properties,
				UnsetProperties: item.UnsetProperties,
			}
			if strings.TrimSpace(item.Title) != "" {
				t := item.Title
				upd.Title = &t
			}
			if len(item.ContentJSON) > 0 && string(bytes.TrimSpace(item.ContentJSON)) != "null" {
				raw := append(json.RawMessage(nil), item.ContentJSON...)
				upd.ContentJSON = &raw
			}
			rec, fullNote, err := s.updateCollectionRecordInWS(ctx, ws, col.ID, targetID, props, &schema, upd, false, false, fullNotesByID[targetID])
			if err != nil {
				return nil, err
			}
			if fullNote != nil {
				fullNotesByID[rec.ID] = fullNote
			}
			updatedCnt++
			outcomes = append(outcomes, pendingOutcome{action: "updated", recID: rec.ID})
			if _, seen := touchedSet[rec.ID]; !seen {
				touchedSet[rec.ID] = struct{}{}
				touchedIDs = append(touchedIDs, rec.ID)
			}
			if tKey := strings.ToLower(strings.TrimSpace(rec.Title)); tKey != "" {
				byTitle[tKey] = rec.ID
			}
			if matchProp != nil {
				if pKey := normalizeUpsertMatchValue(rec.Properties[matchProp.Name]); pKey != "" {
					byPropKey[pKey] = rec.ID
				}
			}
			continue
		}

		createIn := CreateCollectionRecordInput{
			ID:          item.ID,
			Title:       item.Title,
			ContentJSON: item.ContentJSON,
			Properties:  item.Properties,
		}
		if item.Content != nil {
			createIn.Content = *item.Content
		}
		if item.Pinned != nil {
			createIn.Pinned = *item.Pinned
		}
		if item.Tags != nil {
			createIn.Tags = append([]string(nil), (*item.Tags)...)
		}
		rec, fullNote, err := s.createCollectionRecordInWS(ctx, ws, col.ID, props, &schema, createIn, false, false)
		if err != nil {
			return nil, err
		}
		if fullNote != nil {
			fullNotesByID[rec.ID] = fullNote
		}
		createdCnt++
		outcomes = append(outcomes, pendingOutcome{action: "created", recID: rec.ID})
		if _, seen := touchedSet[rec.ID]; !seen {
			touchedSet[rec.ID] = struct{}{}
			touchedIDs = append(touchedIDs, rec.ID)
		}
		byID[rec.ID] = rec.ID
		if tKey := strings.ToLower(strings.TrimSpace(rec.Title)); tKey != "" {
			byTitle[tKey] = rec.ID
		}
		if matchProp != nil {
			if pKey := normalizeUpsertMatchValue(rec.Properties[matchProp.Name]); pKey != "" {
				byPropKey[pKey] = rec.ID
			}
		}
	}

	// Single final cross-link pass across the batch (short-circuits in ~5µs when no unresolved links exist).
	resolvedLinks, _ := s.resolvePendingLinksForNotes(ctx, touchedIDs)

	finalRecords := make([]UpsertCollectionRecordOutcome, 0, len(outcomes))
	recCache := make(map[string]CollectionRecord, len(touchedIDs))
	for _, out := range outcomes {
		rec, ok := recCache[out.recID]
		if !ok {
			fn := fullNotesByID[out.recID]
			if fn == nil || resolvedLinks > 0 {
				loaded, err := s.store.GetNote(ctx, out.recID)
				if err != nil {
					return nil, err
				}
				if loaded == nil {
					return nil, fmt.Errorf("%w: record %q", ErrNotFound, out.recID)
				}
				fn = loaded
			}
			rec = ws.buildCollectionRecordWithSchema(*fn, props, schema, true)
			recCache[out.recID] = rec
		}
		finalRecords = append(finalRecords, UpsertCollectionRecordOutcome{
			Action: out.action,
			Record: rec,
		})
	}

	res := &UpsertCollectionRecordsResult{
		CollectionID:   col.ID,
		CollectionName: col.Name,
		MatchBy:        matchBy,
		Total:          len(finalRecords),
		Created:        createdCnt,
		Updated:        updatedCnt,
		Records:        finalRecords,
	}
	if matchProp != nil {
		res.MatchProperty = matchProp.Name
	}
	return res, nil
}
