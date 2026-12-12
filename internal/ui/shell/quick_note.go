package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/editor"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type qnDestKind uint8

const (
	qnDestHome qnDestKind = iota
	qnDestFolder
	qnDestCollection
)

const (
	qnHeaderH              float32 = 46
	qnFooterH              float32 = 44
	quickNoteDraftFilename         = "quick_note_draft.json"
	quickNoteDraftDebounce         = 400 * time.Millisecond
)

type qnDraftStatus uint8

const (
	qnDraftIdle qnDraftStatus = iota
	qnDraftSaving
	qnDraftSaved
	qnDraftError
)

type quickNoteDraftFile struct {
	Title              string          `json:"title,omitempty"`
	ContentJSON        json.RawMessage `json:"content_json,omitempty"`
	Tags               []string        `json:"tags,omitempty"`
	DestKind           qnDestKind      `json:"dest_kind,omitempty"`
	DestID             string          `json:"dest_id,omitempty"`
	Pinned             bool            `json:"pinned,omitempty"`
	PinToDesktopOnSave bool            `json:"pin_to_desktop_on_save,omitempty"`
	UpdatedAt          int64           `json:"updated_at,omitempty"`
}

type qnDraftSyncState struct {
	mu      sync.Mutex
	writeMu sync.Mutex // serializes disk + workspace_prefs draft writes

	lastLocalJSON string
	lastLocalAt   int64
	lastRemoteRaw string
	lastRemoteAt  int64
	hadRemote     bool
	localDirty    bool
	status        qnDraftStatus
	lastErr       string

	debounceTimer  *time.Timer
	pendingSeq     uint64
	pendingHasData bool
	pendingPath    string
	pendingOps     *noteops.Service
	pendingPayload quickNoteDraftFile
	pendingEmpty   bool
	plainStale     bool
	bodyDirty      bool
	captureDue     bool
	cachedHasRich  bool
	hasCachedMeta  bool
	metaSeq        uint64
}

var (
	qnDraftSyncMu  sync.Mutex
	qnDraftSyncMap = make(map[*App]*qnDraftSyncState)
)

func (a *App) qnDraftSync() *qnDraftSyncState {
	qnDraftSyncMu.Lock()
	defer qnDraftSyncMu.Unlock()
	st, ok := qnDraftSyncMap[a]
	if !ok {
		st = &qnDraftSyncState{}
		qnDraftSyncMap[a] = st
	}
	return st
}

func cleanupQuickNoteDraftSync(a *App) {
	qnDraftSyncMu.Lock()
	qs, ok := qnDraftSyncMap[a]
	delete(qnDraftSyncMap, a)
	qnDraftSyncMu.Unlock()
	if !ok || qs == nil {
		return
	}
	qs.mu.Lock()
	if qs.debounceTimer != nil {
		qs.debounceTimer.Stop()
		qs.debounceTimer = nil
	}
	qs.pendingSeq++
	qs.pendingHasData = false
	qs.pendingOps = nil
	qs.plainStale = false
	qs.bodyDirty = false
	qs.captureDue = false
	qs.hasCachedMeta = false
	qs.metaSeq++
	qs.mu.Unlock()
	// Drain any already-running debounce callback before Close() or workspace teardown
	// closes the SQLite handle.
	qs.writeMu.Lock()
	qs.writeMu.Unlock()
}

func isQuickNoteDraftEmpty(p quickNoteDraftFile) bool {
	if strings.TrimSpace(p.Title) != "" || len(p.Tags) > 0 || p.Pinned || p.PinToDesktopOnSave {
		return false
	}
	if len(bytes.TrimSpace(p.ContentJSON)) > 0 {
		plain, _, _, _ := tiptap.ExtractProjection(p.ContentJSON)
		if strings.TrimSpace(plain) != "" || hasQuickNoteRichContent(p.ContentJSON) {
			return false
		}
	}
	return true
}

func canonicalQuickNoteDraftJSON(p quickNoteDraftFile) string {
	norm := quickNoteDraftFile{
		Title:              p.Title,
		DestKind:           p.DestKind,
		DestID:             p.DestID,
		Pinned:             p.Pinned,
		PinToDesktopOnSave: p.PinToDesktopOnSave,
	}
	if len(p.Tags) > 0 {
		norm.Tags = append([]string(nil), p.Tags...)
	}
	if trimmed := bytes.TrimSpace(p.ContentJSON); len(trimmed) > 0 {
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, trimmed); err == nil {
			norm.ContentJSON = compacted.Bytes()
		} else {
			norm.ContentJSON = append(json.RawMessage(nil), trimmed...)
		}
	}
	raw, err := json.Marshal(norm)
	if err != nil {
		return ""
	}
	return string(raw)
}

func writeQuickNoteDraftFile(path string, payload quickNoteDraftFile) error {
	if path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("encode draft: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write draft temp file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit draft file: %w", err)
	}
	return nil
}

func readLocalQuickNoteDraft(path string) (quickNoteDraftFile, int64, bool) {
	if path == "" {
		return quickNoteDraftFile{}, 0, false
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return quickNoteDraftFile{}, 0, false
	}
	var payload quickNoteDraftFile
	if err := json.Unmarshal(raw, &payload); err != nil {
		return quickNoteDraftFile{}, 0, false
	}
	if isQuickNoteDraftEmpty(payload) {
		return quickNoteDraftFile{}, 0, false
	}
	updatedAt := payload.UpdatedAt
	if updatedAt <= 0 {
		if info, sErr := os.Stat(path); sErr == nil {
			updatedAt = info.ModTime().UnixMilli()
		}
	}
	return payload, updatedAt, true
}

func parseRemoteQuickNoteDraft(pref model.WorkspacePref) (quickNoteDraftFile, int64, bool) {
	trimmed := bytes.TrimSpace([]byte(pref.ValueJSON))
	if len(trimmed) == 0 {
		return quickNoteDraftFile{}, 0, false
	}
	var payload quickNoteDraftFile
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return quickNoteDraftFile{}, 0, false
	}
	if isQuickNoteDraftEmpty(payload) {
		return quickNoteDraftFile{}, 0, false
	}
	updatedAt := pref.UpdatedAt
	if payload.UpdatedAt > updatedAt {
		updatedAt = payload.UpdatedAt
	}
	return payload, updatedAt, true
}

func (a *App) quickNoteDraftPath() string {
	if a.st == nil {
		return ""
	}
	dir := strings.TrimSpace(a.st.DataDir())
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, quickNoteDraftFilename)
}

func (a *App) quickNoteOps() *noteops.Service {
	if a.st == nil {
		return nil
	}
	return a.st.NoteOps()
}

func (a *App) captureQuickNoteDraft(flushEditor bool, overrideContent json.RawMessage) (quickNoteDraftFile, bool) {
	var contentJSON json.RawMessage
	if overrideContent != nil {
		contentJSON = append(json.RawMessage(nil), overrideContent...)
	} else if a.qnEditor != nil {
		if flushEditor {
			a.qnEditor.Flush()
		}
		if raw := a.qnEditor.GetDocumentJSON(); len(raw) > 0 {
			contentJSON = append(json.RawMessage(nil), raw...)
		}
	}
	payload := quickNoteDraftFile{
		Title:              a.qnTitle,
		ContentJSON:        contentJSON,
		Tags:               append([]string(nil), a.qnTags...),
		DestKind:           a.qnDestKind,
		DestID:             a.qnDestID,
		Pinned:             a.qnPinned,
		PinToDesktopOnSave: a.qnPinToDesktopOnSave,
	}
	return payload, isQuickNoteDraftEmpty(payload)
}

func (a *App) applyQuickNoteDraftPayload(payload quickNoteDraftFile, bumpSeq bool) {
	a.qnTitle = payload.Title
	a.qnTags = append([]string(nil), payload.Tags...)
	a.qnDestKind = payload.DestKind
	a.qnDestID = payload.DestID
	a.qnPinned = payload.Pinned
	a.qnPinToDesktopOnSave = payload.PinToDesktopOnSave
	if bumpSeq {
		a.qnDraftSeq++
	}
	if len(bytes.TrimSpace(payload.ContentJSON)) > 0 {
		ed := a.ensureQuickNoteEditor()
		a.qnEditorGate.withUI(func() {
			ed.SetDocument(a.quickNoteDraftID(), payload.ContentJSON)
		})
		plain, _, _, _ := tiptap.ExtractProjection(payload.ContentJSON)
		a.qnPlainText = plain
	} else {
		a.qnPlainText = ""
		if a.qnEditor != nil {
			a.qnEditorGate.withUI(func() {
				a.qnEditor.SetDocument(a.quickNoteDraftID(), tiptap.EmptyDocBytes())
			})
		}
	}
	qs := a.qnDraftSync()
	qs.mu.Lock()
	qs.plainStale = false
	qs.bodyDirty = false
	qs.captureDue = false
	qs.hasCachedMeta = false
	qs.metaSeq++
	qs.mu.Unlock()
}

func (a *App) writeQuickNoteDraftSynced(
	qs *qnDraftSyncState,
	path string,
	ops *noteops.Service,
	payload quickNoteDraftFile,
	empty bool,
	asyncSeq uint64,
) {
	if empty {
		hadFile := false
		if path != "" {
			if _, err := os.Stat(path); err == nil {
				hadFile = true
			}
			_ = os.Remove(path)
		}
		qs.mu.Lock()
		shouldDeleteDB := hadFile || qs.lastLocalJSON != "" || qs.localDirty || qs.hadRemote
		qs.mu.Unlock()

		dbCleared := true
		if shouldDeleteDB && ops != nil {
			if _, err := ops.ApplyWorkspacePrefChanges(context.Background(), nil, []string{model.PrefKeyQuickNoteDraft}); err != nil {
				dbCleared = false
			}
		}
		qs.mu.Lock()
		if asyncSeq == 0 || qs.pendingSeq == asyncSeq {
			qs.lastLocalJSON = ""
			qs.lastLocalAt = 0
			qs.localDirty = false
			qs.status = qnDraftIdle
			qs.lastErr = ""
			if dbCleared {
				qs.hadRemote = false
				qs.lastRemoteRaw = ""
				qs.lastRemoteAt = 0
			}
		}
		qs.mu.Unlock()
		if asyncSeq != 0 && a.st != nil {
			a.invalidateQuickNote()
		}
		return
	}

	canon := canonicalQuickNoteDraftJSON(payload)
	if canon == "" {
		qs.mu.Lock()
		if asyncSeq == 0 || qs.pendingSeq == asyncSeq {
			qs.localDirty = true
			qs.status = qnDraftError
			qs.lastErr = "could not serialize quick note draft"
		}
		qs.mu.Unlock()
		if asyncSeq != 0 && a.st != nil {
			a.invalidateQuickNote()
		}
		return
	}

	qs.mu.Lock()
	prevLocalJSON := qs.lastLocalJSON
	prevLocalAt := qs.lastLocalAt
	prevHadRemote := qs.hadRemote
	prevRemoteRaw := qs.lastRemoteRaw
	if asyncSeq == 0 || qs.pendingSeq == asyncSeq {
		qs.status = qnDraftSaving
	}
	qs.mu.Unlock()

	nowMs := time.Now().UnixMilli()
	if canon == prevLocalJSON && prevLocalAt > 0 {
		nowMs = prevLocalAt
	}

	var (
		diskOK             bool
		diskAlreadyDurable bool
		diskErr            error
	)
	if path != "" {
		needDisk := canon != prevLocalJSON
		if !needDisk {
			if _, err := os.Stat(path); err != nil {
				needDisk = true
			}
		}
		if needDisk {
			filePayload := payload
			filePayload.UpdatedAt = nowMs
			diskErr = writeQuickNoteDraftFile(path, filePayload)
			diskOK = diskErr == nil
		} else {
			diskAlreadyDurable = true
		}
	}

	var (
		pushedRemote         bool
		remoteAlreadyDurable bool
		remoteErr            error
	)
	if ops != nil {
		if !prevHadRemote || prevRemoteRaw != canon {
			if _, err := ops.ApplyWorkspacePrefChanges(context.Background(), []model.WorkspacePref{
				{
					Key:       model.PrefKeyQuickNoteDraft,
					ValueJSON: canon,
					UpdatedAt: nowMs,
				},
			}, nil); err == nil {
				pushedRemote = true
			} else {
				remoteErr = err
			}
		} else {
			remoteAlreadyDurable = true
		}
	}

	durableDisk := diskOK || diskAlreadyDurable
	durableOK := durableDisk || pushedRemote || remoteAlreadyDurable

	qs.mu.Lock()
	if pushedRemote {
		qs.hadRemote = true
		qs.lastRemoteRaw = canon
		qs.lastRemoteAt = nowMs
	}
	if asyncSeq == 0 || qs.pendingSeq == asyncSeq {
		if durableDisk {
			qs.lastLocalJSON = canon
			qs.lastLocalAt = nowMs
		}
		if durableOK {
			qs.localDirty = false
			qs.status = qnDraftSaved
			qs.lastErr = ""
		} else {
			qs.localDirty = true
			qs.status = qnDraftError
			switch {
			case diskErr != nil:
				qs.lastErr = diskErr.Error()
			case remoteErr != nil:
				qs.lastErr = remoteErr.Error()
			default:
				qs.lastErr = "no storage destination available"
			}
		}
	}
	qs.mu.Unlock()
	if asyncSeq != 0 && a.st != nil {
		a.invalidateQuickNote()
	}
}

func (a *App) markQuickNoteBodyDirty() {
	if a.isClosed() {
		return
	}
	path := a.quickNoteDraftPath()
	ops := a.quickNoteOps()
	basePayload := quickNoteDraftFile{
		Title:              a.qnTitle,
		Tags:               append([]string(nil), a.qnTags...),
		DestKind:           a.qnDestKind,
		DestID:             a.qnDestID,
		Pinned:             a.qnPinned,
		PinToDesktopOnSave: a.qnPinToDesktopOnSave,
	}
	qs := a.qnDraftSync()
	qs.mu.Lock()
	qs.plainStale = true
	qs.metaSeq++
	if path == "" && ops == nil {
		qs.mu.Unlock()
		return
	}
	qs.bodyDirty = true
	qs.captureDue = false
	qs.localDirty = true
	qs.status = qnDraftSaving
	qs.lastErr = ""
	qs.pendingSeq++
	seq := qs.pendingSeq
	qs.pendingHasData = false
	qs.pendingPath = path
	qs.pendingOps = ops
	qs.pendingPayload = basePayload
	if qs.debounceTimer != nil {
		qs.debounceTimer.Stop()
	}
	qs.debounceTimer = time.AfterFunc(quickNoteDraftDebounce, func() {
		a.onQuickNoteDraftTimer(qs, seq)
	})
	qs.mu.Unlock()
}

func (a *App) onQuickNoteDraftTimer(qs *qnDraftSyncState, seq uint64) {
	if a.isClosed() {
		return
	}
	qs.mu.Lock()
	if qs.pendingSeq != seq {
		qs.mu.Unlock()
		return
	}
	needCapture := qs.bodyDirty
	basePayload := qs.pendingPayload
	qs.mu.Unlock()

	if needCapture {
		var raw json.RawMessage
		ok := a.qnEditorGate.trySnapshot(func() {
			if a.qnEditor != nil {
				raw = a.qnEditor.GetDocumentJSON()
			}
		})
		if !ok {
			qs.mu.Lock()
			if qs.pendingSeq == seq && qs.bodyDirty {
				qs.captureDue = true
			}
			qs.mu.Unlock()
			if a.st != nil {
				a.invalidateQuickNote()
			}
			return
		}
		if len(raw) > 0 {
			basePayload.ContentJSON = append(json.RawMessage(nil), raw...)
		} else {
			basePayload.ContentJSON = nil
		}
		empty := isQuickNoteDraftEmpty(basePayload)
		qs.mu.Lock()
		if qs.pendingSeq != seq {
			qs.mu.Unlock()
			return
		}
		qs.pendingPayload.ContentJSON = basePayload.ContentJSON
		qs.pendingEmpty = empty
		qs.pendingHasData = true
		qs.bodyDirty = false
		qs.captureDue = false
		qs.mu.Unlock()
	}
	a.flushPendingQuickNoteDraft(qs)
}

func (a *App) drainDueQuickNoteDraftSync() {
	if a.isClosed() {
		return
	}
	qs := a.qnDraftSync()
	qs.mu.Lock()
	if !qs.captureDue {
		qs.mu.Unlock()
		return
	}
	seq := qs.pendingSeq
	basePayload := qs.pendingPayload
	qs.captureDue = false
	qs.mu.Unlock()

	var raw json.RawMessage
	a.qnEditorGate.withUI(func() {
		if a.qnEditor != nil {
			raw = a.qnEditor.GetDocumentJSON()
		}
	})
	if len(raw) > 0 {
		basePayload.ContentJSON = append(json.RawMessage(nil), raw...)
	} else {
		basePayload.ContentJSON = nil
	}
	empty := isQuickNoteDraftEmpty(basePayload)
	qs.mu.Lock()
	if qs.pendingSeq == seq {
		qs.pendingPayload.ContentJSON = basePayload.ContentJSON
		qs.pendingEmpty = empty
		qs.pendingHasData = true
		qs.bodyDirty = false
	}
	qs.mu.Unlock()
	go a.flushPendingQuickNoteDraft(qs)
}

// refreshQuickNoteBodyMeta refreshes a.qnPlainText and rich-content presence at most once per
// rendered frame when OnDirty marked the Quick Note editor body stale.
func (a *App) refreshQuickNoteBodyMeta() {
	qs := a.qnDraftSync()
	qs.mu.Lock()
	if !qs.plainStale {
		qs.mu.Unlock()
		return
	}
	seq := qs.metaSeq
	qs.mu.Unlock()

	var raw json.RawMessage
	if a.qnEditor != nil {
		a.qnEditorGate.withUI(func() {
			raw = a.qnEditor.GetDocumentJSON()
		})
	}
	plain := ""
	hasRich := false
	if len(bytes.TrimSpace(raw)) > 0 {
		plain, _, _, _ = tiptap.ExtractProjection(raw)
		hasRich = hasQuickNoteRichContent(raw)
	}
	a.qnPlainText = plain
	qs.mu.Lock()
	if qs.metaSeq == seq {
		qs.plainStale = false
		qs.cachedHasRich = hasRich
		qs.hasCachedMeta = true
	}
	qs.mu.Unlock()
}

func (a *App) scheduleQuickNoteDraftSync(overrideContent json.RawMessage) {
	if a.isClosed() {
		return
	}
	path := a.quickNoteDraftPath()
	ops := a.quickNoteOps()
	if path == "" && ops == nil {
		return
	}
	var (
		payload quickNoteDraftFile
		empty   bool
	)
	a.qnEditorGate.withUI(func() {
		payload, empty = a.captureQuickNoteDraft(false, overrideContent)
	})
	qs := a.qnDraftSync()
	qs.mu.Lock()
	qs.localDirty = true
	qs.bodyDirty = false
	qs.captureDue = false
	if empty {
		qs.status = qnDraftIdle
		qs.lastErr = ""
	} else {
		qs.status = qnDraftSaving
		qs.lastErr = ""
	}
	qs.pendingSeq++
	seq := qs.pendingSeq
	qs.pendingHasData = true
	qs.pendingPath = path
	qs.pendingOps = ops
	qs.pendingPayload = payload
	qs.pendingEmpty = empty
	if qs.debounceTimer != nil {
		qs.debounceTimer.Stop()
	}
	qs.debounceTimer = time.AfterFunc(quickNoteDraftDebounce, func() {
		a.onQuickNoteDraftTimer(qs, seq)
	})
	qs.mu.Unlock()
}

func (a *App) flushPendingQuickNoteDraft(qs *qnDraftSyncState) {
	qs.writeMu.Lock()
	defer qs.writeMu.Unlock()

	qs.mu.Lock()
	if !qs.pendingHasData {
		qs.mu.Unlock()
		return
	}
	seq := qs.pendingSeq
	path := qs.pendingPath
	ops := qs.pendingOps
	payload := qs.pendingPayload
	empty := qs.pendingEmpty
	qs.pendingHasData = false
	qs.mu.Unlock()

	a.writeQuickNoteDraftSynced(qs, path, ops, payload, empty, seq)
}

// FlushQuickNoteDraft persists any unsaved Quick Note scratchpad draft to disk and workspace_prefs.
func (a *App) FlushQuickNoteDraft() {
	a.persistQuickNoteDraft()
}

func (a *App) persistQuickNoteDraft() {
	path := a.quickNoteDraftPath()
	ops := a.quickNoteOps()
	if path == "" && ops == nil {
		return
	}
	var (
		payload quickNoteDraftFile
		empty   bool
	)
	a.qnEditorGate.withUI(func() {
		payload, empty = a.captureQuickNoteDraft(true, nil)
	})
	qs := a.qnDraftSync()
	qs.writeMu.Lock()
	defer qs.writeMu.Unlock()

	qs.mu.Lock()
	if qs.debounceTimer != nil {
		qs.debounceTimer.Stop()
	}
	qs.pendingSeq++
	qs.pendingHasData = false
	qs.bodyDirty = false
	qs.captureDue = false
	qs.mu.Unlock()

	a.writeQuickNoteDraftSynced(qs, path, ops, payload, empty, 0)
}

func (a *App) clearQuickNoteDraft() {
	path := a.quickNoteDraftPath()
	ops := a.quickNoteOps()
	if path == "" && ops == nil {
		return
	}
	qs := a.qnDraftSync()
	qs.writeMu.Lock()
	defer qs.writeMu.Unlock()

	qs.mu.Lock()
	if qs.debounceTimer != nil {
		qs.debounceTimer.Stop()
	}
	qs.pendingSeq++
	qs.pendingHasData = false
	qs.plainStale = false
	qs.bodyDirty = false
	qs.captureDue = false
	qs.hasCachedMeta = false
	qs.metaSeq++
	qs.mu.Unlock()

	if path != "" {
		_ = os.Remove(path)
	}
	dbCleared := true
	if ops != nil {
		if _, err := ops.ApplyWorkspacePrefChanges(context.Background(), nil, []string{model.PrefKeyQuickNoteDraft}); err != nil {
			dbCleared = false
		}
	}
	qs.mu.Lock()
	qs.lastLocalJSON = ""
	qs.lastLocalAt = 0
	qs.localDirty = false
	qs.status = qnDraftIdle
	qs.lastErr = ""
	if dbCleared {
		qs.hadRemote = false
		qs.lastRemoteRaw = ""
		qs.lastRemoteAt = 0
	}
	qs.mu.Unlock()
}

func (a *App) loadQuickNoteDraft() {
	path := a.quickNoteDraftPath()
	ops := a.quickNoteOps()
	if path == "" && ops == nil {
		return
	}
	localPayload, localAt, hasLocal := readLocalQuickNoteDraft(path)

	var (
		remotePref   model.WorkspacePref
		hasRemoteRow bool
	)
	if a.st != nil {
		snap := a.st.Snapshot()
		if snap.Version > 0 {
			remotePref, hasRemoteRow = snap.WorkspacePrefs[model.PrefKeyQuickNoteDraft]
		} else if ops != nil {
			if prefsMap, err := ops.ListWorkspacePrefs(context.Background()); err == nil {
				remotePref, hasRemoteRow = prefsMap[model.PrefKeyQuickNoteDraft]
			}
		}
	}
	remotePayload, remoteAt, hasRemote := quickNoteDraftFile{}, int64(0), false
	if hasRemoteRow {
		remotePayload, remoteAt, hasRemote = parseRemoteQuickNoteDraft(remotePref)
	}

	qs := a.qnDraftSync()
	switch {
	case !hasLocal && !hasRemote:
		qs.mu.Lock()
		qs.lastLocalJSON = ""
		qs.lastLocalAt = 0
		qs.hadRemote = hasRemoteRow
		qs.lastRemoteRaw = remotePref.ValueJSON
		qs.lastRemoteAt = remotePref.UpdatedAt
		qs.localDirty = false
		qs.status = qnDraftIdle
		qs.lastErr = ""
		qs.mu.Unlock()

	case !hasLocal && hasRemote:
		canon := canonicalQuickNoteDraftJSON(remotePayload)
		a.applyQuickNoteDraftPayload(remotePayload, false)
		diskSeeded := path == ""
		if path != "" {
			filePayload := remotePayload
			filePayload.UpdatedAt = remoteAt
			diskSeeded = writeQuickNoteDraftFile(path, filePayload) == nil
		}
		qs.mu.Lock()
		if diskSeeded {
			qs.lastLocalJSON = canon
			qs.lastLocalAt = remoteAt
		}
		qs.hadRemote = true
		qs.lastRemoteRaw = remotePref.ValueJSON
		qs.lastRemoteAt = remotePref.UpdatedAt
		qs.localDirty = false
		qs.status = qnDraftSaved
		qs.lastErr = ""
		qs.mu.Unlock()

	case hasLocal && !hasRemote:
		canon := canonicalQuickNoteDraftJSON(localPayload)
		a.applyQuickNoteDraftPayload(localPayload, false)
		seeded := false
		seedAt := localAt
		if seedAt <= 0 {
			seedAt = time.Now().UnixMilli()
		}
		// One-time upgrade seed for pre-existing local quick_note_draft.json when DB has none.
		if !hasRemoteRow && ops != nil && canon != "" {
			if _, err := ops.ApplyWorkspacePrefChanges(context.Background(), []model.WorkspacePref{
				{
					Key:       model.PrefKeyQuickNoteDraft,
					ValueJSON: canon,
					UpdatedAt: seedAt,
				},
			}, nil); err == nil {
				seeded = true
			}
		}
		qs.mu.Lock()
		qs.lastLocalJSON = canon
		qs.lastLocalAt = seedAt
		if seeded {
			qs.hadRemote = true
			qs.lastRemoteRaw = canon
			qs.lastRemoteAt = seedAt
		} else {
			qs.hadRemote = hasRemoteRow
			qs.lastRemoteRaw = remotePref.ValueJSON
			qs.lastRemoteAt = remotePref.UpdatedAt
		}
		qs.localDirty = false
		qs.status = qnDraftSaved
		qs.lastErr = ""
		qs.mu.Unlock()

	default: // both present
		localCanon := canonicalQuickNoteDraftJSON(localPayload)
		remoteCanon := canonicalQuickNoteDraftJSON(remotePayload)
		switch {
		case localCanon == remoteCanon:
			a.applyQuickNoteDraftPayload(localPayload, false)
			bestAt := localAt
			if remoteAt > bestAt {
				bestAt = remoteAt
			}
			qs.mu.Lock()
			qs.lastLocalJSON = localCanon
			qs.lastLocalAt = bestAt
			qs.hadRemote = true
			qs.lastRemoteRaw = remotePref.ValueJSON
			qs.lastRemoteAt = remotePref.UpdatedAt
			qs.localDirty = false
			qs.status = qnDraftSaved
			qs.lastErr = ""
			qs.mu.Unlock()

		case remoteAt > localAt || localAt <= 0:
			a.applyQuickNoteDraftPayload(remotePayload, false)
			diskSynced := path == ""
			if path != "" {
				filePayload := remotePayload
				filePayload.UpdatedAt = remoteAt
				diskSynced = writeQuickNoteDraftFile(path, filePayload) == nil
			}
			qs.mu.Lock()
			if diskSynced {
				qs.lastLocalJSON = remoteCanon
				qs.lastLocalAt = remoteAt
			}
			qs.hadRemote = true
			qs.lastRemoteRaw = remotePref.ValueJSON
			qs.lastRemoteAt = remotePref.UpdatedAt
			qs.localDirty = false
			qs.status = qnDraftSaved
			qs.lastErr = ""
			qs.mu.Unlock()

		default: // local is newer (localAt >= remoteAt && localAt > 0)
			a.applyQuickNoteDraftPayload(localPayload, false)
			pushed := false
			if localAt > remoteAt && ops != nil && localCanon != "" {
				if _, err := ops.ApplyWorkspacePrefChanges(context.Background(), []model.WorkspacePref{
					{
						Key:       model.PrefKeyQuickNoteDraft,
						ValueJSON: localCanon,
						UpdatedAt: localAt,
					},
				}, nil); err == nil {
					pushed = true
				}
			}
			qs.mu.Lock()
			qs.lastLocalJSON = localCanon
			qs.lastLocalAt = localAt
			qs.hadRemote = true
			if pushed {
				qs.lastRemoteRaw = localCanon
				qs.lastRemoteAt = localAt
			} else {
				qs.lastRemoteRaw = remotePref.ValueJSON
				qs.lastRemoteAt = remotePref.UpdatedAt
			}
			qs.localDirty = false
			qs.status = qnDraftSaved
			qs.lastErr = ""
			qs.mu.Unlock()
		}
	}
}

// reconcileRemoteQuickNoteDraft applies remote workspace_prefs["quick_note_draft"] updates
// or clears onto the UI thread when the Quick Note window is not holding newer unsaved local typing.
func (a *App) reconcileRemoteQuickNoteDraft(snap state.WorkspaceSnapshot) {
	if snap.Version == 0 {
		return
	}
	remotePref, hasRemoteRow := snap.WorkspacePrefs[model.PrefKeyQuickNoteDraft]
	qs := a.qnDraftSync()
	qs.mu.Lock()
	if hasRemoteRow == qs.hadRemote && (!hasRemoteRow || (remotePref.ValueJSON == qs.lastRemoteRaw && remotePref.UpdatedAt == qs.lastRemoteAt)) {
		qs.mu.Unlock()
		return
	}
	if qs.localDirty || qs.pendingHasData {
		qs.mu.Unlock()
		return
	}
	prevLocalJSON := qs.lastLocalJSON
	prevLocalAt := qs.lastLocalAt
	prevHadRemote := qs.hadRemote
	qs.mu.Unlock()

	// Guard against direct in-memory edits (e.g. unsaved state modified outside debounce hooks).
	curPayload, curEmpty := a.captureQuickNoteDraft(false, nil)
	if !curEmpty && canonicalQuickNoteDraftJSON(curPayload) != prevLocalJSON {
		return
	}

	path := a.quickNoteDraftPath()
	if hasRemoteRow {
		remotePayload, remoteAt, ok := parseRemoteQuickNoteDraft(remotePref)
		if !ok {
			qs.mu.Lock()
			qs.hadRemote = true
			qs.lastRemoteRaw = remotePref.ValueJSON
			qs.lastRemoteAt = remotePref.UpdatedAt
			qs.mu.Unlock()
			return
		}
		remoteCanon := canonicalQuickNoteDraftJSON(remotePayload)
		if remoteCanon == prevLocalJSON {
			qs.mu.Lock()
			qs.hadRemote = true
			qs.lastRemoteRaw = remotePref.ValueJSON
			qs.lastRemoteAt = remotePref.UpdatedAt
			qs.mu.Unlock()
			return
		}
		if prevLocalJSON == "" || remoteAt > prevLocalAt {
			a.applyQuickNoteDraftPayload(remotePayload, true)
			diskSynced := path == ""
			if path != "" {
				filePayload := remotePayload
				filePayload.UpdatedAt = remoteAt
				diskSynced = writeQuickNoteDraftFile(path, filePayload) == nil
			}
			qs.mu.Lock()
			if diskSynced {
				qs.lastLocalJSON = remoteCanon
				qs.lastLocalAt = remoteAt
			}
			qs.hadRemote = true
			qs.lastRemoteRaw = remotePref.ValueJSON
			qs.lastRemoteAt = remotePref.UpdatedAt
			qs.localDirty = false
			qs.status = qnDraftSaved
			qs.lastErr = ""
			qs.mu.Unlock()
			return
		}
		qs.mu.Lock()
		qs.hadRemote = true
		qs.lastRemoteRaw = remotePref.ValueJSON
		qs.lastRemoteAt = remotePref.UpdatedAt
		qs.mu.Unlock()
		return
	}

	if prevHadRemote {
		a.qnTitle = ""
		a.qnPlainText = ""
		a.qnTags = nil
		a.qnTagDraft = ""
		a.qnPinned = false
		a.qnPinToDesktopOnSave = false
		a.qnDraftSeq++
		if a.qnEditor != nil {
			a.qnEditorGate.withUI(func() {
				a.qnEditor.SetDocument(a.quickNoteDraftID(), tiptap.EmptyDocBytes())
			})
		}
		if path != "" {
			_ = os.Remove(path)
		}
		qs.mu.Lock()
		qs.lastLocalJSON = ""
		qs.lastLocalAt = 0
		qs.hadRemote = false
		qs.lastRemoteRaw = ""
		qs.lastRemoteAt = 0
		qs.localDirty = false
		qs.status = qnDraftIdle
		qs.lastErr = ""
		qs.mu.Unlock()
	}
}

func (a *App) quickNoteDraftID() string {
	return fmt.Sprintf("quick-note-%d", a.qnDraftSeq)
}

func (a *App) quickNoteToaster() *design.Toaster {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.qnToaster == nil {
		a.qnToaster = design.NewToaster()
	}
	return a.qnToaster
}

func (a *App) invalidateQuickNote() {
	if a != nil && a.st != nil {
		a.st.InvalidateScoped(state.InvalidateQuickNote, "")
	}
}

func (a *App) qnToastInfo(msg string) {
	a.quickNoteToaster().Show(design.NewToast(design.ToastInfo, msg))
	a.invalidateQuickNote()
}

func (a *App) qnToastSuccess(title string, detail ...string) {
	t := design.NewToast(design.ToastSuccess, title)
	if len(detail) > 0 && strings.TrimSpace(detail[0]) != "" {
		t.Description(detail[0])
	}
	a.quickNoteToaster().Show(t)
	a.invalidateQuickNote()
}

func (a *App) qnToastError(title, detail string) {
	t := design.NewToast(design.ToastError, title)
	if strings.TrimSpace(detail) != "" {
		t.Description(detail)
	}
	a.quickNoteToaster().Show(t)
	a.invalidateQuickNote()
}

func (a *App) ensureQuickNoteEditor() contracts.BlockEditorHandle {
	if a.qnEditor == nil {
		qnDeps := a.buildEditorDeps()
		qnDeps.RenderHTMLBlock = nil
		qnDeps.RenderHTMLBlockState = nil
		qnDeps.OnPreviewPDF = nil
		qnDeps.IsPDFPreviewActive = nil
		qnDeps.RenderPDFView = nil
		qnDeps.OnClosePDFView = nil
		qnDeps.OnToggleAudio = nil
		qnDeps.OnSeekAudio = nil
		qnDeps.GetAudioState = nil
		qnDeps.Invalidate = a.invalidateQuickNote
		qnDeps.OnCreateComment = nil
		qnDeps.OnReplyComment = nil
		qnDeps.OnEditCommentMessage = nil
		qnDeps.OnResolveComment = nil
		qnDeps.OnDeleteComment = nil
		qnDeps.OnActiveCommentChange = nil
		qnDeps.OnEditTags = func() {
			a.qnTagEditing = true
			a.qnTagFocus = true
			a.invalidateQuickNote()
		}
		qnDeps.OnOpenWhiteboardModal = func(_ string) {
			a.qnToastInfo("Save this note to open the canvas in the main window")
		}
		qnDeps.OnOpenCollection = func(_ string) {
			a.qnToastInfo("Save this note to open the collection in the main window")
		}
		qnDeps.OnBlockDeleted = func(label string, undo func()) {
			if strings.TrimSpace(label) == "" {
				label = "block"
			}
			t := design.NewToast(design.ToastInfo, "Deleted "+label)
			if undo != nil {
				t.Action("Undo", undo)
			}
			a.quickNoteToaster().Show(t)
			a.invalidateQuickNote()
		}
		a.qnEditor = editor.New(qnDeps)
		wireEditorDirectActions(
			a.qnEditor,
			a.pickImageFileForEditor,
			a.openAttachmentForEditor,
			a.isBlobUnavailableForEditor,
			func(kind, title, detail string) {
				switch kind {
				case "error":
					a.qnToastError(title, detail)
				case "success":
					a.qnToastSuccess(title, detail)
				default:
					a.qnToastInfo(title)
				}
			},
		)
		wireEditorAttachmentPicker(a.qnEditor, a.pickAttachmentFileForEditor)
		a.qnEditor.SetDocument(a.quickNoteDraftID(), tiptap.EmptyDocBytes())
		a.qnFocusBody = true
	}
	return a.qnEditor
}

type qnDestInfo struct {
	kind    qnDestKind
	id      string
	label   string
	icon    string
	tooltip string
}

func (a *App) resolveQuickNoteDestination(snap state.WorkspaceSnapshot) qnDestInfo {
	switch a.qnDestKind {
	case qnDestFolder:
		if id := strings.TrimSpace(a.qnDestID); id != "" {
			for _, f := range snap.Folders {
				if f.ID == id && f.DeletedAt == nil {
					tip := f.Name
					if strings.TrimSpace(f.Path) != "" {
						tip = f.Path
					}
					return qnDestInfo{
						kind:    qnDestFolder,
						id:      f.ID,
						label:   truncateRunes(f.Name, 22),
						icon:    "folder",
						tooltip: "Save to folder: " + tip,
					}
				}
			}
		}
	case qnDestCollection:
		if id := strings.TrimSpace(a.qnDestID); id != "" {
			for _, db := range snap.Databases {
				if db.ID == id && isVisibleCollection(db) {
					name := strings.TrimSpace(db.Name)
					if name == "" {
						name = "Collection"
					}
					return qnDestInfo{
						kind:    qnDestCollection,
						id:      db.ID,
						label:   truncateRunes(name, 22),
						icon:    "layers",
						tooltip: "Save to collection: " + name,
					}
				}
			}
		}
	}
	return qnDestInfo{
		kind:    qnDestHome,
		id:      "",
		label:   "Workspace",
		icon:    "home",
		tooltip: "Save to Workspace root",
	}
}

type qnFolderOption struct {
	id    string
	label string
	depth int
}

func collectQuickNoteFolderOptions(snap state.WorkspaceSnapshot) []qnFolderOption {
	return collectQuickNoteFolderOptionsFromTree(buildWorkspaceTree(snap.Folders, nil, nil))
}

func collectQuickNoteFolderOptionsFromTree(tree workspaceTree) []qnFolderOption {
	var out []qnFolderOption
	var walk func(nodes []*folderTreeNode, depth int, prefix string)
	walk = func(nodes []*folderTreeNode, depth int, prefix string) {
		for _, n := range nodes {
			if n == nil {
				continue
			}
			label := n.Info.Name
			if prefix != "" {
				label = prefix + " / " + n.Info.Name
			}
			out = append(out, qnFolderOption{
				id:    n.Info.ID,
				label: truncateRunes(label, 30),
				depth: depth,
			})
			walk(n.Children, depth+1, label)
		}
	}
	walk(tree.RootFolders, 0, "")
	return out
}

func collectQuickNoteCollections(snap state.WorkspaceSnapshot) []model.Database {
	var out []model.Database
	for _, db := range snap.Databases {
		if !isVisibleCollection(db) {
			continue
		}
		out = append(out, db)
	}
	return out
}

// QuickNoteView renders the frameless Apple Liquid Glass floating
// Quick Note capture scratchpad with a borderless 22pt title, native rich BlockEditor body,
// destination picker (Home / Folder / Collection), inline tag chips, and frosted footer.
func (a *App) QuickNoteView(c *ui.Context) {
	a.qnEditorGate.enterUI()
	defer a.qnEditorGate.leaveUI()

	a.st.ApplyTheme(c)
	design.ApplyThemeScrollbar(c)
	theme.SetNativeHeaderSupported(c.Vibrancy() && design.UseLiquidGlass(c))

	prefs := a.st.Prefs()
	snap := a.st.Snapshot()
	a.reconcileRemoteQuickNoteDraft(snap)
	dark := theme.Dark()
	ed := a.ensureQuickNoteEditor()
	a.drainDueQuickNoteDraftSync()

	submittedThisFrame := false
	escapedThisFrame := false
	triggerSave := func(closeAfter bool) {
		if submittedThisFrame || a.qnDestMenuOpen {
			return
		}
		submittedThisFrame = true
		a.saveQuickNote(closeAfter)
	}
	triggerEscape := func() {
		if escapedThisFrame {
			return
		}
		escapedThisFrame = true
		a.handleQuickNoteEscape()
	}

	// Root surface background with native Liquid Glass vibrancy.
	if c.Vibrancy() && design.UseLiquidGlass(c) {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(design.ColorSurfaceCompanionBackdrop())
	}

	root := ui.Column(c).Key("qn-root").Fill()
	applySecondaryWindowBackdrop(c, root, dark)

	dest := a.resolveQuickNoteDestination(snap)

	root.Children(func() {
		// 1. Minimal Draggable Header (unified 46pt baseline, hairline-free calm chrome)
		a.renderQuickNoteHeader(c, dest)

		// 2. Frameless Writing Surface (22pt Bold Title + Compact Rich BlockEditor in unified scroll)
		a.renderQuickNoteEditorCanvas(c, snap, prefs, ed, triggerSave, triggerEscape)

		// 3. Calm Inline Tag Bar (compact #tag pills + borderless inline + Tag trigger/input)
		a.renderQuickNoteTagsBar(c, triggerSave, triggerEscape)

		// 4. Understated Frosted Footer (44pt, 0.5pt top rim)
		a.renderQuickNoteFooter(c, dark, triggerSave)
	})

	// 5. Floating Destination Selector Popover & Inline Tag Suggestions (pure-value Rect anchored)
	if a.qnDestMenuOpen {
		a.renderQuickNoteDestPopover(c, snap, dest)
	}
	if a.qnTagEditing {
		a.renderQuickNoteTagSuggestPopover(c, snap)
	}

	// 6. Root fallback keyboard shortcuts (only fires when no focused child consumed the key)
	saveEnter := c.Shortcut(ui.Cmd, ui.KeyEnter)
	saveCmdS := c.Shortcut(ui.Cmd, ui.KeyS)
	if !submittedThisFrame && (saveEnter || saveCmdS) {
		triggerSave(true)
	}
	if !a.qnDestMenuOpen && ed != nil {
		if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyF) {
			ed.OpenFindReplace(true)
		}
		if c.Shortcut(ui.Cmd, ui.KeyF) {
			ed.OpenFindReplace(false)
		}
	}
	if c.Shortcut(ui.Cmd, ui.KeyW) {
		a.closeQuickNoteWindow()
	}
	if !escapedThisFrame && c.Shortcut(0, ui.KeyEscape) {
		triggerEscape()
	}

	a.quickNoteToaster().Render(c)
}

func (a *App) renderQuickNoteHeader(c *ui.Context, dest qnDestInfo) {
	a.mu.Lock()
	hasDesktopPin := a.onPinNoteToDesktop != nil
	a.mu.Unlock()

	hdrH, padLeft, padRight := companionTitleBarMetrics(c, qnHeaderH, 16, 12)
	header := ui.Row(c).Key("qn-header").
		FillWidth().
		Height(hdrH).
		Padding(0, padRight, 0, padLeft).
		Gap(8).
		AlignItems(ui.Center).
		Shrink(0)

	header.Children(func() {
		// Left: Destination Selector Pill (Home / Folder / Collection)
		pillR := design.RadiusPill
		pillBg := design.ColorSurfaceGlassPill()
		pillBorder := design.ColorCardBorder()

		destBtn := ui.ButtonBase(c.Key("qn-dest-btn")).
			Label("Destination: "+dest.label).
			Tooltip(dest.tooltip).
			Height(26).
			MaxWidth(220).
			Padding(0, 8, 0, 9).
			Radius(pillR).
			Row().
			Gap(5).
			AlignItems(ui.Center).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Shrink(0).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				a.qnDestMenuOpen = !a.qnDestMenuOpen
				if a.qnDestMenuOpen {
					a.qnTagEditing = false
					a.qnDestQuery = ""
					a.qnDestSelectedIdx = 0
					a.qnDestScrollToSel = false
					a.qnDestFocus = true
				} else {
					a.qnDestQuery = ""
				}
			})

		destHovered := destBtn.Hovered()
		if a.qnDestMenuOpen {
			destBtn.Background(design.ColorCard()).Border(0.5, design.ColorRing())
		} else if destHovered {
			destBtn.Background(design.ColorCard()).Border(0.5, design.ColorCardBorder())
		} else {
			destBtn.Background(pillBg).Border(0.5, pillBorder)
		}
		design.ApplyShadows(destBtn, design.ShadowGlassPill())

		iconCol := design.ColorMutedForeground()
		if dest.kind != qnDestHome {
			iconCol = design.ColorBrandAccent()
		}
		destBtn.Children(func() {
			design.Icon(c, dest.icon, 12.5, iconCol)
			ui.Text(c, dest.label).
				SingleLine().
				Shrink(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(12).
				FontWeight(500).
				TextColor(design.ColorForeground())
			design.Icon(c, "chevron-down", 11, design.ColorMutedForeground())
		})
		a.qnDestMenuRect = destBtn.Bounds()

		// Middle: Frameless draggable window handle
		ui.Box(c).Key("qn-header-drag").Grow(1).FillHeight().DragWindow()

		// Right: Compact Pin to Desktop affordance (native macOS traffic lights handle window close)
		iconR := design.RadiusPill

		ui.Row(c).Key("qn-header-actions").Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
			favLabel := "Add to Favorites"
			if a.qnPinned {
				favLabel = "Remove from Favorites"
			}
			favBtn := ui.ButtonBase(c.Key("qn-fav-btn")).
				Label(favLabel).
				Tooltip(favLabel).
				Size(26, 26).
				Radius(iconR).
				Center().
				FocusRing(false).
				Cursor(ui.CursorPointer).
				Shrink(0).
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() {
					a.qnPinned = !a.qnPinned
					a.scheduleQuickNoteDraftSync(nil)
					a.invalidateQuickNote()
				})
			favIconCol := design.ColorMutedForeground()
			if a.qnPinned {
				favIconCol = favoriteStarColor()
			} else if favBtn.Hovered() {
				favIconCol = design.ColorForeground()
			}
			if favBtn.Hovered() {
				favBtn.Background(design.ColorWashHover())
			}
			favBtn.Children(func() {
				starIcon := "star"
				if a.qnPinned {
					starIcon = "star-filled"
				}
				design.Icon(c, starIcon, 14, favIconCol)
			})

			if hasDesktopPin {
				hasContent := a.hasQuickNoteSaveableContent(false)
				pinTooltip := "Pin to desktop when saved"
				if hasContent {
					pinTooltip = "Save & pin to desktop now"
				} else if a.qnPinToDesktopOnSave {
					pinTooltip = "Will pin to desktop on save (click to cancel)"
				}
				pinBtn := ui.ButtonBase(c.Key("qn-pin-btn")).
					Label("Pin to desktop").
					Tooltip(pinTooltip).
					Size(26, 26).
					Radius(iconR).
					Center().
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() { a.handleQuickNotePinClick() })

				pinHovered := pinBtn.Hovered()
				pinIconCol := design.ColorMutedForeground()
				if a.qnPinToDesktopOnSave {
					pinBtn.Background(design.ColorBrandAccentSoft())
					pinIconCol = design.ColorBrandAccent()
				} else if pinHovered {
					pinBtn.Background(design.ColorWashHover())
					pinIconCol = design.ColorForeground()
				}
				pinBtn.Children(func() {
					design.Icon(c, "pin", 13.5, pinIconCol)
				})
			}
		})
	})
}

func (a *App) renderQuickNoteEditorCanvas(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	ed contracts.BlockEditorHandle,
	triggerSave func(closeAfter bool),
	triggerEscape func(),
) {
	// Wire Backspace at offset 0 of block 0 smoothly up to the borderless Title input.
	if setter, ok := ed.(backspaceToTitleSetter); ok {
		setter.SetOnBackspaceToTitle(func() {
			a.qnFocusTitle = true
			a.invalidateQuickNote()
		})
	}

	tplSummaries := make([]contracts.TemplateSummary, 0, len(snap.Templates))
	for _, tpl := range snap.Templates {
		if tpl.DeletedAt != nil {
			continue
		}
		tplSummaries = append(tplSummaries, contracts.TemplateSummary{
			ID:          tpl.ID,
			Name:        tpl.Name,
			Icon:        tpl.Icon,
			Description: tpl.Description,
			Scope:       tpl.Scope,
		})
	}

	renderTitleHeader := func(c *ui.Context) {
		ui.Column(c).Key("qn-title-wrap").
			FillWidth().
			Padding(8, 0, 6, 0).
			Shrink(0).
			Children(func() {
				prevTitle := a.qnTitle
				titleInp := ui.TextInputBase(c.Key(fmt.Sprintf("qn-title-%d", a.qnDraftSeq)), &a.qnTitle).
					Label("Note title").
					FillWidth().
					Font(theme.UIFamily()).
					FontSize(22).
					FixedLineHeight(28).
					FontWeight(700).
					TextColor(design.ColorForeground()).
					Placeholder("Untitled").
					PlaceholderColor(theme.BlockPlaceholder()).
					CaretColor(theme.Caret()).
					SelectionColor(theme.Selection()).
					FocusRing(false)
				if a.qnTitle != prevTitle {
					a.scheduleQuickNoteDraftSync(nil)
				}

				if a.qnFocusTitle {
					titleInp.Focus()
					a.qnFocusTitle = false
				}
				saveEnter := titleInp.Shortcut(ui.Cmd, ui.KeyEnter)
				saveCmdS := titleInp.Shortcut(ui.Cmd, ui.KeyS)
				if saveEnter || saveCmdS {
					triggerSave(true)
					return
				}
				if titleInp.Shortcut(0, ui.KeyEscape) {
					triggerEscape()
					return
				}
				if titleInp.Submitted() || titleInp.Shortcut(0, ui.KeyDown) {
					focusEditorStart(ed)
				}
			})
	}

	// Auto-focus body editor immediately on open or after Save & New.
	if a.qnFocusBody && !a.qnFocusTitle && !a.qnTagEditing && !a.qnDestMenuOpen {
		focusEditorStart(ed)
		a.qnFocusBody = false
	}

	ui.Box(c).Key("qn-canvas").
		FillWidth().
		Grow(1).
		Shrink(1).
		MinHeight(0).
		Padding(0, 12).
		Children(func() {
			ed.Render(c, contracts.BlockEditorProps{
				NoteID:          a.quickNoteDraftID(),
				InitialJSON:     tiptap.EmptyDocBytes(),
				Compact:         true,
				ReadOnly:        false,
				DisableComments: true,
				ShowTOC:         false,
				Placeholder:     "Press '/' for commands, or start writing…",
				Templates:       tplSummaries,
				Renderer:        a.renderer,
				Header:          renderTitleHeader,
				OnUpAtDocStart: func() {
					a.qnFocusTitle = true
					a.invalidateQuickNote()
				},
				OnChange: nil,
				OnDirty: func() {
					a.markQuickNoteBodyDirty()
				},
				OnSubmitShortcut: func() {
					triggerSave(true)
				},
				OnEscape: func() {
					triggerEscape()
				},
			})
		})
}

func (a *App) renderQuickNoteTagsBar(
	c *ui.Context,
	triggerSave func(closeAfter bool),
	triggerEscape func(),
) {
	ui.Row(c).Key("qn-tags-bar").
		FillWidth().
		Padding(4, 22, 10, 22).
		Gap(6).
		Wrap().
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			var qnSnap state.WorkspaceSnapshot
			if a.st != nil {
				qnSnap = a.st.Snapshot()
			}
			for idx, tg := range a.qnTags {
				tagName := tg
				chipBg, chipFg, chipDot := a.resolveTagColors(qnSnap, tagName)
				chipBorder := design.Alpha(chipDot, 0.22)

				ui.Row(c).Key(fmt.Sprintf("qn-tag-%d", idx)).
					Height(22).
					Padding(0, 4, 0, 8).
					Radius(design.RadiusPill).
					Background(chipBg).
					Border(0.5, chipBorder).
					AlignItems(ui.Center).
					Gap(3).
					Shrink(0).
					Children(func() {
						ui.Text(c, "#"+tagName).
							SingleLine().
							MaxWidth(150).
							Font(theme.UIFamily()).
							FontSize(11.5).
							FontWeight(500).
							TextColor(chipFg)

						rmBtn := ui.ButtonBase(c.Key(fmt.Sprintf("qn-tag-%d:close", idx))).
							Label("Remove #"+tagName).
							Size(15, 15).
							Radius(design.RadiusPill).
							Center().
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Shrink(0).
							OnClick(func() { a.removeQuickNoteTag(tagName) })

						rmIconCol := design.Alpha(chipFg, 0.58)
						if rmBtn.Hovered() {
							rmBtn.Background(design.Alpha(chipDot, 0.22))
							rmIconCol = chipFg
						}
						rmBtn.Children(func() {
							design.Icon(c, "x", 10, rmIconCol)
						})
					})
			}

			if a.qnTagEditing {
				suggestions := a.quickNoteTagSuggestions(a.st.Snapshot())
				if a.qnTagSuggestIdx >= len(suggestions) {
					a.qnTagSuggestIdx = 0
				}
				tagEditorRow := ui.Row(c).Key("qn-tag-editor").
					Height(22).
					Padding(0, 8, 0, 7).
					Radius(design.RadiusPill).
					AlignItems(ui.Center).
					Gap(3).
					Shrink(0).
					Cursor(ui.CursorText)
				design.ApplyFieldSurface(tagEditorRow, tagEditorRow.Hovered(), true, false)
				tagEditorRow.Children(func() {
					design.Icon(c, "hash", 11, design.ColorMutedForeground())
					prevDraft := a.qnTagDraft
					suggestionPicked := false
					tagInp := ui.TextInputBase(c.Key("qn-tag-input"), &a.qnTagDraft).
						Label("Add tag").
						Width(96).
						Height(18).
						Font(theme.UIFamily()).
						FontSize(11.5).
						TextColor(design.ColorForeground()).
						Placeholder("tag…").
						PlaceholderColor(design.ColorPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false).
						OnTextKey(func(k ui.TextKey) bool {
							if len(suggestions) == 0 {
								return false
							}
							switch k.Key {
							case ui.KeyDown:
								a.qnTagSuggestIdx = (a.qnTagSuggestIdx + 1) % len(suggestions)
								return true
							case ui.KeyUp:
								a.qnTagSuggestIdx = (a.qnTagSuggestIdx - 1 + len(suggestions)) % len(suggestions)
								return true
							case ui.KeyTab:
								idx := min(max(a.qnTagSuggestIdx, 0), len(suggestions)-1)
								a.qnTagDraft = suggestions[idx]
								a.commitQuickNoteTagDraft()
								k.SetText(a.qnTagDraft)
								a.qnTagSuggestIdx = 0
								suggestionPicked = true
								return true
							}
							return false
						})
					if a.qnTagDraft != prevDraft {
						a.qnTagSuggestIdx = 0
					}

					justFocused := false
					if a.qnTagFocus {
						tagInp.Focus()
						a.qnTagFocus = false
						justFocused = true
					}
					committedComma := false
					if strings.Contains(a.qnTagDraft, ",") {
						a.commitQuickNoteTagDraft()
						committedComma = true
					}
					saveEnter := tagInp.Shortcut(ui.Cmd, ui.KeyEnter)
					saveCmdS := tagInp.Shortcut(ui.Cmd, ui.KeyS)
					if saveEnter || saveCmdS {
						triggerSave(true)
						return
					}
					if tagInp.Shortcut(0, ui.KeyEscape) {
						triggerEscape()
						return
					}
					if a.qnTagDraft == "" && len(a.qnTags) > 0 && tagInp.Shortcut(0, ui.KeyBackspace) {
						a.qnTags = a.qnTags[:len(a.qnTags)-1]
						a.scheduleQuickNoteDraftSync(nil)
					}
					if tagInp.Submitted() {
						if !suggestionPicked {
							if len(suggestions) > 0 && strings.TrimSpace(a.qnTagDraft) != "" {
								idx := min(max(a.qnTagSuggestIdx, 0), len(suggestions)-1)
								a.qnTagDraft = suggestions[idx]
								a.commitQuickNoteTagDraft()
								a.qnTagSuggestIdx = 0
							} else if strings.TrimSpace(a.qnTagDraft) != "" {
								a.commitQuickNoteTagDraft()
							} else if !committedComma {
								a.qnTagEditing = false
								a.qnFocusBody = true
							}
						}
					} else if !justFocused && tagInp.FocusLeft() {
						a.commitQuickNoteTagDraft()
						a.qnTagEditing = false
					}
				})
				a.qnTagAnchorRect = tagEditorRow.Bounds()
			} else {
				addBtn := ui.ButtonBase(c.Key("qn-tag-add-btn")).
					Label("Add tag").
					Tooltip("Add inline tag").
					Height(22).
					Padding(0, 8, 0, 6).
					Radius(design.RadiusPill).
					Row().
					AlignItems(ui.Center).
					Gap(3).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() {
						a.qnDestMenuOpen = false
						a.qnDestQuery = ""
						a.qnTagEditing = true
						a.qnTagFocus = true
					})

				hovered := addBtn.Hovered()
				fg := design.ColorMutedForeground()
				if hovered {
					addBtn.Background(design.ColorSurfaceSubtle())
					fg = design.ColorForeground()
				} else {
					addBtn.Background(design.ColorWashSubtle())
				}
				addBtn.Children(func() {
					design.Icon(c, "plus", 11, fg)
					ui.Text(c, "Tag").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(500).
						TextColor(fg)
				})
			}
		})
}

func (a *App) renderQuickNoteFooter(
	c *ui.Context,
	dark bool,
	triggerSave func(closeAfter bool),
) {
	var footerBg ui.Color
	if design.UseLiquidGlass(c) {
		if dark {
			footerBg = theme.RGBF(15, 19, 29, 0.52)
		} else {
			footerBg = theme.RGBF(242, 246, 252, 0.58)
		}
	} else {
		footerBg = design.Pick(0xf0f4fa, 0x161c2a)
	}

	a.refreshQuickNoteBodyMeta()
	combined := strings.TrimSpace(a.qnTitle)
	bodyPlain := strings.TrimSpace(a.qnPlainText)
	if bodyPlain != "" {
		if combined != "" {
			combined += "\n" + bodyPlain
		} else {
			combined = bodyPlain
		}
	}
	words := countWords(combined)
	chars := countChars(combined)

	wUnit := "words"
	if words == 1 {
		wUnit = "word"
	}
	cUnit := "chars"
	if chars == 1 {
		cUnit = "char"
	}
	canSave := a.hasQuickNoteSaveableContent(false)
	hasAnyDraft := a.hasQuickNoteAnyDraft(false)
	metaText := fmt.Sprintf("%d %s · %d %s", words, wUnit, chars, cUnit)
	metaColor := design.ColorMutedForeground()
	metaTip := ""
	if hasAnyDraft {
		qs := a.qnDraftSync()
		qs.mu.Lock()
		st := qs.status
		dirty := qs.localDirty || qs.pendingHasData
		errSummary := qs.lastErr
		qs.mu.Unlock()
		switch {
		case st == qnDraftError:
			metaText += " · Draft not saved"
			metaColor = design.ColorDestructive()
			metaTip = errSummary
		case st == qnDraftSaving || dirty:
			metaText += " · Saving…"
		case st == qnDraftSaved:
			metaText += " · Draft saved"
		}
	}

	ui.Row(c).Key("qn-footer").
		FillWidth().
		Height(qnFooterH).
		Padding(0, 14, 0, 22).
		Gap(8).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Background(footerBg).
		BorderWidth(0.5, 0, 0, 0).
		BorderColor(design.ColorSurfaceRim()).
		Shrink(0).
		Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				metaEl := ui.Text(c, metaText).
					Key("qn-footer-meta").
					SingleLine().
					Shrink(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(11.5).
					TextColor(metaColor)
				if metaTip != "" {
					metaEl.Tooltip(metaTip)
				}
				if hasAnyDraft {
					design.GhostButton("qn-discard-draft-btn").
						Size(design.ButtonXs).
						Height(22).
						Label("Discard").
						Tooltip("Clear quick note draft").
						OnClick(func() {
							a.discardQuickNoteDraftWithUndo()
						}).
						Render(c)
				}
			})

			ui.Row(c).Key("qn-footer-actions").Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				btnRadius := design.RadiusPill

				saveNewBtn := ui.ButtonBase(c.Key("qn-save-new-btn")).
					Label("Save & New").
					Tooltip("Save and start another quick note").
					Height(28).
					Padding(0, 10).
					Radius(btnRadius).
					Center().
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() { triggerSave(false) })

				saveNewFg := design.ColorMutedForeground()
				if saveNewBtn.Hovered() {
					saveNewBtn.Background(design.ColorWashHover())
					saveNewFg = design.ColorForeground()
				}
				if saveNewBtn.Pressed() {
					saveNewBtn.Translate(0, 1)
				}
				saveNewBtn.Children(func() {
					ui.Text(c, "Save & New").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(500).
						TextColor(saveNewFg)
				})

				submitKey := design.FormatShortcut("⌘↵")
				saveKey := design.FormatShortcut("⌘S")
				saveFg := design.ColorBrandAccentForeground()
				saveBtn := ui.ButtonBase(c.Key("qn-save-btn")).
					Label("Save").
					Tooltip("Save & Close ("+submitKey+" / "+saveKey+")").
					Height(28).
					Padding(0, 11, 0, 12).
					Radius(btnRadius).
					Row().
					Gap(6).
					AlignItems(ui.Center).
					Justify(ui.Center).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() { triggerSave(true) })

				if !canSave {
					saveBtn.Background(design.ColorBrandAccent()).Opacity(0.5)
				} else if saveBtn.Hovered() {
					saveBtn.Background(design.ColorBrandAccentHover())
				} else {
					saveBtn.Background(design.ColorBrandAccent())
				}
				design.ApplyShadows(saveBtn, design.ShadowXs())
				if saveBtn.Pressed() {
					saveBtn.Translate(0, 1)
				}
				saveBtn.Children(func() {
					ui.Text(c, "Save").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(500).
						TextColor(saveFg)
					ui.Text(c, submitKey).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11).
						FontWeight(500).
						TextColor(design.Alpha(saveFg, 0.76))
				})
			})
		})
}

func (a *App) quickNoteTagSuggestions(snap state.WorkspaceSnapshot) []string {
	q := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(a.qnTagDraft), "#")))
	if q == "" || len(snap.Tags) == 0 {
		return nil
	}
	var prefixHits, subHits []string
	for _, t := range snap.Tags {
		name := strings.TrimSpace(t.Label)
		if name == "" || t.Count <= 0 || slices.Contains(a.qnTags, name) {
			continue
		}
		low := strings.ToLower(name)
		if strings.HasPrefix(low, q) {
			prefixHits = append(prefixHits, name)
		} else if strings.Contains(low, q) {
			subHits = append(subHits, name)
		}
	}
	out := append(prefixHits, subHits...)
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func (a *App) renderQuickNoteTagSuggestPopover(c *ui.Context, snap state.WorkspaceSnapshot) {
	suggestions := a.quickNoteTagSuggestions(snap)
	if len(suggestions) == 0 {
		return
	}
	estH := float32(len(suggestions))*design.MenuRowH + 10
	left, top, fitH, _ := placePopover(c, a.qnTagAnchorRect, design.AlignStart, 180, estH, 200)
	ui.Overlay(c, func() {
		design.NewPopover("qn-tag-suggest-pop").
			Menu().
			Width(180).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				for i, tg := range suggestions {
					tagName := tg
					isSel := i == a.qnTagSuggestIdx
					_, _, tagDot := a.resolveTagColors(snap, tagName)
					design.NewMenuItem("qn-tag-sug-" + tagName).
						Leading(func(c *ui.Context) {
							design.Icon(c, "hash", 15, tagDot)
						}).
						Label(tagName).
						Selected(isSel).
						KeepFocus().
						OnClick(func() {
							a.qnTagDraft = tagName
							a.commitQuickNoteTagDraft()
							a.qnTagSuggestIdx = 0
							a.qnTagFocus = true
							a.invalidateQuickNote()
						}).
						Render(c)
				}
			}).
			Absolute().
			Left(left).
			Top(top).
			KeepFocus()
	})
}

func (a *App) renderQuickNoteDestPopover(c *ui.Context, snap state.WorkspaceSnapshot, active qnDestInfo) {
	folders := collectQuickNoteFolderOptionsFromTree(a.workspaceIdx(snap).tree)
	collections := collectQuickNoteCollections(snap)
	qLow := strings.ToLower(strings.TrimSpace(a.qnDestQuery))

	type destRow struct {
		key      string
		section  string
		icon     string
		label    string
		checked  bool
		kind     qnDestKind
		targetID string
	}
	var rows []destRow
	if qLow == "" || strings.Contains("workspace", qLow) || strings.Contains("root", qLow) || strings.Contains("home", qLow) {
		rows = append(rows, destRow{
			key:     "qn-dest-home",
			section: "",
			icon:    "home",
			label:   "Workspace",
			checked: active.kind == qnDestHome,
			kind:    qnDestHome,
		})
	}
	for _, f := range folders {
		if qLow != "" && !strings.Contains(strings.ToLower(f.label), qLow) {
			continue
		}
		rows = append(rows, destRow{
			key:      "qn-dest-folder-" + f.id,
			section:  "Folders",
			icon:     "folder",
			label:    f.label,
			checked:  active.kind == qnDestFolder && active.id == f.id,
			kind:     qnDestFolder,
			targetID: f.id,
		})
	}
	for _, db := range collections {
		name := strings.TrimSpace(db.Name)
		if name == "" {
			name = "Collection"
		}
		if qLow != "" && !strings.Contains(strings.ToLower(name), qLow) {
			continue
		}
		rows = append(rows, destRow{
			key:      "qn-dest-col-" + db.ID,
			section:  "Collections",
			icon:     "layers",
			label:    truncateRunes(name, 26),
			checked:  active.kind == qnDestCollection && active.id == db.ID,
			kind:     qnDestCollection,
			targetID: db.ID,
		})
	}
	if len(rows) == 0 {
		a.qnDestSelectedIdx = -1
	} else if a.qnDestSelectedIdx < 0 || a.qnDestSelectedIdx >= len(rows) {
		a.qnDestSelectedIdx = 0
	}

	chooseDest := func(r destRow) {
		changed := a.qnDestKind != r.kind || a.qnDestID != r.targetID
		a.qnDestKind = r.kind
		a.qnDestID = r.targetID
		a.qnDestMenuOpen = false
		a.qnDestQuery = ""
		if changed {
			if _, empty := a.captureQuickNoteDraft(false, nil); !empty {
				a.scheduleQuickNoteDraftSync(nil)
			}
		}
	}
	stepDest := func(delta int) {
		if len(rows) == 0 {
			return
		}
		a.qnDestSelectedIdx = (a.qnDestSelectedIdx + delta + len(rows)) % len(rows)
		a.qnDestScrollToSel = true
	}

	estH := float32(len(rows)+2)*design.MenuRowH + 56
	if estH > 300 {
		estH = 300
	}

	left, top, fitH, _ := placePopover(c, a.qnDestMenuRect, design.AlignStart, design.MenuWMD, estH, 300)
	ui.Overlay(c, func() {
		pop := design.NewPopover("qn-dest-popover").
			Menu().
			Width(design.MenuWMD).
			Fit(fitH).
			OnClickOutside(func() {
				a.qnDestMenuOpen = false
				a.qnDestQuery = ""
			}).
			Render(c, func(c *ui.Context) {
				keyUp := c.Shortcut(0, ui.KeyUp)
				keyDown := c.Shortcut(0, ui.KeyDown)
				keyEnter := c.Shortcut(0, ui.KeyEnter)
				keyEsc := c.Shortcut(0, ui.KeyEscape)
				if keyEsc {
					a.qnDestMenuOpen = false
					a.qnDestQuery = ""
					return
				}
				if keyDown {
					stepDest(1)
				} else if keyUp {
					stepDest(-1)
				} else if keyEnter && a.qnDestSelectedIdx >= 0 && a.qnDestSelectedIdx < len(rows) {
					chooseDest(rows[a.qnDestSelectedIdx])
					return
				}

				ui.Box(c).FillWidth().Padding(2, 4, 6, 4).Children(func() {
					prevQ := a.qnDestQuery
					design.TextField(c, "qn-dest-filter", &a.qnDestQuery, "Filter destination…",
						design.WithFieldSize(design.FieldSm),
						design.WithLeadingIcon("search"),
						design.WithClearable(true),
						design.WithAutoFocus(a.qnDestFocus),
						design.WithOnSubmit(func(_ string) {
							if a.qnDestSelectedIdx >= 0 && a.qnDestSelectedIdx < len(rows) {
								chooseDest(rows[a.qnDestSelectedIdx])
							}
						}),
					)
					a.qnDestFocus = false
					if a.qnDestQuery != prevQ {
						a.qnDestSelectedIdx = 0
						a.qnDestScrollToSel = true
					}
				})

				if len(rows) == 0 {
					ui.Text(c, "No matching destination").
						SingleLine().
						Padding(8, 10).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground())
					return
				}
				lastSection := ""
				for i, r := range rows {
					row := r
					if row.section != "" && row.section != lastSection {
						if i > 0 {
							design.MenuSeparator(c)
						}
						design.MenuLabel(c, row.section)
						lastSection = row.section
					}
					isSel := i == a.qnDestSelectedIdx
					el := design.NewMenuItem(row.key).
						Icon(row.icon).
						Label(row.label).
						Checked(row.checked).
						Selected(isSel).
						OnClick(func() { chooseDest(row) }).
						Render(c)
					if isSel && a.qnDestScrollToSel {
						el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
						a.qnDestScrollToSel = false
					}
				}
			})
		pop.Modal().
			Absolute().
			Left(left).
			Top(top)
	})
}

func (a *App) handleQuickNoteEscape() {
	if a.qnDestMenuOpen {
		a.qnDestMenuOpen = false
		a.qnDestQuery = ""
		return
	}
	if a.qnTagEditing {
		a.qnTagDraft = ""
		a.qnTagEditing = false
		a.qnFocusBody = true
		return
	}
	if a.quickNoteToaster().DismissFront() {
		return
	}
	a.closeQuickNoteWindow()
}

func (a *App) discardQuickNoteDraftWithUndo() {
	var snapshot quickNoteDraftFile
	a.qnEditorGate.withUI(func() {
		snapshot, _ = a.captureQuickNoteDraft(true, nil)
	})
	snapshotTagDraft := a.qnTagDraft
	a.qnTitle = ""
	a.qnPlainText = ""
	a.qnTags = nil
	a.qnTagDraft = ""
	a.qnPinned = false
	a.qnPinToDesktopOnSave = false
	a.qnDraftSeq++
	if a.qnEditor != nil {
		a.qnEditorGate.withUI(func() {
			a.qnEditor.SetDocument(a.quickNoteDraftID(), tiptap.EmptyDocBytes())
		})
	}
	a.clearQuickNoteDraft()
	t := design.NewToast(design.ToastInfo, "Draft discarded").Action("Undo", func() {
		a.applyQuickNoteDraftPayload(snapshot, true)
		a.qnTagDraft = snapshotTagDraft
		a.scheduleQuickNoteDraftSync(snapshot.ContentJSON)
		a.invalidateQuickNote()
	})
	a.quickNoteToaster().Show(t)
	a.invalidateQuickNote()
}

// hasQuickNoteSaveableContent reports whether Quick Note currently has a non-empty title,
// body text, or rich block content (such as images or dividers) accepted by saveQuickNote.
func (a *App) hasQuickNoteSaveableContent(flushEditor bool) bool {
	if strings.TrimSpace(a.qnTitle) != "" || strings.TrimSpace(a.qnPlainText) != "" {
		return true
	}
	if !flushEditor {
		qs := a.qnDraftSync()
		qs.mu.Lock()
		if qs.hasCachedMeta && !qs.plainStale {
			hasRich := qs.cachedHasRich
			qs.mu.Unlock()
			return hasRich
		}
		qs.mu.Unlock()
	}
	if a.qnEditor != nil {
		var raw json.RawMessage
		a.qnEditorGate.withUI(func() {
			if flushEditor {
				a.qnEditor.Flush()
			}
			raw = a.qnEditor.GetDocumentJSON()
		})
		if len(bytes.TrimSpace(raw)) > 0 {
			plain, _, _, _ := tiptap.ExtractProjection(raw)
			if strings.TrimSpace(plain) != "" || hasQuickNoteRichContent(raw) {
				return true
			}
		}
	}
	return false
}

// hasQuickNoteAnyDraft reports whether Quick Note holds any user-entered draft content
// or scratchpad metadata (tags, favorite, or pin-on-save toggle) that can be saved or discarded.
func (a *App) hasQuickNoteAnyDraft(flushEditor bool) bool {
	if a.hasQuickNoteSaveableContent(flushEditor) {
		return true
	}
	return len(a.qnTags) > 0 || strings.TrimSpace(a.qnTagDraft) != "" || a.qnPinned || a.qnPinToDesktopOnSave
}

func (a *App) quickNoteHasUnsavedContent() bool {
	return a.hasQuickNoteSaveableContent(true)
}

func (a *App) handleQuickNotePinClick() {
	a.mu.Lock()
	pinFn := a.onPinNoteToDesktop
	a.mu.Unlock()
	if pinFn == nil {
		return
	}
	if a.quickNoteHasUnsavedContent() {
		a.qnPinToDesktopOnSave = false
		if created, ok := a.saveQuickNote(true); ok && created != nil {
			pinFn(created.ID)
		}
		return
	}
	a.qnPinToDesktopOnSave = !a.qnPinToDesktopOnSave
	a.scheduleQuickNoteDraftSync(nil)
	a.invalidateQuickNote()
}

func (a *App) commitQuickNoteTagDraft() {
	raw := strings.TrimSpace(a.qnTagDraft)
	a.qnTagDraft = ""
	if raw == "" {
		return
	}
	added := false
	for _, part := range strings.Split(raw, ",") {
		clean := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "#"))
		if clean == "" {
			continue
		}
		if !slices.Contains(a.qnTags, clean) {
			a.qnTags = append(a.qnTags, clean)
			added = true
		}
	}
	if added {
		a.scheduleQuickNoteDraftSync(nil)
	}
}

func (a *App) removeQuickNoteTag(tag string) {
	out := make([]string, 0, len(a.qnTags))
	for _, t := range a.qnTags {
		if t != tag {
			out = append(out, t)
		}
	}
	if len(out) != len(a.qnTags) {
		a.qnTags = out
		a.scheduleQuickNoteDraftSync(nil)
	}
}

func (a *App) closeQuickNoteWindow() {
	a.persistQuickNoteDraft()
	a.qnDestMenuOpen = false
	a.qnDestQuery = ""
	a.qnTagEditing = false
	a.qnTagFocus = false
	a.qnFocusTitle = false
	a.qnFocusBody = true

	a.mu.Lock()
	fn := a.qnCloseFn
	a.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (a *App) setQuickNoteBodyMarkdown(md string) {
	ed := a.ensureQuickNoteEditor()
	docJSON := tiptap.MarkdownToDocBytes(md)
	a.qnEditorGate.withUI(func() {
		ed.SetDocument(a.quickNoteDraftID(), docJSON)
	})
	plain, _, _, _ := tiptap.ExtractProjection(docJSON)
	a.qnPlainText = plain
	qs := a.qnDraftSync()
	qs.mu.Lock()
	qs.plainStale = false
	qs.bodyDirty = false
	qs.captureDue = false
	qs.hasCachedMeta = false
	qs.metaSeq++
	qs.mu.Unlock()
}

func hasQuickNoteRichContent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	var doc struct {
		Content []struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return false
	}
	for _, blk := range doc.Content {
		switch blk.Type {
		case "":
			continue
		case "paragraph":
			cTrim := bytes.TrimSpace(blk.Content)
			if len(cTrim) > 0 && string(cTrim) != "[]" && string(cTrim) != "null" {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func mergeTiptapDocContent(baseJSON, appendJSON json.RawMessage) json.RawMessage {
	if !hasQuickNoteRichContent(baseJSON) {
		return appendJSON
	}
	if !hasQuickNoteRichContent(appendJSON) {
		return baseJSON
	}
	var baseDoc, extraDoc struct {
		Type    string            `json:"type"`
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(baseJSON, &baseDoc); err != nil || len(baseDoc.Content) == 0 {
		return appendJSON
	}
	if err := json.Unmarshal(appendJSON, &extraDoc); err != nil || len(extraDoc.Content) == 0 {
		return baseJSON
	}
	if baseDoc.Type == "" {
		baseDoc.Type = "doc"
	}
	baseDoc.Content = append(baseDoc.Content, extraDoc.Content...)
	merged, err := json.Marshal(baseDoc)
	if err != nil {
		return appendJSON
	}
	return merged
}

func (a *App) saveQuickNote(closeAfter bool) (*noteops.NoteDetail, bool) {
	if a.IsWorkspaceDeferred() {
		if err := a.EnsureWorkspaceActive(); err != nil {
			a.qnToastError("Failed to save note", err.Error())
			return nil, false
		}
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return nil, false
	}
	ed := a.ensureQuickNoteEditor()
	ed.Flush()
	a.commitQuickNoteTagDraft()

	contentJSON := ed.GetDocumentJSON()
	if len(bytes.TrimSpace(contentJSON)) == 0 {
		contentJSON = tiptap.EmptyDocBytes()
	}
	plainText, _, _, _ := tiptap.ExtractProjection(contentJSON)

	title := strings.TrimSpace(a.qnTitle)
	hasBody := strings.TrimSpace(plainText) != "" || hasQuickNoteRichContent(contentJSON)
	if title == "" && !hasBody {
		a.qnToastInfo("Enter content before saving")
		return nil, false
	}

	snap := a.st.Snapshot()
	dest := a.resolveQuickNoteDestination(snap)
	pinAfter := a.qnPinToDesktopOnSave

	var (
		created *noteops.NoteDetail
		err     error
	)
	if dest.kind == qnDestCollection {
		if defaultTpl, hasDefault := defaultCollectionTemplateForDB(snap, dest.id); hasDefault {
			created, err = ops.InstantiateCollectionTemplate(context.Background(), dest.id, defaultTpl.ID, noteops.InstantiateCollectionTemplateInput{
				Title:     title,
				ExtraTags: append([]string(nil), a.qnTags...),
				Pinned:    model.FlexBool(a.qnPinned),
			})
			if err == nil && created != nil && hasBody {
				merged := mergeTiptapDocContent(created.ContentJSON, contentJSON)
				updated, uErr := ops.UpdateNote(context.Background(), created.ID, noteops.UpdateNoteInput{
					ContentJSON: &merged,
				})
				if uErr != nil {
					a.st.RefreshAsync()
					a.qnToastError("Failed to save Quick Note", fmt.Sprintf("Created record from template, but failed to save body: %v", uErr))
					return nil, false
				}
				if updated != nil {
					created = updated
				}
			}
		}
	}
	if created == nil && err == nil {
		in := noteops.CreateNoteInput{
			Title:       title,
			ContentJSON: contentJSON,
			Tags:        append([]string(nil), a.qnTags...),
			Pinned:      model.FlexBool(a.qnPinned),
		}
		switch dest.kind {
		case qnDestFolder:
			in.FolderID = strPtr(dest.id)
		case qnDestCollection:
			in.DatabaseID = strPtr(dest.id)
		}
		created, err = ops.CreateNote(context.Background(), in)
	}
	if err != nil {
		a.qnToastError("Failed to save Quick Note", err.Error())
		return nil, false
	}

	if dest.kind == qnDestFolder && dest.id != "" {
		a.expandFolderAncestors(&dest.id)
	}

	// Reset draft cleanly for the next capture (keeping selected destination for rapid capture).
	a.qnTitle = ""
	a.qnPlainText = ""
	a.qnTags = nil
	a.qnTagDraft = ""
	a.qnTagEditing = false
	a.qnTagFocus = false
	a.qnDestMenuOpen = false
	a.qnDestQuery = ""
	a.qnPinned = false
	a.qnPinToDesktopOnSave = false
	a.qnDraftSeq++
	ed.SetDocument(a.quickNoteDraftID(), tiptap.EmptyDocBytes())
	a.qnFocusTitle = false
	a.qnFocusBody = true
	a.clearQuickNoteDraft()

	_ = a.st.Refresh(context.Background())
	savedTitle := noteDisplayTitle(created.Title, created.Excerpt)
	a.mu.Lock()
	hasCloser := a.qnCloseFn != nil
	a.mu.Unlock()
	if closeAfter && hasCloser {
		a.ToastSuccess("Saved to Mote", savedTitle)
	} else {
		a.qnToastSuccess("Saved to Mote", savedTitle)
	}
	if pinAfter && created != nil {
		a.mu.Lock()
		pinFn := a.onPinNoteToDesktop
		a.mu.Unlock()
		if pinFn != nil {
			pinFn(created.ID)
		}
	}
	if closeAfter {
		a.closeQuickNoteWindow()
	}
	return created, true
}
