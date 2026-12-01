package syncfolder

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lynrando/Mote/internal/config"
)

func localKeyFilePath(dataDir, vaultID, ext string) (string, error) {
	cleanDir := config.NormalizeDataDirPath(dataDir)
	if cleanDir == "" {
		return "", fmt.Errorf("local data directory is empty")
	}
	safeVault := sanitizeFilenameToken(vaultID)
	if safeVault == "" || safeVault == "0" {
		return "", fmt.Errorf("invalid vault_id %q", vaultID)
	}
	return filepath.Join(cleanDir, "keys", safeVault+ext), nil
}

func localVEKPath(dataDir, vaultID string) (string, error) {
	return localKeyFilePath(dataDir, vaultID, ".key")
}

func localPendingRecoveryPath(dataDir, vaultID string) (string, error) {
	return localKeyFilePath(dataDir, vaultID, ".recovery")
}

func ensureLocalKeysDir(path string) error {
	keyDir := filepath.Dir(path)
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		return fmt.Errorf("create local keys dir: %w", err)
	}
	_ = os.Chmod(keyDir, 0o700)
	return nil
}

// SaveLocalVEK atomically persists the unwrapped 32-byte VEK under <data_dir>/keys/<vault_id>.key
// with owner-only permissions (0700 dir, 0600 file). This file stays strictly inside <data_dir>
// (never inside <sync_dir>) so Desktop, CLI, and MCP share unlocked state with zero OS popup prompts.
func SaveLocalVEK(dataDir, vaultID string, vek [vekSize]byte) error {
	keyPath, err := localVEKPath(dataDir, vaultID)
	if err != nil {
		return err
	}
	if err := ensureLocalKeysDir(keyPath); err != nil {
		return err
	}
	encoded := []byte(base64.StdEncoding.EncodeToString(vek[:]) + "\n")
	if err := writeFileAtomic(keyPath, encoded, 0o600); err != nil {
		return fmt.Errorf("save local vault key: %w", err)
	}
	return nil
}

// LoadLocalVEK loads the cached 32-byte VEK from <data_dir>/keys/<vault_id>.key.
// Returns (zero, false, nil) when the key file does not exist.
func LoadLocalVEK(dataDir, vaultID string) ([vekSize]byte, bool, error) {
	var zero [vekSize]byte
	keyPath, err := localVEKPath(dataDir, vaultID)
	if err != nil {
		return zero, false, err
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return zero, false, nil
		}
		return zero, false, err
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(decoded) != vekSize {
		return zero, false, fmt.Errorf("corrupt local vault key file %s", keyPath)
	}
	var vek [vekSize]byte
	copy(vek[:], decoded)
	return vek, true, nil
}

// DeleteLocalVEK removes the cached local VEK for vaultID so the machine enters locked state.
func DeleteLocalVEK(dataDir, vaultID string) error {
	keyPath, err := localVEKPath(dataDir, vaultID)
	if err != nil {
		return err
	}
	if err := os.Remove(keyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove local vault key: %w", err)
	}
	return nil
}

// SavePendingRecoveryKey stores an unacknowledged one-time recovery key locally under
// <data_dir>/keys/<vault_id>.recovery (0600, never synced) until the user explicitly confirms
// saving it via AcknowledgeRecoveryKey. Prevents losing recovery keys on transient sync errors,
// deferred onboarding transitions, or restarts.
func SavePendingRecoveryKey(dataDir, vaultID, formattedKey string) error {
	clean := strings.TrimSpace(formattedKey)
	if clean == "" {
		return nil
	}
	recPath, err := localPendingRecoveryPath(dataDir, vaultID)
	if err != nil {
		return err
	}
	if err := ensureLocalKeysDir(recPath); err != nil {
		return err
	}
	if err := writeFileAtomic(recPath, []byte(clean+"\n"), 0o600); err != nil {
		return fmt.Errorf("save pending recovery key: %w", err)
	}
	return nil
}

// LoadPendingRecoveryKey returns the unacknowledged recovery key for vaultID, or "" if acknowledged/absent.
func LoadPendingRecoveryKey(dataDir, vaultID string) string {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(vaultID) == "" {
		return ""
	}
	recPath, err := localPendingRecoveryPath(dataDir, vaultID)
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(recPath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// DeletePendingRecoveryKey clears the locally staged recovery key once the user confirms saving it.
func DeletePendingRecoveryKey(dataDir, vaultID string) error {
	recPath, err := localPendingRecoveryPath(dataDir, vaultID)
	if err != nil {
		return err
	}
	if err := os.Remove(recPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove pending recovery key: %w", err)
	}
	return nil
}
