package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

var mcpCollectionPropertyTypes = []string{
	"text",
	"number",
	"select",
	"multi_select",
	"status",
	"date",
	"checkbox",
	"url",
	"email",
	"phone",
	"created_time",
	"updated_time",
	"last_edited_time",
}

func firstNonEmptyRef(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (e *Engine) collectionToolDefinitions() []toolDefinition {
	optionItemSchema := map[string]any{
		"description": "Option label string or {id?, label, color?, group?}",
		"anyOf": []any{
			map[string]any{"type": "string"},
			map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":    map[string]any{"type": "string"},
					"label": map[string]any{"type": "string"},
					"color": map[string]any{"type": "string", "enum": []string{"blue", "green", "amber", "purple", "rose", "slate"}},
					"group": map[string]any{"type": "string", "enum": []string{"todo", "in_progress", "complete"}},
				},
				"required": []string{"label"},
			},
		},
	}

	filterRuleSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"prop":  map[string]any{"type": "string", "description": "Property name, UUID, short prefix, or __title__ / __created__ / __edited__"},
			"op":    map[string]any{"type": "string", "enum": []string{"contains", "not_contains", "is", "is_not", "starts_with", "eq", "neq", "gt", "lt", "gte", "lte", "before", "after", "checked", "unchecked", "is_empty", "is_not_empty"}},
			"value": map[string]any{"type": "string", "description": "Comparison value (omitted for unary operators like checked/unchecked/is_empty/is_not_empty)"},
		},
		"required": []string{"prop", "op"},
	}

	sortRuleSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"prop": map[string]any{"type": "string", "description": "Property name, UUID, short prefix, or __title__ / __created__ / __edited__"},
			"dir":  map[string]any{"type": "string", "enum": []string{"asc", "desc"}, "default": "asc"},
		},
		"required": []string{"prop"},
	}

	inlinePropertySchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":       map[string]any{"type": "string", "description": "Property name"},
			"type":       map[string]any{"type": "string", "enum": mcpCollectionPropertyTypes, "description": "Property type (canonical updated_time; alias last_edited_time also accepted)"},
			"options":    map[string]any{"type": "array", "items": optionItemSchema, "description": "Options for select, multi_select, or status"},
			"visibility": map[string]any{"type": "string", "enum": []string{"always_show", "hide_when_empty", "always_hide"}, "default": "always_show"},
		},
		"required": []string{"name", "type"},
	}

	inlineViewSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":          map[string]any{"type": "string", "description": "View name"},
			"view_type":     map[string]any{"type": "string", "enum": []string{"table", "board", "gallery", "list"}, "default": "table"},
			"group_by":      map[string]any{"type": "string", "description": "Property name or ID to group cards by in board view"},
			"filter_match":  map[string]any{"type": "string", "enum": []string{"and", "or"}, "default": "and"},
			"filters":       map[string]any{"type": "array", "items": filterRuleSchema},
			"sorts":         map[string]any{"type": "array", "items": sortRuleSchema},
			"visible_props": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Visible property names or IDs"},
		},
		"required": []string{"name"},
	}

	upsertRecordItemSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":               map[string]any{"type": "string", "description": "Optional explicit record UUID to match or assign"},
			"title":            map[string]any{"type": "string", "description": "Record title"},
			"content":          map[string]any{"type": "string", "description": "Optional Markdown body (supports native callouts via > [!TIP] or > 💡 ..., toggles via <details><summary>...</summary>...</details>, >+ ..., or ># ..., tables, math, and [[wikilinks]])"},
			"pinned":           map[string]any{"type": "boolean"},
			"tags":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Preferred record-level tags (avoids leaving trailing #tag text in the Markdown body; replaces existing tags when provided on update)"},
			"properties":       map[string]any{"type": "object", "description": "Map of property name or ID -> value (string, number, boolean, or string[] for multi_select)"},
			"unset_properties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional property names or IDs to clear when updating"},
		},
		"required": []string{"title"},
	}

	return []toolDefinition{
		{
			Name:        "list_collections",
			Description: "List Mote Collections (Databases) with schema properties, custom views, record layout, folder path, and record counts.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"include_embedded": map[string]any{"type": "boolean", "description": "Include embedded collections (default false)", "default": false},
					"include_deleted":  map[string]any{"type": "boolean", "description": "Include soft-deleted collections in Trash (default false)", "default": false},
					"hidden":           mcpVisibilityFilterSchema(),
				},
			},
		},
		{
			Name:        "get_collection",
			Description: "Get full metadata, properties (with 3-state visibility and options), custom views (with filters, sorts, group_by, visible_props), and record count for a Collection by UUID, short prefix, or name.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or case-insensitive name"},
				},
				"required": []string{"collection"},
			},
		},
		{
			Name:        "create_collection",
			Description: "Create a new structured Collection in a single atomic call, optionally specifying inline properties and custom views (defaults to blank zero-property schema with Table view unless template/properties/views are provided), folder placement, icon, record_layout (right_details or top_inline), and embedded flag.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":            map[string]any{"type": "string", "description": "Collection name"},
					"folder":          map[string]any{"type": "string", "description": "Optional target folder path, name, or UUID"},
					"icon":            map[string]any{"type": "string", "description": "Optional emoji/icon"},
					"description":     map[string]any{"type": "string", "description": "Optional description"},
					"record_layout":   map[string]any{"type": "string", "enum": []string{"right_details", "top_inline"}, "default": "right_details", "description": "Record page property layout"},
					"is_embedded":     map[string]any{"type": "boolean", "default": false, "description": "Mark collection as embedded inside a note"},
					"hidden":          map[string]any{"type": "boolean", "default": false, "description": "Hide collection (and its records via inheritance) from desktop foreground views"},
					"content_enabled": map[string]any{"type": "boolean", "default": true, "description": "Enable rich Markdown/Tiptap body content on records"},
					"template":        map[string]any{"type": "string", "enum": []string{"blank", "tasks", "reading", "tracker", "instant"}, "default": "blank"},
					"properties":      map[string]any{"type": "array", "items": inlinePropertySchema, "description": "Optional inline properties to create atomically with the collection"},
					"views":           map[string]any{"type": "array", "items": inlineViewSchema, "description": "Optional inline custom views to create atomically (replaces the default blank Table view when provided)"},
				},
				"required": []string{"name"},
			},
		},
		{
			Name:        "update_collection",
			Description: "Update a Collection's name, icon, description, folder placement (or move_to_root), record_layout (right_details or top_inline), or embedded flag.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":      map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"name":            map[string]any{"type": "string", "description": "New collection name"},
					"icon":            map[string]any{"type": "string", "description": "New collection icon"},
					"description":     map[string]any{"type": "string", "description": "New collection description"},
					"folder":          map[string]any{"type": "string", "description": "Move collection to folder path or UUID"},
					"move_to_root":    map[string]any{"type": "boolean", "description": "Move collection to workspace root"},
					"record_layout":   map[string]any{"type": "string", "enum": []string{"right_details", "top_inline"}},
					"is_embedded":     map[string]any{"type": "boolean"},
					"hidden":          map[string]any{"type": "boolean", "description": "Hide or unhide collection in desktop foreground views"},
					"content_enabled": map[string]any{"type": "boolean"},
				},
				"required": []string{"collection"},
			},
		},
		{
			Name:        "delete_collection",
			Description: "Soft-delete a Collection into Trash (or permanently delete it and its records when permanent=true).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"permanent":  map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"collection"},
			},
		},
		{
			Name:        "restore_collection",
			Description: "Restore a soft-deleted Collection from Trash.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
				},
				"required": []string{"collection"},
			},
		},
		{
			Name:        "create_collection_property",
			Description: "Add a typed property to a Collection supporting all 12 property types (text, number, select, multi_select, status, date, checkbox, url, email, phone, created_time, updated_time; alias last_edited_time also accepted), options, and 3-state record visibility (always_show, hide_when_empty, always_hide).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"name":       map[string]any{"type": "string", "description": "Property name"},
					"type":       map[string]any{"type": "string", "enum": mcpCollectionPropertyTypes, "description": "Property type"},
					"options":    map[string]any{"type": "array", "items": optionItemSchema, "description": "Options for select, multi_select, or status (status defaults to Not started / In progress / Done when omitted)"},
					"visibility": map[string]any{"type": "string", "enum": []string{"always_show", "hide_when_empty", "always_hide"}, "default": "always_show"},
				},
				"required": []string{"collection", "name", "type"},
			},
		},
		{
			Name:        "update_collection_property",
			Description: "Update an existing Collection property's name, type, options (replace via options or append via add_options), 3-state visibility, or sort_order.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":  map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"property":    map[string]any{"type": "string", "description": "Property UUID, short prefix, or name"},
					"name":        map[string]any{"type": "string", "description": "New property name"},
					"type":        map[string]any{"type": "string", "enum": mcpCollectionPropertyTypes},
					"options":     map[string]any{"type": "array", "items": optionItemSchema, "description": "Replace the property's options list"},
					"add_options": map[string]any{"type": "array", "items": optionItemSchema, "description": "Append new options without removing existing ones"},
					"visibility":  map[string]any{"type": "string", "enum": []string{"always_show", "hide_when_empty", "always_hide"}},
					"sort_order":  map[string]any{"type": "string"},
				},
				"required": []string{"collection", "property"},
			},
		},
		{
			Name:        "delete_collection_property",
			Description: "Delete a property from a Collection by UUID, short prefix, or name.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"property":   map[string]any{"type": "string", "description": "Property UUID, short prefix, or name"},
					"permanent":  map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"collection", "property"},
			},
		},
		{
			Name:        "create_collection_view",
			Description: "Create a custom view (table, board, gallery, or list) on a Collection with optional board group_by, multi-rule filters, sorts, and visible_props.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":    map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"name":          map[string]any{"type": "string", "description": "View name"},
					"view_type":     map[string]any{"type": "string", "enum": []string{"table", "board", "gallery", "list"}, "default": "table"},
					"group_by":      map[string]any{"type": "string", "description": "Property name or ID to group cards by in board view"},
					"filter_match":  map[string]any{"type": "string", "enum": []string{"and", "or"}, "default": "and"},
					"filters":       map[string]any{"type": "array", "items": filterRuleSchema},
					"sorts":         map[string]any{"type": "array", "items": sortRuleSchema},
					"visible_props": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Visible property names or IDs"},
				},
				"required": []string{"collection", "name"},
			},
		},
		{
			Name:        "update_collection_view",
			Description: "Update a Collection view's name, view_type (table/board/gallery/list), group_by, filters (or clear_filters), sorts (or clear_sorts), or visible_props.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":     map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"view":           map[string]any{"type": "string", "description": "View UUID, short prefix, or name"},
					"name":           map[string]any{"type": "string"},
					"view_type":      map[string]any{"type": "string", "enum": []string{"table", "board", "gallery", "list"}},
					"group_by":       map[string]any{"type": "string"},
					"clear_group_by": map[string]any{"type": "boolean"},
					"filter_match":   map[string]any{"type": "string", "enum": []string{"and", "or"}},
					"filters":        map[string]any{"type": "array", "items": filterRuleSchema},
					"clear_filters":  map[string]any{"type": "boolean"},
					"sorts":          map[string]any{"type": "array", "items": sortRuleSchema},
					"clear_sorts":    map[string]any{"type": "boolean"},
					"visible_props":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required": []string{"collection", "view"},
			},
		},
		{
			Name:        "duplicate_collection_view",
			Description: "Duplicate an existing Collection view (copying layout, filters, sorts, group_by, and visible_props).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"view":       map[string]any{"type": "string", "description": "Source view UUID, short prefix, or name"},
					"name":       map[string]any{"type": "string", "description": "Optional name for the duplicated view"},
				},
				"required": []string{"collection", "view"},
			},
		},
		{
			Name:        "reorder_collection_views",
			Description: "Reorder views in a Collection according to the given list of view names, prefixes, or UUIDs.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"views":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Ordered list of view names, short prefixes, or UUIDs"},
				},
				"required": []string{"collection", "views"},
			},
		},
		{
			Name:        "delete_collection_view",
			Description: "Delete a custom view from a Collection (prevents deleting the last remaining view).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"view":       map[string]any{"type": "string", "description": "View UUID, short prefix, or name"},
					"permanent":  map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"collection", "view"},
			},
		},
		{
			Name:        "list_collection_records",
			Description: "List records in a Collection with resolved property values; when view is specified, evaluates that view's filter_json and sort_json across all 12 property types.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"view":       map[string]any{"type": "string", "description": "Optional view UUID, short prefix, or name to evaluate filters and sorts"},
					"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 50},
					"offset":     map[string]any{"type": "integer", "minimum": 0, "default": 0},
				},
				"required": []string{"collection"},
			},
		},
		{
			Name:        "create_collection_record",
			Description: "Create a new record (row) in a Collection with title, optional Markdown content (supports native callouts via > [!TIP] or > 💡 ..., toggles via <details><summary>...</summary>...</details>, >+ ..., or ># ..., tables, math, and [[wikilinks]]), and typed initial property values (keyed by property name or ID).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"title":      map[string]any{"type": "string", "description": "Record title"},
					"content":    map[string]any{"type": "string", "description": "Optional Markdown body content"},
					"pinned":     map[string]any{"type": "boolean"},
					"hidden":     map[string]any{"type": "boolean", "description": "Hide record from desktop foreground views"},
					"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Preferred record-level tags (avoids leaving trailing #tag text in the Markdown body)"},
					"properties": map[string]any{"type": "object", "description": "Map of property name or ID -> value (string, number, boolean, or string[] for multi_select)"},
				},
				"required": []string{"collection", "title"},
			},
		},
		{
			Name:        "upsert_collection_records",
			Description: "Batch-create or idempotently update up to 200 records in a Collection in one call, matching existing rows by explicit id, a unique property (match_property such as Source URL / External ID), or case-insensitive title, and automatically resolving mutual [[wikilinks]] across the batch.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":     map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"match_by":       map[string]any{"type": "string", "enum": []string{"title", "property"}, "default": "title", "description": "Deduplication strategy: case-insensitive title (default) or unique property value"},
					"match_property": map[string]any{"type": "string", "description": "Property name or ID to deduplicate on (e.g. 'Source URL' or 'External ID'; implies match_by='property')"},
					"records":        map[string]any{"type": "array", "items": upsertRecordItemSchema, "minItems": 1, "maxItems": 200, "description": "Batch of records to create or update"},
				},
				"required": []string{"collection", "records"},
			},
		},
		{
			Name:        "update_collection_record",
			Description: "Update a Collection record's title, Markdown content (supports native callouts and toggles), tags, and/or atomically set or clear (unset_properties) typed property values.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":       map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"record":           map[string]any{"type": "string", "description": "Record UUID, short prefix, or exact title"},
					"title":            map[string]any{"type": "string", "description": "Optional new title"},
					"content":          map[string]any{"type": "string", "description": "Optional replacement Markdown body"},
					"pinned":           map[string]any{"type": "boolean"},
					"hidden":           map[string]any{"type": "boolean", "description": "Hide or unhide record in desktop foreground views"},
					"tags":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Preferred record-level tags (avoids leaving trailing #tag text in the Markdown body; replaces existing tags when provided on update)"},
					"properties":       map[string]any{"type": "object", "description": "Map of property name or ID -> value to set"},
					"unset_properties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Property names or IDs to clear"},
				},
				"required": []string{"collection", "record"},
			},
		},
		{
			Name:        "delete_collection_record",
			Description: "Soft-delete (or permanently delete) a record in a Collection by UUID, short prefix, or title.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"record":     map[string]any{"type": "string", "description": "Record UUID, short prefix, or exact title"},
					"permanent":  map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"collection", "record"},
			},
		},
		{
			Name:        "collection_template_list",
			Description: "List all active record templates defined on a Collection (including is_default flag, title_pattern, and pre-filled properties).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
				},
				"required": []string{"collection"},
			},
		},
		{
			Name:        "collection_template_get",
			Description: "Get full details (Markdown body, resolved human-readable properties, title_pattern, is_default) for a single Collection template.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"template":   map[string]any{"type": "string", "description": "Template UUID, short prefix, or name"},
				},
				"required": []string{"collection", "template"},
			},
		},
		{
			Name:        "collection_template_create",
			Description: "Create a new record template inside a Collection with optional title_pattern (supporting @Today, @Now, @Time, @Weekday), pre-filled property values, Markdown body (or clone from_note_id), and optional is_default flag.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":    map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"name":          map[string]any{"type": "string", "description": "Template display name"},
					"icon":          map[string]any{"type": "string", "description": "Optional emoji/icon"},
					"description":   map[string]any{"type": "string", "description": "Optional short description"},
					"title_pattern": map[string]any{"type": "string", "description": "Optional record title pattern supporting @Today, @Now, @Time, @Weekday"},
					"content":       map[string]any{"type": "string", "description": "Optional Markdown template body"},
					"from_note_id":  map[string]any{"type": "string", "description": "Optional existing Collection record ID/prefix/title to clone as template"},
					"properties":    map[string]any{"type": "object", "description": "Pre-filled Collection property values keyed by property name or ID"},
					"is_default":    map[string]any{"type": "boolean", "default": false, "description": "Set as the Collection's single default template"},
				},
				"required": []string{"collection"},
			},
		},
		{
			Name:        "collection_template_update",
			Description: "Update an existing Collection template's name, icon, description, title_pattern, Markdown body, pre-filled properties (or unset_properties), or is_default flag.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":       map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"template":         map[string]any{"type": "string", "description": "Template UUID, short prefix, or name"},
					"name":             map[string]any{"type": "string"},
					"icon":             map[string]any{"type": "string"},
					"description":      map[string]any{"type": "string"},
					"title_pattern":    map[string]any{"type": "string"},
					"content":          map[string]any{"type": "string", "description": "Replacement Markdown body"},
					"properties":       map[string]any{"type": "object", "description": "Pre-filled property values to set/merge (keyed by property name or ID)"},
					"unset_properties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Property names or IDs to remove from template pre-fills"},
					"is_default":       map[string]any{"type": "boolean"},
				},
				"required": []string{"collection", "template"},
			},
		},
		{
			Name:        "collection_template_duplicate",
			Description: "Duplicate an existing Collection template (copies title_pattern, pre-filled properties, and rich body with is_default=false).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"template":   map[string]any{"type": "string", "description": "Template UUID, short prefix, or name"},
				},
				"required": []string{"collection", "template"},
			},
		},
		{
			Name:        "collection_template_set_default",
			Description: "Set a Collection template as the single default template (used automatically by + New), or pass empty/omit template to clear the default back to blank record.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"template":   map[string]any{"type": "string", "description": "Template UUID, short prefix, or name; omit or pass empty string to clear default"},
				},
				"required": []string{"collection"},
			},
		},
		{
			Name:        "collection_template_delete",
			Description: "Delete a template from a Collection by UUID, short prefix, or name.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"template":   map[string]any{"type": "string", "description": "Template UUID, short prefix, or name"},
					"permanent":  map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"collection", "template"},
			},
		},
		{
			Name:        "collection_template_instantiate",
			Description: "Create a new record inside a Collection from a template (or from the Collection's default template when template is omitted), expanding @Today/@Now/@Time/@Weekday and copying pre-filled properties and rich body.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection UUID, short prefix, or name"},
					"template":   map[string]any{"type": "string", "description": "Template UUID, short prefix, or name (omit to use the Collection's default template)"},
					"title":      map[string]any{"type": "string", "description": "Optional record title override"},
					"properties": map[string]any{"type": "object", "description": "Optional property overrides keyed by property name or ID"},
					"extra_tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"pinned":     map[string]any{"type": "boolean"},
				},
				"required": []string{"collection"},
			},
		},
	}
}

func (e *Engine) handleCollectionToolsCall(ctx context.Context, reqID json.RawMessage, name string, rawArgs json.RawMessage) (*RPCResponse, bool) {
	switch name {
	case "list_collections":
		var args struct {
			IncludeDeleted  bool   `json:"include_deleted"`
			IncludeEmbedded bool   `json:"include_embedded"`
			Hidden          string `json:"hidden"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		vis, err := parseMCPVisibility(args.Hidden)
		if err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		cols, err := e.ops.ListCollectionsWithVisibility(ctx, args.IncludeDeleted, args.IncludeEmbedded, vis)
		return toolResp(reqID, map[string]any{"collections": cols}, err), true

	case "get_collection":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.GetCollection(ctx, firstNonEmptyRef(args.Collection, args.CollectionID, args.ID))
		return toolResp(reqID, res, err), true

	case "create_collection":
		var args noteops.CreateCollectionInput
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.CreateCollection(ctx, args)
		return toolResp(reqID, res, err), true

	case "update_collection":
		var args struct {
			Collection     string          `json:"collection"`
			CollectionID   string          `json:"collection_id"`
			ID             string          `json:"id"`
			Name           *string         `json:"name"`
			Icon           *string         `json:"icon"`
			Description    *string         `json:"description"`
			Folder         *string         `json:"folder"`
			FolderID       *string         `json:"folder_id"`
			MoveToRoot     bool            `json:"move_to_root"`
			RecordLayout   *string         `json:"record_layout"`
			IsEmbedded     *model.FlexBool `json:"is_embedded"`
			Hidden         *model.FlexBool `json:"hidden"`
			ContentEnabled *model.FlexBool `json:"content_enabled"`
			SortOrder      *string         `json:"sort_order"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		in := noteops.UpdateDatabaseInput{
			Name:           args.Name,
			Icon:           args.Icon,
			Description:    args.Description,
			Folder:         args.Folder,
			FolderID:       args.FolderID,
			MoveToRoot:     args.MoveToRoot,
			RecordLayout:   args.RecordLayout,
			IsEmbedded:     args.IsEmbedded,
			Hidden:         args.Hidden,
			ContentEnabled: args.ContentEnabled,
			SortOrder:      args.SortOrder,
		}
		var probe map[string]json.RawMessage
		if json.Unmarshal(rawArgs, &probe) == nil {
			if _, ok := probe["folder_id"]; ok {
				in.HasFolderID = true
			}
		}
		res, err := e.ops.UpdateCollection(ctx, firstNonEmptyRef(args.Collection, args.CollectionID, args.ID), in)
		return toolResp(reqID, res, err), true

	case "delete_collection":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			ID           string `json:"id"`
			Permanent    bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		colRef := firstNonEmptyRef(args.Collection, args.CollectionID, args.ID)
		res, err := e.ops.DeleteCollection(ctx, colRef, args.Permanent)
		if err == nil && args.Permanent {
			return toolResp(reqID, map[string]any{"deleted": true, "id": res.ID}, nil), true
		}
		return toolResp(reqID, res, err), true

	case "restore_collection":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.RestoreCollection(ctx, firstNonEmptyRef(args.Collection, args.CollectionID, args.ID))
		return toolResp(reqID, res, err), true

	case "create_collection_property":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			noteops.CreateCollectionPropertyInput
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.CreateCollectionProperty(ctx, firstNonEmptyRef(args.Collection, args.CollectionID), args.CreateCollectionPropertyInput)
		return toolResp(reqID, res, err), true

	case "update_collection_property":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			Property     string `json:"property"`
			PropertyID   string `json:"property_id"`
			noteops.UpdateCollectionPropertyInput
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.UpdateCollectionProperty(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.Property, args.PropertyID),
			args.UpdateCollectionPropertyInput,
		)
		return toolResp(reqID, res, err), true

	case "delete_collection_property":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			Property     string `json:"property"`
			PropertyID   string `json:"property_id"`
			Permanent    bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		prop, err := e.ops.DeleteCollectionProperty(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.Property, args.PropertyID),
			args.Permanent,
		)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		return toolResp(reqID, map[string]any{"deleted": true, "id": prop.ID, "name": prop.Name}, nil), true

	case "create_collection_view":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			TypeAlias    string `json:"type"`
			noteops.CreateCollectionViewInput
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if strings.TrimSpace(args.ViewType) == "" && strings.TrimSpace(args.TypeAlias) != "" {
			args.ViewType = args.TypeAlias
		}
		res, err := e.ops.CreateCollectionView(ctx, firstNonEmptyRef(args.Collection, args.CollectionID), args.CreateCollectionViewInput)
		return toolResp(reqID, res, err), true

	case "update_collection_view":
		var args struct {
			Collection   string  `json:"collection"`
			CollectionID string  `json:"collection_id"`
			View         string  `json:"view"`
			ViewID       string  `json:"view_id"`
			TypeAlias    *string `json:"type"`
			noteops.UpdateCollectionViewInput
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if args.ViewType == nil && args.TypeAlias != nil {
			args.ViewType = args.TypeAlias
		}
		res, err := e.ops.UpdateCollectionView(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.View, args.ViewID),
			args.UpdateCollectionViewInput,
		)
		return toolResp(reqID, res, err), true

	case "duplicate_collection_view":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			View         string `json:"view"`
			ViewID       string `json:"view_id"`
			Name         string `json:"name"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.DuplicateCollectionView(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.View, args.ViewID),
			args.Name,
		)
		return toolResp(reqID, res, err), true

	case "reorder_collection_views":
		var args struct {
			Collection   string   `json:"collection"`
			CollectionID string   `json:"collection_id"`
			Views        []string `json:"views"`
			ViewIDs      []string `json:"view_ids"`
			Order        []string `json:"order"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		refs := args.Views
		if len(refs) == 0 {
			refs = args.ViewIDs
		}
		if len(refs) == 0 {
			refs = args.Order
		}
		views, err := e.ops.ReorderCollectionViews(ctx, firstNonEmptyRef(args.Collection, args.CollectionID), refs)
		return toolResp(reqID, map[string]any{"views": views}, err), true

	case "delete_collection_view":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			View         string `json:"view"`
			ViewID       string `json:"view_id"`
			Permanent    bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		v, err := e.ops.DeleteCollectionView(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.View, args.ViewID),
			args.Permanent,
		)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		return toolResp(reqID, map[string]any{"deleted": true, "id": v.ID, "name": v.Name}, nil), true

	case "list_collection_records":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			ID           string `json:"id"`
			View         string `json:"view"`
			ViewID       string `json:"view_id"`
			Limit        int    `json:"limit"`
			Offset       int    `json:"offset"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ListCollectionRecords(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID, args.ID),
			firstNonEmptyRef(args.View, args.ViewID),
			args.Limit,
			args.Offset,
		)
		return toolResp(reqID, res, err), true

	case "create_collection_record":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			noteops.CreateCollectionRecordInput
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.CreateCollectionRecord(ctx, firstNonEmptyRef(args.Collection, args.CollectionID), args.CreateCollectionRecordInput)
		return toolResp(reqID, res, err), true

	case "upsert_collection_records":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			noteops.UpsertCollectionRecordsInput
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.UpsertCollectionRecords(ctx, firstNonEmptyRef(args.Collection, args.CollectionID), args.UpsertCollectionRecordsInput)
		return toolResp(reqID, res, err), true

	case "update_collection_record":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			Record       string `json:"record"`
			RecordID     string `json:"record_id"`
			Row          string `json:"row"`
			ID           string `json:"id"`
			noteops.UpdateCollectionRecordInput
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.UpdateCollectionRecord(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.Record, args.RecordID, args.Row, args.ID),
			args.UpdateCollectionRecordInput,
		)
		return toolResp(reqID, res, err), true

	case "delete_collection_record":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			Record       string `json:"record"`
			RecordID     string `json:"record_id"`
			Row          string `json:"row"`
			ID           string `json:"id"`
			Permanent    bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		rec, err := e.ops.DeleteCollectionRecord(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.Record, args.RecordID, args.Row, args.ID),
			args.Permanent,
		)
		if err == nil && args.Permanent {
			return toolResp(reqID, map[string]any{"deleted": true, "id": rec.ID}, nil), true
		}
		return toolResp(reqID, rec, err), true

	case "collection_template_list":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		tpls, err := e.ops.ListCollectionTemplates(ctx, firstNonEmptyRef(args.Collection, args.CollectionID, args.ID))
		return toolResp(reqID, map[string]any{"templates": tpls}, err), true

	case "collection_template_get":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			Template     string `json:"template"`
			TemplateID   string `json:"template_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.GetCollectionTemplate(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.Template, args.TemplateID, args.ID),
		)
		return toolResp(reqID, res, err), true

	case "collection_template_create":
		var meta struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
		}
		if err := json.Unmarshal(rawArgs, &meta); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		var in noteops.CreateCollectionTemplateInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		colRef := firstNonEmptyRef(meta.Collection, meta.CollectionID)
		tpl, err := e.ops.CreateCollectionTemplate(ctx, colRef, in)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		if detail, dErr := e.ops.GetCollectionTemplate(ctx, colRef, tpl.ID); dErr == nil && detail != nil {
			return toolResp(reqID, detail, nil), true
		}
		return toolResp(reqID, noteops.BuildTemplateDetail(*tpl), nil), true

	case "collection_template_update":
		var meta struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			Template     string `json:"template"`
			TemplateID   string `json:"template_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &meta); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		var in noteops.UpdateCollectionTemplateInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		colRef := firstNonEmptyRef(meta.Collection, meta.CollectionID)
		tplRef := firstNonEmptyRef(meta.Template, meta.TemplateID, meta.ID)
		tpl, err := e.ops.UpdateCollectionTemplate(ctx, colRef, tplRef, in)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		if detail, dErr := e.ops.GetCollectionTemplate(ctx, colRef, tpl.ID); dErr == nil && detail != nil {
			return toolResp(reqID, detail, nil), true
		}
		return toolResp(reqID, noteops.BuildTemplateDetail(*tpl), nil), true

	case "collection_template_duplicate":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			Template     string `json:"template"`
			TemplateID   string `json:"template_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		colRef := firstNonEmptyRef(args.Collection, args.CollectionID)
		tplRef := firstNonEmptyRef(args.Template, args.TemplateID, args.ID)
		tpl, err := e.ops.DuplicateCollectionTemplate(ctx, colRef, tplRef)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		if detail, dErr := e.ops.GetCollectionTemplate(ctx, colRef, tpl.ID); dErr == nil && detail != nil {
			return toolResp(reqID, detail, nil), true
		}
		return toolResp(reqID, noteops.BuildTemplateDetail(*tpl), nil), true

	case "collection_template_set_default":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			Template     string `json:"template"`
			TemplateID   string `json:"template_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		colRef := firstNonEmptyRef(args.Collection, args.CollectionID)
		tplRef := firstNonEmptyRef(args.Template, args.TemplateID, args.ID)
		tpl, err := e.ops.SetDefaultCollectionTemplate(ctx, colRef, tplRef)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		if tpl == nil {
			return toolResp(reqID, map[string]any{"cleared": true}, nil), true
		}
		if detail, dErr := e.ops.GetCollectionTemplate(ctx, colRef, tpl.ID); dErr == nil && detail != nil {
			return toolResp(reqID, detail, nil), true
		}
		return toolResp(reqID, noteops.BuildTemplateDetail(*tpl), nil), true

	case "collection_template_delete":
		var args struct {
			Collection   string `json:"collection"`
			CollectionID string `json:"collection_id"`
			Template     string `json:"template"`
			TemplateID   string `json:"template_id"`
			ID           string `json:"id"`
			Permanent    bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		tpl, err := e.ops.DeleteCollectionTemplate(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.Template, args.TemplateID, args.ID),
			args.Permanent,
		)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		return toolResp(reqID, map[string]any{"deleted": true, "id": tpl.ID, "name": tpl.Name}, nil), true

	case "collection_template_instantiate":
		var args struct {
			Collection      string                     `json:"collection"`
			CollectionID    string                     `json:"collection_id"`
			Template        string                     `json:"template"`
			TemplateID      string                     `json:"template_id"`
			Title           string                     `json:"title"`
			ExtraTags       []string                   `json:"extra_tags"`
			ExtraProperties map[string]json.RawMessage `json:"extra_properties"`
			Properties      map[string]any             `json:"properties"`
			Pinned          model.FlexBool             `json:"pinned"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		note, err := e.ops.InstantiateCollectionTemplate(
			ctx,
			firstNonEmptyRef(args.Collection, args.CollectionID),
			firstNonEmptyRef(args.Template, args.TemplateID),
			noteops.InstantiateCollectionTemplateInput{
				Title:           args.Title,
				ExtraTags:       args.ExtraTags,
				ExtraProperties: args.ExtraProperties,
				Properties:      args.Properties,
				Pinned:          args.Pinned,
			},
		)
		return toolResp(reqID, note, err), true
	}

	return nil, false
}

func (e *Engine) collectionResourceDefinitions() []resourceDefinition {
	return []resourceDefinition{
		{
			URI:         "mote://collections",
			Name:        "Collections",
			Description: "Active Mote Collections with schema properties, custom views, and record counts",
			MimeType:    "application/json",
		},
	}
}

func (e *Engine) collectionResourceTemplateDefinitions() []resourceTemplateDefinition {
	return []resourceTemplateDefinition{
		{
			URITemplate: "mote://collections/{id}",
			Name:        "Collection by ID or Name",
			Description: "Read a Collection's schema properties, custom views, and records by UUID, short prefix, or name",
			MimeType:    "application/json",
		},
	}
}

func (e *Engine) handleCollectionResourceRead(ctx context.Context, reqID json.RawMessage, uri string) (*RPCResponse, bool) {
	switch {
	case uri == "mote://collections":
		cols, err := e.ops.ListCollections(ctx, false, false)
		if err != nil {
			return errorResp(reqID, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(map[string]any{"collections": cols}, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	case strings.HasPrefix(uri, "mote://collections/"):
		rawRef := strings.TrimPrefix(uri, "mote://collections/")
		if decoded, err := url.PathUnescape(rawRef); err == nil {
			rawRef = decoded
		}
		col, err := e.ops.GetCollection(ctx, rawRef)
		if err != nil {
			if errors.Is(err, noteops.ErrNotFound) {
				return errorResp(reqID, ErrCodeResourceNotFound, err.Error()), true
			}
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		var records []noteops.CollectionRecord
		if recRes, recErr := e.ops.ListCollectionRecords(ctx, col.ID, "", 100, 0); recErr == nil && recRes != nil {
			records = recRes.Records
		}
		if records == nil {
			records = []noteops.CollectionRecord{}
		}
		payload := map[string]any{
			"collection": col,
			"records":    records,
		}
		raw, _ := json.MarshalIndent(payload, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true
	}

	return nil, false
}
