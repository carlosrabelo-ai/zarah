package index

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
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
