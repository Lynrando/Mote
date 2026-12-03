package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	homePreviewCacheCap     = 1024
	homePreviewConcurrency  = 4
	homePreviewMaxBlocks    = 10
	homeGridGap           = float32(20)
	homeListRowH          = float32(40)
	homeGridVirtThreshold = 16
	homeListVirtThreshold = 24
)

type homeTabMode uint8

const (
	homeTabAll homeTabMode = iota
	homeTabFavorites
)

type homeSortDir uint8

const (
	sortDirDesc homeSortDir = iota
	sortDirAsc
)

func defaultSortDirFor(mode string) homeSortDir {
	if state.NormalizeHomeSortMode(mode) == state.SortModeTitle {
		return sortDirAsc
	}
	return sortDirDesc
}

type homeItemKind uint8

const (
	homeItemFolder homeItemKind = iota
	homeItemCollection
	homeItemDoc
)

type homeGalleryItem struct {
	Kind       homeItemKind
	Key        string // "folder:<id>" | "col:<id>" | "note:<id>" | "wb:<id>"
	Folder     *folderTreeNode
	Collection model.Database
	Doc        state.DocItem
	Title      string
	CreatedAt  int64
	UpdatedAt  int64
}

// --- Miniature Note Preview AST (TipTap ContentJSON -> Mote Card Blocks) ---

type miniBlockKind uint8

const (
	miniHeading miniBlockKind = iota
	miniParagraph
	miniBullet
	miniTask
	miniQuote
	miniCallout
	miniCode
	miniTable
	miniImage
	miniDivider
	miniMath
	miniWhiteboard
)

type miniBlock struct {
	Kind       miniBlockKind
	Level      int
	Text       string
	Variant    string
	Checked    bool
	BlobHash   string
	TableRows  int
	TableCols  int
	TableCells [][]string
}

type notePreviewEntry struct {
	UpdatedAt     int64
	CoverBlobHash string
	Blocks        []miniBlock
}

type wbThumbEntry struct {
	UpdatedAt int64
	RawSVG    string
}

// homeViewState stores all view-local Home / Folder gallery state per *App via sync.Map
// so app.go remains untouched with zero cross-frame ui.Element references.
type homeViewState struct {
	tab            homeTabMode
	sortDir        homeSortDir
	sortDirInited  bool
	lastSortMode   string
	lastContextKey string
	tagsQuery      string
	showAllBrowse  bool

	sortMenuOpen bool
	sortMenuRect ui.Rect

	batchMode            bool
	selectedKeys         map[string]bool
	batchMoveOpen        bool
	batchMoveQuery       string
	batchMoveSelectedIdx int
	batchMoveScrollToSel bool
	batchMoveFocus       bool

	cardMenuOpen   bool
	cardMenuKey    string
	cardMenuKind   homeItemKind
	cardMenuFolder noteops.FolderInfo
	cardMenuDoc    state.DocItem
	cardMenuRect   ui.Rect

	tagMenuOpen    bool
	tagMenuName    string
	tagMenuRect    ui.Rect
	renamingTag    string
	renameTagDraft string
	renameTagFocus bool

	hoveredCardKey string
	hoveredRowKey  string

	folderSprings map[string]*folderSpringFx

	previewMu      sync.Mutex
	previewCache   map[string]*notePreviewEntry
	previewLRU     []string
	previewLoading map[string]int64
	previewSem     chan struct{}

	scroll ui.ScrollState

	wbSceneMu      sync.Mutex
	wbThumbRaw     map[string]wbThumbEntry
	wbThumbLoading map[string]int64

	// Version-keyed cache for built Home/Folder/Tag mixed gallery items.
	cachedItemsVer     uint64
	cachedItemsCtxKey  string
	cachedItemsTab     homeTabMode
	cachedItemsSort    string
	cachedItemsSortDir homeSortDir
	cachedItemsManLen  int
	cachedItems        []homeGalleryItem
}

var homeViewStates sync.Map // *App -> *homeViewState

func (a *App) homeState() *homeViewState {
	if v, ok := homeViewStates.Load(a); ok {
		return v.(*homeViewState)
	}
	hs := &homeViewState{
		tab:            homeTabAll,
		sortDir:        sortDirDesc,
		selectedKeys:   make(map[string]bool),
		folderSprings:  make(map[string]*folderSpringFx),
		previewCache:   make(map[string]*notePreviewEntry, homePreviewCacheCap),
		previewLoading: make(map[string]int64),
		previewSem:     make(chan struct{}, homePreviewConcurrency),
		wbThumbRaw:     make(map[string]wbThumbEntry),
		wbThumbLoading: make(map[string]int64),
	}
	actual, _ := homeViewStates.LoadOrStore(a, hs)
	return actual.(*homeViewState)
}

func (hs *homeViewState) folderFx(id string) *folderSpringFx {
	if hs.folderSprings == nil {
		hs.folderSprings = make(map[string]*folderSpringFx)
	}
	fx, ok := hs.folderSprings[id]
	if !ok {
		fx = newFolderSpringFx()
		hs.folderSprings[id] = fx
	}
	return fx
}

func (hs *homeViewState) toggleSelected(key string) {
	if hs.selectedKeys == nil {
		hs.selectedKeys = make(map[string]bool)
	}
	if hs.selectedKeys[key] {
		delete(hs.selectedKeys, key)
	} else {
		hs.selectedKeys[key] = true
	}
}

func (hs *homeViewState) exitBatchMode() {
	hs.batchMode = false
	hs.batchMoveOpen = false
	clear(hs.selectedKeys)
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

// --- Main Home / Folder Entry Point ---

// renderHomeView renders Mote's 1:1 Mote Home / Folder gallery, spring pocket folders,
// 5:6 miniature document & whiteboard cards, Finder-style list view, and floating batch toolbar.
func (a *App) renderHomeView(c *ui.Context) {
	snap := a.st.Snapshot()
	prefs := a.st.Prefs()
	target := a.CurrentTarget()
	hs := a.homeState()

	sortMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)
	if !hs.sortDirInited || hs.lastSortMode != sortMode {
		hs.sortDir = defaultSortDirFor(sortMode)
		hs.lastSortMode = sortMode
		hs.sortDirInited = true
	}
	viewMode := state.NormalizeHomeViewMode(prefs.HomeViewMode)

	contextKey := string(target.Kind) + ":" + target.ID
	if hs.lastContextKey != contextKey {
		hs.lastContextKey = contextKey
		hs.tab = homeTabAll
		hs.exitBatchMode()
		hs.closeMenus()
		hs.hoveredCardKey = ""
		hs.hoveredRowKey = ""
		if target.Kind != state.NavTags {
			hs.tagsQuery = ""
		}
	}

	if target.Kind == state.NavTags {
		a.renderTagsIndexView(c, snap, hs)
		return
	}

	if target.Kind == state.NavHome || target.Kind == state.NavWhiteboards {
		if homeNote, ok := a.validHomeNote(snap, prefs); ok && !hs.showAllBrowse {
			a.renderPinnedHomeNoteView(c, snap, prefs, hs, homeNote)
			return
		}
	}

	idx := a.workspaceIdx(snap)
	tree := idx.tree
	allDocs := idx.unifiedDocs

	var (
		isFolderView bool
		isTagView    bool
		activeTag    string
		folderTitle  string
		folderCount  int
		folderMiss   bool
		subFolders   []*folderTreeNode
		filterOpts   state.DocFilterOptions
		curFolder    *string
	)

	if target.Kind == state.NavTag && strings.TrimSpace(target.ID) != "" {
		isTagView = true
		activeTag = strings.TrimSpace(strings.TrimLeft(target.ID, "#"))
		filterOpts.Tag = activeTag
	} else if target.Kind == state.NavFolder && strings.TrimSpace(target.ID) != "" {
		isFolderView = true
		if node, ok := tree.ByID[target.ID]; ok {
			folderTitle = node.Info.Name
			folderCount = idx.folderCounts[node.Info.ID]
			subFolders = node.Children
			filterOpts.FolderID = node.Info.ID
			fid := node.Info.ID
			curFolder = &fid
		} else {
			folderTitle = "Folder not found"
			folderMiss = true
		}
	} else {
		if hs.tab == homeTabFavorites {
			filterOpts.FavoritesOnly = true
		} else {
			subFolders = tree.RootFolders
			filterOpts.RootOnly = true
		}
	}

	var items []homeGalleryItem
	canUseCache := snap.Version > 0 && !folderMiss &&
		hs.cachedItemsVer == snap.Version &&
		hs.cachedItemsCtxKey == contextKey &&
		hs.cachedItemsTab == hs.tab &&
		hs.cachedItemsSort == sortMode &&
		hs.cachedItemsSortDir == hs.sortDir &&
		hs.cachedItemsManLen == len(prefs.ManualOrder) &&
		sortMode != state.SortModeManual
	if canUseCache {
		items = hs.cachedItems
	} else {
		var docs []state.DocItem
		if !folderMiss {
			sourceDocs := allDocs
			if isTagView {
				sourceDocs = state.BuildAllActiveNoteDocs(snap)
			}
			docs = state.FilterUnifiedDocs(sourceDocs, filterOpts)
		}

		var colsList []model.Database
		if !folderMiss && !isTagView && (isFolderView || hs.tab == homeTabAll) {
			for _, db := range snap.Databases {
				if db.DeletedAt != nil {
					continue
				}
				fid := ""
				if db.FolderID != nil {
					fid = strings.TrimSpace(*db.FolderID)
				}
				if isFolderView {
					if curFolder != nil && fid == *curFolder {
						colsList = append(colsList, db)
					}
				} else if fid == "" {
					colsList = append(colsList, db)
				}
			}
		}

		items = buildHomeMixedItems(subFolders, colsList, docs, sortMode, hs.sortDir, prefs.ManualOrder)
		if snap.Version > 0 && !folderMiss {
			hs.cachedItemsVer = snap.Version
			hs.cachedItemsCtxKey = contextKey
			hs.cachedItemsTab = hs.tab
			hs.cachedItemsSort = sortMode
			hs.cachedItemsSortDir = hs.sortDir
			hs.cachedItemsManLen = len(prefs.ManualOrder)
			hs.cachedItems = items
		}
	}

	// Prune batch selections that disappeared due to deletes or folder switches.
	if len(hs.selectedKeys) > 0 {
		present := make(map[string]struct{}, len(items))
		for _, it := range items {
			present[it.Key] = struct{}{}
		}
		for k := range hs.selectedKeys {
			if _, ok := present[k]; !ok {
				delete(hs.selectedKeys, k)
			}
		}
	}

	cols, cardW, cardH := a.computeHomeGridMetrics(c, prefs)
	selectedList := hs.selectedItems(items)
	// Always keep the floating Select toolbar visible while batch mode is active
	// (even at 0 selected) so "Deselect all" never traps the user without Cancel.
	showBatchBar := hs.batchMode

	// Root relative frame so the floating bottom batch toolbar pins cleanly over the gallery.
	ui.Box(c).Key("mote-home-root").Fill().Children(func() {
		sc := ui.Scroll(c).Key("calm-home-scroll").TrackScroll(&hs.scroll).Fill()
		design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
		sc.Children(func() {
			bottomPad := float32(48)
			if showBatchBar {
				bottomPad = 92
			}
			ui.Column(c).Key("calm-home-outer").
				FillWidth().
				AlignItems(ui.Center).
				Padding(12, 32, bottomPad, 32).
				Children(func() {
					ui.Column(c).Key("calm-home-inner").
						FillWidth().
						MaxWidth(1120).
						Gap(20).
						Children(func() {
							// 1. Clean Mote Top Action Row (no hero banner, no dashed card)
							a.renderHomeActionRow(c, isFolderView, isTagView, activeTag, folderTitle, folderCount, sortMode, viewMode, len(items))

							// 2. Folder missing / Empty state / Unified Grid or Finder-style List
							if folderMiss {
								a.renderHomeFolderMissingState(c)
								return
							}
							if len(items) == 0 {
								a.renderHomeEmptyState(c, isFolderView, isTagView, activeTag, hs.tab, curFolder)
								return
							}
							if viewMode == state.HomeViewList {
								ui.Box(c).Key(fmt.Sprintf("home-stage:list:%d:%s", hs.tab, activeTag)).
									FillWidth().
									Transition(design.WithMotion(c, design.TransitionRouteFade())).
									Children(func() {
										a.renderHomeListView(c, snap, items, sortMode)
									})
							} else {
								ui.Box(c).Key(fmt.Sprintf("home-stage:grid:%d:%s", hs.tab, activeTag)).
									FillWidth().
									Transition(design.WithMotion(c, design.TransitionRouteFade())).
									Children(func() {
										a.renderHomeMixedGrid(c, snap, items, cols, cardW, cardH)
									})
							}
						})
				})
		})

		// 3. Centered bottom floating Batch Action design.Toolbar (always-mounted wrapper so Enter & Exit play cleanly)
		ui.Row(c).Key("home-batch-float-wrap").
			Absolute().
			Left(0).
			Right(0).
			Bottom(20).
			ZIndex(20).
			Justify(ui.Center).
			PassThrough().
			Children(func() {
				if showBatchBar {
					a.renderHomeBatchToolbar(c, items, selectedList)
				}
			})
	})

	// 4. Floating design.Popover menus & Batch Move design.Dialog
	a.renderHomeSortMenuOverlay(c, sortMode)
	a.renderHomeCardMenuOverlay(c)
	a.renderHomeBatchMoveDialog(c, snap, items)
}

func (a *App) computeHomeGridMetrics(c *ui.Context, prefs state.UIPrefs) (cols int, cardW, cardH float32) {
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 1280
	}
	availW := winW
	if !prefs.SidebarCollapsed && !a.focusMode {
		availW -= a.sidebarWidth
	}
	contentW := availW - 64 // 32pt left + 32pt right horizontal padding
	if contentW > 1120 {
		contentW = 1120
	}
	if contentW < 220 {
		contentW = 220
	}

	switch {
	case contentW >= 820:
		cols = 4
	case contentW >= 580:
		cols = 3
	case contentW >= 360:
		cols = 2
	default:
		cols = 1
	}

	cardW = (contentW - float32(cols-1)*homeGridGap) / float32(cols)
	if cardW < 150 {
		cardW = 150
	}
	// Exact 5:6 card footprint shared identically by Pocket Folders, Notes, and Whiteboards.
	cardH = cardW * 6.0 / 5.0
	return cols, cardW, cardH
}

func buildHomeMixedItems(
	folders []*folderTreeNode,
	collections []model.Database,
	docs []state.DocItem,
	sortMode string,
	dir homeSortDir,
	manualOrder []string,
) []homeGalleryItem {
	normSort := state.NormalizeHomeSortMode(sortMode)

	items := make([]homeGalleryItem, 0, len(folders)+len(collections)+len(docs))
	for _, fn := range folders {
		items = append(items, homeGalleryItem{
			Kind:      homeItemFolder,
			Key:       state.FolderManualOrderKey(fn.Info.ID),
			Folder:    fn,
			Title:     fn.Info.Name,
			CreatedAt: fn.Info.CreatedAt,
			UpdatedAt: fn.Info.UpdatedAt,
		})
	}
	for _, db := range collections {
		title := strings.TrimSpace(db.Name)
		if title == "" {
			title = "Untitled"
		}
		items = append(items, homeGalleryItem{
			Kind:       homeItemCollection,
			Key:        "col:" + db.ID,
			Collection: db,
			Title:      title,
			CreatedAt:  db.CreatedAt,
			UpdatedAt:  db.UpdatedAt,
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

	if normSort == state.SortModeManual {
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
		sort.SliceStable(items, func(i, j int) bool {
			ai, aj := items[i], items[j]
			pi, oki := orderIdx[ai.Key]
			pj, okj := orderIdx[aj.Key]
			if oki && okj && pi != pj {
				return pi < pj
			}
			if oki != okj {
				return oki
			}
			// Unordered items keep folders first (by SortOrder), then pinned docs, then newest updated.
			if ai.Kind != aj.Kind {
				return ai.Kind == homeItemFolder
			}
			if ai.Kind == homeItemFolder && aj.Kind == homeItemFolder {
				if ai.Folder.Info.SortOrder != aj.Folder.Info.SortOrder {
					return ai.Folder.Info.SortOrder < aj.Folder.Info.SortOrder
				}
				return strings.ToLower(ai.Title) < strings.ToLower(aj.Title)
			}
			if ai.Doc.Pinned != aj.Doc.Pinned {
				return ai.Doc.Pinned
			}
			if ai.UpdatedAt != aj.UpdatedAt {
				return ai.UpdatedAt > aj.UpdatedAt
			}
			return ai.Key < aj.Key
		})
		return items
	}

	cmpOrdered := func(less bool, equal bool) (decided bool, result bool) {
		if equal {
			return false, false
		}
		if dir == sortDirAsc {
			return true, less
		}
		return true, !less
	}

	sort.SliceStable(items, func(i, j int) bool {
		ai, aj := items[i], items[j]
		// Keep folders cleanly grouped before documents on automatic sorts for Calm Finder scanning.
		if ai.Kind != aj.Kind {
			return ai.Kind == homeItemFolder
		}
		switch normSort {
		case state.SortModeTitle:
			ti, tj := strings.ToLower(ai.Title), strings.ToLower(aj.Title)
			if ok, res := cmpOrdered(ti < tj, ti == tj); ok {
				return res
			}
		case state.SortModeCreated:
			if ok, res := cmpOrdered(ai.CreatedAt < aj.CreatedAt, ai.CreatedAt == aj.CreatedAt); ok {
				return res
			}
		default: // SortModeUpdated
			if ok, res := cmpOrdered(ai.UpdatedAt < aj.UpdatedAt, ai.UpdatedAt == aj.UpdatedAt); ok {
				return res
			}
		}
		if ai.UpdatedAt != aj.UpdatedAt {
			return ai.UpdatedAt > aj.UpdatedAt
		}
		return ai.Key < aj.Key
	})

	return items
}

// --- 1. Mote Top Action Row ---

func (a *App) renderHomeActionRow(
	c *ui.Context,
	isFolderView bool,
	isTagView bool,
	activeTag string,
	folderTitle string,
	folderCount int,
	sortMode string,
	viewMode string,
	itemCount int,
) {
	hs := a.homeState()

	ui.Row(c).Key("home-action-row").
		FillWidth().
		MinHeight(design.G.SegH).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(12).
		Wrap().
		Children(func() {
			// Left cluster: auto-width design.Segmented ("All" | "Favorites") on Home,
			// #tag heading + count on NavTag, or folder title + muted sub-count on RouteFolder.
			ui.Row(c).Key("home-action-left").AlignItems(ui.Center).Gap(10).Children(func() {
				if isTagView {
					ui.Row(c).Label("#"+activeTag).Gap(6).AlignItems(ui.Center).Children(func() {
						_, _, tagDot := a.resolveTagColors(a.st.Snapshot(), activeTag)
						design.Icon(c, "hash", 17, tagDot)
						ui.Text(c, truncateRunes(activeTag, 32)).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(20).
							FontWeight(600).
							FixedLineHeight(26).
							TextColor(design.ColorForeground())
					})
					ui.Text(c, formatItemCount(itemCount)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FixedLineHeight(design.TextXSLine).
						TextColor(design.ColorMutedForeground())
					design.GhostButton("home-tag-all-tags").
						Size(design.ButtonXs).
						Icon("hash").
						Label("All tags").
						Tooltip("Browse all tags").
						OnClick(func() { a.OpenTags() }).
						Render(c)
					design.GhostButton("home-tag-clear").
						Size(design.ButtonXs).
						Icon("x").
						Label("All notes").
						Tooltip("Clear tag filter").
						OnClick(func() { a.OpenHome() }).
						Render(c)
					design.GhostButton("home-tag-delete").
						Size(design.ButtonXs).
						Icon("trash-2").
						Label("Delete tag").
						Tooltip("Delete #" + activeTag + " from all notes").
						OnClick(func() { a.deleteWorkspaceTagWithUndo(activeTag) }).
						Render(c)
				} else if isFolderView {
					ui.Text(c, truncateRunes(folderTitle, 32)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(20).
						FontWeight(600).
						FixedLineHeight(26).
						TextColor(design.ColorForeground())
					ui.Text(c, formatItemCount(folderCount)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FixedLineHeight(design.TextXSLine).
						TextColor(design.ColorMutedForeground())
				} else if theme.IsMinimalSurface() {
					// Crafted Minimal: bare editorial underline tabs (zero segmented pill chrome).
					renderMinimalTab := func(id, label string, targetTab homeTabMode) {
						active := hs.tab == targetTab
						btn := ui.ButtonBase(c.Key(id)).
							Label(label).
							Height(32).
							Padding(0, 2).
							Column().
							Justify(ui.SpaceBetween).
							AlignItems(ui.Stretch).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								if hs.tab != targetTab {
									hs.tab = targetTab
									hs.exitBatchMode()
									hs.closeMenus()
								}
							})
						fg := design.ColorMutedForeground()
						weight := 400
						if active {
							fg = design.ColorForeground()
							weight = 600
						} else if btn.Hovered() {
							fg = design.ColorForeground()
						}
						btn.Children(func() {
							ui.Box(c).Height(2)
							ui.Text(c, label).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								FontWeight(weight).
								TextColor(fg)
							ui.Box(c).FillWidth().Height(2).Children(func() {
								if active {
									ui.Box(c).Key("home-min-tab-bar").
										Fill().
										Radius(1).
										PassThrough().
										Background(design.ColorForeground()).
										Transition(design.WithMotion(c, design.TransitionMatchedIndicator("home-min-tabs")))
								}
							})
						})
					}
					ui.Row(c).Key("home-tab-minimal").Gap(18).AlignItems(ui.Center).Children(func() {
						renderMinimalTab("home-tab-all", "All", homeTabAll)
						renderMinimalTab("home-tab-fav", "Favorites", homeTabFavorites)
					})
				} else {
					// Apple Glass: floating frosted white pill segmented bar (g-pill concentric-pill-bar).
					tabBar := ui.Row(c).Key("home-tab-seg").
						Padding(3).
						Gap(2).
						Radius(design.RadiusPill).
						Background(design.ColorSurfaceGlassPill()).
						Border(0.5, design.ColorCardBorder()).
						AlignItems(ui.Center)
					design.ApplyShadows(tabBar, design.ShadowGlassPill())
					renderGlassTab := func(id, label string, targetTab homeTabMode) {
						active := hs.tab == targetTab
						btn := ui.ButtonBase(c.Key(id)).
							Label(label).
							Height(26).
							Padding(0, 14).
							Radius(design.RadiusPill).
							Row().Center().
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								if hs.tab != targetTab {
									hs.tab = targetTab
									hs.exitBatchMode()
									hs.closeMenus()
								}
							})
						fg := design.ColorMutedForeground()
						weight := 500
						if active {
							fg = design.ColorForeground()
						} else {
							btn.ZIndex(1)
							if btn.Hovered() {
								fg = design.ColorForeground()
							}
						}
						btn.Children(func() {
							if active {
								pill := ui.Box(c).Key("home-glass-tab-pill").
									Absolute().Top(0).Right(0).Bottom(0).Left(0).
									ZIndex(-1).
									PassThrough().
									Radius(design.RadiusPill).
									Background(design.ColorSidebarActivePill()).
									Transition(design.WithMotion(c, design.TransitionMatchedIndicator("home-glass-tabs")))
								if !theme.Dark() {
									design.ApplyShadows(pill, design.ShadowXs())
								}
							}
							ui.Text(c, label).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(weight).
								TextColor(fg)
						})
					}
					tabBar.Children(func() {
						renderGlassTab("home-tab-all", "All", homeTabAll)
						renderGlassTab("home-tab-fav", "Favorites", homeTabFavorites)
					})
				}
			})

			// Right cluster: Sort pill + Select toggle + Grid/List toggle.
			isGlass := theme.IsGlassSurface()
			ui.Row(c).Key("home-action-right").AlignItems(ui.Center).Gap(8).Children(func() {
				batchR := design.SurfaceRadiusControl()
				batchBg := design.ColorSurfaceSubtle()
				if isGlass {
					batchR = design.RadiusPill
					batchBg = design.ColorSurfaceGlassPill()
				}

				sortIcon := "sort-down"
				if hs.sortDir == sortDirAsc {
					sortIcon = "sort-up"
				}
				sortLabel := homeSortButtonLabel(sortMode)
				var sortPill ui.Element
				sortPill = ui.ButtonBase(c.Key("home-sort-btn")).
					Label("Sort").
					Tooltip("Sort by "+sortLabel).
					Height(32).
					MinWidth(118).
					Padding(0, 10, 0, 10).
					Radius(batchR).
					Row().
					Gap(5).
					Justify(ui.SpaceBetween).
					AlignItems(ui.Center).
					Background(batchBg).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() {
						wasOpen := hs.sortMenuOpen
						a.closeAllMenus()
						hs.closeMenus()
						if !wasOpen {
							hs.sortMenuRect = sortPill.Bounds()
							hs.sortMenuOpen = true
						}
					})
				if isGlass {
					sortPill.Border(0.5, design.ColorCardBorder())
					design.ApplyShadows(sortPill, design.ShadowGlassPill())
				}
				sortFg := design.ColorMutedForeground()
				if hs.sortMenuOpen || sortPill.Hovered() {
					sortFg = design.ColorForeground()
					if isGlass {
						sortPill.Background(design.ColorCard())
					} else {
						sortPill.Background(design.ColorAccent())
					}
				}
				sortPill.Children(func() {
					design.Icon(c, sortIcon, 13, sortFg)
					ui.Text(c, sortLabel).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(500).
						TextColor(sortFg)
					design.Icon(c, "chevron-down", 11, design.ColorMutedForeground())
				})

				batchWrap := ui.Row(c).Key("home-batch-wrap").
					Size(32, 32).
					Radius(batchR).
					Background(batchBg).
					Center()
				if isGlass {
					batchWrap.Border(0.5, design.ColorCardBorder())
					design.ApplyShadows(batchWrap, design.ShadowGlassPill())
				}
				batchWrap.Children(func() {
					design.GhostButton("home-batch-btn").
						Size(design.ButtonXs).
						Width(28).Height(28).Radius(batchR).
						Icon("square-check").
						Selected(hs.batchMode).
						Disabled(itemCount == 0 && !hs.batchMode).
						Tooltip("Select").
						OnClick(func() {
							hs.closeMenus()
							if hs.batchMode {
								hs.exitBatchMode()
							} else {
								hs.batchMode = true
							}
						}).
						Render(c).
						Label("Select")
				})

				if isGlass {
					vBar := ui.Row(c).Key("home-view-seg").
						Padding(3).
						Gap(2).
						Radius(design.RadiusPill).
						Background(design.ColorSurfaceGlassPill()).
						Border(0.5, design.ColorCardBorder()).
						AlignItems(ui.Center)
					design.ApplyShadows(vBar, design.ShadowGlassPill())
					renderViewBtn := func(id, label, iconName, targetMode string) {
						active := viewMode == targetMode
						b := ui.ButtonBase(c.Key(id)).
							Label(label).
							Tooltip(label).
							Size(28, 26).
							Radius(design.RadiusPill).
							Center().
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() { a.setHomeViewMode(targetMode) })
						icCol := design.ColorMutedForeground()
						if active {
							icCol = design.ColorForeground()
						} else {
							b.ZIndex(1)
							if b.Hovered() {
								icCol = design.ColorForeground()
							}
						}
						b.Children(func() {
							if active {
								pill := ui.Box(c).Key("home-glass-view-pill").
									Absolute().Top(0).Right(0).Bottom(0).Left(0).
									ZIndex(-1).
									PassThrough().
									Radius(design.RadiusPill).
									Background(design.ColorSidebarActivePill()).
									Transition(design.WithMotion(c, design.TransitionMatchedIndicator("home-glass-view")))
								if !theme.Dark() {
									design.ApplyShadows(pill, design.ShadowXs())
								}
							}
							design.Icon(c, iconName, 14, icCol)
						})
					}
					vBar.Children(func() {
						renderViewBtn("home-view-grid", "Grid view", "view-grid", state.HomeViewGrid)
						renderViewBtn("home-view-list", "List view", "view-list", state.HomeViewList)
					})
				} else {
					design.NewSegmented("home-view-seg").
						Add(design.NewSegment("home-view-grid", "").
							Icon("view-grid").
							Selected(viewMode == state.HomeViewGrid).
							OnClick(func() { a.setHomeViewMode(state.HomeViewGrid) })).
						Add(design.NewSegment("home-view-list", "").
							Icon("view-list").
							Selected(viewMode == state.HomeViewList).
							OnClick(func() { a.setHomeViewMode(state.HomeViewList) })).
						Render(c)
				}
			})
		})
}

func homeSortButtonLabel(mode string) string {
	switch state.NormalizeHomeSortMode(mode) {
	case state.SortModeCreated:
		return "Date created"
	case state.SortModeTitle:
		return "Title"
	default:
		return "Last edited"
	}
}

func renderHomeFavoriteStarBadge(c *ui.Context, key string) {
	amberBg, _, starCol := design.SemanticTagColors("amber")
	ui.Row(c).Key(key).
		Label("Favorited").
		Tooltip("Favorited").
		Size(20, 18).
		Radius(design.RadiusPill).
		Background(amberBg).
		Center().
		Shrink(0).
		Children(func() {
			design.Icon(c, "star", 11, starCol)
		})
}

func (a *App) setHomeViewMode(mode string) {
	norm := state.NormalizeHomeViewMode(mode)
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeViewMode = norm
	})
}

func (a *App) setHomeSortMode(mode string, explicitDir *homeSortDir) {
	norm := state.NormalizeHomeSortMode(mode)
	hs := a.homeState()
	if explicitDir != nil {
		hs.sortDir = *explicitDir
	} else {
		hs.sortDir = defaultSortDirFor(norm)
	}
	hs.lastSortMode = norm
	hs.sortDirInited = true
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeSortMode = norm
	})
}

func (a *App) toggleHomeListColumnSort(mode string) {
	norm := state.NormalizeHomeSortMode(mode)
	hs := a.homeState()
	cur := state.NormalizeHomeSortMode(a.st.Prefs().HomeSortMode)
	if cur == norm && norm != state.SortModeManual {
		next := sortDirAsc
		if hs.sortDir == sortDirAsc {
			next = sortDirDesc
		}
		a.setHomeSortMode(norm, &next)
		return
	}
	def := defaultSortDirFor(norm)
	a.setHomeSortMode(norm, &def)
}

// --- 2. Unified Responsive Mixed Grid (Pocket Folders + 5:6 Note & Whiteboard Cards) ---

func (a *App) renderHomeMixedGrid(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	items []homeGalleryItem,
	cols int,
	cardW, cardH float32,
) {
	if cols < 1 {
		cols = 1
	}
	renderItem := func(it homeGalleryItem) {
		switch it.Kind {
		case homeItemFolder:
			a.renderFolderCard(c, snap, it.Folder, cardW, cardH)
		case homeItemCollection:
			a.renderHomeCollectionCard(c, snap, it.Collection, cardW, cardH)
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				a.renderHomeWhiteboardCard(c, it.Doc, cardW, cardH)
			} else {
				a.renderHomeNoteCard(c, it.Doc, cardW, cardH)
			}
		}
	}

	if len(items) <= homeGridVirtThreshold {
		ui.Grid(c).Key("home-mixed-grid").
			Columns(cols).
			Gap(homeGridGap).
			FillWidth().
			Children(func() {
				for _, it := range items {
					renderItem(it)
				}
			})
		return
	}

	hs := a.homeState()
	totalRows := (len(items) + cols - 1) / cols
	rowStride := cardH + homeGridGap
	if rowStride < 1 {
		rowStride = 1
	}
	_, winH := c.Size()
	if winH <= 0 {
		winH = 900
	}
	scrollY := hs.scroll.Y - 72
	if scrollY < 0 {
		scrollY = 0
	}
	firstRow := int(scrollY/rowStride) - 3
	if firstRow < 0 {
		firstRow = 0
	}
	lastRow := int((scrollY+winH)/rowStride) + 4
	if lastRow > totalRows {
		lastRow = totalRows
	}
	if firstRow > lastRow {
		firstRow = lastRow
	}

	topH := float32(firstRow) * rowStride
	botH := float32(totalRows-lastRow) * rowStride
	startIdx := firstRow * cols
	endIdx := min(len(items), lastRow*cols)

	// Wrap spacers + visible Grid inside a Gap(0) column so calm-home-inner's Gap(20)
	// never adds extra pixels between spacers and visible rows.
	ui.Column(c).Key("home-grid-virt-wrap").FillWidth().Gap(0).Children(func() {
		if topH > 0 {
			ui.Box(c).Key("home-grid-top-spacer").FillWidth().Height(topH)
		}
		if startIdx < endIdx {
			ui.Grid(c).Key("home-mixed-grid").
				Columns(cols).
				Gap(homeGridGap).
				FillWidth().
				Children(func() {
					for _, it := range items[startIdx:endIdx] {
						renderItem(it)
					}
				})
		}
		if botH > 0 {
			ui.Box(c).Key("home-grid-bot-spacer").FillWidth().Height(botH)
		}
	})
}

// --- 3A. 5:6 Live Miniature Content Preview Note Card ---

func (a *App) renderHomeNoteCard(c *ui.Context, doc state.DocItem, cardW, cardH float32) {
	hs := a.homeState()
	itemKey := doc.ManualOrderKey()
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	title := doc.DisplayTitle()

	preview := a.getOrLoadHomeNotePreview(doc.ID, doc.UpdatedAt)

	cardBg := design.ColorSurfaceCard()
	cardR := design.SurfaceRadiusCard()
	card := ui.Box(c).Key("home-note-card-"+doc.ID).
		Width(cardW).
		Height(cardH).
		Radius(cardR).
		Background(cardBg).
		Border(1, design.ColorCardBorder()).
		Clip().
		Cursor(ui.CursorPointer).
		Transition(design.WithMotion(c, design.TransitionCardHover()))

	hovered := card.Hovered()
	menuOpen := hs.cardMenuOpen && hs.cardMenuKey == itemKey
	if hovered {
		hs.hoveredCardKey = itemKey
	} else if hs.hoveredCardKey == itemKey {
		hs.hoveredCardKey = ""
	}

	design.ApplyShadows(card, design.ShadowCardRest())
	if selected {
		card.Border(1.5, design.ColorBrandAccent())
		card.Shadow(0, 0, 0, 3, design.ColorBrandAccentSoft())
	} else if hovered || menuOpen {
		// 360-degree uninterrupted hover ring with zero bottom-corner clipping.
		design.ApplyShadows(card, design.ShadowCardHover())
	}

	if !batchMode {
		card.Drag(state.DragNotePayload{
			NoteID:     doc.ID,
			Title:      title,
			FolderPath: doc.FolderPath,
			Excerpt:    doc.Excerpt,
		})
	}

	fadeBg := cardBg
	var actionClicked bool

	card.Children(func() {
		design.InRaised(func() {
			ui.Column(c).Key("home-note-page-"+doc.ID).
				Fill().
				Padding(14, 15, 8, 15).
				Gap(5).
				Clip().
				Children(func() {
					// Bold document title; steps right cleanly past checkbox in batch mode.
					titleRow := ui.Row(c).FillWidth().AlignItems(ui.Start).Shrink(0)
					if batchMode {
						titleRow.Padding(0, 0, 0, 24)
					}
					titleRow.Children(func() {
						ui.Text(c, truncateRunes(title, 36)).
							MaxLines(2).
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(13.5).
							FontWeight(600).
							FixedLineHeight(18).
							TextColor(design.ColorForeground())
					})

					// Miniature content body box: fade sits STRICTLY inside this box above the
					// dedicated footer strip so bottom rounded corners & metadata NEVER collide.
					bodyBox := ui.Column(c).Key("home-note-body-"+doc.ID).
						FillWidth().
						Grow(1).
						Shrink(1).
						MinHeight(0).
						Gap(4).
						Clip()
					bodyBox.DrawOver(func(p *ui.Painter, r ui.Rect) {
						const fadeH float32 = 22
						if r.H <= fadeH {
							return
						}
						fadeRect := ui.Rect{X: r.X, Y: r.Y + r.H - fadeH, W: r.W, H: fadeH}
						p.FillGradient(fadeRect, ui.LinearGradient{
							From:  design.Alpha(fadeBg, 0),
							To:    fadeBg,
							Angle: 180,
						}, 0)
					})
					bodyBox.Children(func() {
						coverHash := strings.TrimSpace(doc.CoverBlobHash)
						if preview != nil && strings.TrimSpace(preview.CoverBlobHash) != "" {
							coverHash = strings.TrimSpace(preview.CoverBlobHash)
						}
						blocksHaveImage := false
						if preview != nil {
							for _, b := range preview.Blocks {
								if b.Kind == miniImage {
									blocksHaveImage = true
									break
								}
							}
						}
						if coverHash != "" && !blocksHaveImage {
							a.renderMiniImageThumb(c, "note-cov-"+doc.ID, coverHash, 54)
						}

						if preview != nil && len(preview.Blocks) > 0 {
							a.renderMiniNoteBlocks(c, "note-blk-"+doc.ID, preview.Blocks, 9, false)
						} else {
							lines := splitHomeExcerptLines(doc.Excerpt, 8)
							if len(lines) == 0 {
								ui.Text(c, "Empty note").
									Font(theme.UIFamily()).
									FontSize(9).
									FixedLineHeight(13).
									TextColor(design.ColorPlaceholder())
							} else {
								for idx, ln := range lines {
									ui.Text(c, ln).Key(fmt.Sprintf("note-ex-%s-%d", doc.ID, idx)).
										MaxLines(2).
										Font(theme.UIFamily()).
										FontSize(9).
										FixedLineHeight(13.5).
										TextColor(design.ColorMutedForeground())
								}
							}
						}
					})

					// Dedicated non-overlapping footer strip: subtle clickable #tag chips (when tagged) or
					// hover timestamp (when untagged), with favorite star pinned bottom-right (0pt shift).
					ui.Row(c).Key("home-note-footer-"+doc.ID).
						FillWidth().
						Height(18).
						Shrink(0).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							if a.CurrentTarget().Kind == state.NavTag && strings.TrimSpace(doc.FolderPath) != "" {
								ui.Row(c).Key("home-note-folder-"+doc.ID).
									Gap(3).
									AlignItems(ui.Center).
									Shrink(1).
									MinWidth(0).
									Children(func() {
										design.Icon(c, "folder", 10.5, design.ColorMutedForeground())
										ui.Text(c, truncateRunes(doc.FolderPath, 24)).
											SingleLine().
											Shrink(1).
											Font(theme.UIFamily()).
											FontSize(10).
											FixedLineHeight(14).
											TextColor(design.ColorMutedForeground())
									})
							} else if len(doc.Tags) > 0 {
								a.renderCompactTagPills(c, "home-card-"+doc.ID, doc.Tags, 2, func(tg string) {
									actionClicked = true
									a.OpenTag(tg)
								})
							} else if (hovered || menuOpen) && doc.UpdatedAt > 0 {
								ui.Text(c, "Edited "+formatRelativeTime(doc.UpdatedAt)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(10).
									FixedLineHeight(14).
									TextColor(design.ColorPlaceholder())
							}
							ui.Spacer(c)
							if doc.Pinned {
								renderHomeFavoriteStarBadge(c, "home-note-fav-"+doc.ID)
							}
						})
				})

			if batchMode {
				ui.Box(c).Key("home-note-chk-wrap-" + doc.ID).
					Absolute().
					Top(16).
					Left(14).
					ZIndex(5).
					Children(func() {
						design.Checkbox(c, selected,
							design.WithCheckboxID("home-chk-"+itemKey),
							design.WithCheckboxOnClick(func() {
								actionClicked = true
								hs.toggleSelected(itemKey)
							}),
						)
					})
			} else if hovered || menuOpen {
				a.renderCardCornerMoreButton(c, "home-note-more-"+doc.ID, menuOpen, func(rect ui.Rect) {
					actionClicked = true
					a.openHomeDocMenu(doc, rect)
				})
			}
		})
	})

	if !batchMode && card.RightClicked() {
		actionClicked = true
		a.openHomeDocMenu(doc, card.Bounds())
	}

	if !actionClicked && card.Clicked() {
		if batchMode {
			hs.toggleSelected(itemKey)
		} else {
			a.OpenNote(doc.ID)
		}
	}
}

// --- 3B. 5:6 Live Miniature Whiteboard Preview Card ---

func (a *App) renderHomeWhiteboardCard(c *ui.Context, doc state.DocItem, cardW, cardH float32) {
	hs := a.homeState()
	itemKey := doc.ManualOrderKey()
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	title := doc.DisplayTitle()
	dark := theme.Dark()
	thumbSVG := a.resolveHomeWhiteboardThumbSVG(doc, dark)

	card := ui.Box(c).Key("home-wb-card-"+doc.ID).
		Width(cardW).
		Height(cardH).
		Radius(design.SurfaceRadiusCard()).
		Background(design.ColorSurfaceCard()).
		Border(1, design.ColorCardBorder()).
		Clip().
		Cursor(ui.CursorPointer).
		Transition(design.WithMotion(c, design.TransitionCardHover()))

	hovered := card.Hovered()
	menuOpen := hs.cardMenuOpen && hs.cardMenuKey == itemKey
	if hovered {
		hs.hoveredCardKey = itemKey
	} else if hs.hoveredCardKey == itemKey {
		hs.hoveredCardKey = ""
	}

	design.ApplyShadows(card, design.ShadowCardRest())
	if selected {
		card.Border(1.5, design.ColorBrandAccent())
		card.Shadow(0, 0, 0, 3, design.ColorBrandAccentSoft())
	} else if hovered || menuOpen {
		design.ApplyShadows(card, design.ShadowCardHover())
	}

	if !batchMode {
		card.Drag(state.DragWhiteboardPayload{
			WhiteboardID: doc.ID,
			Title:        title,
			FolderPath:   doc.FolderPath,
		})
	}

	var actionClicked bool
	cropCol := design.Alpha(design.ColorMutedForeground(), 0.45)

	card.Children(func() {
		design.InRaised(func() {
			ui.Column(c).Key("home-wb-page-"+doc.ID).
				Fill().
				Padding(14, 15, 8, 15).
				Gap(8).
				Children(func() {
					hdr := ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Shrink(0)
					if batchMode {
						hdr.Padding(0, 0, 0, 24)
					}
					hdr.Children(func() {
						ui.Text(c, title).
							SingleLine().
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(13.5).
							FontWeight(600).
							FixedLineHeight(18).
							TextColor(design.ColorForeground())
						design.Icon(c, "board", 13, design.ColorMutedForeground())
					})

					// Studio artboard preview frame with crisp corner crop ticks (distinct from Note & Collection).
					stage := ui.Box(c).
						FillWidth().
						Grow(1).
						Shrink(1).
						MinHeight(0).
						Radius(design.InnerRadius(design.SurfaceRadiusCard(), 6)).
						Background(design.ColorSurfaceSubtle()).
						Padding(8).
						Center().
						Clip()
					stage.DrawOver(func(p *ui.Painter, r ui.Rect) {
						const tick float32 = 6
						const pad float32 = 6
						// Top-left crop mark
						p.Fill(ui.Rect{X: r.X + pad, Y: r.Y + pad, W: tick, H: 1}, cropCol, 0)
						p.Fill(ui.Rect{X: r.X + pad, Y: r.Y + pad, W: 1, H: tick}, cropCol, 0)
						// Top-right crop mark
						p.Fill(ui.Rect{X: r.X + r.W - pad - tick, Y: r.Y + pad, W: tick, H: 1}, cropCol, 0)
						p.Fill(ui.Rect{X: r.X + r.W - pad - 1, Y: r.Y + pad, W: 1, H: tick}, cropCol, 0)
						// Bottom-left crop mark
						p.Fill(ui.Rect{X: r.X + pad, Y: r.Y + r.H - pad - 1, W: tick, H: 1}, cropCol, 0)
						p.Fill(ui.Rect{X: r.X + pad, Y: r.Y + r.H - pad - tick, W: 1, H: tick}, cropCol, 0)
						// Bottom-right crop mark
						p.Fill(ui.Rect{X: r.X + r.W - pad - tick, Y: r.Y + r.H - pad - 1, W: tick, H: 1}, cropCol, 0)
						p.Fill(ui.Rect{X: r.X + r.W - pad - 1, Y: r.Y + r.H - pad - tick, W: 1, H: tick}, cropCol, 0)
					})
					stage.Children(func() {
						if thumbSVG != nil {
							ui.Image(c, thumbSVG).Fill().Fit(ui.Contain)
						} else {
							ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Box(c).Size(68, 46).
									Radius(design.G.MenuRowR).
									Border(0.75, design.ColorBorder()).
									Center().
									Children(func() {
										design.Icon(c, "board", 18, design.ColorMutedForeground())
									})
								ui.Text(c, "Empty canvas").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(9.5).
									TextColor(design.ColorPlaceholder())
							})
						}
					})

					// Dedicated non-overlapping footer strip with 0pt-stable favorite star badge.
					ui.Row(c).Key("home-wb-footer-"+doc.ID).
						FillWidth().
						Height(18).
						Shrink(0).
						AlignItems(ui.Center).
						Children(func() {
							if (hovered || menuOpen) && doc.UpdatedAt > 0 {
								ui.Text(c, "Edited "+formatRelativeTime(doc.UpdatedAt)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(10).
									FixedLineHeight(14).
									TextColor(design.ColorPlaceholder())
							}
							ui.Spacer(c)
							if doc.Pinned {
								renderHomeFavoriteStarBadge(c, "home-wb-fav-"+doc.ID)
							}
						})
				})

			if batchMode {
				ui.Box(c).Key("home-wb-chk-wrap-" + doc.ID).
					Absolute().
					Top(16).
					Left(14).
					ZIndex(5).
					Children(func() {
						design.Checkbox(c, selected,
							design.WithCheckboxID("home-chk-"+itemKey),
							design.WithCheckboxOnClick(func() {
								actionClicked = true
								hs.toggleSelected(itemKey)
							}),
						)
					})
			} else if hovered || menuOpen {
				a.renderCardCornerMoreButton(c, "home-wb-more-"+doc.ID, menuOpen, func(rect ui.Rect) {
					actionClicked = true
					a.openHomeDocMenu(doc, rect)
				})
			}
		})
	})

	if !batchMode && card.RightClicked() {
		actionClicked = true
		a.openHomeDocMenu(doc, card.Bounds())
	}

	if !actionClicked && card.Clicked() {
		if batchMode {
			hs.toggleSelected(itemKey)
		} else {
			a.OpenWhiteboard(doc.ID)
		}
	}
}

// --- 3C. 5:6 Layered Ledger Collection Card (Distinct signature from Folder / Note / Whiteboard) ---

func (a *App) renderHomeCollectionCard(c *ui.Context, snap state.WorkspaceSnapshot, db model.Database, cardW, cardH float32) {
	hs := a.homeState()
	itemKey := "col:" + db.ID
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	cardR := design.SurfaceRadiusCard()
	title := strings.TrimSpace(db.Name)
	if title == "" {
		title = "Untitled"
	}
	hasFolder := db.FolderID != nil && strings.TrimSpace(*db.FolderID) != ""
	dbNotes := collectionRowsForDB(snap, db.ID)

	outer := ui.Box(c).Key("home-col-wrap-"+db.ID).
		Width(cardW).
		Height(cardH).
		Padding(7, 0, 0, 0).
		Cursor(ui.CursorPointer)

	hovered := outer.Hovered()
	menuOpen := a.rowMenuKind == rowMenuCollection && a.rowMenuID == db.ID
	if hovered {
		hs.hoveredCardKey = itemKey
	} else if hs.hoveredCardKey == itemKey {
		hs.hoveredCardKey = ""
	}

	// Paint offset lavender-glass (Glass) or warm-stone (Minimal) stacked sheet strictly BEHIND card!
	backY := float32(1)
	if hovered || selected {
		backY = 0
	}
	var backFill, backStroke ui.Color
	if theme.IsMinimalSurface() {
		backFill = design.Pick(0xecebe7, 0x27272d)
		backStroke = design.ColorCardBorder()
	} else if theme.Dark() {
		backFill = theme.RGBF(114, 92, 184, 0.28)
		backStroke = design.Alpha(theme.Hex(0xc4b5fd), 0.18)
	} else {
		backFill = theme.RGBF(164, 146, 228, 0.26)
		backStroke = theme.RGBF(124, 104, 198, 0.18)
	}
	outer.Draw(func(p *ui.Painter, r ui.Rect) {
		sheetR := max(8, cardR-3)
		sheetRect := ui.Rect{
			X: r.X + 12,
			Y: r.Y + backY,
			W: max(16, r.W-24),
			H: 36,
		}
		p.Fill(sheetRect, backFill, sheetR)
		p.Stroke(sheetRect, backStroke, sheetR, 0.75)
	})

	// Resolve live schema Select & Date properties for 3-column miniature table preview (matching prototype!).
	dbProps := collectionPropsForDB(snap, db.ID)
	valMap := a.cachedPropValueMap(snap)
	var selProp *model.PropertyDefinition
	var selOpts []collectionPropDraftOption
	var dateProp *model.PropertyDefinition
	for i := range dbProps {
		if selProp == nil && dbProps[i].Type == "select" {
			selProp = &dbProps[i]
			selOpts = parsePropertyOptionsOrdered(selProp.ConfigJSON)
		} else if dateProp == nil && dbProps[i].Type == "date" {
			dateProp = &dbProps[i]
		}
	}

	inlineColRename := (a.inlineRenameFromHome || a.st.Prefs().SidebarCollapsed || a.focusMode) &&
		a.inlineRenameKind == rowMenuCollection && a.inlineRenameID == db.ID
	if !batchMode && !inlineColRename {
		outer.Drag(state.DragCollectionPayload{DatabaseID: db.ID, Name: title})
	}

	var actionClicked bool

	outer.Children(func() {
		card := ui.Box(c).Key("home-col-card-"+db.ID).
			Fill().
			Radius(cardR).
			Background(design.ColorSurfaceCard()).
			Border(1, design.ColorCardBorder()).
			Clip().
			Transition(design.WithMotion(c, design.TransitionCardHover()))
		design.ApplyShadows(card, design.ShadowCardRest())
		if selected {
			card.Border(1.5, design.ColorBrandAccent())
			card.Shadow(0, 0, 0, 3, design.ColorBrandAccentSoft())
		} else if hovered || menuOpen {
			design.ApplyShadows(card, design.ShadowCardHover())
		}

		card.Children(func() {
			design.InRaised(func() {
				ui.Column(c).Fill().Children(func() {
					// Header band with accented table badge + Collection title + record count.
					// Constant 36pt right padding outside batch mode reserves the hover "…" slot
					// so hovering produces 0pt horizontal title/count shift.
					hdrLeftPad := float32(14)
					hdrRightPad := float32(36)
					if batchMode {
						hdrLeftPad = 36
						hdrRightPad = 14
					}
					ui.Row(c).FillWidth().
						Padding(10, hdrRightPad, 10, hdrLeftPad).
						Gap(8).
						AlignItems(ui.Center).
						Background(design.ColorSurfaceSubtle()).
						BorderWidth(0, 0, 0.5, 0).
						BorderColor(design.ColorSurfaceRim()).
						Shrink(0).
						Children(func() {
							ui.Row(c).Size(20, 20).Radius(6).Center().Shrink(0).
								Background(design.ColorBrandAccentSoft()).
								Children(func() {
									design.Icon(c, "layers", 12.5, design.ColorBrandAccent())
								})
							if inlineColRename {
								actionClicked = true
								a.renderSidebarInlineRenameInput(c, "home-crename-"+db.ID)
							} else {
								ui.Text(c, truncateRunes(title, 20)).
									SingleLine().
									Grow(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(13.5).
									FontWeight(600).
									FixedLineHeight(18).
									TextColor(design.ColorForeground())
								ui.Text(c, fmt.Sprintf("%d", len(dbNotes))).
									SingleLine().
									Shrink(0).
									Font(theme.UIFamily()).
									FontSize(11).
									TextColor(design.ColorMutedForeground())
							}
						})

					// Miniature 3-column schema table preview (Name | Select status dot+label | Date/Updated)
					ui.Column(c).FillWidth().Grow(1).Shrink(1).MinHeight(0).Padding(8, 12, 8, 12).Gap(3).Clip().Children(func() {
					ui.Row(c).FillWidth().Gap(4).Padding(0, 0, 4, 0).BorderWidth(0, 0, 0.5, 0).BorderColor(design.ColorSurfaceRim()).Children(func() {
						ui.Text(c, "Name").SingleLine().Grow(1).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
						if selProp != nil {
							ui.Text(c, truncateRunes(selProp.Name, 6)).SingleLine().Width(46).Shrink(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
						}
						rightHdr := "Updated"
						if dateProp != nil {
							rightHdr = truncateRunes(dateProp.Name, 4)
						}
						ui.Text(c, rightHdr).SingleLine().Shrink(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
					})
					if len(dbNotes) == 0 {
						skelCol := design.ColorSurfaceSubtle()
						widths := []float32{0.58, 0.44, 0.52}
						for idx, wf := range widths {
							ui.Row(c).Key(fmt.Sprintf("col-skel-%s-%d", db.ID, idx)).
								FillWidth().Gap(6).AlignItems(ui.Center).Padding(5, 0).
								BorderWidth(0, 0, 0.5, 0).BorderColor(design.ColorSurfaceRim()).
								Children(func() {
									ui.Box(c).Height(5).Width((cardW - 64) * wf).Radius(2.5).Background(skelCol)
									ui.Spacer(c)
									ui.Box(c).Size(5, 5).Radius(3).Shrink(0).Background(skelCol)
									ui.Box(c).Height(5).Width(24).Radius(2.5).Shrink(0).Background(skelCol)
								})
						}
					} else {
						limit := min(len(dbNotes), 5)
						for i := 0; i < limit; i++ {
							n := dbNotes[i]
							rowVals := valMap[n.ID]
							rowTitle := strings.TrimSpace(n.Title)
							if rowTitle == "" {
								rowTitle = "Untitled"
							}
							ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Padding(3.5, 0).
								BorderWidth(0, 0, 0.5, 0).BorderColor(design.ColorSurfaceRim()).
								Children(func() {
									ui.Text(c, truncateRunes(rowTitle, 14)).
										SingleLine().
										Grow(1).
										MinWidth(0).
										Font(theme.UIFamily()).
										FontSize(8.5).
										FontWeight(500).
										TextColor(design.ColorForeground())

									if selProp != nil {
										rawSel, _ := decodeCellRawValue("select", rowVals[selProp.ID].ValueJSON)
										lbl, colName := resolveSelectOptionDisplay(selOpts, rawSel)
										ui.Row(c).Width(46).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
											if strings.TrimSpace(lbl) != "" {
												_, _, dot := design.SemanticTagColors(colName)
												ui.Box(c).Size(5, 5).Radius(3).Shrink(0).Background(dot)
												ui.Text(c, truncateRunes(lbl, 4)).SingleLine().Shrink(1).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorMutedForeground())
											} else {
												ui.Text(c, "—").SingleLine().Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
											}
										})
									}

									rightTxt := ""
									if dateProp != nil {
										rightTxt, _ = decodeCellRawValue("date", rowVals[dateProp.ID].ValueJSON)
										if strings.TrimSpace(rightTxt) == "" {
											rightTxt = "—"
										}
									} else if n.UpdatedAt > 0 {
										rightTxt = formatRelativeTime(n.UpdatedAt)
									}
									if rightTxt != "" {
										ui.Text(c, truncateRunes(rightTxt, 6)).
											SingleLine().
											Shrink(0).
											Font(theme.UIFamily()).
											FontSize(8).
											TextColor(design.ColorPlaceholder())
									}
								})
						}
					}
					})
				})

				if batchMode {
					ui.Box(c).Key("home-col-chk-wrap-" + db.ID).
						Absolute().
						Top(12).
						Left(12).
						ZIndex(5).
						Children(func() {
							design.Checkbox(c, selected,
								design.WithCheckboxID("home-chk-"+itemKey),
								design.WithCheckboxOnClick(func() {
									actionClicked = true
									hs.toggleSelected(itemKey)
								}),
							).Label("Select " + title)
						})
				} else if hovered || menuOpen {
					a.renderCardCornerMoreButton(c, "home-col-more-"+db.ID, menuOpen, func(rect ui.Rect) {
						actionClicked = true
						hs.closeMenus()
						a.openSidebarRowMenuWithSource(rowMenuCollection, db.ID, title, false, hasFolder, rect, true)
					})
				}
			})
		})
	})

	if !batchMode && outer.RightClicked() {
		actionClicked = true
		hs.closeMenus()
		a.openSidebarRowMenuWithSource(rowMenuCollection, db.ID, title, false, hasFolder, outer.Bounds(), true)
	}

	if !actionClicked && outer.Clicked() {
		if batchMode {
			hs.toggleSelected(itemKey)
		} else {
			a.OpenCollection(db.ID)
		}
	}
}

func (a *App) renderCardCornerMoreButton(c *ui.Context, id string, open bool, onOpen func(ui.Rect)) {
	pill := ui.Box(c).Key(id + "-pill").
		Absolute().
		Top(9).
		Right(9).
		ZIndex(6).
		Radius(design.G.MenuRowR).
		Background(design.Alpha(design.ColorPopover(), 0.92))
	design.ApplyShadows(pill, design.ShadowRest())

	pill.Children(func() {
		var btn ui.Element
		btn = design.GhostButton(id).
			Size(design.ButtonXs).
			Icon("ellipsis").
			Selected(open).
			Tooltip("More actions").
			OnClick(func() {
				onOpen(btn.Bounds())
			}).
			Render(c).
			Label("More actions")
	})
}

// --- 4. Finder-Style Hairline List View ---

func (a *App) renderHomeListView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	items []homeGalleryItem,
	sortMode string,
) {
	hs := a.homeState()
	batchMode := hs.batchMode
	selCount := len(hs.selectedItems(items))
	allSelected := len(items) > 0 && selCount == len(items)
	partialSelected := selCount > 0 && !allSelected

	isLit := func(idx int) bool {
		if idx < 0 || idx >= len(items) {
			return false
		}
		k := items[idx].Key
		return hs.hoveredRowKey == k || (hs.cardMenuOpen && hs.cardMenuKey == k)
	}
	hairline := func(hide bool) ui.Color {
		if hide {
			return ui.Transparent
		}
		return theme.LineDivider()
	}

	renderColHead := func(id, label, targetSort string) {
		active := sortMode == targetSort
		arrow := "chevron-down"
		if hs.sortDir == sortDirAsc {
			arrow = "chevron-up"
		}
		btn := ui.ButtonBase(c.Key(id)).
			Label(label).
			Height(26).
			Padding(0, 6).
			Radius(design.G.MenuRowR).
			Row().
			Gap(4).
			AlignItems(ui.Center).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			OnClick(func() { a.toggleHomeListColumnSort(targetSort) })
		if btn.Hovered() {
			btn.Background(theme.FillHover())
		}
		fg := design.ColorMutedForeground()
		weight := 400
		if active {
			fg = design.ColorForeground()
			weight = 600
		}
		btn.Children(func() {
			ui.Text(c, label).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(weight).
				TextColor(fg)
			if active {
				design.Icon(c, arrow, 12, design.ColorMutedForeground())
			}
		})
	}

	ui.Column(c).Key("home-list-view").FillWidth().Children(func() {
		// Sortable header row: Name / Updated / Created
		ui.Row(c).Key("home-list-header").
			FillWidth().
			Height(34).
			Padding(0, 12).
			AlignItems(ui.Center).
			BorderWidth(0, 0, 0.5, 0).
			BorderColor(hairline(isLit(0))).
			Children(func() {
				ui.Row(c).Grow(3).Shrink(1).Basis(0).MinWidth(180).Gap(10).AlignItems(ui.Center).Children(func() {
					if batchMode {
						design.Checkbox(c, allSelected,
							design.WithCheckboxID("home-list-chk-all"),
							design.WithPartial(partialSelected),
							design.WithCheckboxOnClick(func() {
								if allSelected {
									clear(hs.selectedKeys)
								} else {
									for _, it := range items {
										hs.selectedKeys[it.Key] = true
									}
								}
							}),
						)
					}
					renderColHead("home-col-title", "Name", state.SortModeTitle)
				})
				ui.Row(c).Width(156).Shrink(0).AlignItems(ui.Center).Children(func() {
					renderColHead("home-col-updated", "Updated", state.SortModeUpdated)
				})
				ui.Row(c).Width(156).Shrink(0).AlignItems(ui.Center).Children(func() {
					renderColHead("home-col-created", "Created", state.SortModeCreated)
				})
				ui.Box(c).Width(40).Shrink(0)
			})

		// Finder-style hairline rows (h=40, 18pt Lucide icon, hover … button, batch checkbox).
		// Virtualize row rendering when the folder/workspace exceeds homeListVirtThreshold so
		// 500+ notes keep O(visible) frame layout cost.
		startIdx := 0
		endIdx := len(items)
		var topSpacerH, botSpacerH float32
		if len(items) > homeListVirtThreshold {
			_, winH := c.Size()
			if winH <= 0 {
				winH = 900
			}
			scrollY := hs.scroll.Y - 108
			if scrollY < 0 {
				scrollY = 0
			}
			startIdx = int(scrollY/homeListRowH) - 12
			if startIdx < 0 {
				startIdx = 0
			}
			endIdx = int((scrollY+winH)/homeListRowH) + 14
			if endIdx > len(items) {
				endIdx = len(items)
			}
			if startIdx > endIdx {
				startIdx = endIdx
			}
			topSpacerH = float32(startIdx) * homeListRowH
			botSpacerH = float32(len(items)-endIdx) * homeListRowH
		}

		if topSpacerH > 0 {
			ui.Box(c).Key("home-list-top-spacer").FillWidth().Height(topSpacerH)
		}

		for i := startIdx; i < endIdx; i++ {
			item := items[i]
			rowKey := item.Key
			selected := batchMode && hs.selectedKeys[rowKey]
			menuOpen := (hs.cardMenuOpen && hs.cardMenuKey == rowKey) ||
				(item.Kind == homeItemCollection && a.rowMenuKind == rowMenuCollection && a.rowMenuID == item.Collection.ID)

			row := ui.Row(c).Key("home-list-row-"+rowKey).
				FillWidth().
				Height(homeListRowH).
				Padding(0, 12).
				Radius(design.G.MenuRowR).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)

			if i > 0 {
				row.BorderWidth(0.5, 0, 0, 0).BorderColor(hairline(isLit(i-1) || isLit(i)))
			}

			hovered := row.Hovered()
			if hovered {
				hs.hoveredRowKey = rowKey
			} else if hs.hoveredRowKey == rowKey {
				hs.hoveredRowKey = ""
			}

			rowDropOver := false
			if !batchMode && item.Kind == homeItemFolder {
				fid := item.Folder.Info.ID
				if p, ok := ui.DragOver[state.DragNotePayload](row); ok && p.NoteID != "" {
					rowDropOver = true
				}
				if p, ok := ui.Drop[state.DragNotePayload](row); ok && p.NoteID != "" {
					target := fid
					a.MoveNoteToFolder(p.NoteID, &target)
				}
				if p, ok := ui.DragOver[state.DragCollectionPayload](row); ok && p.DatabaseID != "" {
					rowDropOver = true
				}
				if p, ok := ui.Drop[state.DragCollectionPayload](row); ok && p.DatabaseID != "" {
					target := fid
					a.MoveCollectionToFolder(p.DatabaseID, &target)
				}
				if p, ok := ui.DragOver[state.DragWhiteboardPayload](row); ok && p.WhiteboardID != "" {
					rowDropOver = true
				}
				if p, ok := ui.Drop[state.DragWhiteboardPayload](row); ok && p.WhiteboardID != "" {
					target := fid
					a.MoveWhiteboardToFolder(p.WhiteboardID, &target)
				}
				if p, ok := ui.DragOver[state.DragFolderPayload](row); ok && p.FolderID != "" && p.FolderID != fid {
					rowDropOver = true
				}
				if p, ok := ui.Drop[state.DragFolderPayload](row); ok && p.FolderID != "" && p.FolderID != fid {
					target := fid
					a.MoveFolderToParent(p.FolderID, &target)
				}
			}

			if rowDropOver {
				row.Background(design.ColorBrandAccentSoft())
			} else if selected {
				row.Background(theme.BlockSelected())
			} else if hovered || menuOpen {
				row.Background(theme.FillHover())
			}

			if !batchMode {
				switch item.Kind {
				case homeItemFolder:
					row.Drag(state.DragFolderPayload{FolderID: item.Folder.Info.ID, Name: item.Folder.Info.Name})
				case homeItemCollection:
					row.Drag(state.DragCollectionPayload{DatabaseID: item.Collection.ID, Name: item.Title})
				default:
					if item.Doc.Kind == state.DocKindWhiteboard {
						row.Drag(state.DragWhiteboardPayload{
							WhiteboardID: item.Doc.ID,
							Title:        item.Title,
							FolderPath:   item.Doc.FolderPath,
						})
					} else {
						row.Drag(state.DragNotePayload{
							NoteID:     item.Doc.ID,
							Title:      item.Title,
							FolderPath: item.Doc.FolderPath,
							Excerpt:    item.Doc.Excerpt,
						})
					}
				}
			}

			var actionClicked bool

			row.Children(func() {
				// Title column (3× flex weight)
				ui.Row(c).Grow(3).Shrink(1).Basis(0).MinWidth(180).Padding(0, 12, 0, 0).Gap(10).AlignItems(ui.Center).Children(func() {
					if batchMode {
						design.Checkbox(c, selected,
							design.WithCheckboxID("home-lchk-"+rowKey),
							design.WithCheckboxOnClick(func() {
								actionClicked = true
								hs.toggleSelected(rowKey)
							}),
						)
					}

					iconName := "folder"
					iconCol := theme.IconColor()
					switch item.Kind {
					case homeItemCollection:
						iconName = "layers"
						iconCol = design.ColorBrandAccent()
					case homeItemDoc:
						iconName = docKindIconName(item.Doc.Kind)
						iconCol = theme.IconMuted()
					}
					design.Icon(c, iconName, 18, iconCol)

					inlineColRename := (a.inlineRenameFromHome || a.st.Prefs().SidebarCollapsed || a.focusMode) &&
						item.Kind == homeItemCollection &&
						a.inlineRenameKind == rowMenuCollection &&
						a.inlineRenameID == item.Collection.ID

					if inlineColRename {
						actionClicked = true
						a.renderSidebarInlineRenameInput(c, "home-lcrename-"+item.Collection.ID)
					} else {
						ui.Text(c, item.Title).
							SingleLine().
							Shrink(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(design.TextSM).
							FontWeight(500).
							TextColor(design.ColorForeground())

						switch item.Kind {
						case homeItemFolder:
							ui.Text(c, formatItemCount(state.FolderItemCount(snap, item.Folder.Info.ID))).
								SingleLine().
								Shrink(0).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground())
						case homeItemCollection:
							recCount := len(collectionRowsForDB(snap, item.Collection.ID))
							ui.Text(c, formatItemCount(recCount)).
								SingleLine().
								Shrink(0).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground())
						case homeItemDoc:
							if item.Doc.Pinned {
								ui.Row(c).Key("home-list-fav-" + item.Doc.ID).Label("Favorited").Shrink(0).Center().Children(func() {
									design.Icon(c, "star", 13, favoriteStarColor())
								})
							}
							if len(item.Doc.Tags) > 0 {
								a.renderCompactTagPills(c, "home-list-"+item.Doc.ID, item.Doc.Tags, 2, func(tg string) {
									actionClicked = true
									a.OpenTag(tg)
								})
							}
						}
					}
				})

				// Modified time column
				ui.Row(c).Width(156).Shrink(0).AlignItems(ui.Center).Children(func() {
					ui.Text(c, formatRelativeTime(item.UpdatedAt)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground())
				})

				// Created time column
				ui.Row(c).Width(156).Shrink(0).AlignItems(ui.Center).Children(func() {
					ui.Text(c, formatDate(item.CreatedAt)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground())
				})

				// Trailing silent hover "…" menu button
				ui.Row(c).Width(40).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Children(func() {
					if !batchMode && (hovered || menuOpen) {
						var moreBtn ui.Element
						moreBtn = design.GhostButton("home-list-more-" + rowKey).
							Size(design.ButtonXs).
							Icon("ellipsis").
							Selected(menuOpen).
							Tooltip("More actions").
							OnClick(func() {
								actionClicked = true
								switch item.Kind {
								case homeItemFolder:
									a.openHomeFolderMenu(item.Folder.Info, moreBtn.Bounds())
								case homeItemCollection:
									hasFolder := item.Collection.FolderID != nil && strings.TrimSpace(*item.Collection.FolderID) != ""
									a.openSidebarRowMenuWithSource(rowMenuCollection, item.Collection.ID, item.Title, false, hasFolder, moreBtn.Bounds(), true)
								default:
									a.openHomeDocMenu(item.Doc, moreBtn.Bounds())
								}
							}).
							Render(c).
							Label("More actions")
					}
				})
			})

			if !batchMode && row.RightClicked() {
				actionClicked = true
				switch item.Kind {
				case homeItemFolder:
					a.openHomeFolderMenu(item.Folder.Info, row.Bounds())
				case homeItemCollection:
					hasFolder := item.Collection.FolderID != nil && strings.TrimSpace(*item.Collection.FolderID) != ""
					a.openSidebarRowMenuWithSource(rowMenuCollection, item.Collection.ID, item.Title, false, hasFolder, row.Bounds(), true)
				default:
					a.openHomeDocMenu(item.Doc, row.Bounds())
				}
			}

			if !actionClicked && row.Clicked() {
				if batchMode {
					hs.toggleSelected(rowKey)
				} else {
					switch item.Kind {
					case homeItemFolder:
						a.OpenFolder(item.Folder.Info.ID)
					case homeItemCollection:
						a.OpenCollection(item.Collection.ID)
					default:
						if item.Doc.Kind == state.DocKindWhiteboard {
							a.OpenWhiteboard(item.Doc.ID)
						} else {
							a.OpenNote(item.Doc.ID)
						}
					}
				}
			}
		}

		if botSpacerH > 0 {
			ui.Box(c).Key("home-list-bot-spacer").FillWidth().Height(botSpacerH)
		}
	})
}

// --- 5. Floating Centered Bottom Batch Action design.Toolbar & Batch Mutations ---

func (a *App) renderHomeBatchToolbar(
	c *ui.Context,
	allItems []homeGalleryItem,
	selectedItems []homeGalleryItem,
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

	design.NewToolbar("home-batch-toolbar").
		Transition(design.TransitionBatchBar()).
		Render(c, func(c *ui.Context) {
			ui.Text(c, fmt.Sprintf("%d selected", selCount)).
					SingleLine().
					MinWidth(84).
					Padding(0, 8).
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FontWeight(600).
					TextColor(design.ColorForeground())

				design.ButtonGroupSeparator(c)

				design.GhostButton("home-batch-fav").
					Size(design.ButtonTool).
					MinWidth(164).
					Icon("star").
					Label(favLabel).
					Disabled(docCount == 0).
					OnClick(func() { a.batchSetHomePinned(selectedItems, targetPin) }).
					Render(c)

				design.GhostButton("home-batch-move").
					Size(design.ButtonTool).
					Icon("folder-input").
					Label("Move").
					Disabled(selCount == 0).
					OnClick(func() {
						hs.closeMenus()
						hs.batchMoveQuery = ""
						hs.batchMoveSelectedIdx = 0
						hs.batchMoveScrollToSel = false
						hs.batchMoveFocus = true
						hs.batchMoveOpen = true
					}).
					Render(c)

				design.DestructiveButton("home-batch-delete").
					Size(design.ButtonTool).
					Icon("bin").
					Label("Delete").
					Disabled(selCount == 0).
					OnClick(func() { a.batchDeleteHomeItemsToTrash(selectedItems) }).
					Render(c)

				design.ButtonGroupSeparator(c)

				design.GhostButton("home-batch-select-all").
					Size(design.ButtonTool).
					MinWidth(96).
					Label(selAllLabel).
					Disabled(len(allItems) == 0).
					OnClick(func() {
						if allSelected {
							clear(hs.selectedKeys)
						} else {
							for _, it := range allItems {
								hs.selectedKeys[it.Key] = true
							}
						}
					}).
					Render(c)

				design.OutlineButton("home-batch-cancel").
					Size(design.ButtonTool).
					Label("Cancel").
					OnClick(func() { hs.exitBatchMode() }).
					Render(c)
			})
}

func (a *App) batchSetHomePinned(items []homeGalleryItem, pin bool) {
	ops := a.st.NoteOps()
	if ops == nil || len(items) == 0 {
		return
	}
	next := model.FlexBool(pin)
	updated := 0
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
		}
		if err == nil {
			updated++
		}
	}
	_ = a.st.Refresh(context.Background())
	if updated > 0 {
		if pin {
			a.ToastSuccess(fmt.Sprintf("Added %s to Favorites", formatItemCount(updated)))
		} else {
			a.ToastSuccess(fmt.Sprintf("Removed %s from Favorites", formatItemCount(updated)))
		}
	}
}

func (a *App) batchDeleteHomeItemsToTrash(items []homeGalleryItem) {
	ops := a.st.NoteOps()
	if ops == nil || len(items) == 0 {
		return
	}
	var (
		deletedFolders     []string
		deletedCollections []string
		deletedNotes       []string
		deletedBoards      []string
	)
	for _, it := range items {
		switch it.Kind {
		case homeItemFolder:
			if it.Folder == nil {
				continue
			}
			if _, err := ops.DeleteFolder(context.Background(), it.Folder.Info.ID, false); err == nil {
				deletedFolders = append(deletedFolders, it.Folder.Info.ID)
			}
		case homeItemCollection:
			if it.Collection.ID == "" {
				continue
			}
			if _, err := ops.DeleteDatabaseByID(context.Background(), it.Collection.ID, false); err == nil {
				deletedCollections = append(deletedCollections, it.Collection.ID)
			}
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				if a.wbID == it.Doc.ID && a.wbHandle != nil {
					_ = a.wbHandle.FlushSave()
				}
				if _, err := ops.DeleteWhiteboard(context.Background(), it.Doc.ID, false); err == nil {
					deletedBoards = append(deletedBoards, it.Doc.ID)
				}
			} else {
				if a.activeNoteID == it.Doc.ID {
					a.flushActiveNote()
				}
				if _, err := ops.DeleteNote(context.Background(), it.Doc.ID, false); err == nil {
					deletedNotes = append(deletedNotes, it.Doc.ID)
				}
			}
		}
	}

	total := len(deletedFolders) + len(deletedCollections) + len(deletedNotes) + len(deletedBoards)
	a.homeState().exitBatchMode()
	_ = a.st.Refresh(context.Background())
	if total == 0 {
		return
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
	for _, fid := range folderIDs {
		if _, err := ops.RestoreFolder(context.Background(), fid); err == nil {
			restored++
		}
	}
	for _, cid := range collectionIDs {
		if _, err := ops.RestoreCollection(context.Background(), cid); err == nil {
			restored++
		}
	}
	for _, nid := range noteIDs {
		if _, err := ops.RestoreNote(context.Background(), nid); err == nil {
			restored++
		}
	}
	for _, wid := range wbIDs {
		if _, err := ops.RestoreWhiteboard(context.Background(), wid); err == nil {
			restored++
		}
	}
	_ = a.st.Refresh(context.Background())
	if restored > 0 {
		a.ToastSuccess(fmt.Sprintf("Restored %s", formatItemCount(restored)))
	}
}

func (a *App) batchMoveHomeItemsToFolder(items []homeGalleryItem, targetFolderID *string) {
	ops := a.st.NoteOps()
	if ops == nil || len(items) == 0 {
		return
	}
	moved := 0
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
			if _, err := ops.UpdateFolder(context.Background(), fid, noteops.UpdateFolderInput{
				ParentID:    targetFolderID,
				SetParent:   true,
				HasParentID: true,
			}); err == nil {
				moved++
			}
		case homeItemCollection:
			if _, err := ops.UpdateDatabaseByID(context.Background(), it.Collection.ID, noteops.UpdateDatabaseInput{
				FolderID:    targetFolderID,
				HasFolderID: true,
			}); err == nil {
				moved++
			}
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				if _, err := ops.UpdateWhiteboard(context.Background(), it.Doc.ID, noteops.UpdateWhiteboardInput{
					FolderID:    targetFolderID,
					HasFolderID: true,
				}); err == nil {
					moved++
				}
			} else {
				if _, err := ops.UpdateNote(context.Background(), it.Doc.ID, noteops.UpdateNoteInput{
					FolderID:      targetFolderID,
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
	if targetFolderID != nil && *targetFolderID != "" {
		a.folderOpen[*targetFolderID] = true
	}
	a.homeState().exitBatchMode()
	_ = a.st.Refresh(context.Background())
	if moved > 0 {
		a.ToastSuccess(fmt.Sprintf("Moved %s", formatItemCount(moved)))
	}
}

// --- 6. Calm Empty States ---

func (a *App) renderHomeFolderMissingState(c *ui.Context) {
	ui.Column(c).Key("home-folder-missing").
		FillWidth().
		Padding(72, 24).
		Center().
		Gap(12).
		Children(func() {
			design.Icon(c, "folder", 32, design.ColorMutedForeground())
			ui.Text(c, "Folder not found").
				Font(theme.UIFamily()).
				FontSize(16).
				FontWeight(600).
				TextColor(design.ColorForeground())
			design.MutedLabel(c, "This folder may have been moved or moved to Trash.")
			design.PrimaryButton("home-missing-back").
				Size(design.ButtonSm).
				Icon("home").
				Label("Back to Home").
				OnClick(func() { a.OpenHome() }).
				Render(c)
		})
}

func (a *App) renderHomeEmptyState(c *ui.Context, isFolderView bool, isTagView bool, activeTag string, tab homeTabMode, curFolder *string) {
	iconName := "doc"
	title := "No documents yet"
	desc := "Create a note, canvas, or folder to start organizing your thoughts."
	if isTagView {
		iconName = "hash"
		title = "No notes tagged #" + activeTag
		desc = "Tag any note with #" + activeTag + " or create a new note here."
	} else if !isFolderView && tab == homeTabFavorites {
		iconName = "star"
		title = "No favorites yet"
		desc = "Add notes or canvases to Favorites to keep important work handy here."
	} else if isFolderView {
		iconName = "folder-open"
		title = "Folder is empty"
		desc = "Create a note or canvas here, or drag existing documents into this folder."
	}

	ui.Column(c).Key("home-empty-state").
		FillWidth().
		Padding(80, 24).
		Center().
		Gap(12).
		Children(func() {
			design.Icon(c, iconName, 32, design.ColorMutedForeground())
			ui.Text(c, title).
				Font(theme.UIFamily()).
				FontSize(16).
				FontWeight(600).
				TextColor(design.ColorForeground())
			design.MutedLabel(c, desc)

			ui.Row(c).Margin(6, 0, 0, 0).Gap(8).AlignItems(ui.Center).Children(func() {
				if isTagView {
					design.OutlineButton("home-empty-tag-back").
						Size(design.ButtonSm).
						Label("Back to Home").
						OnClick(func() { a.OpenHome() }).
						Render(c)
					return
				}
				if !isFolderView && tab == homeTabFavorites {
					design.OutlineButton("home-empty-all").
						Size(design.ButtonSm).
						Label("View all").
						OnClick(func() { a.homeState().tab = homeTabAll }).
						Render(c)
					return
				}
				design.PrimaryButton("home-empty-new-note").
					Size(design.ButtonSm).
					Icon("file-plus").
					Label("New Note").
					OnClick(func() { a.CreateNoteAndOpen(curFolder) }).
					Render(c)
				design.OutlineButton("home-empty-new-wb").
					Size(design.ButtonSm).
					Icon("board").
					Label("New Canvas").
					OnClick(func() { a.CreateWhiteboardAndOpen(curFolder) }).
					Render(c)
			})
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
	left, top, fitH, _ := placePopover(c, hs.sortMenuRect, design.AlignEnd, design.MenuWSM, 200, 340)
	ui.Overlay(c, func() {
		design.NewPopover("home-sort-popover").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			OnClickOutside(func() { hs.sortMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				pick := func(mode string) {
					hs.sortMenuOpen = false
					a.setHomeSortMode(mode, nil)
				}
				design.NewMenuItem("hsort-updated").
					Label("Last edited").
					Checked(effSort == state.SortModeUpdated).
					OnClick(func() { pick(state.SortModeUpdated) }).
					Render(c)
				design.NewMenuItem("hsort-created").
					Label("Date created").
					Checked(effSort == state.SortModeCreated).
					OnClick(func() { pick(state.SortModeCreated) }).
					Render(c)
				design.NewMenuItem("hsort-title").
					Label("Title").
					Checked(effSort == state.SortModeTitle).
					OnClick(func() { pick(state.SortModeTitle) }).
					Render(c)

				design.MenuSeparator(c)
				design.NewMenuItem("hsort-desc").
					Label("Descending").
					Checked(hs.sortDir == sortDirDesc).
					OnClick(func() {
						d := sortDirDesc
						hs.sortMenuOpen = false
						a.setHomeSortMode(effSort, &d)
					}).
					Render(c)
				design.NewMenuItem("hsort-asc").
					Label("Ascending").
					Checked(hs.sortDir == sortDirAsc).
					OnClick(func() {
						d := sortDirAsc
						hs.sortMenuOpen = false
						a.setHomeSortMode(effSort, &d)
					}).
					Render(c)
			}).
			Absolute().
			Left(left).
			Top(top)
	})
}

func (a *App) renderHomeCardMenuOverlay(c *ui.Context) {
	hs := a.homeState()
	if !hs.cardMenuOpen || hs.cardMenuKey == "" {
		return
	}
	kind := hs.cardMenuKind
	folder := hs.cardMenuFolder
	doc := hs.cardMenuDoc
	estH := float32(272)
	if kind == homeItemFolder {
		estH = 296
	}
	left, top, fitH, _ := placePopover(c, hs.cardMenuRect, design.AlignEnd, design.MenuWSM, estH, 380)

	ui.Overlay(c, func() {
		design.NewPopover("home-card-popover").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			OnClickOutside(func() { hs.closeMenus() }).
			Render(c, func(c *ui.Context) {
				if kind == homeItemFolder {
					fid := folder.ID
					hasParent := folder.ParentID != nil && strings.TrimSpace(*folder.ParentID) != ""
					design.NewMenuItem("hfm-open").Icon("folder-open").Label("Open").OnClick(func() {
						hs.closeMenus()
						a.OpenFolder(fid)
					}).Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem("hfm-new-doc").Icon("file-plus").Label("New Note").OnClick(func() {
						hs.closeMenus()
						id := fid
						a.CreateNoteAndOpen(&id)
					}).Render(c)
					design.NewMenuItem("hfm-new-wb").Icon("board").Label("New Canvas").OnClick(func() {
						hs.closeMenus()
						id := fid
						a.CreateWhiteboardAndOpen(&id)
					}).Render(c)
					design.NewMenuItem("hfm-new-col").Icon("layers").Label("New Collection").OnClick(func() {
						hs.closeMenus()
						id := fid
						a.OpenCreateCollectionDialog(&id)
					}).Render(c)
					design.NewMenuItem("hfm-new-sub").Icon("folder-plus").Label("New Subfolder").OnClick(func() {
						hs.closeMenus()
						id := fid
						a.OpenCreateFolderDialog(&id)
					}).Render(c)
					design.MenuSeparator(c)
					design.NewMenuItem("hfm-rename").Icon("pencil").Label("Rename").OnClick(func() {
						hs.closeMenus()
						a.OpenRenameDialog("folder", fid, folder.Name)
					}).Render(c)
					if hasParent {
						design.NewMenuItem("hfm-root").Icon("home").Label("Move to root").OnClick(func() {
							hs.closeMenus()
							a.MoveFolderToParent(fid, nil)
						}).Render(c)
					}
					design.MenuSeparator(c)
					design.NewMenuItem("hfm-delete").Icon("bin").Label("Move to Trash").Destructive(true).OnClick(func() {
						hs.closeMenus()
						a.DeleteFolderToTrash(fid)
					}).Render(c)
					return
				}

				pinLabel := "Add to Favorites"
				if doc.Pinned {
					pinLabel = "Remove from Favorites"
				}
				design.NewMenuItem("hdm-open").Icon(docKindIconName(doc.Kind)).Label("Open").OnClick(func() {
					hs.closeMenus()
					if doc.Kind == state.DocKindWhiteboard {
						a.OpenWhiteboard(doc.ID)
					} else {
						a.OpenNote(doc.ID)
					}
				}).Render(c)
				if doc.Kind == state.DocKindNote {
					design.NewMenuItem("hdm-pin-desktop").Icon("pin").Label("Pin to desktop").OnClick(func() {
						hs.closeMenus()
						a.PinNoteToDesktop(doc.ID)
					}).Render(c)
				}
				favItem := design.NewMenuItem("hdm-pin").Label(pinLabel).OnClick(func() {
					hs.closeMenus()
					a.toggleDocFavoriteWithFeedback(doc.Kind, doc.ID, doc.Pinned)
				})
				if doc.Pinned {
					favItem.Leading(func(c *ui.Context) {
						design.Icon(c, "star", 16, favoriteStarColor())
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
				design.NewMenuItem("hdm-delete").Icon("bin").Label("Move to Trash").Destructive(true).OnClick(func() {
					hs.closeMenus()
					if doc.Kind == state.DocKindWhiteboard {
						a.DeleteWhiteboardToTrash(doc.ID)
					} else {
						a.DeleteNoteToTrash(doc.ID)
					}
				}).Render(c)
			}).
			Absolute().
			Left(left).
			Top(top)
	})
}

func (a *App) renderHomeBatchMoveDialog(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	items []homeGalleryItem,
) {
	hs := a.homeState()
	if !hs.batchMoveOpen {
		return
	}
	selectedItems := hs.selectedItems(items)
	if len(selectedItems) == 0 {
		hs.batchMoveOpen = false
		return
	}

	// Exclude selected folders and their descendants from valid move destinations.
	blocked := make(map[string]bool)
	for _, it := range selectedItems {
		if it.Kind == homeItemFolder && it.Folder != nil {
			var mark func(n *folderTreeNode)
			mark = func(n *folderTreeNode) {
				if n == nil || blocked[n.Info.ID] {
					return
				}
				blocked[n.Info.ID] = true
				for _, ch := range n.Children {
					mark(ch)
				}
			}
			mark(it.Folder)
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

	folderTree := buildWorkspaceTree(snap.Folders, nil, nil)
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
	qLow := strings.ToLower(strings.TrimSpace(hs.batchMoveQuery))
	var rows []batchMoveRow
	isCurRoot := hasCommonParent && commonParent == ""
	if qLow == "" || strings.Contains("workspace (root)", qLow) || strings.Contains("home", qLow) {
		rows = append(rows, batchMoveRow{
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
				rows = append(rows, batchMoveRow{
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

	enabledIndices := make([]int, 0, len(rows))
	for i, r := range rows {
		if !r.isCurrent {
			enabledIndices = append(enabledIndices, i)
		}
	}
	if len(enabledIndices) == 0 {
		hs.batchMoveSelectedIdx = -1
	} else if hs.batchMoveSelectedIdx < 0 || hs.batchMoveSelectedIdx >= len(enabledIndices) {
		hs.batchMoveSelectedIdx = 0
	}
	stepBatchMove := func(delta int) {
		if len(enabledIndices) == 0 {
			return
		}
		hs.batchMoveSelectedIdx = (hs.batchMoveSelectedIdx + delta + len(enabledIndices)) % len(enabledIndices)
		hs.batchMoveScrollToSel = true
	}
	confirmBatchMove := func() {
		if hs.batchMoveSelectedIdx < 0 || hs.batchMoveSelectedIdx >= len(enabledIndices) {
			return
		}
		chosen := rows[enabledIndices[hs.batchMoveSelectedIdx]]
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
					keyUp := c.Shortcut(0, ui.KeyUp)
					keyDown := c.Shortcut(0, ui.KeyDown)
					keyEnter := c.Shortcut(0, ui.KeyEnter)
					if keyDown {
						stepBatchMove(1)
					} else if keyUp {
						stepBatchMove(-1)
					} else if keyEnter {
						confirmBatchMove()
						return
					}

					prevQ := hs.batchMoveQuery
					design.TextField(c, "home-bmove-filter", &hs.batchMoveQuery, "Search folders…",
						design.WithFieldSize(design.FieldSm),
						design.WithAutoFocus(hs.batchMoveFocus),
						design.WithOnSubmit(func(_ string) { confirmBatchMove() }),
					)
					hs.batchMoveFocus = false
					if hs.batchMoveQuery != prevQ {
						hs.batchMoveSelectedIdx = 0
						hs.batchMoveScrollToSel = true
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
									itemEl.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
									hs.batchMoveScrollToSel = false
								}
							}
						})
					})
				})
		})
	})
}

// --- 8. Miniature Note Content Preview Loader, Parser & Renderer ---

func (a *App) getOrLoadHomeNotePreview(noteID string, updatedAt int64) *notePreviewEntry {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return nil
	}
	hs := a.homeState()

	hs.previewMu.Lock()
	if entry, ok := hs.previewCache[id]; ok && entry != nil && entry.UpdatedAt == updatedAt {
		hs.touchPreviewLRULocked(id)
		hs.previewMu.Unlock()
		return entry
	}
	if loadingVer, loading := hs.previewLoading[id]; loading && loadingVer == updatedAt {
		stale := hs.previewCache[id]
		hs.previewMu.Unlock()
		return stale
	}
	stale := hs.previewCache[id]
	ops := a.st.NoteOps()
	if ops == nil {
		hs.previewMu.Unlock()
		return stale
	}
	hs.previewLoading[id] = updatedAt
	sem := hs.previewSem
	hs.previewMu.Unlock()

	go func() {
		if sem != nil {
			sem <- struct{}{}
			defer func() { <-sem }()
		}
		detail, err := ops.GetNote(context.Background(), id)
		var parsed *notePreviewEntry
		if err == nil && detail != nil {
			blocks, cover := parseHomeNotePreviewBlocks(detail.ContentJSON, homePreviewMaxBlocks)
			if cover == "" {
				cover = strings.TrimSpace(detail.CoverBlobHash)
			}
			parsed = &notePreviewEntry{
				UpdatedAt:     updatedAt,
				CoverBlobHash: cover,
				Blocks:        blocks,
			}
		}

		hs.previewMu.Lock()
		if hs.previewLoading[id] == updatedAt {
			delete(hs.previewLoading, id)
		}
		if parsed != nil {
			hs.putPreviewLRULocked(id, parsed)
		}
		hs.previewMu.Unlock()

		if parsed != nil && a.st != nil {
			a.st.Invalidate()
		}
	}()

	return stale
}

// preloadHomePreviewSync synchronously parses and caches a note's ContentJSON preview
// for deterministic headless rendering and tests.
func (a *App) preloadHomePreviewSync(noteID string) *notePreviewEntry {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return nil
	}
	detail, err := ops.GetNote(context.Background(), noteID)
	if err != nil || detail == nil {
		return nil
	}
	blocks, cover := parseHomeNotePreviewBlocks(detail.ContentJSON, homePreviewMaxBlocks)
	if cover == "" {
		cover = strings.TrimSpace(detail.CoverBlobHash)
	}
	entry := &notePreviewEntry{
		UpdatedAt:     detail.UpdatedAt,
		CoverBlobHash: cover,
		Blocks:        blocks,
	}
	hs := a.homeState()
	hs.previewMu.Lock()
	hs.putPreviewLRULocked(noteID, entry)
	hs.previewMu.Unlock()
	return entry
}

func (hs *homeViewState) touchPreviewLRULocked(noteID string) {
	for i, k := range hs.previewLRU {
		if k == noteID {
			if i == len(hs.previewLRU)-1 {
				return
			}
			hs.previewLRU = append(hs.previewLRU[:i], hs.previewLRU[i+1:]...)
			hs.previewLRU = append(hs.previewLRU, noteID)
			return
		}
	}
	hs.previewLRU = append(hs.previewLRU, noteID)
}

func (hs *homeViewState) putPreviewLRULocked(noteID string, entry *notePreviewEntry) {
	if hs.previewCache == nil {
		hs.previewCache = make(map[string]*notePreviewEntry, homePreviewCacheCap)
	}
	hs.previewCache[noteID] = entry
	hs.touchPreviewLRULocked(noteID)
	for len(hs.previewLRU) > homePreviewCacheCap {
		evict := hs.previewLRU[0]
		hs.previewLRU = hs.previewLRU[1:]
		delete(hs.previewCache, evict)
	}
}

type rawPreviewNode struct {
	Type    string           `json:"type"`
	Text    string           `json:"text,omitempty"`
	Attrs   map[string]any   `json:"attrs,omitempty"`
	Content []rawPreviewNode `json:"content,omitempty"`
}

func parseHomeNotePreviewBlocks(rawJSON json.RawMessage, limit int) ([]miniBlock, string) {
	if len(rawJSON) == 0 || limit <= 0 {
		return nil, ""
	}
	var root rawPreviewNode
	if err := json.Unmarshal(rawJSON, &root); err != nil {
		return nil, ""
	}
	blocks := make([]miniBlock, 0, min(limit, 8))
	var firstImage string
	collectHomeMiniBlocks(root.Content, &blocks, &firstImage, limit)
	return blocks, firstImage
}

func collectHomeMiniBlocks(nodes []rawPreviewNode, out *[]miniBlock, firstImg *string, limit int) {
	for _, n := range nodes {
		if len(*out) >= limit {
			return
		}
		switch n.Type {
		case "heading":
			txt := extractMiniInlineText(n)
			if txt == "" {
				continue
			}
			lvl := miniIntAttr(n.Attrs, "level", 2)
			*out = append(*out, miniBlock{Kind: miniHeading, Level: lvl, Text: truncateRunes(txt, 44)})

		case "toggleHeading", "toggleBlock":
			var sumText string
			for _, ch := range n.Content {
				if ch.Type == "toggleHeadingSummary" || ch.Type == "toggleBlockSummary" {
					sumText = extractMiniInlineText(ch)
				}
			}
			if sumText == "" {
				sumText = extractMiniInlineText(n)
			}
			if sumText != "" {
				lvl := miniIntAttr(n.Attrs, "level", 3)
				*out = append(*out, miniBlock{Kind: miniHeading, Level: lvl, Text: "▸ " + truncateRunes(sumText, 40)})
			}
			for _, ch := range n.Content {
				if len(*out) >= limit {
					return
				}
				if ch.Type == "toggleHeadingContent" || ch.Type == "toggleBlockContent" {
					collectHomeMiniBlocks(ch.Content, out, firstImg, limit)
				}
			}

		case "paragraph":
			txt := extractMiniInlineText(n)
			if txt == "" {
				continue
			}
			*out = append(*out, miniBlock{Kind: miniParagraph, Text: truncateRunes(txt, 96)})

		case "bulletList", "orderedList":
			for idx, li := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt := extractMiniInlineText(li)
				if txt == "" {
					continue
				}
				prefix := ""
				if n.Type == "orderedList" {
					prefix = fmt.Sprintf("%d. ", idx+1)
				}
				*out = append(*out, miniBlock{Kind: miniBullet, Text: prefix + truncateRunes(txt, 54)})
			}

		case "taskList":
			for idx, ti := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt := extractMiniInlineText(ti)
				if txt == "" {
					continue
				}
				checked, _ := ti.Attrs["checked"].(bool)
				*out = append(*out, miniBlock{Kind: miniTask, Checked: checked, Text: truncateRunes(txt, 50)})
			}

		case "blockquote":
			txt := extractMiniInlineText(n)
			if txt == "" {
				continue
			}
			*out = append(*out, miniBlock{Kind: miniQuote, Text: truncateRunes(txt, 74)})

		case "callout":
			txt := extractMiniInlineText(n)
			variant, _ := n.Attrs["variant"].(string)
			if strings.TrimSpace(variant) == "" {
				variant = "info"
			}
			if txt == "" {
				txt = "Note"
			}
			*out = append(*out, miniBlock{Kind: miniCallout, Variant: variant, Text: truncateRunes(txt, 64)})

		case "codeBlock":
			lang, _ := n.Attrs["language"].(string)
			codeTxt := extractMiniInlineText(n)
			lines := splitHomeExcerptLines(codeTxt, 2)
			preview := strings.Join(lines, "\n")
			if preview == "" {
				preview = "// " + strings.TrimSpace(lang)
			}
			*out = append(*out, miniBlock{Kind: miniCode, Variant: strings.TrimSpace(lang), Text: truncateRunes(preview, 72)})

		case "table":
			rows := min(len(n.Content), 3)
			if rows == 0 {
				continue
			}
			cols := 0
			cells := make([][]string, 0, rows)
			for r := 0; r < rows; r++ {
				rowNode := n.Content[r]
				if len(rowNode.Content) > cols {
					cols = len(rowNode.Content)
				}
				maxC := min(len(rowNode.Content), 3)
				rowTexts := make([]string, 0, maxC)
				for cIdx := 0; cIdx < maxC; cIdx++ {
					rowTexts = append(rowTexts, truncateRunes(extractMiniInlineText(rowNode.Content[cIdx]), 10))
				}
				cells = append(cells, rowTexts)
			}
			if cols < 2 {
				cols = 2
			}
			if cols > 3 {
				cols = 3
			}
			*out = append(*out, miniBlock{
				Kind:       miniTable,
				TableRows:  max(rows, 2),
				TableCols:  cols,
				TableCells: cells,
			})

		case "moteImage":
			sha, _ := n.Attrs["sha256"].(string)
			sha = strings.TrimSpace(sha)
			if sha != "" {
				if *firstImg == "" {
					*firstImg = sha
				}
				*out = append(*out, miniBlock{Kind: miniImage, BlobHash: sha})
			}

		case "horizontalRule":
			*out = append(*out, miniBlock{Kind: miniDivider})

		case "blockMath":
			latex, _ := n.Attrs["latex"].(string)
			latex = strings.TrimSpace(latex)
			if latex != "" {
				*out = append(*out, miniBlock{Kind: miniMath, Text: truncateRunes(latex, 36)})
			}

		case "moteWhiteboard":
			wbTitle, _ := n.Attrs["title"].(string)
			if strings.TrimSpace(wbTitle) == "" {
				wbTitle = "Embedded Canvas"
			}
			*out = append(*out, miniBlock{Kind: miniWhiteboard, Text: truncateRunes(wbTitle, 28)})

		case "htmlBlock":
			rawHTML, _ := n.Attrs["html"].(string)
			sum := tiptap.SummarizeHTMLBlock(rawHTML)
			if sum.Title != "" {
				*out = append(*out, miniBlock{Kind: miniHeading, Level: 3, Text: truncateRunes(sum.Title, 44)})
			} else if len(sum.Lines) > 0 {
				*out = append(*out, miniBlock{Kind: miniParagraph, Text: truncateRunes(sum.Lines[0], 68)})
			}

		case "columnList":
			for _, col := range n.Content {
				if len(*out) >= limit {
					return
				}
				collectHomeMiniBlocks(col.Content, out, firstImg, limit)
			}

		default:
			if len(n.Content) > 0 {
				collectHomeMiniBlocks(n.Content, out, firstImg, limit)
			}
		}
	}
}

func extractMiniInlineText(n rawPreviewNode) string {
	var b strings.Builder
	var walk func(node rawPreviewNode)
	walk = func(node rawPreviewNode) {
		switch node.Type {
		case "text":
			b.WriteString(node.Text)
		case "hardBreak":
			b.WriteByte(' ')
		case "inlineMath":
			if latex, _ := node.Attrs["latex"].(string); strings.TrimSpace(latex) != "" {
				b.WriteString(strings.TrimSpace(latex))
			}
		case "noteLink":
			lbl, _ := node.Attrs["label"].(string)
			if strings.TrimSpace(lbl) == "" {
				lbl, _ = node.Attrs["rawTarget"].(string)
			}
			if strings.TrimSpace(lbl) != "" {
				b.WriteString(strings.TrimSpace(lbl))
			}
		default:
			for i, ch := range node.Content {
				if i > 0 && (ch.Type == "paragraph" || ch.Type == "heading") && b.Len() > 0 {
					b.WriteByte(' ')
				}
				walk(ch)
			}
		}
	}
	walk(n)
	return strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
}

func miniIntAttr(attrs map[string]any, key string, fallback int) int {
	if attrs == nil {
		return fallback
	}
	switch v := attrs[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return fallback
	}
}

func splitHomeExcerptLines(raw string, maxLines int) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || maxLines <= 0 {
		return nil
	}
	parts := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	out := make([]string, 0, min(len(parts), maxLines))
	for _, p := range parts {
		ln := strings.TrimSpace(p)
		if ln == "" {
			continue
		}
		out = append(out, truncateRunes(ln, 76))
		if len(out) >= maxLines {
			break
		}
	}
	return out
}

func calloutHueForVariant(variant string) string {
	switch strings.ToLower(strings.TrimSpace(variant)) {
	case "warn", "warning", "amber", "yellow":
		return "orange"
	case "tip", "success", "green":
		return "green"
	case "danger", "error", "red":
		return "red"
	case "purple", "quote":
		return "purple"
	case "neutral", "gray":
		return "gray"
	default:
		return "blue"
	}
}

func (a *App) renderMiniNoteBlocks(
	c *ui.Context,
	keyPrefix string,
	blocks []miniBlock,
	maxBlocks int,
	compact bool,
) {
	bodySize := float32(9.5)
	headingSize := float32(10.5)
	if compact {
		bodySize = 8.5
		headingSize = 9.5
	}

	shown := 0
	for i, b := range blocks {
		if shown >= maxBlocks {
			break
		}
		k := fmt.Sprintf("%s-%d", keyPrefix, i)
		switch b.Kind {
		case miniHeading:
			fs := headingSize
			if b.Level >= 3 {
				fs = bodySize + 0.5
			}
			ui.Text(c, b.Text).Key(k).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(fs).
				FontWeight(600).
				FixedLineHeight(fs * 1.35).
				TextColor(design.Alpha(design.ColorForeground(), 0.92))
			shown++

		case miniParagraph:
			txt := b.Text
			if compact {
				txt = truncateRunes(txt, 72)
			}
			ui.Text(c, txt).Key(k).
				MaxLines(2).
				Font(theme.UIFamily()).
				FontSize(bodySize).
				FixedLineHeight(bodySize * 1.48).
				TextColor(design.ColorMutedForeground())
			shown++

		case miniBullet:
			ui.Row(c).Key(k).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(3, 3).Radius(1.5).Background(theme.TextPlaceholder()).Shrink(0)
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(bodySize - 0.5).
					FixedLineHeight((bodySize - 0.5) * 1.4).
					TextColor(design.ColorMutedForeground())
			})
			shown++

		case miniTask:
			ui.Row(c).Key(k).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
				box := ui.Box(c).Size(8, 8).Radius(2).Center().Shrink(0)
				if b.Checked {
					box.Background(theme.Primary()).Children(func() {
						design.Icon(c, "todo-check", 6, theme.Hex(theme.N00))
					})
				} else {
					box.Border(0.75, theme.TodoBox())
				}
				txtCol := design.ColorMutedForeground()
				if b.Checked {
					txtCol = theme.TodoDone()
				}
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(bodySize - 0.5).
					FixedLineHeight((bodySize - 0.5) * 1.4).
					TextColor(txtCol)
			})
			shown++

		case miniQuote:
			ui.Row(c).Key(k).FillWidth().Gap(6).AlignItems(ui.Stretch).Padding(1, 0).Children(func() {
				ui.Box(c).Width(2).Radius(1).Background(theme.QuoteBar()).Shrink(0)
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(bodySize - 0.5).
					FixedLineHeight((bodySize - 0.5) * 1.4).
					TextColor(design.ColorMutedForeground())
			})
			shown++

		case miniCallout:
			hue := calloutHueForVariant(b.Variant)
			bg, okBg := theme.CalloutBg("light-" + hue)
			if !okBg {
				bg = design.ColorMuted()
			}
			borderCol, okBd := theme.CalloutBorder(hue)
			if !okBd {
				borderCol = design.ColorBorder()
			}
			accentCol, okAc := theme.CalloutBorderSwatch(hue)
			if !okAc {
				accentCol = theme.Primary()
			}
			ui.Row(c).Key(k).FillWidth().Padding(4, 6).Gap(5).Radius(5).
				Background(bg).Border(0.5, borderCol).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(2.5, 10).Radius(1.25).Background(accentCol).Shrink(0)
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(bodySize - 0.5).
					FixedLineHeight((bodySize - 0.5) * 1.35).
					TextColor(design.ColorForeground())
			})
			shown++

		case miniCode:
			ui.Column(c).Key(k).FillWidth().Padding(4, 6).Radius(5).
				Background(theme.CodeBg()).Border(0.5, theme.CodeBorder()).Children(func() {
				ui.Text(c, b.Text).
					MaxLines(2).
					Font(theme.MonoFamily()).
					FontSize(8).
					FixedLineHeight(11).
					TextColor(theme.CodeText())
			})
			shown++

		case miniTable:
			if compact {
				continue
			}
			rows := max(b.TableRows, 2)
			cols := max(b.TableCols, 2)
			tableH := float32(rows)*12 + 2
			cells := b.TableCells
			hdrFill := theme.TableHeader()
			ruleCol := theme.TableLine()
			hdrInk := design.ColorForeground()
			cellInk := design.ColorMutedForeground()
			ui.Box(c).Key(k).FillWidth().Height(tableH).Radius(4).Clip().
				Draw(func(p *ui.Painter, r ui.Rect) {
					rowH := r.H / float32(rows)
					colW := r.W / float32(cols)
					p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: rowH}, hdrFill, 0)
					p.Stroke(r, ruleCol, 4, 0.75)
					for ri := 1; ri < rows; ri++ {
						y := r.Y + float32(ri)*rowH
						p.Line(r.X, y, r.X+r.W, y, 0.5, ruleCol)
					}
					for ci := 1; ci < cols; ci++ {
						x := r.X + float32(ci)*colW
						p.Line(x, r.Y, x, r.Y+r.H, 0.5, ruleCol)
					}
					for ri := 0; ri < rows && ri < len(cells); ri++ {
						for ci := 0; ci < cols && ci < len(cells[ri]); ci++ {
							val := strings.TrimSpace(cells[ri][ci])
							if val == "" {
								continue
							}
							col := cellInk
							if ri == 0 {
								col = hdrInk
							}
							p.Text(r.X+float32(ci)*colW+4, r.Y+float32(ri)*rowH+2, val, 7.5, col)
						}
					}
				})
			shown++

		case miniImage:
			if compact {
				continue
			}
			a.renderMiniImageThumb(c, k, b.BlobHash, 54)
			shown++

		case miniMath:
			ui.Row(c).Key(k).FillWidth().Padding(3, 6).Radius(4).
				Background(design.ColorMuted()).Justify(ui.Center).Children(func() {
				ui.Text(c, b.Text).
					SingleLine().
					Font(theme.MonoFamily()).
					FontSize(8.5).
					TextColor(design.ColorMutedForeground())
			})
			shown++

		case miniWhiteboard:
			ui.Row(c).Key(k).FillWidth().Padding(4, 6).Gap(4).Radius(5).
				Background(design.ColorMuted()).Border(0.5, design.ColorBorder()).AlignItems(ui.Center).Children(func() {
				design.Icon(c, "board", 9.5, design.ColorMutedForeground())
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(8.5).
					TextColor(design.ColorMutedForeground())
			})
			shown++

		case miniDivider:
			ui.Box(c).Key(k).FillWidth().Height(0.5).Margin(2, 0).Background(theme.LineDivider())
			shown++
		}
	}
}

func (a *App) renderMiniImageThumb(c *ui.Context, key, blobHash string, h float32) {
	bmp := a.st.GetBlobBitmap(blobHash, 320)
	box := ui.Box(c).Key(key).
		FillWidth().
		Height(h).
		Radius(6).
		Background(design.ColorMuted()).
		Border(0.5, design.ColorBorder()).
		Clip()
	box.Children(func() {
		if bmp != nil {
			ui.Image(c, bmp).Fill().Fit(ui.Cover)
		} else {
			ui.Row(c).Fill().Center().Children(func() {
				design.Icon(c, "image", 13, design.ColorMutedForeground())
			})
		}
	})
}

// --- 9. Live Whiteboard Thumbnail SVG Resolver & Dark-Mode Color Adapter ---

func (a *App) resolveHomeWhiteboardThumbSVG(doc state.DocItem, dark bool) *ui.SVG {
	rawSVG := strings.TrimSpace(doc.ThumbnailSVG)
	if rawSVG == "" {
		rawSVG = a.getOrGenerateHomeWhiteboardSVG(doc.ID, doc.UpdatedAt)
	}
	if rawSVG == "" {
		return nil
	}
	return a.ParsedWhiteboardThumbSVGVersioned(doc.ID, doc.UpdatedAt, rawSVG, dark, adaptHomeWhiteboardSVGForDark)
}

func (a *App) getOrGenerateHomeWhiteboardSVG(wbID string, updatedAt int64) string {
	id := strings.TrimSpace(wbID)
	if id == "" {
		return ""
	}
	hs := a.homeState()
	hs.wbSceneMu.Lock()
	if cached, ok := hs.wbThumbRaw[id]; ok && cached.UpdatedAt == updatedAt {
		hs.wbSceneMu.Unlock()
		return cached.RawSVG
	}
	if loadingVer, loading := hs.wbThumbLoading[id]; loading && loadingVer == updatedAt {
		stale := hs.wbThumbRaw[id].RawSVG
		hs.wbSceneMu.Unlock()
		return stale
	}
	stale := hs.wbThumbRaw[id].RawSVG
	ops := a.st.NoteOps()
	if ops == nil {
		hs.wbSceneMu.Unlock()
		return stale
	}
	hs.wbThumbLoading[id] = updatedAt
	hs.wbSceneMu.Unlock()

	go func() {
		svg := a.buildWhiteboardThumbnailSVGFromDB(id)
		hs.wbSceneMu.Lock()
		if hs.wbThumbLoading[id] == updatedAt {
			delete(hs.wbThumbLoading, id)
		}
		hs.wbThumbRaw[id] = wbThumbEntry{UpdatedAt: updatedAt, RawSVG: svg}
		hs.wbSceneMu.Unlock()
		if svg != "" && a.st != nil {
			a.st.Invalidate()
		}
	}()

	return stale
}

// preloadHomeWhiteboardThumbSync synchronously computes and caches a whiteboard's
// SceneToThumbnailSVG for deterministic headless rendering and tests.
func (a *App) preloadHomeWhiteboardThumbSync(wbID string) string {
	id := strings.TrimSpace(wbID)
	if id == "" {
		return ""
	}
	var updatedAt int64
	if sum, ok := a.st.FindWhiteboard(id); ok {
		updatedAt = sum.UpdatedAt
	}
	svg := a.buildWhiteboardThumbnailSVGFromDB(id)
	hs := a.homeState()
	hs.wbSceneMu.Lock()
	hs.wbThumbRaw[id] = wbThumbEntry{UpdatedAt: updatedAt, RawSVG: svg}
	hs.wbSceneMu.Unlock()
	return svg
}

func (a *App) buildWhiteboardThumbnailSVGFromDB(wbID string) string {
	ops := a.st.NoteOps()
	if ops == nil {
		return ""
	}
	wb, err := ops.GetWhiteboard(context.Background(), wbID)
	if err != nil || wb == nil {
		return ""
	}
	if strings.TrimSpace(wb.ThumbnailSVG) != "" {
		return strings.TrimSpace(wb.ThumbnailSVG)
	}
	scene := whiteboard.ParseScene(wb.SceneJSON)
	if len(scene.Elements) == 0 {
		return ""
	}
	snap := a.st.Snapshot()
	notesByID := make(map[string]noteops.NoteSummary, len(snap.Notes))
	for _, n := range snap.Notes {
		notesByID[n.ID] = n
	}
	return whiteboard.SceneToThumbnailSVG(scene, notesByID)
}

// adaptHomeWhiteboardSVGForDark remaps Mote Light whiteboard strokes, pastel fills,
// and sticky-note tones onto Dark-calibrated palette hues so SVG thumbnails read crisply in Dark mode.
func adaptHomeWhiteboardSVGForDark(svg string) string {
	return homeWhiteboardDarkReplacer.Replace(svg)
}

var homeWhiteboardDarkReplacer = strings.NewReplacer(
	// Ink & muted text
	"#0a0a0a", "#fafafa",
	"#0A0A0A", "#fafafa",
	"#171717", "#f5f5f5",
	"#1f2225", "#f5f5f5",
	"#1F2225", "#f5f5f5",
	"#737373", "#a1a1a1",
	"#64748b", "#94a3b8",
	"#64748B", "#94a3b8",
	// Borders
	"#e5e5e5", "#3a3a40",
	"#E5E5E5", "#3a3a40",
	"#dcdcdc", "#3f3f46",
	"#DCDCDC", "#3f3f46",
	// Accent strokes
	"#336df4", "#60a5fa",
	"#336DF4", "#60a5fa",
	"#10b981", "#34d399",
	"#10B981", "#34d399",
	"#d97706", "#fbbf24",
	"#D97706", "#fbbf24",
	"#e11d48", "#fb7185",
	"#E11D48", "#fb7185",
	"#7c3aed", "#a78bfa",
	"#7C3AED", "#a78bfa",
	// Calm pastel fills
	"#edf3ff", "#1e2c44",
	"#EDF3FF", "#1e2c44",
	"#eaf7f0", "#1c3328",
	"#EAF7F0", "#1c3328",
	"#fcf4e3", "#382f1e",
	"#FCF4E3", "#382f1e",
	"#fcecef", "#3a2229",
	"#FCECEF", "#3a2229",
	"#f3effd", "#2c233f",
	"#F3EFFD", "#2c233f",
	// Sticky note borders & text
	"#e8d896", "#5d502b",
	"#E8D896", "#5d502b",
	"#3f3415", "#f5e7b5",
	"#b2dfc6", "#315744",
	"#B2DFC6", "#315744",
	"#193b29", "#c5edd6",
	"#b5d4f5", "#314f73",
	"#B5D4F5", "#314f73",
	"#1a3454", "#c7e0fc",
	"#efc0c9", "#633743",
	"#EFC0C9", "#633743",
	"#4c1d28", "#f7cad3",
	"#dcd5c6", "#4e4941",
	"#DCD5C6", "#4e4941",
	"#332f28", "#e6dfd3",
)

// renderTagsIndexView renders the dedicated Option-A "# Tags" index / cloud view in the main content area
// so large tag collections stay spacious and searchable without crowding Workspace in the sidebar.
func (a *App) renderTagsIndexView(c *ui.Context, snap state.WorkspaceSnapshot, hs *homeViewState) {
	allTags := activeTagInfos(snap)
	sort.SliceStable(allTags, func(i, j int) bool {
		if allTags[i].Count != allTags[j].Count {
			return allTags[i].Count > allTags[j].Count
		}
		return strings.ToLower(allTags[i].Label) < strings.ToLower(allTags[j].Label)
	})

	q := strings.ToLower(strings.TrimSpace(strings.TrimLeft(hs.tagsQuery, "#")))
	filtered := make([]noteops.TagInfo, 0, len(allTags))
	for _, ti := range allTags {
		if q == "" || strings.Contains(strings.ToLower(ti.Label), q) {
			filtered = append(filtered, ti)
		}
	}

	tagCountLabel := fmt.Sprintf("%d tags", len(allTags))
	if len(allTags) == 1 {
		tagCountLabel = "1 tag"
	}

	ui.Box(c).Key("mote-tags-index-root").Fill().Children(func() {
		sc := ui.Scroll(c).Key("calm-tags-scroll").TrackScroll(&hs.scroll).Fill()
		design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
		sc.Children(func() {
			ui.Column(c).Key("calm-tags-outer").
				FillWidth().
				AlignItems(ui.Center).
				Padding(16, 32, 48, 32).
				Children(func() {
					ui.Column(c).Key("calm-tags-inner").
						FillWidth().
						MaxWidth(1040).
						Gap(22).
						Children(func() {
							// 1. Calm Header Row
							ui.Row(c).Key("tags-index-header").
								FillWidth().
								AlignItems(ui.Center).
								Justify(ui.SpaceBetween).
								Gap(12).
								Wrap().
								Children(func() {
									ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
										design.Icon(c, "hash", 18, design.ColorMutedForeground())
										ui.Text(c, "Tags").
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(20).
											FontWeight(600).
											FixedLineHeight(26).
											TextColor(design.ColorForeground())
										ui.Text(c, tagCountLabel).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											FixedLineHeight(design.TextXSLine).
											TextColor(design.ColorMutedForeground())
									})

									if len(allTags) > 0 {
										fieldEl := design.NewField("tags-index-filter").
											Size(design.FieldSm).
											LeadingIcon("search").
											Render(c, func(c *ui.Context) {
												ui.TextInputBase(c.Key("tags-index-filter:input"), &hs.tagsQuery).
													Label("Filter tags").
													Grow(1).
													MinWidth(0).
													Font(theme.UIFamily()).
													FontSize(design.TextXS).
													TextColor(design.ColorForeground()).
													Placeholder("Filter tags…").
													PlaceholderColor(design.ColorPlaceholder()).
													CaretColor(theme.Caret()).
													SelectionColor(theme.Selection()).
													FocusRing(false)
												if strings.TrimSpace(hs.tagsQuery) != "" {
													clr := ui.ButtonBase(c.Key("tags-filter-clear")).
														Label("Clear tag search").
														Size(18, 18).
														Radius(design.RadiusPill).
														Center().
														Shrink(0).
														FocusRing(false).
														Cursor(ui.CursorPointer).
														OnClick(func() { hs.tagsQuery = "" })
													clr.Children(func() {
														design.Icon(c, "x", 11, design.ColorMutedForeground())
													})
												}
											})
										fieldEl.Width(224).Height(32)
									}
								})

							// 2. Empty States or Wrapping Chromatic Tag Cloud
							if len(allTags) == 0 {
								ui.Column(c).Key("tags-index-empty").
									FillWidth().
									Padding(72, 24).
									AlignItems(ui.Center).
									Gap(10).
									Children(func() {
										design.Icon(c, "hash", 28, design.ColorPlaceholder())
										ui.Text(c, "No tags yet").
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(15).
											FontWeight(600).
											TextColor(design.ColorForeground())
										ui.Text(c, "Add #tags inside any note to connect ideas across folders.").
											Font(theme.UIFamily()).
											FontSize(design.TextSM).
											TextColor(design.ColorMutedForeground())
									})
								return
							}

							if len(filtered) == 0 {
								ui.Column(c).Key("tags-index-no-match").
									FillWidth().
									Padding(56, 24).
									AlignItems(ui.Center).
									Gap(10).
									Children(func() {
										ui.Text(c, "No matching tags").
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(15).
											FontWeight(600).
											TextColor(design.ColorForeground())
										design.OutlineButton("tags-clear-empty-btn").
											Size(design.ButtonSm).
											Label("Clear filter").
											OnClick(func() { hs.tagsQuery = "" }).
											Render(c)
									})
								return
							}

							ui.Row(c).Key("tags-index-cloud").
								FillWidth().
								Wrap().
								Gap(10).
								AlignItems(ui.Center).
								Children(func() {
									for _, ti := range filtered {
										tagName := ti.Label
										tagCount := ti.Count
										tagBg, tagFg, tagDot := design.TagColors(tagName, ti.Color)
										isRenaming := strings.EqualFold(hs.renamingTag, tagName)

										if isRenaming {
											editMinW := max(float32(124), hs.tagMenuRect.W)
											editPill := ui.Row(c).Key("tags-cloud-rename-"+tagName).
												Height(36).
												MinWidth(editMinW).
												Padding(0, 10, 0, 12).
												Radius(design.RadiusPill).
												Gap(6).
												AlignItems(ui.Center).
												Background(design.ColorSurfaceCard()).
												Border(1, design.ColorRing()).
												Transition(design.WithMotion(c, design.TransitionColors()))
											design.ApplyShadows(editPill, design.ShadowXs())
											editPill.Children(func() {
												design.Icon(c, "hash", 13.5, tagDot)
												inp := ui.TextInputBase(c.Key("tags-rename-input-"+tagName), &hs.renameTagDraft).
													Label("Rename tag").
													Width(124).
													Height(24).
													Font(theme.UIFamily()).
													FontSize(13.5).
													FontWeight(500).
													TextColor(design.ColorForeground()).
													CaretColor(theme.Caret()).
													SelectionColor(theme.Selection()).
													FocusRing(false)
												justFocused := false
												if hs.renameTagFocus {
													inp.Focus()
													hs.renameTagFocus = false
													justFocused = true
												}
												commitRename := func() {
													oldN := hs.renamingTag
													draftN := strings.TrimSpace(strings.TrimLeft(hs.renameTagDraft, "#"))
													hs.renamingTag = ""
													hs.renameTagDraft = ""
													if draftN != "" && draftN != oldN {
														a.renameWorkspaceTagWithUndo(oldN, draftN)
													} else {
														a.st.Invalidate()
													}
												}
												if inp.Shortcut(0, ui.KeyEscape) {
													hs.renamingTag = ""
													hs.renameTagDraft = ""
													a.st.Invalidate()
												} else if inp.Submitted() {
													commitRename()
												} else if !justFocused && inp.FocusLeft() {
													commitRename()
												}
											})
											continue
										}

										pill := ui.Row(c).Key("tags-cloud-pill-"+tagName).
											Height(36).
											Padding(0, 8, 0, 12).
											Radius(design.RadiusPill).
											Gap(6).
											AlignItems(ui.Center).
											Background(design.ColorSurfaceCard()).
											Border(0.75, design.ColorCardBorder()).
											Transition(design.WithMotion(c, design.TransitionColors()))
										design.ApplyShadows(pill, design.ShadowXs())
										pillHovered := pill.Hovered() || (hs.tagMenuOpen && strings.EqualFold(hs.tagMenuName, tagName))
										if pillHovered {
											pill.Background(tagBg).Border(0.75, design.Alpha(tagDot, 0.35))
										}
										if pill.RightClicked() {
											hs.closeMenus()
											hs.tagMenuOpen = true
											hs.tagMenuName = tagName
											hs.tagMenuRect = pill.Bounds()
											a.st.Invalidate()
										}
										pill.Children(func() {
											openBtn := ui.ButtonBase(c.Key("tags-cloud-open-" + tagName)).
												Label("#" + tagName).
												Height(34).
												Row().
												Gap(7).
												AlignItems(ui.Center).
												FocusRing(false).
												Cursor(ui.CursorPointer).
												OnClick(func() { a.OpenTag(tagName) })
											openBtn.Children(func() {
												design.Icon(c, "hash", 13.5, tagDot)
												textCol := design.ColorForeground()
												if pillHovered {
													textCol = tagFg
												}
												ui.Text(c, tagName).
													SingleLine().
													Font(theme.UIFamily()).
													FontSize(13.5).
													FontWeight(500).
													TextColor(textCol)
												ui.Text(c, fmt.Sprintf("%d", tagCount)).
													SingleLine().
													Padding(1, 6).
													Radius(design.RadiusPill).
													Background(design.ColorSurfaceSubtle()).
													Font(theme.UIFamily()).
													FontSize(11).
													FontWeight(500).
													TextColor(design.ColorMutedForeground())
											})

											// Reserved 20x20 delete control for 0pt hover jitter and 1-click Undo deletion.
											delBtn := ui.ButtonBase(c.Key("tags-cloud-del-" + tagName)).
												Label("Delete #" + tagName).
												Tooltip("Delete #" + tagName).
												Size(20, 20).
												Radius(design.RadiusPill).
												Center().
												FocusRing(false).
												Cursor(ui.CursorPointer).
												Shrink(0).
												OnClick(func() {
													a.deleteWorkspaceTagWithUndo(tagName)
												})
											delCol := design.Alpha(design.ColorMutedForeground(), 0.42)
											if delBtn.Hovered() {
												delBtn.Background(design.ColorDestructiveSoft())
												delCol = design.ColorDestructive()
											} else if pillHovered {
												delCol = design.Alpha(tagFg, 0.8)
											}
											delBtn.Children(func() {
												design.Icon(c, "x", 11.5, delCol)
											})
										})
									}
								})
						})
				})
		})

		if hs.tagMenuOpen && hs.tagMenuName != "" {
			menuTag := hs.tagMenuName
			left, top, fitH, _ := placePopover(c, hs.tagMenuRect, design.AlignStart, 184, 128, 220)
			ui.Overlay(c, func() {
				design.NewPopover("tags-ctx-menu").
					Menu().
					Width(184).
					Fit(fitH).
					OnClickOutside(func() {
						hs.tagMenuOpen = false
						hs.tagMenuName = ""
						a.st.Invalidate()
					}).
					Render(c, func(c *ui.Context) {
						design.NewMenuItem("tag-ctx-open").
							Icon("hash").
							Label("Open #" + truncateRunes(menuTag, 18)).
							OnClick(func() {
								hs.tagMenuOpen = false
								hs.tagMenuName = ""
								a.OpenTag(menuTag)
							}).
							Render(c)
						design.NewMenuItem("tag-ctx-rename").
							Icon("pencil").
							Label("Rename tag…").
							OnClick(func() {
								hs.tagMenuOpen = false
								hs.tagMenuName = ""
								hs.renamingTag = menuTag
								hs.renameTagDraft = menuTag
								hs.renameTagFocus = true
								a.st.Invalidate()
							}).
							Render(c)
						design.MenuSeparator(c)
						design.NewMenuItem("tag-ctx-delete").
							Icon("trash-2").
							Label("Delete tag").
							Destructive(true).
							OnClick(func() {
								hs.tagMenuOpen = false
								hs.tagMenuName = ""
								a.deleteWorkspaceTagWithUndo(menuTag)
							}).
							Render(c)
					}).
					Absolute().Left(left).Top(top)
			})
		}
	})
}

func (a *App) validHomeNote(snap state.WorkspaceSnapshot, prefs state.UIPrefs) (noteops.NoteSummary, bool) {
	id := strings.TrimSpace(prefs.HomeNoteID)
	if id == "" {
		return noteops.NoteSummary{}, false
	}
	for _, n := range snap.Notes {
		if n.ID == id && n.DeletedAt == nil {
			return n, true
		}
	}
	return noteops.NoteSummary{}, false
}

// renderPinnedHomeNoteView renders the user's custom pinned Home note directly beneath
// the unified single-row Home Topbar (zero stacked double header).
func (a *App) renderPinnedHomeNoteView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	hs *homeViewState,
	homeNote noteops.NoteSummary,
) {
	if a.activeNoteID != homeNote.ID {
		a.ensureNoteLoaded(homeNote.ID, false)
	}
	_ = hs

	// Live editable Home note surface (supports HTML blocks, checklists, links, comments).
	ui.Box(c).Key("mote-home-pinned-root").
		Fill().
		Transition(design.WithMotion(c, design.TransitionRouteFade())).
		Children(func() {
			a.renderNoteView(c, snap, prefs, homeNote.ID)
		})
}
