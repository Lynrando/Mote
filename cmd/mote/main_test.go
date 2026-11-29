package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/gallery"
	"github.com/Lynrando/Mote/internal/quietui/shell"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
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

func TestClassifyLaunchArgsExternalMarkdownAndCLI(t *testing.T) {
	workDir := t.TempDir()
	realMD := filepath.Join(workDir, "target.md")
	if err := os.WriteFile(realMD, []byte("# Target\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	extlessSymlink := filepath.Join(workDir, "README-LINK")
	if err := os.Symlink(realMD, extlessSymlink); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	mdDir := filepath.Join(workDir, "folder.md")
	if err := os.MkdirAll(mdDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	cases := []struct {
		name      string
		args      []string
		wantMode  launchMode
		wantFlags []string
		wantFiles []string
	}{
		{
			name:     "empty launches desktop",
			args:     nil,
			wantMode: launchModeDesktop,
		},
		{
			name:      "direct absolute md path",
			args:      []string{"/tmp/foo.md"},
			wantMode:  launchModeDesktop,
			wantFiles: []string{"/tmp/foo.md"},
		},
		{
			name:      "relative markdown paths across extensions",
			args:      []string{"./notes/a.md", "b.markdown", "c.mdown", "d.mkd"},
			wantMode:  launchModeDesktop,
			wantFiles: []string{filepath.Join(workDir, "notes", "a.md"), filepath.Join(workDir, "b.markdown"), filepath.Join(workDir, "c.mdown"), filepath.Join(workDir, "d.mkd")},
		},
		{
			name:      "desktop subcommand with md file",
			args:      []string{"desktop", "/tmp/foo.md"},
			wantMode:  launchModeDesktop,
			wantFiles: []string{"/tmp/foo.md"},
		},
		{
			name:      "desktop subcommand with data flag and md file",
			args:      []string{"desktop", "--data", "/tmp/mote-dev", "./sub/doc.md"},
			wantMode:  launchModeDesktop,
			wantFlags: []string{"--data", "/tmp/mote-dev"},
			wantFiles: []string{filepath.Join(workDir, "sub", "doc.md")},
		},
		{
			name:      "leading data flag followed by md file routes to desktop not CLI",
			args:      []string{"--data", "/tmp/mote-dev", "/tmp/foo.md"},
			wantMode:  launchModeDesktop,
			wantFlags: []string{"--data", "/tmp/mote-dev"},
			wantFiles: []string{"/tmp/foo.md"},
		},
		{
			name:      "md file followed by desktop flag",
			args:      []string{"/tmp/foo.md", "--addr", "127.0.0.1:5239"},
			wantMode:  launchModeDesktop,
			wantFlags: []string{"--addr", "127.0.0.1:5239"},
			wantFiles: []string{"/tmp/foo.md"},
		},
		{
			name:      "extensionless symlink pointing to md file on disk",
			args:      []string{extlessSymlink},
			wantMode:  launchModeDesktop,
			wantFiles: []string{extlessSymlink},
		},
		{
			name:     "macOS psn launch flag ignored safely",
			args:     []string{"-psn_0_123456"},
			wantMode: launchModeDesktop,
		},
		{
			name:     "CLI ls subcommand stays CLI",
			args:     []string{"ls"},
			wantMode: launchModeCLI,
		},
		{
			name:     "CLI add subcommand with md argument stays CLI",
			args:     []string{"add", "notes.md", "--title", "Quick"},
			wantMode: launchModeCLI,
		},
		{
			name:     "CLI import subcommand with md file stays CLI",
			args:     []string{"import", "/tmp/foo.md"},
			wantMode: launchModeCLI,
		},
		{
			name:     "leading data flag with CLI subcommand stays CLI",
			args:     []string{"--data", "/tmp/mote", "ls"},
			wantMode: launchModeCLI,
		},
		{
			name:     "directory named folder.md rejected as markdown file",
			args:     []string{mdDir},
			wantMode: launchModeUnknown,
		},
		{
			name:     "non-markdown plain text file rejected",
			args:     []string{"/tmp/notes.txt"},
			wantMode: launchModeUnknown,
		},
		{
			name:     "unknown subcommand rejected",
			args:     []string{"does-not-exist"},
			wantMode: launchModeUnknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyLaunchArgs(tc.args, workDir)
			if got.Mode != tc.wantMode {
				t.Fatalf("Mode = %v, want %v (got=%+v)", got.Mode, tc.wantMode, got)
			}
			if !reflect.DeepEqual(got.DesktopFlags, tc.wantFlags) {
				t.Fatalf("DesktopFlags = %v, want %v", got.DesktopFlags, tc.wantFlags)
			}
			if !reflect.DeepEqual(got.MarkdownFiles, tc.wantFiles) {
				t.Fatalf("MarkdownFiles = %v, want %v", got.MarkdownFiles, tc.wantFiles)
			}
		})
	}
}

type mainTestExtMDWin struct {
	opts      mygo.WindowOptions
	destroyed bool
	onClose   []func(*mygo.CloseEvent)
	onClosed  []func()
}

func (w *mainTestExtMDWin) Show()                {}
func (w *mainTestExtMDWin) Focus()               {}
func (w *mainTestExtMDWin) Invalidate()          {}
func (w *mainTestExtMDWin) IsDestroyed() bool    { return w.destroyed }
func (w *mainTestExtMDWin) SetTitle(string)      {}
func (w *mainTestExtMDWin) SetIcon([]byte) error { return nil }
func (w *mainTestExtMDWin) OnClose(fn func(*mygo.CloseEvent)) func() {
	w.onClose = append(w.onClose, fn)
	return func() {}
}
func (w *mainTestExtMDWin) OnClosed(fn func()) func() {
	w.onClosed = append(w.onClosed, fn)
	return func() {}
}
func (w *mainTestExtMDWin) Close() {
	if w.destroyed {
		return
	}
	ev := &mygo.CloseEvent{}
	for _, fn := range w.onClose {
		fn(ev)
	}
	if ev.DefaultPrevented() {
		return
	}
	w.destroyed = true
	for _, fn := range w.onClosed {
		fn()
	}
}

type mainTestExtMDDriver struct {
	created []*mainTestExtMDWin
}

func (d *mainTestExtMDDriver) NewWindow(opts mygo.WindowOptions) desktop.ExternalMDWindow {
	w := &mainTestExtMDWin{opts: opts}
	d.created = append(d.created, w)
	return w
}

func (d *mainTestExtMDDriver) WorkArea() mygo.Rectangle {
	return mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875}
}

func TestExternalMDMainWiringIntegration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer dbStore.Close()
	localStore, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}

	broker := events.NewBroker()
	blobSvc := blob.NewService(dbStore, localStore, 20<<20, filepath.Join(dir, "cache", "thumbs"), 64)
	ops := noteops.NewService(dbStore, broker)
	cfg := config.Defaults()
	cfg.DataDir = dir
	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    config.NewDesktopSettingsStore(cfg),
	})
	defer st.Close()
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	nativeApp := shell.NewApp(st)
	defer nativeApp.Close()

	mdPath := filepath.Join(t.TempDir(), "wired.md")
	if err := os.WriteFile(mdPath, []byte("# Wired Markdown\n\nOpened via system file-open.\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	driver := &mainTestExtMDDriver{}
	var renderedView func(c *ui.Context)
	mgr := desktop.NewExternalMDWindowManager(desktop.ExternalMDWindowManagerConfig{
		Driver: driver,
		BuildView: func(filePath string, hooks desktop.ExternalMDHooks) func(c *ui.Context) {
			renderedView = buildExternalMDViewFactory(nativeApp)(filePath, hooks)
			return renderedView
		},
		FocusMainNote: nativeApp.FocusPinnedNoteInMain,
	})

	if !mgr.OpenFile(mdPath) || mgr.Count() != 1 || renderedView == nil {
		t.Fatalf("expected 1 external MD window and non-nil view, count=%d", mgr.Count())
	}

	tt := ui.NewTester(renderedView, desktop.ExternalMDWidth, desktop.ExternalMDHeight)
	tt.Frame()
	tt.Frame()

	// Clicking "Save to Mote" imports into SQLite, then clicking "Saved in Mote · Open" navigates main App!
	if err := tt.Click("Save to Mote"); err != nil {
		t.Fatalf("click Save to Mote: %v", err)
	}
	tt.Frame()
	tt.Frame()

	listRes, err := ops.ListNotes(ctx, noteops.ListNotesInput{})
	if err != nil || len(listRes.Notes) != 1 || listRes.Notes[0].Title != "Wired Markdown" {
		t.Fatalf("expected 1 imported note 'Wired Markdown', got %+v err=%v", listRes, err)
	}

	if err := tt.Click("Saved in Mote · Open"); err != nil {
		t.Fatalf("click Saved in Mote · Open: %v", err)
	}
	tt.Frame()
	if nativeApp.CurrentTarget().ID != listRes.Notes[0].ID {
		t.Fatalf("expected main app navigated to %s, got %+v", listRes.Notes[0].ID, nativeApp.CurrentTarget())
	}

	// Verify live close-guard wiring through buildExternalMDViewFactory:
	// Editing triggers dirty state -> CloseFile is intercepted -> in-window Save & Close writes disk and closes!
	tt.ClickAt(150, 145)
	tt.Frame()
	tt.Type("Unsaved edit. ")
	tt.Frame()

	mgr.CloseFile(mdPath)
	tt.Frame()
	if !mgr.IsOpen(mdPath) || driver.created[0].IsDestroyed() {
		t.Fatal("expected dirty external MD window close to be intercepted by RegisterCloseGuard")
	}
	if !tt.HasText("Save changes to wired.md?") || !tt.HasText("Save & Close") || !tt.HasText("Discard") {
		t.Fatalf("expected unsaved close prompt rendered after CloseFile, texts=%v", tt.Texts())
	}

	if err := tt.Click("Save & Close"); err != nil {
		t.Fatalf("click Save & Close: %v", err)
	}
	tt.Frame()
	if mgr.IsOpen(mdPath) || !driver.created[0].IsDestroyed() {
		t.Fatal("expected Save & Close to write disk and force-close the standalone window")
	}
	savedBytes, err := os.ReadFile(mdPath)
	if err != nil || !strings.Contains(string(savedBytes), "Unsaved edit.") {
		t.Fatalf("expected Save & Close to persist edits to disk, got %q err=%v", string(savedBytes), err)
	}

	mgr.Shutdown()
	if mgr.Count() != 0 {
		t.Fatalf("expected 0 external MD windows after Shutdown, got %d", mgr.Count())
	}
}

func TestDesktopConfigLoadsSavedBootstrapDataDirAndFlagOverrides(t *testing.T) {
	t.Setenv(config.EnvBootstrapConfig, filepath.Join(t.TempDir(), "bootstrap.json"))
	t.Setenv("MOTE_DATA", "")
	t.Setenv("MOTE_DATA_DIR", "")

	chosenDir := filepath.Join(t.TempDir(), "onboarding-chosen-vault")
	if _, err := config.SaveBootstrapDataDir(chosenDir); err != nil {
		t.Fatalf("SaveBootstrapDataDir: %v", err)
	}

	// Restarting desktop with no --data flag opens the user's chosen directory.
	cfg, err := loadDesktopConfig(nil)
	if err != nil {
		t.Fatalf("loadDesktopConfig(nil): %v", err)
	}
	if cfg.DataDir != chosenDir {
		t.Fatalf("loadDesktopConfig(nil).DataDir = %q, want %q", cfg.DataDir, chosenDir)
	}

	// Explicit --data flag still overrides the persisted bootstrap directory.
	overrideDir := filepath.Join(t.TempDir(), "explicit-cli-vault")
	cfgFlag, err := loadDesktopConfig([]string{"--data", overrideDir})
	if err != nil {
		t.Fatalf("loadDesktopConfig(--data): %v", err)
	}
	if cfgFlag.DataDir != overrideDir {
		t.Fatalf("loadDesktopConfig(--data).DataDir = %q, want %q", cfgFlag.DataDir, overrideDir)
	}
}
