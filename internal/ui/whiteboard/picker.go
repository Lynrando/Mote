package whiteboard

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

// pickerState tracks NoteCardPickerModal search query, keyboard highlight, optional multi-select
// checkboxes, scroll-into-view state, and optional drop target.
type pickerState struct {
	open             bool
	query            string
	lastQuery        string
	selected         map[string]bool
	activeIndex      int
	focusSearch      bool
	scrollToSelected bool
	scroll           ui.ScrollState
	preferred        *Point
}

// openNotePickerAt opens NoteCardPickerModal, auto-focusing search and optionally anchoring new cards near worldPt.
func (cv *Canvas) openNotePickerAt(worldPt *Point) {
	cv.closeContextMenu()
	cv.miniBarPopover = ""
	cv.noteCardMenuID = ""
	cv.clearNoteCardTitleEdit()
	cv.commitInlineEdit()
	cv.picker.open = true
	cv.picker.query = ""
	cv.picker.lastQuery = ""
	cv.picker.selected = make(map[string]bool)
	cv.picker.activeIndex = 0
	cv.picker.focusSearch = true
	cv.picker.scrollToSelected = false
	cv.picker.scroll = ui.ScrollState{}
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

// renderNoteCardPickerModal renders the Mote Note Card Picker modal with auto-focused search,
// modal-scoped ↑/↓/Enter keyboard navigation + scroll-into-view, single-click immediate attach,
// and clean leading checkboxes exclusively for optional multi-select batch attach.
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

	if len(filtered) == 0 {
		cv.picker.activeIndex = 0
	} else {
		if cv.picker.activeIndex < 0 {
			cv.picker.activeIndex = 0
		} else if cv.picker.activeIndex >= len(filtered) {
			cv.picker.activeIndex = len(filtered) - 1
		}
	}

	selectedCount := 0
	for _, checked := range cv.picker.selected {
		if checked {
			selectedCount++
		}
	}

	okLabel := "Attach"
	if selectedCount > 0 {
		okLabel = fmt.Sprintf("Attach %d", selectedCount)
	}
	canConfirm := selectedCount > 0 || (len(filtered) > 0 && cv.picker.activeIndex >= 0 && cv.picker.activeIndex < len(filtered))

	closePicker := func() {
		cv.picker.open = false
		cv.picker.selected = make(map[string]bool)
		cv.picker.focusSearch = false
		cv.picker.scrollToSelected = false
	}

	attachSingle := func(n noteops.NoteSummary) {
		if !cv.picker.open {
			return
		}
		pref := cv.pickerTargetPoint()
		cv.attachNotesBatch([]noteops.NoteSummary{n}, pref)
		closePicker()
	}

	confirmBatch := func() {
		if !cv.picker.open {
			return
		}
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

	onEnter := func() {
		if !cv.picker.open {
			return
		}
		if selectedCount > 0 {
			confirmBatch()
			return
		}
		if len(filtered) > 0 && cv.picker.activeIndex >= 0 && cv.picker.activeIndex < len(filtered) {
			attachSingle(filtered[cv.picker.activeIndex])
			return
		}
		if createTitle := strings.TrimSpace(cv.picker.query); createTitle != "" && cv.deps.CreateNoteForAttach != nil {
			pref := cv.pickerTargetPoint()
			if cv.createAndAttachNote(createTitle, pref) {
				closePicker()
			}
		}
	}

	dark := theme.Dark()
	ui.Overlay(c, func() {
		theme.WithDark(dark, func() {
			design.Scrim(c, "wb-note-picker-scrim", closePicker, func(c *ui.Context) {
				// Modal-scoped ↑/↓ keyboard navigation (inside .Modal() so mygo/ui delivers keys reliably).
				if c.Shortcut(0, ui.KeyDown) && len(filtered) > 0 {
					cv.picker.activeIndex = (cv.picker.activeIndex + 1) % len(filtered)
					cv.picker.scrollToSelected = true
				}
				if c.Shortcut(0, ui.KeyUp) && len(filtered) > 0 {
					cv.picker.activeIndex = (cv.picker.activeIndex - 1 + len(filtered)) % len(filtered)
					cv.picker.scrollToSelected = true
				}

				design.NewDialog("wb-note-picker").
					Title("Attach note").
					Width(560).
					Closable(closePicker).
					OnEscape(closePicker).
					OnEnter(onEnter).
					Footer(func(c *ui.Context) {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(10).Shrink(1).MinWidth(0).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
									design.Kbd(c, "↑")
									design.Kbd(c, "↓")
									ui.Text(c, "Navigate").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorMutedForeground())
								})
								ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
									design.Kbd(c, "↵")
									ui.Text(c, "Attach").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorMutedForeground())
								})
								ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
									design.Kbd(c, "Esc")
									ui.Text(c, "Close").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorMutedForeground())
								})
							})

							ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
								design.OutlineButton("wb-picker-cancel").
									Size(design.ButtonSm).
									Label("Cancel").
									OnClick(closePicker).
									Render(c)
								design.PrimaryButton("wb-picker-confirm").
									Size(design.ButtonSm).
									MinWidth(84).
									Label(okLabel).
									Disabled(!canConfirm).
									OnClick(func() {
										if selectedCount > 0 {
											confirmBatch()
										} else if len(filtered) > 0 && cv.picker.activeIndex >= 0 && cv.picker.activeIndex < len(filtered) {
											attachSingle(filtered[cv.picker.activeIndex])
										}
									}).
									Render(c)
							})
						})
					}).
					Render(c, func(c *ui.Context) {
						ui.Column(c).FillWidth().Gap(12).Children(func() {
							// Auto-focused search input
							prevQ := cv.picker.query
							wantFocus := cv.picker.focusSearch
							cv.picker.focusSearch = false
							design.TextField(c, "wb-picker-search", &cv.picker.query, "Search notes…",
								design.WithFieldSize(design.FieldSm),
								design.WithLeadingIcon("search"),
								design.WithClearable(true),
								design.WithAutoFocus(wantFocus),
								design.WithOnSubmit(func(string) { onEnter() }),
							)
							if cv.picker.query != prevQ {
								cv.picker.lastQuery = cv.picker.query
								cv.picker.activeIndex = 0
								cv.picker.scrollToSelected = true
							}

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
										if cv.createAndAttachNote(createTitle, pref) {
											closePicker()
										}
									}).
									Render(c).
									FillWidth()
							}

							// Scrollable list container with Calm scrollbar + tracked scroll-into-view
							listFrame := ui.Column(c).
								FillWidth().
								Radius(design.GeoOf().MenuR).
								Border(1, design.ColorBorder()).
								Background(design.ColorBackground()).
								Clip()

							listFrame.Children(func() {
								scroll := ui.Scroll(c).Key("wb-picker-list").FillWidth().MaxHeight(300).TrackScroll(&cv.picker.scroll)
								design.ApplyScrollbar(scroll, design.GeoOf().MenuR)
								scroll.Children(func() {
									ui.Column(c).FillWidth().Padding(design.MenuPad).Gap(2).Children(func() {
										topAnchor := ui.Box(c).Key("wb-picker-list-top").Height(0)
										if len(filtered) == 0 {
											cv.picker.scrollToSelected = false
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

										for idx, note := range filtered {
											i := idx
											n := note
											checked := cv.picker.selected[n.ID]
											isActive := i == cv.picker.activeIndex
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

											rowWrap := ui.Row(c).Key("wb-picker-row-"+n.ID).
												FillWidth().
												Padding(2, 6, 2, 4).
												Gap(4).
												Radius(design.G.MenuRowR).
												AlignItems(ui.Center).
												Transition(design.WithMotion(c, design.TransitionColors()))

											if isActive {
												rowWrap.Background(design.ColorAccent())
												if cv.picker.scrollToSelected {
													if i == 0 {
														topAnchor.ScrollIntoView(ui.ScrollIntoViewOptions{
															Block:     ui.ScrollStart,
															Animation: &design.AnimSmoothScroll,
														})
													} else {
														rowWrap.ScrollIntoView(ui.ScrollIntoViewOptions{
															Block:     ui.ScrollNearest,
															Animation: &design.AnimSmoothScroll,
														})
													}
													cv.picker.scrollToSelected = false
												}
											} else if checked {
												rowWrap.Background(design.ColorBrandAccentSoft())
											} else if rowWrap.Hovered() {
												rowWrap.Background(design.ColorAccentHover())
											}

											rowWrap.Children(func() {
												// Dedicated leading checkbox for optional multi-select batch attach
												cbBtn := ui.ButtonBase(c.Key("wb-picker-check-"+n.ID)).
													Size(26, 26).
													Radius(6).
													AlignItems(ui.Center).
													Justify(ui.Center).
													Cursor(ui.CursorPointer).
													FocusRing(false).
													Label("Select " + title).
													Tooltip("Select for multi-attach").
													OnClick(func() {
														cv.picker.activeIndex = i
														if cv.picker.selected[n.ID] {
															delete(cv.picker.selected, n.ID)
														} else {
															cv.picker.selected[n.ID] = true
														}
													})
												if cbBtn.Hovered() {
													cbBtn.Background(design.ColorWashHover())
												}
												cbBtn.Children(func() {
													design.Checkbox(c, checked, design.WithSurfaceStyle())
												})

												// Main row: single-click attaches note immediately in ONE step!
												mainRow := ui.ButtonBase(c.Key("wb-picker-note-"+n.ID)).
													Grow(1).
													MinWidth(0).
													Padding(5, 6).
													Radius(6).
													Row().
													Gap(8).
													AlignItems(ui.Center).
													Cursor(ui.CursorPointer).
													FocusRing(false).
													Label(title).
													OnClick(func() {
														attachSingle(n)
													})
												mainRow.Children(func() {
													iconCol := design.ColorMutedForeground()
													if isActive || checked {
														iconCol = design.ColorForeground()
													}
													design.Icon(c, "file-text", 15, iconCol)
													ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
														ui.Text(c, title).
															SingleLine().
															Font(theme.UIFamily()).
															FontSize(design.TextSM).
															FontWeight(500).
															TextColor(design.ColorForeground())
														if metaLine != "" {
															ui.Text(c, metaLine).
																SingleLine().
																Font(theme.UIFamily()).
																FontSize(design.TextXS).
																TextColor(design.ColorMutedForeground())
														}
													})
													if isAttached {
														design.ChipBadge("Attached", 1).Render(c)
													}
													hintOp := float32(0)
													if isActive && selectedCount == 0 {
														hintOp = 1
													}
													hintBox := ui.Box(c).Key("wb-picker-hint-"+n.ID).
														Size(14, 14).
														Center().
														Shrink(0)
													design.AnimateOpacity(c, hintBox, hintOp).
														Children(func() {
															design.Icon(c, "corner-down-left", 13, design.ColorMutedForeground())
														})
												})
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
