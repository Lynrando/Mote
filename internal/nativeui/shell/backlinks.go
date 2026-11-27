package shell

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// renderBacklinksSection renders the quiet bottom section showing incoming bidirectional
// note backlinks AND standalone whiteboards containing this note ("所在白板").
// Strictly renders zero placeholder / zero height when both lists are empty.
func (a *App) renderBacklinksSection(
	c *ui.Context,
	pal theme.Palette,
	paperW float32,
	noteID string,
	attachedBoards []model.WhiteboardSummary,
) {
	a.mu.Lock()
	var backlinks []noteops.BacklinkItem
	if a.noteBacklinksID == noteID {
		backlinks = append([]noteops.BacklinkItem{}, a.noteBacklinks...)
	}
	a.mu.Unlock()

	// Strict zero-footprint rule: if neither backlinks nor attached whiteboards exist, render nothing.
	if len(backlinks) == 0 && len(attachedBoards) == 0 {
		return
	}

	section := ui.Column(c).Key("note-backlinks-sec-"+noteID).
		FillWidth().
		MaxHeight(210).
		Background(pal.BgPaper).
		BorderWidth(0.5, 0, 0, 0).
		BorderColor(pal.BorderSubtle).
		AlignItems(ui.Center)

	section.Children(func() {
		ui.Scroll(c).FillWidth().MaxWidth(paperW+56).Padding(12, 28, 16, 28).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				// 1. 「所在白板」 pills (filter: !wb.IsEmbedded && slices.Contains(wb.AttachedNoteIDs, noteID))
				if len(attachedBoards) > 0 {
					ui.Column(c).Key("bl-boards-sec").FillWidth().Gap(6).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							display.Icon(c, lucide.Frame(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
							ui.Text(c, fmt.Sprintf("所在白板 (%d)", len(attachedBoards))).FontSize(11.5).FontWeight(600).TextColor(pal.TextTertiary)
						})
						ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
							for _, wb := range attachedBoards {
								board := wb
								chip := ui.ButtonBase(c.Key("bl-wb-"+board.ID)).
									Label(whiteboardDisplayTitle(board.Title)).
									Padding(5, 10).
									Radius(8).
									Row().
									Gap(6).
									AlignItems(ui.Center).
									Background(pal.BgSubtle).
									Border(0.5, pal.Border).
									Cursor(ui.CursorPointer)
								if chip.Hovered() {
									chip.Background(pal.PrimarySoft).Border(0.75, pal.Primary)
								}
								chip.Children(func() {
									display.Icon(c, lucide.Frame(), display.IconProps{Size: display.IconSmall}).TextColor(pal.Primary)
									ui.Text(c, whiteboardDisplayTitle(board.Title)).FontSize(12.5).FontWeight(500).TextColor(pal.Text).SingleLine()
									if board.ElementCount > 0 {
										ui.Text(c, fmt.Sprintf("· %d 元素", board.ElementCount)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
									}
									display.Icon(c, lucide.ArrowUpRight(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
								})
								if chip.Clicked() {
									a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: board.ID})
								}
							}
						})
					})
				}

				// 2. Incoming Bidirectional Backlinks Cards
				if len(backlinks) > 0 {
					ui.Column(c).Key("bl-links-sec").FillWidth().Gap(6).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							display.Icon(c, lucide.Link2(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
							ui.Text(c, fmt.Sprintf("反向链接 (%d)", len(backlinks))).FontSize(11.5).FontWeight(600).TextColor(pal.TextTertiary)
						})
						ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
							for idx, bl := range backlinks {
								item := bl
								title := noteDisplayTitle(item.Title, item.Excerpt)
								card := ui.ButtonBase(c.Key(fmt.Sprintf("bl-card-%d-%s", idx, item.NoteID))).
									Label(title).
									MinWidth(220).
									MaxWidth(340).
									Grow(1).
									Padding(8, 11).
									Radius(8).
									Column().
									Gap(3).
									Background(pal.BgSubtle).
									Border(0.5, pal.Border).
									Cursor(ui.CursorPointer)
								if card.Hovered() {
									card.Background(pal.BgHover).Border(0.75, pal.Primary.Alpha(0.5))
								}
								card.Children(func() {
									ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
										display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextSecondary)
										ui.Text(c, title).FontSize(12.5).FontWeight(500).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()
										if strings.TrimSpace(item.FolderPath) != "" {
											ui.Text(c, truncateRunes(item.FolderPath, 14)).FontSize(10.5).TextColor(pal.TextTertiary).SingleLine()
										}
									})
									snippet := strings.TrimSpace(item.Context)
									if snippet == "" {
										snippet = strings.TrimSpace(item.Excerpt)
									}
									if snippet != "" {
										ui.Text(c, truncateRunes(snippet, 72)).FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
									}
								})
								if card.Clicked() {
									a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: item.NoteID})
								}
							}
						})
					})
				}
			})
		})
	})
}
