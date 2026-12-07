package desktop_test

import (
	"bytes"
	"image/png"
	"reflect"
	"sync"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/desktop"
)

type fakePinnedWindow struct {
	mu          sync.Mutex
	opts        mygo.WindowOptions
	title       string
	alwaysOnTop bool
	hidden      bool
	destroyed   bool
	showCount   int
	focusCount  int
	invCount    int
	closeCount  int
	iconBytes   []byte
	titleCalls   []string
	onCloseFns   []func(e *mygo.CloseEvent)
	onClosedFns  []func()
	onShowFns    []func()
	onHideFns    []func()
	onMinFns     []func()
	onRestoreFns []func()
	onFocusFns   []func()
}

func (w *fakePinnedWindow) Show() {
	w.mu.Lock()
	wasHidden := w.hidden
	w.hidden = false
	w.showCount++
	cbs := append([]func(){}, w.onShowFns...)
	w.mu.Unlock()
	if wasHidden {
		for _, fn := range cbs {
			fn()
		}
	}
}

func (w *fakePinnedWindow) Hide() {
	w.mu.Lock()
	if w.hidden {
		w.mu.Unlock()
		return
	}
	w.hidden = true
	cbs := append([]func(){}, w.onHideFns...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

func (w *fakePinnedWindow) Minimize() {
	w.mu.Lock()
	cbs := append([]func(){}, w.onMinFns...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

func (w *fakePinnedWindow) Restore() {
	w.mu.Lock()
	cbs := append([]func(){}, w.onRestoreFns...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

// IsVisible deliberately panics to ensure PinnedWindowManager never invokes synchronous
// native IsVisible() checks (which block on the main thread and can deadlock).
func (w *fakePinnedWindow) IsVisible() bool {
	panic("PinnedWindowManager must not call synchronous IsVisible()")
}

func (w *fakePinnedWindow) isShown() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.hidden
}

func (w *fakePinnedWindow) invalidateCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.invCount
}

func (w *fakePinnedWindow) Focus() {
	w.mu.Lock()
	w.focusCount++
	cbs := append([]func(){}, w.onFocusFns...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

func (w *fakePinnedWindow) Close() {
	w.mu.Lock()
	if w.destroyed {
		w.mu.Unlock()
		return
	}
	w.closeCount++
	closeCbs := append([]func(e *mygo.CloseEvent){}, w.onCloseFns...)
	closedCbs := append([]func(){}, w.onClosedFns...)
	w.mu.Unlock()

	for _, fn := range closeCbs {
		fn(nil)
	}

	w.mu.Lock()
	w.destroyed = true
	w.mu.Unlock()

	for _, fn := range closedCbs {
		fn()
	}
}

func (w *fakePinnedWindow) Invalidate() {
	w.mu.Lock()
	w.invCount++
	w.mu.Unlock()
}

func (w *fakePinnedWindow) IsDestroyed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.destroyed
}

func (w *fakePinnedWindow) SetAlwaysOnTop(v bool) {
	w.mu.Lock()
	w.alwaysOnTop = v
	w.mu.Unlock()
}

func (w *fakePinnedWindow) IsAlwaysOnTop() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.alwaysOnTop
}

func (w *fakePinnedWindow) SetTitle(title string) {
	w.mu.Lock()
	w.title = title
	w.titleCalls = append(w.titleCalls, title)
	w.mu.Unlock()
}

func (w *fakePinnedWindow) SetIcon(pngBytes []byte) error {
	w.mu.Lock()
	w.iconBytes = append([]byte(nil), pngBytes...)
	w.mu.Unlock()
	return nil
}

func (w *fakePinnedWindow) OnClose(fn func(e *mygo.CloseEvent)) func() {
	w.mu.Lock()
	w.onCloseFns = append(w.onCloseFns, fn)
	w.mu.Unlock()
	return func() {}
}

func (w *fakePinnedWindow) OnClosed(fn func()) func() {
	w.mu.Lock()
	w.onClosedFns = append(w.onClosedFns, fn)
	w.mu.Unlock()
	return func() {}
}

func (w *fakePinnedWindow) OnShow(fn func()) func() {
	w.mu.Lock()
	idx := len(w.onShowFns)
	w.onShowFns = append(w.onShowFns, fn)
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		w.onShowFns[idx] = func() {}
		w.mu.Unlock()
	}
}

func (w *fakePinnedWindow) OnHide(fn func()) func() {
	w.mu.Lock()
	idx := len(w.onHideFns)
	w.onHideFns = append(w.onHideFns, fn)
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		w.onHideFns[idx] = func() {}
		w.mu.Unlock()
	}
}

func (w *fakePinnedWindow) OnMinimize(fn func()) func() {
	w.mu.Lock()
	idx := len(w.onMinFns)
	w.onMinFns = append(w.onMinFns, fn)
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		w.onMinFns[idx] = func() {}
		w.mu.Unlock()
	}
}

func (w *fakePinnedWindow) OnRestore(fn func()) func() {
	w.mu.Lock()
	idx := len(w.onRestoreFns)
	w.onRestoreFns = append(w.onRestoreFns, fn)
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		w.onRestoreFns[idx] = func() {}
		w.mu.Unlock()
	}
}

func (w *fakePinnedWindow) OnFocus(fn func()) func() {
	w.mu.Lock()
	idx := len(w.onFocusFns)
	w.onFocusFns = append(w.onFocusFns, fn)
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		w.onFocusFns[idx] = func() {}
		w.mu.Unlock()
	}
}

type fakePinnedDriver struct {
	mu       sync.Mutex
	workArea mygo.Rectangle
	created  []*fakePinnedWindow
}

func (d *fakePinnedDriver) NewWindow(opts mygo.WindowOptions) desktop.PinnedWindow {
	w := &fakePinnedWindow{
		opts:        opts,
		title:       opts.Title,
		alwaysOnTop: opts.AlwaysOnTop,
	}
	d.mu.Lock()
	d.created = append(d.created, w)
	d.mu.Unlock()
	return w
}

func (d *fakePinnedDriver) WorkArea() mygo.Rectangle {
	return d.workArea
}

func TestPinnedWindowManagerMultiOpenCascadeDedupeAndOptions(t *testing.T) {
	driver := &fakePinnedDriver{
		workArea: mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875},
	}

	titles := map[string]string{
		"note-1": "Sprint Goals",
		"note-2": "",
		"note-3": "Design Review",
		"note-4": "Meeting Scratchpad",
	}
	hooksByNote := make(map[string]desktop.PinnedNoteHooks)
	mgr := desktop.NewPinnedWindowManager(desktop.PinnedWindowManagerConfig{
		Driver:       driver,
		ResolveTitle: func(noteID string) string { return titles[noteID] },
		BuildView: func(noteID string, hooks desktop.PinnedNoteHooks) func(c *ui.Context) {
			hooksByNote[noteID] = hooks
			return func(c *ui.Context) {
				desktop.RenderDefaultPinnedNoteView(c, noteID, titles[noteID], hooks)
			}
		},
	})

	// Pin 3 distinct notes -> must create 3 independent native windows with distinct StateKeys & +28px cascade.
	mgr.PinNote("note-1")
	mgr.PinNote("note-2")
	mgr.PinNote("note-3")

	if mgr.Count() != 3 {
		t.Fatalf("Count() = %d, want 3", mgr.Count())
	}
	if got := mgr.OpenNoteIDs(); !reflect.DeepEqual(got, []string{"note-1", "note-2", "note-3"}) {
		t.Fatalf("OpenNoteIDs() = %v, want [note-1 note-2 note-3]", got)
	}
	if len(driver.created) != 3 {
		t.Fatalf("created window count = %d, want 3", len(driver.created))
	}

	w1, w2, w3 := driver.created[0], driver.created[1], driver.created[2]

	// Verify canonical window options and branding icon on every pinned window.
	for i, tc := range []struct {
		win      *fakePinnedWindow
		wantKey  string
		wantName string
	}{
		{w1, "pinned-note:note-1", "Sprint Goals"},
		{w2, "pinned-note:note-2", desktop.PinnedNoteDefaultTitle},
		{w3, "pinned-note:note-3", "Design Review"},
	} {
		o := tc.win.opts
		if o.URL != "" || o.Content == nil {
			t.Fatalf("window %d must be pure native ui.Content (no URL), got URL=%q Content=%v", i, o.URL, o.Content)
		}
		if o.Title != tc.wantName {
			t.Errorf("window %d Title = %q, want %q", i, o.Title, tc.wantName)
		}
		if o.StateKey != tc.wantKey {
			t.Errorf("window %d StateKey = %q, want %q", i, o.StateKey, tc.wantKey)
		}
		if o.Width != 460 || o.Height != 540 || o.MinWidth != 340 || o.MinHeight != 300 {
			t.Errorf("window %d geometry = %dx%d (min %dx%d), want 460x540 (min 340x300)",
				i, o.Width, o.Height, o.MinWidth, o.MinHeight)
		}
		if o.TitleBarStyle != mygo.TitleBarHidden {
			t.Errorf("window %d TitleBarStyle = %q, want %q", i, o.TitleBarStyle, mygo.TitleBarHidden)
		}
		if o.TrafficLightPosition == nil || o.TrafficLightPosition.X != 16 || o.TrafficLightPosition.Y != 18 {
			t.Errorf("window %d TrafficLightPosition = %+v, want {16 18}", i, o.TrafficLightPosition)
		}
		if o.Vibrancy != mygo.VibrancySidebar || o.CornerRadius != 16 || !o.AlwaysOnTop {
			t.Errorf("window %d vibrancy/radius/top = (%q, %d, %v), want (sidebar, 16, true)",
				i, o.Vibrancy, o.CornerRadius, o.AlwaysOnTop)
		}
		if len(tc.win.iconBytes) == 0 {
			t.Errorf("window %d expected AppIconPNG set via SetIcon", i)
		} else if _, err := png.Decode(bytes.NewReader(tc.win.iconBytes)); err != nil {
			t.Errorf("window %d invalid PNG icon: %v", i, err)
		}
	}

	// Verify exact +28px, +28px cascade offsets across simultaneous windows.
	if w2.opts.X-w1.opts.X != 28 || w2.opts.Y-w1.opts.Y != 28 {
		t.Fatalf("expected w2 offset (+28,+28) from w1, got w1=(%d,%d) w2=(%d,%d)",
			w1.opts.X, w1.opts.Y, w2.opts.X, w2.opts.Y)
	}
	if w3.opts.X-w2.opts.X != 28 || w3.opts.Y-w2.opts.Y != 28 {
		t.Fatalf("expected w3 offset (+28,+28) from w2, got w2=(%d,%d) w3=(%d,%d)",
			w2.opts.X, w2.opts.Y, w3.opts.X, w3.opts.Y)
	}

	// Pinning an already-open note MUST focus & show existing window without creating a duplicate!
	prevShow, prevFocus := w2.showCount, w2.focusCount
	mgr.PinNote("note-2")
	if len(driver.created) != 3 || mgr.Count() != 3 {
		t.Fatalf("duplicate window created on re-pin! created=%d count=%d", len(driver.created), mgr.Count())
	}
	if w2.showCount != prevShow+1 || w2.focusCount != prevFocus+1 {
		t.Fatalf("expected existing w2 shown & focused, show=%d->%d focus=%d->%d",
			prevShow, w2.showCount, prevFocus, w2.focusCount)
	}

	// Closing middle window (note-2) frees cascade slot 1 so a 4th note reuses slot 1 without stacking on note-1 or note-3.
	mgr.CloseNote("note-2")
	mgr.PinNote("note-4")
	w4 := driver.created[3]
	if w4.opts.X != w2.opts.X || w4.opts.Y != w2.opts.Y {
		t.Fatalf("expected note-4 to reuse freed slot 1 (%d,%d), got (%d,%d)",
			w2.opts.X, w2.opts.Y, w4.opts.X, w4.opts.Y)
	}
}

func TestPinnedWindowManagerAlwaysOnTopToggleAndTitleSync(t *testing.T) {
	driver := &fakePinnedDriver{}
	var hooks desktop.PinnedNoteHooks
	mgr := desktop.NewPinnedWindowManager(desktop.PinnedWindowManagerConfig{
		Driver:       driver,
		ResolveTitle: func(string) string { return "Initial" },
		BuildView: func(_ string, h desktop.PinnedNoteHooks) func(c *ui.Context) {
			hooks = h
			return func(*ui.Context) {}
		},
	})

	mgr.PinNote("n-top")
	w := driver.created[0]

	if !mgr.IsAlwaysOnTop("n-top") || !hooks.IsAlwaysOnTop() || !w.IsAlwaysOnTop() {
		t.Fatal("expected AlwaysOnTop=true initially")
	}

	// Toggle off via hooks
	if next := hooks.ToggleAlwaysOnTop(); next {
		t.Fatal("expected ToggleAlwaysOnTop to return false")
	}
	if mgr.IsAlwaysOnTop("n-top") || hooks.IsAlwaysOnTop() || w.IsAlwaysOnTop() {
		t.Fatal("expected AlwaysOnTop=false after first toggle")
	}

	// Toggle back on via manager
	if next := mgr.ToggleAlwaysOnTop("n-top"); !next {
		t.Fatal("expected ToggleAlwaysOnTop to return true")
	}
	if !mgr.IsAlwaysOnTop("n-top") || !hooks.IsAlwaysOnTop() || !w.IsAlwaysOnTop() {
		t.Fatal("expected AlwaysOnTop=true after second toggle")
	}

	// Window title updates deduplicate identical titles and fall back when empty.
	hooks.SetWindowTitle("Initial") // same as initial -> no redundant SetTitle call
	if len(w.titleCalls) != 0 {
		t.Fatalf("expected no redundant SetTitle call, got %v", w.titleCalls)
	}
	hooks.SetWindowTitle("Renamed Note")
	hooks.SetWindowTitle("Renamed Note") // duplicate -> ignored
	hooks.SetWindowTitle("   ")          // empty -> default fallback
	wantTitles := []string{"Renamed Note", desktop.PinnedNoteDefaultTitle}
	if !reflect.DeepEqual(w.titleCalls, wantTitles) {
		t.Fatalf("titleCalls = %v, want %v", w.titleCalls, wantTitles)
	}
}

func TestPinnedWindowManagerIndependentCloseOpenInMainAndShutdownFlush(t *testing.T) {
	driver := &fakePinnedDriver{}

	flushCount := make(map[string]int)
	cleanupCount := make(map[string]int)
	unsubCount := make(map[string]int)
	var closedOrder []string
	var focusedMain []string
	hooksByNote := make(map[string]desktop.PinnedNoteHooks)

	var mu sync.Mutex
	invListeners := make(map[int]func())
	nextID := 0

	mgr := desktop.NewPinnedWindowManager(desktop.PinnedWindowManagerConfig{
		Driver: driver,
		BuildView: func(noteID string, hooks desktop.PinnedNoteHooks) func(c *ui.Context) {
			hooksByNote[noteID] = hooks
			hooks.RegisterFlush(func() {
				mu.Lock()
				flushCount[noteID]++
				mu.Unlock()
			})
			hooks.RegisterCloseCleanup(func() {
				mu.Lock()
				cleanupCount[noteID]++
				mu.Unlock()
			})
			return func(*ui.Context) {}
		},
		FocusMainNote: func(noteID string) {
			mu.Lock()
			focusedMain = append(focusedMain, noteID)
			mu.Unlock()
		},
		AddInvalidateSource: func(fn func()) func() {
			mu.Lock()
			nextID++
			id := nextID
			invListeners[id] = fn
			mu.Unlock()
			return func() {
				mu.Lock()
				delete(invListeners, id)
				unsubCount["unsub"]++
				mu.Unlock()
			}
		},
		OnWindowClosed: func(noteID string) {
			mu.Lock()
			closedOrder = append(closedOrder, noteID)
			mu.Unlock()
		},
	})

	mgr.PinNote("n-a")
	mgr.PinNote("n-b")
	mgr.PinNote("n-c")

	// Open in main window flushes n-b synchronously and delegates FocusMainNote("n-b").
	hooksByNote["n-b"].OpenInMainWindow()
	if flushCount["n-b"] != 1 || flushCount["n-a"] != 0 || flushCount["n-c"] != 0 {
		t.Fatalf("expected only n-b flushed on OpenInMainWindow, counts=%v", flushCount)
	}
	if !reflect.DeepEqual(focusedMain, []string{"n-b"}) {
		t.Fatalf("focusedMain = %v, want [n-b]", focusedMain)
	}

	// Close ONLY n-a (simulating native window close button / hooks.CloseWindow).
	hooksByNote["n-a"].CloseWindow()
	if mgr.IsPinned("n-a") || !mgr.IsPinned("n-b") || !mgr.IsPinned("n-c") {
		t.Fatalf("expected only n-a closed, open=%v", mgr.OpenNoteIDs())
	}
	if flushCount["n-a"] == 0 || cleanupCount["n-a"] != 1 {
		t.Fatalf("expected n-a flushed and cleaned up once, flush=%v cleanup=%v", flushCount, cleanupCount)
	}
	if flushCount["n-c"] != 0 || cleanupCount["n-b"] != 0 || cleanupCount["n-c"] != 0 {
		t.Fatalf("closing n-a must not disturb n-b or n-c: flush=%v cleanup=%v", flushCount, cleanupCount)
	}
	if !reflect.DeepEqual(closedOrder, []string{"n-a"}) {
		t.Fatalf("closedOrder = %v, want [n-a]", closedOrder)
	}

	// Shutdown must synchronously flush ALL remaining open pinned windows (n-b and n-c),
	// release all listeners cleanly once, and close their windows.
	beforeB := flushCount["n-b"]
	mgr.Shutdown()
	mgr.Shutdown() // idempotent

	if mgr.Count() != 0 {
		t.Fatalf("expected Count=0 after Shutdown, got %d", mgr.Count())
	}
	if flushCount["n-b"] <= beforeB || flushCount["n-c"] == 0 {
		t.Fatalf("expected n-b and n-c flushed during Shutdown, counts=%v", flushCount)
	}
	if cleanupCount["n-b"] != 1 || cleanupCount["n-c"] != 1 {
		t.Fatalf("expected each remaining window cleaned up exactly once, cleanup=%v", cleanupCount)
	}
	if len(invListeners) != 0 || unsubCount["unsub"] != 3 {
		t.Fatalf("expected all 3 invalidate listeners unsubscribed, remaining=%d unsub=%v", len(invListeners), unsubCount)
	}
	for i, w := range driver.created {
		if !w.IsDestroyed() {
			t.Errorf("window %d expected destroyed after Shutdown", i)
		}
	}

	// Pinning after Shutdown is a safe no-op.
	mgr.PinNote("n-after")
	if mgr.Count() != 0 || len(driver.created) != 3 {
		t.Fatalf("PinNote after Shutdown must be a no-op, count=%d created=%d", mgr.Count(), len(driver.created))
	}
}

func TestRenderDefaultPinnedNoteViewWithoutPanic(t *testing.T) {
	closed := false
	tt := ui.NewTester(func(c *ui.Context) {
		desktop.RenderDefaultPinnedNoteView(c, "note-1", "Sticky Preview", desktop.PinnedNoteHooks{
			CloseWindow: func() { closed = true },
		})
	}, desktop.PinnedNoteWidth, desktop.PinnedNoteHeight)
	tt.SetDark(true)
	tt.SetDark(false)
	if !tt.HasText("Sticky Preview") {
		t.Fatalf("expected fallback title in default view, texts=%v", tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("click fallback Close: %v", err)
	}
	if !closed {
		t.Fatal("expected fallback Close button to invoke CloseWindow hook")
	}
}

type minimalPinnedWindow struct {
	alwaysOnTop bool
	destroyed   bool
	invCount    int
}

func (w *minimalPinnedWindow) Show()                                       {}
func (w *minimalPinnedWindow) Focus()                                      {}
func (w *minimalPinnedWindow) Close()                                      { w.destroyed = true }
func (w *minimalPinnedWindow) Invalidate()                                 { w.invCount++ }
func (w *minimalPinnedWindow) IsDestroyed() bool                           { return w.destroyed }
func (w *minimalPinnedWindow) SetAlwaysOnTop(v bool)                       { w.alwaysOnTop = v }
func (w *minimalPinnedWindow) IsAlwaysOnTop() bool                         { return w.alwaysOnTop }
func (w *minimalPinnedWindow) SetTitle(string)                             {}
func (w *minimalPinnedWindow) SetIcon([]byte) error                        { return nil }
func (w *minimalPinnedWindow) OnClose(func(*mygo.CloseEvent)) func()       { return func() {} }
func (w *minimalPinnedWindow) OnClosed(func()) func()                      { return func() {} }

func TestPinnedWindowManagerSkipsInvalidateWhenHidden(t *testing.T) {
	driver := &fakePinnedDriver{}
	var hooks desktop.PinnedNoteHooks
	var broadcast func()
	mgr := desktop.NewPinnedWindowManager(desktop.PinnedWindowManagerConfig{
		Driver: driver,
		BuildView: func(_ string, h desktop.PinnedNoteHooks) func(c *ui.Context) {
			hooks = h
			return func(*ui.Context) {}
		},
		AddInvalidateSource: func(fn func()) func() {
			broadcast = fn
			return func() {}
		},
	})
	defer mgr.Shutdown()

	mgr.PinNote("note-vis")
	w := driver.created[0]

	broadcast()
	if got := w.invalidateCount(); got != 1 {
		t.Fatalf("visible broadcast invCount = %d, want 1", got)
	}
	hooks.Invalidate()
	if got := w.invalidateCount(); got != 2 {
		t.Fatalf("visible hooks.Invalidate invCount = %d, want 2", got)
	}

	// Hidden pinned windows must skip Invalidate() on broadcasts, direct hook calls, and AlwaysOnTop updates
	// without ever invoking synchronous IsVisible().
	w.Hide()
	broadcast()
	hooks.Invalidate()
	mgr.SetAlwaysOnTop("note-vis", false)
	if w.IsAlwaysOnTop() {
		t.Fatal("expected SetAlwaysOnTop(false) to update hidden window state")
	}
	mgr.ToggleAlwaysOnTop("note-vis")
	if !w.IsAlwaysOnTop() {
		t.Fatal("expected ToggleAlwaysOnTop to restore true on hidden window")
	}
	if got := w.invalidateCount(); got != 2 {
		t.Fatalf("hidden window should not invalidate, invCount = %d, want 2", got)
	}

	// Re-pinning shows the window and explicitly invalidates it once (no duplicate repaint from OnShow).
	mgr.PinNote("note-vis")
	if got := w.invalidateCount(); got != 3 || !w.isShown() {
		t.Fatalf("expected re-pin to show & invalidate once, visible=%v invCount=%d", w.isShown(), got)
	}

	// Minimizing pauses invalidations; restoring with NO pending changes skips spurious repaint.
	w.Minimize()
	w.Restore()
	if got := w.invalidateCount(); got != 3 {
		t.Fatalf("clean minimize/restore should not invalidate, invCount = %d, want 3", got)
	}

	// Minimizing with pending broadcasts suppresses repaint until Restore(), then coalesces into one repaint.
	w.Minimize()
	broadcast()
	broadcast()
	hooks.Invalidate()
	if got := w.invalidateCount(); got != 3 {
		t.Fatalf("minimized window should not invalidate, invCount = %d, want 3", got)
	}
	w.Restore()
	if got := w.invalidateCount(); got != 4 {
		t.Fatalf("restored dirty window invCount = %d, want 4", got)
	}

	// Windows not implementing optional lifecycle hooks default to visible for backwards compatibility.
	var minWin *minimalPinnedWindow
	var minBroadcast func()
	minMgr := desktop.NewPinnedWindowManager(desktop.PinnedWindowManagerConfig{
		Driver: minimalPinnedDriverFunc(func(opts mygo.WindowOptions) desktop.PinnedWindow {
			minWin = &minimalPinnedWindow{alwaysOnTop: opts.AlwaysOnTop}
			return minWin
		}),
		AddInvalidateSource: func(fn func()) func() {
			minBroadcast = fn
			return func() {}
		},
	})
	defer minMgr.Shutdown()
	minMgr.PinNote("note-min")
	minBroadcast()
	if minWin.invCount != 1 {
		t.Fatalf("minimal window without visibility hooks invCount = %d, want 1", minWin.invCount)
	}
}

type minimalPinnedDriverFunc func(opts mygo.WindowOptions) desktop.PinnedWindow

func (f minimalPinnedDriverFunc) NewWindow(opts mygo.WindowOptions) desktop.PinnedWindow {
	return f(opts)
}
func (f minimalPinnedDriverFunc) WorkArea() mygo.Rectangle { return mygo.Rectangle{} }
