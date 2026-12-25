package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

func TestInitTokenStdinAndServerVerification(t *testing.T) {
	const validToken = "valid-secret-token-0123456789abcdef"
	const wrongToken = "wrong-secret-token-0123456789abcdef"

	var reqCount atomic.Int32
	var healthStatus atomic.Int32
	healthStatus.Store(http.StatusOK)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		switch r.URL.Path {
		case "/v1/health":
			w.WriteHeader(int(healthStatus.Load()))
		case "/v1/status":
			if r.Header.Get("Authorization") == "Bearer "+validToken {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. Success (200 on /v1/health and /v1/status) via --token-stdin.
	okPath := filepath.Join(t.TempDir(), "ok.yaml")
	var out, errBuf bytes.Buffer
	rc := runInit(
		GlobalOptions{ConfigPath: okPath},
		[]string{"--server-url", srv.URL, "--token-stdin", "--json"},
		strings.NewReader(validToken+"\n"),
		&out,
		&errBuf,
		"0.1.0-test",
	)
	if rc != exitOK {
		t.Fatalf("verified init rc=%d, want 0 (out=%q err=%q)", rc, out.String(), errBuf.String())
	}
	if strings.Contains(out.String(), validToken) || strings.Contains(errBuf.String(), validToken) {
		t.Fatalf("valid token leaked in output: out=%q err=%q", out.String(), errBuf.String())
	}
	var res initOutput
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, out.String())
	}
	if !res.Verified || res.VerifyError != "" || res.Mode != "0600" || !res.SyncEnabled {
		t.Fatalf("unexpected verified init output: %+v", res)
	}
	if info, err := os.Stat(okPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 config at %s, info=%v err=%v", okPath, info, err)
	}

	// 2. Auth failure (401 on /v1/status) in JSON mode keeps file and exits 1 without leaking token.
	authPath := filepath.Join(t.TempDir(), "auth-fail.yaml")
	out.Reset()
	errBuf.Reset()
	rc = runInit(
		GlobalOptions{ConfigPath: authPath},
		[]string{"--server-url", srv.URL, "--token-stdin", "--json"},
		strings.NewReader(wrongToken+"\n"),
		&out,
		&errBuf,
		"0.1.0-test",
	)
	if rc != exitRuntime {
		t.Fatalf("auth failure rc=%d, want 1 (out=%q err=%q)", rc, out.String(), errBuf.String())
	}
	if strings.Contains(out.String(), wrongToken) || strings.Contains(errBuf.String(), wrongToken) {
		t.Fatalf("wrong token leaked in output: out=%q err=%q", out.String(), errBuf.String())
	}
	var authRes initOutput
	if err := json.Unmarshal(out.Bytes(), &authRes); err != nil {
		t.Fatalf("unmarshal auth fail json: %v\n%s", err, out.String())
	}
	if authRes.Verified || !strings.Contains(authRes.VerifyError, "401") {
		t.Fatalf("unexpected auth failure output: %+v", authRes)
	}
	if cfg, err := config.Load(authPath); err != nil || cfg.Sync.Token != wrongToken {
		t.Fatalf("expected written config kept after failed verify, cfg=%+v err=%v", cfg, err)
	}

	// Plain-text auth failure reports verified=false on stdout and error on stderr.
	out.Reset()
	errBuf.Reset()
	rc = runInit(
		GlobalOptions{ConfigPath: authPath},
		[]string{"--force", "--server-url", srv.URL, "--token-stdin"},
		strings.NewReader(wrongToken+"\n"),
		&out,
		&errBuf,
		"0.1.0-test",
	)
	if rc != exitRuntime || !strings.Contains(out.String(), "verified=false") || !strings.Contains(errBuf.String(), "401") {
		t.Fatalf("unexpected plain auth failure: rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}
	if strings.Contains(out.String(), wrongToken) || strings.Contains(errBuf.String(), wrongToken) {
		t.Fatalf("wrong token leaked in plain output: out=%q err=%q", out.String(), errBuf.String())
	}

	// 3. Health failure (503 on /v1/health) keeps file and exits 1.
	healthStatus.Store(http.StatusServiceUnavailable)
	healthPath := filepath.Join(t.TempDir(), "health-fail.yaml")
	out.Reset()
	errBuf.Reset()
	rc = runInit(
		GlobalOptions{ConfigPath: healthPath},
		[]string{"--server-url", srv.URL, "--token-stdin", "--json"},
		strings.NewReader(validToken+"\n"),
		&out,
		&errBuf,
		"0.1.0-test",
	)
	if rc != exitRuntime {
		t.Fatalf("health failure rc=%d, want 1", rc)
	}
	var hRes initOutput
	if err := json.Unmarshal(out.Bytes(), &hRes); err != nil {
		t.Fatalf("unmarshal health fail json: %v\n%s", err, out.String())
	}
	if hRes.Verified || !strings.Contains(hRes.VerifyError, "503") {
		t.Fatalf("unexpected health failure output: %+v", hRes)
	}
	if _, err := os.Stat(healthPath); err != nil {
		t.Fatalf("expected config file preserved on health failure: %v", err)
	}
	if strings.Contains(out.String(), validToken) || strings.Contains(errBuf.String(), validToken) {
		t.Fatalf("token leaked on health failure")
	}

	// 4. --no-verify performs zero HTTP requests.
	reqCount.Store(0)
	noVerifyPath := filepath.Join(t.TempDir(), "noverify.yaml")
	out.Reset()
	errBuf.Reset()
	rc = runInit(
		GlobalOptions{ConfigPath: noVerifyPath},
		[]string{"--server-url", srv.URL, "--token-stdin", "--no-verify", "--json"},
		strings.NewReader(validToken+"\n"),
		&out,
		&errBuf,
		"0.1.0-test",
	)
	if rc != exitOK {
		t.Fatalf("--no-verify rc=%d, want 0 (err=%q)", rc, errBuf.String())
	}
	if reqCount.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests with --no-verify, got %d", reqCount.Load())
	}
	var nvRes initOutput
	if err := json.Unmarshal(out.Bytes(), &nvRes); err != nil {
		t.Fatal(err)
	}
	if nvRes.Verified || nvRes.VerifyError != "" {
		t.Fatalf("unexpected --no-verify output: %+v", nvRes)
	}

	// 5. CLI dispatch via Run.
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"init", "--help"}, strings.NewReader(""), &out, &errBuf, "dev"); rc != exitOK || !strings.Contains(out.String(), "Usage: zarah init") {
		t.Fatalf("Run init --help rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}
	dispatchPath := filepath.Join(t.TempDir(), "dispatch.yaml")
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--config", dispatchPath, "init", "--no-verify"}, strings.NewReader(""), &out, &errBuf, "dev"); rc != exitOK {
		t.Fatalf("Run init rc=%d err=%q", rc, errBuf.String())
	}
	if _, err := os.Stat(dispatchPath); err != nil {
		t.Fatalf("expected config created via Run dispatch: %v", err)
	}
}
