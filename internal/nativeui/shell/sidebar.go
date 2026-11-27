package shell

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (a *App) renderSidebar(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	bar := c.TitleBar()
	topInset := max(bar.Bottom+6, 40)

	sb := ui.Column(c).Key("mote-sidebar").
		Width(a.sidebarWidth).
		Shrink(0).
		FillHeight().
		Padding(0, 8, 10, 8).
		Gap(6)

	if !c.Vibrancy() {
		sb.Background(pal.BgLayout)
	}

	sb.Children(func() {
		// Frameless macOS traffic-light safe draggable titlebar spacer
		ui.Row(c).Key("sb-drag-top").FillWidth().Height(topInset).DragWindow()

		// Top utility micro-row: "+ 新建文档" + kind dropdown / "搜索 (⌘K)" / "折叠侧栏"
		u := a.unifiedUI()
		curFolder := currentTargetFolderID(target)
		ui.Row(c).Key("sb-tools").FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			newBtn := ui.ButtonBase(c.Key("sb-new-doc")).
				Label("新建文档").
				Grow(1).
				Height(28).
				PaddingX(8).
				Radius(7).
				Row().
				Gap(5).
				AlignItems(ui.Center).
				Background(pal.BgContainer).
				Border(0.5, pal.Border).
				Cursor(ui.CursorPointer)
			if newBtn.Hovered() {
				newBtn.Background(pal.BgHover)
			}
			newBtn.Children(func() {
				display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconSmall}).TextColor(pal.Primary)
				ui.Text(c, "新建文档").FontSize(12.5).FontWeight(500).TextColor(pal.Text).SingleLine()
			})
			if newBtn.Clicked() {
				a.createQuickDocAndOpen(curFolder)
			}

			if chosen := overlay.DropdownMenu(c.Key("sb-new-menu"), &u.sbNewMenuOpen, overlay.DropdownMenuProps{
				Items: newDocMenuItems(true),
			}, func(t ui.Element) {
				action.StyleActionIcon(c, t, lucide.ChevronDown(), action.ActionIconProps{
					Size:      lobetheme.Small,
					GlyphSize: 13,
					BlockSize: 26,
					Active:    u.sbNewMenuOpen,
					Title:     "新建笔记、白板或目录",
				})
			}); chosen != "" {
				a.handleNewDocMenuChoice(chosen, curFolder)
			}

			if action.ActionIcon(c.Key("sb-search-btn"), lucide.Search(), action.ActionIconProps{
				Size:  lobetheme.Small,
				Title: "搜索与命令 (⌘K)",
			}).Clicked() {
				a.OpenCommandSearch()
			}

			if action.ActionIcon(c.Key("sb-collapse-btn"), lucide.PanelLeftClose(), action.ActionIconProps{
				Size:  lobetheme.Small,
				Title: "折叠侧栏 (⌘\\)",
			}).Clicked() {
				a.ToggleSidebar()
			}
		})

		// Scrollable main navigation & unified folder/document/whiteboard tree
		ui.Scroll(c).Key("sb-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(4).PaddingY(2).Children(func() {
				tree := buildWorkspaceTree(snap.Folders, snap.Notes, snap.Whiteboards)
				allDocs := state.BuildUnifiedDocs(snap)
				sortMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)

				// 1. Pinned documents (notes + standalone whiteboards, collapsible)
				pinnedDocs := unifiedPinnedDocs(allDocs, sortMode, prefs.ManualOrder)
				if len(pinnedDocs) > 0 {
					a.renderSidebarPinnedSection(c, pal, pinnedDocs, target)
				}

				// 2. Primary nav: 我的文档 (unified notes + standalone whiteboards; drop target back to root!)
				a.renderSidebarRootDocsItem(c, pal, len(allDocs), target.Kind == state.NavHome)

				// 3. Unified multi-level "目录与文档" tree (folders + notes + standalone whiteboards)
				ui.Box(c).FillWidth().Height(0.5).MarginY(4).Background(pal.BorderSubtle)
				treeHdr := ui.Row(c).Key("sb-tree-hdr").FillWidth().Padding(2, 6).AlignItems(ui.Center).Justify(ui.SpaceBetween)
				treeHdr.Children(func() {
					ui.Text(c, "目录与文档").FontSize(11).FontWeight(600).TextColor(pal.TextTertiary).SingleLine()
					ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
						if chosen := overlay.DropdownMenu(c.Key("sb-tree-add-menu"), &u.sbTreeNewMenuOpen, overlay.DropdownMenuProps{
							Items: newDocMenuItems(true),
						}, func(t ui.Element) {
							action.StyleActionIcon(c, t, lucide.Plus(), action.ActionIconProps{
								Size:      lobetheme.Small,
								GlyphSize: 13,
								BlockSize: 20,
								Active:    u.sbTreeNewMenuOpen,
								Title:     "新建笔记、白板或目录",
							})
						}); chosen != "" {
							a.handleNewDocMenuChoice(chosen, nil)
						}
					})
				})
				if chosen := overlay.ContextMenu(c.Key("sb-tree-hdr-ctx"), treeHdr, overlay.DropdownMenuProps{
					Items: newDocMenuItems(true),
				}); chosen != "" {
					a.handleNewDocMenuChoice(chosen, nil)
				}

				a.renderSidebarFolderTree(c, pal, snap, prefs, tree, allDocs, target)

				// 4. Tags (collapsible)
				if len(snap.Tags) > 0 {
					ui.Box(c).FillWidth().Height(0.5).MarginY(4).Background(pal.BorderSubtle)
					a.renderSidebarTagsSection(c, pal, snap.Tags, target)
				}
			})
		})

		// Bottom utility section: 模板 / 数据库 (only when enabled!) / 回收站 + 设置 / 快捷键
		ui.Box(c).FillWidth().Height(0.5).Background(pal.BorderSubtle)
		ui.Column(c).Key("sb-bottom").FillWidth().Gap(2).Children(func() {
			a.renderSidebarNavRow(
				c, pal,
				"sb-nav-templates",
				lucide.LayoutTemplate(),
				"模板",
				fmt.Sprintf("%d", len(snap.Templates)),
				target.Kind == state.NavTemplates,
				func() { a.NavigateTo(state.NavTarget{Kind: state.NavTemplates}) },
			)

			// Single optional Database: zero cognitive footprint until enabled!
			if snap.Database != nil {
				dbCount := 0
				for _, n := range snap.Notes {
					if n.DeletedAt == nil && n.DatabaseID != nil && *n.DatabaseID == snap.Database.ID {
						dbCount++
					}
				}
				dbTitle := snap.Database.Name
				if strings.TrimSpace(dbTitle) == "" {
					dbTitle = "数据表"
				}
				a.renderSidebarNavRow(
					c, pal,
					"sb-nav-database",
					lucide.Database(),
					dbTitle,
					fmt.Sprintf("%d", dbCount),
					target.Kind == state.NavDatabase,
					func() { a.NavigateTo(state.NavTarget{Kind: state.NavDatabase}) },
				)
			}

			trashCount := len(snap.DeletedNotes) + len(snap.DeletedFolders) + len(snap.DeletedWhiteboards)
			trashBadge := ""
			if trashCount > 0 {
				trashBadge = fmt.Sprintf("%d", trashCount)
			}
			a.renderSidebarNavRow(
				c, pal,
				"sb-nav-trash",
				lucide.Trash2(),
				"回收站",
				trashBadge,
				target.Kind == state.NavTrash,
				func() { a.NavigateTo(state.NavTarget{Kind: state.NavTrash}) },
			)

			ui.Row(c).Key("sb-footer-tools").FillWidth().Margin(4, 0, 0, 0).Gap(4).AlignItems(ui.Center).Children(func() {
				settingsBtn := ui.ButtonBase(c.Key("sb-settings-btn")).
					Label("设置").
					Grow(1).
					Height(28).
					PaddingX(8).
					Radius(7).
					Row().
					Gap(6).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer)
				if settingsBtn.Hovered() {
					settingsBtn.Background(pal.BgHover)
				}
				settingsBtn.Children(func() {
					display.Icon(c, lucide.Settings(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextSecondary)
					ui.Text(c, "设置").FontSize(12.5).TextColor(pal.TextSecondary).SingleLine()
				})
				if settingsBtn.Clicked() {
					a.OpenSettings()
				}

				hotkeyBtn := ui.ButtonBase(c.Key("sb-shortcuts-btn")).
					Label("快捷键 (⌘/)").
					Height(28).
					PaddingX(8).
					Radius(7).
					Row().
					Gap(5).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer)
				if hotkeyBtn.Hovered() {
					hotkeyBtn.Background(pal.BgHover)
				}
				hotkeyBtn.Children(func() {
					display.Icon(c, lucide.Keyboard(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextSecondary)
					ui.Text(c, "⌘/").FontSize(11).TextColor(pal.TextTertiary).SingleLine()
				})
				if hotkeyBtn.Clicked() {
					a.OpenShortcuts()
				}
			})
		})
	})
}

func (a *App) renderSidebarResizer(c *ui.Context, pal theme.Palette) {
	handle := ui.Box(c).Key("sb-resizer").
		Width(4).
		Shrink(0).
		FillHeight().
		Cursor(ui.CursorResizeEW).
		HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown:
				if ev.Button != 0 {
					return false
				}
				a.sidebarResizing = true
				a.sidebarResizeOriginX = ev.X
				a.sidebarResizeStartW = a.sidebarWidth
				return true
			case ui.InputPointerMove:
				if !a.sidebarResizing {
					return false
				}
				// ev.X is local to the 4px handle which moves with sidebarWidth.
				delta := ev.X - a.sidebarResizeOriginX
				next := clampSidebarWidth(a.sidebarWidth + delta)
				if next != a.sidebarWidth {
					a.sidebarWidth = next
				}
				return true
			case ui.InputPointerUp:
				if !a.sidebarResizing {
					return false
				}
				a.sidebarResizing = false
				finalW := clampSidebarWidth(a.sidebarWidth)
				_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
					p.SidebarWidth = finalW
				})
				return true
			}
			return false
		})

	if handle.Hovered() || a.sidebarResizing {
		handle.Background(pal.Primary.Alpha(0.35))
	} else {
		handle.Background(pal.BorderSubtle)
	}
}

func (a *App) renderSidebarRootDocsItem(c *ui.Context, pal theme.Palette, count int, active bool) {
	// Nested drop targets accept DragFolderPayload, DragNotePayload, AND DragWhiteboardPayload to move back to root.
	folderDrop := ui.Box(c).Key("sb-drop-root-folder").FillWidth().Radius(7)
	folderOver := false
	if payload, ok := ui.DragOver[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" {
		folderOver = true
	}
	if payload, ok := ui.Drop[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" {
		a.moveFolderToParent(payload.FolderID, nil)
	}

	folderDrop.Children(func() {
		noteDrop := ui.Box(c).Key("sb-drop-root-note").FillWidth().Radius(7)
		noteOver := false
		if payload, ok := ui.DragOver[state.DragNotePayload](noteDrop); ok && payload.NoteID != "" {
			noteOver = true
		}
		if payload, ok := ui.Drop[state.DragNotePayload](noteDrop); ok && payload.NoteID != "" {
			a.moveNoteToFolder(payload.NoteID, nil)
		}
		noteDrop.Children(func() {
			wbDrop := ui.Box(c).Key("sb-drop-root-wb").FillWidth().Radius(7)
			wbOver := false
			if payload, ok := ui.DragOver[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
				wbOver = true
			}
			if payload, ok := ui.Drop[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
				a.moveWhiteboardToFolder(payload.WhiteboardID, nil)
			}
			if folderOver || noteOver || wbOver {
				wbDrop.Background(pal.PrimarySoft).Border(1, pal.Primary)
			}
			wbDrop.Children(func() {
				a.renderSidebarNavRow(
					c, pal,
					"sb-nav-home",
					lucide.FileText(),
					"我的文档",
					fmt.Sprintf("%d", count),
					active,
					func() { a.NavigateTo(state.NavTarget{Kind: state.NavHome}) },
				)
			})
		})
	})
}

func (a *App) renderSidebarNavRow(
	c *ui.Context,
	pal theme.Palette,
	key string,
	icon *ui.SVG,
	label string,
	badge string,
	active bool,
	onClick func(),
) {
	row := ui.ButtonBase(c.Key(key)).
		Label(label).
		FillWidth().
		Height(29).
		PaddingX(8).
		Radius(7).
		Row().
		Gap(8).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)
	if active {
		row.Background(pal.BgActive)
	} else if row.Hovered() {
		row.Background(pal.BgHover)
	}
	row.Children(func() {
		icCol := pal.TextSecondary
		fgCol := pal.Text
		if active {
			icCol = pal.Primary
		}
		if icon != nil {
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).TextColor(icCol)
		}
		ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(fgCol).Grow(1).Shrink(1).SingleLine()
		if badge != "" {
			ui.Text(c, badge).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
		}
	})
	if row.Clicked() && onClick != nil {
		onClick()
	}
}

func (a *App) renderSidebarPinnedSection(
	c *ui.Context,
	pal theme.Palette,
	pinned []state.DocItem,
	target state.NavTarget,
) {
	hdr := ui.ButtonBase(c.Key("sb-pinned-hdr")).
		Label("置顶文档").
		FillWidth().
		Padding(3, 6).
		Radius(6).
		Row().
		Gap(5).
		Justify(ui.Start).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)
	if hdr.Hovered() {
		hdr.Background(pal.BgHover)
	}
	hdr.Children(func() {
		chev := lucide.ChevronRight()
		if a.pinnedOpen {
			chev = lucide.ChevronDown()
		}
		ui.Icon(c, chev).FontSize(12).TextColor(pal.TextTertiary)
		ui.Text(c, fmt.Sprintf("置顶文档 (%d)", len(pinned))).FontSize(11).FontWeight(600).TextColor(pal.TextTertiary).SingleLine()
	})
	if hdr.Clicked() {
		a.pinnedOpen = !a.pinnedOpen
	}

	if !a.pinnedOpen {
		return
	}
	ui.Column(c).Key("sb-pinned-list").FillWidth().Gap(1).Children(func() {
		for _, doc := range pinned {
			active := target.Equal(doc.NavTarget())
			a.renderUnifiedSidebarDocRow(c, pal, "sb-pin-"+string(doc.Kind)+"-"+doc.ID, doc, 0, active)
		}
	})
}

func (a *App) renderSidebarFolderTree(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	tree workspaceTree,
	allDocs []state.DocItem,
	target state.NavTarget,
) {
	sortMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)
	uiTree := ui.TreeBase(c.Key("sb-doc-tree"))
	uiTree.Root.FillWidth().Gap(1).Children(func() {
		var walkFolder func(node *folderTreeNode, depth int)
		walkFolder = func(node *folderTreeNode, depth int) {
			f := node.Info
			openVal := a.folderOpen[f.ID]
			openPtr := &openVal

			// Nested Drop containers for DragFolderPayload, DragNotePayload, and DragWhiteboardPayload
			// so dragging folders, notes, or whiteboards onto a folder row moves them cleanly.
			folderDrop := ui.Box(c).Key("sb-fdrop-f-" + f.ID).FillWidth().Radius(7)
			over := false
			if p, ok := ui.DragOver[state.DragFolderPayload](folderDrop); ok && p.FolderID != "" && p.FolderID != f.ID {
				over = true
			}
			if p, ok := ui.Drop[state.DragFolderPayload](folderDrop); ok && p.FolderID != "" && p.FolderID != f.ID {
				id := f.ID
				a.moveFolderToParent(p.FolderID, &id)
			}

			folderDrop.Children(func() {
				noteDrop := ui.Box(c).Key("sb-fdrop-n-" + f.ID).FillWidth().Radius(7)
				if p, ok := ui.DragOver[state.DragNotePayload](noteDrop); ok && p.NoteID != "" {
					over = true
				}
				if p, ok := ui.Drop[state.DragNotePayload](noteDrop); ok && p.NoteID != "" {
					id := f.ID
					a.moveNoteToFolder(p.NoteID, &id)
				}

				noteDrop.Children(func() {
					wbDrop := ui.Box(c).Key("sb-fdrop-w-" + f.ID).FillWidth().Radius(7)
					if p, ok := ui.DragOver[state.DragWhiteboardPayload](wbDrop); ok && p.WhiteboardID != "" {
						over = true
					}
					if p, ok := ui.Drop[state.DragWhiteboardPayload](wbDrop); ok && p.WhiteboardID != "" {
						id := f.ID
						a.moveWhiteboardToFolder(p.WhiteboardID, &id)
					}
					if over {
						wbDrop.Background(pal.PrimarySoft).Border(1, pal.Primary)
					}

					wbDrop.Children(func() {
						c.Key("sb-folder-row-" + f.ID)
						item := uiTree.Item(openPtr)
						isSelected := (target.Kind == state.NavFolder && target.ID == f.ID) || a.selectedFolderID == f.ID
						indent := 6 + float32(depth)*14

						row := item.Row.
							FillWidth().
							Height(28).
							Padding(0, 6, 0, indent).
							Radius(7).
							Gap(5).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer)

						// Native ui.Drag with state.DragFolderPayload -> works for BOTH sidebar reparenting AND whiteboard Frame drop!
						if a.renamingFolderID != f.ID {
							row.Drag(state.DragFolderPayload{
								FolderID: f.ID,
								Name:     f.Name,
							})
						}

						if target.Kind == state.NavFolder && target.ID == f.ID {
							row.Background(pal.BgActive)
						} else if row.Hovered() {
							row.Background(pal.BgHover)
						}

						var toggleClicked bool
						row.Children(func() {
							chevBtn := ui.ButtonBase(c.Key("sb-ftog-"+f.ID)).
								Label("展开目录").
								Size(16, 16).
								Radius(4).
								AlignItems(ui.Center).
								Justify(ui.Center)
							chevBtn.Children(func() {
								ic := lucide.ChevronRight()
								if openVal {
									ic = lucide.ChevronDown()
								}
								ui.Icon(c, ic).FontSize(12).TextColor(pal.TextTertiary)
							})
							if chevBtn.Clicked() {
								toggleClicked = true
							}

							folderIcon := lucide.Folder()
							if openVal {
								folderIcon = lucide.FolderOpen()
							}
							icCol := pal.TextSecondary
							if isSelected {
								icCol = pal.Primary
							}
							ui.Icon(c, folderIcon).FontSize(14).TextColor(icCol)

							if a.renamingFolderID == f.ID {
								inp := ui.TextInputBase(c.Key("sb-frename-"+f.ID), &a.renamingFolderText).
									Grow(1).
									Shrink(1).
									MinWidth(40).
									Height(22).
									PaddingX(4).
									Radius(4).
									Background(pal.BgContainer).
									Border(1, pal.Primary).
									FontSize(12.5).
									TextColor(pal.Text).
									FocusRing(false)
								if a.renamingFolderFocus {
									inp.Focus()
									a.renamingFolderFocus = false
								}
								if inp.Shortcut(0, ui.KeyEscape) {
									a.renamingFolderID = ""
									a.renamingFolderText = ""
								} else if inp.Submitted() || inp.FocusLeft() {
									a.commitRenameFolder()
								}
							} else {
								ui.Text(c, f.Name).FontSize(13).FontWeight(500).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()
								totalItems := state.FolderItemCount(snap, f.ID)
								if totalItems > 0 {
									ui.Text(c, fmt.Sprintf("%d", totalItems)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
								}
							}
						})

						// Context menu on folder row (overlay.ContextMenu)
						chosen := overlay.ContextMenu(c.Key("sb-fctx-"+f.ID), row, overlay.DropdownMenuProps{
							Items: []overlay.MenuItem{
								{Key: "new_note", Label: "在此目录新建笔记", Icon: lucide.FilePlus()},
								{Key: "new_wb", Label: "在此目录新建白板", Icon: lucide.PenTool()},
								{Key: "new_sub", Label: "新建子目录", Icon: lucide.FolderPlus()},
								{Key: "rename", Label: "重命名", Icon: lucide.Pencil(), Hotkey: "f2"},
								{Divider: true},
								{Key: "delete", Label: "删除目录", Icon: lucide.Trash2(), Danger: true},
							},
						})
						switch chosen {
						case "new_note":
							id := f.ID
							a.createNoteInFolderAndOpen(&id)
						case "new_wb":
							id := f.ID
							a.createWhiteboardInFolderAndOpen(&id)
						case "new_sub":
							id := f.ID
							a.openCreateFolderModal(&id)
						case "rename":
							a.startRenameFolder(f.ID, f.Name)
						case "delete":
							a.deleteFolderToTrash(f.ID)
						}

						if toggleClicked {
							openVal = !openVal
						} else if row.Clicked() && a.renamingFolderID != f.ID {
							a.selectedFolderID = f.ID
							a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: f.ID})
						}
						if openVal != a.folderOpen[f.ID] {
							a.folderOpen[f.ID] = openVal
						}

						if openVal {
							item.Group(func() {
								for _, child := range node.Children {
									walkFolder(child, depth+1)
								}
								folderDocs := unifiedDocsInFolder(allDocs, f.ID, sortMode, prefs.ManualOrder)
								for _, doc := range folderDocs {
									a.renderUnifiedSidebarDocRow(
										c, pal,
										"sb-fdoc-"+string(doc.Kind)+"-"+doc.ID,
										doc,
										depth+1,
										target.Equal(doc.NavTarget()),
									)
								}
							})
						}
					})
				})
			})
		}

		for _, rootF := range tree.RootFolders {
			walkFolder(rootF, 0)
		}
		rootDocs := unifiedDocsInFolder(allDocs, "", sortMode, prefs.ManualOrder)
		for _, doc := range rootDocs {
			a.renderUnifiedSidebarDocRow(
				c, pal,
				"sb-rdoc-"+string(doc.Kind)+"-"+doc.ID,
				doc,
				0,
				target.Equal(doc.NavTarget()),
			)
		}
	})
}

func (a *App) renderSidebarTagsSection(
	c *ui.Context,
	pal theme.Palette,
	tags []noteops.TagInfo,
	target state.NavTarget,
) {
	hdr := ui.ButtonBase(c.Key("sb-tags-hdr")).
		Label("标签").
		FillWidth().
		Padding(3, 6).
		Radius(6).
		Row().
		Gap(5).
		Justify(ui.Start).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)
	if hdr.Hovered() {
		hdr.Background(pal.BgHover)
	}
	hdr.Children(func() {
		chev := lucide.ChevronRight()
		if a.tagsOpen {
			chev = lucide.ChevronDown()
		}
		ui.Icon(c, chev).FontSize(12).TextColor(pal.TextTertiary)
		ui.Text(c, fmt.Sprintf("标签 (%d)", len(tags))).FontSize(11).FontWeight(600).TextColor(pal.TextTertiary).SingleLine()
	})
	if hdr.Clicked() {
		a.tagsOpen = !a.tagsOpen
	}

	if !a.tagsOpen {
		return
	}
	ui.Column(c).Key("sb-tags-list").FillWidth().Gap(1).Children(func() {
		for _, tg := range tags {
			t := tg
			active := target.Kind == state.NavTag && strings.EqualFold(target.ID, t.Label)
			a.renderSidebarNavRow(
				c, pal,
				"sb-tag-"+t.ID,
				lucide.Hash(),
				t.Label,
				fmt.Sprintf("%d", t.Count),
				active,
				func() { a.NavigateTo(state.NavTarget{Kind: state.NavTag, ID: t.Label}) },
			)
		}
	})
}
