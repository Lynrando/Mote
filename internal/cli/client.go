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
	return c.SearchNotesWithMode(ctx, q, "", scope, folder, tag, limit, offset, visibility...)
}

func (c *Client) SearchNotesWithMode(ctx context.Context, q, mode, scope, folder, tag string, limit, offset int, visibility ...noteops.VisibilityFilter) (*noteops.NoteListResult, error) {
	vals := url.Values{}
	if q != "" {
		vals.Set("q", q)
	}
	if strings.TrimSpace(mode) != "" {
		vals.Set("mode", strings.TrimSpace(mode))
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
	if q != "" && strings.TrimSpace(mode) != "" {
		path = "/api/v1/notes/search"
	}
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
	path := noteSubresourceAPIPath(idOrPrefix, "/backlinks", vals)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetUnlinkedMentions(ctx context.Context, idOrPrefix string, visibility ...noteops.VisibilityFilter) (*noteops.UnlinkedMentionsResult, error) {
	var out noteops.UnlinkedMentionsResult
	vals := url.Values{}
	applyVisibilityQuery(vals, visibility...)
	path := noteSubresourceAPIPath(idOrPrefix, "/unlinked-mentions", vals)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) LinkUnlinkedMention(ctx context.Context, sourceRef, targetRef string) (*noteops.LinkMentionResult, error) {
	var out noteops.LinkMentionResult
	path := noteSubresourceAPIPath(sourceRef, "/link-mention", nil)
	body := map[string]string{
		"source_note_id": strings.TrimSpace(sourceRef),
		"target_note_id": strings.TrimSpace(targetRef),
	}
	if err := c.doJSON(ctx, http.MethodPost, path, body, &out); err != nil {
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

// ExportNotePayload holds the downloaded binary/HTML payload and metadata from GET /api/v1/notes/{id}/export.
type ExportNotePayload struct {
	NoteID   string
	Format   string
	Theme    string
	MimeType string
	Data     []byte
}

// OpenDesktopURLResult summarizes the outcome of POST /api/v1/desktop/open-url or offline deep-link resolution.
type OpenDesktopURLResult struct {
	OK     bool                 `json:"ok"`
	Opened bool                 `json:"opened"`
	Status string               `json:"status,omitempty"`
	URL    string               `json:"url"`
	Target model.DeepLinkTarget `json:"target"`
}

// OpenDesktopURL sends a validated mote:// deep link to POST /api/v1/desktop/open-url on a running server.
// Returns (result, statusCode, error). When the server is headless (HTTP 503), statusCode is 503 and error is non-nil.
func (c *Client) OpenDesktopURL(ctx context.Context, rawURL string) (*OpenDesktopURLResult, int, error) {
	payload, err := json.Marshal(map[string]string{"url": strings.TrimSpace(rawURL)})
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/v1/desktop/open-url", bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("request POST %s/api/v1/desktop/open-url failed: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		var errObj struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(rawResp, &errObj) == nil && errObj.Message != "" {
			return nil, resp.StatusCode, fmt.Errorf("server error (%d %s): %s", resp.StatusCode, errObj.Error, errObj.Message)
		}
		return nil, resp.StatusCode, fmt.Errorf("open-url failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}
	var out OpenDesktopURLResult
	if len(bytes.TrimSpace(rawResp)) > 0 {
		if err := json.Unmarshal(rawResp, &out); err != nil {
			return nil, resp.StatusCode, err
		}
	}
	out.OK = true
	out.Opened = true
	if out.Status == "" {
		out.Status = "opened"
	}
	return &out, resp.StatusCode, nil
}

// DownloadExportNote exports a single note as standalone HTML or PDF via GET /api/v1/notes/{id}/export.
func (c *Client) DownloadExportNote(ctx context.Context, noteRef, format, theme string) (*ExportNotePayload, error) {
	vals := url.Values{}
	if strings.TrimSpace(format) != "" {
		vals.Set("format", strings.TrimSpace(format))
	}
	if strings.TrimSpace(theme) != "" {
		vals.Set("theme", strings.TrimSpace(theme))
	}
	path := noteSubresourceAPIPath(noteRef, "/export", vals)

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

	data, err := io.ReadAll(io.LimitReader(resp.Body, 128<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		var errObj struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &errObj) == nil && errObj.Message != "" {
			return nil, fmt.Errorf("server error (%d %s): %s", resp.StatusCode, errObj.Error, errObj.Message)
		}
		return nil, fmt.Errorf("export note failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return &ExportNotePayload{
		NoteID:   strings.TrimSpace(resp.Header.Get("X-Mote-Note-Id")),
		Format:   strings.ToLower(strings.TrimSpace(format)),
		Theme:    strings.ToLower(strings.TrimSpace(theme)),
		MimeType: strings.TrimSpace(resp.Header.Get("Content-Type")),
		Data:     data,
	}, nil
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

func (c *Client) SyncGC(ctx context.Context, opts syncfolder.GCOptions) (*syncfolder.GCReport, error) {
	var out syncfolder.GCReport
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sync/gc", opts, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetRelayStatus(ctx context.Context) (*syncfolder.RelayStatus, error) {
	var out syncfolder.RelayStatus
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sync/relay/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ConnectRelayWithToken(ctx context.Context, endpoint, token, mode string) (*syncfolder.RelayConnectResult, error) {
	var out syncfolder.RelayConnectResult
	payload := map[string]any{
		"endpoint": endpoint,
		"token":    token,
	}
	if strings.TrimSpace(mode) != "" {
		payload["mode"] = strings.TrimSpace(mode)
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sync/relay/connect", payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) TriggerRelaySyncNow(ctx context.Context) (*syncfolder.RelayConnectResult, error) {
	var out syncfolder.RelayConnectResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sync/relay/now", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DisconnectRelay(ctx context.Context) (*syncfolder.RelayConnectResult, error) {
	var out syncfolder.RelayConnectResult
	if err := c.doJSON(ctx, http.MethodDelete, "/api/v1/sync/relay", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
