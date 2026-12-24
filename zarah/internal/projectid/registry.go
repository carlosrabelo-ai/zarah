package projectid

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"
)

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename %s to %s: %w", tmpName, path, err)
	}
	cleanup = false
	return nil
}

func splitRepoID(repoID string) (slug, hash string, ok bool) {
	if !IsValidRepoID(repoID) {
		return "", "", false
	}
	if repoID == GlobalRepoID {
		return GlobalRepoID, "", true
	}
	idx := strings.LastIndexByte(repoID, '-')
	if idx <= 0 || idx+1 >= len(repoID) {
		return "", "", false
	}
	return repoID[:idx], repoID[idx+1:], true
}

func resolveLocalRegistry(rootDir, dataDir string) (Identity, error) {
	if dataDir == "" {
		return Identity{}, fmt.Errorf("data directory is required for local registry fallback")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return Identity{}, fmt.Errorf("create data dir %s: %w", dataDir, err)
	}

	lockPath := filepath.Join(dataDir, ".local-repos.lock")
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return Identity{}, fmt.Errorf("open registry lock %s: %w", lockPath, err)
	}
	defer lockFile.Close()

	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return Identity{}, fmt.Errorf("lock registry %s: %w", lockPath, err)
	}
	defer func() {
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
	}()

	regPath := filepath.Join(dataDir, "local-repos.yaml")
	registry := make(map[string]string)

	raw, err := os.ReadFile(regPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Identity{}, fmt.Errorf("read local registry %s: %w", regPath, err)
	}
	if err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		if err := yaml.Unmarshal(raw, &registry); err != nil {
			return Identity{}, fmt.Errorf("parse local registry %s: %w", regPath, err)
		}
		if registry == nil {
			registry = make(map[string]string)
		}
	}

	if existing, ok := registry[rootDir]; ok {
		if slug, hash, valid := splitRepoID(existing); valid {
			return Identity{
				RepoID:  existing,
				Slug:    slug,
				Hash:    hash,
				Source:  "local-registry",
				RootDir: rootDir,
			}, nil
		}
	}

	host, _ := os.Hostname()
	if host == "" {
		host = "local"
	}
	slug := SanitizeSlug(filepath.Base(rootDir))
	hash := shortHash("local:" + host + ":" + rootDir)
	repoID := formatRepoID(slug, hash)
	registry[rootDir] = repoID

	encoded, err := yaml.Marshal(registry)
	if err != nil {
		return Identity{}, fmt.Errorf("encode local registry: %w", err)
	}
	if err := writeFileAtomic(regPath, encoded, 0o644); err != nil {
		return Identity{}, err
	}

	return Identity{
		RepoID:  repoID,
		Slug:    slug,
		Hash:    hash,
		Source:  "local-registry",
		RootDir: rootDir,
	}, nil
}
