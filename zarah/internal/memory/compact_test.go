package memory

import (
	"bytes"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func makeItem(t *testing.T, gen *uuidv7.Generator, evType EventType, ts time.Time, content string) StateItem {
	t.Helper()
	id, err := gen.Next()
	if err != nil {
		t.Fatalf("generate uuidv7: %v", err)
	}
	return StateItem{
		ID:          id.String(),
		Timestamp:   ts.UTC().Format(time.RFC3339),
		Type:        evType,
		Content:     content,
		ContentHash: ComputeContentHash(evType, content),
	}
}

func makeEvent(t *testing.T, gen *uuidv7.Generator, repoID string, evType EventType, ts time.Time, machine, content, supersedes string) Event {
	t.Helper()
	id, err := gen.Next()
	if err != nil {
		t.Fatalf("generate uuidv7: %v", err)
	}
	return Event{
		ID:          id,
		RepoID:      repoID,
		Type:        evType,
		Content:     content,
		Timestamp:   ts.UTC(),
		MachineID:   machine,
		ContentHash: ComputeContentHash(evType, content),
		Supersedes:  supersedes,
	}
}

func TestTTLExpirationWIPAndDeadEnd(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	gen := uuidv7.NewGenerator(func() time.Time { return now }, nil)

	oldWIP := makeItem(t, gen, EventWIP, now.AddDate(0, 0, -15), "expired wip item")
	freshWIP := makeItem(t, gen, EventWIP, now.AddDate(0, 0, -14), "boundary fresh wip item")
	oldNext := makeItem(t, gen, EventNext, now.AddDate(-1, 0, 0), "very old next item must stay")
	oldDead := makeItem(t, gen, EventDeadEnd, now.AddDate(0, 0, -91), "expired dead end item")
	freshDead := makeItem(t, gen, EventDeadEnd, now.AddDate(0, 0, -90), "boundary fresh dead end item")
	oldDecision := makeItem(t, gen, EventDecision, now.AddDate(-2, 0, 0), "old decision must stay")

	doc := StateDoc{
		Frontmatter: StateFrontmatter{
			SchemaVersion: SchemaVersion,
			RepoID:        "zarah-000000000001",
			Revision:      3,
		},
		Decisions:      []StateItem{oldDecision},
		CurrentAndNext: []StateItem{oldWIP, freshWIP, oldNext},
		DeadEnds:       []StateItem{oldDead, freshDead},
	}

	report := Compact(&doc, now, DefaultCompactionConfig())

	if !report.Compacted {
		t.Fatalf("expected Compacted=true")
	}
	if report.EvictedCount != 2 {
		t.Fatalf("expected 2 evicted items, got %d (%v)", report.EvictedCount, report.EvictedIDs)
	}
	if !slices.Contains(report.EvictedIDs, oldWIP.ID) || !slices.Contains(report.EvictedIDs, oldDead.ID) {
		t.Fatalf("expected old WIP and old DEAD_END evicted, got %v", report.EvictedIDs)
	}
	if len(doc.Decisions) != 1 || doc.Decisions[0].ID != oldDecision.ID {
		t.Fatalf("expected old DECISION to be preserved")
	}
	if len(doc.DeadEnds) != 1 || doc.DeadEnds[0].ID != freshDead.ID {
		t.Fatalf("expected fresh DEAD_END to be preserved")
	}
	if len(doc.CurrentAndNext) != 2 {
		t.Fatalf("expected 2 CurrentAndNext items (fresh WIP + old NEXT), got %d", len(doc.CurrentAndNext))
	}
	if doc.Frontmatter.Revision != 4 {
		t.Fatalf("expected revision 4, got %d", doc.Frontmatter.Revision)
	}
	if doc.Frontmatter.UpdatedAt != now.Format(time.RFC3339) {
		t.Fatalf("expected updated_at %s, got %s", now.Format(time.RFC3339), doc.Frontmatter.UpdatedAt)
	}
}

func TestFIFOCapsPerType(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	gen := uuidv7.NewGenerator(func() time.Time { return now }, nil)

	cfg := DefaultCompactionConfig()
	cfg.TokenBudget = 10000 // isolate FIFO caps from token ceiling

	doc := StateDoc{
		Frontmatter: StateFrontmatter{
			SchemaVersion: SchemaVersion,
			RepoID:        "zarah-000000000002",
			Revision:      1,
		},
	}

	var wantEvicted []string
	// Insert 12 WIP (cap 10), oldest 2 dropped.
	for i := 0; i < 12; i++ {
		item := makeItem(t, gen, EventWIP, now.Add(-time.Duration(12-i)*time.Minute), fmt.Sprintf("wip entry %d", i))
		doc.CurrentAndNext = append(doc.CurrentAndNext, item)
		if i < 2 {
			wantEvicted = append(wantEvicted, item.ID)
		}
	}
	// Insert 12 NEXT (cap 10) with identical timestamps to verify ID tie-breaking.
	sameTS := now.Add(-time.Minute)
	for i := 0; i < 12; i++ {
		item := makeItem(t, gen, EventNext, sameTS, fmt.Sprintf("next entry %d", i))
		doc.CurrentAndNext = append(doc.CurrentAndNext, item)
		if i < 2 {
			wantEvicted = append(wantEvicted, item.ID)
		}
	}
	// Insert 17 DEAD_END (cap 15).
	for i := 0; i < 17; i++ {
		item := makeItem(t, gen, EventDeadEnd, now.Add(-time.Duration(17-i)*time.Minute), fmt.Sprintf("dead end entry %d", i))
		doc.DeadEnds = append(doc.DeadEnds, item)
		if i < 2 {
			wantEvicted = append(wantEvicted, item.ID)
		}
	}
	// Insert 27 DECISION (cap 25).
	for i := 0; i < 27; i++ {
		item := makeItem(t, gen, EventDecision, now.Add(-time.Duration(27-i)*time.Minute), fmt.Sprintf("decision entry %d", i))
		doc.Decisions = append(doc.Decisions, item)
		if i < 2 {
			wantEvicted = append(wantEvicted, item.ID)
		}
	}

	report := Compact(&doc, now, cfg)

	if report.EvictedCount != len(wantEvicted) {
		t.Fatalf("expected %d evicted items, got %d", len(wantEvicted), report.EvictedCount)
	}
	for _, id := range wantEvicted {
		if !slices.Contains(report.EvictedIDs, id) {
			t.Errorf("expected evicted ID %s missing from %v", id, report.EvictedIDs)
		}
	}

	counts := ComputeCounts(doc)
	if counts.WIP != cfg.MaxWIP || counts.Next != cfg.MaxNext || counts.DeadEnds != cfg.MaxDeadEnds || counts.Decisions != cfg.MaxDecisions {
		t.Fatalf("unexpected counts after FIFO compaction: %+v", counts)
	}
}

func TestHardTokenBudgetEvictionOrder(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	gen := uuidv7.NewGenerator(func() time.Time { return now }, nil)

	pad := strings.Repeat("x", 320)
	wip1 := makeItem(t, gen, EventWIP, now.Add(-4*time.Minute), "wip1 "+pad)
	wip2 := makeItem(t, gen, EventWIP, now.Add(-3*time.Minute), "wip2 "+pad)
	next1 := makeItem(t, gen, EventNext, now.Add(-4*time.Minute), "next1 "+pad)
	dead1 := makeItem(t, gen, EventDeadEnd, now.Add(-4*time.Minute), "dead1 "+pad)
	dec1 := makeItem(t, gen, EventDecision, now.Add(-4*time.Minute), "dec1 "+pad)
	dec2 := makeItem(t, gen, EventDecision, now.Add(-3*time.Minute), "dec2 "+pad)

	cfg := DefaultCompactionConfig()
	cfg.TokenBudget = 320

	doc := StateDoc{
		Frontmatter: StateFrontmatter{
			SchemaVersion: SchemaVersion,
			RepoID:        "zarah-000000000003",
			Revision:      1,
		},
		Decisions:      []StateItem{dec1, dec2},
		CurrentAndNext: []StateItem{wip1, wip2, next1},
		DeadEnds:       []StateItem{dead1},
	}

	report := Compact(&doc, now, cfg)

	rendered, err := RenderState(doc)
	if err != nil {
		t.Fatalf("render state: %v", err)
	}
	actualTokens := EstimateTokens(rendered)
	if actualTokens > cfg.TokenBudget {
		t.Fatalf("rendered state exceeds budget: got %d tokens, budget %d", actualTokens, cfg.TokenBudget)
	}
	if doc.Frontmatter.TokenEstimate != actualTokens {
		t.Fatalf("frontmatter token_estimate %d != actual %d", doc.Frontmatter.TokenEstimate, actualTokens)
	}

	expectedPrefix := []string{wip1.ID, wip2.ID, next1.ID, dead1.ID}
	if len(report.EvictedIDs) < len(expectedPrefix) {
		t.Fatalf("expected at least %d evictions, got %v", len(expectedPrefix), report.EvictedIDs)
	}
	for i, wantID := range expectedPrefix {
		if report.EvictedIDs[i] != wantID {
			t.Fatalf("eviction[%d]: want %s, got %s (full: %v)", i, wantID, report.EvictedIDs[i], report.EvictedIDs)
		}
	}

	// Verify _global scope selects GlobalTokenBudget (default 500 tokens).
	globalDoc := StateDoc{
		Frontmatter: StateFrontmatter{
			SchemaVersion: SchemaVersion,
			RepoID:        projectid.GlobalRepoID,
			Revision:      1,
		},
	}
	for i := 0; i < 8; i++ {
		globalDoc.Decisions = append(globalDoc.Decisions, makeItem(t, gen, EventDecision, now.Add(-time.Duration(8-i)*time.Minute), fmt.Sprintf("global %d %s", i, pad)))
	}
	globalCfg := DefaultCompactionConfig()
	Compact(&globalDoc, now, globalCfg)

	globalRendered, err := RenderState(globalDoc)
	if err != nil {
		t.Fatalf("render global state: %v", err)
	}
	if globalDoc.Frontmatter.TokenBudget != globalCfg.GlobalTokenBudget {
		t.Fatalf("expected global token budget %d, got %d", globalCfg.GlobalTokenBudget, globalDoc.Frontmatter.TokenBudget)
	}
	if EstimateTokens(globalRendered) > globalCfg.GlobalTokenBudget {
		t.Fatalf("global rendered state exceeds budget: got %d > %d", EstimateTokens(globalRendered), globalCfg.GlobalTokenBudget)
	}
}

func TestReduceOrderIndependence(t *testing.T) {
	base := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	now := base.Add(2 * time.Hour)
	gen := uuidv7.NewGenerator(func() time.Time { return base }, nil)
	repoID := "zarah-000000000004"
	remote := "github.com/carlosrabelo/zarah"

	ev1 := makeEvent(t, gen, repoID, EventDecision, base.Add(1*time.Minute), "m1", "Use Go static binary for distribution", "")
	ev2 := makeEvent(t, gen, repoID, EventDecision, base.Add(2*time.Minute), "m2", "Use Go static binary for distribution!", "") // exact dup
	ev3 := makeEvent(t, gen, repoID, EventDecision, base.Add(3*time.Minute), "m1", "Use modernc sqlite for zero CGO builds", "")
	ev4 := makeEvent(t, gen, repoID, EventDecision, base.Add(4*time.Minute), "m2", "Use modernc.org sqlite pure Go driver", ev3.ID.String()) // supersedes ev3
	ev5 := makeEvent(t, gen, repoID, EventWIP, base.Add(5*time.Minute), "m1", "Implement deterministic compaction and reduce logic", "")
	ev6 := makeEvent(t, gen, repoID, EventNext, base.Add(6*time.Minute), "m2", "Add locked store and atomic writes", "")
	ev7 := makeEvent(t, gen, repoID, EventDeadEnd, base.Add(7*time.Minute), "m1", "Tried mattn go-sqlite3 which broke static builds", "")

	// Include duplicate Event.ID entries with identical IDs.
	events := []Event{ev1, ev2, ev3, ev4, ev5, ev6, ev7, ev1, ev4}
	cfg := DefaultCompactionConfig()

	baselineDoc := Reduce(repoID, remote, events, now, cfg, defaultDedupThreshold)
	baselineBytes, err := RenderState(baselineDoc)
	if err != nil {
		t.Fatalf("render baseline: %v", err)
	}

	// Verify reversed order matches baseline.
	rev := slices.Clone(events)
	slices.Reverse(rev)
	revBytes, err := RenderState(Reduce(repoID, remote, rev, now, cfg, defaultDedupThreshold))
	if err != nil {
		t.Fatalf("render reversed: %v", err)
	}
	if !bytes.Equal(baselineBytes, revBytes) {
		t.Fatalf("reversed Reduce output differs:\n--- baseline ---\n%s\n--- reversed ---\n%s", baselineBytes, revBytes)
	}

	// Verify 10 deterministic pseudo-random permutations match baseline.
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 10; i++ {
		perm := slices.Clone(events)
		rng.Shuffle(len(perm), func(a, b int) {
			perm[a], perm[b] = perm[b], perm[a]
		})
		gotBytes, err := RenderState(Reduce(repoID, remote, perm, now, cfg, defaultDedupThreshold))
		if err != nil {
			t.Fatalf("render permutation %d: %v", i, err)
		}
		if !bytes.Equal(baselineBytes, gotBytes) {
			t.Fatalf("permutation %d Reduce output differs:\n--- baseline ---\n%s\n--- got ---\n%s", i, baselineBytes, gotBytes)
		}
	}
}

func TestCompactAtRevisionCrossingNineToTen(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	gen := uuidv7.NewGenerator(func() time.Time { return now }, nil)
	cfg := DefaultCompactionConfig()
	cfg.TokenBudget = 200

	doc := StateDoc{
		Frontmatter: StateFrontmatter{
			SchemaVersion: SchemaVersion,
			RepoID:        "zarah-000000000009",
			Revision:      9,
		},
		Decisions: []StateItem{
			makeItem(t, gen, EventDecision, now.Add(-time.Minute), "decision entry keeping revision width aligned"),
		},
	}

	report := CompactAtRevision(&doc, 10, now, cfg)
	if doc.Frontmatter.Revision != 10 {
		t.Fatalf("expected revision 10, got %d", doc.Frontmatter.Revision)
	}
	rendered, err := RenderState(doc)
	if err != nil {
		t.Fatalf("RenderState: %v", err)
	}
	actualTokens := EstimateTokens(rendered)
	if actualTokens > cfg.TokenBudget {
		t.Fatalf("rendered state exceeds budget after 9->10 transition: %d > %d", actualTokens, cfg.TokenBudget)
	}
	if doc.Frontmatter.TokenEstimate != actualTokens || report.TokenEstimate != actualTokens {
		t.Fatalf("token_estimate mismatch: fm=%d report=%d actual=%d", doc.Frontmatter.TokenEstimate, report.TokenEstimate, actualTokens)
	}
}
