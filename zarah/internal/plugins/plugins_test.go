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

func TestClaudeMergeIdempotentBackupAndUninstall(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	bin := "/usr/local/bin/zarah"

	mcpPath := filepath.Join(home, ".claude.json")
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	origMCP := []byte(`{"mcpServers":{"sibling":{"command":"other-mcp"}},"userFlag":true}` + "\n")
	origSettings := []byte(`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo existing"}]}]},"model":"sonnet"}` + "\n")
	if err := os.WriteFile(mcpPath, origMCP, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, origSettings, 0o600); err != nil {
		t.Fatal(err)
	}

	opts := InstallOptions{Tool: ToolClaude, Scope: ScopeUser, HomeDir: home, ProjectDir: proj, BinPath: bin, Version: "0.5.0"}
	if _, err := installClaude(opts); err != nil {
		t.Fatal(err)
	}

	// Verify one-time backups preserve original contents.
	if bak, err := os.ReadFile(mcpPath + ".zarah.bak"); err != nil || !bytes.Equal(bak, origMCP) {
		t.Fatalf("unexpected mcp backup: %q err=%v", string(bak), err)
	}
	if bak, err := os.ReadFile(settingsPath + ".zarah.bak"); err != nil || !bytes.Equal(bak, origSettings) {
		t.Fatalf("unexpected settings backup: %q err=%v", string(bak), err)
	}

	// Second install produces zero duplicates and reports all unchanged.
	rep2, err := installClaude(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range rep2.Changes {
		if ch.Action != "unchanged" {
			t.Fatalf("expected unchanged on second claude install, got %+v", ch)
		}
	}

	// Sibling MCP server and unrelated hook survive.
	mcpAfter, _ := os.ReadFile(mcpPath)
	settingsAfter, _ := os.ReadFile(settingsPath)
	if !strings.Contains(string(mcpAfter), `"sibling"`) || !strings.Contains(string(mcpAfter), `"zarah"`) {
		t.Fatalf("unexpected merged claude mcp:\n%s", string(mcpAfter))
	}
	if !strings.Contains(string(settingsAfter), "echo existing") || !strings.Contains(string(settingsAfter), "--format claude") {
		t.Fatalf("unexpected merged claude settings:\n%s", string(settingsAfter))
	}
	if installed, _ := claudeInstalledPaths(ScopeUser, home, proj); !installed {
		t.Fatalf("expected claude detected as installed")
	}

	// Uninstall removes only zarah entries and skill dir.
	if _, err := uninstallClaude(opts); err != nil {
		t.Fatal(err)
	}
	mcpClean, _ := os.ReadFile(mcpPath)
	settingsClean, _ := os.ReadFile(settingsPath)
	if strings.Contains(string(mcpClean), `"zarah"`) || !strings.Contains(string(mcpClean), `"sibling"`) {
		t.Fatalf("unexpected claude mcp after uninstall:\n%s", string(mcpClean))
	}
	if strings.Contains(string(settingsClean), "zarah hook") || !strings.Contains(string(settingsClean), "echo existing") {
		t.Fatalf("unexpected claude settings after uninstall:\n%s", string(settingsClean))
	}
	if pathExists(filepath.Join(home, ".claude", "skills", "zarah-memory")) {
		t.Fatalf("expected claude skill dir removed")
	}
}

func TestCodexManagedBlockMergeIdempotentAndUninstall(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	bin := "/usr/local/bin/zarah"

	tomlPath := filepath.Join(home, ".codex", "config.toml")
	agentsPath := filepath.Join(home, ".codex", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(tomlPath), 0o755); err != nil {
		t.Fatal(err)
	}
	origTOML := "model = \"o3\"\n"
	origAgents := "# Existing Team Rules\n\nKeep tests fast.\n"
	if err := os.WriteFile(tomlPath, []byte(origTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentsPath, []byte(origAgents), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := InstallOptions{Tool: ToolCodex, Scope: ScopeUser, HomeDir: home, ProjectDir: proj, BinPath: bin}
	if _, err := installCodex(opts); err != nil {
		t.Fatal(err)
	}
	rep2, err := installCodex(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range rep2.Changes {
		if ch.Action != "unchanged" {
			t.Fatalf("expected unchanged on second codex install, got %+v", ch)
		}
	}
	if installed, _ := codexInstalledPaths(ScopeUser, home, proj); !installed {
		t.Fatalf("expected codex detected as installed")
	}

	if _, err := uninstallCodex(opts); err != nil {
		t.Fatal(err)
	}
	tomlClean, _ := os.ReadFile(tomlPath)
	agentsClean, _ := os.ReadFile(agentsPath)
	if string(tomlClean) != origTOML {
		t.Fatalf("codex config.toml after uninstall = %q, want %q", string(tomlClean), origTOML)
	}
	if string(agentsClean) != origAgents {
		t.Fatalf("codex AGENTS.md after uninstall = %q, want %q", string(agentsClean), origAgents)
	}

	// Workspace install into empty project deletes zarah-created files cleanly on uninstall.
	wsOpts := opts
	wsOpts.Scope = ScopeWorkspace
	if _, err := installCodex(wsOpts); err != nil {
		t.Fatal(err)
	}
	if _, err := uninstallCodex(wsOpts); err != nil {
		t.Fatal(err)
	}
	if pathExists(filepath.Join(proj, ".codex", "config.toml")) || pathExists(filepath.Join(proj, "AGENTS.md")) {
		t.Fatalf("expected zarah-only workspace codex files removed")
	}
}

func TestCursorMergeAndMDCInstallAndUninstall(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	bin := "/usr/local/bin/zarah"

	cursorDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(cursorDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mcpPath := filepath.Join(cursorDir, "mcp.json")
	hooksPath := filepath.Join(cursorDir, "hooks.json")
	if err := os.WriteFile(mcpPath, []byte(`{"mcpServers":{"other":{"command":"x"}}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooksPath, []byte(`{"version":1,"hooks":{"sessionStart":[{"command":"echo hi"}]}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := InstallOptions{Tool: ToolCursor, Scope: ScopeUser, HomeDir: home, ProjectDir: proj, BinPath: bin}
	if _, err := installCursor(opts); err != nil {
		t.Fatal(err)
	}
	rep2, err := installCursor(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range rep2.Changes {
		if ch.Action != "unchanged" {
			t.Fatalf("expected unchanged on second cursor install, got %+v", ch)
		}
	}

	mdcBytes, err := os.ReadFile(filepath.Join(cursorDir, "rules", "zarah-memory.mdc"))
	if err != nil || !strings.Contains(string(mdcBytes), "alwaysApply: true") {
		t.Fatalf("unexpected cursor MDC: err=%v content=%q", err, string(mdcBytes))
	}
	if installed, _ := cursorInstalledPaths(ScopeUser, home, proj); !installed {
		t.Fatalf("expected cursor detected as installed")
	}

	if _, err := uninstallCursor(opts); err != nil {
		t.Fatal(err)
	}
	mcpClean, _ := os.ReadFile(mcpPath)
	hooksClean, _ := os.ReadFile(hooksPath)
	if strings.Contains(string(mcpClean), `"zarah"`) || !strings.Contains(string(mcpClean), `"other"`) {
		t.Fatalf("unexpected cursor mcp after uninstall:\n%s", string(mcpClean))
	}
	if strings.Contains(string(hooksClean), "zarah hook") || !strings.Contains(string(hooksClean), "echo hi") || !strings.Contains(string(hooksClean), `"version": 1`) {
		t.Fatalf("unexpected cursor hooks after uninstall:\n%s", string(hooksClean))
	}
	if pathExists(filepath.Join(cursorDir, "rules", "zarah-memory.mdc")) {
		t.Fatalf("expected cursor MDC rule removed")
	}
}
