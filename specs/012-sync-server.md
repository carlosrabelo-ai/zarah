# 012 — Sync server

- Status: `done`
- Depends on: `002, 004, 005, 009, 010, 011`

## Goal

Provide the central HTTP/REST sync daemon (`zarah serve`) with constant-time SHA-256 Bearer authentication, concurrent per-repo event reconciliation (including `RETRACT` and per-event expiration), `/v1/*` API endpoints, and debounced Git auto-commits.

## Invariants

From [000-constitution.md](000-constitution.md):

- Safe default listen address is `127.0.0.1:7842`; explicit `--listen <host:port>` supports loopback, wildcard, VPN, LAN IPv4/IPv6, and valid DNS hostnames.
- `zarah serve` refuses startup unless the Bearer token is ≥ `MinServerTokenBytes` (`32` bytes).
- Authentication compares SHA-256 digests using `crypto/subtle.ConstantTimeCompare` on every endpoint except `GET /v1/health`.
- Request bodies are strictly bounded (`MaxPushBodyBytes = 262144`, `MaxHandoffBodyBytes = 4096`, `maxSearchBodyBytes = 65536`) and reject unknown fields or trailing JSON tokens.
- Per-repo mutex + `flock` serialize reconciliation; `Reduce` guarantees deterministic convergence across concurrent multi-machine pushes.
- `MountHandler(pattern, h)` allows mounting the optional embedded Web console (`013`) at `/zarah/`.

## Behavior

### Git repository wrapper (`zarah/internal/gitrepo/gitrepo.go`)

- `EnsureRepo(dir string) (*Repo, error)`: initializes a Git repository when missing and atomically writes `.gitignore` (ignoring transient index/spool artifacts).
- `NewCommitWorker(repo *Repo, debounce time.Duration, stderr io.Writer) *CommitWorker`: batches dirty notifications using `debounce` (default `30s`), flushes on graceful shutdown, and retains dirty state on commit failure.

### Listen address validation (`zarah/internal/server/listen.go`)

- `ValidateListenAddr(listen string) (string, error)`: rejects empty strings, whitespace, missing/out-of-range ports (`1..65535`), and invalid hostnames; accepts empty host, IPv4, IPv6, and valid DNS labels.

### Concurrent reconciler (`zarah/internal/server/reconciler.go`)

- Serializes mutations per `repo_id`, applies valid `SpoolEvent` records (including `RETRACT` tombstones and `ExpiresAt`), enforces deduplication and out-of-order convergence, updates `index.db`, and notifies `CommitWorker`.

### HTTP/REST API (`server.go`, `handlers.go`)

- `GET /v1/health`: unauthenticated liveness check returning JSON `{status, version}`.
- `GET /v1/status`: authenticated counts (`projects`, `indexed_events`).
- `POST /v1/events`: authenticated batch push (≤ `50` events, ≤ `256 KiB` body, strict JSON), returning per-event `results` and updated `revisions`.
- `GET /v1/projects/{repoID}/state`: authenticated `state.md` fetch with `ETag` / `If-None-Match` (`304 Not Modified`) and `404` when absent.
- `GET /v1/projects/{repoID}/events`: authenticated paginated log pull (`since`, `limit` default `100` max `500`).
- `GET /v1/projects/{repoID}/handoff` and `PUT /v1/projects/{repoID}/handoff`: authenticated handoff sync with RFC 3339 validation and LWW semantics.
- `POST /v1/search`: authenticated FTS5 search endpoint (≤ `64 KiB` body, rejecting trailing JSON and oversized bodies with `413`).

### CLI (`zarah/internal/cli/cmd_serve.go`)

- `zarah serve [--listen <host:port>] [--data-dir <path>] [--token-env <VAR>] [--commit-interval <sec>] [--no-git] [--web]`.
- Reads bearer token from `--token-env` (default `ZARAH_SERVER_TOKEN`) or config; handles SIGINT/SIGTERM with graceful HTTP shutdown and Git commit flush.

## Acceptance

- `zarah/internal/gitrepo/gitrepo_test.go`: `TestEnsureRepoInitializesAndWritesGitignore`, `TestCommitWorkerDebouncesAndFlushesOnShutdown`, `TestCommitWorkerRetainsDirtyOnFailure`, `TestEnsureGitignoreAtomic`.
- `zarah/internal/server/listen_test.go`: `TestValidateListenAddr`.
- `zarah/internal/server/reconciler_test.go`: `TestReconcilerOutOfOrderConvergenceAndDedup`, `TestReconcilerTargetsSingleRepo`, `TestReconcilerAppliesRetractAndExpiration`.
- `zarah/internal/server/server_test.go`: `TestAuthMiddlewareConstantTime`, `TestRequireAuthConstantTimeDigest`, `TestPostEventsRejectsOversizeAndUnknownFields`, `TestGetStateETagAnd304And404`, `TestGetEventsPaginationWithSince`, `TestHandoffPutGetLastWriterWins`, `TestPutHandoffRFC3339ValidationAndLWW`, `TestPostSearchEndpoint`, `TestPostSearch413AndTrailingJSON`, `TestConcurrentThreeMachineConvergence`.
- `zarah/internal/cli/cmd_serve_test.go`: `TestServeCommandValidation`.
- Checkpoint: start `zarah serve` against a temp dir with a 32+ byte token and verify `GET /v1/health` returns `200` while unauthenticated `GET /v1/status` returns `401`.

## Out of scope

- Embedded read-only Web console and `zarah ui` (`013`).
- `zarah init` and `zarah doctor` remote probes (`014`).

## Tasks

- [x] 012.1 Implement Git repo wrapper and debounced commit worker — add `zarah/internal/gitrepo/gitrepo.go` and `gitrepo_test.go`.
- [x] 012.2 Implement listen address validator — add `zarah/internal/server/listen.go` and `listen_test.go`.
- [x] 012.3 Implement per-repo reconciler — add `zarah/internal/server/reconciler.go` and `reconciler_test.go` supporting `RETRACT` and `ExpiresAt`.
- [x] 012.4 Implement authenticated `/v1/*` server handlers — add `server.go`, `handlers.go`, and `server_test.go` with constant-time SHA-256 auth and `MountHandler`.
- [x] 012.5 Wire `zarah serve` CLI command — add `zarah/internal/cli/cmd_serve.go` and `cmd_serve_test.go`.
