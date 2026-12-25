package projectid

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
)

const zarahIDFile = ".zarah-id"

// Identity describes the resolved path-agnostic identity of a project directory.
type Identity struct {
	RepoID    string `json:"repo_id"`
	Slug      string `json:"slug"`
	Hash      string `json:"hash"`
	Source    string `json:"source"`
	RemoteURL string `json:"remote_url,omitempty"`
	RootDir   string `json:"root_dir"`
}

// InvalidZarahIDError reports a malformed .zarah-id override file.
type InvalidZarahIDError struct {
	Path    string
	Content string
}

func (e *InvalidZarahIDError) Error() string {
	return fmt.Sprintf("invalid .zarah-id at %s: %s", e.Path, e.Content)
}

func gitOutput(dir string, args ...string) (string, error) {
	cmdArgs := append([]string{"-C", dir}, args...)
	cmd := exec.Command("git", cmdArgs...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func canonicalAbsDir(dir string) (string, error) {
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return "", fmt.Errorf("get working directory: %w", err)
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve absolute path for %s: %w", dir, err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	return abs, nil
}

func readZarahIDFile(rootDir string) (Identity, bool, error) {
	idPath := filepath.Join(rootDir, zarahIDFile)
	data, err := os.ReadFile(idPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Identity{}, false, nil
		}
		return Identity{}, false, fmt.Errorf("read %s: %w", idPath, err)
	}
	firstLine := strings.TrimSpace(strings.Split(string(data), "\n")[0])
	if firstLine == GlobalRepoID {
		return Identity{}, false, &InvalidZarahIDError{Path: idPath, Content: firstLine}
	}
	slug, hash, ok := splitRepoID(firstLine)
	if !ok {
		return Identity{}, false, &InvalidZarahIDError{Path: idPath, Content: firstLine}
	}
	return Identity{
		RepoID:  firstLine,
		Slug:    slug,
		Hash:    hash,
		Source:  "zarah-id",
		RootDir: rootDir,
	}, true, nil
}

func findZarahIDUpward(startDir string) (Identity, bool, error) {
	stopDir := ""
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if resolved, err := filepath.EvalSymlinks(home); err == nil {
			stopDir = resolved
		} else {
			stopDir = filepath.Clean(home)
		}
	}

	cur := filepath.Clean(startDir)
	for {
		if id, found, err := readZarahIDFile(cur); found || err != nil {
			return id, found, err
		}
		if stopDir != "" && cur == stopDir {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return Identity{}, false, nil
}

var sshHostResolver SSHHostResolver = ResolveSSHHost

func identityFromRemote(rawURL, source, rootDir string) (Identity, bool) {
	canonical, slug, err := NormalizeRemoteURLWithSSH(rawURL, sshHostResolver)
	if err != nil {
		return Identity{}, false
	}
	hash := shortHash(canonical)
	return Identity{
		RepoID:    formatRepoID(slug, hash),
		Slug:      slug,
		Hash:      hash,
		Source:    source,
		RemoteURL: canonical,
		RootDir:   rootDir,
	}, true
}

func resolveGitRepo(rootDir, dataDir string) (Identity, error) {
	// Tier 1: pinned .zarah-id at repo root.
	if id, found, err := readZarahIDFile(rootDir); found || err != nil {
		return id, err
	}

	// Tier 2: origin remote.
	if originURL, err := gitOutput(rootDir, "remote", "get-url", "origin"); err == nil {
		if id, ok := identityFromRemote(originURL, "git-origin", rootDir); ok {
			return id, nil
		}
	}

	// Tier 3: alphabetically first remote with a valid normalized URL.
	if remotesOut, err := gitOutput(rootDir, "remote"); err == nil && remotesOut != "" {
		remotes := strings.Fields(remotesOut)
		sort.Strings(remotes)
		for _, name := range remotes {
			if name == "origin" {
				continue
			}
			remoteURL, err := gitOutput(rootDir, "remote", "get-url", name)
			if err != nil {
				continue
			}
			if id, ok := identityFromRemote(remoteURL, "git-remote:"+name, rootDir); ok {
				return id, nil
			}
		}
	}

	// Tier 4: root commit hash.
	if rootsOut, err := gitOutput(rootDir, "rev-list", "--max-parents=0", "HEAD"); err == nil && rootsOut != "" {
		roots := strings.Fields(rootsOut)
		sort.Strings(roots)
		canonical := "git-root:" + roots[0]
		slug := SanitizeSlug(filepath.Base(rootDir))
		hash := shortHash(canonical)
		return Identity{
			RepoID:  formatRepoID(slug, hash),
			Slug:    slug,
			Hash:    hash,
			Source:  "git-root-commit",
			RootDir: rootDir,
		}, nil
	}

	// Tier 5: local registry fallback (no remotes, no commits).
	return resolveLocalRegistry(rootDir, dataDir)
}

// Resolve computes the deterministic path-agnostic Identity for dir.
func Resolve(dir string, dataDir string) (Identity, error) {
	absDir, err := canonicalAbsDir(dir)
	if err != nil {
		return Identity{}, err
	}

	if topLevel, err := gitOutput(absDir, "rev-parse", "--show-toplevel"); err == nil && topLevel != "" {
		if resolved, err := filepath.EvalSymlinks(topLevel); err == nil {
			topLevel = resolved
		}
		return resolveGitRepo(topLevel, dataDir)
	}

	if id, found, err := findZarahIDUpward(absDir); found || err != nil {
		return id, err
	}
	return resolveLocalRegistry(absDir, dataDir)
}

// Pin writes id.RepoID atomically to .zarah-id inside id.RootDir (or dir if RootDir is empty).
func Pin(dir string, id Identity) (string, error) {
	if !IsValidRepoID(id.RepoID) {
		return "", fmt.Errorf("invalid repo_id %q", id.RepoID)
	}
	root := id.RootDir
	if root == "" {
		var err error
		root, err = canonicalAbsDir(dir)
		if err != nil {
			return "", err
		}
	}
	idPath := filepath.Join(root, zarahIDFile)
	if err := atomicfile.Write(idPath, []byte(id.RepoID+"\n"), 0o644); err != nil {
		return "", err
	}
	return idPath, nil
}
