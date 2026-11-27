package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// ServerInfo describes a running local Mote HTTP server written atomically to <data_dir>/server.json.
type ServerInfo struct {
	URL string `json:"url"`
	PID int    `json:"pid"`
}

// ServerInfoFilePath returns <data_dir>/server.json for the given dataDir.
func ServerInfoFilePath(dataDir string) string {
	return filepath.Join(dataDir, "server.json")
}

// WriteServerInfo atomically persists {"url":"...","pid":...} to <data_dir>/server.json.
func WriteServerInfo(dataDir, baseURL string, pid int) error {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return nil
	}
	cleanURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleanURL == "" {
		return fmt.Errorf("server url is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create data dir for server.json: %w", err)
	}

	encoded, err := json.Marshal(ServerInfo{
		URL: cleanURL,
		PID: pid,
	})
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, ".server-info-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp server.json: %w", err)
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
	if err := os.Rename(tmpName, ServerInfoFilePath(dir)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// ReadServerInfo reads and validates <data_dir>/server.json.
func ReadServerInfo(dataDir string) (*ServerInfo, error) {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return nil, os.ErrNotExist
	}
	raw, err := os.ReadFile(ServerInfoFilePath(dir))
	if err != nil {
		return nil, err
	}
	var info ServerInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, err
	}
	info.URL = strings.TrimRight(strings.TrimSpace(info.URL), "/")
	u, err := url.Parse(info.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid server.json url %q", info.URL)
	}
	return &info, nil
}

// RemoveServerInfo removes <data_dir>/server.json if it exists and (when expectedPID > 0)
// still belongs to expectedPID so a shutting-down instance never removes a newer server's file.
func RemoveServerInfo(dataDir string, expectedPID int) {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return
	}
	path := ServerInfoFilePath(dir)
	if expectedPID > 0 {
		if cur, err := ReadServerInfo(dir); err == nil && cur.PID > 0 && cur.PID != expectedPID {
			return
		}
	}
	_ = os.Remove(path)
}
