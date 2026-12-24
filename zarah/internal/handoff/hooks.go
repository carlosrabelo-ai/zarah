package handoff

import (
	"context"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/hooks"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

// NewHookCallbacks builds hooks.HandoffHooks backed by store.
func NewHookCallbacks(dataDir string, store *memory.Store, now func() time.Time) hooks.HandoffHooks {
	if store == nil {
		store = memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return hooks.HandoffHooks{
		ConsumeHandoff: func(_ context.Context, repoID string) (string, error) {
			doc, ok, err := Consume(store, repoID, now())
			if err != nil || !ok {
				return "", err
			}
			return FormatContextBlock(doc), nil
		},
		CaptureHandoff: func(_ context.Context, repoID, dir, agent string) error {
			stateDoc, exists, err := store.LoadState(repoID)
			if err != nil {
				return err
			}
			hasActive := false
			if exists {
				w, n := latestItems(stateDoc)
				hasActive = w != "" || n != ""
			}
			_, _, dirtyCount := GitSnapshot(dir)
			if !hasActive && dirtyCount == 0 {
				return nil
			}
			_, err = Capture(store, CaptureOptions{
				DataDir:   dataDir,
				RepoID:    repoID,
				RootDir:   dir,
				FromAgent: agent,
				Now:       now(),
			})
			return err
		},
	}
}
