package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	sessionCookieName = "zarah_session"
	sessionTTL        = 12 * time.Hour
	sessionMaxAge     = 43200
	maxLoginBodyBytes = 4096
	cspHeaderValue    = "default-src 'self'; style-src 'self'; script-src 'none'; frame-ancestors 'none'"
)

type sessionAuth struct {
	token  string
	key    []byte
	now    func() time.Time
	render func(w http.ResponseWriter, status int, errMsg string)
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
		token:  token,
		key:    sum[:],
		now:    now,
		render: renderLogin,
	}
}

func defaultRenderLogin(w http.ResponseWriter, status int, errMsg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	msgHTML := ""
	if errMsg != "" {
		msgHTML = `<p class="error">` + html.EscapeString(errMsg) + `</p>`
	}
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>zarah login</title></head><body><h1>zarah</h1>%s<form method="post" action="/web/login"><input type="password" name="token" required><button type="submit">Sign in</button></form></body></html>`, msgHTML)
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
			http.Redirect(w, r, "/web/login", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

func (a *sessionAuth) handleLoginGet(w http.ResponseWriter, r *http.Request) {
	if a.isAuthenticated(r) {
		http.Redirect(w, r, "/web/", http.StatusSeeOther)
		return
	}
	a.render(w, http.StatusOK, "")
}

func (a *sessionAuth) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)
	if err := r.ParseForm(); err != nil {
		a.render(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	provided := []byte(r.FormValue("token"))
	expected := []byte(a.token)
	if len(provided) != len(expected) || subtle.ConstantTimeCompare(provided, expected) != 1 {
		a.render(w, http.StatusUnauthorized, "Invalid token.")
		return
	}
	exp := a.now().UTC().Add(sessionTTL).Unix()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    a.sign(exp),
		Path:     "/web/",
		MaxAge:   sessionMaxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/web/", http.StatusSeeOther)
}

func (a *sessionAuth) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/web/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/web/login", http.StatusSeeOther)
}

func newAuthOnlyHandler(token string, now func() time.Time) http.Handler {
	auth := newSessionAuth(token, now, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /web/login", auth.handleLoginGet)
	mux.HandleFunc("POST /web/login", auth.handleLoginPost)
	mux.HandleFunc("POST /web/logout", auth.requireSession(auth.handleLogout))
	mux.HandleFunc("GET /web/{$}", auth.requireSession(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html><body>dashboard</body></html>"))
	}))
	return applySecurityHeaders(mux)
}
