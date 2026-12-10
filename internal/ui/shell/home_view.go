package shell

import (
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/renderers"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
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

// --- Miniature Note Preview AST (TipTap ContentJSON -> Mote Card Blocks) ---

type miniBlockKind uint8

const (
	miniHeading miniBlockKind = iota
	miniParagraph
	miniBullet
	miniOrdered
	miniTask
	miniQuote
	miniCallout
	miniCode
	miniMermaid
	miniTable
	miniImage
	miniDivider
	miniMath
	miniWhiteboard
	miniAttachment
	miniCollection
)

type miniMarkBits uint8

const (
	miniMarkBold miniMarkBits = 1 << iota
	miniMarkItalic
	miniMarkStrike
	miniMarkUnderline
	miniMarkCode
	miniMarkLink
	miniMarkNoteLink
)

type miniInlineSeg struct {
	Text        string // plain text when !IsMath; trimmed LaTeX when IsMath
	IsMath      bool
	Marks       miniMarkBits
	TextColor   string
	HighlightBg string
}

type miniBlock struct {
	Kind       miniBlockKind
	Level      int
	Text       string
	Inlines    []miniInlineSeg // populated when the block contains inline math or rich inline marks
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

type homePreviewLRUItem struct {
	key   string
	bytes int64
}

type homePreviewFailEntry struct {
	updatedAt int64
	retryAt   time.Time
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
	hs.selVer++
}

func (hs *homeViewState) exitBatchMode() {
	hs.batchMode = false
	hs.batchMoveOpen = false
	if len(hs.selectedKeys) > 0 {
		clear(hs.selectedKeys)
		hs.selVer++
	}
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

// --- 3A. 5:6 Live Miniature Content Preview Note Card ---

func (a *App) renderHomeNoteCard(c *ui.Context, doc state.DocItem, cardW, cardH float32) {
	hs := a.homeState()
	itemKey := doc.ManualOrderKey()
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	title := doc.DisplayTitle()

	preview := a.getOrLoadHomeNotePreview(doc.ID, doc.UpdatedAt)

	cardR := design.SurfaceRadiusCard()
	card := ui.Box(c).Key("home-note-card-"+doc.ID).
		Role(ui.RoleListItem).
		Label(title).
		Width(cardW).
		Height(cardH).
		Clip().
		TransformOrigin(0.5, 0.5).
		Cursor(ui.CursorPointer).
		Transition(design.WithMotion(c, design.TransitionCardHover()))

	hovered := card.Hovered()
	menuOpen := hs.cardMenuOpen && hs.cardMenuKey == itemKey
	if hovered {
		hs.hoveredCardKey = itemKey
	} else if hs.hoveredCardKey == itemKey {
		hs.hoveredCardKey = ""
	}

	kbFocused := hs.kbNavActive && hs.kbFocusKey == itemKey
	if kbFocused && hs.kbScrollToFocus {
		design.ScrollMenuRowIntoView(c, card, true)
		hs.kbScrollToFocus = false
	}
	design.ApplyGlassCardState(c, card, cardR, selected || kbFocused, hovered || menuOpen)
	liftTarget := float32(0)
	if !selected && (hovered || menuOpen) {
		liftTarget = -2.5
	}
	liftY := liftTarget
	if !c.Preferences().ReduceMotion && !c.Instant() {
		liftY = card.AnimateTo("card-lift", liftTarget, design.AnimCardLift)
	}
	if liftY != 0 {
		card.Translate(0, liftY)
	}

	if !batchMode {
		card.Drag(state.DragNotePayload{
			NoteID:     doc.ID,
			Title:      title,
			FolderPath: doc.FolderPath,
			Excerpt:    doc.Excerpt,
		})
	}

	var actionClicked bool

	card.Children(func() {
		design.InRaised(func() {
			ui.Column(c).Key("home-note-page-"+doc.ID).
				Fill().
				Padding(14, 15, 8, 15).
				Gap(5).
				Clip().
				Children(func() {
					// Bold document title; glides right smoothly past checkbox in batch mode,
					// and reserves constant right padding outside batch mode so hover "…" never overlaps titles (0pt jitter).
					titleRow := ui.Row(c).Key("home-note-title-" + doc.ID).FillWidth().AlignItems(ui.Start).Shrink(0)
					targetLeftPad := float32(0)
					targetRightPad := float32(22)
					if batchMode {
						targetLeftPad = 24
						targetRightPad = 0
					}
					batchLeftPad, batchRightPad := targetLeftPad, targetRightPad
					if !c.Preferences().ReduceMotion && !c.Instant() {
						batchLeftPad = max(0, titleRow.AnimateTo("batch-pad", targetLeftPad, design.AnimLayout))
						batchRightPad = max(0, titleRow.AnimateTo("batch-pad-r", targetRightPad, design.AnimLayout))
					}
					titleRow.Padding(0, batchRightPad, 0, batchLeftPad)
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
					bodyBox := ui.Column(c).Key("home-note-body-" + doc.ID).
						FillWidth().
						Grow(1).
						Shrink(1).
						MinHeight(0).
						Gap(4).
						Clip()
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
									_, segs := parseMiniPlainWithInlineMath(ln, 76)
									a.renderMiniTextBlock(c, fmt.Sprintf("note-ex-%s-%d", doc.ID, idx), ln, segs, miniTextOpts{
										fontSize:   9,
										lineHeight: 13.5,
										maxLines:   2,
										color:      design.ColorMutedForeground(),
									})
								}
							}
						}
					})

					// Dedicated non-overlapping footer strip: subtle clickable #tag chips (when tagged) or
					// hover timestamp (when untagged), with favorite star pinned bottom-right (0pt shift).
					ui.Row(c).Key("home-note-footer-" + doc.ID).
						FillWidth().
						Height(18).
						Shrink(0).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							if a.CurrentTarget().Kind == state.NavTag && strings.TrimSpace(doc.FolderPath) != "" {
								ui.Row(c).Key("home-note-folder-" + doc.ID).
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
					Transition(design.WithMotion(c, design.TransitionOpacity())).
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
		Role(ui.RoleListItem).
		Label(title).
		Width(cardW).
		Height(cardH).
		Clip().
		TransformOrigin(0.5, 0.5).
		Cursor(ui.CursorPointer).
		Transition(design.WithMotion(c, design.TransitionCardHover()))

	hovered := card.Hovered()
	menuOpen := hs.cardMenuOpen && hs.cardMenuKey == itemKey
	if hovered {
		hs.hoveredCardKey = itemKey
	} else if hs.hoveredCardKey == itemKey {
		hs.hoveredCardKey = ""
	}

	kbFocused := hs.kbNavActive && hs.kbFocusKey == itemKey
	if kbFocused && hs.kbScrollToFocus {
		design.ScrollMenuRowIntoView(c, card, true)
		hs.kbScrollToFocus = false
	}
	design.ApplyGlassCardState(c, card, design.SurfaceRadiusCard(), selected || kbFocused, hovered || menuOpen)
	liftTarget := float32(0)
	if !selected && (hovered || menuOpen) {
		liftTarget = -2.5
	}
	liftY := liftTarget
	if !c.Preferences().ReduceMotion && !c.Instant() {
		liftY = card.AnimateTo("card-lift", liftTarget, design.AnimCardLift)
	}
	if liftY != 0 {
		card.Translate(0, liftY)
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
				Padding(13, 13, 8, 13).
				Gap(6).
				Children(func() {
					hdr := ui.Row(c).Key("home-wb-hdr-" + doc.ID).FillWidth().Gap(6).AlignItems(ui.Center).Shrink(0)
					targetLeftPad := float32(0)
					targetRightPad := float32(22)
					if batchMode {
						targetLeftPad = 24
						targetRightPad = 0
					}
					batchLeftPad, batchRightPad := targetLeftPad, targetRightPad
					if !c.Preferences().ReduceMotion && !c.Instant() {
						batchLeftPad = max(0, hdr.AnimateTo("batch-pad", targetLeftPad, design.AnimLayout))
						batchRightPad = max(0, hdr.AnimateTo("batch-pad-r", targetRightPad, design.AnimLayout))
					}
					hdr.Padding(0, batchRightPad, 0, batchLeftPad)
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

					// Studio artboard preview frame with compact crop padding for fuller thumbnail framing.
					stage := ui.Box(c).
						FillWidth().
						Grow(1).
						Shrink(1).
						MinHeight(0).
						Radius(design.InnerRadius(design.SurfaceRadiusCard(), 6)).
						Background(design.ColorSurfaceSubtle()).
						Padding(3).
						Center().
						Clip()
					stage.DrawOver(func(p *ui.Painter, r ui.Rect) {
						const tick float32 = 5
						const pad float32 = 4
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
						} else if !hs.isWhiteboardThumbLoading(doc.ID) {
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
					ui.Row(c).Key("home-wb-footer-" + doc.ID).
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
					Transition(design.WithMotion(c, design.TransitionOpacity())).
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
	idx := a.workspaceIdx(snap)
	idx.ensureCollectionIndex(snap)
	dbNotes := idx.rowsByDB[db.ID]

	outer := ui.Box(c).Key("home-col-wrap-"+db.ID).
		Role(ui.RoleListItem).
		Label(title).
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

	// Paint offset translucent lavender-glass stacked sheet strictly BEHIND card.
	backTarget := float32(1)
	if hovered || selected {
		backTarget = 0
	}
	backY := backTarget
	if !c.Preferences().ReduceMotion && !c.Instant() {
		backY = outer.AnimateTo("back-y", backTarget, design.AnimMicro)
	}
	backFill := theme.RGBF(164, 146, 228, 0.28)
	backStroke := theme.RGBF(124, 104, 198, 0.20)
	if theme.Dark() {
		backFill = theme.RGBF(114, 92, 184, 0.30)
		backStroke = design.Alpha(theme.Hex(0xc4b5fd), 0.22)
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
	dbProps := idx.propsByDB[db.ID]
	var selProp *model.PropertyDefinition
	var selMeta parsedPropMeta
	var dateProp *model.PropertyDefinition
	for i := range dbProps {
		if selProp == nil && dbProps[i].Type == "select" {
			selProp = &dbProps[i]
			selMeta = idx.propMeta[selProp.ID]
		} else if dateProp == nil && dbProps[i].Type == "date" {
			dateProp = &dbProps[i]
		}
	}

	inlineColRename := (a.inlineRenameFromHome || !a.isSidebarVisible(a.st.Prefs())) &&
		a.inlineRenameKind == rowMenuCollection && a.inlineRenameID == db.ID
	if !batchMode && !inlineColRename {
		outer.Drag(state.DragCollectionPayload{DatabaseID: db.ID, Name: title})
	}

	var actionClicked bool

	outer.Children(func() {
		card := ui.Box(c).Key("home-col-card-"+db.ID).
			Fill().
			Clip().
			TransformOrigin(0.5, 0.5).
			Transition(design.WithMotion(c, design.TransitionCardHover()))
		kbFocused := hs.kbNavActive && hs.kbFocusKey == itemKey
		if kbFocused && hs.kbScrollToFocus {
			design.ScrollMenuRowIntoView(c, outer, true)
			hs.kbScrollToFocus = false
		}
		design.ApplyGlassCardState(c, card, cardR, selected || kbFocused, hovered || menuOpen)
		liftTarget := float32(0)
		if !selected && (hovered || menuOpen) {
			liftTarget = -2.5
		}
		liftY := liftTarget
		if !c.Preferences().ReduceMotion && !c.Instant() {
			liftY = card.AnimateTo("card-lift", liftTarget, design.AnimCardLift)
		}
		if liftY != 0 {
			card.Translate(0, liftY)
		}

		card.Children(func() {
			design.InRaised(func() {
				ui.Column(c).Fill().Children(func() {
					// Header band with accented layers badge + Collection title + fixed-width right record count
					// aligned flush with the 12pt table right edge at rest, crossfading in place with hover "…"
					// so hovering produces strictly 0pt horizontal title shift.
					hdrLeftTarget := float32(14)
					hdrRightTarget := float32(12)
					if batchMode {
						hdrLeftTarget = 36
					}
					colHdrRow := ui.Row(c).Key("home-col-hdr-" + db.ID).FillWidth()
					hdrLeftPad := hdrLeftTarget
					if !c.Preferences().ReduceMotion && !c.Instant() {
						hdrLeftPad = max(0, colHdrRow.AnimateTo("pad-l", hdrLeftTarget, design.AnimLayout))
					}
					layersFg := design.ColorBrandAccent()
					if theme.Dark() {
						layersFg = theme.Hex(0x93c5fd)
					}
					colHdrRow.
						Padding(10, hdrRightTarget, 10, hdrLeftPad).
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
									design.Icon(c, "layers", 12.5, layersFg)
								})
							if inlineColRename {
								actionClicked = true
								a.renderSidebarInlineRenameInput(c, "home-crename-"+db.ID)
							} else {
								ui.Text(c, truncateRunes(title, 48)).
									SingleLine().
									Grow(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(13.5).
									FontWeight(600).
									FixedLineHeight(18).
									TextColor(design.ColorForeground())
								countSlot := ui.Row(c).Key("home-col-count-" + db.ID).
									Width(24).
									Height(20).
									Shrink(0).
									Justify(ui.End).
									AlignItems(ui.Center)
								countTarget := float32(1)
								if !batchMode && (hovered || menuOpen) {
									countTarget = 0
								}
								countOp := countTarget
								if !c.Preferences().ReduceMotion && !c.Instant() {
									countOp = max(0, min(1, countSlot.AnimateTo("count-op", countTarget, design.AnimCardLift)))
								}
								if countOp < 0.999 {
									countSlot.Opacity(countOp)
								}
								countSlot.Children(func() {
									ui.Text(c, fmt.Sprintf("%d", len(dbNotes))).
										SingleLine().
										Shrink(0).
										Font(theme.UIFamily()).
										FontSize(11).
										TextColor(design.ColorMutedForeground())
								})
							}
						})

					// Miniature 3-column schema table preview (Name | Select status dot+label | Date/Updated)
					ui.Column(c).FillWidth().Grow(1).Shrink(1).MinHeight(0).Padding(8, 12, 8, 12).Gap(3).Clip().Children(func() {
						ui.Row(c).FillWidth().Gap(4).Padding(0, 0, 4, 0).BorderWidth(0, 0, 0.5, 0).BorderColor(design.ColorSurfaceRim()).Children(func() {
							ui.Text(c, "Name").SingleLine().Grow(1).MinWidth(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
							if selProp != nil {
								ui.Text(c, truncateRunes(selProp.Name, 10)).SingleLine().Width(46).Shrink(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
							}
							rightHdr := "Updated"
							if dateProp != nil {
								rightHdr = truncateRunes(dateProp.Name, 16)
							}
							ui.Text(c, rightHdr).SingleLine().Shrink(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
						})
						if len(dbNotes) == 0 {
							ui.Box(c).FillWidth().Padding(10, 0).Children(func() {
								ui.Text(c, "No records yet").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(9).
									FixedLineHeight(13).
									TextColor(design.ColorPlaceholder())
							})
						} else {
							limit := min(len(dbNotes), 5)
							for i := 0; i < limit; i++ {
								n := dbNotes[i]
								rowDec := idx.decodedCells[n.ID]
								rowTitle := strings.TrimSpace(n.Title)
								if rowTitle == "" {
									rowTitle = "Untitled"
								}
								ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Padding(3.5, 0).
									BorderWidth(0, 0, 0.5, 0).BorderColor(design.ColorSurfaceRim()).
									Children(func() {
										ui.Text(c, truncateRunes(rowTitle, 64)).
											SingleLine().
											Grow(1).
											MinWidth(0).
											Font(theme.UIFamily()).
											FontSize(8.5).
											FontWeight(500).
											TextColor(design.ColorForeground())

										if selProp != nil {
											lbl, colName := selMeta.resolveDisplay(rowDec[selProp.ID].Text)
											ui.Row(c).Width(46).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
												if strings.TrimSpace(lbl) != "" {
													_, _, dot := design.SemanticTagColors(colName)
													ui.Box(c).Size(5, 5).Radius(3).Shrink(0).Background(dot)
													ui.Text(c, truncateRunes(lbl, 12)).SingleLine().Shrink(1).MinWidth(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorMutedForeground())
												} else {
													ui.Text(c, "—").SingleLine().Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
												}
											})
										}

										rightTxt := ""
										if dateProp != nil {
											rightTxt = rowDec[dateProp.ID].Text
											if strings.TrimSpace(rightTxt) == "" {
												rightTxt = "—"
											}
										} else if n.UpdatedAt > 0 {
											rightTxt = formatRelativeTime(n.UpdatedAt)
										}
										if rightTxt != "" {
											ui.Text(c, truncateRunes(rightTxt, 10)).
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
						Transition(design.WithMotion(c, design.TransitionOpacity())).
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
	bg := theme.RGBF(255, 255, 255, 0.88)
	borderCol := theme.RGBF(15, 23, 42, 0.10)
	shadowCol := theme.RGBF(15, 23, 42, 0.08)
	if theme.Dark() {
		bg = theme.RGBF(30, 42, 66, 0.86)
		borderCol = theme.RGBF(226, 232, 240, 0.14)
		shadowCol = theme.RGBF(0, 0, 0, 0.28)
	}
	pill := ui.Box(c).Key(id+"-pill").
		Absolute().
		Top(8).
		Right(8).
		ZIndex(6).
		Radius(design.RadiusPill).
		Background(bg).
		Border(0.75, borderCol).
		Shadow(0, 1, 3, 0, shadowCol).
		Transition(design.WithMotion(c, design.TransitionOpacity()))

	pill.Children(func() {
		design.InRaised(func() {
			var btn ui.Element
			btn = design.GhostButton(id).
				Size(design.ButtonXs).
				Radius(design.RadiusPill).
				Icon("ellipsis").
				Selected(open).
				Tooltip("More actions").
				OnClick(func() {
					onOpen(btn.Bounds())
				}).
				Render(c).
				Label("More actions")
		})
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

			if !batchMode && item.Kind == homeItemFolder {
				fid := item.Folder.Info.ID
				// Keep one ui.Box per payload type: mygo@v0.10.0/ui/dragdrop.go overwrites e.st.accepts
				// on every ui.DragOver[T]/ui.Drop[T] call, so merging multiple types onto a single element
				// breaks dropping all payload types except the last registered one.
				rowDropOver := false
				nDrop := ui.Box(c).Key("home-lrow-drop-note-" + fid).FillWidth()
				if p, ok := ui.DragOver[state.DragNotePayload](nDrop); ok && p.NoteID != "" {
					rowDropOver = true
				}
				if p, ok := ui.Drop[state.DragNotePayload](nDrop); ok && p.NoteID != "" {
					target := fid
					a.MoveNoteToFolder(p.NoteID, &target)
				}
				nDrop.Children(func() {
					cDrop := ui.Box(c).Key("home-lrow-drop-col-" + fid).FillWidth()
					if p, ok := ui.DragOver[state.DragCollectionPayload](cDrop); ok && p.DatabaseID != "" {
						rowDropOver = true
					}
					if p, ok := ui.Drop[state.DragCollectionPayload](cDrop); ok && p.DatabaseID != "" {
						target := fid
						a.MoveCollectionToFolder(p.DatabaseID, &target)
					}
					cDrop.Children(func() {
						wDrop := ui.Box(c).Key("home-lrow-drop-wb-" + fid).FillWidth()
						if p, ok := ui.DragOver[state.DragWhiteboardPayload](wDrop); ok && p.WhiteboardID != "" {
							rowDropOver = true
						}
						if p, ok := ui.Drop[state.DragWhiteboardPayload](wDrop); ok && p.WhiteboardID != "" {
							target := fid
							a.MoveWhiteboardToFolder(p.WhiteboardID, &target)
						}
						wDrop.Children(func() {
							fDrop := ui.Box(c).Key("home-lrow-drop-folder-" + fid).FillWidth()
							if p, ok := ui.DragOver[state.DragFolderPayload](fDrop); ok && p.FolderID != "" && !idx.getFolderDescendants(p.FolderID)[fid] {
								rowDropOver = true
							}
							if p, ok := ui.Drop[state.DragFolderPayload](fDrop); ok && p.FolderID != "" && !idx.getFolderDescendants(p.FolderID)[fid] {
								target := fid
								a.MoveFolderToParent(p.FolderID, &target)
							}
							fDrop.Children(func() {
								renderRow(rowDropOver)
							})
						})
					})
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

// --- 5. Floating Centered Bottom Batch Action design.Toolbar & Batch Mutations ---

func (a *App) renderHomeBatchToolbar(
	c *ui.Context,
	allItems []homeGalleryItem,
	selectedItems []homeGalleryItem,
	viewMode string,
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

	availW := a.homeAvailableWidth(c, a.st.Prefs())
	compact := availW < 760
	tight := availW < 620
	countText := fmt.Sprintf("%d selected", selCount)
	countMinW := float32(84)
	favText := favLabel
	favMinW := float32(164)
	moveText := "Move"
	hideText := "Hide"
	deleteText := "Move to Trash"
	selAllText := selAllLabel
	selAllMinW := float32(96)
	if compact {
		countText = fmt.Sprintf("%d", selCount)
		countMinW = 28
		if allDocsPinned {
			favText = "Unfavorite"
		} else {
			favText = "Favorite"
		}
		favMinW = 0
		deleteText = "Trash"
		if allSelected {
			selAllText = "None"
		} else {
			selAllText = "All"
		}
		selAllMinW = 0
	}
	if tight {
		favText = ""
		moveText = ""
		hideText = ""
	}

	bar := design.NewToolbar("home-batch-toolbar").
		Transition(design.TransitionBatchBar()).
		Render(c, func(c *ui.Context) {
			ui.Text(c, countText).
				SingleLine().
				MinWidth(countMinW).
				Padding(0, 6).
				Font(theme.UIFamily()).
				FontSize(design.TextSM).
				FontWeight(600).
				TextColor(design.ColorForeground())

			design.ButtonGroupSeparator(c)

			favBtn := design.GhostButton("home-batch-fav").
				Size(design.ButtonTool).
				Icon("star").
				Label(favText).
				Disabled(docCount == 0).
				OnClick(func() { a.batchSetHomePinned(selectedItems, targetPin) })
			if favMinW > 0 {
				favBtn.MinWidth(favMinW)
			}
			if docCount == 0 {
				favBtn.Tooltip("Only notes and canvases can be favorited")
			} else if compact {
				favBtn.Tooltip(favLabel)
			}
			favBtn.Render(c)

			moveBtn := design.GhostButton("home-batch-move").
				Size(design.ButtonTool).
				Icon("folder-input").
				Label(moveText).
				Disabled(selCount == 0).
				OnClick(func() {
					hs.closeMenus()
					hs.batchMoveQuery = ""
					hs.batchMoveSelectedIdx = 0
					hs.batchMoveScrollToSel = false
					hs.batchMoveFocus = true
					hs.batchMoveOpen = true
				})
			if tight {
				moveBtn.Tooltip("Move")
			}
			moveBtn.Render(c)

			hideBtn := design.GhostButton("home-batch-hide").
				Size(design.ButtonTool).
				Icon("eye-off").
				Label(hideText).
				Disabled(selCount == 0).
				OnClick(func() { a.batchHideHomeItems(selectedItems) })
			if tight {
				hideBtn.Tooltip("Hide")
			}
			hideBtn.Render(c)

			delBtn := design.DestructiveButton("home-batch-delete").
				Size(design.ButtonTool).
				Icon("bin").
				Label(deleteText).
				Disabled(selCount == 0).
				OnClick(func() { a.batchDeleteHomeItemsToTrash(selectedItems) })
			if compact {
				delBtn.Tooltip("Move to Trash")
			}
			delBtn.Render(c)

			design.ButtonGroupSeparator(c)

			// In List view the table header already displays a select-all checkbox;
			// avoid duplicating Select all simultaneously in the floating batch bar.
			if viewMode != state.HomeViewList {
				saBtn := design.GhostButton("home-batch-select-all").
					Size(design.ButtonTool).
					Label(selAllText).
					Disabled(len(allItems) == 0).
					OnClick(func() {
						if allSelected {
							clear(hs.selectedKeys)
						} else {
							for _, it := range allItems {
								hs.selectedKeys[it.Key] = true
							}
						}
						hs.selVer++
					})
				if selAllMinW > 0 {
					saBtn.MinWidth(selAllMinW)
				}
				if compact {
					saBtn.Tooltip(selAllLabel)
				}
				saBtn.Render(c)
			}

			design.OutlineButton("home-batch-cancel").
				Size(design.ButtonTool).
				Label("Cancel").
				OnClick(func() { hs.exitBatchMode() }).
				Render(c)
		})
	bar.MaxWidth(max(320, availW-24))
}

func (a *App) batchSetHomePinned(items []homeGalleryItem, pin bool) {
	ops := a.st.NoteOps()
	if ops == nil || len(items) == 0 {
		return
	}
	next := model.FlexBool(pin)
	updated := 0
	failed := 0
	var lastErr error
	type prevPinEntry struct {
		kind state.DocKind
		id   string
		prev bool
	}
	prevEntries := make([]prevPinEntry, 0, len(items))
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
			if err == nil {
				a.mu.Lock()
				if a.activeNote != nil && a.activeNote.ID == it.Doc.ID {
					cp := *a.activeNote
					cp.Pinned = pin
					a.activeNote = &cp
				}
				a.mu.Unlock()
			}
		}
		if err != nil {
			failed++
			lastErr = err
		} else {
			updated++
			prevEntries = append(prevEntries, prevPinEntry{kind: it.Doc.Kind, id: it.Doc.ID, prev: it.Doc.Pinned})
		}
	}
	if updated > 0 {
		_ = a.st.Refresh(context.Background())
	}
	if failed > 0 && updated == 0 {
		a.ToastError("Failed to update Favorites", lastErr.Error())
		return
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Updated %s; %d failed", formatItemCount(updated), failed), lastErr.Error())
		return
	}
	if updated > 0 {
		msg := fmt.Sprintf("Removed %s from Favorites", formatItemCount(updated))
		if pin {
			msg = fmt.Sprintf("Added %s to Favorites", formatItemCount(updated))
		}
		a.ToastUndo(msg, func() {
			var uErr error
			uFailed := 0
			for _, e := range prevEntries {
				pv := model.FlexBool(e.prev)
				var err error
				if e.kind == state.DocKindWhiteboard {
					_, err = ops.UpdateWhiteboard(context.Background(), e.id, noteops.UpdateWhiteboardInput{Pinned: &pv})
					if err == nil && a.wbID == e.id {
						a.wbPinned = e.prev
					}
				} else {
					_, err = ops.UpdateNote(context.Background(), e.id, noteops.UpdateNoteInput{Pinned: &pv})
					if err == nil {
						a.mu.Lock()
						if a.activeNote != nil && a.activeNote.ID == e.id {
							cp := *a.activeNote
							cp.Pinned = e.prev
							a.activeNote = &cp
						}
						a.mu.Unlock()
					}
				}
				if err != nil {
					uFailed++
					uErr = err
				}
			}
			_ = a.st.Refresh(context.Background())
			if uFailed > 0 {
				a.ToastError("Failed to undo Favorites update", uErr.Error())
				return
			}
			a.ToastSuccess("Favorites updated")
		})
	}
}

func (a *App) batchDeleteHomeItemsToTrash(items []homeGalleryItem) {
	ops := a.st.NoteOps()
	if ops == nil || len(items) == 0 {
		return
	}
	hs := a.homeState()
	var (
		deletedFolders     []string
		deletedCollections []string
		deletedNotes       []string
		deletedBoards      []string
		deletedKeys        []string
		failed             int
		lastErr            error
	)
	for _, it := range items {
		switch it.Kind {
		case homeItemFolder:
			if it.Folder == nil {
				continue
			}
			if _, err := ops.DeleteFolder(context.Background(), it.Folder.Info.ID, false); err != nil {
				failed++
				lastErr = err
			} else {
				deletedFolders = append(deletedFolders, it.Folder.Info.ID)
				deletedKeys = append(deletedKeys, it.Key)
			}
		case homeItemCollection:
			if it.Collection.ID == "" {
				continue
			}
			if _, err := ops.DeleteDatabaseByID(context.Background(), it.Collection.ID, false); err != nil {
				failed++
				lastErr = err
			} else {
				deletedCollections = append(deletedCollections, it.Collection.ID)
				deletedKeys = append(deletedKeys, it.Key)
			}
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				if a.wbID == it.Doc.ID && a.wbHandle != nil {
					_ = a.wbHandle.FlushSave()
				}
				if _, err := ops.DeleteWhiteboard(context.Background(), it.Doc.ID, false); err != nil {
					failed++
					lastErr = err
				} else {
					deletedBoards = append(deletedBoards, it.Doc.ID)
					deletedKeys = append(deletedKeys, it.Key)
				}
			} else {
				if a.activeNoteID == it.Doc.ID {
					a.flushActiveNote()
				}
				if _, err := ops.DeleteNote(context.Background(), it.Doc.ID, false); err != nil {
					failed++
					lastErr = err
				} else {
					deletedNotes = append(deletedNotes, it.Doc.ID)
					deletedKeys = append(deletedKeys, it.Key)
				}
			}
		}
	}

	total := len(deletedFolders) + len(deletedCollections) + len(deletedNotes) + len(deletedBoards)
	if total == 0 {
		if failed > 0 {
			a.ToastError("Failed to move items to Trash", lastErr.Error())
		}
		return
	}
	if failed == 0 {
		hs.exitBatchMode()
	} else {
		for _, k := range deletedKeys {
			delete(hs.selectedKeys, k)
		}
		hs.selVer++
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Moved %s to Trash; %d failed", formatItemCount(total), failed), lastErr.Error())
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
	failed := 0
	var lastErr error
	for _, fid := range folderIDs {
		if _, err := ops.RestoreFolder(context.Background(), fid); err != nil {
			failed++
			lastErr = err
		} else {
			restored++
		}
	}
	for _, cid := range collectionIDs {
		if _, err := ops.RestoreCollection(context.Background(), cid); err != nil {
			failed++
			lastErr = err
		} else {
			restored++
		}
	}
	for _, nid := range noteIDs {
		if _, err := ops.RestoreNote(context.Background(), nid); err != nil {
			failed++
			lastErr = err
		} else {
			restored++
		}
	}
	for _, wid := range wbIDs {
		if _, err := ops.RestoreWhiteboard(context.Background(), wid); err != nil {
			failed++
			lastErr = err
		} else {
			restored++
		}
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 && restored == 0 {
		a.ToastError("Failed to restore items", lastErr.Error())
	} else if failed > 0 {
		a.ToastError(fmt.Sprintf("Restored %s; %d failed", formatItemCount(restored), failed), lastErr.Error())
	} else if restored > 0 {
		a.ToastSuccess(fmt.Sprintf("Restored %s", formatItemCount(restored)))
	}
}

func (a *App) batchMoveHomeItemsToFolder(items []homeGalleryItem, targetFolderID *string) {
	ops := a.st.NoteOps()
	if ops == nil || len(items) == 0 {
		return
	}
	cloneOptStr := func(p *string) *string {
		if p == nil {
			return nil
		}
		v := strings.TrimSpace(*p)
		if v == "" {
			return nil
		}
		return &v
	}
	type movedHomeItem struct {
		kind       homeItemKind
		docKind    state.DocKind
		id         string
		key        string
		prevParent *string
		prevDBID   *string
	}
	var (
		movedItems []movedHomeItem
		failed     int
		lastErr    error
	)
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
			prevParent := cloneOptStr(it.Folder.Info.ParentID)
			if _, err := ops.UpdateFolder(context.Background(), fid, noteops.UpdateFolderInput{
				ParentID:    targetFolderID,
				SetParent:   true,
				HasParentID: true,
			}); err != nil {
				failed++
				lastErr = err
			} else {
				movedItems = append(movedItems, movedHomeItem{
					kind:       homeItemFolder,
					id:         fid,
					key:        it.Key,
					prevParent: prevParent,
				})
			}
		case homeItemCollection:
			prevFolder := cloneOptStr(it.Collection.FolderID)
			if _, err := ops.UpdateDatabaseByID(context.Background(), it.Collection.ID, noteops.UpdateDatabaseInput{
				FolderID:    targetFolderID,
				HasFolderID: true,
			}); err != nil {
				failed++
				lastErr = err
			} else {
				movedItems = append(movedItems, movedHomeItem{
					kind:       homeItemCollection,
					id:         it.Collection.ID,
					key:        it.Key,
					prevParent: prevFolder,
				})
			}
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				prevFolder := cloneOptStr(it.Doc.FolderID)
				if _, err := ops.UpdateWhiteboard(context.Background(), it.Doc.ID, noteops.UpdateWhiteboardInput{
					FolderID:    targetFolderID,
					HasFolderID: true,
				}); err != nil {
					failed++
					lastErr = err
				} else {
					movedItems = append(movedItems, movedHomeItem{
						kind:       homeItemDoc,
						docKind:    state.DocKindWhiteboard,
						id:         it.Doc.ID,
						key:        it.Key,
						prevParent: prevFolder,
					})
				}
			} else {
				prevFolder := cloneOptStr(it.Doc.FolderID)
				var prevDB *string
				if sum, ok := a.st.FindNote(it.Doc.ID); ok {
					prevDB = cloneOptStr(sum.DatabaseID)
				}
				if _, err := ops.UpdateNote(context.Background(), it.Doc.ID, noteops.UpdateNoteInput{
					FolderID:      targetFolderID,
					DatabaseID:    nil,
					SetPlacement:  true,
					HasFolderID:   true,
					HasDatabaseID: true,
				}); err != nil {
					failed++
					lastErr = err
				} else {
					movedItems = append(movedItems, movedHomeItem{
						kind:       homeItemDoc,
						docKind:    state.DocKindNote,
						id:         it.Doc.ID,
						key:        it.Key,
						prevParent: prevFolder,
						prevDBID:   prevDB,
					})
				}
			}
		}
	}
	if len(movedItems) == 0 {
		if failed > 0 {
			a.ToastError("Failed to move items", lastErr.Error())
		}
		return
	}
	if targetFolderID != nil && *targetFolderID != "" {
		a.setFolderOpen(*targetFolderID, true)
	}
	hs := a.homeState()
	if failed == 0 {
		hs.exitBatchMode()
	} else {
		for _, m := range movedItems {
			delete(hs.selectedKeys, m.key)
		}
		hs.selVer++
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Moved %s; %d failed", formatItemCount(len(movedItems)), failed), lastErr.Error())
	}
	snapshot := append([]movedHomeItem(nil), movedItems...)
	a.ToastUndo(fmt.Sprintf("Moved %s", formatItemCount(len(snapshot))), func() {
		restored := 0
		restoreFailed := 0
		var restoreErr error
		ctx := context.Background()
		for _, m := range snapshot {
			var err error
			switch m.kind {
			case homeItemFolder:
				_, err = ops.UpdateFolder(ctx, m.id, noteops.UpdateFolderInput{
					ParentID:    m.prevParent,
					SetParent:   true,
					HasParentID: true,
				})
			case homeItemCollection:
				_, err = ops.UpdateDatabaseByID(ctx, m.id, noteops.UpdateDatabaseInput{
					FolderID:    m.prevParent,
					HasFolderID: true,
				})
			default:
				if m.docKind == state.DocKindWhiteboard {
					_, err = ops.UpdateWhiteboard(ctx, m.id, noteops.UpdateWhiteboardInput{
						FolderID:    m.prevParent,
						HasFolderID: true,
					})
				} else {
					_, err = ops.UpdateNote(ctx, m.id, noteops.UpdateNoteInput{
						FolderID:      m.prevParent,
						DatabaseID:    m.prevDBID,
						SetPlacement:  true,
						HasFolderID:   true,
						HasDatabaseID: true,
					})
				}
			}
			if err != nil {
				restoreFailed++
				restoreErr = err
			} else {
				restored++
			}
		}
		_ = a.st.Refresh(ctx)
		if restoreFailed > 0 && restored == 0 {
			a.ToastError("Failed to undo move", restoreErr.Error())
		} else if restoreFailed > 0 {
			a.ToastError(fmt.Sprintf("Restored %s; %d failed", formatItemCount(restored), restoreFailed), restoreErr.Error())
		} else if restored > 0 {
			a.ToastSuccess(fmt.Sprintf("Restored %s", formatItemCount(restored)))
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
	pick := func(mode string) {
		hs.sortMenuOpen = false
		a.setHomeSortMode(mode, nil)
	}
	pickDir := func(d homeSortDir) {
		hs.sortMenuOpen = false
		a.setHomeSortMode(effSort, &d)
	}
	firstDir, secondDir := sortDirDesc, sortDirAsc
	firstDirLabel, secondDirLabel := "Newest first", "Oldest first"
	firstDirID, secondDirID := "hsort-desc", "hsort-asc"
	if effSort == state.SortModeTitle {
		firstDir, secondDir = sortDirAsc, sortDirDesc
		firstDirLabel, secondDirLabel = "A → Z", "Z → A"
		firstDirID, secondDirID = "hsort-asc", "hsort-desc"
	}
	actions := []func(){
		func() { pick(state.SortModeUpdated) },
		func() { pick(state.SortModeCreated) },
		func() { pick(state.SortModeTitle) },
		func() { pickDir(firstDir) },
		func() { pickDir(secondDir) },
	}
	if hs.sortMenuIdx >= len(actions) {
		hs.sortMenuIdx = len(actions) - 1
	}
	left, top, fitH, _ := placePopover(c, hs.sortMenuRect, design.AlignEnd, design.MenuWSM, 200, 340)
	ui.Overlay(c, func() {
		design.NewPopover("home-sort-popover").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			MenuNav(design.MenuNav{
				Count: len(actions),
				Index: hs.sortMenuIdx,
				OnIndex: func(next int) {
					hs.sortMenuIdx = next
					a.st.Invalidate()
				},
				OnSelect: func(idx int) {
					if idx >= 0 && idx < len(actions) {
						actions[idx]()
					}
				},
				OnClose: func() {
					hs.sortMenuOpen = false
					a.st.Invalidate()
				},
			}).
			OnClickOutside(func() { hs.sortMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				design.NewMenuItem("hsort-updated").
					Label("Last edited").
					Checked(effSort == state.SortModeUpdated).
					Selected(hs.sortMenuIdx == 0).
					OnClick(actions[0]).
					Render(c)
				design.NewMenuItem("hsort-created").
					Label("Date created").
					Checked(effSort == state.SortModeCreated).
					Selected(hs.sortMenuIdx == 1).
					OnClick(actions[1]).
					Render(c)
				design.NewMenuItem("hsort-title").
					Label("Title").
					Checked(effSort == state.SortModeTitle).
					Selected(hs.sortMenuIdx == 2).
					OnClick(actions[2]).
					Render(c)

				design.MenuSeparator(c)
				design.NewMenuItem(firstDirID).
					Label(firstDirLabel).
					Checked(hs.sortDir == firstDir).
					Selected(hs.sortMenuIdx == 3).
					OnClick(actions[3]).
					Render(c)
				design.NewMenuItem(secondDirID).
					Label(secondDirLabel).
					Checked(hs.sortDir == secondDir).
					Selected(hs.sortMenuIdx == 4).
					OnClick(actions[4]).
					Render(c)
			}).
			Absolute().
			Left(left).
			Top(top)
	})
}

func (a *App) renderHomeCardMenuOverlay(c *ui.Context, snap state.WorkspaceSnapshot) {
	hs := a.homeState()
	if !hs.cardMenuOpen || hs.cardMenuKey == "" {
		return
	}
	kind := hs.cardMenuKind
	folder := hs.cardMenuFolder
	doc := hs.cardMenuDoc
	estH := float32(244)
	if kind == homeItemFolder {
		estH = 224
	}
	left, top, fitH, _ := placePopover(c, hs.cardMenuRect, design.AlignEnd, design.MenuWSM, estH, 410)
	closeHomeCardMenu := func() {
		hs.closeMenus()
		a.closeFolderMoreSubmenu()
		a.closeNoteTemplateMenus()
	}

	ui.Overlay(c, func() {
		pop := design.NewPopover("home-card-popover").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				if kind == homeItemFolder {
					fid := folder.ID
					a.renderFolderContextMenuBody(c, folderMenuOpts{
						folderID:           fid,
						prefix:             "hfm",
						source:             "home-folder",
						showRenameShortcut: false,
						onRename: func() {
							closeHomeCardMenu()
							a.OpenRenameDialog("folder", fid, folder.Name)
						},
						onClose: closeHomeCardMenu,
					})
					return
				}

				pinLabel := "Add to Favorites"
				if doc.Pinned {
					pinLabel = "Remove from Favorites"
				}
				if doc.Kind == state.DocKindNote {
					isPinnedDesk := a.IsNotePinnedToDesktop(doc.ID)
					deskLabel := "Pin to desktop"
					if isPinnedDesk {
						deskLabel = "Unpin from desktop"
					}
					design.NewMenuItem("hdm-pin-desktop").Icon("pin").Label(deskLabel).OnClick(func() {
						hs.closeMenus()
						if isPinnedDesk {
							a.UnpinNoteFromDesktop(doc.ID)
						} else {
							a.PinNoteToDesktop(doc.ID)
						}
					}).Render(c)
				}
				favItem := design.NewMenuItem("hdm-pin").Label(pinLabel).OnClick(func() {
					hs.closeMenus()
					a.toggleDocFavoriteWithFeedback(doc.Kind, doc.ID, doc.Pinned)
				})
				if doc.Pinned {
					favItem.Leading(func(c *ui.Context) {
						design.Icon(c, "star-filled", 16, favoriteStarColor())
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
				design.NewMenuItem("hdm-hide").Icon("eye-off").Label("Hide").OnClick(func() {
					hs.closeMenus()
					if doc.Kind == state.DocKindWhiteboard {
						a.HideWhiteboard(doc.ID)
					} else {
						a.HideNote(doc.ID)
					}
				}).Render(c)
				design.NewMenuItem("hdm-delete").Icon("bin").Label("Move to Trash").Destructive(true).OnClick(func() {
					hs.closeMenus()
					if doc.Kind == state.DocKindWhiteboard {
						a.DeleteWhiteboardToTrash(doc.ID)
					} else {
						a.DeleteNoteToTrash(doc.ID)
					}
				}).Render(c)
			})
		pop.Absolute().
			Left(left).
			Top(top)

		parentOutside := pop.PressedOutside()
		subOutside := true
		if kind == homeItemFolder && a.folderMoreSubOpen && a.folderMoreSubSource == "home-folder" && a.folderMoreSubFolderID == folder.ID {
			subPop := a.renderFolderMoreSubmenuPopover(c, snap, left, design.MenuWSM, a.folderMoreSubRect, folder.ID, closeHomeCardMenu)
			subOutside = subPop.PressedOutside()
		}
		if parentOutside && subOutside {
			closeHomeCardMenu()
		}
	})
}

func (a *App) renderHomeBatchMoveDialog(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	selectedItems []homeGalleryItem,
) {
	hs := a.homeState()
	if !hs.batchMoveOpen {
		return
	}
	if len(selectedItems) == 0 {
		hs.batchMoveOpen = false
		return
	}

	idx := a.workspaceIdx(snap)
	// Exclude selected folders and their descendants from valid move destinations.
	blocked := make(map[string]bool)
	for _, it := range selectedItems {
		if it.Kind == homeItemFolder && it.Folder != nil {
			for id := range idx.getFolderDescendants(it.Folder.Info.ID) {
				blocked[id] = true
			}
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

	folderTree := idx.tree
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
	isCurRoot := hasCommonParent && commonParent == ""
	buildRows := func(query string) ([]batchMoveRow, []int) {
		qLow := strings.ToLower(strings.TrimSpace(query))
		var out []batchMoveRow
		if qLow == "" || strings.Contains("workspace (root)", qLow) || strings.Contains("home", qLow) {
			out = append(out, batchMoveRow{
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
					out = append(out, batchMoveRow{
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
			hs.batchMoveSelectedIdx = -1
		} else if hs.batchMoveSelectedIdx < 0 || hs.batchMoveSelectedIdx >= len(enabled) {
			hs.batchMoveSelectedIdx = 0
		}
	}
	rows, enabledIndices := buildRows(hs.batchMoveQuery)
	clampSelected(enabledIndices)
	stepBatchMove := func(delta int) {
		if len(enabledIndices) == 0 {
			return
		}
		hs.batchMoveSelectedIdx = (hs.batchMoveSelectedIdx + delta + len(enabledIndices)) % len(enabledIndices)
		hs.batchMoveScrollToSel = true
	}
	confirmBatchMove := func(liveQuery string, queryChanged bool) {
		curRows, curEnabled := buildRows(liveQuery)
		if queryChanged {
			hs.batchMoveSelectedIdx = 0
		}
		clampSelected(curEnabled)
		if hs.batchMoveSelectedIdx < 0 || hs.batchMoveSelectedIdx >= len(curEnabled) {
			return
		}
		chosen := curRows[curEnabled[hs.batchMoveSelectedIdx]]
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
					prevQ := hs.batchMoveQuery
					submitted := false
					design.TextField(c, "home-bmove-filter", &hs.batchMoveQuery, "Search folders…",
						design.WithFieldSize(design.FieldSm),
						design.WithLeadingIcon("search"),
						design.WithClearable(true),
						design.WithAutoFocus(hs.batchMoveFocus),
						design.WithOnSubmit(func(liveQ string) {
							submitted = true
							hs.batchMoveQuery = liveQ
							confirmBatchMove(liveQ, liveQ != prevQ)
						}),
					)
					hs.batchMoveFocus = false
					queryChanged := hs.batchMoveQuery != prevQ
					if queryChanged {
						rows, enabledIndices = buildRows(hs.batchMoveQuery)
						hs.batchMoveSelectedIdx = 0
						clampSelected(enabledIndices)
						hs.batchMoveScrollToSel = true
					}
					if submitted {
						return
					}

					keyUp := c.Shortcut(0, ui.KeyUp)
					keyDown := c.Shortcut(0, ui.KeyDown)
					keyEnter := c.Shortcut(0, ui.KeyEnter)
					if keyDown {
						stepBatchMove(1)
					} else if keyUp {
						stepBatchMove(-1)
					} else if keyEnter {
						confirmBatchMove(hs.batchMoveQuery, queryChanged)
						return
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
									itemEl.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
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
	if hs.isPreviewInBackoffLocked(id, updatedAt, hs.now()) {
		stale := hs.previewCache[id]
		hs.previewMu.Unlock()
		return stale
	}
	stale := hs.previewCache[id]
	var ops *noteops.Service
	if a.st != nil {
		ops = a.st.NoteOps()
	}
	if ops == nil {
		hs.previewMu.Unlock()
		return stale
	}
	if hs.previewLoading == nil {
		hs.previewLoading = make(map[string]int64)
	}
	if hs.previewSem == nil {
		hs.previewSem = make(chan struct{}, homePreviewConcurrency)
	}
	hs.previewLoading[id] = updatedAt
	sem := hs.previewSem
	gen := hs.previewGen
	hs.previewMu.Unlock()

	go func() {
		if sem != nil {
			sem <- struct{}{}
			defer func() { <-sem }()
		}
		hs.previewMu.Lock()
		staleGen := hs.previewGen != gen
		hs.previewMu.Unlock()
		if staleGen {
			return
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
		if hs.previewGen != gen {
			hs.previewMu.Unlock()
			return
		}
		if hs.previewLoading[id] == updatedAt {
			delete(hs.previewLoading, id)
		}
		if parsed != nil {
			hs.putPreviewLRULocked(id, parsed)
		} else {
			hs.recordPreviewFailureLocked(id, updatedAt, hs.now())
		}
		hs.previewMu.Unlock()

		if parsed != nil && a.st != nil {
			a.st.InvalidateCoalesced(state.InvalidateMain, "")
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

func estimateNotePreviewBytes(noteID string, entry *notePreviewEntry) int64 {
	total := int64(len(noteID)) + 128
	if entry == nil {
		return total
	}
	total += int64(len(entry.CoverBlobHash))
	for i := range entry.Blocks {
		b := &entry.Blocks[i]
		total += 120 + int64(len(b.Text)) + int64(len(b.Variant)) + int64(len(b.BlobHash))
		for j := range b.Inlines {
			seg := &b.Inlines[j]
			total += 64 + int64(len(seg.Text)) + int64(len(seg.TextColor)) + int64(len(seg.HighlightBg))
		}
		for r := range b.TableCells {
			row := b.TableCells[r]
			total += 24 + int64(len(row))*16
			for _, cell := range row {
				total += int64(len(cell))
			}
		}
	}
	return total
}

func (hs *homeViewState) isPreviewInBackoffLocked(noteID string, updatedAt int64, now time.Time) bool {
	if len(hs.previewFailed) == 0 {
		return false
	}
	fe, ok := hs.previewFailed[noteID]
	if !ok {
		return false
	}
	if fe.updatedAt != updatedAt || !now.Before(fe.retryAt) {
		delete(hs.previewFailed, noteID)
		return false
	}
	return true
}

func (hs *homeViewState) recordPreviewFailureLocked(noteID string, updatedAt int64, now time.Time) {
	if hs.previewFailed == nil {
		hs.previewFailed = make(map[string]homePreviewFailEntry)
	}
	if len(hs.previewFailed) >= homePreviewFailPruneCap {
		for k, fe := range hs.previewFailed {
			if !now.Before(fe.retryAt) {
				delete(hs.previewFailed, k)
			}
		}
		if len(hs.previewFailed) >= homePreviewFailPruneCap*2 {
			clear(hs.previewFailed)
		}
	}
	hs.previewFailed[noteID] = homePreviewFailEntry{
		updatedAt: updatedAt,
		retryAt:   now.Add(homePreviewFailBackoff),
	}
}

func (hs *homeViewState) ensurePreviewLRULocked() {
	if hs.previewCache == nil {
		hs.previewCache = make(map[string]*notePreviewEntry, homePreviewCacheCap)
	}
	if hs.previewLRU == nil {
		hs.previewLRU = list.New()
	}
	if hs.previewLRUIdx == nil {
		hs.previewLRUIdx = make(map[string]*list.Element, homePreviewCacheCap)
	}
}

func (hs *homeViewState) evictPreviewLRULocked() {
	if hs.previewLRU == nil {
		return
	}
	for hs.previewLRU.Len() > homePreviewCacheCap || (hs.previewBytes > homePreviewCacheMaxBytes && hs.previewLRU.Len() > 1) {
		front := hs.previewLRU.Front()
		if front == nil {
			break
		}
		item := hs.previewLRU.Remove(front).(homePreviewLRUItem)
		delete(hs.previewLRUIdx, item.key)
		delete(hs.previewCache, item.key)
		hs.previewBytes -= item.bytes
	}
	if hs.previewBytes < 0 {
		hs.previewBytes = 0
	}
}

func (hs *homeViewState) touchPreviewLRULocked(noteID string) {
	if hs.previewLRU != nil {
		if el, ok := hs.previewLRUIdx[noteID]; ok {
			hs.previewLRU.MoveToBack(el)
			return
		}
	}
	// Entries injected directly into hs.previewCache (e.g. unit tests) join the LRU cleanly on hit.
	if entry, ok := hs.previewCache[noteID]; ok {
		hs.ensurePreviewLRULocked()
		sz := estimateNotePreviewBytes(noteID, entry)
		el := hs.previewLRU.PushBack(homePreviewLRUItem{key: noteID, bytes: sz})
		hs.previewLRUIdx[noteID] = el
		hs.previewBytes += sz
		hs.evictPreviewLRULocked()
	}
}

func (hs *homeViewState) putPreviewLRULocked(noteID string, entry *notePreviewEntry) {
	hs.ensurePreviewLRULocked()
	sz := estimateNotePreviewBytes(noteID, entry)
	hs.previewCache[noteID] = entry
	delete(hs.previewFailed, noteID)
	if el, ok := hs.previewLRUIdx[noteID]; ok {
		prev := el.Value.(homePreviewLRUItem)
		hs.previewBytes -= prev.bytes
		el.Value = homePreviewLRUItem{key: noteID, bytes: sz}
		hs.previewBytes += sz
		hs.previewLRU.MoveToBack(el)
	} else {
		el := hs.previewLRU.PushBack(homePreviewLRUItem{key: noteID, bytes: sz})
		hs.previewLRUIdx[noteID] = el
		hs.previewBytes += sz
	}
	hs.evictPreviewLRULocked()
}

type rawPreviewMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

type rawPreviewNode struct {
	Type    string           `json:"type"`
	Text    string           `json:"text,omitempty"`
	Attrs   map[string]any   `json:"attrs,omitempty"`
	Marks   []rawPreviewMark `json:"marks,omitempty"`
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
			txt, segs := extractMiniInlineContent(n, 44, "")
			if txt == "" {
				continue
			}
			lvl := miniIntAttr(n.Attrs, "level", 2)
			*out = append(*out, miniBlock{Kind: miniHeading, Level: lvl, Text: txt, Inlines: segs})

		case "toggleHeading", "toggleBlock":
			var sumText string
			var sumSegs []miniInlineSeg
			for _, ch := range n.Content {
				if ch.Type == "toggleHeadingSummary" || ch.Type == "toggleBlockSummary" {
					sumText, sumSegs = extractMiniInlineContent(ch, 40, "▸ ")
				}
			}
			if sumText == "" {
				sumText, sumSegs = extractMiniInlineContent(n, 40, "▸ ")
			}
			if sumText != "" {
				lvl := miniIntAttr(n.Attrs, "level", 3)
				*out = append(*out, miniBlock{Kind: miniHeading, Level: lvl, Text: sumText, Inlines: sumSegs})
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
			rawPlain := extractMiniInlineText(n)
			if rawPlain == "" {
				continue
			}
			if strings.HasPrefix(rawPlain, "$$") && strings.HasSuffix(rawPlain, "$$") && len(rawPlain) > 4 {
				inner := strings.TrimSpace(rawPlain[2 : len(rawPlain)-2])
				if inner != "" {
					*out = append(*out, miniBlock{Kind: miniMath, Text: inner})
					continue
				}
			}
			txt, segs := extractMiniInlineContent(n, 96, "")
			if txt == "" {
				continue
			}
			*out = append(*out, miniBlock{Kind: miniParagraph, Text: txt, Inlines: segs})

		case "bulletList":
			for idx, li := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt, segs := extractMiniInlineContent(li, 54, "")
				if txt == "" {
					continue
				}
				*out = append(*out, miniBlock{Kind: miniBullet, Text: txt, Inlines: segs})
			}

		case "orderedList":
			start := miniIntAttr(n.Attrs, "start", 1)
			for idx, li := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt, segs := extractMiniInlineContent(li, 54, "")
				if txt == "" {
					continue
				}
				*out = append(*out, miniBlock{
					Kind:    miniOrdered,
					Variant: fmt.Sprintf("%d.", start+idx),
					Text:    txt,
					Inlines: segs,
				})
			}

		case "taskList":
			for idx, ti := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt, segs := extractMiniInlineContent(ti, 50, "")
				if txt == "" {
					continue
				}
				checked, _ := ti.Attrs["checked"].(bool)
				*out = append(*out, miniBlock{Kind: miniTask, Checked: checked, Text: txt, Inlines: segs})
			}

		case "blockquote":
			txt, segs := extractMiniInlineContent(n, 74, "")
			if txt == "" {
				continue
			}
			*out = append(*out, miniBlock{Kind: miniQuote, Text: txt, Inlines: segs})

		case "callout":
			txt, segs := extractMiniInlineContent(n, 64, "")
			variant, _ := n.Attrs["variant"].(string)
			if strings.TrimSpace(variant) == "" {
				variant = "info"
			}
			if txt == "" {
				txt = "Note"
			}
			*out = append(*out, miniBlock{Kind: miniCallout, Variant: variant, Text: txt, Inlines: segs})

		case "codeBlock":
			lang, _ := n.Attrs["language"].(string)
			normLang := tiptap.NormalizeCodeLanguage(lang)
			codeTxt := extractMiniCodeText(n)
			if normLang == "mermaid" && strings.TrimSpace(codeTxt) != "" {
				*out = append(*out, miniBlock{Kind: miniMermaid, Text: strings.TrimSpace(codeTxt)})
				continue
			}
			lines := splitHomeExcerptLines(codeTxt, 2)
			preview := strings.Join(lines, "\n")
			if preview == "" {
				preview = formatEmptyCodePreviewLabel(normLang, lang)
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
				*out = append(*out, miniBlock{Kind: miniMath, Text: latex})
			}

		case "moteWhiteboard":
			wbTitle, _ := n.Attrs["title"].(string)
			if strings.TrimSpace(wbTitle) == "" {
				wbTitle = "Embedded Canvas"
			}
			*out = append(*out, miniBlock{Kind: miniWhiteboard, Text: truncateRunes(wbTitle, 28)})

		case "moteAttachment":
			name, _ := n.Attrs["name"].(string)
			if strings.TrimSpace(name) == "" {
				name, _ = n.Attrs["filename"].(string)
			}
			if strings.TrimSpace(name) == "" {
				name = "Attachment"
			}
			*out = append(*out, miniBlock{Kind: miniAttachment, Text: truncateRunes(strings.TrimSpace(name), 32)})

		case "moteCollection":
			colTitle, _ := n.Attrs["title"].(string)
			if strings.TrimSpace(colTitle) == "" {
				colTitle = "Collection"
			}
			*out = append(*out, miniBlock{Kind: miniCollection, Text: truncateRunes(strings.TrimSpace(colTitle), 28)})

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

func extractMiniCodeText(n rawPreviewNode) string {
	var b strings.Builder
	var walk func(node rawPreviewNode)
	walk = func(node rawPreviewNode) {
		if node.Type == "text" {
			b.WriteString(node.Text)
			return
		}
		if node.Type == "hardBreak" {
			b.WriteByte('\n')
			return
		}
		for _, ch := range node.Content {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}

func parseMiniRawMarks(marks []rawPreviewMark) (miniMarkBits, string, string) {
	var bits miniMarkBits
	var textCol, hlBg string
	for _, m := range marks {
		switch m.Type {
		case "bold":
			bits |= miniMarkBold
		case "italic":
			bits |= miniMarkItalic
		case "strike":
			bits |= miniMarkStrike
		case "underline":
			bits |= miniMarkUnderline
		case "code":
			bits |= miniMarkCode
		case "link":
			bits |= miniMarkLink
		case "textStyle":
			if c, _ := m.Attrs["color"].(string); strings.TrimSpace(c) != "" {
				textCol = strings.TrimSpace(c)
			}
		case "highlight":
			if c, _ := m.Attrs["color"].(string); strings.TrimSpace(c) != "" {
				hlBg = strings.TrimSpace(c)
			} else {
				hlBg = "light-yellow"
			}
		}
	}
	return bits, textCol, hlBg
}

func miniSegStyleEqual(a, b miniInlineSeg) bool {
	return a.IsMath == b.IsMath && a.Marks == b.Marks && a.TextColor == b.TextColor && a.HighlightBg == b.HighlightBg
}

// extractMiniInlineContent extracts both a clean fallback string and structured text/inline-math/marks
// segments for miniature note previews. Returns nil segs when the node contains neither inline math
// nor rich marks so unstyled blocks stay on the fast plain ui.Text path.
func extractMiniInlineContent(n rawPreviewNode, maxRunes int, prefix string) (string, []miniInlineSeg) {
	var raw []miniInlineSeg
	appendSeg := func(seg miniInlineSeg) {
		if seg.Text == "" {
			return
		}
		if !seg.IsMath && len(raw) > 0 && !raw[len(raw)-1].IsMath && miniSegStyleEqual(raw[len(raw)-1], seg) {
			raw[len(raw)-1].Text += seg.Text
			return
		}
		raw = append(raw, seg)
	}
	appendMath := func(latex string) {
		latex = strings.TrimSpace(latex)
		if latex == "" {
			return
		}
		raw = append(raw, miniInlineSeg{Text: latex, IsMath: true})
	}

	var walk func(node rawPreviewNode)
	walk = func(node rawPreviewNode) {
		switch node.Type {
		case "text":
			bits, tc, hl := parseMiniRawMarks(node.Marks)
			if bits&miniMarkCode != 0 {
				// Inline code stays literal (never scan $...$ inside inline code).
				appendSeg(miniInlineSeg{Text: node.Text, Marks: bits, TextColor: tc, HighlightBg: hl})
				return
			}
			for _, seg := range scanMiniInlineDollarMath(node.Text) {
				if seg.IsMath {
					appendMath(seg.Text)
				} else {
					appendSeg(miniInlineSeg{Text: seg.Text, Marks: bits, TextColor: tc, HighlightBg: hl})
				}
			}
		case "hardBreak":
			appendSeg(miniInlineSeg{Text: " "})
		case "inlineMath":
			if latex, _ := node.Attrs["latex"].(string); strings.TrimSpace(latex) != "" {
				appendMath(latex)
			}
		case "noteLink":
			lbl, _ := node.Attrs["label"].(string)
			if strings.TrimSpace(lbl) == "" {
				lbl, _ = node.Attrs["rawTarget"].(string)
			}
			if strings.TrimSpace(lbl) != "" {
				appendSeg(miniInlineSeg{Text: strings.TrimSpace(lbl), Marks: miniMarkNoteLink})
			}
		default:
			for i, ch := range node.Content {
				if i > 0 && (ch.Type == "paragraph" || ch.Type == "heading") && len(raw) > 0 {
					appendSeg(miniInlineSeg{Text: " "})
				}
				walk(ch)
			}
		}
	}
	walk(n)

	return finalizeMiniInlineSegments(raw, maxRunes, prefix)
}

func parseMiniPlainWithInlineMath(s string, maxRunes int) (string, []miniInlineSeg) {
	return finalizeMiniInlineSegments(scanMiniInlineDollarMath(s), maxRunes, "")
}

func finalizeMiniInlineSegments(raw []miniInlineSeg, maxRunes int, prefix string) (string, []miniInlineSeg) {
	// Normalize whitespace inside plain segments while preserving boundary spacing around math and marks.
	norm := make([]miniInlineSeg, 0, len(raw))
	hasRich := false
	for _, seg := range raw {
		if seg.IsMath {
			if seg.Text != "" {
				hasRich = true
				norm = append(norm, seg)
			}
			continue
		}
		if seg.Marks != 0 || seg.TextColor != "" || seg.HighlightBg != "" {
			hasRich = true
		}
		collapsed := collapseMiniWhitespace(seg.Text)
		if collapsed == "" {
			continue
		}
		seg.Text = collapsed
		if len(norm) > 0 && !norm[len(norm)-1].IsMath {
			prev := norm[len(norm)-1].Text
			if strings.HasSuffix(prev, " ") && strings.HasPrefix(seg.Text, " ") {
				seg.Text = seg.Text[1:]
				if seg.Text == "" {
					continue
				}
			}
			if miniSegStyleEqual(norm[len(norm)-1], seg) {
				norm[len(norm)-1].Text += seg.Text
				continue
			}
		}
		norm = append(norm, seg)
	}
	// Trim outer leading/trailing spaces.
	for len(norm) > 0 && !norm[0].IsMath {
		norm[0].Text = strings.TrimLeft(norm[0].Text, " ")
		if norm[0].Text == "" {
			norm = norm[1:]
		} else {
			break
		}
	}
	for len(norm) > 0 && !norm[len(norm)-1].IsMath {
		norm[len(norm)-1].Text = strings.TrimRight(norm[len(norm)-1].Text, " ")
		if norm[len(norm)-1].Text == "" {
			norm = norm[:len(norm)-1]
		} else {
			break
		}
	}
	if len(norm) == 0 {
		return "", nil
	}

	var plain strings.Builder
	for _, seg := range norm {
		plain.WriteString(seg.Text)
	}
	plainStr := strings.TrimSpace(plain.String())
	if plainStr == "" {
		return "", nil
	}
	if !hasRich {
		if prefix != "" {
			return prefix + truncateRunes(plainStr, maxRunes), nil
		}
		return truncateRunes(plainStr, maxRunes), nil
	}

	// Truncate structured segments cleanly without ever slicing inside a LaTeX expression.
	var out []miniInlineSeg
	if prefix != "" {
		out = append(out, miniInlineSeg{Text: prefix})
	}
	rem := maxRunes
	truncated := false
	for _, seg := range norm {
		if rem <= 0 {
			truncated = true
			break
		}
		if seg.IsMath {
			out = append(out, seg)
			cost := max(2, min(10, utf8.RuneCountInString(seg.Text)/2))
			rem -= cost
			continue
		}
		rs := []rune(seg.Text)
		if len(rs) <= rem {
			out = append(out, seg)
			rem -= len(rs)
		} else {
			cut := strings.TrimRight(string(rs[:rem]), " ")
			if cut != "" {
				cp := seg
				cp.Text = cut + "…"
				out = append(out, cp)
			} else {
				out = append(out, miniInlineSeg{Text: "…"})
			}
			truncated = true
			rem = 0
			break
		}
	}
	if truncated && len(out) > 0 && out[len(out)-1].IsMath {
		out = append(out, miniInlineSeg{Text: "…"})
	}
	if prefix != "" {
		return prefix + truncateRunes(plainStr, maxRunes), out
	}
	return truncateRunes(plainStr, maxRunes), out
}

func collapseMiniWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		lastSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// scanMiniInlineDollarMath splits raw text nodes containing unparsed inline $...$ formulas
// (including "$K $" with a trailing space) while rejecting currency ($100, $100-$200, $5 and $10)
// and shell variables ($HOME/$USER).
func scanMiniInlineDollarMath(s string) []miniInlineSeg {
	if !strings.ContainsRune(s, '$') {
		if s == "" {
			return nil
		}
		return []miniInlineSeg{{Text: s}}
	}
	var out []miniInlineSeg
	var plain strings.Builder
	flushPlain := func() {
		if plain.Len() > 0 {
			out = append(out, miniInlineSeg{Text: plain.String()})
			plain.Reset()
		}
	}
	isASCIIAlnum := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
	}
	isPureCurrency := func(str string) bool {
		if str == "" {
			return false
		}
		hasDigit := false
		for i := 0; i < len(str); i++ {
			ch := str[i]
			if ch >= '0' && ch <= '9' {
				hasDigit = true
			} else if ch != '.' && ch != ',' {
				return false
			}
		}
		return hasDigit
	}

	n := len(s)
	for i := 0; i < n; {
		if s[i] == '$' && (i == 0 || (s[i-1] != '\\' && !isASCIIAlnum(s[i-1]))) &&
			i+1 < n && s[i+1] != '$' {
			closeIdx := -1
			for j := i + 1; j < n; j++ {
				if s[j] == '\n' || s[j] == '\r' {
					break
				}
				if s[j] == '\\' {
					j++
					continue
				}
				if s[j] == '$' {
					if j > i+1 && !(j+1 < n && (s[j+1] == '$' || isASCIIAlnum(s[j+1]) || s[j+1] == '{')) {
						closeIdx = j
					}
					break
				}
			}
			if closeIdx > i+1 {
				rawInner := s[i+1 : closeIdx]
				trimmed := strings.TrimSpace(rawInner)
				hasEdgeSpace := rawInner[0] == ' ' || rawInner[0] == '\t' || rawInner[len(rawInner)-1] == ' ' || rawInner[len(rawInner)-1] == '\t'
				valid := trimmed != "" && !isPureCurrency(trimmed)
				if valid && hasEdgeSpace {
					if trimmed[0] >= '0' && trimmed[0] <= '9' && strings.ContainsAny(trimmed, " \t") {
						valid = false
					} else if strings.ContainsAny(trimmed, " \t") && !strings.ContainsAny(trimmed, `\^_=<>+-*/{}`) {
						valid = false
					}
				}
				if valid {
					flushPlain()
					out = append(out, miniInlineSeg{Text: trimmed, IsMath: true})
					i = closeIdx + 1
					continue
				}
			}
		}
		plain.WriteByte(s[i])
		i++
	}
	flushPlain()
	return out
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

type miniTextOpts struct {
	fontSize   float32
	lineHeight float32
	fontWeight int
	maxLines   int
	grow       bool
	compact    bool
	color      ui.Color
}

type miniMathObj struct {
	box    *renderers.MathBox
	scale  float32
	ascent float32
	padX   float32
}

func resolveMiniTextColor(spec string) (ui.Color, bool) {
	low := strings.ToLower(strings.TrimSpace(spec))
	if low == "" {
		return ui.Color{}, false
	}
	if col, ok := theme.TextColor(low); ok {
		return col, true
	}
	for _, fc := range theme.FontColors {
		if fc.Name == "" {
			continue
		}
		if strings.EqualFold(fmt.Sprintf("#%06x", fc.Hex), low) {
			if col, ok := theme.TextColor(fc.Name); ok {
				return col, true
			}
		}
	}
	if col, ok := parseMiniHexColor(low); ok {
		return theme.Lift(col, 4.5), true
	}
	return ui.Color{}, false
}

func resolveMiniHighlightColor(spec string) ui.Color {
	low := strings.ToLower(strings.TrimSpace(spec))
	if col, ok := theme.BgColor(low); ok {
		return col
	}
	if col, ok := parseMiniHexColor(low); ok {
		if !theme.Dark() {
			return col
		}
		return theme.Mark(col)
	}
	if col, ok := theme.BgColor("light-yellow"); ok {
		return col
	}
	return theme.Selection()
}

func parseMiniHexColor(s string) (ui.Color, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(h) != 3 && len(h) != 6 {
		return ui.Color{}, false
	}
	var vals [6]uint8
	for i := 0; i < len(h); i++ {
		ch := h[i]
		switch {
		case '0' <= ch && ch <= '9':
			vals[i] = ch - '0'
		case 'a' <= ch && ch <= 'f':
			vals[i] = ch - 'a' + 10
		case 'A' <= ch && ch <= 'F':
			vals[i] = ch - 'A' + 10
		default:
			return ui.Color{}, false
		}
	}
	if len(h) == 3 {
		return ui.Color{R: vals[0] * 17, G: vals[1] * 17, B: vals[2] * 17, A: 255}, true
	}
	return ui.Color{R: vals[0]<<4 | vals[1], G: vals[2]<<4 | vals[3], B: vals[4]<<4 | vals[5], A: 255}, true
}

func (a *App) renderMiniTextBlock(c *ui.Context, key, plain string, inlines []miniInlineSeg, opts miniTextOpts) {
	if len(inlines) == 0 {
		t := ui.Text(c, plain)
		if key != "" {
			t.Key(key)
		}
		if opts.maxLines == 1 {
			t.SingleLine()
		} else if opts.maxLines > 1 {
			t.MaxLines(opts.maxLines)
		}
		if opts.grow {
			t.Grow(1).MinWidth(0)
		} else {
			t.Shrink(0)
		}
		t.Font(theme.UIFamily()).FontSize(opts.fontSize)
		if opts.fontWeight > 0 {
			t.FontWeight(opts.fontWeight)
		}
		if opts.lineHeight > 0 {
			t.FixedLineHeight(opts.lineHeight)
		}
		t.TextColor(opts.color)
		return
	}

	spans := make([]ui.Span, 0, len(inlines))
	mathObjs := make(map[int]miniMathObj, 4)
	runeOff := 0
	maxObjW := float32(170)
	if opts.compact {
		maxObjW = 105
	}
	mathFontSize := opts.fontSize * 1.06
	for _, seg := range inlines {
		if !seg.IsMath {
			if seg.Text == "" {
				continue
			}
			sp := ui.Span{Text: seg.Text}
			if seg.Marks&miniMarkBold != 0 {
				sp.Weight = 600
				if seg.TextColor == "" && seg.Marks&(miniMarkLink|miniMarkNoteLink|miniMarkCode) == 0 {
					sp.Color = design.Alpha(design.ColorForeground(), 0.90)
				}
			}
			if seg.Marks&miniMarkItalic != 0 {
				sp.Italic = true
			}
			if seg.Marks&miniMarkStrike != 0 {
				sp.Strikethrough = true
			}
			if seg.Marks&miniMarkUnderline != 0 {
				sp.Underline = true
			}
			if seg.Marks&miniMarkCode != 0 {
				sp.Font = theme.MonoFamily()
				sp.Size = max(7.5, opts.fontSize-0.5)
				sp.Color = theme.CodeText()
				sp.Background = theme.CodeBg()
				sp.Radius = 2.5
				sp.PaddingX = 2.5
			}
			if seg.Marks&miniMarkLink != 0 {
				sp.Color = design.ColorBrandAccent()
				sp.Underline = true
			}
			if seg.Marks&miniMarkNoteLink != 0 {
				sp.Color = design.ColorBrandAccent()
				sp.Background = design.Alpha(design.ColorBrandAccent(), 0.08)
				sp.Radius = 2.5
				sp.PaddingX = 2
			}
			if seg.TextColor != "" {
				if col, ok := resolveMiniTextColor(seg.TextColor); ok {
					sp.Color = col
				}
			}
			if seg.HighlightBg != "" {
				sp.Background = resolveMiniHighlightColor(seg.HighlightBg)
				sp.Radius = 2
				sp.PaddingX = 1.5
			}
			spans = append(spans, sp)
			runeOff += utf8.RuneCountInString(seg.Text)
			continue
		}
		box := a.renderer.LayoutMathCached(seg.Text, mathFontSize, false)
		if box == nil || box.Width <= 0 {
			continue
		}
		const padX float32 = 1.5
		scale := float32(1)
		if box.Width > maxObjW-2*padX {
			scale = max(0.55, (maxObjW-2*padX)/box.Width)
		}
		objW := max(float32(5), min(maxObjW, box.Width*scale+2*padX))
		objH := max(opts.fontSize*0.72, box.Ascent*scale+0.5)
		objD := max(float32(1.5), box.Descent*scale+0.5)
		mathObjs[runeOff] = miniMathObj{
			box:    box,
			scale:  scale,
			ascent: objH,
			padX:   padX,
		}
		spans = append(spans, ui.Span{
			Text:          "\uFFFC",
			ObjectWidth:   objW,
			ObjectHeight:  objH,
			ObjectDescent: objD,
		})
		runeOff++
	}
	if len(spans) == 0 {
		return
	}

	rt := ui.RichText(c, spans...)
	if key != "" {
		rt.Key(key)
	}
	if opts.maxLines == 1 {
		rt.SingleLine()
	} else if opts.maxLines > 1 {
		rt.MaxLines(opts.maxLines)
	}
	if opts.grow {
		rt.Grow(1).MinWidth(0)
	} else {
		rt.Shrink(0)
	}
	rt.Font(theme.UIFamily()).FontSize(opts.fontSize)
	if opts.fontWeight > 0 {
		rt.FontWeight(opts.fontWeight)
	}
	if opts.lineHeight > 0 && opts.fontSize > 0 {
		rt.LineHeight(opts.lineHeight / opts.fontSize)
	}
	ink := opts.color
	rt.TextColor(ink)
	if len(mathObjs) > 0 {
		rt.DrawObjects(func(p *ui.Painter, at int, r ui.Rect) {
			obj, ok := mathObjs[at]
			if !ok || obj.box == nil {
				return
			}
			drawX := r.X + obj.padX
			baselineY := r.Y + obj.ascent
			p.Clip(r, 0, func() {
				if obj.scale != 1 {
					p.Transform(ui.Scaling(obj.scale, obj.scale), drawX, baselineY, func() {
						renderers.PaintMathBox(p, obj.box, drawX, baselineY, ink)
					})
				} else {
					renderers.PaintMathBox(p, obj.box, drawX, baselineY, ink)
				}
			})
		})
	}
}

func (a *App) renderMiniMathBlock(c *ui.Context, key, latex string, compact bool) {
	baseFontSize := float32(11.5)
	padX, padY := float32(8), float32(5)
	minH, maxH := float32(22), float32(46)
	estW := float32(220)
	if compact {
		baseFontSize = 9.5
		padX, padY = 5, 3
		minH, maxH = 17, 30
		estW = 130
	}

	box := a.renderer.LayoutMathCached(latex, baseFontSize, true)
	frame := ui.Box(c).Key(key).
		FillWidth().
		Shrink(0).
		Radius(4).
		Background(design.Alpha(design.ColorMuted(), 0.55)).
		Clip()

	frameW := frame.Bounds().W
	if frameW <= 0 {
		frameW = estW
	}
	estAvailW := max(float32(24), frameW-2*padX)
	estScale := float32(1)
	if box != nil && box.Width > estAvailW && box.Width > 0 {
		estScale = max(0.45, estAvailW/box.Width)
	}
	frameH := minH
	if box != nil {
		frameH = clampF32(box.Height()*estScale+2*padY, minH, maxH)
	}
	frame.Height(frameH)

	ink := design.ColorForeground()
	frame.Draw(func(p *ui.Painter, r ui.Rect) {
		if box == nil || r.W <= 2 || r.H <= 2 {
			return
		}
		availW := max(float32(1), r.W-2*padX)
		availH := max(float32(1), r.H-2*padY)
		scale := float32(1)
		if box.Width > availW && box.Width > 0 {
			scale = min(scale, availW/box.Width)
		}
		if box.Height() > availH && box.Height() > 0 {
			scale = min(scale, availH/box.Height())
		}
		if scale < 0.42 {
			scale = 0.42
		}
		drawW := box.Width * scale
		drawH := box.Height() * scale
		drawX := r.X + padX + max(float32(0), (availW-drawW)/2)
		baselineY := r.Y + padY + (availH-drawH)/2 + box.Ascent*scale
		p.Clip(r, 4, func() {
			if scale != 1 {
				p.Transform(ui.Scaling(scale, scale), drawX, baselineY, func() {
					renderers.PaintMathBox(p, box, drawX, baselineY, ink)
				})
			} else {
				renderers.PaintMathBox(p, box, drawX, baselineY, ink)
			}
		})
	})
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
			a.renderMiniTextBlock(c, k, b.Text, b.Inlines, miniTextOpts{
				fontSize:   fs,
				lineHeight: fs * 1.35,
				fontWeight: 600,
				maxLines:   1,
				compact:    compact,
				color:      design.Alpha(design.ColorForeground(), 0.92),
			})
			shown++

		case miniParagraph:
			txt := b.Text
			if compact && len(b.Inlines) == 0 {
				txt = truncateRunes(txt, 72)
			}
			a.renderMiniTextBlock(c, k, txt, b.Inlines, miniTextOpts{
				fontSize:   bodySize,
				lineHeight: bodySize * 1.48,
				maxLines:   2,
				compact:    compact,
				color:      design.ColorMutedForeground(),
			})
			shown++

		case miniBullet:
			ui.Row(c).Key(k).FillWidth().Shrink(0).Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(3, 3).Radius(1.5).Background(theme.TextPlaceholder()).Shrink(0)
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.4,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      design.ColorMutedForeground(),
				})
			})
			shown++

		case miniOrdered:
			ui.Row(c).Key(k).FillWidth().Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, b.Variant).
					SingleLine().
					Shrink(0).
					Font(theme.UIFamily()).
					FontSize(bodySize - 0.5).
					FixedLineHeight((bodySize - 0.5) * 1.4).
					TextColor(design.ColorPlaceholder())
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.4,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      design.ColorMutedForeground(),
				})
			})
			shown++

		case miniTask:
			ui.Row(c).Key(k).FillWidth().Shrink(0).Gap(5).AlignItems(ui.Center).Children(func() {
				box := ui.Box(c).Size(8, 8).Radius(2).Center().Shrink(0)
				if b.Checked {
					box.Background(design.ColorBrandAccent()).Children(func() {
						design.Icon(c, "todo-check", 6, design.ColorBrandAccentForeground())
					})
				} else {
					box.Border(0.75, theme.TodoBox())
				}
				txtCol := design.ColorMutedForeground()
				if b.Checked {
					txtCol = theme.TodoDone()
				}
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.4,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      txtCol,
				})
			})
			shown++

		case miniQuote:
			ui.Row(c).Key(k).FillWidth().Shrink(0).Gap(6).AlignItems(ui.Stretch).Padding(1, 0).Children(func() {
				ui.Box(c).Width(2).Radius(1).Background(theme.QuoteBar()).Shrink(0)
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.4,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      design.ColorMutedForeground(),
				})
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
				accentCol = design.ColorBrandAccent()
			}
			ui.Row(c).Key(k).FillWidth().Shrink(0).Padding(4, 6).Gap(5).Radius(5).
				Background(bg).Border(0.5, borderCol).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(2.5, 10).Radius(1.25).Background(accentCol).Shrink(0)
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.35,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      design.ColorForeground(),
				})
			})
			shown++

		case miniCode:
			ui.Column(c).Key(k).FillWidth().Shrink(0).Padding(4, 6).Radius(5).
				Background(theme.CodeBg()).Border(0.5, theme.CodeBorder()).Children(func() {
				ui.Text(c, b.Text).
					MaxLines(2).
					Font(theme.MonoFamily()).
					FontSize(8).
					FixedLineHeight(11).
					TextColor(theme.CodeText())
			})
			shown++

		case miniMermaid:
			layout := a.renderer.LayoutMermaidCached(b.Text)
			if layout == nil || layout.Diagram.Error != "" || layout.Width <= 0 || layout.Height <= 0 {
				lines := splitHomeExcerptLines(b.Text, 2)
				ui.Column(c).Key(k).FillWidth().Shrink(0).Padding(4, 6).Radius(5).
					Background(theme.CodeBg()).Border(0.5, theme.CodeBorder()).Children(func() {
					ui.Text(c, truncateRunes(strings.Join(lines, "\n"), 64)).
						MaxLines(2).
						Font(theme.MonoFamily()).
						FontSize(8).
						FixedLineHeight(11).
						TextColor(theme.CodeText())
				})
				shown++
				continue
			}
			diagH := float32(52)
			pad := float32(5)
			if compact {
				diagH = 34
				pad = 3
			}
			dark := theme.Dark()
			ui.Box(c).Key(k).FillWidth().Height(diagH).Shrink(0).Radius(5).
				Background(design.Alpha(design.ColorMuted(), 0.45)).
				Border(0.5, design.ColorBorder()).
				Clip().
				Draw(func(p *ui.Painter, r ui.Rect) {
					availW := max(1, r.W-2*pad)
					availH := max(1, r.H-2*pad)
					scale := min(availW/layout.Width, availH/layout.Height)
					if scale > 1 {
						scale = 1
					}
					dw := layout.Width * scale
					dh := layout.Height * scale
					dst := ui.Rect{
						X: r.X + pad + (availW-dw)/2,
						Y: r.Y + pad + (availH-dh)/2,
						W: dw,
						H: dh,
					}
					p.Clip(r, 5, func() {
						renderers.PaintMermaidLayout(p, dst, dark, layout)
					})
				})
			shown++

		case miniTable:
			rows := max(b.TableRows, 2)
			cols := max(b.TableCols, 2)
			rowUnit := float32(12)
			if compact {
				rows = min(rows, 2)
				rowUnit = 10
			}
			tableH := float32(rows)*rowUnit + 2
			cells := b.TableCells
			hdrFill := theme.TableHeader()
			ruleCol := theme.TableLine()
			hdrInk := design.ColorForeground()
			cellInk := design.ColorMutedForeground()
			ui.Box(c).Key(k).FillWidth().Height(tableH).Shrink(0).Radius(4).Clip().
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
							p.Text(r.X+float32(ci)*colW+4, r.Y+float32(ri)*rowH+1.5, val, 7.2, col)
						}
					}
				})
			shown++

		case miniImage:
			imgH := float32(54)
			if compact {
				imgH = 30
			}
			a.renderMiniImageThumb(c, k, b.BlobHash, imgH)
			shown++

		case miniMath:
			a.renderMiniMathBlock(c, k, b.Text, compact)
			shown++

		case miniWhiteboard:
			ui.Row(c).Key(k).FillWidth().Shrink(0).Padding(4, 6).Gap(4).Radius(5).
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

		case miniAttachment:
			ui.Row(c).Key(k).FillWidth().Shrink(0).Padding(3, 6).Gap(4).Radius(4).
				Background(design.ColorMuted()).Border(0.5, design.ColorBorder()).AlignItems(ui.Center).Children(func() {
				design.Icon(c, "paperclip", 9, design.ColorMutedForeground())
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(8.5).
					TextColor(design.ColorMutedForeground())
			})
			shown++

		case miniCollection:
			ui.Row(c).Key(k).FillWidth().Shrink(0).Padding(3.5, 6).Gap(4).Radius(5).
				Background(design.Alpha(design.ColorBrandAccent(), 0.08)).
				Border(0.5, design.Alpha(design.ColorBrandAccent(), 0.22)).
				AlignItems(ui.Center).Children(func() {
				design.Icon(c, "layers", 9, design.ColorBrandAccent())
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(8.5).
					FontWeight(500).
					TextColor(design.ColorForeground())
			})
			shown++

		case miniDivider:
			ui.Box(c).Key(k).FillWidth().Height(0.5).Shrink(0).Margin(2, 0).Background(theme.LineDivider())
			shown++
		}
	}
}

func (a *App) renderMiniImageThumb(c *ui.Context, key, blobHash string, h float32) {
	bmp := a.st.GetBlobBitmap(blobHash, 320)
	box := ui.Box(c).Key(key).
		FillWidth().
		Height(h).
		Shrink(0).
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

func (hs *homeViewState) isWhiteboardThumbLoading(wbID string) bool {
	if hs == nil || wbID == "" {
		return false
	}
	hs.wbSceneMu.Lock()
	_, loading := hs.wbThumbLoading[wbID]
	hs.wbSceneMu.Unlock()
	return loading
}

func (hs *homeViewState) touchWBThumbLRULocked(id string) {
	n := len(hs.wbThumbLRU)
	if n > 0 && hs.wbThumbLRU[n-1] == id {
		return
	}
	for i := n - 2; i >= 0; i-- {
		if hs.wbThumbLRU[i] == id {
			copy(hs.wbThumbLRU[i:], hs.wbThumbLRU[i+1:])
			hs.wbThumbLRU[n-1] = id
			return
		}
	}
	hs.wbThumbLRU = append(hs.wbThumbLRU, id)
}

func (hs *homeViewState) putWBThumbLRULocked(id string, entry wbThumbEntry) {
	if hs.wbThumbRaw == nil {
		hs.wbThumbRaw = make(map[string]wbThumbEntry, wbThumbCacheCap)
	}
	hs.wbThumbRaw[id] = entry
	hs.touchWBThumbLRULocked(id)
	for len(hs.wbThumbLRU) > wbThumbCacheCap {
		evict := hs.wbThumbLRU[0]
		copy(hs.wbThumbLRU, hs.wbThumbLRU[1:])
		hs.wbThumbLRU[len(hs.wbThumbLRU)-1] = ""
		hs.wbThumbLRU = hs.wbThumbLRU[:len(hs.wbThumbLRU)-1]
		delete(hs.wbThumbRaw, evict)
	}
}

func (a *App) getOrGenerateHomeWhiteboardSVG(wbID string, updatedAt int64) string {
	id := strings.TrimSpace(wbID)
	if id == "" {
		return ""
	}
	hs := a.homeState()
	hs.wbSceneMu.Lock()
	if cached, ok := hs.wbThumbRaw[id]; ok && cached.UpdatedAt == updatedAt {
		hs.touchWBThumbLRULocked(id)
		hs.wbSceneMu.Unlock()
		return cached.RawSVG
	}
	if loadingVer, loading := hs.wbThumbLoading[id]; loading && loadingVer == updatedAt {
		stale := hs.wbThumbRaw[id].RawSVG
		hs.wbSceneMu.Unlock()
		return stale
	}
	stale := hs.wbThumbRaw[id].RawSVG
	var ops *noteops.Service
	if a.st != nil {
		ops = a.st.NoteOps()
	}
	if ops == nil {
		hs.wbSceneMu.Unlock()
		return stale
	}
	if hs.wbThumbLoading == nil {
		hs.wbThumbLoading = make(map[string]int64)
	}
	if hs.wbThumbSem == nil {
		hs.wbThumbSem = make(chan struct{}, homeWBThumbConcurrency)
	}
	hs.wbThumbLoading[id] = updatedAt
	sem := hs.wbThumbSem
	gen := hs.wbThumbGen
	hs.wbSceneMu.Unlock()

	go func() {
		if sem != nil {
			sem <- struct{}{}
			defer func() { <-sem }()
		}
		hs.wbSceneMu.Lock()
		staleGen := hs.wbThumbGen != gen
		hs.wbSceneMu.Unlock()
		if staleGen {
			return
		}
		svg := a.buildWhiteboardThumbnailSVGFromDB(id)
		hs.wbSceneMu.Lock()
		if hs.wbThumbGen != gen {
			hs.wbSceneMu.Unlock()
			return
		}
		if hs.wbThumbLoading[id] == updatedAt {
			delete(hs.wbThumbLoading, id)
		}
		hs.putWBThumbLRULocked(id, wbThumbEntry{UpdatedAt: updatedAt, RawSVG: svg})
		hs.wbSceneMu.Unlock()
		if a.st != nil {
			a.st.InvalidateCoalesced(state.InvalidateMain, "")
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
	hs.putWBThumbLRULocked(id, wbThumbEntry{UpdatedAt: updatedAt, RawSVG: svg})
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
	return whiteboard.SceneToThumbnailSVG(scene, a.sceneNoteSummaries(scene))
}

// sceneNoteSummaries resolves only the live note summaries referenced by ElementNoteCard items
// in scene using O(1) AppState.FindNote lookups (lazily falling back to snap.HiddenNotes only
// when a referenced note is absent from the foreground index while hidden items are unlocked).
func (a *App) sceneNoteSummaries(scene whiteboard.Scene) map[string]noteops.NoteSummary {
	if a == nil || a.st == nil || len(scene.Elements) == 0 {
		return nil
	}
	var notesByID map[string]noteops.NoteSummary
	var hiddenChecked bool
	var hiddenByID map[string]noteops.NoteSummary
	for i := range scene.Elements {
		el := &scene.Elements[i]
		if el.Type != whiteboard.ElementNoteCard || el.NoteID == "" {
			continue
		}
		noteID := el.NoteID
		if notesByID != nil {
			if _, seen := notesByID[noteID]; seen {
				continue
			}
		}
		if n, ok := a.st.FindNote(noteID); ok {
			if notesByID == nil {
				notesByID = make(map[string]noteops.NoteSummary, 4)
			}
			notesByID[noteID] = n
			continue
		}
		if !hiddenChecked {
			hiddenChecked = true
			snap := a.st.Snapshot()
			if snap.IncludesHidden && len(snap.HiddenNotes) > 0 {
				hiddenByID = make(map[string]noteops.NoteSummary, len(snap.HiddenNotes))
				for _, hn := range snap.HiddenNotes {
					hiddenByID[hn.ID] = hn
				}
			}
		}
		if n, ok := hiddenByID[noteID]; ok {
			if notesByID == nil {
				notesByID = make(map[string]noteops.NoteSummary, 4)
			}
			notesByID[noteID] = n
		}
	}
	return notesByID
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

func formatEmptyCodePreviewLabel(normLang, rawLang string) string {
	key := strings.ToLower(strings.TrimSpace(normLang))
	if key == "" {
		key = strings.ToLower(strings.TrimSpace(rawLang))
	}
	switch key {
	case "", "plain", "plaintext", "text", "txt":
		return "Empty code block"
	case "mermaid":
		return "Mermaid diagram"
	case "go", "golang":
		return "Go code"
	case "js", "javascript":
		return "JavaScript code"
	case "ts", "typescript":
		return "TypeScript code"
	case "jsx":
		return "JSX code"
	case "tsx":
		return "TSX code"
	case "py", "python":
		return "Python code"
	case "rs", "rust":
		return "Rust code"
	case "sql":
		return "SQL code"
	case "html":
		return "HTML code"
	case "css":
		return "CSS code"
	case "scss":
		return "SCSS code"
	case "json":
		return "JSON code"
	case "yaml", "yml":
		return "YAML code"
	case "toml":
		return "TOML code"
	case "xml":
		return "XML code"
	case "sh", "bash", "zsh", "shell":
		return "Shell code"
	case "c":
		return "C code"
	case "cpp", "c++":
		return "C++ code"
	case "csharp", "cs", "c#":
		return "C# code"
	case "md", "markdown":
		return "Markdown code"
	}
	for i, r := range key {
		return strings.ToUpper(string(r)) + key[i+len(string(r)):] + " code"
	}
	return "Empty code block"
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
			a.renderRouteNoteCollectionSidePeek(c, snap, prefs)
		})
}
