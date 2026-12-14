package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/editor"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	defaultSplitRatio  float32 = 0.50
	minSplitRatio      float32 = 0.32
	maxSplitRatio      float32 = 0.68
	splitAutosaveDelay         = 650 * time.Millisecond
)

type splitViewState struct {
	open               bool
	target             state.NavTarget
	ratio              float32
	focused            bool
	resizing           bool
	resizeStartX       float32
	resizeStartRatio   float32
	noteEditor         contracts.BlockEditorHandle
	noteEditorGate     editorAccessGate
	noteID             string
	note               *noteops.NoteDetail
	noteLoadErr        string
	noteLoadFailedID   string
	noteTitle          string
	noteLastSavedTitle string
	noteLastSavedJSON  json.RawMessage
	noteDirty          bool
	noteExtVer         uint64
	noteSaveTimer      *time.Timer
	noteSaveDue        bool
	noteSaveTimerGen   uint64
	wbHandle           contracts.WhiteboardHandle
	colViewID          string
	colScroll          ui.ScrollState
	pdfFilename        string
	pdfPages           int
}

func clampSplitRatio(r float32) float32 {
	if r <= 0 {
		return defaultSplitRatio
	}
	if r < minSplitRatio {
		return minSplitRatio
	}
	if r > maxSplitRatio {
		return maxSplitRatio
	}
	return r
}

func isSplitModifierClick(c *ui.Context, el ui.Element) bool {
	mods := el.ClickModifiers()
	if c != nil {
		mods |= c.Modifiers()
	}
	return mods&(ui.Cmd|ui.Ctrl) != 0
}

// IsSplitOpen reports whether Split View is currently open.
func (a *App) IsSplitOpen() bool {
	if a == nil {
		return false
	}
	return a.split.open && a.split.target.Kind != ""
}

// IsSplitFocused reports whether the secondary Split View pane currently holds workspace focus.
func (a *App) IsSplitFocused() bool {
	if a == nil || !a.IsSplitOpen() {
		return false
	}
	return a.split.focused
}

// SplitTarget returns the active secondary Split View navigation target.
func (a *App) SplitTarget() state.NavTarget {
	if a == nil || !a.split.open {
		return state.NavTarget{}
	}
	return a.split.target
}

// SplitRatio returns the clamped primary-to-total width ratio [0.32, 0.68].
func (a *App) SplitRatio() float32 {
	if a == nil {
		return defaultSplitRatio
	}
	return clampSplitRatio(a.split.ratio)
}

// SetSplitRatio sets and clamps the Split View divider ratio.
func (a *App) SetSplitRatio(ratio float32) {
	if a == nil {
		return
	}
	a.split.ratio = clampSplitRatio(ratio)
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) ensureSplitNoteEditor() contracts.BlockEditorHandle {
	if a.split.noteEditor == nil {
		a.split.noteEditor = editor.New(a.buildEditorDeps())
		a.wireNoteEditorDirectActions(a.split.noteEditor)
	}
	return a.split.noteEditor
}

func (a *App) ensureSplitWhiteboardHandle() contracts.WhiteboardHandle {
	if a.split.wbHandle == nil {
		a.split.wbHandle = a.newWhiteboardCanvas()
	}
	return a.split.wbHandle
}

// OpenSplitNote opens noteID in the right-hand Split View pane.
func (a *App) OpenSplitNote(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	a.OpenSplitTarget(state.NavTarget{Kind: state.NavNote, ID: id})
}

// OpenSplitWhiteboard opens wbID in the right-hand Split View pane.
func (a *App) OpenSplitWhiteboard(wbID string) {
	id := strings.TrimSpace(wbID)
	if id == "" {
		return
	}
	a.OpenSplitTarget(state.NavTarget{Kind: state.NavWhiteboard, ID: id})
}

// OpenSplitCollection opens dbID (optionally selecting viewRef) in the right-hand Split View pane.
func (a *App) OpenSplitCollection(dbID string, viewRef ...string) {
	id := strings.TrimSpace(dbID)
	if id == "" {
		return
	}
	a.OpenSplitTarget(state.NavTarget{Kind: state.NavDatabase, ID: id})
	if len(viewRef) > 0 && strings.TrimSpace(viewRef[0]) != "" {
		a.split.colViewID = a.resolveSplitCollectionViewID(a.st.Snapshot(), id, viewRef[0])
	}
}

// IsSplitPDFActive reports whether the right-hand Split View pane is currently previewing sha256.
func (a *App) IsSplitPDFActive(sha256 string) bool {
	if a == nil || !a.split.open || a.split.target.Kind != state.NavPDF {
		return false
	}
	sha := strings.TrimSpace(sha256)
	return sha != "" && strings.EqualFold(strings.TrimSpace(a.split.target.ID), sha)
}

// OpenSplitPDF opens a local vault PDF attachment directly inside the right-hand Split View
// column so the user can read the PDF side-by-side while editing notes in the left pane.
func (a *App) OpenSplitPDF(sha256, filename string, pageCount int) bool {
	if a == nil || a.st == nil {
		return false
	}
	sha := strings.TrimSpace(sha256)
	if sha == "" || a.route == RouteHidden {
		return false
	}
	a.mainMediaMu.RLock()
	media := a.mainMediaPreview
	a.mainMediaMu.RUnlock()
	if media.RenderPDFView == nil && media.OnPreviewPDF == nil {
		return false
	}
	name := strings.TrimSpace(filename)
	if name == "" {
		name = "PDF document"
	}
	if media.OnPreviewPDF != nil && !media.OnPreviewPDF(sha, name, pageCount) {
		return false
	}

	// If the user clicked a PDF card inside a note currently open in the right-hand Split View
	// pane (while the left pane shows a different route/note), promote that Split Note to the
	// left pane first so the note stays open alongside its PDF!
	if a.split.open && a.split.target.Kind == state.NavNote && a.split.focused && a.split.target.ID != "" {
		curPrimary := a.st.History().Current()
		if curPrimary.Kind != state.NavNote || curPrimary.ID != a.split.target.ID {
			noteToKeep := a.split.target.ID
			_ = a.FlushSplitView()
			a.OpenNote(noteToKeep)
		}
	}

	if a.route == RouteSettings {
		a.CloseSettings()
	}
	a.closeAllMenus()

	target := state.NavTarget{Kind: state.NavPDF, ID: sha}
	if a.split.open && a.split.target.Equal(target) {
		a.split.pdfFilename = name
		if pageCount > 0 {
			a.split.pdfPages = pageCount
		}
		a.st.Invalidate()
		return true
	}

	prevWasOtherPDF := a.split.open && a.split.target.Kind == state.NavPDF && a.split.target.ID != sha
	_ = a.FlushSplitView()
	if prevWasOtherPDF {
		// Note: media.OnPreviewPDF above already switched the underlying WebView URL when non-nil;
		// only close if OnPreviewPDF was nil.
		if media.OnPreviewPDF == nil && media.OnClosePDFView != nil {
			media.OnClosePDFView()
		}
	}
	if a.split.ratio <= 0 {
		a.split.ratio = defaultSplitRatio
	} else {
		a.split.ratio = clampSplitRatio(a.split.ratio)
	}
	a.split.open = true
	a.split.target = target
	// Keep primary left-pane editor focus active by default so users can keep typing notes immediately.
	a.split.focused = false
	a.split.colViewID = ""
	a.split.colScroll = ui.ScrollState{}
	a.split.pdfFilename = name
	a.split.pdfPages = max(0, pageCount)
	a.clearSplitNoteBuffers()
	a.st.Invalidate()
	return true
}

// OpenSplitTarget opens target (Note, Collection, or Whiteboard) in the right-hand Split View pane,
// enforcing Hidden Space anti-leak rules and flushing any previous Split View edits first.
func (a *App) OpenSplitTarget(target state.NavTarget) {
	if a == nil || a.st == nil {
		return
	}
	target.ID = strings.TrimSpace(target.ID)
	if target.ID == "" {
		return
	}
	switch target.Kind {
	case state.NavNote, state.NavDatabase, state.NavWhiteboard:
	default:
		return
	}

	// Strict Hidden Space anti-leak guard when outside RouteHidden.
	if a.route != RouteHidden {
		hidden := false
		switch target.Kind {
		case state.NavNote:
			_, hidden = a.st.FindHiddenNote(target.ID)
		case state.NavDatabase:
			_, hidden = a.st.FindHiddenDatabase(target.ID)
		case state.NavWhiteboard:
			_, hidden = a.st.FindHiddenWhiteboard(target.ID)
		}
		if hidden {
			a.ToastInfo("Hidden Space", "Unlock or open Hidden Space (⌘⇧H) to view this item")
			return
		}
	} else {
		// Split View is a foreground workspace feature; exit RouteHidden only for non-hidden items.
		hidden := false
		switch target.Kind {
		case state.NavNote:
			_, hidden = a.st.FindHiddenNote(target.ID)
		case state.NavDatabase:
			_, hidden = a.st.FindHiddenDatabase(target.ID)
		case state.NavWhiteboard:
			_, hidden = a.st.FindHiddenWhiteboard(target.ID)
		}
		if hidden {
			a.openHiddenItem(func() string {
				switch target.Kind {
				case state.NavDatabase:
					return "collection"
				case state.NavWhiteboard:
					return "whiteboard"
				default:
					return "note"
				}
			}(), target.ID)
			return
		}
		a.CloseHidden()
	}

	if a.route == RouteSettings {
		a.CloseSettings()
	}
	a.closeAllMenus()

	if a.split.open && a.split.target.Equal(target) {
		a.split.focused = true
		if target.Kind == state.NavNote {
			a.ensureSplitNoteLoaded(target.ID, false)
		}
		a.st.Invalidate()
		return
	}

	_ = a.FlushSplitView()
	if a.split.open && a.split.target.Kind == state.NavPDF {
		a.closeMainPDFView()
	}
	if a.split.ratio <= 0 {
		a.split.ratio = defaultSplitRatio
	} else {
		a.split.ratio = clampSplitRatio(a.split.ratio)
	}
	a.split.open = true
	a.split.target = target
	a.split.focused = true
	a.split.colViewID = ""
	a.split.colScroll = ui.ScrollState{}
	a.split.pdfFilename = ""
	a.split.pdfPages = 0

	if target.Kind == state.NavNote {
		a.ensureSplitNoteLoaded(target.ID, true)
	} else {
		a.clearSplitNoteBuffers()
	}
	a.st.Invalidate()
}

// ToggleSplitView toggles the right-hand Split View pane open or closed.
// When opening without a previous target, it picks a sensible workspace companion item
// (recent visible note/board/collection, or the currently active document).
func (a *App) ToggleSplitView() {
	if a == nil || a.st == nil {
		return
	}
	if a.split.open {
		a.CloseSplitView()
		return
	}
	cand := a.pickDefaultSplitTarget()
	if cand.Kind == "" || cand.ID == "" {
		a.ToastInfo("Split View", "Create or open a note, collection, or canvas first")
		return
	}
	a.OpenSplitTarget(cand)
}

func (a *App) pickDefaultSplitTarget() state.NavTarget {
	if a == nil || a.st == nil {
		return state.NavTarget{}
	}
	cur := a.st.History().Current()
	prefs := a.st.Prefs()
	snap := a.st.Snapshot()

	// 1. Prefer most recent distinct visible item from RecentNoteIDs.
	for _, raw := range prefs.RecentNoteIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if colID, ok := strings.CutPrefix(id, "col:"); ok {
			if db, found := a.st.FindDatabase(colID); found && isVisibleCollection(db) {
				t := state.NavTarget{Kind: state.NavDatabase, ID: db.ID}
				if !t.Equal(cur) {
					return t
				}
			}
			continue
		}
		if wbID, ok := strings.CutPrefix(id, "wb:"); ok {
			if wb, found := a.st.FindWhiteboard(wbID); found && wb.DeletedAt == nil && !wb.IsEmbedded {
				t := state.NavTarget{Kind: state.NavWhiteboard, ID: wb.ID}
				if !t.Equal(cur) {
					return t
				}
			}
			continue
		}
		nid := strings.TrimPrefix(id, "note:")
		if n, found := a.st.FindNote(nid); found && n.DeletedAt == nil {
			t := state.NavTarget{Kind: state.NavNote, ID: n.ID}
			if !t.Equal(cur) {
				return t
			}
		}
	}

	// 2. Any distinct visible standalone note in the workspace.
	for _, n := range snap.Notes {
		if n.DeletedAt == nil && (n.DatabaseID == nil || *n.DatabaseID == "") {
			t := state.NavTarget{Kind: state.NavNote, ID: n.ID}
			if !t.Equal(cur) {
				return t
			}
		}
	}

	// 3. Fall back to duplicating the currently open document/collection/board side-by-side.
	switch cur.Kind {
	case state.NavNote, state.NavDatabase, state.NavWhiteboard:
		if strings.TrimSpace(cur.ID) != "" {
			return cur
		}
	}
	for _, n := range snap.Notes {
		if n.DeletedAt == nil {
			return state.NavTarget{Kind: state.NavNote, ID: n.ID}
		}
	}
	for _, db := range snap.Databases {
		if isVisibleCollection(db) {
			return state.NavTarget{Kind: state.NavDatabase, ID: db.ID}
		}
	}
	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt == nil && !wb.IsEmbedded {
			return state.NavTarget{Kind: state.NavWhiteboard, ID: wb.ID}
		}
	}
	return state.NavTarget{}
}

// SwapSplitPanes swaps the primary route target with the right-hand Split View target.
func (a *App) SwapSplitPanes() {
	if a == nil || a.st == nil || !a.split.open || a.split.target.Kind == "" || a.split.target.ID == "" || a.split.target.Kind == state.NavPDF {
		return
	}
	_ = a.FlushSplitView()
	a.flushActiveWork()

	primary := a.st.History().Current()
	secondary := a.split.target

	a.NavigateTo(secondary)
	switch primary.Kind {
	case state.NavNote, state.NavDatabase, state.NavWhiteboard:
		if strings.TrimSpace(primary.ID) != "" {
			a.OpenSplitTarget(primary)
			a.split.focused = false
			return
		}
	}
	// If primary wasn't a document/collection/board (e.g. Home or Graph), close split cleanly after promoting secondary.
	a.CloseSplitView()
}

// PromoteSplitToFullView promotes the secondary Split View target to the full primary view and closes Split View.
func (a *App) PromoteSplitToFullView() {
	if a == nil || !a.split.open || a.split.target.Kind == "" || a.split.target.ID == "" || a.split.target.Kind == state.NavPDF {
		return
	}
	target := a.split.target
	a.CloseSplitView()
	a.NavigateTo(target)
}

// CloseSplitView flushes any pending secondary pane edits and closes Split View.
func (a *App) CloseSplitView() {
	if a == nil {
		return
	}
	if a.wbPres.active && a.wbPres.fromSplitPane {
		a.exitWhiteboardPresentationChromeIfActive()
	}
	_ = a.FlushSplitView()
	a.resetSplitStateOnly()
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) clearSplitNoteBuffers() {
	a.mu.Lock()
	if a.split.noteSaveTimer != nil {
		a.split.noteSaveTimer.Stop()
		a.split.noteSaveTimer = nil
	}
	a.split.noteSaveDue = false
	a.split.noteSaveTimerGen++
	a.split.noteID = ""
	a.split.note = nil
	a.split.noteLoadErr = ""
	a.split.noteLoadFailedID = ""
	a.split.noteTitle = ""
	a.split.noteLastSavedTitle = ""
	a.split.noteLastSavedJSON = nil
	a.split.noteDirty = false
	a.mu.Unlock()
}

func (a *App) resetSplitStateOnly() {
	if a.wbPres.active && a.wbPres.fromSplitPane {
		a.exitWhiteboardPresentationChromeIfActive()
	}
	wasPDF := a.split.open && a.split.target.Kind == state.NavPDF
	a.clearSplitNoteBuffers()
	a.split.open = false
	a.split.target = state.NavTarget{}
	a.split.ratio = defaultSplitRatio
	a.split.focused = false
	a.split.resizing = false
	a.split.wbHandle = nil
	a.split.colViewID = ""
	a.split.colScroll = ui.ScrollState{}
	a.split.pdfFilename = ""
	a.split.pdfPages = 0
	if wasPDF {
		a.closeMainPDFView()
	}
}

func (a *App) enforceSplitHiddenGuards() {
	if a == nil || !a.split.open || a.route == RouteHidden || a.st == nil {
		return
	}
	hidden := false
	switch a.split.target.Kind {
	case state.NavNote:
		_, hidden = a.st.FindHiddenNote(a.split.target.ID)
	case state.NavDatabase:
		_, hidden = a.st.FindHiddenDatabase(a.split.target.ID)
	case state.NavWhiteboard:
		_, hidden = a.st.FindHiddenWhiteboard(a.split.target.ID)
	}
	if hidden {
		a.resetSplitStateOnly()
	}
}

func (a *App) ensureSplitNoteLoaded(noteID string, force bool) {
	id := strings.TrimSpace(noteID)
	if id == "" || a.st == nil {
		return
	}
	if !force && a.split.noteID == id && a.split.note != nil {
		return
	}
	if !force && a.split.noteLoadFailedID == id && a.split.noteLoadErr != "" {
		return
	}

	// If the exact same NoteID is currently open in the primary pane, mirror its live buffer
	// so both panes start at identical content and version!
	a.mu.Lock()
	sameAsActive := a.activeNoteID == id && a.activeNote != nil
	var mirrored *noteops.NoteDetail
	var mirroredTitle string
	if sameAsActive {
		cp := *a.activeNote
		if a.noteEditor != nil && a.noteDirty {
			if live := a.noteEditor.GetDocumentJSON(); len(live) > 0 {
				cp.ContentJSON = append(json.RawMessage(nil), live...)
			}
		}
		mirrored = &cp
		mirroredTitle = a.noteTitle
	}
	a.mu.Unlock()

	detail := mirrored
	title := mirroredTitle
	if detail == nil {
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		loaded, err := ops.GetNoteSkipMarkdown(context.Background(), id)
		if err != nil {
			a.mu.Lock()
			a.split.noteID = ""
			a.split.note = nil
			if errors.Is(err, noteops.ErrNotFound) {
				a.split.noteLoadErr = ""
				a.split.noteLoadFailedID = ""
				a.mu.Unlock()
			} else {
				alreadyReported := a.split.noteLoadFailedID == id && a.split.noteLoadErr == err.Error()
				a.split.noteLoadErr = err.Error()
				a.split.noteLoadFailedID = id
				a.mu.Unlock()
				if !alreadyReported {
					a.ToastError("Failed to load note", err.Error())
				}
			}
			return
		}
		if loaded == nil {
			return
		}
		detail = loaded
		title = loaded.Title
	}

	a.mu.Lock()
	if a.split.noteSaveTimer != nil {
		a.split.noteSaveTimer.Stop()
		a.split.noteSaveTimer = nil
	}
	a.split.noteSaveDue = false
	a.split.noteSaveTimerGen++
	a.split.noteID = detail.ID
	a.split.note = detail
	a.split.noteLoadErr = ""
	a.split.noteLoadFailedID = ""
	a.split.noteTitle = title
	a.split.noteLastSavedTitle = detail.Title
	a.split.noteLastSavedJSON = append(json.RawMessage(nil), detail.ContentJSON...)
	a.split.noteDirty = false
	a.split.noteExtVer++
	a.mu.Unlock()

	ed := a.ensureSplitNoteEditor()
	ed.SetDocument(detail.ID, detail.ContentJSON)
}

func (a *App) markSplitNoteDirty(noteID string) {
	if a == nil || noteID == "" {
		return
	}
	a.mu.Lock()
	if a.split.noteID != noteID {
		a.mu.Unlock()
		return
	}
	a.split.noteDirty = true
	if a.split.noteSaveTimer != nil {
		a.split.noteSaveTimer.Stop()
	}
	a.split.noteSaveTimerGen++
	gen := a.split.noteSaveTimerGen
	a.split.noteSaveTimer = time.AfterFunc(splitAutosaveDelay, func() {
		a.mu.Lock()
		if a.closed || a.split.noteID != noteID || a.split.noteSaveTimerGen != gen {
			a.mu.Unlock()
			return
		}
		a.split.noteSaveDue = true
		a.mu.Unlock()
		if a.st != nil {
			a.st.Invalidate()
		}
	})
	samePrimary := a.activeNoteID == noteID && a.activeNote != nil
	a.mu.Unlock()

	// Same-note live sync: push live JSON from split.noteEditor into primary noteEditor immediately
	// so editing the right pane mirrors to the left pane and prevents stale primary overwrites.
	if samePrimary && a.split.noteEditor != nil {
		liveJSON := a.split.noteEditor.GetDocumentJSON()
		if len(liveJSON) > 0 {
			a.syncPrimaryEditorFromSplit(noteID, a.split.noteTitle, liveJSON, false)
		}
	}
}

func (a *App) syncPrimaryEditorFromSplit(noteID, title string, contentJSON json.RawMessage, persisted bool) {
	a.mu.Lock()
	if a.activeNoteID != noteID || a.activeNote == nil {
		a.mu.Unlock()
		return
	}
	cpJSON := append(json.RawMessage(nil), contentJSON...)
	a.activeNote.Title = title
	a.activeNote.ContentJSON = cpJSON
	a.noteTitle = title
	if persisted {
		if a.noteSaveTimer != nil {
			a.noteSaveTimer.Stop()
			a.noteSaveTimer = nil
		}
		a.noteSaveDue = false
		a.noteDirty = false
		a.notePendingFromEditor = false
		a.noteLastSavedTitle = title
		a.noteLastSavedJSON = cpJSON
		a.noteLastSavedVer++
	}
	a.noteExtVer++
	a.mu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

// syncSplitEditorFromPrimary mirrors live edits or saves from the primary Note pane into Split View
// whenever both panes display the exact same NoteID.
func (a *App) syncSplitEditorFromPrimary(noteID, title string, contentJSON json.RawMessage, persisted bool) {
	if a == nil || !a.split.open || noteID == "" {
		return
	}
	a.mu.Lock()
	if a.split.noteID != noteID || a.split.note == nil {
		a.mu.Unlock()
		return
	}
	cpJSON := append(json.RawMessage(nil), contentJSON...)
	a.split.note.Title = title
	a.split.note.ContentJSON = cpJSON
	a.split.noteTitle = title
	if persisted {
		if a.split.noteSaveTimer != nil {
			a.split.noteSaveTimer.Stop()
			a.split.noteSaveTimer = nil
		}
		a.split.noteSaveDue = false
		a.split.noteDirty = false
		a.split.noteLastSavedTitle = title
		a.split.noteLastSavedJSON = cpJSON
	}
	a.split.noteExtVer++
	a.mu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) drainDueSplitNoteAutosave() {
	if a == nil {
		return
	}
	a.mu.Lock()
	due := a.split.noteSaveDue
	a.split.noteSaveDue = false
	a.mu.Unlock()
	if due {
		_ = a.flushSplitNote()
	}
}

func (a *App) flushSplitNote() error {
	if a == nil || a.st == nil {
		return nil
	}
	a.mu.Lock()
	if a.split.noteSaveTimer != nil {
		a.split.noteSaveTimer.Stop()
		a.split.noteSaveTimer = nil
	}
	a.split.noteSaveDue = false
	a.split.noteSaveTimerGen++
	noteID := a.split.noteID
	detail := a.split.note
	title := a.split.noteTitle
	lastTitle := a.split.noteLastSavedTitle
	lastJSON := append(json.RawMessage(nil), a.split.noteLastSavedJSON...)
	dirty := a.split.noteDirty
	a.mu.Unlock()

	if noteID == "" || detail == nil {
		return nil
	}
	if a.split.noteEditor != nil {
		a.split.noteEditor.Flush()
	}

	var curJSON json.RawMessage
	if a.split.noteEditor != nil {
		curJSON = a.split.noteEditor.GetDocumentJSON()
	}
	if len(curJSON) == 0 {
		curJSON = detail.ContentJSON
	}
	titleChanged := title != lastTitle
	bodyChanged := dirty && !bytes.Equal(curJSON, lastJSON)
	if !titleChanged && !bodyChanged {
		a.mu.Lock()
		if a.split.noteID == noteID {
			a.split.noteDirty = false
		}
		a.mu.Unlock()
		return nil
	}

	ops := a.st.NoteOps()
	if ops == nil {
		return nil
	}
	in := noteops.UpdateNoteInput{
		Title: &title,
	}
	if len(curJSON) > 0 {
		rawCopy := append(json.RawMessage(nil), curJSON...)
		in.ContentJSON = &rawCopy
	}
	updated, err := ops.UpdateNote(context.Background(), noteID, in)
	if err != nil {
		a.ToastError("Save failed", err.Error())
		return err
	}

	savedJSON := curJSON
	savedTitle := title
	if updated != nil {
		savedTitle = updated.Title
		if len(updated.ContentJSON) > 0 {
			savedJSON = updated.ContentJSON
		}
		a.noteDetailCache.put(updated, false)
	}

	a.mu.Lock()
	if a.split.noteID == noteID && a.split.note != nil {
		a.split.note.Title = savedTitle
		a.split.note.ContentJSON = append(json.RawMessage(nil), savedJSON...)
		a.split.noteLastSavedTitle = savedTitle
		a.split.noteLastSavedJSON = append(json.RawMessage(nil), savedJSON...)
		a.split.noteDirty = false
	}
	a.mu.Unlock()

	a.syncPrimaryEditorFromSplit(noteID, savedTitle, savedJSON, true)
	_ = a.st.Refresh(context.Background())
	return nil
}

// FlushSplitView synchronously flushes pending edits in the secondary Split View pane.
func (a *App) FlushSplitView() error {
	if a == nil {
		return nil
	}
	var firstErr error
	if err := a.flushSplitNote(); err != nil {
		firstErr = err
	}
	if a.split.wbHandle != nil {
		if err := a.split.wbHandle.FlushSave(); err != nil {
			a.ToastError("Save failed", err.Error())
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func (a *App) resolveSplitCollectionViewID(snap state.WorkspaceSnapshot, dbID, rawViewRef string) string {
	viewRef := strings.TrimSpace(rawViewRef)
	if viewRef == "" {
		return ""
	}
	low := strings.ToLower(viewRef)
	views := a.workspaceIdx(snap).ensureDBIndex(snap, dbID).views
	for _, v := range views {
		if strings.EqualFold(v.ID, viewRef) || strings.ToLower(strings.TrimSpace(v.Name)) == low || strings.ToLower(strings.TrimSpace(v.ViewType)) == low {
			return v.ID
		}
	}
	return ""
}

func (a *App) splitHeaderMeta(snap state.WorkspaceSnapshot) (iconName, title string) {
	_ = snap
	switch a.split.target.Kind {
	case state.NavDatabase:
		iconName = "layers"
		if db, ok := a.st.FindDatabase(a.split.target.ID); ok {
			title = collectionDisplayTitle(db)
		} else {
			title = "Untitled Collection"
		}
	case state.NavWhiteboard:
		iconName = "shapes"
		if wb, ok := a.st.FindWhiteboard(a.split.target.ID); ok {
			title = whiteboardDisplayTitle(wb.Title)
		} else {
			title = "Untitled Canvas"
		}
	case state.NavPDF:
		iconName = "file-text"
		name := strings.TrimSpace(a.split.pdfFilename)
		if name == "" {
			name = "PDF preview"
		}
		if a.split.pdfPages == 1 {
			title = name + " · 1 page"
		} else if a.split.pdfPages > 1 {
			title = fmt.Sprintf("%s · %d pages", name, a.split.pdfPages)
		} else {
			title = name
		}
	default:
		iconName = "file-text"
		title = noteDisplayTitle(a.split.noteTitle, "")
		if a.split.note != nil {
			title = noteDisplayTitle(a.split.noteTitle, a.split.note.Excerpt)
		} else if n, ok := a.st.FindNote(a.split.target.ID); ok {
			title = noteDisplayTitle(n.Title, n.Excerpt)
		}
	}
	return iconName, title
}

func (a *App) renderSplitWorkspaceStage(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	renderPrimary func(),
) {
	if a.isWhiteboardPresentationActive() {
		// Temporarily hide Split View visual chrome during Frame Presentation Mode while
		// preserving Split View state so ExitPresentation restores it seamlessly.
		if a.wbPres.fromSplitPane && a.IsSplitOpen() && a.split.target.Kind == state.NavWhiteboard {
			ui.Box(c.Key("mote-split-presentation-stage")).Fill().Clip().Children(func() {
				a.renderSplitWhiteboardBody(c, snap)
			})
			return
		}
		renderPrimary()
		return
	}

	if !a.IsSplitOpen() || a.route == RouteSettings || a.route == RouteHidden {
		renderPrimary()
		return
	}

	if a.split.target.Kind == state.NavNote && a.split.target.ID != "" && a.split.noteID != a.split.target.ID {
		a.ensureSplitNoteLoaded(a.split.target.ID, false)
	}

	container := ui.Row(c.Key("mote-split-container")).Fill().AlignItems(ui.Stretch)
	totalW := container.Bounds().W
	if totalW <= 0 {
		winW, _ := c.Size()
		sbW := float32(0)
		if !prefs.SidebarCollapsed && !a.focusMode {
			sbW = a.sidebarWidth + 10
		}
		totalW = max(600, winW-sbW)
	}
	ratio := clampSplitRatio(a.split.ratio)
	const dividerHitW float32 = 6
	leftW := max(220, (totalW-dividerHitW)*ratio)

	container.Children(func() {
		// 1. Primary (Left) Pane
		leftPane := ui.Box(c.Key("mote-split-primary")).
			Width(leftW).
			Shrink(0).
			FillHeight().
			Clip().
			HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && a.split.focused {
					a.split.focused = false
				}
				return false
			})
		leftPane.Children(renderPrimary)

		// 2. Draggable Vertical Divider (clamped [0.32, 0.68])
		div := ui.Box(c.Key("mote-split-divider")).
			Width(dividerHitW).
			Shrink(0).
			FillHeight().
			Center().
			Cursor(ui.CursorResizeEW)
		// Snapshot bounds during the build pass (inFrame == true); HandleInput runs
		// outside inFrame where ui.Element handles have expired in mygo v0.11.
		divBounds := div.Bounds()
		div.HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown:
				a.split.resizing = true
				a.split.resizeStartX = divBounds.X + ev.X
				a.split.resizeStartRatio = clampSplitRatio(a.split.ratio)
				return true
			case ui.InputPointerMove:
				if a.split.resizing && totalW > 200 {
					curX := divBounds.X + ev.X
					deltaRatio := (curX - a.split.resizeStartX) / max(1, totalW-dividerHitW)
					a.split.ratio = clampSplitRatio(a.split.resizeStartRatio + deltaRatio)
					return true
				}
			case ui.InputPointerUp:
				if a.split.resizing {
					a.split.resizing = false
					return true
				}
			}
			return false
		})
		divHovered := div.Hovered() || a.split.resizing
		div.Children(func() {
			lineCol := design.ColorSurfaceRim()
			lineW := float32(0.75)
			if divHovered {
				lineCol = design.ColorBrandAccent()
				lineW = 2
			}
			ui.Box(c).Width(lineW).FillHeight().Background(lineCol)
		})

		// 3. Secondary (Right) Split Pane
		isFullBleedPDF := a.split.target.Kind == state.NavPDF
		rightPaneW := max(220, totalW-leftW-dividerHitW)
		rightPane := ui.Column(c.Key("mote-split-secondary")).
			Grow(1).
			Shrink(1).
			MinWidth(220).
			FillHeight().
			Clip().
			HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && !a.split.focused {
					a.split.focused = true
				}
				return false
			})
		if !isFullBleedPDF {
			rightPane.Padding(HeaderH+11, 0, 0, 0)
		}
		rightPane.Children(func() {
			if !isFullBleedPDF {
				a.renderSplitSecondaryHeader(c, snap)
			}
			ui.Box(c.Key("mote-split-secondary-body")).Grow(1).Shrink(1).MinHeight(0).FillWidth().Clip().Children(func() {
				switch a.split.target.Kind {
				case state.NavNote:
					a.renderSplitNoteBody(c, snap, prefs, rightPaneW)
				case state.NavWhiteboard:
					a.renderSplitWhiteboardBody(c, snap)
				case state.NavDatabase:
					a.renderSplitCollectionBody(c, snap)
				case state.NavPDF:
					a.renderSplitPDFBody(c, rightPaneW)
				}
			})
		})
	})
}

func (a *App) renderSplitSecondaryHeader(c *ui.Context, snap state.WorkspaceSnapshot) {
	iconName, title := a.splitHeaderMeta(snap)

	hdr := ui.Row(c.Key("split-pane-header")).
		FillWidth().
		Height(36).
		Padding(0, 12, 0, 14).
		BorderWidth(0, 0, 0.5, 0).
		BorderColor(design.ColorSurfaceRim()).
		AlignItems(ui.Center).
		Gap(8).
		Shrink(0)
	hdr.Children(func() {
		iconCol := design.ColorMutedForeground()
		if a.split.focused {
			iconCol = design.ColorBrandAccent()
		}
		design.Icon(c, iconName, 14, iconCol)
		ui.Text(c, truncateRunes(title, 44)).
			SingleLine().
			Grow(1).
			Shrink(1).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(12.5).
			FontWeight(600).
			TextColor(design.ColorForeground())

		// Fixed 26×26 action slots guarantee 0pt hover reflow.
		if a.split.target.Kind == state.NavPDF {
			sha := a.split.target.ID
			pdfName := a.split.pdfFilename
			openExtBtn := design.GhostButton("split-pdf-open-ext").
				Size(design.ButtonXs).
				Width(26).Height(26).
				Icon("external-link").
				OnClick(func() {
					_ = a.openAttachmentForEditor(sha, pdfName, "application/pdf", editor.AttachmentActionOpen)
				}).
				Render(c).
				Label("Open externally")
			design.TooltipBelow(c, openExtBtn, "Open Externally")

			revealBtn := design.GhostButton("split-pdf-reveal").
				Size(design.ButtonXs).
				Width(26).Height(26).
				Icon("folder-open").
				OnClick(func() {
					_ = a.openAttachmentForEditor(sha, pdfName, "application/pdf", editor.AttachmentActionReveal)
				}).
				Render(c).
				Label("Reveal")
			design.TooltipBelow(c, revealBtn, "Reveal in Finder")
		} else {
			swapBtn := design.GhostButton("split-pane-swap").
				Size(design.ButtonXs).
				Width(26).Height(26).
				Icon("arrow-left").
				OnClick(func() { a.SwapSplitPanes() }).
				Render(c).
				Label("Swap split panes")
			design.TooltipBelow(c, swapBtn, "Swap Split Panes")

			expandBtn := design.GhostButton("split-pane-expand").
				Size(design.ButtonXs).
				Width(26).Height(26).
				Icon("expand").
				OnClick(func() { a.PromoteSplitToFullView() }).
				Render(c).
				Label("Expand split pane to full view")
			design.TooltipBelow(c, expandBtn, "Open in Full View")
		}

		closeBtn := design.GhostButton("split-pane-close").
			Size(design.ButtonXs).
			Width(26).Height(26).
			Icon("x").
			OnClick(func() { a.CloseSplitView() }).
			Render(c).
			Label("Close split view")
		design.TooltipBelow(c, closeBtn, "Close Split View ("+design.FormatShortcut("⌘⌥\\")+")")
	})
}

func (a *App) renderSplitPDFBody(c *ui.Context, paneW float32) {
	sha := strings.TrimSpace(a.split.target.ID)
	name := strings.TrimSpace(a.split.pdfFilename)
	if name == "" {
		name = "PDF document"
	}
	pageSuffix := ""
	if a.split.pdfPages == 1 {
		pageSuffix = " · 1 page"
	} else if a.split.pdfPages > 1 {
		pageSuffix = fmt.Sprintf(" · %d pages", a.split.pdfPages)
	}

	a.mainMediaMu.RLock()
	renderFn := a.mainMediaPreview.RenderPDFView
	a.mainMediaMu.RUnlock()

	scrollEdgeBg := design.ColorSurfaceIslandCanvas()
	if !design.UseLiquidGlass(c) {
		scrollEdgeBg = design.ColorSurfaceCanvas()
	}

	// Keep the stage transparent over Mote's continuous glass mesh / paper backdrop so the
	// right-hand PDF pane shares the exact same calm surface palette as the left-hand document.
	ui.Box(c.Key("split-pdf-stage-" + sha)).
		Fill().
		Background(ui.Transparent).
		Clip().
		Children(func() {
			rendered := sha != "" && renderFn != nil && renderFn(c, sha)
			if !rendered {
				ui.Column(c.Key("split-pdf-fallback")).Fill().Center().Padding(24).Gap(10).Children(func() {
					design.Icon(c, "file-text", 24, design.ColorMutedForeground())
					ui.Text(c, name).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextSM).
						FontWeight(500).
						TextColor(design.ColorForeground())
					design.OutlineButton("split-pdf-fallback-open").
						Size(design.ButtonSm).
						Icon("external-link").
						Label("Open externally").
						OnClick(func() {
							_ = a.openAttachmentForEditor(sha, name, "application/pdf", editor.AttachmentActionOpen)
						}).
						Render(c)
				})
			}

			// Whisper-soft top Tahoe scroll-edge veil matching mote-topbar-scroll-edge.
			topEdge := ui.Box(c.Key("split-pdf-top-edge")).
				Absolute().Top(0).Left(0).Right(0).
				Height(HeaderH + 20).
				PassThrough().
				ZIndex(3)
			design.ApplyScrollEdge(c, topEdge, false, false, scrollEdgeBg)

			// Bottom-centered Tahoe Liquid Glass HUD capsule (matching Canvas & Presentation Mode
			// floating docks) so the topbar remains calm and Page 1 aligns unobstructed with the document.
			maxPillW := max(180, paneW-32)
			ui.Row(c.Key("split-pdf-hud-host")).
				Absolute().
				Bottom(16).
				Left(16).
				Right(16).
				Justify(ui.Center).
				AlignItems(ui.Center).
				PassThrough().
				ZIndex(5).
				Children(func() {
					pill := ui.Row(c.Key("split-pdf-floating-pill")).
						Height(34).
						MaxWidth(maxPillW).
						Padding(0, 4, 0, 12).
						AlignItems(ui.Center).
						Gap(2)
					if theme.Dark() {
						// PDF pages remain bright white even in Dark mode; deepen the dark glass tint
						// behind the Liquid Glass lens so light text/icons stay AA-legible over white paper.
						pill.Background(theme.RGBF(15, 22, 38, 0.84))
						design.ApplyGlassPillRim(pill, 0.9, design.UseLiquidGlass(c))
						design.ApplyShadows(pill, design.ShadowGlassPill())
						pill.Radius(design.RadiusPill)
					} else {
						design.ApplyLiquidGlass(c, pill, design.GlassPill, design.RadiusPill)
					}
					pill.Children(func() {
						design.InRaised(func() {
							design.Icon(c, "file-text", 13.5, design.ColorBrandAccent())
							ui.Box(c).Width(4).Shrink(0)
							ui.Text(c, truncateRunes(name, 38)).
								SingleLine().
								Shrink(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(12).
								FontWeight(500).
								TextColor(design.ColorForeground())
							if pageSuffix != "" {
								ui.Text(c, pageSuffix).
									SingleLine().
									Shrink(0).
									Font(theme.UIFamily()).
									FontSize(11.5).
									FontWeight(400).
									TextColor(design.ColorMutedForeground())
							}

							ui.Box(c).Width(5).Shrink(0)
							ui.Box(c).Width(0.5).Height(14).Background(design.ColorSurfaceRim()).Shrink(0)
							ui.Box(c).Width(3).Shrink(0)

							btnR := design.RadiusPill
							design.GhostButton("split-pdf-open-ext").
								Size(design.ButtonXs).
								Width(26).Height(26).Radius(btnR).
								Icon("external-link").
								Tooltip("Open Externally").
								OnClick(func() {
									_ = a.openAttachmentForEditor(sha, name, "application/pdf", editor.AttachmentActionOpen)
								}).
								Render(c).
								Label("Open externally")

							design.GhostButton("split-pdf-reveal").
								Size(design.ButtonXs).
								Width(26).Height(26).Radius(btnR).
								Icon("folder-open").
								Tooltip("Reveal in Finder").
								OnClick(func() {
									_ = a.openAttachmentForEditor(sha, name, "application/pdf", editor.AttachmentActionReveal)
								}).
								Render(c).
								Label("Reveal")

							design.GhostButton("split-pane-close").
								Size(design.ButtonXs).
								Width(26).Height(26).Radius(btnR).
								Icon("x").
								Tooltip("Close Split View (" + design.FormatShortcut("⌘⌥\\") + ")").
								OnClick(func() { a.CloseSplitView() }).
								Render(c).
								Label("Close split view")
						})
					})
				})
		})
}

func (a *App) renderSplitNoteBody(c *ui.Context, _ state.WorkspaceSnapshot, prefs state.UIPrefs, paneW float32) {
	a.mu.Lock()
	note := a.split.note
	loadedID := a.split.noteID
	loadErr := a.split.noteLoadErr
	loadFailedID := a.split.noteLoadFailedID
	a.mu.Unlock()

	if note == nil || loadedID != a.split.target.ID {
		if loadErr != "" && loadFailedID == a.split.target.ID {
			ui.Column(c.Key("split-note-load-err")).Fill().Center().Padding(24).Gap(8).Children(func() {
				design.Icon(c, "circle-alert", 24, design.ColorDestructive())
				ui.Text(c, "Failed to load note").
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FontWeight(500).
					TextColor(design.ColorForeground())
				ui.Text(c, loadErr).
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
				design.OutlineButton("split-note-retry-load").
					Size(design.ButtonSm).
					Icon("rotate-ccw").
					Label("Retry").
					OnClick(func() {
						a.ensureSplitNoteLoaded(a.split.target.ID, true)
						if a.st != nil {
							a.st.Invalidate()
						}
					}).
					Render(c)
			})
			return
		}
		ui.Column(c).Fill().Center().Gap(8).Children(func() {
			design.Icon(c, "file-text", 24, design.ColorMutedForeground())
			ui.Text(c, "Note not found").
				Font(theme.UIFamily()).
				FontSize(design.TextSM).
				TextColor(design.ColorMutedForeground())
		})
		return
	}

	pageWidth := prefs.PageWidthForNote(note.ID)
	colMaxW := NoteStandardMaxW
	if pageWidth == state.PageWidthWide {
		colMaxW = NoteWideMaxW
	}
	if paneW > 120 && colMaxW > paneW-48 {
		colMaxW = max(240, paneW-48)
	}

	renderSplitHeader := func(hc *ui.Context) {
		ui.Column(hc.Key("split-note-title-wrap-"+note.ID)).
			FillWidth().
			AlignItems(ui.Center).
			Padding(18, 0, 6, 0).
			Children(func() {
				col := ui.Column(hc).
					FillWidth().
					Padding(0, editor.EditorTopHandleGutterWidth).
					MaxWidth(colMaxW + 2*editor.EditorTopHandleGutterWidth)
				col.Children(func() {
					prevTitle := a.split.noteTitle
					inp := ui.TextInputBase(hc.Key("split-note-title-"+note.ID), &a.split.noteTitle).
						Label("Split document title").
						FillWidth().
						Font(theme.UIFamily()).
						FontSize(24).
						FontWeight(700).
						TextColor(design.ColorForeground()).
						Placeholder("Untitled").
						PlaceholderColor(design.ColorFieldPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false).
						OnSubmit(func() {
							if a.split.noteEditor != nil {
								focusEditorStart(a.split.noteEditor)
							}
						})
					if inp.Focused() {
						a.split.focused = true
					}
					if a.split.noteTitle != prevTitle {
						a.markSplitNoteDirty(note.ID)
						if a.activeNoteID == note.ID && a.activeNote != nil {
							var liveJSON json.RawMessage
							if a.split.noteEditor != nil {
								liveJSON = a.split.noteEditor.GetDocumentJSON()
							}
							if len(liveJSON) == 0 {
								liveJSON = note.ContentJSON
							}
							a.syncPrimaryEditorFromSplit(note.ID, a.split.noteTitle, liveJSON, false)
						}
					}
				})
			})
	}

	pendingHeading, pendingBlk := a.consumePendingSplitScroll()
	ed := a.ensureSplitNoteEditor()
	ed.Render(c, contracts.BlockEditorProps{
		NoteID:          note.ID,
		InitialJSON:     note.ContentJSON,
		ExternalJSON:    note.ContentJSON,
		ExternalVersion: a.split.noteExtVer,
		Compact:         false,
		ReadOnly:        false,
		ShowTOC:         false,
		Placeholder:     "Press '/' for commands, or start writing…",
		ScrollToHeading: pendingHeading,
		PageWidth:       pageWidth,
		PaperWidth:      int(colMaxW),
		ViewportWidth:   max(320, paneW),
		Renderer:        a.renderer,
		Header:          renderSplitHeader,
		OnFocusChange: func(focused bool) {
			if focused {
				a.split.focused = true
			}
		},
		OnToastUndo: func(msg, undoLabel string, undo func()) {
			a.showToastUndo(msg, undoLabel, undo)
		},
		OnDirty: func() {
			a.markSplitNoteDirty(note.ID)
		},
	})
	if pendingBlk != "" {
		ed.ScrollToCommentThread("", pendingBlk, false)
	}
}

func (a *App) renderSplitWhiteboardBody(c *ui.Context, snap state.WorkspaceSnapshot) {
	wbID := strings.TrimSpace(a.split.target.ID)
	if wbID == "" {
		return
	}
	if _, ok := a.st.FindWhiteboard(wbID); !ok {
		ui.Column(c).Fill().Center().Gap(8).Children(func() {
			design.Icon(c, "shapes", 24, design.ColorMutedForeground())
			ui.Text(c, "Canvas not found").
				Font(theme.UIFamily()).
				FontSize(design.TextSM).
				TextColor(design.ColorMutedForeground())
		})
		return
	}
	wb := a.ensureSplitWhiteboardHandle()
	wb.Render(c, contracts.WhiteboardProps{
		WhiteboardID: wbID,
		Embedded:     false,
		ReadOnly:     false,
		NotesVersion: snap.NotesVer,
	})
}

func (a *App) renderSplitCollectionBody(c *ui.Context, snap state.WorkspaceSnapshot) {
	db, found := a.findDatabaseForSnap(snap, a.split.target.ID)
	if !found {
		ui.Column(c).Fill().Center().Gap(8).Children(func() {
			design.Icon(c, "layers", 24, design.ColorMutedForeground())
			ui.Text(c, "Collection not found").
				Font(theme.UIFamily()).
				FontSize(design.TextSM).
				TextColor(design.ColorMutedForeground())
		})
		return
	}

	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, db.ID)
	views := dbIdx.views
	props := dbIdx.props
	sysProps := idx.dbSystemProps(db)
	lookup := newDBCellLookup(dbIdx)

	var activeView model.View
	if len(views) > 0 {
		activeView = views[0]
		for _, v := range views {
			if v.ID == a.split.colViewID {
				activeView = v
				break
			}
		}
		a.split.colViewID = activeView.ID
	} else {
		activeView = model.View{ID: "default-table", Name: "Table", ViewType: "table"}
	}

	filterCfg := idx.viewFilterConfig(activeView)
	sortRules := idx.viewSortRules(activeView)
	rows, _ := a.cachedViewSortedRowsWithVer(snap, idx, dbIdx, activeView, filterCfg, sortRules)
	visState := idx.viewVisibleState(activeView, sysProps, props)
	visProps := visState.visibleProps
	if len(visProps) > 3 {
		visProps = visProps[:3]
	}

	ui.Column(c.Key("split-col-root-" + db.ID)).Fill().Children(func() {
		// Compact view selector + "+ New" toolbar
		ui.Row(c.Key("split-col-toolbar-"+db.ID)).
			FillWidth().
			Height(38).
			Padding(0, 14).
			BorderWidth(0, 0, 0.5, 0).
			BorderColor(design.ColorSurfaceRim()).
			AlignItems(ui.Center).
			Gap(6).
			Shrink(0).
			Children(func() {
				for _, v := range views {
					vw := v
					isAct := vw.ID == activeView.ID
					vName := strings.TrimSpace(vw.Name)
					if vName == "" {
						vName = "View"
					}
					pill := ui.ButtonBase(c.Key("split-col-view-"+vw.ID)).
						Label(vName).
						Height(26).
						Padding(0, 9).
						Radius(design.RadiusPill).
						Row().
						AlignItems(ui.Center).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							a.split.colViewID = vw.ID
							a.st.Invalidate()
						})
					if isAct {
						pill.Background(design.ColorWashActive())
					} else if pill.Hovered() {
						pill.Background(design.ColorWashHover())
					}
					fg := design.ColorMutedForeground()
					if isAct {
						fg = design.ColorForeground()
					}
					pill.Children(func() {
						// Uniform FontWeight(500) guarantees 0pt horizontal width jitter across active tab switches.
						ui.Text(c, vName).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(fg)
					})
				}

				ui.Spacer(c)

				ui.Text(c, fmt.Sprintf("%d records", len(rows))).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(11).
					TextColor(design.ColorMutedForeground())

				design.OutlineButton("split-col-new-row-" + db.ID).
					Size(design.ButtonXs).
					Icon("plus").
					Label("New").
					OnClick(func() {
						a.createCollectionRecordFromView(db.ID, props, activeView, "", "")
					}).
					Render(c)
			})

		sc := ui.Scroll(c.Key("split-col-scroll-" + db.ID)).
			TrackScroll(&a.split.colScroll).
			Grow(1).Shrink(1).MinHeight(0).FillWidth()
		design.ApplyScrollbar(sc, 0)
		sc.Children(func() {
			if len(rows) == 0 {
				ui.Column(c).FillWidth().Padding(32, 16).Center().Gap(8).Children(func() {
					design.Icon(c, "layers", 22, design.ColorMutedForeground())
					ui.Text(c, "No records in this view").
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground())
				})
				return
			}
			ui.Column(c.Key("split-col-rows-"+db.ID)).FillWidth().Padding(6, 10).Gap(2).Children(func() {
				for _, rec := range rows {
					rowNote := rec
					title := noteDisplayTitle(rowNote.Title, rowNote.Excerpt)
					btn := ui.ButtonBase(c.Key("split-col-rec-"+rowNote.ID)).
						Label(title).
						FillWidth().
						MinHeight(34).
						Padding(6, 10).
						Radius(design.SurfaceRadiusControl()).
						Row().
						AlignItems(ui.Center).
						Gap(10).
						FocusRing(false).
						Cursor(ui.CursorPointer)
					if btn.Hovered() {
						btn.Background(design.ColorWashHover())
					}
					btn.OnClick(func() {
						if isSplitModifierClick(c, btn) {
							a.OpenNote(rowNote.ID)
							return
						}
						a.openCollectionSidePeek(rowNote.ID, false)
					})
					btn.Children(func() {
						design.Icon(c, "file-text", 13.5, design.ColorMutedForeground())
						ui.Text(c, title).
							SingleLine().
							Grow(1).
							Shrink(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(design.TextSM).
							TextColor(design.ColorForeground())
						for _, p := range visProps {
							cv, ok := lookup.get(rowNote.ID, p.ID, p.Type)
							if !ok || !cv.HasValue {
								continue
							}
							val := strings.TrimSpace(cv.DisplayText)
							if val == "" {
								val = strings.TrimSpace(cv.Text)
							}
							if val == "" {
								continue
							}
							ui.Text(c, truncateRunes(val, 18)).
								SingleLine().
								Shrink(0).
								Font(theme.UIFamily()).
								FontSize(11).
								TextColor(design.ColorMutedForeground())
						}
					})
				}
			})
		})
	})
}
