package shell

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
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

type backspaceToTitleSetter interface {
	SetOnBackspaceToTitle(fn func())
}

type startFocuser interface {
	FocusStart()
}

type imagePickerSetter interface {
	SetOnPickImageFile(fn func(onPicked func(uploaded *contracts.UploadedBlob, err error)))
}

type attachmentPickerSetter interface {
	SetOnPickAttachmentFile(func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error)))
}

type attachmentOpenerSetter interface {
	SetOnOpenAttachment(fn func(sha256, filename, mimeType string, action editor.AttachmentAction) error)
}

type editorToastSetter interface {
	SetOnToast(fn func(kind, title, detail string))
}

type blobFailedCheckerSetter interface {
	SetOnCheckBlobFailed(fn func(sha256 string) bool)
}

type pendingSwitchSave struct {
	seq         uint64
	noteID      string
	title       string
	rawJSON     json.RawMessage
	ops         *noteops.Service
	prevHadLink bool
}

// editorAccessGate serializes UI-thread mutations/renders of a BlockEditorHandle against
// off-thread debounced autosave JSON snapshots. UI-thread re-entry is permitted via uiDepth;
// trySnapshot returns false immediately while a UI frame owns the gate so rendering never stalls.
// Lock order: always acquire editorAccessGate before App.mu / session mutexes.
type editorAccessGate struct {
	mu           sync.Mutex
	cond         *sync.Cond
	uiDepth      int
	snapshotting bool
}

func (g *editorAccessGate) enterUI() {
	g.mu.Lock()
	for g.snapshotting {
		if g.cond == nil {
			g.cond = sync.NewCond(&g.mu)
		}
		g.cond.Wait()
	}
	g.uiDepth++
	g.mu.Unlock()
}

func (g *editorAccessGate) leaveUI() {
	g.mu.Lock()
	g.uiDepth--
	g.mu.Unlock()
}

func (g *editorAccessGate) withUI(fn func()) {
	g.enterUI()
	defer g.leaveUI()
	fn()
}

func (g *editorAccessGate) trySnapshot(fn func()) bool {
	g.mu.Lock()
	if g.uiDepth > 0 || g.snapshotting {
		g.mu.Unlock()
		return false
	}
	g.snapshotting = true
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.snapshotting = false
		if g.cond != nil {
			g.cond.Broadcast()
		}
		g.mu.Unlock()
	}()
	fn()
	return true
}

const (
	noteDetailCacheCap     = 12
	noteBlobStatusCacheCap = 1024
)

type noteDetailCacheEntry struct {
	noteID      string
	updatedAt   int64
	hasMarkdown bool
	detail      *noteops.NoteDetail
}

// noteDetailLRU is a thread-safe bounded LRU cache (strict leaf lock) storing cloned NoteDetail
// records for recently viewed notes to eliminate repeat SQLite reads on note switching.
type noteDetailLRU struct {
	mu      sync.Mutex
	cap     int
	order   *list.List
	entries map[string]*list.Element
}

func (c *noteDetailLRU) limit() int {
	if c.cap > 0 {
		return c.cap
	}
	return noteDetailCacheCap
}

func sameOptionalInt64(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func cloneNotePropertyValue(v any) any {
	switch tv := v.(type) {
	case []string:
		return append([]string(nil), tv...)
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = cloneNotePropertyValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, item := range tv {
			out[k] = cloneNotePropertyValue(item)
		}
		return out
	default:
		return v
	}
}

func cloneNoteDetail(d *noteops.NoteDetail) *noteops.NoteDetail {
	if d == nil {
		return nil
	}
	cp := *d
	if d.FolderID != nil {
		s := *d.FolderID
		cp.FolderID = &s
	}
	if d.DatabaseID != nil {
		s := *d.DatabaseID
		cp.DatabaseID = &s
	}
	if d.HiddenAt != nil {
		v := *d.HiddenAt
		cp.HiddenAt = &v
	}
	if d.DeletedAt != nil {
		v := *d.DeletedAt
		cp.DeletedAt = &v
	}
	if d.Tags != nil {
		cp.Tags = append([]string(nil), d.Tags...)
	}
	if d.ContentJSON != nil {
		cp.ContentJSON = append(json.RawMessage(nil), d.ContentJSON...)
	}
	if d.BlobHashes != nil {
		cp.BlobHashes = append([]string(nil), d.BlobHashes...)
	}
	if d.Properties != nil {
		props := make(map[string]any, len(d.Properties))
		for k, v := range d.Properties {
			props[k] = cloneNotePropertyValue(v)
		}
		cp.Properties = props
	}
	if d.Backlinks != nil {
		cp.Backlinks = append([]noteops.BacklinkItem(nil), d.Backlinks...)
	}
	if d.Outlinks != nil {
		cp.Outlinks = append([]noteops.OutlinkItem(nil), d.Outlinks...)
	}
	return &cp
}

func (c *noteDetailLRU) get(noteID string, updatedAt int64, requireMarkdown bool) (*noteops.NoteDetail, bool) {
	if noteID == "" || updatedAt <= 0 {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el := c.entries[noteID]
	if el == nil {
		return nil, false
	}
	ent := el.Value.(*noteDetailCacheEntry)
	if ent.detail == nil || ent.updatedAt != updatedAt || (requireMarkdown && !ent.hasMarkdown) {
		return nil, false
	}
	c.order.MoveToFront(el)
	return cloneNoteDetail(ent.detail), true
}

func (c *noteDetailLRU) getMatching(summary noteops.NoteSummary, requireMarkdown bool) (*noteops.NoteDetail, bool) {
	if summary.ID == "" || summary.UpdatedAt <= 0 {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el := c.entries[summary.ID]
	if el == nil {
		return nil, false
	}
	ent := el.Value.(*noteDetailCacheEntry)
	d := ent.detail
	if d == nil ||
		ent.updatedAt != summary.UpdatedAt ||
		(requireMarkdown && !ent.hasMarkdown) ||
		d.Title != summary.Title ||
		d.Excerpt != summary.Excerpt ||
		d.Pinned != summary.Pinned ||
		d.EffectiveHidden != summary.EffectiveHidden ||
		!sameOptionalID(d.FolderID, summary.FolderID) ||
		!sameOptionalID(d.DatabaseID, summary.DatabaseID) ||
		!sameOptionalInt64(d.DeletedAt, summary.DeletedAt) ||
		!sameOptionalInt64(d.HiddenAt, summary.HiddenAt) ||
		!slices.Equal(d.Tags, summary.Tags) {
		return nil, false
	}
	c.order.MoveToFront(el)
	return cloneNoteDetail(d), true
}

func (c *noteDetailLRU) put(detail *noteops.NoteDetail, hasMarkdown bool) {
	if detail == nil || detail.ID == "" {
		return
	}
	cp := cloneNoteDetail(detail)
	lim := c.limit()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]*list.Element, lim)
	}
	if c.order == nil {
		c.order = list.New()
	}
	if el := c.entries[cp.ID]; el != nil {
		ent := el.Value.(*noteDetailCacheEntry)
		ent.updatedAt = cp.UpdatedAt
		ent.hasMarkdown = hasMarkdown
		ent.detail = cp
		c.order.MoveToFront(el)
		return
	}
	ent := &noteDetailCacheEntry{
		noteID:      cp.ID,
		updatedAt:   cp.UpdatedAt,
		hasMarkdown: hasMarkdown,
		detail:      cp,
	}
	c.entries[cp.ID] = c.order.PushFront(ent)
	for c.order.Len() > lim {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.order.Remove(back)
		delete(c.entries, back.Value.(*noteDetailCacheEntry).noteID)
	}
}

func (c *noteDetailLRU) updateBacklinks(noteID string, backlinks []noteops.BacklinkItem) {
	if noteID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.entries[noteID]; el != nil {
		ent := el.Value.(*noteDetailCacheEntry)
		if ent.detail != nil {
			ent.detail.Backlinks = append([]noteops.BacklinkItem(nil), backlinks...)
		}
	}
}

func (c *noteDetailLRU) delete(noteID string) {
	if noteID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.entries[noteID]; el != nil {
		c.order.Remove(el)
		delete(c.entries, noteID)
	}
}

func (c *noteDetailLRU) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.order != nil {
		c.order.Init()
	}
	clear(c.entries)
}

func (c *noteDetailLRU) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

type noteViewHooks struct {
	pickImageFn           func(onPicked func(uploaded *contracts.UploadedBlob, err error))
	pickAttachmentFn      func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error))
	openAttachmentFn      func(sha256, filename, mimeType string, action editor.AttachmentAction) error
	blobChecked           map[string]bool
	blobCheckedOrder      []string
	blobFailed            map[string]bool
	blobFailedOrder       []string
	loadErrNoteID         string
	loadErrMsg            string
	toastedErrKey         string
	attachedBoardsNoteID  string
	attachedBoardsSnapVer uint64
	attachedBoardsSnapLen int
	attachedBoards        []model.WhiteboardSummary
	lastCommentsNoteID    string
	lastAppCommentsVer    uint64
	noteCommentsVer       uint64
}

func markBoundedBlobSet(set map[string]bool, order *[]string, sha string, limit int) {
	if sha == "" || limit <= 0 || set[sha] {
		return
	}
	ord := *order
	for len(set) >= limit {
		if len(ord) > 0 {
			oldest := ord[0]
			ord[0] = ""
			ord = ord[1:]
			delete(set, oldest)
			continue
		}
		for k := range set {
			delete(set, k)
			break
		}
	}
	if cap(ord) > limit*2 && len(ord) <= limit {
		compacted := make([]string, len(ord), limit)
		copy(compacted, ord)
		ord = compacted
	}
	set[sha] = true
	*order = append(ord, sha)
}

func (a *App) clearNoteBlobStatusCache() {
	noteViewHooksMu.Lock()
	if h := noteViewHookMap[a]; h != nil {
		clear(h.blobChecked)
		clear(h.blobFailed)
		h.blobCheckedOrder = nil
		h.blobFailedOrder = nil
	}
	noteViewHooksMu.Unlock()
}

func (a *App) activeNoteCommentsVersion(noteID string) uint64 {
	a.mu.Lock()
	appVer := a.noteCommentsVer
	a.mu.Unlock()
	hooks := a.noteHooks()
	noteViewHooksMu.Lock()
	defer noteViewHooksMu.Unlock()
	if hooks.noteCommentsVer == 0 || hooks.lastCommentsNoteID != noteID || hooks.lastAppCommentsVer != appVer {
		hooks.noteCommentsVer++
		hooks.lastCommentsNoteID = noteID
		hooks.lastAppCommentsVer = appVer
	}
	return hooks.noteCommentsVer
}

var (
	noteViewHooksMu      sync.Mutex
	noteViewHookMap      = make(map[*App]*noteViewHooks)
	failedSwitchSavesMu  sync.Mutex // strict leaf lock; never acquire a.mu or a.switchSaveMu while held
	failedSwitchSavesMap = make(map[*App]map[string]pendingSwitchSave)
)

func (a *App) recordFailedSwitchSave(job pendingSwitchSave) {
	if job.noteID == "" {
		return
	}
	cp := job
	cp.rawJSON = append(json.RawMessage(nil), job.rawJSON...)
	failedSwitchSavesMu.Lock()
	perApp := failedSwitchSavesMap[a]
	if perApp == nil {
		perApp = make(map[string]pendingSwitchSave, 2)
		failedSwitchSavesMap[a] = perApp
	}
	if cur, exists := perApp[cp.noteID]; !exists || cp.seq >= cur.seq {
		perApp[cp.noteID] = cp
	}
	failedSwitchSavesMu.Unlock()
}

func (a *App) getFailedSwitchSave(noteID string) (pendingSwitchSave, bool) {
	if noteID == "" {
		return pendingSwitchSave{}, false
	}
	failedSwitchSavesMu.Lock()
	var (
		job pendingSwitchSave
		ok  bool
	)
	if perApp := failedSwitchSavesMap[a]; perApp != nil {
		job, ok = perApp[noteID]
	}
	failedSwitchSavesMu.Unlock()
	if ok {
		job.rawJSON = append(json.RawMessage(nil), job.rawJSON...)
	}
	return job, ok
}

func (a *App) clearFailedSwitchSave(noteID string, maxSeq uint64) {
	if noteID == "" {
		return
	}
	failedSwitchSavesMu.Lock()
	if perApp := failedSwitchSavesMap[a]; perApp != nil {
		if cur, exists := perApp[noteID]; exists && (maxSeq == 0 || cur.seq <= maxSeq) {
			delete(perApp, noteID)
			if len(perApp) == 0 {
				delete(failedSwitchSavesMap, a)
			}
		}
	}
	failedSwitchSavesMu.Unlock()
}

func (a *App) currentSwitchSaveSeq() uint64 {
	a.switchSaveMu.Lock()
	seq := a.switchSaveSeq
	a.switchSaveMu.Unlock()
	return seq
}

func (a *App) nextFailedSwitchSaveJob(noteID, title string, rawJSON json.RawMessage, ops *noteops.Service) pendingSwitchSave {
	a.switchSaveMu.Lock()
	a.switchSaveSeq++
	seq := a.switchSaveSeq
	a.switchSaveMu.Unlock()
	return pendingSwitchSave{
		seq:     seq,
		noteID:  noteID,
		title:   title,
		rawJSON: append(json.RawMessage(nil), rawJSON...),
		ops:     ops,
	}
}

func (a *App) showToastUndo(title, undoLabel string, undoFn func()) {
	lbl := strings.TrimSpace(undoLabel)
	if lbl == "" {
		lbl = "Undo"
	}
	t := design.NewToast(design.ToastInfo, title)
	if undoFn != nil {
		t.Action(lbl, undoFn)
	}
	a.toaster.Show(t)
	a.st.Invalidate()
}

func (a *App) showToastErrorRetry(title, detail string, retryFn func()) {
	t := design.NewToast(design.ToastError, title)
	if strings.TrimSpace(detail) != "" {
		t.Description(detail)
	}
	if retryFn != nil {
		t.Action("Retry", retryFn)
	}
	a.toaster.Show(t)
	a.st.Invalidate()
}

func (a *App) retryFailedSwitchSave(fallback pendingSwitchSave) {
	a.mu.Lock()
	closed := a.closed
	isActive := a.activeNoteID == fallback.noteID
	isDirty := a.noteDirty
	a.mu.Unlock()
	if closed {
		return
	}
	if isActive && isDirty {
		go a.persistPendingNote(fallback.noteID)
		return
	}
	job := fallback
	if latestFailed, ok := a.getFailedSwitchSave(fallback.noteID); ok {
		job = latestFailed
	}
	if job.noteID == "" || job.ops == nil {
		return
	}
	a.enqueueSwitchSave(job.noteID, job.title, append(json.RawMessage(nil), job.rawJSON...), job.ops)
}

func (a *App) noteHooks() *noteViewHooks {
	noteViewHooksMu.Lock()
	defer noteViewHooksMu.Unlock()
	h := noteViewHookMap[a]
	if h == nil {
		h = &noteViewHooks{
			blobChecked: make(map[string]bool),
			blobFailed:  make(map[string]bool),
		}
		noteViewHookMap[a] = h
	}
	return h
}

// SetPickImageFunc overrides the native image file picker callback (primarily for tests).
func (a *App) SetPickImageFunc(fn func(onPicked func(uploaded *contracts.UploadedBlob, err error))) {
	h := a.noteHooks()
	noteViewHooksMu.Lock()
	h.pickImageFn = fn
	noteViewHooksMu.Unlock()
}

// SetPickAttachmentFunc overrides the native attachment file picker callback (primarily for tests).
func (a *App) SetPickAttachmentFunc(fn func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error))) {
	h := a.noteHooks()
	noteViewHooksMu.Lock()
	h.pickAttachmentFn = fn
	noteViewHooksMu.Unlock()
}

// SetOpenAttachmentFunc overrides the attachment open/reveal callback (primarily for tests).
func (a *App) SetOpenAttachmentFunc(fn func(sha256, filename, mimeType string, action editor.AttachmentAction) error) {
	h := a.noteHooks()
	noteViewHooksMu.Lock()
	h.openAttachmentFn = fn
	noteViewHooksMu.Unlock()
}

func (a *App) pickImageFileForEditor(onPicked func(uploaded *contracts.UploadedBlob, err error)) {
	a.pickImageFileWithUpload(a.uploadBlob, onPicked)
}

func (a *App) pickImageFileWithUpload(
	uploadFn func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error),
	onPicked func(uploaded *contracts.UploadedBlob, err error),
) {
	if onPicked == nil {
		return
	}
	if uploadFn == nil {
		uploadFn = a.uploadBlob
	}
	h := a.noteHooks()
	noteViewHooksMu.Lock()
	custom := h.pickImageFn
	noteViewHooksMu.Unlock()
	if custom != nil {
		custom(onPicked)
		return
	}

	go func() {
		var (
			paths    []string
			err      error
			panicHit bool
		)
		func() {
			defer func() {
				if recover() != nil {
					panicHit = true
				}
			}()
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:    "Choose image",
				Multiple: false,
				Filters: []mygo.FileFilter{{
					Name:       "Images",
					MIMETypes:  []string{"image/*"},
					Extensions: []string{"png", "jpg", "jpeg", "gif", "webp", "bmp", "svg"},
				}},
			})
		}()
		if panicHit || err != nil || len(paths) == 0 {
			if err != nil {
				onPicked(nil, err)
			}
			return
		}
		p := paths[0]
		data, readErr := os.ReadFile(p)
		if readErr != nil {
			onPicked(nil, readErr)
			return
		}
		if len(data) == 0 {
			onPicked(nil, fmt.Errorf("selected image file is empty"))
			return
		}
		name := filepath.Base(p)
		mimeType := http.DetectContentType(data)
		if strings.EqualFold(filepath.Ext(name), ".svg") {
			mimeType = "image/svg+xml"
		} else if !strings.HasPrefix(strings.ToLower(mimeType), "image/") {
			if byExt := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); strings.HasPrefix(strings.ToLower(byExt), "image/") {
				mimeType = byExt
			} else {
				onPicked(nil, fmt.Errorf("%s is not a supported image", name))
				return
			}
		}
		uploaded, upErr := uploadFn(name, mimeType, data)
		if upErr != nil {
			onPicked(nil, upErr)
			return
		}
		onPicked(uploaded, nil)
	}()
}

func (a *App) pickAttachmentFileForEditor(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error)) {
	a.pickAttachmentFileWithUpload(a.uploadBlob, onPicked)
}

func (a *App) pickAttachmentFileWithUpload(
	uploadFn func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error),
	onPicked func(uploaded *contracts.UploadedBlob, filename string, err error),
) {
	if onPicked == nil {
		return
	}
	if uploadFn == nil {
		uploadFn = a.uploadBlob
	}
	h := a.noteHooks()
	noteViewHooksMu.Lock()
	custom := h.pickAttachmentFn
	noteViewHooksMu.Unlock()
	if custom != nil {
		custom(onPicked)
		return
	}

	go func() {
		var (
			paths    []string
			err      error
			panicHit bool
		)
		func() {
			defer func() {
				if recover() != nil {
					panicHit = true
				}
			}()
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:    "Choose file",
				Multiple: false,
			})
		}()
		if panicHit || err != nil || len(paths) == 0 {
			if err != nil {
				onPicked(nil, "", err)
			}
			return
		}
		p := paths[0]
		name := filepath.Base(p)
		data, readErr := os.ReadFile(p)
		if readErr != nil {
			onPicked(nil, name, readErr)
			return
		}
		if len(data) == 0 {
			onPicked(nil, name, fmt.Errorf("selected file is empty"))
			return
		}
		mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
		if mimeType == "" {
			mimeType = http.DetectContentType(data)
		}
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		uploaded, upErr := uploadFn(name, mimeType, data)
		if upErr != nil {
			onPicked(nil, name, upErr)
			return
		}
		onPicked(uploaded, name, nil)
	}()
}

func wireEditorAttachmentPicker(
	ed contracts.BlockEditorHandle,
	pickAttFn func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error)),
) {
	if ed == nil || pickAttFn == nil {
		return
	}
	if setter, ok := ed.(attachmentPickerSetter); ok {
		setter.SetOnPickAttachmentFile(pickAttFn)
	}
}

func (a *App) openAttachmentBytes(sha, filename string, data []byte, action editor.AttachmentAction) error {
	safeName := filepath.Base(strings.TrimSpace(filename))
	if safeName == "" || safeName == "." || safeName == string(filepath.Separator) {
		safeName = sha[:min(12, len(sha))]
	}
	outDir := filepath.Join(os.TempDir(), "mote-attachments", sha[:min(12, len(sha))])
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return err
	}
	outPath := filepath.Join(outDir, safeName)
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		return err
	}

	if action == editor.AttachmentActionReveal {
		var panicHit bool
		func() {
			defer func() {
				if recover() != nil {
					panicHit = true
				}
			}()
			mygo.Shell.ShowItemInFolder(outPath)
		}()
		if panicHit {
			a.saveFileWithDialog(safeName, data, "Attachment", nil)
		}
		return nil
	}

	var openErr error
	var panicHit bool
	func() {
		defer func() {
			if recover() != nil {
				panicHit = true
			}
		}()
		openErr = mygo.Shell.OpenPath(outPath)
	}()
	if panicHit {
		return fmt.Errorf("cannot open attachment in headless mode")
	}
	return openErr
}

func (a *App) openAttachmentForEditor(sha, filename, mimeType string, action editor.AttachmentAction) error {
	h := a.noteHooks()
	noteViewHooksMu.Lock()
	custom := h.openAttachmentFn
	noteViewHooksMu.Unlock()
	if custom != nil {
		return custom(sha, filename, mimeType, action)
	}

	blobSvc := a.st.BlobService()
	if blobSvc == nil {
		return fmt.Errorf("blob service unavailable")
	}
	data, _, err := blobSvc.ReadBytes(context.Background(), sha)
	if err != nil {
		return err
	}
	return a.openAttachmentBytes(sha, filename, data, action)
}

func (a *App) isBlobUnavailableForEditor(sha string) bool {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if sha == "" {
		return false
	}
	h := a.noteHooks()
	noteViewHooksMu.Lock()
	if h.blobFailed[sha] {
		noteViewHooksMu.Unlock()
		return true
	}
	if h.blobChecked[sha] {
		noteViewHooksMu.Unlock()
		return false
	}
	blobSvc := a.st.BlobService()
	if blobSvc == nil {
		noteViewHooksMu.Unlock()
		return false
	}
	if h.blobChecked == nil {
		h.blobChecked = make(map[string]bool)
	}
	markBoundedBlobSet(h.blobChecked, &h.blobCheckedOrder, sha, noteBlobStatusCacheCap)
	noteViewHooksMu.Unlock()

	go func() {
		ctx := context.Background()
		meta, err := blobSvc.GetMetadata(ctx, sha)
		if err == nil {
			var rc io.ReadCloser
			rc, _, err = blobSvc.Open(ctx, meta)
			if rc != nil {
				_ = rc.Close()
			}
		}
		if err != nil {
			if a.isClosed() {
				return
			}
			noteViewHooksMu.Lock()
			if noteViewHookMap[a] == h {
				if h.blobFailed == nil {
					h.blobFailed = make(map[string]bool)
				}
				markBoundedBlobSet(h.blobFailed, &h.blobFailedOrder, sha, noteBlobStatusCacheCap)
			}
			noteViewHooksMu.Unlock()
			if !a.isClosed() && a.st != nil {
				a.st.Invalidate()
			}
		}
	}()
	return false
}

func wireEditorDirectActions(
	ed contracts.BlockEditorHandle,
	pickFn func(onPicked func(uploaded *contracts.UploadedBlob, err error)),
	openAttFn func(sha, filename, mimeType string, action editor.AttachmentAction) error,
	checkFailedFn func(sha string) bool,
	toastFn func(kind, title, detail string),
) {
	if ed == nil {
		return
	}
	if pickFn != nil {
		if setter, ok := ed.(imagePickerSetter); ok {
			setter.SetOnPickImageFile(pickFn)
		}
	}
	if openAttFn != nil {
		if setter, ok := ed.(attachmentOpenerSetter); ok {
			setter.SetOnOpenAttachment(openAttFn)
		}
	}
	if toastFn != nil {
		if setter, ok := ed.(editorToastSetter); ok {
			setter.SetOnToast(toastFn)
		}
	}
	if checkFailedFn != nil {
		if setter, ok := ed.(blobFailedCheckerSetter); ok {
			setter.SetOnCheckBlobFailed(checkFailedFn)
		}
	}
}

func (a *App) wireNoteEditorDirectActions(ed contracts.BlockEditorHandle) {
	wireEditorDirectActions(
		ed,
		a.pickImageFileForEditor,
		a.openAttachmentForEditor,
		a.isBlobUnavailableForEditor,
		func(kind, title, detail string) {
			switch kind {
			case "error":
				a.ToastError(title, detail)
			case "success":
				a.ToastSuccess(title, detail)
			default:
				a.ToastInfo(title)
			}
		},
	)
	wireEditorAttachmentPicker(ed, a.pickAttachmentFileForEditor)
}

func sanitizeTitleNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return s
}

func focusEditorStart(ed contracts.BlockEditorHandle) {
	if ed == nil {
		return
	}
	if sf, ok := ed.(startFocuser); ok {
		sf.FocusStart()
		return
	}
	ed.Focus()
}

func (a *App) ensureNoteLoaded(noteID string, forceReload bool) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	curID, hasNote := a.currentActiveNoteID()
	if !forceReload && curID == id && hasNote {
		return
	}
	if curID != "" && curID != id {
		a.flushActiveNoteAsyncForSwitch()
	}

	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	h := a.noteHooks()
	var detail *noteops.NoteDetail
	if !forceReload {
		if summary, ok := a.st.FindNoteAny(id); ok {
			if cached, hit := a.noteDetailCache.getMatching(summary, false); hit {
				detail = cached
			}
		}
	}
	if detail == nil {
		var err error
		detail, err = ops.GetNoteSkipMarkdown(context.Background(), id)
		if err != nil {
			if errors.Is(err, noteops.ErrNotFound) {
				a.noteDetailCache.delete(id)
				noteViewHooksMu.Lock()
				if h.loadErrNoteID == id {
					h.loadErrNoteID = ""
					h.loadErrMsg = ""
				}
				noteViewHooksMu.Unlock()
				return
			}
			errMsg := err.Error()
			errKey := id + "\x00" + errMsg
			shouldToast := false
			noteViewHooksMu.Lock()
			h.loadErrNoteID = id
			h.loadErrMsg = errMsg
			if h.toastedErrKey != errKey {
				h.toastedErrKey = errKey
				shouldToast = true
			}
			noteViewHooksMu.Unlock()
			if shouldToast {
				a.ToastError("Failed to load note", errMsg)
			}
			return
		}
		if detail == nil {
			return
		}
		a.noteDetailCache.put(detail, false)
	}
	noteViewHooksMu.Lock()
	h.loadErrNoteID = ""
	h.loadErrMsg = ""
	h.toastedErrKey = ""
	noteViewHooksMu.Unlock()
	diskTitle := detail.Title
	diskJSON := detail.ContentJSON
	if len(bytes.TrimSpace(diskJSON)) == 0 {
		diskJSON = tiptap.EmptyDocBytes()
	}
	diskJSONCopy := append(json.RawMessage(nil), diskJSON...)
	pending, isFailedPending, hasPending := a.switchSaveOverlayFor(detail.ID)
	if hasPending {
		overlaid := *detail
		overlaid.Title = pending.title
		overlaid.ContentJSON = append(json.RawMessage(nil), pending.rawJSON...)
		detail = &overlaid
	}
	a.loadNoteDetailIntoEditor(detail)
	if hasPending {
		a.mu.Lock()
		if a.activeNoteID == detail.ID {
			a.noteLastSavedTitle = diskTitle
			a.noteLastSavedJSON = diskJSONCopy
			a.noteLastSavedVer++
			if isFailedPending {
				a.noteDirty = true
				a.notePendingTitle = pending.title
				a.notePendingJSON = append(json.RawMessage(nil), pending.rawJSON...)
				a.notePendingFromEditor = false
				a.noteContentVer++
			}
		}
		a.mu.Unlock()
		if isFailedPending && a.noteEditor == nil {
			a.noteExtVer++
		}
	}
}

func (a *App) loadNoteDetailIntoEditor(detail *noteops.NoteDetail) {
	if detail == nil {
		return
	}
	rawJSON := detail.ContentJSON
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}

	a.mu.Lock()
	prevLoadedID := a.activeNoteID
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
		a.noteSaveTimer = nil
	}
	rawCopy := append(json.RawMessage(nil), rawJSON...)
	a.activeNoteID = detail.ID
	a.activeNote = detail
	a.noteTitle = detail.Title
	a.noteLastSavedTitle = detail.Title
	a.noteLastSavedJSON = rawCopy
	a.noteLastSavedVer++
	a.notePendingTitle = detail.Title
	a.notePendingJSON = rawCopy
	a.notePendingFromEditor = false
	a.noteSaveDue = false
	a.noteSaveTimerGen++
	a.noteContentVer++
	a.noteSavingTitle = ""
	a.noteSavingJSON = nil
	a.noteDirty = false
	a.noteSaving = false
	a.noteSavingCount = 0
	a.extReloadNote = nil
	a.noteBacklinks = append([]noteops.BacklinkItem{}, detail.Backlinks...)
	a.noteBacklinksID = detail.ID
	a.mu.Unlock()

	a.reloadNoteCommentsOnOpen(detail.ID)

	if a.noteEditor != nil {
		a.noteEditorGate.withUI(func() {
			a.noteEditor.SetDocument(detail.ID, rawJSON)
		})
	}
	if prevLoadedID != detail.ID {
		a.switchDrawerCommentDraftNote(prevLoadedID, detail.ID)
		a.activeCommentThreadID = ""
		a.pageCommentComposerOpen = false
		a.pageReplyOpenID = ""
		cs := a.colState()
		cs.showHiddenRecordProps = false
	}
}

func (a *App) activeNoteCollectionDB() (model.Database, bool) {
	noteID, activeNote := a.currentActiveNote()
	var dbID string
	if activeNote != nil && activeNote.DatabaseID != nil {
		dbID = strings.TrimSpace(*activeNote.DatabaseID)
	} else if noteID != "" {
		if sum, ok := a.st.FindNote(noteID); ok && sum.DatabaseID != nil {
			dbID = strings.TrimSpace(*sum.DatabaseID)
		}
	}
	if dbID == "" {
		return model.Database{}, false
	}
	return a.st.FindDatabase(dbID)
}

func (a *App) markActiveNoteDirty(noteID string) {
	if a.st == nil || a.st.NoteOps() == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	a.mu.Lock()
	if a.closed || a.activeNoteID != noteID {
		a.mu.Unlock()
		return
	}
	promotedDraft := false
	if a.ephemeralBlankNoteID == noteID {
		a.ephemeralBlankNoteID = ""
		promotedDraft = true
	}
	a.notePendingTitle = a.noteTitle
	a.notePendingFromEditor = true
	a.noteSaveDue = false
	a.noteContentVer++
	a.noteDirty = true
	a.noteSaveTimerGen++
	gen := a.noteSaveTimerGen
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
	}
	a.noteSaveTimer = time.AfterFunc(noteAutosaveDebounce, func() {
		a.onNoteAutosaveTimer(noteID, gen)
	})
	sameInSplit := a.split.open && a.split.noteID == noteID && a.split.note != nil
	curTitle := a.noteTitle
	a.mu.Unlock()
	if sameInSplit && a.noteEditor != nil {
		if liveJSON := a.noteEditor.GetDocumentJSON(); len(liveJSON) > 0 {
			a.syncSplitEditorFromPrimary(noteID, curTitle, liveJSON, false)
		}
	}
	if promotedDraft && a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) markActiveNoteTitleDirty(noteID, title string, fallbackJSON json.RawMessage) {
	if a.st == nil || a.st.NoteOps() == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	a.mu.Lock()
	if a.closed || a.activeNoteID != noteID {
		a.mu.Unlock()
		return
	}
	if !a.notePendingFromEditor {
		curJSON := a.notePendingJSON
		if len(curJSON) == 0 {
			curJSON = a.noteLastSavedJSON
		}
		a.mu.Unlock()
		if len(curJSON) == 0 {
			if a.noteEditor != nil {
				a.noteEditorGate.withUI(func() {
					curJSON = a.noteEditor.GetDocumentJSON()
				})
			} else {
				curJSON = fallbackJSON
			}
		}
		a.scheduleNoteSave(noteID, title, curJSON)
		return
	}
	promotedDraft := false
	if a.ephemeralBlankNoteID == noteID {
		a.ephemeralBlankNoteID = ""
		promotedDraft = true
	}
	a.notePendingTitle = title
	a.noteSaveDue = false
	a.noteContentVer++
	a.noteDirty = true
	a.noteSaveTimerGen++
	gen := a.noteSaveTimerGen
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
	}
	a.noteSaveTimer = time.AfterFunc(noteAutosaveDebounce, func() {
		a.onNoteAutosaveTimer(noteID, gen)
	})
	sameInSplit := a.split.open && a.split.noteID == noteID && a.split.note != nil
	curTitle := a.noteTitle
	a.mu.Unlock()
	if sameInSplit && a.noteEditor != nil {
		if liveJSON := a.noteEditor.GetDocumentJSON(); len(liveJSON) > 0 {
			a.syncSplitEditorFromPrimary(noteID, curTitle, liveJSON, false)
		}
	}
	if promotedDraft && a.st != nil {
		a.st.Invalidate()
	}
}

// pullActiveNoteEditorJSON materializes deferred BlockEditor JSON into notePendingJSON.
// Callers MUST own a.noteEditorGate (via enterUI/withUI or trySnapshot) and MUST NOT hold a.mu.
func (a *App) pullActiveNoteEditorJSON(noteID string, forceWhenEmpty bool) {
	if strings.TrimSpace(noteID) == "" {
		return
	}
	a.mu.Lock()
	need := !a.closed && a.activeNoteID == noteID && (a.notePendingFromEditor || (forceWhenEmpty && len(a.notePendingJSON) == 0))
	ed := a.noteEditor
	a.mu.Unlock()
	if !need || ed == nil {
		return
	}
	raw := ed.GetDocumentJSON()
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = tiptap.EmptyDocBytes()
	}
	rawCopy := append(json.RawMessage(nil), raw...)
	hasPendingSwitch := a.hasPendingSwitchSave(noteID)
	a.mu.Lock()
	if !a.closed && a.activeNoteID == noteID {
		if a.notePendingFromEditor {
			a.notePendingJSON = rawCopy
			a.notePendingFromEditor = false
			if a.noteDirty && a.noteSavingCount == 0 && !hasPendingSwitch && a.ephemeralBlankNoteID != noteID && a.notePendingTitle == a.noteLastSavedTitle && bytes.Equal(rawCopy, a.noteLastSavedJSON) {
				a.noteDirty = false
			}
		} else if forceWhenEmpty && len(a.notePendingJSON) == 0 {
			a.notePendingJSON = rawCopy
		}
	}
	a.mu.Unlock()
}

func (a *App) onNoteAutosaveTimer(noteID string, gen uint64) {
	a.mu.Lock()
	if a.closed || a.activeNoteID != noteID || a.noteSaveTimerGen != gen || !a.noteDirty {
		a.mu.Unlock()
		return
	}
	needPull := a.notePendingFromEditor
	a.mu.Unlock()

	if needPull {
		ok := a.noteEditorGate.trySnapshot(func() {
			a.pullActiveNoteEditorJSON(noteID, false)
		})
		if !ok {
			a.mu.Lock()
			if !a.closed && a.activeNoteID == noteID && a.noteSaveTimerGen == gen && a.noteDirty {
				a.noteSaveDue = true
			}
			a.mu.Unlock()
			if a.st != nil {
				a.st.Invalidate()
			}
			return
		}
	}
	a.persistPendingNote(noteID)
}

func (a *App) drainDueNoteAutosave() {
	a.mu.Lock()
	if a.closed || !a.noteSaveDue {
		a.mu.Unlock()
		return
	}
	noteID := a.activeNoteID
	a.noteSaveDue = false
	a.mu.Unlock()

	if noteID == "" {
		return
	}
	a.noteEditorGate.withUI(func() {
		a.pullActiveNoteEditorJSON(noteID, false)
	})
	go a.persistPendingNote(noteID)
}

func (a *App) scheduleNoteSave(noteID, title string, contentJSON json.RawMessage) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	a.mu.Lock()
	if a.closed || a.activeNoteID != noteID {
		a.mu.Unlock()
		return
	}
	if a.ephemeralBlankNoteID != noteID && !a.notePendingFromEditor {
		if !a.noteDirty && title == a.noteLastSavedTitle && bytes.Equal(contentJSON, a.noteLastSavedJSON) {
			a.mu.Unlock()
			return
		}
		if a.noteDirty && a.noteSaveTimer != nil && title == a.notePendingTitle && bytes.Equal(contentJSON, a.notePendingJSON) {
			a.mu.Unlock()
			return
		}
	}
	jsonCopy := append(json.RawMessage(nil), contentJSON...)
	promotedDraft := false
	if a.ephemeralBlankNoteID == noteID {
		a.ephemeralBlankNoteID = ""
		promotedDraft = true
	}
	a.notePendingTitle = title
	a.notePendingJSON = jsonCopy
	a.notePendingFromEditor = false
	a.noteSaveDue = false
	a.noteContentVer++
	a.noteDirty = true
	a.noteSaveTimerGen++
	gen := a.noteSaveTimerGen
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
	}
	a.noteSaveTimer = time.AfterFunc(noteAutosaveDebounce, func() {
		a.onNoteAutosaveTimer(noteID, gen)
	})
	sameInSplit := a.split.open && a.split.noteID == noteID && a.split.note != nil
	a.mu.Unlock()
	if sameInSplit && len(jsonCopy) > 0 {
		a.syncSplitEditorFromPrimary(noteID, title, jsonCopy, false)
	}
	if promotedDraft && a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) persistPendingNote(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}

	a.mu.Lock()
	if a.closed || a.activeNoteID != noteID || !a.noteDirty {
		a.mu.Unlock()
		return
	}
	prevHadLink := bytes.Contains(a.noteLastSavedJSON, noteLinkMarkerBytes)
	title := a.notePendingTitle
	rawJSON := a.notePendingJSON
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}
	a.noteDirty = false
	a.noteSavingCount++
	a.noteSaving = true
	a.noteSavingTitle = title
	a.noteSavingJSON = rawJSON
	a.noteSaveTimer = nil
	a.mu.Unlock()
	a.st.Invalidate()

	_ = a.drainPendingSwitchSaves(noteID)
	seqBefore := a.currentSwitchSaveSeq()

	titleVal := title
	jsonVal := json.RawMessage(rawJSON)
	updated, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
		Title:        &titleVal,
		ContentJSON:  &jsonVal,
		SkipMarkdown: true,
	})
	postSaveSeq := a.currentBrokerSeq()

	var (
		savedJSON            json.RawMessage
		shouldReloadComments bool
		brokerActive         bool
		failedWhileAway      bool
		closed               bool
	)
	a.mu.Lock()
	closed = a.closed
	if err == nil && updated != nil && a.activeNoteID == noteID {
		savedJSON = updated.ContentJSON
		if len(bytes.TrimSpace(savedJSON)) == 0 {
			savedJSON = tiptap.EmptyDocBytes()
		}
		savedCopy := append(json.RawMessage(nil), savedJSON...)
		a.activeNote = updated
		a.noteLastSavedTitle = updated.Title
		a.noteLastSavedJSON = savedCopy
		a.noteLastSavedVer++
		a.noteBacklinks = append([]noteops.BacklinkItem{}, updated.Backlinks...)
		a.noteBacklinksID = updated.ID
		if !a.noteDirty {
			a.notePendingTitle = updated.Title
			a.notePendingJSON = savedCopy
			a.notePendingFromEditor = false
		}
		a.noteContentVer++
		if a.extReloadNote != nil && a.extReloadNote.ID == noteID {
			a.extReloadNote = nil
		}
	} else if err != nil && !closed {
		if a.activeNoteID == noteID {
			if !a.noteDirty {
				a.noteDirty = true
				a.notePendingTitle = title
				a.notePendingJSON = rawJSON
				a.notePendingFromEditor = false
				a.noteContentVer++
			}
		} else {
			failedWhileAway = true
		}
	}
	if err == nil {
		brokerActive = a.brokerActive
		commentsChanged := updated != nil && updated.CommentsChanged
		shouldReloadComments = (a.activeNoteID == noteID &&
			(commentsChanged ||
				a.activeNoteCommentsID != noteID ||
				len(a.activeNoteComments) > 0 ||
				bytes.Contains(rawJSON, commentMarkBytes) ||
				bytes.Contains(savedJSON, commentMarkBytes))) ||
			(a.peekNoteCommentsID == noteID && (commentsChanged || len(a.peekNoteComments) > 0))
	}
	a.noteSavingCount--
	if a.noteSavingCount <= 0 {
		a.noteSavingCount = 0
		a.noteSaving = false
		a.noteSavingTitle = ""
		a.noteSavingJSON = nil
	}
	a.mu.Unlock()

	if err != nil {
		if failedWhileAway {
			retryJob := a.nextFailedSwitchSaveJob(noteID, title, rawJSON, ops)
			a.recordFailedSwitchSave(retryJob)
			a.showToastErrorRetry("Autosave failed", err.Error(), func() {
				a.retryFailedSwitchSave(retryJob)
			})
			return
		}
		a.ToastError("Autosave failed", err.Error())
		return
	}
	a.clearFailedSwitchSave(noteID, seqBefore)
	linksTouched := prevHadLink || bytes.Contains(rawJSON, noteLinkMarkerBytes) || (updated != nil && bytes.Contains(updated.ContentJSON, noteLinkMarkerBytes))
	if linksTouched {
		a.noteDetailCache.clear()
	} else {
		a.noteDetailCache.delete(noteID)
	}
	a.searchHeadingLRU.invalidateNote(noteID)
	if updated != nil {
		a.syncSplitEditorFromPrimary(noteID, updated.Title, savedJSON, true)
	}
	if updated != nil && a.st != nil {
		patchSeq := postSaveSeq
		if updated.CommentsChanged || linksTouched {
			patchSeq = 0
		}
		a.st.PatchNoteSummary(updated.NoteSummary, patchSeq)
	}
	if shouldReloadComments {
		a.reloadNoteComments(noteID)
	}
	if a.st.Broker() == nil || !brokerActive {
		a.st.RefreshAsync()
	}
	a.st.Invalidate()
}

var commentMarkBytes = []byte(`"comment"`)

// flushActiveNote synchronously flushes the block editor buffer and persists pending changes
// while keeping comment metadata synced if the note remains active.
func (a *App) flushActiveNote() error {
	return a.flushActiveNoteWithOptions(true)
}

// flushActiveNoteForSwitch flushes pending changes when navigating away from, hiding, deleting,
// or closing the active note, skipping redundant synchronous comment reloads for the outgoing note.
func (a *App) flushActiveNoteForSwitch() error {
	return a.flushActiveNoteWithOptions(false)
}

// flushActiveNoteAsyncForSwitch hands off any pending active-note edit to a single serialized
// background worker so switching documents never stalls the UI thread on SQLite writes.
// Reopening the same note before persistence completes overlays the in-memory snapshot.
func (a *App) flushActiveNoteAsyncForSwitch() {
	curActiveID, _ := a.currentActiveNoteID()
	a.noteEditorGate.withUI(func() {
		if a.noteEditor != nil {
			a.noteEditor.Flush()
		}
		a.pullActiveNoteEditorJSON(curActiveID, true)
	})
	ops := a.st.NoteOps()
	prevPending, prevFailed, hasPrevPending := a.switchSaveOverlayFor(curActiveID)
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	noteID := a.activeNoteID
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
		a.noteSaveTimer = nil
	}
	a.noteSaveDue = false
	a.noteSaveTimerGen++
	dirty := a.noteDirty
	title := a.notePendingTitle
	rawJSON := a.notePendingJSON
	if a.activeNote != nil && a.noteTitle != a.noteLastSavedTitle {
		sameInFlight := hasPrevPending && !prevFailed && noteID == curActiveID && prevPending.title == a.noteTitle
		if !sameInFlight {
			dirty = true
			title = a.noteTitle
		}
	}
	if !dirty || noteID == "" || ops == nil {
		a.mu.Unlock()
		return
	}
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}
	prevHadLink := bytes.Contains(a.noteLastSavedJSON, noteLinkMarkerBytes)
	rawCopy := append(json.RawMessage(nil), rawJSON...)
	// Keep noteLastSavedTitle / noteLastSavedJSON unchanged until the background write succeeds.
	a.noteDirty = false
	a.notePendingFromEditor = false
	a.notePendingTitle = title
	a.notePendingJSON = rawCopy
	a.noteContentVer++
	a.mu.Unlock()

	a.enqueueSwitchSaveWithMeta(noteID, title, rawCopy, ops, prevHadLink)
}

func (a *App) enqueueSwitchSave(noteID, title string, rawJSON json.RawMessage, ops *noteops.Service) {
	a.enqueueSwitchSaveWithMeta(noteID, title, rawJSON, ops, true)
}

func (a *App) enqueueSwitchSaveWithMeta(noteID, title string, rawJSON json.RawMessage, ops *noteops.Service, prevHadLink bool) {
	a.switchSaveMu.Lock()
	if a.switchSaveCond == nil {
		a.switchSaveCond = sync.NewCond(&a.switchSaveMu)
	}
	if a.switchSaveLatest == nil {
		a.switchSaveLatest = make(map[string]pendingSwitchSave, 4)
	}
	if prev, ok := a.switchSaveLatest[noteID]; ok && prev.prevHadLink {
		prevHadLink = true
	}
	a.switchSaveSeq++
	job := pendingSwitchSave{
		seq:         a.switchSaveSeq,
		noteID:      noteID,
		title:       title,
		rawJSON:     rawJSON,
		ops:         ops,
		prevHadLink: prevHadLink,
	}
	a.switchSaveLatest[noteID] = job
	replaced := false
	for i := range a.switchSaveQueue {
		if a.switchSaveQueue[i].noteID == noteID {
			a.switchSaveQueue[i] = job
			replaced = true
			break
		}
	}
	if !replaced {
		a.switchSaveQueue = append(a.switchSaveQueue, job)
	}
	if !a.switchSaveRunning {
		a.switchSaveRunning = true
		go a.runSwitchSaveWorker()
	}
	a.switchSaveMu.Unlock()
	a.clearFailedSwitchSave(noteID, job.seq)
}

func (a *App) runSwitchSaveWorker() {
	for {
		a.switchSaveMu.Lock()
		if len(a.switchSaveQueue) == 0 {
			a.switchSaveRunning = false
			a.switchSaveActiveID = ""
			if a.switchSaveCond != nil {
				a.switchSaveCond.Broadcast()
			}
			a.switchSaveMu.Unlock()
			return
		}
		job := a.switchSaveQueue[0]
		a.switchSaveQueue = a.switchSaveQueue[1:]
		a.switchSaveActiveID = job.noteID
		a.switchSaveMu.Unlock()

		titleVal := job.title
		jsonVal := json.RawMessage(job.rawJSON)
		updated, err := job.ops.UpdateNote(context.Background(), job.noteID, noteops.UpdateNoteInput{
			Title:        &titleVal,
			ContentJSON:  &jsonVal,
			SkipMarkdown: true,
		})
		postSaveSeq := a.currentBrokerSeq()

		superseded := false
		if err != nil {
			// Record the failed snapshot before removing it from switchSaveLatest so reopening the note
			// concurrently can never fall into a window where both maps omit the unsaved edit.
			a.recordFailedSwitchSave(job)
		}

		a.switchSaveMu.Lock()
		if err != nil {
			a.switchSaveLastErr = err
		}
		if cur, ok := a.switchSaveLatest[job.noteID]; ok {
			if cur.seq == job.seq {
				delete(a.switchSaveLatest, job.noteID)
			} else if cur.seq > job.seq {
				superseded = true
			}
		}
		a.switchSaveActiveID = ""
		if a.switchSaveCond != nil {
			a.switchSaveCond.Broadcast()
		}
		a.switchSaveMu.Unlock()

		restoredToActive := false
		a.mu.Lock()
		closed := a.closed
		if err == nil && updated != nil && a.activeNoteID == job.noteID {
			savedJSON := updated.ContentJSON
			if len(bytes.TrimSpace(savedJSON)) == 0 {
				savedJSON = tiptap.EmptyDocBytes()
			}
			savedCopy := append(json.RawMessage(nil), savedJSON...)
			a.activeNote = updated
			a.noteLastSavedTitle = updated.Title
			a.noteLastSavedJSON = savedCopy
			a.noteLastSavedVer++
			if !a.noteDirty {
				a.notePendingTitle = updated.Title
				a.notePendingJSON = savedCopy
				a.notePendingFromEditor = false
			}
			a.noteContentVer++
		} else if err != nil && !closed && !superseded {
			if a.activeNoteID == job.noteID && !a.noteDirty {
				a.noteDirty = true
				a.notePendingTitle = job.title
				a.notePendingJSON = job.rawJSON
				a.notePendingFromEditor = false
				a.noteContentVer++
				restoredToActive = true
			}
		}
		a.mu.Unlock()

		if err == nil || closed || superseded || restoredToActive {
			a.clearFailedSwitchSave(job.noteID, job.seq)
		}
		if err == nil {
			linksTouched := job.prevHadLink || bytes.Contains(job.rawJSON, noteLinkMarkerBytes) || (updated != nil && bytes.Contains(updated.ContentJSON, noteLinkMarkerBytes))
			if linksTouched {
				a.noteDetailCache.clear()
			} else {
				a.noteDetailCache.delete(job.noteID)
			}
			a.searchHeadingLRU.invalidateNote(job.noteID)
			if updated != nil && !superseded && !closed && a.st != nil {
				patchSeq := postSaveSeq
				if updated.CommentsChanged || linksTouched {
					patchSeq = 0
				}
				a.st.PatchNoteSummary(updated.NoteSummary, patchSeq)
			}
		}
		if err != nil && !closed && !superseded {
			retryJob := job
			retryJob.rawJSON = append(json.RawMessage(nil), job.rawJSON...)
			a.showToastErrorRetry("Save failed", err.Error(), func() {
				a.retryFailedSwitchSave(retryJob)
			})
		}
	}
}

func (a *App) switchSaveOverlayFor(noteID string) (job pendingSwitchSave, isFailed bool, ok bool) {
	if noteID == "" {
		return pendingSwitchSave{}, false, false
	}
	a.switchSaveMu.Lock()
	job, ok = a.switchSaveLatest[noteID]
	a.switchSaveMu.Unlock()
	if ok {
		return job, false, true
	}
	if failed, hasFailed := a.getFailedSwitchSave(noteID); hasFailed {
		return failed, true, true
	}
	a.switchSaveMu.Lock()
	job, ok = a.switchSaveLatest[noteID]
	a.switchSaveMu.Unlock()
	if ok {
		return job, false, true
	}
	return pendingSwitchSave{}, false, false
}

func (a *App) pendingSwitchSaveFor(noteID string) (pendingSwitchSave, bool) {
	job, _, ok := a.switchSaveOverlayFor(noteID)
	return job, ok
}

func (a *App) hasPendingSwitchSave(noteID string) bool {
	_, ok := a.pendingSwitchSaveFor(noteID)
	return ok
}

// drainPendingSwitchSaves waits until queued background note-switch saves finish
// (for a specific noteID, or all notes when noteID == "").
func (a *App) drainPendingSwitchSaves(noteID string) error {
	a.switchSaveMu.Lock()
	if a.switchSaveCond == nil {
		a.switchSaveCond = sync.NewCond(&a.switchSaveMu)
	}
	for {
		if noteID == "" {
			if !a.switchSaveRunning && len(a.switchSaveQueue) == 0 {
				err := a.switchSaveLastErr
				a.switchSaveLastErr = nil
				a.switchSaveMu.Unlock()
				return err
			}
		} else {
			_, queued := a.switchSaveLatest[noteID]
			if !queued && a.switchSaveActiveID != noteID {
				a.switchSaveMu.Unlock()
				return nil
			}
		}
		a.switchSaveCond.Wait()
	}
}

func (a *App) flushActiveNoteWithOptions(reloadComments bool) error {
	curActiveID, _ := a.currentActiveNoteID()
	a.noteEditorGate.withUI(func() {
		if a.noteEditor != nil {
			a.noteEditor.Flush()
		}
		a.pullActiveNoteEditorJSON(curActiveID, true)
	})

	ops := a.st.NoteOps()
	prevPending, prevFailed, hasPrevPending := a.switchSaveOverlayFor(curActiveID)
	a.mu.Lock()
	noteID := a.activeNoteID
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
		a.noteSaveTimer = nil
	}
	a.noteSaveDue = false
	a.noteSaveTimerGen++
	dirty := a.noteDirty
	title := a.notePendingTitle
	rawJSON := a.notePendingJSON
	if a.activeNote != nil && a.noteTitle != a.noteLastSavedTitle {
		sameInFlight := hasPrevPending && !prevFailed && noteID == curActiveID && prevPending.title == a.noteTitle
		if !sameInFlight {
			dirty = true
			title = a.noteTitle
		}
	}
	if !dirty || noteID == "" || ops == nil {
		a.mu.Unlock()
		if noteID != "" {
			return a.drainPendingSwitchSaves(noteID)
		}
		return nil
	}
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}
	prevHadLink := bytes.Contains(a.noteLastSavedJSON, noteLinkMarkerBytes)
	a.noteDirty = false
	a.notePendingFromEditor = false
	a.noteSavingCount++
	a.noteSaving = true
	a.noteSavingTitle = title
	a.noteSavingJSON = rawJSON
	a.mu.Unlock()

	_ = a.drainPendingSwitchSaves(noteID)
	seqBefore := a.currentSwitchSaveSeq()

	titleVal := title
	jsonVal := json.RawMessage(rawJSON)
	updated, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
		Title:        &titleVal,
		ContentJSON:  &jsonVal,
		SkipMarkdown: true,
	})
	postSaveSeq := a.currentBrokerSeq()
	var (
		savedJSON            json.RawMessage
		shouldReloadComments bool
		failedWhileAway      bool
	)
	a.mu.Lock()
	if err == nil && updated != nil && a.activeNoteID == noteID {
		savedJSON = updated.ContentJSON
		if len(bytes.TrimSpace(savedJSON)) == 0 {
			savedJSON = tiptap.EmptyDocBytes()
		}
		savedCopy := append(json.RawMessage(nil), savedJSON...)
		a.activeNote = updated
		a.noteLastSavedTitle = updated.Title
		a.noteLastSavedJSON = savedCopy
		a.noteLastSavedVer++
		if !a.noteDirty {
			a.notePendingTitle = updated.Title
			a.notePendingJSON = savedCopy
			a.notePendingFromEditor = false
		}
		a.noteContentVer++
		if a.extReloadNote != nil && a.extReloadNote.ID == noteID {
			a.extReloadNote = nil
		}
	} else if err != nil && !a.closed {
		if a.activeNoteID == noteID {
			if !a.noteDirty {
				a.noteDirty = true
				a.notePendingTitle = title
				a.notePendingJSON = rawJSON
				a.notePendingFromEditor = false
				a.noteContentVer++
			}
		} else {
			failedWhileAway = true
		}
	}
	if err == nil {
		if reloadComments && !a.closed {
			commentsChanged := updated != nil && updated.CommentsChanged
			shouldReloadComments = (a.activeNoteID == noteID &&
				(commentsChanged ||
					a.activeNoteCommentsID != noteID ||
					len(a.activeNoteComments) > 0 ||
					bytes.Contains(rawJSON, commentMarkBytes) ||
					bytes.Contains(savedJSON, commentMarkBytes))) ||
				(a.peekNoteCommentsID == noteID && (commentsChanged || len(a.peekNoteComments) > 0))
		}
	}
	a.noteSavingCount--
	if a.noteSavingCount <= 0 {
		a.noteSavingCount = 0
		a.noteSaving = false
		a.noteSavingTitle = ""
		a.noteSavingJSON = nil
	}
	a.mu.Unlock()
	if err != nil {
		if failedWhileAway {
			retryJob := a.nextFailedSwitchSaveJob(noteID, title, rawJSON, ops)
			a.recordFailedSwitchSave(retryJob)
			a.showToastErrorRetry("Save failed", err.Error(), func() {
				a.retryFailedSwitchSave(retryJob)
			})
			return err
		}
		a.ToastError("Save failed", err.Error())
		a.st.Invalidate()
		return err
	}
	a.clearFailedSwitchSave(noteID, seqBefore)
	linksTouched := prevHadLink || bytes.Contains(rawJSON, noteLinkMarkerBytes) || (updated != nil && bytes.Contains(updated.ContentJSON, noteLinkMarkerBytes))
	if linksTouched {
		a.noteDetailCache.clear()
	} else {
		a.noteDetailCache.delete(noteID)
	}
	a.searchHeadingLRU.invalidateNote(noteID)
	if updated != nil {
		a.syncSplitEditorFromPrimary(noteID, updated.Title, savedJSON, true)
	}
	if updated != nil && a.st != nil {
		patchSeq := postSaveSeq
		if updated.CommentsChanged || linksTouched {
			patchSeq = 0
		}
		a.st.PatchNoteSummary(updated.NoteSummary, patchSeq)
	}
	if shouldReloadComments {
		a.reloadNoteComments(noteID)
	}
	return nil
}

func (a *App) currentActiveNoteID() (string, bool) {
	a.mu.Lock()
	id := a.activeNoteID
	loaded := a.activeNote != nil
	a.mu.Unlock()
	return id, loaded
}

// currentActiveNote returns the active note ID and a shallow snapshot of activeNote.
// Callers must treat ContentJSON as strictly read-only immutable bytes (never mutated in place).
func (a *App) currentActiveNote() (string, *noteops.NoteDetail) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeNote == nil {
		return a.activeNoteID, nil
	}
	cp := *a.activeNote
	if len(a.activeNote.Tags) > 0 {
		cp.Tags = append([]string(nil), a.activeNote.Tags...)
	} else {
		cp.Tags = nil
	}
	return a.activeNoteID, &cp
}

func (a *App) renderNoteView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	noteID string,
) {
	a.noteEditorGate.enterUI()
	defer a.noteEditorGate.leaveUI()
	a.drainDueNoteAutosave()

	curID, note := a.currentActiveNote()
	if curID != noteID || note == nil {
		a.ensureNoteLoaded(noteID, false)
		_, note = a.currentActiveNote()
	}
	if note == nil {
		h := a.noteHooks()
		noteViewHooksMu.Lock()
		loadErr := ""
		if h.loadErrNoteID == noteID {
			loadErr = h.loadErrMsg
		}
		noteViewHooksMu.Unlock()

		ui.Column(c).Fill().Center().Gap(10).Background(design.ColorBackground()).Children(func() {
			if loadErr != "" {
				design.Icon(c, "triangle-alert", 28, design.ColorDestructive())
				ui.Text(c, "Couldn't load note").
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FontWeight(500).
					TextColor(design.ColorForeground())
				design.MutedLabel(c, loadErr)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					design.OutlineButton("note-load-retry").
						Size(design.ButtonSm).
						Label("Retry").
						OnClick(func() {
							noteViewHooksMu.Lock()
							h.loadErrNoteID = ""
							h.loadErrMsg = ""
							h.toastedErrKey = ""
							noteViewHooksMu.Unlock()
							a.ensureNoteLoaded(noteID, true)
							a.st.Invalidate()
						}).
						Render(c)
					design.GhostButton("note-missing-home").
						Size(design.ButtonSm).
						Label("Back to Home").
						OnClick(func() { a.OpenHome() }).
						Render(c)
				})
				return
			}
			design.Icon(c, "doc", 28, design.ColorMutedForeground())
			ui.Text(c, "Note not found").
				Font(theme.UIFamily()).
				FontSize(design.TextSM).
				FontWeight(500).
				TextColor(design.ColorForeground())
			design.MutedLabel(c, "This document may have been deleted or moved to Trash.")
			design.OutlineButton("note-missing-home").
				Size(design.ButtonSm).
				Label("Back to Home").
				OnClick(func() { a.OpenHome() }).
				Render(c)
		})
		return
	}

	pageWidth := prefs.PageWidthForNote(note.ID)
	colMaxW := NoteColumnMaxWidth(pageWidth)
	fullWidth := colMaxW <= 0

	// Standalone whiteboards attaching this note are aggregated into the bottom Backlinks card
	// (cached per note + snapshot version to avoid rescanning every rendered frame/keystroke).
	var attachedBoards []model.WhiteboardSummary
	hooks := a.noteHooks()
	noteViewHooksMu.Lock()
	boardsHit := snap.Version > 0 &&
		hooks.attachedBoardsNoteID == note.ID &&
		hooks.attachedBoardsSnapVer == snap.Version &&
		hooks.attachedBoardsSnapLen == len(snap.Whiteboards)
	if boardsHit {
		attachedBoards = hooks.attachedBoards
	}
	noteViewHooksMu.Unlock()
	if !boardsHit {
		for _, wb := range snap.Whiteboards {
			if wb.DeletedAt == nil && !wb.IsEmbedded && slices.Contains(wb.AttachedNoteIDs, note.ID) {
				attachedBoards = append(attachedBoards, wb)
			}
		}
		if snap.Version > 0 {
			noteViewHooksMu.Lock()
			hooks.attachedBoardsNoteID = note.ID
			hooks.attachedBoardsSnapVer = snap.Version
			hooks.attachedBoardsSnapLen = len(snap.Whiteboards)
			hooks.attachedBoards = attachedBoards
			noteViewHooksMu.Unlock()
		}
	}

	// Wire UIPrefs.BackspaceToTitle and direct manipulation callbacks onto the native block editor.
	a.wireNoteEditorDirectActions(a.noteEditor)
	if setter, ok := a.noteEditor.(backspaceToTitleSetter); ok {
		if prefs.BackspaceToTitle {
			setter.SetOnBackspaceToTitle(func() {
				a.noteFocusRequest = true
				a.st.Invalidate()
			})
		} else {
			setter.SetOnBackspaceToTitle(nil)
		}
	}

	previewingHistory := a.historyOpen && a.historyNoteID == note.ID && a.historyDetail != nil

	var (
		colDB         model.Database
		isRecord      bool
		recSysProps   model.CollectionSystemProps
		isRightLayout bool
	)
	if !previewingHistory && note.DatabaseID != nil && strings.TrimSpace(*note.DatabaseID) != "" {
		if foundDB, ok := a.findDatabaseForSnap(snap, strings.TrimSpace(*note.DatabaseID)); ok {
			colDB = foundDB
			isRecord = true
			recSysProps = a.workspaceIdx(snap).dbSystemProps(colDB)
			isRightLayout = recSysProps.EffectiveRecordLayout() == model.RecordLayoutRightDetails
		}
	}

	noteComments := a.commentsForNote(note.ID)

	renderNoteHeader := func(c *ui.Context) {
		// Mote 34pt Bold frameless title header (pt=40, ZERO metadata bar underneath!),
		// mounted inside BlockEditor's unified scroll flow so Title + Inline Props + Body + Backlinks scroll together.
		titleTopTarget := HeaderH + 48
		titleTopAnim := design.AnimDisclosureOut
		if previewingHistory {
			titleTopTarget = 40
			titleTopAnim = design.AnimDisclosureLayout
		}
		hdrOuter := ui.Column(c).Key("note-title-outer").
			FillWidth().
			AlignItems(ui.Center).
			Shrink(0)
		titleTopPad := titleTopTarget
		if !c.Preferences().ReduceMotion && !c.Instant() {
			titleTopPad = max(0, hdrOuter.AnimateTo("title-top-pad", titleTopTarget, titleTopAnim))
		}
		hdrOuter.Padding(titleTopPad, 0, 8, 0)
		hdrHovered := hdrOuter.Hovered()
		hdrOuter.Children(func() {
			hdrCol := ui.Column(c).Key("note-title-col").FillWidth()
			if previewingHistory {
				if !fullWidth {
					hdrCol.MaxWidth(colMaxW)
				}
			} else {
				hdrCol.Padding(0, editor.EditorTopHandleGutterWidth)
				if !fullWidth {
					hdrCol.MaxWidth(colMaxW + 2*editor.EditorTopHandleGutterWidth)
				}
			}
			hdrCol.Children(func() {
				if previewingHistory {
					previewTitle := noteDisplayTitle(a.historyDetail.Title, a.historyDetail.Excerpt)
					ui.Text(c, previewTitle).
						Font(theme.UIFamily()).
						FontSize(theme.TitleMetrics.Size).
						FixedLineHeight(theme.TitleMetrics.LineHeight).
						FontWeight(700).
						TextColor(design.ColorForeground())
					return
				}

				type titleInputState struct {
					lines           ui.TextLines
					lastCaret       int
					focusBody       bool
					hasPendingPaste bool
					pendingPaste    string
				}
				ts := ui.Local(hdrCol, "note-title-state:"+note.ID, func() titleInputState {
					return titleInputState{}
				})
				if strings.ContainsAny(a.noteTitle, "\r\n") {
					a.noteTitle = sanitizeTitleNewlines(a.noteTitle)
				}
				prevTitle := a.noteTitle
				titleInp := ui.TextAreaBase(c.Key("note-title-input-"+note.ID), &a.noteTitle).
					Label("Document title").
					FillWidth().
					Lines(1, 12).
					Scrollbars(false).
					TrackLines(&ts.lines).
					Font(theme.UIFamily()).
					FontSize(theme.TitleMetrics.Size).
					FixedLineHeight(theme.TitleMetrics.LineHeight).
					FontWeight(700).
					TextColor(design.ColorForeground()).
					Placeholder("Untitled").
					PlaceholderColor(theme.BlockPlaceholder()).
					CaretColor(theme.Caret()).
					SelectionColor(theme.Selection()).
					FocusRing(false).
					OnPaste(func(text string) bool {
						if !strings.ContainsAny(text, "\r\n") {
							return false
						}
						ts.pendingPaste = sanitizeTitleNewlines(text)
						ts.hasPendingPaste = true
						a.st.Invalidate()
						return true
					}).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter {
							ts.focusBody = true
							a.st.Invalidate()
							return true
						}
						if k.Key == ui.KeyDown && k.Mods == 0 {
							rows := ts.lines.Rows(0)
							if len(rows) <= 1 || ts.lastCaret >= rows[len(rows)-1] {
								ts.focusBody = true
								a.st.Invalidate()
								return true
							}
						}
						return false
					})

				if ts.hasPendingPaste {
					start, end := titleInp.TextSelection()
					titleInp.ReplaceText(start, end, ts.pendingPaste)
					ts.hasPendingPaste = false
					ts.pendingPaste = ""
				}
				if strings.ContainsAny(a.noteTitle, "\r\n") {
					hadEnterOnly := strings.TrimRight(a.noteTitle, "\r\n") == prevTitle && len(a.noteTitle) == len(prevTitle)+1
					a.noteTitle = sanitizeTitleNewlines(a.noteTitle)
					if hadEnterOnly {
						ts.focusBody = true
					}
				}
				_, ts.lastCaret = titleInp.TextSelection()

				if a.noteFocusRequest {
					titleInp.Focus()
					a.noteFocusRequest = false
				}
				if a.noteTitle != prevTitle {
					// Preserve deferred body edits (OnDirty pull model) without re-serializing the AST per title keystroke.
					a.markActiveNoteTitleDirty(note.ID, a.noteTitle, note.ContentJSON)
				}
				// Pressing Enter (or Down arrow on the last wrapped row via OnTextKey) jumps to offset 0 of block 0.
				if (ts.focusBody || titleInp.Submitted()) && a.noteEditor != nil {
					ts.focusBody = false
					focusEditorStart(a.noteEditor)
				}

				// Unified calm header strip below Title: inline #tag pills + "+ Tag" / "Add tag" + "Add comment"
				// + compact page discussion rows (zero extra stacked row height!).
				a.renderPageCommentsSection(c, snap, note.ID, note.Tags, noteComments, hdrHovered)
			})
		})

		// Only render inline properties above content when layout == "top_inline"!
		// In default "right_details" layout, the page body is a pure distraction-free note.
		if isRecord && !isRightLayout {
			a.renderFullPageRecordProperties(c, snap, colDB, note, colMaxW, fullWidth)
		}
	}

	renderMainCanvas := func() {
		canvas := ui.Column(c).Key("mote-note-canvas").
			Grow(1).Shrink(1).MinWidth(0).FillHeight()
		bannerTopTarget := float32(0)
		bannerTopAnim := design.AnimDisclosureOut
		if previewingHistory {
			bannerTopTarget = HeaderH + 11
			bannerTopAnim = design.AnimDisclosureLayout
		}
		bannerTopPad := bannerTopTarget
		if !c.Preferences().ReduceMotion && !c.Instant() {
			bannerTopPad = max(0, canvas.AnimateTo("history-top-pad", bannerTopTarget, bannerTopAnim))
		}
		if bannerTopPad > 0 {
			canvas.Padding(bannerTopPad, 0, 0, 0)
		}
		canvas.Children(func() {
			// In-place read-only version preview banner stays pinned above scroll when browsing Version History.
			design.Disclosure(c, "history-preview-disclosure", previewingHistory, func() {
				a.renderHistoryPreviewBanner(c)
			})

			// Embedded pure-MyGo BlockEditor (unified full-page scroll: Title + Inline Props + Body + Backlinks).
			editorWrap := ui.Box(c).Key("note-editor-wrap").
				FillWidth().
				Grow(1).
				Shrink(1).
				MinHeight(0)
			estViewportW := editorWrap.Bounds().W
			if estViewportW <= 0 || a.sidebarResizing {
				if winW, _ := c.Size(); winW > 0 {
					estViewportW = a.homeAvailableWidth(c, prefs)
					if isRecord && isRightLayout && a.colState().rightDetailsOpen {
						estViewportW -= 260
					}
					if estViewportW < 320 {
						estViewportW = 320
					}
				}
			}
			targetRightOverlayW := float32(0)
			if a.commentsDrawerOpen || a.historyOpen {
				_, drawerEdge := floatingDrawerInsets()
				targetRightOverlayW = CommentsDrawerW + drawerEdge + 16
			}
			rightOverlayW := targetRightOverlayW
			if !c.Preferences().ReduceMotion && !c.Instant() {
				rightOverlayW = max(0, editorWrap.AnimateTo("right-overlay-w", targetRightOverlayW, design.AnimLayout))
			}
			editorWrap.Children(func() {
				if previewingHistory && a.historyDiffEnabled() {
					a.renderHistoryDiffView(c, note, colMaxW, fullWidth, rightOverlayW)
					return
				}
				if previewingHistory {
					histEd := a.ensureHistoryPreviewEditor()
					previewJSON := a.historyDetail.ContentJSON
					if len(bytes.TrimSpace(previewJSON)) == 0 {
						previewJSON = tiptap.EmptyDocBytes()
					}
					a.wireNoteEditorDirectActions(histEd)
					histEd.Render(c, contracts.BlockEditorProps{
						NoteID:            "rev:" + a.historyDetail.ID,
						InitialJSON:       previewJSON,
						ExternalJSON:      previewJSON,
						ExternalVersion:   a.historyPreviewVer,
						Compact:           false,
						ReadOnly:          true,
						ShowTOC:           !a.focusMode,
						PageWidth:         pageWidth,
						PaperWidth:        int(colMaxW),
						ViewportWidth:     estViewportW,
						RightOverlayWidth: rightOverlayW,
						Renderer:          a.renderer,
						Header:            renderNoteHeader,
						OnEscape: func() {
							if a.historyOpen {
								a.closeHistory()
							}
						},
					})
					return
				}

				var footerFn func(c *ui.Context)
				if !a.focusMode && !previewingHistory {
					showBlankTpls := false
					a.mu.Lock()
					isNoteDirty := a.noteDirty
					ver := a.noteContentVer
					extVer := a.noteExtVer
					hit := ver > 0 && a.blankNoteCacheID == note.ID && a.blankNoteCacheVer == ver && a.blankNoteCacheExtVer == extVer
					cachedEmpty := a.blankNoteCacheEmpty
					a.mu.Unlock()
					if !isRecord && strings.TrimSpace(a.noteTitle) == "" && !isNoteDirty && len(note.Tags) == 0 && len(snap.NoteTemplates) > 0 {
						if hit {
							showBlankTpls = cachedEmpty
						} else {
							a.mu.Lock()
							curBody := a.notePendingJSON
							if len(curBody) == 0 {
								curBody = a.noteLastSavedJSON
							}
							a.mu.Unlock()
							if len(curBody) == 0 {
								if len(note.ContentJSON) > 0 {
									curBody = note.ContentJSON
								} else if a.noteEditor != nil {
									curBody = a.noteEditor.GetDocumentJSON()
								}
							}
							showBlankTpls = !hasQuickNoteRichContent(curBody)
							if ver > 0 {
								a.mu.Lock()
								if a.activeNoteID == note.ID && a.noteContentVer == ver {
									a.blankNoteCacheID = note.ID
									a.blankNoteCacheVer = ver
									a.blankNoteCacheExtVer = extVer
									a.blankNoteCacheEmpty = showBlankTpls
								}
								a.mu.Unlock()
							}
						}
					}
					footerFn = func(c *ui.Context) {
						design.Disclosure(c, "note-blank-tpl-footer-wrap", showBlankTpls, func() {
							a.renderBlankNoteTemplateFooter(c, snap.NoteTemplates, note, colMaxW, fullWidth)
						})
						a.renderBacklinksCard(c, snap, colMaxW, fullWidth, note, attachedBoards)
					}
				}

				a.noteEditor.Render(c, contracts.BlockEditorProps{
					NoteID:                note.ID,
					InitialJSON:           note.ContentJSON,
					ExternalJSON:          note.ContentJSON,
					ExternalVersion:       a.noteExtVer,
					Compact:               false,
					ReadOnly:              false,
					ShowTOC:               !a.focusMode,
					Placeholder:           "Press '/' for commands, or start writing…",
					ScrollToHeading:       a.noteScrollHeading,
					PageWidth:             pageWidth,
					PaperWidth:            int(colMaxW),
					ViewportWidth:         estViewportW,
					CommentThreads:        noteComments,
					CommentThreadsVersion: a.activeNoteCommentsVersion(note.ID),
					ActiveCommentThreadID: func() string {
						if a.commentsDrawerOpen && a.hoveredDrawerCommentID != "" {
							return a.hoveredDrawerCommentID
						}
						return a.activeCommentThreadID
					}(),
					RightOverlayWidth: rightOverlayW,
					Renderer:          a.renderer,
					Header:            renderNoteHeader,
					Footer:            footerFn,
					OnFocusChange: func(focused bool) {
						if focused && a.IsSplitOpen() {
							a.split.focused = false
						}
					},
					OnUpAtDocStart: func() {
						a.noteFocusRequest = true
						a.st.Invalidate()
					},
					OnEscape: func() {
						if a.historyOpen {
							a.closeHistory()
						} else if a.commentsDrawerOpen {
							a.CloseCommentsDrawer()
						} else if a.IsSplitOpen() && a.split.target.Kind == state.NavPDF {
							a.CloseSplitView()
						}
					},
					OnToastUndo: func(msg, undoLabel string, undo func()) {
						a.showToastUndo(msg, undoLabel, undo)
					},
					OnChange: nil,
					OnDirty: func() {
						a.markActiveNoteDirty(note.ID)
					},
				})
				if a.noteFocusBodyRequest && a.noteEditor != nil {
					a.noteFocusBodyRequest = false
					focusEditorStart(a.noteEditor)
				}
				if a.noteScrollHeading != "" {
					a.noteScrollHeading = ""
				}
				if pendingBlk := a.consumePendingNoteScrollBlock(); pendingBlk != "" && a.noteEditor != nil {
					a.noteEditor.ScrollToCommentThread("", pendingBlk, false)
				}
			})
		})
	}

	if isRecord {
		ui.Row(c).Key("mote-record-page-split-" + note.ID).Fill().Children(func() {
			renderMainCanvas()
			design.HorizontalDisclosure(c, "full-det-disclosure-"+note.ID, isRightLayout && a.colState().rightDetailsOpen, 260, func() {
				ui.Box(c).Fill().Padding(HeaderH+11, 0, 0, 0).Children(func() {
					idx := a.workspaceIdx(snap)
					dbIdx := idx.ensureDBIndex(snap, colDB.ID)
					a.renderRecordRightDetailsPanelWithDB(c, dbIdx, colDB, recSysProps, note.ID, note.UpdatedAt, note.CreatedAt, dbIdx.props, newDBCellLookup(dbIdx), false)
				})
			})
		})
		a.renderCollectionRecordOverlays(c, snap, colDB)
		return
	}

	renderMainCanvas()
}

func (a *App) SaveNoteAsTemplate(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	ctx := context.Background()
	tpl, err := ops.CreateTemplate(ctx, noteops.CreateTemplateInput{
		FromNoteID: noteID,
		Scope:      "note",
	})
	if err != nil {
		a.ToastError("Failed to save template", err.Error())
		return
	}
	_ = a.st.Refresh(ctx)
	a.openNoteTemplateEditor(tpl.ID, false)
	createdID := tpl.ID
	a.ToastUndo(fmt.Sprintf("Saved template %q", tpl.Name), func() {
		if a.colState().editingTemplateID == createdID {
			a.stopTemplateSaveTimer()
			cs := a.colState()
			cs.editingTemplateID = ""
			cs.tplEditDBID = ""
			cs.tplEditScope = ""
			cs.tplEditLoadedID = ""
			cs.tplEditDirty = false
		}
		if _, dErr := ops.DeleteTemplate(context.Background(), createdID, true); dErr != nil {
			a.ToastError("Failed to undo template save", dErr.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
	})
}

func (a *App) InstantiateNoteTemplateAndOpen(tplID string, folderID *string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(tplID) == "" {
		return
	}
	a.flushActiveWork()
	a.closeAllMenus()
	a.closeCollectionDialogsOrPeek()
	ctx := context.Background()
	created, err := ops.InstantiateTemplate(ctx, tplID, noteops.InstantiateTemplateInput{
		Target:   "note",
		FolderID: folderID,
	})
	if err != nil {
		a.ToastError("Failed to create from template", err.Error())
		return
	}
	if folderID != nil && *folderID != "" {
		a.expandFolderAncestors(folderID)
	}
	_ = a.st.Refresh(ctx)
	a.loadNoteDetailIntoEditor(created)
	if a.noteEditor == nil {
		a.noteExtVer++
	}
	a.setRoute(RouteNote)
	a.st.Navigate(state.NavTarget{Kind: state.NavNote, ID: created.ID})
	a.lastNavTarget = state.NavTarget{Kind: state.NavNote, ID: created.ID}
}

func (a *App) applyNoteTemplateToBlankNote(tplID string, blankNote *noteops.NoteDetail) {
	ops := a.st.NoteOps()
	if ops == nil || blankNote == nil || strings.TrimSpace(tplID) == "" {
		return
	}
	ctx := context.Background()
	tpl, err := ops.GetTemplate(ctx, tplID)
	if err != nil || tpl == nil {
		if err != nil {
			a.ToastError("Failed to apply template", err.Error())
		}
		return
	}
	replacer := tiptap.TemplateVariableReplacer(a.templateNow())
	rawTitle := strings.TrimSpace(tpl.TitlePattern)
	if rawTitle == "" {
		rawTitle = strings.TrimSpace(tpl.Name)
	}
	resolvedTitle := strings.TrimSpace(replacer.Replace(rawTitle))
	docBytes, err := tiptap.ApplyTemplateReplacer(tpl.ContentJSON, replacer)
	if err != nil {
		a.ToastError("Failed to apply template", err.Error())
		return
	}
	docRaw := json.RawMessage(docBytes)
	noteID := blankNote.ID

	tagsCopy := append([]string(nil), tpl.Tags...)
	if _, err := ops.UpdateNote(ctx, noteID, noteops.UpdateNoteInput{
		Title:        &resolvedTitle,
		ContentJSON:  &docRaw,
		Tags:         &tagsCopy,
		SkipMarkdown: true,
	}); err != nil {
		a.ToastError("Failed to apply template", err.Error())
		return
	}
	a.noteDetailCache.delete(noteID)
	a.searchHeadingLRU.invalidateNote(noteID)

	a.mu.Lock()
	if a.ephemeralBlankNoteID == noteID {
		a.ephemeralBlankNoteID = ""
	}
	a.mu.Unlock()

	_ = a.st.Refresh(ctx)
	if detail, err := ops.GetNote(ctx, noteID); err == nil && detail != nil {
		a.loadNoteDetailIntoEditor(detail)
		if a.noteEditor == nil {
			a.noteExtVer++
		}
	}
	if a.noteEditor != nil {
		focusEditorStart(a.noteEditor)
	}

	tplName := strings.TrimSpace(tpl.Name)
	if tplName == "" {
		tplName = "Template"
	}
	a.ToastUndo(fmt.Sprintf("Applied %q", tplName), func() {
		uCtx := context.Background()
		emptyTitle := ""
		emptyDoc := json.RawMessage(tiptap.EmptyDocBytes())
		emptyTags := []string{}
		if _, uErr := ops.UpdateNote(uCtx, noteID, noteops.UpdateNoteInput{
			Title:        &emptyTitle,
			ContentJSON:  &emptyDoc,
			Tags:         &emptyTags,
			SkipMarkdown: true,
		}); uErr != nil {
			a.ToastError("Failed to undo template", uErr.Error())
			return
		}
		a.noteDetailCache.delete(noteID)
		a.searchHeadingLRU.invalidateNote(noteID)
		_ = a.st.Refresh(uCtx)
		if curID, _ := a.currentActiveNoteID(); curID == noteID {
			if d, gErr := ops.GetNote(uCtx, noteID); gErr == nil && d != nil {
				a.loadNoteDetailIntoEditor(d)
				if a.noteEditor == nil {
					a.noteExtVer++
				}
			}
			a.mu.Lock()
			if a.activeNoteID == noteID {
				a.ephemeralBlankNoteID = noteID
			}
			a.mu.Unlock()
		}
		a.st.Invalidate()
	})
}

func (a *App) deleteNoteTemplateWithUndo(tpl model.Template) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(tpl.ID) == "" {
		return
	}
	ctx := context.Background()
	snapTpl := tpl
	if got, gErr := ops.GetTemplate(ctx, tpl.ID); gErr == nil && got != nil {
		snapTpl = *got
	}
	if _, err := ops.DeleteTemplate(ctx, tpl.ID, false); err != nil {
		a.ToastError("Failed to delete template", err.Error())
		return
	}
	_ = a.st.Refresh(ctx)
	saved := snapTpl
	a.ToastUndo(fmt.Sprintf("Removed template %q", saved.Name), func() {
		tagsCopy := append([]string(nil), saved.Tags...)
		if _, cErr := ops.CreateTemplate(context.Background(), noteops.CreateTemplateInput{
			Name:         saved.Name,
			Icon:         saved.Icon,
			Description:  saved.Description,
			Scope:        "note",
			TitlePattern: saved.TitlePattern,
			ContentJSON:  saved.ContentJSON,
			Tags:         &tagsCopy,
		}); cErr != nil {
			a.ToastError("Failed to restore template", cErr.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
	})
}

// renderBlankNoteTemplateFooter renders a calm quick-start template strip below the empty
// first paragraph on untouched blank standard notes. Because it lives in the editor Footer
// rather than the Header, Title and Paragraph 1 experience 0pt vertical layout shift when typing starts.
func (a *App) renderBlankNoteTemplateFooter(
	c *ui.Context,
	templates []model.Template,
	blankNote *noteops.NoteDetail,
	colMaxW float32,
	fullWidth bool,
) {
	wrap := ui.Column(c).Key("note-blank-tpl-footer-body").
		FillWidth().
		AlignItems(ui.Center).
		Padding(20, editor.EditorTopHandleGutterWidth, 8, editor.EditorTopHandleGutterWidth)
	wrap.Children(func() {
		inner := ui.Column(c).Key("note-blank-tpl-footer").
			FillWidth().
			Gap(8).
			Padding(12, 0, 0, 0).
			BorderWidth(0.5, 0, 0, 0).
			BorderColor(design.ColorSurfaceRim())
		if !fullWidth {
			inner.MaxWidth(colMaxW)
		}
		inner.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, "Templates").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(11).
					FontWeight(500).
					TextColor(design.ColorMutedForeground())
				design.GhostButton("note-blank-tpl-new").
					Size(design.ButtonXs).
					Icon("plus").
					Label("New template").
					OnClick(func() {
						a.CreateAndOpenNoteTemplate()
					}).
					Render(c)
			})

			chipsRow := ui.Row(c).Key("note-tpl-chips-row").
				FillWidth().
				Gap(6).
				Wrap().
				AlignItems(ui.Center)
			showAllTpls := ui.Local(chipsRow, "show-all", func() bool { return false })
			chipsRow.Children(func() {
				limit := len(templates)
				if !*showAllTpls && limit > 6 {
					limit = 6
				}
				for _, tpl := range templates[:limit] {
					t := tpl
					label := strings.TrimSpace(t.Name)
					if label == "" {
						label = "Template"
					}
					var pillBtn ui.Element
					pillBtn = ui.ButtonBase(c.Key("note-tpl-apply-"+t.ID)).
						Label("Use template "+label).
						Tooltip("Apply "+label+" (right-click for options)").
						Height(28).
						Padding(0, 10).
						Radius(design.SurfaceRadiusControl()).
						Row().
						AlignItems(ui.Center).
						Gap(6).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						Transition(design.WithMotion(c, design.TransitionColors())).
						OnClick(func() {
							a.applyNoteTemplateToBlankNote(t.ID, blankNote)
						})
					if pillBtn.Hovered() {
						pillBtn.Background(design.ColorWashHover()).Border(0.5, design.ColorBorder())
					} else {
						pillBtn.Background(design.ColorSurfaceSubtle()).Border(0.5, design.ColorSurfaceRim())
					}
					if pillBtn.RightClicked() {
						a.closeAllMenus()
						a.noteTplSubSource = "blank"
						a.noteTplActionID = t.ID
						a.noteTplActionRect = pillBtn.Bounds()
						a.st.Invalidate()
					}
					pillBtn.Children(func() {
						design.Icon(c, "template", 12, design.ColorMutedForeground())
						ui.Text(c, truncateRunes(label, 28)).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorForeground())
					})
				}
				if !*showAllTpls && len(templates) > 6 {
					hidden := templates[6:]
					hiddenNames := make([]string, 0, len(hidden))
					for _, h := range hidden {
						n := strings.TrimSpace(h.Name)
						if n == "" {
							n = "Template"
						}
						hiddenNames = append(hiddenNames, n)
					}
					moreLbl := fmt.Sprintf("+%d more", len(hidden))
					moreBtn := ui.ButtonBase(c.Key("note-tpl-more")).
						Label(moreLbl).
						Tooltip(strings.Join(hiddenNames, ", ")).
						Height(28).
						Padding(0, 10).
						Radius(design.SurfaceRadiusControl()).
						Row().
						AlignItems(ui.Center).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						Transition(design.WithMotion(c, design.TransitionColors())).
						OnClick(func() {
							*showAllTpls = true
							a.st.Invalidate()
						})
					if moreBtn.Hovered() {
						moreBtn.Background(design.ColorWashHover()).Border(0.5, design.ColorBorder())
					} else {
						moreBtn.Border(0.5, design.ColorSurfaceRim())
					}
					moreBtn.Children(func() {
						ui.Text(c, moreLbl).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
					})
				}
			})
		})
	})
}
