package config

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config holds the full runtime configuration for Mote.
// Precedence: CLI Flags > MOTE_* Env Vars > config.yaml > Built-in Defaults.
type Config struct {
	Addr         string   `yaml:"addr"`
	DataDir      string   `yaml:"data_dir"`
	ConfigPath   string   `yaml:"-"`
	AuthMode     string   `yaml:"auth_mode"`
	CORSOrigins  []string `yaml:"cors_origins"`
	MaxBlobMB    int64    `yaml:"max_blob_mb"`
	GCGraceDays  int      `yaml:"gc_grace_days"`
	ThumbCacheMB int64    `yaml:"thumb_cache_mb"`

	DB      DBConfig      `yaml:"db"`
	Storage StorageConfig `yaml:"storage"`
}

type DBConfig struct {
	Driver string `yaml:"driver"` // "sqlite" | "postgres"
	DSN    string `yaml:"dsn"`
}

type StorageConfig struct {
	Default  string                  `yaml:"default"`
	Backends []StorageBackendConfig  `yaml:"backends"`
}

type StorageBackendConfig struct {
	ID             string `yaml:"id"`
	Kind           string `yaml:"kind"` // "local" | "s3"
	ReadOnly       bool   `yaml:"read_only"`
	RootDir        string `yaml:"root_dir"`         // for local
	Endpoint       string `yaml:"endpoint"`         // for s3
	Bucket         string `yaml:"bucket"`           // for s3
	Region         string `yaml:"region"`           // for s3
	AccessKey      string `yaml:"access_key"`       // for s3
	SecretKey      string `yaml:"secret_key"`       // for s3
	ForcePathStyle bool   `yaml:"force_path_style"` // for s3
	Prefix         string `yaml:"prefix"`           // optional key prefix for s3
}

// Defaults returns a Config populated with safe built-in defaults.
func Defaults() *Config {
	return &Config{
		Addr:         "127.0.0.1:5230",
		DataDir:      "./data",
		AuthMode:     "none",
		MaxBlobMB:    50,
		GCGraceDays:  30,
		ThumbCacheMB: 256,
		DB: DBConfig{
			Driver: "sqlite",
		},
		Storage: StorageConfig{
			Default: "local",
		},
	}
}

// Load parses configuration with priority: CLI Flags > MOTE_* Env > config.yaml > Defaults.
func Load(args []string) (*Config, error) {
	cfg := Defaults()

	// Pre-scan for --config or MOTE_CONFIG so we know which YAML file to load first.
	configPath := strings.TrimSpace(os.Getenv("MOTE_CONFIG"))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--config" || arg == "-config" {
			if i+1 < len(args) {
				configPath = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--config=") {
			configPath = strings.TrimPrefix(arg, "--config=")
		} else if strings.HasPrefix(arg, "-config=") {
			configPath = strings.TrimPrefix(arg, "-config=")
		}
	}
	cfg.ConfigPath = configPath

	// Layer 1: config.yaml (if specified)
	if configPath != "" {
		raw, err := os.ReadFile(configPath)
		if err != nil {
			return nil, fmt.Errorf("read config file %q: %w", configPath, err)
		}
		if err := yaml.Unmarshal(raw, cfg); err != nil {
			return nil, fmt.Errorf("parse config file %q: %w", configPath, err)
		}
	}

	// Layer 2: MOTE_* Environment Variables
	applyEnv(cfg)

	// Layer 3: CLI Flags (only override fields explicitly passed on CLI)
	if err := applyFlags(cfg, args); err != nil {
		return nil, err
	}

	// Finalize derived defaults & validate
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
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_DB_DRIVER")); v != "" {
		cfg.DB.Driver = strings.ToLower(v)
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_DB_DSN")); v != "" {
		cfg.DB.DSN = v
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_STORAGE_DEFAULT")); v != "" {
		cfg.Storage.Default = v
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_AUTH_MODE")); v != "" {
		cfg.AuthMode = strings.ToLower(v)
	}
	if v, ok := os.LookupEnv("MOTE_CORS_ORIGINS"); ok {
		cfg.CORSOrigins = parseCSV(v)
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_MAX_BLOB_MB")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.MaxBlobMB = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_GC_GRACE_DAYS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.GCGraceDays = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("MOTE_THUMB_CACHE_MB")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.ThumbCacheMB = n
		}
	}

	// Quick S3 env vars shortcut (adds or updates an "s3" backend)
	s3Bucket := strings.TrimSpace(os.Getenv("MOTE_S3_BUCKET"))
	s3Endpoint := strings.TrimSpace(os.Getenv("MOTE_S3_ENDPOINT"))
	s3Region := strings.TrimSpace(os.Getenv("MOTE_S3_REGION"))
	s3AccessKey := strings.TrimSpace(os.Getenv("MOTE_S3_ACCESS_KEY"))
	s3SecretKey := strings.TrimSpace(os.Getenv("MOTE_S3_SECRET_KEY"))
	s3PathStyleStr := strings.TrimSpace(os.Getenv("MOTE_S3_PATH_STYLE"))
	s3ID := strings.TrimSpace(os.Getenv("MOTE_S3_ID"))
	if s3ID == "" {
		s3ID = "s3"
	}

	if s3Bucket != "" || s3Endpoint != "" {
		pathStyle := strings.EqualFold(s3PathStyleStr, "true") || s3PathStyleStr == "1"
		found := false
		for i := range cfg.Storage.Backends {
			if cfg.Storage.Backends[i].ID == s3ID {
				b := &cfg.Storage.Backends[i]
				b.Kind = "s3"
				if s3Endpoint != "" {
					b.Endpoint = s3Endpoint
				}
				if s3Bucket != "" {
					b.Bucket = s3Bucket
				}
				if s3Region != "" {
					b.Region = s3Region
				}
				if s3AccessKey != "" {
					b.AccessKey = s3AccessKey
				}
				if s3SecretKey != "" {
					b.SecretKey = s3SecretKey
				}
				if s3PathStyleStr != "" {
					b.ForcePathStyle = pathStyle
				}
				found = true
				break
			}
		}
		if !found {
			if s3Region == "" {
				s3Region = "auto"
			}
			cfg.Storage.Backends = append(cfg.Storage.Backends, StorageBackendConfig{
				ID:             s3ID,
				Kind:           "s3",
				Endpoint:       s3Endpoint,
				Bucket:         s3Bucket,
				Region:         s3Region,
				AccessKey:      s3AccessKey,
				SecretKey:      s3SecretKey,
				ForcePathStyle: pathStyle,
			})
		}
	}
}

func applyFlags(cfg *Config, args []string) error {
	fs := flag.NewFlagSet("mote", flag.ContinueOnError)
	var (
		configFile     string
		addr           string
		dataDir        string
		dbDriver       string
		dbDSN          string
		storageDefault string
		authMode       string
		corsOrigins    string
		maxBlobMB      int64
		gcGraceDays    int
	)
	fs.StringVar(&configFile, "config", cfg.ConfigPath, "Path to YAML config file")
	fs.StringVar(&addr, "addr", cfg.Addr, "HTTP listen address")
	fs.StringVar(&dataDir, "data", cfg.DataDir, "Data directory path")
	fs.StringVar(&dbDriver, "db-driver", cfg.DB.Driver, "Database driver: sqlite or postgres")
	fs.StringVar(&dbDSN, "db-dsn", cfg.DB.DSN, "Database DSN")
	fs.StringVar(&storageDefault, "storage-default", cfg.Storage.Default, "Default storage backend ID")
	fs.StringVar(&authMode, "auth-mode", cfg.AuthMode, "Authentication mode: none")
	fs.StringVar(&corsOrigins, "cors-origins", strings.Join(cfg.CORSOrigins, ","), "Comma-separated allowed CORS origins")
	fs.Int64Var(&maxBlobMB, "max-blob-mb", cfg.MaxBlobMB, "Maximum blob upload size in MiB")
	fs.IntVar(&gcGraceDays, "gc-grace-days", cfg.GCGraceDays, "Tombstone/blob GC grace period in days")

	if err := fs.Parse(args); err != nil {
		return err
	}

	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	if visited["config"] {
		cfg.ConfigPath = configFile
	}
	if visited["addr"] {
		cfg.Addr = addr
	}
	if visited["data"] {
		cfg.DataDir = dataDir
	}
	if visited["db-driver"] {
		cfg.DB.Driver = strings.ToLower(dbDriver)
	}
	if visited["db-dsn"] {
		cfg.DB.DSN = dbDSN
	}
	if visited["storage-default"] {
		cfg.Storage.Default = storageDefault
	}
	if visited["auth-mode"] {
		cfg.AuthMode = strings.ToLower(authMode)
	}
	if visited["cors-origins"] {
		cfg.CORSOrigins = parseCSV(corsOrigins)
	}
	if visited["max-blob-mb"] {
		cfg.MaxBlobMB = maxBlobMB
	}
	if visited["gc-grace-days"] {
		cfg.GCGraceDays = gcGraceDays
	}
	return nil
}

// Finalize populates derived defaults and validates configuration invariants.
func (c *Config) Finalize() error {
	if c.Addr == "" {
		c.Addr = "127.0.0.1:5230"
	}
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
	if c.AuthMode == "" {
		c.AuthMode = "none"
	}
	switch c.AuthMode {
	case "none":
		// Supported in MVP.
	case "token", "proxy_header":
		return fmt.Errorf("auth_mode %q is reserved for V1; MVP supports \"none\"", c.AuthMode)
	default:
		return fmt.Errorf("unsupported auth_mode %q", c.AuthMode)
	}

	if c.MaxBlobMB <= 0 {
		c.MaxBlobMB = 50
	}
	if c.GCGraceDays < 0 {
		c.GCGraceDays = 30
	}
	if c.ThumbCacheMB <= 0 {
		c.ThumbCacheMB = 256
	}

	c.DB.Driver = strings.ToLower(strings.TrimSpace(c.DB.Driver))
	if c.DB.Driver == "" {
		c.DB.Driver = "sqlite"
	}
	switch c.DB.Driver {
	case "sqlite":
		if c.DB.DSN == "" {
			c.DB.DSN = filepath.Join(c.DataDir, "mote.db")
		}
	case "postgres":
		if c.DB.DSN == "" {
			return errors.New("MOTE_DB_DSN (or db.dsn) is required when db.driver=postgres")
		}
	default:
		return fmt.Errorf("unsupported db.driver %q (expected sqlite or postgres)", c.DB.Driver)
	}

	if c.Storage.Default == "" {
		c.Storage.Default = "local"
	}

	// Ensure a "local" backend exists if no backends configured or if default is "local".
	hasLocal := false
	hasDefault := false
	seenIDs := map[string]bool{}
	for i := range c.Storage.Backends {
		b := &c.Storage.Backends[i]
		b.Kind = strings.ToLower(strings.TrimSpace(b.Kind))
		if b.ID == "" {
			return errors.New("storage backend id must not be empty")
		}
		if seenIDs[b.ID] {
			return fmt.Errorf("duplicate storage backend id %q", b.ID)
		}
		seenIDs[b.ID] = true
		if b.Kind == "local" && b.RootDir == "" {
			b.RootDir = c.DataDir
		}
		if b.ID == "local" {
			hasLocal = true
		}
		if b.ID == c.Storage.Default {
			hasDefault = true
		}
	}
	if !hasLocal && (len(c.Storage.Backends) == 0 || c.Storage.Default == "local") {
		c.Storage.Backends = append(c.Storage.Backends, StorageBackendConfig{
			ID:      "local",
			Kind:    "local",
			RootDir: c.DataDir,
		})
		if c.Storage.Default == "local" {
			hasDefault = true
		}
	}
	if !hasDefault {
		return fmt.Errorf("default storage backend %q not found in configured backends", c.Storage.Default)
	}
	for _, b := range c.Storage.Backends {
		if b.ID == c.Storage.Default && b.ReadOnly {
			return fmt.Errorf("default storage backend %q cannot be read_only", b.ID)
		}
	}
	return nil
}

// MaxBlobBytes returns the upload limit in bytes.
func (c *Config) MaxBlobBytes() int64 {
	return c.MaxBlobMB * 1024 * 1024
}

// ThumbCacheDir returns the rebuildable local directory for image thumbnails.
func (c *Config) ThumbCacheDir() string {
	return filepath.Join(c.DataDir, "cache", "thumbs")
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
		// e.g. ":5230" binds all interfaces (non-loopback)
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
