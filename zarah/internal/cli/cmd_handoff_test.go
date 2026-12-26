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
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
)

func TestHandoffClearPushesRemoteTombstone(t *testing.T) {
	dataDir := t.TempDir()
	repoID := "demo-000000000001"
	var putPath string
	var putDoc *handoff.HandoffDoc
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var doc handoff.HandoffDoc
		if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		putPath = r.URL.Path
		putDoc = &doc
		_ = json.NewEncoder(w).Encode(map[string]any{"updated": true, "created_at": doc.CreatedAt})
	}))
	defer srv.Close()

	t.Setenv("ZARAH_SYNC_ENABLED", "true")
	t.Setenv("ZARAH_SERVER_URL", srv.URL)
	t.Setenv("ZARAH_SYNC_TOKEN", "test-token")

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "write", "--repo-id", repoID, "--agent", "claude-code", "--summary", "Temporary handoff"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("handoff write rc=%d stderr=%s", rc, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "clear", "--repo-id", repoID}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("handoff clear rc=%d stderr=%s", rc, errBuf.String())
	}
	if putDoc == nil {
		t.Fatalf("expected remote tombstone PUT, stderr=%s", errBuf.String())
	}
	if putPath != "/v1/projects/"+repoID+"/handoff" {
		t.Fatalf("unexpected PUT path %q", putPath)
	}
	if putDoc.RepoID != repoID || !putDoc.Consumed || putDoc.ExpiresAt != putDoc.CreatedAt {
		t.Fatalf("unexpected tombstone doc: %+v", putDoc)
	}
	if _, err := time.Parse(time.RFC3339, putDoc.CreatedAt); err != nil {
		t.Fatalf("tombstone created_at invalid: %q err=%v", putDoc.CreatedAt, err)
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "show", "--repo-id", repoID, "--json"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("handoff show after clear rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), `"exists": false`) {
		t.Fatalf("expected local handoff absent after clear:\n%s", out.String())
	}
}

func TestHandoffCommandsAndConsumeOnce(t *testing.T) {
	dataDir := t.TempDir()
	projDir := t.TempDir()
	repoID := "demo-000000000001"
	if err := os.WriteFile(filepath.Join(projDir, ".zarah-id"), []byte(repoID+"\n"), 0o644); err != nil {
		t.Fatalf("write .zarah-id: %v", err)
	}

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "write", "--repo-id", repoID, "--agent", "claude-code", "--summary", "Investigating auth bug", "--next", "Check cookie TTL", "--json"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("handoff write rc=%d stderr=%s", rc, errBuf.String())
	}
	var doc handoff.HandoffDoc
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("decode handoff doc: %v", err)
	}
	if doc.RepoID != repoID || doc.FromAgent != "claude-code" || doc.Summary != "Investigating auth bug" {
		t.Fatalf("unexpected doc: %+v", doc)
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "show", "--repo-id", repoID}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("handoff show rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "Investigating auth bug") {
		t.Fatalf("handoff show missing summary:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "hook", "session-start", "--project", projDir}, strings.NewReader(`{}`), &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("first session-start rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "<!-- zarah:handoff ") {
		t.Fatalf("expected handoff block on first session-start:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "hook", "session-start", "--project", projDir}, strings.NewReader(`{}`), &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("second session-start rc=%d stderr=%s", rc, errBuf.String())
	}
	if strings.Contains(out.String(), "<!-- zarah:handoff ") {
		t.Fatalf("handoff block must not repeat on second session-start:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "clear", "--repo-id", repoID}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("handoff clear rc=%d stderr=%s", rc, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "show", "--repo-id", repoID, "--json"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("handoff show after clear rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), `"exists": false`) {
		t.Fatalf("expected exists:false after clear:\n%s", out.String())
	}

	// Validation errors exit 2.
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "write", "--repo-id", "bad", "--ttl-hours", "0"}, nil, &out, &errBuf, "test"); rc != exitUsage {
		t.Fatalf("invalid write rc=%d, want 2", rc)
	}
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "write", "--repo-id", repoID, "--ttl-hours", "999"}, nil, &out, &errBuf, "test"); rc != exitUsage {
		t.Fatalf("invalid ttl rc=%d, want 2", rc)
	}
	if rc := Run([]string{"--data-dir", dataDir, "handoff", "unknown"}, nil, &out, &errBuf, "test"); rc != exitUsage {
		t.Fatalf("unknown subcommand rc=%d, want 2", rc)
	}

	// Runtime/IO errors during handoff.Capture exit 1.
	badDataDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(badDataDir, []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", badDataDir, "handoff", "write", "--repo-id", repoID, "--summary", "x"}, nil, &out, &errBuf, "test"); rc != exitRuntime {
		t.Fatalf("io write rc=%d, want %d (stderr=%s)", rc, exitRuntime, errBuf.String())
	}
}
