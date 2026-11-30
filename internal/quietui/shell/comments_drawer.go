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
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

// CommentsDrawerW matches Quiet.md's 320pt right-side slide-over drawer width (same as HistoryDrawerW).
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
	a.mu.Lock()
	if a.activeNoteID == id {
		a.activeNoteComments = threads
		a.activeNoteCommentsID = id
	}
	if cs := a.colState(); cs != nil && cs.peekNoteID == id {
		a.peekNoteComments = threads
		a.peekNoteCommentsID = id
	}
	a.mu.Unlock()
}

func (a *App) commentsForNote(noteID string) []model.CommentThread {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return nil
	}
	a.mu.Lock()
	if a.activeNoteCommentsID == id {
		cp := cloneCommentThreads(a.activeNoteComments)
		a.mu.Unlock()
		return cp
	}
	if a.peekNoteCommentsID == id {
		cp := cloneCommentThreads(a.peekNoteComments)
		a.mu.Unlock()
		return cp
	}
	a.mu.Unlock()

	a.reloadNoteComments(id)

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeNoteCommentsID == id {
		return cloneCommentThreads(a.activeNoteComments)
	}
	if a.peekNoteCommentsID == id {
		return cloneCommentThreads(a.peekNoteComments)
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
			if th.IsOpen() {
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
		a.flushActiveNote()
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

func shellCommentComposerHeight(draft string, baseH, lineH float32, maxLines int, wrapW, fontSize float32) float32 {
	lines := strings.Count(draft, "\n") + 1
	if wrapW > 24 && strings.TrimSpace(draft) != "" {
		if tl := ui.ShapeText(draft, ui.Font{Family: theme.UIFamily(), Size: fontSize}, wrapW); tl != nil {
			if n := len(tl.Lines()); n > lines {
				lines = n
			}
		}
	}
	lines = max(1, min(maxLines, lines))
	return baseH + float32(lines-1)*lineH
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
		if th.Scope == model.CommentScopePage && th.IsOpen() {
			openPageThreads = append(openPageThreads, th)
		}
	}
	composerOpen := a.pageCommentComposerOpen && a.pageCommentNoteID == noteID
	// Show inline tags on regular notes and Collection Side-Peek records.
	showTags := (a.route == RouteNote && a.activeNoteID == noteID) || (a.colState().peekNoteID == noteID)

	ui.Column(c).Key("page-comments-sec-" + noteID).
		FillWidth().
		Padding(4, 0, 2, 0).
		Gap(6).
		Children(func() {
			// 1. Unified single-row header strip: inline #tag pills + "+ Tag"/"Add tag" + "Add comment" (0pt extra height).
			// Swaps cleanly with the inline comment composer while composing so header height stays compact.
			if !composerOpen {
				ui.Row(c).Key("page-comment-ctrl-row-" + noteID).
					FillWidth().
					Gap(6).
					Wrap().
					AlignItems(ui.Center).
					Children(func() {
						if showTags {
							a.renderNoteTagsInlineItems(c, snap, noteID, tags, headerHovered)
						}

						addBtn := ui.ButtonBase(c.Key("page-add-comment-" + noteID)).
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
							OnClick(func() {
								a.closeNoteTagEditor()
								a.pageCommentComposerOpen = true
								a.pageCommentNoteID = noteID
								a.pageCommentDraft = ""
								a.pageCommentFocus = true
								a.st.Invalidate()
							})

						btnHovered := addBtn.Hovered()
						fg := design.Alpha(design.ColorMutedForeground(), 0.0)
						if btnHovered {
							addBtn.Background(design.ColorWashHover())
							fg = design.ColorForeground()
						} else if headerHovered || len(openPageThreads) > 0 {
							fg = design.ColorMutedForeground()
						}

						addBtn.Children(func() {
							design.Icon(c, "message-square", 12.5, fg)
							ui.Text(c, "Add comment").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(12).
								FontWeight(500).
								TextColor(fg)
						})
					})
			}

			// 2. Inline page comment composer when open (auto-dismisses when empty on blur / outside click)
			if composerOpen {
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

				hasDraft := strings.TrimSpace(a.pageCommentDraft) != ""
				var focusLeft bool
				pageComposerH := shellCommentComposerHeight(a.pageCommentDraft, 22, 19, 5, 520, 13.5)
				composerRow := ui.Row(c).Key("page-comment-composer-" + noteID).
					FillWidth().
					Padding(8, 10).
					Radius(8).
					Background(design.ColorSurfaceSubtle()).
					Border(1, design.ColorBorder()).
					Gap(8).
					AlignItems(ui.End).
					Transition(design.WithMotion(c, design.TransitionCollapse()))
				composerRow.Children(func() {
					shellAuthorAvatar(c, "You", 22)
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						ta := ui.TextAreaBase(c.Key("page-comment-input-"+noteID), &a.pageCommentDraft).
							FillWidth().
							Height(pageComposerH).
							Font(theme.UIFamily()).
							FontSize(13.5).
							FixedLineHeight(19).
							TextColor(design.ColorForeground()).
							Placeholder("Add a comment…").
							PlaceholderColor(design.ColorPlaceholder()).
							CaretColor(theme.Caret()).
							SelectionColor(theme.Selection()).
							FocusRing(false).
							Label("Add a page comment").
							OnTextKey(func(k ui.TextKey) bool {
								if k.Key == ui.KeyEscape {
									closePageComposer()
									return true
								}
								if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
									a.pageCommentDraft = k.Text()
									submitPageComment()
									return true
								}
								return false
							})
						if a.pageCommentFocus {
							ta.Focus()
							a.pageCommentFocus = false
						}
						if ta.FocusLeft() {
							focusLeft = true
						}
					})

					if hasDraft {
						design.GhostButton("page-comment-cancel-" + noteID).
							Size(design.ButtonXs).
							Label("Cancel").
							OnClick(closePageComposer).
							Render(c)
					}

					shellCommentSubmitBtn(c, "page-comment-submit-"+noteID, hasDraft, submitPageComment)
				})
				if !hasDraft && (focusLeft || composerRow.PressedOutside()) {
					closePageComposer()
				}
			}

			// 3. Compact Notion page discussion rows for open page-level comment threads
			if len(openPageThreads) > 0 {
				ui.Column(c).Key("page-comment-list-" + noteID).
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

	rowCard := ui.Column(c).Key("page-thread-" + th.ID).
		FillWidth().
		Padding(6, 8).
		Radius(8).
		Gap(6).
		Transition(design.WithMotion(c, design.TransitionColors()))
	hovered := rowCard.Hovered()
	if hovered || replyOpen {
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
				ui.Text(c, first.Body).
					Font(theme.UIFamily()).
					FontSize(13.5).
					FixedLineHeight(19).
					TextColor(design.ColorForeground())

				if len(th.Messages) > 1 {
					ui.Column(c).FillWidth().Padding(4, 0, 0, 10).Gap(4).BorderWidth(0, 0, 0, 1.5).BorderColor(design.ColorBorder()).Children(func() {
						for _, rep := range th.Messages[1:] {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Start).Children(func() {
								ui.Text(c, shellAuthorName(rep.Author)+":").
									SingleLine().
									Shrink(0).
									Font(theme.UIFamily()).
									FontSize(12).
									FontWeight(600).
									TextColor(design.ColorMutedForeground())
								ui.Text(c, rep.Body).
									Grow(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(12.5).
									FixedLineHeight(18).
									TextColor(design.ColorForeground())
							})
						}
					})
				}
			})

			ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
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

				design.GhostButton("page-thread-resolve-" + th.ID).
					Size(design.ButtonXs).
					Icon("check").
					Tooltip("Resolve").
					OnClick(func() {
						_, _ = a.resolveCommentThread(th.ID, true)
					}).
					Render(c).
					Label("Resolve")
			})
		})

		if replyOpen {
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
			hasReplyDraft := strings.TrimSpace(a.pageReplyDraft) != ""
			var replyFocusLeft bool
			pageReplyH := shellCommentComposerHeight(a.pageReplyDraft, 22, 18, 5, 500, 13)
			replyRow := ui.Row(c).Key("page-thread-reply-box-" + th.ID).
				FillWidth().
				Padding(4, 4, 2, 30).
				Gap(6).
				AlignItems(ui.End).
				Transition(design.WithMotion(c, design.TransitionCollapse()))
			replyRow.Children(func() {
				ui.Box(c).Grow(1).MinWidth(0).Children(func() {
					ta := ui.TextAreaBase(c.Key("page-thread-reply-input-"+th.ID), &a.pageReplyDraft).
						FillWidth().
						Height(pageReplyH).
						Font(theme.UIFamily()).
						FontSize(13).
						FixedLineHeight(18).
						TextColor(design.ColorForeground()).
						Placeholder("Reply…").
						PlaceholderColor(design.ColorPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false).
						Label("Reply").
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								closeReply()
								return true
							}
							if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
								a.pageReplyDraft = k.Text()
								submitReply()
								return true
							}
							return false
						})
					if a.pageReplyFocus {
						ta.Focus()
						a.pageReplyFocus = false
					}
					if ta.FocusLeft() {
						replyFocusLeft = true
					}
				})
				shellCommentSubmitBtn(c, "page-thread-reply-submit-"+th.ID, hasReplyDraft, submitReply)
			})
			if !hasReplyDraft && (replyFocusLeft || replyRow.PressedOutside()) {
				closeReply()
			}
		}
	})
}

// --- Right-Side 320pt Comments Drawer ---

func (a *App) renderCommentsDrawer(c *ui.Context, _ state.WorkspaceSnapshot, target state.NavTarget) {
	if !a.commentsDrawerOpen || a.route != RouteNote || strings.TrimSpace(target.ID) == "" {
		return
	}
	noteID := target.ID
	allThreads := a.commentsForNote(noteID)

	var openThreads, resolvedThreads []model.CommentThread
	for _, th := range allThreads {
		if th.DeletedAt != nil {
			continue
		}
		if th.Resolved {
			resolvedThreads = append(resolvedThreads, th)
		} else {
			openThreads = append(openThreads, th)
		}
	}

	activeTab := a.CommentsDrawerTab()
	visibleThreads := openThreads
	if activeTab == "resolved" {
		visibleThreads = resolvedThreads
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
				// 1. Header: "Comments" + segmented Open (N) / Resolved (M) + × close
				ui.Column(c).Key("comments-drawer-hdr").
					FillWidth().
					Padding(12, 12, 10, 14).
					Gap(10).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder()).
					Shrink(0).
					Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								design.Icon(c, "message-square", 15, design.ColorForeground())
								ui.Text(c, "Comments").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(15).
									FontWeight(600).
									TextColor(design.ColorForeground())
							})
							design.GhostButton("comments-drawer-close").
								Size(design.ButtonXs).
								Icon("x").
								Tooltip("Close comments (Esc)").
								OnClick(func() { a.CloseCommentsDrawer() }).
								Render(c).
								Label("Close")
						})

						// Segmented Open (N) / Resolved (M) switcher
						ui.Row(c).Key("comments-drawer-tabs").
							FillWidth().
							Height(28).
							Padding(2).
							Radius(7).
							Background(design.ColorMuted()).
							Gap(2).
							Children(func() {
								renderSegTab := func(key, label string, active bool, onClick func()) {
									btn := ui.ButtonBase(c.Key(key)).
										Label(label).
										Grow(1).
										Basis(0).
										FillHeight().
										Radius(5).
										Center().
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(onClick)
									fg := design.ColorMutedForeground()
									weight := 500
									if active {
										fg = design.ColorForeground()
										weight = 600
									} else if btn.Hovered() {
										fg = design.ColorForeground()
									}
									btn.Children(func() {
										if active {
											pill := ui.Box(c).Key("comments-drawer-tab-pill").
												Absolute().Top(0).Right(0).Bottom(0).Left(0).
												ZIndex(-1).
												Radius(5).
												PassThrough().
												Background(design.ColorBackground()).
												Transition(design.WithMotion(c, design.TransitionMatchedIndicator("comments-drawer-tabs")))
											design.ApplyShadows(pill, design.ShadowPopover()[:min(1, len(design.ShadowPopover()))])
										}
										ui.Text(c, label).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(12).
											FontWeight(weight).
											TextColor(fg)
									})
								}
								renderSegTab("comments-tab-open", fmt.Sprintf("Open (%d)", len(openThreads)), activeTab == "open", func() {
									a.SetCommentsDrawerTab("open")
								})
								renderSegTab("comments-tab-resolved", fmt.Sprintf("Resolved (%d)", len(resolvedThreads)), activeTab == "resolved", func() {
									a.SetCommentsDrawerTab("resolved")
								})
							})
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
						a.commentsDrawerTab = "open"
					}
				}
				drawerAddH := shellCommentComposerHeight(a.drawerNewCommentDraft, 22, 18, 5, CommentsDrawerW-64, 13)
				ui.Row(c).Key("comments-drawer-quick-add").
					FillWidth().
					Padding(10, 12).
					Gap(8).
					AlignItems(ui.End).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder()).
					Shrink(0).
					Children(func() {
						ui.Box(c).Grow(1).MinWidth(0).Children(func() {
							ui.TextAreaBase(c.Key("comments-drawer-add-input"), &a.drawerNewCommentDraft).
								FillWidth().
								Height(drawerAddH).
								Font(theme.UIFamily()).
								FontSize(13).
								FixedLineHeight(18).
								TextColor(design.ColorForeground()).
								Placeholder("Add a page comment…").
								PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								Label("Add a page comment…").
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										a.CloseCommentsDrawer()
										return true
									}
									if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
										a.drawerNewCommentDraft = k.Text()
										submitDrawerPageComment()
										return true
									}
									return false
								})
						})
						shellCommentSubmitBtn(c, "comments-drawer-add-submit", strings.TrimSpace(a.drawerNewCommentDraft) != "", submitDrawerPageComment)
					})

				// 3. Scrollable list of threads matching active tab
				if len(visibleThreads) == 0 {
					emptyTitle := "No open comments"
					emptyDesc := "Select any text in the document and press ⌘⇧M to start an inline discussion."
					if activeTab == "resolved" {
						emptyTitle = "No resolved comments"
						emptyDesc = "Resolved discussion threads appear here so you can review or reopen them anytime."
					}
					ui.Column(c).Key("comments-drawer-empty").
						FillWidth().
						Grow(1).
						Center().
						Padding(24).
						Gap(8).
						Children(func() {
							design.Icon(c, "message-square", 26, design.ColorMutedForeground())
							ui.Text(c, emptyTitle).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								FontWeight(500).
								TextColor(design.ColorForeground())
							ui.Text(c, emptyDesc).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FixedLineHeight(18).
								TextColor(design.ColorMutedForeground())
						})
				} else {
					sc := ui.Scroll(c).Key("comments-drawer-list").Grow(1).Shrink(1).MinHeight(0).FillWidth()
					design.ApplyScrollbar(sc, 0)
					sc.Children(func() {
						ui.Column(c).FillWidth().Padding(8, 8, 14, 8).Gap(8).Children(func() {
							for _, th := range visibleThreads {
								a.renderDrawerThreadCard(c, th, activeTab == "resolved")
							}
						})
					})
				}
			})

		drawer.Absolute().
			Top(HeaderH + 8).
			Right(8).
			Bottom(8).
			Clip()
	})
}

func (a *App) renderDrawerThreadCard(c *ui.Context, th model.CommentThread, isResolvedTab bool) {
	isSelected := a.activeCommentThreadID == th.ID
	card := ui.Column(c).Key("drawer-thread-" + th.ID).
		FillWidth().
		Padding(10).
		Radius(9).
		Gap(8).
		Background(design.ColorSurfaceSubtle()).
		Border(1, design.ColorBorder()).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if isSelected {
		card.Border(1, theme.Hex(0xEAB308))
	}

	card.Children(func() {
		// Card top bar: click-to-jump scope badge + Resolve / Reopen + Delete
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
			scopeLabel := "Page comment"
			switch th.Scope {
			case model.CommentScopeInline:
				scopeLabel = "Inline thread"
			case model.CommentScopeBlock:
				scopeLabel = "Block comment"
			}
			jumpBtn := ui.ButtonBase(c.Key("drawer-jump-" + th.ID)).
				Label("Jump to " + scopeLabel).
				Height(22).
				Padding(0, 6).
				Radius(5).
				Row().
				Gap(4).
				AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					a.focusCommentThreadInEditor(th)
				})
			if jumpBtn.Hovered() {
				jumpBtn.Background(design.ColorWashHover())
			}
			jumpBtn.Children(func() {
				ui.Text(c, scopeLabel).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(11).
					FontWeight(600).
					TextColor(design.ColorMutedForeground())
			})

			ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
				if isResolvedTab {
					design.GhostButton("drawer-reopen-" + th.ID).
						Size(design.ButtonXs).
						Icon("restore").
						Label("Reopen").
						Tooltip("Reopen thread").
						OnClick(func() {
							_, _ = a.resolveCommentThread(th.ID, false)
						}).
						Render(c)
				} else {
					design.GhostButton("drawer-resolve-" + th.ID).
						Size(design.ButtonXs).
						Icon("check").
						Label("Resolve").
						Tooltip("Resolve thread").
						OnClick(func() {
							_, _ = a.resolveCommentThread(th.ID, true)
						}).
						Render(c)
				}
				design.GhostButton("drawer-del-" + th.ID).
					Size(design.ButtonXs).
					Icon("bin").
					Tooltip("Delete thread").
					OnClick(func() {
						_ = a.deleteCommentItem(th.ID)
					}).
					Render(c).
					Label("Delete thread")
			})
		})

		// Quoted text snippet (click also scrolls editor to anchored block)
		if strings.TrimSpace(th.QuoteText) != "" {
			qBtn := ui.ButtonBase(c.Key("drawer-quote-" + th.ID)).
				Label(truncateRunes(th.QuoteText, 80)).
				FillWidth().
				Padding(4, 6).
				Radius(5).
				Row().
				Gap(8).
				AlignItems(ui.Stretch).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					a.focusCommentThreadInEditor(th)
				})
			if qBtn.Hovered() {
				qBtn.Background(design.ColorWashHover())
			}
			qBtn.Children(func() {
				ui.Box(c).Width(2.5).Radius(1.25).Shrink(0).Background(theme.Hex(0xEAB308))
				ui.Text(c, truncateRunes(th.QuoteText, 80)).
					MaxLines(2).
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(12).
					FixedLineHeight(17).
					TextColor(design.ColorMutedForeground())
			})
		}

		// Messages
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
							if mHover || a.drawerEditMsgID == m.ID {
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
								if !isRoot {
									design.GhostButton("drawer-msg-del-" + m.ID).
										Size(design.ButtonXs).
										Icon("bin").
										Tooltip("Delete reply").
										OnClick(func() {
											_ = a.deleteCommentItem(m.ID)
										}).
										Render(c).
										Label("Delete reply")
								}
							}
						})
					})

					if a.drawerEditMsgID == m.ID {
						editBox := ui.Column(c).Key("drawer-msg-edit-box-"+m.ID).FillWidth().Padding(2, 0, 0, 26).Gap(4)
						var editBlur bool
						editH := max(float32(40), shellCommentComposerHeight(a.drawerEditMsgDraft, 28, 17, 6, CommentsDrawerW-92, 12.5))
						editBox.Children(func() {
							ta := ui.TextAreaBase(c.Key("drawer-msg-edit-ta-"+m.ID), &a.drawerEditMsgDraft).
								FillWidth().
								Height(editH).
								Padding(4, 6).
								Radius(5).
								Background(design.ColorField()).
								Border(1, design.ColorRing()).
								Font(theme.UIFamily()).
								FontSize(12.5).
								FixedLineHeight(17).
								TextColor(design.ColorForeground()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								Label("Edit comment").
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										a.drawerEditMsgID = ""
										a.drawerEditMsgDraft = ""
										a.st.Invalidate()
										return true
									}
									if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
										a.drawerEditMsgDraft = k.Text()
										if strings.TrimSpace(a.drawerEditMsgDraft) != "" {
											_, _ = a.editCommentMessage(m.ID, a.drawerEditMsgDraft)
											a.drawerEditMsgID = ""
											a.drawerEditMsgDraft = ""
										}
										return true
									}
									return false
								})
							if a.drawerEditMsgFocus {
								ta.Focus()
								a.drawerEditMsgFocus = false
							}
							if ta.FocusLeft() {
								editBlur = true
							}
							ui.Row(c).FillWidth().Justify(ui.End).Gap(4).Children(func() {
								design.GhostButton("drawer-msg-cancel-" + m.ID).Size(design.ButtonXs).Label("Cancel").OnClick(func() {
									a.drawerEditMsgID = ""
									a.drawerEditMsgDraft = ""
									a.st.Invalidate()
								}).Render(c)
								design.PrimaryButton("drawer-msg-save-" + m.ID).Size(design.ButtonXs).Label("Save").OnClick(func() {
									if strings.TrimSpace(a.drawerEditMsgDraft) != "" {
										_, _ = a.editCommentMessage(m.ID, a.drawerEditMsgDraft)
										a.drawerEditMsgID = ""
										a.drawerEditMsgDraft = ""
									}
								}).Render(c)
							})
						})
						// Preserve modified comment edits on accidental outside click; only auto-dismiss if unchanged.
						unchanged := strings.TrimSpace(a.drawerEditMsgDraft) == strings.TrimSpace(m.Body)
						if unchanged && (editBox.PressedOutside() || editBlur) {
							a.drawerEditMsgID = ""
							a.drawerEditMsgDraft = ""
							a.st.Invalidate()
						}
					} else {
						bodyBtn := ui.ButtonBase(c.Key("drawer-msg-body-" + m.ID)).
							Label(truncateRunes(m.Body, 80)).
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
							ui.Text(c, m.Body).
								Grow(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(13).
								FixedLineHeight(18).
								TextColor(design.ColorForeground())
						})
					}
				})
			}
		})

		// Reply input row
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
		replyH := shellCommentComposerHeight(*draftPtr, 20, 17, 5, CommentsDrawerW-86, 12.5)
		ui.Row(c).Key("drawer-reply-row-" + th.ID).
			FillWidth().
			Padding(6, 0, 0, 0).
			Gap(6).
			AlignItems(ui.End).
			BorderWidth(0.5, 0, 0, 0).
			BorderColor(design.ColorBorder()).
			Children(func() {
				ui.Box(c).Grow(1).MinWidth(0).Children(func() {
					ui.TextAreaBase(c.Key("drawer-reply-input-"+th.ID), draftPtr).
						FillWidth().
						Height(replyH).
						Font(theme.UIFamily()).
						FontSize(12.5).
						FixedLineHeight(17).
						TextColor(design.ColorForeground()).
						Placeholder("Reply…").
						PlaceholderColor(design.ColorPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false).
						Label("Reply…").
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								a.CloseCommentsDrawer()
								return true
							}
							if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
								*draftPtr = k.Text()
								submitReply()
								return true
							}
							return false
						})
				})
				shellCommentSubmitBtn(c, "drawer-reply-submit-"+th.ID, strings.TrimSpace(*draftPtr) != "", submitReply)
			})
	})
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
		btn.Background(design.ColorMuted()).
			Disabled(true)
	}
	iconCol := ui.RGB(255, 255, 255)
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
			OnClick(func() {
				a.ToggleCommentsDrawer()
			})
		a.tbCommentsBtnPressed = btn.Pressed()
		fg := design.ColorMutedForeground()
		if a.commentsDrawerOpen {
			btn.Background(design.ColorBrandAccentSoft())
			fg = design.ColorBrandAccent()
		} else if btn.Hovered() {
			btn.Background(design.ColorWashHover())
			fg = design.ColorForeground()
		}
		btn.Children(func() {
			design.Icon(c, "message-square", 13.5, fg)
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
