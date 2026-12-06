package shell

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

// OpenHistory opens the right-docked 320pt Version History slide-over drawer for noteID.
func (a *App) OpenHistory(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	revs, err := ops.ListNoteRevisions(context.Background(), noteID)
	if err != nil {
		a.ToastError("Failed to load version history", err.Error())
		return
	}
	a.closeAllMenus()
	a.CloseCommentsDrawer()
	a.historyOpen = true
	a.historyFocusDrawer = true
	a.historyNoteID = noteID
	a.historyList = revs
	a.historySelectedID = ""
	a.historyDetail = nil
	if len(revs) > 0 {
		a.selectHistoryRevision(noteID, revs[0].ID)
	}
	a.st.Invalidate()
}

// HistoryOpen reports whether the Version History slide-over drawer is currently open.
func (a *App) HistoryOpen() bool { return a.historyOpen }

func (a *App) closeHistory() {
	if !a.historyOpen {
		return
	}
	a.historyOpen = false
	a.historyNoteID = ""
	a.historyList = nil
	a.historySelectedID = ""
	a.historyDetail = nil
	a.st.Invalidate()
}

func (a *App) exitHistoryPreview() {
	a.historySelectedID = ""
	a.historyDetail = nil
	a.st.Invalidate()
}

func (a *App) selectHistoryRevision(noteID, revID string) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" || revID == "" {
		return
	}
	detail, err := ops.GetNoteRevision(context.Background(), noteID, revID)
	if err != nil {
		a.ToastError("Failed to load version snapshot", err.Error())
		return
	}
	a.historySelectedID = revID
	a.historyDetail = detail
	a.historyPreviewVer++
	a.st.Invalidate()
}

func (a *App) restoreSelectedHistoryRevision() {
	ops := a.st.NoteOps()
	noteID := a.historyNoteID
	revID := a.historySelectedID
	if ops == nil || noteID == "" || revID == "" {
		return
	}
	restored, err := ops.RestoreNoteRevision(context.Background(), noteID, revID)
	if err != nil {
		a.ToastError("Failed to restore version", err.Error())
		return
	}
	// RestoreNoteRevision records the pre-restore note as the newest "before_restore" snapshot.
	var backupRevID string
	if revs, listErr := ops.ListNoteRevisions(context.Background(), noteID); listErr == nil {
		for _, r := range revs {
			if strings.EqualFold(strings.TrimSpace(r.Reason), "before_restore") {
				backupRevID = r.ID
				break
			}
		}
	}
	a.closeHistory()
	if a.activeNoteID == restored.ID {
		a.loadNoteDetailIntoEditor(restored)
		a.noteExtVer++
	}
	_ = a.st.Refresh(context.Background())
	if backupRevID != "" {
		targetNoteID := restored.ID
		undoRevID := backupRevID
		a.ToastUndo("Restored version", func() {
			reverted, undoErr := ops.RestoreNoteRevision(context.Background(), targetNoteID, undoRevID)
			if undoErr != nil {
				a.ToastError("Failed to undo restore", undoErr.Error())
				return
			}
			if a.activeNoteID == reverted.ID {
				a.loadNoteDetailIntoEditor(reverted)
				a.noteExtVer++
			}
			_ = a.st.Refresh(context.Background())
			a.st.Invalidate()
		})
	} else {
		a.ToastSuccess("Restored version", "")
	}
}

func revisionReasonLabel(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "sync_conflict":
		return "Sync conflict"
	case "before_restore", "pre_restore":
		return "Before restore"
	case "pre_delete":
		return "Before delete"
	case "manual":
		return "Manual"
	case "current":
		return "Current"
	default:
		return "Autosave"
	}
}

func isSyncConflictReason(reason string) bool {
	return strings.EqualFold(strings.TrimSpace(reason), "sync_conflict")
}

func revisionWordCountLabel(plainText, excerpt string) string {
	src := strings.TrimSpace(plainText)
	if src == "" {
		src = strings.TrimSpace(excerpt)
	}
	if src == "" {
		return "Empty"
	}
	n := countWords(src)
	if n == 1 {
		return "1 word"
	}
	return fmt.Sprintf("%d words", n)
}

// renderHistoryPreviewBanner renders the in-place read-only mode bar at the top of NoteView
// while a historical snapshot is being previewed.
func (a *App) renderHistoryPreviewBanner(c *ui.Context) {
	a.historyBannerPressed = false
	slot := ui.Box(c).Key("history-preview-banner-slot").FillWidth().Shrink(0)
	lastLabel := ui.Local(slot, "label", func() string { return "" })
	if a.historyOpen && a.historyDetail != nil {
		when := formatDateTime(a.historyDetail.CreatedAt)
		*lastLabel = fmt.Sprintf("Viewing %s · Read-only", when)
	}
	label := *lastLabel
	if label == "" {
		return
	}

	slot.Children(func() {
		banner := ui.Row(c).Key("history-preview-banner").
			FillWidth().
			Height(HistoryBannerH).
			Padding(0, HistoryDrawerW+20, 0, 16).
			Gap(10).
			AlignItems(ui.Center).
			Background(design.ColorMuted()).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorBorder()).
			Shrink(0)
		banner.Children(func() {
			design.Icon(c, "restore", 15, design.ColorMutedForeground())
			ui.Text(c, label).
				SingleLine().
				Grow(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(500).
				TextColor(design.ColorForeground())

			backEl := design.OutlineButton("history-banner-back").
				Size(design.ButtonSm).
				Label("Back to current").
				OnClick(func() { a.exitHistoryPreview() }).
				Render(c)

			restEl := design.PrimaryButton("history-banner-restore").
				Size(design.ButtonSm).
				Label("Restore this version").
			OnClick(func() { a.restoreSelectedHistoryRevision() }).
			Render(c)

			if backEl.Pressed() || restEl.Pressed() {
				a.historyBannerPressed = true
			}
		})
	})
}

// renderHistoryDrawer renders Mote's right-docked 320pt floating Version History panel
// grouping snapshots by day with in-place preview and one-click restore.
func (a *App) renderHistoryDrawer(c *ui.Context, _ state.WorkspaceSnapshot) {
	if !a.historyOpen {
		return
	}
	now := time.Now()

	ui.Overlay(c, func() {
		// Persistent docked right-side panel: never auto-closes when clicking/copying inside the
		// previewed document (explicitly dismissible via header × button or Esc).
		drawer := design.NewPopover("history-drawer").
			Width(HistoryDrawerW).
			Transition(design.TransitionDrawerRight()).
			Render(c, func(c *ui.Context) {
				// Header
				ui.Row(c).Key("history-hdr").
					FillWidth().
					Padding(14, 12, 10, 14).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder()).
					Shrink(0).
					Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "Version history").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(15).
								FontWeight(600).
								TextColor(design.ColorForeground())
							if len(a.historyList) > 0 {
								design.NewBadge(fmt.Sprintf("%d", len(a.historyList))).Render(c)
							}
						})
						design.GhostButton("history-close").
							Size(design.ButtonXs).
							Icon("x").
							Tooltip("Close version history (Esc)").
							OnClick(func() { a.closeHistory() }).
							Render(c).
							Label("Close")
					})

				// Snapshot timeline grouped by day
				if len(a.historyList) == 0 {
					ui.Column(c).Key("history-empty").
						FillWidth().
						Grow(1).
						Center().
						Padding(24).
						Gap(8).
						Children(func() {
							design.Icon(c, "restore", 26, design.ColorMutedForeground())
							ui.Text(c, "No saved versions yet").
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								FontWeight(500).
								TextColor(design.ColorForeground())
							ui.Text(c, "Snapshots are saved automatically as you edit so you can preview and restore them anytime.").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FixedLineHeight(18).
								TextColor(design.ColorMutedForeground())
						})
				} else {
					sc := ui.Scroll(c).Key("history-list").Grow(1).Shrink(1).MinHeight(0).FillWidth()
					design.ApplyScrollbar(sc, 0)
					sc.Children(func() {
						ui.Column(c).FillWidth().Padding(6, 6, 12, 6).Gap(2).Children(func() {
							lastDay := ""
							for _, rev := range a.historyList {
								r := rev
								dk := formatDayKey(r.CreatedAt)
								if dk != lastDay {
									lastDay = dk
									ui.Text(c, formatDayLabel(r.CreatedAt, now)).
										SingleLine().
										Padding(8, 8, 4, 8).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										FontWeight(500).
										TextColor(design.ColorMutedForeground())
								}

								selected := r.ID == a.historySelectedID
								row := ui.ButtonBase(c.Key("hist-row-"+r.ID)).
									Label(formatDateTime(r.CreatedAt)).
									FillWidth().
									Padding(8, 10).
									Radius(design.G.MenuRowR).
									Column().
									Gap(4).
									AlignItems(ui.Stretch).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										if !selected {
											a.selectHistoryRevision(a.historyNoteID, r.ID)
										}
									})
								if selected {
									row.Background(design.ColorAccent())
									if a.historyScrollToSelected {
										row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										a.historyScrollToSelected = false
									}
								} else if row.Hovered() {
									row.Background(design.ColorAccentHover())
								}

								row.Children(func() {
									ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
										weight := 400
										if selected {
											weight = 600
										}
										ui.Row(c).Gap(5).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
											ui.Text(c, formatHHMM(r.CreatedAt)).
												SingleLine().
												Shrink(0).
												Font(theme.UIFamily()).
												FontSize(design.TextSM).
												FontWeight(weight).
												TextColor(design.ColorForeground())
											ui.Text(c, "· "+revisionWordCountLabel(r.PlainText, r.Excerpt)).
												SingleLine().
												Shrink(1).
												Font(theme.UIFamily()).
												FontSize(11).
												TextColor(design.ColorMutedForeground())
										})
										if isSyncConflictReason(r.Reason) {
											badgeBg := theme.RGBF(245, 158, 11, 0.14)
											badgeFg := theme.Hex(0xb45309)
											badgeBd := theme.RGBF(245, 158, 11, 0.35)
											if theme.Dark() {
												badgeBg = theme.RGBF(245, 158, 11, 0.18)
												badgeFg = theme.Hex(0xfbbf24)
												badgeBd = theme.RGBF(245, 158, 11, 0.40)
											}
											ui.Row(c).Key("hist-conflict-badge-"+r.ID).
												Shrink(0).
												Padding(1, 6).
												Radius(design.RadiusPill).
												Background(badgeBg).
												Border(0.75, badgeBd).
												AlignItems(ui.Center).
												Gap(3).
												Children(func() {
													design.Icon(c, "triangle-alert", 10.5, badgeFg)
													ui.Text(c, revisionReasonLabel(r.Reason)).
														SingleLine().
														Font(theme.UIFamily()).
														FontSize(10.5).
														FontWeight(600).
														TextColor(badgeFg)
												})
										} else {
											design.NewBadge(revisionReasonLabel(r.Reason)).Render(c)
										}
									})
									ui.Text(c, noteDisplayTitle(r.Title, r.Excerpt)).
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorForeground())
									if ex := strings.TrimSpace(r.Excerpt); ex != "" {
										ui.Text(c, truncateRunes(ex, 40)).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											TextColor(design.ColorMutedForeground())
									}
								})
							}
						})
					})
				}

				// Subtle status footer only when no snapshot is selected (avoids duplicating the preview
				// banner's "Back to current" / "Restore this version" buttons).
				design.Disclosure(c, "history-footer-disclosure", len(a.historyList) > 0 && a.historyDetail == nil, func() {
					ui.Row(c).Key("history-footer").
						FillWidth().
						Padding(10, 14).
						AlignItems(ui.Center).
						BorderWidth(1, 0, 0, 0).
						BorderColor(design.ColorBorder()).
						Shrink(0).
						Children(func() {
							ui.Text(c, "Select a snapshot above to preview or restore.").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground())
						})
				})
			})

		drawer.Absolute().
			Top(HeaderH + 8).
			Right(8).
			Bottom(8).
			Clip().
			Focusable().
			FocusRing(false)
		if a.historyFocusDrawer {
			drawer.Focus()
			a.historyFocusDrawer = false
		}
		// Scope ↑/↓ strictly to the focused drawer so live note editing after "Back to current" is never hijacked.
		stepUp := drawer.Shortcut(0, ui.KeyUp)
		stepDown := drawer.Shortcut(0, ui.KeyDown)
		if (stepUp || stepDown) && len(a.historyList) > 0 {
			curIdx := -1
			for i, rev := range a.historyList {
				if rev.ID == a.historySelectedID {
					curIdx = i
					break
				}
			}
			nextIdx := 0
			if curIdx < 0 {
				if stepUp {
					nextIdx = len(a.historyList) - 1
				}
			} else if stepDown {
				nextIdx = min(len(a.historyList)-1, curIdx+1)
			} else {
				nextIdx = max(0, curIdx-1)
			}
			if nextIdx >= 0 && nextIdx < len(a.historyList) && a.historyList[nextIdx].ID != a.historySelectedID {
				a.historyScrollToSelected = true
				a.selectHistoryRevision(a.historyNoteID, a.historyList[nextIdx].ID)
			}
		}
	})
}
