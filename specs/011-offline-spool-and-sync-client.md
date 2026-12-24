# 011 — Offline spool and sync client

- Status: `done`
- Depends on: `004, 006, 007, 010`

## Goal

Add Phase 2 client-side offline UUIDv7 event spooling with strict privacy-boundary validation and HTTP/REST synchronization (usable locally or over any VPN) exposed through `zarah sync` and `zarah spool status`.

## Invariants

From [000-constitution.md](000-constitution.md):

- Raw transcripts and unknown JSON fields are never written to `<data-dir>/spool/` and are strictly rejected on decode (`DisallowUnknownFields`).
- Every serialized `SpoolEvent` JSON file is strictly ≤ `4096` bytes (`content` ≤ `1024` bytes).
- Spool filenames are `<event_id>.json` using RFC 9562 UUIDv7, so lexicographical filename order equals chronological creation order.
- Spool files are deleted ONLY after the server explicitly returns `"applied"` or `"duplicate"` for that `event_id`. Network errors, timeouts, `401`, and `5xx` responses retain every pending file.
- Events pulled from the remote server are written locally via `memory.Store.AppendExactEvent` and never re-enqueued into `spool/` (zero sync echo loops).
- Corrupt/unparseable spool files are quarantined to `spool/corrupt/` instead of wedging the queue.

## Behavior

### Offline spool (`zarah/internal/spool/spool.go`)

Directory layout:

```text
<data-dir>/spool/
├── 0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f.json
├── corrupt/      # unparseable JSON files moved here
└── rejected/     # server-rejected events saved with .reason.txt
```

#### Exact `SpoolEvent` JSON schema

```json
{
  "schema_version": 1,
  "event_id": "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f",
  "repo_id": "zarah-3a9f12c04e8b",
  "remote_url": "github.com/carlosrabelo/zarah",
  "type": "DECISION",
  "content": "Use modernc.org/sqlite for CGO_ENABLED=0 static builds.",
  "tags": ["architecture", "sqlite"],
  "timestamp": "2026-12-23T15:30:00Z",
  "machine_id": "workstation-01",
  "content_hash": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
  "supersedes": ""
}
```

#### Go types and functions

```go
package spool

const (
	SchemaVersion = 1
	MaxEventBytes = 4096
)

type SpoolEvent struct {
	SchemaVersion int              `json:"schema_version"`
	EventID       string           `json:"event_id"`
	RepoID        string           `json:"repo_id"`
	RemoteURL     string           `json:"remote_url,omitempty"`
	Type          memory.EventType `json:"type"`
	Content       string           `json:"content"`
	Tags          []string         `json:"tags,omitempty"`
	Timestamp     string           `json:"timestamp"` // RFC3339 UTC
	MachineID     string           `json:"machine_id"`
	ContentHash   string           `json:"content_hash"`
	Supersedes    string           `json:"supersedes,omitempty"`
}

type SpoolEntry struct {
	Path  string
	Event SpoolEvent
}

type Status struct {
	Pending  int    `json:"pending"`
	Corrupt  int    `json:"corrupt"`
	Rejected int    `json:"rejected"`
	OldestID string `json:"oldest_id,omitempty"`
	NewestID string `json:"newest_id,omitempty"`
}

type Queue struct { /* dir string */ }

func NewQueue(dataDir string) *Queue
func FromMemoryEvent(ev memory.Event, remoteURL string) SpoolEvent
func (e SpoolEvent) ToMemoryEvent() (memory.Event, error)
func ValidateEvent(e SpoolEvent) error
func DecodeEventStrict(data []byte) (SpoolEvent, error) // enforces MaxEventBytes + DisallowUnknownFields
func (q *Queue) Enqueue(e SpoolEvent) (string, error) // atomic tmp + fsync + rename
func (q *Queue) List() ([]SpoolEntry, int, error) // returns (entries sorted by filename, corruptMoved, err)
func (q *Queue) Ack(eventIDs []string) error
func (q *Queue) Reject(eventID, reason string) error // moves to rejected/<id>.json + writes <id>.reason.txt
func (q *Queue) Status() (Status, error)
```

Validation rules (`ValidateEvent`):

- `SchemaVersion == 1`.
- `EventID` passes `uuidv7.Parse`.
- `RepoID` passes `projectid.IsValidRepoID` (including the reserved `"_global"` scope, which syncs identically through `/v1/events` and `/v1/projects/_global/state`).
- `Type` is one of `DECISION`, `WIP`, `NEXT`, `DEAD_END`.
- `Content` non-empty and ≤ `1024` UTF-8 bytes.
- `Tags` ≤ 8 and each matches `^[a-z0-9][a-z0-9._-]{0,31}$`.
- `Timestamp` parses as `time.RFC3339`.
- `MachineID` non-empty, ≤ 64 chars.
- `ContentHash` is 64 lowercase hex chars matching `memory.ComputeContentHash(Type, Content)`.
- `Supersedes` empty or valid UUIDv7.
- Re-encoded JSON length ≤ `4096` bytes (`spool event exceeds maximum size of 4096 bytes`).

### HTTP/REST sync client (`zarah/internal/syncclient/client.go`)

```go
package syncclient

type Options struct {
	ServerURL string
	Token     string
	Version   string
	Timeout   time.Duration // default 1500ms for hooks, 15s for explicit zarah sync
}

type EventResult struct {
	EventID string `json:"event_id"`
	Status  string `json:"status"` // "applied", "duplicate", or "rejected"
	Error   string `json:"error,omitempty"`
}

type PushResponse struct {
	Results   []EventResult     `json:"results"`
	Revisions map[string]uint64 `json:"revisions"`
}

type PullStateResult struct {
	NotModified   bool
	RepoID        string `json:"repo_id"`
	Revision      uint64 `json:"revision"`
	UpdatedAt     string `json:"updated_at"`
	TokenEstimate int    `json:"token_estimate"`
	StateMarkdown string `json:"state_markdown"`
	ETag          string
}

type PullEventsResponse struct {
	RepoID    string             `json:"repo_id"`
	Events    []spool.SpoolEvent `json:"events"`
	HasMore   bool               `json:"has_more"`
	NextSince string             `json:"next_since"`
}

type DrainStats struct {
	Applied    int `json:"applied"`
	Duplicates int `json:"duplicates"`
	Rejected   int `json:"rejected"`
	Pending    int `json:"pending"`
}

type RepoSyncState struct {
	LastEventID string `yaml:"last_event_id,omitempty"`
	StateETag   string `yaml:"state_etag,omitempty"`
}

type Client struct { /* ... */ }

func NewClient(opts Options) (*Client, error)
func (c *Client) PushBatch(ctx context.Context, events []spool.SpoolEvent) (PushResponse, error)
func (c *Client) PullState(ctx context.Context, repoID, etag string) (PullStateResult, error)
func (c *Client) PullEvents(ctx context.Context, repoID, sinceID string, limit int) (PullEventsResponse, error)
func (c *Client) PullHandoff(ctx context.Context, repoID string) (handoff.HandoffDoc, bool, error) // GET /v1/projects/{repoID}/handoff (false on 404)
func (c *Client) PushHandoff(ctx context.Context, doc handoff.HandoffDoc) error                      // PUT /v1/projects/{repoID}/handoff
func (c *Client) DrainSpool(ctx context.Context, q *spool.Queue) (DrainStats, error)
```

#### Server URL validation (`NewClient`)

- Requires `ServerURL` scheme `http` or `https` and a non-empty host (accepting loopback addresses, any VPN or LAN IP, or DNS hostnames).
- On invalid URL, missing host, or unsupported scheme, returns `invalid server_url "<raw>": must use http or https with non-empty host`.
- Sends headers `Authorization: Bearer <token>`, `Content-Type: application/json`, and `User-Agent: zarah/<version>`.

#### Batch drain semantics (`DrainSpool`)

1. Calls `q.List()` (already sorted oldest-first by UUIDv7).
2. Sends chunks of at most `50` events via `POST /v1/events` with body `{"events": [...]}`.
3. On HTTP `200 OK`:
   - Collects IDs with `status == "applied"` or `"duplicate"` and calls `q.Ack(ids)`.
   - For each result with `status == "rejected"`, calls `q.Reject(res.EventID, res.Error)`.
4. On HTTP `401 Unauthorized`, `5xx`, timeout, or transport error:
   - Stops draining immediately, keeps all un-ACKed events in `spool/`, and returns the wrapped error.

#### Remote state pull (`PullState`)

- Calls `GET /v1/projects/{repoID}/state` with optional `If-None-Match: <etag>`.
- On `304 Not Modified`: returns `PullStateResult{NotModified: true}, nil`.
- On `404 Not Found`: returns `PullStateResult{NotModified: true}, nil` (project not yet pushed to server).
- On `200 OK`: parses `StateMarkdown` via `memory.ParseState` to verify structural integrity before atomically writing `projects/<repo-id>/state.md`.

#### Remote event pull (`PullEvents`)

- Calls `GET /v1/projects/{repoID}/events?since=<uuidv7>&limit=<n>` (default limit `100`, max `500`).
- Loops while `has_more == true` using `since = next_since`.
- Applies each event via `memory.Store.AppendExactEvent` and `index.UpsertEvent`. Never enqueues pulled events into `spool/`.
- Persists per-repo `RepoSyncState{LastEventID, StateETag}` atomically in `<data-dir>/sync-state.yaml` (`map[string]RepoSyncState`) so both event pull cursors and `If-None-Match` state ETags survive across invocations.

#### Remote handoff sync (`PushHandoff` / `PullHandoff`)

- During `zarah sync` (when not `--push-only` or `--pull-only` restricted):
  - Calls `PullHandoff`; if remote exists, is unconsumed, unexpired, and `remote.CreatedAt > local.CreatedAt`, writes it atomically to `projects/<repo-id>/handoff.md`.
  - If local exists and `local.CreatedAt > remote.CreatedAt` (or remote returned `404`), calls `PushHandoff` (max body `4096` bytes).

### Wiring into Phase 1 commands

When `cfg.Sync.Enabled == true`:

- `zarah append`, `memory_append` (`mcp.Options.OnAppend`), `zarah bootstrap` (`bootstrap.Options.OnAppend`), and `zarah hook session-end` (`hooks.SyncHooks.OnAppend`) enqueue every **non-deduplicated** new event into `spool.Queue` immediately after local write.
- `zarah hook session-start` wires `SyncHooks.PullState` (bounded by `cfg.Sync.TimeoutMS`, default `1500ms`) and best-effort pulls `_global` state (when `include_global` is true) plus remote `handoff.md`.
- `zarah hook session-end` wires `SyncHooks.DrainSpool` (bounded by `cfg.Sync.TimeoutMS`, default `1500ms`), mapping `synced = stats.Applied + stats.Duplicates` and `pending = stats.Pending`, and best-effort pushes local `handoff.md`.
- Post-`014` hardening: `DrainSpool` validates returned `event_id` values against the outbound chunk and `uuidv7.Parse`; `PullAndApplyEvents`, `applyPulledState`, and `SyncHandoff` enforce cross-repo `repo_id` checks; `sync-state.yaml` updates are serialized with `syscall.Flock` on `sync-state.lock`; stalled `has_more` loops return an explicit error; `SyncHandoff` compares `CreatedAt` via UTC `time.Time` RFC3339 parsing.

### CLI commands

```text
zarah sync [--project <dir>] [--repo-id <id>] [--global] [--push-only] [--pull-only] [--json]
zarah spool status [--json]
```

- `zarah sync`: runs `DrainSpool` (unless `--pull-only`) then `PullEvents` + `PullState` (refreshing the index via `UpsertStateFile`) for the resolved repo (or `_global` when `--global` is passed; mutually exclusive with `--repo-id`) unless `--push-only`. Uses a `15s` request timeout. Exit code `3` on auth failure (`401`), `2` on invalid `server_url` or CLI flags, `1` on network/server failure, `0` on full success.
- `zarah spool status`: prints pending/corrupt/rejected counts and oldest/newest UUIDv7 (or JSON of `spool.Status`).

## Acceptance

- `zarah/internal/spool/spool_test.go`:
  - `TestEnqueueAndListUUIDv7Order`.
  - `TestDecodeEventStrictRejectsUnknownFieldsAndOversize` (rejects `transcript` field and payloads > 4,096 bytes).
  - `TestCorruptFileQuarantined`.
  - `TestAckAndReject`.
- `zarah/internal/syncclient/client_test.go` (using `httptest.Server`):
  - `TestNewClientValidatesServerURL` (accepts loopback, RFC 1918/VPN IPs, and DNS hostnames; rejects missing host and unsupported schemes like `ftp://`).
  - `TestDrainSpoolPartialAckAndDuplicateAndReject`.
  - `TestDrainSpoolRetainsQueueOn503TimeoutAnd401`.
  - `TestPullStateETag304AndValidatesMarkdown`.
  - `TestPullEventsDoesNotReEnqueueToSpool`.
  - `TestSyncClientHandoffPushPull` (verifies timestamp last-writer-wins sync and `404` handling).
- Human-runnable checkpoint:
  - With `sync.enabled: true` pointing at an unreachable port, run `zarah append --repo-id demo-000000000001 --type DECISION "Offline note"` and `zarah spool status --json` → verifies `"pending": 1`.
  - Run `zarah sync` against a local mock/test server → verifies `"pending": 0`.

## Out of scope

- Central sync daemon `zarah serve`, reconciler, and Git auto-commit worker (`012`).
- Embedded read-only Web console (`013`).
- User documentation and remote/VPN deployment guide (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 011.1 Implement strict `SpoolEvent` codec and validation — add `zarah/internal/spool/event.go` and validation tests rejecting unknown fields, bad hashes, and > 4,096-byte payloads; verify tests pass.
- [x] 011.2 Implement atomic offline spool queue — add `zarah/internal/spool/spool.go` (`Enqueue`, `List`, `Ack`, `Reject`, `Status`, corrupt quarantine) and `spool_test.go`; verify `go test -v ./zarah/internal/spool/...` passes.
- [x] 011.3 Implement HTTP/REST sync client — add `zarah/internal/syncclient/client.go` (`PushBatch`, `PullState`, `PullEvents`, `PullHandoff`, `PushHandoff`, `DrainSpool`, URL validation) and `httptest.Server` tests in `client_test.go`; verify tests pass.
- [x] 011.4 Wire spool enqueue and hook sync callbacks — connect `spool.Queue` to `zarah append`, `mcp.Options.OnAppend`, and `hooks.SyncHooks` when `sync.enabled` is true; verify echo-loop prevention in integration test.
- [x] 011.5 Add `zarah spool status` CLI command — register `spool status` (with `--json`) in `zarah/internal/cli/` with CLI tests; verify pending/corrupt/rejected reporting.
- [x] 011.6 Add `zarah sync` CLI command — register `sync` (with `--project`, `--repo-id`, `--push-only`, `--pull-only`, `--json`) in `zarah/internal/cli/` with CLI tests; verify offline append → status → sync checkpoint passes.
