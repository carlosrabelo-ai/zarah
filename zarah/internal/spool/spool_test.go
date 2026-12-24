package spool

import (
	"encoding/json"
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
}
