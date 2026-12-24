package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
