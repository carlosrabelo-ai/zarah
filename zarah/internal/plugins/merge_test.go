package plugins

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseToolScopeAndDetect(t *testing.T) {
	if len(AllTools()) != 6 {
		t.Fatalf("expected 6 tools, got %d", len(AllTools()))
	}
	for _, tool := range AllTools() {
		got, err := ParseTool(strings.ToUpper(string(tool)))
		if err != nil || got != tool {
			t.Fatalf("ParseTool(%s) = %q err=%v", tool, got, err)
		}
	}
	if got, err := ParseTool("command-code"); err != nil || got != ToolCommandCode {
		t.Fatalf("ParseTool(command-code) = %q err=%v", got, err)
	}
	if _, err := ParseTool("vscode"); err == nil {
		t.Fatalf("expected error for unknown tool")
	}
	if s, err := ParseScope(""); err != nil || s != ScopeUser {
		t.Fatalf("expected default ScopeUser, got %q err=%v", s, err)
	}
	if s, err := ParseScope("WORKSPACE"); err != nil || s != ScopeWorkspace {
		t.Fatalf("expected ScopeWorkspace, got %q err=%v", s, err)
	}
	if _, err := ParseScope("global"); err == nil {
		t.Fatalf("expected error for invalid scope")
	}

	bareBin, err := ResolveBinaryPath("zarah")
	if err != nil || bareBin != "zarah" {
		t.Fatalf("ResolveBinaryPath(zarah) = %q err=%v, want bare \"zarah\"", bareBin, err)
	}
	relBin, err := ResolveBinaryPath("./bin/zarah")
	if err != nil || !filepath.IsAbs(relBin) {
		t.Fatalf("ResolveBinaryPath(./bin/zarah) = %q err=%v, want abs path", relBin, err)
	}
	absBin, err := ResolveBinaryPath("/usr/local/bin/zarah")
	if err != nil || absBin != "/usr/local/bin/zarah" {
		t.Fatalf("ResolveBinaryPath(/usr/local/bin/zarah) = %q err=%v", absBin, err)
	}
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	tildeBin, err := ResolveBinaryPath("~/bin/zarah")
	wantTilde := filepath.Join(fakeHome, "bin", "zarah")
	if err != nil || tildeBin != wantTilde {
		t.Fatalf("ResolveBinaryPath(~/bin/zarah) = %q err=%v, want %q", tildeBin, err, wantTilde)
	}

	// Stub lookPath so DetectInstalled depends solely on fake home directory.
	origLookPath := lookPath
	lookPath = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { lookPath = origLookPath })

	home := t.TempDir()
	for _, tool := range AllTools() {
		if DetectInstalled(tool, home) {
			t.Fatalf("expected %s undetected in empty home", tool)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".commandcode"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range AllTools() {
		if !DetectInstalled(tool, home) {
			t.Fatalf("expected %s detected", tool)
		}
	}
}

func TestWriteManagedFileBackupAndDryRun(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config.json")

	// Dry-run on non-existent file creates nothing.
	changes, err := writeManagedFile(target, []byte(`{"v":1}`+"\n"), true, true)
	if err != nil || len(changes) != 1 || changes[0].Action != "created" {
		t.Fatalf("unexpected dry-run create changes: %+v err=%v", changes, err)
	}
	if pathExists(target) {
		t.Fatalf("dry-run must not create file")
	}

	// Real create.
	changes, err = writeManagedFile(target, []byte(`{"v":1}`+"\n"), false, true)
	if err != nil || len(changes) != 1 || changes[0].Action != "created" {
		t.Fatalf("unexpected create changes: %+v err=%v", changes, err)
	}

	// Identical content reports unchanged.
	changes, err = writeManagedFile(target, []byte(`{"v":1}`+"\n"), false, true)
	if err != nil || len(changes) != 1 || changes[0].Action != "unchanged" {
		t.Fatalf("unexpected unchanged changes: %+v err=%v", changes, err)
	}

	// First update creates .zarah.bak containing v1.
	changes, err = writeManagedFile(target, []byte(`{"v":2}`+"\n"), false, true)
	if err != nil || len(changes) != 2 || changes[0].Action != "backed_up" || changes[1].Action != "updated" {
		t.Fatalf("unexpected first update changes: %+v err=%v", changes, err)
	}
	// Second update must NOT overwrite .zarah.bak.
	changes, err = writeManagedFile(target, []byte(`{"v":3}`+"\n"), false, true)
	if err != nil || len(changes) != 1 || changes[0].Action != "updated" {
		t.Fatalf("unexpected second update changes: %+v err=%v", changes, err)
	}
	bakBytes, err := os.ReadFile(target + ".zarah.bak")
	if err != nil || string(bakBytes) != "{\"v\":1}\n" {
		t.Fatalf("backup overwritten or wrong: %q err=%v", string(bakBytes), err)
	}
}

func TestJSONMCPAndHooksMergeIdempotentAndUninstall(t *testing.T) {
	initial := []byte(`{"mcpServers":{"other":{"command":"other-mcp"}},"theme":"dark"}`)
	m1, err := mergeJSONMCPServer(initial, "/usr/local/bin/zarah")
	if err != nil {
		t.Fatal(err)
	}
	m2, err := mergeJSONMCPServer(m1, "/usr/local/bin/zarah")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(m1, m2) {
		t.Fatalf("mergeJSONMCPServer not idempotent:\n%s\n---\n%s", m1, m2)
	}
	if !strings.Contains(string(m1), `"other"`) || !strings.Contains(string(m1), `"theme": "dark"`) {
		t.Fatalf("sibling keys lost:\n%s", m1)
	}
	cleaned, changed, err := removeJSONMCPServer(m1)
	if err != nil || !changed {
		t.Fatalf("removeJSONMCPServer failed: changed=%v err=%v", changed, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(cleaned, &obj); err != nil {
		t.Fatal(err)
	}
	servers := obj["mcpServers"].(map[string]any)
	if _, hasZarah := servers["zarah"]; hasZarah || servers["other"] == nil {
		t.Fatalf("unexpected mcpServers after remove: %+v", servers)
	}

	// Hooks merge & uninstall preserving unrelated hook entries.
	hookInit := []byte(`{"hooks":{"SessionStart":[{"type":"command","command":"echo hi"}]}}`)
	entries := map[string][]any{
		"SessionStart": {map[string]any{"type": "command", "command": "/usr/local/bin/zarah hook session-start --format text", "timeout": 5}},
		"Stop":         {map[string]any{"type": "command", "command": "/usr/local/bin/zarah hook session-end --format text", "timeout": 5}},
	}
	h1, err := mergeJSONHooks(hookInit, entries, map[string]any{"version": 1})
	if err != nil {
		t.Fatal(err)
	}
	h2, err := mergeJSONHooks(h1, entries, map[string]any{"version": 1})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(h1, h2) {
		t.Fatalf("mergeJSONHooks not idempotent:\n%s\n---\n%s", h1, h2)
	}
	if !strings.Contains(string(h1), "echo hi") || !strings.Contains(string(h1), `"version": 1`) {
		t.Fatalf("unrelated hook or default lost:\n%s", h1)
	}
	hClean, changed, err := removeJSONHooks(h1)
	if err != nil || !changed {
		t.Fatalf("removeJSONHooks failed: changed=%v err=%v", changed, err)
	}
	if strings.Contains(string(hClean), "zarah hook") || !strings.Contains(string(hClean), "echo hi") {
		t.Fatalf("unexpected hooks after remove:\n%s", hClean)
	}
}

func TestManagedBlockTOMLAndMarkdown(t *testing.T) {
	// Empty insert.
	b1 := upsertManagedBlock("", TOMLBeginMarker, TOMLEndMarker, "[mcp_servers.zarah]\ncommand = \"zarah\"")
	if !strings.Contains(b1, TOMLBeginMarker) || !strings.Contains(b1, TOMLEndMarker) {
		t.Fatalf("missing markers:\n%s", b1)
	}
	// Idempotent replace preserving surrounding content.
	existing := "model = \"o3\"\n"
	b2 := upsertManagedBlock(existing, TOMLBeginMarker, TOMLEndMarker, "line1 = true")
	b3 := upsertManagedBlock(b2, TOMLBeginMarker, TOMLEndMarker, "line1 = true")
	if b2 != b3 {
		t.Fatalf("managed block upsert not idempotent:\n%s\n---\n%s", b2, b3)
	}
	cleaned, changed := removeManagedBlock(b3, TOMLBeginMarker, TOMLEndMarker)
	if !changed || cleaned != "model = \"o3\"\n" {
		t.Fatalf("unexpected removed content: changed=%v got=%q", changed, cleaned)
	}
	// Markdown markers.
	md := upsertManagedBlock("# My Rules\n", MDBeginMarker, MDEndMarker, "Use zarah.")
	mdClean, changed := removeManagedBlock(md, MDBeginMarker, MDEndMarker)
	if !changed || mdClean != "# My Rules\n" {
		t.Fatalf("unexpected markdown cleanup: changed=%v got=%q", changed, mdClean)
	}
}

func TestDiscoverBinaryCandidates(t *testing.T) {
	home := t.TempDir()
	localBinDir := filepath.Join(home, ".local", "bin")
	pathDir := t.TempDir()
	if err := os.MkdirAll(localBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	localBin := filepath.Join(localBinDir, "zarah")
	if err := os.WriteFile(localBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pathBin := filepath.Join(pathDir, "zarah")
	if err := os.WriteFile(pathBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Symlink to pathBin should deduplicate.
	linkPath := filepath.Join(t.TempDir(), "zarah-link")
	if err := os.Symlink(pathBin, linkPath); err != nil {
		t.Fatal(err)
	}

	origLookPath := lookPath
	lookPath = func(name string) (string, error) {
		if name == "zarah" {
			return linkPath, nil
		}
		return "", os.ErrNotExist
	}
	t.Cleanup(func() { lookPath = origLookPath })

	candidates := DiscoverBinaryCandidates(home)
	if len(candidates) < 2 {
		t.Fatalf("expected at least 2 candidates, got %v", candidates)
	}
	if candidates[0] != linkPath {
		t.Fatalf("expected PATH candidate first (%s), got %v", linkPath, candidates)
	}
	foundLocal := false
	seenPath := 0
	for _, c := range candidates {
		if c == localBin {
			foundLocal = true
		}
		if c == pathBin || c == linkPath {
			seenPath++
		}
	}
	if !foundLocal {
		t.Fatalf("expected ~/.local/bin/zarah in candidates: %v", candidates)
	}
	if seenPath != 1 {
		t.Fatalf("expected symlinked PATH binary deduplicated, got %d in %v", seenPath, candidates)
	}

	// Non-executable file must not be treated as executable.
	nonExec := filepath.Join(t.TempDir(), "zarah")
	if err := os.WriteFile(nonExec, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsExecutableFile(nonExec) {
		t.Fatalf("expected non-executable file rejected")
	}
	if !IsBareBinaryName("zarah") || IsBareBinaryName("./zarah") || IsBareBinaryName("/usr/bin/zarah") || IsBareBinaryName("~/zarah") {
		t.Fatalf("unexpected IsBareBinaryName results")
	}
}
