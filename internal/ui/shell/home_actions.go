package shell

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func (hs *homeViewState) toggleSelected(key string) {
	if hs.selectedKeys == nil {
		hs.selectedKeys = make(map[string]bool)
	}
	if hs.selectedKeys[key] {
		delete(hs.selectedKeys, key)
	} else {
		hs.selectedKeys[key] = true
	}
	hs.selVer++
}

func (hs *homeViewState) exitBatchMode() {
	hs.batchMode = false
	hs.batchMoveOpen = false
	if len(hs.selectedKeys) > 0 {
		clear(hs.selectedKeys)
		hs.selVer++
	}
}

func (hs *homeViewState) closeMenus() {
	hs.sortMenuOpen = false
	hs.cardMenuOpen = false
	hs.cardMenuKey = ""
	hs.tagMenuOpen = false
	hs.tagMenuName = ""
}

func (hs *homeViewState) selectedItems(items []homeGalleryItem) []homeGalleryItem {
	if len(hs.selectedKeys) == 0 {
		return nil
	}
	out := make([]homeGalleryItem, 0, len(hs.selectedKeys))
	for _, it := range items {
		if hs.selectedKeys[it.Key] {
			out = append(out, it)
		}
	}
	return out
}

// --- 5. Floating Centered Bottom Batch Action design.Toolbar & Batch Mutations ---

func (a *App) renderHomeBatchToolbar(
	c *ui.Context,
	allItems []homeGalleryItem,
	selectedItems []homeGalleryItem,
	viewMode string,
) {
	hs := a.homeState()
	selCount := len(selectedItems)
	allSelected := len(allItems) > 0 && selCount == len(allItems)

	docCount := 0
	allDocsPinned := true
	for _, it := range selectedItems {
		if it.Kind == homeItemDoc {
			docCount++
			if !it.Doc.Pinned {
				allDocsPinned = false
			}
		}
	}
	if docCount == 0 {
		allDocsPinned = false
	}

	favLabel := "Add to Favorites"
	targetPin := true
	if allDocsPinned {
		favLabel = "Remove from Favorites"
		targetPin = false
	}
	selAllLabel := "Select all"
	if allSelected {
		selAllLabel = "Deselect all"
	}

	availW := a.homeAvailableWidth(c, a.st.Prefs())
	compact := availW < 760
	tight := availW < 620
	countText := fmt.Sprintf("%d selected", selCount)
	countMinW := float32(84)
	favText := favLabel
	favMinW := float32(164)
	moveText := "Move"
	hideText := "Hide"
	deleteText := "Move to Trash"
	selAllText := selAllLabel
	selAllMinW := float32(96)
	if compact {
		countText = fmt.Sprintf("%d", selCount)
		countMinW = 28
		if allDocsPinned {
			favText = "Unfavorite"
		} else {
			favText = "Favorite"
		}
		favMinW = 0
		deleteText = "Trash"
		if allSelected {
			selAllText = "None"
		} else {
			selAllText = "All"
		}
		selAllMinW = 0
	}
	if tight {
		favText = ""
		moveText = ""
		hideText = ""
	}

	bar := design.NewToolbar("home-batch-toolbar").
		Transition(design.TransitionBatchBar()).
		Render(c, func(c *ui.Context) {
			ui.Text(c, countText).
				SingleLine().
				MinWidth(countMinW).
				Padding(0, 6).
				Font(theme.UIFamily()).
				FontSize(design.TextSM).
				FontWeight(600).
				TextColor(design.ColorForeground())

			design.ButtonGroupSeparator(c)

			favBtn := design.GhostButton("home-batch-fav").
				Size(design.ButtonTool).
				Icon("star").
				Label(favText).
				Disabled(docCount == 0).
				OnClick(func() { a.batchSetHomePinned(selectedItems, targetPin) })
			if favMinW > 0 {
				favBtn.MinWidth(favMinW)
			}
			if docCount == 0 {
				favBtn.Tooltip("Only notes and canvases can be favorited")
			} else if compact {
				favBtn.Tooltip(favLabel)
			}
			favBtn.Render(c)

			moveBtn := design.GhostButton("home-batch-move").
				Size(design.ButtonTool).
				Icon("folder-input").
				Label(moveText).
				Disabled(selCount == 0).
				OnClick(func() {
					hs.closeMenus()
					hs.batchMoveQuery = ""
					hs.batchMoveSelectedIdx = 0
					hs.batchMoveScrollToSel = false
					hs.batchMoveFocus = true
					hs.batchMoveOpen = true
				})
			if tight {
				moveBtn.Tooltip("Move")
			}
			moveBtn.Render(c)

			hideBtn := design.GhostButton("home-batch-hide").
				Size(design.ButtonTool).
				Icon("eye-off").
				Label(hideText).
				Disabled(selCount == 0).
				OnClick(func() { a.batchHideHomeItems(selectedItems) })
			if tight {
				hideBtn.Tooltip("Hide")
			}
			hideBtn.Render(c)

			delBtn := design.DestructiveButton("home-batch-delete").
				Size(design.ButtonTool).
				Icon("bin").
				Label(deleteText).
				Disabled(selCount == 0).
				OnClick(func() { a.batchDeleteHomeItemsToTrash(selectedItems) })
			if compact {
				delBtn.Tooltip("Move to Trash")
			}
			delBtn.Render(c)

			design.ButtonGroupSeparator(c)

			// In List view the table header already displays a select-all checkbox;
			// avoid duplicating Select all simultaneously in the floating batch bar.
			if viewMode != state.HomeViewList {
				saBtn := design.GhostButton("home-batch-select-all").
					Size(design.ButtonTool).
					Label(selAllText).
					Disabled(len(allItems) == 0).
					OnClick(func() {
						if allSelected {
							clear(hs.selectedKeys)
						} else {
							for _, it := range allItems {
								hs.selectedKeys[it.Key] = true
							}
						}
						hs.selVer++
					})
				if selAllMinW > 0 {
					saBtn.MinWidth(selAllMinW)
				}
				if compact {
					saBtn.Tooltip(selAllLabel)
				}
				saBtn.Render(c)
			}

			design.OutlineButton("home-batch-cancel").
				Size(design.ButtonTool).
				Label("Cancel").
				OnClick(func() { hs.exitBatchMode() }).
				Render(c)
		})
	bar.MaxWidth(max(320, availW-24))
}

func (a *App) batchSetHomePinned(items []homeGalleryItem, pin bool) {
	ops := a.st.NoteOps()
	if ops == nil || len(items) == 0 {
		return
	}
	next := model.FlexBool(pin)
	updated := 0
	failed := 0
	var lastErr error
	type prevPinEntry struct {
		kind state.DocKind
		id   string
		prev bool
	}
	prevEntries := make([]prevPinEntry, 0, len(items))
	for _, it := range items {
		if it.Kind != homeItemDoc {
			continue
		}
		var err error
		if it.Doc.Kind == state.DocKindWhiteboard {
			_, err = ops.UpdateWhiteboard(context.Background(), it.Doc.ID, noteops.UpdateWhiteboardInput{Pinned: &next})
			if err == nil && a.wbID == it.Doc.ID {
				a.wbPinned = pin
			}
		} else {
			_, err = ops.UpdateNote(context.Background(), it.Doc.ID, noteops.UpdateNoteInput{Pinned: &next})
			if err == nil {
				a.mu.Lock()
				if a.activeNote != nil && a.activeNote.ID == it.Doc.ID {
					cp := *a.activeNote
					cp.Pinned = pin
					a.activeNote = &cp
				}
				a.mu.Unlock()
			}
		}
		if err != nil {
			failed++
			lastErr = err
		} else {
			updated++
			prevEntries = append(prevEntries, prevPinEntry{kind: it.Doc.Kind, id: it.Doc.ID, prev: it.Doc.Pinned})
		}
	}
	if updated > 0 {
		_ = a.st.Refresh(context.Background())
	}
	if failed > 0 && updated == 0 {
		a.ToastError("Failed to update Favorites", lastErr.Error())
		return
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Updated %s; %d failed", formatItemCount(updated), failed), lastErr.Error())
		return
	}
	if updated > 0 {
		msg := fmt.Sprintf("Removed %s from Favorites", formatItemCount(updated))
		if pin {
			msg = fmt.Sprintf("Added %s to Favorites", formatItemCount(updated))
		}
		a.ToastUndo(msg, func() {
			var uErr error
			uFailed := 0
			for _, e := range prevEntries {
				pv := model.FlexBool(e.prev)
				var err error
				if e.kind == state.DocKindWhiteboard {
					_, err = ops.UpdateWhiteboard(context.Background(), e.id, noteops.UpdateWhiteboardInput{Pinned: &pv})
					if err == nil && a.wbID == e.id {
						a.wbPinned = e.prev
					}
				} else {
					_, err = ops.UpdateNote(context.Background(), e.id, noteops.UpdateNoteInput{Pinned: &pv})
					if err == nil {
						a.mu.Lock()
						if a.activeNote != nil && a.activeNote.ID == e.id {
							cp := *a.activeNote
							cp.Pinned = e.prev
							a.activeNote = &cp
						}
						a.mu.Unlock()
					}
				}
				if err != nil {
					uFailed++
					uErr = err
				}
			}
			_ = a.st.Refresh(context.Background())
			if uFailed > 0 {
				a.ToastError("Failed to undo Favorites update", uErr.Error())
				return
			}
			a.ToastSuccess("Favorites updated")
		})
	}
}

func (a *App) batchDeleteHomeItemsToTrash(items []homeGalleryItem) {
	ops := a.st.NoteOps()
	if ops == nil || len(items) == 0 {
		return
	}
	hs := a.homeState()
	var (
		deletedFolders     []string
		deletedCollections []string
		deletedNotes       []string
		deletedBoards      []string
		deletedKeys        []string
		failed             int
		lastErr            error
	)
	for _, it := range items {
		switch it.Kind {
		case homeItemFolder:
			if it.Folder == nil {
				continue
			}
			if _, err := ops.DeleteFolder(context.Background(), it.Folder.Info.ID, false); err != nil {
				failed++
				lastErr = err
			} else {
				deletedFolders = append(deletedFolders, it.Folder.Info.ID)
				deletedKeys = append(deletedKeys, it.Key)
			}
		case homeItemCollection:
			if it.Collection.ID == "" {
				continue
			}
			if _, err := ops.DeleteDatabaseByID(context.Background(), it.Collection.ID, false); err != nil {
				failed++
				lastErr = err
			} else {
				deletedCollections = append(deletedCollections, it.Collection.ID)
				deletedKeys = append(deletedKeys, it.Key)
			}
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				if a.wbID == it.Doc.ID && a.wbHandle != nil {
					_ = a.wbHandle.FlushSave()
				}
				if _, err := ops.DeleteWhiteboard(context.Background(), it.Doc.ID, false); err != nil {
					failed++
					lastErr = err
				} else {
					deletedBoards = append(deletedBoards, it.Doc.ID)
					deletedKeys = append(deletedKeys, it.Key)
				}
			} else {
				if a.activeNoteID == it.Doc.ID {
					a.flushActiveNote()
				}
				if _, err := ops.DeleteNote(context.Background(), it.Doc.ID, false); err != nil {
					failed++
					lastErr = err
				} else {
					deletedNotes = append(deletedNotes, it.Doc.ID)
					deletedKeys = append(deletedKeys, it.Key)
				}
			}
		}
	}

	total := len(deletedFolders) + len(deletedCollections) + len(deletedNotes) + len(deletedBoards)
	if total == 0 {
		if failed > 0 {
			a.ToastError("Failed to move items to Trash", lastErr.Error())
		}
		return
	}
	if failed == 0 {
		hs.exitBatchMode()
	} else {
		for _, k := range deletedKeys {
			delete(hs.selectedKeys, k)
		}
		hs.selVer++
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Moved %s to Trash; %d failed", formatItemCount(total), failed), lastErr.Error())
	}

	a.ToastUndo(fmt.Sprintf("Moved %s to Trash", formatItemCount(total)), func() {
		a.batchRestoreHomeItems(deletedFolders, deletedCollections, deletedNotes, deletedBoards)
	})
}

func (a *App) batchRestoreHomeItems(folderIDs, collectionIDs, noteIDs, wbIDs []string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	restored := 0
	failed := 0
	var lastErr error
	for _, fid := range folderIDs {
		if _, err := ops.RestoreFolder(context.Background(), fid); err != nil {
			failed++
			lastErr = err
		} else {
			restored++
		}
	}
	for _, cid := range collectionIDs {
		if _, err := ops.RestoreCollection(context.Background(), cid); err != nil {
			failed++
			lastErr = err
		} else {
			restored++
		}
	}
	for _, nid := range noteIDs {
		if _, err := ops.RestoreNote(context.Background(), nid); err != nil {
			failed++
			lastErr = err
		} else {
			restored++
		}
	}
	for _, wid := range wbIDs {
		if _, err := ops.RestoreWhiteboard(context.Background(), wid); err != nil {
			failed++
			lastErr = err
		} else {
			restored++
		}
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 && restored == 0 {
		a.ToastError("Failed to restore items", lastErr.Error())
	} else if failed > 0 {
		a.ToastError(fmt.Sprintf("Restored %s; %d failed", formatItemCount(restored), failed), lastErr.Error())
	} else if restored > 0 {
		a.ToastSuccess(fmt.Sprintf("Restored %s", formatItemCount(restored)))
	}
}

func (a *App) batchMoveHomeItemsToFolder(items []homeGalleryItem, targetFolderID *string) {
	ops := a.st.NoteOps()
	if ops == nil || len(items) == 0 {
		return
	}
	cloneOptStr := func(p *string) *string {
		if p == nil {
			return nil
		}
		v := strings.TrimSpace(*p)
		if v == "" {
			return nil
		}
		return &v
	}
	type movedHomeItem struct {
		kind       homeItemKind
		docKind    state.DocKind
		id         string
		key        string
		prevParent *string
		prevDBID   *string
	}
	var (
		movedItems []movedHomeItem
		failed     int
		lastErr    error
	)
	for _, it := range items {
		switch it.Kind {
		case homeItemFolder:
			if it.Folder == nil {
				continue
			}
			fid := it.Folder.Info.ID
			if targetFolderID != nil && *targetFolderID == fid {
				continue
			}
			prevParent := cloneOptStr(it.Folder.Info.ParentID)
			if _, err := ops.UpdateFolder(context.Background(), fid, noteops.UpdateFolderInput{
				ParentID:    targetFolderID,
				SetParent:   true,
				HasParentID: true,
			}); err != nil {
				failed++
				lastErr = err
			} else {
				movedItems = append(movedItems, movedHomeItem{
					kind:       homeItemFolder,
					id:         fid,
					key:        it.Key,
					prevParent: prevParent,
				})
			}
		case homeItemCollection:
			prevFolder := cloneOptStr(it.Collection.FolderID)
			if _, err := ops.UpdateDatabaseByID(context.Background(), it.Collection.ID, noteops.UpdateDatabaseInput{
				FolderID:    targetFolderID,
				HasFolderID: true,
			}); err != nil {
				failed++
				lastErr = err
			} else {
				movedItems = append(movedItems, movedHomeItem{
					kind:       homeItemCollection,
					id:         it.Collection.ID,
					key:        it.Key,
					prevParent: prevFolder,
				})
			}
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				prevFolder := cloneOptStr(it.Doc.FolderID)
				if _, err := ops.UpdateWhiteboard(context.Background(), it.Doc.ID, noteops.UpdateWhiteboardInput{
					FolderID:    targetFolderID,
					HasFolderID: true,
				}); err != nil {
					failed++
					lastErr = err
				} else {
					movedItems = append(movedItems, movedHomeItem{
						kind:       homeItemDoc,
						docKind:    state.DocKindWhiteboard,
						id:         it.Doc.ID,
						key:        it.Key,
						prevParent: prevFolder,
					})
				}
			} else {
				prevFolder := cloneOptStr(it.Doc.FolderID)
				var prevDB *string
				if sum, ok := a.st.FindNote(it.Doc.ID); ok {
					prevDB = cloneOptStr(sum.DatabaseID)
				}
				if _, err := ops.UpdateNote(context.Background(), it.Doc.ID, noteops.UpdateNoteInput{
					FolderID:      targetFolderID,
					DatabaseID:    nil,
					SetPlacement:  true,
					HasFolderID:   true,
					HasDatabaseID: true,
				}); err != nil {
					failed++
					lastErr = err
				} else {
					movedItems = append(movedItems, movedHomeItem{
						kind:       homeItemDoc,
						docKind:    state.DocKindNote,
						id:         it.Doc.ID,
						key:        it.Key,
						prevParent: prevFolder,
						prevDBID:   prevDB,
					})
				}
			}
		}
	}
	if len(movedItems) == 0 {
		if failed > 0 {
			a.ToastError("Failed to move items", lastErr.Error())
		}
		return
	}
	if targetFolderID != nil && *targetFolderID != "" {
		a.setFolderOpen(*targetFolderID, true)
	}
	hs := a.homeState()
	if failed == 0 {
		hs.exitBatchMode()
	} else {
		for _, m := range movedItems {
			delete(hs.selectedKeys, m.key)
		}
		hs.selVer++
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Moved %s; %d failed", formatItemCount(len(movedItems)), failed), lastErr.Error())
	}
	snapshot := append([]movedHomeItem(nil), movedItems...)
	a.ToastUndo(fmt.Sprintf("Moved %s", formatItemCount(len(snapshot))), func() {
		restored := 0
		restoreFailed := 0
		var restoreErr error
		ctx := context.Background()
		for _, m := range snapshot {
			var err error
			switch m.kind {
			case homeItemFolder:
				_, err = ops.UpdateFolder(ctx, m.id, noteops.UpdateFolderInput{
					ParentID:    m.prevParent,
					SetParent:   true,
					HasParentID: true,
				})
			case homeItemCollection:
				_, err = ops.UpdateDatabaseByID(ctx, m.id, noteops.UpdateDatabaseInput{
					FolderID:    m.prevParent,
					HasFolderID: true,
				})
			default:
				if m.docKind == state.DocKindWhiteboard {
					_, err = ops.UpdateWhiteboard(ctx, m.id, noteops.UpdateWhiteboardInput{
						FolderID:    m.prevParent,
						HasFolderID: true,
					})
				} else {
					_, err = ops.UpdateNote(ctx, m.id, noteops.UpdateNoteInput{
						FolderID:      m.prevParent,
						DatabaseID:    m.prevDBID,
						SetPlacement:  true,
						HasFolderID:   true,
						HasDatabaseID: true,
					})
				}
			}
			if err != nil {
				restoreFailed++
				restoreErr = err
			} else {
				restored++
			}
		}
		_ = a.st.Refresh(ctx)
		if restoreFailed > 0 && restored == 0 {
			a.ToastError("Failed to undo move", restoreErr.Error())
		} else if restoreFailed > 0 {
			a.ToastError(fmt.Sprintf("Restored %s; %d failed", formatItemCount(restored), restoreFailed), restoreErr.Error())
		} else if restored > 0 {
			a.ToastSuccess(fmt.Sprintf("Restored %s", formatItemCount(restored)))
		}
	})
}

// --- 7. Floating design.Popover Menus & Batch Move design.Dialog ---

func (a *App) openHomeFolderMenu(f noteops.FolderInfo, anchor ui.Rect) {
	hs := a.homeState()
	key := state.FolderManualOrderKey(f.ID)
	wasSame := hs.cardMenuOpen && hs.cardMenuKey == key
	a.closeAllMenus()
	hs.closeMenus()
	if wasSame {
		return
	}
	hs.cardMenuOpen = true
	hs.cardMenuKey = key
	hs.cardMenuKind = homeItemFolder
	hs.cardMenuFolder = f
	hs.cardMenuRect = anchor
}

func (a *App) openHomeDocMenu(doc state.DocItem, anchor ui.Rect) {
	hs := a.homeState()
	key := doc.ManualOrderKey()
	wasSame := hs.cardMenuOpen && hs.cardMenuKey == key
	a.closeAllMenus()
	hs.closeMenus()
	if wasSame {
		return
	}
	hs.cardMenuOpen = true
	hs.cardMenuKey = key
	hs.cardMenuKind = homeItemDoc
	hs.cardMenuDoc = doc
	hs.cardMenuRect = anchor
}

func (a *App) renderHomeSortMenuOverlay(c *ui.Context, sortMode string) {
	hs := a.homeState()
	if !hs.sortMenuOpen {
		return
	}
	effSort := sortMode
	if effSort == state.SortModeManual {
		effSort = state.SortModeUpdated
	}
	pick := func(mode string) {
		hs.sortMenuOpen = false
		a.setHomeSortMode(mode, nil)
	}
	pickDir := func(d homeSortDir) {
		hs.sortMenuOpen = false
		a.setHomeSortMode(effSort, &d)
	}
	firstDir, secondDir := sortDirDesc, sortDirAsc
	firstDirLabel, secondDirLabel := "Newest first", "Oldest first"
	firstDirID, secondDirID := "hsort-desc", "hsort-asc"
	if effSort == state.SortModeTitle {
		firstDir, secondDir = sortDirAsc, sortDirDesc
		firstDirLabel, secondDirLabel = "A → Z", "Z → A"
		firstDirID, secondDirID = "hsort-asc", "hsort-desc"
	}
	actions := []func(){
		func() { pick(state.SortModeUpdated) },
		func() { pick(state.SortModeCreated) },
		func() { pick(state.SortModeTitle) },
		func() { pickDir(firstDir) },
		func() { pickDir(secondDir) },
	}
	if hs.sortMenuIdx >= len(actions) {
		hs.sortMenuIdx = len(actions) - 1
	}
	left, top, fitH, _ := placePopover(c, hs.sortMenuRect, design.AlignEnd, design.MenuWSM, 200, 340)
	ui.Overlay(c, func() {
		design.NewPopover("home-sort-popover").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			MenuNav(design.MenuNav{
				Count: len(actions),
				Index: hs.sortMenuIdx,
				OnIndex: func(next int) {
					hs.sortMenuIdx = next
					a.st.Invalidate()
				},
				OnSelect: func(idx int) {
					if idx >= 0 && idx < len(actions) {
						actions[idx]()
					}
				},
				OnClose: func() {
					hs.sortMenuOpen = false
					a.st.Invalidate()
				},
			}).
			OnClickOutside(func() { hs.sortMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				design.NewMenuItem("hsort-updated").
					Label("Last edited").
					Checked(effSort == state.SortModeUpdated).
					Selected(hs.sortMenuIdx == 0).
					OnClick(actions[0]).
					Render(c)
				design.NewMenuItem("hsort-created").
					Label("Date created").
					Checked(effSort == state.SortModeCreated).
					Selected(hs.sortMenuIdx == 1).
					OnClick(actions[1]).
					Render(c)
				design.NewMenuItem("hsort-title").
					Label("Title").
					Checked(effSort == state.SortModeTitle).
					Selected(hs.sortMenuIdx == 2).
					OnClick(actions[2]).
					Render(c)

				design.MenuSeparator(c)
				design.NewMenuItem(firstDirID).
					Label(firstDirLabel).
					Checked(hs.sortDir == firstDir).
					Selected(hs.sortMenuIdx == 3).
					OnClick(actions[3]).
					Render(c)
				design.NewMenuItem(secondDirID).
					Label(secondDirLabel).
					Checked(hs.sortDir == secondDir).
					Selected(hs.sortMenuIdx == 4).
					OnClick(actions[4]).
					Render(c)
			}).
			Absolute().
			Left(left).
			Top(top)
	})
}

func (a *App) renderHomeCardMenuOverlay(c *ui.Context, snap state.WorkspaceSnapshot) {
	hs := a.homeState()
	if !hs.cardMenuOpen || hs.cardMenuKey == "" {
		return
	}
	kind := hs.cardMenuKind
	folder := hs.cardMenuFolder
	doc := hs.cardMenuDoc
	estH := float32(244)
	if kind == homeItemFolder {
		estH = 224
	}
	left, top, fitH, _ := placePopover(c, hs.cardMenuRect, design.AlignEnd, design.MenuWSM, estH, 410)
	closeHomeCardMenu := func() {
		hs.closeMenus()
		a.closeFolderMoreSubmenu()
		a.closeNoteTemplateMenus()
	}

	ui.Overlay(c, func() {
		pop := design.NewPopover("home-card-popover").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				if kind == homeItemFolder {
					fid := folder.ID
					a.renderFolderContextMenuBody(c, folderMenuOpts{
						folderID:           fid,
						prefix:             "hfm",
						source:             "home-folder",
						showRenameShortcut: false,
						onRename: func() {
							closeHomeCardMenu()
							a.OpenRenameDialog("folder", fid, folder.Name)
						},
						onClose: closeHomeCardMenu,
					})
					return
				}

				pinLabel := "Add to Favorites"
				if doc.Pinned {
					pinLabel = "Remove from Favorites"
				}
				if doc.Kind == state.DocKindNote {
					isPinnedDesk := a.IsNotePinnedToDesktop(doc.ID)
					deskLabel := "Pin to desktop"
					if isPinnedDesk {
						deskLabel = "Unpin from desktop"
					}
					design.NewMenuItem("hdm-pin-desktop").Icon("pin").Label(deskLabel).OnClick(func() {
						hs.closeMenus()
						if isPinnedDesk {
							a.UnpinNoteFromDesktop(doc.ID)
						} else {
							a.PinNoteToDesktop(doc.ID)
						}
					}).Render(c)
				}
				favItem := design.NewMenuItem("hdm-pin").Label(pinLabel).OnClick(func() {
					hs.closeMenus()
					a.toggleDocFavoriteWithFeedback(doc.Kind, doc.ID, doc.Pinned)
				})
				if doc.Pinned {
					favItem.Leading(func(c *ui.Context) {
						design.Icon(c, "star-filled", 16, favoriteStarColor())
					})
				} else {
					favItem.Icon("star")
				}
				favItem.Render(c)
				design.NewMenuItem("hdm-rename").Icon("pencil").Label("Rename").OnClick(func() {
					hs.closeMenus()
					if doc.Kind == state.DocKindWhiteboard {
						a.OpenRenameDialog("whiteboard", doc.ID, doc.DisplayTitle())
					} else {
						a.OpenRenameDialog("note", doc.ID, doc.DisplayTitle())
					}
				}).Render(c)
				design.NewMenuItem("hdm-move").Icon("folder-input").Label("Move to…").OnClick(func() {
					hs.closeMenus()
					a.OpenMoveDialog(doc.Kind, doc.ID)
				}).Render(c)
				design.NewMenuItem("hdm-dup").Icon("copy").Label("Duplicate").OnClick(func() {
					hs.closeMenus()
					if doc.Kind == state.DocKindWhiteboard {
						a.DuplicateWhiteboard(doc.ID)
					} else {
						a.DuplicateNote(doc.ID)
					}
				}).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("hdm-hide").Icon("eye-off").Label("Hide").OnClick(func() {
					hs.closeMenus()
					if doc.Kind == state.DocKindWhiteboard {
						a.HideWhiteboard(doc.ID)
					} else {
						a.HideNote(doc.ID)
					}
				}).Render(c)
				design.NewMenuItem("hdm-delete").Icon("bin").Label("Move to Trash").Destructive(true).OnClick(func() {
					hs.closeMenus()
					if doc.Kind == state.DocKindWhiteboard {
						a.DeleteWhiteboardToTrash(doc.ID)
					} else {
						a.DeleteNoteToTrash(doc.ID)
					}
				}).Render(c)
			})
		pop.Absolute().
			Left(left).
			Top(top)

		parentOutside := pop.PressedOutside()
		subOutside := true
		if kind == homeItemFolder && a.folderMoreSubOpen && a.folderMoreSubSource == "home-folder" && a.folderMoreSubFolderID == folder.ID {
			subPop := a.renderFolderMoreSubmenuPopover(c, snap, left, design.MenuWSM, a.folderMoreSubRect, folder.ID, closeHomeCardMenu)
			subOutside = subPop.PressedOutside()
		}
		if parentOutside && subOutside {
			closeHomeCardMenu()
		}
	})
}

func (a *App) renderHomeBatchMoveDialog(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	selectedItems []homeGalleryItem,
) {
	hs := a.homeState()
	if !hs.batchMoveOpen {
		return
	}
	if len(selectedItems) == 0 {
		hs.batchMoveOpen = false
		return
	}

	idx := a.workspaceIdx(snap)
	// Exclude selected folders and their descendants from valid move destinations.
	blocked := make(map[string]bool)
	for _, it := range selectedItems {
		if it.Kind == homeItemFolder && it.Folder != nil {
			for id := range idx.getFolderDescendants(it.Folder.Info.ID) {
				blocked[id] = true
			}
		}
	}

	// Determine if all selected items already share a common parent folder so we can skip no-op moves.
	commonParent := ""
	hasCommonParent := len(selectedItems) > 0
	for i, it := range selectedItems {
		var p string
		switch it.Kind {
		case homeItemFolder:
			if it.Folder != nil {
				p = strings.TrimSpace(ptrStr(it.Folder.Info.ParentID))
			}
		case homeItemCollection:
			p = strings.TrimSpace(ptrStr(it.Collection.FolderID))
		default:
			p = strings.TrimSpace(ptrStr(it.Doc.FolderID))
		}
		if i == 0 {
			commonParent = p
		} else if p != commonParent {
			hasCommonParent = false
			break
		}
	}

	folderTree := idx.tree
	closeDlg := func() {
		hs.batchMoveOpen = false
		hs.batchMoveQuery = ""
		hs.batchMoveSelectedIdx = 0
		hs.batchMoveFocus = false
	}
	pickDest := func(dest *string) {
		closeDlg()
		a.batchMoveHomeItemsToFolder(selectedItems, dest)
	}

	type batchMoveRow struct {
		key       string
		label     string
		pathTip   string
		depth     int
		isRoot    bool
		isCurrent bool
		folderID  string
	}
	isCurRoot := hasCommonParent && commonParent == ""
	buildRows := func(query string) ([]batchMoveRow, []int) {
		qLow := strings.ToLower(strings.TrimSpace(query))
		var out []batchMoveRow
		if qLow == "" || strings.Contains("workspace (root)", qLow) || strings.Contains("home", qLow) {
			out = append(out, batchMoveRow{
				key:       "home-bmove-root",
				label:     "Workspace (Root)",
				isRoot:    true,
				isCurrent: isCurRoot,
			})
		}
		var collectDest func(nodes []*folderTreeNode, depth int)
		collectDest = func(nodes []*folderTreeNode, depth int) {
			for _, n := range nodes {
				if n == nil || blocked[n.Info.ID] {
					continue
				}
				if qLow == "" || strings.Contains(strings.ToLower(n.Info.Name), qLow) || strings.Contains(strings.ToLower(n.Info.Path), qLow) {
					out = append(out, batchMoveRow{
						key:       "home-bmove-f-" + n.Info.ID,
						label:     n.Info.Name,
						pathTip:   strings.TrimSpace(n.Info.Path),
						depth:     depth,
						isCurrent: hasCommonParent && commonParent == n.Info.ID,
						folderID:  n.Info.ID,
					})
				}
				collectDest(n.Children, depth+1)
			}
		}
		collectDest(folderTree.RootFolders, 0)

		enabled := make([]int, 0, len(out))
		for i, r := range out {
			if !r.isCurrent {
				enabled = append(enabled, i)
			}
		}
		return out, enabled
	}
	clampSelected := func(enabled []int) {
		if len(enabled) == 0 {
			hs.batchMoveSelectedIdx = -1
		} else if hs.batchMoveSelectedIdx < 0 || hs.batchMoveSelectedIdx >= len(enabled) {
			hs.batchMoveSelectedIdx = 0
		}
	}
	rows, enabledIndices := buildRows(hs.batchMoveQuery)
	clampSelected(enabledIndices)
	stepBatchMove := func(delta int) {
		if len(enabledIndices) == 0 {
			return
		}
		hs.batchMoveSelectedIdx = (hs.batchMoveSelectedIdx + delta + len(enabledIndices)) % len(enabledIndices)
		hs.batchMoveScrollToSel = true
	}
	confirmBatchMove := func(liveQuery string, queryChanged bool) {
		curRows, curEnabled := buildRows(liveQuery)
		if queryChanged {
			hs.batchMoveSelectedIdx = 0
		}
		clampSelected(curEnabled)
		if hs.batchMoveSelectedIdx < 0 || hs.batchMoveSelectedIdx >= len(curEnabled) {
			return
		}
		chosen := curRows[curEnabled[hs.batchMoveSelectedIdx]]
		if chosen.isRoot {
			pickDest(nil)
		} else {
			id := chosen.folderID
			pickDest(&id)
		}
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "home-bmove-scrim", closeDlg, func(c *ui.Context) {
			design.NewDialog("home-bmove-dialog").
				Width(420).
				Title("Move to…").
				Description(fmt.Sprintf("Choose a destination folder for %s.", formatItemCount(len(selectedItems)))).
				Closable(closeDlg).
				OnEscape(closeDlg).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
						design.OutlineButton("home-bmove-cancel").
							Size(design.ButtonSm).
							Label("Cancel").
							OnClick(closeDlg).
							Render(c)
					})
				}).
				Render(c, func(c *ui.Context) {
					prevQ := hs.batchMoveQuery
					submitted := false
					design.TextField(c, "home-bmove-filter", &hs.batchMoveQuery, "Search folders…",
						design.WithFieldSize(design.FieldSm),
						design.WithLeadingIcon("search"),
						design.WithClearable(true),
						design.WithAutoFocus(hs.batchMoveFocus),
						design.WithOnSubmit(func(liveQ string) {
							submitted = true
							hs.batchMoveQuery = liveQ
							confirmBatchMove(liveQ, liveQ != prevQ)
						}),
					)
					hs.batchMoveFocus = false
					queryChanged := hs.batchMoveQuery != prevQ
					if queryChanged {
						rows, enabledIndices = buildRows(hs.batchMoveQuery)
						hs.batchMoveSelectedIdx = 0
						clampSelected(enabledIndices)
						hs.batchMoveScrollToSel = true
					}
					if submitted {
						return
					}

					keyUp := c.Shortcut(0, ui.KeyUp)
					keyDown := c.Shortcut(0, ui.KeyDown)
					keyEnter := c.Shortcut(0, ui.KeyEnter)
					if keyDown {
						stepBatchMove(1)
					} else if keyUp {
						stepBatchMove(-1)
					} else if keyEnter {
						confirmBatchMove(hs.batchMoveQuery, queryChanged)
						return
					}

					sc := ui.Scroll(c).Key("home-bmove-list").FillWidth().MaxHeight(280)
					design.ApplyScrollbar(sc, 0)
					sc.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							if len(rows) == 0 {
								ui.Text(c, "No matching folders").
									SingleLine().
									Padding(10, 8).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
								return
							}
							selectedRowIdx := -1
							if hs.batchMoveSelectedIdx >= 0 && hs.batchMoveSelectedIdx < len(enabledIndices) {
								selectedRowIdx = enabledIndices[hs.batchMoveSelectedIdx]
							}
							g := design.GeoOf()
							for i, r := range rows {
								row := r
								isSel := i == selectedRowIdx
								icon := "folder"
								if row.isRoot {
									icon = "home"
								}
								item := design.NewMenuItem(row.key).
									Icon(icon).
									Label(row.label).
									Checked(row.isCurrent).
									Selected(isSel).
									Disabled(row.isCurrent)
								if !row.isCurrent {
									if row.isRoot {
										item.OnClick(func() { pickDest(nil) })
									} else {
										fid := row.folderID
										item.OnClick(func() {
											id := fid
											pickDest(&id)
										})
									}
								}
								itemEl := item.Render(c)
								if !row.isRoot && row.depth > 0 {
									itemEl.Padding(0, g.MenuRowPx, 0, g.MenuRowPx+float32(row.depth)*16)
								}
								if !row.isRoot && row.pathTip != "" && row.pathTip != row.label {
									itemEl.Tooltip(row.pathTip)
								}
								if isSel && hs.batchMoveScrollToSel {
									itemEl.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
									hs.batchMoveScrollToSel = false
								}
							}
						})
					})
				})
		})
	})
}
