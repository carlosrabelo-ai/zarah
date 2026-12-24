package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

func TestReindexAndAppendUpsert(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoID := "demo-000000000001"

	// First append creates index.db and rebuilds it automatically.
	var out, errBuf bytes.Buffer
	rc := Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "DECISION", "--tag", "sqlite", "--json", "Use modernc.org/sqlite pure Go driver"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("first append failed: code=%d err=%q", rc, errBuf.String())
	}
	var res1 memory.AppendResult
	if err := json.Unmarshal(out.Bytes(), &res1); err != nil {
		t.Fatalf("unmarshal first append: %v", err)
	}

	idx, needsRebuild, err := index.Open(dataDir)
	if err != nil {
		t.Fatalf("open index after first append: %v", err)
	}
	if needsRebuild {
		t.Fatalf("expected index to be initialized by append")
	}
	ok, err := idx.HasEvent(ctx, res1.Event.ID.String())
	if err != nil || !ok {
		t.Fatalf("expected first event in index: ok=%v err=%v", ok, err)
	}
	hits, err := idx.Search(ctx, index.SearchRequest{Query: "sqlite", RepoID: repoID})
	if err != nil || len(hits) != 1 || hits[0].EventID != res1.Event.ID.String() {
		t.Fatalf("search after first append failed: hits=%+v err=%v", hits, err)
	}
	_ = idx.Close()

	// Second append uses incremental UpsertEvent path.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "NEXT", "--json", "Wire search subcommand with JSON output"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("second append failed: code=%d err=%q", rc, errBuf.String())
	}
	var res2 memory.AppendResult
	if err := json.Unmarshal(out.Bytes(), &res2); err != nil {
		t.Fatalf("unmarshal second append: %v", err)
	}

	idx, needsRebuild, err = index.Open(dataDir)
	if err != nil || needsRebuild {
		t.Fatalf("open index after second append: needsRebuild=%v err=%v", needsRebuild, err)
	}
	if count, err := idx.EventCount(ctx); err != nil || count != 2 {
		t.Fatalf("expected 2 events in index, got %d err=%v", count, err)
	}
	if ok, err := idx.HasEvent(ctx, res2.Event.ID.String()); err != nil || !ok {
		t.Fatalf("expected second event in index: ok=%v err=%v", ok, err)
	}
	_ = idx.Close()

	// Incremental reindex --json succeeds without full rebuild.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "reindex", "--json"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("incremental reindex failed: code=%d err=%q", rc, errBuf.String())
	}
	var stats index.RebuildStats
	if err := json.Unmarshal(out.Bytes(), &stats); err != nil {
		t.Fatalf("unmarshal reindex stats: %v", err)
	}
	if stats.Rebuilt || stats.EventsCount != 2 {
		t.Fatalf("unexpected incremental reindex stats: %+v", stats)
	}

	// Delete index.db and run reindex --json: auto-rebuilds.
	if err := os.Remove(filepath.Join(dataDir, index.DBFileName)); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "reindex", "--json"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("reindex after delete failed: code=%d err=%q", rc, errBuf.String())
	}
	if err := json.Unmarshal(out.Bytes(), &stats); err != nil {
		t.Fatalf("unmarshal rebuild stats: %v", err)
	}
	if !stats.Rebuilt || stats.EventsCount != 2 {
		t.Fatalf("unexpected rebuild stats after delete: %+v", stats)
	}

	idx, needsRebuild, err = index.Open(dataDir)
	if err != nil || needsRebuild {
		t.Fatalf("open index after reindex: needsRebuild=%v err=%v", needsRebuild, err)
	}
	defer idx.Close()
	if hits, err := idx.Search(ctx, index.SearchRequest{Query: "sqlite", RepoID: repoID}); err != nil || len(hits) != 1 {
		t.Fatalf("expected sqlite hit after delete+reindex, got hits=%+v err=%v", hits, err)
	}

	// Plain-text reindex --full output.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "reindex", "--full"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || !strings.HasPrefix(out.String(), "rebuilt index") {
		t.Fatalf("reindex --full failed: code=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}

	// Usage validation errors exit 2.
	for _, args := range [][]string{
		{"reindex", "--unknown"},
		{"reindex", "extra"},
	} {
		out.Reset()
		errBuf.Reset()
		if rc := Run(args, strings.NewReader(""), &out, &errBuf, "dev"); rc != 2 {
			t.Fatalf("args %v: code=%d, want 2", args, rc)
		}
	}
}

func TestSearchCommand(t *testing.T) {
	dataDir := t.TempDir()
	repo1 := "demo-000000000001"
	repo2 := "demo-000000000002"

	seed := [][]string{
		{"--data-dir", dataDir, "append", "--repo-id", repo1, "--type", "DECISION", "--tag", "sqlite", "Use modernc.org/sqlite for static builds"},
		{"--data-dir", dataDir, "append", "--repo-id", repo1, "--type", "WIP", "Benchmark sqlite WAL throughput locally"},
		{"--data-dir", dataDir, "append", "--repo-id", repo2, "--type", "DECISION", "Reuse sqlite FTS5 ranking in second repo"},
		{"--data-dir", dataDir, "append", "--global", "--type", "DECISION", "Prefer pure Go tooling across machines"},
	}
	for _, args := range seed {
		var out, errBuf bytes.Buffer
		if rc := Run(args, strings.NewReader(""), &out, &errBuf, "dev"); rc != 0 {
			t.Fatalf("seed %v failed: code=%d err=%q", args, rc, errBuf.String())
		}
	}

	runJSON := func(args ...string) []index.SearchHit {
		t.Helper()
		var out, errBuf bytes.Buffer
		full := append([]string{"--data-dir", dataDir}, args...)
		if rc := Run(full, strings.NewReader(""), &out, &errBuf, "dev"); rc != 0 {
			t.Fatalf("search %v failed: code=%d err=%q", args, rc, errBuf.String())
		}
		var hits []index.SearchHit
		if err := json.Unmarshal(out.Bytes(), &hits); err != nil {
			t.Fatalf("unmarshal search json: %v\n%s", err, out.String())
		}
		return hits
	}

	// Repo-scoped search.
	hits1 := runJSON("search", "--repo-id", repo1, "--json", "sqlite")
	if len(hits1) != 2 {
		t.Fatalf("expected 2 hits in repo1, got %d: %+v", len(hits1), hits1)
	}

	// Cross-repo search with --all.
	hitsAll := runJSON("search", "--all", "--json", "sqlite")
	if len(hitsAll) != 3 {
		t.Fatalf("expected 3 hits across repos, got %d: %+v", len(hitsAll), hitsAll)
	}

	// --global scope search.
	hitsGlobal := runJSON("search", "--global", "--json", "tooling")
	if len(hitsGlobal) != 1 || hitsGlobal[0].RepoID != "_global" {
		t.Fatalf("unexpected _global search hits: %+v", hitsGlobal)
	}

	// --type filter and --limit cap.
	hitsFiltered := runJSON("search", "--repo-id", repo1, "--type", "DECISION", "--json", "sqlite")
	if len(hitsFiltered) != 1 || hitsFiltered[0].Type != memory.EventDecision {
		t.Fatalf("expected 1 DECISION hit, got %+v", hitsFiltered)
	}
	hitsLimited := runJSON("search", "--all", "--limit", "1", "--json", "sqlite")
	if len(hitsLimited) != 1 {
		t.Fatalf("expected 1 hit with --limit 1, got %d", len(hitsLimited))
	}

	// Delete index.db and confirm zarah search auto-rebuilds.
	if err := os.Remove(filepath.Join(dataDir, index.DBFileName)); err != nil {
		t.Fatal(err)
	}
	hitsRebuilt := runJSON("search", "--repo-id", repo1, "--type", "DECISION", "--json", "sqlite")
	if len(hitsRebuilt) != 1 || hitsRebuilt[0].EventID != hitsFiltered[0].EventID {
		t.Fatalf("auto-rebuild search mismatch: got %+v, want %+v", hitsRebuilt, hitsFiltered)
	}

	// Plain-text output includes highlighted snippet brackets.
	var out, errBuf bytes.Buffer
	rc := Run([]string{"--data-dir", dataDir, "search", "--repo-id", repo1, "sqlite"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("plain search failed: code=%d err=%q", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "[") || !strings.Contains(out.String(), "]") || !strings.Contains(out.String(), "score=") {
		t.Fatalf("unexpected plain search output:\n%s", out.String())
	}
}

func TestSearchValidationErrors(t *testing.T) {
	dataDir := t.TempDir()
	cases := []struct {
		name string
		args []string
	}{
		{name: "empty query", args: []string{"--data-dir", dataDir, "search", "--all"}},
		{name: "whitespace query", args: []string{"--data-dir", dataDir, "search", "--all", "   "}},
		{name: "invalid type", args: []string{"--data-dir", dataDir, "search", "--all", "--type", "NOTE", "sqlite"}},
		{name: "zero limit", args: []string{"--data-dir", dataDir, "search", "--all", "--limit", "0", "sqlite"}},
		{name: "all with repo id", args: []string{"--data-dir", dataDir, "search", "--all", "--repo-id", "demo-000000000001", "sqlite"}},
		{name: "all with global", args: []string{"--data-dir", dataDir, "search", "--all", "--global", "sqlite"}},
		{name: "invalid repo id", args: []string{"--data-dir", dataDir, "search", "--repo-id", "../bad", "sqlite"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			if rc := Run(tc.args, strings.NewReader(""), &out, &errBuf, "dev"); rc != 2 {
				t.Fatalf("code=%d, want 2 (out=%q err=%q)", rc, out.String(), errBuf.String())
			}
		})
	}
}
