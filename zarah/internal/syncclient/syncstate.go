package syncclient

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

const (
	syncStateFile = "sync-state.yaml"
	syncStateLock = "sync-state.lock"
)

func syncStatePath(dataDir string) string {
	return filepath.Join(dataDir, syncStateFile)
}

// WithSyncStateLock acquires an exclusive advisory flock on <data-dir>/sync-state.lock
// for the duration of fn.
func WithSyncStateLock(dataDir string, fn func() error) error {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	lockPath := filepath.Join(dataDir, syncStateLock)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open sync-state lock %s: %w", lockPath, err)
	}
	defer f.Close()

	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("acquire sync-state lock %s: %w", lockPath, err)
	}
	defer func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	}()

	return fn()
}

func loadSyncStateUnlocked(dataDir string) (map[string]RepoSyncState, error) {
	data, err := os.ReadFile(syncStatePath(dataDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]RepoSyncState{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", syncStateFile, err)
	}
	out := map[string]RepoSyncState{}
	if err := yaml.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("parse %s: %w", syncStateFile, err)
	}
	if out == nil {
		out = map[string]RepoSyncState{}
	}
	return out, nil
}

func saveSyncStateUnlocked(dataDir string, state map[string]RepoSyncState) error {
	encoded, err := yaml.Marshal(state)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", syncStateFile, err)
	}
	return atomicfile.Write(syncStatePath(dataDir), encoded, 0o644)
}

// UpdateSyncState loads, mutates via fn, and atomically saves sync-state.yaml
// under an exclusive advisory flock.
func UpdateSyncState(dataDir string, fn func(map[string]RepoSyncState) error) error {
	return WithSyncStateLock(dataDir, func() error {
		state, err := loadSyncStateUnlocked(dataDir)
		if err != nil {
			return err
		}
		if err := fn(state); err != nil {
			return err
		}
		return saveSyncStateUnlocked(dataDir, state)
	})
}

// LoadSyncState reads <data-dir>/sync-state.yaml under an advisory flock.
// Returns an empty map if absent.
func LoadSyncState(dataDir string) (map[string]RepoSyncState, error) {
	var out map[string]RepoSyncState
	err := WithSyncStateLock(dataDir, func() error {
		var lErr error
		out, lErr = loadSyncStateUnlocked(dataDir)
		return lErr
	})
	return out, err
}

// SaveSyncState atomically writes state to <data-dir>/sync-state.yaml under an advisory flock.
func SaveSyncState(dataDir string, state map[string]RepoSyncState) error {
	return WithSyncStateLock(dataDir, func() error {
		return saveSyncStateUnlocked(dataDir, state)
	})
}

// PullAndApplyEvents pages through remote events starting after state[repoID].LastEventID
// and persists them locally via Store.AppendExactEvent and Index.UpsertEvent without
// re-enqueueing to the offline spool.
func (c *Client) PullAndApplyEvents(ctx context.Context, dataDir, repoID string, store *memory.Store, idx *index.Index, now time.Time) (int, error) {
	states, err := LoadSyncState(dataDir)
	if err != nil {
		return 0, err
	}
	cursor := states[repoID].LastEventID
	applied := 0

	for {
		prevCursor := cursor
		resp, err := c.PullEvents(ctx, repoID, cursor, DefaultPullLimit)
		if err != nil {
			return applied, err
		}
		for _, se := range resp.Events {
			if se.RepoID != repoID {
				return applied, fmt.Errorf("pulled event %s repo_id mismatch: got %q, want %q", se.EventID, se.RepoID, repoID)
			}
			ev, err := se.ToMemoryEvent()
			if err != nil {
				return applied, fmt.Errorf("decode pulled event %s: %w", se.EventID, err)
			}
			dedup, _, err := store.AppendExactEvent(ev, se.RemoteURL, now)
			if err != nil {
				return applied, fmt.Errorf("apply pulled event %s: %w", se.EventID, err)
			}
			if !dedup {
				applied++
				if idx != nil && !idx.NeedsRebuild() {
					logPath := store.LogPathForTime(ev.RepoID, ev.Timestamp)
					_ = idx.UpsertEvent(ctx, ev, logPath)
				}
			}
			if se.EventID > cursor {
				cursor = se.EventID
			}
		}
		if resp.NextSince != "" && resp.NextSince > cursor {
			cursor = resp.NextSince
		}
		if cursor != prevCursor {
			newCursor := cursor
			if err := UpdateSyncState(dataDir, func(st map[string]RepoSyncState) error {
				rs := st[repoID]
				rs.LastEventID = newCursor
				st[repoID] = rs
				return nil
			}); err != nil {
				return applied, err
			}
		}
		if resp.HasMore && (cursor == "" || cursor <= prevCursor) {
			return applied, errors.New("pull events stalled: server returned has_more without advancing cursor")
		}
		if !resp.HasMore {
			break
		}
	}
	return applied, nil
}

// SyncHandoff reconciles local and remote handoff.md using RFC3339 UTC created_at last-writer-wins.
func (c *Client) SyncHandoff(ctx context.Context, repoID string, store *memory.Store, now time.Time, pushOnly, pullOnly bool) (string, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	local, hasLocal, err := handoff.Load(store, repoID)
	if err != nil {
		return "", err
	}
	if pushOnly && !hasLocal {
		return "unchanged", nil
	}
	remote, hasRemote, err := c.PullHandoff(ctx, repoID)
	if err != nil {
		return "", err
	}

	var remoteTime time.Time
	if hasRemote {
		if remote.RepoID != repoID {
			return "", fmt.Errorf("pulled handoff repo_id mismatch: got %q, want %q", remote.RepoID, repoID)
		}
		rt, pErr := time.Parse(time.RFC3339, remote.CreatedAt)
		if pErr != nil {
			return "", fmt.Errorf("invalid remote handoff created_at %q: %w", remote.CreatedAt, pErr)
		}
		remoteTime = rt.UTC()
	}
	var localTime time.Time
	if hasLocal {
		lt, pErr := time.Parse(time.RFC3339, local.CreatedAt)
		if pErr != nil {
			return "", fmt.Errorf("invalid local handoff created_at %q: %w", local.CreatedAt, pErr)
		}
		localTime = lt.UTC()
	}

	remoteSupersedesLocal := hasLocal &&
		(remoteTime.After(localTime) && !remote.Consumed && !isExpired(remote, now) ||
			remote.Consumed && !local.Consumed && !remoteTime.Before(localTime))
	if hasRemote && (!hasLocal && !remote.Consumed && !isExpired(remote, now) || remoteSupersedesLocal) {
		if err := store.WithLock(repoID, func() error { return handoff.WriteAtomic(store, remote) }); err != nil {
			return "", err
		}
		return "pulled", nil
	}

	// At equal created_at, a consumed snapshot supersedes an unconsumed one so
	// consumption propagates instead of letting the remote handoff resurrect.
	localSupersedesRemote := !hasRemote || localTime.After(remoteTime) ||
		localTime.Equal(remoteTime) && local.Consumed && !remote.Consumed
	if !pullOnly && hasLocal && localSupersedesRemote {
		if err := c.PushHandoff(ctx, local); err != nil {
			return "", err
		}
		return "pushed", nil
	}
	return "unchanged", nil
}

func isExpired(doc handoff.HandoffDoc, now time.Time) bool {
	exp, err := time.Parse(time.RFC3339, doc.ExpiresAt)
	if err != nil {
		return true
	}
	return now.After(exp)
}
