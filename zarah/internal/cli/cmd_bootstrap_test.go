package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/bootstrap"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
)

func initTempBootstrapRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmdArgs := append([]string{"-C", dir}, args...)
		cmd := exec.Command("git", cmdArgs...)
		cmd.Env = append(os.Environ(),
			"GIT_TERMINAL_PROMPT=0",
			"GIT_AUTHOR_NAME=Tester",
			"GIT_AUTHOR_EMAIL=tester@example.com",
			"GIT_COMMITTER_NAME=Tester",
			"GIT_COMMITTER_EMAIL=tester@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	run("remote", "add", "origin", "https://github.com/example/cli-boot.git")
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module github.com/example/cli-boot\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# CLI Boot\n\nTest repo for bootstrap CLI.\n"), 0o644); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	run("add", "go.mod", "README.md")
	run("commit", "-m", "feat: initial files")
	return dir
}

func TestBootstrapCommand(t *testing.T) {
	repoDir := initTempBootstrapRepo(t)
	dataDir := t.TempDir()

	t.Run("invalid commits range exits 2", func(t *testing.T) {
		for _, val := range []string{"-1", "51"} {
			var out, errBuf bytes.Buffer
			code := Run([]string{"--data-dir", dataDir, "bootstrap", "--project", repoDir, "--commits", val}, nil, &out, &errBuf, "test")
			if code != exitUsage {
				t.Fatalf("--commits %s exited %d, want %d (stderr=%s)", val, code, exitUsage, errBuf.String())
			}
		}
	})

	t.Run("dry run writes nothing", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := Run([]string{"--data-dir", dataDir, "bootstrap", "--project", repoDir, "--dry-run", "--json"}, nil, &out, &errBuf, "test")
		if code != exitOK {
			t.Fatalf("dry-run exited %d (stderr=%s)", code, errBuf.String())
		}
		var rep bootstrap.Report
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("decode report: %v\n%s", err, out.String())
		}
		if !rep.DryRun || rep.Proposed != 3 || rep.Appended != 0 {
			t.Fatalf("unexpected dry-run report: %+v", rep)
		}
		if _, err := os.Stat(filepath.Join(dataDir, "projects", rep.RepoID)); !os.IsNotExist(err) {
			t.Fatalf("projects/%s must not exist after dry-run", rep.RepoID)
		}
	})

	t.Run("real run seeds state and rerun deduplicates", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := Run([]string{"--data-dir", dataDir, "bootstrap", "--project", repoDir, "--json"}, nil, &out, &errBuf, "test")
		if code != exitOK {
			t.Fatalf("bootstrap exited %d (stderr=%s)", code, errBuf.String())
		}
		var first bootstrap.Report
		if err := json.Unmarshal(out.Bytes(), &first); err != nil {
			t.Fatalf("decode first report: %v", err)
		}
		if first.Appended != 3 || first.Deduplicated != 0 {
			t.Fatalf("first report = %+v, want appended=3 dedup=0", first)
		}

		out.Reset()
		errBuf.Reset()
		code = Run([]string{"--data-dir", dataDir, "state", "--project", repoDir}, nil, &out, &errBuf, "test")
		if code != exitOK {
			t.Fatalf("state exited %d (stderr=%s)", code, errBuf.String())
		}
		stateText := out.String()
		for _, want := range []string{"[tags:bootstrap,stack]", "[tags:bootstrap,overview]", "[tags:bootstrap,git]"} {
			if !strings.Contains(stateText, want) {
				t.Errorf("state missing %q:\n%s", want, stateText)
			}
		}

		out.Reset()
		errBuf.Reset()
		code = Run([]string{"--data-dir", dataDir, "bootstrap", "--project", repoDir, "--json"}, nil, &out, &errBuf, "test")
		if code != exitOK {
			t.Fatalf("second bootstrap exited %d (stderr=%s)", code, errBuf.String())
		}
		var second bootstrap.Report
		if err := json.Unmarshal(out.Bytes(), &second); err != nil {
			t.Fatalf("decode second report: %v", err)
		}
		if second.Appended != 0 || second.Deduplicated != 3 {
			t.Fatalf("second report = %+v, want appended=0 dedup=3", second)
		}
	})

	t.Run("sync enabled enqueues appended seed events into spool", func(t *testing.T) {
		syncDataDir := t.TempDir()
		t.Setenv("ZARAH_SYNC_ENABLED", "true")
		var out, errBuf bytes.Buffer
		if rc := Run([]string{"--data-dir", syncDataDir, "bootstrap", "--project", repoDir, "--json"}, nil, &out, &errBuf, "test"); rc != exitOK {
			t.Fatalf("bootstrap exited %d (stderr=%s)", rc, errBuf.String())
		}
		st, err := spool.NewQueue(syncDataDir).Status()
		if err != nil {
			t.Fatalf("spool Status: %v", err)
		}
		if st.Pending != 3 {
			t.Fatalf("expected 3 pending spool events, got %+v", st)
		}
		// Second run deduplicates, so pending count stays 3.
		out.Reset()
		errBuf.Reset()
		if rc := Run([]string{"--data-dir", syncDataDir, "bootstrap", "--project", repoDir, "--json"}, nil, &out, &errBuf, "test"); rc != exitOK {
			t.Fatalf("second bootstrap exited %d (stderr=%s)", rc, errBuf.String())
		}
		st, _ = spool.NewQueue(syncDataDir).Status()
		if st.Pending != 3 {
			t.Fatalf("expected pending=3 after deduplicated rerun, got %+v", st)
		}
	})
}
