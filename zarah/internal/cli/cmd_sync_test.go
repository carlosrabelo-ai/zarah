package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func TestSpoolStatusCommand(t *testing.T) {
	dataDir := t.TempDir()
	q := spool.NewQueue(dataDir)

	id1, _ := uuidv7.New()
	id2, _ := uuidv7.New()
	_, err := q.Enqueue(spool.FromMemoryEvent(memory.Event{
		ID:        id1,
		RepoID:    "demo-000000000001",
		Type:      memory.EventDecision,
		Content:   "Pending note",
		Timestamp: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		MachineID: "dev",
	}, ""))
	if err != nil {
		t.Fatalf("Enqueue id1: %v", err)
	}
	_, err = q.Enqueue(spool.FromMemoryEvent(memory.Event{
		ID:        id2,
		RepoID:    "demo-000000000001",
		Type:      memory.EventNext,
		Content:   "Rejected note",
		Timestamp: time.Date(2026, 12, 24, 10, 1, 0, 0, time.UTC),
		MachineID: "dev",
	}, ""))
	if err != nil {
		t.Fatalf("Enqueue id2: %v", err)
	}
	if err := q.Reject(id2.String(), "bad"); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	corruptDir := filepath.Join(dataDir, "spool", "corrupt")
	if err := os.MkdirAll(corruptDir, 0o755); err != nil {
		t.Fatalf("mkdir corrupt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(corruptDir, "broken.json"), []byte("{"), 0o644); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--data-dir", dataDir, "spool", "status", "--json"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("spool status --json rc=%d stderr=%s", rc, errBuf.String())
	}
	var st spool.Status
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v\n%s", err, out.String())
	}
	if st.Pending != 1 || st.Corrupt != 1 || st.Rejected != 1 || st.OldestID != id1.String() {
		t.Fatalf("unexpected status: %+v", st)
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "spool", "status"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("spool status rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "pending=1 corrupt=1 rejected=1") {
		t.Fatalf("unexpected text output: %q", out.String())
	}

	if rc := Run([]string{"--data-dir", dataDir, "spool", "unknown"}, nil, &out, &errBuf, "test"); rc != exitUsage {
		t.Fatalf("unknown subcommand rc=%d, want 2", rc)
	}
}
