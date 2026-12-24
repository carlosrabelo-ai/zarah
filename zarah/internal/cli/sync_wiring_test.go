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

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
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

func TestHooksPullGlobalAndSyncHandoff(t *testing.T) {
	dataDir := t.TempDir()
	projDir := t.TempDir()
	repoID := "demo-000000000001"
	if err := os.WriteFile(filepath.Join(projDir, ".zarah-id"), []byte(repoID+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	globalMD := "---\nschema_version: 1\nrepo_id: _global\nupdated_at: \"" + now.Format(time.RFC3339) + "\"\nrevision: 1\ntoken_estimate: 30\ntoken_budget: 500\ncounts:\n  decisions: 1\n  wip: 0\n  next: 0\n  dead_ends: 0\n---\n\n## Active Decisions\n\n- [" + now.Format(time.RFC3339) + "] [DECISION] (id:0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f) Remote global invariant\n\n## Current State & Next Steps\n\n_None._\n\n## Dead Ends / Do Not Retry\n\n_None._\n"
	remoteHandoff := handoff.HandoffDoc{
		SchemaVersion: handoff.SchemaVersion,
		RepoID:        repoID,
		FromAgent:     "remote-agent",
		CreatedAt:     now.Format(time.RFC3339),
		ExpiresAt:     now.Add(24 * time.Hour).Format(time.RFC3339),
		Summary:       "Remote handoff summary",
	}
	var pushedHandoff *handoff.HandoffDoc

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/_global/state"):
			w.Header().Set("ETag", `"rev-1-g"`)
			_ = json.NewEncoder(w).Encode(syncclient.PullStateResult{RepoID: "_global", Revision: 1, StateMarkdown: globalMD})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/handoff"):
			_ = json.NewEncoder(w).Encode(remoteHandoff)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/handoff"):
			var doc handoff.HandoffDoc
			_ = json.NewDecoder(r.Body).Decode(&doc)
			pushedHandoff = &doc
			_ = json.NewEncoder(w).Encode(map[string]any{"updated": true, "created_at": doc.CreatedAt})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/events":
			var req struct {
				Events []spool.SpoolEvent `json:"events"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			results := make([]syncclient.EventResult, 0, len(req.Events))
			for _, ev := range req.Events {
				results = append(results, syncclient.EventResult{EventID: ev.EventID, Status: "applied"})
			}
			_ = json.NewEncoder(w).Encode(syncclient.PushResponse{Results: results})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	t.Setenv("ZARAH_SYNC_ENABLED", "true")
	t.Setenv("ZARAH_SERVER_URL", srv.URL)
	t.Setenv("ZARAH_SYNC_TOKEN", "test-token")

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--data-dir", dataDir, "hook", "session-start", "--project", projDir, "--format", "text"}, strings.NewReader(`{}`), &out, &errBuf, "1.0.0"); rc != exitOK {
		t.Fatalf("session-start rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "Remote global invariant") {
		t.Fatalf("expected _global state pulled on session-start, got:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "Remote handoff summary") {
		t.Fatalf("expected remote handoff pulled and injected on session-start, got:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	// Session-end creates a newer local handoff and pushes it.
	time.Sleep(1100 * time.Millisecond)
	endIn := `{"events":[{"type":"NEXT","content":"Push local handoff on exit"}]}`
	if rc := Run([]string{"--data-dir", dataDir, "hook", "session-end", "--project", projDir, "--format", "claude"}, strings.NewReader(endIn), &out, &errBuf, "1.0.0"); rc != exitOK {
		t.Fatalf("session-end rc=%d stderr=%s", rc, errBuf.String())
	}
	if pushedHandoff == nil || pushedHandoff.NextStep != "Push local handoff on exit" {
		t.Fatalf("expected local handoff pushed on session-end, got %+v (stderr=%s)", pushedHandoff, errBuf.String())
	}
}
