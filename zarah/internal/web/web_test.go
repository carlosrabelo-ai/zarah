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
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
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
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/zarah/", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/zarah/login" {
		t.Fatalf("GET /zarah/ got code=%d loc=%q, want 303 /zarah/login", rec.Code, rec.Header().Get("Location"))
	}
	assertSecurityHeaders(t, rec)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/zarah/login", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /zarah/login got code=%d, want 200", rec.Code)
	}
	assertSecurityHeaders(t, rec)
}

func TestLoginCookieAndLogoutFlow(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h := newAuthOnlyHandler(testWebToken, func() time.Time { return now })

	// Invalid token -> 401.
	form := url.Values{"token": {"wrong"}}
	req := httptest.NewRequest(http.MethodPost, "/zarah/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Invalid token.") {
		t.Fatalf("bad login got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Valid token -> 303 with HttpOnly SameSite=Strict cookie.
	form = url.Values{"token": {testWebToken}}
	req = httptest.NewRequest(http.MethodPost, "/zarah/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/zarah/" {
		t.Fatalf("valid login got code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookieName {
		t.Fatalf("expected session cookie, got %+v", cookies)
	}
	sc := cookies[0]
	if !sc.HttpOnly || sc.SameSite != http.SameSiteStrictMode || sc.Path != "/zarah/" {
		t.Fatalf("insecure cookie attributes: %+v", sc)
	}

	// Dashboard unlocked with valid cookie.
	req = httptest.NewRequest(http.MethodGet, "/zarah/", nil)
	req.AddCookie(sc)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated GET /zarah/ got %d", rec.Code)
	}
	assertSecurityHeaders(t, rec)

	// Tampered cookie rejected.
	tampered := *sc
	tampered.Value = sc.Value[:len(sc.Value)-1] + "0"
	if tampered.Value == sc.Value {
		tampered.Value = sc.Value[:len(sc.Value)-1] + "1"
	}
	req = httptest.NewRequest(http.MethodGet, "/zarah/", nil)
	req.AddCookie(&tampered)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/zarah/login" {
		t.Fatalf("tampered cookie got %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Logout expires cookie.
	req = httptest.NewRequest(http.MethodPost, "/zarah/logout", nil)
	req.AddCookie(sc)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/zarah/login" {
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
	req := httptest.NewRequest(http.MethodPost, "/zarah/login", strings.NewReader(form.Encode()))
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
	req := httptest.NewRequest(http.MethodGet, "/zarah/", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard got %d", rec.Code)
	}
	body := rec.Body.String()
	globalPos := strings.Index(body, "/zarah/projects/_global")
	demoPos := strings.Index(body, "/zarah/projects/demo-000000000001")
	if globalPos < 0 || demoPos < 0 || globalPos > demoPos {
		t.Fatalf("_global must be pinned before project (global=%d demo=%d)", globalPos, demoPos)
	}

	// Project page shows state section and active handoff card.
	req = httptest.NewRequest(http.MethodGet, "/zarah/projects/demo-000000000001", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Use embedded HTML templates") || !strings.Contains(rec.Body.String(), "Active UI review") {
		t.Fatalf("project page got %d:\n%s", rec.Code, rec.Body.String())
	}

	// Log page renders events.
	req = httptest.NewRequest(http.MethodGet, "/zarah/projects/demo-000000000001/log/2026-12-24", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Use embedded HTML templates") {
		t.Fatalf("log page got %d:\n%s", rec.Code, rec.Body.String())
	}

	// Static CSS works without auth.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/zarah/static/style.css", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("style.css got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestPathTraversalRejected400(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h, cookie, _, _ := newTestWebHandler(t, now)

	for _, target := range []string{
		"/zarah/projects/../etc/passwd",
		"/zarah/projects/%2e%2e/etc/passwd",
		"/zarah/projects/demo-000000000001/log/2026-99-99",
		"/zarah/projects/demo-000000000001/log/not-a-date",
		"/zarah/projects/INVALID",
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
		"/zarah/projects/demo-000000000001",
		"/zarah/projects/demo-000000000001/log/2026-12-24",
		"/zarah/search?q=script",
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

	req := httptest.NewRequest(http.MethodGet, "/zarah/search?q=sqlite&repo=demo-000000000001&type=DEAD_END", nil)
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
	req = httptest.NewRequest(http.MethodGet, "/zarah/search?q=sqlite&type=BAD", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid type got %d, want 400", rec.Code)
	}
}

func TestSearchWebTagAndTimeFilters(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	h, cookie, store, idx := newTestWebHandler(t, now)
	repoID := "demo-000000000001"

	r1, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Older sqlite storage engine choice",
		Tags:      []string{"sqlite", "arch"},
		MachineID: "dev",
		Now:       time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Append r1: %v", err)
	}
	if err := idx.UpsertEvent(context.Background(), r1.Event, r1.LogPath); err != nil {
		t.Fatalf("UpsertEvent r1: %v", err)
	}

	r2, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Newer sqlite wal mode tuning",
		Tags:      []string{"sqlite"},
		MachineID: "dev",
		Now:       time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Append r2: %v", err)
	}
	if err := idx.UpsertEvent(context.Background(), r2.Event, r2.LogPath); err != nil {
		t.Fatalf("UpsertEvent r2: %v", err)
	}

	get := func(target string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	cases := []struct {
		name    string
		target  string
		wantSub []string
		denySub []string
	}{
		{
			name:    "single tag",
			target:  "/zarah/search?q=sqlite&tag=arch",
			wantSub: []string{"1 result(s)", "Older", `name="tag"`, `name="since"`, `name="until"`, `value="arch"`},
			denySub: []string{"Newer"},
		},
		{
			name:    "comma separated tags AND",
			target:  "/zarah/search?q=sqlite&tag=sqlite,arch",
			wantSub: []string{"1 result(s)", "Older"},
			denySub: []string{"Newer"},
		},
		{
			name:    "since date bound",
			target:  "/zarah/search?q=sqlite&since=2026-02-01",
			wantSub: []string{"1 result(s)", "Newer", `value="2026-02-01"`},
			denySub: []string{"Older"},
		},
		{
			name:    "until date bound",
			target:  "/zarah/search?q=sqlite&until=2026-02-01",
			wantSub: []string{"1 result(s)", "Older", `value="2026-02-01"`},
			denySub: []string{"Newer"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := get(tc.target)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s got %d, want 200:\n%s", tc.target, rec.Code, rec.Body.String())
			}
			assertSecurityHeaders(t, rec)
			body := rec.Body.String()
			for _, s := range tc.wantSub {
				if !strings.Contains(body, s) {
					t.Errorf("%s missing %q in body:\n%s", tc.target, s, body)
				}
			}
			for _, s := range tc.denySub {
				if strings.Contains(body, s) {
					t.Errorf("%s unexpectedly contained %q in body:\n%s", tc.target, s, body)
				}
			}
		})
	}

	// Invalid filter parameters return 400 Bad Request.
	for _, bad := range []string{
		"/zarah/search?q=sqlite&tag=-bad",
		"/zarah/search?q=sqlite&since=not-a-date",
		"/zarah/search?q=sqlite&until=2026-99-99",
		"/zarah/search?q=sqlite&since=2026-06-01&until=2026-01-01",
		"/zarah/search?since=invalid",
	} {
		rec := get(bad)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s got %d, want 400", bad, rec.Code)
		}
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

	req := httptest.NewRequest(http.MethodGet, "/zarah/", nil)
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

func TestSearchQueryWithDoubleDotAllowed(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h, cookie, _, _ := newTestWebHandler(t, now)

	req := httptest.NewRequest(http.MethodGet, "/zarah/search?q=v1..v2", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /zarah/search?q=v1..v2 got %d, want 200:\n%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/zarah/projects/../_global", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("traversal path got %d, want 400", rec.Code)
	}
}

func TestHandoffOnlyProjectRenders200(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h, cookie, store, _ := newTestWebHandler(t, now)

	repoID := "hoonly-000000000001"
	if _, err := handoff.Capture(store, handoff.CaptureOptions{
		RepoID:    repoID,
		FromAgent: "codex",
		Summary:   "Initial handoff before state exists",
		NextStep:  "Record first decision",
		Now:       now,
	}); err != nil {
		t.Fatalf("Capture handoff: %v", err)
	}

	// Dashboard lists the handoff-only project.
	req := httptest.NewRequest(http.MethodGet, "/zarah/", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), repoID) {
		t.Fatalf("dashboard missing handoff-only project (code=%d):\n%s", rec.Code, rec.Body.String())
	}

	// Project page renders 200 with active handoff card and empty sections.
	req = httptest.NewRequest(http.MethodGet, "/zarah/projects/"+repoID, nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handoff-only project got %d, want 200:\n%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Initial handoff before state exists") || !strings.Contains(body, "0 / 1500") {
		t.Fatalf("unexpected handoff-only project body:\n%s", body)
	}
}

func TestLoginPostFormOnlyAndSecureCookie(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h := newAuthOnlyHandler(testWebToken, func() time.Time { return now })

	// Query-string token alone must be rejected.
	req := httptest.NewRequest(http.MethodPost, "/zarah/login?token="+testWebToken, nil)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("query token login got %d, want 401", rec.Code)
	}

	// Plain HTTP does not set Secure.
	form := url.Values{"token": {testWebToken}}
	req = httptest.NewRequest(http.MethodPost, "/zarah/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("plain HTTP login got %d, want 303", rec.Code)
	}
	if rec.Result().Cookies()[0].Secure {
		t.Fatalf("expected Secure=false over plain HTTP")
	}

	// X-Forwarded-Proto: https sets Secure=true on both login and logout cookies.
	req = httptest.NewRequest(http.MethodPost, "/zarah/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("proxied HTTPS login got %d, want 303", rec.Code)
	}
	sc := rec.Result().Cookies()[0]
	if !sc.Secure {
		t.Fatalf("expected Secure=true with X-Forwarded-Proto: https")
	}

	req = httptest.NewRequest(http.MethodPost, "/zarah/logout", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.AddCookie(sc)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("proxied HTTPS logout got %d, want 303", rec.Code)
	}
	outCookie := rec.Result().Cookies()[0]
	if !outCookie.Secure || outCookie.MaxAge >= 0 {
		t.Fatalf("expected Secure=true expired cookie on logout, got %+v", outCookie)
	}
}

func TestLoginRateLimit429(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	h := newAuthOnlyHandler(testWebToken, func() time.Time { return now })

	postLogin := func(ip, token string) *httptest.ResponseRecorder {
		form := url.Values{"token": {token}}
		req := httptest.NewRequest(http.MethodPost, "/zarah/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = ip + ":12345"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for i := 0; i < maxLoginFailuresPerMin; i++ {
		rec := postLogin("192.0.2.10", "wrong")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d got %d, want 401", i+1, rec.Code)
		}
	}

	// 11th attempt from the same IP is rate-limited even with the right token.
	rec := postLogin("192.0.2.10", testWebToken)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("11th attempt got %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429 response")
	}

	// A different IP is unaffected.
	rec = postLogin("192.0.2.20", testWebToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("other IP got %d, want 303", rec.Code)
	}

	// After the sliding window expires, the original IP can log in again.
	now = now.Add(loginRateWindow + time.Second)
	rec = postLogin("192.0.2.10", testWebToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("original IP after window got %d, want 303", rec.Code)
	}
}

func TestWebHistoryPageAndInvalidID400(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	h, cookie, store, _ := newTestWebHandler(t, now)
	const repoID = "demo-000000000001"

	v1, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Initial choice <script>alert(1)</script>",
		Tags:      []string{"arch"},
		MachineID: "dev",
		Now:       time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("append v1: %v", err)
	}
	v2, err := store.Append(memory.AppendRequest{
		RepoID:     repoID,
		Type:       memory.EventDecision,
		Content:    "Updated decision replacing v1",
		Supersedes: v1.Event.ID.String(),
		MachineID:  "dev",
		Now:        time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("append v2: %v", err)
	}
	ret, err := store.Append(memory.AppendRequest{
		RepoID:     repoID,
		Type:       memory.EventRetract,
		Content:    "Obsoleted during review",
		Supersedes: v2.Event.ID.String(),
		MachineID:  "dev",
		Now:        time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("append retract: %v", err)
	}

	v1ID := v1.Event.ID.String()
	v2ID := v2.Event.ID.String()
	retID := ret.Event.ID.String()

	// Unauthenticated request redirects to login.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/zarah/projects/"+repoID+"/history/"+v1ID, nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/zarah/login" {
		t.Fatalf("unauth history got code=%d loc=%q, want 303 /zarah/login", rec.Code, rec.Header().Get("Location"))
	}

	// Log page links to history page.
	req := httptest.NewRequest(http.MethodGet, "/zarah/projects/"+repoID+"/log/2026-06-10", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	wantLink := "/zarah/projects/" + repoID + "/history/" + v1ID
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), wantLink) {
		t.Fatalf("log page missing link %s (code=%d):\n%s", wantLink, rec.Code, rec.Body.String())
	}

	// History timeline renders ordered nodes, statuses, and escapes XSS payload.
	req = httptest.NewRequest(http.MethodGet, wantLink, nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("history page got %d, want 200:\n%s", rec.Code, rec.Body.String())
	}
	assertSecurityHeaders(t, rec)
	body := rec.Body.String()
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("history page leaked unescaped script tag:\n%s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("history page missing escaped script payload:\n%s", body)
	}
	pos1 := strings.Index(body, v1ID)
	pos2 := strings.Index(body, v2ID)
	pos3 := strings.Index(body, retID)
	if pos1 < 0 || pos2 < 0 || pos3 < 0 || !(pos1 < pos2 && pos2 < pos3) {
		t.Fatalf("history nodes not ordered oldest->newest (pos=%d,%d,%d):\n%s", pos1, pos2, pos3, body)
	}
	for _, want := range []string{"superseded", "retracted", "RETRACT", "(target)"} {
		if !strings.Contains(body, want) {
			t.Errorf("history page missing %q:\n%s", want, body)
		}
	}

	// Invalid repoID and eventID return 400.
	for _, bad := range []string{
		"/zarah/projects/INVALID/history/" + v1ID,
		"/zarah/projects/" + repoID + "/history/not-a-uuid",
	} {
		req = httptest.NewRequest(http.MethodGet, bad, nil)
		req.AddCookie(cookie)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s got %d, want 400", bad, rec.Code)
		}
	}

	// Missing valid UUIDv7 returns 404.
	missingID, err := uuidv7.New()
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/zarah/projects/"+repoID+"/history/"+missingID.String(), nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing event history got %d, want 404", rec.Code)
	}
}

func TestTimezoneFormattingAndVisitedLinkStyles(t *testing.T) {
	loc, err := time.LoadLocation("America/Manaus")
	if err != nil {
		t.Fatalf("LoadLocation America/Manaus: %v", err)
	}
	now := time.Date(2026, 12, 24, 15, 30, 45, 0, time.UTC)
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	idx, _, err := index.Open(dataDir)
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	t.Cleanup(func() { _ = idx.Close() })

	const repoID = "tzdemo-000000000001"
	res, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Timezone display test entry",
		Tags:      []string{"tz"},
		MachineID: "dev",
		Now:       now,
	})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := idx.UpsertEvent(context.Background(), res.Event, res.LogPath); err != nil {
		t.Fatalf("UpsertEvent: %v", err)
	}
	if _, err := handoff.Capture(store, handoff.CaptureOptions{
		RepoID:    repoID,
		FromAgent: "claude-code",
		Summary:   "Review timezone display",
		NextStep:  "Verify rendered offset",
		Now:       now,
	}); err != nil {
		t.Fatalf("Capture handoff: %v", err)
	}

	h, err := NewHandler(Options{
		DataDir:  dataDir,
		Token:    testWebToken,
		Version:  "test",
		Store:    store,
		Index:    idx,
		Location: loc,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	form := url.Values{"token": {testWebToken}}
	loginReq := httptest.NewRequest(http.MethodPost, "/zarah/login", strings.NewReader(form.Encode()))
	loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, loginReq)
	cookie := loginRec.Result().Cookies()[0]

	pages := []struct {
		path    string
		wantSub []string
	}{
		{
			path:    "/zarah/",
			wantSub: []string{"America/Manaus (-04:00)", "2026-12-24 11:30", `datetime="2026-12-24T15:30:45Z"`},
		},
		{
			path:    "/zarah/projects/" + repoID,
			wantSub: []string{"America/Manaus (-04:00)", "2026-12-24 11:30", `datetime="2026-12-24T15:30:45Z"`, "2026-12-27 11:30"},
		},
		{
			path:    "/zarah/projects/" + repoID + "/log/2026-12-24",
			wantSub: []string{"America/Manaus (-04:00)", "2026-12-24 11:30:45", `datetime="2026-12-24T15:30:45Z"`},
		},
		{
			path:    "/zarah/projects/" + repoID + "/history/" + res.Event.ID.String(),
			wantSub: []string{"America/Manaus (-04:00)", "2026-12-24 11:30:45", `datetime="2026-12-24T15:30:45Z"`},
		},
		{
			path:    "/zarah/search?q=Timezone",
			wantSub: []string{"America/Manaus (-04:00)", "2026-12-24 11:30", `datetime="2026-12-24T15:30:45Z"`},
		},
	}

	for _, tc := range pages {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s got %d, want 200", tc.path, rec.Code)
		}
		assertSecurityHeaders(t, rec)
		body := rec.Body.String()
		if strings.Contains(body, `style="`) {
			t.Errorf("%s contains inline style attribute violating CSP style-src 'self'", tc.path)
		}
		for _, want := range tc.wantSub {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %q in body:\n%s", tc.path, want, body)
			}
		}
	}

	// Stylesheet explicitly overrides :visited link color.
	cssRec := httptest.NewRecorder()
	h.ServeHTTP(cssRec, httptest.NewRequest(http.MethodGet, "/zarah/static/style.css", nil))
	if cssRec.Code != http.StatusOK {
		t.Fatalf("style.css got %d, want 200", cssRec.Code)
	}
	if !strings.Contains(cssRec.Body.String(), "a:visited") {
		t.Fatalf("style.css must explicitly style a:visited")
	}
}
