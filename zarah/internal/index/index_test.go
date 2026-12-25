package index

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func seedStore(t *testing.T, dataDir, repoID string, now time.Time) (*memory.Store, []memory.AppendResult) {
	t.Helper()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)
	entries := []struct {
		evType  memory.EventType
		content string
		tags    []string
	}{
		{memory.EventDecision, "Use modernc.org/sqlite for CGO_ENABLED=0 static builds", []string{"sqlite", "arch"}},
		{memory.EventWIP, "Implement incremental FTS5 file synchronization", []string{"fts5"}},
	}
	var out []memory.AppendResult
	for i, e := range entries {
		res, err := store.Append(memory.AppendRequest{
			RepoID:    repoID,
			Type:      e.evType,
			Content:   e.content,
			Tags:      e.tags,
			MachineID: "dev-box",
			Now:       now.Add(time.Duration(i) * time.Minute),
		})
		if err != nil {
			t.Fatalf("seed append %d: %v", i, err)
		}
		out = append(out, res)
	}
	return store, out
}

func TestFTS5AvailableUnderCGO0(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	idx, needsRebuild, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer idx.Close()

	if !needsRebuild || !idx.NeedsRebuild() {
		t.Fatalf("expected newly created index to report needsRebuild=true")
	}

	id, err := uuidv7.New()
	if err != nil {
		t.Fatal(err)
	}
	ev := memory.Event{
		ID:        id,
		RepoID:    "demo-000000000001",
		Type:      memory.EventDecision,
		Content:   "Pure Go SQLite with FTS5 and BM25 ranking",
		Tags:      []string{"sqlite"},
		Timestamp: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC),
		MachineID: "dev-box",
	}
	if err := idx.UpsertEvent(ctx, ev, filepath.Join(dataDir, "projects/demo-000000000001/log/2026-12-24.md")); err != nil {
		t.Fatalf("UpsertEvent: %v", err)
	}

	var matchedID string
	var score float64
	if err := idx.db.QueryRowContext(ctx,
		`SELECT event_id, bm25(events_fts, 0.0, 0.0, 0.0, 0.0, 0.0, 2.0, 1.0)
		 FROM events_fts WHERE events_fts MATCH ?;`,
		SanitizeFTSQuery("sqlite"),
	).Scan(&matchedID, &score); err != nil {
		t.Fatalf("bm25 query failed: %v", err)
	}
	if matchedID != id.String() {
		t.Fatalf("matched %q, want %q", matchedID, id.String())
	}
}

func TestDeleteAndRebuildEquivalence(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoID := "demo-000000000002"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	_, seeded := seedStore(t, dataDir, repoID, now)

	idx, _, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	stats1, err := idx.RebuildAll(ctx)
	if err != nil {
		t.Fatalf("RebuildAll initial: %v", err)
	}
	if !stats1.Rebuilt || stats1.EventsCount != len(seeded) || idx.NeedsRebuild() {
		t.Fatalf("unexpected initial rebuild stats: %+v (needsRebuild=%v)", stats1, idx.NeedsRebuild())
	}
	hitsBefore, err := idx.Search(ctx, SearchRequest{Query: "sqlite", RepoID: repoID, Now: now})
	if err != nil || len(hitsBefore) != 1 {
		t.Fatalf("search before delete failed: hits=%+v err=%v", hitsBefore, err)
	}
	if err := idx.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(dataDir, DBFileName)); err != nil {
		t.Fatal(err)
	}

	idx2, needsRebuild, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open after delete: %v", err)
	}
	defer idx2.Close()
	if !needsRebuild {
		t.Fatalf("expected needsRebuild=true after deleting index.db")
	}

	stats2, err := idx2.RebuildAll(ctx)
	if err != nil {
		t.Fatalf("RebuildAll after delete: %v", err)
	}
	if stats2.EventsCount != stats1.EventsCount {
		t.Fatalf("event count mismatch: %d vs %d", stats2.EventsCount, stats1.EventsCount)
	}
	hitsAfter, err := idx2.Search(ctx, SearchRequest{Query: "sqlite", RepoID: repoID, Now: now})
	if err != nil {
		t.Fatalf("search after rebuild failed: %v", err)
	}
	if !reflect.DeepEqual(hitsBefore, hitsAfter) {
		t.Fatalf("search hits differ after rebuild:\nbefore: %+v\nafter:  %+v", hitsBefore, hitsAfter)
	}
	for _, res := range seeded {
		ok, err := idx2.HasEvent(ctx, res.Event.ID.String())
		if err != nil || !ok {
			t.Fatalf("expected HasEvent(%s)=true, got %v err=%v", res.Event.ID, ok, err)
		}
	}
}

func TestCorruptDatabaseAutoRecovers(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoID := "demo-000000000003"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	seedStore(t, dataDir, repoID, now)

	// Case 1: garbage bytes in index.db.
	dbPath := filepath.Join(dataDir, DBFileName)
	if err := os.WriteFile(dbPath, []byte("not a valid sqlite database!!!"), 0o644); err != nil {
		t.Fatal(err)
	}
	idx, needsRebuild, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open garbage db failed: %v", err)
	}
	if !needsRebuild {
		t.Fatalf("expected needsRebuild=true for garbage db")
	}
	stats, err := idx.RebuildAll(ctx)
	if err != nil || stats.EventsCount != 2 {
		t.Fatalf("rebuild after garbage db failed: stats=%+v err=%v", stats, err)
	}

	// Case 2: mismatched schema_version.
	if _, err := idx.db.ExecContext(ctx, `UPDATE schema_meta SET value = '999' WHERE key = 'schema_version';`); err != nil {
		t.Fatal(err)
	}
	if err := idx.Close(); err != nil {
		t.Fatal(err)
	}

	idx2, needsRebuild, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open mismatched schema_version failed: %v", err)
	}
	defer idx2.Close()
	if !needsRebuild {
		t.Fatalf("expected needsRebuild=true for mismatched schema_version")
	}
	stats2, err := idx2.RebuildAll(ctx)
	if err != nil || stats2.EventsCount != 2 {
		t.Fatalf("rebuild after schema mismatch failed: stats=%+v err=%v", stats2, err)
	}
}

func TestIncrementalSyncHandlesAddModifyDelete(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoID := "demo-000000000004"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	store, seeded := seedStore(t, dataDir, repoID, now)

	idx, _, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer idx.Close()

	// Initial sync indexes log + state.md.
	s1, err := idx.SyncIncremental(ctx)
	if err != nil {
		t.Fatalf("SyncIncremental initial: %v", err)
	}
	if s1.FilesIndexed != 2 || s1.EventsCount != 2 {
		t.Fatalf("unexpected initial sync stats: %+v", s1)
	}

	// Second sync skips unchanged files.
	s2, err := idx.SyncIncremental(ctx)
	if err != nil {
		t.Fatalf("SyncIncremental noop: %v", err)
	}
	if s2.FilesIndexed != 0 || s2.FilesRemoved != 0 || s2.EventsCount != 2 {
		t.Fatalf("expected noop sync, got %+v", s2)
	}

	// Add a new event on the next UTC day.
	_, err = store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventNext,
		Content:   "Wire reindex and search CLI commands",
		MachineID: "dev-box",
		Now:       now.Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	s3, err := idx.SyncIncremental(ctx)
	if err != nil {
		t.Fatalf("SyncIncremental add: %v", err)
	}
	if s3.EventsCount != 3 || s3.FilesIndexed != 2 { // new day log + modified state.md
		t.Fatalf("unexpected add sync stats: %+v", s3)
	}

	// Delete the first day's log file; active items remain searchable via state.md!
	if err := os.Remove(seeded[0].LogPath); err != nil {
		t.Fatal(err)
	}
	s4, err := idx.SyncIncremental(ctx)
	if err != nil {
		t.Fatalf("SyncIncremental delete log: %v", err)
	}
	if s4.FilesRemoved != 1 || s4.EventsCount != 3 {
		t.Fatalf("expected 1 removed file and 3 active events preserved via state.md, got %+v", s4)
	}

	// Delete state.md too; only the day-2 log event remains.
	if err := os.Remove(store.StatePath(repoID)); err != nil {
		t.Fatal(err)
	}
	s5, err := idx.SyncIncremental(ctx)
	if err != nil {
		t.Fatalf("SyncIncremental delete state: %v", err)
	}
	if s5.FilesRemoved != 1 || s5.EventsCount != 1 {
		t.Fatalf("expected 1 remaining log event, got %+v", s5)
	}
}

func TestNoDuplicateHitsBetweenLogAndState(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoID := "demo-000000000005"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	store, seeded := seedStore(t, dataDir, repoID, now)

	// Add a state.md-only item (simulating PullState-only machine).
	stateOnlyID, err := uuidv7.New()
	if err != nil {
		t.Fatal(err)
	}
	doc, exists, err := store.LoadState(repoID)
	if err != nil || !exists {
		t.Fatalf("LoadState: exists=%v err=%v", exists, err)
	}
	doc.Decisions = append(doc.Decisions, memory.StateItem{
		ID:          stateOnlyID.String(),
		Timestamp:   now.Add(10 * time.Minute).Format(time.RFC3339),
		Type:        memory.EventDecision,
		Content:     "Pulled state-only decision awaiting log event",
		Tags:        []string{"sync"},
		ContentHash: memory.ComputeContentHash(memory.EventDecision, "Pulled state-only decision awaiting log event"),
	})
	if _, err := store.WriteStateAtomic(doc); err != nil {
		t.Fatal(err)
	}

	// Also seed _global scope to confirm it is indexed like regular repos.
	if _, err := store.Append(memory.AppendRequest{
		RepoID:    projectid.GlobalRepoID,
		Type:      memory.EventDecision,
		Content:   "Global developer preference for pure Go binaries",
		MachineID: "dev-box",
		Now:       now,
	}); err != nil {
		t.Fatal(err)
	}

	idx, _, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer idx.Close()

	stats, err := idx.RebuildAll(ctx)
	if err != nil {
		t.Fatalf("RebuildAll: %v", err)
	}
	// 2 demo log events + 1 state-only demo event + 1 _global log event = 4 total rows.
	if stats.EventsCount != 4 {
		t.Fatalf("expected 4 unique rows (no log/state duplicates), got %d", stats.EventsCount)
	}

	var kind string
	if err := idx.db.QueryRowContext(ctx, `SELECT source_kind FROM events_fts WHERE event_id = ?;`, seeded[0].Event.ID.String()).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "log" {
		t.Fatalf("expected log item source_kind='log', got %q", kind)
	}
	if err := idx.db.QueryRowContext(ctx, `SELECT source_kind FROM events_fts WHERE event_id = ?;`, stateOnlyID.String()).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "state" {
		t.Fatalf("expected state-only item source_kind='state', got %q", kind)
	}

	// Upsert the full log event for the state-only item: should upgrade without duplicating.
	err = idx.UpsertEvent(ctx, memory.Event{
		ID:        stateOnlyID,
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Pulled state-only decision awaiting log event",
		Tags:      []string{"sync"},
		Timestamp: now.Add(10 * time.Minute),
		MachineID: "remote-node",
	}, filepath.Join(dataDir, "projects", repoID, "log", "2026-12-24.md"))
	if err != nil {
		t.Fatalf("UpsertEvent upgrade: %v", err)
	}
	count, err := idx.EventCount(ctx)
	if err != nil || count != 4 {
		t.Fatalf("expected 4 rows after upgrade, got %d err=%v", count, err)
	}
	if err := idx.db.QueryRowContext(ctx, `SELECT source_kind FROM events_fts WHERE event_id = ?;`, stateOnlyID.String()).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "log" {
		t.Fatalf("expected upgraded item source_kind='log', got %q", kind)
	}

	// Verify idempotent repeated UpsertEvent keeps count at 4.
	if err := idx.UpsertEvent(ctx, seeded[0].Event, seeded[0].LogPath); err != nil {
		t.Fatalf("idempotent UpsertEvent: %v", err)
	}
	if count, err := idx.EventCount(ctx); err != nil || count != 4 {
		t.Fatalf("expected 4 rows after idempotent upsert, got %d err=%v", count, err)
	}
}

func TestSearchFiltersByRepoAndTypeAndBM25Ranking(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)

	repoA := "alpha-000000000001"
	repoB := "bravo-000000000002"

	appendItem := func(repoID string, evType memory.EventType, content string, tags []string, offset time.Duration) string {
		t.Helper()
		res, err := store.Append(memory.AppendRequest{
			RepoID:    repoID,
			Type:      evType,
			Content:   content,
			Tags:      tags,
			MachineID: "dev-box",
			Now:       now.Add(offset),
		})
		if err != nil {
			t.Fatalf("append %s: %v", content, err)
		}
		return res.Event.ID.String()
	}

	// Content-only match in repoA (DECISION).
	contentOnlyID := appendItem(repoA, memory.EventDecision, "Configure compaction budget for markdown storage", []string{"storage"}, 0)
	// Tag+content match in repoA (WIP) should outrank content-only due to 2.0 tag weight.
	tagBoostedID := appendItem(repoA, memory.EventWIP, "Tune compaction thresholds and eviction ordering", []string{"compaction"}, time.Minute)
	// DEAD_END in repoA.
	deadEndID := appendItem(repoA, memory.EventDeadEnd, "Dynamic compaction plugin crashed during build", []string{"plugin"}, 2*time.Minute)
	// Match in repoB.
	repoBID := appendItem(repoB, memory.EventDecision, "Reuse deterministic compaction across workers", []string{"compaction"}, 3*time.Minute)

	idx, _, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer idx.Close()
	if _, err := idx.RebuildAll(ctx); err != nil {
		t.Fatalf("RebuildAll: %v", err)
	}

	// Repo filter + BM25 tag boost ordering + snippet brackets.
	hitsA, err := idx.Search(ctx, SearchRequest{Query: "compaction", RepoID: repoA})
	if err != nil {
		t.Fatalf("search repoA: %v", err)
	}
	if len(hitsA) != 3 {
		t.Fatalf("expected 3 hits in repoA, got %d: %+v", len(hitsA), hitsA)
	}
	if hitsA[0].EventID != tagBoostedID {
		t.Fatalf("expected tag-boosted hit %s first, got %s (scores: %v, %v, %v)",
			tagBoostedID, hitsA[0].EventID, hitsA[0].Score, hitsA[1].Score, hitsA[2].Score)
	}
	if hitsA[0].Score >= hitsA[1].Score {
		t.Fatalf("expected strictly lower BM25 score for top hit: %v >= %v", hitsA[0].Score, hitsA[1].Score)
	}
	if !strings.Contains(hitsA[0].Snippet, "[") || !strings.Contains(hitsA[0].Snippet, "]") {
		t.Fatalf("expected highlighted snippet brackets, got %q", hitsA[0].Snippet)
	}
	if len(hitsA[0].Tags) != 1 || hitsA[0].Tags[0] != "compaction" {
		t.Fatalf("unexpected tags on top hit: %v", hitsA[0].Tags)
	}

	// Cross-repo search includes repoB.
	hitsAll, err := idx.Search(ctx, SearchRequest{Query: "compaction"})
	if err != nil || len(hitsAll) != 4 {
		t.Fatalf("expected 4 cross-repo hits, got %d err=%v", len(hitsAll), err)
	}
	foundB := false
	for _, h := range hitsAll {
		if h.EventID == repoBID {
			foundB = true
		}
	}
	if !foundB {
		t.Fatalf("expected repoB hit %s in cross-repo search", repoBID)
	}

	// Single-type and multi-type filtering.
	onlyDead, err := idx.Search(ctx, SearchRequest{Query: "compaction", RepoID: repoA, Types: []memory.EventType{memory.EventDeadEnd}})
	if err != nil || len(onlyDead) != 1 || onlyDead[0].EventID != deadEndID {
		t.Fatalf("single type filter mismatch: hits=%+v err=%v", onlyDead, err)
	}
	multiType, err := idx.Search(ctx, SearchRequest{Query: "compaction", RepoID: repoA, Types: []memory.EventType{memory.EventDecision, memory.EventDeadEnd}})
	if err != nil || len(multiType) != 2 {
		t.Fatalf("multi type filter mismatch: hits=%+v err=%v", multiType, err)
	}
	_ = contentOnlyID

	// Limit enforcement and bounds clamping.
	limited, err := idx.Search(ctx, SearchRequest{Query: "compaction", Limit: 1})
	if err != nil || len(limited) != 1 {
		t.Fatalf("expected 1 hit with Limit=1, got %d err=%v", len(limited), err)
	}
	if normalizeLimit(0) != DefaultSearchLimit || normalizeLimit(-5) != DefaultSearchLimit || normalizeLimit(500) != MaxSearchLimit {
		t.Fatalf("unexpected normalizeLimit results")
	}

	// Empty, punctuation-only, and bare operator queries return zero results without error.
	for _, q := range []string{"", "   ", "()^:+-", "NOT AND OR"} {
		empty, err := idx.Search(ctx, SearchRequest{Query: q})
		if err != nil || len(empty) != 0 {
			t.Fatalf("expected empty result for %q, got %+v err=%v", q, empty, err)
		}
	}
}

func TestPragmasBusyTimeoutFirst(t *testing.T) {
	if len(pragmas) < 2 {
		t.Fatalf("expected at least 2 pragmas, got %v", pragmas)
	}
	if pragmas[0] != "PRAGMA busy_timeout = 5000;" {
		t.Fatalf("first pragma = %q, want PRAGMA busy_timeout = 5000;", pragmas[0])
	}
	if pragmas[1] != "PRAGMA journal_mode = WAL;" {
		t.Fatalf("second pragma = %q, want PRAGMA journal_mode = WAL;", pragmas[1])
	}
}

func TestOpenBusyDoesNotDeleteDB(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)
	res, err := store.Append(memory.AppendRequest{
		RepoID:    "demo-000000000010",
		Type:      memory.EventDecision,
		Content:   "Persist busy index database safely",
		MachineID: "m1",
	})
	if err != nil {
		t.Fatal(err)
	}
	idx, _, err := Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.RebuildAll(ctx); err != nil {
		t.Fatal(err)
	}
	_ = idx.Close()

	dbPath := filepath.Join(dataDir, DBFileName)
	locker, err := sql.Open(DriverName, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close()
	locker.SetMaxOpenConns(1)
	if _, err := locker.ExecContext(ctx, `PRAGMA locking_mode = EXCLUSIVE;`); err != nil {
		t.Fatal(err)
	}
	if _, err := locker.ExecContext(ctx, `BEGIN EXCLUSIVE;`); err != nil {
		t.Fatal(err)
	}
	// Trigger a write so SQLite holds the exclusive lock on the file.
	if _, err := locker.ExecContext(ctx, `INSERT OR REPLACE INTO schema_meta (key, value) VALUES ('lock_probe', '1');`); err != nil {
		t.Fatal(err)
	}

	_, _, busyErr := openWithBusyTimeout(dataDir, 50)
	if busyErr == nil || !isBusyError(busyErr) {
		_, _ = locker.ExecContext(ctx, `ROLLBACK;`)
		t.Fatalf("expected busy error without deleting db, got %v", busyErr)
	}
	if _, statErr := os.Stat(dbPath); statErr != nil {
		_, _ = locker.ExecContext(ctx, `ROLLBACK;`)
		t.Fatalf("index.db must not be deleted on SQLITE_BUSY: %v", statErr)
	}
	if _, err := locker.ExecContext(ctx, `ROLLBACK;`); err != nil {
		t.Fatal(err)
	}
	_ = locker.Close()

	reopened, needsRebuild, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open after rollback failed: %v", err)
	}
	defer reopened.Close()
	if needsRebuild {
		t.Fatalf("expected needsRebuild=false after transient busy error")
	}
	has, err := reopened.HasEvent(ctx, res.Event.ID.String())
	if err != nil || !has {
		t.Fatalf("expected event %s preserved after busy error: has=%v err=%v", res.Event.ID, has, err)
	}
	if hasMissing, err := reopened.HasEvent(ctx, "0194b8c2-7f1a-7000-8000-000000000000"); err != nil || hasMissing {
		t.Fatalf("expected missing event false: has=%v err=%v", hasMissing, err)
	}
}

func TestOpenRecoversOnSchemaMismatchAndMissingTable(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		mutate string
	}{
		{"schema mismatch", `UPDATE schema_meta SET value = '999' WHERE key = 'schema_version';`},
		{"missing events_fts", `DROP TABLE events_fts;`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			idx, _, err := Open(dataDir)
			if err != nil {
				t.Fatal(err)
			}
			_ = idx.Close()

			db, err := sql.Open(DriverName, filepath.Join(dataDir, DBFileName))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, tc.mutate); err != nil {
				_ = db.Close()
				t.Fatal(err)
			}
			_ = db.Close()

			reopened, needsRebuild, err := Open(dataDir)
			if err != nil {
				t.Fatalf("Open recovery failed: %v", err)
			}
			defer reopened.Close()
			if !needsRebuild || !reopened.NeedsRebuild() {
				t.Fatalf("expected needsRebuild=true for %s", tc.name)
			}
		})
	}
}

func TestUpsertStateFile(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)
	repoA := "repoa-000000000001"
	repoB := "repob-000000000002"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	resB, err := store.Append(memory.AppendRequest{
		RepoID:    repoB,
		Type:      memory.EventDecision,
		Content:   "Unrelated repoB decision keyword zebra",
		MachineID: "m1",
		Now:       now,
	})
	if err != nil {
		t.Fatal(err)
	}

	idx, _, err := Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if _, err := idx.RebuildAll(ctx); err != nil {
		t.Fatal(err)
	}

	if err := idx.UpsertStateFile(ctx, "../bad"); err == nil {
		t.Fatalf("expected error for invalid repo_id")
	}

	// Write state.md for repoA with a state-only item (no log event) and an applied item.
	stateOnlyID, _ := uuidv7.New()
	docA := memory.StateDoc{
		Frontmatter: memory.StateFrontmatter{
			SchemaVersion: memory.SchemaVersion,
			RepoID:        repoA,
			UpdatedAt:     now.Format(time.RFC3339),
			Revision:      1,
			TokenBudget:   1500,
		},
		Decisions: []memory.StateItem{
			{
				ID:          stateOnlyID.String(),
				Timestamp:   now.Format(time.RFC3339),
				Type:        memory.EventDecision,
				Content:     "State-only repoA item keyword flamingo",
				ContentHash: memory.ComputeContentHash(memory.EventDecision, "State-only repoA item keyword flamingo"),
			},
			{
				ID:          resB.Event.ID.String(),
				Timestamp:   now.Format(time.RFC3339),
				Type:        memory.EventDecision,
				Content:     "Already applied event should be skipped",
				ContentHash: resB.Event.ContentHash,
			},
		},
	}
	if _, err := store.WriteStateAtomic(docA); err != nil {
		t.Fatal(err)
	}

	if err := idx.UpsertStateFile(ctx, repoA); err != nil {
		t.Fatalf("UpsertStateFile create failed: %v", err)
	}
	hits, err := idx.Search(ctx, SearchRequest{Query: "flamingo", RepoID: repoA})
	if err != nil || len(hits) != 1 || hits[0].EventID != stateOnlyID.String() {
		t.Fatalf("expected flamingo hit for repoA, got %+v err=%v", hits, err)
	}

	// Update state.md content.
	docA.Decisions[0].Content = "Updated repoA item keyword giraffe"
	docA.Decisions[0].ContentHash = memory.ComputeContentHash(memory.EventDecision, docA.Decisions[0].Content)
	if _, err := store.WriteStateAtomic(docA); err != nil {
		t.Fatal(err)
	}
	if err := idx.UpsertStateFile(ctx, repoA); err != nil {
		t.Fatalf("UpsertStateFile update failed: %v", err)
	}
	if old, _ := idx.Search(ctx, SearchRequest{Query: "flamingo", RepoID: repoA}); len(old) != 0 {
		t.Fatalf("expected old flamingo hit removed, got %+v", old)
	}
	if upd, _ := idx.Search(ctx, SearchRequest{Query: "giraffe", RepoID: repoA}); len(upd) != 1 {
		t.Fatalf("expected updated giraffe hit, got %+v", upd)
	}

	// Delete state.md for repoA and confirm repoB remains untouched.
	if err := os.Remove(store.StatePath(repoA)); err != nil {
		t.Fatal(err)
	}
	if err := idx.UpsertStateFile(ctx, repoA); err != nil {
		t.Fatalf("UpsertStateFile delete failed: %v", err)
	}
	if afterDel, _ := idx.Search(ctx, SearchRequest{Query: "giraffe", RepoID: repoA}); len(afterDel) != 0 {
		t.Fatalf("expected giraffe hit removed after state.md deletion, got %+v", afterDel)
	}
	if bHits, err := idx.Search(ctx, SearchRequest{Query: "zebra", RepoID: repoB}); err != nil || len(bHits) != 1 {
		t.Fatalf("expected repoB untouched, got %+v err=%v", bHits, err)
	}
}

func TestRebuildAllNoPerRowDeleteAndHelpers(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)
	repoID := "bulk-000000000001"
	day1 := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	r1, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Bulk rebuild alpha token",
		MachineID: "m1",
		Now:       day1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventNext,
		Content:   "Bulk rebuild beta token",
		MachineID: "m1",
		Now:       day2,
	}); err != nil {
		t.Fatal(err)
	}
	// Duplicate r1.Event into day2 log to verify RebuildAll deduplicates without per-row delete.
	if err := memory.AppendLogEntry(store.LogPathForTime(repoID, day2), r1.Event); err != nil {
		t.Fatal(err)
	}

	idx, _, err := Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := idx.RebuildAll(ctx)
	if err != nil {
		t.Fatalf("RebuildAll failed: %v", err)
	}
	if stats.EventsCount != 2 {
		t.Fatalf("EventsCount = %d, want 2", stats.EventsCount)
	}
	if got := idx.normalizeSourcePath(""); got != "" {
		t.Fatalf("normalizeSourcePath empty = %q", got)
	}
	if got := idx.normalizeSourcePath("/outside/file.md"); got != "/outside/file.md" {
		t.Fatalf("normalizeSourcePath outside = %q", got)
	}
	_ = idx.Close()

	var nilIdx *Index
	if err := nilIdx.Close(); err != nil {
		t.Fatalf("nil Close error: %v", err)
	}
}
