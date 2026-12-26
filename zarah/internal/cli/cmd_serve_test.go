package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/server"
	"github.com/carlosrabelo/zarah/zarah/internal/web"
)

func TestServeCommandValidation(t *testing.T) {
	dataDir := t.TempDir()

	t.Run("bad listen address exits 2 with exact message", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		rc := Run([]string{"--data-dir", dataDir, "serve", "--listen", "bad-addr"}, nil, &out, &errBuf, "test")
		if rc != exitUsage {
			t.Fatalf("rc=%d, want 2 (stderr=%s)", rc, errBuf.String())
		}
		want := `zarah serve: invalid listen address "bad-addr"`
		if !strings.Contains(errBuf.String(), want) {
			t.Fatalf("stderr=%q missing %q", errBuf.String(), want)
		}
	})

	t.Run("short or missing token exits 2", func(t *testing.T) {
		t.Setenv("ZARAH_SERVER_TOKEN", "too-short")
		var out, errBuf bytes.Buffer
		rc := Run([]string{"--data-dir", dataDir, "serve", "--listen", "127.0.0.1:17842"}, nil, &out, &errBuf, "test")
		if rc != exitUsage {
			t.Fatalf("rc=%d, want 2 (stderr=%s)", rc, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "at least 32 bytes") {
			t.Fatalf("unexpected stderr=%q", errBuf.String())
		}
	})

	t.Run("invalid commit interval exits 2", func(t *testing.T) {
		t.Setenv("ZARAH_SERVER_TOKEN", "0123456789abcdef0123456789abcdef")
		var out, errBuf bytes.Buffer
		rc := Run([]string{"--data-dir", dataDir, "serve", "--commit-interval", "-5"}, nil, &out, &errBuf, "test")
		if rc != exitUsage {
			t.Fatalf("rc=%d, want 2 (stderr=%s)", rc, errBuf.String())
		}
	})

	t.Run("help mentions --web and --timezone flags", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		rc := Run([]string{"serve", "--help"}, nil, &out, &errBuf, "test")
		if rc != exitOK || !strings.Contains(out.String(), "--web") || !strings.Contains(out.String(), "--timezone") {
			t.Fatalf("help rc=%d out=%q", rc, out.String())
		}
	})

	t.Run("invalid timezone exits 2", func(t *testing.T) {
		t.Setenv("ZARAH_SERVER_TOKEN", "0123456789abcdef0123456789abcdef")
		var out, errBuf bytes.Buffer
		rc := Run([]string{"--data-dir", dataDir, "serve", "--timezone", "Invalid/Zone"}, nil, &out, &errBuf, "test")
		if rc != exitUsage {
			t.Fatalf("rc=%d, want 2 (stderr=%s)", rc, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "invalid server.timezone") {
			t.Fatalf("unexpected stderr=%q", errBuf.String())
		}
	})

	t.Run("mounted web console redirects 303 and unmounted returns 404", func(t *testing.T) {
		tok := "0123456789abcdef0123456789abcdef"
		s1, err := server.NewServer(server.Options{Listen: "127.0.0.1:7842", Token: tok, DataDir: dataDir})
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}
		rec := httptest.NewRecorder()
		s1.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, web.MountPath, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("without --web expected 404, got %d", rec.Code)
		}

		wh, err := web.NewHandler(web.Options{DataDir: dataDir, Token: tok, Version: "test"})
		if err != nil {
			t.Fatalf("web.NewHandler: %v", err)
		}
		s1.MountHandler(web.MountPath, wh)
		rec = httptest.NewRecorder()
		s1.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, web.MountPath, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != web.BasePath+"/login" {
			t.Fatalf("with --web expected 303 %s/login, got %d %q", web.BasePath, rec.Code, rec.Header().Get("Location"))
		}

		// Legacy /web/ route is no longer mounted.
		rec = httptest.NewRecorder()
		s1.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/web/", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("legacy /web/ expected 404, got %d", rec.Code)
		}

		// Missing trailing slash redirects to /zarah/.
		rec = httptest.NewRecorder()
		s1.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, web.BasePath, nil))
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != web.MountPath {
			t.Fatalf("GET %s expected 301 %s, got %d %q", web.BasePath, web.MountPath, rec.Code, rec.Header().Get("Location"))
		}
	})
}
