package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// EnvDeviceID optionally overrides this machine's sync device identifier (useful in tests).
	EnvDeviceID = "MOTE_DEVICE_ID"
	// EnvSyncDir optionally overrides the configured Sync Folder path for the current session.
	EnvSyncDir = "MOTE_SYNC_DIR"
	// EnvSyncPassphrase optionally supplies the sync vault passphrase or recovery key for headless CLI/tests.
	EnvSyncPassphrase = "MOTE_SYNC_PASSPHRASE"
)

// SyncConfig holds the immutable OpLog folder-sync configuration persisted at <data_dir>/sync.json.
// Local SQLite always lives in <data_dir> (default ~/.mote); only encrypted OpLog chunks,
// snapshots, and CAS blobs are written to SyncDir.
type SyncConfig struct {
	SyncDir string `json:"sync_dir,omitempty"`
	Enabled bool   `json:"enabled"`
}

// SyncDirProbe summarizes read-only inspection of a candidate Sync Folder.
type SyncDirProbe struct {
	HasExistingVault bool
	VaultID          string
	Encrypted        bool
	InvalidManifest  bool
}

// SyncConfigPath returns <data_dir>/sync.json.
func SyncConfigPath(dataDir string) string {
	dir := NormalizeDataDirPath(dataDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "sync.json")
}

// LoadSyncConfig reads <data_dir>/sync.json (with MOTE_SYNC_DIR env override when set).
func LoadSyncConfig(dataDir string) SyncConfig {
	var cfg SyncConfig
	if p := SyncConfigPath(dataDir); p != "" {
		if raw, err := os.ReadFile(p); err == nil && len(raw) > 0 {
			_ = json.Unmarshal(raw, &cfg)
		}
	}
	if envDir := strings.TrimSpace(os.Getenv(EnvSyncDir)); envDir != "" {
		if norm := NormalizeDataDirPath(envDir); norm != "" {
			cfg.SyncDir = norm
			cfg.Enabled = true
		}
	} else if cfg.SyncDir != "" {
		cfg.SyncDir = NormalizeDataDirPath(cfg.SyncDir)
	}
	if cfg.SyncDir == "" {
		cfg.Enabled = false
	}
	return cfg
}

// ValidateSyncDirCandidate validates a candidate Sync Folder without creating it on disk.
// Rejects non-writable directories and prevents overlapping paths between dataDir and syncDir
// (same directory, syncDir nested inside dataDir, or dataDir nested inside syncDir).
func ValidateSyncDirCandidate(dataDir, rawSyncDir string) (string, error) {
	dir, err := ValidateDataDirCandidate(rawSyncDir)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(dataDir) != "" {
		if SameDataDirPath(dataDir, dir) {
			return "", fmt.Errorf("sync folder cannot be the same as the local database folder (%s)", dir)
		}
		if pathContainsDir(dataDir, dir) {
			return "", fmt.Errorf("sync folder cannot be placed inside the local database folder (%s)", NormalizeDataDirPath(dataDir))
		}
		if pathContainsDir(dir, dataDir) {
			return "", fmt.Errorf("sync folder cannot contain the local database folder (%s)", NormalizeDataDirPath(dataDir))
		}
	}
	return dir, nil
}

// canonicalPathForContainment resolves symlinks on the deepest existing ancestor of p
// so containment checks handle macOS /var -> /private/var even when leaf directories do not exist yet.
func canonicalPathForContainment(raw string) string {
	p := NormalizeDataDirPath(raw)
	if p == "" {
		return ""
	}
	var suffix []string
	cur := p
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			out := filepath.Clean(resolved)
			for i := len(suffix) - 1; i >= 0; i-- {
				out = filepath.Join(out, suffix[i])
			}
			return filepath.Clean(out)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

func pathContainsDir(parentRaw, childRaw string) bool {
	parent := canonicalPathForContainment(parentRaw)
	child := canonicalPathForContainment(childRaw)
	if parent == "" || child == "" {
		return false
	}
	if isCaseInsensitiveOS() {
		parent = filepath.Clean(parent)
		cur := filepath.Clean(child)
		for {
			next := filepath.Dir(cur)
			if next == cur {
				return false
			}
			if strings.EqualFold(next, parent) {
				return true
			}
			cur = next
		}
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil || rel == "." || rel == "" {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// SaveSyncConfig validates (when enabled) and atomically persists <data_dir>/sync.json.
func SaveSyncConfig(dataDir string, cfg SyncConfig) (SyncConfig, error) {
	cleanDataDir := NormalizeDataDirPath(dataDir)
	if cleanDataDir == "" {
		return SyncConfig{}, fmt.Errorf("local data directory is empty")
	}
	out := SyncConfig{
		Enabled: cfg.Enabled,
	}
	if strings.TrimSpace(cfg.SyncDir) != "" {
		validDir, err := ValidateSyncDirCandidate(cleanDataDir, cfg.SyncDir)
		if err != nil {
			return SyncConfig{}, err
		}
		if out.Enabled {
			if err := os.MkdirAll(validDir, 0o755); err != nil {
				return SyncConfig{}, fmt.Errorf("create sync folder: %w", err)
			}
		}
		out.SyncDir = validDir
	} else {
		out.Enabled = false
	}

	encoded, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return SyncConfig{}, fmt.Errorf("marshal sync config: %w", err)
	}
	encoded = append(encoded, '\n')
	if err := writeFileAtomic(SyncConfigPath(cleanDataDir), encoded, ".sync-cfg-*.tmp", 0o644); err != nil {
		return SyncConfig{}, fmt.Errorf("write sync config: %w", err)
	}
	return out, nil
}

// InspectSyncDir performs a strictly read-only check on rawDir to see whether it already
// holds an encrypted Mote sync vault (manifest.json / ops / snapshots / blobs).
func InspectSyncDir(rawDir string) SyncDirProbe {
	dir := NormalizeDataDirPath(rawDir)
	if dir == "" {
		return SyncDirProbe{}
	}
	var probe SyncDirProbe
	if raw, err := os.ReadFile(filepath.Join(dir, "manifest.json")); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		var m struct {
			SchemaVersion int    `json:"schema_version"`
			VaultID       string `json:"vault_id"`
			Encryption    *struct {
				Mode          string `json:"mode"`
				KeyCommitment string `json:"key_commitment"`
				Slots         struct {
					Passphrase struct {
						KDF        string `json:"kdf"`
						Salt       string `json:"salt"`
						Nonce      string `json:"nonce"`
						WrappedVEK string `json:"wrapped_vek"`
					} `json:"passphrase"`
					Recovery struct {
						KDF        string `json:"kdf"`
						Salt       string `json:"salt"`
						Nonce      string `json:"nonce"`
						WrappedVEK string `json:"wrapped_vek"`
					} `json:"recovery"`
				} `json:"slots"`
			} `json:"encryption"`
		}
		if json.Unmarshal(raw, &m) == nil &&
			m.SchemaVersion == 2 &&
			strings.TrimSpace(m.VaultID) != "" &&
			m.Encryption != nil &&
			m.Encryption.Mode == "e2ee-xchacha20poly1305-v1" &&
			strings.TrimSpace(m.Encryption.KeyCommitment) != "" &&
			m.Encryption.Slots.Passphrase.KDF == "argon2id" &&
			strings.TrimSpace(m.Encryption.Slots.Passphrase.WrappedVEK) != "" &&
			m.Encryption.Slots.Recovery.KDF == "hkdf-sha256" &&
			strings.TrimSpace(m.Encryption.Slots.Recovery.WrappedVEK) != "" {
			probe.HasExistingVault = true
			probe.Encrypted = true
			probe.VaultID = strings.TrimSpace(m.VaultID)
		} else {
			probe.InvalidManifest = true
		}
		return probe
	}
	for _, sub := range []string{"ops", "snapshots", "blobs"} {
		if entries, err := os.ReadDir(filepath.Join(dir, sub)); err == nil {
			for _, ent := range entries {
				if !strings.HasPrefix(ent.Name(), ".") {
					probe.HasExistingVault = true
					return probe
				}
			}
		}
	}
	return probe
}

// DeviceIDPath returns the machine-local file path storing this device's unique sync device_id,
// intentionally kept OUTSIDE both <data_dir> and <sync_dir> so copying a vault never causes collisions.
func DeviceIDPath() string {
	if boot := BootstrapConfigPath(); boot != "" {
		return filepath.Join(filepath.Dir(boot), "device_id")
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "mote", "device_id")
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, ".config", "mote", "device_id")
	}
	return ""
}

// LoadOrCreateDeviceID returns a stable, filesystem-safe, machine-local device ID
// (e.g. "dev_a1b2c3d4e5f6"). Honors MOTE_DEVICE_ID when set.
func LoadOrCreateDeviceID() (string, error) {
	if override := sanitizeDeviceID(os.Getenv(EnvDeviceID)); override != "" {
		return override, nil
	}
	path := DeviceIDPath()
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			if existing := sanitizeDeviceID(string(raw)); existing != "" {
				return existing, nil
			}
		}
	}

	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", fmt.Errorf("generate device id: %w", err)
	}
	id := "dev_" + hex.EncodeToString(rnd[:])

	if path != "" {
		_ = writeFileAtomic(path, []byte(id+"\n"), ".device-id-*.tmp", 0o644)
	}
	return id, nil
}

func sanitizeDeviceID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}
