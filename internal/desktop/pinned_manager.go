package desktop

import (
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	// PinnedNoteDefaultTitle is the fallback native OS window title for pinned sticky notes.
	PinnedNoteDefaultTitle = "Pinned Note — Mote"
	// PinnedNoteWidth and PinnedNoteHeight define the default compact floating sticky geometry.
	PinnedNoteWidth     = 460
	PinnedNoteHeight    = 540
	PinnedNoteMinWidth  = 340
	PinnedNoteMinHeight = 300
	// PinnedNoteCascadeStepX and PinnedNoteCascadeStepY offset simultaneously opened pinned notes
	// so pinning multiple notes never stacks them invisibly on top of each other.
	PinnedNoteCascadeStepX = 28
	PinnedNoteCascadeStepY = 28
	// PinnedNoteCascadeWrap wraps cascade offsets after 8 open steps so windows stay on-screen.
	PinnedNoteCascadeWrap = 8
)

// PinnedNoteHooks connects a floating pinned note UI view/session to its native OS window
// and the main Mote desktop shell.
type PinnedNoteHooks struct {
	// IsAlwaysOnTop reports whether this pinned window is currently kept above other windows.
	IsAlwaysOnTop func() bool
	// ToggleAlwaysOnTop flips AlwaysOnTop on/off and returns the updated state.
	ToggleAlwaysOnTop func() bool
	// SetAlwaysOnTop explicitly sets AlwaysOnTop on/off.
	SetAlwaysOnTop func(on bool)
	// SetWindowTitle updates the native OS window title (e.g., as the user edits the note title).
	SetWindowTitle func(title string)
	// OpenInMainWindow flushes edits, brings the main Mote window forward, and opens this note.
	OpenInMainWindow func()
	// CloseWindow flushes edits and closes this floating pinned window.
	CloseWindow func()
	// RegisterFlush registers the session's synchronous SQLite flush callback.
	RegisterFlush func(fn func())
	// RegisterCloseCleanup registers the session's teardown callback (stops timers & unsubscribes).
	RegisterCloseCleanup func(fn func())
	// Invalidate requests a repaint of this pinned note window.
	Invalidate func()
	// RenderHTMLBlock renders an htmlBlock inside this floating window's sandboxed WebView pool.
	RenderHTMLBlock func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool
}

type windowShowHook interface{ OnShow(func()) func() }
type windowHideHook interface{ OnHide(func()) func() }
type windowMinimizeHook interface{ OnMinimize(func()) func() }
type windowRestoreHook interface{ OnRestore(func()) func() }
type windowFocusHook interface{ OnFocus(func()) func() }

// bindWindowVisibility keeps visible synchronized with non-blocking native window lifecycle
// callbacks (*mygo.Window and test doubles that expose them) so background goroutines can gate
// Invalidate() lock-free without ever invoking synchronous mygo.Window.IsVisible() off-main.
// When visible transitions from false to true, onShown (if non-nil) is invoked.
// When visible transitions from true to false, any non-nil onHidden callbacks are invoked.
func bindWindowVisibility(w any, visible *atomic.Bool, onShown func(), onHidden ...func()) func() {
	if w == nil || visible == nil {
		return nil
	}
	var offs []func()
	markVisible := func() {
		if !visible.Swap(true) && onShown != nil {
			onShown()
		}
	}
	markHidden := func() {
		if visible.Swap(false) {
			for _, fn := range onHidden {
				if fn != nil {
					fn()
				}
			}
		}
	}
	if h, ok := w.(windowShowHook); ok {
		offs = append(offs, h.OnShow(markVisible))
	}
	if h, ok := w.(windowRestoreHook); ok {
		offs = append(offs, h.OnRestore(markVisible))
	}
	if h, ok := w.(windowFocusHook); ok {
		offs = append(offs, h.OnFocus(markVisible))
	}
	if h, ok := w.(windowHideHook); ok {
		offs = append(offs, h.OnHide(markHidden))
	}
	if h, ok := w.(windowMinimizeHook); ok {
		offs = append(offs, h.OnMinimize(markHidden))
	}
	if len(offs) == 0 {
		return nil
	}
	return func() {
		for _, off := range offs {
			if off != nil {
				off()
			}
		}
	}
}

// PinnedWindow abstracts the subset of *mygo.Window used by PinnedWindowManager so the
// multi-window lifecycle can be thoroughly unit tested without a live Cocoa/GTK/Win32 event loop.
type PinnedWindow interface {
	Show()
	Focus()
	Close()
	Invalidate()
	IsDestroyed() bool
	SetAlwaysOnTop(v bool)
	IsAlwaysOnTop() bool
	SetTitle(title string)
	SetIcon(png []byte) error
	OnClose(fn func(e *mygo.CloseEvent)) (off func())
	OnClosed(fn func()) (off func())
}

// PinnedWindowDriver creates native PinnedWindow instances and reports primary display bounds.
type PinnedWindowDriver interface {
	NewWindow(opts mygo.WindowOptions) PinnedWindow
	WorkArea() mygo.Rectangle
}

type mygoPinnedWindowDriver struct{}

func (mygoPinnedWindowDriver) NewWindow(opts mygo.WindowOptions) PinnedWindow {
	return mygo.NewWindow(opts)
}

func (mygoPinnedWindowDriver) WorkArea() mygo.Rectangle {
	return mygo.Screen.PrimaryDisplay().WorkArea
}

// PinnedNoteStateKey returns the per-note StateKey so MyGo remembers each pinned note's
// desktop position and size independently across reopens.
func PinnedNoteStateKey(noteID string) string {
	return "pinned-note:" + strings.TrimSpace(noteID)
}

// NormalizePinnedNoteTitle returns a trimmed window title or PinnedNoteDefaultTitle if empty.
func NormalizePinnedNoteTitle(title string) string {
	clean := strings.TrimSpace(title)
	if clean == "" {
		return PinnedNoteDefaultTitle
	}
	return clean
}

// ComputePinnedNotePosition returns the initial top-left (x, y) coordinates for cascade slot
// on the primary display's work area. Each simultaneously open pinned note offsets by +28,+28 DIPs
// when no saved window state exists for its StateKey.
func ComputePinnedNotePosition(workArea mygo.Rectangle, slot int) (int, int) {
	if slot < 0 {
		slot = 0
	}
	baseX := 120
	baseY := 96
	if workArea.Width > 0 && workArea.Height > 0 {
		baseX = workArea.X + (workArea.Width-PinnedNoteWidth)/2
		baseY = workArea.Y + (workArea.Height-PinnedNoteHeight)/3
		if baseX < workArea.X+24 {
			baseX = workArea.X + 24
		}
		if baseY < workArea.Y+24 {
			baseY = workArea.Y + 24
		}
	}

	step := slot % PinnedNoteCascadeWrap
	x := baseX + step*PinnedNoteCascadeStepX
	y := baseY + step*PinnedNoteCascadeStepY

	if workArea.Width > 0 && workArea.Height > 0 {
		maxX := workArea.X + workArea.Width - PinnedNoteWidth - 16
		maxY := workArea.Y + workArea.Height - PinnedNoteHeight - 16
		if maxX > workArea.X+16 && x > maxX {
			x = maxX
		}
		if maxY > workArea.Y+16 && y > maxY {
			y = maxY
		}
	}
	return x, y
}

// BuildPinnedNoteWindowOptions returns the canonical pure native GPU WindowOptions
// for an independent always-on-top floating pinned note window (zero WebView / zero URL).
func BuildPinnedNoteWindowOptions(noteID, title string, x, y int, content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:                NormalizePinnedNoteTitle(title),
		Content:              content,
		Width:                PinnedNoteWidth,
		Height:               PinnedNoteHeight,
		MinWidth:             PinnedNoteMinWidth,
		MinHeight:            PinnedNoteMinHeight,
		X:                    x,
		Y:                    y,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 18},
		Vibrancy:             mygo.VibrancyGlass,
		CornerRadius:         20,
		AlwaysOnTop:          true,
		BackgroundColor:      "light-dark(#f5f9ff, #141a28)",
		StateKey:             PinnedNoteStateKey(noteID),
	}
}

// RenderDefaultPinnedNoteView draws a minimal pure-MyGo fallback pinned note window
// when Options.BuildPinnedNoteView is not provided.
func RenderDefaultPinnedNoteView(c *ui.Context, noteID, title string, hooks PinnedNoteHooks) {
	c.Root().Background(theme.BgBody())
	bar := c.TitleBar()
	displayTitle := NormalizePinnedNoteTitle(title)

	ui.Column(c).Fill().Children(func() {
		ui.Row(c).
			Height(max(bar.Height, 42)).
			Padding(0, 14, 0, max(bar.Left+10, 76)).
			Gap(8).
			AlignItems(ui.Center).
			DragWindow().
			Children(func() {
				ui.Text(c, displayTitle).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(13).
					FontWeight(500).
					TextColor(theme.Text())
				if hooks.CloseWindow != nil && ui.Button(c, "Close").Clicked() {
					hooks.CloseWindow()
				}
			})

		ui.Column(c).
			Grow(1).
			Padding(20).
			Gap(8).
			Children(func() {
				ui.Text(c, "Pinned Note ("+noteID+")").
					Font(theme.UIFamily()).
					FontSize(14).
					TextColor(theme.TextCaption())
			})
	})
}

// shouldWakePinnedNoteWindow reports whether a pinned note window displaying pinnedNoteID
// needs to repaint in response to a scoped AppState invalidation.
func shouldWakePinnedNoteWindow(pinnedNoteID string, scope state.InvalidateScope, targetID string) bool {
	switch scope {
	case state.InvalidateAll, state.InvalidateAppearance, state.InvalidateBitmap:
		return true
	case state.InvalidateNote:
		return targetID == "" || targetID == pinnedNoteID
	default:
		return false
	}
}

// PinnedWindowManagerConfig configures a PinnedWindowManager instance.
type PinnedWindowManagerConfig struct {
	Driver                    PinnedWindowDriver
	Logger                    *slog.Logger
	ResolveTitle              func(noteID string) string
	BuildView                 func(noteID string, hooks PinnedNoteHooks) func(c *ui.Context)
	FocusMainNote             func(noteID string)
	AddInvalidateSource       func(fn func()) func()
	AddScopedInvalidateSource func(fn func(scope state.InvalidateScope, targetID string)) func()
	SharedHTMLResources       *SharedHTMLPoolResources
	ShouldPersistHTMLSlot     func(slotKey string) (noteID string, ok bool)
	OnAfterPaint              func()
	OnWindowClosed            func(noteID string)
	OnOpenCountChanged        func(count int)
}

type pinnedWindowEntry struct {
	noteID           string
	slot             int
	alwaysOnTop      bool
	lastTitle        string
	win              PinnedWindow
	htmlPool         *HTMLBlockPool
	flushFn          func()
	cleanupFn        func()
	unsubInv         func()
	unsubVis         func()
	visible          atomic.Bool
	staleWhileHidden atomic.Bool
	cleanedUp        bool
}

// PinnedWindowManager coordinates multiple simultaneous, independent, always-on-top
// floating pinned note windows keyed by noteID.
type PinnedWindowManager struct {
	cfg PinnedWindowManagerConfig

	mu       sync.Mutex
	shutdown bool
	windows  map[string]*pinnedWindowEntry
}

// NewPinnedWindowManager constructs a PinnedWindowManager backed by cfg.Driver
// (defaults to native mygo.NewWindow / mygo.Screen).
func NewPinnedWindowManager(cfg PinnedWindowManagerConfig) *PinnedWindowManager {
	if cfg.Driver == nil {
		cfg.Driver = mygoPinnedWindowDriver{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &PinnedWindowManager{
		cfg:     cfg,
		windows: make(map[string]*pinnedWindowEntry),
	}
}

// PinNote opens noteID in an independent floating always-on-top desktop window.
// If noteID already has an open pinned window, it shows and focuses that window
// without creating a duplicate.
func (m *PinnedWindowManager) PinNote(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}

	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return
	}
	if existing, ok := m.windows[id]; ok {
		w := existing.win
		if w != nil && !w.IsDestroyed() {
			existing.visible.Store(true)
			existing.staleWhileHidden.Store(false)
			m.mu.Unlock()
			w.Show()
			w.Focus()
			w.Invalidate()
			return
		}
		// Stale destroyed entry; clear before reopening.
		if w != nil && w.IsDestroyed() {
			delete(m.windows, id)
		} else {
			// Window creation is already in flight on another goroutine.
			m.mu.Unlock()
			return
		}
	}

	slot := m.nextAvailableSlotLocked()
	entry := &pinnedWindowEntry{
		noteID:      id,
		slot:        slot,
		alwaysOnTop: true,
	}
	m.windows[id] = entry
	openCount := len(m.windows)
	m.mu.Unlock()

	title := PinnedNoteDefaultTitle
	if m.cfg.ResolveTitle != nil {
		title = NormalizePinnedNoteTitle(m.cfg.ResolveTitle(id))
	}
	m.mu.Lock()
	entry.lastTitle = title
	m.mu.Unlock()

	hooks := m.buildHooksForEntry(entry)

	var viewFn func(c *ui.Context)
	if m.cfg.BuildView != nil {
		viewFn = m.cfg.BuildView(id, hooks)
	}
	if viewFn == nil {
		capturedTitle := title
		viewFn = func(c *ui.Context) {
			RenderDefaultPinnedNoteView(c, id, capturedTitle, hooks)
		}
	}

	x, y := ComputePinnedNotePosition(m.cfg.Driver.WorkArea(), slot)
	winOpts := BuildPinnedNoteWindowOptions(id, title, x, y, ui.View(func(c *ui.Context) {
		entry.visible.Store(true)
		entry.staleWhileHidden.Store(false)
		m.mu.Lock()
		hp := entry.htmlPool
		m.mu.Unlock()
		if hp != nil {
			hp.BeginFrame()
		}
		viewFn(c)
		if hp != nil {
			hp.EndFrame()
		}
		if m.cfg.OnAfterPaint != nil {
			m.cfg.OnAfterPaint()
		}
	}))

	w := m.cfg.Driver.NewWindow(winOpts)
	if w == nil {
		m.mu.Lock()
		if cur, ok := m.windows[id]; ok && cur == entry {
			delete(m.windows, id)
		}
		m.mu.Unlock()
		m.cleanupEntry(entry)
		return
	}

	m.mu.Lock()
	if m.shutdown {
		if cur, ok := m.windows[id]; ok && cur == entry {
			delete(m.windows, id)
		}
		m.mu.Unlock()
		m.flushEntry(entry)
		m.cleanupEntry(entry)
		if !w.IsDestroyed() {
			w.Close()
		}
		return
	}
	entry.win = w
	entry.visible.Store(!winOpts.Hidden)
	if mw, ok := w.(*mygo.Window); ok {
		entry.htmlPool = NewHTMLBlockPool(mw, func() {
			if mw.IsDestroyed() {
				return
			}
			if !entry.visible.Load() {
				entry.staleWhileHidden.Store(true)
				return
			}
			mw.Invalidate()
		}, HTMLPoolConfig{
			MaxLiveWebViews:    DefaultSecondaryMaxLiveHTMLWebViews,
			SharedResources:    m.cfg.SharedHTMLResources,
			UseSharedDiskStore: m.cfg.SharedHTMLResources != nil && m.cfg.ShouldPersistHTMLSlot != nil,
			ShouldPersistSlot:  m.cfg.ShouldPersistHTMLSlot,
			IsWindowVisible:    entry.visible.Load,
		})
	}
	m.mu.Unlock()

	if unsubVis := bindWindowVisibility(w, &entry.visible, func() {
		if !w.IsDestroyed() && entry.staleWhileHidden.Swap(false) {
			w.Invalidate()
		}
	}, func() {
		m.destroyEntryLiveHTML(entry)
	}); unsubVis != nil {
		m.mu.Lock()
		if entry.cleanedUp {
			m.mu.Unlock()
			unsubVis()
		} else {
			entry.unsubVis = unsubVis
			m.mu.Unlock()
		}
	}

	if err := w.SetIcon(assets.AppIconPNG()); err != nil {
		m.cfg.Logger.Debug("failed to set pinned note window icon", "note_id", id, "error", err)
	}

	notifyInvalidate := func() {
		if w.IsDestroyed() {
			return
		}
		if !entry.visible.Load() {
			entry.staleWhileHidden.Store(true)
			return
		}
		w.Invalidate()
	}
	var unsub func()
	if m.cfg.AddScopedInvalidateSource != nil {
		pinnedID := id
		unsub = m.cfg.AddScopedInvalidateSource(func(scope state.InvalidateScope, targetID string) {
			if !shouldWakePinnedNoteWindow(pinnedID, scope, targetID) {
				return
			}
			notifyInvalidate()
		})
	} else if m.cfg.AddInvalidateSource != nil {
		unsub = m.cfg.AddInvalidateSource(notifyInvalidate)
	}
	if unsub != nil {
		m.mu.Lock()
		if entry.cleanedUp {
			m.mu.Unlock()
			unsub()
		} else {
			entry.unsubInv = unsub
			m.mu.Unlock()
		}
	}

	w.OnClose(func(_ *mygo.CloseEvent) {
		entry.visible.Store(false)
		m.flushEntry(entry)
		m.destroyEntryLiveHTML(entry)
	})
	w.OnClosed(func() {
		entry.visible.Store(false)
		m.handleEntryClosed(entry)
	})

	w.Focus()

	if m.cfg.OnOpenCountChanged != nil {
		m.cfg.OnOpenCountChanged(openCount)
	}
}

func (m *PinnedWindowManager) buildHooksForEntry(entry *pinnedWindowEntry) PinnedNoteHooks {
	noteID := entry.noteID
	return PinnedNoteHooks{
		IsAlwaysOnTop: func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return entry.alwaysOnTop
		},
		ToggleAlwaysOnTop: func() bool {
			return m.ToggleAlwaysOnTop(noteID)
		},
		SetAlwaysOnTop: func(on bool) {
			m.SetAlwaysOnTop(noteID, on)
		},
		SetWindowTitle: func(title string) {
			clean := NormalizePinnedNoteTitle(title)
			m.mu.Lock()
			if entry.lastTitle == clean {
				m.mu.Unlock()
				return
			}
			entry.lastTitle = clean
			w := entry.win
			m.mu.Unlock()
			if w != nil && !w.IsDestroyed() {
				w.SetTitle(clean)
			}
		},
		OpenInMainWindow: func() {
			m.flushEntry(entry)
			if m.cfg.FocusMainNote != nil {
				m.cfg.FocusMainNote(noteID)
			}
		},
		CloseWindow: func() {
			m.CloseNote(noteID)
		},
		RegisterFlush: func(fn func()) {
			m.mu.Lock()
			if !entry.cleanedUp {
				entry.flushFn = fn
			}
			m.mu.Unlock()
		},
		RegisterCloseCleanup: func(fn func()) {
			m.mu.Lock()
			if !entry.cleanedUp {
				entry.cleanupFn = fn
			}
			m.mu.Unlock()
		},
		Invalidate: func() {
			m.mu.Lock()
			w := entry.win
			m.mu.Unlock()
			if w == nil || w.IsDestroyed() {
				return
			}
			if !entry.visible.Load() {
				entry.staleWhileHidden.Store(true)
				return
			}
			w.Invalidate()
		},
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			m.mu.Lock()
			hp := entry.htmlPool
			m.mu.Unlock()
			if hp == nil {
				return false
			}
			return hp.RenderBlock(c, slotKey, rawHTML, width, dark)
		},
	}
}

func (m *PinnedWindowManager) nextAvailableSlotLocked() int {
	used := make(map[int]bool, len(m.windows))
	for _, entry := range m.windows {
		used[entry.slot] = true
	}
	for slot := 0; ; slot++ {
		if !used[slot] {
			return slot
		}
	}
}

// IsPinned reports whether noteID currently has an active open pinned window.
func (m *PinnedWindowManager) IsPinned(noteID string) bool {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.windows[id]
	if !ok {
		return false
	}
	return entry.win == nil || !entry.win.IsDestroyed()
}

// Count returns the number of currently open pinned note windows.
func (m *PinnedWindowManager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.windows)
}

// OpenNoteIDs returns a sorted snapshot of all note IDs currently open as pinned windows.
func (m *PinnedWindowManager) OpenNoteIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.windows))
	for id := range m.windows {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// IsAlwaysOnTop reports whether noteID's pinned window is currently kept always-on-top.
func (m *PinnedWindowManager) IsAlwaysOnTop(noteID string) bool {
	id := strings.TrimSpace(noteID)
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.windows[id]
	if !ok {
		return false
	}
	return entry.alwaysOnTop
}

// SetAlwaysOnTop updates the AlwaysOnTop level of noteID's pinned window.
func (m *PinnedWindowManager) SetAlwaysOnTop(noteID string, on bool) bool {
	id := strings.TrimSpace(noteID)
	m.mu.Lock()
	entry, ok := m.windows[id]
	if !ok {
		m.mu.Unlock()
		return false
	}
	entry.alwaysOnTop = on
	w := entry.win
	m.mu.Unlock()

	if w != nil && !w.IsDestroyed() {
		w.SetAlwaysOnTop(on)
		if entry.visible.Load() {
			w.Invalidate()
		} else {
			entry.staleWhileHidden.Store(true)
		}
	}
	return on
}

// ToggleAlwaysOnTop flips AlwaysOnTop on/off for noteID's pinned window and returns the new state.
func (m *PinnedWindowManager) ToggleAlwaysOnTop(noteID string) bool {
	id := strings.TrimSpace(noteID)
	m.mu.Lock()
	entry, ok := m.windows[id]
	if !ok {
		m.mu.Unlock()
		return false
	}
	next := !entry.alwaysOnTop
	entry.alwaysOnTop = next
	w := entry.win
	m.mu.Unlock()

	if w != nil && !w.IsDestroyed() {
		w.SetAlwaysOnTop(next)
		if entry.visible.Load() {
			w.Invalidate()
		} else {
			entry.staleWhileHidden.Store(true)
		}
	}
	return next
}

// CloseNote synchronously flushes noteID's pinned session and closes its floating window.
func (m *PinnedWindowManager) CloseNote(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	m.mu.Lock()
	entry, ok := m.windows[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	w := entry.win
	m.mu.Unlock()

	m.flushEntry(entry)
	if w != nil && !w.IsDestroyed() {
		w.Close()
		return
	}
	m.handleEntryClosed(entry)
}

// FlushAll synchronously flushes every currently open pinned note session to SQLite.
func (m *PinnedWindowManager) FlushAll() {
	m.mu.Lock()
	entries := make([]*pinnedWindowEntry, 0, len(m.windows))
	for _, entry := range m.windows {
		entries = append(entries, entry)
	}
	m.mu.Unlock()

	for _, entry := range entries {
		m.flushEntry(entry)
	}
}

// CloseAll synchronously flushes every open pinned note session, tears down their
// subscriptions, and closes all open pinned windows without marking the manager shut down.
// Used when switching workspaces live so notes from the previous vault do not remain open.
func (m *PinnedWindowManager) CloseAll() {
	m.mu.Lock()
	entries := make([]*pinnedWindowEntry, 0, len(m.windows))
	for _, entry := range m.windows {
		entries = append(entries, entry)
	}
	clear(m.windows)
	m.mu.Unlock()

	for _, entry := range entries {
		m.flushEntry(entry)
		m.cleanupEntry(entry)
		m.mu.Lock()
		w := entry.win
		m.mu.Unlock()
		if w != nil && !w.IsDestroyed() {
			w.Close()
		}
	}
}

// Shutdown flushes every open pinned note session synchronously, tears down subscriptions,
// and closes all pinned windows cleanly during app exit.
func (m *PinnedWindowManager) Shutdown() {
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return
	}
	m.shutdown = true
	entries := make([]*pinnedWindowEntry, 0, len(m.windows))
	for _, entry := range m.windows {
		entries = append(entries, entry)
	}
	clear(m.windows)
	m.mu.Unlock()

	for _, entry := range entries {
		m.flushEntry(entry)
		m.cleanupEntry(entry)
		m.mu.Lock()
		w := entry.win
		m.mu.Unlock()
		if w != nil && !w.IsDestroyed() {
			w.Close()
		}
	}
}

func (m *PinnedWindowManager) destroyEntryLiveHTML(entry *pinnedWindowEntry) {
	if entry == nil {
		return
	}
	m.mu.Lock()
	hp := entry.htmlPool
	m.mu.Unlock()
	if hp != nil {
		hp.DestroyAllLive()
	}
}

func (m *PinnedWindowManager) flushEntry(entry *pinnedWindowEntry) {
	if entry == nil {
		return
	}
	m.mu.Lock()
	fn := entry.flushFn
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (m *PinnedWindowManager) cleanupEntry(entry *pinnedWindowEntry) {
	if entry == nil {
		return
	}
	m.mu.Lock()
	if entry.cleanedUp {
		m.mu.Unlock()
		return
	}
	entry.cleanedUp = true
	entry.visible.Store(false)
	unsub := entry.unsubInv
	entry.unsubInv = nil
	unsubVis := entry.unsubVis
	entry.unsubVis = nil
	cleanup := entry.cleanupFn
	entry.cleanupFn = nil
	entry.flushFn = nil
	hp := entry.htmlPool
	entry.htmlPool = nil
	m.mu.Unlock()

	if hp != nil {
		hp.Close()
	}
	if unsubVis != nil {
		unsubVis()
	}
	if unsub != nil {
		unsub()
	}
	if cleanup != nil {
		cleanup()
	}
}

func (m *PinnedWindowManager) handleEntryClosed(entry *pinnedWindowEntry) {
	if entry == nil {
		return
	}
	m.flushEntry(entry)

	m.mu.Lock()
	removed := false
	if cur, ok := m.windows[entry.noteID]; ok && cur == entry {
		delete(m.windows, entry.noteID)
		removed = true
	}
	remaining := len(m.windows)
	m.mu.Unlock()

	m.cleanupEntry(entry)

	if removed && m.cfg.OnWindowClosed != nil {
		m.cfg.OnWindowClosed(entry.noteID)
	}
	if removed && m.cfg.OnOpenCountChanged != nil {
		m.cfg.OnOpenCountChanged(remaining)
	}
}
