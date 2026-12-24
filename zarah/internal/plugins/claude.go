package plugins

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
)

func claudePaths(scope Scope, homeDir, projectDir string) (mcpPath, settingsPath, skillDir string) {
	if scope == ScopeWorkspace {
		return filepath.Join(projectDir, ".mcp.json"),
			filepath.Join(projectDir, ".claude", "settings.json"),
			filepath.Join(projectDir, ".claude", "skills", "zarah-memory")
	}
	return filepath.Join(homeDir, ".claude.json"),
		filepath.Join(homeDir, ".claude", "settings.json"),
		filepath.Join(homeDir, ".claude", "skills", "zarah-memory")
}

func claudeHookEntries(binPath string) map[string][]any {
	quotedBin := quoteHookBinPath(binPath)
	return map[string][]any{
		"SessionStart": {
			map[string]any{
				"hooks": []map[string]any{
					{
						"type":    "command",
						"command": quotedBin + " hook session-start --format claude",
						"timeout": 5,
					},
				},
			},
		},
		"Stop": {
			map[string]any{
				"hooks": []map[string]any{
					{
						"type":    "command",
						"command": quotedBin + " hook session-end --format claude",
						"timeout": 5,
					},
				},
			},
		},
	}
}

func readOptionalFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return raw, nil
}

func installClaude(opts InstallOptions) (InstallReport, error) {
	mcpPath, settingsPath, skillDir := claudePaths(opts.Scope, opts.HomeDir, opts.ProjectDir)
	var changes []FileChange

	mcpExisting, err := readOptionalFile(mcpPath)
	if err != nil {
		return InstallReport{}, err
	}
	mcpMerged, err := mergeJSONMCPServer(mcpExisting, opts.BinPath)
	if err != nil {
		return InstallReport{}, err
	}
	ch, err := writeManagedFile(mcpPath, mcpMerged, opts.DryRun, true)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch...)

	settingsExisting, err := readOptionalFile(settingsPath)
	if err != nil {
		return InstallReport{}, err
	}
	settingsMerged, err := mergeJSONHooks(settingsExisting, claudeHookEntries(opts.BinPath), nil)
	if err != nil {
		return InstallReport{}, err
	}
	ch, err = writeManagedFile(settingsPath, settingsMerged, opts.DryRun, true)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch...)

	ch, err = writeManagedFile(filepath.Join(skillDir, "SKILL.md"), []byte(RenderSkillMarkdown()), opts.DryRun, false)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch...)

	return InstallReport{Tool: ToolClaude, Scope: opts.Scope, Changes: changes}, nil
}

func uninstallClaude(opts InstallOptions) (InstallReport, error) {
	mcpPath, settingsPath, skillDir := claudePaths(opts.Scope, opts.HomeDir, opts.ProjectDir)
	var changes []FileChange

	if raw, err := readOptionalFile(mcpPath); err != nil {
		return InstallReport{}, err
	} else if len(raw) > 0 {
		updated, changed, err := removeJSONMCPServer(raw)
		if err != nil {
			return InstallReport{}, err
		}
		if changed {
			if !opts.DryRun {
				if err := atomicfile.WritePreservingMode(mcpPath, updated, 0o644); err != nil {
					return InstallReport{}, err
				}
			}
			changes = append(changes, FileChange{Path: mcpPath, Action: "updated"})
		} else {
			changes = append(changes, FileChange{Path: mcpPath, Action: "unchanged"})
		}
	}

	if raw, err := readOptionalFile(settingsPath); err != nil {
		return InstallReport{}, err
	} else if len(raw) > 0 {
		updated, changed, err := removeJSONHooks(raw)
		if err != nil {
			return InstallReport{}, err
		}
		if changed {
			if !opts.DryRun {
				if err := atomicfile.WritePreservingMode(settingsPath, updated, 0o644); err != nil {
					return InstallReport{}, err
				}
			}
			changes = append(changes, FileChange{Path: settingsPath, Action: "updated"})
		} else {
			changes = append(changes, FileChange{Path: settingsPath, Action: "unchanged"})
		}
	}

	if pathExists(skillDir) {
		if !opts.DryRun {
			if err := os.RemoveAll(skillDir); err != nil {
				return InstallReport{}, fmt.Errorf("remove claude skill dir %s: %w", skillDir, err)
			}
		}
		changes = append(changes, FileChange{Path: skillDir, Action: "removed"})
	}

	return InstallReport{Tool: ToolClaude, Scope: opts.Scope, Changes: changes}, nil
}

func exportClaude(outDir, binPath, version string, dryRun bool) ([]FileChange, error) {
	if version == "" {
		version = "dev"
	}
	manifestBytes, err := encodeJSONObject(map[string]any{
		"name":        "zarah",
		"version":     version,
		"description": "Persistent file-first Markdown memory with zero-LLM compaction and FTS5 search.",
	})
	if err != nil {
		return nil, err
	}
	mcpBytes, err := mergeJSONMCPServer(nil, binPath)
	if err != nil {
		return nil, err
	}
	hooksBytes, err := mergeJSONHooks(nil, claudeHookEntries(binPath), nil)
	if err != nil {
		return nil, err
	}

	files := []struct {
		rel  string
		data []byte
	}{
		{filepath.Join(".claude-plugin", "plugin.json"), manifestBytes},
		{".mcp.json", mcpBytes},
		{filepath.Join("hooks", "hooks.json"), hooksBytes},
		{filepath.Join("skills", "zarah-memory", "SKILL.md"), []byte(RenderSkillMarkdown())},
	}

	var changes []FileChange
	for _, f := range files {
		ch, err := writeManagedFile(filepath.Join(outDir, f.rel), f.data, dryRun, false)
		if err != nil {
			return nil, err
		}
		changes = append(changes, ch...)
	}
	return changes, nil
}

func claudeInstalledPaths(scope Scope, homeDir, projectDir string) (bool, []string) {
	mcpPath, settingsPath, skillDir := claudePaths(scope, homeDir, projectDir)
	var paths []string
	if raw, err := readOptionalFile(mcpPath); err == nil && bytes.Contains(raw, []byte(`"zarah"`)) {
		paths = append(paths, mcpPath)
	}
	if raw, err := readOptionalFile(settingsPath); err == nil && containsZarahHook(raw) {
		paths = append(paths, settingsPath)
	}
	if pathExists(filepath.Join(skillDir, "SKILL.md")) {
		paths = append(paths, skillDir)
	}
	return len(paths) > 0, paths
}
