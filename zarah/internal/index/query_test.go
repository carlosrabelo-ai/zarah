package index

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

func TestSanitizeFTSQuery(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		want      string
		wantMatch bool
	}{
		{name: "plain words", raw: "sqlite fts5", want: `"sqlite" "fts5"`, wantMatch: true},
		{name: "prefix wildcard", raw: "arch*", want: `"arch"*`, wantMatch: true},
		{name: "single char prefix drops wildcard", raw: "a*", want: `"a"`},
		{name: "hyphenated token", raw: "foo-bar", want: `"foo" "bar"`},
		{name: "path token", raw: "cmd/zarah", want: `"cmd" "zarah"`, wantMatch: true},
		{name: "colon and number", raw: "error:42", want: `"error" "42"`},
		{name: "unmatched quote", raw: `"unclosed`, want: `"unclosed"`},
		{name: "bare uppercase keywords", raw: "NOT AND OR", want: ""},
		{name: "bare NEAR keyword", raw: "NEAR", want: ""},
		{name: "mixed bare keyword", raw: "sqlite NOT cgo", want: `"sqlite" "cgo"`},
		{name: "lowercased keywords preserved", raw: "not and or", want: `"not" "and" "or"`},
		{name: "quoted uppercase keywords preserved", raw: `"NOT" "AND"`, want: `"NOT" "AND"`},
		{name: "empty string", raw: "", want: ""},
		{name: "whitespace only", raw: "   \t\n  ", want: ""},
		{name: "punctuation only", raw: "()^:+-***\"'", want: ""},
		{name: "hostile syntax injection", raw: `col:foo OR (bar NOT "baz`, want: `"col" "foo" "bar" "baz"`},
		{name: "unicode diacritics prefix", raw: "café*", want: `"café"*`},
	}

	ctx := context.Background()
	db, err := sql.Open(DriverName, filepath.Join(t.TempDir(), DBFileName))
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer db.Close()

	if err := initSchema(ctx, db); err != nil {
		t.Fatalf("initSchema: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO events_fts (event_id, repo_id, event_type, source_kind, timestamp, tags, content)
		 VALUES (?, ?, ?, ?, ?, ?, ?);`,
		"0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f",
		"demo-000000000001",
		"DECISION",
		"log",
		"2026-12-24T12:00:00Z",
		"architecture sqlite fts5",
		"Build cmd/zarah with sqlite fts5 and CGO disabled.",
	); err != nil {
		t.Fatalf("seed events_fts: %v", err)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeFTSQuery(tc.raw)
			if got != tc.want {
				t.Fatalf("SanitizeFTSQuery(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			if got == "" {
				return
			}
			var count int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM events_fts WHERE events_fts MATCH ?;`, got).Scan(&count); err != nil {
				t.Fatalf("FTS5 rejected sanitized query %q (from %q): %v", got, tc.raw, err)
			}
			if tc.wantMatch && count == 0 {
				t.Fatalf("expected FTS5 match for %q (sanitized %q), got 0 rows", tc.raw, got)
			}
		})
	}
}

func seedFTSEvent(t *testing.T, idx *Index, eventID, repoID, evType, sourceKind, ts, tags, content string) {
	t.Helper()
	if _, err := idx.db.ExecContext(context.Background(),
		`INSERT INTO events_fts (event_id, repo_id, event_type, source_kind, timestamp, tags, content)
		 VALUES (?, ?, ?, ?, ?, ?, ?);`,
		eventID, repoID, evType, sourceKind, ts, tags, content,
	); err != nil {
		t.Fatalf("seed events_fts (%s): %v", eventID, err)
	}
}

func TestSearchRecencyDecayAndRawMode(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	repoID := "demo-000000000001"

	t.Run("recency decay outranks older identical match", func(t *testing.T) {
		idx, _, err := Open(t.TempDir())
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer idx.Close()

		oldID := "0194b8c2-0000-7000-8000-000000000001"
		recentID := "0194b8c2-0000-7000-8000-000000000002"
		oldTS := now.AddDate(0, 0, -90).Format(time.RFC3339)
		recentTS := now.AddDate(0, 0, -1).Format(time.RFC3339)

		seedFTSEvent(t, idx, oldID, repoID, "DECISION", "log", oldTS, "arch", "Use pure Go sqlite engine")
		seedFTSEvent(t, idx, recentID, repoID, "DECISION", "log", recentTS, "arch", "Use pure Go sqlite engine")

		hits, err := idx.Search(ctx, SearchRequest{Query: "sqlite", RepoID: repoID, Now: now})
		if err != nil || len(hits) != 2 {
			t.Fatalf("decayed search failed: hits=%+v err=%v", hits, err)
		}
		if hits[0].EventID != recentID || hits[0].Score >= hits[1].Score {
			t.Fatalf("expected recent hit %s strictly ahead of old hit, got %+v", recentID, hits)
		}

		rawHits, err := idx.Search(ctx, SearchRequest{Query: "sqlite", RepoID: repoID, Raw: true, Now: now})
		if err != nil || len(rawHits) != 2 {
			t.Fatalf("raw search failed: hits=%+v err=%v", rawHits, err)
		}
		if math.Abs(rawHits[0].Score-rawHits[1].Score) > 1e-9 {
			t.Fatalf("expected identical raw BM25 scores, got %v vs %v", rawHits[0].Score, rawHits[1].Score)
		}
	})

	t.Run("active state source kind receives boost", func(t *testing.T) {
		idx, _, err := Open(t.TempDir())
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer idx.Close()

		logID := "0194b8c2-0000-7000-8000-000000000011"
		stateID := "0194b8c2-0000-7000-8000-000000000012"
		ts := now.AddDate(0, 0, -1).Format(time.RFC3339)

		seedFTSEvent(t, idx, logID, repoID, "DECISION", "log", ts, "arch", "Prefer static Linux builds")
		seedFTSEvent(t, idx, stateID, repoID, "DECISION", "state", ts, "arch", "Prefer static Linux builds")

		hits, err := idx.Search(ctx, SearchRequest{Query: "static", RepoID: repoID, Now: now})
		if err != nil || len(hits) != 2 {
			t.Fatalf("search failed: hits=%+v err=%v", hits, err)
		}
		if hits[0].EventID != stateID {
			t.Fatalf("expected state hit %s first, got %+v", stateID, hits)
		}
		wantScore := hits[1].Score * activeStateBoost
		if math.Abs(hits[0].Score-wantScore) > 1e-9 {
			t.Fatalf("expected state boost ratio %.2f (got %.6f, want %.6f)", activeStateBoost, hits[0].Score, wantScore)
		}

		rawHits, err := idx.Search(ctx, SearchRequest{Query: "static", RepoID: repoID, Raw: true, Now: now})
		if err != nil || len(rawHits) != 2 {
			t.Fatalf("raw search failed: hits=%+v err=%v", rawHits, err)
		}
		if math.Abs(rawHits[0].Score-rawHits[1].Score) > 1e-9 {
			t.Fatalf("expected identical raw BM25 scores, got %v vs %v", rawHits[0].Score, rawHits[1].Score)
		}
	})

	t.Run("raw mode restores stronger BM25 older hit", func(t *testing.T) {
		idx, _, err := Open(t.TempDir())
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer idx.Close()

		oldTaggedID := "0194b8c2-0000-7000-8000-000000000021"
		newStateID := "0194b8c2-0000-7000-8000-000000000022"
		oldTS := now.AddDate(0, 0, -180).Format(time.RFC3339)
		newTS := now.Format(time.RFC3339)

		seedFTSEvent(t, idx, oldTaggedID, repoID, "DECISION", "log", oldTS, "wal", "Enable wal checkpointing for sqlite")
		seedFTSEvent(t, idx, newStateID, repoID, "DECISION", "state", newTS, "db", "Tune wal mode for reads")

		decayed, err := idx.Search(ctx, SearchRequest{Query: "wal", RepoID: repoID, Now: now})
		if err != nil || len(decayed) != 2 {
			t.Fatalf("decayed search failed: hits=%+v err=%v", decayed, err)
		}
		if decayed[0].EventID != newStateID {
			t.Fatalf("expected recent state hit %s to win with decay, got %+v", newStateID, decayed)
		}

		rawHits, err := idx.Search(ctx, SearchRequest{Query: "wal", RepoID: repoID, Raw: true, Now: now})
		if err != nil || len(rawHits) != 2 {
			t.Fatalf("raw search failed: hits=%+v err=%v", rawHits, err)
		}
		if rawHits[0].EventID != oldTaggedID {
			t.Fatalf("expected stronger BM25 hit %s to win in raw mode, got %+v", oldTaggedID, rawHits)
		}
	})
}

func TestSearchTagAndTimeRangeFilters(t *testing.T) {
	ctx := context.Background()
	idx, _, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer idx.Close()

	repoID := "demo-000000000001"
	idJan01 := "0194b8c2-0000-7000-8000-000000000101"
	idJan15 := "0194b8c2-0000-7000-8000-000000000102"
	idJan31 := "0194b8c2-0000-7000-8000-000000000103"
	idFeb01 := "0194b8c2-0000-7000-8000-000000000104"

	seedFTSEvent(t, idx, idJan01, repoID, "DECISION", "log", "2026-01-01T00:00:00Z", "sqlite arch", "Driver decision alpha")
	seedFTSEvent(t, idx, idJan15, repoID, "DECISION", "log", "2026-01-15T12:00:00Z", "sqlite", "Driver decision beta")
	seedFTSEvent(t, idx, idJan31, repoID, "DECISION", "log", "2026-01-31T23:59:59Z", "arch", "Driver decision gamma")
	seedFTSEvent(t, idx, idFeb01, repoID, "DECISION", "log", "2026-02-01T00:00:00Z", "", "Driver decision delta")

	// Single tag match (case-insensitive normalization).
	singleTag, err := idx.Search(ctx, SearchRequest{Query: "driver", RepoID: repoID, Tags: []string{"SQLITE"}, Raw: true})
	if err != nil || len(singleTag) != 2 {
		t.Fatalf("expected 2 hits for tag SQLITE, got %+v err=%v", singleTag, err)
	}

	// Multiple tags AND semantics.
	andTags, err := idx.Search(ctx, SearchRequest{Query: "driver", RepoID: repoID, Tags: []string{"sqlite", "arch"}, Raw: true})
	if err != nil || len(andTags) != 1 || andTags[0].EventID != idJan01 {
		t.Fatalf("expected only %s for tags [sqlite, arch], got %+v err=%v", idJan01, andTags, err)
	}

	// Inclusive YYYY-MM-DD bounds.
	byDate, err := idx.Search(ctx, SearchRequest{Query: "driver", RepoID: repoID, Since: "2026-01-15", Until: "2026-01-31", Raw: true})
	if err != nil || len(byDate) != 2 {
		t.Fatalf("expected 2 hits for [2026-01-15, 2026-01-31], got %+v err=%v", byDate, err)
	}
	gotIDs := map[string]bool{byDate[0].EventID: true, byDate[1].EventID: true}
	if !gotIDs[idJan15] || !gotIDs[idJan31] {
		t.Fatalf("unexpected IDs in date range: %+v", byDate)
	}

	// Exact RFC3339 inclusive bounds.
	exact, err := idx.Search(ctx, SearchRequest{
		Query:  "driver",
		RepoID: repoID,
		Since:  "2026-01-15T12:00:00Z",
		Until:  "2026-01-15T12:00:00Z",
		Raw:    true,
	})
	if err != nil || len(exact) != 1 || exact[0].EventID != idJan15 {
		t.Fatalf("expected only %s for exact RFC3339 bound, got %+v err=%v", idJan15, exact, err)
	}

	// Validation errors.
	invalid := []struct {
		name string
		req  SearchRequest
	}{
		{name: "invalid tag", req: SearchRequest{Query: "driver", Tags: []string{"-bad"}}},
		{name: "invalid since", req: SearchRequest{Query: "driver", Since: "not-a-date"}},
		{name: "invalid until", req: SearchRequest{Query: "driver", Until: "2026-99-99"}},
		{name: "since after until", req: SearchRequest{Query: "driver", Since: "2026-02-01", Until: "2026-01-01"}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := idx.Search(ctx, tc.req)
			var valErr *memory.ValidationError
			if !errors.As(err, &valErr) {
				t.Fatalf("expected ValidationError for %s, got %v", tc.name, err)
			}
		})
	}
}
