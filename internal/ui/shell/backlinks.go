package shell

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/editor"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	linksTabBacklinks = 0 // Backlinks (N): incoming note backlinks + attached standalone whiteboards
	linksTabOutgoing  = 1 // References (M): outgoing noteLink references extracted from ContentJSON
)

type refItemKind uint8

const (
	refKindNote refItemKind = iota
	refKindWhiteboard
)

type refLinkItem struct {
	Kind     refItemKind
	TargetID string
	Title    string
	Heading  string
	Context  string
}

type linksPanelState struct {
	noteID      string
	activeTab   int
	userSetTab  bool
	collapsed   bool
	userToggled bool

	cachedJSON           []byte
	cachedSnapVer        uint64
	cachedIncludesHidden bool
	cachedOutgoing       []refLinkItem
}

var (
	linksPanelMu    sync.Mutex
	linksPanelByApp = make(map[*App]*linksPanelState)
)

func getLinksPanelState(a *App, noteID string) *linksPanelState {
	linksPanelMu.Lock()
	defer linksPanelMu.Unlock()
	st, ok := linksPanelByApp[a]
	if !ok {
		st = &linksPanelState{noteID: noteID}
		linksPanelByApp[a] = st
		return st
	}
	if st.noteID != noteID {
		st.noteID = noteID
		st.activeTab = linksTabBacklinks
		st.userSetTab = false
		st.collapsed = false
		st.userToggled = false
		st.cachedJSON = nil
		st.cachedSnapVer = 0
		st.cachedOutgoing = nil
	}
	return st
}

func buildIncomingRefItems(
	backlinks []noteops.BacklinkItem,
	attachedBoards []model.WhiteboardSummary,
	snap state.WorkspaceSnapshot,
) []refLinkItem {
	noteTitles := make(map[string]string, len(snap.Notes))
	for _, n := range snap.Notes {
		if n.DeletedAt == nil {
			noteTitles[n.ID] = noteDisplayTitle(n.Title, n.Excerpt)
		}
	}

	out := make([]refLinkItem, 0, len(backlinks)+len(attachedBoards))
	seen := make(map[string]struct{}, len(backlinks)+len(attachedBoards))

	for _, bl := range backlinks {
		if !snap.IncludesHidden && bl.EffectiveHidden {
			continue
		}
		id := strings.TrimSpace(bl.NoteID)
		if id == "" {
			continue
		}
		key := "n:" + id
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		title := noteDisplayTitle(bl.Title, bl.Excerpt)
		if fresh, ok := noteTitles[id]; ok {
			title = fresh
		}
		out = append(out, refLinkItem{
			Kind:     refKindNote,
			TargetID: id,
			Title:    title,
			Context:  strings.TrimSpace(bl.Context),
		})
	}

	for _, wb := range attachedBoards {
		id := strings.TrimSpace(wb.ID)
		if id == "" || wb.DeletedAt != nil || wb.IsEmbedded {
			continue
		}
		if !snap.IncludesHidden && wb.EffectiveHidden {
			continue
		}
		key := "wb:" + id
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, refLinkItem{
			Kind:     refKindWhiteboard,
			TargetID: id,
			Title:    whiteboardDisplayTitle(wb.Title),
		})
	}
	return out
}

func extractOutgoingRefItems(contentJSON []byte, snap state.WorkspaceSnapshot) []refLinkItem {
	extracted := tiptap.ExtractNoteLinks(contentJSON)
	if len(extracted) == 0 {
		return nil
	}

	activeNotes := make(map[string]noteops.NoteSummary, len(snap.Notes)+len(snap.HiddenNotes))
	activeNoteByTitle := make(map[string]noteops.NoteSummary, len(snap.Notes)+len(snap.HiddenNotes))
	addActiveNote := func(n noteops.NoteSummary) {
		if n.DeletedAt != nil {
			return
		}
		activeNotes[n.ID] = n
		if low := strings.ToLower(strings.TrimSpace(n.Title)); low != "" {
			if _, exists := activeNoteByTitle[low]; !exists {
				activeNoteByTitle[low] = n
			}
		}
	}
	for _, n := range snap.Notes {
		addActiveNote(n)
	}
	if snap.IncludesHidden {
		for _, n := range snap.HiddenNotes {
			addActiveNote(n)
		}
	}
	deletedNoteIDs := make(map[string]struct{}, len(snap.DeletedNotes)+len(snap.DeletedHiddenNotes))
	for _, dn := range snap.DeletedNotes {
		deletedNoteIDs[dn.ID] = struct{}{}
	}
	for _, dn := range snap.DeletedHiddenNotes {
		deletedNoteIDs[dn.ID] = struct{}{}
	}
	var hiddenNoteIDs map[string]struct{}
	if !snap.IncludesHidden && len(snap.HiddenNotes) > 0 {
		hiddenNoteIDs = make(map[string]struct{}, len(snap.HiddenNotes))
		for _, hn := range snap.HiddenNotes {
			hiddenNoteIDs[hn.ID] = struct{}{}
		}
	}

	activeBoards := make(map[string]model.WhiteboardSummary, len(snap.Whiteboards)+len(snap.HiddenWhiteboards))
	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt == nil && !wb.IsEmbedded {
			activeBoards[wb.ID] = wb
		}
	}
	if snap.IncludesHidden {
		for _, wb := range snap.HiddenWhiteboards {
			if wb.DeletedAt == nil && !wb.IsEmbedded {
				activeBoards[wb.ID] = wb
			}
		}
	}
	deletedBoardIDs := make(map[string]struct{}, len(snap.DeletedWhiteboards)+len(snap.DeletedHiddenWhiteboards))
	for _, dwb := range snap.DeletedWhiteboards {
		deletedBoardIDs[dwb.ID] = struct{}{}
	}
	for _, dwb := range snap.DeletedHiddenWhiteboards {
		deletedBoardIDs[dwb.ID] = struct{}{}
	}
	var hiddenBoardIDs map[string]struct{}
	if !snap.IncludesHidden && len(snap.HiddenWhiteboards) > 0 {
		hiddenBoardIDs = make(map[string]struct{}, len(snap.HiddenWhiteboards))
		for _, hwb := range snap.HiddenWhiteboards {
			hiddenBoardIDs[hwb.ID] = struct{}{}
		}
	}

	out := make([]refLinkItem, 0, len(extracted))
	seen := make(map[string]struct{}, len(extracted))
	for _, nl := range extracted {
		tid := strings.TrimSpace(nl.TargetID)
		heading := strings.TrimSpace(nl.Heading)
		label := strings.TrimSpace(nl.Label)
		if label == "" {
			label = strings.TrimSpace(nl.RawTarget)
		}

		var item refLinkItem
		resolved := false

		if tid != "" {
			if n, ok := activeNotes[tid]; ok {
				item = refLinkItem{
					Kind:     refKindNote,
					TargetID: n.ID,
					Title:    noteDisplayTitle(n.Title, n.Excerpt),
					Heading:  heading,
				}
				resolved = true
			} else if wb, ok := activeBoards[tid]; ok {
				item = refLinkItem{
					Kind:     refKindWhiteboard,
					TargetID: wb.ID,
					Title:    whiteboardDisplayTitle(wb.Title),
				}
				resolved = true
			} else {
				_, isDelNote := deletedNoteIDs[tid]
				_, isDelWB := deletedBoardIDs[tid]
				_, isHidNote := hiddenNoteIDs[tid]
				_, isHidWB := hiddenBoardIDs[tid]
				if !isDelNote && !isDelWB && !isHidNote && !isHidWB && label != "" {
					item = refLinkItem{
						Kind:     refKindNote,
						TargetID: tid,
						Title:    label,
						Heading:  heading,
					}
					resolved = true
				}
			}
		} else if label != "" {
			if n, ok := activeNoteByTitle[strings.ToLower(label)]; ok {
				item = refLinkItem{
					Kind:     refKindNote,
					TargetID: n.ID,
					Title:    noteDisplayTitle(n.Title, n.Excerpt),
					Heading:  heading,
				}
				resolved = true
			}
		}

		if !resolved {
			continue
		}
		dedupeKey := fmt.Sprintf("%d:%s#%s", item.Kind, item.TargetID, strings.ToLower(item.Heading))
		if _, dup := seen[dedupeKey]; dup {
			continue
		}
		seen[dedupeKey] = struct{}{}
		out = append(out, item)
	}
	return out
}

// renderBacklinksCard renders the structured transparent in-flow bottom references section:
//   - Mounted inside BlockEditor's scroll container below the document body (never sticky/docked)
//   - Completely transparent (ui.Transparent) with a subtle 0.5pt top divider, aligned 0.0pt flush with colMaxW
//   - Two calm tabs ("Backlinks (N)" + "References (M)"); clicking either while collapsed auto-expands
//   - Right-side chevron collapse/expand toggle (zero "?" help icon, zero "×" close icon)
//   - Strictly zero footprint when N==0 && M==0.
func (a *App) renderBacklinksCard(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	colMaxW float32,
	fullWidth bool,
	note *noteops.NoteDetail,
	attachedBoards []model.WhiteboardSummary,
) {
	if note == nil {
		return
	}
	noteID := note.ID

	a.mu.Lock()
	var backlinks []noteops.BacklinkItem
	if a.noteBacklinksID == noteID {
		backlinks = append([]noteops.BacklinkItem{}, a.noteBacklinks...)
	}
	var liveJSON json.RawMessage
	if a.activeNoteID == noteID && len(a.notePendingJSON) > 0 {
		liveJSON = append(json.RawMessage(nil), a.notePendingJSON...)
	}
	a.mu.Unlock()

	if len(liveJSON) == 0 {
		liveJSON = note.ContentJSON
	}

	st := getLinksPanelState(a, noteID)
	incoming := buildIncomingRefItems(backlinks, attachedBoards, snap)

	linksPanelMu.Lock()
	var outgoing []refLinkItem
	if st.cachedSnapVer == snap.Version && st.cachedIncludesHidden == snap.IncludesHidden && bytes.Equal(st.cachedJSON, liveJSON) {
		outgoing = st.cachedOutgoing
	} else {
		outgoing = extractOutgoingRefItems(liveJSON, snap)
		st.cachedJSON = append([]byte(nil), liveJSON...)
		st.cachedSnapVer = snap.Version
		st.cachedIncludesHidden = snap.IncludesHidden
		st.cachedOutgoing = outgoing
	}
	if !st.userSetTab {
		if len(incoming) > 0 {
			st.activeTab = linksTabBacklinks
		} else if len(outgoing) > 0 {
			st.activeTab = linksTabOutgoing
		} else {
			st.activeTab = linksTabBacklinks
		}
	}
	activeTab := st.activeTab
	collapsed := st.collapsed
	linksPanelMu.Unlock()

	inCount := len(incoming)
	outCount := len(outgoing)
	if inCount == 0 && outCount == 0 {
		return
	}

	outer := ui.Column(c).Key("note-backlinks-sec-"+noteID).
		FillWidth().
		Background(ui.Transparent).
		AlignItems(ui.Center).
		Padding(16, 0, 8, 0).
		Shrink(0)

	outer.Children(func() {
		col := ui.Column(c).Key("note-links-col-"+noteID).
			FillWidth().
			Background(ui.Transparent).
			Padding(0, editor.EditorTopHandleGutterWidth).
			AlignItems(ui.Stretch)
		if !fullWidth && colMaxW > 0 {
			col.MaxWidth(colMaxW + 2*editor.EditorTopHandleGutterWidth)
		}

		col.Children(func() {
			expanded := !collapsed
			sec := ui.Column(c).Key("note-links-inner-"+noteID).
				FillWidth().
				Background(ui.Transparent).
				BorderWidth(0.5, 0, 0, 0).
				BorderColor(design.ColorSurfaceRim()).
				AlignItems(ui.Stretch)

			sec.Children(func() {
				// Calm 38pt transparent header bar aligned 0.0pt flush with the reading column.
				hdr := ui.Row(c).Key("links-tab-bar").
					FillWidth().
					Height(38).
					Background(ui.Transparent).
					AlignItems(ui.Center)
				hdr.Children(func() {
					renderTab := func(key, label string, tabIdx int) {
						active := activeTab == tabIdx && expanded
						btn := ui.ButtonBase(c.Key(key)).
							Label(label).
							FillHeight().
							Background(ui.Transparent).
							Padding(0, 0).
							Margin(0, 20, 0, 0).
							Column().
							Justify(ui.SpaceBetween).
							AlignItems(ui.Stretch).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								linksPanelMu.Lock()
								st.activeTab = tabIdx
								st.userSetTab = true
								if st.collapsed {
									st.collapsed = false
									st.userToggled = true
								}
								linksPanelMu.Unlock()
							})
						fg := design.ColorMutedForeground()
						weight := 400
						if active {
							fg = design.ColorForeground()
							weight = 600
						} else if btn.Hovered() {
							fg = design.ColorForeground()
						}
						btn.Children(func() {
							ui.Box(c).Height(1.5)
							ui.Text(c, label).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(weight).
								TextColor(fg)
							ui.Box(c).FillWidth().Height(1.5).Children(func() {
								if active {
									ui.Box(c).Key("links-active-bar-"+noteID).
										Fill().
										Radius(1).
										PassThrough().
										Background(design.ColorBrandAccent()).
										Transition(design.WithMotion(c, design.TransitionMatchedIndicator("links-tab:"+noteID)))
								}
							})
						})
					}

					renderTab("links-tab-in", fmt.Sprintf("Backlinks (%d)", inCount), linksTabBacklinks)
					renderTab("links-tab-out", fmt.Sprintf("References (%d)", outCount), linksTabOutgoing)

					ui.Spacer(c)

					// Right chevron toggle (same width, smooth pre-layout expand/collapse, zero "?" or "×").
					toggleLabel := "Collapse references"
					if !expanded {
						toggleLabel = "Expand references"
					}
					trig := ui.ButtonBase(c.Key("links-collapse-btn")).
						Label(toggleLabel).
						Tooltip(toggleLabel).
						Size(26, 26).
						Radius(design.SurfaceRadiusControl()).
						Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						Transition(design.WithMotion(c, design.TransitionColors())).
						OnClick(func() {
							nextCollapsed := expanded
							linksPanelMu.Lock()
							st.collapsed = nextCollapsed
							st.userToggled = true
							linksPanelMu.Unlock()
						})
					if trig.Hovered() {
						trig.Background(design.ColorWashHover())
					} else {
						trig.Background(ui.Transparent)
					}
					rotTarget := float32(0)
					if expanded {
						rotTarget = 180
					}
					rotDeg := rotTarget
					if !c.Preferences().ReduceMotion && !c.Instant() {
						anim := design.AnimDisclosure
						if !expanded {
							anim = design.AnimDisclosureOut
						}
						rotDeg = trig.AnimateTo("chev-rot", rotTarget, anim)
					}
					trig.Children(func() {
						ui.Box(c).Size(14, 14).Center().TransformOrigin(0.5, 0.5).Rotate(rotDeg).Children(func() {
							design.Icon(c, "chevron-down", 14, design.ColorMutedForeground())
						})
					})
				})

				// Smooth pre-layout collapsible transparent body flowing naturally inside the page scroll.
				design.Disclosure(c, "links-panel-disclosure-"+noteID, expanded, func() {
					activeList := incoming
					emptyHint := "No backlinks yet"
					if activeTab == linksTabOutgoing {
						activeList = outgoing
						emptyHint = "No outgoing references"
					}

					if len(activeList) == 0 {
						ui.Row(c).FillWidth().Background(ui.Transparent).Padding(8, 0).Children(func() {
							ui.Text(c, emptyHint).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground())
						})
						return
					}

					ui.Column(c).Key("links-list-items").FillWidth().Background(ui.Transparent).Padding(4, 0, 4, 0).Gap(2).Children(func() {
						for idx, ref := range activeList {
							item := ref
							rowKey := fmt.Sprintf("links-row-%d-%d-%s", activeTab, idx, item.TargetID)
							hasCtx := item.Context != ""
							row := ui.ButtonBase(c.Key(rowKey)).
								Label(item.Title).
								FillWidth().
								Radius(design.SurfaceRadiusControl()).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() { a.openReferenceLink(noteID, item) })
							if hasCtx {
								row.Column().Padding(6, 8).Gap(2).AlignItems(ui.Stretch)
							} else {
								row.Row().Height(30).Padding(0, 8).Gap(8).Justify(ui.Start).AlignItems(ui.Center)
							}

							hovered := row.Hovered()
							linkCol := theme.Link()
							if hovered {
								row.Background(design.ColorWashHover())
								linkCol = theme.LinkHover()
							} else {
								row.Background(ui.Transparent)
							}
							renderTitleLine := func() {
								iconName := "doc-blue-lines"
								if item.Kind == refKindWhiteboard {
									iconName = "board"
								}
								design.Icon(c, iconName, 14, linkCol)
								ui.Text(c, item.Title).
									SingleLine().
									Shrink(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(design.TextSM).
									TextColor(linkCol)
								if item.Heading != "" {
									ui.Text(c, "#"+item.Heading).
										SingleLine().
										Shrink(1).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.Alpha(linkCol, 0.78))
								}
								if item.Kind == refKindWhiteboard {
									ui.Spacer(c)
									design.NewBadge("Canvas").Render(c)
								}
							}
							row.Children(func() {
								if hasCtx {
									ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(renderTitleLine)
									ui.Text(c, truncateRunes(item.Context, 96)).
										SingleLine().
										Padding(0, 0, 0, 22).
										Font(theme.UIFamily()).
										FontSize(11.5).
										TextColor(design.ColorMutedForeground())
								} else {
									renderTitleLine()
								}
							})
						}
					})
				})
			})
		})
	})
}

func (a *App) openReferenceLink(currentNoteID string, item refLinkItem) {
	switch item.Kind {
	case refKindWhiteboard:
		if item.TargetID != "" {
			if _, isHidden := a.st.FindHiddenWhiteboard(item.TargetID); isHidden {
				if a.route == RouteHidden {
					a.openHiddenItem("whiteboard", item.TargetID)
					return
				}
				a.ToastInfo("This canvas is in Hidden", "Open Hidden (⌘⇧H) to view it.")
				return
			}
			a.OpenWhiteboard(item.TargetID)
		}
	default:
		if item.TargetID == "" {
			return
		}
		if item.TargetID == currentNoteID && item.Heading != "" && a.noteEditor != nil {
			a.noteEditor.ScrollToHeading(item.Heading)
			return
		}
		if _, isHidden := a.st.FindHiddenNote(item.TargetID); isHidden {
			if a.route == RouteHidden {
				a.noteScrollHeading = item.Heading
				a.openHiddenItem("note", item.TargetID)
				return
			}
			a.ToastInfo("This note is in Hidden", "Open Hidden (⌘⇧H) to view it.")
			return
		}
		a.noteScrollHeading = item.Heading
		a.OpenNote(item.TargetID)
	}
}
