package shell

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

type searchItem struct {
	key      string
	section  string
	title    string
	subtitle string
	icon     string
	keys     []string
	run      func()
}

func (a *App) buildSearchItems(snap state.WorkspaceSnapshot, prefs state.UIPrefs) []searchItem {
	qRaw := strings.TrimSpace(a.searchQuery)
	q := strings.ToLower(qRaw)
	curFolder := currentTargetFolderID(a.CurrentTarget())

	quickActions := []searchItem{
		{
			key: "act-new-note", section: "快捷操作", title: "新建空白笔记", subtitle: "在当前位置创建新笔记",
			icon: "file-plus", keys: []string{"⌘", "N"},
			run: func() { a.CreateNoteAndOpen(curFolder) },
		},
		{
			key: "act-new-wb", section: "快捷操作", title: "新建白板", subtitle: "原生无限思维画布",
			icon: "board",
			run:  func() { a.CreateWhiteboardAndOpen(curFolder) },
		},
		{
			key: "act-new-col", section: "快捷操作", title: "新建集合", subtitle: "多视图结构化数据与文档集合",
			icon: "database",
			run:  func() { a.OpenCreateCollectionDialog(curFolder) },
		},
		{
			key: "act-new-folder", section: "快捷操作", title: "新建文件夹", subtitle: "整理笔记、白板与集合",
			icon: "folder-plus",
			run:  func() { a.OpenCreateFolderDialog(curFolder) },
		},
		{
			key: "act-dark", section: "快捷操作", title: "切换深色 / 浅色外观",
			icon: "moon", keys: []string{"⌃", "⌘", "D"},
			run: func() { a.ToggleDarkMode() },
		},
		{
			key: "act-sidebar", section: "快捷操作", title: "收起 / 展开侧边栏",
			icon: "sidebar", keys: []string{"⌘", "\\"},
			run: func() { a.ToggleSidebar() },
		},
		{
			key: "act-focus", section: "快捷操作", title: "切换专注模式",
			icon: "maximize", keys: []string{"⌘", "."},
			run: func() { a.ToggleFocusMode() },
		},
		{
			key: "act-home", section: "快捷操作", title: "返回主页",
			icon: "home",
			run:  func() { a.OpenHome() },
		},
		{
			key: "act-settings", section: "快捷操作", title: "打开设置",
			icon: "settings", keys: []string{"⌘", ","},
			run: func() { a.OpenSettings() },
		},
		{
			key: "act-shortcuts", section: "快捷操作", title: "快捷键速查",
			icon: "keyboard", keys: []string{"⌘", "/"},
			run: func() { a.OpenShortcuts() },
		},
	}

	var items []searchItem

	if q == "" {
		// Empty state: Recently viewed docs (notes & whiteboards) + quick actions.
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
			items = append(items, searchItem{
				key:      "recent-" + string(d.Kind) + "-" + d.ID,
				section:  "最近浏览",
				title:    d.DisplayTitle(),
				subtitle: sub,
				icon:     docKindIconName(d.Kind),
				run: func() {
					if d.Kind == state.DocKindWhiteboard {
						a.OpenWhiteboard(d.ID)
					} else {
						a.OpenNote(d.ID)
					}
				},
			})
		}
		items = append(items, quickActions...)
		return items
	}

	// 1. Notes (FTS via noteops.SearchDetailed + local unified docs fallback) & Whiteboards
	seenNote := make(map[string]bool)
	var headingCandidates []struct {
		id    string
		title string
	}

	if ops := a.st.NoteOps(); ops != nil {
		if res, err := ops.SearchDetailed(context.Background(), qRaw, 12); err == nil && res != nil {
			for _, hit := range res.Results {
				seenNote[hit.ID] = true
				nid := hit.ID
				title := noteDisplayTitle(hit.Title, hit.Excerpt)
				sub := hit.FolderPath
				if sn := strings.TrimSpace(hit.Snippet); sn != "" {
					if sub != "" {
						sub += " · " + truncateRunes(sn, 44)
					} else {
						sub = truncateRunes(sn, 52)
					}
				}
				items = append(items, searchItem{
					key:      "fts-note-" + nid,
					section:  "文档",
					title:    title,
					subtitle: sub,
					icon:     "doc",
					run:      func() { a.OpenNote(nid) },
				})
				if len(headingCandidates) < 6 {
					headingCandidates = append(headingCandidates, struct {
						id    string
						title string
					}{id: nid, title: title})
				}
			}
		}
	}

	allDocs := state.BuildUnifiedDocs(snap)
	matchedDocs := state.FilterUnifiedDocs(allDocs, state.DocFilterOptions{Query: qRaw})
	state.SortUnifiedDocs(matchedDocs, state.SortModeUpdated, nil)
	for _, doc := range matchedDocs {
		d := doc
		if d.Kind == state.DocKindNote {
			if seenNote[d.ID] {
				continue
			}
			seenNote[d.ID] = true
			items = append(items, searchItem{
				key:      "doc-note-" + d.ID,
				section:  "文档",
				title:    d.DisplayTitle(),
				subtitle: d.FolderPath,
				icon:     "doc",
				run:      func() { a.OpenNote(d.ID) },
			})
			if len(headingCandidates) < 6 {
				headingCandidates = append(headingCandidates, struct {
					id    string
					title string
				}{id: d.ID, title: d.DisplayTitle()})
			}
			continue
		}
		sub := fmt.Sprintf("%d 元素", d.ElementCount)
		if d.FolderPath != "" {
			sub = d.FolderPath + " · " + sub
		}
		items = append(items, searchItem{
			key:      "doc-wb-" + d.ID,
			section:  "文档",
			title:    d.DisplayTitle(),
			subtitle: sub,
			icon:     "board",
			run:      func() { a.OpenWhiteboard(d.ID) },
		})
	}

	// 2. Folders
	for _, f := range snap.Folders {
		if f.DeletedAt != nil {
			continue
		}
		hay := strings.ToLower(f.Name + " " + f.Path)
		if strings.Contains(hay, q) {
			fid := f.ID
			sub := f.Path
			if sub == "" || sub == f.Name {
				sub = fmt.Sprintf("%d 项", state.FolderItemCount(snap, fid))
			}
			items = append(items, searchItem{
				key:      "folder-" + fid,
				section:  "文件夹",
				title:    f.Name,
				subtitle: sub,
				icon:     "folder",
				run:      func() { a.OpenFolder(fid) },
			})
		}
	}

	// 3. Headings (active note first, plus candidate hits)
	if ops := a.st.NoteOps(); ops != nil {
		checkedHeadings := make(map[string]bool)
		checkNoteHeadings := func(noteID, noteTitle string) {
			if noteID == "" || checkedHeadings[noteID] {
				return
			}
			checkedHeadings[noteID] = true
			hs, err := ops.GetNoteHeadings(context.Background(), noteID)
			if err != nil {
				return
			}
			for hi, h := range hs {
				ht := strings.TrimSpace(h.Text)
				if ht == "" || !strings.Contains(strings.ToLower(ht), q) {
					continue
				}
				nid := noteID
				headingText := ht
				items = append(items, searchItem{
					key:      fmt.Sprintf("heading-%s-%d", nid, hi),
					section:  "标题",
					title:    headingText,
					subtitle: noteTitle,
					icon:     "hash",
					run: func() {
						if a.activeNoteID == nid && a.route == RouteNote && a.noteEditor != nil {
							a.noteEditor.ScrollToHeading(headingText)
							return
						}
						a.noteScrollHeading = headingText
						a.OpenNote(nid)
					},
				})
			}
		}

		if curID, active := a.currentActiveNote(); curID != "" && active != nil {
			checkNoteHeadings(curID, noteDisplayTitle(active.Title, active.Excerpt))
		}
		for _, cand := range headingCandidates {
			checkNoteHeadings(cand.id, cand.title)
		}
		for _, n := range snap.Notes {
			if len(checkedHeadings) >= 8 {
				break
			}
			if n.DeletedAt == nil {
				checkNoteHeadings(n.ID, noteDisplayTitle(n.Title, n.Excerpt))
			}
		}
	}

	// 4. Quick Actions
	for _, act := range quickActions {
		hay := strings.ToLower(act.title + " " + act.subtitle)
		if strings.Contains(hay, q) {
			items = append(items, act)
		}
	}

	return items
}

// renderSearchDialog renders Quiet.md's ⌘K / ⌘J Command & Search Palette built strictly on
// design.Scrim + design.NewDialog (w=560) + design.TextField + design.ApplyScrollbar + design.Kbd.
func (a *App) renderSearchDialog(c *ui.Context, snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	if !a.searchOpen {
		return
	}
	items := a.buildSearchItems(snap, prefs)
	if a.searchIndex >= len(items) {
		a.searchIndex = max(0, len(items)-1)
	}
	if a.searchIndex < 0 {
		a.searchIndex = 0
	}

	// Arrow-key navigation while palette is open
	if c.Shortcut(0, ui.KeyDown) && len(items) > 0 {
		a.searchIndex = (a.searchIndex + 1) % len(items)
	}
	if c.Shortcut(0, ui.KeyUp) && len(items) > 0 {
		a.searchIndex = (a.searchIndex - 1 + len(items)) % len(items)
	}

	closeDlg := func() { a.searchOpen = false }
	runSelected := func() {
		if len(items) == 0 || a.searchIndex < 0 || a.searchIndex >= len(items) {
			return
		}
		chosen := items[a.searchIndex]
		a.searchOpen = false
		if chosen.run != nil {
			chosen.run()
		}
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "search-scrim", closeDlg, func(c *ui.Context) {
			dlg := design.NewDialog("search-dialog").
				Width(560).
				OnEscape(closeDlg).
				Render(c, func(c *ui.Context) {
					// Top search input
					prevQ := a.searchQuery
					fieldEl := design.TextField(c, "search-input", &a.searchQuery, "搜索笔记、白板、文件夹、标题或快捷操作…",
						design.WithLeadingIcon("search"),
						design.WithOnSubmit(func(string) { runSelected() }),
					)
					if a.searchFocus {
						fieldEl.Focus()
						a.searchFocus = false
					}
					if a.searchQuery != prevQ {
						a.searchIndex = 0
					}

					design.Separator(c)

					// Scrollable results area
					sc := ui.Scroll(c).Key("search-results-scroll").FillWidth().MaxHeight(360)
					design.ApplyScrollbar(sc, 0)
					sc.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							if len(items) == 0 {
								ui.Column(c).FillWidth().Padding(28, 12).Center().Gap(10).Children(func() {
									design.MutedLabel(c, "没有找到匹配结果")
									if q := strings.TrimSpace(a.searchQuery); q != "" {
										curFolder := currentTargetFolderID(a.CurrentTarget())
										ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
											design.PrimaryButton("search-create-note").
												Size(design.ButtonSm).
												Icon("file-plus").
												Label(fmt.Sprintf("新建笔记「%s」", truncateRunes(q, 16))).
												OnClick(func() {
													a.searchOpen = false
													if ops := a.st.NoteOps(); ops != nil {
														if created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
															Title:    q,
															FolderID: curFolder,
														}); err == nil {
															_ = a.st.Refresh(context.Background())
															a.loadNoteDetailIntoEditor(created)
															a.recordLastCreatedKind(state.DocKindNote)
															a.OpenNote(created.ID)
														}
													}
												}).
												Render(c)
											design.OutlineButton("search-create-wb").
												Size(design.ButtonSm).
												Icon("board").
												Label(fmt.Sprintf("新建白板「%s」", truncateRunes(q, 16))).
												OnClick(func() {
													a.searchOpen = false
													if ops := a.st.NoteOps(); ops != nil {
														if created, err := ops.CreateWhiteboard(context.Background(), noteops.CreateWhiteboardInput{
															Title:    q,
															FolderID: curFolder,
														}); err == nil {
															_ = a.st.Refresh(context.Background())
															a.recordLastCreatedKind(state.DocKindWhiteboard)
															a.OpenWhiteboard(created.ID)
														}
													}
												}).
												Render(c)
										})
									}
								})
								return
							}

							lastSection := ""
							for idx, it := range items {
								item := it
								i := idx
								if item.section != lastSection {
									lastSection = item.section
									design.MenuLabel(c, item.section)
								}
								selected := i == a.searchIndex
								row := ui.ButtonBase(c.Key("search-row-"+item.key)).
									Label(item.title).
									FillWidth().
									Padding(7, 10).
									Radius(design.G.MenuRowR).
									Row().
									Gap(10).
									AlignItems(ui.Center).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										a.searchOpen = false
										if item.run != nil {
											item.run()
										}
									})
								if selected {
									row.Background(design.ColorAccent())
								} else if row.Hovered() {
									row.Background(design.ColorAccentHover())
								}
								row.Children(func() {
									icCol := design.ColorMutedForeground()
									if selected {
										icCol = design.ColorForeground()
									}
									design.Icon(c, item.icon, 16, icCol)
									ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
										ui.Text(c, item.title).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(design.TextSM).
											FontWeight(500).
											TextColor(design.ColorForeground())
										if strings.TrimSpace(item.subtitle) != "" {
											ui.Text(c, item.subtitle).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												TextColor(design.ColorMutedForeground())
										}
									})
									if len(item.keys) > 0 {
										ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
											for _, k := range item.keys {
												design.Kbd(c, k)
											}
										})
									}
								})
							}
						})
					})

					design.Separator(c)

					// Keyboard hints footer
					ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Center).Children(func() {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							design.Kbd(c, "↑")
							design.Kbd(c, "↓")
							ui.Text(c, "选择").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						})
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							design.Kbd(c, "↵")
							ui.Text(c, "打开").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						})
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							design.Kbd(c, "Esc")
							ui.Text(c, "关闭").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						})
					})
				})
			// Tighter vertical rhythm for the command palette dialog
			dlg.Padding(16).Gap(10)
		})
	})
}
