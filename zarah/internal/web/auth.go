package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName      = "zarah_session"
	sessionTTL             = 12 * time.Hour
	sessionMaxAge          = 43200
	maxLoginBodyBytes      = 4096
	maxLoginFailuresPerMin = 10
	loginRateWindow        = time.Minute
	cspHeaderValue         = "default-src 'self'; style-src 'self'; script-src 'none'; frame-ancestors 'none'"
)

type sessionAuth struct {
	tokenDigest [sha256.Size]byte
	key         []byte
	now         func() time.Time
	render      func(w http.ResponseWriter, status int, errMsg string)

	mu       sync.Mutex
	failures map[string][]time.Time
}

func newSessionAuth(token string, now func() time.Time, renderLogin func(http.ResponseWriter, int, string)) *sessionAuth {
	sum := sha256.Sum256([]byte("zarah-web-session:" + token))
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	if renderLogin == nil {
		renderLogin = defaultRenderLogin
	}
	return &sessionAuth{
		tokenDigest: sha256.Sum256([]byte(token)),
		key:         sum[:],
		now:         now,
		render:      renderLogin,
		failures:    make(map[string][]time.Time),
	}
}

func isSecureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (a *sessionAuth) pruneLocked(ip string, now time.Time) []time.Time {
	cutoff := now.Add(-loginRateWindow)
	entries := a.failures[ip]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) == 0 {
		delete(a.failures, ip)
		return nil
	}
	a.failures[ip] = kept
	return kept
}

func (a *sessionAuth) isRateLimited(ip string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.pruneLocked(ip, now)) >= maxLoginFailuresPerMin
}

func (a *sessionAuth) recordFailure(ip string, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	kept := a.pruneLocked(ip, now)
	a.failures[ip] = append(kept, now)
}

func (a *sessionAuth) clearFailures(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.failures, ip)
}

func defaultRenderLogin(w http.ResponseWriter, status int, errMsg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	msgHTML := ""
	if errMsg != "" {
		msgHTML = `<p class="error">` + html.EscapeString(errMsg) + `</p>`
	}
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>zarah login</title></head><body><h1>zarah</h1>%s<form method="post" action="`+BasePath+`/login"><input type="password" name="token" required><button type="submit">Sign in</button></form></body></html>`, msgHTML)
}

func applySecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", cspHeaderValue)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (a *sessionAuth) sign(expUnix int64) string {
	expStr := strconv.FormatInt(expUnix, 10)
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(expStr))
	return expStr + "." + hex.EncodeToString(mac.Sum(nil))
}

func (a *sessionAuth) verify(cookieVal string) bool {
	parts := strings.SplitN(cookieVal, ".", 2)
	if len(parts) != 2 {
		return false
	}
	expStr, sigHex := parts[0], parts[1]
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return false
	}
	if a.now().UTC().Unix() > expUnix {
		return false
	}
	sig, err := hex.DecodeString(sigHex)
	if err != nil || len(sig) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(expStr))
	return hmac.Equal(sig, mac.Sum(nil))
}

func (a *sessionAuth) isAuthenticated(r *http.Request) bool {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	return a.verify(c.Value)
}

func (a *sessionAuth) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.isAuthenticated(r) {
			http.Redirect(w, r, BasePath+"/login", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

func (a *sessionAuth) handleLoginGet(w http.ResponseWriter, r *http.Request) {
	if a.isAuthenticated(r) {
		http.Redirect(w, r, MountPath, http.StatusSeeOther)
		return
	}
	a.render(w, http.StatusOK, "")
}

func (a *sessionAuth) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	now := a.now().UTC()
	ip := clientIP(r)
	if a.isRateLimited(ip, now) {
		w.Header().Set("Retry-After", "60")
		a.render(w, http.StatusTooManyRequests, "Too many login attempts. Try again later.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)
	if err := r.ParseForm(); err != nil {
		a.render(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	provided := sha256.Sum256([]byte(r.PostFormValue("token")))
	if subtle.ConstantTimeCompare(provided[:], a.tokenDigest[:]) != 1 {
		a.recordFailure(ip, now)
		a.render(w, http.StatusUnauthorized, "Invalid token.")
		return
	}
	a.clearFailures(ip)
	exp := now.Add(sessionTTL).Unix()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    a.sign(exp),
		Path:     MountPath,
		MaxAge:   sessionMaxAge,
		HttpOnly: true,
		Secure:   isSecureRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, MountPath, http.StatusSeeOther)
}

func (a *sessionAuth) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     MountPath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isSecureRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, BasePath+"/login", http.StatusSeeOther)
}

func newAuthOnlyHandler(token string, now func() time.Time) http.Handler {
	auth := newSessionAuth(token, now, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+BasePath+"/login", auth.handleLoginGet)
	mux.HandleFunc("POST "+BasePath+"/login", auth.handleLoginPost)
	mux.HandleFunc("POST "+BasePath+"/logout", auth.requireSession(auth.handleLogout))
	mux.HandleFunc("GET "+BasePath+"/{$}", auth.requireSession(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html><body>dashboard</body></html>"))
	}))
	return applySecurityHeaders(mux)
}
