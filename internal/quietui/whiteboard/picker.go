package whiteboard

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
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
	cv.noteCardMenuID = ""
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

// renderNoteCardPickerModal renders the Quiet.md Note Card Picker modal built with
// design.Scrim + design.NewDialog("wb-note-picker") + design.TextField + design.ApplyScrollbar +
// design.MenuItem rows + design.PrimaryButton / design.OutlineButton.
func (cv *Canvas) renderNoteCardPickerModal(c *ui.Context) {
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

	okLabel := "Attach selected"
	if selectedCount == 1 {
		okLabel = "Attach 1 note"
	} else if selectedCount > 1 {
		okLabel = fmt.Sprintf("Attach %d notes", selectedCount)
	}

	closePicker := func() {
		cv.picker.open = false
		cv.picker.selected = make(map[string]bool)
	}

	confirmBatch := func() {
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
		closePicker()
	}

	dark := theme.Dark()
	ui.Overlay(c, func() {
		theme.WithDark(dark, func() {
			design.Scrim(c, "wb-note-picker-scrim", closePicker, func(c *ui.Context) {
				design.NewDialog("wb-note-picker").
					Title("Attach note").
					Description("Select one or more notes to place on the canvas, or attach one directly.").
					Width(560).
					Closable(closePicker).
					OnEscape(closePicker).
					Footer(func(c *ui.Context) {
						ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
							design.OutlineButton("wb-picker-cancel").
								Label("Cancel").
								OnClick(closePicker).
								Render(c)
							design.PrimaryButton("wb-picker-confirm").
								Label(okLabel).
								Disabled(selectedCount == 0).
								OnClick(confirmBatch).
								Render(c)
						})
					}).
					Render(c, func(c *ui.Context) {
						ui.Column(c).FillWidth().Gap(12).Children(func() {
							// Search input
							design.TextField(c, "wb-picker-search", &cv.picker.query, "Search notes…",
								design.WithFieldSize(design.FieldSm),
								design.WithLeadingIcon("search"),
							)

							// Quick one-click "+ Create & attach note" action button
							if cv.deps.CreateNoteForAttach != nil {
								createTitle := strings.TrimSpace(cv.picker.query)
								createLabel := "Create & attach note"
								if createTitle != "" {
									createLabel = fmt.Sprintf("Create \"%s\" & attach", truncateRunes(createTitle, 24))
								}
								design.OutlineButton("wb-picker-create-attach").
									Size(design.ButtonSm).
									Icon("file-plus").
									Label(createLabel).
									JustifyStart().
									OnClick(func() {
										pref := cv.pickerTargetPoint()
										cv.createAndAttachNote(createTitle, pref)
										closePicker()
									}).
									Render(c).
									FillWidth()
							}

							// Scrollable list container with Quiet scrollbar
							listFrame := ui.Column(c).
								FillWidth().
								Radius(design.GeoOf().MenuR).
								Border(1, design.ColorBorder()).
								Background(design.ColorBackground()).
								Clip()

							listFrame.Children(func() {
								scroll := ui.Scroll(c).Key("wb-picker-list").FillWidth().MaxHeight(300)
								design.ApplyScrollbar(scroll, design.GeoOf().MenuR)
								scroll.Children(func() {
									ui.Column(c).FillWidth().Padding(design.MenuPad, 0).Gap(2).Children(func() {
										if len(filtered) == 0 {
											ui.Column(c).FillWidth().Padding(28, 16).AlignItems(ui.Center).Gap(6).Children(func() {
												design.Icon(c, "file-text", 20, design.ColorMutedForeground())
												ui.Text(c, "No matching notes").
													Font(theme.UIFamily()).
													FontSize(design.TextSM).
													TextColor(design.ColorForeground())
												ui.Text(c, "Try another keyword, or create a new note above.").
													Font(theme.UIFamily()).
													FontSize(design.TextXS).
													TextColor(design.ColorMutedForeground())
											})
											return
										}

										for _, note := range filtered {
											n := note
											checked := cv.picker.selected[n.ID]
											isAttached := attachedSet[n.ID]

											title := strings.TrimSpace(n.Title)
											if title == "" {
												title = "Untitled"
											}

											metaLine := strings.TrimSpace(n.FolderPath)
											if ex := strings.TrimSpace(n.Excerpt); ex != "" {
												if metaLine != "" {
													metaLine += " · " + truncateRunes(ex, 40)
												} else {
													metaLine = truncateRunes(ex, 52)
												}
											}

											ui.Row(c).Key("wb-picker-row-"+n.ID).
												FillWidth().
												Padding(0, 8, 0, 0).
												Gap(4).
												AlignItems(ui.Center).
												Children(func() {
													mi := design.NewMenuItem("wb-picker-note-" + n.ID).
														Leading(func(c *ui.Context) {
															design.Checkbox(c, checked)
														}).
														Label(title).
														Selected(checked).
														OnClick(func() {
															if cv.picker.selected[n.ID] {
																delete(cv.picker.selected, n.ID)
															} else {
																cv.picker.selected[n.ID] = true
															}
														})
													if metaLine != "" {
														mi.Description(metaLine)
													}
													if isAttached {
														mi.Extra(func(c *ui.Context) {
															design.ChipBadge("Attached", 1).Render(c)
														})
													}
													mi.Render(c).Grow(1).MinWidth(0)

													design.OutlineButton("wb-picker-add-" + n.ID).
														Size(design.ButtonXs).
														Label("Attach").
														OnClick(func() {
															pref := cv.pickerTargetPoint()
															cv.attachNotesBatch([]noteops.NoteSummary{n}, pref)
															closePicker()
														}).
														Render(c)
												})
										}
									})
								})
							})
						})
					})
			})
		})
	})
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
