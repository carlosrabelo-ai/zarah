package gitrepo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureRepoInitializesAndWritesGitignore(t *testing.T) {
	dir := t.TempDir()
	if _, err := EnsureRepo(dir); err != nil {
		t.Fatalf("EnsureRepo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Fatalf(".git missing: %v", err)
	}
	gi, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	for _, want := range []string{"index.db", "index.db-wal", "index.db-shm", "spool/", "*.lock", "local-repos.yaml", "sync-state.yaml"} {
		if !strings.Contains(string(gi), want) {
			t.Errorf(".gitignore missing %q:\n%s", want, string(gi))
		}
	}
	// Re-running EnsureRepo is idempotent.
	if _, err := EnsureRepo(dir); err != nil {
		t.Fatalf("second EnsureRepo: %v", err)
	}
}

func TestCommitWorkerDebouncesAndFlushesOnShutdown(t *testing.T) {
	dir := t.TempDir()
	repo, err := EnsureRepo(dir)
	if err != nil {
		t.Fatalf("EnsureRepo: %v", err)
	}

	projFile := filepath.Join(dir, "projects", "demo-000000000001", "state.md")
	if err := os.MkdirAll(filepath.Dir(projFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projFile, []byte("state content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Write files that must NEVER be committed.
	if err := os.WriteFile(filepath.Join(dir, "index.db"), []byte("sqlite"), 0o644); err != nil {
		t.Fatal(err)
	}
	spoolFile := filepath.Join(dir, "spool", "event.json")
	if err := os.MkdirAll(filepath.Dir(spoolFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spoolFile, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	w := NewCommitWorker(repo, 10*time.Second, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)
	w.MarkDirty("demo-000000000001", 2)
	w.MarkDirty("demo-000000000002", 1)

	if err := w.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if w.LastCommitAt().IsZero() {
		t.Fatal("expected LastCommitAt to be set after flush")
	}

	msg, err := gitExec(context.Background(), dir, "log", "-1", "--pretty=%s")
	if err != nil {
		t.Fatalf("git log: %v", err)
	}
	if msg != "zarah: sync 3 event(s) across 2 project(s)" {
		t.Fatalf("commit message = %q, want %q", msg, "zarah: sync 3 event(s) across 2 project(s)")
	}
	files, err := gitExec(context.Background(), dir, "show", "--name-only", "--pretty=")
	if err != nil {
		t.Fatalf("git show: %v", err)
	}
	if !strings.Contains(files, "projects/demo-000000000001/state.md") {
		t.Fatalf("expected state.md committed, got:\n%s", files)
	}
	if strings.Contains(files, "index.db") || strings.Contains(files, "spool/") {
		t.Fatalf("forbidden files committed:\n%s", files)
	}
}

func TestCommitWorkerRetainsDirtyOnFailure(t *testing.T) {
	dir := t.TempDir()
	repo, err := EnsureRepo(dir)
	if err != nil {
		t.Fatalf("EnsureRepo: %v", err)
	}
	projFile := filepath.Join(dir, "projects", "demo-000000000001", "state.md")
	if err := os.MkdirAll(filepath.Dir(projFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projFile, []byte("retry content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Simulate transient git index lock so git add fails.
	lockPath := filepath.Join(dir, ".git", "index.lock")
	if err := os.WriteFile(lockPath, []byte("locked"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := NewCommitWorker(repo, 10*time.Second, nil)
	w.MarkDirty("demo-000000000001", 2)
	if err := w.Flush(context.Background()); err == nil {
		t.Fatal("expected Flush to fail when .git/index.lock exists")
	}

	// Remove lock and retry Flush; dirty counts must still be retained.
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(context.Background()); err != nil {
		t.Fatalf("retry Flush failed: %v", err)
	}
	msg, err := gitExec(context.Background(), dir, "log", "-1", "--pretty=%s")
	if err != nil {
		t.Fatalf("git log: %v", err)
	}
	if msg != "zarah: sync 2 event(s) across 1 project(s)" {
		t.Fatalf("commit message = %q, want %q", msg, "zarah: sync 2 event(s) across 1 project(s)")
	}
}

func TestEnsureGitignoreAtomic(t *testing.T) {
	dir := t.TempDir()
	if err := ensureGitignore(dir); err != nil {
		t.Fatalf("ensureGitignore: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".zarah-") {
			t.Fatalf("leftover temp file found: %s", e.Name())
		}
	}

	badDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(badDir, ".gitignore"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureGitignore(badDir); err == nil {
		t.Fatal("expected error when .gitignore is a directory")
	}
}
