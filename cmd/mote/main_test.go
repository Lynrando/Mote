package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}

	type readResult struct {
		out string
		err error
	}
	done := make(chan readResult, 1)
	go func() {
		var buf bytes.Buffer
		_, copyErr := io.Copy(&buf, r)
		_ = r.Close()
		done <- readResult{out: buf.String(), err: copyErr}
	}()

	os.Stdout = w
	wClosed := false
	defer func() {
		os.Stdout = orig
		if !wClosed {
			_ = w.Close()
		}
	}()

	runErr := fn()
	wClosed = true
	_ = w.Close()
	os.Stdout = orig

	res := <-done
	if res.err != nil {
		t.Fatalf("read captured stdout: %v", res.err)
	}
	return res.out, runErr
}

func TestCaptureStdoutLargePayload(t *testing.T) {
	// Exceeds both Windows (4 KiB) and Unix (64 KiB) default anonymous pipe buffers.
	payload := strings.Repeat("mote-stdout-pipe-check\n", 6000)
	got, err := captureStdout(t, func() error {
		_, writeErr := os.Stdout.WriteString(payload)
		return writeErr
	})
	if err != nil {
		t.Fatalf("captureStdout large payload err: %v", err)
	}
	if got != payload {
		t.Fatalf("captureStdout large payload len = %d, want %d", len(got), len(payload))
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
		{[]string{"--data", "/tmp/mote", "skill", "status"}, true},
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
