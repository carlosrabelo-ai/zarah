package syncclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestDrainSpoolRejectsUnknownEventID(t *testing.T) {
	q := spool.NewQueue(t.TempDir())
	ev := makeSpoolEvent(t, "demo-000000000001", "Legit event")
	if _, err := q.Enqueue(ev); err != nil {
		t.Fatal(err)
	}
	otherID, _ := uuidv7.New()

	for _, returnedID := range []string{otherID.String(), "../escape"} {
		t.Run(returnedID, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(PushResponse{
					Results: []EventResult{{EventID: returnedID, Status: "applied"}},
				})
			}))
			defer srv.Close()
			c, _ := NewClient(Options{ServerURL: srv.URL, Token: "tok"})
			if _, err := c.DrainSpool(context.Background(), q); err == nil {
				t.Fatalf("expected error for unexpected event_id %q", returnedID)
			}
			st, err := q.Status()
			if err != nil || st.Pending != 1 {
				t.Fatalf("expected legit event retained in spool, got %+v err=%v", st, err)
			}
		})
	}
}

func TestCrossRepoValidation(t *testing.T) {
	wantRepo := "demo-000000000001"
	wrongRepo := "other-000000000002"
	wrongMD := "---\nschema_version: 1\nrepo_id: " + wrongRepo + "\nupdated_at: \"2026-12-24T10:00:00Z\"\nrevision: 1\ntoken_estimate: 10\ntoken_budget: 1500\ncounts:\n  decisions: 0\n  wip: 0\n  next: 0\n  dead_ends: 0\n---\n\n## Active Decisions\n\n_None._\n\n## Current State & Next Steps\n\n_None._\n\n## Dead Ends / Do Not Retry\n\n_None._\n"
	wrongEv := makeSpoolEvent(t, wrongRepo, "Wrong repo event")
	wrongHandoff := handoff.HandoffDoc{
		SchemaVersion: handoff.SchemaVersion,
		RepoID:        wrongRepo,
		FromAgent:     "remote",
		CreatedAt:     "2026-12-24T12:00:00Z",
		ExpiresAt:     "2026-12-25T12:00:00Z",
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/state"):
			_ = json.NewEncoder(w).Encode(PullStateResult{RepoID: wrongRepo, StateMarkdown: wrongMD})
		case strings.HasSuffix(r.URL.Path, "/events"):
			_ = json.NewEncoder(w).Encode(PullEventsResponse{RepoID: wantRepo, Events: []spool.SpoolEvent{wrongEv}})
		case strings.HasSuffix(r.URL.Path, "/handoff"):
			_ = json.NewEncoder(w).Encode(wrongHandoff)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	c, _ := NewClient(Options{ServerURL: srv.URL, Token: "tok"})

	if _, err := c.PullState(context.Background(), wantRepo, ""); err == nil {
		t.Fatal("expected PullState cross-repo mismatch error")
	}
	if _, err := c.PullAndApplyEvents(context.Background(), dataDir, wantRepo, store, nil, time.Now().UTC()); err == nil {
		t.Fatal("expected PullAndApplyEvents cross-repo mismatch error")
	}
	if _, err := c.SyncHandoff(context.Background(), wantRepo, store, time.Now().UTC(), false, true); err == nil {
		t.Fatal("expected SyncHandoff cross-repo mismatch error")
	}
	if _, ok, _ := store.LoadState(wrongRepo); ok {
		t.Fatal("wrong repo state must not be written")
	}
	if _, ok, _ := handoff.Load(store, wrongRepo); ok {
		t.Fatal("wrong repo handoff must not be written")
	}
}

func TestPullEventsStallError(t *testing.T) {
	ev := makeSpoolEvent(t, "demo-000000000001", "Stall event")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		since := r.URL.Query().Get("since")
		if since == "" {
			since = ev.EventID
		}
		_ = json.NewEncoder(w).Encode(PullEventsResponse{
			RepoID:    "demo-000000000001",
			Events:    nil,
			HasMore:   true,
			NextSince: since,
		})
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	if err := SaveSyncState(dataDir, map[string]RepoSyncState{"demo-000000000001": {LastEventID: ev.EventID}}); err != nil {
		t.Fatal(err)
	}
	c, _ := NewClient(Options{ServerURL: srv.URL, Token: "tok"})
	_, err := c.PullAndApplyEvents(context.Background(), dataDir, "demo-000000000001", store, nil, time.Now().UTC())
	if err == nil || !strings.Contains(err.Error(), "pull events stalled") {
		t.Fatalf("expected stall error, got %v", err)
	}
}

func TestSyncStateFlock(t *testing.T) {
	dataDir := t.TempDir()
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := fmt.Sprintf("repo-%02d", idx)
			err := UpdateSyncState(dataDir, func(st map[string]RepoSyncState) error {
				st[key] = RepoSyncState{StateETag: fmt.Sprintf(`"etag-%d"`, idx)}
				return nil
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent UpdateSyncState failed: %v", err)
	}
	states, err := LoadSyncState(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != workers {
		t.Fatalf("expected %d keys preserved under flock, got %d", workers, len(states))
	}
}

func TestSyncHandoffRFC3339LWW(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	repoID := "demo-000000000001"
	// Local: 2026-12-24T22:00:00Z
	localTime := time.Date(2026, 12, 24, 22, 0, 0, 0, time.UTC)
	// Remote: 2026-12-24T19:00:00-04:00 (== 23:00:00Z, newer in UTC despite smaller lexical string).
	remote := handoff.HandoffDoc{
		SchemaVersion: handoff.SchemaVersion,
		RepoID:        repoID,
		FromAgent:     "remote-tz",
		CreatedAt:     "2026-12-24T19:00:00-04:00",
		ExpiresAt:     "2026-12-26T00:00:00Z",
		Summary:       "Newer UTC via offset",
	}
	if _, err := handoff.Capture(store, handoff.CaptureOptions{
		DataDir:   dataDir,
		RepoID:    repoID,
		FromAgent: "local",
		Summary:   "Older UTC",
		Now:       localTime,
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(remote)
	}))
	defer srv.Close()

	c, _ := NewClient(Options{ServerURL: srv.URL, Token: "tok"})
	action, err := c.SyncHandoff(context.Background(), repoID, store, localTime.Add(2*time.Hour), false, false)
	if err != nil || action != "pulled" {
		t.Fatalf("expected newer UTC offset handoff pulled, got action=%q err=%v", action, err)
	}

	// Malformed remote created_at must be rejected.
	remote.CreatedAt = "not-a-timestamp"
	if _, err := c.SyncHandoff(context.Background(), repoID, store, localTime.Add(2*time.Hour), false, true); err == nil {
		t.Fatal("expected error for malformed remote created_at")
	}
}

func TestSyncHandoffConsumedConvergence(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	repoID := "demo-000000000001"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	if _, err := handoff.Capture(store, handoff.CaptureOptions{
		DataDir:   dataDir,
		RepoID:    repoID,
		FromAgent: "claude-code",
		Summary:   "Task to consume",
		NextStep:  "Verify convergence",
		Now:       now,
	}); err != nil {
		t.Fatal(err)
	}
	remote, ok, err := handoff.Load(store, repoID)
	if err != nil || !ok {
		t.Fatalf("Load local handoff: ok=%v err=%v", ok, err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(remote)
		case http.MethodPut:
			var doc handoff.HandoffDoc
			if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			remote = doc
			_ = json.NewEncoder(w).Encode(map[string]any{"updated": true, "created_at": doc.CreatedAt})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Options{ServerURL: srv.URL, Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}

	consumed, ok, err := handoff.Consume(store, repoID, now.Add(time.Minute))
	if err != nil || !ok || !consumed.Consumed {
		t.Fatalf("Consume local: ok=%v consumed=%+v err=%v", ok, consumed, err)
	}

	// A consumed local snapshot must push over an equal-timestamp unconsumed remote.
	action, err := c.SyncHandoff(context.Background(), repoID, store, now.Add(2*time.Minute), true, false)
	if err != nil || action != "pushed" || !remote.Consumed {
		t.Fatalf("expected consumed handoff pushed, got action=%q remote.Consumed=%v err=%v", action, remote.Consumed, err)
	}
	action, err = c.SyncHandoff(context.Background(), repoID, store, now.Add(3*time.Minute), false, true)
	if err != nil || action != "unchanged" {
		t.Fatalf("expected stable consumed pull, got action=%q err=%v", action, err)
	}

	// Another machine holding the same unconsumed snapshot adopts remote consumption.
	otherDataDir := t.TempDir()
	otherStore := memory.NewStore(otherDataDir, memory.DefaultCompactionConfig(), 0.85)
	if _, err := handoff.Capture(otherStore, handoff.CaptureOptions{
		DataDir:   otherDataDir,
		RepoID:    repoID,
		FromAgent: "claude-code",
		Summary:   "Task to consume",
		NextStep:  "Verify convergence",
		Now:       now,
	}); err != nil {
		t.Fatal(err)
	}
	action, err = c.SyncHandoff(context.Background(), repoID, otherStore, now.Add(4*time.Minute), false, true)
	if err != nil || action != "pulled" {
		t.Fatalf("expected consumed remote pulled onto other machine, got action=%q err=%v", action, err)
	}
	otherDoc, ok, err := handoff.Load(otherStore, repoID)
	if err != nil || !ok || !otherDoc.Consumed {
		t.Fatalf("other machine did not adopt consumed state: ok=%v doc=%+v err=%v", ok, otherDoc, err)
	}

	// A consumed, expired tombstone must never create a local handoff from scratch.
	tombstoneTime := now.Add(time.Hour)
	remote = handoff.HandoffDoc{
		SchemaVersion: handoff.SchemaVersion,
		RepoID:        repoID,
		FromAgent:     "zarah",
		CreatedAt:     tombstoneTime.Format(time.RFC3339),
		ExpiresAt:     tombstoneTime.Format(time.RFC3339),
		Consumed:      true,
	}
	emptyStore := memory.NewStore(t.TempDir(), memory.DefaultCompactionConfig(), 0.85)
	action, err = c.SyncHandoff(context.Background(), repoID, emptyStore, tombstoneTime.Add(time.Hour), false, true)
	if err != nil || action != "unchanged" {
		t.Fatalf("expected tombstone ignored, got action=%q err=%v", action, err)
	}
	if _, ok, err := handoff.Load(emptyStore, repoID); err != nil || ok {
		t.Fatalf("tombstone must not create local handoff: ok=%v err=%v", ok, err)
	}
}
