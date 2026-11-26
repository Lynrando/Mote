package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigPrecedence(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "config.yaml")
	yamlContent := `
addr: "127.0.0.1:6000"
data_dir: "/tmp/mote-yaml"
max_blob_mb: 20
gc_grace_days: 15
cors_origins:
  - "http://yaml.local"
db:
  driver: "sqlite"
  dsn: "/tmp/mote-yaml/custom.db"
storage:
  default: "local"
  backends:
    - id: "local"
      kind: "local"
      root_dir: "/tmp/mote-yaml"
`
	if err := os.WriteFile(yamlPath, []byte(yamlContent), 0o600); err != nil {
		t.Fatalf("write yaml: %v", err)
	}

	// Env overrides YAML
	t.Setenv("MOTE_CONFIG", yamlPath)
	t.Setenv("MOTE_ADDR", "127.0.0.1:7000")
	t.Setenv("MOTE_MAX_BLOB_MB", "40")
	t.Setenv("MOTE_CORS_ORIGINS", "http://env.local,http://env2.local")

	// CLI flags override Env
	cfg, err := Load([]string{"--addr", "127.0.0.1:8000", "--gc-grace-days", "45"})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Addr != "127.0.0.1:8000" {
		t.Fatalf("expected CLI addr 127.0.0.1:8000, got %q", cfg.Addr)
	}
	if cfg.MaxBlobMB != 40 {
		t.Fatalf("expected env max_blob_mb 40, got %d", cfg.MaxBlobMB)
	}
	if cfg.GCGraceDays != 45 {
		t.Fatalf("expected CLI gc_grace_days 45, got %d", cfg.GCGraceDays)
	}
	if cfg.DataDir != "/tmp/mote-yaml" {
		t.Fatalf("expected YAML data_dir /tmp/mote-yaml, got %q", cfg.DataDir)
	}
	if len(cfg.CORSOrigins) != 2 || cfg.CORSOrigins[0] != "http://env.local" {
		t.Fatalf("unexpected cors origins: %+v", cfg.CORSOrigins)
	}
}

func TestConfigS3EnvShortcutAndReadOnlyValidation(t *testing.T) {
	t.Setenv("MOTE_STORAGE_DEFAULT", "s3")
	t.Setenv("MOTE_S3_BUCKET", "my-bucket")
	t.Setenv("MOTE_S3_ENDPOINT", "https://r2.example.com")
	t.Setenv("MOTE_S3_REGION", "auto")
	t.Setenv("MOTE_S3_PATH_STYLE", "true")

	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load with S3 env failed: %v", err)
	}
	if cfg.Storage.Default != "s3" {
		t.Fatalf("expected default s3, got %q", cfg.Storage.Default)
	}
	foundS3 := false
	for _, b := range cfg.Storage.Backends {
		if b.ID == "s3" && b.Kind == "s3" && b.Bucket == "my-bucket" && b.ForcePathStyle {
			foundS3 = true
		}
	}
	if !foundS3 {
		t.Fatalf("expected s3 backend from env, got %+v", cfg.Storage.Backends)
	}

	// Read-only backend cannot be default
	cfgBad := Defaults()
	cfgBad.Storage.Default = "local"
	cfgBad.Storage.Backends = []StorageBackendConfig{
		{ID: "local", Kind: "local", RootDir: t.TempDir(), ReadOnly: true},
	}
	if err := cfgBad.Finalize(); err == nil {
		t.Fatal("expected error when default storage is read_only")
	}
}

func TestIsLoopbackHost(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:5230": true,
		"localhost:5230": true,
		"[::1]:5230":     true,
		"0.0.0.0:5230":   false,
		":5230":          false,
		"[::]:5230":      false,
		"192.168.1.5:80": false,
		"example.com:80": false,
	}
	for addr, want := range cases {
		if got := IsLoopbackHost(addr); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", addr, got, want)
		}
	}
}
