package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// CreateCollectionTemplateInput creates a reusable template scoped to a specific Collection.
// Callers may supply exact drafts via Properties, friendly typed values via PropertyValues
// (or friendly JSON inside "properties"), or clone an existing record via FromNoteID.
type CreateCollectionTemplateInput struct {
	ID             string                                  `json:"id,omitempty"`
	FromNoteID     string                                  `json:"from_note_id,omitempty"`
	Name           string                                  `json:"name,omitempty"`
	Icon           string                                  `json:"icon,omitempty"`
	Description    string                                  `json:"description,omitempty"`
	TitlePattern   string                                  `json:"title_pattern,omitempty"`
	ContentJSON    json.RawMessage                         `json:"content_json,omitempty"`
	Content        string                                  `json:"content,omitempty"`
	Tags           *[]string                               `json:"tags,omitempty"`
	Properties     *map[string]model.TemplatePropertyDraft `json:"properties,omitempty"`
	PropertyValues map[string]any                          `json:"property_values,omitempty"`
	IsDefault      bool                                    `json:"is_default,omitempty"`
	SortOrder      string                                  `json:"sort_order,omitempty"`
}

func (in *CreateCollectionTemplateInput) UnmarshalJSON(data []byte) error {
	type alias struct {
		ID             string                     `json:"id,omitempty"`
		FromNoteID     string                     `json:"from_note_id,omitempty"`
		Name           string                     `json:"name,omitempty"`
		Icon           string                     `json:"icon,omitempty"`
		Description    string                     `json:"description,omitempty"`
		TitlePattern   string                     `json:"title_pattern,omitempty"`
		ContentJSON    json.RawMessage            `json:"content_json,omitempty"`
		Content        string                     `json:"content,omitempty"`
		Tags           *[]string                  `json:"tags,omitempty"`
		Properties     map[string]json.RawMessage `json:"properties,omitempty"`
		PropertyValues map[string]any             `json:"property_values,omitempty"`
		IsDefault      model.FlexBool             `json:"is_default,omitempty"`
		SortOrder      string                     `json:"sort_order,omitempty"`
	}
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	in.ID = raw.ID
	in.FromNoteID = raw.FromNoteID
	in.Name = raw.Name
	in.Icon = raw.Icon
	in.Description = raw.Description
	in.TitlePattern = raw.TitlePattern
	in.ContentJSON = raw.ContentJSON
	in.Content = raw.Content
	in.Tags = raw.Tags
	in.PropertyValues = raw.PropertyValues
	in.IsDefault = bool(raw.IsDefault)
	in.SortOrder = raw.SortOrder

	if raw.Properties != nil {
		drafts, friendly := splitTemplatePropertiesJSON(raw.Properties)
		if drafts != nil {
			in.Properties = drafts
		}
		if len(friendly) > 0 {
			if in.PropertyValues == nil {
				in.PropertyValues = make(map[string]any, len(friendly))
			}
			for k, v := range friendly {
				if _, exists := in.PropertyValues[k]; !exists {
					in.PropertyValues[k] = v
				}
			}
		}
	}
	return nil
}

// UpdateCollectionTemplateInput patches an existing Collection template.
type UpdateCollectionTemplateInput struct {
	Name            *string                                 `json:"name,omitempty"`
	Icon            *string                                 `json:"icon,omitempty"`
	Description     *string                                 `json:"description,omitempty"`
	TitlePattern    *string                                 `json:"title_pattern,omitempty"`
	ContentJSON     *json.RawMessage                        `json:"content_json,omitempty"`
	Content         *string                                 `json:"content,omitempty"`
	Tags            *[]string                               `json:"tags,omitempty"`
	Properties      *map[string]model.TemplatePropertyDraft `json:"properties,omitempty"`
	PropertyValues  map[string]any                          `json:"property_values,omitempty"`
	UnsetProperties []string                                `json:"unset_properties,omitempty"`
	IsDefault       *bool                                   `json:"is_default,omitempty"`
	SortOrder       *string                                 `json:"sort_order,omitempty"`
}

func (in *UpdateCollectionTemplateInput) UnmarshalJSON(data []byte) error {
	type alias struct {
		Name            *string                    `json:"name,omitempty"`
		Icon            *string                    `json:"icon,omitempty"`
		Description     *string                    `json:"description,omitempty"`
		TitlePattern    *string                    `json:"title_pattern,omitempty"`
		ContentJSON     *json.RawMessage           `json:"content_json,omitempty"`
		Content         *string                    `json:"content,omitempty"`
		Tags            *[]string                  `json:"tags,omitempty"`
		Properties      map[string]json.RawMessage `json:"properties,omitempty"`
		PropertyValues  map[string]any             `json:"property_values,omitempty"`
		UnsetProperties []string                   `json:"unset_properties,omitempty"`
		IsDefault       *model.FlexBool            `json:"is_default,omitempty"`
		SortOrder       *string                    `json:"sort_order,omitempty"`
	}
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	in.Name = raw.Name
	in.Icon = raw.Icon
	in.Description = raw.Description
	in.TitlePattern = raw.TitlePattern
	in.ContentJSON = raw.ContentJSON
	in.Content = raw.Content
	in.Tags = raw.Tags
	in.PropertyValues = raw.PropertyValues
	in.UnsetProperties = raw.UnsetProperties
	if raw.IsDefault != nil {
		b := bool(*raw.IsDefault)
		in.IsDefault = &b
	}
	in.SortOrder = raw.SortOrder

	if raw.Properties != nil {
		drafts, friendly := splitTemplatePropertiesJSON(raw.Properties)
		if drafts != nil {
			in.Properties = drafts
		}
		if len(friendly) > 0 {
			if in.PropertyValues == nil {
				in.PropertyValues = make(map[string]any, len(friendly))
			}
			for k, v := range friendly {
				if _, exists := in.PropertyValues[k]; !exists {
					in.PropertyValues[k] = v
				}
			}
		}
	}
	return nil
}

// InstantiateCollectionTemplateInput creates a new Collection record from a Collection template.
type InstantiateCollectionTemplateInput struct {
	Title           string                     `json:"title,omitempty"`
	ExtraTags       []string                   `json:"extra_tags,omitempty"`
	ExtraProperties map[string]json.RawMessage `json:"extra_properties,omitempty"`
	Properties      map[string]any             `json:"properties,omitempty"`
	Pinned          model.FlexBool             `json:"pinned,omitempty"`
}

func splitTemplatePropertiesJSON(rawProps map[string]json.RawMessage) (*map[string]model.TemplatePropertyDraft, map[string]any) {
	if len(rawProps) == 0 {
		empty := map[string]model.TemplatePropertyDraft{}
		return &empty, nil
	}
	drafts := make(map[string]model.TemplatePropertyDraft, len(rawProps))
	friendly := make(map[string]any, len(rawProps))
	allDrafts := true

	for k, raw := range rawProps {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			var obj struct {
				ValueType *string `json:"value_type"`
				ValueJSON *string `json:"value_json"`
			}
			if err := json.Unmarshal(trimmed, &obj); err == nil && obj.ValueJSON != nil {
				vt := ""
				if obj.ValueType != nil {
					vt = strings.TrimSpace(*obj.ValueType)
				}
				drafts[k] = model.TemplatePropertyDraft{
					ValueType: vt,
					ValueJSON: *obj.ValueJSON,
				}
				continue
			}
		}
		allDrafts = false
		if len(trimmed) == 0 || string(trimmed) == "null" {
			friendly[k] = nil
			continue
		}
		var val any
		if err := json.Unmarshal(trimmed, &val); err == nil {
			friendly[k] = val
		} else {
			friendly[k] = string(trimmed)
		}
	}
	if allDrafts {
		return &drafts, nil
	}
	// If mixed, convert any drafts into friendly or preserve via raw JSON decoding.
	for k, d := range drafts {
		var val any
		if err := json.Unmarshal([]byte(d.ValueJSON), &val); err == nil {
			friendly[k] = val
		} else {
			friendly[k] = d.ValueJSON
		}
	}
	return nil, friendly
}

func (ws *workspaceSnapshot) collectionTemplates(dbID string) []model.Template {
	var out []model.Template
	for _, tpl := range ws.templates {
		if tpl.DeletedAt != nil {
			continue
		}
		if tpl.DatabaseID != nil && *tpl.DatabaseID == dbID {
			out = append(out, normalizeTemplateOutput(tpl))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func resolveCollectionTemplateFromList(templates []model.Template, ref string, allowDeleted bool) (*model.Template, error) {
	return resolveTemplateRef(templates, ref, allowDeleted)
}

func resolveTemplatePropertiesDisplay(props []model.PropertyDefinition, drafts map[string]model.TemplatePropertyDraft) map[string]any {
	if len(drafts) == 0 {
		return nil
	}
	propByID := make(map[string]model.PropertyDefinition, len(props))
	optsByID := make(map[string][]CollectionPropertyOption, len(props))
	for _, p := range props {
		propByID[p.ID] = p
		if isOptionBasedColPropType(p.Type) {
			optsByID[p.ID] = parseCollectionPropertyOptionsOrdered(p.ConfigJSON)
		}
	}
	out := make(map[string]any, len(drafts))
	for propID, draft := range drafts {
		p, ok := propByID[propID]
		if !ok || model.IsComputedTimestampPropType(p.Type) {
			continue
		}
		vj := strings.TrimSpace(draft.ValueJSON)
		if vj == "" || vj == "null" {
			continue
		}
		switch p.Type {
		case model.PropTypeCheckbox:
			_, b := decodeColCellRaw("checkbox", vj)
			out[p.Name] = b
		case model.PropTypeNumber:
			txt, _ := decodeColCellRaw("number", vj)
			if f, err := strconv.ParseFloat(strings.TrimSpace(txt), 64); err == nil {
				out[p.Name] = f
			} else if strings.TrimSpace(txt) != "" {
				out[p.Name] = txt
			}
		case model.PropTypeSelect, model.PropTypeStatus:
			txt, _ := decodeColCellRaw(p.Type, vj)
			if lbl := resolveColOptionLabel(optsByID[p.ID], txt); lbl != "" {
				out[p.Name] = lbl
			}
		case model.PropTypeMultiSelect:
			ids := extractActiveMultiSelectIDs(vj)
			if len(ids) > 0 {
				lbls := make([]string, 0, len(ids))
				for _, id := range ids {
					if lbl := resolveColOptionLabel(optsByID[p.ID], id); lbl != "" {
						lbls = append(lbls, lbl)
					}
				}
				out[p.Name] = lbls
			}
		default:
			txt, _ := decodeColCellRaw(p.Type, vj)
			if strings.TrimSpace(txt) != "" {
				out[p.Name] = txt
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (ws *workspaceSnapshot) buildCollectionTemplateDetail(colID string, tpl model.Template) TemplateDetail {
	norm := normalizeTemplateOutput(tpl)
	siblings := ws.collectionTemplates(colID)
	props := ws.collectionProperties(colID)
	d := BuildTemplateDetail(norm)
	d.ShortID = uniqueShortIDAmong(norm.ID, siblings, func(x model.Template) string { return x.ID })
	d.ResolvedProperties = resolveTemplatePropertiesDisplay(props, norm.Properties)
	return d
}

// normalizeCollectionTemplateDrafts resolves draft keys (by ID or name) strictly against colProps
// and normalizes option IDs and JSON encoding.
func normalizeCollectionTemplateDrafts(
	colProps []model.PropertyDefinition,
	drafts map[string]model.TemplatePropertyDraft,
) map[string]model.TemplatePropertyDraft {
	out := make(map[string]model.TemplatePropertyDraft, len(drafts))
	for rawKey, draft := range drafts {
		p, err := resolveCollectionPropertyFromList(colProps, rawKey)
		if err != nil || p == nil || p.DeletedAt != nil || p.ID == model.SysPropTagsID || model.IsComputedTimestampPropType(p.Type) {
			continue
		}
		vj := strings.TrimSpace(draft.ValueJSON)
		if vj == "" || vj == "null" {
			continue
		}
		switch p.Type {
		case model.PropTypeMultiSelect:
			rawIDs := extractActiveMultiSelectIDs(vj)
			opts := parseCollectionPropertyOptionsOrdered(p.ConfigJSON)
			var normIDs []string
			for _, tok := range rawIDs {
				resolved := tok
				for _, o := range opts {
					if o.ID == tok || strings.EqualFold(o.Label, tok) {
						resolved = o.ID
						break
					}
				}
				if resolved != "" {
					dup := false
					for _, ex := range normIDs {
						if ex == resolved {
							dup = true
							break
						}
					}
					if !dup {
						normIDs = append(normIDs, resolved)
					}
				}
			}
			if len(normIDs) == 0 {
				continue
			}
			encoded, _ := json.Marshal(normIDs)
			vj = string(encoded)
		case model.PropTypeSelect, model.PropTypeStatus:
			txt, _ := decodeColCellRaw(p.Type, vj)
			txt = strings.TrimSpace(txt)
			if txt == "" {
				continue
			}
			opts := parseCollectionPropertyOptionsOrdered(p.ConfigJSON)
			resolved := txt
			for _, o := range opts {
				if o.ID == txt || strings.EqualFold(o.Label, txt) {
					resolved = o.ID
					break
				}
			}
			encoded, _ := json.Marshal(resolved)
			vj = string(encoded)
		case model.PropTypeCheckbox:
			_, b := decodeColCellRaw("checkbox", vj)
			if b {
				vj = "true"
			} else {
				vj = "false"
			}
		default:
			if !json.Valid([]byte(vj)) {
				encoded, _ := json.Marshal(vj)
				vj = string(encoded)
			}
			// Drop empty string values on text/url/email/phone/date
			if vj == `""` {
				continue
			}
		}
		out[p.ID] = model.TemplatePropertyDraft{
			ValueType: p.Type,
			ValueJSON: vj,
		}
	}
	return out
}

// ListCollectionTemplates returns all active templates belonging to the given Collection,
// ordered stably by sort_order, created_at, id.
func (s *Service) ListCollectionTemplates(ctx context.Context, colRef string) ([]model.Template, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	tpls := ws.collectionTemplates(col.ID)
	if tpls == nil {
		tpls = []model.Template{}
	}
	return tpls, nil
}

// GetCollectionTemplate fetches a single active template inside a Collection with rendered Markdown
// and human-readable ResolvedProperties.
func (s *Service) GetCollectionTemplate(ctx context.Context, colRef, tplRef string) (*TemplateDetail, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	tpls := ws.collectionTemplates(col.ID)
	tpl, err := resolveCollectionTemplateFromList(tpls, tplRef, false)
	if err != nil {
		return nil, err
	}
	detail := ws.buildCollectionTemplateDetail(col.ID, *tpl)
	return &detail, nil
}

// CreateCollectionTemplate creates a new template scoped to a Collection (blank, from Markdown/ContentJSON,
// or cloned from an existing record). If IsDefault is true, clears is_default on sibling templates atomically.
func (s *Service) CreateCollectionTemplate(ctx context.Context, colRef string, in CreateCollectionTemplateInput) (*model.Template, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	colProps := ws.collectionProperties(col.ID)
	colPropByID := make(map[string]model.PropertyDefinition, len(colProps))
	for _, p := range colProps {
		colPropByID[p.ID] = p
	}

	var (
		name         = strings.TrimSpace(in.Name)
		icon         = strings.TrimSpace(in.Icon)
		description  = strings.TrimSpace(in.Description)
		titlePattern = strings.TrimSpace(in.TitlePattern)
		docJSON      []byte
		tags         []string
		props        = map[string]model.TemplatePropertyDraft{}
	)

	if strings.TrimSpace(in.FromNoteID) != "" {
		var srcNote *model.Note
		if rec, recErr := ws.resolveCollectionRecordRef(col.ID, in.FromNoteID, false); recErr == nil {
			srcNote = rec
		} else if n, noteErr := ws.resolveNoteRefOrTitle(in.FromNoteID); noteErr == nil {
			srcNote = n
		} else {
			return nil, recErr
		}

		if name == "" {
			name = strings.TrimSpace(srcNote.Title)
		}
		if name == "" {
			name = "Untitled"
		}
		if titlePattern == "" {
			titlePattern = strings.TrimSpace(srcNote.Title)
		}
		if len(in.ContentJSON) > 0 && string(bytes.TrimSpace(in.ContentJSON)) != "null" {
			docJSON, err = tiptap.NormalizeDocJSON(in.ContentJSON)
			if err != nil {
				return nil, &BadRequestError{Message: err.Error()}
			}
		} else if in.Content != "" {
			docJSON = tiptap.MarkdownToDocBytes(in.Content)
		} else {
			fullSrc, gErr := s.store.GetNote(ctx, srcNote.ID)
			if gErr != nil {
				return nil, gErr
			}
			var rawContent []byte
			if fullSrc != nil {
				rawContent = fullSrc.ContentJSON
			}
			docJSON, err = tiptap.NormalizeDocJSON(rawContent)
			if err != nil {
				docJSON = tiptap.EmptyDocBytes()
			}
		}
		if in.Tags != nil {
			tags = normalizeTemplateTags(*in.Tags)
		} else {
			tags = normalizeTemplateTags(ws.noteTagLabels(srcNote.ID))
		}
		// Seed properties from source record if it has values for this Collection's schema.
		for _, pv := range ws.valsByNote[srcNote.ID] {
			if pv.DeletedAt != nil || pv.PropertyID == model.SysPropTagsID {
				continue
			}
			if def, ok := colPropByID[pv.PropertyID]; ok && def.DeletedAt == nil && !model.IsComputedTimestampPropType(def.Type) {
				props[pv.PropertyID] = model.TemplatePropertyDraft{
					ValueType: def.Type,
					ValueJSON: pv.ValueJSON,
				}
			}
		}
	} else {
		if name == "" {
			return nil, &BadRequestError{Message: "template name is required"}
		}
		if len(in.ContentJSON) > 0 && string(bytes.TrimSpace(in.ContentJSON)) != "null" {
			docJSON, err = tiptap.NormalizeDocJSON(in.ContentJSON)
			if err != nil {
				return nil, &BadRequestError{Message: err.Error()}
			}
		} else if in.Content != "" {
			docJSON = tiptap.MarkdownToDocBytes(in.Content)
		} else {
			docJSON = tiptap.EmptyDocBytes()
		}
		if in.Tags != nil {
			tags = normalizeTemplateTags(*in.Tags)
		} else {
			tags = []string{}
		}
	}

	if in.Properties != nil {
		props = normalizeCollectionTemplateDrafts(colProps, *in.Properties)
	}

	// Pre-validate friendly PropertyValues keys before opening tx so typos fail cleanly.
	type pendingFriendlyProp struct {
		prop model.PropertyDefinition
		val  any
	}
	var friendlyOps []pendingFriendlyProp
	for rawKey, rawVal := range in.PropertyValues {
		p, err := resolveCollectionPropertyFromList(colProps, rawKey)
		if err != nil {
			return nil, err
		}
		if model.IsComputedTimestampPropType(p.Type) {
			return nil, &BadRequestError{Message: fmt.Sprintf("property %q (%s) is a read-only system timestamp", p.Name, p.Type)}
		}
		friendlyOps = append(friendlyOps, pendingFriendlyProp{prop: *p, val: rawVal})
	}

	nowMs := s.nowMs()
	tplID := strings.TrimSpace(in.ID)
	if tplID == "" {
		tplID = model.NewUUIDv7()
	}
	dbID := col.ID

	var (
		created      model.Template
		mutatedProps []string
	)
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		for _, op := range friendlyOps {
			propCopy := op.prop
			vj, clearVal, propMut, err := encodeRecordPropertyValueTx(ctx, tx, &propCopy, op.val, nowMs)
			if err != nil {
				return err
			}
			if propMut {
				mutatedProps = append(mutatedProps, propCopy.ID)
			}
			if clearVal {
				delete(props, propCopy.ID)
			} else {
				props[propCopy.ID] = model.TemplatePropertyDraft{
					ValueType: propCopy.Type,
					ValueJSON: vj,
				}
			}
		}

		all, err := tx.ListTemplates(ctx)
		if err != nil {
			return err
		}
		var orders []string
		for _, t := range all {
			if t.DeletedAt == nil && t.DatabaseID != nil && *t.DatabaseID == dbID {
				orders = append(orders, t.SortOrder)
			}
		}
		sortOrder := strings.TrimSpace(in.SortOrder)
		if sortOrder == "" {
			sortOrder = nextSortOrder(orders)
		}

		if in.IsDefault {
			if err := tx.ClearDefaultTemplateForDatabase(ctx, dbID, tplID, nowMs); err != nil {
				return err
			}
		}

		created = model.Template{
			ID:           tplID,
			DatabaseID:   &dbID,
			IsDefault:    in.IsDefault,
			Name:         name,
			Icon:         icon,
			Description:  description,
			Scope:        "database",
			TitlePattern: titlePattern,
			ContentJSON:  json.RawMessage(docJSON),
			Tags:         tags,
			Properties:   props,
			SortOrder:    sortOrder,
			CreatedAt:    nowMs,
			UpdatedAt:    nowMs,
			DeletedAt:    nil,
		}
		return tx.UpsertTemplate(ctx, created)
	})
	if err != nil {
		return nil, err
	}

	for _, pid := range mutatedProps {
		s.publish("property", pid, "upsert")
	}
	s.publish("template", created.ID, "upsert")
	created = normalizeTemplateOutput(created)
	return &created, nil
}

// UpdateCollectionTemplate patches a Collection template's metadata, title pattern, icon,
// pre-filled properties, rich ContentJSON/Markdown body, or default status.
func (s *Service) UpdateCollectionTemplate(ctx context.Context, colRef, tplRef string, in UpdateCollectionTemplateInput) (*model.Template, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	colProps := ws.collectionProperties(col.ID)
	tpls := ws.collectionTemplates(col.ID)
	existing, err := resolveCollectionTemplateFromList(tpls, tplRef, false)
	if err != nil {
		return nil, err
	}

	updated := *existing
	dbID := col.ID
	updated.DatabaseID = &dbID
	updated.Scope = "database"

	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" {
			return nil, &BadRequestError{Message: "template name cannot be empty"}
		}
		updated.Name = n
	}
	if in.Icon != nil {
		updated.Icon = strings.TrimSpace(*in.Icon)
	}
	if in.Description != nil {
		updated.Description = strings.TrimSpace(*in.Description)
	}
	if in.TitlePattern != nil {
		updated.TitlePattern = strings.TrimSpace(*in.TitlePattern)
	}
	if in.ContentJSON != nil {
		norm, err := tiptap.NormalizeDocJSON(*in.ContentJSON)
		if err != nil {
			return nil, &BadRequestError{Message: err.Error()}
		}
		updated.ContentJSON = json.RawMessage(norm)
	} else if in.Content != nil {
		updated.ContentJSON = json.RawMessage(tiptap.MarkdownToDocBytes(*in.Content))
	}
	if in.Tags != nil {
		updated.Tags = normalizeTemplateTags(*in.Tags)
	}
	if in.SortOrder != nil && strings.TrimSpace(*in.SortOrder) != "" {
		updated.SortOrder = strings.TrimSpace(*in.SortOrder)
	}
	if in.IsDefault != nil {
		updated.IsDefault = *in.IsDefault
	}

	// Copy properties map before mutating.
	nextProps := make(map[string]model.TemplatePropertyDraft, len(updated.Properties))
	if in.Properties != nil {
		nextProps = normalizeCollectionTemplateDrafts(colProps, *in.Properties)
	} else {
		for k, v := range updated.Properties {
			nextProps[k] = v
		}
	}

	// Validate unset_properties & friendly PropertyValues keys.
	for _, unsetKey := range in.UnsetProperties {
		p, err := resolveCollectionPropertyFromList(colProps, unsetKey)
		if err != nil {
			return nil, err
		}
		delete(nextProps, p.ID)
	}
	type pendingFriendlyProp struct {
		prop model.PropertyDefinition
		val  any
	}
	var friendlyOps []pendingFriendlyProp
	for rawKey, rawVal := range in.PropertyValues {
		p, err := resolveCollectionPropertyFromList(colProps, rawKey)
		if err != nil {
			return nil, err
		}
		if model.IsComputedTimestampPropType(p.Type) {
			return nil, &BadRequestError{Message: fmt.Sprintf("property %q (%s) is a read-only system timestamp", p.Name, p.Type)}
		}
		friendlyOps = append(friendlyOps, pendingFriendlyProp{prop: *p, val: rawVal})
	}

	nowMs := s.nowMs()
	updated.UpdatedAt = nowMs

	var mutatedProps []string
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		for _, op := range friendlyOps {
			propCopy := op.prop
			vj, clearVal, propMut, err := encodeRecordPropertyValueTx(ctx, tx, &propCopy, op.val, nowMs)
			if err != nil {
				return err
			}
			if propMut {
				mutatedProps = append(mutatedProps, propCopy.ID)
			}
			if clearVal {
				delete(nextProps, propCopy.ID)
			} else {
				nextProps[propCopy.ID] = model.TemplatePropertyDraft{
					ValueType: propCopy.Type,
					ValueJSON: vj,
				}
			}
		}
		updated.Properties = nextProps

		if in.IsDefault != nil && *in.IsDefault {
			if err := tx.ClearDefaultTemplateForDatabase(ctx, dbID, updated.ID, nowMs); err != nil {
				return err
			}
		}
		return tx.UpsertTemplate(ctx, updated)
	})
	if err != nil {
		return nil, err
	}

	for _, pid := range mutatedProps {
		s.publish("property", pid, "upsert")
	}
	s.publish("template", updated.ID, "upsert")
	updated = normalizeTemplateOutput(updated)
	return &updated, nil
}

// SetDefaultCollectionTemplate sets tplRef as the Collection's single default template,
// or clears the default back to blank record when tplRef is empty.
func (s *Service) SetDefaultCollectionTemplate(ctx context.Context, colRef, tplRef string) (*model.Template, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	tpls := ws.collectionTemplates(col.ID)
	nowMs := s.nowMs()

	if strings.TrimSpace(tplRef) == "" {
		var clearedIDs []string
		for _, t := range tpls {
			if t.IsDefault {
				clearedIDs = append(clearedIDs, t.ID)
			}
		}
		if err := s.store.WithTx(ctx, func(tx db.Tx) error {
			return tx.ClearDefaultTemplateForDatabase(ctx, col.ID, "", nowMs)
		}); err != nil {
			return nil, err
		}
		for _, id := range clearedIDs {
			s.publish("template", id, "upsert")
		}
		if len(clearedIDs) == 0 {
			s.publish("template", col.ID, "upsert")
		}
		return nil, nil
	}

	target, err := resolveCollectionTemplateFromList(tpls, tplRef, false)
	if err != nil {
		return nil, err
	}
	updated := *target
	updated.IsDefault = true
	updated.UpdatedAt = nowMs

	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.ClearDefaultTemplateForDatabase(ctx, col.ID, updated.ID, nowMs); err != nil {
			return err
		}
		return tx.UpsertTemplate(ctx, updated)
	}); err != nil {
		return nil, err
	}

	s.publish("template", updated.ID, "upsert")
	updated = normalizeTemplateOutput(updated)
	return &updated, nil
}

// DuplicateCollectionTemplate clones an existing Collection template (always with IsDefault=false).
func (s *Service) DuplicateCollectionTemplate(ctx context.Context, colRef, tplRef string) (*model.Template, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	tpls := ws.collectionTemplates(col.ID)
	src, err := resolveCollectionTemplateFromList(tpls, tplRef, false)
	if err != nil {
		return nil, err
	}

	copyName := strings.TrimSpace(src.Name)
	if copyName == "" {
		copyName = "Untitled"
	}
	copyName += " (Copy)"

	propsCopy := make(map[string]model.TemplatePropertyDraft, len(src.Properties))
	for k, v := range src.Properties {
		propsCopy[k] = v
	}
	tagsCopy := append([]string(nil), src.Tags...)
	contentCopy := append(json.RawMessage(nil), src.ContentJSON...)

	return s.CreateCollectionTemplate(ctx, col.ID, CreateCollectionTemplateInput{
		Name:         copyName,
		Icon:         src.Icon,
		Description:  src.Description,
		TitlePattern: src.TitlePattern,
		ContentJSON:  contentCopy,
		Tags:         &tagsCopy,
		Properties:   &propsCopy,
		IsDefault:    false,
	})
}

// DeleteCollectionTemplate soft-deletes (or permanently removes) a template inside a Collection.
func (s *Service) DeleteCollectionTemplate(ctx context.Context, colRef, tplRef string, permanent bool) (*model.Template, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	var candidates []model.Template
	for _, tpl := range ws.templates {
		if tpl.DatabaseID != nil && *tpl.DatabaseID == col.ID {
			if permanent || tpl.DeletedAt == nil {
				candidates = append(candidates, tpl)
			}
		}
	}
	existing, err := resolveCollectionTemplateFromList(candidates, tplRef, permanent)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	deleted := *existing
	deleted.IsDefault = false
	deleted.DeletedAt = &nowMs
	deleted.UpdatedAt = nowMs

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if permanent {
			return tx.DeleteTemplateRow(ctx, existing.ID)
		}
		return tx.UpsertTemplate(ctx, deleted)
	})
	if err != nil {
		return nil, err
	}

	s.publish("template", existing.ID, "delete")
	return &deleted, nil
}

// InstantiateCollectionTemplate creates a new record inside the Collection from tplRef
// (or from the Collection's default template when tplRef is empty), expanding {{date}}, {{time}},
// {{datetime}}, and {{weekday}} across title_pattern, rich ContentJSON, and string/date properties,
// applying all template pre-filled properties plus any ExtraProperties / Properties overrides.
func (s *Service) InstantiateCollectionTemplate(
	ctx context.Context,
	colRef string,
	tplRef string,
	in InstantiateCollectionTemplateInput,
) (*NoteDetail, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	col, err := ws.resolveCollectionRef(colRef, false)
	if err != nil {
		return nil, err
	}
	colProps := ws.collectionProperties(col.ID)
	tpls := ws.collectionTemplates(col.ID)

	var tpl *model.Template
	if strings.TrimSpace(tplRef) == "" {
		for i := range tpls {
			if tpls[i].IsDefault {
				cp := tpls[i]
				tpl = &cp
				break
			}
		}
		if tpl == nil {
			return nil, fmt.Errorf("%w: no default template set for collection %q", ErrNotFound, col.Name)
		}
	} else {
		tpl, err = resolveCollectionTemplateFromList(tpls, tplRef, false)
		if err != nil {
			return nil, err
		}
	}

	now := s.nowFn()
	nowMs := now.UnixMilli()
	replacer := templateVarReplacer(now)

	rawTitle := strings.TrimSpace(in.Title)
	if rawTitle == "" {
		rawTitle = strings.TrimSpace(tpl.TitlePattern)
	}
	if rawTitle == "" {
		rawTitle = strings.TrimSpace(tpl.Name)
	}
	resolvedTitle := strings.TrimSpace(replacer.Replace(rawTitle))

	docJSON, err := substituteDocVars(tpl.ContentJSON, replacer)
	if err != nil {
		return nil, &BadRequestError{Message: "invalid template content_json: " + err.Error()}
	}

	dbID := col.ID
	noteID := model.NewUUIDv7()
	resolvedDoc, noteLinks, _, err := ws.resolveAndBuildNoteLinks(noteID, nil, &dbID, docJSON, nowMs)
	if err != nil {
		return nil, &BadRequestError{Message: "invalid template content_json: " + err.Error()}
	}
	docJSON = resolvedDoc

	plainText, excerpt, coverBlobHash, _ := tiptap.ExtractProjection(docJSON)
	mergedTags := MergeTagLists(tpl.Tags, in.ExtraTags)

	// 1. Start from template pre-filled properties (scoped strictly to this Collection's schema).
	mergedDrafts := normalizeCollectionTemplateDrafts(colProps, tpl.Properties)
	// Expand {{date}}/{{time}}/{{datetime}}/{{weekday}} inside string-based pre-filled properties (e.g. Date, Text, URL).
	colPropByID := make(map[string]model.PropertyDefinition, len(colProps))
	for _, p := range colProps {
		colPropByID[p.ID] = p
	}
	for pid, draft := range mergedDrafts {
		p, ok := colPropByID[pid]
		if !ok {
			continue
		}
		switch p.Type {
		case model.PropTypeText, model.PropTypeDate, model.PropTypeURL, model.PropTypeEmail, model.PropTypePhone:
			var sVal string
			if err := json.Unmarshal([]byte(draft.ValueJSON), &sVal); err == nil {
				expanded := replacer.Replace(sVal)
				if expanded != sVal {
					enc, _ := json.Marshal(expanded)
					draft.ValueJSON = string(enc)
					mergedDrafts[pid] = draft
				}
			}
		}
	}

	// 2. Overlay ExtraProperties (raw JSON or {value_type, value_json}).
	for rawKey, raw := range in.ExtraProperties {
		p, err := resolveCollectionPropertyFromList(colProps, rawKey)
		if err != nil || p == nil || model.IsComputedTimestampPropType(p.Type) {
			continue
		}
		if draft, ok := parseExtraPropertyDraft(raw); ok {
			norm := normalizeCollectionTemplateDrafts(colProps, map[string]model.TemplatePropertyDraft{p.ID: draft})
			if nd, exists := norm[p.ID]; exists {
				mergedDrafts[p.ID] = nd
			}
		}
	}

	// 3. Validate friendly Properties overrides (strict check so typos fail cleanly before writing).
	type pendingOverride struct {
		prop model.PropertyDefinition
		val  any
	}
	var friendlyOverrides []pendingOverride
	for rawKey, rawVal := range in.Properties {
		p, err := resolveCollectionPropertyFromList(colProps, rawKey)
		if err != nil {
			return nil, err
		}
		if model.IsComputedTimestampPropType(p.Type) {
			return nil, &BadRequestError{Message: fmt.Sprintf("property %q (%s) is a read-only system timestamp", p.Name, p.Type)}
		}
		friendlyOverrides = append(friendlyOverrides, pendingOverride{prop: *p, val: rawVal})
	}

	var mutatedProps []string
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		for _, ov := range friendlyOverrides {
			propCopy := ov.prop
			vj, clearVal, propMut, err := encodeRecordPropertyValueTx(ctx, tx, &propCopy, ov.val, nowMs)
			if err != nil {
				return err
			}
			if propMut {
				mutatedProps = append(mutatedProps, propCopy.ID)
			}
			if clearVal {
				delete(mergedDrafts, propCopy.ID)
			} else {
				mergedDrafts[propCopy.ID] = model.TemplatePropertyDraft{
					ValueType: propCopy.Type,
					ValueJSON: vj,
				}
			}
		}

		note := model.Note{
			ID:            noteID,
			FolderID:      nil,
			DatabaseID:    &dbID,
			Title:         resolvedTitle,
			ContentJSON:   json.RawMessage(docJSON),
			PlainText:     plainText,
			Excerpt:       excerpt,
			CoverBlobHash: coverBlobHash,
			Pinned:        in.Pinned,
			CreatedAt:     nowMs,
			UpdatedAt:     nowMs,
			DeletedAt:     nil,
		}
		if err := tx.UpsertNote(ctx, note); err != nil {
			return err
		}
		if err := tx.ReplaceNoteLinks(ctx, noteID, noteLinks); err != nil {
			return err
		}
		if len(mergedTags) > 0 {
			if err := setNoteTagsTx(ctx, tx, noteID, mergedTags, nowMs); err != nil {
				return err
			}
		}
		for propID, draft := range mergedDrafts {
			if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
				NoteID:     noteID,
				PropertyID: propID,
				ValueType:  draft.ValueType,
				ValueJSON:  draft.ValueJSON,
				UpdatedAt:  nowMs,
				DeletedAt:  nil,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, pid := range mutatedProps {
		s.publish("property", pid, "upsert")
	}
	if resolvedTitle != "" || strings.TrimSpace(plainText) != "" {
		_, _ = s.ResolvePendingLinksForNote(ctx, noteID)
	}
	s.publish("note", noteID, "upsert")
	return s.GetNote(ctx, noteID)
}
