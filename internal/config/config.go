package config

import (
	"flag"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds the runtime configuration for the local Mote HTTP server.
// Precedence: CLI Flags > MOTE_* Env Vars > User Bootstrap Config > Built-in Defaults.
type Config struct {
	Addr                    string
	DataDir                 string
	DataDirExplicit         bool
	CORSOrigins             []string
	MaxBlobMB               int64
	ThumbCacheMB            int64
	QuickNoteHotkey         string
	QuickNoteHotkeyExplicit bool
}

// DefaultDataDir returns ~/.mote (or ./data if home directory is unavailable).
func DefaultDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "./data"
	}
	return filepath.Join(home, ".mote")
}

// Defaults returns a Config populated with safe local-only defaults.
func Defaults() *Config {
	return &Config{
		Addr:            "127.0.0.1:5230",
		DataDir:         DefaultDataDir(),
		MaxBlobMB:       50,
		ThumbCacheMB:    256,
		QuickNoteHotkey: DefaultQuickNoteHotkey,
	}
}

// Load parses configuration with priority: CLI Flags > MOTE_* Env > User Bootstrap Config > Defaults.
func Load(args []string) (*Config, error) {
	cfg := Defaults()
	if savedDir := LoadBootstrapDataDir(); savedDir != "" {
		cfg.DataDir = savedDir
	}
	applyEnv(cfg)
	if err := applyFlags(cfg, args); err != nil {
		return nil, err
	}
	if err := cfg.Finalize(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := strings.TrimSpace(os.Getenv("MOTE_ADDR")); v != "" {
		cfg.Addr = v
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_DATA")); v != "" {
		cfg.DataDir = v
		cfg.DataDirExplicit = true
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_DATA_DIR")); v != "" {
		cfg.DataDir = v
		cfg.DataDirExplicit = true
	}
	if v, ok := os.LookupEnv("MOTE_CORS_ORIGINS"); ok {
		cfg.CORSOrigins = parseCSV(v)
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_MAX_BLOB_MB")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.MaxBlobMB = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_THUMB_CACHE_MB")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.ThumbCacheMB = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_QUICKNOTE_HOTKEY")); v != "" {
		cfg.QuickNoteHotkey = v
		cfg.QuickNoteHotkeyExplicit = true
	}
}

func applyFlags(cfg *Config, args []string) error {
	fs := flag.NewFlagSet("mote", flag.ContinueOnError)
	var (
		addr            string
		dataDir         string
		corsOrigins     string
		maxBlobMB       int64
		thumbCacheMB    int64
		quickNoteHotkey string
	)
	fs.StringVar(&addr, "addr", cfg.Addr, "HTTP listen address")
	fs.StringVar(&dataDir, "data", cfg.DataDir, "Local data directory path (default ~/.mote)")
	fs.StringVar(&corsOrigins, "cors-origins", strings.Join(cfg.CORSOrigins, ","), "Comma-separated extra allowed CORS origins")
	fs.Int64Var(&maxBlobMB, "max-blob-mb", cfg.MaxBlobMB, "Maximum attachment upload size in MiB")
	fs.Int64Var(&thumbCacheMB, "thumb-cache-mb", cfg.ThumbCacheMB, "Maximum thumbnail disk cache size in MiB")
	fs.StringVar(&quickNoteHotkey, "quicknote-hotkey", cfg.QuickNoteHotkey, "Global Quick Note shortcut accelerator (default Alt+Space)")

	if err := fs.Parse(args); err != nil {
		return err
	}

	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	if visited["addr"] {
		cfg.Addr = addr
	}
	if visited["data"] {
		cfg.DataDir = dataDir
		cfg.DataDirExplicit = true
	}
	if visited["cors-origins"] {
		cfg.CORSOrigins = parseCSV(corsOrigins)
	}
	if visited["max-blob-mb"] {
		cfg.MaxBlobMB = maxBlobMB
	}
	if visited["thumb-cache-mb"] {
		cfg.ThumbCacheMB = thumbCacheMB
	}
	if visited["quicknote-hotkey"] {
		cfg.QuickNoteHotkey = strings.TrimSpace(quickNoteHotkey)
		cfg.QuickNoteHotkeyExplicit = true
	}
	return nil
}

// Finalize populates derived defaults and normalizes paths.
func (c *Config) Finalize() error {
	c.Addr = strings.TrimSpace(c.Addr)
	if c.Addr == "" {
		c.Addr = "127.0.0.1:5230"
	}
	c.DataDir = expandHome(strings.TrimSpace(c.DataDir))
	if c.DataDir == "" {
		c.DataDir = DefaultDataDir()
	}
	if abs, err := filepath.Abs(c.DataDir); err == nil {
		c.DataDir = abs
	}
	if c.MaxBlobMB <= 0 {
		c.MaxBlobMB = 50
	}
	if c.ThumbCacheMB <= 0 {
		c.ThumbCacheMB = 256
	}
	c.QuickNoteHotkey = strings.TrimSpace(c.QuickNoteHotkey)
	if !c.QuickNoteHotkeyExplicit && c.QuickNoteHotkey == "" {
		c.QuickNoteHotkey = DefaultQuickNoteHotkey
	}
	return nil
}

// DBPath returns the SQLite database file path (<data_dir>/mote.db).
func (c *Config) DBPath() string {
	return filepath.Join(c.DataDir, "mote.db")
}

// AssetsDir returns the CAS attachment directory (<data_dir>/assets).
func (c *Config) AssetsDir() string {
	return filepath.Join(c.DataDir, "assets")
}

// ThumbCacheDir returns the rebuildable local directory for image thumbnails (<data_dir>/cache/thumbs).
func (c *Config) ThumbCacheDir() string {
	return filepath.Join(c.DataDir, "cache", "thumbs")
}

// DesktopSettingsPath returns the persisted desktop settings file path (<data_dir>/desktop.json).
func (c *Config) DesktopSettingsPath() string {
	return filepath.Join(c.DataDir, "desktop.json")
}

// ServerInfoPath returns the local server runtime discovery file path (<data_dir>/server.json).
func (c *Config) ServerInfoPath() string {
	return filepath.Join(c.DataDir, "server.json")
}

// BaseURLForAddr converts a listen address (e.g. "127.0.0.1:5230", ":5230", "[::1]:5230")
// into a reachable local HTTP base URL.
func BaseURLForAddr(addr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		clean := strings.TrimRight(strings.TrimSpace(addr), "/")
		if strings.HasPrefix(clean, "http://") || strings.HasPrefix(clean, "https://") {
			return clean
		}
		return "http://" + clean
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// MaxBlobBytes returns the upload limit in bytes.
func (c *Config) MaxBlobBytes() int64 {
	return c.MaxBlobMB * 1024 * 1024
}

// IsLoopbackAddr reports whether c.Addr binds strictly to a loopback host (127.0.0.1, ::1, localhost).
func (c *Config) IsLoopbackAddr() bool {
	return IsLoopbackHost(c.Addr)
}

// IsLoopbackHost inspects a host or host:port string and returns true only for loopback addresses.
func IsLoopbackHost(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func expandHome(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return p
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func parseCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}
