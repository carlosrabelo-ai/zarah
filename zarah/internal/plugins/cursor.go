package plugins

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
)

func cursorPaths(scope Scope, homeDir, projectDir string) (mcpPath, hooksPath, rulePath string) {
	base := filepath.Join(homeDir, ".cursor")
	if scope == ScopeWorkspace {
		base = filepath.Join(projectDir, ".cursor")
	}
	return filepath.Join(base, "mcp.json"),
		filepath.Join(base, "hooks.json"),
		filepath.Join(base, "rules", "zarah-memory.mdc")
}

func cursorHookEntries(binPath string) map[string][]any {
	quotedBin := quoteHookBinPath(binPath)
	return map[string][]any{
		"sessionStart": {
			map[string]any{
				"command": quotedBin + " hook session-start --format text",
				"timeout": 5,
			},
		},
		"stop": {
			map[string]any{
				"command": quotedBin + " hook session-end --format text",
				"timeout": 5,
			},
		},
	}
}

func installCursor(opts InstallOptions) (InstallReport, error) {
	mcpPath, hooksPath, rulePath := cursorPaths(opts.Scope, opts.HomeDir, opts.ProjectDir)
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

	hooksExisting, err := readOptionalFile(hooksPath)
	if err != nil {
		return InstallReport{}, err
	}
	hooksMerged, err := mergeJSONHooks(hooksExisting, cursorHookEntries(opts.BinPath), map[string]any{"version": 1})
	if err != nil {
		return InstallReport{}, err
	}
	ch, err = writeManagedFile(hooksPath, hooksMerged, opts.DryRun, true)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch...)

	ch, err = writeManagedFile(rulePath, []byte(RenderCursorMDC()), opts.DryRun, false)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch...)

	return InstallReport{Tool: ToolCursor, Scope: opts.Scope, Changes: changes}, nil
}

func uninstallCursor(opts InstallOptions) (InstallReport, error) {
	mcpPath, hooksPath, rulePath := cursorPaths(opts.Scope, opts.HomeDir, opts.ProjectDir)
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

	if raw, err := readOptionalFile(hooksPath); err != nil {
		return InstallReport{}, err
	} else if len(raw) > 0 {
		updated, changed, err := removeJSONHooks(raw)
		if err != nil {
			return InstallReport{}, err
		}
		if changed {
			if !opts.DryRun {
				if err := atomicfile.WritePreservingMode(hooksPath, updated, 0o644); err != nil {
					return InstallReport{}, err
				}
			}
			changes = append(changes, FileChange{Path: hooksPath, Action: "updated"})
		} else {
			changes = append(changes, FileChange{Path: hooksPath, Action: "unchanged"})
		}
	}

	if pathExists(rulePath) {
		if !opts.DryRun {
			if err := os.Remove(rulePath); err != nil {
				return InstallReport{}, fmt.Errorf("remove cursor rule %s: %w", rulePath, err)
			}
		}
		changes = append(changes, FileChange{Path: rulePath, Action: "removed"})
	}

	return InstallReport{Tool: ToolCursor, Scope: opts.Scope, Changes: changes}, nil
}

func exportCursor(outDir, binPath string, dryRun bool) ([]FileChange, error) {
	mcpBytes, err := mergeJSONMCPServer(nil, binPath)
	if err != nil {
		return nil, err
	}
	hooksBytes, err := mergeJSONHooks(nil, cursorHookEntries(binPath), map[string]any{"version": 1})
	if err != nil {
		return nil, err
	}

	files := []struct {
		rel  string
		data []byte
	}{
		{"mcp.json", mcpBytes},
		{"hooks.json", hooksBytes},
		{filepath.Join("rules", "zarah-memory.mdc"), []byte(RenderCursorMDC())},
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

func cursorInstalledPaths(scope Scope, homeDir, projectDir string) (bool, []string) {
	mcpPath, hooksPath, rulePath := cursorPaths(scope, homeDir, projectDir)
	var paths []string
	if raw, err := readOptionalFile(mcpPath); err == nil && bytes.Contains(raw, []byte(`"zarah"`)) {
		paths = append(paths, mcpPath)
	}
	if raw, err := readOptionalFile(hooksPath); err == nil && containsZarahHook(raw) {
		paths = append(paths, hooksPath)
	}
	if pathExists(rulePath) {
		paths = append(paths, rulePath)
	}
	return len(paths) > 0, paths
}
