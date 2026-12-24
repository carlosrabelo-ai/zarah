package index

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestInitSchemaCreatesTablesAndFTS5(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), DBFileName)

	db, err := sql.Open(DriverName, dbPath)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer db.Close()

	if err := initSchema(ctx, db); err != nil {
		t.Fatalf("initSchema failed: %v", err)
	}

	var version string
	if err := db.QueryRowContext(ctx, `SELECT value FROM schema_meta WHERE key = 'schema_version';`).Scan(&version); err != nil {
		t.Fatalf("query schema_version: %v", err)
	}
	if version != SchemaVersion {
		t.Fatalf("schema_version = %q, want %q", version, SchemaVersion)
	}

	_, err = db.ExecContext(ctx,
		`INSERT INTO events_fts (event_id, repo_id, event_type, source_kind, timestamp, tags, content)
		 VALUES (?, ?, ?, ?, ?, ?, ?);`,
		"0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f",
		"demo-000000000001",
		"DECISION",
		"log",
		"2026-12-24T12:00:00Z",
		"sqlite fts5",
		"Use modernc.org/sqlite for CGO_ENABLED=0 static builds.",
	)
	if err != nil {
		t.Fatalf("insert into events_fts: %v", err)
	}

	var eventID string
	var score float64
	if err := db.QueryRowContext(ctx,
		`SELECT event_id, bm25(events_fts, 0.0, 0.0, 0.0, 0.0, 0.0, 2.0, 1.0)
		 FROM events_fts
		 WHERE events_fts MATCH ?;`,
		`"sqlite"`,
	).Scan(&eventID, &score); err != nil {
		t.Fatalf("query events_fts with bm25: %v", err)
	}
	if eventID != "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f" {
		t.Fatalf("unexpected matched event_id: %q", eventID)
	}
}
