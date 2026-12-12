package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
)

func TestRecentVaultsPersistenceDeduplicationCapAndCleanFirstRun(t *testing.T) {
	tmpRoot := t.TempDir()
	homeDir := filepath.Join(tmpRoot, "fake-home")
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatalf("MkdirAll homeDir: %v", err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	t.Setenv("MOTE_DATA", "")
	t.Setenv("MOTE_DATA_DIR", "")

	bootPath := filepath.Join(tmpRoot, "app-support", "bootstrap.json")
	t.Setenv(config.EnvBootstrapConfig, bootPath)

	// 1. Clean first-run deferred check MUST NOT write bootstrap.json or ~/.mote on disk.
	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if !config.ShouldDeferInitialWorkspace(cfg) {
		t.Fatal("expected ShouldDeferInitialWorkspace(cfg) == true on clean first run")
	}
	if got := config.ListRecentVaults(); len(got) != 0 {
		t.Fatalf("expected empty RecentVaults initially, got %+v", got)
	}
	if _, err := os.Stat(bootPath); !os.IsNotExist(err) {
		t.Fatalf("expected bootstrap.json absent during clean deferred first run, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(homeDir, ".mote")); !os.IsNotExist(err) {
		t.Fatalf("expected ~/.mote absent during clean deferred first run, stat err=%v", err)
	}

	// 2. Recording default ~/.mote derives "Default Vault (~/.mote)" and custom folders use basename.
	defaultVault := filepath.Join(homeDir, ".mote")
	if err := config.RecordRecentVault(defaultVault); err != nil {
		t.Fatalf("RecordRecentVault(default): %v", err)
	}
	workVault := filepath.Join(tmpRoot, "WorkNotes")
	if _, err := config.SaveBootstrapDataDir(workVault); err != nil {
		t.Fatalf("SaveBootstrapDataDir(workVault): %v", err)
	}

	recents := config.ListRecentVaults()
	if len(recents) != 2 {
		t.Fatalf("expected 2 recent vaults, got %d: %+v", len(recents), recents)
	}
	if !config.SameDataDirPath(recents[0].Path, workVault) || recents[0].Name != "WorkNotes" {
		t.Fatalf("unexpected most recent vault[0]: %+v", recents[0])
	}
	if !config.SameDataDirPath(recents[1].Path, defaultVault) || recents[1].Name != "Default Vault (~/.mote)" {
		t.Fatalf("unexpected default vault[1]: %+v", recents[1])
	}
	if recents[0].LastOpenedAt <= recents[1].LastOpenedAt {
		t.Fatalf("expected strictly increasing LastOpenedAt: %d <= %d", recents[0].LastOpenedAt, recents[1].LastOpenedAt)
	}

	// 3. Re-recording defaultVault deduplicates via SameDataDirPath and moves it to index 0.
	if err := config.RecordRecentVault(defaultVault + string(filepath.Separator)); err != nil {
		t.Fatalf("RecordRecentVault(default trailing slash): %v", err)
	}
	recents = config.ListRecentVaults()
	if len(recents) != 2 || !config.SameDataDirPath(recents[0].Path, defaultVault) {
		t.Fatalf("expected deduplicated defaultVault moved to index 0, got %+v", recents)
	}

	// 4. ClearBootstrapDataDir clears DataDir override while preserving RecentVaults.
	if err := config.ClearBootstrapDataDir(); err != nil {
		t.Fatalf("ClearBootstrapDataDir: %v", err)
	}
	if got := config.LoadBootstrapDataDir(); got != "" {
		t.Fatalf("expected empty LoadBootstrapDataDir after ClearBootstrapDataDir, got %q", got)
	}
	if got := config.ListRecentVaults(); len(got) != 2 {
		t.Fatalf("expected RecentVaults preserved after ClearBootstrapDataDir, got %+v", got)
	}

	// 5. Cap at MaxRecentVaults (12) entries.
	for i := 0; i < 16; i++ {
		vDir := filepath.Join(tmpRoot, fmt.Sprintf("Vault-%02d", i))
		if err := config.RecordRecentVault(vDir); err != nil {
			t.Fatalf("RecordRecentVault(%d): %v", i, err)
		}
	}
	capped := config.ListRecentVaults()
	if len(capped) != config.MaxRecentVaults {
		t.Fatalf("expected recent vaults capped at %d, got %d", config.MaxRecentVaults, len(capped))
	}
	newestWant := filepath.Join(tmpRoot, "Vault-15")
	if !config.SameDataDirPath(capped[0].Path, newestWant) {
		t.Fatalf("expected newest vault %q at index 0, got %q", newestWant, capped[0].Path)
	}

	// 6. RemoveRecentVault removes matching entry cleanly.
	if err := config.RemoveRecentVault(newestWant); err != nil {
		t.Fatalf("RemoveRecentVault: %v", err)
	}
	afterRm := config.ListRecentVaults()
	if len(afterRm) != config.MaxRecentVaults-1 {
		t.Fatalf("expected %d entries after remove, got %d", config.MaxRecentVaults-1, len(afterRm))
	}
	for _, entry := range afterRm {
		if config.SameDataDirPath(entry.Path, newestWant) {
			t.Fatalf("expected %q removed from recents, still present: %+v", newestWant, afterRm)
		}
	}
}
