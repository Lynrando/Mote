package shell

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	uieditor "github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// OpenRevisions opens the Revision History Diff modal for noteID.
func (a *App) OpenRevisions(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	revs, err := ops.ListNoteRevisions(context.Background(), noteID)
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "加载版本历史失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.revisionsNoteID = noteID
	a.revisionsList = revs
	a.revisionsSelectedID = ""
	a.revisionsDetail = nil
	a.revisionsDiff = nil
	a.revisionsPreviewFull = false
	a.revisionsOpen = true

	if len(revs) > 0 {
		a.selectRevision(noteID, revs[0].ID)
	}
	a.st.Invalidate()
}

// RevisionsOpen reports whether the Revision History Diff modal is currently open.
func (a *App) RevisionsOpen() bool { return a.revisionsOpen }

func (a *App) selectRevision(noteID, revID string) {
	ops := a.st.NoteOps()
	if ops == nil || revID == "" {
		return
	}
	detail, err := ops.GetNoteRevision(context.Background(), noteID, revID)
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "读取版本快照失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.revisionsSelectedID = revID
	a.revisionsDetail = detail

	oldText := revisionComparableText(detail.Title, detail.ContentJSON, detail.PlainText)
	var curText string
	if _, active := a.currentActiveNote(); active != nil && active.ID == noteID {
		curJSON := active.ContentJSON
		if a.noteEditor != nil {
			curJSON = a.noteEditor.GetDocumentJSON()
		}
		curText = revisionComparableText(a.noteTitle, curJSON, active.PlainText)
	} else if curNote, err := ops.GetNote(context.Background(), noteID); err == nil && curNote != nil {
		curText = revisionComparableText(curNote.Title, curNote.ContentJSON, curNote.PlainText)
	}

	a.revisionsDiff = &uieditor.DiffState{
		Old:             uieditor.NewBuffer(oldText),
		New:             uieditor.NewBuffer(curText),
		Layout:          a.revisionsDiffLayout,
		Indicators:      uieditor.DiffClassic,
		ExpandUnchanged: true,
		Wrap:            true,
	}
}

func revisionComparableText(title string, contentJSON []byte, plainFallback string) string {
	body := strings.TrimSpace(tiptap.DocToMarkdown(contentJSON))
	if body == "" {
		body = strings.TrimSpace(plainFallback)
	}
	t := strings.TrimSpace(title)
	if t == "" {
		t = "无标题"
	}
	if body == "" {
		return "# " + t + "\n"
	}
	return "# " + t + "\n\n" + body + "\n"
}

func revisionReasonLabel(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "before_restore":
		return "恢复前备份"
	case "manual":
		return "手动快照"
	default:
		return "自动快照"
	}
}

func (a *App) restoreSelectedRevision() {
	ops := a.st.NoteOps()
	if ops == nil || a.revisionsNoteID == "" || a.revisionsSelectedID == "" {
		return
	}
	restored, err := ops.RestoreNoteRevision(context.Background(), a.revisionsNoteID, a.revisionsSelectedID)
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "恢复版本失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.revisionsOpen = false
	if a.activeNoteID == restored.ID {
		a.loadNoteDetailIntoEditor(restored)
		a.noteExtVer++
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{
		Title:       "已恢复历史版本",
		Description: "恢复前的版本已自动保存为「恢复前备份」。",
		Type:        feedback.ToastSuccess,
	})
}

func (a *App) renderRevisionsModal(c *ui.Context, pal theme.Palette, _ state.WorkspaceSnapshot) {
	if !a.revisionsOpen {
		return
	}
	feedback.Modal(c.Key("revisions-modal"), &a.revisionsOpen, feedback.ModalProps{
		Title:    "版本历史",
		Width:    920,
		NoFooter: true,
	}, func() {
		if len(a.revisionsList) == 0 {
			display.Empty(c.Key("revisions-empty"), display.EmptyProps{
				Icon:        lucide.History(),
				Title:       "暂无历史版本",
				Description: "编辑文档时系统会自动定时生成快照，您随时可以在此对比差异并一键恢复。",
			})
			return
		}

		ui.Row(c).Key("revisions-body").FillWidth().Height(500).Gap(14).AlignItems(ui.Stretch).Children(func() {
			// Left timeline sidebar
			ui.Column(c).Key("rev-timeline").
				Width(244).
				Shrink(0).
				FillHeight().
				Radius(10).
				Background(pal.BgSubtle).
				Border(0.5, pal.Border).
				Padding(8).
				Gap(6).
				Children(func() {
					ui.Text(c, fmt.Sprintf("共 %d 个快照", len(a.revisionsList))).FontSize(11.5).FontWeight(600).TextColor(pal.TextTertiary).PaddingX(4)
					ui.Scroll(c).Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
						ui.Column(c).FillWidth().Gap(4).Children(func() {
							for _, rev := range a.revisionsList {
								r := rev
								selected := r.ID == a.revisionsSelectedID
								row := ui.ButtonBase(c.Key("rev-item-"+r.ID)).
									Label(formatDateTime(r.CreatedAt)).
									FillWidth().
									Padding(8, 10).
									Radius(8).
									Column().
									Gap(3).
									Cursor(ui.CursorPointer)
								if selected {
									row.Background(pal.PrimarySoft).Border(0.75, pal.Primary)
								} else if row.Hovered() {
									row.Background(pal.BgHover)
								} else {
									row.Background(pal.BgContainer).Border(0.5, pal.BorderSubtle)
								}
								row.Children(func() {
									ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(4).Children(func() {
										ui.Text(c, formatDateTime(r.CreatedAt)).FontSize(12).FontWeight(600).TextColor(pal.Text).SingleLine()
										tagColor := display.TagColor("")
										if r.Reason == "before_restore" {
											tagColor = display.TagWarning
										}
										display.Tag(c, revisionReasonLabel(r.Reason), display.TagProps{
											Variant: display.TagFilled,
											Color:   tagColor,
											Size:    lobetheme.Small,
										})
									})
									ui.Text(c, noteDisplayTitle(r.Title, r.Excerpt)).FontSize(12).TextColor(pal.TextSecondary).SingleLine()
									if strings.TrimSpace(r.Excerpt) != "" {
										ui.Text(c, truncateRunes(r.Excerpt, 34)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
									}
								})
								if row.Clicked() && !selected {
									a.selectRevision(a.revisionsNoteID, r.ID)
								}
							}
						})
					})
				})

			// Right diff / full-snapshot viewer
			ui.Column(c).Key("rev-detail-pane").
				Grow(1).
				Shrink(1).
				MinWidth(0).
				FillHeight().
				Gap(10).
				Children(func() {
					// Mode bar + Restore button
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							viewIdx := 0
							if a.revisionsPreviewFull {
								viewIdx = 1
							}
							nextView := viewIdx
							action.Segmented(c.Key("rev-view-mode"), &nextView, []string{"对比当前版本 (Diff)", "完整快照预览"}, action.SegmentedProps{
								Size: lobetheme.Small,
							})
							if nextView != viewIdx {
								a.revisionsPreviewFull = nextView == 1
							}

							if !a.revisionsPreviewFull && a.revisionsDiff != nil {
								layoutIdx := 0
								if a.revisionsDiffLayout == uieditor.DiffUnified {
									layoutIdx = 1
								}
								nextLayout := layoutIdx
								action.Segmented(c.Key("rev-diff-layout"), &nextLayout, []string{"分栏对比", "合并对比"}, action.SegmentedProps{
									Size: lobetheme.Small,
								})
								if nextLayout != layoutIdx {
									if nextLayout == 1 {
										a.revisionsDiffLayout = uieditor.DiffUnified
									} else {
										a.revisionsDiffLayout = uieditor.DiffSplit
									}
									a.revisionsDiff.Layout = a.revisionsDiffLayout
								}
							}
						})

						if action.Button(c.Key("rev-restore-btn"), "恢复此版本", action.ButtonProps{
							Variant: action.Primary,
							Size:    lobetheme.Small,
						}).Clicked() {
							a.restoreSelectedRevision()
						}
					})

					// Diff or Snapshot viewport
					viewerBox := ui.Box(c).Key("rev-viewer-box").
						FillWidth().
						Grow(1).
						Shrink(1).
						MinHeight(0).
						Radius(10).
						Background(pal.BgContainer).
						Border(0.75, pal.Border).
						Clip()
					viewerBox.Children(func() {
						if a.revisionsDetail == nil {
							ui.Row(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
								ui.Text(c, "请选择左侧历史快照").FontSize(13).TextColor(pal.TextTertiary)
							})
							return
						}
						if !a.revisionsPreviewFull && a.revisionsDiff != nil {
							// Directly reuse mygo/ui/editor.DiffView!
							uieditor.DiffView(c.Key("rev-diffview-"+a.revisionsSelectedID), a.revisionsDiff).Fill()
							return
						}
						ui.Scroll(c).Fill().Padding(16).Children(func() {
							ui.Column(c).FillWidth().Gap(10).Children(func() {
								ui.Text(c, noteDisplayTitle(a.revisionsDetail.Title, a.revisionsDetail.Excerpt)).
									FontSize(20).FontWeight(600).TextColor(pal.Text)
								body := strings.TrimSpace(tiptap.DocToMarkdown(a.revisionsDetail.ContentJSON))
								if body == "" {
									body = strings.TrimSpace(a.revisionsDetail.PlainText)
								}
								if body == "" {
									body = "（空白快照）"
								}
								ui.Text(c, body).FontSize(13.5).LineHeight(1.6).TextColor(pal.TextSecondary)
							})
						})
					})
				})
		})
	})
}
