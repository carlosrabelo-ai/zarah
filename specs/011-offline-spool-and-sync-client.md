# 011 — Offline spool and sync client

- Status: `done`
- Depends on: `002, 004, 005, 006, 007, 010`

## Goal

Provide the strict offline UUIDv7 event spool (`spool/<uuidv7>.json`), the authenticated HTTP/REST sync client with locked `sync-state.yaml`, no-echo wiring into CLI/MCP/hooks, and the `zarah spool status` and `zarah sync` commands.

## Invariants

From [000-constitution.md](000-constitution.md):

- `SpoolEvent` serialized JSON is strictly ≤ `4096` bytes (`MaxEventBytes = 4096`), decoded with `DisallowUnknownFields()`.
- Supports `EventRetract` (`RETRACT`) and optional RFC 3339 UTC `expires_at`.
- `Ack` and `Reject` strictly validate UUIDv7 filenames before moving or deleting files.
- Corrupt spool files are quarantined without losing other queued entries; transient failures (`503`, timeout, `401`) retain the queue.
- Pulled remote events are applied locally via `ApplyExactEvent` and never re-enqueued into the spool (no echo loop).
- `sync-state.yaml` updates are protected by `flock` and `atomicfile.Write`.
- Statement coverage for `zarah/internal/spool` is ≥ 80%.

## Behavior

### Offline spool (`zarah/internal/spool/event.go`, `spool.go`)

- `SpoolEvent` fields: `schema_version` (`1`), `event_id` (UUIDv7), `repo_id`, `remote_url`, `type` (`DECISION|WIP|NEXT|DEAD_END|RETRACT`), `content`, `tags` (max 8), `timestamp` (RFC 3339 UTC), `machine_id`, `content_hash` (64-hex SHA-256), `supersedes`, `expires_at`.
- `FromMemoryEvent(ev memory.Event, remoteURL string) SpoolEvent`, `(e SpoolEvent) ToMemoryEvent() (memory.Event, error)`, `ValidateEvent(e SpoolEvent) error`, and `DecodeEventStrict(data []byte) (SpoolEvent, error)`.
- `NewQueue(dataDir string) *Queue`: manages `spool/`, `spool/corrupt/`, and `spool/rejected/` with `Enqueue`, `List` (sorted by UUIDv7, tolerating concurrent deletes), `Ack`, `Reject`, and `Status` (`pending`, `corrupt`, `rejected`).

### Sync client and state (`zarah/internal/syncclient/client.go`, `syncstate.go`)

- Constants: `DefaultHookTimeout = 1500ms`, `DefaultSyncTimeout = 15s`, `MaxPushBatchEvents = 50`, `DefaultPullLimit = 100`, `MaxPullLimit = 500`, `MaxHandoffBody = 4096`.
- `NewClient(opts Options) (*Client, error)`: accepts `http` or `https` URLs with non-empty host; otherwise returns `*InvalidServerURLError`.
- `ErrUnauthorized` returned on HTTP `401`.
- Operations:
  - `DrainSpool`: pushes queued batches (≤ 50 events) to `POST /v1/events`, handles partial `applied`/`duplicate`/`rejected` results, rejects unknown event IDs safely, retains queue on `503`/timeout/`401`.
  - `PullState`: calls `GET /v1/projects/{repoID}/state` with `If-None-Match` ETag (`304 Not Modified`), validates returned Markdown and cross-repo identity.
  - `PullEvents`: paginates `GET /v1/projects/{repoID}/events?since=<id>`, detects pagination stalls, validates cross-repo IDs, and never re-enqueues into the spool.
  - `SyncHandoff` (push/pull): syncs `handoff.md` via `GET`/`PUT /v1/projects/{repoID}/handoff` using RFC 3339 last-writer-wins (LWW); on equal `created_at`, a `consumed: true` snapshot supersedes an unconsumed one so consumption converges across machines, and consumed tombstones are never pulled into repos without a local handoff.
- `LoadSyncState`, `SaveSyncState`, `UpdateSyncState`, `WithSyncStateLock` persist per-repo `LastEventID` and `StateETag` in `<data-dir>/sync-state.yaml`.

### Sync wiring and CLI (`zarah/internal/cli/sync_wiring.go`, `cmd_sync.go`)

- Wires spool enqueue into `zarah append`, `zarah forget`, `zarah mcp`, and `hooks.SyncHooks` pull/drain (including `_global` state and handoff sync).
- `zarah spool status [--json]`.
- `zarah sync [--project <dir>] [--repo-id <id>] [--global] [--push-only] [--pull-only] [--json]`.
- Returns exit code `3` when the server rejects the bearer token (`ErrUnauthorized`).

## Acceptance

- `zarah/internal/spool/spool_test.go`: `TestDecodeEventStrictRejectsUnknownFieldsAndOversize`, `TestEnqueueAndListUUIDv7Order`, `TestCorruptFileQuarantined`, `TestAckAndReject`, `TestAckRejectValidateUUIDv7`, `TestListIgnoresConcurrentDelete`, `TestValidateEventEdges`, `TestSpoolEventRetractAndExpiresValidation`.
- `zarah/internal/syncclient/client_test.go`: `TestNewClientValidatesServerURL`, `TestDrainSpoolPartialAckAndDuplicateAndReject`, `TestDrainSpoolRetainsQueueOn503TimeoutAnd401`, `TestPullStateETag304AndValidatesMarkdown`, `TestPullEventsDoesNotReEnqueueToSpool`, `TestSyncClientHandoffPushPull`, `TestDrainSpoolRejectsUnknownEventID`, `TestCrossRepoValidation`, `TestPullEventsStallError`, `TestSyncStateFlock`, `TestSyncHandoffRFC3339LWW`, `TestSyncHandoffConsumedConvergence`.
- `zarah/internal/cli/sync_wiring_test.go`: `TestSpoolEnqueueAndNoEchoLoopIntegration`, `TestHooksPullGlobalAndSyncHandoff`.
- `zarah/internal/cli/cmd_sync_test.go`: `TestSpoolStatusCommand`, `TestSyncCommandFlowAndExitCodes`.
- Checkpoint: run `./target/debug/zarah spool status --json`; `./.make/check-coverage.sh` reports ≥ 80% for `spool`.

## Out of scope

- Central HTTP/REST sync daemon and Git auto-commit (`012`).
- Web console (`013`).
- Guided `zarah init` config generator (`014`).

## Tasks

- [x] 011.1 Implement SpoolEvent schema and validation — add `zarah/internal/spool/event.go` enforcing 4,096-byte JSON cap, `RETRACT`, and `expires_at`.
- [x] 011.2 Implement offline Queue and tests — add `zarah/internal/spool/spool.go` and `spool_test.go` covering quarantine, ack/reject UUIDv7 checks, and concurrent deletes.
- [x] 011.3 Implement HTTP/REST sync client and locked sync-state — add `zarah/internal/syncclient/client.go`, `syncstate.go`, and `client_test.go`.
- [x] 011.4 Wire spool/sync into CLI, MCP, and hooks — add `zarah/internal/cli/sync_wiring.go`, `sync_wiring_test.go`, `cmd_sync.go`, and `cmd_sync_test.go`.
