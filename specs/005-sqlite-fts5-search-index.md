# 005 — SQLite FTS5 search index

- Status: `implementing`
- Depends on: `004`

## Goal

Provide a derived, disposable pure-Go SQLite FTS5 search index (`<data-dir>/index.db`) that rebuilds cleanly from Markdown files on disk and powers `zarah reindex` and `zarah search`.

## Invariants

From [000-constitution.md](000-constitution.md):

- Uses `modernc.org/sqlite` (pure-Go driver `"sqlite"`) so `CGO_ENABLED=0` static builds include full FTS5 support.
- `index.db` is strictly derived and disposable: deleting or corrupting it never loses memory, and automatic/manual rebuild from `projects/` restores identical search results.
- Raw user/agent queries are sanitized before passing to FTS5 `MATCH` so arbitrary punctuation never produces SQLite syntax errors.
- No external LLM or embedding API calls.

## Behavior

### Dependency update (`go.mod`)

Add `modernc.org/sqlite` (latest stable v1.x compatible with Go 1.24) to `go.mod` and run `go mod tidy`.

### Database path and PRAGMAs

File path: `<data-dir>/index.db`. Executed on every `Open`:

```sql
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA busy_timeout = 5000;
PRAGMA temp_store = MEMORY;
PRAGMA foreign_keys = ON;
```

### Exact SQLite DDL (`zarah/internal/index/schema.go`)

```sql
CREATE TABLE IF NOT EXISTS schema_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS indexed_files (
    path     TEXT PRIMARY KEY,
    repo_id  TEXT NOT NULL,
    sha256   TEXT NOT NULL,
    mtime_ns INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS applied_events (
    event_id     TEXT PRIMARY KEY,
    repo_id      TEXT NOT NULL,
    event_type   TEXT NOT NULL,
    timestamp    TEXT NOT NULL,
    machine_id   TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    source_path  TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_applied_events_repo_id
    ON applied_events(repo_id, event_id);

CREATE VIRTUAL TABLE IF NOT EXISTS events_fts USING fts5(
    event_id UNINDEXED,
    repo_id UNINDEXED,
    event_type UNINDEXED,
    source_kind UNINDEXED,
    timestamp UNINDEXED,
    tags,
    content,
    tokenize = 'porter unicode61 remove_diacritics 2'
);
```

- `schema_meta` stores `schema_version = "1"`.
- On `Open(dataDir)`:
  - If `index.db` fails integrity check on schema probe, returns `SQLITE_CORRUPT` / `SQLITE_NOTADB`, or has a mismatched `schema_version`, close handle, remove `index.db`, `index.db-wal`, and `index.db-shm`, recreate with fresh DDL, and mark `needsRebuild = true`.

### Go API (`zarah/internal/index/index.go`)

```go
package index

type Index struct { /* db *sql.DB; dataDir string; path string */ }

type RebuildStats struct {
	FilesScanned int `json:"files_scanned"`
	FilesIndexed int `json:"files_indexed"`
	FilesRemoved int `json:"files_removed"`
	EventsCount  int `json:"events_count"`
	Rebuilt      bool `json:"rebuilt"`
}

type SearchRequest struct {
	Query  string
	RepoID string             // empty = all projects
	Types  []memory.EventType // empty = all types
	Limit  int                // default 10, clamped to [1, 50]
}

type SearchHit struct {
	EventID    string           `json:"event_id"`
	RepoID     string           `json:"repo_id"`
	Type       memory.EventType `json:"type"`
	Timestamp  string           `json:"timestamp"`
	SourceKind string           `json:"source_kind"` // "log" or "state"
	Tags       []string         `json:"tags,omitempty"`
	Snippet    string           `json:"snippet"`
	Score      float64          `json:"score"` // BM25 score (lower/more negative = better match)
}

func Open(dataDir string) (*Index, bool, error) // returns (idx, needsRebuild, err)
func (idx *Index) Close() error
func (idx *Index) NeedsRebuild() bool
func (idx *Index) RebuildAll(ctx context.Context) (RebuildStats, error)
func (idx *Index) SyncIncremental(ctx context.Context) (RebuildStats, error)
func (idx *Index) UpsertEvent(ctx context.Context, ev memory.Event, sourcePath string) error
func (idx *Index) HasEvent(ctx context.Context, eventID string) (bool, error)
func (idx *Index) EventCount(ctx context.Context) (int, error)
func (idx *Index) Search(ctx context.Context, req SearchRequest) ([]SearchHit, error)
```

#### Rebuild & incremental sync rules

- Scans `<data-dir>/projects/<repo-id>/log/*.md` (`source_kind = "log"`) first, then `<data-dir>/projects/<repo-id>/state.md` (`source_kind = "state"`). The reserved `_global` directory (`projects/_global/`) is indexed identically to regular repositories with zero schema special-casing.
- `RebuildAll`: inside a single SQL transaction, deletes all rows from `indexed_files`, `applied_events`, and `events_fts`; parses every log file via `memory.ParseLogFile` and inserts all log records; then parses every `state.md` via `memory.ParseState` and inserts a `source_kind = "state"` row **only** for items whose `event_id` is not already present in `applied_events` (preventing duplicate search hits for active items while keeping `PullState`-only machines searchable); records file SHA-256 and `mtime_ns`.
- `SyncIncremental`: compares on-disk files against `indexed_files`. Unchanged files (matching `mtime_ns` and `sha256`) are skipped. Added/modified log files delete prior rows matching that `source_path` and replace any existing `source_kind = "state"` row whose `event_id` now exists in the log; added/modified `state.md` files delete prior `source_kind = "state"` rows for that `repo_id` and re-insert only items absent from `applied_events`. Deleted files remove their rows.
- `UpsertEvent`: idempotent inside a transaction — if `applied_events` already has `event_id` with `source_kind = "state"`, replaces that row with the full `log` record in `applied_events` and `events_fts` (`source_kind = "log"`); if `event_id` is absent, inserts into both tables. Used by `zarah append` (best-effort, auto-rebuilding if `NeedsRebuild()`), `memory_append`, and `zarah serve`.

#### Query sanitization (`zarah/internal/index/query.go`)

```go
func SanitizeFTSQuery(raw string) string
```

Rules:

1. Trim whitespace; split on Unicode whitespace.
2. For each token, detect optional trailing `*` prefix wildcard (only if the base token has ≥ 2 alphanumeric chars).
3. Strip embedded quotes and FTS5 operator punctuation (`"`, `'`, `(`, `)`, `^`, `:`, `+`, `-` when leading); split tokens containing internal `/`, `-`, `.`, `:` into alphanumeric subterms when needed or wrap cleanly in double quotes with `""` escaping.
4. Emit space-separated quoted terms (implicit FTS5 `AND`), e.g. `"sqlite" "fts5"` or `"arch"*`.
5. Ignore reserved bare operator keywords (`AND`, `OR`, `NOT`, `NEAR`) unless lowercased or quoted as normal search words (always quote them!).
6. If zero valid terms remain, return `""`. `Search` treats `""` as zero results with `nil` error.

#### Search SQL

```sql
SELECT
    event_id,
    repo_id,
    event_type,
    source_kind,
    timestamp,
    tags,
    snippet(events_fts, 6, '[', ']', '...', 24) AS snippet,
    bm25(events_fts, 0.0, 0.0, 0.0, 0.0, 0.0, 2.0, 1.0) AS score
FROM events_fts
WHERE events_fts MATCH ?
  [AND repo_id = ?]
  [AND event_type IN (...)]
ORDER BY score ASC, timestamp DESC, event_id DESC
LIMIT ?;
```

Tags column receives weight `2.0` and content column receives weight `1.0`.

### CLI commands

```text
zarah reindex [--full] [--json]
zarah search [--project <dir>] [--repo-id <id>] [--global] [--all] [--type <TYPE> ...] [--limit <N>] [--json] <query>
```

- `zarah reindex`: runs `SyncIncremental` by default, or `RebuildAll` when `--full` (or when `needsRebuild == true`). Prints summary or JSON of `RebuildStats`.
- `zarah search`: opens index (auto-rebuilds if `needsRebuild == true`), resolves `repo_id` unless `--all` or `--repo-id` is set, runs `Search`, prints formatted hits or JSON array.
- Exit codes: `0` success, `1` SQLite/I/O error, `2` invalid flags or empty query argument.

## Acceptance

- `zarah/internal/index/query_test.go`: `TestSanitizeFTSQuery` (table-driven: plain words, prefix `*`, hyphenated `foo-bar`, paths `cmd/zarah`, `error:42`, unmatched quotes `"unclosed`, `NOT AND OR`, empty/punctuation-only strings).
- `zarah/internal/index/index_test.go`:
  - `TestFTS5AvailableUnderCGO0` (verifies `events_fts` virtual table creation and BM25 query).
  - `TestDeleteAndRebuildEquivalence` (indexes events, deletes `index.db`, reopens, runs `RebuildAll`, asserts identical hits and `HasEvent` results).
  - `TestCorruptDatabaseAutoRecovers` (writes garbage bytes to `index.db`, opens, confirms auto-recreation and rebuild).
  - `TestIncrementalSyncHandlesAddModifyDelete`.
  - `TestNoDuplicateHitsBetweenLogAndState` (verifies active items present in both `log/` and `state.md` return exactly one hit with `source_kind = "log"`, while `state.md`-only items remain searchable with `source_kind = "state"` and are upgraded on log upsert).
  - `TestSearchFiltersByRepoAndTypeAndBM25Ranking`.
- Human-runnable checkpoint:
  - `make build-linux` succeeds with `CGO_ENABLED=0` (proving pure-Go SQLite FTS5).
  - Append two events, delete `<data-dir>/index.db`, run `./target/debug/zarah reindex --full`, then `./target/debug/zarah search --repo-id demo-000000000001 "sqlite"` returns the matching hit.

## Out of scope

- Exposing `memory_search` over MCP stdio (`006`).
- Running incremental sync from `session-end` hook (`007`).
- Agent plugins (`008`), repository bootstrap (`009`), and cross-agent handoff (`010`).
- Central server `/v1/search` endpoint (`012`) and Web console (`013`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 005.1 Add `modernc.org/sqlite` dependency and schema — update `go.mod`/`go.sum`, add `zarah/internal/index/schema.go` with DDL and PRAGMAs; verify `CGO_ENABLED=0 go build ./zarah/...` compiles.
- [x] 005.2 Implement FTS5 query sanitizer — add `zarah/internal/index/query.go` and `query_test.go` preventing syntax errors on hostile punctuation and keywords; verify `go test -v ./zarah/internal/index/...` passes.
- [ ] 005.3 Implement index open, corrupt recovery, and rebuild — add `zarah/internal/index/index.go` (`Open`, `RebuildAll`, `SyncIncremental`, `UpsertEvent`, `HasEvent`) and recovery/rebuild tests; verify tests pass.
- [ ] 005.4 Implement BM25 search — add `zarah/internal/index/search.go` and ranking/filter tests in `index_test.go`; verify `go test -v ./zarah/internal/index/...` passes.
- [ ] 005.5 Wire `zarah reindex` and append index upsert — register `zarah reindex` in `zarah/internal/cli/` and wire best-effort `UpsertEvent` into `zarah append` (auto-rebuilding if missing); verify delete-and-rebuild test passes.
- [ ] 005.6 Wire `zarah search` CLI command — register `zarah search` with `--project`, `--repo-id`, `--all`, `--type`, `--limit`, and `--json` in `zarah/internal/cli/` with CLI tests; verify end-to-end search checkpoint passes.
