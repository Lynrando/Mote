package desktop_test

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type fakeExtMDWindow struct {
	mu              sync.Mutex
	opts            mygo.WindowOptions
	title           string
	hidden          bool
	destroyed       bool
	showCount       int
	focusCount      int
	invCount        int
	closeCount      int
	preventedCount  int
	documentEdited  bool
	representedFile string
	iconBytes       []byte
	titleCalls      []string
	onCloseFns      []func(e *mygo.CloseEvent)
	onClosedFns     []func()
	onShowFns       []func()
	onHideFns       []func()
	onMinFns        []func()
	onRestoreFns    []func()
	onFocusFns      []func()
}

func (w *fakeExtMDWindow) Show() {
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

func (w *fakeExtMDWindow) Hide() {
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

func (w *fakeExtMDWindow) Minimize() {
	w.mu.Lock()
	cbs := append([]func(){}, w.onMinFns...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

func (w *fakeExtMDWindow) Restore() {
	w.mu.Lock()
	cbs := append([]func(){}, w.onRestoreFns...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

// IsVisible deliberately panics to ensure ExternalMDWindowManager never invokes synchronous
// native IsVisible() checks (which block on the main thread and can deadlock).
func (w *fakeExtMDWindow) IsVisible() bool {
	panic("ExternalMDWindowManager must not call synchronous IsVisible()")
}

func (w *fakeExtMDWindow) invalidateCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.invCount
}

func (w *fakeExtMDWindow) Focus() {
	w.mu.Lock()
	w.focusCount++
	cbs := append([]func(){}, w.onFocusFns...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

func (w *fakeExtMDWindow) Close() {
	w.mu.Lock()
	if w.destroyed {
		w.mu.Unlock()
		return
	}
	w.closeCount++
	closeCbs := append([]func(e *mygo.CloseEvent){}, w.onCloseFns...)
	closedCbs := append([]func(){}, w.onClosedFns...)
	w.mu.Unlock()

	ev := &mygo.CloseEvent{}
	for _, fn := range closeCbs {
		fn(ev)
	}
	if ev.DefaultPrevented() {
		w.mu.Lock()
		w.preventedCount++
		w.mu.Unlock()
		return
	}

	w.mu.Lock()
	w.destroyed = true
	w.mu.Unlock()

	for _, fn := range closedCbs {
		fn()
	}
}

func (w *fakeExtMDWindow) SetDocumentEdited(edited bool) {
	w.mu.Lock()
	w.documentEdited = edited
	w.mu.Unlock()
}

func (w *fakeExtMDWindow) SetRepresentedFile(path string) {
	w.mu.Lock()
	w.representedFile = path
	w.mu.Unlock()
}

func (w *fakeExtMDWindow) Invalidate() {
	w.mu.Lock()
	w.invCount++
	w.mu.Unlock()
}

func (w *fakeExtMDWindow) IsDestroyed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.destroyed
}

func (w *fakeExtMDWindow) SetTitle(title string) {
	w.mu.Lock()
	w.title = title
	w.titleCalls = append(w.titleCalls, title)
	w.mu.Unlock()
}

func (w *fakeExtMDWindow) SetIcon(pngBytes []byte) error {
	w.mu.Lock()
	w.iconBytes = append([]byte(nil), pngBytes...)
	w.mu.Unlock()
	return nil
}

func (w *fakeExtMDWindow) OnClose(fn func(e *mygo.CloseEvent)) func() {
	w.mu.Lock()
	w.onCloseFns = append(w.onCloseFns, fn)
	w.mu.Unlock()
	return func() {}
}

func (w *fakeExtMDWindow) OnClosed(fn func()) func() {
	w.mu.Lock()
	w.onClosedFns = append(w.onClosedFns, fn)
	w.mu.Unlock()
	return func() {}
}

func (w *fakeExtMDWindow) OnShow(fn func()) func() {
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

func (w *fakeExtMDWindow) OnHide(fn func()) func() {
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

func (w *fakeExtMDWindow) OnMinimize(fn func()) func() {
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

func (w *fakeExtMDWindow) OnRestore(fn func()) func() {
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

func (w *fakeExtMDWindow) OnFocus(fn func()) func() {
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

type fakeExtMDDriver struct {
	mu       sync.Mutex
	workArea mygo.Rectangle
	created  []*fakeExtMDWindow
}

func (d *fakeExtMDDriver) NewWindow(opts mygo.WindowOptions) desktop.ExternalMDWindow {
	w := &fakeExtMDWindow{
		opts:  opts,
		title: opts.Title,
	}
	d.mu.Lock()
	d.created = append(d.created, w)
	d.mu.Unlock()
	return w
}

func (d *fakeExtMDDriver) WorkArea() mygo.Rectangle {
	return d.workArea
}

func TestExternalMDWindowManagerMultiOpenCascadeDedupeAndOptions(t *testing.T) {
	dir := t.TempDir()
	fileA := filepath.Join(dir, "readme.md")
	fileB := filepath.Join(dir, "spec.markdown")
	fileC := filepath.Join(dir, "notes.mdown")
	fileD := filepath.Join(dir, "guide.mkd")
	for _, f := range []string{fileA, fileB, fileC, fileD} {
		if err := os.WriteFile(f, []byte("# "+filepath.Base(f)+"\n"), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", f, err)
		}
	}
	// Create a symlink to fileB to verify EvalSymlinks canonical path deduplication!
	symlinkB := filepath.Join(dir, "alias-spec.md")
	if err := os.Symlink(fileB, symlinkB); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	driver := &fakeExtMDDriver{
		workArea: mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875},
	}
	mgr := desktop.NewExternalMDWindowManager(desktop.ExternalMDWindowManagerConfig{
		Driver: driver,
		BuildView: func(filePath string, hooks desktop.ExternalMDHooks) func(c *ui.Context) {
			return func(c *ui.Context) {
				desktop.RenderDefaultExternalMDView(c, filePath, hooks)
			}
		},
	})

	if !mgr.OpenFile(fileA) || !mgr.OpenFile(fileB) || !mgr.OpenFile(fileC) {
		t.Fatal("expected OpenFile to succeed for all 3 distinct Markdown files")
	}
	if mgr.Count() != 3 || len(driver.created) != 3 {
		t.Fatalf("Count=%d created=%d, want 3", mgr.Count(), len(driver.created))
	}

	w1, w2, w3 := driver.created[0], driver.created[1], driver.created[2]
	wantTitles := []string{"readme.md — Mote", "spec.markdown — Mote", "notes.mdown — Mote"}
	for i, w := range []*fakeExtMDWindow{w1, w2, w3} {
		o := w.opts
		if o.URL != "" || o.Content == nil {
			t.Fatalf("window %d must use pure native ui.Content, got URL=%q Content=%v", i, o.URL, o.Content)
		}
		if o.Title != wantTitles[i] {
			t.Errorf("window %d Title = %q, want %q", i, o.Title, wantTitles[i])
		}
		if o.Width != 820 || o.Height != 720 || o.MinWidth != 520 || o.MinHeight != 400 {
			t.Errorf("window %d geometry = %dx%d (min %dx%d), want 820x720 (min 520x400)",
				i, o.Width, o.Height, o.MinWidth, o.MinHeight)
		}
		if o.TitleBarStyle != mygo.TitleBarHidden {
			t.Errorf("window %d TitleBarStyle = %q, want %q", i, o.TitleBarStyle, mygo.TitleBarHidden)
		}
		if o.TrafficLightPosition == nil || o.TrafficLightPosition.X != 16 || o.TrafficLightPosition.Y != 18 {
			t.Errorf("window %d TrafficLightPosition = %+v, want {16 18}", i, o.TrafficLightPosition)
		}
		if o.Vibrancy != mygo.VibrancyGlass || o.CornerRadius != 20 {
			t.Errorf("window %d vibrancy/radius = (%q, %d), want (glass, 20)", i, o.Vibrancy, o.CornerRadius)
		}
		if o.AlwaysOnTop {
			t.Errorf("window %d AlwaysOnTop = true, want false (regular standalone document window)", i)
		}
		if len(w.iconBytes) == 0 {
			t.Errorf("window %d expected AppIconPNG set via SetIcon", i)
		} else if _, err := png.Decode(bytes.NewReader(w.iconBytes)); err != nil {
			t.Errorf("window %d invalid PNG icon: %v", i, err)
		}
	}

	// Verify +28px, +28px cascade across simultaneous windows.
	if w2.opts.X-w1.opts.X != 28 || w2.opts.Y-w1.opts.Y != 28 {
		t.Fatalf("expected w2 offset (+28,+28) from w1, got w1=(%d,%d) w2=(%d,%d)",
			w1.opts.X, w1.opts.Y, w2.opts.X, w2.opts.Y)
	}
	if w3.opts.X-w2.opts.X != 28 || w3.opts.Y-w2.opts.Y != 28 {
		t.Fatalf("expected w3 offset (+28,+28) from w2, got w2=(%d,%d) w3=(%d,%d)",
			w2.opts.X, w2.opts.Y, w3.opts.X, w3.opts.Y)
	}

	// Re-opening same file via direct path, dirty relative path, file:// URL, or symlink
	// MUST focus existing window without creating duplicates!
	prevShow, prevFocus := w2.showCount, w2.focusCount
	mgr.OpenFile(fileB)
	mgr.OpenFile(filepath.Join(dir, ".", "spec.markdown"))
	mgr.OpenFile("file://" + filepath.ToSlash(fileB))
	mgr.OpenFile(symlinkB)

	if len(driver.created) != 3 || mgr.Count() != 3 {
		t.Fatalf("duplicate window created on reopen! created=%d count=%d", len(driver.created), mgr.Count())
	}
	if w2.showCount != prevShow+4 || w2.focusCount != prevFocus+4 {
		t.Fatalf("expected existing w2 shown & focused 4 times, show=%d->%d focus=%d->%d",
			prevShow, w2.showCount, prevFocus, w2.focusCount)
	}

	// Closing middle window frees cascade slot 1 so the 4th file reuses slot 1 cleanly.
	mgr.CloseFile(fileB)
	if mgr.IsOpen(fileB) || mgr.Count() != 2 {
		t.Fatalf("expected fileB closed, isOpen=%v count=%d", mgr.IsOpen(fileB), mgr.Count())
	}
	mgr.OpenFile(fileD)
	w4 := driver.created[3]
	if w4.opts.X != w2.opts.X || w4.opts.Y != w2.opts.Y {
		t.Fatalf("expected fileD to reuse freed slot 1 (%d,%d), got (%d,%d)",
			w2.opts.X, w2.opts.Y, w4.opts.X, w4.opts.Y)
	}
}

func TestExternalMDWindowManagerColdPreReadyQueueAndSecondInstance(t *testing.T) {
	workDir := t.TempDir()
	subDir := filepath.Join(workDir, "docs")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	coldFile := filepath.Join(workDir, "cold.md")
	warmRelFile := filepath.Join(subDir, "second.markdown")
	extraFile := filepath.Join(workDir, "third.md")
	for _, f := range []string{coldFile, warmRelFile, extraFile} {
		if err := os.WriteFile(f, []byte("# Doc\n"), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", f, err)
		}
	}

	driver := &fakeExtMDDriver{
		workArea: mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875},
	}
	var openedLog []string
	mgr := desktop.NewExternalMDWindowManager(desktop.ExternalMDWindowManagerConfig{
		Driver:        driver,
		StartDeferred: true, // simulates cold launch before mygo.App.WhenReady fires
		OnFileOpened: func(path string) {
			openedLog = append(openedLog, desktop.CanonicalExternalMDPath(path))
		},
	})

	// 1. Pre-ready OnOpenFile events MUST queue without calling NewWindow yet!
	if !mgr.EnqueueOrOpen(coldFile) {
		t.Fatal("expected coldFile accepted into pre-ready queue")
	}
	// Duplicate pre-ready enqueue of the same path deduplicates cleanly.
	if !mgr.EnqueueOrOpen(coldFile) {
		t.Fatal("expected duplicate coldFile accepted/deduplicated")
	}
	// Non-markdown path is ignored safely.
	if mgr.EnqueueOrOpen(filepath.Join(workDir, "ignore.txt")) {
		t.Fatal("non-markdown file must be rejected by EnqueueOrOpen")
	}
	if mgr.PendingCount() != 1 || mgr.Count() != 0 || len(driver.created) != 0 {
		t.Fatalf("expected 1 pending and 0 windows before MarkReady, pending=%d count=%d created=%d",
			mgr.PendingCount(), mgr.Count(), len(driver.created))
	}

	// 2. WhenReady calls MarkReady() -> flushes queue and opens coldFile window!
	flushed := mgr.MarkReady()
	if flushed != 1 || mgr.PendingCount() != 0 || mgr.Count() != 1 || len(driver.created) != 1 {
		t.Fatalf("MarkReady mismatch: flushed=%d pending=%d count=%d created=%d",
			flushed, mgr.PendingCount(), mgr.Count(), len(driver.created))
	}
	if !mgr.IsOpen(coldFile) {
		t.Fatalf("expected %s open after MarkReady", coldFile)
	}

	// 3. Warm OnSecondInstance with relative path against workingDir + desktop flags!
	handled := mgr.HandleSecondInstance(
		[]string{"desktop", "--data", "/tmp/other", "./docs/second.markdown", "third.md"},
		workDir,
	)
	if handled != 2 {
		t.Fatalf("HandleSecondInstance handled = %d, want 2", handled)
	}
	if mgr.Count() != 3 || !mgr.IsOpen(warmRelFile) || !mgr.IsOpen(extraFile) {
		t.Fatalf("expected relative second-instance files opened, count=%d openPaths=%v", mgr.Count(), mgr.OpenPaths())
	}

	// 4. Second instance with NO markdown args returns 0 so caller focuses main window.
	if n := mgr.HandleSecondInstance([]string{"--data", "/tmp/mote"}, workDir); n != 0 {
		t.Fatalf("expected 0 markdown files for flag-only second instance, got %d", n)
	}

	wantOpened := []string{
		desktop.CanonicalExternalMDPath(coldFile),
		desktop.CanonicalExternalMDPath(warmRelFile),
		desktop.CanonicalExternalMDPath(extraFile),
	}
	if !reflect.DeepEqual(openedLog, wantOpened) {
		t.Fatalf("openedLog = %v, want %v", openedLog, wantOpened)
	}
}

func TestExternalMDWindowManagerHooksCleanupAndShutdown(t *testing.T) {
	dir := t.TempDir()
	fileA := filepath.Join(dir, "a.md")
	fileB := filepath.Join(dir, "b.md")
	_ = os.WriteFile(fileA, []byte("A"), 0o644)
	_ = os.WriteFile(fileB, []byte("B"), 0o644)

	driver := &fakeExtMDDriver{}
	var (
		mu          sync.Mutex
		cleanups    = make(map[string]int)
		focusedNote []string
		closedLog   []string
		unsubCount  int
		hooksByFile = make(map[string]desktop.ExternalMDHooks)
	)

	mgr := desktop.NewExternalMDWindowManager(desktop.ExternalMDWindowManagerConfig{
		Driver: driver,
		BuildView: func(filePath string, hooks desktop.ExternalMDHooks) func(c *ui.Context) {
			canon := desktop.CanonicalExternalMDPath(filePath)
			hooksByFile[canon] = hooks
			hooks.RegisterCloseCleanup(func() {
				mu.Lock()
				cleanups[canon]++
				mu.Unlock()
			})
			return func(*ui.Context) {}
		},
		FocusMainNote: func(noteID string) {
			mu.Lock()
			focusedNote = append(focusedNote, noteID)
			mu.Unlock()
		},
		AddInvalidateSource: func(_ func()) func() {
			return func() {
				mu.Lock()
				unsubCount++
				mu.Unlock()
			}
		},
		OnWindowClosed: func(filePath string) {
			mu.Lock()
			closedLog = append(closedLog, desktop.CanonicalExternalMDPath(filePath))
			mu.Unlock()
		},
	})

	mgr.OpenFile(fileA)
	mgr.OpenFile(fileB)

	canonA := desktop.CanonicalExternalMDPath(fileA)
	canonB := desktop.CanonicalExternalMDPath(fileB)

	// OpenNoteInMainWindow forwards imported note ID to FocusMainNote.
	hooksByFile[canonA].OpenNoteInMainWindow("note-imported-123")
	if !reflect.DeepEqual(focusedNote, []string{"note-imported-123"}) {
		t.Fatalf("focusedNote = %v, want [note-imported-123]", focusedNote)
	}

	// Closing fileA cleans up only fileA.
	hooksByFile[canonA].CloseWindow()
	if mgr.IsOpen(fileA) || !mgr.IsOpen(fileB) {
		t.Fatalf("expected only fileA closed, open=%v", mgr.OpenPaths())
	}
	if cleanups[canonA] != 1 || cleanups[canonB] != 0 {
		t.Fatalf("unexpected cleanup counts after closing A: %v", cleanups)
	}
	if !reflect.DeepEqual(closedLog, []string{canonA}) {
		t.Fatalf("closedLog = %v, want [%s]", closedLog, canonA)
	}

	// Shutdown cleans up and closes remaining fileB idempotently.
	mgr.Shutdown()
	mgr.Shutdown()

	if mgr.Count() != 0 || cleanups[canonB] != 1 || unsubCount != 2 {
		t.Fatalf("unexpected state after Shutdown: count=%d cleanups=%v unsub=%d", mgr.Count(), cleanups, unsubCount)
	}
	for i, w := range driver.created {
		if !w.IsDestroyed() {
			t.Errorf("window %d expected destroyed after Shutdown", i)
		}
	}

	// Opening after Shutdown is a safe no-op.
	if mgr.OpenFile(fileA) || mgr.Count() != 0 {
		t.Fatal("OpenFile after Shutdown must be a no-op")
	}
}

func TestRenderDefaultExternalMDViewWithoutPanic(t *testing.T) {
	closed := false
	tt := ui.NewTester(func(c *ui.Context) {
		desktop.RenderDefaultExternalMDView(c, "/tmp/demo.md", desktop.ExternalMDHooks{
			CloseWindow: func() { closed = true },
		})
	}, desktop.ExternalMDWidth, desktop.ExternalMDHeight)
	tt.SetDark(true)
	tt.SetDark(false)
	if !tt.HasText("demo.md — Mote") {
		t.Fatalf("expected formatted title in fallback view, texts=%v", tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("click Close: %v", err)
	}
	if !closed {
		t.Fatal("expected Close button to invoke CloseWindow hook")
	}
}

func TestExternalMDWindowManagerCloseGuardForceCloseAndAllowQuit(t *testing.T) {
	dir := t.TempDir()
	cleanFile := filepath.Join(dir, "clean.md")
	dirtyFile := filepath.Join(dir, "dirty.md")
	_ = os.WriteFile(cleanFile, []byte("# Clean\n"), 0o644)
	_ = os.WriteFile(dirtyFile, []byte("# Dirty\n"), 0o644)

	driver := &fakeExtMDDriver{}
	var (
		mu          sync.Mutex
		dirtyByPath = map[string]bool{
			desktop.CanonicalExternalMDPath(cleanFile): false,
			desktop.CanonicalExternalMDPath(dirtyFile): true,
		}
		guardCalls  = make(map[string]int)
		cleanups    = make(map[string]int)
		hooksByPath = make(map[string]desktop.ExternalMDHooks)
	)

	mgr := desktop.NewExternalMDWindowManager(desktop.ExternalMDWindowManagerConfig{
		Driver: driver,
		BuildView: func(filePath string, hooks desktop.ExternalMDHooks) func(c *ui.Context) {
			canon := desktop.CanonicalExternalMDPath(filePath)
			mu.Lock()
			hooksByPath[canon] = hooks
			mu.Unlock()
			hooks.RegisterCloseGuard(func() bool {
				mu.Lock()
				defer mu.Unlock()
				guardCalls[canon]++
				return !dirtyByPath[canon]
			})
			hooks.RegisterCloseCleanup(func() {
				mu.Lock()
				cleanups[canon]++
				mu.Unlock()
			})
			return func(*ui.Context) {}
		},
	})

	if !mgr.OpenFile(cleanFile) || !mgr.OpenFile(dirtyFile) {
		t.Fatal("expected both files to open")
	}

	canonClean := desktop.CanonicalExternalMDPath(cleanFile)
	canonDirty := desktop.CanonicalExternalMDPath(dirtyFile)
	wClean := driver.created[0]
	wDirty := driver.created[1]

	if wClean.representedFile != cleanFile || wDirty.representedFile != dirtyFile {
		t.Fatalf("expected representedFile set on open, got %q and %q", wClean.representedFile, wDirty.representedFile)
	}

	hooksByPath[canonDirty].SetDocumentEdited(true)
	if !wDirty.documentEdited {
		t.Fatal("expected SetDocumentEdited(true) forwarded to window")
	}

	// 1. Clean close proceeds immediately without preventing default.
	mgr.CloseFile(cleanFile)
	if mgr.IsOpen(cleanFile) || !wClean.IsDestroyed() || wClean.preventedCount != 0 {
		t.Fatalf("expected clean file to close immediately, isOpen=%v destroyed=%v prevented=%d",
			mgr.IsOpen(cleanFile), wClean.IsDestroyed(), wClean.preventedCount)
	}
	if cleanups[canonClean] != 1 {
		t.Fatalf("expected clean file cleanup once, got %d", cleanups[canonClean])
	}

	// 2. Dirty close is intercepted: OnClose prevents default, window stays open & alive, no cleanup yet.
	prevInv := wDirty.invCount
	mgr.CloseFile(dirtyFile)
	if !mgr.IsOpen(dirtyFile) || wDirty.IsDestroyed() {
		t.Fatalf("dirty window must stay open when guard returns false, isOpen=%v destroyed=%v",
			mgr.IsOpen(dirtyFile), wDirty.IsDestroyed())
	}
	if wDirty.preventedCount != 1 || guardCalls[canonDirty] != 1 || cleanups[canonDirty] != 0 {
		t.Fatalf("unexpected dirty guard state: prevented=%d guardCalls=%d cleanups=%d",
			wDirty.preventedCount, guardCalls[canonDirty], cleanups[canonDirty])
	}
	if wDirty.invCount <= prevInv {
		t.Fatalf("expected dirty close interception to invalidate window so prompt paints")
	}

	// 3. AllowQuit returns false and brings the dirty window forward to show its prompt.
	prevFocus := wDirty.focusCount
	if mgr.AllowQuit() {
		t.Fatal("AllowQuit must return false while a standalone Markdown window is dirty")
	}
	if wDirty.focusCount <= prevFocus {
		t.Fatal("AllowQuit should focus the dirty window so its close prompt is visible")
	}

	// 4. ForceCloseWindow bypasses the dirty guard cleanly (used by Discard / Save & Close).
	hooksByPath[canonDirty].ForceCloseWindow()
	if mgr.IsOpen(dirtyFile) || !wDirty.IsDestroyed() {
		t.Fatalf("ForceCloseWindow must bypass guard and close window, isOpen=%v destroyed=%v",
			mgr.IsOpen(dirtyFile), wDirty.IsDestroyed())
	}
	if cleanups[canonDirty] != 1 {
		t.Fatalf("expected dirty file cleanup once after ForceCloseWindow, got %d", cleanups[canonDirty])
	}
	if !mgr.AllowQuit() {
		t.Fatal("AllowQuit should return true once no dirty windows remain")
	}
}

func TestExternalMDWindowManagerShutdownBypassesDirtyGuard(t *testing.T) {
	dir := t.TempDir()
	dirtyFile := filepath.Join(dir, "shutdown-dirty.md")
	_ = os.WriteFile(dirtyFile, []byte("# Shutdown\n"), 0o644)

	driver := &fakeExtMDDriver{}
	mgr := desktop.NewExternalMDWindowManager(desktop.ExternalMDWindowManagerConfig{
		Driver: driver,
		BuildView: func(_ string, hooks desktop.ExternalMDHooks) func(c *ui.Context) {
			hooks.RegisterCloseGuard(func() bool { return false })
			return func(*ui.Context) {}
		},
	})
	if !mgr.OpenFile(dirtyFile) {
		t.Fatal("expected OpenFile to succeed")
	}
	w := driver.created[0]
	mgr.Shutdown()
	if !w.IsDestroyed() || mgr.Count() != 0 {
		t.Fatalf("Shutdown must bypass close guard and destroy window, destroyed=%v count=%d", w.IsDestroyed(), mgr.Count())
	}
}

func TestExternalMDWindowManagerSkipsHiddenAndFiltersSharedInvalidation(t *testing.T) {
	prevDark := theme.Dark()
	prevSurface := theme.Surface()
	prevOpaque := theme.OpaqueWindow()
	prevFamily := theme.UIFamily()
	t.Cleanup(func() {
		theme.SetDark(prevDark)
		theme.SetSurface(prevSurface)
		theme.SetOpaqueWindow(prevOpaque)
		theme.SetUIFontScale("")
		theme.SetUIFamily(prevFamily)
	})
	theme.SetDark(false)
	theme.SetSurface(theme.SurfaceGlass)
	theme.SetOpaqueWindow(false)
	theme.SetUIFontScale("")
	theme.SetUIFamily("")

	dir := t.TempDir()
	mdFile := filepath.Join(dir, "standalone.md")
	if err := os.WriteFile(mdFile, []byte("# Standalone\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var prefsMu sync.Mutex
	prefs := state.DefaultUIPrefs()
	var bitmapGen uint64
	readPrefs := func() desktop.ExternalMDAppearance {
		prefsMu.Lock()
		p := prefs
		bg := bitmapGen
		prefsMu.Unlock()
		a := desktop.ExternalMDAppearanceFromPrefs(p)
		a.BitmapGen = bg
		return a
	}

	driver := &fakeExtMDDriver{}
	var hooks desktop.ExternalMDHooks
	var broadcast func()
	mgr := desktop.NewExternalMDWindowManager(desktop.ExternalMDWindowManagerConfig{
		Driver: driver,
		BuildView: func(_ string, h desktop.ExternalMDHooks) func(c *ui.Context) {
			hooks = h
			return func(*ui.Context) {}
		},
		AddInvalidateSource: func(fn func()) func() {
			broadcast = fn
			return func() {}
		},
		ReadAppearance: readPrefs,
	})
	defer mgr.Shutdown()

	if !mgr.OpenFile(mdFile) {
		t.Fatal("expected OpenFile to succeed")
	}
	w := driver.created[0]

	// 1. Unrelated workspace broadcasts (e.g. main-window typing/sidebar toggle) must NOT repaint external .md.
	broadcast()
	prefsMu.Lock()
	prefs.SidebarCollapsed = true
	prefs.RecentNoteIDs = []string{"note-99"}
	prefsMu.Unlock()
	broadcast()
	if got := w.invalidateCount(); got != 0 {
		t.Fatalf("unrelated broadcasts triggered %d invalidations, want 0", got)
	}

	// 2. Every shared theme / font / width / typography change MUST immediately trigger Invalidate().
	assertTriggers := func(label string, mutate func()) {
		t.Helper()
		before := w.invalidateCount()
		mutate()
		broadcast()
		if got := w.invalidateCount(); got != before+1 {
			t.Fatalf("%s: invCount = %d, want %d", label, got, before+1)
		}
		// Duplicate broadcast with no further change must be skipped.
		broadcast()
		if got := w.invalidateCount(); got != before+1 {
			t.Fatalf("%s (unchanged repeat): invCount = %d, want %d", label, got, before+1)
		}
	}

	assertTriggers("OS dark switch", func() { theme.SetDark(true) })
	assertTriggers("OS light switch", func() { theme.SetDark(false) })
	assertTriggers("ThemeMode pref dark", func() {
		prefsMu.Lock()
		prefs.ThemeMode = state.ThemeDark
		prefsMu.Unlock()
	})
	assertTriggers("UIFontScale large", func() {
		prefsMu.Lock()
		prefs.UIFontScale = state.UIFontScaleLarge
		prefsMu.Unlock()
	})
	assertTriggers("PageWidth wide", func() {
		prefsMu.Lock()
		prefs.PageWidth = state.PageWidthWide
		prefsMu.Unlock()
	})
	assertTriggers("Typography craft", func() {
		prefsMu.Lock()
		prefs.Typography = state.TypographyCraft
		prefsMu.Unlock()
	})
	assertTriggers("OpaqueWindow true", func() {
		prefsMu.Lock()
		prefs.OpaqueWindow = true
		prefsMu.Unlock()
	})
	assertTriggers("live theme UIFamily", func() { theme.SetUIFamily("Inter") })
	assertTriggers("async bitmap decode gen bump", func() {
		prefsMu.Lock()
		bitmapGen++
		prefsMu.Unlock()
	})

	// 3. Own invalidations via hooks.Invalidate() always repaint when visible even if appearance is unchanged.
	beforeSelf := w.invalidateCount()
	hooks.Invalidate()
	if got := w.invalidateCount(); got != beforeSelf+1 {
		t.Fatalf("hooks.Invalidate invCount = %d, want %d", got, beforeSelf+1)
	}

	// 4. Hidden window with only unrelated broadcasts skips both while hidden AND on Show().
	w.Hide()
	prefsMu.Lock()
	prefs.SidebarCollapsed = false
	prefsMu.Unlock()
	broadcast()
	if got := w.invalidateCount(); got != beforeSelf+1 {
		t.Fatalf("hidden unrelated broadcast should skip invalidation, invCount = %d, want %d", got, beforeSelf+1)
	}
	w.Show()
	if got := w.invalidateCount(); got != beforeSelf+1 {
		t.Fatalf("showing window with no pending appearance/self delta should not invalidate, invCount = %d, want %d", got, beforeSelf+1)
	}

	// 5. Hidden window skips both shared and self invalidations AND retains pending appearance delta.
	w.Hide()
	prefsMu.Lock()
	prefs.PageWidth = state.PageWidthFull
	prefsMu.Unlock()
	broadcast()
	hooks.Invalidate()
	if got := w.invalidateCount(); got != beforeSelf+1 {
		t.Fatalf("hidden window should skip invalidation, invCount = %d, want %d", got, beforeSelf+1)
	}

	// Once shown again, the pending PageWidthFull delta flushes immediately as a single invalidation,
	// and an immediate repeat broadcast with no further change is skipped.
	w.Show()
	if got := w.invalidateCount(); got != beforeSelf+2 {
		t.Fatalf("unhidden window missed pending pref delta on Show, invCount = %d, want %d", got, beforeSelf+2)
	}
	broadcast()
	if got := w.invalidateCount(); got != beforeSelf+2 {
		t.Fatalf("duplicate broadcast after Show should skip, invCount = %d, want %d", got, beforeSelf+2)
	}

	// 6. Minimized window suppresses async bitmap decode repaint until Restore(), then repaints once.
	w.Minimize()
	prefsMu.Lock()
	bitmapGen++
	prefsMu.Unlock()
	broadcast()
	if got := w.invalidateCount(); got != beforeSelf+2 {
		t.Fatalf("minimized window should skip bitmap broadcast, invCount = %d, want %d", got, beforeSelf+2)
	}
	w.Restore()
	if got := w.invalidateCount(); got != beforeSelf+3 {
		t.Fatalf("restored window missed pending bitmap gen delta, invCount = %d, want %d", got, beforeSelf+3)
	}

	// 7. Without ReadAppearance (nil), visible broadcasts pass through, hidden broadcasts are skipped,
	// and Show() replays a single coalesced invalidation.
	passDriver := &fakeExtMDDriver{}
	var passBroadcast func()
	passMgr := desktop.NewExternalMDWindowManager(desktop.ExternalMDWindowManagerConfig{
		Driver: passDriver,
		AddInvalidateSource: func(fn func()) func() {
			passBroadcast = fn
			return func() {}
		},
	})
	defer passMgr.Shutdown()
	if !passMgr.OpenFile(mdFile) {
		t.Fatal("expected passMgr OpenFile to succeed")
	}
	pw := passDriver.created[0]
	passBroadcast()
	if got := pw.invalidateCount(); got != 1 {
		t.Fatalf("nil ReadAppearance visible invCount = %d, want 1", got)
	}
	pw.Hide()
	passBroadcast()
	passBroadcast()
	if got := pw.invalidateCount(); got != 1 {
		t.Fatalf("nil ReadAppearance hidden invCount = %d, want 1", got)
	}
	pw.Show()
	if got := pw.invalidateCount(); got != 2 {
		t.Fatalf("nil ReadAppearance Show after hidden broadcast invCount = %d, want 2", got)
	}
}

func TestExternalMDWindowManagerFocusHook(t *testing.T) {
	dir := t.TempDir()
	mdFile := filepath.Join(dir, "note.md")
	if err := os.WriteFile(mdFile, []byte("# Hello\n"), 0o644); err != nil {
		t.Fatalf("write md: %v", err)
	}

	var focusCalls atomic.Int32
	driver := &fakeExtMDDriver{workArea: mygo.Rectangle{Width: 1440, Height: 900}}
	mgr := desktop.NewExternalMDWindowManager(desktop.ExternalMDWindowManagerConfig{
		Driver: driver,
		BuildView: func(_ string, h desktop.ExternalMDHooks) func(c *ui.Context) {
			if h.RegisterFocusHook != nil {
				h.RegisterFocusHook(func() {
					focusCalls.Add(1)
				})
			}
			return func(*ui.Context) {}
		},
	})
	defer mgr.Shutdown()

	if !mgr.OpenFile(mdFile) {
		t.Fatal("expected OpenFile to succeed")
	}
	w := driver.created[0]
	before := focusCalls.Load()

	// Simulated OS focus transition fires the registered focus hook.
	w.mu.Lock()
	cbs := append([]func(){}, w.onFocusFns...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
	if got := focusCalls.Load(); got != before+1 {
		t.Fatalf("focusCalls after OS focus = %d, want %d", got, before+1)
	}

	// Re-opening the same file path triggers focus check immediately.
	beforeReopen := focusCalls.Load()
	if !mgr.OpenFile(mdFile) {
		t.Fatal("expected duplicate OpenFile to focus existing window")
	}
	if got := focusCalls.Load(); got <= beforeReopen {
		t.Fatalf("expected duplicate OpenFile to invoke focus hook (before=%d, after=%d)", beforeReopen, got)
	}

	// After closing, stale focus callbacks must be unsubscribed / ignored.
	w.Close()
	afterClose := focusCalls.Load()
	for _, fn := range cbs {
		fn()
	}
	if got := focusCalls.Load(); got != afterClose {
		t.Fatalf("focusCalls incremented after close: got %d, want %d", got, afterClose)
	}
}
