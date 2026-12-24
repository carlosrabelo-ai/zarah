package plugins

import (
	"fmt"
	"os"
	"path/filepath"
)

type antigravityManifest struct {
	Name             string   `json:"name"`
	DisplayName      string   `json:"displayName"`
	Description      string   `json:"description"`
	Version          string   `json:"version"`
	SuggestedPrompts []string `json:"suggestedPrompts"`
}

func antigravityRoot(scope Scope, homeDir, projectDir string) string {
	if scope == ScopeWorkspace {
		return filepath.Join(projectDir, ".agents", "plugins", "zarah")
	}
	return filepath.Join(homeDir, ".gemini", "config", "plugins", "zarah")
}

func writeAntigravityBundle(root, binPath, version string, dryRun bool) ([]FileChange, error) {
	if version == "" {
		version = "dev"
	}
	manifestBytes, err := encodeJSONObject(map[string]any{
		"name":        "zarah",
		"displayName": "zarah Memory",
		"description": "Persistent file-first Markdown memory with zero-LLM compaction, FTS5 search, and cross-project _global profiles.",
		"version":     version,
		"suggestedPrompts": []string{
			"Load the current project and global memory state before making changes",
			"Search project memory for past architecture decisions and dead ends",
			"Record the key decision we just made in zarah memory",
		},
	})
	if err != nil {
		return nil, err
	}
	mcpBytes, err := encodeJSONObject(map[string]any{
		"mcpServers": map[string]any{
			"zarah": map[string]any{
				"command": binPath,
				"args":    []string{"mcp"},
			},
		},
	})
	if err != nil {
		return nil, err
	}
	hooksBytes, err := encodeJSONObject(map[string]any{
		"zarah-memory": map[string]any{
			"SessionStart": []map[string]any{
				{
					"type":    "command",
					"command": binPath + " hook session-start --format antigravity",
					"timeout": 5,
				},
			},
			"Stop": []map[string]any{
				{
					"type":    "command",
					"command": binPath + " hook session-end --format antigravity",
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
		{"plugin.json", manifestBytes},
		{"mcp_config.json", mcpBytes},
		{"hooks.json", hooksBytes},
		{filepath.Join("rules", "AGENTS.md"), []byte(RenderPlainRule())},
		{filepath.Join("skills", "zarah-memory", "SKILL.md"), []byte(RenderSkillMarkdown())},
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

func installAntigravity(opts InstallOptions) (InstallReport, error) {
	root := antigravityRoot(opts.Scope, opts.HomeDir, opts.ProjectDir)
	changes, err := writeAntigravityBundle(root, opts.BinPath, opts.Version, opts.DryRun)
	if err != nil {
		return InstallReport{}, err
	}
	return InstallReport{Tool: ToolAntigravity, Scope: opts.Scope, Changes: changes}, nil
}

func uninstallAntigravity(opts InstallOptions) (InstallReport, error) {
	root := antigravityRoot(opts.Scope, opts.HomeDir, opts.ProjectDir)
	report := InstallReport{Tool: ToolAntigravity, Scope: opts.Scope}
	if !pathExists(root) {
		report.Changes = append(report.Changes, FileChange{Path: root, Action: "unchanged"})
		return report, nil
	}
	if !opts.DryRun {
		if err := os.RemoveAll(root); err != nil {
			return InstallReport{}, fmt.Errorf("remove antigravity plugin dir %s: %w", root, err)
		}
	}
	report.Changes = append(report.Changes, FileChange{Path: root, Action: "removed"})
	return report, nil
}

func antigravityInstalledPaths(scope Scope, homeDir, projectDir string) (bool, []string) {
	root := antigravityRoot(scope, homeDir, projectDir)
	manifest := filepath.Join(root, "plugin.json")
	if pathExists(manifest) {
		return true, []string{root}
	}
	return false, nil
}
