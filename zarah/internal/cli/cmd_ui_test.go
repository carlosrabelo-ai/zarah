package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func stubOpenBrowser(t *testing.T, fn func(string) error) {
	t.Helper()
	prev := openBrowser
	openBrowser = fn
	t.Cleanup(func() { openBrowser = prev })
}

func TestUICommand(t *testing.T) {
	t.Run("help exits 0 and prints usage", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		rc := Run([]string{"ui", "--help"}, nil, &out, &errBuf, "test")
		if rc != exitOK || !strings.Contains(out.String(), "Usage: zarah ui") {
			t.Fatalf("rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
		}
	})

	t.Run("fallback to server.listen and wildcard normalization", func(t *testing.T) {
		tests := []struct {
			name   string
			listen string
			want   string
		}{
			{"default loopback", "127.0.0.1:7842", "http://127.0.0.1:7842/zarah/"},
			{"ipv4 wildcard", "0.0.0.0:7842", "http://127.0.0.1:7842/zarah/"},
			{"ipv6 wildcard", "[::]:7842", "http://[::1]:7842/zarah/"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				cfgPath := filepath.Join(t.TempDir(), "config.yaml")
				if err := os.WriteFile(cfgPath, []byte("server:\n  listen: \""+tc.listen+"\"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				var opened string
				stubOpenBrowser(t, func(u string) error { opened = u; return nil })
				var out, errBuf bytes.Buffer
				rc := Run([]string{"--config", cfgPath, "ui"}, nil, &out, &errBuf, "test")
				if rc != exitOK {
					t.Fatalf("rc=%d stderr=%q", rc, errBuf.String())
				}
				if got := strings.TrimSpace(out.String()); got != tc.want {
					t.Fatalf("stdout=%q, want %q", got, tc.want)
				}
				if opened != tc.want {
					t.Fatalf("opened=%q, want %q", opened, tc.want)
				}
			})
		}
	})

	t.Run("uses sync.server_url from config", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(cfgPath, []byte("sync:\n  server_url: http://10.13.101.11:7842\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var opened string
		stubOpenBrowser(t, func(u string) error { opened = u; return nil })
		var out, errBuf bytes.Buffer
		rc := Run([]string{"--config", cfgPath, "ui"}, nil, &out, &errBuf, "test")
		want := "http://10.13.101.11:7842/zarah/"
		if rc != exitOK || strings.TrimSpace(out.String()) != want || opened != want {
			t.Fatalf("rc=%d out=%q opened=%q err=%q, want %q", rc, out.String(), opened, errBuf.String(), want)
		}
	})

	t.Run("url flag overrides config without duplicating /zarah", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(cfgPath, []byte("sync:\n  server_url: http://ignored:7842\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		tests := []struct {
			raw  string
			want string
		}{
			{"http://10.0.0.1:7842", "http://10.0.0.1:7842/zarah/"},
			{"http://10.0.0.1:7842/zarah", "http://10.0.0.1:7842/zarah/"},
			{"http://10.0.0.1:7842/zarah/", "http://10.0.0.1:7842/zarah/"},
			{"https://example.com/ops", "https://example.com/ops/zarah/"},
			{"https://example.com/ops/zarah/?foo=bar#frag", "https://example.com/ops/zarah/"},
		}
		for _, tc := range tests {
			var opened string
			stubOpenBrowser(t, func(u string) error { opened = u; return nil })
			var out, errBuf bytes.Buffer
			rc := Run([]string{"--config", cfgPath, "ui", "--url", tc.raw}, nil, &out, &errBuf, "test")
			if rc != exitOK || strings.TrimSpace(out.String()) != tc.want || opened != tc.want {
				t.Fatalf("url=%q: rc=%d out=%q opened=%q err=%q, want %q", tc.raw, rc, out.String(), opened, errBuf.String(), tc.want)
			}
		}
	})

	t.Run("targets global, repo-id, and project", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(cfgPath, []byte("sync:\n  server_url: http://10.13.101.11:7842\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		projDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(projDir, ".zarah-id"), []byte("myproj-000000000001\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		cases := []struct {
			args []string
			want string
		}{
			{[]string{"--config", cfgPath, "ui", "--global"}, "http://10.13.101.11:7842/zarah/projects/_global"},
			{[]string{"--config", cfgPath, "ui", "--repo-id", "demo-000000000001"}, "http://10.13.101.11:7842/zarah/projects/demo-000000000001"},
			{[]string{"--config", cfgPath, "ui", "--project", projDir}, "http://10.13.101.11:7842/zarah/projects/myproj-000000000001"},
		}
		for _, tc := range cases {
			var opened string
			stubOpenBrowser(t, func(u string) error { opened = u; return nil })
			var out, errBuf bytes.Buffer
			rc := Run(tc.args, nil, &out, &errBuf, "test")
			if rc != exitOK || strings.TrimSpace(out.String()) != tc.want || opened != tc.want {
				t.Fatalf("args=%v: rc=%d out=%q opened=%q err=%q, want %q", tc.args, rc, out.String(), opened, errBuf.String(), tc.want)
			}
		}
	})

	t.Run("print flag skips browser opener", func(t *testing.T) {
		called := false
		stubOpenBrowser(t, func(string) error { called = true; return nil })
		var out, errBuf bytes.Buffer
		rc := Run([]string{"ui", "--url", "http://127.0.0.1:7842", "--print"}, nil, &out, &errBuf, "test")
		if rc != exitOK || called || strings.TrimSpace(out.String()) != "http://127.0.0.1:7842/zarah/" {
			t.Fatalf("rc=%d called=%v out=%q err=%q", rc, called, out.String(), errBuf.String())
		}
	})

	t.Run("validation errors exit 2", func(t *testing.T) {
		stubOpenBrowser(t, func(string) error { t.Fatal("openBrowser should not be called"); return nil })
		cases := [][]string{
			{"ui", "--url", "ftp://example.com"},
			{"ui", "--repo-id", "INVALID"},
			{"ui", "--global", "--repo-id", "demo-000000000001"},
			{"ui", "--project", t.TempDir(), "--repo-id", "demo-000000000001"},
			{"ui", "--global", "--project", t.TempDir()},
			{"ui", "extra-arg"},
		}
		for _, args := range cases {
			var out, errBuf bytes.Buffer
			rc := Run(args, nil, &out, &errBuf, "test")
			if rc != exitUsage {
				t.Fatalf("args=%v: rc=%d, want 2 (stderr=%q)", args, rc, errBuf.String())
			}
		}
	})

	t.Run("browser error still prints url and exits 1", func(t *testing.T) {
		stubOpenBrowser(t, func(string) error { return errors.New("no opener") })
		var out, errBuf bytes.Buffer
		rc := Run([]string{"ui", "--url", "http://127.0.0.1:7842"}, nil, &out, &errBuf, "test")
		if rc != exitRuntime {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if strings.TrimSpace(out.String()) != "http://127.0.0.1:7842/zarah/" {
			t.Fatalf("stdout=%q", out.String())
		}
		if !strings.Contains(errBuf.String(), "open browser: no opener") {
			t.Fatalf("stderr=%q", errBuf.String())
		}
	})
}
