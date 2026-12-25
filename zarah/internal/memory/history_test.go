package memory

import (
	"errors"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func TestEventHistoryChainAcrossSupersedesAndRetract(t *testing.T) {
	store := NewStore(t.TempDir(), DefaultCompactionConfig(), 0.85)
	const repoID = "demo-000000000001"

	// Chain v1 -> v2 -> RETRACT spread across three daily log files.
	v1, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventDecision,
		Content:   "Initial storage design using JSON files",
		MachineID: "dev",
		Now:       time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("append v1: %v", err)
	}
	v2, err := store.Append(AppendRequest{
		RepoID:     repoID,
		Type:       EventDecision,
		Content:    "Switch storage design to Markdown plus FTS5",
		Supersedes: v1.Event.ID.String(),
		MachineID:  "dev",
		Now:        time.Date(2026, 1, 11, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("append v2: %v", err)
	}
	ret, err := store.Append(AppendRequest{
		RepoID:     repoID,
		Type:       EventRetract,
		Content:    "no longer needed",
		Supersedes: v2.Event.ID.String(),
		MachineID:  "dev",
		Now:        time.Date(2026, 1, 12, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("append retract: %v", err)
	}

	// Unrelated expiring event that will be compacted out to "archived".
	exp, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventDecision,
		Content:   "Temporary migration flag for rollout",
		ExpiresAt: "2026-01-13T00:00:00Z",
		MachineID: "dev",
		Now:       time.Date(2026, 1, 12, 13, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("append expiring: %v", err)
	}

	// Unrelated active event appended after exp's expiration so compaction archives exp.
	other, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventDecision,
		Content:   "Keep binary builds static with CGO disabled",
		MachineID: "dev",
		Now:       time.Date(2026, 1, 14, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("append other: %v", err)
	}

	wantIDs := []string{v1.Event.ID.String(), v2.Event.ID.String(), ret.Event.ID.String()}
	wantStatuses := []string{"superseded", "retracted", "retracted"}

	for _, targetID := range wantIDs {
		chain, err := store.EventHistory(repoID, targetID)
		if err != nil {
			t.Fatalf("EventHistory(%s): %v", targetID, err)
		}
		if chain.RepoID != repoID || chain.Target != targetID {
			t.Fatalf("unexpected chain header: %+v", chain)
		}
		if len(chain.Nodes) != 3 {
			t.Fatalf("EventHistory(%s) got %d nodes, want 3: %+v", targetID, len(chain.Nodes), chain.Nodes)
		}
		for i := range wantIDs {
			if chain.Nodes[i].Event.ID.String() != wantIDs[i] || chain.Nodes[i].Status != wantStatuses[i] {
				t.Errorf("target=%s node[%d] = (%s, %s), want (%s, %s)",
					targetID, i, chain.Nodes[i].Event.ID.String(), chain.Nodes[i].Status, wantIDs[i], wantStatuses[i])
			}
		}
	}

	// Active standalone event.
	activeChain, err := store.EventHistory(repoID, other.Event.ID.String())
	if err != nil || len(activeChain.Nodes) != 1 || activeChain.Nodes[0].Status != "active" {
		t.Fatalf("expected single active node for other, got chain=%+v err=%v", activeChain, err)
	}

	// Archived (expired) standalone event.
	archivedChain, err := store.EventHistory(repoID, exp.Event.ID.String())
	if err != nil || len(archivedChain.Nodes) != 1 || archivedChain.Nodes[0].Status != "archived" {
		t.Fatalf("expected single archived node for expired event, got chain=%+v err=%v", archivedChain, err)
	}

	// NotFoundError for missing valid UUIDv7.
	missingID, err := uuidv7.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.EventHistory(repoID, missingID.String()); err == nil {
		t.Fatal("expected NotFoundError for missing event")
	} else {
		var nfErr *NotFoundError
		if !errors.As(err, &nfErr) {
			t.Fatalf("expected *NotFoundError, got %T: %v", err, err)
		}
	}

	// ValidationError for invalid repoID or eventID.
	for _, tc := range []struct {
		name    string
		repoID  string
		eventID string
	}{
		{name: "invalid repoID", repoID: "../bad", eventID: v1.Event.ID.String()},
		{name: "invalid eventID", repoID: repoID, eventID: "not-a-uuid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := store.EventHistory(tc.repoID, tc.eventID)
			var valErr *ValidationError
			if !errors.As(err, &valErr) {
				t.Fatalf("expected *ValidationError for %s, got %T: %v", tc.name, err, err)
			}
		})
	}
}
