package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func makeTestSpoolEvent(t *testing.T, repoID, machineID string, evType memory.EventType, content string, ts time.Time) spool.SpoolEvent {
	t.Helper()
	id, err := uuidv7.New()
	if err != nil {
		t.Fatalf("uuidv7.New: %v", err)
	}
	return spool.FromMemoryEvent(memory.Event{
		ID:        id,
		RepoID:    repoID,
		Type:      evType,
		Content:   content,
		Tags:      []string{"sync"},
		Timestamp: ts,
		MachineID: machineID,
	}, "github.com/example/demo")
}

func TestReconcilerOutOfOrderConvergenceAndDedup(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	idx, _, err := index.Open(dataDir)
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	defer idx.Close()

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	rec := newReconciler(store, idx, nil, func() time.Time { return now })

	repoID := "demo-000000000001"
	evOld := makeTestSpoolEvent(t, repoID, "machine-a", memory.EventDecision, "First older offline decision", now.Add(-2*time.Hour))
	time.Sleep(2 * time.Millisecond)
	evNew := makeTestSpoolEvent(t, repoID, "machine-b", memory.EventDecision, "Second newer online decision", now.Add(-1*time.Hour))
	invalid := spool.SpoolEvent{SchemaVersion: 99, EventID: "bad-id", RepoID: repoID}

	// Apply newer first plus an invalid event (invalid must not block valid).
	res1, revs1, err := rec.ApplyBatch(context.Background(), []spool.SpoolEvent{evNew, invalid})
	if err != nil {
		t.Fatalf("ApplyBatch 1: %v", err)
	}
	if res1[0].Status != "applied" || res1[1].Status != "rejected" || revs1[repoID] != 1 {
		t.Fatalf("unexpected res1=%+v revs1=%+v", res1, revs1)
	}

	// Apply older event out of order plus duplicate of evNew.
	res2, revs2, err := rec.ApplyBatch(context.Background(), []spool.SpoolEvent{evOld, evNew})
	if err != nil {
		t.Fatalf("ApplyBatch 2: %v", err)
	}
	if res2[0].Status != "applied" || res2[1].Status != "duplicate" || revs2[repoID] != 2 {
		t.Fatalf("unexpected res2=%+v revs2=%+v", res2, revs2)
	}

	// Verify converged state matches pure memory.Reduce().
	all, err := store.LoadAllEvents(repoID)
	if err != nil {
		t.Fatalf("LoadAllEvents: %v", err)
	}
	expected := memory.Reduce(repoID, "github.com/example/demo", all, now, store.CompactionConfig(), store.DedupThreshold())
	expected.Frontmatter.Revision = 2
	actual, ok, err := store.LoadState(repoID)
	if err != nil || !ok {
		t.Fatalf("LoadState: ok=%v err=%v", ok, err)
	}
	expBytes, _ := memory.RenderState(expected)
	actBytes, _ := memory.RenderState(actual)
	if string(expBytes) != string(actBytes) {
		t.Fatalf("converged state mismatch:\nGOT:\n%s\nWANT:\n%s", string(actBytes), string(expBytes))
	}
}

func TestReconcilerTargetsSingleRepo(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	idx, _, err := index.Open(dataDir)
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	defer idx.Close()
	if _, err := idx.RebuildAll(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Place a malformed log in an unrelated repo; SyncIncremental would fail on it.
	badLogDir := filepath.Join(dataDir, "projects", "repob-000000000002", "log")
	if err := os.MkdirAll(badLogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badLogDir, "2026-12-24.md"), []byte("<!-- zarah:event id=broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	rec := newReconciler(store, idx, nil, func() time.Time { return now })
	ev := makeTestSpoolEvent(t, "repoa-000000000001", "machine-a", memory.EventDecision, "Targeted update keyword pelican", now)
	res, _, err := rec.ApplyBatch(context.Background(), []spool.SpoolEvent{ev})
	if err != nil {
		t.Fatalf("ApplyBatch failed due to unrelated repo: %v", err)
	}
	if res[0].Status != "applied" {
		t.Fatalf("expected applied, got %+v", res[0])
	}
	hits, err := idx.Search(context.Background(), index.SearchRequest{Query: "pelican", RepoID: "repoa-000000000001"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("expected targeted hit for repoA, got %+v err=%v", hits, err)
	}
}

func TestReconcilerAppliesRetractAndExpiration(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	idx, _, err := index.Open(dataDir)
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	defer idx.Close()

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	rec := newReconciler(store, idx, nil, func() time.Time { return now })
	const repoID = "demo-000000000001"

	idTarget, _ := uuidv7.New()
	evTarget := spool.FromMemoryEvent(memory.Event{
		ID:        idTarget,
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Decision to retract remotely",
		Timestamp: now.Add(-2 * time.Hour),
		MachineID: "machine-a",
	}, "")
	time.Sleep(2 * time.Millisecond)

	idExpired, _ := uuidv7.New()
	evExpired := spool.FromMemoryEvent(memory.Event{
		ID:        idExpired,
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Decision already expired",
		Timestamp: now.Add(-time.Hour),
		MachineID: "machine-a",
		ExpiresAt: now.Add(-10 * time.Minute).Format(time.RFC3339),
	}, "")
	time.Sleep(2 * time.Millisecond)

	idRetract, _ := uuidv7.New()
	evRetract := spool.FromMemoryEvent(memory.Event{
		ID:         idRetract,
		RepoID:     repoID,
		Type:       memory.EventRetract,
		Content:    "retracted",
		Timestamp:  now.Add(-time.Minute),
		MachineID:  "machine-b",
		Supersedes: idTarget.String(),
	}, "")

	res, _, err := rec.ApplyBatch(context.Background(), []spool.SpoolEvent{evTarget, evExpired, evRetract})
	if err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}
	for i, r := range res {
		if r.Status != "applied" {
			t.Fatalf("res[%d] = %+v, want applied", i, r)
		}
	}

	doc, ok, err := store.LoadState(repoID)
	if err != nil || !ok {
		t.Fatalf("LoadState: ok=%v err=%v", ok, err)
	}
	if len(doc.Decisions) != 0 || len(doc.CurrentAndNext) != 0 || len(doc.DeadEnds) != 0 {
		t.Fatalf("expected all decisions retracted/expired from state.md: %+v", doc)
	}

	allEvents, err := store.LoadAllEvents(repoID)
	if err != nil {
		t.Fatalf("LoadAllEvents: %v", err)
	}
	if len(allEvents) != 3 {
		t.Fatalf("expected 3 audit log events preserved, got %d", len(allEvents))
	}
}
