package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/editor"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
)

type wbModalTitleState struct {
	titleOrig      string
	escCanceled    bool
	focusContainer bool
	menuOpen       bool
	menuIdx        int
	menuRect       ui.Rect
}

const (
	wbThumbSVGCacheCap  = 128
	wbThumbSVGFailedCap = 256
	embeddedWBsCap      = 8
	wbNoteEditorsCap    = 12
)

func touchLRUKey(order []string, key string) []string {
	for i, existing := range order {
		if existing == key {
			copy(order[i:], order[i+1:])
			order[len(order)-1] = key
			return order
		}
	}
	return append(order, key)
}

func removeLRUKey(order []string, key string) []string {
	for i, existing := range order {
		if existing == key {
			copy(order[i:], order[i+1:])
			order[len(order)-1] = ""
			return order[:len(order)-1]
		}
	}
	return order
}

type evictedEmbeddedWB struct {
	id     string
	handle contracts.WhiteboardHandle
}

type evictedWBNoteEditor struct {
	id     string
	editor contracts.BlockEditorHandle
}

func (a *App) ensureWhiteboardHandle() contracts.WhiteboardHandle {
	if a.wbHandle == nil {
		a.wbHandle = a.newWhiteboardCanvas()
	}
	return a.wbHandle
}

func (a *App) putEmbeddedWB(wbID string, h contracts.WhiteboardHandle) {
	if wbID == "" || h == nil {
		return
	}
	a.mu.Lock()
	if a.embeddedWBs == nil {
		a.embeddedWBs = make(map[string]contracts.WhiteboardHandle, embeddedWBsCap)
	}
	a.embeddedWBs[wbID] = h
	a.embeddedWBOrder = touchLRUKey(a.embeddedWBOrder, wbID)
	var evicted []evictedEmbeddedWB
	remaining := len(a.embeddedWBs)
	for remaining > embeddedWBsCap {
		evID := ""
		for len(a.embeddedWBOrder) > 0 {
			cand := a.embeddedWBOrder[0]
			copy(a.embeddedWBOrder, a.embeddedWBOrder[1:])
			a.embeddedWBOrder[len(a.embeddedWBOrder)-1] = ""
			a.embeddedWBOrder = a.embeddedWBOrder[:len(a.embeddedWBOrder)-1]
			if cand != wbID {
				if _, exists := a.embeddedWBs[cand]; exists {
					evID = cand
					break
				}
			}
		}
		if evID == "" {
			for k := range a.embeddedWBs {
				if k == wbID {
					continue
				}
				dup := false
				for _, prev := range evicted {
					if prev.id == k {
						dup = true
						break
					}
				}
				if !dup {
					evID = k
					break
				}
			}
		}
		if evID == "" {
			break
		}
		evicted = append(evicted, evictedEmbeddedWB{id: evID, handle: a.embeddedWBs[evID]})
		remaining--
	}
	a.mu.Unlock()

	for _, ev := range evicted {
		if ev.handle != nil {
			ev.handle.FlushSaveAsync()
		}
	}
	if len(evicted) > 0 {
		a.mu.Lock()
		for _, ev := range evicted {
			if cur, exists := a.embeddedWBs[ev.id]; exists && cur == ev.handle {
				delete(a.embeddedWBs, ev.id)
			}
		}
		a.mu.Unlock()
	}
}

func (a *App) getOrCreateEmbeddedWB(wbID string) contracts.WhiteboardHandle {
	a.mu.Lock()
	if h, ok := a.embeddedWBs[wbID]; ok && h != nil {
		a.embeddedWBOrder = touchLRUKey(a.embeddedWBOrder, wbID)
		a.mu.Unlock()
		return h
	}
	a.mu.Unlock()

	h := a.newWhiteboardCanvas()
	a.putEmbeddedWB(wbID, h)
	return h
}

func (a *App) deleteEmbeddedWB(wbID string) {
	if wbID == "" {
		return
	}
	a.mu.Lock()
	delete(a.embeddedWBs, wbID)
	a.embeddedWBOrder = removeLRUKey(a.embeddedWBOrder, wbID)
	a.mu.Unlock()
}

func (a *App) putWBNoteEditor(noteID string, ed contracts.BlockEditorHandle) {
	if noteID == "" || ed == nil {
		return
	}
	a.mu.Lock()
	if a.wbNoteEditors == nil {
		a.wbNoteEditors = make(map[string]contracts.BlockEditorHandle, wbNoteEditorsCap)
	}
	a.wbNoteEditors[noteID] = ed
	a.wbNoteEditorOrder = touchLRUKey(a.wbNoteEditorOrder, noteID)
	var evicted []evictedWBNoteEditor
	remaining := len(a.wbNoteEditors)
	for remaining > wbNoteEditorsCap {
		evID := ""
		for len(a.wbNoteEditorOrder) > 0 {
			cand := a.wbNoteEditorOrder[0]
			copy(a.wbNoteEditorOrder, a.wbNoteEditorOrder[1:])
			a.wbNoteEditorOrder[len(a.wbNoteEditorOrder)-1] = ""
			a.wbNoteEditorOrder = a.wbNoteEditorOrder[:len(a.wbNoteEditorOrder)-1]
			if cand != noteID {
				if _, exists := a.wbNoteEditors[cand]; exists {
					evID = cand
					break
				}
			}
		}
		if evID == "" {
			for k := range a.wbNoteEditors {
				if k == noteID {
					continue
				}
				dup := false
				for _, prev := range evicted {
					if prev.id == k {
						dup = true
						break
					}
				}
				if !dup {
					evID = k
					break
				}
			}
		}
		if evID == "" {
			break
		}
		evicted = append(evicted, evictedWBNoteEditor{id: evID, editor: a.wbNoteEditors[evID]})
		remaining--
	}
	a.mu.Unlock()

	for _, ev := range evicted {
		if ev.editor != nil {
			ev.editor.Flush()
		}
	}
	if len(evicted) > 0 {
		a.mu.Lock()
		for _, ev := range evicted {
			if cur, exists := a.wbNoteEditors[ev.id]; exists && cur == ev.editor {
				delete(a.wbNoteEditors, ev.id)
			}
		}
		a.mu.Unlock()
	}
}

func (a *App) getOrCreateWBNoteEditor(noteID string) contracts.BlockEditorHandle {
	a.mu.Lock()
	if ed, ok := a.wbNoteEditors[noteID]; ok && ed != nil {
		a.wbNoteEditorOrder = touchLRUKey(a.wbNoteEditorOrder, noteID)
		a.mu.Unlock()
		return ed
	}
	a.mu.Unlock()

	ed := editor.New(a.buildEditorDeps())
	a.wireNoteEditorDirectActions(ed)
	a.putWBNoteEditor(noteID, ed)
	return ed
}

func (a *App) invalidateWhiteboardThumbCacheLocked(wbID string) {
	if wbID == "" {
		clear(a.wbThumbCache)
		clear(a.wbThumbFailed)
		return
	}
	rawPrefix := wbID + ":"
	verPrefix := "v:" + wbID + ":"
	for k := range a.wbThumbCache {
		if strings.HasPrefix(k, verPrefix) || strings.HasPrefix(k, rawPrefix) {
			delete(a.wbThumbCache, k)
		}
	}
	for k := range a.wbThumbFailed {
		if strings.HasPrefix(k, verPrefix) || strings.HasPrefix(k, rawPrefix) {
			delete(a.wbThumbFailed, k)
		}
	}
}

var darkSurfaceSVGReplacer = strings.NewReplacer(
	"#1f2329", "#ececed",
	"#1F2329", "#ececed",
	"#191919", "#e4e4e7",
	"#5c6370", "#a1a1aa",
	"#5C6370", "#a1a1aa",
	"#8c939f", "#71717a",
	"#ffffff", "#242426",
	"#FFFFFF", "#242426",
	"#f7f7f8", "#161617",
	"#f2f3f5", "#2a2b2f",
	"#fdf4cf", "#3c341d",
	"#FDF4CF", "#3c341d",
	"#dff5e8", "#1e362a",
	"#DFF5E8", "#1e362a",
	"#e1effd", "#1d2f45",
	"#E1EFFD", "#1d2f45",
	"#fce6ea", "#3e222a",
	"#FCE6EA", "#3e222a",
	"#f3efe6", "#312e29",
	"#F3EFE6", "#312e29",
)

var (
	wbModalTitleMu  sync.Mutex
	wbModalTitleMap = make(map[*App]*wbModalTitleState)
)

func (a *App) wbModalTitleUI() *wbModalTitleState {
	wbModalTitleMu.Lock()
	defer wbModalTitleMu.Unlock()
	st, ok := wbModalTitleMap[a]
	if !ok {
		st = &wbModalTitleState{}
		wbModalTitleMap[a] = st
	}
	return st
}

func (a *App) isWhiteboardContextHidden() bool {
	if a.route == RouteHidden {
		return true
	}
	if a.wbModalOpen {
		if a.wbModalID != "" {
			if sum, ok := a.st.FindWhiteboardAny(a.wbModalID); ok && (sum.EffectiveHidden || sum.Hidden) {
				return true
			}
		}
		if a.activeNoteID != "" {
			if n, ok := a.st.FindNoteAny(a.activeNoteID); ok && (n.EffectiveHidden || n.Hidden) {
				return true
			}
		}
		return false
	}
	if a.route == RouteWhiteboard && a.wbID != "" {
		if sum, ok := a.st.FindWhiteboardAny(a.wbID); ok && (sum.EffectiveHidden || sum.Hidden) {
			return true
		}
	}
	return false
}

func (a *App) guardWhiteboardNoteAccess(ops *noteops.Service, noteID string) (*noteops.NoteDetail, error) {
	detail, err := ops.GetNoteSkipMarkdown(context.Background(), noteID)
	if err != nil {
		return nil, err
	}
	if detail == nil {
		return nil, fmt.Errorf("Note unavailable")
	}
	if detail.DeletedAt != nil {
		return nil, fmt.Errorf("Note is in Trash")
	}
	if detail.EffectiveHidden && !a.isWhiteboardContextHidden() {
		return nil, fmt.Errorf("Note is hidden")
	}
	return detail, nil
}

func (a *App) buildWhiteboardDeps() contracts.WhiteboardDeps {
	return contracts.WhiteboardDeps{
		LoadWhiteboard: func(wbID string) (*model.Whiteboard, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return nil, fmt.Errorf("noteops unavailable")
			}
			return ops.GetWhiteboard(context.Background(), wbID)
		},
		SaveWhiteboard: func(wbID string, payload contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return nil, fmt.Errorf("noteops unavailable")
			}
			in := noteops.UpdateWhiteboardInput{
				Title: payload.Title,
			}
			if len(payload.SceneJSON) > 0 {
				raw := append(json.RawMessage(nil), payload.SceneJSON...)
				in.SceneJSON = &raw
			}
			if payload.ThumbnailSVG != "" {
				svg := payload.ThumbnailSVG
				in.ThumbnailSVG = &svg
			}

			a.mu.Lock()
			a.wbSavingCount++
			a.mu.Unlock()
			defer func() {
				a.mu.Lock()
				if a.wbSavingCount > 0 {
					a.wbSavingCount--
				}
				a.mu.Unlock()
			}()

			updated, err := ops.UpdateWhiteboard(context.Background(), wbID, in)
			if err == nil {
				if updated != nil && (updated.ElementCount > 0 || !isDefaultUntitled(updated.Title) || whiteboardSceneHasElements(updated.SceneJSON)) {
					a.clearEphemeralBlankWhiteboard(wbID)
				}
				a.st.RefreshAsync()
			}
			return updated, err
		},
		ListNotes: func() []noteops.NoteSummary {
			snap := a.st.Snapshot()
			if a.isWhiteboardContextHidden() {
				return snap.HiddenNotes
			}
			return snap.Notes
		},
		ListFolders: func() []noteops.FolderInfo {
			snap := a.st.Snapshot()
			if a.isWhiteboardContextHidden() {
				return snap.HiddenFolders
			}
			return snap.Folders
		},
		FetchNoteJSON: func(noteID string) (string, json.RawMessage, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return "", nil, fmt.Errorf("noteops unavailable")
			}
			detail, err := a.guardWhiteboardNoteAccess(ops, noteID)
			if err != nil {
				return "", nil, err
			}
			return detail.Title, detail.ContentJSON, nil
		},
		SaveNoteJSON: func(noteID string, contentJSON json.RawMessage) error {
			ops := a.st.NoteOps()
			if ops == nil {
				return fmt.Errorf("noteops unavailable")
			}
			if _, err := a.guardWhiteboardNoteAccess(ops, noteID); err != nil {
				return err
			}
			raw := append(json.RawMessage(nil), contentJSON...)
			_, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
				ContentJSON:  &raw,
				SkipMarkdown: true,
			})
			if err == nil {
				a.noteDetailCache.delete(noteID)
				a.searchHeadingLRU.invalidateNote(noteID)
				a.st.RefreshAsync()
			}
			return err
		},
		RenameNote: func(noteID, title string) error {
			ops := a.st.NoteOps()
			if ops == nil {
				return fmt.Errorf("noteops unavailable")
			}
			if _, err := a.guardWhiteboardNoteAccess(ops, noteID); err != nil {
				return err
			}
			trimmed := strings.TrimSpace(title)
			_, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
				Title: &trimmed,
			})
			if err == nil {
				a.noteDetailCache.delete(noteID)
				_ = a.st.Refresh(context.Background())
			}
			return err
		},
		CreateNoteForAttach: func(title string, folderID *string) (*noteops.NoteSummary, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return nil, fmt.Errorf("noteops unavailable")
			}
			isHidden := a.isWhiteboardContextHidden()
			created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
				Title:    strings.TrimSpace(title),
				FolderID: folderID,
				Hidden:   model.FlexBool(isHidden),
			})
			if err != nil {
				return nil, err
			}
			_ = a.st.Refresh(context.Background())
			sum := created.NoteSummary
			return &sum, nil
		},
		OpenNote: func(noteID string) {
			a.OpenNote(noteID)
		},
		UploadBlob: func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
			return a.uploadBlob(filename, mimeType, data)
		},
		GetBlobBitmap: a.st.GetBlobBitmap,
		RenderEmbeddedNoteEditor: func(c *ui.Context, params contracts.EmbeddedNoteEditorParams) {
			a.renderWhiteboardExpandedNoteEditor(c, params)
		},
		Invalidate: a.st.Invalidate,
	}
}

func (a *App) renderWhiteboardExpandedNoteEditor(c *ui.Context, params contracts.EmbeddedNoteEditorParams) {
	ed := a.getOrCreateWBNoteEditor(params.NoteID)
	ed.Render(c, contracts.BlockEditorProps{
		NoteID:          params.NoteID,
		InitialJSON:     params.InitialJSON,
		ExternalJSON:    params.ExternalJSON,
		ExternalVersion: params.ExternalVersion,
		Compact:         true,
		ReadOnly:        params.ReadOnly,
		ShowTOC:         false,
		Placeholder:     "Write inside canvas card…",
		Renderer:        a.renderer,
		OnChange:        params.OnChange,
		OnToastUndo: func(msg, undoLabel string, undo func()) {
			a.showToastUndoWithLabel(msg, undoLabel, undo)
		},
	})
}

func (a *App) syncWhiteboardHeader(wbID string) {
	a.wbID = wbID
	if sum, ok := a.st.FindWhiteboardAny(wbID); ok {
		a.wbTitle = whiteboardDisplayTitle(sum.Title)
		a.wbPinned = sum.Pinned
		return
	}
	ops := a.st.NoteOps()
	if ops != nil {
		if wb, err := ops.GetWhiteboard(context.Background(), wbID); err == nil && wb != nil {
			a.wbTitle = whiteboardDisplayTitle(wb.Title)
			a.wbPinned = wb.Pinned
			return
		}
	}
	a.wbTitle = "Untitled"
	a.wbPinned = false
}

func (a *App) showToastUndoWithLabel(msg, undoLabel string, undo func()) {
	if a.toaster == nil {
		return
	}
	t := design.NewToast(design.ToastInfo, msg)
	if undo != nil {
		label := strings.TrimSpace(undoLabel)
		if label == "" {
			label = "Undo"
		}
		t.Action(label, undo)
	}
	a.toaster.Show(t)
	a.st.Invalidate()
}

func (a *App) wireWhiteboardErrorCallback(h contracts.WhiteboardHandle) {
	if s, ok := h.(interface {
		SetOnError(func(title, detail string))
	}); ok {
		s.SetOnError(func(title, detail string) {
			a.ToastError(title, detail)
		})
	}
	if s, ok := h.(interface {
		SetOnToastInfo(func(string))
	}); ok {
		s.SetOnToastInfo(func(msg string) {
			a.ToastInfo(msg)
		})
	}
	if s, ok := h.(interface {
		SetOnToastUndo(func(string, string, func()))
	}); ok {
		s.SetOnToastUndo(func(msg, undoLabel string, undo func()) {
			a.showToastUndoWithLabel(msg, undoLabel, undo)
		})
	}
	if s, ok := h.(interface {
		SetOnPresentationChange(func(active bool))
	}); ok {
		s.SetOnPresentationChange(func(active bool) {
			a.setWhiteboardPresentationActive(h, active)
		})
	}
}

func (a *App) isWhiteboardPresentationActive() bool {
	if a == nil {
		return false
	}
	return a.wbPres.active
}

func (a *App) setWhiteboardPresentationActive(h contracts.WhiteboardHandle, active bool) {
	if a == nil {
		return
	}
	// Embedded modal canvas already runs inside its own full-panel overlay.
	if a.wbModalOpen && a.wbModalHandle != nil && h == a.wbModalHandle {
		return
	}
	if active {
		if !a.wbPres.active {
			a.wbPres.savedFocus = a.focusMode
		}
		a.wbPres.active = true
		a.wbPres.handle = h
		a.wbPres.fromSplitPane = a.split.wbHandle != nil && h == a.split.wbHandle
		a.focusMode = true
		a.closeAllMenus()
		if a.isSidebarHoverOpen() {
			a.closeFloatingSidebar(false)
		}
		if a.st != nil {
			a.st.Invalidate()
		}
		return
	}
	if !a.wbPres.active {
		return
	}
	if a.wbPres.handle != nil && h != nil && a.wbPres.handle != h {
		return
	}
	restoreFocus := a.wbPres.savedFocus
	a.wbPres = wbPresentationChromeState{}
	a.focusMode = restoreFocus
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) exitWhiteboardPresentationChromeIfActive() {
	if a == nil || !a.wbPres.active {
		return
	}
	h := a.wbPres.handle
	if p, ok := h.(interface {
		InPresentation() bool
		ExitPresentation()
	}); ok && p.InPresentation() {
		p.ExitPresentation()
		return
	}
	restoreFocus := a.wbPres.savedFocus
	a.wbPres = wbPresentationChromeState{}
	a.focusMode = restoreFocus
}

func (a *App) newWhiteboardCanvas() contracts.WhiteboardHandle {
	cv := whiteboard.New(a.buildWhiteboardDeps())
	a.wireWhiteboardErrorCallback(cv)
	return cv
}

func (a *App) saveWhiteboardTitle(wbID, nextTitle string) {
	ops := a.st.NoteOps()
	if ops == nil || wbID == "" {
		return
	}
	clean := strings.TrimSpace(nextTitle)
	if clean == "" {
		clean = "Untitled Canvas"
	}
	if sum, ok := a.st.FindWhiteboardAny(wbID); ok && strings.TrimSpace(sum.Title) == clean {
		if a.wbID == wbID {
			a.wbTitle = clean
		}
		if a.wbModalOpen && a.wbModalID == wbID {
			a.wbModalTitle = clean
			st := a.wbModalTitleUI()
			wbModalTitleMu.Lock()
			st.titleOrig = clean
			wbModalTitleMu.Unlock()
		}
		return
	}
	if _, err := ops.UpdateWhiteboard(context.Background(), wbID, noteops.UpdateWhiteboardInput{Title: &clean}); err != nil {
		if sum, ok := a.st.FindWhiteboardAny(wbID); ok {
			saved := whiteboardDisplayTitle(sum.Title)
			if a.wbID == wbID {
				a.wbTitle = saved
			}
			if a.wbModalOpen && a.wbModalID == wbID {
				a.wbModalTitle = saved
			}
		} else if a.wbModalOpen && a.wbModalID == wbID {
			st := a.wbModalTitleUI()
			wbModalTitleMu.Lock()
			orig := st.titleOrig
			wbModalTitleMu.Unlock()
			if orig != "" {
				a.wbModalTitle = orig
			}
		}
		a.ToastError("Failed to update canvas title", err.Error())
		return
	}
	if !isDefaultUntitled(clean) {
		a.clearEphemeralBlankWhiteboard(wbID)
	}
	if a.wbID == wbID {
		a.wbTitle = clean
	}
	if a.wbModalOpen && a.wbModalID == wbID {
		a.wbModalTitle = clean
		st := a.wbModalTitleUI()
		wbModalTitleMu.Lock()
		st.titleOrig = clean
		wbModalTitleMu.Unlock()
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) exportWhiteboardSVG(h interface{ ExportSVG() string }, title string) {
	if h == nil {
		return
	}
	svg := h.ExportSVG()
	name := sanitizeFilename(title, "canvas") + ".svg"
	a.saveFileWithDialog(name, []byte(svg), "SVG Image", []string{"svg"})
}

func (a *App) exportWhiteboardPNG(h interface{ ExportPNG() ([]byte, error) }, title string) {
	if h == nil {
		return
	}
	pngBytes, err := h.ExportPNG()
	if err != nil {
		a.ToastError("Failed to export PNG", err.Error())
		return
	}
	name := sanitizeFilename(title, "canvas") + ".png"
	a.saveFileWithDialog(name, pngBytes, "PNG Image", []string{"png"})
}

func (a *App) serializeWhiteboardMermaid(h contracts.WhiteboardHandle, wbID string) (string, error) {
	if h != nil {
		_ = h.FlushSave()
		if exp, ok := h.(interface{ ExportMermaid() string }); ok {
			return exp.ExportMermaid(), nil
		}
	}
	if a == nil || a.st == nil {
		return "", fmt.Errorf("workspace is not active")
	}
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(wbID) == "" {
		return "", fmt.Errorf("canvas unavailable")
	}
	wb, err := ops.GetWhiteboard(context.Background(), wbID)
	if err != nil || wb == nil {
		if err == nil {
			err = fmt.Errorf("canvas not found")
		}
		return "", err
	}
	scene := whiteboard.ParseScene(wb.SceneJSON)
	return whiteboard.SceneToMermaid(scene), nil
}

// CopyWhiteboardMermaid converts the active or specified canvas scene via whiteboard.SceneToMermaid,
// copies it to the system clipboard, and shows a single "Mermaid copied" confirmation toast.
func (a *App) CopyWhiteboardMermaid(c *ui.Context, h contracts.WhiteboardHandle, wbID string) string {
	mermaidSrc, err := a.serializeWhiteboardMermaid(h, wbID)
	if err != nil {
		a.ToastError("Failed to copy Mermaid", err.Error())
		return ""
	}
	if c != nil {
		c.WriteClipboard(mermaidSrc)
	} else {
		dl := a.deepLinkUI()
		deepLinkMu.Lock()
		dl.pendingClipboard = mermaidSrc
		deepLinkMu.Unlock()
		if a != nil && a.st != nil {
			a.st.Invalidate()
		}
	}
	a.ToastSuccess("Mermaid copied")
	return mermaidSrc
}

// ExportWhiteboardMermaid exports the canvas scene as a Mermaid (.mmd / .md) file using the native save dialog.
func (a *App) ExportWhiteboardMermaid(h contracts.WhiteboardHandle, wbID, title string) {
	mermaidSrc, err := a.serializeWhiteboardMermaid(h, wbID)
	if err != nil {
		a.ToastError("Failed to export Mermaid", err.Error())
		return
	}
	name := sanitizeFilename(title, "canvas") + ".mmd"
	a.saveFileWithDialog(name, []byte(mermaidSrc), "Mermaid Diagram", []string{"mmd", "md"})
}

// renderWhiteboardView mounts internal/ui/whiteboard full-bleed below the 54pt (HeaderH) topbar.
func (a *App) renderWhiteboardView(c *ui.Context, snap state.WorkspaceSnapshot, wbID string) {
	hadHandle := a.wbHandle != nil
	wbHandle := a.ensureWhiteboardHandle()
	if hadHandle {
		a.wireWhiteboardErrorCallback(wbHandle)
	}
	ui.Box(c).Key("calm-wb-view-" + wbID).Fill().Children(func() {
		wbHandle.Render(c, contracts.WhiteboardProps{
			WhiteboardID: wbID,
			NotesVersion: snap.NotesVer,
			ReadOnly:     false,
			Embedded:     false,
			OnTitleChange: func(nextTitle string) {
				a.wbTitle = whiteboardDisplayTitle(nextTitle)
			},
		})
	})
}

// renderEmbeddedWhiteboardBlock renders an inline /canvas block preview inside a note's BlockEditor.
func (a *App) renderEmbeddedWhiteboardBlock(c *ui.Context, wbID string, height float32) {
	h := a.getOrCreateEmbeddedWB(wbID)
	var notesVer uint64
	if a.st != nil {
		notesVer = a.st.Snapshot().NotesVer
	}
	h.Render(c, contracts.WhiteboardProps{
		WhiteboardID: wbID,
		NotesVersion: notesVer,
		ReadOnly:     true,
		Embedded:     true,
		Height:       height,
		OnOpenModal: func(id string) {
			a.openWhiteboardModal(id)
		},
	})
}

func (a *App) openWhiteboardModal(wbID string) {
	id := strings.TrimSpace(wbID)
	if id == "" {
		return
	}
	a.wbModalID = id
	a.wbModalTitle = "Embedded Canvas"
	if sum, ok := a.st.FindWhiteboardAny(id); ok {
		a.wbModalTitle = whiteboardDisplayTitle(sum.Title)
	} else if ops := a.st.NoteOps(); ops != nil {
		if wb, err := ops.GetWhiteboard(context.Background(), id); err == nil && wb != nil {
			a.wbModalTitle = whiteboardDisplayTitle(wb.Title)
		}
	}
	st := a.wbModalTitleUI()
	wbModalTitleMu.Lock()
	st.titleOrig = a.wbModalTitle
	st.escCanceled = false
	st.focusContainer = false
	st.menuOpen = false
	st.menuIdx = 0
	st.menuRect = ui.Rect{}
	wbModalTitleMu.Unlock()
	a.wbModalHandle = a.newWhiteboardCanvas()
	a.wbModalOpen = true
	a.st.Invalidate()
}

func (a *App) closeWhiteboardModal() {
	if !a.wbModalOpen {
		return
	}
	a.saveWhiteboardTitle(a.wbModalID, a.wbModalTitle)
	modalHandle := a.wbModalHandle
	if modalHandle != nil {
		modalHandle.FlushSaveAsync()
		a.mu.Lock()
		a.lastClosingWBModal = modalHandle
		a.mu.Unlock()
	}
	a.deleteEmbeddedWB(a.wbModalID)
	a.wbModalOpen = false
	a.wbModalHandle = nil
	st := a.wbModalTitleUI()
	wbModalTitleMu.Lock()
	st.titleOrig = ""
	st.escCanceled = false
	st.focusContainer = false
	st.menuOpen = false
	st.menuIdx = 0
	st.menuRect = ui.Rect{}
	wbModalTitleMu.Unlock()
	a.st.RefreshAsync()
	a.st.Invalidate()
}

func (a *App) renderWhiteboardEditorModal(c *ui.Context) {
	if !a.wbModalOpen || a.wbModalHandle == nil {
		return
	}
	panelRadius := design.SurfaceRadiusSheet
	pillRadius := design.RadiusPill

	ui.Overlay(c, func() {
		design.Scrim(c, "wb-modal-scrim", func() { a.closeWhiteboardModal() }, func(c *ui.Context) {
			// Layered Esc inside embedded Whiteboard modal: let the canvas dismiss its own open
			// popover, menu, inline text edit, active drag, selection, or non-select tool first.
			// Only close the outer modal when the canvas has nothing left to dismiss.
			hasCanvasEsc := false
			if checker, ok := a.wbModalHandle.(interface{ HasEscapeTarget() bool }); ok {
				hasCanvasEsc = checker.HasEscapeTarget()
			}
			titleFocusedBefore := c.FocusTakesText()
			titleState := a.wbModalTitleUI()
			escHandledInTitle := false
			wbModalTitleMu.Lock()
			menuWasOpen := titleState.menuOpen
			wbModalTitleMu.Unlock()

			panel := ui.Box(c).Key("wb-modal-panel").
				Role(ui.RoleDialog).
				Fill().
				MaxWidth(1320).
				MaxHeight(840).
				Margin(24).
				Radius(panelRadius).
				Background(design.ColorBackground()).
				Clip().
				Focusable().
				FocusRing(false).
				OnClick(func() {})
			design.ApplyShadows(panel, design.ShadowDialog())
			if design.UseLiquidGlass(c) {
				design.ApplyGlassSpecularRim(panel, 0.9, false)
			} else {
				panel.Border(0.75, design.ColorSurfaceRim())
			}

			wbModalTitleMu.Lock()
			if titleState.focusContainer {
				titleState.focusContainer = false
				escHandledInTitle = true
				panel.Focus()
			}
			wbModalTitleMu.Unlock()

			panel.Children(func() {
				// 100% edge-to-edge frameless canvas surface
				var modalNotesVer uint64
				if a.st != nil {
					modalNotesVer = a.st.Snapshot().NotesVer
				}
				ui.Box(c).Fill().Children(func() {
					a.wbModalHandle.Render(c, contracts.WhiteboardProps{
						WhiteboardID: a.wbModalID,
						NotesVersion: modalNotesVer,
						ReadOnly:     false,
						Embedded:     false,
						OnTitleChange: func(nextTitle string) {
							clean := whiteboardDisplayTitle(nextTitle)
							a.wbModalTitle = clean
							wbModalTitleMu.Lock()
							titleState.titleOrig = clean
							wbModalTitleMu.Unlock()
						},
					})
				})

				// Top-left floating frosted title pill
				titlePill := ui.Row(c).Key("wb-modal-title-pill").
					Absolute().
					Left(16).
					Top(14).
					Height(32).
					Padding(0, 12).
					Gap(7).
					AlignItems(ui.Center).
					ZIndex(35).
					OnClick(func() {}).
					HandleInput(func(ev ui.InputEvent) bool {
						return ev.Kind == ui.InputScroll || ev.Kind == ui.InputZoom
					})
				design.ApplyLiquidGlass(c, titlePill, design.GlassPill, pillRadius)
				titlePill.Children(func() {
					design.Icon(c, "board", 14, design.ColorBrandAccent())
					inp := ui.TextInputBase(c.Key("wb-modal-title-input"), &a.wbModalTitle).
						Width(200).
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(500).
						TextColor(design.ColorForeground()).
						Placeholder("Untitled Canvas").
						PlaceholderColor(design.ColorPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								reverted := ""
								if sum, ok := a.st.FindWhiteboardAny(a.wbModalID); ok {
									reverted = whiteboardDisplayTitle(sum.Title)
								}
								wbModalTitleMu.Lock()
								if reverted == "" && titleState.titleOrig != "" {
									reverted = titleState.titleOrig
								}
								if reverted == "" {
									reverted = "Untitled Canvas"
								}
								titleState.escCanceled = true
								titleState.focusContainer = true
								wbModalTitleMu.Unlock()
								a.wbModalTitle = reverted
								k.SetText(reverted)
								a.st.Invalidate()
								return true
							}
							wbModalTitleMu.Lock()
							titleState.escCanceled = false
							wbModalTitleMu.Unlock()
							return false
						}).
						OnSubmit(func() {
							wbModalTitleMu.Lock()
							titleState.escCanceled = false
							wbModalTitleMu.Unlock()
							a.saveWhiteboardTitle(a.wbModalID, a.wbModalTitle)
						})
					if inp.FocusLeft() {
						wbModalTitleMu.Lock()
						canceled := titleState.escCanceled
						titleState.escCanceled = false
						wbModalTitleMu.Unlock()
						if !canceled {
							a.saveWhiteboardTitle(a.wbModalID, a.wbModalTitle)
						}
					}
				})

				// Top-right compact [...] options pill + [Done] pill button
				doneWrap := ui.Row(c).Key("wb-modal-done-wrap").
					Absolute().
					Right(16).
					Top(14).
					Gap(8).
					AlignItems(ui.Center).
					ZIndex(35).
					OnClick(func() {}).
					HandleInput(func(ev ui.InputEvent) bool {
						return ev.Kind == ui.InputScroll || ev.Kind == ui.InputZoom
					})
				doneWrap.Children(func() {
					wbModalTitleMu.Lock()
					isMenuOpen := titleState.menuOpen
					wbModalTitleMu.Unlock()

					var moreBtn ui.Element
					moreBtn = ui.ButtonBase(c.Key("wb-modal-more-btn")).
						Label("Canvas options").
						Tooltip("Canvas options").
						Size(32, 32).
						Radius(pillRadius).
						Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						Transition(design.WithMotion(c, design.TransitionColors())).
						OnClick(func() {
							wbModalTitleMu.Lock()
							titleState.menuOpen = !titleState.menuOpen
							titleState.menuIdx = 0
							titleState.menuRect = moreBtn.Bounds()
							wbModalTitleMu.Unlock()
							a.st.Invalidate()
						})
					design.ApplyLiquidGlass(c, moreBtn, design.GlassPill, pillRadius)
					if moreBtn.Hovered() || isMenuOpen {
						moreBtn.Background(design.ColorWashHover())
					}
					moreBtn.Children(func() {
						design.Icon(c, "ellipsis", 15, design.ColorForeground())
					})

					design.PrimaryButton("wb-modal-done").
						Size(design.ButtonSm).
						Height(32).
						Radius(pillRadius).
						PaddingX(14).
						Label("Done").
						OnClick(func() { a.closeWhiteboardModal() }).
						Render(c)
				})

				wbModalTitleMu.Lock()
				renderMenu := titleState.menuOpen
				menuRect := titleState.menuRect
				menuIdx := titleState.menuIdx
				wbModalTitleMu.Unlock()
				if renderMenu {
					const popW float32 = 196
					const popH float32 = 194
					if menuRect.W <= 0 {
						pRect := panel.Bounds()
						menuRect = ui.Rect{X: pRect.X + pRect.W - 120, Y: pRect.Y + 14, W: 32, H: 32}
					}
					mLeft, mTop, mFitH, _ := placePopover(c, menuRect, design.AlignEnd, popW, popH, 280)
					closeMenu := func() {
						wbModalTitleMu.Lock()
						titleState.menuOpen = false
						wbModalTitleMu.Unlock()
						a.st.Invalidate()
					}
					runAction := func(idx int) {
						h := a.wbModalHandle
						title := a.wbModalTitle
						wbID := a.wbModalID
						closeMenu()
						switch idx {
						case 0:
							if exp, ok := h.(interface{ ExportPNG() ([]byte, error) }); ok {
								a.exportWhiteboardPNG(exp, title)
							}
						case 1:
							if exp, ok := h.(interface{ ExportSVG() string }); ok {
								a.exportWhiteboardSVG(exp, title)
							}
						case 2:
							a.CopyWhiteboardMermaid(c, h, wbID)
						case 3:
							a.ExportWhiteboardMermaid(h, wbID, title)
						case 4:
							a.closeWhiteboardModal()
							a.OpenWhiteboard(wbID)
						}
					}
					ui.Overlay(c, func() {
						design.NewPopover("wb-modal-more-pop").
							Menu().
							Width(popW).
							Fit(mFitH).
							MenuNav(design.MenuNav{
								Count: 5,
								Index: menuIdx,
								OnIndex: func(next int) {
									wbModalTitleMu.Lock()
									titleState.menuIdx = next
									wbModalTitleMu.Unlock()
									a.st.Invalidate()
								},
								OnSelect: runAction,
								OnClose:  closeMenu,
							}).
							OnClickOutside(closeMenu).
							Render(c, func(c *ui.Context) {
								design.NewMenuItem("wb-modal-export-png").
									Icon("image").
									Label("Export PNG…").
									Selected(menuIdx == 0).
									OnClick(func() { runAction(0) }).
									Render(c)
								design.NewMenuItem("wb-modal-export-svg").
									Icon("download").
									Label("Export SVG…").
									Selected(menuIdx == 1).
									OnClick(func() { runAction(1) }).
									Render(c)
								design.NewMenuItem("wb-modal-copy-mermaid").
									Icon("code").
									Label("Copy Mermaid").
									Selected(menuIdx == 2).
									OnClick(func() { runAction(2) }).
									Render(c)
								design.NewMenuItem("wb-modal-export-mermaid").
									Icon("file-code").
									Label("Export Mermaid…").
									Selected(menuIdx == 3).
									OnClick(func() { runAction(3) }).
									Render(c)
								design.MenuSeparator(c)
								design.NewMenuItem("wb-modal-open-full").
									Icon("maximize").
									Label("Open full page").
									Selected(menuIdx == 4).
									OnClick(func() { runAction(4) }).
									Render(c)
							}).
							Absolute().Left(mLeft).Top(mTop)
					})
				}
			})

			wbModalTitleMu.Lock()
			if titleState.focusContainer {
				titleState.focusContainer = false
				escHandledInTitle = true
				panel.Focus()
			}
			menuNowOpen := titleState.menuOpen
			wbModalTitleMu.Unlock()

			if !hasCanvasEsc && !escHandledInTitle && !menuWasOpen && !menuNowOpen && !titleFocusedBefore && !c.FocusTakesText() && c.Shortcut(0, ui.KeyEscape) {
				a.closeWhiteboardModal()
			}
		})
	})
}

// ParsedWhiteboardThumbSVGVersioned looks up a cached whiteboard SVG by (wbID, updatedAt, dark)
// in O(1) without hashing or running dark-mode string replacements on cache hits.
func (a *App) ParsedWhiteboardThumbSVGVersioned(
	wbID string,
	updatedAt int64,
	rawSVG string,
	dark bool,
	darkAdapt func(string) string,
) *ui.SVG {
	if updatedAt <= 0 {
		if dark && darkAdapt != nil {
			rawSVG = darkAdapt(rawSVG)
		}
		return a.ParsedWhiteboardThumbSVG(wbID, rawSVG, dark)
	}
	mode := "L"
	if dark {
		mode = "D"
	}
	key := fmt.Sprintf("v:%s:%d:%s", wbID, updatedAt, mode)

	a.mu.Lock()
	if cached, ok := a.wbThumbCache[key]; ok {
		a.mu.Unlock()
		return cached
	}
	if a.wbThumbFailed[key] {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()

	src := strings.TrimSpace(rawSVG)
	if src == "" {
		return nil
	}
	if dark {
		if darkAdapt != nil {
			src = darkAdapt(src)
		}
		src = adaptSVGForDarkSurface(src)
	}
	parsed, err := ui.ParseSVG([]byte(src))
	a.mu.Lock()
	if err != nil || parsed == nil {
		if len(a.wbThumbFailed) >= wbThumbSVGFailedCap {
			clear(a.wbThumbFailed)
		}
		a.wbThumbFailed[key] = true
		a.mu.Unlock()
		return nil
	}
	if len(a.wbThumbCache) >= wbThumbSVGCacheCap {
		clear(a.wbThumbCache)
	}
	a.wbThumbCache[key] = parsed
	a.mu.Unlock()
	return parsed
}

// ParsedWhiteboardThumbSVG parses and caches a whiteboard thumbnail SVG (adapting strokes in dark mode).
// Exported for Wave 3B home_view.go document cards.
func (a *App) ParsedWhiteboardThumbSVG(wbID, rawSVG string, dark bool) *ui.SVG {
	trimmed := strings.TrimSpace(rawSVG)
	if trimmed == "" {
		return nil
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(trimmed))
	mode := "L"
	if dark {
		mode = "D"
	}
	key := fmt.Sprintf("%s:%s:%x", wbID, mode, h.Sum64())

	a.mu.Lock()
	if cached, ok := a.wbThumbCache[key]; ok {
		a.mu.Unlock()
		return cached
	}
	if a.wbThumbFailed[key] {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()

	src := trimmed
	if dark {
		src = adaptSVGForDarkSurface(src)
	}
	parsed, err := ui.ParseSVG([]byte(src))
	a.mu.Lock()
	if err != nil || parsed == nil {
		if len(a.wbThumbFailed) >= wbThumbSVGFailedCap {
			clear(a.wbThumbFailed)
		}
		a.wbThumbFailed[key] = true
		a.mu.Unlock()
		return nil
	}
	if len(a.wbThumbCache) >= wbThumbSVGCacheCap {
		clear(a.wbThumbCache)
	}
	a.wbThumbCache[key] = parsed
	a.mu.Unlock()
	return parsed
}

func adaptSVGForDarkSurface(svg string) string {
	return darkSurfaceSVGReplacer.Replace(svg)
}
