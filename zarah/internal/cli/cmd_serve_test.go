package cli

import (
	"bytes"
	"strings"
	"testing"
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
}
