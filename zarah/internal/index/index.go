package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

// Index manages the derived SQLite FTS5 search index at <data-dir>/index.db.
type Index struct {
	db           *sql.DB
	dataDir      string
	path         string
	needsRebuild bool
}

// RebuildStats summarizes the work performed by RebuildAll or SyncIncremental.
type RebuildStats struct {
	FilesScanned int  `json:"files_scanned"`
	FilesIndexed int  `json:"files_indexed"`
	FilesRemoved int  `json:"files_removed"`
	EventsCount  int  `json:"events_count"`
	Rebuilt      bool `json:"rebuilt"`
}

func openSQLite(dbPath string) (*sql.DB, error) {
	db, err := sql.Open(DriverName, dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func isBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked") ||
		strings.Contains(msg, "sqlite: busy")
}

func probeDBWithTimeout(ctx context.Context, db *sql.DB, busyTimeoutMS int) error {
	if err := applyPragmasWithTimeout(ctx, db, busyTimeoutMS); err != nil {
		return err
	}
	var check string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check;`).Scan(&check); err != nil {
		return fmt.Errorf("quick_check failed: %w", err)
	}
	if check != "ok" {
		return fmt.Errorf("quick_check returned %q", check)
	}

	var version string
	if err := db.QueryRowContext(ctx, `SELECT value FROM schema_meta WHERE key = 'schema_version';`).Scan(&version); err != nil {
		return fmt.Errorf("read schema_version: %w", err)
	}
	if version != SchemaVersion {
		return fmt.Errorf("schema_version mismatch: got %q, want %q", version, SchemaVersion)
	}

	for _, tbl := range []string{"indexed_files", "applied_events", "events_fts"} {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+tbl+";").Scan(&n); err != nil {
			return fmt.Errorf("probe table %s: %w", tbl, err)
		}
	}
	return nil
}

func removeDBFiles(dbPath string) {
	_ = os.Remove(dbPath)
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
}

// Open opens or creates <data-dir>/index.db. If the database is missing,
// corrupt, unreadable, or has a mismatched schema_version, it is automatically
// recreated and returned with needsRebuild=true. Transient SQLITE_BUSY errors
// return an error without deleting the active database.
func Open(dataDir string) (*Index, bool, error) {
	return openWithBusyTimeout(dataDir, 5000)
}

func openWithBusyTimeout(dataDir string, busyTimeoutMS int) (*Index, bool, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, false, fmt.Errorf("create data dir %s: %w", dataDir, err)
	}
	dbPath := filepath.Join(dataDir, DBFileName)
	_, statErr := os.Stat(dbPath)
	existed := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, false, fmt.Errorf("stat index %s: %w", dbPath, statErr)
	}

	ctx := context.Background()
	db, err := openSQLite(dbPath)
	if err != nil {
		return nil, false, err
	}

	needsRebuild := false
	if existed {
		if err := probeDBWithTimeout(ctx, db, busyTimeoutMS); err != nil {
			_ = db.Close()
			if isBusyError(err) {
				return nil, false, fmt.Errorf("index database busy: %w", err)
			}
			removeDBFiles(dbPath)
			db, err = openSQLite(dbPath)
			if err != nil {
				return nil, false, err
			}
			if err := initSchema(ctx, db); err != nil {
				_ = db.Close()
				return nil, false, err
			}
			needsRebuild = true
		}
	} else {
		if err := initSchema(ctx, db); err != nil {
			_ = db.Close()
			return nil, false, err
		}
		needsRebuild = true
	}

	return &Index{
		db:           db,
		dataDir:      dataDir,
		path:         dbPath,
		needsRebuild: needsRebuild,
	}, needsRebuild, nil
}

// Close closes the underlying SQLite handle.
func (idx *Index) Close() error {
	if idx == nil || idx.db == nil {
		return nil
	}
	return idx.db.Close()
}

// NeedsRebuild reports whether the index was newly created or recovered and
// should be rebuilt from disk.
func (idx *Index) NeedsRebuild() bool {
	return idx.needsRebuild
}

// HasEvent reports whether eventID exists in applied_events.
func (idx *Index) HasEvent(ctx context.Context, eventID string) (bool, error) {
	var one int
	err := idx.db.QueryRowContext(ctx, `SELECT 1 FROM applied_events WHERE event_id = ? LIMIT 1;`, eventID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check applied_events for %s: %w", eventID, err)
	}
	return true, nil
}

// EventCount returns the total number of searchable rows in events_fts.
func (idx *Index) EventCount(ctx context.Context) (int, error) {
	var count int
	if err := idx.db.QueryRowContext(ctx, `SELECT count(*) FROM events_fts;`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count events_fts: %w", err)
	}
	return count, nil
}

func (idx *Index) normalizeSourcePath(sourcePath string) string {
	if sourcePath == "" {
		return ""
	}
	if rel, err := filepath.Rel(idx.dataDir, sourcePath); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(sourcePath)
}

// UpsertEvent idempotently indexes a log event. If events_fts already holds a
// state-only row for ev.ID, it is replaced with the full log record.
func (idx *Index) UpsertEvent(ctx context.Context, ev memory.Event, sourcePath string) error {
	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin upsert tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	idStr := ev.ID.String()
	var exists int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM applied_events WHERE event_id = ? LIMIT 1;`, idStr).Scan(&exists)
	if err == nil {
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check applied_events for %s: %w", idStr, err)
	}

	if err := insertLogEventTx(ctx, tx, ev, idx.normalizeSourcePath(sourcePath), true); err != nil {
		return err
	}
	return tx.Commit()
}

func insertLogEventTx(ctx context.Context, tx *sql.Tx, ev memory.Event, relPath string, deleteExisting bool) error {
	idStr := ev.ID.String()
	hash := ev.ContentHash
	if hash == "" {
		hash = memory.ComputeContentHash(ev.Type, ev.Content)
	}
	ts := ev.Timestamp.UTC().Format(time.RFC3339)

	if deleteExisting {
		if _, err := tx.ExecContext(ctx, `DELETE FROM events_fts WHERE event_id = ?;`, idStr); err != nil {
			return fmt.Errorf("delete existing fts row for %s: %w", idStr, err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO applied_events (event_id, repo_id, event_type, timestamp, machine_id, content_hash, source_path)
		 VALUES (?, ?, ?, ?, ?, ?, ?);`,
		idStr, ev.RepoID, string(ev.Type), ts, ev.MachineID, hash, relPath,
	); err != nil {
		return fmt.Errorf("insert applied_events for %s: %w", idStr, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO events_fts (event_id, repo_id, event_type, source_kind, timestamp, tags, content)
		 VALUES (?, ?, ?, 'log', ?, ?, ?);`,
		idStr, ev.RepoID, string(ev.Type), ts, strings.Join(ev.Tags, " "), ev.Content,
	); err != nil {
		return fmt.Errorf("insert events_fts for %s: %w", idStr, err)
	}
	return nil
}
