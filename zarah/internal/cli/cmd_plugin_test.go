package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/plugins"
)

func TestPluginCommandsEndToEnd(t *testing.T) {
	tmpHome := t.TempDir()
	projDir := t.TempDir()
	exportDir := t.TempDir()
	t.Setenv("HOME", tmpHome)

	// Install antigravity with flags AFTER tool name.
	var out, errBuf bytes.Buffer
	rc := Run([]string{"plugin", "install", "antigravity", "--bin", "/usr/local/bin/zarah", "--json"}, strings.NewReader(""), &out, &errBuf, "0.5.0")
	if rc != 0 {
		t.Fatalf("install antigravity failed: code=%d err=%q", rc, errBuf.String())
	}
	manifestPath := filepath.Join(tmpHome, ".gemini", "config", "plugins", "zarah", "plugin.json")
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected plugin.json created at %s: %v", manifestPath, err)
	}

	// List reports antigravity as installed.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"plugin", "list", "--json"}, strings.NewReader(""), &out, &errBuf, "0.5.0")
	if rc != 0 {
		t.Fatalf("plugin list failed: code=%d err=%q", rc, errBuf.String())
	}
	var statuses []plugins.ToolStatus
	if err := json.Unmarshal(out.Bytes(), &statuses); err != nil {
		t.Fatalf("unmarshal status json: %v\n%s", err, out.String())
	}
	foundAG := false
	for _, st := range statuses {
		if st.Tool == plugins.ToolAntigravity {
			foundAG = true
			if !st.Installed {
				t.Fatalf("expected antigravity installed=true: %+v", st)
			}
		}
	}
	if !foundAG {
		t.Fatalf("antigravity missing from list: %+v", statuses)
	}

	// Install with flags BEFORE tool name + --dry-run leaves workspace empty.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"plugin", "install", "--scope", "workspace", "--project", projDir, "--bin", "/usr/local/bin/zarah", "--dry-run", "claude"}, strings.NewReader(""), &out, &errBuf, "0.5.0")
	if rc != 0 {
		t.Fatalf("dry-run workspace claude failed: code=%d err=%q", rc, errBuf.String())
	}
	entries, err := os.ReadDir(projDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("dry-run modified project dir: entries=%v err=%v", entries, err)
	}

	// Export claude bundle.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"plugin", "export", "--tool", "claude", "--out", exportDir, "--bin", "/usr/local/bin/zarah", "--json"}, strings.NewReader(""), &out, &errBuf, "0.5.0")
	if rc != 0 {
		t.Fatalf("plugin export failed: code=%d err=%q", rc, errBuf.String())
	}
	for _, rel := range []string{
		filepath.Join(".claude-plugin", "plugin.json"),
		".mcp.json",
		filepath.Join("hooks", "hooks.json"),
		filepath.Join("skills", "zarah-memory", "SKILL.md"),
	} {
		if _, err := os.Stat(filepath.Join(exportDir, rel)); err != nil {
			t.Fatalf("expected exported file %s missing: %v", rel, err)
		}
	}

	// Export commandcode Agent Plugin 1.0.0 bundle.
	ccExportDir := t.TempDir()
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"plugin", "export", "--tool", "commandcode", "--out", ccExportDir, "--bin", "/usr/local/bin/zarah", "--json"}, strings.NewReader(""), &out, &errBuf, "0.5.0")
	if rc != 0 {
		t.Fatalf("plugin export commandcode failed: code=%d err=%q", rc, errBuf.String())
	}
	for _, rel := range []string{
		"plugin.json",
		"mcp.json",
		filepath.Join("skills", "zarah-memory", "SKILL.md"),
	} {
		if _, err := os.Stat(filepath.Join(ccExportDir, rel)); err != nil {
			t.Fatalf("expected exported commandcode file %s missing: %v", rel, err)
		}
	}

	// Uninstall antigravity and confirm list reports installed=false.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"plugin", "uninstall", "antigravity", "--json"}, strings.NewReader(""), &out, &errBuf, "0.5.0")
	if rc != 0 {
		t.Fatalf("uninstall antigravity failed: code=%d err=%q", rc, errBuf.String())
	}
	if _, err := os.Stat(manifestPath); !os.IsNotExist(err) {
		t.Fatalf("expected plugin.json removed, stat err=%v", err)
	}
	out.Reset()
	rc = Run([]string{"plugin", "list", "--json"}, strings.NewReader(""), &out, &errBuf, "0.5.0")
	if rc != 0 {
		t.Fatal(rc)
	}
	if err := json.Unmarshal(out.Bytes(), &statuses); err != nil {
		t.Fatal(err)
	}
	for _, st := range statuses {
		if st.Tool == plugins.ToolAntigravity && st.Installed {
			t.Fatalf("expected antigravity installed=false after uninstall")
		}
	}
}

func TestPluginCommandValidation(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "missing subcommand", args: []string{"plugin"}},
		{name: "unknown subcommand", args: []string{"plugin", "bogus"}},
		{name: "install missing tool", args: []string{"plugin", "install"}},
		{name: "install unknown tool", args: []string{"plugin", "install", "vscode"}, wantErr: `zarah plugin: unknown tool "vscode" (expected antigravity, claude, gemini, codex, cursor, commandcode, or all)`},
		{name: "install invalid scope", args: []string{"plugin", "install", "antigravity", "--scope", "global"}, wantErr: `zarah plugin: invalid scope "global" (expected user or workspace)`},
		{name: "list invalid scope", args: []string{"plugin", "list", "--scope", "global"}, wantErr: `zarah plugin: invalid scope "global" (expected user or workspace)`},
		{name: "uninstall unknown tool", args: []string{"plugin", "uninstall", "vscode"}, wantErr: `zarah plugin: unknown tool "vscode"`},
		{name: "export missing tool", args: []string{"plugin", "export", "--out", "/tmp/out"}},
		{name: "export missing out", args: []string{"plugin", "export", "--tool", "claude"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			if rc := Run(tc.args, strings.NewReader(""), &out, &errBuf, "dev"); rc != 2 {
				t.Fatalf("code=%d, want 2 (out=%q err=%q)", rc, out.String(), errBuf.String())
			}
			if tc.wantErr != "" && !strings.Contains(errBuf.String(), tc.wantErr) {
				t.Fatalf("stderr = %q, want substring %q", errBuf.String(), tc.wantErr)
			}
		})
	}
}

func TestPluginInstallInteractiveBinaryPrompt(t *testing.T) {
	origInteractive := isInteractiveInput
	isInteractiveInput = func(io.Reader) bool { return true }
	t.Cleanup(func() { isInteractiveInput = origInteractive })

	t.Run("empty enter uses default detected candidate", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		localBin := filepath.Join(tmpHome, ".local", "bin", "zarah")
		if err := os.MkdirAll(filepath.Dir(localBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(localBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		var out, errBuf bytes.Buffer
		rc := Run([]string{"plugin", "install", "antigravity"}, strings.NewReader("\n"), &out, &errBuf, "0.5.0")
		if rc != 0 {
			t.Fatalf("install failed: code=%d err=%q", rc, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "Select zarah executable for plugin configuration:") {
			t.Fatalf("expected interactive prompt on stderr, got %q", errBuf.String())
		}
		wantDefault := plugins.DiscoverBinaryCandidates(tmpHome)[0]
		mcpRaw, err := os.ReadFile(filepath.Join(tmpHome, ".gemini", "config", "plugins", "zarah", "mcp_config.json"))
		if err != nil || !strings.Contains(string(mcpRaw), `"`+wantDefault+`"`) {
			t.Fatalf("expected default candidate %q in mcp_config.json, got err=%v body=%s", wantDefault, err, string(mcpRaw))
		}
	})

	t.Run("selecting PATH option writes bare zarah", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		cands := plugins.DiscoverBinaryCandidates(tmpHome)
		pathOption := fmt.Sprintf("%d\n", len(cands)+1)

		var out, errBuf bytes.Buffer
		rc := Run([]string{"plugin", "install", "antigravity"}, strings.NewReader(pathOption), &out, &errBuf, "0.5.0")
		if rc != 0 {
			t.Fatalf("install failed: code=%d err=%q", rc, errBuf.String())
		}
		mcpRaw, err := os.ReadFile(filepath.Join(tmpHome, ".gemini", "config", "plugins", "zarah", "mcp_config.json"))
		if err != nil || !strings.Contains(string(mcpRaw), `"command": "zarah"`) {
			t.Fatalf("expected bare zarah in mcp_config.json, got err=%v body=%s", err, string(mcpRaw))
		}
		hooksRaw, err := os.ReadFile(filepath.Join(tmpHome, ".gemini", "config", "plugins", "zarah", "hooks.json"))
		if err != nil || !strings.Contains(string(hooksRaw), `"zarah hook session-start`) {
			t.Fatalf("expected bare zarah in hooks.json, got err=%v body=%s", err, string(hooksRaw))
		}
	})

	t.Run("custom tilde path expands and warns when missing", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		wantPath := filepath.Join(tmpHome, "custom", "zarah")

		var out, errBuf bytes.Buffer
		rc := Run([]string{"plugin", "install", "antigravity"}, strings.NewReader("~/custom/zarah\n"), &out, &errBuf, "0.5.0")
		if rc != 0 {
			t.Fatalf("install failed: code=%d err=%q", rc, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "warning:") || !strings.Contains(errBuf.String(), wantPath) {
			t.Fatalf("expected warning for non-existent binary on stderr, got %q", errBuf.String())
		}
		mcpRaw, err := os.ReadFile(filepath.Join(tmpHome, ".gemini", "config", "plugins", "zarah", "mcp_config.json"))
		if err != nil || !strings.Contains(string(mcpRaw), `"`+wantPath+`"`) {
			t.Fatalf("expected expanded path %q in mcp_config.json, got err=%v body=%s", wantPath, err, string(mcpRaw))
		}
	})

	t.Run("yes, bin, and json flags skip prompt", func(t *testing.T) {
		cases := []struct {
			name string
			args []string
		}{
			{name: "yes flag", args: []string{"plugin", "install", "antigravity", "--yes"}},
			{name: "bin flag", args: []string{"plugin", "install", "antigravity", "--bin", "/opt/zarah"}},
			{name: "json flag", args: []string{"plugin", "install", "antigravity", "--json"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmpHome := t.TempDir()
				t.Setenv("HOME", tmpHome)
				var out, errBuf bytes.Buffer
				rc := Run(tc.args, strings.NewReader("invalid-input\n"), &out, &errBuf, "0.5.0")
				if rc != 0 {
					t.Fatalf("%s failed: code=%d err=%q", tc.name, rc, errBuf.String())
				}
				if strings.Contains(errBuf.String(), "Select zarah executable") {
					t.Fatalf("%s should have skipped prompt, stderr=%q", tc.name, errBuf.String())
				}
			})
		}
	})
}
