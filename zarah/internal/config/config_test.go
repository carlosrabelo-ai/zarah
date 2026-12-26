package config

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func clearZarahEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"ZARAH_CONFIG",
		"ZARAH_DATA_DIR",
		"ZARAH_MACHINE_ID",
		"ZARAH_TOKEN_BUDGET",
		"ZARAH_GLOBAL_TOKEN_BUDGET",
		"ZARAH_SERVER_URL",
		"ZARAH_SERVER_TOKEN",
		"ZARAH_SYNC_ENABLED",
		"ZARAH_SYNC_TOKEN",
		"ZARAH_TIMEZONE",
	} {
		t.Setenv(k, "")
	}
}

func TestDefaultConfig(t *testing.T) {
	clearZarahEnv(t)
	xdgData := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdgData)

	cfg := Default()
	if cfg.DataDir != filepath.Join(xdgData, "zarah") {
		t.Fatalf("DataDir = %q, want %q", cfg.DataDir, filepath.Join(xdgData, "zarah"))
	}
	if cfg.MachineID == "" {
		t.Fatalf("MachineID should not be empty")
	}
	if cfg.TokenBudget != 1500 || cfg.GlobalTokenBudget != 500 || !cfg.IncludeGlobal {
		t.Fatalf("unexpected token/global defaults: %+v", cfg)
	}
	if cfg.DedupThreshold != 0.85 || cfg.WIPTTLDays != 14 || cfg.DeadEndTTLDays != 90 {
		t.Fatalf("unexpected compaction defaults: %+v", cfg)
	}
	if cfg.Sync.Enabled || cfg.Sync.TimeoutMS != 1500 {
		t.Fatalf("unexpected sync defaults: %+v", cfg.Sync)
	}
	if cfg.Server.Listen != "127.0.0.1:7842" || !cfg.Server.AutoCommit || cfg.Server.CommitIntervalSec != 30 || cfg.Server.WebEnabled {
		t.Fatalf("unexpected server defaults: %+v", cfg.Server)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config should validate, got: %v", err)
	}

	cases := []struct {
		in   string
		want string
	}{
		{"WorkStation_01.local", "workstation-01-local"},
		{"---", "local"},
		{"", "local"},
		{strings.Repeat("a", 80), strings.Repeat("a", 64)},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			if got := SanitizeMachineID(tc.in); got != tc.want {
				t.Errorf("SanitizeMachineID(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestLoadPrecedence(t *testing.T) {
	clearZarahEnv(t)
	tmp := t.TempDir()
	xdgCfg := filepath.Join(tmp, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdgCfg)

	t.Run("missing default uses defaults", func(t *testing.T) {
		cfg, err := Load("")
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.TokenBudget != 1500 {
			t.Fatalf("TokenBudget = %d, want 1500", cfg.TokenBudget)
		}
	})

	t.Run("missing explicit path errors", func(t *testing.T) {
		missing := filepath.Join(tmp, "missing.yaml")
		_, err := Load(missing)
		want := "config file not found: " + missing
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})

	t.Run("missing ZARAH_CONFIG errors", func(t *testing.T) {
		missing := filepath.Join(tmp, "env-missing.yaml")
		t.Setenv("ZARAH_CONFIG", missing)
		_, err := Load("")
		want := "config file not found: " + missing
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})

	t.Run("explicit overrides env overrides xdg", func(t *testing.T) {
		defDir := filepath.Join(xdgCfg, "zarah")
		if err := os.MkdirAll(defDir, 0o755); err != nil {
			t.Fatal(err)
		}
		defFile := filepath.Join(defDir, "config.yaml")
		envFile := filepath.Join(tmp, "env.yaml")
		expFile := filepath.Join(tmp, "explicit.yaml")

		if err := os.WriteFile(defFile, []byte("token_budget: 1100\ninclude_global: false\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(envFile, []byte("token_budget: 1200\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(expFile, []byte("token_budget: 1300\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		t.Setenv("ZARAH_CONFIG", "")
		cfg, err := Load("")
		if err != nil || cfg.TokenBudget != 1100 || cfg.IncludeGlobal {
			t.Fatalf("xdg load got cfg=%+v err=%v", cfg, err)
		}

		t.Setenv("ZARAH_CONFIG", envFile)
		cfg, err = Load("")
		if err != nil || cfg.TokenBudget != 1200 || !cfg.IncludeGlobal {
			t.Fatalf("env load got cfg=%+v err=%v", cfg, err)
		}

		cfg, err = Load(expFile)
		if err != nil || cfg.TokenBudget != 1300 {
			t.Fatalf("explicit load got cfg=%+v err=%v", cfg, err)
		}
	})

	t.Run("empty yaml file uses defaults", func(t *testing.T) {
		emptyFile := filepath.Join(tmp, "empty.yaml")
		if err := os.WriteFile(emptyFile, []byte(""), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(emptyFile)
		if err != nil || cfg.TokenBudget != 1500 {
			t.Fatalf("empty load got cfg=%+v err=%v", cfg, err)
		}
	})
}

func TestEnvOverrides(t *testing.T) {
	clearZarahEnv(t)
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))

	t.Setenv("ZARAH_DATA_DIR", "/custom/data")
	t.Setenv("ZARAH_MACHINE_ID", "My Laptop_01")
	t.Setenv("ZARAH_TOKEN_BUDGET", "2000")
	t.Setenv("ZARAH_GLOBAL_TOKEN_BUDGET", "750")
	t.Setenv("ZARAH_SERVER_URL", "http://10.8.0.1:7842")
	t.Setenv("ZARAH_SERVER_TOKEN", "server-secret-token")
	t.Setenv("ZARAH_SYNC_ENABLED", "true")
	t.Setenv("ZARAH_SYNC_TOKEN", "client-only-token")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.DataDir != "/custom/data" {
		t.Errorf("DataDir = %q", cfg.DataDir)
	}
	if cfg.MachineID != "my-laptop-01" {
		t.Errorf("MachineID = %q", cfg.MachineID)
	}
	if cfg.TokenBudget != 2000 || cfg.GlobalTokenBudget != 750 {
		t.Errorf("budgets = %d / %d", cfg.TokenBudget, cfg.GlobalTokenBudget)
	}
	if !cfg.Sync.Enabled || cfg.Sync.ServerURL != "http://10.8.0.1:7842" {
		t.Errorf("sync = %+v", cfg.Sync)
	}
	if cfg.Server.Token != "server-secret-token" || cfg.Sync.Token != "client-only-token" {
		t.Errorf("tokens server=%q sync=%q", cfg.Server.Token, cfg.Sync.Token)
	}

	t.Setenv("ZARAH_TOKEN_BUDGET", "not-an-int")
	if _, err := Load(""); err == nil {
		t.Errorf("expected error for invalid ZARAH_TOKEN_BUDGET")
	}

	t.Setenv("ZARAH_TOKEN_BUDGET", "1500")
	t.Setenv("ZARAH_SYNC_ENABLED", "maybe")
	if _, err := Load(""); err == nil {
		t.Errorf("expected error for invalid ZARAH_SYNC_ENABLED")
	}
}

func TestUnknownYAMLFieldRejected(t *testing.T) {
	clearZarahEnv(t)
	tmp := t.TempDir()
	path := filepath.Join(tmp, "bad.yaml")
	if err := os.WriteFile(path, []byte("unknown_option: 123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || !strings.HasPrefix(err.Error(), "parse config "+path+": ") {
		t.Fatalf("err = %v, want prefix %q", err, "parse config "+path+": ")
	}
}

func TestValidateBoundaries(t *testing.T) {
	base := Default()
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"valid default", func(*Config) {}, ""},
		{"valid low bounds", func(c *Config) {
			c.TokenBudget = 100
			c.GlobalTokenBudget = 100
			c.DedupThreshold = 0.01
			c.WIPTTLDays = 1
			c.DeadEndTTLDays = 1
			c.Sync.TimeoutMS = 100
			c.Server.CommitIntervalSec = 1
		}, ""},
		{"valid high bounds", func(c *Config) {
			c.TokenBudget = 32000
			c.GlobalTokenBudget = 8000
			c.DedupThreshold = 1
			c.Sync.TimeoutMS = 60000
			c.Server.CommitIntervalSec = 3600
		}, ""},
		{"token_budget low", func(c *Config) { c.TokenBudget = 99 }, "invalid token_budget 99: must be between 100 and 32000"},
		{"token_budget high", func(c *Config) { c.TokenBudget = 32001 }, "invalid token_budget 32001: must be between 100 and 32000"},
		{"global_token_budget low", func(c *Config) { c.GlobalTokenBudget = 50 }, "invalid global_token_budget 50: must be between 100 and 8000"},
		{"global_token_budget high", func(c *Config) { c.GlobalTokenBudget = 8001 }, "invalid global_token_budget 8001: must be between 100 and 8000"},
		{"dedup zero", func(c *Config) { c.DedupThreshold = 0 }, "invalid dedup_threshold 0: must be in (0, 1]"},
		{"dedup high", func(c *Config) { c.DedupThreshold = 1.1 }, "invalid dedup_threshold 1.1: must be in (0, 1]"},
		{"wip ttl zero", func(c *Config) { c.WIPTTLDays = 0 }, "invalid wip_ttl_days 0: must be >= 1"},
		{"dead end ttl zero", func(c *Config) { c.DeadEndTTLDays = 0 }, "invalid dead_end_ttl_days 0: must be >= 1"},
		{"sync timeout low", func(c *Config) { c.Sync.TimeoutMS = 99 }, "invalid sync.timeout_ms 99: must be between 100 and 60000"},
		{"sync timeout high", func(c *Config) { c.Sync.TimeoutMS = 60001 }, "invalid sync.timeout_ms 60001: must be between 100 and 60000"},
		{"commit interval low", func(c *Config) { c.Server.CommitIntervalSec = 0 }, "invalid server.commit_interval_sec 0: must be between 1 and 3600"},
		{"commit interval high", func(c *Config) { c.Server.CommitIntervalSec = 3601 }, "invalid server.commit_interval_sec 3601: must be between 1 and 3600"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.mutate(&cfg)
			err := cfg.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestExpandHomePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cases := []struct {
		in   string
		want string
	}{
		{"~", home},
		{"~/sub/dir", filepath.Join(home, "sub", "dir")},
		{"/abs/path", "/abs/path"},
		{"rel/path", "rel/path"},
		{"~other/x", "~other/x"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := ExpandHomePath(tc.in)
			if err != nil {
				t.Fatalf("ExpandHomePath(%q) error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("ExpandHomePath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	clearZarahEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("data_dir: ~/.local/share/zarah\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load YAML with ~ failed: %v", err)
	}
	wantYAML := filepath.Join(home, ".local", "share", "zarah")
	if cfg.DataDir != wantYAML {
		t.Fatalf("YAML DataDir = %q, want %q", cfg.DataDir, wantYAML)
	}

	t.Setenv("ZARAH_DATA_DIR", "~/custom")
	cfg, err = Load(cfgPath)
	if err != nil {
		t.Fatalf("Load env with ~ failed: %v", err)
	}
	wantEnv := filepath.Join(home, "custom")
	if cfg.DataDir != wantEnv {
		t.Fatalf("env DataDir = %q, want %q", cfg.DataDir, wantEnv)
	}
}

func TestValidateRejectsNaNAndEmptyDataDir(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"nan dedup threshold", func(c *Config) { c.DedupThreshold = math.NaN() }, "invalid dedup_threshold NaN: must be in (0, 1]"},
		{"empty data dir", func(c *Config) { c.DataDir = "" }, "data_dir cannot be empty"},
		{"whitespace data dir", func(c *Config) { c.DataDir = "   " }, "data_dir cannot be empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestServerTimezoneAndLoadLocation(t *testing.T) {
	clearZarahEnv(t)
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("server:\n  timezone: America/Manaus\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load YAML timezone failed: %v", err)
	}
	if cfg.Server.Timezone != "America/Manaus" {
		t.Fatalf("Server.Timezone = %q, want America/Manaus", cfg.Server.Timezone)
	}

	t.Setenv("ZARAH_TIMEZONE", "UTC")
	cfg, err = Load(cfgPath)
	if err != nil {
		t.Fatalf("Load env timezone override failed: %v", err)
	}
	if cfg.Server.Timezone != "UTC" {
		t.Fatalf("Server.Timezone env override = %q, want UTC", cfg.Server.Timezone)
	}

	t.Setenv("ZARAH_TIMEZONE", "Invalid/Zone")
	if _, err := Load(cfgPath); err == nil {
		t.Fatal("expected error for invalid ZARAH_TIMEZONE")
	}

	for _, tc := range []struct {
		name string
		want *time.Location
	}{
		{"", time.Local},
		{"Local", time.Local},
		{"local", time.Local},
		{"UTC", time.UTC},
	} {
		loc, err := LoadLocation(tc.name)
		if err != nil {
			t.Fatalf("LoadLocation(%q) error: %v", tc.name, err)
		}
		if loc != tc.want {
			t.Fatalf("LoadLocation(%q) = %v, want %v", tc.name, loc, tc.want)
		}
	}

	manaus, err := LoadLocation("America/Manaus")
	if err != nil {
		t.Fatalf("LoadLocation(America/Manaus) error: %v", err)
	}
	if manaus.String() != "America/Manaus" {
		t.Fatalf("got %q, want America/Manaus", manaus.String())
	}

	if _, err := LoadLocation("Invalid/Zone"); err == nil {
		t.Fatal("expected error for Invalid/Zone")
	}
}
