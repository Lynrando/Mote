package shell

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/editor"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	linksTabBacklinks = 0 // 反向引用 (N): incoming note backlinks + attached standalone whiteboards
	linksTabOutgoing  = 1 // 本文引用 (M): outgoing noteLink references extracted from current ContentJSON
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

	// Lightweight cache for parsed outgoing links so idle frames skip JSON parsing.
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

// buildIncomingRefItems aggregates incoming bidirectional note backlinks and standalone
// whiteboards attaching the current note into a single deduplicated list for "反向引用 (N)".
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

// extractOutgoingRefItems extracts, resolves, and deduplicates all valid outgoing noteLink
// references from contentJSON using tiptap.ExtractNoteLinks for "本文引用 (M)".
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

// renderBacklinksSection renders Quiet.md's unified collapsible bottom references card:
//   - "反向引用 (N)" (incoming note backlinks + attached standalone whiteboards)
//   - "本文引用 (M)" (deduplicated outgoing [[noteLink]] references from current ContentJSON)
//   - Subtle "?" help icon with hover Tooltip + top-right "×" collapse trigger
//   - Strictly zero footprint when N == 0 && M == 0.
func (a *App) renderBacklinksSection(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	paperW float32,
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
	// If user hasn't manually chosen a tab yet, default to 反向引用 when N > 0, or 本文引用 when N == 0 && M > 0.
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

	// Quiet zero-footprint principle: when neither incoming nor outgoing references exist, render nothing.
	if inCount == 0 && outCount == 0 {
		return
	}

	outer := ui.Column(c).Key("note-backlinks-sec-"+noteID).
		FillWidth().
		Background(pal.BgPaper).
		AlignItems(ui.Center).
		Padding(2, editor.EditorHorizontalPadding, 16, editor.EditorHorizontalPadding)

	outer.Children(func() {
		paper := ui.Column(c).Key("note-links-paper-"+noteID).
			FillWidth().
			MaxWidth(paperW + 2*editor.EditorTopHandleGutterWidth).
			Padding(0, editor.EditorTopHandleGutterWidth).
			Gap(12)

		paper.Children(func() {
			// Quiet.md hairline horizontal separator aligned to paper width.
			ui.Box(c).FillWidth().Height(theme.BorderHairline).Background(pal.DividerHairline)

			if collapsed {
				// Collapsed single-line minimal trigger bar ("反向引用 (N) · 本文引用 (M)").
				barLabel := fmt.Sprintf("反向引用 (%d) · 本文引用 (%d)", inCount, outCount)
				strip := ui.ButtonBase(c.Key("note-links-expand-"+noteID)).
					Label("展开引用面板").
					FillWidth().
					Padding(7, 12).
					Radius(theme.RadiusPill).
					Row().
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.BgCard).
					Cursor(ui.CursorPointer)
				pal.ApplyHairlineRing(strip)
				if strip.Hovered() {
					strip.Background(pal.BgCardHover)
				}
				strip.Children(func() {
					ui.Icon(c, lucide.Link2()).Size(13, 13).TextColor(pal.TextTertiary)
					ui.Text(c, barLabel).FontSize(12).FontWeight(500).TextColor(pal.TextSecondary).SingleLine()
					ui.Spacer(c)
					ui.Icon(c, lucide.ChevronUp()).Size(13, 13).TextColor(pal.TextTertiary)
				})
				if strip.Clicked() {
					linksPanelMu.Lock()
					st.collapsed = false
					st.userToggled = true
					linksPanelMu.Unlock()
				}
				return
			}

			// Expanded Quiet.md rounded card (BgCard + 0.5px RingHairline + 12px radius).
			card := ui.Column(c).Key("note-links-card-"+noteID).
				FillWidth().
				Background(pal.BgCard).
				Radius(theme.RadiusCard).
				Padding(4, 14, 10, 14).
				Gap(6)
			pal.ApplyHairlineRing(card)

			card.Children(func() {
				// Top tab header bar: 反向引用 (N) | 本文引用 (M) | ? | spacer | ×
				hdr := ui.Row(c).Key("note-links-hdr").
					FillWidth().
					AlignItems(ui.Center).
					BorderWidth(0, 0, theme.BorderHairline, 0).
					BorderColor(pal.DividerHairline)

				hdr.Children(func() {
					renderTab := func(key, label string, tabIdx int) {
						active := activeTab == tabIdx
						btn := ui.ButtonBase(c.Key(key)).
							Label(label).
							Padding(8, 2, 0, 2).
							Margin(0, 14, 0, 0).
							Column().
							Gap(6).
							AlignItems(ui.Stretch).
							Cursor(ui.CursorPointer)
						hovered := btn.Hovered()
						fg := pal.TextTertiary
						weight := 400
						if active {
							fg = pal.Text
							weight = 500
						} else if hovered {
							fg = pal.TextSecondary
						}
						btn.Children(func() {
							ui.Text(c, label).FontSize(12.5).FontWeight(weight).TextColor(fg).SingleLine()
							barCol := ui.Transparent
							if active {
								barCol = pal.Link
							}
							ui.Box(c).FillWidth().Height(2).Radius(1).Background(barCol)
						})
						if btn.Clicked() {
							linksPanelMu.Lock()
							st.activeTab = tabIdx
							st.userSetTab = true
							linksPanelMu.Unlock()
						}
					}

					renderTab("links-tab-backlinks", fmt.Sprintf("反向引用 (%d)", inCount), linksTabBacklinks)
					renderTab("links-tab-outgoing", fmt.Sprintf("本文引用 (%d)", outCount), linksTabOutgoing)

					// Subtle "?" help icon with hover Tooltip explaining backlinks & whiteboards.
					helpBtn := ui.Box(c).Key("links-help-icon").
						Size(22, 22).
						Radius(6).
						Margin(0, 0, 4, 0).
						Justify(ui.Center).
						AlignItems(ui.Center).
						Cursor(ui.CursorDefault)
					helpCol := pal.TextTertiary
					if helpBtn.Hovered() {
						helpCol = pal.TextSecondary
					}
					helpBtn.Children(func() {
						ui.Icon(c, lucide.CircleHelp()).Size(13, 13).TextColor(helpCol)
					})
					overlay.Tooltip(c.Key("links-help-tip"), helpBtn, "反向引用汇总引用本笔记的文档及附加本笔记的白板；本文引用展示本文中的 [[双链]] 出链。", overlay.TooltipProps{
						Placement: overlay.Top,
					})

					ui.Spacer(c)

					// Top-right "×" collapse button.
					closeBtn := ui.ButtonBase(c.Key("links-collapse-btn")).
						Label("收起引用面板").
						Size(24, 24).
						Radius(6).
						Margin(0, 0, 4, 0).
						Justify(ui.Center).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer)
					closeCol := pal.TextTertiary
					if closeBtn.Hovered() {
						closeBtn.Background(pal.BgHover)
						closeCol = pal.Text
					}
					closeBtn.Children(func() {
						ui.Icon(c, lucide.X()).Size(13.5, 13.5).TextColor(closeCol)
					})
					if closeBtn.Clicked() {
						linksPanelMu.Lock()
						st.collapsed = true
						st.userToggled = true
						linksPanelMu.Unlock()
					}
				})

				// Vertical clean blue link list (capped height so large link lists never crowd the canvas).
				activeList := incoming
				emptyHint := "暂无反向引用"
				if activeTab == linksTabOutgoing {
					activeList = outgoing
					emptyHint = "本文暂无引用其他文档"
				}

				if len(activeList) == 0 {
					ui.Text(c, emptyHint).FontSize(12).TextColor(pal.TextTertiary).Padding(6, 4)
					return
				}

				ui.Scroll(c).MaxHeight(148).FillWidth().Children(func() {
					ui.Column(c).FillWidth().Gap(2).Padding(2, 0, 2, 0).Children(func() {
						for idx, ref := range activeList {
							item := ref
							rowKey := fmt.Sprintf("links-row-%d-%d-%s", activeTab, idx, item.TargetID)
							rowBtn := ui.ButtonBase(c.Key(rowKey)).
								Label(item.Title).
								FillWidth().
								Padding(5, 6).
								Radius(6).
								Row().
								Gap(7).
								Justify(ui.Start).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer)
							hovered := rowBtn.Hovered()
							if hovered {
								rowBtn.Background(pal.BgHover)
							}
							linkCol := pal.Link
							if hovered {
								linkCol = pal.LinkHover
							}
							rowBtn.Children(func() {
								iconSVG := lucide.FileText()
								if item.Kind == refKindWhiteboard {
									iconSVG = lucide.PenTool()
								}
								ui.Icon(c, iconSVG).Size(13.5, 13.5).TextColor(linkCol).Shrink(0)
								ui.Text(c, item.Title).
									FontSize(13).
									FontWeight(400).
									TextColor(linkCol).
									Shrink(1).
									SingleLine()
								if item.Heading != "" {
									ui.Text(c, "#"+item.Heading).
										FontSize(12).
										TextColor(linkCol.Alpha(0.76)).
										Shrink(1).
										SingleLine()
								}
								if item.Kind == refKindWhiteboard {
									ui.Spacer(c)
									ui.Text(c, "白板").
										FontSize(11).
										TextColor(pal.TextTertiary).
										SingleLine()
								}
							})
							if rowBtn.Clicked() {
								a.openReferenceLink(noteID, item)
							}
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
			a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: item.TargetID})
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
		a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: item.TargetID})
	}
}
