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
