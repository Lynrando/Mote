package shell

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// --- 1. Command & Search Modal (⌘K) ---

type cmdPaletteEntry struct {
	key      string
	section  string
	title    string
	subtitle string
	hotkey   string
	icon     *ui.SVG
	run      func()
}

func (a *App) buildCommandPaletteItems(snap state.WorkspaceSnapshot, prefs state.UIPrefs) []cmdPaletteEntry {
	q := strings.ToLower(strings.TrimSpace(a.cmdQuery))
	var items []cmdPaletteEntry
	curFolder := currentTargetFolderID(a.CurrentTarget())

	quickCommands := []cmdPaletteEntry{
		{
			key: "cmd-new-note", section: "快捷操作", title: "新建空白笔记", subtitle: "立刻进入专注纸张",
			hotkey: "mod+n", icon: lucide.FilePlus(),
			run: func() { a.createNoteInFolderAndOpen(curFolder) },
		},
		{
			key: "cmd-new-wb", section: "快捷操作", title: "新建白板", subtitle: "Mote Canvas 原生无限画布",
			icon: lucide.PenTool(),
			run:  func() { a.createWhiteboardInFolderAndOpen(curFolder) },
		},
		{
			key: "cmd-new-folder", section: "快捷操作", title: "新建目录", subtitle: "整理笔记与白板",
			icon: lucide.FolderPlus(),
			run:  func() { a.openCreateFolderModal(curFolder) },
		},
		{
			key: "cmd-focus", section: "快捷操作", title: "切换专注模式", subtitle: "隐藏侧栏与多余界面元素",
			hotkey: "mod+.", icon: lucide.Maximize2(),
			run: func() { a.ToggleFocusMode() },
		},
		{
			key: "cmd-sidebar", section: "快捷操作", title: "折叠 / 展开侧边栏",
			hotkey: "mod+\\", icon: lucide.PanelLeftClose(),
			run: func() { a.ToggleSidebar() },
		},
		{
			key: "cmd-theme-toggle", section: "快捷操作", title: "切换深色 / 浅色外观",
			icon: lucide.Moon(),
			run: func() {
				next := theme.ThemeDark
				if prefs.ThemeMode == theme.ThemeDark {
					next = theme.ThemeLight
				}
				a.SetThemeMode(next)
			},
		},
		{
			key: "cmd-home", section: "快捷操作", title: "前往「我的文档」主页",
			icon: lucide.FileText(),
			run:  func() { a.NavigateTo(state.NavTarget{Kind: state.NavHome}) },
		},
		{
			key: "cmd-templates", section: "快捷操作", title: "打开模板库",
			icon: lucide.LayoutTemplate(),
			run:  func() { a.NavigateTo(state.NavTarget{Kind: state.NavTemplates}) },
		},
		{
			key: "cmd-settings", section: "快捷操作", title: "打开设置", subtitle: "外观、排版、全局热键、导入与导出",
			icon: lucide.Settings(),
			run:  func() { a.OpenSettings() },
		},
		{
			key: "cmd-shortcuts", section: "快捷操作", title: "查看快捷键速查表",
			hotkey: "mod+/", icon: lucide.Keyboard(),
			run: func() { a.OpenShortcuts() },
		},
		{
			key: "cmd-trash", section: "快捷操作", title: "打开回收站",
			icon: lucide.Trash2(),
			run:  func() { a.NavigateTo(state.NavTarget{Kind: state.NavTrash}) },
		},
	}

	if q == "" {
		// Empty state: prioritize "最近打开" (both notes & standalone whiteboards) + common quick commands.
		for _, doc := range state.ResolveRecentDocs(snap, prefs.RecentNoteIDs) {
			d := doc
			sub := d.FolderPath
			if d.Kind == state.DocKindWhiteboard {
				meta := fmt.Sprintf("%d 元素", d.ElementCount)
				if sub != "" {
					sub += " · " + meta
				} else {
					sub = meta
				}
			} else if sub == "" {
				sub = formatRelativeTime(d.UpdatedAt)
			}
			items = append(items, cmdPaletteEntry{
				key:      "recent-" + string(d.Kind) + "-" + d.ID,
				section:  "最近打开",
				title:    d.DisplayTitle(),
				subtitle: sub,
				icon:     docKindIcon(d.Kind),
				run: func() {
					if d.Kind == state.DocKindWhiteboard {
						a.syncWhiteboardHeader(d.ID)
					}
					a.NavigateTo(d.NavTarget())
				},
			})
		}
		items = append(items, quickCommands...)
		return items
	}

	// Non-empty query: search notes (FTS via noteops.SearchDetailed + local summary fallback)
	// and standalone whiteboards unified inside the single "文档" section, plus templates and commands.
	seenNote := make(map[string]bool)
	if ops := a.st.NoteOps(); ops != nil {
		if res, err := ops.SearchDetailed(context.Background(), a.cmdQuery, 12); err == nil && res != nil {
			for _, hit := range res.Results {
				seenNote[hit.ID] = true
				nid := hit.ID
				sub := hit.FolderPath
				if strings.TrimSpace(hit.Snippet) != "" {
					if sub != "" {
						sub += " · " + truncateRunes(hit.Snippet, 44)
					} else {
						sub = truncateRunes(hit.Snippet, 52)
					}
				}
				items = append(items, cmdPaletteEntry{
					key:      "search-note-" + nid,
					section:  "文档",
					title:    noteDisplayTitle(hit.Title, hit.Excerpt),
					subtitle: sub,
					icon:     lucide.FileText(),
					run:      func() { a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: nid}) },
				})
			}
		}
	}

	allDocs := state.BuildUnifiedDocs(snap)
	matchedDocs := state.FilterUnifiedDocs(allDocs, state.DocFilterOptions{Query: a.cmdQuery})
	state.SortUnifiedDocs(matchedDocs, state.SortModeUpdated, nil)
	for _, doc := range matchedDocs {
		d := doc
		if d.Kind == state.DocKindNote {
			if seenNote[d.ID] {
				continue
			}
			seenNote[d.ID] = true
			items = append(items, cmdPaletteEntry{
				key:      "match-note-" + d.ID,
				section:  "文档",
				title:    d.DisplayTitle(),
				subtitle: d.FolderPath,
				icon:     lucide.FileText(),
				run:      func() { a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: d.ID}) },
			})
			continue
		}
		sub := fmt.Sprintf("%d 元素", d.ElementCount)
		if d.FolderPath != "" {
			sub = d.FolderPath + " · " + sub
		}
		items = append(items, cmdPaletteEntry{
			key:      "match-wb-" + d.ID,
			section:  "文档",
			title:    d.DisplayTitle(),
			subtitle: sub,
			icon:     lucide.PenTool(),
			run: func() {
				a.syncWhiteboardHeader(d.ID)
				a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: d.ID})
			},
		})
	}
	// Also include matching database notes not covered by FTS/BuildUnifiedDocs.
	for _, n := range snap.Notes {
		if n.DeletedAt != nil || n.DatabaseID == nil || seenNote[n.ID] {
			continue
		}
		hay := strings.ToLower(n.Title + " " + n.Excerpt + " " + n.DatabaseName + " " + strings.Join(n.Tags, " "))
		if strings.Contains(hay, q) {
			nid := n.ID
			items = append(items, cmdPaletteEntry{
				key:      "match-dbnote-" + nid,
				section:  "文档",
				title:    noteDisplayTitle(n.Title, n.Excerpt),
				subtitle: n.DatabaseName,
				icon:     lucide.FileText(),
				run:      func() { a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: nid}) },
			})
		}
	}

	for _, tpl := range snap.Templates {
		if tpl.DeletedAt != nil {
			continue
		}
		hay := strings.ToLower(tpl.Name + " " + tpl.Description)
		if strings.Contains(hay, q) {
			tplID := tpl.ID
			items = append(items, cmdPaletteEntry{
				key:      "match-tpl-" + tplID,
				section:  "模板",
				title:    "使用模板：" + tpl.Name,
				subtitle: tpl.Description,
				icon:     lucide.LayoutTemplate(),
				run:      func() { a.instantiateTemplateAndOpen(tplID, "note") },
			})
		}
	}

	for _, cmd := range quickCommands {
		hay := strings.ToLower(cmd.title + " " + cmd.subtitle)
		if strings.Contains(hay, q) {
			items = append(items, cmd)
		}
	}

	return items
}

func (a *App) renderCommandSearchModal(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	if !a.cmdOpen {
		return
	}
	items := a.buildCommandPaletteItems(snap, prefs)
	if a.cmdIndex >= len(items) {
		a.cmdIndex = max(0, len(items)-1)
	}
	if a.cmdIndex < 0 {
		a.cmdIndex = 0
	}

	// Handle Up / Down / Enter navigation while command palette is open.
	if c.Shortcut(0, ui.KeyDown) && len(items) > 0 {
		a.cmdIndex = (a.cmdIndex + 1) % len(items)
	}
	if c.Shortcut(0, ui.KeyUp) && len(items) > 0 {
		a.cmdIndex = (a.cmdIndex - 1 + len(items)) % len(items)
	}

	feedback.Modal(c.Key("cmd-palette-modal"), &a.cmdOpen, feedback.ModalProps{
		Title:    "搜索与命令",
		Width:    600,
		NoFooter: true,
	}, func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			prevQuery := a.cmdQuery
			sb := field.SearchBar(c.Key("cmd-search-input"), &a.cmdQuery, field.SearchBarProps{
				Placeholder: "搜索笔记、白板、模板或输入命令…",
				Size:        lobetheme.Large,
			}).FillWidth()
			if a.cmdFocus {
				sb.Focus()
				a.cmdFocus = false
			}
			if a.cmdQuery != prevQuery {
				a.cmdIndex = 0
			}
			if sb.Submitted() && len(items) > 0 && a.cmdIndex >= 0 && a.cmdIndex < len(items) {
				chosen := items[a.cmdIndex]
				a.cmdOpen = false
				if chosen.run != nil {
					chosen.run()
				}
				return
			}

			ui.Scroll(c).FillWidth().MaxHeight(380).Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					if len(items) == 0 {
						ui.Column(c).FillWidth().Padding(28, 12).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, "没有匹配结果").FontSize(13.5).TextColor(pal.TextSecondary)
							if strings.TrimSpace(a.cmdQuery) != "" {
								curFolder := currentTargetFolderID(a.CurrentTarget())
								ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
									if action.Button(c.Key("cmd-create-query"), fmt.Sprintf("+ 新建笔记「%s」", truncateRunes(a.cmdQuery, 18)), action.ButtonProps{
										Variant: action.Primary,
										Size:    lobetheme.Small,
									}).Clicked() {
										title := strings.TrimSpace(a.cmdQuery)
										a.cmdOpen = false
										if ops := a.st.NoteOps(); ops != nil {
											if created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
												Title:    title,
												FolderID: curFolder,
											}); err == nil {
												_ = a.st.Refresh(context.Background())
												a.loadNoteDetailIntoEditor(created)
												a.recordLastCreatedKind(state.DocKindNote)
												a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: created.ID})
											}
										}
									}
									if action.Button(c.Key("cmd-create-wb-query"), fmt.Sprintf("+ 新建白板「%s」", truncateRunes(a.cmdQuery, 18)), action.ButtonProps{
										Variant: action.Default,
										Size:    lobetheme.Small,
									}).Clicked() {
										title := strings.TrimSpace(a.cmdQuery)
										a.cmdOpen = false
										if ops := a.st.NoteOps(); ops != nil {
											if created, err := ops.CreateWhiteboard(context.Background(), noteops.CreateWhiteboardInput{
												Title:    title,
												FolderID: curFolder,
											}); err == nil {
												_ = a.st.Refresh(context.Background())
												a.syncWhiteboardHeader(created.ID)
												a.recordLastCreatedKind(state.DocKindWhiteboard)
												a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: created.ID})
											}
										}
									}
								})
							}
						})
						return
					}

					lastSec := ""
					for idx, it := range items {
						item := it
						if item.section != lastSec {
							lastSec = item.section
							ui.Text(c, item.section).Key("cmd-sec-"+lastSec).
								FontSize(11).FontWeight(600).TextColor(pal.TextTertiary).Padding(8, 8, 3, 8)
						}
						selected := idx == a.cmdIndex
						row := ui.ButtonBase(c.Key("cmd-row-"+item.key)).
							Label(item.title).
							FillWidth().
							Padding(8, 10).
							Radius(8).
							Row().
							Gap(10).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer)
						if selected {
							row.Background(pal.PrimarySoft)
						} else if row.Hovered() {
							row.Background(pal.BgHover)
						}
						row.Children(func() {
							icCol := pal.TextSecondary
							if selected {
								icCol = pal.Primary
							}
							if item.icon != nil {
								display.Icon(c, item.icon, display.IconProps{Size: display.IconSmall}).TextColor(icCol)
							}
							ui.Column(c).Grow(1).Shrink(1).Gap(1).Children(func() {
								ui.Text(c, item.title).FontSize(13.5).FontWeight(500).TextColor(pal.Text).SingleLine()
								if strings.TrimSpace(item.subtitle) != "" {
									ui.Text(c, item.subtitle).FontSize(11.5).TextColor(pal.TextTertiary).SingleLine()
								}
							})
							if item.hotkey != "" {
								display.Hotkey(c, item.hotkey, display.HotkeyProps{Size: lobetheme.Small, Compact: true})
							}
						})
						if row.Clicked() {
							a.cmdOpen = false
							if item.run != nil {
								item.run()
							}
						}
					}
				})
			})

			// Footer keyboard navigation hint
			ui.Row(c).FillWidth().Padding(6, 0, 0, 0).BorderWidth(0.5, 0, 0, 0).BorderColor(pal.BorderSubtle).
				Gap(14).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					display.Hotkey(c, "up", display.HotkeyProps{Size: lobetheme.Small, Compact: true})
					display.Hotkey(c, "down", display.HotkeyProps{Size: lobetheme.Small, Compact: true})
					ui.Text(c, "选择").FontSize(11).TextColor(pal.TextTertiary)
				})
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					display.Hotkey(c, "enter", display.HotkeyProps{Size: lobetheme.Small, Compact: true})
					ui.Text(c, "打开").FontSize(11).TextColor(pal.TextTertiary)
				})
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					display.Hotkey(c, "esc", display.HotkeyProps{Size: lobetheme.Small, Compact: true})
					ui.Text(c, "关闭").FontSize(11).TextColor(pal.TextTertiary)
				})
			})
		})
	})
}

// --- 2. Keyboard Shortcuts Cheatsheet Modal (⌘/) ---

type shortcutRow struct {
	label string
	keys  string
}

func (a *App) renderShortcutsModal(c *ui.Context, pal theme.Palette) {
	if !a.shortcutsOpen {
		return
	}

	leftGroups := []struct {
		title string
		rows  []shortcutRow
	}{
		{
			title: "全局与导航",
			rows: []shortcutRow{
				{label: "搜索与命令面板", keys: "mod+k"},
				{label: "新建空白文档", keys: "mod+n"},
				{label: "历史后退", keys: "mod+["},
				{label: "历史前进", keys: "mod+]"},
				{label: "专注模式", keys: "mod+."},
				{label: "折叠 / 展开侧栏", keys: "mod+\\"},
				{label: "快捷键速查表", keys: "mod+/"},
				{label: "全局 Quick Note 悬浮窗", keys: "alt+space"},
			},
		},
		{
			title: "侧边栏与目录树",
			rows: []shortcutRow{
				{label: "行内重命名选中目录", keys: "f2"},
				{label: "拖放笔记 / 白板到目录或画布", keys: "drag"},
			},
		},
	}

	rightGroups := []struct {
		title string
		rows  []shortcutRow
	}{
		{
			title: "编辑器、多栏与双链",
			rows: []shortcutRow{
				{label: "页内查找", keys: "mod+f"},
				{label: "页内查找与替换", keys: "mod+alt+f"},
				{label: "撤销", keys: "mod+z"},
				{label: "重做", keys: "mod+shift+z"},
				{label: "斜杠块菜单（多栏/公式/白板）", keys: "/"},
				{label: "插入双向链接", keys: "[["},
				{label: "Quick Note 保存并新建", keys: "mod+enter"},
			},
		},
		{
			title: "无限白板画布",
			rows: []shortcutRow{
				{label: "选择 / 抓手工具", keys: "tag:V / H"},
				{label: "画笔 / 矩形 / 便签", keys: "tag:P / R / S"},
				{label: "箭头 / 画框 / 附加笔记", keys: "tag:A / F / N"},
				{label: "创建副本", keys: "mod+d"},
				{label: "按住平移画布", keys: "space"},
			},
		},
	}

	renderCol := func(prefix string, groups []struct {
		title string
		rows  []shortcutRow
	}) {
		ui.Column(c).Key(prefix).Grow(1).Shrink(1).MinWidth(260).Gap(16).Children(func() {
			for gi, g := range groups {
				ui.Column(c).Key(fmt.Sprintf("%s-g-%d", prefix, gi)).FillWidth().Gap(6).Children(func() {
					ui.Text(c, g.title).FontSize(12).FontWeight(600).TextColor(pal.TextTertiary)
					ui.Column(c).FillWidth().Radius(10).Background(pal.BgSubtle).Border(0.5, pal.Border).Padding(6, 10).Gap(2).Children(func() {
						for ri, row := range g.rows {
							ui.Row(c).Key(fmt.Sprintf("%s-%d-%d", prefix, gi, ri)).
								FillWidth().PaddingY(5).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
								ui.Text(c, row.label).FontSize(12.5).TextColor(pal.Text).Shrink(1).SingleLine()
								switch {
								case row.keys == "drag":
									display.Tag(c, "鼠标拖拽", display.TagProps{Variant: display.TagFilled, Size: lobetheme.Small})
								case strings.HasPrefix(row.keys, "tag:"):
									display.Tag(c, strings.TrimPrefix(row.keys, "tag:"), display.TagProps{Variant: display.TagFilled, Size: lobetheme.Small})
								case row.keys == "/" || row.keys == "[[":
									display.Tag(c, row.keys, display.TagProps{Variant: display.TagFilled, Size: lobetheme.Small})
								default:
									display.Hotkey(c, row.keys, display.HotkeyProps{Size: lobetheme.Small})
								}
							})
						}
					})
				})
			}
		})
	}

	feedback.Modal(c.Key("shortcuts-modal"), &a.shortcutsOpen, feedback.ModalProps{
		Title:    "快捷键速查表",
		Width:    720,
		NoFooter: true,
	}, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			ui.Row(c).FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
				renderCol("sc-left", leftGroups)
				renderCol("sc-right", rightGroups)
			})
			ui.Row(c).FillWidth().Padding(8, 0, 0, 0).BorderWidth(0.5, 0, 0, 0).BorderColor(pal.BorderSubtle).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, "可在「设置 → 快捷键」中录制自定义随手记全局热键").FontSize(11.5).TextColor(pal.TextTertiary)
				if action.Button(c.Key("sc-open-settings"), "前往快捷键设置", action.ButtonProps{
					Variant: action.Default,
					Size:    lobetheme.Small,
				}).Clicked() {
					a.shortcutsOpen = false
					a.OpenSettingsSection(string(settingsSectionShortcuts))
				}
			})
		})
	})
}

// --- 3. Settings Helpers (Full-Page Settings implemented in settings_view.go) ---

// renderSettingsModal is retained only as a minimal fallback hook for MainView;
// the active path renders full-page Settings in renderFullPageSettings (settings_view.go).
func (a *App) renderSettingsModal(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	if !a.settingsOpen {
		return
	}
	a.renderFullPageSettings(c, pal, snap, prefs)
}

func (a *App) updateDesktopSettings(patch config.DesktopSettingsPatch) error {
	store := a.st.Settings()
	if store == nil {
		return nil
	}
	_, err := store.Update(patch)
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "更新桌面设置失败", Description: err.Error(), Type: feedback.ToastError})
		return err
	}
	_ = a.st.Refresh(context.Background())
	return nil
}

func (a *App) importUploadedFiles(files []field.File) {
	ops := a.st.NoteOps()
	if ops == nil || len(files) == 0 {
		return
	}
	a.mu.Lock()
	a.settingsImporting = true
	a.mu.Unlock()
	a.st.Invalidate()

	go func() {
		defer func() {
			a.mu.Lock()
			a.settingsImporting = false
			a.mu.Unlock()
			a.st.Invalidate()
		}()

		var (
			totalNotes   int
			totalFolders int
			totalBlobs   int
			totalLinks   int
			mdFiles      []noteops.ImportMarkdownFile
		)

		for _, f := range files {
			data, err := f.ReadAll()
			if err != nil {
				a.pushToast(feedback.ToastProps{Title: "读取文件失败", Description: f.Name + ": " + err.Error(), Type: feedback.ToastError})
				continue
			}
			ext := strings.ToLower(filepath.Ext(f.Name))
			if ext == ".zip" {
				res, err := ops.ImportZipBytes(context.Background(), a.st.BlobService(), data, "")
				if err != nil {
					a.pushToast(feedback.ToastProps{Title: "导入 Zip 失败", Description: err.Error(), Type: feedback.ToastError})
					continue
				}
				totalNotes += res.NotesCreated
				totalFolders += res.FoldersCreated
				totalBlobs += res.BlobsCreated
				totalLinks += res.LinksResolved
			} else if ext == ".md" || ext == ".markdown" {
				mdFiles = append(mdFiles, noteops.ImportMarkdownFile{
					Path:    f.Name,
					Content: string(data),
				})
			}
		}

		if len(mdFiles) > 0 {
			res, err := ops.ImportMarkdown(context.Background(), noteops.ImportMarkdownInput{Files: mdFiles})
			if err != nil {
				a.pushToast(feedback.ToastProps{Title: "导入 Markdown 失败", Description: err.Error(), Type: feedback.ToastError})
			} else if res != nil {
				totalNotes += res.NotesCreated
				totalFolders += res.FoldersCreated
				totalBlobs += res.BlobsCreated
				totalLinks += res.LinksResolved
			}
		}

		_ = a.st.Refresh(context.Background())
		if totalNotes > 0 || totalFolders > 0 {
			a.pushToast(feedback.ToastProps{
				Title: "导入完成",
				Description: fmt.Sprintf("新增 %d 篇笔记、%d 个目录、%d 张图片，解析 %d 条双链",
					totalNotes, totalFolders, totalBlobs, totalLinks),
				Type: feedback.ToastSuccess,
			})
		}
	}()
}

func (a *App) exportFullWorkspaceZip() {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.FlushAll()
	var buf bytes.Buffer
	if err := ops.ExportWorkspaceZip(context.Background(), a.st.BlobService(), &buf, false); err != nil {
		a.pushToast(feedback.ToastProps{Title: "导出全库失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	name := fmt.Sprintf("mote-backup-%s.zip", time.Now().Format("20060102-1504"))
	a.saveFileWithDialog(name, buf.Bytes(), "ZIP Archive", []string{"zip"})
}
