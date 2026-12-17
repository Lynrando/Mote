package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// RelayConfig holds peer HTTP relay synchronization credentials and state persisted at <data_dir>/relay.json.
// Token is sensitive and must never be serialized into public API status payloads or logs.
type RelayConfig struct {
	Enabled     bool   `json:"enabled"`
	Endpoint    string `json:"endpoint,omitempty"`
	Token       string `json:"token,omitempty"`
	DeviceID    string `json:"device_id,omitempty"`
	Cursor      int64  `json:"cursor,omitempty"`
	Mode        string `json:"mode,omitempty"`
	ConnectedAt int64  `json:"connected_at,omitempty"`
	LastSyncAt  int64  `json:"last_sync_at,omitempty"`
	LastError   string `json:"last_error,omitempty"`
}

// RelayConfigPath returns <data_dir>/relay.json.
func RelayConfigPath(dataDir string) string {
	dir := NormalizeDataDirPath(dataDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "relay.json")
}

// ValidateRelayEndpoint validates and normalizes a peer relay HTTP endpoint URL.
// Allows https:// for any host, or http:// strictly for loopback hosts (localhost, 127.0.0.1, [::1]).
// Rejects credentials, query strings, and fragments, and strips trailing slashes.
func ValidateRelayEndpoint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("relay endpoint URL is required")
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", fmt.Errorf("relay endpoint URL must not contain whitespace")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid relay endpoint URL %q: %w", raw, err)
	}
	if u.User != nil {
		return "", fmt.Errorf("relay endpoint URL must not include credentials")
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", fmt.Errorf("relay endpoint URL must not include a query string")
	}
	if u.Fragment != "" || u.RawFragment != "" {
		return "", fmt.Errorf("relay endpoint URL must not include a fragment")
	}

	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return "", fmt.Errorf("relay endpoint URL must include a host")
	}

	switch scheme {
	case "https":
		// Allowed for any non-empty host.
	case "http":
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return "", fmt.Errorf("relay endpoint URL must use https (http is allowed only for loopback hosts)")
		}
	default:
		return "", fmt.Errorf("unsupported relay endpoint scheme %q (expected https)", u.Scheme)
	}

	u.Scheme = scheme
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// LoadRelayConfig reads <data_dir>/relay.json. Missing or corrupt files return a disabled zero value.
func LoadRelayConfig(dataDir string) RelayConfig {
	var cfg RelayConfig
	p := RelayConfigPath(dataDir)
	if p == "" {
		return cfg
	}
	raw, err := os.ReadFile(p)
	if err != nil || len(raw) == 0 {
		return cfg
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return RelayConfig{}
	}
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.DeviceID = strings.TrimSpace(cfg.DeviceID)
	cfg.Mode = strings.TrimSpace(cfg.Mode)
	if strings.TrimSpace(cfg.Endpoint) != "" {
		if norm, err := ValidateRelayEndpoint(cfg.Endpoint); err == nil {
			cfg.Endpoint = norm
		} else {
			cfg.Endpoint = ""
			cfg.Enabled = false
		}
	}
	if cfg.Endpoint == "" || cfg.Token == "" {
		cfg.Enabled = false
	}
	return cfg
}

// SaveRelayConfig validates and atomically persists <data_dir>/relay.json with mode 0600.
func SaveRelayConfig(dataDir string, cfg RelayConfig) (RelayConfig, error) {
	cleanDataDir := NormalizeDataDirPath(dataDir)
	if cleanDataDir == "" {
		return RelayConfig{}, fmt.Errorf("local data directory is empty")
	}

	out := RelayConfig{
		Enabled:     cfg.Enabled,
		Token:       strings.TrimSpace(cfg.Token),
		DeviceID:    strings.TrimSpace(cfg.DeviceID),
		Cursor:      cfg.Cursor,
		Mode:        strings.TrimSpace(cfg.Mode),
		ConnectedAt: cfg.ConnectedAt,
		LastSyncAt:  cfg.LastSyncAt,
		LastError:   strings.TrimSpace(cfg.LastError),
	}
	if strings.TrimSpace(cfg.Endpoint) != "" || out.Enabled {
		norm, err := ValidateRelayEndpoint(cfg.Endpoint)
		if err != nil {
			return RelayConfig{}, err
		}
		out.Endpoint = norm
	}
	if out.Enabled && out.Token == "" {
		return RelayConfig{}, fmt.Errorf("relay token is required when relay sync is enabled")
	}

	encoded, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return RelayConfig{}, fmt.Errorf("marshal relay config: %w", err)
	}
	encoded = append(encoded, '\n')
	if err := writeFileAtomic(RelayConfigPath(cleanDataDir), encoded, ".relay-cfg-*.tmp", 0o600); err != nil {
		return RelayConfig{}, fmt.Errorf("write relay config: %w", err)
	}
	return out, nil
}

// RemoveRelayConfig deletes <data_dir>/relay.json if it exists.
func RemoveRelayConfig(dataDir string) error {
	p := RelayConfigPath(dataDir)
	if p == "" {
		return nil
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove relay config: %w", err)
	}
	return nil
}
