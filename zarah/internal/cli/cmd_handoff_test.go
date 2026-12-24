package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
)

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
