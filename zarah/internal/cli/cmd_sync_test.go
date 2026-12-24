package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/syncclient"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func TestSpoolStatusCommand(t *testing.T) {
	dataDir := t.TempDir()
	q := spool.NewQueue(dataDir)

	id1, _ := uuidv7.New()
	id2, _ := uuidv7.New()
	_, err := q.Enqueue(spool.FromMemoryEvent(memory.Event{
		ID:        id1,
		RepoID:    "demo-000000000001",
		Type:      memory.EventDecision,
		Content:   "Pending note",
		Timestamp: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		MachineID: "dev",
	}, ""))
	if err != nil {
		t.Fatalf("Enqueue id1: %v", err)
	}
	_, err = q.Enqueue(spool.FromMemoryEvent(memory.Event{
		ID:        id2,
		RepoID:    "demo-000000000001",
		Type:      memory.EventNext,
		Content:   "Rejected note",
		Timestamp: time.Date(2026, 12, 24, 10, 1, 0, 0, time.UTC),
		MachineID: "dev",
	}, ""))
	if err != nil {
		t.Fatalf("Enqueue id2: %v", err)
	}
	if err := q.Reject(id2.String(), "bad"); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	corruptDir := filepath.Join(dataDir, "spool", "corrupt")
	if err := os.MkdirAll(corruptDir, 0o755); err != nil {
		t.Fatalf("mkdir corrupt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(corruptDir, "broken.json"), []byte("{"), 0o644); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--data-dir", dataDir, "spool", "status", "--json"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("spool status --json rc=%d stderr=%s", rc, errBuf.String())
	}
	var st spool.Status
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v\n%s", err, out.String())
	}
	if st.Pending != 1 || st.Corrupt != 1 || st.Rejected != 1 || st.OldestID != id1.String() {
		t.Fatalf("unexpected status: %+v", st)
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "spool", "status"}, nil, &out, &errBuf, "test"); rc != exitOK {
		t.Fatalf("spool status rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "pending=1 corrupt=1 rejected=1") {
		t.Fatalf("unexpected text output: %q", out.String())
	}

	if rc := Run([]string{"--data-dir", dataDir, "spool", "unknown"}, nil, &out, &errBuf, "test"); rc != exitUsage {
		t.Fatalf("unknown subcommand rc=%d, want 2", rc)
	}
}

func TestSyncCommandFlowAndExitCodes(t *testing.T) {
	dataDir := t.TempDir()
	repoID := "demo-000000000001"

	t.Run("invalid flags and bad server_url exit 2", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if rc := Run([]string{"--data-dir", dataDir, "sync", "--push-only", "--pull-only"}, nil, &out, &errBuf, "test"); rc != exitUsage {
			t.Fatalf("push+pull rc=%d, want 2", rc)
		}
		t.Setenv("ZARAH_SERVER_URL", "ftp://bad-scheme")
		if rc := Run([]string{"--data-dir", dataDir, "sync", "--repo-id", repoID}, nil, &out, &errBuf, "test"); rc != exitUsage {
			t.Fatalf("bad server_url rc=%d, want 2", rc)
		}
	})

	t.Run("401 exits 3", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()
		t.Setenv("ZARAH_SERVER_URL", srv.URL)
		t.Setenv("ZARAH_SYNC_TOKEN", "wrong")

		var out, errBuf bytes.Buffer
		if rc := Run([]string{"--data-dir", dataDir, "sync", "--repo-id", repoID}, nil, &out, &errBuf, "test"); rc != exitAuth {
			t.Fatalf("401 rc=%d, want 3 (stderr=%s)", rc, errBuf.String())
		}
	})

	t.Run("offline append then sync clears spool", func(t *testing.T) {
		t.Setenv("ZARAH_SYNC_ENABLED", "true")
		t.Setenv("ZARAH_SERVER_URL", "http://127.0.0.1:1")
		var out, errBuf bytes.Buffer
		if rc := Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "DECISION", "Offline note"}, nil, &out, &errBuf, "test"); rc != exitOK {
			t.Fatalf("append rc=%d stderr=%s", rc, errBuf.String())
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/events":
				var req struct {
					Events []spool.SpoolEvent `json:"events"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				results := make([]syncclient.EventResult, 0, len(req.Events))
				for _, ev := range req.Events {
					results = append(results, syncclient.EventResult{EventID: ev.EventID, Status: "applied"})
				}
				_ = json.NewEncoder(w).Encode(syncclient.PushResponse{Results: results})
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
				_ = json.NewEncoder(w).Encode(syncclient.PullEventsResponse{RepoID: repoID, Events: []spool.SpoolEvent{}})
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/state"):
				w.WriteHeader(http.StatusNotFound)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/handoff"):
				w.WriteHeader(http.StatusNotFound)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		t.Setenv("ZARAH_SERVER_URL", srv.URL)
		t.Setenv("ZARAH_SYNC_TOKEN", "valid-token")
		out.Reset()
		errBuf.Reset()
		if rc := Run([]string{"--data-dir", dataDir, "sync", "--repo-id", repoID, "--json"}, nil, &out, &errBuf, "test"); rc != exitOK {
			t.Fatalf("sync rc=%d stderr=%s", rc, errBuf.String())
		}
		var rep syncReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("decode sync report: %v\n%s", err, out.String())
		}
		if rep.Applied != 1 || rep.Pending != 0 {
			t.Fatalf("unexpected sync report: %+v", rep)
		}
	})

	t.Run("sync --global and index refresh after pull", func(t *testing.T) {
		gDataDir := t.TempDir()
		globalStateMD := "---\nschema_version: 1\nrepo_id: _global\nupdated_at: \"2026-12-24T12:00:00Z\"\nrevision: 1\ntoken_estimate: 40\ntoken_budget: 500\ncounts:\n  decisions: 1\n  wip: 0\n  next: 0\n  dead_ends: 0\n---\n\n## Active Decisions\n\n- [2026-12-24T12:00:00Z] [DECISION] (id:0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f) Pulled global preference pineapple\n\n## Current State & Next Steps\n\n_None._\n\n## Dead Ends / Do Not Retry\n\n_None._\n"

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/_global/events"):
				_ = json.NewEncoder(w).Encode(syncclient.PullEventsResponse{RepoID: "_global", Events: []spool.SpoolEvent{}})
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/_global/state"):
				w.Header().Set("ETag", `"rev-1-global"`)
				_ = json.NewEncoder(w).Encode(syncclient.PullStateResult{
					RepoID:        "_global",
					Revision:      1,
					StateMarkdown: globalStateMD,
				})
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/_global/handoff"):
				w.WriteHeader(http.StatusNotFound)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		t.Setenv("ZARAH_SERVER_URL", srv.URL)
		t.Setenv("ZARAH_SYNC_TOKEN", "valid-token")

		var out, errBuf bytes.Buffer
		if rc := Run([]string{"--data-dir", gDataDir, "sync", "--global", "--repo-id", repoID}, nil, &out, &errBuf, "test"); rc != exitUsage {
			t.Fatalf("combining --global and --repo-id rc=%d, want 2", rc)
		}

		out.Reset()
		errBuf.Reset()
		if rc := Run([]string{"--data-dir", gDataDir, "sync", "--global", "--json"}, nil, &out, &errBuf, "test"); rc != exitOK {
			t.Fatalf("sync --global rc=%d stderr=%s", rc, errBuf.String())
		}
		var rep syncReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("decode global sync report: %v\n%s", err, out.String())
		}
		if rep.RepoID != "_global" || !rep.StateUpdated {
			t.Fatalf("unexpected global sync report: %+v", rep)
		}

		out.Reset()
		errBuf.Reset()
		if rc := Run([]string{"--data-dir", gDataDir, "search", "--global", "pineapple"}, nil, &out, &errBuf, "test"); rc != exitOK {
			t.Fatalf("search --global rc=%d stderr=%s", rc, errBuf.String())
		}
		if !strings.Contains(out.String(), "pineapple") {
			t.Fatalf("expected index refreshed after sync --global pull, got:\n%s", out.String())
		}
	})
}
