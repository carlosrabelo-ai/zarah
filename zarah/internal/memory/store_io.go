package memory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

func (s *Store) ProjectDir(repoID string) string {
	return filepath.Join(s.dataDir, "projects", repoID)
}

func (s *Store) StatePath(repoID string) string {
	return filepath.Join(s.ProjectDir(repoID), "state.md")
}

func (s *Store) LogDir(repoID string) string {
	return filepath.Join(s.ProjectDir(repoID), "log")
}

// LogPathForTime returns the UTC daily log path for repoID at timestamp ts.
func (s *Store) LogPathForTime(repoID string, ts time.Time) string {
	return s.logPathForTime(repoID, ts)
}

func (s *Store) logPathForTime(repoID string, ts time.Time) string {
	return filepath.Join(s.LogDir(repoID), ts.UTC().Format("2006-01-02")+".md")
}

// WithLock acquires an exclusive advisory flock on projects/<repo-id>/.lock
// for the duration of fn.
func (s *Store) WithLock(repoID string, fn func() error) error {
	if !projectid.IsValidRepoID(repoID) {
		return validationErrf("invalid repo_id %q", repoID)
	}
	dir := s.ProjectDir(repoID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create project dir %s: %w", dir, err)
	}
	lockPath := filepath.Join(dir, ".lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open lock file %s: %w", lockPath, err)
	}
	defer f.Close()

	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("acquire flock %s: %w", lockPath, err)
	}
	defer func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	}()

	return fn()
}

// LoadState reads and parses projects/<repo-id>/state.md.
// Returns (zero, false, nil) when the file does not exist.
func (s *Store) LoadState(repoID string) (StateDoc, bool, error) {
	if !projectid.IsValidRepoID(repoID) {
		return StateDoc{}, false, validationErrf("invalid repo_id %q", repoID)
	}
	data, err := os.ReadFile(s.StatePath(repoID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return StateDoc{}, false, nil
		}
		return StateDoc{}, false, fmt.Errorf("read state file %s: %w", s.StatePath(repoID), err)
	}
	doc, err := ParseState(data)
	if err != nil {
		return StateDoc{}, false, fmt.Errorf("parse state file %s: %w", s.StatePath(repoID), err)
	}
	return doc, true, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open dir %s for sync: %w", dir, err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync dir %s: %w", dir, err)
	}
	return nil
}

// WriteStateAtomic renders doc and atomically replaces projects/<repo-id>/state.md
// via temp file -> fsync -> close -> rename -> parent dir fsync.
func (s *Store) WriteStateAtomic(doc StateDoc) ([]byte, error) {
	if !projectid.IsValidRepoID(doc.Frontmatter.RepoID) {
		return nil, validationErrf("invalid repo_id %q", doc.Frontmatter.RepoID)
	}
	rendered, err := RenderState(doc)
	if err != nil {
		return nil, fmt.Errorf("render state for %s: %w", doc.Frontmatter.RepoID, err)
	}
	dir := s.ProjectDir(doc.Frontmatter.RepoID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create project dir %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("create temp state file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(rendered); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("write temp state file %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("chmod temp state file %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("sync temp state file %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close temp state file %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, s.StatePath(doc.Frontmatter.RepoID)); err != nil {
		return nil, fmt.Errorf("rename temp state file %s: %w", tmpName, err)
	}
	cleanup = false

	if err := syncDir(dir); err != nil {
		return nil, err
	}
	return rendered, nil
}

// LoadAllEvents reads and parses every daily Markdown log file for repoID in
// chronological filename order.
func (s *Store) LoadAllEvents(repoID string) ([]Event, error) {
	if !projectid.IsValidRepoID(repoID) {
		return nil, validationErrf("invalid repo_id %q", repoID)
	}
	logDir := s.LogDir(repoID)
	entries, err := os.ReadDir(logDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read log dir %s: %w", logDir, err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	var all []Event
	for _, name := range names {
		path := filepath.Join(logDir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read log file %s: %w", path, err)
		}
		events, err := ParseLogFile(data, repoID)
		if err != nil {
			return nil, fmt.Errorf("parse log file %s: %w", path, err)
		}
		all = append(all, events...)
	}
	return all, nil
}
