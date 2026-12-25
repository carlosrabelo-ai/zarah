package plugins

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Tool identifies a supported coding agent tool integration.
type Tool string

const (
	ToolAntigravity Tool = "antigravity"
	ToolClaude      Tool = "claude"
	ToolGemini      Tool = "gemini"
	ToolCodex       Tool = "codex"
	ToolCursor      Tool = "cursor"
	ToolCommandCode Tool = "commandcode"
)

// Scope identifies whether a plugin is installed per user or per workspace.
type Scope string

const (
	ScopeUser      Scope = "user"
	ScopeWorkspace Scope = "workspace"
)

// InstallOptions configures plugin install and uninstall operations.
type InstallOptions struct {
	Tool       Tool
	Scope      Scope
	HomeDir    string
	ProjectDir string
	BinPath    string
	Version    string
	DryRun     bool
}

// FileChange records a single file action performed or planned.
type FileChange struct {
	Path   string `json:"path"`
	Action string `json:"action"` // "created", "updated", "removed", "unchanged", "backed_up"
}

// InstallReport summarizes file changes for a tool and scope.
type InstallReport struct {
	Tool    Tool         `json:"tool"`
	Scope   Scope        `json:"scope"`
	Changes []FileChange `json:"changes"`
}

// ToolStatus reports detection and installation status for one tool.
type ToolStatus struct {
	Tool      Tool     `json:"tool"`
	Detected  bool     `json:"detected"`
	Installed bool     `json:"installed"`
	Paths     []string `json:"paths,omitempty"`
}

var lookPath = exec.LookPath

// AllTools returns all supported tools in canonical order.
func AllTools() []Tool {
	return []Tool{
		ToolAntigravity,
		ToolClaude,
		ToolGemini,
		ToolCodex,
		ToolCursor,
		ToolCommandCode,
	}
}

// ParseTool parses a tool name case-insensitively.
func ParseTool(raw string) (Tool, error) {
	switch Tool(strings.TrimSpace(strings.ToLower(raw))) {
	case ToolAntigravity:
		return ToolAntigravity, nil
	case ToolClaude:
		return ToolClaude, nil
	case ToolGemini:
		return ToolGemini, nil
	case ToolCodex:
		return ToolCodex, nil
	case ToolCursor:
		return ToolCursor, nil
	case ToolCommandCode, "command-code":
		return ToolCommandCode, nil
	default:
		return "", fmt.Errorf("unknown tool %q (expected antigravity, claude, gemini, codex, cursor, commandcode, or all)", raw)
	}
}

// ParseScope parses a plugin installation scope (defaults empty string to user).
func ParseScope(raw string) (Scope, error) {
	switch Scope(strings.TrimSpace(strings.ToLower(raw))) {
	case "", ScopeUser:
		return ScopeUser, nil
	case ScopeWorkspace:
		return ScopeWorkspace, nil
	default:
		return "", fmt.Errorf("invalid scope %q (expected user or workspace)", raw)
	}
}

// ResolveBinaryPath resolves the zarah binary path using override, PATH lookup,
// or the currently running executable.
func ResolveBinaryPath(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return "", fmt.Errorf("resolve binary path %q: %w", trimmed, err)
		}
		return abs, nil
	}
	if p, err := lookPath("zarah"); err == nil && p != "" {
		if abs, absErr := filepath.Abs(p); absErr == nil {
			return abs, nil
		}
		return p, nil
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		if resolved, symErr := filepath.EvalSymlinks(exe); symErr == nil {
			return resolved, nil
		}
		return exe, nil
	}
	return "", fmt.Errorf("unable to resolve zarah binary path; pass --bin <path>")
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func anyInPath(names ...string) bool {
	for _, n := range names {
		if _, err := lookPath(n); err == nil {
			return true
		}
	}
	return false
}

// DetectInstalled reports whether tool appears to be installed on the machine.
func DetectInstalled(tool Tool, homeDir string) bool {
	switch tool {
	case ToolAntigravity:
		return pathExists(filepath.Join(homeDir, ".gemini", "config")) || anyInPath("antigravity", "agy")
	case ToolClaude:
		return pathExists(filepath.Join(homeDir, ".claude")) || pathExists(filepath.Join(homeDir, ".claude.json")) || anyInPath("claude")
	case ToolGemini:
		return pathExists(filepath.Join(homeDir, ".gemini")) || anyInPath("gemini")
	case ToolCodex:
		return pathExists(filepath.Join(homeDir, ".codex")) || anyInPath("codex")
	case ToolCursor:
		return pathExists(filepath.Join(homeDir, ".cursor")) || anyInPath("cursor")
	case ToolCommandCode:
		return pathExists(filepath.Join(homeDir, ".commandcode")) || anyInPath("commandcode")
	default:
		return false
	}
}
