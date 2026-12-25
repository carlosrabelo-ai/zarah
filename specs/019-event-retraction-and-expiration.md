# 019 — Event retraction and per-event expiration

- Status: `implementing`
- Depends on: `004, 006, 011, 012`

## Goal

Support deterministic append-only logical retraction (`RETRACT` via `zarah forget` and MCP `memory_forget`) and optional per-event expiration (`--expires` / `expires_at`) synced cleanly across machines without manually editing `state.md`.

## Invariants

From [000-constitution.md](000-constitution.md):

- Zero new external dependencies in `go.mod`; all logic is 100% deterministic and zero-LLM.
- Full backward compatibility with existing `log/YYYY-MM-DD.md`, `state.md`, and `SpoolEvent` records (missing `expires_at` remains valid).
- `EventRetract` requires a valid RFC 9562 UUIDv7 `supersedes` target, is appended to daily logs and queued/reconciled through the sync spool, and is never inserted as an active `StateItem` in `state.md`.
- Statement coverage for `zarah/internal/memory` and `zarah/internal/spool` remains ≥ 80%.

## Behavior

### Core memory model (`zarah/internal/memory`)

- Add event type constant `EventRetract EventType = "RETRACT"` and accept it in `ParseEventType`.
- Add optional field `ExpiresAt string` (RFC3339 UTC) to `Event`, `StateItem`, and `AppendRequest`.
- Add expiration parser helper:
  ```go
  // ParseExpiration accepts "", "YYYY-MM-DD" (normalized to 23:59:59Z),
  // "<N>d" (1..3650 days from now in UTC), or RFC3339 UTC timestamp.
  func ParseExpiration(raw string, now time.Time) (string, error)
  ```
  - Invalid strings, out-of-range `<N>d` (outside `1..3650`), or unparseable dates return `*ValidationError`.
- `AppendRequest.Validate()`:
  - When `Type == EventRetract`, require `Supersedes != ""`; otherwise return `*ValidationError` with exact message `retract event requires a valid supersedes event_id`.
  - When `Type == EventRetract` and `strings.TrimSpace(Content) == ""`, default content to `"retracted"`.
  - Validate `ExpiresAt` (when non-empty) as valid RFC3339 UTC.
- Daily log codec (`zarah/internal/memory/log.go`):
  - `FormatLogEntry` appends `expires=<RFC3339>` to the `<!-- zarah:event ... -->` header comment only when `ExpiresAt != ""` (preserving byte-for-byte format for existing events).
  - `parseLogHeaderLine` parses optional `fields["expires"]` as RFC3339 when present.
- State codec (`zarah/internal/memory/state.go`):
  - When `StateItem.ExpiresAt != ""`, render `[expires:<RFC3339>]` immediately before `[tags:...]` (or at the end of the line when tags are absent).
  - `ParseState` round-trips `[expires:<RFC3339>]` without loss and leaves legacy lines unaffected.
- Reduction and compaction (`reduce.go`, `compact.go`):
  - `ApplyEventToState` handles `EventRetract` by removing any item whose `ID == ev.Supersedes` from `Decisions`, `CurrentAndNext`, and `DeadEnds` without adding a new `StateItem`.
  - `Compact` removes items from all sections where `ExpiresAt != ""` and parsed timestamp `<= now` before applying FIFO caps and token-ceiling eviction.

### Offline spool and sync server (`zarah/internal/spool`, `zarah/internal/server`)

- Add `ExpiresAt string` (`json:"expires_at,omitempty"`) to `SpoolEvent`.
- `FromMemoryEvent` and `ToMemoryEvent` copy `ExpiresAt` and `EventRetract` without changing `ComputeContentHash(ev.Type, ev.Content)`.
- `ValidateEvent`:
  - When `ExpiresAt != ""`, require valid RFC3339 timestamp (`invalid expires_at "<val>": ...`).
  - When `Type == EventRetract`, require valid UUIDv7 `Supersedes` (`retract event requires a valid supersedes event_id`).
- Server reconciler applies `RETRACT` and `expires_at` via the same `memory.Store` reduction path so retracted and expired items converge across machines.

### CLI and MCP surfaces (`zarah/internal/cli`, `zarah/internal/mcp`)

- `zarah append`: add `--expires <YYYY-MM-DD|Nd|RFC3339>` flag (parsed via `memory.ParseExpiration`).
- Add `zarah forget`:
  ```text
  zarah forget <event-id> [--project <dir>] [--repo-id <id>] [--global] [--reason <text>] [--json]
  ```
  - Registered in `zarah/internal/cli/cli.go`.
  - Validates `<event-id>` as RFC 9562 UUIDv7 (exit `2` on invalid ID or flags, `1` on runtime/I/O error, `0` on success).
  - Appends an `EventRetract` record targeting `<event-id>` (defaulting content to `"retracted"` when `--reason` is omitted), updates FTS5, and enqueues to the spool when `sync.enabled` is true.
- MCP tools (`zarah/internal/mcp`):
  - Add optional `expires_at` string parameter to `memory_append`.
  - Add new tool `memory_forget` accepting required `event_id` (UUIDv7) and optional `reason` and `global` boolean.

## Acceptance

- `zarah/internal/memory/reduce_test.go` (or `state_test.go`):
  - `TestParseExpirationFormats` (covers `""`, `YYYY-MM-DD`, `7d`, RFC3339, invalid formats, `0d`, and `3651d`).
  - `TestRetractRemovesActiveItemAndPersistsLog` (verifies `DECISION` removed from `state.md`, `RETRACT` preserved in daily log, missing `supersedes` rejected).
  - `TestPerEventExpirationCompactsAllTypes` (verifies expired `DECISION`/`NEXT` are compacted out while unexpired items remain; verifies `state.md` and log round-trip).
- `zarah/internal/spool/spool_test.go`:
  - `TestSpoolEventRetractAndExpiresValidation` (round-trips `RETRACT` and `expires_at`; rejects invalid `expires_at` and `RETRACT` without `supersedes`).
- `zarah/internal/cli/cmd_memory_test.go`:
  - `TestForgetCommandAndAppendExpires` (appends with `--expires 7d`, forgets via `zarah forget <id>`, verifies item disappears from `zarah state` and invalid UUID exits `2`).
- `zarah/internal/mcp/tools_test.go`:
  - `TestMCPMemoryForgetAndExpiresAt` (verifies `memory_append` with `expires_at` and `memory_forget` removing the active item).
- Human-runnable checkpoint:
  - `make build` followed by `zarah append --repo-id demo-000000000001 --type DECISION --expires 7d "Temporary workaround"` and `zarah forget <event-id> --repo-id demo-000000000001` removes the entry cleanly from `state.md` while keeping the audit record in the daily log.
  - `make quality` exits `0`.

## Out of scope

- Recency decay ranking, search filters, and supersession history views (`020`).
- Guided workstation config initialization (`021`).
- Public bilingual documentation updates (`022`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 019.1 Add `EventRetract`, `ExpiresAt`, and `ParseExpiration` in `zarah/internal/memory` — update `types.go`, `log.go`, `state.go`, `reduce.go`, and `compact.go` with unit tests (`TestParseExpirationFormats`, `TestRetractRemovesActiveItemAndPersistsLog`, `TestPerEventExpirationCompactsAllTypes`); verify tests pass.
- [ ] 019.2 Support `EventRetract` and `expires_at` in `zarah/internal/spool` and reconciler — extend `SpoolEvent` and validation with `TestSpoolEventRetractAndExpiresValidation` and confirm server reconciliation applies retractions and expirations cleanly; verify tests pass.
- [ ] 019.3 Add `--expires` to `zarah append` and implement `zarah forget` — update `zarah/internal/cli/cmd_memory.go` and `cli.go` plus `TestForgetCommandAndAppendExpires` in `cmd_memory_test.go`; verify tests pass.
- [ ] 019.4 Expose `expires_at` and `memory_forget` in `zarah/internal/mcp` — update `tools_schemas.go` and `tools.go` plus `TestMCPMemoryForgetAndExpiresAt` in `tools_test.go`; verify tests pass.
- [ ] 019.5 Verify coverage and quality gate — confirm `memory` and `spool` coverage remain ≥ 80%, run the CLI checkpoint, and verify `make quality` exits `0`.
