package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/config"
	"github.com/carlosrabelo/zarah/zarah/internal/hooks"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/syncclient"
)

func enqueueSpoolEvent(dataDir string, ev memory.Event, remoteURL string) error {
	q := spool.NewQueue(dataDir)
	_, err := q.Enqueue(spool.FromMemoryEvent(ev, remoteURL))
	return err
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
	if err := store.WithLock(repoID, func() error {
		_, wErr := store.WriteStateAtomic(doc)
		return wErr
	}); err != nil {
		return err
	}
	if res.ETag != "" {
		states, err := syncclient.LoadSyncState(dataDir)
		if err != nil {
			return err
		}
		rs := states[repoID]
		rs.StateETag = res.ETag
		states[repoID] = rs
		return syncclient.SaveSyncState(dataDir, states)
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

	sh.PullState = func(ctx context.Context, repoID string) error {
		states, _ := syncclient.LoadSyncState(cfg.DataDir)
		etag := states[repoID].StateETag
		res, pErr := client.PullState(ctx, repoID, etag)
		if pErr != nil || res.NotModified {
			return pErr
		}
		return applyPulledState(cfg.DataDir, repoID, store, res)
	}

	sh.DrainSpool = func(ctx context.Context) (int, int, error) {
		stats, dErr := client.DrainSpool(ctx, spool.NewQueue(cfg.DataDir))
		return stats.Applied + stats.Duplicates, stats.Pending, dErr
	}
	return sh
}
