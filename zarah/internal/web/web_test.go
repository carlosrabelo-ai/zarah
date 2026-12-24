package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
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
