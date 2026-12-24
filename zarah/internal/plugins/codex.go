package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
)

func codexPaths(scope Scope, homeDir, projectDir string) (tomlPath, agentsPath string) {
	if scope == ScopeWorkspace {
		return filepath.Join(projectDir, ".codex", "config.toml"),
			filepath.Join(projectDir, "AGENTS.md")
	}
	return filepath.Join(homeDir, ".codex", "config.toml"),
		filepath.Join(homeDir, ".codex", "AGENTS.md")
}

func installCodex(opts InstallOptions) (InstallReport, error) {
	tomlPath, agentsPath := codexPaths(opts.Scope, opts.HomeDir, opts.ProjectDir)
	var changes []FileChange

	tomlExisting, err := readOptionalFile(tomlPath)
	if err != nil {
		return InstallReport{}, err
	}
	tomlMerged := upsertManagedBlock(string(tomlExisting), TOMLBeginMarker, TOMLEndMarker, RenderCodexTOMLBlock(opts.BinPath))
	ch, err := writeManagedFile(tomlPath, []byte(tomlMerged), opts.DryRun, true)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch...)

	agentsExisting, err := readOptionalFile(agentsPath)
	if err != nil {
		return InstallReport{}, err
	}
	agentsMerged := upsertManagedBlock(string(agentsExisting), MDBeginMarker, MDEndMarker, RenderPlainRule())
	ch, err = writeManagedFile(agentsPath, []byte(agentsMerged), opts.DryRun, true)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch...)

	return InstallReport{Tool: ToolCodex, Scope: opts.Scope, Changes: changes}, nil
}

func uninstallManagedBlockFile(path, beginMarker, endMarker string, dryRun bool) (FileChange, error) {
	raw, err := readOptionalFile(path)
	if err != nil {
		return FileChange{}, err
	}
	if len(raw) == 0 {
		return FileChange{Path: path, Action: "unchanged"}, nil
	}
	updated, changed := removeManagedBlock(string(raw), beginMarker, endMarker)
	if !changed {
		return FileChange{Path: path, Action: "unchanged"}, nil
	}
	if strings.TrimSpace(updated) == "" && !pathExists(path+".zarah.bak") {
		if !dryRun {
			if err := os.Remove(path); err != nil {
				return FileChange{}, fmt.Errorf("remove %s: %w", path, err)
			}
		}
		return FileChange{Path: path, Action: "removed"}, nil
	}
	if !dryRun {
		if err := atomicfile.WritePreservingMode(path, []byte(updated), 0o644); err != nil {
			return FileChange{}, err
		}
	}
	return FileChange{Path: path, Action: "updated"}, nil
}

func uninstallCodex(opts InstallOptions) (InstallReport, error) {
	tomlPath, agentsPath := codexPaths(opts.Scope, opts.HomeDir, opts.ProjectDir)
	var changes []FileChange

	ch, err := uninstallManagedBlockFile(tomlPath, TOMLBeginMarker, TOMLEndMarker, opts.DryRun)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch)

	ch, err = uninstallManagedBlockFile(agentsPath, MDBeginMarker, MDEndMarker, opts.DryRun)
	if err != nil {
		return InstallReport{}, err
	}
	changes = append(changes, ch)

	return InstallReport{Tool: ToolCodex, Scope: opts.Scope, Changes: changes}, nil
}

func exportCodex(outDir, binPath string, dryRun bool) ([]FileChange, error) {
	tomlBody := upsertManagedBlock("", TOMLBeginMarker, TOMLEndMarker, RenderCodexTOMLBlock(binPath))
	agentsBody := upsertManagedBlock("", MDBeginMarker, MDEndMarker, RenderPlainRule())

	var changes []FileChange
	ch, err := writeManagedFile(filepath.Join(outDir, "config.toml"), []byte(tomlBody), dryRun, false)
	if err != nil {
		return nil, err
	}
	changes = append(changes, ch...)
	ch, err = writeManagedFile(filepath.Join(outDir, "AGENTS.md"), []byte(agentsBody), dryRun, false)
	if err != nil {
		return nil, err
	}
	changes = append(changes, ch...)
	return changes, nil
}

func codexInstalledPaths(scope Scope, homeDir, projectDir string) (bool, []string) {
	tomlPath, agentsPath := codexPaths(scope, homeDir, projectDir)
	var paths []string
	if raw, err := readOptionalFile(tomlPath); err == nil && strings.Contains(string(raw), TOMLBeginMarker) {
		paths = append(paths, tomlPath)
	}
	if raw, err := readOptionalFile(agentsPath); err == nil && strings.Contains(string(raw), MDBeginMarker) {
		paths = append(paths, agentsPath)
	}
	return len(paths) > 0, paths
}
