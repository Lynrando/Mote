package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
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

type editorOverlayReporter interface {
	HasOpenOverlay() bool
	OverlayInteractedThisFrame() bool
}

func (a *App) peekEditorHasOpenOverlay() bool {
	if a == nil || a.peekEditor == nil {
		return false
	}
	if rep, ok := a.peekEditor.(editorOverlayReporter); ok {
		return rep.HasOpenOverlay()
	}
	return false
}

func (a *App) peekEditorHasActiveOrInteractedOverlay() bool {
	if a == nil || a.peekEditor == nil {
		return false
	}
	if rep, ok := a.peekEditor.(editorOverlayReporter); ok {
		return rep.HasOpenOverlay() || rep.OverlayInteractedThisFrame()
	}
	return false
}

// renderRouteNoteCollectionSidePeek mounts Collection Record / Template Side-Peek in place over RouteNote
// so interacting with an embedded Collection never ejects the user from their current Note.
func (a *App) renderRouteNoteCollectionSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
) {
	a.drainPendingTemplateFlush()
	cs := a.colState()
	if cs.editingTemplateID == "" && cs.peekNoteID == "" {
		return
	}
	var dbID string
	if cs.editingTemplateID != "" && cs.tplEditDBID != "" {
		dbID = cs.tplEditDBID
	} else if cs.peekNoteID != "" {
		dbID = cs.peekDBID
		if dbID == "" {
			dbID = a.findNoteDBIDForSnap(snap, cs.peekNoteID)
			cs.peekDBID = dbID
		}
	}
	db, found := a.findDatabaseForSnap(snap, dbID)
	if !found && (snap.IncludesHidden || a.route == RouteHidden) {
		db, found = a.st.FindDatabaseAny(dbID)
	}
	if !found {
		return
	}
	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, db.ID)
	sysProps := idx.dbSystemProps(db)
	props := dbIdx.props
	lookup := newDBCellLookup(dbIdx)
	if cs.editingTemplateID != "" && cs.tplEditDBID == db.ID {
		tplKey := templateEditRowKey(cs.editingTemplateID)
		lookup = lookup.withTemplateDrafts(tplKey, cs.tplEditProps, dbIdx)
		a.renderCollectionTemplateSidePeek(c, snap, prefs, db, props)
	} else if cs.peekNoteID != "" {
		a.renderCollectionSidePeek(c, snap, prefs, dbIdx, db, sysProps, props, lookup)
	}

	// Mount Side-Peek's interactive popovers strictly ABOVE the drawer.
	a.renderPropertyEditorPopover(c, db, "")
	a.renderSelectCellPopover(c, db, props, lookup, "")
	a.renderMultiSelectCellPopover(c, db, props, lookup, "")
	a.renderDatePickerPopover(c, db, model.View{}, props, "")
	a.renderRecordPropVisibilityPopover(c, db, props)
	a.renderRecordLayoutPopover(c, db)
}

// --- Side-Peek Drawer (Mounts Exact Same editor.BlockEditor as Standalone Documents!) ---

func (a *App) openCollectionRecordOnClick(c *ui.Context, el ui.Element, noteID string) {
	mods := el.ClickModifiers()
	if c != nil {
		mods |= c.Modifiers()
	}
	if mods&(ui.Cmd|ui.Ctrl) != 0 {
		a.OpenNote(noteID)
		return
	}
	a.openCollectionSidePeek(noteID, false)
}

func (a *App) setCollectionDetailsOpen(open bool) {
	cs := a.colState()
	cs.rightDetailsOpen = open
	if a.st != nil {
		_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
			p.CollectionDetailsOpen = open
		})
		a.st.Invalidate()
	}
}

func (a *App) openCollectionSidePeek(noteID string, focusTitle bool) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	a.closeCollectionPopovers()
	cs := a.colState()
	if !a.flushTemplateEditor() {
		a.st.Invalidate()
		return
	}
	if !a.flushPeekNote() {
		a.st.Invalidate()
		return
	}
	cs.editingTemplateID = ""
	cs.tplEditDBID = ""
	cs.tplEditScope = ""
	cs.tplEditLoadedID = ""
	cs.tplEditLoadErr = ""
	cs.tplEditLoadAttemptID = ""
	if cs.peekNoteID != id {
		cs.showHiddenRecordProps = false
	}
	cs.peekNoteID = id
	if n, ok := a.st.FindNoteAny(id); ok && n.DatabaseID != nil {
		cs.peekDBID = strings.TrimSpace(*n.DatabaseID)
	} else {
		cs.peekDBID = ""
	}
	cs.peekFocusTitle = focusTitle
	cs.peekTitleEscCanceled = false
	if cs.peekLoadedID != id {
		cs.peekLoadedID = ""
		cs.peekLoadFailedID = ""
	}
	a.ensurePeekNoteLoaded(id)
	a.st.Invalidate()
}

func (a *App) stopPeekSaveTimer(cs *collectionViewState) {
	if cs == nil {
		return
	}
	cs.peekSaveMu.Lock()
	if cs.peekSaveTimer != nil {
		cs.peekSaveTimer.Stop()
		cs.peekSaveTimer = nil
	}
	cs.peekSaveTimerGen++
	cs.peekSaveDue = false
	cs.peekSaveMu.Unlock()
}

func (a *App) resetPeekSaveState(cs *collectionViewState, noteID string, origJSON json.RawMessage) {
	if cs == nil {
		return
	}
	cs.peekSaveMu.Lock()
	if cs.peekSaveTimer != nil {
		cs.peekSaveTimer.Stop()
		cs.peekSaveTimer = nil
	}
	cs.peekSaveTimerGen++
	cs.peekSaveSeq++
	cs.peekSavedSeq = cs.peekSaveSeq
	cs.peekSaveNoteID = noteID
	cs.peekSaveOrigJSON = append(json.RawMessage(nil), origJSON...)
	cs.peekPendingBody = false
	cs.peekSaveDue = false
	cs.peekHasAsyncRes = false
	cs.peekAsyncNoteID = ""
	cs.peekAsyncJSON = nil
	cs.peekAsyncSeq = 0
	cs.peekAsyncErr = ""
	cs.peekSaveMu.Unlock()
}

func (a *App) isPeekBodyPending(cs *collectionViewState) bool {
	if cs == nil {
		return false
	}
	cs.peekSaveMu.Lock()
	pending := cs.peekPendingBody
	cs.peekSaveMu.Unlock()
	return pending
}

func (a *App) markPeekBodyDirty(rowID string) {
	cs := a.colState()
	if cs == nil || strings.TrimSpace(rowID) == "" || a.isClosed() {
		return
	}
	cs.peekDirty = true
	cs.peekSaveMu.Lock()
	cs.peekSaveNoteID = rowID
	cs.peekPendingBody = true
	cs.peekSaveDue = false
	cs.peekSaveSeq++
	seq := cs.peekSaveSeq
	cs.peekSaveTimerGen++
	gen := cs.peekSaveTimerGen
	if cs.peekSaveTimer != nil {
		cs.peekSaveTimer.Stop()
	}
	cs.peekSaveTimer = time.AfterFunc(noteAutosaveDebounce, func() {
		a.onPeekAutosaveTimer(cs, rowID, gen, seq)
	})
	cs.peekSaveMu.Unlock()
}

func (a *App) onPeekAutosaveTimer(cs *collectionViewState, rowID string, gen, seq uint64) {
	if cs == nil || a.isClosed() {
		return
	}
	cs.peekSaveMu.Lock()
	if cs.peekSaveNoteID != rowID || cs.peekSaveTimerGen != gen || !cs.peekPendingBody {
		cs.peekSaveMu.Unlock()
		return
	}
	cs.peekSaveMu.Unlock()

	var rawCopy json.RawMessage
	captured := false
	ok := a.peekEditorGate.trySnapshot(func() {
		cs.peekSaveMu.Lock()
		valid := !a.isClosed() && cs.peekSaveNoteID == rowID && cs.peekSaveTimerGen == gen && cs.peekPendingBody
		cs.peekSaveMu.Unlock()
		if !valid || a.peekEditor == nil {
			return
		}
		raw := a.peekEditor.GetDocumentJSON()
		rawCopy = append(json.RawMessage(nil), raw...)
		cs.peekSaveMu.Lock()
		if cs.peekSaveNoteID == rowID && cs.peekSaveTimerGen == gen && cs.peekPendingBody {
			cs.peekPendingBody = false
			cs.peekSaveDue = false
			captured = true
		}
		cs.peekSaveMu.Unlock()
	})
	if !ok {
		cs.peekSaveMu.Lock()
		if !a.isClosed() && cs.peekSaveNoteID == rowID && cs.peekSaveTimerGen == gen && cs.peekPendingBody {
			cs.peekSaveDue = true
		}
		cs.peekSaveMu.Unlock()
		if a.st != nil {
			a.st.Invalidate()
		}
		return
	}
	if captured {
		a.persistPeekBodyAsync(cs, rowID, rawCopy, seq)
	}
}

func (a *App) drainDuePeekAutosave(cs *collectionViewState) {
	if cs == nil || a.isClosed() {
		return
	}
	cs.peekSaveMu.Lock()
	if !cs.peekSaveDue || !cs.peekPendingBody {
		cs.peekSaveDue = false
		cs.peekSaveMu.Unlock()
		return
	}
	rowID := cs.peekSaveNoteID
	seq := cs.peekSaveSeq
	cs.peekSaveDue = false
	cs.peekPendingBody = false
	cs.peekSaveMu.Unlock()

	if rowID == "" || rowID != cs.peekLoadedID || a.peekEditor == nil {
		return
	}
	var rawCopy json.RawMessage
	a.peekEditorGate.withUI(func() {
		rawCopy = append(json.RawMessage(nil), a.peekEditor.GetDocumentJSON()...)
	})
	cs.peekContentJSON = append(json.RawMessage(nil), rawCopy...)
	go a.persistPeekBodyAsync(cs, rowID, rawCopy, seq)
}

func (a *App) persistPeekBodyAsync(cs *collectionViewState, rowID string, rawCopy json.RawMessage, seq uint64) {
	if cs == nil || a.isClosed() || a.st == nil {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	cs.peekSaveWriteMu.Lock()
	defer cs.peekSaveWriteMu.Unlock()

	if a.isClosed() {
		return
	}
	cs.peekSaveMu.Lock()
	if cs.peekSaveNoteID != rowID || seq <= cs.peekSavedSeq {
		cs.peekSaveMu.Unlock()
		return
	}
	unchanged := bytes.Equal(bytes.TrimSpace(rawCopy), bytes.TrimSpace(cs.peekSaveOrigJSON))
	if unchanged {
		cs.peekSavedSeq = seq
		cs.peekHasAsyncRes = true
		cs.peekAsyncNoteID = rowID
		cs.peekAsyncJSON = append(json.RawMessage(nil), cs.peekSaveOrigJSON...)
		cs.peekAsyncSeq = seq
		cs.peekAsyncErr = ""
		cs.peekSaveMu.Unlock()
		a.st.Invalidate()
		return
	}
	cs.peekSaveMu.Unlock()

	raw := append(json.RawMessage(nil), rawCopy...)
	updated, err := ops.UpdateNote(context.Background(), rowID, noteops.UpdateNoteInput{
		ContentJSON:  &raw,
		SkipMarkdown: true,
	})
	cs.peekSaveMu.Lock()
	if !a.isClosed() && cs.peekSaveNoteID == rowID && seq >= cs.peekSavedSeq {
		if err != nil {
			cs.peekHasAsyncRes = true
			cs.peekAsyncNoteID = rowID
			cs.peekAsyncSeq = seq
			cs.peekAsyncErr = err.Error()
		} else {
			saved := rawCopy
			if updated != nil {
				saved = updated.ContentJSON
			}
			savedCopy := append(json.RawMessage(nil), saved...)
			cs.peekSavedSeq = seq
			cs.peekSaveOrigJSON = savedCopy
			cs.peekHasAsyncRes = true
			cs.peekAsyncNoteID = rowID
			cs.peekAsyncJSON = savedCopy
			cs.peekAsyncSeq = seq
			cs.peekAsyncErr = ""
		}
	}
	cs.peekSaveMu.Unlock()
	a.st.Invalidate()
}

func (a *App) applyPeekAsyncSaveResult(cs *collectionViewState) {
	if cs == nil {
		return
	}
	cs.peekSaveMu.Lock()
	if !cs.peekHasAsyncRes {
		cs.peekSaveMu.Unlock()
		return
	}
	noteID := cs.peekAsyncNoteID
	savedJSON := cs.peekAsyncJSON
	seq := cs.peekAsyncSeq
	errMsg := cs.peekAsyncErr
	latestSeq := cs.peekSaveSeq
	pending := cs.peekPendingBody
	cs.peekHasAsyncRes = false
	cs.peekAsyncNoteID = ""
	cs.peekAsyncJSON = nil
	cs.peekAsyncErr = ""
	cs.peekSaveMu.Unlock()

	if noteID == "" || noteID != cs.peekLoadedID {
		return
	}
	if errMsg != "" {
		cs.peekDirty = true
		a.ToastError("Failed to save record", errMsg)
		return
	}
	cs.peekOrigJSON = append(json.RawMessage(nil), savedJSON...)
	if !pending && seq == latestSeq {
		cs.peekContentJSON = append(json.RawMessage(nil), savedJSON...)
		cs.peekDirty = strings.TrimSpace(cs.peekTitle) != strings.TrimSpace(cs.peekOrigTitle)
	}
}

func (a *App) ensurePeekNoteLoaded(noteID string) {
	cs := a.colState()
	if cs.peekLoadedID == noteID || cs.peekLoadFailedID == noteID {
		return
	}
	a.stopPeekSaveTimer(cs)
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	detail, err := ops.GetNote(context.Background(), noteID)
	if err != nil || detail == nil {
		empty := tiptap.EmptyDocBytes()
		cs.peekLoadFailedID = noteID
		cs.peekLoadedID = ""
		cs.peekTitle = ""
		cs.peekOrigTitle = ""
		cs.peekContentJSON = append(json.RawMessage(nil), empty...)
		cs.peekOrigJSON = append(json.RawMessage(nil), empty...)
		cs.peekDirty = false
		a.resetPeekSaveState(cs, "", empty)
		if a.peekEditor != nil {
			a.peekEditorGate.withUI(func() {
				a.peekEditor.SetDocument(noteID, empty)
			})
		}
		errMsg := "Record could not be loaded"
		if err != nil {
			errMsg = err.Error()
		}
		a.ToastError("Failed to load record", errMsg)
		return
	}
	raw := detail.ContentJSON
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = tiptap.EmptyDocBytes()
	}
	cs.peekLoadFailedID = ""
	cs.peekLoadedID = detail.ID
	if detail.DatabaseID != nil {
		cs.peekDBID = strings.TrimSpace(*detail.DatabaseID)
	}
	cs.peekTitle = detail.Title
	cs.peekOrigTitle = detail.Title
	cs.peekContentJSON = append(json.RawMessage(nil), raw...)
	cs.peekOrigJSON = append(json.RawMessage(nil), raw...)
	cs.peekDirty = false
	a.resetPeekSaveState(cs, detail.ID, raw)
	if peekEd := a.ensurePeekEditor(); peekEd != nil {
		a.peekEditorGate.withUI(func() {
			peekEd.SetDocument(detail.ID, raw)
		})
	}
}

func (a *App) flushPeekNote() bool {
	cs := a.colState()
	a.stopPeekSaveTimer(cs)
	if cs.peekLoadedID == "" {
		return true
	}
	var pulledJSON json.RawMessage
	hasPulled := false
	a.peekEditorGate.withUI(func() {
		if a.peekEditor != nil {
			a.peekEditor.Flush()
			if cs.peekDirty || a.isPeekBodyPending(cs) || cs.peekTitle != cs.peekOrigTitle {
				pulledJSON = append(json.RawMessage(nil), a.peekEditor.GetDocumentJSON()...)
				hasPulled = true
			}
		}
	})

	cs.peekSaveWriteMu.Lock()
	a.applyPeekAsyncSaveResult(cs)
	cs.peekSaveMu.Lock()
	pending := cs.peekPendingBody
	cs.peekPendingBody = false
	cs.peekSaveDue = false
	cs.peekSaveSeq++
	seq := cs.peekSaveSeq
	cs.peekSaveMu.Unlock()

	if !cs.peekDirty && !pending && cs.peekTitle == cs.peekOrigTitle {
		cs.peekSaveWriteMu.Unlock()
		return true
	}
	if hasPulled {
		cs.peekContentJSON = pulledJSON
	}
	if cs.peekTitle == cs.peekOrigTitle && bytes.Equal(bytes.TrimSpace(cs.peekContentJSON), bytes.TrimSpace(cs.peekOrigJSON)) {
		cs.peekDirty = false
		cs.peekSaveMu.Lock()
		cs.peekSavedSeq = seq
		cs.peekSaveMu.Unlock()
		cs.peekSaveWriteMu.Unlock()
		return true
	}
	ops := a.st.NoteOps()
	if ops == nil {
		cs.peekSaveWriteMu.Unlock()
		return false
	}
	title := cs.peekTitle
	raw := cs.peekContentJSON
	updated, err := ops.UpdateNote(context.Background(), cs.peekLoadedID, noteops.UpdateNoteInput{
		Title:        &title,
		ContentJSON:  &raw,
		SkipMarkdown: true,
	})
	if err != nil {
		cs.peekDirty = true
		cs.peekSaveWriteMu.Unlock()
		a.ToastError("Failed to save record", err.Error())
		return false
	}
	var savedCopy json.RawMessage
	if updated != nil {
		cs.peekOrigTitle = updated.Title
		savedCopy = append(json.RawMessage(nil), updated.ContentJSON...)
	} else {
		cs.peekOrigTitle = title
		savedCopy = append(json.RawMessage(nil), raw...)
	}
	cs.peekOrigJSON = savedCopy
	cs.peekDirty = false
	cs.peekSaveMu.Lock()
	cs.peekSavedSeq = seq
	cs.peekSaveOrigJSON = append(json.RawMessage(nil), savedCopy...)
	cs.peekSaveMu.Unlock()
	cs.peekSaveWriteMu.Unlock()
	return true
}

func (a *App) renderCollectionSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	dbIdx *dbCollectionIndex,
	db model.Database,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	lookup cellLookup,
) {
	cs := a.colState()
	a.applyPeekAsyncSaveResult(cs)
	a.ensurePeekNoteLoaded(cs.peekNoteID)
	a.drainDuePeekAutosave(cs)
	rowID := cs.peekNoteID
	isRightLayout := sysProps.EffectiveRecordLayout() == model.RecordLayoutRightDetails

	drawerW := float32(520)
	if isRightLayout && cs.rightDetailsOpen {
		drawerW = 684
	}
	drawerW = a.collectionDrawerWidth(c, prefs, drawerW)

	var rowSummary *noteops.NoteSummary
	var updatedAt, createdAt int64
	if sum, ok := a.st.FindNoteAny(rowID); ok {
		rowSummary = &sum
		updatedAt = sum.UpdatedAt
		createdAt = sum.CreatedAt
	}

	drawer := ui.Column(c).Key("col-side-peek").
		Absolute().
		Top(design.SurfaceHeaderBottom() + 10).
		Right(14).
		Bottom(14).
		ZIndex(20).
		Clip().
		Transition(design.WithMotion(c, design.TransitionDrawerRight()))
	animDrawerW := drawerW
	if !c.Preferences().ReduceMotion && !c.Instant() {
		animDrawerW = max(0, drawer.AnimateTo("peek-w", drawerW, design.AnimLayout))
	}
	drawer.Width(animDrawerW)
	design.ApplyLiquidGlass(c, drawer, design.GlassDrawer, design.SurfaceRadiusDrawer)

	closePeek := func() {
		if !a.flushPeekNote() {
			a.st.Invalidate()
			return
		}
		cs.peekNoteID = ""
		cs.peekDBID = ""
		cs.peekLoadedID = ""
		cs.peekLoadFailedID = ""
		_ = a.st.Refresh(context.Background())
		a.st.Invalidate()
	}
	peekBtnR := design.RadiusPill

	drawer.Children(func() {
		design.InRaised(func() {
			// Top action bar: Collection Name (left) + Details (when Right layout) + Layout + Expand + Delete + Close
			colLabel := strings.TrimSpace(db.Name)
			if colLabel == "" {
				colLabel = "Untitled"
			}
			ui.Row(c).
				FillWidth().
				Height(42).
				Padding(0, 14).
				Gap(4).
				AlignItems(ui.Center).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorSurfaceRim()).
				Shrink(0).
				Children(func() {
					// Resolve active view's sorted rows for subtle Prev / Next record stepping.
					var prevRowID, nextRowID string
					if idx := a.workspaceIdx(snap); idx != nil {
						stepDBIdx := dbIdx
						if stepDBIdx == nil {
							stepDBIdx = idx.ensureDBIndex(snap, db.ID)
						}
						views := stepDBIdx.views
						if len(views) > 0 {
							stepView := views[0]
							for _, v := range views {
								if v.ID == cs.activeViewID {
									stepView = v
									break
								}
							}
							stepRows, _ := a.cachedViewSortedRowsWithVer(snap, idx, stepDBIdx, stepView, idx.viewFilterConfig(stepView), idx.viewSortRules(stepView))
							for i, sr := range stepRows {
								if sr.ID == rowID {
									if i > 0 {
										prevRowID = stepRows[i-1].ID
									}
									if i+1 < len(stepRows) {
										nextRowID = stepRows[i+1].ID
									}
									break
								}
							}
						}
					}

					colBadgeBtn := ui.ButtonBase(c.Key("peek-col-badge")).
						Label("Open collection: "+colLabel).
						Tooltip("Open full Collection").
						Height(24).
						Padding(0, 6).
						Radius(peekBtnR).
						Row().Gap(6).AlignItems(ui.Center).
						Shrink(1).MinWidth(0).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							if !a.flushPeekNote() {
								a.st.Invalidate()
								return
							}
							cs.peekNoteID = ""
							cs.peekDBID = ""
							cs.peekLoadedID = ""
							cs.peekLoadFailedID = ""
							a.OpenCollection(db.ID)
						})
					if colBadgeBtn.Hovered() {
						colBadgeBtn.Background(design.ColorWashHover())
					}
					colBadgeBtn.Children(func() {
						design.Icon(c, "layers", 13.5, design.ColorBrandAccent())
						ui.Text(c, truncateRunes(colLabel, 24)).
							SingleLine().
							Shrink(1).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
					})
					if cs.peekDirty {
						renderUnsavedStatusPill(c, "peek", "Unsaved changes")
					}

					if prevRowID != "" || nextRowID != "" {
						design.GhostButton("peek-prev-rec").
							Size(design.ButtonXs).
							Width(22).Height(22).PaddingX(0).
							Icon("chevron-up").
							Tooltip("Previous record").
							Disabled(prevRowID == "").
							OnClick(func() {
								if prevRowID != "" {
									a.openCollectionSidePeek(prevRowID, false)
								}
							}).
							Render(c).
							Label("Previous record")
						design.GhostButton("peek-next-rec").
							Size(design.ButtonXs).
							Width(22).Height(22).PaddingX(0).
							Icon("chevron-down").
							Tooltip("Next record").
							Disabled(nextRowID == "").
							OnClick(func() {
								if nextRowID != "" {
									a.openCollectionSidePeek(nextRowID, false)
								}
							}).
							Render(c).
							Label("Next record")
					}

					ui.Spacer(c)

					if isRightLayout {
						detBtn := ui.ButtonBase(c.Key("peek-details-btn")).
							Label("Details").
							Tooltip("Toggle right properties panel").
							Height(26).Padding(0, 8).
							Radius(peekBtnR).
							Row().Gap(5).AlignItems(ui.Center).
							FocusRing(false).Cursor(ui.CursorPointer).
							OnClick(func() {
								a.setCollectionDetailsOpen(!cs.rightDetailsOpen)
							})
						if cs.rightDetailsOpen {
							detBtn.Background(design.ColorBrandAccentSoft())
						} else if detBtn.Hovered() {
							detBtn.Background(design.ColorWashHover())
						}
						detFg := design.ColorMutedForeground()
						if cs.rightDetailsOpen {
							detFg = design.ColorBrandAccent()
						}
						detBtn.Children(func() {
							design.Icon(c, "details-panel", 13, detFg)
							ui.Text(c, "Details").Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(detFg).SingleLine()
						})
					}

					var layoutBtn ui.Element
					layoutBtn = design.GhostButton("peek-layout-btn").
						Size(design.ButtonXs).
						Icon("layout-dashboard").
						Label("Layout").
						Tooltip("Customize record layout").
						Selected(cs.layoutMenuOpen).
						OnClick(func() {
							was := cs.layoutMenuOpen
							a.closeCollectionPopovers()
							if !was {
								cs.layoutMenuOpen = true
								cs.layoutMenuDBID = db.ID
								cs.layoutMenuRect = layoutBtn.Bounds()
							}
						}).
						Render(c)

					design.GhostButton("peek-save-tpl").
						Size(design.ButtonXs).
						Icon("template").
						Tooltip("Save as template").
						OnClick(func() {
							a.SaveRecordAsCollectionTemplate(db.ID, rowID)
						}).
						Render(c).
						Label("Save as template")

					if sysProps.Content {
						design.GhostButton("peek-expand-full").
							Size(design.ButtonXs).
							Icon("maximize").
							Tooltip("Open in full page").
							OnClick(func() {
								if !a.flushPeekNote() {
									a.st.Invalidate()
									return
								}
								targetID := rowID
								keepDetailsOpen := cs.rightDetailsOpen
								cs.peekNoteID = ""
								cs.peekDBID = ""
								cs.peekLoadedID = ""
								cs.peekLoadFailedID = ""
								_ = a.st.Refresh(context.Background())
								a.OpenNote(targetID)
								cs.rightDetailsOpen = keepDetailsOpen
							}).
							Render(c).
							Label("Open in full page")
					}

					delBtn := ui.ButtonBase(c.Key("peek-delete-rec")).
						Label("Move to Trash").
						Tooltip("Move to Trash").
						Size(26, 26).
						Radius(peekBtnR).
						Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							targetID := rowID
							if !a.flushPeekNote() {
								a.st.Invalidate()
								return
							}
							a.DeleteNoteToTrash(targetID)
							if _, stillActive := a.st.FindNoteAny(targetID); !stillActive {
								cs.peekNoteID = ""
								cs.peekDBID = ""
								cs.peekLoadedID = ""
								cs.peekLoadFailedID = ""
								cs.peekDirty = false
							}
							a.st.Invalidate()
						})
					if delBtn.Hovered() {
						delBtn.Background(design.ColorDestructiveSoft())
					}
					delBtn.Children(func() {
						design.Icon(c, "trash-2", 13.5, design.ColorDestructive())
					})

					design.GhostButton("peek-close").
						Size(design.ButtonXs).
						Icon("x").
						Tooltip("Close (Esc)").
						OnClick(closePeek).
						Render(c).
						Label("Close")
				})

			// Body: Pure Distraction-Free Document Column + Optional Click-to-Show Right Details Panel
			ui.Row(c).FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).FillHeight().Children(func() {
					peekComments := a.commentsForNote(rowID)
					renderPeekHeader := func(c *ui.Context, padLeft, padRight float32) {
						// Title (+ page comments + Top Inline properties ONLY when layout == top_inline!)
						peekHdrCol := ui.Column(c).Key("peek-hdr-col-"+rowID).FillWidth().Padding(18, padRight, 10, padLeft).Gap(10).Shrink(0)
						peekHdrHovered := peekHdrCol.Hovered()
						peekHdrCol.Children(func() {
							persistPeekTitle := func() {
								clean := strings.TrimSpace(cs.peekTitle)
								bodyDirty := a.isPeekBodyPending(cs) || !bytes.Equal(bytes.TrimSpace(cs.peekContentJSON), bytes.TrimSpace(cs.peekOrigJSON))
								if clean == cs.peekOrigTitle {
									cs.peekTitle = clean
									cs.peekDirty = bodyDirty
									return
								}
								ops := a.st.NoteOps()
								if ops == nil {
									cs.peekDirty = true
									return
								}
								if _, err := ops.UpdateNote(context.Background(), rowID, noteops.UpdateNoteInput{Title: &clean}); err != nil {
									cs.peekDirty = true
									a.ToastError("Failed to rename record", err.Error())
									return
								}
								cs.peekTitle = clean
								cs.peekOrigTitle = clean
								if a.activeNoteID == rowID {
									a.noteTitle = clean
								}
								cs.peekDirty = bodyDirty
								_ = a.st.Refresh(context.Background())
							}
							prevTitle := cs.peekTitle
							titleInp := ui.TextInputBase(c.Key("peek-title-"+rowID), &cs.peekTitle).
								Label("Record title").
								FillWidth().
								Font(theme.UIFamily()).
								FontSize(24).
								FontWeight(700).
								TextColor(design.ColorForeground()).
								Placeholder("Untitled").
								PlaceholderColor(theme.BlockPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										cs.peekTitle = cs.peekOrigTitle
										cs.peekTitleEscCanceled = true
										cs.peekDirty = a.isPeekBodyPending(cs) || !bytes.Equal(bytes.TrimSpace(cs.peekContentJSON), bytes.TrimSpace(cs.peekOrigJSON))
										k.SetText(cs.peekOrigTitle)
										a.st.Invalidate()
										return true
									}
									cs.peekTitleEscCanceled = false
									return false
								})
							if cs.peekFocusTitle {
								titleInp.Focus()
								cs.peekFocusTitle = false
							}
							if titleInp.Submitted() {
								cs.peekTitleEscCanceled = false
								persistPeekTitle()
							} else if titleInp.FocusLeft() {
								canceled := cs.peekTitleEscCanceled
								cs.peekTitleEscCanceled = false
								if !canceled {
									persistPeekTitle()
								}
							} else if cs.peekTitle != prevTitle {
								bodyDirty := a.isPeekBodyPending(cs) || !bytes.Equal(bytes.TrimSpace(cs.peekContentJSON), bytes.TrimSpace(cs.peekOrigJSON))
								cs.peekDirty = bodyDirty || strings.TrimSpace(cs.peekTitle) != cs.peekOrigTitle
							}
							if sysProps.Content && (titleInp.Submitted() || titleInp.Shortcut(0, ui.KeyDown)) && a.peekEditor != nil {
								focusEditorStart(a.peekEditor)
							}

							var peekTags []string
							if rowSummary != nil {
								peekTags = rowSummary.Tags
							}
							a.renderPageCommentsSection(c, snap, rowID, peekTags, peekComments, peekHdrHovered)

							if !isRightLayout {
								a.renderRecordPropertiesList(c, dbIdx, db, rowID, updatedAt, createdAt, props, lookup, true, false)
								ui.Box(c).FillWidth().Height(0.5).Margin(4, 0, 0, 0).Background(design.ColorSurfaceRim())
							}
						})
					}

					if cs.peekLoadFailedID == rowID {
						ui.Column(c).Key("peek-load-error-"+rowID).Fill().Padding(48, 24).Center().Gap(10).Children(func() {
							design.Icon(c, "file-text", 28, design.ColorMutedForeground())
							ui.Text(c, "Couldn't load this record").
								Font(theme.UIFamily()).
								FontSize(14).
								FontWeight(600).
								TextColor(design.ColorForeground())
							design.MutedLabel(c, "It may have been deleted or moved.")
							design.OutlineButton("peek-retry-load").
								Size(design.ButtonXs).
								Label("Retry").
								OnClick(func() {
									cs.peekLoadFailedID = ""
									a.ensurePeekNoteLoaded(rowID)
									a.st.Invalidate()
								}).
								Render(c)
						})
					} else if sysProps.Content {
						ui.Box(c).Key("peek-editor-host-" + rowID).FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
							if a.peekEditor == nil {
								a.peekEditor = editor.New(a.buildEditorDeps())
							}
							a.wireNoteEditorDirectActions(a.peekEditor)
							if setter, ok := a.peekEditor.(backspaceToTitleSetter); ok {
								if prefs.BackspaceToTitle {
									setter.SetOnBackspaceToTitle(func() {
										cs.peekFocusTitle = true
										a.st.Invalidate()
									})
								} else {
									setter.SetOnBackspaceToTitle(nil)
								}
							}
							a.peekEditor.Render(c, contracts.BlockEditorProps{
								NoteID:                rowID,
								InitialJSON:           cs.peekContentJSON,
								Compact:               false,
								SidePeek:              true,
								ReadOnly:              false,
								ShowTOC:               false,
								PageWidth:             "full",
								Placeholder:           "Press '/' for commands, or start writing…",
								CommentThreads:        peekComments,
								ActiveCommentThreadID: a.activeCommentThreadID,
								Renderer:              a.renderer,
								Header: func(c *ui.Context) {
									// SidePeek outer has padLeft=2, padRight=28 -> 2+48=50 left, 28+0=28 right.
									renderPeekHeader(c, 48, 0)
								},
								OnUpAtDocStart: func() {
									cs.peekFocusTitle = true
									a.st.Invalidate()
								},
								OnEscape: closePeek,
								OnToastUndo: func(msg, undoLabel string, undo func()) {
									a.showToastUndoWithLabel(msg, undoLabel, undo)
								},
								OnChange: nil,
								OnDirty: func() {
									a.markPeekBodyDirty(rowID)
								},
							})
						})
					} else {
						sc := ui.Scroll(c).Key("peek-props-scroll-" + rowID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
						design.ApplyScrollbar(sc, 0)
						sc.Children(func() {
							renderPeekHeader(c, 50, 28)
							ui.Column(c).FillWidth().Padding(24, 20).Center().Gap(8).Children(func() {
								design.MutedLabel(c, "Document body is turned off for this collection.")
								design.OutlineButton("peek-enable-content").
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

				design.HorizontalDisclosure(c, "peek-det-disclosure-"+rowID, isRightLayout && cs.rightDetailsOpen, 232, func() {
					a.renderRecordRightDetailsPanelWithDB(c, dbIdx, db, sysProps, rowID, updatedAt, createdAt, props, lookup, true)
				})
			})
		})
	})
	if drawer.PressedOutside() && !cs.peekTriggerPressed && !a.hasOpenCollectionPopover() && !a.peekEditorHasActiveOrInteractedOverlay() && !a.isNoteTagEditorOpen() && !a.shouldSuppressCollectionDrawerDismiss() {
		if !a.flushPeekNote() {
			a.st.Invalidate()
			return
		}
		cs.peekNoteID = ""
		cs.peekDBID = ""
		cs.peekLoadedID = ""
		cs.peekLoadFailedID = ""
		a.st.Invalidate()
	}
}

// renderFullPageRecordProperties mounts clean borderless Mote property rows inside RouteNote
// ONLY when the Collection's record layout is set to "top_inline" (zero gray wrapper box!).
func (a *App) renderFullPageRecordProperties(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	note *noteops.NoteDetail,
	colMaxW float32,
	fullWidth bool,
) {
	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, db.ID)
	props := dbIdx.props
	lookup := newDBCellLookup(dbIdx)

	ui.Column(c).Key("fullpage-rec-props-"+note.ID).
		FillWidth().
		AlignItems(ui.Center).
		Padding(2, 0, 12, 0).
		Shrink(0).
		Children(func() {
			col := ui.Column(c).FillWidth().Padding(0, editor.EditorTopHandleGutterWidth).Gap(8)
			if !fullWidth {
				col.MaxWidth(colMaxW + 2*editor.EditorTopHandleGutterWidth)
			}
			col.Children(func() {
				a.renderRecordPropertiesList(c, dbIdx, db, note.ID, note.UpdatedAt, note.CreatedAt, props, lookup, false, false)
				ui.Box(c).FillWidth().Height(0.5).Margin(2, 0, 0, 0).Background(design.ColorSurfaceRim())
			})
		})
}

// renderCollectionRecordOverlays mounts all interactive record popovers (Select cell, Property editor,
// 3-state Property visibility, and Page Layout switcher) when viewing a Collection record on RouteNote.
func (a *App) renderCollectionRecordOverlays(c *ui.Context, snap state.WorkspaceSnapshot, db model.Database) {
	cs := a.colState()
	if cs.peekNoteID != "" || cs.editingTemplateID != "" {
		return
	}
	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, db.ID)
	props := dbIdx.props
	lookup := newDBCellLookup(dbIdx)
	a.renderSelectCellPopover(c, db, props, lookup, "")
	a.renderMultiSelectCellPopover(c, db, props, lookup, "")
	a.renderDatePickerPopover(c, db, model.View{}, props, "")
	a.renderPropertyEditorPopover(c, db, "")
	a.renderRecordPropVisibilityPopover(c, db, props)
	a.renderRecordLayoutPopover(c, db)
}

func (a *App) renderRecordRightDetailsPanel(
	c *ui.Context,
	db model.Database,
	sysProps model.CollectionSystemProps,
	rowID string,
	updatedAt int64,
	createdAt int64,
	props []model.PropertyDefinition,
	rowVals map[string]model.NotePropertyValue,
	inPeek bool,
) {
	dbIdx := a.activeDBIndex(db.ID)
	a.renderRecordRightDetailsPanelWithDB(c, dbIdx, db, sysProps, rowID, updatedAt, createdAt, props, newSingleRowCellLookup(dbIdx, rowID, rowVals), inPeek)
}

func (a *App) renderRecordRightDetailsPanelWithDB(
	c *ui.Context,
	dbIdx *dbCollectionIndex,
	db model.Database,
	sysProps model.CollectionSystemProps,
	rowID string,
	updatedAt int64,
	createdAt int64,
	props []model.PropertyDefinition,
	lookup cellLookup,
	inPeek bool,
) {
	panelW := float32(260)
	prefix := "full-det"
	if inPeek {
		panelW = 232
		prefix = "peek-det"
	}

	panel := ui.Column(c).Key(prefix+"-panel-"+rowID).
		Width(panelW).
		Shrink(0).
		FillHeight().
		Background(design.ColorSurfaceSubtle()).
		BorderWidth(0, 0, 0, 0.5).
		BorderColor(design.ColorSurfaceRim())

	panel.Children(func() {
		sc := ui.Scroll(c).Key(prefix + "-scroll-" + rowID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
		design.ApplyScrollbar(sc, 0)
		sc.Children(func() {
			ui.Column(c).FillWidth().Padding(14, 14, 20, 14).Gap(12).Children(func() {
				// Panel Header: "Details" (toggled via the active Details pill button in the bar above)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "Details").
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				})

				a.renderRecordPropertiesList(c, dbIdx, db, rowID, updatedAt, createdAt, props, lookup, inPeek, true)

				if (sysProps.Edited && updatedAt > 0) || (sysProps.Created && createdAt > 0) {
					ui.Box(c).FillWidth().Height(0.5).Background(design.ColorSurfaceRim())
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						if sysProps.Edited && updatedAt > 0 {
							ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Last edited").Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
								ui.Text(c, formatRelativeTime(updatedAt)).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
							})
						}
						if sysProps.Created && createdAt > 0 {
							ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Created").Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
								ui.Text(c, formatRelativeTime(createdAt)).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
							})
						}
					})
				}
			})
		})
	})
}

func (a *App) renderRecordPropertiesList(
	c *ui.Context,
	dbIdx *dbCollectionIndex,
	db model.Database,
	rowID string,
	updatedAt int64,
	createdAt int64,
	props []model.PropertyDefinition,
	lookup cellLookup,
	inPeek bool,
	compactStack bool,
) {
	cs := a.colState()
	prefix := "full"
	if inPeek {
		prefix = "peek"
	}

	var primaryProps, hiddenProps []model.PropertyDefinition
	for _, p := range props {
		if isPropertyVisibleOnRecordLookup(p, rowID, dbIdx, lookup) {
			primaryProps = append(primaryProps, p)
		} else {
			hiddenProps = append(hiddenProps, p)
		}
	}

	renderPropItem := func(prop model.PropertyDefinition, mutedHidden bool) {
		dv, _ := lookup.get(rowID, prop.ID, prop.Type)
		textVal, boolVal := dv.Text, dv.Bool
		var meta parsedPropMeta
		if dbIdx != nil {
			meta = dbIdx.propMeta[prop.ID]
		}
		vis := meta.RecordVis
		if vis == "" {
			vis = parsePropertyRecordVisibility(prop.ConfigJSON)
		}

		renderLabelBtn := func(fillW bool) {
			lblBtn := ui.ButtonBase(c.Key(prefix+"-prop-lbl-"+prop.ID)).
				Label("Property: "+prop.Name).
				Tooltip("Click to configure visibility or edit property").
				Height(26).Padding(0, 6).Radius(6).
				Row().Gap(6).AlignItems(ui.Center).
				FocusRing(false).Cursor(ui.CursorPointer)
			if fillW {
				lblBtn.FillWidth().Justify(ui.SpaceBetween)
			} else {
				lblBtn.Width(132).Shrink(0).Justify(ui.Start)
			}
			lblBtn.OnClick(func() {
				was := cs.recPropMenuOpen && cs.recPropMenuPropID == prop.ID
				a.closeCollectionPopovers()
				if !was {
					cs.recPropMenuOpen = true
					cs.recPropMenuDBID = db.ID
					cs.recPropMenuPropID = prop.ID
					cs.recPropMenuRect = lblBtn.Bounds()
					a.st.Invalidate()
				}
			})
			if lblBtn.Hovered() || (cs.recPropMenuOpen && cs.recPropMenuPropID == prop.ID) {
				lblBtn.Background(design.ColorWashHover())
			}
			lblBtn.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
					design.Icon(c, propTypeIcon(prop.Type), 12, design.ColorMutedForeground())
					ui.Text(c, prop.Name).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
				})
				if mutedHidden {
					badgeTxt := "Empty"
					if vis == model.PropVisibilityAlwaysHide {
						badgeTxt = "Hidden"
					}
					ui.Text(c, badgeTxt).Font(theme.UIFamily()).FontSize(10).TextColor(design.ColorPlaceholder()).SingleLine().Shrink(0)
				}
			})
		}

		renderValueControl := func(rowHovered bool) {
			switch prop.Type {
			case "checkbox":
				next := !boolVal
				design.Checkbox(c, boolVal,
					design.WithCheckboxID(prefix+"-cb-"+rowID+"-"+prop.ID),
					design.WithSurfaceStyle(),
					design.WithCheckboxOnClick(func() { a.saveCollectionCellValue(rowID, prop, "", next) }),
				)
			case "select", "status":
				optLabel, optColor := dv.DisplayText, dv.DisplayColor
				if !meta.HasOptions && textVal != "" {
					optLabel, optColor = resolveSelectOptionDisplay(lookup.optionsFor(prop), textVal)
				}
				selBtn := ui.ButtonBase(c.Key(prefix+"-sel-"+rowID+"-"+prop.ID)).
					Label("Select "+prop.Name).
					Height(26).Padding(0, 6).Radius(6).
					Row().AlignItems(ui.Center).
					FocusRing(false).Cursor(ui.CursorPointer)
				selBtn.OnClick(func() {
					a.openSelectCellPopover(db.ID, rowID, prop.ID, selBtn.Bounds())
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
					fallbackOpts = lookup.optionsFor(prop)
				}
				msBtn := ui.ButtonBase(c.Key(prefix+"-ms-"+rowID+"-"+prop.ID)).
					Label("Select "+prop.Name).
					Grow(1).MinHeight(26).Padding(3, 6).Radius(6).
					Row().Wrap().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
					FocusRing(false).Cursor(ui.CursorPointer)
				msBtn.OnClick(func() {
					a.openMultiSelectCellPopover(db.ID, rowID, prop.ID, msBtn.Bounds())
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
						return
					}
					for _, id := range ids {
						if lbl, col := resolveSelectOptionDisplay(fallbackOpts, id); lbl != "" {
							renderSemanticPill(c, lbl, col)
						}
					}
				})
			case "date":
				dateBtn := ui.ButtonBase(c.Key(prefix+"-date-"+rowID+"-"+prop.ID)).
					Label("Edit "+prop.Name).
					Grow(1).Shrink(1).MinWidth(0).Height(26).Padding(0, 6).Radius(6).
					Row().Justify(ui.Start).AlignItems(ui.Center).Gap(5).
					FocusRing(false).Cursor(ui.CursorPointer)
				dateBtn.OnClick(func() {
					a.openDatePickerPopover("cell", db.ID, rowID, prop.ID, "", textVal, dateBtn.Bounds())
				})
				if dateBtn.Hovered() {
					dateBtn.Background(design.ColorWashHover())
				}
				dateBtn.Children(func() {
					if textVal == "" {
						ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
					} else {
						design.Icon(c, "calendar", 11.5, design.ColorMutedForeground())
						ui.Text(c, formatDisplayDate(textVal)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
					}
				})
			case "created_time":
				ui.Row(c).Height(26).Padding(0, 6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, formatPropertyTimestamp(createdAt)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
				})
			case "updated_time":
				ui.Row(c).Height(26).Padding(0, 6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, formatPropertyTimestamp(updatedAt)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
				})
			default:
				editKey := prefix + ":" + rowID
				if cs.editingRowID == editKey && cs.editingPropID == prop.ID {
					numInvalid := false
					if prop.Type == "number" {
						_, nErr := validateAndEncodeCellValueJSON(prop.Type, cs.editingText, false)
						numInvalid = nErr != nil
					}
					ui.Column(c).Key(prefix + "-inp-col-" + rowID + "-" + prop.ID).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
						wrapRow := ui.Row(c).Key(prefix+"-inp-wrap-"+rowID+"-"+prop.ID).
							FillWidth().Height(26).Padding(0, 6).Radius(6).
							AlignItems(ui.Center).
							Cursor(ui.CursorText).
							Transition(design.WithMotion(c, design.TransitionColors()))
						design.ApplyFieldSurface(wrapRow, wrapRow.Hovered(), true, numInvalid)
						var wrapInp ui.Element
						wrapRow.Children(func() {
							inp := ui.TextInputBase(c.Key(prefix+"-inp-"+rowID+"-"+prop.ID), &cs.editingText).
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
								a.saveCollectionCellValue(rowID, prop, v, false)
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
					vBtn := ui.ButtonBase(c.Key(prefix+"-val-"+rowID+"-"+prop.ID)).
						Label("Edit "+prop.Name).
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
					vHovered := vBtn.Hovered()
					if vHovered {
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
					a.renderCellTrailingActionBtn(c, prefix+"-act-"+rowID+"-"+prop.ID, prop, textVal, rowHovered || vHovered)
				}
			}
		}

		if compactStack {
			itemBox := ui.Column(c).Key(prefix+"-prop-row-"+prop.ID).FillWidth().Gap(2).Padding(2, 0)
			itemHovered := itemBox.Hovered()
			itemBox.Children(func() {
				renderLabelBtn(true)
				valRow := ui.Row(c).FillWidth().MinHeight(26).AlignItems(ui.Center).Gap(4)
				valHovered := valRow.Hovered()
				valRow.Children(func() { renderValueControl(itemHovered || valHovered) })
			})
		} else {
			itemRow := ui.Row(c).Key(prefix + "-prop-row-" + prop.ID).FillWidth().MinHeight(30).AlignItems(ui.Center).Gap(8)
			itemHovered := itemRow.Hovered()
			itemRow.Children(func() {
				renderLabelBtn(false)
				valRow := ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(4)
				valHovered := valRow.Hovered()
				valRow.Children(func() { renderValueControl(itemHovered || valHovered) })
			})
		}
	}

	ui.Column(c).FillWidth().Gap(0).Children(func() {
		ui.Column(c).FillWidth().Gap(3).Children(func() {
			for _, p := range primaryProps {
				renderPropItem(p, false)
			}
		})
		design.Disclosure(c, prefix+"-hidden-props-group", cs.showHiddenRecordProps && len(hiddenProps) > 0, func() {
			ui.Column(c).FillWidth().Padding(3, 0, 0, 0).Gap(3).Children(func() {
				for _, p := range hiddenProps {
					renderPropItem(p, true)
				}
			})
		})

		// Calm structured bottom actions: "N hidden properties" expander + "+ Add a property"
		ui.Row(c).FillWidth().Wrap().Gap(4).Padding(5, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			if len(hiddenProps) > 0 {
				noun := "properties"
				if len(hiddenProps) == 1 {
					noun = "property"
				}
				lbl := fmt.Sprintf("%d hidden %s", len(hiddenProps), noun)
				chevronIcon := "chevron-down"
				if cs.showHiddenRecordProps {
					lbl = fmt.Sprintf("Hide %d %s", len(hiddenProps), noun)
					chevronIcon = "chevron-up"
				}
				design.GhostButton(prefix + "-toggle-hidden-props").
					Size(design.ButtonXs).
					Icon(chevronIcon).
					Label(lbl).
					OnClick(func() {
						cs.showHiddenRecordProps = !cs.showHiddenRecordProps
						a.st.Invalidate()
					}).
					Render(c)
			}

			var addBtn ui.Element
			addBtn = design.GhostButton(prefix + "-add-prop").
				Size(design.ButtonXs).
				Icon("plus").
				Label("Add a property").
				OnClick(func() { a.openNewPropertyPopover(db.ID, addBtn.Bounds()) }).
				Render(c)
		})
	})
}

func (a *App) renderRecordPropVisibilityPopover(c *ui.Context, db model.Database, props []model.PropertyDefinition) {
	cs := a.colState()
	if !cs.recPropMenuOpen || cs.recPropMenuDBID != db.ID || cs.recPropMenuPropID == "" {
		return
	}
	var target *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.recPropMenuPropID {
			target = &props[i]
			break
		}
	}
	if target == nil {
		cs.recPropMenuOpen = false
		return
	}
	prop := *target
	curVis := parsePropertyRecordVisibility(prop.ConfigJSON)
	anchor := cs.recPropMenuRect
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 224, 210, 320)

	ui.Overlay(c, func() {
		design.NewPopover("col-rec-prop-menu").
			Menu().
			Width(224).
			Fit(fitH).
			OnClickOutside(func() {
				cs.recPropMenuOpen = false
				cs.recPropMenuPropID = ""
			}).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Property visibility")
				ui.Box(c).Padding(0, 12, 4, 12).Children(func() {
					ui.Text(c, "Applies to all records in this collection").
						Font(theme.UIFamily()).
						FontSize(10.5).
						TextColor(design.ColorMutedForeground())
				})
				for _, item := range []struct {
					key   string
					label string
				}{
					{model.PropVisibilityAlwaysShow, "Always show"},
					{model.PropVisibilityHideWhenEmpty, "Hide when empty"},
					{model.PropVisibilityAlwaysHide, "Always hide"},
				} {
					it := item
					design.NewMenuItem("rpv-" + it.key).
						Label(it.label).
						Checked(curVis == it.key).
						OnClick(func() {
							cs.recPropMenuOpen = false
							cs.recPropMenuPropID = ""
							a.setPropertyRecordVisibility(prop, it.key)
						}).
						Render(c)
				}
				design.MenuSeparator(c)
				design.NewMenuItem("rpv-edit").
					Icon("pencil").
					Label("Edit property…").
					OnClick(func() {
						cs.recPropMenuOpen = false
						cs.recPropMenuPropID = ""
						a.openEditPropertyPopover(db.ID, prop, anchor)
					}).
					Render(c)
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderRecordLayoutPopover(c *ui.Context, db model.Database) {
	cs := a.colState()
	if !cs.layoutMenuOpen || cs.layoutMenuDBID != db.ID {
		return
	}
	curLayout := db.ParseSystemProps().EffectiveRecordLayout()
	left, top, fitH, _ := placePopover(c, cs.layoutMenuRect, design.AlignEnd, 264, 174, 260)

	renderLayoutOption := func(key, label string, selected bool, isRight bool, onClick func()) {
		card := ui.ButtonBase(c.Key(key)).
			Label(label).
			Grow(1).Shrink(1).Basis(0).MinWidth(0).
			Padding(7).
			Gap(6).
			Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 8)).
			Column().AlignItems(ui.Stretch).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(onClick)
		if selected {
			card.Background(design.ColorBrandAccentSoft()).Border(1, design.ColorBrandAccent())
		} else if card.Hovered() {
			card.Background(design.ColorWashHover()).Border(1, design.ColorBorder())
		} else {
			card.Background(design.ColorSurfaceSubtle()).Border(1, design.ColorBorder())
		}

		barMuted := design.Alpha(design.ColorMutedForeground(), 0.28)
		barStrong := design.Alpha(design.ColorForeground(), 0.45)
		accentPill := design.Alpha(design.ColorBrandAccent(), 0.72)

		card.Children(func() {
			// Miniature visual layout diagram (wireframe)
			frame := ui.Box(c).
				FillWidth().
				Height(54).
				Radius(5).
				Background(design.ColorCard()).
				Border(0.75, design.ColorBorder()).
				Clip()
			if isRight {
				frame.Row().AlignItems(ui.Stretch).Children(func() {
					// Left document prose pane
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Padding(6, 5).Gap(4).Children(func() {
						ui.Box(c).Width(32).Height(4.5).Radius(2).Background(barStrong)
						ui.Box(c).FillWidth().Height(2.5).Radius(1.25).Background(barMuted)
						ui.Box(c).Width(42).Height(2.5).Radius(1.25).Background(barMuted)
						ui.Box(c).Width(34).Height(2.5).Radius(1.25).Background(barMuted)
					})
					// Vertical divider
					ui.Box(c).Width(0.75).FillHeight().Background(design.ColorBorder())
					// Highlighted right properties panel
					ui.Column(c).Width(36).Shrink(0).FillHeight().Padding(6, 4).Gap(3.5).Background(design.ColorBrandAccentSoft()).Children(func() {
						ui.Box(c).FillWidth().Height(4).Radius(2).Background(accentPill)
						ui.Box(c).Width(22).Height(3).Radius(1.5).Background(accentPill)
						ui.Box(c).FillWidth().Height(3).Radius(1.5).Background(accentPill)
					})
				})
			} else {
				frame.Column().Padding(5, 6).Gap(3.5).Children(func() {
					// Tiny page title bar
					ui.Box(c).Width(38).Height(4.5).Radius(2).Background(barStrong)
					// Highlighted top inline properties band above content
					ui.Column(c).FillWidth().Padding(3, 4).Gap(2.5).Radius(3).Background(design.ColorBrandAccentSoft()).Children(func() {
						ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Width(16).Height(2.5).Radius(1.25).Background(barMuted)
							ui.Box(c).Width(24).Height(3.5).Radius(1.75).Background(accentPill)
						})
						ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Width(16).Height(2.5).Radius(1.25).Background(barMuted)
							ui.Box(c).Width(18).Height(3.5).Radius(1.75).Background(accentPill)
						})
					})
					// Document prose lines below
					ui.Box(c).FillWidth().Height(2.5).Radius(1.25).Background(barMuted)
					ui.Box(c).Width(56).Height(2.5).Radius(1.25).Background(barMuted)
				})
			}

			// Concise label + active check indicator
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(4).Children(func() {
				fg := design.ColorForeground()
				if selected {
					fg = design.ColorBrandAccent()
				}
				ui.Text(c, label).
					Font(theme.UIFamily()).
					FontSize(11.5).
					FontWeight(500).
					TextColor(fg).
					SingleLine()
				if selected {
					design.Icon(c, "check", 12, design.ColorBrandAccent())
				}
			})
		})
	}

	ui.Overlay(c, func() {
		design.NewPopover("col-rec-layout-menu").
			Padded().
			Width(264).
			Fit(fitH).
			OnClickOutside(func() { cs.layoutMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						ui.Text(c, "Record layout").
							Font(theme.UIFamily()).
							FontSize(11).
							FontWeight(600).
							TextColor(design.ColorMutedForeground())
						ui.Text(c, "Applies to all records in this collection").
							Font(theme.UIFamily()).
							FontSize(10.5).
							TextColor(design.ColorMutedForeground())
					})
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Stretch).Children(func() {
						renderLayoutOption("rl-right", "Right panel", curLayout == model.RecordLayoutRightDetails, true, func() {
							cs.layoutMenuOpen = false
							a.setCollectionRecordLayout(db, model.RecordLayoutRightDetails)
						})
						renderLayoutOption("rl-top", "Top inline", curLayout == model.RecordLayoutTopInline, false, func() {
							cs.layoutMenuOpen = false
							a.setCollectionRecordLayout(db, model.RecordLayoutTopInline)
						})
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) setPropertyRecordVisibility(prop model.PropertyDefinition, visibility string) {
	ops := a.st.NoteOps()
	if ops == nil || prop.ID == "" {
		return
	}
	opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
	cfg := encodePropertyConfig(opts, visibility, isOptionBasedPropType(prop.Type))
	if _, err := ops.UpdateProperty(context.Background(), prop.ID, noteops.UpdatePropertyInput{
		ConfigJSON: &cfg,
	}); err != nil {
		a.ToastError("Failed to update property visibility", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) setCollectionRecordLayout(db model.Database, layout string) {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return
	}
	sp := db.ParseSystemProps()
	openRightDetails := false
	if layout == model.RecordLayoutTopInline {
		sp.RecordLayout = model.RecordLayoutTopInline
	} else {
		sp.RecordLayout = model.RecordLayoutRightDetails
		openRightDetails = true
	}
	encoded := model.EncodeCollectionSystemProps(sp)
	if _, err := ops.UpdateDatabaseByID(context.Background(), db.ID, noteops.UpdateDatabaseInput{
		SystemPropsJSON: &encoded,
	}); err != nil {
		a.ToastError("Failed to update record layout", err.Error())
		return
	}
	if openRightDetails {
		a.setCollectionDetailsOpen(true)
	}
	_ = a.st.Refresh(context.Background())
}
