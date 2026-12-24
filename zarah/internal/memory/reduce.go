package memory

import (
	"sort"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

// Reduce purely and deterministically folds a set of events into a compacted
// StateDoc. Identical event sets in any arrival order yield identical output.
func Reduce(repoID, remoteURL string, events []Event, now time.Time, cfg CompactionConfig, dedupThreshold float64) StateDoc {
	sorted := make([]Event, len(events))
	copy(sorted, events)

	sort.Slice(sorted, func(i, j int) bool {
		if cmp := uuidv7.Compare(sorted[i].ID, sorted[j].ID); cmp != 0 {
			return cmp < 0
		}
		return sorted[i].MachineID < sorted[j].MachineID
	})

	doc := StateDoc{
		Frontmatter: StateFrontmatter{
			SchemaVersion: SchemaVersion,
			RepoID:        repoID,
			RemoteURL:     remoteURL,
			Revision:      1,
		},
	}

	var prevID uuidv7.ID
	hasPrev := false
	for _, ev := range sorted {
		if hasPrev && ev.ID == prevID {
			continue
		}
		prevID = ev.ID
		hasPrev = true
		ApplyEventToState(&doc, ev, dedupThreshold)
	}

	CompactAtRevision(&doc, 1, now, cfg)
	return doc
}
