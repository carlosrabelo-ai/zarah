package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/config"
)

func TestInitWritesMinimalConfig0600(t *testing.T) {
	const secret = "super-secret-bearer-token-0123456789"
	destPath := filepath.Join(t.TempDir(), "nested", "config.yaml")

	var out, errBuf bytes.Buffer
	rc := runInit(
		GlobalOptions{ConfigPath: destPath},
		[]string{
			"--server-url", "http://127.0.0.1:7842/",
			"--token", secret,
			"--machine-id", "Carlos's Laptop!",
			"--no-verify",
			"--json",
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		"0.1.0-test",
	)
	if rc != exitOK {
		t.Fatalf("runInit rc=%d, want 0 (out=%q err=%q)", rc, out.String(), errBuf.String())
	}
	if strings.Contains(out.String(), secret) || strings.Contains(errBuf.String(), secret) {
		t.Fatalf("token leaked in output: out=%q err=%q", out.String(), errBuf.String())
	}

	var res initOutput
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal init json: %v\n%s", err, out.String())
	}
	if res.Path != destPath || res.Mode != "0600" || !res.SyncEnabled || res.Verified {
		t.Fatalf("unexpected init output: %+v", res)
	}

	info, err := os.Stat(destPath)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config mode = %04o, want 0600", perm)
	}

	rawBytes, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	raw := string(rawBytes)
	for _, want := range []string{
		"machine_id: carlos-s-laptop",
		"sync:",
		"enabled: true",
		"server_url: http://127.0.0.1:7842",
		`token: "` + secret + `"`,
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("config missing %q:\n%s", want, raw)
		}
	}
	for _, forbid := range []string{
		"server:",
		"data_dir",
		"token_budget",
		"global_token_budget",
		"dedup_threshold",
		"wip_ttl_days",
		"dead_end_ttl_days",
		"timeout_ms",
	} {
		if strings.Contains(raw, forbid) {
			t.Errorf("config must not contain redundant key %q:\n%s", forbid, raw)
		}
	}

	loaded, err := config.Load(destPath)
	if err != nil {
		t.Fatalf("config.Load failed: %v", err)
	}
	if loaded.MachineID != "carlos-s-laptop" || !loaded.Sync.Enabled || loaded.Sync.ServerURL != "http://127.0.0.1:7842" || loaded.Sync.Token != secret {
		t.Fatalf("unexpected loaded config: %+v", loaded)
	}
	if loaded.TokenBudget != 1500 {
		t.Fatalf("expected default TokenBudget=1500, got %d", loaded.TokenBudget)
	}

	// Local-only config honoring ZARAH_CONFIG.
	localPath := filepath.Join(t.TempDir(), "local.yaml")
	t.Setenv("ZARAH_CONFIG", localPath)
	out.Reset()
	errBuf.Reset()
	rc = runInit(GlobalOptions{}, []string{"--no-verify"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != exitOK {
		t.Fatalf("local runInit rc=%d err=%q", rc, errBuf.String())
	}
	localCfg, err := config.Load(localPath)
	if err != nil {
		t.Fatalf("load local config: %v", err)
	}
	if localCfg.Sync.Enabled {
		t.Fatalf("expected sync disabled in local config, got %+v", localCfg.Sync)
	}

	// --token-stdin reads trimmed single line without leaking token.
	stdinPath := filepath.Join(t.TempDir(), "stdin.yaml")
	out.Reset()
	errBuf.Reset()
	rc = runInit(
		GlobalOptions{ConfigPath: stdinPath},
		[]string{"--server-url", "https://zarah.example.com", "--token-stdin", "--no-verify"},
		strings.NewReader("my-secret-token\n"),
		&out,
		&errBuf,
		"dev",
	)
	if rc != exitOK {
		t.Fatalf("token-stdin runInit rc=%d err=%q", rc, errBuf.String())
	}
	if strings.Contains(out.String(), "my-secret-token") || strings.Contains(errBuf.String(), "my-secret-token") {
		t.Fatalf("stdin token leaked: out=%q err=%q", out.String(), errBuf.String())
	}
	stdinCfg, err := config.Load(stdinPath)
	if err != nil || stdinCfg.Sync.Token != "my-secret-token" {
		t.Fatalf("unexpected stdin config: cfg=%+v err=%v", stdinCfg, err)
	}

	// Validation errors exit 2.
	cases := []struct {
		name  string
		args  []string
		stdin string
	}{
		{name: "token and token-stdin", args: []string{"--server-url", "http://127.0.0.1:7842", "--token", "abc", "--token-stdin"}},
		{name: "token without server-url", args: []string{"--token", "abc"}},
		{name: "empty token-stdin", args: []string{"--server-url", "http://127.0.0.1:7842", "--token-stdin"}, stdin: "   \n"},
		{name: "multiline token-stdin", args: []string{"--server-url", "http://127.0.0.1:7842", "--token-stdin"}, stdin: "line1\nline2\n"},
		{name: "bad scheme", args: []string{"--server-url", "ftp://example.com"}},
		{name: "missing host", args: []string{"--server-url", "http://"}},
		{name: "extra arg", args: []string{"extra"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out.Reset()
			errBuf.Reset()
			p := filepath.Join(t.TempDir(), "c.yaml")
			if rc := runInit(GlobalOptions{ConfigPath: p}, tc.args, strings.NewReader(tc.stdin), &out, &errBuf, "dev"); rc != exitUsage {
				t.Fatalf("rc=%d, want 2 (out=%q err=%q)", rc, out.String(), errBuf.String())
			}
		})
	}
}

func TestInitRefusesOverwriteWithoutForce(t *testing.T) {
	destPath := filepath.Join(t.TempDir(), "config.yaml")
	const sentinel = "sentinel: keep\n"
	if err := os.WriteFile(destPath, []byte(sentinel), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	rc := runInit(GlobalOptions{ConfigPath: destPath}, []string{"--server-url", "http://127.0.0.1:7842", "--no-verify"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != exitUsage {
		t.Fatalf("expected exit 2 without --force, got %d (err=%q)", rc, errBuf.String())
	}
	wantMsg := "zarah init: config already exists at " + destPath + " (pass --force to overwrite)"
	if !strings.Contains(errBuf.String(), wantMsg) {
		t.Fatalf("stderr = %q, want %q", errBuf.String(), wantMsg)
	}
	got, err := os.ReadFile(destPath)
	if err != nil || string(got) != sentinel {
		t.Fatalf("existing config was modified: %q err=%v", string(got), err)
	}

	out.Reset()
	errBuf.Reset()
	rc = runInit(GlobalOptions{ConfigPath: destPath}, []string{"--force", "--server-url", "http://127.0.0.1:7842", "--no-verify"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != exitOK {
		t.Fatalf("expected exit 0 with --force, got %d (err=%q)", rc, errBuf.String())
	}
	info, err := os.Stat(destPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600 after overwrite, got info=%v err=%v", info, err)
	}
	cfg, err := config.Load(destPath)
	if err != nil || !cfg.Sync.Enabled {
		t.Fatalf("expected valid sync-enabled config after overwrite, got cfg=%+v err=%v", cfg, err)
	}
}
