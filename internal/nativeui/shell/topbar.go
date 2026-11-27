package shell

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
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
	padLeft := float32(16)
	if prefs.SidebarCollapsed || a.focusMode {
		padLeft = max(bar.Left+12, 84)
	}

	topRow := ui.Row(c).Key("mote-topbar").
		FillWidth().
		Height(barH).
		Padding(0, 14, 0, padLeft).
		Gap(8).
		AlignItems(ui.Center).
		Background(pal.BgPaper)

	topRow.Children(func() {
		if a.focusMode {
			a.renderTopBarFocusMode(c, pal)
			return
		}

		switch target.Kind {
		case state.NavNote, state.NavWhiteboard:
			a.renderDocumentTopBar(c, pal, snap, prefs, target)
		default:
			a.renderBrowseTopBar(c, pal, snap, prefs, target)
		}
	})
}

func (a *App) renderTopBarFocusMode(c *ui.Context, pal theme.Palette) {
	ui.Row(c).Key("top-focus-drag").Grow(1).FillHeight().DragWindow()
	exitBtn := ui.ButtonBase(c.Key("top-exit-focus")).
		Label("退出专注模式").
		Padding(4, 10).
		Radius(theme.RadiusPill).
		Row().
		Gap(6).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Background(pal.BgSubtle).
		Border(theme.BorderHairline, pal.RingHairline)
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
}

func (a *App) renderExpandSidebarButton(c *ui.Context, pal theme.Palette) {
	btn := action.ActionIcon(c.Key("top-expand-sidebar"), lucide.PanelLeftOpen(), action.ActionIconProps{
		Size:      lobetheme.Small,
		GlyphSize: 15,
		BlockSize: 28,
		Title:     "展开侧边栏 (⌘\\)",
	})
	btn.TextColor(pal.TextSecondary)
	if btn.Clicked() {
		a.ToggleSidebar()
	}
}

// renderBrowseTopBar renders the Quiet.md Screenshot 1 single-row borderless topbar for
// Home / Folder / Tag / Templates / Database / Trash:
//   - Left: optional [|] expand sidebar + quiet location label or breadcrumb + drag area
//   - Center: low-contrast rounded search capsule ("搜索文档...   ⌘K")
//   - Right: drag area + ONLY 3 restrained micro-icon buttons ("…", "📥", "+")
func (a *App) renderBrowseTopBar(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	// Left cluster (equal flex weight with right cluster so center search pill stays mathematically centered)
	ui.Row(c).Key("top-home-left").
		Grow(1).
		Shrink(1).
		Basis(0).
		MinWidth(88).
		FillHeight().
		Gap(6).
		AlignItems(ui.Center).
		Children(func() {
			if prefs.SidebarCollapsed {
				a.renderExpandSidebarButton(c, pal)
			}
			a.renderBrowseLocationCrumb(c, pal, snap, target)
			ui.Row(c).Key("top-drag-left").Grow(1).Shrink(1).MinWidth(8).FillHeight().DragWindow()
		})

	// Center Quiet.md rounded search capsule ("🔍 搜索文档...   ⌘K")
	a.renderTopBarSearchPill(c, pal)

	// Right cluster: drag area + view-appropriate restrained actions (strictly 3 micro-icons on Home/Folder/Tag)
	ui.Row(c).Key("top-home-right").
		Grow(1).
		Shrink(1).
		Basis(0).
		MinWidth(96).
		FillHeight().
		Gap(4).
		AlignItems(ui.Center).
		Justify(ui.End).
		Children(func() {
			ui.Row(c).Key("top-drag-right").Grow(1).Shrink(1).MinWidth(8).FillHeight().DragWindow()

			if target.Kind == state.NavDatabase {
				a.renderTopBarDatabaseActions(c, pal, snap)
				return
			}

			// Icon 1: "…" More menu (Templates / Database if enabled / Trash / Export .zip / Shortcuts)
			a.renderBrowseMoreMenu(c, pal, snap)

			// Icon 2: "📥" Quick Import (.md / .zip)
			importBtn := action.ActionIcon(c.Key("top-home-import"), lucide.Import(), action.ActionIconProps{
				Size:      lobetheme.Small,
				GlyphSize: 15,
				BlockSize: 28,
				Title:     "导入文档 (.md / .zip)",
			})
			importBtn.TextColor(pal.TextSecondary)
			if importBtn.Clicked() {
				a.triggerQuickImport()
			}

			// Icon 3: "+" New document / folder / from template menu
			folderID := currentTargetFolderID(target)
			allowFolder := target.Kind == state.NavHome || target.Kind == state.NavFolder || target.Kind == state.NavWhiteboards
			if chosen := overlay.DropdownMenu(c.Key("top-home-new"), &a.topHomeNewOpen, overlay.DropdownMenuProps{
				Items: chromeNewDocMenuItems(allowFolder),
			}, func(t ui.Element) {
				action.StyleActionIcon(c, t, lucide.Plus(), action.ActionIconProps{
					Size:      lobetheme.Small,
					GlyphSize: 16,
					BlockSize: 28,
					Active:    a.topHomeNewOpen,
					Title:     "新建笔记、白板或目录",
				})
				t.TextColor(pal.TextSecondary)
			}); chosen != "" {
				a.handleChromeNewDocChoice(chosen, folderID)
			}
		})
}

func (a *App) renderTopBarSearchPill(c *ui.Context, pal theme.Palette) {
	pill := ui.ButtonBase(c.Key("top-search-pill")).
		Label("搜索文档").
		Width(308).
		MaxWidth(360).
		MinWidth(180).
		Shrink(1).
		Height(30).
		Padding(0, 10, 0, 12).
		Radius(theme.RadiusToast).
		Row().
		Gap(8).
		AlignItems(ui.Center).
		Background(pal.BgSearchPill).
		Cursor(ui.CursorPointer)
	pal.ApplyHairlineRing(pill)
	if pill.Hovered() {
		pill.Border(theme.BorderHairline, pal.BorderStrong)
	}
	pill.Children(func() {
		ui.Icon(c, lucide.Search()).FontSize(13.5).TextColor(pal.TextTertiary)
		ui.Text(c, "搜索文档...").
			FontSize(12.5).
			TextColor(pal.TextTertiary).
			Grow(1).
			Shrink(1).
			SingleLine()
		ui.Text(c, "⌘K").
			FontSize(11).
			FontWeight(500).
			TextColor(pal.TextTertiary).
			Padding(1, 5).
			Radius(4).
			Background(pal.BgHover).
			SingleLine()
	})
	if pill.Clicked() {
		a.OpenCommandSearch()
	}
}

func (a *App) renderBrowseLocationCrumb(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	target state.NavTarget,
) {
	switch target.Kind {
	case state.NavHome, state.NavWhiteboards:
		ui.Text(c, "主页").
			FontSize(13.5).
			FontWeight(500).
			TextColor(pal.TextSecondary).
			SingleLine()
	case state.NavFolder:
		chain := folderBreadcrumbChain(snap.Folders, target.ID)
		ui.Row(c).Key("top-folder-crumb").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			a.renderCrumbLink(c, pal, "top-crumb-home", "主页", func() {
				a.selectedFolderID = ""
				a.NavigateTo(state.NavTarget{Kind: state.NavHome})
			})
			for i, f := range chain {
				ui.Icon(c, lucide.ChevronRight()).FontSize(11.5).TextColor(pal.TextFaint)
				if i == len(chain)-1 {
					ui.Text(c, truncateRunes(f.Name, 22)).
						FontSize(13).
						FontWeight(600).
						TextColor(pal.Text).
						Shrink(1).
						SingleLine()
				} else {
					fid := f.ID
					a.renderCrumbLink(c, pal, "top-crumb-f-"+fid, truncateRunes(f.Name, 16), func() {
						a.selectedFolderID = fid
						a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: fid})
					})
				}
			}
		})
	case state.NavTag:
		ui.Row(c).Key("top-tag-crumb").Gap(2).AlignItems(ui.Center).Children(func() {
			a.renderCrumbLink(c, pal, "top-crumb-home", "主页", func() {
				a.NavigateTo(state.NavTarget{Kind: state.NavHome})
			})
			ui.Icon(c, lucide.ChevronRight()).FontSize(11.5).TextColor(pal.TextFaint)
			ui.Text(c, "#"+truncateRunes(target.ID, 20)).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
		})
	case state.NavTemplates:
		ui.Row(c).Key("top-tpl-crumb").Gap(2).AlignItems(ui.Center).Children(func() {
			a.renderCrumbLink(c, pal, "top-crumb-home", "主页", func() {
				a.NavigateTo(state.NavTarget{Kind: state.NavHome})
			})
			ui.Icon(c, lucide.ChevronRight()).FontSize(11.5).TextColor(pal.TextFaint)
			ui.Text(c, "模板库").FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
		})
	case state.NavDatabase:
		dbTitle := "数据表"
		if snap.Database != nil && strings.TrimSpace(snap.Database.Name) != "" {
			dbTitle = snap.Database.Name
		}
		ui.Row(c).Key("top-db-crumb").Gap(2).AlignItems(ui.Center).Children(func() {
			a.renderCrumbLink(c, pal, "top-crumb-home", "主页", func() {
				a.NavigateTo(state.NavTarget{Kind: state.NavHome})
			})
			ui.Icon(c, lucide.ChevronRight()).FontSize(11.5).TextColor(pal.TextFaint)
			ui.Text(c, truncateRunes(dbTitle, 22)).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
		})
	case state.NavTrash:
		ui.Row(c).Key("top-trash-crumb").Gap(2).AlignItems(ui.Center).Children(func() {
			a.renderCrumbLink(c, pal, "top-crumb-home", "主页", func() {
				a.NavigateTo(state.NavTarget{Kind: state.NavHome})
			})
			ui.Icon(c, lucide.ChevronRight()).FontSize(11.5).TextColor(pal.TextFaint)
			ui.Text(c, "回收站").FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
		})
	}
}

func (a *App) renderBrowseMoreMenu(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	items := []overlay.MenuItem{
		{Key: "templates", Label: "打开模板库", Icon: lucide.LayoutTemplate()},
	}
	if snap.Database != nil {
		dbTitle := strings.TrimSpace(snap.Database.Name)
		if dbTitle == "" {
			dbTitle = "数据表"
		}
		items = append(items, overlay.MenuItem{
			Key:   "database",
			Label: "打开数据表：" + dbTitle,
			Icon:  lucide.Database(),
		})
	}
	trashCount := len(snap.DeletedNotes) + len(snap.DeletedFolders) + len(snap.DeletedWhiteboards)
	trashExtra := ""
	if trashCount > 0 {
		trashExtra = fmt.Sprintf("%d", trashCount)
	}
	items = append(items,
		overlay.MenuItem{Key: "trash", Label: "回收站", Icon: lucide.Trash2(), Extra: trashExtra},
		overlay.MenuItem{Divider: true},
		overlay.MenuItem{Key: "export_zip", Label: "全库备份导出 (.zip)", Icon: lucide.Download()},
		overlay.MenuItem{Key: "shortcuts", Label: "快捷键速查", Icon: lucide.Keyboard(), Hotkey: "mod+/"},
	)

	chosen := overlay.DropdownMenu(c.Key("top-home-more"), &a.topHomeMoreOpen, overlay.DropdownMenuProps{
		Items: items,
	}, func(t ui.Element) {
		action.StyleActionIcon(c, t, lucide.Ellipsis(), action.ActionIconProps{
			Size:      lobetheme.Small,
			GlyphSize: 15,
			BlockSize: 28,
			Active:    a.topHomeMoreOpen,
			Title:     "更多操作",
		})
		t.TextColor(pal.TextSecondary)
	})

	switch chosen {
	case "templates":
		a.NavigateTo(state.NavTarget{Kind: state.NavTemplates})
	case "database":
		a.NavigateTo(state.NavTarget{Kind: state.NavDatabase})
	case "trash":
		a.NavigateTo(state.NavTarget{Kind: state.NavTrash})
	case "export_zip":
		a.exportFullWorkspaceZip()
	case "shortcuts":
		a.OpenShortcuts()
	}
}

// renderDocumentTopBar renders the Quiet.md Screenshot 2 minimal document/whiteboard topbar:
//   - Left: optional [|] expand + 🏠 home icon + hairline | + quiet breadcrumb (muted ancestors, bold current)
//   - Center: draggable spacer
//   - Right: ONLY 3 restrained micro-icons ("…", "🔍", "+") for notes; restrained canvas micro-icons + 3 icons for whiteboards.
func (a *App) renderDocumentTopBar(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	target state.NavTarget,
) {
	// Left cluster: [|] (when collapsed) + 🏠 + | + quiet breadcrumb
	ui.Row(c).Key("top-doc-left").Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if prefs.SidebarCollapsed {
			a.renderExpandSidebarButton(c, pal)
		}

		homeBtn := action.ActionIcon(c.Key("top-doc-home"), lucide.House(), action.ActionIconProps{
			Size:      lobetheme.Small,
			GlyphSize: 15,
			BlockSize: 28,
			Title:     "返回主页",
		})
		homeBtn.TextColor(pal.TextSecondary)
		if homeBtn.Clicked() {
			a.selectedFolderID = ""
			a.NavigateTo(state.NavTarget{Kind: state.NavHome})
		}

		// Right-clicking the Home icon also exposes lightweight Back/Forward history navigation (alongside ⌘[ / ⌘]).
		if chosen := overlay.ContextMenu(c.Key("top-doc-home-ctx"), homeBtn, overlay.DropdownMenuProps{
			Items: []overlay.MenuItem{
				{Key: "back", Label: "后退", Icon: lucide.ChevronLeft(), Hotkey: "mod+[", Disabled: !a.st.History().CanBack()},
				{Key: "forward", Label: "前进", Icon: lucide.ChevronRight(), Hotkey: "mod+]", Disabled: !a.st.History().CanForward()},
			},
		}); chosen == "back" {
			a.NavigateBack()
		} else if chosen == "forward" {
			a.NavigateForward()
		}

		// Hairline vertical divider "|"
		ui.Box(c).Key("top-doc-divider").
			Size(1, 14).
			Margin(0, 4).
			Background(pal.DividerHairline).
			Shrink(0)

		if target.Kind == state.NavWhiteboard {
			a.renderTopBarWhiteboardBreadcrumb(c, pal, snap, target.ID)
		} else {
			a.renderQuietNoteBreadcrumb(c, pal, snap, target.ID)
		}
	})

	// Draggable empty spacer band so user can grab titlebar to move the frameless window.
	ui.Row(c).Key("top-drag-spacer").Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	// Right cluster
	if target.Kind == state.NavWhiteboard {
		a.renderTopBarWhiteboardActions(c, pal, target.ID)
	} else {
		a.renderTopBarNoteActions(c, pal, prefs, target.ID)
	}
}

func (a *App) renderCrumbLink(c *ui.Context, pal theme.Palette, key, label string, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Padding(2, 6).
		Radius(5).
		Cursor(ui.CursorPointer)
	hovered := btn.Hovered()
	if hovered {
		btn.Background(pal.BgHover)
	}
	btn.Children(func() {
		col := pal.TextTertiary
		if hovered {
			col = pal.Text
		}
		ui.Text(c, label).FontSize(12.5).FontWeight(400).TextColor(col).SingleLine()
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func (a *App) renderQuietNoteBreadcrumb(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot, noteID string) {
	_, activeNote := a.currentActiveNote()

	ui.Row(c).Key("top-note-crumb").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if activeNote != nil && activeNote.DatabaseID != nil {
			dbTitle := "数据表"
			if snap.Database != nil && strings.TrimSpace(snap.Database.Name) != "" {
				dbTitle = snap.Database.Name
			}
			a.renderCrumbLink(c, pal, "top-note-db", dbTitle, func() {
				a.NavigateTo(state.NavTarget{Kind: state.NavDatabase})
			})
		} else {
			a.renderCrumbLink(c, pal, "top-note-root", "我的文档", func() {
				a.selectedFolderID = ""
				a.NavigateTo(state.NavTarget{Kind: state.NavHome})
			})
			var fid string
			if activeNote != nil && activeNote.FolderID != nil {
				fid = *activeNote.FolderID
			} else if sum, ok := a.st.FindNote(noteID); ok && sum.FolderID != nil {
				fid = *sum.FolderID
			}
			if fid != "" {
				for _, f := range folderBreadcrumbChain(snap.Folders, fid) {
					id := f.ID
					name := f.Name
					ui.Icon(c, lucide.ChevronRight()).FontSize(11.5).TextColor(pal.TextFaint)
					a.renderCrumbLink(c, pal, "top-note-folder-"+id, truncateRunes(name, 18), func() {
						a.selectedFolderID = id
						a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: id})
					})
				}
			}
		}

		ui.Icon(c, lucide.ChevronRight()).FontSize(11.5).TextColor(pal.TextFaint)
		title := noteDisplayTitle(a.noteTitle, "")
		if activeNote != nil {
			title = noteDisplayTitle(a.noteTitle, activeNote.Excerpt)
		}
		ui.Text(c, truncateRunes(title, 36)).
			FontSize(13).
			FontWeight(600).
			TextColor(pal.Text).
			Shrink(1).
			SingleLine()
	})
}

func (a *App) renderTopBarWhiteboardBreadcrumb(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot, wbID string) {
	ui.Row(c).Key("top-wb-crumb").Gap(2).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderCrumbLink(c, pal, "top-wb-home-link", "我的文档", func() {
			a.selectedFolderID = ""
			a.NavigateTo(state.NavTarget{Kind: state.NavHome})
		})

		// Render ancestor folder breadcrumbs if this whiteboard lives inside a folder.
		var folderID string
		if sum, ok := a.st.FindWhiteboard(wbID); ok && sum.FolderID != nil {
			folderID = *sum.FolderID
		}
		if folderID != "" {
			for _, f := range folderBreadcrumbChain(snap.Folders, folderID) {
				fid := f.ID
				fname := f.Name
				ui.Icon(c, lucide.ChevronRight()).FontSize(11.5).TextColor(pal.TextFaint)
				a.renderCrumbLink(c, pal, "top-wb-folder-"+fid, truncateRunes(fname, 18), func() {
					a.selectedFolderID = fid
					a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: fid})
				})
			}
		}

		ui.Icon(c, lucide.ChevronRight()).FontSize(11.5).TextColor(pal.TextFaint)
		ui.Icon(c, lucide.PenTool()).FontSize(12.5).TextColor(pal.TextTertiary).Margin(0, 2, 0, 2)

		prevTitle := a.wbTitle
		inp := ui.TextInputBase(c.Key("top-wb-title-"+wbID), &a.wbTitle).
			Width(200).
			Padding(3, 6).
			Radius(6).
			FontSize(13).
			FontWeight(600).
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
	pinned := false
	if _, activeNote := a.currentActiveNote(); activeNote != nil && activeNote.ID == noteID {
		pinned = activeNote.Pinned
	} else if sum, ok := a.st.FindNote(noteID); ok {
		pinned = sum.Pinned
	}

	pinLabel := "收藏 / 置顶"
	if pinned {
		pinLabel = "取消收藏"
	}
	widthLabel := "切换宽幅纸张 (1120px)"
	if prefs.PaperWidth >= theme.WidthWide {
		widthLabel = "切换标准纸张 (820px)"
	}
	typoLabel := "切换排版：Craft 风格"
	if prefs.Typography == theme.TypographyCraft {
		typoLabel = "切换排版：飞书风格"
	}

	// Strictly 3 restrained micro-icon buttons on Note pages: "…", "🔍", "+".
	ui.Row(c).Key("top-note-actions").Gap(4).AlignItems(ui.Center).Children(func() {
		// 1. "…" Document menu
		chosen := overlay.DropdownMenu(c.Key("top-note-more"), &a.topMenuOpen, overlay.DropdownMenuProps{
			Items: []overlay.MenuItem{
				{Key: "pin", Label: pinLabel, Icon: lucide.Star()},
				{Key: "move_folder", Label: "目录归属 / 移动…", Icon: lucide.FolderInput()},
				{Key: "manage_tags", Label: "标签管理…", Icon: lucide.Tag()},
				{Divider: true},
				{Key: "revisions", Label: "版本历史", Icon: lucide.History()},
				{Key: "save_tpl", Label: "存为模板", Icon: lucide.LayoutTemplate()},
				{Key: "export_md", Label: "导出 Markdown", Icon: lucide.FileDown()},
				{Divider: true},
				{Key: "toggle_width", Label: widthLabel, Icon: lucide.SlidersHorizontal()},
				{Key: "toggle_typo", Label: typoLabel, Icon: lucide.BookOpen()},
				{Key: "focus_mode", Label: "专注模式", Icon: lucide.Maximize2(), Hotkey: "mod+."},
				{Divider: true},
				{Key: "trash", Label: "移入回收站", Icon: lucide.Trash2(), Danger: true},
			},
		}, func(t ui.Element) {
			action.StyleActionIcon(c, t, lucide.Ellipsis(), action.ActionIconProps{
				Size:      lobetheme.Small,
				GlyphSize: 15,
				BlockSize: 28,
				Active:    a.topMenuOpen,
				Title:     "更多操作",
			})
			t.TextColor(pal.TextSecondary)
		})

		switch chosen {
		case "pin":
			a.toggleNotePin(noteID, pinned)
		case "move_folder":
			a.openMoveDocModal(state.DocKindNote, noteID)
		case "manage_tags":
			a.openManageTagsModal(noteID)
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
		case "focus_mode":
			a.ToggleFocusMode()
		case "trash":
			a.deleteNoteToTrash(noteID)
		}

		// 2. "🔍" In-page Find (⌘F)
		findBtn := action.ActionIcon(c.Key("top-note-search"), lucide.Search(), action.ActionIconProps{
			Size:      lobetheme.Small,
			GlyphSize: 15,
			BlockSize: 28,
			Title:     "页内查找 (⌘F)",
		})
		findBtn.TextColor(pal.TextSecondary)
		if findBtn.Clicked() && a.noteEditor != nil {
			a.noteEditor.OpenFindReplace(false)
		}

		// 3. "+" Quick create note / whiteboard / from template
		a.renderDocQuickNewMenu(c, pal)
	})
}

func (a *App) renderTopBarWhiteboardActions(c *ui.Context, pal theme.Palette, wbID string) {
	canUndo := a.wbHandle != nil && a.wbHandle.CanUndo()
	canRedo := a.wbHandle != nil && a.wbHandle.CanRedo()

	pinLabel := "收藏 / 置顶"
	if a.wbPinned {
		pinLabel = "取消收藏"
	}

	ui.Row(c).Key("top-wb-actions").Gap(4).AlignItems(ui.Center).Children(func() {
		// Restrained canvas micro-icons: Undo / Redo / Attach Note
		undoBtn := action.ActionIcon(c.Key("top-wb-undo"), lucide.Undo2(), action.ActionIconProps{
			Size:      lobetheme.Small,
			GlyphSize: 14.5,
			BlockSize: 26,
			Title:     "撤销 (⌘Z)",
		})
		undoBtn.TextColor(pal.TextSecondary)
		if !canUndo {
			undoBtn.Disabled(true).Opacity(0.35)
		} else if undoBtn.Clicked() {
			a.wbHandle.Undo()
		}

		redoBtn := action.ActionIcon(c.Key("top-wb-redo"), lucide.Redo2(), action.ActionIconProps{
			Size:      lobetheme.Small,
			GlyphSize: 14.5,
			BlockSize: 26,
			Title:     "重做 (⌘⇧Z)",
		})
		redoBtn.TextColor(pal.TextSecondary)
		if !canRedo {
			redoBtn.Disabled(true).Opacity(0.35)
		} else if redoBtn.Clicked() {
			a.wbHandle.Redo()
		}

		attachBtn := action.ActionIcon(c.Key("top-wb-attach"), lucide.FilePlus(), action.ActionIconProps{
			Size:      lobetheme.Small,
			GlyphSize: 14.5,
			BlockSize: 26,
			Title:     "附加笔记",
		})
		attachBtn.TextColor(pal.TextSecondary)
		if attachBtn.Clicked() && a.wbHandle != nil {
			a.wbHandle.OpenNotePicker()
		}

		ui.Box(c).Size(1, 14).Margin(0, 3).Background(pal.DividerHairline).Shrink(0)

		// Standard Quiet.md 3 icons: "…", "🔍", "+"
		chosen := overlay.DropdownMenu(c.Key("top-wb-more"), &a.topWbMoreOpen, overlay.DropdownMenuProps{
			Items: []overlay.MenuItem{
				{Key: "attach", Label: "附加笔记", Icon: lucide.FilePlus()},
				{Key: "undo", Label: "撤销", Icon: lucide.Undo2(), Hotkey: "mod+z", Disabled: !canUndo},
				{Key: "redo", Label: "重做", Icon: lucide.Redo2(), Hotkey: "mod+shift+z", Disabled: !canRedo},
				{Divider: true},
				{Key: "export_svg", Label: "导出 SVG 矢量图", Icon: lucide.Download()},
				{Key: "export_png", Label: "导出 PNG 高清图", Icon: lucide.FileDown()},
				{Divider: true},
				{Key: "pin", Label: pinLabel, Icon: lucide.Star()},
				{Key: "move_folder", Label: "移动到目录…", Icon: lucide.FolderInput()},
				{Key: "focus_mode", Label: "专注模式", Icon: lucide.Maximize2(), Hotkey: "mod+."},
				{Divider: true},
				{Key: "trash", Label: "移入回收站", Icon: lucide.Trash2(), Danger: true},
			},
		}, func(t ui.Element) {
			action.StyleActionIcon(c, t, lucide.Ellipsis(), action.ActionIconProps{
				Size:      lobetheme.Small,
				GlyphSize: 15,
				BlockSize: 28,
				Active:    a.topWbMoreOpen,
				Title:     "白板操作",
			})
			t.TextColor(pal.TextSecondary)
		})

		switch chosen {
		case "attach":
			if a.wbHandle != nil {
				a.wbHandle.OpenNotePicker()
			}
		case "undo":
			if canUndo {
				a.wbHandle.Undo()
			}
		case "redo":
			if canRedo {
				a.wbHandle.Redo()
			}
		case "export_svg":
			a.exportWhiteboardSVG(a.wbHandle, a.wbTitle)
		case "export_png":
			a.exportWhiteboardPNG(a.wbHandle, a.wbTitle)
		case "pin":
			a.toggleWhiteboardPin(wbID, a.wbPinned)
		case "move_folder":
			a.openMoveDocModal(state.DocKindWhiteboard, wbID)
		case "focus_mode":
			a.ToggleFocusMode()
		case "trash":
			a.deleteWhiteboardToTrash(wbID)
		}

		searchBtn := action.ActionIcon(c.Key("top-wb-search"), lucide.Search(), action.ActionIconProps{
			Size:      lobetheme.Small,
			GlyphSize: 15,
			BlockSize: 28,
			Title:     "搜索文档 (⌘K)",
		})
		searchBtn.TextColor(pal.TextSecondary)
		if searchBtn.Clicked() {
			a.OpenCommandSearch()
		}

		a.renderDocQuickNewMenu(c, pal)
	})
}

func (a *App) renderDocQuickNewMenu(c *ui.Context, pal theme.Palette) {
	if chosen := overlay.DropdownMenu(c.Key("top-doc-new"), &a.topDocNewOpen, overlay.DropdownMenuProps{
		Items: chromeNewDocMenuItems(false),
	}, func(t ui.Element) {
		action.StyleActionIcon(c, t, lucide.Plus(), action.ActionIconProps{
			Size:      lobetheme.Small,
			GlyphSize: 16,
			BlockSize: 28,
			Active:    a.topDocNewOpen,
			Title:     "快速新建文档",
		})
		t.TextColor(pal.TextSecondary)
	}); chosen != "" {
		a.handleChromeNewDocChoice(chosen, nil)
	}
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

func (a *App) triggerQuickImport() {
	a.mu.Lock()
	custom := a.openImportFilesFn
	a.mu.Unlock()
	if custom != nil {
		files, err := custom()
		if err != nil {
			a.pushToast(feedback.ToastProps{Title: "选择导入文件失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		if len(files) > 0 {
			a.importUploadedFiles(files)
		}
		return
	}

	go func() {
		var (
			paths []string
			err   error
			panicHit bool
		)
		func() {
			defer func() {
				if recover() != nil {
					panicHit = true
				}
			}()
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:    "导入 Markdown 或 Zip 归档",
				Multiple: true,
				Filters: []mygo.FileFilter{
					{Name: "Markdown / Zip", Extensions: []string{"md", "markdown", "zip"}},
				},
			})
		}()

		if panicHit || err != nil {
			// Fall back to Settings modal's built-in file uploader when native dialog runtime is unavailable.
			a.OpenSettings()
			return
		}
		if len(paths) == 0 {
			return // user cancelled
		}

		files := make([]field.File, 0, len(paths))
		for _, p := range paths {
			data, readErr := os.ReadFile(p)
			if readErr != nil {
				a.pushToast(feedback.ToastProps{Title: "读取文件失败", Description: filepath.Base(p) + ": " + readErr.Error(), Type: feedback.ToastError})
				continue
			}
			files = append(files, field.File{
				Name: filepath.Base(p),
				Path: p,
				Data: data,
			})
		}
		if len(files) > 0 {
			a.importUploadedFiles(files)
		}
	}()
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

func (a *App) openMoveDocModal(kind state.DocKind, docID string) {
	if strings.TrimSpace(docID) == "" {
		return
	}
	a.moveDocKind = kind
	a.moveDocID = docID
	a.moveDocModalOpen = true
	a.st.Invalidate()
}

func (a *App) renderMoveDocModal(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	if !a.moveDocModalOpen || a.moveDocID == "" {
		return
	}
	var currentFolderID string
	inDatabase := false
	if a.moveDocKind == state.DocKindWhiteboard {
		if sum, ok := a.st.FindWhiteboard(a.moveDocID); ok && sum.FolderID != nil {
			currentFolderID = *sum.FolderID
		}
	} else {
		if _, active := a.currentActiveNote(); active != nil && active.ID == a.moveDocID {
			if active.DatabaseID != nil {
				inDatabase = true
			} else if active.FolderID != nil {
				currentFolderID = *active.FolderID
			}
		} else if sum, ok := a.st.FindNote(a.moveDocID); ok {
			if sum.DatabaseID != nil {
				inDatabase = true
			} else if sum.FolderID != nil {
				currentFolderID = *sum.FolderID
			}
		}
	}

	feedback.Modal(c.Key("move-doc-modal"), &a.moveDocModalOpen, feedback.ModalProps{
		Title:    "移动到目录",
		Width:    400,
		NoFooter: true,
	}, func() {
		ui.Scroll(c).FillWidth().MaxHeight(340).Children(func() {
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				renderOption := func(key string, icon *ui.SVG, label string, active bool, onClick func()) {
					row := ui.ButtonBase(c.Key(key)).
						Label(label).
						FillWidth().
						Height(32).
						PaddingX(10).
						Radius(theme.RadiusPill).
						Row().
						Gap(8).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer)
					if active {
						row.Background(pal.BgPillActive)
					} else if row.Hovered() {
						row.Background(pal.BgHover)
					}
					row.Children(func() {
						ui.Icon(c, icon).FontSize(14).TextColor(pal.TextSecondary)
						ui.Text(c, label).FontSize(13).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()
						if active {
							ui.Icon(c, lucide.Check()).FontSize(13).TextColor(pal.Primary)
						}
					})
					if row.Clicked() {
						a.moveDocModalOpen = false
						if onClick != nil {
							onClick()
						}
					}
				}

				renderOption("move-opt-root", lucide.House(), "我的文档（根目录）", !inDatabase && currentFolderID == "", func() {
					if a.moveDocKind == state.DocKindWhiteboard {
						a.moveWhiteboardToFolder(a.moveDocID, nil)
					} else {
						a.moveNoteToFolder(a.moveDocID, nil)
					}
				})

				for _, f := range snap.Folders {
					if f.DeletedAt != nil {
						continue
					}
					fid := f.ID
					label := f.Path
					if strings.TrimSpace(label) == "" {
						label = f.Name
					}
					renderOption("move-opt-f-"+fid, lucide.Folder(), label, !inDatabase && currentFolderID == fid, func() {
						id := fid
						if a.moveDocKind == state.DocKindWhiteboard {
							a.moveWhiteboardToFolder(a.moveDocID, &id)
						} else {
							a.moveNoteToFolder(a.moveDocID, &id)
						}
					})
				}

				if a.moveDocKind == state.DocKindNote && snap.Database != nil {
					ui.Box(c).FillWidth().Height(theme.BorderHairline).MarginY(4).Background(pal.DividerHairline)
					dbTitle := strings.TrimSpace(snap.Database.Name)
					if dbTitle == "" {
						dbTitle = "数据表"
					}
					renderOption("move-opt-db", lucide.Database(), "数据表："+dbTitle, inDatabase, func() {
						a.moveNoteToDatabase(a.moveDocID)
					})
				}
			})
		})
	})
}

func (a *App) openManageTagsModal(noteID string) {
	if strings.TrimSpace(noteID) == "" {
		return
	}
	a.manageTagsNoteID = noteID
	a.manageTagsInput = ""
	a.manageTagsModalOpen = true
	a.st.Invalidate()
}

func (a *App) renderManageTagsModal(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	if !a.manageTagsModalOpen || a.manageTagsNoteID == "" {
		return
	}
	noteID := a.manageTagsNoteID
	var curTags []string
	if _, active := a.currentActiveNote(); active != nil && active.ID == noteID {
		curTags = active.Tags
	} else if sum, ok := a.st.FindNote(noteID); ok {
		curTags = sum.Tags
	}

	feedback.Modal(c.Key("manage-tags-modal"), &a.manageTagsModalOpen, feedback.ModalProps{
		Title:    "标签管理",
		Width:    420,
		NoFooter: true,
	}, func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			// Add tag input row
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				inp := ui.TextInputBase(c.Key("manage-tags-input"), &a.manageTagsInput).
					Grow(1).
					Height(32).
					PaddingX(10).
					Radius(theme.RadiusPill).
					Background(pal.BgSubtle).
					Border(theme.BorderHairline, pal.BorderStrong).
					FontSize(13).
					TextColor(pal.Text).
					Placeholder("输入新标签后按回车…").
					PlaceholderColor(pal.TextTertiary).
					FocusRing(false)
				submitTag := func() {
					val := strings.TrimSpace(strings.TrimPrefix(a.manageTagsInput, "#"))
					a.manageTagsInput = ""
					if val != "" {
						a.addNoteTag(noteID, val)
					}
				}
				if inp.Submitted() {
					submitTag()
				}
				if action.Button(c.Key("manage-tags-add"), "添加", action.ButtonProps{
					Variant: action.Filled,
					Size:    lobetheme.Small,
				}).Clicked() {
					submitTag()
				}
			})

			// Current tags on this note
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, "当前标签").FontSize(11.5).FontWeight(500).TextColor(pal.TextTertiary)
				if len(curTags) == 0 {
					ui.Text(c, "暂无标签").FontSize(12).TextColor(pal.TextTertiary)
				} else {
					ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
						for idx, tg := range curTags {
							tagVal := tg
							display.Tag(c.Key(fmt.Sprintf("mtag-cur-%d-%s", idx, tagVal)), "#"+tagVal, display.TagProps{
								Variant:  display.TagFilled,
								Size:     lobetheme.Small,
								Closable: true,
								OnClose: func() {
									a.removeNoteTag(noteID, tagVal)
								},
							})
						}
					})
				}
			})

			// Quick-pick existing workspace tags
			var suggestions []string
			for _, t := range snap.Tags {
				if !slices.Contains(curTags, t.Label) {
					suggestions = append(suggestions, t.Label)
				}
			}
			if len(suggestions) > 0 {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "常用标签").FontSize(11.5).FontWeight(500).TextColor(pal.TextTertiary)
					ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
						limit := min(len(suggestions), 12)
						for i := 0; i < limit; i++ {
							lbl := suggestions[i]
							chip := ui.ButtonBase(c.Key("mtag-sug-"+lbl)).
								Label("#"+lbl).
								Height(24).
								PaddingX(8).
								Radius(6).
								Background(pal.BgSubtle).
								Border(theme.BorderHairline, pal.RingHairline).
								Cursor(ui.CursorPointer)
							if chip.Hovered() {
								chip.Background(pal.BgHover)
							}
							chip.Children(func() {
								ui.Text(c, "+"+" "+lbl).FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
							})
							if chip.Clicked() {
								a.addNoteTag(noteID, lbl)
							}
						}
					})
				})
			}
		})
	})
}
