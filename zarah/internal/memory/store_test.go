package memory

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func TestConcurrentAppendsNoCorruption(t *testing.T) {
	store := NewStore(t.TempDir(), DefaultCompactionConfig(), 0)
	repoID := "zarah-111111111111"
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)

	phrases := []string{
		"alpha parser module validates grammar rules cleanly",
		"bravo scheduler dispatches background workers reliably",
		"charlie gateway throttles bursty webhook requests safely",
		"delta cache evicts stale entries deterministically",
		"echo compressor shrinks snapshot payloads rapidly",
		"foxtrot indexer tokenizes unicode identifiers accurately",
		"golf resolver normalizes ssh remote endpoints consistently",
		"hotel verifier checks checksum integrity strictly",
		"india logger formats chronological entries uniformly",
		"juliet linker bundles static binaries cleanly",
		"kilo monitor exports latency histograms periodically",
		"lima router rejects traversal path segments strictly",
		"mike signer enforces constant time comparisons",
		"november merger resolves concurrent edits deterministically",
		"oscar planner splits migration steps atomically",
		"papa watcher debounces filesystem notifications smoothly",
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, err := store.Append(AppendRequest{
				RepoID:    repoID,
				RemoteURL: "github.com/carlosrabelo/zarah",
				Type:      EventDecision,
				Content:   phrases[idx],
				Tags:      []string{"concurrent"},
				MachineID: fmt.Sprintf("worker-%02d", idx),
				Now:       now.Add(time.Duration(idx) * time.Second),
			})
			if err != nil {
				errs <- err
				return
			}
			if res.Deduplicated {
				errs <- fmt.Errorf("worker %d unexpectedly deduplicated %q", idx, phrases[idx])
			}
		}(i)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent append failed: %v", err)
	}

	doc, exists, err := store.LoadState(repoID)
	if err != nil || !exists {
		t.Fatalf("load state failed (exists=%v): %v", exists, err)
	}
	if len(doc.Decisions) != workers {
		t.Fatalf("expected %d decisions in state.md, got %d", workers, len(doc.Decisions))
	}

	events, err := store.LoadAllEvents(repoID)
	if err != nil {
		t.Fatalf("load all events: %v", err)
	}
	if len(events) != workers {
		t.Fatalf("expected %d logged events, got %d", workers, len(events))
	}

	raw, err := os.ReadFile(store.StatePath(repoID))
	if err != nil {
		t.Fatalf("read state.md: %v", err)
	}
	if EstimateTokens(raw) > DefaultCompactionConfig().TokenBudget {
		t.Fatalf("state.md exceeds default token budget: %d > %d", EstimateTokens(raw), DefaultCompactionConfig().TokenBudget)
	}
}

func TestAtomicStateWriteLeavesNoTmpFiles(t *testing.T) {
	store := NewStore(t.TempDir(), DefaultCompactionConfig(), 0)
	repoID := "zarah-222222222222"
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)

	for i := 0; i < 5; i++ {
		_, err := store.Append(AppendRequest{
			RepoID:    repoID,
			Type:      EventWIP,
			Content:   fmt.Sprintf("unique atomic write iteration %c payload", 'a'+i),
			MachineID: "dev-box",
			Now:       now.Add(time.Duration(i) * time.Minute),
		})
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	entries, err := os.ReadDir(store.ProjectDir(repoID))
	if err != nil {
		t.Fatalf("readdir project dir: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.Contains(name, ".tmp") || strings.HasPrefix(name, ".state-") {
			t.Fatalf("unexpected temporary file left in project dir: %s", name)
		}
	}
}

func TestGlobalScopeUsesGlobalTokenBudget(t *testing.T) {
	cfg := DefaultCompactionConfig()
	store := NewStore(t.TempDir(), cfg, 0)
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)

	words := []string{
		"architecture", "benchmark", "compilation", "determinism",
		"encryption", "filesystem", "governance", "heuristics",
	}
	for i, w := range words {
		pad := strings.Repeat(w+" ", 35)
		_, err := store.Append(AppendRequest{
			RepoID:    projectid.GlobalRepoID,
			Type:      EventDecision,
			Content:   pad,
			MachineID: "dev-box",
			Now:       now.Add(time.Duration(i) * time.Minute),
		})
		if err != nil {
			t.Fatalf("append global %d: %v", i, err)
		}
	}

	doc, exists, err := store.LoadState(projectid.GlobalRepoID)
	if err != nil || !exists {
		t.Fatalf("load _global state (exists=%v): %v", exists, err)
	}
	if doc.Frontmatter.TokenBudget != cfg.GlobalTokenBudget {
		t.Fatalf("expected global token budget %d, got %d", cfg.GlobalTokenBudget, doc.Frontmatter.TokenBudget)
	}

	raw, err := os.ReadFile(store.StatePath(projectid.GlobalRepoID))
	if err != nil {
		t.Fatalf("read _global state.md: %v", err)
	}
	if EstimateTokens(raw) > cfg.GlobalTokenBudget {
		t.Fatalf("_global state.md exceeds budget: %d > %d", EstimateTokens(raw), cfg.GlobalTokenBudget)
	}
}

func TestValidationRejectsOversizeAndBadTags(t *testing.T) {
	dataDir := t.TempDir()
	store := NewStore(dataDir, DefaultCompactionConfig(), 0)
	validRepo := "zarah-333333333333"

	cases := []struct {
		name string
		req  AppendRequest
	}{
		{
			name: "oversize content",
			req:  AppendRequest{RepoID: validRepo, Type: EventDecision, Content: strings.Repeat("a", MaxEventContentBytes+1)},
		},
		{
			name: "empty content",
			req:  AppendRequest{RepoID: validRepo, Type: EventDecision, Content: "   "},
		},
		{
			name: "invalid event type",
			req:  AppendRequest{RepoID: validRepo, Type: EventType("NOTE"), Content: "valid body"},
		},
		{
			name: "too many tags",
			req:  AppendRequest{RepoID: validRepo, Type: EventDecision, Content: "valid body", Tags: []string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9"}},
		},
		{
			name: "malformed tag",
			req:  AppendRequest{RepoID: validRepo, Type: EventDecision, Content: "valid body", Tags: []string{"-bad-tag"}},
		},
		{
			name: "invalid supersedes",
			req:  AppendRequest{RepoID: validRepo, Type: EventDecision, Content: "valid body", Supersedes: "not-a-uuidv7"},
		},
		{
			name: "path traversal repo id",
			req:  AppendRequest{RepoID: "../escape", Type: EventDecision, Content: "valid body"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := store.Append(tc.req)
			var valErr *ValidationError
			if !errors.As(err, &valErr) {
				t.Fatalf("expected *ValidationError, got %T: %v", err, err)
			}
		})
	}

	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("readdir dataDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no files created on validation failures, found %d entries", len(entries))
	}
}

func TestStoreAppendDedupForceExactAndCompact(t *testing.T) {
	store := NewStore(t.TempDir(), DefaultCompactionConfig(), 0)
	repoID := "zarah-444444444444"
	day1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	first, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventWIP,
		Content:   "Implement advisory flock locking for markdown store",
		MachineID: "m1",
		Now:       day1,
	})
	if err != nil || first.Deduplicated {
		t.Fatalf("first append failed (dedup=%v): %v", first.Deduplicated, err)
	}

	dup, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventWIP,
		Content:   "implement advisory flock locking for markdown store!",
		MachineID: "m1",
		Now:       day1.Add(time.Minute),
	})
	if err != nil || !dup.Deduplicated || dup.MatchedID != first.Event.ID.String() {
		t.Fatalf("expected dedup match %s, got dedup=%v matched=%s err=%v", first.Event.ID, dup.Deduplicated, dup.MatchedID, err)
	}

	forced, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventWIP,
		Content:   "implement advisory flock locking for markdown store!",
		MachineID: "m1",
		Force:     true,
		Now:       day1.Add(2 * time.Minute),
	})
	if err != nil || forced.Deduplicated {
		t.Fatalf("expected force append to bypass dedup (dedup=%v): %v", forced.Deduplicated, err)
	}

	exactID, err := uuidv7.New()
	if err != nil {
		t.Fatalf("generate uuidv7: %v", err)
	}
	exactEv := Event{
		ID:        exactID,
		RepoID:    repoID,
		Type:      EventDecision,
		Content:   "Preserve exact remote identifiers during replication",
		Tags:      []string{"sync"},
		Timestamp: day2,
		MachineID: "remote-node",
	}
	deduped, _, err := store.AppendExactEvent(exactEv, "github.com/carlosrabelo/zarah", day1.Add(3*time.Minute))
	if err != nil || deduped {
		t.Fatalf("first AppendExactEvent failed (dedup=%v): %v", deduped, err)
	}
	deduped, _, err = store.AppendExactEvent(exactEv, "github.com/carlosrabelo/zarah", day1.Add(3*time.Minute))
	if err != nil || !deduped {
		t.Fatalf("repeated AppendExactEvent should be idempotent (dedup=%v): %v", deduped, err)
	}

	events, err := store.LoadAllEvents(repoID)
	if err != nil {
		t.Fatalf("LoadAllEvents: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 logged events (first + forced + exact), got %d", len(events))
	}
	if events[2].ID != exactID || events[2].MachineID != "remote-node" || !events[2].Timestamp.Equal(day2) {
		t.Fatalf("exact event metadata mismatch: %+v", events[2])
	}

	report, doc, err := store.CompactProject(repoID, day2)
	if err != nil {
		t.Fatalf("CompactProject: %v", err)
	}
	if report.EvictedCount != 2 {
		t.Fatalf("expected 2 expired WIP events evicted, got %d (%v)", report.EvictedCount, report.EvictedIDs)
	}
	if len(doc.CurrentAndNext) != 0 || len(doc.Decisions) != 1 {
		t.Fatalf("unexpected post-compact state: wip/next=%d decisions=%d", len(doc.CurrentAndNext), len(doc.Decisions))
	}
}

func TestStoreRejectsInvalidMachineID(t *testing.T) {
	store := NewStore(t.TempDir(), DefaultCompactionConfig(), 0)
	for _, mid := range []string{"host a", "bad\nid", "a=b", "x-->", "UPPER"} {
		t.Run(mid, func(t *testing.T) {
			_, err := store.Append(AppendRequest{
				RepoID:    "zarah-555555555555",
				Type:      EventDecision,
				Content:   "valid content",
				MachineID: mid,
			})
			var valErr *ValidationError
			if !errors.As(err, &valErr) {
				t.Fatalf("expected *ValidationError for machine_id %q, got %T: %v", mid, err, err)
			}
		})
	}
}

func TestStoreAppendSingleRevisionIncrementOnEviction(t *testing.T) {
	cfg := DefaultCompactionConfig()
	cfg.MaxWIP = 1
	store := NewStore(t.TempDir(), cfg, 0)
	repoID := "zarah-666666666666"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	first, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventWIP,
		Content:   "first distinct wip item about parser",
		MachineID: "m1",
		Now:       now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Revision != 1 {
		t.Fatalf("first revision = %d, want 1", first.Revision)
	}

	second, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventWIP,
		Content:   "second unrelated wip item about networking",
		MachineID: "m1",
		Now:       now.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Compaction.Compacted || second.Compaction.EvictedCount != 1 {
		t.Fatalf("expected eviction on second append, got %+v", second.Compaction)
	}
	if second.Revision != 2 {
		t.Fatalf("second revision = %d, want 2 (no double increment)", second.Revision)
	}
}

func TestAppendExactEventLogsOnLexicalMatch(t *testing.T) {
	store := NewStore(t.TempDir(), DefaultCompactionConfig(), 0.85)
	repoID := "zarah-777777777777"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	_, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventDecision,
		Content:   "Use pure Go sqlite fts5 driver modernc for static linux builds.",
		MachineID: "local-box",
		Now:       now,
	})
	if err != nil {
		t.Fatal(err)
	}

	remoteID, err := uuidv7.New()
	if err != nil {
		t.Fatal(err)
	}
	deduped, _, err := store.AppendExactEvent(Event{
		ID:        remoteID,
		RepoID:    repoID,
		Type:      EventDecision,
		Content:   "Use pure Go sqlite fts5 driver modernc for static builds.",
		Timestamp: now.Add(time.Minute),
		MachineID: "remote-box",
	}, "", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("AppendExactEvent error: %v", err)
	}
	if deduped {
		t.Fatalf("expected deduped=false for unseen remote event ID")
	}

	events, err := store.LoadAllEvents(repoID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("expected both events in log for server parity, got %d", len(events))
	}
	doc, ok, err := store.LoadState(repoID)
	if err != nil || !ok {
		t.Fatalf("LoadState ok=%v err=%v", ok, err)
	}
	if len(doc.Decisions) != 1 {
		t.Fatalf("expected state.md to stay deduplicated with 1 decision, got %d", len(doc.Decisions))
	}
}
