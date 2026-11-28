package cli

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func noteSubresourceAPIPath(noteRef, suffix string, extra url.Values) string {
	trimmed := strings.TrimSpace(noteRef)
	vals := url.Values{}
	for k, vs := range extra {
		for _, v := range vs {
			vals.Add(k, v)
		}
	}
	seg := url.PathEscape(trimmed)
	if strings.Contains(trimmed, "/") || trimmed == "." || trimmed == ".." {
		seg = "_"
		vals.Set("ref", trimmed)
	}
	path := "/api/v1/notes/" + seg + suffix
	if enc := vals.Encode(); enc != "" {
		path += "?" + enc
	}
	return path
}

func noteBlockItemAPIPath(noteRef, blockRef, actionSuffix string) string {
	trimmedBlock := strings.TrimSpace(blockRef)
	q := url.Values{}
	blockSeg := url.PathEscape(trimmedBlock)
	if strings.Contains(trimmedBlock, "/") || trimmedBlock == "." || trimmedBlock == ".." {
		blockSeg = "_"
		q.Set("block_ref", trimmedBlock)
	}
	return noteSubresourceAPIPath(noteRef, "/blocks/"+blockSeg+actionSuffix, q)
}

func templateItemAPIPath(tplRef, suffix string, extra url.Values) string {
	trimmed := strings.TrimSpace(tplRef)
	vals := url.Values{}
	for k, vs := range extra {
		for _, v := range vs {
			vals.Add(k, v)
		}
	}
	seg := url.PathEscape(trimmed)
	if strings.Contains(trimmed, "/") || trimmed == "." || trimmed == ".." {
		seg = "_"
		vals.Set("ref", trimmed)
	}
	path := "/api/v1/templates/" + seg + suffix
	if enc := vals.Encode(); enc != "" {
		path += "?" + enc
	}
	return path
}

// --- Document Block Client Methods ---

func (c *Client) ListNoteBlocks(ctx context.Context, noteRef string) (*noteops.NoteBlocksResult, error) {
	var out noteops.NoteBlocksResult
	path := noteSubresourceAPIPath(noteRef, "/blocks", nil)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetNoteBlock(ctx context.Context, noteRef, blockRef string) (*noteops.DocumentBlockDTO, error) {
	var out noteops.DocumentBlockDTO
	path := noteBlockItemAPIPath(noteRef, blockRef, "")
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) InsertNoteBlocks(ctx context.Context, noteRef string, in noteops.InsertBlocksInput) (*noteops.NoteBlockMutationResult, error) {
	var out noteops.NoteBlockMutationResult
	path := noteSubresourceAPIPath(noteRef, "/blocks", nil)
	if err := c.doJSON(ctx, http.MethodPost, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateNoteBlock(ctx context.Context, noteRef, blockRef string, in noteops.UpdateBlockInput) (*noteops.NoteBlockMutationResult, error) {
	var out noteops.NoteBlockMutationResult
	path := noteBlockItemAPIPath(noteRef, blockRef, "")
	if err := c.doJSON(ctx, http.MethodPatch, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ConvertNoteBlock(ctx context.Context, noteRef, blockRef, targetType string, attrs map[string]any) (*noteops.NoteBlockMutationResult, error) {
	var out noteops.NoteBlockMutationResult
	path := noteBlockItemAPIPath(noteRef, blockRef, "/convert")
	payload := map[string]any{
		"target_type": targetType,
	}
	if len(attrs) > 0 {
		payload["attrs"] = attrs
	}
	if err := c.doJSON(ctx, http.MethodPost, path, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) MoveNoteBlock(ctx context.Context, noteRef, blockRef, targetBlockRef, position string) (*noteops.NoteBlockMutationResult, error) {
	var out noteops.NoteBlockMutationResult
	path := noteBlockItemAPIPath(noteRef, blockRef, "/move")
	payload := map[string]any{
		"target_block": targetBlockRef,
		"position":     position,
	}
	if err := c.doJSON(ctx, http.MethodPost, path, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteNoteBlock(ctx context.Context, noteRef, blockRef string) (*noteops.DeleteNoteBlockResult, error) {
	var out noteops.DeleteNoteBlockResult
	path := noteBlockItemAPIPath(noteRef, blockRef, "")
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Note Revision History Client Methods ---

func (c *Client) ListNoteRevisions(ctx context.Context, noteRef string) ([]noteops.NoteRevisionSummary, error) {
	var resp struct {
		Revisions []noteops.NoteRevisionSummary `json:"revisions"`
	}
	path := noteSubresourceAPIPath(noteRef, "/revisions", nil)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Revisions == nil {
		return []noteops.NoteRevisionSummary{}, nil
	}
	return resp.Revisions, nil
}

func (c *Client) GetNoteRevision(ctx context.Context, noteRef, revIDOrPrefix string) (*noteops.NoteRevisionDetail, error) {
	var out noteops.NoteRevisionDetail
	suffix := "/revisions/" + url.PathEscape(strings.TrimSpace(revIDOrPrefix))
	path := noteSubresourceAPIPath(noteRef, suffix, nil)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RestoreNoteRevision(ctx context.Context, noteRef, revIDOrPrefix string) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	suffix := "/revisions/" + url.PathEscape(strings.TrimSpace(revIDOrPrefix)) + "/restore"
	path := noteSubresourceAPIPath(noteRef, suffix, nil)
	if err := c.doJSON(ctx, http.MethodPost, path, map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Folder Restore & Template CRUD Client Methods ---

func (c *Client) RestoreFolder(ctx context.Context, ref string) (*noteops.FolderInfo, error) {
	var out noteops.FolderInfo
	path := "/api/v1/folders/_/restore?ref=" + url.QueryEscape(strings.TrimSpace(ref))
	if err := c.doJSON(ctx, http.MethodPost, path, map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetTemplate(ctx context.Context, tplRef string) (*noteops.TemplateDetail, error) {
	var out noteops.TemplateDetail
	path := templateItemAPIPath(tplRef, "", nil)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateTemplate(ctx context.Context, in noteops.CreateTemplateInput) (*noteops.TemplateDetail, error) {
	var out noteops.TemplateDetail
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/templates", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateTemplate(ctx context.Context, tplRef string, in noteops.UpdateTemplateInput) (*noteops.TemplateDetail, error) {
	var out noteops.TemplateDetail
	path := templateItemAPIPath(tplRef, "", nil)
	if err := c.doJSON(ctx, http.MethodPatch, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteTemplate(ctx context.Context, tplRef string, permanent bool) (string, error) {
	q := url.Values{}
	if permanent {
		q.Set("permanent", "true")
	}
	var resp struct {
		ID string `json:"id"`
	}
	path := templateItemAPIPath(tplRef, "", q)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &resp); err != nil {
		return "", err
	}
	return resp.ID, nil
}
