package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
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

type tplBodySaveState struct {
	mu           sync.Mutex
	writeMu      sync.Mutex
	loadedID     string
	dbID         string
	isCollection bool
	origJSON     json.RawMessage
	pendingBody  bool
	saveDue      bool
	timer        *time.Timer
	timerGen     uint64
	seq          uint64
	savedSeq     uint64
	hasAsyncRes  bool
	asyncID      string
	asyncJSON    json.RawMessage
	asyncUpdated int64
	asyncSeq     uint64
	asyncErr     string
}

var (
	tplFlushPendingMu  sync.Mutex
	tplFlushPendingMap = make(map[*App]bool)
	tplBodySaveMu      sync.Mutex
	tplBodySaveMap     = make(map[*App]*tplBodySaveState)
)

const templateEditRowPrefix = "__tpl__:"

func (a *App) tplBodySave() *tplBodySaveState {
	tplBodySaveMu.Lock()
	defer tplBodySaveMu.Unlock()
	ts, ok := tplBodySaveMap[a]
	if !ok {
		ts = &tplBodySaveState{}
		tplBodySaveMap[a] = ts
	}
	return ts
}

func cleanupTemplateBodySaveState(a *App) {
	tplBodySaveMu.Lock()
	ts, ok := tplBodySaveMap[a]
	delete(tplBodySaveMap, a)
	tplBodySaveMu.Unlock()
	if !ok || ts == nil {
		return
	}
	ts.mu.Lock()
	if ts.timer != nil {
		ts.timer.Stop()
		ts.timer = nil
	}
	ts.timerGen++
	ts.pendingBody = false
	ts.saveDue = false
	ts.mu.Unlock()
}

func (a *App) stopTemplateBodySaveTimer() {
	tplBodySaveMu.Lock()
	ts := tplBodySaveMap[a]
	tplBodySaveMu.Unlock()
	if ts == nil {
		return
	}
	ts.mu.Lock()
	if ts.timer != nil {
		ts.timer.Stop()
		ts.timer = nil
	}
	ts.timerGen++
	ts.saveDue = false
	ts.mu.Unlock()
}

func (a *App) resetTemplateBodySaveState(dbID, tplID string, origJSON json.RawMessage) {
	ts := a.tplBodySave()
	ts.mu.Lock()
	if ts.timer != nil {
		ts.timer.Stop()
		ts.timer = nil
	}
	ts.timerGen++
	ts.seq++
	ts.savedSeq = ts.seq
	ts.dbID = dbID
	ts.loadedID = tplID
	ts.isCollection = dbID != ""
	ts.origJSON = append(json.RawMessage(nil), origJSON...)
	ts.pendingBody = false
	ts.saveDue = false
	ts.hasAsyncRes = false
	ts.asyncID = ""
	ts.asyncJSON = nil
	ts.asyncUpdated = 0
	ts.asyncSeq = 0
	ts.asyncErr = ""
	ts.mu.Unlock()
}

func (a *App) isTemplateBodyPending() bool {
	tplBodySaveMu.Lock()
	ts := tplBodySaveMap[a]
	tplBodySaveMu.Unlock()
	if ts == nil {
		return false
	}
	ts.mu.Lock()
	pending := ts.pendingBody
	ts.mu.Unlock()
	return pending
}

func (a *App) markTemplateBodyDirty(dbID, tplID string, isCollection bool) {
	cs := a.colState()
	if cs == nil || strings.TrimSpace(tplID) == "" || a.isClosed() {
		return
	}
	cs.tplEditDirty = true
	ts := a.tplBodySave()
	ts.mu.Lock()
	ts.dbID = dbID
	ts.loadedID = tplID
	ts.isCollection = isCollection
	ts.pendingBody = true
	ts.saveDue = false
	ts.seq++
	seq := ts.seq
	ts.timerGen++
	gen := ts.timerGen
	if ts.timer != nil {
		ts.timer.Stop()
	}
	ts.timer = time.AfterFunc(noteAutosaveDebounce, func() {
		a.onTemplateBodyTimer(ts, dbID, tplID, isCollection, gen, seq)
	})
	ts.mu.Unlock()
}

func (a *App) onTemplateBodyTimer(ts *tplBodySaveState, dbID, tplID string, isCollection bool, gen, seq uint64) {
	if ts == nil || a.isClosed() {
		return
	}
	ts.mu.Lock()
	if ts.loadedID != tplID || ts.dbID != dbID || ts.timerGen != gen || !ts.pendingBody {
		ts.mu.Unlock()
		return
	}
	ts.mu.Unlock()

	var rawCopy json.RawMessage
	captured := false
	ok := a.peekEditorGate.trySnapshot(func() {
		ts.mu.Lock()
		valid := !a.isClosed() && ts.loadedID == tplID && ts.dbID == dbID && ts.timerGen == gen && ts.pendingBody
		ts.mu.Unlock()
		if !valid || a.peekEditor == nil {
			return
		}
		rawCopy = append(json.RawMessage(nil), a.peekEditor.GetDocumentJSON()...)
		ts.mu.Lock()
		if ts.loadedID == tplID && ts.dbID == dbID && ts.timerGen == gen && ts.pendingBody {
			ts.pendingBody = false
			ts.saveDue = false
			captured = true
		}
		ts.mu.Unlock()
	})
	if !ok {
		ts.mu.Lock()
		if !a.isClosed() && ts.loadedID == tplID && ts.dbID == dbID && ts.timerGen == gen && ts.pendingBody {
			ts.saveDue = true
		}
		ts.mu.Unlock()
		if a.st != nil {
			a.st.Invalidate()
		}
		return
	}
	if captured {
		a.persistTemplateBodyAsync(ts, dbID, tplID, isCollection, rawCopy, seq)
	}
}

func (a *App) drainDueTemplateBodySave(cs *collectionViewState) {
	if cs == nil || a.isClosed() {
		return
	}
	tplBodySaveMu.Lock()
	ts := tplBodySaveMap[a]
	tplBodySaveMu.Unlock()
	if ts == nil {
		return
	}
	ts.mu.Lock()
	if !ts.saveDue || !ts.pendingBody {
		ts.saveDue = false
		ts.mu.Unlock()
		return
	}
	dbID := ts.dbID
	tplID := ts.loadedID
	isCollection := ts.isCollection
	seq := ts.seq
	ts.saveDue = false
	ts.pendingBody = false
	ts.mu.Unlock()

	if tplID == "" || tplID != cs.tplEditLoadedID || cs.peekLoadedID != "" || a.peekEditor == nil {
		return
	}
	var rawCopy json.RawMessage
	a.peekEditorGate.withUI(func() {
		rawCopy = append(json.RawMessage(nil), a.peekEditor.GetDocumentJSON()...)
	})
	cs.tplEditContentJSON = append(json.RawMessage(nil), rawCopy...)
	go a.persistTemplateBodyAsync(ts, dbID, tplID, isCollection, rawCopy, seq)
}

func (a *App) persistTemplateBodyAsync(ts *tplBodySaveState, dbID, tplID string, isCollection bool, rawCopy json.RawMessage, seq uint64) {
	if ts == nil || a.isClosed() || a.st == nil {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	ts.writeMu.Lock()
	defer ts.writeMu.Unlock()

	if a.isClosed() {
		return
	}
	ts.mu.Lock()
	if ts.loadedID != tplID || ts.dbID != dbID || seq <= ts.savedSeq {
		ts.mu.Unlock()
		return
	}
	if bytes.Equal(bytes.TrimSpace(rawCopy), bytes.TrimSpace(ts.origJSON)) {
		ts.savedSeq = seq
		ts.hasAsyncRes = true
		ts.asyncID = tplID
		ts.asyncJSON = append(json.RawMessage(nil), ts.origJSON...)
		ts.asyncUpdated = 0
		ts.asyncSeq = seq
		ts.asyncErr = ""
		ts.mu.Unlock()
		a.st.Invalidate()
		return
	}
	ts.mu.Unlock()

	raw := append(json.RawMessage(nil), rawCopy...)
	var (
		updatedAt int64
		err       error
	)
	if isCollection {
		var updated *model.Template
		updated, err = ops.UpdateCollectionTemplate(context.Background(), dbID, tplID, noteops.UpdateCollectionTemplateInput{
			ContentJSON: &raw,
		})
		if updated != nil {
			updatedAt = updated.UpdatedAt
		}
	} else {
		var updated *model.Template
		updated, err = ops.UpdateTemplate(context.Background(), tplID, noteops.UpdateTemplateInput{
			ContentJSON: &raw,
		})
		if updated != nil {
			updatedAt = updated.UpdatedAt
		}
	}

	ts.mu.Lock()
	if !a.isClosed() && ts.loadedID == tplID && ts.dbID == dbID && seq >= ts.savedSeq {
		if err != nil {
			ts.hasAsyncRes = true
			ts.asyncID = tplID
			ts.asyncSeq = seq
			ts.asyncErr = err.Error()
		} else {
			savedCopy := append(json.RawMessage(nil), rawCopy...)
			ts.savedSeq = seq
			ts.origJSON = savedCopy
			ts.hasAsyncRes = true
			ts.asyncID = tplID
			ts.asyncJSON = savedCopy
			ts.asyncUpdated = updatedAt
			ts.asyncSeq = seq
			ts.asyncErr = ""
		}
	}
	ts.mu.Unlock()
	a.st.Invalidate()
}

func (a *App) applyTemplateBodyAsyncResult(cs *collectionViewState) {
	if cs == nil {
		return
	}
	tplBodySaveMu.Lock()
	ts := tplBodySaveMap[a]
	tplBodySaveMu.Unlock()
	if ts == nil {
		return
	}
	ts.mu.Lock()
	if !ts.hasAsyncRes {
		ts.mu.Unlock()
		return
	}
	tplID := ts.asyncID
	savedJSON := ts.asyncJSON
	updatedAt := ts.asyncUpdated
	seq := ts.asyncSeq
	errMsg := ts.asyncErr
	latestSeq := ts.seq
	pending := ts.pendingBody
	ts.hasAsyncRes = false
	ts.asyncID = ""
	ts.asyncJSON = nil
	ts.asyncUpdated = 0
	ts.asyncErr = ""
	ts.mu.Unlock()

	if tplID == "" || tplID != cs.tplEditLoadedID {
		return
	}
	if errMsg != "" {
		cs.tplEditDirty = true
		a.ToastError("Failed to save template", errMsg)
		return
	}
	cs.tplEditOrigJSON = append(json.RawMessage(nil), savedJSON...)
	if updatedAt > 0 {
		cs.tplEditUpdatedAt = updatedAt
	}
	if !pending && seq == latestSeq {
		cs.tplEditContentJSON = append(json.RawMessage(nil), savedJSON...)
		desiredName := strings.TrimSpace(cs.tplEditName)
		if desiredName == "" {
			desiredName = "Untitled"
		}
		nameDirty := desiredName != cs.tplEditOrigName
		patDirty := strings.TrimSpace(cs.tplEditTitlePattern) != cs.tplEditOrigPattern
		tagsDirty := !slices.Equal(cs.tplEditTags, cs.tplEditOrigTags)
		cs.tplEditDirty = nameDirty || patDirty || tagsDirty
	}
}

func (a *App) drainPendingTemplateFlush() {
	cs := a.colState()
	a.applyTemplateBodyAsyncResult(cs)
	a.drainDueTemplateBodySave(cs)
	tplFlushPendingMu.Lock()
	pending := tplFlushPendingMap[a]
	delete(tplFlushPendingMap, a)
	tplFlushPendingMu.Unlock()
	if !pending {
		return
	}
	if a.flushTemplateEditor() {
		_ = a.st.Refresh(context.Background())
	}
}

func (a *App) collectionWorkspaceWidth(c *ui.Context, prefs state.UIPrefs) float32 {
	winW, _ := c.Size()
	if winW <= 0 {
		return 0
	}
	if !prefs.SidebarCollapsed && !a.focusMode && a.sidebarWidth > 0 {
		avail := winW - (a.sidebarWidth + 10)
		if avail > 0 {
			return avail
		}
	}
	return winW
}

func (a *App) collectionDrawerWidth(c *ui.Context, prefs state.UIPrefs, preferred float32) float32 {
	avail := a.collectionWorkspaceWidth(c, prefs)
	if avail <= 0 {
		return preferred
	}
	maxW := avail - 28
	if maxW < 280 {
		maxW = max(220, avail-12)
	}
	if preferred > maxW {
		return maxW
	}
	return preferred
}

func formatTemplateVarPreview(token string, now time.Time) string {
	switch token {
	case "@Today":
		return formatDisplayDate(now.Format("2006-01-02"))
	case "@Tomorrow":
		return formatDisplayDate(now.AddDate(0, 0, 1).Format("2006-01-02"))
	case "@Now":
		return formatDisplayDate(now.Format("2006-01-02")) + " " + now.Format("15:04")
	case "@Time":
		return now.Format("15:04")
	case "@Weekday":
		return now.Format("Monday")
	default:
		return tiptap.TemplateVariableReplacer(now).Replace(token)
	}
}

func sortedTemplatesStable(in []model.Template) []model.Template {
	out := append([]model.Template(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (a *App) moveCollectionTemplate(dbID string, templates []model.Template, idx, delta int) {
	ops := a.st.NoteOps()
	targetIdx := idx + delta
	if ops == nil || dbID == "" || idx < 0 || idx >= len(templates) || targetIdx < 0 || targetIdx >= len(templates) {
		return
	}
	ctx := context.Background()
	soA := templates[idx].SortOrder
	soB := templates[targetIdx].SortOrder
	var firstErr error
	if soA != soB && soA != "" && soB != "" {
		if _, err := ops.UpdateCollectionTemplate(ctx, dbID, templates[idx].ID, noteops.UpdateCollectionTemplateInput{SortOrder: &soB}); err != nil {
			firstErr = err
		} else if _, err := ops.UpdateCollectionTemplate(ctx, dbID, templates[targetIdx].ID, noteops.UpdateCollectionTemplateInput{SortOrder: &soA}); err != nil {
			firstErr = err
			_, _ = ops.UpdateCollectionTemplate(ctx, dbID, templates[idx].ID, noteops.UpdateCollectionTemplateInput{SortOrder: &soA})
		}
	} else {
		reordered := append([]model.Template(nil), templates...)
		reordered[idx], reordered[targetIdx] = reordered[targetIdx], reordered[idx]
		for i, t := range reordered {
			so := fmt.Sprintf("a%04d", i)
			if _, err := ops.UpdateCollectionTemplate(ctx, dbID, t.ID, noteops.UpdateCollectionTemplateInput{SortOrder: &so}); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	if firstErr != nil {
		a.ToastError("Failed to reorder templates", firstErr.Error())
	}
	_ = a.st.Refresh(ctx)
}

func (a *App) moveNoteTemplate(templates []model.Template, idx, delta int) {
	ops := a.st.NoteOps()
	targetIdx := idx + delta
	if ops == nil || idx < 0 || idx >= len(templates) || targetIdx < 0 || targetIdx >= len(templates) {
		return
	}
	ctx := context.Background()
	soA := templates[idx].SortOrder
	soB := templates[targetIdx].SortOrder
	var firstErr error
	if soA != soB && soA != "" && soB != "" {
		if _, err := ops.UpdateTemplate(ctx, templates[idx].ID, noteops.UpdateTemplateInput{SortOrder: &soB}); err != nil {
			firstErr = err
		} else if _, err := ops.UpdateTemplate(ctx, templates[targetIdx].ID, noteops.UpdateTemplateInput{SortOrder: &soA}); err != nil {
			firstErr = err
			_, _ = ops.UpdateTemplate(ctx, templates[idx].ID, noteops.UpdateTemplateInput{SortOrder: &soA})
		}
	} else {
		reordered := append([]model.Template(nil), templates...)
		reordered[idx], reordered[targetIdx] = reordered[targetIdx], reordered[idx]
		for i, t := range reordered {
			so := fmt.Sprintf("a%04d", i)
			if _, err := ops.UpdateTemplate(ctx, t.ID, noteops.UpdateTemplateInput{SortOrder: &so}); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	if firstErr != nil {
		a.ToastError("Failed to reorder templates", firstErr.Error())
	}
	_ = a.st.Refresh(ctx)
}

func (a *App) clearNoteTemplateEditorIfDeleted(tplID string) {
	cs := a.colState()
	if tplID == "" || cs.editingTemplateID != tplID || cs.tplEditDBID != "" {
		return
	}
	if a.st != nil {
		for _, t := range a.st.Snapshot().NoteTemplates {
			if t.ID == tplID && t.DeletedAt == nil {
				return
			}
		}
	}
	a.stopTemplateSaveTimer()
	cs.editingTemplateID = ""
	cs.tplEditDBID = ""
	cs.tplEditScope = ""
	cs.tplEditLoadedID = ""
	cs.tplEditLoadErr = ""
	cs.tplEditLoadAttemptID = ""
	cs.tplEditDirty = false
	a.st.Invalidate()
}

var _ = templateEditRowPrefix

func templateEditRowKey(tplID string) string {
	return templateEditRowPrefix + tplID
}

func parseTemplateEditRowKey(rowID string) (string, bool) {
	if !strings.HasPrefix(rowID, templateEditRowPrefix) {
		return "", false
	}
	return strings.TrimPrefix(rowID, templateEditRowPrefix), true
}

func collectionTemplatesForDB(snap state.WorkspaceSnapshot, dbID string) []model.Template {
	var out []model.Template
	for _, tpl := range snap.Templates {
		if tpl.DeletedAt != nil {
			continue
		}
		if tpl.DatabaseID != nil && *tpl.DatabaseID == dbID {
			out = append(out, tpl)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func defaultCollectionTemplateForDB(snap state.WorkspaceSnapshot, dbID string) (model.Template, bool) {
	var best model.Template
	found := false
	for _, tpl := range snap.Templates {
		if tpl.DeletedAt != nil || !tpl.IsDefault || tpl.DatabaseID == nil || *tpl.DatabaseID != dbID {
			continue
		}
		if !found ||
			tpl.SortOrder < best.SortOrder ||
			(tpl.SortOrder == best.SortOrder && tpl.CreatedAt < best.CreatedAt) ||
			(tpl.SortOrder == best.SortOrder && tpl.CreatedAt == best.CreatedAt && tpl.ID < best.ID) {
			best = tpl
			found = true
		}
	}
	return best, found
}

func (a *App) defaultCollectionTemplate(snap state.WorkspaceSnapshot, dbID string) (model.Template, bool) {
	dbIdx := a.workspaceIdx(snap).ensureDBIndex(snap, dbID)
	return dbIdx.defaultTpl, dbIdx.hasDefaultTpl
}

func templateDraftsToPropValues(rowKey string, drafts map[string]model.TemplatePropertyDraft) map[string]model.NotePropertyValue {
	out := make(map[string]model.NotePropertyValue, len(drafts))
	for propID, draft := range drafts {
		out[propID] = model.NotePropertyValue{
			NoteID:     rowKey,
			PropertyID: propID,
			ValueType:  draft.ValueType,
			ValueJSON:  draft.ValueJSON,
		}
	}
	return out
}

// --- Split "+ New | ▾" Button (Collection Toolbar & Embedded Collection) ---

func (a *App) renderCollectionNewSplitButton(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	newBtnR float32,
) {
	cs := a.colState()
	g := design.GeoOf()
	h := g.ButtonSmH
	fg := design.ColorBrandAccentForeground()
	defaultTpl, hasDefault := a.defaultCollectionTemplate(snap, db.ID)
	primaryTip := "Create record"
	if hasDefault && strings.TrimSpace(defaultTpl.Name) != "" {
		primaryTip = fmt.Sprintf("New from %q", defaultTpl.Name)
	}
	menuOpen := cs.tplMenuOpen && cs.tplMenuDBID == db.ID && cs.tplMenuBlockID == ""

	var splitWrap ui.Element
	splitWrap = ui.Row(c).Key("col-new-split-" + db.ID).
		AlignItems(ui.Center).
		Radius(newBtnR).
		Shrink(0).
		Clip()
	design.ApplyButtonGlassSheen(splitWrap, true)
	design.ApplyShadows(splitWrap, design.ShadowGlassPill())
	splitWrap.Children(func() {
		// Left primary half: "+ New" (creates from Default template if set, else blank record)
		primaryBtn := ui.ButtonBase(c.Key("col-new-record-btn")).
			Label("Create record").
			Tooltip(primaryTip).
			Height(h).
			Padding(0, 9, 0, 10).
			Radius(newBtnR, 0, 0, newBtnR).
			Row().Gap(4).AlignItems(ui.Center).Justify(ui.Center).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				a.closeCollectionPopovers()
				a.createCollectionRecordFromView(db.ID, props, activeView, "", "")
			})
		if primaryBtn.Hovered() {
			primaryBtn.Background(design.ColorBrandAccentHover())
		} else {
			primaryBtn.Background(design.ColorBrandAccent())
		}
		if primaryBtn.Pressed() {
			cs.peekTriggerPressed = true
		}
		primaryBtn.Children(func() {
			design.Icon(c, "plus", 14, fg)
			ui.Text(c, "New").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(g.Text).
				FontWeight(500).
				TextColor(fg)
		})

		// Crisp 1px divider separating primary "+ New" from template dropdown trigger "▾"
		ui.Box(c).Width(1).Height(h).Background(design.Alpha(fg, 0.23))

		// Right chevron half: "▾" opens anchored Collection Templates Popover
		chevBtn := ui.ButtonBase(c.Key("col-new-templates-btn")).
			Label("Collection templates").
			Tooltip("Templates").
			Width(26).
			Height(h).
			Radius(0, newBtnR, newBtnR, 0).
			Center().
			KeepFocus().
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				was := cs.tplMenuOpen && cs.tplMenuDBID == db.ID && cs.tplMenuBlockID == ""
				a.closeCollectionPopovers()
				if !was {
					cs.tplMenuOpen = true
					cs.tplMenuDBID = db.ID
					cs.tplMenuBlockID = ""
					cs.tplMenuActionTplID = ""
					cs.tplMenuActionRect = ui.Rect{}
					cs.tplMenuSelectedIdx = -1
					cs.tplMenuRect = splitWrap.Bounds()
					a.st.Invalidate()
				}
			})
		if chevBtn.Hovered() || menuOpen {
			chevBtn.Background(design.ColorBrandAccentHover())
		} else {
			chevBtn.Background(design.ColorBrandAccent())
		}
		if chevBtn.Pressed() {
			cs.peekTriggerPressed = true
		}
		chevBtn.Children(func() {
			chevIcon := "chevron-down"
			if menuOpen {
				chevIcon = "chevron-up"
			}
			design.Icon(c, chevIcon, 13, fg)
		})
	})
}

func (a *App) renderEmbeddedCollectionNewSplit(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	blockID string,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	defaultTpl, hasDefault := a.defaultCollectionTemplate(snap, db.ID)
	primaryTip := "New record"
	if hasDefault && strings.TrimSpace(defaultTpl.Name) != "" {
		primaryTip = fmt.Sprintf("New from %q", defaultTpl.Name)
	}
	menuOpen := cs.tplMenuOpen && cs.tplMenuDBID == db.ID && cs.tplMenuBlockID == blockID

	splitR := design.RadiusPill
	splitBg := design.ColorSurfaceGlassPill()

	var wrap ui.Element
	wrap = ui.Row(c).Key("embed-new-split-"+blockID).
		Height(24).
		AlignItems(ui.Center).
		Radius(splitR).
		Background(splitBg).
		Border(0.5, design.ColorBorder()).
		Shrink(0).
		Clip()
	wrap.Children(func() {
		newEmbedBtn := ui.ButtonBase(c.Key("embed-new-"+blockID)).
			Label("New embedded record").
			Tooltip(primaryTip).
			Height(23).
			Padding(0, 6).
			Radius(splitR, 0, 0, splitR).
			Row().Gap(3).AlignItems(ui.Center).Justify(ui.Center).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				a.closeCollectionPopovers()
				a.createCollectionRecordFromView(db.ID, props, activeView, "", "")
			})
		if newEmbedBtn.Hovered() {
			newEmbedBtn.Background(design.ColorWashHover())
		}
		if newEmbedBtn.Pressed() {
			cs.peekTriggerPressed = true
		}
		newEmbedBtn.Children(func() {
			design.Icon(c, "plus", 12.5, design.ColorForeground())
			ui.Text(c, "New").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(11.5).
				FontWeight(500).
				TextColor(design.ColorForeground())
		})

		ui.Box(c).Width(0.5).Height(15).Background(design.ColorSurfaceRim()).Shrink(0)

		tplEmbedBtn := ui.ButtonBase(c.Key("embed-tpl-menu-"+blockID)).
			Label("Embedded templates").
			Tooltip("Templates").
			Width(21).
			Height(23).
			Radius(0, splitR, splitR, 0).
			Center().
			KeepFocus().
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				was := cs.tplMenuOpen && cs.tplMenuDBID == db.ID && cs.tplMenuBlockID == blockID
				a.closeCollectionPopovers()
				if !was {
					cs.tplMenuOpen = true
					cs.tplMenuDBID = db.ID
					cs.tplMenuBlockID = blockID
					cs.tplMenuActionTplID = ""
					cs.tplMenuActionRect = ui.Rect{}
					cs.tplMenuSelectedIdx = -1
					cs.tplMenuRect = wrap.Bounds()
					a.st.Invalidate()
				}
			})
		if tplEmbedBtn.Hovered() || menuOpen {
			tplEmbedBtn.Background(design.ColorWashHover())
		}
		if tplEmbedBtn.Pressed() {
			cs.peekTriggerPressed = true
		}
		tplEmbedBtn.Children(func() {
			chevIcon := "chevron-down"
			if menuOpen {
				chevIcon = "chevron-up"
			}
			design.Icon(c, chevIcon, 11.5, design.ColorMutedForeground())
		})
	})
}

func placeFloatingSubmenu(c *ui.Context, parentLeft, parentW float32, rowRect ui.Rect, subW, subEstH float32) (left, top float32) {
	winW, winH := c.Size()
	// Prefer right side of parent menu; flip left when near right viewport edge.
	left = parentLeft + parentW + design.MenuSideOffset
	if winW > 0 && left+subW > winW-design.MenuEdge {
		left = parentLeft - subW - design.MenuSideOffset
	}
	if left < design.MenuEdge {
		left = design.MenuEdge
	}
	minTop := popoverMinTop(winH, subEstH)
	top = rowRect.Y - design.MenuPad
	if top < minTop {
		top = minTop
	}
	if winH > 0 && top+subEstH > winH-design.MenuEdge {
		top = winH - subEstH - design.MenuEdge
		if top < minTop {
			top = minTop
		}
	}
	return left, top
}

// --- Anchored Canonical Collection Templates Menu + Floating Submenu (0pt Reflow) ---

func (a *App) renderCollectionTemplatesPopover(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	blockID string,
) {
	cs := a.colState()
	if !cs.tplMenuOpen || cs.tplMenuDBID != db.ID || cs.tplMenuBlockID != blockID {
		return
	}

	templates := a.workspaceIdx(snap).ensureDBIndex(snap, db.ID).templates
	const popW float32 = 264
	estH := float32(114 + len(templates)*int(design.MenuRowH))
	if len(templates) == 0 {
		estH = 148
	}
	if estH > 420 {
		estH = 420
	}
	left, top, fitH, _ := placePopover(c, cs.tplMenuRect, design.AlignEnd, popW, estH, 420)
	closeMenu := func() {
		cs.tplMenuOpen = false
		cs.tplMenuDBID = ""
		cs.tplMenuBlockID = ""
		cs.tplMenuActionTplID = ""
		cs.tplMenuActionRect = ui.Rect{}
		cs.tplMenuSelectedIdx = -1
	}

	totalItems := len(templates) + 2 // templates + Blank record + New template
	if cs.tplMenuSelectedIdx >= totalItems {
		cs.tplMenuSelectedIdx = totalItems - 1
	}

	var activeActionTpl *model.Template
	activeActionIdx := -1
	if cs.tplMenuActionTplID != "" {
		for i := range templates {
			if templates[i].ID == cs.tplMenuActionTplID {
				cp := templates[i]
				activeActionTpl = &cp
				activeActionIdx = i
				break
			}
		}
		if activeActionTpl == nil {
			cs.tplMenuActionTplID = ""
			cs.tplMenuActionRect = ui.Rect{}
		}
	}

	g := design.GeoOf()
	rowR := design.InnerRadius(design.SurfaceRadiusPopover(), g.MenuPad)
	iconBtnR := design.InnerRadius(rowR, 3)

	ui.Overlay(c, func() {
		// Transparent backdrop sibling before popovers so col-templates-pop and col-tpl-actions-pop
		// remain direct overlay children (enabling smooth Enter & Exit transitions).
		ui.Box(c).Key("col-tpl-menu-backdrop").
			Absolute().
			Top(0).Right(0).Bottom(0).Left(0).
			OnClick(func() {
				closeMenu()
				a.st.Invalidate()
			})

		pop := design.NewPopover("col-templates-pop").
			Menu().
			Width(popW).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				keyEsc := c.Shortcut(0, ui.KeyEscape)
				keyDown := c.Shortcut(0, ui.KeyDown)
				keyUp := c.Shortcut(0, ui.KeyUp)
				keyEnter := c.Shortcut(0, ui.KeyEnter)
				if keyEsc {
					if cs.tplMenuActionTplID != "" {
						cs.tplMenuActionTplID = ""
						cs.tplMenuActionRect = ui.Rect{}
					} else {
						closeMenu()
					}
					a.st.Invalidate()
					return
				}
				tplNavMoved := false
				if cs.tplMenuActionTplID == "" {
					if keyDown {
						if cs.tplMenuSelectedIdx < 0 {
							cs.tplMenuSelectedIdx = 0
						} else {
							cs.tplMenuSelectedIdx = (cs.tplMenuSelectedIdx + 1) % totalItems
						}
						tplNavMoved = true
						a.st.Invalidate()
					} else if keyUp {
						if cs.tplMenuSelectedIdx <= 0 {
							cs.tplMenuSelectedIdx = totalItems - 1
						} else {
							cs.tplMenuSelectedIdx--
						}
						tplNavMoved = true
						a.st.Invalidate()
					} else if keyEnter && cs.tplMenuSelectedIdx >= 0 && cs.tplMenuSelectedIdx < totalItems {
						idx := cs.tplMenuSelectedIdx
						closeMenu()
						switch {
						case idx < len(templates):
							a.instantiateCollectionTemplateFromView(db.ID, templates[idx].ID, props, activeView, "", "")
						case idx == len(templates):
							a.createBlankCollectionRecordFromView(db.ID, props, activeView, "", "")
						default:
							a.createAndOpenCollectionTemplate(db.ID)
						}
						return
					}
				}

				// Canonical MenuLabel header
				ui.Row(c).
					Height(design.MenuLabelH).
					Padding(0, g.MenuPad+g.MenuRowPx).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					Shrink(0).
					Children(func() {
						ui.Text(c, "Templates").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(g.TextXS).
							TextColor(design.ColorMutedForeground())
						if len(templates) > 0 {
							ui.Text(c, fmt.Sprintf("%d", len(templates))).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(10.5).
								TextColor(design.ColorPlaceholder())
						}
					})

				if len(templates) == 0 {
					ui.Row(c).FillWidth().Padding(4, g.MenuPad+g.MenuRowPx, 8, g.MenuPad+g.MenuRowPx).Children(func() {
						ui.Text(c, "No templates yet.").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(g.TextXS).
							TextColor(design.ColorMutedForeground())
					})
				} else {
					for i, t := range templates {
						tpl := t
						idx := i
						actionsOpen := cs.tplMenuActionTplID == tpl.ID
						kbdSelected := cs.tplMenuSelectedIdx == idx
						tplName := strings.TrimSpace(tpl.Name)
						if tplName == "" {
							tplName = "Untitled"
						}

						var rowBox ui.Element
						rowBox = ui.Row(c).Key("col-tpl-item-"+tpl.ID).
							Margin(0, g.MenuPad).
							Height(g.MenuRowH).
							Padding(0, 4, 0, g.MenuRowPx).
							Gap(4).
							AlignItems(ui.Center).
							Radius(rowR).
							Shrink(0).
							Transition(design.WithMotion(c, design.TransitionColors()))
						lit := rowBox.Hovered() || actionsOpen || kbdSelected
						if actionsOpen || kbdSelected {
							rowBox.Background(design.ColorWashActive())
						} else if rowBox.Hovered() {
							rowBox.Background(design.ColorWashHover())
						}
						if kbdSelected && tplNavMoved {
							design.ScrollMenuRowIntoView(c, rowBox, false)
						}
						if rowBox.RightClicked() {
							cs.tplMenuActionTplID = tpl.ID
							cs.tplMenuActionRect = rowBox.Bounds()
							a.st.Invalidate()
						}
						rowFg := design.ColorForeground()
						rowBox.Children(func() {
							// Primary template click area -> instantiates new record and opens in Side-Peek
							useBtn := ui.ButtonBase(c.Key("col-tpl-use-" + tpl.ID)).
								Label("Template: " + tplName).
								Tooltip("Create record from " + tplName).
								Grow(1).Shrink(1).MinWidth(0).Height(g.MenuRowH).
								Row().Gap(g.MenuGap).AlignItems(ui.Center).Justify(ui.Start).
								FocusRing(false).Cursor(ui.CursorPointer).
								OnClick(func() {
									closeMenu()
									a.instantiateCollectionTemplateFromView(db.ID, tpl.ID, props, activeView, "", "")
								})
							if useBtn.Pressed() {
								cs.peekTriggerPressed = true
							}
							useBtn.Children(func() {
								if icon := strings.TrimSpace(tpl.Icon); icon != "" {
									ui.Text(c, icon).SingleLine().Font(theme.UIFamily()).FontSize(14).TextColor(rowFg)
								} else {
									design.Icon(c, "template", 15, rowFg)
								}
								ui.Text(c, tplName).
									SingleLine().
									Grow(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(g.Text).
									FixedLineHeight(design.TextSMLine).
									TextColor(rowFg)
								if tpl.IsDefault {
									ui.Row(c).
										Padding(1, 6).
										Radius(design.RadiusPill).
										Background(design.ColorBrandAccentSoft()).
										Shrink(0).
										Children(func() {
											ui.Text(c, "Default").
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(10).
												FontWeight(600).
												TextColor(design.ColorBrandAccent())
										})
								}
							})

							// Fixed 24x24 trailing "..." slot (0pt hover jitter; opens floating submenu)
							moreBtn := ui.ButtonBase(c.Key("col-tpl-more-"+tpl.ID)).
								Label("Actions for "+tplName).
								Tooltip("Template options").
								Size(24, 24).
								Radius(iconBtnR).
								Center().
								Shrink(0).
								KeepFocus().
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									if cs.tplMenuActionTplID == tpl.ID {
										cs.tplMenuActionTplID = ""
										cs.tplMenuActionRect = ui.Rect{}
									} else {
										cs.tplMenuActionTplID = tpl.ID
										cs.tplMenuActionRect = rowBox.Bounds()
									}
									a.st.Invalidate()
								})
							if moreBtn.Hovered() || actionsOpen {
								moreBtn.Background(design.ColorWashActive())
							}
							moreIconCol := design.ColorMutedForeground()
							if lit || moreBtn.Hovered() {
								moreIconCol = rowFg
							} else {
								moreBtn.Opacity(0.55)
							}
							moreBtn.Children(func() {
								design.Icon(c, "ellipsis", 14, moreIconCol)
							})
						})
					}
				}

				design.MenuSeparator(c)

				// "Blank record" action (always lets user bypass the Default template cleanly)
				blankEl := design.NewMenuItem("col-tpl-blank").
					Icon("file-plus").
					Label("Blank record").
					Selected(cs.tplMenuSelectedIdx == len(templates)).
					OnClick(func() {
						closeMenu()
						a.createBlankCollectionRecordFromView(db.ID, props, activeView, "", "")
					}).
					Render(c)
				if blankEl.Pressed() {
					cs.peekTriggerPressed = true
				}
				if cs.tplMenuSelectedIdx == len(templates) && tplNavMoved {
					design.ScrollMenuRowIntoView(c, blankEl, false)
				}

				// "+ New template" bottom action -> creates template immediately & opens Template Editor
				newEl := design.NewMenuItem("col-tpl-new").
					Icon("plus").
					Label("New template").
					Selected(cs.tplMenuSelectedIdx == len(templates)+1).
					OnClick(func() {
						closeMenu()
						a.createAndOpenCollectionTemplate(db.ID)
					}).
					Render(c)
				if newEl.Pressed() {
					cs.peekTriggerPressed = true
				}
				if cs.tplMenuSelectedIdx == len(templates)+1 && tplNavMoved {
					design.ScrollMenuRowIntoView(c, newEl, false)
				}
			}).
			Modal().Focusable().FocusRing(false).AutoFocus().
			Absolute().Left(left).Top(top)
		_ = pop

		// Floating side-anchored template actions submenu (0pt reflow on parent popover!)
		if activeActionTpl != nil {
			tpl := *activeActionTpl
			tplName := strings.TrimSpace(tpl.Name)
			if tplName == "" {
				tplName = "Untitled"
			}
			const subW float32 = 192
			const subEstH float32 = 212
			subRow := cs.tplMenuActionRect
			if subRow.H <= 0 {
				subRow = ui.Rect{X: left, Y: top + design.MenuLabelH, W: popW, H: design.MenuRowH}
			}
			subLeft, subTop := placeFloatingSubmenu(c, left, popW, subRow, subW, subEstH)
			canMoveUp := activeActionIdx > 0
			canMoveDown := activeActionIdx >= 0 && activeActionIdx < len(templates)-1

			design.NewPopover("col-tpl-actions-pop").
				Menu().
				Width(subW).
				Render(c, func(c *ui.Context) {
					if c.Shortcut(0, ui.KeyEscape) {
						cs.tplMenuActionTplID = ""
						cs.tplMenuActionRect = ui.Rect{}
						a.st.Invalidate()
						return
					}
					editEl := design.NewMenuItem("col-tpl-act-edit-" + tpl.ID).
						Icon("pencil").
						Label("Edit").
						OnClick(func() {
							srcViewID := activeView.ID
							closeMenu()
							a.openCollectionTemplateEditor(db.ID, tpl.ID, true)
							if cs.editingTemplateID == tpl.ID {
								cs.tplEditSourceViewID = srcViewID
							}
						}).
						Render(c)
					if editEl.Pressed() {
						cs.peekTriggerPressed = true
					}

					design.NewMenuItem("col-tpl-act-dup-" + tpl.ID).
						Icon("copy").
						Label("Duplicate").
						OnClick(func() {
							ops := a.st.NoteOps()
							if ops == nil {
								return
							}
							if _, err := ops.DuplicateCollectionTemplate(context.Background(), db.ID, tpl.ID); err != nil {
								a.ToastError("Failed to duplicate template", err.Error())
								return
							}
							cs.tplMenuActionTplID = ""
							cs.tplMenuActionRect = ui.Rect{}
							_ = a.st.Refresh(context.Background())
							a.ToastSuccess("Template duplicated")
						}).
						Render(c)

					if tpl.IsDefault {
						design.NewMenuItem("col-tpl-act-undef-" + tpl.ID).
							Icon("check").
							Label("Remove default").
							OnClick(func() {
								ops := a.st.NoteOps()
								if ops == nil {
									return
								}
								if _, err := ops.SetDefaultCollectionTemplate(context.Background(), db.ID, ""); err != nil {
									a.ToastError("Failed to clear default", err.Error())
									return
								}
								cs.tplMenuActionTplID = ""
								cs.tplMenuActionRect = ui.Rect{}
								_ = a.st.Refresh(context.Background())
								a.ToastSuccess("Default template cleared")
							}).
							Render(c)
					} else {
						design.NewMenuItem("col-tpl-act-def-" + tpl.ID).
							Icon("check-circle").
							Label("Set as default").
							OnClick(func() {
								ops := a.st.NoteOps()
								if ops == nil {
									return
								}
								if _, err := ops.SetDefaultCollectionTemplate(context.Background(), db.ID, tpl.ID); err != nil {
									a.ToastError("Failed to set default template", err.Error())
									return
								}
								cs.tplMenuActionTplID = ""
								cs.tplMenuActionRect = ui.Rect{}
								_ = a.st.Refresh(context.Background())
								a.ToastSuccess("Default template updated")
							}).
							Render(c)
					}

					if len(templates) > 1 {
						design.MenuSeparator(c)
						design.NewMenuItem("col-tpl-act-up-" + tpl.ID).
							Icon("arrow-up").
							Label("Move up").
							Disabled(!canMoveUp).
							OnClick(func() {
								a.moveCollectionTemplate(db.ID, templates, activeActionIdx, -1)
							}).
							Render(c)
						design.NewMenuItem("col-tpl-act-down-" + tpl.ID).
							Icon("arrow-down").
							Label("Move down").
							Disabled(!canMoveDown).
							OnClick(func() {
								a.moveCollectionTemplate(db.ID, templates, activeActionIdx, 1)
							}).
							Render(c)
					}

					design.MenuSeparator(c)

					design.NewMenuItem("col-tpl-act-del-" + tpl.ID).
						Icon("bin").
						Label("Delete").
						Destructive(true).
						OnClick(func() {
							a.deleteCollectionTemplateWithUndo(db.ID, tpl)
							cs.tplMenuActionTplID = ""
							cs.tplMenuActionRect = ui.Rect{}
						}).
						Render(c)
				}).
				Modal().Focusable().FocusRing(false).AutoFocus().
				Absolute().Left(subLeft).Top(subTop)
		}
	})
}

// --- Unified Template Editor in Side-Peek (Collection Templates & Standalone Note Templates) ---

func (a *App) templateNow() time.Time {
	if ops := a.st.NoteOps(); ops != nil {
		return ops.Now()
	}
	return time.Now()
}

func (a *App) deleteCollectionTemplateWithUndo(dbID string, tpl model.Template) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(dbID) == "" || strings.TrimSpace(tpl.ID) == "" {
		return
	}
	ctx := context.Background()
	snapTpl := tpl
	if detail, gErr := ops.GetCollectionTemplate(ctx, dbID, tpl.ID); gErr == nil && detail != nil {
		snapTpl = detail.Template
	}
	tplName := strings.TrimSpace(snapTpl.Name)
	if tplName == "" {
		tplName = "Untitled"
	}
	snapContent := append(json.RawMessage(nil), snapTpl.ContentJSON...)
	snapTags := append([]string(nil), snapTpl.Tags...)
	snapProps := make(map[string]model.TemplatePropertyDraft, len(snapTpl.Properties))
	for k, v := range snapTpl.Properties {
		snapProps[k] = v
	}
	if _, err := ops.DeleteCollectionTemplate(ctx, dbID, tpl.ID, false); err != nil {
		a.ToastError("Failed to delete template", err.Error())
		return
	}
	cs := a.colState()
	if cs.editingTemplateID == tpl.ID {
		a.stopTemplateSaveTimer()
		cs.editingTemplateID = ""
		cs.tplEditDBID = ""
		cs.tplEditScope = ""
		cs.tplEditLoadedID = ""
		cs.tplEditDirty = false
	}
	_ = a.st.Refresh(ctx)
	dbIDCopy := dbID
	a.ToastUndo(fmt.Sprintf("Deleted %q template", tplName), func() {
		tagsCopy := append([]string(nil), snapTags...)
		propsCopy := make(map[string]model.TemplatePropertyDraft, len(snapProps))
		for k, v := range snapProps {
			propsCopy[k] = v
		}
		if _, err := ops.CreateCollectionTemplate(context.Background(), dbIDCopy, noteops.CreateCollectionTemplateInput{
			ID:           snapTpl.ID,
			Name:         snapTpl.Name,
			Icon:         snapTpl.Icon,
			Description:  snapTpl.Description,
			TitlePattern: snapTpl.TitlePattern,
			ContentJSON:  snapContent,
			Tags:         &tagsCopy,
			Properties:   &propsCopy,
			IsDefault:    snapTpl.IsDefault,
			SortOrder:    snapTpl.SortOrder,
		}); err != nil {
			a.ToastError("Failed to restore template", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
		a.ToastSuccess("Template restored")
	})
}

func (a *App) createAndOpenCollectionTemplate(dbID string) {
	ops := a.st.NoteOps()
	if ops == nil || dbID == "" {
		return
	}
	created, err := ops.CreateCollectionTemplate(context.Background(), dbID, noteops.CreateCollectionTemplateInput{
		Name: "Untitled",
	})
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("Failed to create template", err.Error())
		}
		return
	}
	_ = a.st.Refresh(context.Background())
	a.openCollectionTemplateEditor(dbID, created.ID, true)
}

// CreateAndOpenNoteTemplate creates a blank standalone Note Template and immediately opens
// it in the unified Side-Peek Template Editor.
func (a *App) CreateAndOpenNoteTemplate() {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	created, err := ops.CreateTemplate(context.Background(), noteops.CreateTemplateInput{
		Name:  "Untitled",
		Scope: "note",
	})
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("Failed to create template", err.Error())
		}
		return
	}
	_ = a.st.Refresh(context.Background())
	a.openNoteTemplateEditor(created.ID, true)
}

// SaveRecordAsCollectionTemplate saves an existing Collection Record (its title, properties,
// tags, and body) as a reusable Collection template and opens it in the Template Editor.
func (a *App) SaveRecordAsCollectionTemplate(dbID, noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(dbID) == "" || strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	if a.colState().peekNoteID == noteID {
		a.flushPeekNote()
	}
	ctx := context.Background()
	tpl, err := ops.CreateCollectionTemplate(ctx, dbID, noteops.CreateCollectionTemplateInput{
		FromNoteID: noteID,
	})
	if err != nil || tpl == nil {
		if err != nil {
			a.ToastError("Failed to save template", err.Error())
		}
		return
	}
	_ = a.st.Refresh(ctx)
	a.openCollectionTemplateEditor(dbID, tpl.ID, false)
	createdID := tpl.ID
	dbIDCopy := dbID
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
		if _, dErr := ops.DeleteCollectionTemplate(context.Background(), dbIDCopy, createdID, true); dErr != nil {
			a.ToastError("Failed to undo template", dErr.Error())
		}
		_ = a.st.Refresh(context.Background())
	})
}

func (a *App) openCollectionTemplateEditor(dbID, tplID string, focusName bool) {
	id := strings.TrimSpace(tplID)
	if id == "" || strings.TrimSpace(dbID) == "" {
		return
	}
	if !a.flushPeekNote() {
		a.st.Invalidate()
		return
	}
	if !a.flushTemplateEditor() {
		a.st.Invalidate()
		return
	}
	cs := a.colState()
	cs.peekNoteID = ""
	cs.peekDBID = ""
	cs.peekLoadedID = ""
	cs.peekLoadFailedID = ""
	cs.editingTemplateID = id
	cs.tplEditDBID = dbID
	cs.tplEditScope = "collection"
	cs.tplEditLoadedID = ""
	cs.tplEditLoadErr = ""
	cs.tplEditLoadAttemptID = ""
	cs.tplEditSourceViewID = ""
	cs.tplPatCaretRune = -1
	cs.tplEditFocusName = focusName
	cs.tplEditTagAdding = false
	cs.tplEditTagDraft = ""
	cs.tplEditTagFocus = false
	a.ensureTemplateEditorLoaded(dbID, id)
	a.st.Invalidate()
}

func (a *App) openNoteTemplateEditor(tplID string, focusName bool) {
	id := strings.TrimSpace(tplID)
	if id == "" {
		return
	}
	a.closeAllMenus()
	if !a.flushPeekNote() {
		a.st.Invalidate()
		return
	}
	if !a.flushTemplateEditor() {
		a.st.Invalidate()
		return
	}
	cs := a.colState()
	cs.peekNoteID = ""
	cs.peekDBID = ""
	cs.peekLoadedID = ""
	cs.peekLoadFailedID = ""
	cs.editingTemplateID = id
	cs.tplEditDBID = ""
	cs.tplEditScope = "note"
	cs.tplEditLoadedID = ""
	cs.tplEditLoadErr = ""
	cs.tplEditLoadAttemptID = ""
	cs.tplEditSourceViewID = ""
	cs.tplPatCaretRune = -1
	cs.tplEditFocusName = focusName
	cs.tplEditTagAdding = false
	cs.tplEditTagDraft = ""
	cs.tplEditTagFocus = false
	a.ensureTemplateEditorLoaded("", id)
	a.st.Invalidate()
}

func (a *App) stopTemplateSaveTimer() {
	a.mu.Lock()
	if a.tplSaveTimer != nil {
		a.tplSaveTimer.Stop()
		a.tplSaveTimer = nil
	}
	a.mu.Unlock()
	tplFlushPendingMu.Lock()
	delete(tplFlushPendingMap, a)
	tplFlushPendingMu.Unlock()
}

func (a *App) scheduleTemplateEditorSave() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if a.tplSaveTimer != nil {
		a.tplSaveTimer.Stop()
	}
	a.tplSaveTimer = time.AfterFunc(350*time.Millisecond, func() {
		a.mu.Lock()
		closed := a.closed
		a.tplSaveTimer = nil
		a.mu.Unlock()
		if closed {
			return
		}
		tplFlushPendingMu.Lock()
		tplFlushPendingMap[a] = true
		tplFlushPendingMu.Unlock()
		if a.st != nil {
			a.st.Invalidate()
		}
	})
	a.mu.Unlock()
}

func (a *App) closeCollectionTemplateEditor() {
	cs := a.colState()
	if cs.editingTemplateID == "" {
		return
	}
	if !a.flushTemplateEditor() {
		a.st.Invalidate()
		return
	}
	cs.editingTemplateID = ""
	cs.tplEditDBID = ""
	cs.tplEditScope = ""
	cs.tplEditLoadedID = ""
	cs.tplEditLoadErr = ""
	cs.tplEditLoadAttemptID = ""
	cs.tplEditSourceViewID = ""
	cs.tplPatCaretRune = -1
	cs.tplEditDirty = false
	a.resetTemplateBodySaveState("", "", nil)
	cs.tplEditTagAdding = false
	cs.tplEditTagDraft = ""
	cs.tplEditTagFocus = false
	_ = a.st.Refresh(context.Background())
	a.st.Invalidate()
}

func (a *App) ensureTemplateEditorLoaded(dbID, tplID string) {
	cs := a.colState()
	if cs.tplEditLoadedID == tplID {
		return
	}
	if cs.tplEditLoadAttemptID == tplID && cs.tplEditLoadErr != "" {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		cs.tplEditLoadAttemptID = tplID
		cs.tplEditLoadErr = "Workspace storage is unavailable."
		a.ToastError("Failed to load template", cs.tplEditLoadErr)
		return
	}
	var tpl model.Template
	if dbID != "" {
		detail, err := ops.GetCollectionTemplate(context.Background(), dbID, tplID)
		if err != nil || detail == nil {
			msg := "Template could not be found."
			if err != nil {
				msg = err.Error()
			}
			cs.tplEditLoadAttemptID = tplID
			cs.tplEditLoadErr = msg
			a.ToastError("Failed to load template", msg)
			return
		}
		tpl = detail.Template
	} else {
		got, err := ops.GetTemplate(context.Background(), tplID)
		if err != nil || got == nil {
			msg := "Template could not be found."
			if err != nil {
				msg = err.Error()
			}
			cs.tplEditLoadAttemptID = tplID
			cs.tplEditLoadErr = msg
			a.ToastError("Failed to load template", msg)
			return
		}
		tpl = *got
	}
	raw := tpl.ContentJSON
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = tiptap.EmptyDocBytes()
	}
	cs.tplEditLoadedID = tpl.ID
	cs.tplEditLoadErr = ""
	cs.tplEditLoadAttemptID = ""
	cs.tplEditDBID = dbID
	if dbID != "" {
		cs.tplEditScope = "collection"
	} else {
		cs.tplEditScope = "note"
	}
	if tpl.Name == "Untitled" {
		cs.tplEditName = ""
	} else {
		cs.tplEditName = tpl.Name
	}
	cs.tplEditOrigName = tpl.Name
	cs.tplEditTitlePattern = tpl.TitlePattern
	cs.tplEditOrigPattern = tpl.TitlePattern
	cs.tplEditIcon = tpl.Icon
	cs.tplEditIsDefault = tpl.IsDefault
	cs.tplEditTags = append([]string(nil), tpl.Tags...)
	cs.tplEditOrigTags = append([]string(nil), tpl.Tags...)
	propsCopy := make(map[string]model.TemplatePropertyDraft, len(tpl.Properties))
	for k, v := range tpl.Properties {
		propsCopy[k] = v
	}
	cs.tplEditProps = propsCopy
	cs.tplEditContentJSON = append(json.RawMessage(nil), raw...)
	cs.tplEditOrigJSON = append(json.RawMessage(nil), raw...)
	cs.tplEditUpdatedAt = tpl.UpdatedAt
	cs.tplEditDirty = false
	if peekEd := a.ensurePeekEditor(); peekEd != nil {
		var origRaw json.RawMessage
		a.peekEditorGate.withUI(func() {
			peekEd.SetDocument("tpl:"+tpl.ID, raw)
			origRaw = peekEd.GetDocumentJSON()
		})
		cs.tplEditOrigJSON = append(json.RawMessage(nil), origRaw...)
	}
	a.resetTemplateBodySaveState(dbID, tpl.ID, cs.tplEditOrigJSON)
}

func (a *App) flushTemplateEditor() bool {
	a.stopTemplateSaveTimer()
	a.stopTemplateBodySaveTimer()
	cs := a.colState()
	if cs.tplEditLoadedID == "" {
		return true
	}
	var pulledJSON json.RawMessage
	hasPulled := false
	if a.peekEditor != nil && cs.peekLoadedID == "" {
		a.peekEditorGate.withUI(func() {
			a.peekEditor.Flush()
			pulledJSON = a.peekEditor.GetDocumentJSON()
			hasPulled = true
		})
	}
	ts := a.tplBodySave()
	ts.writeMu.Lock()
	writeLocked := true
	unlockWrite := func() {
		if writeLocked {
			writeLocked = false
			ts.writeMu.Unlock()
		}
	}
	defer unlockWrite()

	a.applyTemplateBodyAsyncResult(cs)
	ts.mu.Lock()
	ts.pendingBody = false
	ts.saveDue = false
	ts.seq++
	seq := ts.seq
	ts.mu.Unlock()
	if hasPulled {
		cs.tplEditContentJSON = pulledJSON
	}
	desiredName := strings.TrimSpace(cs.tplEditName)
	if desiredName == "" {
		desiredName = "Untitled"
	}
	desiredPattern := strings.TrimSpace(cs.tplEditTitlePattern)
	nameChanged := desiredName != cs.tplEditOrigName
	patChanged := desiredPattern != cs.tplEditOrigPattern
	tagsChanged := !slices.Equal(cs.tplEditTags, cs.tplEditOrigTags)
	bodyChanged := !bytes.Equal(bytes.TrimSpace(cs.tplEditContentJSON), bytes.TrimSpace(cs.tplEditOrigJSON))
	if !nameChanged && !patChanged && !tagsChanged && !bodyChanged {
		cs.tplEditDirty = false
		ts.mu.Lock()
		ts.savedSeq = seq
		ts.mu.Unlock()
		return true
	}
	ops := a.st.NoteOps()
	if ops == nil {
		cs.tplEditDirty = true
		unlockWrite()
		a.ToastError("Failed to save template", "Workspace storage is unavailable.")
		return false
	}
	if cs.tplEditDBID != "" {
		in := noteops.UpdateCollectionTemplateInput{}
		if nameChanged {
			in.Name = &desiredName
		}
		if patChanged {
			in.TitlePattern = &desiredPattern
		}
		if tagsChanged {
			tagsCopy := append([]string(nil), cs.tplEditTags...)
			in.Tags = &tagsCopy
		}
		if bodyChanged {
			raw := cs.tplEditContentJSON
			in.ContentJSON = &raw
		}
		updated, err := ops.UpdateCollectionTemplate(context.Background(), cs.tplEditDBID, cs.tplEditLoadedID, in)
		if err != nil {
			cs.tplEditDirty = true
			unlockWrite()
			a.ToastError("Failed to save template", err.Error())
			return false
		}
		if updated != nil {
			cs.tplEditOrigName = updated.Name
			cs.tplEditOrigPattern = updated.TitlePattern
			cs.tplEditOrigTags = append([]string(nil), updated.Tags...)
			if bodyChanged && len(bytes.TrimSpace(cs.tplEditContentJSON)) > 0 {
				cs.tplEditOrigJSON = append(json.RawMessage(nil), cs.tplEditContentJSON...)
			} else {
				cs.tplEditOrigJSON = append(json.RawMessage(nil), updated.ContentJSON...)
			}
			cs.tplEditUpdatedAt = updated.UpdatedAt
			cs.tplEditDirty = false
		}
		ts.mu.Lock()
		ts.savedSeq = seq
		ts.origJSON = append(json.RawMessage(nil), cs.tplEditOrigJSON...)
		ts.mu.Unlock()
		return true
	}

	// Standalone Note Template persistence
	in := noteops.UpdateTemplateInput{}
	if nameChanged {
		in.Name = &desiredName
	}
	if patChanged {
		in.TitlePattern = &desiredPattern
	}
	if tagsChanged {
		tagsCopy := append([]string(nil), cs.tplEditTags...)
		in.Tags = &tagsCopy
	}
	if bodyChanged {
		raw := cs.tplEditContentJSON
		in.ContentJSON = &raw
	}
	updated, err := ops.UpdateTemplate(context.Background(), cs.tplEditLoadedID, in)
	if err != nil {
		cs.tplEditDirty = true
		unlockWrite()
		a.ToastError("Failed to save template", err.Error())
		return false
	}
	if updated != nil {
		cs.tplEditOrigName = updated.Name
		cs.tplEditOrigPattern = updated.TitlePattern
		cs.tplEditOrigTags = append([]string(nil), updated.Tags...)
		cs.tplEditOrigJSON = append(json.RawMessage(nil), updated.ContentJSON...)
		cs.tplEditUpdatedAt = updated.UpdatedAt
		cs.tplEditDirty = false
	}
	ts.mu.Lock()
	ts.savedSeq = seq
	ts.origJSON = append(json.RawMessage(nil), cs.tplEditOrigJSON...)
	ts.mu.Unlock()
	return true
}

func (a *App) saveTemplateTagsNow(dbID, tplID string, nextTags []string) {
	cs := a.colState()
	norm := noteops.MergeTagLists(nextTags)
	if norm == nil {
		norm = []string{}
	}
	ops := a.st.NoteOps()
	if ops == nil || tplID == "" {
		return
	}
	tagsCopy := append([]string(nil), norm...)
	if dbID != "" {
		updated, err := ops.UpdateCollectionTemplate(context.Background(), dbID, tplID, noteops.UpdateCollectionTemplateInput{
			Tags: &tagsCopy,
		})
		if err != nil {
			a.ToastError("Failed to save template tags", err.Error())
			return
		}
		if updated != nil {
			cs.tplEditTags = append([]string(nil), updated.Tags...)
			cs.tplEditOrigTags = append([]string(nil), updated.Tags...)
		} else {
			cs.tplEditTags = append([]string(nil), norm...)
			cs.tplEditOrigTags = append([]string(nil), norm...)
		}
	} else {
		updated, err := ops.UpdateTemplate(context.Background(), tplID, noteops.UpdateTemplateInput{
			Tags: &tagsCopy,
		})
		if err != nil {
			a.ToastError("Failed to save template tags", err.Error())
			return
		}
		if updated != nil {
			cs.tplEditTags = append([]string(nil), updated.Tags...)
			cs.tplEditOrigTags = append([]string(nil), updated.Tags...)
		} else {
			cs.tplEditTags = append([]string(nil), norm...)
			cs.tplEditOrigTags = append([]string(nil), norm...)
		}
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) saveTemplatePropertyValue(tplID string, prop model.PropertyDefinition, rawVal string, boolVal bool) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || tplID == "" || cs.tplEditDBID == "" || prop.ID == "" {
		return
	}
	vj, vErr := validateAndEncodeCellValueJSON(prop.Type, rawVal, boolVal)
	if vErr != nil {
		a.ToastError("Invalid number", vErr.Error())
		return
	}
	propsCopy := make(map[string]model.TemplatePropertyDraft, len(cs.tplEditProps)+1)
	for k, v := range cs.tplEditProps {
		propsCopy[k] = v
	}
	if vj == "null" || vj == "" || (prop.Type != "checkbox" && vj == `""`) {
		delete(propsCopy, prop.ID)
	} else {
		propsCopy[prop.ID] = model.TemplatePropertyDraft{
			ValueType: prop.Type,
			ValueJSON: vj,
		}
	}
	updated, err := ops.UpdateCollectionTemplate(context.Background(), cs.tplEditDBID, tplID, noteops.UpdateCollectionTemplateInput{
		Properties: &propsCopy,
	})
	if err != nil {
		a.ToastError("Failed to save template property", err.Error())
		return
	}
	if updated != nil {
		cs.tplEditProps = updated.Properties
	} else {
		cs.tplEditProps = propsCopy
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) saveTemplateMultiSelectValue(tplID string, prop model.PropertyDefinition, ids []string) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || tplID == "" || cs.tplEditDBID == "" || prop.ID == "" {
		return
	}
	propsCopy := make(map[string]model.TemplatePropertyDraft, len(cs.tplEditProps)+1)
	for k, v := range cs.tplEditProps {
		propsCopy[k] = v
	}
	idsCopy := append([]string(nil), ids...)
	if len(idsCopy) == 0 {
		delete(propsCopy, prop.ID)
	} else {
		propsCopy[prop.ID] = model.TemplatePropertyDraft{
			ValueType: "multi_select",
			ValueJSON: encodeMultiSelectJSON(idsCopy),
		}
	}
	updated, err := ops.UpdateCollectionTemplate(context.Background(), cs.tplEditDBID, tplID, noteops.UpdateCollectionTemplateInput{
		Properties: &propsCopy,
	})
	if err != nil {
		a.ToastError("Failed to save template property", err.Error())
		return
	}
	if updated != nil {
		cs.tplEditProps = updated.Properties
	} else {
		cs.tplEditProps = propsCopy
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) renderCollectionTemplateSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	props []model.PropertyDefinition,
) {
	a.renderTemplateSidePeek(c, snap, prefs, db, props, true)
}

func (a *App) renderNoteTemplateSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
) {
	cs := a.colState()
	if cs.editingTemplateID == "" || cs.tplEditDBID != "" {
		return
	}
	a.renderTemplateSidePeek(c, snap, prefs, model.Database{}, nil, false)
}

func (a *App) renderTemplateSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	props []model.PropertyDefinition,
	isCollection bool,
) {
	a.drainPendingTemplateFlush()
	cs := a.colState()
	tplID := cs.editingTemplateID
	if tplID == "" {
		return
	}
	patMentionWasOpen := cs.tplPatMentionOpen
	var renderDeferredPatMention func()
	dbID := ""
	if isCollection {
		dbID = db.ID
	}
	a.ensureTemplateEditorLoaded(dbID, tplID)

	// Keep live default badge and external updates synchronized with snapshot (e.g. CLI/MCP/menu updates).
	var snapList []model.Template
	if isCollection {
		snapList = snap.Templates
	} else {
		snapList = snap.NoteTemplates
	}
	var currentTplSnap *model.Template
	for i := range snapList {
		t := snapList[i]
		if t.ID == tplID && t.DeletedAt == nil {
			cp := t
			currentTplSnap = &cp
			if isCollection {
				cs.tplEditIsDefault = t.IsDefault
			}
			if t.UpdatedAt > cs.tplEditUpdatedAt && !cs.tplEditDirty {
				cs.tplEditUpdatedAt = t.UpdatedAt
				if len(bytes.TrimSpace(t.ContentJSON)) > 0 && !bytes.Equal(bytes.TrimSpace(t.ContentJSON), bytes.TrimSpace(cs.tplEditOrigJSON)) {
					cs.tplEditContentJSON = append(json.RawMessage(nil), t.ContentJSON...)
					if peekEd := a.ensurePeekEditor(); peekEd != nil {
						peekEd.SetDocument("tpl:"+tplID, t.ContentJSON)
						cs.tplEditOrigJSON = append(json.RawMessage(nil), peekEd.GetDocumentJSON()...)
					} else {
						cs.tplEditOrigJSON = append(json.RawMessage(nil), t.ContentJSON...)
					}
				}
			}
			break
		}
	}

	drawerW := a.collectionDrawerWidth(c, prefs, 624)

	colLabel := strings.TrimSpace(db.Name)
	if colLabel == "" {
		colLabel = "Untitled"
	}

	drawer := ui.Column(c).Key("col-tpl-peek").
		Absolute().
		Top(design.SurfaceHeaderBottom() + 10).
		Right(14).
		Bottom(14).
		Width(drawerW).
		ZIndex(20).
		Clip().
		Transition(design.WithMotion(c, design.TransitionDrawerRight()))
	design.ApplyLiquidGlass(c, drawer, design.GlassDrawer, design.SurfaceRadiusDrawer)

	recomputeTplDirty := func() {
		dn := strings.TrimSpace(cs.tplEditName)
		if dn == "" {
			dn = "Untitled"
		}
		cs.tplEditDirty = dn != cs.tplEditOrigName ||
			strings.TrimSpace(cs.tplEditTitlePattern) != cs.tplEditOrigPattern ||
			!slices.Equal(cs.tplEditTags, cs.tplEditOrigTags) ||
			a.isTemplateBodyPending() ||
			!bytes.Equal(bytes.TrimSpace(cs.tplEditContentJSON), bytes.TrimSpace(cs.tplEditOrigJSON))
	}

	persistNameNow := func() {
		a.stopTemplateSaveTimer()
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		desired := strings.TrimSpace(cs.tplEditName)
		if desired == "" {
			desired = "Untitled"
		}
		if desired == cs.tplEditOrigName {
			recomputeTplDirty()
			return
		}
		if isCollection {
			updated, err := ops.UpdateCollectionTemplate(context.Background(), db.ID, tplID, noteops.UpdateCollectionTemplateInput{
				Name: &desired,
			})
			if err != nil {
				cs.tplEditDirty = true
				a.ToastError("Failed to save template", err.Error())
				return
			}
			if updated != nil {
				cs.tplEditOrigName = updated.Name
				recomputeTplDirty()
				_ = a.st.Refresh(context.Background())
			}
		} else {
			updated, err := ops.UpdateTemplate(context.Background(), tplID, noteops.UpdateTemplateInput{
				Name: &desired,
			})
			if err != nil {
				cs.tplEditDirty = true
				a.ToastError("Failed to save template", err.Error())
				return
			}
			if updated != nil {
				cs.tplEditOrigName = updated.Name
				recomputeTplDirty()
				_ = a.st.Refresh(context.Background())
			}
		}
	}

	persistPatternNow := func() {
		a.stopTemplateSaveTimer()
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		desired := strings.TrimSpace(cs.tplEditTitlePattern)
		if desired == cs.tplEditOrigPattern {
			recomputeTplDirty()
			return
		}
		if isCollection {
			updated, err := ops.UpdateCollectionTemplate(context.Background(), db.ID, tplID, noteops.UpdateCollectionTemplateInput{
				TitlePattern: &desired,
			})
			if err != nil {
				cs.tplEditDirty = true
				a.ToastError("Failed to save template", err.Error())
				return
			}
			if updated != nil {
				cs.tplEditOrigPattern = updated.TitlePattern
				recomputeTplDirty()
				_ = a.st.Refresh(context.Background())
			}
		} else {
			updated, err := ops.UpdateTemplate(context.Background(), tplID, noteops.UpdateTemplateInput{
				TitlePattern: &desired,
			})
			if err != nil {
				cs.tplEditDirty = true
				a.ToastError("Failed to save template", err.Error())
				return
			}
			if updated != nil {
				cs.tplEditOrigPattern = updated.TitlePattern
				recomputeTplDirty()
				_ = a.st.Refresh(context.Background())
			}
		}
	}

	drawer.Children(func() {
		design.InRaised(func() {
			// 1. Calm Accent-Tinted Mote Template Editing Banner
			bannerText := "Editing note template"
			if isCollection {
				bannerText = fmt.Sprintf("You're editing a template in %s", truncateRunes(colLabel, 22))
			}
			ui.Row(c).Key("tpl-edit-banner-"+tplID).
				FillWidth().
				Padding(10, 14).
				Gap(6).
				AlignItems(ui.Center).
				Background(design.ColorBrandAccentSoft()).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorSurfaceRim()).
				Shrink(0).
				Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						design.Icon(c, "template", 14, design.ColorBrandAccent())
						ui.Text(c, bannerText).
							SingleLine().
							Shrink(1).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorBrandAccent())
						if cs.tplEditDirty {
							renderUnsavedStatusPill(c, "tpl", "Unsaved template changes")
						}
					})

					// Collection-only "Set as default" / "Default" toggle pill
					if isCollection {
						defLabel := "Set as default"
						defIcon := "check-circle"
						defTip := "Make this the default template for + New"
						if cs.tplEditIsDefault {
							defLabel = "Default"
							defIcon = "check"
							defTip = "Click to remove default template"
						}
						defBtn := ui.ButtonBase(c.Key("tpl-edit-default-btn")).
							Label(defLabel).
							Tooltip(defTip).
							Height(24).
							MinWidth(108).
							Padding(0, 9).
							Radius(design.RadiusPill).
							Row().Gap(4).Center().
							Shrink(0).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								ops := a.st.NoteOps()
								if ops == nil {
									return
								}
								target := tplID
								if cs.tplEditIsDefault {
									target = ""
								}
								if _, err := ops.SetDefaultCollectionTemplate(context.Background(), db.ID, target); err != nil {
									a.ToastError("Failed to update default template", err.Error())
									return
								}
								cs.tplEditIsDefault = target != ""
								_ = a.st.Refresh(context.Background())
								if cs.tplEditIsDefault {
									a.ToastSuccess("Set as default template")
								} else {
									a.ToastSuccess("Default template cleared")
								}
							})
						// Soft accent-tinted outline when active so "Done" remains the single solid primary CTA.
						if cs.tplEditIsDefault {
							defBtn.Background(design.ColorSurfaceCard()).Border(1, design.ColorBrandAccent())
						} else if defBtn.Hovered() {
							defBtn.Background(design.ColorWashHover()).Border(0.5, design.ColorBorder())
						} else {
							defBtn.Background(design.ColorSurfaceCard()).Border(0.5, design.ColorBorder())
						}
						defFg := design.ColorForeground()
						if cs.tplEditIsDefault {
							defFg = design.ColorBrandAccent()
						}
						defBtn.Children(func() {
							design.Icon(c, defIcon, 11.5, defFg)
							ui.Text(c, defLabel).SingleLine().Font(theme.UIFamily()).FontSize(11).FontWeight(500).TextColor(defFg)
						})
					}

					// 1-step "Use template" action -> flushes, closes editor, and instantiates immediately!
					useBtn := ui.ButtonBase(c.Key("tpl-edit-use-btn")).
						Label("Use template").
						Tooltip("Create from this template").
						Height(24).
						Padding(0, 9).
						Radius(design.RadiusPill).
						Row().Gap(4).AlignItems(ui.Center).
						Shrink(0).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							idCopy := tplID
							srcViewID := cs.tplEditSourceViewID
							a.closeCollectionTemplateEditor()
							if cs.editingTemplateID != "" {
								return // keep drawer open if flush failed
							}
							if isCollection {
								views := a.workspaceIdx(snap).ensureDBIndex(snap, db.ID).views
								var activeV model.View
								wantViewID := srcViewID
								if wantViewID == "" {
									wantViewID = cs.activeViewID
								}
								for _, v := range views {
									if v.ID == wantViewID {
										activeV = v
										break
									}
								}
								if activeV.ID == "" && len(views) > 0 {
									activeV = views[0]
								}
								a.instantiateCollectionTemplateFromView(db.ID, idCopy, props, activeV, "", "")
							} else {
								a.InstantiateNoteTemplateAndOpen(idCopy, a.activeContextFolderID())
							}
						})
					if useBtn.Hovered() {
						useBtn.Background(design.ColorWashHover()).Border(0.5, design.ColorBorder())
					} else {
						useBtn.Background(design.ColorSurfaceCard()).Border(0.5, design.ColorBorder())
					}
					useBtn.Children(func() {
						design.Icon(c, "file-plus", 11.5, design.ColorForeground())
						ui.Text(c, "Use template").SingleLine().Font(theme.UIFamily()).FontSize(11).FontWeight(500).TextColor(design.ColorForeground())
					})

					// Delete template button (destructive tint + ToastUndo)
					delBtn := ui.ButtonBase(c.Key("tpl-edit-del-btn")).
						Label("Delete template").
						Tooltip("Delete template").
						Size(24, 24).
						Radius(design.SurfaceRadiusControl()).
						Center().
						Shrink(0).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							a.flushTemplateEditor()
							var targetTpl model.Template
							if currentTplSnap != nil {
								targetTpl = *currentTplSnap
							} else {
								targetTpl = model.Template{
									ID:           tplID,
									Name:         strings.TrimSpace(cs.tplEditName),
									TitlePattern: strings.TrimSpace(cs.tplEditTitlePattern),
									ContentJSON:  append(json.RawMessage(nil), cs.tplEditContentJSON...),
									Tags:         append([]string(nil), cs.tplEditTags...),
									IsDefault:    cs.tplEditIsDefault,
								}
							}
							if isCollection {
								a.deleteCollectionTemplateWithUndo(db.ID, targetTpl)
							} else {
								a.deleteNoteTemplateWithUndo(targetTpl)
								a.clearNoteTemplateEditorIfDeleted(targetTpl.ID)
							}
						})
					if delBtn.Hovered() {
						delBtn.Background(design.ColorDestructiveSoft())
					}
					delBtn.Children(func() {
						design.Icon(c, "trash-2", 13, design.ColorDestructive())
					})

					// "Done" button (single solid primary CTA)
					design.AccentButton("tpl-edit-done-btn").
						Size(design.ButtonXs).
						Label("Done").
						Tooltip("Close (Esc)").
						OnClick(func() {
							a.closeCollectionTemplateEditor()
						}).
						Render(c)
				})

			// 2. Unified Template Editor Page (or honest load-error banner with Retry / no-body notice when !Content)
			if cs.tplEditLoadErr != "" && cs.tplEditLoadedID != tplID {
				ui.Column(c).Key("tpl-load-err-"+tplID).
					FillWidth().Grow(1).Shrink(1).MinHeight(0).
					Padding(32, 24).
					Center().
					Gap(10).
					Children(func() {
						design.Icon(c, "triangle-alert", 22, design.ColorDestructive())
						ui.Text(c, "Unable to load template").
							Font(theme.UIFamily()).
							FontSize(14).
							FontWeight(600).
							TextColor(design.ColorForeground())
						design.MutedLabel(c, cs.tplEditLoadErr)
						design.OutlineButton("tpl-retry-load").
							Size(design.ButtonXs).
							Label("Retry").
							OnClick(func() {
								cs.tplEditLoadErr = ""
								cs.tplEditLoadAttemptID = ""
								a.ensureTemplateEditorLoaded(dbID, tplID)
								a.st.Invalidate()
							}).
							Render(c)
					})
				return
			}

			contentEnabled := !isCollection || db.ParseSystemProps().Content
			renderTplHeader := func(c *ui.Context, padLeft, padRight float32) {
				ui.Column(c).Key("tpl-hdr-col-"+tplID).FillWidth().Padding(18, padRight, 10, padLeft).Gap(10).Shrink(0).Children(func() {
					// Template Name H1 Input
					prevName := cs.tplEditName
					nameInp := ui.TextInputBase(c.Key("tpl-edit-name-"+tplID), &cs.tplEditName).
						Label("Template name").
						FillWidth().
						Font(theme.UIFamily()).
						FontSize(24).
						FontWeight(700).
						TextColor(design.ColorForeground()).
						Placeholder("Untitled template").
						PlaceholderColor(theme.BlockPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false)
					if cs.tplEditFocusName {
						nameInp.Focus()
						cs.tplEditFocusName = false
					}
					if nameInp.Submitted() || nameInp.FocusLeft() {
						persistNameNow()
					} else if cs.tplEditName != prevName {
						cs.tplEditDirty = true
						a.scheduleTemplateEditorSave()
					}
					if (nameInp.Submitted() || nameInp.Shortcut(0, ui.KeyDown)) && a.peekEditor != nil {
						focusEditorStart(a.peekEditor)
					}

					// Optional Title Pattern row + human-friendly variable chips & live resolved preview
					ui.Row(c).Key("tpl-pattern-row-" + tplID).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
						ui.Row(c).Width(132).Height(26).Shrink(0).Padding(0, 6).Gap(6).AlignItems(ui.Center).Children(func() {
							design.Icon(c, "type", 12, design.ColorMutedForeground())
							ui.Text(c, "Title pattern").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground())
						})
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(6).Children(func() {
							// Optional Title Pattern row + @Today/@Now/@Time/@Weekday chips, inline @ autocomplete & live preview
							type tplVarSpec struct {
								token   string
								icon    string
								desc    string
								tooltip string
							}
							allVarSpecs := []tplVarSpec{
								{token: "@Today", icon: "calendar", desc: "Date when created", tooltip: "Insert @Today (creation date)"},
								{token: "@Now", icon: "timer", desc: "Date & time when created", tooltip: "Insert @Now (creation date & time)"},
								{token: "@Time", icon: "clock", desc: "Time when created", tooltip: "Insert @Time (creation time)"},
								{token: "@Weekday", icon: "calendar", desc: "Weekday when created", tooltip: "Insert @Weekday (creation weekday)"},
								{token: "@Tomorrow", icon: "calendar", desc: "Next day when created", tooltip: "Insert @Tomorrow (next day)"},
							}
							chipSpecs := allVarSpecs[:4]

							// Detect "@<asciiQuery>" ending at the current caret rune (works at start, middle, or end of Title pattern).
							detectPatMention := func(pat string, caretRune int) (startRune, endRune int, matches []tplVarSpec) {
								if pat == "" || pat == cs.tplPatMentionCancel {
									return -1, -1, nil
								}
								runes := []rune(pat)
								if caretRune < 0 || caretRune > len(runes) {
									caretRune = len(runes)
								}
								scan := caretRune
								qRunes := 0
								for scan > 0 && qRunes <= 12 {
									ch := runes[scan-1]
									if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
										scan--
										qRunes++
										continue
									}
									break
								}
								if scan == 0 || runes[scan-1] != '@' || qRunes > 12 {
									return -1, -1, nil
								}
								atRune := scan - 1
								if atRune > 0 {
									prev := runes[atRune-1]
									if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '.' || prev == '_' || prev == '-' {
										return -1, -1, nil
									}
								}
								qLow := strings.ToLower(string(runes[atRune+1 : caretRune]))
								for _, sp := range allVarSpecs {
									nameLow := strings.ToLower(strings.TrimPrefix(sp.token, "@"))
									// Once user already completed the exact @Token (e.g. "@Today"), close popup cleanly.
									if qLow == nameLow {
										return -1, -1, nil
									}
								}
								for _, sp := range allVarSpecs {
									nameLow := strings.ToLower(strings.TrimPrefix(sp.token, "@"))
									if qLow == "" || strings.HasPrefix(nameLow, qLow) {
										matches = append(matches, sp)
									}
								}
								if len(matches) == 0 {
									return -1, -1, nil
								}
								return atRune, caretRune, matches
							}

							patRunesLen := len([]rune(cs.tplEditTitlePattern))
							caretForDetect := cs.tplPatCaretRune
							if caretForDetect <= 0 && !cs.tplPatMentionOpen {
								caretForDetect = patRunesLen
							}
							mentionStart, mentionEnd, mentionMatches := detectPatMention(cs.tplEditTitlePattern, caretForDetect)
							applyPatMention := func(tok string) {
								runes := []rune(cs.tplEditTitlePattern)
								if mentionStart >= 0 && mentionStart <= mentionEnd && mentionEnd <= len(runes) {
									cs.tplEditTitlePattern = string(runes[:mentionStart]) + tok + string(runes[mentionEnd:])
									cs.tplPatCaretRune = mentionStart + len([]rune(tok))
								} else {
									cs.tplEditTitlePattern += tok
									cs.tplPatCaretRune = len([]rune(cs.tplEditTitlePattern))
								}
								cs.tplPatMentionOpen = false
								cs.tplPatMentionIdx = 0
								cs.tplPatMentionCancel = cs.tplEditTitlePattern
								persistPatternNow()
								a.st.Invalidate()
							}

							prevPat := cs.tplEditTitlePattern
							patMentionHandled := false
							patInp := ui.TextInputBase(c.Key("tpl-edit-pattern-"+tplID), &cs.tplEditTitlePattern).
								Label("Template title pattern").
								FillWidth().
								Height(26).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorForeground()).
								Placeholder("Optional, e.g. Weekly Sync — @Today").
								PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnTextKey(func(k ui.TextKey) bool {
									if !cs.tplPatMentionOpen {
										return false
									}
									livePat := k.Text()
									liveRunes := []rune(livePat)
									liveCaret := caretForDetect
									if livePat != cs.tplEditTitlePattern {
										delta := len(liveRunes) - len([]rune(cs.tplEditTitlePattern))
										if cs.tplPatCaretRune >= 0 && cs.tplPatCaretRune+delta >= 0 && cs.tplPatCaretRune+delta <= len(liveRunes) {
											liveCaret = cs.tplPatCaretRune + delta
										} else {
											liveCaret = len(liveRunes)
										}
									}
									if liveCaret < 0 || liveCaret > len(liveRunes) {
										liveCaret = len(liveRunes)
									}
									mStart, mEnd, mMatches := detectPatMention(livePat, liveCaret)
									if len(mMatches) == 0 && livePat != cs.tplEditTitlePattern && liveCaret != len(liveRunes) {
										mStart, mEnd, mMatches = detectPatMention(livePat, len(liveRunes))
									}
									if len(mMatches) == 0 {
										if k.Key == ui.KeyEscape {
											cs.tplEditTitlePattern = livePat
											cs.tplPatMentionOpen = false
											cs.tplPatMentionIdx = 0
											cs.tplPatMentionCancel = livePat
											a.st.Invalidate()
											return true
										}
										return false
									}
									switch k.Key {
									case ui.KeyDown:
										cs.tplPatMentionIdx = (cs.tplPatMentionIdx + 1) % len(mMatches)
										a.st.Invalidate()
										return true
									case ui.KeyUp:
										cs.tplPatMentionIdx = (cs.tplPatMentionIdx - 1 + len(mMatches)) % len(mMatches)
										a.st.Invalidate()
										return true
									case ui.KeyEnter, ui.KeyTab:
										idx := cs.tplPatMentionIdx
										if idx < 0 || idx >= len(mMatches) {
											idx = 0
										}
										cs.tplEditTitlePattern = livePat
										mentionStart, mentionEnd, mentionMatches = mStart, mEnd, mMatches
										patMentionHandled = true
										applyPatMention(mMatches[idx].token)
										k.SetText(cs.tplEditTitlePattern)
										return true
									case ui.KeyEscape:
										cs.tplEditTitlePattern = livePat
										cs.tplPatMentionOpen = false
										cs.tplPatMentionIdx = 0
										cs.tplPatMentionCancel = livePat
										a.st.Invalidate()
										return true
									}
									return false
								})
							if !patMentionHandled {
								if patInp.Focused() {
									_, selEnd := patInp.TextSelection()
									if selEnd >= 0 {
										cs.tplPatCaretRune = selEnd
									}
								}
								if cs.tplEditTitlePattern != prevPat {
									cs.tplPatMentionCancel = ""
									cs.tplPatMentionIdx = 0
								}
								if patInp.Focused() {
									mentionStart, mentionEnd, mentionMatches = detectPatMention(cs.tplEditTitlePattern, cs.tplPatCaretRune)
								}
								if patInp.Focused() && len(mentionMatches) > 0 {
									cs.tplPatMentionOpen = true
									cs.tplPatMentionRect = patInp.Bounds()
									if cs.tplPatMentionIdx >= len(mentionMatches) {
										cs.tplPatMentionIdx = 0
									}
								} else if !patInp.Focused() || len(mentionMatches) == 0 {
									cs.tplPatMentionOpen = false
								}
							}
							if !patMentionHandled {
								if patInp.Submitted() || patInp.FocusLeft() {
									persistPatternNow()
								} else if cs.tplEditTitlePattern != prevPat {
									cs.tplEditDirty = true
									a.scheduleTemplateEditorSave()
								}
							}

							if cs.tplPatMentionOpen && len(mentionMatches) > 0 {
								now := a.templateNow()
								matchesCopy := append([]tplVarSpec(nil), mentionMatches...)
								anchor := cs.tplPatMentionRect
								if anchor.W <= 0 {
									anchor = ui.Rect{X: 760, Y: 160, W: 260, H: 26}
								}
								mLeft, mTop, mFitH, _ := placePopover(c, anchor, design.AlignStart, 272, float32(28+len(matchesCopy)*36), 240)
								renderDeferredPatMention = func() {
									ui.Overlay(c, func() {
										design.NewPopover("tpl-pat-mention-pop").
											Menu().
											Width(272).
											Fit(mFitH).
											OnClickOutside(func() {
												cs.tplPatMentionOpen = false
												cs.tplPatMentionCancel = cs.tplEditTitlePattern
												a.st.Invalidate()
											}).
											Render(c, func(c *ui.Context) {
												design.MenuLabel(c, "Date & time")
												for i, sp := range matchesCopy {
													chosen := sp
													idx := i
													preview := formatTemplateVarPreview(chosen.token, now)
													design.NewMenuItem("tpl-pat-m-" + chosen.token).
														Icon(chosen.icon).
														Label(chosen.token + " · " + preview).
														Selected(idx == cs.tplPatMentionIdx).
														KeepFocus().
														OnClick(func() {
															applyPatMention(chosen.token)
														}).
														Render(c)
												}
											}).
											Absolute().Left(mLeft).Top(mTop).KeepFocus()
									})
								}
							}

							// Clickable @Today / @Now / @Time / @Weekday variable chips
							chipNow := a.templateNow()
							ui.Row(c).Key("tpl-var-chips-" + tplID).FillWidth().Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
								for _, spec := range chipSpecs {
									s := spec
									chipPreview := formatTemplateVarPreview(s.token, chipNow)
									chipBtn := ui.ButtonBase(c.Key("tpl-var-chip-"+tplID+"-"+s.token)).
										Label(s.token).
										Tooltip(fmt.Sprintf("Insert %s (%s)", s.token, chipPreview)).
										Height(22).
										Padding(0, 8).
										Radius(design.RadiusPill).
										Row().Gap(4).Center().
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											cur := cs.tplEditTitlePattern
											runes := []rune(cur)
											caret := cs.tplPatCaretRune
											isJoinChar := func(r rune) bool {
												return r == ' ' || r == '-' || r == '—' || r == '(' || r == '['
											}
											if cur == "" {
												cs.tplEditTitlePattern = s.token
												cs.tplPatCaretRune = len([]rune(s.token))
											} else if caret >= 0 && caret <= len(runes) {
												before := string(runes[:caret])
												after := string(runes[caret:])
												prefix := ""
												if len(runes[:caret]) > 0 && !isJoinChar(runes[caret-1]) {
													prefix = " "
												}
												suffix := ""
												if len(runes[caret:]) > 0 && runes[caret] != ' ' && runes[caret] != ')' && runes[caret] != ']' && runes[caret] != ',' && runes[caret] != '.' {
													suffix = " "
												}
												ins := prefix + s.token + suffix
												cs.tplEditTitlePattern = before + ins + after
												cs.tplPatCaretRune = caret + len([]rune(prefix+s.token))
											} else if isJoinChar(runes[len(runes)-1]) {
												cs.tplEditTitlePattern = cur + s.token
												cs.tplPatCaretRune = len([]rune(cs.tplEditTitlePattern))
											} else {
												cs.tplEditTitlePattern = cur + " " + s.token
												cs.tplPatCaretRune = len([]rune(cs.tplEditTitlePattern))
											}
											cs.tplPatMentionOpen = false
											persistPatternNow()
											a.st.Invalidate()
										})
									fg := design.ColorMutedForeground()
									if chipBtn.Hovered() {
										chipBtn.Background(design.ColorBrandAccentSoft()).Border(0.5, design.ColorBrandAccent())
										fg = design.ColorBrandAccent()
									} else {
										chipBtn.Background(design.ColorSurfaceSubtle()).Border(0.5, design.ColorBorder())
									}
									chipBtn.Children(func() {
										design.Icon(c, s.icon, 11, fg)
										ui.Text(c, s.token).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(11).
											FontWeight(500).
											TextColor(fg)
									})
								}
							})

							// Live resolved preview whenever Title pattern is non-empty
							if patTrim := strings.TrimSpace(cs.tplEditTitlePattern); patTrim != "" {
								resolved := tiptap.TemplateVariableReplacer(a.templateNow()).Replace(patTrim)
								ui.Row(c).Key("tpl-pattern-preview-" + tplID).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
									design.Icon(c, "eye", 11, design.ColorMutedForeground())
									ui.Text(c, "Preview:").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(11).
										TextColor(design.ColorMutedForeground())
									ui.Text(c, resolved).
										SingleLine().
										Shrink(1).
										Font(theme.UIFamily()).
										FontSize(11).
										FontWeight(500).
										TextColor(design.ColorForeground())
								})
							}
						})
					})

					// Pre-filled Tags row (works for both Note Templates & Collection Templates!)
					a.renderTemplateTagsRow(c, dbID, tplID)

					// Pre-filled Collection Properties (Collection Templates only)
					if isCollection {
						a.renderTemplatePropertiesList(c, db, tplID, props)
					}

					ui.Box(c).FillWidth().Height(0.5).Margin(4, 0, 0, 0).Background(design.ColorSurfaceRim())
				})
			}

			if contentEnabled {
				ui.Box(c).Key("tpl-editor-host-" + tplID).FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
					if a.peekEditor == nil {
						a.peekEditor = editor.New(a.buildEditorDeps())
					}
					a.wireNoteEditorDirectActions(a.peekEditor)
					if setter, ok := a.peekEditor.(backspaceToTitleSetter); ok {
						if prefs.BackspaceToTitle {
							setter.SetOnBackspaceToTitle(func() {
								cs.tplEditFocusName = true
								a.st.Invalidate()
							})
						} else {
							setter.SetOnBackspaceToTitle(nil)
						}
					}
					a.peekEditor.Render(c, contracts.BlockEditorProps{
						NoteID:          "tpl:" + tplID,
						InitialJSON:     cs.tplEditContentJSON,
						Compact:         false,
						SidePeek:        true,
						ReadOnly:        false,
						DisableComments: true,
						ShowTOC:         false,
						Typography:      prefs.Typography,
						PageWidth:       "full",
						Placeholder:     "Write template content, or '/' for blocks…",
						Renderer:        a.renderer,
						Header: func(c *ui.Context) {
							renderTplHeader(c, 48, 0)
						},
						OnUpAtDocStart: func() {
							cs.tplEditFocusName = true
							a.st.Invalidate()
						},
						OnEscape: func() {
							a.closeCollectionTemplateEditor()
						},
						OnChange: nil,
						OnDirty: func() {
							a.markTemplateBodyDirty(dbID, tplID, isCollection)
						},
					})
				})
			} else {
				sc := ui.Scroll(c).Key("tpl-props-scroll-" + tplID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
				design.ApplyScrollbar(sc, 0)
				sc.Children(func() {
					renderTplHeader(c, 50, 28)
					ui.Column(c).FillWidth().Padding(24, 20).Center().Gap(8).Children(func() {
						design.MutedLabel(c, "Document body is turned off for this collection.")
						design.OutlineButton("tpl-enable-content").
							Size(design.ButtonXs).
							Icon("file-text").
							Label("Enable Content").
							OnClick(func() {
								a.toggleCollectionSystemProp(db, "content")
							}).
							Render(c)
					})
				})
			}
		})
	})

	if drawer.PressedOutside() && !patMentionWasOpen && !cs.tplPatMentionOpen && !cs.peekTriggerPressed && !a.hasOpenCollectionPopover() && !a.peekEditorHasActiveOrInteractedOverlay() && !a.isNoteTagEditorOpen() && !a.shouldSuppressCollectionDrawerDismiss() {
		a.closeCollectionTemplateEditor()
	}
	if renderDeferredPatMention != nil {
		renderDeferredPatMention()
	}
}

func (a *App) renderTemplateTagsRow(c *ui.Context, dbID, tplID string) {
	cs := a.colState()
	ui.Row(c).Key("tpl-tags-row-" + tplID).FillWidth().MinHeight(28).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Row(c).Width(132).Shrink(0).Height(26).Padding(0, 6).Gap(6).AlignItems(ui.Center).Children(func() {
			design.Icon(c, "hash", 12, design.ColorMutedForeground())
			ui.Text(c, "Tags").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())
		})

		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
			var tplSnap state.WorkspaceSnapshot
			if a.st != nil {
				tplSnap = a.st.Snapshot()
			}
			for i, tag := range cs.tplEditTags {
				tagVal := tag
				idx := i
				tagBg, tagFg, tagDot := a.resolveTagColors(tplSnap, tagVal)
				pill := ui.Row(c).Key(fmt.Sprintf("tpl-tag-pill-%s-%d", tplID, idx)).
					Height(22).
					Padding(0, 4, 0, 8).
					Gap(3).
					Radius(design.RadiusPill).
					Background(tagBg).
					Border(0.5, design.Alpha(tagDot, 0.24)).
					AlignItems(ui.Center)
				pill.Children(func() {
					ui.Text(c, "#"+tagVal).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11).
						FontWeight(500).
						TextColor(tagFg)
					rmBtn := ui.ButtonBase(c.Key(fmt.Sprintf("tpl-tag-rm-%s-%d", tplID, idx))).
						Label("Remove tag "+tagVal).
						Tooltip("Remove tag").
						Size(15, 15).
						Radius(8).
						Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							next := make([]string, 0, len(cs.tplEditTags))
							for _, existing := range cs.tplEditTags {
								if !strings.EqualFold(existing, tagVal) {
									next = append(next, existing)
								}
							}
							a.saveTemplateTagsNow(dbID, tplID, next)
							a.st.Invalidate()
						})
					if rmBtn.Hovered() {
						rmBtn.Background(design.Alpha(tagDot, 0.22))
					}
					rmBtn.Children(func() {
						design.Icon(c, "x", 9.5, design.Alpha(tagFg, 0.78))
					})
				})
			}

			if cs.tplEditTagAdding {
				commitDraft := func() {
					raw := strings.TrimSpace(cs.tplEditTagDraft)
					raw = strings.TrimSpace(strings.TrimRight(raw, ","))
					raw = strings.TrimSpace(strings.TrimLeft(raw, "#"))
					cs.tplEditTagDraft = ""
					cs.tplEditTagAdding = false
					cs.tplEditTagFocus = false
					if raw != "" {
						next := append(append([]string(nil), cs.tplEditTags...), raw)
						a.saveTemplateTagsNow(dbID, tplID, next)
					}
					a.st.Invalidate()
				}
				inp := ui.TextInputBase(c.Key("tpl-tag-input-"+tplID), &cs.tplEditTagDraft).
					Label("Add template tag").
					Width(112).
					Height(22).
					Padding(0, 8).
					Radius(design.RadiusPill).
					Font(theme.UIFamily()).
					FontSize(11).
					TextColor(design.ColorForeground()).
					Placeholder("Tag name…").
					PlaceholderColor(design.ColorFieldPlaceholder()).
					CaretColor(theme.Caret()).
					SelectionColor(theme.Selection()).
					FocusRing(false).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEscape {
							k.SetText("")
							cs.tplEditTagDraft = ""
							cs.tplEditTagAdding = false
							cs.tplEditTagFocus = false
							a.st.Invalidate()
							return true
						}
						return false
					})
				design.ApplyFieldSurface(inp, inp.Hovered(), inp.Focused(), false)
				if cs.tplEditTagFocus {
					inp.Focus()
					cs.tplEditTagFocus = false
				}
				if strings.HasSuffix(cs.tplEditTagDraft, ",") || inp.Submitted() || inp.FocusLeft() {
					commitDraft()
				}
			} else {
				addBtn := ui.ButtonBase(c.Key("tpl-tag-add-"+tplID)).
					Label("Add template tag").
					Height(22).
					Padding(0, 7).
					Radius(design.RadiusPill).
					Row().Gap(3).AlignItems(ui.Center).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						cs.tplEditTagAdding = true
						cs.tplEditTagDraft = ""
						cs.tplEditTagFocus = true
						a.st.Invalidate()
					})
				if addBtn.Hovered() {
					addBtn.Background(design.ColorWashHover())
				}
				addBtn.Children(func() {
					design.Icon(c, "plus", 10.5, design.ColorMutedForeground())
					ui.Text(c, "Add tag").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11).
						TextColor(design.ColorMutedForeground())
				})
			}
		})
	})
}

// --- Floating Note Templates Submenu & Actions Popover ---

func (a *App) closeNoteTemplateMenus() {
	a.noteTplSubOpen = false
	a.noteTplSubSource = ""
	a.noteTplSubRect = ui.Rect{}
	a.noteTplSubFolderID = nil
	a.noteTplActionID = ""
	a.noteTplActionRect = ui.Rect{}
}

func (a *App) renderNoteTemplatesSubmenuPopover(c *ui.Context, snap state.WorkspaceSnapshot, parentLeft, parentW float32) {
	if !a.noteTplSubOpen {
		return
	}
	templates := sortedTemplatesStable(snap.NoteTemplates)
	const subW float32 = 252
	estH := float32(96 + len(templates)*int(design.MenuRowH))
	if len(templates) == 0 {
		estH = 120
	}
	if estH > 380 {
		estH = 380
	}
	subLeft, subTop := placeFloatingSubmenu(c, parentLeft, parentW, a.noteTplSubRect, subW, estH)
	g := design.GeoOf()
	rowR := design.InnerRadius(design.SurfaceRadiusPopover(), g.MenuPad)
	iconBtnR := design.InnerRadius(rowR, 3)

	var activeActionTpl *model.Template
	activeActionIdx := -1
	if a.noteTplActionID != "" {
		for i := range templates {
			if templates[i].ID == a.noteTplActionID {
				cp := templates[i]
				activeActionTpl = &cp
				activeActionIdx = i
				break
			}
		}
		if activeActionTpl == nil {
			a.noteTplActionID = ""
			a.noteTplActionRect = ui.Rect{}
		}
	}

	design.NewPopover("note-templates-submenu").
		Menu().
		Width(subW).
		Fit(380).
		Render(c, func(c *ui.Context) {
			design.MenuLabel(c, "Note templates")

			if len(templates) == 0 {
				ui.Row(c).FillWidth().Padding(4, g.MenuPad+g.MenuRowPx, 8, g.MenuPad+g.MenuRowPx).Children(func() {
					ui.Text(c, "No templates yet.").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(g.TextXS).
						TextColor(design.ColorMutedForeground())
				})
			} else {
				for _, t := range templates {
					tpl := t
					tplName := strings.TrimSpace(tpl.Name)
					if tplName == "" {
						tplName = "Untitled"
					}
					actionsOpen := a.noteTplActionID == tpl.ID

					var rowBox ui.Element
					rowBox = ui.Row(c).Key("note-tpl-sub-row-"+tpl.ID).
						Margin(0, g.MenuPad).
						Height(g.MenuRowH).
						Padding(0, 4, 0, g.MenuRowPx).
						Gap(4).
						AlignItems(ui.Center).
						Radius(rowR).
						Shrink(0).
						Transition(design.WithMotion(c, design.TransitionColors()))
					lit := rowBox.Hovered() || actionsOpen
					if actionsOpen {
						rowBox.Background(design.ColorWashActive())
					} else if rowBox.Hovered() {
						rowBox.Background(design.ColorWashHover())
					}
					if rowBox.RightClicked() {
						a.noteTplActionID = tpl.ID
						a.noteTplActionRect = rowBox.Bounds()
						a.st.Invalidate()
					}
					rowFg := design.ColorForeground()
					rowBox.Children(func() {
						useBtn := ui.ButtonBase(c.Key("note-tpl-sub-use-" + tpl.ID)).
							Label("Note template: " + tplName).
							Grow(1).Shrink(1).MinWidth(0).Height(g.MenuRowH).
							Row().Gap(g.MenuGap).AlignItems(ui.Center).Justify(ui.Start).
							FocusRing(false).Cursor(ui.CursorPointer).
							OnClick(func() {
								folderCopy := a.noteTplSubFolderID
								a.closeAllMenus()
								a.InstantiateNoteTemplateAndOpen(tpl.ID, folderCopy)
							})
						useBtn.Children(func() {
							design.Icon(c, "template", 15, rowFg)
							ui.Text(c, tplName).
								SingleLine().
								Grow(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(g.Text).
								FixedLineHeight(design.TextSMLine).
								TextColor(rowFg)
						})

						moreBtn := ui.ButtonBase(c.Key("note-tpl-sub-more-"+tpl.ID)).
							Label("Actions for "+tplName).
							Tooltip("Template options").
							Size(24, 24).
							Radius(iconBtnR).
							Center().
							Shrink(0).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								if a.noteTplActionID == tpl.ID {
									a.noteTplActionID = ""
									a.noteTplActionRect = ui.Rect{}
								} else {
									a.noteTplActionID = tpl.ID
									a.noteTplActionRect = rowBox.Bounds()
								}
								a.st.Invalidate()
							})
						if moreBtn.Hovered() || actionsOpen {
							moreBtn.Background(design.ColorWashActive())
						}
						moreCol := design.ColorMutedForeground()
						if lit || moreBtn.Hovered() {
							moreCol = rowFg
						} else {
							moreBtn.Opacity(0.55)
						}
						moreBtn.Children(func() {
							design.Icon(c, "ellipsis", 14, moreCol)
						})
					})
				}
			}

			design.MenuSeparator(c)

			design.NewMenuItem("ntpl-new").
				Icon("plus").
				Label("New template").
				OnClick(func() {
					a.closeAllMenus()
					a.CreateAndOpenNoteTemplate()
				}).
				Render(c)
		}).
		Absolute().Left(subLeft).Top(subTop)

	if activeActionTpl != nil {
		a.renderNoteTemplateActionsPopoverBody(c, templates, activeActionIdx, *activeActionTpl, subLeft, subW, a.noteTplActionRect)
	}
}

func (a *App) renderNoteTemplateActionsPopoverBody(c *ui.Context, templates []model.Template, activeIdx int, tpl model.Template, parentLeft, parentW float32, rowRect ui.Rect) {
	const actW float32 = 180
	actH := float32(116)
	showReorder := len(templates) > 1 && activeIdx >= 0
	if showReorder {
		actH = 180
	}
	if rowRect.H <= 0 {
		rowRect = ui.Rect{X: parentLeft, Y: 120, W: parentW, H: design.MenuRowH}
	}
	actLeft, actTop := placeFloatingSubmenu(c, parentLeft, parentW, rowRect, actW, actH)
	closeActionsOnly := func() {
		a.noteTplActionID = ""
		a.noteTplActionRect = ui.Rect{}
		a.st.Invalidate()
	}
	design.NewPopover("note-tpl-actions-pop").
		Menu().
		Width(actW).
		Render(c, func(c *ui.Context) {
			if c.Shortcut(0, ui.KeyEscape) {
				closeActionsOnly()
				return
			}
			design.NewMenuItem("ntpl-act-edit-" + tpl.ID).
				Icon("pencil").
				Label("Edit").
				OnClick(func() {
					a.closeAllMenus()
					a.openNoteTemplateEditor(tpl.ID, true)
				}).
				Render(c)
			design.NewMenuItem("ntpl-act-dup-" + tpl.ID).
				Icon("copy").
				Label("Duplicate").
				OnClick(func() {
					ops := a.st.NoteOps()
					if ops == nil {
						return
					}
					if _, err := ops.DuplicateTemplate(context.Background(), tpl.ID); err != nil {
						a.ToastError("Failed to duplicate template", err.Error())
						return
					}
					a.noteTplActionID = ""
					a.noteTplActionRect = ui.Rect{}
					_ = a.st.Refresh(context.Background())
					a.ToastSuccess("Template duplicated")
				}).
				Render(c)
			if showReorder {
				design.MenuSeparator(c)
				design.NewMenuItem("ntpl-act-up-" + tpl.ID).
					Icon("arrow-up").
					Label("Move up").
					Disabled(activeIdx <= 0).
					OnClick(func() {
						a.moveNoteTemplate(templates, activeIdx, -1)
					}).
					Render(c)
				design.NewMenuItem("ntpl-act-down-" + tpl.ID).
					Icon("arrow-down").
					Label("Move down").
					Disabled(activeIdx >= len(templates)-1).
					OnClick(func() {
						a.moveNoteTemplate(templates, activeIdx, 1)
					}).
					Render(c)
			}
			design.MenuSeparator(c)
			design.NewMenuItem("ntpl-act-del-" + tpl.ID).
				Icon("bin").
				Label("Delete").
				Destructive(true).
				OnClick(func() {
					a.noteTplActionID = ""
					a.noteTplActionRect = ui.Rect{}
					a.deleteNoteTemplateWithUndo(tpl)
					a.clearNoteTemplateEditorIfDeleted(tpl.ID)
				}).
				Render(c)
		}).
		Modal().Focusable().FocusRing(false).AutoFocus().
		Absolute().Left(actLeft).Top(actTop)
}

// renderNoteTemplateActionMenus renders standalone Note Template action menus opened from
// the Blank Note quick-start footer bar (outside Sidebar/Topbar add menus).
func (a *App) renderNoteTemplateActionMenus(c *ui.Context, snap state.WorkspaceSnapshot) {
	if a.noteTplSubOpen || a.noteTplActionID == "" || a.noteTplSubSource != "blank" {
		return
	}
	var target *model.Template
	for i := range snap.NoteTemplates {
		if snap.NoteTemplates[i].ID == a.noteTplActionID {
			cp := snap.NoteTemplates[i]
			target = &cp
			break
		}
	}
	if target == nil {
		a.noteTplActionID = ""
		a.noteTplSubSource = ""
		return
	}
	left, top, _, _ := placePopover(c, a.noteTplActionRect, design.AlignStart, 180, 116, 200)
	ui.Overlay(c, func() {
		ui.Box(c).Key("note-tpl-blank-act-backdrop").
			Absolute().Top(0).Right(0).Bottom(0).Left(0).
			OnClick(func() {
				a.closeNoteTemplateMenus()
				a.st.Invalidate()
			})
		design.NewPopover("note-tpl-actions-pop").
			Menu().
			Width(180).
			Render(c, func(c *ui.Context) {
				if c.Shortcut(0, ui.KeyEscape) {
					a.closeNoteTemplateMenus()
					a.st.Invalidate()
					return
				}
				tpl := *target
				design.NewMenuItem("ntpl-act-edit-" + tpl.ID).
					Icon("pencil").
					Label("Edit").
					OnClick(func() {
						a.closeNoteTemplateMenus()
						a.openNoteTemplateEditor(tpl.ID, true)
					}).
					Render(c)
				design.NewMenuItem("ntpl-act-dup-" + tpl.ID).
					Icon("copy").
					Label("Duplicate").
					OnClick(func() {
						ops := a.st.NoteOps()
						if ops == nil {
							return
						}
						if _, err := ops.DuplicateTemplate(context.Background(), tpl.ID); err != nil {
							a.ToastError("Failed to duplicate template", err.Error())
							return
						}
						a.closeNoteTemplateMenus()
						_ = a.st.Refresh(context.Background())
						a.ToastSuccess("Template duplicated")
					}).
					Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("ntpl-act-del-" + tpl.ID).
					Icon("bin").
					Label("Delete").
					Destructive(true).
					OnClick(func() {
						a.closeNoteTemplateMenus()
						a.deleteNoteTemplateWithUndo(tpl)
						a.clearNoteTemplateEditorIfDeleted(tpl.ID)
					}).
					Render(c)
			}).
			Modal().Focusable().FocusRing(false).AutoFocus().
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderTemplatePropertiesList(
	c *ui.Context,
	db model.Database,
	tplID string,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	rowKey := templateEditRowKey(tplID)
	dbIdx := a.activeDBIndex(db.ID)
	prefix := "tpl"

	ui.Column(c).Key("tpl-props-list-" + tplID).FillWidth().Gap(3).Children(func() {
		for _, p := range props {
			prop := p
			if model.IsComputedTimestampPropType(prop.Type) {
				continue
			}
			draft := cs.tplEditProps[prop.ID]
			var meta parsedPropMeta
			if dbIdx != nil {
				meta = dbIdx.propMeta[prop.ID]
			}
			dv := decodeCellValForProp(prop.Type, draft.ValueJSON, meta)
			textVal, boolVal := dv.Text, dv.Bool

			itemRow := ui.Row(c).Key("tpl-prop-row-" + prop.ID).FillWidth().MinHeight(30).AlignItems(ui.Center).Gap(8)
			itemRow.Children(func() {
				// Property label column
				ui.Row(c).Width(132).Shrink(0).Height(26).Padding(0, 6).Gap(6).AlignItems(ui.Center).Children(func() {
					design.Icon(c, propTypeIcon(prop.Type), 12, design.ColorMutedForeground())
					ui.Text(c, prop.Name).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						SingleLine().
						Shrink(1)
				})

				// Value control column (reuses exact Select / Status / Multi-Select popovers & inline inputs!)
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
					switch prop.Type {
					case "checkbox":
						next := !boolVal
						design.Checkbox(c, boolVal,
							design.WithCheckboxID(prefix+"-cb-"+tplID+"-"+prop.ID),
							design.WithSurfaceStyle(),
							design.WithCheckboxOnClick(func() { a.saveCollectionCellValue(rowKey, prop, "", next) }),
						)
					case "select", "status":
						optLabel, optColor := dv.DisplayText, dv.DisplayColor
						if !meta.HasOptions && textVal != "" {
							optLabel, optColor = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(prop.ConfigJSON), textVal)
						}
						selBtn := ui.ButtonBase(c.Key(prefix+"-sel-"+tplID+"-"+prop.ID)).
							Label("Template property: "+prop.Name).
							Height(26).Padding(0, 6).Radius(6).
							Row().AlignItems(ui.Center).
							FocusRing(false).Cursor(ui.CursorPointer)
						selBtn.OnClick(func() {
							a.openSelectCellPopover(db.ID, rowKey, prop.ID, selBtn.Bounds())
						})
						if selBtn.Hovered() {
							selBtn.Background(design.ColorWashHover())
						}
						selBtn.Children(func() {
							if optLabel != "" {
								renderSemanticPill(c, optLabel, optColor)
							} else {
								ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
							}
						})
					case "multi_select":
						ids := dv.MultiIDs
						var fallbackOpts []collectionPropDraftOption
						if !meta.HasOptions && len(ids) > 0 {
							fallbackOpts = parsePropertyOptionsOrdered(prop.ConfigJSON)
						}
						msBtn := ui.ButtonBase(c.Key(prefix+"-ms-"+tplID+"-"+prop.ID)).
							Label("Template property: "+prop.Name).
							Grow(1).MinHeight(26).Padding(3, 6).Radius(6).
							Row().Wrap().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).Cursor(ui.CursorPointer)
						msBtn.OnClick(func() {
							a.openMultiSelectCellPopover(db.ID, rowKey, prop.ID, msBtn.Bounds())
						})
						if msBtn.Hovered() {
							msBtn.Background(design.ColorWashHover())
						}
						msBtn.Children(func() {
							if len(ids) == 0 {
								ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
								return
							}
							if meta.HasOptions {
								for _, b := range dv.MultiBadges {
									renderSemanticPill(c, b.Label, b.Color)
								}
							} else {
								for _, id := range ids {
									if lbl, col := resolveSelectOptionDisplay(fallbackOpts, id); lbl != "" {
										renderSemanticPill(c, lbl, col)
									}
								}
							}
						})
					case "date":
						dateBtn := ui.ButtonBase(c.Key(prefix+"-date-"+tplID+"-"+prop.ID)).
							Label("Template property: "+prop.Name).
							Grow(1).Shrink(1).MinWidth(0).Height(26).Padding(0, 6).Radius(6).
							Row().Justify(ui.Start).AlignItems(ui.Center).Gap(5).
							FocusRing(false).Cursor(ui.CursorPointer)
						dateBtn.OnClick(func() {
							a.openDatePickerPopover("cell", db.ID, rowKey, prop.ID, "", textVal, dateBtn.Bounds())
						})
						if dateBtn.Hovered() {
							dateBtn.Background(design.ColorWashHover())
						}
						dateBtn.Children(func() {
							if textVal == "" {
								ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
							} else if isDynamicTodayTemplateVal(textVal) {
								todayDisp := formatDisplayDate(a.templateNow().Format("2006-01-02"))
								design.Icon(c, "calendar", 11.5, design.ColorBrandAccent())
								ui.Text(c, "@Today").Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorBrandAccent()).SingleLine()
								ui.Text(c, "when created").Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
								ui.Text(c, "· "+todayDisp).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
							} else {
								design.Icon(c, "calendar", 11.5, design.ColorMutedForeground())
								ui.Text(c, formatDisplayDate(textVal)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
							}
						})
					default:
						editKey := prefix + ":" + rowKey
						if cs.editingRowID == editKey && cs.editingPropID == prop.ID {
							numInvalid := false
							if prop.Type == "number" {
								_, nErr := validateAndEncodeCellValueJSON(prop.Type, cs.editingText, false)
								numInvalid = nErr != nil
							}
							ui.Column(c).Key(prefix + "-inp-col-" + tplID + "-" + prop.ID).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
								wrapRow := ui.Row(c).Key(prefix+"-inp-wrap-"+tplID+"-"+prop.ID).
									FillWidth().Height(26).Padding(0, 6).Radius(6).
									AlignItems(ui.Center).
									Cursor(ui.CursorText).
									Transition(design.WithMotion(c, design.TransitionColors()))
								design.ApplyFieldSurface(wrapRow, wrapRow.Hovered(), true, numInvalid)
								var wrapInp ui.Element
								wrapRow.Children(func() {
									inp := ui.TextInputBase(c.Key(prefix+"-inp-"+tplID+"-"+prop.ID), &cs.editingText).
										Grow(1).FillHeight().MinWidth(0).
										Font(theme.UIFamily()).FontSize(design.TextXS).
										TextColor(design.ColorForeground()).
										Placeholder(placeholderForPropType(prop.Type)).PlaceholderColor(design.ColorFieldPlaceholder()).
										CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
										FocusRing(false)
									wrapInp = inp
									justFocused := false
									if cs.editingFocus {
										inp.Focus()
										cs.editingFocus = false
										justFocused = true
									}
									if inp.Shortcut(0, ui.KeyEscape) {
										cs.editingRowID = ""
										cs.editingPropID = ""
									} else if inp.Submitted() || (!justFocused && inp.FocusLeft()) {
										v := cs.editingText
										if _, vErr := validateAndEncodeCellValueJSON(prop.Type, v, false); vErr != nil {
											if inp.Submitted() {
												cs.editingFocus = true
											}
											a.st.Invalidate()
											return
										}
										cs.editingRowID = ""
										cs.editingPropID = ""
										a.saveCollectionCellValue(rowKey, prop, v, false)
									}
								})
								design.AttachFieldFocus(wrapRow, wrapInp)
								if numInvalid {
									ui.Text(c, "Enter a valid number (Esc to cancel)").
										Font(theme.UIFamily()).FontSize(10.5).
										TextColor(design.ColorDestructive()).SingleLine()
								}
							})
						} else {
							vBtn := ui.ButtonBase(c.Key(prefix+"-val-"+tplID+"-"+prop.ID)).
								Label("Template property: "+prop.Name).
								Grow(1).Shrink(1).MinWidth(0).Height(26).Padding(0, 6).Radius(6).
								Row().Justify(ui.Start).AlignItems(ui.Center).
								FocusRing(false).Cursor(ui.CursorText).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									cs.editingRowID = editKey
									cs.editingPropID = prop.ID
									cs.editingText = textVal
									cs.editingFocus = true
									a.st.Invalidate()
								})
							if vBtn.Hovered() {
								vBtn.Background(design.ColorWashHover())
							}
							vBtn.Children(func() {
								if textVal == "" {
									ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
								} else if prop.Type == "url" {
									ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(theme.Link()).SingleLine().Shrink(1)
								} else {
									ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
								}
							})
						}
					}
				})
			})
		}

		// "+ Add a property" button
		ui.Row(c).FillWidth().Padding(2, 0, 0, 0).Children(func() {
			var addBtn ui.Element
			addBtn = design.GhostButton("tpl-add-prop").
				Size(design.ButtonXs).
				Icon("plus").
				Label("Add a property").
				OnClick(func() { a.openNewPropertyPopover(db.ID, addBtn.Bounds()) }).
				Render(c)
		})
	})
}

// --- Template Instantiation + View Filter / Board Override Inheritance ---

func buildViewInheritedPropertyOverrides(
	props []model.PropertyDefinition,
	activeView model.View,
	overridePropID string,
	overrideVal string,
) map[string]any {
	propByID := make(map[string]model.PropertyDefinition, len(props))
	for _, p := range props {
		propByID[p.ID] = p
	}
	resolveOptID := func(prop model.PropertyDefinition, raw string) string {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return ""
		}
		for _, o := range parsePropertyOptionsOrdered(prop.ConfigJSON) {
			if o.ID == trimmed || strings.EqualFold(o.Label, trimmed) {
				return o.ID
			}
		}
		return trimmed
	}

	out := make(map[string]any)
	filterCfg := parseViewFilterConfig(activeView.FilterJSON)
	if filterCfg.MatchMode != "or" || len(filterCfg.Rules) == 1 {
		multiInherited := make(map[string][]string)
		for _, rule := range filterCfg.Rules {
			if overridePropID != "" && rule.PropID == overridePropID {
				continue
			}
			p, ok := propByID[rule.PropID]
			if !ok {
				continue
			}
			switch p.Type {
			case "select", "status":
				if rule.Op == "is" && strings.TrimSpace(rule.Value) != "" {
					out[p.ID] = resolveOptID(p, rule.Value)
				}
			case "multi_select":
				if rule.Op == "contains" && strings.TrimSpace(rule.Value) != "" {
					oid := resolveOptID(p, rule.Value)
					if oid != "" && !slices.Contains(multiInherited[p.ID], oid) {
						multiInherited[p.ID] = append(multiInherited[p.ID], oid)
					}
				}
			case "checkbox":
				if rule.Op == "checked" {
					out[p.ID] = true
				}
			}
		}
		for pid, ids := range multiInherited {
			if len(ids) > 0 {
				out[pid] = ids
			}
		}
	}

	if overridePropID != "" && overrideVal != "" {
		if p, ok := propByID[overridePropID]; ok {
			switch p.Type {
			case "multi_select":
				out[p.ID] = []string{resolveOptID(p, overrideVal)}
			case "checkbox":
				out[p.ID] = overrideVal == "true"
			default:
				out[p.ID] = resolveOptID(p, overrideVal)
			}
		}
	}
	return out
}

func (a *App) instantiateCollectionTemplateFromView(
	dbID string,
	tplID string,
	props []model.PropertyDefinition,
	activeView model.View,
	overridePropID string,
	overrideVal string,
) {
	ops := a.st.NoteOps()
	if ops == nil || dbID == "" || tplID == "" {
		return
	}
	overrides := buildViewInheritedPropertyOverrides(props, activeView, overridePropID, overrideVal)
	created, err := ops.InstantiateCollectionTemplate(context.Background(), dbID, tplID, noteops.InstantiateCollectionTemplateInput{
		Properties: overrides,
	})
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("Failed to apply template", err.Error())
		}
		return
	}
	_ = a.st.Refresh(context.Background())
	a.openCollectionSidePeek(created.ID, true)
}
