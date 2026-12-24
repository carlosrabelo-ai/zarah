package server

import (
	"context"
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
