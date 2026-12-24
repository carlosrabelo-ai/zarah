package syncclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func makeSpoolEvent(t *testing.T, repoID, content string) spool.SpoolEvent {
	t.Helper()
	id, err := uuidv7.New()
	if err != nil {
		t.Fatalf("uuidv7.New: %v", err)
	}
	return spool.FromMemoryEvent(memory.Event{
		ID:        id,
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   content,
		Tags:      []string{"sync"},
		Timestamp: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		MachineID: "laptop-01",
	}, "github.com/example/demo")
}

func TestNewClientValidatesServerURL(t *testing.T) {
	for _, valid := range []string{
		"http://127.0.0.1:7842",
		"http://10.8.0.1:7842",
		"http://192.168.1.50:7842",
		"https://zarah.internal.example.com",
		"http://[::1]:7842",
	} {
		if _, err := NewClient(Options{ServerURL: valid, Token: "t"}); err != nil {
			t.Errorf("expected valid URL %q, got error %v", valid, err)
		}
	}

	for _, bad := range []string{
		"",
		"http://",
		"ftp://example.com:7842",
		"/relative/path",
		"127.0.0.1:7842",
	} {
		_, err := NewClient(Options{ServerURL: bad, Token: "t"})
		if err == nil || !strings.Contains(err.Error(), "must use http or https with non-empty host") {
			t.Errorf("bad URL %q: got err=%v", bad, err)
		}
	}
}

func TestDrainSpoolPartialAckAndDuplicateAndReject(t *testing.T) {
	q := spool.NewQueue(t.TempDir())
	ev1 := makeSpoolEvent(t, "demo-000000000001", "Applied note")
	ev2 := makeSpoolEvent(t, "demo-000000000001", "Duplicate note")
	ev3 := makeSpoolEvent(t, "demo-000000000001", "Rejected note")
	_, _ = q.Enqueue(ev1)
	_, _ = q.Enqueue(ev2)
	_, _ = q.Enqueue(ev3)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(PushResponse{
			Results: []EventResult{
				{EventID: ev1.EventID, Status: "applied"},
				{EventID: ev2.EventID, Status: "duplicate"},
				{EventID: ev3.EventID, Status: "rejected", Error: "bad tag"},
			},
			Revisions: map[string]uint64{"demo-000000000001": 1},
		})
	}))
	defer srv.Close()

	c, err := NewClient(Options{ServerURL: srv.URL, Token: "test-token", Version: "1.0"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	stats, err := c.DrainSpool(context.Background(), q)
	if err != nil {
		t.Fatalf("DrainSpool: %v", err)
	}
	if stats.Applied != 1 || stats.Duplicates != 1 || stats.Rejected != 1 || stats.Pending != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	st, _ := q.Status()
	if st.Pending != 0 || st.Rejected != 1 {
		t.Fatalf("unexpected queue status: %+v", st)
	}
}

func TestDrainSpoolRetainsQueueOn503TimeoutAnd401(t *testing.T) {
	q := spool.NewQueue(t.TempDir())
	_, _ = q.Enqueue(makeSpoolEvent(t, "demo-000000000001", "Keep me queued"))

	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		want401 bool
	}{
		{
			name:    "503",
			handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
		},
		{
			name:    "401",
			handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
			want401: true,
		},
		{
			name: "timeout",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				time.Sleep(200 * time.Millisecond)
				w.WriteHeader(http.StatusOK)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			c, _ := NewClient(Options{ServerURL: srv.URL, Token: "tok", Timeout: 50 * time.Millisecond})
			_, err := c.DrainSpool(context.Background(), q)
			if err == nil {
				t.Fatal("expected error")
			}
			if tc.want401 && !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("expected ErrUnauthorized, got %v", err)
			}
			st, _ := q.Status()
			if st.Pending != 1 {
				t.Fatalf("expected pending=1 retained, got %+v", st)
			}
		})
	}
}

func TestPullStateETag304AndValidatesMarkdown(t *testing.T) {
	validMD := "---\nschema_version: 1\nrepo_id: demo-000000000001\nupdated_at: \"2026-12-24T10:00:00Z\"\nrevision: 2\ntoken_estimate: 10\ntoken_budget: 1500\ncounts:\n  decisions: 0\n  wip: 0\n  next: 0\n  dead_ends: 0\n---\n\n## Active Decisions\n\n_None._\n\n## Current State & Next Steps\n\n_None._\n\n## Dead Ends / Do Not Retry\n\n_None._\n"

	mode := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "304":
			if r.Header.Get("If-None-Match") != `"rev-2"` {
				t.Errorf("missing If-None-Match header: %q", r.Header.Get("If-None-Match"))
			}
			w.WriteHeader(http.StatusNotModified)
		case "corrupt":
			_ = json.NewEncoder(w).Encode(PullStateResult{StateMarkdown: "not valid markdown"})
		default:
			w.Header().Set("ETag", `"rev-2"`)
			_ = json.NewEncoder(w).Encode(PullStateResult{
				RepoID:        "demo-000000000001",
				Revision:      2,
				StateMarkdown: validMD,
			})
		}
	}))
	defer srv.Close()

	c, _ := NewClient(Options{ServerURL: srv.URL, Token: "tok"})
	res, err := c.PullState(context.Background(), "demo-000000000001", "")
	if err != nil || res.NotModified || res.ETag != `"rev-2"` {
		t.Fatalf("ok PullState got res=%+v err=%v", res, err)
	}

	mode = "304"
	res, err = c.PullState(context.Background(), "demo-000000000001", `"rev-2"`)
	if err != nil || !res.NotModified {
		t.Fatalf("304 PullState got res=%+v err=%v", res, err)
	}

	mode = "corrupt"
	if _, err := c.PullState(context.Background(), "demo-000000000001", ""); err == nil {
		t.Fatal("expected error for malformed state_markdown")
	}
}

func TestPullEventsDoesNotReEnqueueToSpool(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	q := spool.NewQueue(dataDir)
	ev := makeSpoolEvent(t, "demo-000000000001", "Remote event from server")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(PullEventsResponse{
			RepoID:    "demo-000000000001",
			Events:    []spool.SpoolEvent{ev},
			HasMore:   false,
			NextSince: ev.EventID,
		})
	}))
	defer srv.Close()

	c, _ := NewClient(Options{ServerURL: srv.URL, Token: "tok"})
	applied, err := c.PullAndApplyEvents(context.Background(), dataDir, "demo-000000000001", store, nil, time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC))
	if err != nil || applied != 1 {
		t.Fatalf("PullAndApplyEvents applied=%d err=%v", applied, err)
	}
	st, _ := q.Status()
	if st.Pending != 0 {
		t.Fatalf("pulled event must never be re-enqueued to spool: %+v", st)
	}
	syncStates, err := LoadSyncState(dataDir)
	if err != nil || syncStates["demo-000000000001"].LastEventID != ev.EventID {
		t.Fatalf("sync-state cursor not persisted: %+v err=%v", syncStates, err)
	}
}

func TestSyncClientHandoffPushPull(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	var remote *handoff.HandoffDoc
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if remote == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(remote)
		case http.MethodPut:
			var doc handoff.HandoffDoc
			if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			remote = &doc
			_ = json.NewEncoder(w).Encode(map[string]any{"updated": true, "created_at": doc.CreatedAt})
		}
	}))
	defer srv.Close()

	c, _ := NewClient(Options{ServerURL: srv.URL, Token: "tok"})
	// Local handoff pushed when remote returns 404.
	if _, err := handoff.Capture(store, handoff.CaptureOptions{
		DataDir:   dataDir,
		RepoID:    "demo-000000000001",
		FromAgent: "claude-code",
		Summary:   "Local task",
		NextStep:  "Push to server",
		Now:       now,
	}); err != nil {
		t.Fatalf("Capture: %v", err)
	}
	action, err := c.SyncHandoff(context.Background(), "demo-000000000001", store, now, false, false)
	if err != nil || action != "pushed" || remote == nil {
		t.Fatalf("expected push, got action=%q remote=%+v err=%v", action, remote, err)
	}

	// Newer remote handoff pulled over local.
	newer := *remote
	newer.FromAgent = "codex"
	newer.Summary = "Newer remote task"
	newer.CreatedAt = now.Add(time.Minute).Format(time.RFC3339)
	newer.ExpiresAt = now.Add(24 * time.Hour).Format(time.RFC3339)
	remote = &newer

	action, err = c.SyncHandoff(context.Background(), "demo-000000000001", store, now.Add(2*time.Minute), false, false)
	if err != nil || action != "pulled" {
		t.Fatalf("expected pull, got action=%q err=%v", action, err)
	}
	loaded, ok, err := handoff.Load(store, "demo-000000000001")
	if err != nil || !ok || loaded.Summary != "Newer remote task" {
		t.Fatalf("expected newer remote handoff locally: ok=%v doc=%+v err=%v", ok, loaded, err)
	}
}
