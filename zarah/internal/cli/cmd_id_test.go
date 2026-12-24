package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

func TestIDCommand(t *testing.T) {
	dataDir := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "sample-app")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	var plainOut, errBuf bytes.Buffer
	code := Run([]string{"--data-dir", dataDir, "id", "--project", projDir}, strings.NewReader(""), &plainOut, &errBuf, "dev")
	if code != 0 {
		t.Fatalf("plain id failed: code=%d stderr=%q", code, errBuf.String())
	}
	repoID := strings.TrimSpace(plainOut.String())
	if !projectid.IsValidRepoID(repoID) {
		t.Fatalf("invalid repo_id: %q", repoID)
	}

	var jsonOut bytes.Buffer
	errBuf.Reset()
	code = Run([]string{"--data-dir", dataDir, "id", "--project", projDir, "--json", "--pin"}, strings.NewReader(""), &jsonOut, &errBuf, "dev")
	if code != 0 {
		t.Fatalf("json+pin id failed: code=%d stderr=%q", code, errBuf.String())
	}
	var id projectid.Identity
	if err := json.Unmarshal(jsonOut.Bytes(), &id); err != nil {
		t.Fatalf("unmarshal json failed: %v\n%s", err, jsonOut.String())
	}
	if id.RepoID != repoID || id.Source != "local-registry" {
		t.Fatalf("unexpected identity: %+v", id)
	}

	pinnedBytes, err := os.ReadFile(filepath.Join(projDir, ".zarah-id"))
	if err != nil {
		t.Fatalf("expected .zarah-id to be created: %v", err)
	}
	if strings.TrimSpace(string(pinnedBytes)) != repoID {
		t.Fatalf("pinned content = %q, want %q", string(pinnedBytes), repoID)
	}

	jsonOut.Reset()
	errBuf.Reset()
	code = Run([]string{"--data-dir", dataDir, "id", "--project", projDir, "--json"}, strings.NewReader(""), &jsonOut, &errBuf, "dev")
	if code != 0 {
		t.Fatalf("post-pin id failed: code=%d stderr=%q", code, errBuf.String())
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &id); err != nil {
		t.Fatal(err)
	}
	if id.Source != "zarah-id" {
		t.Fatalf("Source after pin = %q, want zarah-id", id.Source)
	}

	t.Run("invalid .zarah-id exits 2", func(t *testing.T) {
		badDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(badDir, ".zarah-id"), []byte("BAD!\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var out, stderr bytes.Buffer
		rc := Run([]string{"--data-dir", dataDir, "id", "--project", badDir}, strings.NewReader(""), &out, &stderr, "dev")
		if rc != 2 {
			t.Fatalf("code = %d, want 2 (stderr=%q)", rc, stderr.String())
		}
	})

	t.Run("invalid flag exits 2", func(t *testing.T) {
		var out, stderr bytes.Buffer
		rc := Run([]string{"id", "--unknown"}, strings.NewReader(""), &out, &stderr, "dev")
		if rc != 2 {
			t.Fatalf("code = %d, want 2", rc)
		}
	})
}
