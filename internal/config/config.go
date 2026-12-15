// Package config loads runtime configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config holds every runtime knob of the service. All values come from the
// environment so that systemd EnvironmentFile can provide them.
type Config struct {
	Addr         string // listen address, e.g. 127.0.0.1:8080
	BaseURL      string // public base URL, used for absolute links in logs
	DataDir      string // root for database and poster files
	DBPath       string // sqlite file
	MediaDir     string // poster root (inside DataDir)
	TMDBAPIKey   string // browser-side TMDB key, may be a placeholder
	SecureCookie bool   // send session cookie with the Secure flag
	TrustProxy   bool   // honour X-Forwarded-For from nginx
	SessionTTL   time.Duration
	InviteTTL    time.Duration
	MaxUpload    int64         // max poster upload size in bytes
	PosterFormat string        // "webp" (default) or "jpeg"
	RateBurst    int           // generic per-IP burst
	RateEvery    time.Duration // generic per-IP refill interval
	AuthBurst    int           // login/register burst
	AuthEvery    time.Duration // login/register refill interval
	Location     *time.Location

	// Logging. When LogFile is set the process logs to a size-rotated file
	// instead of stdout (needed for Windows services, which have no console).
	LogFile     string
	LogMaxBytes int64
	LogBackups  int

	// ConfigFile records the env file that was loaded, for logging.
	ConfigFile string
}

// DefaultTMDBPlaceholder is rendered into the page when no key is configured.
const DefaultTMDBPlaceholder = "YOUR_TMDB_API_KEY"

// Load reads configuration and applies documented defaults.
//
// On Windows there is no systemd EnvironmentFile, so CINEMA_CONFIG can point at
// an env-style file (KEY=VALUE, # comments). Real environment variables always
// win, which keeps systemd and container overrides working unchanged.
func Load() (Config, error) {
	cfgPath := strings.TrimSpace(os.Getenv("CINEMA_CONFIG"))
	if cfgPath == "" {
		// Windows convenience: a service started by SCM may not see a freshly
		// written machine-level variable yet, so also look next to the binary
		// (C:\cinema\bin\cinema.env) and in the sibling config directory
		// (C:\cinema\config\cinema.env).
		if exe, err := os.Executable(); err == nil {
			cfgPath = discoverConfigFile(exe)
		}
	}
	if cfgPath != "" {
		if err := loadEnvFile(cfgPath); err != nil {
			return Config{}, err
		}
	}

	cfg := Config{
		Addr:         env("CINEMA_ADDR", "127.0.0.1:8080"),
		BaseURL:      env("CINEMA_BASE_URL", "http://127.0.0.1:8080"),
		DataDir:      env("CINEMA_DATA_DIR", "./data"),
		DBPath:       os.Getenv("CINEMA_DB_PATH"),
		MediaDir:     os.Getenv("CINEMA_MEDIA_DIR"),
		TMDBAPIKey:   strings.TrimSpace(env("CINEMA_TMDB_API_KEY", DefaultTMDBPlaceholder)),
		SecureCookie: envBool("CINEMA_SECURE_COOKIE", true),
		TrustProxy:   envBool("CINEMA_TRUST_PROXY", true),
		SessionTTL:   envDuration("CINEMA_SESSION_TTL", 30*24*time.Hour),
		InviteTTL:    envDuration("CINEMA_INVITE_TTL", 7*24*time.Hour),
		MaxUpload:    envInt64("CINEMA_MAX_UPLOAD_BYTES", 8<<20),
		PosterFormat: strings.ToLower(env("CINEMA_POSTER_FORMAT", "webp")),
		RateBurst:    int(envInt64("CINEMA_RATE_BURST", 180)),
		RateEvery:    envDuration("CINEMA_RATE_EVERY", 50*time.Millisecond),
		AuthBurst:    int(envInt64("CINEMA_AUTH_BURST", 10)),
		AuthEvery:    envDuration("CINEMA_AUTH_EVERY", 90*time.Second),
		LogFile:      strings.TrimSpace(os.Getenv("CINEMA_LOG_FILE")),
		LogMaxBytes:  envInt64("CINEMA_LOG_MAX_BYTES", 8<<20),
		LogBackups:   int(envInt64("CINEMA_LOG_BACKUPS", 5)),
		ConfigFile:   cfgPath,
	}

	if cfg.DBPath == "" {
		cfg.DBPath = filepath.Join(cfg.DataDir, "cinema.db")
	}
	if cfg.MediaDir == "" {
		cfg.MediaDir = filepath.Join(cfg.DataDir, "media")
	}

	tz := env("CINEMA_TIMEZONE", "Asia/Shanghai")
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.Local
	}
	cfg.Location = loc

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate rejects obviously broken configuration so that the process fails
// fast instead of serving a half-configured app.
func (c Config) Validate() error {
	if c.Addr == "" {
		return errors.New("config: CINEMA_ADDR must not be empty")
	}
	if c.DataDir == "" {
		return errors.New("config: CINEMA_DATA_DIR must not be empty")
	}
	switch c.PosterFormat {
	case "webp", "jpeg":
	default:
		return fmt.Errorf("config: CINEMA_POSTER_FORMAT must be webp or jpeg, got %q", c.PosterFormat)
	}
	if c.SessionTTL <= 0 {
		return errors.New("config: CINEMA_SESSION_TTL must be positive")
	}
	if c.InviteTTL <= 0 {
		return errors.New("config: CINEMA_INVITE_TTL must be positive")
	}
	if c.MaxUpload < 64<<10 {
		return errors.New("config: CINEMA_MAX_UPLOAD_BYTES must be at least 65536")
	}
	if c.RateEvery <= 0 || c.AuthEvery <= 0 || c.RateBurst <= 0 || c.AuthBurst <= 0 {
		return errors.New("config: rate limit settings must be positive")
	}
	if c.LogMaxBytes < 64<<10 {
		return errors.New("config: CINEMA_LOG_MAX_BYTES must be at least 65536")
	}
	if c.LogBackups < 0 || c.LogBackups > 50 {
		return errors.New("config: CINEMA_LOG_BACKUPS must be between 0 and 50")
	}
	return nil
}

// loadEnvFile reads KEY=VALUE pairs and fills os.Environ for keys that are not
// already set. Only CINEMA_* keys are accepted so a config file cannot smuggle
// unrelated environment into the process.
func loadEnvFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("config: read CINEMA_CONFIG %s: %w", path, err)
	}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("config: %s line %d: expected KEY=VALUE", path, i+1)
		}
		key = strings.ToUpper(strings.TrimSpace(key))
		if !envKeyRE.MatchString(key) {
			return fmt.Errorf("config: %s line %d: unsupported key %q", path, i+1, key)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if v, exists := os.LookupEnv(key); exists && v != "" {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("config: %s line %d: %w", path, i+1, err)
		}
	}
	return nil
}

var envKeyRE = regexp.MustCompile(`^CINEMA_[A-Z0-9_]+$`)

// discoverConfigFile looks for a bundled config relative to the executable.
// It never fails: an empty string simply means "no implicit config file".
func discoverConfigFile(exePath string) string {
	dir := filepath.Dir(exePath)
	for _, candidate := range []string{
		filepath.Join(dir, "cinema.env"),
		filepath.Join(dir, "..", "config", "cinema.env"),
	} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return filepath.Clean(candidate)
		}
	}
	return ""
}

// MockSearch reports whether the page should fall back to the bundled offline
// candidate list instead of calling TMDB.
func (c Config) MockSearch() bool {
	k := strings.TrimSpace(c.TMDBAPIKey)
	return k == "" || k == DefaultTMDBPlaceholder
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func envBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return b
}

func envInt64(key string, def int64) int64 {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return def
	}
	return n
}

func envDuration(key string, def time.Duration) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return d
}
