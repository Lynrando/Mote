package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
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

// --- Multi-Collection Pure-Value UI State (Zero Cross-Frame ui.Element References) ---

type cellRectKey struct {
	blockID string
	rowID   string
	propID  string
}

type tableStepContext struct {
	dbID       string
	dbGen      uint64
	viewID     string
	rowIDs     []string
	propIDs    []string
	propMap    map[string]model.PropertyDefinition
	lookup     cellLookup
	rowTitles  map[string]string
	ver        uint64
	hidden     bool
	rowLen     int
	visLen     int
	showTags   bool
	filterRaw  string
	sortRaw    string
	visRaw     string
	quickQuery string
}

type collectionPropDraftOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Color string `json:"color"`
	Group string `json:"group,omitempty"`
}

type collectionViewState struct {
	activeDBID    string
	activeViewID  string
	selectedRows  map[string]bool
	embedReadOnly bool
	embedCompact  bool

	// Editable in-page Collection H1 title state
	titleDBID            string
	collectionTitle      string
	lastSavedTitle       string
	titleEscCanceled     bool
	focusCollectionTitle bool

	// Per-collection inline quick-search draft
	searchQuery map[string]string

	// Universal per-view multi-rule Filter popover state (persisted in model.View.FilterJSON)
	filterOpen            bool
	filterTargetBlock     string // "" for standalone RouteCollection, blockID for embedded
	filterRect            ui.Rect
	filterFocusRuleID     string
	filterSubPickerRuleID string
	filterSubPickerKind   string // "field" | "op" | "opt"
	filterDrafts          map[string]string
	filterActiveDB        model.Database
	filterActiveView      model.View

	// Per-view multi-rule Sort popover state (persisted in model.View.SortJSON)
	sortOpen         bool
	sortTargetBlock  string // "" for standalone RouteCollection, blockID for embedded
	sortRect         ui.Rect
	sortSubPickerIdx int // -1 when closed

	// View Options popover (rename, layout switch, groupBy, duplicate, reorder, delete)
	viewMenuOpen        bool
	viewMenuRect        ui.Rect
	viewMenuDBID        string
	viewMenuTargetView  string
	viewMenuBlockID     string
	viewMenuName        string
	viewMenuLastSaved   string
	viewMenuEscCanceled bool
	viewMenuFocus       bool
	viewMenuHandle      ui.Handle

	// Properties visibility popover (persisted per-view in model.View.VisiblePropsJSON)
	propsMenuOpen    bool
	propsTargetBlock string // "" for standalone RouteCollection, blockID for embedded
	propsMenuRect    ui.Rect

	// Custom Property Column Header action menu (Sort asc/desc, Move left/right, Edit, Hide)
	colHdrMenuOpen        bool
	colHdrMenuDBID        string
	colHdrMenuViewID      string
	colHdrMenuPropID      string
	colHdrMenuTargetBlock string
	colHdrMenuRect        ui.Rect
	colHdrMenuIdx         int

	// Last toggled row ID for Shift+Click range multi-selection
	lastSelectedRowID string

	// Inline anchored New / Edit Property popover
	propEditorOpen         bool
	propEditorRect         ui.Rect
	propEditorDBID         string
	propEditorBlockID      string
	propEditorPropID       string // empty when creating a new property
	propEditorName         string
	propEditorType         string // text | number | select | multi_select | status | date | checkbox | url | email | phone | created_time | updated_time
	propEditorOrigType     string // original property type when editing an existing property
	propEditorTypeExpanded bool   // false on edit until user clicks to expand the 12-type grid
	propEditorVisibility   string // always_show | hide_when_empty | always_hide
	propEditorOpts         []collectionPropDraftOption
	propEditorNewOpt       string
	propEditorFocus        bool
	propEditorHandle       ui.Handle
	propOptEditID          string
	propOptEditText        string
	propOptEditFocus       bool
	propOptEditHandle      ui.Handle
	propColorPickerOptID   string
	propColorPickerRect    ui.Rect

	// Inline Table cell editing & Select / Status / Multi-select / Date popovers
	editingBlockID            string
	editingRowID              string
	editingPropID             string // "__title__" for Title, or property ID
	editingText               string
	editingFocus              bool
	selectCellRow             string
	selectCellProp            string
	selectCellDBID            string
	selectCellBlockID         string
	selectCellRect            ui.Rect
	selectNewOpt              string
	selectFocus               bool
	selectActiveIdx           int
	selectLastQuery           string
	selectScrollToActive      bool
	multiSelectRow            string
	multiSelectProp           string
	multiSelectDBID           string
	multiSelectBlockID        string
	multiSelectRect           ui.Rect
	multiSelectQuery          string
	multiSelectFocus          bool
	multiSelectActiveIdx      int
	multiSelectLastQuery      string
	multiSelectScrollToActive bool

	// Visual Calendar Date Picker Popover (Collection cells, Record details, Template defaults, Filter rules)
	datePickerOpen       bool
	datePickerDBID       string
	datePickerBlockID    string
	datePickerKind       string // "cell" | "filter"
	datePickerRowID      string // rowID or templateEditRowKey(tplID)
	datePickerPropID     string // propID (for "cell") or ruleID (for "filter")
	datePickerViewID     string // activeView.ID (for "filter")
	datePickerRect       ui.Rect
	datePickerYear       int
	datePickerMonth      time.Month
	datePickerSelected   string // "YYYY-MM-DD" or ""
	datePickerDraft      string // synced YYYY-MM-DD text input draft
	datePickerFocusInput bool

	// Embedded Collection switcher popover & per-frame block occurrence tracking
	embedSwitcherOpen    bool
	embedSwitcherBlockID string
	embedSwitcherDBID    string
	embedSwitcherOccIdx  int
	embedSwitcherRect    ui.Rect
	embedBlockOrder      []string

	// Table cell Tab / Shift+Tab navigation context & double-buffered measured cell rects
	cellRects           map[cellRectKey]ui.Rect
	prevCellRects       map[cellRectKey]ui.Rect
	embedCellRects      map[cellRectKey]ui.Rect
	embedPrevCellRects  map[cellRectKey]ui.Rect
	lastEmbedNoteID     string
	tableStepBlockID    string
	tableStepByBlock    map[string]*tableStepContext
	tableStepScrollKey  cellRectKey
	tableStepDBID       string
	tableStepRowIDs     []string
	tableStepPropIDs    []string
	tableStepPropMap    map[string]model.PropertyDefinition
	tableStepLookup     cellLookup
	tableStepRowTitles  map[string]string
	stepCacheVer        uint64
	stepCacheHidden     bool
	stepCacheDBID       string
	stepCacheViewID     string
	stepCacheRowLen     int
	stepCacheVisLen     int
	stepCacheShowTags   bool
	stepCacheFilterRaw  string
	stepCacheSortRaw    string
	stepCacheVisRaw     string
	stepCacheQuickQuery string

	// Side-Peek Drawer & Mote Record Layout / Property Visibility state
	peekNoteID            string
	peekDBID              string
	peekTitle             string
	peekOrigTitle         string
	peekTitleEscCanceled  bool
	peekFocusTitle        bool
	peekContentJSON       json.RawMessage
	peekOrigJSON          json.RawMessage
	peekDirty             bool
	peekSaveMu            sync.Mutex
	peekSaveWriteMu       sync.Mutex
	peekSaveNoteID        string
	peekSaveOrigJSON      json.RawMessage
	peekPendingBody       bool
	peekSaveDue           bool
	peekSaveTimer         *time.Timer
	peekSaveTimerGen      uint64
	peekSaveSeq           uint64
	peekSavedSeq          uint64
	peekHasAsyncRes       bool
	peekAsyncNoteID       string
	peekAsyncJSON         json.RawMessage
	peekAsyncSeq          uint64
	peekAsyncErr          string
	peekLoadedID          string
	peekLoadFailedID      string
	peekTriggerPressed    bool
	rightDetailsOpen      bool
	showHiddenRecordProps bool
	recPropMenuOpen       bool
	recPropMenuDBID       string
	recPropMenuPropID     string
	recPropMenuRect       ui.Rect
	layoutMenuOpen        bool
	layoutMenuDBID        string
	layoutMenuRect        ui.Rect

	// Schema-agnostic Floating Batch Bar -> 2-step "Edit property" popover
	batchEditOpen     bool
	batchEditPropID   string // empty = Step 1 (pick property), non-empty = Step 2 (pick/enter value)
	batchEditValue    string
	batchEditMultiIDs []string
	batchEditRect     ui.Rect
	batchDateYear     int
	batchDateMonth    time.Month

	// Add View popover (#15 / #23)
	addViewOpen        bool
	addViewRect        ui.Rect
	addViewTargetDB    string
	addViewTargetBlock string
	addViewName        string
	addViewLayout      string
	addViewFocus       bool

	// Board groupBy override per view (#15)
	groupByMenuOpen    bool
	groupByMenuRect    ui.Rect
	groupByTargetDBID  string
	groupByTargetView  string
	groupByTargetBlock string
	groupByMenuIdx     int

	// Board "+ Add group" inline anchored popover (#21)
	boardAddGroupOpen  bool
	boardAddGroupRect  ui.Rect
	boardAddGroupDBID  string
	boardAddGroupView  string
	boardAddGroupBlock string
	boardAddGroupName  string
	boardAddGroupFocus bool

	// Board column header "..." options popover (rename, recolor, collapse, reorder)
	boardColMenuOpen       bool
	boardColMenuDBID       string
	boardColMenuViewID     string
	boardColMenuBlockID    string
	boardColMenuPropID     string
	boardColMenuOptID      string
	boardColMenuOptIdx     int
	boardColMenuRect       ui.Rect
	boardColMenuRename     string
	boardColMenuRenameOrig string
	boardColMenuFocus      bool
	boardDraggingDBID      string

	// Calendar view transient navigation state (keyed by blockScope + viewID)
	calendarYear          map[string]int
	calendarMonth         map[string]time.Month
	calendarExpandedDays  map[string]bool
	calendarPropMenuOpen  bool
	calendarPropMenuDBID  string
	calendarPropMenuView  string
	calendarPropMenuBlock string
	calendarPropMenuRect  ui.Rect
	calendarPropMenuIdx   int

	// Per-view interactive Table column resizing (#21)
	resizingViewID string
	resizingColKey string
	resizingStartX float32
	resizingStartW float32
	resizingLiveW  float32
	lastTableRect  map[string]ui.Rect

	// Per-embed independent active view ID (blockID -> viewID)
	embedActiveViews map[string]string

	// Collection Templates Popover state (#40)
	tplMenuOpen        bool
	tplMenuRect        ui.Rect
	tplMenuDBID        string
	tplMenuBlockID     string
	tplMenuActionTplID string
	tplMenuActionRect  ui.Rect
	tplMenuSelectedIdx int

	// Unified Template Editor in Side-Peek (Collection Templates & Standalone Note Templates)
	editingTemplateID    string
	tplEditDBID          string // empty for standalone Note Templates
	tplEditScope         string // "collection" | "note"
	tplEditLoadedID      string
	tplEditLoadErr       string
	tplEditLoadAttemptID string
	tplEditSourceViewID  string
	tplEditName          string
	tplEditOrigName      string
	tplEditTitlePattern  string
	tplEditOrigPattern   string
	tplEditIcon          string
	tplEditIsDefault     bool
	tplEditTags          []string
	tplEditOrigTags      []string
	tplEditTagAdding     bool
	tplEditTagDraft      string
	tplEditTagFocus      bool
	tplEditProps         map[string]model.TemplatePropertyDraft
	tplEditContentJSON   json.RawMessage
	tplEditOrigJSON      json.RawMessage
	tplEditUpdatedAt     int64
	tplEditDirty         bool
	tplEditFocusName     bool
	tplPatMentionOpen    bool
	tplPatMentionIdx     int
	tplPatMentionRect    ui.Rect
	tplPatMentionCancel  string
	tplPatCaretRune      int

	// Version-keyed memoized pipeline caches & virtualization state.
	nextDerivedVer       uint64
	cachedViewRows       map[viewSortedRowsKey]cachedSortedRowsEntry
	cachedQueryRows      map[viewQueryRowsKey]cachedSortedRowsEntry
	boardBucketsCache    map[string]*cachedBoardBuckets
	calendarBucketsCache map[string]*cachedCalendarBuckets
	lastPrunedSelVer     uint64
	viewScroll           ui.ScrollState
	tableScrollX         ui.ScrollState
	tableViewportW       map[string]float32
	viewViewportH        float32
	boardHScroll         map[string]*ui.ScrollState
	boardViewportW       map[string]float32
	boardColScroll       map[string]*ui.ScrollState
	embedHScroll         map[string]*ui.ScrollState
	embedBodyScroll      map[string]*ui.ScrollState
	embedBodyViewportH   map[string]float32
	boardLaneBITs        map[string]*heightBIT
	galleryBITs          map[string]*heightBIT
	tableBITs            map[string]*heightBIT
	listBITs             map[string]*heightBIT
	boardCardHeights     map[string]*virtHeightLRU
	galleryRowHeights    map[string]*virtHeightLRU
	excerptMathLRU       *miniInlineMathLRU
	embedExpandedRows    map[string]bool
}

const (
	maxVirtHeightLRUEntries    = 1024
	maxMiniInlineMathLRU       = 512
	maxDerivedRowsCacheEntries = 32
	maxVirtMapEntries          = 64
	embedExpandedVirtThreshold = 20
	embedExpandedMaxHeight     = float32(560)
)

func (cs *collectionViewState) beginStandaloneCellRectPass() {
	if cs.cellRects == nil {
		cs.cellRects = make(map[cellRectKey]ui.Rect, 64)
		return
	}
	if cs.prevCellRects == nil {
		cs.prevCellRects = make(map[cellRectKey]ui.Rect, len(cs.cellRects))
	} else {
		clear(cs.prevCellRects)
	}
	cs.prevCellRects, cs.cellRects = cs.cellRects, cs.prevCellRects
}

func (cs *collectionViewState) beginEmbedCellRectPass(noteID string) {
	if cs.lastEmbedNoteID != noteID {
		cs.lastEmbedNoteID = noteID
		if cs.embedCellRects != nil {
			clear(cs.embedCellRects)
		}
		if cs.embedPrevCellRects != nil {
			clear(cs.embedPrevCellRects)
		}
		return
	}
	if cs.embedCellRects == nil {
		return
	}
	if cs.embedPrevCellRects == nil {
		cs.embedPrevCellRects = make(map[cellRectKey]ui.Rect, len(cs.embedCellRects))
	} else {
		clear(cs.embedPrevCellRects)
	}
	cs.embedPrevCellRects, cs.embedCellRects = cs.embedCellRects, cs.embedPrevCellRects
}

func (cs *collectionViewState) recordCellRect(key cellRectKey, r ui.Rect) {
	if key.blockID != "" {
		if cs.embedCellRects == nil {
			cs.embedCellRects = make(map[cellRectKey]ui.Rect, 64)
		}
		cs.embedCellRects[key] = r
		return
	}
	if cs.cellRects == nil {
		cs.cellRects = make(map[cellRectKey]ui.Rect, 64)
	}
	cs.cellRects[key] = r
}

func (cs *collectionViewState) lookupCellRect(key cellRectKey) ui.Rect {
	if key.blockID != "" {
		if r, ok := cs.embedCellRects[key]; ok {
			return r
		}
		return cs.embedPrevCellRects[key]
	}
	if r, ok := cs.cellRects[key]; ok {
		return r
	}
	return cs.prevCellRects[key]
}

func (a *App) activeDBIndex(dbID string) *dbCollectionIndex {
	if a == nil || dbID == "" {
		return nil
	}
	var snap state.WorkspaceSnapshot
	if a.hasFrameSnap {
		snap = a.frameSnap
	} else if a.st != nil {
		snap = a.st.Snapshot()
	} else {
		return nil
	}
	return a.workspaceIdx(snap).ensureDBIndex(snap, dbID)
}

func (a *App) cachedPropOptions(dbID string, prop model.PropertyDefinition) []collectionPropDraftOption {
	if dbIdx := a.activeDBIndex(dbID); dbIdx != nil {
		if meta, ok := dbIdx.propMeta[prop.ID]; ok && meta.HasOptions {
			return meta.Options
		}
	}
	return parsePropertyOptionsOrdered(prop.ConfigJSON)
}

func (a *App) cachedPropOptionsByID(dbID, propID, cfgJSON string) []collectionPropDraftOption {
	if dbIdx := a.activeDBIndex(dbID); dbIdx != nil {
		if meta, ok := dbIdx.propMeta[propID]; ok && meta.HasOptions {
			return meta.Options
		}
	}
	return parsePropertyOptionsOrdered(cfgJSON)
}

func (a *App) colState() *collectionViewState {
	if a.colUI != nil {
		return a.colUI
	}
	initDetails := false
	if a.st != nil {
		initDetails = a.st.Prefs().CollectionDetailsOpen
	}
	st := &collectionViewState{
		selectedRows:      make(map[string]bool),
		embedActiveViews:  make(map[string]string),
		lastTableRect:     make(map[string]ui.Rect),
		filterDrafts:      make(map[string]string),
		cellRects:         make(map[cellRectKey]ui.Rect, 64),
		boardColScroll:    make(map[string]*ui.ScrollState),
		boardCardHeights:  make(map[string]*virtHeightLRU),
		galleryRowHeights: make(map[string]*virtHeightLRU),
		embedExpandedRows: make(map[string]bool),
		rightDetailsOpen:  initDetails,
	}
	a.colUI = st
	return st
}

// --- Public App Collection Actions ---

func (a *App) createInstantCollectionAndOpen(folderID *string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.flushActiveWork()
	var cleanFolderID *string
	if folderID != nil && strings.TrimSpace(*folderID) != "" {
		id := strings.TrimSpace(*folderID)
		cleanFolderID = &id
	}
	contentOn := true
	created, err := ops.CreateDatabase(context.Background(), noteops.CreateDatabaseInput{
		Name:           "Untitled",
		FolderID:       cleanFolderID,
		Template:       "instant",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		a.ToastError("Failed to create collection", err.Error())
		return
	}
	if cleanFolderID != nil && *cleanFolderID != "" {
		a.folderOpen[*cleanFolderID] = true
	}
	_ = a.st.Refresh(context.Background())
	if created != nil {
		cs := a.colState()
		cs.activeDBID = created.ID
		cs.activeViewID = ""
		clear(cs.selectedRows)
		clear(cs.filterDrafts)
		clear(cs.cellRects)
		clear(cs.prevCellRects)
		cs.peekNoteID = ""
		cs.peekDBID = ""
		cs.peekLoadedID = ""
		cs.peekLoadFailedID = ""
		cs.titleDBID = created.ID
		cs.collectionTitle = ""
		cs.lastSavedTitle = created.Name
		cs.focusCollectionTitle = true
		a.OpenCollection(created.ID)
		a.mu.Lock()
		a.ephemeralBlankColID = created.ID
		a.mu.Unlock()
	}
}

// RenameCollection renames a Collection by ID.
func (a *App) RenameCollection(dbID, newName string) {
	ops := a.st.NoteOps()
	name := strings.TrimSpace(newName)
	if ops == nil || strings.TrimSpace(dbID) == "" || name == "" {
		return
	}
	if _, err := ops.UpdateCollection(context.Background(), dbID, noteops.UpdateDatabaseInput{Name: &name}); err != nil {
		a.ToastError("Failed to rename collection", err.Error())
		return
	}
	if !isDefaultUntitled(name) {
		a.clearEphemeralBlankCollection(dbID)
	}
	cs := a.colState()
	if cs.titleDBID == dbID {
		cs.lastSavedTitle = name
		if name == "Untitled" {
			cs.collectionTitle = ""
		} else {
			cs.collectionTitle = name
		}
	}
	_ = a.st.Refresh(context.Background())
}

// MoveCollectionToFolder moves a Collection into folderID (nil moves to workspace root) with one-click Undo.
func (a *App) MoveCollectionToFolder(dbID string, folderID *string) {
	a.moveCollectionToFolderInternal(dbID, folderID, true)
}

func (a *App) moveCollectionToFolderInternal(dbID string, folderID *string, offerUndo bool) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(dbID) == "" {
		return
	}
	var prevFolderID *string
	if db, ok := a.st.FindDatabase(dbID); ok {
		if db.FolderID != nil && strings.TrimSpace(*db.FolderID) != "" {
			cp := *db.FolderID
			prevFolderID = &cp
		}
		if sameOptionalID(prevFolderID, folderID) {
			return
		}
	}
	if _, err := ops.UpdateDatabaseByID(context.Background(), dbID, noteops.UpdateDatabaseInput{
		FolderID:    folderID,
		HasFolderID: true,
	}); err != nil {
		a.ToastError("Failed to move collection", err.Error())
		return
	}
	if folderID != nil && *folderID != "" {
		a.folderOpen[*folderID] = true
		a.persistExpandedFolders()
	}
	_ = a.st.Refresh(context.Background())
	if offerUndo {
		a.ToastUndo("Collection moved", func() {
			a.moveCollectionToFolderInternal(dbID, prevFolderID, false)
			a.ToastSuccess("Move undone")
		})
	}
}

// DeleteCollection soft-deletes a Collection by ID and navigates Home if currently viewing it.
func (a *App) DeleteCollection(dbID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(dbID) == "" {
		return
	}
	if _, err := ops.DeleteDatabaseByID(context.Background(), dbID, false); err != nil {
		a.ToastError("Failed to move collection to Trash", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	if cur := a.CurrentTarget(); cur.Kind == state.NavDatabase && cur.ID == dbID {
		a.OpenHome()
	}
	restoreID := dbID
	a.ToastUndo("Collection moved to Trash", func() {
		a.RestoreDatabase(restoreID)
	})
}

func (a *App) closeCollectionPopovers() bool {
	cs := a.colState()
	closed := false
	if cs.propsMenuOpen {
		cs.propsMenuOpen = false
		cs.propsTargetBlock = ""
		closed = true
	}
	if cs.recPropMenuOpen {
		cs.recPropMenuOpen = false
		cs.recPropMenuPropID = ""
		closed = true
	}
	if cs.layoutMenuOpen {
		cs.layoutMenuOpen = false
		closed = true
	}
	if cs.propEditorOpen {
		cs.propEditorOpen = false
		cs.propEditorBlockID = ""
		cs.propOptEditID = ""
		cs.propOptEditText = ""
		cs.propOptEditFocus = false
		cs.propColorPickerOptID = ""
		closed = true
	} else if cs.propColorPickerOptID != "" {
		cs.propColorPickerOptID = ""
		closed = true
	}
	if cs.selectCellRow != "" {
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectCellDBID = ""
		cs.selectCellBlockID = ""
		cs.selectNewOpt = ""
		cs.selectFocus = false
		cs.selectActiveIdx = 0
		cs.selectLastQuery = ""
		cs.selectScrollToActive = false
		closed = true
	}
	if cs.multiSelectRow != "" {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		cs.multiSelectDBID = ""
		cs.multiSelectBlockID = ""
		cs.multiSelectQuery = ""
		cs.multiSelectFocus = false
		cs.multiSelectActiveIdx = 0
		cs.multiSelectLastQuery = ""
		cs.multiSelectScrollToActive = false
		closed = true
	}
	if cs.datePickerOpen {
		cs.datePickerOpen = false
		cs.datePickerDBID = ""
		cs.datePickerBlockID = ""
		cs.datePickerKind = ""
		cs.datePickerRowID = ""
		cs.datePickerPropID = ""
		cs.datePickerViewID = ""
		cs.datePickerDraft = ""
		cs.datePickerFocusInput = false
		closed = true
	}
	if cs.embedSwitcherOpen {
		cs.embedSwitcherOpen = false
		cs.embedSwitcherBlockID = ""
		cs.embedSwitcherDBID = ""
		closed = true
	}
	if cs.batchEditOpen {
		cs.batchEditOpen = false
		cs.batchEditPropID = ""
		cs.batchEditMultiIDs = nil
		closed = true
	}
	if cs.filterOpen {
		a.flushPendingFilterDrafts()
		cs.filterOpen = false
		cs.filterTargetBlock = ""
		cs.filterFocusRuleID = ""
		cs.filterSubPickerRuleID = ""
		cs.filterSubPickerKind = ""
		closed = true
	}
	if cs.sortOpen {
		cs.sortOpen = false
		cs.sortTargetBlock = ""
		cs.sortSubPickerIdx = -1
		closed = true
	}
	if cs.colHdrMenuOpen {
		cs.colHdrMenuOpen = false
		cs.colHdrMenuDBID = ""
		cs.colHdrMenuViewID = ""
		cs.colHdrMenuPropID = ""
		cs.colHdrMenuTargetBlock = ""
		cs.colHdrMenuIdx = 0
		closed = true
	}
	if cs.viewMenuOpen {
		cs.viewMenuOpen = false
		cs.viewMenuTargetView = ""
		cs.viewMenuDBID = ""
		cs.viewMenuBlockID = ""
		cs.viewMenuFocus = false
		closed = true
	}
	if cs.addViewOpen {
		cs.addViewOpen = false
		cs.addViewTargetBlock = ""
		cs.addViewName = ""
		cs.addViewLayout = ""
		cs.addViewFocus = false
		closed = true
	}
	if cs.groupByMenuOpen {
		cs.groupByMenuOpen = false
		cs.groupByTargetDBID = ""
		cs.groupByTargetBlock = ""
		closed = true
	}
	if cs.boardAddGroupOpen {
		cs.boardAddGroupOpen = false
		cs.boardAddGroupBlock = ""
		closed = true
	}
	if cs.boardColMenuOpen {
		cs.boardColMenuOpen = false
		cs.boardColMenuDBID = ""
		cs.boardColMenuViewID = ""
		cs.boardColMenuBlockID = ""
		cs.boardColMenuPropID = ""
		cs.boardColMenuOptID = ""
		cs.boardColMenuFocus = false
		closed = true
	}
	if cs.calendarPropMenuOpen {
		cs.calendarPropMenuOpen = false
		cs.calendarPropMenuDBID = ""
		cs.calendarPropMenuView = ""
		cs.calendarPropMenuBlock = ""
		closed = true
	}
	if cs.tplMenuOpen {
		cs.tplMenuOpen = false
		cs.tplMenuDBID = ""
		cs.tplMenuBlockID = ""
		cs.tplMenuActionTplID = ""
		cs.tplMenuActionRect = ui.Rect{}
		cs.tplMenuSelectedIdx = -1
		closed = true
	}
	if cs.tplPatMentionOpen {
		cs.tplPatMentionOpen = false
		cs.tplPatMentionIdx = 0
		cs.tplPatMentionCancel = cs.tplEditTitlePattern
		closed = true
	}
	return closed
}

// dismissTopCollectionPopover closes only the single topmost leaf collection popover
// or sub-picker layer per call (for layered Esc dismissal) and returns true if one closed.
func (a *App) dismissTopCollectionPopover() bool {
	cs := a.colState()
	// 1. Leaf child sub-pickers and nested overlays first (keep parent popover open).
	if cs.propColorPickerOptID != "" {
		cs.propColorPickerOptID = ""
		return true
	}
	if cs.propOptEditID != "" {
		cs.propOptEditID = ""
		cs.propOptEditText = ""
		cs.propOptEditFocus = false
		return true
	}
	if cs.datePickerOpen {
		cs.datePickerOpen = false
		cs.datePickerDBID = ""
		cs.datePickerKind = ""
		cs.datePickerRowID = ""
		cs.datePickerPropID = ""
		cs.datePickerViewID = ""
		cs.datePickerDraft = ""
		cs.datePickerFocusInput = false
		return true
	}
	if cs.filterOpen && (cs.filterSubPickerRuleID != "" || cs.filterSubPickerKind != "") {
		cs.filterSubPickerRuleID = ""
		cs.filterSubPickerKind = ""
		return true
	}
	if cs.sortOpen && cs.sortSubPickerIdx >= 0 {
		cs.sortSubPickerIdx = -1
		return true
	}
	if cs.tplMenuOpen && cs.tplMenuActionTplID != "" {
		cs.tplMenuActionTplID = ""
		cs.tplMenuActionRect = ui.Rect{}
		return true
	}
	if cs.batchEditOpen && cs.batchEditPropID != "" {
		cs.batchEditPropID = ""
		cs.batchEditMultiIDs = nil
		return true
	}
	if cs.tplPatMentionOpen {
		cs.tplPatMentionOpen = false
		cs.tplPatMentionIdx = 0
		cs.tplPatMentionCancel = cs.tplEditTitlePattern
		return true
	}

	// 2. Parent / standalone popovers (one per call).
	if cs.selectCellRow != "" {
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectCellDBID = ""
		cs.selectNewOpt = ""
		cs.selectFocus = false
		cs.selectActiveIdx = 0
		cs.selectLastQuery = ""
		cs.selectScrollToActive = false
		return true
	}
	if cs.multiSelectRow != "" {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		cs.multiSelectDBID = ""
		cs.multiSelectQuery = ""
		cs.multiSelectFocus = false
		cs.multiSelectActiveIdx = 0
		cs.multiSelectLastQuery = ""
		cs.multiSelectScrollToActive = false
		return true
	}
	if cs.propEditorOpen {
		cs.propEditorOpen = false
		cs.propOptEditID = ""
		cs.propOptEditText = ""
		cs.propOptEditFocus = false
		cs.propColorPickerOptID = ""
		return true
	}
	if cs.filterOpen {
		cs.filterOpen = false
		cs.filterTargetBlock = ""
		cs.filterFocusRuleID = ""
		cs.filterSubPickerRuleID = ""
		cs.filterSubPickerKind = ""
		return true
	}
	if cs.sortOpen {
		cs.sortOpen = false
		cs.sortTargetBlock = ""
		cs.sortSubPickerIdx = -1
		return true
	}
	if cs.batchEditOpen {
		cs.batchEditOpen = false
		cs.batchEditPropID = ""
		cs.batchEditMultiIDs = nil
		return true
	}
	if cs.colHdrMenuOpen {
		cs.colHdrMenuOpen = false
		cs.colHdrMenuDBID = ""
		cs.colHdrMenuViewID = ""
		cs.colHdrMenuPropID = ""
		cs.colHdrMenuTargetBlock = ""
		cs.colHdrMenuIdx = 0
		return true
	}
	if cs.viewMenuOpen {
		cs.viewMenuOpen = false
		cs.viewMenuTargetView = ""
		cs.viewMenuDBID = ""
		cs.viewMenuBlockID = ""
		cs.viewMenuFocus = false
		return true
	}
	if cs.addViewOpen {
		cs.addViewOpen = false
		cs.addViewName = ""
		cs.addViewFocus = false
		return true
	}
	if cs.propsMenuOpen {
		cs.propsMenuOpen = false
		cs.propsTargetBlock = ""
		return true
	}
	if cs.recPropMenuOpen {
		cs.recPropMenuOpen = false
		cs.recPropMenuPropID = ""
		return true
	}
	if cs.layoutMenuOpen {
		cs.layoutMenuOpen = false
		return true
	}
	if cs.embedSwitcherOpen {
		cs.embedSwitcherOpen = false
		cs.embedSwitcherBlockID = ""
		cs.embedSwitcherDBID = ""
		return true
	}
	if cs.groupByMenuOpen {
		cs.groupByMenuOpen = false
		return true
	}
	if cs.boardAddGroupOpen {
		cs.boardAddGroupOpen = false
		return true
	}
	if cs.boardColMenuOpen {
		cs.boardColMenuOpen = false
		cs.boardColMenuBlockID = ""
		return true
	}
	if cs.calendarPropMenuOpen {
		cs.calendarPropMenuOpen = false
		cs.calendarPropMenuBlock = ""
		return true
	}
	if cs.tplMenuOpen {
		cs.tplMenuOpen = false
		cs.tplMenuDBID = ""
		cs.tplMenuBlockID = ""
		cs.tplMenuActionTplID = ""
		cs.tplMenuActionRect = ui.Rect{}
		cs.tplMenuSelectedIdx = -1
		return true
	}
	return false
}

func (a *App) hasOpenCollectionShellPopover() bool {
	cs := a.colState()
	return cs.propsMenuOpen ||
		cs.colHdrMenuOpen ||
		cs.recPropMenuOpen ||
		cs.layoutMenuOpen ||
		cs.propEditorOpen ||
		cs.propColorPickerOptID != "" ||
		cs.selectCellRow != "" ||
		cs.multiSelectRow != "" ||
		cs.datePickerOpen ||
		cs.embedSwitcherOpen ||
		cs.batchEditOpen ||
		cs.filterOpen ||
		cs.sortOpen ||
		cs.viewMenuOpen ||
		cs.addViewOpen ||
		cs.groupByMenuOpen ||
		cs.boardAddGroupOpen ||
		cs.boardColMenuOpen ||
		cs.calendarPropMenuOpen ||
		cs.tplMenuOpen ||
		cs.tplPatMentionOpen
}

func (a *App) shouldSuppressCollectionDrawerDismiss() bool {
	return a.hasBlockingDialog() ||
		a.historyOpen ||
		a.commentsDrawerOpen ||
		(a.toaster != nil && a.toaster.Interacting())
}

func (a *App) hasOpenCollectionPopover() bool {
	return a.hasOpenCollectionShellPopover() ||
		a.peekEditorHasActiveOrInteractedOverlay() ||
		a.isNoteTagEditorOpen() ||
		a.commentsDrawerOpen
}

func (a *App) closeCollectionDialogsOrPeek() bool {
	cs := a.colState()
	if cs.editingTemplateID != "" {
		a.closeCollectionTemplateEditor()
		return true
	}
	if cs.peekNoteID != "" {
		if !a.flushPeekNote() {
			return true
		}
		cs.peekNoteID = ""
		cs.peekDBID = ""
		cs.peekLoadedID = ""
		cs.peekLoadFailedID = ""
		return true
	}
	return false
}

func (a *App) flushPendingCollectionTitle() {
	cs := a.colState()
	if cs.titleDBID == "" || cs.titleEscCanceled {
		return
	}
	desired := strings.TrimSpace(cs.collectionTitle)
	if desired == "" {
		desired = "Untitled"
	}
	if desired == cs.lastSavedTitle {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.UpdateCollection(context.Background(), cs.titleDBID, noteops.UpdateDatabaseInput{Name: &desired}); err != nil {
		a.ToastError("Failed to rename collection", err.Error())
		return
	}
	if !isDefaultUntitled(desired) {
		a.clearEphemeralBlankCollection(cs.titleDBID)
	}
	cs.lastSavedTitle = desired
	_ = a.st.Refresh(context.Background())
}

// renderCreateCollectionDialog is a no-op stub retained for dialogs.go compatibility;
// Collection creation is instant and zero-modal (#18).
func (a *App) renderCreateCollectionDialog(*ui.Context, state.WorkspaceSnapshot) {}

// --- Main Collection View (RouteCollection) ---

func (a *App) renderCollectionView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	dbID string,
) {
	a.drainPendingTemplateFlush()
	db, found := a.findDatabaseForSnap(snap, dbID)
	if !found {
		ui.Column(c).Fill().Center().Gap(10).Children(func() {
			design.Icon(c, "layers", 28, design.ColorMutedForeground())
			ui.Text(c, "Collection not found").Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(500).TextColor(design.ColorForeground())
			design.OutlineButton("col-missing-home").Size(design.ButtonSm).Label("Back to Home").OnClick(func() { a.OpenHome() }).Render(c)
		})
		return
	}

	cs := a.colState()
	if cs.activeDBID != db.ID {
		a.flushPendingCollectionTitle()
		peekFlushed := a.flushPeekNote()
		tplFlushed := a.flushTemplateEditor()
		cs.activeDBID = db.ID
		cs.activeViewID = ""
		cs.viewScroll = ui.ScrollState{}
		cs.tableScrollX = ui.ScrollState{}
		clear(cs.selectedRows)
		clear(cs.filterDrafts)
		clear(cs.cellRects)
		clear(cs.prevCellRects)
		if peekFlushed {
			cs.peekNoteID = ""
			cs.peekDBID = ""
			cs.peekLoadedID = ""
			cs.peekLoadFailedID = ""
		}
		if tplFlushed {
			cs.editingTemplateID = ""
			cs.tplEditDBID = ""
			cs.tplEditScope = ""
			cs.tplEditLoadedID = ""
			cs.tplEditLoadErr = ""
			cs.tplEditLoadAttemptID = ""
		}
		a.closeCollectionPopovers()
	}

	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, db.ID)
	sysProps := idx.dbSystemProps(db)
	props := dbIdx.props
	views := dbIdx.views
	allRows := dbIdx.rows
	lookup := newDBCellLookup(dbIdx)

	// Resolve active view (always has at least 1 default Table view).
	var activeView model.View
	if len(views) > 0 {
		activeView = views[0]
		for _, v := range views {
			if v.ID == cs.activeViewID {
				activeView = v
				break
			}
		}
		cs.activeViewID = activeView.ID
	} else {
		activeView = model.View{ID: "default-table", Name: "Table", ViewType: "table"}
	}

	filterCfg := idx.viewFilterConfig(activeView)
	sortRules := idx.viewSortRules(activeView)
	rows, sortedVer := a.cachedViewSortedRowsWithVer(snap, idx, dbIdx, activeView, filterCfg, sortRules)
	quickQuery := ""
	if cs.searchQuery != nil {
		quickQuery = strings.TrimSpace(cs.searchQuery[db.ID])
	}
	rows, rowsVer := a.cachedViewQueryRows(snap, dbIdx, activeView.ID, filterCfg, activeView.SortJSON, quickQuery, rows, sortedVer)

	// Prune stale selections only when snapshot version advances.
	if len(cs.selectedRows) > 0 && (snap.Version == 0 || cs.lastPrunedSelVer != snap.Version) {
		cs.lastPrunedSelVer = snap.Version
		present := make(map[string]struct{}, len(allRows))
		for _, r := range allRows {
			present[r.ID] = struct{}{}
		}
		for id := range cs.selectedRows {
			if _, ok := present[id]; !ok {
				delete(cs.selectedRows, id)
			}
		}
	}

	// Resolve per-view visible custom properties & system columns from activeView.VisiblePropsJSON.
	visState := idx.viewVisibleState(activeView, sysProps, props)
	visibleProps, showTags, showEdited, showCreated := visState.visibleProps, visState.showTags, visState.showEdited, visState.showCreated

	ui.Box(c).Key("mote-collection-root-" + db.ID).Fill().Children(func() {
		// Primary Collection surface (clears overlaid floating Liquid Glass topbar).
		mainCol := ui.Column(c).Fill().Padding(HeaderH+11, 0, 0, 0)
		mainCol.Children(func() {
			// 1. Editable H1 Title + Flush Mote View Bar (Tabs + Filter + Sort + Properties + "+ New")
			a.renderCollectionHeaderAndToolbar(c, snap, db, views, activeView, props, len(allRows))

			// 2. Active Filter & Sort Summary Chips (smooth pre-layout height glide when rules appear/clear)
			hasActiveChips := countEffectiveFilterRules(filterCfg) > 0 || len(sortRules) > 0
			design.Disclosure(c, "col-flt-chips-disclosure-"+activeView.ID, hasActiveChips, func() {
				a.renderCollectionActiveFilterAndSortChips(c, db, activeView, filterCfg, sortRules, props, "")
			})

			// 3. Body (Pinned-header Table, or flush scrollable List, Board, Gallery, Calendar)
			bottomPad := float32(48)
			if len(cs.selectedRows) > 0 {
				bottomPad = 92
			}
			isTableLayout := activeView.ViewType != "board" && activeView.ViewType != "gallery" && activeView.ViewType != "list" && activeView.ViewType != "calendar"
			if isTableLayout {
				a.renderCollectionTableForBlock(c, snap, prefs, dbIdx, db, activeView, sysProps, showTags, showEdited, showCreated, props, visibleProps, rows, len(allRows), lookup, false, "", 0, cs.tableScrollX.X, true, bottomPad)
			} else {
				sc := ui.Scroll(c).Key("col-scroll-" + db.ID).TrackScroll(&cs.viewScroll).Grow(1).Shrink(1).MinHeight(0).FillWidth()
				if vh := sc.Bounds().H; vh > 0 {
					cs.viewViewportH = vh
				} else if _, winH := c.Size(); winH > 0 {
					cs.viewViewportH = max(320, winH-180)
				} else {
					cs.viewViewportH = 680
				}
				design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
				sc.Children(func() {
					ui.Column(c).
						Key("col-view-stage:"+activeView.ID+":"+activeView.ViewType).
						FillWidth().
						Padding(0, 28, bottomPad, 28).
						Children(func() {
							if quickQuery != "" && len(rows) == 0 && len(allRows) > 0 {
								a.renderCollectionSearchEmptyBanner(c, db.ID, quickQuery)
								return
							}
							switch activeView.ViewType {
							case "board":
								a.renderCollectionBoardPlaceholderOrView(c, snap, dbIdx, db, activeView, props, visibleProps, showTags, showEdited, showCreated, rows, rowsVer, len(allRows))
							case "gallery":
								if len(allRows) == 0 {
									a.renderCollectionEmptyState(c, db, activeView, props)
									return
								}
								a.renderCollectionGalleryPlaceholderOrView(c, snap, dbIdx, db, activeView, sysProps, props, visibleProps, showTags, showEdited, showCreated, rows, rowsVer, len(allRows))
							case "calendar":
								a.renderCollectionCalendarView(c, snap, dbIdx, db, activeView, props, rows, rowsVer, len(allRows), false, "")
							case "list":
								if len(allRows) == 0 {
									a.renderCollectionEmptyState(c, db, activeView, props)
									return
								}
								a.renderCollectionListView(c, snap, dbIdx, db, activeView, sysProps, showTags, showEdited, showCreated, props, visibleProps, rows, len(allRows), false, "")
							}
						})
				})
			}
		})

		// Floating Structured Side-Peek Overlay Drawer (Record or Collection Template Editor).
		// When Split View is open, MainView mounts Side-Peek across the full workspace stage so it is never clipped inside the left split pane.
		if !a.IsSplitOpen() {
			if cs.editingTemplateID != "" && cs.tplEditDBID != "" {
				if tplDB, ok := a.findDatabaseForSnap(snap, cs.tplEditDBID); ok {
					tplDBIdx := idx.ensureDBIndex(snap, tplDB.ID)
					a.renderCollectionTemplateSidePeek(c, snap, prefs, tplDB, tplDBIdx.props)
				}
			} else if cs.peekNoteID != "" {
				a.renderCollectionSidePeek(c, snap, prefs, dbIdx, db, sysProps, props, lookup)
			}
		}

		// Schema-agnostic Floating Batch Bar (ZIndex(25) stays cleanly above Side-Peek ZIndex(20))
		ui.Row(c).Key("col-batch-bar-wrap").
			Absolute().Left(0).Right(0).Bottom(20).
			ZIndex(25).
			Justify(ui.Center).
			PassThrough().
			Children(func() {
				if len(cs.selectedRows) > 0 {
					a.renderCollectionBatchBar(c, db, props)
				}
			})
	})

	// Expose template property drafts via a lightweight 1-entry overlay (zero map cloning).
	popoverLookup := lookup
	if cs.editingTemplateID != "" && cs.tplEditDBID != "" {
		tplKey := templateEditRowKey(cs.editingTemplateID)
		popoverLookup = lookup.withTemplateDrafts(tplKey, cs.tplEditProps, idx.ensureDBIndex(snap, cs.tplEditDBID))
	}

	// Floating Anchored Popovers for Collection (Zero heavy blocking modals!)
	a.renderCollectionPropsPopover(c, db, activeView, sysProps, props, "")
	a.renderCollectionColumnHeaderPopover(c, db, activeView, sysProps, props, "")
	a.renderCollectionFilterPopover(c, db, activeView, props, "")
	a.renderCollectionSortPopover(c, db, activeView, props, "")
	a.renderViewOptionsPopover(c, db, views, activeView, props, "")
	a.renderAddViewPopover(c, db, "")
	a.renderBoardGroupByPopover(c, db, views, props, "")
	a.renderBoardAddGroupPopover(c, db, views, props, "")
	a.renderBoardColumnMenuPopover(c, db, views, props, "")
	a.renderCalendarDatePropPopover(c, db, views, props, "")
	a.renderPropertyEditorPopover(c, db, "")
	a.renderSelectCellPopover(c, db, props, popoverLookup, "")
	a.renderMultiSelectCellPopover(c, db, props, popoverLookup, "")
	a.renderDatePickerPopover(c, db, activeView, props, "")
	a.renderBatchEditPropertyPopover(c, db, props)
	a.renderRecordPropVisibilityPopover(c, db, props)
	a.renderRecordLayoutPopover(c, db)
	a.renderCollectionTemplatesPopover(c, snap, db, activeView, props, "")
}

func (a *App) renderCollectionHeaderAndToolbar(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	views []model.View,
	activeView model.View,
	props []model.PropertyDefinition,
	totalCount int,
) {
	cs := a.colState()
	dbName := strings.TrimSpace(db.Name)
	if dbName == "" {
		dbName = "Untitled"
	}
	if cs.titleDBID != db.ID {
		cs.titleDBID = db.ID
		cs.lastSavedTitle = dbName
		if dbName == "Untitled" {
			cs.collectionTitle = ""
		} else {
			cs.collectionTitle = dbName
		}
	} else if dbName != cs.lastSavedTitle {
		cs.lastSavedTitle = dbName
		if dbName == "Untitled" {
			cs.collectionTitle = ""
		} else {
			cs.collectionTitle = dbName
		}
	}

	persistTitle := func(trimInput bool) {
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		desired := strings.TrimSpace(cs.collectionTitle)
		if trimInput {
			cs.collectionTitle = desired
		}
		if desired == "" {
			desired = "Untitled"
		}
		if desired == cs.lastSavedTitle && desired == dbName {
			return
		}
		if _, err := ops.UpdateCollection(context.Background(), db.ID, noteops.UpdateDatabaseInput{Name: &desired}); err != nil {
			a.ToastError("Failed to rename collection", err.Error())
			return
		}
		cs.lastSavedTitle = desired
		_ = a.st.Refresh(context.Background())
	}

	_ = totalCount
	ui.Column(c).FillWidth().Padding(14, 28, 0, 28).Gap(10).Shrink(0).Children(func() {
		// Clean borderless structured in-page H1 title input (buffered draft; Enter/blur commits, Esc reverts)
		titleInp := ui.TextInputBase(c.Key("col-h1-title-"+db.ID), &cs.collectionTitle).
			Label("Collection title").
			FillWidth().
			Font(theme.UIFamily()).
			FontSize(28).
			FontWeight(700).
			TextColor(design.ColorForeground()).
			Placeholder("Untitled").
			PlaceholderColor(theme.BlockPlaceholder()).
			CaretColor(theme.Caret()).
			SelectionColor(theme.Selection()).
			FocusRing(false).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape {
					rev := cs.lastSavedTitle
					if rev == "Untitled" {
						rev = ""
					}
					cs.collectionTitle = rev
					cs.titleEscCanceled = true
					k.SetText(rev)
					a.st.Invalidate()
					return true
				}
				cs.titleEscCanceled = false
				return false
			})
		if cs.focusCollectionTitle {
			titleInp.Focus()
			cs.focusCollectionTitle = false
		}
		if titleInp.Submitted() {
			cs.titleEscCanceled = false
			if !isDefaultUntitled(cs.collectionTitle) {
				a.clearEphemeralBlankCollection(db.ID)
			}
			persistTitle(true)
		} else if titleInp.FocusLeft() {
			canceled := cs.titleEscCanceled
			cs.titleEscCanceled = false
			if !canceled {
				if !isDefaultUntitled(cs.collectionTitle) {
					a.clearEphemeralBlankCollection(db.ID)
				}
				persistTitle(true)
			}
		}

		// Clean horizontal View Bar with 1px bottom hairline (Zero "+ Collection" button inside active Collection!)
		tabR := design.SurfaceRadiusControl()
		newBtnR := design.RadiusPill

		ui.Row(c).
			Key("col-view-toolbar-"+db.ID).
			FillWidth().
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Padding(0, 0, 6, 0).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorSurfaceRim()).
			Children(func() {
				// Left: Horizontally scrollable View Tabs + "+" Add View button (prevents clipping with many views)
				ui.ScrollHorizontal(c).Key("col-vtabs-track").
					Scrollbars(false).
					Grow(1).
					Shrink(1).
					MinWidth(0).
					Gap(2).
					AlignItems(ui.Center).
					Children(func() {
						if len(views) == 0 {
							views = []model.View{activeView}
						}
						for _, v := range views {
							vw := v
							active := vw.ID == activeView.ID
							menuOpenForTab := cs.viewMenuOpen && cs.viewMenuTargetView == vw.ID && cs.viewMenuBlockID == ""
							icon := viewTypeIcon(vw.ViewType)
							fg := design.ColorMutedForeground()
							tBtn := ui.ButtonBase(c.Key("col-vtab-"+vw.ID)).
								Label(vw.Name).
								Height(28).
								Padding(0, 8, 0, 10).
								Radius(tabR).
								Row().Gap(5).AlignItems(ui.Center).
								Shrink(0).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors()))
							tabHovered := tBtn.Hovered()
							if !active {
								tBtn.ZIndex(1)
								if tabHovered || menuOpenForTab {
									tBtn.Background(design.ColorWashHover())
								}
							}
							if active || tabHovered {
								fg = design.ColorForeground()
							}
							tBtn.OnClick(func() {
								if !active {
									a.closeCollectionPopovers()
									cs.activeViewID = vw.ID
									a.st.Invalidate()
									return
								}
								if menuOpenForTab {
									a.closeCollectionPopovers()
									a.st.Invalidate()
									return
								}
								a.openViewOptionsPopover(db, vw, tBtn.Bounds(), "")
							})
							if tBtn.RightClicked() {
								cs.activeViewID = vw.ID
								a.openViewOptionsPopover(db, vw, tBtn.Bounds(), "")
							}
							tBtn.Children(func() {
								if active {
									ui.Box(c).Key("col-vtab-pill:" + db.ID).
										Absolute().Top(0).Right(0).Bottom(0).Left(0).
										ZIndex(-1).
										Radius(tabR).
										PassThrough().
										Background(design.ColorWashHover()).
										Transition(design.WithMotion(c, design.TransitionMatchedIndicator("col-vtab:"+db.ID)))
								}
								design.Icon(c, icon, 13, fg)
								ui.Text(c, vw.Name).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(500).
									TextColor(fg)
								chevOpacity := float32(0)
								if active && (tabHovered || menuOpenForTab) {
									chevOpacity = 1
								}
								chevBox := ui.Box(c).Key("col-vtab-chev-"+vw.ID).Size(11, 11).Center().Shrink(0)
								design.AnimateOpacity(c, chevBox, chevOpacity).
									Children(func() {
										chevIcon := "chevron-down"
										if menuOpenForTab {
											chevIcon = "chevron-up"
										}
										design.Icon(c, chevIcon, 11, design.ColorMutedForeground())
									})
							})
						}

						var addViewBtn ui.Element
						addViewBtn = design.GhostButton("col-add-view-btn").
							Size(design.ButtonXs).
							Width(26).Height(26).Radius(tabR).
							Icon("plus").
							Tooltip("Add view").
							Selected(cs.addViewOpen && cs.addViewTargetBlock == "").
							OnClick(func() {
								was := cs.addViewOpen && cs.addViewTargetBlock == ""
								a.closeCollectionPopovers()
								if !was {
									cs.addViewOpen = true
									cs.addViewTargetDB = db.ID
									cs.addViewTargetBlock = ""
									cs.addViewName = ""
									cs.addViewLayout = "table"
									cs.addViewFocus = true
									cs.addViewRect = addViewBtn.Bounds()
								}
							}).
							Render(c).
							Label("Add view")
					})

				// Right: Filter, Sort, Properties, and "+ New" accent pill button
				idx := a.workspaceIdx(snap)
				filterCfg := idx.viewFilterConfig(activeView)
				sortRules := idx.viewSortRules(activeView)
				effFilterCount := countEffectiveFilterRules(filterCfg)
				filterLabel := "Filter"
				if effFilterCount > 0 {
					filterLabel = fmt.Sprintf("Filter (%d)", effFilterCount)
				}
				sortLabel := "Sort"
				sortTip := formatSortRulesTooltip(sortRules, props)
				if len(sortRules) > 0 {
					sortLabel = fmt.Sprintf("Sort (%d)", len(sortRules))
				}

				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Padding(0, 0, 0, 8).Children(func() {
					// Compact inline quick-search input scoped to the active Collection
					if cs.searchQuery == nil {
						cs.searchQuery = make(map[string]string)
					}
					sq := cs.searchQuery[db.ID]
					sqWrap := ui.Row(c).Key("col-quick-search-wrap-"+db.ID).
						Width(142).
						Height(26).
						Padding(0, 6, 0, 8).
						Gap(5).
						Radius(design.RadiusPill).
						AlignItems(ui.Center).
						Background(design.ColorSurfaceSubtle()).
						Border(0.5, design.ColorBorder()).
						Transition(design.WithMotion(c, design.TransitionColors()))
					var sqFocused bool
					sqWrap.Children(func() {
						icCol := design.ColorMutedForeground()
						if sq != "" {
							icCol = design.ColorBrandAccent()
						}
						design.Icon(c, "search", 12, icCol)
						in := ui.TextInputBase(c.Key("col-quick-search-"+db.ID), &sq).
							Label("Search collection").
							Grow(1).FillHeight().MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorForeground()).
							Placeholder("Search…").
							PlaceholderColor(design.ColorPlaceholder()).
							CaretColor(theme.Caret()).
							SelectionColor(theme.Selection()).
							FocusRing(false).
							OnTextKey(func(k ui.TextKey) bool {
								if k.Key == ui.KeyEscape && (sq != "" || k.Text() != "") {
									sq = ""
									delete(cs.searchQuery, db.ID)
									k.SetText("")
									a.st.Invalidate()
									return true
								}
								return false
							})
						sqFocused = in.Focused()
						if in.Changed() {
							if sq == "" {
								delete(cs.searchQuery, db.ID)
							} else {
								cs.searchQuery[db.ID] = sq
							}
							a.st.Invalidate()
						}
						if sq != "" {
							design.GhostButton("col-quick-search-clear-" + db.ID).
								Size(design.ButtonXs).
								Width(16).Height(16).PaddingX(0).
								Icon("x").
								Tooltip("Clear search").
								OnClick(func() {
									delete(cs.searchQuery, db.ID)
									a.st.Invalidate()
								}).
								Render(c).
								Label("Clear search")
						}
					})
					if sqFocused || sq != "" {
						sqWrap.Border(0.75, design.Alpha(design.ColorBrandAccent(), 0.55))
					}

					var filterBtn ui.Element
					filterBtn = design.GhostButton("col-filter-btn").
						Size(design.ButtonXs).
						Icon("list-filter").
						Label(filterLabel).
						Selected(cs.filterOpen || effFilterCount > 0).
						Tooltip("Filter").
						OnClick(func() {
							was := cs.filterOpen
							a.closeCollectionPopovers()
							if !was {
								cs.filterOpen = true
								cs.filterRect = filterBtn.Bounds()
							}
						}).
						Render(c).
						Label("Filter")

					var sortBtn ui.Element
					sortBtn = design.GhostButton("col-sort-btn").
						Size(design.ButtonXs).
						Icon("arrow-up-down").
						Label(sortLabel).
						Selected(cs.sortOpen || len(sortRules) > 0).
						Tooltip(sortTip).
						OnClick(func() {
							was := cs.sortOpen
							a.closeCollectionPopovers()
							if !was {
								cs.sortOpen = true
								cs.sortSubPickerIdx = -1
								cs.sortRect = sortBtn.Bounds()
							}
						}).
						Render(c).
						Label("Sort")

					var propsBtn ui.Element
					propsBtn = design.GhostButton("col-props-btn").
						Size(design.ButtonXs).
						Icon("sliders-horizontal").
						Label("Properties").
						Selected(cs.propsMenuOpen).
						Tooltip("Properties").
						OnClick(func() {
							was := cs.propsMenuOpen
							a.closeCollectionPopovers()
							if !was {
								cs.propsMenuOpen = true
								cs.propsMenuRect = propsBtn.Bounds()
							}
						}).
						Render(c).
						Label("Properties")

					a.renderCollectionNewSplitButton(c, snap, db, activeView, props, newBtnR)
				})
			})
	})
}

func formatFilterRuleChipSummary(rule viewFilterRule, fields []filterFieldMeta) string {
	return formatFilterRuleChipSummaryDB(rule, fields, nil)
}

func formatFilterRuleChipSummaryDB(rule viewFilterRule, fields []filterFieldMeta, dbIdx *dbCollectionIndex) string {
	fm := findFilterFieldMeta(fields, rule.PropID)
	opLbl := filterOpLabel(fm.Kind, rule.Op)
	if isUnaryFilterOp(rule.Op) {
		return fmt.Sprintf("%s %s", fm.Name, opLbl)
	}
	valDisp := strings.TrimSpace(rule.Value)
	if fm.Kind == "tags" && valDisp != "" {
		valDisp = "#" + strings.TrimLeft(valDisp, "#")
	} else if isOptionBasedPropType(fm.Kind) && valDisp != "" {
		var lbl string
		if dbIdx != nil {
			if meta, ok := dbIdx.propMeta[fm.ID]; ok && meta.HasOptions {
				lbl, _ = meta.resolveDisplay(valDisp)
			}
		}
		if lbl == "" {
			lbl, _ = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(fm.ConfigJSON), valDisp)
		}
		if lbl != "" {
			valDisp = lbl
		}
	} else if (fm.Kind == "date" || fm.Kind == "created_time" || fm.Kind == "updated_time") && valDisp != "" {
		valDisp = formatDisplayDate(valDisp)
	}
	if valDisp == "" {
		return ""
	}
	if rule.Op == "is" {
		return fmt.Sprintf("%s: %s", fm.Name, valDisp)
	}
	return fmt.Sprintf("%s %s %s", fm.Name, opLbl, valDisp)
}

func (a *App) renderCollectionSearchEmptyBanner(c *ui.Context, dbID, query string) {
	ui.Row(c).Key("col-search-empty-"+dbID).
		FillWidth().
		Height(44).
		Padding(0, 12).
		Gap(10).
		Radius(design.SurfaceRadiusControl()).
		Border(0.5, design.ColorBorder()).
		AlignItems(ui.Center).
		Children(func() {
			design.Icon(c, "search", 13, design.ColorMutedForeground())
			design.MutedLabel(c, fmt.Sprintf("No records match %q.", truncateRunes(query, 40)))
			design.OutlineButton("col-search-empty-clear").
				Size(design.ButtonXs).
				Label("Clear search").
				OnClick(func() {
					delete(a.colState().searchQuery, dbID)
					a.st.Invalidate()
				}).
				Render(c)
		})
}

func (a *App) renderCollectionActiveFilterChips(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	cfg viewFilterConfig,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	a.renderCollectionActiveFilterAndSortChips(c, db, activeView, cfg, nil, props, targetBlock)
}

func (a *App) renderCollectionActiveFilterAndSortChips(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	cfg viewFilterConfig,
	sortRules []viewSortRule,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	dbIdx := a.activeDBIndex(db.ID)
	fields := buildCollectionFilterFields(props)
	joinText := "AND"
	if cfg.MatchMode == "or" {
		joinText = "OR"
	}
	effFilters := countEffectiveFilterRules(cfg)

	padTop, padX, padBot := float32(8), float32(28), float32(2)
	if targetBlock != "" {
		padTop, padX, padBot = 6, 12, 4
	}
	rowKey := "col-flt-chips-row-" + activeView.ID
	if targetBlock != "" {
		rowKey = "embed-flt-chips-row-" + targetBlock + "-" + activeView.ID
	}

	ui.Row(c).Key(rowKey).
		FillWidth().
		Padding(padTop, padX, padBot, padX).
		Wrap().
		Gap(6).
		AlignItems(ui.Center).
		Children(func() {
			renderedChips := 0
			for idx, r := range cfg.Rules {
				if !isFilterRuleEffective(r) {
					continue
				}
				rule := r
				ruleIdx := idx
				if renderedChips > 0 {
					ui.Text(c, joinText).
						Font(theme.UIFamily()).
						FontSize(10.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				}
				renderedChips++
				summary := formatFilterRuleChipSummaryDB(rule, fields, dbIdx)
				var chipWrap ui.Element
				chipWrap = ui.Row(c).Key("col-flt-chip-"+rule.ID).
					Padding(2, 4, 2, 10).
					Gap(4).
					Radius(design.RadiusPill).
					Background(design.ColorWashActive()).
					Border(1, design.Alpha(design.ColorBrandAccent(), 0.35)).
					AlignItems(ui.Center)
				chipWrap.Children(func() {
					openBtn := ui.ButtonBase(c.Key("col-flt-chip-open-" + rule.ID)).
						Label("Edit filter: " + summary).
						Row().Gap(5).AlignItems(ui.Center).
						FocusRing(false)
					if !cs.embedReadOnly {
						openBtn.Cursor(ui.CursorPointer).
							OnClick(func() {
								a.closeCollectionPopovers()
								cs.filterOpen = true
								cs.filterTargetBlock = targetBlock
								cs.filterRect = chipWrap.Bounds()
								a.st.Invalidate()
							})
					}
					openBtn.Children(func() {
						design.Icon(c, "list-filter", 11.5, design.ColorBrandAccent())
						ui.Text(c, summary).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorBrandAccent()).
							SingleLine()
					})

					if !cs.embedReadOnly {
						design.GhostButton("col-rm-flt-chip-" + rule.ID).
							Size(design.ButtonXs).
							Width(18).Height(18).PaddingX(0).
							Icon("x").
							Tooltip("Remove filter").
							OnClick(func() {
								next := parseViewFilterConfig(activeView.FilterJSON)
								if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
									delete(cs.filterDrafts, activeView.ID+":"+rule.ID)
									next.Rules = append(next.Rules[:ruleIdx], next.Rules[ruleIdx+1:]...)
									a.saveViewFilterConfig(db, activeView, next)
								}
							}).
							Render(c).
							Label("Remove filter chip: " + summary)
					}
				})
			}

			if !cs.embedReadOnly && effFilters > 0 {
				design.GhostButton("col-clear-filter").
					Size(design.ButtonXs).
					Label("Clear filter").
					OnClick(func() {
						a.clearViewFilters(db, activeView)
					}).
					Render(c).
					Label("Clear filter")
			}

			// Removable clickable Sort chips alongside Filter chips
			if len(sortRules) > 0 && renderedChips > 0 {
				ui.Box(c).Width(1).Height(14).Background(design.ColorSurfaceRim()).Margin(0, 2)
			}
			for sIdx, sr := range sortRules {
				rule := sr
				idxCopy := sIdx
				fm := findFilterFieldMeta(fields, rule.PropID)
				sIcon := "arrow-up"
				dirLabel := "ascending"
				if rule.Dir == "desc" {
					sIcon = "arrow-down"
					dirLabel = "descending"
				}
				chipKey := fmt.Sprintf("col-sort-chip-%s-%s-%d", targetBlock, rule.PropID, idxCopy)
				var sChip ui.Element
				sChip = ui.Row(c).Key(chipKey).
					Padding(2, 4, 2, 9).
					Gap(4).
					Radius(design.RadiusPill).
					Background(design.ColorSurfaceSubtle()).
					Border(0.75, design.ColorBorder()).
					AlignItems(ui.Center)
				sChip.Children(func() {
					openBtn := ui.ButtonBase(c.Key(chipKey + "-open")).
						Label(fmt.Sprintf("Edit sort: %s (%s)", fm.Name, dirLabel)).
						Tooltip(fmt.Sprintf("Sorted by %s (%s) · click to edit", fm.Name, dirLabel)).
						Row().Gap(4).AlignItems(ui.Center).
						FocusRing(false)
					if !cs.embedReadOnly {
						openBtn.Cursor(ui.CursorPointer).
							OnClick(func() {
								a.closeCollectionPopovers()
								cs.sortOpen = true
								cs.sortTargetBlock = targetBlock
								cs.sortSubPickerIdx = -1
								cs.sortRect = sChip.Bounds()
								a.st.Invalidate()
							})
					}
					openBtn.Children(func() {
						design.Icon(c, sIcon, 11, design.ColorBrandAccent())
						ui.Text(c, fm.Name).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorForeground()).
							SingleLine()
					})
					if !cs.embedReadOnly {
						design.GhostButton(chipKey + "-rm").
							Size(design.ButtonXs).
							Width(18).Height(18).PaddingX(0).
							Icon("x").
							Tooltip("Remove sort").
							OnClick(func() {
								next := parseViewSortRules(activeView.SortJSON)
								if idxCopy >= 0 && idxCopy < len(next) {
									next = append(next[:idxCopy], next[idxCopy+1:]...)
									a.saveViewSortRules(db, activeView, next)
								}
							}).
							Render(c).
							Label("Remove sort chip: " + fm.Name)
					}
				})
			}
			if !cs.embedReadOnly && len(sortRules) > 1 {
				design.GhostButton("col-clear-sort-chips-" + targetBlock).
					Size(design.ButtonXs).
					Label("Clear sort").
					OnClick(func() {
						a.clearViewSorts(db, activeView)
					}).
					Render(c)
			}
		})
}

func (a *App) renderCollectionEmptyState(c *ui.Context, db model.Database, activeView model.View, props []model.PropertyDefinition) {
	ui.Column(c).FillWidth().Padding(48, 24).Center().Gap(10).Children(func() {
		design.Icon(c, "layers", 28, design.ColorMutedForeground())
		ui.Text(c, "No records yet").Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).TextColor(design.ColorForeground())
		design.MutedLabel(c, "Create your first record and add custom properties anytime.")
		design.AccentButton("col-empty-new").
			Size(design.ButtonSm).
			Icon("plus").
			Label("New record").
			OnClick(func() {
				a.createCollectionRecordFromView(db.ID, props, activeView, "", "")
			}).
			Render(c)
	})
}

// --- Dynamic Multi-Views: Custom View Management, List View, Board View, Gallery View & Document Embeds ---

type viewLayoutMeta struct {
	Key   string
	Label string
	Icon  string
}

var collectionViewLayouts = []viewLayoutMeta{
	{Key: "table", Label: "Table", Icon: "table"},
	{Key: "board", Label: "Board", Icon: "layout-dashboard"},
	{Key: "gallery", Label: "Gallery", Icon: "layout-grid"},
	{Key: "list", Label: "List", Icon: "list"},
	{Key: "calendar", Label: "Calendar", Icon: "calendar"},
}

func viewTypeIcon(vt string) string {
	switch vt {
	case "board":
		return "layout-dashboard"
	case "gallery":
		return "layout-grid"
	case "list":
		return "list"
	case "calendar":
		return "calendar"
	default:
		return "table"
	}
}

func defaultViewTypeName(vt string) string {
	switch vt {
	case "board":
		return "Board"
	case "gallery":
		return "Gallery"
	case "list":
		return "List"
	case "calendar":
		return "Calendar"
	default:
		return "Table"
	}
}

func parseViewGroupByPropID(view model.View) string {
	return parseViewFilterConfig(view.FilterJSON).GroupBy
}

func (a *App) openViewOptionsPopover(db model.Database, vw model.View, anchor ui.Rect, embedBlockID string) {
	a.closeCollectionPopovers()
	cs := a.colState()
	cs.viewMenuOpen = true
	cs.viewMenuRect = anchor
	cs.viewMenuDBID = db.ID
	cs.viewMenuTargetView = vw.ID
	cs.viewMenuBlockID = embedBlockID
	cs.viewMenuName = vw.Name
	cs.viewMenuLastSaved = vw.Name
	cs.viewMenuFocus = true
	a.st.Invalidate()
}

func (a *App) addCollectionView(dbID, viewType, name, embedBlockID string) {
	ops := a.st.NoteOps()
	if ops == nil || dbID == "" {
		return
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = defaultViewTypeName(viewType)
	}
	dbCopy := dbID
	created, err := ops.CreateView(context.Background(), noteops.CreateViewInput{
		DatabaseID: &dbCopy,
		Name:       cleanName,
		ViewType:   viewType,
	})
	if err != nil {
		a.ToastError("Failed to add view", err.Error())
		return
	}
	cs := a.colState()
	cs.addViewOpen = false
	cs.addViewName = ""
	cs.addViewFocus = false
	if created != nil {
		if embedBlockID != "" {
			cs.embedActiveViews[embedBlockID] = created.ID
		} else {
			cs.activeViewID = created.ID
		}
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) switchCollectionViewLayout(db model.Database, view model.View, viewType string) {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return
	}
	cs := a.colState()
	cs.viewMenuOpen = false
	if view.ID == "default-table" || strings.HasPrefix(view.ID, "embed-default-") {
		view.ViewType = viewType
		if _, ok := a.ensureRealView(db, view); !ok {
			return
		}
		_ = a.st.Refresh(context.Background())
		return
	}
	vt := strings.TrimSpace(viewType)
	if _, err := ops.UpdateView(context.Background(), view.ID, noteops.UpdateViewInput{
		ViewType: &vt,
	}); err != nil {
		a.ToastError("Failed to switch view layout", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) duplicateCollectionView(db model.Database, view model.View, embedBlockID string) {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return
	}
	baseName := strings.TrimSpace(view.Name)
	if baseName == "" {
		baseName = defaultViewTypeName(view.ViewType)
	}
	dbCopy := db.ID
	in := noteops.CreateViewInput{
		DatabaseID: &dbCopy,
		Name:       baseName + " copy",
		ViewType:   view.ViewType,
	}
	if raw := strings.TrimSpace(view.FilterJSON); raw != "" {
		in.FilterJSON = json.RawMessage(raw)
	}
	if raw := strings.TrimSpace(view.SortJSON); raw != "" {
		in.SortJSON = json.RawMessage(raw)
	}
	if raw := strings.TrimSpace(view.VisiblePropsJSON); raw != "" {
		in.VisiblePropsJSON = json.RawMessage(raw)
	}
	created, err := ops.CreateView(context.Background(), in)
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("Failed to duplicate view", err.Error())
		}
		return
	}
	cs := a.colState()
	cs.viewMenuOpen = false
	if embedBlockID != "" {
		cs.embedActiveViews[embedBlockID] = created.ID
	} else {
		cs.activeViewID = created.ID
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) moveCollectionView(views []model.View, idx int, delta int) {
	ops := a.st.NoteOps()
	targetIdx := idx + delta
	if ops == nil || idx < 0 || idx >= len(views) || targetIdx < 0 || targetIdx >= len(views) {
		return
	}
	ctx := context.Background()
	a.colState().viewMenuOpen = false

	soA := views[idx].SortOrder
	soB := views[targetIdx].SortOrder
	var firstErr error
	if soA != soB {
		if _, err := ops.UpdateView(ctx, views[idx].ID, noteops.UpdateViewInput{SortOrder: &soB}); err != nil {
			firstErr = err
		} else if _, err := ops.UpdateView(ctx, views[targetIdx].ID, noteops.UpdateViewInput{SortOrder: &soA}); err != nil {
			firstErr = err
			// Roll back first view's sort order best-effort so views don't collide.
			_, _ = ops.UpdateView(ctx, views[idx].ID, noteops.UpdateViewInput{SortOrder: &soA})
		}
	} else {
		reordered := append([]model.View(nil), views...)
		reordered[idx], reordered[targetIdx] = reordered[targetIdx], reordered[idx]
		for i, v := range reordered {
			so := fmt.Sprintf("a%04d", i)
			if _, err := ops.UpdateView(ctx, v.ID, noteops.UpdateViewInput{SortOrder: &so}); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	if firstErr != nil {
		a.ToastError("Failed to reorder views", firstErr.Error())
	}
	_ = a.st.Refresh(ctx)
}

func (a *App) deleteCollectionView(dbID, viewID string) {
	ops := a.st.NoteOps()
	if ops == nil || viewID == "" {
		return
	}
	views := collectionViewsForDB(a.st.Snapshot(), dbID)
	if len(views) <= 1 {
		return
	}
	var deletedView model.View
	foundDeleted := false
	nextID := ""
	for _, v := range views {
		if v.ID == viewID {
			deletedView = v
			foundDeleted = true
		} else if nextID == "" {
			nextID = v.ID
		}
	}
	if err := ops.DeleteView(context.Background(), viewID, false); err != nil {
		a.ToastError("Failed to remove view", err.Error())
		return
	}
	cs := a.colState()
	cs.viewMenuOpen = false
	wasMainActive := cs.activeViewID == viewID || cs.activeViewID == ""
	if wasMainActive {
		cs.activeViewID = nextID
	}
	var affectedEmbeds []string
	for k, vid := range cs.embedActiveViews {
		if vid == viewID {
			affectedEmbeds = append(affectedEmbeds, k)
			if nextID != "" {
				cs.embedActiveViews[k] = nextID
			} else {
				delete(cs.embedActiveViews, k)
			}
		}
	}
	_ = a.st.Refresh(context.Background())

	if foundDeleted {
		snapView := deletedView
		dbIDCopy := dbID
		embedKeysCopy := append([]string(nil), affectedEmbeds...)
		mainActiveCopy := wasMainActive
		viewLabel := strings.TrimSpace(snapView.Name)
		if viewLabel == "" {
			viewLabel = defaultViewTypeName(snapView.ViewType)
		}
		a.ToastUndo(fmt.Sprintf("Deleted %q view", viewLabel), func() {
			recreated, err := ops.CreateView(context.Background(), noteops.CreateViewInput{
				ID:               snapView.ID,
				DatabaseID:       &dbIDCopy,
				Name:             snapView.Name,
				ViewType:         snapView.ViewType,
				FilterJSON:       json.RawMessage(snapView.FilterJSON),
				SortJSON:         json.RawMessage(snapView.SortJSON),
				VisiblePropsJSON: json.RawMessage(snapView.VisiblePropsJSON),
				SortOrder:        snapView.SortOrder,
			})
			if err != nil {
				a.ToastError("Failed to restore view", err.Error())
				return
			}
			if recreated != nil {
				st := a.colState()
				if st.embedActiveViews == nil && len(embedKeysCopy) > 0 {
					st.embedActiveViews = make(map[string]string, len(embedKeysCopy))
				}
				for _, blkID := range embedKeysCopy {
					st.embedActiveViews[blkID] = recreated.ID
				}
				if mainActiveCopy || len(embedKeysCopy) == 0 {
					st.activeViewID = recreated.ID
				}
			}
			_ = a.st.Refresh(context.Background())
			a.ToastSuccess("View restored")
		})
	}
}

func (a *App) setViewGroupByProp(db model.Database, view model.View, propID string) {
	cfg := parseViewFilterConfig(view.FilterJSON)
	cfg.GroupBy = propID
	a.colState().groupByMenuOpen = false
	a.colState().viewMenuOpen = false
	a.saveViewFilterConfig(db, view, cfg)
}

// --- Document Embedded Live Collection View Block (moteCollection) ---

func (a *App) renderEmbeddedCollectionEmptyState(
	c *ui.Context,
	blockID string,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	readOnly, compact bool,
) {
	cs := a.colState()
	padY := float32(22)
	if compact {
		padY = 14
	}
	ui.Column(c).Key("embed-empty-"+blockID+"-"+activeView.ViewType).
		FillWidth().Padding(padY, 16).Center().Gap(8).
		Children(func() {
			design.Icon(c, "layers", 20, design.ColorMutedForeground())
			ui.Text(c, "No records yet").
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(600).
				TextColor(design.ColorForeground())
			if !readOnly {
				emptyBtn := design.OutlineButton("embed-empty-new-" + blockID + "-" + activeView.ViewType).
					Size(design.ButtonXs).
					Icon("plus").
					Label("New record").
					OnClick(func() {
						a.createCollectionRecordFromView(db.ID, props, activeView, "", "")
					}).
					Render(c)
				if emptyBtn.Pressed() {
					cs.peekTriggerPressed = true
				}
			}
		})
}

func (a *App) renderEmbeddedCollectionBlock(c *ui.Context, blockID, dbID string, readOnly, compact bool) {
	var snap state.WorkspaceSnapshot
	if a.hasFrameSnap {
		snap = a.frameSnap
	} else {
		snap = a.st.Snapshot()
	}
	cs := a.colState()
	prevRO, prevCompact := cs.embedReadOnly, cs.embedCompact
	cs.embedReadOnly = readOnly
	cs.embedCompact = compact
	defer func() {
		cs.embedReadOnly = prevRO
		cs.embedCompact = prevCompact
	}()

	occIdx := len(cs.embedBlockOrder)
	if occIdx == 0 {
		cs.beginEmbedCellRectPass(a.activeNoteID)
	}
	cs.embedBlockOrder = append(cs.embedBlockOrder, blockID)

	db, found := a.findDatabaseForSnap(snap, dbID)
	if !found {
		ui.Row(c).Key("embed-col-missing-"+blockID).
			FillWidth().Padding(12, 16).
			Radius(design.SurfaceRadiusCard()).
			Background(design.ColorSurfaceSubtle()).
			Border(1, design.ColorBorder()).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(10).
			Children(func() {
				design.InRaised(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						design.Icon(c, "layers", 15, design.ColorMutedForeground())
						ui.Column(c).Gap(1).Shrink(1).MinWidth(0).Children(func() {
							ui.Text(c, "Linked collection unavailable").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(design.ColorForeground())
							design.MutedLabel(c, "It may have been deleted or moved to Trash.")
						})
					})
					if !readOnly && a.activeNoteID != "" && a.route == RouteNote {
						design.GhostButton("embed-col-missing-del-" + blockID).
							Size(design.ButtonXs).
							Icon("bin").
							Label("Delete").
							Tooltip("Remove broken collection block").
							OnClick(func() {
								a.removeEmbeddedCollectionBlock(blockID, dbID, occIdx)
							}).
							Render(c)
					}
				})
			})
		return
	}

	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, db.ID)
	sysProps := idx.dbSystemProps(db)
	props := dbIdx.props
	views := dbIdx.views
	allRows := dbIdx.rows
	lookup := newDBCellLookup(dbIdx)

	var activeView model.View
	if len(views) > 0 {
		wantVID := cs.embedActiveViews[blockID]
		activeView = views[0]
		for _, v := range views {
			if v.ID == wantVID {
				activeView = v
				break
			}
		}
		cs.embedActiveViews[blockID] = activeView.ID
	} else {
		activeView = model.View{ID: "embed-default-" + blockID, Name: "Table", ViewType: "table"}
	}

	filterCfg := idx.viewFilterConfig(activeView)
	sortRules := idx.viewSortRules(activeView)
	rows, sortedVer := a.cachedViewSortedRowsWithVer(snap, idx, dbIdx, activeView, filterCfg, sortRules)
	quickQuery := ""
	if cs.searchQuery != nil {
		quickQuery = strings.TrimSpace(cs.searchQuery[db.ID])
	}
	rows, rowsVer := a.cachedViewQueryRows(snap, dbIdx, activeView.ID, filterCfg, activeView.SortJSON, quickQuery, rows, sortedVer)

	title := strings.TrimSpace(db.Name)
	if title == "" {
		title = "Untitled"
	}

	card := ui.Column(c).Key("embed-col-card-"+blockID).
		FillWidth().
		Radius(design.SurfaceRadiusCard()).
		Background(design.ColorSurfaceCard()).
		Border(1, design.ColorBorder()).
		Clip()

	card.Children(func() {
		design.InRaised(func() {
			// Refined structured inline database header:
			// Row 1: Collection icon + title (clickable switcher when >1 collections & editable) on left, actions on right.
			// Row 2: Horizontally scrollable compact view tabs strip + "+" add view button with zero cramped overlap.
			tabR := design.RadiusPill
			titlePadTop, titlePadX, titlePadBot := float32(9), float32(12), float32(5)
			if compact {
				titlePadTop, titlePadX, titlePadBot = 6, 10, 4
			}
			ui.Column(c).Key("embed-col-hdr-"+blockID).
				FillWidth().
				Background(design.ColorSurfaceSubtle()).
				BorderWidth(0, 0, 1, 0).
				BorderColor(design.ColorSurfaceRim()).
				Children(func() {
					ui.Row(c).Key("embed-col-titlebar-"+blockID).
						FillWidth().
						Padding(titlePadTop, titlePadX, titlePadBot, titlePadX).
						Gap(8).
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						Children(func() {
							if !readOnly && idx.activeDBCount > 1 {
								swOpen := cs.embedSwitcherOpen && cs.embedSwitcherBlockID == blockID
								var swBtn ui.Element
								swBtn = ui.ButtonBase(c.Key("embed-col-switch-"+blockID)).
									Label("Switch collection: "+title).
									Tooltip("Switch embedded collection").
									Shrink(1).MinWidth(0).Height(26).
									Padding(0, 6).
									Radius(design.SurfaceRadiusControl()).
									Row().AlignItems(ui.Center).Gap(6).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									Transition(design.WithMotion(c, design.TransitionColors())).
									OnClick(func() {
										was := cs.embedSwitcherOpen && cs.embedSwitcherBlockID == blockID
										a.closeCollectionPopovers()
										if !was {
											cs.embedSwitcherOpen = true
											cs.embedSwitcherBlockID = blockID
											cs.embedSwitcherDBID = db.ID
											cs.embedSwitcherOccIdx = occIdx
											cs.embedSwitcherRect = swBtn.Bounds()
											a.st.Invalidate()
										}
									})
								if swBtn.Hovered() || swOpen {
									swBtn.Background(design.ColorWashHover())
								}
								swBtn.Children(func() {
									design.Icon(c, "layers", 14, design.ColorBrandAccent())
									ui.Text(c, title).
										Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).
										TextColor(design.ColorForeground()).SingleLine().Shrink(1)
									swChev := "chevron-down"
									if swOpen {
										swChev = "chevron-up"
									}
									design.Icon(c, swChev, 12, design.ColorMutedForeground())
								})
							} else {
								ui.Row(c).AlignItems(ui.Center).Gap(7).Grow(1).Shrink(1).MinWidth(0).Children(func() {
									design.Icon(c, "layers", 14, design.ColorBrandAccent())
									ui.Text(c, title).
										Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).
										TextColor(design.ColorForeground()).SingleLine().Shrink(1)
								})
							}

							ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Children(func() {
								if !readOnly {
									effFilterCount := countEffectiveFilterRules(filterCfg)
									filterActive := effFilterCount > 0
									filterTip := "Filter shared view"
									fltBadge := ""
									if filterActive {
										filterTip = fmt.Sprintf("Filter shared view (%d)", effFilterCount)
										fltBadge = strconv.Itoa(effFilterCount)
									}
									var embFltBtn ui.Element
									fltBuilder := design.GhostButton("embed-filter-" + blockID).
										Size(design.ButtonXs).
										Icon("list-filter").
										Selected(filterActive || (cs.filterOpen && cs.filterTargetBlock == blockID)).
										Tooltip(filterTip).
										OnClick(func() {
											was := cs.filterOpen && cs.filterTargetBlock == blockID
											a.closeCollectionPopovers()
											if !was {
												cs.filterOpen = true
												cs.filterTargetBlock = blockID
												cs.filterRect = embFltBtn.Bounds()
												a.st.Invalidate()
											}
										})
									if fltBadge != "" {
										fltBuilder.Label(fltBadge)
									}
									embFltBtn = fltBuilder.Render(c).Label("Filter embedded view")

									sortActive := len(sortRules) > 0
									sortTip := "Sort shared view"
									sortBadge := ""
									if sortActive {
										sortTip = fmt.Sprintf("Sort shared view (%d) · %s", len(sortRules), formatSortRulesTooltip(sortRules, props))
										sortBadge = strconv.Itoa(len(sortRules))
									}
									var embSortBtn ui.Element
									srtBuilder := design.GhostButton("embed-sort-" + blockID).
										Size(design.ButtonXs).
										Icon("arrow-up-down").
										Selected(sortActive || (cs.sortOpen && cs.sortTargetBlock == blockID)).
										Tooltip(sortTip).
										OnClick(func() {
											was := cs.sortOpen && cs.sortTargetBlock == blockID
											a.closeCollectionPopovers()
											if !was {
												cs.sortOpen = true
												cs.sortTargetBlock = blockID
												cs.sortRect = embSortBtn.Bounds()
												a.st.Invalidate()
											}
										})
									if sortBadge != "" {
										srtBuilder.Label(sortBadge)
									}
									embSortBtn = srtBuilder.Render(c).Label("Sort embedded view")

									var embPropsBtn ui.Element
									embPropsBtn = design.GhostButton("embed-props-" + blockID).
										Size(design.ButtonXs).
										Icon("sliders-horizontal").
										Selected(cs.propsMenuOpen && cs.propsTargetBlock == blockID).
										Tooltip("Properties shown (shared view)").
										OnClick(func() {
											was := cs.propsMenuOpen && cs.propsTargetBlock == blockID
											a.closeCollectionPopovers()
											if !was {
												cs.propsMenuOpen = true
												cs.propsTargetBlock = blockID
												cs.propsMenuRect = embPropsBtn.Bounds()
												a.st.Invalidate()
											}
										}).
										Render(c).
										Label("Properties shown in embedded view")

									if len(views) <= 1 {
										vmOpen := cs.viewMenuOpen && cs.viewMenuTargetView == activeView.ID && cs.viewMenuBlockID == blockID
										var embViewOptsBtn ui.Element
										embViewOptsBtn = design.GhostButton("embed-view-opts-" + blockID).
											Size(design.ButtonXs).
											Icon(viewTypeIcon(activeView.ViewType)).
											Selected(vmOpen).
											Tooltip("View options (rename or switch layout)").
											OnClick(func() {
												if vmOpen {
													a.closeCollectionPopovers()
													a.st.Invalidate()
													return
												}
												a.openViewOptionsPopover(db, activeView, embViewOptsBtn.Bounds(), blockID)
											}).
											Render(c).
											Label("Embedded view options")

										var addVBtn ui.Element
										addVBtn = design.GhostButton("embed-add-v-" + blockID).
											Size(design.ButtonXs).
											Icon("plus").
											Tooltip("Add view to collection").
											OnClick(func() {
												was := cs.addViewOpen && cs.addViewTargetBlock == blockID
												a.closeCollectionPopovers()
												if !was {
													cs.addViewOpen = true
													cs.addViewTargetDB = db.ID
													cs.addViewTargetBlock = blockID
													cs.addViewName = ""
													cs.addViewLayout = "table"
													cs.addViewFocus = true
													cs.addViewRect = addVBtn.Bounds()
												}
											}).
											Render(c).
											Label("Add embedded view")
									}

									a.renderEmbeddedCollectionNewSplit(c, snap, blockID, db, activeView, props)
								}

								if !readOnly {
									design.GhostButton("embed-open-full-" + blockID).
										Size(design.ButtonXs).
										Icon("external-link").
										Tooltip("Open full Collection").
										OnClick(func() {
											a.OpenCollection(db.ID)
										}).
										Render(c).
										Label("Open collection")
								}
							})
						})

					// Only render the 2nd view-tabs strip when the collection has > 1 views (keeps single-view embeds calm).
					if len(views) > 1 {
						ui.ScrollHorizontal(c).Key("embed-vtabs-hscroll-"+blockID).
							Scrollbars(false).
							FillWidth().
							Padding(0, 10, 7, 10).
							Gap(3).
							AlignItems(ui.Center).
							Children(func() {
								activeTabPillBg := design.ColorSurfaceCard()
								if theme.Dark() {
									activeTabPillBg = theme.RGBF(255, 255, 255, 0.12)
								}
								for _, v := range views {
									vw := v
									active := vw.ID == activeView.ID
									fg := design.ColorMutedForeground()
									var embTab ui.Element
									embTab = ui.ButtonBase(c.Key("embed-vtab-"+blockID+"-"+vw.ID)).
										Label("Embedded view: "+vw.Name).
										Height(24).
										Padding(0, 8).
										Radius(tabR).
										Row().Gap(5).AlignItems(ui.Center).
										Shrink(0).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors()))
									if active && !readOnly {
										embTab.Tooltip("View options")
									}
									tabHovered := embTab.Hovered()
									if active {
										fg = design.ColorForeground()
									} else {
										embTab.ZIndex(1)
										if tabHovered {
											fg = design.ColorForeground()
											embTab.Background(design.ColorWashHover())
										}
									}
									embTab.OnClick(func() {
										if !active {
											a.closeCollectionPopovers()
											cs.embedActiveViews[blockID] = vw.ID
											a.st.Invalidate()
											return
										}
										if !readOnly {
											a.openViewOptionsPopover(db, vw, embTab.Bounds(), blockID)
										}
									})
									if !readOnly && embTab.RightClicked() {
										cs.embedActiveViews[blockID] = vw.ID
										a.openViewOptionsPopover(db, vw, embTab.Bounds(), blockID)
									}
									embTab.Children(func() {
										if active {
											pill := ui.Box(c).Key("embed-vtab-pill:"+blockID).
												Absolute().Top(0).Right(0).Bottom(0).Left(0).
												ZIndex(-1).
												PassThrough().
												Radius(tabR).
												Background(activeTabPillBg).
												Border(0.5, design.ColorSurfaceRim()).
												Transition(design.WithMotion(c, design.TransitionMatchedIndicator("embed-vtab:"+blockID)))
											if !theme.Dark() {
												design.ApplyShadows(pill, design.ShadowXs())
											}
										}
										design.Icon(c, viewTypeIcon(vw.ViewType), 12.5, fg)
										ui.Text(c, vw.Name).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											FontWeight(500).
											TextColor(fg)
										if active && !readOnly {
											chevOpen := cs.viewMenuOpen && cs.viewMenuTargetView == vw.ID && cs.viewMenuBlockID == blockID
											chevOp := float32(0)
											if tabHovered || chevOpen {
												chevOp = 1
											}
											chevSlot := ui.Box(c).Key("embed-vtab-chev-"+blockID+"-"+vw.ID).Size(11, 11).Center().Shrink(0)
											design.AnimateOpacity(c, chevSlot, chevOp).Children(func() {
												design.Icon(c, "chevron-down", 10, design.ColorMutedForeground())
											})
										}
									})
								}

								if !readOnly {
									var addVBtn ui.Element
									addVBtn = design.GhostButton("embed-add-v-" + blockID).
										Size(design.ButtonXs).
										Width(24).Height(24).Radius(tabR).
										Icon("plus").
										Tooltip("Add view to collection").
										OnClick(func() {
											was := cs.addViewOpen && cs.addViewTargetBlock == blockID
											a.closeCollectionPopovers()
											if !was {
												cs.addViewOpen = true
												cs.addViewTargetDB = db.ID
												cs.addViewTargetBlock = blockID
												cs.addViewName = ""
												cs.addViewLayout = "table"
												cs.addViewFocus = true
												cs.addViewRect = addVBtn.Bounds()
											}
										}).
										Render(c).
										Label("Add embedded view")
								}
							})
					}
				})

			// Active filter & sort summary chips (smooth pre-layout height glide for active rules)
			embedHasChips := countEffectiveFilterRules(filterCfg) > 0 || len(sortRules) > 0
			design.Disclosure(c, "embed-flt-chips-disclosure-"+blockID+"-"+activeView.ID, embedHasChips, func() {
				a.renderCollectionActiveFilterAndSortChips(c, db, activeView, filterCfg, sortRules, props, blockID)
			})

			// Embedded live view body with subtle route-fade settle on view switch
			embedVis := idx.viewVisibleState(activeView, sysProps, props)
			embedVisProps, embedShowTags, embedShowEdited, embedShowCreated := embedVis.visibleProps, embedVis.showTags, embedVis.showEdited, embedVis.showCreated
			bodyPadX := float32(12)
			if compact {
				bodyPadX = 8
			}
			ui.Column(c).Key("embed-stage:" + blockID + ":" + activeView.ID + ":" + activeView.ViewType).
				FillWidth().
				Children(func() {
					switch activeView.ViewType {
					case "board":
						wrap := ui.Column(c).FillWidth().Padding(8, bodyPadX, 10, bodyPadX)
						if readOnly {
							wrap.IgnoreInput(true)
						}
						wrap.Children(func() {
							if len(allRows) == 0 {
								a.renderEmbeddedCollectionEmptyState(c, blockID, db, activeView, props, readOnly, compact)
								return
							}
							a.renderCollectionBoardView(c, snap, dbIdx, db, activeView, sysProps, props, embedVisProps, embedShowTags, embedShowEdited, embedShowCreated, rows, rowsVer, len(allRows), true, blockID)
						})
					case "gallery":
						wrap := ui.Column(c).FillWidth().Padding(8, bodyPadX, 10, bodyPadX)
						if readOnly {
							wrap.IgnoreInput(true)
						}
						wrap.Children(func() {
							if len(allRows) == 0 {
								a.renderEmbeddedCollectionEmptyState(c, blockID, db, activeView, props, readOnly, compact)
								return
							}
							a.renderCollectionGalleryView(c, snap, dbIdx, db, activeView, sysProps, props, embedVisProps, embedShowTags, embedShowEdited, embedShowCreated, rows, rowsVer, len(allRows), true, blockID)
						})
					case "calendar":
						wrap := ui.Column(c).FillWidth().Padding(4, bodyPadX, 10, bodyPadX)
						if readOnly {
							wrap.IgnoreInput(true)
						}
						wrap.Children(func() {
							a.renderCollectionCalendarView(c, snap, dbIdx, db, activeView, props, rows, rowsVer, len(allRows), true, blockID)
						})
					case "list":
						wrap := ui.Column(c).FillWidth().Padding(6, bodyPadX, 10, bodyPadX)
						if readOnly {
							wrap.IgnoreInput(true)
						}
						wrap.Children(func() {
							if len(allRows) == 0 {
								a.renderEmbeddedCollectionEmptyState(c, blockID, db, activeView, props, readOnly, compact)
								return
							}
							a.renderCollectionListView(c, snap, dbIdx, db, activeView, sysProps, embedShowTags, embedShowEdited, embedShowCreated, props, embedVisProps, rows, len(allRows), true, blockID)
						})
					default:
						ui.Column(c).FillWidth().Padding(2, 0, 6, 0).Children(func() {
							embHState := cs.getScrollState(&cs.embedHScroll, blockID)
							embedHScroll := design.ApplyScrollbar(
								ui.ScrollHorizontal(c).Key("embed-col-hscroll-"+blockID).TrackScroll(embHState).FillWidth(),
								0,
							)
							viewportW := embedHScroll.Bounds().W
							if viewportW <= 0 {
								viewportW = card.Bounds().W
							}
							embedHScroll.Children(func() {
								inner := ui.Box(c).FillWidth()
								if readOnly {
									inner.IgnoreInput(true)
								}
								inner.Children(func() {
									a.renderCollectionTableForBlock(c, snap, a.st.Prefs(), dbIdx, db, activeView, sysProps, embedShowTags, embedShowEdited, embedShowCreated, props, embedVisProps, rows, len(allRows), lookup, true, blockID, viewportW, embHState.X, false, 0)
								})
							})
						})
					}
				})
		})
	})

	if readOnly {
		return
	}

	// Ensure interactive popovers render strictly scoped to blockID inside RouteNote;
	// mount the embedded date picker AFTER the filter popover so it always paints on top.
	if cs.embedSwitcherOpen && cs.embedSwitcherBlockID == blockID {
		activeDBs := make([]model.Database, 0, idx.activeDBCount)
		for _, d := range snap.Databases {
			if isVisibleCollection(d) {
				activeDBs = append(activeDBs, d)
			}
		}
		a.renderEmbeddedCollectionSwitcherPopover(c, snap, blockID, db, activeDBs)
	}
	a.renderViewOptionsPopover(c, db, views, activeView, props, blockID)
	a.renderAddViewPopover(c, db, blockID)
	a.renderBoardGroupByPopover(c, db, views, props, blockID)
	a.renderBoardAddGroupPopover(c, db, views, props, blockID)
	a.renderBoardColumnMenuPopover(c, db, views, props, blockID)
	a.renderCalendarDatePropPopover(c, db, views, props, blockID)
	a.renderCollectionFilterPopover(c, db, activeView, props, blockID)
	a.renderCollectionSortPopover(c, db, activeView, props, blockID)
	a.renderCollectionPropsPopover(c, db, activeView, sysProps, props, blockID)
	a.renderCollectionColumnHeaderPopover(c, db, activeView, sysProps, props, blockID)
	if cs.peekNoteID == "" && cs.editingTemplateID == "" {
		a.renderSelectCellPopover(c, db, props, lookup, blockID)
		a.renderMultiSelectCellPopover(c, db, props, lookup, blockID)
		a.renderPropertyEditorPopover(c, db, blockID)
	}
	if (cs.peekNoteID == "" && cs.editingTemplateID == "") || cs.datePickerKind == "filter" {
		a.renderDatePickerPopover(c, db, activeView, props, blockID)
	}
	a.renderCollectionTemplatesPopover(c, snap, db, activeView, props, blockID)
}

func (a *App) renderEmbeddedCollectionSwitcherPopover(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	blockID string,
	currentDB model.Database,
	activeDBs []model.Database,
) {
	cs := a.colState()
	if !cs.embedSwitcherOpen || cs.embedSwitcherBlockID != blockID {
		return
	}
	occIdx := cs.embedSwitcherOccIdx
	anchor := cs.embedSwitcherRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 320, Y: 220, W: 160, H: 28}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 256, 240, 340)
	ui.Overlay(c, func() {
		design.NewPopover("col-embed-switcher-pop").
			Menu().
			Width(256).
			Fit(fitH).
			OnClickOutside(func() {
				cs.embedSwitcherOpen = false
				cs.embedSwitcherBlockID = ""
				cs.embedSwitcherDBID = ""
			}).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Switch collection")
				for _, d := range activeDBs {
					targetDB := d
					lbl := strings.TrimSpace(targetDB.Name)
					if lbl == "" {
						lbl = "Untitled"
					}
					cnt := a.workspaceIdx(snap).colRowCounts[targetDB.ID]
					hint := fmt.Sprintf("%d", cnt)
					design.NewMenuItem("embed-sw-opt-" + targetDB.ID).
						Icon("layers").
						Label(lbl).
						Shortcut(hint).
						Checked(targetDB.ID == currentDB.ID).
						OnClick(func() {
							cs.embedSwitcherOpen = false
							cs.embedSwitcherBlockID = ""
							cs.embedSwitcherDBID = ""
							if targetDB.ID != currentDB.ID {
								a.switchEmbeddedCollectionBlock(blockID, currentDB.ID, occIdx, targetDB)
							}
						}).
						Render(c).
						Label("Choose collection: " + lbl)
				}
			}).
			Absolute().Left(left).Top(top)
	})
}

func rewriteEmbeddedCollectionInDocJSON(raw []byte, oldDBID string, occIdx int, newDBID, newTitle string) ([]byte, bool) {
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return raw, false
	}
	seenAll := 0
	updated := false
	var walk func(v any)
	walk = func(v any) {
		if updated {
			return
		}
		switch node := v.(type) {
		case map[string]any:
			if t, _ := node["type"].(string); t == "moteCollection" {
				curIdx := seenAll
				seenAll++
				if curIdx == occIdx {
					attrs, _ := node["attrs"].(map[string]any)
					if attrs == nil {
						attrs = make(map[string]any)
						node["attrs"] = attrs
					}
					attrs["databaseId"] = newDBID
					attrs["title"] = newTitle
					updated = true
					return
				}
			}
			if content, ok := node["content"].([]any); ok {
				for _, ch := range content {
					walk(ch)
					if updated {
						return
					}
				}
			}
		case []any:
			for _, ch := range node {
				walk(ch)
				if updated {
					return
				}
			}
		}
	}
	walk(root)
	if !updated && oldDBID != "" {
		// Fallback: match first moteCollection node pointing to oldDBID.
		var walkByID func(v any)
		walkByID = func(v any) {
			if updated {
				return
			}
			switch node := v.(type) {
			case map[string]any:
				if t, _ := node["type"].(string); t == "moteCollection" {
					if attrs, _ := node["attrs"].(map[string]any); attrs != nil {
						if cur, _ := attrs["databaseId"].(string); cur == oldDBID {
							attrs["databaseId"] = newDBID
							attrs["title"] = newTitle
							updated = true
							return
						}
					}
				}
				if content, ok := node["content"].([]any); ok {
					for _, ch := range content {
						walkByID(ch)
						if updated {
							return
						}
					}
				}
			case []any:
				for _, ch := range node {
					walkByID(ch)
					if updated {
						return
					}
				}
			}
		}
		walkByID(root)
	}
	if !updated {
		return raw, false
	}
	out, err := json.Marshal(root)
	if err != nil {
		return raw, false
	}
	return out, true
}

func removeEmbeddedCollectionInDocJSON(raw []byte, targetDBID string, occIdx int) ([]byte, bool) {
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return raw, false
	}
	seenAll := 0
	removed := false
	var walk func(v any)
	walk = func(v any) {
		if removed {
			return
		}
		m, ok := v.(map[string]any)
		if !ok {
			return
		}
		content, ok := m["content"].([]any)
		if !ok {
			return
		}
		for i, item := range content {
			cm, _ := item.(map[string]any)
			if t, _ := cm["type"].(string); t == "moteCollection" {
				curIdx := seenAll
				seenAll++
				attrs, _ := cm["attrs"].(map[string]any)
				attrDBID, _ := attrs["databaseId"].(string)
				if curIdx == occIdx || (occIdx < 0 && attrDBID == targetDBID) {
					next := make([]any, 0, len(content)-1)
					next = append(next, content[:i]...)
					next = append(next, content[i+1:]...)
					m["content"] = next
					removed = true
					return
				}
			}
			walk(item)
			if removed {
				return
			}
		}
	}
	walk(root)
	if !removed && targetDBID != "" {
		seenAll = 0
		occIdx = -1
		walk(root)
	}
	if !removed {
		return raw, false
	}
	out, err := json.Marshal(root)
	if err != nil {
		return raw, false
	}
	return out, true
}

func (a *App) removeEmbeddedCollectionBlock(blockID, dbID string, occIdx int) {
	noteID, activeNote := a.currentActiveNote()
	if noteID == "" {
		return
	}
	var curJSON []byte
	if a.noteEditor != nil {
		a.noteEditor.Flush()
		curJSON = a.noteEditor.GetDocumentJSON()
	} else if activeNote != nil {
		curJSON = activeNote.ContentJSON
	}
	prevRaw := append(json.RawMessage(nil), curJSON...)
	nextBytes, changed := removeEmbeddedCollectionInDocJSON(curJSON, dbID, occIdx)
	if !changed {
		return
	}
	nextRaw := json.RawMessage(nextBytes)
	applyDoc := func(raw json.RawMessage, errTitle string) bool {
		if ops := a.st.NoteOps(); ops != nil {
			updated, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
				ContentJSON: &raw,
			})
			if err != nil {
				a.ToastError(errTitle, err.Error())
				return false
			}
			if updated != nil {
				a.mu.Lock()
				if a.activeNoteID == noteID {
					a.activeNote = updated
					a.noteLastSavedJSON = append(json.RawMessage(nil), raw...)
					a.notePendingJSON = append(json.RawMessage(nil), raw...)
					a.noteDirty = false
				}
				a.mu.Unlock()
			}
		}
		if a.noteEditor != nil && a.activeNoteID == noteID {
			a.noteEditor.SetDocument(noteID, raw)
			a.noteExtVer++
		}
		a.st.Invalidate()
		return true
	}
	if !applyDoc(nextRaw, "Failed to remove embedded collection") {
		return
	}
	_ = blockID
	a.ToastUndo("Removed broken collection block", func() {
		applyDoc(prevRaw, "Failed to restore embedded collection")
	})
}

func (a *App) switchEmbeddedCollectionBlock(blockID, oldDBID string, occIdx int, targetDB model.Database) {
	noteID, activeNote := a.currentActiveNote()
	if noteID == "" {
		return
	}
	var curJSON []byte
	if a.noteEditor != nil {
		a.noteEditor.Flush()
		curJSON = a.noteEditor.GetDocumentJSON()
	} else if activeNote != nil {
		curJSON = activeNote.ContentJSON
	}
	prevRaw := append(json.RawMessage(nil), curJSON...)
	prevViewID, hadPrevView := a.colState().embedActiveViews[blockID]
	newTitle := strings.TrimSpace(targetDB.Name)
	if newTitle == "" {
		newTitle = "Untitled"
	}
	nextBytes, changed := rewriteEmbeddedCollectionInDocJSON(curJSON, oldDBID, occIdx, targetDB.ID, newTitle)
	if !changed {
		return
	}
	nextRaw := json.RawMessage(nextBytes)
	applyDoc := func(raw json.RawMessage, errTitle string, restoreView bool) bool {
		if ops := a.st.NoteOps(); ops != nil {
			updated, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
				ContentJSON: &raw,
			})
			if err != nil {
				a.ToastError(errTitle, err.Error())
				return false
			}
			if updated != nil {
				a.mu.Lock()
				if a.activeNoteID == noteID {
					a.activeNote = updated
					a.noteLastSavedJSON = append(json.RawMessage(nil), raw...)
					a.notePendingJSON = append(json.RawMessage(nil), raw...)
					a.noteDirty = false
				}
				a.mu.Unlock()
			}
		}
		if a.noteEditor != nil && a.activeNoteID == noteID {
			a.noteEditor.SetDocument(noteID, raw)
			a.noteExtVer++
		}
		cs := a.colState()
		if restoreView && hadPrevView {
			if cs.embedActiveViews == nil {
				cs.embedActiveViews = make(map[string]string)
			}
			cs.embedActiveViews[blockID] = prevViewID
		} else {
			delete(cs.embedActiveViews, blockID)
		}
		_ = a.st.Refresh(context.Background())
		a.st.Invalidate()
		return true
	}
	if !applyDoc(nextRaw, "Failed to switch embedded collection", false) {
		return
	}
	a.ToastUndo(fmt.Sprintf("Switched to %q", newTitle), func() {
		applyDoc(prevRaw, "Failed to restore embedded collection", true)
	})
}

func (a *App) findNoteDBIDForSnap(snap state.WorkspaceSnapshot, noteID string) string {
	for _, n := range snap.Notes {
		if n.ID == noteID && n.DatabaseID != nil {
			return strings.TrimSpace(*n.DatabaseID)
		}
	}
	if snap.IncludesHidden {
		for _, n := range snap.HiddenNotes {
			if n.ID == noteID && n.DatabaseID != nil {
				return strings.TrimSpace(*n.DatabaseID)
			}
		}
	}
	if n, ok := a.st.FindNoteAny(noteID); ok && n.DatabaseID != nil {
		if snap.IncludesHidden || a.route == RouteHidden || (!n.EffectiveHidden && !n.Hidden) {
			return strings.TrimSpace(*n.DatabaseID)
		}
	}
	return ""
}

// --- Collection Persistence Mutations ---

func (a *App) createCollectionRecordFromView(
	dbID string,
	props []model.PropertyDefinition,
	activeView model.View,
	overridePropID string,
	overrideVal string,
) {
	if defaultTpl, ok := a.defaultCollectionTemplate(a.st.Snapshot(), dbID); ok {
		a.instantiateCollectionTemplateFromView(dbID, defaultTpl.ID, props, activeView, overridePropID, overrideVal)
		return
	}
	a.createBlankCollectionRecordFromView(dbID, props, activeView, overridePropID, overrideVal)
}

func (a *App) createBlankCollectionRecordFromView(
	dbID string,
	props []model.PropertyDefinition,
	activeView model.View,
	overridePropID string,
	overrideVal string,
) {
	ops := a.st.NoteOps()
	if ops == nil || dbID == "" {
		return
	}
	dbIDCopy := dbID
	created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:      "",
		DatabaseID: &dbIDCopy,
	})
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("Failed to create record", err.Error())
		}
		return
	}

	propByID := make(map[string]model.PropertyDefinition, len(props))
	for _, p := range props {
		propByID[p.ID] = p
	}

	resolveOptID := func(prop model.PropertyDefinition, raw string) string {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return ""
		}
		for _, o := range parsePropertyOptionsOrdered(prop.ConfigJSON) {
			if o.ID == trimmed || strings.EqualFold(o.Label, trimmed) {
				return o.ID
			}
		}
		return trimmed
	}

	// Automatically inherit simple positive equality rules from activeView.FilterJSON:
	// - "is" on select / status
	// - "contains" on multi_select
	// - "checked" on checkbox
	filterCfg := parseViewFilterConfig(activeView.FilterJSON)
	if filterCfg.MatchMode != "or" || len(filterCfg.Rules) == 1 {
		multiInherited := make(map[string][]string)
		for _, rule := range filterCfg.Rules {
			if overridePropID != "" && rule.PropID == overridePropID {
				continue
			}
			p, ok := propByID[rule.PropID]
			if !ok {
				continue
			}
			switch p.Type {
			case "select", "status":
				if rule.Op == "is" && strings.TrimSpace(rule.Value) != "" {
					a.saveCollectionCellValue(created.ID, p, resolveOptID(p, rule.Value), false)
				}
			case "multi_select":
				if rule.Op == "contains" && strings.TrimSpace(rule.Value) != "" {
					oid := resolveOptID(p, rule.Value)
					if oid != "" && !slices.Contains(multiInherited[p.ID], oid) {
						multiInherited[p.ID] = append(multiInherited[p.ID], oid)
					}
				}
			case "checkbox":
				if rule.Op == "checked" {
					a.saveCollectionCellValue(created.ID, p, "", true)
				}
			}
		}
		for pid, ids := range multiInherited {
			if p, ok := propByID[pid]; ok && len(ids) > 0 {
				a.saveMultiSelectCellValue(created.ID, p, ids)
			}
		}
	}

	// Apply explicit group override when creating inside a Board column (including "No status" -> "").
	if overridePropID != "" && overrideVal != "" {
		if p, ok := propByID[overridePropID]; ok {
			if p.Type == "multi_select" {
				a.saveMultiSelectCellValue(created.ID, p, []string{resolveOptID(p, overrideVal)})
			} else {
				bVal := overrideVal == "true"
				a.saveCollectionCellValue(created.ID, p, resolveOptID(p, overrideVal), bVal)
			}
		}
	}

	_ = a.st.Refresh(context.Background())
	a.openCollectionSidePeek(created.ID, true)
}
