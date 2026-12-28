package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	CachePolicyOnPlay     = "cache_on_play"
	CachePolicyPinnedOnly = "cache_pinned_only"
	CachePolicyDirectOnly = "direct_only"
)

type Config struct {
	Server      ServerConfig      `yaml:"server" json:"server"`
	Storage     StorageConfig     `yaml:"storage" json:"storage"`
	Cache       CacheConfig       `yaml:"cache" json:"cache"`
	SourceGuard SourceGuardConfig `yaml:"source_guard" json:"source_guard"`
	Subsonic    SubsonicConfig    `yaml:"subsonic" json:"subsonic"`
	Plugins     PluginConfig      `yaml:"plugins" json:"plugins"`

	SecretKey []byte `yaml:"-" json:"-"`
}

type ServerConfig struct {
	Addr string `yaml:"addr" json:"addr"`
}

type StorageConfig struct {
	DataDir    string `yaml:"data_dir" json:"data_dir"`
	CacheDir   string `yaml:"cache_dir" json:"cache_dir"`
	ArchiveDir string `yaml:"archive_dir" json:"archive_dir"`
	PluginsDir string `yaml:"plugins_dir" json:"plugins_dir"`
	DBDriver   string `yaml:"db_driver" json:"db_driver"`
}

type SubsonicConfig struct {
	Enabled  bool   `yaml:"enabled" json:"enabled"`
	Username string `yaml:"username" json:"username"`
	Password string `yaml:"password" json:"password"`
}

type PluginConfig struct {
	TimeoutSec      int  `yaml:"timeout_sec" json:"timeout_sec"`
	AllowPrivateNet bool `yaml:"allow_private_net" json:"allow_private_net"`
}

type CacheConfig struct {
	Policy     string `yaml:"policy" json:"policy"`
	MaxL2MB    int64  `yaml:"max_l2_mb" json:"max_l2_mb"`
	FFmpegPath string `yaml:"ffmpeg_path" json:"ffmpeg_path"`
}

// SourceGuardConfig controls generic rate limiting, cooldowns, and idle windows
// for background media caching from any configured external source.
type SourceGuardConfig struct {
	Quality                string  `yaml:"quality" json:"quality"`
	RateLimitRPS           float64 `yaml:"rate_limit_rps" json:"rate_limit_rps"`
	SearchRPS              float64 `yaml:"search_rps" json:"search_rps"`
	ReplyRPS               float64 `yaml:"reply_rps" json:"reply_rps"`
	MaxConcurrency         int     `yaml:"max_concurrency" json:"max_concurrency"`
	CacheCooldownMinMS     int     `yaml:"cache_cooldown_min_ms" json:"cache_cooldown_min_ms"`
	CacheCooldownMaxMS     int     `yaml:"cache_cooldown_max_ms" json:"cache_cooldown_max_ms"`
	CacheMaxPerHour        int     `yaml:"cache_max_per_hour" json:"cache_max_per_hour"`
	DownloadLimitKBPS      int64   `yaml:"download_limit_kbps" json:"download_limit_kbps"`
	CacheIdleWindowEnabled bool    `yaml:"cache_idle_window_enabled" json:"cache_idle_window_enabled"`
	CacheIdleStartHour     int     `yaml:"cache_idle_start_hour" json:"cache_idle_start_hour"`
	CacheIdleEndHour       int     `yaml:"cache_idle_end_hour" json:"cache_idle_end_hour"`
}

func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Addr: ":8080",
		},
		Storage: StorageConfig{
			DataDir:    "./data",
			CacheDir:   "./cache",
			ArchiveDir: "./archive",
			PluginsDir: "",
			DBDriver:   "sqlite",
		},
		Subsonic: SubsonicConfig{
			Enabled:  true,
			Username: "admin",
			Password: "xmusic",
		},
		Plugins: PluginConfig{
			TimeoutSec:      10,
			AllowPrivateNet: false,
		},
		Cache: CacheConfig{
			Policy:     CachePolicyOnPlay,
			MaxL2MB:    20480,
			FFmpegPath: "ffmpeg",
		},
		SourceGuard: SourceGuardConfig{
			Quality:                "high",
			RateLimitRPS:           1.0,
			SearchRPS:              0.5,
			ReplyRPS:               0.4,
			MaxConcurrency:         2,
			CacheCooldownMinMS:     3000,
			CacheCooldownMaxMS:     8000,
			CacheMaxPerHour:        30,
			DownloadLimitKBPS:      2048,
			CacheIdleWindowEnabled: false,
			CacheIdleStartHour:     1,
			CacheIdleEndHour:       7,
		},
	}
}

func Load(path string) (*Config, error) {
	cfg := Default()

	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("read config %s: %w", path, err)
			}
		} else {
			if err := yaml.Unmarshal(b, cfg); err != nil {
				return nil, fmt.Errorf("parse config %s: %w", path, err)
			}
		}
	}

	if v := strings.TrimSpace(os.Getenv("XMUSIC_ADDR")); v != "" {
		cfg.Server.Addr = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_DATA_DIR")); v != "" {
		cfg.Storage.DataDir = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_CACHE_DIR")); v != "" {
		cfg.Storage.CacheDir = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_ARCHIVE_DIR")); v != "" {
		cfg.Storage.ArchiveDir = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_PLUGINS_DIR")); v != "" {
		cfg.Storage.PluginsDir = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_SUBSONIC_USER")); v != "" {
		cfg.Subsonic.Username = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_SUBSONIC_PASS")); v != "" {
		cfg.Subsonic.Password = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_PLUGIN_ALLOW_PRIVATE")); v == "1" || strings.EqualFold(v, "true") {
		cfg.Plugins.AllowPrivateNet = true
	}
	if cfg.Storage.ArchiveDir == "" {
		cfg.Storage.ArchiveDir = "./archive"
	}
	if cfg.Storage.PluginsDir == "" {
		cfg.Storage.PluginsDir = filepath.Join(cfg.Storage.DataDir, "plugins")
	}
	if cfg.Plugins.TimeoutSec <= 0 {
		cfg.Plugins.TimeoutSec = 10
	}
	if cfg.Subsonic.Username == "" {
		cfg.Subsonic.Username = "admin"
	}
	if cfg.Subsonic.Password == "" {
		cfg.Subsonic.Password = "xmusic"
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_DB_DRIVER")); v != "" {
		cfg.Storage.DBDriver = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_CACHE_POLICY")); v != "" {
		cfg.Cache.Policy = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_CACHE_MAX_MB")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.Cache.MaxL2MB = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_FFMPEG_PATH")); v != "" {
		cfg.Cache.FFmpegPath = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_SOURCE_QUALITY")); v != "" {
		cfg.SourceGuard.Quality = v
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_SOURCE_MAX_CONCURRENCY")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.SourceGuard.MaxConcurrency = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_SOURCE_CACHE_MAX_PER_HOUR")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.SourceGuard.CacheMaxPerHour = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("XMUSIC_SOURCE_DOWNLOAD_LIMIT_KBPS")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			cfg.SourceGuard.DownloadLimitKBPS = n
		}
	}

	if !IsValidCachePolicy(cfg.Cache.Policy) {
		cfg.Cache.Policy = CachePolicyOnPlay
	}
	if cfg.Cache.MaxL2MB <= 0 {
		cfg.Cache.MaxL2MB = 20480
	}
	if cfg.Cache.FFmpegPath == "" {
		cfg.Cache.FFmpegPath = "ffmpeg"
	}
	if cfg.SourceGuard.Quality == "" {
		cfg.SourceGuard.Quality = "high"
	}
	if cfg.SourceGuard.RateLimitRPS <= 0 {
		cfg.SourceGuard.RateLimitRPS = 1.0
	}
	if cfg.SourceGuard.SearchRPS <= 0 {
		cfg.SourceGuard.SearchRPS = 0.5
	}
	if cfg.SourceGuard.ReplyRPS <= 0 {
		cfg.SourceGuard.ReplyRPS = 0.4
	}
	if cfg.SourceGuard.MaxConcurrency <= 0 {
		cfg.SourceGuard.MaxConcurrency = 2
	}
	if cfg.SourceGuard.CacheCooldownMinMS <= 0 {
		cfg.SourceGuard.CacheCooldownMinMS = 3000
	}
	if cfg.SourceGuard.CacheCooldownMaxMS < cfg.SourceGuard.CacheCooldownMinMS {
		cfg.SourceGuard.CacheCooldownMaxMS = cfg.SourceGuard.CacheCooldownMinMS + 2000
	}
	if cfg.SourceGuard.CacheMaxPerHour <= 0 {
		cfg.SourceGuard.CacheMaxPerHour = 30
	}
	if cfg.SourceGuard.DownloadLimitKBPS < 0 {
		cfg.SourceGuard.DownloadLimitKBPS = 2048
	}
	if cfg.SourceGuard.CacheIdleStartHour < 0 || cfg.SourceGuard.CacheIdleStartHour > 23 {
		cfg.SourceGuard.CacheIdleStartHour = 1
	}
	if cfg.SourceGuard.CacheIdleEndHour < 0 || cfg.SourceGuard.CacheIdleEndHour > 23 {
		cfg.SourceGuard.CacheIdleEndHour = 7
	}

	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}

	key, err := loadOrCreateSecret(cfg.Storage.DataDir)
	if err != nil {
		return nil, err
	}
	cfg.SecretKey = key

	return cfg, nil
}

func IsValidCachePolicy(p string) bool {
	return p == CachePolicyOnPlay || p == CachePolicyPinnedOnly || p == CachePolicyDirectOnly
}

func (c *Config) EnsureDirs() error {
	dirs := []string{
		c.Storage.DataDir,
		c.Storage.CacheDir,
		c.Storage.ArchiveDir,
		c.Storage.PluginsDir,
		filepath.Join(c.Storage.CacheDir, "assets"),
		filepath.Join(c.Storage.CacheDir, "slices"),
		filepath.Join(c.Storage.CacheDir, "tmp"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("create dir %s: %w", d, err)
		}
	}
	return nil
}

func (c *Config) DBPath() string {
	return filepath.Join(c.Storage.DataDir, "xmusic.db")
}

func (c *Config) AssetsDir() string {
	return filepath.Join(c.Storage.CacheDir, "assets")
}

func (c *Config) SlicesDir() string {
	return filepath.Join(c.Storage.CacheDir, "slices")
}

func (c *Config) TmpDir() string {
	return filepath.Join(c.Storage.CacheDir, "tmp")
}

func loadOrCreateSecret(dataDir string) ([]byte, error) {
	if envHex := strings.TrimSpace(os.Getenv("XMUSIC_SECRET_KEY")); envHex != "" {
		key, err := hex.DecodeString(envHex)
		if err == nil && len(key) == 32 {
			return key, nil
		}
		if len(envHex) >= 32 {
			return []byte(envHex[:32]), nil
		}
		return nil, fmt.Errorf("XMUSIC_SECRET_KEY must be 64 hex chars (32 bytes)")
	}

	secretPath := filepath.Join(dataDir, ".secret.key")
	if b, err := os.ReadFile(secretPath); err == nil {
		key, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err == nil && len(key) == 32 {
			return key, nil
		}
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate secret key: %w", err)
	}
	if err := os.WriteFile(secretPath, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return nil, fmt.Errorf("persist secret key: %w", err)
	}
	return key, nil
}
