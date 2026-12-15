package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// --- Skills client methods ---

func (c *Client) ListSkills(ctx context.Context) (*noteops.ListSkillsResult, error) {
	var out noteops.ListSkillsResult
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/skills", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetSkill(ctx context.Context, slug string) (*noteops.SkillDetail, error) {
	var out noteops.SkillDetail
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/skills/"+url.PathEscape(slug), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateSkill(ctx context.Context, in noteops.CreateSkillInput) (*noteops.SkillDetail, error) {
	var out noteops.SkillDetail
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/skills", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateSkill(ctx context.Context, slug string, in noteops.UpdateSkillInput) (*noteops.SkillDetail, error) {
	var out noteops.SkillDetail
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/skills/"+url.PathEscape(slug), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteSkill(ctx context.Context, slug string, permanent bool) error {
	p := "/api/v1/skills/" + url.PathEscape(slug)
	if permanent {
		p += "?permanent=true"
	}
	return c.doJSON(ctx, http.MethodDelete, p, nil, nil)
}

func (c *Client) ResetBuiltinSkill(ctx context.Context, slug string) (*noteops.SkillDetail, error) {
	var out noteops.SkillDetail
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/skills/"+url.PathEscape(slug)+"/reset", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SyncSkills(ctx context.Context, in noteops.SyncSkillsInput) (*noteops.SyncSkillsResult, error) {
	var out noteops.SyncSkillsResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/skills/sync", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetSkillSyncConfig(ctx context.Context) (*model.SkillSyncConfig, error) {
	var out model.SkillSyncConfig
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/skills/config", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateSkillSyncConfig(ctx context.Context, cfg model.SkillSyncConfig) (*model.SkillSyncConfig, error) {
	var out model.SkillSyncConfig
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/skills/config", cfg, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ImportSkillDir(ctx context.Context, dir, slug string) (*noteops.SkillDetail, error) {
	var out noteops.SkillDetail
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/skills/import", map[string]any{"dir": dir, "slug": slug}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Inbox client methods ---

func (c *Client) ListInbox(ctx context.Context, in noteops.ListInboxInput) (*noteops.ListInboxResult, error) {
	q := url.Values{}
	if in.State != "" {
		q.Set("state", in.State)
	}
	if in.Query != "" {
		q.Set("q", in.Query)
	}
	if in.Tag != "" {
		q.Set("tag", in.Tag)
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	if in.Offset > 0 {
		q.Set("offset", strconv.Itoa(in.Offset))
	}
	p := "/api/v1/inbox"
	if enc := q.Encode(); enc != "" {
		p += "?" + enc
	}
	var out noteops.ListInboxResult
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CaptureInbox(ctx context.Context, in noteops.CaptureInboxInput) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/inbox", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) TriageInboxItem(ctx context.Context, id string, in noteops.TriageInboxInput) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/inbox/"+url.PathEscape(id)+"/triage", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SnoozeInboxItem(ctx context.Context, id string, days int) (*noteops.NoteDetail, error) {
	var out noteops.NoteDetail
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/inbox/"+url.PathEscape(id)+"/snooze", map[string]any{"days": days}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SweepInbox(ctx context.Context, dryRun bool) (*noteops.InboxSweepResult, error) {
	var out noteops.InboxSweepResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/inbox/sweep", map[string]any{"dry_run": dryRun}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetInboxPolicy(ctx context.Context) (*model.InboxPolicy, error) {
	var out model.InboxPolicy
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/inbox/policy", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateInboxPolicy(ctx context.Context, pol model.InboxPolicy) (*model.InboxPolicy, error) {
	var out model.InboxPolicy
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/inbox/policy", pol, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Lint client methods ---

func (c *Client) LintWorkspace(ctx context.Context, scope string) (*noteops.LintReport, error) {
	var out noteops.LintReport
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/lint", map[string]any{"scope": scope}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ApplyLintFixes(ctx context.Context, in noteops.ApplyLintFixesInput) (*noteops.ApplyLintFixesResult, error) {
	var out noteops.ApplyLintFixesResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/lint/fix", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Memory client methods ---

func (c *Client) ListMemories(ctx context.Context, in noteops.ListMemoriesInput) (*noteops.ListMemoriesResult, error) {
	q := url.Values{}
	if in.Kind != "" {
		q.Set("kind", in.Kind)
	}
	if in.Scope != "" {
		q.Set("scope", in.Scope)
	}
	if in.Project != "" {
		q.Set("project", in.Project)
	}
	if in.SourceAgent != "" {
		q.Set("agent", in.SourceAgent)
	}
	if in.Status != "" {
		q.Set("status", in.Status)
	}
	if in.PinnedOnly {
		q.Set("pinned", "true")
	}
	if in.Query != "" {
		q.Set("q", in.Query)
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	if in.Offset > 0 {
		q.Set("offset", strconv.Itoa(in.Offset))
	}
	p := "/api/v1/memory"
	if enc := q.Encode(); enc != "" {
		p += "?" + enc
	}
	var out noteops.ListMemoriesResult
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RecallMemories(ctx context.Context, in noteops.RecallMemoriesInput) (*noteops.ListMemoriesResult, error) {
	var out noteops.ListMemoriesResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/memory/recall", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Remember(ctx context.Context, in noteops.RememberInput) (*noteops.MemoryItem, error) {
	var out noteops.MemoryItem
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/memory", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetMemory(ctx context.Context, id string) (*noteops.MemoryItem, error) {
	var out noteops.MemoryItem
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/memory/"+url.PathEscape(id), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateMemory(ctx context.Context, id string, in noteops.UpdateMemoryInput) (*noteops.MemoryItem, error) {
	var out noteops.MemoryItem
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/memory/"+url.PathEscape(id), in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) VerifyMemory(ctx context.Context, id string) (*noteops.MemoryItem, error) {
	var out noteops.MemoryItem
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/memory/"+url.PathEscape(id)+"/verify", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SupersedeMemory(ctx context.Context, oldID string, in noteops.RememberInput) (*noteops.MemoryItem, error) {
	var out noteops.MemoryItem
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/memory/"+url.PathEscape(oldID)+"/supersede", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteMemory(ctx context.Context, id string, permanent bool) error {
	p := "/api/v1/memory/" + url.PathEscape(id)
	if permanent {
		p += "?permanent=true"
	}
	return c.doJSON(ctx, http.MethodDelete, p, nil, nil)
}

func (c *Client) ImportMemories(ctx context.Context, in noteops.ImportExternalMemoriesInput) (*noteops.ImportExternalMemoriesResult, error) {
	var out noteops.ImportExternalMemoriesResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/memory/import", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ExportMemories(ctx context.Context, in noteops.ExportMemoriesInput) (*noteops.ExportMemoriesResult, error) {
	var out noteops.ExportMemoriesResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/memory/export", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Parity client methods ---

func (c *Client) GetGraph(ctx context.Context, focus string, hops int, includeHidden bool) (*noteops.GraphResult, error) {
	q := url.Values{}
	if strings.TrimSpace(focus) != "" {
		q.Set("focus", strings.TrimSpace(focus))
	}
	if hops > 0 {
		q.Set("hops", strconv.Itoa(hops))
	}
	if includeHidden {
		q.Set("include_hidden", "true")
	}
	p := "/api/v1/graph"
	if enc := q.Encode(); enc != "" {
		p += "?" + enc
	}
	var out noteops.GraphResult
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListTrash(ctx context.Context, includeHidden bool) (*noteops.TrashInventory, error) {
	p := "/api/v1/trash"
	if includeHidden {
		p += "?include_hidden=true"
	}
	var out noteops.TrashInventory
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) EmptyTrash(ctx context.Context, includeHidden bool) (map[string]any, error) {
	p := "/api/v1/trash"
	if includeHidden {
		p += "?include_hidden=true"
	}
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodDelete, p, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) RenameTag(ctx context.Context, oldTag, newTag string) (*noteops.RenameTagResult, error) {
	var out noteops.RenameTagResult
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/tags/"+url.PathEscape(oldTag), map[string]any{"new_tag": newTag}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteTag(ctx context.Context, tag string) (*noteops.DeleteTagResult, error) {
	var out noteops.DeleteTagResult
	if err := c.doJSON(ctx, http.MethodDelete, "/api/v1/tags/"+url.PathEscape(tag), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UploadBlobFile(ctx context.Context, filePath string) (map[string]any, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(fw, f); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/v1/blobs", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("upload failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out map[string]any
	_ = jsonUnmarshal(raw, &out)
	return out, nil
}

func (c *Client) FetchBlobURL(ctx context.Context, rawURL string) (map[string]any, error) {
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/blobs/fetch-url", map[string]any{"url": rawURL}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) DownloadBlob(ctx context.Context, sha256Hex string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/v1/blobs/"+url.PathEscape(sha256Hex), nil)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("blob %s returned HTTP %d", sha256Hex, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

func (c *Client) GetUIPrefs(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/ui-prefs", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) PatchUIPrefs(ctx context.Context, patch map[string]any) (map[string]any, error) {
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/ui-prefs", patch, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) ListVaults(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/vaults", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) GetWorkspaceStatus(ctx context.Context) (*noteops.WorkspaceStatusSummary, error) {
	var out noteops.WorkspaceStatusSummary
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateNoteRevision(ctx context.Context, noteRef string) (*noteops.NoteRevisionSummary, error) {
	var out noteops.NoteRevisionSummary
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/notes/"+url.PathEscape(noteRef)+"/revisions", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
