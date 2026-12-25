package memory

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseExpirationFormats(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{"empty", "", "", false},
		{"whitespace", "   ", "", false},
		{"date only", "2027-01-10", "2027-01-10T23:59:59Z", false},
		{"relative days", "7d", "2027-01-01T12:00:00Z", false},
		{"relative days uppercase", "1D", "2026-12-26T12:00:00Z", false},
		{"max days", "3650d", now.AddDate(0, 0, 3650).Format(time.RFC3339), false},
		{"rfc3339 utc", "2027-02-01T08:30:00Z", "2027-02-01T08:30:00Z", false},
		{"rfc3339 with offset normalized to utc", "2027-02-01T08:30:00-04:00", "2027-02-01T12:30:00Z", false},
		{"zero days rejected", "0d", "", true},
		{"over max days rejected", "3651d", "", true},
		{"invalid date rejected", "2027-13-40", "", true},
		{"garbage rejected", "tomorrow", "", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseExpiration(tc.raw, now)
			if tc.wantErr {
				var ve *ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("ParseExpiration(%q) err=%v, want ValidationError", tc.raw, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("ParseExpiration(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
			}
		})
	}
}

func TestRetractRemovesActiveItemAndPersistsLog(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	store := NewStore(t.TempDir(), DefaultCompactionConfig(), 0.85)
	const repoID = "demo-000000000001"

	// RETRACT without supersedes must fail validation.
	if _, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventRetract,
		Content:   "drop it",
		MachineID: "dev",
		Now:       now,
	}); err == nil || err.Error() != "retract event requires a valid supersedes event_id" {
		t.Fatalf("expected missing supersedes error, got %v", err)
	}

	decRes, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventDecision,
		Content:   "Temporary decision to retract",
		Tags:      []string{"temp"},
		MachineID: "dev",
		Now:       now,
	})
	if err != nil {
		t.Fatalf("append decision: %v", err)
	}

	// Empty content defaults to "retracted".
	retRes, err := store.Append(AppendRequest{
		RepoID:     repoID,
		Type:       EventRetract,
		Supersedes: decRes.Event.ID.String(),
		MachineID:  "dev",
		Now:        now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("append retract: %v", err)
	}
	if retRes.Event.Content != "retracted" {
		t.Fatalf("expected default content 'retracted', got %q", retRes.Event.Content)
	}

	doc, ok, err := store.LoadState(repoID)
	if err != nil || !ok {
		t.Fatalf("LoadState: ok=%v err=%v", ok, err)
	}
	if len(doc.Decisions) != 0 || len(doc.CurrentAndNext) != 0 || len(doc.DeadEnds) != 0 {
		t.Fatalf("expected retracted decision removed and RETRACT not inserted: %+v", doc)
	}

	rawLog, err := os.ReadFile(retRes.LogPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	events, err := ParseLogFile(rawLog, repoID)
	if err != nil {
		t.Fatalf("ParseLogFile: %v", err)
	}
	if len(events) != 2 || events[1].Type != EventRetract || events[1].Supersedes != decRes.Event.ID.String() {
		t.Fatalf("unexpected log events: %+v", events)
	}

	// Reduce reproduces empty state deterministically regardless of event order.
	reduced := Reduce(repoID, "", []Event{events[1], events[0]}, now.Add(2*time.Minute), DefaultCompactionConfig(), 0.85)
	if len(reduced.Decisions) != 0 || len(reduced.CurrentAndNext) != 0 || len(reduced.DeadEnds) != 0 {
		t.Fatalf("expected Reduce to exclude retracted decision: %+v", reduced)
	}
}

func TestPerEventExpirationCompactsAllTypes(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	store := NewStore(t.TempDir(), DefaultCompactionConfig(), 0.85)
	const repoID = "demo-000000000001"

	pastExp := now.Add(time.Hour).Format(time.RFC3339)
	futureExp := now.Add(48 * time.Hour).Format(time.RFC3339)

	expDec, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventDecision,
		Content:   "Expiring decision",
		Tags:      []string{"temp"},
		ExpiresAt: pastExp,
		MachineID: "dev",
		Now:       now,
	})
	if err != nil {
		t.Fatalf("append expiring decision: %v", err)
	}
	if _, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventNext,
		Content:   "Expiring next step",
		ExpiresAt: pastExp,
		MachineID: "dev",
		Now:       now,
	}); err != nil {
		t.Fatalf("append expiring next: %v", err)
	}
	if _, err := store.Append(AppendRequest{
		RepoID:    repoID,
		Type:      EventDecision,
		Content:   "Still valid decision",
		ExpiresAt: futureExp,
		MachineID: "dev",
		Now:       now,
	}); err != nil {
		t.Fatalf("append valid decision: %v", err)
	}

	// Verify state.md and log round-trip preserve ExpiresAt.
	rawState, err := os.ReadFile(store.StatePath(repoID))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawState), "[expires:"+pastExp+"] [tags:temp]") {
		t.Fatalf("state.md missing [expires:...] before [tags:...]:\n%s", string(rawState))
	}
	parsedDoc, err := ParseState(rawState)
	if err != nil {
		t.Fatalf("ParseState: %v", err)
	}
	if parsedDoc.Decisions[0].ExpiresAt != pastExp {
		t.Fatalf("round-trip ExpiresAt=%q, want %q", parsedDoc.Decisions[0].ExpiresAt, pastExp)
	}
	rawLog, err := os.ReadFile(expDec.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	logEvents, err := ParseLogFile(rawLog, repoID)
	if err != nil {
		t.Fatalf("ParseLogFile: %v", err)
	}
	if logEvents[0].ExpiresAt != pastExp {
		t.Fatalf("log round-trip ExpiresAt=%q, want %q", logEvents[0].ExpiresAt, pastExp)
	}

	// Compact at +2h drops both expired items while keeping the unexpired one.
	rep, after, err := store.CompactProject(repoID, now.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("CompactProject: %v", err)
	}
	if rep.EvictedCount != 2 {
		t.Fatalf("expected 2 evicted expired items, got %+v", rep)
	}
	if len(after.Decisions) != 1 || after.Decisions[0].Content != "Still valid decision" || len(after.CurrentAndNext) != 0 {
		t.Fatalf("unexpected state after expiration compaction: %+v", after)
	}
}
