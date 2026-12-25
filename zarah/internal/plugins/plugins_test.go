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

func TestDryRunMakesNoFilesystemChanges(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	reports, err := InstallAll(InstallOptions{
		Scope:      ScopeUser,
		HomeDir:    home,
		ProjectDir: proj,
		BinPath:    "/usr/local/bin/zarah",
		Version:    "0.5.0",
		DryRun:     true,
	}, true)
	if err != nil {
		t.Fatalf("dry-run InstallAll failed: %v", err)
	}
	if len(reports) != 6 {
		t.Fatalf("expected 6 planned reports, got %d", len(reports))
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("dry-run created unexpected entries in home: %v", entries)
	}
}

func TestExportClaudeAndAntigravityBundles(t *testing.T) {
	bin := "/usr/local/bin/zarah"
	cases := []struct {
		tool  Tool
		files []string
	}{
		{
			tool: ToolAntigravity,
			files: []string{
				"plugin.json",
				"mcp_config.json",
				"hooks.json",
				filepath.Join("rules", "AGENTS.md"),
				filepath.Join("skills", "zarah-memory", "SKILL.md"),
			},
		},
		{
			tool: ToolClaude,
			files: []string{
				filepath.Join(".claude-plugin", "plugin.json"),
				".mcp.json",
				filepath.Join("hooks", "hooks.json"),
				filepath.Join("skills", "zarah-memory", "SKILL.md"),
			},
		},
		{
			tool: ToolGemini,
			files: []string{
				"gemini-extension.json",
				filepath.Join("hooks", "hooks.json"),
				"GEMINI.md",
			},
		},
		{
			tool:  ToolCodex,
			files: []string{"config.toml", "AGENTS.md"},
		},
		{
			tool:  ToolCursor,
			files: []string{"mcp.json", "hooks.json", filepath.Join("rules", "zarah-memory.mdc")},
		},
		{
			tool:  ToolCommandCode,
			files: []string{"plugin.json", "mcp.json", filepath.Join("skills", "zarah-memory", "SKILL.md")},
		},
	}

	for _, tc := range cases {
		t.Run(string(tc.tool), func(t *testing.T) {
			outDir := t.TempDir()
			rep, err := Export(tc.tool, outDir, bin, "1.0.0")
			if err != nil {
				t.Fatalf("Export(%s) failed: %v", tc.tool, err)
			}
			if rep.Tool != tc.tool {
				t.Fatalf("unexpected report tool: %s", rep.Tool)
			}
			for _, rel := range tc.files {
				if !pathExists(filepath.Join(outDir, rel)) {
					t.Fatalf("expected exported file %s missing for %s", rel, tc.tool)
				}
			}
		})
	}
}

func TestInstallAllRespectsDetectionAndForceAll(t *testing.T) {
	origLookPath := lookPath
	lookPath = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { lookPath = origLookPath })

	home := t.TempDir()
	proj := t.TempDir()
	// Only create .cursor so only cursor is detected.
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}

	reports, err := InstallAll(InstallOptions{
		Scope:      ScopeUser,
		HomeDir:    home,
		ProjectDir: proj,
		BinPath:    "/usr/local/bin/zarah",
		Version:    "0.5.0",
	}, false)
	if err != nil {
		t.Fatalf("InstallAll(forceAll=false) failed: %v", err)
	}
	if len(reports) != 1 || reports[0].Tool != ToolCursor {
		t.Fatalf("expected only cursor installed, got %+v", reports)
	}

	statuses, err := Status(ScopeUser, home, proj)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range statuses {
		wantInstalled := st.Tool == ToolCursor
		if st.Installed != wantInstalled {
			t.Fatalf("status[%s].Installed = %v, want %v", st.Tool, st.Installed, wantInstalled)
		}
	}

	// forceAll=true installs all 6 tools regardless of detection.
	allReports, err := InstallAll(InstallOptions{
		Scope:      ScopeUser,
		HomeDir:    home,
		ProjectDir: proj,
		BinPath:    "/usr/local/bin/zarah",
		Version:    "0.5.0",
	}, true)
	if err != nil || len(allReports) != 6 {
		t.Fatalf("InstallAll(forceAll=true): len=%d err=%v", len(allReports), err)
	}

	statuses, err = Status(ScopeUser, home, proj)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range statuses {
		if !st.Installed {
			t.Fatalf("expected %s installed after forceAll", st.Tool)
		}
	}

	// UninstallAll clears all 6 tools.
	if unReports, err := UninstallAll(InstallOptions{Scope: ScopeUser, HomeDir: home, ProjectDir: proj}); err != nil || len(unReports) != 6 {
		t.Fatalf("UninstallAll: len=%d err=%v", len(unReports), err)
	}
	statuses, err = Status(ScopeUser, home, proj)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range statuses {
		if st.Installed {
			t.Fatalf("expected %s uninstalled after UninstallAll", st.Tool)
		}
	}
}

func TestMergePreservesFileMode0600(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	cases := []struct {
		tool    Tool
		relPath string
		initial string
	}{
		{ToolClaude, ".claude.json", `{"other":true}` + "\n"},
		{ToolCodex, filepath.Join(".codex", "config.toml"), "model = \"o3\"\n"},
		{ToolCursor, filepath.Join(".cursor", "mcp.json"), `{"mcpServers":{}}` + "\n"},
		{ToolCommandCode, filepath.Join(".commandcode", "settings.json"), `{"theme":"dark"}` + "\n"},
	}

	for _, tc := range cases {
		t.Run(string(tc.tool), func(t *testing.T) {
			target := filepath.Join(home, tc.relPath)
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(tc.initial), 0o600); err != nil {
				t.Fatal(err)
			}
			opts := InstallOptions{
				Tool:       tc.tool,
				Scope:      ScopeUser,
				HomeDir:    home,
				ProjectDir: proj,
				BinPath:    "/usr/bin/zarah",
				Version:    "1.0.0",
			}
			if _, err := Install(opts); err != nil {
				t.Fatalf("Install(%s): %v", tc.tool, err)
			}
			info, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Fatalf("mode after Install = %o, want 0600", got)
			}
			if _, err := Uninstall(opts); err != nil {
				t.Fatalf("Uninstall(%s): %v", tc.tool, err)
			}
			info, err = os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Fatalf("mode after Uninstall = %o, want 0600", got)
			}
		})
	}
}

func TestHookCommandQuotesBinPathWithSpaces(t *testing.T) {
	bin := "/opt/my tools/zarah"
	want := "'/opt/my tools/zarah' hook session-start"
	cases := []struct {
		tool     Tool
		hookFile func(home string) string
	}{
		{ToolClaude, func(home string) string { return filepath.Join(home, ".claude", "settings.json") }},
		{ToolAntigravity, func(home string) string {
			return filepath.Join(home, ".gemini", "config", "plugins", "zarah", "hooks.json")
		}},
		{ToolGemini, func(home string) string {
			return filepath.Join(home, ".gemini", "extensions", "zarah", "hooks", "hooks.json")
		}},
		{ToolCursor, func(home string) string { return filepath.Join(home, ".cursor", "hooks.json") }},
		{ToolCommandCode, func(home string) string { return filepath.Join(home, ".commandcode", "settings.json") }},
	}

	for _, tc := range cases {
		t.Run(string(tc.tool), func(t *testing.T) {
			home := t.TempDir()
			proj := t.TempDir()
			opts := InstallOptions{
				Tool:       tc.tool,
				Scope:      ScopeUser,
				HomeDir:    home,
				ProjectDir: proj,
				BinPath:    bin,
				Version:    "1.0.0",
			}
			if _, err := Install(opts); err != nil {
				t.Fatalf("Install(%s): %v", tc.tool, err)
			}
			raw, err := os.ReadFile(tc.hookFile(home))
			if err != nil {
				t.Fatalf("read hooks file: %v", err)
			}
			if !strings.Contains(string(raw), want) {
				t.Fatalf("hook file missing quoted command %q:\n%s", want, string(raw))
			}

			// Reinstall must be idempotent (no duplicate entries).
			if _, err := Install(opts); err != nil {
				t.Fatalf("re-Install(%s): %v", tc.tool, err)
			}
			raw2, err := os.ReadFile(tc.hookFile(home))
			if err != nil {
				t.Fatalf("re-read hooks file: %v", err)
			}
			if strings.Count(string(raw2), want) != 1 {
				t.Fatalf("expected exactly 1 quoted session-start hook after reinstall:\n%s", string(raw2))
			}

			// Uninstall must detect and remove quoted hook entries cleanly.
			if _, err := Uninstall(opts); err != nil {
				t.Fatalf("Uninstall(%s): %v", tc.tool, err)
			}
			if after, err := os.ReadFile(tc.hookFile(home)); err == nil && strings.Contains(string(after), want) {
				t.Fatalf("Uninstall(%s) left quoted hook behind:\n%s", tc.tool, string(after))
			}
		})
	}
}

func TestCommandCodeInstallMergeExportAndUninstall(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	bin := "/usr/local/bin/zarah"

	// Pre-populate ~/.commandcode/config.json (must never be modified) and settings.json (must merge cleanly).
	ccDir := filepath.Join(home, ".commandcode")
	if err := os.MkdirAll(ccDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(ccDir, "config.json")
	cfgSentinel := []byte("{\"model\":\"taste-1\"}\n")
	if err := os.WriteFile(cfgPath, cfgSentinel, 0o600); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(ccDir, "settings.json")
	initialSettings := []byte(`{"disabledSkills":["other"],"hooks":{"PreToolUse":[{"matcher":"shell","hooks":[{"type":"command","command":"echo check"}]}]}}` + "\n")
	if err := os.WriteFile(settingsPath, initialSettings, 0o600); err != nil {
		t.Fatal(err)
	}

	opts := InstallOptions{
		Tool:       ToolCommandCode,
		Scope:      ScopeUser,
		HomeDir:    home,
		ProjectDir: proj,
		BinPath:    bin,
		Version:    "dev",
	}

	if _, err := Install(opts); err != nil {
		t.Fatalf("Install(commandcode user): %v", err)
	}

	pluginRoot := filepath.Join(ccDir, "plugins", "zarah")
	manifestRaw, err := os.ReadFile(filepath.Join(pluginRoot, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatal(err)
	}
	allowedKeys := map[string]bool{
		"$schema": true, "name": true, "version": true, "description": true,
	}
	if len(manifest) != len(allowedKeys) {
		t.Fatalf("unexpected plugin.json keys: %v", manifest)
	}
	for k := range manifest {
		if !allowedKeys[k] {
			t.Fatalf("unknown plugin.json key %q", k)
		}
	}
	if manifest["$schema"] != agentPluginsSchemaURL || manifest["version"] != "0.1.0-dev" {
		t.Fatalf("unexpected manifest metadata: %v", manifest)
	}
	if got := commandCodePluginVersion("0df42cb-dirty"); got != "0.1.0-0df42cb-dirty" {
		t.Fatalf("commandCodePluginVersion(0df42cb-dirty) = %q, want 0.1.0-0df42cb-dirty", got)
	}
	if got := commandCodePluginVersion("v1.2.3"); got != "1.2.3" {
		t.Fatalf("commandCodePluginVersion(v1.2.3) = %q, want 1.2.3", got)
	}

	mcpRaw, err := os.ReadFile(filepath.Join(pluginRoot, "mcp.json"))
	if err != nil || !strings.Contains(string(mcpRaw), `"mcpServers"`) || !strings.Contains(string(mcpRaw), `"zarah"`) {
		t.Fatalf("unexpected mcp.json: err=%v body=%s", err, string(mcpRaw))
	}
	if !strings.Contains(string(mcpRaw), agentPluginsMCPSchemaURL) || !strings.Contains(string(mcpRaw), `"type": "stdio"`) {
		t.Fatalf("mcp.json missing Agent Plugins 1.0.0 schema or stdio type:\n%s", string(mcpRaw))
	}
	if !strings.Contains(string(mcpRaw), `"command": "zarah"`) {
		t.Fatalf("commandcode plugin mcp.json must use bare \"zarah\" command:\n%s", string(mcpRaw))
	}
	if !pathExists(filepath.Join(pluginRoot, "skills", "zarah-memory", "SKILL.md")) {
		t.Fatalf("missing skills/zarah-memory/SKILL.md")
	}

	// Backup created once; sibling hook and disabledSkills preserved; config.json untouched.
	if !pathExists(settingsPath + ".zarah.bak") {
		t.Fatalf("expected settings.json.zarah.bak")
	}
	mergedSettings, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"disabledSkills"`, `"PreToolUse"`, `"SessionStart"`, `"Stop"`, "--format claude", `"timeout": 5`} {
		if !strings.Contains(string(mergedSettings), want) {
			t.Fatalf("settings.json missing %q:\n%s", want, string(mergedSettings))
		}
	}
	afterCfg, err := os.ReadFile(cfgPath)
	if err != nil || !bytes.Equal(afterCfg, cfgSentinel) {
		t.Fatalf("config.json was modified: %q err=%v", string(afterCfg), err)
	}

	// Second install is idempotent.
	rep2, err := Install(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range rep2.Changes {
		if ch.Action != "unchanged" {
			t.Fatalf("expected unchanged on reinstall, got %+v", ch)
		}
	}

	// Dry-run uninstall leaves files intact.
	dryUn := opts
	dryUn.DryRun = true
	if _, err := Uninstall(dryUn); err != nil {
		t.Fatal(err)
	}
	if !pathExists(pluginRoot) {
		t.Fatalf("dry-run uninstall removed plugin root")
	}

	// Real uninstall removes isolated bundle and zarah hooks while keeping sibling settings.
	if _, err := Uninstall(opts); err != nil {
		t.Fatal(err)
	}
	if pathExists(pluginRoot) {
		t.Fatalf("expected plugin root removed after uninstall")
	}
	afterSettings, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(afterSettings), "zarah hook") {
		t.Fatalf("uninstall left zarah hook in settings.json:\n%s", string(afterSettings))
	}
	if !strings.Contains(string(afterSettings), `"disabledSkills"`) || !strings.Contains(string(afterSettings), `"PreToolUse"`) {
		t.Fatalf("uninstall dropped sibling settings:\n%s", string(afterSettings))
	}

	// Workspace scope install + uninstall.
	wsOpts := opts
	wsOpts.Scope = ScopeWorkspace
	if _, err := Install(wsOpts); err != nil {
		t.Fatalf("Install(commandcode workspace): %v", err)
	}
	for _, p := range []string{
		filepath.Join(proj, ".mcp.json"),
		filepath.Join(proj, ".commandcode", "settings.json"),
		filepath.Join(proj, ".commandcode", "skills", "zarah-memory", "SKILL.md"),
	} {
		if !pathExists(p) {
			t.Fatalf("missing workspace file %s", p)
		}
	}
	if _, err := Uninstall(wsOpts); err != nil {
		t.Fatalf("Uninstall(commandcode workspace): %v", err)
	}
	if ok, _ := commandCodeInstalledPaths(ScopeWorkspace, home, proj); ok {
		t.Fatalf("expected workspace commandcode uninstalled")
	}
}

func TestAllPluginsAcceptBareAndAbsoluteBinPath(t *testing.T) {
	for _, bin := range []string{"zarah", "/custom/bin/zarah"} {
		t.Run("bin="+bin, func(t *testing.T) {
			home := t.TempDir()
			proj := t.TempDir()

			for _, tool := range AllTools() {
				if _, err := Install(InstallOptions{
					Tool:       tool,
					Scope:      ScopeUser,
					HomeDir:    home,
					ProjectDir: proj,
					BinPath:    bin,
					Version:    "1.0.0",
				}); err != nil {
					t.Fatalf("Install(%s, %s): %v", tool, bin, err)
				}
			}

			// Command Code user mcp.json always uses bare "zarah" per Agent Plugins 1.0.0.
			ccMCP, err := os.ReadFile(filepath.Join(home, ".commandcode", "plugins", "zarah", "mcp.json"))
			if err != nil || !strings.Contains(string(ccMCP), `"command": "zarah"`) {
				t.Fatalf("commandcode user mcp.json must use bare zarah: err=%v body=%s", err, string(ccMCP))
			}

			// Command Code workspace .mcp.json uses chosen bin.
			if _, err := Install(InstallOptions{
				Tool:       ToolCommandCode,
				Scope:      ScopeWorkspace,
				HomeDir:    home,
				ProjectDir: proj,
				BinPath:    bin,
				Version:    "1.0.0",
			}); err != nil {
				t.Fatalf("Install(commandcode workspace, %s): %v", bin, err)
			}

			// All other configs and hooks must use the exact chosen bin.
			wantFiles := []string{
				filepath.Join(home, ".commandcode", "settings.json"),
				filepath.Join(proj, ".mcp.json"),
				filepath.Join(home, ".gemini", "config", "plugins", "zarah", "mcp_config.json"),
				filepath.Join(home, ".gemini", "config", "plugins", "zarah", "hooks.json"),
				filepath.Join(home, ".claude.json"),
				filepath.Join(home, ".claude", "settings.json"),
				filepath.Join(home, ".gemini", "extensions", "zarah", "gemini-extension.json"),
				filepath.Join(home, ".gemini", "extensions", "zarah", "hooks", "hooks.json"),
				filepath.Join(home, ".codex", "config.toml"),
				filepath.Join(home, ".cursor", "mcp.json"),
				filepath.Join(home, ".cursor", "hooks.json"),
			}
			for _, f := range wantFiles {
				raw, err := os.ReadFile(f)
				if err != nil {
					t.Fatalf("read %s: %v", f, err)
				}
				if !strings.Contains(string(raw), bin) {
					t.Fatalf("%s missing expected bin %q:\n%s", f, bin, string(raw))
				}
			}
		})
	}
}
