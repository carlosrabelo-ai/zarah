# 020 — Search recency decay, filters, and event history

- Status: `implementing`
- Depends on: `004, 005, 006, 013, 019`

## Goal

Improve FTS5 search relevance with deterministic recency decay, active-state boosting, and `--tag`/`--since`/`--until` filtering across CLI, MCP, and Web, and expose full supersession/retraction chains via `zarah history <event-id>` and `/zarah/projects/{repoID}/history/{eventID}`.

## Invariants

From [000-constitution.md](000-constitution.md):

- Zero new external dependencies in `go.mod`; ranking is 100% deterministic and zero-LLM with injectable `Now` clock for tests.
- SQLite `index.db` remains strictly derived and disposable (no destructive schema migration required).
- The Web console preserves strict CSP (`script-src 'none'`), `html/template` auto-escaping, cookie auth under `/zarah/`, and strict `repoID` / UUIDv7 `eventID` validation.
- Statement coverage for `zarah/internal/index` remains ≥ 80%.

## Behavior

### Recency decay and filters (`zarah/internal/index/search.go`)

Extend `SearchRequest`:

```go
type SearchRequest struct {
	Query  string
	RepoID string
	Types  []memory.EventType
	Tags   []string  // exact lowercase tag match (AND semantics)
	Since  string    // inclusive lower bound (YYYY-MM-DD or RFC3339 UTC)
	Until  string    // inclusive upper bound (YYYY-MM-DD or RFC3339 UTC)
	Raw    bool      // when true, disable recency decay and active-state boost
	Limit  int
	Now    time.Time // optional clock override for deterministic tests
}
```

- Validate filter parameters:
  - Normalize each tag to lowercase and reject invalid tag format.
  - Parse `Since` (`YYYY-MM-DD` → `YYYY-MM-DDT00:00:00Z`, or RFC3339 UTC).
  - Parse `Until` (`YYYY-MM-DD` → `YYYY-MM-DDT23:59:59Z`, or RFC3339 UTC).
  - Reject `Since > Until`.
- Candidate retrieval & filtering:
  - Fetch up to `min(limit*4, 200)` BM25 candidates from `events_fts` (applying `repo_id` and `event_type` SQL filters).
  - Filter candidates in Go by exact tag membership (all requested `Tags` present) and inclusive timestamp bounds `[Since, Until]`.
- Deterministic re-ranking (when `!req.Raw`):
  - `ageDays = math.Max(0, now.Sub(hitTS).Hours()/24.0)`
  - `decayFactor = 0.3 + 0.7*math.Exp(-ageDays/30.0)` (floor `0.3`, nominal decay constant 30 days)
  - `stateBoost = 1.15` when `hit.SourceKind == "state"`, else `1.0`
  - Because SQLite BM25 scores are negative (more negative = better match), compute `effectiveScore = bm25Score * decayFactor * stateBoost` and sort ascending by `effectiveScore`, breaking ties by `timestamp DESC, event_id DESC`.
  - When `req.Raw` is `true`, preserve pure BM25 ordering.
- Truncate final slice to `normalizeLimit(req.Limit)`.

### Search surfaces (CLI, MCP, Web)

- `zarah search`: add repeatable `--tag <tag>`, `--since <date|RFC3339>`, `--until <date|RFC3339>`, and `--raw` flags.
- MCP `memory_search`: add optional `tags` (string array), `since`, `until`, and `raw` (boolean) parameters.
- Web `GET /zarah/search`: accept optional `tag`, `since`, and `until` query parameters, render corresponding inputs in `templates/search.html`, and return `400 Bad Request` on invalid filter values.

### Event evolution history (`zarah/internal/memory/history.go`, CLI, Web)

```go
type HistoryNode struct {
	Event  Event  `json:"event"`
	Status string `json:"status"` // "active", "superseded", "retracted", or "archived"
}

type HistoryChain struct {
	RepoID string        `json:"repo_id"`
	Target string        `json:"target_id"`
	Nodes  []HistoryNode `json:"nodes"` // ordered oldest -> newest by uuidv7.Compare
}

func (s *Store) EventHistory(repoID, eventID string) (HistoryChain, error)
```

- Reads daily logs under `s.LogDir(repoID)` and loads current `state.md` (when present) to determine active status.
- Builds the connected component of `Supersedes` edges containing `eventID` (handling both backward ancestors and forward replacements/retractions).
- Sorts nodes oldest-to-newest using `uuidv7.Compare`.
- Assigns each node's `Status`:
  - `"retracted"` if targeted by an `EventRetract` node or if the node itself is `EventRetract`.
  - `"superseded"` if targeted by a non-retract newer event.
  - `"active"` if its `ID` is currently present in `state.md`.
  - `"archived"` otherwise (evicted by FIFO/TTL/ceiling).
- Returns a dedicated `*NotFoundError` when `eventID` does not exist in the project's logs.
- CLI command:
  ```text
  zarah history <event-id> [--project <dir>] [--repo-id <id>] [--global] [--json]
  ```
  - Exit codes: `0` success, `1` not found or I/O error, `2` invalid UUIDv7 or flags.
- Web route:
  - `GET /zarah/projects/{repoID}/history/{eventID}` (cookie-authenticated).
  - Returns `400 Bad Request` on invalid `repoID` or `eventID`, `404 Not Found` if missing, and renders the timeline with auto-escaped `templates/history.html`.
  - Link event entries in `templates/log.html` to `/zarah/projects/{{$.RepoID}}/history/{{.ID}}`.

## Acceptance

- `zarah/internal/index/query_test.go`:
  - `TestSearchRecencyDecayAndRawMode` (verifies recent match outranks older identical-BM25 match when `!Raw`, active `state` item receives boost, and `Raw: true` restores pure BM25 order).
  - `TestSearchTagAndTimeRangeFilters` (verifies AND tag matching, inclusive `Since`/`Until` dates, invalid filter rejection).
- `zarah/internal/memory/history_test.go`:
  - `TestEventHistoryChainAcrossSupersedesAndRetract` (builds `v1 -> v2 -> RETRACT` chain across multiple daily log files and verifies ordering and node statuses regardless of which ID in the chain is queried).
- `zarah/internal/cli/cmd_index_test.go` and `zarah/internal/cli/cmd_memory_test.go`:
  - `TestSearchFlagsTagSinceUntilRaw`.
  - `TestHistoryCommandCLI`.
- `zarah/internal/web/web_test.go`:
  - `TestSearchWebTagAndTimeFilters`.
  - `TestWebHistoryPageAndInvalidID400`.
- Human-runnable checkpoint:
  - `make build`, `./target/debug/zarah search "sqlite" --tag sqlite --since 2026-01-01`, and `./target/debug/zarah history <event-id> --json`.
  - `go test -cover ./zarah/internal/index/...` ≥ 80% and `make quality` exits `0`.

## Out of scope

- Vector embeddings, semantic similarity search, or LLM re-ranking.
- Guided workstation initialization (`021`).
- Public bilingual documentation updates (`022`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 020.1 Implement recency decay and tag/time filters in `zarah/internal/index/search.go` — extend `SearchRequest`, apply deterministic decay and active-state boost unless `Raw`, and add `TestSearchRecencyDecayAndRawMode` and `TestSearchTagAndTimeRangeFilters` in `query_test.go`; verify tests pass.
- [x] 020.2 Wire `--tag`, `--since`, `--until`, and `--raw` into CLI and MCP search — update `zarah/internal/cli/cmd_index.go` and `zarah/internal/mcp/tools*.go` plus tests; verify tests pass.
- [ ] 020.3 Add `tag`, `since`, and `until` filters to `/zarah/search` — update `zarah/internal/web/web.go` and `templates/search.html` plus `TestSearchWebTagAndTimeFilters` in `web_test.go`; verify tests pass.
- [ ] 020.4 Implement `Store.EventHistory` and `zarah history` — add `zarah/internal/memory/history.go`, `history_test.go`, CLI command in `zarah/internal/cli/`, and `TestHistoryCommandCLI`; verify tests pass.
- [ ] 020.5 Add Web history timeline view — add `GET /zarah/projects/{repoID}/history/{eventID}` and `templates/history.html` with links from `templates/log.html` plus `TestWebHistoryPageAndInvalidID400`; verify `index` coverage ≥ 80% and `make quality` exits `0`.
