package shell

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

type homeTabMode string

const (
	homeTabAll       homeTabMode = "all"
	homeTabFavorites homeTabMode = "favorites"
)

type homeItemKind int

const (
	homeItemFolder homeItemKind = iota
	homeItemDoc
)

type homeGalleryItem struct {
	Kind      homeItemKind
	Key       string // "folder:<id>" | "note:<id>" | "wb:<id>"
	Folder    *folderTreeNode
	Doc       state.DocItem
	Title     string
	CreatedAt int64
	UpdatedAt int64
}

// homeUIState stores all transient Home & Folder gallery UI state per *App without
// mutating app.go's struct layout.
type homeUIState struct {
	tab                homeTabMode
	sortMenuOpen       bool
	batchMode          bool
	selectedKeys       map[string]bool
	batchMoveModalOpen bool
	openCardMenuKey    string

	// Quick rename modal triggered from Home card/list "…" menus
	renameModalOpen bool
	renameKind      string // "folder" | "note" | "wb"
	renameTargetID  string
	renameInput     string
	renameFocusOnce bool

	// Tracks current NavTarget to reset batch selections across folder transitions
	lastContextKey string

	// Thread-safe LRU cache for background-loaded Tiptap note preview blocks
	previewMu       sync.Mutex
	previewCache    map[string]*notePreviewEntry
	previewLRUOrder []string
	previewLoading  map[string]int64
	previewCacheCap int
}

func (hs *homeUIState) toggleSelected(key string) {
	if hs.selectedKeys == nil {
		hs.selectedKeys = make(map[string]bool)
	}
	if hs.selectedKeys[key] {
		delete(hs.selectedKeys, key)
	} else {
		hs.selectedKeys[key] = true
	}
}

func (hs *homeUIState) exitBatchMode() {
	hs.batchMode = false
	hs.batchMoveModalOpen = false
	clear(hs.selectedKeys)
}

var (
	homeUIMu  sync.Mutex
	homeUIMap = make(map[*App]*homeUIState)
)

func (a *App) homeUI() *homeUIState {
	homeUIMu.Lock()
	defer homeUIMu.Unlock()
	hs, ok := homeUIMap[a]
	if !ok {
		hs = &homeUIState{
			tab:             homeTabAll,
			selectedKeys:    make(map[string]bool),
			previewCache:    make(map[string]*notePreviewEntry, homePreviewCacheCapacity),
			previewLoading:  make(map[string]int64),
			previewCacheCap: homePreviewCacheCapacity,
		}
		homeUIMap[a] = hs
	}
	return hs
}

func (a *App) renderHomeView(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	target state.NavTarget,
) {
	hs := a.homeUI()
	prefs := a.st.Prefs()
	sortMode := a.syncHomeSortMode(prefs)
	viewMode := state.NormalizeHomeViewMode(prefs.HomeViewMode)
	tree := buildWorkspaceTree(snap.Folders, snap.Notes, snap.Whiteboards)
	allDocs := state.BuildUnifiedDocs(snap)

	contextKey := string(target.Kind) + ":" + target.ID
	if hs.lastContextKey != contextKey {
		hs.lastContextKey = contextKey
		hs.tab = homeTabAll
		hs.exitBatchMode()
		hs.openCardMenuKey = ""
		hs.sortMenuOpen = false
	}

	var (
		folderTitle string
		folderCount int
		subFolders  []*folderTreeNode
		filterOpts  state.DocFilterOptions
		curFolder   *string
		folderMiss  bool
	)

	q := strings.TrimSpace(a.homeFilterQuery)
	filterOpts.Query = q
	if hs.tab == homeTabFavorites {
		filterOpts.FavoritesOnly = true
	}

	switch target.Kind {
	case state.NavFolder:
		if node, ok := tree.ByID[target.ID]; ok {
			folderTitle = node.Info.Name
			folderCount = state.FolderItemCount(snap, node.Info.ID)
			if hs.tab != homeTabFavorites && q == "" {
				subFolders = node.Children
			}
			filterOpts.FolderID = node.Info.ID
			id := node.Info.ID
			curFolder = &id
		} else {
			folderTitle = "目录不存在"
			folderMiss = true
		}
	case state.NavTag:
		folderTitle = "#" + target.ID
		filterOpts.Tag = target.ID
	default:
		// NavHome: root frosted pocket folders + root documents in one unified flow;
		// in "收藏" tab, show all favorited notes & whiteboards across the entire workspace.
		if hs.tab != homeTabFavorites && q == "" {
			subFolders = tree.RootFolders
			filterOpts.RootOnly = true
		}
	}

	var docs []state.DocItem
	if !folderMiss {
		docs = state.FilterUnifiedDocs(allDocs, filterOpts)
		state.SortUnifiedDocs(docs, sortMode, prefs.ManualOrder)
	}
	if target.Kind == state.NavTag {
		folderCount = len(docs)
	}

	mixedItems := buildHomeMixedItems(subFolders, docs, sortMode, prefs.ManualOrder)

	// Prune batch selection keys that are no longer present in the visible view.
	if len(hs.selectedKeys) > 0 {
		present := make(map[string]struct{}, len(mixedItems))
		for _, it := range mixedItems {
			present[it.Key] = struct{}{}
		}
		for k := range hs.selectedKeys {
			if _, ok := present[k]; !ok {
				delete(hs.selectedKeys, k)
			}
		}
	}

	// Compute responsive 4-column grid card geometry (exact 5:6 ratio).
	cols, cardW, cardH := a.computeHomeGridMetrics(c, prefs)

	ui.Scroll(c).Key("home-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(12, 36, 48, 36).Children(func() {
			ui.Column(c).Key("home-container").FillWidth().MaxWidth(1040).Gap(16).Children(func() {
				// 1. Minimal Quiet.md secondary toolbar (replaces bloated hero banner & search bar)
				a.renderHomeToolbar(c, pal, target, folderTitle, folderCount, sortMode, viewMode, len(mixedItems))

				// 2. Compact batch management bar (only when batch mode is active)
				if hs.batchMode {
					a.renderHomeBatchBar(c, pal, mixedItems)
				}

				// 3. Unified mixed content stream (Grid or List) or serene empty state
				if folderMiss {
					display.Empty(c.Key("home-folder-miss"), display.EmptyProps{
						Icon:        lucide.Folder(),
						Title:       "目录不存在",
						Description: "该目录可能已被移动或移入回收站。",
						Action: func() {
							if action.Button(c.Key("home-back-root"), "返回主页", action.ButtonProps{
								Variant: action.Default,
								Size:    lobetheme.Small,
							}).Clicked() {
								a.NavigateTo(state.NavTarget{Kind: state.NavHome})
							}
						},
					})
					return
				}

				if len(mixedItems) == 0 {
					a.renderHomeEmptyState(c, pal, hs.tab, curFolder)
					return
				}

				if viewMode == state.HomeViewList {
					a.renderHomeListView(c, pal, snap, mixedItems)
				} else {
					a.renderHomeMixedGrid(c, pal, snap, mixedItems, cols, cardW, cardH)
				}
			})
		})
	})

	// Home-initiated Rename & Batch Move modals
	a.renderHomeRenameModal(c, pal)
	a.renderHomeBatchMoveModal(c, pal, snap, mixedItems)
}

func (a *App) computeHomeGridMetrics(c *ui.Context, prefs state.UIPrefs) (cols int, cardW, cardH float32) {
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 1280
	}
	availW := winW
	if !prefs.SidebarCollapsed && !a.focusMode {
		availW -= a.sidebarWidth + 4
	}
	contentW := availW - 72 // 36px left + 36px right horizontal padding
	if contentW > 1040 {
		contentW = 1040
	}
	if contentW < 220 {
		contentW = 220
	}
	switch {
	case contentW < 420:
		cols = 1
	case contentW < 620:
		cols = 2
	case contentW < 820:
		cols = 3
	default:
		cols = 4
	}
	const gap float32 = 18
	cardW = (contentW - float32(cols-1)*gap) / float32(cols)
	if cardW < 150 {
		cardW = 150
	}
	cardH = cardW * 6.0 / 5.0 // exact 5:6 proportion
	return cols, cardW, cardH
}

func buildHomeMixedItems(
	folders []*folderTreeNode,
	docs []state.DocItem,
	sortMode string,
	manualOrder []string,
) []homeGalleryItem {
	normSort := state.NormalizeHomeSortMode(sortMode)

	sortedFolders := make([]*folderTreeNode, len(folders))
	copy(sortedFolders, folders)
	sort.SliceStable(sortedFolders, func(i, j int) bool {
		fi, fj := sortedFolders[i].Info, sortedFolders[j].Info
		switch normSort {
		case state.SortModeTitle:
			ti, tj := strings.ToLower(fi.Name), strings.ToLower(fj.Name)
			if ti != tj {
				return ti < tj
			}
		case state.SortModeCreated:
			if fi.CreatedAt != fj.CreatedAt {
				return fi.CreatedAt > fj.CreatedAt
			}
		case state.SortModeUpdated:
			if fi.UpdatedAt != fj.UpdatedAt {
				return fi.UpdatedAt > fj.UpdatedAt
			}
		default:
			if fi.SortOrder != fj.SortOrder {
				return fi.SortOrder < fj.SortOrder
			}
		}
		if fi.SortOrder != fj.SortOrder {
			return fi.SortOrder < fj.SortOrder
		}
		return strings.ToLower(fi.Name) < strings.ToLower(fj.Name)
	})

	items := make([]homeGalleryItem, 0, len(sortedFolders)+len(docs))
	for _, fn := range sortedFolders {
		items = append(items, homeGalleryItem{
			Kind:      homeItemFolder,
			Key:       state.FolderManualOrderKey(fn.Info.ID),
			Folder:    fn,
			Title:     fn.Info.Name,
			CreatedAt: fn.Info.CreatedAt,
			UpdatedAt: fn.Info.UpdatedAt,
		})
	}
	for _, doc := range docs {
		items = append(items, homeGalleryItem{
			Kind:      homeItemDoc,
			Key:       doc.ManualOrderKey(),
			Doc:       doc,
			Title:     doc.DisplayTitle(),
			CreatedAt: doc.CreatedAt,
			UpdatedAt: doc.UpdatedAt,
		})
	}

	if normSort == state.SortModeManual && len(manualOrder) > 0 {
		orderIdx := make(map[string]int, len(manualOrder))
		for idx, raw := range manualOrder {
			k := strings.TrimSpace(raw)
			if k == "" {
				continue
			}
			if _, exists := orderIdx[k]; !exists {
				orderIdx[k] = idx
			}
		}
		if len(orderIdx) > 0 {
			sort.SliceStable(items, func(i, j int) bool {
				pi, oki := orderIdx[items[i].Key]
				pj, okj := orderIdx[items[j].Key]
				if oki && okj && pi != pj {
					return pi < pj
				}
				if oki != okj {
					return oki
				}
				return false
			})
		}
	}

	return items
}

func (a *App) renderHomeMixedGrid(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	items []homeGalleryItem,
	cols int,
	cardW, cardH float32,
) {
	ui.Grid(c).Key("home-mixed-grid").
		Columns(cols).
		Gap(18).
		FillWidth().
		Children(func() {
			for _, it := range items {
				switch it.Kind {
				case homeItemFolder:
					a.renderFrostedPocketFolderCard(c, pal, snap, it.Folder, cardW, cardH)
				default:
					if it.Doc.Kind == state.DocKindWhiteboard {
						a.renderWhiteboardMiniatureCard(c, pal, it.Doc, cardW, cardH)
					} else {
						a.renderNoteMiniatureCard(c, pal, it.Doc, cardW, cardH)
					}
				}
			}
		})
}

// renderHomeToolbar renders the restrained Quiet.md Screenshot 1 secondary toolbar:
//   - Left: rounded segmented pill "我的文档 | 收藏" on Home (or concise folder name + count + "全部 | 收藏")
//   - Right: "批量管理", "⇅ 排序" dropdown (persisted), and "[⊞ | ☰]" grid/list toggle capsule (persisted)
func (a *App) renderHomeToolbar(
	c *ui.Context,
	pal theme.Palette,
	target state.NavTarget,
	folderTitle string,
	folderCount int,
	sortMode string,
	viewMode string,
	itemCount int,
) {
	hs := a.homeUI()

	ui.Row(c).Key("home-toolbar").
		FillWidth().
		MinHeight(34).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(12).
		Wrap().
		Children(func() {
			// Left cluster: segmented pill ("我的文档 | 收藏" on Home, or folder title + count + "全部 | 收藏")
			ui.Row(c).Key("home-tb-left").Gap(12).AlignItems(ui.Center).Children(func() {
				allLabel := "我的文档"
				if target.Kind == state.NavFolder || target.Kind == state.NavTag {
					allLabel = "全部"
					ui.Row(c).Gap(6).AlignItems(ui.Baseline).Children(func() {
						ui.Text(c, truncateRunes(folderTitle, 24)).
							FontSize(17).
							FontWeight(600).
							TextColor(pal.Text).
							SingleLine()
						ui.Text(c, fmt.Sprintf("%d 项", folderCount)).
							FontSize(12).
							TextColor(pal.TextTertiary).
							SingleLine()
					})
				}

				a.renderQuietHomeTabPill(c, pal, allLabel, hs)
			})

			// Right cluster: "批量管理", "⇅ 排序", and "[⊞ | ☰]"
			ui.Row(c).Key("home-tb-right").Gap(8).AlignItems(ui.Center).Children(func() {
				// 1. Batch management toggle
				batchBtn := ui.ButtonBase(c.Key("home-batch-btn")).
					Label("批量管理").
					Height(28).
					PaddingX(10).
					Radius(theme.RadiusPill).
					Row().
					Gap(5).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer)
				if hs.batchMode {
					batchBtn.Background(pal.BgPillActive)
				} else if batchBtn.Hovered() {
					batchBtn.Background(pal.BgHover)
				}
				if itemCount == 0 && !hs.batchMode {
					batchBtn.Opacity(0.45)
				}
				batchBtn.Children(func() {
					fg := pal.TextSecondary
					if hs.batchMode || batchBtn.Hovered() {
						fg = pal.Text
					}
					ui.Icon(c, lucide.CheckSquare()).FontSize(13).TextColor(fg)
					ui.Text(c, "批量管理").FontSize(12.5).FontWeight(500).TextColor(fg).SingleLine()
				})
				if batchBtn.Clicked() {
					if hs.batchMode {
						hs.exitBatchMode()
					} else {
						hs.batchMode = true
						hs.openCardMenuKey = ""
					}
				}

				// 2. Sort dropdown ("⇅ 排序") persisted to UIPrefs.HomeSortMode
				check := func(on bool) string {
					if on {
						return "✓"
					}
					return ""
				}
				sortItems := []overlay.MenuItem{
					{Key: state.SortModeManual, Label: "手动排序", Icon: lucide.ArrowUpDown(), Extra: check(sortMode == state.SortModeManual)},
					{Key: state.SortModeUpdated, Label: "最近更新", Icon: lucide.ArrowUpDown(), Extra: check(sortMode == state.SortModeUpdated)},
					{Key: state.SortModeCreated, Label: "创建时间", Icon: lucide.ArrowUpDown(), Extra: check(sortMode == state.SortModeCreated)},
					{Key: state.SortModeTitle, Label: "标题", Icon: lucide.ArrowUpDown(), Extra: check(sortMode == state.SortModeTitle)},
				}
				if chosen := overlay.DropdownMenu(c.Key("home-sort-dropdown"), &hs.sortMenuOpen, overlay.DropdownMenuProps{
					Items: sortItems,
				}, func(t ui.Element) {
					t.Label("排序").
						Height(28).
						PaddingX(9).
						Radius(theme.RadiusPill).
						Row().
						Gap(5).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer)
					if hs.sortMenuOpen {
						t.Background(pal.BgPillActive)
					} else if t.Hovered() {
						t.Background(pal.BgHover)
					}
					t.Children(func() {
						fg := pal.TextSecondary
						if hs.sortMenuOpen || t.Hovered() {
							fg = pal.Text
						}
						ui.Icon(c, lucide.ArrowUpDown()).FontSize(13).TextColor(fg)
						ui.Text(c, "排序").FontSize(12.5).FontWeight(500).TextColor(fg).SingleLine()
					})
				}); chosen != "" {
					a.setHomeSortMode(chosen)
				}

				// 3. Grid / List dual-icon pill capsule ("[⊞ | ☰]") persisted to UIPrefs.HomeViewMode
				a.renderHomeViewModeSwitch(c, pal, viewMode)
			})
		})
}

func (a *App) renderQuietHomeTabPill(c *ui.Context, pal theme.Palette, allLabel string, hs *homeUIState) {
	trackBg := pal.BgSubtle
	if pal.Dark {
		trackBg = pal.BgCard
	}
	pill := ui.Row(c).Key("home-tab-pill").
		Height(30).
		Padding(2.5).
		Gap(2).
		Radius(9).
		Background(trackBg).
		Border(theme.BorderHairline, pal.RingHairline).
		AlignItems(ui.Center)

	pill.Children(func() {
		renderSeg := func(key, label string, active bool, onClick func()) {
			btn := ui.ButtonBase(c.Key(key)).
				Label(label).
				Height(24).
				PaddingX(11).
				Radius(7).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer)
			if active {
				if pal.Dark {
					btn.Background(pal.BgPillActive)
				} else {
					btn.Background(pal.BgPaper).Shadow(0, 1, 2, 0, ui.RGBA(15, 23, 42, 0.06))
				}
			} else if btn.Hovered() {
				btn.Background(pal.BgHover)
			}
			btn.Children(func() {
				fg := pal.TextSecondary
				weight := 400
				if active {
					fg = pal.Text
					weight = 500
				}
				ui.Text(c, label).FontSize(12.5).FontWeight(weight).TextColor(fg).SingleLine()
			})
			if btn.Clicked() {
				onClick()
			}
		}

		renderSeg("home-tab-all", allLabel, hs.tab == homeTabAll, func() {
			if hs.tab != homeTabAll {
				hs.tab = homeTabAll
				clear(hs.selectedKeys)
				hs.openCardMenuKey = ""
			}
		})
		renderSeg("home-tab-fav", "收藏", hs.tab == homeTabFavorites, func() {
			if hs.tab != homeTabFavorites {
				hs.tab = homeTabFavorites
				clear(hs.selectedKeys)
				hs.openCardMenuKey = ""
			}
		})
	})
}

func (a *App) renderHomeViewModeSwitch(c *ui.Context, pal theme.Palette, viewMode string) {
	trackBg := pal.BgSubtle
	if pal.Dark {
		trackBg = pal.BgCard
	}
	ui.Row(c).Key("home-view-switch").
		Height(28).
		Padding(2).
		Gap(1).
		Radius(8).
		Background(trackBg).
		Border(theme.BorderHairline, pal.RingHairline).
		AlignItems(ui.Center).
		Children(func() {
			renderBtn := func(key, label string, icon *ui.SVG, active bool, targetMode string) {
				btn := ui.ButtonBase(c.Key(key)).
					Label(label).
					Size(26, 23).
					Radius(6).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer)
				if active {
					if pal.Dark {
						btn.Background(pal.BgPillActive)
					} else {
						btn.Background(pal.BgPaper).Shadow(0, 1, 2, 0, ui.RGBA(15, 23, 42, 0.06))
					}
				} else if btn.Hovered() {
					btn.Background(pal.BgHover)
				}
				btn.Children(func() {
					col := pal.TextTertiary
					if active || btn.Hovered() {
						col = pal.Text
					}
					ui.Icon(c, icon).FontSize(13.5).TextColor(col)
				})
				if btn.Clicked() {
					a.setHomeViewMode(targetMode)
				}
			}

			renderBtn("home-view-grid", "网格视图", lucide.LayoutGrid(), viewMode == state.HomeViewGrid, state.HomeViewGrid)
			renderBtn("home-view-list", "列表视图", lucide.List(), viewMode == state.HomeViewList, state.HomeViewList)
		})
}

func (a *App) setHomeSortMode(mode string) {
	norm := state.NormalizeHomeSortMode(mode)
	a.homeSortMode = norm
	a.unifiedUI().lastHomeSort = norm
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeSortMode = norm
	})
}

func (a *App) setHomeViewMode(mode string) {
	norm := state.NormalizeHomeViewMode(mode)
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeViewMode = norm
	})
}

// renderHomeBatchBar renders the compact Quiet batch action strip above the gallery
// when batch management mode is active.
func (a *App) renderHomeBatchBar(c *ui.Context, pal theme.Palette, items []homeGalleryItem) {
	hs := a.homeUI()
	selectedItems := hs.selectedItems(items)
	selCount := len(selectedItems)
	allSelected := len(items) > 0 && selCount == len(items)

	selectedDocs := 0
	allDocsPinned := true
	for _, it := range selectedItems {
		if it.Kind == homeItemDoc {
			selectedDocs++
			if !it.Doc.Pinned {
				allDocsPinned = false
			}
		}
	}
	if selectedDocs == 0 {
		allDocsPinned = false
	}

	bar := ui.Row(c).Key("home-batch-bar").
		FillWidth().
		MinHeight(40).
		Padding(6, 12).
		Gap(10).
		Radius(10).
		Background(pal.BgCard).
		Border(theme.BorderHairline, pal.RingHairline).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Wrap()

	bar.Children(func() {
		// Left: count + select all toggle
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("已选 %d 项", selCount)).
				FontSize(12.5).
				FontWeight(500).
				TextColor(pal.Text).
				SingleLine()

			selAllLabel := "全选"
			if allSelected {
				selAllLabel = "取消全选"
			}
			selAllBtn := ui.ButtonBase(c.Key("home-batch-select-all")).
				Label(selAllLabel).
				Height(26).
				PaddingX(8).
				Radius(6).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer)
			if selAllBtn.Hovered() {
				selAllBtn.Background(pal.BgHover)
			}
			selAllBtn.Children(func() {
				ui.Text(c, selAllLabel).FontSize(12).FontWeight(500).TextColor(pal.TextSecondary).SingleLine()
			})
			if selAllBtn.Clicked() {
				if allSelected {
					clear(hs.selectedKeys)
				} else {
					for _, it := range items {
						hs.selectedKeys[it.Key] = true
					}
				}
			}
		})

		// Right: batch favorite, move, trash, cancel
		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			renderBatchBtn := func(key, label string, icon *ui.SVG, disabled, danger bool, onClick func()) {
				btn := ui.ButtonBase(c.Key(key)).
					Label(label).
					Height(26).
					PaddingX(9).
					Radius(7).
					Row().
					Gap(5).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer)
				if disabled {
					btn.Disabled(true).Opacity(0.4)
				} else if danger {
					if btn.Hovered() {
						btn.Background(pal.DangerSoft)
					}
				} else if btn.Hovered() {
					btn.Background(pal.BgHover)
				}
				btn.Children(func() {
					fg := pal.TextSecondary
					if danger {
						fg = pal.Danger
					} else if !disabled && btn.Hovered() {
						fg = pal.Text
					}
					if icon != nil {
						ui.Icon(c, icon).FontSize(12.5).TextColor(fg)
					}
					ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
				})
				if !disabled && btn.Clicked() {
					onClick()
				}
			}

			favLabel := "收藏"
			targetPin := true
			if allDocsPinned {
				favLabel = "取消收藏"
				targetPin = false
			}
			renderBatchBtn("home-batch-fav", favLabel, lucide.Star(), selectedDocs == 0, false, func() {
				a.batchSetPinned(selectedItems, targetPin)
			})

			renderBatchBtn("home-batch-move", "移动到目录", lucide.FolderInput(), selCount == 0, false, func() {
				hs.batchMoveModalOpen = true
				a.st.Invalidate()
			})

			renderBatchBtn("home-batch-trash", "移入回收站", lucide.Trash2(), selCount == 0, true, func() {
				a.batchDeleteSelectedToTrash(selectedItems)
			})

			ui.Box(c).Size(theme.BorderHairline, 14).MarginX(2).Background(pal.DividerHairline)

			renderBatchBtn("home-batch-cancel", "取消", nil, false, false, func() {
				hs.exitBatchMode()
			})
		})
	})
}

func (hs *homeUIState) selectedItems(items []homeGalleryItem) []homeGalleryItem {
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

func (a *App) renderHomeEmptyState(c *ui.Context, pal theme.Palette, tab homeTabMode, curFolder *string) {
	if tab == homeTabFavorites {
		display.Empty(c.Key("home-empty-fav"), display.EmptyProps{
			Icon:        lucide.Star(),
			Title:       "暂无收藏文档",
			Description: "悬停卡片点击右上角「…」，可将常用笔记或白板加入收藏。",
		})
		return
	}

	display.Empty(c.Key("home-empty"), display.EmptyProps{
		Icon:        lucide.FileText(),
		Title:       "还没有文档",
		Description: "按 ⌘N 新建笔记，或点击顶栏「+」创建笔记、白板与目录。",
		Action: func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if action.Button(c.Key("home-empty-new-note"), "新建笔记", action.ButtonProps{
					Variant: action.Default,
					Size:    lobetheme.Small,
				}).Clicked() {
					a.createNoteInFolderAndOpen(curFolder)
				}
				if action.Button(c.Key("home-empty-new-wb"), "新建白板", action.ButtonProps{
					Variant: action.Default,
					Size:    lobetheme.Small,
				}).Clicked() {
					a.createWhiteboardInFolderAndOpen(curFolder)
				}
			})
		},
	})
}

// --- Home Single & Batch Operations with Quiet Capsule Toasts ---

func (a *App) homeDeleteDocToTrash(doc state.DocItem) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(doc.ID) == "" {
		return
	}
	if doc.Kind == state.DocKindWhiteboard {
		if a.wbHandle != nil {
			_ = a.wbHandle.FlushSave()
		}
		if _, err := ops.DeleteWhiteboard(context.Background(), doc.ID, false); err != nil {
			a.pushToast(feedback.ToastProps{Title: "删除白板失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
	} else {
		if a.activeNoteID == doc.ID {
			a.flushActiveNote()
		}
		if _, err := ops.DeleteNote(context.Background(), doc.ID, false); err != nil {
			a.pushToast(feedback.ToastProps{Title: "删除笔记失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
	}
	_ = a.st.Refresh(context.Background())
	a.quietToasts.Success("删除成功")
}

func (a *App) homeDeleteFolderToTrash(folderID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(folderID) == "" {
		return
	}
	if _, err := ops.DeleteFolder(context.Background(), folderID, false); err != nil {
		a.pushToast(feedback.ToastProps{Title: "删除目录失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	if cur := a.st.History().Current(); cur.Kind == state.NavFolder && cur.ID == folderID {
		a.NavigateTo(state.NavTarget{Kind: state.NavHome})
	}
	a.quietToasts.Success("删除成功")
}

func (a *App) batchSetPinned(selected []homeGalleryItem, pin bool) {
	ops := a.st.NoteOps()
	if ops == nil || len(selected) == 0 {
		return
	}
	ctx := context.Background()
	next := model.FlexBool(pin)
	updated := 0
	for _, it := range selected {
		if it.Kind != homeItemDoc {
			continue
		}
		if it.Doc.Kind == state.DocKindWhiteboard {
			if _, err := ops.UpdateWhiteboard(ctx, it.Doc.ID, noteops.UpdateWhiteboardInput{Pinned: &next}); err == nil {
				updated++
			}
		} else {
			if _, err := ops.UpdateNote(ctx, it.Doc.ID, noteops.UpdateNoteInput{Pinned: &next}); err == nil {
				updated++
			}
		}
	}
	if updated > 0 {
		_ = a.st.Refresh(ctx)
		if pin {
			a.quietToasts.Success(fmt.Sprintf("已收藏 %d 项", updated))
		} else {
			a.quietToasts.Info(fmt.Sprintf("已取消收藏 %d 项", updated))
		}
	}
}

func (a *App) batchMoveSelectedToFolder(selected []homeGalleryItem, destFolderID *string) {
	ops := a.st.NoteOps()
	if ops == nil || len(selected) == 0 {
		return
	}
	ctx := context.Background()
	moved := 0
	for _, it := range selected {
		switch it.Kind {
		case homeItemFolder:
			if destFolderID != nil && *destFolderID == it.Folder.Info.ID {
				continue
			}
			if _, err := ops.UpdateFolder(ctx, it.Folder.Info.ID, noteops.UpdateFolderInput{
				ParentID:    destFolderID,
				SetParent:   true,
				HasParentID: true,
			}); err == nil {
				moved++
			}
		case homeItemDoc:
			if it.Doc.Kind == state.DocKindWhiteboard {
				if _, err := ops.UpdateWhiteboard(ctx, it.Doc.ID, noteops.UpdateWhiteboardInput{
					FolderID:    destFolderID,
					HasFolderID: true,
				}); err == nil {
					moved++
				}
			} else {
				if _, err := ops.UpdateNote(ctx, it.Doc.ID, noteops.UpdateNoteInput{
					FolderID:      destFolderID,
					DatabaseID:    nil,
					SetPlacement:  true,
					HasFolderID:   true,
					HasDatabaseID: true,
				}); err == nil {
					moved++
				}
			}
		}
	}
	hs := a.homeUI()
	clear(hs.selectedKeys)
	hs.batchMoveModalOpen = false
	if moved > 0 {
		if destFolderID != nil && *destFolderID != "" {
			a.folderOpen[*destFolderID] = true
		}
		_ = a.st.Refresh(ctx)
		a.quietToasts.Success(fmt.Sprintf("已移动 %d 项", moved))
	}
}

func (a *App) batchDeleteSelectedToTrash(selected []homeGalleryItem) {
	ops := a.st.NoteOps()
	if ops == nil || len(selected) == 0 {
		return
	}
	ctx := context.Background()
	deleted := 0
	for _, it := range selected {
		switch it.Kind {
		case homeItemFolder:
			if _, err := ops.DeleteFolder(ctx, it.Folder.Info.ID, false); err == nil {
				deleted++
			}
		case homeItemDoc:
			if it.Doc.Kind == state.DocKindWhiteboard {
				if _, err := ops.DeleteWhiteboard(ctx, it.Doc.ID, false); err == nil {
					deleted++
				}
			} else {
				if a.activeNoteID == it.Doc.ID {
					a.flushActiveNote()
				}
				if _, err := ops.DeleteNote(ctx, it.Doc.ID, false); err == nil {
					deleted++
				}
			}
		}
	}
	hs := a.homeUI()
	clear(hs.selectedKeys)
	hs.batchMode = false
	if deleted > 0 {
		_ = a.st.Refresh(ctx)
		a.quietToasts.Success("删除成功")
	}
}

// --- Home Quick Rename & Batch Move Modals ---

func (a *App) openHomeRenameModal(kind, targetID, currentName string) {
	hs := a.homeUI()
	hs.renameKind = kind
	hs.renameTargetID = targetID
	hs.renameInput = currentName
	hs.renameFocusOnce = true
	hs.renameModalOpen = true
	a.st.Invalidate()
}

func (a *App) commitHomeRename() {
	hs := a.homeUI()
	kind := hs.renameKind
	id := strings.TrimSpace(hs.renameTargetID)
	name := strings.TrimSpace(hs.renameInput)
	hs.renameModalOpen = false
	hs.renameTargetID = ""
	hs.renameInput = ""
	hs.renameFocusOnce = false
	if id == "" || name == "" {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	ctx := context.Background()
	switch kind {
	case "folder":
		if _, err := ops.UpdateFolder(ctx, id, noteops.UpdateFolderInput{Name: &name}); err != nil {
			a.pushToast(feedback.ToastProps{Title: "重命名目录失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
	case "wb":
		if _, err := ops.UpdateWhiteboard(ctx, id, noteops.UpdateWhiteboardInput{Title: &name}); err != nil {
			a.pushToast(feedback.ToastProps{Title: "重命名白板失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		if a.wbID == id {
			a.wbTitle = name
		}
	case "note":
		if _, err := ops.UpdateNote(ctx, id, noteops.UpdateNoteInput{Title: &name}); err != nil {
			a.pushToast(feedback.ToastProps{Title: "重命名笔记失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		if a.activeNoteID == id {
			a.noteTitle = name
		}
	default:
		return
	}
	_ = a.st.Refresh(ctx)
	a.quietToasts.Success("已重命名")
}

func (a *App) renderHomeRenameModal(c *ui.Context, pal theme.Palette) {
	hs := a.homeUI()
	if !hs.renameModalOpen {
		return
	}
	modalTitle := "重命名"
	switch hs.renameKind {
	case "folder":
		modalTitle = "重命名目录"
	case "wb":
		modalTitle = "重命名白板"
	case "note":
		modalTitle = "重命名笔记"
	}

	ok := feedback.Modal(c.Key("home-rename-modal"), &hs.renameModalOpen, feedback.ModalProps{
		Title:      modalTitle,
		Width:      400,
		OkText:     "确定",
		CancelText: "取消",
	}, func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			inp := ui.TextInputBase(c.Key("home-rename-input"), &hs.renameInput).
				FillWidth().
				Height(34).
				PaddingX(10).
				Radius(theme.RadiusPill).
				Background(pal.BgSubtle).
				Border(theme.BorderHairline, pal.BorderStrong).
				FontSize(13.5).
				TextColor(pal.Text).
				FocusRing(false)
			if hs.renameFocusOnce {
				inp.Focus()
				hs.renameFocusOnce = false
			}
			if inp.Submitted() && strings.TrimSpace(hs.renameInput) != "" {
				a.commitHomeRename()
			}
		})
	})
	if ok && strings.TrimSpace(hs.renameInput) != "" {
		a.commitHomeRename()
	}
}

func (a *App) renderHomeBatchMoveModal(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	visibleItems []homeGalleryItem,
) {
	hs := a.homeUI()
	if !hs.batchMoveModalOpen {
		return
	}
	selected := hs.selectedItems(visibleItems)
	if len(selected) == 0 {
		hs.batchMoveModalOpen = false
		return
	}

	// Exclude selected folders and their descendants from valid move destinations.
	blockedFolders := make(map[string]bool)
	for _, it := range selected {
		if it.Kind == homeItemFolder && it.Folder != nil {
			markFolderSubtree(it.Folder, blockedFolders)
		}
	}

	feedback.Modal(c.Key("home-batch-move-modal"), &hs.batchMoveModalOpen, feedback.ModalProps{
		Title:    fmt.Sprintf("移动 %d 项到目录", len(selected)),
		Width:    400,
		NoFooter: true,
	}, func() {
		ui.Scroll(c).FillWidth().MaxHeight(340).Children(func() {
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				renderOption := func(key string, icon *ui.SVG, label string, onClick func()) {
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
					if row.Hovered() {
						row.Background(pal.BgHover)
					}
					row.Children(func() {
						ui.Icon(c, icon).FontSize(14).TextColor(pal.TextSecondary)
						ui.Text(c, label).FontSize(13).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()
					})
					if row.Clicked() {
						onClick()
					}
				}

				renderOption("batch-move-root", lucide.House(), "我的文档（根目录）", func() {
					a.batchMoveSelectedToFolder(selected, nil)
				})

				for _, f := range snap.Folders {
					if f.DeletedAt != nil || blockedFolders[f.ID] {
						continue
					}
					fid := f.ID
					label := strings.TrimSpace(f.Path)
					if label == "" {
						label = f.Name
					}
					renderOption("batch-move-f-"+fid, lucide.Folder(), label, func() {
						id := fid
						a.batchMoveSelectedToFolder(selected, &id)
					})
				}
			})
		})
	})
}

func markFolderSubtree(node *folderTreeNode, blocked map[string]bool) {
	if node == nil {
		return
	}
	blocked[node.Info.ID] = true
	for _, ch := range node.Children {
		markFolderSubtree(ch, blocked)
	}
}
