package hooks

import (
	"context"
	"fmt"
	"io"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

func openOrReuseIndex(opts Options) (*index.Index, func()) {
	if opts.Index != nil {
		return opts.Index, func() {}
	}
	idx, _, err := index.Open(opts.DataDir)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "zarah hook: index open skipped: %v\n", err)
		return nil, func() {}
	}
	return idx, func() { _ = idx.Close() }
}

// SessionEnd flushes explicit distilled events, compacts state.md, refreshes
// the derived SQLite FTS5 index, optionally captures a handoff snapshot, and
// drains the offline spool without ever blocking agent shutdown.
func SessionEnd(ctx context.Context, opts Options, projectOverride string, stdin io.Reader) (EndOutput, error) {
	opts = normalizeOptions(opts)
	now := opts.Now().UTC()

	in, err := ParseHookInput(stdin)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "zarah hook: ignoring malformed stdin JSON: %v\n", err)
	}

	dir := resolveTargetDir(projectOverride, in)
	id, err := projectid.Resolve(dir, opts.DataDir)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "zarah hook: project resolution skipped: %v\n", err)
		return EndOutput{}, nil
	}

	out := EndOutput{RepoID: id.RepoID}
	idx, closeIdx := openOrReuseIndex(opts)
	defer closeIdx()

	for _, evIn := range in.Events {
		res, appErr := opts.Store.Append(memory.AppendRequest{
			RepoID:    id.RepoID,
			RemoteURL: id.RemoteURL,
			Type:      evIn.Type,
			Content:   evIn.Content,
			Tags:      evIn.Tags,
			MachineID: opts.MachineID,
			Now:       now,
		})
		if appErr != nil {
			fmt.Fprintf(opts.Stderr, "zarah hook: skipped event: %v\n", appErr)
			continue
		}
		if res.Deduplicated {
			out.Deduplicated++
			continue
		}
		out.Appended++
		if res.Compaction.Compacted {
			out.Compacted = true
			out.Evicted += res.Compaction.EvictedCount
		}
		out.TokenEstimate = res.Compaction.TokenEstimate
		if idx != nil && !idx.NeedsRebuild() {
			if upErr := idx.UpsertEvent(ctx, res.Event, res.LogPath); upErr != nil {
				fmt.Fprintf(opts.Stderr, "zarah hook: index upsert skipped: %v\n", upErr)
			}
		}
		if opts.Sync.OnAppend != nil {
			if eqErr := opts.Sync.OnAppend(res.Event, id.RemoteURL); eqErr != nil {
				fmt.Fprintf(opts.Stderr, "zarah hook: spool enqueue skipped: %v\n", eqErr)
			}
		}
	}

	if report, _, cErr := opts.Store.CompactProject(id.RepoID, now); cErr != nil {
		fmt.Fprintf(opts.Stderr, "zarah hook: compaction skipped: %v\n", cErr)
	} else {
		if report.Compacted {
			out.Compacted = true
			out.Evicted += report.EvictedCount
		}
		out.TokenEstimate = report.TokenEstimate
	}

	if idx != nil {
		if idx.NeedsRebuild() {
			if _, rErr := idx.RebuildAll(ctx); rErr != nil {
				fmt.Fprintf(opts.Stderr, "zarah hook: index rebuild skipped: %v\n", rErr)
			}
		} else {
			if _, sErr := idx.SyncIncremental(ctx); sErr != nil {
				fmt.Fprintf(opts.Stderr, "zarah hook: index sync skipped: %v\n", sErr)
			}
		}
	}

	if opts.Handoff.CaptureHandoff != nil {
		if hErr := opts.Handoff.CaptureHandoff(ctx, id.RepoID, id.RootDir, opts.AgentHint); hErr != nil {
			fmt.Fprintf(opts.Stderr, "zarah hook: handoff capture skipped: %v\n", hErr)
		}
	}

	if opts.Sync.PushHandoff != nil {
		pushCtx, cancel := context.WithTimeout(ctx, opts.Sync.Timeout)
		if pErr := opts.Sync.PushHandoff(pushCtx, id.RepoID); pErr != nil {
			fmt.Fprintf(opts.Stderr, "zarah hook: handoff push skipped: %v\n", pErr)
		}
		cancel()
	}

	if opts.Sync.DrainSpool != nil {
		drainCtx, cancel := context.WithTimeout(ctx, opts.Sync.Timeout)
		synced, pending, dErr := opts.Sync.DrainSpool(drainCtx)
		cancel()
		out.Synced = synced
		out.SpoolPending = pending
		if dErr != nil {
			fmt.Fprintf(opts.Stderr, "zarah hook: spool drain skipped: %v\n", dErr)
		}
	}

	return out, nil
}
