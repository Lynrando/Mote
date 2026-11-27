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

	// Validation rejects empty/control-char hotkeys.
	badHK := "   "
	if _, err := store.Update(config.DesktopSettingsPatch{QuickNoteHotkey: &badHK}); err == nil {
		t.Fatal("expected error for blank hotkey")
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
