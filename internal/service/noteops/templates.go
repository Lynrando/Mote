package noteops

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// CreateTemplateInput creates a new template directly or clones an existing note via FromNoteID.
type CreateTemplateInput struct {
	FromNoteID   string                                  `json:"from_note_id,omitempty"`
	Name         string                                  `json:"name,omitempty"`
	Icon         string                                  `json:"icon,omitempty"`
	Description  string                                  `json:"description,omitempty"`
	Scope        string                                  `json:"scope,omitempty"` // note | database | any
	TitlePattern string                                  `json:"title_pattern,omitempty"`
	ContentJSON  json.RawMessage                         `json:"content_json,omitempty"`
	Content      string                                  `json:"content,omitempty"`
	Tags         *[]string                               `json:"tags,omitempty"`
	Properties   *map[string]model.TemplatePropertyDraft `json:"properties,omitempty"`
	SortOrder    string                                  `json:"sort_order,omitempty"`
}

// UpdateTemplateInput patches fields on an existing template.
type UpdateTemplateInput struct {
	Name         *string                                 `json:"name,omitempty"`
	Icon         *string                                 `json:"icon,omitempty"`
	Description  *string                                 `json:"description,omitempty"`
	Scope        *string                                 `json:"scope,omitempty"`
	TitlePattern *string                                 `json:"title_pattern,omitempty"`
	ContentJSON  *json.RawMessage                        `json:"content_json,omitempty"`
	Content      *string                                 `json:"content,omitempty"`
	Tags         *[]string                               `json:"tags,omitempty"`
	Properties   *map[string]model.TemplatePropertyDraft `json:"properties,omitempty"`
	SortOrder    *string                                 `json:"sort_order,omitempty"`
}

// InstantiateTemplateInput specifies how a template is instantiated into a new note or database entry.
type InstantiateTemplateInput struct {
	Target          string                     `json:"target,omitempty"` // note | database
	FolderID        *string                    `json:"folder_id,omitempty"`
	Folder          string                     `json:"folder,omitempty"`
	Title           string                     `json:"title,omitempty"`
	ExtraTags       []string                   `json:"extra_tags,omitempty"`
	ExtraProperties map[string]json.RawMessage `json:"extra_properties,omitempty"`
	Pinned          model.FlexBool             `json:"pinned,omitempty"`
}

func normalizeTemplateScope(raw, defaultScope string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return defaultScope, nil
	}
	switch s {
	case "note", "database", "any":
		return s, nil
	default:
		return "", &BadRequestError{Message: fmt.Sprintf("invalid template scope %q (expected note, database, or any)", raw)}
	}
}

func normalizeTemplateOutput(tpl model.Template) model.Template {
	if len(tpl.ContentJSON) == 0 {
		tpl.ContentJSON = json.RawMessage(tiptap.EmptyDocBytes())
	}
	if tpl.Scope == "" {
		tpl.Scope = "any"
	}
	if tpl.Tags == nil {
		tpl.Tags = []string{}
	}
	if tpl.Properties == nil {
		tpl.Properties = map[string]model.TemplatePropertyDraft{}
	}
	return tpl
}

func normalizeTemplateTags(tags []string) []string {
	merged := MergeTagLists(tags)
	if merged == nil {
		return []string{}
	}
	return merged
}

func normalizeTemplateProperties(props map[string]model.TemplatePropertyDraft, propDefByID map[string]model.PropertyDefinition) map[string]model.TemplatePropertyDraft {
	out := make(map[string]model.TemplatePropertyDraft, len(props))
	for k, draft := range props {
		propKey := strings.TrimSpace(k)
		if propKey == "" || propKey == model.SysPropTagsID {
			continue
		}
		vt := strings.TrimSpace(draft.ValueType)
		if vt == "" {
			if def, ok := propDefByID[propKey]; ok && def.Type != "" {
				vt = def.Type
			} else {
				vt = "text"
			}
		}
		vj := strings.TrimSpace(draft.ValueJSON)
		if vj == "" {
			vj = "null"
		}
		out[propKey] = model.TemplatePropertyDraft{
			ValueType: vt,
			ValueJSON: vj,
		}
	}
	return out
}

func resolveTemplateRef(templates []model.Template, ref string, allowDeleted bool) (*model.Template, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "template id or name is required"}
	}
	// 1. Exact ID match
	for i := range templates {
		if templates[i].ID == trimmed && (allowDeleted || templates[i].DeletedAt == nil) {
			cp := normalizeTemplateOutput(templates[i])
			return &cp, nil
		}
	}

	lower := strings.ToLower(trimmed)
	// 2. Case-insensitive exact name match
	var nameMatches []model.Template
	for _, tpl := range templates {
		if !allowDeleted && tpl.DeletedAt != nil {
			continue
		}
		if strings.ToLower(strings.TrimSpace(tpl.Name)) == lower {
			nameMatches = append(nameMatches, tpl)
		}
	}
	if len(nameMatches) == 1 {
		cp := normalizeTemplateOutput(nameMatches[0])
		return &cp, nil
	}
	if len(nameMatches) > 1 {
		return nil, fmt.Errorf("%w: template name %q matched %d templates", ErrAmbiguousID, ref, len(nameMatches))
	}

	// 3. Unique ID prefix match (at least 4 chars)
	if len(trimmed) >= 4 {
		var idMatches []model.Template
		for _, tpl := range templates {
			if !allowDeleted && tpl.DeletedAt != nil {
				continue
			}
			if strings.HasPrefix(strings.ToLower(tpl.ID), lower) {
				idMatches = append(idMatches, tpl)
			}
		}
		if len(idMatches) == 1 {
			cp := normalizeTemplateOutput(idMatches[0])
			return &cp, nil
		}
		if len(idMatches) > 1 {
			return nil, fmt.Errorf("%w: template prefix %q matched %d templates", ErrAmbiguousID, ref, len(idMatches))
		}
	}

	return nil, fmt.Errorf("%w: template %q", ErrNotFound, ref)
}

// ListTemplates returns active templates, optionally filtered by scope:
// - "" (empty): all active templates
// - "note": templates applicable to standard notes (scope == "note" || scope == "any")
// - "database": templates applicable to database entries (scope == "database" || scope == "any")
// - "any": templates explicitly scoped as "any"
func (s *Service) ListTemplates(ctx context.Context, scope string) ([]model.Template, error) {
	normScope, err := normalizeTemplateScope(scope, "")
	if err != nil {
		return nil, err
	}
	all, err := s.store.ListTemplates(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.Template, 0, len(all))
	for _, tpl := range all {
		if tpl.DeletedAt != nil {
			continue
		}
		tpl = normalizeTemplateOutput(tpl)
		switch normScope {
		case "":
			out = append(out, tpl)
		case "note":
			if tpl.Scope == "note" || tpl.Scope == "any" {
				out = append(out, tpl)
			}
		case "database":
			if tpl.Scope == "database" || tpl.Scope == "any" {
				out = append(out, tpl)
			}
		case "any":
			if tpl.Scope == "any" {
				out = append(out, tpl)
			}
		}
	}
	return out, nil
}

// GetTemplate fetches a single active template by exact UUID, unique prefix, or name.
func (s *Service) GetTemplate(ctx context.Context, idOrRef string) (*model.Template, error) {
	all, err := s.store.ListTemplates(ctx)
	if err != nil {
		return nil, err
	}
	return resolveTemplateRef(all, idOrRef, false)
}

// CreateTemplate creates a new template directly or clones an existing note when FromNoteID is set.
func (s *Service) CreateTemplate(ctx context.Context, in CreateTemplateInput) (*model.Template, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}

	var (
		name         = strings.TrimSpace(in.Name)
		icon         = strings.TrimSpace(in.Icon)
		description  = strings.TrimSpace(in.Description)
		titlePattern = strings.TrimSpace(in.TitlePattern)
		docJSON      []byte
		tags         []string
		props        map[string]model.TemplatePropertyDraft
	)

	scope, err := normalizeTemplateScope(in.Scope, "any")
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(in.FromNoteID) != "" {
		srcNote, err := ws.resolveNoteRef(in.FromNoteID)
		if err != nil {
			return nil, err
		}
		if name == "" {
			name = strings.TrimSpace(srcNote.Title)
		}
		if name == "" {
			name = "Untitled template"
		}
		if titlePattern == "" {
			titlePattern = strings.TrimSpace(srcNote.Title)
		}
		if len(in.ContentJSON) > 0 && string(in.ContentJSON) != "null" {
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
		if in.Properties != nil {
			props = normalizeTemplateProperties(*in.Properties, ws.propDefByID)
		} else {
			props = make(map[string]model.TemplatePropertyDraft)
			for _, pv := range ws.valsByNote[srcNote.ID] {
				if pv.DeletedAt != nil || pv.PropertyID == model.SysPropTagsID {
					continue
				}
				if def, hasDef := ws.propDefByID[pv.PropertyID]; hasDef && def.DeletedAt != nil {
					continue
				}
				props[pv.PropertyID] = model.TemplatePropertyDraft{
					ValueType: pv.ValueType,
					ValueJSON: pv.ValueJSON,
				}
			}
		}
	} else {
		if name == "" {
			return nil, &BadRequestError{Message: "template name is required"}
		}
		if len(in.ContentJSON) > 0 && string(in.ContentJSON) != "null" {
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
		if in.Properties != nil {
			props = normalizeTemplateProperties(*in.Properties, ws.propDefByID)
		} else {
			props = map[string]model.TemplatePropertyDraft{}
		}
	}

	nowMs := s.nowMs()
	var created model.Template
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		all, err := tx.ListTemplates(ctx)
		if err != nil {
			return err
		}
		var orders []string
		for _, t := range all {
			if t.DeletedAt == nil {
				orders = append(orders, t.SortOrder)
			}
		}
		sortOrder := strings.TrimSpace(in.SortOrder)
		if sortOrder == "" {
			sortOrder = nextSortOrder(orders)
		}
		created = model.Template{
			ID:           model.NewUUIDv7(),
			Name:         name,
			Icon:         icon,
			Description:  description,
			Scope:        scope,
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

	s.publish("template", created.ID, "upsert")
	created = normalizeTemplateOutput(created)
	return &created, nil
}

// UpdateTemplate patches an existing template's metadata, content_json, tags, or properties.
func (s *Service) UpdateTemplate(ctx context.Context, idOrRef string, in UpdateTemplateInput) (*model.Template, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := resolveTemplateRef(ws.templates, idOrRef, false)
	if err != nil {
		return nil, err
	}

	updated := *existing
	nowMs := s.nowMs()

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
	if in.Scope != nil {
		sc, err := normalizeTemplateScope(*in.Scope, "any")
		if err != nil {
			return nil, err
		}
		updated.Scope = sc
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
	if in.Properties != nil {
		updated.Properties = normalizeTemplateProperties(*in.Properties, ws.propDefByID)
	}
	if in.SortOrder != nil && strings.TrimSpace(*in.SortOrder) != "" {
		updated.SortOrder = strings.TrimSpace(*in.SortOrder)
	}
	updated.UpdatedAt = nowMs

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertTemplate(ctx, updated)
	})
	if err != nil {
		return nil, err
	}

	s.publish("template", updated.ID, "upsert")
	updated = normalizeTemplateOutput(updated)
	return &updated, nil
}

// DeleteTemplate soft-deletes a template (or permanently removes it when permanent is true).
func (s *Service) DeleteTemplate(ctx context.Context, idOrRef string, permanent bool) (*model.Template, error) {
	all, err := s.store.ListTemplates(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := resolveTemplateRef(all, idOrRef, permanent)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	deleted := *existing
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

// InstantiateTemplate creates a new note or database entry from a template, expanding
// {{date}}, {{time}}, {{datetime}}, and {{weekday}} across title_pattern and content_json text nodes,
// auto-enabling the default database when target=="database", and merging tags + properties.
func (s *Service) InstantiateTemplate(ctx context.Context, idOrRef string, in InstantiateTemplateInput) (*NoteDetail, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	tpl, err := resolveTemplateRef(ws.templates, idOrRef, false)
	if err != nil {
		return nil, err
	}

	target := strings.ToLower(strings.TrimSpace(in.Target))
	if target == "" {
		if (in.FolderID != nil && strings.TrimSpace(*in.FolderID) != "") || strings.TrimSpace(in.Folder) != "" {
			target = "note"
		} else if tpl.Scope == "database" {
			target = "database"
		} else {
			target = "note"
		}
	}
	if target != "note" && target != "database" {
		return nil, &BadRequestError{Message: fmt.Sprintf("invalid instantiate target %q (expected note or database)", in.Target)}
	}

	var folderID *string
	var databaseID *string
	if target == "database" {
		dbID := model.SysDefaultDatabaseID
		databaseID = &dbID
		folderID = nil
	} else {
		if in.FolderID != nil && strings.TrimSpace(*in.FolderID) != "" {
			f, err := ws.resolveFolderRef(*in.FolderID, false)
			if err != nil {
				return nil, err
			}
			id := f.ID
			folderID = &id
		} else if strings.TrimSpace(in.Folder) != "" {
			f, err := ws.resolveFolderRef(in.Folder, false)
			if err != nil {
				return nil, err
			}
			id := f.ID
			folderID = &id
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

	noteID := model.NewUUIDv7()
	resolvedDoc, noteLinks, _, err := ws.resolveAndBuildNoteLinks(noteID, folderID, databaseID, docJSON, nowMs)
	if err != nil {
		return nil, &BadRequestError{Message: "invalid template content_json: " + err.Error()}
	}
	docJSON = resolvedDoc

	plainText, excerpt, coverBlobHash, _ := tiptap.ExtractProjection(docJSON)
	mergedTags := MergeTagLists(tpl.Tags, in.ExtraTags)

	// Merge template properties + extra_properties (extra_properties win on conflict).
	mergedProps := make(map[string]model.TemplatePropertyDraft, len(tpl.Properties)+len(in.ExtraProperties))
	for k, v := range tpl.Properties {
		mergedProps[k] = v
	}
	for k, raw := range in.ExtraProperties {
		if draft, ok := parseExtraPropertyDraft(raw); ok {
			mergedProps[k] = draft
		}
	}

	dbAutoEnabled := false

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if databaseID != nil && *databaseID == model.SysDefaultDatabaseID {
			existingDB, err := tx.GetDatabase(ctx, model.SysDefaultDatabaseID)
			if err != nil {
				return err
			}
			if existingDB == nil || existingDB.DeletedAt != nil {
				dbAutoEnabled = true
			}
			if err := ensureDefaultDatabaseTx(ctx, tx, nowMs, EnableDatabaseInput{}); err != nil {
				return err
			}
		}

		note := model.Note{
			ID:            noteID,
			FolderID:      folderID,
			DatabaseID:    databaseID,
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

		if len(mergedProps) > 0 {
			if err := applyTemplatePropertiesTx(ctx, tx, noteID, mergedProps, nowMs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if dbAutoEnabled {
		s.publish("database", model.SysDefaultDatabaseID, "upsert")
	}
	if resolvedTitle != "" || strings.TrimSpace(plainText) != "" {
		_, _ = s.ResolvePendingLinksForNote(ctx, noteID)
	}
	s.publish("note", noteID, "upsert")
	return s.GetNote(ctx, noteID)
}

func parseExtraPropertyDraft(raw json.RawMessage) (model.TemplatePropertyDraft, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return model.TemplatePropertyDraft{}, false
	}
	var obj struct {
		ValueType *string `json:"value_type"`
		ValueJSON *string `json:"value_json"`
	}
	if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && obj.ValueJSON != nil {
		vt := ""
		if obj.ValueType != nil {
			vt = strings.TrimSpace(*obj.ValueType)
		}
		return model.TemplatePropertyDraft{
			ValueType: vt,
			ValueJSON: *obj.ValueJSON,
		}, true
	}
	return model.TemplatePropertyDraft{
		ValueJSON: trimmed,
	}, true
}

func applyTemplatePropertiesTx(ctx context.Context, tx db.Tx, noteID string, props map[string]model.TemplatePropertyDraft, nowMs int64) error {
	defs, err := tx.ListPropertyDefs(ctx)
	if err != nil {
		return err
	}
	defByID := make(map[string]model.PropertyDefinition, len(defs))
	defByName := make(map[string]model.PropertyDefinition, len(defs))
	for _, d := range defs {
		if d.DeletedAt != nil {
			continue
		}
		defByID[d.ID] = d
		if lower := strings.ToLower(strings.TrimSpace(d.Name)); lower != "" {
			if _, exists := defByName[lower]; !exists {
				defByName[lower] = d
			}
		}
	}

	for rawKey, draft := range props {
		key := strings.TrimSpace(rawKey)
		if key == "" || key == model.SysPropTagsID {
			continue
		}
		def, ok := defByID[key]
		if !ok {
			def, ok = defByName[strings.ToLower(key)]
		}
		if !ok || def.DeletedAt != nil || def.ID == model.SysPropTagsID || model.IsComputedTimestampPropType(def.Type) {
			// Skip deleted, unknown, or read-only computed timestamp property definitions cleanly without failing instantiation.
			continue
		}

		valueType := strings.TrimSpace(draft.ValueType)
		if !validPropertyTypes[valueType] {
			valueType = def.Type
		}
		valueJSON := strings.TrimSpace(draft.ValueJSON)
		if valueJSON == "" || valueJSON == "null" {
			continue
		}
		if valueType == "multi_select" {
			ids := extractActiveMultiSelectIDs(valueJSON)
			if ids == nil {
				ids = []string{}
			}
			encoded, _ := json.Marshal(ids)
			valueJSON = string(encoded)
		} else if !json.Valid([]byte(valueJSON)) {
			encoded, _ := json.Marshal(valueJSON)
			valueJSON = string(encoded)
		}

		if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID:     noteID,
			PropertyID: def.ID,
			ValueType:  valueType,
			ValueJSON:  valueJSON,
			UpdatedAt:  nowMs,
			DeletedAt:  nil,
		}); err != nil {
			return err
		}
	}
	return nil
}

// Now returns the service's current clock time (respects SetNowFunc in tests).
func (s *Service) Now() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

// DuplicateTemplate clones an existing standalone template cleanly with a "(Copy)" suffix.
func (s *Service) DuplicateTemplate(ctx context.Context, idOrRef string) (*model.Template, error) {
	src, err := s.GetTemplate(ctx, idOrRef)
	if err != nil {
		return nil, err
	}
	copyName := strings.TrimSpace(src.Name)
	if copyName == "" {
		copyName = "Untitled"
	}
	copyName += " (Copy)"
	tagsCopy := append([]string(nil), src.Tags...)
	propsCopy := make(map[string]model.TemplatePropertyDraft, len(src.Properties))
	for k, v := range src.Properties {
		propsCopy[k] = v
	}
	contentCopy := append(json.RawMessage(nil), src.ContentJSON...)
	return s.CreateTemplate(ctx, CreateTemplateInput{
		Name:         copyName,
		Icon:         src.Icon,
		Description:  src.Description,
		Scope:        src.Scope,
		TitlePattern: src.TitlePattern,
		ContentJSON:  contentCopy,
		Tags:         &tagsCopy,
		Properties:   &propsCopy,
	})
}

func templateVarReplacer(now time.Time) *tiptap.TemplateReplacer {
	return tiptap.TemplateVariableReplacer(now)
}

func substituteDocVars(docJSON []byte, replacer tiptap.StringReplacer) ([]byte, error) {
	return tiptap.ApplyTemplateReplacer(docJSON, replacer)
}
