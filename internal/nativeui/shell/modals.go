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
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/form"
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
		ui.Row(c).FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
			renderCol("sc-left", leftGroups)
			renderCol("sc-right", rightGroups)
		})
	})
}

// --- 3. Settings Modal (lobe-mygo/pkg/form + field.HotkeyInput + field.Upload) ---

func (a *App) ensureSettingsForm(snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	vals := settingsFormValues{
		ThemeMode:          string(prefs.ThemeMode),
		Typography:         string(prefs.Typography),
		PaperWidth:         prefs.PaperWidth,
		DatabaseEnabled:    snap.Database != nil,
		AutoLocalizeImages: snap.DesktopSettings.AutoLocalizeImages,
		HideOnClose:        snap.DesktopSettings.HideOnClose,
		QuickNoteHotkey:    acceleratorToDisplayHotkey(snap.DesktopSettings.QuickNoteHotkey),
	}
	if a.settingsForm == nil {
		a.settingsForm = form.New(vals)
		a.settingsSyncBaseline = false
		return
	}
	if a.settingsSyncBaseline {
		a.settingsForm.ResetTo(vals)
		a.settingsSyncBaseline = false
	}
}

func (a *App) renderSettingsModal(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	if !a.settingsOpen {
		return
	}
	a.ensureSettingsForm(snap, prefs)
	f := a.settingsForm

	feedback.Modal(c.Key("settings-modal"), &a.settingsOpen, feedback.ModalProps{
		Title:    "偏好设置",
		Width:    660,
		NoFooter: true,
	}, func() {
		form.View(c.Key("settings-form"), f, form.Props[settingsFormValues]{
			Variant: form.Outlined,
			Layout:  form.Horizontal,
			Gap:     14,
		}, func() {
			// Group 1: 外观与阅读排版
			form.Group(c.Key("set-g-appear"), f, form.GroupProps{
				Title: "外观与阅读排版",
				Desc:  "静谧纸面风格、字体预设与纸张宽度立即生效",
				Icon:  lucide.Sun(),
				Fixed: true,
			}, func() {
				form.Field(c.Key("set-f-theme"), f, form.FieldProps{
					Name:  "theme_mode",
					Label: "主题外观",
					Desc:  "浅色纸张 / 暗夜模式或跟随系统",
					Value: f.Values.ThemeMode,
				}, func() {
					idx := 0
					switch theme.ParseThemeMode(f.Values.ThemeMode) {
					case theme.ThemeLight:
						idx = 1
					case theme.ThemeDark:
						idx = 2
					}
					next := idx
					action.Segmented(c.Key("set-theme-seg"), &next, []string{"跟随系统", "浅色", "深色"}, action.SegmentedProps{
						Size: lobetheme.Small,
					})
					if next != idx {
						mode := theme.ThemeSystem
						if next == 1 {
							mode = theme.ThemeLight
						} else if next == 2 {
							mode = theme.ThemeDark
						}
						f.Values.ThemeMode = string(mode)
						a.SetThemeMode(mode)
					}
				})

				form.Field(c.Key("set-f-typo"), f, form.FieldProps{
					Name:  "typography",
					Label: "文档排版预设",
					Desc:  "飞书（舒朗行高）或 Craft（紧凑醒目）",
					Value: f.Values.Typography,
				}, func() {
					idx := 0
					if theme.ParseTypographyPreset(f.Values.Typography) == theme.TypographyCraft {
						idx = 1
					}
					next := idx
					action.Segmented(c.Key("set-typo-seg"), &next, []string{"飞书风格", "Craft 风格"}, action.SegmentedProps{
						Size: lobetheme.Small,
					})
					if next != idx {
						preset := theme.TypographyFeishu
						if next == 1 {
							preset = theme.TypographyCraft
						}
						f.Values.Typography = string(preset)
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.Typography = preset
						})
					}
				})

				form.Field(c.Key("set-f-width"), f, form.FieldProps{
					Name:  "paper_width",
					Label: "纸张内容宽度",
					Desc:  "标准 820px 或宽幅 1120px",
					Value: f.Values.PaperWidth,
				}, func() {
					idx := 0
					if f.Values.PaperWidth >= theme.WidthWide {
						idx = 1
					}
					next := idx
					action.Segmented(c.Key("set-width-seg"), &next, []string{"标准 820px", "宽幅 1120px"}, action.SegmentedProps{
						Size: lobetheme.Small,
					})
					if next != idx {
						w := theme.WidthStandard
						if next == 1 {
							w = theme.WidthWide
						}
						f.Values.PaperWidth = w
						_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
							p.PaperWidth = w
						})
					}
				})
			})

			// Group 2: 工作区能力（单 Database 开关）
			form.Group(c.Key("set-g-ws"), f, form.GroupProps{
				Title: "工作区能力",
				Desc:  "按需开启可选单数据库，未开启前保持零心智负担",
				Icon:  lucide.Database(),
				Fixed: true,
			}, func() {
				form.Field(c.Key("set-f-db"), f, form.FieldProps{
					Name:  "database_enabled",
					Label: "启用单数据库（数据表）",
					Desc:  "在侧边栏显示表格 / 看板 / 画廊视图及自定义属性",
					Value: f.Values.DatabaseEnabled,
				}, func() {
					prev := f.Values.DatabaseEnabled
					choice.Switch(c.Key("set-db-sw"), &f.Values.DatabaseEnabled, choice.SwitchProps{})
					if f.Values.DatabaseEnabled != prev {
						a.setDatabaseEnabled(f.Values.DatabaseEnabled)
					}
				})
			})

			// Group 3: 桌面与粘贴设置
			form.Group(c.Key("set-g-desktop"), f, form.GroupProps{
				Title: "桌面与粘贴",
				Desc:  "配置外链图本地化、托盘行为与 Quick Note 全局热键（实时热更新）",
				Icon:  lucide.Keyboard(),
				Fixed: true,
			}, func() {
				form.Field(c.Key("set-f-localize"), f, form.FieldProps{
					Name:  "auto_localize_images",
					Label: "外链图片自动本地化",
					Desc:  "粘贴网页图片时自动下载至本地 CAS 资产库",
					Value: f.Values.AutoLocalizeImages,
				}, func() {
					prev := f.Values.AutoLocalizeImages
					choice.Switch(c.Key("set-loc-sw"), &f.Values.AutoLocalizeImages, choice.SwitchProps{})
					if f.Values.AutoLocalizeImages != prev {
						v := f.Values.AutoLocalizeImages
						a.updateDesktopSettings(config.DesktopSettingsPatch{AutoLocalizeImages: &v})
					}
				})

				form.Field(c.Key("set-f-hide"), f, form.FieldProps{
					Name:  "hide_on_close",
					Label: "关闭窗口隐藏至菜单栏托盘",
					Desc:  "保持后台运行以便随时唤出 Quick Note",
					Value: f.Values.HideOnClose,
				}, func() {
					prev := f.Values.HideOnClose
					choice.Switch(c.Key("set-hide-sw"), &f.Values.HideOnClose, choice.SwitchProps{})
					if f.Values.HideOnClose != prev {
						v := f.Values.HideOnClose
						a.updateDesktopSettings(config.DesktopSettingsPatch{HideOnClose: &v})
					}
				})

				form.Field(c.Key("set-f-hotkey"), f, form.FieldProps{
					Name:  "quicknote_hotkey",
					Label: "Quick Note 全局快捷键",
					Desc:  "点击录制新组合键并立即生效（默认 ⌥ Space）",
					Value: f.Values.QuickNoteHotkey,
				}, func() {
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						prevHK := f.Values.QuickNoteHotkey
						field.HotkeyInput(c.Key("set-hk-input"), &f.Values.QuickNoteHotkey, field.HotkeyInputProps{
							Placeholder: "按下组合键录制（如 ⌥ Space）",
							ResetValue:  acceleratorToDisplayHotkey(config.DefaultQuickNoteHotkey),
						})
						if f.Values.QuickNoteHotkey != prevHK && strings.TrimSpace(f.Values.QuickNoteHotkey) != "" {
							acc := displayHotkeyToAccelerator(f.Values.QuickNoteHotkey)
							if err := a.updateDesktopSettings(config.DesktopSettingsPatch{QuickNoteHotkey: &acc}); err != nil {
								a.settingsHotkeyErr = err.Error()
							} else {
								a.settingsHotkeyErr = ""
								a.pushToast(feedback.ToastProps{
									Title:       "Quick Note 热键已更新",
									Description: acc,
									Type:        feedback.ToastSuccess,
								})
							}
						}
						if a.settingsHotkeyErr != "" {
							ui.Text(c, a.settingsHotkeyErr).FontSize(11.5).TextColor(pal.Danger)
						}
					})
				})
			})

			// Group 4: 导入与导出
			form.Group(c.Key("set-g-io"), f, form.GroupProps{
				Title: "数据导入与全库导出",
				Desc:  "支持 Markdown / Obsidian Vault (.md / .zip) 无损导入与全库 .zip 备份",
				Icon:  lucide.Upload(),
				Fixed: true,
			}, func() {
				a.mu.Lock()
				importing := a.settingsImporting
				a.mu.Unlock()
				ui.Column(c).FillWidth().PaddingY(12).Gap(12).Children(func() {
					field.Upload(c.Key("set-import-upload"), field.UploadProps{
						Accept:      ".md,.markdown,.zip",
						Multiple:    true,
						Dragger:     true,
						Disabled:    importing,
						Title:       "点击选择或拖入 .md / Obsidian .zip 文件导入",
						Description: "自动解析 YAML Frontmatter、多级目录、本地图片与全局 [[双链]]",
						OnFiles: func(files []field.File) {
							a.importUploadedFiles(files)
						},
					}, nil)

					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						ui.Column(c).Gap(2).Children(func() {
							ui.Text(c, "全库备份导出 (.zip)").FontSize(13.5).FontWeight(500).TextColor(pal.Text)
							ui.Text(c, "包含全部目录 Markdown、YAML Frontmatter、CAS 附件与白板数据").FontSize(11.5).TextColor(pal.TextTertiary)
						})
						btnLabel := "导出全库 .zip"
						if a.settingsExporting {
							btnLabel = "正在打包…"
						}
						btn := action.Button(c.Key("set-export-zip"), btnLabel, action.ButtonProps{
							Variant: action.Default,
							Size:    lobetheme.Small,
						})
						if a.settingsExporting {
							btn.Disabled(true)
						} else if btn.Clicked() {
							a.exportFullWorkspaceZip()
						}
					})
				})
			})
		})
	})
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
	a.st.RefreshAsync()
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
