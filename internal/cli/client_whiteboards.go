package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func whiteboardAPIPath(boardRef, suffix string, extraQuery url.Values) string {
	trimmed := strings.TrimSpace(boardRef)
	vals := url.Values{}
	for k, vs := range extraQuery {
		for _, v := range vs {
			vals.Add(k, v)
		}
	}
	seg := url.PathEscape(trimmed)
	if strings.Contains(trimmed, "/") || trimmed == "." || trimmed == ".." {
		seg = "_"
		vals.Set("ref", trimmed)
	}
	path := "/api/v1/whiteboards/" + seg + suffix
	if enc := vals.Encode(); enc != "" {
		path += "?" + enc
	}
	return path
}

func (c *Client) UpdateWhiteboard(ctx context.Context, boardRef string, in noteops.UpdateWhiteboardInput) (*model.Whiteboard, error) {
	payload := make(map[string]any)
	if in.Title != nil {
		payload["title"] = *in.Title
	}
	if in.Pinned != nil {
		payload["pinned"] = bool(*in.Pinned)
	}
	if in.Hidden != nil {
		payload["hidden"] = bool(*in.Hidden)
	}
	if in.IsEmbedded != nil {
		payload["is_embedded"] = bool(*in.IsEmbedded)
	}
	if in.SceneJSON != nil {
		payload["scene_json"] = *in.SceneJSON
	}
	if in.ThumbnailSVG != nil {
		payload["thumbnail_svg"] = *in.ThumbnailSVG
	}
	if in.HasFolderID {
		if in.FolderID == nil {
			payload["folder_id"] = nil
		} else {
			payload["folder_id"] = *in.FolderID
		}
	} else if in.FolderID != nil {
		payload["folder_id"] = *in.FolderID
	} else if in.Folder != nil {
		payload["folder"] = *in.Folder
	}

	var out model.Whiteboard
	path := whiteboardAPIPath(boardRef, "", nil)
	if err := c.doJSON(ctx, http.MethodPatch, path, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ExportWhiteboardSVG(ctx context.Context, boardRef string) (string, error) {
	path := whiteboardAPIPath(boardRef, "/svg", nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "image/svg+xml, application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("request GET %s failed: %w", c.BaseURL+path, err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		var errObj struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(rawResp, &errObj) == nil && errObj.Message != "" {
			return "", fmt.Errorf("server error (%d %s): %s", resp.StatusCode, errObj.Error, errObj.Message)
		}
		return "", fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}
	trimmed := bytes.TrimSpace(rawResp)
	svgStr := string(rawResp)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var env struct {
			SVG string `json:"svg"`
		}
		if json.Unmarshal(trimmed, &env) == nil && env.SVG != "" {
			svgStr = env.SVG
		}
	}
	return svgStr, nil
}

func (c *Client) ListWhiteboardElements(ctx context.Context, boardRef string) (*noteops.WhiteboardElementsResult, error) {
	var out noteops.WhiteboardElementsResult
	path := whiteboardAPIPath(boardRef, "/elements", nil)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) AddWhiteboardElement(ctx context.Context, boardRef string, in noteops.AddWhiteboardElementInput) (*noteops.WhiteboardElementMutationResult, error) {
	var out noteops.WhiteboardElementMutationResult
	path := whiteboardAPIPath(boardRef, "/elements", nil)
	if err := c.doJSON(ctx, http.MethodPost, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateWhiteboardElement(ctx context.Context, boardRef, elemRef string, in noteops.UpdateWhiteboardElementInput) (*noteops.WhiteboardElementMutationResult, error) {
	var out noteops.WhiteboardElementMutationResult
	suffix := "/elements/" + url.PathEscape(strings.TrimSpace(elemRef))
	path := whiteboardAPIPath(boardRef, suffix, nil)
	if err := c.doJSON(ctx, http.MethodPatch, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteWhiteboardElement(ctx context.Context, boardRef, elemRef string) (*noteops.DeleteWhiteboardElementResult, error) {
	var out noteops.DeleteWhiteboardElementResult
	suffix := "/elements/" + url.PathEscape(strings.TrimSpace(elemRef))
	path := whiteboardAPIPath(boardRef, suffix, nil)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ConnectWhiteboardElements(ctx context.Context, boardRef string, in noteops.ConnectWhiteboardElementsInput) (*noteops.WhiteboardElementMutationResult, error) {
	var out noteops.WhiteboardElementMutationResult
	path := whiteboardAPIPath(boardRef, "/connect", nil)
	if err := c.doJSON(ctx, http.MethodPost, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ClearWhiteboardElements(ctx context.Context, boardRef string) (*model.Whiteboard, error) {
	var out model.Whiteboard
	path := whiteboardAPIPath(boardRef, "/clear", nil)
	if err := c.doJSON(ctx, http.MethodPost, path, map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
