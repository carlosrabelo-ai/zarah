package plugins

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAntigravityInstallAndUninstallIsolated(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	bin := "/usr/local/bin/zarah"

	// Pre-populate ~/.gemini/config/config.json with sentinel bytes.
	cfgDir := filepath.Join(home, ".gemini", "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.json")
	sentinel := []byte("{\"userSetting\":\"must-not-change\"}\n")
	if err := os.WriteFile(cfgPath, sentinel, 0o600); err != nil {
		t.Fatal(err)
	}

	opts := InstallOptions{
		Tool:       ToolAntigravity,
		Scope:      ScopeUser,
		HomeDir:    home,
		ProjectDir: proj,
		BinPath:    bin,
		Version:    "0.5.0",
	}

	rep1, err := installAntigravity(opts)
	if err != nil {
		t.Fatalf("installAntigravity failed: %v", err)
	}
	if len(rep1.Changes) != 5 {
		t.Fatalf("expected 5 file changes, got %+v", rep1.Changes)
	}

	root := filepath.Join(home, ".gemini", "config", "plugins", "zarah")
	installed, paths := antigravityInstalledPaths(ScopeUser, home, proj)
	if !installed || len(paths) != 1 || paths[0] != root {
		t.Fatalf("unexpected installed paths: ok=%v paths=%v", installed, paths)
	}

	// Verify plugin.json contains ONLY the 5 documented top-level keys.
	manifestRaw, err := os.ReadFile(filepath.Join(root, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatal(err)
	}
	allowedKeys := map[string]bool{
		"name": true, "displayName": true, "description": true, "version": true, "suggestedPrompts": true,
	}
	if len(manifest) != len(allowedKeys) {
		t.Fatalf("unexpected plugin.json keys: %v", manifest)
	}
	for k := range manifest {
		if !allowedKeys[k] {
			t.Fatalf("unknown top-level plugin.json key %q", k)
		}
	}

	// Verify hooks.json uses --format antigravity and timeout 5.
	hooksRaw, err := os.ReadFile(filepath.Join(root, "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hooksRaw), "--format antigravity") || !strings.Contains(string(hooksRaw), `"timeout": 5`) {
		t.Fatalf("unexpected hooks.json:\n%s", string(hooksRaw))
	}

	// Verify rules/AGENTS.md has no YAML frontmatter and SKILL.md exists.
	rulesRaw, err := os.ReadFile(filepath.Join(root, "rules", "AGENTS.md"))
	if err != nil || strings.HasPrefix(string(rulesRaw), "---") {
		t.Fatalf("unexpected rules/AGENTS.md: err=%v content=%q", err, string(rulesRaw))
	}
	if !pathExists(filepath.Join(root, "skills", "zarah-memory", "SKILL.md")) {
		t.Fatalf("expected skills/zarah-memory/SKILL.md")
	}

	// Second install is idempotent (all unchanged).
	rep2, err := installAntigravity(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range rep2.Changes {
		if ch.Action != "unchanged" {
			t.Fatalf("expected unchanged on second install, got %+v", ch)
		}
	}

	// Verify config.json is completely untouched.
	afterCfg, err := os.ReadFile(cfgPath)
	if err != nil || !bytes.Equal(afterCfg, sentinel) {
		t.Fatalf("config.json was modified: %q err=%v", string(afterCfg), err)
	}

	// Workspace scope writes under <project>/.agents/plugins/zarah/.
	wsOpts := opts
	wsOpts.Scope = ScopeWorkspace
	if _, err := installAntigravity(wsOpts); err != nil {
		t.Fatal(err)
	}
	if !pathExists(filepath.Join(proj, ".agents", "plugins", "zarah", "plugin.json")) {
		t.Fatalf("expected workspace antigravity plugin.json")
	}

	// Uninstall removes isolated zarah/ dir and leaves config.json intact.
	unRep, err := uninstallAntigravity(opts)
	if err != nil || len(unRep.Changes) != 1 || unRep.Changes[0].Action != "removed" {
		t.Fatalf("unexpected uninstall report: %+v err=%v", unRep, err)
	}
	if pathExists(root) {
		t.Fatalf("expected plugin dir removed: %s", root)
	}
	afterCfg, err = os.ReadFile(cfgPath)
	if err != nil || !bytes.Equal(afterCfg, sentinel) {
		t.Fatalf("config.json modified on uninstall: %q err=%v", string(afterCfg), err)
	}
}

func TestGeminiExtensionInstallAndUninstall(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	bin := "/usr/local/bin/zarah"

	opts := InstallOptions{
		Tool:       ToolGemini,
		Scope:      ScopeUser,
		HomeDir:    home,
		ProjectDir: proj,
		BinPath:    bin,
		Version:    "0.5.0",
	}

	// Dry-run makes no disk changes.
	dryOpts := opts
	dryOpts.DryRun = true
	dryRep, err := installGemini(dryOpts)
	if err != nil || len(dryRep.Changes) != 3 {
		t.Fatalf("unexpected dry-run report: %+v err=%v", dryRep, err)
	}
	root := filepath.Join(home, ".gemini", "extensions", "zarah")
	if pathExists(root) {
		t.Fatalf("dry-run must not create gemini extension dir")
	}

	// Real install.
	if _, err := installGemini(opts); err != nil {
		t.Fatal(err)
	}
	installed, paths := geminiInstalledPaths(ScopeUser, home, proj)
	if !installed || len(paths) != 1 || paths[0] != root {
		t.Fatalf("unexpected gemini installed paths: ok=%v paths=%v", installed, paths)
	}
	manifestRaw, err := os.ReadFile(filepath.Join(root, "gemini-extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifestRaw), `"contextFileName": "GEMINI.md"`) {
		t.Fatalf("unexpected gemini-extension.json:\n%s", string(manifestRaw))
	}
	hooksRaw, err := os.ReadFile(filepath.Join(root, "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hooksRaw), "SessionStart") || !strings.Contains(string(hooksRaw), "SessionEnd") || !strings.Contains(string(hooksRaw), "--format claude") {
		t.Fatalf("unexpected gemini hooks/hooks.json:\n%s", string(hooksRaw))
	}
	if !pathExists(filepath.Join(root, "GEMINI.md")) {
		t.Fatalf("expected GEMINI.md")
	}

	// Double install is idempotent.
	rep2, err := installGemini(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range rep2.Changes {
		if ch.Action != "unchanged" {
			t.Fatalf("expected unchanged on second gemini install, got %+v", ch)
		}
	}

	// Uninstall removes isolated extension dir.
	unRep, err := uninstallGemini(opts)
	if err != nil || len(unRep.Changes) != 1 || unRep.Changes[0].Action != "removed" {
		t.Fatalf("unexpected gemini uninstall report: %+v err=%v", unRep, err)
	}
	if pathExists(root) {
		t.Fatalf("expected gemini extension dir removed: %s", root)
	}
}
