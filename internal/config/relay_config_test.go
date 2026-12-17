package config_test

import (
	"os"
	"runtime"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
)

func TestValidateRelayEndpoint(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"https://relay.example.com/", "https://relay.example.com"},
		{"HTTPS://Relay.Example.COM:8443/sub///", "https://relay.example.com:8443/sub"},
		{"http://localhost:8787/", "http://localhost:8787"},
		{"http://127.0.0.1:5230", "http://127.0.0.1:5230"},
		{"http://[::1]:8787/", "http://[::1]:8787"},
		{"http://[::1]/", "http://[::1]"},
	}
	for _, tc := range valid {
		got, err := config.ValidateRelayEndpoint(tc.in)
		if err != nil {
			t.Fatalf("ValidateRelayEndpoint(%q) error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ValidateRelayEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"http://relay.example.com",
		"ftp://relay.example.com",
		"https://",
		"https://user:pass@relay.example.com",
		"https://relay.example.com?token=1",
		"https://relay.example.com#section",
		"https://relay.example.com/bad path",
	}
	for _, raw := range invalid {
		if got, err := config.ValidateRelayEndpoint(raw); err == nil {
			t.Errorf("ValidateRelayEndpoint(%q) succeeded with %q, want error", raw, got)
		}
	}
}

func TestRelayConfigLoadSaveRemove(t *testing.T) {
	dir := t.TempDir()

	// Missing file returns disabled zero config.
	if got := config.LoadRelayConfig(dir); got.Enabled || got.Endpoint != "" || got.Token != "" {
		t.Fatalf("expected zero RelayConfig on missing file, got %+v", got)
	}

	// Enabled without token must fail.
	if _, err := config.SaveRelayConfig(dir, config.RelayConfig{
		Enabled:  true,
		Endpoint: "https://relay.example.com/",
	}); err == nil {
		t.Fatalf("expected error saving enabled config without token")
	}

	saved, err := config.SaveRelayConfig(dir, config.RelayConfig{
		Enabled:     true,
		Endpoint:    "https://Relay.Example.com/",
		Token:       "tok_secret_value_123",
		DeviceID:    "dev_abc123",
		Cursor:      42,
		Mode:        "merge",
		ConnectedAt: 1700000000000,
		LastSyncAt:  1700000005000,
	})
	if err != nil {
		t.Fatalf("SaveRelayConfig: %v", err)
	}
	if saved.Endpoint != "https://relay.example.com" {
		t.Fatalf("expected normalized endpoint, got %q", saved.Endpoint)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(config.RelayConfigPath(dir))
		if err != nil {
			t.Fatalf("stat relay.json: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("relay.json permissions = %o, want 0600", perm)
		}
	}

	loaded := config.LoadRelayConfig(dir)
	if !loaded.Enabled || loaded.Endpoint != "https://relay.example.com" || loaded.Token != "tok_secret_value_123" ||
		loaded.DeviceID != "dev_abc123" || loaded.Cursor != 42 || loaded.Mode != "merge" {
		t.Fatalf("unexpected loaded RelayConfig: %+v", loaded)
	}

	if err := config.RemoveRelayConfig(dir); err != nil {
		t.Fatalf("RemoveRelayConfig: %v", err)
	}
	if err := config.RemoveRelayConfig(dir); err != nil {
		t.Fatalf("idempotent RemoveRelayConfig: %v", err)
	}
	if got := config.LoadRelayConfig(dir); got.Enabled {
		t.Fatalf("expected disabled after remove, got %+v", got)
	}
}
