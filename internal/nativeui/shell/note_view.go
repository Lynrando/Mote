package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/editor"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

type backspaceToTitleSetter interface {
	SetOnBackspaceAtStart(fn func())
}

func (a *App) ensureNoteLoaded(noteID string, forceReload bool) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	curID, curNote := a.currentActiveNote()
	if !forceReload && curID == id && curNote != nil {
		return
	}
	if curID != "" && curID != id {
		a.flushActiveNote()
	}

	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	detail, err := ops.GetNote(context.Background(), id)
	if err != nil || detail == nil {
		return
	}
	a.loadNoteDetailIntoEditor(detail)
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
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
		a.noteSaveTimer = nil
	}
	a.activeNoteID = detail.ID
	a.activeNote = detail
	a.noteTitle = detail.Title
	a.noteLastSavedTitle = detail.Title
	a.noteLastSavedJSON = append(json.RawMessage(nil), rawJSON...)
	a.notePendingTitle = detail.Title
	a.notePendingJSON = append(json.RawMessage(nil), rawJSON...)
	a.noteSavingTitle = ""
	a.noteSavingJSON = nil
	a.noteDirty = false
	a.noteSaving = false
	a.noteSavingCount = 0
	a.extReloadNote = nil
	a.noteBacklinks = append([]noteops.BacklinkItem{}, detail.Backlinks...)
	a.noteBacklinksID = detail.ID
	a.mu.Unlock()

	if a.noteEditor != nil {
		a.noteEditor.SetDocument(detail.ID, rawJSON)
	}
}

func (a *App) scheduleNoteSave(noteID, title string, contentJSON json.RawMessage) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	jsonCopy := append(json.RawMessage(nil), contentJSON...)

	a.mu.Lock()
	if a.closed || a.activeNoteID != noteID {
		a.mu.Unlock()
		return
	}
	a.notePendingTitle = title
	a.notePendingJSON = jsonCopy
	a.noteDirty = true
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
	}
	a.noteSaveTimer = time.AfterFunc(noteAutosaveDebounce, func() {
		a.persistPendingNote(noteID)
	})
	a.mu.Unlock()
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
	title := a.notePendingTitle
	rawJSON := append(json.RawMessage(nil), a.notePendingJSON...)
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}
	a.noteDirty = false
	a.noteSavingCount++
	a.noteSaving = true
	a.noteSavingTitle = title
	a.noteSavingJSON = append(json.RawMessage(nil), rawJSON...)
	a.noteSaveTimer = nil
	a.mu.Unlock()
	a.st.Invalidate()

	titleVal := title
	jsonVal := json.RawMessage(rawJSON)
	updated, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
		Title:       &titleVal,
		ContentJSON: &jsonVal,
	})

	a.mu.Lock()
	if err == nil && updated != nil && a.activeNoteID == noteID {
		savedJSON := updated.ContentJSON
		if len(bytes.TrimSpace(savedJSON)) == 0 {
			savedJSON = tiptap.EmptyDocBytes()
		}
		a.activeNote = updated
		a.noteLastSavedTitle = updated.Title
		a.noteLastSavedJSON = append(json.RawMessage(nil), savedJSON...)
		a.noteBacklinks = append([]noteops.BacklinkItem{}, updated.Backlinks...)
		a.noteBacklinksID = updated.ID
		if !a.noteDirty {
			a.notePendingTitle = updated.Title
			a.notePendingJSON = append(json.RawMessage(nil), savedJSON...)
		}
		if a.extReloadNote != nil && a.extReloadNote.ID == noteID {
			a.extReloadNote = nil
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
		a.pushToast(feedback.ToastProps{Title: "自动保存失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.st.RefreshAsync()
	a.st.Invalidate()
}

// flushActiveNote synchronously flushes the block editor buffer and persists any pending changes
// before switching notes, exporting, or closing the app — guaranteeing zero data loss.
func (a *App) flushActiveNote() {
	if a.noteEditor != nil {
		a.noteEditor.Flush()
	}

	a.mu.Lock()
	noteID := a.activeNoteID
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
		a.noteSaveTimer = nil
	}
	dirty := a.noteDirty
	title := a.notePendingTitle
	rawJSON := append(json.RawMessage(nil), a.notePendingJSON...)
	if a.activeNote != nil && a.noteTitle != a.noteLastSavedTitle {
		dirty = true
		title = a.noteTitle
		if len(rawJSON) == 0 && a.noteEditor != nil {
			rawJSON = a.noteEditor.GetDocumentJSON()
		}
	}
	if !dirty || noteID == "" {
		a.mu.Unlock()
		return
	}
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}
	a.noteDirty = false
	a.noteSavingCount++
	a.noteSaving = true
	a.noteSavingTitle = title
	a.noteSavingJSON = append(json.RawMessage(nil), rawJSON...)
	a.mu.Unlock()

	ops := a.st.NoteOps()
	if ops == nil {
		a.mu.Lock()
		a.noteSavingCount--
		if a.noteSavingCount <= 0 {
			a.noteSavingCount = 0
			a.noteSaving = false
			a.noteSavingTitle = ""
			a.noteSavingJSON = nil
		}
		a.mu.Unlock()
		return
	}
	titleVal := title
	jsonVal := json.RawMessage(rawJSON)
	updated, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
		Title:       &titleVal,
		ContentJSON: &jsonVal,
	})
	a.mu.Lock()
	if err == nil && updated != nil && a.activeNoteID == noteID {
		savedJSON := updated.ContentJSON
		if len(bytes.TrimSpace(savedJSON)) == 0 {
			savedJSON = tiptap.EmptyDocBytes()
		}
		a.activeNote = updated
		a.noteLastSavedTitle = updated.Title
		a.noteLastSavedJSON = append(json.RawMessage(nil), savedJSON...)
		if !a.noteDirty {
			a.notePendingTitle = updated.Title
			a.notePendingJSON = append(json.RawMessage(nil), savedJSON...)
		}
		if a.extReloadNote != nil && a.extReloadNote.ID == noteID {
			a.extReloadNote = nil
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
}

func (a *App) currentActiveNote() (string, *noteops.NoteDetail) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeNote == nil {
		return a.activeNoteID, nil
	}
	cp := *a.activeNote
	cp.Tags = append([]string{}, a.activeNote.Tags...)
	cp.ContentJSON = append(json.RawMessage(nil), a.activeNote.ContentJSON...)
	return a.activeNoteID, &cp
}

func (a *App) renderNoteView(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	noteID string,
) {
	curID, note := a.currentActiveNote()
	if curID != noteID || note == nil {
		a.ensureNoteLoaded(noteID, false)
		_, note = a.currentActiveNote()
	}
	if note == nil {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			display.Empty(c.Key("note-not-found"), display.EmptyProps{
				Icon:        lucide.FileText(),
				Title:       "未找到该笔记",
				Description: "可能已被删除或移入回收站。",
			})
		})
		return
	}

	paperW := float32(theme.NormalizePaperWidth(prefs.PaperWidth))
	metrics := theme.MetricsFor(prefs.Typography)

	// Find standalone whiteboards attaching this note (aggregated into bottom "反向引用" card).
	var attachedBoards []model.WhiteboardSummary
	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt == nil && !wb.IsEmbedded && slices.Contains(wb.AttachedNoteIDs, note.ID) {
			attachedBoards = append(attachedBoards, wb)
		}
	}

	// Wire UIPrefs.BackspaceToTitle cleanly onto the native block editor without touching contracts/app.go.
	if setter, ok := a.noteEditor.(backspaceToTitleSetter); ok {
		if prefs.BackspaceToTitle {
			setter.SetOnBackspaceAtStart(func() {
				a.noteFocusRequest = true
				a.st.Invalidate()
			})
		} else {
			setter.SetOnBackspaceAtStart(nil)
		}
	}

	ui.Column(c).Key("note-canvas-"+note.ID).
		Grow(1).
		Shrink(1).
		MinHeight(0).
		FillWidth().
		Background(pal.BgPaper).
		Children(func() {
			// --- Quiet.md Purified Paper Header: Borderless 34px Title + Breathing Room Straight Into Body ---
			ui.Column(c).Key("note-hdr-outer").
				FillWidth().
				AlignItems(ui.Center).
				Padding(28, editor.EditorHorizontalPadding, 6, editor.EditorHorizontalPadding).
				Children(func() {
					ui.Column(c).Key("note-hdr-paper").
						FillWidth().
						MaxWidth(paperW + 2*editor.EditorTopHandleGutterWidth).
						Padding(0, editor.EditorTopHandleGutterWidth).
						Children(func() {
							prevTitle := a.noteTitle
							titleInp := ui.TextInputBase(c.Key("note-title-input-"+note.ID), &a.noteTitle).
								Label("文档标题").
								FillWidth().
								FontSize(34).
								FontWeight(int(metrics.TitleWeight)).
								TextColor(pal.Text).
								Placeholder("无标题").
								PlaceholderColor(pal.TextFaint).
								FocusRing(false)

							if a.noteFocusRequest {
								titleInp.Focus()
								a.noteFocusRequest = false
							}
							if a.noteTitle != prevTitle {
								var curJSON json.RawMessage
								if a.noteEditor != nil {
									curJSON = a.noteEditor.GetDocumentJSON()
								} else {
									curJSON = note.ContentJSON
								}
								a.scheduleNoteSave(note.ID, a.noteTitle, curJSON)
							}
							// Pressing Enter in the borderless title drops straight into the block editor body!
							if titleInp.Submitted() && a.noteEditor != nil {
								a.noteEditor.Focus()
							}
						})
				})

			// --- Pure Native BlockEditor Body ---
			bodyWrap := ui.Box(c).Key("note-editor-wrap").
				FillWidth().
				Grow(1).
				Shrink(1).
				MinHeight(180)
			bodyWrap.Children(func() {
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

				a.noteEditor.Render(c, contracts.BlockEditorProps{
					NoteID:          note.ID,
					InitialJSON:     note.ContentJSON,
					ExternalJSON:    note.ContentJSON,
					ExternalVersion: a.noteExtVer,
					Compact:         false,
					ReadOnly:        false,
					ShowTOC:         !a.focusMode,
					Placeholder:     "开始书写，输入 / 插入块，输入 [[ 链接笔记…",
					ScrollToHeading: a.noteScrollHeading,
					Typography:      prefs.Typography,
					PaperWidth:      int(paperW),
					Templates:       tplSummaries,
					Renderer:        a.renderer,
					OnChange: func(ch contracts.EditorChange) {
						a.scheduleNoteSave(note.ID, a.noteTitle, ch.ContentJSON)
					},
				})
				if a.noteScrollHeading != "" {
					a.noteScrollHeading = ""
				}
			})

			// --- Bottom Quiet.md Collapsible "反向引用 / 本文引用" Rounded Card (0 height when empty!) ---
			if !a.focusMode {
				a.renderBacklinksSection(c, pal, snap, paperW, note, attachedBoards)
			}
		})
}

func (a *App) addNoteTag(noteID, tag string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	clean := strings.TrimSpace(strings.TrimPrefix(tag, "#"))
	if clean == "" {
		return
	}
	updated, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
		AddTags: []string{clean},
	})
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "添加标签失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.mu.Lock()
	if a.activeNote != nil && a.activeNote.ID == noteID && updated != nil {
		cp := *a.activeNote
		cp.Tags = append([]string{}, updated.Tags...)
		a.activeNote = &cp
	}
	a.mu.Unlock()
	a.st.RefreshAsync()
}

func (a *App) removeNoteTag(noteID, tag string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	updated, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
		RemoveTags: []string{tag},
	})
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "移除标签失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.mu.Lock()
	if a.activeNote != nil && a.activeNote.ID == noteID && updated != nil {
		cp := *a.activeNote
		cp.Tags = append([]string{}, updated.Tags...)
		a.activeNote = &cp
	}
	a.mu.Unlock()
	a.st.RefreshAsync()
}
