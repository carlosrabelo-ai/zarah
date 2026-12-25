# 005 — SQLite FTS5 search index

- Status: `done`
- Depends on: `002, 004`

## Goal

Provide the derived, disposable pure-Go SQLite FTS5 search index (`index.db`) with safe query sanitization, full/incremental rebuild, deterministic BM25 recency decay, tag and time-range filters, and the `zarah reindex` and `zarah search` CLI commands.

## Invariants

From [000-constitution.md](000-constitution.md):

- Uses `modernc.org/sqlite` (`v1.34.5`) so `CGO_ENABLED=0` builds retain full FTS5 support.
- `index.db` is strictly derived and disposable; deleting it or running `zarah reindex --full` reconstructs all indexed entries from Markdown files.
- `busy_timeout` pragma is applied before WAL/other pragmas; busy lock errors never delete `index.db`.
- Schema mismatch, missing FTS5 tables, or corrupt database files trigger recovery/rebuild automatically (`needsRebuild = true`).
- Statement coverage for `zarah/internal/index` is ≥ 80%.

## Behavior

### Schema and lifecycle (`zarah/internal/index/schema.go`, `index.go`, `rebuild.go`)

- `Open(dataDir string) (*Index, bool, error)`: opens `<data-dir>/index.db` via driver `sqlite`, sets `busy_timeout` first, initializes `schema_meta`, `indexed_files`, and `events_fts` FTS5 virtual table, returning `needsRebuild = true` on new/corrupt/mismatched schemas without deleting a busy database.
- `RebuildAll(ctx context.Context) (RebuildStats, error)`: scans all `projects/<repo-id>/log/*.md` and `state.md` files inside a transaction, replacing index rows cleanly without per-row delete churn.
- `SyncIncremental(ctx context.Context) (RebuildStats, error)`: compares SHA-256 content hashes and mtimes in `indexed_files` to add, reindex, or remove changed/deleted Markdown files.
- `UpsertEvent(ctx context.Context, ev memory.Event, logPath string) error` and `UpsertStateFile(ctx context.Context, repoID string) error` keep `index.db` fresh after local appends/retractions.
- `EventCount(ctx context.Context) (int, error)` returns total indexed row count (used by `/v1/status` and `zarah doctor`).
- Deduplicates hits between `log` and `state` so the same active event is not returned twice.

### Query sanitization and ranked search (`query.go`, `search.go`)

- `SanitizeFTSQuery(raw string) string`: strips FTS5 operator syntax, quotes safe tokens, preserves alphanumeric/Unicode terms, and returns empty string when nothing searchable remains.
- Constants: `DefaultSearchLimit = 10`, `MaxSearchLimit = 50`, `maxCandidateRows = 200`, `decayFloor = 0.3`, `decayScale = 0.7`, `decayWindowDays = 30.0`, `activeStateBoost = 1.15`.
- `SearchRequest`: `Query`, `RepoID` (empty = all projects), `Types`, `Tags` (normalized lowercase AND semantics), `Since` / `Until` (`YYYY-MM-DD` inclusive start/end-of-day UTC or RFC 3339 UTC), `Raw` (disables decay and state boost), `Limit` (clamped `[1, 50]`), `Now` (deterministic test clock).
- Fetches `min(limit*4, 200)` candidates ordered by `bm25(events_fts, 0, 0, 0, 0, 0, 2.0, 1.0) ASC, timestamp DESC, event_id DESC` (tags weighted `2.0`, content `1.0`).
- Filters by `Tags` (all required) and inclusive `[Since, Until]`; returns `*memory.ValidationError` on invalid tag, invalid date, or `since > until`.
- When `!Raw`: multiplies raw negative BM25 score by `(0.3 + 0.7 * exp(-ageDays / 30.0)) * stateBoost` where `ageDays = max(0, now.Sub(ts).Hours()/24.0)` and `stateBoost = 1.15` for `source_kind == "state"` (`1.0` otherwise), then re-sorts ascending (more negative = better) and trims to `limit`.

### CLI commands (`zarah/internal/cli/cmd_index.go`)

- `zarah reindex [--full] [--json]`.
- `zarah search [--project <dir>] [--repo-id <id>] [--global] [--all] [--type <TYPE> ...] [--tag <tag> ...] [--since <date|RFC3339>] [--until <date|RFC3339>] [--raw] [--limit <N>] [--json] <query>`.
- Rejects `--all` combined with `--global` or `--repo-id`, invalid `--limit < 1`, invalid `--type`, and validation errors from `idx.Search` with exit code `2`.

## Acceptance

- `zarah/internal/index/schema_test.go`: `TestInitSchemaCreatesTablesAndFTS5`.
- `zarah/internal/index/index_test.go`: `TestFTS5AvailableUnderCGO0`, `TestDeleteAndRebuildEquivalence`, `TestCorruptDatabaseAutoRecovers`, `TestIncrementalSyncHandlesAddModifyDelete`, `TestNoDuplicateHitsBetweenLogAndState`, `TestSearchFiltersByRepoAndTypeAndBM25Ranking`, `TestPragmasBusyTimeoutFirst`, `TestOpenBusyDoesNotDeleteDB`, `TestOpenRecoversOnSchemaMismatchAndMissingTable`, `TestUpsertStateFile`, `TestRebuildAllNoPerRowDeleteAndHelpers`.
- `zarah/internal/index/query_test.go`: `TestSanitizeFTSQuery`, `TestSearchRecencyDecayAndRawMode`, `TestSearchTagAndTimeRangeFilters`.
- `zarah/internal/cli/cmd_index_test.go`: `TestReindexAndAppendUpsert`, `TestSearchCommand`, `TestSearchValidationErrors`, `TestSearchFlagsTagSinceUntilRaw`.
- Checkpoint: run `./target/debug/zarah reindex --full && ./target/debug/zarah search --tag arch --raw <query>`; `./.make/check-coverage.sh` reports ≥ 80% for `index`.

## Out of scope

- MCP `memory_search` wrapper (`006`).
- HTTP `POST /v1/search` endpoint (`012`).
- Web console search page (`013`).

## Tasks

- [x] 005.1 Implement SQLite FTS5 schema and open recovery — add `zarah/internal/index/schema.go`, `index.go`, and `schema_test.go` with `busy_timeout` first and safe recovery.
- [x] 005.2 Implement full and incremental indexing — add `rebuild.go` and `index_test.go` supporting `RebuildAll`, `SyncIncremental`, `UpsertEvent`, and `UpsertStateFile`.
- [x] 005.3 Implement query sanitizer and BM25 search with decay and filters — add `query.go`, `search.go`, and `query_test.go` covering recency decay, `activeStateBoost`, `Tags`, `Since`, `Until`, and `Raw`.
- [x] 005.4 Implement `reindex` and `search` CLI commands — add `zarah/internal/cli/cmd_index.go` and `cmd_index_test.go` wiring all flags and JSON output.
