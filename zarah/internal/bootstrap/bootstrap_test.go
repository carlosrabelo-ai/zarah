package bootstrap

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

func writeFixtureFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func TestExtractGoAndNodeManifests(t *testing.T) {
	dir := t.TempDir()
	writeFixtureFile(t, dir, "go.mod", "module github.com/example/demo\n\ngo 1.24\n")
	writeFixtureFile(t, dir, "Makefile", "build: ## Build binary\ntest: ## Run tests\nlint: ## Run vet\n")
	writeFixtureFile(t, dir, "package.json", `{
  "name": "demo-ui",
  "engines": {"node": ">=20"},
  "scripts": {"build": "vite build", "dev": "vite", "lint": "eslint .", "test": "vitest"}
}`)
	writeFixtureFile(t, dir, "Dockerfile", "FROM scratch\n")

	events, err := extractManifests(dir)
	if err != nil {
		t.Fatalf("extractManifests: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	ev := events[0]
	if ev.Type != "DECISION" {
		t.Fatalf("type = %q, want DECISION", ev.Type)
	}
	if len(ev.Content) > maxManifestBytes {
		t.Fatalf("content length %d exceeds %d", len(ev.Content), maxManifestBytes)
	}
	for _, want := range []string{
		"Go 1.24 module github.com/example/demo",
		"Node package demo-ui",
		"node >=20",
		"scripts: build, dev, lint, test",
		"Make targets: build, test, lint",
		"Dockerfile",
	} {
		if !strings.Contains(ev.Content, want) {
			t.Errorf("content %q missing %q", ev.Content, want)
		}
	}
	if got := strings.Join(ev.Tags, ","); got != "bootstrap,stack" {
		t.Errorf("tags = %q, want bootstrap,stack", got)
	}
}

func TestExtractReadmeSkipsBadgesAndSecrets(t *testing.T) {
	dir := t.TempDir()
	writeFixtureFile(t, dir, ".env", "API_KEY=sk-top-secret-env-value\n")
	writeFixtureFile(t, dir, "README.md", strings.Join([]string{
		"# Demo Project",
		"",
		"[![CI](https://img.shields.io/badge/ci-pass-green.svg)](https://example.com/ci)",
		`<img src="https://example.com/logo.png" alt="logo" />`,
		"![banner](banner.png)",
		"",
		"```bash",
		"echo should-not-appear",
		"```",
		"",
		"Fast deterministic tool for local workflows.",
		"Leak sk-1234567890abcdef should be dropped.",
		"Leak ghp_abcdef1234567890 should be dropped.",
		"Leak AKIAIOSFODNN7EXAMPLE should be dropped.",
		"Works completely offline.",
		"",
		"## Details",
		"Second section should not appear.",
	}, "\n"))
	writeFixtureFile(t, dir, "AGENTS.md", "## Style\nrules\n## Testing\nmore\n## Secret token=abc\ndrop\n")

	if !IsSensitiveFile(".env") || !IsSensitiveFile(".env.local") || !IsSensitiveFile("server.key") || !IsSensitiveFile("cert.pem") || !IsSensitiveFile("credentials.json") || !IsSensitiveFile("secrets.yaml") {
		t.Fatal("IsSensitiveFile failed to match sensitive files")
	}
	if data, ok, err := readFileBounded(filepath.Join(dir, ".env"), maxReadBytes); err != nil || ok || len(data) != 0 {
		t.Fatalf(".env must never be read: ok=%v len=%d err=%v", ok, len(data), err)
	}

	events, err := extractDocs(dir)
	if err != nil {
		t.Fatalf("extractDocs: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(events), events)
	}

	readme := events[0]
	if readme.Source != "README.md" || strings.Join(readme.Tags, ",") != "bootstrap,overview" {
		t.Fatalf("unexpected readme metadata: %+v", readme)
	}
	for _, want := range []string{"Demo Project", "Fast deterministic tool for local workflows.", "Works completely offline."} {
		if !strings.Contains(readme.Content, want) {
			t.Errorf("readme content %q missing %q", readme.Content, want)
		}
	}
	for _, forbid := range []string{"img.shields.io", "logo.png", "banner.png", "should-not-appear", "sk-123456", "ghp_abcdef", "AKIAIOSFODNN7EXAMPLE", "Second section"} {
		if strings.Contains(readme.Content, forbid) {
			t.Errorf("readme content %q must not contain %q", readme.Content, forbid)
		}
	}

	agents := events[1]
	if agents.Source != "AGENTS.md" || strings.Join(agents.Tags, ",") != "bootstrap,conventions" {
		t.Fatalf("unexpected agents metadata: %+v", agents)
	}
	if !strings.Contains(agents.Content, "Style, Testing") {
		t.Errorf("agents content %q missing expected headings", agents.Content)
	}
	if strings.Contains(agents.Content, "token=") {
		t.Errorf("agents content %q leaked secret heading", agents.Content)
	}
}

func runGitCmd(t *testing.T, dir string, args ...string) {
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
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestExtractGitLogAndNoGitFallback(t *testing.T) {
	t.Run("non-git directory skipped", func(t *testing.T) {
		dir := t.TempDir()
		events, err := extractGitLog(dir, 10)
		if err != nil || len(events) != 0 {
			t.Fatalf("got events=%+v err=%v, want empty", events, err)
		}
	})

	t.Run("empty git repo skipped", func(t *testing.T) {
		dir := t.TempDir()
		runGitCmd(t, dir, "init")
		events, err := extractGitLog(dir, 10)
		if err != nil || len(events) != 0 {
			t.Fatalf("got events=%+v err=%v, want empty", events, err)
		}
	})

	t.Run("commits with tag and secret filtering", func(t *testing.T) {
		dir := t.TempDir()
		runGitCmd(t, dir, "init")
		writeFixtureFile(t, dir, "a.txt", "1\n")
		runGitCmd(t, dir, "add", "a.txt")
		runGitCmd(t, dir, "commit", "-m", "feat: initial layout")
		runGitCmd(t, dir, "tag", "v0.1.0")
		writeFixtureFile(t, dir, "b.txt", "2\n")
		runGitCmd(t, dir, "add", "b.txt")
		runGitCmd(t, dir, "commit", "-m", "chore: leaked sk-secret1234567890")

		events, err := extractGitLog(dir, 10)
		if err != nil {
			t.Fatalf("extractGitLog: %v", err)
		}
		if len(events) != 1 {
			t.Fatalf("got %d events, want 1", len(events))
		}
		ev := events[0]
		if ev.Source != "git-log" || strings.Join(ev.Tags, ",") != "bootstrap,git" {
			t.Fatalf("unexpected git event metadata: %+v", ev)
		}
		if len(ev.Content) > maxGitLogBytes {
			t.Fatalf("git content length %d exceeds %d", len(ev.Content), maxGitLogBytes)
		}
		if !strings.Contains(ev.Content, "v0.1.0") || !strings.Contains(ev.Content, "feat: initial layout") {
			t.Errorf("git content %q missing expected tag or commit", ev.Content)
		}
		if strings.Contains(ev.Content, "sk-secret1234567890") {
			t.Errorf("git content %q leaked secret commit subject", ev.Content)
		}

		zero, err := extractGitLog(dir, 0)
		if err != nil || len(zero) != 0 {
			t.Fatalf("maxCommits=0 returned events=%+v err=%v", zero, err)
		}
	})
}

func makeSampleRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitCmd(t, dir, "init")
	runGitCmd(t, dir, "remote", "add", "origin", "https://github.com/example/sample-repo.git")
	writeFixtureFile(t, dir, "go.mod", "module github.com/example/sample-repo\n\ngo 1.24\n")
	writeFixtureFile(t, dir, "README.md", "# Sample Repo\n\nDeterministic sample repository for bootstrap tests.\n")
	runGitCmd(t, dir, "add", "go.mod", "README.md")
	runGitCmd(t, dir, "commit", "-m", "feat: add go.mod and readme")
	return dir
}

func TestBootstrapIdempotentOnRerun(t *testing.T) {
	repoDir := makeSampleRepo(t)
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	idx, _, err := index.Open(dataDir)
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	defer idx.Close()

	fixedNow := func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }
	opts := Options{
		ProjectDir: repoDir,
		DataDir:    dataDir,
		MachineID:  "test-box",
		MaxCommits: DefaultMaxCommits,
		Now:        fixedNow,
	}

	first, err := Run(context.Background(), opts, store, idx)
	if err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if first.Proposed != 3 || first.Appended != 3 || first.Deduplicated != 0 {
		t.Fatalf("first report = %+v, want proposed=3 appended=3 dedup=0", first)
	}
	if first.TokenEstimate <= 0 || first.TokenEstimate > 1500 {
		t.Fatalf("unexpected token estimate: %d", first.TokenEstimate)
	}

	second, err := Run(context.Background(), opts, store, idx)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if second.Proposed != 3 || second.Appended != 0 || second.Deduplicated != 3 {
		t.Fatalf("second report = %+v, want proposed=3 appended=0 dedup=3", second)
	}

	hits, err := idx.Search(context.Background(), index.SearchRequest{Query: "sample-repo", RepoID: first.RepoID, Limit: 10})
	if err != nil {
		t.Fatalf("idx.Search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected FTS5 search hit after bootstrap")
	}
}

func TestBootstrapDryRunWritesNothing(t *testing.T) {
	repoDir := makeSampleRepo(t)
	dataDir := t.TempDir()

	report, err := Run(context.Background(), Options{
		ProjectDir: repoDir,
		DataDir:    dataDir,
		MachineID:  "test-box",
		MaxCommits: DefaultMaxCommits,
		DryRun:     true,
	}, nil, nil)
	if err != nil {
		t.Fatalf("dry-run Run: %v", err)
	}
	if !report.DryRun || report.Proposed != 3 || report.Appended != 0 {
		t.Fatalf("unexpected dry-run report: %+v", report)
	}
	projectDir := filepath.Join(dataDir, "projects", report.RepoID)
	if _, err := os.Stat(projectDir); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not create %s (err=%v)", projectDir, err)
	}
}

func TestSecretsNoFalsePositiveOnWords(t *testing.T) {
	for _, word := range []string{"disk-usage", "task-list", "flask-app", "mask-id", "desk-setup"} {
		if ContainsSecret(word) {
			t.Errorf("ContainsSecret(%q) = true, want false", word)
		}
	}
}

func TestSecretsDetectsModernTokens(t *testing.T) {
	samples := []string{
		"key=sk-1234567890abcdef",
		"github_pat_11ABCDEF123456",
		"ghu_1234567890",
		"ghs_1234567890",
		"ghr_1234567890",
		"glpat-abc123456789",
		"ASIAIOSFODNN7EXAMPLE",
		"xoxb-1234567890-abcdef",
		"AIzaSyDaGmWKa4JsXZ-HjGw7ISLn_3namBGqe",
		"secret=myval",
		"Authorization: Bearer eyJabc",
		"https://alice:s3cr3t@example.com/repo",
	}
	for _, s := range samples {
		if !ContainsSecret(s) {
			t.Errorf("ContainsSecret(%q) = false, want true", s)
		}
	}
}

func TestReadFileBoundedBlocksSensitiveSymlink(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("SECRET=topsecret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "README.md")
	if err := os.Symlink(envPath, linkPath); err != nil {
		t.Fatal(err)
	}
	data, ok, err := readFileBounded(linkPath, maxReadBytes)
	if err != nil || ok || len(data) != 0 {
		t.Fatalf("symlink to .env must be blocked: ok=%v len=%d err=%v", ok, len(data), err)
	}
}
