package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// EnvBootstrapConfig optionally overrides the path to Mote's user-level bootstrap config file
	// (primarily for deterministic isolated testing).
	EnvBootstrapConfig = "MOTE_BOOTSTRAP_CONFIG"
)

// BootstrapConfig stores minimal user-level startup configuration outside the workspace data
// directory so Mote can open a custom DataDir chosen during Onboarding on subsequent launches.
type BootstrapConfig struct {
	DataDir string `json:"data_dir,omitempty"`
}

// BootstrapConfigPath returns the user-level bootstrap config file path
// (e.g. ~/Library/Application Support/mote/bootstrap.json on macOS,
// ~/.config/mote/bootstrap.json on Linux), honoring MOTE_BOOTSTRAP_CONFIG if set.
func BootstrapConfigPath() string {
	if override := strings.TrimSpace(os.Getenv(EnvBootstrapConfig)); override != "" {
		return expandHome(override)
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "mote", "bootstrap.json")
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, ".config", "mote", "bootstrap.json")
	}
	return ""
}

// LoadBootstrapDataDir reads the persisted user-chosen DataDir from BootstrapConfigPath().
// Returns "" if the file does not exist, is invalid, or specifies no directory.
func LoadBootstrapDataDir() string {
	path := BootstrapConfigPath()
	if path == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	var cfg BootstrapConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ""
	}
	dir := expandHome(strings.TrimSpace(cfg.DataDir))
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return filepath.Clean(dir)
}

// SaveBootstrapDataDir validates/creates dir and atomically persists it to BootstrapConfigPath()
// so subsequent Mote launches without explicit --data or MOTE_DATA* flags open dir.
func SaveBootstrapDataDir(rawDir string) (string, error) {
	dir := expandHome(strings.TrimSpace(rawDir))
	if dir == "" {
		return "", fmt.Errorf("data folder path cannot be empty")
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	} else {
		dir = filepath.Clean(dir)
	}

	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("selected path is not a folder: %s", dir)
		}
	} else if os.IsNotExist(err) {
		if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
			return "", fmt.Errorf("create data folder: %w", mkErr)
		}
	} else {
		return "", fmt.Errorf("inspect data folder: %w", err)
	}

	cfgPath := BootstrapConfigPath()
	if cfgPath == "" {
		return "", fmt.Errorf("unable to resolve user configuration directory")
	}
	if err := writeBootstrapConfigAtomic(cfgPath, BootstrapConfig{DataDir: dir}); err != nil {
		return "", err
	}
	return dir, nil
}

func writeBootstrapConfigAtomic(path string, cfg BootstrapConfig) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create bootstrap config dir: %w", err)
	}
	encoded, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal bootstrap config: %w", err)
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, ".bootstrap-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp bootstrap config: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
