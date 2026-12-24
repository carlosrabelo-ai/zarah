package plugins

import (
	"fmt"
	"os"
	"path/filepath"
)

func geminiRoot(scope Scope, homeDir, projectDir string) string {
	if scope == ScopeWorkspace {
		return filepath.Join(projectDir, ".gemini", "extensions", "zarah")
	}
	return filepath.Join(homeDir, ".gemini", "extensions", "zarah")
}

func writeGeminiBundle(root, binPath, version string, dryRun bool) ([]FileChange, error) {
	if version == "" {
		version = "dev"
	}
	manifestBytes, err := encodeJSONObject(map[string]any{
		"name":        "zarah",
		"version":     version,
		"description": "Persistent file-first Markdown memory for coding agents.",
		"mcpServers": map[string]any{
			"zarah": map[string]any{
				"command": binPath,
				"args":    []string{"mcp"},
			},
		},
		"contextFileName": "GEMINI.md",
	})
	if err != nil {
		return nil, err
	}
	quotedBin := quoteHookBinPath(binPath)
	hooksBytes, err := encodeJSONObject(map[string]any{
		"hooks": map[string]any{
			"SessionStart": []map[string]any{
				{
					"type":    "command",
					"command": quotedBin + " hook session-start --format claude",
					"timeout": 5,
				},
			},
			"SessionEnd": []map[string]any{
				{
					"type":    "command",
					"command": quotedBin + " hook session-end --format claude",
					"timeout": 5,
				},
			},
		},
	})
	if err != nil {
		return nil, err
	}

	files := []struct {
		rel  string
		data []byte
	}{
		{"gemini-extension.json", manifestBytes},
		{filepath.Join("hooks", "hooks.json"), hooksBytes},
		{"GEMINI.md", []byte(RenderPlainRule())},
	}

	var changes []FileChange
	for _, f := range files {
		ch, err := writeManagedFile(filepath.Join(root, f.rel), f.data, dryRun, false)
		if err != nil {
			return nil, err
		}
		changes = append(changes, ch...)
	}
	return changes, nil
}

func installGemini(opts InstallOptions) (InstallReport, error) {
	root := geminiRoot(opts.Scope, opts.HomeDir, opts.ProjectDir)
	changes, err := writeGeminiBundle(root, opts.BinPath, opts.Version, opts.DryRun)
	if err != nil {
		return InstallReport{}, err
	}
	return InstallReport{Tool: ToolGemini, Scope: opts.Scope, Changes: changes}, nil
}

func uninstallGemini(opts InstallOptions) (InstallReport, error) {
	root := geminiRoot(opts.Scope, opts.HomeDir, opts.ProjectDir)
	report := InstallReport{Tool: ToolGemini, Scope: opts.Scope}
	if !pathExists(root) {
		report.Changes = append(report.Changes, FileChange{Path: root, Action: "unchanged"})
		return report, nil
	}
	if !opts.DryRun {
		if err := os.RemoveAll(root); err != nil {
			return InstallReport{}, fmt.Errorf("remove gemini extension dir %s: %w", root, err)
		}
	}
	report.Changes = append(report.Changes, FileChange{Path: root, Action: "removed"})
	return report, nil
}

func geminiInstalledPaths(scope Scope, homeDir, projectDir string) (bool, []string) {
	root := geminiRoot(scope, homeDir, projectDir)
	manifest := filepath.Join(root, "gemini-extension.json")
	if pathExists(manifest) {
		return true, []string{root}
	}
	return false, nil
}
