package config_test

import (
	"os"
	"path/filepath"
	"runtime"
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

	// InspectSyncDir rejects unencrypted v1 manifests and detects valid encrypted v2 manifests read-only.
	probe0 := config.InspectSyncDir(syncDir)
	if probe0.HasExistingVault || probe0.InvalidManifest {
		t.Fatalf("expected empty syncDir probe clean, got %+v", probe0)
	}
	if err := os.WriteFile(filepath.Join(syncDir, "manifest.json"), []byte(`{"schema_version":1,"vault_id":"v-old"}`), 0o644); err != nil {
		t.Fatalf("write legacy manifest: %v", err)
	}
	probeOld := config.InspectSyncDir(syncDir)
	if !probeOld.InvalidManifest || probeOld.HasExistingVault {
		t.Fatalf("expected unencrypted v1 manifest rejected as InvalidManifest, got %+v", probeOld)
	}
	if err := os.WriteFile(filepath.Join(syncDir, "manifest.json"), []byte(`{"schema_version":2,"vault_id":"v-123","encryption":{"mode":"e2ee-xchacha20poly1305-v1","key_commitment":"abc","slots":{"passphrase":{"kdf":"argon2id","wrapped_vek":"x"},"recovery":{"kdf":"hkdf-sha256","wrapped_vek":"y"}}}}`), 0o644); err != nil {
		t.Fatalf("write encrypted manifest: %v", err)
	}
	probe1 := config.InspectSyncDir(syncDir)
	if !probe1.HasExistingVault || !probe1.Encrypted || probe1.InvalidManifest || probe1.VaultID != "v-123" {
		t.Fatalf("expected existing encrypted vault detected, got %+v", probe1)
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

func TestDeviceIDLowercasedAndCaseInsensitivePaths(t *testing.T) {
	t.Setenv(config.EnvDeviceID, "  Dev_MacBook_PRO-01!@#  ")
	gotID, err := config.LoadOrCreateDeviceID()
	if err != nil {
		t.Fatalf("LoadOrCreateDeviceID: %v", err)
	}
	if gotID != "dev_macbook_pro-01" {
		t.Fatalf("expected lowercased sanitized device ID %q, got %q", "dev_macbook_pro-01", gotID)
	}

	// Persisted uppercase device_id file is also normalized to lowercase.
	bootPath := filepath.Join(t.TempDir(), "cfg", "bootstrap.json")
	t.Setenv(config.EnvBootstrapConfig, bootPath)
	t.Setenv(config.EnvDeviceID, "")
	if err := os.MkdirAll(filepath.Dir(bootPath), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(bootPath), "device_id"), []byte("DEV_UPPER_FILE\n"), 0o644); err != nil {
		t.Fatalf("WriteFile device_id: %v", err)
	}
	fileID, err := config.LoadOrCreateDeviceID()
	if err != nil || fileID != "dev_upper_file" {
		t.Fatalf("expected persisted device_id lowercased to dev_upper_file, got (%q, %v)", fileID, err)
	}

	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		base := t.TempDir()
		lowerData := filepath.Join(base, "mote-local")
		upperData := filepath.Join(base, "MOTE-LOCAL")
		if !config.SameDataDirPath(lowerData, upperData) {
			t.Fatalf("expected SameDataDirPath case-insensitive match on %s: %q vs %q", runtime.GOOS, lowerData, upperData)
		}
		if _, err := config.ValidateSyncDirCandidate(lowerData, upperData); err == nil {
			t.Fatalf("expected ValidateSyncDirCandidate to reject same dir with differing case on %s", runtime.GOOS)
		}
		if _, err := config.ValidateSyncDirCandidate(lowerData, filepath.Join(upperData, "nested")); err == nil {
			t.Fatalf("expected ValidateSyncDirCandidate to reject nested sync dir with differing case on %s", runtime.GOOS)
		}
		if _, err := config.ValidateSyncDirCandidate(filepath.Join(lowerData, "nested"), upperData); err == nil {
			t.Fatalf("expected ValidateSyncDirCandidate to reject parent sync dir with differing case on %s", runtime.GOOS)
		}
		// Sibling directory sharing a prefix must remain valid.
		if _, err := config.ValidateSyncDirCandidate(lowerData, filepath.Join(base, "MOTE-LOCAL-SYNC")); err != nil {
			t.Fatalf("expected sibling sync dir allowed, got err=%v", err)
		}
	}
}
