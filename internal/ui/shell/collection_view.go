package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/editor"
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

type viewSortedRowsKey struct {
	dbID           string
	notesVer       uint64
	propsVer       uint64
	propsVerGlobal uint64
	databasesVer   uint64
	propsSig       uint64
	includesHidden bool
	viewID         string
	filterRulesKey string
	sortRaw        string
}

type viewQueryRowsKey struct {
	dbID           string
	viewID         string
	sortedRowsVer  uint64
	filterRulesKey string
	sortRaw        string
	quickQuery     string
}

type cachedSortedRowsEntry struct {
	rows []noteops.NoteSummary
	ver  uint64
}

type boardBucketsCacheKey struct {
	effectiveRowsVer uint64
	groupByPropID    string
	propsSig         uint64
	hasGroupProp     bool
}

type cachedBoardBuckets struct {
	key        boardBucketsCacheKey
	buckets    map[string][]noteops.NoteSummary
	optIDByVal map[string]string
	ungrouped  []noteops.NoteSummary
}

type calendarBucketsCacheKey struct {
	effectiveRowsVer uint64
	year             int
	month            time.Month
	datePropID       string
}

type cachedCalendarBuckets struct {
	key          calendarBucketsCacheKey
	byDay        map[string][]noteops.NoteSummary
	undatedCount int
}

const (
	maxVirtHeightLRUEntries    = 1024
	maxMiniInlineMathLRU       = 512
	maxDerivedRowsCacheEntries = 32
	maxVirtMapEntries          = 64
	embedExpandedVirtThreshold = 20
	embedExpandedMaxHeight     = float32(560)
)

type boardCardDragPayload struct {
	NoteID string
	DBID   string
}

const maxVirtHeightCacheEntries = 2048

func recordVirtHeight(cache *map[string]float32, key string, h float32) {
	if *cache == nil {
		*cache = make(map[string]float32)
	} else if len(*cache) >= maxVirtHeightCacheEntries {
		if _, exists := (*cache)[key]; !exists {
			clear(*cache)
		}
	}
	(*cache)[key] = h
}

// computePrefixSumWindow computes the [first, last) window and exact top/bottom spacer
// heights for a vertical virtualized list of variable-height items separated by gap,
// where items[first:last] are rendered inside a Column with Gap(gap).
func computePrefixSumWindow(count int, scrollY, viewH, gap float32, overscan int, heightAt func(int) float32) (first, last int, topH, botH float32) {
	if count <= 0 {
		return 0, 0, 0, 0
	}
	if scrollY < 0 {
		scrollY = 0
	}
	viewBot := scrollY + viewH
	visFirst, visLast := 0, count
	foundStart := false
	var y float32
	for i := 0; i < count; i++ {
		stride := heightAt(i)
		if i < count-1 {
			stride += gap
		}
		if !foundStart && y+stride >= scrollY {
			visFirst = i
			foundStart = true
		}
		if foundStart && y > viewBot {
			visLast = i
			break
		}
		y += stride
	}
	if !foundStart {
		visFirst = count - 1
		visLast = count
	}
	first = max(0, visFirst-overscan)
	last = min(count, visLast+overscan)
	if first > last {
		first = last
	}
	for i := 0; i < first; i++ {
		topH += heightAt(i) + gap
	}
	for i := last; i < count; i++ {
		botH += heightAt(i) + gap
	}
	return first, last, topH, botH
}

// heightBIT maintains variable-height item strides (height + gap) in a 1-indexed
// Fenwick tree using float64 accumulation for O(log N) height point updates and
// O(log N) binary-lifting visible window lookups.
type heightBIT struct {
	n        int
	gap      float64
	vals     []float64
	tree     []float64
	total    float64
	gen      uint64
	defH     float32
	extraInt int
}

func (b *heightBIT) reset(n int, gap float32, heightAt func(int) float32) {
	b.n = max(0, n)
	b.gap = max(0, float64(gap))
	if b.n == 0 {
		b.vals = b.vals[:0]
		b.tree = b.tree[:0]
		b.total = 0
		return
	}
	if cap(b.vals) < b.n {
		b.vals = make([]float64, b.n)
	} else {
		b.vals = b.vals[:b.n]
	}
	need := b.n + 1
	if cap(b.tree) < need {
		b.tree = make([]float64, need)
	} else {
		b.tree = b.tree[:need]
		b.tree[0] = 0
	}
	for i := 0; i < b.n; i++ {
		h := float64(heightAt(i))
		if h < 0 {
			h = 0
		}
		b.vals[i] = h
		b.tree[i+1] = h + b.gap
	}
	for i := 1; i <= b.n; i++ {
		if p := i + (i & -i); p <= b.n {
			b.tree[p] += b.tree[i]
		}
	}
	b.total = max(0, b.prefix(b.n)-b.gap)
}

func (b *heightBIT) resetUniform(n int, itemH, gap float32) {
	b.reset(n, gap, func(int) float32 { return itemH })
}

func (b *heightBIT) update(idx int, newH float32) bool {
	if idx < 0 || idx >= b.n {
		return false
	}
	nh := float64(newH)
	if nh < 0 {
		nh = 0
	}
	delta := nh - b.vals[idx]
	if delta == 0 {
		return false
	}
	b.vals[idx] = nh
	for i := idx + 1; i <= b.n; i += i & -i {
		b.tree[i] += delta
	}
	b.total = max(0, b.prefix(b.n)-b.gap)
	return true
}

// prefix returns sum_{i=0}^{k-1} (vals[i] + gap).
func (b *heightBIT) prefix(k int) float64 {
	if k <= 0 {
		return 0
	}
	if k > b.n {
		k = b.n
	}
	var sum float64
	for i := k; i > 0; i -= i & -i {
		sum += b.tree[i]
	}
	return sum
}

// findFirstPrefixGE returns the smallest 0-based index i in [0, b.n-1] such that
// prefix(i+1) >= target, or b.n if none.
func (b *heightBIT) findFirstPrefixGE(target float64) int {
	if target <= 0 {
		return 0
	}
	pos := 0
	var acc float64
	bit := 1
	for bit<<1 <= b.n {
		bit <<= 1
	}
	for bit > 0 {
		next := pos + bit
		if next <= b.n && acc+b.tree[next] < target {
			acc += b.tree[next]
			pos = next
		}
		bit >>= 1
	}
	return pos
}

// findFirstStartGT returns the smallest 0-based index i in [0, b.n] such that
// prefix(i) > target.
func (b *heightBIT) findFirstStartGT(target float64) int {
	if target < 0 {
		return 0
	}
	pos := 0
	var acc float64
	bit := 1
	for bit<<1 <= b.n {
		bit <<= 1
	}
	for bit > 0 {
		next := pos + bit
		if next <= b.n && acc+b.tree[next] <= target {
			acc += b.tree[next]
			pos = next
		}
		bit >>= 1
	}
	return min(b.n, pos+1)
}

func (b *heightBIT) window(scrollY, viewH float32, overscan int) (first, last int, topH, botH float32) {
	if b == nil || b.n <= 0 {
		return 0, 0, 0, 0
	}
	if scrollY < 0 {
		scrollY = 0
	}
	if overscan < 0 {
		overscan = 0
	}
	sy := float64(scrollY)
	viewBot := sy + float64(viewH)
	var visFirst, visLast int
	if sy > b.total {
		visFirst = b.n - 1
		visLast = b.n
	} else {
		visFirst = b.findFirstPrefixGE(sy)
		if visFirst >= b.n {
			visFirst = b.n - 1
			visLast = b.n
		} else {
			visLast = b.findFirstStartGT(viewBot)
			if visLast < visFirst {
				visLast = visFirst
			}
		}
	}
	first = max(0, visFirst-overscan)
	last = min(b.n, visLast+overscan)
	if first > last {
		first = last
	}
	topF := max(0, b.prefix(first))
	botF := max(0, b.prefix(b.n)-b.prefix(last))
	return first, last, float32(topF), float32(botF)
}

// computeHorizontalVisibleWindow computes the visible item range [first, last)
// and exact leading/trailing spacer widths for a horizontal strip starting after
// a pinned left region of width prefixW. When viewportW <= 0 (unmeasured initial
// headless layout pass), all items [0, len(widths)) are returned with zero spacers.
func computeHorizontalVisibleWindow(widths []float32, gap, prefixW, scrollX, viewportW float32, overscan int) (first, last int, leftW, rightW float32) {
	n := len(widths)
	if n == 0 {
		return 0, 0, 0, 0
	}
	if viewportW <= 0 {
		return 0, n, 0, 0
	}
	if scrollX < 0 {
		scrollX = 0
	}
	if overscan < 0 {
		overscan = 0
	}
	visLeft := scrollX - prefixW
	visRight := scrollX + viewportW - prefixW
	visFirst, visLast := 0, n
	foundStart := false
	var x float32
	for i := 0; i < n; i++ {
		w := widths[i]
		if !foundStart && x+w >= visLeft {
			visFirst = i
			foundStart = true
		}
		if foundStart && x > visRight {
			visLast = i
			break
		}
		x += w
		if i < n-1 {
			x += gap
		}
	}
	if !foundStart {
		visFirst = n - 1
		visLast = n
	}
	first = max(0, visFirst-overscan)
	last = min(n, visLast+overscan)
	if first > last {
		first = last
	}
	if first == last {
		for i := 0; i < n; i++ {
			rightW += widths[i]
			if i < n-1 {
				rightW += gap
			}
		}
		return first, last, 0, rightW
	}
	for i := 0; i < first; i++ {
		leftW += widths[i] + gap
	}
	for i := last; i < n; i++ {
		rightW += widths[i] + gap
	}
	return first, last, leftW, rightW
}

// virtHeightLRU is a fixed-capacity O(1) LRU cache storing measured vertical
// heights for a single virtualized Collection view without whole-map clears.
type virtHeightLRUNode struct {
	key        string
	val        float32
	prev, next *virtHeightLRUNode
}

type virtHeightLRU struct {
	cap   int
	items map[string]*virtHeightLRUNode
	head  *virtHeightLRUNode
	tail  *virtHeightLRUNode
}

func newVirtHeightLRU(capacity int) *virtHeightLRU {
	if capacity <= 0 {
		capacity = maxVirtHeightLRUEntries
	}
	return &virtHeightLRU{
		cap:   capacity,
		items: make(map[string]*virtHeightLRUNode, min(capacity, 64)),
	}
}

func (l *virtHeightLRU) Len() int {
	if l == nil {
		return 0
	}
	return len(l.items)
}

func (l *virtHeightLRU) moveToFront(n *virtHeightLRUNode) {
	if l.head == n {
		return
	}
	if n.prev != nil {
		n.prev.next = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	}
	if l.tail == n {
		l.tail = n.prev
	}
	n.prev = nil
	n.next = l.head
	if l.head != nil {
		l.head.prev = n
	}
	l.head = n
	if l.tail == nil {
		l.tail = n
	}
}

func (l *virtHeightLRU) Get(key string) (float32, bool) {
	if l == nil || l.items == nil {
		return 0, false
	}
	n, ok := l.items[key]
	if !ok {
		return 0, false
	}
	l.moveToFront(n)
	return n.val, true
}

func (l *virtHeightLRU) Set(key string, val float32) (prev float32, existed bool) {
	if l == nil {
		return 0, false
	}
	if l.items == nil {
		if l.cap <= 0 {
			l.cap = maxVirtHeightLRUEntries
		}
		l.items = make(map[string]*virtHeightLRUNode, min(l.cap, 64))
	}
	if n, ok := l.items[key]; ok {
		prev = n.val
		n.val = val
		l.moveToFront(n)
		return prev, true
	}
	var n *virtHeightLRUNode
	if len(l.items) >= l.cap && l.tail != nil {
		n = l.tail
		delete(l.items, n.key)
		n.key = key
		n.val = val
		l.moveToFront(n)
	} else {
		n = &virtHeightLRUNode{key: key, val: val, next: l.head}
		if l.head != nil {
			l.head.prev = n
		}
		l.head = n
		if l.tail == nil {
			l.tail = n
		}
	}
	l.items[key] = n
	return 0, false
}

type miniInlineMathKey struct {
	raw      string
	maxRunes int
}

type miniInlineMathLRUNode struct {
	key        miniInlineMathKey
	plain      string
	segs       []miniInlineSeg
	prev, next *miniInlineMathLRUNode
}

type miniInlineMathLRU struct {
	cap   int
	items map[miniInlineMathKey]*miniInlineMathLRUNode
	head  *miniInlineMathLRUNode
	tail  *miniInlineMathLRUNode
}

func newMiniInlineMathLRU(capacity int) *miniInlineMathLRU {
	if capacity <= 0 {
		capacity = maxMiniInlineMathLRU
	}
	return &miniInlineMathLRU{
		cap:   capacity,
		items: make(map[miniInlineMathKey]*miniInlineMathLRUNode, min(capacity, 64)),
	}
}

func (l *miniInlineMathLRU) moveToFront(n *miniInlineMathLRUNode) {
	if l.head == n {
		return
	}
	if n.prev != nil {
		n.prev.next = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	}
	if l.tail == n {
		l.tail = n.prev
	}
	n.prev = nil
	n.next = l.head
	if l.head != nil {
		l.head.prev = n
	}
	l.head = n
	if l.tail == nil {
		l.tail = n
	}
}

func (l *miniInlineMathLRU) getOrParse(raw string, maxRunes int) (string, []miniInlineSeg) {
	k := miniInlineMathKey{raw: raw, maxRunes: maxRunes}
	if n, ok := l.items[k]; ok {
		l.moveToFront(n)
		return n.plain, n.segs
	}
	plain, segs := parseMiniPlainWithInlineMath(raw, maxRunes)
	var n *miniInlineMathLRUNode
	if len(l.items) >= l.cap && l.tail != nil {
		n = l.tail
		delete(l.items, n.key)
		n.key = k
		n.plain = plain
		n.segs = segs
		l.moveToFront(n)
	} else {
		n = &miniInlineMathLRUNode{key: k, plain: plain, segs: segs, next: l.head}
		if l.head != nil {
			l.head.prev = n
		}
		l.head = n
		if l.tail == nil {
			l.tail = n
		}
	}
	l.items[k] = n
	return plain, segs
}

func (cs *collectionViewState) parseMiniPlainCached(raw string, maxRunes int) (string, []miniInlineSeg) {
	if cs.excerptMathLRU == nil {
		cs.excerptMathLRU = newMiniInlineMathLRU(maxMiniInlineMathLRU)
	}
	return cs.excerptMathLRU.getOrParse(raw, maxRunes)
}

func (cs *collectionViewState) getHeightLRU(m *map[string]*virtHeightLRU, key string) *virtHeightLRU {
	if *m == nil {
		*m = make(map[string]*virtHeightLRU, 4)
	}
	if lru := (*m)[key]; lru != nil {
		return lru
	}
	if len(*m) >= maxVirtMapEntries {
		clear(*m)
	}
	lru := newVirtHeightLRU(maxVirtHeightLRUEntries)
	(*m)[key] = lru
	return lru
}

func (cs *collectionViewState) getHeightBIT(m *map[string]*heightBIT, key string) *heightBIT {
	if *m == nil {
		*m = make(map[string]*heightBIT, 4)
	}
	if bit := (*m)[key]; bit != nil {
		return bit
	}
	if len(*m) >= maxVirtMapEntries {
		clear(*m)
	}
	bit := &heightBIT{}
	(*m)[key] = bit
	return bit
}

func (cs *collectionViewState) uniformWindowBIT(m *map[string]*heightBIT, key string, count int, itemH, gap, scrollY, viewH float32, overscan int) (first, last int, topH, botH float32) {
	bit := cs.getHeightBIT(m, key)
	if bit.n != count || bit.defH != itemH || bit.gap != float64(gap) {
		bit.defH = itemH
		bit.resetUniform(count, itemH, gap)
	}
	return bit.window(scrollY, viewH, overscan)
}

func (cs *collectionViewState) getScrollState(m *map[string]*ui.ScrollState, key string) *ui.ScrollState {
	if *m == nil {
		*m = make(map[string]*ui.ScrollState, 4)
	}
	if sc := (*m)[key]; sc != nil {
		return sc
	}
	if len(*m) >= maxVirtMapEntries {
		clear(*m)
	}
	sc := &ui.ScrollState{}
	(*m)[key] = sc
	return sc
}

func (cs *collectionViewState) setViewportDim(m *map[string]float32, key string, val float32) {
	if *m == nil {
		*m = make(map[string]float32, 4)
	} else if len(*m) >= maxVirtMapEntries {
		if _, exists := (*m)[key]; !exists {
			clear(*m)
		}
	}
	(*m)[key] = val
}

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

type editorOverlayReporter interface {
	HasOpenOverlay() bool
	OverlayInteractedThisFrame() bool
}

func (a *App) peekEditorHasOpenOverlay() bool {
	if a == nil || a.peekEditor == nil {
		return false
	}
	if rep, ok := a.peekEditor.(editorOverlayReporter); ok {
		return rep.HasOpenOverlay()
	}
	return false
}

func (a *App) peekEditorHasActiveOrInteractedOverlay() bool {
	if a == nil || a.peekEditor == nil {
		return false
	}
	if rep, ok := a.peekEditor.(editorOverlayReporter); ok {
		return rep.HasOpenOverlay() || rep.OverlayInteractedThisFrame()
	}
	return false
}

// --- Collection Semantic Tag Colors & Property Type Metadata ---

var collectionSemanticPalette = []string{"blue", "green", "amber", "purple", "rose", "slate"}

func nextSemanticColor(cur string) string {
	for i, name := range collectionSemanticPalette {
		if name == cur {
			return collectionSemanticPalette[(i+1)%len(collectionSemanticPalette)]
		}
	}
	return collectionSemanticPalette[0]
}

func newOptionID() string {
	raw := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
	if len(raw) >= 16 {
		return "opt_" + raw[len(raw)-12:]
	}
	return "opt_" + raw
}

type propTypeMeta struct {
	Key   string
	Label string
	Icon  string
}

var collectionPropTypes = []propTypeMeta{
	{Key: "text", Label: "Text", Icon: "type"},
	{Key: "number", Label: "Number", Icon: "sigma"},
	{Key: "select", Label: "Select", Icon: "tag"},
	{Key: "multi_select", Label: "Multi-select", Icon: "tags"},
	{Key: "status", Label: "Status", Icon: "circle-dashed"},
	{Key: "date", Label: "Date", Icon: "calendar"},
	{Key: "checkbox", Label: "Checkbox", Icon: "square-check"},
	{Key: "url", Label: "URL", Icon: "link"},
	{Key: "email", Label: "Email", Icon: "mail"},
	{Key: "phone", Label: "Phone", Icon: "phone"},
	{Key: "created_time", Label: "Created time", Icon: "clock"},
	{Key: "updated_time", Label: "Last edited time", Icon: "history"},
}

func isOptionBasedPropType(t string) bool {
	return t == "select" || t == "multi_select" || t == "status"
}

func defaultStatusDraftOptions() []collectionPropDraftOption {
	return []collectionPropDraftOption{
		{ID: "opt_not_started", Label: "Not started", Color: "slate", Group: model.StatusGroupTodo},
		{ID: "opt_in_progress", Label: "In progress", Color: "blue", Group: model.StatusGroupInProgress},
		{ID: "opt_done", Label: "Done", Color: "green", Group: model.StatusGroupComplete},
	}
}

func inferStatusGroup(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	switch {
	case strings.Contains(l, "done") || strings.Contains(l, "complete") || strings.Contains(l, "finish") || strings.Contains(l, "closed"):
		return model.StatusGroupComplete
	case strings.Contains(l, "not started") || strings.Contains(l, "todo") || strings.Contains(l, "to-do") || strings.Contains(l, "to do") || strings.Contains(l, "backlog"):
		return model.StatusGroupTodo
	default:
		return model.StatusGroupInProgress
	}
}

func effectiveStatusGroup(opt collectionPropDraftOption) string {
	switch strings.TrimSpace(opt.Group) {
	case model.StatusGroupTodo, model.StatusGroupInProgress, model.StatusGroupComplete:
		return strings.TrimSpace(opt.Group)
	default:
		return inferStatusGroup(opt.Label)
	}
}

func propTypeIcon(t string) string {
	for _, m := range collectionPropTypes {
		if m.Key == t {
			return m.Icon
		}
	}
	return "type"
}

func propTypeLabel(t string) string {
	for _, m := range collectionPropTypes {
		if m.Key == t {
			return m.Label
		}
	}
	return "Text"
}

func parsePropertyOptionsOrdered(cfgJSON string) []collectionPropDraftOption {
	raw := strings.TrimSpace(cfgJSON)
	if raw == "" || raw == "{}" {
		return nil
	}
	// First try array format: {"options": [{"id":...,"label":...,"color":...}]}
	var arrForm struct {
		Options []collectionPropDraftOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &arrForm); err == nil && len(arrForm.Options) > 0 {
		for i := range arrForm.Options {
			if arrForm.Options[i].Color == "" {
				arrForm.Options[i].Color = collectionSemanticPalette[i%len(collectionSemanticPalette)]
			}
			if arrForm.Options[i].ID == "" {
				arrForm.Options[i].ID = "opt_" + strconv.Itoa(i+1)
			}
		}
		return arrForm.Options
	}
	// Fallback map format: {"options": {"id": {"id":...,"label":...,"color":...}}}
	var mapForm struct {
		Options map[string]collectionPropDraftOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &mapForm); err == nil && len(mapForm.Options) > 0 {
		out := make([]collectionPropDraftOption, 0, len(mapForm.Options))
		for k, opt := range mapForm.Options {
			if opt.ID == "" {
				opt.ID = k
			}
			if opt.Label == "" {
				opt.Label = k
			}
			if opt.Color == "" {
				opt.Color = "slate"
			}
			out = append(out, opt)
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Label < out[j].Label })
		return out
	}
	return nil
}

func parsePropertyRecordVisibility(cfgJSON string) string {
	raw := strings.TrimSpace(cfgJSON)
	if raw == "" || raw == "{}" {
		return model.PropVisibilityAlwaysShow
	}
	var obj struct {
		Visibility string `json:"visibility"`
	}
	if json.Unmarshal([]byte(raw), &obj) == nil {
		switch strings.TrimSpace(obj.Visibility) {
		case model.PropVisibilityHideWhenEmpty:
			return model.PropVisibilityHideWhenEmpty
		case model.PropVisibilityAlwaysHide:
			return model.PropVisibilityAlwaysHide
		case model.PropVisibilityAlwaysShow:
			return model.PropVisibilityAlwaysShow
		}
	}
	return model.PropVisibilityAlwaysShow
}

func normalizeRecordVisibility(v string) string {
	switch strings.TrimSpace(v) {
	case model.PropVisibilityHideWhenEmpty:
		return model.PropVisibilityHideWhenEmpty
	case model.PropVisibilityAlwaysHide:
		return model.PropVisibilityAlwaysHide
	default:
		return model.PropVisibilityAlwaysShow
	}
}

func encodePropertyConfig(opts []collectionPropDraftOption, visibility string, includeOptions bool) json.RawMessage {
	payload := make(map[string]any, 2)
	if includeOptions {
		if opts == nil {
			opts = []collectionPropDraftOption{}
		}
		payload["options"] = opts
	}
	vis := normalizeRecordVisibility(visibility)
	if vis != model.PropVisibilityAlwaysShow {
		payload["visibility"] = vis
	}
	if len(payload) == 0 {
		return json.RawMessage(`{}`)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b)
}

func encodePropertyOptionsConfig(opts []collectionPropDraftOption) json.RawMessage {
	return encodePropertyConfig(opts, model.PropVisibilityAlwaysShow, true)
}

func decodeMultiSelectIDs(valueJSON string) []string {
	raw := strings.TrimSpace(valueJSON)
	if raw == "" || raw == "null" {
		return nil
	}
	if strings.HasPrefix(raw, "[") {
		var ids []string
		if json.Unmarshal([]byte(raw), &ids) == nil {
			out := make([]string, 0, len(ids))
			seen := make(map[string]struct{}, len(ids))
			for _, id := range ids {
				id = strings.TrimSpace(id)
				if id == "" {
					continue
				}
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
				out = append(out, id)
			}
			return out
		}
	}
	if strings.HasPrefix(raw, "{") {
		var m map[string]struct {
			Present bool `json:"present"`
		}
		if json.Unmarshal([]byte(raw), &m) == nil {
			var ids []string
			for id, entry := range m {
				if entry.Present && strings.TrimSpace(id) != "" {
					ids = append(ids, strings.TrimSpace(id))
				}
			}
			sort.Strings(ids)
			return ids
		}
	}
	var single string
	if json.Unmarshal([]byte(raw), &single) == nil {
		if s := strings.TrimSpace(single); s != "" {
			return []string{s}
		}
	}
	return nil
}

func encodeMultiSelectJSON(ids []string) string {
	clean := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		clean = append(clean, trimmed)
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func formatPropertyTimestamp(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return formatDateTime(ms)
}

// formatDisplayDate renders stored ISO dates ("2026-12-08") in a calm human format ("Dec 8, 2026")
// while leaving empty values, dynamic tokens ("@Today"), or non-ISO strings untouched.
func formatDisplayDate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || isDynamicTodayTemplateVal(s) {
		return s
	}
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t.Format("Jan 2, 2006")
		}
	}
	return s
}

func newRecordTooltip(snap state.WorkspaceSnapshot, dbID string) string {
	if tpl, ok := defaultCollectionTemplateForDB(snap, dbID); ok {
		name := strings.TrimSpace(tpl.Name)
		if name == "" {
			name = "Untitled"
		}
		return fmt.Sprintf("New from %q", truncateRunes(name, 28))
	}
	return "New record"
}

func newRecordTooltipIndexed(dbIdx *dbCollectionIndex) string {
	if dbIdx != nil && dbIdx.hasDefaultTpl {
		name := strings.TrimSpace(dbIdx.defaultTpl.Name)
		if name == "" {
			name = "Untitled"
		}
		return fmt.Sprintf("New from %q", truncateRunes(name, 28))
	}
	return "New record"
}

func formatSortRulesTooltip(sortRules []viewSortRule, props []model.PropertyDefinition) string {
	if len(sortRules) == 0 {
		return "Sort"
	}
	fields := buildCollectionFilterFields(props)
	parts := make([]string, 0, len(sortRules))
	for _, r := range sortRules {
		fm := findFilterFieldMeta(fields, r.PropID)
		dir := "asc"
		if r.Dir == "desc" {
			dir = "desc"
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", fm.Name, dir))
	}
	return "Sorted by " + strings.Join(parts, ", ")
}

func placeholderForPropType(propType string) string {
	switch propType {
	case "number":
		return ""
	case "date":
		return "Pick a date…"
	case "url":
		return "https://…"
	case "email":
		return "name@example.com"
	case "phone":
		return "+1 (555) 000-0000"
	default:
		return "Enter text…"
	}
}

func normalizeOpenableURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "mailto:") {
		if strings.TrimSpace(trimmed[len("mailto:"):]) == "" {
			return ""
		}
		return trimmed
	}
	if strings.HasPrefix(lower, "tel:") {
		if strings.TrimSpace(trimmed[len("tel:"):]) == "" {
			return ""
		}
		return trimmed
	}
	if strings.Contains(lower, "://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return ""
		}
		scheme := strings.ToLower(u.Scheme)
		if (scheme != "http" && scheme != "https") || u.Host == "" {
			return ""
		}
		return u.String()
	}
	// Reject explicit non-http(s) URI schemes without "//" (e.g. javascript:, data:, file:),
	// while still permitting bare host:port shortcuts like localhost:3000.
	if colon := strings.IndexByte(trimmed, ':'); colon > 0 {
		sep := strings.IndexAny(trimmed, "/?#")
		if sep < 0 || colon < sep {
			rest := trimmed[colon+1:]
			isPort := len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9'
			if !isPort {
				return ""
			}
		}
	}
	candidate := "https://" + trimmed
	u, err := url.Parse(candidate)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return candidate
}

func editableBatchProps(props []model.PropertyDefinition) []model.PropertyDefinition {
	var out []model.PropertyDefinition
	for _, p := range props {
		if model.IsComputedTimestampPropType(p.Type) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func isPropertyVisibleOnRecord(prop model.PropertyDefinition, rowVals map[string]model.NotePropertyValue) bool {
	vis := parsePropertyRecordVisibility(prop.ConfigJSON)
	switch vis {
	case model.PropVisibilityAlwaysHide:
		return false
	case model.PropVisibilityHideWhenEmpty:
		switch prop.Type {
		case "created_time", "updated_time":
			return true
		case "multi_select":
			return len(decodeMultiSelectIDs(rowVals[prop.ID].ValueJSON)) > 0
		case "checkbox":
			_, b := decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
			return b
		default:
			txt, _ := decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
			return strings.TrimSpace(txt) != ""
		}
	default:
		return true
	}
}

func isPropertyVisibleOnRecordLookup(prop model.PropertyDefinition, rowID string, dbIdx *dbCollectionIndex, lookup cellLookup) bool {
	vis := ""
	if dbIdx != nil {
		if meta, ok := dbIdx.propMeta[prop.ID]; ok {
			vis = meta.RecordVis
		}
	}
	if vis == "" {
		vis = parsePropertyRecordVisibility(prop.ConfigJSON)
	}
	switch vis {
	case model.PropVisibilityAlwaysHide:
		return false
	case model.PropVisibilityHideWhenEmpty:
		switch prop.Type {
		case "created_time", "updated_time":
			return true
		case "multi_select":
			dv, _ := lookup.get(rowID, prop.ID, prop.Type)
			return len(dv.MultiIDs) > 0
		case "checkbox":
			dv, _ := lookup.get(rowID, prop.ID, prop.Type)
			return dv.Bool
		default:
			dv, _ := lookup.get(rowID, prop.ID, prop.Type)
			return strings.TrimSpace(dv.Text) != ""
		}
	default:
		return true
	}
}

func decodeCellRawValue(propType, valueJSON string) (textVal string, boolVal bool) {
	raw := strings.TrimSpace(valueJSON)
	if raw == "" || raw == "null" {
		return "", false
	}
	switch propType {
	case "checkbox":
		var b bool
		if json.Unmarshal([]byte(raw), &b) == nil {
			return "", b
		}
		return "", raw == "true" || raw == "1"
	case "number":
		var f float64
		if json.Unmarshal([]byte(raw), &f) == nil {
			return strconv.FormatFloat(f, 'f', -1, 64), false
		}
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	default:
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	}
}

func validateAndEncodeCellValueJSON(propType, rawInput string, boolVal bool) (string, error) {
	switch propType {
	case "checkbox":
		if boolVal {
			return "true", nil
		}
		return "false", nil
	case "number":
		trimmed := strings.TrimSpace(rawInput)
		if trimmed == "" {
			return "null", nil
		}
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", fmt.Errorf("%q is not a valid number", trimmed)
		}
		if f == 0 {
			f = 0
		}
		return strconv.FormatFloat(f, 'f', -1, 64), nil
	default:
		b, _ := json.Marshal(strings.TrimSpace(rawInput))
		return string(b), nil
	}
}

func encodeCellValueJSON(propType, rawInput string, boolVal bool) string {
	if encoded, err := validateAndEncodeCellValueJSON(propType, rawInput, boolVal); err == nil {
		return encoded
	}
	return "null"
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

// --- Per-View Property Visibility & Column Width Config (Persisted on model.View.VisiblePropsJSON) ---

const (
	viewSysPropTitle   = "__title__"
	viewSysPropTags    = "__tags__"
	viewSysPropEdited  = "__edited__"
	viewSysPropCreated = "__created__"
)

type viewVisiblePropsConfig struct {
	Hidden       []string           `json:"hidden,omitempty"`
	Shown        []string           `json:"shown,omitempty"`
	ColumnWidths map[string]float32 `json:"columnWidths,omitempty"`
	ColumnOrder  []string           `json:"columnOrder,omitempty"`
}

func orderCollectionPropsForView(view model.View, allProps []model.PropertyDefinition) []model.PropertyDefinition {
	cfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	if len(cfg.ColumnOrder) == 0 || len(allProps) <= 1 {
		return allProps
	}
	byID := make(map[string]model.PropertyDefinition, len(allProps))
	for _, p := range allProps {
		byID[p.ID] = p
	}
	ordered := make([]model.PropertyDefinition, 0, len(allProps))
	seen := make(map[string]bool, len(allProps))
	for _, id := range cfg.ColumnOrder {
		if p, ok := byID[id]; ok && !seen[id] {
			ordered = append(ordered, p)
			seen[id] = true
		}
	}
	for _, p := range allProps {
		if !seen[p.ID] {
			ordered = append(ordered, p)
		}
	}
	return ordered
}

func defaultCollectionColumnWidth(colKey, propType string) float32 {
	switch colKey {
	case viewSysPropTitle:
		return 276
	case viewSysPropTags:
		return 164
	case viewSysPropEdited, viewSysPropCreated:
		return 114
	default:
		switch propType {
		case "checkbox":
			return 108
		case "multi_select":
			return 164
		case "created_time", "updated_time":
			return 132
		default:
			return 144
		}
	}
}

func defaultEmbeddedCollectionColumnWidth(colKey, propType string) float32 {
	switch colKey {
	case viewSysPropTitle:
		return 212
	case viewSysPropTags:
		return 156
	case viewSysPropEdited, viewSysPropCreated:
		return 108
	default:
		switch propType {
		case "checkbox":
			return 96
		case "multi_select":
			return 156
		case "created_time", "updated_time":
			return 126
		default:
			return 128
		}
	}
}

func clampCollectionColumnWidth(colKey, propType string, w float32) float32 {
	if w <= 0 {
		return defaultCollectionColumnWidth(colKey, propType)
	}
	switch colKey {
	case viewSysPropTitle:
		return min(max(w, 180), 680)
	case viewSysPropEdited, viewSysPropCreated:
		return min(max(w, 100), 320)
	default:
		return min(max(w, 100), 520)
	}
}

func parseViewVisiblePropsConfig(rawJSON string) viewVisiblePropsConfig {
	raw := strings.TrimSpace(rawJSON)
	if !strings.HasPrefix(raw, "{") {
		return viewVisiblePropsConfig{}
	}
	var cfg viewVisiblePropsConfig
	if json.Unmarshal([]byte(raw), &cfg) != nil {
		return viewVisiblePropsConfig{}
	}
	return cfg
}

func resolveCollectionColumnWidth(
	cs *collectionViewState,
	view model.View,
	colWidths map[string]float32,
	colKey string,
	propType string,
) float32 {
	if cs != nil && view.ID != "" && cs.resizingViewID == view.ID && cs.resizingColKey == colKey {
		return clampCollectionColumnWidth(colKey, propType, cs.resizingLiveW)
	}
	if w, ok := colWidths[colKey]; ok && w > 0 {
		return clampCollectionColumnWidth(colKey, propType, w)
	}
	return defaultCollectionColumnWidth(colKey, propType)
}

func isSelectLikePropType(t string) bool {
	return t == "select" || t == "status"
}

func parseViewVisibleState(
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
) (visibleProps []model.PropertyDefinition, hiddenSet map[string]bool, showTags bool, showEdited bool, showCreated bool) {
	hiddenSet = make(map[string]bool)
	showTags = false // Opt-in system column backed by workspace global #tags
	showEdited = sysProps.Edited
	showCreated = sysProps.Created

	raw := strings.TrimSpace(view.VisiblePropsJSON)
	if raw == "" || raw == "[]" || raw == "{}" || raw == "null" {
		visibleProps = append(visibleProps, allProps...)
		return visibleProps, hiddenSet, showTags, showEdited, showCreated
	}

	if strings.HasPrefix(raw, "{") {
		var cfg viewVisiblePropsConfig
		if json.Unmarshal([]byte(raw), &cfg) == nil {
			orderedAll := orderCollectionPropsForView(view, allProps)
			for _, id := range cfg.Hidden {
				hiddenSet[id] = true
			}
			shownSet := make(map[string]bool, len(cfg.Shown))
			for _, id := range cfg.Shown {
				shownSet[id] = true
			}
			for _, p := range orderedAll {
				if !hiddenSet[p.ID] {
					visibleProps = append(visibleProps, p)
				}
			}
			if hiddenSet[viewSysPropTags] {
				showTags = false
			} else if shownSet[viewSysPropTags] {
				showTags = true
			}
			if hiddenSet[viewSysPropEdited] {
				showEdited = false
			} else if shownSet[viewSysPropEdited] {
				showEdited = true
			}
			if hiddenSet[viewSysPropCreated] {
				showCreated = false
			} else if shownSet[viewSysPropCreated] {
				showCreated = true
			}
			return visibleProps, hiddenSet, showTags, showEdited, showCreated
		}
	}

	if strings.HasPrefix(raw, "[") {
		var legacyIDs []string
		if json.Unmarshal([]byte(raw), &legacyIDs) == nil {
			if len(legacyIDs) == 0 {
				visibleProps = append(visibleProps, allProps...)
				return visibleProps, hiddenSet, showTags, showEdited, showCreated
			}
			allow := make(map[string]bool, len(legacyIDs))
			for _, id := range legacyIDs {
				allow[id] = true
			}
			for _, p := range allProps {
				if allow[p.ID] {
					visibleProps = append(visibleProps, p)
				} else {
					hiddenSet[p.ID] = true
				}
			}
			showTags = allow[viewSysPropTags]
			showEdited = allow[viewSysPropEdited]
			showCreated = allow[viewSysPropCreated]
			return visibleProps, hiddenSet, showTags, showEdited, showCreated
		}
	}

	visibleProps = append(visibleProps, allProps...)
	return visibleProps, hiddenSet, showTags, showEdited, showCreated
}

func buildViewVisiblePropsCfg(
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	hiddenSet map[string]bool,
	showTags bool,
	showEdited bool,
	showCreated bool,
	colWidths map[string]float32,
	colOrder []string,
) json.RawMessage {
	var cfg viewVisiblePropsConfig
	for _, p := range allProps {
		if hiddenSet[p.ID] {
			cfg.Hidden = append(cfg.Hidden, p.ID)
		}
	}
	if showTags {
		cfg.Shown = append(cfg.Shown, viewSysPropTags)
	}
	if !showEdited && sysProps.Edited {
		cfg.Hidden = append(cfg.Hidden, viewSysPropEdited)
	} else if showEdited && !sysProps.Edited {
		cfg.Shown = append(cfg.Shown, viewSysPropEdited)
	}
	if !showCreated && sysProps.Created {
		cfg.Hidden = append(cfg.Hidden, viewSysPropCreated)
	} else if showCreated && !sysProps.Created {
		cfg.Shown = append(cfg.Shown, viewSysPropCreated)
	}
	if len(colWidths) > 0 {
		cfg.ColumnWidths = make(map[string]float32, len(colWidths))
		for k, v := range colWidths {
			if v > 0 {
				cfg.ColumnWidths[k] = float32(math.Round(float64(v)))
			}
		}
	}
	if len(colOrder) > 0 {
		cfg.ColumnOrder = append([]string(nil), colOrder...)
	}
	if len(cfg.Hidden) == 0 && len(cfg.Shown) == 0 && len(cfg.ColumnWidths) == 0 && len(cfg.ColumnOrder) == 0 {
		return json.RawMessage(`[]`)
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return json.RawMessage(b)
}

func (a *App) ensureRealView(db model.Database, view model.View) (model.View, bool) {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return view, false
	}
	if view.ID != "" && view.ID != "default-table" && !strings.HasPrefix(view.ID, "embed-default-") {
		return view, true
	}
	dbCopy := db.ID
	vType := strings.TrimSpace(view.ViewType)
	if vType == "" {
		vType = "table"
	}
	vName := strings.TrimSpace(view.Name)
	if vName == "" {
		vName = defaultViewTypeName(vType)
	}
	in := noteops.CreateViewInput{
		DatabaseID: &dbCopy,
		Name:       vName,
		ViewType:   vType,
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
			a.ToastError("Failed to create view", err.Error())
		}
		return view, false
	}
	cs := a.colState()
	if blockID, ok := strings.CutPrefix(view.ID, "embed-default-"); ok && blockID != "" {
		cs.embedActiveViews[blockID] = created.ID
	} else {
		cs.activeViewID = created.ID
	}
	if cs.viewMenuTargetView == view.ID {
		cs.viewMenuTargetView = created.ID
	}
	if cs.filterOpen {
		for k, v := range cs.filterDrafts {
			if rest, ok := strings.CutPrefix(k, view.ID+":"); ok {
				cs.filterDrafts[created.ID+":"+rest] = v
				delete(cs.filterDrafts, k)
			}
		}
	}
	return *created, true
}

func (a *App) saveViewVisiblePropsJSON(db model.Database, view model.View, rawJSON json.RawMessage) {
	ops := a.st.NoteOps()
	if ops == nil || view.ID == "" {
		return
	}
	if view.ID == "default-table" || strings.HasPrefix(view.ID, "embed-default-") {
		view.VisiblePropsJSON = string(rawJSON)
		if _, ok := a.ensureRealView(db, view); !ok {
			return
		}
	} else {
		if _, err := ops.UpdateViewVisibleProps(context.Background(), view.ID, rawJSON); err != nil {
			a.ToastError("Failed to update view properties", err.Error())
			return
		}
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) toggleViewPropertyVisibility(
	db model.Database,
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	propKey string,
) {
	if a.st.NoteOps() == nil || view.ID == "" {
		return
	}
	_, hiddenSet, showTags, showEdited, showCreated := parseViewVisibleState(view, sysProps, allProps)
	existingCfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	switch propKey {
	case viewSysPropTags:
		showTags = !showTags
	case viewSysPropEdited:
		showEdited = !showEdited
	case viewSysPropCreated:
		showCreated = !showCreated
	default:
		if hiddenSet[propKey] {
			delete(hiddenSet, propKey)
		} else {
			hiddenSet[propKey] = true
		}
	}
	rawJSON := buildViewVisiblePropsCfg(sysProps, allProps, hiddenSet, showTags, showEdited, showCreated, existingCfg.ColumnWidths, existingCfg.ColumnOrder)
	a.saveViewVisiblePropsJSON(db, view, rawJSON)
}

func (a *App) moveViewPropertyOrder(
	db model.Database,
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	propID string,
	delta int,
) {
	if a.st.NoteOps() == nil || view.ID == "" || propID == "" || delta == 0 {
		return
	}
	ordered := orderCollectionPropsForView(view, allProps)
	idx := -1
	for i, p := range ordered {
		if p.ID == propID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	nextIdx := idx + delta
	if nextIdx < 0 || nextIdx >= len(ordered) {
		return
	}
	ordered[idx], ordered[nextIdx] = ordered[nextIdx], ordered[idx]
	nextOrder := make([]string, len(ordered))
	for i, p := range ordered {
		nextOrder[i] = p.ID
	}
	_, hiddenSet, showTags, showEdited, showCreated := parseViewVisibleState(view, sysProps, allProps)
	existingCfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	rawJSON := buildViewVisiblePropsCfg(sysProps, allProps, hiddenSet, showTags, showEdited, showCreated, existingCfg.ColumnWidths, nextOrder)
	a.saveViewVisiblePropsJSON(db, view, rawJSON)
}

func (a *App) toggleCollectionRowSelection(rowID string, orderedRows []noteops.NoteSummary, shiftHeld bool) {
	cs := a.colState()
	if rowID == "" {
		return
	}
	if shiftHeld && cs.lastSelectedRowID != "" && cs.lastSelectedRowID != rowID {
		startIdx, endIdx := -1, -1
		for i, r := range orderedRows {
			if r.ID == cs.lastSelectedRowID {
				startIdx = i
			}
			if r.ID == rowID {
				endIdx = i
			}
		}
		if startIdx >= 0 && endIdx >= 0 {
			if startIdx > endIdx {
				startIdx, endIdx = endIdx, startIdx
			}
			for i := startIdx; i <= endIdx; i++ {
				cs.selectedRows[orderedRows[i].ID] = true
			}
			cs.lastSelectedRowID = rowID
			a.st.Invalidate()
			return
		}
	}
	if cs.selectedRows[rowID] {
		delete(cs.selectedRows, rowID)
	} else {
		cs.selectedRows[rowID] = true
	}
	cs.lastSelectedRowID = rowID
	a.st.Invalidate()
}

func (a *App) persistViewColumnWidth(
	db model.Database,
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	colKey string,
	propType string,
	width float32,
) {
	if a.st.NoteOps() == nil || view.ID == "" || colKey == "" {
		return
	}
	_, hiddenSet, showTags, showEdited, showCreated := parseViewVisibleState(view, sysProps, allProps)
	existingCfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	widths := make(map[string]float32, len(existingCfg.ColumnWidths)+1)
	for k, v := range existingCfg.ColumnWidths {
		if v > 0 {
			widths[k] = v
		}
	}
	widths[colKey] = clampCollectionColumnWidth(colKey, propType, width)
	rawJSON := buildViewVisiblePropsCfg(sysProps, allProps, hiddenSet, showTags, showEdited, showCreated, widths, existingCfg.ColumnOrder)
	a.saveViewVisiblePropsJSON(db, view, rawJSON)
}

// --- Data Query Helpers for Active Collection ---

func collectionPropsForDB(snap state.WorkspaceSnapshot, dbID string) []model.PropertyDefinition {
	var out []model.PropertyDefinition
	for _, p := range snap.Properties {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID {
			continue
		}
		if p.DatabaseID != nil && *p.DatabaseID == dbID {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func collectionViewsForDB(snap state.WorkspaceSnapshot, dbID string) []model.View {
	var out []model.View
	for _, v := range snap.Views {
		if v.DeletedAt != nil {
			continue
		}
		if v.DatabaseID != nil && *v.DatabaseID == dbID {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func collectionRowsForDB(snap state.WorkspaceSnapshot, dbID string) []noteops.NoteSummary {
	var out []noteops.NoteSummary
	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		if n.DatabaseID != nil && *n.DatabaseID == dbID {
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func buildPropValueMap(snap state.WorkspaceSnapshot) map[string]map[string]model.NotePropertyValue {
	res := make(map[string]map[string]model.NotePropertyValue)
	for _, pv := range snap.PropertyValues {
		if pv.DeletedAt != nil {
			continue
		}
		m, ok := res[pv.NoteID]
		if !ok {
			m = make(map[string]model.NotePropertyValue)
			res[pv.NoteID] = m
		}
		m[pv.PropertyID] = pv
	}
	return res
}

func (a *App) cachedPropValueMap(snap state.WorkspaceSnapshot) map[string]map[string]model.NotePropertyValue {
	return a.workspaceIdx(snap).getPropValueMap(snap)
}

// canonicalFilterRulesKey encodes only the row-filtering semantics of viewFilterConfig
// (MatchMode and effective Rules), deliberately stripping UI-only layout keys
// (collapsedCols, hideEmptyCols, groupBy, calendarDateProp) so layout toggles do not
// invalidate cached filtered/sorted row pipelines.
func canonicalFilterRulesKey(cfg viewFilterConfig) string {
	if len(cfg.Rules) == 0 {
		return ""
	}
	var b strings.Builder
	wrote := false
	for _, r := range cfg.Rules {
		if !isFilterRuleEffective(r) {
			continue
		}
		if !wrote {
			mode := strings.ToLower(strings.TrimSpace(cfg.MatchMode))
			if mode != "or" {
				mode = "and"
			}
			b.WriteString(mode)
			wrote = true
		}
		op := strings.TrimSpace(r.Op)
		val := strings.TrimSpace(r.Value)
		b.WriteByte('|')
		b.WriteString(strconv.Itoa(len(r.PropID)))
		b.WriteByte(':')
		b.WriteString(r.PropID)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(len(op)))
		b.WriteByte(':')
		b.WriteString(op)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(len(val)))
		b.WriteByte(':')
		b.WriteString(val)
	}
	return b.String()
}

func viewSortedRowsCacheKey(
	snap state.WorkspaceSnapshot,
	idx *workspaceIndex,
	dbIdx *dbCollectionIndex,
	activeView model.View,
	filterCfg viewFilterConfig,
) viewSortedRowsKey {
	var propsVerGlobal, propsSig uint64
	if idx != nil {
		propsVerGlobal = idx.propsVerGlobal
	}
	dbID := ""
	if dbIdx != nil {
		dbID = dbIdx.dbID
		propsSig = dbIdx.propsSig
	}
	return viewSortedRowsKey{
		dbID:           dbID,
		notesVer:       snap.NotesVer,
		propsVer:       snap.PropsVerByDB[dbID],
		propsVerGlobal: propsVerGlobal,
		databasesVer:   snap.DatabasesVer,
		propsSig:       propsSig,
		includesHidden: snap.IncludesHidden,
		viewID:         activeView.ID,
		filterRulesKey: canonicalFilterRulesKey(filterCfg),
		sortRaw:        activeView.SortJSON,
	}
}

func (a *App) cachedViewSortedRowsWithVer(
	snap state.WorkspaceSnapshot,
	idx *workspaceIndex,
	dbIdx *dbCollectionIndex,
	activeView model.View,
	filterCfg viewFilterConfig,
	sortRules []viewSortRule,
) ([]noteops.NoteSummary, uint64) {
	cs := a.colState()
	cacheable := snap.Version > 0 && idx != nil && idx.canReuseDBIdx && dbIdx != nil
	var key viewSortedRowsKey
	if cacheable {
		key = viewSortedRowsCacheKey(snap, idx, dbIdx, activeView, filterCfg)
		if entry, ok := cs.cachedViewRows[key]; ok {
			return entry.rows, entry.ver
		}
	}
	filtered := filterCollectionRowsDB(dbIdx.rows, dbIdx.props, nil, filterCfg, dbIdx)
	var rows []noteops.NoteSummary
	if len(sortRules) == 0 {
		// dbIdx.rows is already canonically sorted strictly once by CreatedAt ASC, ID ASC.
		rows = filtered
	} else {
		rows = sortCollectionRowsDB(filtered, dbIdx.props, nil, sortRules, dbIdx)
	}
	if !cacheable {
		return rows, 0
	}
	cs.nextDerivedVer++
	ver := cs.nextDerivedVer
	if cs.cachedViewRows == nil {
		cs.cachedViewRows = make(map[viewSortedRowsKey]cachedSortedRowsEntry, 4)
	} else if len(cs.cachedViewRows) >= maxDerivedRowsCacheEntries {
		for k := range cs.cachedViewRows {
			if k.notesVer != snap.NotesVer || k.includesHidden != snap.IncludesHidden {
				delete(cs.cachedViewRows, k)
			}
		}
		if len(cs.cachedViewRows) >= maxDerivedRowsCacheEntries {
			clear(cs.cachedViewRows)
		}
	}
	cs.cachedViewRows[key] = cachedSortedRowsEntry{rows: rows, ver: ver}
	return rows, ver
}

func (a *App) cachedViewQueryRows(
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	viewID string,
	filterCfg viewFilterConfig,
	sortRaw string,
	quickQuery string,
	sortedRows []noteops.NoteSummary,
	sortedVer uint64,
) ([]noteops.NoteSummary, uint64) {
	q := strings.TrimSpace(quickQuery)
	if q == "" || len(sortedRows) == 0 {
		return sortedRows, sortedVer
	}
	cs := a.colState()
	cacheable := snap.Version > 0 && sortedVer > 0 && dbIdx != nil
	var key viewQueryRowsKey
	if cacheable {
		key = viewQueryRowsKey{
			dbID:           dbIdx.dbID,
			viewID:         viewID,
			sortedRowsVer:  sortedVer,
			filterRulesKey: canonicalFilterRulesKey(filterCfg),
			sortRaw:        sortRaw,
			quickQuery:     q,
		}
		if entry, ok := cs.cachedQueryRows[key]; ok {
			return entry.rows, entry.ver
		}
	}
	var props []model.PropertyDefinition
	if dbIdx != nil {
		props = dbIdx.props
	}
	out := filterCollectionRowsByQueryDB(dbIdx, sortedRows, props, q)
	if !cacheable {
		return out, 0
	}
	cs.nextDerivedVer++
	ver := cs.nextDerivedVer
	if cs.cachedQueryRows == nil {
		cs.cachedQueryRows = make(map[viewQueryRowsKey]cachedSortedRowsEntry, 4)
	} else if len(cs.cachedQueryRows) >= maxDerivedRowsCacheEntries {
		clear(cs.cachedQueryRows)
	}
	cs.cachedQueryRows[key] = cachedSortedRowsEntry{rows: out, ver: ver}
	return out, ver
}

func (a *App) cachedViewSortedRows(
	snap state.WorkspaceSnapshot,
	dbID string,
	activeView model.View,
	_ []noteops.NoteSummary,
	_ []model.PropertyDefinition,
	_ map[string]map[string]model.NotePropertyValue,
	filterCfg viewFilterConfig,
	sortRules []viewSortRule,
) []noteops.NoteSummary {
	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, dbID)
	rows, _ := a.cachedViewSortedRowsWithVer(snap, idx, dbIdx, activeView, filterCfg, sortRules)
	return rows
}

// --- Universal Per-View Multi-Condition Filter & Multi-Rule Sort (FilterJSON & SortJSON) ---

type viewFilterRule struct {
	ID     string `json:"id"`
	PropID string `json:"prop"`  // "__title__", "__created__", "__edited__", or PropertyDefinition.ID
	Op     string `json:"op"`    // "contains", "not_contains", "is", "is_not", "starts_with", "eq", "neq", "gt", "lt", "gte", "lte", "before", "after", "checked", "unchecked", "is_empty", "is_not_empty"
	Value  string `json:"value"` // scalar string, option ID/label, numeric string, or YYYY-MM-DD
}

type viewFilterConfig struct {
	GroupBy          string           `json:"groupBy,omitempty"`
	HideEmptyCols    bool             `json:"hideEmptyCols,omitempty"`
	CollapsedCols    []string         `json:"collapsedCols,omitempty"`
	CalendarDateProp string           `json:"calendarDateProp,omitempty"`
	MatchMode        string           `json:"match,omitempty"` // "and" (default) | "or"
	Rules            []viewFilterRule `json:"rules,omitempty"`
}

type viewSortRule struct {
	PropID string `json:"prop"` // "__title__" | "__edited__" | "__created__" | propID
	Dir    string `json:"dir"`  // "asc" | "desc"
}

type filterFieldMeta struct {
	ID         string
	Name       string
	Kind       string // text | url | email | phone | select | status | multi_select | number | date | created_time | updated_time | checkbox
	Icon       string
	ConfigJSON string
}

type filterOpMeta struct {
	Key   string
	Label string
}

func newFilterRuleID() string {
	raw := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
	if len(raw) >= 12 {
		return "fr_" + raw[len(raw)-10:]
	}
	return "fr_" + raw
}

func parseViewFilterConfig(rawJSON string) viewFilterConfig {
	raw := strings.TrimSpace(rawJSON)
	if raw == "" || raw == "{}" || raw == "[]" || raw == "null" {
		return viewFilterConfig{MatchMode: "and"}
	}
	var cfg viewFilterConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return viewFilterConfig{MatchMode: "and"}
	}
	if strings.ToLower(strings.TrimSpace(cfg.MatchMode)) == "or" {
		cfg.MatchMode = "or"
	} else {
		cfg.MatchMode = "and"
	}
	for i := range cfg.Rules {
		if strings.TrimSpace(cfg.Rules[i].ID) == "" {
			cfg.Rules[i].ID = fmt.Sprintf("fr_%d", i+1)
		}
	}
	return cfg
}

func encodeViewFilterConfig(cfg viewFilterConfig) json.RawMessage {
	out := viewFilterConfig{
		GroupBy:          strings.TrimSpace(cfg.GroupBy),
		HideEmptyCols:    cfg.HideEmptyCols,
		CollapsedCols:    cfg.CollapsedCols,
		CalendarDateProp: strings.TrimSpace(cfg.CalendarDateProp),
		Rules:            cfg.Rules,
	}
	if strings.ToLower(strings.TrimSpace(cfg.MatchMode)) == "or" {
		out.MatchMode = "or"
	} else if len(out.Rules) > 0 {
		out.MatchMode = "and"
	}
	if out.GroupBy == "" && !out.HideEmptyCols && len(out.CollapsedCols) == 0 && out.CalendarDateProp == "" && len(out.Rules) == 0 {
		return json.RawMessage(`{}`)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b)
}

func parseViewSortRules(rawJSON string) []viewSortRule {
	raw := strings.TrimSpace(rawJSON)
	if raw == "" || raw == "[]" || raw == "{}" || raw == "null" {
		return nil
	}
	var rules []viewSortRule
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return nil
	}
	out := make([]viewSortRule, 0, len(rules))
	for _, r := range rules {
		pid := strings.TrimSpace(r.PropID)
		if pid == "" {
			continue
		}
		dir := "asc"
		if strings.ToLower(strings.TrimSpace(r.Dir)) == "desc" {
			dir = "desc"
		}
		out = append(out, viewSortRule{PropID: pid, Dir: dir})
	}
	return out
}

func encodeViewSortRules(rules []viewSortRule) json.RawMessage {
	if len(rules) == 0 {
		return json.RawMessage(`[]`)
	}
	b, err := json.Marshal(rules)
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return json.RawMessage(b)
}

func buildCollectionFilterFields(props []model.PropertyDefinition) []filterFieldMeta {
	out := make([]filterFieldMeta, 0, len(props)+4)
	out = append(out, filterFieldMeta{
		ID:   viewSysPropTitle,
		Name: "Name",
		Kind: "text",
		Icon: "file-text",
	})
	hasCustomTags := false
	hasCustomCreated := false
	hasCustomEdited := false
	for _, p := range props {
		if strings.EqualFold(strings.TrimSpace(p.Name), "Tags") {
			hasCustomTags = true
		}
		if p.Type == "created_time" && strings.EqualFold(strings.TrimSpace(p.Name), "Created time") {
			hasCustomCreated = true
		}
		if p.Type == "updated_time" && strings.EqualFold(strings.TrimSpace(p.Name), "Last edited time") {
			hasCustomEdited = true
		}
		out = append(out, filterFieldMeta{
			ID:         p.ID,
			Name:       p.Name,
			Kind:       p.Type,
			Icon:       propTypeIcon(p.Type),
			ConfigJSON: p.ConfigJSON,
		})
	}
	tagsLbl := "Tags"
	if hasCustomTags {
		tagsLbl = "Tags (global)"
	}
	createdLbl := "Created time"
	if hasCustomCreated {
		createdLbl = "Created (system)"
	}
	editedLbl := "Last edited time"
	if hasCustomEdited {
		editedLbl = "Last edited (system)"
	}
	out = append(out,
		filterFieldMeta{
			ID:   viewSysPropTags,
			Name: tagsLbl,
			Kind: "tags",
			Icon: "hash",
		},
		filterFieldMeta{
			ID:   viewSysPropCreated,
			Name: createdLbl,
			Kind: "created_time",
			Icon: "clock",
		},
		filterFieldMeta{
			ID:   viewSysPropEdited,
			Name: editedLbl,
			Kind: "updated_time",
			Icon: "history",
		},
	)
	return out
}

func findFilterFieldMeta(fields []filterFieldMeta, propID string) filterFieldMeta {
	for _, f := range fields {
		if f.ID == propID {
			return f
		}
	}
	if len(fields) > 0 {
		return fields[0]
	}
	return filterFieldMeta{ID: viewSysPropTitle, Name: "Name", Kind: "text", Icon: "file-text"}
}

func filterOpsForKind(kind string) []filterOpMeta {
	switch kind {
	case "select", "status":
		return []filterOpMeta{
			{Key: "is", Label: "is"},
			{Key: "is_not", Label: "is not"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	case "multi_select", "tags":
		return []filterOpMeta{
			{Key: "contains", Label: "contains"},
			{Key: "not_contains", Label: "does not contain"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	case "number":
		return []filterOpMeta{
			{Key: "eq", Label: "="},
			{Key: "neq", Label: "≠"},
			{Key: "gt", Label: ">"},
			{Key: "lt", Label: "<"},
			{Key: "gte", Label: "≥"},
			{Key: "lte", Label: "≤"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	case "date", "created_time", "updated_time":
		return []filterOpMeta{
			{Key: "is", Label: "is"},
			{Key: "before", Label: "is before"},
			{Key: "after", Label: "is after"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	case "checkbox":
		return []filterOpMeta{
			{Key: "checked", Label: "is checked"},
			{Key: "unchecked", Label: "is unchecked"},
		}
	default:
		// text, url, email, phone, __title__
		return []filterOpMeta{
			{Key: "contains", Label: "contains"},
			{Key: "not_contains", Label: "does not contain"},
			{Key: "is", Label: "is"},
			{Key: "is_not", Label: "is not"},
			{Key: "starts_with", Label: "starts with"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	}
}

func defaultFilterOpForKind(kind string) string {
	ops := filterOpsForKind(kind)
	if len(ops) > 0 {
		return ops[0].Key
	}
	return "contains"
}

func filterOpLabel(kind, op string) string {
	for _, m := range filterOpsForKind(kind) {
		if m.Key == op {
			return m.Label
		}
	}
	return op
}

func isUnaryFilterOp(op string) bool {
	switch op {
	case "is_empty", "is_not_empty", "checked", "unchecked":
		return true
	default:
		return false
	}
}

func isFilterRuleEffective(r viewFilterRule) bool {
	if strings.TrimSpace(r.PropID) == "" || strings.TrimSpace(r.Op) == "" {
		return false
	}
	if isUnaryFilterOp(r.Op) {
		return true
	}
	return strings.TrimSpace(r.Value) != ""
}

func countEffectiveFilterRules(cfg viewFilterConfig) int {
	n := 0
	for _, r := range cfg.Rules {
		if isFilterRuleEffective(r) {
			n++
		}
	}
	return n
}

func hasEffectiveFilters(cfg viewFilterConfig) bool {
	return countEffectiveFilterRules(cfg) > 0
}

func normalizeFilterDateKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[:10]
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006/01/02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return s
}

func selectOptionMatchesFilter(opts []collectionPropDraftOption, cellRaw, wantRaw string) bool {
	c := strings.TrimSpace(cellRaw)
	w := strings.TrimSpace(wantRaw)
	if c == "" || w == "" {
		return false
	}
	if strings.EqualFold(c, w) {
		return true
	}
	var cellID, cellLbl, wantID, wantLbl string
	for _, o := range opts {
		if o.ID == c || strings.EqualFold(o.Label, c) {
			cellID = o.ID
			cellLbl = o.Label
		}
		if o.ID == w || strings.EqualFold(o.Label, w) {
			wantID = o.ID
			wantLbl = o.Label
		}
	}
	if cellID != "" && wantID != "" && cellID == wantID {
		return true
	}
	if cellLbl != "" && wantLbl != "" && strings.EqualFold(cellLbl, wantLbl) {
		return true
	}
	return false
}

type preparedFilterRule struct {
	propID      string
	op          string
	want        string
	wantLower   string
	wantDateKey string
	wantTag     string
	wantNum     float64
	wantNumOK   bool
	hasProp     bool
	dbPropIdx   int
	prop        model.PropertyDefinition
	opts        []collectionPropDraftOption
}

func evalPreparedFilterRule(
	row noteops.NoteSummary,
	rowVals map[string]model.NotePropertyValue,
	dbIdx *dbCollectionIndex,
	rowIdx int,
	pr *preparedFilterRule,
) bool {
	getDecoded := func(propID string) decodedCellVal {
		if rowIdx >= 0 && pr.dbPropIdx >= 0 {
			return dbIdx.decodedCellAt(rowIdx, pr.dbPropIdx)
		}
		dv, _ := dbIdx.decodedCell(row.ID, propID)
		return dv
	}
	useDecoded := dbIdx != nil
	op := pr.op
	want := pr.want

	evalText := func(raw string) bool {
		trimmed := strings.TrimSpace(raw)
		switch op {
		case "is_empty":
			return trimmed == ""
		case "is_not_empty":
			return trimmed != ""
		}
		vl := strings.ToLower(trimmed)
		wl := pr.wantLower
		switch op {
		case "contains":
			return strings.Contains(vl, wl)
		case "not_contains":
			return !strings.Contains(vl, wl)
		case "is", "eq":
			return vl == wl
		case "is_not", "neq":
			return vl != wl
		case "starts_with":
			return strings.HasPrefix(vl, wl)
		default:
			return true
		}
	}

	evalDate := func(dateKey string) bool {
		switch op {
		case "is_empty":
			return dateKey == ""
		case "is_not_empty":
			return dateKey != ""
		}
		if pr.wantDateKey == "" {
			return true
		}
		if dateKey == "" {
			return false
		}
		switch op {
		case "is", "eq":
			return dateKey == pr.wantDateKey
		case "before", "lt":
			return dateKey < pr.wantDateKey
		case "after", "gt":
			return dateKey > pr.wantDateKey
		default:
			return true
		}
	}

	switch pr.propID {
	case viewSysPropTitle:
		return evalText(row.Title)
	case viewSysPropTags:
		switch op {
		case "is_empty":
			return len(row.Tags) == 0
		case "is_not_empty":
			return len(row.Tags) > 0
		}
		if pr.wantTag == "" {
			return true
		}
		hasTag := false
		for _, t := range row.Tags {
			if strings.EqualFold(strings.TrimSpace(strings.TrimLeft(t, "#")), pr.wantTag) {
				hasTag = true
				break
			}
		}
		if op == "not_contains" {
			return !hasTag
		}
		return hasTag
	case viewSysPropCreated:
		return evalDate(formatDayKey(row.CreatedAt))
	case viewSysPropEdited:
		return evalDate(formatDayKey(row.UpdatedAt))
	}

	if !pr.hasProp {
		return true
	}
	prop := pr.prop

	switch prop.Type {
	case "created_time":
		return evalDate(formatDayKey(row.CreatedAt))
	case "updated_time":
		return evalDate(formatDayKey(row.UpdatedAt))
	case "date":
		var txt string
		if useDecoded {
			txt = getDecoded(prop.ID).Text
		} else {
			txt, _ = decodeCellRawValue("date", rowVals[prop.ID].ValueJSON)
		}
		return evalDate(normalizeFilterDateKey(txt))
	case "checkbox":
		var b bool
		if useDecoded {
			b = getDecoded(prop.ID).Bool
		} else {
			_, b = decodeCellRawValue("checkbox", rowVals[prop.ID].ValueJSON)
		}
		switch op {
		case "checked":
			return b
		case "unchecked":
			return !b
		case "is":
			return (want == "true" && b) || (want == "false" && !b)
		default:
			return true
		}
	case "select", "status":
		var txt string
		if useDecoded {
			txt = getDecoded(prop.ID).Text
		} else {
			txt, _ = decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
		}
		trimmed := strings.TrimSpace(txt)
		switch op {
		case "is_empty":
			return trimmed == ""
		case "is_not_empty":
			return trimmed != ""
		}
		matched := selectOptionMatchesFilter(pr.opts, trimmed, want)
		if op == "is_not" || op == "neq" {
			return !matched
		}
		return matched
	case "multi_select":
		var ids []string
		if useDecoded {
			ids = getDecoded(prop.ID).MultiIDs
		} else {
			ids = decodeMultiSelectIDs(rowVals[prop.ID].ValueJSON)
		}
		switch op {
		case "is_empty":
			return len(ids) == 0
		case "is_not_empty":
			return len(ids) > 0
		}
		hasOpt := false
		for _, id := range ids {
			if selectOptionMatchesFilter(pr.opts, id, want) {
				hasOpt = true
				break
			}
		}
		if op == "not_contains" {
			return !hasOpt
		}
		return hasOpt
	case "number":
		var txt string
		if useDecoded {
			txt = getDecoded(prop.ID).Text
		} else {
			txt, _ = decodeCellRawValue("number", rowVals[prop.ID].ValueJSON)
		}
		trimmed := strings.TrimSpace(txt)
		switch op {
		case "is_empty":
			return trimmed == ""
		case "is_not_empty":
			return trimmed != ""
		}
		if !pr.wantNumOK {
			return true
		}
		gotNum, errGot := strconv.ParseFloat(trimmed, 64)
		if trimmed == "" || errGot != nil {
			return op == "neq" || op == "is_not"
		}
		switch op {
		case "eq", "is":
			return gotNum == pr.wantNum
		case "neq", "is_not":
			return gotNum != pr.wantNum
		case "gt":
			return gotNum > pr.wantNum
		case "lt":
			return gotNum < pr.wantNum
		case "gte":
			return gotNum >= pr.wantNum
		case "lte":
			return gotNum <= pr.wantNum
		default:
			return true
		}
	default:
		// text, url, email, phone
		var txt string
		if useDecoded {
			txt = getDecoded(prop.ID).Text
		} else {
			txt, _ = decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
		}
		return evalText(txt)
	}
}

func filterCollectionRows(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	cfg viewFilterConfig,
) []noteops.NoteSummary {
	return filterCollectionRowsDB(rows, props, valMap, cfg, nil)
}

func filterCollectionRowsDB(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	cfg viewFilterConfig,
	dbIdx *dbCollectionIndex,
) []noteops.NoteSummary {
	if len(cfg.Rules) == 0 {
		return rows
	}
	var propByID map[string]model.PropertyDefinition
	if dbIdx != nil && dbIdx.propByID != nil {
		propByID = dbIdx.propByID
	} else {
		propByID = make(map[string]model.PropertyDefinition, len(props))
		for _, p := range props {
			propByID[p.ID] = p
		}
	}
	var parsedOptsCache map[string][]collectionPropDraftOption
	prepared := make([]preparedFilterRule, 0, len(cfg.Rules))
	for _, r := range cfg.Rules {
		if !isFilterRuleEffective(r) {
			continue
		}
		op := strings.TrimSpace(r.Op)
		want := strings.TrimSpace(r.Value)
		pr := preparedFilterRule{
			propID:      r.PropID,
			op:          op,
			want:        want,
			wantLower:   strings.ToLower(want),
			wantDateKey: normalizeFilterDateKey(want),
			wantTag:     strings.TrimSpace(strings.TrimLeft(want, "#")),
			dbPropIdx:   -1,
		}
		if p, ok := propByID[r.PropID]; ok {
			pr.hasProp = true
			pr.prop = p
			if dbIdx != nil {
				pr.dbPropIdx = dbIdx.propIndex(p.ID)
			}
			if p.Type == "number" && op != "is_empty" && op != "is_not_empty" {
				if num, err := strconv.ParseFloat(want, 64); err == nil {
					pr.wantNum = num
					pr.wantNumOK = true
				}
			} else if isOptionBasedPropType(p.Type) && op != "is_empty" && op != "is_not_empty" {
				if dbIdx != nil {
					if meta, okm := dbIdx.propMeta[p.ID]; okm && meta.HasOptions {
						pr.opts = meta.Options
					}
				}
				if pr.opts == nil {
					if parsedOptsCache == nil {
						parsedOptsCache = make(map[string][]collectionPropDraftOption, 4)
					}
					opts, cached := parsedOptsCache[p.ID]
					if !cached {
						opts = parsePropertyOptionsOrdered(p.ConfigJSON)
						parsedOptsCache[p.ID] = opts
					}
					pr.opts = opts
				}
			}
		}
		prepared = append(prepared, pr)
	}
	if len(prepared) == 0 {
		return rows
	}
	isOR := strings.ToLower(strings.TrimSpace(cfg.MatchMode)) == "or"
	out := make([]noteops.NoteSummary, 0, len(rows))
	sameSlice := dbIdx != nil && len(rows) == len(dbIdx.rows) && len(rows) > 0 && &rows[0] == &dbIdx.rows[0]
	for i, row := range rows {
		var rowVals map[string]model.NotePropertyValue
		rowIdx := -1
		if dbIdx != nil {
			if sameSlice {
				rowIdx = i
			} else {
				rowIdx = dbIdx.rowIndex(row.ID)
			}
		} else {
			rowVals = valMap[row.ID]
		}
		matched := !isOR
		for pi := range prepared {
			ok := evalPreparedFilterRule(row, rowVals, dbIdx, rowIdx, &prepared[pi])
			if isOR {
				if ok {
					matched = true
					break
				}
			} else if !ok {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, row)
		}
	}
	return out
}

type colSortKeyKind uint8

const (
	colSortNone colSortKeyKind = iota
	colSortTitle
	colSortStrEmptyLast
	colSortInt
	colSortBool
	colSortNumEmptyLast
)

type colSortKey struct {
	empty bool
	str   string
	raw   string
	i64   int64
	f64   float64
	f64OK bool
	b     bool
}

type preparedSortRule struct {
	propID    string
	desc      bool
	kind      colSortKeyKind
	dbPropIdx int
	prop      model.PropertyDefinition
	hasMeta   bool
	meta      parsedPropMeta
	opts      []collectionPropDraftOption
}

func sortCollectionRows(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	sortRules []viewSortRule,
) []noteops.NoteSummary {
	return sortCollectionRowsDB(rows, props, valMap, sortRules, nil)
}

func sortCollectionRowsDB(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	sortRules []viewSortRule,
	dbIdx *dbCollectionIndex,
) []noteops.NoteSummary {
	if len(rows) <= 1 {
		return append([]noteops.NoteSummary(nil), rows...)
	}
	if len(sortRules) == 0 {
		out := append([]noteops.NoteSummary(nil), rows...)
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].CreatedAt != out[j].CreatedAt {
				return out[i].CreatedAt < out[j].CreatedAt
			}
			return out[i].ID < out[j].ID
		})
		return out
	}

	var propByID map[string]model.PropertyDefinition
	if dbIdx != nil && dbIdx.propByID != nil {
		propByID = dbIdx.propByID
	} else {
		propByID = make(map[string]model.PropertyDefinition, len(props))
		for _, p := range props {
			propByID[p.ID] = p
		}
	}
	useDecoded := dbIdx != nil
	var fallbackOpts map[string][]collectionPropDraftOption

	ruleCount := len(sortRules)
	prepRules := make([]preparedSortRule, ruleCount)
	for ri, sr := range sortRules {
		pr := preparedSortRule{
			propID:    sr.PropID,
			desc:      sr.Dir == "desc",
			dbPropIdx: -1,
		}
		switch sr.PropID {
		case viewSysPropTitle:
			pr.kind = colSortTitle
		case viewSysPropTags:
			pr.kind = colSortStrEmptyLast
		case viewSysPropCreated, viewSysPropEdited:
			pr.kind = colSortInt
		default:
			if p, ok := propByID[sr.PropID]; ok {
				pr.prop = p
				if useDecoded {
					pr.dbPropIdx = dbIdx.propIndex(p.ID)
				}
				switch p.Type {
				case "created_time", "updated_time":
					pr.kind = colSortInt
				case "checkbox":
					pr.kind = colSortBool
				case "number":
					pr.kind = colSortNumEmptyLast
				case "select", "status", "multi_select":
					pr.kind = colSortStrEmptyLast
					if useDecoded {
						if m, okm := dbIdx.propMeta[p.ID]; okm && m.HasOptions {
							pr.meta = m
							pr.hasMeta = true
						}
					}
					if !pr.hasMeta {
						if fallbackOpts == nil {
							fallbackOpts = make(map[string][]collectionPropDraftOption, 4)
						}
						opts, ok2 := fallbackOpts[p.ID]
						if !ok2 {
							opts = parsePropertyOptionsOrdered(p.ConfigJSON)
							fallbackOpts[p.ID] = opts
						}
						pr.opts = opts
					}
				default:
					pr.kind = colSortStrEmptyLast
				}
			}
		}
		prepRules[ri] = pr
	}

	// Schwartzian transform: decode and normalize sort keys ONCE per row before sorting.
	keys := make([]colSortKey, len(rows)*ruleCount)
	var msLbls []string
	sameSlice := useDecoded && len(rows) == len(dbIdx.rows) && &rows[0] == &dbIdx.rows[0]
	for rowIdx, row := range rows {
		dbRowIdx := -1
		var rowVals map[string]model.NotePropertyValue
		if useDecoded {
			if sameSlice {
				dbRowIdx = rowIdx
			} else {
				dbRowIdx = dbIdx.rowIndex(row.ID)
			}
		} else {
			rowVals = valMap[row.ID]
		}
		base := rowIdx * ruleCount
		for ri := range prepRules {
			pr := &prepRules[ri]
			var k colSortKey
			switch pr.propID {
			case viewSysPropTitle:
				k.str = strings.ToLower(strings.TrimSpace(row.Title))
				k.raw = row.Title
			case viewSysPropTags:
				if len(row.Tags) == 0 {
					k.empty = true
				} else {
					k.str = strings.ToLower(strings.Join(row.Tags, ","))
				}
			case viewSysPropCreated:
				k.i64 = row.CreatedAt
			case viewSysPropEdited:
				k.i64 = row.UpdatedAt
			default:
				if pr.kind == colSortNone {
					break
				}
				p := pr.prop
				var dv decodedCellVal
				if useDecoded {
					if dbRowIdx >= 0 && pr.dbPropIdx >= 0 {
						dv = dbIdx.decodedCellAt(dbRowIdx, pr.dbPropIdx)
					} else {
						dv, _ = dbIdx.decodedCell(row.ID, p.ID)
					}
				}
				switch p.Type {
				case "created_time":
					k.i64 = row.CreatedAt
				case "updated_time":
					k.i64 = row.UpdatedAt
				case "checkbox":
					if useDecoded {
						k.b = dv.Bool
					} else {
						_, k.b = decodeCellRawValue("checkbox", rowVals[p.ID].ValueJSON)
					}
				case "number":
					var txt string
					if useDecoded {
						txt = dv.Text
					} else {
						txt, _ = decodeCellRawValue("number", rowVals[p.ID].ValueJSON)
					}
					txt = strings.TrimSpace(txt)
					if txt == "" {
						k.empty = true
					} else {
						k.raw = txt
						if f, err := strconv.ParseFloat(txt, 64); err == nil {
							k.f64 = f
							k.f64OK = true
						}
					}
				case "date":
					var txt string
					if useDecoded {
						txt = dv.Text
					} else {
						txt, _ = decodeCellRawValue("date", rowVals[p.ID].ValueJSON)
					}
					d := normalizeFilterDateKey(txt)
					if d == "" {
						k.empty = true
					} else {
						k.str = d
					}
				case "select", "status":
					var lbl string
					if useDecoded && pr.hasMeta {
						lbl = dv.DisplayText
					} else {
						var txt string
						if useDecoded {
							txt = dv.Text
						} else {
							txt, _ = decodeCellRawValue(p.Type, rowVals[p.ID].ValueJSON)
						}
						if pr.hasMeta {
							lbl, _ = pr.meta.resolveDisplay(txt)
						} else {
							lbl, _ = resolveSelectOptionDisplay(pr.opts, txt)
						}
					}
					if lbl == "" {
						k.empty = true
					} else {
						k.str = strings.ToLower(lbl)
					}
				case "multi_select":
					if useDecoded && pr.hasMeta {
						if len(dv.MultiIDs) == 0 {
							k.empty = true
						} else {
							msLbls = msLbls[:0]
							for _, b := range dv.MultiBadges {
								if b.Label != "" {
									msLbls = append(msLbls, strings.ToLower(b.Label))
								}
							}
							k.str = strings.Join(msLbls, ",")
						}
					} else {
						var ids []string
						if useDecoded {
							ids = dv.MultiIDs
						} else {
							ids = decodeMultiSelectIDs(rowVals[p.ID].ValueJSON)
						}
						if len(ids) == 0 {
							k.empty = true
						} else {
							msLbls = msLbls[:0]
							for _, id := range ids {
								var l string
								if pr.hasMeta {
									l, _ = pr.meta.resolveDisplay(id)
								} else {
									l, _ = resolveSelectOptionDisplay(pr.opts, id)
								}
								if l != "" {
									msLbls = append(msLbls, strings.ToLower(l))
								}
							}
							k.str = strings.Join(msLbls, ",")
						}
					}
				default:
					var txt string
					if useDecoded {
						txt = dv.Text
					} else {
						txt, _ = decodeCellRawValue(p.Type, rowVals[p.ID].ValueJSON)
					}
					txt = strings.TrimSpace(txt)
					if txt == "" {
						k.empty = true
					} else {
						k.str = strings.ToLower(txt)
					}
				}
			}
			keys[base+ri] = k
		}
	}

	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		ia, ib := order[i], order[j]
		baseA, baseB := ia*ruleCount, ib*ruleCount
		for ri := range prepRules {
			pr := &prepRules[ri]
			if pr.kind == colSortNone {
				continue
			}
			ka, kb := &keys[baseA+ri], &keys[baseB+ri]
			var cmp int
			switch pr.kind {
			case colSortTitle:
				if ka.str != kb.str {
					cmp = strings.Compare(ka.str, kb.str)
				} else {
					cmp = strings.Compare(ka.raw, kb.raw)
				}
			case colSortStrEmptyLast:
				if ka.empty != kb.empty {
					return !ka.empty
				}
				if !ka.empty {
					cmp = strings.Compare(ka.str, kb.str)
				}
			case colSortInt:
				if ka.i64 < kb.i64 {
					cmp = -1
				} else if ka.i64 > kb.i64 {
					cmp = 1
				}
			case colSortBool:
				if ka.b != kb.b {
					if !ka.b {
						cmp = -1
					} else {
						cmp = 1
					}
				}
			case colSortNumEmptyLast:
				if ka.empty != kb.empty {
					return !ka.empty
				}
				if !ka.empty {
					if ka.f64OK && kb.f64OK {
						if ka.f64 < kb.f64 {
							cmp = -1
						} else if ka.f64 > kb.f64 {
							cmp = 1
						}
					} else {
						cmp = strings.Compare(ka.raw, kb.raw)
					}
				}
			}
			if cmp != 0 {
				if pr.desc {
					return cmp > 0
				}
				return cmp < 0
			}
		}
		ra, rb := &rows[ia], &rows[ib]
		if ra.CreatedAt != rb.CreatedAt {
			return ra.CreatedAt < rb.CreatedAt
		}
		return ra.ID < rb.ID
	})

	out := make([]noteops.NoteSummary, len(rows))
	for i, src := range order {
		out[i] = rows[src]
	}
	return out
}

func (a *App) saveViewFilterConfig(db model.Database, view model.View, cfg viewFilterConfig) {
	_ = a.saveViewFilterConfigOK(db, view, cfg)
}

func (a *App) saveViewFilterConfigOK(db model.Database, view model.View, cfg viewFilterConfig) bool {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return false
	}
	raw := encodeViewFilterConfig(cfg)
	if view.ID == "default-table" || strings.HasPrefix(view.ID, "embed-default-") {
		view.FilterJSON = string(raw)
		if _, ok := a.ensureRealView(db, view); !ok {
			return false
		}
		_ = a.st.Refresh(context.Background())
		return true
	}
	if _, err := ops.UpdateView(context.Background(), view.ID, noteops.UpdateViewInput{
		FilterJSON: &raw,
	}); err != nil {
		a.ToastError("Failed to save view filter", err.Error())
		return false
	}
	_ = a.st.Refresh(context.Background())
	return true
}

func mergeCollectionFilterDrafts(drafts map[string]string, viewID string, cfg *viewFilterConfig) bool {
	if len(drafts) == 0 || cfg == nil {
		return false
	}
	changed := false
	for i := range cfg.Rules {
		dk := viewID + ":" + cfg.Rules[i].ID
		if draft, ok := drafts[dk]; ok && draft != cfg.Rules[i].Value {
			cfg.Rules[i].Value = draft
			changed = true
		}
	}
	return changed
}

func (a *App) flushPendingFilterDrafts() {
	cs := a.colState()
	if len(cs.filterDrafts) == 0 || cs.filterActiveDB.ID == "" {
		return
	}
	db := cs.filterActiveDB
	activeView := cs.filterActiveView
	if latest, ok := a.st.FindDatabaseAny(db.ID); ok {
		db = latest
	}
	next := parseViewFilterConfig(activeView.FilterJSON)
	for _, v := range collectionViewsForDB(a.st.Snapshot(), db.ID) {
		if v.ID == activeView.ID {
			activeView = v
			next = parseViewFilterConfig(v.FilterJSON)
			break
		}
	}
	if mergeCollectionFilterDrafts(cs.filterDrafts, activeView.ID, &next) {
		a.saveViewFilterConfig(db, activeView, next)
	}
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

func (a *App) clearViewFilters(db model.Database, view model.View) {
	prevCfg := parseViewFilterConfig(view.FilterJSON)
	prevRules := append([]viewFilterRule(nil), prevCfg.Rules...)
	cfg := prevCfg
	cfg.Rules = nil
	cfg.MatchMode = "and"
	if !a.saveViewFilterConfigOK(db, view, cfg) {
		return
	}
	clear(a.colState().filterDrafts)
	if len(prevRules) > 0 {
		prevCfg.Rules = prevRules
		dbCopy := db
		viewCopy := view
		a.ToastUndo("Cleared filter rules", func() {
			a.saveViewFilterConfig(dbCopy, viewCopy, prevCfg)
		})
	}
}

func (a *App) saveViewSortRules(db model.Database, view model.View, rules []viewSortRule) {
	_ = a.saveViewSortRulesOK(db, view, rules)
}

func (a *App) saveViewSortRulesOK(db model.Database, view model.View, rules []viewSortRule) bool {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return false
	}
	raw := encodeViewSortRules(rules)
	if view.ID == "default-table" || strings.HasPrefix(view.ID, "embed-default-") {
		view.SortJSON = string(raw)
		if _, ok := a.ensureRealView(db, view); !ok {
			return false
		}
		_ = a.st.Refresh(context.Background())
		return true
	}
	if _, err := ops.UpdateView(context.Background(), view.ID, noteops.UpdateViewInput{
		SortJSON: &raw,
	}); err != nil {
		a.ToastError("Failed to save view sort", err.Error())
		return false
	}
	_ = a.st.Refresh(context.Background())
	return true
}

func (a *App) clearViewSorts(db model.Database, view model.View) {
	prevRules := parseViewSortRules(view.SortJSON)
	if !a.saveViewSortRulesOK(db, view, nil) {
		return
	}
	if len(prevRules) > 0 {
		rulesCopy := append([]viewSortRule(nil), prevRules...)
		dbCopy := db
		viewCopy := view
		a.ToastUndo("Cleared sort rules", func() {
			a.saveViewSortRules(dbCopy, viewCopy, rulesCopy)
		})
	}
}

func filterCollectionRowsByQueryDB(
	dbIdx *dbCollectionIndex,
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	query string,
) []noteops.NoteSummary {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || len(rows) == 0 {
		return rows
	}
	out := make([]noteops.NoteSummary, 0, len(rows))
	var propIdxBuf [32]int
	propIdxs := propIdxBuf[:0]
	if dbIdx != nil {
		for _, p := range props {
			propIdxs = append(propIdxs, dbIdx.propIndex(p.ID))
		}
	}
	for _, r := range rows {
		if strings.Contains(strings.ToLower(r.Title), q) || strings.Contains(strings.ToLower(r.Excerpt), q) {
			out = append(out, r)
			continue
		}
		matched := false
		for _, tag := range r.Tags {
			if strings.Contains(strings.ToLower(tag), q) {
				matched = true
				break
			}
		}
		if !matched && dbIdx != nil {
			dbRowIdx := dbIdx.rowIndex(r.ID)
			for i, p := range props {
				var dv decodedCellVal
				var ok bool
				if dbRowIdx >= 0 && propIdxs[i] >= 0 {
					dv = dbIdx.decodedCellAt(dbRowIdx, propIdxs[i])
					ok = dv.HasValue
				} else {
					dv, ok = dbIdx.decodedCell(r.ID, p.ID)
				}
				if !ok {
					continue
				}
				if dv.Text != "" && strings.Contains(strings.ToLower(dv.Text), q) {
					matched = true
					break
				}
				if (p.Type == "select" || p.Type == "status") && dv.DisplayText != "" && strings.Contains(strings.ToLower(dv.DisplayText), q) {
					matched = true
					break
				}
				if p.Type == "multi_select" {
					for _, b := range dv.MultiBadges {
						if b.Label != "" && strings.Contains(strings.ToLower(b.Label), q) {
							matched = true
							break
						}
					}
					if matched {
						break
					}
				}
			}
		}
		if matched {
			out = append(out, r)
		}
	}
	return out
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

		// Floating Structured Side-Peek Overlay Drawer (Record or Collection Template Editor)
		if cs.editingTemplateID != "" && cs.tplEditDBID != "" {
			if tplDB, ok := a.findDatabaseForSnap(snap, cs.tplEditDBID); ok {
				tplDBIdx := idx.ensureDBIndex(snap, tplDB.ID)
				a.renderCollectionTemplateSidePeek(c, snap, prefs, tplDB, tplDBIdx.props)
			}
		} else if cs.peekNoteID != "" {
			a.renderCollectionSidePeek(c, snap, prefs, dbIdx, db, sysProps, props, lookup)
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

// --- Flush Full-Width Resizable Mote Table (100% width even with 0 properties, per-view column widths) ---

func (a *App) renderColumnResizeHandle(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	colKey string,
	colLabel string,
	propType string,
	curW float32,
	showAffordance bool,
) {
	cs := a.colState()
	handle := ui.Box(c).Key("col-resize-" + colKey).
		Label("Resize column: " + colLabel).
		Width(6).
		Shrink(0).
		FillHeight().
		Cursor(ui.CursorResizeEW)
	hBounds := handle.Bounds()
	handle.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			cs.resizingViewID = activeView.ID
			cs.resizingColKey = colKey
			cs.resizingStartX = hBounds.X + ev.X
			cs.resizingStartW = curW
			cs.resizingLiveW = curW
			a.st.Invalidate()
			return true
		case ui.InputPointerMove:
			if cs.resizingViewID != activeView.ID || cs.resizingColKey != colKey {
				return false
			}
			winX := hBounds.X + ev.X
			nextW := clampCollectionColumnWidth(colKey, propType, cs.resizingStartW+(winX-cs.resizingStartX))
			if nextW != cs.resizingLiveW {
				cs.resizingLiveW = nextW
				a.st.Invalidate()
			}
			return true
		case ui.InputPointerUp:
			if cs.resizingViewID != activeView.ID || cs.resizingColKey != colKey {
				return false
			}
			finalW := clampCollectionColumnWidth(colKey, propType, cs.resizingLiveW)
			cs.resizingViewID = ""
			cs.resizingColKey = ""
			if !ev.Canceled {
				a.persistViewColumnWidth(db, activeView, sysProps, allProps, colKey, propType, finalW)
			}
			a.st.Invalidate()
			return true
		}
		return false
	})

	activeDrag := cs.resizingViewID == activeView.ID && cs.resizingColKey == colKey
	hovered := handle.Hovered()
	handle.Children(func() {
		if activeDrag || hovered {
			ui.Row(c).Fill().Center().Children(func() {
				ui.Box(c).Width(2).FillHeight().Radius(1).Background(design.ColorBrandAccent())
			})
		} else if showAffordance {
			ui.Row(c).Fill().Center().Children(func() {
				ui.Box(c).Width(1).Height(16).Background(design.ColorBorder())
			})
		}
	})
}

func (a *App) toggleViewSystemHeaderSort(db model.Database, view model.View, propKey string) {
	rules := parseViewSortRules(view.SortJSON)
	initDir := "asc"
	if propKey == viewSysPropEdited || propKey == viewSysPropCreated {
		initDir = "desc"
	}
	if len(rules) > 0 && rules[0].PropID == propKey {
		nextDir := "desc"
		if rules[0].Dir == "desc" {
			nextDir = "asc"
		}
		next := append([]viewSortRule(nil), rules...)
		next[0].Dir = nextDir
		a.saveViewSortRules(db, view, next)
		return
	}
	next := []viewSortRule{{PropID: propKey, Dir: initDir}}
	for _, r := range rules {
		if r.PropID != propKey {
			next = append(next, r)
		}
	}
	a.saveViewSortRules(db, view, next)
}

func (a *App) stepCollectionTableCell(dbID, rowID, currentPropID string, delta int) bool {
	return a.stepCollectionTableCellForBlock(dbID, a.colState().tableStepBlockID, rowID, currentPropID, delta)
}

func (a *App) stepCollectionTableCellForBlock(dbID, blockID, rowID, currentPropID string, delta int) bool {
	cs := a.colState()
	stepDBID := cs.tableStepDBID
	stepRowIDs := cs.tableStepRowIDs
	stepPropIDs := cs.tableStepPropIDs
	stepPropMap := cs.tableStepPropMap
	stepLookup := cs.tableStepLookup
	stepRowTitles := cs.tableStepRowTitles
	if ctx, ok := cs.tableStepByBlock[blockID]; ok && ctx != nil {
		stepDBID = ctx.dbID
		stepRowIDs = ctx.rowIDs
		stepPropIDs = ctx.propIDs
		stepPropMap = ctx.propMap
		stepLookup = ctx.lookup
		stepRowTitles = ctx.rowTitles
	}
	if stepDBID != dbID || len(stepRowIDs) == 0 || len(stepPropIDs) == 0 {
		return false
	}
	rowIdx := slices.Index(stepRowIDs, rowID)
	colIdx := slices.Index(stepPropIDs, currentPropID)
	if rowIdx < 0 || colIdx < 0 {
		return false
	}
	nextRowIdx := rowIdx
	nextColIdx := colIdx + delta
	if nextColIdx >= len(stepPropIDs) {
		if nextRowIdx+1 >= len(stepRowIDs) {
			return false
		}
		nextRowIdx++
		nextColIdx = 0
	} else if nextColIdx < 0 {
		if nextRowIdx-1 < 0 {
			return false
		}
		nextRowIdx--
		nextColIdx = len(stepPropIDs) - 1
	}

	targetRowID := stepRowIDs[nextRowIdx]
	targetPropID := stepPropIDs[nextColIdx]
	a.closeCollectionPopovers()
	cs.tableStepBlockID = blockID
	cs.editingBlockID = blockID
	cs.editingRowID = ""
	cs.editingPropID = ""
	cs.tableStepScrollKey = cellRectKey{blockID: blockID, rowID: targetRowID, propID: targetPropID}

	if targetPropID == "__title__" {
		cs.editingRowID = targetRowID
		cs.editingPropID = "__title__"
		cs.editingText = stepRowTitles[targetRowID]
		cs.editingFocus = true
		a.st.Invalidate()
		return true
	}
	if targetPropID == viewSysPropTags {
		anchor := cs.lookupCellRect(cellRectKey{blockID: blockID, rowID: targetRowID, propID: viewSysPropTags})
		a.openMultiSelectCellPopover(dbID, targetRowID, viewSysPropTags, anchor)
		cs.multiSelectBlockID = blockID
		return true
	}

	prop, ok := stepPropMap[targetPropID]
	if !ok {
		return false
	}
	anchor := cs.lookupCellRect(cellRectKey{blockID: blockID, rowID: targetRowID, propID: prop.ID})
	dv, _ := stepLookup.get(targetRowID, prop.ID, prop.Type)
	textVal := dv.Text
	switch prop.Type {
	case "checkbox":
		cs.editingRowID = targetRowID
		cs.editingPropID = prop.ID
		cs.editingText = ""
		cs.editingFocus = true
		a.st.Invalidate()
	case "select", "status":
		a.openSelectCellPopover(dbID, targetRowID, prop.ID, anchor)
		cs.selectCellBlockID = blockID
	case "multi_select":
		a.openMultiSelectCellPopover(dbID, targetRowID, prop.ID, anchor)
		cs.multiSelectBlockID = blockID
	case "date":
		a.openDatePickerPopover("cell", dbID, targetRowID, prop.ID, "", textVal, anchor)
		cs.datePickerBlockID = blockID
	default:
		cs.editingRowID = targetRowID
		cs.editingPropID = prop.ID
		cs.editingText = textVal
		cs.editingFocus = true
		a.st.Invalidate()
	}
	return true
}

func (a *App) stepCollectionTableCellFromPopover(dbID, rowID, propID string, delta int) bool {
	cs := a.colState()
	if cs.peekNoteID != "" || cs.editingTemplateID != "" {
		return false
	}
	if rowID == "" || strings.HasPrefix(rowID, templateEditRowPrefix) {
		return false
	}
	blk := cs.tableStepBlockID
	if cs.selectCellRow == rowID && cs.selectCellProp == propID {
		blk = cs.selectCellBlockID
	} else if cs.multiSelectRow == rowID && cs.multiSelectProp == propID {
		blk = cs.multiSelectBlockID
	} else if cs.datePickerOpen && cs.datePickerRowID == rowID && cs.datePickerPropID == propID {
		blk = cs.datePickerBlockID
	}
	return a.stepCollectionTableCellForBlock(dbID, blk, rowID, propID, delta)
}

type tableScrollColKind uint8

const (
	tableColCustom tableScrollColKind = iota
	tableColTags
	tableColEdited
	tableColCreated
)

type tableScrollColSpec struct {
	kind    tableScrollColKind
	propIdx int
	dbPIdx  int
	width   float32
	propID  string
}

type tableRenderColors struct {
	uiFont      string
	fg          ui.Color
	muted       ui.Color
	placeholder ui.Color
	link        ui.Color
	accent      ui.Color
	destructive ui.Color
	surfaceCard ui.Color
	cardBorder  ui.Color
	surfaceRim  ui.Color
	accentSoft  ui.Color
	washHover   ui.Color
	fieldPH     ui.Color
	caret       ui.Color
	selection   ui.Color
}

func (a *App) renderCollectionTable(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	showTags bool,
	showEdited bool,
	showCreated bool,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	totalRows int,
	valMap map[string]map[string]model.NotePropertyValue,
	isEmbedded bool,
) {
	dbIdx := a.workspaceIdx(snap).ensureDBIndex(snap, db.ID)
	lookup := newDBCellLookup(dbIdx)
	if valMap != nil {
		lookup = newMapCellLookup(valMap)
		lookup.dbIdx = dbIdx
	}
	a.renderCollectionTableForBlock(c, snap, prefs, dbIdx, db, activeView, sysProps, showTags, showEdited, showCreated, allProps, visibleProps, rows, totalRows, lookup, isEmbedded, "", 0, 0, false, 0)
}

func (a *App) renderCollectionTableWithViewport(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	showTags bool,
	showEdited bool,
	showCreated bool,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	totalRows int,
	valMap map[string]map[string]model.NotePropertyValue,
	isEmbedded bool,
	embedViewportW float32,
) {
	dbIdx := a.workspaceIdx(snap).ensureDBIndex(snap, db.ID)
	lookup := newDBCellLookup(dbIdx)
	if valMap != nil {
		lookup = newMapCellLookup(valMap)
		lookup.dbIdx = dbIdx
	}
	a.renderCollectionTableForBlock(c, snap, prefs, dbIdx, db, activeView, sysProps, showTags, showEdited, showCreated, allProps, visibleProps, rows, totalRows, lookup, isEmbedded, "", embedViewportW, 0, false, 0)
}

func (a *App) renderCollectionTableForBlock(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	showTags bool,
	showEdited bool,
	showCreated bool,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	totalRows int,
	lookup cellLookup,
	isEmbedded bool,
	blockID string,
	embedViewportW float32,
	embedScrollX float32,
	pinnedHeader bool,
	bottomPad float32,
) {
	cs := a.colState()
	idx := a.workspaceIdx(snap)
	if dbIdx == nil {
		dbIdx = idx.ensureDBIndex(snap, db.ID)
	}
	if lookup.dbIdx == nil {
		lookup.dbIdx = dbIdx
	}
	keyScope := ""
	if blockID != "" {
		keyScope = blockID + ":"
	}
	quickQuery := ""
	if cs.searchQuery != nil {
		quickQuery = strings.TrimSpace(cs.searchQuery[db.ID])
	}
	const embedRowCap = 40
	embedCapKey := "tbl:" + keyScope + db.ID + ":" + activeView.ID
	embedExpanded := isEmbedded && cs.embedExpandedRows[embedCapKey]
	embedCapped := isEmbedded && len(rows) > embedRowCap && !embedExpanded
	embedVirt := embedExpanded && len(rows) > embedExpandedVirtThreshold
	stepRows := rows
	if embedCapped {
		stepRows = rows[:embedRowCap]
	}

	// Snapshot per-block row/column stepping context for Tab / Shift+Tab navigation (including checkbox cells)
	// so twin embedded instances of the same Collection never clobber one another.
	if cs.tableStepByBlock == nil {
		cs.tableStepByBlock = make(map[string]*tableStepContext)
	}
	prevStep := cs.tableStepByBlock[blockID]
	stepHit := prevStep != nil &&
		snap.Version > 0 &&
		prevStep.ver == snap.Version &&
		prevStep.dbGen == dbIdx.gen &&
		prevStep.hidden == snap.IncludesHidden &&
		prevStep.dbID == db.ID &&
		prevStep.viewID == activeView.ID &&
		prevStep.rowLen == len(stepRows) &&
		prevStep.visLen == len(visibleProps) &&
		prevStep.showTags == showTags &&
		prevStep.filterRaw == activeView.FilterJSON &&
		prevStep.sortRaw == activeView.SortJSON &&
		prevStep.visRaw == activeView.VisiblePropsJSON &&
		prevStep.quickQuery == quickQuery &&
		(len(stepRows) == 0 || (len(prevStep.rowIDs) > 0 && prevStep.rowIDs[0] == stepRows[0].ID))
	if !stepHit {
		stepCols := make([]string, 0, len(visibleProps)+2)
		stepCols = append(stepCols, "__title__")
		stepPropMap := make(map[string]model.PropertyDefinition, len(visibleProps))
		for _, p := range visibleProps {
			if model.IsComputedTimestampPropType(p.Type) {
				continue
			}
			stepCols = append(stepCols, p.ID)
			stepPropMap[p.ID] = p
		}
		if showTags {
			stepCols = append(stepCols, viewSysPropTags)
		}
		stepRowIDs := make([]string, len(stepRows))
		stepRowTitles := make(map[string]string, len(stepRows))
		for i, r := range stepRows {
			stepRowIDs[i] = r.ID
			stepRowTitles[r.ID] = r.Title
		}
		stepCtx := &tableStepContext{
			dbID:       db.ID,
			dbGen:      dbIdx.gen,
			viewID:     activeView.ID,
			rowIDs:     stepRowIDs,
			propIDs:    stepCols,
			propMap:    stepPropMap,
			lookup:     lookup,
			rowTitles:  stepRowTitles,
			ver:        snap.Version,
			hidden:     snap.IncludesHidden,
			rowLen:     len(stepRows),
			visLen:     len(visibleProps),
			showTags:   showTags,
			filterRaw:  activeView.FilterJSON,
			sortRaw:    activeView.SortJSON,
			visRaw:     activeView.VisiblePropsJSON,
			quickQuery: quickQuery,
		}
		cs.tableStepByBlock[blockID] = stepCtx
		if !isEmbedded || cs.tableStepBlockID == blockID {
			cs.tableStepDBID = db.ID
			cs.tableStepRowIDs = stepRowIDs
			cs.tableStepPropIDs = stepCols
			cs.tableStepPropMap = stepPropMap
			cs.tableStepLookup = lookup
			cs.tableStepRowTitles = stepRowTitles
		}
		if snap.Version > 0 && !isEmbedded {
			cs.stepCacheVer = snap.Version
			cs.stepCacheHidden = snap.IncludesHidden
			cs.stepCacheDBID = db.ID
			cs.stepCacheViewID = activeView.ID
			cs.stepCacheRowLen = len(stepRows)
			cs.stepCacheVisLen = len(visibleProps)
			cs.stepCacheShowTags = showTags
			cs.stepCacheFilterRaw = activeView.FilterJSON
			cs.stepCacheSortRaw = activeView.SortJSON
			cs.stepCacheVisRaw = activeView.VisiblePropsJSON
			cs.stepCacheQuickQuery = quickQuery
		}
	}

	activeSortRules := idx.viewSortRules(activeView)
	primarySortProp := ""
	primarySortDir := ""
	if len(activeSortRules) > 0 {
		primarySortProp = activeSortRules[0].PropID
		primarySortDir = activeSortRules[0].Dir
	}

	allSelected := len(rows) > 0
	if len(cs.selectedRows) < len(rows) {
		allSelected = false
	} else {
		for _, r := range rows {
			if !cs.selectedRows[r.ID] {
				allSelected = false
				break
			}
		}
	}

	viewCfg := idx.viewVisiblePropsConfig(activeView)
	resolveColW := func(colKey, propType string) float32 {
		if cs != nil && activeView.ID != "" && cs.resizingViewID == activeView.ID && cs.resizingColKey == colKey {
			return clampCollectionColumnWidth(colKey, propType, cs.resizingLiveW)
		}
		if w, ok := viewCfg.ColumnWidths[colKey]; ok && w > 0 {
			return clampCollectionColumnWidth(colKey, propType, w)
		}
		if isEmbedded {
			return defaultEmbeddedCollectionColumnWidth(colKey, propType)
		}
		return defaultCollectionColumnWidth(colKey, propType)
	}
	nameColW := resolveColW(viewSysPropTitle, "title")
	var colSpecBuf [32]tableScrollColSpec
	var scrollColWBuf [32]float32
	colSpecs := colSpecBuf[:0]
	scrollColWidths := scrollColWBuf[:0]
	var sumCustomW float32
	for i, p := range visibleProps {
		w := resolveColW(p.ID, p.Type)
		sumCustomW += w
		colSpecs = append(colSpecs, tableScrollColSpec{
			kind:    tableColCustom,
			propIdx: i,
			dbPIdx:  dbIdx.propIndex(p.ID),
			width:   w,
			propID:  p.ID,
		})
		scrollColWidths = append(scrollColWidths, w)
	}
	tagsColW := resolveColW(viewSysPropTags, "tags")
	editedColW := resolveColW(viewSysPropEdited, "date")
	createdColW := resolveColW(viewSysPropCreated, "date")
	if showTags {
		colSpecs = append(colSpecs, tableScrollColSpec{kind: tableColTags, propIdx: -1, dbPIdx: -1, width: tagsColW, propID: viewSysPropTags})
		scrollColWidths = append(scrollColWidths, tagsColW)
	}
	if showEdited {
		colSpecs = append(colSpecs, tableScrollColSpec{kind: tableColEdited, propIdx: -1, dbPIdx: -1, width: editedColW, propID: viewSysPropEdited})
		scrollColWidths = append(scrollColWidths, editedColW)
	}
	if showCreated {
		colSpecs = append(colSpecs, tableScrollColSpec{kind: tableColCreated, propIdx: -1, dbPIdx: -1, width: createdColW, propID: viewSysPropCreated})
		scrollColWidths = append(scrollColWidths, createdColW)
	}

	leadingCbW := float32(32)
	if isEmbedded {
		// Calm 12pt left breathing margin aligned with embedded card header (no dead-end batch checkboxes).
		leadingCbW = 12
	}
	prefixColW := leadingCbW + nameColW
	minTableW := prefixColW + sumCustomW + 44
	if showTags {
		minTableW += tagsColW
	}
	if showEdited {
		minTableW += editedColW
	}
	if showCreated {
		minTableW += createdColW
	}

	var tableOuter ui.Element
	availW := embedViewportW
	measuredHViewportW := float32(0)
	hScrollX := embedScrollX
	if !isEmbedded {
		hScrollX = cs.tableScrollX.X
		measuredHViewportW = cs.tableViewportW[db.ID]
		if pinnedHeader {
			tableOuter = ui.Column(c).Key("col-table-wrap-" + db.ID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
			if bw := tableOuter.Bounds().W; bw > 56 {
				availW = bw - 56
			}
		} else {
			tableOuter = ui.Box(c).Key("col-table-wrap-" + db.ID).FillWidth()
			availW = tableOuter.Bounds().W
		}
	} else if blockID != "" && embedViewportW > 0 {
		measuredHViewportW = embedViewportW
	}
	firstCol, lastCol, leftColW, rightColW := computeHorizontalVisibleWindow(scrollColWidths, 0, prefixColW, hScrollX, measuredHViewportW, 1)
	if measuredHViewportW > 0 && cs.tableStepScrollKey.blockID == blockID && cs.tableStepScrollKey.propID != "" && cs.tableStepScrollKey.propID != "__title__" {
		colX := prefixColW
		for ci, sp := range colSpecs {
			if sp.propID == cs.tableStepScrollKey.propID {
				if ci < firstCol || ci >= lastCol {
					targetX := max(0, colX-prefixColW)
					hScrollX = targetX
					if !isEmbedded {
						cs.tableScrollX.X = targetX
					} else if blockID != "" {
						cs.getScrollState(&cs.embedHScroll, blockID).X = targetX
					}
					firstCol, lastCol, leftColW, rightColW = computeHorizontalVisibleWindow(scrollColWidths, 0, prefixColW, hScrollX, measuredHViewportW, 1)
				}
				break
			}
			colX += sp.width
		}
	}
	sysTagsHdrLbl := "Tags"
	if showTags {
		for _, p := range allProps {
			if strings.EqualFold(strings.TrimSpace(p.Name), "Tags") {
				sysTagsHdrLbl = "Tags (global)"
				break
			}
		}
	}
	if availW <= 0 {
		winW, _ := c.Size()
		if winW <= 0 {
			winW = 1280
		}
		shellPad := float32(30)
		if prefs.SidebarCollapsed || a.focusMode {
			shellPad = 20
		}
		sbW := float32(0)
		if !prefs.SidebarCollapsed && !a.focusMode {
			sbW = a.sidebarWidth
		}
		scrollPad := float32(56)
		if isEmbedded {
			scrollPad = 120
		}
		availW = max(320, winW-shellPad-sbW-scrollPad)
	}
	targetTableW := max(minTableW, availW)

	hasSelection := len(cs.selectedRows) > 0
	renderHeaderRow := func() {
		// Header Row (Height 36, 1px bottom hairline, zero outer box)
		hdrRow := ui.Row(c).Key("col-table-hdr-"+keyScope+activeView.ID).
			FillWidth().
			Height(36).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorSurfaceRim()).
			AlignItems(ui.Center)
		if pinnedHeader {
			hdrRow.Width(targetTableW).Shrink(0)
		}
		hdrHovered := hdrRow.Hovered()
		hdrRow.Children(func() {
			if isEmbedded {
				ui.Box(c).Width(12).Shrink(0)
			} else {
				// Leading 32pt hover-revealed Select-All Checkbox (full-page only; batch bar is not shown in embeds)
				hdrCbOpacity := float32(0)
				if allSelected || hasSelection || hdrHovered {
					hdrCbOpacity = 1
				}
				hdrCbSlot := ui.Row(c).Key("col-select-all-slot").Width(32).FillHeight().Center().Shrink(0)
				design.AnimateOpacity(c, hdrCbSlot, hdrCbOpacity).Children(func() {
					design.Checkbox(c, allSelected,
						design.WithCheckboxID("col-select-all"),
						design.WithSurfaceStyle(),
						design.WithCheckboxOnClick(func() {
							if allSelected {
								clear(cs.selectedRows)
							} else {
								for _, r := range rows {
									cs.selectedRows[r.ID] = true
								}
							}
							a.st.Invalidate()
						}),
					)
				})
			}

			// Name Column Header — clickable to toggle ascending/descending sort + 6pt right-edge drag handle
			nameHdrCell := ui.Row(c).Key("col-hdr-cell-" + keyScope + "title").
				Width(nameColW).Shrink(0).FillHeight().
				AlignItems(ui.Center)
			nameHdrHovered := nameHdrCell.Hovered()
			nameHdrCell.Children(func() {
				nameSorted := primarySortProp == viewSysPropTitle
				nameBtn := ui.ButtonBase(c.Key("col-hdr-"+keyScope+"title")).
					Label("Name").
					Tooltip("Sort by Name").
					Grow(1).Shrink(1).MinWidth(0).FillHeight().
					Padding(0, 4, 0, 6).
					Row().Gap(5).Justify(ui.Start).AlignItems(ui.Center).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						a.toggleViewSystemHeaderSort(db, activeView, viewSysPropTitle)
					})
				if nameBtn.Hovered() {
					nameBtn.Background(design.ColorWashHover())
				}
				nameBtn.Children(func() {
					fg := design.ColorMutedForeground()
					if nameSorted {
						fg = design.ColorForeground()
					}
					ui.Text(c, "Name").
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(500).
						TextColor(fg).
						SingleLine()
					if nameSorted {
						sIcon := "arrow-up"
						if primarySortDir == "desc" {
							sIcon = "arrow-down"
						}
						design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
					}
				})
				a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropTitle, "Name", "title", nameColW, hdrHovered || nameHdrHovered)
			})

			// Visible Scrollable Column Headers (2D horizontal virtualization with exact left/right spacers)
			if leftColW > 0 {
				ui.Box(c).Width(leftColW).Shrink(0)
			}
			for ci := firstCol; ci < lastCol; ci++ {
				spec := colSpecs[ci]
				switch spec.kind {
				case tableColCustom:
					prop := visibleProps[spec.propIdx]
					colW := spec.width
					propSorted := primarySortProp == prop.ID
					hdrCell := ui.Row(c).Key("col-hdr-cell-" + keyScope + prop.ID).
						Width(colW).Shrink(0).FillHeight().
						AlignItems(ui.Center)
					hdrCellHovered := hdrCell.Hovered()
					hdrCell.Children(func() {
						hdrBtn := ui.ButtonBase(c.Key("col-hdr-"+keyScope+prop.ID)).
							Label("Column options: "+prop.Name).
							Tooltip("Column options").
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Padding(0, 4, 0, 10).
							Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer)
						hdrBtn.OnClick(func() {
							targetBlk := blockID
							wasSame := cs.colHdrMenuOpen && cs.colHdrMenuPropID == prop.ID && cs.colHdrMenuViewID == activeView.ID && cs.colHdrMenuTargetBlock == targetBlk
							a.closeCollectionPopovers()
							if !wasSame {
								cs.colHdrMenuOpen = true
								cs.colHdrMenuDBID = db.ID
								cs.colHdrMenuViewID = activeView.ID
								cs.colHdrMenuPropID = prop.ID
								cs.colHdrMenuTargetBlock = targetBlk
								cs.colHdrMenuRect = hdrCell.Bounds()
								cs.colHdrMenuIdx = 0
								a.st.Invalidate()
							}
						})
						if hdrBtn.Hovered() || (cs.colHdrMenuOpen && cs.colHdrMenuPropID == prop.ID && cs.colHdrMenuViewID == activeView.ID && cs.colHdrMenuTargetBlock == blockID) {
							hdrBtn.Background(design.ColorWashHover())
						}
						hdrBtn.Children(func() {
							fg := design.ColorMutedForeground()
							icCol := design.ColorMutedForeground()
							if propSorted {
								fg = design.ColorForeground()
								icCol = design.ColorBrandAccent()
							}
							design.Icon(c, propTypeIcon(prop.Type), 13, icCol)
							ui.Text(c, prop.Name).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
							if propSorted {
								sIcon := "arrow-up"
								if primarySortDir == "desc" {
									sIcon = "arrow-down"
								}
								design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
							}
						})

						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, prop.ID, prop.Name, prop.Type, colW, hdrHovered || hdrCellHovered)
					})
				case tableColTags:
					tgHdr := ui.Row(c).Key("col-hdr-cell-tags").
						Width(tagsColW).Shrink(0).FillHeight().AlignItems(ui.Center)
					tgHovered := tgHdr.Hovered()
					tgHdr.Children(func() {
						tgSorted := primarySortProp == viewSysPropTags
						tgBtn := ui.ButtonBase(c.Key("col-hdr-tags")).
							Label(sysTagsHdrLbl).
							Tooltip("Sort by global Tags").
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Padding(0, 4, 0, 10).
							Row().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								a.toggleViewSystemHeaderSort(db, activeView, viewSysPropTags)
							})
						if tgBtn.Hovered() {
							tgBtn.Background(design.ColorWashHover())
						}
						tgBtn.Children(func() {
							fg := design.ColorMutedForeground()
							if tgSorted {
								fg = design.ColorForeground()
							}
							design.Icon(c, "hash", 11.5, fg)
							ui.Text(c, sysTagsHdrLbl).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
							if tgSorted {
								sIcon := "arrow-up"
								if primarySortDir == "desc" {
									sIcon = "arrow-down"
								}
								design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
							}
						})
						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropTags, sysTagsHdrLbl, "tags", tagsColW, hdrHovered || tgHovered)
					})
				case tableColEdited:
					edHdr := ui.Row(c).Key("col-hdr-cell-edited").
						Width(editedColW).Shrink(0).FillHeight().AlignItems(ui.Center)
					edHovered := edHdr.Hovered()
					edHdr.Children(func() {
						edSorted := primarySortProp == viewSysPropEdited
						edBtn := ui.ButtonBase(c.Key("col-hdr-edited")).
							Label("Last edited").
							Tooltip("Sort by Last edited").
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Padding(0, 4, 0, 10).
							Row().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								a.toggleViewSystemHeaderSort(db, activeView, viewSysPropEdited)
							})
						if edBtn.Hovered() {
							edBtn.Background(design.ColorWashHover())
						}
						edBtn.Children(func() {
							fg := design.ColorMutedForeground()
							if edSorted {
								fg = design.ColorForeground()
							}
							ui.Text(c, "Last edited").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
							if edSorted {
								sIcon := "arrow-up"
								if primarySortDir == "desc" {
									sIcon = "arrow-down"
								}
								design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
							}
						})
						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropEdited, "Last edited", "date", editedColW, hdrHovered || edHovered)
					})
				case tableColCreated:
					crHdr := ui.Row(c).Key("col-hdr-cell-created").
						Width(createdColW).Shrink(0).FillHeight().AlignItems(ui.Center)
					crHovered := crHdr.Hovered()
					crHdr.Children(func() {
						crSorted := primarySortProp == viewSysPropCreated
						crBtn := ui.ButtonBase(c.Key("col-hdr-created")).
							Label("Created").
							Tooltip("Sort by Created").
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Padding(0, 4, 0, 10).
							Row().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								a.toggleViewSystemHeaderSort(db, activeView, viewSysPropCreated)
							})
						if crBtn.Hovered() {
							crBtn.Background(design.ColorWashHover())
						}
						crBtn.Children(func() {
							fg := design.ColorMutedForeground()
							if crSorted {
								fg = design.ColorForeground()
							}
							ui.Text(c, "Created").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
							if crSorted {
								sIcon := "arrow-up"
								if primarySortDir == "desc" {
									sIcon = "arrow-down"
								}
								design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
							}
						})
						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropCreated, "Created", "date", createdColW, hdrHovered || crHovered)
					})
				}
			}
			if rightColW > 0 {
				ui.Box(c).Width(rightColW).Shrink(0)
			}

			// Trailing "+" Column (Grow 1, MinWidth 44 -> places "+" right beside last column while extending header hairline 100% edge-to-edge!)
			ui.Row(c).Key("col-hdr-trailing-"+keyScope+activeView.ID).
				Grow(1).MinWidth(44).FillHeight().
				Justify(ui.Start).AlignItems(ui.Center).
				Padding(0, 6).
				Children(func() {
					if isEmbedded && cs.embedReadOnly {
						return
					}
					addPropBtn := ui.ButtonBase(c.Key("col-hdr-add-prop-"+keyScope+activeView.ID)).
						Label("Add a property").
						Tooltip("Add a property").
						Height(26).
						Padding(0, 8).
						Radius(design.SurfaceRadiusControl()).
						Row().Gap(5).AlignItems(ui.Center).
						FocusRing(false).
						Cursor(ui.CursorPointer)
					addPropBtn.OnClick(func() {
						a.openNewPropertyPopover(db.ID, addPropBtn.Bounds())
						cs.propEditorBlockID = blockID
					})
					if addPropBtn.Hovered() || (cs.propEditorOpen && cs.propEditorPropID == "" && cs.propEditorDBID == db.ID && cs.propEditorBlockID == blockID) {
						addPropBtn.Background(design.ColorWashHover())
					}
					addPropBtn.Children(func() {
						design.Icon(c, "plus", 13.5, design.ColorMutedForeground())
						if len(visibleProps) == 0 {
							ui.Text(c, "Add property").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(400).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						}
					})
				})
		})
	}

	renderBodyRows := func() {
		// Quick-search empty notice (standalone collection toolbar search)
		if !isEmbedded && cs.searchQuery != nil {
			if qq := strings.TrimSpace(cs.searchQuery[db.ID]); qq != "" && len(rows) == 0 && totalRows > 0 {
				ui.Box(c).FillWidth().Padding(8, 0).Children(func() {
					a.renderCollectionSearchEmptyBanner(c, db.ID, qq)
				})
				return
			}
		}
		// Filtered-out notice when records exist in Collection but none match active filter
		if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(idx.viewFilterConfig(activeView)) {
			padLeft := float32(38)
			if isEmbedded {
				padLeft = 18
			}
			ui.Row(c).
				FillWidth().
				Height(40).
				Padding(0, 10, 0, padLeft).
				Gap(10).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorSurfaceRim()).
				AlignItems(ui.Center).
				Children(func() {
					design.MutedLabel(c, "No records match the current filter.")
					if !(isEmbedded && cs.embedReadOnly) {
						design.OutlineButton("col-table-clear-flt").
							Size(design.ButtonXs).
							Label("Clear filter").
							OnClick(func() {
								a.clearViewFilters(db, activeView)
							}).
							Render(c)
					}
				})
		}

		// Data Rows (Height 40, 0.5px edge-to-edge hairline, hover & selected wash)
		// Virtualize large standalone tables (>36 rows) and expanded embedded tables (>20 rows)
		// using cached Fenwick tree windows so 500-20,000 rows render smoothly at 120fps.
		const tableRowH float32 = 40
		const tableVirtThreshold = 36
		const tableOverscan = 8
		if blockID == "" {
			cs.beginStandaloneCellRectPass()
		}
		firstRow := 0
		lastRow := len(rows)
		var topRowH, botRowH float32
		standaloneVirt := !isEmbedded && len(rows) > tableVirtThreshold
		if embedCapped {
			lastRow = embedRowCap
		} else if embedVirt {
			embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedCapKey)
			vh := cs.embedBodyViewportH[embedCapKey]
			if vh <= 0 {
				vh = embedExpandedMaxHeight
			}
			firstRow, lastRow, topRowH, botRowH = cs.uniformWindowBIT(&cs.tableBITs, embedCapKey, len(rows), tableRowH, 0, embVScroll.Y, vh, tableOverscan)
		} else if standaloneVirt {
			vh := cs.viewViewportH
			if vh <= 0 {
				vh = 680
			}
			hdrOff := float32(36)
			if pinnedHeader {
				hdrOff = 0
			}
			scrollY := max(0, cs.viewScroll.Y-hdrOff)
			tblBITKey := db.ID + ":" + activeView.ID
			firstRow, lastRow, topRowH, botRowH = cs.uniformWindowBIT(&cs.tableBITs, tblBITKey, len(rows), tableRowH, 0, scrollY, vh, tableOverscan)
		}
		if topRowH > 0 {
			ui.Box(c).Key("col-table-virt-top").FillWidth().Height(topRowH).Shrink(0)
		}
		colors := tableRenderColors{
			uiFont:      theme.UIFamily(),
			fg:          design.ColorForeground(),
			muted:       design.ColorMutedForeground(),
			placeholder: design.ColorPlaceholder(),
			link:        theme.Link(),
			accent:      design.ColorBrandAccent(),
			destructive: design.ColorDestructive(),
			surfaceCard: design.ColorSurfaceCard(),
			cardBorder:  design.ColorCardBorder(),
			surfaceRim:  design.ColorSurfaceRim(),
			accentSoft:  design.ColorBrandAccentSoft(),
			washHover:   design.ColorWashHover(),
			fieldPH:     design.ColorFieldPlaceholder(),
			caret:       theme.Caret(),
			selection:   theme.Selection(),
		}
		rowColorTransition := design.WithMotion(c, design.TransitionColors())
		controlRadius := design.SurfaceRadiusControl()
		dbID := db.ID
		sameDBRowOrder := len(rows) == len(dbIdx.rows) && len(rows) > 0 && &rows[0] == &dbIdx.rows[0]
		useStandaloneKeys := blockID == ""
		visibleColSpecs := colSpecs[firstCol:lastCol]
		for ri := firstRow; ri < lastRow; ri++ {
			row := &rows[ri]
			rowID := row.ID
			dbRowIdx := ri
			if !sameDBRowOrder {
				dbRowIdx = dbIdx.rowIndex(rowID)
			}
			var rk *cachedTableRowKeys
			rowKey := ""
			if useStandaloneKeys {
				rk = dbIdx.tableRowKeys(dbRowIdx, row)
			}
			if rk != nil {
				rowKey = rk.rowKey
			} else {
				rowKey = "col-row-" + keyScope + rowID
			}
			isSel := hasSelection && cs.selectedRows[rowID]
			isPeek := cs.peekNoteID == rowID
			tr := ui.Row(c).Key(rowKey).
				FillWidth().
				Height(40).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(colors.surfaceRim).
				AlignItems(ui.Center).
				Transition(rowColorTransition)
			hovered := tr.Hovered()
			if isSel || isPeek {
				tr.Background(colors.accentSoft)
				if isPeek {
					tr.InsetShadow(2.5, 0, 0, 0, colors.accent)
				}
			} else if hovered {
				tr.Background(colors.washHover)
			}

			tr.Children(func() {
				if isEmbedded {
					ui.Box(c).Width(12).Shrink(0)
				} else {
					// 1. Leading 32pt Row Selection Checkbox (strictly for full-page batch row selection!)
					cbOpacity := float32(0)
					if isSel || hovered || hasSelection {
						cbOpacity = 1
					}
					selSlotKey, selKey := "", ""
					if rk != nil {
						selSlotKey = rk.selSlotKey
						selKey = rk.selKey
					} else {
						selSlotKey = "col-sel-slot-" + rowID
						selKey = "col-sel-" + rowID
					}
					cbSlot := ui.Row(c).Key(selSlotKey).Width(32).FillHeight().Center().Shrink(0)
					design.AnimateOpacity(c, cbSlot, cbOpacity).Children(func() {
						design.Checkbox(c, isSel,
							design.WithCheckboxID(selKey),
							design.WithSurfaceStyle(),
							design.WithCheckboxOnClick(func() {
								a.toggleCollectionRowSelection(rowID, rows, c.Modifiers()&ui.Shift != 0)
							}),
						)
					})
				}

				// 2. Name Cell (explicit Width(nameColW).Shrink(0)): inline edit title + hover-revealed "Open" chip button
				titleCellKey := cellRectKey{blockID: blockID, rowID: rowID, propID: "__title__"}
				titleElKey := ""
				if rk != nil {
					titleElKey = rk.titleCellKey
				} else {
					titleElKey = "col-title-cell-" + keyScope + rowID
				}
				titleCell := ui.Row(c).Key(titleElKey).
					Width(nameColW).Shrink(0).
					FillHeight().
					Padding(0, 8, 0, 6).
					Gap(8).
					AlignItems(ui.Center)
				cs.recordCellRect(titleCellKey, titleCell.Bounds())
				if cs.tableStepScrollKey == titleCellKey {
					design.ScrollMenuRowIntoView(c, titleCell, false)
					cs.tableStepScrollKey = cellRectKey{}
				}
				titleCell.Children(func() {
					if cs.editingBlockID == blockID && cs.editingRowID == rowID && cs.editingPropID == "__title__" {
						origTitle := row.Title
						tabStepped := false
						inp := ui.TextInputBase(c.Key("col-title-inp-"+keyScope+rowID), &cs.editingText).
							Grow(1).FillHeight().MinWidth(0).
							Font(colors.uiFont).FontSize(design.TextSM).FontWeight(500).
							TextColor(colors.fg).
							Placeholder("Untitled").PlaceholderColor(colors.fieldPH).
							CaretColor(colors.caret).SelectionColor(colors.selection).
							FocusRing(false).
							OnTextKey(func(k ui.TextKey) bool {
								if k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
									cs.editingText = k.Text()
									nextTitle := strings.TrimSpace(cs.editingText)
									if nextTitle != origTitle {
										a.RenameNote(rowID, nextTitle)
									}
									delta := 1
									if k.Mods&ui.Shift != 0 {
										delta = -1
									}
									if a.stepCollectionTableCellForBlock(dbID, blockID, rowID, "__title__", delta) {
										tabStepped = true
										return true
									}
									// At first/last cell boundary: already saved above, exit edit mode
									// so next frame's FocusLeft does not save a second time.
									tabStepped = true
									cs.editingRowID = ""
									cs.editingPropID = ""
									return false
								}
								return false
							})
						justFocused := false
						if cs.editingFocus {
							inp.Focus()
							cs.editingFocus = false
							justFocused = true
						}
						if !tabStepped && inp.Shortcut(0, ui.KeyEscape) {
							cs.editingRowID = ""
							cs.editingPropID = ""
						} else if !tabStepped && (inp.Submitted() || (!justFocused && inp.FocusLeft())) {
							nextTitle := strings.TrimSpace(cs.editingText)
							cs.editingRowID = ""
							cs.editingPropID = ""
							if nextTitle != origTitle {
								a.RenameNote(rowID, nextTitle)
							}
						}
					} else {
						var disp, titleBtnKey, openSlotKey, openPeekKey, openLabel string
						var isEmptyTitle bool
						if rk != nil {
							disp = rk.dispTitle
							isEmptyTitle = rk.isEmptyTitle
							titleBtnKey = rk.titleBtnKey
							openSlotKey = rk.openSlotKey
							openPeekKey = rk.openPeekKey
							openLabel = rk.openLabel
						} else {
							disp = noteDisplayTitle(row.Title, row.Excerpt)
							isEmptyTitle = strings.TrimSpace(row.Title) == "" && strings.TrimSpace(row.Excerpt) == ""
							titleBtnKey = "col-title-btn-" + keyScope + rowID
							openSlotKey = "col-open-slot-" + keyScope + rowID
							openPeekKey = "col-open-peek-" + keyScope + rowID
							openLabel = "Open: " + disp
						}
						fg := colors.fg
						if isEmptyTitle {
							fg = colors.muted
						}
						tBtn := ui.ButtonBase(c.Key(titleBtnKey)).
							Label(disp).
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Row().Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorText)
						if tBtn.Clicked() {
							cs.tableStepBlockID = blockID
							cs.editingBlockID = blockID
							cs.editingRowID = rowID
							cs.editingPropID = "__title__"
							cs.editingText = row.Title
							cs.editingFocus = true
							a.st.Invalidate()
						}
						tBtn.Children(func() {
							ui.Text(c, disp).
								Font(colors.uiFont).
								FontSize(design.TextSM).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
						})

						openOpacity := float32(0)
						if hovered || isPeek {
							openOpacity = 1
						}
						openSlot := ui.Box(c).Key(openSlotKey).Shrink(0)
						design.AnimateOpacity(c, openSlot, openOpacity).Children(func() {
							openBtn := ui.ButtonBase(c.Key(openPeekKey)).
								Label(openLabel).
								Tooltip("Open record (⌘Click for full page)").
								Height(22).
								Padding(0, 8).
								Radius(controlRadius).
								Background(colors.surfaceCard).
								Border(0.5, colors.cardBorder).
								Row().Center().
								FocusRing(false).
								Cursor(ui.CursorPointer)
							if openBtn.Clicked() {
								a.openCollectionRecordOnClick(c, openBtn, rowID)
							}
							if openBtn.Pressed() {
								cs.peekTriggerPressed = true
							}
							if openBtn.Hovered() {
								openBtn.Background(colors.washHover)
							}
							openBtn.Children(func() {
								ui.Text(c, "Open").
									Font(colors.uiFont).
									FontSize(11).
									FontWeight(500).
									TextColor(colors.muted).
									SingleLine()
							})
						})
					}
				})

				// 3. Visible Scrollable Custom & System Cells (with exact left/right spacers)
				if leftColW > 0 {
					ui.Box(c).Width(leftColW).Shrink(0)
				}
				for ci := range visibleColSpecs {
					spec := visibleColSpecs[ci]
					switch spec.kind {
					case tableColCustom:
						a.renderCollectionTableCell(c, cs, dbIdx, dbID, blockID, keyScope, row, dbRowIdx, &visibleProps[spec.propIdx], spec.dbPIdx, lookup, spec.width, &colors)
					case tableColTags:
						tagsCellKey := cellRectKey{blockID: blockID, rowID: rowID, propID: viewSysPropTags}
						tagsWrapKey, tagsBtnKey, tagsLabel := "", "", ""
						if rk != nil {
							tagsWrapKey = rk.tagsWrapKey
							tagsBtnKey = rk.tagsBtnKey
							tagsLabel = rk.tagsLabel
						} else {
							tagsWrapKey = "cell-wrap-tags-" + keyScope + rowID
							tagsBtnKey = "cell-tags-" + keyScope + rowID
							tagsLabel = "Edit Tags " + rowID
						}
						cellWrap := ui.Row(c).Key(tagsWrapKey).
							Width(tagsColW).Shrink(0).FillHeight().
							Padding(0, 10).
							AlignItems(ui.Center).
							Clip()
						cs.recordCellRect(tagsCellKey, cellWrap.Bounds())
						if cs.tableStepScrollKey == tagsCellKey {
							design.ScrollMenuRowIntoView(c, cellWrap, false)
							cs.tableStepScrollKey = cellRectKey{}
						}
						cellWrap.Children(func() {
							btn := ui.ButtonBase(c.Key(tagsBtnKey)).
								Label(tagsLabel).
								FillWidth().FillHeight().
								Row().Justify(ui.Start).AlignItems(ui.Center).Gap(4).Clip().
								FocusRing(false).
								Cursor(ui.CursorPointer)
							if btn.Clicked() {
								cs.tableStepBlockID = blockID
								a.openMultiSelectCellPopover(dbID, rowID, viewSysPropTags, btn.Bounds())
								cs.multiSelectBlockID = blockID
							}
							btn.Children(func() {
								if len(row.Tags) == 0 {
									ui.Text(c, "—").Font(colors.uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
									return
								}
								for _, tag := range row.Tags {
									a.renderCollectionGlobalTagPill(c, snap, tag)
								}
							})
						})
					case tableColEdited:
						ui.Row(c).Width(editedColW).Shrink(0).FillHeight().Padding(0, 10).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, formatRelativeTime(row.UpdatedAt)).
									Font(colors.uiFont).FontSize(design.TextXS).TextColor(colors.muted).SingleLine().Shrink(1)
							})
					case tableColCreated:
						ui.Row(c).Width(createdColW).Shrink(0).FillHeight().Padding(0, 10).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, formatRelativeTime(row.CreatedAt)).
									Font(colors.uiFont).FontSize(design.TextXS).TextColor(colors.muted).SingleLine().Shrink(1)
							})
					}
				}
				if rightColW > 0 {
					ui.Box(c).Width(rightColW).Shrink(0)
				}

				// Trailing flex cell so row hairline AND full-row hover highlight stretch 100% edge-to-edge!
				ui.Box(c).Grow(1).MinWidth(44).FillHeight()
			})
		}
		if embedCapped {
			showAllBtn := ui.ButtonBase(c.Key("embed-tbl-show-all-"+activeView.ID)).
				Label(fmt.Sprintf("Show all %d rows", len(rows))).
				FillWidth().
				Height(34).
				Padding(0, 10, 0, 10).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorSurfaceRim()).
				Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					if cs.embedExpandedRows == nil {
						cs.embedExpandedRows = make(map[string]bool)
					}
					cs.embedExpandedRows[embedCapKey] = true
					a.st.Invalidate()
				})
			if showAllBtn.Hovered() {
				showAllBtn.Background(design.ColorWashHover())
			}
			showAllBtn.Children(func() {
				ui.Text(c, fmt.Sprintf("Show all %d rows", len(rows))).
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(500).
					TextColor(design.ColorBrandAccent()).
					SingleLine()
			})
		} else if botRowH > 0 {
			ui.Box(c).Key("col-table-virt-bot").FillWidth().Height(botRowH).Shrink(0)
		}

		// Bottom "+ New record" Row (Height 36, calm structured full-width row; omitted in read-only previews)
		if !(isEmbedded && cs.embedReadOnly) {
			newRowPadL := float32(38)
			if isEmbedded {
				newRowPadL = 18
			}
			newRowBtn := ui.ButtonBase(c.Key("col-table-new-row-"+keyScope+db.ID)).
				Label("New record").
				Tooltip(newRecordTooltipIndexed(dbIdx)).
				FillWidth().
				Height(36).
				Padding(0, 10, 0, newRowPadL).
				Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					a.createCollectionRecordFromView(db.ID, allProps, activeView, "", "")
				})
			if newRowBtn.Pressed() {
				cs.peekTriggerPressed = true
			}
			if newRowBtn.Hovered() {
				newRowBtn.Background(design.ColorWashHover())
			}
			newRowBtn.Children(func() {
				design.Icon(c, "plus", 13.5, design.ColorMutedForeground())
				ui.Text(c, "New record").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(400).
					TextColor(design.ColorMutedForeground()).
					SingleLine()
			})
		}
	}

	renderTableColumns := func() {
		tableBox := ui.Column(c).Key("col-table-" + keyScope + db.ID)
		if isEmbedded {
			tableBox.Width(targetTableW).Shrink(0)
		} else {
			tableBox.FillWidth().MinWidth(targetTableW)
		}
		cs.lastTableRect[db.ID] = tableBox.Bounds()
		tableBox.Children(func() {
			renderHeaderRow()
			if embedVirt {
				embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedCapKey)
				vsc := ui.Scroll(c).Key("embed-tbl-vscroll-" + keyScope + activeView.ID).
					TrackScroll(embVScroll).
					FillWidth().
					MaxHeight(embedExpandedMaxHeight)
				if mh := vsc.Bounds().H; mh > 0 {
					cs.setViewportDim(&cs.embedBodyViewportH, embedCapKey, mh)
				}
				design.ApplyScrollbar(vsc, 0)
				vsc.Children(func() {
					ui.Column(c).FillWidth().Children(renderBodyRows)
				})
				return
			}
			renderBodyRows()
		})
	}

	if isEmbedded {
		renderTableColumns()
		return
	}
	if pinnedHeader {
		tableOuter.Children(func() {
			// Pinned header strip horizontally synchronized with body ScrollHorizontal offset.
			ui.Box(c).Key("col-table-hdr-pin-"+db.ID).
				FillWidth().
				Padding(0, 28).
				ClipX().
				Shrink(0).
				Children(func() {
					ui.Box(c).Key("col-table-hdr-track-"+db.ID).
						Width(targetTableW).
						Shrink(0).
						Translate(-cs.tableScrollX.X, 0).
						Children(renderHeaderRow)
				})

			sc := ui.Scroll(c).Key("col-scroll-" + db.ID).
				TrackScroll(&cs.viewScroll).
				Grow(1).Shrink(1).MinHeight(0).FillWidth()
			if vh := sc.Bounds().H; vh > 0 {
				cs.viewViewportH = vh
			} else if _, winH := c.Size(); winH > 0 {
				cs.viewViewportH = max(320, winH-216)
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
						hsc := design.ApplyScrollbar(
							ui.ScrollHorizontal(c).Key("col-table-hscroll-"+db.ID).TrackScroll(&cs.tableScrollX).FillWidth(),
							0,
						)
						if hw := hsc.Bounds().W; hw > 0 {
							cs.setViewportDim(&cs.tableViewportW, db.ID, hw)
						}
						hsc.Children(func() {
							bodyBox := ui.Column(c).Key("col-table-" + db.ID).FillWidth().MinWidth(targetTableW)
							cs.lastTableRect[db.ID] = bodyBox.Bounds()
							bodyBox.Children(renderBodyRows)
						})
					})
			})
		})
		return
	}
	tableOuter.Children(func() {
		hsc := design.ApplyScrollbar(ui.ScrollHorizontal(c).Key("col-table-hscroll-"+db.ID).TrackScroll(&cs.tableScrollX).FillWidth(), 0)
		if hw := hsc.Bounds().W; hw > 0 {
			cs.setViewportDim(&cs.tableViewportW, db.ID, hw)
		}
		hsc.Children(renderTableColumns)
	})
}

func (a *App) renderCellTrailingActionBtn(
	c *ui.Context,
	key string,
	prop model.PropertyDefinition,
	textVal string,
	parentHovered bool,
) {
	if strings.TrimSpace(textVal) == "" {
		return
	}
	if prop.Type != "url" && prop.Type != "email" && prop.Type != "phone" {
		return
	}
	iconName := "copy"
	tooltip := "Copy"
	label := "Copy " + prop.Name
	if prop.Type == "url" {
		iconName = "external-link"
		tooltip = "Open link"
		label = "Open link: " + prop.Name
	}
	valCopy := textVal
	propType := prop.Type

	actBtn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Tooltip(tooltip).
		Size(20, 20).
		Shrink(0).
		Radius(design.SurfaceRadiusControl()).
		Center().
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() {
			if propType == "url" {
				if target := normalizeOpenableURL(valCopy); target != "" {
					c.OpenURL(target)
				} else {
					a.ToastError("Unsupported link", "Only http, https, mailto, and tel links can be opened.")
				}
			} else {
				c.WriteClipboard(valCopy)
				a.ToastSuccess("Copied")
			}
		})
	btnHovered := actBtn.Hovered()
	if btnHovered {
		actBtn.Background(design.ColorWashHover())
	}
	opacity := float32(0)
	if parentHovered || btnHovered {
		opacity = 1
	}
	design.AnimateOpacity(c, actBtn, opacity)
	actBtn.Children(func() {
		fg := design.ColorMutedForeground()
		if btnHovered {
			fg = design.ColorForeground()
		}
		design.Icon(c, iconName, 12, fg)
	})
}

func (a *App) renderCollectionTableCell(
	c *ui.Context,
	cs *collectionViewState,
	dbIdx *dbCollectionIndex,
	dbID string,
	blockID string,
	keyScope string,
	row *noteops.NoteSummary,
	dbRowIdx int,
	prop *model.PropertyDefinition,
	dbPropIdx int,
	lookup cellLookup,
	colW float32,
	colors *tableRenderColors,
) {
	rowID := row.ID
	propID := prop.ID
	propType := prop.Type
	var wrapKey, innerKey, label string
	if blockID == "" && dbIdx != nil {
		wrapKey, innerKey, label = dbIdx.tableCellKeys(dbRowIdx, dbPropIdx, rowID, propID, propType, prop.Name)
	} else {
		suffix := keyScope + rowID + "-" + propID
		wrapKey = "cell-" + suffix
		switch propType {
		case "checkbox":
			innerKey = "cell-cb-" + suffix
			label = "cell-cb-host-" + suffix
		case "select", "status":
			innerKey = "cell-sel-" + suffix
			label = "Select " + prop.Name + " " + rowID
		case "multi_select":
			innerKey = "cell-ms-" + suffix
			label = "Select " + prop.Name + " " + rowID
		case "date":
			innerKey = "cell-date-" + suffix
			label = "Edit " + prop.Name + " " + rowID
		case "created_time", "updated_time":
		default:
			innerKey = "cell-btn-" + suffix
			label = "Edit " + prop.Name + " " + rowID
		}
	}

	cKey := cellRectKey{blockID: blockID, rowID: rowID, propID: propID}
	cell := ui.Row(c).Key(wrapKey).
		Width(colW).Shrink(0).FillHeight().
		Padding(0, 10).AlignItems(ui.Center).Gap(4)
	cs.recordCellRect(cKey, cell.Bounds())
	if cs.tableStepScrollKey == cKey {
		design.ScrollMenuRowIntoView(c, cell, false)
		cs.tableStepScrollKey = cellRectKey{}
	}

	var (
		dv      decodedCellVal
		hasMeta bool
	)
	if propType != "created_time" && propType != "updated_time" {
		if dbIdx != nil && lookup.overrideNote == "" && lookup.fallbackMap == nil && lookup.singleRow == nil && dbRowIdx >= 0 && dbPropIdx >= 0 {
			dv = dbIdx.decodedCellAt(dbRowIdx, dbPropIdx)
			hasMeta = dbIdx.propMetaSlice[dbPropIdx].HasOptions
		} else {
			dv, _ = lookup.get(rowID, propID, propType)
			if dbIdx != nil && dbPropIdx >= 0 && dbPropIdx < len(dbIdx.propMetaSlice) {
				hasMeta = dbIdx.propMetaSlice[dbPropIdx].HasOptions
			}
		}
	}
	textVal := dv.Text
	boolVal := dv.Bool
	uiFont := colors.uiFont

	cell.Children(func() {
		switch propType {
		case "checkbox":
			next := !boolVal
			cbActive := cs.editingBlockID == blockID && cs.editingRowID == rowID && cs.editingPropID == propID
			cbHost := ui.Row(c).Key(label).
				Padding(2).Radius(5).Center().Focusable().FocusRing(false)
			if cbActive || cbHost.Focused() {
				cbHost.Border(1.5, colors.accent)
			}
			justFocused := false
			if cbActive && cs.editingFocus {
				cbHost.Focus()
				cs.editingFocus = false
				justFocused = true
			}
			if cbActive {
				if cbHost.Shortcut(0, ui.KeyEscape) || (!justFocused && cbHost.FocusLeft()) {
					cs.editingRowID = ""
					cs.editingPropID = ""
				} else if cbHost.Shortcut(0, ui.KeySpace) || cbHost.Shortcut(0, ui.KeyEnter) {
					a.saveCollectionCellValue(rowID, *prop, "", next)
				} else if cbHost.Shortcut(0, ui.KeyTab) {
					if !a.stepCollectionTableCellForBlock(dbID, blockID, rowID, propID, 1) {
						cs.editingRowID = ""
						cs.editingPropID = ""
					}
				} else if cbHost.Shortcut(ui.Shift, ui.KeyTab) {
					if !a.stepCollectionTableCellForBlock(dbID, blockID, rowID, propID, -1) {
						cs.editingRowID = ""
						cs.editingPropID = ""
					}
				}
			}
			cbHost.Children(func() {
				design.Checkbox(c, boolVal,
					design.WithCheckboxID(innerKey),
					design.WithSurfaceStyle(),
					design.WithCheckboxOnClick(func() {
						cs.tableStepBlockID = blockID
						if dbIdx != nil {
							if pDef, ok := dbIdx.propByID[propID]; ok {
								a.saveCollectionCellValue(rowID, pDef, "", next)
								return
							}
						}
						a.saveCollectionCellValue(rowID, model.PropertyDefinition{ID: propID, Type: propType}, "", next)
					}),
				)
			})

		case "select", "status":
			optLabel, optColor := dv.DisplayText, dv.DisplayColor
			if !hasMeta && textVal != "" {
				optLabel, optColor = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(prop.ConfigJSON), textVal)
			}
			btn := ui.ButtonBase(c.Key(innerKey)).
				Label(label).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer)
			if btn.Clicked() {
				cs.tableStepBlockID = blockID
				a.openSelectCellPopover(dbID, rowID, propID, btn.Bounds())
				cs.selectCellBlockID = blockID
			}
			btn.Children(func() {
				if optLabel != "" {
					renderSemanticPill(c, optLabel, optColor)
				} else {
					ui.Text(c, "—").Font(uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
				}
			})

		case "multi_select":
			btn := ui.ButtonBase(c.Key(innerKey)).
				Label(label).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).Gap(4).Clip().
				FocusRing(false).
				Cursor(ui.CursorPointer)
			if btn.Clicked() {
				cs.tableStepBlockID = blockID
				a.openMultiSelectCellPopover(dbID, rowID, propID, btn.Bounds())
				cs.multiSelectBlockID = blockID
			}
			btn.Children(func() {
				if len(dv.MultiIDs) == 0 {
					ui.Text(c, "—").Font(uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
					return
				}
				if hasMeta {
					for i := range dv.MultiBadges {
						renderSemanticPill(c, dv.MultiBadges[i].Label, dv.MultiBadges[i].Color)
					}
					return
				}
				fallbackOpts := parsePropertyOptionsOrdered(prop.ConfigJSON)
				for _, id := range dv.MultiIDs {
					if lbl, col := resolveSelectOptionDisplay(fallbackOpts, id); lbl != "" {
						renderSemanticPill(c, lbl, col)
					}
				}
			})

		case "date":
			btn := ui.ButtonBase(c.Key(innerKey)).
				Label(label).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).Gap(5).
				FocusRing(false).
				Cursor(ui.CursorPointer)
			if btn.Clicked() {
				cs.tableStepBlockID = blockID
				a.openDatePickerPopover("cell", dbID, rowID, propID, "", textVal, btn.Bounds())
				cs.datePickerBlockID = blockID
			}
			btn.Children(func() {
				if textVal == "" {
					ui.Text(c, "—").Font(uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
				} else {
					dispDate := dv.DisplayText
					if dispDate == "" {
						dispDate = formatDisplayDate(textVal)
					}
					design.Icon(c, "calendar", 11.5, colors.muted)
					ui.Text(c, dispDate).Font(uiFont).FontSize(design.TextXS).TextColor(colors.fg).SingleLine().Shrink(1)
				}
			})

		case "created_time":
			ui.Text(c, dbIdx.tableRowCreatedTS(dbRowIdx, row.CreatedAt)).
				Font(uiFont).FontSize(design.TextXS).TextColor(colors.muted).SingleLine().Shrink(1)

		case "updated_time":
			ui.Text(c, dbIdx.tableRowUpdatedTS(dbRowIdx, row.UpdatedAt)).
				Font(uiFont).FontSize(design.TextXS).TextColor(colors.muted).SingleLine().Shrink(1)

		default:
			// text, number, url, email, phone: click for inline edit + hover trailing 20x20 action icon button
			if cs.editingBlockID == blockID && cs.editingRowID == rowID && cs.editingPropID == propID {
				propCopy := *prop
				ph := placeholderForPropType(propType)
				tabStepped := false
				numInvalid := false
				if propType == "number" {
					_, nErr := validateAndEncodeCellValueJSON(propType, cs.editingText, false)
					numInvalid = nErr != nil
				}
				if numInvalid {
					cell.InsetShadow(0, -1.5, 0, 0, colors.destructive).
						Tooltip("Enter a valid number (Esc to cancel)")
				}
				inp := ui.TextInputBase(c.Key("cell-inp-"+keyScope+rowID+"-"+propID), &cs.editingText).
					Grow(1).FillHeight().MinWidth(0).
					Font(uiFont).FontSize(design.TextXS).
					TextColor(colors.fg).
					Placeholder(ph).PlaceholderColor(colors.fieldPH).
					CaretColor(colors.caret).SelectionColor(colors.selection).
					FocusRing(false).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
							val := k.Text()
							cs.editingText = val
							if _, vErr := validateAndEncodeCellValueJSON(propCopy.Type, val, false); vErr != nil {
								a.st.Invalidate()
								return true
							}
							a.saveCollectionCellValue(rowID, propCopy, val, false)
							delta := 1
							if k.Mods&ui.Shift != 0 {
								delta = -1
							}
							if a.stepCollectionTableCellForBlock(dbID, blockID, rowID, propID, delta) {
								tabStepped = true
								return true
							}
							tabStepped = true
							cs.editingRowID = ""
							cs.editingPropID = ""
							return false
						}
						return false
					})
				if numInvalid {
					ui.Text(c, "Number").
						Font(uiFont).FontSize(9.5).FontWeight(500).
						TextColor(colors.destructive).SingleLine().Shrink(0)
				}
				justFocused := false
				if cs.editingFocus {
					inp.Focus()
					cs.editingFocus = false
					justFocused = true
				}
				if !tabStepped && inp.Shortcut(0, ui.KeyEscape) {
					cs.editingRowID = ""
					cs.editingPropID = ""
				} else if !tabStepped && (inp.Submitted() || (!justFocused && inp.FocusLeft())) {
					val := cs.editingText
					if _, vErr := validateAndEncodeCellValueJSON(propCopy.Type, val, false); vErr != nil {
						if inp.Submitted() {
							cs.editingFocus = true
						}
						a.st.Invalidate()
						return
					}
					cs.editingRowID = ""
					cs.editingPropID = ""
					a.saveCollectionCellValue(rowID, propCopy, val, false)
				}
				return
			}

			btn := ui.ButtonBase(c.Key(innerKey)).
				Label(label).
				Grow(1).Shrink(1).MinWidth(0).FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).Gap(4).
				FocusRing(false).
				Cursor(ui.CursorText)
			if btn.Clicked() {
				cs.tableStepBlockID = blockID
				cs.editingBlockID = blockID
				cs.editingRowID = rowID
				cs.editingPropID = propID
				cs.editingText = textVal
				cs.editingFocus = true
				a.st.Invalidate()
			}
			btn.Children(func() {
				if textVal == "" {
					ui.Text(c, "—").Font(uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
				} else if propType == "url" {
					ui.Text(c, textVal).Font(uiFont).FontSize(design.TextXS).TextColor(colors.link).SingleLine().Shrink(1)
				} else {
					ui.Text(c, textVal).Font(uiFont).FontSize(design.TextXS).TextColor(colors.fg).SingleLine().Shrink(1)
				}
			})

			if textVal != "" && (propType == "url" || propType == "email" || propType == "phone") {
				a.renderCellTrailingActionBtn(c, "cell-act-"+rowID+"-"+propID, *prop, textVal, cell.Hovered())
			}
		}
	})
}

func resolveSelectOptionDisplay(opts []collectionPropDraftOption, val string) (label, color string) {
	v := strings.TrimSpace(val)
	if v == "" {
		return "", ""
	}
	for _, o := range opts {
		if o.ID == v || o.Label == v {
			return o.Label, o.Color
		}
	}
	return v, "slate"
}

func renderSemanticPill(c *ui.Context, label, colorName string) {
	bg, fg, dot := design.SemanticTagColors(colorName)
	ui.Row(c).
		Padding(2, 8).
		Radius(design.RadiusPill).
		Background(bg).
		AlignItems(ui.Center).
		Gap(5).
		Shrink(0).
		Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
			ui.Text(c, label).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
		})
}

// renderCollectionGlobalTagPill renders a workspace global #tag pill inside Collection cells,
// cards, and filter pickers using the Chromatic Tag palette with a leading "#" so global tags
// stay visually unmistakable from local Collection select/multi-select options.
func (a *App) renderCollectionGlobalTagPill(c *ui.Context, snap state.WorkspaceSnapshot, rawTag string) {
	clean := strings.TrimSpace(strings.TrimLeft(rawTag, "#"))
	if clean == "" {
		return
	}
	bg, fg, _ := a.resolveTagColors(snap, clean)
	ui.Row(c).
		Padding(2, 7).
		Radius(design.RadiusPill).
		Background(bg).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Text(c, "#"+clean).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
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

func (a *App) renderViewOptionsPopover(
	c *ui.Context,
	db model.Database,
	views []model.View,
	activeView model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.viewMenuOpen || cs.viewMenuDBID != db.ID || cs.viewMenuBlockID != targetBlock {
		return
	}

	var vw model.View
	viewIdx := -1
	for i, v := range views {
		if v.ID == cs.viewMenuTargetView {
			vw = v
			viewIdx = i
			break
		}
	}
	if vw.ID == "" {
		if cs.viewMenuTargetView == activeView.ID {
			vw = activeView
		} else {
			cs.viewMenuOpen = false
			return
		}
	}

	commitViewName := func(fallbackDefault bool, closeAfter bool) {
		ops := a.st.NoteOps()
		if ops == nil {
			if closeAfter {
				cs.viewMenuOpen = false
			}
			return
		}
		desired := strings.TrimSpace(cs.viewMenuName)
		if desired == "" {
			if !fallbackDefault {
				return
			}
			desired = defaultViewTypeName(vw.ViewType)
			cs.viewMenuName = desired
		}
		if desired != cs.viewMenuLastSaved {
			if vw.ID == "default-table" || strings.HasPrefix(vw.ID, "embed-default-") {
				vw.Name = desired
				realV, ok := a.ensureRealView(db, vw)
				if ok {
					vw = realV
					cs.viewMenuLastSaved = desired
					_ = a.st.Refresh(context.Background())
				}
			} else {
				if _, err := ops.UpdateView(context.Background(), vw.ID, noteops.UpdateViewInput{
					Name: &desired,
				}); err != nil {
					a.ToastError("Failed to rename view", err.Error())
				} else {
					cs.viewMenuLastSaved = desired
					_ = a.st.Refresh(context.Background())
				}
			}
		}
		if closeAfter {
			cs.viewMenuOpen = false
		}
	}

	var groupableProps []model.PropertyDefinition
	for _, p := range props {
		if isSelectLikePropType(p.Type) {
			groupableProps = append(groupableProps, p)
		}
	}
	curGroupBy := parseViewGroupByPropID(vw)
	if curGroupBy == "" && len(groupableProps) > 0 {
		curGroupBy = groupableProps[0].ID
	}

	anchor := cs.viewMenuRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 280, Y: 108, W: 80, H: 28}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 248, 320, 480)
	embedBlockID := cs.viewMenuBlockID

	ui.Overlay(c, func() {
		design.NewPopover("col-view-menu-popover").
			Padded().
			Width(248).
			Fit(fitH).
			OnClickOutside(func() { commitViewName(true, true) }).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// 1. Inline View Name TextField (buffered draft; commits on Enter/blur/outside, Esc reverts cleanly)
					var vmIn ui.Element
					vmField := design.NewField("vm-name-field").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("vm-name-field:input"), &cs.viewMenuName).
								Label("View name").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("View name…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										cs.viewMenuName = cs.viewMenuLastSaved
										cs.viewMenuEscCanceled = true
										cs.viewMenuOpen = false
										k.SetText(cs.viewMenuLastSaved)
										a.st.Invalidate()
										return true
									}
									cs.viewMenuEscCanceled = false
									return false
								})
							in.Bind(&cs.viewMenuHandle)
							vmIn = in
							if cs.viewMenuFocus {
								cs.viewMenuEscCanceled = false
								design.FocusSelectAll(c, &cs.viewMenuHandle, in)
								cs.viewMenuFocus = false
							}
							if in.Submitted() {
								cs.viewMenuEscCanceled = false
								commitViewName(true, true)
							} else if in.FocusLeft() {
								canceled := cs.viewMenuEscCanceled
								cs.viewMenuEscCanceled = false
								if !canceled {
									commitViewName(true, false)
								}
							}
						})
					design.AttachFieldFocus(vmField, vmIn)

					// 2. Layout Switcher (Table, Board, Gallery, List)
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						ui.Text(c, "Layout").
							Font(theme.UIFamily()).
							FontSize(10.5).
							FontWeight(600).
							TextColor(design.ColorMutedForeground()).
							Padding(2, 4)

						for _, l := range collectionViewLayouts {
							lay := l
							selected := vw.ViewType == lay.Key || (vw.ViewType == "" && lay.Key == "table")
							rowBtn := ui.ButtonBase(c.Key("vm-layout-"+lay.Key)).
								Label("Layout: "+lay.Label).
								FillWidth().
								Height(28).
								Padding(0, 8).
								Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
								Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									commitViewName(false, false)
									a.switchCollectionViewLayout(db, vw, lay.Key)
								})
							if selected {
								rowBtn.Background(design.ColorWashActive())
							} else if rowBtn.Hovered() {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								icCol := design.ColorMutedForeground()
								if selected {
									icCol = design.ColorBrandAccent()
								}
								ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
									design.Icon(c, lay.Icon, 13.5, icCol)
									ui.Text(c, lay.Label).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										FontWeight(500).
										TextColor(design.ColorForeground()).
										SingleLine()
								})
								if selected {
									design.Icon(c, "check", 13, design.ColorBrandAccent())
								}
							})
						}
					})

					// 3. Inline Group by selector when ViewType == "board" and groupable properties exist
					if vw.ViewType == "board" && len(groupableProps) > 0 {
						design.Separator(c)
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							ui.Text(c, "Group by").
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(design.ColorMutedForeground()).
								Padding(2, 4)
							for _, gp := range groupableProps {
								prop := gp
								isGroup := curGroupBy == prop.ID
								gbRow := ui.ButtonBase(c.Key("vm-gb-"+prop.ID)).
									Label("Group by: "+prop.Name).
									FillWidth().
									Height(28).
									Padding(0, 8).
									Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										a.setViewGroupByProp(db, vw, prop.ID)
									})
								if isGroup {
									gbRow.Background(design.ColorWashActive())
								} else if gbRow.Hovered() {
									gbRow.Background(design.ColorWashHover())
								}
								gbRow.Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(1).MinWidth(0).Children(func() {
										design.Icon(c, propTypeIcon(prop.Type), 13, design.ColorMutedForeground())
										ui.Text(c, prop.Name).
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											TextColor(design.ColorForeground()).
											SingleLine().Shrink(1)
									})
									if isGroup {
										design.Icon(c, "check", 13, design.ColorBrandAccent())
									}
								})
							}
						})
					}

					// 4. Duplicate, Move left/right, Delete view
					design.Separator(c)
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						renderActionRow := func(key, iconName, label string, disabled, destructive bool, onClick func()) {
							btn := ui.ButtonBase(c.Key(key)).
								Label(label).
								FillWidth().
								Height(28).
								Padding(0, 8).
								Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
								Row().Gap(8).Justify(ui.Start).AlignItems(ui.Center).
								FocusRing(false)
							if disabled {
								btn.Disabled(true).DimDisabled(false).Opacity(0.45)
							} else {
								btn.Cursor(ui.CursorPointer).OnClick(onClick)
								if btn.Hovered() {
									if destructive {
										btn.Background(design.ColorDestructiveSoft())
									} else {
										btn.Background(design.ColorWashHover())
									}
								}
							}
							fg := design.ColorForeground()
							ic := design.ColorMutedForeground()
							if destructive && !disabled {
								fg = design.ColorDestructive()
								ic = design.ColorDestructive()
							}
							btn.Children(func() {
								design.Icon(c, iconName, 13.5, ic)
								ui.Text(c, label).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(400).
									TextColor(fg).
									SingleLine()
							})
						}

						renderActionRow("vm-duplicate", "copy", "Duplicate view", false, false, func() {
							commitViewName(false, false)
							a.duplicateCollectionView(db, vw, embedBlockID)
						})
						renderActionRow("vm-move-left", "arrow-left", "Move left", viewIdx <= 0, false, func() {
							commitViewName(false, false)
							a.moveCollectionView(views, viewIdx, -1)
						})
						renderActionRow("vm-move-right", "arrow-right", "Move right", viewIdx < 0 || viewIdx >= len(views)-1, false, func() {
							commitViewName(false, false)
							a.moveCollectionView(views, viewIdx, 1)
						})
						renderActionRow("vm-delete", "trash-2", "Delete view", len(views) <= 1 || viewIdx < 0, true, func() {
							a.deleteCollectionView(db.ID, vw.ID)
						})
					})
				})
				if c.Shortcut(0, ui.KeyEscape) {
					cs.viewMenuName = cs.viewMenuLastSaved
					cs.viewMenuOpen = false
					a.st.Invalidate()
				}
			}).
			Modal().
			Absolute().Left(left).Top(top)
	})
}

func renderMiniLayoutGlyph(c *ui.Context, layoutKey string, active bool) {
	bar := design.ColorMutedForeground()
	soft := design.ColorBorder()
	if active {
		bar = design.ColorBrandAccent()
		soft = design.Alpha(design.ColorBrandAccent(), 0.35)
	}
	frame := ui.Box(c).Size(36, 22).Radius(4).Padding(3).
		Background(design.ColorSurfaceSubtle()).
		Border(0.5, soft).Shrink(0)
	frame.Children(func() {
		switch layoutKey {
		case "board":
			ui.Row(c).Fill().Gap(2).AlignItems(ui.Start).Children(func() {
				ui.Box(c).Grow(1).Basis(0).Height(14).Radius(2).Background(soft)
				ui.Box(c).Grow(1).Basis(0).Height(10).Radius(2).Background(bar)
				ui.Box(c).Grow(1).Basis(0).Height(12).Radius(2).Background(soft)
			})
		case "gallery":
			ui.Column(c).Fill().Gap(2).Children(func() {
				ui.Row(c).FillWidth().Grow(1).Gap(2).Children(func() {
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(2).Background(bar)
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(2).Background(soft)
				})
				ui.Row(c).FillWidth().Grow(1).Gap(2).Children(func() {
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(2).Background(soft)
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(2).Background(soft)
				})
			})
		case "list":
			ui.Column(c).Fill().Gap(2.5).Justify(ui.Center).Children(func() {
				for i := 0; i < 3; i++ {
					col := soft
					if i == 0 {
						col = bar
					}
					ui.Row(c).FillWidth().Gap(2).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(2.5, 2.5).Radius(1.5).Background(bar)
						ui.Box(c).Grow(1).Height(2).Radius(1).Background(col)
					})
				}
			})
		case "calendar":
			ui.Column(c).Fill().Gap(1.5).Children(func() {
				ui.Box(c).FillWidth().Height(3).Radius(1).Background(bar)
				for r := 0; r < 2; r++ {
					ui.Row(c).FillWidth().Grow(1).Gap(1.5).Children(func() {
						for col := 0; col < 4; col++ {
							bg := soft
							if r == 0 && col == 2 {
								bg = bar
							}
							ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(1).Background(bg)
						}
					})
				}
			})
		default: // table
			ui.Column(c).Fill().Gap(2).Children(func() {
				ui.Box(c).FillWidth().Height(3).Radius(1).Background(bar)
				ui.Row(c).FillWidth().Height(2.5).Gap(1.5).Children(func() {
					ui.Box(c).Grow(2).Basis(0).FillHeight().Radius(1).Background(soft)
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(1).Background(soft)
				})
				ui.Row(c).FillWidth().Height(2.5).Gap(1.5).Children(func() {
					ui.Box(c).Grow(2).Basis(0).FillHeight().Radius(1).Background(soft)
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(1).Background(soft)
				})
			})
		}
	})
}

func (a *App) renderAddViewPopover(c *ui.Context, db model.Database, targetBlock string) {
	cs := a.colState()
	if !cs.addViewOpen || cs.addViewTargetDB != db.ID || cs.addViewTargetBlock != targetBlock {
		return
	}
	selectedLayout := cs.addViewLayout
	selectedIdx := 0
	foundLayout := false
	for i, l := range collectionViewLayouts {
		if l.Key == selectedLayout {
			selectedIdx = i
			foundLayout = true
			break
		}
	}
	if !foundLayout {
		selectedLayout = collectionViewLayouts[0].Key
		cs.addViewLayout = selectedLayout
		selectedIdx = 0
	}
	stepLayout := func(delta int) {
		n := len(collectionViewLayouts)
		next := (selectedIdx + delta + n) % n
		cs.addViewLayout = collectionViewLayouts[next].Key
		a.st.Invalidate()
	}
	closeAdd := func() {
		cs.addViewOpen = false
		cs.addViewTargetBlock = ""
		cs.addViewName = ""
		cs.addViewLayout = ""
		cs.addViewFocus = false
		a.st.Invalidate()
	}

	left, top, fitH, _ := placePopover(c, cs.addViewRect, design.AlignStart, 268, 262, 340)
	ui.Overlay(c, func() {
		design.NewPopover("col-add-view-popover").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(closeAdd).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "New view").
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					var addViewIn ui.Element
					addViewField := design.NewField("add-view-name").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("add-view-name:input"), &cs.addViewName).
								Label("View name (optional)…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("View name (optional)…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnTextKey(func(k ui.TextKey) bool {
									switch k.Key {
									case ui.KeyDown:
										stepLayout(1)
										return true
									case ui.KeyUp:
										stepLayout(-1)
										return true
									case ui.KeyEscape:
										closeAdd()
										return true
									}
									return false
								}).
								OnSubmit(func() {
									a.addCollectionView(db.ID, cs.addViewLayout, cs.addViewName, targetBlock)
								})
							addViewIn = in
							if cs.addViewFocus {
								in.Focus()
								cs.addViewFocus = false
							}
						})
					design.AttachFieldFocus(addViewField, addViewIn)

					// Compact 2-column visual miniature layout cards (click selects & creates; ↑/↓ + Enter picks highlighted card)
					cardR := design.InnerRadius(design.SurfaceRadiusPopover(), 8)
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						for rowStart := 0; rowStart < len(collectionViewLayouts); rowStart += 2 {
							ui.Row(c).FillWidth().Gap(5).Children(func() {
								for col := 0; col < 2; col++ {
									idx := rowStart + col
									if idx >= len(collectionViewLayouts) {
										ui.Box(c).Grow(1).Shrink(1).Basis(0)
										continue
									}
									lay := collectionViewLayouts[idx]
									isSelected := lay.Key == cs.addViewLayout
									btn := ui.ButtonBase(c.Key("add-v-"+lay.Key)).
										Label(lay.Label+" view").
										Grow(1).Shrink(1).Basis(0).MinWidth(0).
										Padding(6, 7).
										Radius(cardR).
										Row().Gap(7).Justify(ui.Start).AlignItems(ui.Center).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											cs.addViewLayout = lay.Key
											a.addCollectionView(db.ID, lay.Key, cs.addViewName, targetBlock)
										})
									if btn.Hovered() && !isSelected {
										btn.Background(design.ColorWashHover()).Border(0.75, design.ColorBorder())
									} else if isSelected {
										btn.Background(design.ColorBrandAccentSoft()).Border(1, design.ColorBrandAccent())
									} else {
										btn.Border(0.75, design.ColorSurfaceRim())
									}
									btn.Children(func() {
										renderMiniLayoutGlyph(c, lay.Key, isSelected)
										fg := design.ColorForeground()
										if isSelected {
											fg = design.ColorBrandAccent()
										}
										ui.Text(c, lay.Label).
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											FontWeight(500).
											TextColor(fg).
											SingleLine().Shrink(1)
									})
								}
							})
						}
					})
				})
				if c.Shortcut(0, ui.KeyEscape) {
					closeAdd()
				}
			}).
			Modal().
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderCollectionListView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	_ model.CollectionSystemProps,
	showTags bool,
	showEdited bool,
	showCreated bool,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	totalRows int,
	isEmbedded bool,
	blockID string,
) {
	cs := a.colState()
	idx := a.workspaceIdx(snap)
	if dbIdx == nil {
		dbIdx = idx.ensureDBIndex(snap, db.ID)
	}
	keyScope := ""
	if blockID != "" {
		keyScope = blockID + ":"
	}
	ui.Column(c).Key("col-list-"+keyScope+activeView.ID).FillWidth().Padding(4, 0, 0, 0).Gap(1).Children(func() {
		if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(idx.viewFilterConfig(activeView)) {
			ui.Row(c).
				FillWidth().
				Height(40).
				Padding(0, 10).
				Gap(10).
				AlignItems(ui.Center).
				Children(func() {
					design.MutedLabel(c, "No records match the current filter.")
					if !(isEmbedded && cs.embedReadOnly) {
						design.OutlineButton("list-clear-flt").
							Size(design.ButtonXs).
							Label("Clear filter").
							OnClick(func() {
								a.clearViewFilters(db, activeView)
							}).
							Render(c)
					}
				})
		}

		const listRowH float32 = 39
		const listVirtThreshold = 36
		const listOverscan = 8
		const embedListRowCap = 40
		firstList := 0
		lastList := len(rows)
		var topListH, botListH float32
		embedListCapKey := "list:" + db.ID + ":" + activeView.ID
		embedListScrollKey := "list:" + keyScope + db.ID + ":" + activeView.ID
		embedListExpanded := isEmbedded && cs.embedExpandedRows[embedListCapKey]
		embedListCapped := false
		embedListVirt := false
		if isEmbedded && len(rows) > embedListRowCap && !embedListExpanded {
			lastList = embedListRowCap
			embedListCapped = true
		} else if embedListExpanded && len(rows) > embedExpandedVirtThreshold {
			embedListVirt = true
			embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedListScrollKey)
			vh := cs.embedBodyViewportH[embedListScrollKey]
			if vh <= 0 {
				vh = embedExpandedMaxHeight
			}
			firstList, lastList, topListH, botListH = cs.uniformWindowBIT(&cs.listBITs, embedListScrollKey, len(rows), listRowH, 0, embVScroll.Y, vh, listOverscan)
		} else if !isEmbedded && len(rows) > listVirtThreshold {
			vh := cs.viewViewportH
			if vh <= 0 {
				vh = 680
			}
			firstList, lastList, topListH, botListH = cs.uniformWindowBIT(&cs.listBITs, db.ID+":"+activeView.ID, len(rows), listRowH, 0, cs.viewScroll.Y, vh, listOverscan)
		}
		var visPropIdxBuf [32]int
		visPropIdxs := visPropIdxBuf[:0]
		for _, p := range visibleProps {
			visPropIdxs = append(visPropIdxs, dbIdx.propIndex(p.ID))
		}
		renderListRows := func() {
			if topListH > 0 {
				ui.Box(c).Key("col-list-virt-top").FillWidth().Height(topListH).Shrink(0)
			}

			for ri := firstList; ri < lastList; ri++ {
				row := rows[ri]
				dbRowIdx := dbIdx.rowIndex(row.ID)
				disp := noteDisplayTitle(row.Title, row.Excerpt)
				isEmptyTitle := strings.TrimSpace(row.Title) == "" && strings.TrimSpace(row.Excerpt) == ""
				isPeek := cs.peekNoteID == row.ID
				isSel := cs.selectedRows[row.ID]
				chkClicked := false

				var rowBtn ui.Element
				rowBtn = ui.ButtonBase(c.Key("list-row-"+keyScope+row.ID)).
					Label("List item: "+disp).
					FillWidth().
					Height(38).
					Padding(0, 10).
					Radius(design.SurfaceRadiusControl()).
					Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						if chkClicked {
							return
						}
						if !isEmbedded && (rowBtn.ClickModifiers()&ui.Shift != 0 || c.Modifiers()&ui.Shift != 0) {
							a.toggleCollectionRowSelection(row.ID, rows, true)
							return
						}
						a.openCollectionRecordOnClick(c, rowBtn, row.ID)
					})
				rowHovered := rowBtn.Hovered()
				if rowBtn.Pressed() {
					cs.peekTriggerPressed = true
				}
				if isPeek || isSel {
					rowBtn.Background(design.ColorBrandAccentSoft())
				} else if rowHovered {
					rowBtn.Background(design.ColorWashHover())
				}

				rowBtn.Children(func() {
					// Left: Reserved 18pt icon/checkbox slot (0pt jitter) + bold record title
					fg := design.ColorForeground()
					if isEmptyTitle {
						fg = design.ColorMutedForeground()
					}
					ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Box(c).Width(18).Height(18).Center().Shrink(0).Children(func() {
							if !isEmbedded && (isSel || rowHovered || len(cs.selectedRows) > 0) {
								design.Checkbox(c, isSel,
									design.WithCheckboxID("list-chk-"+row.ID),
									design.WithCheckboxOnClick(func() {
										chkClicked = true
										a.toggleCollectionRowSelection(row.ID, rows, c.Modifiers()&ui.Shift != 0)
									}),
								)
							} else {
								design.Icon(c, "file-text", 14, design.ColorMutedForeground())
							}
						})
						ui.Text(c, disp).
							Font(theme.UIFamily()).
							FontSize(design.TextSM).
							FontWeight(600).
							TextColor(fg).
							SingleLine().
							Shrink(1)
					})

					// Right: Compact capped inline chips/values (overflow folds into a +N badge with tooltip) + optional timestamps
					ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						type listPropItem struct {
							kind    string // "pill" | "check" | "text"
							label   string
							color   string
							summary string
						}
						var inlineBuf [8]listPropItem
						inlineItems := inlineBuf[:0]
						for pi, p := range visibleProps {
							var dv decodedCellVal
							hasMeta := false
							if dbRowIdx >= 0 && visPropIdxs[pi] >= 0 {
								dv = dbIdx.decodedCellAt(dbRowIdx, visPropIdxs[pi])
								hasMeta = dbIdx.propMetaSlice[visPropIdxs[pi]].HasOptions
							} else if p.Type != "created_time" && p.Type != "updated_time" {
								dv, _ = dbIdx.decodedCell(row.ID, p.ID)
								hasMeta = dbIdx.propMeta[p.ID].HasOptions
							}
							txt := dv.Text
							switch p.Type {
							case "select", "status":
								lbl, col := dv.DisplayText, dv.DisplayColor
								if !hasMeta && txt != "" {
									lbl, col = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(p.ConfigJSON), txt)
								}
								if lbl != "" {
									inlineItems = append(inlineItems, listPropItem{kind: "pill", label: lbl, color: col, summary: p.Name + ": " + lbl})
								}
							case "multi_select":
								if hasMeta {
									for _, b := range dv.MultiBadges {
										inlineItems = append(inlineItems, listPropItem{kind: "pill", label: b.Label, color: b.Color, summary: p.Name + ": " + b.Label})
									}
								} else if len(dv.MultiIDs) > 0 {
									fallbackOpts := parsePropertyOptionsOrdered(p.ConfigJSON)
									for _, id := range dv.MultiIDs {
										if lbl, col := resolveSelectOptionDisplay(fallbackOpts, id); lbl != "" {
											inlineItems = append(inlineItems, listPropItem{kind: "pill", label: lbl, color: col, summary: p.Name + ": " + lbl})
										}
									}
								}
							case "checkbox":
								if dv.Bool {
									inlineItems = append(inlineItems, listPropItem{kind: "check", label: p.Name, summary: p.Name + ": Yes"})
								}
							case "date":
								if strings.TrimSpace(txt) != "" {
									dispDate := dv.DisplayText
									if dispDate == "" {
										dispDate = formatDisplayDate(txt)
									}
									inlineItems = append(inlineItems, listPropItem{kind: "text", label: dispDate, summary: p.Name + ": " + dispDate})
								}
							case "created_time":
								if row.CreatedAt > 0 {
									ts := formatPropertyTimestamp(row.CreatedAt)
									inlineItems = append(inlineItems, listPropItem{kind: "text", label: ts, summary: p.Name + ": " + ts})
								}
							case "updated_time":
								if row.UpdatedAt > 0 {
									ts := formatPropertyTimestamp(row.UpdatedAt)
									inlineItems = append(inlineItems, listPropItem{kind: "text", label: ts, summary: p.Name + ": " + ts})
								}
							default:
								if strings.TrimSpace(txt) != "" {
									inlineItems = append(inlineItems, listPropItem{kind: "text", label: truncateRunes(txt, 24), summary: p.Name + ": " + txt})
								}
							}
						}
						maxInline := 3
						if isEmbedded {
							maxInline = 2
						}
						shownItems := inlineItems
						var hiddenSummaries []string
						if len(inlineItems) > maxInline {
							shownItems = inlineItems[:maxInline]
							hiddenSummaries = make([]string, 0, len(inlineItems)-maxInline)
							for _, hi := range inlineItems[maxInline:] {
								hiddenSummaries = append(hiddenSummaries, hi.summary)
							}
						}
						for _, it := range shownItems {
							switch it.kind {
							case "pill":
								renderSemanticPill(c, it.label, it.color)
							case "check":
								ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
									design.Icon(c, "check", 11, design.ColorBrandAccent())
									ui.Text(c, it.label).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
								})
							default:
								ui.Text(c, it.label).
									Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
							}
						}
						if len(hiddenSummaries) > 0 {
							ui.Row(c).Key("list-more-props-"+keyScope+row.ID).
								Padding(1, 6).
								Radius(design.RadiusPill).
								Background(design.ColorSurfaceSubtle()).
								Border(0.5, design.ColorBorder()).
								Tooltip(strings.Join(hiddenSummaries, "\n")).
								AlignItems(ui.Center).
								Children(func() {
									ui.Text(c, fmt.Sprintf("+%d", len(hiddenSummaries))).
										Font(theme.UIFamily()).
										FontSize(10.5).
										FontWeight(500).
										TextColor(design.ColorMutedForeground()).
										SingleLine()
								})
						}

						if showTags && len(row.Tags) > 0 {
							shownTags := row.Tags
							extra := 0
							if len(shownTags) > 2 {
								extra = len(shownTags) - 2
								shownTags = shownTags[:2]
							}
							for _, t := range shownTags {
								a.renderCollectionGlobalTagPill(c, snap, t)
							}
							if extra > 0 {
								ui.Text(c, fmt.Sprintf("+%d", extra)).
									Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
							}
						}

						bothTimestamps := showEdited && showCreated && row.UpdatedAt > 0 && row.CreatedAt > 0
						if showEdited && row.UpdatedAt > 0 {
							ts := formatRelativeTime(row.UpdatedAt)
							if bothTimestamps {
								ts = "Edited " + ts
							}
							ui.Text(c, ts).
								Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
						}
						if showCreated && row.CreatedAt > 0 {
							ts := formatRelativeTime(row.CreatedAt)
							if bothTimestamps {
								ts = "Created " + ts
							}
							ui.Text(c, ts).
								Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
						}
					})
				})
			}
			if botListH > 0 {
				ui.Box(c).Key("col-list-virt-bot").FillWidth().Height(botListH).Shrink(0)
			}
		}
		if embedListVirt {
			embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedListScrollKey)
			vsc := ui.Scroll(c).Key("embed-list-vscroll-" + keyScope + activeView.ID).
				TrackScroll(embVScroll).
				FillWidth().
				MaxHeight(embedExpandedMaxHeight)
			if mh := vsc.Bounds().H; mh > 0 {
				cs.setViewportDim(&cs.embedBodyViewportH, embedListScrollKey, mh)
			}
			design.ApplyScrollbar(vsc, 0)
			vsc.Children(func() {
				ui.Column(c).FillWidth().Gap(1).Children(renderListRows)
			})
		} else {
			renderListRows()
		}
		if embedListCapped {
			showAllBtn := ui.ButtonBase(c.Key("embed-list-show-all-"+activeView.ID)).
				Label(fmt.Sprintf("Show all %d records", len(rows))).
				FillWidth().
				Height(34).
				Padding(0, 10).
				Radius(design.SurfaceRadiusControl()).
				Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					if cs.embedExpandedRows == nil {
						cs.embedExpandedRows = make(map[string]bool)
					}
					cs.embedExpandedRows[embedListCapKey] = true
					a.st.Invalidate()
				})
			if showAllBtn.Hovered() {
				showAllBtn.Background(design.ColorWashHover())
			}
			showAllBtn.Children(func() {
				ui.Text(c, fmt.Sprintf("Show all %d records", len(rows))).
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(500).
					TextColor(design.ColorBrandAccent()).
					SingleLine()
			})
		}

		// Calm "+ New record" bottom row (omitted in read-only previews)
		if !(isEmbedded && cs.embedReadOnly) {
			newBtn := ui.ButtonBase(c.Key("col-list-new-row-"+db.ID)).
				Label("New record").
				Tooltip(newRecordTooltipIndexed(dbIdx)).
				FillWidth().
				Height(36).
				Padding(0, 10).
				Radius(design.SurfaceRadiusControl()).
				Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					a.createCollectionRecordFromView(db.ID, allProps, activeView, "", "")
				})
			if newBtn.Pressed() {
				cs.peekTriggerPressed = true
			}
			if newBtn.Hovered() {
				newBtn.Background(design.ColorWashHover())
			}
			newBtn.Children(func() {
				design.Icon(c, "plus", 13.5, design.ColorMutedForeground())
				ui.Text(c, "New record").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(400).
					TextColor(design.ColorMutedForeground()).
					SingleLine()
			})
		}
	})
}

func (a *App) renderBoardGroupByPopover(c *ui.Context, db model.Database, views []model.View, props []model.PropertyDefinition, targetBlock string) {
	cs := a.colState()
	if !cs.groupByMenuOpen || cs.groupByTargetBlock != targetBlock {
		return
	}
	if cs.groupByTargetDBID != "" && cs.groupByTargetDBID != db.ID {
		return
	}
	var targetView model.View
	for _, v := range views {
		if v.ID == cs.groupByTargetView {
			targetView = v
			break
		}
	}
	if targetView.ID == "" {
		return
	}
	var groupable []model.PropertyDefinition
	for _, p := range props {
		if isSelectLikePropType(p.Type) {
			groupable = append(groupable, p)
		}
	}
	if len(groupable) == 0 {
		cs.groupByMenuOpen = false
		return
	}
	if cs.groupByMenuIdx < 0 || cs.groupByMenuIdx >= len(groupable) {
		cs.groupByMenuIdx = 0
	}
	curGroupBy := parseViewGroupByPropID(targetView)
	left, top, fitH, _ := placePopover(c, cs.groupByMenuRect, design.AlignStart, 212, 180, 280)
	closeGB := func() {
		cs.groupByMenuOpen = false
		cs.groupByTargetDBID = ""
		cs.groupByTargetBlock = ""
		a.st.Invalidate()
	}
	ui.Overlay(c, func() {
		design.NewPopover("col-groupby-popover").
			Menu().
			Width(212).
			Fit(fitH).
			MenuNav(design.MenuNav{
				Count: len(groupable),
				Index: cs.groupByMenuIdx,
				OnIndex: func(next int) {
					cs.groupByMenuIdx = next
					a.st.Invalidate()
				},
				OnSelect: func(idx int) {
					if idx >= 0 && idx < len(groupable) {
						a.setViewGroupByProp(db, targetView, groupable[idx].ID)
					}
				},
				OnClose: closeGB,
			}).
			OnClickOutside(closeGB).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Group by")
				for i, p := range groupable {
					prop := p
					design.NewMenuItem("gb-prop-" + prop.ID).
						Icon(propTypeIcon(prop.Type)).
						Label(prop.Name).
						Checked(curGroupBy == prop.ID).
						Selected(i == cs.groupByMenuIdx).
						OnClick(func() {
							a.setViewGroupByProp(db, targetView, prop.ID)
						}).
						Render(c).
						Label("Group by: " + prop.Name)
				}
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderBoardAddGroupPopover(c *ui.Context, db model.Database, views []model.View, props []model.PropertyDefinition, targetBlock string) {
	cs := a.colState()
	if !cs.boardAddGroupOpen || cs.boardAddGroupDBID != db.ID || cs.boardAddGroupBlock != targetBlock {
		return
	}
	closePop := func() {
		cs.boardAddGroupOpen = false
		cs.boardAddGroupName = ""
	}
	var groupable []model.PropertyDefinition
	for _, p := range props {
		if isSelectLikePropType(p.Type) {
			groupable = append(groupable, p)
		}
	}
	commitGroup := func() {
		lbl := strings.TrimSpace(cs.boardAddGroupName)
		if lbl == "" {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			closePop()
			return
		}
		if len(groupable) == 0 {
			newOpt := collectionPropDraftOption{
				ID:    newOptionID(),
				Label: lbl,
				Color: "blue",
				Group: inferStatusGroup(lbl),
			}
			cfgJSON := encodePropertyConfig([]collectionPropDraftOption{newOpt}, model.PropVisibilityAlwaysShow, true)
			dbIDCopy := db.ID
			if _, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
				DatabaseID: &dbIDCopy,
				Name:       "Status",
				Type:       "status",
				ConfigJSON: cfgJSON,
			}); err != nil {
				a.ToastError("Failed to create Status property", err.Error())
				return
			}
		} else {
			groupProp := groupable[0]
			for _, v := range views {
				if v.ID == cs.boardAddGroupView {
					if wantID := parseViewGroupByPropID(v); wantID != "" {
						for _, gp := range groupable {
							if gp.ID == wantID {
								groupProp = gp
								break
							}
						}
					}
					break
				}
			}
			existingOpts := parsePropertyOptionsOrdered(groupProp.ConfigJSON)
			for _, ex := range existingOpts {
				if strings.EqualFold(strings.TrimSpace(ex.Label), lbl) {
					a.ToastError("Duplicate group", fmt.Sprintf("%q already exists", lbl))
					return
				}
			}
			color := collectionSemanticPalette[len(existingOpts)%len(collectionSemanticPalette)]
			grp := ""
			if groupProp.Type == "status" {
				grp = inferStatusGroup(lbl)
			}
			newOpt := collectionPropDraftOption{
				ID:    newOptionID(),
				Label: lbl,
				Color: color,
				Group: grp,
			}
			updatedOpts := append(existingOpts, newOpt)
			cfgJSON := encodePropertyConfig(updatedOpts, parsePropertyRecordVisibility(groupProp.ConfigJSON), true)
			if _, err := ops.UpdateProperty(context.Background(), groupProp.ID, noteops.UpdatePropertyInput{
				ConfigJSON: &cfgJSON,
			}); err != nil {
				a.ToastError("Failed to add group", err.Error())
				return
			}
		}
		closePop()
		_ = a.st.Refresh(context.Background())
	}

	addGroupTitle := "Create Status group"
	if len(groupable) > 0 {
		activeGP := groupable[0]
		for _, v := range views {
			if v.ID == cs.boardAddGroupView {
				if wantID := parseViewGroupByPropID(v); wantID != "" {
					for _, gp := range groupable {
						if gp.ID == wantID {
							activeGP = gp
							break
						}
					}
				}
				break
			}
		}
		if nm := strings.TrimSpace(activeGP.Name); nm != "" {
			addGroupTitle = "Add option to " + nm
		}
	}

	anchor := cs.boardAddGroupRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 320, Y: 180, W: 220, H: 32}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 240, 120, 180)
	ui.Overlay(c, func() {
		design.NewPopover("col-board-add-group-popover").
			Padded().
			Width(240).
			Fit(fitH).
			OnClickOutside(closePop).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, addGroupTitle).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					var grpIn ui.Element
					grpField := design.NewField("board-add-group-input").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("board-add-group-input:input"), &cs.boardAddGroupName).
								Label("Group name…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Group name…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnSubmit(func() { commitGroup() })
							grpIn = in
							if cs.boardAddGroupFocus {
								in.Focus()
								cs.boardAddGroupFocus = false
							}
						})
					design.AttachFieldFocus(grpField, grpIn)

					ui.Row(c).FillWidth().Justify(ui.End).Gap(6).AlignItems(ui.Center).Children(func() {
						design.GhostButton("board-add-group-cancel").Size(design.ButtonXs).Label("Cancel").OnClick(closePop).Render(c)
						design.PrimaryButton("board-add-group-create").Size(design.ButtonXs).Label("Create").OnClick(commitGroup).Render(c)
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

type boardLaneSpec struct {
	colKey        string
	optID         string
	label         string
	colorName     string
	optIdx        int
	colRows       []noteops.NoteSummary
	dropClearHint bool
	collapsed     bool
	width         float32
}

func (a *App) renderCollectionBoardPlaceholderOrView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showTags bool,
	showEdited bool,
	showCreated bool,
	rows []noteops.NoteSummary,
	rowsVer uint64,
	totalRows int,
) {
	idx := a.workspaceIdx(snap)
	a.renderCollectionBoardView(c, snap, dbIdx, db, activeView, idx.dbSystemProps(db), props, visibleProps, showTags, showEdited, showCreated, rows, rowsVer, totalRows, false, "")
}

func (a *App) renderCollectionBoardView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showTags bool,
	showEdited bool,
	showCreated bool,
	rows []noteops.NoteSummary,
	rowsVer uint64,
	totalRows int,
	isEmbedded bool,
	blockID string,
) {
	cs := a.colState()
	idx := a.workspaceIdx(snap)
	if dbIdx == nil {
		dbIdx = idx.ensureDBIndex(snap, db.ID)
	}
	keyScope := ""
	if blockID != "" {
		keyScope = blockID + ":"
	}
	boardScopeKey := keyScope + activeView.ID
	filterCfg := idx.viewFilterConfig(activeView)
	var groupableProps []model.PropertyDefinition
	for _, p := range allProps {
		if isSelectLikePropType(p.Type) {
			groupableProps = append(groupableProps, p)
		}
	}

	hasGroupProp := len(groupableProps) > 0
	var groupProp model.PropertyDefinition
	var opts []collectionPropDraftOption
	if hasGroupProp {
		groupProp = groupableProps[0]
		if wantID := filterCfg.GroupBy; wantID != "" {
			for _, gp := range groupableProps {
				if gp.ID == wantID {
					groupProp = gp
					break
				}
			}
		}
		if meta, ok := dbIdx.propMeta[groupProp.ID]; ok && meta.HasOptions {
			opts = meta.Options
		} else {
			opts = parsePropertyOptionsOrdered(groupProp.ConfigJSON)
		}
	}

	toggleBoardColCollapsed := func(colKey string) {
		next := parseViewFilterConfig(activeView.FilterJSON)
		if slices.Contains(next.CollapsedCols, colKey) {
			filtered := make([]string, 0, len(next.CollapsedCols))
			for _, k := range next.CollapsedCols {
				if k != colKey {
					filtered = append(filtered, k)
				}
			}
			next.CollapsedCols = filtered
		} else {
			next.CollapsedCols = append(next.CollapsedCols, colKey)
		}
		a.saveViewFilterConfig(db, activeView, next)
	}

	wasDraggingBoard := cs.boardDraggingDBID == db.ID
	anyDraggingBoard := false

	ui.Column(c).Key("col-board-" + keyScope + activeView.ID).FillWidth().Gap(10).Children(func() {
		// Group by switcher + Hide empty columns toggle bar
		if len(groupableProps) > 1 || (hasGroupProp && !(isEmbedded && cs.embedReadOnly)) {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				if len(groupableProps) > 1 {
					gbOpen := cs.groupByMenuOpen && cs.groupByTargetView == activeView.ID && cs.groupByTargetBlock == blockID
					gbChev := "chevron-down"
					if gbOpen {
						gbChev = "chevron-up"
					}
					var gbBtn ui.Element
					gbBtn = design.GhostButton("board-groupby-" + keyScope + activeView.ID).
						Size(design.ButtonXs).
						Icon(propTypeIcon(groupProp.Type)).
						Label("Group by: " + groupProp.Name).
						IconEnd(gbChev).
						Selected(gbOpen).
						Tooltip("Change board grouping").
						OnClick(func() {
							was := cs.groupByMenuOpen && cs.groupByTargetView == activeView.ID && cs.groupByTargetBlock == blockID
							a.closeCollectionPopovers()
							if !was {
								cs.groupByMenuOpen = true
								cs.groupByTargetDBID = db.ID
								cs.groupByTargetView = activeView.ID
								cs.groupByTargetBlock = blockID
								cs.groupByMenuIdx = 0
								cs.groupByMenuRect = gbBtn.Bounds()
							}
						}).
						Render(c).
						Label("Group by")
				}
				if hasGroupProp && !(isEmbedded && cs.embedReadOnly) {
					hideIcon := "eye-off"
					if filterCfg.HideEmptyCols {
						hideIcon = "eye"
					}
					design.GhostButton("board-hide-empty-" + keyScope + activeView.ID).
						Size(design.ButtonXs).
						Icon(hideIcon).
						Label("Hide empty columns").
						Selected(filterCfg.HideEmptyCols).
						Tooltip("Hide columns with zero cards").
						OnClick(func() {
							next := parseViewFilterConfig(activeView.FilterJSON)
							next.HideEmptyCols = !next.HideEmptyCols
							a.saveViewFilterConfig(db, activeView, next)
						}).
						Render(c)
				}
			})
		}

		if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(filterCfg) {
			ui.Column(c).FillWidth().Padding(28, 16).Center().Gap(8).
				Radius(design.SurfaceRadiusCard()).Border(1, design.ColorBorder()).
				Children(func() {
					design.MutedLabel(c, "No records match the current filter.")
					if !(isEmbedded && cs.embedReadOnly) {
						design.OutlineButton("board-clear-flt").
							Size(design.ButtonXs).
							Label("Clear filter").
							OnClick(func() {
								a.clearViewFilters(db, activeView)
							}).
							Render(c)
					}
				})
			return
		}

		// Memoize Board lane buckets keyed by (effectiveRowsVer, groupByPropID, propsSig).
		bKey := boardBucketsCacheKey{
			effectiveRowsVer: rowsVer,
			groupByPropID:    groupProp.ID,
			propsSig:         dbIdx.propsSig,
			hasGroupProp:     hasGroupProp,
		}
		var (
			buckets    map[string][]noteops.NoteSummary
			optIDByVal map[string]string
			ungrouped  []noteops.NoteSummary
		)
		if snap.Version > 0 && rowsVer > 0 {
			if cached := cs.boardBucketsCache[boardScopeKey]; cached != nil && cached.key == bKey {
				buckets = cached.buckets
				optIDByVal = cached.optIDByVal
				ungrouped = cached.ungrouped
			}
		}
		if optIDByVal == nil {
			buckets = make(map[string][]noteops.NoteSummary, len(opts)+1)
			optIDByVal = make(map[string]string, len(opts)*2)
			for _, o := range opts {
				optIDByVal[o.ID] = o.ID
				optIDByVal[o.Label] = o.ID
			}
			if hasGroupProp {
				gpIdx := dbIdx.propIndex(groupProp.ID)
				for _, r := range rows {
					var val string
					if ri := dbIdx.rowIndex(r.ID); ri >= 0 && gpIdx >= 0 {
						val = dbIdx.decodedCellAt(ri, gpIdx).Text
					} else if dv, ok := dbIdx.decodedCell(r.ID, groupProp.ID); ok {
						val = dv.Text
					}
					if oid, ok := optIDByVal[val]; ok {
						buckets[oid] = append(buckets[oid], r)
					} else {
						ungrouped = append(ungrouped, r)
					}
				}
			} else {
				ungrouped = rows
			}
			if snap.Version > 0 && rowsVer > 0 {
				if cs.boardBucketsCache == nil {
					cs.boardBucketsCache = make(map[string]*cachedBoardBuckets, 4)
				} else if len(cs.boardBucketsCache) >= 16 {
					clear(cs.boardBucketsCache)
				}
				cs.boardBucketsCache[boardScopeKey] = &cachedBoardBuckets{
					key:        bKey,
					buckets:    buckets,
					optIDByVal: optIDByVal,
					ungrouped:  ungrouped,
				}
			}
		}

		// Horizontal columns layout with lane virtualization (+1 lane overscan).
		var laneBuf [16]boardLaneSpec
		var laneWBuf [16]float32
		lanes := laneBuf[:0]
		laneWidths := laneWBuf[:0]
		appendLane := func(colKey, optID, label, colorName string, optIdx int, colRows []noteops.NoteSummary, dropClearHint bool) {
			collapsed := slices.Contains(filterCfg.CollapsedCols, colKey) && !dropClearHint
			colW := float32(256)
			if collapsed {
				colW = 48
			}
			lanes = append(lanes, boardLaneSpec{
				colKey:        colKey,
				optID:         optID,
				label:         label,
				colorName:     colorName,
				optIdx:        optIdx,
				colRows:       colRows,
				dropClearHint: dropClearHint,
				collapsed:     collapsed,
				width:         colW,
			})
			laneWidths = append(laneWidths, colW)
		}
		if !hasGroupProp {
			appendLane("no-status", "", "Ungrouped", "slate", -1, ungrouped, false)
		} else {
			for i, o := range opts {
				colRows := buckets[o.ID]
				if filterCfg.HideEmptyCols && len(colRows) == 0 && !wasDraggingBoard {
					continue
				}
				appendLane(o.ID, o.ID, o.Label, o.Color, i, colRows, false)
			}
			emptyGroupLabel := "Ungrouped"
			if gpName := strings.TrimSpace(groupProp.Name); gpName != "" {
				emptyGroupLabel = "No " + strings.ToLower(gpName)
			}
			if len(ungrouped) > 0 || len(opts) == 0 {
				appendLane("no-status", "", emptyGroupLabel, "slate", -1, ungrouped, false)
			} else if wasDraggingBoard {
				appendLane("no-status", "", emptyGroupLabel, "slate", -1, nil, true)
			}
		}
		boardHState := cs.getScrollState(&cs.boardHScroll, boardScopeKey)
		const boardLaneGap float32 = 12
		colScroll := ui.ScrollHorizontal(c).Key("board-hscroll-" + boardScopeKey).TrackScroll(boardHState).FillWidth()
		if bw := colScroll.Bounds().W; bw > 0 {
			cs.setViewportDim(&cs.boardViewportW, boardScopeKey, bw)
		}
		laneVPW := cs.boardViewportW[boardScopeKey]
		if wasDraggingBoard {
			laneVPW = 0 // Keep all drop-target lanes live while actively dragging a card.
		}
		firstLane, lastLane, leftLaneW, rightLaneW := computeHorizontalVisibleWindow(laneWidths, boardLaneGap, 0, boardHState.X, laneVPW, 1)
		design.ApplyScrollbar(colScroll, 0)
		colScroll.Children(func() {
			ui.Row(c).Gap(0).AlignItems(ui.Start).Padding(2, 2, 8, 2).Children(func() {
				boardHeightLRU := cs.getHeightLRU(&cs.boardCardHeights, activeView.ID)
				renderColumn := func(lane boardLaneSpec) {
					colKey, optID, label, colorName, optIdx, colRows, dropClearHint := lane.colKey, lane.optID, lane.label, lane.colorName, lane.optIdx, lane.colRows, lane.dropClearHint
					collapsed := lane.collapsed
					colW := lane.width
					colBox := ui.Column(c).Key("board-col-"+keyScope+colKey).
						Width(colW).
						Shrink(0).
						Padding(10).
						Gap(8).
						Radius(design.SurfaceRadiusCard()).
						Background(design.ColorSurfaceSubtle()).
						Border(1, design.ColorBorder()).
						Transition(design.WithMotion(c, design.TransitionColors()))
					if dropClearHint {
						colBox.BorderStyle(ui.BorderDashed)
					}

					if hasGroupProp {
						dragOver := false
						if p, ok := ui.DragOver[boardCardDragPayload](colBox); ok && p.NoteID != "" && p.DBID == db.ID {
							dragOver = true
						}
						if p, ok := ui.Drop[boardCardDragPayload](colBox); ok && p.NoteID != "" && p.DBID == db.ID {
							dv, _ := dbIdx.decodedCell(p.NoteID, groupProp.ID)
							curOptID := optIDByVal[dv.Text]
							if curOptID != optID {
								a.saveCollectionCellValue(p.NoteID, groupProp, optID, false)
							}
						}
						if dragOver {
							colBox.Background(design.ColorBrandAccentSoft()).
								Border(1, design.ColorBrandAccent())
						}
					}

					if collapsed {
						colBox.MinHeight(120).AlignItems(ui.Center).
							Tooltip(fmt.Sprintf("%s (%d) · click to expand", label, len(colRows)))
						colBox.Children(func() {
							design.GhostButton("board-col-expand-" + keyScope + colKey).
								Size(design.ButtonXs).
								Width(26).Height(26).PaddingX(0).
								Icon("chevron-right").
								Tooltip("Expand " + label).
								OnClick(func() { toggleBoardColCollapsed(colKey) }).
								Render(c).
								Label("Expand column: " + label)
							if optID != "" {
								_, _, dot := design.SemanticTagColors(colorName)
								ui.Box(c).Size(8, 8).Radius(4).Background(dot).Shrink(0)
							}
							ui.Text(c, strconv.Itoa(len(colRows))).
								Font(theme.UIFamily()).FontSize(11).FontWeight(600).
								TextColor(design.ColorMutedForeground()).SingleLine()
							ui.Text(c, truncateRunes(label, 4)).
								Font(theme.UIFamily()).FontSize(10).
								TextColor(design.ColorMutedForeground()).SingleLine()
						})
						return
					}

					cardR := design.InnerRadius(design.SurfaceRadiusCard(), 10)

					colBox.Children(func() {
						// Column Header (count pill + reserved-slot "..." column actions menu)
						colHdrRow := ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6)
						colHdrHovered := colHdrRow.Hovered()
						colMenuOpen := cs.boardColMenuOpen && cs.boardColMenuDBID == db.ID && cs.boardColMenuViewID == activeView.ID && cs.boardColMenuBlockID == blockID && cs.boardColMenuOptID == colKey
						colHdrRow.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).Shrink(1).MinWidth(0).Children(func() {
								if optID != "" {
									renderSemanticPill(c, label, colorName)
								} else {
									ui.Text(c, label).Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
								}
								ui.Text(c, strconv.Itoa(len(colRows))).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(0)
							})
							if !(isEmbedded && cs.embedReadOnly) && !dropClearHint {
								menuOp := float32(0)
								if colHdrHovered || colMenuOpen {
									menuOp = 1
								}
								menuSlot := ui.Box(c).Key("board-col-more-slot-"+keyScope+colKey).Size(22, 22).Center().Shrink(0)
								design.AnimateOpacity(c, menuSlot, menuOp).Children(func() {
									var moreBtn ui.Element
									moreBtn = design.GhostButton("board-col-more-" + keyScope + colKey).
										Size(design.ButtonXs).
										Width(22).Height(22).PaddingX(0).
										Icon("ellipsis").
										Tooltip("Column options").
										Selected(colMenuOpen).
										OnClick(func() {
											was := colMenuOpen
											a.closeCollectionPopovers()
											if !was {
												cs.boardColMenuOpen = true
												cs.boardColMenuDBID = db.ID
												cs.boardColMenuViewID = activeView.ID
												cs.boardColMenuBlockID = blockID
												cs.boardColMenuPropID = groupProp.ID
												cs.boardColMenuOptID = colKey
												cs.boardColMenuOptIdx = optIdx
												cs.boardColMenuRename = label
												cs.boardColMenuRenameOrig = label
												cs.boardColMenuFocus = false
												cs.boardColMenuRect = moreBtn.Bounds()
												a.st.Invalidate()
											}
										}).
										Render(c).
										Label("Column options: " + label)
								})
							}
						})

						if dropClearHint && len(colRows) == 0 {
							ui.Row(c).FillWidth().Padding(14, 8).Center().Children(func() {
								ui.Text(c, "Drop here to clear "+strings.ToLower(strings.TrimSpace(groupProp.Name))).
									Font(theme.UIFamily()).FontSize(11).
									TextColor(design.ColorMutedForeground())
							})
							return
						}

						// Cards in column (draggable across columns, Liquid Glass card styling + vertical-only hover lift).
						const boardColVirtThreshold = 24
						const boardColOverscan = 5
						const boardCardGap float32 = 8
						renderBoardCard := func(r noteops.NoteSummary) ui.Element {
							row := r
							isSel := cs.selectedRows[row.ID]
							isPeek := cs.peekNoteID == row.ID
							chkClicked := false
							var card ui.Element
							card = ui.ButtonBase(c.Key("board-card-"+keyScope+row.ID)).
								Label("Card: "+noteDisplayTitle(row.Title, row.Excerpt)).
								FillWidth().
								Padding(10, 12).
								Radius(cardR).
								Column().Gap(6).AlignItems(ui.Start).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionCardHover())).
								Drag(boardCardDragPayload{NoteID: row.ID, DBID: db.ID}).
								OnClick(func() {
									if chkClicked {
										return
									}
									if !isEmbedded && (card.ClickModifiers()&ui.Shift != 0 || c.Modifiers()&ui.Shift != 0) {
										a.toggleCollectionRowSelection(row.ID, rows, true)
										return
									}
									a.openCollectionRecordOnClick(c, card, row.ID)
								})
							if card.Dragging() {
								anyDraggingBoard = true
							}
							cardHovered := card.Hovered()
							if card.Pressed() {
								cs.peekTriggerPressed = true
							}
							design.ApplyGlassCardState(c, card, cardR, isSel || isPeek, cardHovered)
							if cardHovered && !isSel && !isPeek && !c.Preferences().ReduceMotion {
								card.Translate(0, -1.5)
							}
							card.Children(func() {
								ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
									ui.Text(c, noteDisplayTitle(row.Title, row.Excerpt)).
										Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).
										TextColor(design.ColorForeground()).SingleLine().Grow(1).Shrink(1).MinWidth(0)
									if !isEmbedded {
										chkOpacity := float32(0)
										if isSel || cardHovered || len(cs.selectedRows) > 0 {
											chkOpacity = 1
										}
										chkSlot := ui.Box(c).Key("board-chk-slot-" + keyScope + row.ID).Width(16).Height(16).Center().Shrink(0)
										design.AnimateOpacity(c, chkSlot, chkOpacity).Children(func() {
											design.Checkbox(c, isSel,
												design.WithCheckboxID("board-chk-"+keyScope+row.ID),
												design.WithCheckboxOnClick(func() {
													chkClicked = true
													a.toggleCollectionRowSelection(row.ID, rows, c.Modifiers()&ui.Shift != 0)
												}),
											)
										})
									}
								})

								if sysProps.Content && strings.TrimSpace(row.Excerpt) != "" {
									exPlain, exSegs := cs.parseMiniPlainCached(row.Excerpt, 72)
									a.renderMiniTextBlock(c, "", exPlain, exSegs, miniTextOpts{
										fontSize:   11.5,
										lineHeight: 16,
										maxLines:   2,
										color:      design.ColorMutedForeground(),
									})
								}

								excludeID := ""
								if hasGroupProp {
									excludeID = groupProp.ID
								}
								a.renderCardPropSummaryChips(c, dbIdx, row, visibleProps, excludeID)

								if showTags && len(row.Tags) > 0 {
									ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
										for _, t := range row.Tags {
											a.renderCollectionGlobalTagPill(c, snap, t)
										}
									})
								}

								bothTS := showEdited && showCreated && row.UpdatedAt > 0 && row.CreatedAt > 0
								if (showEdited && row.UpdatedAt > 0) || (showCreated && row.CreatedAt > 0) {
									ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
										if showEdited && row.UpdatedAt > 0 {
											ts := formatRelativeTime(row.UpdatedAt)
											if bothTS {
												ts = "Edited " + ts
											}
											ui.Text(c, ts).
												Font(theme.UIFamily()).FontSize(10.5).
												TextColor(design.ColorMutedForeground()).SingleLine()
										}
										if showCreated && row.CreatedAt > 0 {
											ts := "Created " + formatRelativeTime(row.CreatedAt)
											ui.Text(c, ts).
												Font(theme.UIFamily()).FontSize(10.5).
												TextColor(design.ColorMutedForeground()).SingleLine()
										}
									})
								}
							})
							return card
						}

						if len(colRows) > boardColVirtThreshold {
							colStateKey := keyScope + activeView.ID + ":" + colKey
							vscState := cs.getScrollState(&cs.boardColScroll, colStateKey)
							colMaxH := float32(480)
							if !isEmbedded {
								vh := cs.viewViewportH
								if vh <= 0 {
									vh = 680
								}
								colMaxH = max(420, vh-130)
							}
							defaultCardH := float32(72)
							if sysProps.Content {
								defaultCardH += 24
							}
							if showEdited {
								defaultCardH += 16
							}
							laneBIT := cs.getHeightBIT(&cs.boardLaneBITs, colStateKey)
							if rowsVer == 0 || laneBIT.gen != rowsVer || laneBIT.n != len(colRows) || laneBIT.defH != defaultCardH || laneBIT.gap != float64(boardCardGap) {
								laneBIT.gen = rowsVer
								laneBIT.defH = defaultCardH
								laneBIT.reset(len(colRows), boardCardGap, func(i int) float32 {
									if h, ok := boardHeightLRU.Get(colRows[i].ID); ok && h > 0 {
										return h
									}
									return defaultCardH
								})
							}
							firstC, lastC, topH, botH := laneBIT.window(vscState.Y, colMaxH, boardColOverscan)

							vsc := ui.Scroll(c).Key("board-col-vscroll-" + colStateKey).TrackScroll(vscState).FillWidth().MaxHeight(colMaxH)
							design.ApplyScrollbar(vsc, 0)
							vsc.Children(func() {
								ui.Column(c).FillWidth().Gap(0).Children(func() {
									if topH > 0 {
										ui.Box(c).Key("board-col-vtop-" + colKey).FillWidth().Height(topH).Shrink(0)
									}
									if firstC < lastC {
										ui.Column(c).FillWidth().Gap(boardCardGap).Children(func() {
											for ci := firstC; ci < lastC; ci++ {
												r := colRows[ci]
												cardEl := renderBoardCard(r)
												if h := cardEl.Bounds().H; h > 20 {
													if prev, existed := boardHeightLRU.Set(r.ID, h); !existed || math.Abs(float64(h-prev)) >= 0.25 {
														laneBIT.update(ci, h)
													}
												}
											}
										})
									}
									if botH > 0 {
										ui.Box(c).Key("board-col-vbot-" + colKey).FillWidth().Height(botH).Shrink(0)
									}
								})
							})
						} else {
							for _, r := range colRows {
								renderBoardCard(r)
							}
						}

						// Calm structured bottom "+ New" button inside each column (omitted in read-only embeds)
						if !(isEmbedded && cs.embedReadOnly) {
							newCardBtn := ui.ButtonBase(c.Key("board-new-"+colKey)).
								Label("New card in "+label).
								Tooltip(newRecordTooltipIndexed(dbIdx)).
								FillWidth().
								Height(30).
								Padding(0, 8).
								Radius(cardR).
								Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									propID := ""
									if hasGroupProp {
										propID = groupProp.ID
									}
									a.createCollectionRecordFromView(db.ID, allProps, activeView, propID, optID)
								})
							if newCardBtn.Pressed() {
								cs.peekTriggerPressed = true
							}
							if newCardBtn.Hovered() {
								newCardBtn.Background(design.ColorWashHover())
							}
							newCardBtn.Children(func() {
								design.Icon(c, "plus", 13, design.ColorMutedForeground())
								ui.Text(c, "New").
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(500).
									TextColor(design.ColorMutedForeground()).
									SingleLine()
							})
						}
					})
				}

				if leftLaneW > 0 {
					ui.Box(c).Width(leftLaneW).Shrink(0)
				}
				if firstLane < lastLane {
					ui.Row(c).Gap(boardLaneGap).AlignItems(ui.Start).Children(func() {
						for li := firstLane; li < lastLane; li++ {
							renderColumn(lanes[li])
						}
					})
				}
				if rightLaneW > 0 {
					ui.Box(c).Width(rightLaneW).Shrink(0)
				}

				// Trailing structured calm muted "+ Add group" column button (omitted in read-only previews)
				if !(isEmbedded && cs.embedReadOnly) {
					addCol := ui.Column(c).Key("board-add-group-col-"+keyScope+activeView.ID).Width(200).Shrink(0).Padding(4, 0, 0, 0)
					if len(lanes) > 0 {
						addCol.Margin(0, 0, 0, boardLaneGap)
					}
					addCol.Children(func() {
						addGroupBtn := ui.ButtonBase(c.Key("board-add-group-"+keyScope+activeView.ID)).
							Label("Add group").
							Height(30).
							Padding(0, 10).
							Radius(design.SurfaceRadiusControl()).
							Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer)
						addGroupBtn.OnClick(func() {
							was := cs.boardAddGroupOpen && cs.boardAddGroupDBID == db.ID && cs.boardAddGroupView == activeView.ID && cs.boardAddGroupBlock == blockID
							a.closeCollectionPopovers()
							if !was {
								cs.boardAddGroupOpen = true
								cs.boardAddGroupDBID = db.ID
								cs.boardAddGroupView = activeView.ID
								cs.boardAddGroupBlock = blockID
								cs.boardAddGroupName = ""
								cs.boardAddGroupFocus = true
								cs.boardAddGroupRect = addGroupBtn.Bounds()
								a.st.Invalidate()
							}
						})
						if addGroupBtn.Hovered() || (cs.boardAddGroupOpen && cs.boardAddGroupDBID == db.ID && cs.boardAddGroupView == activeView.ID && cs.boardAddGroupBlock == blockID) {
							addGroupBtn.Background(design.ColorWashHover())
						}
						addGroupBtn.Children(func() {
							design.Icon(c, "plus", 13.5, design.ColorMutedForeground())
							ui.Text(c, "Add group").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
					})
				}
			})
		})
	})
	if anyDraggingBoard {
		cs.boardDraggingDBID = db.ID
	} else if cs.boardDraggingDBID == db.ID {
		cs.boardDraggingDBID = ""
	}
}

func (a *App) renderBoardColumnMenuPopover(
	c *ui.Context,
	db model.Database,
	views []model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.boardColMenuOpen || cs.boardColMenuDBID != db.ID || cs.boardColMenuBlockID != targetBlock {
		return
	}
	var targetView model.View
	for _, v := range views {
		if v.ID == cs.boardColMenuViewID {
			targetView = v
			break
		}
	}
	if targetView.ID == "" {
		return
	}
	var groupProp *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.boardColMenuPropID {
			cp := props[i]
			groupProp = &cp
			break
		}
	}
	colKey := cs.boardColMenuOptID
	isOptionCol := groupProp != nil && colKey != "no-status" && colKey != ""
	var opts []collectionPropDraftOption
	optIdx := -1
	if isOptionCol {
		opts = a.cachedPropOptions(db.ID, *groupProp)
		for i, o := range opts {
			if o.ID == colKey {
				optIdx = i
				break
			}
		}
		if optIdx < 0 {
			isOptionCol = false
		}
	}
	filterCfg := parseViewFilterConfig(targetView.FilterJSON)
	isCollapsed := slices.Contains(filterCfg.CollapsedCols, colKey)

	closeMenu := func() {
		cs.boardColMenuOpen = false
		cs.boardColMenuDBID = ""
		cs.boardColMenuViewID = ""
		cs.boardColMenuBlockID = ""
		cs.boardColMenuPropID = ""
		cs.boardColMenuOptID = ""
		cs.boardColMenuFocus = false
		a.st.Invalidate()
	}
	saveOpts := func(nextOpts []collectionPropDraftOption) bool {
		ops := a.st.NoteOps()
		if ops == nil || groupProp == nil {
			return false
		}
		cfgJSON := encodePropertyConfig(nextOpts, parsePropertyRecordVisibility(groupProp.ConfigJSON), true)
		if _, err := ops.UpdateProperty(context.Background(), groupProp.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &cfgJSON,
		}); err != nil {
			a.ToastError("Failed to update column", err.Error())
			return false
		}
		_ = a.st.Refresh(context.Background())
		return true
	}
	commitRename := func() {
		if !isOptionCol || optIdx < 0 || optIdx >= len(opts) {
			return
		}
		desired := strings.TrimSpace(cs.boardColMenuRename)
		if desired == "" || desired == opts[optIdx].Label {
			return
		}
		for i, o := range opts {
			if i != optIdx && strings.EqualFold(strings.TrimSpace(o.Label), desired) {
				a.ToastError("Duplicate group", fmt.Sprintf("%q already exists", desired))
				cs.boardColMenuRename = opts[optIdx].Label
				return
			}
		}
		nextOpts := append([]collectionPropDraftOption(nil), opts...)
		nextOpts[optIdx].Label = desired
		if saveOpts(nextOpts) {
			cs.boardColMenuRenameOrig = desired
		}
	}

	estH := float32(104)
	if isOptionCol {
		estH = 228
	}
	left, top, fitH, _ := placePopover(c, cs.boardColMenuRect, design.AlignEnd, 224, estH, 320)
	ui.Overlay(c, func() {
		design.NewPopover("board-col-menu-pop").
			Padded().
			Width(224).
			Fit(fitH).
			OnClickOutside(func() {
				commitRename()
				closeMenu()
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					if isOptionCol {
						var rnIn ui.Element
						rnField := design.NewField("bcol-rename").
							Size(design.FieldSm).
							Render(c, func(c *ui.Context) {
								in := ui.TextInputBase(c.Key("bcol-rename:input"), &cs.boardColMenuRename).
									Label("Column name").
									Grow(1).FillHeight().MinWidth(0).
									Font(theme.UIFamily()).FontSize(design.TextXS).
									TextColor(design.ColorForeground()).
									Placeholder("Group name…").
									PlaceholderColor(design.ColorFieldPlaceholder()).
									CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
									FocusRing(false).
									OnTextKey(func(k ui.TextKey) bool {
										if k.Key == ui.KeyEscape {
											cs.boardColMenuRename = cs.boardColMenuRenameOrig
											k.SetText(cs.boardColMenuRenameOrig)
											closeMenu()
											return true
										}
										return false
									})
								rnIn = in
								if in.Submitted() {
									commitRename()
									closeMenu()
								} else if in.FocusLeft() {
									commitRename()
								}
							})
						design.AttachFieldFocus(rnField, rnIn)

						ui.Row(c).FillWidth().Padding(2, 2).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							curCol := opts[optIdx].Color
							for _, cn := range collectionSemanticPalette {
								colName := cn
								bg, _, dot := design.SemanticTagColors(colName)
								sw := ui.ButtonBase(c.Key("bcol-color-"+colName)).
									Label("Column color: "+colName).
									Tooltip(strings.ToUpper(colName[:1])+colName[1:]).
									Size(24, 24).Radius(design.RadiusPill).
									Center().Background(bg).
									FocusRing(false).Cursor(ui.CursorPointer).
									OnClick(func() {
										nextOpts := append([]collectionPropDraftOption(nil), opts...)
										nextOpts[optIdx].Color = colName
										saveOpts(nextOpts)
									})
								if curCol == colName {
									sw.Border(1.5, design.ColorBrandAccent())
								} else {
									sw.Border(0.5, design.ColorBorder())
								}
								sw.Children(func() {
									ui.Box(c).Size(9, 9).Radius(4.5).Background(dot)
								})
							}
						})

						design.Separator(c)

						design.NewMenuItem("bcol-move-left").
							Icon("arrow-left").
							Label("Move left").
							Disabled(optIdx <= 0).
							OnClick(func() {
								if optIdx > 0 {
									nextOpts := append([]collectionPropDraftOption(nil), opts...)
									nextOpts[optIdx-1], nextOpts[optIdx] = nextOpts[optIdx], nextOpts[optIdx-1]
									saveOpts(nextOpts)
								}
							}).
							Render(c)
						design.NewMenuItem("bcol-move-right").
							Icon("arrow-right").
							Label("Move right").
							Disabled(optIdx >= len(opts)-1).
							OnClick(func() {
								if optIdx >= 0 && optIdx < len(opts)-1 {
									nextOpts := append([]collectionPropDraftOption(nil), opts...)
									nextOpts[optIdx], nextOpts[optIdx+1] = nextOpts[optIdx+1], nextOpts[optIdx]
									saveOpts(nextOpts)
								}
							}).
							Render(c)
						design.Separator(c)
					}

					colLbl := "Collapse column"
					colIcon := "chevron-left"
					if isCollapsed {
						colLbl = "Expand column"
						colIcon = "chevron-right"
					}
					design.NewMenuItem("bcol-collapse").
						Icon(colIcon).
						Label(colLbl).
						OnClick(func() {
							next := parseViewFilterConfig(targetView.FilterJSON)
							if isCollapsed {
								filtered := make([]string, 0, len(next.CollapsedCols))
								for _, k := range next.CollapsedCols {
									if k != colKey {
										filtered = append(filtered, k)
									}
								}
								next.CollapsedCols = filtered
							} else {
								next.CollapsedCols = append(next.CollapsedCols, colKey)
							}
							closeMenu()
							a.saveViewFilterConfig(db, targetView, next)
						}).
						Render(c)

					design.NewMenuItem("bcol-hide-empty").
						Icon("eye-off").
						Label("Hide empty columns").
						Checked(filterCfg.HideEmptyCols).
						OnClick(func() {
							next := parseViewFilterConfig(targetView.FilterJSON)
							next.HideEmptyCols = !next.HideEmptyCols
							closeMenu()
							a.saveViewFilterConfig(db, targetView, next)
						}).
						Render(c)
				})
				if c.Shortcut(0, ui.KeyEscape) {
					closeMenu()
				}
			}).
			Modal().
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderCollectionGalleryPlaceholderOrView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showTags bool,
	showEdited bool,
	showCreated bool,
	rows []noteops.NoteSummary,
	rowsVer uint64,
	totalRows int,
) {
	a.renderCollectionGalleryView(c, snap, dbIdx, db, activeView, sysProps, props, visibleProps, showTags, showEdited, showCreated, rows, rowsVer, totalRows, false, "")
}

func (a *App) renderCollectionGalleryView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showTags bool,
	showEdited bool,
	showCreated bool,
	rows []noteops.NoteSummary,
	rowsVer uint64,
	totalRows int,
	isEmbedded bool,
	blockID string,
) {
	cs := a.colState()
	idx := a.workspaceIdx(snap)
	if dbIdx == nil {
		dbIdx = idx.ensureDBIndex(snap, db.ID)
	}
	keyScope := ""
	if blockID != "" {
		keyScope = blockID + ":"
	}
	if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(idx.viewFilterConfig(activeView)) {
		ui.Column(c).FillWidth().Padding(28, 16).Center().Gap(8).
			Radius(design.SurfaceRadiusCard()).Border(1, design.ColorBorder()).
			Children(func() {
				design.MutedLabel(c, "No records match the current filter.")
				if !(isEmbedded && cs.embedReadOnly) {
					design.OutlineButton("gallery-clear-flt").
						Size(design.ButtonXs).
						Label("Clear filter").
						OnClick(func() {
							a.clearViewFilters(db, activeView)
						}).
						Render(c)
				}
			})
		return
	}

	galOuter := ui.Column(c).Key("col-gallery-outer-" + keyScope + db.ID).FillWidth()
	availW := galOuter.Bounds().W
	if availW <= 0 && !isEmbedded {
		availW = a.collectionWorkspaceWidth(c, a.st.Prefs()) - 56
		if cs.peekNoteID != "" || cs.editingTemplateID != "" {
			availW -= 536
		}
	}
	cols := 3
	if isEmbedded && cs.embedCompact {
		cols = 1
	} else if availW > 0 {
		switch {
		case availW >= 1040:
			cols = 4
		case availW >= 720:
			cols = 3
		case availW >= 440:
			cols = 2
		default:
			cols = 1
		}
	} else if cs.peekNoteID != "" || cs.editingTemplateID != "" || isEmbedded {
		cols = 2
	}

	// Find first visible Select / Status property for top tag badge (reusing pre-parsed propMeta).
	var firstSelect *model.PropertyDefinition
	firstSelectPIdx := -1
	hasFirstSelectMeta := false
	for i := range visibleProps {
		if isSelectLikePropType(visibleProps[i].Type) {
			firstSelect = &visibleProps[i]
			firstSelectPIdx = dbIdx.propIndex(firstSelect.ID)
			if meta, ok := dbIdx.propMeta[firstSelect.ID]; ok && meta.HasOptions {
				hasFirstSelectMeta = true
			}
			break
		}
	}

	const galleryVirtThreshold = 16
	const galleryGap float32 = 12
	const embedGalleryCap = 40
	embedGalCapKey := "gal:" + db.ID + ":" + activeView.ID
	embedGalScrollKey := "gal:" + keyScope + db.ID + ":" + activeView.ID
	embedGalExpanded := isEmbedded && cs.embedExpandedRows[embedGalCapKey]
	displayRows := rows
	embedCapped := false
	if isEmbedded && len(rows) > embedGalleryCap && !embedGalExpanded {
		displayRows = rows[:embedGalleryCap]
		embedCapped = true
	}

	totalSlots := len(displayRows)
	if !(isEmbedded && cs.embedReadOnly) {
		totalSlots++ // trailing "+ New" card inside the gallery grid
	}
	totalGridRows := (totalSlots + cols - 1) / cols
	firstGridRow := 0
	lastGridRow := totalGridRows
	var topSpacerH, botSpacerH float32
	embedGalVirt := embedGalExpanded && len(displayRows) > embedExpandedVirtThreshold
	virtualized := (!isEmbedded && len(displayRows) > galleryVirtThreshold) || embedGalVirt
	colsStr := strconv.Itoa(cols)
	galLRUKey := activeView.ID + ":" + colsStr
	galKeyPrefix := galLRUKey + ":"
	galleryRowItemID := func(gr int) string {
		start := gr * cols
		if start < len(displayRows) {
			return displayRows[start].ID
		}
		return "__new__"
	}
	var galHeightLRU *virtHeightLRU
	var galBIT *heightBIT
	if virtualized {
		defaultRowH := float32(98)
		if sysProps.Content {
			defaultRowH += 34
		}
		if showEdited {
			defaultRowH += 18
		}
		scrollY := cs.viewScroll.Y
		vh := cs.viewViewportH
		if embedGalVirt {
			scrollY = cs.getScrollState(&cs.embedBodyScroll, embedGalScrollKey).Y
			vh = cs.embedBodyViewportH[embedGalScrollKey]
			if vh <= 0 {
				vh = embedExpandedMaxHeight
			}
		} else if vh <= 0 {
			vh = 680
		}
		galHeightLRU = cs.getHeightLRU(&cs.galleryRowHeights, galLRUKey)
		galBITKey := keyScope + galLRUKey
		galBIT = cs.getHeightBIT(&cs.galleryBITs, galBITKey)
		if rowsVer == 0 || galBIT.gen != rowsVer || galBIT.n != totalGridRows || galBIT.defH != defaultRowH || galBIT.extraInt != cols || galBIT.gap != float64(galleryGap) {
			galBIT.gen = rowsVer
			galBIT.defH = defaultRowH
			galBIT.extraInt = cols
			galBIT.reset(totalGridRows, galleryGap, func(gr int) float32 {
				if h, ok := galHeightLRU.Get(galleryRowItemID(gr)); ok && h > 0 {
					return h
				}
				return defaultRowH
			})
		}
		firstGridRow, lastGridRow, topSpacerH, botSpacerH = galBIT.window(scrollY, vh, 2)
	}

	renderGridRows := func() {
		for gr := firstGridRow; gr < lastGridRow; gr++ {
			start := gr * cols
			end := min(totalSlots, start+cols)
			rowItemID := galleryRowItemID(gr)
			rowEl := ui.Row(c).Key("gal-row-" + galKeyPrefix + rowItemID).FillWidth().Gap(galleryGap).AlignItems(ui.Stretch)
			rowEl.Children(func() {
				for i := start; i < end; i++ {
					if i == len(displayRows) {
						newCard := ui.ButtonBase(c.Key("gal-new-card-"+keyScope+db.ID)).
							Label("New gallery record").
							Tooltip(newRecordTooltipIndexed(dbIdx)).
							Grow(1).Shrink(1).Basis(0).MinWidth(0).
							MinHeight(88).
							Padding(14, 16).
							Radius(design.SurfaceRadiusCard()).
							Row().Gap(6).Center().
							Background(design.ColorSurfaceSubtle()).
							Border(1, design.ColorBorder()).
							BorderStyle(ui.BorderDashed).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								a.createCollectionRecordFromView(db.ID, allProps, activeView, "", "")
							})
						if newCard.Pressed() {
							cs.peekTriggerPressed = true
						}
						if newCard.Hovered() {
							newCard.Background(design.ColorWashHover())
						}
						newCard.Children(func() {
							design.Icon(c, "plus", 14, design.ColorMutedForeground())
							ui.Text(c, "New").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
						continue
					}

					row := displayRows[i]
					dbRowIdx := dbIdx.rowIndex(row.ID)
					isSel := cs.selectedRows[row.ID]
					isPeek := cs.peekNoteID == row.ID
					galCardR := design.SurfaceRadiusCard()
					chkClicked := false
					var card ui.Element
					card = ui.ButtonBase(c.Key("gal-card-"+keyScope+row.ID)).
						Label("Gallery card: "+noteDisplayTitle(row.Title, row.Excerpt)).
						Grow(1).Shrink(1).Basis(0).MinWidth(0).
						Padding(14, 16).
						Radius(galCardR).
						Column().Gap(8).AlignItems(ui.Start).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						Transition(design.WithMotion(c, design.TransitionCardHover())).
						OnClick(func() {
							if chkClicked {
								return
							}
							if !isEmbedded && (card.ClickModifiers()&ui.Shift != 0 || c.Modifiers()&ui.Shift != 0) {
								a.toggleCollectionRowSelection(row.ID, rows, true)
								return
							}
							a.openCollectionRecordOnClick(c, card, row.ID)
						})
					cardHovered := card.Hovered()
					if card.Pressed() {
						cs.peekTriggerPressed = true
					}
					design.ApplyGlassCardState(c, card, galCardR, isSel || isPeek, cardHovered)
					if cardHovered && !isSel && !isPeek && !c.Preferences().ReduceMotion {
						card.Translate(0, -1.5)
					}
					card.Children(func() {
						// Cover thumbnail banner when record has a CoverBlobHash
						if coverHash := strings.TrimSpace(row.CoverBlobHash); coverHash != "" {
							bmp := a.st.GetBlobBitmap(coverHash, 640)
							covR := design.InnerRadius(galCardR, 8)
							covBox := ui.Box(c).Key("gal-cov-"+keyScope+row.ID).
								FillWidth().
								Height(112).
								Shrink(0).
								Radius(covR).
								Background(design.ColorSurfaceSubtle()).
								Border(0.5, design.ColorSurfaceRim()).
								Clip()
							covBox.Children(func() {
								if bmp != nil {
									ui.Image(c, bmp).Fill().Fit(ui.Cover)
								} else {
									ui.Row(c).Fill().Center().Children(func() {
										design.Icon(c, "image", 18, design.ColorMutedForeground())
									})
								}
							})
						}
						// Title + first visible Select pill + reserved-slot selection checkbox (0pt hover shift!)
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
							ui.Text(c, noteDisplayTitle(row.Title, row.Excerpt)).
								Font(theme.UIFamily()).FontSize(14).FontWeight(600).
								TextColor(design.ColorForeground()).SingleLine().Grow(1).Shrink(1).MinWidth(0)
							ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
								if firstSelect != nil {
									var dv decodedCellVal
									if dbRowIdx >= 0 && firstSelectPIdx >= 0 {
										dv = dbIdx.decodedCellAt(dbRowIdx, firstSelectPIdx)
									} else {
										dv, _ = dbIdx.decodedCell(row.ID, firstSelect.ID)
									}
									lbl, col := dv.DisplayText, dv.DisplayColor
									if !hasFirstSelectMeta && dv.Text != "" {
										lbl, col = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(firstSelect.ConfigJSON), dv.Text)
									}
									if lbl != "" {
										renderSemanticPill(c, lbl, col)
									}
								}
								if !isEmbedded {
									showChk := isSel || cardHovered || len(cs.selectedRows) > 0
									chkWrap := ui.Box(c).Key("gal-chk-slot-"+row.ID).
										Size(16, 16).Center().Shrink(0)
									chkWrap.Children(func() {
										if showChk {
											ui.Box(c).Key("gal-chk-inner-" + row.ID).
												Center().
												Transition(design.WithMotion(c, design.TransitionOpacity())).
												Children(func() {
													design.Checkbox(c, isSel,
														design.WithCheckboxID("gal-chk-"+row.ID),
														design.WithCheckboxOnClick(func() {
															chkClicked = true
															a.toggleCollectionRowSelection(row.ID, rows, c.Modifiers()&ui.Shift != 0)
														}),
													)
												})
										}
									})
								}
							})
						})

						if sysProps.Content && strings.TrimSpace(row.Excerpt) != "" {
							exPlain, exSegs := cs.parseMiniPlainCached(row.Excerpt, 96)
							a.renderMiniTextBlock(c, "", exPlain, exSegs, miniTextOpts{
								fontSize:   12,
								lineHeight: 17,
								maxLines:   2,
								color:      design.ColorMutedForeground(),
							})
						}

						excludeID := ""
						if firstSelect != nil {
							excludeID = firstSelect.ID
						}
						a.renderCardPropSummaryChips(c, dbIdx, row, visibleProps, excludeID)

						if showTags && len(row.Tags) > 0 {
							ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
								for _, t := range row.Tags {
									a.renderCollectionGlobalTagPill(c, snap, t)
								}
							})
						}

						if (showEdited && row.UpdatedAt > 0) || (showCreated && row.CreatedAt > 0) {
							ui.Row(c).FillWidth().Wrap().Padding(4, 0, 0, 0).AlignItems(ui.Center).Gap(8).Children(func() {
								if showEdited && row.UpdatedAt > 0 {
									ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
										design.Icon(c, "clock", 11, design.ColorMutedForeground())
										ui.Text(c, "Edited "+formatRelativeTime(row.UpdatedAt)).
											Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
									})
								}
								if showCreated && row.CreatedAt > 0 {
									ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
										if !(showEdited && row.UpdatedAt > 0) {
											design.Icon(c, "clock", 11, design.ColorMutedForeground())
										}
										ui.Text(c, "Created "+formatRelativeTime(row.CreatedAt)).
											Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
									})
								}
							})
						}
					})
				}
				// Pad incomplete final row so cards keep uniform column width
				for pad := end - start; pad < cols; pad++ {
					ui.Box(c).Grow(1).Shrink(1).Basis(0)
				}
			})
			if virtualized {
				if h := rowEl.Bounds().H; h > 30 {
					if prev, existed := galHeightLRU.Set(rowItemID, h); !existed || math.Abs(float64(h-prev)) >= 0.25 {
						galBIT.update(gr, h)
					}
				}
			}
		}
	}

	galOuter.Children(func() {
		if virtualized {
			renderVirtCol := func() {
				ui.Column(c).Key("col-gallery-" + keyScope + db.ID).FillWidth().Gap(0).Children(func() {
					if topSpacerH > 0 {
						ui.Box(c).Key("col-gal-virt-top-" + keyScope + db.ID).FillWidth().Height(topSpacerH).Shrink(0)
					}
					if firstGridRow < lastGridRow {
						ui.Column(c).Key("col-gal-virt-window-" + keyScope + db.ID).FillWidth().Gap(galleryGap).Children(renderGridRows)
					}
					if botSpacerH > 0 {
						ui.Box(c).Key("col-gal-virt-bot-" + keyScope + db.ID).FillWidth().Height(botSpacerH).Shrink(0)
					}
				})
			}
			if embedGalVirt {
				embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedGalScrollKey)
				vsc := ui.Scroll(c).Key("embed-gal-vscroll-" + keyScope + activeView.ID).
					TrackScroll(embVScroll).
					FillWidth().
					MaxHeight(embedExpandedMaxHeight)
				if mh := vsc.Bounds().H; mh > 0 {
					cs.setViewportDim(&cs.embedBodyViewportH, embedGalScrollKey, mh)
				}
				design.ApplyScrollbar(vsc, 0)
				vsc.Children(renderVirtCol)
			} else {
				renderVirtCol()
			}
		} else {
			ui.Column(c).Key("col-gallery-" + keyScope + db.ID).FillWidth().Gap(galleryGap).Children(func() {
				renderGridRows()
				if embedCapped {
					showAllBtn := ui.ButtonBase(c.Key("embed-gal-show-all-" + keyScope + activeView.ID)).
						Label(fmt.Sprintf("Show all %d cards", len(rows))).
						FillWidth().
						Height(32).
						Radius(design.SurfaceRadiusControl()).
						Row().Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							if cs.embedExpandedRows == nil {
								cs.embedExpandedRows = make(map[string]bool)
							}
							cs.embedExpandedRows[embedGalCapKey] = true
							a.st.Invalidate()
						})
					if showAllBtn.Hovered() {
						showAllBtn.Background(design.ColorWashHover())
					}
					showAllBtn.Children(func() {
						ui.Text(c, fmt.Sprintf("Show all %d cards", len(rows))).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorBrandAccent()).
							SingleLine()
					})
				}
			})
		}
	})
}

func (a *App) renderCollectionCalendarView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	allProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	rowsVer uint64,
	totalRows int,
	isEmbedded bool,
	blockID string,
) {
	cs := a.colState()
	idx := a.workspaceIdx(snap)
	if dbIdx == nil {
		dbIdx = idx.ensureDBIndex(snap, db.ID)
	}
	keyScope := ""
	if blockID != "" {
		keyScope = blockID + ":"
	}
	viewKey := keyScope + activeView.ID

	var dateProps []model.PropertyDefinition
	for _, p := range allProps {
		if p.Type == "date" {
			dateProps = append(dateProps, p)
		}
	}
	if len(dateProps) == 0 {
		ui.Column(c).Key("col-cal-nodate-"+viewKey).
			FillWidth().
			Padding(44, 24).
			Center().
			Gap(10).
			Radius(design.SurfaceRadiusCard()).
			Border(0.75, design.ColorSurfaceRim()).
			Children(func() {
				design.Icon(c, "calendar", 28, design.ColorMutedForeground())
				ui.Text(c, "Add a Date property to use Calendar").
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FontWeight(600).
					TextColor(design.ColorForeground())
				design.MutedLabel(c, "Records with a date appear automatically on the monthly grid.")
				if !(isEmbedded && cs.embedReadOnly) {
					design.AccentButton("cal-create-date-prop-" + viewKey).
						Size(design.ButtonSm).
						Icon("plus").
						Label("Create Date property").
						OnClick(func() {
							ops := a.st.NoteOps()
							if ops == nil || db.ID == "" {
								return
							}
							dbCopy := db.ID
							cfgJSON := encodePropertyConfig(nil, model.PropVisibilityAlwaysShow, false)
							if _, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
								DatabaseID: &dbCopy,
								Name:       "Date",
								Type:       "date",
								ConfigJSON: cfgJSON,
							}); err != nil {
								a.ToastError("Failed to create Date property", err.Error())
								return
							}
							_ = a.st.Refresh(context.Background())
							a.ToastSuccess("Created Date property")
						}).
						Render(c)
				}
			})
		return
	}

	filterCfg := idx.viewFilterConfig(activeView)
	dateProp := dateProps[0]
	if filterCfg.CalendarDateProp != "" {
		for _, dp := range dateProps {
			if dp.ID == filterCfg.CalendarDateProp {
				dateProp = dp
				break
			}
		}
	}

	now := a.templateNow()
	todayISO := now.Format("2006-01-02")
	if cs.calendarYear == nil {
		cs.calendarYear = make(map[string]int)
	}
	if cs.calendarMonth == nil {
		cs.calendarMonth = make(map[string]time.Month)
	}
	year := cs.calendarYear[viewKey]
	month := cs.calendarMonth[viewKey]
	if year <= 0 || month < time.January || month > time.December {
		year = now.Year()
		month = now.Month()
		cs.calendarYear[viewKey] = year
		cs.calendarMonth[viewKey] = month
	}

	calKey := calendarBucketsCacheKey{
		effectiveRowsVer: rowsVer,
		year:             year,
		month:            month,
		datePropID:       dateProp.ID,
	}
	var byDay map[string][]noteops.NoteSummary
	undatedCount := 0
	if snap.Version > 0 && rowsVer > 0 {
		if cached := cs.calendarBucketsCache[viewKey]; cached != nil && cached.key == calKey {
			byDay = cached.byDay
			undatedCount = cached.undatedCount
		}
	}
	if byDay == nil {
		byDay = make(map[string][]noteops.NoteSummary)
		dpIdx := dbIdx.propIndex(dateProp.ID)
		for _, r := range rows {
			var raw string
			if ri := dbIdx.rowIndex(r.ID); ri >= 0 && dpIdx >= 0 {
				raw = dbIdx.decodedCellAt(ri, dpIdx).Text
			} else if dv, ok := dbIdx.decodedCell(r.ID, dateProp.ID); ok {
				raw = dv.Text
			}
			if t, ok := parseISODate(raw); ok {
				k := t.Format("2006-01-02")
				byDay[k] = append(byDay[k], r)
			} else {
				undatedCount++
			}
		}
		if snap.Version > 0 && rowsVer > 0 {
			if cs.calendarBucketsCache == nil {
				cs.calendarBucketsCache = make(map[string]*cachedCalendarBuckets, 4)
			} else if len(cs.calendarBucketsCache) >= 16 {
				clear(cs.calendarBucketsCache)
			}
			cs.calendarBucketsCache[viewKey] = &cachedCalendarBuckets{
				key:          calKey,
				byDay:        byDay,
				undatedCount: undatedCount,
			}
		}
	}

	firstOfMonth := time.Date(year, month, 1, 0, 0, 0, 0, time.Local)
	startOffset := int(firstOfMonth.Weekday()) // Sunday = 0
	gridStart := firstOfMonth.AddDate(0, 0, -startOffset)
	daysInMonth := firstOfMonth.AddDate(0, 1, -1).Day()
	numWeeks := (startOffset + daysInMonth + 6) / 7
	if numWeeks < 5 {
		numWeeks = 5
	}

	cellMinH := float32(104)
	maxChips := 3
	if isEmbedded {
		cellMinH = 78
		maxChips = 2
	}
	weekdays := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	readOnly := isEmbedded && cs.embedReadOnly
	gridR := design.SurfaceRadiusCard()

	ui.Column(c).Key("col-calendar-"+viewKey).FillWidth().Padding(8, 0, 0, 0).Gap(10).Children(func() {
		// Header bar: Month YYYY (+ optional undated count & date-property selector) | < Today >
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, firstOfMonth.Format("January 2006")).
					Font(theme.UIFamily()).
					FontSize(15).
					FontWeight(600).
					TextColor(design.ColorForeground()).
					SingleLine()
				if len(dateProps) > 1 {
					propOpen := cs.calendarPropMenuOpen && cs.calendarPropMenuView == activeView.ID && cs.calendarPropMenuBlock == blockID
					var dpBtn ui.Element
					dpBtn = design.GhostButton("cal-prop-btn-" + viewKey).
						Size(design.ButtonXs).
						Icon("calendar").
						Label(dateProp.Name).
						IconEnd("chevron-down").
						Selected(propOpen).
						Tooltip("Choose calendar date property").
						OnClick(func() {
							was := propOpen
							a.closeCollectionPopovers()
							if !was {
								cs.calendarPropMenuOpen = true
								cs.calendarPropMenuDBID = db.ID
								cs.calendarPropMenuView = activeView.ID
								cs.calendarPropMenuBlock = blockID
								cs.calendarPropMenuIdx = 0
								cs.calendarPropMenuRect = dpBtn.Bounds()
								a.st.Invalidate()
							}
						}).
						Render(c).
						Label("Calendar date property: " + dateProp.Name)
				}
				if undatedCount > 0 {
					ui.Text(c, fmt.Sprintf("%d undated", undatedCount)).
						Font(theme.UIFamily()).
						FontSize(11).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				}
			})

			navPill := ui.Row(c).Key("cal-nav-pill-"+viewKey).
				AlignItems(ui.Center).
				Gap(2).
				Padding(2).
				Radius(design.RadiusPill).
				Background(design.ColorSurfaceSubtle()).
				Border(0.5, design.ColorSurfaceRim()).
				Shrink(0)
			navPill.Children(func() {
				design.GhostButton("cal-prev-" + viewKey).
					Size(design.ButtonXs).
					Width(24).Height(22).PaddingX(0).
					Radius(design.RadiusPill).
					Icon("chevron-left").
					Tooltip("Previous month").
					OnClick(func() {
						prev := firstOfMonth.AddDate(0, -1, 0)
						cs.calendarYear[viewKey] = prev.Year()
						cs.calendarMonth[viewKey] = prev.Month()
						a.st.Invalidate()
					}).
					Render(c).
					Label("Previous month")
				design.GhostButton("cal-today-" + viewKey).
					Size(design.ButtonXs).
					Height(22).PaddingX(8).
					Radius(design.RadiusPill).
					Label("Today").
					OnClick(func() {
						cs.calendarYear[viewKey] = now.Year()
						cs.calendarMonth[viewKey] = now.Month()
						a.st.Invalidate()
					}).
					Render(c)
				design.GhostButton("cal-next-" + viewKey).
					Size(design.ButtonXs).
					Width(24).Height(22).PaddingX(0).
					Radius(design.RadiusPill).
					Icon("chevron-right").
					Tooltip("Next month").
					OnClick(func() {
						next := firstOfMonth.AddDate(0, 1, 0)
						cs.calendarYear[viewKey] = next.Year()
						cs.calendarMonth[viewKey] = next.Month()
						a.st.Invalidate()
					}).
					Render(c).
					Label("Next month")
			})
		})

		if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(filterCfg) {
			ui.Row(c).FillWidth().Padding(8, 12).Gap(10).AlignItems(ui.Center).
				Radius(design.SurfaceRadiusControl()).Border(0.5, design.ColorBorder()).
				Children(func() {
					design.MutedLabel(c, "No records match the current filter.")
					if !readOnly {
						design.OutlineButton("cal-clear-flt-" + viewKey).
							Size(design.ButtonXs).
							Label("Clear filter").
							OnClick(func() { a.clearViewFilters(db, activeView) }).
							Render(c)
					}
				})
		}

		// 7-column Tahoe month grid
		gridBox := ui.Column(c).Key("cal-grid-" + viewKey).
			FillWidth().
			Radius(gridR).
			Clip()
		design.ApplyLiquidGlass(c, gridBox, design.GlassCard, gridR)
		gridBox.Children(func() {
			// Weekday labels row
			ui.Row(c).FillWidth().Height(28).
				Background(design.ColorSurfaceSubtle()).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorSurfaceRim()).
				AlignItems(ui.Center).
				Children(func() {
					for _, wd := range weekdays {
						ui.Row(c).Grow(1).Shrink(1).Basis(0).MinWidth(0).
							Padding(0, 8).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, wd).
									Font(theme.UIFamily()).
									FontSize(10.5).
									FontWeight(600).
									TextColor(design.ColorMutedForeground()).
									SingleLine()
							})
					}
				})

			for w := 0; w < numWeeks; w++ {
				borderBot := float32(0.5)
				if w == numWeeks-1 {
					borderBot = 0
				}
				ui.Row(c).Key(fmt.Sprintf("cal-wk-%s-%d", viewKey, w)).
					FillWidth().
					AlignItems(ui.Stretch).
					BorderWidth(0, 0, borderBot, 0).
					BorderColor(design.ColorSurfaceRim()).
					Children(func() {
						for d := 0; d < 7; d++ {
							day := gridStart.AddDate(0, 0, w*7+d)
							iso := day.Format("2006-01-02")
							inMonth := day.Month() == month
							isToday := iso == todayISO
							dayRows := byDay[iso]
							borderRight := float32(0.5)
							if d == 6 {
								borderRight = 0
							}
							cell := ui.Column(c).Key("cal-day-"+viewKey+"-"+iso).
								Grow(1).Shrink(1).Basis(0).MinWidth(0).
								MinHeight(cellMinH).
								Padding(6, 6, 6, 6).
								Gap(4).
								BorderWidth(0, borderRight, 0, 0).
								BorderColor(design.ColorSurfaceRim())
							if !inMonth {
								cell.Background(design.Alpha(design.ColorSurfaceSubtle(), 0.45))
							}
							cellHovered := cell.Hovered()
							cell.Children(func() {
								// Day numeral + hover-revealed "+" quick-add button (reserved slot, 0pt reflow)
								ui.Row(c).FillWidth().Height(20).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
									numText := strconv.Itoa(day.Day())
									if isToday {
										ui.Row(c).Size(20, 20).Radius(10).Center().Background(design.ColorBrandAccent()).Children(func() {
											ui.Text(c, numText).
												Font(theme.UIFamily()).
												FontSize(11).
												FontWeight(600).
												TextColor(design.ColorBrandAccentForeground()).
												SingleLine()
										})
									} else {
										numCol := design.ColorForeground()
										if !inMonth {
											numCol = design.ColorPlaceholder()
										}
										ui.Text(c, numText).
											Font(theme.UIFamily()).
											FontSize(11).
											FontWeight(500).
											TextColor(numCol).
											Padding(0, 3).
											SingleLine()
									}
									if !readOnly {
										addOp := float32(0)
										if cellHovered {
											addOp = 1
										}
										addSlot := ui.Box(c).Key("cal-add-slot-"+viewKey+"-"+iso).Size(18, 18).Center().Shrink(0)
										design.AnimateOpacity(c, addSlot, addOp).Children(func() {
											isoCopy := iso
											addBtn := ui.ButtonBase(c.Key("cal-add-"+viewKey+"-"+isoCopy)).
												Label("New record on "+isoCopy).
												Tooltip("Add record on "+formatDisplayDate(isoCopy)).
												Size(18, 18).
												Radius(5).
												Center().
												FocusRing(false).
												Cursor(ui.CursorPointer).
												OnClick(func() {
													a.createCollectionRecordFromView(db.ID, allProps, activeView, dateProp.ID, isoCopy)
												})
											if addBtn.Pressed() {
												cs.peekTriggerPressed = true
											}
											if addBtn.Hovered() {
												addBtn.Background(design.ColorWashHover())
											}
											addBtn.Children(func() {
												design.Icon(c, "plus", 11, design.ColorMutedForeground())
											})
										})
									}
								})

								// Compact record chips clicking straight into Side-Peek
								expKey := viewKey + ":" + iso
								expanded := cs.calendarExpandedDays != nil && cs.calendarExpandedDays[expKey]
								limit := maxChips
								if expanded || len(dayRows) <= maxChips {
									limit = len(dayRows)
								}
								renderDayChips := func() {
									for _, r := range dayRows[:limit] {
										row := r
										isPeek := cs.peekNoteID == row.ID
										isSel := cs.selectedRows[row.ID]
										title := noteDisplayTitle(row.Title, row.Excerpt)
										var chip ui.Element
										chip = ui.ButtonBase(c.Key("cal-chip-"+viewKey+"-"+row.ID)).
											Label("Calendar record: "+title).
											Tooltip(title).
											FillWidth().
											Padding(3, 6).
											Radius(6).
											Row().AlignItems(ui.Center).Justify(ui.Start).
											FocusRing(false).
											Cursor(ui.CursorPointer).
											Transition(design.WithMotion(c, design.TransitionColors())).
											OnClick(func() {
												a.openCollectionRecordOnClick(c, chip, row.ID)
											})
										if chip.Pressed() {
											cs.peekTriggerPressed = true
										}
										if isPeek || isSel {
											chip.Background(design.ColorBrandAccentSoft()).
												Border(0.75, design.ColorBrandAccent())
										} else if chip.Hovered() {
											chip.Background(design.ColorWashHover()).
												Border(0.5, design.ColorBorder())
										} else {
											chip.Background(design.ColorSurfaceCard()).
												Border(0.5, design.ColorSurfaceRim())
										}
										chip.Children(func() {
											ui.Text(c, title).
												Font(theme.UIFamily()).
												FontSize(11).
												FontWeight(500).
												TextColor(design.ColorForeground()).
												SingleLine().
												Shrink(1)
										})
									}
								}
								if expanded && limit > 6 {
									dayScroll := ui.Scroll(c).Key("cal-day-scroll-" + viewKey + "-" + iso).
										FillWidth().
										MaxHeight(220)
									design.ApplyScrollbar(dayScroll, 0)
									dayScroll.Children(func() {
										ui.Column(c).FillWidth().Gap(4).Children(renderDayChips)
									})
								} else {
									renderDayChips()
								}
								if rem := len(dayRows) - limit; rem > 0 {
									moreBtn := ui.ButtonBase(c.Key("cal-more-"+viewKey+"-"+iso)).
										Label(fmt.Sprintf("Show %d more on %s", rem, iso)).
										Padding(1, 4).
										Radius(4).
										Row().AlignItems(ui.Center).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											if cs.calendarExpandedDays == nil {
												cs.calendarExpandedDays = make(map[string]bool)
											}
											cs.calendarExpandedDays[expKey] = true
											a.st.Invalidate()
										})
									if moreBtn.Hovered() {
										moreBtn.Background(design.ColorWashHover())
									}
									moreBtn.Children(func() {
										ui.Text(c, fmt.Sprintf("+%d more", rem)).
											Font(theme.UIFamily()).
											FontSize(10).
											FontWeight(500).
											TextColor(design.ColorMutedForeground()).
											SingleLine()
									})
								}
							})
						}
					})
			}
		})
	})
}

func (a *App) renderCalendarDatePropPopover(
	c *ui.Context,
	db model.Database,
	views []model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.calendarPropMenuOpen || cs.calendarPropMenuDBID != db.ID || cs.calendarPropMenuBlock != targetBlock {
		return
	}
	var targetView model.View
	for _, v := range views {
		if v.ID == cs.calendarPropMenuView {
			targetView = v
			break
		}
	}
	if targetView.ID == "" {
		return
	}
	var dateProps []model.PropertyDefinition
	for _, p := range props {
		if p.Type == "date" {
			dateProps = append(dateProps, p)
		}
	}
	if len(dateProps) == 0 {
		cs.calendarPropMenuOpen = false
		return
	}
	if cs.calendarPropMenuIdx < 0 || cs.calendarPropMenuIdx >= len(dateProps) {
		cs.calendarPropMenuIdx = 0
	}
	curID := parseViewFilterConfig(targetView.FilterJSON).CalendarDateProp
	if curID == "" {
		curID = dateProps[0].ID
	}
	closePop := func() {
		cs.calendarPropMenuOpen = false
		cs.calendarPropMenuDBID = ""
		cs.calendarPropMenuView = ""
		cs.calendarPropMenuBlock = ""
		a.st.Invalidate()
	}
	pick := func(idx int) {
		if idx < 0 || idx >= len(dateProps) {
			return
		}
		next := parseViewFilterConfig(targetView.FilterJSON)
		next.CalendarDateProp = dateProps[idx].ID
		closePop()
		a.saveViewFilterConfig(db, targetView, next)
	}
	left, top, fitH, _ := placePopover(c, cs.calendarPropMenuRect, design.AlignStart, 208, 160, 260)
	ui.Overlay(c, func() {
		design.NewPopover("col-cal-prop-pop").
			Menu().
			Width(208).
			Fit(fitH).
			MenuNav(design.MenuNav{
				Count: len(dateProps),
				Index: cs.calendarPropMenuIdx,
				OnIndex: func(next int) {
					cs.calendarPropMenuIdx = next
					a.st.Invalidate()
				},
				OnSelect: pick,
				OnClose:  closePop,
			}).
			OnClickOutside(closePop).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Show calendar by")
				for i, dp := range dateProps {
					prop := dp
					idx := i
					design.NewMenuItem("cal-dp-" + prop.ID).
						Icon("calendar").
						Label(prop.Name).
						Checked(curID == prop.ID).
						Selected(idx == cs.calendarPropMenuIdx).
						OnClick(func() { pick(idx) }).
						Render(c)
				}
			}).
			Absolute().Left(left).Top(top)
	})
}

type cardSummaryChipKind uint8

const (
	summaryChipPill cardSummaryChipKind = iota
	summaryChipCheckbox
	summaryChipKV
)

type cardSummaryChip struct {
	kind  cardSummaryChipKind
	label string
	value string
	color string
}

func (a *App) renderCardPropSummaryChips(
	c *ui.Context,
	dbIdx *dbCollectionIndex,
	row noteops.NoteSummary,
	visibleProps []model.PropertyDefinition,
	excludePropID string,
) {
	dbRowIdx := dbIdx.rowIndex(row.ID)
	var chipBuf [12]cardSummaryChip
	chips := chipBuf[:0]
	for _, p := range visibleProps {
		if p.ID == excludePropID {
			continue
		}
		var dv decodedCellVal
		hasMeta := false
		if dbIdx != nil && p.Type != "created_time" && p.Type != "updated_time" {
			if pi := dbIdx.propIndex(p.ID); dbRowIdx >= 0 && pi >= 0 {
				dv = dbIdx.decodedCellAt(dbRowIdx, pi)
				hasMeta = dbIdx.propMetaSlice[pi].HasOptions
			} else {
				dv, _ = dbIdx.decodedCell(row.ID, p.ID)
				hasMeta = dbIdx.propMeta[p.ID].HasOptions
			}
		}
		switch p.Type {
		case "select", "status":
			lbl, col := dv.DisplayText, dv.DisplayColor
			if !hasMeta && dv.Text != "" {
				lbl, col = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(p.ConfigJSON), dv.Text)
			}
			if lbl != "" {
				chips = append(chips, cardSummaryChip{kind: summaryChipPill, label: lbl, color: col})
			}
		case "multi_select":
			if len(dv.MultiIDs) == 0 {
				continue
			}
			if hasMeta {
				for _, b := range dv.MultiBadges {
					chips = append(chips, cardSummaryChip{kind: summaryChipPill, label: b.Label, color: b.Color})
				}
			} else {
				fallbackOpts := parsePropertyOptionsOrdered(p.ConfigJSON)
				for _, id := range dv.MultiIDs {
					if lbl, col := resolveSelectOptionDisplay(fallbackOpts, id); lbl != "" {
						chips = append(chips, cardSummaryChip{kind: summaryChipPill, label: lbl, color: col})
					}
				}
			}
		case "checkbox":
			if dv.Bool {
				chips = append(chips, cardSummaryChip{kind: summaryChipCheckbox, label: p.Name})
			}
		case "date":
			if strings.TrimSpace(dv.Text) != "" {
				disp := dv.DisplayText
				if disp == "" {
					disp = formatDisplayDate(dv.Text)
				}
				chips = append(chips, cardSummaryChip{kind: summaryChipKV, label: p.Name, value: disp})
			}
		case "created_time":
			if row.CreatedAt > 0 {
				chips = append(chips, cardSummaryChip{kind: summaryChipKV, label: p.Name, value: formatPropertyTimestamp(row.CreatedAt)})
			}
		case "updated_time":
			if row.UpdatedAt > 0 {
				chips = append(chips, cardSummaryChip{kind: summaryChipKV, label: p.Name, value: formatPropertyTimestamp(row.UpdatedAt)})
			}
		default:
			if strings.TrimSpace(dv.Text) != "" {
				chips = append(chips, cardSummaryChip{kind: summaryChipKV, label: p.Name, value: truncateRunes(dv.Text, 20)})
			}
		}
	}
	if len(chips) == 0 {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		for _, ch := range chips {
			switch ch.kind {
			case summaryChipPill:
				renderSemanticPill(c, ch.label, ch.color)
			case summaryChipCheckbox:
				ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "check", 11, design.ColorBrandAccent())
					ui.Text(c, ch.label).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
				})
			case summaryChipKV:
				ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Text(c, ch.label+":").Font(theme.UIFamily()).FontSize(10.5).TextColor(design.ColorMutedForeground()).SingleLine()
					ui.Text(c, ch.value).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
				})
			}
		}
	})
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

// renderRouteNoteCollectionSidePeek mounts Collection Record / Template Side-Peek in place over RouteNote
// so interacting with an embedded Collection never ejects the user from their current Note.
func (a *App) renderRouteNoteCollectionSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
) {
	a.drainPendingTemplateFlush()
	cs := a.colState()
	if cs.editingTemplateID == "" && cs.peekNoteID == "" {
		return
	}
	var dbID string
	if cs.editingTemplateID != "" && cs.tplEditDBID != "" {
		dbID = cs.tplEditDBID
	} else if cs.peekNoteID != "" {
		dbID = cs.peekDBID
		if dbID == "" {
			dbID = a.findNoteDBIDForSnap(snap, cs.peekNoteID)
			cs.peekDBID = dbID
		}
	}
	db, found := a.findDatabaseForSnap(snap, dbID)
	if !found && (snap.IncludesHidden || a.route == RouteHidden) {
		db, found = a.st.FindDatabaseAny(dbID)
	}
	if !found {
		return
	}
	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, db.ID)
	sysProps := idx.dbSystemProps(db)
	props := dbIdx.props
	lookup := newDBCellLookup(dbIdx)
	if cs.editingTemplateID != "" && cs.tplEditDBID == db.ID {
		tplKey := templateEditRowKey(cs.editingTemplateID)
		lookup = lookup.withTemplateDrafts(tplKey, cs.tplEditProps, dbIdx)
		a.renderCollectionTemplateSidePeek(c, snap, prefs, db, props)
	} else if cs.peekNoteID != "" {
		a.renderCollectionSidePeek(c, snap, prefs, dbIdx, db, sysProps, props, lookup)
	}

	// Mount Side-Peek's interactive popovers strictly ABOVE the drawer.
	a.renderPropertyEditorPopover(c, db, "")
	a.renderSelectCellPopover(c, db, props, lookup, "")
	a.renderMultiSelectCellPopover(c, db, props, lookup, "")
	a.renderDatePickerPopover(c, db, model.View{}, props, "")
	a.renderRecordPropVisibilityPopover(c, db, props)
	a.renderRecordLayoutPopover(c, db)
}

// --- Side-Peek Drawer (Mounts Exact Same editor.BlockEditor as Standalone Documents!) ---

func (a *App) openCollectionRecordOnClick(c *ui.Context, el ui.Element, noteID string) {
	mods := el.ClickModifiers()
	if c != nil {
		mods |= c.Modifiers()
	}
	if mods&(ui.Cmd|ui.Ctrl) != 0 {
		a.OpenNote(noteID)
		return
	}
	a.openCollectionSidePeek(noteID, false)
}

func (a *App) setCollectionDetailsOpen(open bool) {
	cs := a.colState()
	cs.rightDetailsOpen = open
	if a.st != nil {
		_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
			p.CollectionDetailsOpen = open
		})
		a.st.Invalidate()
	}
}

func (a *App) openCollectionSidePeek(noteID string, focusTitle bool) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	a.closeCollectionPopovers()
	cs := a.colState()
	if !a.flushTemplateEditor() {
		a.st.Invalidate()
		return
	}
	if !a.flushPeekNote() {
		a.st.Invalidate()
		return
	}
	cs.editingTemplateID = ""
	cs.tplEditDBID = ""
	cs.tplEditScope = ""
	cs.tplEditLoadedID = ""
	cs.tplEditLoadErr = ""
	cs.tplEditLoadAttemptID = ""
	if cs.peekNoteID != id {
		cs.showHiddenRecordProps = false
	}
	cs.peekNoteID = id
	if n, ok := a.st.FindNoteAny(id); ok && n.DatabaseID != nil {
		cs.peekDBID = strings.TrimSpace(*n.DatabaseID)
	} else {
		cs.peekDBID = ""
	}
	cs.peekFocusTitle = focusTitle
	cs.peekTitleEscCanceled = false
	if cs.peekLoadedID != id {
		cs.peekLoadedID = ""
		cs.peekLoadFailedID = ""
	}
	a.ensurePeekNoteLoaded(id)
	a.st.Invalidate()
}

func (a *App) stopPeekSaveTimer(cs *collectionViewState) {
	if cs == nil {
		return
	}
	cs.peekSaveMu.Lock()
	if cs.peekSaveTimer != nil {
		cs.peekSaveTimer.Stop()
		cs.peekSaveTimer = nil
	}
	cs.peekSaveTimerGen++
	cs.peekSaveDue = false
	cs.peekSaveMu.Unlock()
}

func (a *App) resetPeekSaveState(cs *collectionViewState, noteID string, origJSON json.RawMessage) {
	if cs == nil {
		return
	}
	cs.peekSaveMu.Lock()
	if cs.peekSaveTimer != nil {
		cs.peekSaveTimer.Stop()
		cs.peekSaveTimer = nil
	}
	cs.peekSaveTimerGen++
	cs.peekSaveSeq++
	cs.peekSavedSeq = cs.peekSaveSeq
	cs.peekSaveNoteID = noteID
	cs.peekSaveOrigJSON = append(json.RawMessage(nil), origJSON...)
	cs.peekPendingBody = false
	cs.peekSaveDue = false
	cs.peekHasAsyncRes = false
	cs.peekAsyncNoteID = ""
	cs.peekAsyncJSON = nil
	cs.peekAsyncSeq = 0
	cs.peekAsyncErr = ""
	cs.peekSaveMu.Unlock()
}

func (a *App) isPeekBodyPending(cs *collectionViewState) bool {
	if cs == nil {
		return false
	}
	cs.peekSaveMu.Lock()
	pending := cs.peekPendingBody
	cs.peekSaveMu.Unlock()
	return pending
}

func (a *App) markPeekBodyDirty(rowID string) {
	cs := a.colState()
	if cs == nil || strings.TrimSpace(rowID) == "" || a.isClosed() {
		return
	}
	cs.peekDirty = true
	cs.peekSaveMu.Lock()
	cs.peekSaveNoteID = rowID
	cs.peekPendingBody = true
	cs.peekSaveDue = false
	cs.peekSaveSeq++
	seq := cs.peekSaveSeq
	cs.peekSaveTimerGen++
	gen := cs.peekSaveTimerGen
	if cs.peekSaveTimer != nil {
		cs.peekSaveTimer.Stop()
	}
	cs.peekSaveTimer = time.AfterFunc(noteAutosaveDebounce, func() {
		a.onPeekAutosaveTimer(cs, rowID, gen, seq)
	})
	cs.peekSaveMu.Unlock()
}

func (a *App) onPeekAutosaveTimer(cs *collectionViewState, rowID string, gen, seq uint64) {
	if cs == nil || a.isClosed() {
		return
	}
	cs.peekSaveMu.Lock()
	if cs.peekSaveNoteID != rowID || cs.peekSaveTimerGen != gen || !cs.peekPendingBody {
		cs.peekSaveMu.Unlock()
		return
	}
	cs.peekSaveMu.Unlock()

	var rawCopy json.RawMessage
	captured := false
	ok := a.peekEditorGate.trySnapshot(func() {
		cs.peekSaveMu.Lock()
		valid := !a.isClosed() && cs.peekSaveNoteID == rowID && cs.peekSaveTimerGen == gen && cs.peekPendingBody
		cs.peekSaveMu.Unlock()
		if !valid || a.peekEditor == nil {
			return
		}
		raw := a.peekEditor.GetDocumentJSON()
		rawCopy = append(json.RawMessage(nil), raw...)
		cs.peekSaveMu.Lock()
		if cs.peekSaveNoteID == rowID && cs.peekSaveTimerGen == gen && cs.peekPendingBody {
			cs.peekPendingBody = false
			cs.peekSaveDue = false
			captured = true
		}
		cs.peekSaveMu.Unlock()
	})
	if !ok {
		cs.peekSaveMu.Lock()
		if !a.isClosed() && cs.peekSaveNoteID == rowID && cs.peekSaveTimerGen == gen && cs.peekPendingBody {
			cs.peekSaveDue = true
		}
		cs.peekSaveMu.Unlock()
		if a.st != nil {
			a.st.Invalidate()
		}
		return
	}
	if captured {
		a.persistPeekBodyAsync(cs, rowID, rawCopy, seq)
	}
}

func (a *App) drainDuePeekAutosave(cs *collectionViewState) {
	if cs == nil || a.isClosed() {
		return
	}
	cs.peekSaveMu.Lock()
	if !cs.peekSaveDue || !cs.peekPendingBody {
		cs.peekSaveDue = false
		cs.peekSaveMu.Unlock()
		return
	}
	rowID := cs.peekSaveNoteID
	seq := cs.peekSaveSeq
	cs.peekSaveDue = false
	cs.peekPendingBody = false
	cs.peekSaveMu.Unlock()

	if rowID == "" || rowID != cs.peekLoadedID || a.peekEditor == nil {
		return
	}
	var rawCopy json.RawMessage
	a.peekEditorGate.withUI(func() {
		rawCopy = append(json.RawMessage(nil), a.peekEditor.GetDocumentJSON()...)
	})
	cs.peekContentJSON = append(json.RawMessage(nil), rawCopy...)
	go a.persistPeekBodyAsync(cs, rowID, rawCopy, seq)
}

func (a *App) persistPeekBodyAsync(cs *collectionViewState, rowID string, rawCopy json.RawMessage, seq uint64) {
	if cs == nil || a.isClosed() || a.st == nil {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	cs.peekSaveWriteMu.Lock()
	defer cs.peekSaveWriteMu.Unlock()

	if a.isClosed() {
		return
	}
	cs.peekSaveMu.Lock()
	if cs.peekSaveNoteID != rowID || seq <= cs.peekSavedSeq {
		cs.peekSaveMu.Unlock()
		return
	}
	unchanged := bytes.Equal(bytes.TrimSpace(rawCopy), bytes.TrimSpace(cs.peekSaveOrigJSON))
	if unchanged {
		cs.peekSavedSeq = seq
		cs.peekHasAsyncRes = true
		cs.peekAsyncNoteID = rowID
		cs.peekAsyncJSON = append(json.RawMessage(nil), cs.peekSaveOrigJSON...)
		cs.peekAsyncSeq = seq
		cs.peekAsyncErr = ""
		cs.peekSaveMu.Unlock()
		a.st.Invalidate()
		return
	}
	cs.peekSaveMu.Unlock()

	raw := append(json.RawMessage(nil), rawCopy...)
	updated, err := ops.UpdateNote(context.Background(), rowID, noteops.UpdateNoteInput{
		ContentJSON:  &raw,
		SkipMarkdown: true,
	})
	cs.peekSaveMu.Lock()
	if !a.isClosed() && cs.peekSaveNoteID == rowID && seq >= cs.peekSavedSeq {
		if err != nil {
			cs.peekHasAsyncRes = true
			cs.peekAsyncNoteID = rowID
			cs.peekAsyncSeq = seq
			cs.peekAsyncErr = err.Error()
		} else {
			saved := rawCopy
			if updated != nil {
				saved = updated.ContentJSON
			}
			savedCopy := append(json.RawMessage(nil), saved...)
			cs.peekSavedSeq = seq
			cs.peekSaveOrigJSON = savedCopy
			cs.peekHasAsyncRes = true
			cs.peekAsyncNoteID = rowID
			cs.peekAsyncJSON = savedCopy
			cs.peekAsyncSeq = seq
			cs.peekAsyncErr = ""
		}
	}
	cs.peekSaveMu.Unlock()
	a.st.Invalidate()
}

func (a *App) applyPeekAsyncSaveResult(cs *collectionViewState) {
	if cs == nil {
		return
	}
	cs.peekSaveMu.Lock()
	if !cs.peekHasAsyncRes {
		cs.peekSaveMu.Unlock()
		return
	}
	noteID := cs.peekAsyncNoteID
	savedJSON := cs.peekAsyncJSON
	seq := cs.peekAsyncSeq
	errMsg := cs.peekAsyncErr
	latestSeq := cs.peekSaveSeq
	pending := cs.peekPendingBody
	cs.peekHasAsyncRes = false
	cs.peekAsyncNoteID = ""
	cs.peekAsyncJSON = nil
	cs.peekAsyncErr = ""
	cs.peekSaveMu.Unlock()

	if noteID == "" || noteID != cs.peekLoadedID {
		return
	}
	if errMsg != "" {
		cs.peekDirty = true
		a.ToastError("Failed to save record", errMsg)
		return
	}
	cs.peekOrigJSON = append(json.RawMessage(nil), savedJSON...)
	if !pending && seq == latestSeq {
		cs.peekContentJSON = append(json.RawMessage(nil), savedJSON...)
		cs.peekDirty = strings.TrimSpace(cs.peekTitle) != strings.TrimSpace(cs.peekOrigTitle)
	}
}

func (a *App) ensurePeekNoteLoaded(noteID string) {
	cs := a.colState()
	if cs.peekLoadedID == noteID || cs.peekLoadFailedID == noteID {
		return
	}
	a.stopPeekSaveTimer(cs)
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	detail, err := ops.GetNote(context.Background(), noteID)
	if err != nil || detail == nil {
		empty := tiptap.EmptyDocBytes()
		cs.peekLoadFailedID = noteID
		cs.peekLoadedID = ""
		cs.peekTitle = ""
		cs.peekOrigTitle = ""
		cs.peekContentJSON = append(json.RawMessage(nil), empty...)
		cs.peekOrigJSON = append(json.RawMessage(nil), empty...)
		cs.peekDirty = false
		a.resetPeekSaveState(cs, "", empty)
		if a.peekEditor != nil {
			a.peekEditorGate.withUI(func() {
				a.peekEditor.SetDocument(noteID, empty)
			})
		}
		errMsg := "Record could not be loaded"
		if err != nil {
			errMsg = err.Error()
		}
		a.ToastError("Failed to load record", errMsg)
		return
	}
	raw := detail.ContentJSON
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = tiptap.EmptyDocBytes()
	}
	cs.peekLoadFailedID = ""
	cs.peekLoadedID = detail.ID
	if detail.DatabaseID != nil {
		cs.peekDBID = strings.TrimSpace(*detail.DatabaseID)
	}
	cs.peekTitle = detail.Title
	cs.peekOrigTitle = detail.Title
	cs.peekContentJSON = append(json.RawMessage(nil), raw...)
	cs.peekOrigJSON = append(json.RawMessage(nil), raw...)
	cs.peekDirty = false
	a.resetPeekSaveState(cs, detail.ID, raw)
	if peekEd := a.ensurePeekEditor(); peekEd != nil {
		a.peekEditorGate.withUI(func() {
			peekEd.SetDocument(detail.ID, raw)
		})
	}
}

func (a *App) flushPeekNote() bool {
	cs := a.colState()
	a.stopPeekSaveTimer(cs)
	if cs.peekLoadedID == "" {
		return true
	}
	var pulledJSON json.RawMessage
	hasPulled := false
	a.peekEditorGate.withUI(func() {
		if a.peekEditor != nil {
			a.peekEditor.Flush()
			if cs.peekDirty || a.isPeekBodyPending(cs) || cs.peekTitle != cs.peekOrigTitle {
				pulledJSON = append(json.RawMessage(nil), a.peekEditor.GetDocumentJSON()...)
				hasPulled = true
			}
		}
	})

	cs.peekSaveWriteMu.Lock()
	a.applyPeekAsyncSaveResult(cs)
	cs.peekSaveMu.Lock()
	pending := cs.peekPendingBody
	cs.peekPendingBody = false
	cs.peekSaveDue = false
	cs.peekSaveSeq++
	seq := cs.peekSaveSeq
	cs.peekSaveMu.Unlock()

	if !cs.peekDirty && !pending && cs.peekTitle == cs.peekOrigTitle {
		cs.peekSaveWriteMu.Unlock()
		return true
	}
	if hasPulled {
		cs.peekContentJSON = pulledJSON
	}
	if cs.peekTitle == cs.peekOrigTitle && bytes.Equal(bytes.TrimSpace(cs.peekContentJSON), bytes.TrimSpace(cs.peekOrigJSON)) {
		cs.peekDirty = false
		cs.peekSaveMu.Lock()
		cs.peekSavedSeq = seq
		cs.peekSaveMu.Unlock()
		cs.peekSaveWriteMu.Unlock()
		return true
	}
	ops := a.st.NoteOps()
	if ops == nil {
		cs.peekSaveWriteMu.Unlock()
		return false
	}
	title := cs.peekTitle
	raw := cs.peekContentJSON
	updated, err := ops.UpdateNote(context.Background(), cs.peekLoadedID, noteops.UpdateNoteInput{
		Title:        &title,
		ContentJSON:  &raw,
		SkipMarkdown: true,
	})
	if err != nil {
		cs.peekDirty = true
		cs.peekSaveWriteMu.Unlock()
		a.ToastError("Failed to save record", err.Error())
		return false
	}
	var savedCopy json.RawMessage
	if updated != nil {
		cs.peekOrigTitle = updated.Title
		savedCopy = append(json.RawMessage(nil), updated.ContentJSON...)
	} else {
		cs.peekOrigTitle = title
		savedCopy = append(json.RawMessage(nil), raw...)
	}
	cs.peekOrigJSON = savedCopy
	cs.peekDirty = false
	cs.peekSaveMu.Lock()
	cs.peekSavedSeq = seq
	cs.peekSaveOrigJSON = append(json.RawMessage(nil), savedCopy...)
	cs.peekSaveMu.Unlock()
	cs.peekSaveWriteMu.Unlock()
	return true
}

func (a *App) renderCollectionSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	dbIdx *dbCollectionIndex,
	db model.Database,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	lookup cellLookup,
) {
	cs := a.colState()
	a.applyPeekAsyncSaveResult(cs)
	a.ensurePeekNoteLoaded(cs.peekNoteID)
	a.drainDuePeekAutosave(cs)
	rowID := cs.peekNoteID
	isRightLayout := sysProps.EffectiveRecordLayout() == model.RecordLayoutRightDetails

	drawerW := float32(520)
	if isRightLayout && cs.rightDetailsOpen {
		drawerW = 684
	}
	drawerW = a.collectionDrawerWidth(c, prefs, drawerW)

	var rowSummary *noteops.NoteSummary
	var updatedAt, createdAt int64
	if sum, ok := a.st.FindNoteAny(rowID); ok {
		rowSummary = &sum
		updatedAt = sum.UpdatedAt
		createdAt = sum.CreatedAt
	}

	drawer := ui.Column(c).Key("col-side-peek").
		Absolute().
		Top(design.SurfaceHeaderBottom() + 10).
		Right(14).
		Bottom(14).
		ZIndex(20).
		Clip().
		Transition(design.WithMotion(c, design.TransitionDrawerRight()))
	animDrawerW := drawerW
	if !c.Preferences().ReduceMotion && !c.Instant() {
		animDrawerW = max(0, drawer.AnimateTo("peek-w", drawerW, design.AnimLayout))
	}
	drawer.Width(animDrawerW)
	design.ApplyLiquidGlass(c, drawer, design.GlassDrawer, design.SurfaceRadiusDrawer)

	closePeek := func() {
		if !a.flushPeekNote() {
			a.st.Invalidate()
			return
		}
		cs.peekNoteID = ""
		cs.peekDBID = ""
		cs.peekLoadedID = ""
		cs.peekLoadFailedID = ""
		_ = a.st.Refresh(context.Background())
		a.st.Invalidate()
	}
	peekBtnR := design.RadiusPill

	drawer.Children(func() {
		design.InRaised(func() {
			// Top action bar: Collection Name (left) + Details (when Right layout) + Layout + Expand + Delete + Close
			colLabel := strings.TrimSpace(db.Name)
			if colLabel == "" {
				colLabel = "Untitled"
			}
			ui.Row(c).
				FillWidth().
				Height(42).
				Padding(0, 14).
				Gap(4).
				AlignItems(ui.Center).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorSurfaceRim()).
				Shrink(0).
				Children(func() {
					// Resolve active view's sorted rows for subtle Prev / Next record stepping.
					var prevRowID, nextRowID string
					if idx := a.workspaceIdx(snap); idx != nil {
						stepDBIdx := dbIdx
						if stepDBIdx == nil {
							stepDBIdx = idx.ensureDBIndex(snap, db.ID)
						}
						views := stepDBIdx.views
						if len(views) > 0 {
							stepView := views[0]
							for _, v := range views {
								if v.ID == cs.activeViewID {
									stepView = v
									break
								}
							}
							stepRows, _ := a.cachedViewSortedRowsWithVer(snap, idx, stepDBIdx, stepView, idx.viewFilterConfig(stepView), idx.viewSortRules(stepView))
							for i, sr := range stepRows {
								if sr.ID == rowID {
									if i > 0 {
										prevRowID = stepRows[i-1].ID
									}
									if i+1 < len(stepRows) {
										nextRowID = stepRows[i+1].ID
									}
									break
								}
							}
						}
					}

					colBadgeBtn := ui.ButtonBase(c.Key("peek-col-badge")).
						Label("Open collection: "+colLabel).
						Tooltip("Open full Collection").
						Height(24).
						Padding(0, 6).
						Radius(peekBtnR).
						Row().Gap(6).AlignItems(ui.Center).
						Shrink(1).MinWidth(0).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							if !a.flushPeekNote() {
								a.st.Invalidate()
								return
							}
							cs.peekNoteID = ""
							cs.peekDBID = ""
							cs.peekLoadedID = ""
							cs.peekLoadFailedID = ""
							a.OpenCollection(db.ID)
						})
					if colBadgeBtn.Hovered() {
						colBadgeBtn.Background(design.ColorWashHover())
					}
					colBadgeBtn.Children(func() {
						design.Icon(c, "layers", 13.5, design.ColorBrandAccent())
						ui.Text(c, truncateRunes(colLabel, 24)).
							SingleLine().
							Shrink(1).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
					})
					if cs.peekDirty {
						renderUnsavedStatusPill(c, "peek", "Unsaved changes")
					}

					if prevRowID != "" || nextRowID != "" {
						design.GhostButton("peek-prev-rec").
							Size(design.ButtonXs).
							Width(22).Height(22).PaddingX(0).
							Icon("chevron-up").
							Tooltip("Previous record").
							Disabled(prevRowID == "").
							OnClick(func() {
								if prevRowID != "" {
									a.openCollectionSidePeek(prevRowID, false)
								}
							}).
							Render(c).
							Label("Previous record")
						design.GhostButton("peek-next-rec").
							Size(design.ButtonXs).
							Width(22).Height(22).PaddingX(0).
							Icon("chevron-down").
							Tooltip("Next record").
							Disabled(nextRowID == "").
							OnClick(func() {
								if nextRowID != "" {
									a.openCollectionSidePeek(nextRowID, false)
								}
							}).
							Render(c).
							Label("Next record")
					}

					ui.Spacer(c)

					if isRightLayout {
						detBtn := ui.ButtonBase(c.Key("peek-details-btn")).
							Label("Details").
							Tooltip("Toggle right properties panel").
							Height(26).Padding(0, 8).
							Radius(peekBtnR).
							Row().Gap(5).AlignItems(ui.Center).
							FocusRing(false).Cursor(ui.CursorPointer).
							OnClick(func() {
								a.setCollectionDetailsOpen(!cs.rightDetailsOpen)
							})
						if cs.rightDetailsOpen {
							detBtn.Background(design.ColorBrandAccentSoft())
						} else if detBtn.Hovered() {
							detBtn.Background(design.ColorWashHover())
						}
						detFg := design.ColorMutedForeground()
						if cs.rightDetailsOpen {
							detFg = design.ColorBrandAccent()
						}
						detBtn.Children(func() {
							design.Icon(c, "details-panel", 13, detFg)
							ui.Text(c, "Details").Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(detFg).SingleLine()
						})
					}

					var layoutBtn ui.Element
					layoutBtn = design.GhostButton("peek-layout-btn").
						Size(design.ButtonXs).
						Icon("layout-dashboard").
						Label("Layout").
						Tooltip("Customize record layout").
						Selected(cs.layoutMenuOpen).
						OnClick(func() {
							was := cs.layoutMenuOpen
							a.closeCollectionPopovers()
							if !was {
								cs.layoutMenuOpen = true
								cs.layoutMenuDBID = db.ID
								cs.layoutMenuRect = layoutBtn.Bounds()
							}
						}).
						Render(c)

					design.GhostButton("peek-save-tpl").
						Size(design.ButtonXs).
						Icon("template").
						Tooltip("Save as template").
						OnClick(func() {
							a.SaveRecordAsCollectionTemplate(db.ID, rowID)
						}).
						Render(c).
						Label("Save as template")

					if sysProps.Content {
						design.GhostButton("peek-expand-full").
							Size(design.ButtonXs).
							Icon("maximize").
							Tooltip("Open in full page").
							OnClick(func() {
								if !a.flushPeekNote() {
									a.st.Invalidate()
									return
								}
								targetID := rowID
								keepDetailsOpen := cs.rightDetailsOpen
								cs.peekNoteID = ""
								cs.peekDBID = ""
								cs.peekLoadedID = ""
								cs.peekLoadFailedID = ""
								_ = a.st.Refresh(context.Background())
								a.OpenNote(targetID)
								cs.rightDetailsOpen = keepDetailsOpen
							}).
							Render(c).
							Label("Open in full page")
					}

					delBtn := ui.ButtonBase(c.Key("peek-delete-rec")).
						Label("Move to Trash").
						Tooltip("Move to Trash").
						Size(26, 26).
						Radius(peekBtnR).
						Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							targetID := rowID
							if !a.flushPeekNote() {
								a.st.Invalidate()
								return
							}
							a.DeleteNoteToTrash(targetID)
							if _, stillActive := a.st.FindNoteAny(targetID); !stillActive {
								cs.peekNoteID = ""
								cs.peekDBID = ""
								cs.peekLoadedID = ""
								cs.peekLoadFailedID = ""
								cs.peekDirty = false
							}
							a.st.Invalidate()
						})
					if delBtn.Hovered() {
						delBtn.Background(design.ColorDestructiveSoft())
					}
					delBtn.Children(func() {
						design.Icon(c, "trash-2", 13.5, design.ColorDestructive())
					})

					design.GhostButton("peek-close").
						Size(design.ButtonXs).
						Icon("x").
						Tooltip("Close (Esc)").
						OnClick(closePeek).
						Render(c).
						Label("Close")
				})

			// Body: Pure Distraction-Free Document Column + Optional Click-to-Show Right Details Panel
			ui.Row(c).FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).FillHeight().Children(func() {
					peekComments := a.commentsForNote(rowID)
					renderPeekHeader := func(c *ui.Context, padLeft, padRight float32) {
						// Title (+ page comments + Top Inline properties ONLY when layout == top_inline!)
						peekHdrCol := ui.Column(c).Key("peek-hdr-col-"+rowID).FillWidth().Padding(18, padRight, 10, padLeft).Gap(10).Shrink(0)
						peekHdrHovered := peekHdrCol.Hovered()
						peekHdrCol.Children(func() {
							persistPeekTitle := func() {
								clean := strings.TrimSpace(cs.peekTitle)
								bodyDirty := a.isPeekBodyPending(cs) || !bytes.Equal(bytes.TrimSpace(cs.peekContentJSON), bytes.TrimSpace(cs.peekOrigJSON))
								if clean == cs.peekOrigTitle {
									cs.peekTitle = clean
									cs.peekDirty = bodyDirty
									return
								}
								ops := a.st.NoteOps()
								if ops == nil {
									cs.peekDirty = true
									return
								}
								if _, err := ops.UpdateNote(context.Background(), rowID, noteops.UpdateNoteInput{Title: &clean}); err != nil {
									cs.peekDirty = true
									a.ToastError("Failed to rename record", err.Error())
									return
								}
								cs.peekTitle = clean
								cs.peekOrigTitle = clean
								if a.activeNoteID == rowID {
									a.noteTitle = clean
								}
								cs.peekDirty = bodyDirty
								_ = a.st.Refresh(context.Background())
							}
							prevTitle := cs.peekTitle
							titleInp := ui.TextInputBase(c.Key("peek-title-"+rowID), &cs.peekTitle).
								Label("Record title").
								FillWidth().
								Font(theme.UIFamily()).
								FontSize(24).
								FontWeight(700).
								TextColor(design.ColorForeground()).
								Placeholder("Untitled").
								PlaceholderColor(theme.BlockPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										cs.peekTitle = cs.peekOrigTitle
										cs.peekTitleEscCanceled = true
										cs.peekDirty = a.isPeekBodyPending(cs) || !bytes.Equal(bytes.TrimSpace(cs.peekContentJSON), bytes.TrimSpace(cs.peekOrigJSON))
										k.SetText(cs.peekOrigTitle)
										a.st.Invalidate()
										return true
									}
									cs.peekTitleEscCanceled = false
									return false
								})
							if cs.peekFocusTitle {
								titleInp.Focus()
								cs.peekFocusTitle = false
							}
							if titleInp.Submitted() {
								cs.peekTitleEscCanceled = false
								persistPeekTitle()
							} else if titleInp.FocusLeft() {
								canceled := cs.peekTitleEscCanceled
								cs.peekTitleEscCanceled = false
								if !canceled {
									persistPeekTitle()
								}
							} else if cs.peekTitle != prevTitle {
								bodyDirty := a.isPeekBodyPending(cs) || !bytes.Equal(bytes.TrimSpace(cs.peekContentJSON), bytes.TrimSpace(cs.peekOrigJSON))
								cs.peekDirty = bodyDirty || strings.TrimSpace(cs.peekTitle) != cs.peekOrigTitle
							}
							if sysProps.Content && (titleInp.Submitted() || titleInp.Shortcut(0, ui.KeyDown)) && a.peekEditor != nil {
								focusEditorStart(a.peekEditor)
							}

							var peekTags []string
							if rowSummary != nil {
								peekTags = rowSummary.Tags
							}
							a.renderPageCommentsSection(c, snap, rowID, peekTags, peekComments, peekHdrHovered)

							if !isRightLayout {
								a.renderRecordPropertiesList(c, dbIdx, db, rowID, updatedAt, createdAt, props, lookup, true, false)
								ui.Box(c).FillWidth().Height(0.5).Margin(4, 0, 0, 0).Background(design.ColorSurfaceRim())
							}
						})
					}

					if cs.peekLoadFailedID == rowID {
						ui.Column(c).Key("peek-load-error-"+rowID).Fill().Padding(48, 24).Center().Gap(10).Children(func() {
							design.Icon(c, "file-text", 28, design.ColorMutedForeground())
							ui.Text(c, "Couldn't load this record").
								Font(theme.UIFamily()).
								FontSize(14).
								FontWeight(600).
								TextColor(design.ColorForeground())
							design.MutedLabel(c, "It may have been deleted or moved.")
							design.OutlineButton("peek-retry-load").
								Size(design.ButtonXs).
								Label("Retry").
								OnClick(func() {
									cs.peekLoadFailedID = ""
									a.ensurePeekNoteLoaded(rowID)
									a.st.Invalidate()
								}).
								Render(c)
						})
					} else if sysProps.Content {
						ui.Box(c).Key("peek-editor-host-" + rowID).FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
							if a.peekEditor == nil {
								a.peekEditor = editor.New(a.buildEditorDeps())
							}
							a.wireNoteEditorDirectActions(a.peekEditor)
							if setter, ok := a.peekEditor.(backspaceToTitleSetter); ok {
								if prefs.BackspaceToTitle {
									setter.SetOnBackspaceToTitle(func() {
										cs.peekFocusTitle = true
										a.st.Invalidate()
									})
								} else {
									setter.SetOnBackspaceToTitle(nil)
								}
							}
							a.peekEditor.Render(c, contracts.BlockEditorProps{
								NoteID:                rowID,
								InitialJSON:           cs.peekContentJSON,
								Compact:               false,
								SidePeek:              true,
								ReadOnly:              false,
								ShowTOC:               false,
								Typography:            prefs.Typography,
								PageWidth:             "full",
								Placeholder:           "Press '/' for commands, or start writing…",
								CommentThreads:        peekComments,
								ActiveCommentThreadID: a.activeCommentThreadID,
								Renderer:              a.renderer,
								Header: func(c *ui.Context) {
									// SidePeek outer has padLeft=2, padRight=28 -> 2+48=50 left, 28+0=28 right.
									renderPeekHeader(c, 48, 0)
								},
								OnUpAtDocStart: func() {
									cs.peekFocusTitle = true
									a.st.Invalidate()
								},
								OnEscape: closePeek,
								OnToastUndo: func(msg, undoLabel string, undo func()) {
									a.showToastUndoWithLabel(msg, undoLabel, undo)
								},
								OnChange: nil,
								OnDirty: func() {
									a.markPeekBodyDirty(rowID)
								},
							})
						})
					} else {
						sc := ui.Scroll(c).Key("peek-props-scroll-" + rowID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
						design.ApplyScrollbar(sc, 0)
						sc.Children(func() {
							renderPeekHeader(c, 50, 28)
							ui.Column(c).FillWidth().Padding(24, 20).Center().Gap(8).Children(func() {
								design.MutedLabel(c, "Document body is turned off for this collection.")
								design.OutlineButton("peek-enable-content").
									Size(design.ButtonXs).
									Icon("file-text").
									Label("Enable Content").
									OnClick(func() {
										a.toggleCollectionSystemProp(db, "content")
									}).
									Render(c)
							})
						})
					}
				})

				design.HorizontalDisclosure(c, "peek-det-disclosure-"+rowID, isRightLayout && cs.rightDetailsOpen, 232, func() {
					a.renderRecordRightDetailsPanelWithDB(c, dbIdx, db, sysProps, rowID, updatedAt, createdAt, props, lookup, true)
				})
			})
		})
	})
	if drawer.PressedOutside() && !cs.peekTriggerPressed && !a.hasOpenCollectionPopover() && !a.peekEditorHasActiveOrInteractedOverlay() && !a.isNoteTagEditorOpen() && !a.shouldSuppressCollectionDrawerDismiss() {
		if !a.flushPeekNote() {
			a.st.Invalidate()
			return
		}
		cs.peekNoteID = ""
		cs.peekDBID = ""
		cs.peekLoadedID = ""
		cs.peekLoadFailedID = ""
		a.st.Invalidate()
	}
}

// renderFullPageRecordProperties mounts clean borderless Mote property rows inside RouteNote
// ONLY when the Collection's record layout is set to "top_inline" (zero gray wrapper box!).
func (a *App) renderFullPageRecordProperties(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	note *noteops.NoteDetail,
	colMaxW float32,
	fullWidth bool,
) {
	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, db.ID)
	props := dbIdx.props
	lookup := newDBCellLookup(dbIdx)

	ui.Column(c).Key("fullpage-rec-props-"+note.ID).
		FillWidth().
		AlignItems(ui.Center).
		Padding(2, 0, 12, 0).
		Shrink(0).
		Children(func() {
			col := ui.Column(c).FillWidth().Padding(0, editor.EditorTopHandleGutterWidth).Gap(8)
			if !fullWidth {
				col.MaxWidth(colMaxW + 2*editor.EditorTopHandleGutterWidth)
			}
			col.Children(func() {
				a.renderRecordPropertiesList(c, dbIdx, db, note.ID, note.UpdatedAt, note.CreatedAt, props, lookup, false, false)
				ui.Box(c).FillWidth().Height(0.5).Margin(2, 0, 0, 0).Background(design.ColorSurfaceRim())
			})
		})
}

// renderCollectionRecordOverlays mounts all interactive record popovers (Select cell, Property editor,
// 3-state Property visibility, and Page Layout switcher) when viewing a Collection record on RouteNote.
func (a *App) renderCollectionRecordOverlays(c *ui.Context, snap state.WorkspaceSnapshot, db model.Database) {
	cs := a.colState()
	if cs.peekNoteID != "" || cs.editingTemplateID != "" {
		return
	}
	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, db.ID)
	props := dbIdx.props
	lookup := newDBCellLookup(dbIdx)
	a.renderSelectCellPopover(c, db, props, lookup, "")
	a.renderMultiSelectCellPopover(c, db, props, lookup, "")
	a.renderDatePickerPopover(c, db, model.View{}, props, "")
	a.renderPropertyEditorPopover(c, db, "")
	a.renderRecordPropVisibilityPopover(c, db, props)
	a.renderRecordLayoutPopover(c, db)
}

func (a *App) renderRecordRightDetailsPanel(
	c *ui.Context,
	db model.Database,
	sysProps model.CollectionSystemProps,
	rowID string,
	updatedAt int64,
	createdAt int64,
	props []model.PropertyDefinition,
	rowVals map[string]model.NotePropertyValue,
	inPeek bool,
) {
	dbIdx := a.activeDBIndex(db.ID)
	a.renderRecordRightDetailsPanelWithDB(c, dbIdx, db, sysProps, rowID, updatedAt, createdAt, props, newSingleRowCellLookup(dbIdx, rowID, rowVals), inPeek)
}

func (a *App) renderRecordRightDetailsPanelWithDB(
	c *ui.Context,
	dbIdx *dbCollectionIndex,
	db model.Database,
	sysProps model.CollectionSystemProps,
	rowID string,
	updatedAt int64,
	createdAt int64,
	props []model.PropertyDefinition,
	lookup cellLookup,
	inPeek bool,
) {
	panelW := float32(260)
	prefix := "full-det"
	if inPeek {
		panelW = 232
		prefix = "peek-det"
	}

	panel := ui.Column(c).Key(prefix+"-panel-"+rowID).
		Width(panelW).
		Shrink(0).
		FillHeight().
		Background(design.ColorSurfaceSubtle()).
		BorderWidth(0, 0, 0, 0.5).
		BorderColor(design.ColorSurfaceRim())

	panel.Children(func() {
		sc := ui.Scroll(c).Key(prefix + "-scroll-" + rowID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
		design.ApplyScrollbar(sc, 0)
		sc.Children(func() {
			ui.Column(c).FillWidth().Padding(14, 14, 20, 14).Gap(12).Children(func() {
				// Panel Header: "Details" (toggled via the active Details pill button in the bar above)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "Details").
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				})

				a.renderRecordPropertiesList(c, dbIdx, db, rowID, updatedAt, createdAt, props, lookup, inPeek, true)

				if (sysProps.Edited && updatedAt > 0) || (sysProps.Created && createdAt > 0) {
					ui.Box(c).FillWidth().Height(0.5).Background(design.ColorSurfaceRim())
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						if sysProps.Edited && updatedAt > 0 {
							ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Last edited").Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
								ui.Text(c, formatRelativeTime(updatedAt)).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
							})
						}
						if sysProps.Created && createdAt > 0 {
							ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Created").Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
								ui.Text(c, formatRelativeTime(createdAt)).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
							})
						}
					})
				}
			})
		})
	})
}

func (a *App) renderRecordPropertiesList(
	c *ui.Context,
	dbIdx *dbCollectionIndex,
	db model.Database,
	rowID string,
	updatedAt int64,
	createdAt int64,
	props []model.PropertyDefinition,
	lookup cellLookup,
	inPeek bool,
	compactStack bool,
) {
	cs := a.colState()
	prefix := "full"
	if inPeek {
		prefix = "peek"
	}

	var primaryProps, hiddenProps []model.PropertyDefinition
	for _, p := range props {
		if isPropertyVisibleOnRecordLookup(p, rowID, dbIdx, lookup) {
			primaryProps = append(primaryProps, p)
		} else {
			hiddenProps = append(hiddenProps, p)
		}
	}

	renderPropItem := func(prop model.PropertyDefinition, mutedHidden bool) {
		dv, _ := lookup.get(rowID, prop.ID, prop.Type)
		textVal, boolVal := dv.Text, dv.Bool
		var meta parsedPropMeta
		if dbIdx != nil {
			meta = dbIdx.propMeta[prop.ID]
		}
		vis := meta.RecordVis
		if vis == "" {
			vis = parsePropertyRecordVisibility(prop.ConfigJSON)
		}

		renderLabelBtn := func(fillW bool) {
			lblBtn := ui.ButtonBase(c.Key(prefix+"-prop-lbl-"+prop.ID)).
				Label("Property: "+prop.Name).
				Tooltip("Click to configure visibility or edit property").
				Height(26).Padding(0, 6).Radius(6).
				Row().Gap(6).AlignItems(ui.Center).
				FocusRing(false).Cursor(ui.CursorPointer)
			if fillW {
				lblBtn.FillWidth().Justify(ui.SpaceBetween)
			} else {
				lblBtn.Width(132).Shrink(0).Justify(ui.Start)
			}
			lblBtn.OnClick(func() {
				was := cs.recPropMenuOpen && cs.recPropMenuPropID == prop.ID
				a.closeCollectionPopovers()
				if !was {
					cs.recPropMenuOpen = true
					cs.recPropMenuDBID = db.ID
					cs.recPropMenuPropID = prop.ID
					cs.recPropMenuRect = lblBtn.Bounds()
					a.st.Invalidate()
				}
			})
			if lblBtn.Hovered() || (cs.recPropMenuOpen && cs.recPropMenuPropID == prop.ID) {
				lblBtn.Background(design.ColorWashHover())
			}
			lblBtn.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
					design.Icon(c, propTypeIcon(prop.Type), 12, design.ColorMutedForeground())
					ui.Text(c, prop.Name).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
				})
				if mutedHidden {
					badgeTxt := "Empty"
					if vis == model.PropVisibilityAlwaysHide {
						badgeTxt = "Hidden"
					}
					ui.Text(c, badgeTxt).Font(theme.UIFamily()).FontSize(10).TextColor(design.ColorPlaceholder()).SingleLine().Shrink(0)
				}
			})
		}

		renderValueControl := func(rowHovered bool) {
			switch prop.Type {
			case "checkbox":
				next := !boolVal
				design.Checkbox(c, boolVal,
					design.WithCheckboxID(prefix+"-cb-"+rowID+"-"+prop.ID),
					design.WithSurfaceStyle(),
					design.WithCheckboxOnClick(func() { a.saveCollectionCellValue(rowID, prop, "", next) }),
				)
			case "select", "status":
				optLabel, optColor := dv.DisplayText, dv.DisplayColor
				if !meta.HasOptions && textVal != "" {
					optLabel, optColor = resolveSelectOptionDisplay(lookup.optionsFor(prop), textVal)
				}
				selBtn := ui.ButtonBase(c.Key(prefix+"-sel-"+rowID+"-"+prop.ID)).
					Label("Select "+prop.Name).
					Height(26).Padding(0, 6).Radius(6).
					Row().AlignItems(ui.Center).
					FocusRing(false).Cursor(ui.CursorPointer)
				selBtn.OnClick(func() {
					a.openSelectCellPopover(db.ID, rowID, prop.ID, selBtn.Bounds())
				})
				if selBtn.Hovered() {
					selBtn.Background(design.ColorWashHover())
				}
				selBtn.Children(func() {
					if optLabel != "" {
						renderSemanticPill(c, optLabel, optColor)
					} else {
						ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
					}
				})
			case "multi_select":
				ids := dv.MultiIDs
				var fallbackOpts []collectionPropDraftOption
				if !meta.HasOptions && len(ids) > 0 {
					fallbackOpts = lookup.optionsFor(prop)
				}
				msBtn := ui.ButtonBase(c.Key(prefix+"-ms-"+rowID+"-"+prop.ID)).
					Label("Select "+prop.Name).
					Grow(1).MinHeight(26).Padding(3, 6).Radius(6).
					Row().Wrap().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
					FocusRing(false).Cursor(ui.CursorPointer)
				msBtn.OnClick(func() {
					a.openMultiSelectCellPopover(db.ID, rowID, prop.ID, msBtn.Bounds())
				})
				if msBtn.Hovered() {
					msBtn.Background(design.ColorWashHover())
				}
				msBtn.Children(func() {
					if len(ids) == 0 {
						ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
						return
					}
					if meta.HasOptions {
						for _, b := range dv.MultiBadges {
							renderSemanticPill(c, b.Label, b.Color)
						}
						return
					}
					for _, id := range ids {
						if lbl, col := resolveSelectOptionDisplay(fallbackOpts, id); lbl != "" {
							renderSemanticPill(c, lbl, col)
						}
					}
				})
			case "date":
				dateBtn := ui.ButtonBase(c.Key(prefix+"-date-"+rowID+"-"+prop.ID)).
					Label("Edit "+prop.Name).
					Grow(1).Shrink(1).MinWidth(0).Height(26).Padding(0, 6).Radius(6).
					Row().Justify(ui.Start).AlignItems(ui.Center).Gap(5).
					FocusRing(false).Cursor(ui.CursorPointer)
				dateBtn.OnClick(func() {
					a.openDatePickerPopover("cell", db.ID, rowID, prop.ID, "", textVal, dateBtn.Bounds())
				})
				if dateBtn.Hovered() {
					dateBtn.Background(design.ColorWashHover())
				}
				dateBtn.Children(func() {
					if textVal == "" {
						ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
					} else {
						design.Icon(c, "calendar", 11.5, design.ColorMutedForeground())
						ui.Text(c, formatDisplayDate(textVal)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
					}
				})
			case "created_time":
				ui.Row(c).Height(26).Padding(0, 6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, formatPropertyTimestamp(createdAt)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
				})
			case "updated_time":
				ui.Row(c).Height(26).Padding(0, 6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, formatPropertyTimestamp(updatedAt)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
				})
			default:
				editKey := prefix + ":" + rowID
				if cs.editingRowID == editKey && cs.editingPropID == prop.ID {
					numInvalid := false
					if prop.Type == "number" {
						_, nErr := validateAndEncodeCellValueJSON(prop.Type, cs.editingText, false)
						numInvalid = nErr != nil
					}
					ui.Column(c).Key(prefix + "-inp-col-" + rowID + "-" + prop.ID).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
						wrapRow := ui.Row(c).Key(prefix+"-inp-wrap-"+rowID+"-"+prop.ID).
							FillWidth().Height(26).Padding(0, 6).Radius(6).
							AlignItems(ui.Center).
							Cursor(ui.CursorText).
							Transition(design.WithMotion(c, design.TransitionColors()))
						design.ApplyFieldSurface(wrapRow, wrapRow.Hovered(), true, numInvalid)
						var wrapInp ui.Element
						wrapRow.Children(func() {
							inp := ui.TextInputBase(c.Key(prefix+"-inp-"+rowID+"-"+prop.ID), &cs.editingText).
								Grow(1).FillHeight().MinWidth(0).
								Font(theme.UIFamily()).FontSize(design.TextXS).
								TextColor(design.ColorForeground()).
								Placeholder(placeholderForPropType(prop.Type)).PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
								FocusRing(false)
							wrapInp = inp
							justFocused := false
							if cs.editingFocus {
								inp.Focus()
								cs.editingFocus = false
								justFocused = true
							}
							if inp.Shortcut(0, ui.KeyEscape) {
								cs.editingRowID = ""
								cs.editingPropID = ""
							} else if inp.Submitted() || (!justFocused && inp.FocusLeft()) {
								v := cs.editingText
								if _, vErr := validateAndEncodeCellValueJSON(prop.Type, v, false); vErr != nil {
									if inp.Submitted() {
										cs.editingFocus = true
									}
									a.st.Invalidate()
									return
								}
								cs.editingRowID = ""
								cs.editingPropID = ""
								a.saveCollectionCellValue(rowID, prop, v, false)
							}
						})
						design.AttachFieldFocus(wrapRow, wrapInp)
						if numInvalid {
							ui.Text(c, "Enter a valid number (Esc to cancel)").
								Font(theme.UIFamily()).FontSize(10.5).
								TextColor(design.ColorDestructive()).SingleLine()
						}
					})
				} else {
					vBtn := ui.ButtonBase(c.Key(prefix+"-val-"+rowID+"-"+prop.ID)).
						Label("Edit "+prop.Name).
						Grow(1).Shrink(1).MinWidth(0).Height(26).Padding(0, 6).Radius(6).
						Row().Justify(ui.Start).AlignItems(ui.Center).
						FocusRing(false).Cursor(ui.CursorText).
						Transition(design.WithMotion(c, design.TransitionColors())).
						OnClick(func() {
							cs.editingRowID = editKey
							cs.editingPropID = prop.ID
							cs.editingText = textVal
							cs.editingFocus = true
							a.st.Invalidate()
						})
					vHovered := vBtn.Hovered()
					if vHovered {
						vBtn.Background(design.ColorWashHover())
					}
					vBtn.Children(func() {
						if textVal == "" {
							ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
						} else if prop.Type == "url" {
							ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(theme.Link()).SingleLine().Shrink(1)
						} else {
							ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
						}
					})
					a.renderCellTrailingActionBtn(c, prefix+"-act-"+rowID+"-"+prop.ID, prop, textVal, rowHovered || vHovered)
				}
			}
		}

		if compactStack {
			itemBox := ui.Column(c).Key(prefix+"-prop-row-"+prop.ID).FillWidth().Gap(2).Padding(2, 0)
			itemHovered := itemBox.Hovered()
			itemBox.Children(func() {
				renderLabelBtn(true)
				valRow := ui.Row(c).FillWidth().MinHeight(26).AlignItems(ui.Center).Gap(4)
				valHovered := valRow.Hovered()
				valRow.Children(func() { renderValueControl(itemHovered || valHovered) })
			})
		} else {
			itemRow := ui.Row(c).Key(prefix + "-prop-row-" + prop.ID).FillWidth().MinHeight(30).AlignItems(ui.Center).Gap(8)
			itemHovered := itemRow.Hovered()
			itemRow.Children(func() {
				renderLabelBtn(false)
				valRow := ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(4)
				valHovered := valRow.Hovered()
				valRow.Children(func() { renderValueControl(itemHovered || valHovered) })
			})
		}
	}

	ui.Column(c).FillWidth().Gap(0).Children(func() {
		ui.Column(c).FillWidth().Gap(3).Children(func() {
			for _, p := range primaryProps {
				renderPropItem(p, false)
			}
		})
		design.Disclosure(c, prefix+"-hidden-props-group", cs.showHiddenRecordProps && len(hiddenProps) > 0, func() {
			ui.Column(c).FillWidth().Padding(3, 0, 0, 0).Gap(3).Children(func() {
				for _, p := range hiddenProps {
					renderPropItem(p, true)
				}
			})
		})

		// Calm structured bottom actions: "N hidden properties" expander + "+ Add a property"
		ui.Row(c).FillWidth().Wrap().Gap(4).Padding(5, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			if len(hiddenProps) > 0 {
				noun := "properties"
				if len(hiddenProps) == 1 {
					noun = "property"
				}
				lbl := fmt.Sprintf("%d hidden %s", len(hiddenProps), noun)
				chevronIcon := "chevron-down"
				if cs.showHiddenRecordProps {
					lbl = fmt.Sprintf("Hide %d %s", len(hiddenProps), noun)
					chevronIcon = "chevron-up"
				}
				design.GhostButton(prefix + "-toggle-hidden-props").
					Size(design.ButtonXs).
					Icon(chevronIcon).
					Label(lbl).
					OnClick(func() {
						cs.showHiddenRecordProps = !cs.showHiddenRecordProps
						a.st.Invalidate()
					}).
					Render(c)
			}

			var addBtn ui.Element
			addBtn = design.GhostButton(prefix + "-add-prop").
				Size(design.ButtonXs).
				Icon("plus").
				Label("Add a property").
				OnClick(func() { a.openNewPropertyPopover(db.ID, addBtn.Bounds()) }).
				Render(c)
		})
	})
}

func (a *App) renderRecordPropVisibilityPopover(c *ui.Context, db model.Database, props []model.PropertyDefinition) {
	cs := a.colState()
	if !cs.recPropMenuOpen || cs.recPropMenuDBID != db.ID || cs.recPropMenuPropID == "" {
		return
	}
	var target *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.recPropMenuPropID {
			target = &props[i]
			break
		}
	}
	if target == nil {
		cs.recPropMenuOpen = false
		return
	}
	prop := *target
	curVis := parsePropertyRecordVisibility(prop.ConfigJSON)
	anchor := cs.recPropMenuRect
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 224, 210, 320)

	ui.Overlay(c, func() {
		design.NewPopover("col-rec-prop-menu").
			Menu().
			Width(224).
			Fit(fitH).
			OnClickOutside(func() {
				cs.recPropMenuOpen = false
				cs.recPropMenuPropID = ""
			}).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Property visibility")
				ui.Box(c).Padding(0, 12, 4, 12).Children(func() {
					ui.Text(c, "Applies to all records in this collection").
						Font(theme.UIFamily()).
						FontSize(10.5).
						TextColor(design.ColorMutedForeground())
				})
				for _, item := range []struct {
					key   string
					label string
				}{
					{model.PropVisibilityAlwaysShow, "Always show"},
					{model.PropVisibilityHideWhenEmpty, "Hide when empty"},
					{model.PropVisibilityAlwaysHide, "Always hide"},
				} {
					it := item
					design.NewMenuItem("rpv-" + it.key).
						Label(it.label).
						Checked(curVis == it.key).
						OnClick(func() {
							cs.recPropMenuOpen = false
							cs.recPropMenuPropID = ""
							a.setPropertyRecordVisibility(prop, it.key)
						}).
						Render(c)
				}
				design.MenuSeparator(c)
				design.NewMenuItem("rpv-edit").
					Icon("pencil").
					Label("Edit property…").
					OnClick(func() {
						cs.recPropMenuOpen = false
						cs.recPropMenuPropID = ""
						a.openEditPropertyPopover(db.ID, prop, anchor)
					}).
					Render(c)
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderRecordLayoutPopover(c *ui.Context, db model.Database) {
	cs := a.colState()
	if !cs.layoutMenuOpen || cs.layoutMenuDBID != db.ID {
		return
	}
	curLayout := db.ParseSystemProps().EffectiveRecordLayout()
	left, top, fitH, _ := placePopover(c, cs.layoutMenuRect, design.AlignEnd, 264, 174, 260)

	renderLayoutOption := func(key, label string, selected bool, isRight bool, onClick func()) {
		card := ui.ButtonBase(c.Key(key)).
			Label(label).
			Grow(1).Shrink(1).Basis(0).MinWidth(0).
			Padding(7).
			Gap(6).
			Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 8)).
			Column().AlignItems(ui.Stretch).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(onClick)
		if selected {
			card.Background(design.ColorBrandAccentSoft()).Border(1, design.ColorBrandAccent())
		} else if card.Hovered() {
			card.Background(design.ColorWashHover()).Border(1, design.ColorBorder())
		} else {
			card.Background(design.ColorSurfaceSubtle()).Border(1, design.ColorBorder())
		}

		barMuted := design.Alpha(design.ColorMutedForeground(), 0.28)
		barStrong := design.Alpha(design.ColorForeground(), 0.45)
		accentPill := design.Alpha(design.ColorBrandAccent(), 0.72)

		card.Children(func() {
			// Miniature visual layout diagram (wireframe)
			frame := ui.Box(c).
				FillWidth().
				Height(54).
				Radius(5).
				Background(design.ColorCard()).
				Border(0.75, design.ColorBorder()).
				Clip()
			if isRight {
				frame.Row().AlignItems(ui.Stretch).Children(func() {
					// Left document prose pane
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Padding(6, 5).Gap(4).Children(func() {
						ui.Box(c).Width(32).Height(4.5).Radius(2).Background(barStrong)
						ui.Box(c).FillWidth().Height(2.5).Radius(1.25).Background(barMuted)
						ui.Box(c).Width(42).Height(2.5).Radius(1.25).Background(barMuted)
						ui.Box(c).Width(34).Height(2.5).Radius(1.25).Background(barMuted)
					})
					// Vertical divider
					ui.Box(c).Width(0.75).FillHeight().Background(design.ColorBorder())
					// Highlighted right properties panel
					ui.Column(c).Width(36).Shrink(0).FillHeight().Padding(6, 4).Gap(3.5).Background(design.ColorBrandAccentSoft()).Children(func() {
						ui.Box(c).FillWidth().Height(4).Radius(2).Background(accentPill)
						ui.Box(c).Width(22).Height(3).Radius(1.5).Background(accentPill)
						ui.Box(c).FillWidth().Height(3).Radius(1.5).Background(accentPill)
					})
				})
			} else {
				frame.Column().Padding(5, 6).Gap(3.5).Children(func() {
					// Tiny page title bar
					ui.Box(c).Width(38).Height(4.5).Radius(2).Background(barStrong)
					// Highlighted top inline properties band above content
					ui.Column(c).FillWidth().Padding(3, 4).Gap(2.5).Radius(3).Background(design.ColorBrandAccentSoft()).Children(func() {
						ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Width(16).Height(2.5).Radius(1.25).Background(barMuted)
							ui.Box(c).Width(24).Height(3.5).Radius(1.75).Background(accentPill)
						})
						ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Width(16).Height(2.5).Radius(1.25).Background(barMuted)
							ui.Box(c).Width(18).Height(3.5).Radius(1.75).Background(accentPill)
						})
					})
					// Document prose lines below
					ui.Box(c).FillWidth().Height(2.5).Radius(1.25).Background(barMuted)
					ui.Box(c).Width(56).Height(2.5).Radius(1.25).Background(barMuted)
				})
			}

			// Concise label + active check indicator
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(4).Children(func() {
				fg := design.ColorForeground()
				if selected {
					fg = design.ColorBrandAccent()
				}
				ui.Text(c, label).
					Font(theme.UIFamily()).
					FontSize(11.5).
					FontWeight(500).
					TextColor(fg).
					SingleLine()
				if selected {
					design.Icon(c, "check", 12, design.ColorBrandAccent())
				}
			})
		})
	}

	ui.Overlay(c, func() {
		design.NewPopover("col-rec-layout-menu").
			Padded().
			Width(264).
			Fit(fitH).
			OnClickOutside(func() { cs.layoutMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						ui.Text(c, "Record layout").
							Font(theme.UIFamily()).
							FontSize(11).
							FontWeight(600).
							TextColor(design.ColorMutedForeground())
						ui.Text(c, "Applies to all records in this collection").
							Font(theme.UIFamily()).
							FontSize(10.5).
							TextColor(design.ColorMutedForeground())
					})
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Stretch).Children(func() {
						renderLayoutOption("rl-right", "Right panel", curLayout == model.RecordLayoutRightDetails, true, func() {
							cs.layoutMenuOpen = false
							a.setCollectionRecordLayout(db, model.RecordLayoutRightDetails)
						})
						renderLayoutOption("rl-top", "Top inline", curLayout == model.RecordLayoutTopInline, false, func() {
							cs.layoutMenuOpen = false
							a.setCollectionRecordLayout(db, model.RecordLayoutTopInline)
						})
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) setPropertyRecordVisibility(prop model.PropertyDefinition, visibility string) {
	ops := a.st.NoteOps()
	if ops == nil || prop.ID == "" {
		return
	}
	opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
	cfg := encodePropertyConfig(opts, visibility, isOptionBasedPropType(prop.Type))
	if _, err := ops.UpdateProperty(context.Background(), prop.ID, noteops.UpdatePropertyInput{
		ConfigJSON: &cfg,
	}); err != nil {
		a.ToastError("Failed to update property visibility", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) setCollectionRecordLayout(db model.Database, layout string) {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return
	}
	sp := db.ParseSystemProps()
	openRightDetails := false
	if layout == model.RecordLayoutTopInline {
		sp.RecordLayout = model.RecordLayoutTopInline
	} else {
		sp.RecordLayout = model.RecordLayoutRightDetails
		openRightDetails = true
	}
	encoded := model.EncodeCollectionSystemProps(sp)
	if _, err := ops.UpdateDatabaseByID(context.Background(), db.ID, noteops.UpdateDatabaseInput{
		SystemPropsJSON: &encoded,
	}); err != nil {
		a.ToastError("Failed to update record layout", err.Error())
		return
	}
	if openRightDetails {
		a.setCollectionDetailsOpen(true)
	}
	_ = a.st.Refresh(context.Background())
}

// --- Per-View Properties Column Toggles Popover ("Shown in view") ---

func (a *App) renderCollectionPropsPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.propsMenuOpen || cs.propsTargetBlock != targetBlock {
		return
	}
	orderedProps := orderCollectionPropsForView(activeView, props)
	_, hiddenSet, showTags, showEdited, showCreated := parseViewVisibleState(activeView, sysProps, props)
	left, top, fitH, _ := placePopover(c, cs.propsMenuRect, design.AlignEnd, 268, 320, 440)

	ui.Overlay(c, func() {
		design.NewPopover("col-props-popover").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(func() {
				cs.propsMenuOpen = false
				cs.propsTargetBlock = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Row(c).FillWidth().Padding(2, 6, 4, 6).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						ui.Text(c, "Shown in view").
							Font(theme.UIFamily()).
							FontSize(11).
							FontWeight(600).
							TextColor(design.ColorMutedForeground())
					})

					renderToggleRow := func(key, label, icon string, shown bool, propKey string, customProp *model.PropertyDefinition, reorderIdx int, totalCustom int) {
						rowWrap := ui.Row(c).Key(key + "-wrap").
							FillWidth().
							Height(30).
							AlignItems(ui.Center).
							Gap(2)
						rowHovered := rowWrap.Hovered()
						rowWrap.Children(func() {
							rowBtn := ui.ButtonBase(c.Key(key)).
								Label("Toggle in view: "+label).
								Grow(1).Shrink(1).MinWidth(0).
								Height(30).
								Padding(0, 8).
								Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
								Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									a.toggleViewPropertyVisibility(db, activeView, sysProps, props, propKey)
								})
							if rowBtn.Hovered() {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(1).MinWidth(0).Children(func() {
									design.Icon(c, icon, 13, design.ColorMutedForeground())
									ui.Text(c, label).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorForeground()).
										SingleLine().
										Shrink(1)
								})
								if shown {
									design.Icon(c, "eye", 13.5, design.ColorBrandAccent())
								} else {
									design.Icon(c, "eye-off", 13.5, design.ColorMutedForeground())
								}
							})
							if customProp != nil {
								cp := *customProp
								editSlot := ui.Box(c).Key("pm-edit-slot-"+cp.ID).Size(22, 22).Center().Shrink(0)
								var editHot bool
								editSlot.Children(func() {
									eb := design.GhostButton("pm-edit-" + cp.ID).
										Size(design.ButtonXs).
										Width(22).Height(22).PaddingX(0).
										Icon("pencil").
										Tooltip("Edit property").
										OnClick(func() {
											anchor := rowWrap.Bounds()
											if anchor.W <= 0 {
												anchor = cs.propsMenuRect
											}
											cs.propsMenuOpen = false
											cs.propsTargetBlock = ""
											a.openEditPropertyPopover(db.ID, cp, anchor)
										}).
										Render(c).
										Label("Edit property: " + cp.Name)
									editHot = eb.Hovered() || eb.Focused()
								})
								editOp := float32(0)
								if rowHovered || editHot {
									editOp = 1
								}
								design.AnimateOpacity(c, editSlot, editOp)
							}
							if reorderIdx >= 0 && totalCustom > 1 {
								design.GhostButton("pm-up-" + propKey).
									Size(design.ButtonXs).
									Width(22).Height(22).PaddingX(0).
									Icon("chevron-up").
									Tooltip("Move up").
									Disabled(reorderIdx == 0).
									OnClick(func() {
										a.moveViewPropertyOrder(db, activeView, sysProps, props, propKey, -1)
									}).
									Render(c).
									Label("Move " + label + " up")
								design.GhostButton("pm-dn-" + propKey).
									Size(design.ButtonXs).
									Width(22).Height(22).PaddingX(0).
									Icon("chevron-down").
									Tooltip("Move down").
									Disabled(reorderIdx >= totalCustom-1).
									OnClick(func() {
										a.moveViewPropertyOrder(db, activeView, sysProps, props, propKey, 1)
									}).
									Render(c).
									Label("Move " + label + " down")
							}
						})
					}

					for idx, p := range orderedProps {
						prop := p
						renderToggleRow("pm-vis-"+prop.ID, prop.Name, propTypeIcon(prop.Type), !hiddenSet[prop.ID], prop.ID, &prop, idx, len(orderedProps))
					}

					if len(orderedProps) > 0 {
						design.Separator(c)
					}
					sysTagsLbl := "Tags"
					for _, p := range orderedProps {
						if strings.EqualFold(strings.TrimSpace(p.Name), "Tags") {
							sysTagsLbl = "Tags (global)"
							break
						}
					}
					renderToggleRow("pm-vis-tags", sysTagsLbl, "hash", showTags, viewSysPropTags, nil, -1, 0)
					renderToggleRow("pm-vis-edited", "Last edited", "history", showEdited, viewSysPropEdited, nil, -1, 0)
					if activeView.ViewType != "board" && activeView.ViewType != "gallery" {
						renderToggleRow("pm-vis-created", "Created", "clock", showCreated, viewSysPropCreated, nil, -1, 0)
					}

					design.Separator(c)
					design.GhostButton("pm-new-prop").
						Size(design.ButtonXs).
						Height(30).
						PaddingX(8).
						Gap(8).
						Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
						JustifyStart().
						Icon("plus").
						Label("New property").
						OnClick(func() {
							anchor := cs.propsMenuRect
							cs.propsMenuOpen = false
							cs.propsTargetBlock = ""
							a.openNewPropertyPopover(db.ID, anchor)
						}).
						Render(c).
						FillWidth()
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderCollectionColumnHeaderPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.colHdrMenuOpen || cs.colHdrMenuDBID != db.ID || cs.colHdrMenuViewID != activeView.ID || cs.colHdrMenuTargetBlock != targetBlock {
		return
	}
	orderedProps := orderCollectionPropsForView(activeView, props)
	propIdx := -1
	var prop model.PropertyDefinition
	for i, p := range orderedProps {
		if p.ID == cs.colHdrMenuPropID {
			propIdx = i
			prop = p
			break
		}
	}
	if propIdx < 0 {
		cs.colHdrMenuOpen = false
		return
	}

	closeMenu := func() {
		cs.colHdrMenuOpen = false
		cs.colHdrMenuPropID = ""
		cs.colHdrMenuTargetBlock = ""
		cs.colHdrMenuIdx = 0
	}

	sortRules := parseViewSortRules(activeView.SortJSON)
	isSortAsc := len(sortRules) > 0 && sortRules[0].PropID == prop.ID && sortRules[0].Dir == "asc"
	isSortDesc := len(sortRules) > 0 && sortRules[0].PropID == prop.ID && sortRules[0].Dir == "desc"

	type colActionSpec struct {
		key      string
		icon     string
		label    string
		checked  bool
		disabled bool
		sepAfter bool
		run      func()
	}
	actions := []colActionSpec{
		{
			key:     "col-hm-sort-asc",
			icon:    "arrow-up",
			label:   "Sort ascending",
			checked: isSortAsc,
			run: func() {
				closeMenu()
				var next []viewSortRule
				if !isSortAsc {
					next = append(next, viewSortRule{PropID: prop.ID, Dir: "asc"})
				}
				for _, r := range sortRules {
					if r.PropID != prop.ID {
						next = append(next, r)
					}
				}
				a.saveViewSortRules(db, activeView, next)
			},
		},
		{
			key:     "col-hm-sort-desc",
			icon:    "arrow-down",
			label:   "Sort descending",
			checked: isSortDesc,
			run: func() {
				closeMenu()
				var next []viewSortRule
				if !isSortDesc {
					next = append(next, viewSortRule{PropID: prop.ID, Dir: "desc"})
				}
				for _, r := range sortRules {
					if r.PropID != prop.ID {
						next = append(next, r)
					}
				}
				a.saveViewSortRules(db, activeView, next)
			},
		},
		{
			key:      "col-hm-filter",
			icon:     "list-filter",
			label:    "Filter by this property",
			sepAfter: len(orderedProps) <= 1,
			run: func() {
				anchor := cs.colHdrMenuRect
				blk := cs.colHdrMenuTargetBlock
				closeMenu()
				fields := buildCollectionFilterFields(props)
				fm := findFilterFieldMeta(fields, prop.ID)
				next := parseViewFilterConfig(activeView.FilterJSON)
				op := defaultFilterOpForKind(fm.Kind)
				rule := viewFilterRule{
					ID:     newFilterRuleID(),
					PropID: fm.ID,
					Op:     op,
					Value:  "",
				}
				next.Rules = append(next.Rules, rule)
				a.closeCollectionPopovers()
				cs.filterOpen = true
				cs.filterTargetBlock = blk
				cs.filterRect = anchor
				if isOptionBasedPropType(fm.Kind) || fm.Kind == "tags" {
					cs.filterSubPickerRuleID = rule.ID
					cs.filterSubPickerKind = "opt"
				} else if !isUnaryFilterOp(op) {
					cs.filterFocusRuleID = rule.ID
				}
				a.saveViewFilterConfig(db, activeView, next)
				a.st.Invalidate()
			},
		},
	}
	if len(orderedProps) > 1 {
		actions = append(actions,
			colActionSpec{
				key:      "col-hm-move-left",
				icon:     "arrow-left",
				label:    "Move left",
				disabled: propIdx <= 0,
				run: func() {
					closeMenu()
					a.moveViewPropertyOrder(db, activeView, sysProps, props, prop.ID, -1)
				},
			},
			colActionSpec{
				key:      "col-hm-move-right",
				icon:     "arrow-right",
				label:    "Move right",
				disabled: propIdx >= len(orderedProps)-1,
				sepAfter: true,
				run: func() {
					closeMenu()
					a.moveViewPropertyOrder(db, activeView, sysProps, props, prop.ID, 1)
				},
			},
		)
	}
	actions = append(actions,
		colActionSpec{
			key:   "col-hm-edit",
			icon:  "pencil",
			label: "Edit property…",
			run: func() {
				anchor := cs.colHdrMenuRect
				blk := targetBlock
				closeMenu()
				a.openEditPropertyPopover(db.ID, prop, anchor)
				cs.propEditorBlockID = blk
			},
		},
		colActionSpec{
			key:   "col-hm-hide",
			icon:  "eye-off",
			label: "Hide in view",
			run: func() {
				closeMenu()
				a.toggleViewPropertyVisibility(db, activeView, sysProps, props, prop.ID)
			},
		},
	)

	enabled := make([]int, 0, len(actions))
	for i, act := range actions {
		if !act.disabled {
			enabled = append(enabled, i)
		}
	}
	if cs.colHdrMenuIdx < 0 || cs.colHdrMenuIdx >= len(enabled) {
		cs.colHdrMenuIdx = 0
	}

	left, top, fitH, _ := placePopover(c, cs.colHdrMenuRect, design.AlignStart, design.MenuWSM, 224, 280)
	ui.Overlay(c, func() {
		pop := design.NewPopover("col-hdr-menu-pop").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			OnClickOutside(closeMenu).
			Render(c, func(c *ui.Context) {
				keyUp := c.Shortcut(0, ui.KeyUp)
				keyDown := c.Shortcut(0, ui.KeyDown)
				keyEnter := c.Shortcut(0, ui.KeyEnter)
				keyEsc := c.Shortcut(0, ui.KeyEscape)
				if keyEsc {
					closeMenu()
					return
				}
				hdrNavMoved := false
				if keyDown && len(enabled) > 0 {
					cs.colHdrMenuIdx = (cs.colHdrMenuIdx + 1) % len(enabled)
					hdrNavMoved = true
				} else if keyUp && len(enabled) > 0 {
					cs.colHdrMenuIdx = (cs.colHdrMenuIdx - 1 + len(enabled)) % len(enabled)
					hdrNavMoved = true
				} else if keyEnter && len(enabled) > 0 {
					actions[enabled[cs.colHdrMenuIdx]].run()
					return
				}

				activeActIdx := -1
				if len(enabled) > 0 {
					activeActIdx = enabled[cs.colHdrMenuIdx]
				}
				for i, act := range actions {
					item := act
					mi := design.NewMenuItem(item.key).
						Icon(item.icon).
						Label(item.label).
						Checked(item.checked).
						Selected(i == activeActIdx).
						Disabled(item.disabled)
					if !item.disabled {
						mi.OnClick(item.run)
					}
					miEl := mi.Render(c)
					if i == activeActIdx && hdrNavMoved {
						design.ScrollMenuRowIntoView(c, miEl, false)
					}
					if item.sepAfter {
						design.MenuSeparator(c)
					}
				}
			})
		pop.Absolute().Left(left).Top(top).Modal().Focusable().FocusRing(false).AutoFocus()
	})
}

// --- Inline Anchored Property Popover (Replaces heavy centered modal!) ---

func (a *App) openNewPropertyPopover(dbID string, anchor ui.Rect) {
	cs := a.colState()
	a.closeCollectionPopovers()
	cs.propEditorOpen = true
	cs.propEditorRect = anchor
	cs.propEditorDBID = dbID
	cs.propEditorPropID = ""
	cs.propEditorName = ""
	cs.propEditorType = "text"
	cs.propEditorOrigType = "text"
	cs.propEditorTypeExpanded = true
	cs.propEditorVisibility = model.PropVisibilityAlwaysShow
	cs.propEditorOpts = nil
	cs.propEditorNewOpt = ""
	cs.propEditorFocus = true
	a.st.Invalidate()
}

func (a *App) openEditPropertyPopover(dbID string, prop model.PropertyDefinition, anchor ui.Rect) {
	cs := a.colState()
	a.closeCollectionPopovers()
	cs.propEditorOpen = true
	cs.propEditorRect = anchor
	cs.propEditorDBID = dbID
	cs.propEditorPropID = prop.ID
	cs.propEditorName = prop.Name
	cs.propEditorType = prop.Type
	cs.propEditorOrigType = prop.Type
	cs.propEditorTypeExpanded = false
	cs.propEditorVisibility = parsePropertyRecordVisibility(prop.ConfigJSON)
	cs.propEditorOpts = parsePropertyOptionsOrdered(prop.ConfigJSON)
	cs.propEditorNewOpt = ""
	cs.propEditorFocus = true
	a.st.Invalidate()
}

func (a *App) renderPropertyEditorPopover(c *ui.Context, db model.Database, targetBlock string) {
	cs := a.colState()
	if !cs.propEditorOpen || cs.propEditorDBID != db.ID || cs.propEditorBlockID != targetBlock {
		return
	}
	isEdit := cs.propEditorPropID != ""
	title := "New property"
	if isEdit {
		title = "Edit property"
	}
	closePop := func() {
		cs.propEditorOpen = false
		cs.propOptEditID = ""
		cs.propOptEditText = ""
		cs.propOptEditFocus = false
		cs.propColorPickerOptID = ""
	}
	commitInlineOptEdit := func() bool {
		if cs.propOptEditID == "" {
			return true
		}
		trimmed := strings.TrimSpace(cs.propOptEditText)
		if trimmed != "" {
			for i := range cs.propEditorOpts {
				if cs.propEditorOpts[i].ID != cs.propOptEditID && strings.EqualFold(strings.TrimSpace(cs.propEditorOpts[i].Label), trimmed) {
					a.ToastError("Duplicate option", fmt.Sprintf("%q already exists", trimmed))
					cs.propOptEditID = ""
					cs.propOptEditText = ""
					cs.propOptEditFocus = false
					return false
				}
			}
			for i := range cs.propEditorOpts {
				if cs.propEditorOpts[i].ID == cs.propOptEditID {
					cs.propEditorOpts[i].Label = trimmed
					break
				}
			}
		}
		cs.propOptEditID = ""
		cs.propOptEditText = ""
		cs.propOptEditFocus = false
		return true
	}
	addDraftOpt := func() bool {
		lbl := strings.TrimSpace(cs.propEditorNewOpt)
		if lbl == "" {
			return true
		}
		for _, ex := range cs.propEditorOpts {
			if strings.EqualFold(strings.TrimSpace(ex.Label), lbl) {
				a.ToastError("Duplicate option", fmt.Sprintf("%q already exists", lbl))
				return false
			}
		}
		col := collectionSemanticPalette[len(cs.propEditorOpts)%len(collectionSemanticPalette)]
		grp := ""
		if cs.propEditorType == "status" {
			grp = inferStatusGroup(lbl)
		}
		cs.propEditorOpts = append(cs.propEditorOpts, collectionPropDraftOption{
			ID:    newOptionID(),
			Label: lbl,
			Color: col,
			Group: grp,
		})
		cs.propEditorNewOpt = ""
		a.st.Invalidate()
		return true
	}
	save := func() {
		if !commitInlineOptEdit() {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			closePop()
			return
		}
		name := strings.TrimSpace(cs.propEditorName)
		if name == "" {
			name = propTypeLabel(cs.propEditorType)
		}
		hasOptions := isOptionBasedPropType(cs.propEditorType)
		// Auto-commit pending option draft if user typed one before hitting Save.
		if hasOptions && strings.TrimSpace(cs.propEditorNewOpt) != "" {
			if !addDraftOpt() {
				return
			}
		}
		if cs.propEditorType == "status" && len(cs.propEditorOpts) == 0 {
			cs.propEditorOpts = defaultStatusDraftOptions()
		}
		cfgJSON := encodePropertyConfig(cs.propEditorOpts, cs.propEditorVisibility, hasOptions)
		if isEdit {
			snap := a.st.Snapshot()
			var origProp model.PropertyDefinition
			hasOrigProp := false
			for _, p := range snap.Properties {
				if p.ID == cs.propEditorPropID && p.DeletedAt == nil {
					origProp = p
					hasOrigProp = true
					break
				}
			}
			t := cs.propEditorType
			_, err := ops.UpdateProperty(context.Background(), cs.propEditorPropID, noteops.UpdatePropertyInput{
				Name:       &name,
				Type:       &t,
				ConfigJSON: &cfgJSON,
			})
			if err != nil {
				a.ToastError("Failed to update property", err.Error())
				return
			}
			// Prune orphaned option IDs if options were removed while editing an option-based property.
			if hasOrigProp && isOptionBasedPropType(origProp.Type) && isOptionBasedPropType(t) {
				kept := make(map[string]bool, len(cs.propEditorOpts))
				for _, o := range cs.propEditorOpts {
					kept[o.ID] = true
				}
				origOpts := parsePropertyOptionsOrdered(origProp.ConfigJSON)
				removedIDs := make(map[string]bool)
				for _, o := range origOpts {
					if !kept[o.ID] {
						removedIDs[o.ID] = true
						removedIDs[o.Label] = true
					}
				}
				if len(removedIDs) > 0 {
					ctx := context.Background()
					for _, pv := range snap.PropertyValues {
						if pv.DeletedAt != nil || pv.PropertyID != origProp.ID {
							continue
						}
						if t == "multi_select" {
							ids := decodeMultiSelectIDs(pv.ValueJSON)
							filtered := make([]string, 0, len(ids))
							changed := false
							for _, id := range ids {
								if removedIDs[id] {
									changed = true
									continue
								}
								filtered = append(filtered, id)
							}
							if changed {
								vj := encodeMultiSelectJSON(filtered)
								_, _ = ops.SetNotePropertyValue(ctx, pv.NoteID, origProp.ID, noteops.SetPropertyValueInput{
									ValueType: "multi_select",
									ValueJSON: &vj,
								})
							}
						} else {
							val, _ := decodeCellRawValue(origProp.Type, pv.ValueJSON)
							if val != "" && removedIDs[val] {
								emptyVJ := encodeCellValueJSON(t, "", false)
								_, _ = ops.SetNotePropertyValue(ctx, pv.NoteID, origProp.ID, noteops.SetPropertyValueInput{
									ValueType: t,
									ValueJSON: &emptyVJ,
								})
							}
						}
					}
				}
			}
		} else {
			dbIDCopy := db.ID
			_, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
				DatabaseID: &dbIDCopy,
				Name:       name,
				Type:       cs.propEditorType,
				ConfigJSON: cfgJSON,
			})
			if err != nil {
				a.ToastError("Failed to create property", err.Error())
				return
			}
		}
		closePop()
		_ = a.st.Refresh(context.Background())
	}

	anchor := cs.propEditorRect
	if anchor.W <= 0 {
		winW, _ := c.Size()
		if winW <= 0 {
			winW = 1024
		}
		anchor = ui.Rect{X: winW - 64, Y: 132, W: 28, H: 28}
	}
	showTypeGrid := !isEdit || cs.propEditorTypeExpanded
	estH := float32(340)
	if !showTypeGrid {
		estH = 210
	}
	if isOptionBasedPropType(cs.propEditorType) {
		if showTypeGrid {
			estH = 500
		} else {
			estH = 350
		}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 324, estH, 660)

	ui.Overlay(c, func() {
		design.NewPopover("col-prop-editor-popover").
			Padded().
			Width(324).
			Fit(fitH).
			OnClickOutside(func() {
				if cs.propColorPickerOptID != "" {
					return
				}
				if isEdit || strings.TrimSpace(cs.propEditorName) != "" {
					save()
				} else {
					closePop()
				}
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					// 1. Header label ("New property" or "Edit property")
					ui.Text(c, title).
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					// 2. Auto-focused Property Name TextField (submits on Enter, cancels on Esc!)
					var peIn ui.Element
					peField := design.NewField("pe-name-field").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("pe-name-field:input"), &cs.propEditorName).
								Label("Property name…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Property name…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnSubmit(func() { save() })
							in.Bind(&cs.propEditorHandle)
							peIn = in
							if cs.propEditorFocus {
								design.FocusSelectAll(c, &cs.propEditorHandle, in)
								cs.propEditorFocus = false
							}
							if in.Shortcut(0, ui.KeyEscape) {
								closePop()
							}
						})
					design.AttachFieldFocus(peField, peIn)

					// 3. Property Type selector: expanded 2-col grid on new property; compact toggle when editing!
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						ui.Text(c, "Type").
							Font(theme.UIFamily()).
							FontSize(10.5).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
						if isEdit {
							curChev := "chevron-down"
							if cs.propEditorTypeExpanded {
								curChev = "chevron-up"
							}
							tBtn := ui.ButtonBase(c.Key("pe-type-toggle")).
								Label("Property type: "+propTypeLabel(cs.propEditorType)).
								Tooltip("Change property type").
								FillWidth().
								Height(28).
								Padding(0, 8).
								Radius(design.SurfaceRadiusControl()).
								Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(6).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									cs.propEditorTypeExpanded = !cs.propEditorTypeExpanded
									a.st.Invalidate()
								})
							design.ApplyFieldSurface(tBtn, tBtn.Hovered(), cs.propEditorTypeExpanded, false)
							tBtn.Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
									design.Icon(c, propTypeIcon(cs.propEditorType), 13, design.ColorBrandAccent())
									ui.Text(c, propTypeLabel(cs.propEditorType)).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										FontWeight(500).
										TextColor(design.ColorForeground()).
										SingleLine().
										Shrink(1)
								})
								design.Icon(c, curChev, 12, design.ColorMutedForeground())
							})
						}
						if showTypeGrid {
							for start := 0; start < len(collectionPropTypes); start += 2 {
								end := min(len(collectionPropTypes), start+2)
								ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
									for idx := start; idx < end; idx++ {
										m := collectionPropTypes[idx]
										selected := cs.propEditorType == m.Key
										rowBtn := ui.ButtonBase(c.Key("pe-type-"+m.Key)).
											Label("Type: "+m.Label).
											Grow(1).Shrink(1).Basis(0).MinWidth(0).
											Height(27).
											Padding(0, 7).
											Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
											Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												cs.propEditorType = m.Key
												if m.Key == "status" && len(cs.propEditorOpts) == 0 {
													cs.propEditorOpts = defaultStatusDraftOptions()
												}
												if isEdit {
													cs.propEditorTypeExpanded = false
												}
												a.st.Invalidate()
											})
										if selected {
											rowBtn.Background(design.ColorWashActive())
										} else if rowBtn.Hovered() {
											rowBtn.Background(design.ColorWashHover())
										}
										rowBtn.Children(func() {
											icCol := design.ColorMutedForeground()
											if selected {
												icCol = design.ColorBrandAccent()
											}
											ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
												design.Icon(c, m.Icon, 13, icCol)
												ui.Text(c, m.Label).
													Font(theme.UIFamily()).
													FontSize(11.5).
													FontWeight(500).
													TextColor(design.ColorForeground()).
													SingleLine().
													Shrink(1)
											})
											if selected {
												design.Icon(c, "check", 12, design.ColorBrandAccent())
											}
										})
									}
								})
							}
						}
						if isEdit && isOptionBasedPropType(cs.propEditorOrigType) && !isOptionBasedPropType(cs.propEditorType) {
							warnBg, warnFg, warnDot := design.SemanticTagColors("amber")
							ui.Row(c).Key("pe-type-loss-warn").
								FillWidth().
								Padding(4, 8).
								Gap(6).
								Radius(6).
								Background(warnBg).
								Border(0.5, design.Alpha(warnDot, 0.35)).
								AlignItems(ui.Center).
								Children(func() {
									design.Icon(c, "triangle-alert", 12, warnFg)
									ui.Text(c, "Changing type removes existing options.").
										Font(theme.UIFamily()).
										FontSize(10.5).
										FontWeight(500).
										TextColor(warnFg).
										SingleLine().
										Shrink(1)
								})
						}
					})

					// 4. Inline Options Builder (inline option rename + semantic color swatch palette popover!)
					if isOptionBasedPropType(cs.propEditorType) {
						design.Separator(c)
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							ui.Text(c, "Options").
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(500).
								TextColor(design.ColorMutedForeground())

							for idx := range cs.propEditorOpts {
								i := idx
								opt := cs.propEditorOpts[i]
								_, _, dotFg := design.SemanticTagColors(opt.Color)
								ui.Row(c).Key("pe-opt-" + opt.ID).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									var dot ui.Element
									dot = ui.ButtonBase(c.Key("pe-opt-col-"+opt.ID)).
										Label("Change color: "+opt.Label).
										Tooltip("Choose color").
										Size(20, 20).Radius(10).Center().
										FocusRing(false).Cursor(ui.CursorPointer).
										OnClick(func() {
											if cs.propColorPickerOptID == opt.ID {
												cs.propColorPickerOptID = ""
											} else {
												cs.propColorPickerOptID = opt.ID
												cs.propColorPickerRect = dot.Bounds()
											}
											a.st.Invalidate()
										})
									if dot.Hovered() || cs.propColorPickerOptID == opt.ID {
										dot.Background(design.ColorWashHover())
									}
									dot.Children(func() {
										ui.Box(c).Size(10, 10).Radius(5).Background(dotFg)
									})

									if cs.propOptEditID == opt.ID {
										optInp := ui.TextInputBase(c.Key("pe-opt-edit-"+opt.ID), &cs.propOptEditText).
											Label("Edit option name").
											Grow(1).MinWidth(0).Height(24).
											Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).
											TextColor(design.ColorForeground()).
											CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
											FocusRing(false)
										optInp.Bind(&cs.propOptEditHandle)
										if cs.propOptEditFocus {
											design.FocusSelectAll(c, &cs.propOptEditHandle, optInp)
											cs.propOptEditFocus = false
										}
										if optInp.Shortcut(0, ui.KeyEscape) {
											cs.propOptEditID = ""
											cs.propOptEditText = ""
											a.st.Invalidate()
										} else if optInp.Submitted() || optInp.FocusLeft() {
											commitInlineOptEdit()
											a.st.Invalidate()
										}
									} else {
										renameBtn := ui.ButtonBase(c.Key("pe-opt-rename-"+opt.ID)).
											Label("Rename option: "+opt.Label).
											Tooltip("Click to rename option").
											Grow(1).Shrink(1).MinWidth(0).Height(24).
											Padding(0, 2).Radius(6).
											Row().Justify(ui.Start).AlignItems(ui.Center).
											FocusRing(false).Cursor(ui.CursorText).
											OnClick(func() {
												commitInlineOptEdit()
												cs.propColorPickerOptID = ""
												cs.propOptEditID = opt.ID
												cs.propOptEditText = opt.Label
												cs.propOptEditFocus = true
												a.st.Invalidate()
											})
										if renameBtn.Hovered() {
											renameBtn.Background(design.ColorWashHover())
										}
										renameBtn.Children(func() {
											renderSemanticPill(c, opt.Label, opt.Color)
										})
									}

									if cs.propEditorType == "status" {
										curGrp := opt.Group
										if curGrp == "" {
											curGrp = inferStatusGroup(opt.Label)
										}
										grpLbl, nextGrp := "In progress", model.StatusGroupComplete
										switch curGrp {
										case model.StatusGroupTodo:
											grpLbl, nextGrp = "To-do", model.StatusGroupInProgress
										case model.StatusGroupComplete:
											grpLbl, nextGrp = "Complete", model.StatusGroupTodo
										}
										grpBtn := ui.ButtonBase(c.Key("pe-opt-grp-"+opt.ID)).
											Label(fmt.Sprintf("Status group for %s: %s", opt.Label, grpLbl)).
											Tooltip("Status group · click to switch (To-do / In progress / Complete)").
											Height(20).
											Padding(0, 6).
											Radius(design.RadiusPill).
											Border(0.5, design.ColorBorder()).
											Background(design.ColorSurfaceSubtle()).
											Row().Center().
											Shrink(0).
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												if i >= 0 && i < len(cs.propEditorOpts) {
													cs.propEditorOpts[i].Group = nextGrp
													a.st.Invalidate()
												}
											})
										if grpBtn.Hovered() {
											grpBtn.Background(design.ColorWashHover())
										}
										grpBtn.Children(func() {
											ui.Text(c, grpLbl).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(10).
												FontWeight(500).
												TextColor(design.ColorMutedForeground())
										})
									}

									design.GhostButton("pe-opt-rm-" + opt.ID).
										Size(design.ButtonXs).
										Icon("x").
										Tooltip("Remove option").
										OnClick(func() {
											if cs.propOptEditID == opt.ID {
												cs.propOptEditID = ""
											}
											if cs.propColorPickerOptID == opt.ID {
												cs.propColorPickerOptID = ""
											}
											removed := opt
											cs.propEditorOpts = append(cs.propEditorOpts[:i], cs.propEditorOpts[i+1:]...)
											if isEdit {
												snap := a.st.Snapshot()
												for _, sp := range snap.Properties {
													if sp.ID == cs.propEditorPropID && sp.DeletedAt == nil {
														persistedOpts := parsePropertyOptionsOrdered(sp.ConfigJSON)
														for _, po := range persistedOpts {
															if po.ID == removed.ID {
																a.deleteCollectionOptionWithUndo(sp, persistedOpts, po, "", nil, "")
																return
															}
														}
														break
													}
												}
											}
											a.st.Invalidate()
										}).
										Render(c).
										Label("Remove option: " + opt.Label)
								})
							}

							ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
								design.TextField(c, "pe-new-opt", &cs.propEditorNewOpt, "Add option…",
									design.WithFieldSize(design.FieldSm),
									design.WithOnSubmit(func(string) { addDraftOpt() }),
								).Grow(1).MinWidth(0)
								design.OutlineButton("pe-add-opt-btn").
									Size(design.ButtonXs).
									Icon("plus").
									Label("Add").
									OnClick(func() { addDraftOpt() }).
									Render(c)
							})
						})
					}

					// 5. Action footer: Delete (when editing, with 1-click ToastUndo restoring schema + cell values!) + Cancel + Save
					design.Separator(c)
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						if isEdit {
							delBtn := ui.ButtonBase(c.Key("pe-delete")).
								Label("Delete").
								Height(26).Padding(0, 8).
								Radius(design.SurfaceRadiusControl()).
								Row().Gap(5).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									ops := a.st.NoteOps()
									pid := cs.propEditorPropID
									snap := a.st.Snapshot()
									var deletedProp model.PropertyDefinition
									foundProp := false
									for _, p := range snap.Properties {
										if p.ID == pid {
											deletedProp = p
											foundProp = true
											break
										}
									}
									var deletedVals []model.NotePropertyValue
									for _, pv := range snap.PropertyValues {
										if pv.DeletedAt == nil && pv.PropertyID == pid {
											deletedVals = append(deletedVals, pv)
										}
									}
									closePop()
									if ops != nil {
										if err := ops.DeleteProperty(context.Background(), pid, false); err != nil {
											a.ToastError("Failed to delete property", err.Error())
											return
										}
										_ = a.st.Refresh(context.Background())
										if foundProp {
											propSnap := deletedProp
											valsSnap := append([]model.NotePropertyValue(nil), deletedVals...)
											dbIDCopy := db.ID
											a.ToastUndo(fmt.Sprintf("Deleted %q property", propSnap.Name), func() {
												restored, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
													ID:         propSnap.ID,
													DatabaseID: &dbIDCopy,
													Name:       propSnap.Name,
													Type:       propSnap.Type,
													ConfigJSON: json.RawMessage(propSnap.ConfigJSON),
													SortOrder:  propSnap.SortOrder,
												})
												if err != nil {
													a.ToastError("Failed to restore property", err.Error())
													return
												}
												targetPropID := propSnap.ID
												if restored != nil && restored.ID != "" {
													targetPropID = restored.ID
												}
												valFailed := 0
												var lastValErr error
												for _, pv := range valsSnap {
													vj := pv.ValueJSON
													if _, vErr := ops.SetNotePropertyValue(context.Background(), pv.NoteID, targetPropID, noteops.SetPropertyValueInput{
														ValueType: pv.ValueType,
														ValueJSON: &vj,
													}); vErr != nil {
														valFailed++
														lastValErr = vErr
													}
												}
												_ = a.st.Refresh(context.Background())
												if valFailed > 0 {
													a.ToastError(fmt.Sprintf("Property restored; %d values failed", valFailed), lastValErr.Error())
												} else {
													a.ToastSuccess("Property restored")
												}
											})
										} else {
											a.ToastSuccess("Property deleted")
										}
									}
								})
							if delBtn.Hovered() {
								delBtn.Background(design.ColorDestructiveSoft())
							}
							delBtn.Children(func() {
								design.Icon(c, "trash-2", 12.5, design.ColorDestructive())
								ui.Text(c, "Delete").
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(500).
									TextColor(design.ColorDestructive()).
									SingleLine()
							})
						} else {
							ui.Box(c).Width(1)
						}

						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							design.GhostButton("pe-cancel").Size(design.ButtonXs).Label("Cancel").OnClick(closePop).Render(c)
							design.PrimaryButton("pe-save").Size(design.ButtonXs).Label("Save").OnClick(save).Render(c)
						})
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})

	// Semantic Color Swatch Palette Popover for Select / Multi-Select / Status options
	if cs.propColorPickerOptID != "" {
		optIdx := -1
		for i := range cs.propEditorOpts {
			if cs.propEditorOpts[i].ID == cs.propColorPickerOptID {
				optIdx = i
				break
			}
		}
		if optIdx < 0 {
			cs.propColorPickerOptID = ""
		} else {
			curColor := cs.propEditorOpts[optIdx].Color
			cAnchor := cs.propColorPickerRect
			if cAnchor.W <= 0 {
				cAnchor = ui.Rect{X: left + 16, Y: top + 200, W: 20, H: 20}
			}
			cLeft, cTop, cFitH, _ := placePopover(c, cAnchor, design.AlignStart, 212, 82, 120)
			ui.Overlay(c, func() {
				design.NewPopover("col-prop-color-pop").
					Padded().
					Width(212).
					Fit(cFitH).
					OnClickOutside(func() {
						cs.propColorPickerOptID = ""
						a.st.Invalidate()
					}).
					Render(c, func(c *ui.Context) {
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							ui.Text(c, "Option color").
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(design.ColorMutedForeground())
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
								for _, colName := range collectionSemanticPalette {
									cn := colName
									selected := curColor == cn
									bg, _, dot := design.SemanticTagColors(cn)
									capName := strings.ToUpper(cn[:1]) + cn[1:]
									swBtn := ui.ButtonBase(c.Key("pe-swatch-"+cn)).
										Label("Color: "+cn).
										Tooltip(capName).
										Size(24, 24).
										Radius(12).
										Center().
										Background(bg).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											if optIdx >= 0 && optIdx < len(cs.propEditorOpts) {
												cs.propEditorOpts[optIdx].Color = cn
											}
											cs.propColorPickerOptID = ""
											a.st.Invalidate()
										})
									if selected {
										swBtn.Border(1.5, dot)
									} else if swBtn.Hovered() {
										swBtn.Border(1.5, design.Alpha(dot, 0.7))
									} else {
										swBtn.Border(1.5, ui.RGBA(0, 0, 0, 0))
									}
									swBtn.Children(func() {
										if selected {
											design.Icon(c, "check", 11, dot)
										} else {
											ui.Box(c).Size(10, 10).Radius(5).Background(dot)
										}
									})
								}
							})
						})
					}).
					Absolute().Left(cLeft).Top(cTop)
			})
		}
	}
}

func (a *App) openSelectCellPopover(dbID, rowID, propID string, anchor ui.Rect) {
	cs := a.colState()
	wasSame := cs.selectCellRow == rowID && cs.selectCellProp == propID && (cs.selectCellDBID == "" || cs.selectCellDBID == dbID)
	a.closeCollectionPopovers()
	if !wasSame {
		cs.selectCellRow = rowID
		cs.selectCellProp = propID
		cs.selectCellDBID = dbID
		cs.selectCellRect = anchor
		cs.selectNewOpt = ""
		cs.selectLastQuery = ""
		cs.selectActiveIdx = 0
		cs.selectScrollToActive = false
		cs.selectFocus = true
		a.st.Invalidate()
	}
}

func (a *App) openMultiSelectCellPopover(dbID, rowID, propID string, anchor ui.Rect) {
	cs := a.colState()
	wasSame := cs.multiSelectRow == rowID && cs.multiSelectProp == propID && (cs.multiSelectDBID == "" || cs.multiSelectDBID == dbID)
	a.closeCollectionPopovers()
	if !wasSame {
		cs.multiSelectRow = rowID
		cs.multiSelectProp = propID
		cs.multiSelectDBID = dbID
		cs.multiSelectRect = anchor
		cs.multiSelectQuery = ""
		cs.multiSelectLastQuery = ""
		cs.multiSelectActiveIdx = 0
		cs.multiSelectScrollToActive = false
		cs.multiSelectFocus = true
		a.st.Invalidate()
	}
}

// --- Inline Select Cell Popover (with search, ↑/↓ keyboard navigation, and explicit Create!) ---

func (a *App) renderSelectCellPopover(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
	lookup cellLookup,
	targetBlock string,
) {
	cs := a.colState()
	if cs.selectCellRow == "" || cs.selectCellProp == "" || cs.selectCellBlockID != targetBlock {
		return
	}
	if cs.selectCellDBID != "" && cs.selectCellDBID != db.ID {
		return
	}
	var prop *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.selectCellProp {
			prop = &props[i]
			break
		}
	}
	if prop == nil {
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectCellDBID = ""
		return
	}
	opts := lookup.optionsFor(*prop)
	curDV, _ := lookup.get(cs.selectCellRow, prop.ID, prop.Type)
	curVal := curDV.Text
	rowID := cs.selectCellRow
	propCopy := *prop

	closeSelectPop := func() {
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectCellDBID = ""
		cs.selectNewOpt = ""
		cs.selectLastQuery = ""
		cs.selectActiveIdx = 0
		cs.selectFocus = false
		cs.selectScrollToActive = false
	}

	addAndSelectOption := func() {
		lbl := strings.TrimSpace(cs.selectNewOpt)
		if lbl == "" {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		grp := ""
		if propCopy.Type == "status" {
			grp = inferStatusGroup(lbl)
		}
		newOpt := collectionPropDraftOption{
			ID:    newOptionID(),
			Label: lbl,
			Color: collectionSemanticPalette[len(opts)%len(collectionSemanticPalette)],
			Group: grp,
		}
		updatedOpts := append(opts, newOpt)
		cfg := encodePropertyConfig(updatedOpts, parsePropertyRecordVisibility(propCopy.ConfigJSON), true)
		if _, err := ops.UpdateProperty(context.Background(), propCopy.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &cfg,
		}); err != nil {
			a.ToastError("Failed to add option", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
		a.saveCollectionCellValue(rowID, propCopy, newOpt.ID, false)
		closeSelectPop()
	}

	queryTrim := strings.TrimSpace(cs.selectNewOpt)
	queryLower := strings.ToLower(queryTrim)
	exactMatchExists := false
	for _, o := range opts {
		if strings.EqualFold(strings.TrimSpace(o.Label), queryTrim) {
			exactMatchExists = true
			break
		}
	}

	type selectGroupBlock struct {
		label string
		opts  []collectionPropDraftOption
	}
	var groupedBlocks []selectGroupBlock
	var orderedFiltered []collectionPropDraftOption
	if propCopy.Type == "status" {
		groups := []struct {
			key   string
			label string
		}{
			{model.StatusGroupTodo, "To-do"},
			{model.StatusGroupInProgress, "In progress"},
			{model.StatusGroupComplete, "Complete"},
		}
		for _, g := range groups {
			var gOpts []collectionPropDraftOption
			for _, o := range opts {
				if effectiveStatusGroup(o) != g.key {
					continue
				}
				if queryLower == "" || strings.Contains(strings.ToLower(o.Label), queryLower) {
					gOpts = append(gOpts, o)
					orderedFiltered = append(orderedFiltered, o)
				}
			}
			if len(gOpts) > 0 {
				groupedBlocks = append(groupedBlocks, selectGroupBlock{label: g.label, opts: gOpts})
			}
		}
	} else {
		for _, o := range opts {
			if queryLower == "" || strings.Contains(strings.ToLower(o.Label), queryLower) {
				orderedFiltered = append(orderedFiltered, o)
			}
		}
	}

	showCreateRow := queryTrim != "" && !exactMatchExists
	totalItems := len(orderedFiltered)
	if showCreateRow {
		totalItems++
	}
	if cs.selectNewOpt != cs.selectLastQuery {
		cs.selectLastQuery = cs.selectNewOpt
		cs.selectActiveIdx = 0
		cs.selectScrollToActive = true
	}
	if totalItems == 0 {
		cs.selectActiveIdx = -1
	} else if cs.selectActiveIdx < 0 {
		cs.selectActiveIdx = 0
	} else if cs.selectActiveIdx >= totalItems {
		cs.selectActiveIdx = totalItems - 1
	}

	selectHighlightedOrCreate := func() {
		if cs.selectActiveIdx >= 0 && cs.selectActiveIdx < len(orderedFiltered) {
			chosen := orderedFiltered[cs.selectActiveIdx]
			a.saveCollectionCellValue(rowID, propCopy, chosen.ID, false)
			closeSelectPop()
			return
		}
		if showCreateRow && (cs.selectActiveIdx == len(orderedFiltered) || len(orderedFiltered) == 0) {
			addAndSelectOption()
		}
	}

	renderOptRow := func(c *ui.Context, idx int, opt collectionPropDraftOption) {
		active := curVal == opt.ID || curVal == opt.Label
		highlighted := idx == cs.selectActiveIdx
		canDelete := propCopy.Type != "status"
		rowWrap := ui.Row(c).Key("sel-opt-row-"+opt.ID).
			FillWidth().Height(28).Padding(0, 4, 0, 6).Gap(4).
			Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
			AlignItems(ui.Center)
		rowHovered := rowWrap.Hovered()
		if highlighted {
			rowWrap.Background(design.ColorBrandAccentSoft())
			if cs.selectScrollToActive {
				rowWrap.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
				cs.selectScrollToActive = false
			}
		} else if rowHovered || active {
			rowWrap.Background(design.ColorWashHover())
		}
		rowWrap.Children(func() {
			rowBtn := ui.ButtonBase(c.Key("sel-opt-" + opt.ID)).
				Label("Option: " + opt.Label).
				Grow(1).Shrink(1).MinWidth(0).Height(26).
				Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
				KeepFocus().
				FocusRing(false).Cursor(ui.CursorPointer).
				OnClick(func() {
					a.saveCollectionCellValue(rowID, propCopy, opt.ID, false)
					closeSelectPop()
				})
			rowBtn.Children(func() {
				renderSemanticPill(c, opt.Label, opt.Color)
				if active {
					design.Icon(c, "check", 13, design.ColorBrandAccent())
				}
			})
			if canDelete {
				delBtn := ui.ButtonBase(c.Key("sel-opt-del-"+opt.ID)).
					Label("Delete option: "+opt.Label).
					Tooltip("Delete option from all records").
					Size(20, 20).Radius(5).Center().
					KeepFocus().FocusRing(false).Cursor(ui.CursorPointer).Shrink(0).
					OnClick(func() {
						a.deleteCollectionOptionWithUndo(propCopy, opts, opt, rowID, nil, curVal)
					})
				delCol := design.Alpha(design.ColorMutedForeground(), 0.0)
				if delBtn.Hovered() {
					delBtn.Background(design.ColorDestructiveSoft())
					delCol = design.ColorDestructive()
				} else if rowHovered || highlighted {
					delCol = design.ColorMutedForeground()
				}
				delBtn.Children(func() {
					design.Icon(c, "trash-2", 11, delCol)
				})
			}
		})
	}

	left, top, fitH, _ := placePopover(c, cs.selectCellRect, design.AlignStart, 244, 290, 380)
	ui.Overlay(c, func() {
		design.NewPopover("col-select-cell-pop").
			Padded().
			Width(244).
			Fit(fitH).
			OnClickOutside(closeSelectPop).
			Render(c, func(c *ui.Context) {
				navHandled := false
				ui.Column(c).FillWidth().Gap(5).Children(func() {
					// Top search / create input with ↑/↓ keyboard navigation and smart Enter
					var selIn ui.Element
					selFieldEl := design.NewField("sel-new-opt-in").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("sel-new-opt-in:input"), &cs.selectNewOpt).
								Label("Search or create option…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorForeground()).
								Placeholder("Search or create…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false)
							selIn = in
							if cs.selectNewOpt != "" {
								design.FieldClearButton(c, "sel-new-opt-clear", "Clear", func() {
									cs.selectNewOpt = ""
									cs.selectActiveIdx = 0
									in.Focus()
								})
							}
							if cs.selectFocus {
								in.Focus()
								cs.selectFocus = false
							}
							in.HandleInput(func(ev ui.InputEvent) bool {
								if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
									delta := 1
									if ev.Mods&ui.Shift != 0 {
										delta = -1
									}
									if a.stepCollectionTableCellFromPopover(db.ID, rowID, propCopy.ID, delta) {
										return true
									}
								}
								return false
							})
							if totalItems > 0 && in.Shortcut(0, ui.KeyDown) {
								cs.selectActiveIdx = (cs.selectActiveIdx + 1) % totalItems
								cs.selectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if totalItems > 0 && in.Shortcut(0, ui.KeyUp) {
								cs.selectActiveIdx = (cs.selectActiveIdx - 1 + totalItems) % totalItems
								cs.selectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if in.Submitted() {
								navHandled = true
								selectHighlightedOrCreate()
							}
						})
					design.AttachFieldFocus(selFieldEl, selIn)

					if !navHandled && totalItems > 0 {
						if c.Shortcut(0, ui.KeyDown) {
							cs.selectActiveIdx = (cs.selectActiveIdx + 1) % totalItems
							cs.selectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyUp) {
							cs.selectActiveIdx = (cs.selectActiveIdx - 1 + totalItems) % totalItems
							cs.selectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyEnter) {
							selectHighlightedOrCreate()
						}
					}

					design.Separator(c)

					listScroll := ui.Scroll(c).Key("sel-opt-scroll").FillWidth().MaxHeight(max(120, fitH-100))
					design.ApplyScrollbar(listScroll, 4)
					listScroll.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							if propCopy.Type == "status" {
								flatIdx := 0
								for _, grp := range groupedBlocks {
									ui.Text(c, grp.label).
										Font(theme.UIFamily()).
										FontSize(10.5).
										FontWeight(600).
										TextColor(design.ColorMutedForeground()).
										Padding(2, 6, 0, 6)
									for _, o := range grp.opts {
										renderOptRow(c, flatIdx, o)
										flatIdx++
									}
								}
							} else {
								for idx, o := range orderedFiltered {
									renderOptRow(c, idx, o)
								}
							}

							if len(orderedFiltered) == 0 && queryTrim == "" {
								design.MutedLabel(c, "Type to create an option…")
							}

							if showCreateRow {
								createIdx := len(orderedFiltered)
								createHighlighted := cs.selectActiveIdx == createIdx
								createBtn := ui.ButtonBase(c.Key("sel-create-opt")).
									Label("Create option: "+queryTrim).
									FillWidth().Height(28).Padding(0, 6).Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
									KeepFocus().
									FocusRing(false).Cursor(ui.CursorPointer).
									OnClick(addAndSelectOption)
								if createHighlighted {
									createBtn.Background(design.ColorBrandAccentSoft())
									if cs.selectScrollToActive {
										createBtn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.selectScrollToActive = false
									}
								} else if createBtn.Hovered() {
									createBtn.Background(design.ColorWashHover())
								}
								createBtn.Children(func() {
									design.Icon(c, "plus", 12.5, design.ColorBrandAccent())
									ui.Text(c, fmt.Sprintf("Create %q", queryTrim)).
										Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
								})
							}
						})
					})

					if curVal != "" {
						design.Separator(c)
						design.GhostButton("sel-opt-clear").
							Size(design.ButtonXs).
							Label("Clear").
							OnClick(func() {
								a.saveCollectionCellValue(rowID, propCopy, "", false)
								closeSelectPop()
							}).
							Render(c).FillWidth()
					}
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Inline Multi-select Cell Popover (selected pills with × removal + ↑/↓ navigation + smart Enter + explicit Create!) ---

func (a *App) deleteCollectionOptionWithUndo(
	propCopy model.PropertyDefinition,
	allOpts []collectionPropDraftOption,
	targetOpt collectionPropDraftOption,
	curRowID string,
	curMultiIDs []string,
	curSelectVal string,
) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	nextOpts := make([]collectionPropDraftOption, 0, max(0, len(allOpts)-1))
	for _, o := range allOpts {
		if o.ID != targetOpt.ID {
			nextOpts = append(nextOpts, o)
		}
	}
	origCfg := propCopy.ConfigJSON
	nextCfg := encodePropertyConfig(nextOpts, parsePropertyRecordVisibility(propCopy.ConfigJSON), isOptionBasedPropType(propCopy.Type))
	ctx := context.Background()
	if _, err := ops.UpdateProperty(ctx, propCopy.ID, noteops.UpdatePropertyInput{
		ConfigJSON: &nextCfg,
	}); err != nil {
		a.ToastError("Failed to delete option", err.Error())
		return
	}

	type clearedRowSnapshot struct {
		noteID    string
		valueType string
		prevJSON  string
	}
	var (
		clearedRows []clearedRowSnapshot
		seenNoteID  = make(map[string]bool)
		clearFailed int
		clearErr    error
	)
	snap := a.st.Snapshot()
	for _, pv := range snap.PropertyValues {
		if pv.DeletedAt != nil || pv.PropertyID != propCopy.ID {
			continue
		}
		if propCopy.Type == "multi_select" {
			ids := decodeMultiSelectIDs(pv.ValueJSON)
			nextIDs := make([]string, 0, len(ids))
			matched := false
			for _, id := range ids {
				if id == targetOpt.ID {
					matched = true
					continue
				}
				nextIDs = append(nextIDs, id)
			}
			if !matched {
				continue
			}
			seenNoteID[pv.NoteID] = true
			vj := encodeMultiSelectJSON(nextIDs)
			if _, err := ops.SetNotePropertyValue(ctx, pv.NoteID, propCopy.ID, noteops.SetPropertyValueInput{
				ValueType: "multi_select",
				ValueJSON: &vj,
			}); err != nil {
				clearFailed++
				clearErr = err
				continue
			}
			vt := pv.ValueType
			if vt == "" {
				vt = "multi_select"
			}
			clearedRows = append(clearedRows, clearedRowSnapshot{
				noteID:    pv.NoteID,
				valueType: vt,
				prevJSON:  pv.ValueJSON,
			})
		} else {
			val, _ := decodeCellRawValue(propCopy.Type, pv.ValueJSON)
			if val != targetOpt.ID && val != targetOpt.Label {
				continue
			}
			seenNoteID[pv.NoteID] = true
			emptyVJ := encodeCellValueJSON(propCopy.Type, "", false)
			if _, err := ops.SetNotePropertyValue(ctx, pv.NoteID, propCopy.ID, noteops.SetPropertyValueInput{
				ValueType: propCopy.Type,
				ValueJSON: &emptyVJ,
			}); err != nil {
				clearFailed++
				clearErr = err
				continue
			}
			vt := pv.ValueType
			if vt == "" {
				vt = propCopy.Type
			}
			clearedRows = append(clearedRows, clearedRowSnapshot{
				noteID:    pv.NoteID,
				valueType: vt,
				prevJSON:  pv.ValueJSON,
			})
		}
	}

	hadInTpl := false
	_, isTplCur := parseTemplateEditRowKey(curRowID)
	if curRowID != "" && isTplCur {
		if propCopy.Type == "multi_select" {
			nextIDs := make([]string, 0, len(curMultiIDs))
			for _, id := range curMultiIDs {
				if id == targetOpt.ID {
					hadInTpl = true
					continue
				}
				nextIDs = append(nextIDs, id)
			}
			if hadInTpl {
				a.saveMultiSelectCellValue(curRowID, propCopy, nextIDs)
			}
		} else if curSelectVal == targetOpt.ID || curSelectVal == targetOpt.Label {
			hadInTpl = true
			a.saveCollectionCellValue(curRowID, propCopy, "", false)
		}
	} else if curRowID != "" && !seenNoteID[curRowID] {
		if propCopy.Type == "multi_select" {
			nextIDs := make([]string, 0, len(curMultiIDs))
			matched := false
			for _, id := range curMultiIDs {
				if id == targetOpt.ID {
					matched = true
					continue
				}
				nextIDs = append(nextIDs, id)
			}
			if matched {
				vj := encodeMultiSelectJSON(nextIDs)
				if _, err := ops.SetNotePropertyValue(ctx, curRowID, propCopy.ID, noteops.SetPropertyValueInput{
					ValueType: "multi_select",
					ValueJSON: &vj,
				}); err != nil {
					clearFailed++
					clearErr = err
				} else {
					clearedRows = append(clearedRows, clearedRowSnapshot{
						noteID:    curRowID,
						valueType: "multi_select",
						prevJSON:  encodeMultiSelectJSON(curMultiIDs),
					})
				}
			}
		} else if curSelectVal == targetOpt.ID || curSelectVal == targetOpt.Label {
			emptyVJ := encodeCellValueJSON(propCopy.Type, "", false)
			if _, err := ops.SetNotePropertyValue(ctx, curRowID, propCopy.ID, noteops.SetPropertyValueInput{
				ValueType: propCopy.Type,
				ValueJSON: &emptyVJ,
			}); err != nil {
				clearFailed++
				clearErr = err
			} else {
				clearedRows = append(clearedRows, clearedRowSnapshot{
					noteID:    curRowID,
					valueType: propCopy.Type,
					prevJSON:  encodeCellValueJSON(propCopy.Type, curSelectVal, false),
				})
			}
		}
	}

	_ = a.st.Refresh(ctx)
	if clearFailed > 0 {
		a.ToastError(fmt.Sprintf("Failed to clear %q on %d records", targetOpt.Label, clearFailed), clearErr.Error())
	}
	prevMulti := append([]string(nil), curMultiIDs...)
	prevSel := curSelectVal
	rowsToRestore := append([]clearedRowSnapshot(nil), clearedRows...)
	a.ToastUndo("Deleted "+targetOpt.Label, func() {
		uCtx := context.Background()
		restoreCfg := json.RawMessage(origCfg)
		if _, uErr := ops.UpdateProperty(uCtx, propCopy.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &restoreCfg,
		}); uErr != nil {
			a.ToastError("Failed to restore option", uErr.Error())
			return
		}
		restoreFailed := 0
		var lastRestoreErr error
		for _, r := range rowsToRestore {
			prevVJ := r.prevJSON
			if _, rErr := ops.SetNotePropertyValue(uCtx, r.noteID, propCopy.ID, noteops.SetPropertyValueInput{
				ValueType: r.valueType,
				ValueJSON: &prevVJ,
			}); rErr != nil {
				restoreFailed++
				lastRestoreErr = rErr
			}
		}
		if hadInTpl && curRowID != "" {
			if propCopy.Type == "multi_select" {
				a.saveMultiSelectCellValue(curRowID, propCopy, prevMulti)
			} else {
				a.saveCollectionCellValue(curRowID, propCopy, prevSel, false)
			}
		}
		_ = a.st.Refresh(uCtx)
		a.st.Invalidate()
		if restoreFailed > 0 {
			a.ToastError(fmt.Sprintf("Restored option; failed on %d records", restoreFailed), lastRestoreErr.Error())
		}
	})
}

// renderCollectionGlobalTagsPopover renders the anchored global #tag picker popover
// for the Collection system "Tags" column (__tags__), directly reading/writing the record's
// workspace-wide #tags without duplicating them into Collection-local multi_select options.
func (a *App) renderCollectionGlobalTagsPopover(
	c *ui.Context,
	db model.Database,
) {
	cs := a.colState()
	rowID := cs.multiSelectRow
	if rowID == "" {
		return
	}

	var snap state.WorkspaceSnapshot
	if a.hasFrameSnap {
		snap = a.frameSnap
	} else if a.st != nil {
		snap = a.st.Snapshot()
	}

	var rowTags []string
	if sum, ok := a.st.FindNote(rowID); ok {
		rowTags = sum.Tags
	} else {
		for i := range snap.Notes {
			if snap.Notes[i].ID == rowID {
				rowTags = snap.Notes[i].Tags
				break
			}
		}
	}

	selectedSet := make(map[string]bool, len(rowTags))
	for _, t := range rowTags {
		clean := strings.TrimSpace(strings.TrimLeft(t, "#"))
		if clean != "" {
			selectedSet[strings.ToLower(clean)] = true
		}
	}

	closeTagsPop := func() {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		cs.multiSelectDBID = ""
		cs.multiSelectQuery = ""
		cs.multiSelectLastQuery = ""
		cs.multiSelectActiveIdx = 0
		cs.multiSelectFocus = false
		cs.multiSelectScrollToActive = false
	}

	toggleTag := func(tagName string) {
		clean := strings.TrimSpace(strings.TrimLeft(tagName, "#"))
		if clean == "" {
			return
		}
		cs.multiSelectFocus = true
		if selectedSet[strings.ToLower(clean)] {
			a.removeNoteTagQuiet(rowID, clean)
		} else {
			a.addNoteTags(rowID, clean)
		}
	}

	queryTrim := strings.TrimSpace(strings.TrimLeft(cs.multiSelectQuery, "#"))
	queryLower := strings.ToLower(queryTrim)
	createTokens := parseTagInputTokens(cs.multiSelectQuery)

	var filteredTags []noteops.TagInfo
	existingTagLower := make(map[string]bool, len(snap.Tags))
	for _, ti := range snap.Tags {
		clean := strings.TrimSpace(strings.TrimLeft(ti.Label, "#"))
		if clean == "" {
			continue
		}
		lower := strings.ToLower(clean)
		if ti.Count <= 0 && !selectedSet[lower] {
			continue
		}
		existingTagLower[lower] = true
		if queryLower == "" || strings.Contains(lower, queryLower) {
			filteredTags = append(filteredTags, noteops.TagInfo{ID: ti.ID, Label: clean, Count: ti.Count, Color: ti.Color})
		}
	}

	var newCreateTokens []string
	for _, tok := range createTokens {
		if !existingTagLower[strings.ToLower(tok)] {
			newCreateTokens = append(newCreateTokens, tok)
		}
	}

	createAndAttach := func() {
		if len(createTokens) == 0 {
			return
		}
		if a.addNoteTags(rowID, createTokens...) {
			cs.multiSelectQuery = ""
			cs.multiSelectLastQuery = ""
			cs.multiSelectActiveIdx = 0
		}
		cs.multiSelectFocus = true
		a.st.Invalidate()
	}

	showCreateRow := len(newCreateTokens) > 0
	totalItems := len(filteredTags)
	if showCreateRow {
		totalItems++
	}
	if cs.multiSelectQuery != cs.multiSelectLastQuery {
		cs.multiSelectLastQuery = cs.multiSelectQuery
		cs.multiSelectActiveIdx = 0
		cs.multiSelectScrollToActive = true
	}
	if totalItems == 0 {
		cs.multiSelectActiveIdx = -1
	} else if cs.multiSelectActiveIdx < 0 {
		cs.multiSelectActiveIdx = 0
	} else if cs.multiSelectActiveIdx >= totalItems {
		cs.multiSelectActiveIdx = totalItems - 1
	}

	submitHighlightedOrCreate := func() {
		if cs.multiSelectActiveIdx >= 0 && cs.multiSelectActiveIdx < len(filteredTags) {
			toggleTag(filteredTags[cs.multiSelectActiveIdx].Label)
			if queryTrim != "" {
				cs.multiSelectQuery = ""
				cs.multiSelectLastQuery = ""
				cs.multiSelectActiveIdx = 0
			}
			cs.multiSelectFocus = true
			a.st.Invalidate()
			return
		}
		if showCreateRow && (cs.multiSelectActiveIdx == len(filteredTags) || len(filteredTags) == 0) {
			createAndAttach()
		}
	}

	left, top, fitH, _ := placePopover(c, cs.multiSelectRect, design.AlignStart, 268, 290, 380)
	ui.Overlay(c, func() {
		design.NewPopover("col-tags-cell-pop").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(closeTagsPop).
			Render(c, func(c *ui.Context) {
				navHandled := false
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// Top area: currently attached global #tag pills with × detach button
					if len(rowTags) > 0 {
						ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
							for _, raw := range rowTags {
								tagName := strings.TrimSpace(strings.TrimLeft(raw, "#"))
								if tagName == "" {
									continue
								}
								bg, fg, _ := a.resolveTagColors(snap, tagName)
								ui.Row(c).Key("col-tag-sel-"+tagName).
									Padding(2, 4, 2, 7).
									Radius(design.RadiusPill).
									Background(bg).
									AlignItems(ui.Center).
									Gap(3).
									Shrink(0).
									Children(func() {
										ui.Text(c, "#"+tagName).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
										rmBtn := ui.ButtonBase(c.Key("col-tag-rm-"+tagName)).
											Label("Remove tag: #"+tagName).
											Tooltip("Remove #"+tagName+" from this record").
											Size(16, 16).
											Radius(design.RadiusPill).
											Center().
											KeepFocus().
											FocusRing(false).
											Cursor(ui.CursorPointer).
											Transition(design.WithMotion(c, design.TransitionColors())).
											OnClick(func() {
												cs.multiSelectFocus = true
												a.removeNoteTagQuiet(rowID, tagName)
											})
										if rmBtn.Hovered() {
											rmBtn.Background(design.ColorWashActive())
										}
										rmBtn.Children(func() {
											design.Icon(c, "x", 10, fg)
										})
									})
							}
						})
					}

					var tagSearchIn ui.Element
					tagFieldEl := design.NewField("col-tag-search-in").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("col-tag-search-in:input"), &cs.multiSelectQuery).
								Label("Search or create #tag…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Search or create #tag…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false)
							tagSearchIn = in
							if cs.multiSelectQuery != "" {
								design.FieldClearButton(c, "col-tag-search-clear", "Clear", func() {
									cs.multiSelectQuery = ""
									cs.multiSelectActiveIdx = 0
									in.Focus()
								})
							}
							if cs.multiSelectFocus {
								in.Focus()
								cs.multiSelectFocus = false
							}
							in.HandleInput(func(ev ui.InputEvent) bool {
								if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
									delta := 1
									if ev.Mods&ui.Shift != 0 {
										delta = -1
									}
									if a.stepCollectionTableCellFromPopover(db.ID, rowID, viewSysPropTags, delta) {
										return true
									}
								}
								return false
							})
							if totalItems > 0 && in.Shortcut(0, ui.KeyDown) {
								cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx + 1) % totalItems
								cs.multiSelectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if totalItems > 0 && in.Shortcut(0, ui.KeyUp) {
								cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx - 1 + totalItems) % totalItems
								cs.multiSelectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if in.Submitted() {
								navHandled = true
								submitHighlightedOrCreate()
							}
						})
					design.AttachFieldFocus(tagFieldEl, tagSearchIn)

					if !navHandled && totalItems > 0 {
						if c.Shortcut(0, ui.KeyDown) {
							cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx + 1) % totalItems
							cs.multiSelectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyUp) {
							cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx - 1 + totalItems) % totalItems
							cs.multiSelectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyEnter) {
							submitHighlightedOrCreate()
						}
					}

					design.Separator(c)

					listScroll := ui.Scroll(c).Key("col-tag-opt-scroll").FillWidth().MaxHeight(max(120, fitH-110))
					design.ApplyScrollbar(listScroll, 4)
					listScroll.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							if len(filteredTags) == 0 && queryTrim == "" {
								design.MutedLabel(c, "Type a tag name and press Enter to add.")
							}
							for idx, ti := range filteredTags {
								tag := ti
								active := selectedSet[strings.ToLower(tag.Label)]
								highlighted := idx == cs.multiSelectActiveIdx
								rowBtn := ui.ButtonBase(c.Key("col-tag-opt-"+tag.Label)).
									Label("Toggle tag: #"+tag.Label).
									FillWidth().Height(28).Padding(0, 8, 0, 6).
									Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
									KeepFocus().
									FocusRing(false).Cursor(ui.CursorPointer).
									Transition(design.WithMotion(c, design.TransitionColors())).
									OnClick(func() {
										toggleTag(tag.Label)
									})
								if highlighted {
									rowBtn.Background(design.ColorBrandAccentSoft())
									if cs.multiSelectScrollToActive {
										rowBtn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.multiSelectScrollToActive = false
									}
								} else if rowBtn.Hovered() || active {
									rowBtn.Background(design.ColorWashHover())
								}
								rowBtn.Children(func() {
									a.renderCollectionGlobalTagPill(c, snap, tag.Label)
									ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
										if tag.Count > 0 {
											ui.Text(c, fmt.Sprintf("%d", tag.Count)).
												Font(theme.UIFamily()).
												FontSize(11).
												TextColor(design.ColorMutedForeground()).
												SingleLine()
										}
										if active {
											design.Icon(c, "check", 13, design.ColorBrandAccent())
										}
									})
								})
							}
							if showCreateRow {
								createIdx := len(filteredTags)
								highlighted := createIdx == cs.multiSelectActiveIdx
								createBtn := ui.ButtonBase(c.Key("col-tag-create")).
									Label("Create tag: #"+strings.Join(newCreateTokens, " #")).
									FillWidth().Height(28).Padding(0, 8).
									Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
									KeepFocus().
									FocusRing(false).Cursor(ui.CursorPointer).
									Transition(design.WithMotion(c, design.TransitionColors())).
									OnClick(func() {
										createAndAttach()
									})
								if highlighted {
									createBtn.Background(design.ColorBrandAccentSoft())
									if cs.multiSelectScrollToActive {
										createBtn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.multiSelectScrollToActive = false
									}
								} else if createBtn.Hovered() {
									createBtn.Background(design.ColorWashHover())
								}
								createBtn.Children(func() {
									design.Icon(c, "plus", 12, design.ColorBrandAccent())
									ui.Text(c, "Create ").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
									for _, tok := range newCreateTokens {
										a.renderCollectionGlobalTagPill(c, snap, tok)
									}
								})
							}
						})
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderMultiSelectCellPopover(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
	lookup cellLookup,
	targetBlock string,
) {
	cs := a.colState()
	if cs.multiSelectRow == "" || cs.multiSelectProp == "" || cs.multiSelectBlockID != targetBlock {
		return
	}
	if cs.multiSelectDBID != "" && cs.multiSelectDBID != db.ID {
		return
	}
	if cs.multiSelectProp == viewSysPropTags {
		a.renderCollectionGlobalTagsPopover(c, db)
		return
	}
	var prop *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.multiSelectProp {
			prop = &props[i]
			break
		}
	}
	if prop == nil || prop.Type != "multi_select" {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		cs.multiSelectDBID = ""
		return
	}

	rowID := cs.multiSelectRow
	propCopy := *prop
	opts := lookup.optionsFor(propCopy)
	selDV, _ := lookup.get(rowID, propCopy.ID, propCopy.Type)
	selectedIDs := selDV.MultiIDs
	selectedSet := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		selectedSet[id] = true
	}

	closeMultiSelectPop := func() {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		cs.multiSelectDBID = ""
		cs.multiSelectQuery = ""
		cs.multiSelectLastQuery = ""
		cs.multiSelectActiveIdx = 0
		cs.multiSelectFocus = false
		cs.multiSelectScrollToActive = false
	}

	removeOption := func(targetID string) {
		next := make([]string, 0, len(selectedIDs))
		for _, id := range selectedIDs {
			if id != targetID {
				next = append(next, id)
			}
		}
		cs.multiSelectFocus = true
		a.saveMultiSelectCellValue(rowID, propCopy, next)
	}

	toggleOption := func(targetID string) {
		if selectedSet[targetID] {
			removeOption(targetID)
			return
		}
		cs.multiSelectFocus = true
		next := append(append([]string(nil), selectedIDs...), targetID)
		a.saveMultiSelectCellValue(rowID, propCopy, next)
	}

	createOptionAndSelect := func() {
		q := strings.TrimSpace(cs.multiSelectQuery)
		if q == "" {
			return
		}
		for _, o := range opts {
			if strings.EqualFold(strings.TrimSpace(o.Label), q) {
				if !selectedSet[o.ID] {
					next := append(append([]string(nil), selectedIDs...), o.ID)
					a.saveMultiSelectCellValue(rowID, propCopy, next)
				}
				cs.multiSelectQuery = ""
				cs.multiSelectLastQuery = ""
				cs.multiSelectActiveIdx = 0
				cs.multiSelectFocus = true
				a.st.Invalidate()
				return
			}
		}
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		newOpt := collectionPropDraftOption{
			ID:    newOptionID(),
			Label: q,
			Color: collectionSemanticPalette[len(opts)%len(collectionSemanticPalette)],
		}
		updatedOpts := append(opts, newOpt)
		cfg := encodePropertyConfig(updatedOpts, parsePropertyRecordVisibility(propCopy.ConfigJSON), true)
		if _, err := ops.UpdateProperty(context.Background(), propCopy.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &cfg,
		}); err != nil {
			a.ToastError("Failed to add option", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
		next := append(append([]string(nil), selectedIDs...), newOpt.ID)
		a.saveMultiSelectCellValue(rowID, propCopy, next)
		cs.multiSelectQuery = ""
		cs.multiSelectLastQuery = ""
		cs.multiSelectActiveIdx = 0
		cs.multiSelectFocus = true
	}

	queryTrim := strings.TrimSpace(cs.multiSelectQuery)
	queryLower := strings.ToLower(queryTrim)
	var filteredOpts []collectionPropDraftOption
	exactMatchExists := false
	for _, o := range opts {
		if strings.EqualFold(strings.TrimSpace(o.Label), queryTrim) {
			exactMatchExists = true
		}
		if queryLower == "" || strings.Contains(strings.ToLower(o.Label), queryLower) {
			filteredOpts = append(filteredOpts, o)
		}
	}

	showCreateRow := queryTrim != "" && !exactMatchExists
	totalItems := len(filteredOpts)
	if showCreateRow {
		totalItems++
	}
	if cs.multiSelectQuery != cs.multiSelectLastQuery {
		cs.multiSelectLastQuery = cs.multiSelectQuery
		cs.multiSelectActiveIdx = 0
		cs.multiSelectScrollToActive = true
	}
	if totalItems == 0 {
		cs.multiSelectActiveIdx = -1
	} else if cs.multiSelectActiveIdx < 0 {
		cs.multiSelectActiveIdx = 0
	} else if cs.multiSelectActiveIdx >= totalItems {
		cs.multiSelectActiveIdx = totalItems - 1
	}

	submitHighlightedOrCreate := func() {
		if cs.multiSelectActiveIdx >= 0 && cs.multiSelectActiveIdx < len(filteredOpts) {
			opt := filteredOpts[cs.multiSelectActiveIdx]
			toggleOption(opt.ID)
			if queryTrim != "" {
				cs.multiSelectQuery = ""
				cs.multiSelectLastQuery = ""
				cs.multiSelectActiveIdx = 0
			}
			cs.multiSelectFocus = true
			a.st.Invalidate()
			return
		}
		if showCreateRow && (cs.multiSelectActiveIdx == len(filteredOpts) || len(filteredOpts) == 0) {
			createOptionAndSelect()
		}
	}

	left, top, fitH, _ := placePopover(c, cs.multiSelectRect, design.AlignStart, 268, 290, 380)
	ui.Overlay(c, func() {
		design.NewPopover("col-multiselect-cell-pop").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(closeMultiSelectPop).
			Render(c, func(c *ui.Context) {
				navHandled := false
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// Top area: currently selected pills with × remove button + search/create input
					if len(selectedIDs) > 0 {
						ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
							for _, sid := range selectedIDs {
								id := sid
								lbl, colName := resolveSelectOptionDisplay(opts, id)
								if lbl == "" {
									continue
								}
								bg, fg, dot := design.SemanticTagColors(colName)
								ui.Row(c).Key("ms-sel-pill-"+id).
									Padding(2, 4, 2, 8).
									Radius(design.RadiusPill).
									Background(bg).
									AlignItems(ui.Center).
									Gap(4).
									Shrink(0).
									Children(func() {
										ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
										ui.Text(c, lbl).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
										rmBtn := ui.ButtonBase(c.Key("ms-rm-"+id)).
											Label("Remove option: "+lbl).
											Tooltip("Remove "+lbl).
											Size(16, 16).
											Radius(design.RadiusPill).
											Center().
											KeepFocus().
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												removeOption(id)
											})
										if rmBtn.Hovered() {
											rmBtn.Background(design.ColorWashActive())
										}
										rmBtn.Children(func() {
											design.Icon(c, "x", 10, fg)
										})
									})
							}
						})
					}

					var msSearchIn ui.Element
					msFieldEl := design.NewField("ms-search-in").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("ms-search-in:input"), &cs.multiSelectQuery).
								Label("Search or create option…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Search or create option…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false)
							msSearchIn = in
							if cs.multiSelectQuery != "" {
								design.FieldClearButton(c, "ms-search-clear", "Clear", func() {
									cs.multiSelectQuery = ""
									cs.multiSelectActiveIdx = 0
									in.Focus()
								})
							}
							if cs.multiSelectFocus {
								in.Focus()
								cs.multiSelectFocus = false
							}
							in.HandleInput(func(ev ui.InputEvent) bool {
								if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
									delta := 1
									if ev.Mods&ui.Shift != 0 {
										delta = -1
									}
									if a.stepCollectionTableCellFromPopover(db.ID, rowID, propCopy.ID, delta) {
										return true
									}
								}
								return false
							})
							if totalItems > 0 && in.Shortcut(0, ui.KeyDown) {
								cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx + 1) % totalItems
								cs.multiSelectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if totalItems > 0 && in.Shortcut(0, ui.KeyUp) {
								cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx - 1 + totalItems) % totalItems
								cs.multiSelectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if in.Submitted() {
								navHandled = true
								submitHighlightedOrCreate()
							}
						})
					design.AttachFieldFocus(msFieldEl, msSearchIn)

					if !navHandled && totalItems > 0 {
						if c.Shortcut(0, ui.KeyDown) {
							cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx + 1) % totalItems
							cs.multiSelectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyUp) {
							cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx - 1 + totalItems) % totalItems
							cs.multiSelectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyEnter) {
							submitHighlightedOrCreate()
						}
					}

					design.Separator(c)

					// Scrollable filtered option list with keyboard highlight & scroll-into-view
					listScroll := ui.Scroll(c).Key("ms-opt-scroll").FillWidth().MaxHeight(max(120, fitH-110))
					design.ApplyScrollbar(listScroll, 4)
					listScroll.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							if len(filteredOpts) == 0 && queryTrim == "" {
								design.MutedLabel(c, "Type an option name and press Enter to create.")
							}
							for idx, o := range filteredOpts {
								opt := o
								active := selectedSet[opt.ID]
								highlighted := idx == cs.multiSelectActiveIdx
								rowWrap := ui.Row(c).Key("ms-opt-row-"+opt.ID).
									FillWidth().Height(28).Padding(0, 4, 0, 6).Gap(4).
									Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									AlignItems(ui.Center)
								rowHovered := rowWrap.Hovered()
								if highlighted {
									rowWrap.Background(design.ColorBrandAccentSoft())
									if cs.multiSelectScrollToActive {
										rowWrap.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.multiSelectScrollToActive = false
									}
								} else if rowHovered || active {
									rowWrap.Background(design.ColorWashHover())
								}
								rowWrap.Children(func() {
									rowBtn := ui.ButtonBase(c.Key("ms-opt-" + opt.ID)).
										Label("Toggle option: " + opt.Label).
										Grow(1).Shrink(1).MinWidth(0).Height(26).
										Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
										KeepFocus().
										FocusRing(false).Cursor(ui.CursorPointer).
										OnClick(func() {
											toggleOption(opt.ID)
										})
									rowBtn.Children(func() {
										renderSemanticPill(c, opt.Label, opt.Color)
										if active {
											design.Icon(c, "check", 13, design.ColorBrandAccent())
										}
									})
									delBtn := ui.ButtonBase(c.Key("ms-opt-del-"+opt.ID)).
										Label("Delete option: "+opt.Label).
										Tooltip("Delete option from all records").
										Size(20, 20).Radius(5).Center().
										KeepFocus().FocusRing(false).Cursor(ui.CursorPointer).Shrink(0).
										OnClick(func() {
											a.deleteCollectionOptionWithUndo(propCopy, opts, opt, rowID, selectedIDs, "")
										})
									delCol := design.Alpha(design.ColorMutedForeground(), 0.0)
									if delBtn.Hovered() {
										delBtn.Background(design.ColorDestructiveSoft())
										delCol = design.ColorDestructive()
									} else if rowHovered || highlighted {
										delCol = design.ColorMutedForeground()
									}
									delBtn.Children(func() {
										design.Icon(c, "trash-2", 11, delCol)
									})
								})
							}

							if showCreateRow {
								createIdx := len(filteredOpts)
								createHighlighted := cs.multiSelectActiveIdx == createIdx
								createBtn := ui.ButtonBase(c.Key("ms-create-opt")).
									Label("Create option: "+queryTrim).
									FillWidth().Height(28).Padding(0, 6).Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
									KeepFocus().
									FocusRing(false).Cursor(ui.CursorPointer).
									OnClick(createOptionAndSelect)
								if createHighlighted {
									createBtn.Background(design.ColorBrandAccentSoft())
									if cs.multiSelectScrollToActive {
										createBtn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.multiSelectScrollToActive = false
									}
								} else if createBtn.Hovered() {
									createBtn.Background(design.ColorWashHover())
								}
								createBtn.Children(func() {
									design.Icon(c, "plus", 12.5, design.ColorBrandAccent())
									ui.Text(c, fmt.Sprintf("Create %q", queryTrim)).
										Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
								})
							}
						})
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Visual Calendar Date Picker Popover (Collection cells, Record details, Template defaults, Date filters) ---

func parseISODate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t, true
		}
	}
	for _, layout := range []string{"Jan 2, 2006", "January 2, 2006", "2006/01/02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func isDynamicTodayTemplateVal(v string) bool {
	trimmed := strings.TrimSpace(v)
	return strings.EqualFold(trimmed, "@Today") || trimmed == "{{date}}"
}

func (a *App) openDatePickerPopover(kind, dbID, rowID, propOrRuleID, viewID, currentVal string, anchor ui.Rect) {
	cs := a.colState()
	wasSame := cs.datePickerOpen &&
		cs.datePickerKind == kind &&
		cs.datePickerDBID == dbID &&
		cs.datePickerRowID == rowID &&
		cs.datePickerPropID == propOrRuleID &&
		cs.datePickerViewID == viewID
	if kind == "cell" {
		a.closeCollectionPopovers()
	} else {
		cs.datePickerOpen = false
	}
	if wasSame {
		a.st.Invalidate()
		return
	}
	cs.datePickerOpen = true
	cs.datePickerKind = kind
	cs.datePickerDBID = dbID
	cs.datePickerRowID = rowID
	cs.datePickerPropID = propOrRuleID
	cs.datePickerViewID = viewID
	cs.datePickerRect = anchor
	if isDynamicTodayTemplateVal(currentVal) {
		now := a.templateNow()
		cs.datePickerYear = now.Year()
		cs.datePickerMonth = now.Month()
		cs.datePickerSelected = "@Today"
		cs.datePickerDraft = "@Today"
	} else if t, ok := parseISODate(currentVal); ok {
		cs.datePickerYear = t.Year()
		cs.datePickerMonth = t.Month()
		cs.datePickerSelected = t.Format("2006-01-02")
		cs.datePickerDraft = cs.datePickerSelected
	} else {
		now := a.templateNow()
		cs.datePickerYear = now.Year()
		cs.datePickerMonth = now.Month()
		cs.datePickerSelected = ""
		cs.datePickerDraft = ""
	}
	cs.datePickerFocusInput = true
	a.st.Invalidate()
}

func (a *App) renderDatePickerPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.datePickerOpen || cs.datePickerBlockID != targetBlock {
		return
	}
	if cs.datePickerDBID != "" && cs.datePickerDBID != db.ID {
		return
	}
	if cs.datePickerYear <= 0 || cs.datePickerMonth < time.January || cs.datePickerMonth > time.December {
		now := time.Now()
		cs.datePickerYear = now.Year()
		cs.datePickerMonth = now.Month()
	}

	kind := cs.datePickerKind
	rowID := cs.datePickerRowID
	propOrRuleID := cs.datePickerPropID

	closeDP := func() {
		cs.datePickerOpen = false
		cs.datePickerDBID = ""
		cs.datePickerKind = ""
		cs.datePickerRowID = ""
		cs.datePickerPropID = ""
		cs.datePickerViewID = ""
		cs.datePickerDraft = ""
		cs.datePickerFocusInput = false
		a.st.Invalidate()
	}

	commitDate := func(iso string) {
		val := strings.TrimSpace(iso)
		if kind == "filter" {
			next := parseViewFilterConfig(activeView.FilterJSON)
			for i := range next.Rules {
				if next.Rules[i].ID == propOrRuleID {
					next.Rules[i].Value = val
					cs.filterDrafts[activeView.ID+":"+propOrRuleID] = val
					break
				}
			}
			a.saveViewFilterConfig(db, activeView, next)
			closeDP()
			return
		}
		var targetProp *model.PropertyDefinition
		for i := range props {
			if props[i].ID == propOrRuleID {
				targetProp = &props[i]
				break
			}
		}
		if targetProp != nil {
			a.saveCollectionCellValue(rowID, *targetProp, val, false)
		}
		closeDP()
	}

	_, isTplRow := parseTemplateEditRowKey(rowID)
	nowForPicker := time.Now()
	if isTplRow {
		nowForPicker = a.templateNow()
	}
	todayISO := nowForPicker.Format("2006-01-02")
	year := cs.datePickerYear
	month := cs.datePickerMonth
	firstOfMonth := time.Date(year, month, 1, 0, 0, 0, 0, time.Local)
	startOffset := int(firstOfMonth.Weekday())
	daysInMonth := time.Date(year, month+1, 0, 0, 0, 0, 0, time.Local).Day()
	numWeeks := (startOffset + daysInMonth + 6) / 7
	if numWeeks < 5 {
		numWeeks = 5
	}
	gridStart := firstOfMonth.AddDate(0, 0, -startOffset)

	anchor := cs.datePickerRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 420, Y: 200, W: 140, H: 28}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 268, 384, 420)

	ui.Overlay(c, func() {
		design.NewPopover("col-date-picker-popover").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(closeDP).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					// 0. Dynamic "@Today" option when editing a Collection template's Date property
					if isTplRow {
						dynActive := isDynamicTodayTemplateVal(cs.datePickerDraft) || isDynamicTodayTemplateVal(cs.datePickerSelected)
						dynBtn := ui.ButtonBase(c.Key("dp-tpl-dynamic-today")).
							Label("@Today").
							Tooltip("Automatically fill the creation date when using this template").
							FillWidth().
							Height(28).
							Padding(0, 10).
							Radius(design.SurfaceRadiusControl()).
							Row().Gap(6).AlignItems(ui.Center).Justify(ui.SpaceBetween).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								commitDate("@Today")
							})
						dynFg := design.ColorBrandAccent()
						dynSubFg := design.ColorMutedForeground()
						if dynActive {
							dynBtn.Background(design.ColorBrandAccent())
							dynFg = design.ColorBrandAccentForeground()
							dynSubFg = dynFg
						} else if dynBtn.Hovered() {
							dynBtn.Background(design.ColorBrandAccentSoft()).Border(0.5, design.ColorBrandAccent())
						} else {
							dynBtn.Background(design.ColorBrandAccentSoft()).Border(0.5, design.ColorBorder())
						}
						dynBtn.Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								design.Icon(c, "calendar", 12, dynFg)
								ui.Text(c, "@Today").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(600).
									TextColor(dynFg)
							})
							ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Date when created").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(10.5).
									TextColor(dynSubFg)
								ui.Text(c, "· "+formatDisplayDate(todayISO)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(10.5).
									TextColor(dynSubFg)
								if dynActive {
									design.Icon(c, "check", 12, dynFg)
								}
							})
						})
					}

					// 1. Compact synced date text input so power users can type/paste YYYY-MM-DD directly
					draftTrim := strings.TrimSpace(cs.datePickerDraft)
					draftValid := draftTrim == "" || (isTplRow && isDynamicTodayTemplateVal(draftTrim))
					if !draftValid {
						_, draftValid = parseISODate(draftTrim)
					}
					draftInvalid := !draftValid
					var dpIn ui.Element
					dpFieldEl := design.NewField("dp-text-input").
						Size(design.FieldSm).
						LeadingIcon("calendar").
						Invalid(draftInvalid).
						Render(c, func(c *ui.Context) {
							prevDraft := cs.datePickerDraft
							in := ui.TextInputBase(c.Key("dp-text-input:input"), &cs.datePickerDraft).
								Label("Date input").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.MonoFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorForeground()).
								Placeholder("e.g. " + formatDisplayDate(todayISO)).
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnTextKey(func(k ui.TextKey) bool {
									if kind == "cell" && k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
										cs.datePickerDraft = k.Text()
										trimmed := strings.TrimSpace(cs.datePickerDraft)
										var commitVal string
										canCommit := false
										if trimmed == "" {
											commitVal = ""
											canCommit = true
										} else if isTplRow && isDynamicTodayTemplateVal(trimmed) {
											commitVal = "@Today"
											canCommit = true
										} else if t, ok := parseISODate(trimmed); ok {
											commitVal = t.Format("2006-01-02")
											canCommit = true
										}
										if !canCommit {
											a.st.Invalidate()
											return true
										}
										for i := range props {
											if props[i].ID == propOrRuleID {
												a.saveCollectionCellValue(rowID, props[i], commitVal, false)
												break
											}
										}
										delta := 1
										if k.Mods&ui.Shift != 0 {
											delta = -1
										}
										if a.stepCollectionTableCellFromPopover(db.ID, rowID, propOrRuleID, delta) {
											return true
										}
										closeDP()
										return true
									}
									return false
								})
							dpIn = in
							if cs.datePickerFocusInput {
								in.Focus()
								cs.datePickerFocusInput = false
							}
							if cs.datePickerDraft != prevDraft {
								if t, ok := parseISODate(cs.datePickerDraft); ok {
									cs.datePickerYear = t.Year()
									cs.datePickerMonth = t.Month()
									cs.datePickerSelected = t.Format("2006-01-02")
								}
							}
							if in.Submitted() {
								trimmed := strings.TrimSpace(cs.datePickerDraft)
								if trimmed == "" {
									commitDate("")
								} else if isTplRow && isDynamicTodayTemplateVal(trimmed) {
									commitDate("@Today")
								} else if t, ok := parseISODate(trimmed); ok {
									commitDate(t.Format("2006-01-02"))
								}
							}
						})
					design.AttachFieldFocus(dpFieldEl, dpIn)
					// Reserved fixed-height slot prevents vertical layout jump when manual date text turns invalid.
					var dpErrHint string
					if curTrim := strings.TrimSpace(cs.datePickerDraft); curTrim != "" {
						curValid := isTplRow && isDynamicTodayTemplateVal(curTrim)
						if !curValid {
							_, curValid = parseISODate(curTrim)
						}
						if !curValid {
							dpErrHint = "Invalid date — e.g. " + todayISO
							if isTplRow {
								dpErrHint = "Invalid date — e.g. " + todayISO + " or @Today"
							}
						}
					}
					ui.Row(c).Key("dp-err-slot").FillWidth().Height(15).AlignItems(ui.Center).Shrink(0).Children(func() {
						if dpErrHint != "" {
							ui.Text(c, dpErrHint).
								Font(theme.UIFamily()).
								FontSize(10.5).
								TextColor(design.ColorDestructive()).
								SingleLine()
						}
					})

					// 2. Month navigation header (< Month YYYY >)
					ui.Row(c).FillWidth().Height(26).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						design.GhostButton("dp-prev-month").
							Size(design.ButtonXs).
							Width(24).Height(24).PaddingX(0).
							Icon("chevron-left").
							Tooltip("Previous month").
							OnClick(func() {
								prev := time.Date(cs.datePickerYear, cs.datePickerMonth, 1, 0, 0, 0, 0, time.Local).AddDate(0, -1, 0)
								cs.datePickerYear = prev.Year()
								cs.datePickerMonth = prev.Month()
								a.st.Invalidate()
							}).
							Render(c).
							Label("Previous month")

						ui.Text(c, fmt.Sprintf("%s %d", month.String(), year)).
							Font(theme.UIFamily()).
							FontSize(12.5).
							FontWeight(600).
							TextColor(design.ColorForeground()).
							SingleLine()

						design.GhostButton("dp-next-month").
							Size(design.ButtonXs).
							Width(24).Height(24).PaddingX(0).
							Icon("chevron-right").
							Tooltip("Next month").
							OnClick(func() {
								next := time.Date(cs.datePickerYear, cs.datePickerMonth, 1, 0, 0, 0, 0, time.Local).AddDate(0, 1, 0)
								cs.datePickerYear = next.Year()
								cs.datePickerMonth = next.Month()
								a.st.Invalidate()
							}).
							Render(c).
							Label("Next month")
					})

					// 3. 7-column weekday header (Su Mo Tu We Th Fr Sa)
					ui.Row(c).FillWidth().Height(20).AlignItems(ui.Center).Children(func() {
						for _, wd := range []string{"Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"} {
							ui.Box(c).Grow(1).Shrink(1).Basis(0).Center().Children(func() {
								ui.Text(c, wd).
									Font(theme.UIFamily()).
									FontSize(10.5).
									FontWeight(600).
									TextColor(design.ColorMutedForeground()).
									SingleLine()
							})
						}
					})

					// 4. Calendar day grid (highlights Today with subtle outline/tint & selected date with Brand Accent)
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for wk := 0; wk < numWeeks; wk++ {
							ui.Row(c).FillWidth().Gap(2).AlignItems(ui.Center).Children(func() {
								for col := 0; col < 7; col++ {
									day := gridStart.AddDate(0, 0, wk*7+col)
									iso := day.Format("2006-01-02")
									inMonth := day.Month() == month && day.Year() == year
									isToday := iso == todayISO
									isSelected := cs.datePickerSelected != "" && iso == cs.datePickerSelected

									dayBtn := ui.ButtonBase(c.Key("dp-day-" + iso)).
										Label("Date " + iso).
										Grow(1).Shrink(1).Basis(0).Height(28).
										Radius(design.RadiusPill).
										Center().
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											commitDate(iso)
										})
									fg := design.ColorForeground()
									weight := 400
									if !inMonth {
										fg = design.ColorPlaceholder()
									}
									if isSelected {
										dayBtn.Background(design.ColorBrandAccent())
										fg = design.ColorBrandAccentForeground()
										weight = 600
									} else if isToday {
										dayBtn.Background(design.ColorBrandAccentSoft()).Border(1, design.ColorBrandAccent())
										fg = design.ColorBrandAccent()
										weight = 600
									} else if dayBtn.Hovered() {
										dayBtn.Background(design.ColorWashHover())
									}
									dayBtn.Children(func() {
										ui.Text(c, strconv.Itoa(day.Day())).
											Font(theme.UIFamily()).
											FontSize(11.5).
											FontWeight(weight).
											TextColor(fg).
											SingleLine()
									})
								}
							})
						}
					})

					// 5. Footer quick actions: "Today" (or "Today (fixed date)" in template mode) + "Clear"
					design.Separator(c)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						todayLabel := "Today"
						if isTplRow {
							todayLabel = "Today (fixed date)"
						}
						todayBtn := ui.ButtonBase(c.Key("dp-today")).
							Label(todayLabel).
							Height(24).
							Padding(0, 10).
							Radius(design.RadiusPill).
							Background(design.ColorBrandAccentSoft()).
							Row().Center().
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								commitDate(todayISO)
							})
						if todayBtn.Hovered() {
							todayBtn.Background(design.ColorWashActive())
						}
						todayBtn.Children(func() {
							ui.Text(c, todayLabel).
								Font(theme.UIFamily()).
								FontSize(11).
								FontWeight(600).
								TextColor(design.ColorBrandAccent()).
								SingleLine()
						})

						design.GhostButton("dp-clear").
							Size(design.ButtonXs).
							Label("Clear").
							OnClick(func() {
								commitDate("")
							}).
							Render(c)
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Structured Universal Multi-Rule Filter Popover & Multi-Rule Sort Popover ---

func (a *App) renderCollectionFilterPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.filterOpen || cs.filterTargetBlock != targetBlock {
		return
	}
	cs.filterActiveDB = db
	cs.filterActiveView = activeView

	fields := buildCollectionFilterFields(props)
	cfg := parseViewFilterConfig(activeView.FilterJSON)

	addRuleForField := func(fm filterFieldMeta) {
		next := parseViewFilterConfig(activeView.FilterJSON)
		mergeCollectionFilterDrafts(cs.filterDrafts, activeView.ID, &next)
		op := defaultFilterOpForKind(fm.Kind)
		rule := viewFilterRule{
			ID:     newFilterRuleID(),
			PropID: fm.ID,
			Op:     op,
			Value:  "",
		}
		next.Rules = append(next.Rules, rule)
		if isOptionBasedPropType(fm.Kind) || fm.Kind == "tags" {
			cs.filterSubPickerRuleID = rule.ID
			cs.filterSubPickerKind = "opt"
		} else if !isUnaryFilterOp(op) {
			cs.filterFocusRuleID = rule.ID
			cs.filterSubPickerRuleID = ""
			cs.filterSubPickerKind = ""
		} else {
			cs.filterSubPickerRuleID = ""
			cs.filterSubPickerKind = ""
		}
		a.saveViewFilterConfig(db, activeView, next)
	}

	pickNextDefaultField := func() filterFieldMeta {
		used := make(map[string]bool, len(cfg.Rules))
		for _, r := range cfg.Rules {
			used[r.PropID] = true
		}
		for _, f := range fields {
			if !used[f.ID] {
				return f
			}
		}
		return fields[0]
	}

	anchor := cs.filterRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 720, Y: 108, W: 64, H: 26}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignEnd, 440, 280, 520)

	ui.Overlay(c, func() {
		design.NewPopover("col-filter-popover").
			Padded().
			Width(440).
			Fit(fitH).
			OnClickOutside(func() {
				if cs.datePickerOpen && cs.datePickerKind == "filter" {
					return
				}
				a.flushPendingFilterDrafts()
				cs.filterOpen = false
				cs.filterTargetBlock = ""
				cs.filterFocusRuleID = ""
				cs.filterSubPickerRuleID = ""
				cs.filterSubPickerKind = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					// Header + Match: All (AND) | Any (OR) toggle when >= 2 rules exist
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						ui.Text(c, "Filters").
							Font(theme.UIFamily()).
							FontSize(11.5).
							FontWeight(600).
							TextColor(design.ColorMutedForeground())

						if len(cfg.Rules) >= 2 {
							ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
								ui.Text(c, "Match:").
									Font(theme.UIFamily()).
									FontSize(11).
									TextColor(design.ColorMutedForeground())

								for _, mode := range []struct {
									key   string
									label string
								}{
									{"and", "All (AND)"},
									{"or", "Any (OR)"},
								} {
									m := mode
									sel := cfg.MatchMode == m.key
									mBtn := ui.ButtonBase(c.Key("flt-match-"+m.key)).
										Label(m.label).
										Height(22).
										Padding(0, 8).
										Radius(design.RadiusPill).
										Row().Center().
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											if cfg.MatchMode != m.key {
												next := parseViewFilterConfig(activeView.FilterJSON)
												next.MatchMode = m.key
												a.saveViewFilterConfig(db, activeView, next)
											}
										})
									if sel {
										mBtn.Background(design.ColorBrandAccentSoft())
									} else if mBtn.Hovered() {
										mBtn.Background(design.ColorWashHover())
									}
									fg := design.ColorMutedForeground()
									if sel {
										fg = design.ColorBrandAccent()
									}
									mBtn.Children(func() {
										ui.Text(c, m.label).
											Font(theme.UIFamily()).
											FontSize(11).
											FontWeight(600).
											TextColor(fg).
											SingleLine()
									})
								}
							})
						}
					})

					// Empty state: 0 rules -> "No filters applied to this view" + quick field chips + "+ Add filter"
					if len(cfg.Rules) == 0 {
						design.MutedLabel(c, "No filters applied to this view")
						ui.Row(c).FillWidth().Wrap().Gap(4).Padding(2, 0).Children(func() {
							for _, fm := range fields {
								field := fm
								qBtn := ui.ButtonBase(c.Key("flt-quick-"+field.ID)).
									Label("Filter by: "+field.Name).
									Height(24).
									Padding(0, 8).
									Radius(design.RadiusPill).
									Background(design.ColorSurfaceSubtle()).
									Border(0.5, design.ColorBorder()).
									Row().Gap(5).AlignItems(ui.Center).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										addRuleForField(field)
									})
								if qBtn.Hovered() {
									qBtn.Background(design.ColorWashHover())
								}
								qBtn.Children(func() {
									design.Icon(c, field.Icon, 11.5, design.ColorMutedForeground())
									ui.Text(c, field.Name).
										Font(theme.UIFamily()).
										FontSize(11).
										FontWeight(500).
										TextColor(design.ColorForeground()).
										SingleLine()
								})
							}
						})
					} else {
						// Active Filter Rule Rows
						fieldCountSeen := make(map[string]int, len(cfg.Rules))
						for idx, r := range cfg.Rules {
							ruleIdx := idx
							rule := r
							fm := findFilterFieldMeta(fields, rule.PropID)
							fieldCountSeen[fm.Name]++
							occ := fieldCountSeen[fm.Name]
							suffix := ""
							if occ > 1 {
								suffix = fmt.Sprintf(" #%d", occ)
							}
							opLbl := filterOpLabel(fm.Kind, rule.Op)

							ui.Column(c).Key("flt-rule-wrap-" + rule.ID).FillWidth().Gap(4).Children(func() {
								ui.Row(c).Key("flt-rule-row-" + rule.ID).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									// Prefix ("Where" / "and" / "or")
									prefixTxt := "Where"
									if ruleIdx > 0 {
										if cfg.MatchMode == "or" {
											prefixTxt = "or"
										} else {
											prefixTxt = "and"
										}
									}
									ui.Row(c).Width(42).Shrink(0).AlignItems(ui.Center).Children(func() {
										ui.Text(c, prefixTxt).
											Font(theme.UIFamily()).
											FontSize(11.5).
											TextColor(design.ColorMutedForeground()).
											SingleLine()
									})

									// Field selector
									fieldOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind == "field"
									fBtn := ui.ButtonBase(c.Key("flt-r-field-"+rule.ID)).
										Label("Filter field: "+fm.Name+suffix).
										Width(116).Shrink(0).Height(28).
										Padding(0, 7).
										Radius(design.SurfaceRadiusControl()).
										Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											if fieldOpen {
												cs.filterSubPickerRuleID = ""
												cs.filterSubPickerKind = ""
											} else {
												cs.filterSubPickerRuleID = rule.ID
												cs.filterSubPickerKind = "field"
											}
											a.st.Invalidate()
										})
									design.ApplyFieldSurface(fBtn, fBtn.Hovered(), fieldOpen, false)
									fBtn.Children(func() {
										ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(1).MinWidth(0).Children(func() {
											design.Icon(c, fm.Icon, 12, design.ColorMutedForeground())
											ui.Text(c, fm.Name).
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												FontWeight(500).
												TextColor(design.ColorForeground()).
												SingleLine().Shrink(1)
										})
										fChev := "chevron-down"
										if fieldOpen {
											fChev = "chevron-up"
										}
										design.Icon(c, fChev, 11, design.ColorMutedForeground())
									})

									// Operator selector
									opOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind == "op"
									opWidth := float32(96)
									if isUnaryFilterOp(rule.Op) {
										opWidth = 0
									}
									oBtn := ui.ButtonBase(c.Key("flt-r-op-"+rule.ID)).
										Label(fmt.Sprintf("Operator for %s%s: %s", fm.Name, suffix, opLbl)).
										Height(28).
										Padding(0, 7).
										Radius(design.SurfaceRadiusControl()).
										Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											if opOpen {
												cs.filterSubPickerRuleID = ""
												cs.filterSubPickerKind = ""
											} else {
												cs.filterSubPickerRuleID = rule.ID
												cs.filterSubPickerKind = "op"
											}
											a.st.Invalidate()
										})
									if opWidth > 0 {
										oBtn.Width(opWidth).Shrink(0)
									} else {
										oBtn.Grow(1).MinWidth(0)
									}
									design.ApplyFieldSurface(oBtn, oBtn.Hovered(), opOpen, false)
									oBtn.Children(func() {
										ui.Text(c, opLbl).
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											TextColor(design.ColorForeground()).
											SingleLine().Shrink(1)
										opChev := "chevron-down"
										if opOpen {
											opChev = "chevron-up"
										}
										design.Icon(c, opChev, 11, design.ColorMutedForeground())
									})

									// Value input or Option selector (hidden for unary ops!)
									if !isUnaryFilterOp(rule.Op) {
										if fm.Kind == "tags" {
											var snap state.WorkspaceSnapshot
											if a.hasFrameSnap {
												snap = a.frameSnap
											} else if a.st != nil {
												snap = a.st.Snapshot()
											}
											selTag := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(rule.Value), "#"))
											optOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind == "opt"
											valDisp := "Select tag…"
											if selTag != "" {
												valDisp = "#" + selTag
											}
											valBtn := ui.ButtonBase(c.Key("flt-r-opt-"+rule.ID)).
												Label(fmt.Sprintf("Value for %s%s: %s", fm.Name, suffix, valDisp)).
												Grow(1).MinWidth(0).Height(28).
												Padding(0, 7).
												Radius(design.SurfaceRadiusControl()).
												Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
												FocusRing(false).
												Cursor(ui.CursorPointer).
												Transition(design.WithMotion(c, design.TransitionColors())).
												OnClick(func() {
													if optOpen {
														cs.filterSubPickerRuleID = ""
														cs.filterSubPickerKind = ""
													} else {
														cs.filterSubPickerRuleID = rule.ID
														cs.filterSubPickerKind = "opt"
													}
													a.st.Invalidate()
												})
											design.ApplyFieldSurface(valBtn, valBtn.Hovered(), optOpen, false)
											valBtn.Children(func() {
												if selTag != "" {
													a.renderCollectionGlobalTagPill(c, snap, selTag)
												} else {
													ui.Text(c, "Select tag…").
														Font(theme.UIFamily()).
														FontSize(design.TextXS).
														TextColor(design.ColorPlaceholder()).
														SingleLine().Shrink(1)
												}
												optChev := "chevron-down"
												if optOpen {
													optChev = "chevron-up"
												}
												design.Icon(c, optChev, 11, design.ColorMutedForeground())
											})
										} else if isOptionBasedPropType(fm.Kind) {
											opts := a.cachedPropOptionsByID(db.ID, fm.ID, fm.ConfigJSON)
											selLbl, selCol := resolveSelectOptionDisplay(opts, rule.Value)
											optOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind == "opt"
											valDisp := selLbl
											if valDisp == "" {
												valDisp = "Select option…"
											}
											valBtn := ui.ButtonBase(c.Key("flt-r-opt-"+rule.ID)).
												Label(fmt.Sprintf("Value for %s%s: %s", fm.Name, suffix, valDisp)).
												Grow(1).MinWidth(0).Height(28).
												Padding(0, 7).
												Radius(design.SurfaceRadiusControl()).
												Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
												FocusRing(false).
												Cursor(ui.CursorPointer).
												Transition(design.WithMotion(c, design.TransitionColors())).
												OnClick(func() {
													if optOpen {
														cs.filterSubPickerRuleID = ""
														cs.filterSubPickerKind = ""
													} else {
														cs.filterSubPickerRuleID = rule.ID
														cs.filterSubPickerKind = "opt"
													}
													a.st.Invalidate()
												})
											design.ApplyFieldSurface(valBtn, valBtn.Hovered(), optOpen, false)
											valBtn.Children(func() {
												if selLbl != "" {
													renderSemanticPill(c, selLbl, selCol)
												} else {
													ui.Text(c, "Select option…").
														Font(theme.UIFamily()).
														FontSize(design.TextXS).
														TextColor(design.ColorPlaceholder()).
														SingleLine().Shrink(1)
												}
												optChev := "chevron-down"
												if optOpen {
													optChev = "chevron-up"
												}
												design.Icon(c, optChev, 11, design.ColorMutedForeground())
											})
										} else if fm.Kind == "date" || fm.Kind == "created_time" || fm.Kind == "updated_time" {
											valDisp := formatDisplayDate(rule.Value)
											if valDisp == "" {
												valDisp = "Pick a date…"
											}
											dpActive := cs.datePickerOpen && cs.datePickerKind == "filter" && cs.datePickerPropID == rule.ID
											var dateValBtn ui.Element
											dateValBtn = ui.ButtonBase(c.Key("flt-r-date-"+rule.ID)).
												Label(fmt.Sprintf("Filter date for %s%s: %s", fm.Name, suffix, valDisp)).
												Grow(1).MinWidth(0).Height(28).
												Padding(0, 7).
												Radius(design.SurfaceRadiusControl()).
												Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
												FocusRing(false).
												Cursor(ui.CursorPointer).
												Transition(design.WithMotion(c, design.TransitionColors())).
												OnClick(func() {
													cs.filterSubPickerRuleID = ""
													cs.filterSubPickerKind = ""
													a.openDatePickerPopover("filter", db.ID, "", rule.ID, activeView.ID, rule.Value, dateValBtn.Bounds())
													cs.datePickerBlockID = targetBlock
												})
											design.ApplyFieldSurface(dateValBtn, dateValBtn.Hovered(), dpActive, false)
											dateValBtn.Children(func() {
												ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(1).MinWidth(0).Children(func() {
													design.Icon(c, "calendar", 11.5, design.ColorMutedForeground())
													fg := design.ColorForeground()
													if strings.TrimSpace(rule.Value) == "" {
														fg = design.ColorPlaceholder()
													}
													ui.Text(c, valDisp).
														Font(theme.UIFamily()).
														FontSize(design.TextXS).
														TextColor(fg).
														SingleLine().Shrink(1)
												})
												dpChev := "chevron-down"
												if dpActive {
													dpChev = "chevron-up"
												}
												design.Icon(c, dpChev, 11, design.ColorMutedForeground())
											})
										} else {
											draftKey := activeView.ID + ":" + rule.ID
											val, hasDraft := cs.filterDrafts[draftKey]
											if !hasDraft {
												val = rule.Value
												cs.filterDrafts[draftKey] = val
											}
											ph := "Value…"
											if fm.Kind == "number" {
												ph = "0"
											}
											var fltIn ui.Element
											valField := design.NewField("flt-val-" + rule.ID).
												Size(design.FieldSm).
												Height(28)
											valFieldEl := valField.Render(c, func(c *ui.Context) {
												escHost := ui.Row(c).Key("flt-esc-" + rule.ID).Grow(1).FillHeight().MinWidth(0)
												escFlag := ui.Local(escHost, "esc", func() bool { return false })
												escHost.Children(func() {
													in := ui.TextInputBase(c.Key("flt-val-in-"+rule.ID), &val).
														Label("Filter value for " + fm.Name + suffix).
														Grow(1).
														FillHeight().
														MinWidth(0).
														Font(theme.UIFamily()).
														FontSize(design.TextXS).
														TextColor(design.ColorForeground()).
														Placeholder(ph).
														PlaceholderColor(design.ColorFieldPlaceholder()).
														CaretColor(theme.Caret()).
														SelectionColor(theme.Selection()).
														FocusRing(false).
														OnTextKey(func(k ui.TextKey) bool {
															if k.Key == ui.KeyEscape {
																*escFlag = true
																val = rule.Value
																cs.filterDrafts[draftKey] = rule.Value
																k.SetText(rule.Value)
																a.st.Invalidate()
																return true
															}
															*escFlag = false
															return false
														})
													fltIn = in
													if cs.filterFocusRuleID == rule.ID {
														in.Focus()
														cs.filterFocusRuleID = ""
													}
													if in.Submitted() || (in.FocusLeft() && !*escFlag) {
														*escFlag = false
														cs.filterDrafts[draftKey] = val
														if val != rule.Value {
															next := parseViewFilterConfig(activeView.FilterJSON)
															if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																next.Rules[ruleIdx].Value = val
																a.saveViewFilterConfig(db, activeView, next)
															}
														}
													} else if in.FocusLeft() && *escFlag {
														*escFlag = false
													} else if in.Changed() {
														*escFlag = false
														cs.filterDrafts[draftKey] = val
													}
												})
											}).Grow(1).MinWidth(0)
											design.AttachFieldFocus(valFieldEl, fltIn)
										}
									}

									// Remove rule button
									design.GhostButton("flt-rm-" + rule.ID).
										Size(design.ButtonXs).
										Width(24).Height(24).PaddingX(0).
										Icon("x").
										Tooltip("Remove rule").
										OnClick(func() {
											next := parseViewFilterConfig(activeView.FilterJSON)
											if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
												delete(cs.filterDrafts, activeView.ID+":"+rule.ID)
												next.Rules = append(next.Rules[:ruleIdx], next.Rules[ruleIdx+1:]...)
												if cs.filterSubPickerRuleID == rule.ID {
													cs.filterSubPickerRuleID = ""
													cs.filterSubPickerKind = ""
												}
												a.saveViewFilterConfig(db, activeView, next)
											}
										}).
										Render(c).
										Label("Remove filter: " + fm.Name + suffix)
								})

								// Inline Sub-Pickers for Field, Operator, or Select/Multi-select/Status/Tags Options (latches kind while closing)
								subSlot := ui.Box(c).Key("flt-subpicker-slot-" + rule.ID).FillWidth().Shrink(0)
								lastSubKind := ui.Local(subSlot, "kind", func() string { return "" })
								subOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind != ""
								if subOpen {
									*lastSubKind = cs.filterSubPickerKind
								}
								subSlot.Children(func() {
									design.Disclosure(c, "flt-subpicker-"+rule.ID, subOpen, func() {
										ui.Column(c).
											FillWidth().
											Padding(6, 8).
											Margin(4, 0, 2, 48).
											Radius(design.SurfaceRadiusControl()).
											Background(design.ColorSurfaceSubtle()).
											Border(0.5, design.ColorBorder()).
											Gap(3).
											Children(func() {
												switch *lastSubKind {
												case "field":
													ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
														for _, cand := range fields {
															cf := cand
															sel := cf.ID == rule.PropID
															b := ui.ButtonBase(c.Key("flt-pick-f-"+rule.ID+"-"+cf.ID)).
																Label("Select filter field: "+cf.Name).
																Height(24).Padding(0, 8).Radius(design.RadiusPill).
																Row().Gap(5).AlignItems(ui.Center).
																FocusRing(false).Cursor(ui.CursorPointer).
																OnClick(func() {
																	next := parseViewFilterConfig(activeView.FilterJSON)
																	if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																		newOp := defaultFilterOpForKind(cf.Kind)
																		next.Rules[ruleIdx].PropID = cf.ID
																		next.Rules[ruleIdx].Op = newOp
																		next.Rules[ruleIdx].Value = ""
																		delete(cs.filterDrafts, activeView.ID+":"+rule.ID)
																		if isOptionBasedPropType(cf.Kind) || cf.Kind == "tags" {
																			cs.filterSubPickerKind = "opt"
																		} else {
																			cs.filterSubPickerRuleID = ""
																			cs.filterSubPickerKind = ""
																			if !isUnaryFilterOp(newOp) {
																				cs.filterFocusRuleID = rule.ID
																			}
																		}
																		a.saveViewFilterConfig(db, activeView, next)
																	}
																})
															if sel {
																b.Background(design.ColorBrandAccentSoft())
															} else if b.Hovered() {
																b.Background(design.ColorWashHover())
															}
															b.Children(func() {
																design.Icon(c, cf.Icon, 11.5, design.ColorMutedForeground())
																ui.Text(c, cf.Name).Font(theme.UIFamily()).FontSize(11).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
															})
														}
													})

												case "op":
													ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
														for _, om := range filterOpsForKind(fm.Kind) {
															opItem := om
															sel := opItem.Key == rule.Op
															b := ui.ButtonBase(c.Key("flt-pick-op-"+rule.ID+"-"+opItem.Key)).
																Label("Select operator: "+opItem.Label).
																Height(24).Padding(0, 8).Radius(design.RadiusPill).
																Row().AlignItems(ui.Center).
																FocusRing(false).Cursor(ui.CursorPointer).
																OnClick(func() {
																	next := parseViewFilterConfig(activeView.FilterJSON)
																	if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																		next.Rules[ruleIdx].Op = opItem.Key
																		if isUnaryFilterOp(opItem.Key) {
																			next.Rules[ruleIdx].Value = ""
																			delete(cs.filterDrafts, activeView.ID+":"+rule.ID)
																			cs.filterSubPickerRuleID = ""
																			cs.filterSubPickerKind = ""
																		} else if (isOptionBasedPropType(fm.Kind) || fm.Kind == "tags") && next.Rules[ruleIdx].Value == "" {
																			cs.filterSubPickerKind = "opt"
																		} else {
																			cs.filterSubPickerRuleID = ""
																			cs.filterSubPickerKind = ""
																			if !isOptionBasedPropType(fm.Kind) && fm.Kind != "tags" {
																				cs.filterFocusRuleID = rule.ID
																			}
																		}
																		a.saveViewFilterConfig(db, activeView, next)
																	}
																})
															if sel {
																b.Background(design.ColorBrandAccentSoft())
															} else if b.Hovered() {
																b.Background(design.ColorWashHover())
															}
															b.Children(func() {
																ui.Text(c, opItem.Label).Font(theme.UIFamily()).FontSize(11).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
															})
														}
													})

												case "opt":
													if fm.Kind == "tags" {
														var snap state.WorkspaceSnapshot
														if a.hasFrameSnap {
															snap = a.frameSnap
														} else if a.st != nil {
															snap = a.st.Snapshot()
														}
														curRuleTag := strings.TrimLeft(strings.TrimSpace(rule.Value), "#")
														var pickableTags []noteops.TagInfo
														for _, ti := range snap.Tags {
															tagName := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(ti.Label), "#"))
															if tagName == "" || (ti.Count <= 0 && !strings.EqualFold(curRuleTag, tagName)) {
																continue
															}
															pickableTags = append(pickableTags, noteops.TagInfo{ID: ti.ID, Label: tagName, Color: ti.Color, Count: ti.Count})
														}
														if len(pickableTags) == 0 {
															design.MutedLabel(c, "No workspace tags yet.")
														} else {
															ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
																for _, ti := range pickableTags {
																	tagName := ti.Label
																	sel := strings.EqualFold(curRuleTag, tagName)
																	b := ui.ButtonBase(c.Key("flt-pick-tag-"+rule.ID+"-"+tagName)).
																		Label("Filter tag: #"+tagName).
																		Height(26).Padding(0, 6).Radius(design.RadiusPill).
																		Row().Gap(4).AlignItems(ui.Center).
																		FocusRing(false).Cursor(ui.CursorPointer).
																		OnClick(func() {
																			next := parseViewFilterConfig(activeView.FilterJSON)
																			if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																				next.Rules[ruleIdx].Value = tagName
																				cs.filterSubPickerRuleID = ""
																				cs.filterSubPickerKind = ""
																				a.saveViewFilterConfig(db, activeView, next)
																			}
																		})
																	if sel {
																		b.Background(design.ColorWashActive())
																	} else if b.Hovered() {
																		b.Background(design.ColorWashHover())
																	}
																	b.Children(func() {
																		a.renderCollectionGlobalTagPill(c, snap, tagName)
																		if sel {
																			design.Icon(c, "check", 11, design.ColorBrandAccent())
																		}
																	})
																}
															})
														}
														break
													}
													opts := a.cachedPropOptionsByID(db.ID, fm.ID, fm.ConfigJSON)
													if len(opts) == 0 {
														var targetProp *model.PropertyDefinition
														for i := range props {
															if props[i].ID == fm.ID {
																targetProp = &props[i]
																break
															}
														}
														ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
															design.MutedLabel(c, "No options defined on this property yet.")
															if targetProp != nil {
																tp := *targetProp
																design.OutlineButton("flt-edit-prop-" + rule.ID).
																	Size(design.ButtonXs).
																	Icon("pencil").
																	Label("Edit property").
																	OnClick(func() {
																		anchorRect := cs.filterRect
																		a.closeCollectionPopovers()
																		a.openEditPropertyPopover(db.ID, tp, anchorRect)
																	}).
																	Render(c)
															}
														})
													} else {
														ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
															for _, o := range opts {
																opt := o
																sel := rule.Value == opt.ID || strings.EqualFold(rule.Value, opt.Label)
																b := ui.ButtonBase(c.Key("flt-pick-opt-"+rule.ID+"-"+opt.ID)).
																	Label("Filter option: "+opt.Label).
																	Height(26).Padding(0, 6).Radius(design.RadiusPill).
																	Row().Gap(4).AlignItems(ui.Center).
																	FocusRing(false).Cursor(ui.CursorPointer).
																	OnClick(func() {
																		next := parseViewFilterConfig(activeView.FilterJSON)
																		if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																			next.Rules[ruleIdx].Value = opt.ID
																			cs.filterSubPickerRuleID = ""
																			cs.filterSubPickerKind = ""
																			a.saveViewFilterConfig(db, activeView, next)
																		}
																	})
																if sel {
																	b.Background(design.ColorWashActive())
																} else if b.Hovered() {
																	b.Background(design.ColorWashHover())
																}
																b.Children(func() {
																	renderSemanticPill(c, opt.Label, opt.Color)
																	if sel {
																		design.Icon(c, "check", 11, design.ColorBrandAccent())
																	}
																})
															}
														})
													}
												}
											})
									})
								})
							})
						}
					}

					design.Separator(c)
					// Footer: "+ Add filter" + "Clear all"
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						design.GhostButton("flt-add-rule").
							Size(design.ButtonXs).
							Icon("plus").
							Label("Add filter").
							OnClick(func() {
								addRuleForField(pickNextDefaultField())
							}).
							Render(c).
							Label("Add filter")

						if len(cfg.Rules) > 0 {
							design.GhostButton("flt-clear-all").
								Size(design.ButtonXs).
								Icon("x").
								Label("Clear all").
								OnClick(func() {
									cs.filterSubPickerRuleID = ""
									cs.filterSubPickerKind = ""
									a.clearViewFilters(db, activeView)
								}).
								Render(c).
								Label("Clear all")
						}
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderCollectionSortPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.sortOpen || cs.sortTargetBlock != targetBlock {
		return
	}

	fields := buildCollectionFilterFields(props)
	sortRules := parseViewSortRules(activeView.SortJSON)

	addSortForField := func(fm filterFieldMeta) {
		next := append([]viewSortRule(nil), sortRules...)
		next = append(next, viewSortRule{
			PropID: fm.ID,
			Dir:    "asc",
		})
		cs.sortSubPickerIdx = -1
		a.saveViewSortRules(db, activeView, next)
	}

	pickNextSortField := func() filterFieldMeta {
		used := make(map[string]bool, len(sortRules))
		for _, sr := range sortRules {
			used[sr.PropID] = true
		}
		for _, f := range fields {
			if !used[f.ID] {
				return f
			}
		}
		return fields[0]
	}

	anchor := cs.sortRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 780, Y: 108, W: 64, H: 26}
	}
	sortPopW := float32(340)
	if len(sortRules) > 1 {
		sortPopW = 384
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignEnd, sortPopW, 240, 440)

	ui.Overlay(c, func() {
		design.NewPopover("col-sort-popover").
			Padded().
			Width(sortPopW).
			Fit(fitH).
			OnClickOutside(func() {
				cs.sortOpen = false
				cs.sortSubPickerIdx = -1
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "Sort").
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					if len(sortRules) == 0 {
						design.MutedLabel(c, "No sorts applied to this view")
						ui.Row(c).FillWidth().Wrap().Gap(4).Padding(2, 0).Children(func() {
							for _, fm := range fields {
								field := fm
								qBtn := ui.ButtonBase(c.Key("srt-quick-"+field.ID)).
									Label("Sort by: "+field.Name).
									Height(24).
									Padding(0, 8).
									Radius(design.RadiusPill).
									Background(design.ColorSurfaceSubtle()).
									Border(0.5, design.ColorBorder()).
									Row().Gap(5).AlignItems(ui.Center).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										addSortForField(field)
									})
								if qBtn.Hovered() {
									qBtn.Background(design.ColorWashHover())
								}
								qBtn.Children(func() {
									design.Icon(c, field.Icon, 11.5, design.ColorMutedForeground())
									ui.Text(c, field.Name).
										Font(theme.UIFamily()).
										FontSize(11).
										FontWeight(500).
										TextColor(design.ColorForeground()).
										SingleLine()
								})
							}
						})
					} else {
						for idx, sr := range sortRules {
							ruleIdx := idx
							rule := sr
							fm := findFilterFieldMeta(fields, rule.PropID)
							fieldOpen := cs.sortSubPickerIdx == ruleIdx

							dirTxt := "Ascending"
							dirIcon := "arrow-up"
							if rule.Dir == "desc" {
								dirTxt = "Descending"
								dirIcon = "arrow-down"
							}
							dirAccessLabel := dirTxt
							if ruleIdx > 0 {
								dirAccessLabel = fmt.Sprintf("%s (%s)", dirTxt, fm.Name)
							}

							ui.Column(c).Key(fmt.Sprintf("srt-rule-wrap-%d", ruleIdx)).FillWidth().Gap(4).Children(func() {
								ui.Row(c).Key(fmt.Sprintf("srt-rule-row-%d", ruleIdx)).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									// Field selector
									fBtn := ui.ButtonBase(c.Key(fmt.Sprintf("srt-field-%d", ruleIdx))).
										Label("Sort field: "+fm.Name).
										Grow(1).MinWidth(0).Height(28).
										Padding(0, 8).
										Radius(design.SurfaceRadiusControl()).
										Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(5).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											if fieldOpen {
												cs.sortSubPickerIdx = -1
											} else {
												cs.sortSubPickerIdx = ruleIdx
											}
											a.st.Invalidate()
										})
									design.ApplyFieldSurface(fBtn, fBtn.Hovered(), fieldOpen, false)
									fBtn.Children(func() {
										ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
											design.Icon(c, fm.Icon, 12.5, design.ColorMutedForeground())
											ui.Text(c, fm.Name).
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												FontWeight(500).
												TextColor(design.ColorForeground()).
												SingleLine().Shrink(1)
										})
										sChev := "chevron-down"
										if fieldOpen {
											sChev = "chevron-up"
										}
										design.Icon(c, sChev, 11, design.ColorMutedForeground())
									})

									// Direction toggle ("Ascending" / "Descending" with crisp vector arrow icon)
									dBtn := ui.ButtonBase(c.Key(fmt.Sprintf("srt-dir-%d", ruleIdx))).
										Label(dirAccessLabel).
										Width(104).Shrink(0).Height(28).
										Padding(0, 8).
										Radius(design.SurfaceRadiusControl()).
										Row().Gap(4).Center().
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											next := append([]viewSortRule(nil), sortRules...)
											if ruleIdx >= 0 && ruleIdx < len(next) {
												if next[ruleIdx].Dir == "desc" {
													next[ruleIdx].Dir = "asc"
												} else {
													next[ruleIdx].Dir = "desc"
												}
												a.saveViewSortRules(db, activeView, next)
											}
										})
									design.ApplyFieldSurface(dBtn, dBtn.Hovered(), false, false)
									dBtn.Children(func() {
										design.Icon(c, dirIcon, 11.5, design.ColorMutedForeground())
										ui.Text(c, dirTxt).
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											FontWeight(500).
											TextColor(design.ColorForeground()).
											SingleLine()
									})

									if len(sortRules) > 1 {
										design.GhostButton(fmt.Sprintf("srt-up-%d", ruleIdx)).
											Size(design.ButtonXs).
											Width(20).Height(22).PaddingX(0).
											Icon("chevron-up").
											Tooltip("Move up").
											Disabled(ruleIdx == 0).
											OnClick(func() {
												if ruleIdx > 0 && ruleIdx < len(sortRules) {
													next := append([]viewSortRule(nil), sortRules...)
													next[ruleIdx-1], next[ruleIdx] = next[ruleIdx], next[ruleIdx-1]
													cs.sortSubPickerIdx = -1
													a.saveViewSortRules(db, activeView, next)
												}
											}).
											Render(c).
											Label("Move sort up: " + fm.Name)
										design.GhostButton(fmt.Sprintf("srt-dn-%d", ruleIdx)).
											Size(design.ButtonXs).
											Width(20).Height(22).PaddingX(0).
											Icon("chevron-down").
											Tooltip("Move down").
											Disabled(ruleIdx >= len(sortRules)-1).
											OnClick(func() {
												if ruleIdx >= 0 && ruleIdx+1 < len(sortRules) {
													next := append([]viewSortRule(nil), sortRules...)
													next[ruleIdx], next[ruleIdx+1] = next[ruleIdx+1], next[ruleIdx]
													cs.sortSubPickerIdx = -1
													a.saveViewSortRules(db, activeView, next)
												}
											}).
											Render(c).
											Label("Move sort down: " + fm.Name)
									}

									// Remove sort rule
									design.GhostButton(fmt.Sprintf("srt-rm-%d", ruleIdx)).
										Size(design.ButtonXs).
										Width(24).Height(24).PaddingX(0).
										Icon("x").
										Tooltip("Remove sort").
										OnClick(func() {
											next := append([]viewSortRule(nil), sortRules...)
											if ruleIdx >= 0 && ruleIdx < len(next) {
												next = append(next[:ruleIdx], next[ruleIdx+1:]...)
												cs.sortSubPickerIdx = -1
												a.saveViewSortRules(db, activeView, next)
											}
										}).
										Render(c).
										Label("Remove sort: " + fm.Name)
								})

								design.Disclosure(c, fmt.Sprintf("srt-subpicker-%d", ruleIdx), fieldOpen, func() {
									ui.Row(c).
										FillWidth().
										Wrap().
										Padding(6, 8).
										Margin(4, 0, 0, 0).
										Radius(design.SurfaceRadiusControl()).
										Background(design.ColorSurfaceSubtle()).
										Border(0.5, design.ColorBorder()).
										Gap(4).
										Children(func() {
											for _, cand := range fields {
												cf := cand
												sel := cf.ID == rule.PropID
												b := ui.ButtonBase(c.Key(fmt.Sprintf("srt-pick-%d-%s", ruleIdx, cf.ID))).
													Label("Select sort field: "+cf.Name).
													Height(24).Padding(0, 8).Radius(design.RadiusPill).
													Row().Gap(5).AlignItems(ui.Center).
													FocusRing(false).Cursor(ui.CursorPointer).
													OnClick(func() {
														next := append([]viewSortRule(nil), sortRules...)
														if ruleIdx >= 0 && ruleIdx < len(next) {
															next[ruleIdx].PropID = cf.ID
															cs.sortSubPickerIdx = -1
															a.saveViewSortRules(db, activeView, next)
														}
													})
												if sel {
													b.Background(design.ColorBrandAccentSoft())
												} else if b.Hovered() {
													b.Background(design.ColorWashHover())
												}
												b.Children(func() {
													design.Icon(c, cf.Icon, 11.5, design.ColorMutedForeground())
													ui.Text(c, cf.Name).Font(theme.UIFamily()).FontSize(11).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
												})
											}
										})
								})
							})
						}
					}

					design.Separator(c)
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						design.GhostButton("srt-add-rule").
							Size(design.ButtonXs).
							Icon("plus").
							Label("Add sort").
							OnClick(func() {
								addSortForField(pickNextSortField())
							}).
							Render(c).
							Label("Add sort")

						if len(sortRules) > 0 {
							design.GhostButton("srt-clear-all").
								Size(design.ButtonXs).
								Icon("x").
								Label("Clear sort").
								OnClick(func() {
									cs.sortSubPickerIdx = -1
									a.clearViewSorts(db, activeView)
								}).
								Render(c).
								Label("Clear sort")
						}
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Schema-Agnostic Floating Batch Bar (ZERO hardcoded field values!) ---

func (a *App) renderCollectionBatchBar(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	count := len(cs.selectedRows)
	if count == 0 {
		return
	}
	pillR := design.SurfaceRadiusPopover()
	btnR := design.InnerRadius(pillR, 6)

	bar := ui.Row(c).Key("col-batch-bar").
		Padding(6, 10).
		Gap(6).
		AlignItems(ui.Center).
		Transition(design.WithMotion(c, design.TransitionBatchBar()))
	design.ApplyLiquidGlass(c, bar, design.GlassPopover, pillR)
	bar.Children(func() {
		design.InRaised(func() {
			ui.Text(c, fmt.Sprintf("%d selected", count)).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(600).
				TextColor(design.ColorForeground()).
				Padding(0, 6).
				SingleLine()

			design.ButtonGroupSeparator(c)

			var editPropBtn ui.Element
			editPropBtn = design.OutlineButton("col-batch-edit-prop").
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("pencil").
				Label("Edit property").
				Tooltip("Edit property or #Tags for selected records").
				OnClick(func() {
					was := cs.batchEditOpen
					a.closeCollectionPopovers()
					if !was {
						cs.batchEditOpen = true
						cs.batchEditPropID = ""
						cs.batchEditValue = ""
						cs.batchEditMultiIDs = nil
						cs.batchEditRect = editPropBtn.Bounds()
					}
				}).
				Render(c)

			design.GhostButton("col-batch-dup").
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("copy").
				Tooltip("Duplicate").
				OnClick(func() {
					a.batchDuplicateCollectionRows()
				}).
				Render(c).
				Label("Duplicate")

			design.DestructiveButton("col-batch-del").
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("trash-2").
				Label("Move to Trash").
				Tooltip("Move to Trash").
				OnClick(func() {
					a.batchDeleteCollectionRows()
				}).
				Render(c)

			design.ButtonGroupSeparator(c)

			design.GhostButton("col-batch-clear").
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("x").
				Tooltip("Cancel").
				OnClick(func() {
					clear(cs.selectedRows)
					cs.batchEditOpen = false
					a.st.Invalidate()
				}).
				Render(c).
				Label("Cancel")
		})
	})
	_ = db
}

func (a *App) renderBatchEditPropertyPopover(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	if !cs.batchEditOpen || len(cs.selectedRows) == 0 {
		return
	}
	editableProps := editableBatchProps(props)
	count := len(cs.selectedRows)
	popW := float32(256)
	popEstH := float32(280)
	for i := range editableProps {
		if editableProps[i].ID == cs.batchEditPropID && editableProps[i].Type == "date" {
			popW = 264
			popEstH = 340
			break
		}
	}
	left, top, fitH, _ := placePopover(c, cs.batchEditRect, design.AlignStart, popW, popEstH, 380)

	ui.Overlay(c, func() {
		design.NewPopover("col-batch-edit-pop").
			Padded().
			Width(popW).
			Fit(fitH).
			OnClickOutside(func() {
				cs.batchEditOpen = false
				cs.batchEditPropID = ""
				cs.batchEditMultiIDs = nil
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// Step 1: Dynamically list THIS Collection's editable custom properties + global #Tags
					if cs.batchEditPropID == "" {
						ui.Text(c, "Select property to edit").Font(theme.UIFamily()).FontSize(11.5).FontWeight(600).TextColor(design.ColorMutedForeground())
						for _, p := range editableProps {
							prop := p
							design.NewMenuItem("be-pick-" + prop.ID).
								Icon(propTypeIcon(prop.Type)).
								Label(prop.Name).
								Submenu(true).
								OnClick(func() {
									cs.batchEditPropID = prop.ID
									cs.batchEditValue = ""
									cs.batchEditMultiIDs = nil
									if prop.Type == "date" {
										now := time.Now()
										cs.batchDateYear = now.Year()
										cs.batchDateMonth = now.Month()
									}
									a.st.Invalidate()
								}).
								Render(c).
								Label("Batch edit: " + prop.Name)
						}
						if len(editableProps) > 0 {
							design.Separator(c)
						}
						design.NewMenuItem("be-pick-" + viewSysPropTags).
							Icon("hash").
							Label("Tags").
							Submenu(true).
							OnClick(func() {
								cs.batchEditPropID = viewSysPropTags
								cs.batchEditValue = ""
								cs.batchEditMultiIDs = nil
								a.st.Invalidate()
							}).
							Render(c).
							Label("Batch edit: Tags")
						return
					}

					// Step 2 (Global #Tags batch add / remove / clear with ToastUndo)
					if cs.batchEditPropID == viewSysPropTags {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
							design.GhostButton("be-back").
								Size(design.ButtonXs).
								Icon("chevron-left").
								Tooltip("Back").
								OnClick(func() {
									cs.batchEditPropID = ""
									cs.batchEditValue = ""
									a.st.Invalidate()
								}).
								Render(c).
								Label("Back to properties")
							ui.Text(c, "Edit #Tags").
								Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground())
						})
						design.TextField(c, "be-tags-input", &cs.batchEditValue, "Tag name (e.g. urgent)…",
							design.WithFieldSize(design.FieldSm),
							design.WithOnSubmit(func(string) {
								if strings.TrimSpace(cs.batchEditValue) != "" {
									a.applyBatchGlobalTags("add", cs.batchEditValue)
								}
							}),
						)
						snap := a.st.Snapshot()
						tagSeen := make(map[string]bool)
						var knownTags []string
						for _, n := range snap.Notes {
							for _, t := range n.Tags {
								if !tagSeen[t] {
									tagSeen[t] = true
									knownTags = append(knownTags, t)
								}
							}
						}
						sort.Strings(knownTags)
						if len(knownTags) > 10 {
							knownTags = knownTags[:10]
						}
						if len(knownTags) > 0 {
							ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
								for _, kt := range knownTags {
									tagVal := kt
									bg, fg, _ := a.resolveTagColors(snap, tagVal)
									pill := ui.ButtonBase(c.Key("be-tag-sug-"+tagVal)).
										Label("Pick tag: "+tagVal).
										Height(21).Padding(0, 7).Radius(design.RadiusPill).
										Background(bg).
										Row().Center().FocusRing(false).Cursor(ui.CursorPointer).
										OnClick(func() {
											cs.batchEditValue = tagVal
											a.st.Invalidate()
										})
									pill.Children(func() {
										ui.Text(c, "#"+tagVal).Font(theme.UIFamily()).FontSize(10.5).FontWeight(500).TextColor(fg).SingleLine()
									})
								}
							})
						}
						hasTagInput := strings.TrimSpace(cs.batchEditValue) != ""
						ui.Row(c).FillWidth().Gap(6).Children(func() {
							design.PrimaryButton("be-tags-add").
								Size(design.ButtonXs).
								Label("Add").
								Disabled(!hasTagInput).
								OnClick(func() { a.applyBatchGlobalTags("add", cs.batchEditValue) }).
								Render(c).Grow(1).Basis(0)
							design.OutlineButton("be-tags-remove").
								Size(design.ButtonXs).
								Label("Remove").
								Disabled(!hasTagInput).
								OnClick(func() { a.applyBatchGlobalTags("remove", cs.batchEditValue) }).
								Render(c).Grow(1).Basis(0)
						})
						design.GhostButton("be-tags-clear").
							Size(design.ButtonXs).
							Label(fmt.Sprintf("Clear all tags (%d)", count)).
							OnClick(func() { a.applyBatchGlobalTags("clear", "") }).
							Render(c).FillWidth()
						return
					}

					// Step 2: Type-appropriate value editor for the chosen property
					var prop *model.PropertyDefinition
					for i := range editableProps {
						if editableProps[i].ID == cs.batchEditPropID {
							prop = &editableProps[i]
							break
						}
					}
					if prop == nil {
						cs.batchEditPropID = ""
						return
					}
					propCopy := *prop

					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
						design.GhostButton("be-back").
							Size(design.ButtonXs).
							Icon("chevron-left").
							Tooltip("Back").
							OnClick(func() {
								cs.batchEditPropID = ""
								cs.batchEditMultiIDs = nil
								a.st.Invalidate()
							}).
							Render(c).
							Label("Back to properties")
						ui.Text(c, fmt.Sprintf("Set %s", propCopy.Name)).
							Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground())
					})

					switch propCopy.Type {
					case "select", "status":
						opts := a.cachedPropOptions(db.ID, propCopy)
						if len(opts) == 0 {
							ui.Column(c).FillWidth().Padding(8, 6).Gap(6).AlignItems(ui.Start).Children(func() {
								design.MutedLabel(c, "No options yet.")
								design.GhostButton("be-opt-edit-prop").
									Size(design.ButtonXs).
									Icon("pencil").
									Label("Edit property").
									OnClick(func() {
										anchor := cs.batchEditRect
										cs.batchEditOpen = false
										cs.batchEditPropID = ""
										a.openEditPropertyPopover(db.ID, propCopy, anchor)
									}).
									Render(c)
							})
						}
						for _, o := range opts {
							opt := o
							rowBtn := ui.ButtonBase(c.Key("be-opt-"+opt.ID)).
								Label("Set to: "+opt.Label).
								FillWidth().Height(28).Padding(0, 6).Radius(6).
								Row().AlignItems(ui.Center).
								FocusRing(false).Cursor(ui.CursorPointer).
								OnClick(func() {
									a.applyBatchPropertyValue(propCopy, opt.ID, false)
								})
							if rowBtn.Hovered() {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								renderSemanticPill(c, opt.Label, opt.Color)
							})
						}
						design.GhostButton("be-opt-clear").
							Size(design.ButtonXs).
							Label("Clear property").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
							Render(c).FillWidth()

					case "multi_select":
						opts := a.cachedPropOptions(db.ID, propCopy)
						if len(opts) == 0 {
							ui.Column(c).FillWidth().Padding(8, 6).Gap(6).AlignItems(ui.Start).Children(func() {
								design.MutedLabel(c, "No options yet.")
								design.GhostButton("be-ms-edit-prop").
									Size(design.ButtonXs).
									Icon("pencil").
									Label("Edit property").
									OnClick(func() {
										anchor := cs.batchEditRect
										cs.batchEditOpen = false
										cs.batchEditPropID = ""
										a.openEditPropertyPopover(db.ID, propCopy, anchor)
									}).
									Render(c)
							})
						}
						for _, o := range opts {
							opt := o
							checked := slices.Contains(cs.batchEditMultiIDs, opt.ID)
							rowBtn := ui.ButtonBase(c.Key("be-ms-opt-"+opt.ID)).
								Label("Toggle batch option: "+opt.Label).
								FillWidth().Height(28).Padding(0, 6).Radius(6).
								Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
								FocusRing(false).Cursor(ui.CursorPointer).
								OnClick(func() {
									if slices.Contains(cs.batchEditMultiIDs, opt.ID) {
										next := make([]string, 0, len(cs.batchEditMultiIDs))
										for _, id := range cs.batchEditMultiIDs {
											if id != opt.ID {
												next = append(next, id)
											}
										}
										cs.batchEditMultiIDs = next
									} else {
										cs.batchEditMultiIDs = append(cs.batchEditMultiIDs, opt.ID)
									}
									a.st.Invalidate()
								})
							if rowBtn.Hovered() || checked {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								renderSemanticPill(c, opt.Label, opt.Color)
								if checked {
									design.Icon(c, "check", 13, design.ColorBrandAccent())
								}
							})
						}
						design.PrimaryButton("be-ms-apply").
							Size(design.ButtonXs).
							Label(fmt.Sprintf("Apply to %d", count)).
							OnClick(func() { a.applyBatchMultiSelectValue(propCopy, cs.batchEditMultiIDs) }).
							Render(c).FillWidth()
						design.GhostButton("be-opt-clear").
							Size(design.ButtonXs).
							Label("Clear property").
							OnClick(func() { a.applyBatchMultiSelectValue(propCopy, nil) }).
							Render(c).FillWidth()

					case "date":
						now := time.Now()
						if cs.batchDateYear <= 0 || cs.batchDateMonth < time.January || cs.batchDateMonth > time.December {
							cs.batchDateYear = now.Year()
							cs.batchDateMonth = now.Month()
						}
						todayISO := now.Format("2006-01-02")
						tomorrowISO := now.AddDate(0, 0, 1).Format("2006-01-02")

						// Quick shortcuts: Today, Tomorrow, Clear
						ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
							design.OutlineButton("be-date-today").
								Size(design.ButtonXs).
								Label("Today").
								OnClick(func() { a.applyBatchPropertyValue(propCopy, todayISO, false) }).
								Render(c).Grow(1)
							design.OutlineButton("be-date-tomorrow").
								Size(design.ButtonXs).
								Label("Tomorrow").
								OnClick(func() { a.applyBatchPropertyValue(propCopy, tomorrowISO, false) }).
								Render(c).Grow(1)
							design.GhostButton("be-date-clear").
								Size(design.ButtonXs).
								Label("Clear").
								OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
								Render(c)
						})

						// Month navigation header
						year, month := cs.batchDateYear, cs.batchDateMonth
						ui.Row(c).FillWidth().Height(24).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							design.GhostButton("be-date-prev").
								Size(design.ButtonXs).
								Width(24).Height(24).PaddingX(0).
								Icon("chevron-left").
								Tooltip("Previous month").
								OnClick(func() {
									prev := time.Date(year, month, 1, 0, 0, 0, 0, time.Local).AddDate(0, -1, 0)
									cs.batchDateYear = prev.Year()
									cs.batchDateMonth = prev.Month()
									a.st.Invalidate()
								}).
								Render(c).
								Label("Previous month")

							ui.Text(c, fmt.Sprintf("%s %d", month.String(), year)).
								Font(theme.UIFamily()).
								FontSize(12).
								FontWeight(600).
								TextColor(design.ColorForeground()).
								SingleLine()

							design.GhostButton("be-date-next").
								Size(design.ButtonXs).
								Width(24).Height(24).PaddingX(0).
								Icon("chevron-right").
								Tooltip("Next month").
								OnClick(func() {
									next := time.Date(year, month, 1, 0, 0, 0, 0, time.Local).AddDate(0, 1, 0)
									cs.batchDateYear = next.Year()
									cs.batchDateMonth = next.Month()
									a.st.Invalidate()
								}).
								Render(c).
								Label("Next month")
						})

						// Weekday header
						ui.Row(c).FillWidth().Height(18).AlignItems(ui.Center).Children(func() {
							for _, wd := range []string{"Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"} {
								ui.Box(c).Grow(1).Shrink(1).Basis(0).Center().Children(func() {
									ui.Text(c, wd).
										Font(theme.UIFamily()).
										FontSize(10).
										FontWeight(600).
										TextColor(design.ColorMutedForeground()).
										SingleLine()
								})
							}
						})

						// Interactive 7-column calendar day grid
						firstOfMonth := time.Date(year, month, 1, 0, 0, 0, 0, time.Local)
						startWeekday := int(firstOfMonth.Weekday())
						daysInMonth := time.Date(year, month+1, 0, 0, 0, 0, 0, time.Local).Day()
						numWeeks := (startWeekday + daysInMonth + 6) / 7
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							for wk := 0; wk < numWeeks; wk++ {
								ui.Row(c).FillWidth().Gap(2).Children(func() {
									for col := 0; col < 7; col++ {
										cellIdx := wk*7 + col
										dayNum := cellIdx - startWeekday + 1
										if dayNum < 1 || dayNum > daysInMonth {
											ui.Box(c).Grow(1).Shrink(1).Basis(0).Height(26)
											continue
										}
										dayISO := fmt.Sprintf("%04d-%02d-%02d", year, int(month), dayNum)
										isToday := dayISO == todayISO
										dayBtn := ui.ButtonBase(c.Key("be-date-day-" + dayISO)).
											Label("Set date " + dayISO).
											Grow(1).Shrink(1).Basis(0).Height(26).
											Radius(6).
											Center().
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												a.applyBatchPropertyValue(propCopy, dayISO, false)
											})
										fg := design.ColorForeground()
										weight := 400
										if isToday {
											dayBtn.Border(1, design.ColorBrandAccent())
											fg = design.ColorBrandAccent()
											weight = 600
										}
										if dayBtn.Hovered() {
											dayBtn.Background(design.ColorBrandAccentSoft())
											fg = design.ColorBrandAccent()
										}
										dayBtn.Children(func() {
											ui.Text(c, strconv.Itoa(dayNum)).
												Font(theme.UIFamily()).
												FontSize(11.5).
												FontWeight(weight).
												TextColor(fg).
												SingleLine()
										})
									}
								})
							}
						})

					case "checkbox":
						design.OutlineButton("be-cb-true").
							Size(design.ButtonXs).
							Icon("check").
							Label("Check all").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", true) }).
							Render(c).FillWidth()
						design.OutlineButton("be-cb-false").
							Size(design.ButtonXs).
							Icon("x").
							Label("Uncheck all").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
							Render(c).FillWidth()

					default:
						bePH := placeholderForPropType(propCopy.Type)
						if bePH == "" && propCopy.Type == "number" {
							bePH = "Enter number…"
						}
						design.TextField(c, "be-val-input", &cs.batchEditValue, bePH,
							design.WithFieldSize(design.FieldSm),
							design.WithOnSubmit(func(v string) { a.applyBatchPropertyValue(propCopy, v, false) }),
						)
						design.PrimaryButton("be-val-apply").
							Size(design.ButtonXs).
							Label(fmt.Sprintf("Apply to %d", count)).
							OnClick(func() { a.applyBatchPropertyValue(propCopy, cs.batchEditValue, false) }).
							Render(c).FillWidth()
					}
				})
				if c.Shortcut(0, ui.KeyEscape) {
					if cs.batchEditPropID != "" {
						cs.batchEditPropID = ""
						cs.batchEditValue = ""
						cs.batchEditMultiIDs = nil
					} else {
						cs.batchEditOpen = false
					}
					a.st.Invalidate()
				}
			}).
			Modal().
			Absolute().Left(left).Top(top)
	})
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

func (a *App) saveMultiSelectCellValue(noteID string, prop model.PropertyDefinition, ids []string) {
	if tplID, isTpl := parseTemplateEditRowKey(noteID); isTpl {
		a.saveTemplateMultiSelectValue(tplID, prop, ids)
		return
	}
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" || prop.ID == "" {
		return
	}
	vj := encodeMultiSelectJSON(ids)
	pv, err := ops.SetNotePropertyValue(context.Background(), noteID, prop.ID, noteops.SetPropertyValueInput{
		ValueType: "multi_select",
		ValueJSON: &vj,
	})
	postSeq := a.currentBrokerSeq()
	if err != nil {
		a.ToastError("Failed to save property", err.Error())
		return
	}
	if pv != nil {
		a.st.PatchNotePropertyValuesSeq([]model.NotePropertyValue{*pv}, postSeq)
	} else {
		_ = a.st.Refresh(context.Background())
	}
}

type batchPropPrevSnapshot struct {
	noteID    string
	valueType string
	prevJSON  string
}

func snapshotBatchPropValues(snap state.WorkspaceSnapshot, rowIDs map[string]bool, prop model.PropertyDefinition) map[string]batchPropPrevSnapshot {
	out := make(map[string]batchPropPrevSnapshot, len(rowIDs))
	defaultEmpty := encodeCellValueJSON(prop.Type, "", false)
	if prop.Type == "multi_select" {
		defaultEmpty = encodeMultiSelectJSON(nil)
	}
	for id := range rowIDs {
		out[id] = batchPropPrevSnapshot{
			noteID:    id,
			valueType: prop.Type,
			prevJSON:  defaultEmpty,
		}
	}
	for _, pv := range snap.PropertyValues {
		if pv.DeletedAt != nil || pv.PropertyID != prop.ID || !rowIDs[pv.NoteID] {
			continue
		}
		vt := pv.ValueType
		if vt == "" {
			vt = prop.Type
		}
		out[pv.NoteID] = batchPropPrevSnapshot{
			noteID:    pv.NoteID,
			valueType: vt,
			prevJSON:  pv.ValueJSON,
		}
	}
	return out
}

func (a *App) restoreBatchPropSnapshots(prop model.PropertyDefinition, prevs []batchPropPrevSnapshot) {
	ops := a.st.NoteOps()
	if ops == nil || len(prevs) == 0 {
		return
	}
	ctx := context.Background()
	patched := make([]model.NotePropertyValue, 0, len(prevs))
	failed := 0
	var lastErr error
	for _, ps := range prevs {
		vj := ps.prevJSON
		pv, err := ops.SetNotePropertyValue(ctx, ps.noteID, prop.ID, noteops.SetPropertyValueInput{
			ValueType: ps.valueType,
			ValueJSON: &vj,
		})
		if err != nil {
			failed++
			lastErr = err
			continue
		}
		if pv != nil {
			patched = append(patched, *pv)
		}
	}
	if len(patched) > 0 {
		a.st.PatchNotePropertyValues(patched...)
	} else {
		_ = a.st.Refresh(ctx)
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Restored %s; %d failed", prop.Name, failed), lastErr.Error())
	} else {
		a.ToastSuccess(fmt.Sprintf("Reverted %s on %s", prop.Name, formatItemCount(len(prevs))))
	}
}

func (a *App) applyBatchGlobalTags(mode, rawInput string) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	var tokens []string
	if mode != "clear" {
		tokens = parseTagInputTokens(rawInput)
		if len(tokens) == 0 {
			return
		}
	}
	type prevTagsSnap struct {
		noteID string
		tags   []string
	}
	ctx := context.Background()
	noteIDs := make([]string, 0, len(cs.selectedRows))
	for rowID := range cs.selectedRows {
		noteIDs = append(noteIDs, rowID)
	}
	sort.Strings(noteIDs)
	prevs := make([]prevTagsSnap, 0, len(noteIDs))
	allFound := true
	var clearRemove []string
	var clearSeen map[string]struct{}
	if mode == "clear" {
		clearSeen = make(map[string]struct{})
	}
	for _, rowID := range noteIDs {
		var orig []string
		if sum, ok := a.st.FindNoteAny(rowID); ok {
			orig = append([]string(nil), sum.Tags...)
			if mode == "clear" {
				for _, t := range orig {
					if _, dup := clearSeen[t]; !dup {
						clearSeen[t] = struct{}{}
						clearRemove = append(clearRemove, t)
					}
				}
			}
		} else {
			allFound = false
		}
		prevs = append(prevs, prevTagsSnap{noteID: rowID, tags: orig})
	}
	var (
		updated int
		failed  int
		lastErr error
	)
	switch mode {
	case "add":
		updated, lastErr = ops.BatchUpdateNoteTags(ctx, noteIDs, tokens, nil)
		if lastErr != nil {
			failed = len(noteIDs)
		}
	case "remove":
		updated, lastErr = ops.BatchUpdateNoteTags(ctx, noteIDs, nil, tokens)
		if lastErr != nil {
			failed = len(noteIDs)
		}
	case "clear":
		if allFound {
			if len(clearRemove) > 0 {
				updated, lastErr = ops.BatchUpdateNoteTags(ctx, noteIDs, nil, clearRemove)
				if lastErr != nil {
					failed = len(noteIDs)
				}
			}
		} else {
			prevs = prevs[:0]
			for _, rowID := range noteIDs {
				var orig []string
				if sum, ok := a.st.FindNoteAny(rowID); ok {
					orig = append([]string(nil), sum.Tags...)
				}
				empty := []string{}
				if _, err := ops.UpdateNote(ctx, rowID, noteops.UpdateNoteInput{Tags: &empty}); err != nil {
					failed++
					lastErr = err
					continue
				}
				updated++
				prevs = append(prevs, prevTagsSnap{noteID: rowID, tags: orig})
			}
		}
	default:
		return
	}
	if updated == 0 && failed > 0 {
		a.ToastError("Failed to update tags", lastErr.Error())
		return
	}
	selectedSet := make(map[string]struct{}, len(noteIDs))
	for _, id := range noteIDs {
		selectedSet[id] = struct{}{}
	}
	cs.batchEditOpen = false
	cs.batchEditPropID = ""
	cs.batchEditValue = ""
	_ = a.st.Refresh(ctx)
	a.mu.Lock()
	var activeID string
	if a.activeNote != nil {
		if _, touched := selectedSet[a.activeNote.ID]; touched {
			activeID = a.activeNote.ID
		}
	}
	a.mu.Unlock()
	if activeID != "" {
		if sum, ok := a.st.FindNoteAny(activeID); ok {
			a.mu.Lock()
			if a.activeNote != nil && a.activeNote.ID == activeID {
				a.activeNote.Tags = append([]string(nil), sum.Tags...)
			}
			a.mu.Unlock()
		}
	}
	msg := fmt.Sprintf("Updated tags on %s", formatItemCount(updated))
	if mode == "clear" {
		msg = fmt.Sprintf("Cleared tags on %s", formatItemCount(updated))
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("%s; %d failed", msg, failed), lastErr.Error())
		return
	}
	if updated > 0 {
		prevsCopy := append([]prevTagsSnap(nil), prevs...)
		a.ToastUndo(msg, func() {
			for _, ps := range prevsCopy {
				tagsCopy := append([]string(nil), ps.tags...)
				if tagsCopy == nil {
					tagsCopy = []string{}
				}
				if res, err := ops.UpdateNote(context.Background(), ps.noteID, noteops.UpdateNoteInput{Tags: &tagsCopy}); err == nil && res != nil {
					a.mu.Lock()
					if a.activeNote != nil && a.activeNote.ID == ps.noteID {
						a.activeNote.Tags = append([]string(nil), res.Tags...)
					}
					a.mu.Unlock()
				}
			}
			_ = a.st.Refresh(context.Background())
		})
	}
}

func (a *App) applyBatchMultiSelectValue(prop model.PropertyDefinition, ids []string) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	prevByRow := snapshotBatchPropValues(a.st.Snapshot(), cs.selectedRows, prop)
	vj := encodeMultiSelectJSON(ids)
	noteIDs := make([]string, 0, len(cs.selectedRows))
	for rowID := range cs.selectedRows {
		noteIDs = append(noteIDs, rowID)
	}
	sort.Strings(noteIDs)
	dbID := ""
	if prop.DatabaseID != nil {
		dbID = strings.TrimSpace(*prop.DatabaseID)
	}
	if dbID == "" && len(noteIDs) > 0 {
		if sum, ok := a.st.FindNoteAny(noteIDs[0]); ok && sum.DatabaseID != nil {
			dbID = strings.TrimSpace(*sum.DatabaseID)
		}
	}
	updated := 0
	failed := 0
	var (
		lastErr      error
		postSeq      uint64
		patched      []model.NotePropertyValue
		changedPrevs []batchPropPrevSnapshot
	)
	if dbID != "" {
		res, err := ops.BatchSetNotePropertyValue(context.Background(), dbID, noteIDs, prop.ID, json.RawMessage(vj))
		postSeq = a.currentBrokerSeq()
		if err != nil {
			a.ToastError("Failed to update "+prop.Name, err.Error())
			return
		}
		patched = res
		updated = len(res)
		changedPrevs = make([]batchPropPrevSnapshot, 0, len(noteIDs))
		for _, rowID := range noteIDs {
			changedPrevs = append(changedPrevs, prevByRow[rowID])
		}
	} else {
		patched = make([]model.NotePropertyValue, 0, len(noteIDs))
		changedPrevs = make([]batchPropPrevSnapshot, 0, len(noteIDs))
		for _, rowID := range noteIDs {
			pv, err := ops.SetNotePropertyValue(context.Background(), rowID, prop.ID, noteops.SetPropertyValueInput{
				ValueType: "multi_select",
				ValueJSON: &vj,
			})
			if err != nil {
				failed++
				lastErr = err
				continue
			}
			updated++
			changedPrevs = append(changedPrevs, prevByRow[rowID])
			if pv != nil {
				patched = append(patched, *pv)
			}
		}
		postSeq = a.currentBrokerSeq()
	}
	if updated == 0 && failed > 0 {
		a.ToastError("Failed to update "+prop.Name, lastErr.Error())
		return
	}
	cs.batchEditOpen = false
	cs.batchEditPropID = ""
	cs.batchEditMultiIDs = nil
	if len(patched) > 0 {
		a.st.PatchNotePropertyValuesSeq(patched, postSeq)
	} else {
		_ = a.st.Refresh(context.Background())
	}
	actionVerb := "Updated"
	if len(ids) == 0 {
		actionVerb = "Cleared"
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("%s %s on %s; %d failed", actionVerb, prop.Name, formatItemCount(updated), failed), lastErr.Error())
	} else if updated > 0 {
		propCopy := prop
		prevsCopy := changedPrevs
		a.ToastUndo(fmt.Sprintf("%s %s on %s", actionVerb, prop.Name, formatItemCount(updated)), func() {
			a.restoreBatchPropSnapshots(propCopy, prevsCopy)
		})
	}
}

func (a *App) saveCollectionCellValue(noteID string, prop model.PropertyDefinition, rawVal string, boolVal bool) {
	if tplID, isTpl := parseTemplateEditRowKey(noteID); isTpl {
		a.saveTemplatePropertyValue(tplID, prop, rawVal, boolVal)
		return
	}
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" || prop.ID == "" {
		return
	}
	vj, vErr := validateAndEncodeCellValueJSON(prop.Type, rawVal, boolVal)
	if vErr != nil {
		a.ToastError("Invalid number", vErr.Error())
		return
	}
	pv, err := ops.SetNotePropertyValue(context.Background(), noteID, prop.ID, noteops.SetPropertyValueInput{
		ValueType: prop.Type,
		ValueJSON: &vj,
	})
	postSeq := a.currentBrokerSeq()
	if err != nil {
		a.ToastError("Failed to save property", err.Error())
		return
	}
	if pv != nil {
		a.st.PatchNotePropertyValuesSeq([]model.NotePropertyValue{*pv}, postSeq)
	} else {
		_ = a.st.Refresh(context.Background())
	}
}

func (a *App) toggleCollectionSystemProp(db model.Database, key string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	sp := db.ParseSystemProps()
	switch key {
	case "content":
		sp.Content = !sp.Content
	case "edited":
		sp.Edited = !sp.Edited
	case "created":
		sp.Created = !sp.Created
	}
	encoded := model.EncodeCollectionSystemProps(sp)
	if _, err := ops.UpdateDatabaseByID(context.Background(), db.ID, noteops.UpdateDatabaseInput{
		SystemPropsJSON: &encoded,
	}); err != nil {
		a.ToastError("Failed to update system property", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) applyBatchPropertyValue(prop model.PropertyDefinition, rawVal string, boolVal bool) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	vj, vErr := validateAndEncodeCellValueJSON(prop.Type, rawVal, boolVal)
	if vErr != nil {
		a.ToastError("Invalid number", vErr.Error())
		return
	}
	prevByRow := snapshotBatchPropValues(a.st.Snapshot(), cs.selectedRows, prop)
	noteIDs := make([]string, 0, len(cs.selectedRows))
	for rowID := range cs.selectedRows {
		noteIDs = append(noteIDs, rowID)
	}
	sort.Strings(noteIDs)
	dbID := ""
	if prop.DatabaseID != nil {
		dbID = strings.TrimSpace(*prop.DatabaseID)
	}
	if dbID == "" && len(noteIDs) > 0 {
		if sum, ok := a.st.FindNoteAny(noteIDs[0]); ok && sum.DatabaseID != nil {
			dbID = strings.TrimSpace(*sum.DatabaseID)
		}
	}
	updated := 0
	failed := 0
	var (
		lastErr      error
		postSeq      uint64
		patched      []model.NotePropertyValue
		changedPrevs []batchPropPrevSnapshot
	)
	if dbID != "" {
		res, err := ops.BatchSetNotePropertyValue(context.Background(), dbID, noteIDs, prop.ID, json.RawMessage(vj))
		postSeq = a.currentBrokerSeq()
		if err != nil {
			a.ToastError("Failed to update "+prop.Name, err.Error())
			return
		}
		patched = res
		updated = len(res)
		changedPrevs = make([]batchPropPrevSnapshot, 0, len(noteIDs))
		for _, rowID := range noteIDs {
			changedPrevs = append(changedPrevs, prevByRow[rowID])
		}
	} else {
		patched = make([]model.NotePropertyValue, 0, len(noteIDs))
		changedPrevs = make([]batchPropPrevSnapshot, 0, len(noteIDs))
		for _, rowID := range noteIDs {
			pv, err := ops.SetNotePropertyValue(context.Background(), rowID, prop.ID, noteops.SetPropertyValueInput{
				ValueType: prop.Type,
				ValueJSON: &vj,
			})
			if err != nil {
				failed++
				lastErr = err
				continue
			}
			updated++
			changedPrevs = append(changedPrevs, prevByRow[rowID])
			if pv != nil {
				patched = append(patched, *pv)
			}
		}
		postSeq = a.currentBrokerSeq()
	}
	if updated == 0 && failed > 0 {
		a.ToastError("Failed to update "+prop.Name, lastErr.Error())
		return
	}
	cs.batchEditOpen = false
	cs.batchEditPropID = ""
	if len(patched) > 0 {
		a.st.PatchNotePropertyValuesSeq(patched, postSeq)
	} else {
		_ = a.st.Refresh(context.Background())
	}
	actionVerb := "Updated"
	if prop.Type != "checkbox" && strings.TrimSpace(rawVal) == "" {
		actionVerb = "Cleared"
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("%s %s on %s; %d failed", actionVerb, prop.Name, formatItemCount(updated), failed), lastErr.Error())
	} else if updated > 0 {
		propCopy := prop
		prevsCopy := changedPrevs
		a.ToastUndo(fmt.Sprintf("%s %s on %s", actionVerb, prop.Name, formatItemCount(updated)), func() {
			a.restoreBatchPropSnapshots(propCopy, prevsCopy)
		})
	}
}

func (a *App) batchDuplicateCollectionRows() {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	ids := make([]string, 0, len(cs.selectedRows))
	for id := range cs.selectedRows {
		ids = append(ids, id)
	}
	copied := 0
	failed := 0
	var lastErr error
	for _, id := range ids {
		if _, err := ops.DuplicateNote(context.Background(), id); err != nil {
			failed++
			lastErr = err
			continue
		}
		copied++
		delete(cs.selectedRows, id)
	}
	if copied == 0 {
		if failed > 0 {
			a.ToastError("Failed to duplicate records", lastErr.Error())
		}
		return
	}
	if failed == 0 {
		clear(cs.selectedRows)
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Duplicated %s; %d failed", formatItemCount(copied), failed), lastErr.Error())
	} else {
		a.ToastSuccess(fmt.Sprintf("Duplicated %s", formatItemCount(copied)))
	}
}

func (a *App) batchDeleteCollectionRows() {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	ids := make([]string, 0, len(cs.selectedRows))
	for id := range cs.selectedRows {
		ids = append(ids, id)
	}
	var deletedIDs []string
	failed := 0
	var lastErr error
	for _, id := range ids {
		if _, err := ops.DeleteNote(context.Background(), id, false); err != nil {
			failed++
			lastErr = err
			continue
		}
		deletedIDs = append(deletedIDs, id)
		delete(cs.selectedRows, id)
		if cs.peekNoteID == id {
			cs.peekNoteID = ""
			cs.peekDBID = ""
			cs.peekLoadedID = ""
			cs.peekLoadFailedID = ""
			cs.peekDirty = false
		}
	}
	if len(deletedIDs) == 0 {
		if failed > 0 {
			a.ToastError("Failed to move records to Trash", lastErr.Error())
		}
		return
	}
	if failed == 0 {
		clear(cs.selectedRows)
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Moved %s to Trash; %d failed", formatItemCount(len(deletedIDs)), failed), lastErr.Error())
	}
	restoreIDs := append([]string(nil), deletedIDs...)
	a.ToastUndo(fmt.Sprintf("Moved %s to Trash", formatItemCount(len(restoreIDs))), func() {
		restored := 0
		restoreFailed := 0
		var restoreErr error
		for _, rid := range restoreIDs {
			if _, err := ops.RestoreNote(context.Background(), rid); err != nil {
				restoreFailed++
				restoreErr = err
				continue
			}
			restored++
		}
		_ = a.st.Refresh(context.Background())
		if restoreFailed > 0 && restored == 0 {
			a.ToastError("Failed to restore records", restoreErr.Error())
		} else if restoreFailed > 0 {
			a.ToastError(fmt.Sprintf("Restored %s; %d failed", formatItemCount(restored), restoreFailed), restoreErr.Error())
		} else if restored > 0 {
			a.ToastSuccess(fmt.Sprintf("Restored %s", formatItemCount(restored)))
		}
	})
}
