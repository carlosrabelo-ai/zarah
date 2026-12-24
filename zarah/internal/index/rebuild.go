package index

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

type diskFile struct {
	relPath string
	repoID  string
	kind    string // "log" or "state"
	mtimeNS int64
	sha256  string
	data    []byte
}

type indexedFileRow struct {
	repoID  string
	sha256  string
	mtimeNS int64
}

func readDiskFile(dataDir, absPath, repoID, kind string) (diskFile, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return diskFile{}, fmt.Errorf("stat %s: %w", absPath, err)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return diskFile{}, fmt.Errorf("read %s: %w", absPath, err)
	}
	rel, err := filepath.Rel(dataDir, absPath)
	if err != nil {
		return diskFile{}, fmt.Errorf("relpath %s: %w", absPath, err)
	}
	sum := sha256.Sum256(data)
	return diskFile{
		relPath: filepath.ToSlash(rel),
		repoID:  repoID,
		kind:    kind,
		mtimeNS: info.ModTime().UnixNano(),
		sha256:  hex.EncodeToString(sum[:]),
		data:    data,
	}, nil
}

func scanProjectFiles(dataDir string) ([]diskFile, error) {
	projectsDir := filepath.Join(dataDir, "projects")
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read projects dir %s: %w", projectsDir, err)
	}

	var logs, states []diskFile
	for _, entry := range entries {
		if !entry.IsDir() || !projectid.IsValidRepoID(entry.Name()) {
			continue
		}
		repoID := entry.Name()
		repoDir := filepath.Join(projectsDir, repoID)

		logDir := filepath.Join(repoDir, "log")
		if logEntries, err := os.ReadDir(logDir); err == nil {
			for _, le := range logEntries {
				if le.IsDir() || !strings.HasSuffix(le.Name(), ".md") {
					continue
				}
				df, err := readDiskFile(dataDir, filepath.Join(logDir, le.Name()), repoID, "log")
				if err != nil {
					return nil, err
				}
				logs = append(logs, df)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read log dir %s: %w", logDir, err)
		}

		statePath := filepath.Join(repoDir, "state.md")
		if _, err := os.Stat(statePath); err == nil {
			df, err := readDiskFile(dataDir, statePath, repoID, "state")
			if err != nil {
				return nil, err
			}
			states = append(states, df)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("stat state file %s: %w", statePath, err)
		}
	}

	sort.Slice(logs, func(i, j int) bool { return logs[i].relPath < logs[j].relPath })
	sort.Slice(states, func(i, j int) bool { return states[i].relPath < states[j].relPath })
	return append(logs, states...), nil
}

func upsertIndexedFileTx(ctx context.Context, tx *sql.Tx, f diskFile) error {
	_, err := tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO indexed_files (path, repo_id, sha256, mtime_ns)
		 VALUES (?, ?, ?, ?);`,
		f.relPath, f.repoID, f.sha256, f.mtimeNS,
	)
	if err != nil {
		return fmt.Errorf("upsert indexed_files %s: %w", f.relPath, err)
	}
	return nil
}

func indexLogFileTx(ctx context.Context, tx *sql.Tx, f diskFile, deleteExisting bool, seen map[string]struct{}) error {
	events, err := memory.ParseLogFile(f.data, f.repoID)
	if err != nil {
		return fmt.Errorf("parse log file %s: %w", f.relPath, err)
	}
	for _, ev := range events {
		if seen != nil {
			idStr := ev.ID.String()
			if _, dup := seen[idStr]; dup {
				continue
			}
			seen[idStr] = struct{}{}
		}
		if err := insertLogEventTx(ctx, tx, ev, f.relPath, deleteExisting); err != nil {
			return err
		}
	}
	return upsertIndexedFileTx(ctx, tx, f)
}

func indexStateFileTx(ctx context.Context, tx *sql.Tx, f diskFile) error {
	doc, err := memory.ParseState(f.data)
	if err != nil {
		return fmt.Errorf("parse state file %s: %w", f.relPath, err)
	}
	all := make([]memory.StateItem, 0, len(doc.Decisions)+len(doc.CurrentAndNext)+len(doc.DeadEnds))
	all = append(all, doc.Decisions...)
	all = append(all, doc.CurrentAndNext...)
	all = append(all, doc.DeadEnds...)

	for _, item := range all {
		var exists int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM applied_events WHERE event_id = ? LIMIT 1;`, item.ID).Scan(&exists)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("check applied_events for state item %s: %w", item.ID, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO events_fts (event_id, repo_id, event_type, source_kind, timestamp, tags, content)
			 VALUES (?, ?, ?, 'state', ?, ?, ?);`,
			item.ID, f.repoID, string(item.Type), item.Timestamp, strings.Join(item.Tags, " "), item.Content,
		); err != nil {
			return fmt.Errorf("insert state item %s into events_fts: %w", item.ID, err)
		}
	}
	return upsertIndexedFileTx(ctx, tx, f)
}

func deleteLogRowsTx(ctx context.Context, tx *sql.Tx, relPath string) error {
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM events_fts
		 WHERE source_kind = 'log'
		   AND event_id IN (SELECT event_id FROM applied_events WHERE source_path = ?);`,
		relPath,
	); err != nil {
		return fmt.Errorf("delete fts rows for log %s: %w", relPath, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM applied_events WHERE source_path = ?;`, relPath); err != nil {
		return fmt.Errorf("delete applied_events for log %s: %w", relPath, err)
	}
	return nil
}

// RebuildAll clears and rebuilds indexed_files, applied_events, and events_fts
// from all Markdown files on disk in a single transaction.
func (idx *Index) RebuildAll(ctx context.Context) (RebuildStats, error) {
	files, err := scanProjectFiles(idx.dataDir)
	if err != nil {
		return RebuildStats{}, err
	}

	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return RebuildStats{}, fmt.Errorf("begin rebuild tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, stmt := range []string{
		`DELETE FROM indexed_files;`,
		`DELETE FROM applied_events;`,
		`DELETE FROM events_fts;`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return RebuildStats{}, fmt.Errorf("clear index table: %w", err)
		}
	}

	seen := make(map[string]struct{})
	for _, f := range files {
		if f.kind == "log" {
			err = indexLogFileTx(ctx, tx, f, false, seen)
		} else {
			err = indexStateFileTx(ctx, tx, f)
		}
		if err != nil {
			return RebuildStats{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return RebuildStats{}, fmt.Errorf("commit rebuild tx: %w", err)
	}
	idx.needsRebuild = false

	count, err := idx.EventCount(ctx)
	if err != nil {
		return RebuildStats{}, err
	}
	return RebuildStats{
		FilesScanned: len(files),
		FilesIndexed: len(files),
		EventsCount:  count,
		Rebuilt:      true,
	}, nil
}

func (idx *Index) loadIndexedFilesTx(ctx context.Context, tx *sql.Tx) (map[string]indexedFileRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT path, repo_id, sha256, mtime_ns FROM indexed_files;`)
	if err != nil {
		return nil, fmt.Errorf("query indexed_files: %w", err)
	}
	defer rows.Close()

	out := make(map[string]indexedFileRow)
	for rows.Next() {
		var path string
		var row indexedFileRow
		if err := rows.Scan(&path, &row.repoID, &row.sha256, &row.mtimeNS); err != nil {
			return nil, fmt.Errorf("scan indexed_files: %w", err)
		}
		out[path] = row
	}
	return out, rows.Err()
}

// SyncIncremental updates the index for added, modified, and deleted Markdown
// files while skipping unchanged files.
func (idx *Index) SyncIncremental(ctx context.Context) (RebuildStats, error) {
	files, err := scanProjectFiles(idx.dataDir)
	if err != nil {
		return RebuildStats{}, err
	}

	diskByPath := make(map[string]diskFile, len(files))
	for _, f := range files {
		diskByPath[f.relPath] = f
	}

	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return RebuildStats{}, fmt.Errorf("begin incremental sync tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := idx.loadIndexedFilesTx(ctx, tx)
	if err != nil {
		return RebuildStats{}, err
	}

	stats := RebuildStats{FilesScanned: len(files)}
	dirtyStateRepos := make(map[string]bool)

	for path, row := range existing {
		if _, ok := diskByPath[path]; ok {
			continue
		}
		if strings.HasSuffix(path, "/state.md") {
			if _, err := tx.ExecContext(ctx, `DELETE FROM events_fts WHERE repo_id = ? AND source_kind = 'state';`, row.repoID); err != nil {
				return RebuildStats{}, fmt.Errorf("delete state fts rows for %s: %w", row.repoID, err)
			}
		} else {
			if err := deleteLogRowsTx(ctx, tx, path); err != nil {
				return RebuildStats{}, err
			}
			dirtyStateRepos[row.repoID] = true
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM indexed_files WHERE path = ?;`, path); err != nil {
			return RebuildStats{}, fmt.Errorf("delete indexed_files %s: %w", path, err)
		}
		stats.FilesRemoved++
	}

	for _, f := range files {
		if f.kind != "log" {
			continue
		}
		prev, ok := existing[f.relPath]
		if ok && prev.mtimeNS == f.mtimeNS && prev.sha256 == f.sha256 {
			continue
		}
		if ok {
			if err := deleteLogRowsTx(ctx, tx, f.relPath); err != nil {
				return RebuildStats{}, err
			}
			dirtyStateRepos[f.repoID] = true
		}
		if err := indexLogFileTx(ctx, tx, f, true, nil); err != nil {
			return RebuildStats{}, err
		}
		stats.FilesIndexed++
	}

	for _, f := range files {
		if f.kind != "state" {
			continue
		}
		prev, ok := existing[f.relPath]
		if ok && prev.mtimeNS == f.mtimeNS && prev.sha256 == f.sha256 && !dirtyStateRepos[f.repoID] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM events_fts WHERE repo_id = ? AND source_kind = 'state';`, f.repoID); err != nil {
			return RebuildStats{}, fmt.Errorf("clear state fts rows for %s: %w", f.repoID, err)
		}
		if err := indexStateFileTx(ctx, tx, f); err != nil {
			return RebuildStats{}, err
		}
		stats.FilesIndexed++
	}

	if err := tx.Commit(); err != nil {
		return RebuildStats{}, fmt.Errorf("commit incremental sync tx: %w", err)
	}
	idx.needsRebuild = false

	count, err := idx.EventCount(ctx)
	if err != nil {
		return RebuildStats{}, err
	}
	stats.EventsCount = count
	return stats, nil
}

// UpsertStateFile re-indexes only projects/<repoID>/state.md without scanning
// unrelated repositories on disk.
func (idx *Index) UpsertStateFile(ctx context.Context, repoID string) error {
	if !projectid.IsValidRepoID(repoID) {
		return fmt.Errorf("invalid repo_id %q", repoID)
	}
	statePath := filepath.Join(idx.dataDir, "projects", repoID, "state.md")
	relPath := filepath.ToSlash(filepath.Join("projects", repoID, "state.md"))

	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin upsert state tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM events_fts WHERE repo_id = ? AND source_kind = 'state';`, repoID); err != nil {
		return fmt.Errorf("clear state fts rows for %s: %w", repoID, err)
	}

	if _, err := os.Stat(statePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if _, dErr := tx.ExecContext(ctx, `DELETE FROM indexed_files WHERE path = ?;`, relPath); dErr != nil {
				return fmt.Errorf("delete indexed_files %s: %w", relPath, dErr)
			}
			return tx.Commit()
		}
		return fmt.Errorf("stat state file %s: %w", statePath, err)
	}

	df, err := readDiskFile(idx.dataDir, statePath, repoID, "state")
	if err != nil {
		return err
	}
	if err := indexStateFileTx(ctx, tx, df); err != nil {
		return err
	}
	return tx.Commit()
}
