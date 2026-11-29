package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/gallery"
	"github.com/Lynrando/Mote/internal/quietui/shell"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestGalleryWanted(t *testing.T) {
	t.Setenv("MOTE_COMPONENTS", "")
	if gallery.Wanted(nil) {
		t.Error("Wanted(nil) with unset env = true, want false")
	}
	if gallery.Wanted([]string{"--data", "/tmp/mote"}) {
		t.Error("Wanted without --components = true, want false")
	}
	if !gallery.Wanted([]string{"--components"}) {
		t.Error("Wanted([--components]) = false, want true")
	}
	if !gallery.Wanted([]string{"--data", "/tmp/mote", "--components"}) {
		t.Error("Wanted with --components at end = false, want true")
	}

	t.Setenv("MOTE_COMPONENTS", "1")
	if !gallery.Wanted(nil) {
		t.Error("Wanted with MOTE_COMPONENTS=1 = false, want true")
	}
	t.Setenv("MOTE_COMPONENTS", "0")
	if gallery.Wanted(nil) {
		t.Error("Wanted with MOTE_COMPONENTS=0 = true, want false")
	}
}

func TestIsLeadingCLIGlobalFlag(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"--server", "http://127.0.0.1:5230", "ls"}, true},
		{[]string{"--direct", "ls"}, true},
		{[]string{"--json", "ls"}, true},
		{[]string{"--data", "/tmp/mote", "ls"}, true},
		{[]string{"--data=/tmp/mote", "mcp"}, true},
		{[]string{"--data", "/tmp/mote", "--direct", "update", "abc", "hello"}, true},
		{[]string{"--data", "/tmp/mote", "edit", "abc", "--title", "T"}, true},
		{[]string{"--data", "/tmp/mote"}, false},
		{[]string{"--data", "/tmp/mote", "--addr", "127.0.0.1:5230"}, false},
		{[]string{"--addr", "127.0.0.1:5230"}, false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := isLeadingCLIGlobalFlag(tc.args); got != tc.want {
			t.Errorf("isLeadingCLIGlobalFlag(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestQuietUIShellWiringAndBasicCLIRun(t *testing.T) {
	if err := run([]string{"version"}); err != nil {
		t.Fatalf("run(version): %v", err)
	}
	if err := run([]string{"help"}); err != nil {
		t.Fatalf("run(help): %v", err)
	}

	st := state.New(state.Deps{DataDir: t.TempDir()})
	defer st.Close()
	app := shell.NewApp(st)
	defer app.Close()

	closed := false
	app.SetQuickNoteCloser(func() { closed = true })

	ttMain := ui.NewTester(app.MainView, 1240, 820)
	ttMain.SetDark(true)

	ttQuick := ui.NewTester(app.QuickNoteView, 640, 800)
	ttQuick.SetDark(true)
	_ = closed
}

type mainTestPinnedWin struct {
	opts        mygo.WindowOptions
	alwaysOnTop bool
	destroyed   bool
	onClose     []func(*mygo.CloseEvent)
	onClosed    []func()
}

func (w *mainTestPinnedWin) Show()                     {}
func (w *mainTestPinnedWin) Focus()                    {}
func (w *mainTestPinnedWin) Invalidate()               {}
func (w *mainTestPinnedWin) IsDestroyed() bool         { return w.destroyed }
func (w *mainTestPinnedWin) SetAlwaysOnTop(v bool)     { w.alwaysOnTop = v }
func (w *mainTestPinnedWin) IsAlwaysOnTop() bool       { return w.alwaysOnTop }
func (w *mainTestPinnedWin) SetTitle(string)           {}
func (w *mainTestPinnedWin) SetIcon([]byte) error      { return nil }
func (w *mainTestPinnedWin) OnClose(fn func(*mygo.CloseEvent)) func() {
	w.onClose = append(w.onClose, fn)
	return func() {}
}
func (w *mainTestPinnedWin) OnClosed(fn func()) func() {
	w.onClosed = append(w.onClosed, fn)
	return func() {}
}
func (w *mainTestPinnedWin) Close() {
	if w.destroyed {
		return
	}
	for _, fn := range w.onClose {
		fn(nil)
	}
	w.destroyed = true
	for _, fn := range w.onClosed {
		fn()
	}
}

type mainTestPinnedDriver struct {
	created []*mainTestPinnedWin
}

func (d *mainTestPinnedDriver) NewWindow(opts mygo.WindowOptions) desktop.PinnedWindow {
	w := &mainTestPinnedWin{opts: opts, alwaysOnTop: opts.AlwaysOnTop}
	d.created = append(d.created, w)
	return w
}

func (d *mainTestPinnedDriver) WorkArea() mygo.Rectangle {
	return mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875}
}

func TestPinnedNoteMainWiringIntegration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer dbStore.Close()

	broker := events.NewBroker()
	ops := noteops.NewService(dbStore, broker)
	cfg := config.Defaults()
	cfg.DataDir = dir
	st := state.New(state.Deps{
		DataDir:  dir,
		NoteOps:  ops,
		Broker:   broker,
		Settings: config.NewDesktopSettingsStore(cfg),
	})
	defer st.Close()

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Wired Sticky", Content: "Hello from main wiring"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	nativeApp := shell.NewApp(st)
	defer nativeApp.Close()

	driver := &mainTestPinnedDriver{}
	var renderedView func(c *ui.Context)
	mgr := desktop.NewPinnedWindowManager(desktop.PinnedWindowManagerConfig{
		Driver: driver,
		BuildView: func(noteID string, hooks desktop.PinnedNoteHooks) func(c *ui.Context) {
			renderedView = buildPinnedNoteViewFactory(nativeApp)(noteID, hooks)
			return renderedView
		},
		FocusMainNote: nativeApp.FocusPinnedNoteInMain,
	})
	nativeApp.SetOnPinNoteToDesktop(mgr.PinNote)

	nativeApp.PinNoteToDesktop(note.ID)
	if mgr.Count() != 1 || renderedView == nil {
		t.Fatalf("expected 1 pinned window and non-nil view, count=%d", mgr.Count())
	}

	tt := ui.NewTester(renderedView, desktop.PinnedNoteWidth, desktop.PinnedNoteHeight)
	tt.Frame()
	if err := tt.Click("Open in main window"); err != nil {
		t.Fatalf("click Open in main window: %v", err)
	}
	tt.Frame()
	if nativeApp.CurrentTarget().ID != note.ID {
		t.Fatalf("expected main app navigated to %s, got %+v", note.ID, nativeApp.CurrentTarget())
	}

	mgr.Shutdown()
	if mgr.Count() != 0 {
		t.Fatalf("expected 0 pinned windows after Shutdown, got %d", mgr.Count())
	}
}
