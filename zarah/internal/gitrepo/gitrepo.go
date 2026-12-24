package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
)

var requiredGitignoreEntries = []string{
	"index.db",
	"index.db-wal",
	"index.db-shm",
	"spool/",
	"*.lock",
	"local-repos.yaml",
	"sync-state.yaml",
}

// Repo manages safe, shell-free Git commits scoped exclusively to projects/.
type Repo struct {
	dir string
	mu  sync.Mutex
}

func gitExec(ctx context.Context, dir string, args ...string) (string, error) {
	cmdArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", cmdArgs...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func ensureGitignore(dir string) error {
	path := filepath.Join(dir, ".gitignore")
	existing := ""
	if data, err := os.ReadFile(path); err == nil {
		existing = string(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read .gitignore: %w", err)
	}
	seen := make(map[string]bool)
	for _, line := range strings.Split(existing, "\n") {
		seen[strings.TrimSpace(line)] = true
	}
	var additions []string
	for _, entry := range requiredGitignoreEntries {
		if !seen[entry] {
			additions = append(additions, entry)
		}
	}
	if len(additions) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString(existing)
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		b.WriteByte('\n')
	}
	for _, entry := range additions {
		b.WriteString(entry)
		b.WriteByte('\n')
	}
	if err := atomicfile.Write(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("write .gitignore: %w", err)
	}
	return nil
}

// EnsureRepo initializes dir as a Git repository when .git is absent,
// sets default local author identity only if unset, and ensures required .gitignore rules.
func EnsureRepo(dir string) (*Repo, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create repo dir %s: %w", dir, err)
	}
	ctx := context.Background()
	if _, err := os.Stat(filepath.Join(dir, ".git")); os.IsNotExist(err) {
		if _, err := gitExec(ctx, dir, "init"); err != nil {
			return nil, err
		}
	}
	if v, err := gitExec(ctx, dir, "config", "--local", "--get", "user.name"); err != nil || v == "" {
		if _, err := gitExec(ctx, dir, "config", "--local", "user.name", "zarah"); err != nil {
			return nil, err
		}
	}
	if v, err := gitExec(ctx, dir, "config", "--local", "--get", "user.email"); err != nil || v == "" {
		if _, err := gitExec(ctx, dir, "config", "--local", "user.email", "zarah@localhost"); err != nil {
			return nil, err
		}
	}
	if err := ensureGitignore(dir); err != nil {
		return nil, err
	}
	return &Repo{dir: dir}, nil
}

// CommitProjects stages exclusively projects/ and commits when changes exist.
func (r *Repo) CommitProjects(ctx context.Context, message string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	projectsDir := filepath.Join(r.dir, "projects")
	if _, err := os.Stat(projectsDir); os.IsNotExist(err) {
		return false, nil
	}
	if _, err := gitExec(ctx, r.dir, "add", "-A", "--", "projects"); err != nil {
		return false, err
	}
	status, err := gitExec(ctx, r.dir, "status", "--porcelain", "--", "projects")
	if err != nil {
		return false, err
	}
	if status == "" {
		return false, nil
	}
	if _, err := gitExec(ctx, r.dir, "commit", "-m", message); err != nil {
		return false, err
	}
	return true, nil
}

// CommitWorker batches dirty project updates and commits after a debounce interval.
type CommitWorker struct {
	repo     *Repo
	debounce time.Duration
	stderr   io.Writer

	mu           sync.Mutex
	dirtyRepos   map[string]struct{}
	totalEvents  int
	lastCommitAt time.Time
	notifyCh     chan struct{}
	stopCh       chan struct{}
	doneCh       chan struct{}
	started      bool
}

// NewCommitWorker creates a CommitWorker for repo using debounce (default 30s).
func NewCommitWorker(repo *Repo, debounce time.Duration, stderr io.Writer) *CommitWorker {
	if debounce <= 0 {
		debounce = 30 * time.Second
	}
	if stderr == nil {
		stderr = io.Discard
	}
	return &CommitWorker{
		repo:       repo,
		debounce:   debounce,
		stderr:     stderr,
		dirtyRepos: make(map[string]struct{}),
		notifyCh:   make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
		doneCh:     make(chan struct{}),
	}
}

// Start runs the background debounce loop until ctx is canceled or Shutdown is called.
func (w *CommitWorker) Start(ctx context.Context) {
	w.mu.Lock()
	if w.started {
		w.mu.Unlock()
		return
	}
	w.started = true
	w.mu.Unlock()

	go func() {
		defer close(w.doneCh)
		var timer *time.Timer
		var timerC <-chan time.Time
		stopTimer := func() {
			if timer != nil {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer = nil
				timerC = nil
			}
		}
		defer stopTimer()

		for {
			select {
			case <-ctx.Done():
				return
			case <-w.stopCh:
				return
			case <-w.notifyCh:
				if timer == nil {
					timer = time.NewTimer(w.debounce)
					timerC = timer.C
				}
			case <-timerC:
				timer = nil
				timerC = nil
				if err := w.Flush(ctx); err != nil {
					fmt.Fprintf(w.stderr, "zarah serve: git auto-commit failed: %v\n", err)
				}
			}
		}
	}()
}

// MarkDirty records appliedCount events for repoID and arms the debounce timer if clean.
func (w *CommitWorker) MarkDirty(repoID string, appliedCount int) {
	if appliedCount <= 0 {
		return
	}
	w.mu.Lock()
	wasClean := w.totalEvents == 0
	w.dirtyRepos[repoID] = struct{}{}
	w.totalEvents += appliedCount
	w.mu.Unlock()

	if wasClean {
		select {
		case w.notifyCh <- struct{}{}:
		default:
		}
	}
}

// LastCommitAt returns the timestamp of the last successful commit, or zero if none.
func (w *CommitWorker) LastCommitAt() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastCommitAt
}

// Flush immediately commits any pending dirty changes.
func (w *CommitWorker) Flush(ctx context.Context) error {
	w.mu.Lock()
	if w.totalEvents == 0 {
		w.mu.Unlock()
		return nil
	}
	events := w.totalEvents
	repos := w.dirtyRepos
	projects := len(repos)
	w.totalEvents = 0
	w.dirtyRepos = make(map[string]struct{})
	w.mu.Unlock()

	msg := fmt.Sprintf("zarah: sync %d event(s) across %d project(s)", events, projects)
	committed, err := w.repo.CommitProjects(ctx, msg)
	if err != nil {
		w.mu.Lock()
		w.totalEvents += events
		for k := range repos {
			w.dirtyRepos[k] = struct{}{}
		}
		w.mu.Unlock()
		select {
		case w.notifyCh <- struct{}{}:
		default:
		}
		return err
	}
	if committed {
		w.mu.Lock()
		w.lastCommitAt = time.Now().UTC()
		w.mu.Unlock()
	}
	return nil
}

// Shutdown stops the background loop and synchronously flushes any pending dirty commit.
func (w *CommitWorker) Shutdown(ctx context.Context) error {
	w.mu.Lock()
	started := w.started
	w.mu.Unlock()
	if started {
		select {
		case <-w.stopCh:
		default:
			close(w.stopCh)
		}
		<-w.doneCh
	}
	return w.Flush(ctx)
}
