package shell

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/editor"
	"github.com/Lynrando/Mote/internal/ui/state"
)

// CommentsDrawerW matches Mote's 320pt right-side slide-over drawer width (same as HistoryDrawerW).
const CommentsDrawerW float32 = 320

// CommentsDrawerOpen reports whether the right-side Comments Drawer is currently open.
func (a *App) CommentsDrawerOpen() bool { return a.commentsDrawerOpen }

// CommentsDrawerTab returns the active tab ("open" or "resolved") of the Comments Drawer.
func (a *App) CommentsDrawerTab() string {
	if a.commentsDrawerTab == "resolved" {
		return "resolved"
	}
	return "open"
}

// SetCommentsDrawerTab switches the Comments Drawer tab ("open" or "resolved").
func (a *App) SetCommentsDrawerTab(tab string) {
	if strings.EqualFold(strings.TrimSpace(tab), "resolved") {
		a.commentsDrawerTab = "resolved"
	} else {
		a.commentsDrawerTab = "open"
	}
	a.st.Invalidate()
}

// OpenCommentsDrawer opens the 320pt right-side Comments Drawer for the active note.
func (a *App) OpenCommentsDrawer() {
	a.closeAllMenus()
	a.closeHistory()
	if a.commentsDrawerTab == "" {
		a.commentsDrawerTab = "open"
	}
	if a.activeNoteID != "" {
		a.reloadNoteComments(a.activeNoteID)
	}
	a.commentsDrawerOpen = true
	a.st.Invalidate()
}

// CloseCommentsDrawer closes the right-side Comments Drawer.
func (a *App) CloseCommentsDrawer() {
	if !a.commentsDrawerOpen {
		return
	}
	a.commentsDrawerOpen = false
	a.activeCommentThreadID = ""
	a.hoveredDrawerCommentID = ""
	a.drawerEditMsgID = ""
	a.drawerEditMsgDraft = ""
	a.drawerEditMsgFocus = false
	a.st.Invalidate()
}

// ToggleCommentsDrawer toggles the right-side Comments Drawer.
func (a *App) ToggleCommentsDrawer() {
	if a.commentsDrawerOpen {
		a.CloseCommentsDrawer()
	} else {
		a.OpenCommentsDrawer()
	}
}

// ActiveNoteComments returns a copy of all active (open + resolved) comment threads for the loaded note.
func (a *App) ActiveNoteComments() []model.CommentThread {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneCommentThreads(a.activeNoteComments)
}

func cloneCommentThreads(in []model.CommentThread) []model.CommentThread {
	if len(in) == 0 {
		return nil
	}
	out := make([]model.CommentThread, len(in))
	for i, th := range in {
		cp := th
		if len(th.Messages) > 0 {
			cp.Messages = append([]model.CommentMessage(nil), th.Messages...)
		}
		out[i] = cp
	}
	return out
}

func (a *App) reloadNoteComments(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	threads, err := ops.ListComments(context.Background(), id, "all")
	if err != nil {
		return
	}
	stored := cloneCommentThreads(threads)
	a.mu.Lock()
	if a.activeNoteID == id {
		a.activeNoteComments = stored
		a.activeNoteCommentsID = id
	}
	if cs := a.colState(); cs != nil && cs.peekNoteID == id {
		a.peekNoteComments = stored
		a.peekNoteCommentsID = id
	}
	a.mu.Unlock()
}

// commentsForNote returns the cached read-only slice of comment threads for noteID
// without per-frame cloning (cache entries are cloned on write and never mutated in place).
func (a *App) commentsForNote(noteID string) []model.CommentThread {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return nil
	}
	a.mu.Lock()
	if a.activeNoteCommentsID == id {
		res := a.activeNoteComments
		a.mu.Unlock()
		return res
	}
	if a.peekNoteCommentsID == id {
		res := a.peekNoteComments
		a.mu.Unlock()
		return res
	}
	a.mu.Unlock()

	a.reloadNoteComments(id)

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeNoteCommentsID == id {
		return a.activeNoteComments
	}
	if a.peekNoteCommentsID == id {
		return a.peekNoteComments
	}
	return nil
}

func (a *App) openCommentCountForNote(snap state.WorkspaceSnapshot, noteID string) int {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return 0
	}
	a.mu.Lock()
	if a.activeNoteCommentsID == id {
		cnt := 0
		for _, th := range a.activeNoteComments {
			if th.DeletedAt == nil {
				cnt++
			}
		}
		a.mu.Unlock()
		return cnt
	}
	a.mu.Unlock()
	if snap.CommentCounts != nil {
		return snap.CommentCounts[id]
	}
	return 0
}

// --- Shell Comment Mutation Bridge ---

func (a *App) createCommentForNote(noteID string, in noteops.CreateCommentInput) (*model.CommentThread, error) {
	ops := a.st.NoteOps()
	if ops == nil {
		return nil, fmt.Errorf("noteops unavailable")
	}
	targetID := strings.TrimSpace(noteID)
	if targetID == "" {
		targetID = strings.TrimSpace(in.NoteID)
	}
	if targetID == "" {
		targetID = a.activeNoteID
	}
	if targetID == "" {
		return nil, fmt.Errorf("note id is required")
	}
	// Synchronously flush pending editor document JSON first so inline `comment` marks attached
	// by BlockEditor are persisted before CreateCommentThread runs.
	if a.activeNoteID == targetID {
		_ = a.flushActiveNoteForSwitch()
	} else if cs := a.colState(); cs != nil && cs.peekNoteID == targetID {
		a.flushPeekNote()
	}

	in.NoteID = targetID
	created, err := ops.CreateCommentThread(context.Background(), in)
	if err != nil {
		a.ToastError("Failed to add comment", err.Error())
		return nil, err
	}
	a.reloadNoteComments(targetID)
	_ = a.st.Refresh(context.Background())
	a.st.Invalidate()
	return created, nil
}

func (a *App) replyCommentThread(threadID, body string) (*model.CommentThread, error) {
	ops := a.st.NoteOps()
	if ops == nil {
		return nil, fmt.Errorf("noteops unavailable")
	}
	updated, err := ops.ReplyCommentThread(context.Background(), threadID, "You", body)
	if err != nil {
		a.ToastError("Failed to reply", err.Error())
		return nil, err
	}
	if updated != nil {
		a.reloadNoteComments(updated.NoteID)
	}
	_ = a.st.Refresh(context.Background())
	a.st.Invalidate()
	return updated, nil
}

func (a *App) editCommentMessage(msgID, body string) (*model.CommentThread, error) {
	ops := a.st.NoteOps()
	if ops == nil {
		return nil, fmt.Errorf("noteops unavailable")
	}
	updated, err := ops.EditCommentMessage(context.Background(), msgID, body)
	if err != nil {
		a.ToastError("Failed to edit comment", err.Error())
		return nil, err
	}
	if updated != nil {
		a.reloadNoteComments(updated.NoteID)
	}
	a.st.Invalidate()
	return updated, nil
}

func (a *App) resolveCommentThread(threadID string, resolved bool) (*model.CommentThread, error) {
	return a.resolveCommentThreadWithToast(threadID, resolved, resolved)
}

func (a *App) resolveCommentThreadWithToast(threadID string, resolved, showUndo bool) (*model.CommentThread, error) {
	ops := a.st.NoteOps()
	if ops == nil {
		return nil, fmt.Errorf("noteops unavailable")
	}
	updated, err := ops.ResolveCommentThread(context.Background(), threadID, resolved, "You")
	if err != nil {
		a.ToastError("Failed to update comment status", err.Error())
		return nil, err
	}
	if updated != nil {
		a.reloadNoteComments(updated.NoteID)
	}
	if resolved && a.activeCommentThreadID == threadID {
		a.activeCommentThreadID = ""
	}
	_ = a.st.Refresh(context.Background())
	if showUndo && resolved {
		tid := threadID
		a.ToastUndo("Comment resolved", func() {
			_, _ = a.resolveCommentThreadWithToast(tid, false, false)
		})
	}
	a.st.Invalidate()
	return updated, nil
}

func (a *App) snapshotCommentBeforeDelete(id string) (thread *model.CommentThread, reply *model.CommentMessage, replyThreadID string, noteID string) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return nil, nil, "", ""
	}
	search := func(threads []model.CommentThread) bool {
		for _, th := range threads {
			if th.DeletedAt != nil {
				continue
			}
			if th.ID == trimmed {
				cp := th
				cp.Messages = append([]model.CommentMessage(nil), th.Messages...)
				thread = &cp
				noteID = th.NoteID
				return true
			}
			for idx, m := range th.Messages {
				if m.ID == trimmed {
					cpTh := th
					cpTh.Messages = append([]model.CommentMessage(nil), th.Messages...)
					if idx == 0 || len(th.Messages) <= 1 {
						thread = &cpTh
						noteID = th.NoteID
					} else {
						cpM := m
						reply = &cpM
						replyThreadID = th.ID
						noteID = th.NoteID
					}
					return true
				}
			}
		}
		return false
	}

	a.mu.Lock()
	activeCopy := cloneCommentThreads(a.activeNoteComments)
	peekCopy := cloneCommentThreads(a.peekNoteComments)
	activeID := a.activeNoteID
	a.mu.Unlock()

	if search(activeCopy) || search(peekCopy) {
		return thread, reply, replyThreadID, noteID
	}
	if ops := a.st.NoteOps(); ops != nil {
		if th, err := ops.GetCommentThread(context.Background(), trimmed); err == nil && th != nil {
			cp := *th
			cp.Messages = append([]model.CommentMessage(nil), th.Messages...)
			return &cp, nil, "", th.NoteID
		}
		if activeID != "" {
			if list, err := ops.ListComments(context.Background(), activeID, "all"); err == nil {
				search(list)
			}
		}
	}
	return thread, reply, replyThreadID, noteID
}

func (a *App) deleteCommentItem(id string) error {
	ops := a.st.NoteOps()
	if ops == nil {
		return fmt.Errorf("noteops unavailable")
	}
	snapThread, snapReply, snapReplyThreadID, snapNoteID := a.snapshotCommentBeforeDelete(id)

	res, err := ops.DeleteComment(context.Background(), id)
	if err != nil {
		a.ToastError("Failed to delete comment", err.Error())
		return err
	}
	targetNoteID := snapNoteID
	if res != nil && res.NoteID != "" {
		targetNoteID = res.NoteID
		a.reloadNoteComments(res.NoteID)
		if res.ThreadDeleted && a.activeCommentThreadID == res.ThreadID {
			a.activeCommentThreadID = ""
		}
	}
	_ = a.st.Refresh(context.Background())
	a.st.Invalidate()

	if res != nil && res.ThreadDeleted && snapThread != nil && len(snapThread.Messages) > 0 {
		thCopy := *snapThread
		thCopy.Messages = append([]model.CommentMessage(nil), snapThread.Messages...)
		restoreNoteID := targetNoteID
		if restoreNoteID == "" {
			restoreNoteID = thCopy.NoteID
		}
		a.ToastUndo("Comment deleted", func() {
			first := thCopy.Messages[0]
			restored, uErr := ops.CreateCommentThread(context.Background(), noteops.CreateCommentInput{
				ID:      thCopy.ID,
				NoteID:  restoreNoteID,
				Body:    first.Body,
				Author:  first.Author,
				Scope:   thCopy.Scope,
				BlockID: thCopy.BlockID,
				Quote:   thCopy.QuoteText,
			})
			if uErr != nil {
				a.ToastError("Failed to restore comment", uErr.Error())
				return
			}
			tid := thCopy.ID
			if restored != nil && restored.ID != "" {
				tid = restored.ID
			}
			for _, rep := range thCopy.Messages[1:] {
				_, _ = ops.ReplyCommentThread(context.Background(), tid, rep.Author, rep.Body)
			}
			if thCopy.Resolved {
				_, _ = ops.ResolveCommentThread(context.Background(), tid, true, thCopy.ResolvedBy)
			}
			a.reloadNoteComments(restoreNoteID)
			_ = a.st.Refresh(context.Background())
			a.st.Invalidate()
		})
	} else if res != nil && !res.ThreadDeleted && snapReply != nil {
		repCopy := *snapReply
		tid := res.ThreadID
		if tid == "" {
			tid = snapReplyThreadID
		}
		restoreNoteID := targetNoteID
		a.ToastUndo("Reply deleted", func() {
			if _, uErr := ops.ReplyCommentThread(context.Background(), tid, repCopy.Author, repCopy.Body); uErr != nil {
				a.ToastError("Failed to restore reply", uErr.Error())
				return
			}
			if restoreNoteID != "" {
				a.reloadNoteComments(restoreNoteID)
			}
			_ = a.st.Refresh(context.Background())
			a.st.Invalidate()
		})
	}
	return nil
}

func (a *App) focusCommentThreadInEditor(th model.CommentThread) {
	a.activeCommentThreadID = th.ID
	if a.noteEditor != nil && a.activeNoteID == th.NoteID {
		a.noteEditor.ScrollToCommentThread(th.ID, th.BlockID, false)
	}
	a.st.Invalidate()
}

// --- Page-Level Comments Section (Below Document Title in Unified Scroll Header) ---

func (a *App) renderPageCommentsSection(c *ui.Context, snap state.WorkspaceSnapshot, noteID string, tags []string, threads []model.CommentThread, headerHovered bool) {
	if strings.TrimSpace(noteID) == "" {
		return
	}
	var openPageThreads []model.CommentThread
	for _, th := range threads {
		if th.Scope == model.CommentScopePage && th.DeletedAt == nil {
			openPageThreads = append(openPageThreads, th)
		}
	}
	drawerCoversNote := a.commentsDrawerOpen && a.activeNoteID == noteID
	composerOpen := !drawerCoversNote && a.pageCommentComposerOpen && a.pageCommentNoteID == noteID
	// Show inline tags on regular notes and Collection Side-Peek records.
	showTags := (a.route == RouteNote && a.activeNoteID == noteID) || (a.colState().peekNoteID == noteID)

	ui.Column(c).Key("page-comments-sec-"+noteID).
		FillWidth().
		Padding(4, 0, 2, 0).
		Gap(0).
		Children(func() {
			// 1. Unified single-row header strip: inline #tag pills stay visible even while
			// the inline page-comment composer is open; only hide "Add comment" while composing
			// or while the right-side Comments Drawer already surfaces page comments & quick-add.
			showAddCommentBtn := !composerOpen && !drawerCoversNote
			if showTags || showAddCommentBtn {
				ui.Row(c).Key("page-comment-ctrl-row-"+noteID).
					FillWidth().
					Padding(0, 0, 4, 0).
					Gap(6).
					Wrap().
					AlignItems(ui.Center).
					Children(func() {
						if showTags {
							a.renderNoteTagsInlineItems(c, snap, noteID, tags, headerHovered)
						}

						if showAddCommentBtn {
							addBtn := ui.ButtonBase(c.Key("page-add-comment-"+noteID)).
								Label("Add comment").
								Tooltip("Add page comment").
								Height(24).
								Padding(0, 7).
								Radius(design.G.MenuRowR).
								Row().
								Gap(5).
								AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									a.closeNoteTagEditor()
									a.pageCommentComposerOpen = true
									a.pageCommentNoteID = noteID
									a.pageCommentDraft = ""
									a.pageCommentFocus = true
									a.st.Invalidate()
								})

							btnHovered := addBtn.Hovered()
							fg := design.ColorMutedForeground()
							// Calm whisper-quiet resting affordance (no invisible opacity==0 click trap);
							// brightens to full opacity when hovering the header or when page comments exist.
							targetOp := float32(0.45)
							if btnHovered {
								addBtn.Background(design.ColorWashHover())
								fg = design.ColorForeground()
								targetOp = 1
							} else if headerHovered || len(openPageThreads) > 0 {
								targetOp = 1
							}
							design.AnimateOpacity(c, addBtn, targetOp)

							addBtn.Children(func() {
								design.Icon(c, "message-square", 12.5, fg)
								ui.Text(c, "Add comment").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(12).
									FontWeight(500).
									TextColor(fg)
							})
						}
					})
			}

			// 2. Inline page comment composer when open (smooth pre-layout height glide; auto-dismisses when empty)
			design.Disclosure(c, "page-comment-composer-wrap-"+noteID, composerOpen, func() {
				ui.Box(c).FillWidth().Padding(0, 0, 4, 0).Children(func() {
					closePageComposer := func() {
						a.pageCommentComposerOpen = false
						a.pageCommentNoteID = ""
						a.pageCommentDraft = ""
						a.pageCommentFocus = false
						a.st.Invalidate()
					}
					submitPageComment := func() {
						body := strings.TrimSpace(a.pageCommentDraft)
						if body == "" {
							return
						}
						if _, err := a.createCommentForNote(noteID, noteops.CreateCommentInput{
							NoteID: noteID,
							Body:   body,
							Scope:  model.CommentScopePage,
						}); err == nil {
							a.pageCommentDraft = ""
							a.pageCommentComposerOpen = false
							a.pageCommentNoteID = ""
						}
					}

					var pageRes editor.CommentComposerResult
					composerRow := ui.Row(c).Key("page-comment-composer-"+noteID).
						FillWidth().
						Padding(8, 10).
						Radius(8).
						Gap(8).
						AlignItems(ui.End).
						Transition(design.WithMotion(c, design.TransitionColors()))
					pageFmtOpen := ui.Local(composerRow, "fmt-open", func() bool { return false })
					design.ApplyFieldSurface(composerRow, composerRow.Hovered(), composerRow.FocusWithin(), false)
					composerRow.Children(func() {
						shellAuthorAvatar(c, "You", 22)
						ui.Box(c).Grow(1).MinWidth(0).Children(func() {
							pageRes = editor.RenderCommentRichComposer(c, editor.CommentComposerConfig{
								Key:          "page-comment-input-" + noteID,
								Draft:        &a.pageCommentDraft,
								Label:        "Add a page comment",
								Placeholder:  "Add a comment…",
								FontSize:     13.5,
								LineHeight:   19,
								MinLines:     1,
								MaxLines:     6,
								WrapWidth:    500,
								AutoFocus:    &a.pageCommentFocus,
								ClearOnEsc:   true,
								ShowFmtStrip: *pageFmtOpen,
								OnSubmit: func() {
									submitPageComment()
									if a.pageCommentDraft == "" {
										*pageFmtOpen = false
									}
								},
								OnEscape: func() {
									*pageFmtOpen = false
									closePageComposer()
								},
								OnInvalidate: a.st.Invalidate,
							})
						})
						hasDraft := strings.TrimSpace(a.pageCommentDraft) != ""
						design.GhostButton("page-comment-fmt-" + noteID).
							Size(design.ButtonXs).
							Width(22).
							Height(26).
							Icon("type").
							Selected(*pageFmtOpen).
							KeepFocus().
							Tooltip("Text formatting (⌘B, ⌘I, ⌘E, ⌘K)").
							OnClick(func() {
								*pageFmtOpen = !*pageFmtOpen
								a.st.Invalidate()
							}).
							Render(c).
							Label("Formatting")

						if hasDraft {
							design.GhostButton("page-comment-cancel-" + noteID).
								Size(design.ButtonXs).
								Label("Cancel").
								OnClick(func() {
									*pageFmtOpen = false
									closePageComposer()
								}).
								Render(c)
						}

						shellCommentSubmitBtn(c, "page-comment-submit-"+noteID, hasDraft, func() {
							submitPageComment()
							if a.pageCommentDraft == "" {
								*pageFmtOpen = false
							}
						})
					})
					hasDraftAfter := strings.TrimSpace(a.pageCommentDraft) != ""
					if composerOpen && !hasDraftAfter && !pageRes.OverlayOpen && (pageRes.FocusLeft || composerRow.PressedOutside()) {
						*pageFmtOpen = false
						closePageComposer()
					}
				})
			})

			// 3. Compact Mote page discussion rows (hidden while Comments Drawer is open to avoid
			// rendering page comments twice side-by-side).
			if !drawerCoversNote && len(openPageThreads) > 0 {
				ui.Column(c).Key("page-comment-list-"+noteID).
					FillWidth().
					Padding(2, 0, 6, 0).
					Gap(6).
					BorderWidth(0, 0, 0.5, 0).
					BorderColor(design.ColorBorder()).
					Children(func() {
						for _, th := range openPageThreads {
							a.renderPageDiscussionRow(c, th)
						}
					})
			}
		})
}

func (a *App) renderPageDiscussionRow(c *ui.Context, th model.CommentThread) {
	if len(th.Messages) == 0 {
		return
	}
	first := th.Messages[0]
	replyOpen := a.pageReplyOpenID == th.ID

	type pageRootEditState struct {
		editing bool
		draft   string
		focus   bool
	}
	rowCard := ui.Column(c).Key("page-thread-"+th.ID).
		FillWidth().
		Padding(6, 8).
		Radius(8).
		Gap(0).
		Transition(design.WithMotion(c, design.TransitionColors()))
	editSt := ui.Local(rowCard, "root-edit", func() pageRootEditState { return pageRootEditState{} })
	hovered := rowCard.Hovered()
	if hovered || replyOpen || editSt.editing {
		rowCard.Background(design.ColorSurfaceSubtle())
	}

	rowCard.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
			shellAuthorAvatar(c, first.Author, 22)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, shellAuthorName(first.Author)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(600).
						TextColor(design.ColorForeground())
					ui.Text(c, formatRelativeTime(first.CreatedAt)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11.5).
						TextColor(design.ColorMutedForeground())
				})
				if editSt.editing {
					saveRootEdit := func() {
						if strings.TrimSpace(editSt.draft) == "" {
							return
						}
						if _, err := a.editCommentMessage(first.ID, editSt.draft); err == nil {
							editSt.editing = false
							editSt.draft = ""
						}
					}
					editWrap := ui.Column(c).Key("page-cmsg-edit-"+first.ID).FillWidth().Padding(2, 0, 2, 0).Gap(4)
					var editRes editor.CommentComposerResult
					editWrap.Children(func() {
						fieldBox := ui.Box(c).Key("page-cmsg-edit-field-" + first.ID).
							FillWidth().
							Radius(6).
							Transition(design.WithMotion(c, design.TransitionColors()))
						fieldBox.Children(func() {
							editRes = editor.RenderCommentRichComposer(c, editor.CommentComposerConfig{
								Key:          "page-cmsg-edit-ta-" + first.ID,
								Draft:        &editSt.draft,
								Label:        "Edit comment",
								Placeholder:  "Edit comment…",
								FontSize:     13.5,
								LineHeight:   19,
								MinLines:     1,
								MaxLines:     6,
								WrapWidth:    480,
								PadX:         6,
								PadY:         4,
								AutoFocus:    &editSt.focus,
								ShowFmtStrip: true,
								OnSubmit:     saveRootEdit,
								OnEscape: func() {
									editSt.editing = false
									editSt.draft = ""
									a.st.Invalidate()
								},
								OnInvalidate: a.st.Invalidate,
							})
						})
						design.ApplyFieldSurface(fieldBox, fieldBox.Hovered(), editRes.Focused, false)
						canSave := strings.TrimSpace(editSt.draft) != ""
						ui.Row(c).FillWidth().Justify(ui.End).Gap(4).Children(func() {
							design.GhostButton("page-cmsg-edit-cancel-" + first.ID).Size(design.ButtonXs).Label("Cancel").OnClick(func() {
								editSt.editing = false
								editSt.draft = ""
								a.st.Invalidate()
							}).Render(c)
							design.PrimaryButton("page-cmsg-edit-save-" + first.ID).Size(design.ButtonXs).Label("Save").Disabled(!canSave).OnClick(saveRootEdit).Render(c)
						})
					})
				} else {
					editor.RenderCommentMarkdown(c, "page-cmsg-md-"+first.ID, first.Body, editor.CommentBodyOptions{
						FontSize:   13.5,
						LineHeight: 19,
					})
				}

				if len(th.Messages) > 1 {
					ui.Column(c).FillWidth().Padding(4, 0, 0, 10).Gap(4).BorderWidth(0, 0, 0, 1.5).BorderColor(design.ColorBorder()).Children(func() {
						for _, rep := range th.Messages[1:] {
							r := rep
							repRow := ui.Row(c).Key("page-crep-row-" + r.ID).FillWidth().Gap(6).AlignItems(ui.Start)
							repHovered := repRow.Hovered()
							repRow.Children(func() {
								ui.Text(c, shellAuthorName(r.Author)+":").
									SingleLine().
									Shrink(0).
									Font(theme.UIFamily()).
									FontSize(12).
									FontWeight(600).
									TextColor(design.ColorMutedForeground())
								ui.Box(c).Grow(1).MinWidth(0).Children(func() {
									editor.RenderCommentMarkdown(c, "page-crep-md-"+r.ID, r.Body, editor.CommentBodyOptions{
										FontSize:   12.5,
										LineHeight: 18,
									})
								})
								delOp := float32(0)
								if repHovered {
									delOp = 1
								}
								delSlot := ui.Box(c).Key("page-crep-del-slot-"+r.ID).Size(22, 20).Center().Shrink(0)
								design.AnimateOpacity(c, delSlot, delOp)
								if !repHovered {
									delSlot.IgnoreInput(true)
								}
								delSlot.Children(func() {
									design.GhostButton("page-crep-del-" + r.ID).
										Size(design.ButtonXs).
										Icon("bin").
										Tooltip("Delete reply").
										OnClick(func() {
											_ = a.deleteCommentItem(r.ID)
										}).
										Render(c).
										Label("Delete reply")
								})
							})
						}
					})
				}
			})

			showActions := (hovered || replyOpen) && !editSt.editing
			actionOp := float32(0)
			if showActions {
				actionOp = 1
			}
			actionsRow := ui.Row(c).Key("page-thread-actions-" + th.ID).
				Gap(2).
				MinWidth(84).
				Justify(ui.End).
				AlignItems(ui.Center).
				Shrink(0)
			design.AnimateOpacity(c, actionsRow, actionOp)
			if !showActions {
				actionsRow.IgnoreInput(true)
			}
			actionsRow.Children(func() {
				replyLabel := "Reply"
				if n := len(th.Messages) - 1; n > 0 {
					replyLabel = fmt.Sprintf("%d", n)
				}
				design.GhostButton("page-thread-reply-btn-" + th.ID).
					Size(design.ButtonXs).
					Icon("message-square").
					Label(replyLabel).
					Tooltip("Reply to comment").
					OnClick(func() {
						if a.pageReplyOpenID == th.ID {
							a.pageReplyOpenID = ""
						} else {
							a.pageReplyOpenID = th.ID
							a.pageReplyDraft = ""
							a.pageReplyFocus = true
						}
						a.st.Invalidate()
					}).
					Render(c)

				design.GhostButton("page-thread-edit-" + th.ID).
					Size(design.ButtonXs).
					Icon("pencil").
					Tooltip("Edit comment").
					OnClick(func() {
						editSt.editing = true
						editSt.draft = first.Body
						editSt.focus = true
						a.st.Invalidate()
					}).
					Render(c).
					Label("Edit comment")

				design.GhostButton("page-thread-del-" + th.ID).
					Size(design.ButtonXs).
					Icon("bin").
					Tooltip("Delete comment").
					OnClick(func() {
						_ = a.deleteCommentItem(th.ID)
					}).
					Render(c).
					Label("Delete comment")
			})
		})

		design.Disclosure(c, "page-thread-reply-wrap-"+th.ID, replyOpen, func() {
			closeReply := func() {
				a.pageReplyOpenID = ""
				a.pageReplyDraft = ""
				a.pageReplyFocus = false
				a.st.Invalidate()
			}
			submitReply := func() {
				body := strings.TrimSpace(a.pageReplyDraft)
				if body == "" {
					return
				}
				if _, err := a.replyCommentThread(th.ID, body); err == nil {
					a.pageReplyDraft = ""
					a.pageReplyOpenID = ""
				}
			}
			var replyRes editor.CommentComposerResult
			replyRow := ui.Row(c).Key("page-thread-reply-box-"+th.ID).
				FillWidth().
				Padding(6, 4, 2, 30).
				Gap(6).
				AlignItems(ui.End)
			replyRow.Children(func() {
				ui.Box(c).Grow(1).MinWidth(0).Children(func() {
					replyRes = editor.RenderCommentRichComposer(c, editor.CommentComposerConfig{
						Key:          "page-thread-reply-input-" + th.ID,
						Draft:        &a.pageReplyDraft,
						Label:        "Reply",
						Placeholder:  "Reply…",
						FontSize:     13,
						LineHeight:   18,
						MinLines:     1,
						MaxLines:     6,
						WrapWidth:    500,
						AutoFocus:    &a.pageReplyFocus,
						ClearOnEsc:   true,
						OnSubmit:     submitReply,
						OnEscape:     closeReply,
						OnInvalidate: a.st.Invalidate,
					})
				})
				shellCommentSubmitBtn(c, "page-thread-reply-submit-"+th.ID, strings.TrimSpace(a.pageReplyDraft) != "", submitReply)
			})
			if replyOpen && strings.TrimSpace(a.pageReplyDraft) == "" && !replyRes.OverlayOpen && (replyRes.FocusLeft || replyRow.PressedOutside()) {
				closeReply()
			}
		})
	})
}

// --- Right-Side 320pt Comments Drawer ---

func (a *App) renderCommentsDrawer(c *ui.Context, _ state.WorkspaceSnapshot, target state.NavTarget) {
	if !a.commentsDrawerOpen || a.route != RouteNote || strings.TrimSpace(target.ID) == "" {
		return
	}
	noteID := target.ID
	allThreads := a.commentsForNote(noteID)

	var visibleThreads []model.CommentThread
	for _, th := range allThreads {
		if th.DeletedAt != nil {
			continue
		}
		visibleThreads = append(visibleThreads, th)
	}

	if a.drawerReplyDrafts == nil {
		a.drawerReplyDrafts = make(map[string]*string)
	}

	ui.Overlay(c, func() {
		// Persistent docked right-side panel: never auto-closes when clicking/editing inside the
		// referenced document (dismissible via explicit header ×, Topbar toggle, or Esc).
		drawer := design.NewPopover("comments-drawer").
			Width(CommentsDrawerW).
			Transition(design.TransitionDrawerRight()).
			Render(c, func(c *ui.Context) {
				// 1. Header: "Comments" (+ count) + × close (no Resolved tab ceremony)
				ui.Row(c).Key("comments-drawer-hdr").
					FillWidth().
					Padding(12, 12, 10, 14).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder()).
					Shrink(0).
					Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							design.Icon(c, "message-square", 15, design.ColorForeground())
							ui.Text(c, "Comments").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(15).
								FontWeight(600).
								TextColor(design.ColorForeground())
							if len(visibleThreads) > 0 {
								renderDrawerCountPill(c, len(visibleThreads))
							}
						})
						design.GhostButton("comments-drawer-close").
							Size(design.ButtonXs).
							Icon("x").
							Tooltip("Close comments (Esc)").
							OnClick(func() { a.CloseCommentsDrawer() }).
							Render(c).
							Label("Close")
					})

				// 2. Top quick page-comment input ("Add a page comment…")
				submitDrawerPageComment := func() {
					body := strings.TrimSpace(a.drawerNewCommentDraft)
					if body == "" {
						return
					}
					if _, err := a.createCommentForNote(noteID, noteops.CreateCommentInput{
						NoteID: noteID,
						Body:   body,
						Scope:  model.CommentScopePage,
					}); err == nil {
						a.drawerNewCommentDraft = ""
					}
				}
				drawerAddRow := ui.Row(c).Key("comments-drawer-quick-add").
					FillWidth().
					Padding(10, 12).
					Gap(6).
					AlignItems(ui.End).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder()).
					Shrink(0)
				drawerAddFmt := ui.Local(drawerAddRow, "fmt-open", func() bool { return false })
				drawerAddRow.Children(func() {
					var addRes editor.CommentComposerResult
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						addRes = editor.RenderCommentRichComposer(c, editor.CommentComposerConfig{
							Key:          "comments-drawer-add-input",
							Draft:        &a.drawerNewCommentDraft,
							Label:        "Add a page comment…",
							Placeholder:  "Add a page comment…",
							FontSize:     13,
							LineHeight:   18,
							MinLines:     1,
							MaxLines:     6,
							WrapWidth:    CommentsDrawerW - 88,
							ShowFmtStrip: *drawerAddFmt,
							OnSubmit: func() {
								submitDrawerPageComment()
								if a.drawerNewCommentDraft == "" {
									*drawerAddFmt = false
								}
							},
							OnEscape: func() {
								*drawerAddFmt = false
								a.CloseCommentsDrawer()
							},
							OnInvalidate: a.st.Invalidate,
						})
					})
					showAddFmt := addRes.Focused || addRes.HasDraft || *drawerAddFmt
					addFmtOpacity := float32(0)
					if showAddFmt {
						addFmtOpacity = 1
					}
					addFmtSlot := ui.Box(c).Key("comments-drawer-add-fmt-slot").Size(22, 26).Center().Shrink(0)
					if !showAddFmt {
						addFmtSlot.IgnoreInput(true)
					}
					design.AnimateOpacity(c, addFmtSlot, addFmtOpacity).Children(func() {
						design.GhostButton("comments-drawer-add-fmt").
							Size(design.ButtonXs).
							Width(22).
							Height(26).
							Icon("type").
							Selected(*drawerAddFmt).
							KeepFocus().
							Tooltip("Text formatting (⌘B, ⌘I, ⌘E, ⌘K)").
							OnClick(func() {
								*drawerAddFmt = !*drawerAddFmt
								a.st.Invalidate()
							}).
							Render(c).
							Label("Formatting")
					})
					shellCommentSubmitBtn(c, "comments-drawer-add-submit", strings.TrimSpace(a.drawerNewCommentDraft) != "", func() {
						submitDrawerPageComment()
						if a.drawerNewCommentDraft == "" {
							*drawerAddFmt = false
						}
					})
				})

				// 3. Scrollable list of all active comment threads
				if len(visibleThreads) == 0 {
					ui.Column(c).Key("comments-drawer-empty").
						FillWidth().
						Grow(1).
						Center().
						Padding(24).
						Gap(8).
						Children(func() {
							design.Icon(c, "message-square", 26, design.ColorMutedForeground())
							ui.Text(c, "No comments yet").
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								FontWeight(500).
								TextColor(design.ColorForeground())
							ui.Text(c, "Type above for a page comment, or select text and press ⌘⇧M.").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FixedLineHeight(18).
								TextColor(design.ColorMutedForeground())
						})
				} else {
					type drawerVirtState struct {
						scroll  ui.ScrollState
						heights map[string]float32
					}
					sc := ui.Scroll(c).Key("comments-drawer-list").Grow(1).Shrink(1).MinHeight(0).FillWidth()
					vs := ui.Local(sc, "drawer-virt", func() drawerVirtState {
						return drawerVirtState{heights: make(map[string]float32, 16)}
					})
					sc.TrackScroll(&vs.scroll)
					design.ApplyScrollbar(sc, 0)
					nextHoveredID := ""
					sc.Children(func() {
						const (
							drawerVirtThreshold = 18
							drawerDefaultCardH  = float32(132)
							drawerCardGap       = float32(8)
							drawerOverscan      = float32(420)
						)
						virtualized := len(visibleThreads) > drawerVirtThreshold
						colGap := drawerCardGap
						if virtualized {
							// Virtualized mode encodes exact per-card gaps via wrapper bottom padding
							// and spacer boxes so Column.Gap never double-counts spacing around spacers.
							colGap = 0
						}
						ui.Column(c).FillWidth().Padding(8, 8, 14, 8).Gap(colGap).Children(func() {
							if !virtualized {
								for _, th := range visibleThreads {
									if a.renderDrawerThreadCard(c, th) {
										nextHoveredID = th.ID
									}
								}
								return
							}
							viewH := float32(720)
							if r := sc.Bounds(); r.H > 0 {
								viewH = r.H
							}
							viewTop := vs.scroll.Y - drawerOverscan
							viewBot := vs.scroll.Y + viewH + drawerOverscan
							n := len(visibleThreads)
							estHeight := func(th model.CommentThread) float32 {
								if h, ok := vs.heights[th.ID]; ok && h > 0 {
									return h
								}
								return drawerDefaultCardH + float32(max(0, len(th.Messages)-1))*44
							}
							slotHeight := func(i int) float32 {
								h := estHeight(visibleThreads[i])
								if i < n-1 {
									h += drawerCardGap
								}
								return h
							}
							isPinned := func(th model.CommentThread) bool {
								if th.ID == a.activeCommentThreadID || th.ID == a.hoveredDrawerCommentID {
									return true
								}
								if a.drawerEditMsgID != "" {
									for _, m := range th.Messages {
										if m.ID == a.drawerEditMsgID {
											return true
										}
									}
								}
								return false
							}
							var curY float32
							startIdx, endIdx := 0, n
							foundStart, foundEnd := false, false
							for i := 0; i < n; i++ {
								h := slotHeight(i)
								if !foundStart && curY+h >= viewTop {
									startIdx = i
									foundStart = true
								}
								if foundStart && !foundEnd && curY > viewBot {
									endIdx = i
									foundEnd = true
								}
								curY += h
							}
							if !foundStart && n > 0 {
								startIdx = n - 1
								endIdx = n
							}

							// Emit [startIdx, endIdx) union any pinned (active/hovered/editing) threads
							// outside the viewport in ascending index order, with exact spacer boxes
							// spanning every contiguous unrendered gap.
							var gapH float32
							gapStart := -1
							flushGap := func(end int) {
								if gapH > 0 {
									key := fmt.Sprintf("drawer-virt-spacer-%d", gapStart)
									if gapStart == 0 {
										key = "drawer-virt-top"
									} else if end == n {
										key = "drawer-virt-bot"
									}
									ui.Box(c).Key(key).FillWidth().Height(gapH).Shrink(0)
								}
								gapH = 0
								gapStart = -1
							}
							for i := 0; i < n; i++ {
								th := visibleThreads[i]
								if (i < startIdx || i >= endIdx) && !isPinned(th) {
									if gapStart < 0 {
										gapStart = i
									}
									gapH += slotHeight(i)
									continue
								}
								flushGap(i)
								padBot := float32(0)
								if i < n-1 {
									padBot = drawerCardGap
								}
								wrap := ui.Box(c).Key("drawer-virt-wrap-"+th.ID).FillWidth().Padding(0, 0, padBot, 0).Shrink(0)
								wrap.Children(func() {
									if a.renderDrawerThreadCard(c, th) {
										nextHoveredID = th.ID
									}
								})
								if r := wrap.Bounds(); r.H > padBot {
									if len(vs.heights) > 256 {
										if _, exists := vs.heights[th.ID]; !exists {
											clear(vs.heights)
										}
									}
									vs.heights[th.ID] = r.H - padBot
								}
							}
							flushGap(n)
						})
					})
					if nextHoveredID != a.hoveredDrawerCommentID {
						a.hoveredDrawerCommentID = nextHoveredID
						a.st.Invalidate()
					}
				}
			})

		drawerTop, drawerEdge := floatingDrawerInsets()
		drawer.Absolute().
			Top(drawerTop).
			Right(drawerEdge).
			Bottom(drawerEdge).
			Clip()
	})
}

func (a *App) renderDrawerThreadCard(c *ui.Context, th model.CommentThread) bool {
	isSelected := a.activeCommentThreadID == th.ID || a.hoveredDrawerCommentID == th.ID
	editingInThread := false
	if a.drawerEditMsgID != "" {
		for _, m := range th.Messages {
			if m.ID == a.drawerEditMsgID {
				editingInThread = true
				break
			}
		}
	}

	card := ui.Column(c).Key("drawer-thread-"+th.ID).
		FillWidth().
		Padding(10).
		Radius(9).
		Gap(8).
		Background(design.ColorSurfaceSubtle()).
		Border(1, design.ColorBorder()).
		Transition(design.WithMotion(c, design.TransitionColors()))
	cardHovered := card.Hovered()
	if isSelected || cardHovered {
		card.Border(1, design.ColorCommentAmberStroke())
	}
	if th.Scope != model.CommentScopePage && !editingInThread {
		card.Cursor(ui.CursorPointer).HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
				a.focusCommentThreadInEditor(th)
			}
			return false
		})
	}

	card.Children(func() {
		// Compact anchor context strip: subtle scope badge (Page / Inline / Block) + quoted snippet when anchored.
		scopeLabel := "Inline"
		switch th.Scope {
		case model.CommentScopePage:
			scopeLabel = "Page"
		case model.CommentScopeBlock:
			scopeLabel = "Block"
		}
		quote := strings.TrimSpace(th.QuoteText)
		ui.Row(c).Key("drawer-thread-ctx-" + th.ID).
			FillWidth().
			Gap(6).
			AlignItems(ui.Center).
			Children(func() {
				ui.Box(c).
					Padding(1, 6).
					Radius(design.RadiusPill).
					Background(design.ColorMuted()).
					Shrink(0).
					Children(func() {
						ui.Text(c, scopeLabel).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(10).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
					})
				if quote != "" {
					ui.Box(c).
						Grow(1).
						MinWidth(0).
						Padding(0, 0, 0, 6).
						BorderWidth(0, 0, 0, 2).
						BorderColor(design.ColorCommentAmberStroke()).
						Children(func() {
							ui.Text(c, truncateRunes(quote, 64)).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(11).
								TextColor(design.ColorMutedForeground())
						})
				}
			})

		// Messages (single Edit + Delete on hover, hidden while editing)
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for idx, msg := range th.Messages {
				m := msg
				isRoot := idx == 0 || len(th.Messages) == 1
				msgCol := ui.Column(c).Key("drawer-msg-" + m.ID).FillWidth().Gap(3)
				mHover := msgCol.Hovered()
				msgCol.Children(func() {
					// Fixed 24pt header height + reserved right action slot ensures 0pt vertical/horizontal jitter on hover.
					ui.Row(c).FillWidth().Height(24).AlignItems(ui.Center).Gap(6).Children(func() {
						shellAuthorAvatar(c, m.Author, 20)
						ui.Text(c, shellAuthorName(m.Author)).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(12).
							FontWeight(600).
							TextColor(design.ColorForeground())
						ui.Text(c, formatRelativeTime(m.CreatedAt)).
							SingleLine().
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(11).
							TextColor(design.ColorMutedForeground())

						ui.Row(c).Height(24).MinWidth(50).Justify(ui.End).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
							if mHover && a.drawerEditMsgID == "" {
								design.GhostButton("drawer-msg-edit-" + m.ID).
									Size(design.ButtonXs).
									Icon("pencil").
									Tooltip("Edit").
									OnClick(func() {
										a.drawerEditMsgID = m.ID
										a.drawerEditMsgDraft = m.Body
										a.drawerEditMsgFocus = true
										a.st.Invalidate()
									}).
									Render(c).
									Label("Edit")
								delTarget := m.ID
								delLabel := "Delete reply"
								if isRoot {
									delTarget = th.ID
									delLabel = "Delete comment"
								}
								design.GhostButton("drawer-msg-del-" + m.ID).
									Size(design.ButtonXs).
									Icon("bin").
									Tooltip(delLabel).
									OnClick(func() {
										_ = a.deleteCommentItem(delTarget)
									}).
									Render(c).
									Label(delLabel)
							}
						})
					})

					if a.drawerEditMsgID == m.ID {
						editBox := ui.Column(c).Key("drawer-msg-edit-box-"+m.ID).FillWidth().Padding(2, 0, 0, 26).Gap(4)
						var editRes editor.CommentComposerResult
						editBox.Children(func() {
							fieldBox := ui.Box(c).Key("drawer-msg-edit-field-" + m.ID).
								FillWidth().
								Radius(6).
								Transition(design.WithMotion(c, design.TransitionColors()))
							fieldBox.Children(func() {
								editRes = editor.RenderCommentRichComposer(c, editor.CommentComposerConfig{
									Key:          "drawer-msg-edit-ta-" + m.ID,
									Draft:        &a.drawerEditMsgDraft,
									Label:        "Edit comment",
									Placeholder:  "Edit comment…",
									FontSize:     12.5,
									LineHeight:   17,
									MinLines:     2,
									MaxLines:     6,
									WrapWidth:    CommentsDrawerW - 92,
									PadX:         6,
									PadY:         4,
									AutoFocus:    &a.drawerEditMsgFocus,
									ShowFmtStrip: true,
									OnSubmit: func() {
										if strings.TrimSpace(a.drawerEditMsgDraft) != "" {
											if _, err := a.editCommentMessage(m.ID, a.drawerEditMsgDraft); err == nil {
												a.drawerEditMsgID = ""
												a.drawerEditMsgDraft = ""
											}
										}
									},
									OnEscape: func() {
										a.drawerEditMsgID = ""
										a.drawerEditMsgDraft = ""
										a.st.Invalidate()
									},
									OnInvalidate: a.st.Invalidate,
								})
							})
							design.ApplyFieldSurface(fieldBox, fieldBox.Hovered(), editRes.Focused, false)
							canSaveEdit := strings.TrimSpace(a.drawerEditMsgDraft) != ""
							ui.Row(c).FillWidth().Justify(ui.End).Gap(4).Children(func() {
								design.GhostButton("drawer-msg-cancel-" + m.ID).Size(design.ButtonXs).Label("Cancel").OnClick(func() {
									a.drawerEditMsgID = ""
									a.drawerEditMsgDraft = ""
									a.st.Invalidate()
								}).Render(c)
								design.PrimaryButton("drawer-msg-save-" + m.ID).Size(design.ButtonXs).Label("Save").Disabled(!canSaveEdit).OnClick(func() {
									if strings.TrimSpace(a.drawerEditMsgDraft) != "" {
										if _, err := a.editCommentMessage(m.ID, a.drawerEditMsgDraft); err == nil {
											a.drawerEditMsgID = ""
											a.drawerEditMsgDraft = ""
										}
									}
								}).Render(c)
							})
						})
						// Preserve modified comment edits on accidental outside click; only auto-dismiss if unchanged.
						unchanged := strings.TrimSpace(a.drawerEditMsgDraft) == strings.TrimSpace(m.Body)
						if unchanged && !editRes.OverlayOpen && (editBox.PressedOutside() || editRes.FocusLeft) {
							a.drawerEditMsgID = ""
							a.drawerEditMsgDraft = ""
							a.st.Invalidate()
						}
					} else if th.Scope == model.CommentScopePage {
						ui.Box(c).Key("drawer-msg-body-"+m.ID).
							Label(truncateRunes(editor.CommentBodyPlainPreview(m.Body), 80)).
							FillWidth().
							Padding(2, 4, 2, 26).
							Children(func() {
								editor.RenderCommentMarkdown(c, "drawer-cmsg-md-"+m.ID, m.Body, editor.CommentBodyOptions{
									FontSize:   13,
									LineHeight: 18,
								})
							})
					} else {
						bodyBtn := ui.ButtonBase(c.Key("drawer-msg-body-"+m.ID)).
							Label(truncateRunes(editor.CommentBodyPlainPreview(m.Body), 80)).
							FillWidth().
							Padding(2, 4, 2, 26).
							Radius(5).
							Row().
							Justify(ui.Start).
							AlignItems(ui.Start).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								a.focusCommentThreadInEditor(th)
							})
						bodyBtn.Children(func() {
							ui.Box(c).Grow(1).MinWidth(0).Children(func() {
								editor.RenderCommentMarkdown(c, "drawer-cmsg-md-"+m.ID, m.Body, editor.CommentBodyOptions{
									FontSize:   13,
									LineHeight: 18,
								})
							})
						})
					}
				})
			}
		})

		// Reply input row (hidden while editing a message in this thread so controls stay calm)
		if !editingInThread {
			draftPtr, ok := a.drawerReplyDrafts[th.ID]
			if !ok || draftPtr == nil {
				s := ""
				draftPtr = &s
				a.drawerReplyDrafts[th.ID] = draftPtr
			}
			submitReply := func() {
				body := strings.TrimSpace(*draftPtr)
				if body == "" {
					return
				}
				if _, err := a.replyCommentThread(th.ID, body); err == nil {
					*draftPtr = ""
				}
			}
			replyRow := ui.Row(c).Key("drawer-reply-row-"+th.ID).
				FillWidth().
				Padding(6, 0, 0, 0).
				Gap(6).
				AlignItems(ui.End).
				BorderWidth(0.5, 0, 0, 0).
				BorderColor(design.ColorBorder())
			replyFmt := ui.Local(replyRow, "fmt-open", func() bool { return false })
			replyRow.Children(func() {
				var repRes editor.CommentComposerResult
				ui.Box(c).Grow(1).MinWidth(0).Children(func() {
					repRes = editor.RenderCommentRichComposer(c, editor.CommentComposerConfig{
						Key:          "drawer-reply-input-" + th.ID,
						Draft:        draftPtr,
						Label:        "Reply…",
						Placeholder:  "Reply…",
						FontSize:     12.5,
						LineHeight:   17,
						MinLines:     1,
						MaxLines:     6,
						WrapWidth:    CommentsDrawerW - 96,
						ShowFmtStrip: *replyFmt,
						OnSubmit: func() {
							submitReply()
							if *draftPtr == "" {
								*replyFmt = false
							}
						},
						OnEscape: func() {
							*replyFmt = false
							a.CloseCommentsDrawer()
						},
						OnInvalidate: a.st.Invalidate,
					})
				})
				showRepFmt := repRes.Focused || repRes.HasDraft || *replyFmt
				repFmtOpacity := float32(0)
				if showRepFmt {
					repFmtOpacity = 1
				}
				repFmtSlot := ui.Box(c).Key("drawer-reply-fmt-slot-"+th.ID).Size(22, 26).Center().Shrink(0)
				if !showRepFmt {
					repFmtSlot.IgnoreInput(true)
				}
				design.AnimateOpacity(c, repFmtSlot, repFmtOpacity).Children(func() {
					design.GhostButton("drawer-reply-fmt-" + th.ID).
						Size(design.ButtonXs).
						Width(22).
						Height(26).
						Icon("type").
						Selected(*replyFmt).
						KeepFocus().
						Tooltip("Text formatting (⌘B, ⌘I, ⌘E, ⌘K)").
						OnClick(func() {
							*replyFmt = !*replyFmt
							a.st.Invalidate()
						}).
						Render(c).
						Label("Formatting")
				})
				shellCommentSubmitBtn(c, "drawer-reply-submit-"+th.ID, strings.TrimSpace(*draftPtr) != "", func() {
					submitReply()
					if *draftPtr == "" {
						*replyFmt = false
					}
				})
			})
		}
	})
	return cardHovered
}

func shellAuthorName(author string) string {
	a := strings.TrimSpace(author)
	if a == "" {
		return "You"
	}
	return a
}

func shellAuthorAvatar(c *ui.Context, author string, size float32) {
	initial := "Y"
	for _, r := range shellAuthorName(author) {
		if !unicode.IsSpace(r) {
			initial = string(unicode.ToUpper(r))
			break
		}
	}
	ui.Box(c).
		Size(size, size).
		Radius(size / 2).
		Background(design.ColorBrandAccentSoft()).
		Center().
		Shrink(0).
		Children(func() {
			ui.Text(c, initial).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(max(10, size*0.50)).
				FontWeight(600).
				TextColor(design.ColorBrandAccent())
		})
}

func shellCommentSubmitBtn(c *ui.Context, key string, enabled bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).
		Size(24, 24).
		Radius(12).
		Center().
		Shrink(0).
		FocusRing(false).
		Label("Send").
		Tooltip("Send (Enter)")
	if enabled {
		btn.Background(design.ColorBrandAccent()).
			Cursor(ui.CursorPointer).
			OnClick(onClick)
	} else {
		btn.Background(design.ColorSurfaceRecessedOnRaised()).
			Disabled(true)
	}
	iconCol := design.ColorBrandAccentForeground()
	if !enabled {
		iconCol = design.ColorMutedForeground()
	}
	btn.Children(func() {
		design.Icon(c, "arrow-up", 12.5, iconCol)
	})
}

func renderTopBarCommentsBtn(c *ui.Context, a *App, snap state.WorkspaceSnapshot, noteID string, btnR float32) {
	openCount := a.openCommentCountForNote(snap, noteID)
	if openCount > 0 {
		btn := ui.ButtonBase(c.Key("tb-doc-comments")).
			Label(fmt.Sprintf("Comments (%d)", openCount)).
			Tooltip("Comments").
			Height(26).
			Padding(0, 8).
			Radius(btnR).
			Row().
			Gap(4).
			AlignItems(ui.Center).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				a.ToggleCommentsDrawer()
			})
		a.tbCommentsBtnPressed = btn.Pressed()
		fg := design.ColorForeground()
		if a.commentsDrawerOpen {
			btn.Background(design.ColorBrandAccentSoft())
			fg = design.ColorBrandAccent()
		} else if btn.Hovered() {
			btn.Background(design.ColorWashHover())
		}
		btn.Children(func() {
			design.Icon(c, "message-square", 16, fg)
			ui.Text(c, strconv.Itoa(openCount)).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(11.5).
				FontWeight(600).
				TextColor(fg)
		})
		return
	}

	el := design.GhostButton("tb-doc-comments").
		Size(design.ButtonXs).
		Width(26).
		Height(26).
		Radius(btnR).
		Icon("message-square").
		Selected(a.commentsDrawerOpen).
		Tooltip("Comments").
		OnClick(func() {
			a.ToggleCommentsDrawer()
		}).
		Render(c)
	el.Label("Comments")
	a.tbCommentsBtnPressed = el.Pressed()
}
