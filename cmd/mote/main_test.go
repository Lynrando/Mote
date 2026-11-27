package main

import (
	"testing"

	"github.com/Lynrando/Mote/internal/gallery"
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
