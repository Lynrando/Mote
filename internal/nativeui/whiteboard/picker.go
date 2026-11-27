package whiteboard

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// pickerState tracks NoteCardPickerModal search query, multi-select checkboxes, and optional drop target.
type pickerState struct {
	open      bool
	query     string
	selected  map[string]bool
	preferred *Point
}

// openNotePickerAt opens NoteCardPickerModal, optionally anchoring new cards near worldPt.
func (cv *Canvas) openNotePickerAt(worldPt *Point) {
	cv.closeContextMenu()
	cv.commitInlineEdit()
	cv.picker.open = true
	cv.picker.query = ""
	cv.picker.selected = make(map[string]bool)
	if worldPt != nil {
		pt := *worldPt
		cv.picker.preferred = &pt
	} else {
		cv.picker.preferred = nil
	}
	if cv.deps.Invalidate != nil {
		cv.deps.Invalidate()
	}
}

// renderNoteCardPickerModal renders the upgraded NoteCardPickerModal using lobe-mygo feedback.Modal:
//   - real-time search filtering across title / folder path / excerpt / tags
//   - "已附加" badge for notes already on the whiteboard
//   - multi-select checkboxes for batch grid attachment
//   - one-click "+ 新建笔记并附加到白板" using current search query
func (cv *Canvas) renderNoteCardPickerModal(c *ui.Context, pal theme.Palette) {
	if !cv.picker.open {
		return
	}
	if cv.picker.selected == nil {
		cv.picker.selected = make(map[string]bool)
	}

	var notes []noteops.NoteSummary
	if cv.deps.ListNotes != nil {
		notes = cv.deps.ListNotes()
	}

	// Build set of already-attached note IDs on this whiteboard.
	attachedSet := make(map[string]bool)
	for _, el := range cv.scene.Elements {
		if el.Type == ElementNoteCard && el.NoteID != "" {
			attachedSet[el.NoteID] = true
		}
	}

	// Filter active notes by search query.
	q := strings.ToLower(strings.TrimSpace(cv.picker.query))
	filtered := make([]noteops.NoteSummary, 0, len(notes))
	for _, n := range notes {
		if n.DeletedAt != nil {
			continue
		}
		if q != "" {
			hay := strings.ToLower(n.Title + " " + n.FolderPath + " " + n.Excerpt + " " + strings.Join(n.Tags, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, n)
	}

	selectedCount := 0
	for _, checked := range cv.picker.selected {
		if checked {
			selectedCount++
		}
	}

	okLabel := "附加所选"
	if selectedCount > 0 {
		okLabel = fmt.Sprintf("附加选中的 %d 篇笔记", selectedCount)
	}

	confirmed := feedback.Modal(c, &cv.picker.open, feedback.ModalProps{
		Title:      "附加笔记到白板",
		Width:      560,
		OkText:     okLabel,
		CancelText: "取消",
	}, func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			// Search input
			field.SearchBar(c, &cv.picker.query, field.SearchBarProps{
				Placeholder: "搜索笔记标题、目录、标签或摘要…",
				Size:        lobetheme.Middle,
			}).FillWidth()

			// Quick one-click "+ 新建笔记并附加到白板" action bar
			if cv.deps.CreateNoteForAttach != nil {
				createTitle := strings.TrimSpace(cv.picker.query)
				createLabel := "+ 新建笔记并附加到白板"
				if createTitle != "" {
					createLabel = fmt.Sprintf("+ 新建「%s」并附加到白板", truncateRunes(createTitle, 24))
				}
				createRow := ui.Row(c).Key("picker-create-attach").
					FillWidth().
					Padding(8, 12).
					Radius(8).
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.PrimarySoft).
					Border(0.75, pal.Primary).
					Cursor(ui.CursorPointer)
				createRow.Children(func() {
					display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconSmall}).TextColor(pal.Primary)
					ui.Text(c, createLabel).FontSize(13).FontWeight(500).TextColor(pal.Primary).Grow(1)
				})
				if createRow.Clicked() {
					pref := cv.pickerTargetPoint()
					cv.createAndAttachNote(createTitle, pref)
					cv.picker.open = false
					cv.picker.selected = make(map[string]bool)
				}
			}

			// Scrollable note list with multi-select checkboxes + "已附加" badges
			listBox := ui.Scroll(c).FillWidth().MaxHeight(340)
			listBox.Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					if len(filtered) == 0 {
						ui.Column(c).FillWidth().Padding(28, 16).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, "没有匹配的笔记").FontSize(13.5).TextColor(pal.TextSecondary)
							ui.Text(c, "可以尝试其他关键词，或直接点击上方按钮新建并附加。").FontSize(12).TextColor(pal.TextTertiary)
						})
						return
					}

					for _, note := range filtered {
						n := note
						checked := cv.picker.selected[n.ID]
						isAttached := attachedSet[n.ID]

						row := ui.Row(c).Key("picker-note-"+n.ID).
							FillWidth().
							Padding(8, 10).
							Radius(8).
							Gap(10).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer)
						if checked {
							row.Background(pal.PrimarySoft).Border(0.75, pal.Primary)
						} else if row.Hovered() {
							row.Background(pal.BgHover)
						} else {
							row.Border(0.5, pal.BorderSubtle)
						}

						var quickAttachClicked bool
						var checkboxChanged bool
						row.Children(func() {
							chkVal := checked
							choice.Checkbox(c.Key("picker-chk-"+n.ID), &chkVal, "", choice.CheckboxProps{Size: 16})
							if chkVal != checked {
								checkboxChanged = true
								if chkVal {
									cv.picker.selected[n.ID] = true
								} else {
									delete(cv.picker.selected, n.ID)
								}
							}

							ui.Column(c).Grow(1).Shrink(1).Gap(2).Children(func() {
								ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
									t := strings.TrimSpace(n.Title)
									if t == "" {
										t = "无标题"
									}
									ui.Text(c, t).FontSize(13.5).FontWeight(500).TextColor(pal.Text).SingleLine().Shrink(1)
									if isAttached {
										display.Tag(c, "已附加", display.TagProps{
											Variant: display.TagFilled,
											Color:   display.TagSuccess,
											Size:    lobetheme.Small,
										})
									}
								})
								metaLine := strings.TrimSpace(n.FolderPath)
								if strings.TrimSpace(n.Excerpt) != "" {
									if metaLine != "" {
										metaLine += " · " + truncateRunes(strings.TrimSpace(n.Excerpt), 42)
									} else {
										metaLine = truncateRunes(strings.TrimSpace(n.Excerpt), 56)
									}
								}
								if metaLine != "" {
									ui.Text(c, metaLine).FontSize(11.5).TextColor(pal.TextTertiary).SingleLine()
								}
							})

							if action.Button(c.Key("picker-add-"+n.ID), "附加", action.ButtonProps{
								Variant: action.Filled,
								Size:    lobetheme.Small,
							}).Clicked() {
								quickAttachClicked = true
							}
						})

						if quickAttachClicked {
							pref := cv.pickerTargetPoint()
							cv.attachNotesBatch([]noteops.NoteSummary{n}, pref)
							cv.picker.open = false
							cv.picker.selected = make(map[string]bool)
						} else if !checkboxChanged && row.Clicked() {
							if cv.picker.selected[n.ID] {
								delete(cv.picker.selected, n.ID)
							} else {
								cv.picker.selected[n.ID] = true
							}
						}
					}
				})
			})
		})
	})

	if confirmed {
		if selectedCount > 0 {
			chosen := make([]noteops.NoteSummary, 0, selectedCount)
			for _, n := range notes {
				if cv.picker.selected[n.ID] {
					chosen = append(chosen, n)
				}
			}
			pref := cv.pickerTargetPoint()
			cv.attachNotesBatch(chosen, pref)
		}
		cv.picker.open = false
		cv.picker.selected = make(map[string]bool)
	}
}

func (cv *Canvas) pickerTargetPoint() *Point {
	if cv.picker.preferred != nil {
		pt := *cv.picker.preferred
		return &pt
	}
	if cv.canvasW > 0 && cv.canvasH > 0 {
		center := ScreenToWorld(Point{X: float64(cv.canvasW) / 2, Y: float64(cv.canvasH) / 2}, cv.scene.Viewport)
		pt := Point{X: center.X - NoteCardCompactWidth/2, Y: center.Y - NoteCardCompactHeight/2}
		return &pt
	}
	return nil
}
