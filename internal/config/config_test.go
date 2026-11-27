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
