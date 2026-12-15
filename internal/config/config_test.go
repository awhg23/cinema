package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeEnvFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cinema.env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write env file: %v", err)
	}
	return path
}

func TestLoadFromConfigFile(t *testing.T) {
	path := writeEnvFile(t, `
# Windows style config (CRLF, quoted path, comments)
CINEMA_ADDR=127.0.0.1:8099
CINEMA_DATA_DIR="C:\cinema\data"
CINEMA_LOG_FILE=C:\cinema\logs\cinema.log
CINEMA_LOG_MAX_BYTES=8388608
CINEMA_LOG_BACKUPS=5
CINEMA_POSTER_FORMAT=webp
`)

	// Make sure ambient variables do not leak into this test.
	for _, key := range []string{
		"CINEMA_ADDR", "CINEMA_DATA_DIR", "CINEMA_DB_PATH", "CINEMA_MEDIA_DIR",
		"CINEMA_LOG_FILE", "CINEMA_LOG_MAX_BYTES", "CINEMA_LOG_BACKUPS",
		"CINEMA_POSTER_FORMAT", "CINEMA_SECURE_COOKIE", "CINEMA_TIMEZONE",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("CINEMA_CONFIG", path)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Addr != "127.0.0.1:8099" {
		t.Fatalf("addr = %q", cfg.Addr)
	}
	if cfg.DataDir != `C:\cinema\data` {
		t.Fatalf("data dir = %q", cfg.DataDir)
	}
	if cfg.LogFile != `C:\cinema\logs\cinema.log` {
		t.Fatalf("log file = %q", cfg.LogFile)
	}
	if cfg.LogMaxBytes != 8388608 || cfg.LogBackups != 5 {
		t.Fatalf("log rotation = %d/%d", cfg.LogMaxBytes, cfg.LogBackups)
	}
	// Derived paths use filepath.Join, which is correct for the OS running the
	// binary; only the configured directory is platform specific.
	if cfg.DBPath == "" || cfg.MediaDir == "" {
		t.Fatal("derived paths were not filled in")
	}
	if !cfg.MockSearch() {
		t.Fatal("placeholder key should enable mock search")
	}
	if cfg.ConfigFile != path {
		t.Fatalf("config file = %q", cfg.ConfigFile)
	}
}

func TestRealEnvBeatsConfigFile(t *testing.T) {
	path := writeEnvFile(t, "CINEMA_ADDR=127.0.0.1:8099\nCINEMA_DATA_DIR=C:\\cinema\\data\n")
	t.Setenv("CINEMA_CONFIG", path)
	t.Setenv("CINEMA_ADDR", "127.0.0.1:9999")
	t.Setenv("CINEMA_DATA_DIR", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9999" {
		t.Fatalf("environment should win, addr = %q", cfg.Addr)
	}
	if cfg.DataDir != `C:\cinema\data` {
		t.Fatalf("empty env var should not block file value, dir = %q", cfg.DataDir)
	}
}

func TestConfigFileErrors(t *testing.T) {
	t.Setenv("CINEMA_CONFIG", filepath.Join(t.TempDir(), "missing.env"))
	if _, err := Load(); err == nil {
		t.Fatal("missing config file should fail")
	}

	bad := writeEnvFile(t, "CINEMA_ADDR\n")
	t.Setenv("CINEMA_CONFIG", bad)
	if _, err := Load(); err == nil {
		t.Fatal("malformed line should fail")
	}

	foreign := writeEnvFile(t, "PATH=/tmp\n")
	t.Setenv("CINEMA_CONFIG", foreign)
	if _, err := Load(); err == nil {
		t.Fatal("non-CINEMA key should be rejected")
	}
}

func TestDiscoverConfigFile(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	configDir := filepath.Join(root, "config")
	for _, dir := range []string{binDir, configDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exePath := filepath.Join(binDir, "cinema.exe")

	if got := discoverConfigFile(exePath); got != "" {
		t.Fatalf("expected no config, got %q", got)
	}
	want := filepath.Join(configDir, "cinema.env")
	if err := os.WriteFile(want, []byte("CINEMA_ADDR=127.0.0.1:8099\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := discoverConfigFile(exePath); got != want {
		t.Fatalf("discover = %q, want %q", got, want)
	}
	// A file next to the binary wins over the sibling config directory.
	nextToExe := filepath.Join(binDir, "cinema.env")
	if err := os.WriteFile(nextToExe, []byte("CINEMA_ADDR=127.0.0.1:8099\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := discoverConfigFile(exePath); got != nextToExe {
		t.Fatalf("discover = %q, want %q", got, nextToExe)
	}
}

func TestLogSettingsValidation(t *testing.T) {
	cfg := Config{
		Addr: "127.0.0.1:1", DataDir: "x", PosterFormat: "webp",
		SessionTTL: time.Hour, InviteTTL: time.Hour, MaxUpload: 1 << 20,
		RateEvery: time.Second, AuthEvery: time.Second, RateBurst: 1, AuthBurst: 1,
		LogMaxBytes: 1024, LogBackups: 5,
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("tiny log size should be rejected")
	}
	cfg.LogMaxBytes = 1 << 20
	cfg.LogBackups = 51
	if err := cfg.Validate(); err == nil {
		t.Fatal("too many log backups should be rejected")
	}
	cfg.LogBackups = 5
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}
