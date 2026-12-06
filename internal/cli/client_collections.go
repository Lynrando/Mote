package cli

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func encodeColSeg(ref string, q valsAdder, queryKey string) string {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" || trimmed == "_" || strings.Contains(trimmed, "/") {
		q.Set(queryKey, trimmed)
		return "_"
	}
	return url.PathEscape(trimmed)
}

type valsAdder interface {
	Set(key, value string)
}

func withQuery(path string, vals url.Values) string {
	if encoded := vals.Encode(); encoded != "" {
		return path + "?" + encoded
	}
	return path
}

// --- Collections ---

func (c *Client) ListCollections(ctx context.Context, includeDeleted, includeEmbedded bool, visibility ...noteops.VisibilityFilter) ([]noteops.CollectionDetail, error) {
	vals := url.Values{}
	if includeDeleted {
		vals.Set("include_deleted", "true")
	}
	if includeEmbedded {
		vals.Set("include_embedded", "true")
	}
	applyVisibilityQuery(vals, visibility...)
	var resp struct {
		Collections []noteops.CollectionDetail `json:"collections"`
	}
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/collections", vals), nil, &resp); err != nil {
		return nil, err
	}
	if resp.Collections == nil {
		return []noteops.CollectionDetail{}, nil
	}
	return resp.Collections, nil
}

func (c *Client) CreateCollection(ctx context.Context, in noteops.CreateCollectionInput) (*noteops.CollectionDetail, error) {
	var out noteops.CollectionDetail
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/collections", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetCollection(ctx context.Context, colRef string) (*noteops.CollectionDetail, error) {
	vals := url.Values{}
	seg := encodeColSeg(colRef, vals, "ref")
	var out noteops.CollectionDetail
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/collections/"+seg, vals), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateCollection(ctx context.Context, colRef string, in noteops.UpdateDatabaseInput) (*noteops.CollectionDetail, error) {
	vals := url.Values{}
	seg := encodeColSeg(colRef, vals, "ref")
	var out noteops.CollectionDetail
	if err := c.doJSON(ctx, http.MethodPatch, withQuery("/api/v1/collections/"+seg, vals), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteCollection(ctx context.Context, colRef string, permanent bool) (*noteops.CollectionDetail, error) {
	vals := url.Values{}
	seg := encodeColSeg(colRef, vals, "ref")
	if permanent {
		vals.Set("permanent", "true")
	}
	var out noteops.CollectionDetail
	if err := c.doJSON(ctx, http.MethodDelete, withQuery("/api/v1/collections/"+seg, vals), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RestoreCollection(ctx context.Context, colRef string) (*noteops.CollectionDetail, error) {
	vals := url.Values{}
	seg := encodeColSeg(colRef, vals, "ref")
	var out noteops.CollectionDetail
	if err := c.doJSON(ctx, http.MethodPost, withQuery("/api/v1/collections/"+seg+"/restore", vals), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Collection Properties ---

func (c *Client) ListCollectionProperties(ctx context.Context, colRef string) ([]noteops.CollectionPropertyInfo, error) {
	vals := url.Values{}
	seg := encodeColSeg(colRef, vals, "ref")
	var resp struct {
		Properties []noteops.CollectionPropertyInfo `json:"properties"`
	}
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/collections/"+seg+"/properties", vals), nil, &resp); err != nil {
		return nil, err
	}
	if resp.Properties == nil {
		return []noteops.CollectionPropertyInfo{}, nil
	}
	return resp.Properties, nil
}

func (c *Client) CreateCollectionProperty(ctx context.Context, colRef string, in noteops.CreateCollectionPropertyInput) (*noteops.CollectionPropertyInfo, error) {
	vals := url.Values{}
	seg := encodeColSeg(colRef, vals, "ref")
	var out noteops.CollectionPropertyInfo
	if err := c.doJSON(ctx, http.MethodPost, withQuery("/api/v1/collections/"+seg+"/properties", vals), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateCollectionProperty(ctx context.Context, colRef, propRef string, in noteops.UpdateCollectionPropertyInput) (*noteops.CollectionPropertyInfo, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	propSeg := encodeColSeg(propRef, vals, "prop_ref")
	var out noteops.CollectionPropertyInfo
	if err := c.doJSON(ctx, http.MethodPatch, withQuery("/api/v1/collections/"+colSeg+"/properties/"+propSeg, vals), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteCollectionProperty(ctx context.Context, colRef, propRef string, permanent bool) (map[string]any, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	propSeg := encodeColSeg(propRef, vals, "prop_ref")
	if permanent {
		vals.Set("permanent", "true")
	}
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodDelete, withQuery("/api/v1/collections/"+colSeg+"/properties/"+propSeg, vals), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Collection Views ---

func (c *Client) ListCollectionViews(ctx context.Context, colRef string) ([]noteops.CollectionViewInfo, error) {
	vals := url.Values{}
	seg := encodeColSeg(colRef, vals, "ref")
	var resp struct {
		Views []noteops.CollectionViewInfo `json:"views"`
	}
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/collections/"+seg+"/views", vals), nil, &resp); err != nil {
		return nil, err
	}
	if resp.Views == nil {
		return []noteops.CollectionViewInfo{}, nil
	}
	return resp.Views, nil
}

func (c *Client) CreateCollectionView(ctx context.Context, colRef string, in noteops.CreateCollectionViewInput) (*noteops.CollectionViewInfo, error) {
	vals := url.Values{}
	seg := encodeColSeg(colRef, vals, "ref")
	var out noteops.CollectionViewInfo
	if err := c.doJSON(ctx, http.MethodPost, withQuery("/api/v1/collections/"+seg+"/views", vals), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateCollectionView(ctx context.Context, colRef, viewRef string, in noteops.UpdateCollectionViewInput) (*noteops.CollectionViewInfo, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	viewSeg := encodeColSeg(viewRef, vals, "view_ref")
	var out noteops.CollectionViewInfo
	if err := c.doJSON(ctx, http.MethodPatch, withQuery("/api/v1/collections/"+colSeg+"/views/"+viewSeg, vals), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DuplicateCollectionView(ctx context.Context, colRef, viewRef, newName string) (*noteops.CollectionViewInfo, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	viewSeg := encodeColSeg(viewRef, vals, "view_ref")
	var out noteops.CollectionViewInfo
	body := map[string]string{}
	if strings.TrimSpace(newName) != "" {
		body["name"] = strings.TrimSpace(newName)
	}
	if err := c.doJSON(ctx, http.MethodPost, withQuery("/api/v1/collections/"+colSeg+"/views/"+viewSeg+"/duplicate", vals), body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ReorderCollectionViews(ctx context.Context, colRef string, orderedRefs []string) ([]noteops.CollectionViewInfo, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	var resp struct {
		Views []noteops.CollectionViewInfo `json:"views"`
	}
	body := map[string]any{"views": orderedRefs}
	if err := c.doJSON(ctx, http.MethodPost, withQuery("/api/v1/collections/"+colSeg+"/views/reorder", vals), body, &resp); err != nil {
		return nil, err
	}
	if resp.Views == nil {
		return []noteops.CollectionViewInfo{}, nil
	}
	return resp.Views, nil
}

func (c *Client) DeleteCollectionView(ctx context.Context, colRef, viewRef string, permanent bool) (map[string]any, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	viewSeg := encodeColSeg(viewRef, vals, "view_ref")
	if permanent {
		vals.Set("permanent", "true")
	}
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodDelete, withQuery("/api/v1/collections/"+colSeg+"/views/"+viewSeg, vals), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Collection Records ---

func (c *Client) ListCollectionRecords(ctx context.Context, colRef, viewRef string, limit, offset int) (*noteops.CollectionRecordListResult, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	if strings.TrimSpace(viewRef) != "" {
		vals.Set("view", strings.TrimSpace(viewRef))
	}
	if limit > 0 {
		vals.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		vals.Set("offset", strconv.Itoa(offset))
	}
	var out noteops.CollectionRecordListResult
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/collections/"+colSeg+"/records", vals), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetCollectionRecord(ctx context.Context, colRef, recordRef string) (*noteops.CollectionRecord, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	recSeg := encodeColSeg(recordRef, vals, "record_ref")
	var out noteops.CollectionRecord
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/collections/"+colSeg+"/records/"+recSeg, vals), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateCollectionRecord(ctx context.Context, colRef string, in noteops.CreateCollectionRecordInput) (*noteops.CollectionRecord, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	var out noteops.CollectionRecord
	if err := c.doJSON(ctx, http.MethodPost, withQuery("/api/v1/collections/"+colSeg+"/records", vals), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateCollectionRecord(ctx context.Context, colRef, recordRef string, in noteops.UpdateCollectionRecordInput) (*noteops.CollectionRecord, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	recSeg := encodeColSeg(recordRef, vals, "record_ref")
	var out noteops.CollectionRecord
	if err := c.doJSON(ctx, http.MethodPatch, withQuery("/api/v1/collections/"+colSeg+"/records/"+recSeg, vals), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteCollectionRecord(ctx context.Context, colRef, recordRef string, permanent bool) (*noteops.CollectionRecord, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	recSeg := encodeColSeg(recordRef, vals, "record_ref")
	if permanent {
		vals.Set("permanent", "true")
	}
	var out noteops.CollectionRecord
	if err := c.doJSON(ctx, http.MethodDelete, withQuery("/api/v1/collections/"+colSeg+"/records/"+recSeg, vals), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Collection Templates ---

func encodeColTplSeg(ref string, q valsAdder, queryKey string) string {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" || trimmed == "_" || strings.EqualFold(trimmed, "default") || strings.EqualFold(trimmed, "instantiate") || strings.Contains(trimmed, "/") {
		q.Set(queryKey, trimmed)
		return "_"
	}
	return url.PathEscape(trimmed)
}

func (c *Client) ListCollectionTemplates(ctx context.Context, colRef string) ([]model.Template, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	var resp struct {
		Templates []model.Template `json:"templates"`
	}
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/collections/"+colSeg+"/templates", vals), nil, &resp); err != nil {
		return nil, err
	}
	if resp.Templates == nil {
		return []model.Template{}, nil
	}
	return resp.Templates, nil
}

func (c *Client) GetCollectionTemplate(ctx context.Context, colRef, tplRef string) (*noteops.TemplateDetail, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	tplSeg := encodeColTplSeg(tplRef, vals, "tpl_ref")
	var out noteops.TemplateDetail
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/collections/"+colSeg+"/templates/"+tplSeg, vals), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateCollectionTemplate(ctx context.Context, colRef string, in noteops.CreateCollectionTemplateInput) (*noteops.TemplateDetail, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	var out noteops.TemplateDetail
	if err := c.doJSON(ctx, http.MethodPost, withQuery("/api/v1/collections/"+colSeg+"/templates", vals), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateCollectionTemplate(ctx context.Context, colRef, tplRef string, in noteops.UpdateCollectionTemplateInput) (*noteops.TemplateDetail, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	tplSeg := encodeColTplSeg(tplRef, vals, "tpl_ref")
	var out noteops.TemplateDetail
	if err := c.doJSON(ctx, http.MethodPatch, withQuery("/api/v1/collections/"+colSeg+"/templates/"+tplSeg, vals), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DuplicateCollectionTemplate(ctx context.Context, colRef, tplRef string) (*noteops.TemplateDetail, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	tplSeg := encodeColTplSeg(tplRef, vals, "tpl_ref")
	var out noteops.TemplateDetail
	if err := c.doJSON(ctx, http.MethodPost, withQuery("/api/v1/collections/"+colSeg+"/templates/"+tplSeg+"/duplicate", vals), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SetDefaultCollectionTemplate(ctx context.Context, colRef, tplRef string) (*noteops.TemplateDetail, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	if strings.TrimSpace(tplRef) == "" {
		if err := c.doJSON(ctx, http.MethodDelete, withQuery("/api/v1/collections/"+colSeg+"/templates/default", vals), nil, nil); err != nil {
			return nil, err
		}
		return nil, nil
	}
	tplSeg := encodeColTplSeg(tplRef, vals, "tpl_ref")
	var out noteops.TemplateDetail
	if err := c.doJSON(ctx, http.MethodPost, withQuery("/api/v1/collections/"+colSeg+"/templates/"+tplSeg+"/default", vals), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteCollectionTemplate(ctx context.Context, colRef, tplRef string, permanent bool) (map[string]any, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	tplSeg := encodeColTplSeg(tplRef, vals, "tpl_ref")
	if permanent {
		vals.Set("permanent", "true")
	}
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodDelete, withQuery("/api/v1/collections/"+colSeg+"/templates/"+tplSeg, vals), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) InstantiateCollectionTemplate(ctx context.Context, colRef, tplRef string, in noteops.InstantiateCollectionTemplateInput) (*noteops.NoteDetail, error) {
	vals := url.Values{}
	colSeg := encodeColSeg(colRef, vals, "ref")
	var path string
	if strings.TrimSpace(tplRef) == "" {
		path = withQuery("/api/v1/collections/"+colSeg+"/templates/instantiate", vals)
	} else {
		tplSeg := encodeColTplSeg(tplRef, vals, "tpl_ref")
		path = withQuery("/api/v1/collections/"+colSeg+"/templates/"+tplSeg+"/instantiate", vals)
	}
	var out noteops.NoteDetail
	if err := c.doJSON(ctx, http.MethodPost, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
