package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
)

func TestSyncConfigRoundTripValidationAndDeviceID(t *testing.T) {
	bootPath := filepath.Join(t.TempDir(), "cfg", "bootstrap.json")
	t.Setenv(config.EnvBootstrapConfig, bootPath)
	t.Setenv(config.EnvDeviceID, "")
	t.Setenv(config.EnvSyncDir, "")

	dataDir := filepath.Join(t.TempDir(), "mote-local")
	syncDir := filepath.Join(t.TempDir(), "google-drive-sync")

	// Reject setting syncDir == dataDir, syncDir inside dataDir, or dataDir inside syncDir.
	if _, err := config.SaveSyncConfig(dataDir, config.SyncConfig{SyncDir: dataDir, Enabled: true}); err == nil {
		t.Fatal("expected error when sync_dir equals local data_dir")
	}
	if _, err := config.SaveSyncConfig(dataDir, config.SyncConfig{SyncDir: filepath.Join(dataDir, "nested-sync"), Enabled: true}); err == nil {
		t.Fatal("expected error when sync_dir is nested inside local data_dir")
	}
	if _, err := config.SaveSyncConfig(dataDir, config.SyncConfig{SyncDir: filepath.Dir(dataDir), Enabled: true}); err == nil {
		t.Fatal("expected error when sync_dir contains local data_dir")
	}

	saved, err := config.SaveSyncConfig(dataDir, config.SyncConfig{SyncDir: syncDir, Enabled: true})
	if err != nil {
		t.Fatalf("SaveSyncConfig: %v", err)
	}
	if !saved.Enabled || !config.SameDataDirPath(saved.SyncDir, syncDir) {
		t.Fatalf("unexpected saved SyncConfig: %+v", saved)
	}

	loaded := config.LoadSyncConfig(dataDir)
	if !loaded.Enabled || !config.SameDataDirPath(loaded.SyncDir, syncDir) {
		t.Fatalf("unexpected loaded SyncConfig: %+v", loaded)
	}

	// Device ID persists outside dataDir and syncDir.
	dev1, err := config.LoadOrCreateDeviceID()
	if err != nil || !strings.HasPrefix(dev1, "dev_") {
		t.Fatalf("LoadOrCreateDeviceID: (%q, %v)", dev1, err)
	}
	dev2, err := config.LoadOrCreateDeviceID()
	if err != nil || dev2 != dev1 {
		t.Fatalf("expected stable device ID: %q vs %q (err=%v)", dev1, dev2, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(bootPath), "device_id")); err != nil {
		t.Fatalf("expected device_id persisted beside bootstrap.json: %v", err)
	}

	// InspectSyncDir detects existing manifest without mutating anything.
	probe0 := config.InspectSyncDir(syncDir)
	if probe0.HasExistingVault {
		t.Fatalf("expected empty syncDir probe false, got %+v", probe0)
	}
	if err := os.WriteFile(filepath.Join(syncDir, "manifest.json"), []byte(`{"schema_version":1,"vault_id":"v-123"}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	probe1 := config.InspectSyncDir(syncDir)
	if !probe1.HasExistingVault || probe1.VaultID != "v-123" {
		t.Fatalf("expected existing vault detected, got %+v", probe1)
	}

	// ClearBootstrapDataDir removes bootstrap.json cleanly and is idempotent.
	if _, err := config.SaveBootstrapDataDir(dataDir); err != nil {
		t.Fatalf("SaveBootstrapDataDir: %v", err)
	}
	if config.LoadBootstrapDataDir() == "" {
		t.Fatal("expected bootstrap data dir saved")
	}
	if err := config.ClearBootstrapDataDir(); err != nil {
		t.Fatalf("ClearBootstrapDataDir: %v", err)
	}
	if got := config.LoadBootstrapDataDir(); got != "" {
		t.Fatalf("expected empty bootstrap after ClearBootstrapDataDir, got %q", got)
	}
	if err := config.ClearBootstrapDataDir(); err != nil {
		t.Fatalf("second ClearBootstrapDataDir should be idempotent: %v", err)
	}
}
