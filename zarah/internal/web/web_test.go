package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

const testWebToken = "0123456789abcdef0123456789abcdef"

func assertSecurityHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "script-src 'none'") {
		t.Errorf("missing strict CSP header: %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer", got)
	}
}

func TestUnauthenticatedRedirectsToLogin(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h := newAuthOnlyHandler(testWebToken, func() time.Time { return now })

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/web/", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/web/login" {
		t.Fatalf("GET /web/ got code=%d loc=%q, want 303 /web/login", rec.Code, rec.Header().Get("Location"))
	}
	assertSecurityHeaders(t, rec)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/web/login", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /web/login got code=%d, want 200", rec.Code)
	}
	assertSecurityHeaders(t, rec)
}

func TestLoginCookieAndLogoutFlow(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h := newAuthOnlyHandler(testWebToken, func() time.Time { return now })

	// Invalid token -> 401.
	form := url.Values{"token": {"wrong"}}
	req := httptest.NewRequest(http.MethodPost, "/web/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Invalid token.") {
		t.Fatalf("bad login got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Valid token -> 303 with HttpOnly SameSite=Strict cookie.
	form = url.Values{"token": {testWebToken}}
	req = httptest.NewRequest(http.MethodPost, "/web/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/web/" {
		t.Fatalf("valid login got code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookieName {
		t.Fatalf("expected session cookie, got %+v", cookies)
	}
	sc := cookies[0]
	if !sc.HttpOnly || sc.SameSite != http.SameSiteStrictMode || sc.Path != "/web/" {
		t.Fatalf("insecure cookie attributes: %+v", sc)
	}

	// Dashboard unlocked with valid cookie.
	req = httptest.NewRequest(http.MethodGet, "/web/", nil)
	req.AddCookie(sc)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated GET /web/ got %d", rec.Code)
	}
	assertSecurityHeaders(t, rec)

	// Tampered cookie rejected.
	tampered := *sc
	tampered.Value = sc.Value[:len(sc.Value)-1] + "0"
	if tampered.Value == sc.Value {
		tampered.Value = sc.Value[:len(sc.Value)-1] + "1"
	}
	req = httptest.NewRequest(http.MethodGet, "/web/", nil)
	req.AddCookie(&tampered)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/web/login" {
		t.Fatalf("tampered cookie got %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Logout expires cookie.
	req = httptest.NewRequest(http.MethodPost, "/web/logout", nil)
	req.AddCookie(sc)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/web/login" {
		t.Fatalf("logout got %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	outCookies := rec.Result().Cookies()
	if len(outCookies) != 1 || outCookies[0].MaxAge >= 0 {
		t.Fatalf("expected expired cookie on logout, got %+v", outCookies)
	}
}

func newTestWebHandler(t *testing.T, now time.Time) (http.Handler, *http.Cookie, *memory.Store, *index.Index) {
	t.Helper()
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	idx, _, err := index.Open(dataDir)
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	t.Cleanup(func() { _ = idx.Close() })

	h, err := NewHandler(Options{
		DataDir: dataDir,
		Token:   testWebToken,
		Version: "test",
		Store:   store,
		Index:   idx,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	form := url.Values{"token": {testWebToken}}
	req := httptest.NewRequest(http.MethodPost, "/web/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return h, rec.Result().Cookies()[0], store, idx
}

func TestDashboardProjectAndLogPages(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h, cookie, store, _ := newTestWebHandler(t, now)

	if _, err := store.Append(memory.AppendRequest{
		RepoID:    "demo-000000000001",
		Type:      memory.EventDecision,
		Content:   "Use embedded HTML templates",
		Tags:      []string{"web"},
		MachineID: "dev",
		Now:       now,
	}); err != nil {
		t.Fatalf("Append project: %v", err)
	}
	if _, err := store.Append(memory.AppendRequest{
		RepoID:    "_global",
		Type:      memory.EventDecision,
		Content:   "Prefer concise Go code",
		MachineID: "dev",
		Now:       now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("Append _global: %v", err)
	}
	if _, err := handoff.Capture(store, handoff.CaptureOptions{
		RepoID:    "demo-000000000001",
		FromAgent: "claude-code",
		Summary:   "Active UI review",
		NextStep:  "Verify CSP headers",
		Now:       now,
	}); err != nil {
		t.Fatalf("Capture handoff: %v", err)
	}

	// Dashboard pins _global first even though older.
	req := httptest.NewRequest(http.MethodGet, "/web/", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard got %d", rec.Code)
	}
	body := rec.Body.String()
	globalPos := strings.Index(body, "/web/projects/_global")
	demoPos := strings.Index(body, "/web/projects/demo-000000000001")
	if globalPos < 0 || demoPos < 0 || globalPos > demoPos {
		t.Fatalf("_global must be pinned before project (global=%d demo=%d)", globalPos, demoPos)
	}

	// Project page shows state section and active handoff card.
	req = httptest.NewRequest(http.MethodGet, "/web/projects/demo-000000000001", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Use embedded HTML templates") || !strings.Contains(rec.Body.String(), "Active UI review") {
		t.Fatalf("project page got %d:\n%s", rec.Code, rec.Body.String())
	}

	// Log page renders events.
	req = httptest.NewRequest(http.MethodGet, "/web/projects/demo-000000000001/log/2026-12-24", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Use embedded HTML templates") {
		t.Fatalf("log page got %d:\n%s", rec.Code, rec.Body.String())
	}

	// Static CSS works without auth.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/web/static/style.css", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("style.css got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestPathTraversalRejected400(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h, cookie, _, _ := newTestWebHandler(t, now)

	for _, target := range []string{
		"/web/projects/../etc/passwd",
		"/web/projects/%2e%2e/etc/passwd",
		"/web/projects/demo-000000000001/log/2026-99-99",
		"/web/projects/demo-000000000001/log/not-a-date",
		"/web/projects/INVALID",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s got code=%d, want 400", target, rec.Code)
		}
	}
}

func TestXSSPayloadAutoEscapedAndCSPHeader(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h, cookie, store, idx := newTestWebHandler(t, now)
	res, err := store.Append(memory.AppendRequest{
		RepoID:    "demo-000000000001",
		Type:      memory.EventDecision,
		Content:   "<script>alert(1)</script> safe text",
		MachineID: "dev",
		Now:       now,
	})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := idx.UpsertEvent(context.Background(), res.Event, res.LogPath); err != nil {
		t.Fatalf("UpsertEvent: %v", err)
	}

	for _, path := range []string{
		"/web/projects/demo-000000000001",
		"/web/projects/demo-000000000001/log/2026-12-24",
		"/web/search?q=script",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s got %d", path, rec.Code)
		}
		assertSecurityHeaders(t, rec)
		body := rec.Body.String()
		if strings.Contains(body, "<script>alert(1)</script>") {
			t.Fatalf("%s leaked unescaped <script> tag:\n%s", path, body)
		}
		if !strings.Contains(body, "&lt;") || !strings.Contains(body, "&gt;") {
			t.Fatalf("%s missing escaped HTML payload:\n%s", path, body)
		}
	}
}

func TestSearchPageRendersFTSHits(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h, cookie, store, idx := newTestWebHandler(t, now)
	res, err := store.Append(memory.AppendRequest{
		RepoID:    "demo-000000000001",
		Type:      memory.EventDeadEnd,
		Content:   "Avoid CGO sqlite driver for static release builds",
		Tags:      []string{"sqlite"},
		MachineID: "dev",
		Now:       now,
	})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := idx.UpsertEvent(context.Background(), res.Event, res.LogPath); err != nil {
		t.Fatalf("UpsertEvent: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/web/search?q=sqlite&repo=demo-000000000001&type=DEAD_END", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("search got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "1 result(s)") || !strings.Contains(body, "DEAD_END") || !strings.Contains(body, "demo-000000000001") {
		t.Fatalf("unexpected search page body:\n%s", body)
	}

	// Invalid filter params return 400.
	req = httptest.NewRequest(http.MethodGet, "/web/search?q=sqlite&type=BAD", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid type got %d, want 400", rec.Code)
	}
}

func TestDashboardHidesEmptyLockOnlyDirectory(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h, cookie, store, _ := newTestWebHandler(t, now)

	ghostDir := store.ProjectDir("ghost-000000000001")
	if err := os.MkdirAll(ghostDir, 0o755); err != nil {
		t.Fatalf("mkdir ghost: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ghostDir, ".lock"), nil, 0o644); err != nil {
		t.Fatalf("write .lock: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/web/", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "ghost-000000000001") {
		t.Fatalf("dashboard must ignore empty .lock-only directory:\n%s", rec.Body.String())
	}
}
