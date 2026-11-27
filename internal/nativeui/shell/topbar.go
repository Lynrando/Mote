package shell

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (a *App) renderTopBar(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	bar := c.TitleBar()
	barH := max(bar.Height, 44)

	// Avoid macOS traffic light buttons whenever the left sidebar is hidden or in focus mode.
	padLeft := float32(14)
	if prefs.SidebarCollapsed || a.focusMode {
		padLeft = max(bar.Left+12, 82)
	}

	topRow := ui.Row(c).Key("mote-topbar").
		FillWidth().
		Height(barH).
		Padding(0, 14, 0, padLeft).
		Gap(8).
		AlignItems(ui.Center).
		Background(pal.BgPaper)

	if !a.focusMode {
		topRow.BorderWidth(0, 0, 0.5, 0).BorderColor(pal.BorderSubtle)
	}

	topRow.Children(func() {
		if a.focusMode {
			// In Focus Mode keep topbar ultra-minimal: drag track + whisper-quiet exit pill.
			ui.Row(c).Grow(1).FillHeight().DragWindow()
			exitBtn := ui.ButtonBase(c.Key("top-exit-focus")).
				Label("退出专注模式").
				Padding(4, 10).
				Radius(8).
				Row().
				Gap(6).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Background(pal.BgSubtle).
				Border(0.5, pal.Border)
			if exitBtn.Hovered() {
				exitBtn.Background(pal.BgHover)
			}
			exitBtn.Children(func() {
				display.Icon(c, lucide.Minimize2(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextSecondary)
				ui.Text(c, "退出专注").FontSize(12).TextColor(pal.TextSecondary).SingleLine()
				display.Hotkey(c, "mod+.", display.HotkeyProps{Size: lobetheme.Small, Compact: true, Variant: display.HotkeyBorderless})
			})
			if exitBtn.Clicked() {
				a.ToggleFocusMode()
			}
			return
		}

		// --- Left cluster: optional expand sidebar + restrained < > NavHistory + quiet breadcrumb ---
		if prefs.SidebarCollapsed {
			if action.ActionIcon(c.Key("top-expand-sidebar"), lucide.PanelLeftOpen(), action.ActionIconProps{
				Size:  lobetheme.Small,
				Title: "展开侧边栏 (⌘\\)",
			}).Clicked() {
				a.ToggleSidebar()
			}
		}

		canBack := a.st.History().CanBack()
		canForward := a.st.History().CanForward()

		ui.Row(c).Key("top-nav-hist").Gap(2).AlignItems(ui.Center).Children(func() {
			backBtn := action.ActionIcon(c.Key("top-back"), lucide.ChevronLeft(), action.ActionIconProps{
				Size:  lobetheme.Small,
				Title: "后退 (⌘[)",
			})
			if !canBack {
				backBtn.Disabled(true).Opacity(0.35)
			} else if backBtn.Clicked() {
				a.NavigateBack()
			}

			fwdBtn := action.ActionIcon(c.Key("top-fwd"), lucide.ChevronRight(), action.ActionIconProps{
				Size:  lobetheme.Small,
				Title: "前进 (⌘])",
			})
			if !canForward {
				fwdBtn.Disabled(true).Opacity(0.35)
			} else if fwdBtn.Clicked() {
				a.NavigateForward()
			}
		})

		// Quiet breadcrumb or editable whiteboard title
		if target.Kind == state.NavWhiteboard {
			a.renderTopBarWhiteboardBreadcrumb(c, pal, snap, target.ID)
		} else {
			a.renderTopBarBreadcrumb(c, pal, snap, target)
		}

		// Draggable empty spacer band so user can grab titlebar to move the frameless window.
		ui.Row(c).Key("top-drag-spacer").Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

		// --- Right cluster: view-contextual Quiet actions ---
		switch target.Kind {
		case state.NavNote:
			a.renderTopBarNoteActions(c, pal, prefs, target.ID)
		case state.NavWhiteboard:
			a.renderTopBarWhiteboardActions(c, pal, target.ID)
		case state.NavDatabase:
			a.renderTopBarDatabaseActions(c, pal, snap)
		case state.NavHome, state.NavFolder, state.NavTag:
			folderID := currentTargetFolderID(target)
			allowFolder := target.Kind == state.NavHome || target.Kind == state.NavFolder
			if allowFolder {
				if action.ActionIcon(c.Key("top-new-folder"), lucide.FolderPlus(), action.ActionIconProps{
					Size:  lobetheme.Small,
					Title: "新建目录",
				}).Clicked() {
					a.openCreateFolderModal(folderID)
				}
			}
			u := a.unifiedUI()
			if chosen := overlay.DropdownMenu(c.Key("top-new-menu"), &u.topNewMenuOpen, overlay.DropdownMenuProps{
				Items: newDocMenuItems(allowFolder),
			}, func(t ui.Element) {
				action.StyleButton(c, t, "+ 新建", action.ButtonProps{
					Variant: action.Filled,
					Size:    lobetheme.Small,
				})
			}); chosen != "" {
				a.handleNewDocMenuChoice(chosen, folderID)
			}
		}
	})
}

func (a *App) renderTopBarBreadcrumb(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	target state.NavTarget,
) {
	var items []nav.BreadcrumbItem
	switch target.Kind {
	case state.NavHome:
		items = []nav.BreadcrumbItem{{Title: "我的文档"}}
	case state.NavFolder:
		items = append(items, nav.BreadcrumbItem{
			Title:   "我的文档",
			OnClick: func() { a.NavigateTo(state.NavTarget{Kind: state.NavHome}) },
		})
		for _, f := range folderBreadcrumbChain(snap.Folders, target.ID) {
			fid := f.ID
			items = append(items, nav.BreadcrumbItem{
				Title:   f.Name,
				OnClick: func() { a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: fid}) },
			})
		}
	case state.NavTag:
		items = []nav.BreadcrumbItem{
			{Title: "我的文档", OnClick: func() { a.NavigateTo(state.NavTarget{Kind: state.NavHome}) }},
			{Title: "#" + target.ID},
		}
	case state.NavNote:
		_, activeNote := a.currentActiveNote()
		if activeNote != nil && activeNote.DatabaseID != nil {
			dbTitle := "数据表"
			if snap.Database != nil && snap.Database.Name != "" {
				dbTitle = snap.Database.Name
			}
			items = append(items, nav.BreadcrumbItem{
				Title:   dbTitle,
				OnClick: func() { a.NavigateTo(state.NavTarget{Kind: state.NavDatabase}) },
			})
		} else {
			items = append(items, nav.BreadcrumbItem{
				Title:   "我的文档",
				OnClick: func() { a.NavigateTo(state.NavTarget{Kind: state.NavHome}) },
			})
			var fid string
			if activeNote != nil && activeNote.FolderID != nil {
				fid = *activeNote.FolderID
			} else if sum, ok := a.st.FindNote(target.ID); ok && sum.FolderID != nil {
				fid = *sum.FolderID
			}
			if fid != "" {
				for _, f := range folderBreadcrumbChain(snap.Folders, fid) {
					id := f.ID
					items = append(items, nav.BreadcrumbItem{
						Title:   f.Name,
						OnClick: func() { a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: id}) },
					})
				}
			}
		}
		title := noteDisplayTitle(a.noteTitle, "")
		if activeNote != nil {
			title = noteDisplayTitle(a.noteTitle, activeNote.Excerpt)
		}
		items = append(items, nav.BreadcrumbItem{Title: truncateRunes(title, 34)})
	case state.NavWhiteboards:
		items = []nav.BreadcrumbItem{{Title: "我的文档"}}
	case state.NavTemplates:
		items = []nav.BreadcrumbItem{{Title: "模板"}}
	case state.NavDatabase:
		dbTitle := "数据表"
		if snap.Database != nil && snap.Database.Name != "" {
			dbTitle = snap.Database.Name
		}
		items = []nav.BreadcrumbItem{{Title: dbTitle}}
	case state.NavTrash:
		items = []nav.BreadcrumbItem{{Title: "回收站"}}
	}

	if len(items) > 0 {
		nav.Breadcrumb(c.Key("top-breadcrumb"), nav.BreadcrumbProps{Items: items}).Shrink(1)
	}
}

func (a *App) renderTopBarWhiteboardBreadcrumb(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot, wbID string) {
	ui.Row(c).Key("top-wb-crumb").Gap(4).AlignItems(ui.Center).Children(func() {
		rootBtn := ui.ButtonBase(c.Key("top-wb-home-link")).
			Label("我的文档").
			Padding(2, 6).
			Radius(6).
			Cursor(ui.CursorPointer)
		if rootBtn.Hovered() {
			rootBtn.Background(pal.BgHover)
		}
		rootBtn.Children(func() {
			ui.Text(c, "我的文档").FontSize(13).TextColor(pal.TextSecondary).SingleLine()
		})
		if rootBtn.Clicked() {
			a.NavigateTo(state.NavTarget{Kind: state.NavHome})
		}

		// Render ancestor folder breadcrumbs if this whiteboard lives inside a folder.
		var folderID string
		if sum, ok := a.st.FindWhiteboard(wbID); ok && sum.FolderID != nil {
			folderID = *sum.FolderID
		}
		if folderID != "" {
			for _, f := range folderBreadcrumbChain(snap.Folders, folderID) {
				fid := f.ID
				fname := f.Name
				display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
				fBtn := ui.ButtonBase(c.Key("top-wb-folder-"+fid)).
					Label(fname).
					Padding(2, 6).
					Radius(6).
					Cursor(ui.CursorPointer)
				if fBtn.Hovered() {
					fBtn.Background(pal.BgHover)
				}
				fBtn.Children(func() {
					ui.Text(c, fname).FontSize(13).TextColor(pal.TextSecondary).SingleLine()
				})
				if fBtn.Clicked() {
					a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: fid})
				}
			}
		}

		display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
		display.Icon(c, lucide.PenTool(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)

		prevTitle := a.wbTitle
		inp := ui.TextInputBase(c.Key("top-wb-title-"+wbID), &a.wbTitle).
			Width(200).
			Padding(3, 6).
			Radius(6).
			FontSize(13.5).
			FontWeight(500).
			TextColor(pal.Text).
			Placeholder("未命名白板").
			PlaceholderColor(pal.TextTertiary).
			FocusRing(false)
		if inp.Hovered() && !inp.Focused() {
			inp.Background(pal.BgHover)
		} else if inp.Focused() {
			inp.Background(pal.BgSubtle).Border(0.75, pal.Primary)
		}
		if inp.Submitted() || (prevTitle != a.wbTitle && !inp.Focused()) {
			a.saveWhiteboardTitle(wbID, a.wbTitle)
		}
		if inp.FocusLeft() {
			a.saveWhiteboardTitle(wbID, a.wbTitle)
		}
	})
}

func (a *App) renderTopBarNoteActions(c *ui.Context, pal theme.Palette, prefs state.UIPrefs, noteID string) {
	a.mu.Lock()
	dirty := a.noteDirty
	saving := a.noteSaving
	a.mu.Unlock()

	ui.Row(c).Key("top-note-actions").Gap(6).AlignItems(ui.Center).Children(func() {
		statusText := "已保存"
		statusColor := pal.TextTertiary
		if saving {
			statusText = "保存中…"
			statusColor = pal.Primary
		} else if dirty {
			statusText = "编辑中"
			statusColor = pal.Warning
		}
		ui.Text(c, statusText).FontSize(11.5).TextColor(statusColor).SingleLine()

		pinned := false
		if _, activeNote := a.currentActiveNote(); activeNote != nil && activeNote.ID == noteID {
			pinned = activeNote.Pinned
		} else if sum, ok := a.st.FindNote(noteID); ok {
			pinned = sum.Pinned
		}
		pinBtn := action.ActionIcon(c.Key("top-note-pin"), lucide.Star(), action.ActionIconProps{
			Size:   lobetheme.Small,
			Active: pinned,
			Title:  "置顶笔记",
		})
		if pinned {
			pinBtn.TextColor(pal.Warning)
		}
		if pinBtn.Clicked() {
			a.toggleNotePin(noteID, pinned)
		}

		if action.ActionIcon(c.Key("top-note-focus"), lucide.Maximize2(), action.ActionIconProps{
			Size:  lobetheme.Small,
			Title: "专注模式 (⌘.)",
		}).Clicked() {
			a.ToggleFocusMode()
		}

		widthLabel := "切换宽幅纸张 (1120px)"
		if prefs.PaperWidth >= theme.WidthWide {
			widthLabel = "切换标准纸张 (820px)"
		}
		typoLabel := "切换排版：Craft 风格"
		if prefs.Typography == theme.TypographyCraft {
			typoLabel = "切换排版：飞书风格"
		}

		chosen := overlay.DropdownMenu(c.Key("top-note-more"), &a.topMenuOpen, overlay.DropdownMenuProps{
			Items: []overlay.MenuItem{
				{Key: "revisions", Label: "版本历史", Icon: lucide.History()},
				{Key: "save_tpl", Label: "存为模板", Icon: lucide.LayoutTemplate()},
				{Key: "export_md", Label: "导出 Markdown", Icon: lucide.FileDown()},
				{Divider: true},
				{Key: "toggle_width", Label: widthLabel, Icon: lucide.SlidersHorizontal()},
				{Key: "toggle_typo", Label: typoLabel, Icon: lucide.BookOpen()},
				{Divider: true},
				{Key: "trash", Label: "移入回收站", Icon: lucide.Trash2(), Danger: true},
			},
		}, func(t ui.Element) {
			action.StyleActionIcon(c, t, lucide.Ellipsis(), action.ActionIconProps{
				Size:   lobetheme.Small,
				Active: a.topMenuOpen,
				Title:  "更多操作",
			})
		})

		switch chosen {
		case "revisions":
			a.OpenRevisions(noteID)
		case "save_tpl":
			a.openSaveAsTemplateModal()
		case "export_md":
			a.exportActiveNoteMarkdown(noteID)
		case "toggle_width":
			nextW := theme.WidthWide
			if prefs.PaperWidth >= theme.WidthWide {
				nextW = theme.WidthStandard
			}
			_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
				p.PaperWidth = nextW
			})
		case "toggle_typo":
			nextT := theme.TypographyCraft
			if prefs.Typography == theme.TypographyCraft {
				nextT = theme.TypographyFeishu
			}
			_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
				p.Typography = nextT
			})
		case "trash":
			a.deleteNoteToTrash(noteID)
		}
	})
}

func (a *App) renderTopBarWhiteboardActions(c *ui.Context, pal theme.Palette, wbID string) {
	ui.Row(c).Key("top-wb-actions").Gap(6).AlignItems(ui.Center).Children(func() {
		// Explicit "附加笔记" primary/filled button
		attachBtn := ui.ButtonBase(c.Key("top-wb-attach")).
			Label("附加笔记").
			Height(26).
			PaddingX(10).
			Radius(7).
			Row().
			Gap(5).
			AlignItems(ui.Center).
			Background(pal.PrimarySoft).
			Border(0.75, pal.Primary).
			Cursor(ui.CursorPointer)
		if attachBtn.Hovered() {
			attachBtn.Background(pal.PrimarySoft)
		}
		attachBtn.Children(func() {
			display.Icon(c, lucide.FilePlus(), display.IconProps{Size: display.IconSmall}).TextColor(pal.Primary)
			ui.Text(c, "附加笔记").FontSize(12.5).FontWeight(500).TextColor(pal.Primary).SingleLine()
		})
		if attachBtn.Clicked() && a.wbHandle != nil {
			a.wbHandle.OpenNotePicker()
		}

		// Undo / Redo
		undoBtn := action.ActionIcon(c.Key("top-wb-undo"), lucide.Undo2(), action.ActionIconProps{
			Size:  lobetheme.Small,
			Title: "撤销 (⌘Z)",
		})
		if a.wbHandle == nil || !a.wbHandle.CanUndo() {
			undoBtn.Disabled(true).Opacity(0.35)
		} else if undoBtn.Clicked() {
			a.wbHandle.Undo()
		}

		redoBtn := action.ActionIcon(c.Key("top-wb-redo"), lucide.Redo2(), action.ActionIconProps{
			Size:  lobetheme.Small,
			Title: "重做 (⌘⇧Z)",
		})
		if a.wbHandle == nil || !a.wbHandle.CanRedo() {
			redoBtn.Disabled(true).Opacity(0.35)
		} else if redoBtn.Clicked() {
			a.wbHandle.Redo()
		}

		// Save status micro-dot
		ui.Row(c).Gap(4).AlignItems(ui.Center).PaddingX(4).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(pal.Success)
			ui.Text(c, "实时保存").FontSize(11).TextColor(pal.TextTertiary).SingleLine()
		})

		// Export SVG / PNG dropdown
		exportChoice := overlay.DropdownMenu(c.Key("top-wb-export"), &a.wbExportOpen, overlay.DropdownMenuProps{
			Items: []overlay.MenuItem{
				{Key: "svg", Label: "导出 SVG 矢量图", Icon: lucide.Download()},
				{Key: "png", Label: "导出 PNG 高清图", Icon: lucide.FileDown()},
			},
		}, func(t ui.Element) {
			action.StyleButton(c, t, "导出", action.ButtonProps{
				Variant: action.Default,
				Size:    lobetheme.Small,
			})
		})
		switch exportChoice {
		case "svg":
			a.exportWhiteboardSVG(a.wbHandle, a.wbTitle)
		case "png":
			a.exportWhiteboardPNG(a.wbHandle, a.wbTitle)
		}

		// Pin star
		pinBtn := action.ActionIcon(c.Key("top-wb-pin"), lucide.Star(), action.ActionIconProps{
			Size:   lobetheme.Small,
			Active: a.wbPinned,
			Title:  "置顶白板",
		})
		if a.wbPinned {
			pinBtn.TextColor(pal.Warning)
		}
		if pinBtn.Clicked() {
			a.toggleWhiteboardPin(wbID, a.wbPinned)
		}

		// Delete whiteboard
		if action.ActionIcon(c.Key("top-wb-delete"), lucide.Trash2(), action.ActionIconProps{
			Size:   lobetheme.Small,
			Danger: true,
			Title:  "移入回收站",
		}).Clicked() {
			a.deleteWhiteboardToTrash(wbID)
		}
	})
}

func (a *App) renderTopBarDatabaseActions(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	if snap.Database == nil {
		return
	}
	ui.Row(c).Key("top-db-actions").Gap(6).AlignItems(ui.Center).Children(func() {
		if action.Button(c.Key("top-db-schema"), "属性管理", action.ButtonProps{
			Variant: action.Default,
			Size:    lobetheme.Small,
		}).Clicked() {
			a.dbSchemaOpen = true
		}
		if action.Button(c.Key("top-db-new"), "+ 新建记录", action.ButtonProps{
			Variant: action.Primary,
			Size:    lobetheme.Small,
		}).Clicked() {
			dbID := snap.Database.ID
			a.createBlankNoteAndOpen(nil, &dbID)
		}
	})
}

func (a *App) exportActiveNoteMarkdown(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.flushActiveNote()
	filename, md, err := ops.ExportNoteMarkdown(context.Background(), noteID)
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "导出 Markdown 失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.saveFileWithDialog(filename, []byte(md), "Markdown", []string{"md"})
}

func (a *App) saveWhiteboardTitle(wbID, nextTitle string) {
	ops := a.st.NoteOps()
	if ops == nil || wbID == "" {
		return
	}
	clean := strings.TrimSpace(nextTitle)
	if clean == "" {
		clean = "未命名白板"
	}
	if sum, ok := a.st.FindWhiteboard(wbID); ok && strings.TrimSpace(sum.Title) == clean {
		return
	}
	if _, err := ops.UpdateWhiteboard(context.Background(), wbID, noteops.UpdateWhiteboardInput{Title: &clean}); err != nil {
		a.pushToast(feedback.ToastProps{Title: "更新白板标题失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.wbTitle = clean
	_ = a.st.Refresh(context.Background())
}

func (a *App) toggleWhiteboardPin(wbID string, currentlyPinned bool) {
	ops := a.st.NoteOps()
	if ops == nil || wbID == "" {
		return
	}
	next := model.FlexBool(!currentlyPinned)
	if _, err := ops.UpdateWhiteboard(context.Background(), wbID, noteops.UpdateWhiteboardInput{Pinned: &next}); err != nil {
		a.pushToast(feedback.ToastProps{Title: "更新置顶状态失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.wbPinned = !currentlyPinned
	_ = a.st.Refresh(context.Background())
}

func (a *App) deleteWhiteboardToTrash(wbID string) {
	ops := a.st.NoteOps()
	if ops == nil || wbID == "" {
		return
	}
	var parentFolderID string
	if sum, ok := a.st.FindWhiteboard(wbID); ok && sum.FolderID != nil {
		parentFolderID = strings.TrimSpace(*sum.FolderID)
	}
	if a.wbHandle != nil {
		_ = a.wbHandle.FlushSave()
	}
	if _, err := ops.DeleteWhiteboard(context.Background(), wbID, false); err != nil {
		a.pushToast(feedback.ToastProps{Title: "删除白板失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	if cur := a.st.History().Current(); cur.Kind == state.NavWhiteboard && cur.ID == wbID {
		if parentFolderID != "" {
			if _, ok := a.st.FindFolder(parentFolderID); ok {
				a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: parentFolderID})
			} else {
				a.NavigateTo(state.NavTarget{Kind: state.NavHome})
			}
		} else {
			a.NavigateTo(state.NavTarget{Kind: state.NavHome})
		}
	}
	a.pushToast(feedback.ToastProps{Title: "白板已移入回收站", Type: feedback.ToastInfo, Timeout: 2500 * time.Millisecond})
}

func (a *App) exportWhiteboardSVG(h interface{ ExportSVG() string }, title string) {
	if h == nil {
		return
	}
	svg := h.ExportSVG()
	name := sanitizeFilename(title, "whiteboard") + ".svg"
	a.saveFileWithDialog(name, []byte(svg), "SVG Image", []string{"svg"})
}

func (a *App) exportWhiteboardPNG(h interface{ ExportPNG() ([]byte, error) }, title string) {
	if h == nil {
		return
	}
	pngBytes, err := h.ExportPNG()
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "导出 PNG 失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	name := sanitizeFilename(title, "whiteboard") + ".png"
	a.saveFileWithDialog(name, pngBytes, "PNG Image", []string{"png"})
}

func (a *App) openCreateFolderModal(parentID *string) {
	a.createFolderParentID = parentID
	a.createFolderName = ""
	a.createFolderOpen = true
	a.st.Invalidate()
}

func (a *App) renderCreateFolderModal(c *ui.Context, pal theme.Palette) {
	if !a.createFolderOpen {
		return
	}
	title := "新建目录"
	if a.createFolderParentID != nil && *a.createFolderParentID != "" {
		if f, ok := a.st.FindFolder(*a.createFolderParentID); ok {
			title = fmt.Sprintf("在「%s」下新建子目录", f.Name)
		}
	}
	ok := feedback.Modal(c.Key("create-folder-modal"), &a.createFolderOpen, feedback.ModalProps{
		Title:      title,
		Width:      420,
		OkText:     "创建",
		CancelText: "取消",
	}, func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "目录名称").FontSize(12.5).TextColor(pal.TextSecondary)
			inp := ui.TextInputBase(c.Key("create-folder-name"), &a.createFolderName).
				FillWidth().
				Height(34).
				PaddingX(10).
				Radius(8).
				Background(pal.BgContainer).
				Border(1, pal.BorderStrong).
				TextColor(pal.Text).
				FontSize(14).
				Placeholder("例如：工作、阅读笔记…").
				PlaceholderColor(pal.TextTertiary)
			if inp.Submitted() && strings.TrimSpace(a.createFolderName) != "" {
				name := a.createFolderName
				parent := a.createFolderParentID
				a.createFolderOpen = false
				a.createFolderName = ""
				a.createFolderParentID = nil
				a.createFolderNow(name, parent)
			}
		})
	})
	if ok && strings.TrimSpace(a.createFolderName) != "" {
		name := a.createFolderName
		parent := a.createFolderParentID
		a.createFolderOpen = false
		a.createFolderName = ""
		a.createFolderParentID = nil
		a.createFolderNow(name, parent)
	}
}
