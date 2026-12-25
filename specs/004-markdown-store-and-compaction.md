# 004 — Markdown store and compaction

- Status: `done`
- Depends on: `002, 003`

## Goal

Provide the authoritative file-first Markdown store (`state.md` and append-only `log/YYYY-MM-DD.md`) with SHA-256/Jaccard deduplication, `RETRACT` tombstones, per-event expiration, deterministic `Reduce` compaction, supersession/retraction history traversal, and the `zarah state`, `zarah append`, `zarah forget`, and `zarah history` CLI commands.

## Invariants

From [000-constitution.md](000-constitution.md):

- Authoritative storage lives exclusively in `projects/<repo-id>/state.md` and `projects/<repo-id>/log/YYYY-MM-DD.md` protected by `projects/<repo-id>/.lock` (`syscall.Flock`) and `atomicfile.Write`.
- Token estimate is strictly `(len(utf8_bytes) + 3) / 4`.
- Hard ceilings: `1500` tokens for project `state.md`, `500` tokens for `_global/state.md`.
- `Event.Content` ≤ `1024` UTF-8 bytes; tags ≤ `8`, each matching `^[a-z0-9][a-z0-9._-]{0,31}$`.
- `MachineID` matches `^[a-z0-9][a-z0-9._-]{0,63}$` (empty defaults to `"local"`).
- `Reduce` is deterministic and independent of input event order.
- Statement coverage for `zarah/internal/memory` is ≥ 80%.

## Behavior

### Event types and validation (`zarah/internal/memory/types.go`)

- Event types: `DECISION`, `WIP`, `NEXT`, `DEAD_END`, and `RETRACT`.
- `ParseEventType(raw string)` accepts all five or returns `*ValidationError`.
- `ValidateExpiresAt(raw string)`: empty or RFC 3339 normalized to UTC.
- `ParseExpiration(raw string, now time.Time)`: accepts empty, `<N>d` (`1..3650` days from `now` in UTC), `YYYY-MM-DD` (normalized to `23:59:59Z`), or RFC 3339 UTC.
- `AppendRequest.Validate()`: validates `RepoID`, `Type`, `Content` (for `RETRACT`, requires non-empty `Supersedes` and defaults blank content to `"retracted"`), `Tags` (lowercased, deduplicated, sorted, max 8), `Supersedes` (valid UUIDv7 if non-empty), `ExpiresAt`, and `MachineID`.

### Append-only daily logs and `state.md` codec (`log.go`, `state.go`)

- Daily logs live at `projects/<repo-id>/log/YYYY-MM-DD.md` with structured event headers preserving multiline content, literal markers, trailing rules, `supersedes`, `expires_at`, `machine_id`, and `content_hash`.
- `state.md` uses YAML frontmatter (`schema_version`, `repo_id`, `remote_url`, `updated_at`, `revision`, `token_estimate`, `token_budget`, `counts.{decisions,wip,next,dead_ends}`) and three ordered sections: `## Active Decisions`, `## Current State & Next Steps`, `## Dead Ends / Do Not Retry` (rendering `- (none)` when empty).

### Deduplication and deterministic compaction (`dedup.go`, `compact.go`, `reduce.go`)

- Exact SHA-256 hash on canonicalized content plus Jaccard token similarity (default threshold `0.85`).
- `Force: true` bypasses deduplication; exact-event replication logs lexical matches without losing distinct event IDs.
- `Reduce(repoID, remoteURL string, events []Event, now time.Time, cfg CompactionConfig, ...) StateDoc`:
  - Applies `Supersedes` replacement and `RETRACT` tombstones (removing targeted items from active state while retaining immutable log entries).
  - Expires any event whose `ExpiresAt` is at or before `now` regardless of event type, plus default TTLs (`WIP`: 14 days, `DEAD_END`: 90 days).
  - Applies FIFO caps (`MaxWIP: 10`, `MaxNext: 10`, `MaxDeadEnds: 15`, `MaxDecisions: 25`).
  - Evicts under token-ceiling pressure in order: `WIP` → `NEXT` → `DEAD_END` → `DECISION`.
  - Uses `_global` budget (`GlobalTokenBudget`, default `500`) when `repoID == "_global"`.
  - Increments `revision` once per committed append mutation (including evictions).

### Store I/O and event history (`store.go`, `store_io.go`, `history.go`)

- `NewStore(dataDir string, cfg CompactionConfig, dedupThreshold float64) *Store` exposes `Append`, `LoadState`, `LoadAllEvents`, `ApplyExactEvent`, `StatePath`, and `EventHistory`.
- `EventHistory(repoID, eventID string) (HistoryChain, error)`: loads all log events and current `state.md`, validates `repoID` and UUIDv7 `eventID`, returns `*NotFoundError` when absent, computes the undirected connected component of `Supersedes` edges, sorts oldest → newest via `uuidv7.Compare`, and labels each node `"retracted"`, `"superseded"`, `"active"`, or `"archived"`.

### CLI commands (`zarah/internal/cli/cmd_memory.go`)

- `zarah state [--project <dir>] [--repo-id <id>] [--global] [--json]`.
- `zarah append --type <DECISION|WIP|NEXT|DEAD_END> [--tag <t> ...] [--supersedes <id>] [--expires <YYYY-MM-DD|Nd|RFC3339>] [--force] [--project <dir>] [--repo-id <id>] [--global] [--json] <content|->` (syncs index after non-dedup write and enqueues spool when sync is enabled).
- `zarah forget <event-id> [--project <dir>] [--repo-id <id>] [--global] [--reason <text>] [--json]` (appends `RETRACT` event with `Supersedes: event-id`, syncs index, enqueues spool when sync is enabled).
- `zarah history <event-id> [--project <dir>] [--repo-id <id>] [--global] [--json]` (prints ordered lifecycle chain or JSON).

## Acceptance

- `zarah/internal/memory/types_test.go`: `TestParseEventType`, `TestValidateContent`, `TestNormalizeTags`, `TestValidateSupersedes`, `TestAppendRequestValidate`.
- `zarah/internal/memory/log_test.go`: `TestLogAppendAndParseRoundTrip`, `TestLogPreservesMultilineContent`, `TestParseLogFileRejectsMalformedHeader`, `TestLogPreservesLiteralMarkerAndTrailingRule`.
- `zarah/internal/memory/state_test.go`: `TestStateRoundTrip`, `TestStateEmptySectionsRenderNone`, `TestMultilineCollapsedInState`, `TestParseStateRejectsInvalidInput`, `TestParseStateStrictTrailingTags`.
- `zarah/internal/memory/dedup_test.go`: `TestCanonicalizeAndHash`, `TestJaccardSimilarity`, `TestDedupExactAndLexical`, `TestSupersedesReplacesTarget`.
- `zarah/internal/memory/compact_test.go`: `TestTTLExpirationWIPAndDeadEnd`, `TestFIFOCapsPerType`, `TestHardTokenBudgetEvictionOrder`, `TestReduceOrderIndependence`, `TestCompactAtRevisionCrossingNineToTen`.
- `zarah/internal/memory/retract_test.go`: `TestParseExpirationFormats`, `TestRetractRemovesActiveItemAndPersistsLog`, `TestPerEventExpirationCompactsAllTypes`.
- `zarah/internal/memory/history_test.go`: `TestEventHistoryChainAcrossSupersedesAndRetract`.
- `zarah/internal/memory/store_test.go`: `TestConcurrentAppendsNoCorruption`, `TestAtomicStateWriteLeavesNoTmpFiles`, `TestGlobalScopeUsesGlobalTokenBudget`, `TestValidationRejectsOversizeAndBadTags`, `TestStoreAppendDedupForceExactAndCompact`, `TestStoreRejectsInvalidMachineID`, `TestStoreAppendSingleRevisionIncrementOnEviction`, `TestAppendExactEventLogsOnLexicalMatch`.
- `zarah/internal/cli/cmd_memory_test.go`: `TestStateAndAppendCommands`, `TestStateAndAppendValidationErrors`, `TestForgetCommandAndAppendExpires`, `TestHistoryCommandCLI`.
- Checkpoint: append an event with `--expires 30d`, inspect with `zarah state`, retract with `zarah forget`, and display the chain with `zarah history`.

## Out of scope

- SQLite FTS5 indexing and search (`005`).
- MCP server (`006`) and lifecycle hooks (`007`).
- Spool queue and multi-machine sync (`011`, `012`).
- Web console history timeline view (`013`).

## Tasks

- [x] 004.1 Implement memory types and expiration parsing — add `zarah/internal/memory/types.go` and `types_test.go` covering all 5 event types, `ValidateExpiresAt`, `ParseExpiration`, and `AppendRequest.Validate`.
- [x] 004.2 Implement daily log and state codecs — add `log.go`, `log_test.go`, `state.go`, and `state_test.go` with strict parsing and YAML frontmatter.
- [x] 004.3 Implement deduplication, compaction, and Reduce — add `dedup.go`, `dedup_test.go`, `compact.go`, `reduce.go`, `compact_test.go`, and `retract_test.go`.
- [x] 004.4 Implement locked Store I/O — add `store.go`, `store_io.go`, and `store_test.go` with `flock`, `atomicfile`, and `_global` budget enforcement.
- [x] 004.5 Implement EventHistory traversal — add `history.go` and `history_test.go` returning sorted connected components with derived lifecycle statuses.
- [x] 004.6 Implement memory CLI commands — add `zarah/internal/cli/cmd_memory.go` and `cmd_memory_test.go` for `state`, `append`, `forget`, and `history`.
