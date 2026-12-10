package shell

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/state"
)

// OpenConfirmDialog opens a Mote AlertDialog for destructive or guarded actions.
func (a *App) OpenConfirmDialog(title, description, confirmLabel string, destructive bool, onConfirm func()) {
	a.closeAllMenus()
	if strings.TrimSpace(confirmLabel) == "" {
		confirmLabel = "Confirm"
	}
	a.confirmDlg = confirmDialogState{
		open:         true,
		title:        title,
		description:  description,
		confirmLabel: confirmLabel,
		destructive:  destructive,
		onConfirm:    onConfirm,
	}
	a.st.Invalidate()
}

// OpenCreateFolderDialog opens the Mote folder creation dialog.
func (a *App) OpenCreateFolderDialog(parentID *string) {
	a.closeAllMenus()
	a.createFolderParentID = parentID
	a.createFolderName = ""
	a.createFolderFocus = true
	a.createFolderOpen = true
	a.st.Invalidate()
}

// OpenRenameDialog opens a clean Mote rename dialog for a folder, note, or whiteboard.
func (a *App) OpenRenameDialog(kind string, id, currentName string) {
	a.closeAllMenus()
	var k rowMenuTargetKind
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "folder":
		k = rowMenuFolder
	case "whiteboard", "wb":
		k = rowMenuWhiteboard
	case "collection", "database":
		k = rowMenuCollection
	default:
		k = rowMenuNote
	}
	a.renameDlgKind = k
	a.renameDlgID = id
	a.renameDlgText = strings.TrimSpace(currentName)
	a.renameDlgFocus = true
	a.renameDlgOpen = true
	a.st.Invalidate()
}

// OpenMoveDialog opens the Mote folder picker dialog to move a note or whiteboard.
func (a *App) OpenMoveDialog(kind state.DocKind, docID string) {
	if strings.TrimSpace(docID) == "" {
		return
	}
	a.closeAllMenus()
	a.moveDlgKind = kind
	a.moveDlgID = docID
	a.moveDlgQuery = ""
	a.moveDlgSelectedIdx = 0
	a.moveDlgScrollToSel = false
	a.moveDlgFocus = true
	a.moveDlgOpen = true
	a.st.Invalidate()
}

// OpenDocInfo computes statistics for noteID and opens Mote's Document Info dialog.
func (a *App) OpenDocInfo(noteID string) {
	a.closeAllMenus()
	if strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	detail, err := ops.GetNote(context.Background(), noteID)
	if err != nil {
		a.ToastError("Failed to load document info", err.Error())
		return
	}
	if detail == nil {
		return
	}
	body := detail.PlainText
	if strings.TrimSpace(body) == "" {
		body = tiptap.DocToMarkdown(detail.ContentJSON)
	}
	fullText := detail.Title + "\n" + body
	loc := "Workspace"
	if strings.TrimSpace(detail.FolderPath) != "" {
		loc = "Workspace / " + detail.FolderPath
	} else if detail.FolderID != nil && *detail.FolderID != "" {
		if f, ok := a.st.FindFolder(*detail.FolderID); ok {
			if strings.TrimSpace(f.Path) != "" {
				loc = "Workspace / " + f.Path
			} else {
				loc = "Workspace / " + f.Name
			}
		}
	}
	a.docInfo = docInfoData{
		title:    noteDisplayTitle(detail.Title, detail.Excerpt),
		created:  detail.CreatedAt,
		modified: detail.UpdatedAt,
		words:    countWords(fullText),
		chars:    countChars(fullText),
		size:     int64(len(detail.ContentJSON)),
		location: loc,
	}
	a.docInfoOpen = true
	a.st.Invalidate()
}

func (a *App) renderDialogs(c *ui.Context, snap state.WorkspaceSnapshot) {
	a.renderCreateFolderDialog(c)
	a.renderCreateCollectionDialog(c, snap)
	a.renderRenameDialog(c)
	a.renderMoveDialog(c, snap)
	a.renderDocInfoDialog(c)
	a.renderShortcutsDialog(c, snap)
	a.renderConfirmDialog(c)
}

func (a *App) renderConfirmDialog(c *ui.Context) {
	if !a.confirmDlg.open {
		return
	}
	closeDlg := func() {
		a.confirmDlg.open = false
		a.confirmDlg.onConfirm = nil
	}
	confirm := func() {
		fn := a.confirmDlg.onConfirm
		closeDlg()
		if fn != nil {
			fn()
		}
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "confirm-scrim", closeDlg, func(c *ui.Context) {
			dlg := design.NewAlertDialog("confirm-dialog").
				Title(a.confirmDlg.title).
				Description(a.confirmDlg.description).
				Destructive(a.confirmDlg.destructive).
				OnEscape(closeDlg)
			// Destructive safety: bare Enter must never accidentally trigger permanent deletion.
			if !a.confirmDlg.destructive {
				dlg.OnEnter(confirm)
			}
			dlg.Footer(func(c *ui.Context) {
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					cancelEl := design.OutlineButton("confirm-cancel").
						Size(design.ButtonSm).
						Label("Cancel").
						OnClick(closeDlg).
						Render(c)
					if a.confirmDlg.destructive {
						cancelEl.AutoFocus()
						design.DestructiveButton("confirm-ok").
							Size(design.ButtonSm).
							Label(a.confirmDlg.confirmLabel).
							OnClick(confirm).
							Render(c)
					} else {
						design.PrimaryButton("confirm-ok").
							Size(design.ButtonSm).
							Label(a.confirmDlg.confirmLabel).
							OnClick(confirm).
							Render(c)
					}
				})
			}).
				Render(c, nil)
		})
	})
}

func (a *App) renderCreateFolderDialog(c *ui.Context) {
	if !a.createFolderOpen {
		return
	}
	title := "New Folder"
	if a.createFolderHidden {
		title = "New Hidden Folder"
	}
	if a.createFolderParentID != nil && *a.createFolderParentID != "" {
		if f, ok := a.st.FindFolderAny(*a.createFolderParentID); ok {
			if a.createFolderHidden {
				title = fmt.Sprintf("New Hidden Subfolder in \"%s\"", f.Name)
			} else {
				title = fmt.Sprintf("New Subfolder in \"%s\"", f.Name)
			}
		}
	}
	closeDlg := func() {
		a.createFolderOpen = false
		a.createFolderName = ""
		a.createFolderParentID = nil
		a.createFolderHidden = false
	}
	submit := func() {
		name := strings.TrimSpace(a.createFolderName)
		parent := a.createFolderParentID
		isHidden := a.createFolderHidden
		if name == "" {
			return
		}
		closeDlg()
		if isHidden {
			pid := ""
			if parent != nil {
				pid = strings.TrimSpace(*parent)
			}
			a.createHiddenFolderNamed(pid, name)
			return
		}
		a.CreateFolder(name, parent)
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "create-folder-scrim", closeDlg, func(c *ui.Context) {
			design.NewDialog("create-folder-dialog").
				Width(420).
				Title(title).
				Closable(closeDlg).
				OnEscape(closeDlg).
				OnEnter(submit).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("cf-cancel").
							Size(design.ButtonSm).
							Label("Cancel").
							OnClick(closeDlg).
							Render(c)
						design.PrimaryButton("cf-submit").
							Size(design.ButtonSm).
							Label("Create").
							Disabled(strings.TrimSpace(a.createFolderName) == "").
							OnClick(submit).
							Render(c)
					})
				}).
				Render(c, func(c *ui.Context) {
					ui.Column(c).FillWidth().Gap(8).Children(func() {
						design.Label(c, "Folder name")
						wantFocus := a.createFolderFocus
						a.createFolderFocus = false
						design.TextField(c, "cf-name-field", &a.createFolderName, "e.g. Work, Reading Notes…",
							design.WithLeadingIcon("folder"),
							design.WithAutoFocus(wantFocus),
							design.WithOnSubmit(func(string) { submit() }),
						)
					})
				})
		})
	})
}

func (a *App) renderRenameDialog(c *ui.Context) {
	if !a.renameDlgOpen {
		return
	}
	title := "Rename Note"
	iconName := "doc"
	switch a.renameDlgKind {
	case rowMenuFolder:
		title = "Rename Folder"
		iconName = "folder"
	case rowMenuWhiteboard:
		title = "Rename Canvas"
		iconName = "board"
	case rowMenuCollection:
		title = "Rename Collection"
		iconName = "layers"
	}
	closeDlg := func() {
		a.renameDlgOpen = false
		a.renameDlgID = ""
		a.renameDlgText = ""
	}
	submit := func() {
		name := strings.TrimSpace(a.renameDlgText)
		id := a.renameDlgID
		kind := a.renameDlgKind
		if id == "" || name == "" {
			return
		}
		closeDlg()
		switch kind {
		case rowMenuFolder:
			a.RenameFolder(id, name)
		case rowMenuWhiteboard:
			a.saveWhiteboardTitle(id, name)
		case rowMenuCollection:
			a.RenameCollection(id, name)
		default:
			a.RenameNote(id, name)
		}
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "rename-scrim", closeDlg, func(c *ui.Context) {
			design.NewDialog("rename-dialog").
				Width(420).
				Title(title).
				Closable(closeDlg).
				OnEscape(closeDlg).
				OnEnter(submit).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("ren-cancel").
							Size(design.ButtonSm).
							Label("Cancel").
							OnClick(closeDlg).
							Render(c)
						design.PrimaryButton("ren-submit").
							Size(design.ButtonSm).
							Label("Rename").
							Disabled(strings.TrimSpace(a.renameDlgText) == "").
							OnClick(submit).
							Render(c)
					})
				}).
				Render(c, func(c *ui.Context) {
					ui.Column(c).FillWidth().Gap(8).Children(func() {
						design.Label(c, "Name")
						wantFocus := a.renameDlgFocus
						a.renameDlgFocus = false
						design.TextField(c, "ren-name-field", &a.renameDlgText, "Enter name…",
							design.WithLeadingIcon(iconName),
							design.WithFieldHandle(&a.renameDlgHandle),
							design.WithAutoFocus(wantFocus),
							design.WithSelectAll(true),
							design.WithOnSubmit(func(string) { submit() }),
						)
					})
				})
		})
	})
}

type moveFolderOption struct {
	id    string
	name  string
	depth int
}

func collectMoveDialogFolders(snap state.WorkspaceSnapshot) []moveFolderOption {
	return collectMoveDialogFoldersFromTree(buildWorkspaceTree(snap.Folders, nil, nil))
}

func collectMoveDialogFoldersFromTree(tree workspaceTree) []moveFolderOption {
	var out []moveFolderOption
	var walk func(nodes []*folderTreeNode, depth int)
	walk = func(nodes []*folderTreeNode, depth int) {
		for _, n := range nodes {
			if n == nil {
				continue
			}
			out = append(out, moveFolderOption{
				id:    n.Info.ID,
				name:  n.Info.Name,
				depth: depth,
			})
			walk(n.Children, depth+1)
		}
	}
	walk(tree.RootFolders, 0)
	return out
}

func (a *App) renderMoveDialog(c *ui.Context, snap state.WorkspaceSnapshot) {
	if !a.moveDlgOpen || a.moveDlgID == "" {
		return
	}
	idx := a.workspaceIdx(snap)
	var currentFolderID string
	var excludedFolderIDs map[string]bool
	switch a.moveDlgKind {
	case state.DocKindWhiteboard:
		if sum, ok := a.st.FindWhiteboard(a.moveDlgID); ok && sum.FolderID != nil {
			currentFolderID = *sum.FolderID
		}
	case state.DocKindCollection:
		if db, ok := a.st.FindDatabase(a.moveDlgID); ok && db.FolderID != nil {
			currentFolderID = *db.FolderID
		}
	case state.DocKindFolder:
		if f, ok := a.st.FindFolder(a.moveDlgID); ok && f.ParentID != nil {
			currentFolderID = *f.ParentID
		}
		excludedFolderIDs = idx.getFolderDescendants(a.moveDlgID)
	default:
		if _, active := a.currentActiveNote(); active != nil && active.ID == a.moveDlgID && active.FolderID != nil {
			currentFolderID = *active.FolderID
		} else if sum, ok := a.st.FindNote(a.moveDlgID); ok && sum.FolderID != nil {
			currentFolderID = *sum.FolderID
		}
	}

	closeDlg := func() {
		a.moveDlgOpen = false
		a.moveDlgID = ""
		a.moveDlgQuery = ""
		a.moveDlgSelectedIdx = 0
		a.moveDlgFocus = false
	}
	pickFolder := func(targetFolderID *string) {
		targetID := ""
		if targetFolderID != nil {
			targetID = strings.TrimSpace(*targetFolderID)
		}
		if targetID == currentFolderID {
			return
		}
		kind := a.moveDlgKind
		docID := a.moveDlgID
		closeDlg()
		switch kind {
		case state.DocKindWhiteboard:
			a.MoveWhiteboardToFolder(docID, targetFolderID)
		case state.DocKindCollection:
			a.MoveCollectionToFolder(docID, targetFolderID)
		case state.DocKindFolder:
			a.MoveFolderToParent(docID, targetFolderID)
		default:
			a.MoveNoteToFolder(docID, targetFolderID)
		}
	}

	folders := collectMoveDialogFoldersFromTree(idx.tree)
	isCurrentRoot := currentFolderID == ""

	type moveRowSpec struct {
		key       string
		label     string
		depth     int
		isRoot    bool
		isCurrent bool
		folderID  string
	}
	buildRows := func(rawQ string) ([]moveRowSpec, []int) {
		qLow := strings.ToLower(strings.TrimSpace(rawQ))
		var out []moveRowSpec
		if qLow == "" || strings.Contains("workspace", qLow) || strings.Contains("root", qLow) || strings.Contains("home", qLow) {
			out = append(out, moveRowSpec{
				key:       "move-root",
				label:     "Workspace",
				isRoot:    true,
				isCurrent: isCurrentRoot,
			})
		}
		for _, f := range folders {
			if excludedFolderIDs[f.id] {
				continue
			}
			if qLow != "" && !strings.Contains(strings.ToLower(f.name), qLow) {
				continue
			}
			out = append(out, moveRowSpec{
				key:       "move-f-" + f.id,
				label:     f.name,
				depth:     f.depth,
				isCurrent: currentFolderID == f.id,
				folderID:  f.id,
			})
		}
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
			a.moveDlgSelectedIdx = -1
		} else if a.moveDlgSelectedIdx < 0 || a.moveDlgSelectedIdx >= len(enabled) {
			a.moveDlgSelectedIdx = 0
		}
	}
	rows, enabledIndices := buildRows(a.moveDlgQuery)
	clampSelected(enabledIndices)

	stepMoveSel := func(delta int) {
		if len(enabledIndices) == 0 {
			return
		}
		a.moveDlgSelectedIdx = (a.moveDlgSelectedIdx + delta + len(enabledIndices)) % len(enabledIndices)
		a.moveDlgScrollToSel = true
	}
	confirmMoveSel := func(liveQ string, resetToFirst bool) {
		curRows, curEnabled := buildRows(liveQ)
		if resetToFirst {
			a.moveDlgSelectedIdx = 0
		}
		clampSelected(curEnabled)
		if a.moveDlgSelectedIdx < 0 || a.moveDlgSelectedIdx >= len(curEnabled) {
			return
		}
		chosen := curRows[curEnabled[a.moveDlgSelectedIdx]]
		if chosen.isRoot {
			pickFolder(nil)
		} else {
			id := chosen.folderID
			pickFolder(&id)
		}
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "move-scrim", closeDlg, func(c *ui.Context) {
			design.NewDialog("move-dialog").
				Width(420).
				Title("Move to…").
				Closable(closeDlg).
				OnEscape(closeDlg).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
						design.OutlineButton("move-cancel").
							Size(design.ButtonSm).
							Label("Cancel").
							OnClick(closeDlg).
							Render(c)
					})
				}).
				Render(c, func(c *ui.Context) {
					prevQ := a.moveDlgQuery
					submitted := false
					design.TextField(c, "move-filter-input", &a.moveDlgQuery, "Search folders…",
						design.WithFieldSize(design.FieldSm),
						design.WithLeadingIcon("search"),
						design.WithClearable(true),
						design.WithAutoFocus(a.moveDlgFocus),
						design.WithOnSubmit(func(liveQ string) {
							submitted = true
							a.moveDlgQuery = liveQ
							confirmMoveSel(liveQ, liveQ != prevQ)
						}),
					)
					a.moveDlgFocus = false
					queryChanged := a.moveDlgQuery != prevQ
					if queryChanged {
						rows, enabledIndices = buildRows(a.moveDlgQuery)
						a.moveDlgSelectedIdx = 0
						clampSelected(enabledIndices)
						a.moveDlgScrollToSel = true
					}
					if submitted {
						return
					}

					keyUp := c.Shortcut(0, ui.KeyUp)
					keyDown := c.Shortcut(0, ui.KeyDown)
					keyEnter := c.Shortcut(0, ui.KeyEnter)
					if keyDown {
						stepMoveSel(1)
					} else if keyUp {
						stepMoveSel(-1)
					} else if keyEnter {
						confirmMoveSel(a.moveDlgQuery, queryChanged)
						return
					}

					sc := ui.Scroll(c).Key("move-folder-list").FillWidth().MaxHeight(280)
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
							if a.moveDlgSelectedIdx >= 0 && a.moveDlgSelectedIdx < len(enabledIndices) {
								selectedRowIdx = enabledIndices[a.moveDlgSelectedIdx]
							}
							for i, r := range rows {
								row := r
								isSel := i == selectedRowIdx
								var item *design.MenuItem
								if row.isRoot {
									item = design.NewMenuItem(row.key).
										Icon("home").
										Label(row.label).
										Checked(row.isCurrent).
										Selected(isSel).
										Disabled(row.isCurrent)
									if !row.isCurrent {
										item.OnClick(func() { pickFolder(nil) })
									}
								} else {
									fid := row.folderID
									indentW := float32(min(row.depth, 5)) * 16
									item = design.NewMenuItem(row.key).
										Leading(func(c *ui.Context) {
											if indentW > 0 {
												ui.Box(c).Width(indentW).Shrink(0)
											}
											design.Icon(c, "folder", 15, design.ColorForeground())
										}).
										Label(row.label).
										Checked(row.isCurrent).
										Selected(isSel).
										Disabled(row.isCurrent)
									if !row.isCurrent {
										item.OnClick(func() {
											id := fid
											pickFolder(&id)
										})
									}
								}
								el := item.Render(c)
								if isSel && a.moveDlgScrollToSel {
									el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
									a.moveDlgScrollToSel = false
								}
							}
						})
					})
				})
		})
	})
}

func folderSelfAndDescendants(folders []noteops.FolderInfo, rootID string) map[string]bool {
	out := map[string]bool{rootID: true}
	changed := true
	for changed {
		changed = false
		for _, f := range folders {
			if f.DeletedAt != nil || f.ParentID == nil {
				continue
			}
			if out[*f.ParentID] && !out[f.ID] {
				out[f.ID] = true
				changed = true
			}
		}
	}
	return out
}

func (a *App) renderDocInfoDialog(c *ui.Context) {
	if !a.docInfoOpen {
		return
	}
	info := a.docInfo
	closeDlg := func() { a.docInfoOpen = false }

	renderTile := func(label, val, tip string, big bool) {
		valSize := design.TextSM
		valWeight := 400
		if big {
			valSize = 18
			valWeight = 600
		}
		tile := ui.Row(c).
			Grow(1).
			MinWidth(180).
			Height(44).
			Padding(0, 14).
			Gap(12).
			AlignItems(ui.Center).
			Radius(design.R).
			Background(design.ColorSurfaceRecessedOnRaised())
		if tip != "" {
			tile.Tooltip(tip)
		}
		tile.Children(func() {
			ui.Text(c, label).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())
			ui.Spacer(c)
			ui.Text(c, val).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(valSize).
				FontWeight(valWeight).
				TextColor(design.ColorForeground())
		})
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "docinfo-scrim", closeDlg, func(c *ui.Context) {
			design.NewDialog("docinfo-dialog").
				Width(520).
				Title("Document Info").
				Description(info.title).
				Closable(closeDlg).
				OnEscape(closeDlg).
				Render(c, func(c *ui.Context) {
					ui.Column(c).FillWidth().Gap(16).Children(func() {
						ui.Column(c).FillWidth().Gap(8).Children(func() {
							design.Label(c, "Overview")
							ui.Row(c).FillWidth().Gap(10).Children(func() {
								renderTile("Created", formatDate(info.created), "", false)
								renderTile("Last edited", formatRelativeTime(info.modified), "", false)
							})
						})

						ui.Column(c).FillWidth().Gap(8).Children(func() {
							design.Label(c, "Statistics")
							ui.Row(c).FillWidth().Gap(10).Children(func() {
								renderTile("Words", fmt.Sprintf("%d", info.words), "", true)
								renderTile("Characters", fmt.Sprintf("%d", info.chars), "", true)
							})
							ui.Row(c).FillWidth().Gap(10).Children(func() {
								renderTile("Stored size", formatByteSize(info.size), "Document JSON storage size", true)
								renderTile("Location", truncateRunes(info.location, 18), info.location, false)
							})
						})
					})
				})
		})
	})
}

func (a *App) renderShortcutsDialog(c *ui.Context, snap state.WorkspaceSnapshot) {
	if !a.shortcutsOpen {
		return
	}
	closeDlg := func() { a.shortcutsOpen = false }
	groups := buildUnifiedShortcutGroups(snap)

	ui.Overlay(c, func() {
		design.Scrim(c, "shortcuts-scrim", closeDlg, func(c *ui.Context) {
			// Allow ⌘/ inside the modal scope to toggle-close the Shortcuts dialog cleanly.
			c.OnWindowShortcut(ui.Cmd, ui.KeySlash, closeDlg)

			design.NewDialog("shortcuts-dialog").
				Width(520).
				Title("Shortcuts").
				Closable(closeDlg).
				OnEscape(closeDlg).
				Render(c, func(c *ui.Context) {
					sc := ui.Scroll(c).Key("shortcuts-modal-scroll").FillWidth().MaxHeight(460)
					design.ApplyScrollbar(sc, 0)
					sc.Children(func() {
						ui.Column(c).FillWidth().Gap(16).Children(func() {
							for gi, grp := range groups {
								ui.Column(c).Key(fmt.Sprintf("sc-grp-%d", gi)).FillWidth().Gap(8).Children(func() {
									design.Label(c, grp.title)
									ui.Column(c).
										FillWidth().
										Radius(design.R).
										Background(design.ColorSurfaceRecessedOnRaised()).
										Border(0.5, design.ColorSurfaceRim()).
										Padding(6, 12).
										Gap(2).
										Children(func() {
											for _, item := range grp.items {
												ui.Row(c).
													Key("sc-row-" + item.id).
													FillWidth().
													Height(30).
													AlignItems(ui.Center).
													Justify(ui.SpaceBetween).
													Gap(12).
													Children(func() {
														ui.Text(c, item.label).
															SingleLine().
															Font(theme.UIFamily()).
															FontSize(design.TextSM).
															TextColor(design.ColorForeground())
														renderShortcutKeyGroups(c, item.keyGroups)
													})
											}
										})
								})
							}
						})
					})
				})
		})
	})
}
