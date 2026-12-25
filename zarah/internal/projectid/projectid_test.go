package projectid

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func TestResolveFallbackChain(t *testing.T) {
	dataDir := t.TempDir()

	t.Run("zarah-id overrides git origin", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "override-repo")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, repo, "init")
		runGit(t, repo, "remote", "add", "origin", "git@github.com:org/repo.git")
		const pinned = "custom-0123456789ab"
		if err := os.WriteFile(filepath.Join(repo, ".zarah-id"), []byte(pinned+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		id, err := Resolve(repo, dataDir)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		if id.RepoID != pinned || id.Source != "zarah-id" {
			t.Fatalf("got %+v, want RepoID=%s Source=zarah-id", id, pinned)
		}
	})

	t.Run("invalid zarah-id returns InvalidZarahIDError", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "bad-id-repo")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, repo, "init")
		if err := os.WriteFile(filepath.Join(repo, ".zarah-id"), []byte("NOT_VALID\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		_, err := Resolve(repo, dataDir)
		var invErr *InvalidZarahIDError
		if !errors.As(err, &invErr) {
			t.Fatalf("expected InvalidZarahIDError, got %v", err)
		}
	})

	t.Run("different checkout paths share origin RepoID", func(t *testing.T) {
		repoA := filepath.Join(t.TempDir(), "work", "app")
		repoB := filepath.Join(t.TempDir(), "home", "other-name")
		if err := os.MkdirAll(repoA, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(repoB, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, repoA, "init")
		runGit(t, repoA, "remote", "add", "origin", "git@github.com:CarlosRabelo/Zarah.git")
		runGit(t, repoB, "init")
		runGit(t, repoB, "remote", "add", "origin", "https://github.com/carlosrabelo/zarah")

		idA, err := Resolve(repoA, dataDir)
		if err != nil {
			t.Fatalf("Resolve A failed: %v", err)
		}
		idB, err := Resolve(repoB, dataDir)
		if err != nil {
			t.Fatalf("Resolve B failed: %v", err)
		}
		if idA.RepoID != idB.RepoID || idA.Source != "git-origin" || idA.RemoteURL != "github.com/carlosrabelo/zarah" {
			t.Fatalf("mismatch: A=%+v B=%+v", idA, idB)
		}
	})

	t.Run("alphabetically first non-origin remote", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "alt-remote")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, repo, "init")
		runGit(t, repo, "remote", "add", "upstream", "https://github.com/org/up.git")
		runGit(t, repo, "remote", "add", "backup", "https://github.com/org/bak.git")

		id, err := Resolve(repo, dataDir)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		if id.Source != "git-remote:backup" || id.RemoteURL != "github.com/org/bak" {
			t.Fatalf("got %+v, want git-remote:backup", id)
		}
	})

	t.Run("commit-only repo uses git-root-commit", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "commit-only")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, repo, "init")
		runGit(t, repo, "commit", "--allow-empty", "-m", "initial")

		id, err := Resolve(repo, dataDir)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		if id.Source != "git-root-commit" || !IsValidRepoID(id.RepoID) {
			t.Fatalf("got %+v, want git-root-commit", id)
		}
	})

	t.Run("empty git repo falls back to persistent local-registry", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "empty-git")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, repo, "init")

		id1, err := Resolve(repo, dataDir)
		if err != nil {
			t.Fatalf("Resolve 1 failed: %v", err)
		}
		id2, err := Resolve(repo, dataDir)
		if err != nil {
			t.Fatalf("Resolve 2 failed: %v", err)
		}
		if id1.Source != "local-registry" || id1.RepoID != id2.RepoID || !IsValidRepoID(id1.RepoID) {
			t.Fatalf("got id1=%+v id2=%+v", id1, id2)
		}
		if _, err := os.Stat(filepath.Join(repo, ".zarah-id")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Resolve must not create .zarah-id in repo")
		}
	})

	t.Run("non-git dir walks upward for zarah-id", func(t *testing.T) {
		root := t.TempDir()
		sub := filepath.Join(root, "a", "b")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		const pinned = "walked-abcdef012345"
		if err := os.WriteFile(filepath.Join(root, ".zarah-id"), []byte(pinned+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		id, err := Resolve(sub, dataDir)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		if id.RepoID != pinned || id.Source != "zarah-id" || id.RootDir != root {
			t.Fatalf("got %+v, want pinned=%s root=%s", id, pinned, root)
		}
	})

	t.Run("non-git dir without zarah-id uses local-registry", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "plain-dir")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		id, err := Resolve(dir, dataDir)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		if id.Source != "local-registry" || !IsValidRepoID(id.RepoID) {
			t.Fatalf("got %+v", id)
		}
	})
}

func TestPinWritesZarahID(t *testing.T) {
	dataDir := t.TempDir()
	dir := filepath.Join(t.TempDir(), "pinnable")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	id, err := Resolve(dir, dataDir)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	written, err := Pin(dir, id)
	if err != nil {
		t.Fatalf("Pin failed: %v", err)
	}
	raw, err := os.ReadFile(written)
	if err != nil {
		t.Fatalf("ReadFile(.zarah-id) failed: %v", err)
	}
	if string(raw) != id.RepoID+"\n" {
		t.Fatalf("file content = %q, want %q", string(raw), id.RepoID+"\n")
	}

	resolved, err := Resolve(dir, dataDir)
	if err != nil {
		t.Fatalf("Resolve after Pin failed: %v", err)
	}
	if resolved.Source != "zarah-id" || resolved.RepoID != id.RepoID {
		t.Fatalf("got %+v, want source=zarah-id repo=%s", resolved, id.RepoID)
	}
}

func TestLocalRegistryConcurrentSafe(t *testing.T) {
	dataDir := t.TempDir()
	base := t.TempDir()
	const workers = 16

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	ids := make([]string, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			dir := filepath.Join(base, "proj-"+string(rune('a'+idx)))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				errs <- err
				return
			}
			id, err := Resolve(dir, dataDir)
			if err != nil {
				errs <- err
				return
			}
			ids[idx] = id.RepoID
		}(i)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Resolve error: %v", err)
	}

	for i := 0; i < workers; i++ {
		dir := filepath.Join(base, "proj-"+string(rune('a'+i)))
		id, err := Resolve(dir, dataDir)
		if err != nil || id.RepoID != ids[i] {
			t.Fatalf("persistence mismatch for %s: got=%+v want=%s err=%v", dir, id, ids[i], err)
		}
	}
}

func TestZarahIDRejectsGlobal(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "global-hijack")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".zarah-id"), []byte("_global\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Resolve(repo, t.TempDir())
	var invErr *InvalidZarahIDError
	if !errors.As(err, &invErr) {
		t.Fatalf("expected InvalidZarahIDError for _global in .zarah-id, got %v", err)
	}
}

func TestResolveGitOriginWithSSHAlias(t *testing.T) {
	prev := sshHostResolver
	sshHostResolver = func(_ context.Context, host string) (string, string, bool) {
		if host == "github-ai.com" {
			return "github.com", "22", true
		}
		return "", "", false
	}
	t.Cleanup(func() { sshHostResolver = prev })

	dataDir := t.TempDir()
	aliasRepo := filepath.Join(t.TempDir(), "alias-repo")
	httpsRepo := filepath.Join(t.TempDir(), "https-repo")
	for _, dir := range []string{aliasRepo, httpsRepo} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "init")
	}
	runGit(t, aliasRepo, "remote", "add", "origin", "git@github-ai.com:org/repo.git")
	runGit(t, httpsRepo, "remote", "add", "origin", "https://github.com/org/repo.git")

	idAlias, err := Resolve(aliasRepo, dataDir)
	if err != nil {
		t.Fatalf("Resolve(aliasRepo) failed: %v", err)
	}
	idHTTPS, err := Resolve(httpsRepo, dataDir)
	if err != nil {
		t.Fatalf("Resolve(httpsRepo) failed: %v", err)
	}

	if idAlias.Source != "git-origin" || idHTTPS.Source != "git-origin" {
		t.Fatalf("unexpected sources: alias=%q https=%q", idAlias.Source, idHTTPS.Source)
	}
	if idAlias.RemoteURL != "github.com/org/repo" {
		t.Fatalf("alias RemoteURL = %q, want github.com/org/repo", idAlias.RemoteURL)
	}
	if idAlias.RepoID != idHTTPS.RepoID {
		t.Fatalf("RepoID mismatch: alias=%q https=%q", idAlias.RepoID, idHTTPS.RepoID)
	}
}
