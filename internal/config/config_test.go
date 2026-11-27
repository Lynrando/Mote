package config_test

import (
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
