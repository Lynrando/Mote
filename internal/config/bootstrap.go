package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
	dir, err := ValidateDataDirCandidate(rawDir)
	if err != nil {
		return "", err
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

// ClearBootstrapDataDir removes any persisted custom bootstrap.json override so subsequent
// launches default cleanly back to ~/.mote.
func ClearBootstrapDataDir() error {
	cfgPath := BootstrapConfigPath()
	if cfgPath == "" {
		return nil
	}
	if err := os.Remove(cfgPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove bootstrap config: %w", err)
	}
	return nil
}

// NormalizeDataDirPath trims, expands ~, and resolves an absolute clean path for a data folder.
func NormalizeDataDirPath(rawDir string) string {
	dir := expandHome(strings.TrimSpace(rawDir))
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(dir)
}

func isCaseInsensitiveOS() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "windows"
}

func pathsEqual(a, b string) bool {
	if isCaseInsensitiveOS() {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// SameDataDirPath reports whether two data directory paths refer to the same directory,
// resolving symlinks (such as /var vs /private/var on macOS) when available.
func SameDataDirPath(a, b string) bool {
	na := NormalizeDataDirPath(a)
	nb := NormalizeDataDirPath(b)
	if na == "" || nb == "" {
		return false
	}
	if pathsEqual(na, nb) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(na)
	rb, errB := filepath.EvalSymlinks(nb)
	if errA == nil && errB == nil {
		return pathsEqual(filepath.Clean(ra), filepath.Clean(rb))
	}
	ca := canonicalPathForContainment(na)
	cb := canonicalPathForContainment(nb)
	if ca != "" && cb != "" {
		return pathsEqual(ca, cb)
	}
	return false
}

// WorkspaceExistsOnDisk performs a strictly read-only check for an existing Mote workspace
// (mote.db or ui_prefs.json) in dir without creating any directories or files.
func WorkspaceExistsOnDisk(rawDir string) bool {
	dir := NormalizeDataDirPath(rawDir)
	if dir == "" {
		return false
	}
	for _, name := range []string{"mote.db", "ui_prefs.json"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// ShouldDeferInitialWorkspace reports whether a desktop launch should defer creating/opening
// the default ~/.mote directory until the user confirms or changes the Data Folder in Onboarding.
// Returns true ONLY on a clean first run with no explicit --data/MOTE_DATA* override, no saved
// user bootstrap directory, and no pre-existing workspace files in cfg.DataDir.
func ShouldDeferInitialWorkspace(cfg *Config) bool {
	if cfg == nil || cfg.DataDirExplicit {
		return false
	}
	if LoadBootstrapDataDir() != "" {
		return false
	}
	return !WorkspaceExistsOnDisk(cfg.DataDir)
}

// ValidateDataDirCandidate validates a candidate data folder path without creating it on disk.
// If the path already exists, it must be a writable directory; if it does not exist yet,
// its nearest existing ancestor must be a writable directory.
func ValidateDataDirCandidate(rawDir string) (string, error) {
	dir := NormalizeDataDirPath(rawDir)
	if dir == "" {
		return "", fmt.Errorf("data folder path cannot be empty")
	}

	probeDir := dir
	for {
		info, err := os.Stat(probeDir)
		if err == nil {
			if !info.IsDir() {
				if probeDir == dir {
					return "", fmt.Errorf("selected path is not a folder: %s", dir)
				}
				return "", fmt.Errorf("parent path is not a folder: %s", probeDir)
			}
			tmp, tmpErr := os.CreateTemp(probeDir, ".mote-write-check-*")
			if tmpErr != nil {
				return "", fmt.Errorf("folder is not writable: %w", tmpErr)
			}
			tmpName := tmp.Name()
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return dir, nil
		}
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("inspect data folder: %w", err)
		}
		parent := filepath.Dir(probeDir)
		if parent == probeDir {
			return "", fmt.Errorf("data folder parent does not exist: %s", dir)
		}
		probeDir = parent
	}
}

func writeFileAtomic(path string, data []byte, tmpPattern string, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, tmpPattern)
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if perm != 0 {
		_ = tmp.Chmod(perm)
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

func writeBootstrapConfigAtomic(path string, cfg BootstrapConfig) error {
	encoded, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal bootstrap config: %w", err)
	}
	encoded = append(encoded, '\n')
	return writeFileAtomic(path, encoded, ".bootstrap-*.tmp", 0o644)
}
