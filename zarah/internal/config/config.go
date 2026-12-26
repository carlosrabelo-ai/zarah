package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"gopkg.in/yaml.v3"
)

type Config struct {
	DataDir           string       `yaml:"data_dir"`
	MachineID         string       `yaml:"machine_id"`
	TokenBudget       int          `yaml:"token_budget"`
	GlobalTokenBudget int          `yaml:"global_token_budget"`
	IncludeGlobal     bool         `yaml:"include_global"`
	DedupThreshold    float64      `yaml:"dedup_threshold"`
	WIPTTLDays        int          `yaml:"wip_ttl_days"`
	DeadEndTTLDays    int          `yaml:"dead_end_ttl_days"`
	Sync              SyncConfig   `yaml:"sync"`
	Server            ServerConfig `yaml:"server"`
}

type SyncConfig struct {
	Enabled   bool   `yaml:"enabled"`
	ServerURL string `yaml:"server_url"`
	Token     string `yaml:"token"`
	TimeoutMS int    `yaml:"timeout_ms"`
}

type ServerConfig struct {
	Listen            string `yaml:"listen"`
	Token             string `yaml:"token"`
	AutoCommit        bool   `yaml:"auto_commit"`
	CommitIntervalSec int    `yaml:"commit_interval_sec"`
	WebEnabled        bool   `yaml:"web_enabled"`
	Timezone          string `yaml:"timezone"`
}

// LoadLocation resolves an IANA timezone name for display formatting.
// An empty name or "Local" (case-insensitive) resolves to time.Local.
func LoadLocation(name string) (*time.Location, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.EqualFold(trimmed, "local") {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid server.timezone %q: %w", trimmed, err)
	}
	return loc, nil
}

// SanitizeMachineID normalizes a hostname or machine identifier to lowercase [a-z0-9-],
// collapsing repeated hyphens, trimming edges, and capping length at 64 characters.
func SanitizeMachineID(raw string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-")
	}
	if out == "" {
		return "local"
	}
	return out
}

func defaultDataDir() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "zarah")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".local", "share", "zarah")
	}
	return filepath.Join(home, ".local", "share", "zarah")
}

func Default() Config {
	host, _ := os.Hostname()
	return Config{
		DataDir:           defaultDataDir(),
		MachineID:         SanitizeMachineID(host),
		TokenBudget:       1500,
		GlobalTokenBudget: 500,
		IncludeGlobal:     true,
		DedupThreshold:    0.85,
		WIPTTLDays:        14,
		DeadEndTTLDays:    90,
		Sync: SyncConfig{
			Enabled:   false,
			TimeoutMS: 1500,
		},
		Server: ServerConfig{
			Listen:            "127.0.0.1:7842",
			AutoCommit:        true,
			CommitIntervalSec: 30,
			WebEnabled:        false,
		},
	}
}

func DefaultConfigPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "zarah", "config.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "zarah", "config.yaml"), nil
}

func resolveConfigPath(explicitPath string) (path string, required bool, err error) {
	if explicitPath != "" {
		return explicitPath, true, nil
	}
	if envPath := strings.TrimSpace(os.Getenv("ZARAH_CONFIG")); envPath != "" {
		return envPath, true, nil
	}
	defPath, err := DefaultConfigPath()
	if err != nil {
		return "", false, err
	}
	return defPath, false, nil
}

func Load(explicitPath string) (Config, error) {
	cfg := Default()
	path, required, err := resolveConfigPath(explicitPath)
	if err != nil {
		return Config{}, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if required {
				return Config{}, fmt.Errorf("config file not found: %s", path)
			}
		} else {
			return Config{}, fmt.Errorf("read config %s: %w", path, err)
		}
	} else {
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
			return Config{}, fmt.Errorf("parse config %s: %w", path, err)
		}
	}

	if err := applyEnvOverrides(&cfg); err != nil {
		return Config{}, err
	}
	expandedDataDir, err := ExpandHomePath(cfg.DataDir)
	if err != nil {
		return Config{}, err
	}
	cfg.DataDir = expandedDataDir
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// ExpandHomePath expands an exact "~" or "~/" prefix using os.UserHomeDir.
func ExpandHomePath(raw string) (string, error) {
	if raw != "~" && !strings.HasPrefix(raw, "~/") {
		return raw, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	if raw == "~" {
		return home, nil
	}
	return filepath.Join(home, raw[2:]), nil
}

func applyEnvOverrides(cfg *Config) error {
	if v := os.Getenv("ZARAH_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if v := os.Getenv("ZARAH_MACHINE_ID"); v != "" {
		cfg.MachineID = SanitizeMachineID(v)
	}
	if v := os.Getenv("ZARAH_TOKEN_BUDGET"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid ZARAH_TOKEN_BUDGET %q: %w", v, err)
		}
		cfg.TokenBudget = n
	}
	if v := os.Getenv("ZARAH_GLOBAL_TOKEN_BUDGET"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid ZARAH_GLOBAL_TOKEN_BUDGET %q: %w", v, err)
		}
		cfg.GlobalTokenBudget = n
	}
	if v := os.Getenv("ZARAH_SERVER_URL"); v != "" {
		cfg.Sync.ServerURL = v
	}
	if v := os.Getenv("ZARAH_SERVER_TOKEN"); v != "" {
		cfg.Sync.Token = v
		cfg.Server.Token = v
	}
	if v := os.Getenv("ZARAH_SYNC_ENABLED"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid ZARAH_SYNC_ENABLED %q: %w", v, err)
		}
		cfg.Sync.Enabled = b
	}
	if v := os.Getenv("ZARAH_SYNC_TOKEN"); v != "" {
		cfg.Sync.Token = v
	}
	if v := strings.TrimSpace(os.Getenv("ZARAH_TIMEZONE")); v != "" {
		cfg.Server.Timezone = v
	}
	return nil
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.DataDir) == "" {
		return errors.New("data_dir cannot be empty")
	}
	if c.TokenBudget < 100 || c.TokenBudget > 32000 {
		return fmt.Errorf("invalid token_budget %d: must be between 100 and 32000", c.TokenBudget)
	}
	if c.GlobalTokenBudget < 100 || c.GlobalTokenBudget > 8000 {
		return fmt.Errorf("invalid global_token_budget %d: must be between 100 and 8000", c.GlobalTokenBudget)
	}
	if !(c.DedupThreshold > 0 && c.DedupThreshold <= 1) {
		return fmt.Errorf("invalid dedup_threshold %v: must be in (0, 1]", c.DedupThreshold)
	}
	if c.WIPTTLDays < 1 {
		return fmt.Errorf("invalid wip_ttl_days %d: must be >= 1", c.WIPTTLDays)
	}
	if c.DeadEndTTLDays < 1 {
		return fmt.Errorf("invalid dead_end_ttl_days %d: must be >= 1", c.DeadEndTTLDays)
	}
	if c.Sync.TimeoutMS < 100 || c.Sync.TimeoutMS > 60000 {
		return fmt.Errorf("invalid sync.timeout_ms %d: must be between 100 and 60000", c.Sync.TimeoutMS)
	}
	if c.Server.CommitIntervalSec < 1 || c.Server.CommitIntervalSec > 3600 {
		return fmt.Errorf("invalid server.commit_interval_sec %d: must be between 1 and 3600", c.Server.CommitIntervalSec)
	}
	if strings.TrimSpace(c.Server.Timezone) != "" {
		if _, err := LoadLocation(c.Server.Timezone); err != nil {
			return err
		}
	}
	return nil
}
