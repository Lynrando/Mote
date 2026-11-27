package shell

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

func (a *App) renderHomeView(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	target state.NavTarget,
) {
	prefs := a.st.Prefs()
	sortMode := a.syncHomeSortMode(prefs)
	tree := buildWorkspaceTree(snap.Folders, snap.Notes, snap.Whiteboards)
	allDocs := state.BuildUnifiedDocs(snap)

	// Determine heading, subfolders, and unified document filter for NavHome / NavFolder / NavTag.
	var (
		heading    = "我的文档"
		subHeading = "静谧纸面 · 所思即所得"
		subFolders []*folderTreeNode
		filterOpts state.DocFilterOptions
		curFolder  *string
		folderMiss bool
	)

	switch target.Kind {
	case state.NavFolder:
		if node, ok := tree.ByID[target.ID]; ok {
			heading = node.Info.Name
			subHeading = node.Info.Path
			subFolders = node.Children
			filterOpts.FolderID = node.Info.ID
			id := node.Info.ID
			curFolder = &id
		} else {
			heading = "目录不存在"
			folderMiss = true
		}
	case state.NavTag:
		heading = "#" + target.ID
		subHeading = "包含该标签的所有文档"
		filterOpts.Tag = target.ID
	default:
		// NavHome: root folder stacks + unified stream of all active non-database notes and standalone whiteboards.
		subFolders = tree.RootFolders
	}

	q := strings.TrimSpace(a.homeFilterQuery)
	filterOpts.Query = q

	var docs []state.DocItem
	if !folderMiss {
		docs = state.FilterUnifiedDocs(allDocs, filterOpts)
		state.SortUnifiedDocs(docs, sortMode, prefs.ManualOrder)
	}

	ui.Scroll(c).Key("home-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 32, 48, 32).Children(func() {
			container := ui.Column(c).FillWidth().MaxWidth(1080).Gap(22)
			container.Children(func() {
				// Header band: title + inline search + sort switcher
				ui.Row(c).Key("home-hdr").FillWidth().AlignItems(ui.End).Justify(ui.SpaceBetween).Gap(16).Wrap().Children(func() {
					ui.Column(c).Gap(3).Children(func() {
						ui.Text(c, heading).FontSize(26).FontWeight(600).TextColor(pal.Text).SingleLine()
						ui.Text(c, fmt.Sprintf("%s · %d 份文档", subHeading, len(docs))).FontSize(12.5).TextColor(pal.TextTertiary).SingleLine()
					})

					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						field.SearchBar(c.Key("home-filter"), &a.homeFilterQuery, field.SearchBarProps{
							Placeholder: "筛选当前列表…",
							Size:        lobetheme.Small,
						}).Width(180)

						sortIdx := 0
						switch sortMode {
						case state.SortModeCreated:
							sortIdx = 1
						case state.SortModeTitle:
							sortIdx = 2
						case state.SortModeManual:
							sortIdx = 3
						}
						nextSort := sortIdx
						action.Segmented(c.Key("home-sort"), &nextSort, []string{"最近更新", "创建时间", "标题", "手动"}, action.SegmentedProps{
							Size: lobetheme.Small,
						})
						if nextSort != sortIdx {
							nextMode := state.SortModeUpdated
							switch nextSort {
							case 1:
								nextMode = state.SortModeCreated
							case 2:
								nextMode = state.SortModeTitle
							case 3:
								nextMode = state.SortModeManual
							}
							a.homeSortMode = nextMode
							a.unifiedUI().lastHomeSort = nextMode
							_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
								p.HomeSortMode = nextMode
							})
						}
					})
				})

				// --- Section 1: 「一叠纸」 3-Layer Frosted Folder Stack Cards ---
				if len(subFolders) > 0 && q == "" {
					ui.Column(c).Key("home-folders-sec").FillWidth().Gap(12).Children(func() {
						ui.Text(c, "目录").FontSize(12).FontWeight(600).TextColor(pal.TextTertiary)
						ui.Row(c).Key("home-folders-grid").FillWidth().Gap(18).Wrap().AlignItems(ui.Start).Children(func() {
							for _, fn := range subFolders {
								a.renderFolderPaperStackCard(c, pal, snap, fn)
							}
						})
					})
				}

				// --- Section 2: Unified 5:6 Paper Document & Whiteboard Cards Stream ---
				ui.Column(c).Key("home-notes-sec").FillWidth().Gap(12).Children(func() {
					if len(subFolders) > 0 && q == "" {
						ui.Text(c, "文档").FontSize(12).FontWeight(600).TextColor(pal.TextTertiary)
					}

					if len(docs) == 0 && len(subFolders) == 0 {
						display.Empty(c.Key("home-empty"), display.EmptyProps{
							Icon:        lucide.FileText(),
							Title:       "还没有文档",
							Description: "点击下方按钮新建笔记或白板，或按 ⌘N 立即开始创作。",
							Action: func() {
								ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
									if action.Button(c.Key("home-empty-new"), "+ 新建笔记", action.ButtonProps{
										Variant: action.Primary,
									}).Clicked() {
										a.createNoteInFolderAndOpen(curFolder)
									}
									if action.Button(c.Key("home-empty-new-wb"), "+ 新建白板", action.ButtonProps{
										Variant: action.Default,
									}).Clicked() {
										a.createWhiteboardInFolderAndOpen(curFolder)
									}
								})
							},
						})
						return
					}

					ui.Row(c).Key("home-notes-grid").FillWidth().Gap(16).Wrap().AlignItems(ui.Start).Children(func() {
						// Inline "+ 新建笔记 / 白板" dashed 5:6 paper card first for instant zero-friction creation
						a.renderNewNotePaperCard(c, pal, curFolder)

						for _, doc := range docs {
							if doc.Kind == state.DocKindWhiteboard {
								a.renderWhiteboardPaperCard(c, pal, doc, target.Kind != state.NavFolder)
							} else {
								a.renderNotePaperCard(c, pal, doc, target.Kind != state.NavFolder)
							}
						}
					})
				})
			})
		})
	})
}

// renderFolderPaperStackCard renders a Quiet.md 「一叠纸」 3-layer translucent frosted folder card
// with slight staggered back sheets, soft elevation shadow, preview titles (subfolders, notes,
// and whiteboards), accurate item count, and native note/whiteboard/folder drop.
func (a *App) renderFolderPaperStackCard(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot, node *folderTreeNode) {
	f := node.Info
	dropTarget := ui.Box(c).Key("home-fstack-"+f.ID).
		Width(220).
		Height(138)

	dropOver := false
	if payload, ok := ui.DragOver[state.DragNotePayload](dropTarget); ok && payload.NoteID != "" {
		dropOver = true
	}
	if payload, ok := ui.Drop[state.DragNotePayload](dropTarget); ok && payload.NoteID != "" {
		id := f.ID
		a.moveNoteToFolder(payload.NoteID, &id)
	}

	dropTarget.Children(func() {
		wbDrop := ui.Box(c).Key("home-fstack-wb-" + f.ID).Fill()
		if payload, ok := ui.DragOver[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
			dropOver = true
		}
		if payload, ok := ui.Drop[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
			id := f.ID
			a.moveWhiteboardToFolder(payload.WhiteboardID, &id)
		}

		wbDrop.Children(func() {
			folderDrop := ui.Box(c).Key("home-fstack-fld-" + f.ID).Fill()
			if payload, ok := ui.DragOver[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" && payload.FolderID != f.ID {
				dropOver = true
			}
			if payload, ok := ui.Drop[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" && payload.FolderID != f.ID {
				id := f.ID
				a.moveFolderToParent(payload.FolderID, &id)
			}

			folderDrop.Children(func() {
				// Layer 3 (furthest back frosted paper sheet, ZIndex 0)
				back2Bg := ui.RGBA(244, 245, 247, 0.92)
				back1Bg := ui.RGBA(250, 250, 251, 0.96)
				if pal.Dark {
					back2Bg = ui.RGBA(34, 34, 38, 0.88)
					back1Bg = ui.RGBA(40, 40, 44, 0.94)
				}
				ui.Box(c).Key("fstack-l3-"+f.ID).
					Absolute().
					Top(0).
					Left(12).
					Right(0).
					Bottom(12).
					ZIndex(0).
					Radius(12).
					Background(back2Bg).
					Border(0.75, pal.Border).
					IgnoreInput(true)

				// Layer 2 (middle frosted paper sheet, ZIndex 1)
				ui.Box(c).Key("fstack-l2-"+f.ID).
					Absolute().
					Top(5).
					Left(6).
					Right(6).
					Bottom(6).
					ZIndex(1).
					Radius(12).
					Background(back1Bg).
					Border(0.75, pal.Border).
					IgnoreInput(true)

				// Layer 1 (top interactive paper sheet, explicit ZIndex 2 above back sheets!)
				topCard := ui.ButtonBase(c.Key("fstack-top-"+f.ID)).
					Label(f.Name).
					Absolute().
					Top(10).
					Left(0).
					Right(10).
					Bottom(0).
					ZIndex(2).
					Padding(12, 14).
					Radius(12).
					Column().
					Justify(ui.Start).
					AlignItems(ui.Stretch).
					Gap(6).
					Background(pal.BgContainer).
					Border(0.75, pal.BorderStrong).
					Cursor(ui.CursorPointer)

				if dropOver {
					topCard.Border(1.5, pal.Primary).Background(pal.PrimarySoft)
				} else if topCard.Hovered() {
					topCard.Border(1, pal.Primary.Alpha(0.55))
				}
				if pal.Dark {
					topCard.Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.34))
				} else {
					topCard.Shadow(0, 3, 12, 0, ui.RGBA(15, 23, 42, 0.07))
				}

				// Folder stack card is also draggable (e.g. straight onto a whiteboard or another folder!)
				topCard.Drag(state.DragFolderPayload{FolderID: f.ID, Name: f.Name})

				totalItems := state.FolderItemCount(snap, f.ID)

				topCard.Children(func() {
					ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
						display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).TextColor(pal.Primary)
						ui.Text(c, f.Name).FontSize(14).FontWeight(600).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()
						display.Tag(c, fmt.Sprintf("%d 项", totalItems), display.TagProps{
							Variant: display.TagFilled,
							Size:    lobetheme.Small,
						})
					})

					// Preview up to 3 items inside this folder (subfolders, notes, and whiteboards)
					ui.Column(c).FillWidth().Grow(1).Gap(3).Padding(2, 0, 0, 0).Children(func() {
						if len(node.Notes) == 0 && len(node.Boards) == 0 && len(node.Children) == 0 {
							ui.Text(c, "空目录 · 拖入笔记或白板以整理").FontSize(11.5).TextColor(pal.TextTertiary).SingleLine()
							return
						}
						shown := 0
						for _, child := range node.Children {
							if shown >= 2 {
								break
							}
							ui.Text(c, "▸ "+child.Info.Name).FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
							shown++
						}
						for _, n := range node.Notes {
							if shown >= 3 {
								break
							}
							ui.Text(c, "· "+noteDisplayTitle(n.Title, n.Excerpt)).FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
							shown++
						}
						for _, wb := range node.Boards {
							if shown >= 3 {
								break
							}
							ui.Text(c, "◇ "+whiteboardDisplayTitle(wb.Title)).FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
							shown++
						}
					})
				})

				if topCard.Clicked() {
					a.selectedFolderID = f.ID
					a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: f.ID})
				}
			})
		})
	})
}

func (a *App) renderNewNotePaperCard(c *ui.Context, pal theme.Palette, folderID *string) {
	card := ui.Box(c).Key("home-new-card").
		Width(205).
		Height(246). // exact 5:6 paper card proportion
		Radius(12).
		Column().
		AlignItems(ui.Center).
		Justify(ui.Center).
		Gap(10).
		Padding(16).
		Background(pal.BgSubtle.Alpha(0.65)).
		Border(1, pal.BorderStrong).
		BorderStyle(ui.BorderDashed).
		Cursor(ui.CursorPointer)

	if card.Hovered() {
		card.Background(pal.PrimarySoft.Alpha(0.45)).Border(1, pal.Primary)
	}

	var wbClicked bool
	card.Children(func() {
		ui.Box(c).Size(36, 36).Radius(18).Background(pal.BgContainer).Border(0.5, pal.Border).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconMiddle}).TextColor(pal.Primary)
		})
		ui.Text(c, "新建笔记").FontSize(13.5).FontWeight(500).TextColor(pal.TextSecondary)
		display.Hotkey(c, "mod+n", display.HotkeyProps{Size: lobetheme.Small, Compact: true, Variant: display.HotkeyBorderless})

		wbBtn := ui.ButtonBase(c.Key("home-new-wb-btn")).
			Label("新建白板").
			Padding(5, 11).
			Radius(8).
			Row().
			Gap(5).
			AlignItems(ui.Center).
			Background(pal.BgContainer).
			Border(0.5, pal.Border).
			Cursor(ui.CursorPointer)
		if wbBtn.Hovered() {
			wbBtn.Background(pal.BgHover).Border(0.75, pal.Primary.Alpha(0.6))
		}
		wbBtn.Children(func() {
			display.Icon(c, lucide.PenTool(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextSecondary)
			ui.Text(c, "新建白板").FontSize(12).FontWeight(500).TextColor(pal.TextSecondary).SingleLine()
		})
		if wbBtn.Clicked() {
			wbClicked = true
			a.createWhiteboardInFolderAndOpen(folderID)
		}
	})
	if !wbClicked && card.Clicked() {
		a.createNoteInFolderAndOpen(folderID)
	}
}

// renderNotePaperCard renders one Quiet.md 5:6 paper document card with cover thumbnail,
// line-preserving multi-line excerpt, tags, timestamp, pin star, hover quick actions, and native drag.
func (a *App) renderNotePaperCard(c *ui.Context, pal theme.Palette, n state.DocItem, showFolder bool) {
	title := n.DisplayTitle()
	card := ui.Box(c).Key("home-card-"+n.ID).
		Width(205).
		Height(246). // exact 5:6 ratio
		Radius(12).
		Background(pal.BgContainer).
		Border(0.75, pal.Border).
		Clip().
		Column().
		Cursor(ui.CursorPointer)

	hovered := card.Hovered()
	if hovered {
		card.Border(1, pal.Primary.Alpha(0.55))
		if pal.Dark {
			card.Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.38))
		} else {
			card.Shadow(0, 6, 18, 0, ui.RGBA(15, 23, 42, 0.08))
		}
	} else {
		if pal.Dark {
			card.Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.25))
		} else {
			card.Shadow(0, 2, 8, 0, ui.RGBA(15, 23, 42, 0.04))
		}
	}

	// Native drag payload so user can drag cards into sidebar folders, folder stacks, or whiteboards!
	card.Drag(state.DragNotePayload{
		NoteID:     n.ID,
		Title:      title,
		FolderPath: n.FolderPath,
		Excerpt:    n.Excerpt,
	})

	var actionClicked bool

	card.Children(func() {
		// Optional top cover image thumbnail (non-blocking CAS bitmap cache)
		hasCover := strings.TrimSpace(n.CoverBlobHash) != ""
		if hasCover {
			bmp := a.st.GetBlobBitmap(n.CoverBlobHash, 400)
			coverBox := ui.Box(c).FillWidth().Height(86).Background(pal.BgSubtle).Clip()
			coverBox.Children(func() {
				if bmp != nil {
					ui.Image(c, bmp).Fill().Fit(ui.Cover)
				} else {
					ui.Row(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
					})
				}
			})
		}

		// Paper body area
		ui.Column(c).FillWidth().Grow(1).Shrink(1).Padding(12, 13, 10, 13).Gap(6).Children(func() {
			// Title row + pin/hover actions
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()

				if hovered || n.Pinned {
					pinBtn := action.ActionIcon(c.Key("card-pin-"+n.ID), lucide.Star(), action.ActionIconProps{
						Size:      lobetheme.Small,
						GlyphSize: 12,
						BlockSize: 20,
						Active:    n.Pinned,
						Title:     "置顶",
					})
					if n.Pinned {
						pinBtn.TextColor(pal.Warning)
					}
					if pinBtn.Clicked() {
						actionClicked = true
						a.toggleNotePin(n.ID, n.Pinned)
					}
				}
				if hovered {
					delBtn := action.ActionIcon(c.Key("card-del-"+n.ID), lucide.Trash2(), action.ActionIconProps{
						Size:      lobetheme.Small,
						GlyphSize: 12,
						BlockSize: 20,
						Danger:    true,
						Title:     "移入回收站",
					})
					if delBtn.Clicked() {
						actionClicked = true
						a.deleteNoteToTrash(n.ID)
					}
				}
			})

			// Line-preserving multi-line excerpt
			maxLines := 5
			if hasCover {
				maxLines = 2
			}
			lines := splitExcerptLines(n.Excerpt, maxLines)
			ui.Column(c).FillWidth().Grow(1).Shrink(1).Gap(2).Clip().Children(func() {
				if len(lines) == 0 {
					ui.Text(c, "空白文档").FontSize(12).TextColor(pal.TextTertiary)
					return
				}
				for idx, ln := range lines {
					ui.Text(c, ln).Key(fmt.Sprintf("ex-%s-%d", n.ID, idx)).
						FontSize(12).
						LineHeight(1.42).
						TextColor(pal.TextSecondary).
						SingleLine()
				}
			})

			// Tags row (up to 3 chips)
			if len(n.Tags) > 0 {
				ui.Row(c).FillWidth().Gap(4).Wrap().Children(func() {
					limit := min(len(n.Tags), 3)
					for i := 0; i < limit; i++ {
						tg := n.Tags[i]
						display.Tag(c.Key(fmt.Sprintf("card-tag-%s-%d", n.ID, i)), "#"+truncateRunes(tg, 10), display.TagProps{
							Variant: display.TagFilled,
							Size:    lobetheme.Small,
						})
					}
				})
			}

			// Footer line: updated time + optional folder path
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Padding(2, 0, 0, 0).Children(func() {
				ui.Text(c, formatRelativeTime(n.UpdatedAt)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
				if showFolder && strings.TrimSpace(n.FolderPath) != "" {
					ui.Text(c, truncateRunes(n.FolderPath, 14)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
				}
			})
		})
	})

	if !actionClicked && card.Clicked() {
		a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: n.ID})
	}
}
