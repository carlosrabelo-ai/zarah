package server

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/gitrepo"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/syncclient"
)

type reconciler struct {
	store        *memory.Store
	idx          *index.Index
	commitWorker *gitrepo.CommitWorker
	now          func() time.Time

	mu        sync.Mutex
	repoLocks map[string]*sync.Mutex
}

func newReconciler(store *memory.Store, idx *index.Index, cw *gitrepo.CommitWorker, now func() time.Time) *reconciler {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &reconciler{
		store:        store,
		idx:          idx,
		commitWorker: cw,
		now:          now,
		repoLocks:    make(map[string]*sync.Mutex),
	}
}

func (r *reconciler) lockForRepo(repoID string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.repoLocks[repoID]
	if !ok {
		m = &sync.Mutex{}
		r.repoLocks[repoID] = m
	}
	return m
}

type indexedEvent struct {
	idx int
	ev  spool.SpoolEvent
}

// ApplyBatch validates events, groups valid ones by repo_id, and processes each
// repository sequentially in ascending alphabetical order to prevent deadlocks.
func (r *reconciler) ApplyBatch(ctx context.Context, events []spool.SpoolEvent) ([]syncclient.EventResult, map[string]uint64, error) {
	results := make([]syncclient.EventResult, len(events))
	revisions := make(map[string]uint64)
	groups := make(map[string][]indexedEvent)

	for i, ev := range events {
		if err := spool.ValidateEvent(ev); err != nil {
			results[i] = syncclient.EventResult{
				EventID: ev.EventID,
				Status:  "rejected",
				Error:   err.Error(),
			}
			continue
		}
		groups[ev.RepoID] = append(groups[ev.RepoID], indexedEvent{idx: i, ev: ev})
	}

	repoIDs := make([]string, 0, len(groups))
	for repoID := range groups {
		repoIDs = append(repoIDs, repoID)
	}
	sort.Strings(repoIDs)

	for _, repoID := range repoIDs {
		rev, err := r.applyRepoGroup(ctx, repoID, groups[repoID], results)
		if err != nil {
			return nil, nil, err
		}
		revisions[repoID] = rev
	}
	return results, revisions, nil
}

func (r *reconciler) applyRepoGroup(ctx context.Context, repoID string, items []indexedEvent, results []syncclient.EventResult) (uint64, error) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].ev.EventID != items[j].ev.EventID {
			return items[i].ev.EventID < items[j].ev.EventID
		}
		if items[i].ev.MachineID != items[j].ev.MachineID {
			return items[i].ev.MachineID < items[j].ev.MachineID
		}
		return items[i].idx < items[j].idx
	})

	rmu := r.lockForRepo(repoID)
	rmu.Lock()
	defer rmu.Unlock()

	now := r.now().UTC()
	var finalRev uint64

	type appliedRecord struct {
		ev      memory.Event
		logPath string
	}
	var appliedRecords []appliedRecord

	err := r.store.WithLock(repoID, func() error {
		doc, exists, err := r.store.LoadState(repoID)
		if err != nil {
			return err
		}
		prevRev := doc.Frontmatter.Revision
		remoteURL := doc.Frontmatter.RemoteURL
		if !exists {
			doc = memory.StateDoc{
				Frontmatter: memory.StateFrontmatter{
					SchemaVersion: memory.SchemaVersion,
					RepoID:        repoID,
					TokenBudget:   r.store.CompactionConfig().TokenBudget,
				},
			}
			if repoID == "_global" {
				doc.Frontmatter.TokenBudget = r.store.CompactionConfig().GlobalTokenBudget
			}
		}

		allEvents, err := r.store.LoadAllEvents(repoID)
		if err != nil {
			return err
		}
		existingIDs := make(map[string]struct{}, len(allEvents))
		highestExistingID := ""
		for _, e := range allEvents {
			idStr := e.ID.String()
			existingIDs[idStr] = struct{}{}
			if idStr > highestExistingID {
				highestExistingID = idStr
			}
		}

		needsFullReduce := false
		for _, item := range items {
			evID := item.ev.EventID
			if _, seen := existingIDs[evID]; seen {
				results[item.idx] = syncclient.EventResult{EventID: evID, Status: "duplicate"}
				continue
			}
			if r.idx != nil {
				has, hErr := r.idx.HasEvent(ctx, evID)
				if hErr != nil {
					return hErr
				}
				if has {
					existingIDs[evID] = struct{}{}
					results[item.idx] = syncclient.EventResult{EventID: evID, Status: "duplicate"}
					continue
				}
			}

			memEv, err := item.ev.ToMemoryEvent()
			if err != nil {
				results[item.idx] = syncclient.EventResult{EventID: evID, Status: "rejected", Error: err.Error()}
				continue
			}
			if remoteURL == "" && item.ev.RemoteURL != "" {
				remoteURL = item.ev.RemoteURL
				doc.Frontmatter.RemoteURL = remoteURL
			}

			logPath := r.store.LogPathForTime(repoID, memEv.Timestamp)
			if err := memory.AppendLogEntry(logPath, memEv); err != nil {
				return err
			}
			if highestExistingID != "" && evID < highestExistingID {
				needsFullReduce = true
			} else {
				highestExistingID = evID
			}
			existingIDs[evID] = struct{}{}
			allEvents = append(allEvents, memEv)
			appliedRecords = append(appliedRecords, appliedRecord{ev: memEv, logPath: logPath})
			results[item.idx] = syncclient.EventResult{EventID: evID, Status: "applied"}
		}

		if len(appliedRecords) == 0 {
			finalRev = prevRev
			return nil
		}

		targetRev := prevRev + 1
		if needsFullReduce {
			doc = memory.Reduce(repoID, remoteURL, allEvents, now, r.store.CompactionConfig(), r.store.DedupThreshold())
			memory.CompactAtRevision(&doc, targetRev, now, r.store.CompactionConfig())
		} else {
			for _, rec := range appliedRecords {
				memory.ApplyEventToState(&doc, rec.ev, r.store.DedupThreshold())
			}
			memory.CompactAtRevision(&doc, targetRev, now, r.store.CompactionConfig())
		}
		if _, err := r.store.WriteStateAtomic(doc); err != nil {
			return err
		}
		finalRev = doc.Frontmatter.Revision
		return nil
	})
	if err != nil {
		return 0, err
	}

	if len(appliedRecords) > 0 {
		if r.idx != nil {
			if r.idx.NeedsRebuild() {
				if _, err := r.idx.RebuildAll(ctx); err != nil {
					return 0, err
				}
			} else {
				for _, rec := range appliedRecords {
					if err := r.idx.UpsertEvent(ctx, rec.ev, rec.logPath); err != nil {
						return 0, err
					}
				}
				if err := r.idx.UpsertStateFile(ctx, repoID); err != nil {
					return 0, err
				}
			}
		}
		if r.commitWorker != nil {
			r.commitWorker.MarkDirty(repoID, len(appliedRecords))
		}
	}

	return finalRev, nil
}
