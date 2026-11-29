package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
)

func TestConfigPrecedenceAndPaths(t *testing.T) {
	t.Setenv("MOTE_ADDR", "127.0.0.1:6001")
	t.Setenv("MOTE_DATA", filepath.Join(t.TempDir(), "env-data"))
	t.Setenv("MOTE_MAX_BLOB_MB", "80")

	cfg, err := config.Load([]string{"--addr", "127.0.0.1:7002"})
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.Addr != "127.0.0.1:7002" {
		t.Fatalf("CLI flag should override env, got %s", cfg.Addr)
	}
	if !strings.HasSuffix(cfg.DataDir, "env-data") {
		t.Fatalf("expected env data dir, got %s", cfg.DataDir)
	}
	if cfg.MaxBlobMB != 80 {
		t.Fatalf("expected MaxBlobMB=80, got %d", cfg.MaxBlobMB)
	}
	if cfg.DBPath() != filepath.Join(cfg.DataDir, "mote.db") {
		t.Fatalf("unexpected DBPath: %s", cfg.DBPath())
	}
	if cfg.AssetsDir() != filepath.Join(cfg.DataDir, "assets") {
		t.Fatalf("unexpected AssetsDir: %s", cfg.AssetsDir())
	}
	if cfg.ThumbCacheDir() != filepath.Join(cfg.DataDir, "cache", "thumbs") {
		t.Fatalf("unexpected ThumbCacheDir: %s", cfg.ThumbCacheDir())
	}
}

func TestIsLoopbackHost(t *testing.T) {
	if !config.IsLoopbackHost("127.0.0.1:5230") || !config.IsLoopbackHost("localhost:5230") || !config.IsLoopbackHost("[::1]:5230") {
		t.Fatal("expected loopback hosts to return true")
	}
	if config.IsLoopbackHost("0.0.0.0:5230") || config.IsLoopbackHost(":5230") || config.IsLoopbackHost("192.168.1.10:5230") {
		t.Fatal("expected non-loopback hosts to return false")
	}
}

func TestDesktopSettingsPersistenceAndEnvPrecedence(t *testing.T) {
	dataDir := t.TempDir()
	cfg, err := config.Load([]string{"--data", dataDir})
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.QuickNoteHotkey != config.DefaultQuickNoteHotkey {
		t.Fatalf("expected default hotkey %q, got %q", config.DefaultQuickNoteHotkey, cfg.QuickNoteHotkey)
	}
	if cfg.DesktopSettingsPath() != filepath.Join(dataDir, "desktop.json") {
		t.Fatalf("unexpected DesktopSettingsPath: %s", cfg.DesktopSettingsPath())
	}

	store := config.NewDesktopSettingsStore(cfg)
	got := store.Get()
	if got.QuickNoteHotkey != "Alt+Space" || !got.HideOnClose || !got.AutoLocalizeImages {
		t.Fatalf("unexpected default desktop settings: %+v", got)
	}

	newHK := "CmdOrCtrl+Shift+Space"
	hideFalse := false
	updated, err := store.Update(config.DesktopSettingsPatch{
		QuickNoteHotkey: &newHK,
		HideOnClose:     &hideFalse,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.QuickNoteHotkey != newHK || updated.HideOnClose || !updated.AutoLocalizeImages {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}

	// Reload from desktop.json on disk.
	reloaded := config.NewDesktopSettingsStore(cfg).Get()
	if reloaded != updated {
		t.Fatalf("expected reloaded settings %+v, got %+v", updated, reloaded)
	}

	// Explicit MOTE_QUICKNOTE_HOTKEY env var overrides persisted hotkey for the session.
	t.Setenv("MOTE_QUICKNOTE_HOTKEY", "Alt+Shift+N")
	cfgEnv, err := config.Load([]string{"--data", dataDir})
	if err != nil {
		t.Fatalf("config.Load with env: %v", err)
	}
	envSettings := config.NewDesktopSettingsStore(cfgEnv).Get()
	if envSettings.QuickNoteHotkey != "Alt+Shift+N" || envSettings.HideOnClose {
		t.Fatalf("expected env hotkey override while keeping disk hide_on_close=false, got %+v", envSettings)
	}

	// Validation rejects blank-whitespace/control-char hotkeys.
	badHK := "   "
	if _, err := store.Update(config.DesktopSettingsPatch{QuickNoteHotkey: &badHK}); err == nil {
		t.Fatal("expected error for blank whitespace hotkey")
	}

	// Empty string ("") explicitly disables the global Quick Note hotkey and persists across reloads.
	disabledHK := ""
	disabledSettings, err := store.Update(config.DesktopSettingsPatch{QuickNoteHotkey: &disabledHK})
	if err != nil {
		t.Fatalf("disable hotkey: %v", err)
	}
	if disabledSettings.QuickNoteHotkey != "" {
		t.Fatalf("expected disabled hotkey \"\", got %q", disabledSettings.QuickNoteHotkey)
	}
	reloadedDisabled := config.NewDesktopSettingsStore(cfg).Get()
	if reloadedDisabled.QuickNoteHotkey != "" {
		t.Fatalf("expected disabled hotkey to remain \"\" after reload, got %q", reloadedDisabled.QuickNoteHotkey)
	}
}

func TestServerInfoDiscoveryAndMoteDataDirEnv(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "custom-mote")
	t.Setenv("MOTE_DATA_DIR", dir)

	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatalf("config.Load with MOTE_DATA_DIR: %v", err)
	}
	if cfg.DataDir != dir {
		t.Fatalf("expected MOTE_DATA_DIR %q, got %q", dir, cfg.DataDir)
	}
	if cfg.ServerInfoPath() != filepath.Join(dir, "server.json") {
		t.Fatalf("unexpected ServerInfoPath: %s", cfg.ServerInfoPath())
	}

	// Atomic write & read
	if err := config.WriteServerInfo(dir, "http://127.0.0.1:54321/", 12345); err != nil {
		t.Fatalf("WriteServerInfo: %v", err)
	}
	info, err := config.ReadServerInfo(dir)
	if err != nil {
		t.Fatalf("ReadServerInfo: %v", err)
	}
	if info.URL != "http://127.0.0.1:54321" || info.PID != 12345 {
		t.Fatalf("unexpected server info: %+v", info)
	}

	// PID mismatch guard prevents an older process from deleting a newer server's file.
	config.RemoveServerInfo(dir, 99999)
	if _, err := os.Stat(cfg.ServerInfoPath()); err != nil {
		t.Fatalf("expected server.json preserved on PID mismatch: %v", err)
	}

	// Matching PID removes server.json cleanly.
	config.RemoveServerInfo(dir, 12345)
	if _, err := os.Stat(cfg.ServerInfoPath()); !os.IsNotExist(err) {
		t.Fatalf("expected server.json removed for matching PID, stat err=%v", err)
	}
}

func TestBootstrapDataDirPersistenceAndPrecedence(t *testing.T) {
	bootstrapPath := filepath.Join(t.TempDir(), "mote-cfg", "bootstrap.json")
	t.Setenv(config.EnvBootstrapConfig, bootstrapPath)
	t.Setenv("MOTE_DATA", "")
	t.Setenv("MOTE_DATA_DIR", "")

	// Before anything is saved, bootstrap returns empty and config.Load uses DefaultDataDir.
	if got := config.LoadBootstrapDataDir(); got != "" {
		t.Fatalf("expected empty bootstrap data dir initially, got %q", got)
	}
	cfgDefault, err := config.Load(nil)
	if err != nil {
		t.Fatalf("config.Load default: %v", err)
	}
	if cfgDefault.DataDir != config.DefaultDataDir() || cfgDefault.DataDirExplicit {
		t.Fatalf("expected DefaultDataDir=%q explicit=false, got dir=%q explicit=%v",
			config.DefaultDataDir(), cfgDefault.DataDir, cfgDefault.DataDirExplicit)
	}

	// Save a custom data dir (including a non-existent leaf folder that should be created).
	chosenDir := filepath.Join(t.TempDir(), "MyMoteVault")
	saved, err := config.SaveBootstrapDataDir(chosenDir)
	if err != nil {
		t.Fatalf("SaveBootstrapDataDir: %v", err)
	}
	if saved != chosenDir {
		t.Fatalf("saved = %q, want %q", saved, chosenDir)
	}
	if st, err := os.Stat(chosenDir); err != nil || !st.IsDir() {
		t.Fatalf("expected chosen data dir created on disk, stat err=%v", err)
	}
	if got := config.LoadBootstrapDataDir(); got != chosenDir {
		t.Fatalf("LoadBootstrapDataDir() = %q, want %q", got, chosenDir)
	}

	// Reloading config without --data or env opens the saved data dir!
	cfgSaved, err := config.Load(nil)
	if err != nil {
		t.Fatalf("config.Load saved: %v", err)
	}
	if cfgSaved.DataDir != chosenDir || cfgSaved.DataDirExplicit {
		t.Fatalf("expected saved bootstrap dir %q (explicit=false), got %q explicit=%v",
			chosenDir, cfgSaved.DataDir, cfgSaved.DataDirExplicit)
	}

	// Explicit --data flag overrides saved bootstrap data dir.
	flagDir := filepath.Join(t.TempDir(), "flag-override")
	cfgFlag, err := config.Load([]string{"--data", flagDir})
	if err != nil {
		t.Fatalf("config.Load with --data: %v", err)
	}
	if cfgFlag.DataDir != flagDir || !cfgFlag.DataDirExplicit {
		t.Fatalf("expected --data override %q (explicit=true), got %q explicit=%v",
			flagDir, cfgFlag.DataDir, cfgFlag.DataDirExplicit)
	}

	// Explicit MOTE_DATA_DIR env overrides saved bootstrap data dir.
	envDir := filepath.Join(t.TempDir(), "env-override")
	t.Setenv("MOTE_DATA_DIR", envDir)
	cfgEnv, err := config.Load(nil)
	if err != nil {
		t.Fatalf("config.Load with env: %v", err)
	}
	if cfgEnv.DataDir != envDir || !cfgEnv.DataDirExplicit {
		t.Fatalf("expected env override %q (explicit=true), got %q explicit=%v",
			envDir, cfgEnv.DataDir, cfgEnv.DataDirExplicit)
	}

	// Validation: empty path and non-directory file path fail honestly.
	if _, err := config.SaveBootstrapDataDir("   "); err == nil {
		t.Fatal("expected error for empty data dir")
	}
	regFile := filepath.Join(t.TempDir(), "not-a-dir.txt")
	if err := os.WriteFile(regFile, []byte("hi"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := config.SaveBootstrapDataDir(regFile); err == nil {
		t.Fatal("expected error when saving a regular file path as data dir")
	}
}
