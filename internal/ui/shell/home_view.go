package shell

import (
	"container/list"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	homePreviewCacheCap      = 1024
	homePreviewCacheMaxBytes = 16 << 20 // 16 MiB soft memory cap for parsed note previews
	homePreviewFailBackoff   = 10 * time.Second
	homePreviewFailPruneCap  = 256
	homePreviewConcurrency   = 4
	homeWBThumbConcurrency   = 4
	homePreviewMaxBlocks     = 10
	homeGridGap              = float32(20)
	homeListRowH             = float32(40)
	homeGridVirtThreshold    = 16
	homeListVirtThreshold    = 24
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
	selVer               uint64
	lastPrunedSelSnapVer uint64
	lastPrunedSelHidden  bool
	lastPrunedSelCtxKey  string
	lastPrunedSelTab     homeTabMode
	lastPrunedSelVer     uint64
	lastPrunedSelLen     int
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

	tagMenuOpen     bool
	tagMenuName     string
	tagMenuRect     ui.Rect
	renamingTag     string
	renameTagDraft  string
	renameTagFocus  bool
	renameTagHandle ui.Handle

	hoveredCardKey  string
	hoveredRowKey   string
	sortMenuIdx     int
	kbNavActive     bool
	kbFocusKey      string
	kbFocusIdxHint  int
	kbScrollToFocus bool

	folderSprings        map[string]*folderSpringFx
	lastPrunedSpringsVer uint64

	previewMu      sync.Mutex
	previewCache   map[string]*notePreviewEntry
	previewLRU     *list.List               // front = LRU, back = MRU; values are homePreviewLRUItem
	previewLRUIdx  map[string]*list.Element // noteID -> element in previewLRU
	previewBytes   int64
	previewFailed  map[string]homePreviewFailEntry
	previewLoading map[string]int64
	previewSem     chan struct{}
	previewGen     uint64
	previewNow     func() time.Time // optional clock override for tests; defaults to time.Now

	scroll           ui.ScrollState
	actionRowH       float32
	controlsInTopBar bool
	lastItemCount    int
	lastItemCtxKey   string

	wbSceneMu      sync.Mutex
	wbThumbRaw     map[string]wbThumbEntry
	wbThumbLRU     []string
	wbThumbLoading map[string]int64
	wbThumbSem     chan struct{}
	wbThumbGen     uint64

	// Version-keyed cache for built Home/Folder/Tag mixed gallery items (including manual sort).
	cachedItemsVer     uint64
	cachedItemsHidden  bool
	cachedItemsCtxKey  string
	cachedItemsTab     homeTabMode
	cachedItemsSort    string
	cachedItemsSortDir homeSortDir
	cachedItemsManLen  int
	cachedItemsManHash uint64
	cachedItems        []homeGalleryItem
}

const wbThumbCacheCap = 64

func hashManualOrder(order []string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for _, s := range order {
		for i := 0; i < len(s); i++ {
			h ^= uint64(s[i])
			h *= prime64
		}
		h ^= 0xff
		h *= prime64
	}
	return h
}

var homeViewStates sync.Map // *App -> *homeViewState

func (a *App) homeState() *homeViewState {
	if v, ok := homeViewStates.Load(a); ok {
		return v.(*homeViewState)
	}
	hs := &homeViewState{
		tab:            homeTabAll,
		sortDir:        sortDirDesc,
		kbFocusIdxHint: -1,
		selectedKeys:   make(map[string]bool),
		folderSprings:  make(map[string]*folderSpringFx),
		previewCache:   make(map[string]*notePreviewEntry, homePreviewCacheCap),
		previewLRU:     list.New(),
		previewLRUIdx:  make(map[string]*list.Element, homePreviewCacheCap),
		previewFailed:  make(map[string]homePreviewFailEntry),
		previewLoading: make(map[string]int64),
		previewSem:     make(chan struct{}, homePreviewConcurrency),
		wbThumbRaw:     make(map[string]wbThumbEntry),
		wbThumbLoading: make(map[string]int64),
		wbThumbSem:     make(chan struct{}, homeWBThumbConcurrency),
	}
	actual, _ := homeViewStates.LoadOrStore(a, hs)
	return actual.(*homeViewState)
}

func (hs *homeViewState) now() time.Time {
	if hs != nil && hs.previewNow != nil {
		return hs.previewNow()
	}
	return time.Now()
}

func (hs *homeViewState) clearPreviewCache() {
	if hs == nil {
		return
	}
	hs.previewMu.Lock()
	hs.previewGen++
	clear(hs.previewCache)
	if hs.previewLRU != nil {
		hs.previewLRU.Init()
	}
	clear(hs.previewLRUIdx)
	hs.previewBytes = 0
	clear(hs.previewFailed)
	clear(hs.previewLoading)
	hs.previewMu.Unlock()
}

func (hs *homeViewState) clearWBThumbCache() {
	if hs == nil {
		return
	}
	hs.wbSceneMu.Lock()
	hs.wbThumbGen++
	clear(hs.wbThumbRaw)
	clear(hs.wbThumbLRU)
	hs.wbThumbLRU = nil
	clear(hs.wbThumbLoading)
	hs.wbSceneMu.Unlock()
}

// clearHomeSidebarCaches drops cached Home previews (LRU index, tracked byte total, and
// negative retry backoff entries), raw Home whiteboard thumbnails, Sidebar favorite/tree row
// caches, and Hidden Space browse/trash caches. Safe to call on a nil or partially initialized App.
func (a *App) clearHomeSidebarCaches() {
	if a == nil {
		return
	}
	if v, ok := homeViewStates.Load(a); ok {
		hs := v.(*homeViewState)
		hs.clearPreviewCache()
		hs.clearWBThumbCache()
		clear(hs.cachedItems)
		hs.cachedItems = nil
		hs.cachedItemsVer = 0
		clear(hs.folderSprings)
	}
	if v, ok := sidebarViewStates.Load(a); ok {
		sbs := v.(*sidebarViewState)
		sbs.lastFavDocs = nil
		clear(sbs.flatRows)
		sbs.flatRows = nil
		sbs.flatTotalH = 0
		sbs.flatVer = 0
		sbs.flatOpenValid = false
		sbs.folderOpenVer++
		sbs.filtered = sbFilteredCache{}
	}
	a.clearHiddenViewCaches()
}

// --- Main Home / Folder Entry Point ---

// renderHomeView renders Mote's 1:1 Mote Home / Folder gallery, spring pocket folders,
// 5:6 miniature document & whiteboard cards, Finder-style list view, and floating batch toolbar.
func (a *App) renderHomeView(c *ui.Context) {
	var (
		snap  state.WorkspaceSnapshot
		prefs state.UIPrefs
	)
	if a.hasFrameSnap {
		snap = a.frameSnap
		prefs = a.framePrefs
	} else {
		snap = a.st.Snapshot()
		prefs = a.st.Prefs()
	}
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
		hs.scroll = ui.ScrollState{}
		hs.tab = homeTabAll
		hs.exitBatchMode()
		hs.closeMenus()
		hs.hoveredCardKey = ""
		hs.hoveredRowKey = ""
		hs.kbNavActive = false
		hs.kbFocusKey = ""
		hs.kbFocusIdxHint = -1
		hs.kbScrollToFocus = false
		hs.renamingTag = ""
		hs.renameTagDraft = ""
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
	if snap.Version > 0 && hs.lastPrunedSpringsVer != snap.Version {
		hs.lastPrunedSpringsVer = snap.Version
		if len(hs.folderSprings) > 0 {
			for id := range hs.folderSprings {
				if _, ok := tree.ByID[id]; !ok {
					delete(hs.folderSprings, id)
				}
			}
		}
	}

	var (
		isFolderView     bool
		isTagView        bool
		activeTag        string
		folderTitle      string
		folderCountLabel string
		folderMiss       bool
		subFolders       []*folderTreeNode
		filterOpts       state.DocFilterOptions
		curFolder        *string
	)

	if target.Kind == state.NavTag && strings.TrimSpace(target.ID) != "" {
		isTagView = true
		activeTag = strings.TrimSpace(strings.TrimLeft(target.ID, "#"))
		filterOpts.Tag = activeTag
	} else if target.Kind == state.NavFolder && strings.TrimSpace(target.ID) != "" {
		isFolderView = true
		if node, ok := tree.ByID[target.ID]; ok {
			folderTitle = node.Info.Name
			folderCountLabel = folderDisplayCountLabel(idx, node.Info.ID)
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
	var manHash uint64
	if sortMode == state.SortModeManual {
		manHash = hashManualOrder(prefs.ManualOrder)
	}
	canUseCache := snap.Version > 0 && !folderMiss &&
		hs.cachedItemsVer == snap.Version &&
		hs.cachedItemsHidden == snap.IncludesHidden &&
		hs.cachedItemsCtxKey == contextKey &&
		hs.cachedItemsTab == hs.tab &&
		hs.cachedItemsSort == sortMode &&
		hs.cachedItemsSortDir == hs.sortDir &&
		hs.cachedItemsManLen == len(prefs.ManualOrder) &&
		hs.cachedItemsManHash == manHash
	if canUseCache {
		items = hs.cachedItems
	} else {
		var docs []state.DocItem
		var colsList []model.Database
		if !folderMiss {
			switch {
			case isTagView:
				docs = state.FilterUnifiedDocs(state.BuildAllActiveNoteDocs(snap), filterOpts)
			case isFolderView:
				if curFolder != nil {
					docs = idx.docsByFolder[*curFolder]
					colsList = idx.colsByFolder[*curFolder]
				}
			case hs.tab == homeTabFavorites:
				docs = idx.favDocs
			default:
				docs = idx.docsByFolder[""]
				colsList = idx.colsByFolder[""]
			}
		}

		items = buildHomeMixedItems(subFolders, colsList, docs, sortMode, hs.sortDir, prefs.ManualOrder)
		if snap.Version > 0 && !folderMiss {
			hs.cachedItemsVer = snap.Version
			hs.cachedItemsHidden = snap.IncludesHidden
			hs.cachedItemsCtxKey = contextKey
			hs.cachedItemsTab = hs.tab
			hs.cachedItemsSort = sortMode
			hs.cachedItemsSortDir = hs.sortDir
			hs.cachedItemsManLen = len(prefs.ManualOrder)
			hs.cachedItemsManHash = manHash
			hs.cachedItems = items
		}
	}

	// Prune batch selections that disappeared due to deletes, tab switches, or folder switches.
	hs.lastItemCount = len(items)
	hs.lastItemCtxKey = contextKey
	if len(hs.selectedKeys) > 0 {
		pruneCacheHit := snap.Version > 0 &&
			hs.lastPrunedSelSnapVer == snap.Version &&
			hs.lastPrunedSelHidden == snap.IncludesHidden &&
			hs.lastPrunedSelCtxKey == contextKey &&
			hs.lastPrunedSelTab == hs.tab &&
			hs.lastPrunedSelVer == hs.selVer &&
			hs.lastPrunedSelLen == len(hs.selectedKeys)
		if !pruneCacheHit {
			present := make(map[string]struct{}, len(items))
			for _, it := range items {
				present[it.Key] = struct{}{}
			}
			for k := range hs.selectedKeys {
				if _, ok := present[k]; !ok {
					delete(hs.selectedKeys, k)
					hs.selVer++
				}
			}
			hs.lastPrunedSelSnapVer = snap.Version
			hs.lastPrunedSelHidden = snap.IncludesHidden
			hs.lastPrunedSelCtxKey = contextKey
			hs.lastPrunedSelTab = hs.tab
			hs.lastPrunedSelVer = hs.selVer
			hs.lastPrunedSelLen = len(hs.selectedKeys)
		}
	}

	cols, cardW, cardH := a.computeHomeGridMetrics(c, prefs)
	a.handleHomeKeyboardNav(c, items, viewMode, cols, folderMiss)
	selectedList := hs.selectedItems(items)
	selectedListVer := hs.selVer
	// Always keep the floating Select toolbar visible while batch mode is active
	// (even at 0 selected) so "Deselect all" never traps the user without Cancel.
	showBatchBar := hs.batchMode

	// Root relative frame transparent over the edge-to-edge Tahoe prism-aurora stage.
	ui.Box(c).Key("mote-home-root").Fill().Children(func() {
		sc := ui.Scroll(c).Key("calm-home-scroll").TrackScroll(&hs.scroll).Fill()
		design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
		sc.ScrollbarInsets(HeaderH+14, design.ScrollPad, design.ScrollEndsFor(design.ScrollWindowR), design.ScrollPad)
		sc.Children(func() {
			bottomPad := float32(48)
			if showBatchBar {
				bottomPad = 92
			}
			ui.Column(c).Key("calm-home-outer").
				FillWidth().
				AlignItems(ui.Center).
				Padding(HeaderH+22, 32, bottomPad, 32).
				Children(func() {
					ui.Column(c).Key("calm-home-inner").
						FillWidth().
						MaxWidth(1120).
						Gap(20).
						Children(func() {
							// 1. Narrow-window / inline-tag-rename fallback action row. On standard desktop
							// widths, browse controls merge directly into the single floating topbar row.
							if !hs.controlsInTopBar {
								actionWrap := ui.Box(c).Key("home-action-row-wrap").FillWidth().Shrink(0)
								fade := float32(1)
								if hs.scroll.Y > 2 {
									fade = max(float32(0), min(float32(1), 1-(hs.scroll.Y-2)/22))
								}
								if fade <= 0 && !hs.sortMenuOpen && hs.renamingTag == "" {
									spacerH := hs.actionRowH
									if spacerH <= 0 {
										spacerH = 34
									}
									actionWrap.Height(spacerH).IgnoreInput(true)
								} else {
									if h := actionWrap.Bounds().H; h > 0 {
										hs.actionRowH = h
									}
									if fade < 1 {
										actionWrap.Opacity(fade)
										if fade < 0.15 {
											actionWrap.IgnoreInput(true)
										}
									}
									actionWrap.Children(func() {
										a.renderHomeActionRow(c, isFolderView, isTagView, activeTag, folderTitle, folderCountLabel, sortMode, viewMode, len(items))
									})
								}
							}

							// 2. Folder missing / Empty state / Unified Grid or Finder-style List
							if folderMiss {
								a.renderHomeFolderMissingState(c, snap, prefs)
								return
							}
							if len(items) == 0 {
								a.renderHomeEmptyState(c, snap, prefs, isFolderView, isTagView, activeTag, hs.tab, curFolder)
								return
							}
							if viewMode == state.HomeViewList {
								ui.Box(c).Key("home-stage:list").
									FillWidth().
									Children(func() {
										a.renderHomeListView(c, snap, items, len(selectedList), sortMode)
									})
							} else {
								ui.Box(c).Key("home-stage:grid").
									FillWidth().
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
					a.renderHomeBatchToolbar(c, items, selectedList, viewMode)
				}
			})
	})

	// 4. Floating design.Popover menus & Batch Move design.Dialog
	a.renderHomeSortMenuOverlay(c, sortMode)
	a.renderHomeCardMenuOverlay(c, snap)
	if hs.batchMoveOpen && hs.selVer != selectedListVer {
		selectedList = hs.selectedItems(items)
	}
	a.renderHomeBatchMoveDialog(c, snap, selectedList)
}

func (a *App) homeAvailableWidth(c *ui.Context, prefs state.UIPrefs) float32 {
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 1280
	}
	availW := winW
	if !prefs.SidebarCollapsed && !a.focusMode {
		availW -= a.sidebarWidth + 10
	}
	return availW
}

func (a *App) handleHomeKeyboardNav(c *ui.Context, items []homeGalleryItem, viewMode string, cols int, folderMiss bool) {
	hs := a.homeState()
	if folderMiss || len(items) == 0 {
		hs.kbNavActive = false
		hs.kbFocusKey = ""
		hs.kbFocusIdxHint = -1
		hs.kbScrollToFocus = false
		return
	}
	if a.hasBlockingDialog() || a.hasOpenMenus() || a.isSidebarHoverOpen() ||
		c.FocusTakesText() || a.inlineRenameKind != rowMenuNone || a.inlineCreateFolderActive {
		return
	}
	if hs.batchMode && c.Shortcut(ui.Cmd, ui.KeyA) {
		if len(hs.selectedKeys) == len(items) {
			clear(hs.selectedKeys)
		} else {
			for _, it := range items {
				hs.selectedKeys[it.Key] = true
			}
		}
		hs.selVer++
		a.st.Invalidate()
		return
	}
	findCurIdx := func() int {
		if !hs.kbNavActive || hs.kbFocusKey == "" {
			return -1
		}
		if h := hs.kbFocusIdxHint; h >= 0 && h < len(items) && items[h].Key == hs.kbFocusKey {
			return h
		}
		for i, it := range items {
			if it.Key == hs.kbFocusKey {
				hs.kbFocusIdxHint = i
				return i
			}
		}
		hs.kbFocusIdxHint = -1
		hs.kbFocusKey = ""
		hs.kbNavActive = false
		return -1
	}
	step := max(1, cols)
	isList := viewMode == state.HomeViewList
	nextIdx := -2
	var enterIdx int
	switch {
	case c.Shortcut(0, ui.KeyDown):
		curIdx := findCurIdx()
		if curIdx < 0 {
			nextIdx = 0
		} else if isList {
			nextIdx = min(len(items)-1, curIdx+1)
		} else {
			nextIdx = min(len(items)-1, curIdx+step)
		}
	case c.Shortcut(0, ui.KeyUp):
		curIdx := findCurIdx()
		if curIdx < 0 {
			nextIdx = len(items) - 1
		} else if isList {
			nextIdx = max(0, curIdx-1)
		} else {
			nextIdx = max(0, curIdx-step)
		}
	case !isList && c.Shortcut(0, ui.KeyRight):
		curIdx := findCurIdx()
		if curIdx < 0 {
			nextIdx = 0
		} else {
			nextIdx = min(len(items)-1, curIdx+1)
		}
	case !isList && c.Shortcut(0, ui.KeyLeft):
		curIdx := findCurIdx()
		if curIdx < 0 {
			nextIdx = len(items) - 1
		} else {
			nextIdx = max(0, curIdx-1)
		}
	case hs.kbNavActive && func() bool { enterIdx = findCurIdx(); return enterIdx >= 0 }() && c.Shortcut(0, ui.KeyEnter):
		it := items[enterIdx]
		if hs.batchMode {
			hs.toggleSelected(it.Key)
			a.st.Invalidate()
			return
		}
		switch it.Kind {
		case homeItemFolder:
			if it.Folder != nil {
				a.OpenFolder(it.Folder.Info.ID)
			}
		case homeItemCollection:
			a.OpenCollection(it.Collection.ID)
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				a.OpenWhiteboard(it.Doc.ID)
			} else {
				a.OpenNote(it.Doc.ID)
			}
		}
		return
	}
	if nextIdx >= 0 && nextIdx < len(items) {
		hs.kbNavActive = true
		hs.kbFocusKey = items[nextIdx].Key
		hs.kbFocusIdxHint = nextIdx
		hs.kbScrollToFocus = true
		a.st.Invalidate()
	}
}

func (a *App) computeHomeGridMetrics(c *ui.Context, prefs state.UIPrefs) (cols int, cardW, cardH float32) {
	availW := a.homeAvailableWidth(c, prefs)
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
			if (ai.Kind == homeItemFolder) != (aj.Kind == homeItemFolder) {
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
		// Keep folders cleanly grouped before documents/collections while preserving strict weak ordering.
		if (ai.Kind == homeItemFolder) != (aj.Kind == homeItemFolder) {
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
	folderCountLabel string,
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
					_, _, tagDot := a.resolveTagColors(a.st.Snapshot(), activeTag)
					if strings.EqualFold(hs.renamingTag, activeTag) {
						editRow := ui.Row(c).Key("home-tag-rename-wrap").
							Height(32).
							Padding(0, 10, 0, 10).
							Radius(design.SurfaceRadiusControl()).
							Gap(6).
							AlignItems(ui.Center).
							Cursor(ui.CursorText)
						design.ApplyFieldSurface(editRow, editRow.Hovered(), true, false)
						var renameIn ui.Element
						editRow.Children(func() {
							design.Icon(c, "hash", 16, tagDot)
							inp := ui.TextInputBase(c.Key("home-tag-rename-input-"+activeTag), &hs.renameTagDraft).
								Label("Rename tag").
								Width(160).
								Height(24).
								Font(theme.UIFamily()).
								FontSize(16).
								FontWeight(600).
								TextColor(design.ColorForeground()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false)
							renameIn = inp
							inp.Bind(&hs.renameTagHandle)
							justFocused := false
							if hs.renameTagFocus {
								design.FocusSelectAll(c, &hs.renameTagHandle, inp)
								hs.renameTagFocus = false
								justFocused = true
							}
							commitRename := func() {
								oldN := hs.renamingTag
								draftN := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(hs.renameTagDraft), "#"))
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
						design.AttachFieldFocus(editRow, renameIn)
					} else {
						ui.Row(c).Label("#" + activeTag).Gap(6).AlignItems(ui.Center).Children(func() {
							design.Icon(c, "hash", 17, tagDot)
							ui.Text(c, truncateRunes(activeTag, 32)).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(20).
								FontWeight(600).
								FixedLineHeight(26).
								TextColor(design.ColorForeground())
						})
					}
					ui.Text(c, formatItemCount(itemCount)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FixedLineHeight(design.TextXSLine).
						TextColor(design.ColorMutedForeground())
					if !strings.EqualFold(hs.renamingTag, activeTag) {
						design.GhostButton("home-tag-rename").
							Size(design.ButtonXs).
							Icon("pencil").
							Label("Rename tag").
							Tooltip("Rename #" + activeTag).
							OnClick(func() {
								hs.renamingTag = activeTag
								hs.renameTagDraft = activeTag
								hs.renameTagFocus = true
								a.st.Invalidate()
							}).
							Render(c)
					}
					design.DestructiveButton("home-tag-delete").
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
					ui.Text(c, folderCountLabel).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FixedLineHeight(design.TextXSLine).
						TextColor(design.ColorMutedForeground())
				} else {
					a.renderHomeTabSwitcher(c)
				}
			})

			a.renderHomeRightControls(c, sortMode, viewMode, itemCount)
		})
}

func (a *App) browseItemCountHint(snap state.WorkspaceSnapshot, target state.NavTarget, hs *homeViewState) int {
	ctxKey := string(target.Kind) + ":" + target.ID
	if hs.lastItemCtxKey == ctxKey && hs.cachedItemsTab == hs.tab && hs.cachedItemsVer == snap.Version {
		return hs.lastItemCount
	}
	idx := a.workspaceIdx(snap)
	switch {
	case target.Kind == state.NavFolder && strings.TrimSpace(target.ID) != "":
		return idx.folderTotalItems[target.ID]
	case hs.tab == homeTabFavorites:
		return len(idx.favDocs)
	case target.Kind == state.NavTag:
		return len(snap.Notes)
	default:
		return len(idx.tree.RootFolders) + len(idx.docsByFolder[""]) + len(idx.colsByFolder[""])
	}
}

func (a *App) renderHomeTabSwitcher(c *ui.Context) {
	a.renderHomeTabSwitcherStyled(c, nil)
}

func (a *App) renderHomeTabSwitcherStyled(c *ui.Context, stylePill func(ui.Element)) {
	hs := a.homeState()
	tabBar := ui.Row(c).Key("home-tab-seg").
		Height(34).
		Padding(2.1).
		Gap(2).
		AlignItems(ui.Center).
		Shrink(0)
	if stylePill != nil {
		stylePill(tabBar)
	} else {
		design.ApplyLiquidGlass(c, tabBar, design.GlassPill, design.RadiusPill)
	}
	renderGlassTab := func(id, label string, targetTab homeTabMode) {
		active := hs.tab == targetTab
		btn := ui.ButtonBase(c.Key(id)).
			Label(label).
			FillHeight().
			Padding(0, 15).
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
		if theme.Dark() {
			fg = theme.RGBF(226, 232, 240, 0.78)
		}
		weight := 500
		if active {
			fg = design.ColorForeground()
			weight = 600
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
					Transition(design.WithMotion(c, design.TransitionMatchedIndicator("home-glass-tabs")))
				design.ApplyGlassBubblePillFor(c, pill)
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

func (a *App) renderHomeRightControls(c *ui.Context, sortMode, viewMode string, itemCount int) {
	hs := a.homeState()
	// Batch Sort + Select + Grid/List inside one glass.Group with Merge: 0 so they render as
	// crisp, completely separated capsules (no metaball bridges) using a single Metal backdrop pass.
	var rightHost ui.Element
	var styleRightPill func(ui.Element, bool)
	if design.UseLiquidGlass(c) {
		grp := design.NewGlassGroup(c, design.RadiusPill, 0)
		rightHost = grp.Key("home-action-right").AlignItems(ui.Center).Gap(8).Shrink(0)
		styleRightPill = func(el ui.Element, _ bool) {
			grp.Pane(design.StyleGlassGroupPane(el, design.RadiusPill, true))
		}
	} else {
		rightHost = ui.Row(c).Key("home-action-right").AlignItems(ui.Center).Gap(8).Shrink(0)
		styleRightPill = func(el ui.Element, interactive bool) {
			tier := design.GlassPill
			if interactive {
				tier = design.GlassPillInteractive
			}
			design.ApplyLiquidGlass(c, el, tier, design.RadiusPill)
		}
	}
	rightHost.Children(func() {
		batchR := design.RadiusPill

		// In List view, sortable table column headers already control sorting with arrow cues;
		// show the Sort pill only in Grid view to avoid duplicate sort controls.
		if viewMode != state.HomeViewList {
			sortIcon := "sort-down"
			if hs.sortDir == sortDirAsc {
				sortIcon = "sort-up"
			}
			sortLabel := homeSortButtonLabel(sortMode)
			var sortPill ui.Element
			sortPill = ui.ButtonBase(c.Key("home-sort-btn")).
				Label("Sort").
				Tooltip("Sort by "+sortLabel).
				Height(34).
				Padding(0, 13, 0, 11).
				Row().
				Gap(6).
				AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() {
					wasOpen := hs.sortMenuOpen
					a.closeAllMenus()
					hs.closeMenus()
					if !wasOpen {
						hs.sortMenuRect = sortPill.Bounds()
						hs.sortMenuIdx = -1
						hs.sortMenuOpen = true
					}
				})
			hotSort := hs.sortMenuOpen || sortPill.Hovered()
			styleRightPill(sortPill, true)
			sortFg := design.ColorForeground()
			if hotSort {
				sortPill.Background(design.ColorWashHover())
			}
			sortPill.Children(func() {
				design.Icon(c, sortIcon, 13, sortFg)
				ui.Text(c, sortLabel).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(500).
					TextColor(sortFg)
			})
		}

		batchWrap := ui.Row(c).Key("home-batch-wrap").
			Size(34, 34).
			Center()
		styleRightPill(batchWrap, true)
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

		vBar := ui.Row(c).Key("home-view-seg").
			Height(34).
			Padding(2.1).
			Gap(2).
			AlignItems(ui.Center)
		styleRightPill(vBar, false)
		renderViewBtn := func(id, label, iconName, targetMode string) {
			active := viewMode == targetMode
			b := ui.ButtonBase(c.Key(id)).
				Label(label).
				Tooltip(label).
				Width(28).
				FillHeight().
				Radius(design.RadiusPill).
				Center().
				FocusRing(false).
				Cursor(ui.CursorPointer).
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() { a.setHomeViewMode(targetMode) })
			icCol := design.ColorMutedForeground()
			if theme.Dark() {
				icCol = theme.RGBF(226, 232, 240, 0.78)
			}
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
						Transition(design.WithMotion(c, design.TransitionMatchedIndicator("home-glass-view")))
					design.ApplyGlassBubblePillFor(c, pill)
				}
				design.Icon(c, iconName, 14, icCol)
			})
		}
		vBar.Children(func() {
			renderViewBtn("home-view-grid", "Grid view", "view-grid", state.HomeViewGrid)
			renderViewBtn("home-view-list", "List view", "view-list", state.HomeViewList)
		})
	})
}

func homeSortButtonLabel(mode string) string {
	switch state.NormalizeHomeSortMode(mode) {
	case state.SortModeCreated:
		return "Date created"
	case state.SortModeTitle:
		return "Title"
	default: // SortModeUpdated (and persisted legacy SortModeManual, matching the dropdown selection)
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
			design.Icon(c, "star-filled", 11, starCol)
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
	firstRow := int(scrollY/rowStride) - 1
	if firstRow < 0 {
		firstRow = 0
	}
	lastRow := int((scrollY+winH)/rowStride) + 1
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

// --- 4. Finder-Style Hairline List View ---

func (a *App) renderHomeListView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	items []homeGalleryItem,
	selCount int,
	sortMode string,
) {
	hs := a.homeState()
	batchMode := hs.batchMode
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

	availW := a.homeAvailableWidth(c, a.st.Prefs())
	showCreated := availW >= 680
	nameMinW := float32(180)
	updatedColW := float32(156)
	if !showCreated {
		nameMinW = 120
		updatedColW = 120
	}

	ui.Column(c).Key("home-list-view").FillWidth().Children(func() {
		// Sortable header row: Name / Updated / Created (Created collapses below 680pt to keep actions visible)
		ui.Row(c).Key("home-list-header").
			FillWidth().
			Height(34).
			Padding(0, 12).
			AlignItems(ui.Center).
			BorderWidth(0, 0, 0.5, 0).
			BorderColor(hairline(isLit(0))).
			Children(func() {
				ui.Row(c).Grow(3).Shrink(1).Basis(0).MinWidth(nameMinW).Gap(10).AlignItems(ui.Center).Children(func() {
					if batchMode {
						selAllTip := "Select all"
						if allSelected {
							selAllTip = "Deselect all"
						}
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
								hs.selVer++
							}),
						).Label(selAllTip).Tooltip(selAllTip)
					}
					renderColHead("home-col-title", "Name", state.SortModeTitle)
				})
				ui.Row(c).Width(updatedColW).Shrink(0).AlignItems(ui.Center).Children(func() {
					renderColHead("home-col-updated", "Updated", state.SortModeUpdated)
				})
				if showCreated {
					ui.Row(c).Width(156).Shrink(0).AlignItems(ui.Center).Children(func() {
						renderColHead("home-col-created", "Created", state.SortModeCreated)
					})
				}
				ui.Box(c).Width(60).Shrink(0)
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

		idx := a.workspaceIdx(snap)
		for i := startIdx; i < endIdx; i++ {
			item := items[i]
			rowKey := item.Key
			selected := batchMode && hs.selectedKeys[rowKey]
			menuOpen := (hs.cardMenuOpen && hs.cardMenuKey == rowKey) ||
				(item.Kind == homeItemCollection && a.rowMenuKind == rowMenuCollection && a.rowMenuID == item.Collection.ID)

			renderRow := func(rowDropOver bool) {
				row := ui.Row(c).Key("home-list-row-"+rowKey).
					Role(ui.RoleListItem).
					Label(item.Title).
					FillWidth().
					Height(homeListRowH).
					Padding(0, 12).
					Radius(design.G.MenuRowR).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Transition(design.WithMotion(c, design.TransitionColors()))

				if i > 0 {
					row.BorderWidth(0.5, 0, 0, 0).BorderColor(hairline(isLit(i-1) || isLit(i)))
				}

				hovered := row.Hovered()
				if hovered {
					hs.hoveredRowKey = rowKey
				} else if hs.hoveredRowKey == rowKey {
					hs.hoveredRowKey = ""
				}

				kbFocused := hs.kbNavActive && hs.kbFocusKey == rowKey
				if kbFocused && hs.kbScrollToFocus {
					design.ScrollMenuRowIntoView(c, row, true)
					hs.kbScrollToFocus = false
				}
				if rowDropOver {
					row.Background(design.ColorBrandAccentSoft())
				} else if selected {
					row.Background(theme.BlockSelected())
				} else if hovered || menuOpen || kbFocused {
					row.Background(theme.FillHover())
				}
				if kbFocused {
					row.Shadow(0, 0, 0, 1.5, design.ColorBrandAccent())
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
					ui.Row(c).Grow(3).Shrink(1).Basis(0).MinWidth(nameMinW).Padding(0, 12, 0, 0).Gap(10).AlignItems(ui.Center).Children(func() {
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

						inlineColRename := (a.inlineRenameFromHome || !a.isSidebarVisible(a.st.Prefs())) &&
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
								ui.Text(c, folderDisplayCountLabel(idx, item.Folder.Info.ID)).
									SingleLine().
									Shrink(0).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
							case homeItemCollection:
								recCount := idx.colRowCounts[item.Collection.ID]
								ui.Text(c, formatRecordCount(recCount)).
									SingleLine().
									Shrink(0).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
							case homeItemDoc:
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
					ui.Row(c).Width(updatedColW).Shrink(0).AlignItems(ui.Center).Children(func() {
						ui.Text(c, formatRelativeTime(item.UpdatedAt)).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorMutedForeground())
					})

					// Created time column (hidden below 680pt so trailing star & "…" stay reachable)
					if showCreated {
						ui.Row(c).Width(156).Shrink(0).AlignItems(ui.Center).Children(func() {
							ui.Text(c, formatDate(item.CreatedAt)).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground())
						})
					}

					// Trailing reserved slots: clickable favorite star (always shown when favorited,
					// hover-revealed when unpinned) + silent hover "…" menu button (0pt jitter).
					ui.Row(c).Width(60).Gap(4).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Children(func() {
						ui.Row(c).Size(24, 24).Center().Shrink(0).Children(func() {
							if item.Kind == homeItemDoc && (item.Doc.Pinned || (!batchMode && hovered)) {
								isFav := item.Doc.Pinned
								favTip := "Add to Favorites"
								favLbl := "Add " + item.Title + " to Favorites"
								favIcon := "star"
								favCol := design.ColorMutedForeground()
								if isFav {
									favTip = "Remove from Favorites"
									favLbl = "Favorited"
									favIcon = "star-filled"
									favCol = favoriteStarColor()
								}
								favBtn := ui.ButtonBase(c.Key("home-list-fav-"+item.Doc.ID)).
									Label(favLbl).
									Tooltip(favTip).
									Size(24, 24).
									Radius(design.G.MenuRowR).
									Center().
									FocusRing(false).
									Cursor(ui.CursorPointer).
									Transition(design.WithMotion(c, design.TransitionColors())).
									OnClick(func() {
										actionClicked = true
										a.toggleDocFavoriteWithFeedback(item.Doc.Kind, item.Doc.ID, isFav)
									})
								if favBtn.Hovered() {
									favBtn.Background(design.ColorWashHover())
								}
								favBtn.Children(func() {
									design.Icon(c, favIcon, 13, favCol)
								})
							}
						})
						ui.Row(c).Size(28, 28).Center().Shrink(0).Children(func() {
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
						splitClick := isSplitModifierClick(c, row)
						switch item.Kind {
						case homeItemFolder:
							a.OpenFolder(item.Folder.Info.ID)
						case homeItemCollection:
							if splitClick {
								a.OpenSplitCollection(item.Collection.ID)
							} else {
								a.OpenCollection(item.Collection.ID)
							}
						default:
							if item.Doc.Kind == state.DocKindWhiteboard {
								if splitClick {
									a.OpenSplitWhiteboard(item.Doc.ID)
								} else {
									a.OpenWhiteboard(item.Doc.ID)
								}
							} else {
								if splitClick {
									a.OpenSplitNote(item.Doc.ID)
								} else {
									a.OpenNote(item.Doc.ID)
								}
							}
						}
					}
				}
			}

			if !batchMode && item.Kind == homeItemFolder {
				fid := item.Folder.Info.ID
				drop := ui.Box(c.Key("home-lrow-drop-" + fid)).FillWidth()
				rowDropOver := a.bindFolderDropTarget(drop, &fid, func(srcID string) bool {
					return !idx.getFolderDescendants(srcID)[fid]
				})
				drop.Children(func() {
					renderRow(rowDropOver)
				})
			} else {
				renderRow(false)
			}
		}

		if botSpacerH > 0 {
			ui.Box(c).Key("home-list-bot-spacer").FillWidth().Height(botSpacerH)
		}
	})
}

// --- 6. Calm Empty States ---

func (a *App) backToWorkspaceLabel(snap state.WorkspaceSnapshot, prefs state.UIPrefs) string {
	if _, ok := a.validHomeNote(snap, prefs); ok {
		return "Back to Home"
	}
	return "Back to Workspace"
}

func (a *App) renderHomeFolderMissingState(c *ui.Context, snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	backLbl := a.backToWorkspaceLabel(snap, prefs)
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
				Label(backLbl).
				OnClick(func() { a.OpenHome() }).
				Render(c)
		})
}

func (a *App) renderHomeEmptyState(c *ui.Context, snap state.WorkspaceSnapshot, prefs state.UIPrefs, isFolderView bool, isTagView bool, activeTag string, tab homeTabMode, curFolder *string) {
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
					tagCopy := activeTag
					design.PrimaryButton("home-empty-tag-new-note").
						Size(design.ButtonSm).
						Icon("file-plus").
						Label("New Note").
						OnClick(func() {
							a.CreateNoteAndOpen(nil)
							if a.activeNoteID != "" && tagCopy != "" {
								a.addNoteTags(a.activeNoteID, tagCopy)
							}
						}).
						Render(c)
					design.OutlineButton("home-empty-tag-back").
						Size(design.ButtonSm).
						Label(a.backToWorkspaceLabel(snap, prefs)).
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

// renderTagsIndexView renders the dedicated Option-A "# Tags" index / cloud view in the main content area
// so large tag collections stay spacious and searchable without crowding Workspace in the sidebar.
func (a *App) renderTagsIndexView(c *ui.Context, snap state.WorkspaceSnapshot, hs *homeViewState) {
	allTags := a.workspaceIdx(snap).getTagsSorted(snap)

	q := strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(hs.tagsQuery), "#")))
	filtered := allTags
	if q != "" {
		filtered = make([]noteops.TagInfo, 0, len(allTags))
		for _, ti := range allTags {
			if strings.Contains(strings.ToLower(ti.Label), q) {
				filtered = append(filtered, ti)
			}
		}
	}

	tagCountLabel := fmt.Sprintf("%d tags", len(allTags))
	if len(allTags) == 1 {
		tagCountLabel = "1 tag"
	}

	ui.Box(c).Key("mote-tags-index-root").Fill().Children(func() {
		sc := ui.Scroll(c).Key("calm-tags-scroll").TrackScroll(&hs.scroll).Fill()
		design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
		sc.ScrollbarInsets(HeaderH+14, design.ScrollPad, design.ScrollEndsFor(design.ScrollWindowR), design.ScrollPad)
		sc.Children(func() {
			ui.Column(c).Key("calm-tags-outer").
				FillWidth().
				AlignItems(ui.Center).
				Padding(HeaderH+26, 32, 48, 32).
				Children(func() {
					ui.Column(c).Key("calm-tags-inner").
						FillWidth().
						MaxWidth(1040).
						Gap(22).
						Children(func() {
							// 1. Calm Header Row (dissolves cleanly before meeting the floating topbar pills)
							tagsHdr := ui.Row(c).Key("tags-index-header").
								FillWidth().
								AlignItems(ui.Center).
								Justify(ui.SpaceBetween).
								Gap(12).
								Wrap()
							if hs.scroll.Y > 2 {
								fade := max(float32(0), min(float32(1), 1-(hs.scroll.Y-2)/22))
								tagsHdr.Opacity(fade)
								if fade < 0.15 {
									tagsHdr.IgnoreInput(true)
								}
							}
							tagsHdr.Children(func() {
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
									var tagFilterIn ui.Element
									fieldEl := design.NewField("tags-index-filter").
										Size(design.FieldSm).
										LeadingIcon("search").
										PaddingRight(7).
										Render(c, func(c *ui.Context) {
											tagFilterIn = ui.TextInputBase(c.Key("tags-index-filter:input"), &hs.tagsQuery).
												Label("Filter tags").
												Grow(1).
												FillHeight().
												MinWidth(0).
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												TextColor(design.ColorForeground()).
												Placeholder("Filter tags…").
												PlaceholderColor(design.ColorFieldPlaceholder()).
												CaretColor(theme.Caret()).
												SelectionColor(theme.Selection()).
												FocusRing(false)
											if hs.tagsQuery != "" {
												design.FieldClearButton(c, "tags-filter-clear", "Clear tag search", func() {
													hs.tagsQuery = ""
													tagFilterIn.Focus()
												}).Label("Clear tag search")
											}
										})
									fieldEl.Width(224).Height(32)
									design.AttachFieldFocus(fieldEl, tagFilterIn)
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
										ui.Box(c).Margin(6, 0, 0, 0).Children(func() {
											design.PrimaryButton("tags-empty-new-note").
												Size(design.ButtonSm).
												Icon("file-plus").
												Label("New Note").
												OnClick(func() { a.CreateNoteAndOpen(nil) }).
												Render(c)
										})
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
												Cursor(ui.CursorText).
												Transition(design.WithMotion(c, design.TransitionColors()))
											design.ApplyFieldSurface(editPill, editPill.Hovered(), true, false)
											var renameIn ui.Element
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
												renameIn = inp
												inp.Bind(&hs.renameTagHandle)
												justFocused := false
												if hs.renameTagFocus {
													design.FocusSelectAll(c, &hs.renameTagHandle, inp)
													hs.renameTagFocus = false
													justFocused = true
												}
												commitRename := func() {
													oldN := hs.renamingTag
													draftN := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(hs.renameTagDraft), "#"))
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
											design.AttachFieldFocus(editPill, renameIn)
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

											// Reserved 20x20 delete control fades in on hover for 0pt jitter and clear global-delete affordance.
											delBtn := ui.ButtonBase(c.Key("tags-cloud-del-"+tagName)).
												Label("Delete #"+tagName).
												Tooltip("Delete tag from all notes").
												Size(20, 20).
												Radius(design.RadiusPill).
												Center().
												FocusRing(false).
												Cursor(ui.CursorPointer).
												Shrink(0).
												Transition(design.WithMotion(c, design.TransitionOpacity())).
												OnClick(func() {
													a.deleteWorkspaceTagWithUndo(tagName)
												})
											delHovered := delBtn.Hovered()
											delOpacity := float32(0)
											if pillHovered || delHovered {
												delOpacity = 1
											}
											delBtn.Opacity(delOpacity)
											delCol := design.Alpha(tagFg, 0.78)
											if delHovered {
												delBtn.Background(design.ColorDestructiveSoft())
												delCol = design.ColorDestructive()
											}
											delBtn.Children(func() {
												design.Icon(c, "trash-2", 11, delCol)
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
	if !snap.IncludesHidden && snap.Version > 0 && a.st != nil && a.st.SnapshotVersion() == snap.Version {
		if n, ok := a.st.FindNote(id); ok && n.DeletedAt == nil {
			return n, true
		}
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
		Children(func() {
			a.renderNoteView(c, snap, prefs, homeNote.ID)
		})
}
