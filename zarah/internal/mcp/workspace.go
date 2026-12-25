package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

// ResolvedScope identifies the resolved repository scope for an MCP tool call.
type ResolvedScope struct {
	RepoID    string
	RemoteURL string
	RootDir   string
}

var workspaceEnvVars = []string{
	"ZARAH_PROJECT_DIR",
	"CLAUDE_PROJECT_DIR",
	"COMMANDCODE_WORKSPACE",
	"COMMANDCODE_PROJECT_DIR",
	"WORKSPACE_FOLDER",
	"CURSOR_WORKSPACE_DIR",
	"GEMINI_WORKSPACE_DIR",
	"ANTIGRAVITY_WORKSPACE",
	"INIT_CWD",
}

var knownPluginPathMarkers = []string{
	"/.commandcode/plugins/zarah",
	"/.gemini/config/plugins/zarah",
	"/.gemini/extensions/zarah",
	"/.agents/plugins/zarah",
}

func canonicalPath(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(abs)
}

func isSameOrSubdir(candidate, base string) bool {
	if candidate == "" || base == "" {
		return false
	}
	cand := canonicalPath(candidate)
	b := canonicalPath(base)
	rel, err := filepath.Rel(b, cand)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func fileURItoPath(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	if strings.HasPrefix(trimmed, "file://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", false
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return "", false
		}
		if u.Path == "" {
			return "", false
		}
		return filepath.Clean(u.Path), true
	}
	if filepath.IsAbs(trimmed) {
		return filepath.Clean(trimmed), true
	}
	return "", false
}

func normalizeExistingDir(path string) (string, bool) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", false
	}
	info, err := os.Stat(trimmed)
	if err != nil {
		return "", false
	}
	if info.IsDir() {
		return canonicalPath(trimmed), true
	}
	if info.Mode().IsRegular() {
		return canonicalPath(filepath.Dir(trimmed)), true
	}
	return "", false
}

func pathEntryExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func regularFileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func jsonFieldString(path, field string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return ""
	}
	v, _ := obj[field].(string)
	return strings.TrimSpace(v)
}

func jsonHasMCPServer(path, name string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var obj struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &obj); err != nil || obj.MCPServers == nil {
		return false
	}
	_, ok := obj.MCPServers[name]
	return ok
}

func isZarahPluginDir(dir, homeDir string) bool {
	canon := canonicalPath(dir)
	if canon == "" {
		return false
	}
	slashed := filepath.ToSlash(canon)
	for _, marker := range knownPluginPathMarkers {
		if strings.HasSuffix(slashed, marker) || strings.Contains(slashed, marker+"/") {
			return true
		}
	}

	homeCanon := canonicalPath(homeDir)
	cur := canon
	for level := 0; level <= 3; level++ {
		if homeCanon != "" && cur == homeCanon {
			break
		}
		if pathEntryExists(filepath.Join(cur, ".git")) {
			return false
		}
		if jsonFieldString(filepath.Join(cur, "plugin.json"), "name") == "zarah" &&
			(regularFileExists(filepath.Join(cur, "mcp.json")) ||
				regularFileExists(filepath.Join(cur, "mcp_config.json")) ||
				regularFileExists(filepath.Join(cur, "skills", "zarah-memory", "SKILL.md"))) {
			return true
		}
		if jsonFieldString(filepath.Join(cur, "gemini-extension.json"), "name") == "zarah" {
			return true
		}
		if jsonFieldString(filepath.Join(cur, ".claude-plugin", "plugin.json"), "name") == "zarah" &&
			regularFileExists(filepath.Join(cur, ".mcp.json")) {
			return true
		}
		if jsonHasMCPServer(filepath.Join(cur, "mcp.json"), "zarah") &&
			!pathEntryExists(filepath.Join(cur, ".git")) &&
			!regularFileExists(filepath.Join(cur, ".zarah-id")) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

func hasProjectAnchor(dir, homeDir string) bool {
	canon := canonicalPath(dir)
	if canon == "" {
		return false
	}
	homeCanon := canonicalPath(homeDir)
	cur := canon
	for {
		if homeCanon != "" && cur == homeCanon {
			break
		}
		if pathEntryExists(filepath.Join(cur, ".git")) {
			return true
		}
		if regularFileExists(filepath.Join(cur, ".zarah-id")) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

func isNonWorkspaceRoot(dir, homeCanon, tempCanon string) bool {
	if dir == "" || dir == "/" {
		return true
	}
	if homeCanon != "" && dir == homeCanon {
		return true
	}
	if tempCanon != "" && dir == tempCanon {
		return true
	}
	return false
}

func (r *toolRegistry) resolveDirIdentity(dir string) (ResolvedScope, bool, error) {
	id, err := projectid.Resolve(dir, r.opts.DataDir)
	if err != nil {
		var invErr *projectid.InvalidZarahIDError
		if errors.As(err, &invErr) {
			return ResolvedScope{}, true, err
		}
		return ResolvedScope{}, false, err
	}
	return ResolvedScope{
		RepoID:    id.RepoID,
		RemoteURL: id.RemoteURL,
		RootDir:   id.RootDir,
	}, false, nil
}

func (r *toolRegistry) safeHomeDir() string {
	if r.opts.UserHomeDir == nil {
		return ""
	}
	h, err := r.opts.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}

func (r *toolRegistry) resolveScope(ctx context.Context, projectPath, repoIDFlag string, useGlobal bool) (ResolvedScope, bool, error) {
	// 1. Conflicting global + repo_id check.
	if useGlobal && repoIDFlag != "" && repoIDFlag != projectid.GlobalRepoID {
		return ResolvedScope{}, true, fmt.Errorf("cannot combine global=true with repo_id %q", repoIDFlag)
	}
	// 2. Explicit global scope.
	if useGlobal {
		return ResolvedScope{RepoID: projectid.GlobalRepoID}, false, nil
	}
	// 3. Explicit repo_id.
	if repoIDFlag != "" {
		if !projectid.IsValidRepoID(repoIDFlag) {
			return ResolvedScope{}, true, fmt.Errorf("invalid repo_id %q", repoIDFlag)
		}
		return ResolvedScope{RepoID: repoIDFlag}, false, nil
	}

	homeDir := r.safeHomeDir()
	homeCanon := canonicalPath(homeDir)
	tempCanon := canonicalPath(os.TempDir())
	dataDirCanon := canonicalPath(r.opts.DataDir)

	// 4. Explicit project_path argument.
	if trimmed := strings.TrimSpace(projectPath); trimmed != "" {
		dir, ok := normalizeExistingDir(trimmed)
		if !ok {
			return ResolvedScope{}, true, fmt.Errorf("project_path %q does not exist or is not accessible", trimmed)
		}
		if isZarahPluginDir(dir, homeDir) {
			return ResolvedScope{}, true, fmt.Errorf("refusing to resolve zarah plugin directory %q as a project workspace; pass project_path or repo_id for the target repository", dir)
		}
		return r.resolveDirIdentity(dir)
	}

	// 5. Explicit server DefaultRepoID (--repo-id).
	if trimmed := strings.TrimSpace(r.opts.DefaultRepoID); trimmed != "" {
		if !projectid.IsValidRepoID(trimmed) {
			return ResolvedScope{}, true, fmt.Errorf("invalid default repo_id %q", trimmed)
		}
		return ResolvedScope{RepoID: trimmed}, false, nil
	}

	// 6. Explicit server DefaultProject (--project).
	if trimmed := strings.TrimSpace(r.opts.DefaultProject); trimmed != "" {
		dir, ok := normalizeExistingDir(trimmed)
		if !ok {
			return ResolvedScope{}, true, fmt.Errorf("default project directory %q does not exist or is not accessible", trimmed)
		}
		if isZarahPluginDir(dir, homeDir) {
			return ResolvedScope{}, true, fmt.Errorf("refusing to use zarah plugin directory %q as default project; pass project_path or repo_id", dir)
		}
		return r.resolveDirIdentity(dir)
	}

	// 7. MCP Client Roots (roots/list or initialize params).
	if r.rootsProvider != nil {
		rawRoots := r.rootsProvider(ctx)
		if len(rawRoots) > 0 {
			byRepo := make(map[string]ResolvedScope)
			repoDirs := make(map[string]string)
			for _, raw := range rawRoots {
				p, ok := fileURItoPath(raw)
				if !ok {
					continue
				}
				dir, ok := normalizeExistingDir(p)
				if !ok {
					continue
				}
				if isZarahPluginDir(dir, homeDir) || isSameOrSubdir(dir, dataDirCanon) || isNonWorkspaceRoot(dir, homeCanon, tempCanon) {
					continue
				}
				scope, isValErr, err := r.resolveDirIdentity(dir)
				if err != nil {
					if isValErr {
						return ResolvedScope{}, true, err
					}
					return ResolvedScope{}, false, err
				}
				if _, exists := byRepo[scope.RepoID]; !exists {
					byRepo[scope.RepoID] = scope
					repoDirs[scope.RepoID] = dir
				}
			}
			if len(byRepo) == 1 {
				for _, scope := range byRepo {
					return scope, false, nil
				}
			}
			if len(byRepo) > 1 {
				ids := make([]string, 0, len(byRepo))
				for id := range byRepo {
					ids = append(ids, id)
				}
				sort.Strings(ids)
				var parts []string
				for _, id := range ids {
					parts = append(parts, fmt.Sprintf("%s (%s)", id, repoDirs[id]))
				}
				return ResolvedScope{}, true, fmt.Errorf("ambiguous workspace: multiple MCP roots map to different repositories (%s); pass project_path or repo_id explicitly", strings.Join(parts, ", "))
			}
		}
	}

	// 8. Workspace environment variables.
	if r.opts.Getenv != nil {
		for _, envName := range workspaceEnvVars {
			val := strings.TrimSpace(r.opts.Getenv(envName))
			if val == "" {
				continue
			}
			dir, ok := normalizeExistingDir(val)
			if !ok {
				continue
			}
			if isZarahPluginDir(dir, homeDir) || isSameOrSubdir(dir, dataDirCanon) || isNonWorkspaceRoot(dir, homeCanon, tempCanon) {
				continue
			}
			return r.resolveDirIdentity(dir)
		}
	}

	// 9. Validated process CWD.
	rejectReason := "no workspace context available (no MCP roots, workspace env var, or anchored CWD)"
	cwdCanon := ""
	if r.opts.Getwd != nil {
		if cwd, err := r.opts.Getwd(); err == nil {
			cwdCanon = canonicalPath(cwd)
			switch {
			case isZarahPluginDir(cwdCanon, homeDir):
				rejectReason = fmt.Sprintf("server working directory %q is a zarah plugin directory", cwdCanon)
			case isSameOrSubdir(cwdCanon, dataDirCanon):
				rejectReason = fmt.Sprintf("server working directory %q is inside zarah data directory", cwdCanon)
			case isNonWorkspaceRoot(cwdCanon, homeCanon, tempCanon):
				rejectReason = fmt.Sprintf("server working directory %q is not a project repository", cwdCanon)
			case !hasProjectAnchor(cwdCanon, homeDir):
				rejectReason = fmt.Sprintf("server working directory %q has no .git or .zarah-id anchor", cwdCanon)
			default:
				return r.resolveDirIdentity(cwdCanon)
			}
		}
	}

	// 10. Inherited PWD fallback (for hosts that chdir to plugin root while preserving PWD).
	if r.opts.Getenv != nil {
		if rawPWD := strings.TrimSpace(r.opts.Getenv("PWD")); rawPWD != "" {
			if pwdDir, ok := normalizeExistingDir(rawPWD); ok && pwdDir != cwdCanon {
				if !isZarahPluginDir(pwdDir, homeDir) &&
					!isSameOrSubdir(pwdDir, dataDirCanon) &&
					!isNonWorkspaceRoot(pwdDir, homeCanon, tempCanon) &&
					hasProjectAnchor(pwdDir, homeDir) {
					return r.resolveDirIdentity(pwdDir)
				}
			}
		}
	}

	// 11. Explicit failure asking for project_path or repo_id.
	return ResolvedScope{}, true, fmt.Errorf("cannot determine target repository: %s; pass project_path or repo_id explicitly (or start zarah mcp with --project or ZARAH_PROJECT_DIR)", rejectReason)
}
