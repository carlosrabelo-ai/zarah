# 012 — Sync server

- Status: `done`
- Depends on: `004, 005, 010, 011`

## Goal

Implement the central HTTP/REST synchronization daemon (`zarah serve`) with Bearer authentication, serialized concurrent multi-machine reconciliation, SQLite FTS5 indexing, and debounced periodic Git auto-commits, usable locally or over any VPN/network.

## Invariants

From [000-constitution.md](000-constitution.md):

- Defaults to binding on `127.0.0.1:7842` (safe local default); operators explicitly pass `--listen <host:port>` (or configure `server.listen`) to serve on any VPN, LAN, or wildcard interface.
- Every `/v1/*` endpoint except `GET /v1/health` requires `Authorization: Bearer <token>` checked in constant time (`subtle.ConstantTimeCompare`). Server refuses startup if token length is `< 32` bytes.
- Only distilled `SpoolEvent` records (`≤ 4096` bytes each, `DisallowUnknownFields`) and `state.md` are accepted or served.
- Concurrent writes from multiple machines for the same `repo_id` are serialized via a per-repo in-process mutex plus advisory `syscall.Flock` on `projects/<repo-id>/.lock`.
- Out-of-order older `event_id` arrivals trigger a deterministic full `memory.Reduce()` over the repository's logs, guaranteeing identical converged `state.md` across arbitrary offline delays.
- Git auto-commits stage exclusively `projects/` (never `index.db*`, `spool/`, `*.lock`, `local-repos.yaml`, or `sync-state.yaml`) without invoking a shell interpreter.
- Graceful shutdown on `SIGINT`/`SIGTERM` stops HTTP acceptance, flushes pending dirty Git commits, and closes SQLite cleanly.
- Post-`014` packaging & hardening: packaged separately as `dist/zarah-server_<version>_<arch>.deb` with a hardened systemd unit (`zarah.service`) and safe `127.0.0.1:7842` default in `/etc/zarah/server.env`; `http.Server` sets `ReadHeaderTimeout: 10s`, `ReadTimeout: 30s`, `WriteTimeout: 30s`, `IdleTimeout: 60s`, and `MaxHeaderBytes: 1 MiB`; `requireAuth` compares SHA-256 digests in constant time; `countProjects` ignores empty `.lock`-only directories; `PUT /v1/projects/{repoID}/handoff` enforces RFC3339 validation, field/secret limits, and UTC LWW comparison; `POST /v1/search` returns `413` over 64 KiB and `400` on trailing JSON; reconciler refreshes only the modified `repoID` via `UpsertEvent` + `UpsertStateFile`; `CommitWorker.Flush` retains dirty state on failure for retry; `ensureGitignore` writes atomically.

## Behavior

### Git repository worker (`zarah/internal/gitrepo/gitrepo.go`)

```go
package gitrepo

type Repo struct { /* dir string */ }

func EnsureRepo(dir string) (*Repo, error)
func (r *Repo) CommitProjects(ctx context.Context, message string) (committed bool, err error)

type CommitWorker struct { /* ... */ }

func NewCommitWorker(repo *Repo, debounce time.Duration, stderr io.Writer) *CommitWorker
func (w *CommitWorker) Start(ctx context.Context)
func (w *CommitWorker) MarkDirty(repoID string, appliedCount int)
func (w *CommitWorker) LastCommitAt() time.Time
func (w *CommitWorker) Flush(ctx context.Context) error
func (w *CommitWorker) Shutdown(ctx context.Context) error
```

- `EnsureRepo(dir)`:
  - Creates `dir` if missing.
  - If `<dir>/.git` does not exist, executes `git -C <dir> init` (with `GIT_TERMINAL_PROMPT=0`).
  - Sets local `user.name = zarah` and `user.email = zarah@localhost` only if not already configured.
  - Ensures `<dir>/.gitignore` contains `index.db`, `index.db-wal`, `index.db-shm`, `spool/`, `*.lock`, `local-repos.yaml`, `sync-state.yaml`.
- `CommitProjects`:
  - Runs `git -C <dir> add -A -- projects`.
  - Checks `git -C <dir> status --porcelain -- projects`; if empty, returns `false, nil`.
  - Commits with `git -C <dir> commit -m <message>` and returns `true, nil`.
- `CommitWorker`:
  - Uses a debounce timer (`debounce`, default `30s`) reset/armed whenever `MarkDirty` is called while clean.
  - Aggregates `totalEvents` and distinct `repoID`s since the previous commit.
  - Formats commit message: `zarah: sync <N> event(s) across <M> project(s)`.
  - On `Shutdown(ctx)`, synchronously runs `Flush(ctx)` if dirty before returning.

### Listen address validation (`zarah/internal/server/listen.go`)

```go
package server

func ValidateListenAddr(listen string) (string, error)
```

Rules:

1. Parse `listen` with `net.SplitHostPort`.
2. Validate the port is a base-10 integer in `1..65535`.
3. Host may be empty (`:7842`), wildcard (`0.0.0.0`, `::`), any valid IPv4/IPv6 address (loopback, VPN, or LAN), or a valid non-empty DNS hostname.
4. On any syntax error or out-of-range port, return exact error:
   `zarah serve: invalid listen address "<listen>"`

### HTTP/REST API (`zarah/internal/server/server.go`)

```go
package server

type Options struct {
	Listen       string // default "127.0.0.1:7842"
	Token        string
	Version      string
	DataDir      string
	Store        *memory.Store
	Index        *index.Index
	CommitWorker *gitrepo.CommitWorker // nil when --no-git
	AutoCommit   bool
	Stderr       io.Writer
	Now          func() time.Time
}

type Server struct { /* ... */ }

func NewServer(opts Options) (*Server, error)
func (s *Server) MountHandler(pattern string, h http.Handler) // used by 013 (/web/)
func (s *Server) Handler() http.Handler
func (s *Server) ListenAndServe(ctx context.Context) error
```

Startup token check: if `len(opts.Token) < 32`, return `zarah serve: bearer token must be at least 32 bytes`.

#### Authentication middleware

All `/v1/*` routes except `GET /v1/health` inspect header `Authorization`:

- Must start with `"Bearer "` and match `opts.Token` via `subtle.ConstantTimeCompare`.
- On missing or invalid token, respond `401 Unauthorized` with JSON `{"error":"unauthorized"}` and `Content-Type: application/json`.

#### Endpoints

| Method & Path | Auth | Request / Query | Response (`200 OK`) |
| --- | --- | --- | --- |
| `GET /v1/health` | none | — | `{"status":"ok","version":"<version>"}` |
| `GET /v1/status` | Bearer | — | `{"projects":int,"indexed_events":int,"git_auto_commit":bool,"last_commit_at":"<RFC3339 or empty>"}` |
| `POST /v1/events` | Bearer | Max body `262144` bytes (256 KiB); `{"events":[SpoolEvent,...]}` (max `50` items) | `{"results":[{"event_id","status","error"}],"revisions":{"<repo-id>":uint64}}` |
| `GET /v1/projects/{repoID}/state` | Bearer | Optional `If-None-Match` header | `ETag: "rev-<N>-<sha256-16>"`; JSON `{"repo_id","revision","updated_at","token_estimate","state_markdown"}`, or `304 Not Modified`, or `404 Not Found` |
| `GET /v1/projects/{repoID}/events` | Bearer | `?since=<uuidv7>&limit=<1..500>` (default `100`) | `{"repo_id","events":[SpoolEvent],"has_more":bool,"next_since":"<uuidv7 or empty>"}` |
| `GET /v1/projects/{repoID}/handoff` | Bearer | — | `HandoffDoc` JSON (with `markdown`), or `404 Not Found` |
| `PUT /v1/projects/{repoID}/handoff` | Bearer | Max body `4096` bytes; `HandoffDoc` JSON (`≤ 400` tokens) | Writes atomically if incoming `created_at >= existing.created_at` (LWW) and notifies `CommitWorker.MarkDirty`; returns `{"updated":bool,"created_at":"<RFC3339>"}` |
| `POST /v1/search` | Bearer | `{"query","repo_id"?,"types"?,"limit"?}` | `{"total":int,"hits":[SearchHit]}` |

- Invalid `repoID` path parameter (fails `projectid.IsValidRepoID`) returns `400 Bad Request` with `{"error":"invalid repo_id"}`. The reserved `"_global"` scope is accepted by all `/v1/*` routes with zero special-casing.
- On `GET /v1/projects/{repoID}/events`: invalid `since` UUIDv7 returns `400 Bad Request` with `{"error":"invalid since cursor"}`; invalid or non-positive `limit` returns `400 Bad Request` with `{"error":"invalid limit"}`; `limit > 500` is clamped to `500`; unknown/empty `repoID` returns `200 OK` with `{"repo_id":"<id>","events":[],"has_more":false,"next_since":""}`.
- Oversize `POST /v1/events` body returns `413 Payload Too Large` with `{"error":"request body exceeds 262144 bytes"}`.
- Batch exceeding 50 events returns `400 Bad Request` with `{"error":"batch exceeds maximum of 50 events"}`.
- Unknown JSON fields inside `POST /v1/events` return `400 Bad Request` (strict privacy enforcement).

### Concurrent multi-machine reconciler (`zarah/internal/server/reconciler.go`)

Maintains `repoLocks map[string]*sync.Mutex` guarded by a map mutex. When a batch spans multiple repositories, processes **one `repo_id` at a time** in ascending alphabetical `repo_id` order (releasing locks between repositories to eliminate deadlock risk) while preserving per-event results in the response. For each `repo_id`:

1. Validate each `SpoolEvent` via `spool.ValidateEvent`. Invalid entries produce `{event_id, status: "rejected", error: "<reason>"}` without blocking valid entries in the same batch.
2. Acquire the per-`repo_id` mutex, then `store.WithLock(repoID, ...)`.
3. Track `highestExistingID` for `repoID` from existing logs/state.
4. For each valid event sorted by `(event_id, machine_id)`:
   - Check `index.HasEvent(ctx, ev.EventID)`. If `true`, record `status: "duplicate"`.
   - Convert via `ev.ToMemoryEvent()`.
   - Append event to `projects/<repo-id>/log/YYYY-MM-DD.md` (event's UTC date).
   - If `ev.EventID < highestExistingID` (late out-of-order offline event), mark `needsFullReduce = true`.
   - Otherwise update `highestExistingID = ev.EventID`.
   - Record `status: "applied"`.
5. If `appliedCount > 0`:
   - If `needsFullReduce`: load all events via `store.LoadAllEvents(repoID)`, compute `doc = memory.Reduce(repoID, remoteURL, allEvents, now, cfg, dedupThreshold)`, preserve `doc.Frontmatter.Revision = prevRev + 1`, and call `store.WriteStateAtomic(doc)`.
   - Else: fold the newly applied events in order through `AppendExactEvent`/dedup + `Compact`, increment revision, and write `state.md` atomically.
   - Upsert every applied event into SQLite FTS5 (`index.UpsertEvent`) and refresh state index entry.
   - If `CommitWorker != nil`, call `CommitWorker.MarkDirty(repoID, appliedCount)`.
6. Return per-event results and the updated `revisions[repoID]`.

### CLI command (`zarah serve`)

```text
zarah serve [--listen <host:port>] [--data-dir <dir>] [--token-env <VAR>] [--commit-interval <sec>] [--no-git]
```

- `--listen <host:port>`: Bind address (default `127.0.0.1:7842`; falls back to `config.Server.Listen`). Set to any VPN, LAN, or wildcard IP to accept remote clients.
- `--token-env <VAR>`: Environment variable holding the Bearer token (default `ZARAH_SERVER_TOKEN`; falls back to `config.Server.Token`).
- Exit codes:
  - `0` on clean `SIGINT`/`SIGTERM` shutdown.
  - `2` on invalid flags, invalid `--listen` address, missing/short (< 32 bytes) token, or invalid config.
  - `1` on listener, Git, or SQLite initialization failure.

## Acceptance

- `zarah/internal/gitrepo/gitrepo_test.go`:
  - `TestEnsureRepoInitializesAndWritesGitignore`.
  - `TestCommitWorkerDebouncesAndFlushesOnShutdown` (verifies `index.db` and `spool/` are never committed).
- `zarah/internal/server/listen_test.go`:
  - `TestValidateListenAddr` (accepts `127.0.0.1:7842`, `10.8.0.1:7842`, `192.168.1.10:7842`, `[::1]:7842`, `0.0.0.0:7842`, `:7842`; rejects missing port, port `0`/`70000`, and malformed host strings).
- `zarah/internal/server/server_test.go`:
  - `TestAuthMiddlewareConstantTime` (`401` missing/wrong token, `200` health without auth, `200` status with valid token).
  - `TestPostEventsRejectsOversizeAndUnknownFields`.
  - `TestGetStateETagAnd304And404`.
  - `TestGetEventsPaginationWithSince` (includes `400` on invalid `since`/`limit` and `200` empty list on unknown `repoID`).
  - `TestConcurrentThreeMachineConvergence` (spawns 3 goroutines simulating offline machines pushing overlapping duplicate and out-of-order UUIDv7 events concurrently; verifies zero corruption, exact `applied`/`duplicate` counts, identical converged `state.md` matching `memory.Reduce()`, FTS5 search consistency, and clean Git commit containing only `projects/`).
  - `TestPostSearchEndpoint`.
  - `TestHandoffPutGetLastWriterWins` (verifies `4096`-byte body cap, `404` when absent, LWW timestamp check, and Git commit inclusion).
- Human-runnable checkpoint:
  - `make build && ./target/debug/zarah serve --listen bad-addr` exits `2` with `zarah serve: invalid listen address "bad-addr"`.
  - Start `./target/debug/zarah serve --listen 127.0.0.1:17842 --data-dir "$(mktemp -d)"` with a 32+ byte `ZARAH_SERVER_TOKEN`, push via `zarah sync`, verify `GET /v1/health` and `git log --stat` show only `projects/` committed.

## Out of scope

- TLS termination (handled by a reverse proxy or encrypted VPN tunnel; documented in `014`).
- Optional embedded read-only Web console (`--web`, `013`).
- Full bilingual README and deployment guides (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 012.1 Implement Git repo wrapper and debounced commit worker — add `zarah/internal/gitrepo/gitrepo.go` and `gitrepo_test.go` ensuring only `projects/` is committed and shutdown flushes dirty changes; verify tests pass.
- [x] 012.2 Implement concurrent multi-machine reconciler — add `zarah/internal/server/reconciler.go` with per-repo mutex, `flock`, alphabetical lock order, idempotency lookup, and out-of-order `memory.Reduce()` convergence; verify unit tests pass.
- [x] 012.3 Implement auth middleware, listen validation, and core HTTP endpoints — add `zarah/internal/server/listen.go`, `listen_test.go`, and `server.go` covering Bearer auth, `/v1/health`, `/v1/status`, `/v1/events`, and `/v1/projects/{repoID}/state` (`ETag`/`304`/`404`) with tests; verify tests pass.
- [x] 012.4 Implement pagination, handoff, search endpoints, and convergence test — add `/v1/projects/{repoID}/events`, `GET`/`PUT /v1/projects/{repoID}/handoff`, `/v1/search`, `TestHandoffPutGetLastWriterWins`, and `TestConcurrentThreeMachineConvergence` in `server_test.go`; verify `go test -v ./zarah/internal/server/...` passes.
- [x] 012.5 Wire `zarah serve` CLI command and graceful shutdown — register `serve` flags and `SIGINT`/`SIGTERM` handling in `zarah/internal/cli/` with CLI validation test; verify end-to-end sync checkpoint passes.
