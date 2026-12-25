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
)

func TestDoctorLocalChecksAndPermissionsWarn(t *testing.T) {
	const secretToken = "super-secret-doctor-token-0123456789abcdef"

	t.Run("help and invalid args", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if rc := runDoctor(GlobalOptions{}, []string{"--help"}, &out, &errBuf, "1.0.0"); rc != exitOK || !strings.Contains(out.String(), "Usage: zarah doctor") {
			t.Fatalf("help rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
		}
		out.Reset()
		errBuf.Reset()
		if rc := runDoctor(GlobalOptions{}, []string{"extra"}, &out, &errBuf, "1.0.0"); rc != exitUsage {
			t.Fatalf("extra arg rc=%d, want 2", rc)
		}
	})

	t.Run("0644 config with token warns and never leaks token", func(t *testing.T) {
		dataDir := t.TempDir()
		projDir := t.TempDir()
		cfgPath := filepath.Join(t.TempDir(), "config.yaml")
		yaml := "data_dir: " + dataDir + "\nsync:\n  enabled: false\n  token: \"" + secretToken + "\"\n"
		if err := os.WriteFile(cfgPath, []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}

		var out, errBuf bytes.Buffer
		rc := runDoctor(GlobalOptions{ConfigPath: cfgPath}, []string{"--project", projDir, "--json"}, &out, &errBuf, "1.0.0")
		if rc != exitOK {
			t.Fatalf("rc=%d, want 0 (out=%s err=%s)", rc, out.String(), errBuf.String())
		}
		if strings.Contains(out.String(), secretToken) || strings.Contains(errBuf.String(), secretToken) {
			t.Fatalf("doctor leaked bearer token in output")
		}
		if _, err := os.Stat(filepath.Join(dataDir, "index.db")); !os.IsNotExist(err) {
			t.Fatalf("doctor must not create index.db when missing")
		}

		var rep DoctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal report: %v\n%s", err, out.String())
		}
		if !rep.OK || rep.ConfigPath != cfgPath || rep.DataDir != dataDir {
			t.Fatalf("unexpected report header: %+v", rep)
		}
		wantOrder := []string{"config", "project_id", "index", "spool", "plugins"}
		if len(rep.Checks) != len(wantOrder) {
			t.Fatalf("got %d checks, want %d: %+v", len(rep.Checks), len(wantOrder), rep.Checks)
		}
		for i, name := range wantOrder {
			if rep.Checks[i].Name != name {
				t.Fatalf("check[%d].Name=%q, want %q", i, rep.Checks[i].Name, name)
			}
		}
		if rep.Checks[0].Status != "warn" {
			t.Fatalf("expected config warn for mode 0644 with token, got %+v", rep.Checks[0])
		}
		if rep.Checks[2].Status != "ok" || !strings.Contains(rep.Checks[2].Detail, "not initialized") {
			t.Fatalf("unexpected index check: %+v", rep.Checks[2])
		}
	})

	t.Run("0600 config with token stays ok", func(t *testing.T) {
		dataDir := t.TempDir()
		projDir := t.TempDir()
		cfgPath := filepath.Join(t.TempDir(), "config.yaml")
		yaml := "data_dir: " + dataDir + "\nsync:\n  enabled: false\n  token: \"" + secretToken + "\"\n"
		if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}

		var out, errBuf bytes.Buffer
		rc := runDoctor(GlobalOptions{ConfigPath: cfgPath}, []string{"--project", projDir, "--json"}, &out, &errBuf, "1.0.0")
		if rc != exitOK {
			t.Fatalf("rc=%d stderr=%s", rc, errBuf.String())
		}
		var rep DoctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if rep.Checks[0].Status != "ok" {
			t.Fatalf("expected config ok for 0600, got %+v", rep.Checks[0])
		}
	})

	t.Run("corrupt and rejected spool trigger warn", func(t *testing.T) {
		dataDir := t.TempDir()
		projDir := t.TempDir()
		corruptDir := filepath.Join(dataDir, "spool", "corrupt")
		rejectedDir := filepath.Join(dataDir, "spool", "rejected")
		if err := os.MkdirAll(corruptDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(rejectedDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(corruptDir, "bad.json"), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(rejectedDir, "rej.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}

		var out, errBuf bytes.Buffer
		rc := runDoctor(GlobalOptions{DataDir: dataDir}, []string{"--project", projDir, "--json"}, &out, &errBuf, "1.0.0")
		if rc != exitOK {
			t.Fatalf("rc=%d, want 0", rc)
		}
		var rep DoctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if rep.Checks[3].Status != "warn" {
			t.Fatalf("expected spool warn, got %+v", rep.Checks[3])
		}
	})

	t.Run("invalid .zarah-id fails project_id and exits 1", func(t *testing.T) {
		dataDir := t.TempDir()
		projDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(projDir, ".zarah-id"), []byte("_global\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		var out, errBuf bytes.Buffer
		rc := runDoctor(GlobalOptions{DataDir: dataDir}, []string{"--project", projDir}, &out, &errBuf, "1.0.0")
		if rc != exitRuntime {
			t.Fatalf("rc=%d, want 1 (out=%s err=%s)", rc, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "[FAIL] project_id:") {
			t.Fatalf("expected [FAIL] project_id in text output:\n%s", out.String())
		}
	})
}

func TestDoctorRemoteHealthAndAuthChecks(t *testing.T) {
	const secretToken = "remote-secret-doctor-token-0123456789abcdef"

	writeSyncConfig := func(t *testing.T, dataDir, serverURL string, enabled bool, timeoutMS int) string {
		t.Helper()
		cfgPath := filepath.Join(t.TempDir(), "config.yaml")
		enabledStr := "false"
		if enabled {
			enabledStr = "true"
		}
		cfg := "data_dir: " + dataDir + "\nsync:\n  enabled: " + enabledStr + "\n  server_url: " + serverURL + "\n  token: \"" + secretToken + "\"\n"
		if timeoutMS > 0 {
			cfg += "  timeout_ms: 200\n"
		}
		if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		return cfgPath
	}

	findCheck := func(t *testing.T, rep DoctorReport, name string) DoctorCheck {
		t.Helper()
		for _, ch := range rep.Checks {
			if ch.Name == name {
				return ch
			}
		}
		t.Fatalf("missing check %q in %+v", name, rep.Checks)
		return DoctorCheck{}
	}

	t.Run("200 health and status pass", func(t *testing.T) {
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/health":
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "version": "1.2.3"})
			case "/v1/status":
				gotAuth = r.Header.Get("Authorization")
				_ = json.NewEncoder(w).Encode(map[string]any{"projects": 4, "indexed_events": 42})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		cfgPath := writeSyncConfig(t, t.TempDir(), srv.URL, true, 0)
		var out, errBuf bytes.Buffer
		rc := runDoctor(GlobalOptions{ConfigPath: cfgPath}, []string{"--project", t.TempDir(), "--json"}, &out, &errBuf, "1.2.3")
		if rc != exitOK {
			t.Fatalf("rc=%d, want 0 (out=%s err=%s)", rc, out.String(), errBuf.String())
		}
		if gotAuth != "Bearer "+secretToken {
			t.Fatalf("Authorization header mismatch: got %q", gotAuth)
		}
		if strings.Contains(out.String(), secretToken) || strings.Contains(errBuf.String(), secretToken) {
			t.Fatalf("doctor leaked bearer token")
		}
		var rep DoctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatal(err)
		}
		if !rep.OK {
			t.Fatalf("expected OK=true, got %+v", rep)
		}
		h := findCheck(t, rep, "server_health")
		if h.Status != "ok" || !strings.Contains(h.Detail, "version=1.2.3") {
			t.Fatalf("unexpected server_health: %+v", h)
		}
		a := findCheck(t, rep, "server_auth")
		if a.Status != "ok" || !strings.Contains(a.Detail, "projects=4") || !strings.Contains(a.Detail, "events=42") {
			t.Fatalf("unexpected server_auth: %+v", a)
		}
	})

	t.Run("401 status fails auth without leaking token", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/health" {
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "version": "1.2.3"})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		cfgPath := writeSyncConfig(t, t.TempDir(), srv.URL, true, 0)
		var out, errBuf bytes.Buffer
		rc := runDoctor(GlobalOptions{ConfigPath: cfgPath}, []string{"--project", t.TempDir(), "--json"}, &out, &errBuf, "1.2.3")
		if rc != exitRuntime {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if strings.Contains(out.String(), secretToken) || strings.Contains(errBuf.String(), secretToken) {
			t.Fatalf("doctor leaked bearer token")
		}
		var rep DoctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatal(err)
		}
		if rep.OK {
			t.Fatalf("expected OK=false")
		}
		if h := findCheck(t, rep, "server_health"); h.Status != "ok" {
			t.Fatalf("expected server_health ok, got %+v", h)
		}
		if a := findCheck(t, rep, "server_auth"); a.Status != "fail" || !strings.Contains(a.Detail, "401") {
			t.Fatalf("expected server_auth fail 401, got %+v", a)
		}
	})

	t.Run("unreachable server fails both remote checks", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
		closedURL := srv.URL
		srv.Close()

		cfgPath := writeSyncConfig(t, t.TempDir(), closedURL, true, 200)
		var out, errBuf bytes.Buffer
		rc := runDoctor(GlobalOptions{ConfigPath: cfgPath}, []string{"--project", t.TempDir(), "--json"}, &out, &errBuf, "1.2.3")
		if rc != exitRuntime {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if strings.Contains(out.String(), secretToken) || strings.Contains(errBuf.String(), secretToken) {
			t.Fatalf("doctor leaked bearer token")
		}
		var rep DoctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatal(err)
		}
		if rep.OK || findCheck(t, rep, "server_health").Status != "fail" || findCheck(t, rep, "server_auth").Status != "fail" {
			t.Fatalf("expected both remote checks fail: %+v", rep)
		}
	})

	t.Run("sync disabled skips remote checks", func(t *testing.T) {
		cfgPath := writeSyncConfig(t, t.TempDir(), "http://127.0.0.1:1", false, 0)
		var out, errBuf bytes.Buffer
		rc := runDoctor(GlobalOptions{ConfigPath: cfgPath}, []string{"--project", t.TempDir(), "--json"}, &out, &errBuf, "1.2.3")
		if rc != exitOK {
			t.Fatalf("rc=%d, want 0", rc)
		}
		var rep DoctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatal(err)
		}
		if len(rep.Checks) != 5 {
			t.Fatalf("expected 5 local checks when sync disabled, got %d: %+v", len(rep.Checks), rep.Checks)
		}
	})
}
