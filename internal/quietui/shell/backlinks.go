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
	"github.com/Lynrando/Mote/internal/quietui/editor"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	linksTabBacklinks = 0 // 反向引用 (N): incoming note backlinks + attached standalone whiteboards
	linksTabOutgoing  = 1 // 本文引用 (M): outgoing noteLink references extracted from ContentJSON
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
}

type linksPanelState struct {
	noteID      string
	activeTab   int
	userSetTab  bool
	collapsed   bool
	userToggled bool

	cachedJSON     []byte
	cachedSnapVer  uint64
	cachedOutgoing []refLinkItem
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
		})
	}

	for _, wb := range attachedBoards {
		id := strings.TrimSpace(wb.ID)
		if id == "" || wb.DeletedAt != nil || wb.IsEmbedded {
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

	activeNotes := make(map[string]noteops.NoteSummary, len(snap.Notes))
	activeNoteByTitle := make(map[string]noteops.NoteSummary, len(snap.Notes))
	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		activeNotes[n.ID] = n
		if low := strings.ToLower(strings.TrimSpace(n.Title)); low != "" {
			if _, exists := activeNoteByTitle[low]; !exists {
				activeNoteByTitle[low] = n
			}
		}
	}
	deletedNoteIDs := make(map[string]struct{}, len(snap.DeletedNotes))
	for _, dn := range snap.DeletedNotes {
		deletedNoteIDs[dn.ID] = struct{}{}
	}

	activeBoards := make(map[string]model.WhiteboardSummary, len(snap.Whiteboards))
	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt == nil && !wb.IsEmbedded {
			activeBoards[wb.ID] = wb
		}
	}
	deletedBoardIDs := make(map[string]struct{}, len(snap.DeletedWhiteboards))
	for _, dwb := range snap.DeletedWhiteboards {
		deletedBoardIDs[dwb.ID] = struct{}{}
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
				if !isDelNote && !isDelWB && label != "" {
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

// renderBacklinksCard renders Quiet.md's centered collapsible bottom references card:
//   - design.Card (CardR=16, ShadowFrame)
//   - Two quiet tabs ("反向引用 (N)" + "本文引用 (M)") with crisp 2px theme.Primary() active underline
//   - "?" help icon (circle-help) with hover tooltip + right "×" collapse toggle
//   - Clean blue links (theme.Link) with doc-blue-lines / board micro icon and design.Badge("白板")
//   - Minimal centered restore pill when collapsed; strictly zero footprint when N==0 && M==0.
func (a *App) renderBacklinksCard(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	colMaxW float32,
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
	if st.cachedSnapVer == snap.Version && bytes.Equal(st.cachedJSON, liveJSON) {
		outgoing = st.cachedOutgoing
	} else {
		outgoing = extractOutgoingRefItems(liveJSON, snap)
		st.cachedJSON = append([]byte(nil), liveJSON...)
		st.cachedSnapVer = snap.Version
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
		Background(design.ColorBackground()).
		AlignItems(ui.Center).
		Padding(8, editor.EditorHorizontalPadding, 28, editor.EditorHorizontalPadding).
		Shrink(0)

	outer.Children(func() {
		col := ui.Column(c).Key("note-links-col-"+noteID).
			FillWidth().
			Padding(0, editor.EditorTopHandleGutterWidth).
			AlignItems(ui.Center)
		if colMaxW > 0 {
			col.MaxWidth(colMaxW + 2*editor.EditorTopHandleGutterWidth)
		}

		col.Children(func() {
			if collapsed {
				// Minimal centered restore pill ("反向引用 (N) · 本文引用 (M)").
				label := fmt.Sprintf("反向引用 (%d) · 本文引用 (%d)", inCount, outCount)
				pill := ui.ButtonBase(c.Key("links-restore-pill-"+noteID)).
					Label("展开引用面板").
					Height(30).
					Padding(0, 14).
					Radius(design.RadiusPill).
					Row().
					Gap(6).
					AlignItems(ui.Center).
					Background(design.ColorCard()).
					Border(1, design.ColorBorder()).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						linksPanelMu.Lock()
						st.collapsed = false
						st.userToggled = true
						linksPanelMu.Unlock()
					})
				design.ApplyShadows(pill, design.ShadowXs())
				if pill.Hovered() {
					pill.Background(design.ColorMuted())
				}
				pill.Children(func() {
					design.Icon(c, "link", 13, design.ColorMutedForeground())
					ui.Text(c, label).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(500).
						TextColor(design.ColorMutedForeground())
					design.Icon(c, "chevron-up", 13, design.ColorMutedForeground())
				})
				return
			}

			// Expanded Quiet.md design.Card (CardR=16, ShadowFrame).
			card := design.Card(c, "note-links-card-"+noteID, func(c *ui.Context) {
				// Header tab bar
				ui.Row(c).Key("links-tab-bar").
					FillWidth().
					Padding(4, 14, 0, 16).
					AlignItems(ui.Center).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder()).
					Children(func() {
						renderTab := func(key, label string, tabIdx int) {
							active := activeTab == tabIdx
							btn := ui.ButtonBase(c.Key(key)).
								Label(label).
								Padding(10, 2, 0, 2).
								Margin(0, 20, 0, 0).
								Column().
								Gap(8).
								AlignItems(ui.Stretch).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									linksPanelMu.Lock()
									st.activeTab = tabIdx
									st.userSetTab = true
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
								ui.Text(c, label).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(weight).
									TextColor(fg)
								barCol := ui.Transparent
								if active {
									barCol = theme.Primary()
								}
								ui.Box(c).FillWidth().Height(2).Radius(1).Background(barCol)
							})
						}

						renderTab("links-tab-in", fmt.Sprintf("反向引用 (%d)", inCount), linksTabBacklinks)
						renderTab("links-tab-out", fmt.Sprintf("本文引用 (%d)", outCount), linksTabOutgoing)

						// Subtle "?" help icon with hover Tooltip
						helpIcon := ui.Row(c).Key("links-help-icon").
							Size(22, 22).
							Center().
							Radius(6).
							Margin(0, 0, 4, 0).
							Tooltip("反向引用汇总引用本笔记的文档及附加本笔记的白板；本文引用展示本文中的 [[双链]] 出链。").
							Children(func() {
								design.Icon(c, "circle-help", 14, design.ColorMutedForeground())
							})
						_ = helpIcon

						ui.Spacer(c)

						// Right "×" collapse toggle
						design.GhostButton("links-collapse-btn").
							Size(design.ButtonXs).
							Icon("x").
							Tooltip("隐藏引用列表").
							OnClick(func() {
								linksPanelMu.Lock()
								st.collapsed = true
								st.userToggled = true
								linksPanelMu.Unlock()
							}).
							Render(c).
							Label("收起引用面板")
					})

				// Clean blue links list
				activeList := incoming
				emptyHint := "本文暂未被其他文档引用"
				if activeTab == linksTabOutgoing {
					activeList = outgoing
					emptyHint = "本文暂未引用其他文档"
				}

				if len(activeList) == 0 {
					ui.Row(c).FillWidth().Padding(16, 16).Children(func() {
						ui.Text(c, emptyHint).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorMutedForeground())
					})
					return
				}

				sc := ui.Scroll(c).Key("links-list-scroll").FillWidth().MaxHeight(164)
				design.ApplyScrollbar(sc, 0)
				sc.Children(func() {
					ui.Column(c).FillWidth().Padding(8, 10, 10, 10).Gap(2).Children(func() {
						for idx, ref := range activeList {
							item := ref
							rowKey := fmt.Sprintf("links-row-%d-%d-%s", activeTab, idx, item.TargetID)
							row := ui.ButtonBase(c.Key(rowKey)).
								Label(item.Title).
								FillWidth().
								Height(30).
								Padding(0, 8).
								Radius(design.G.MenuRowR).
								Row().
								Gap(8).
								Justify(ui.Start).
								AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() { a.openReferenceLink(noteID, item) })

							hovered := row.Hovered()
							linkCol := theme.Link()
							if hovered {
								row.Background(design.ColorAccentHover())
								linkCol = theme.LinkHover()
							}
							row.Children(func() {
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
									design.NewBadge("白板").Render(c)
								}
							})
						}
					})
				})
			})
			card.FillWidth()
		})
	})
}

func (a *App) openReferenceLink(currentNoteID string, item refLinkItem) {
	switch item.Kind {
	case refKindWhiteboard:
		if item.TargetID != "" {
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
		a.noteScrollHeading = item.Heading
		a.OpenNote(item.TargetID)
	}
}
