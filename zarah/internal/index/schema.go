package index

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

const (
	DriverName    = "sqlite"
	SchemaVersion = "1"
	DBFileName    = "index.db"
)

var pragmas = []string{
	"PRAGMA busy_timeout = 5000;",
	"PRAGMA journal_mode = WAL;",
	"PRAGMA synchronous = NORMAL;",
	"PRAGMA temp_store = MEMORY;",
	"PRAGMA foreign_keys = ON;",
}

var schemaDDL = []string{
	`CREATE TABLE IF NOT EXISTS schema_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);`,
	`CREATE TABLE IF NOT EXISTS indexed_files (
    path     TEXT PRIMARY KEY,
    repo_id  TEXT NOT NULL,
    sha256   TEXT NOT NULL,
    mtime_ns INTEGER NOT NULL
);`,
	`CREATE TABLE IF NOT EXISTS applied_events (
    event_id     TEXT PRIMARY KEY,
    repo_id      TEXT NOT NULL,
    event_type   TEXT NOT NULL,
    timestamp    TEXT NOT NULL,
    machine_id   TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    source_path  TEXT NOT NULL
);`,
	`CREATE INDEX IF NOT EXISTS idx_applied_events_repo_id
    ON applied_events(repo_id, event_id);`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS events_fts USING fts5(
    event_id UNINDEXED,
    repo_id UNINDEXED,
    event_type UNINDEXED,
    source_kind UNINDEXED,
    timestamp UNINDEXED,
    tags,
    content,
    tokenize = 'porter unicode61 remove_diacritics 2'
);`,
}

func applyPragmas(ctx context.Context, db *sql.DB) error {
	return applyPragmasWithTimeout(ctx, db, 5000)
}

func applyPragmasWithTimeout(ctx context.Context, db *sql.DB, busyTimeoutMS int) error {
	for _, stmt := range pragmas {
		if strings.HasPrefix(stmt, "PRAGMA busy_timeout") && busyTimeoutMS >= 0 {
			stmt = fmt.Sprintf("PRAGMA busy_timeout = %d;", busyTimeoutMS)
		}
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply pragma %q: %w", stmt, err)
		}
	}
	return nil
}

func initSchema(ctx context.Context, db *sql.DB) error {
	if err := applyPragmas(ctx, db); err != nil {
		return err
	}
	for _, stmt := range schemaDDL {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("execute schema ddl: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx,
		`INSERT OR IGNORE INTO schema_meta (key, value) VALUES ('schema_version', ?);`,
		SchemaVersion,
	); err != nil {
		return fmt.Errorf("seed schema_version: %w", err)
	}
	return nil
}
