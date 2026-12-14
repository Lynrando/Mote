package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

const (
	pinnedNoteAutosaveDebounce         = 600 * time.Millisecond
	pinnedNoteHeaderH          float32 = 46
	pinnedNoteSavedToastTTL            = 2 * time.Second
	pinnedNoteFlushWaitTimeout         = 3 * time.Second
)

// PinnedNoteHooks links an independent PinnedNoteSession to its hosting floating OS window
// and the main Mote desktop shell.
type PinnedNoteHooks struct {
	IsAlwaysOnTop        func() bool
	ToggleAlwaysOnTop    func() bool
	SetWindowTitle       func(title string)
	OpenInMainWindow     func()
	CloseWindow          func()
	Invalidate           func()
	RenderHTMLBlock      func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool
	RenderHTMLBlockState func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
	OnPreviewPDF         func(sha256, filename string, pageCount int) bool
	RenderPDFView        func(c *ui.Context, sha256 string) bool
	OnClosePDFView       func()
	OnToggleAudio        func(sha256, filename string) bool
	OnSeekAudio          func(sha256 string, ratio float64)
	GetAudioState        func(sha256 string) contracts.InlineAudioState
}

// PinnedNoteSession owns the independent editor, title buffer, autosave timer, toaster,
// and real-time bidirectional workspace sync for a single floating desktop sticky note window.
type PinnedNoteSession struct {
	app     *App
	st      *state.AppState
	noteID  string
	hooks   PinnedNoteHooks
	editor  contracts.BlockEditorHandle
	toaster *design.Toaster

	mu                  sync.Mutex
	closed              bool
	unsubChanges        func()
	note                *noteops.NoteDetail
	trashed             bool
	missing             bool
	deletedWithUnsaved  bool
	deletedIsMissing    bool
	loadErr             string
	title               string
	lastSavedTitle      string
	lastSavedJSON       json.RawMessage
	pendingTitle        string
	pendingJSON         json.RawMessage
	savingTitle         string
	savingJSON          json.RawMessage
	dirty               bool
	pendingFromEditor   bool
	saveDue             bool
	saveTimerGen        uint64
	editSeq             uint64
	savedSeq            uint64
	inFlightSeq         uint64
	saving              bool
	savingCount         int
	saveDone            chan struct{}
	saveTimer           *time.Timer
	editorGate          editorAccessGate
	lastSavedAt         time.Time
	savedConfirmShow    bool
	savedConfirmUntil   time.Time
	extReloadNote       *noteops.NoteDetail
	extReloadTrashed    bool
	extReloadMissing    bool
	hasExtStateUpdate   bool
	lastWindowTitle     string
	changeWorkerStarted bool
	changeWorkerCancel  context.CancelFunc
	changeWorkerWake    chan struct{}
	changeWorkerWG      sync.WaitGroup
	changePendingSync   bool
	changePendingDelete bool
	changePendingUpsert bool
	changePendingSeq    uint64
	changeDoneSeq       uint64
	changeDoneCond      *sync.Cond

	// UI-thread rendering & focus state
	extVer                uint64
	lastReconciledSnapVer uint64
	focusTitle            bool
	focusBody             bool
	alwaysOnTopLocal      bool
}

// NewPinnedNoteSession creates an independent floating sticky note session for noteID.
// Each pinned note gets its own BlockEditor instance, autosave loop, and live event subscription.
func (a *App) NewPinnedNoteSession(noteID string, hooks PinnedNoteHooks) *PinnedNoteSession {
	id := strings.TrimSpace(noteID)
	s := &PinnedNoteSession{
		app:              a,
		st:               a.st,
		noteID:           id,
		hooks:            hooks,
		toaster:          design.NewToaster(),
		alwaysOnTopLocal: true,
	}
	s.editor = editor.New(s.buildEditorDeps())
	wireEditorDirectActions(
		s.editor,
		a.pickImageFileForEditor,
		a.openAttachmentForEditor,
		a.isBlobUnavailableForEditor,
		func(kind, title, detail string) {
			switch kind {
			case "error":
				t := design.NewToast(design.ToastError, title)
				if strings.TrimSpace(detail) != "" {
					t.Description(detail)
				}
				s.toaster.Show(t)
			case "success":
				t := design.NewToast(design.ToastSuccess, title)
				if strings.TrimSpace(detail) != "" {
					t.Description(detail)
				}
				s.toaster.Show(t)
			default:
				t := design.NewToast(design.ToastInfo, title)
				if strings.TrimSpace(detail) != "" {
					t.Description(detail)
				}
				s.toaster.Show(t)
			}
			s.invalidate()
		},
	)
	wireEditorAttachmentPicker(s.editor, a.pickAttachmentFileForEditor)
	s.loadInitial()
	if a.st != nil {
		s.unsubChanges = a.st.SubscribeChanges(s.onWorkspaceChangeEvent)
	}
	a.registerPinnedSession(s)
	return s
}

func (s *PinnedNoteSession) buildEditorDeps() contracts.BlockEditorDeps {
	deps := s.app.buildEditorDeps()
	deps.Invalidate = s.invalidate
	deps.RenderHTMLBlock = s.hooks.RenderHTMLBlock
	deps.RenderHTMLBlockState = s.hooks.RenderHTMLBlockState
	deps.OnPreviewPDF = s.hooks.OnPreviewPDF
	deps.IsPDFPreviewActive = nil
	deps.RenderPDFView = s.hooks.RenderPDFView
	deps.OnClosePDFView = s.hooks.OnClosePDFView
	deps.OnToggleAudio = s.hooks.OnToggleAudio
	deps.OnSeekAudio = s.hooks.OnSeekAudio
	deps.GetAudioState = s.hooks.GetAudioState
	deps.OnBlockDeleted = func(label string, undo func()) {
		if strings.TrimSpace(label) == "" {
			label = "block"
		}
		t := design.NewToast(design.ToastInfo, "Deleted "+label)
		if undo != nil {
			t.Action("Undo", undo)
		}
		s.toaster.Show(t)
		s.invalidate()
	}
	deps.OnOpenNoteLink = func(targetID, label, heading string) {
		s.Flush()
		s.app.handleOpenNoteLink(targetID, label, heading)
		if s.hooks.OpenInMainWindow != nil {
			s.hooks.OpenInMainWindow()
		}
	}
	deps.OnEditTags = func() {
		if s.hooks.OpenInMainWindow != nil {
			s.Flush()
			s.app.FocusPinnedNoteInMain(s.noteID)
			s.app.startNoteTagEditing(s.noteID)
			s.hooks.OpenInMainWindow()
			return
		}
		s.toaster.Show(design.NewToast(design.ToastInfo, "Open in main window to edit tags"))
		s.invalidate()
	}
	deps.OnOpenWhiteboardModal = func(wbID string) {
		if s.hooks.OpenInMainWindow != nil {
			s.Flush()
			s.app.openWhiteboardModal(wbID)
			s.hooks.OpenInMainWindow()
			return
		}
		s.toaster.Show(design.NewToast(design.ToastInfo, "Open in main window to edit canvas"))
		s.invalidate()
	}
	deps.OnOpenCollection = func(dbID string) {
		if s.hooks.OpenInMainWindow != nil {
			s.Flush()
			s.app.OpenCollection(dbID)
			s.hooks.OpenInMainWindow()
			return
		}
		s.toaster.Show(design.NewToast(design.ToastInfo, "Open in main window to view collection"))
		s.invalidate()
	}
	deps.OnCreateComment = nil
	deps.OnReplyComment = nil
	deps.OnEditCommentMessage = nil
	deps.OnResolveComment = nil
	deps.OnDeleteComment = nil
	deps.OnActiveCommentChange = nil
	return deps
}

func (s *PinnedNoteSession) loadInitial() {
	if s.noteID == "" || s.st == nil {
		s.mu.Lock()
		s.missing = true
		s.mu.Unlock()
		return
	}
	ops := s.st.NoteOps()
	if ops == nil {
		s.mu.Lock()
		s.missing = true
		s.mu.Unlock()
		return
	}
	detail, err := ops.GetNoteSkipMarkdown(context.Background(), s.noteID)
	if err != nil {
		s.mu.Lock()
		if errors.Is(err, noteops.ErrNotFound) {
			s.missing = true
			s.loadErr = ""
		} else {
			s.missing = true
			s.loadErr = err.Error()
		}
		s.mu.Unlock()
		return
	}
	if detail == nil {
		s.mu.Lock()
		s.missing = true
		s.loadErr = ""
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	s.missing = false
	s.loadErr = ""
	s.mu.Unlock()
	s.applyLoadedDetail(detail, true)
}

func (s *PinnedNoteSession) applyLoadedDetail(detail *noteops.NoteDetail, setEditorDoc bool) {
	if detail == nil {
		return
	}
	rawJSON := detail.ContentJSON
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}

	s.mu.Lock()
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	s.note = detail
	s.trashed = detail.DeletedAt != nil
	s.missing = false
	s.title = detail.Title
	s.lastSavedTitle = detail.Title
	s.lastSavedJSON = append(json.RawMessage(nil), rawJSON...)
	s.pendingTitle = detail.Title
	s.pendingJSON = append(json.RawMessage(nil), rawJSON...)
	s.savingTitle = ""
	s.savingJSON = nil
	s.editSeq++
	s.savedSeq = s.editSeq
	s.dirty = false
	s.pendingFromEditor = false
	s.saveDue = false
	s.saveTimerGen++
	s.saving = false
	s.savingCount = 0
	s.extReloadNote = nil
	s.hasExtStateUpdate = false
	s.mu.Unlock()

	if setEditorDoc && s.editor != nil {
		s.editorGate.withUI(func() {
			s.editor.SetDocument(detail.ID, rawJSON)
		})
	}
	s.syncWindowTitle(detail.Title)
}

func (s *PinnedNoteSession) invalidate() {
	if s.hooks.Invalidate != nil {
		s.hooks.Invalidate()
		return
	}
	if s.st != nil {
		s.st.Invalidate()
	}
}

func (s *PinnedNoteSession) syncWindowTitle(title string) {
	if s.hooks.SetWindowTitle == nil {
		return
	}
	clean := strings.TrimSpace(title)
	s.mu.Lock()
	if s.lastWindowTitle == clean {
		s.mu.Unlock()
		return
	}
	s.lastWindowTitle = clean
	s.mu.Unlock()
	s.hooks.SetWindowTitle(clean)
}

// NoteID returns the note ID bound to this pinned session.
func (s *PinnedNoteSession) NoteID() string { return s.noteID }

// Editor returns the independent BlockEditorHandle owned by this pinned session.
func (s *PinnedNoteSession) Editor() contracts.BlockEditorHandle { return s.editor }

// Title returns the current title buffer of this pinned note.
func (s *PinnedNoteSession) Title() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.title
}

// IsDirty reports whether unsaved local edits are pending persistence.
func (s *PinnedNoteSession) IsDirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirty
}

// IsTrashed reports whether the pinned note is currently in Trash.
func (s *PinnedNoteSession) IsTrashed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trashed
}

// IsMissing reports whether the pinned note was permanently deleted or cannot be found.
func (s *PinnedNoteSession) IsMissing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.missing
}

// IsAlwaysOnTop reports whether this pinned sticky window is currently floating above other windows.
func (s *PinnedNoteSession) IsAlwaysOnTop() bool {
	if s.hooks.IsAlwaysOnTop != nil {
		return s.hooks.IsAlwaysOnTop()
	}
	return s.alwaysOnTopLocal
}

// ToggleAlwaysOnTop toggles AlwaysOnTop on/off and returns the new state.
func (s *PinnedNoteSession) ToggleAlwaysOnTop() bool {
	if s.hooks.ToggleAlwaysOnTop != nil {
		next := s.hooks.ToggleAlwaysOnTop()
		s.alwaysOnTopLocal = next
		s.invalidate()
		return next
	}
	s.alwaysOnTopLocal = !s.alwaysOnTopLocal
	s.invalidate()
	return s.alwaysOnTopLocal
}

// OpenInMainWindow flushes pending edits synchronously, brings the main Mote window to the front,
// and navigates it to this note.
func (s *PinnedNoteSession) OpenInMainWindow() {
	s.Flush()
	if s.hooks.OpenInMainWindow != nil {
		s.hooks.OpenInMainWindow()
		return
	}
	if s.app != nil {
		s.app.FocusPinnedNoteInMain(s.noteID)
	}
}

// RequestClose flushes pending edits synchronously and requests that the hosting window close.
func (s *PinnedNoteSession) RequestClose() {
	s.Flush()
	if s.hooks.CloseWindow != nil {
		s.hooks.CloseWindow()
	}
}

// SaveNow flushes edits synchronously and shows a single calm "Saved" confirmation only when dirty.
func (s *PinnedNoteSession) SaveNow() {
	if s.editor != nil {
		s.editorGate.withUI(func() {
			s.editor.Flush()
		})
	}
	s.mu.Lock()
	wasDirty := s.dirty || s.saving || s.savingCount > 0 || (s.note != nil && s.title != s.lastSavedTitle)
	deletedUnsaved := s.deletedWithUnsaved
	s.mu.Unlock()
	if !wasDirty || deletedUnsaved {
		return
	}
	if !s.flushAndReport() {
		return
	}
	s.mu.Lock()
	s.savedConfirmShow = true
	s.savedConfirmUntil = time.Time{}
	s.mu.Unlock()
	s.invalidate()
}

func (s *PinnedNoteSession) hasActiveToast() bool {
	if s.toaster != nil && s.toaster.Count() > 0 {
		return true
	}
	s.mu.Lock()
	showConfirm := s.savedConfirmShow
	lastSaved := s.lastSavedAt
	s.mu.Unlock()
	if showConfirm {
		return true
	}
	return !lastSaved.IsZero() && time.Since(lastSaved) < pinnedNoteSavedToastTTL
}

func (s *PinnedNoteSession) dismissToasts() {
	s.mu.Lock()
	s.savedConfirmShow = false
	s.savedConfirmUntil = time.Time{}
	s.lastSavedAt = time.Time{}
	s.mu.Unlock()
	s.toaster.DismissFront()
}

// RestoreNote restores a soft-deleted pinned note from Trash and resumes live editing.
func (s *PinnedNoteSession) RestoreNote() {
	if s.st == nil || s.noteID == "" {
		return
	}
	ops := s.st.NoteOps()
	if ops == nil {
		return
	}
	restored, err := ops.RestoreNote(context.Background(), s.noteID)
	if err != nil || restored == nil {
		msg := "Could not restore note"
		if err != nil {
			msg = err.Error()
		}
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to restore note").Description(msg))
		s.invalidate()
		return
	}
	s.applyLoadedDetail(restored, true)
	s.extVer++
	s.toaster.Show(design.NewToast(design.ToastSuccess, "Note restored"))
	s.st.RefreshAsync()
	s.invalidate()
}

// Close flushes pending edits, stops timers, and unsubscribes from workspace events.
// Safe to call multiple times.
func (s *PinnedNoteSession) Close() {
	s.Flush()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	s.pendingFromEditor = false
	s.saveDue = false
	s.saveTimerGen++
	unsub := s.unsubChanges
	s.unsubChanges = nil
	changeCancel := s.changeWorkerCancel
	s.changeWorkerCancel = nil
	hasChangeWorker := s.changeWorkerStarted
	if s.changeDoneCond != nil {
		s.changeDoneCond.Broadcast()
	}
	s.mu.Unlock()

	if unsub != nil {
		unsub()
	}
	if changeCancel != nil {
		changeCancel()
	}
	if hasChangeWorker {
		s.changeWorkerWG.Wait()
	}
	if s.app != nil {
		s.app.unregisterPinnedSession(s)
	}
}

// --- Autosave, Synchronous Flush & Bidirectional Real-Time Sync ---

func (s *PinnedNoteSession) markEditorDirty() {
	if s.st == nil || s.st.NoteOps() == nil || s.noteID == "" {
		return
	}
	s.mu.Lock()
	if s.closed || s.trashed || s.missing {
		s.mu.Unlock()
		return
	}
	wasDirty := s.dirty
	s.pendingTitle = s.title
	s.pendingFromEditor = true
	s.saveDue = false
	s.editSeq++
	s.dirty = true
	s.saveTimerGen++
	gen := s.saveTimerGen
	if s.deletedWithUnsaved {
		if s.saveTimer != nil {
			s.saveTimer.Stop()
			s.saveTimer = nil
		}
		s.mu.Unlock()
		if !wasDirty {
			s.invalidate()
		}
		return
	}
	if s.saveTimer != nil {
		s.saveTimer.Stop()
	}
	s.saveTimer = time.AfterFunc(pinnedNoteAutosaveDebounce, func() {
		s.onAutosaveTimer(gen)
	})
	s.mu.Unlock()
	if !wasDirty {
		s.invalidate()
	}
}

func (s *PinnedNoteSession) markTitleDirty(title string) {
	if s.st == nil || s.st.NoteOps() == nil || s.noteID == "" {
		return
	}
	s.mu.Lock()
	if s.closed || s.trashed || s.missing {
		s.mu.Unlock()
		return
	}
	s.title = title
	s.pendingTitle = title
	s.saveDue = false
	s.editSeq++
	s.dirty = true
	s.saveTimerGen++
	gen := s.saveTimerGen
	if s.deletedWithUnsaved {
		if s.saveTimer != nil {
			s.saveTimer.Stop()
			s.saveTimer = nil
		}
		s.mu.Unlock()
		s.syncWindowTitle(title)
		s.invalidate()
		return
	}
	if s.saveTimer != nil {
		s.saveTimer.Stop()
	}
	s.saveTimer = time.AfterFunc(pinnedNoteAutosaveDebounce, func() {
		s.onAutosaveTimer(gen)
	})
	s.mu.Unlock()
	s.syncWindowTitle(title)
	s.invalidate()
}

// pullPendingEditorJSON materializes deferred BlockEditor JSON into pendingJSON.
// Callers MUST own s.editorGate (via enterUI/withUI or trySnapshot) and MUST NOT hold s.mu.
func (s *PinnedNoteSession) pullPendingEditorJSON(forceWhenEmpty bool) {
	s.mu.Lock()
	need := !s.closed && (s.pendingFromEditor || (forceWhenEmpty && len(bytes.TrimSpace(s.pendingJSON)) == 0))
	ed := s.editor
	s.mu.Unlock()
	if !need || ed == nil {
		return
	}
	raw := ed.GetDocumentJSON()
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = tiptap.EmptyDocBytes()
	}
	rawCopy := append(json.RawMessage(nil), raw...)
	s.mu.Lock()
	if !s.closed {
		if s.pendingFromEditor {
			s.pendingJSON = rawCopy
			s.pendingFromEditor = false
		} else if forceWhenEmpty && len(bytes.TrimSpace(s.pendingJSON)) == 0 {
			s.pendingJSON = rawCopy
		}
	}
	s.mu.Unlock()
}

func (s *PinnedNoteSession) onAutosaveTimer(gen uint64) {
	s.mu.Lock()
	if s.closed || !s.dirty || s.trashed || s.missing || s.deletedWithUnsaved || s.noteID == "" || s.saveTimerGen != gen {
		s.mu.Unlock()
		return
	}
	needPull := s.pendingFromEditor
	s.mu.Unlock()

	if needPull {
		ok := s.editorGate.trySnapshot(func() {
			s.pullPendingEditorJSON(false)
		})
		if !ok {
			s.mu.Lock()
			if !s.closed && s.dirty && s.saveTimerGen == gen {
				s.saveDue = true
			}
			s.mu.Unlock()
			s.invalidate()
			return
		}
	}
	s.persistPending()
}

func (s *PinnedNoteSession) drainDueAutosave() {
	s.mu.Lock()
	if s.closed || !s.saveDue {
		s.mu.Unlock()
		return
	}
	s.saveDue = false
	s.mu.Unlock()

	s.editorGate.withUI(func() {
		s.pullPendingEditorJSON(false)
	})
	go s.persistPending()
}

func (s *PinnedNoteSession) scheduleSave(title string, contentJSON json.RawMessage) {
	if s.st == nil || s.st.NoteOps() == nil || s.noteID == "" {
		return
	}
	jsonCopy := append(json.RawMessage(nil), contentJSON...)

	s.mu.Lock()
	if s.closed || s.trashed || s.missing {
		s.mu.Unlock()
		return
	}
	s.title = title
	s.pendingTitle = title
	s.pendingJSON = jsonCopy
	s.pendingFromEditor = false
	s.saveDue = false
	s.editSeq++
	s.dirty = true
	s.saveTimerGen++
	gen := s.saveTimerGen
	if s.deletedWithUnsaved {
		if s.saveTimer != nil {
			s.saveTimer.Stop()
			s.saveTimer = nil
		}
		s.mu.Unlock()
		s.syncWindowTitle(title)
		s.invalidate()
		return
	}
	if s.saveTimer != nil {
		s.saveTimer.Stop()
	}
	s.saveTimer = time.AfterFunc(pinnedNoteAutosaveDebounce, func() {
		s.onAutosaveTimer(gen)
	})
	s.mu.Unlock()

	s.syncWindowTitle(title)
	s.invalidate()
}

func (s *PinnedNoteSession) beginSaveLocked(seq uint64, title string, rawJSON []byte) {
	if s.savingCount == 0 || s.saveDone == nil {
		s.saveDone = make(chan struct{})
	}
	if seq > s.inFlightSeq {
		s.inFlightSeq = seq
	}
	s.savingCount++
	s.saving = true
	s.savingTitle = title
	s.savingJSON = append(json.RawMessage(nil), rawJSON...)
}

func (s *PinnedNoteSession) endSaveLocked() {
	s.savingCount--
	if s.savingCount <= 0 {
		s.savingCount = 0
		s.saving = false
		s.inFlightSeq = 0
		s.savingTitle = ""
		s.savingJSON = nil
		if s.saveDone != nil {
			close(s.saveDone)
			s.saveDone = nil
		}
	}
}

func (s *PinnedNoteSession) waitForInFlightSave(timeout time.Duration) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		ch := s.saveDone
		active := s.savingCount > 0 && ch != nil
		s.mu.Unlock()
		if !active {
			return
		}
		select {
		case <-ch:
		case <-deadline.C:
			return
		}
	}
}

func (s *PinnedNoteSession) persistPending() {
	if s.st == nil {
		return
	}
	ops := s.st.NoteOps()
	if ops == nil {
		return
	}

	s.mu.Lock()
	if s.closed || !s.dirty || s.trashed || s.missing || s.deletedWithUnsaved || s.noteID == "" {
		s.mu.Unlock()
		return
	}
	if s.savingCount > 0 && s.inFlightSeq >= s.editSeq {
		s.mu.Unlock()
		return
	}
	title := s.pendingTitle
	rawJSON := append(json.RawMessage(nil), s.pendingJSON...)
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}
	seq := s.editSeq
	s.beginSaveLocked(seq, title, rawJSON)
	s.saveTimer = nil
	s.mu.Unlock()
	s.invalidate()

	titleVal := title
	jsonVal := json.RawMessage(rawJSON)
	updated, err := ops.UpdateNote(context.Background(), s.noteID, noteops.UpdateNoteInput{
		Title:        &titleVal,
		ContentJSON:  &jsonVal,
		SkipMarkdown: true,
	})

	s.mu.Lock()
	if err == nil && updated != nil {
		savedJSON := updated.ContentJSON
		if len(bytes.TrimSpace(savedJSON)) == 0 {
			savedJSON = tiptap.EmptyDocBytes()
		}
		if seq >= s.savedSeq {
			s.savedSeq = seq
			s.note = updated
			s.lastSavedTitle = updated.Title
			s.lastSavedJSON = append(json.RawMessage(nil), savedJSON...)
			s.lastSavedAt = time.Now()
			if s.editSeq <= s.savedSeq {
				s.dirty = false
				s.pendingFromEditor = false
				s.pendingTitle = updated.Title
				s.pendingJSON = append(json.RawMessage(nil), savedJSON...)
			}
		}
		if s.extReloadNote != nil && s.extReloadNote.ID == s.noteID && !s.extReloadTrashed && !s.extReloadMissing {
			s.extReloadNote = nil
			s.hasExtStateUpdate = false
		}
	} else if err != nil {
		// Keep dirty set when autosave fails unless a newer save or discard superseded seq.
		if s.savedSeq < seq && !s.trashed && !s.missing {
			s.dirty = true
			if s.editSeq == seq {
				s.pendingFromEditor = false
				s.pendingTitle = title
				s.pendingJSON = append(json.RawMessage(nil), rawJSON...)
			}
		}
	}
	s.endSaveLocked()
	s.mu.Unlock()

	if err != nil {
		s.toaster.Show(design.NewToast(design.ToastError, "Autosave failed").Description(err.Error()))
		s.invalidate()
		return
	}
	if updated != nil {
		s.syncWindowTitle(updated.Title)
	}
	s.st.RefreshAsync()
	s.invalidate()
}

// Flush synchronously flushes the block editor buffer and persists any pending changes to SQLite.
// Idempotent and safe to call on ⌘S, Open-in-Main, window close, and application shutdown.
func (s *PinnedNoteSession) Flush() {
	_ = s.flushAndReport()
}

func (s *PinnedNoteSession) flushAndReport() bool {
	s.editorGate.withUI(func() {
		if s.editor != nil {
			s.editor.Flush()
		}
		s.pullPendingEditorJSON(true)
	})

	s.mu.Lock()
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	s.saveDue = false
	s.saveTimerGen++
	if s.trashed || s.missing || s.deletedWithUnsaved || s.noteID == "" {
		if !s.deletedWithUnsaved {
			s.dirty = false
			s.pendingFromEditor = false
		}
		s.mu.Unlock()
		return false
	}
	if s.note != nil && s.title != s.lastSavedTitle {
		if !s.dirty || s.editSeq <= s.savedSeq {
			s.editSeq++
		}
		s.dirty = true
		s.pendingTitle = s.title
	}
	if s.savingCount > 0 && (!s.dirty || s.inFlightSeq >= s.editSeq) {
		s.mu.Unlock()
		s.waitForInFlightSave(pinnedNoteFlushWaitTimeout)
		s.mu.Lock()
		if s.trashed || s.missing || s.deletedWithUnsaved || s.noteID == "" {
			s.mu.Unlock()
			return false
		}
	}
	if !s.dirty {
		s.mu.Unlock()
		return true
	}
	title := s.pendingTitle
	rawJSON := append(json.RawMessage(nil), s.pendingJSON...)
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}
	s.pendingFromEditor = false
	seq := s.editSeq
	s.beginSaveLocked(seq, title, rawJSON)
	s.mu.Unlock()

	var ops *noteops.Service
	if s.st != nil {
		ops = s.st.NoteOps()
	}
	if ops == nil {
		s.mu.Lock()
		if s.savedSeq < seq && !s.trashed && !s.missing {
			s.dirty = true
		}
		s.endSaveLocked()
		s.mu.Unlock()
		return false
	}

	titleVal := title
	jsonVal := json.RawMessage(rawJSON)
	updated, err := ops.UpdateNote(context.Background(), s.noteID, noteops.UpdateNoteInput{
		Title:        &titleVal,
		ContentJSON:  &jsonVal,
		SkipMarkdown: true,
	})

	s.mu.Lock()
	if err == nil && updated != nil {
		savedJSON := updated.ContentJSON
		if len(bytes.TrimSpace(savedJSON)) == 0 {
			savedJSON = tiptap.EmptyDocBytes()
		}
		if seq >= s.savedSeq {
			s.savedSeq = seq
			s.note = updated
			s.lastSavedTitle = updated.Title
			s.lastSavedJSON = append(json.RawMessage(nil), savedJSON...)
			s.lastSavedAt = time.Now()
			if s.editSeq <= s.savedSeq {
				s.dirty = false
				s.pendingFromEditor = false
				s.pendingTitle = updated.Title
				s.pendingJSON = append(json.RawMessage(nil), savedJSON...)
			}
		}
		if s.extReloadNote != nil && s.extReloadNote.ID == s.noteID && !s.extReloadTrashed && !s.extReloadMissing {
			s.extReloadNote = nil
			s.hasExtStateUpdate = false
		}
	} else if err != nil {
		if s.savedSeq < seq && !s.trashed && !s.missing {
			s.dirty = true
			if s.editSeq == seq {
				s.pendingFromEditor = false
				s.pendingTitle = title
				s.pendingJSON = append(json.RawMessage(nil), rawJSON...)
			}
		}
	}
	s.endSaveLocked()
	s.mu.Unlock()

	if err != nil {
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to save note").Description(err.Error()))
		s.invalidate()
		return false
	}
	if updated != nil {
		s.syncWindowTitle(updated.Title)
		s.st.RefreshAsync()
		s.invalidate()
	}
	return true
}

func (s *PinnedNoteSession) onWorkspaceChangeEvent(ev model.ChangeEvent) {
	isSyncEvent := ev.Entity == "workspace" && ev.Action == "sync"
	isNoteEvent := ev.Entity == "note" && ev.ID == s.noteID && (ev.Action == "delete" || ev.Action == "upsert")
	if (!isSyncEvent && !isNoteEvent) || s.st == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	switch {
	case isSyncEvent:
		s.changePendingSync = true
	case ev.Action == "delete":
		s.changePendingDelete = true
	case ev.Action == "upsert":
		s.changePendingUpsert = true
	}
	s.changePendingSeq++
	if !s.changeWorkerStarted {
		ctx, cancel := context.WithCancel(context.Background())
		wake := make(chan struct{}, 1)
		s.changeWorkerStarted = true
		s.changeWorkerCancel = cancel
		s.changeWorkerWake = wake
		s.changeWorkerWG.Add(1)
		go s.runChangeWorker(ctx, wake)
	}
	select {
	case s.changeWorkerWake <- struct{}{}:
	default:
	}
	s.mu.Unlock()
}

func (s *PinnedNoteSession) waitForChangeWorker() {
	s.mu.Lock()
	target := s.changePendingSeq
	if s.changeDoneCond == nil {
		s.changeDoneCond = sync.NewCond(&s.mu)
	}
	for !s.closed && s.changeDoneSeq < target {
		s.changeDoneCond.Wait()
	}
	s.mu.Unlock()
}

func (s *PinnedNoteSession) runChangeWorker(ctx context.Context, wake <-chan struct{}) {
	defer s.changeWorkerWG.Done()
	for {
		s.mu.Lock()
		if s.closed {
			s.changePendingSync = false
			s.changePendingDelete = false
			s.changePendingUpsert = false
			s.changeDoneSeq = s.changePendingSeq
			if s.changeDoneCond != nil {
				s.changeDoneCond.Broadcast()
			}
			s.mu.Unlock()
			return
		}
		doSync := s.changePendingSync
		doDelete := s.changePendingDelete
		doUpsert := s.changePendingUpsert
		batchSeq := s.changePendingSeq
		s.changePendingSync = false
		s.changePendingDelete = false
		s.changePendingUpsert = false
		s.mu.Unlock()

		if !doSync && !doDelete && !doUpsert {
			select {
			case <-ctx.Done():
				return
			case <-wake:
				continue
			}
		}

		if ctx.Err() == nil && s.st != nil {
			if ops := s.st.NoteOps(); ops != nil {
				s.processCoalescedChange(ctx, ops, doSync, doDelete, doUpsert)
			}
		}

		s.mu.Lock()
		if batchSeq > s.changeDoneSeq {
			s.changeDoneSeq = batchSeq
		}
		if s.changeDoneCond != nil {
			s.changeDoneCond.Broadcast()
		}
		s.mu.Unlock()
	}
}

func (s *PinnedNoteSession) queueExternalDetailIfDistinct(detail *noteops.NoteDetail, lastSavedTitle string, lastSavedJSON json.RawMessage, pendingTitle string, pendingJSON json.RawMessage, savingTitle string, savingJSON json.RawMessage) {
	freshTrim := trimmedNoteJSON(detail.ContentJSON)
	var freshNorm []byte
	for {
		if sameNoteContentWithNorm(detail.Title, freshTrim, &freshNorm, lastSavedTitle, lastSavedJSON) ||
			sameNoteContentWithNorm(detail.Title, freshTrim, &freshNorm, pendingTitle, pendingJSON) ||
			(len(savingJSON) > 0 && sameNoteContentWithNorm(detail.Title, freshTrim, &freshNorm, savingTitle, savingJSON)) {
			return
		}
		s.mu.Lock()
		if s.closed || s.dirty || s.saving || s.savingCount > 0 {
			s.mu.Unlock()
			return
		}
		unchanged := s.lastSavedTitle == lastSavedTitle &&
			s.pendingTitle == pendingTitle &&
			s.savingTitle == savingTitle &&
			bytes.Equal(s.lastSavedJSON, lastSavedJSON) &&
			bytes.Equal(s.pendingJSON, pendingJSON) &&
			bytes.Equal(s.savingJSON, savingJSON)
		if unchanged {
			s.extReloadNote = detail
			s.extReloadTrashed = false
			s.extReloadMissing = false
			s.hasExtStateUpdate = true
			s.mu.Unlock()
			s.invalidate()
			return
		}
		lastSavedTitle = s.lastSavedTitle
		lastSavedJSON = append(json.RawMessage(nil), s.lastSavedJSON...)
		pendingTitle = s.pendingTitle
		pendingJSON = append(json.RawMessage(nil), s.pendingJSON...)
		savingTitle = s.savingTitle
		savingJSON = append(json.RawMessage(nil), s.savingJSON...)
		s.mu.Unlock()
	}
}

func (s *PinnedNoteSession) processCoalescedChange(ctx context.Context, ops *noteops.Service, doSync, doDelete, doUpsert bool) {
	s.mu.Lock()
	closed := s.closed
	wasTrashed := s.trashed
	wasMissing := s.missing
	dirty := s.dirty
	saving := s.saving || s.savingCount > 0
	lastSavedTitle := s.lastSavedTitle
	lastSavedJSON := append(json.RawMessage(nil), s.lastSavedJSON...)
	pendingTitle := s.pendingTitle
	pendingJSON := append(json.RawMessage(nil), s.pendingJSON...)
	savingTitle := s.savingTitle
	savingJSON := append(json.RawMessage(nil), s.savingJSON...)
	s.mu.Unlock()

	if closed {
		return
	}

	// 0. Sync pull broadcast: refresh idle Pinned Notes so subsequent edits never overwrite
	//    newer synced content, and surface a History shortcut if a local edit is in progress.
	if doSync {
		detail, err := ops.GetNoteSkipMarkdown(ctx, s.noteID)
		if err != nil || detail == nil {
			if ctx.Err() != nil {
				return
			}
			if !dirty && !saving && !wasMissing {
				s.mu.Lock()
				if !s.closed && !s.dirty && !s.saving && s.savingCount == 0 {
					s.extReloadNote = nil
					s.extReloadTrashed = false
					s.extReloadMissing = true
					s.hasExtStateUpdate = true
				}
				s.mu.Unlock()
				s.invalidate()
			}
			return
		}
		if detail.DeletedAt != nil {
			if !dirty && !saving {
				s.mu.Lock()
				if !s.closed && !s.dirty && !s.saving && s.savingCount == 0 {
					if s.saveTimer != nil {
						s.saveTimer.Stop()
						s.saveTimer = nil
					}
					s.extReloadNote = detail
					s.extReloadTrashed = true
					s.extReloadMissing = false
					s.hasExtStateUpdate = true
				}
				s.mu.Unlock()
				s.invalidate()
			} else if !wasTrashed {
				t := design.NewToast(design.ToastInfo, "Note moved to Trash during sync")
				t.Description("Your active local edit is kept open in this window.")
				s.toaster.Show(t)
				s.invalidate()
			}
			return
		}
		if wasTrashed || wasMissing {
			s.mu.Lock()
			if !s.closed {
				s.extReloadNote = detail
				s.extReloadTrashed = false
				s.extReloadMissing = false
				s.hasExtStateUpdate = true
			}
			s.mu.Unlock()
			s.invalidate()
			return
		}
		freshTrim := trimmedNoteJSON(detail.ContentJSON)
		var freshNorm []byte
		matchesLocal := sameNoteContentWithNorm(detail.Title, freshTrim, &freshNorm, lastSavedTitle, lastSavedJSON) ||
			sameNoteContentWithNorm(detail.Title, freshTrim, &freshNorm, pendingTitle, pendingJSON) ||
			(len(savingJSON) > 0 && sameNoteContentWithNorm(detail.Title, freshTrim, &freshNorm, savingTitle, savingJSON))
		if matchesLocal {
			return
		}
		if dirty || saving {
			t := design.NewToast(design.ToastInfo, "Synced update detected")
			t.Description("Previous version is preserved in Version History.")
			t.Action("History", func() {
				s.Flush()
				s.app.OpenNote(s.noteID)
				s.app.OpenHistory(s.noteID)
				if s.hooks.OpenInMainWindow != nil {
					s.hooks.OpenInMainWindow()
				}
			})
			s.toaster.Show(t)
			s.invalidate()
			return
		}
		s.queueExternalDetailIfDistinct(detail, lastSavedTitle, lastSavedJSON, pendingTitle, pendingJSON, savingTitle, savingJSON)
		return
	}

	// 1. Deletion / move-to-Trash broadcast (if a coalesced restore cleared DeletedAt, handle as upsert below).
	if doDelete {
		detail, err := ops.GetNoteSkipMarkdown(ctx, s.noteID)
		if ctx.Err() != nil {
			return
		}
		if err == nil && detail != nil && detail.DeletedAt == nil {
			if doUpsert || wasTrashed || wasMissing {
				s.applyFetchedUpsert(detail, wasTrashed, wasMissing, dirty, saving, lastSavedTitle, lastSavedJSON, pendingTitle, pendingJSON, savingTitle, savingJSON)
			}
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		if s.saveTimer != nil {
			s.saveTimer.Stop()
			s.saveTimer = nil
		}
		isTrashed := err == nil && detail != nil && detail.DeletedAt != nil
		hasUnsaved := s.dirty || s.editSeq > s.savedSeq || (s.note != nil && s.title != s.lastSavedTitle)
		if hasUnsaved {
			s.deletedWithUnsaved = true
			s.deletedIsMissing = !isTrashed
			if isTrashed {
				s.extReloadNote = detail
			}
		} else {
			s.dirty = false
			s.deletedWithUnsaved = false
			if isTrashed {
				s.extReloadNote = detail
				s.extReloadTrashed = true
				s.extReloadMissing = false
				s.hasExtStateUpdate = true
			} else {
				s.extReloadNote = nil
				s.extReloadTrashed = false
				s.extReloadMissing = true
				s.hasExtStateUpdate = true
			}
		}
		s.mu.Unlock()
		s.invalidate()
		return
	}

	// 2. Upsert / Restore broadcast
	if !doUpsert {
		return
	}
	if !wasTrashed && !wasMissing && (dirty || saving) {
		return
	}
	detail, err := ops.GetNoteSkipMarkdown(ctx, s.noteID)
	if err != nil || detail == nil {
		return
	}
	s.applyFetchedUpsert(detail, wasTrashed, wasMissing, dirty, saving, lastSavedTitle, lastSavedJSON, pendingTitle, pendingJSON, savingTitle, savingJSON)
}

func (s *PinnedNoteSession) applyFetchedUpsert(detail *noteops.NoteDetail, wasTrashed, wasMissing, dirty, saving bool, lastSavedTitle string, lastSavedJSON json.RawMessage, pendingTitle string, pendingJSON json.RawMessage, savingTitle string, savingJSON json.RawMessage) {
	if wasTrashed || wasMissing {
		s.mu.Lock()
		if !s.closed {
			s.extReloadNote = detail
			s.extReloadTrashed = detail.DeletedAt != nil
			s.extReloadMissing = false
			s.hasExtStateUpdate = true
		}
		s.mu.Unlock()
		s.invalidate()
		return
	}
	if dirty || saving {
		return
	}
	if detail.DeletedAt != nil {
		s.mu.Lock()
		if !s.closed {
			if s.saveTimer != nil {
				s.saveTimer.Stop()
				s.saveTimer = nil
			}
			hasUnsaved := s.dirty || s.editSeq > s.savedSeq || (s.note != nil && s.title != s.lastSavedTitle)
			if hasUnsaved {
				s.deletedWithUnsaved = true
				s.deletedIsMissing = false
				s.extReloadNote = detail
			} else {
				s.dirty = false
				s.deletedWithUnsaved = false
				s.extReloadNote = detail
				s.extReloadTrashed = true
				s.extReloadMissing = false
				s.hasExtStateUpdate = true
			}
		}
		s.mu.Unlock()
		s.invalidate()
		return
	}
	s.queueExternalDetailIfDistinct(detail, lastSavedTitle, lastSavedJSON, pendingTitle, pendingJSON, savingTitle, savingJSON)
}

func (s *PinnedNoteSession) applyPendingExternalReload() {
	for {
		s.mu.Lock()
		if !s.hasExtStateUpdate {
			s.mu.Unlock()
			return
		}
		incoming := s.extReloadNote
		nextTrashed := s.extReloadTrashed
		nextMissing := s.extReloadMissing
		s.extReloadNote = nil
		s.hasExtStateUpdate = false

		if nextTrashed {
			s.trashed = true
			s.missing = false
			if incoming != nil {
				s.note = incoming
			}
			s.mu.Unlock()
			return
		}
		if nextMissing {
			s.trashed = false
			s.missing = true
			s.note = nil
			s.mu.Unlock()
			return
		}

		recovering := s.trashed || s.missing
		if incoming == nil {
			s.mu.Unlock()
			return
		}
		if !recovering && (s.dirty || s.saving || s.savingCount > 0) {
			s.mu.Unlock()
			return
		}
		rawCopy := append(json.RawMessage(nil), trimmedNoteJSON(incoming.ContentJSON)...)
		if recovering {
			s.trashed = false
			s.missing = false
			s.note = incoming
			s.title = incoming.Title
			s.lastSavedTitle = incoming.Title
			s.lastSavedJSON = append(json.RawMessage(nil), rawCopy...)
			s.pendingTitle = incoming.Title
			s.pendingJSON = rawCopy
			s.dirty = false
			s.mu.Unlock()
			s.extVer++
			s.syncWindowTitle(incoming.Title)
			return
		}
		lastSavedTitle := s.lastSavedTitle
		lastSavedJSON := append(json.RawMessage(nil), s.lastSavedJSON...)
		pendingTitle := s.pendingTitle
		pendingJSON := append(json.RawMessage(nil), s.pendingJSON...)
		s.mu.Unlock()

		var freshNorm []byte
		for {
			if sameNoteContentWithNorm(incoming.Title, rawCopy, &freshNorm, lastSavedTitle, lastSavedJSON) ||
				sameNoteContentWithNorm(incoming.Title, rawCopy, &freshNorm, pendingTitle, pendingJSON) {
				break
			}
			s.mu.Lock()
			if s.hasExtStateUpdate {
				s.mu.Unlock()
				goto retryNextUpdate
			}
			if s.trashed || s.missing {
				s.trashed = false
				s.missing = false
				s.note = incoming
				s.title = incoming.Title
				s.lastSavedTitle = incoming.Title
				s.lastSavedJSON = append(json.RawMessage(nil), rawCopy...)
				s.pendingTitle = incoming.Title
				s.pendingJSON = rawCopy
				s.dirty = false
				s.mu.Unlock()
				s.extVer++
				s.syncWindowTitle(incoming.Title)
				return
			}
			if s.dirty || s.saving || s.savingCount > 0 {
				s.mu.Unlock()
				return
			}
			if s.lastSavedTitle == lastSavedTitle &&
				s.pendingTitle == pendingTitle &&
				bytes.Equal(s.lastSavedJSON, lastSavedJSON) &&
				bytes.Equal(s.pendingJSON, pendingJSON) {
				s.trashed = false
				s.missing = false
				s.note = incoming
				s.title = incoming.Title
				s.lastSavedTitle = incoming.Title
				s.lastSavedJSON = append(json.RawMessage(nil), rawCopy...)
				s.pendingTitle = incoming.Title
				s.pendingJSON = rawCopy
				s.dirty = false
				s.mu.Unlock()
				s.extVer++
				s.syncWindowTitle(incoming.Title)
				return
			}
			lastSavedTitle = s.lastSavedTitle
			lastSavedJSON = append(json.RawMessage(nil), s.lastSavedJSON...)
			pendingTitle = s.pendingTitle
			pendingJSON = append(json.RawMessage(nil), s.pendingJSON...)
			s.mu.Unlock()
		}
		return
	retryNextUpdate:
	}
}

func (s *PinnedNoteSession) reconcileTrashFromSnapshot(snap state.WorkspaceSnapshot) {
	if s.noteID == "" {
		return
	}
	if snap.Version > 0 && s.lastReconciledSnapVer == snap.Version {
		return
	}

	s.mu.Lock()
	curTrashed := s.trashed
	s.mu.Unlock()

	useStateIdx := snap.Version > 0 && s.st != nil && s.st.SnapshotVersion() == snap.Version
	isHidden := false
	if useStateIdx {
		_, isHidden = s.st.FindHiddenNote(s.noteID)
	} else {
		for _, n := range snap.HiddenNotes {
			if n.ID == s.noteID {
				isHidden = true
				break
			}
		}
	}
	if isHidden {
		s.Flush()
		if s.hooks.CloseWindow != nil {
			s.hooks.CloseWindow()
		} else {
			s.Close()
		}
		return
	}

	inActive := false
	if useStateIdx {
		_, inActive = s.st.FindNote(s.noteID)
	} else {
		for _, n := range snap.Notes {
			if n.ID == s.noteID {
				inActive = true
				break
			}
		}
	}

	inTrash := false
	if !inActive {
		for _, n := range snap.DeletedNotes {
			if n.ID == s.noteID {
				inTrash = true
				break
			}
		}
	}

	if inTrash && !curTrashed {
		s.mu.Lock()
		if s.saveTimer != nil {
			s.saveTimer.Stop()
			s.saveTimer = nil
		}
		hasUnsaved := s.dirty || s.editSeq > s.savedSeq || (s.note != nil && s.title != s.lastSavedTitle)
		if hasUnsaved {
			s.deletedWithUnsaved = true
			s.deletedIsMissing = false
		} else {
			s.dirty = false
			s.deletedWithUnsaved = false
			s.trashed = true
			s.missing = false
		}
		s.mu.Unlock()
		if snap.Version > 0 {
			s.lastReconciledSnapVer = snap.Version
		}
		return
	}
	if inActive && curTrashed && s.st != nil && s.st.NoteOps() != nil {
		if detail, err := s.st.NoteOps().GetNoteSkipMarkdown(context.Background(), s.noteID); err == nil && detail != nil && detail.DeletedAt == nil {
			s.applyLoadedDetail(detail, true)
			s.extVer++
		}
	}
	if snap.Version > 0 {
		s.lastReconciledSnapVer = snap.Version
	}
}

// --- Calm Apple Liquid Glass Sticky Window UI ---

func (s *PinnedNoteSession) restoreAndSaveUnsavedEdits() {
	if s.st == nil || s.noteID == "" {
		return
	}
	ops := s.st.NoteOps()
	if ops == nil {
		return
	}
	if s.editor != nil {
		s.editor.Flush()
	}
	if _, err := ops.RestoreNote(context.Background(), s.noteID); err != nil {
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to restore note").Description(err.Error()))
		s.invalidate()
		return
	}
	s.mu.Lock()
	s.deletedWithUnsaved = false
	s.deletedIsMissing = false
	s.trashed = false
	s.missing = false
	s.dirty = true
	if s.editSeq <= s.savedSeq {
		s.editSeq++
	}
	s.pendingTitle = s.title
	if s.editor != nil {
		if raw := s.editor.GetDocumentJSON(); len(bytes.TrimSpace(raw)) > 0 {
			s.pendingJSON = append(json.RawMessage(nil), raw...)
		}
	}
	s.mu.Unlock()
	if s.flushAndReport() {
		s.toaster.Show(design.NewToast(design.ToastSuccess, "Note restored and saved"))
		s.st.RefreshAsync()
		s.invalidate()
	}
}

func (s *PinnedNoteSession) saveUnsavedCopy() {
	if s.st == nil {
		return
	}
	ops := s.st.NoteOps()
	if ops == nil {
		return
	}
	if s.editor != nil {
		s.editor.Flush()
	}
	s.mu.Lock()
	title := s.title
	rawJSON := append(json.RawMessage(nil), s.pendingJSON...)
	wasMissing := s.deletedIsMissing
	s.mu.Unlock()
	if s.editor != nil {
		if raw := s.editor.GetDocumentJSON(); len(bytes.TrimSpace(raw)) > 0 {
			rawJSON = append(json.RawMessage(nil), raw...)
		}
	}
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}
	created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:       title,
		ContentJSON: rawJSON,
	})
	if err != nil || created == nil {
		msg := "Could not save copy"
		if err != nil {
			msg = err.Error()
		}
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to save copy").Description(msg))
		s.invalidate()
		return
	}
	s.mu.Lock()
	s.deletedWithUnsaved = false
	s.dirty = false
	s.trashed = !wasMissing
	s.missing = wasMissing
	if wasMissing {
		s.note = nil
	}
	s.mu.Unlock()
	t := design.NewToast(design.ToastSuccess, "Saved copy to workspace")
	if s.app != nil {
		newID := created.ID
		t.Action("Open", func() {
			s.app.FocusPinnedNoteInMain(newID)
		})
	}
	s.toaster.Show(t)
	s.st.RefreshAsync()
	s.invalidate()
}

func (s *PinnedNoteSession) discardDeletedUnsavedEdits() {
	s.mu.Lock()
	wasMissing := s.deletedIsMissing
	s.deletedWithUnsaved = false
	s.dirty = false
	s.trashed = !wasMissing
	s.missing = wasMissing
	if wasMissing {
		s.note = nil
	}
	s.mu.Unlock()
	s.invalidate()
}

func (s *PinnedNoteSession) renderDeletedUnsavedBanner(c *ui.Context, isMissing bool) {
	msg := "Moved to Trash — unsaved edits kept here."
	if isMissing {
		msg = "Deleted elsewhere — unsaved edits kept here."
	}
	ui.Row(c.Key("pn-deleted-unsaved-wrap")).
		FillWidth().
		Padding(4, 12, 4, 12).
		Justify(ui.Center).
		Shrink(0).
		Children(func() {
			banner := ui.Row(c.Key("pn-deleted-unsaved-banner")).
				FillWidth().
				Padding(6, 8, 6, 10).
				Gap(8).
				Wrap().
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween)
			design.ApplyLiquidGlass(c, banner, design.GlassPopover, design.SurfaceRadiusControl())
			banner.Children(func() {
				design.InRaised(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						design.Icon(c, "triangle-alert", 13, design.ColorWarningIcon())
						ui.Text(c, msg).
							Font(theme.UIFamily()).
							FontSize(11.5).
							FontWeight(500).
							TextColor(design.ColorForeground()).
							Grow(1).
							Shrink(1)
					})
					ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
						if !isMissing {
							design.PrimaryButton("pn-unsaved-restore-btn").
								Size(design.ButtonXs).
								Label("Restore & save").
								OnClick(func() { s.restoreAndSaveUnsavedEdits() }).
								Render(c)
						}
						design.OutlineButton("pn-unsaved-copy-btn").
							Size(design.ButtonXs).
							Label("Save copy").
							OnClick(func() { s.saveUnsavedCopy() }).
							Render(c)
						design.GhostButton("pn-unsaved-discard-btn").
							Size(design.ButtonXs).
							Label("Discard").
							OnClick(func() { s.discardDeletedUnsavedEdits() }).
							Render(c)
					})
				})
			})
		})
}

// View renders this pinned sticky note window's complete UI frame.
func (s *PinnedNoteSession) View(c *ui.Context) {
	s.editorGate.enterUI()
	defer s.editorGate.leaveUI()

	if s.st != nil {
		s.st.ApplyTheme(c)
	}
	design.ApplyThemeScrollbar(c)
	theme.SetNativeHeaderSupported(c.Vibrancy() && design.UseLiquidGlass(c))

	s.applyPendingExternalReload()
	s.drainDueAutosave()

	prefs := state.DefaultUIPrefs()
	var snap state.WorkspaceSnapshot
	if s.st != nil {
		prefs = s.st.Prefs()
		snap = s.st.Snapshot()
		s.reconcileTrashFromSnapshot(snap)
	}

	dark := theme.Dark()

	// Root surface background with native Liquid Glass vibrancy.
	if c.Vibrancy() && design.UseLiquidGlass(c) {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(design.ColorSurfaceCompanionBackdrop())
	}

	root := ui.Column(c.Key("pn-root-" + s.noteID)).Fill()
	applySecondaryWindowBackdrop(c, root, dark)

	savedThisFrame := false
	triggerSave := func() {
		if savedThisFrame {
			return
		}
		savedThisFrame = true
		s.SaveNow()
	}

	s.mu.Lock()
	trashed := s.trashed
	missing := s.missing
	deletedUnsaved := s.deletedWithUnsaved
	deletedIsMissing := s.deletedIsMissing
	dirty := s.dirty
	saving := s.saving || s.savingCount > 0
	lastSavedAt := s.lastSavedAt
	note := s.note
	s.mu.Unlock()

	root.Children(func() {
		// 1. Unified Draggable Topbar (traffic-light and window-caption cleared)
		s.renderHeader(c, trashed, missing, dirty, saving, lastSavedAt)

		if deletedUnsaved && !trashed && !missing {
			s.renderDeletedUnsavedBanner(c, deletedIsMissing)
		}

		// 2. Body: Trashed / Missing state OR Frameless Editing Canvas
		switch {
		case trashed:
			s.renderTrashedState(c)
		case missing || note == nil:
			s.renderMissingState(c)
		default:
			s.renderEditorCanvas(c, snap, prefs, note, triggerSave)
		}
	})

	// 3. Window keyboard shortcuts (Save, Find / Replace, Close, focus-less Undo/Redo fallback, Esc dismisses active toast)
	if !savedThisFrame && !trashed && !missing && c.Shortcut(ui.Cmd, ui.KeyS) {
		triggerSave()
	}
	if !trashed && !missing && s.editor != nil {
		if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyF) {
			s.editor.OpenFindReplace(true)
		}
		if c.Shortcut(ui.Cmd, ui.KeyF) {
			s.editor.OpenFindReplace(false)
		}
	}
	if c.Shortcut(ui.Cmd, ui.KeyW) {
		s.RequestClose()
	}
	if !trashed && !missing && s.editor != nil && !c.FocusTakesText() {
		if c.Shortcut(ui.Cmd, ui.KeyZ) || c.Shortcut(ui.Ctrl, ui.KeyZ) {
			s.editor.Undo()
		}
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyZ) ||
			c.Shortcut(ui.Cmd, ui.KeyY) || c.Shortcut(ui.Ctrl, ui.KeyY) {
			s.editor.Redo()
		}
	}
	if s.hasActiveToast() && c.Shortcut(0, ui.KeyEscape) {
		s.dismissToasts()
	}

	// 4. Per-window Toaster for undo/error actions (save confirmation lives solely in the topbar status).
	s.toaster.Render(c)
}

func (s *PinnedNoteSession) renderHeader(
	c *ui.Context,
	trashed, missing, dirty, saving bool,
	lastSavedAt time.Time,
) {
	alwaysOnTop := s.IsAlwaysOnTop()

	now := c.Now()
	s.mu.Lock()
	showSavedConfirm := s.savedConfirmShow
	confirmUntil := s.savedConfirmUntil
	if showSavedConfirm && confirmUntil.IsZero() {
		confirmUntil = now.Add(2200 * time.Millisecond)
		s.savedConfirmUntil = confirmUntil
	}
	if showSavedConfirm && !now.Before(confirmUntil) {
		s.savedConfirmShow = false
		s.savedConfirmUntil = time.Time{}
		showSavedConfirm = false
	}
	s.mu.Unlock()

	var recentAutosaveRem time.Duration
	if !lastSavedAt.IsZero() {
		if rem := 2500*time.Millisecond - time.Since(lastSavedAt); rem > 0 {
			recentAutosaveRem = rem
		}
	}
	if showSavedConfirm {
		if rem := confirmUntil.Sub(now); rem > 0 {
			c.After(rem)
		}
	} else if recentAutosaveRem > 0 {
		c.After(recentAutosaveRem)
	}

	// Calm at rest: the right-side pin icon already indicates always-on-top state directly.
	// Surface the left status pill only for active/transient states (Editing, Saving, Saved, Trash/Deleted).
	var dotCol ui.Color
	statusText := ""
	switch {
	case trashed:
		dotCol = design.ColorDestructive()
		statusText = "In Trash"
	case missing:
		dotCol = design.ColorMutedForeground()
		statusText = "Deleted"
	case saving:
		dotCol = design.ColorBrandAccent()
		statusText = "Saving…"
	case dirty:
		dotCol = design.ColorWarningIcon()
		statusText = "Editing"
	case showSavedConfirm || recentAutosaveRem > 0:
		dotCol = design.ColorSuccess()
		statusText = "Saved"
	}

	iconR := design.RadiusPill
	hdrH, padLeft, padRight := companionTitleBarMetrics(c, pinnedNoteHeaderH, 14, 10)

	ui.Row(c.Key("pn-header")).
		FillWidth().
		Height(hdrH).
		Padding(0, padRight, 0, padLeft).
		Gap(6).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			// Left: transient live status indicator only when active (also draggable)
			if statusText != "" {
				ui.Row(c.Key("pn-status")).
					Gap(6).
					AlignItems(ui.Center).
					Shrink(0).
					DragWindow().
					Children(func() {
						ui.Box(c.Key("pn-status-dot")).
							Size(6, 6).
							Radius(3).
							Background(dotCol).
							Shrink(0)
						ui.Text(c, statusText).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(11.5).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
					})
			}

			// Middle: generous draggable handle
			ui.Box(c.Key("pn-header-drag")).Grow(1).FillHeight().DragWindow()

			// Right: Always-on-top toggle + Open in main window (native macOS traffic lights handle window close)
			ui.Row(c.Key("pn-header-actions")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				pinLabel := "Always on top"
				pinIcon := "pin-off"
				if alwaysOnTop {
					pinLabel = "Unpin from top"
					pinIcon = "pin"
				}

				pinBtn := ui.ButtonBase(c.Key("pn-pin-btn")).
					Label(pinLabel).
					Tooltip(pinLabel).
					Size(26, 26).
					Radius(iconR).
					Center().
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() { s.ToggleAlwaysOnTop() })

				pinIconCol := design.ColorMutedForeground()
				if alwaysOnTop {
					pinBtn.Background(design.ColorBrandAccentSoft())
					pinIconCol = design.ColorBrandAccent()
				} else if pinBtn.Hovered() {
					pinBtn.Background(design.ColorWashHover())
					pinIconCol = design.ColorForeground()
				}
				pinBtn.Children(func() {
					design.Icon(c, pinIcon, 13.5, pinIconCol)
				})

				openBtn := ui.ButtonBase(c.Key("pn-open-main-btn")).
					Label("Open in main window").
					Tooltip("Open in main window").
					Size(26, 26).
					Radius(iconR).
					Center().
					FocusRing(false).
					Shrink(0).
					Transition(design.WithMotion(c, design.TransitionColors()))

				openIconCol := design.ColorMutedForeground()
				if missing {
					openBtn.Disabled(true).DimDisabled(false).Opacity(0.35).Tooltip("Note is unavailable")
				} else {
					openBtn.Cursor(ui.CursorPointer).OnClick(func() { s.OpenInMainWindow() })
					if openBtn.Hovered() {
						openBtn.Background(design.ColorWashHover())
						openIconCol = design.ColorForeground()
					}
				}
				openBtn.Children(func() {
					design.Icon(c, "external-link", 13.5, openIconCol)
				})
			})
		})
}

func (s *PinnedNoteSession) renderEditorCanvas(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	note *noteops.NoteDetail,
	triggerSave func(),
) {
	if setter, ok := s.editor.(backspaceToTitleSetter); ok {
		setter.SetOnBackspaceToTitle(func() {
			s.focusTitle = true
			s.invalidate()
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
		ui.Column(c.Key("pn-title-wrap")).
			FillWidth().
			Padding(6, 0, 6, 0).
			Shrink(0).
			Children(func() {
				prevTitle := s.title
				titleInp := ui.TextInputBase(c.Key("pn-title-"+s.noteID), &s.title).
					Label("Pinned note title").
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

				if s.focusTitle {
					titleInp.Focus()
					s.focusTitle = false
				}
				if s.title != prevTitle {
					s.markTitleDirty(s.title)
				}
				if titleInp.Shortcut(ui.Cmd, ui.KeyS) {
					triggerSave()
					return
				}
				if titleInp.Shortcut(0, ui.KeyEscape) {
					s.dismissToasts()
					return
				}
				if titleInp.Submitted() || titleInp.Shortcut(0, ui.KeyDown) {
					focusEditorStart(s.editor)
				}
			})
	}

	if s.focusBody && !s.focusTitle {
		focusEditorStart(s.editor)
		s.focusBody = false
	}

	initialJSON := note.ContentJSON
	if len(bytes.TrimSpace(initialJSON)) == 0 {
		initialJSON = tiptap.EmptyDocBytes()
	}

	ui.Box(c.Key("pn-canvas")).
		FillWidth().
		Grow(1).
		Shrink(1).
		MinHeight(0).
		Padding(0, 10, 8, 10).
		Children(func() {
			s.editor.Render(c, contracts.BlockEditorProps{
				NoteID:          s.noteID,
				InitialJSON:     initialJSON,
				ExternalJSON:    initialJSON,
				ExternalVersion: s.extVer,
				Compact:         true,
				ReadOnly:        false,
				DisableComments: true,
				ShowTOC:         false,
				Placeholder:     "Press '/' for commands, or start writing…",
				Templates:       tplSummaries,
				Renderer:        s.app.renderer,
				Header:          renderTitleHeader,
				OnUpAtDocStart: func() {
					s.focusTitle = true
					s.invalidate()
				},
				OnChange: nil,
				OnDirty: func() {
					s.markEditorDirty()
				},
				OnEscape: func() {
					s.dismissToasts()
				},
			})
		})
}

func (s *PinnedNoteSession) renderTrashedState(c *ui.Context) {
	ui.Column(c.Key("pn-trashed-state")).
		FillWidth().
		Grow(1).
		Center().
		Padding(24).
		Gap(10).
		Children(func() {
			design.Icon(c, "trash", 28, design.ColorMutedForeground())
			ui.Text(c, "This note was moved to Trash").
				Font(theme.UIFamily()).
				FontSize(15).
				FontWeight(600).
				TextColor(design.ColorForeground())
			ui.Text(c, "Restore it to keep editing, or close this pinned window.").
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())

			ui.Row(c.Key("pn-trashed-actions")).
				Margin(8, 0, 0, 0).
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					design.PrimaryButton("pn-restore-btn").
						Size(design.ButtonSm).
						Icon("restore").
						Label("Restore").
						OnClick(func() { s.RestoreNote() }).
						Render(c)
					design.OutlineButton("pn-trashed-close-btn").
						Size(design.ButtonSm).
						Label("Close").
						OnClick(func() { s.RequestClose() }).
						Render(c)
				})
		})
}

func (s *PinnedNoteSession) renderMissingState(c *ui.Context) {
	s.mu.Lock()
	loadErr := s.loadErr
	s.mu.Unlock()
	title := "Note not found"
	desc := "This note may have been permanently deleted."
	iconName := "doc"
	if loadErr != "" {
		title = "Couldn't load note"
		desc = loadErr
		iconName = "triangle-alert"
	}
	ui.Column(c.Key("pn-missing-state")).
		FillWidth().
		Grow(1).
		Center().
		Padding(24).
		Gap(10).
		Children(func() {
			design.Icon(c, iconName, 28, design.ColorMutedForeground())
			ui.Text(c, title).
				Font(theme.UIFamily()).
				FontSize(15).
				FontWeight(600).
				TextColor(design.ColorForeground())
			ui.Text(c, desc).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())

			ui.Row(c.Key("pn-missing-actions")).
				Margin(8, 0, 0, 0).
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					if loadErr != "" {
						design.PrimaryButton("pn-missing-retry-btn").
							Size(design.ButtonSm).
							Label("Retry").
							OnClick(func() {
								s.loadInitial()
								s.invalidate()
							}).
							Render(c)
					}
					design.OutlineButton("pn-missing-close-btn").
						Size(design.ButtonSm).
						Label("Close").
						OnClick(func() { s.RequestClose() }).
						Render(c)
				})
		})
}
