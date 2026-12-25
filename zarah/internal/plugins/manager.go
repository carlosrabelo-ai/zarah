package plugins

import (
	"fmt"
	"os"
	"strings"
)

func resolveDirs(scope Scope, homeDir, projectDir string) (Scope, string, string, error) {
	parsedScope, err := ParseScope(string(scope))
	if err != nil {
		return "", "", "", err
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir, err = os.UserHomeDir()
		if err != nil {
			return "", "", "", fmt.Errorf("resolve home directory: %w", err)
		}
	}
	if parsedScope == ScopeWorkspace && strings.TrimSpace(projectDir) == "" {
		projectDir, err = os.Getwd()
		if err != nil {
			return "", "", "", fmt.Errorf("resolve working directory: %w", err)
		}
	}
	return parsedScope, homeDir, projectDir, nil
}

func installedPathsFor(tool Tool, scope Scope, homeDir, projectDir string) (bool, []string) {
	switch tool {
	case ToolAntigravity:
		return antigravityInstalledPaths(scope, homeDir, projectDir)
	case ToolClaude:
		return claudeInstalledPaths(scope, homeDir, projectDir)
	case ToolGemini:
		return geminiInstalledPaths(scope, homeDir, projectDir)
	case ToolCodex:
		return codexInstalledPaths(scope, homeDir, projectDir)
	case ToolCursor:
		return cursorInstalledPaths(scope, homeDir, projectDir)
	case ToolCommandCode:
		return commandCodeInstalledPaths(scope, homeDir, projectDir)
	default:
		return false, nil
	}
}

// Status reports detection and installation status for all supported tools.
func Status(scope Scope, homeDir, projectDir string) ([]ToolStatus, error) {
	parsedScope, home, proj, err := resolveDirs(scope, homeDir, projectDir)
	if err != nil {
		return nil, err
	}

	tools := AllTools()
	out := make([]ToolStatus, 0, len(tools))
	for _, tool := range tools {
		installed, paths := installedPathsFor(tool, parsedScope, home, proj)
		out = append(out, ToolStatus{
			Tool:      tool,
			Detected:  DetectInstalled(tool, home),
			Installed: installed,
			Paths:     paths,
		})
	}
	return out, nil
}

func prepareInstallOptions(opts InstallOptions) (InstallOptions, error) {
	scope, home, proj, err := resolveDirs(opts.Scope, opts.HomeDir, opts.ProjectDir)
	if err != nil {
		return InstallOptions{}, err
	}
	binPath, err := ResolveBinaryPath(opts.BinPath)
	if err != nil {
		return InstallOptions{}, err
	}
	opts.Scope = scope
	opts.HomeDir = home
	opts.ProjectDir = proj
	opts.BinPath = binPath
	if opts.Version == "" {
		opts.Version = "dev"
	}
	return opts, nil
}

// Install installs or updates the zarah bundle for a single tool.
func Install(opts InstallOptions) (InstallReport, error) {
	tool, err := ParseTool(string(opts.Tool))
	if err != nil {
		return InstallReport{}, err
	}
	opts, err = prepareInstallOptions(opts)
	if err != nil {
		return InstallReport{}, err
	}
	opts.Tool = tool

	switch tool {
	case ToolAntigravity:
		return installAntigravity(opts)
	case ToolClaude:
		return installClaude(opts)
	case ToolGemini:
		return installGemini(opts)
	case ToolCodex:
		return installCodex(opts)
	case ToolCursor:
		return installCursor(opts)
	case ToolCommandCode:
		return installCommandCode(opts)
	default:
		return InstallReport{}, fmt.Errorf("unsupported tool %q", tool)
	}
}

// InstallAll installs for every detected tool, or all 6 tools when forceAll is true.
func InstallAll(opts InstallOptions, forceAll bool) ([]InstallReport, error) {
	base, err := prepareInstallOptions(opts)
	if err != nil {
		return nil, err
	}
	reports := make([]InstallReport, 0)
	for _, tool := range AllTools() {
		if !forceAll && !DetectInstalled(tool, base.HomeDir) {
			continue
		}
		perTool := base
		perTool.Tool = tool
		rep, err := Install(perTool)
		if err != nil {
			return nil, err
		}
		reports = append(reports, rep)
	}
	return reports, nil
}

// Uninstall removes zarah-owned files and entries for a single tool.
func Uninstall(opts InstallOptions) (InstallReport, error) {
	tool, err := ParseTool(string(opts.Tool))
	if err != nil {
		return InstallReport{}, err
	}
	scope, home, proj, err := resolveDirs(opts.Scope, opts.HomeDir, opts.ProjectDir)
	if err != nil {
		return InstallReport{}, err
	}
	opts.Tool = tool
	opts.Scope = scope
	opts.HomeDir = home
	opts.ProjectDir = proj

	switch tool {
	case ToolAntigravity:
		return uninstallAntigravity(opts)
	case ToolClaude:
		return uninstallClaude(opts)
	case ToolGemini:
		return uninstallGemini(opts)
	case ToolCodex:
		return uninstallCodex(opts)
	case ToolCursor:
		return uninstallCursor(opts)
	case ToolCommandCode:
		return uninstallCommandCode(opts)
	default:
		return InstallReport{}, fmt.Errorf("unsupported tool %q", tool)
	}
}

// UninstallAll removes zarah-owned installations for every tool currently installed.
func UninstallAll(opts InstallOptions) ([]InstallReport, error) {
	scope, home, proj, err := resolveDirs(opts.Scope, opts.HomeDir, opts.ProjectDir)
	if err != nil {
		return nil, err
	}
	reports := make([]InstallReport, 0)
	for _, tool := range AllTools() {
		installed, _ := installedPathsFor(tool, scope, home, proj)
		if !installed {
			continue
		}
		perTool := opts
		perTool.Tool = tool
		perTool.Scope = scope
		perTool.HomeDir = home
		perTool.ProjectDir = proj
		rep, err := Uninstall(perTool)
		if err != nil {
			return nil, err
		}
		reports = append(reports, rep)
	}
	return reports, nil
}

// Export writes a self-contained plugin/extension bundle for tool into outDir.
func Export(tool Tool, outDir, binPath, version string) (InstallReport, error) {
	parsedTool, err := ParseTool(string(tool))
	if err != nil {
		return InstallReport{}, err
	}
	if strings.TrimSpace(outDir) == "" {
		return InstallReport{}, fmt.Errorf("output directory is required")
	}
	resolvedBin, err := ResolveBinaryPath(binPath)
	if err != nil {
		return InstallReport{}, err
	}
	if version == "" {
		version = "dev"
	}

	var changes []FileChange
	switch parsedTool {
	case ToolAntigravity:
		changes, err = writeAntigravityBundle(outDir, resolvedBin, version, false)
	case ToolClaude:
		changes, err = exportClaude(outDir, resolvedBin, version, false)
	case ToolGemini:
		changes, err = writeGeminiBundle(outDir, resolvedBin, version, false)
	case ToolCodex:
		changes, err = exportCodex(outDir, resolvedBin, false)
	case ToolCursor:
		changes, err = exportCursor(outDir, resolvedBin, false)
	case ToolCommandCode:
		changes, err = writeCommandCodePluginBundle(outDir, resolvedBin, version, false)
	default:
		return InstallReport{}, fmt.Errorf("unsupported tool %q", parsedTool)
	}
	if err != nil {
		return InstallReport{}, err
	}
	return InstallReport{Tool: parsedTool, Changes: changes}, nil
}
