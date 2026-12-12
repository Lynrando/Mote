package state

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

const (
	refreshCoalesceWindow    = 40 * time.Millisecond
	invalidateCoalesceWindow = 12 * time.Millisecond
	maxCoalescedNoteTargets  = 16
	defaultPrefsSaveDebounce = 250 * time.Millisecond
	// Batch read-only RecentNoteIDs DB writes over 5s so rapid document browsing doesn't
	// contend on the SQLite writer lock or trigger background sync on every click.
	recentNotePrefsDBDebounce = 5 * time.Second
)

// InvalidateScope classifies the target window set or topic for a UI redraw request.
type InvalidateScope uint8

const (
	InvalidateAll InvalidateScope = iota
	InvalidateMain
	InvalidateQuickNote
	InvalidateNote
	InvalidateAppearance
	InvalidateBitmap
)

type invalidateEntry struct {
	scope    InvalidateScope
	targetID string
}

type hiddenMergedCache struct {
	once   sync.Once
	merged WorkspaceSnapshot
}

type snapshotIndex struct {
	noteIdx         map[string]int
	folderIdx       map[string]int
	wbIdx           map[string]int
	dbIdx           map[string]int
	hiddenNoteIdx   map[string]int
	hiddenFolderIdx map[string]int
	hiddenWBIdx     map[string]int
	hiddenDBIdx     map[string]int
	tplIdx          map[string]int
}

type refreshFlight struct {
	noteOps         *noteops.Service
	broker          *events.Broker
	settingsStore   *config.DesktopSettingsStore
	desktopSettings config.DesktopSettings
	incHidden       bool
	startSeq        uint64
	done            chan struct{}
	err             error
}

// DragNotePayload is the typed in-window drag payload for dragging notes across
// the sidebar, folders, document cards, and whiteboards via ui.Drag / ui.Drop.
type DragNotePayload struct {
	NoteID     string
	Title      string
	FolderPath string
	Excerpt    string
}

// DragFolderPayload is the typed in-window drag payload for dragging folders
// (e.g. re-parenting in sidebar or dropping an entire folder onto a whiteboard).
type DragFolderPayload struct {
	FolderID string
	Name     string
}

// DragWhiteboardPayload is the typed in-window drag payload for dragging standalone
// whiteboards across folders, sidebar rows, and home document cards via ui.Drag / ui.Drop.
type DragWhiteboardPayload struct {
	WhiteboardID string
	Title        string
	FolderPath   string
}

// DragCollectionPayload is the typed in-window drag payload for dragging standalone
// Collections into folders or back to root via ui.Drag / ui.Drop.
type DragCollectionPayload struct {
	DatabaseID string
	Name       string
}

// DragBlockPayload is the typed in-window drag payload for reordering document blocks.
type DragBlockPayload struct {
	NoteID     string
	BlockIndex int
}

// WorkspaceSnapshot is an immutable point-in-time snapshot of all workspace data
// read directly from the in-process noteops.Service and DesktopSettingsStore.
type WorkspaceSnapshot struct {
	// Active foreground-visible workspace items (DeletedAt == nil && !EffectiveHidden)
	Notes          []noteops.NoteSummary
	Folders        []noteops.FolderInfo
	Whiteboards    []model.WhiteboardSummary
	Templates      []model.Template
	NoteTemplates  []model.Template
	Database       *model.Database
	Databases      []model.Database
	Properties     []model.PropertyDefinition
	PropertyValues []model.NotePropertyValue
	Views          []model.View
	Tags           []noteops.TagInfo
	BacklinkCounts map[string]int
	CommentCounts  map[string]int

	// Active hidden workspace items (DeletedAt == nil && EffectiveHidden),
	// surfaced exclusively inside the unlocked Hidden Space view.
	HiddenNotes       []noteops.NoteSummary
	HiddenFolders     []noteops.FolderInfo
	HiddenWhiteboards []model.WhiteboardSummary
	HiddenDatabases   []model.Database
	AllBacklinkCounts map[string]int
	IncludesHidden    bool

	// Trash / soft-deleted visible items (DeletedAt != nil && !EffectiveHidden)
	DeletedNotes       []noteops.NoteSummary
	DeletedFolders     []noteops.FolderInfo
	DeletedWhiteboards []model.WhiteboardSummary
	DeletedDatabases   []model.Database

	// Trash / soft-deleted hidden items (DeletedAt != nil && EffectiveHidden),
	// kept strictly isolated from foreground Settings → Trash and EmptyTrash.
	DeletedHiddenNotes       []noteops.NoteSummary
	DeletedHiddenFolders     []noteops.FolderInfo
	DeletedHiddenWhiteboards []model.WhiteboardSummary
	DeletedHiddenDatabases   []model.Database

	// Desktop runtime preferences (<data_dir>/desktop.json)
	DesktopSettings config.DesktopSettings

	// Synced workspace-scoped UI preferences (workspace_prefs table, read-only)
	WorkspacePrefs map[string]model.WorkspacePref

	// Snapshot metadata
	Version        uint64
	NotesVer       uint64
	FoldersVer     uint64
	WhiteboardsVer uint64
	DatabasesVer   uint64
	PropsVer       uint64
	PropsVerByDB   map[string]uint64 // copy-on-write immutable map; never mutate after publishing
	SchemaVerByDB  map[string]uint64 // copy-on-write immutable map covering property defs, views, templates per dbID
	TagsVer        uint64
	SettingsVer    uint64
	Loading        bool
	LastError      string

	hiddenMerged *hiddenMergedCache
}

func newHiddenMergedCache(snap *WorkspaceSnapshot) *hiddenMergedCache {
	if snap == nil || snap.IncludesHidden {
		return nil
	}
	if len(snap.HiddenNotes) == 0 && len(snap.HiddenFolders) == 0 && len(snap.HiddenWhiteboards) == 0 && len(snap.HiddenDatabases) == 0 {
		return nil
	}
	return &hiddenMergedCache{}
}

func mergeHiddenSnapshot(snap WorkspaceSnapshot) WorkspaceSnapshot {
	out := snap
	out.IncludesHidden = true
	out.hiddenMerged = nil
	if len(snap.HiddenNotes) > 0 {
		notes := make([]noteops.NoteSummary, 0, len(snap.Notes)+len(snap.HiddenNotes))
		notes = append(notes, snap.Notes...)
		notes = append(notes, snap.HiddenNotes...)
		out.Notes = notes
	}
	if len(snap.HiddenFolders) > 0 {
		folders := make([]noteops.FolderInfo, 0, len(snap.Folders)+len(snap.HiddenFolders))
		folders = append(folders, snap.Folders...)
		folders = append(folders, snap.HiddenFolders...)
		out.Folders = folders
	}
	if len(snap.HiddenWhiteboards) > 0 {
		wbs := make([]model.WhiteboardSummary, 0, len(snap.Whiteboards)+len(snap.HiddenWhiteboards))
		wbs = append(wbs, snap.Whiteboards...)
		wbs = append(wbs, snap.HiddenWhiteboards...)
		out.Whiteboards = wbs
	}
	if len(snap.HiddenDatabases) > 0 {
		dbs := make([]model.Database, 0, len(snap.Databases)+len(snap.HiddenDatabases))
		dbs = append(dbs, snap.Databases...)
		dbs = append(dbs, snap.HiddenDatabases...)
		out.Databases = dbs
	}
	if len(snap.AllBacklinkCounts) > 0 {
		out.BacklinkCounts = snap.AllBacklinkCounts
	}
	return out
}

// HiddenTrashCount returns the total number of soft-deleted effectively-hidden items.
func (snap WorkspaceSnapshot) HiddenTrashCount() int {
	return len(snap.DeletedHiddenNotes) + len(snap.DeletedHiddenWhiteboards) + len(snap.DeletedHiddenFolders) + len(snap.DeletedHiddenDatabases)
}

// HiddenCount returns the total number of top-level & nested effectively-hidden active items.
func (snap WorkspaceSnapshot) HiddenCount() int {
	return len(snap.HiddenNotes) + len(snap.HiddenFolders) + len(snap.HiddenWhiteboards) + len(snap.HiddenDatabases)
}

// WithHiddenIncluded returns a shallow snapshot view combining visible and hidden active items
// (marked with IncludesHidden=true) solely for rendering unlocked editors/canvases/collections
// inside the Hidden Space view. Results are lazily memoized per published snapshot.
func (snap WorkspaceSnapshot) WithHiddenIncluded() WorkspaceSnapshot {
	if snap.IncludesHidden {
		return snap
	}
	if len(snap.HiddenNotes) == 0 && len(snap.HiddenFolders) == 0 && len(snap.HiddenWhiteboards) == 0 && len(snap.HiddenDatabases) == 0 {
		snap.IncludesHidden = true
		if len(snap.AllBacklinkCounts) > 0 {
			snap.BacklinkCounts = snap.AllBacklinkCounts
		}
		return snap
	}
	if cache := snap.hiddenMerged; cache != nil {
		cache.once.Do(func() {
			cache.merged = mergeHiddenSnapshot(snap)
		})
		return cache.merged
	}
	return mergeHiddenSnapshot(snap)
}

// Deps bundles the local in-process services backing AppState.
type Deps struct {
	DataDir        string
	NoteOps        *noteops.Service
	BlobService    *blob.Service
	Broker         *events.Broker
	Settings       *config.DesktopSettingsStore
	ExternalSSEURL string // Optional SSE URL when sharing a running local Mote server
	OnInvalidate   func()
	Logger         *slog.Logger
}

// AppState is the central thread-safe native desktop state store.
// It connects directly to in-process noteops/blob/settings/broker services (zero HTTP latency),
// keeps an RWMutex-guarded workspace snapshot automatically synchronized via the event broker,
// persists UIPrefs to <data_dir>/ui_prefs.json, manages NavHistory, and caches CAS image bitmaps.
type AppState struct {
	dataDir        string
	noteOps        *noteops.Service
	blobSvc        *blob.Service
	broker         *events.Broker
	settings       *config.DesktopSettingsStore
	externalSSEURL string
	logger         *slog.Logger

	mu                        sync.RWMutex
	snapshot                  WorkspaceSnapshot
	noteIdx                   map[string]int
	folderIdx                 map[string]int
	wbIdx                     map[string]int
	dbIdx                     map[string]int
	hiddenNoteIdx             map[string]int
	hiddenFolderIdx           map[string]int
	hiddenWBIdx               map[string]int
	hiddenDBIdx               map[string]int
	tplIdx                    map[string]int
	prefs                     UIPrefs
	prefsVer                  atomic.Uint64
	invalidateListeners       map[uint64]func()
	scopedInvalidateListeners map[uint64]func(InvalidateScope, string)
	nextListenerID            uint64
	refreshListeners          map[uint64]func(WorkspaceSnapshot)
	nextRefreshID             uint64
	changeListeners           map[uint64]func(model.ChangeEvent)
	nextChangeID              uint64
	onPrefsSaveError          func(error)
	lastRefreshBrokerSeq      uint64
	inFlight                  *refreshFlight
	beforeGetWorkspace        func(startSeq uint64) // optional white-box test hook invoked outside locks

	invCoalesceMu       sync.Mutex // leaf lock; never acquire s.mu or invoke listeners while held
	invCoalesceTimer    *time.Timer
	invCoalesceArmed    bool
	invCoalesceClosed   bool
	invPendingAll       bool
	invPendingBitmapIdx int
	invPendingNoteWild  bool
	invPendingNoteCount int
	invPending          []invalidateEntry
	invPendingSet       map[invalidateEntry]struct{}

	history        *NavHistory
	bitmapCache    *BitmapCache
	bitmapReadyGen atomic.Uint64

	prefsMutateMu            sync.Mutex // serializes UpdatePrefs read-modify-write off s.mu; lock order: prefsMutateMu -> mu -> prefsMu
	prefsMu                  sync.Mutex // lock order: lifecycleMu -> mu -> prefsMu; prefsWriteMu -> prefsMu
	prefsWriteMu             sync.Mutex // serializes SaveUIPrefs disk and workspace_prefs writes so out-of-order writes never clobber newer prefs
	prefsWG                  sync.WaitGroup
	prefsTimer               *time.Timer
	prefsDBTimer             *time.Timer
	prefsPending             bool
	prefsPushDB              bool
	prefsDBNotBefore         time.Time
	prefsClosed              bool
	brokerLoopActive         atomic.Bool
	selfPrefPublishes        atomic.Int64
	prefsDir                 string
	prefsOps                 *noteops.Service
	prefsActiveOps           *noteops.Service
	prefsVal                 UIPrefs
	prefsSeq                 uint64
	prefsFlushed             uint64
	prefsSyncInitialized     bool
	prefsSkippedRemote       bool
	prefsSyncGen             uint64
	lastSyncedUIPrefs        UIPrefs
	lastKnownDBPrefs         map[string]string
	lastLocalShowHidden      bool
	hasLastKnownDBShowHidden bool
	lastKnownDBShowHidden    string

	lifecycleMu sync.Mutex
	started     bool
	closed      bool
	cancel      context.CancelFunc
	refreshCh   chan struct{}
	forceResync atomic.Bool
	wg          sync.WaitGroup
}

// New constructs an initialized AppState with persisted UIPrefs, NavHistory, and BitmapCache.
func New(deps Deps) *AppState {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}

	desktopSettings := config.DefaultDesktopSettings()
	if deps.Settings != nil {
		desktopSettings = deps.Settings.Get()
	}

	loadedPrefs := LoadUIPrefs(deps.DataDir)
	s := &AppState{
		dataDir:        strings.TrimSpace(deps.DataDir),
		noteOps:        deps.NoteOps,
		blobSvc:        deps.BlobService,
		broker:         deps.Broker,
		settings:       deps.Settings,
		externalSSEURL: strings.TrimSpace(deps.ExternalSSEURL),
		logger:         logger,
		snapshot: WorkspaceSnapshot{
			Notes:                    []noteops.NoteSummary{},
			Folders:                  []noteops.FolderInfo{},
			Whiteboards:              []model.WhiteboardSummary{},
			Templates:                []model.Template{},
			NoteTemplates:            []model.Template{},
			Databases:                []model.Database{},
			Properties:               []model.PropertyDefinition{},
			PropertyValues:           []model.NotePropertyValue{},
			Views:                    []model.View{},
			Tags:                     []noteops.TagInfo{},
			BacklinkCounts:           map[string]int{},
			AllBacklinkCounts:        map[string]int{},
			CommentCounts:            map[string]int{},
			HiddenNotes:              []noteops.NoteSummary{},
			HiddenFolders:            []noteops.FolderInfo{},
			HiddenWhiteboards:        []model.WhiteboardSummary{},
			HiddenDatabases:          []model.Database{},
			DeletedNotes:             []noteops.NoteSummary{},
			DeletedFolders:           []noteops.FolderInfo{},
			DeletedWhiteboards:       []model.WhiteboardSummary{},
			DeletedDatabases:         []model.Database{},
			DeletedHiddenNotes:       []noteops.NoteSummary{},
			DeletedHiddenFolders:     []noteops.FolderInfo{},
			DeletedHiddenWhiteboards: []model.WhiteboardSummary{},
			DeletedHiddenDatabases:   []model.Database{},
			DesktopSettings:          desktopSettings,
			WorkspacePrefs:           map[string]model.WorkspacePref{},
			PropsVerByDB:             map[string]uint64{},
			SchemaVerByDB:            map[string]uint64{},
		},
		prefs:                     loadedPrefs,
		prefsActiveOps:            deps.NoteOps,
		lastSyncedUIPrefs:         loadedPrefs.Clone(),
		lastLocalShowHidden:       desktopSettings.ShowHiddenInSidebar,
		invalidateListeners:       make(map[uint64]func()),
		scopedInvalidateListeners: make(map[uint64]func(InvalidateScope, string)),
		invPendingBitmapIdx:       -1,
		invPendingSet:             make(map[invalidateEntry]struct{}),
		refreshListeners:          make(map[uint64]func(WorkspaceSnapshot)),
		changeListeners:           make(map[uint64]func(model.ChangeEvent)),
		refreshCh:                 make(chan struct{}, 1),
	}

	if deps.OnInvalidate != nil {
		s.AddInvalidateListener(deps.OnInvalidate)
	}
	s.history = NewNavHistory(NavTarget{Kind: NavHome}, s.IsNavTargetValid)
	bc := NewBitmapCache(deps.BlobService, defaultBitmapCacheEntries, nil)
	bc.onReady = s.onBitmapReady
	s.bitmapCache = bc
	return s
}

// DataDir returns the configured local Mote data directory.
func (s *AppState) DataDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dataDir
}

// NoteOps returns the in-process noteops.Service (may be nil in deferred/mock states).
func (s *AppState) NoteOps() *noteops.Service {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.noteOps
}

// BlobService returns the in-process blob.Service (may be nil in deferred/mock states).
func (s *AppState) BlobService() *blob.Service {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.blobSvc
}

// Broker returns the in-process events.Broker.
func (s *AppState) Broker() *events.Broker {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.broker
}

// Settings returns the persisted DesktopSettingsStore.
func (s *AppState) Settings() *config.DesktopSettingsStore {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// History returns the navigation history stack.
func (s *AppState) History() *NavHistory {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.history
}

// ClearBitmapCache drops all cached image bitmaps and failure cooldowns so newly synced
// CAS blobs decode immediately on the next frame.
func (s *AppState) ClearBitmapCache() {
	s.mu.RLock()
	bc := s.bitmapCache
	s.mu.RUnlock()
	if bc != nil {
		bc.Clear()
	}
}

// ClearBitmapFailures clears negative decode cooldowns while preserving immutable SHA-256 bitmaps.
func (s *AppState) ClearBitmapFailures() {
	s.mu.RLock()
	bc := s.bitmapCache
	s.mu.RUnlock()
	if bc != nil {
		bc.ClearFailures()
	}
}

// BitmapGen returns the monotonically increasing count of completed async CAS bitmap decodes.
func (s *AppState) BitmapGen() uint64 {
	return s.bitmapReadyGen.Load()
}

func (s *AppState) onBitmapReady(sha string) {
	s.bitmapReadyGen.Add(1)
	s.InvalidateCoalesced(InvalidateBitmap, sha)
}

// SnapshotVersion returns the monotonically increasing version of the current WorkspaceSnapshot in O(1).
func (s *AppState) SnapshotVersion() uint64 {
	s.mu.RLock()
	v := s.snapshot.Version
	s.mu.RUnlock()
	return v
}

// PrefsVersion returns the monotonically increasing revision of UIPrefs (incremented whenever UIPrefs change).
func (s *AppState) PrefsVersion() uint64 {
	return s.prefsVer.Load()
}

// IncludesHidden reports whether the published base WorkspaceSnapshot currently includes hidden items.
func (s *AppState) IncludesHidden() bool {
	s.mu.RLock()
	inc := s.snapshot.IncludesHidden
	s.mu.RUnlock()
	return inc
}

func (s *AppState) lastRefreshSeq() uint64 {
	s.mu.RLock()
	seq := s.lastRefreshBrokerSeq
	s.mu.RUnlock()
	return seq
}

func buildSnapshotIndex(sn *WorkspaceSnapshot) snapshotIndex {
	idx := snapshotIndex{
		noteIdx:         make(map[string]int, len(sn.Notes)),
		folderIdx:       make(map[string]int, len(sn.Folders)),
		wbIdx:           make(map[string]int, len(sn.Whiteboards)),
		dbIdx:           make(map[string]int, len(sn.Databases)),
		hiddenNoteIdx:   make(map[string]int, len(sn.HiddenNotes)),
		hiddenFolderIdx: make(map[string]int, len(sn.HiddenFolders)),
		hiddenWBIdx:     make(map[string]int, len(sn.HiddenWhiteboards)),
		hiddenDBIdx:     make(map[string]int, len(sn.HiddenDatabases)),
		tplIdx:          make(map[string]int, len(sn.Templates)),
	}
	for i, n := range sn.Notes {
		idx.noteIdx[n.ID] = i
	}
	for i, f := range sn.Folders {
		idx.folderIdx[f.ID] = i
	}
	for i, wb := range sn.Whiteboards {
		idx.wbIdx[wb.ID] = i
	}
	for i, db := range sn.Databases {
		if db.DeletedAt == nil {
			idx.dbIdx[db.ID] = i
		}
	}
	for i, n := range sn.HiddenNotes {
		idx.hiddenNoteIdx[n.ID] = i
	}
	for i, f := range sn.HiddenFolders {
		idx.hiddenFolderIdx[f.ID] = i
	}
	for i, wb := range sn.HiddenWhiteboards {
		idx.hiddenWBIdx[wb.ID] = i
	}
	for i, db := range sn.HiddenDatabases {
		if db.DeletedAt == nil {
			idx.hiddenDBIdx[db.ID] = i
		}
	}
	for i, tpl := range sn.Templates {
		idx.tplIdx[tpl.ID] = i
	}
	return idx
}

func (s *AppState) applyIndexLocked(idx snapshotIndex) {
	s.noteIdx = idx.noteIdx
	s.folderIdx = idx.folderIdx
	s.wbIdx = idx.wbIdx
	s.dbIdx = idx.dbIdx
	s.hiddenNoteIdx = idx.hiddenNoteIdx
	s.hiddenFolderIdx = idx.hiddenFolderIdx
	s.hiddenWBIdx = idx.hiddenWBIdx
	s.hiddenDBIdx = idx.hiddenDBIdx
	s.tplIdx = idx.tplIdx
}

func ptrEqual[T comparable](a, b *T) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func trimPtr(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func noteSummaryEqual(a, b noteops.NoteSummary) bool {
	return a.ID == b.ID &&
		a.UpdatedAt == b.UpdatedAt &&
		a.Title == b.Title &&
		a.Excerpt == b.Excerpt &&
		a.ShortID == b.ShortID &&
		a.FolderPath == b.FolderPath &&
		a.DatabaseName == b.DatabaseName &&
		a.CoverBlobHash == b.CoverBlobHash &&
		a.Pinned == b.Pinned &&
		a.CreatedAt == b.CreatedAt &&
		a.Hidden == b.Hidden &&
		a.EffectiveHidden == b.EffectiveHidden &&
		ptrEqual(a.FolderID, b.FolderID) &&
		ptrEqual(a.DatabaseID, b.DatabaseID) &&
		ptrEqual(a.HiddenAt, b.HiddenAt) &&
		ptrEqual(a.DeletedAt, b.DeletedAt) &&
		slices.Equal(a.Tags, b.Tags)
}

func folderInfoEqual(a, b noteops.FolderInfo) bool {
	return a.ID == b.ID &&
		a.UpdatedAt == b.UpdatedAt &&
		a.Name == b.Name &&
		a.Icon == b.Icon &&
		a.SortOrder == b.SortOrder &&
		a.Path == b.Path &&
		a.Depth == b.Depth &&
		a.NoteCount == b.NoteCount &&
		a.CreatedAt == b.CreatedAt &&
		a.Hidden == b.Hidden &&
		a.EffectiveHidden == b.EffectiveHidden &&
		ptrEqual(a.ParentID, b.ParentID) &&
		ptrEqual(a.HiddenAt, b.HiddenAt) &&
		ptrEqual(a.DeletedAt, b.DeletedAt)
}

func whiteboardSummaryEqual(a, b model.WhiteboardSummary) bool {
	return a.ID == b.ID &&
		a.UpdatedAt == b.UpdatedAt &&
		a.Title == b.Title &&
		a.ThumbnailSVG == b.ThumbnailSVG &&
		a.Pinned == b.Pinned &&
		a.IsEmbedded == b.IsEmbedded &&
		a.ElementCount == b.ElementCount &&
		a.CreatedAt == b.CreatedAt &&
		a.Hidden == b.Hidden &&
		a.EffectiveHidden == b.EffectiveHidden &&
		ptrEqual(a.FolderID, b.FolderID) &&
		ptrEqual(a.HiddenAt, b.HiddenAt) &&
		ptrEqual(a.DeletedAt, b.DeletedAt) &&
		slices.Equal(a.AttachedNoteIDs, b.AttachedNoteIDs)
}

func databaseEqual(a, b model.Database) bool {
	return a.ID == b.ID &&
		a.UpdatedAt == b.UpdatedAt &&
		a.Name == b.Name &&
		a.Icon == b.Icon &&
		a.Description == b.Description &&
		a.SystemPropsJSON == b.SystemPropsJSON &&
		a.SortOrder == b.SortOrder &&
		a.CreatedAt == b.CreatedAt &&
		ptrEqual(a.FolderID, b.FolderID) &&
		ptrEqual(a.HiddenAt, b.HiddenAt) &&
		ptrEqual(a.DeletedAt, b.DeletedAt)
}

func propertyDefEqual(a, b model.PropertyDefinition) bool {
	return a.ID == b.ID &&
		a.UpdatedAt == b.UpdatedAt &&
		a.Name == b.Name &&
		a.Type == b.Type &&
		a.ConfigJSON == b.ConfigJSON &&
		a.SortOrder == b.SortOrder &&
		a.CreatedAt == b.CreatedAt &&
		ptrEqual(a.DatabaseID, b.DatabaseID) &&
		ptrEqual(a.DeletedAt, b.DeletedAt)
}

func notePropertyValueEqual(a, b model.NotePropertyValue) bool {
	return a.NoteID == b.NoteID &&
		a.PropertyID == b.PropertyID &&
		a.UpdatedAt == b.UpdatedAt &&
		a.ValueType == b.ValueType &&
		a.ValueJSON == b.ValueJSON &&
		ptrEqual(a.DeletedAt, b.DeletedAt)
}

func viewEqual(a, b model.View) bool {
	return a.ID == b.ID &&
		a.UpdatedAt == b.UpdatedAt &&
		a.Name == b.Name &&
		a.ViewType == b.ViewType &&
		a.FilterJSON == b.FilterJSON &&
		a.SortJSON == b.SortJSON &&
		a.VisiblePropsJSON == b.VisiblePropsJSON &&
		a.SortOrder == b.SortOrder &&
		a.CreatedAt == b.CreatedAt &&
		ptrEqual(a.DatabaseID, b.DatabaseID) &&
		ptrEqual(a.DeletedAt, b.DeletedAt)
}

func templateEqual(a, b model.Template) bool {
	return a.ID == b.ID &&
		a.UpdatedAt == b.UpdatedAt &&
		a.IsDefault == b.IsDefault &&
		a.Name == b.Name &&
		a.Icon == b.Icon &&
		a.Description == b.Description &&
		a.Scope == b.Scope &&
		a.TitlePattern == b.TitlePattern &&
		a.SortOrder == b.SortOrder &&
		a.CreatedAt == b.CreatedAt &&
		ptrEqual(a.DatabaseID, b.DatabaseID) &&
		ptrEqual(a.DeletedAt, b.DeletedAt) &&
		bytes.Equal(a.ContentJSON, b.ContentJSON) &&
		slices.Equal(a.Tags, b.Tags) &&
		maps.Equal(a.Properties, b.Properties)
}

func collectSnapshotDBIDs(sn *WorkspaceSnapshot) map[string]struct{} {
	ids := make(map[string]struct{}, len(sn.Databases)+len(sn.HiddenDatabases))
	for _, db := range sn.Databases {
		if db.ID != "" {
			ids[db.ID] = struct{}{}
		}
	}
	for _, db := range sn.HiddenDatabases {
		if db.ID != "" {
			ids[db.ID] = struct{}{}
		}
	}
	for _, p := range sn.Properties {
		if id := trimPtr(p.DatabaseID); id != "" {
			ids[id] = struct{}{}
		}
	}
	for _, v := range sn.Views {
		if id := trimPtr(v.DatabaseID); id != "" {
			ids[id] = struct{}{}
		}
	}
	for _, t := range sn.Templates {
		if id := trimPtr(t.DatabaseID); id != "" {
			ids[id] = struct{}{}
		}
	}
	for _, t := range sn.NoteTemplates {
		if id := trimPtr(t.DatabaseID); id != "" {
			ids[id] = struct{}{}
		}
	}
	return ids
}

func buildNoteDBMap(sn *WorkspaceSnapshot) map[string]string {
	total := len(sn.Notes) + len(sn.HiddenNotes) + len(sn.DeletedNotes) + len(sn.DeletedHiddenNotes)
	out := make(map[string]string, total)
	add := func(list []noteops.NoteSummary) {
		for _, n := range list {
			if id := trimPtr(n.DatabaseID); id != "" {
				out[n.ID] = id
			}
		}
	}
	add(sn.Notes)
	add(sn.HiddenNotes)
	add(sn.DeletedNotes)
	add(sn.DeletedHiddenNotes)
	return out
}

func buildPropDBMap(props []model.PropertyDefinition) map[string]string {
	out := make(map[string]string, len(props))
	for _, p := range props {
		if id := trimPtr(p.DatabaseID); id != "" {
			out[p.ID] = id
		}
	}
	return out
}

func diffPropsVerByDB(prev, next *WorkspaceSnapshot, ver uint64) map[string]uint64 {
	type pvKey struct{ noteID, propID string }
	prevNoteDB := buildNoteDBMap(prev)
	nextNoteDB := buildNoteDBMap(next)
	prevPropDB := buildPropDBMap(prev.Properties)
	nextPropDB := buildPropDBMap(next.Properties)

	resolvePrev := func(pv model.NotePropertyValue) string {
		if db := prevNoteDB[pv.NoteID]; db != "" {
			return db
		}
		if db := nextNoteDB[pv.NoteID]; db != "" {
			return db
		}
		if db := prevPropDB[pv.PropertyID]; db != "" {
			return db
		}
		return nextPropDB[pv.PropertyID]
	}
	resolveNext := func(pv model.NotePropertyValue) string {
		if db := nextNoteDB[pv.NoteID]; db != "" {
			return db
		}
		if db := prevNoteDB[pv.NoteID]; db != "" {
			return db
		}
		if db := nextPropDB[pv.PropertyID]; db != "" {
			return db
		}
		return prevPropDB[pv.PropertyID]
	}

	prevIdx := make(map[pvKey]int, len(prev.PropertyValues))
	for i, pv := range prev.PropertyValues {
		prevIdx[pvKey{pv.NoteID, pv.PropertyID}] = i
	}
	matched := make([]bool, len(prev.PropertyValues))
	dirty := make(map[string]struct{})
	mark := func(dbID string) {
		if dbID != "" {
			dirty[dbID] = struct{}{}
		}
	}

	for _, npv := range next.PropertyValues {
		k := pvKey{npv.NoteID, npv.PropertyID}
		if pi, ok := prevIdx[k]; ok {
			matched[pi] = true
			pdb := resolvePrev(prev.PropertyValues[pi])
			ndb := resolveNext(npv)
			if pdb != ndb || !notePropertyValueEqual(prev.PropertyValues[pi], npv) {
				mark(pdb)
				mark(ndb)
			}
		} else {
			mark(resolveNext(npv))
		}
	}
	for pi, ppv := range prev.PropertyValues {
		if !matched[pi] {
			mark(resolvePrev(ppv))
		}
	}
	if len(dirty) == 0 {
		limit := min(len(prev.PropertyValues), len(next.PropertyValues))
		for i := 0; i < limit; i++ {
			if !notePropertyValueEqual(prev.PropertyValues[i], next.PropertyValues[i]) {
				mark(resolvePrev(prev.PropertyValues[i]))
				mark(resolveNext(next.PropertyValues[i]))
			}
		}
	}
	if len(dirty) == 0 {
		return prev.PropsVerByDB
	}
	out := maps.Clone(prev.PropsVerByDB)
	if out == nil {
		out = make(map[string]uint64, len(dirty))
	}
	for dbID := range dirty {
		out[dbID] = ver
	}
	return out
}

func collectDirtySchemaDBs[T any](
	prev, next []T,
	getID func(T) string,
	getDB func(T) string,
	eq func(T, T) bool,
	globalBumpsAll bool,
	dirty map[string]struct{},
) bool {
	prevIdx := make(map[string]int, len(prev))
	for i, item := range prev {
		prevIdx[getID(item)] = i
	}
	matched := make([]bool, len(prev))
	bumpAll := false
	beforeLen := len(dirty)
	mark := func(dbID string) {
		if dbID == "" && globalBumpsAll {
			bumpAll = true
		}
		dirty[dbID] = struct{}{}
	}

	for _, item := range next {
		if pi, ok := prevIdx[getID(item)]; ok {
			matched[pi] = true
			if !eq(prev[pi], item) {
				pdb := getDB(prev[pi])
				ndb := getDB(item)
				mark(ndb)
				if pdb != ndb {
					mark(pdb)
				}
			}
		} else {
			mark(getDB(item))
		}
	}
	for pi, item := range prev {
		if !matched[pi] {
			mark(getDB(item))
		}
	}
	if !bumpAll && len(dirty) == beforeLen {
		limit := min(len(prev), len(next))
		for i := 0; i < limit; i++ {
			if !eq(prev[i], next[i]) {
				mark(getDB(prev[i]))
				mark(getDB(next[i]))
			}
		}
	}
	return bumpAll
}

func diffSchemaVerByDB(prev, next *WorkspaceSnapshot, propsSame, viewsSame, tplsSame, noteTplsSame bool, ver uint64) map[string]uint64 {
	dirty := make(map[string]struct{})
	bumpAll := false
	if !propsSame {
		if collectDirtySchemaDBs(
			prev.Properties, next.Properties,
			func(p model.PropertyDefinition) string { return p.ID },
			func(p model.PropertyDefinition) string { return trimPtr(p.DatabaseID) },
			propertyDefEqual,
			true,
			dirty,
		) {
			bumpAll = true
		}
	}
	if !viewsSame {
		if collectDirtySchemaDBs(
			prev.Views, next.Views,
			func(v model.View) string { return v.ID },
			func(v model.View) string { return trimPtr(v.DatabaseID) },
			viewEqual,
			true,
			dirty,
		) {
			bumpAll = true
		}
	}
	if !tplsSame {
		collectDirtySchemaDBs(
			prev.Templates, next.Templates,
			func(t model.Template) string { return t.ID },
			func(t model.Template) string { return trimPtr(t.DatabaseID) },
			templateEqual,
			false,
			dirty,
		)
	}
	if !noteTplsSame {
		collectDirtySchemaDBs(
			prev.NoteTemplates, next.NoteTemplates,
			func(t model.Template) string { return t.ID },
			func(t model.Template) string { return trimPtr(t.DatabaseID) },
			templateEqual,
			false,
			dirty,
		)
	}
	if bumpAll {
		dbIDs := collectSnapshotDBIDs(next)
		out := make(map[string]uint64, len(prev.SchemaVerByDB)+len(dbIDs)+1)
		for dbID := range prev.SchemaVerByDB {
			out[dbID] = ver
		}
		for dbID := range dbIDs {
			out[dbID] = ver
		}
		out[""] = ver
		return out
	}
	if len(dirty) == 0 {
		return prev.SchemaVerByDB
	}
	out := maps.Clone(prev.SchemaVerByDB)
	if out == nil {
		out = make(map[string]uint64, len(dirty))
	}
	for dbID := range dirty {
		out[dbID] = ver
	}
	return out
}

// assignDomainVersions populates next's monotonic per-domain version counters relative to prev.
// Unchanged domains reuse prev's exact counter values and immutable per-DB map references with
// zero heap allocations. Callers should run this outside s.mu whenever preparing a snapshot.
func assignDomainVersions(prev, next *WorkspaceSnapshot, forceAll bool) {
	ver := next.Version
	if prev == nil || prev.Version == 0 || forceAll || prev.IncludesHidden != next.IncludesHidden {
		next.NotesVer = ver
		next.FoldersVer = ver
		next.WhiteboardsVer = ver
		next.DatabasesVer = ver
		next.PropsVer = ver
		next.TagsVer = ver
		next.SettingsVer = ver
		dbIDs := collectSnapshotDBIDs(next)
		propsByDB := make(map[string]uint64, len(dbIDs))
		schemaByDB := make(map[string]uint64, len(dbIDs))
		for dbID := range dbIDs {
			propsByDB[dbID] = ver
			schemaByDB[dbID] = ver
		}
		next.PropsVerByDB = propsByDB
		next.SchemaVerByDB = schemaByDB
		return
	}

	if slices.EqualFunc(prev.Notes, next.Notes, noteSummaryEqual) &&
		slices.EqualFunc(prev.HiddenNotes, next.HiddenNotes, noteSummaryEqual) &&
		slices.EqualFunc(prev.DeletedNotes, next.DeletedNotes, noteSummaryEqual) &&
		slices.EqualFunc(prev.DeletedHiddenNotes, next.DeletedHiddenNotes, noteSummaryEqual) &&
		maps.Equal(prev.BacklinkCounts, next.BacklinkCounts) &&
		maps.Equal(prev.AllBacklinkCounts, next.AllBacklinkCounts) &&
		maps.Equal(prev.CommentCounts, next.CommentCounts) {
		next.NotesVer = prev.NotesVer
	} else {
		next.NotesVer = ver
	}

	if slices.EqualFunc(prev.Folders, next.Folders, folderInfoEqual) &&
		slices.EqualFunc(prev.HiddenFolders, next.HiddenFolders, folderInfoEqual) &&
		slices.EqualFunc(prev.DeletedFolders, next.DeletedFolders, folderInfoEqual) &&
		slices.EqualFunc(prev.DeletedHiddenFolders, next.DeletedHiddenFolders, folderInfoEqual) {
		next.FoldersVer = prev.FoldersVer
	} else {
		next.FoldersVer = ver
	}

	if slices.EqualFunc(prev.Whiteboards, next.Whiteboards, whiteboardSummaryEqual) &&
		slices.EqualFunc(prev.HiddenWhiteboards, next.HiddenWhiteboards, whiteboardSummaryEqual) &&
		slices.EqualFunc(prev.DeletedWhiteboards, next.DeletedWhiteboards, whiteboardSummaryEqual) &&
		slices.EqualFunc(prev.DeletedHiddenWhiteboards, next.DeletedHiddenWhiteboards, whiteboardSummaryEqual) {
		next.WhiteboardsVer = prev.WhiteboardsVer
	} else {
		next.WhiteboardsVer = ver
	}

	primaryDBSame := (prev.Database == nil) == (next.Database == nil) &&
		(prev.Database == nil || databaseEqual(*prev.Database, *next.Database))
	if primaryDBSame &&
		slices.EqualFunc(prev.Databases, next.Databases, databaseEqual) &&
		slices.EqualFunc(prev.HiddenDatabases, next.HiddenDatabases, databaseEqual) &&
		slices.EqualFunc(prev.DeletedDatabases, next.DeletedDatabases, databaseEqual) &&
		slices.EqualFunc(prev.DeletedHiddenDatabases, next.DeletedHiddenDatabases, databaseEqual) {
		next.DatabasesVer = prev.DatabasesVer
	} else {
		next.DatabasesVer = ver
	}

	if slices.Equal(prev.Tags, next.Tags) {
		next.TagsVer = prev.TagsVer
	} else {
		next.TagsVer = ver
	}

	if prev.DesktopSettings == next.DesktopSettings && maps.Equal(prev.WorkspacePrefs, next.WorkspacePrefs) {
		next.SettingsVer = prev.SettingsVer
	} else {
		next.SettingsVer = ver
	}

	if slices.EqualFunc(prev.PropertyValues, next.PropertyValues, notePropertyValueEqual) {
		next.PropsVer = prev.PropsVer
		next.PropsVerByDB = prev.PropsVerByDB
	} else {
		next.PropsVer = ver
		next.PropsVerByDB = diffPropsVerByDB(prev, next, ver)
	}

	propsSame := slices.EqualFunc(prev.Properties, next.Properties, propertyDefEqual)
	viewsSame := slices.EqualFunc(prev.Views, next.Views, viewEqual)
	tplsSame := slices.EqualFunc(prev.Templates, next.Templates, templateEqual)
	noteTplsSame := slices.EqualFunc(prev.NoteTemplates, next.NoteTemplates, templateEqual)
	if propsSame && viewsSame && tplsSame && noteTplsSame {
		next.SchemaVerByDB = prev.SchemaVerByDB
	} else {
		next.SchemaVerByDB = diffSchemaVerByDB(prev, next, propsSame, viewsSame, tplsSame, noteTplsSame, ver)
	}
}

// Rebind atomically switches AppState to a newly opened workspace (or activates a previously
// deferred first-run state) without tearing down window invalidation or change subscriptions.
// Existing broker/SSE background loops are stopped cleanly, services/prefs/history/caches are
// swapped, loops are restarted if AppState was already started, and a synchronous refresh runs.
func (s *AppState) Rebind(deps Deps) error {
	s.lifecycleMu.Lock()
	if s.closed {
		s.lifecycleMu.Unlock()
		return errors.New("app state is closed")
	}
	wasStarted := s.started
	prevCancel := s.cancel
	if wasStarted {
		s.cancel = nil
		s.started = false
	}
	s.lifecycleMu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	s.wg.Wait()
	s.prefsWG.Wait()

	// Flush any pending debounced prefs belonging to the outgoing workspace before reading nextDir.
	if err := s.FlushPrefs(); err != nil {
		s.log().Warn("flush ui prefs before rebind failed", "error", err)
	}

	desktopSettings := config.DefaultDesktopSettings()
	if deps.Settings != nil {
		desktopSettings = deps.Settings.Get()
	}
	nextDir := strings.TrimSpace(deps.DataDir)
	nextPrefs := LoadUIPrefs(nextDir)
	nextHistory := NewNavHistory(NavTarget{Kind: NavHome}, s.IsNavTargetValid)
	nextBitmapCache := NewBitmapCache(deps.BlobService, defaultBitmapCacheEntries, nil)
	nextBitmapCache.onReady = s.onBitmapReady
	nextSnap := WorkspaceSnapshot{
		Notes:                    []noteops.NoteSummary{},
		Folders:                  []noteops.FolderInfo{},
		Whiteboards:              []model.WhiteboardSummary{},
		Templates:                []model.Template{},
		NoteTemplates:            []model.Template{},
		Databases:                []model.Database{},
		Properties:               []model.PropertyDefinition{},
		PropertyValues:           []model.NotePropertyValue{},
		Views:                    []model.View{},
		Tags:                     []noteops.TagInfo{},
		BacklinkCounts:           map[string]int{},
		AllBacklinkCounts:        map[string]int{},
		CommentCounts:            map[string]int{},
		HiddenNotes:              []noteops.NoteSummary{},
		HiddenFolders:            []noteops.FolderInfo{},
		HiddenWhiteboards:        []model.WhiteboardSummary{},
		HiddenDatabases:          []model.Database{},
		DeletedNotes:             []noteops.NoteSummary{},
		DeletedFolders:           []noteops.FolderInfo{},
		DeletedWhiteboards:       []model.WhiteboardSummary{},
		DeletedDatabases:         []model.Database{},
		DeletedHiddenNotes:       []noteops.NoteSummary{},
		DeletedHiddenFolders:     []noteops.FolderInfo{},
		DeletedHiddenWhiteboards: []model.WhiteboardSummary{},
		DeletedHiddenDatabases:   []model.Database{},
		DesktopSettings:          desktopSettings,
		WorkspacePrefs:           map[string]model.WorkspacePref{},
	}
	nextIdx := buildSnapshotIndex(&nextSnap)

	var stalePrefsDir string
	var stalePrefsVal UIPrefs
	var stalePrefsSeq uint64
	var stalePrefsOps *noteops.Service
	var stalePrefsPushDB bool
	var staleLastSynced UIPrefs

	s.mu.Lock()
	oldBitmapCache := s.bitmapCache
	s.dataDir = nextDir
	s.noteOps = deps.NoteOps
	s.blobSvc = deps.BlobService
	s.broker = deps.Broker
	s.lastRefreshBrokerSeq = 0
	s.inFlight = nil
	s.forceResync.Store(false)
	if deps.Settings != nil {
		s.settings = deps.Settings
	}
	s.externalSSEURL = strings.TrimSpace(deps.ExternalSSEURL)
	if deps.Logger != nil {
		s.logger = deps.Logger
	}
	prevSnap := s.snapshot
	nextSnap.Version = prevSnap.Version + 1
	assignDomainVersions(&prevSnap, &nextSnap, true)
	s.snapshot = nextSnap
	if !uiPrefsEqual(s.prefs, nextPrefs) {
		s.prefsVer.Add(1)
	}
	s.prefs = nextPrefs
	s.history = nextHistory
	s.bitmapCache = nextBitmapCache
	s.prefsMu.Lock()
	if s.prefsTimer != nil {
		s.prefsTimer.Stop()
	}
	if s.prefsDBTimer != nil {
		s.prefsDBTimer.Stop()
		s.prefsDBTimer = nil
	}
	if (s.prefsPending && s.prefsSeq > s.prefsFlushed) || s.prefsPushDB {
		stalePrefsDir = s.prefsDir
		stalePrefsVal = s.prefsVal
		stalePrefsSeq = s.prefsSeq
		stalePrefsOps = s.prefsOps
		stalePrefsPushDB = s.prefsPushDB
		staleLastSynced = s.lastSyncedUIPrefs
		s.prefsFlushed = s.prefsSeq
		s.prefsPending = false
	}
	s.prefsPushDB = false
	s.prefsDBNotBefore = time.Time{}
	s.prefsOps = nil
	s.prefsActiveOps = deps.NoteOps
	s.prefsSyncInitialized = false
	s.prefsSkippedRemote = false
	s.prefsSyncGen++
	s.lastSyncedUIPrefs = nextPrefs.Clone()
	s.lastKnownDBPrefs = nil
	s.lastLocalShowHidden = desktopSettings.ShowHiddenInSidebar
	s.hasLastKnownDBShowHidden = false
	s.lastKnownDBShowHidden = ""
	s.prefsMu.Unlock()
	s.applyIndexLocked(nextIdx)
	s.mu.Unlock()

	if stalePrefsDir != "" || (stalePrefsPushDB && stalePrefsOps != nil) {
		s.flushStaleRebindPrefs(stalePrefsDir, stalePrefsVal, stalePrefsSeq, stalePrefsOps, stalePrefsPushDB, staleLastSynced)
	}

	if oldBitmapCache != nil {
		oldBitmapCache.Close()
	}

	if wasStarted {
		s.Start(context.Background())
	}
	return s.Refresh(context.Background())
}

// ApplyTheme synchronizes the current UIPrefs into internal/theme and returns whether dark mode is active.
func (s *AppState) ApplyTheme(c *ui.Context) bool {
	return s.Prefs().ApplyToTheme(c)
}

// SetOnInvalidate replaces all invalidate listeners with a single primary callback (or clears them if nil).
func (s *AppState) SetOnInvalidate(fn func()) {
	s.mu.Lock()
	clear(s.invalidateListeners)
	if fn != nil {
		s.nextListenerID++
		s.invalidateListeners[s.nextListenerID] = fn
	}
	s.mu.Unlock()
}

// AddInvalidateListener registers a window repaint callback and returns an unsubscribe function.
func (s *AppState) AddInvalidateListener(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextListenerID++
	id := s.nextListenerID
	s.invalidateListeners[id] = fn
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		delete(s.invalidateListeners, id)
		s.mu.Unlock()
	}
}

// AddScopedInvalidateListener registers a window/topic-scoped repaint callback and returns an
// unsubscribe function. Callbacks always run outside internal locks.
func (s *AppState) AddScopedInvalidateListener(fn func(scope InvalidateScope, targetID string)) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextListenerID++
	id := s.nextListenerID
	s.scopedInvalidateListeners[id] = fn
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		delete(s.scopedInvalidateListeners, id)
		s.mu.Unlock()
	}
}

// Invalidate notifies all registered MyGo windows to redraw (dispatched as InvalidateAll).
// Safe from any goroutine.
func (s *AppState) Invalidate() {
	s.InvalidateScoped(InvalidateAll, "")
}

// InvalidateScoped notifies scoped listeners with (scope, targetID) and fires each legacy
// AddInvalidateListener callback once. Safe from any goroutine.
func (s *AppState) InvalidateScoped(scope InvalidateScope, targetID string) {
	s.dispatchScopes(invalidateEntry{scope: scope, targetID: targetID})
}

// InvalidateCoalesced merges rapid redraw bursts over a 12ms leading-edge window into a single
// scoped delivery pass (firing each legacy AddInvalidateListener callback at most once per burst).
func (s *AppState) InvalidateCoalesced(scope InvalidateScope, targetID string) {
	s.invCoalesceMu.Lock()
	if s.invCoalesceClosed {
		s.invCoalesceMu.Unlock()
		return
	}
	if s.invPendingSet == nil {
		s.invPendingSet = make(map[invalidateEntry]struct{})
		s.invPendingBitmapIdx = -1
	}
	switch scope {
	case InvalidateAll:
		if !s.invPendingAll {
			s.invPendingAll = true
			kept := s.invPending[:0]
			s.invPendingBitmapIdx = -1
			s.invPendingNoteWild = false
			s.invPendingNoteCount = 0
			for _, e := range s.invPending {
				if e.scope == InvalidateAppearance || e.scope == InvalidateBitmap {
					if e.scope == InvalidateBitmap {
						s.invPendingBitmapIdx = len(kept)
					}
					kept = append(kept, e)
				} else {
					delete(s.invPendingSet, e)
				}
			}
			allEntry := invalidateEntry{scope: InvalidateAll}
			kept = append(kept, allEntry)
			s.invPending = kept
			s.invPendingSet[allEntry] = struct{}{}
		}
	case InvalidateBitmap:
		if s.invPendingBitmapIdx >= 0 {
			if s.invPending[s.invPendingBitmapIdx].targetID != targetID {
				delete(s.invPendingSet, s.invPending[s.invPendingBitmapIdx])
				wild := invalidateEntry{scope: InvalidateBitmap}
				s.invPending[s.invPendingBitmapIdx] = wild
				s.invPendingSet[wild] = struct{}{}
			}
		} else {
			entry := invalidateEntry{scope: InvalidateBitmap, targetID: targetID}
			s.invPendingBitmapIdx = len(s.invPending)
			s.invPending = append(s.invPending, entry)
			s.invPendingSet[entry] = struct{}{}
		}
	case InvalidateNote:
		if s.invPendingAll || s.invPendingNoteWild {
			break
		}
		entry := invalidateEntry{scope: InvalidateNote, targetID: targetID}
		if targetID == "" {
			s.collapsePendingNotesLocked()
			break
		}
		if _, exists := s.invPendingSet[entry]; !exists {
			if s.invPendingNoteCount >= maxCoalescedNoteTargets {
				s.collapsePendingNotesLocked()
				break
			}
			s.invPendingSet[entry] = struct{}{}
			s.invPending = append(s.invPending, entry)
			s.invPendingNoteCount++
		}
	default:
		if s.invPendingAll && (scope == InvalidateMain || scope == InvalidateQuickNote) {
			break
		}
		entry := invalidateEntry{scope: scope, targetID: targetID}
		if _, exists := s.invPendingSet[entry]; !exists {
			s.invPendingSet[entry] = struct{}{}
			s.invPending = append(s.invPending, entry)
		}
	}
	if !s.invCoalesceArmed {
		s.invCoalesceArmed = true
		if s.invCoalesceTimer == nil {
			s.invCoalesceTimer = time.AfterFunc(invalidateCoalesceWindow, s.flushCoalescedInvalidations)
		} else {
			s.invCoalesceTimer.Reset(invalidateCoalesceWindow)
		}
	}
	s.invCoalesceMu.Unlock()
}

func (s *AppState) collapsePendingNotesLocked() {
	s.invPendingNoteWild = true
	s.invPendingNoteCount = 0
	kept := s.invPending[:0]
	s.invPendingBitmapIdx = -1
	for _, e := range s.invPending {
		if e.scope == InvalidateNote {
			delete(s.invPendingSet, e)
			continue
		}
		if e.scope == InvalidateBitmap {
			s.invPendingBitmapIdx = len(kept)
		}
		kept = append(kept, e)
	}
	wild := invalidateEntry{scope: InvalidateNote}
	kept = append(kept, wild)
	s.invPending = kept
	s.invPendingSet[wild] = struct{}{}
}

func (s *AppState) flushCoalescedInvalidations() {
	s.invCoalesceMu.Lock()
	if s.invCoalesceClosed || (!s.invCoalesceArmed && len(s.invPending) == 0) {
		s.invCoalesceArmed = false
		s.invCoalesceMu.Unlock()
		return
	}
	entries := s.invPending
	s.invPending = nil
	clear(s.invPendingSet)
	s.invPendingAll = false
	s.invPendingBitmapIdx = -1
	s.invPendingNoteWild = false
	s.invPendingNoteCount = 0
	s.invCoalesceArmed = false
	s.invCoalesceMu.Unlock()

	s.dispatchScopes(entries...)
}

func (s *AppState) dispatchScopes(entries ...invalidateEntry) {
	if len(entries) == 0 {
		return
	}
	s.mu.RLock()
	var legacy []func()
	if len(s.invalidateListeners) > 0 {
		legacy = make([]func(), 0, len(s.invalidateListeners))
		for _, fn := range s.invalidateListeners {
			legacy = append(legacy, fn)
		}
	}
	var scoped []func(InvalidateScope, string)
	if len(s.scopedInvalidateListeners) > 0 {
		scoped = make([]func(InvalidateScope, string), 0, len(s.scopedInvalidateListeners))
		for _, fn := range s.scopedInvalidateListeners {
			scoped = append(scoped, fn)
		}
	}
	s.mu.RUnlock()

	for _, fn := range scoped {
		for _, entry := range entries {
			fn(entry.scope, entry.targetID)
		}
	}
	for _, fn := range legacy {
		fn()
	}
}

// AddRefreshListener registers a callback invoked after Refresh commits a new WorkspaceSnapshot.
// Callbacks run outside internal locks so listeners can safely call AppState or window methods
// without lock inversion. Returns an unsubscribe function.
func (s *AppState) AddRefreshListener(fn func(WorkspaceSnapshot)) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextRefreshID++
	id := s.nextRefreshID
	s.refreshListeners[id] = fn
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		delete(s.refreshListeners, id)
		s.mu.Unlock()
	}
}

func (s *AppState) notifyRefresh(snap WorkspaceSnapshot) {
	s.mu.RLock()
	if len(s.refreshListeners) == 0 {
		s.mu.RUnlock()
		return
	}
	listeners := make([]func(WorkspaceSnapshot), 0, len(s.refreshListeners))
	for _, fn := range s.refreshListeners {
		listeners = append(listeners, fn)
	}
	s.mu.RUnlock()

	for _, fn := range listeners {
		fn(snap)
	}
}

// SetOnPrefsSaveError registers a callback invoked outside internal locks when an asynchronous
// debounced UIPrefs disk write fails. Passing nil clears the callback.
func (s *AppState) SetOnPrefsSaveError(fn func(error)) {
	s.mu.Lock()
	s.onPrefsSaveError = fn
	s.mu.Unlock()
}

func (s *AppState) notifyPrefsSaveError(err error) {
	if err == nil {
		return
	}
	s.mu.RLock()
	fn := s.onPrefsSaveError
	s.mu.RUnlock()
	if fn != nil {
		fn(err)
	}
}

// SubscribeChanges registers a listener for ChangeEvents (from in-process broker or external SSE).
func (s *AppState) SubscribeChanges(fn func(model.ChangeEvent)) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextChangeID++
	id := s.nextChangeID
	s.changeListeners[id] = fn
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		delete(s.changeListeners, id)
		s.mu.Unlock()
	}
}

func (s *AppState) notifyChange(ev model.ChangeEvent) {
	s.mu.RLock()
	listeners := make([]func(model.ChangeEvent), 0, len(s.changeListeners))
	for _, fn := range s.changeListeners {
		listeners = append(listeners, fn)
	}
	s.mu.RUnlock()

	for _, fn := range listeners {
		fn(ev)
	}
}

// Start launches background refresh coalescing and real-time event broker / SSE synchronization.
// Safe to call once; subsequent calls are no-ops. Call Close() on shutdown.
func (s *AppState) Start(parent context.Context) {
	if parent == nil {
		parent = context.Background()
	}

	s.lifecycleMu.Lock()
	if s.started || s.closed {
		s.lifecycleMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	s.started = true

	// 1. Coalesced workspace refresh loop
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.refreshLoop(ctx)
	}()

	// 2. In-process event broker subscription (zero-latency local & embedded HTTP/MCP sync)
	s.mu.RLock()
	broker := s.broker
	extSSEURL := s.externalSSEURL
	s.mu.RUnlock()

	var subBrokerSeq uint64
	if broker != nil {
		ch, unsub := broker.Subscribe()
		subBrokerSeq = broker.Seq()
		s.selfPrefPublishes.Store(0)
		s.brokerLoopActive.Store(true)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.brokerLoopActive.Store(false)
			defer unsub()
			for {
				select {
				case <-ctx.Done():
					return
				case ev, ok := <-ch:
					if !ok {
						return
					}
					if ev.Entity == "workspace" && ev.Action == "sync" {
						s.ClearBitmapFailures()
					}
					s.notifyChange(ev)
					if ev.Entity == "workspace" && ev.ID == "prefs" && ev.Action == "upsert" && s.consumeSelfPrefPublish() {
						continue
					}
					force := ev.Entity == "workspace" && (ev.Action == "sync" || ev.Action == "resync")
					s.scheduleBrokerRefresh(force)
				}
			}
		}()
	}

	// 3. Optional external SSE stream subscription (when sharing an existing local Mote server)
	if extSSEURL != "" {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.externalSSELoop(ctx, extSSEURL)
		}()
	}

	s.lifecycleMu.Unlock()

	// Kick off initial snapshot load unless a synchronous Refresh already loaded a snapshot with
	// no broker events published between Refresh start and Subscribe completion (and no external SSE).
	s.mu.RLock()
	snapVer := s.snapshot.Version
	lastSeq := s.lastRefreshBrokerSeq
	sameBroker := s.broker == broker
	s.mu.RUnlock()
	if !(snapVer > 0 && extSSEURL == "" && (broker == nil || (sameBroker && subBrokerSeq == lastSeq))) {
		s.RefreshAsync()
	}
}

// Close terminates all background loops, synchronously flushes any pending debounced UIPrefs,
// and shuts down bitmap decoders, waiting for them to exit.
func (s *AppState) Close() {
	s.lifecycleMu.Lock()
	if s.closed {
		s.lifecycleMu.Unlock()
		return
	}
	s.closed = true
	cancel := s.cancel
	s.lifecycleMu.Unlock()

	s.invCoalesceMu.Lock()
	s.invCoalesceClosed = true
	s.invCoalesceArmed = false
	if s.invCoalesceTimer != nil {
		s.invCoalesceTimer.Stop()
		s.invCoalesceTimer = nil
	}
	s.invPending = nil
	clear(s.invPendingSet)
	s.invPendingAll = false
	s.invPendingBitmapIdx = -1
	s.invPendingNoteWild = false
	s.invPendingNoteCount = 0
	s.invCoalesceMu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.wg.Wait()

	s.prefsMu.Lock()
	s.prefsClosed = true
	if s.prefsTimer != nil {
		s.prefsTimer.Stop()
	}
	if s.prefsDBTimer != nil {
		s.prefsDBTimer.Stop()
		s.prefsDBTimer = nil
	}
	s.prefsMu.Unlock()
	s.prefsWG.Wait()
	if err := s.FlushPrefs(); err != nil {
		s.log().Warn("flush ui prefs on close failed", "error", err)
	}

	s.mu.Lock()
	clear(s.refreshListeners)
	bc := s.bitmapCache
	s.mu.Unlock()
	if bc != nil {
		bc.Close()
	}
}

func (s *AppState) log() *slog.Logger {
	s.mu.RLock()
	l := s.logger
	s.mu.RUnlock()
	if l == nil {
		return slog.Default()
	}
	return l
}

func (s *AppState) refreshLoop(ctx context.Context) {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.refreshCh:
		}

		// Coalesce rapid bursts (e.g. autosave + broker events or EmptyTrash) into a single Refresh.
		if timer == nil {
			timer = time.NewTimer(refreshCoalesceWindow)
		} else {
			timer.Reset(refreshCoalesceWindow)
		}
	coalesce:
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.refreshCh:
				// Drain extra signals arriving during the coalescing window.
			case <-timer.C:
				break coalesce
			}
		}
		// Drain any signal queued right as the timer elapsed.
		select {
		case <-s.refreshCh:
		default:
		}

		forced := s.forceResync.Swap(false)
		s.mu.RLock()
		broker := s.broker
		extSSEURL := s.externalSSEURL
		lastSeq := s.lastRefreshBrokerSeq
		snapVer := s.snapshot.Version
		s.mu.RUnlock()
		if !forced && snapVer > 0 && broker != nil && extSSEURL == "" && broker.Seq() <= lastSeq {
			continue
		}

		if err := s.refresh(ctx, forced); err != nil && ctx.Err() == nil {
			s.log().Warn("native workspace refresh failed", "error", err)
		}
	}
}

func (s *AppState) externalSSELoop(ctx context.Context, sseURL string) {
	client := &http.Client{}
	backoff := 300 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}
		err := s.consumeExternalSSEOnce(ctx, client, sseURL)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.logger.Debug("external SSE stream disconnected; retrying", "url", sseURL, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 3*time.Second {
			backoff *= 2
		}
	}
}

func (s *AppState) consumeExternalSSEOnce(ctx context.Context, client *http.Client, sseURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sseURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "" {
			continue
		}
		var ev model.ChangeEvent
		if json.Unmarshal([]byte(raw), &ev) == nil && ev.Entity != "" {
			if ev.Entity == "workspace" && ev.Action == "sync" {
				s.ClearBitmapFailures()
			}
			s.notifyChange(ev)
			if ev.Entity == "workspace" && ev.ID == "prefs" && ev.Action == "upsert" && s.consumeSelfPrefPublish() {
				continue
			}
			s.ForceRefreshAsync()
		}
	}
	return scanner.Err()
}

// RefreshAsync schedules a non-blocking coalesced workspace refresh.
// Explicit calls force a reload even when the local broker sequence matches the last committed snapshot.
// If Start() has not been called, it launches a tracked background refresh goroutine.
func (s *AppState) RefreshAsync() {
	s.ForceRefreshAsync()
}

// ForceRefreshAsync marks the next coalesced workspace refresh as mandatory (bypassing broker
// sequence deduplication) and schedules it without blocking.
func (s *AppState) ForceRefreshAsync() {
	s.scheduleBrokerRefresh(true)
}

func (s *AppState) scheduleBrokerRefresh(force bool) {
	if force {
		s.forceResync.Store(true)
	}
	s.lifecycleMu.Lock()
	started := s.started
	closed := s.closed
	if closed {
		s.lifecycleMu.Unlock()
		return
	}
	if started {
		s.lifecycleMu.Unlock()
		select {
		case s.refreshCh <- struct{}{}:
		default:
			// A refresh is already queued; coalescing avoids redundant work.
		}
		return
	}
	s.wg.Add(1)
	s.lifecycleMu.Unlock()
	go func() {
		defer s.wg.Done()
		_ = s.refresh(context.Background(), force)
	}()
}

func (s *AppState) scheduleBrokerRefreshIfStarted(force bool) {
	if force {
		s.forceResync.Store(true)
	}
	s.lifecycleMu.Lock()
	started := s.started && !s.closed
	s.lifecycleMu.Unlock()
	if started {
		select {
		case s.refreshCh <- struct{}{}:
		default:
		}
	}
}

func (s *AppState) drainRefreshChIfCaughtUp(broker *events.Broker, extSSEURL string, startSeq uint64) {
	if broker == nil || extSSEURL != "" || s.forceResync.Load() || startSeq < broker.Seq() {
		return
	}
	select {
	case <-s.refreshCh:
	default:
	}
}

// Refresh synchronously reloads the complete workspace snapshot from noteops.Service and
// DesktopSettingsStore, coalescing compatible concurrent in-flight loads, building lookup
// indexes off-lock, discarding stale sequence reloads, committing atomically, and calling Invalidate().
func (s *AppState) Refresh(ctx context.Context) error {
	return s.refresh(ctx, false)
}

func (s *AppState) refresh(ctx context.Context, bypassSeqFence bool) error {
	if ctx == nil {
		ctx = context.Background()
	}

	for {
		s.mu.RLock()
		settingsStore := s.settings
		noteOps := s.noteOps
		broker := s.broker
		extSSEURL := s.externalSSEURL
		incHidden := s.snapshot.IncludesHidden
		beforeHook := s.beforeGetWorkspace
		s.mu.RUnlock()

		s.prefsMu.Lock()
		startPrefsGen := s.prefsSyncGen
		s.prefsMu.Unlock()

		// Capture broker seq BEFORE GetWorkspace so any event published concurrently during startup
		// between Refresh() and Start()'s broker.Subscribe() forces a catch-up refresh.
		startBrokerSeq := broker.Seq()

		desktopSettings := config.DefaultDesktopSettings()
		if settingsStore != nil {
			desktopSettings = settingsStore.Get()
		}

		if noteOps == nil {
			s.mu.Lock()
			if s.noteOps != nil || s.broker != broker {
				s.mu.Unlock()
				return nil
			}
			if s.broker != nil && s.externalSSEURL == "" && startBrokerSeq < s.lastRefreshBrokerSeq && !bypassSeqFence {
				s.mu.Unlock()
				return nil
			}
			prev := s.snapshot
			next := prev
			next.DesktopSettings = desktopSettings
			next.Version = prev.Version + 1
			next.Loading = s.inFlight != nil
			next.LastError = ""
			assignDomainVersions(&prev, &next, false)
			next.hiddenMerged = newHiddenMergedCache(&next)
			s.snapshot = next
			if s.broker == broker && startBrokerSeq > s.lastRefreshBrokerSeq {
				s.lastRefreshBrokerSeq = startBrokerSeq
			}
			committed := s.snapshot
			s.mu.Unlock()
			s.drainRefreshChIfCaughtUp(broker, extSSEURL, startBrokerSeq)
			s.notifyRefresh(committed)
			s.Invalidate()
			return nil
		}

		s.mu.Lock()
		if s.noteOps != noteOps || s.broker != broker || s.externalSSEURL != extSSEURL {
			s.mu.Unlock()
			continue
		}
		if !bypassSeqFence && extSSEURL == "" && s.inFlight != nil {
			f := s.inFlight
			if f.noteOps == noteOps &&
				f.broker == broker &&
				f.settingsStore == settingsStore &&
				f.desktopSettings == desktopSettings &&
				f.incHidden == incHidden &&
				f.startSeq >= startBrokerSeq {
				s.mu.Unlock()
				select {
				case <-f.done:
					if f.err != nil && (errors.Is(f.err, context.Canceled) || errors.Is(f.err, context.DeadlineExceeded)) && ctx.Err() == nil {
						continue
					}
					return f.err
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		flight := &refreshFlight{
			noteOps:         noteOps,
			broker:          broker,
			settingsStore:   settingsStore,
			desktopSettings: desktopSettings,
			incHidden:       incHidden,
			startSeq:        startBrokerSeq,
			done:            make(chan struct{}),
		}
		s.inFlight = flight
		if !s.snapshot.Loading {
			s.snapshot.Loading = true
			s.snapshot.hiddenMerged = newHiddenMergedCache(&s.snapshot)
		}
		s.mu.Unlock()

		return s.runRefreshFlight(ctx, flight, startPrefsGen, bypassSeqFence, beforeHook)
	}
}

func (s *AppState) runRefreshFlight(
	ctx context.Context,
	flight *refreshFlight,
	startPrefsGen uint64,
	bypassSeqFence bool,
	beforeHook func(startSeq uint64),
) (retErr error) {
	defer func() {
		s.mu.Lock()
		if s.inFlight == flight {
			s.inFlight = nil
			if s.snapshot.Loading {
				s.snapshot.Loading = false
				s.snapshot.hiddenMerged = newHiddenMergedCache(&s.snapshot)
			}
		}
		s.mu.Unlock()
		flight.err = retErr
		close(flight.done)
	}()

	settingsStore := flight.settingsStore
	noteOps := flight.noteOps
	broker := flight.broker
	startBrokerSeq := flight.startSeq
	desktopSettings := flight.desktopSettings

	if beforeHook != nil {
		beforeHook(startBrokerSeq)
	}

	ws, err := noteOps.GetWorkspace(ctx)
	if err != nil {
		notify := false
		s.mu.Lock()
		isCurrent := s.inFlight == flight
		if isCurrent {
			s.inFlight = nil
		}
		stale := s.noteOps != noteOps || s.broker != broker ||
			(s.broker != nil && s.externalSSEURL == "" && startBrokerSeq < s.lastRefreshBrokerSeq && !bypassSeqFence)
		if !stale {
			if isCurrent {
				s.snapshot.Loading = false
			}
			s.snapshot.LastError = err.Error()
			s.snapshot.hiddenMerged = newHiddenMergedCache(&s.snapshot)
			notify = true
		} else if isCurrent && s.snapshot.Loading {
			s.snapshot.Loading = false
			s.snapshot.hiddenMerged = newHiddenMergedCache(&s.snapshot)
		}
		s.mu.Unlock()
		if notify {
			s.Invalidate()
		}
		return err
	}

	allBoards := ws.DeletedWhiteboards

	activeFolders := make([]noteops.FolderInfo, 0, len(ws.Folders))
	hiddenFolders := make([]noteops.FolderInfo, 0)
	deletedFolders := make([]noteops.FolderInfo, 0)
	deletedHiddenFolders := make([]noteops.FolderInfo, 0)
	hiddenFolderSet := make(map[string]bool)
	for _, f := range ws.Folders {
		effHidden := f.EffectiveHidden || f.HiddenAt != nil
		if effHidden {
			hiddenFolderSet[f.ID] = true
		}
		if f.DeletedAt != nil {
			if effHidden {
				deletedHiddenFolders = append(deletedHiddenFolders, f)
			} else {
				deletedFolders = append(deletedFolders, f)
			}
			continue
		}
		if effHidden {
			hiddenFolders = append(hiddenFolders, f)
		} else {
			activeFolders = append(activeFolders, f)
		}
	}

	activeDBs := make([]model.Database, 0, len(ws.Databases))
	hiddenDBs := make([]model.Database, 0)
	deletedDBs := make([]model.Database, 0)
	deletedHiddenDBs := make([]model.Database, 0)
	hiddenDBSet := make(map[string]bool)
	var primaryDB *model.Database
	for _, d := range ws.Databases {
		effHidden := d.HiddenAt != nil || (d.FolderID != nil && hiddenFolderSet[strings.TrimSpace(*d.FolderID)])
		if effHidden {
			hiddenDBSet[d.ID] = true
		}
		if d.DeletedAt != nil {
			if effHidden {
				deletedHiddenDBs = append(deletedHiddenDBs, d)
			} else {
				deletedDBs = append(deletedDBs, d)
			}
			continue
		}
		if effHidden {
			hiddenDBs = append(hiddenDBs, d)
			continue
		}
		activeDBs = append(activeDBs, d)
		if primaryDB == nil {
			cp := d
			primaryDB = &cp
		}
	}
	sortDeletedDBs := func(list []model.Database) {
		sort.SliceStable(list, func(i, j int) bool {
			var di, dj int64
			if list[i].DeletedAt != nil {
				di = *list[i].DeletedAt
			}
			if list[j].DeletedAt != nil {
				dj = *list[j].DeletedAt
			}
			if di != dj {
				return di > dj
			}
			if list[i].UpdatedAt != list[j].UpdatedAt {
				return list[i].UpdatedAt > list[j].UpdatedAt
			}
			return list[i].ID < list[j].ID
		})
	}
	sortDeletedDBs(deletedDBs)
	sortDeletedDBs(deletedHiddenDBs)

	activeNotes := make([]noteops.NoteSummary, 0, len(ws.Notes))
	hiddenNotes := make([]noteops.NoteSummary, 0)
	deletedNotes := make([]noteops.NoteSummary, 0)
	deletedHiddenNotes := make([]noteops.NoteSummary, 0)
	var hiddenTagNoteIDs map[string]struct{}
	for _, n := range ws.Notes {
		effHidden := n.EffectiveHidden || n.HiddenAt != nil ||
			(n.FolderID != nil && hiddenFolderSet[strings.TrimSpace(*n.FolderID)]) ||
			(n.DatabaseID != nil && hiddenDBSet[strings.TrimSpace(*n.DatabaseID)])
		if n.DeletedAt == nil && effHidden {
			if hiddenTagNoteIDs == nil {
				hiddenTagNoteIDs = make(map[string]struct{})
			}
			hiddenTagNoteIDs[n.ID] = struct{}{}
		}
		if n.DeletedAt != nil {
			if effHidden {
				deletedHiddenNotes = append(deletedHiddenNotes, n)
			} else {
				deletedNotes = append(deletedNotes, n)
			}
			continue
		}
		if effHidden {
			hiddenNotes = append(hiddenNotes, n)
		} else {
			activeNotes = append(activeNotes, n)
		}
	}

	// Preserve resolved FolderIDs from GetWorkspace for active boards while partitioning hidden & deleted boards.
	activeBoards := make([]model.WhiteboardSummary, 0, len(ws.Whiteboards))
	hiddenBoards := make([]model.WhiteboardSummary, 0)
	wsBoardHidden := make(map[string]bool, len(ws.Whiteboards))
	for _, wb := range ws.Whiteboards {
		effHidden := wb.EffectiveHidden || wb.HiddenAt != nil || (wb.FolderID != nil && hiddenFolderSet[strings.TrimSpace(*wb.FolderID)])
		if effHidden {
			wsBoardHidden[wb.ID] = true
		}
		if wb.DeletedAt != nil {
			continue
		}
		if effHidden {
			hiddenBoards = append(hiddenBoards, wb)
		} else {
			activeBoards = append(activeBoards, wb)
		}
	}
	deletedBoards := make([]model.WhiteboardSummary, 0)
	deletedHiddenBoards := make([]model.WhiteboardSummary, 0)
	for _, wb := range allBoards {
		if wb.DeletedAt != nil {
			effHidden := wb.EffectiveHidden || wb.HiddenAt != nil || wsBoardHidden[wb.ID] ||
				(wb.FolderID != nil && hiddenFolderSet[strings.TrimSpace(*wb.FolderID)])
			if effHidden {
				deletedHiddenBoards = append(deletedHiddenBoards, wb)
			} else {
				deletedBoards = append(deletedBoards, wb)
			}
		}
	}

	activeProps := make([]model.PropertyDefinition, 0, len(ws.PropertyDefinitions))
	for _, p := range ws.PropertyDefinitions {
		if p.DeletedAt == nil {
			activeProps = append(activeProps, p)
		}
	}

	activeViews := make([]model.View, 0, len(ws.Views))
	for _, v := range ws.Views {
		if v.DeletedAt == nil {
			activeViews = append(activeViews, v)
		}
	}

	templates := ws.Templates
	if templates == nil {
		templates = []model.Template{}
	}
	noteTemplates := ws.NoteTemplates
	if noteTemplates == nil {
		noteTemplates = []model.Template{}
	} else if len(noteTemplates) > 1 {
		noteTemplates = append([]model.Template(nil), noteTemplates...)
		sort.SliceStable(noteTemplates, func(i, j int) bool {
			if noteTemplates[i].SortOrder != noteTemplates[j].SortOrder {
				return noteTemplates[i].SortOrder < noteTemplates[j].SortOrder
			}
			if noteTemplates[i].CreatedAt != noteTemplates[j].CreatedAt {
				return noteTemplates[i].CreatedAt < noteTemplates[j].CreatedAt
			}
			return noteTemplates[i].ID < noteTemplates[j].ID
		})
	}
	propVals := ws.PropertyValues
	if propVals == nil {
		propVals = []model.NotePropertyValue{}
	}
	// Derive VisibilityExcludeHidden tag counts directly from the GetWorkspace snapshot,
	// avoiding a redundant noteOps.ListTagsWithVisibility (full loadWorkspaceMetadata) round-trip.
	tags := visibleTagsExcludingHidden(ws.Tags, propVals, hiddenTagNoteIDs)
	allBacklinks := ws.BacklinkCounts
	if allBacklinks == nil {
		allBacklinks = map[string]int{}
	}
	backlinks := ws.VisibleBacklinkCounts
	if backlinks == nil {
		backlinks = allBacklinks
	}
	commentCounts := ws.CommentCounts
	if commentCounts == nil {
		commentCounts = map[string]int{}
	}
	wsPrefs := ws.WorkspacePrefs

	// Reconcile DesktopSettings.ShowHiddenInSidebar <-> workspace_prefs["show_hidden_in_sidebar"]
	// outside s.mu so disk/SQLite I/O never stalls snapshot readers.
	type showHiddenSyncAction uint8
	const (
		showHiddenSyncNone showHiddenSyncAction = iota
		showHiddenSyncApplyRemote
		showHiddenSyncPushLocal
	)
	var (
		shAction    showHiddenSyncAction
		shTargetVal bool
		shRawVal    string
		shPresent   bool
		shApplied   bool
		shPushed    bool
	)
	rawSH, hasSH := wsPrefs[model.PrefKeyShowHiddenInSidebar]
	dbSHVal, validSH := false, false
	if hasSH {
		dbSHVal, validSH = parseSyncedBool(rawSH.ValueJSON)
	}
	s.prefsMu.Lock()
	if s.prefsActiveOps == noteOps && s.prefsSyncGen == startPrefsGen {
		localSH := desktopSettings.ShowHiddenInSidebar
		localSHChanged := localSH != s.lastLocalShowHidden
		if !s.prefsSyncInitialized {
			if localSHChanged {
				shAction = showHiddenSyncPushLocal
				shTargetVal = localSH
				shRawVal = encodeSyncedBool(localSH)
			} else if hasSH && validSH && localSH != dbSHVal {
				shAction = showHiddenSyncApplyRemote
				shTargetVal = dbSHVal
				shRawVal = rawSH.ValueJSON
				shPresent = true
			}
		} else {
			remoteSHChanged := (hasSH != s.hasLastKnownDBShowHidden) || (hasSH && rawSH.ValueJSON != s.lastKnownDBShowHidden)
			switch {
			case remoteSHChanged && !localSHChanged:
				if hasSH && validSH {
					if localSH != dbSHVal {
						shAction = showHiddenSyncApplyRemote
						shTargetVal = dbSHVal
						shRawVal = rawSH.ValueJSON
						shPresent = true
					}
				} else if !hasSH && s.hasLastKnownDBShowHidden && localSH {
					shAction = showHiddenSyncApplyRemote
					shTargetVal = false
					shPresent = false
				}
			case localSHChanged && !remoteSHChanged:
				shAction = showHiddenSyncPushLocal
				shTargetVal = localSH
				shRawVal = encodeSyncedBool(localSH)
			case localSHChanged && remoteSHChanged:
				if !(hasSH && validSH && dbSHVal == localSH) {
					shAction = showHiddenSyncPushLocal
					shTargetVal = localSH
					shRawVal = encodeSyncedBool(localSH)
				}
			}
		}
	}
	s.prefsMu.Unlock()

	switch shAction {
	case showHiddenSyncApplyRemote:
		if settingsStore != nil {
			if settingsStore.Get().ShowHiddenInSidebar == desktopSettings.ShowHiddenInSidebar {
				updated, uErr := settingsStore.Update(config.DesktopSettingsPatch{
					ShowHiddenInSidebar: &shTargetVal,
				})
				if uErr != nil {
					s.log().Warn("apply synced show_hidden_in_sidebar failed", "error", uErr)
				} else {
					desktopSettings = updated
					shApplied = true
				}
			}
		} else {
			desktopSettings.ShowHiddenInSidebar = shTargetVal
			shApplied = true
		}
	case showHiddenSyncPushLocal:
		s.prefsWriteMu.Lock()
		_, dbErr := noteOps.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
			{Key: model.PrefKeyShowHiddenInSidebar, ValueJSON: shRawVal},
		}, nil)
		s.prefsWriteMu.Unlock()
		if dbErr != nil {
			s.log().Warn("sync show_hidden_in_sidebar to workspace_prefs failed", "error", dbErr)
		} else {
			shPushed = true
			if wsPrefs == nil {
				wsPrefs = make(map[string]model.WorkspacePref, 1)
			}
			wsPrefs[model.PrefKeyShowHiddenInSidebar] = model.WorkspacePref{
				Key:       model.PrefKeyShowHiddenInSidebar,
				ValueJSON: shRawVal,
			}
		}
	}

	next := WorkspaceSnapshot{
		Notes:                    activeNotes,
		Folders:                  activeFolders,
		Whiteboards:              activeBoards,
		Templates:                templates,
		NoteTemplates:            noteTemplates,
		Database:                 primaryDB,
		Databases:                activeDBs,
		Properties:               activeProps,
		PropertyValues:           propVals,
		Views:                    activeViews,
		Tags:                     tags,
		BacklinkCounts:           backlinks,
		AllBacklinkCounts:        allBacklinks,
		CommentCounts:            commentCounts,
		HiddenNotes:              hiddenNotes,
		HiddenFolders:            hiddenFolders,
		HiddenWhiteboards:        hiddenBoards,
		HiddenDatabases:          hiddenDBs,
		DeletedNotes:             deletedNotes,
		DeletedFolders:           deletedFolders,
		DeletedWhiteboards:       deletedBoards,
		DeletedDatabases:         deletedDBs,
		DeletedHiddenNotes:       deletedHiddenNotes,
		DeletedHiddenFolders:     deletedHiddenFolders,
		DeletedHiddenWhiteboards: deletedHiddenBoards,
		DeletedHiddenDatabases:   deletedHiddenDBs,
		DesktopSettings:          desktopSettings,
		WorkspacePrefs:           wsPrefs,
	}

	// Build all lookup indexes and initial domain version diffs strictly outside s.mu.
	nextIdx := buildSnapshotIndex(&next)
	baseSnap := s.Snapshot()
	next.Version = baseSnap.Version + 1
	assignDomainVersions(&baseSnap, &next, false)
	next.hiddenMerged = newHiddenMergedCache(&next)

	var seedUpserts []model.WorkspacePref
	launchSeed := false

	s.mu.Lock()
	isCurrent := s.inFlight == flight
	if isCurrent {
		s.inFlight = nil
	}
	stale := s.noteOps != noteOps || s.broker != broker ||
		(s.broker != nil && s.externalSSEURL == "" && startBrokerSeq < s.lastRefreshBrokerSeq && !bypassSeqFence)
	if stale {
		if isCurrent && s.snapshot.Loading {
			s.snapshot.Loading = false
			s.snapshot.hiddenMerged = newHiddenMergedCache(&s.snapshot)
		}
		s.mu.Unlock()
		return nil
	}
	if s.snapshot.Version != baseSnap.Version {
		next.Version = s.snapshot.Version + 1
		assignDomainVersions(&s.snapshot, &next, false)
	}
	next.Loading = s.inFlight != nil && s.inFlight != flight
	next.LastError = ""
	s.snapshot = next
	if s.broker == broker && startBrokerSeq > s.lastRefreshBrokerSeq {
		s.lastRefreshBrokerSeq = startBrokerSeq
	}
	if s.noteOps == noteOps {
		s.prefsMu.Lock()
		if s.prefsActiveOps == noteOps {
			switch {
			case shPushed:
				s.hasLastKnownDBShowHidden = true
				s.lastKnownDBShowHidden = shRawVal
				s.lastLocalShowHidden = shTargetVal
			case shApplied:
				s.hasLastKnownDBShowHidden = shPresent
				s.lastKnownDBShowHidden = shRawVal
				s.lastLocalShowHidden = shTargetVal
			case shAction == showHiddenSyncNone && s.prefsSyncGen == startPrefsGen:
				if hasSH {
					s.hasLastKnownDBShowHidden = true
					s.lastKnownDBShowHidden = rawSH.ValueJSON
				} else if s.prefsSyncInitialized {
					s.hasLastKnownDBShowHidden = false
					s.lastKnownDBShowHidden = ""
				}
				s.lastLocalShowHidden = desktopSettings.ShowHiddenInSidebar
			}

			if !(s.prefsPending && s.prefsPushDB) && s.prefsSyncGen == startPrefsGen {
				initial := !s.prefsSyncInitialized
				nextPrefs, nextDB, prefsChanged, dbChanged := mergeRemoteWorkspacePrefs(s.prefs, s.lastKnownDBPrefs, wsPrefs, initial)
				if dbChanged {
					s.lastKnownDBPrefs = nextDB
				}
				if prefsChanged {
					s.prefs = nextPrefs
					s.prefsVer.Add(1)
					s.lastSyncedUIPrefs = nextPrefs.Clone()
					s.schedulePrefsMirrorLocked(s.dataDir, nextPrefs)
				}
				if initial {
					seedUpserts = seedMissingSyncedUIPrefs(s.prefs, wsPrefs)
					if !hasSH && !shPushed && !s.hasLastKnownDBShowHidden && desktopSettings.ShowHiddenInSidebar {
						seedUpserts = append(seedUpserts, model.WorkspacePref{
							Key:       model.PrefKeyShowHiddenInSidebar,
							ValueJSON: "true",
						})
					}
					s.prefsSyncInitialized = true
					if len(seedUpserts) > 0 && !s.prefsClosed {
						s.prefsWG.Add(1)
						launchSeed = true
					}
				}
			} else if s.prefsPending && s.prefsPushDB {
				s.prefsSkippedRemote = true
			}
			if shPushed {
				s.prefsSyncGen++
			}
		}
		s.prefsMu.Unlock()
	}
	s.applyIndexLocked(nextIdx)
	committed := s.snapshot
	extSSEURL := s.externalSSEURL
	s.mu.Unlock()

	if launchSeed {
		go s.seedWorkspacePrefs(noteOps, seedUpserts)
	}

	s.drainRefreshChIfCaughtUp(broker, extSSEURL, startBrokerSeq)
	s.notifyRefresh(committed)
	s.Invalidate()
	return nil
}

// Snapshot returns the current immutable WorkspaceSnapshot in O(1) with zero slice/map allocations.
// Callers must treat all returned slices and maps as strictly read-only.
func (s *AppState) Snapshot() WorkspaceSnapshot {
	s.mu.RLock()
	snap := s.snapshot
	s.mu.RUnlock()
	return snap
}

// Prefs returns the current immutable UIPrefs in O(1) with zero allocations.
// Callers must treat returned slices as strictly read-only (use UpdatePrefs to mutate).
func (s *AppState) Prefs() UIPrefs {
	s.mu.RLock()
	p := s.prefs
	s.mu.RUnlock()
	return p
}

// UpdateDesktopSettings persists patch to DesktopSettingsStore, mirrors ShowHiddenInSidebar
// into synced workspace_prefs when changed, and synchronously refreshes the snapshot.
func (s *AppState) UpdateDesktopSettings(ctx context.Context, patch config.DesktopSettingsPatch) (config.DesktopSettings, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	store := s.Settings()
	if store == nil {
		return config.DefaultDesktopSettings(), nil
	}
	next, err := store.Update(patch)
	if err != nil {
		return next, err
	}
	if err := s.Refresh(ctx); err != nil {
		return next, err
	}
	return next, nil
}

// UpdatePrefs applies mutate to UIPrefs in memory immediately, triggers window invalidation,
// and schedules an asynchronous debounced atomic write to <data_dir>/ui_prefs.json (~250ms
// coalesced window, serialized so out-of-order writes can never clobber newer preferences).
// Workspace-scoped synced fields are diffed and pushed to workspace_prefs inside the same
// background debounce worker so UpdatePrefs never blocks the UI thread on SQLite I/O.
// One-time workspace lifecycle milestones (enabling OnboardingCompleted or DemoSeeded) and
// updates made after Close() are flushed synchronously for immediate durability.
func (s *AppState) consumeSelfPrefPublish() bool {
	for {
		cur := s.selfPrefPublishes.Load()
		if cur <= 0 {
			return false
		}
		if s.selfPrefPublishes.CompareAndSwap(cur, cur-1) {
			return true
		}
	}
}

func (s *AppState) UpdatePrefs(mutate func(*UIPrefs)) error {
	return s.updatePrefs(mutate, true)
}

func (s *AppState) updatePrefs(mutate func(*UIPrefs), invalidate bool) error {
	if mutate == nil {
		return nil
	}
	var (
		changed           bool
		appearanceChanged bool
		mustSync          bool
		shouldQueue       bool
	)
	s.prefsMutateMu.Lock()
	for {
		s.mu.RLock()
		prev := s.prefs
		baseVer := s.prefsVer.Load()
		s.mu.RUnlock()

		// Clone, mutate, and normalize once off s.mu so frame readers never block.
		// Normalize allocates fresh slice/map containers, so next is already isolated for prefsVal.
		next := prev.Clone()
		mutate(&next)
		next = next.Normalize()

		changed = !uiPrefsEqual(prev, next)
		appearanceChanged = changed && uiPrefsAppearanceChanged(prev, next)
		nonRecentSyncedChanged := changed && hasNonRecentSyncedUIPrefsDiff(prev, next)
		recentOnlySyncedChanged := changed && !nonRecentSyncedChanged && !slices.Equal(prev.RecentNoteIDs, next.RecentNoteIDs)
		syncedChanged := nonRecentSyncedChanged || recentOnlySyncedChanged
		mustSync = (!prev.OnboardingCompleted && next.OnboardingCompleted) ||
			(!prev.DemoSeeded && next.DemoSeeded)

		s.mu.Lock()
		if s.prefsVer.Load() != baseVer {
			s.mu.Unlock()
			continue
		}
		if !changed {
			s.mu.Unlock()
			break
		}
		s.prefs = next
		s.prefsVer.Add(1)
		dataDir := s.dataDir
		noteOps := s.noteOps
		shouldQueue = dataDir != "" || (noteOps != nil && syncedChanged)
		if shouldQueue {
			s.prefsMu.Lock()
			s.prefsSeq++
			s.prefsPending = true
			if syncedChanged {
				wasPushDB := s.prefsPushDB
				hadDeferredOnly := wasPushDB && !s.prefsDBNotBefore.IsZero()
				s.prefsPushDB = true
				s.prefsSyncGen++
				if nonRecentSyncedChanged {
					s.prefsDBNotBefore = time.Time{}
					if s.prefsDBTimer != nil {
						s.prefsDBTimer.Stop()
						s.prefsDBTimer = nil
					}
				} else if !wasPushDB || hadDeferredOnly {
					s.prefsDBNotBefore = time.Now().Add(recentNotePrefsDBDebounce)
				}
			}
			s.prefsDir = dataDir
			s.prefsOps = noteOps
			s.prefsVal = next
			if s.prefsClosed {
				mustSync = true
			} else if !mustSync {
				if s.prefsTimer == nil {
					s.prefsTimer = time.AfterFunc(defaultPrefsSaveDebounce, s.flushPrefsBackground)
				} else {
					s.prefsTimer.Reset(defaultPrefsSaveDebounce)
				}
			}
			s.prefsMu.Unlock()
		}
		s.mu.Unlock()
		break
	}
	s.prefsMutateMu.Unlock()

	var err error
	if mustSync && shouldQueue {
		err = s.FlushPrefs()
	}
	if invalidate && changed {
		if appearanceChanged {
			s.InvalidateScoped(InvalidateAppearance, "")
		} else {
			s.InvalidateScoped(InvalidateAll, "")
		}
	}
	return err
}

// schedulePrefsMirrorLocked queues a disk-only mirror write of remote workspace_prefs into
// <data_dir>/ui_prefs.json without re-pushing back to workspace_prefs. Caller holds s.mu and s.prefsMu.
func (s *AppState) schedulePrefsMirrorLocked(dataDir string, next UIPrefs) {
	if dataDir == "" || (s.prefsPending && s.prefsPushDB) {
		return
	}
	s.prefsSeq++
	s.prefsPending = true
	s.prefsPushDB = false
	s.prefsDir = dataDir
	s.prefsOps = nil
	s.prefsVal = next.Clone()
	if !s.prefsClosed {
		if s.prefsTimer == nil {
			s.prefsTimer = time.AfterFunc(defaultPrefsSaveDebounce, s.flushPrefsBackground)
		} else {
			s.prefsTimer.Reset(defaultPrefsSaveDebounce)
		}
	}
}

func (s *AppState) seedWorkspacePrefs(ops *noteops.Service, upserts []model.WorkspacePref) {
	defer s.prefsWG.Done()
	if ops == nil || len(upserts) == 0 {
		return
	}
	var dbErr error
	s.prefsWriteMu.Lock()
	s.prefsMu.Lock()
	sameWorkspace := s.prefsActiveOps == ops
	var filtered []model.WorkspacePref
	if sameWorkspace {
		filtered = make([]model.WorkspacePref, 0, len(upserts))
		for _, u := range upserts {
			if u.Key == model.PrefKeyShowHiddenInSidebar {
				if s.hasLastKnownDBShowHidden {
					continue
				}
			} else if _, exists := s.lastKnownDBPrefs[u.Key]; exists {
				continue
			}
			filtered = append(filtered, u)
		}
	}
	s.prefsMu.Unlock()

	if len(filtered) > 0 {
		_, dbErr = ops.ApplyWorkspacePrefChanges(context.Background(), filtered, nil)
		if dbErr == nil {
			s.prefsMu.Lock()
			if s.prefsActiveOps == ops {
				for _, u := range filtered {
					if u.Key == model.PrefKeyShowHiddenInSidebar {
						s.hasLastKnownDBShowHidden = true
						s.lastKnownDBShowHidden = u.ValueJSON
					} else {
						if s.lastKnownDBPrefs == nil {
							s.lastKnownDBPrefs = make(map[string]string, len(filtered))
						}
						s.lastKnownDBPrefs[u.Key] = u.ValueJSON
					}
				}
				s.prefsSyncGen++
			}
			s.prefsMu.Unlock()
		}
	}
	s.prefsWriteMu.Unlock()

	if dbErr != nil {
		s.log().Warn("seed initial workspace_prefs failed", "error", dbErr)
	}
}

func (s *AppState) flushPrefsOnce(stopTimer bool) (done bool, saveErr error, dbErr error, triggerRefresh bool) {
	s.prefsMu.Lock()
	if stopTimer {
		if s.prefsTimer != nil {
			s.prefsTimer.Stop()
		}
		if s.prefsDBTimer != nil {
			s.prefsDBTimer.Stop()
			s.prefsDBTimer = nil
		}
	}
	now := time.Now()
	diskDirty := s.prefsPending && s.prefsSeq > s.prefsFlushed
	dbDeferred := !stopTimer && s.prefsPushDB && !s.prefsDBNotBefore.IsZero() && now.Before(s.prefsDBNotBefore)
	dbDue := s.prefsPushDB && !dbDeferred
	if !diskDirty && !dbDue {
		if dbDeferred && !s.prefsClosed {
			wait := time.Until(s.prefsDBNotBefore)
			if wait < 10*time.Millisecond {
				wait = 10 * time.Millisecond
			}
			if s.prefsDBTimer == nil {
				s.prefsDBTimer = time.AfterFunc(wait, s.flushPrefsBackground)
			} else {
				s.prefsDBTimer.Reset(wait)
			}
		}
		s.prefsMu.Unlock()
		return true, nil, nil, false
	}
	seq := s.prefsSeq
	dir := s.prefsDir
	val := s.prefsVal
	ops := s.prefsOps
	pushDB := dbDue
	base := s.lastSyncedUIPrefs
	if dbDeferred && !s.prefsClosed {
		wait := time.Until(s.prefsDBNotBefore)
		if wait < 10*time.Millisecond {
			wait = 10 * time.Millisecond
		}
		if s.prefsDBTimer == nil {
			s.prefsDBTimer = time.AfterFunc(wait, s.flushPrefsBackground)
		} else {
			s.prefsDBTimer.Reset(wait)
		}
	}
	s.prefsMu.Unlock()

	if diskDirty {
		if err := SaveUIPrefs(dir, val); err != nil {
			// Retain prefsPending (and prefsPushDB) so a subsequent flush retries.
			return true, err, nil, false
		}
	}

	var (
		upserts  []model.WorkspacePref
		deletes  []string
		dbSynced = true
	)
	if pushDB && ops != nil {
		upserts, deletes = diffSyncedUIPrefs(base, val)
		if len(upserts) > 0 || len(deletes) > 0 {
			trackedSelf := s.brokerLoopActive.Load()
			if trackedSelf {
				s.selfPrefPublishes.Add(1)
			}
			changed, err := ops.ApplyWorkspacePrefChanges(context.Background(), upserts, deletes)
			if err != nil {
				if trackedSelf {
					s.consumeSelfPrefPublish()
				}
				dbSynced = false
				dbErr = err
			} else if !changed && trackedSelf {
				s.consumeSelfPrefPublish()
			}
		}
	}

	s.prefsMu.Lock()
	if pushDB && ops != nil && dbSynced && s.prefsActiveOps == ops {
		s.lastSyncedUIPrefs = val.Clone()
		if len(upserts) > 0 || len(deletes) > 0 {
			if s.lastKnownDBPrefs == nil && len(upserts) > 0 {
				s.lastKnownDBPrefs = make(map[string]string, len(upserts))
			}
			for _, u := range upserts {
				s.lastKnownDBPrefs[u.Key] = u.ValueJSON
			}
			for _, k := range deletes {
				delete(s.lastKnownDBPrefs, k)
			}
			s.prefsSyncGen++
		}
	}
	if diskDirty && seq > s.prefsFlushed {
		s.prefsFlushed = seq
	}
	if s.prefsSeq <= s.prefsFlushed {
		if pushDB && dbSynced {
			s.prefsPushDB = false
			s.prefsDBNotBefore = time.Time{}
		}
		stillPushDB := s.prefsPushDB
		if !stillPushDB {
			s.prefsPending = false
		}
		skipped := s.prefsSkippedRemote
		if !stillPushDB {
			s.prefsSkippedRemote = false
		}
		s.prefsMu.Unlock()
		return true, nil, dbErr, !stillPushDB && skipped && len(upserts) == 0 && len(deletes) == 0
	}
	s.prefsMu.Unlock()
	return false, nil, dbErr, false
}

func (s *AppState) refreshAsyncIfStarted() {
	s.lifecycleMu.Lock()
	started := s.started && !s.closed
	s.lifecycleMu.Unlock()
	if started {
		s.RefreshAsync()
	}
}

// FlushPrefs stops any pending debounced UIPrefs timer and synchronously writes the latest
// pending UIPrefs snapshot to disk and synced workspace_prefs. Writes are serialized under
// prefsWriteMu so out-of-order writes can never clobber newer preferences.
func (s *AppState) FlushPrefs() error {
	var (
		saveErr        error
		dbErr          error
		triggerRefresh bool
	)
	s.prefsWriteMu.Lock()
	for {
		done, sErr, dErr, needRefresh := s.flushPrefsOnce(true)
		if dErr != nil {
			dbErr = dErr
		}
		if needRefresh {
			triggerRefresh = true
		}
		if sErr != nil {
			saveErr = sErr
			break
		}
		if done {
			break
		}
	}
	s.prefsWriteMu.Unlock()

	if dbErr != nil {
		s.log().Warn("sync ui prefs to workspace_prefs failed", "error", dbErr)
	}
	if triggerRefresh {
		s.refreshAsyncIfStarted()
	}
	return saveErr
}

func (s *AppState) flushPrefsBackground() {
	s.prefsWriteMu.Lock()
	_, saveErr, dbErr, triggerRefresh := s.flushPrefsOnce(false)
	s.prefsWriteMu.Unlock()

	if dbErr != nil {
		s.log().Warn("async sync ui prefs to workspace_prefs failed", "error", dbErr)
	}
	if saveErr != nil {
		s.log().Warn("async ui prefs save failed", "error", saveErr)
		s.notifyPrefsSaveError(saveErr)
	}
	if triggerRefresh {
		s.refreshAsyncIfStarted()
	}
}

func (s *AppState) flushStaleRebindPrefs(dir string, val UIPrefs, seq uint64, ops *noteops.Service, pushDB bool, base UIPrefs) {
	var (
		saveErr error
		dbErr   error
	)
	s.prefsWriteMu.Lock()
	s.prefsMu.Lock()
	superseded := s.prefsDir == dir && s.prefsSeq > seq
	s.prefsMu.Unlock()
	if !superseded {
		if dir != "" {
			saveErr = SaveUIPrefs(dir, val)
		}
		if saveErr == nil && pushDB && ops != nil {
			upserts, deletes := diffSyncedUIPrefs(base, val)
			if len(upserts) > 0 || len(deletes) > 0 {
				_, dbErr = ops.ApplyWorkspacePrefChanges(context.Background(), upserts, deletes)
			}
		}
	}
	s.prefsWriteMu.Unlock()
	if dbErr != nil {
		s.log().Warn("sync ui prefs before rebind failed", "error", dbErr)
	}
	if saveErr != nil {
		s.log().Warn("flush ui prefs before rebind failed", "error", saveErr)
		s.notifyPrefsSaveError(saveErr)
	}
}

func visibleTagsExcludingHidden(allTags []noteops.TagInfo, propVals []model.NotePropertyValue, hiddenNoteIDs map[string]struct{}) []noteops.TagInfo {
	if len(allTags) == 0 {
		return []noteops.TagInfo{}
	}
	if len(hiddenNoteIDs) == 0 {
		return allTags
	}
	hiddenCounts := make(map[string]int)
	seenNotes := make(map[string]struct{}, len(hiddenNoteIDs))
	for _, pv := range propVals {
		if pv.DeletedAt != nil || pv.PropertyID != model.SysPropTagsID {
			continue
		}
		if _, isHidden := hiddenNoteIDs[pv.NoteID]; !isHidden {
			continue
		}
		if _, seen := seenNotes[pv.NoteID]; seen {
			continue
		}
		seenNotes[pv.NoteID] = struct{}{}
		for _, id := range extractActiveMultiSelectTagIDs(pv.ValueJSON) {
			hiddenCounts[id]++
		}
		if len(seenNotes) == len(hiddenNoteIDs) {
			break
		}
	}
	if len(hiddenCounts) == 0 {
		return allTags
	}
	out := make([]noteops.TagInfo, 0, len(allTags))
	for _, t := range allTags {
		rem := t.Count - hiddenCounts[t.ID]
		if rem <= 0 {
			continue
		}
		t.Count = rem
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return strings.ToLower(out[i].Label) < strings.ToLower(out[j].Label)
	})
	return out
}

// extractActiveMultiSelectTagIDs mirrors noteops.extractActiveMultiSelectIDs for SysPropTagsID values.
func extractActiveMultiSelectTagIDs(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var ids []string
		if err := json.Unmarshal([]byte(trimmed), &ids); err == nil {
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
	if strings.HasPrefix(trimmed, "{") {
		var m map[string]struct {
			Present bool `json:"present"`
		}
		if err := json.Unmarshal([]byte(trimmed), &m); err == nil {
			var ids []string
			for id, entry := range m {
				if entry.Present && strings.TrimSpace(id) != "" {
					ids = append(ids, id)
				}
			}
			sort.Strings(ids)
			return ids
		}
	}
	var single string
	if err := json.Unmarshal([]byte(trimmed), &single); err == nil {
		if s := strings.TrimSpace(single); s != "" {
			return []string{s}
		}
		return []string{}
	}
	return nil
}

// RecordRecentNote prepends docID (note or standalone whiteboard) to RecentNoteIDs (max 8)
// and persists ui_prefs.json.
func (s *AppState) RecordRecentNote(noteID string) error {
	return s.recordRecentNote(noteID, true)
}

func (s *AppState) recordRecentNote(noteID string, invalidate bool) error {
	clean := strings.TrimSpace(noteID)
	if clean == "" {
		return nil
	}
	s.mu.RLock()
	alreadyFront := len(s.prefs.RecentNoteIDs) > 0 && s.prefs.RecentNoteIDs[0] == clean
	s.mu.RUnlock()
	if alreadyFront {
		if invalidate {
			s.Invalidate()
		}
		return nil
	}
	return s.updatePrefs(func(p *UIPrefs) {
		p.RecentNoteIDs = PushRecentNoteID(p.RecentNoteIDs, clean)
	}, invalidate)
}

// Navigate pushes target onto NavHistory, records recent document (note or whiteboard)
// if applicable, and invalidates UI.
func (s *AppState) Navigate(target NavTarget) {
	s.NavigateQuiet(target)
	if target.Kind != "" {
		s.Invalidate()
	}
}

// NavigateQuiet performs Navigate without calling Invalidate so callers that immediately
// load the target document can emit a single coalesced redraw afterward.
func (s *AppState) NavigateQuiet(target NavTarget) {
	if target.Kind == "" {
		return
	}
	s.History().Push(target)
	if (target.Kind == NavNote || target.Kind == NavWhiteboard) && strings.TrimSpace(target.ID) != "" {
		_ = s.recordRecentNote(target.ID, false)
	}
}

// NavigateBack moves backward in NavHistory (skipping deleted items) and invalidates UI on success.
func (s *AppState) NavigateBack() (NavTarget, bool) {
	target, ok := s.NavigateBackQuiet()
	if ok {
		s.Invalidate()
	}
	return target, ok
}

// NavigateBackQuiet performs NavigateBack without calling Invalidate.
func (s *AppState) NavigateBackQuiet() (NavTarget, bool) {
	target, ok := s.History().Back()
	if ok && (target.Kind == NavNote || target.Kind == NavWhiteboard) && strings.TrimSpace(target.ID) != "" {
		_ = s.recordRecentNote(target.ID, false)
	}
	return target, ok
}

// NavigateForward moves forward in NavHistory (skipping deleted items) and invalidates UI on success.
func (s *AppState) NavigateForward() (NavTarget, bool) {
	target, ok := s.NavigateForwardQuiet()
	if ok {
		s.Invalidate()
	}
	return target, ok
}

// NavigateForwardQuiet performs NavigateForward without calling Invalidate.
func (s *AppState) NavigateForwardQuiet() (NavTarget, bool) {
	target, ok := s.History().Forward()
	if ok && (target.Kind == NavNote || target.Kind == NavWhiteboard) && strings.TrimSpace(target.ID) != "" {
		_ = s.recordRecentNote(target.ID, false)
	}
	return target, ok
}

// IsNavTargetValid checks whether target still resolves to an active workspace item.
func (s *AppState) IsNavTargetValid(target NavTarget) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	switch target.Kind {
	case NavHome, NavWhiteboards, NavTemplates, NavTrash, NavTags, NavTag, NavGraph:
		return true
	case NavDatabase:
		if strings.TrimSpace(target.ID) != "" {
			_, ok := s.dbIdx[target.ID]
			return ok
		}
		return s.snapshot.Database != nil || len(s.snapshot.Databases) > 0
	case NavNote:
		if idx, ok := s.noteIdx[target.ID]; ok && idx < len(s.snapshot.Notes) {
			return s.snapshot.Notes[idx].DeletedAt == nil
		}
		return false
	case NavFolder:
		if idx, ok := s.folderIdx[target.ID]; ok && idx < len(s.snapshot.Folders) {
			return s.snapshot.Folders[idx].DeletedAt == nil
		}
		return false
	case NavWhiteboard:
		if idx, ok := s.wbIdx[target.ID]; ok && idx < len(s.snapshot.Whiteboards) {
			return s.snapshot.Whiteboards[idx].DeletedAt == nil
		}
		return false
	default:
		return false
	}
}

// FindNote looks up an active note summary by ID in O(1).
func (s *AppState) FindNote(id string) (noteops.NoteSummary, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.noteIdx[id]; ok && idx < len(s.snapshot.Notes) {
		return s.snapshot.Notes[idx], true
	}
	return noteops.NoteSummary{}, false
}

// FindFolder looks up an active folder by ID in O(1).
func (s *AppState) FindFolder(id string) (noteops.FolderInfo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.folderIdx[id]; ok && idx < len(s.snapshot.Folders) {
		return s.snapshot.Folders[idx], true
	}
	return noteops.FolderInfo{}, false
}

// PatchNoteSummary updates an existing active visible note (matching summary.ID) in a copy-on-write
// cloned Notes slice built outside s.mu, preserving slice order. It increments Version and NotesVer
// (plus TagsVer only when summary.Tags differs) while leaving unrelated domain version counters and
// per-DB maps untouched. When brokerSeq is strictly contiguous (brokerSeq == lastRefreshBrokerSeq+1),
// lastRefreshBrokerSeq advances so refreshLoop skips a redundant full workspace reload.
func (s *AppState) PatchNoteSummary(summary noteops.NoteSummary, brokerSeq uint64) {
	if summary.ID == "" {
		return
	}
	if summary.Tags != nil {
		summary.Tags = slices.Clone(summary.Tags)
	}
	for {
		s.mu.RLock()
		baseVer := s.snapshot.Version
		idx, ok := s.noteIdx[summary.ID]
		if !ok || idx < 0 || idx >= len(s.snapshot.Notes) {
			s.mu.RUnlock()
			return
		}
		prevNotes := s.snapshot.Notes
		s.mu.RUnlock()

		tagsChanged := !slices.Equal(prevNotes[idx].Tags, summary.Tags)
		nextNotes := make([]noteops.NoteSummary, len(prevNotes))
		copy(nextNotes, prevNotes)
		nextNotes[idx] = summary

		s.mu.Lock()
		if s.snapshot.Version != baseVer {
			s.mu.Unlock()
			continue
		}
		next := s.snapshot
		nextVer := next.Version + 1
		next.Notes = nextNotes
		next.Version = nextVer
		next.NotesVer = nextVer
		if tagsChanged {
			next.TagsVer = nextVer
		}
		next.hiddenMerged = newHiddenMergedCache(&next)
		s.snapshot = next
		if brokerSeq > 0 && brokerSeq == s.lastRefreshBrokerSeq+1 {
			s.lastRefreshBrokerSeq = brokerSeq
		}
		s.mu.Unlock()
		break
	}
	s.dispatchScopes(
		invalidateEntry{scope: InvalidateMain, targetID: summary.ID},
		invalidateEntry{scope: InvalidateQuickNote, targetID: summary.ID},
		invalidateEntry{scope: InvalidateNote, targetID: summary.ID},
	)
}

// RemoveNoteLocal removes an active visible note matching noteID from a copy-on-write cloned Notes
// slice with a freshly built noteIdx prepared outside s.mu. Only Version and NotesVer (plus TagsVer
// when the removed note carried tags) increment. When brokerSeq == lastRefreshBrokerSeq+1, the
// refresh watermark advances to suppress a redundant full reload.
func (s *AppState) RemoveNoteLocal(noteID string, brokerSeq uint64) {
	if noteID == "" {
		return
	}
	for {
		s.mu.RLock()
		baseVer := s.snapshot.Version
		idx, ok := s.noteIdx[noteID]
		if !ok || idx < 0 || idx >= len(s.snapshot.Notes) {
			s.mu.RUnlock()
			return
		}
		prevNotes := s.snapshot.Notes
		s.mu.RUnlock()

		hadTags := len(prevNotes[idx].Tags) > 0
		nextNotes := make([]noteops.NoteSummary, 0, len(prevNotes)-1)
		nextNotes = append(nextNotes, prevNotes[:idx]...)
		nextNotes = append(nextNotes, prevNotes[idx+1:]...)

		nextNoteIdx := make(map[string]int, len(nextNotes))
		for i, n := range nextNotes {
			nextNoteIdx[n.ID] = i
		}

		s.mu.Lock()
		if s.snapshot.Version != baseVer {
			s.mu.Unlock()
			continue
		}
		next := s.snapshot
		nextVer := next.Version + 1
		next.Notes = nextNotes
		next.Version = nextVer
		next.NotesVer = nextVer
		if hadTags {
			next.TagsVer = nextVer
		}
		next.hiddenMerged = newHiddenMergedCache(&next)
		s.snapshot = next
		s.noteIdx = nextNoteIdx
		if brokerSeq > 0 && brokerSeq == s.lastRefreshBrokerSeq+1 {
			s.lastRefreshBrokerSeq = brokerSeq
		}
		s.mu.Unlock()
		break
	}
	s.dispatchScopes(
		invalidateEntry{scope: InvalidateMain, targetID: noteID},
		invalidateEntry{scope: InvalidateQuickNote, targetID: noteID},
		invalidateEntry{scope: InvalidateNote, targetID: noteID},
	)
}

// PatchNotePropertyValues applies one or more persisted NotePropertyValue updates directly into
// the in-memory WorkspaceSnapshot (bumping Version, PropsVer, and affected PropsVerByDB entries)
// using copy-on-write containers built outside s.mu, so single-cell and batch Collection edits
// render with zero full-workspace SQLite round-trips on the UI thread, while queueing a coalesced
// background RefreshAsync when the AppState loop is active.
func (s *AppState) PatchNotePropertyValues(pvs ...model.NotePropertyValue) {
	s.patchNotePropertyValues(pvs, 0, true)
}

// PatchNotePropertyValuesSeq behaves like PatchNotePropertyValues while avoiding an unconditional
// follow-up full RefreshAsync: if brokerSeq is strictly contiguous (brokerSeq == lastRefreshBrokerSeq+1),
// the broker sequence watermark advances so refreshLoop skips the redundant reload; otherwise a
// non-forced broker catch-up refresh is scheduled only when AppState is running.
func (s *AppState) PatchNotePropertyValuesSeq(pvs []model.NotePropertyValue, brokerSeq uint64) {
	s.patchNotePropertyValues(pvs, brokerSeq, false)
}

func (s *AppState) patchNotePropertyValues(pvs []model.NotePropertyValue, brokerSeq uint64, forceRefresh bool) {
	if len(pvs) == 0 {
		return
	}
	advanced := false
	for {
		s.mu.RLock()
		baseSnap := s.snapshot
		noteIdx := s.noteIdx
		hiddenNoteIdx := s.hiddenNoteIdx
		s.mu.RUnlock()

		nextPVs := make([]model.NotePropertyValue, len(baseSnap.PropertyValues), len(baseSnap.PropertyValues)+len(pvs))
		copy(nextPVs, baseSnap.PropertyValues)
		if len(pvs) > 4 {
			type pvKey struct{ noteID, propID string }
			idxMap := make(map[pvKey]int, len(nextPVs))
			for i, cur := range nextPVs {
				idxMap[pvKey{cur.NoteID, cur.PropertyID}] = i
			}
			for _, pv := range pvs {
				k := pvKey{pv.NoteID, pv.PropertyID}
				if idx, ok := idxMap[k]; ok {
					nextPVs[idx] = pv
				} else {
					idxMap[k] = len(nextPVs)
					nextPVs = append(nextPVs, pv)
				}
			}
		} else {
			for _, pv := range pvs {
				replaced := false
				for i := range nextPVs {
					if nextPVs[i].NoteID == pv.NoteID && nextPVs[i].PropertyID == pv.PropertyID {
						nextPVs[i] = pv
						replaced = true
						break
					}
				}
				if !replaced {
					nextPVs = append(nextPVs, pv)
				}
			}
		}

		var propDB map[string]string
		var dirtyDBs map[string]struct{}
		tagsTouched := false
		for _, pv := range pvs {
			if pv.PropertyID == model.SysPropTagsID {
				tagsTouched = true
			}
			var dbID string
			if idx, ok := noteIdx[pv.NoteID]; ok && idx < len(baseSnap.Notes) {
				dbID = trimPtr(baseSnap.Notes[idx].DatabaseID)
			} else if idx, ok := hiddenNoteIdx[pv.NoteID]; ok && idx < len(baseSnap.HiddenNotes) {
				dbID = trimPtr(baseSnap.HiddenNotes[idx].DatabaseID)
			} else {
				if propDB == nil {
					propDB = buildPropDBMap(baseSnap.Properties)
				}
				dbID = propDB[pv.PropertyID]
			}
			if dbID != "" {
				if dirtyDBs == nil {
					dirtyDBs = make(map[string]struct{}, 2)
				}
				dirtyDBs[dbID] = struct{}{}
			}
		}

		nextVer := baseSnap.Version + 1
		nextPropsByDB := baseSnap.PropsVerByDB
		if len(dirtyDBs) > 0 {
			nextPropsByDB = maps.Clone(baseSnap.PropsVerByDB)
			if nextPropsByDB == nil {
				nextPropsByDB = make(map[string]uint64, len(dirtyDBs))
			}
			for dbID := range dirtyDBs {
				nextPropsByDB[dbID] = nextVer
			}
		}

		s.mu.Lock()
		if s.snapshot.Version != baseSnap.Version {
			s.mu.Unlock()
			continue
		}
		next := s.snapshot
		next.PropertyValues = nextPVs
		next.Version = nextVer
		next.PropsVer = nextVer
		next.PropsVerByDB = nextPropsByDB
		if tagsTouched {
			next.TagsVer = nextVer
		}
		next.hiddenMerged = newHiddenMergedCache(&next)
		s.snapshot = next
		if brokerSeq > 0 && brokerSeq == s.lastRefreshBrokerSeq+1 {
			s.lastRefreshBrokerSeq = brokerSeq
			advanced = true
		}
		s.mu.Unlock()
		break
	}

	s.dispatchNotePropertyInvalidation(pvs)
	if forceRefresh {
		s.refreshAsyncIfStarted()
	} else if !advanced {
		s.scheduleBrokerRefreshIfStarted(false)
	}
}

func (s *AppState) dispatchNotePropertyInvalidation(pvs []model.NotePropertyValue) {
	if len(pvs) == 1 && pvs[0].NoteID != "" {
		id := pvs[0].NoteID
		s.dispatchScopes(
			invalidateEntry{scope: InvalidateMain, targetID: id},
			invalidateEntry{scope: InvalidateQuickNote, targetID: id},
			invalidateEntry{scope: InvalidateNote, targetID: id},
		)
		return
	}
	seen := make(map[string]struct{}, min(len(pvs), 8))
	entries := make([]invalidateEntry, 0, min(len(pvs), 8)+2)
	entries = append(entries,
		invalidateEntry{scope: InvalidateMain},
		invalidateEntry{scope: InvalidateQuickNote},
	)
	for _, pv := range pvs {
		if pv.NoteID == "" {
			continue
		}
		if _, dup := seen[pv.NoteID]; dup {
			continue
		}
		if len(seen) >= 8 {
			s.InvalidateScoped(InvalidateAll, "")
			return
		}
		seen[pv.NoteID] = struct{}{}
		entries = append(entries, invalidateEntry{scope: InvalidateNote, targetID: pv.NoteID})
	}
	s.dispatchScopes(entries...)
}

// FindWhiteboard looks up an active whiteboard summary by ID in O(1).
func (s *AppState) FindWhiteboard(id string) (model.WhiteboardSummary, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.wbIdx[id]; ok && idx < len(s.snapshot.Whiteboards) {
		return s.snapshot.Whiteboards[idx], true
	}
	return model.WhiteboardSummary{}, false
}

// FindDatabase looks up an active visible Collection (Database) by ID in O(1).
func (s *AppState) FindDatabase(id string) (model.Database, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.dbIdx[id]; ok && idx < len(s.snapshot.Databases) {
		return s.snapshot.Databases[idx], true
	}
	return model.Database{}, false
}

// FindHiddenNote looks up an effectively-hidden active note summary by ID in O(1).
func (s *AppState) FindHiddenNote(id string) (noteops.NoteSummary, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.hiddenNoteIdx[id]; ok && idx < len(s.snapshot.HiddenNotes) {
		return s.snapshot.HiddenNotes[idx], true
	}
	return noteops.NoteSummary{}, false
}

// FindHiddenFolder looks up an effectively-hidden active folder by ID in O(1).
func (s *AppState) FindHiddenFolder(id string) (noteops.FolderInfo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.hiddenFolderIdx[id]; ok && idx < len(s.snapshot.HiddenFolders) {
		return s.snapshot.HiddenFolders[idx], true
	}
	return noteops.FolderInfo{}, false
}

// FindHiddenWhiteboard looks up an effectively-hidden active whiteboard summary by ID in O(1).
func (s *AppState) FindHiddenWhiteboard(id string) (model.WhiteboardSummary, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.hiddenWBIdx[id]; ok && idx < len(s.snapshot.HiddenWhiteboards) {
		return s.snapshot.HiddenWhiteboards[idx], true
	}
	return model.WhiteboardSummary{}, false
}

// FindHiddenDatabase looks up an effectively-hidden active Collection by ID in O(1).
func (s *AppState) FindHiddenDatabase(id string) (model.Database, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.hiddenDBIdx[id]; ok && idx < len(s.snapshot.HiddenDatabases) {
		return s.snapshot.HiddenDatabases[idx], true
	}
	return model.Database{}, false
}

// FindNoteAny looks up an active note summary (visible or hidden) by ID in O(1).
func (s *AppState) FindNoteAny(id string) (noteops.NoteSummary, bool) {
	if n, ok := s.FindNote(id); ok {
		return n, true
	}
	return s.FindHiddenNote(id)
}

// FindFolderAny looks up an active folder (visible or hidden) by ID in O(1).
func (s *AppState) FindFolderAny(id string) (noteops.FolderInfo, bool) {
	if f, ok := s.FindFolder(id); ok {
		return f, true
	}
	return s.FindHiddenFolder(id)
}

// FindWhiteboardAny looks up an active whiteboard summary (visible or hidden) by ID in O(1).
func (s *AppState) FindWhiteboardAny(id string) (model.WhiteboardSummary, bool) {
	if wb, ok := s.FindWhiteboard(id); ok {
		return wb, true
	}
	return s.FindHiddenWhiteboard(id)
}

// FindDatabaseAny looks up an active Collection (visible or hidden) by ID in O(1).
func (s *AppState) FindDatabaseAny(id string) (model.Database, bool) {
	if db, ok := s.FindDatabase(id); ok {
		return db, true
	}
	return s.FindHiddenDatabase(id)
}

// FindTemplate looks up a workspace template by ID in O(1).
func (s *AppState) FindTemplate(id string) (model.Template, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.tplIdx[id]; ok && idx < len(s.snapshot.Templates) {
		return s.snapshot.Templates[idx], true
	}
	return model.Template{}, false
}

// CollectionTemplates returns all active templates belonging to the given Collection ID.
func (s *AppState) CollectionTemplates(dbID string) []model.Template {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Template, 0)
	for _, tpl := range s.snapshot.Templates {
		if tpl.DeletedAt == nil && tpl.DatabaseID != nil && *tpl.DatabaseID == dbID {
			out = append(out, tpl)
		}
	}
	return out
}

// DefaultCollectionTemplate returns the default template for dbID, if one is set.
func (s *AppState) DefaultCollectionTemplate(dbID string) (model.Template, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, tpl := range s.snapshot.Templates {
		if tpl.DeletedAt == nil && tpl.DatabaseID != nil && *tpl.DatabaseID == dbID && tpl.IsDefault {
			return tpl, true
		}
	}
	return model.Template{}, false
}

// BacklinkCount returns the number of incoming backlinks pointing to noteID.
func (s *AppState) BacklinkCount(noteID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshot.BacklinkCounts[noteID]
}

// TrashCount returns the total number of soft-deleted items (notes + whiteboards + folders + collections).
func (snap WorkspaceSnapshot) TrashCount() int {
	return len(snap.DeletedNotes) + len(snap.DeletedWhiteboards) + len(snap.DeletedFolders) + len(snap.DeletedDatabases)
}

// TrashCount returns the total number of soft-deleted items (notes + folders + whiteboards + collections).
func (s *AppState) TrashCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshot.TrashCount()
}

// RestoreDatabase restores a soft-deleted Collection (Database) from Trash and refreshes the snapshot.
func (s *AppState) RestoreDatabase(ctx context.Context, dbID string) error {
	ops := s.NoteOps()
	if ops == nil || strings.TrimSpace(dbID) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := ops.RestoreCollection(ctx, dbID); err != nil {
		return err
	}
	return s.Refresh(ctx)
}

// PurgeDatabase permanently deletes a Collection (Database) and its dependent rows, then refreshes the snapshot.
func (s *AppState) PurgeDatabase(ctx context.Context, dbID string) error {
	ops := s.NoteOps()
	if ops == nil || strings.TrimSpace(dbID) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := ops.DeleteCollection(ctx, dbID, true); err != nil {
		return err
	}
	return s.Refresh(ctx)
}

// EmptyTrash permanently deletes all soft-deleted notes, whiteboards, folders, and collections,
// then refreshes the snapshot.
func (s *AppState) EmptyTrash(ctx context.Context) error {
	ops := s.NoteOps()
	if ops == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	snap := s.Snapshot()
	var firstErr error
	recordErr := func(err error) {
		if err != nil && !errors.Is(err, noteops.ErrNotFound) && firstErr == nil {
			firstErr = err
		}
	}
	for _, db := range snap.DeletedDatabases {
		_, err := ops.DeleteCollection(ctx, db.ID, true)
		recordErr(err)
	}
	for _, n := range snap.DeletedNotes {
		_, err := ops.DeleteNote(ctx, n.ID, true)
		recordErr(err)
	}
	for _, wb := range snap.DeletedWhiteboards {
		_, err := ops.DeleteWhiteboard(ctx, wb.ID, true)
		recordErr(err)
	}
	for _, fld := range snap.DeletedFolders {
		_, err := ops.DeleteFolder(ctx, fld.ID, true)
		recordErr(err)
	}
	if err := s.Refresh(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// EmptyHiddenTrash permanently deletes all soft-deleted hidden notes, whiteboards,
// folders, and collections without touching foreground Trash, then refreshes the snapshot.
func (s *AppState) EmptyHiddenTrash(ctx context.Context) error {
	ops := s.NoteOps()
	if ops == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	snap := s.Snapshot()
	var firstErr error
	recordErr := func(err error) {
		if err != nil && !errors.Is(err, noteops.ErrNotFound) && firstErr == nil {
			firstErr = err
		}
	}
	for _, db := range snap.DeletedHiddenDatabases {
		_, err := ops.DeleteCollection(ctx, db.ID, true)
		recordErr(err)
	}
	for _, n := range snap.DeletedHiddenNotes {
		_, err := ops.DeleteNote(ctx, n.ID, true)
		recordErr(err)
	}
	for _, wb := range snap.DeletedHiddenWhiteboards {
		_, err := ops.DeleteWhiteboard(ctx, wb.ID, true)
		recordErr(err)
	}
	for _, fld := range snap.DeletedHiddenFolders {
		_, err := ops.DeleteFolder(ctx, fld.ID, true)
		recordErr(err)
	}
	if err := s.Refresh(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// GetBlobBitmap returns a cached *ui.Bitmap for the given CAS SHA-256 and maxSide (in pixels),
// or schedules async background decoding and triggers Invalidate once ready.
func (s *AppState) GetBlobBitmap(sha256 string, maxSide int) *ui.Bitmap {
	s.mu.RLock()
	bc := s.bitmapCache
	s.mu.RUnlock()
	if bc == nil {
		return nil
	}
	return bc.Get(sha256, maxSide)
}
