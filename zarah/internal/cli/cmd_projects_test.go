package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

func TestProjectsListOrderingAndSkipsLockOnly(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("help and invalid args", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if rc := Run([]string{"projects", "--help"}, nil, &out, &errBuf, "test"); rc != exitOK || !strings.Contains(out.String(), "Usage:") {
			t.Fatalf("help rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
		}
		for _, args := range [][]string{
			{},
			{"bogus"},
			{"list", "extra"},
		} {
			out.Reset()
			errBuf.Reset()
			if rc := runProjects(GlobalOptions{}, args, &out, &errBuf); rc != exitUsage {
				t.Fatalf("args=%v rc=%d, want 2 (err=%q)", args, rc, errBuf.String())
			}
		}
	})

	t.Run("empty data dir returns empty array and friendly message", func(t *testing.T) {
		dataDir := t.TempDir()
		var out, errBuf bytes.Buffer
		if rc := runProjects(GlobalOptions{DataDir: dataDir}, []string{"list", "--json"}, &out, &errBuf); rc != exitOK {
			t.Fatalf("rc=%d stderr=%s", rc, errBuf.String())
		}
		if strings.TrimSpace(out.String()) != "[]" {
			t.Fatalf("got %q, want []", out.String())
		}
		out.Reset()
		errBuf.Reset()
		if rc := runProjects(GlobalOptions{DataDir: dataDir}, []string{"list"}, &out, &errBuf); rc != exitOK {
			t.Fatalf("rc=%d stderr=%s", rc, errBuf.String())
		}
		if !strings.Contains(out.String(), "No projects found.") {
			t.Fatalf("unexpected output: %q", out.String())
		}
	})

	t.Run("pins global first, sorts by updated_at desc, skips lock-only and invalid dirs", func(t *testing.T) {
		dataDir := t.TempDir()
		store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)

		if _, err := store.Append(memory.AppendRequest{
			RepoID:    "_global",
			Type:      memory.EventDecision,
			Content:   "Global rule",
			MachineID: "dev",
			Now:       now.Add(-3 * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Append(memory.AppendRequest{
			RepoID:    "alpha-000000000001",
			Type:      memory.EventDecision,
			Content:   "Alpha decision",
			MachineID: "dev",
			Now:       now.Add(-2 * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Append(memory.AppendRequest{
			RepoID:    "beta-000000000002",
			Type:      memory.EventDecision,
			Content:   "Beta decision",
			MachineID: "dev",
			Now:       now.Add(-1 * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := handoff.Capture(store, handoff.CaptureOptions{
			RepoID:    "beta-000000000002",
			FromAgent: "claude",
			Summary:   "Active beta work",
			NextStep:  "Finish task",
			Now:       now,
		}); err != nil {
			t.Fatal(err)
		}

		// Empty .lock-only directory and invalid repo_id directory must be ignored.
		ghostDir := store.ProjectDir("ghost-000000000003")
		if err := os.MkdirAll(ghostDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ghostDir, ".lock"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dataDir, "projects", "not-valid"), 0o755); err != nil {
			t.Fatal(err)
		}

		var out, errBuf bytes.Buffer
		if rc := runProjects(GlobalOptions{DataDir: dataDir}, []string{"list", "--json"}, &out, &errBuf); rc != exitOK {
			t.Fatalf("rc=%d stderr=%s", rc, errBuf.String())
		}

		var entries []ProjectEntry
		if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
			t.Fatalf("unmarshal: %v\n%s", err, out.String())
		}
		if len(entries) != 3 {
			t.Fatalf("got %d entries, want 3: %+v", len(entries), entries)
		}
		wantOrder := []string{"_global", "beta-000000000002", "alpha-000000000001"}
		for i, wantID := range wantOrder {
			if entries[i].RepoID != wantID {
				t.Fatalf("entries[%d].RepoID=%q, want %q", i, entries[i].RepoID, wantID)
			}
		}
		if !entries[0].IsGlobal || !entries[1].HasActiveHandoff || entries[2].HasActiveHandoff {
			t.Fatalf("unexpected flags in entries: %+v", entries)
		}

		out.Reset()
		errBuf.Reset()
		if rc := runProjects(GlobalOptions{DataDir: dataDir}, []string{"list"}, &out, &errBuf); rc != exitOK {
			t.Fatalf("text list rc=%d stderr=%s", rc, errBuf.String())
		}
		txt := out.String()
		if !strings.Contains(txt, "PROJECT") || !strings.Contains(txt, "beta-000000000002") || !strings.Contains(txt, "active") {
			t.Fatalf("unexpected table output:\n%s", txt)
		}
		if strings.Contains(txt, "ghost-000000000003") || strings.Contains(txt, "not-valid") {
			t.Fatalf("table must omit ghost/invalid dirs:\n%s", txt)
		}
	})
}

func TestProjectsRemoveGuardsAndReindex(t *testing.T) {
	dataDir := t.TempDir()
	const repoID = "demo-000000000001"

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "DECISION", "zxqremovablemarker"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("append rc=%d stderr=%s", rc, errBuf.String())
	}

	// Verify event is searchable before removal.
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "search", "--all", "zxqremovablemarker"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("search before rm rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "zxqremovablemarker") {
		t.Fatalf("expected hit before removal:\n%s", out.String())
	}

	// Guard: _global cannot be removed.
	out.Reset()
	errBuf.Reset()
	if rc := runProjects(GlobalOptions{DataDir: dataDir}, []string{"rm", "_global", "--yes"}, &out, &errBuf); rc != exitUsage || !strings.Contains(errBuf.String(), "cannot remove reserved _global scope") {
		t.Fatalf("_global guard rc=%d err=%q", rc, errBuf.String())
	}

	// Guard: invalid repo_id rejected.
	for _, badID := range []string{"../bad", "INVALID"} {
		out.Reset()
		errBuf.Reset()
		if rc := runProjects(GlobalOptions{DataDir: dataDir}, []string{"rm", badID, "--yes"}, &out, &errBuf); rc != exitUsage || !strings.Contains(errBuf.String(), "invalid repo_id") {
			t.Fatalf("badID=%q rc=%d err=%q", badID, rc, errBuf.String())
		}
	}

	// Guard: missing --yes exits 2 and keeps directory intact.
	out.Reset()
	errBuf.Reset()
	if rc := runProjects(GlobalOptions{DataDir: dataDir}, []string{"rm", repoID}, &out, &errBuf); rc != exitUsage || !strings.Contains(errBuf.String(), "pass --yes to confirm deletion") {
		t.Fatalf("missing --yes rc=%d err=%q", rc, errBuf.String())
	}
	projDir := filepath.Join(dataDir, "projects", repoID)
	if _, err := os.Stat(projDir); err != nil {
		t.Fatalf("project directory must still exist without --yes: %v", err)
	}

	// Missing project returns exit 1.
	out.Reset()
	errBuf.Reset()
	if rc := runProjects(GlobalOptions{DataDir: dataDir}, []string{"rm", "missing-000000000009", "--yes"}, &out, &errBuf); rc != exitRuntime || !strings.Contains(errBuf.String(), "not found") {
		t.Fatalf("missing project rc=%d err=%q", rc, errBuf.String())
	}

	// Confirmed removal deletes dir and clears FTS5 hits.
	out.Reset()
	errBuf.Reset()
	if rc := runProjects(GlobalOptions{DataDir: dataDir}, []string{"rm", repoID, "--yes", "--json"}, &out, &errBuf); rc != exitOK {
		t.Fatalf("rm rc=%d stderr=%s", rc, errBuf.String())
	}
	var rep projectRemoveReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal rm report: %v\n%s", err, out.String())
	}
	if rep.RepoID != repoID || !rep.Removed || !rep.Reindexed {
		t.Fatalf("unexpected rm report: %+v", rep)
	}
	if _, err := os.Stat(projDir); !os.IsNotExist(err) {
		t.Fatalf("expected project dir removed, stat err=%v", err)
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "search", "--all", "zxqremovablemarker"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("search after rm rc=%d stderr=%s", rc, errBuf.String())
	}
	if strings.Contains(out.String(), "zxqremovablemarker") {
		t.Fatalf("stale search hit remained after project removal:\n%s", out.String())
	}
}
