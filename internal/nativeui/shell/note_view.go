package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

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

	// Find standalone whiteboards attaching this note (for metadata badge & BacklinksSection).
	var attachedBoards []model.WhiteboardSummary
	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt == nil && !wb.IsEmbedded && slices.Contains(wb.AttachedNoteIDs, note.ID) {
			attachedBoards = append(attachedBoards, wb)
		}
	}

	ui.Column(c).Key("note-canvas-"+note.ID).
		Grow(1).
		Shrink(1).
		MinHeight(0).
		FillWidth().
		Background(pal.BgPaper).
		Children(func() {
			// --- Paper Header: Centered Borderless 34px Title + Restrained Metadata Strip ---
			ui.Column(c).Key("note-hdr-outer").
				FillWidth().
				AlignItems(ui.Center).
				Padding(22, 28, 8, 28).
				Children(func() {
					ui.Column(c).Key("note-hdr-paper").FillWidth().MaxWidth(paperW).Gap(10).Children(func() {
						prevTitle := a.noteTitle
						titleInp := ui.TextInputBase(c.Key("note-title-input-"+note.ID), &a.noteTitle).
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

						// Quiet metadata bar: placement selector + tags + attached boards + updated time
						if !a.focusMode {
							a.renderNoteMetadataRow(c, pal, snap, note, attachedBoards)
						}

						ui.Box(c).FillWidth().Height(0.5).Background(pal.BorderSubtle)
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

			// --- Bottom Quiet Backlinks & Attached Whiteboards Section (0 height when empty!) ---
			if !a.focusMode {
				a.renderBacklinksSection(c, pal, paperW, note.ID, attachedBoards)
			}
		})
}

func (a *App) renderNoteMetadataRow(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	note *noteops.NoteDetail,
	attachedBoards []model.WhiteboardSummary,
) {
	ui.Row(c).Key("note-meta-row").FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		// 1. Placement selector (Root / Folder / Single Database)
		placeLabel := "根目录"
		placeIcon := lucide.Folder()
		if note.DatabaseID != nil {
			placeIcon = lucide.Database()
			placeLabel = "数据表"
			if snap.Database != nil && snap.Database.Name != "" {
				placeLabel = snap.Database.Name
			}
		} else if strings.TrimSpace(note.FolderPath) != "" {
			placeLabel = note.FolderPath
		}

		moveItems := []overlay.MenuItem{
			{Key: "root", Label: "我的文档（根目录）", Icon: lucide.FileText()},
		}
		for _, f := range snap.Folders {
			if f.DeletedAt != nil {
				continue
			}
			moveItems = append(moveItems, overlay.MenuItem{
				Key:   "folder:" + f.ID,
				Label: f.Path,
				Icon:  lucide.Folder(),
			})
		}
		if snap.Database != nil {
			moveItems = append(moveItems,
				overlay.MenuItem{Divider: true},
				overlay.MenuItem{Key: "database", Label: "移入数据表：" + snap.Database.Name, Icon: lucide.Database()},
			)
		}

		chosenPlace := overlay.DropdownMenu(c.Key("note-move-menu"), &a.moveNoteMenuOpen, overlay.DropdownMenuProps{
			Items: moveItems,
		}, func(t ui.Element) {
			t.Height(24).PaddingX(8).Radius(6).Row().Gap(5).AlignItems(ui.Center).
				Background(pal.BgSubtle).Border(0.5, pal.Border).Cursor(ui.CursorPointer)
			t.Children(func() {
				display.Icon(c, placeIcon, display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
				ui.Text(c, truncateRunes(placeLabel, 24)).FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
				display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
			})
		})
		switch {
		case chosenPlace == "root":
			a.moveNoteToFolder(note.ID, nil)
		case chosenPlace == "database":
			a.moveNoteToDatabase(note.ID)
		case strings.HasPrefix(chosenPlace, "folder:"):
			fid := strings.TrimPrefix(chosenPlace, "folder:")
			a.moveNoteToFolder(note.ID, &fid)
		}

		// 2. Tags (removable chips + inline add tag)
		for idx, tg := range note.Tags {
			tagLabel := tg
			display.Tag(c.Key(fmt.Sprintf("note-tag-%d-%s", idx, tagLabel)), "#"+tagLabel, display.TagProps{
				Variant:  display.TagFilled,
				Size:     lobetheme.Small,
				Closable: true,
				OnClose: func() {
					a.removeNoteTag(note.ID, tagLabel)
				},
			})
		}

		if a.addTagOpen {
			inp := ui.TextInputBase(c.Key("note-add-tag-inp"), &a.addTagInput).
				Width(104).
				Height(22).
				PaddingX(6).
				Radius(5).
				Background(pal.BgContainer).
				Border(0.75, pal.Primary).
				FontSize(11.5).
				TextColor(pal.Text).
				Placeholder("输入标签回车").
				PlaceholderColor(pal.TextTertiary).
				FocusRing(false)
			if inp.Shortcut(0, ui.KeyEscape) {
				a.addTagOpen = false
				a.addTagInput = ""
			} else if inp.Submitted() {
				val := strings.TrimSpace(a.addTagInput)
				a.addTagOpen = false
				a.addTagInput = ""
				if val != "" {
					a.addNoteTag(note.ID, val)
				}
			} else if inp.FocusLeft() {
				val := strings.TrimSpace(a.addTagInput)
				a.addTagOpen = false
				a.addTagInput = ""
				if val != "" {
					a.addNoteTag(note.ID, val)
				}
			}
		} else {
			addBtn := ui.ButtonBase(c.Key("note-add-tag-btn")).
				Label("添加标签").
				Height(22).
				PaddingX(7).
				Radius(6).
				Row().
				Gap(3).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)
			if addBtn.Hovered() {
				addBtn.Background(pal.BgHover)
			}
			addBtn.Children(func() {
				display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
				ui.Text(c, "标签").FontSize(11.5).TextColor(pal.TextTertiary).SingleLine()
			})
			if addBtn.Clicked() {
				a.addTagOpen = true
				a.addTagInput = ""
			}
		}

		// 3. Attached whiteboard micro-badge (quick jump to first attached whiteboard)
		if len(attachedBoards) > 0 {
			wb := attachedBoards[0]
			badgeText := fmt.Sprintf("所在白板：%s", truncateRunes(whiteboardDisplayTitle(wb.Title), 14))
			if len(attachedBoards) > 1 {
				badgeText = fmt.Sprintf("所在白板 (%d)", len(attachedBoards))
			}
			wbPill := ui.ButtonBase(c.Key("note-meta-wb")).
				Label(badgeText).
				Height(22).
				PaddingX(7).
				Radius(6).
				Row().
				Gap(4).
				AlignItems(ui.Center).
				Background(pal.PrimarySoft).
				Cursor(ui.CursorPointer)
			wbPill.Children(func() {
				display.Icon(c, lucide.Frame(), display.IconProps{Size: display.IconSmall}).TextColor(pal.Primary)
				ui.Text(c, badgeText).FontSize(11.5).TextColor(pal.Primary).SingleLine()
			})
			if wbPill.Clicked() {
				a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: wb.ID})
			}
		}

		ui.Spacer(c)

		if note.UpdatedAt > 0 {
			ui.Text(c, "更新于 "+formatRelativeTime(note.UpdatedAt)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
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
