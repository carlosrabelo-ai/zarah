package bootstrap

import (
	"os"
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
