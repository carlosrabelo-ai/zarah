package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/hooks"
)

func TestHookCommandsEndToEnd(t *testing.T) {
	dataDir := t.TempDir()
	projDir := t.TempDir()

	// Seed _global entry to exercise --no-global suppression on session-start.
	var seedOut, seedErr bytes.Buffer
	if rc := Run([]string{"--data-dir", dataDir, "append", "--global", "--type", "DECISION", "Global CLI preference"}, strings.NewReader(""), &seedOut, &seedErr, "dev"); rc != 0 {
		t.Fatalf("seed global failed: code=%d err=%q", rc, seedErr.String())
	}

	payload := `{"cwd":"` + projDir + `","transcript":"SECRET_SHOULD_NOT_LEAK","events":[{"type":"NEXT","content":"Wire spool drain"}]}`
	var out, errBuf bytes.Buffer
	rc := Run([]string{"--data-dir", dataDir, "hook", "session-end", "--format", "json"}, strings.NewReader(payload), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("session-end failed: code=%d err=%q", rc, errBuf.String())
	}
	var endOut hooks.EndOutput
	if err := json.Unmarshal(out.Bytes(), &endOut); err != nil {
		t.Fatalf("unmarshal EndOutput: %v\n%s", err, out.String())
	}
	if endOut.Appended != 1 {
		t.Fatalf("expected Appended=1, got %+v", endOut)
	}

	// Text format includes global + project memory and never leaks transcript.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "hook", "session-start", "--project", projDir, "--format", "text"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("session-start text failed: code=%d err=%q", rc, errBuf.String())
	}
	txt := out.String()
	if !strings.Contains(txt, "Wire spool drain") || !strings.Contains(txt, "<!-- zarah:global ") {
		t.Fatalf("unexpected session-start text output:\n%s", txt)
	}
	if strings.Contains(txt, "SECRET_SHOULD_NOT_LEAK") {
		t.Fatalf("transcript secret leaked into session-start output")
	}

	// --no-global omits _global block.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "hook", "session-start", "--project", projDir, "--no-global", "--format", "text"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || strings.Contains(out.String(), "<!-- zarah:global ") {
		t.Fatalf("--no-global failed: code=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}

	// Verify claude and antigravity formats on both start and end.
	out.Reset()
	rc = Run([]string{"--data-dir", dataDir, "hook", "session-start", "--project", projDir, "--format", "claude"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || !strings.Contains(out.String(), `"hookSpecificOutput"`) {
		t.Fatalf("claude start format failed: code=%d out=%q", rc, out.String())
	}
	out.Reset()
	rc = Run([]string{"--data-dir", dataDir, "hook", "session-start", "--project", projDir, "--format", "antigravity"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || !strings.Contains(out.String(), `"injectSteps"`) {
		t.Fatalf("antigravity start format failed: code=%d out=%q", rc, out.String())
	}
	out.Reset()
	rc = Run([]string{"--data-dir", dataDir, "hook", "session-start", "--project", projDir, "--format", "json"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || !strings.Contains(out.String(), `"additionalContext"`) {
		t.Fatalf("json start format failed: code=%d out=%q", rc, out.String())
	}
	out.Reset()
	rc = Run([]string{"--data-dir", dataDir, "hook", "session-end", "--project", projDir, "--format", "claude"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || out.String() != "{}\n" {
		t.Fatalf("claude end format failed: code=%d out=%q", rc, out.String())
	}
	out.Reset()
	rc = Run([]string{"--data-dir", dataDir, "hook", "session-end", "--project", projDir, "--format", "antigravity"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || out.String() != "{\"decision\":\"allow\"}\n" {
		t.Fatalf("antigravity end format failed: code=%d out=%q", rc, out.String())
	}
	out.Reset()
	rc = Run([]string{"--data-dir", dataDir, "hook", "session-end", "--project", projDir, "--format", "text"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || !strings.HasPrefix(out.String(), "zarah hook session-end: ") {
		t.Fatalf("text end format failed: code=%d out=%q", rc, out.String())
	}
}

func TestHookCommandErrors(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "missing hook name", args: []string{"hook"}},
		{name: "unknown hook name", args: []string{"hook", "bogus"}, wantErr: `zarah: unknown hook "bogus" (expected session-start or session-end)`},
		{name: "invalid start format", args: []string{"hook", "session-start", "--format", "xml"}},
		{name: "invalid end format", args: []string{"hook", "session-end", "--format", "xml"}},
		{name: "unknown flag", args: []string{"hook", "session-start", "--unknown"}},
		{name: "extra arg", args: []string{"hook", "session-end", "extra"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			if rc := Run(tc.args, strings.NewReader(""), &out, &errBuf, "dev"); rc != 2 {
				t.Fatalf("code=%d, want 2 (out=%q err=%q)", rc, out.String(), errBuf.String())
			}
			if tc.wantErr != "" && !strings.Contains(errBuf.String(), tc.wantErr) {
				t.Fatalf("stderr = %q, want substring %q", errBuf.String(), tc.wantErr)
			}
		})
	}
}

func TestHookPropagatesVersionAndAgentHint(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	projDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfgYAML := "data_dir: " + dataDir + "\nsync:\n  enabled: true\n  server_url: " + srv.URL + "\n  token: " + strings.Repeat("t", 32) + "\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	rc := Run([]string{"--config", cfgPath, "hook", "session-start", "--project", projDir, "--format", "json"}, strings.NewReader(`{}`), &out, &errBuf, "1.2.3")
	if rc != 0 {
		t.Fatalf("session-start rc=%d stderr=%s", rc, errBuf.String())
	}
	if gotUA != "zarah/1.2.3" {
		t.Fatalf("User-Agent = %q, want %q", gotUA, "zarah/1.2.3")
	}

	for _, tc := range []struct {
		format    string
		wantAgent string
	}{
		{"claude", "claude"},
		{"antigravity", "antigravity"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			pDir := t.TempDir()
			dDir := t.TempDir()
			out.Reset()
			errBuf.Reset()
			payload := `{"cwd":"` + pDir + `","events":[{"type":"NEXT","content":"Check handoff agent hint"}]}`
			if rc := Run([]string{"--data-dir", dDir, "hook", "session-end", "--format", tc.format}, strings.NewReader(payload), &out, &errBuf, "1.2.3"); rc != 0 {
				t.Fatalf("session-end rc=%d stderr=%s", rc, errBuf.String())
			}
			out.Reset()
			errBuf.Reset()
			if rc := Run([]string{"--data-dir", dDir, "handoff", "show", "--project", pDir, "--json"}, nil, &out, &errBuf, "1.2.3"); rc != 0 {
				t.Fatalf("handoff show rc=%d stderr=%s", rc, errBuf.String())
			}
			var resp struct {
				Exists  bool `json:"exists"`
				Handoff struct {
					FromAgent string `json:"from_agent"`
				} `json:"handoff"`
			}
			if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal handoff show: %v\n%s", err, out.String())
			}
			if !resp.Exists || resp.Handoff.FromAgent != tc.wantAgent {
				t.Fatalf("got exists=%v from_agent=%q, want %q", resp.Exists, resp.Handoff.FromAgent, tc.wantAgent)
			}
		})
	}
}
