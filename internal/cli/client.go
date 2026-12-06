package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

// Client is a lightweight HTTP client for talking to the local Mote HTTP server.
type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

// NewClient constructs a Client targeting baseURL (default http://127.0.0.1:5230).
func NewClient(baseURL, token string, httpClient *http.Client) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:5230"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		BaseURL:    baseURL,
		Token:      strings.TrimSpace(token),
		HTTPClient: httpClient,
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bodyReader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("request %s %s failed: %w", method, c.BaseURL+path, err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var errObj struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(rawResp, &errObj) == nil && errObj.Message != "" {
			return fmt.Errorf("server error (%d %s): %s", resp.StatusCode, errObj.Error, errObj.Message)
		}
		return fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}
	if out != nil && len(bytes.TrimSpace(rawResp)) > 0 {
		if err := json.Unmarshal(rawResp, out); err != nil {
			return fmt.Errorf("decode response from %s: %w", path, err)
		}
	}
	return nil
}

func (c *Client) CreateNote(ctx context.Context, in noteops.CreateNoteInput) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/notes", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) AppendNote(ctx context.Context, idOrPrefix, content string) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	path := "/api/v1/notes/" + url.PathEscape(idOrPrefix) + "/append"
	if err := c.doJSON(ctx, http.MethodPost, path, map[string]string{"content": content}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func applyVisibilityQuery(vals url.Values, visibility ...noteops.VisibilityFilter) {
	if len(visibility) == 0 {
		return
	}
	v := visibility[0]
	if v != "" && v != noteops.VisibilityAll {
		vals.Set("hidden", string(v))
	}
}

func (c *Client) ListOrSearchNotes(ctx context.Context, q, scope, folder, tag string, limit, offset int, visibility ...noteops.VisibilityFilter) (*noteops.NoteListResult, error) {
	vals := url.Values{}
	if q != "" {
		vals.Set("q", q)
	}
	if scope != "" {
		vals.Set("scope", scope)
	}
	if folder != "" {
		vals.Set("folder_id", folder)
	}
	if tag != "" {
		vals.Set("tag", tag)
	}
	if limit > 0 {
		vals.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		vals.Set("offset", strconv.Itoa(offset))
	}
	applyVisibilityQuery(vals, visibility...)
	path := "/api/v1/notes"
	if encoded := vals.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out noteops.NoteListResult
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetNote(ctx context.Context, idOrPrefix string) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/notes/"+url.PathEscape(idOrPrefix), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetBacklinks(ctx context.Context, idOrPrefix string, visibility ...noteops.VisibilityFilter) (*noteops.NoteBacklinksResult, error) {
	var out noteops.NoteBacklinksResult
	vals := url.Values{}
	applyVisibilityQuery(vals, visibility...)
	path := withQuery("/api/v1/notes/"+url.PathEscape(idOrPrefix)+"/backlinks", vals)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateNote(ctx context.Context, idOrPrefix string, in noteops.UpdateNoteInput) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/notes/"+url.PathEscape(idOrPrefix), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteNote(ctx context.Context, idOrPrefix string) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	if err := c.doJSON(ctx, http.MethodDelete, "/api/v1/notes/"+url.PathEscape(idOrPrefix), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RestoreNote(ctx context.Context, idOrPrefix string) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	path := "/api/v1/notes/" + url.PathEscape(idOrPrefix) + "/restore"
	if err := c.doJSON(ctx, http.MethodPost, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListFolders(ctx context.Context, visibility ...noteops.VisibilityFilter) ([]noteops.FolderInfo, error) {
	vals := url.Values{}
	applyVisibilityQuery(vals, visibility...)
	var resp struct {
		Folders []noteops.FolderInfo `json:"folders"`
	}
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/folders", vals), nil, &resp); err != nil {
		return nil, err
	}
	return resp.Folders, nil
}

func (c *Client) CreateFolder(ctx context.Context, in noteops.CreateFolderInput) (*noteops.FolderInfo, error) {
	var out noteops.FolderInfo
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/folders", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateFolder(ctx context.Context, ref string, in noteops.UpdateFolderInput) (*noteops.FolderInfo, error) {
	var out noteops.FolderInfo
	path := "/api/v1/folders/_?ref=" + url.QueryEscape(ref)
	if err := c.doJSON(ctx, http.MethodPatch, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteFolder(ctx context.Context, ref string) (*noteops.FolderInfo, error) {
	var out noteops.FolderInfo
	path := "/api/v1/folders/_?ref=" + url.QueryEscape(ref)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListTags(ctx context.Context, visibility ...noteops.VisibilityFilter) ([]noteops.TagInfo, error) {
	vals := url.Values{}
	applyVisibilityQuery(vals, visibility...)
	var resp struct {
		Tags []noteops.TagInfo `json:"tags"`
	}
	if err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/tags", vals), nil, &resp); err != nil {
		return nil, err
	}
	return resp.Tags, nil
}

func (c *Client) ListTemplates(ctx context.Context, scope string) ([]model.Template, error) {
	path := "/api/v1/templates"
	if strings.TrimSpace(scope) != "" {
		path += "?scope=" + url.QueryEscape(strings.TrimSpace(scope))
	}
	var resp struct {
		Templates []model.Template `json:"templates"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Templates, nil
}

func (c *Client) InstantiateTemplate(ctx context.Context, idOrName string, in noteops.InstantiateTemplateInput) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	path := "/api/v1/templates/" + url.PathEscape(strings.TrimSpace(idOrName)) + "/instantiate"
	if err := c.doJSON(ctx, http.MethodPost, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListWhiteboards(ctx context.Context, includeDeleted, includeEmbedded bool, visibility ...noteops.VisibilityFilter) ([]model.WhiteboardSummary, error) {
	vals := url.Values{}
	if includeDeleted {
		vals.Set("include_deleted", "true")
	}
	if includeEmbedded {
		vals.Set("include_embedded", "true")
	}
	applyVisibilityQuery(vals, visibility...)
	path := "/api/v1/whiteboards"
	if encoded := vals.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var resp struct {
		Whiteboards []model.WhiteboardSummary `json:"whiteboards"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Whiteboards == nil {
		return []model.WhiteboardSummary{}, nil
	}
	return resp.Whiteboards, nil
}

func (c *Client) CreateWhiteboard(ctx context.Context, in noteops.CreateWhiteboardInput) (*model.Whiteboard, error) {
	var out model.Whiteboard
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/whiteboards", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetWhiteboard(ctx context.Context, idOrPrefix string) (*model.Whiteboard, error) {
	var out model.Whiteboard
	path := whiteboardAPIPath(idOrPrefix, "", nil)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteWhiteboard(ctx context.Context, idOrPrefix string, permanent bool) (*model.Whiteboard, error) {
	q := url.Values{}
	if permanent {
		q.Set("permanent", "true")
	}
	path := whiteboardAPIPath(idOrPrefix, "", q)
	var out model.Whiteboard
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RestoreWhiteboard(ctx context.Context, idOrPrefix string) (*model.Whiteboard, error) {
	var out model.Whiteboard
	path := whiteboardAPIPath(idOrPrefix, "/restore", nil)
	if err := c.doJSON(ctx, http.MethodPost, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) AttachNoteToWhiteboard(ctx context.Context, boardIDOrPrefix string, in noteops.AttachNoteToWhiteboardInput) (*model.Whiteboard, error) {
	var out model.Whiteboard
	path := whiteboardAPIPath(boardIDOrPrefix, "/attach-note", nil)
	if err := c.doJSON(ctx, http.MethodPost, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DetachNoteFromWhiteboard(ctx context.Context, boardIDOrPrefix, noteIDOrPrefix string) (*model.Whiteboard, error) {
	var out model.Whiteboard
	trimmedNote := strings.TrimSpace(noteIDOrPrefix)
	q := url.Values{}
	noteSeg := url.PathEscape(trimmedNote)
	if strings.Contains(trimmedNote, "/") || trimmedNote == "." || trimmedNote == ".." {
		noteSeg = "_"
		q.Set("note_ref", trimmedNote)
	}
	path := whiteboardAPIPath(boardIDOrPrefix, "/attach-note/"+noteSeg, q)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DownloadExportZip downloads the server-generated workspace .zip archive.
func (c *Client) DownloadExportZip(ctx context.Context, includeTrash bool) ([]byte, error) {
	path := "/api/v1/export/zip"
	if includeTrash {
		path += "?include_trash=true"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request GET %s failed: %w", c.BaseURL+path, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("export zip failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

// ImportMarkdown uploads structured Markdown files to POST /api/v1/import/markdown.
func (c *Client) ImportMarkdown(ctx context.Context, in noteops.ImportMarkdownInput) (*noteops.ImportResult, error) {
	var out noteops.ImportResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/import/markdown", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ImportZip uploads a raw .zip archive to POST /api/v1/import/zip.
func (c *Client) ImportZip(ctx context.Context, rawZip []byte, targetFolder string) (*noteops.ImportResult, error) {
	path := "/api/v1/import/zip"
	if strings.TrimSpace(targetFolder) != "" {
		path += "?folder=" + url.QueryEscape(strings.TrimSpace(targetFolder))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(rawZip))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/zip")
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request POST %s failed: %w", c.BaseURL+path, err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		var errObj struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(rawResp, &errObj) == nil && errObj.Message != "" {
			return nil, fmt.Errorf("server error (%d %s): %s", resp.StatusCode, errObj.Error, errObj.Message)
		}
		return nil, fmt.Errorf("import zip failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}
	var out noteops.ImportResult
	if err := json.Unmarshal(rawResp, &out); err != nil {
		return nil, fmt.Errorf("decode response from %s: %w", path, err)
	}
	return &out, nil
}

// SyncActionResult mirrors the JSON payload of sync config, sync now, unlock, lock, and passphrase endpoints.
type SyncActionResult struct {
	Status      syncfolder.SyncStatus  `json:"status"`
	Report      *syncfolder.SyncReport `json:"report,omitempty"`
	RecoveryKey string                 `json:"recovery_key,omitempty"`
}

func (c *Client) GetSyncStatus(ctx context.Context) (*syncfolder.SyncStatus, error) {
	var out syncfolder.SyncStatus
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sync/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SetSyncConfig(ctx context.Context, syncDir string, enabled bool, cred syncfolder.UnlockCredential) (*SyncActionResult, error) {
	var out SyncActionResult
	payload := map[string]any{
		"sync_dir": syncDir,
		"enabled":  enabled,
	}
	if !cred.IsEmpty() {
		payload["passphrase"] = cred.Secret
		if cred.Kind != "" {
			payload["credential_kind"] = cred.Kind
		}
	}
	if err := c.doJSON(ctx, http.MethodPut, "/api/v1/sync/config", payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) TriggerSyncNow(ctx context.Context) (*SyncActionResult, error) {
	var out SyncActionResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sync/now", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UnlockSync(ctx context.Context, cred syncfolder.UnlockCredential) (*SyncActionResult, error) {
	var out SyncActionResult
	payload := map[string]any{
		"credential": cred.Secret,
	}
	if cred.Kind != "" {
		payload["credential_kind"] = cred.Kind
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sync/unlock", payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) LockSync(ctx context.Context) (*SyncActionResult, error) {
	var out SyncActionResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sync/lock", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ChangeSyncPassphrase(ctx context.Context, newPassphrase string, rotateRecovery bool) (*SyncActionResult, error) {
	var out SyncActionResult
	payload := map[string]any{
		"new_passphrase":  newPassphrase,
		"rotate_recovery": rotateRecovery,
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sync/passphrase", payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
