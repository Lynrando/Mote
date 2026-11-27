package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/gallery"
	"github.com/Lynrando/Mote/internal/quietui/shell"
	"github.com/Lynrando/Mote/internal/quietui/state"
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
