package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

var uiPrefsMu sync.Mutex

// syncedUIPrefKeys lists UI preference keys that represent workspace-level or user-level
// preferences synchronized across peers via the workspace_prefs table.
// Device-local keys (sidebar_width, sidebar_collapsed, sidebar_hover_default_v1,
// opaque_window, onboarding_completed, demo_seeded) remain in local ui_prefs.json only.
var syncedUIPrefKeys = map[string]struct{}{
	model.PrefKeyHomeNoteID:            {},
	model.PrefKeyManualOrder:           {},
	model.PrefKeyHomeViewMode:          {},
	model.PrefKeyHomeSortMode:          {},
	model.PrefKeyLastCodeLanguage:      {},
	model.PrefKeyExpandedFolderIDs:     {},
	model.PrefKeyRecentNoteIDs:         {},
	model.PrefKeyThemeMode:             {},
	model.PrefKeySurfaceMaterial:       {},
	model.PrefKeyPaperWidth:            {},
	model.PrefKeyPageWidth:             {},
	model.PrefKeyLanguage:              {},
	model.PrefKeyStartupOpen:           {},
	model.PrefKeyBackspaceToTitle:      {},
	model.PrefKeyQuickCreateDefault:    {},
	model.PrefKeyLastCreatedKind:       {},
	model.PrefKeyUIFontScale:           {},
	model.PrefKeyCollectionDetailsOpen: {},
	model.PrefKeyShortcuts:             {},
}

func isSyncedUIPrefKey(key string) bool {
	_, ok := syncedUIPrefKeys[key]
	return ok
}

func uiPrefsFilePath(dataDir string) string {
	return filepath.Join(dataDir, "ui_prefs.json")
}

func defaultUIPrefsMap() map[string]any {
	return map[string]any{
		"theme_mode":               "system",
		"surface_material":         "glass",
		"paper_width":              720,
		"sidebar_width":            224,
		"sidebar_collapsed":        true,
		"sidebar_hover_default_v1": true,
		"recent_note_ids":          []string{},
		"language":                 "zh-CN",
		"startup_open":             "home",
		"backspace_to_title":       true,
		"quick_create_default":     "last",
		"last_created_kind":        "note",
		"home_view_mode":           "grid",
		"home_sort_mode":           "updated",
		"manual_order":             []string{},
		"onboarding_completed":     false,
		"opaque_window":            false,
		"ui_font_scale":            "default",
		"page_width":               "standard",
	}
}

func readDiskUIPrefsRaw(dataDir string) map[string]any {
	out := make(map[string]any)
	if strings.TrimSpace(dataDir) == "" {
		return out
	}
	raw, err := os.ReadFile(uiPrefsFilePath(dataDir))
	if err != nil || len(raw) == 0 {
		return out
	}
	var disk map[string]any
	if err := json.Unmarshal(raw, &disk); err != nil {
		return out
	}
	for k, v := range disk {
		out[k] = v
	}
	return out
}

func readUIPrefsMap(dataDir string) map[string]any {
	out := defaultUIPrefsMap()
	for k, v := range readDiskUIPrefsRaw(dataDir) {
		out[k] = v
	}
	return out
}

func overlaySyncedWorkspacePrefs(ctx context.Context, ops *noteops.Service, out map[string]any) {
	if ops == nil {
		return
	}
	wsPrefs, err := ops.ListWorkspacePrefs(ctx)
	if err != nil || len(wsPrefs) == 0 {
		return
	}

	var syncedWidths map[string]any
	if existing, ok := out["note_page_widths"].(map[string]any); ok && len(existing) > 0 {
		syncedWidths = make(map[string]any, len(existing))
		for k, v := range existing {
			syncedWidths[k] = v
		}
	}

	for key, entry := range wsPrefs {
		if strings.HasPrefix(key, model.PrefKeyNotePageWidthPrefix) {
			noteID := strings.TrimSpace(strings.TrimPrefix(key, model.PrefKeyNotePageWidthPrefix))
			if noteID == "" {
				continue
			}
			var widthVal any
			if err := json.Unmarshal([]byte(entry.ValueJSON), &widthVal); err == nil {
				if s, ok := widthVal.(string); ok && s != "" {
					if syncedWidths == nil {
						syncedWidths = make(map[string]any)
					}
					syncedWidths[noteID] = s
				}
			}
			continue
		}
		if !isSyncedUIPrefKey(key) {
			continue
		}
		var parsed any
		if err := json.Unmarshal([]byte(entry.ValueJSON), &parsed); err != nil {
			continue
		}
		out[key] = parsed
	}
	if len(syncedWidths) > 0 {
		out["note_page_widths"] = syncedWidths
	}
}

func writeUIPrefsAtomic(dataDir string, prefs map[string]any) error {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dataDir, ".ui_prefs-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, uiPrefsFilePath(dataDir))
}

func (s *Server) handleGetUIPrefs(w http.ResponseWriter, r *http.Request) {
	uiPrefsMu.Lock()
	prefs := readUIPrefsMap(s.cfg.DataDir)
	uiPrefsMu.Unlock()
	overlaySyncedWorkspacePrefs(r.Context(), s.noteOps, prefs)
	writeJSON(w, http.StatusOK, prefs)
}

func (s *Server) handlePatchUIPrefs(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&patch); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var (
		syncedUpserts []model.WorkspacePref
		syncedDeletes []string
	)
	useSyncedStore := s.noteOps != nil

	if useSyncedStore {
		var existingWS map[string]model.WorkspacePref
		if _, hasWidths := patch["note_page_widths"]; hasWidths {
			existingWS, _ = s.noteOps.ListWorkspacePrefs(r.Context())
		}
		for k, v := range patch {
			if k == "note_page_widths" {
				if v == nil {
					for ek := range existingWS {
						if strings.HasPrefix(ek, model.PrefKeyNotePageWidthPrefix) {
							syncedDeletes = append(syncedDeletes, ek)
						}
					}
					continue
				}
				rawMap, ok := v.(map[string]any)
				if !ok {
					continue
				}
				desired := make(map[string]string, len(rawMap))
				for rawNoteID, rawWidth := range rawMap {
					nid := strings.TrimSpace(rawNoteID)
					if nid == "" {
						continue
					}
					widthStr, ok := rawWidth.(string)
					widthStr = strings.TrimSpace(widthStr)
					if !ok || widthStr == "" {
						syncedDeletes = append(syncedDeletes, model.PrefKeyNotePageWidthPrefix+nid)
						continue
					}
					desired[model.PrefKeyNotePageWidthPrefix+nid] = widthStr
				}
				for ek := range existingWS {
					if strings.HasPrefix(ek, model.PrefKeyNotePageWidthPrefix) {
						if _, keep := desired[ek]; !keep {
							syncedDeletes = append(syncedDeletes, ek)
						}
					}
				}
				for prefKey, widthStr := range desired {
					encoded, err := json.Marshal(widthStr)
					if err != nil {
						continue
					}
					syncedUpserts = append(syncedUpserts, model.WorkspacePref{
						Key:       prefKey,
						ValueJSON: string(encoded),
					})
				}
				continue
			}

			if !isSyncedUIPrefKey(k) {
				continue
			}
			if v == nil {
				syncedDeletes = append(syncedDeletes, k)
				continue
			}
			encoded, err := json.Marshal(v)
			if err != nil {
				continue
			}
			syncedUpserts = append(syncedUpserts, model.WorkspacePref{
				Key:       k,
				ValueJSON: string(encoded),
			})
		}

		if len(syncedUpserts) > 0 || len(syncedDeletes) > 0 {
			if _, err := s.noteOps.ApplyWorkspacePrefChanges(r.Context(), syncedUpserts, syncedDeletes); err != nil {
				writeErrorJSON(w, http.StatusInternalServerError, "prefs_write_failed", err.Error())
				return
			}
		}
	}

	uiPrefsMu.Lock()
	diskRaw := readDiskUIPrefsRaw(s.cfg.DataDir)
	diskDirty := false
	for k, v := range patch {
		if useSyncedStore && (isSyncedUIPrefKey(k) || k == "note_page_widths") {
			// Remove migrated/deleted synced keys from disk so stale ui_prefs.json never shadows workspace_prefs.
			if _, existed := diskRaw[k]; existed {
				delete(diskRaw, k)
				diskDirty = true
			}
			continue
		}
		if v == nil {
			if _, existed := diskRaw[k]; existed {
				delete(diskRaw, k)
				diskDirty = true
			}
		} else {
			diskRaw[k] = v
			diskDirty = true
		}
	}
	var writeErr error
	if diskDirty {
		writeErr = writeUIPrefsAtomic(s.cfg.DataDir, diskRaw)
	}
	effective := defaultUIPrefsMap()
	for k, v := range diskRaw {
		effective[k] = v
	}
	uiPrefsMu.Unlock()
	if writeErr != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "prefs_write_failed", writeErr.Error())
		return
	}

	overlaySyncedWorkspacePrefs(r.Context(), s.noteOps, effective)
	if s.broker != nil {
		s.broker.Publish(model.ChangeEvent{
			Entity: "ui_prefs",
			ID:     "default",
			Action: "upsert",
		})
	}
	writeJSON(w, http.StatusOK, effective)
}

func (s *Server) handleGetVaults(w http.ResponseWriter, _ *http.Request) {
	current := ""
	if s.cfg != nil {
		current = config.NormalizeDataDirPath(s.cfg.DataDir)
	}
	recent := config.ListRecentVaults()
	if recent == nil {
		recent = []config.RecentVault{}
	}
	if current != "" {
		hasCurrent := false
		for _, rv := range recent {
			if config.NormalizeDataDirPath(rv.Path) == current {
				hasCurrent = true
				break
			}
		}
		if !hasCurrent {
			recent = append([]config.RecentVault{{
				Path: current,
				Name: config.VaultDisplayName(current),
			}}, recent...)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"current":      current,
		"current_name": config.VaultDisplayName(current),
		"recent":       recent,
	})
}

func (s *Server) handleRecordVault(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path   string `json:"path"`
		Active bool   `json:"active"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	norm, err := config.ValidateDataDirCandidate(req.Path)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_vault_path", err.Error())
		return
	}
	if req.Active {
		if _, err := config.SaveBootstrapDataDir(norm); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "vault_save_failed", err.Error())
			return
		}
	} else {
		if err := config.RecordRecentVault(norm); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "vault_record_failed", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":   norm,
		"name":   config.VaultDisplayName(norm),
		"recent": config.ListRecentVaults(),
	})
}

func (s *Server) handleRemoveRecentVault(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := config.RemoveRecentVault(req.Path); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "vault_remove_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"recent": config.ListRecentVaults(),
	})
}

func (s *Server) handleMarkdownParse(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Markdown string `json:"markdown"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	docBytes := tiptap.MarkdownToDocBytes(req.Markdown)
	plain, excerpt, coverHash, blobHashes := tiptap.ExtractProjection(docBytes)
	writeJSON(w, http.StatusOK, map[string]any{
		"content_json":    json.RawMessage(docBytes),
		"plain_text":      plain,
		"excerpt":         excerpt,
		"cover_blob_hash": coverHash,
		"blob_hashes":     blobHashes,
	})
}

func (s *Server) handleMarkdownStringify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ContentJSON json.RawMessage `json:"content_json"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	md := tiptap.DocToMarkdown(req.ContentJSON)
	writeJSON(w, http.StatusOK, map[string]any{
		"markdown": md,
	})
}

func (s *Server) handleDeleteTag(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	tag := strings.TrimSpace(r.PathValue("tag"))
	if tag == "" {
		writeErrorJSON(w, http.StatusBadRequest, "missing_tag", "tag name is required")
		return
	}
	res, err := s.noteOps.DeleteTag(r.Context(), tag)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWhiteboardFromMermaid(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		Title         string  `json:"title"`
		Code          string  `json:"code"`
		FolderID      *string `json:"folder_id,omitempty"`
		WhiteboardRef string  `json:"whiteboard_ref,omitempty"`
		Replace       bool    `json:"replace,omitempty"`
		IsEmbedded    bool    `json:"is_embedded,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Code) == "" {
		writeErrorJSON(w, http.StatusBadRequest, "missing_code", "mermaid code is required")
		return
	}
	if strings.TrimSpace(req.WhiteboardRef) != "" {
		existing, err := s.noteOps.GetWhiteboard(r.Context(), req.WhiteboardRef)
		if err != nil {
			writeNoteOpsError(w, err)
			return
		}
		sceneJSON, thumbSVG, _, err := noteops.MergeMermaidIntoWhiteboardScene(existing.SceneJSON, req.Code, req.Replace)
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "mermaid_parse_error", err.Error())
			return
		}
		updated, err := s.noteOps.UpdateWhiteboard(r.Context(), existing.ID, noteops.UpdateWhiteboardInput{
			SceneJSON:    &sceneJSON,
			ThumbnailSVG: &thumbSVG,
		})
		if err != nil {
			writeNoteOpsError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, updated)
		return
	}
	sceneJSON, thumbSVG, _, err := noteops.MermaidToWhiteboardScene(req.Code)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "mermaid_parse_error", err.Error())
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "Mermaid Canvas"
	}
	created, err := s.noteOps.CreateWhiteboard(r.Context(), noteops.CreateWhiteboardInput{
		Title:        title,
		FolderID:     req.FolderID,
		SceneJSON:    sceneJSON,
		ThumbnailSVG: thumbSVG,
		IsEmbedded:   model.FlexBool(req.IsEmbedded),
	})
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleWhiteboardToMermaid(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	wb, err := s.noteOps.GetWhiteboard(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	code, count := noteops.WhiteboardSceneToMermaid(wb.SceneJSON)
	writeJSON(w, http.StatusOK, map[string]any{
		"whiteboard_id": wb.ID,
		"code":          code,
		"element_count": count,
	})
}

func (s *Server) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	ctx := r.Context()
	includeHidden := r.URL.Query().Get("include_hidden") == "1" || r.URL.Query().Get("include_hidden") == "true"
	ws, err := s.noteOps.GetWorkspace(ctx)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	var deletedNotes, deletedFolders, deletedCollections, deletedBoards int
	for _, n := range ws.Notes {
		if n.DeletedAt == nil {
			continue
		}
		if !includeHidden && n.EffectiveHidden {
			continue
		}
		if _, err := s.noteOps.DeleteNote(ctx, n.ID, true); err == nil {
			deletedNotes++
		}
	}
	seenBoards := make(map[string]struct{})
	for _, wb := range append(ws.DeletedWhiteboards, ws.Whiteboards...) {
		if wb.DeletedAt == nil {
			continue
		}
		if _, dup := seenBoards[wb.ID]; dup {
			continue
		}
		seenBoards[wb.ID] = struct{}{}
		if !includeHidden && wb.HiddenAt != nil {
			continue
		}
		if _, err := s.noteOps.DeleteWhiteboard(ctx, wb.ID, true); err == nil {
			deletedBoards++
		}
	}
	for _, dbItem := range ws.Databases {
		if dbItem.DeletedAt == nil {
			continue
		}
		if !includeHidden && dbItem.HiddenAt != nil {
			continue
		}
		if _, err := s.noteOps.DeleteCollection(ctx, dbItem.ID, true); err == nil {
			deletedCollections++
		}
	}
	for _, f := range ws.Folders {
		if f.DeletedAt == nil {
			continue
		}
		if !includeHidden && f.HiddenAt != nil {
			continue
		}
		if _, err := s.noteOps.DeleteFolder(ctx, f.ID, true); err == nil {
			deletedFolders++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted_notes":       deletedNotes,
		"deleted_folders":     deletedFolders,
		"deleted_collections": deletedCollections,
		"deleted_whiteboards": deletedBoards,
	})
}

func (s *Server) handleGetGraph(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	includeHidden := r.URL.Query().Get("include_hidden") == "1" || r.URL.Query().Get("include_hidden") == "true"
	vis := noteops.VisibilityExcludeHidden
	if includeHidden {
		vis = noteops.VisibilityAll
	}
	focus := strings.TrimSpace(r.URL.Query().Get("focus"))
	hops, _ := strconv.Atoi(r.URL.Query().Get("hops"))
	res, err := s.noteOps.GetGraph(r.Context(), focus, hops, vis)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSidecarMetrics(w http.ResponseWriter, _ *http.Request) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	writeJSON(w, http.StatusOK, map[string]any{
		"pid":            os.Getpid(),
		"heap_alloc_mb":  float64(m.HeapAlloc) / (1024 * 1024),
		"heap_inuse_mb":  float64(m.HeapInuse) / (1024 * 1024),
		"sys_mb":         float64(m.Sys) / (1024 * 1024),
		"num_gc":         m.NumGC,
		"num_goroutines": runtime.NumGoroutine(),
		"go_version":     runtime.Version(),
	})
}

const maxNotePreviewCacheEntries = 512

type notePreviewPayload struct {
	UpdatedAt     int64                 `json:"updated_at"`
	CoverBlobHash string                `json:"cover_blob_hash,omitempty"`
	Blocks        []tiptap.PreviewBlock `json:"blocks"`
}

type notePreviewCacheEntry struct {
	updatedAt int64
	payload   notePreviewPayload
}

type notePreviewCache struct {
	mu      sync.RWMutex
	entries map[string]notePreviewCacheEntry
	order   []string
}

func (c *notePreviewCache) get(key string, updatedAt int64) (notePreviewPayload, bool) {
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || entry.updatedAt != updatedAt {
		return notePreviewPayload{}, false
	}
	return entry.payload, true
}

func (c *notePreviewCache) put(key string, updatedAt int64, payload notePreviewPayload) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]notePreviewCacheEntry, 64)
	}
	if _, exists := c.entries[key]; !exists {
		if len(c.entries) >= maxNotePreviewCacheEntries && len(c.order) > 0 {
			evict := c.order[0]
			c.order = c.order[1:]
			delete(c.entries, evict)
		}
		c.order = append(c.order, key)
	}
	c.entries[key] = notePreviewCacheEntry{
		updatedAt: updatedAt,
		payload:   payload,
	}
}

func (s *Server) handleNotePreviews(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "store unavailable")
		return
	}
	var req struct {
		IDs   []string `json:"ids"`
		Limit int      `json:"limit"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 9
	}
	if limit > 16 {
		limit = 16
	}
	const maxIDs = 120
	seen := make(map[string]struct{}, min(len(req.IDs), maxIDs))
	ids := make([]string, 0, min(len(req.IDs), maxIDs))
	for _, rawID := range req.IDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
		if len(ids) >= maxIDs {
			break
		}
	}

	previews := make(map[string]notePreviewPayload, len(ids))
	if len(ids) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"previews": previews})
		return
	}

	ctx := r.Context()
	limitSuffix := ":" + strconv.Itoa(limit)
	fetchRows := func(targetIDs []string) (map[string]db.PreviewNoteRow, error) {
		if lister, ok := s.store.(db.NotePreviewRowLister); ok {
			return lister.ListNotePreviewRows(ctx, targetIDs)
		}
		out := make(map[string]db.PreviewNoteRow, len(targetIDs))
		for _, id := range targetIDs {
			n, err := s.store.GetNote(ctx, id)
			if err != nil || n == nil || n.DeletedAt != nil {
				continue
			}
			out[id] = db.PreviewNoteRow{
				ID:            n.ID,
				UpdatedAt:     n.UpdatedAt,
				CoverBlobHash: n.CoverBlobHash,
				ContentJSON:   n.ContentJSON,
			}
		}
		return out, nil
	}

	var rows map[string]db.PreviewNoteRow
	if metaLister, ok := s.store.(db.NotePreviewMetaLister); ok {
		metaMap, err := metaLister.ListNotePreviewMeta(ctx, ids)
		if err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "preview_query_failed", err.Error())
			return
		}
		missIDs := make([]string, 0, len(metaMap))
		for _, id := range ids {
			meta, exists := metaMap[id]
			if !exists {
				continue
			}
			if cached, hit := s.previewCache.get(id+limitSuffix, meta.UpdatedAt); hit {
				previews[id] = cached
				continue
			}
			missIDs = append(missIDs, id)
		}
		if len(missIDs) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{"previews": previews})
			return
		}
		rows, err = fetchRows(missIDs)
		if err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "preview_query_failed", err.Error())
			return
		}
		ids = missIDs
	} else {
		var err error
		rows, err = fetchRows(ids)
		if err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "preview_query_failed", err.Error())
			return
		}
	}

	for _, id := range ids {
		row, ok := rows[id]
		if !ok {
			continue
		}
		cacheKey := id + limitSuffix
		if cached, hit := s.previewCache.get(cacheKey, row.UpdatedAt); hit {
			previews[id] = cached
			continue
		}
		blocks, firstImg := tiptap.ExtractPreviewBlocks(row.ContentJSON, limit)
		if blocks == nil {
			blocks = []tiptap.PreviewBlock{}
		}
		cover := strings.TrimSpace(row.CoverBlobHash)
		if cover == "" {
			cover = firstImg
		}
		payload := notePreviewPayload{
			UpdatedAt:     row.UpdatedAt,
			CoverBlobHash: cover,
			Blocks:        blocks,
		}
		s.previewCache.put(cacheKey, row.UpdatedAt, payload)
		previews[id] = payload
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"previews": previews,
	})
}
