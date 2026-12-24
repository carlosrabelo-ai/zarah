package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionCommand(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		version string
		want    string
	}{
		{"subcommand version", []string{"version"}, "1.2.3", "zarah 1.2.3\n"},
		{"flag version", []string{"--version"}, "1.2.3", "zarah 1.2.3\n"},
		{"empty version defaults to dev", []string{"version"}, "", "zarah dev\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := Run(tc.args, strings.NewReader(""), &out, &errBuf, tc.version)
			if code != 0 {
				t.Fatalf("code = %d, want 0 (stderr=%q)", code, errBuf.String())
			}
			if out.String() != tc.want {
				t.Fatalf("stdout = %q, want %q", out.String(), tc.want)
			}
			if errBuf.Len() != 0 {
				t.Fatalf("unexpected stderr: %q", errBuf.String())
			}
		})
	}
}

func TestHelpCommand(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"no args", nil},
		{"help subcommand", []string{"help"}},
		{"--help flag", []string{"--help"}},
		{"-h flag", []string{"-h"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := Run(tc.args, strings.NewReader(""), &out, &errBuf, "dev")
			if code != 0 {
				t.Fatalf("code = %d, want 0 (stderr=%q)", code, errBuf.String())
			}
			if !strings.Contains(out.String(), "Usage:") || !strings.Contains(out.String(), "version") {
				t.Fatalf("unexpected usage output: %q", out.String())
			}
			if errBuf.Len() != 0 {
				t.Fatalf("unexpected stderr: %q", errBuf.String())
			}
		})
	}
}

func TestUnknownCommandExitCode2(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"unknown subcommand", []string{"nonexistent"}, "zarah: unknown command \"nonexistent\"\n"},
		{"unknown with global flag", []string{"--data-dir", "/tmp/x", "bogus"}, "zarah: unknown command \"bogus\"\n"},
		{"invalid global flag", []string{"--nope"}, "zarah: flag provided but not defined: -nope\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := Run(tc.args, strings.NewReader(""), &out, &errBuf, "dev")
			if code != 2 {
				t.Fatalf("code = %d, want 2", code)
			}
			if out.Len() != 0 {
				t.Fatalf("unexpected stdout: %q", out.String())
			}
			if errBuf.String() != tc.wantErr {
				t.Fatalf("stderr = %q, want %q", errBuf.String(), tc.wantErr)
			}
		})
	}
}

func TestGlobalFlagsAndLoadConfig(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("token_budget: 1800\ndata_dir: /from-yaml\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("loads explicit config", func(t *testing.T) {
		cfg, err := loadConfig(GlobalOptions{ConfigPath: cfgPath})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.TokenBudget != 1800 || cfg.DataDir != "/from-yaml" {
			t.Fatalf("got cfg = %+v", cfg)
		}
	})

	t.Run("data-dir overrides yaml", func(t *testing.T) {
		cfg, err := loadConfig(GlobalOptions{ConfigPath: cfgPath, DataDir: "/from-flag"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.DataDir != "/from-flag" {
			t.Fatalf("DataDir = %q, want /from-flag", cfg.DataDir)
		}
	})

	t.Run("missing explicit config returns error", func(t *testing.T) {
		missing := filepath.Join(tmp, "missing.yaml")
		if _, err := loadConfig(GlobalOptions{ConfigPath: missing}); err == nil {
			t.Fatalf("expected error for missing config")
		}
	})
}
