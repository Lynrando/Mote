package shell

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// unifiedUIState stores per-App transient menu/rename UI flags for unified
// document controls without modifying App's struct layout in app.go.
type unifiedUIState struct {
	sbNewMenuOpen     bool
	sbTreeNewMenuOpen bool
	topNewMenuOpen    bool
	wbRenameFocus     bool
	homeSortSynced    bool
	lastHomeSort      string
}

var (
	unifiedUIMu  sync.Mutex
	unifiedUIMap = make(map[*App]*unifiedUIState)
)

func (a *App) unifiedUI() *unifiedUIState {
	unifiedUIMu.Lock()
	defer unifiedUIMu.Unlock()
	u, ok := unifiedUIMap[a]
	if !ok {
		u = &unifiedUIState{}
		unifiedUIMap[a] = u
	}
	return u
}

func docKindIcon(kind state.DocKind) *ui.SVG {
	if kind == state.DocKindWhiteboard {
		return lucide.PenTool()
	}
	return lucide.FileText()
}

func currentTargetFolderID(target state.NavTarget) *string {
	if target.Kind == state.NavFolder && strings.TrimSpace(target.ID) != "" {
		id := target.ID
		return &id
	}
	return nil
}

func (a *App) recordLastCreatedKind(kind state.DocKind) {
	if a.st == nil {
		return
	}
	k := state.QuickCreateNote
	if kind == state.DocKindWhiteboard {
		k = state.QuickCreateWhiteboard
	}
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.LastCreatedKind = k
	})
}

func (a *App) createNoteInFolderAndOpen(folderID *string) {
	a.createBlankNoteAndOpen(folderID, nil)
	a.recordLastCreatedKind(state.DocKindNote)
}

func (a *App) createWhiteboardInFolderAndOpen(folderID *string) {
	a.createWhiteboardAndOpen(folderID)
	a.recordLastCreatedKind(state.DocKindWhiteboard)
}

func (a *App) createQuickDocAndOpen(folderID *string) {
	if a.st != nil && a.st.Prefs().EffectiveQuickCreateKind() == state.DocKindWhiteboard {
		a.createWhiteboardInFolderAndOpen(folderID)
		return
	}
	a.createNoteInFolderAndOpen(folderID)
}

func newDocMenuItems(allowFolder bool) []overlay.MenuItem {
	items := []overlay.MenuItem{
		{Key: "new_note", Label: "新建笔记", Icon: lucide.FilePlus(), Hotkey: "mod+n"},
		{Key: "new_wb", Label: "新建白板", Icon: lucide.PenTool()},
	}
	if allowFolder {
		items = append(items,
			overlay.MenuItem{Divider: true},
			overlay.MenuItem{Key: "new_folder", Label: "新建目录", Icon: lucide.FolderPlus()},
		)
	}
	return items
}

func (a *App) handleNewDocMenuChoice(choice string, folderID *string) {
	switch choice {
	case "new_note":
		a.createNoteInFolderAndOpen(folderID)
	case "new_wb":
		a.createWhiteboardInFolderAndOpen(folderID)
	case "new_folder":
		a.openCreateFolderModal(folderID)
	}
}

func (a *App) moveWhiteboardToFolder(wbID string, folderID *string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(wbID) == "" {
		return
	}
	in := noteops.UpdateWhiteboardInput{
		FolderID:    folderID,
		HasFolderID: true,
	}
	if _, err := ops.UpdateWhiteboard(context.Background(), wbID, in); err != nil {
		a.pushToast(feedback.ToastProps{Title: "移动白板失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	if folderID != nil && *folderID != "" {
		a.folderOpen[*folderID] = true
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "已移动白板", Type: feedback.ToastSuccess, Timeout: 2 * time.Second})
}

func (a *App) startRenameWhiteboard(wbID, currentTitle string) {
	a.wbRenamingID = wbID
	a.wbRenamingText = whiteboardDisplayTitle(currentTitle)
	a.unifiedUI().wbRenameFocus = true
	a.st.Invalidate()
}

func (a *App) commitRenameWhiteboard() {
	id := a.wbRenamingID
	name := strings.TrimSpace(a.wbRenamingText)
	a.wbRenamingID = ""
	a.wbRenamingText = ""
	a.unifiedUI().wbRenameFocus = false
	if id == "" || name == "" {
		return
	}
	a.saveWhiteboardTitle(id, name)
}

func (a *App) syncHomeSortMode(prefs state.UIPrefs) string {
	u := a.unifiedUI()
	prefMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)
	if !u.homeSortSynced {
		u.homeSortSynced = true
		if a.homeSortMode == "" || a.homeSortMode == state.SortModeUpdated {
			a.homeSortMode = prefMode
		}
		u.lastHomeSort = a.homeSortMode
		return state.NormalizeHomeSortMode(a.homeSortMode)
	}
	// Respect direct programmatic updates to a.homeSortMode as well as persisted prefs.
	if a.homeSortMode != u.lastHomeSort {
		u.lastHomeSort = a.homeSortMode
		return state.NormalizeHomeSortMode(a.homeSortMode)
	}
	a.homeSortMode = prefMode
	u.lastHomeSort = prefMode
	return prefMode
}

func unifiedDocsInFolder(allDocs []state.DocItem, folderID string, sortMode string, manualOrder []string) []state.DocItem {
	opts := state.DocFilterOptions{}
	if strings.TrimSpace(folderID) == "" {
		opts.RootOnly = true
	} else {
		opts.FolderID = folderID
	}
	docs := state.FilterUnifiedDocs(allDocs, opts)
	state.SortUnifiedDocs(docs, sortMode, manualOrder)
	return docs
}

func unifiedPinnedDocs(allDocs []state.DocItem, sortMode string, manualOrder []string) []state.DocItem {
	docs := state.FilterUnifiedDocs(allDocs, state.DocFilterOptions{FavoritesOnly: true})
	state.SortUnifiedDocs(docs, sortMode, manualOrder)
	return docs
}

func (a *App) renderUnifiedSidebarDocRow(
	c *ui.Context,
	pal theme.Palette,
	key string,
	doc state.DocItem,
	depth int,
	active bool,
) {
	if doc.Kind == state.DocKindWhiteboard {
		a.renderSidebarUnifiedWhiteboardRow(c, pal, key, doc, depth, active)
		return
	}
	a.renderSidebarUnifiedNoteRow(c, pal, key, doc, depth, active)
}

func (a *App) renderSidebarUnifiedNoteRow(
	c *ui.Context,
	pal theme.Palette,
	key string,
	doc state.DocItem,
	depth int,
	active bool,
) {
	indent := 12 + float32(depth)*14
	title := doc.DisplayTitle()

	row := ui.ButtonBase(c.Key(key)).
		Label(title).
		FillWidth().
		Height(27).
		Padding(0, 8, 0, indent).
		Radius(7).
		Row().
		Gap(6).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)

	// Native ui.Drag with state.DragNotePayload -> move across folders OR drop onto whiteboard canvas!
	row.Drag(state.DragNotePayload{
		NoteID:     doc.ID,
		Title:      title,
		FolderPath: doc.FolderPath,
		Excerpt:    doc.Excerpt,
	})

	if active {
		row.Background(pal.BgActive)
	} else if row.Hovered() {
		row.Background(pal.BgHover)
	}

	row.Children(func() {
		icCol := pal.TextTertiary
		fgCol := pal.TextSecondary
		if active {
			icCol = pal.Primary
			fgCol = pal.Text
		}
		ui.Icon(c, lucide.FileText()).FontSize(13).TextColor(icCol)
		ui.Text(c, title).FontSize(12.5).TextColor(fgCol).Grow(1).Shrink(1).SingleLine()
		if doc.Pinned {
			ui.Icon(c, lucide.Star()).FontSize(11).TextColor(pal.Warning)
		}
	})

	pinLabel := "置顶 / 收藏"
	if doc.Pinned {
		pinLabel = "取消置顶"
	}
	menuItems := []overlay.MenuItem{
		{Key: "pin", Label: pinLabel, Icon: lucide.Star()},
	}
	if doc.FolderID != nil && *doc.FolderID != "" {
		menuItems = append(menuItems, overlay.MenuItem{Key: "move_root", Label: "移至根目录", Icon: lucide.FolderUp()})
	}
	menuItems = append(menuItems,
		overlay.MenuItem{Divider: true},
		overlay.MenuItem{Key: "delete", Label: "移入回收站", Icon: lucide.Trash2(), Danger: true},
	)
	switch overlay.ContextMenu(c.Key(key+"-ctx"), row, overlay.DropdownMenuProps{Items: menuItems}) {
	case "pin":
		a.toggleNotePin(doc.ID, doc.Pinned)
	case "move_root":
		a.moveNoteToFolder(doc.ID, nil)
	case "delete":
		a.deleteNoteToTrash(doc.ID)
	}

	if row.Clicked() {
		a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: doc.ID})
	}
}

func (a *App) renderSidebarUnifiedWhiteboardRow(
	c *ui.Context,
	pal theme.Palette,
	key string,
	doc state.DocItem,
	depth int,
	active bool,
) {
	indent := 12 + float32(depth)*14
	title := doc.DisplayTitle()
	renaming := a.wbRenamingID == doc.ID
	u := a.unifiedUI()

	row := ui.ButtonBase(c.Key(key)).
		Label(title).
		FillWidth().
		Height(27).
		Padding(0, 8, 0, indent).
		Radius(7).
		Row().
		Gap(6).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)

	if !renaming {
		row.Drag(state.DragWhiteboardPayload{
			WhiteboardID: doc.ID,
			Title:        title,
			FolderPath:   doc.FolderPath,
		})
	}

	if active {
		row.Background(pal.BgActive)
	} else if row.Hovered() {
		row.Background(pal.BgHover)
	}

	row.Children(func() {
		icCol := pal.TextTertiary
		fgCol := pal.TextSecondary
		if active {
			icCol = pal.Primary
			fgCol = pal.Text
		}
		ui.Icon(c, lucide.PenTool()).FontSize(13).TextColor(icCol)
		if renaming {
			inp := ui.TextInputBase(c.Key(key+"-rename"), &a.wbRenamingText).
				Grow(1).
				Shrink(1).
				MinWidth(40).
				Height(21).
				PaddingX(4).
				Radius(4).
				Background(pal.BgContainer).
				Border(1, pal.Primary).
				FontSize(12.5).
				TextColor(pal.Text).
				FocusRing(false)
			if u.wbRenameFocus {
				inp.Focus()
				u.wbRenameFocus = false
			}
			if inp.Shortcut(0, ui.KeyEscape) {
				a.wbRenamingID = ""
				a.wbRenamingText = ""
			} else if inp.Submitted() || inp.FocusLeft() {
				a.commitRenameWhiteboard()
			}
		} else {
			ui.Text(c, title).FontSize(12.5).TextColor(fgCol).Grow(1).Shrink(1).SingleLine()
			if doc.Pinned {
				ui.Icon(c, lucide.Star()).FontSize(11).TextColor(pal.Warning)
			}
		}
	})

	pinLabel := "置顶 / 收藏"
	if doc.Pinned {
		pinLabel = "取消置顶"
	}
	menuItems := []overlay.MenuItem{
		{Key: "pin", Label: pinLabel, Icon: lucide.Star()},
		{Key: "rename", Label: "重命名", Icon: lucide.Pencil()},
	}
	if doc.FolderID != nil && *doc.FolderID != "" {
		menuItems = append(menuItems, overlay.MenuItem{Key: "move_root", Label: "移至根目录", Icon: lucide.FolderUp()})
	}
	menuItems = append(menuItems,
		overlay.MenuItem{Divider: true},
		overlay.MenuItem{Key: "delete", Label: "移入回收站", Icon: lucide.Trash2(), Danger: true},
	)
	switch overlay.ContextMenu(c.Key(key+"-ctx"), row, overlay.DropdownMenuProps{Items: menuItems}) {
	case "pin":
		a.toggleWhiteboardPin(doc.ID, doc.Pinned)
	case "rename":
		a.startRenameWhiteboard(doc.ID, title)
	case "move_root":
		a.moveWhiteboardToFolder(doc.ID, nil)
	case "delete":
		a.deleteWhiteboardToTrash(doc.ID)
	}

	if !renaming && row.Clicked() {
		a.syncWhiteboardHeader(doc.ID)
		a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: doc.ID})
	}
}

// renderWhiteboardPaperCard renders a standalone whiteboard as a Quiet.md 5:6 paper card
// alongside ordinary notes in Home and Folder views, complete with vector thumbnail preview,
// inline rename, pin/hover actions, drag-to-folder, and click-to-open canvas.
func (a *App) renderWhiteboardPaperCard(c *ui.Context, pal theme.Palette, doc state.DocItem, showFolder bool) {
	title := doc.DisplayTitle()
	renaming := a.wbRenamingID == doc.ID
	u := a.unifiedUI()

	card := ui.Box(c).Key("home-wb-card-"+doc.ID).
		Width(205).
		Height(246). // exact 5:6 paper card proportion matching renderNotePaperCard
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

	if !renaming {
		card.Drag(state.DragWhiteboardPayload{
			WhiteboardID: doc.ID,
			Title:        title,
			FolderPath:   doc.FolderPath,
		})
	}

	var actionClicked bool

	card.Children(func() {
		// Top vector thumbnail surface
		thumbBox := ui.Box(c).FillWidth().Height(134).Background(pal.WhiteboardBg).
			BorderWidth(0, 0, 0.5, 0).BorderColor(pal.BorderSubtle).Clip()

		thumbSVG := a.parsedWhiteboardThumbSVG(doc.ID, doc.ThumbnailSVG, pal.Dark)
		thumbBox.Children(func() {
			if thumbSVG != nil {
				ui.Box(c).Fill().Padding(8).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Image(c, thumbSVG).Fill().Fit(ui.Contain)
				})
			} else {
				ui.Box(c).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
					step := float32(16)
					for y := r.Y + 10; y < r.Y+r.H-6; y += step {
						for x := r.X + 10; x < r.X+r.W-6; x += step {
							p.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: 1.5}, pal.WhiteboardDot, 1)
						}
					}
				})
				ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
					AlignItems(ui.Center).Justify(ui.Center).Gap(4).IgnoreInput(true).Children(func() {
					display.Icon(c, lucide.PenTool(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
					ui.Text(c, "空白画布").FontSize(11).TextColor(pal.TextTertiary)
				})
			}
		})

		// Bottom paper metadata body
		ui.Column(c).FillWidth().Grow(1).Shrink(1).Padding(10, 12, 10, 12).Gap(5).Justify(ui.SpaceBetween).Children(func() {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				// Title row + pin/hover actions
				ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.PenTool()).FontSize(12.5).TextColor(pal.TextTertiary)
					if renaming {
						actionClicked = true
						inp := ui.TextInputBase(c.Key("home-wb-rename-"+doc.ID), &a.wbRenamingText).
							Grow(1).
							Shrink(1).
							MinWidth(40).
							Height(22).
							PaddingX(5).
							Radius(4).
							Background(pal.BgSubtle).
							Border(1, pal.Primary).
							FontSize(12.5).
							TextColor(pal.Text).
							FocusRing(false)
						if u.wbRenameFocus {
							inp.Focus()
							u.wbRenameFocus = false
						}
						if inp.Shortcut(0, ui.KeyEscape) {
							a.wbRenamingID = ""
							a.wbRenamingText = ""
						} else if inp.Submitted() || inp.FocusLeft() {
							a.commitRenameWhiteboard()
						}
					} else {
						ui.Text(c, title).FontSize(13.5).FontWeight(600).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()

						if hovered || doc.Pinned {
							pinBtn := action.ActionIcon(c.Key("home-wb-pin-"+doc.ID), lucide.Star(), action.ActionIconProps{
								Size:      lobetheme.Small,
								GlyphSize: 12,
								BlockSize: 20,
								Active:    doc.Pinned,
								Title:     "置顶",
							})
							if doc.Pinned {
								pinBtn.TextColor(pal.Warning)
							}
							if pinBtn.Clicked() {
								actionClicked = true
								a.toggleWhiteboardPin(doc.ID, doc.Pinned)
							}
						}
						if hovered {
							if action.ActionIcon(c.Key("home-wb-renbtn-"+doc.ID), lucide.Pencil(), action.ActionIconProps{
								Size:      lobetheme.Small,
								GlyphSize: 12,
								BlockSize: 20,
								Title:     "重命名",
							}).Clicked() {
								actionClicked = true
								a.startRenameWhiteboard(doc.ID, title)
							}
							if action.ActionIcon(c.Key("home-wb-del-"+doc.ID), lucide.Trash2(), action.ActionIconProps{
								Size:      lobetheme.Small,
								GlyphSize: 12,
								BlockSize: 20,
								Danger:    true,
								Title:     "移入回收站",
							}).Clicked() {
								actionClicked = true
								a.deleteWhiteboardToTrash(doc.ID)
							}
						}
					}
				})

				meta := fmt.Sprintf("%d 元素", doc.ElementCount)
				if len(doc.AttachedNoteIDs) > 0 {
					meta += fmt.Sprintf(" · %d 篇笔记", len(doc.AttachedNoteIDs))
				}
				ui.Text(c, meta).FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
			})

			// Footer line: updated time + optional folder path
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
				ui.Text(c, formatRelativeTime(doc.UpdatedAt)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
				if showFolder && strings.TrimSpace(doc.FolderPath) != "" {
					ui.Text(c, truncateRunes(doc.FolderPath, 14)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
				}
			})
		})
	})

	pinLabel := "置顶 / 收藏"
	if doc.Pinned {
		pinLabel = "取消置顶"
	}
	menuItems := []overlay.MenuItem{
		{Key: "open", Label: "打开白板", Icon: lucide.PenTool()},
		{Key: "pin", Label: pinLabel, Icon: lucide.Star()},
		{Key: "rename", Label: "重命名", Icon: lucide.Pencil()},
	}
	if doc.FolderID != nil && *doc.FolderID != "" {
		menuItems = append(menuItems, overlay.MenuItem{Key: "move_root", Label: "移至根目录", Icon: lucide.FolderUp()})
	}
	menuItems = append(menuItems,
		overlay.MenuItem{Divider: true},
		overlay.MenuItem{Key: "delete", Label: "移入回收站", Icon: lucide.Trash2(), Danger: true},
	)
	switch overlay.ContextMenu(c.Key("home-wb-ctx-"+doc.ID), card, overlay.DropdownMenuProps{Items: menuItems}) {
	case "open":
		actionClicked = true
		a.syncWhiteboardHeader(doc.ID)
		a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: doc.ID})
	case "pin":
		actionClicked = true
		a.toggleWhiteboardPin(doc.ID, doc.Pinned)
	case "rename":
		actionClicked = true
		a.startRenameWhiteboard(doc.ID, title)
	case "move_root":
		actionClicked = true
		a.moveWhiteboardToFolder(doc.ID, nil)
	case "delete":
		actionClicked = true
		a.deleteWhiteboardToTrash(doc.ID)
	}

	if !actionClicked && !renaming && card.Clicked() {
		a.syncWhiteboardHeader(doc.ID)
		a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: doc.ID})
	}
}
