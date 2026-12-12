//go:build !cli

package main

import (
	"path/filepath"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestDeepLinkLaunchClassificationAndLiveServerForwarding(t *testing.T) {
	workDir := t.TempDir()

	// 1. classifyLaunchArgs recognizes mote:// URLs and routes to launchModeDesktop.
	got := classifyLaunchArgs([]string{"--data", workDir, "mote://graph"}, workDir)
	if got.Mode != launchModeDesktop || len(got.DeepLinks) != 1 || got.DeepLinks[0] != "mote://graph" {
		t.Fatalf("unexpected classifyLaunchArgs for mote://graph: %+v", got)
	}

	// Invalid mote:// target falls back to launchModeUnknown cleanly.
	bad := classifyLaunchArgs([]string{"mote://not-a-valid-surface"}, workDir)
	if bad.Mode != launchModeUnknown {
		t.Fatalf("expected invalid mote:// URL to classify as launchModeUnknown, got %+v", bad)
	}

	// 2. Forwarding a mote:// URL to a running desktopSession navigates the live App over /api/v1/desktop/open-url!
	t.Setenv(config.EnvBootstrapConfig, filepath.Join(t.TempDir(), "bootstrap.json"))
	dataDir := filepath.Join(t.TempDir(), "live-vault")
	runCLITest(t, "--direct", "--data", dataDir, "add", "--title", "IPC DeepLink Note", "Hello from IPC.")
	if err := state.SaveUIPrefs(dataDir, state.UIPrefs{
		OnboardingCompleted: true,
		DemoSeeded:          true,
	}); err != nil {
		t.Fatalf("SaveUIPrefs: %v", err)
	}

	sess, err := openDesktopSession([]string{"--data", dataDir, "--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession: %v", err)
	}
	defer sess.Close()
	sess.waitInitialRefresh()

	focusCalls := 0
	sess.SetFocusMainWindow(func() {
		focusCalls++
	})

	tt := newSessionTester(sess)
	tt.Frame()

	forwarded, err := tryForwardDeepLinksToRunningServer(
		[]string{"--data", dataDir},
		[]string{"mote://note/IPC%20DeepLink%20Note"},
	)
	if err != nil || !forwarded {
		t.Fatalf("expected tryForwardDeepLinksToRunningServer=(true, nil), got (%v, %v)", forwarded, err)
	}
	if focusCalls != 1 {
		t.Fatalf("expected /api/v1/desktop/open-url to invoke main window focus callback once, got %d", focusCalls)
	}

	extracted := desktop.ExtractDeepLinkArgs([]string{"desktop", "--data", dataDir, "mote://graph", "invalid://url", "notes.md"})
	if len(extracted) != 1 || extracted[0] != "mote://graph" {
		t.Fatalf("unexpected desktop.ExtractDeepLinkArgs: %+v", extracted)
	}

	tt.Frame()
	tt.Frame()
	cur := sess.appState.History().Current()
	if cur.Kind != state.NavNote || !tt.HasText("IPC DeepLink Note") {
		t.Fatalf("expected running session navigated to 'IPC DeepLink Note', cur=%+v texts=%v", cur, tt.Texts())
	}
}
