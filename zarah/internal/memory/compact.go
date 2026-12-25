package memory

import (
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

// EstimateTokens returns the conservative UTF-8 byte-based token estimate.
func EstimateTokens(rendered []byte) int {
	return (len(rendered) + 3) / 4
}

func parseItemTime(ts string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, ts)
	if err == nil {
		return t.UTC(), true
	}
	t, err = time.Parse(time.RFC3339Nano, ts)
	if err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func filterTTL(items []StateItem, cutoff time.Time, evicted *[]string) []StateItem {
	kept := make([]StateItem, 0, len(items))
	for _, item := range items {
		if t, ok := parseItemTime(item.Timestamp); ok && t.Before(cutoff) {
			*evicted = append(*evicted, item.ID)
			continue
		}
		kept = append(kept, item)
	}
	return kept
}

func filterExpiredAt(items []StateItem, now time.Time, evicted *[]string) []StateItem {
	kept := make([]StateItem, 0, len(items))
	for _, item := range items {
		if item.ExpiresAt != "" {
			if exp, ok := parseItemTime(item.ExpiresAt); ok && !exp.After(now) {
				*evicted = append(*evicted, item.ID)
				continue
			}
		}
		kept = append(kept, item)
	}
	return kept
}

func capFIFO(items []StateItem, maxItems int, evicted *[]string) []StateItem {
	sorted := sortItems(items)
	if len(sorted) <= maxItems {
		return sorted
	}
	drop := len(sorted) - maxItems
	for i := 0; i < drop; i++ {
		*evicted = append(*evicted, sorted[i].ID)
	}
	return sorted[drop:]
}

func splitCurrentAndNext(items []StateItem) (wip, next []StateItem) {
	for _, item := range items {
		switch item.Type {
		case EventWIP:
			wip = append(wip, item)
		case EventNext:
			next = append(next, item)
		}
	}
	return wip, next
}

func evictOldestOfType(doc *StateDoc, target EventType) (string, bool) {
	switch target {
	case EventDecision:
		if len(doc.Decisions) == 0 {
			return "", false
		}
		sorted := sortItems(doc.Decisions)
		id := sorted[0].ID
		doc.Decisions = sorted[1:]
		return id, true
	case EventDeadEnd:
		if len(doc.DeadEnds) == 0 {
			return "", false
		}
		sorted := sortItems(doc.DeadEnds)
		id := sorted[0].ID
		doc.DeadEnds = sorted[1:]
		return id, true
	case EventWIP, EventNext:
		sorted := sortItems(doc.CurrentAndNext)
		for i, item := range sorted {
			if item.Type == target {
				id := item.ID
				doc.CurrentAndNext = append(sorted[:i], sorted[i+1:]...)
				return id, true
			}
		}
		return "", false
	default:
		return "", false
	}
}

func evictOneByPriority(doc *StateDoc) (string, bool) {
	for _, t := range []EventType{EventWIP, EventNext, EventDeadEnd, EventDecision} {
		if id, ok := evictOldestOfType(doc, t); ok {
			return id, true
		}
	}
	return "", false
}

func selectBudget(repoID string, cfg CompactionConfig) int {
	if repoID == projectid.GlobalRepoID {
		return cfg.GlobalTokenBudget
	}
	return cfg.TokenBudget
}

// Compact enforces TTL expiration, per-type FIFO caps, and the hard token budget
// on doc in place, bumping Revision once if any item is evicted.
func Compact(doc *StateDoc, now time.Time, cfg CompactionConfig) CompactionReport {
	return compactDoc(doc, now, cfg, true)
}

// CompactAtRevision sets doc.Frontmatter.Revision to revision before enforcing
// TTL expiration, FIFO caps, and the hard token budget so TokenEstimate always
// reflects the final revision width (for example crossing 9 -> 10).
func CompactAtRevision(doc *StateDoc, revision uint64, now time.Time, cfg CompactionConfig) CompactionReport {
	doc.Frontmatter.Revision = revision
	return compactDoc(doc, now, cfg, false)
}

func compactDoc(doc *StateDoc, now time.Time, cfg CompactionConfig, bumpOnEvict bool) CompactionReport {
	cfg = cfg.withDefaults()
	nowUTC := now.UTC()
	budget := selectBudget(doc.Frontmatter.RepoID, cfg)

	if doc.Frontmatter.SchemaVersion == 0 {
		doc.Frontmatter.SchemaVersion = SchemaVersion
	}
	doc.Frontmatter.TokenBudget = budget
	doc.Frontmatter.UpdatedAt = nowUTC.Format(time.RFC3339)

	var evicted []string
	bumped := false

	// Step 0: Per-event explicit expiration across all types.
	wip, next := splitCurrentAndNext(doc.CurrentAndNext)
	doc.Decisions = filterExpiredAt(doc.Decisions, nowUTC, &evicted)
	wip = filterExpiredAt(wip, nowUTC, &evicted)
	next = filterExpiredAt(next, nowUTC, &evicted)
	doc.DeadEnds = filterExpiredAt(doc.DeadEnds, nowUTC, &evicted)

	// Step 1: TTL expiration (WIP and DEAD_END only).
	wip = filterTTL(wip, nowUTC.AddDate(0, 0, -cfg.WIPTTLDays), &evicted)
	doc.DeadEnds = filterTTL(doc.DeadEnds, nowUTC.AddDate(0, 0, -cfg.DeadEndTTLDays), &evicted)

	// Step 2: Per-type FIFO caps.
	wip = capFIFO(wip, cfg.MaxWIP, &evicted)
	next = capFIFO(next, cfg.MaxNext, &evicted)
	doc.DeadEnds = capFIFO(doc.DeadEnds, cfg.MaxDeadEnds, &evicted)
	doc.Decisions = capFIFO(doc.Decisions, cfg.MaxDecisions, &evicted)

	if bumpOnEvict && len(evicted) > 0 {
		doc.Frontmatter.Revision++
		bumped = true
	}

	merged := make([]StateItem, 0, len(wip)+len(next))
	merged = append(merged, wip...)
	merged = append(merged, next...)
	doc.CurrentAndNext = sortItems(merged)

	// Step 3: Hard token ceiling with fixed-point TokenEstimate convergence.
	for {
		doc.Frontmatter.Counts = ComputeCounts(*doc)
		rendered, err := RenderState(*doc)
		if err != nil {
			break
		}

		// Converge TokenEstimate against actual rendered byte length.
		for range 4 {
			est := EstimateTokens(rendered)
			if doc.Frontmatter.TokenEstimate == est {
				break
			}
			doc.Frontmatter.TokenEstimate = est
			rendered, err = RenderState(*doc)
			if err != nil {
				break
			}
		}
		if err != nil {
			break
		}

		est := EstimateTokens(rendered)
		if est <= budget {
			doc.Frontmatter.TokenEstimate = est
			break
		}

		id, ok := evictOneByPriority(doc)
		if !ok {
			doc.Frontmatter.TokenEstimate = est
			break
		}
		evicted = append(evicted, id)
		if bumpOnEvict && !bumped {
			doc.Frontmatter.Revision++
			bumped = true
		}
	}

	doc.Frontmatter.Counts = ComputeCounts(*doc)

	return CompactionReport{
		Compacted:     len(evicted) > 0,
		EvictedCount:  len(evicted),
		EvictedIDs:    evicted,
		TokenEstimate: doc.Frontmatter.TokenEstimate,
	}
}
