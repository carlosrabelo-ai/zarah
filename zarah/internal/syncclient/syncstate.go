package syncclient

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

const syncStateFile = "sync-state.yaml"

func syncStatePath(dataDir string) string {
	return filepath.Join(dataDir, syncStateFile)
}

// LoadSyncState reads <data-dir>/sync-state.yaml. Returns an empty map if absent.
func LoadSyncState(dataDir string) (map[string]RepoSyncState, error) {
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

// SaveSyncState atomically writes state to <data-dir>/sync-state.yaml.
func SaveSyncState(dataDir string, state map[string]RepoSyncState) error {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	encoded, err := yaml.Marshal(state)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", syncStateFile, err)
	}
	tmp, err := os.CreateTemp(dataDir, ".sync-state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp sync state: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp sync state: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp sync state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp sync state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp sync state: %w", err)
	}
	if err := os.Rename(tmpName, syncStatePath(dataDir)); err != nil {
		return fmt.Errorf("rename sync state: %w", err)
	}
	cleanup = false
	d, err := os.Open(dataDir)
	if err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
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
		resp, err := c.PullEvents(ctx, repoID, cursor, DefaultPullLimit)
		if err != nil {
			return applied, err
		}
		for _, se := range resp.Events {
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
		if resp.NextSince != "" {
			cursor = resp.NextSince
		}
		if cursor != states[repoID].LastEventID {
			rs := states[repoID]
			rs.LastEventID = cursor
			states[repoID] = rs
			if err := SaveSyncState(dataDir, states); err != nil {
				return applied, err
			}
		}
		if !resp.HasMore {
			break
		}
	}
	return applied, nil
}

// SyncHandoff reconciles local and remote handoff.md using created_at last-writer-wins.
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
	remote, hasRemote, err := c.PullHandoff(ctx, repoID)
	if err != nil {
		return "", err
	}

	if hasRemote && !pullOnly && !pushOnly {
		// Compare timestamps for LWW.
		if !remote.Consumed && !isExpired(remote, now) {
			if !hasLocal || remote.CreatedAt > local.CreatedAt {
				if err := store.WithLock(repoID, func() error { return handoff.WriteAtomic(store, remote) }); err != nil {
					return "", err
				}
				return "pulled", nil
			}
		}
	} else if pullOnly && hasRemote && !remote.Consumed && !isExpired(remote, now) {
		if !hasLocal || remote.CreatedAt > local.CreatedAt {
			if err := store.WithLock(repoID, func() error { return handoff.WriteAtomic(store, remote) }); err != nil {
				return "", err
			}
			return "pulled", nil
		}
	}

	if !pullOnly && hasLocal && (!hasRemote || local.CreatedAt > remote.CreatedAt) {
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
