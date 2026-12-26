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

func firstNonEmptyRef(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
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
