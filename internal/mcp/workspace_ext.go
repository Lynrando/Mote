package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// EngineExtras attaches optional non-noteops capabilities (blobs, sync, vaults, desktop deep links)
// so MCP tools can manage the entire Mote application surface in both HTTP and direct stdio modes.
type EngineExtras struct {
	BlobService   *blob.Service
	UploadManager *blob.UploadManager
	PublicBaseURL string
	SyncStatusFn  func() any
	SyncNowFn     func(ctx context.Context) (any, error)
	SyncGCFn      func(ctx context.Context, dryRun bool) (any, error)
	DataDir       string
	OpenURLFn     func(rawURL string) error
}

func (e *Engine) uploadManager() *blob.UploadManager {
	if e.extras.UploadManager != nil {
		return e.extras.UploadManager
	}
	e.uploadMgrMu.Lock()
	defer e.uploadMgrMu.Unlock()
	if e.fallbackUploadMgr == nil {
		e.fallbackUploadMgr = blob.NewUploadManager(0, "")
	}
	return e.fallbackUploadMgr
}

// SetExtras configures optional host capabilities on the MCP Engine.
func (e *Engine) SetExtras(ext EngineExtras) {
	if e == nil {
		return
	}
	e.extras = ext
}

func (e *Engine) handleWorkspaceExtToolCall(ctx context.Context, reqID json.RawMessage, name string, rawArgs json.RawMessage) (*RPCResponse, bool) {
	switch name {
	case "list_skills":
		res, err := e.ops.ListSkills(ctx, "")
		return toolResp(reqID, res, err), true

	case "get_skill":
		var a struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.GetSkill(ctx, a.Slug, "")
		return toolResp(reqID, res, err), true

	case "create_skill":
		var in noteops.CreateSkillInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.CreateSkill(ctx, in)
		return toolResp(reqID, res, err), true

	case "update_skill":
		var a struct {
			Slug        string   `json:"slug"`
			Description *string  `json:"description"`
			Content     *string  `json:"content"`
			Enabled     *bool    `json:"enabled"`
			Targets     []string `json:"targets"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		var rawMap map[string]any
		_ = json.Unmarshal(rawArgs, &rawMap)
		_, hasTargets := rawMap["targets"]
		res, err := e.ops.UpdateSkill(ctx, a.Slug, noteops.UpdateSkillInput{
			Description: a.Description,
			Content:     a.Content,
			Enabled:     a.Enabled,
			Targets:     a.Targets,
			SetTargets:  hasTargets,
		})
		return toolResp(reqID, res, err), true

	case "delete_skill":
		var a struct {
			Slug      string `json:"slug"`
			Permanent bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		err := e.ops.DeleteSkill(ctx, a.Slug, a.Permanent)
		return toolResp(reqID, map[string]any{"deleted": true, "slug": a.Slug}, err), true

	case "reset_builtin_skill":
		var a struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ResetBuiltinSkill(ctx, a.Slug)
		return toolResp(reqID, res, err), true

	case "sync_skills":
		var in noteops.SyncSkillsInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.SyncSkills(ctx, in)
		return toolResp(reqID, res, err), true

	case "get_skill_sync_status":
		res, err := e.ops.ListSkills(ctx, "")
		return toolResp(reqID, res, err), true

	case "import_skill":
		var a struct {
			Dir  string `json:"dir"`
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ImportSkillDir(ctx, a.Dir, a.Slug)
		return toolResp(reqID, res, err), true

	case "list_inbox":
		var in noteops.ListInboxInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ListInbox(ctx, in)
		return toolResp(reqID, res, err), true

	case "capture_inbox":
		var in noteops.CaptureInboxInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.CaptureInbox(ctx, in)
		return toolResp(reqID, res, err), true

	case "triage_inbox_item":
		var a struct {
			ID string `json:"id"`
			noteops.TriageInboxInput
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.TriageInboxItem(ctx, a.ID, a.TriageInboxInput)
		return toolResp(reqID, res, err), true

	case "snooze_inbox_item":
		var a struct {
			ID   string `json:"id"`
			Days int    `json:"days"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.SnoozeInboxItem(ctx, a.ID, a.Days)
		return toolResp(reqID, res, err), true

	case "sweep_inbox":
		var a struct {
			DryRun bool `json:"dry_run"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.SweepInbox(ctx, a.DryRun)
		return toolResp(reqID, res, err), true

	case "get_inbox_policy":
		res, err := e.ops.GetInboxPolicy(ctx)
		return toolResp(reqID, res, err), true

	case "update_inbox_policy":
		cur, err := e.ops.GetInboxPolicy(ctx)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		var patch struct {
			Enabled             *bool   `json:"enabled"`
			QuickNoteDefault    *bool   `json:"quick_note_default"`
			StaleAfterDays      *int    `json:"stale_after_days"`
			AutoDeleteAfterDays *int    `json:"auto_delete_after_days"`
			DeleteAfterDays     *int    `json:"delete_after_days"`
			DeleteMode          *string `json:"delete_mode"`
			ExemptFavorites     *bool   `json:"exempt_favorites"`
			ResetTimerOnEdit    *bool   `json:"reset_timer_on_edit"`
		}
		if err := json.Unmarshal(rawArgs, &patch); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if patch.Enabled != nil {
			cur.Enabled = *patch.Enabled
		}
		if patch.QuickNoteDefault != nil {
			cur.QuickNoteDefault = *patch.QuickNoteDefault
		}
		if patch.StaleAfterDays != nil {
			cur.StaleAfterDays = *patch.StaleAfterDays
		}
		if patch.AutoDeleteAfterDays != nil {
			cur.AutoDeleteAfterDays = *patch.AutoDeleteAfterDays
		} else if patch.DeleteAfterDays != nil {
			cur.AutoDeleteAfterDays = *patch.DeleteAfterDays
		}
		if patch.DeleteMode != nil {
			cur.DeleteMode = *patch.DeleteMode
		}
		if patch.ExemptFavorites != nil {
			cur.ExemptFavorites = *patch.ExemptFavorites
		}
		if patch.ResetTimerOnEdit != nil {
			cur.ResetTimerOnEdit = *patch.ResetTimerOnEdit
		}
		res, err := e.ops.UpdateInboxPolicy(ctx, cur)
		return toolResp(reqID, res, err), true

	case "lint_workspace":
		var a struct {
			Scope string `json:"scope"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.LintWorkspace(ctx, a.Scope)
		return toolResp(reqID, res, err), true

	case "apply_lint_fixes":
		var in noteops.ApplyLintFixesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ApplyLintFixes(ctx, in)
		return toolResp(reqID, res, err), true

	case "list_memories":
		var in noteops.ListMemoriesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ListMemories(ctx, in)
		return toolResp(reqID, res, err), true

	case "recall_memories":
		var in noteops.RecallMemoriesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.RecallMemories(ctx, in)
		return toolResp(reqID, res, err), true

	case "remember":
		var in noteops.RememberInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.Remember(ctx, in)
		return toolResp(reqID, res, err), true

	case "update_memory":
		var a struct {
			ID string `json:"id"`
			noteops.UpdateMemoryInput
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		var rawMap map[string]any
		_ = json.Unmarshal(rawArgs, &rawMap)
		if _, hasTags := rawMap["tags"]; hasTags {
			a.SetTags = true
		}
		res, err := e.ops.UpdateMemory(ctx, a.ID, a.UpdateMemoryInput)
		return toolResp(reqID, res, err), true

	case "supersede_memory":
		var a struct {
			OldID string `json:"old_id"`
			noteops.RememberInput
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.SupersedeMemory(ctx, a.OldID, a.RememberInput)
		return toolResp(reqID, res, err), true

	case "verify_memory":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.VerifyMemory(ctx, a.ID)
		return toolResp(reqID, res, err), true

	case "delete_memory":
		var a struct {
			ID        string `json:"id"`
			Permanent bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		err := e.ops.DeleteMemory(ctx, a.ID, a.Permanent)
		return toolResp(reqID, map[string]any{"deleted": true, "id": a.ID}, err), true

	case "import_external_memories":
		var in noteops.ImportExternalMemoriesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ImportExternalMemories(ctx, in)
		return toolResp(reqID, res, err), true

	case "export_memories":
		var in noteops.ExportMemoriesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ExportMemories(ctx, in)
		return toolResp(reqID, res, err), true

	case "get_graph":
		var a struct {
			Focus         string `json:"focus"`
			Hops          int    `json:"hops"`
			Hidden        string `json:"hidden"`
			IncludeHidden bool   `json:"include_hidden"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		vis, err := parseMCPVisibility(a.Hidden)
		if err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if strings.TrimSpace(a.Hidden) == "" && a.IncludeHidden {
			vis = noteops.VisibilityAll
		}
		res, err := e.ops.GetGraph(ctx, a.Focus, a.Hops, vis)
		return toolResp(reqID, res, err), true

	case "list_trash":
		var a struct {
			Hidden        string `json:"hidden"`
			IncludeHidden bool   `json:"include_hidden"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		vis, err := parseMCPVisibility(a.Hidden)
		if err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if strings.TrimSpace(a.Hidden) == "" && a.IncludeHidden {
			vis = noteops.VisibilityAll
		}
		res, err := e.ops.ListTrash(ctx, vis)
		return toolResp(reqID, res, err), true

	case "restore_note":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.RestoreNote(ctx, a.ID)
		return toolResp(reqID, res, err), true

	case "empty_trash":
		var a struct {
			IncludeHidden bool `json:"include_hidden"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		vis := noteops.VisibilityExcludeHidden
		if a.IncludeHidden {
			vis = noteops.VisibilityAll
		}
		inv, err := e.ops.ListTrash(ctx, vis)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		var nCnt, fCnt, cCnt, bCnt int
		for _, n := range inv.Notes {
			if _, err := e.ops.DeleteNote(ctx, n.ID, true); err == nil {
				nCnt++
			}
		}
		for _, w := range inv.Whiteboards {
			if _, err := e.ops.DeleteWhiteboard(ctx, w.ID, true); err == nil {
				bCnt++
			}
		}
		for _, c := range inv.Collections {
			if _, err := e.ops.DeleteCollection(ctx, c.ID, true); err == nil {
				cCnt++
			}
		}
		for _, f := range inv.Folders {
			if _, err := e.ops.DeleteFolder(ctx, f.ID, true); err == nil {
				fCnt++
			}
		}
		return toolResp(reqID, map[string]any{
			"deleted_notes":       nCnt,
			"deleted_folders":     fCnt,
			"deleted_collections": cCnt,
			"deleted_whiteboards": bCnt,
		}, nil), true

	case "rename_tag":
		var a struct {
			OldTag string `json:"old_tag"`
			NewTag string `json:"new_tag"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.RenameTag(ctx, a.OldTag, a.NewTag)
		return toolResp(reqID, res, err), true

	case "delete_tag":
		var a struct {
			Tag string `json:"tag"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.DeleteTag(ctx, a.Tag)
		return toolResp(reqID, res, err), true

	case "upload_blob":
		if e.extras.BlobService == nil {
			return toolResp(reqID, nil, fmt.Errorf("blob service unavailable")), true
		}
		var a struct {
			URL         string `json:"url"`
			FilePath    string `json:"file_path"`
			Base64      string `json:"base64"`
			UploadID    string `json:"upload_id"`
			ChunkBase64 string `json:"chunk_base64"`
			ChunkIndex  int    `json:"chunk_index"`
			Final       bool   `json:"final"`
			ContentType string `json:"content_type"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		// Mode 1: Disk-backed chunked base64 upload (for pure-MCP clients uploading larger binaries).
		if strings.TrimSpace(a.UploadID) != "" || strings.TrimSpace(a.ChunkBase64) != "" || a.Final {
			mgr := e.uploadManager()
			uploadID := strings.TrimSpace(a.UploadID)
			ct := strings.TrimSpace(a.ContentType)
			var progress blob.ChunkAppendResult
			if strings.TrimSpace(a.ChunkBase64) != "" || uploadID == "" {
				decoded, detectedCT, decErr := blob.DecodeBase64Payload(a.ChunkBase64, ct)
				if decErr != nil {
					return toolResp(reqID, nil, fmt.Errorf("invalid chunk_base64: %w", decErr)), true
				}
				ct = detectedCT
				if len(decoded) == 0 && !a.Final {
					return errorResp(reqID, ErrCodeInvalidParams, "chunk_base64 is required when final is false"), true
				}
				if len(decoded) > 0 || uploadID == "" {
					var appErr error
					progress, appErr = mgr.AppendChunk(uploadID, a.ChunkIndex, decoded, ct)
					if appErr != nil {
						return toolResp(reqID, nil, appErr), true
					}
					uploadID = progress.UploadID
				}
			}
			if !a.Final {
				return toolResp(reqID, progress, nil), true
			}
			res, finErr := mgr.FinalizeChunkSession(ctx, e.extras.BlobService, uploadID, ct)
			return toolResp(reqID, res, finErr), true
		}
		// Mode 2: Remote image URL localization.
		if strings.TrimSpace(a.URL) != "" {
			res, err := e.extras.BlobService.FetchURL(ctx, a.URL)
			return toolResp(reqID, res, err), true
		}
		// Mode 3: Local file path (local server only) or single-shot base64.
		var data []byte
		var err error
		ct := strings.TrimSpace(a.ContentType)
		if strings.TrimSpace(a.FilePath) != "" {
			data, err = os.ReadFile(a.FilePath)
			if err != nil {
				return toolResp(reqID, nil, err), true
			}
		} else if strings.TrimSpace(a.Base64) != "" {
			data, ct, err = blob.DecodeBase64Payload(a.Base64, ct)
			if err != nil {
				return toolResp(reqID, nil, err), true
			}
		} else {
			return errorResp(reqID, ErrCodeInvalidParams, "provide url, chunk_base64, base64, or file_path (or call create_blob_upload_url for direct HTTP upload)"), true
		}
		res, err := e.extras.BlobService.Upload(ctx, ct, bytes.NewReader(data), nil, nil)
		return toolResp(reqID, res, err), true

	case "create_blob_upload_url":
		if e.extras.BlobService == nil {
			return toolResp(reqID, nil, fmt.Errorf("blob service unavailable")), true
		}
		var a struct {
			ContentType string `json:"content_type"`
			Filename    string `json:"filename"`
		}
		if len(bytes.TrimSpace(rawArgs)) > 0 {
			if err := json.Unmarshal(rawArgs, &a); err != nil {
				return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
			}
		}
		baseURL := RequestBaseURLFromContext(ctx)
		if baseURL == "" {
			baseURL = strings.TrimRight(strings.TrimSpace(e.extras.PublicBaseURL), "/")
		}
		if baseURL == "" {
			return toolResp(reqID, nil, fmt.Errorf("HTTP upload URL is unavailable in stdio mode; use upload_blob with file_path, url, or chunk_base64")), true
		}
		ticket, err := e.uploadManager().CreateTicket("", a.ContentType, a.Filename)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		uploadURL := baseURL + "/api/v1/blobs/upload/" + ticket.Token
		ctHint := strings.TrimSpace(a.ContentType)
		if ctHint == "" {
			ctHint = "application/octet-stream"
		}
		fileHint := strings.TrimSpace(a.Filename)
		if fileHint == "" {
			fileHint = "image.png"
		}
		return toolResp(reqID, map[string]any{
			"upload_url":         uploadURL,
			"method":             "PUT",
			"accepts":            []string{"PUT (raw binary body)", "POST (multipart/form-data field 'file' or raw binary body)"},
			"content_type":       ctHint,
			"max_bytes":          ticket.MaxBytes,
			"expires_in_seconds": int(blob.UploadTicketTTL / 1e9),
			"expires_at":         ticket.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z"),
			"curl_example":       fmt.Sprintf("curl -sS -X PUT --data-binary @%s -H 'Content-Type: %s' '%s'", fileHint, ctHint, uploadURL),
			"embed_hint":         "After uploading, insert into a note via Markdown `![caption](/api/v1/blobs/<sha256>)` or insert_note_blocks `{type: 'moteImage', sha256: '<sha256>', caption: '...'}` (for files: `{type: 'moteAttachment', sha256: '<sha256>', filename: '...'}`).",
		}, nil), true

	case "fetch_blob_url":
		if e.extras.BlobService == nil {
			return toolResp(reqID, nil, fmt.Errorf("blob service unavailable")), true
		}
		var a struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.extras.BlobService.FetchURL(ctx, a.URL)
		return toolResp(reqID, res, err), true

	case "create_note_revision":
		var a struct {
			NoteID string `json:"note_id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.CreateNoteRevision(ctx, a.NoteID)
		return toolResp(reqID, res, err), true

	case "export_workspace_zip":
		var a struct {
			OutPath      string `json:"out_path"`
			IncludeTrash bool   `json:"include_trash"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if strings.TrimSpace(a.OutPath) == "" {
			return errorResp(reqID, ErrCodeInvalidParams, "out_path is required"), true
		}
		var buf bytes.Buffer
		if err := e.ops.ExportWorkspaceZip(ctx, e.extras.BlobService, &buf, a.IncludeTrash); err != nil {
			return toolResp(reqID, nil, err), true
		}
		if err := os.MkdirAll(filepath.Dir(a.OutPath), 0o755); err != nil {
			return toolResp(reqID, nil, err), true
		}
		if err := os.WriteFile(a.OutPath, buf.Bytes(), 0o644); err != nil {
			return toolResp(reqID, nil, err), true
		}
		return toolResp(reqID, map[string]any{"path": a.OutPath, "bytes": buf.Len()}, nil), true

	case "import_markdown":
		var in noteops.ImportMarkdownInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ImportMarkdown(ctx, in)
		return toolResp(reqID, res, err), true

	case "get_sync_status":
		if e.extras.SyncStatusFn == nil {
			return toolResp(reqID, map[string]any{"enabled": false, "state": "disabled"}, nil), true
		}
		return toolResp(reqID, e.extras.SyncStatusFn(), nil), true

	case "trigger_sync":
		if e.extras.SyncNowFn == nil {
			return toolResp(reqID, nil, fmt.Errorf("sync folder is not configured")), true
		}
		res, err := e.extras.SyncNowFn(ctx)
		return toolResp(reqID, res, err), true

	case "run_sync_gc":
		if e.extras.SyncGCFn == nil {
			return toolResp(reqID, nil, fmt.Errorf("sync folder is not configured")), true
		}
		var a struct {
			DryRun bool `json:"dry_run"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		rep, err := e.extras.SyncGCFn(ctx, a.DryRun)
		return toolResp(reqID, rep, err), true

	case "get_workspace_config":
		prefs, err := e.ops.ListWorkspacePrefs(ctx)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		pol, _ := e.ops.GetInboxPolicy(ctx)
		skCfg, _ := e.ops.GetSkillSyncConfig(ctx)
		return toolResp(reqID, map[string]any{
			"prefs":        prefs,
			"inbox_policy": pol,
			"skills_sync":  skCfg,
		}, nil), true

	case "update_workspace_config":
		var a struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		k := strings.TrimSpace(a.Key)
		if k == "" {
			return errorResp(reqID, ErrCodeInvalidParams, "key is required"), true
		}
		if _, err := e.ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
			{Key: k, ValueJSON: string(a.Value)},
		}, nil); err != nil {
			return toolResp(reqID, nil, err), true
		}
		return toolResp(reqID, map[string]any{"updated": true, "key": k}, nil), true

	case "list_vaults":
		cur := config.NormalizeDataDirPath(e.extras.DataDir)
		recent := config.ListRecentVaults()
		if recent == nil {
			recent = []config.RecentVault{}
		}
		return toolResp(reqID, map[string]any{
			"current":      cur,
			"current_name": config.VaultDisplayName(cur),
			"recent":       recent,
		}, nil), true

	case "get_workspace_status":
		st, err := e.ops.GetWorkspaceStatus(ctx)
		return toolResp(reqID, st, err), true

	case "open_in_app":
		var a struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		rawURL := strings.TrimSpace(a.URL)
		if rawURL == "" {
			return errorResp(reqID, ErrCodeInvalidParams, "url is required"), true
		}
		if e.extras.OpenURLFn != nil {
			if err := e.extras.OpenURLFn(rawURL); err != nil {
				return toolResp(reqID, nil, err), true
			}
			return toolResp(reqID, map[string]any{"opened": true, "url": rawURL}, nil), true
		}
		if e.broker != nil {
			e.broker.Publish(model.ChangeEvent{Entity: "desktop", ID: rawURL, Action: "open_url"})
			return toolResp(reqID, map[string]any{"opened": true, "url": rawURL}, nil), true
		}
		return toolResp(reqID, map[string]any{"opened": false, "url": rawURL, "note": "no attached desktop window"}, nil), true

	default:
		return nil, false
	}
}

func (e *Engine) workspaceExtResourceDefinitions() []resourceDefinition {
	return []resourceDefinition{
		{
			URI:         "mote://inbox",
			Name:        "Inbox Stream",
			Description: "Active and Stale memos in Mote's Inbox along with lifecycle countdowns and policy",
			MimeType:    "application/json",
		},
		{
			URI:         "mote://skills",
			Name:        "Managed Agent Skills",
			Description: "All built-in and custom Agent Skills stored in Mote's Skills system folder",
			MimeType:    "application/json",
		},
		{
			URI:         "mote://memory",
			Name:        "Unified Agent Memory",
			Description: "Active cross-agent memories stored in Mote's Memory Collection",
			MimeType:    "application/json",
		},
		{
			URI:         "mote://graph",
			Name:        "Workspace Knowledge Graph",
			Description: "Nodes and links across notes, collections, and whiteboards",
			MimeType:    "application/json",
		},
	}
}

func (e *Engine) workspaceExtResourceTemplateDefinitions() []resourceTemplateDefinition {
	return []resourceTemplateDefinition{
		{
			URITemplate: "mote://skills/{slug}",
			Name:        "Skill by Slug",
			Description: "Read a single Agent Skill's canonical SKILL.md from Mote's Skills folder",
			MimeType:    "text/markdown",
		},
	}
}

func (e *Engine) handleWorkspaceExtResourceRead(ctx context.Context, reqID json.RawMessage, uri string) (*RPCResponse, bool) {
	switch {
	case uri == "mote://inbox":
		res, err := e.ops.ListInbox(ctx, noteops.ListInboxInput{State: "all", Limit: 100})
		if err != nil {
			return errorResp(reqID, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	case uri == "mote://skills":
		res, err := e.ops.ListSkills(ctx, "")
		if err != nil {
			return errorResp(reqID, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	case strings.HasPrefix(uri, "mote://skills/"):
		slug := strings.TrimPrefix(uri, "mote://skills/")
		if dec, err := url.PathUnescape(slug); err == nil {
			slug = dec
		}
		sk, err := e.ops.GetSkill(ctx, slug, "")
		if err != nil {
			return errorResp(reqID, ErrCodeResourceNotFound, err.Error()), true
		}
		text := ""
		if len(sk.FileContents) > 0 {
			text = sk.FileContents[0].Content
		}
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "text/markdown",
				"text":     text,
			}},
		}), true

	case uri == "mote://memory":
		res, err := e.ops.ListMemories(ctx, noteops.ListMemoriesInput{Status: "active", Limit: 200})
		if err != nil {
			return errorResp(reqID, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	case uri == "mote://graph":
		res, err := e.ops.GetGraph(ctx, "", 0, noteops.VisibilityExcludeHidden)
		if err != nil {
			return errorResp(reqID, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	default:
		return nil, false
	}
}
