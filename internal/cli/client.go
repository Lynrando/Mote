package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/crdt"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// Client is a lightweight HTTP client for talking to a self-hosted Mote server.
type Client struct {
	BaseURL    string
	Token      string
	DeviceID   string
	HTTPClient *http.Client
}

// NewClient constructs a Client with normalized server URL and persistent/ephemeral device ID.
func NewClient(baseURL, token, deviceID string, httpClient *http.Client) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:5230"
	}
	if strings.TrimSpace(deviceID) == "" {
		deviceID = LoadOrCreateDeviceID()
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		BaseURL:    baseURL,
		Token:      strings.TrimSpace(token),
		DeviceID:   deviceID,
		HTTPClient: httpClient,
	}
}

// LoadOrCreateDeviceID loads a stable UUIDv7 from ~/.config/mote/device_id, creating and persisting
// it on first run. Falls back cleanly to a temporary UUIDv7 if the config path is not writable.
func LoadOrCreateDeviceID() string {
	dir := configDir()
	if dir != "" {
		p := filepath.Join(dir, "device_id")
		if raw, err := os.ReadFile(p); err == nil {
			if id := strings.TrimSpace(string(raw)); id != "" {
				return id
			}
		}
		id := model.NewUUIDv7()
		if err := os.MkdirAll(dir, 0o700); err == nil {
			_ = os.WriteFile(p, []byte(id+"\n"), 0o600)
		}
		return id
	}
	return model.NewUUIDv7()
}

func configDir() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "mote")
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".config", "mote")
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
	req.Header.Set("X-Mote-Device-Id", c.DeviceID)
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

func (c *Client) AppendNote(ctx context.Context, idOrPrefix, text string) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	path := "/api/v1/notes/" + url.PathEscape(idOrPrefix) + "/append"
	if err := c.doJSON(ctx, http.MethodPost, path, map[string]string{"text": text}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListOrSearchNotes(ctx context.Context, q, scope, folder, tag string, limit, offset int) (*noteops.NoteListResult, error) {
	vals := url.Values{}
	if q != "" {
		vals.Set("q", q)
	}
	if scope != "" {
		vals.Set("scope", scope)
	}
	if folder != "" {
		vals.Set("folder", folder)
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

func (c *Client) UpdateNoteMeta(ctx context.Context, idOrPrefix string, in noteops.UpdateNoteMetaInput) (*noteops.NoteDetail, error) {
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

func (c *Client) ListFolders(ctx context.Context) ([]noteops.FolderInfo, error) {
	var resp struct {
		Folders []noteops.FolderInfo `json:"folders"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/folders", nil, &resp); err != nil {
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

func (c *Client) DeleteFolder(ctx context.Context, ref string) (*noteops.FolderInfo, error) {
	var out noteops.FolderInfo
	path := "/api/v1/folders/_?ref=" + url.QueryEscape(ref)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListTags(ctx context.Context) ([]noteops.TagInfo, error) {
	var resp struct {
		Tags []noteops.TagInfo `json:"tags"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/tags", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Tags, nil
}

type bootstrapPage struct {
	BootstrapSeq int64           `json:"bootstrap_seq"`
	Stage        string          `json:"stage"`
	Items        json.RawMessage `json:"items"`
	NextAfterID  string          `json:"next_after_id"`
	NextStage    string          `json:"next_stage"`
	HasMore      bool            `json:"has_more"`
}

func (c *Client) FetchBootstrapPage(ctx context.Context, stage, afterID string, limit int) (*bootstrapPage, error) {
	vals := url.Values{}
	if stage != "" {
		vals.Set("stage", stage)
	}
	if afterID != "" {
		vals.Set("after_id", afterID)
	}
	if limit > 0 {
		vals.Set("limit", strconv.Itoa(limit))
	}
	var out bootstrapPage
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sync/bootstrap?"+vals.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetCRDTState(ctx context.Context, noteID string) (*crdt.StateResponse, error) {
	var out crdt.StateResponse
	path := "/api/v1/notes/" + url.PathEscape(noteID) + "/crdt/state?after_seq=0"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DownloadBlob(ctx context.Context, sha256 string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/v1/blobs/"+url.PathEscape(sha256), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("X-Mote-Device-Id", c.DeviceID)
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", nil
	}
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("download blob %s: HTTP %d", sha256, resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	return data, resp.Header.Get("Content-Type"), nil
}
