package spool

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func makeValidEvent(t *testing.T, content string) SpoolEvent {
	t.Helper()
	id, err := uuidv7.New()
	if err != nil {
		t.Fatalf("uuidv7.New: %v", err)
	}
	return FromMemoryEvent(memory.Event{
		ID:        id,
		RepoID:    "zarah-3a9f12c04e8b",
		Type:      memory.EventDecision,
		Content:   content,
		Tags:      []string{"architecture", "sqlite"},
		Timestamp: time.Date(2026, 12, 23, 15, 30, 0, 0, time.UTC),
		MachineID: "workstation-01",
	}, "github.com/carlosrabelo/zarah")
}

func TestDecodeEventStrictRejectsUnknownFieldsAndOversize(t *testing.T) {
	valid := makeValidEvent(t, "Use modernc.org/sqlite for CGO_ENABLED=0 static builds.")
	raw, err := json.Marshal(valid)
	if err != nil {
		t.Fatalf("marshal valid: %v", err)
	}
	decoded, err := DecodeEventStrict(raw)
	if err != nil {
		t.Fatalf("DecodeEventStrict(valid): %v", err)
	}
	if decoded.EventID != valid.EventID || decoded.ContentHash != valid.ContentHash {
		t.Fatalf("round-trip mismatch: got=%+v want=%+v", decoded, valid)
	}
	memEv, err := decoded.ToMemoryEvent()
	if err != nil || memEv.ID.String() != valid.EventID {
		t.Fatalf("ToMemoryEvent failed: ev=%+v err=%v", memEv, err)
	}

	t.Run("accepts _global repo_id", func(t *testing.T) {
		g := valid
		g.RepoID = "_global"
		gRaw, _ := json.Marshal(g)
		if _, err := DecodeEventStrict(gRaw); err != nil {
			t.Fatalf("_global must be accepted: %v", err)
		}
	})

	t.Run("rejects unknown transcript field", func(t *testing.T) {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		m["transcript"] = "raw chat log"
		bad, _ := json.Marshal(m)
		if _, err := DecodeEventStrict(bad); err == nil {
			t.Fatal("expected error for unknown transcript field")
		}
	})

	t.Run("rejects oversize payload", func(t *testing.T) {
		big := []byte(`{"padding":"` + strings.Repeat("x", MaxEventBytes) + `"}`)
		if _, err := DecodeEventStrict(big); err == nil || !strings.Contains(err.Error(), "4096") {
			t.Fatalf("expected 4096-byte size error, got %v", err)
		}
	})

	t.Run("rejects bad content hash", func(t *testing.T) {
		bad := valid
		bad.ContentHash = strings.Repeat("0", 64)
		bRaw, _ := json.Marshal(bad)
		if _, err := DecodeEventStrict(bRaw); err == nil {
			t.Fatal("expected error for mismatched content_hash")
		}
	})

	t.Run("rejects invalid machine_id", func(t *testing.T) {
		for _, mid := range []string{"", "host a", "bad\n", "a=b", "x-->", "UPPER"} {
			bad := valid
			bad.MachineID = mid
			if err := ValidateEvent(bad); err == nil {
				t.Fatalf("expected error for machine_id %q", mid)
			}
		}
	})
}

func TestEnqueueAndListUUIDv7Order(t *testing.T) {
	q := NewQueue(t.TempDir())
	ev1 := makeValidEvent(t, "First event")
	ev2 := makeValidEvent(t, "Second event")
	ev3 := makeValidEvent(t, "Third event")

	// Enqueue out of order to confirm List sorts by UUIDv7 filename.
	if _, err := q.Enqueue(ev3); err != nil {
		t.Fatalf("Enqueue ev3: %v", err)
	}
	if _, err := q.Enqueue(ev1); err != nil {
		t.Fatalf("Enqueue ev1: %v", err)
	}
	if _, err := q.Enqueue(ev2); err != nil {
		t.Fatalf("Enqueue ev2: %v", err)
	}

	entries, corrupt, err := q.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if corrupt != 0 || len(entries) != 3 {
		t.Fatalf("got %d entries, %d corrupt; want 3, 0", len(entries), corrupt)
	}
	if entries[0].Event.EventID != ev1.EventID || entries[1].Event.EventID != ev2.EventID || entries[2].Event.EventID != ev3.EventID {
		t.Fatalf("entries not in UUIDv7 order: %v %v %v", entries[0].Event.EventID, entries[1].Event.EventID, entries[2].Event.EventID)
	}

	st, err := q.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Pending != 3 || st.OldestID != ev1.EventID || st.NewestID != ev3.EventID {
		t.Fatalf("unexpected Status: %+v", st)
	}
}

func TestCorruptFileQuarantined(t *testing.T) {
	q := NewQueue(t.TempDir())
	ev := makeValidEvent(t, "Valid event alongside corrupt file")
	if _, err := q.Enqueue(ev); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	badPath := filepath.Join(q.Dir(), "0194b8c2-0000-7000-8000-000000000000.json")
	if err := os.WriteFile(badPath, []byte("{not-json"), 0o644); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}

	entries, corrupt, err := q.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if corrupt != 1 || len(entries) != 1 || entries[0].Event.EventID != ev.EventID {
		t.Fatalf("got entries=%d corrupt=%d, want 1, 1", len(entries), corrupt)
	}
	st, err := q.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Pending != 1 || st.Corrupt != 1 {
		t.Fatalf("unexpected status after quarantine: %+v", st)
	}
}

func TestAckAndReject(t *testing.T) {
	q := NewQueue(t.TempDir())
	ev1 := makeValidEvent(t, "To be acked")
	ev2 := makeValidEvent(t, "To be rejected")
	if _, err := q.Enqueue(ev1); err != nil {
		t.Fatalf("Enqueue ev1: %v", err)
	}
	if _, err := q.Enqueue(ev2); err != nil {
		t.Fatalf("Enqueue ev2: %v", err)
	}

	if err := q.Ack([]string{ev1.EventID}); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	if err := q.Reject(ev2.EventID, "invalid schema"); err != nil {
		t.Fatalf("Reject: %v", err)
	}

	st, err := q.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Pending != 0 || st.Rejected != 1 {
		t.Fatalf("unexpected status: %+v", st)
	}
	reason, err := os.ReadFile(filepath.Join(q.Dir(), "rejected", ev2.EventID+".reason.txt"))
	if err != nil || strings.TrimSpace(string(reason)) != "invalid schema" {
		t.Fatalf("reason file mismatch: %q err=%v", string(reason), err)
	}
}
