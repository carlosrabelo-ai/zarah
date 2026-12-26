package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/config"
	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/hooks"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/syncclient"
)

func enqueueSpoolEvent(dataDir string, ev memory.Event, remoteURL string) error {
	q := spool.NewQueue(dataDir)
	_, err := q.Enqueue(spool.FromMemoryEvent(ev, remoteURL))
	return err
}

// pushHandoffTombstone overwrites the remote handoff slot with an expired,
// consumed snapshot so clients no longer pull the cleared handoff back.
func pushHandoffTombstone(ctx context.Context, cfg config.Config, repoID, version string) error {
	timeout := time.Duration(cfg.Sync.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = syncclient.DefaultHookTimeout
	}
	client, err := syncclient.NewClient(syncclient.Options{
		ServerURL: cfg.Sync.ServerURL,
		Token:     cfg.Sync.Token,
		Version:   version,
		Timeout:   timeout,
	})
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	return client.PushHandoff(ctx, handoff.HandoffDoc{
		SchemaVersion: handoff.SchemaVersion,
		RepoID:        repoID,
		FromAgent:     "zarah",
		CreatedAt:     now.Format(time.RFC3339),
		ExpiresAt:     now.Format(time.RFC3339),
		Consumed:      true,
	})
}

func makeSpoolOnAppend(cfg config.Config) func(ev memory.Event, remoteURL string) error {
	if !cfg.Sync.Enabled {
		return nil
	}
	dataDir := cfg.DataDir
	return func(ev memory.Event, remoteURL string) error {
		return enqueueSpoolEvent(dataDir, ev, remoteURL)
	}
}

func applyPulledState(dataDir, repoID string, store *memory.Store, res syncclient.PullStateResult) error {
	doc, err := memory.ParseState([]byte(res.StateMarkdown))
	if err != nil {
		return fmt.Errorf("parse pulled state: %w", err)
	}
	if doc.Frontmatter.RepoID != repoID {
		return fmt.Errorf("pulled state repo_id mismatch: got %q, want %q", doc.Frontmatter.RepoID, repoID)
	}
	if err := store.WithLock(repoID, func() error {
		_, wErr := store.WriteStateAtomic(doc)
		return wErr
	}); err != nil {
		return err
	}
	if res.ETag != "" {
		return syncclient.UpdateSyncState(dataDir, func(states map[string]syncclient.RepoSyncState) error {
			rs := states[repoID]
			rs.StateETag = res.ETag
			states[repoID] = rs
			return nil
		})
	}
	return nil
}

func makeHookSyncCallbacks(cfg config.Config, store *memory.Store, version string, stderr io.Writer) hooks.SyncHooks {
	timeout := time.Duration(cfg.Sync.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = syncclient.DefaultHookTimeout
	}
	sh := hooks.SyncHooks{Timeout: timeout}
	if !cfg.Sync.Enabled {
		return sh
	}

	sh.OnAppend = makeSpoolOnAppend(cfg)

	client, err := syncclient.NewClient(syncclient.Options{
		ServerURL: cfg.Sync.ServerURL,
		Token:     cfg.Sync.Token,
		Version:   version,
		Timeout:   timeout,
	})
	if err != nil {
		fmt.Fprintf(stderr, "zarah hook: sync disabled due to config: %v\n", err)
		return sh
	}

	pullOneState := func(ctx context.Context, targetRepoID string) error {
		states, _ := syncclient.LoadSyncState(cfg.DataDir)
		etag := states[targetRepoID].StateETag
		res, pErr := client.PullState(ctx, targetRepoID, etag)
		if pErr != nil || res.NotModified {
			return pErr
		}
		return applyPulledState(cfg.DataDir, targetRepoID, store, res)
	}

	sh.PullState = func(ctx context.Context, repoID string) error {
		projErr := pullOneState(ctx, repoID)
		if cfg.IncludeGlobal && repoID != projectid.GlobalRepoID {
			if gErr := pullOneState(ctx, projectid.GlobalRepoID); gErr != nil {
				fmt.Fprintf(stderr, "zarah hook: global state pull skipped: %v\n", gErr)
			}
		}
		if _, hErr := client.SyncHandoff(ctx, repoID, store, time.Now().UTC(), false, true); hErr != nil {
			fmt.Fprintf(stderr, "zarah hook: handoff pull skipped: %v\n", hErr)
		}
		return projErr
	}

	sh.PushHandoff = func(ctx context.Context, repoID string) error {
		_, hErr := client.SyncHandoff(ctx, repoID, store, time.Now().UTC(), true, false)
		return hErr
	}

	sh.DrainSpool = func(ctx context.Context) (int, int, error) {
		stats, dErr := client.DrainSpool(ctx, spool.NewQueue(cfg.DataDir))
		return stats.Applied + stats.Duplicates, stats.Pending, dErr
	}
	return sh
}
