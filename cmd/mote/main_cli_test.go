//go:build cli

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
	os.Stdout = w
	runErr := fn()
	_ = w.Close()
	os.Stdout = orig

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	return buf.String(), runErr
}

func TestCLIOnlyModeBehavior(t *testing.T) {
	if !isCLIOnlyBuild {
		t.Fatal("expected isCLIOnlyBuild == true under -tags cli")
	}

	// Bare `mote` in standalone CLI build prints CLI usage cleanly with exit 0.
	out, err := captureStdout(t, func() error { return run(nil) })
	if err != nil {
		t.Fatalf("run(nil) in cli-only build failed: %v", err)
	}
	if !strings.Contains(out, "Mote CLI") || !strings.Contains(out, "mote skill") {
		t.Errorf("bare run(nil) usage output unexpected: %q", out)
	}

	// `mote --version` identifies cli-only build.
	verOut, err := captureStdout(t, func() error { return run([]string{"--version"}) })
	if err != nil {
		t.Fatalf("run(--version): %v", err)
	}
	if !strings.Contains(verOut, "cli-only") {
		t.Errorf("version output = %q, want 'cli-only'", verOut)
	}

	// Explicit `mote desktop` fails with a clear guidance error.
	if err := run([]string{"desktop"}); err == nil || !strings.Contains(err.Error(), "standalone CLI build") {
		t.Errorf("run([desktop]) err = %v, want standalone CLI build guidance error", err)
	}

	// `mote --direct --data <tmp> ls --json` works completely offline with zero GUI deps.
	tmpData := t.TempDir()
	lsOut, err := captureStdout(t, func() error {
		return run([]string{"--direct", "--data", tmpData, "ls", "--json"})
	})
	if err != nil {
		t.Fatalf("run(ls --json): %v", err)
	}
	if !strings.Contains(lsOut, `"notes"`) {
		t.Errorf("ls --json output = %q, want JSON containing \"notes\"", lsOut)
	}
}
