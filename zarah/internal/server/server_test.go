package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/gitrepo"
	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/syncclient"
)

const testServerToken = "0123456789abcdef0123456789abcdef"

func newTestServer(t *testing.T, now time.Time) (*Server, string, *memory.Store, *index.Index) {
	t.Helper()
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	idx, _, err := index.Open(dataDir)
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	t.Cleanup(func() { _ = idx.Close() })

	srv, err := NewServer(Options{
		Listen:     "127.0.0.1:7842",
		Token:      testServerToken,
		Version:    "test",
		DataDir:    dataDir,
		Store:      store,
		Index:      idx,
		AutoCommit: false,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, dataDir, store, idx
}

func TestAuthMiddlewareConstantTime(t *testing.T) {
	if _, err := NewServer(Options{Listen: "127.0.0.1:7842", Token: "short"}); err == nil || !strings.Contains(err.Error(), "at least 32 bytes") {
		t.Fatalf("expected short token error, got %v", err)
	}
	srv, _, _, _ := newTestServer(t, time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))

	// /v1/health needs no auth.
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health code = %d, want 200", rec.Code)
	}

	// Missing token -> 401.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/status", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth status code = %d, want 401", rec.Code)
	}

	// Wrong token -> 401.
	req := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
	req.Header.Set("Authorization", "Bearer wrong-token-0000000000000000000000")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong auth status code = %d, want 401", rec.Code)
	}

	// Valid token -> 200.
	req = httptest.NewRequest(http.MethodGet, "/v1/status", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid auth status code = %d, want 200", rec.Code)
	}
}

func TestPostEventsRejectsOversizeAndUnknownFields(t *testing.T) {
	srv, _, _, _ := newTestServer(t, time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))

	// Oversize body -> 413.
	big := bytes.Repeat([]byte("a"), MaxPushBodyBytes+10)
	req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(big))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "262144") {
		t.Fatalf("oversize got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Unknown field -> 400.
	req = httptest.NewRequest(http.MethodPost, "/v1/events", strings.NewReader(`{"events":[],"transcript":"raw"}`))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Over 50 events -> 400.
	many := make([]spool.SpoolEvent, MaxPushBatchEvents+1)
	b, _ := json.Marshal(map[string]any{"events": many})
	req = httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "50 events") {
		t.Fatalf("over-50 batch got code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestGetStateETagAnd304And404(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	srv, _, _, _ := newTestServer(t, now)

	// Unknown repo -> 404.
	req := httptest.NewRequest(http.MethodGet, "/v1/projects/demo-000000000001/state", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing state got code=%d, want 404", rec.Code)
	}

	// Invalid repoID -> 400.
	req = httptest.NewRequest(http.MethodGet, "/v1/projects/BAD/state", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid repoID got code=%d, want 400", rec.Code)
	}

	// Push an event, then fetch state with ETag and verify 304.
	ev := makeTestSpoolEvent(t, "demo-000000000001", "ws-1", memory.EventDecision, "State ETag test", now)
	body, _ := json.Marshal(map[string]any{"events": []spool.SpoolEvent{ev}})
	req = httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("push got code=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/projects/demo-000000000001/state", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get state got code=%d body=%s", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"rev-1-`) {
		t.Fatalf("unexpected ETag %q", etag)
	}
	var st syncclient.PullStateResult
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Revision != 1 {
		t.Fatalf("unexpected state body: %+v err=%v", st, err)
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/projects/demo-000000000001/state", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	req.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("conditional get got code=%d, want 304", rec.Code)
	}
}

func TestGetEventsPaginationWithSince(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	srv, _, _, _ := newTestServer(t, now)
	repoID := "demo-000000000001"

	// Invalid since/limit -> 400.
	for _, path := range []string{
		"/v1/projects/" + repoID + "/events?since=not-uuid",
		"/v1/projects/" + repoID + "/events?limit=0",
		"/v1/projects/" + repoID + "/events?limit=abc",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+testServerToken)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s got code=%d, want 400", path, rec.Code)
		}
	}

	// Unknown repo -> 200 empty.
	req := httptest.NewRequest(http.MethodGet, "/v1/projects/"+repoID+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"has_more":false`) {
		t.Fatalf("empty repo got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Seed 3 events and paginate limit=2.
	ev1 := makeTestSpoolEvent(t, repoID, "m1", memory.EventDecision, "Event one", now)
	time.Sleep(time.Millisecond)
	ev2 := makeTestSpoolEvent(t, repoID, "m1", memory.EventDecision, "Event two", now)
	time.Sleep(time.Millisecond)
	ev3 := makeTestSpoolEvent(t, repoID, "m1", memory.EventDecision, "Event three", now)
	b, _ := json.Marshal(map[string]any{"events": []spool.SpoolEvent{ev1, ev2, ev3}})
	req = httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("push 3 events got %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/projects/"+repoID+"/events?limit=2", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	var page1 syncclient.PullEventsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &page1)
	if !page1.HasMore || len(page1.Events) != 2 || page1.NextSince != ev2.EventID {
		t.Fatalf("unexpected page1: %+v", page1)
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/projects/"+repoID+"/events?since="+page1.NextSince+"&limit=2", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	var page2 syncclient.PullEventsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &page2)
	if page2.HasMore || len(page2.Events) != 1 || page2.Events[0].EventID != ev3.EventID {
		t.Fatalf("unexpected page2: %+v", page2)
	}
}

func TestHandoffPutGetLastWriterWins(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	dataDir := t.TempDir()
	repo, err := gitrepo.EnsureRepo(dataDir)
	if err != nil {
		t.Fatalf("EnsureRepo: %v", err)
	}
	cw := gitrepo.NewCommitWorker(repo, 10*time.Second, nil)
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	srv, err := NewServer(Options{
		Listen:       "127.0.0.1:7842",
		Token:        testServerToken,
		DataDir:      dataDir,
		Store:        store,
		CommitWorker: cw,
		AutoCommit:   true,
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	repoID := "demo-000000000001"

	// Missing handoff -> 404.
	req := httptest.NewRequest(http.MethodGet, "/v1/projects/"+repoID+"/handoff", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing handoff got %d, want 404", rec.Code)
	}

	// Oversize PUT -> 413.
	req = httptest.NewRequest(http.MethodPut, "/v1/projects/"+repoID+"/handoff", strings.NewReader(strings.Repeat("x", MaxHandoffBodyBytes+10)))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize handoff got %d, want 413", rec.Code)
	}

	// Write newer, then attempt older (ignored by LWW).
	newer := handoff.HandoffDoc{
		SchemaVersion: 1,
		RepoID:        repoID,
		FromAgent:     "claude-code",
		CreatedAt:     now.Format(time.RFC3339),
		ExpiresAt:     now.Add(24 * time.Hour).Format(time.RFC3339),
		Summary:       "Newer handoff",
		NextStep:      "Continue",
	}
	b, _ := json.Marshal(newer)
	req = httptest.NewRequest(http.MethodPut, "/v1/projects/"+repoID+"/handoff", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated":true`) {
		t.Fatalf("put newer got %d %s", rec.Code, rec.Body.String())
	}

	older := newer
	older.Summary = "Stale handoff"
	older.CreatedAt = now.Add(-time.Hour).Format(time.RFC3339)
	b, _ = json.Marshal(older)
	req = httptest.NewRequest(http.MethodPut, "/v1/projects/"+repoID+"/handoff", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated":false`) {
		t.Fatalf("put older got %d %s", rec.Code, rec.Body.String())
	}

	// Verify GET returns newer and Git commit includes handoff.md.
	req = httptest.NewRequest(http.MethodGet, "/v1/projects/"+repoID+"/handoff", nil)
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Newer handoff") || !strings.Contains(rec.Body.String(), `"markdown"`) {
		t.Fatalf("get handoff got %d %s", rec.Code, rec.Body.String())
	}
	if err := cw.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if cw.LastCommitAt().IsZero() {
		t.Fatal("expected handoff write to trigger git commit on flush")
	}
}

func TestPostSearchEndpoint(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	srv, _, _, _ := newTestServer(t, now)
	ev := makeTestSpoolEvent(t, "demo-000000000001", "ws-1", memory.EventDecision, "Use PostgreSQL advisory locks", now)
	b, _ := json.Marshal(map[string]any{"events": []spool.SpoolEvent{ev}})
	req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	srv.Handler().ServeHTTP(httptest.NewRecorder(), req)

	req = httptest.NewRequest(http.MethodPost, "/v1/search", strings.NewReader(`{"query":"PostgreSQL","repo_id":"demo-000000000001","limit":10}`))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total":1`) {
		t.Fatalf("search got %d %s", rec.Code, rec.Body.String())
	}
}

func TestConcurrentThreeMachineConvergence(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	dataDir := t.TempDir()
	repo, err := gitrepo.EnsureRepo(dataDir)
	if err != nil {
		t.Fatalf("EnsureRepo: %v", err)
	}
	cw := gitrepo.NewCommitWorker(repo, 10*time.Second, nil)
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	idx, _, err := index.Open(dataDir)
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	defer idx.Close()

	srv, err := NewServer(Options{
		Listen:       "127.0.0.1:7842",
		Token:        testServerToken,
		DataDir:      dataDir,
		Store:        store,
		Index:        idx,
		CommitWorker: cw,
		AutoCommit:   true,
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	repoID := "demo-000000000001"
	var evs []spool.SpoolEvent
	for i := 0; i < 6; i++ {
		time.Sleep(time.Millisecond)
		evs = append(evs, makeTestSpoolEvent(t, repoID, "machine-"+string(rune('a'+i%3)), memory.EventDecision, "Concurrent decision "+string(rune('A'+i)), now.Add(time.Duration(i)*time.Minute)))
	}

	batches := [][]spool.SpoolEvent{
		{evs[4], evs[1], evs[0]},
		{evs[5], evs[2], evs[1]}, // overlaps evs[1]
		{evs[3], evs[2], evs[4]}, // overlaps evs[2], evs[4]
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	appliedTotal, dupTotal := 0, 0
	for _, batch := range batches {
		wg.Add(1)
		go func(bEvents []spool.SpoolEvent) {
			defer wg.Done()
			payload, _ := json.Marshal(map[string]any{"events": bEvents})
			req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(payload))
			req.Header.Set("Authorization", "Bearer "+testServerToken)
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("concurrent push code=%d body=%s", rec.Code, rec.Body.String())
				return
			}
			var pr syncclient.PushResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &pr); err != nil {
				t.Errorf("decode push resp: %v", err)
				return
			}
			mu.Lock()
			for _, r := range pr.Results {
				if r.Status == "applied" {
					appliedTotal++
				} else if r.Status == "duplicate" {
					dupTotal++
				}
			}
			mu.Unlock()
		}(batch)
	}
	wg.Wait()

	if appliedTotal != 6 || dupTotal != 3 {
		t.Fatalf("got applied=%d dup=%d, want 6, 3", appliedTotal, dupTotal)
	}

	all, err := store.LoadAllEvents(repoID)
	if err != nil || len(all) != 6 {
		t.Fatalf("expected 6 persisted events, got %d err=%v", len(all), err)
	}
	actual, ok, err := store.LoadState(repoID)
	if err != nil || !ok {
		t.Fatalf("LoadState failed: ok=%v err=%v", ok, err)
	}
	expected := memory.Reduce(repoID, "github.com/example/demo", all, now, store.CompactionConfig(), store.DedupThreshold())
	expected.Frontmatter.Revision = actual.Frontmatter.Revision
	expBytes, _ := memory.RenderState(expected)
	actBytes, _ := memory.RenderState(actual)
	if string(expBytes) != string(actBytes) {
		t.Fatalf("converged state mismatch:\nGOT:\n%s\nWANT:\n%s", string(actBytes), string(expBytes))
	}

	hits, err := idx.Search(context.Background(), index.SearchRequest{Query: "Concurrent", RepoID: repoID, Limit: 20})
	if err != nil || len(hits) != 6 {
		t.Fatalf("expected 6 FTS5 hits, got %d err=%v", len(hits), err)
	}
	if err := cw.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if cw.LastCommitAt().IsZero() {
		t.Fatal("expected clean git commit after concurrent pushes")
	}
}

func TestRequireAuthConstantTimeDigest(t *testing.T) {
	srv, _, _, _ := newTestServer(t, time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))

	httpSrv := srv.newHTTPServer()
	if httpSrv.ReadHeaderTimeout != 10*time.Second || httpSrv.ReadTimeout != 30*time.Second || httpSrv.WriteTimeout != 30*time.Second || httpSrv.IdleTimeout != 60*time.Second || httpSrv.MaxHeaderBytes != 1<<20 {
		t.Fatalf("unexpected http.Server timeouts/limits: %+v", httpSrv)
	}

	for _, tok := range []string{"", "short", testServerToken + "extra", "wrong-length-token"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("token %q got code=%d, want 401", tok, rec.Code)
		}
	}
}

func TestPutHandoffRFC3339ValidationAndLWW(t *testing.T) {
	now := time.Date(2026, 12, 24, 22, 0, 0, 0, time.UTC)
	srv, _, _, _ := newTestServer(t, now)
	repoID := "demo-000000000001"

	cases := []struct {
		name string
		doc  handoff.HandoffDoc
	}{
		{"invalid created_at", handoff.HandoffDoc{SchemaVersion: 1, RepoID: repoID, CreatedAt: "zzzz", ExpiresAt: now.Add(time.Hour).Format(time.RFC3339)}},
		{"invalid expires_at", handoff.HandoffDoc{SchemaVersion: 1, RepoID: repoID, CreatedAt: now.Format(time.RFC3339), ExpiresAt: "nope"}},
		{"oversize summary", handoff.HandoffDoc{SchemaVersion: 1, RepoID: repoID, CreatedAt: now.Format(time.RFC3339), ExpiresAt: now.Add(time.Hour).Format(time.RFC3339), Summary: strings.Repeat("a", handoff.MaxFieldBytes+1)}},
		{"secret in summary", handoff.HandoffDoc{SchemaVersion: 1, RepoID: repoID, CreatedAt: now.Format(time.RFC3339), ExpiresAt: now.Add(time.Hour).Format(time.RFC3339), Summary: "key AKIAIOSFODNN7EXAMPLE"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := json.Marshal(tc.doc)
			req := httptest.NewRequest(http.MethodPut, "/v1/projects/"+repoID+"/handoff", bytes.NewReader(b))
			req.Header.Set("Authorization", "Bearer "+testServerToken)
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s got code=%d body=%s, want 400", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// Seed 22:00:00Z, then send 19:00:00-04:00 (23:00:00Z, newer UTC despite smaller lexical string).
	first := handoff.HandoffDoc{
		SchemaVersion: 1, RepoID: repoID, FromAgent: "a",
		CreatedAt: "2026-12-24T22:00:00Z", ExpiresAt: "2026-12-25T22:00:00Z", Summary: "Older UTC",
	}
	b, _ := json.Marshal(first)
	req := httptest.NewRequest(http.MethodPut, "/v1/projects/"+repoID+"/handoff", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated":true`) {
		t.Fatalf("first put failed: %d %s", rec.Code, rec.Body.String())
	}

	newerTZ := first
	newerTZ.CreatedAt = "2026-12-24T19:00:00-04:00"
	newerTZ.Summary = "Newer UTC via offset"
	b, _ = json.Marshal(newerTZ)
	req = httptest.NewRequest(http.MethodPut, "/v1/projects/"+repoID+"/handoff", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated":true`) {
		t.Fatalf("expected non-UTC newer handoff accepted, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestPostSearch413AndTrailingJSON(t *testing.T) {
	srv, _, _, _ := newTestServer(t, time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))

	big := bytes.Repeat([]byte("x"), (64<<10)+10)
	req := httptest.NewRequest(http.MethodPost, "/v1/search", bytes.NewReader(big))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize search got code=%d body=%s, want 413", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/search", strings.NewReader(`{"query":"go"} {}`))
	req.Header.Set("Authorization", "Bearer "+testServerToken)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "trailing") {
		t.Fatalf("trailing json search got code=%d body=%s, want 400", rec.Code, rec.Body.String())
	}
}
