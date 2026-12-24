package bootstrap

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
		runGitCmd(t, dir, "commit", "-m", "chore: leaked sk-secret123456")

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
		if strings.Contains(ev.Content, "sk-secret123456") {
			t.Errorf("git content %q leaked secret commit subject", ev.Content)
		}

		zero, err := extractGitLog(dir, 0)
		if err != nil || len(zero) != 0 {
			t.Fatalf("maxCommits=0 returned events=%+v err=%v", zero, err)
		}
	})
}
