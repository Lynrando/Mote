package state

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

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
	// Active workspace items (DeletedAt == nil)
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

	// Trash / soft-deleted items (DeletedAt != nil)
	DeletedNotes       []noteops.NoteSummary
	DeletedFolders     []noteops.FolderInfo
	DeletedWhiteboards []model.WhiteboardSummary
	DeletedDatabases   []model.Database

	// Desktop runtime preferences (<data_dir>/desktop.json)
	DesktopSettings config.DesktopSettings

	// Snapshot metadata
	Version   uint64
	Loading   bool
	LastError string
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

	mu                  sync.RWMutex
	snapshot            WorkspaceSnapshot
	noteIdx             map[string]int
	folderIdx           map[string]int
	wbIdx               map[string]int
	dbIdx               map[string]int
	tplIdx              map[string]int
	prefs               UIPrefs
	invalidateListeners map[uint64]func()
	nextListenerID      uint64
	changeListeners     map[uint64]func(model.ChangeEvent)
	nextChangeID        uint64

	history     *NavHistory
	bitmapCache *BitmapCache

	lifecycleMu sync.Mutex
	started     bool
	closed      bool
	cancel      context.CancelFunc
	refreshCh   chan struct{}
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

	s := &AppState{
		dataDir:        strings.TrimSpace(deps.DataDir),
		noteOps:        deps.NoteOps,
		blobSvc:        deps.BlobService,
		broker:         deps.Broker,
		settings:       deps.Settings,
		externalSSEURL: strings.TrimSpace(deps.ExternalSSEURL),
		logger:         logger,
		snapshot: WorkspaceSnapshot{
			Notes:              []noteops.NoteSummary{},
			Folders:            []noteops.FolderInfo{},
			Whiteboards:        []model.WhiteboardSummary{},
			Templates:          []model.Template{},
			NoteTemplates:      []model.Template{},
			Databases:          []model.Database{},
			Properties:         []model.PropertyDefinition{},
			PropertyValues:     []model.NotePropertyValue{},
			Views:              []model.View{},
			Tags:               []noteops.TagInfo{},
			BacklinkCounts:     map[string]int{},
			CommentCounts:      map[string]int{},
			DeletedNotes:       []noteops.NoteSummary{},
			DeletedFolders:     []noteops.FolderInfo{},
			DeletedWhiteboards: []model.WhiteboardSummary{},
			DeletedDatabases:   []model.Database{},
			DesktopSettings:    desktopSettings,
		},
		prefs:               LoadUIPrefs(deps.DataDir),
		invalidateListeners: make(map[uint64]func()),
		changeListeners:     make(map[uint64]func(model.ChangeEvent)),
		refreshCh:           make(chan struct{}, 1),
	}

	if deps.OnInvalidate != nil {
		s.AddInvalidateListener(deps.OnInvalidate)
	}
	s.history = NewNavHistory(NavTarget{Kind: NavHome}, s.IsNavTargetValid)
	s.bitmapCache = NewBitmapCache(deps.BlobService, defaultBitmapCacheEntries, s.Invalidate)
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

// SnapshotVersion returns the monotonically increasing version of the current WorkspaceSnapshot in O(1).
func (s *AppState) SnapshotVersion() uint64 {
	s.mu.RLock()
	v := s.snapshot.Version
	s.mu.RUnlock()
	return v
}

func (s *AppState) rebuildIndexLocked() {
	sn := &s.snapshot
	s.noteIdx = make(map[string]int, len(sn.Notes))
	for i, n := range sn.Notes {
		s.noteIdx[n.ID] = i
	}
	s.folderIdx = make(map[string]int, len(sn.Folders))
	for i, f := range sn.Folders {
		s.folderIdx[f.ID] = i
	}
	s.wbIdx = make(map[string]int, len(sn.Whiteboards))
	for i, wb := range sn.Whiteboards {
		s.wbIdx[wb.ID] = i
	}
	s.dbIdx = make(map[string]int, len(sn.Databases))
	for i, db := range sn.Databases {
		if db.DeletedAt == nil {
			s.dbIdx[db.ID] = i
		}
	}
	s.tplIdx = make(map[string]int, len(sn.Templates))
	for i, tpl := range sn.Templates {
		s.tplIdx[tpl.ID] = i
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

	desktopSettings := config.DefaultDesktopSettings()
	if deps.Settings != nil {
		desktopSettings = deps.Settings.Get()
	}
	nextDir := strings.TrimSpace(deps.DataDir)
	nextPrefs := LoadUIPrefs(nextDir)
	nextHistory := NewNavHistory(NavTarget{Kind: NavHome}, s.IsNavTargetValid)
	nextBitmapCache := NewBitmapCache(deps.BlobService, defaultBitmapCacheEntries, s.Invalidate)

	s.mu.Lock()
	oldBitmapCache := s.bitmapCache
	s.dataDir = nextDir
	s.noteOps = deps.NoteOps
	s.blobSvc = deps.BlobService
	s.broker = deps.Broker
	if deps.Settings != nil {
		s.settings = deps.Settings
	}
	s.externalSSEURL = strings.TrimSpace(deps.ExternalSSEURL)
	if deps.Logger != nil {
		s.logger = deps.Logger
	}
	nextVer := s.snapshot.Version + 1
	s.snapshot = WorkspaceSnapshot{
		Notes:              []noteops.NoteSummary{},
		Folders:            []noteops.FolderInfo{},
		Whiteboards:        []model.WhiteboardSummary{},
		Templates:          []model.Template{},
		NoteTemplates:      []model.Template{},
		Databases:          []model.Database{},
		Properties:         []model.PropertyDefinition{},
		PropertyValues:     []model.NotePropertyValue{},
		Views:              []model.View{},
		Tags:               []noteops.TagInfo{},
		BacklinkCounts:     map[string]int{},
		CommentCounts:      map[string]int{},
		DeletedNotes:       []noteops.NoteSummary{},
		DeletedFolders:     []noteops.FolderInfo{},
		DeletedWhiteboards: []model.WhiteboardSummary{},
		DeletedDatabases:   []model.Database{},
		DesktopSettings:    desktopSettings,
		Version:            nextVer,
	}
	s.prefs = nextPrefs
	s.history = nextHistory
	s.bitmapCache = nextBitmapCache
	s.rebuildIndexLocked()
	s.mu.Unlock()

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

// Invalidate notifies all registered MyGo windows to redraw. Safe from any goroutine.
func (s *AppState) Invalidate() {
	s.mu.RLock()
	listeners := make([]func(), 0, len(s.invalidateListeners))
	for _, fn := range s.invalidateListeners {
		listeners = append(listeners, fn)
	}
	s.mu.RUnlock()

	for _, fn := range listeners {
		fn()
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

	if broker != nil {
		ch, unsub := broker.Subscribe()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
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
					s.RefreshAsync()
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

	// Kick off initial snapshot load.
	s.RefreshAsync()
}

// Close terminates all background loops and bitmap decoders and waits for them to exit.
func (s *AppState) Close() {
	s.lifecycleMu.Lock()
	if s.closed {
		s.lifecycleMu.Unlock()
		return
	}
	s.closed = true
	cancel := s.cancel
	s.lifecycleMu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
	s.mu.RLock()
	bc := s.bitmapCache
	s.mu.RUnlock()
	if bc != nil {
		bc.Close()
	}
}

func (s *AppState) refreshLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.refreshCh:
			if err := s.Refresh(ctx); err != nil && ctx.Err() == nil {
				s.logger.Warn("native workspace refresh failed", "error", err)
			}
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
				s.ClearBitmapCache()
			}
			s.notifyChange(ev)
			s.RefreshAsync()
		}
	}
	return scanner.Err()
}

// RefreshAsync schedules a non-blocking coalesced workspace refresh.
// If Start() has not been called, it launches a one-off background refresh goroutine.
func (s *AppState) RefreshAsync() {
	s.lifecycleMu.Lock()
	started := s.started
	closed := s.closed
	s.lifecycleMu.Unlock()

	if closed {
		return
	}
	if started {
		select {
		case s.refreshCh <- struct{}{}:
		default:
			// A refresh is already queued; coalescing avoids redundant work.
		}
		return
	}
	go func() {
		_ = s.Refresh(context.Background())
	}()
}

// Refresh synchronously reloads the complete workspace snapshot from noteops.Service and
// DesktopSettingsStore, updates memory atomically under the lock, and calls Invalidate().
func (s *AppState) Refresh(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.RLock()
	settingsStore := s.settings
	noteOps := s.noteOps
	s.mu.RUnlock()

	desktopSettings := config.DefaultDesktopSettings()
	if settingsStore != nil {
		desktopSettings = settingsStore.Get()
	}

	if noteOps == nil {
		s.mu.Lock()
		s.snapshot.DesktopSettings = desktopSettings
		s.snapshot.Version++
		s.snapshot.Loading = false
		s.snapshot.LastError = ""
		s.mu.Unlock()
		s.Invalidate()
		return nil
	}

	s.mu.Lock()
	s.snapshot.Loading = true
	s.mu.Unlock()

	ws, err := noteOps.GetWorkspace(ctx)
	if err != nil {
		s.mu.Lock()
		s.snapshot.Loading = false
		s.snapshot.LastError = err.Error()
		s.mu.Unlock()
		s.Invalidate()
		return err
	}

	allBoards, err := noteOps.ListWhiteboards(ctx, true, true)
	if err != nil {
		s.mu.Lock()
		s.snapshot.Loading = false
		s.snapshot.LastError = err.Error()
		s.mu.Unlock()
		s.Invalidate()
		return err
	}

	activeNotes := make([]noteops.NoteSummary, 0, len(ws.Notes))
	deletedNotes := make([]noteops.NoteSummary, 0)
	for _, n := range ws.Notes {
		if n.DeletedAt == nil {
			activeNotes = append(activeNotes, n)
		} else {
			deletedNotes = append(deletedNotes, n)
		}
	}

	activeFolders := make([]noteops.FolderInfo, 0, len(ws.Folders))
	deletedFolders := make([]noteops.FolderInfo, 0)
	for _, f := range ws.Folders {
		if f.DeletedAt == nil {
			activeFolders = append(activeFolders, f)
		} else {
			deletedFolders = append(deletedFolders, f)
		}
	}

	// Preserve resolved FolderIDs from GetWorkspace for active boards while collecting deleted boards.
	activeBoards := ws.Whiteboards
	if activeBoards == nil {
		activeBoards = []model.WhiteboardSummary{}
	}
	deletedBoards := make([]model.WhiteboardSummary, 0)
	for _, wb := range allBoards {
		if wb.DeletedAt != nil {
			deletedBoards = append(deletedBoards, wb)
		}
	}

	activeDBs := make([]model.Database, 0, len(ws.Databases))
	deletedDBs := make([]model.Database, 0)
	var primaryDB *model.Database
	for _, d := range ws.Databases {
		if d.DeletedAt == nil {
			activeDBs = append(activeDBs, d)
			if primaryDB == nil {
				cp := d
				primaryDB = &cp
			}
		} else {
			deletedDBs = append(deletedDBs, d)
		}
	}
	sort.SliceStable(deletedDBs, func(i, j int) bool {
		var di, dj int64
		if deletedDBs[i].DeletedAt != nil {
			di = *deletedDBs[i].DeletedAt
		}
		if deletedDBs[j].DeletedAt != nil {
			dj = *deletedDBs[j].DeletedAt
		}
		if di != dj {
			return di > dj
		}
		if deletedDBs[i].UpdatedAt != deletedDBs[j].UpdatedAt {
			return deletedDBs[i].UpdatedAt > deletedDBs[j].UpdatedAt
		}
		return deletedDBs[i].ID < deletedDBs[j].ID
	})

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
	noteTemplates := []model.Template{}
	if allNoteTpls, tplErr := noteOps.ListTemplates(ctx, "note"); tplErr == nil {
		for _, tpl := range allNoteTpls {
			if tpl.DeletedAt != nil {
				continue
			}
			if tpl.DatabaseID != nil && strings.TrimSpace(*tpl.DatabaseID) != "" {
				continue
			}
			noteTemplates = append(noteTemplates, tpl)
		}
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
	tags := ws.Tags
	if tags == nil {
		tags = []noteops.TagInfo{}
	}
	backlinks := ws.BacklinkCounts
	if backlinks == nil {
		backlinks = map[string]int{}
	}
	commentCounts := ws.CommentCounts
	if commentCounts == nil {
		commentCounts = map[string]int{}
	}

	s.mu.Lock()
	nextVer := s.snapshot.Version + 1
	s.snapshot = WorkspaceSnapshot{
		Notes:              activeNotes,
		Folders:            activeFolders,
		Whiteboards:        activeBoards,
		Templates:          templates,
		NoteTemplates:      noteTemplates,
		Database:           primaryDB,
		Databases:          activeDBs,
		Properties:         activeProps,
		PropertyValues:     propVals,
		Views:              activeViews,
		Tags:               tags,
		BacklinkCounts:     backlinks,
		CommentCounts:      commentCounts,
		DeletedNotes:       deletedNotes,
		DeletedFolders:     deletedFolders,
		DeletedWhiteboards: deletedBoards,
		DeletedDatabases:   deletedDBs,
		DesktopSettings:    desktopSettings,
		Version:            nextVer,
		Loading:            false,
		LastError:          "",
	}
	s.rebuildIndexLocked()
	s.mu.Unlock()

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

// UpdatePrefs applies mutate to UIPrefs, normalizes and atomically persists to <data_dir>/ui_prefs.json,
// and triggers window invalidation.
func (s *AppState) UpdatePrefs(mutate func(*UIPrefs)) error {
	if mutate == nil {
		return nil
	}
	s.mu.Lock()
	next := s.prefs.Clone()
	mutate(&next)
	next = next.Normalize()
	s.prefs = next
	dataDir := s.dataDir
	s.mu.Unlock()

	err := SaveUIPrefs(dataDir, next)
	s.Invalidate()
	return err
}

// RecordRecentNote prepends docID (note or standalone whiteboard) to RecentNoteIDs (max 8)
// and persists ui_prefs.json.
func (s *AppState) RecordRecentNote(noteID string) error {
	clean := strings.TrimSpace(noteID)
	if clean == "" {
		return nil
	}
	return s.UpdatePrefs(func(p *UIPrefs) {
		p.RecentNoteIDs = PushRecentNoteID(p.RecentNoteIDs, clean)
	})
}

// Navigate pushes target onto NavHistory, records recent document (note or whiteboard)
// if applicable, and invalidates UI.
func (s *AppState) Navigate(target NavTarget) {
	if target.Kind == "" {
		return
	}
	s.History().Push(target)
	if (target.Kind == NavNote || target.Kind == NavWhiteboard) && strings.TrimSpace(target.ID) != "" {
		_ = s.RecordRecentNote(target.ID)
		return
	}
	s.Invalidate()
}

// NavigateBack moves backward in NavHistory (skipping deleted items) and invalidates UI on success.
func (s *AppState) NavigateBack() (NavTarget, bool) {
	target, ok := s.History().Back()
	if ok {
		if (target.Kind == NavNote || target.Kind == NavWhiteboard) && strings.TrimSpace(target.ID) != "" {
			_ = s.RecordRecentNote(target.ID)
		} else {
			s.Invalidate()
		}
	}
	return target, ok
}

// NavigateForward moves forward in NavHistory (skipping deleted items) and invalidates UI on success.
func (s *AppState) NavigateForward() (NavTarget, bool) {
	target, ok := s.History().Forward()
	if ok {
		if (target.Kind == NavNote || target.Kind == NavWhiteboard) && strings.TrimSpace(target.ID) != "" {
			_ = s.RecordRecentNote(target.ID)
		} else {
			s.Invalidate()
		}
	}
	return target, ok
}

// IsNavTargetValid checks whether target still resolves to an active workspace item.
func (s *AppState) IsNavTargetValid(target NavTarget) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	switch target.Kind {
	case NavHome, NavWhiteboards, NavTemplates, NavTrash, NavTags, NavTag:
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

// PatchNotePropertyValues applies one or more persisted NotePropertyValue updates directly into
// the in-memory WorkspaceSnapshot (bumping Version and calling Invalidate immediately) so single-cell
// and batch Collection edits render with zero full-workspace SQLite round-trips on the UI thread,
// while queueing a coalesced background RefreshAsync when the AppState loop is active.
func (s *AppState) PatchNotePropertyValues(pvs ...model.NotePropertyValue) {
	if len(pvs) == 0 {
		return
	}
	s.mu.Lock()
	next := make([]model.NotePropertyValue, len(s.snapshot.PropertyValues), len(s.snapshot.PropertyValues)+len(pvs))
	copy(next, s.snapshot.PropertyValues)
	if len(pvs) > 4 {
		type pvKey struct{ noteID, propID string }
		idxMap := make(map[pvKey]int, len(next))
		for i, cur := range next {
			idxMap[pvKey{cur.NoteID, cur.PropertyID}] = i
		}
		for _, pv := range pvs {
			k := pvKey{pv.NoteID, pv.PropertyID}
			if idx, ok := idxMap[k]; ok {
				next[idx] = pv
			} else {
				idxMap[k] = len(next)
				next = append(next, pv)
			}
		}
	} else {
		for _, pv := range pvs {
			replaced := false
			for i := range next {
				if next[i].NoteID == pv.NoteID && next[i].PropertyID == pv.PropertyID {
					next[i] = pv
					replaced = true
					break
				}
			}
			if !replaced {
				next = append(next, pv)
			}
		}
	}
	s.snapshot.PropertyValues = next
	s.snapshot.Version++
	s.mu.Unlock()

	s.Invalidate()
	s.lifecycleMu.Lock()
	started := s.started && !s.closed
	s.lifecycleMu.Unlock()
	if started {
		s.RefreshAsync()
	}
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

// FindDatabase looks up an active Collection (Database) by ID in O(1).
func (s *AppState) FindDatabase(id string) (model.Database, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.dbIdx[id]; ok && idx < len(s.snapshot.Databases) {
		return s.snapshot.Databases[idx], true
	}
	return model.Database{}, false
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
