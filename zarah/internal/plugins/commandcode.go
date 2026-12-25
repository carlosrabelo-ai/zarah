package plugins

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
)

const (
	agentPluginsSchemaURL    = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
	agentPluginsMCPSchemaURL = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"
)

var semverPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

func commandCodePluginVersion(version string) string {
	v := strings.TrimSpace(version)
	v = strings.TrimPrefix(v, "v")
	if v == "" || v == "dev" {
		return "0.1.0-dev"
	}
	if semverPattern.MatchString(v) {
		return v
	}
	return "0.1.0-" + v
}

func commandCodeUserPaths(homeDir string) (pluginRoot, settingsPath string) {
	return filepath.Join(homeDir, ".commandcode", "plugins", "zarah"),
		filepath.Join(homeDir, ".commandcode", "settings.json")
}

func commandCodeWorkspacePaths(projectDir string) (mcpPath, settingsPath, skillDir string) {
	return filepath.Join(projectDir, ".mcp.json"),
		filepath.Join(projectDir, ".commandcode", "settings.json"),
		filepath.Join(projectDir, ".commandcode", "skills", "zarah-memory")
}

func commandCodeHookEntries(binPath string) map[string][]any {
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

// commandCodeMCPCommand returns a portable command token conforming to the
// Agent Plugins 1.0.0 mcp.schema.json (bare executable name resolved via PATH
// or plugin-relative "./..." path; never an absolute path).
func commandCodeMCPCommand(binPath string) string {
	trimmed := strings.TrimSpace(binPath)
	if strings.HasPrefix(trimmed, "./") || IsBareBinaryName(trimmed) {
		return trimmed
	}
	base := filepath.Base(trimmed)
	if base == "" || base == "." || base == "/" {
		return "zarah"
	}
	return base
}

func writeCommandCodePluginBundle(root, binPath, version string, dryRun bool) ([]FileChange, error) {
	manifestBytes, err := encodeJSONObject(map[string]any{
		"$schema":     agentPluginsSchemaURL,
		"name":        "zarah",
		"version":     commandCodePluginVersion(version),
		"description": "Persistent file-first Markdown memory with zero-LLM compaction, FTS5 search, and cross-project _global profiles.",
	})
	if err != nil {
		return nil, err
	}
	mcpBytes, err := encodeJSONObject(map[string]any{
		"$schema": agentPluginsMCPSchemaURL,
		"mcpServers": map[string]any{
			"zarah": map[string]any{
				"type":    "stdio",
				"command": commandCodeMCPCommand(binPath),
				"args":    []string{"mcp"},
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
		{"mcp.json", mcpBytes},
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

func installCommandCode(opts InstallOptions) (InstallReport, error) {
	var changes []FileChange
	var settingsPath string

	if opts.Scope == ScopeWorkspace {
		mcpPath, sPath, skillDir := commandCodeWorkspacePaths(opts.ProjectDir)
		settingsPath = sPath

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

		ch, err = writeManagedFile(filepath.Join(skillDir, "SKILL.md"), []byte(RenderSkillMarkdown()), opts.DryRun, false)
		if err != nil {
			return InstallReport{}, err
		}
		changes = append(changes, ch...)
	} else {
		pluginRoot, sPath := commandCodeUserPaths(opts.HomeDir)
		settingsPath = sPath

		ch, err := writeCommandCodePluginBundle(pluginRoot, opts.BinPath, opts.Version, opts.DryRun)
		if err != nil {
			return InstallReport{}, err
		}
		changes = append(changes, ch...)
	}

	settingsExisting, err := readOptionalFile(settingsPath)
	if err != nil {
		return InstallReport{}, err
	}
	settingsMerged, err := mergeJSONHooks(settingsExisting, commandCodeHookEntries(opts.BinPath), nil)
	if err != nil {
		return InstallReport{}, err
	}
	ch, err := writeManagedFile(settingsPath, settingsMerged, opts.DryRun, true)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch...)

	return InstallReport{Tool: ToolCommandCode, Scope: opts.Scope, Changes: changes}, nil
}

func uninstallCommandCode(opts InstallOptions) (InstallReport, error) {
	var changes []FileChange
	var settingsPath string

	if opts.Scope == ScopeWorkspace {
		mcpPath, sPath, skillDir := commandCodeWorkspacePaths(opts.ProjectDir)
		settingsPath = sPath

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

		if pathExists(skillDir) {
			if !opts.DryRun {
				if err := os.RemoveAll(skillDir); err != nil {
					return InstallReport{}, fmt.Errorf("remove commandcode skill dir %s: %w", skillDir, err)
				}
			}
			changes = append(changes, FileChange{Path: skillDir, Action: "removed"})
		}
	} else {
		pluginRoot, sPath := commandCodeUserPaths(opts.HomeDir)
		settingsPath = sPath

		if pathExists(pluginRoot) {
			if !opts.DryRun {
				if err := os.RemoveAll(pluginRoot); err != nil {
					return InstallReport{}, fmt.Errorf("remove commandcode plugin dir %s: %w", pluginRoot, err)
				}
			}
			changes = append(changes, FileChange{Path: pluginRoot, Action: "removed"})
		} else {
			changes = append(changes, FileChange{Path: pluginRoot, Action: "unchanged"})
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

	return InstallReport{Tool: ToolCommandCode, Scope: opts.Scope, Changes: changes}, nil
}

func commandCodeInstalledPaths(scope Scope, homeDir, projectDir string) (bool, []string) {
	var paths []string
	var settingsPath string

	if scope == ScopeWorkspace {
		mcpPath, sPath, skillDir := commandCodeWorkspacePaths(projectDir)
		settingsPath = sPath
		if raw, err := readOptionalFile(mcpPath); err == nil && bytes.Contains(raw, []byte(`"zarah"`)) {
			paths = append(paths, mcpPath)
		}
		if pathExists(filepath.Join(skillDir, "SKILL.md")) {
			paths = append(paths, skillDir)
		}
	} else {
		pluginRoot, sPath := commandCodeUserPaths(homeDir)
		settingsPath = sPath
		if pathExists(filepath.Join(pluginRoot, "plugin.json")) {
			paths = append(paths, pluginRoot)
		}
	}

	if raw, err := readOptionalFile(settingsPath); err == nil && containsZarahHook(raw) {
		paths = append(paths, settingsPath)
	}
	return len(paths) > 0, paths
}
