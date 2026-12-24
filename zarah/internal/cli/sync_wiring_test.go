package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/syncclient"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func TestSpoolEnqueueAndNoEchoLoopIntegration(t *testing.T) {
	dataDir := t.TempDir()
	projDir := t.TempDir()
	repoID := "demo-000000000001"
	if err := os.WriteFile(filepath.Join(projDir, ".zarah-id"), []byte(repoID+"\n"), 0o644); err != nil {
		t.Fatalf("write .zarah-id: %v", err)
	}

	var pushedCount int
	remoteID, _ := uuidv7.New()
	remoteEv := spool.FromMemoryEvent(memory.Event{
		ID:        remoteID,
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Remote event pulled without re-enqueue",
		Timestamp: time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC),
		MachineID: "remote-box",
	}, "")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/events":
			var req struct {
				Events []spool.SpoolEvent `json:"events"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			pushedCount += len(req.Events)
			results := make([]syncclient.EventResult, 0, len(req.Events))
			for _, ev := range req.Events {
				results = append(results, syncclient.EventResult{EventID: ev.EventID, Status: "applied"})
			}
			_ = json.NewEncoder(w).Encode(syncclient.PushResponse{Results: results})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
			_ = json.NewEncoder(w).Encode(syncclient.PullEventsResponse{
				RepoID:    repoID,
				Events:    []spool.SpoolEvent{remoteEv},
				HasMore:   false,
				NextSince: remoteEv.EventID,
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/state"):
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Offline append enqueues into spool (pointing at unreachable URL for append test).
	t.Setenv("ZARAH_SYNC_ENABLED", "true")
	t.Setenv("ZARAH_SERVER_URL", srv.URL)
	t.Setenv("ZARAH_SYNC_TOKEN", "test-token")

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--data-dir", dataDir, "append", "--project", projDir, "--type", "DECISION", "Local append queued"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("append rc=%d stderr=%s", rc, errBuf.String())
	}

	// MCP append also enqueues into spool.
	mcpIn := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_append","arguments":{"type":"NEXT","content":"MCP append queued"}}}` + "\n"
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "mcp", "--project", projDir}, strings.NewReader(mcpIn), &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("mcp rc=%d stderr=%s", rc, errBuf.String())
	}

	q := spool.NewQueue(dataDir)
	st, err := q.Status()
	if err != nil || st.Pending != 2 {
		t.Fatalf("expected 2 pending spool events after append+mcp, got %+v err=%v", st, err)
	}

	// SessionEnd flushes a new WIP event, enqueues it, and drains all 3.
	endIn := `{"events":[{"type":"WIP","content":"Hook event queued and drained"}]}`
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "hook", "session-end", "--project", projDir, "--format", "json"}, strings.NewReader(endIn), &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("session-end rc=%d stderr=%s", rc, errBuf.String())
	}
	if pushedCount != 3 {
		t.Fatalf("expected 3 events drained, got %d", pushedCount)
	}
	st, _ = q.Status()
	if st.Pending != 0 {
		t.Fatalf("expected 0 pending after drain, got %+v", st)
	}

	// Pulling remote event must NOT re-enqueue into spool (zero echo loop).
	client, err := syncclient.NewClient(syncclient.Options{ServerURL: srv.URL, Token: "test-token"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	applied, err := client.PullAndApplyEvents(context.Background(), dataDir, repoID, store, nil, time.Date(2026, 12, 24, 11, 5, 0, 0, time.UTC))
	if err != nil || applied != 1 {
		t.Fatalf("PullAndApplyEvents applied=%d err=%v", applied, err)
	}
	st, _ = q.Status()
	if st.Pending != 0 {
		t.Fatalf("echo loop detected: pulled event entered spool: %+v", st)
	}
}
