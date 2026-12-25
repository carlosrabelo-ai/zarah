# 000 — Constitution

- Status: `done`
- Depends on: none

## Goal

Lock the architectural rules, Go conventions, workspace layout, data contracts, zero-LLM and privacy invariants, CLI vocabulary, build/packaging contract, and verification standards so implementations do not drift across specifications.

## Language

Code, comments, commit messages, specifications, and English documentation are English. Files named `*-PT.md` are Brazilian Portuguese.

## Architecture & language rationale

### Why Go 1.24+

zarah is compiled as a single static Linux binary in **Go 1.24+** for the following operational reasons:

- **Static deployment with zero runtime dependencies**: `CGO_ENABLED=0` produces a self-contained binary with no glibc version pinning across heterogeneous Linux workstations and servers.
- **Fast cross-compilation**: Cross-building `linux/amd64` and `linux/arm64` requires only `GOOS=linux GOARCH=<arch>` without a cross-linker toolchain.
- **Low cold-start latency**: Fast startup supports synchronous coding-agent lifecycle hooks (`session-start`, `session-end`) and on-demand MCP `stdio` launches.
- **Pure-Go SQLite FTS5**: `modernc.org/sqlite` provides SQLite 3 with FTS5 in pure Go, preserving `CGO_ENABLED=0` builds without C toolchains.
- **Standard library coverage**: `net/http`, `encoding/json`, `crypto/sha256`, `crypto/hmac`, `crypto/subtle`, `syscall.Flock`, and goroutines/channels cover the MCP server, HTTP sync client/server, Web console, and concurrent reconciler.

### End-to-end data flow

```text
Coding Agent (Antigravity / Claude Code / Codex CLI / Gemini CLI / Cursor / Command Code)
   │
   ├── stdio (JSON-RPC 2.0) ──► zarah mcp
   │                              │
   └── stdin/stdout (hooks) ──► zarah hook <session-start|session-end>
                                  │
                                  ▼
                   ┌──────────────────────────────┐
                   │ Local Store & Privacy Gate   │
                   │  • projects/<repo-id>/       │
                   │      state.md (≤1500 tokens) │
                   │      handoff.md (≤400 tok.)  │
                   │      log/YYYY-MM-DD.md       │
                   │      .lock (flock)           │
                   │  • index.db (SQLite FTS5)    │◄── derived, disposable
                   │  • spool/<uuidv7>.json       │◄── offline sync queue
                   └──────────────┬───────────────┘
                                  │
                                  │ HTTPS/HTTP (localhost or VPN)
                                  │ Authorization: Bearer <token>
                                  │ Only distilled SpoolEvent, handoff.md & state.md
                                  ▼
                   ┌──────────────────────────────┐
                   │ zarah serve (Bearer auth)    │
                   │  • Per-repo mutex + flock    │
                   │  • Deterministic Reduce()    │
                   │  • Optional --web (/zarah/)  │
                   └──────────────┬───────────────┘
                                  │
                                  ▼
                   Central Markdown Store + Git Auto-Commit + SQLite FTS5
```

### Core architectural principles

1. **File-first source of truth**: Markdown files under `projects/<repo-id>/` (`state.md`, optional `handoff.md`, and append-only `log/YYYY-MM-DD.md`), versioned in Git on the sync server, are the sole authoritative store. SQLite (`index.db`) is strictly a derived, disposable search and idempotency cache rebuildable at any time via `zarah reindex --full`.
2. **Zero-LLM deterministic pipeline**: Capture, canonicalization, SHA-256/Jaccard deduplication, TTL expiration, per-event expiration, `RETRACT` tombstones, FIFO compaction, token estimation, query sanitization, BM25 ranking with deterministic recency decay, event history traversal, and multi-machine conflict resolution are 100% deterministic and local. No external LLM or remote embedding API is ever called.
3. **Path-agnostic project identity**: Memory is keyed by a normalized hash of the repository's Git `origin` remote URL (with OpenSSH host alias resolution via `ssh -G` and a deterministic fallback chain), never by absolute filesystem paths.
4. **Strict privacy boundary**: Raw session transcripts, `transcript_path` files, prompt histories, tool outputs, shell histories, credentials, and arbitrary repository files never leave the local machine and are never persisted by zarah. Only structured, bounded distilled events (`SpoolEvent`, max 4,096 bytes JSON), `handoff.md` (max 400 tokens), and `state.md` cross the network.

## Workspace

Module root is the repository root (`go.mod` at root). All Go source lives inside `zarah/` with zero `.go` files at the repository root.

| Directory / File | Role |
| --- | --- |
| `go.mod` | Go module definition (`module github.com/carlosrabelo/zarah`, `go 1.24`) |
| `go.sum` | Go dependency checksums |
| `.skeleton.yaml` | Skeleton capability toggles (`install: true`, `package: true`, `install_system: true`, `windows: false`) |
| `Makefile` | Single root build orchestrator and contributor entry point |
| `.make/` | Executable bash scripts (`build.sh`, `build-linux.sh`, `test.sh`, `check-coverage.sh`, `clean.sh`, `install.sh`, `uninstall.sh`, `package.sh`, `install-system.sh`, `uninstall-system.sh`, `deploy.sh`) |
| `.github/workflows/ci.yml` | GitHub Actions CI workflow (formatting, `make quality`, race detector, core ≥ 80% coverage, release build, and `.deb` checks) |
| `.gitignore` | Canonical bannered ignore file (`SECRETS`, `GO`, `EDITORS`, `OS`), no AI/agent ignores |
| `target/` | Compiled output (`target/debug/zarah`, `target/release/zarah`), git-ignored |
| `dist/` | Debian packages (`dist/zarah_<version>_<arch>.deb`, `dist/zarah-server_<version>_<arch>.deb`), git-ignored |
| `zarah/cmd/zarah/main.go` | CLI entry point (`package main`, ≤ 50 lines, delegates to `internal/cli`) |
| `zarah/internal/atomicfile/` | Leaf stdlib-only atomic file writer (`Write`, `WritePreservingMode`, `SyncDir`) |
| `zarah/internal/config/` | YAML configuration loader (`KnownFields(true)`), defaults, validation, and `ZARAH_*` env overrides |
| `zarah/internal/uuidv7/` | RFC 9562 UUIDv7 generator (monotonic per ms), parser, and comparator |
| `zarah/internal/projectid/` | Git remote URL normalization, OpenSSH alias resolution (`ssh -G`), and fallback `RepoID` resolution |
| `zarah/internal/memory/` | `state.md` & `log/YYYY-MM-DD.md` codec, `RETRACT` tombstones, per-event expiration, dedup, compaction, `Reduce`, `EventHistory`, locking, and store I/O |
| `zarah/internal/index/` | Derived pure-Go SQLite FTS5 index (`modernc.org/sqlite`), rebuild, incremental sync, recency decay, and tag/time filters |
| `zarah/internal/mcp/` | Newline-delimited JSON-RPC 2.0 MCP server over `stdio` (`memory_get_state`, `memory_append`, `memory_search`, `memory_forget`) |
| `zarah/internal/hooks/` | `session-start` and `session-end` handlers with strict privacy filtering and agent-specific output formats |
| `zarah/internal/plugins/` | Agent plugin bundles and non-destructive installers for Antigravity, Claude Code, Gemini CLI, Codex CLI, Cursor, and Command Code |
| `zarah/internal/bootstrap/` | Zero-LLM deterministic repository seeding from manifests, README, and Git log with secret redaction |
| `zarah/internal/handoff/` | Single-slot cross-agent handoff (`handoff.md`), `memory_handoff` MCP tool, and hook callbacks |
| `zarah/internal/spool/` | Offline `spool/<uuidv7>.json` queue with strict schema, `RETRACT`/`expires_at`, and corrupt quarantine |
| `zarah/internal/syncclient/` | HTTP/REST sync client, batch push/ack, ETag state pull, event pull, handoff LWW sync, and locked `sync-state.yaml` |
| `zarah/internal/gitrepo/` | Safe `git` CLI wrapper and debounced auto-commit background worker |
| `zarah/internal/server/` | `zarah serve` HTTP daemon, constant-time SHA-256 Bearer auth, per-repo reconciler, and `/v1/*` REST API |
| `zarah/internal/web/` | Embedded read-only Web console mounted at `/zarah/` (`embed.FS`, `html/template`, `static/style.css`, CSP `script-src 'none'`) |
| `zarah/internal/cli/` | Subcommand dispatch, flag parsing, exit codes, diagnostics, project admin, workstation init, UI launcher, and help output |
| `specs/` | Architectural specifications governing the project (`000`..`015`) |
| `LICENSE` | MIT License (required from `001`) |
| `README.md` | English overview (bootstrap stub in `001`; full depth in `015`) |
| `README-PT.md` | Brazilian Portuguese overview (bootstrap stub in `001`; full depth in `015`) |
| `docs/` | Public bilingual technical guides (`user-guide`, `architecture`, `mcp-and-hooks` + `*-PT.md` in `015`) |

## Target environment & Go standards

- **Toolchain**: Go `1.24+`, Linux target (`CGO_ENABLED=0` for `make build-linux` release builds; `windows: false`, so no Windows target or `build-windows` script is defined).
- **External dependencies (strict allowlist)**:
  1. `gopkg.in/yaml.v3` (`v3.0.1`) — deterministic YAML encoding/decoding for `config.yaml`, `local-repos.yaml`, `sync-state.yaml`, `state.md`, and `handoff.md` frontmatter.
  2. `modernc.org/sqlite` (`v1.34.5`) — pure-Go SQLite 3 with FTS5 enabled, compatible with `CGO_ENABLED=0`.
  3. Go standard library for everything else (`net/http`, `encoding/json`, `crypto/sha256`, `crypto/hmac`, `crypto/rand`, `crypto/subtle`, `syscall.Flock`, `flag`, `os/exec`, `database/sql`, `embed`, `html/template`).
- **Import hierarchy**: `zarah/cmd/zarah` → `zarah/internal/cli` → feature packages (`mcp`, `hooks`, `plugins`, `bootstrap`, `handoff`, `server`, `syncclient`, `web`) → core packages (`memory`, `index`, `spool`, `gitrepo`) → leaf packages (`atomicfile`, `config`, `uuidv7`, `projectid`). Cycles are forbidden. Leaf packages never import higher layers.
- **File & code conventions**:
  - `zarah/cmd/zarah/main.go` is strictly ≤ 50 lines (version var + `cli.Run` + `os.Exit` only).
  - Internal source files target ≤ 200 lines where practical (split by domain concern).
  - No generic filenames (`utils.go`, `helpers.go`, `common.go`).
  - Wrap returned errors with `fmt.Errorf("...: %w", err)` so `errors.Is` / `errors.As` work across layers.
  - Never call `panic` in `internal/` packages.
  - Tests live next to source as `*_test.go` using table-driven subtests (`t.Run`).
- **Build, packaging, ignore, and README contracts**:
  - **`.skeleton.yaml`**: Sets `install: true`, `package: true`, `install_system: true`, `windows: false`.
  - **Makefile**: Line 1 is `MAKEFLAGS += --no-print-directory`; line 3 is `.DEFAULT_GOAL := help`; single alphabetical `.PHONY` line (`build build-linux clean deploy fmt help install install-system lint package quality test uninstall uninstall-system`); `grep+awk` self-documenting `help` target; `build` produces debug binary at `target/debug/zarah`; `build-linux` produces static release binary at `target/release/zarah`; `quality` depends on `fmt lint test`; `clean` runs `go clean` and removes `target/` and `dist/`; `install`/`uninstall` target `~/.local/bin` (or `$PREFIX/bin`) using `target/release/zarah` with no build dependency; `install-system`/`uninstall-system` copy/remove `target/release/zarah` in `/usr/local/bin` (`sudo` only if needed; no `dpkg`, no `SYSTEM=1`); `deploy` orchestrates remote `zarah-server` `.deb` deployment via `.make/deploy.sh`; zero target aliases (no `deb`, `format`, `tests`, or `all`).
  - **Debian packaging**: `package` builds both `dist/zarah_<version>_<arch>.deb` (workstation CLI) and `dist/zarah-server_<version>_<arch>.deb` (self-contained systemd daemon with `/etc/zarah/server.env`) from `target/release/zarah` with binary staged at `/usr/bin/zarah`; `.deb` install/remove is manual via `sudo dpkg -i` / `sudo dpkg -r`.
  - **`.gitignore`**: Uses 76-character `====` banners in exact order `SECRETS`, `GO`, `EDITORS`, `OS`. Ignores `/target/`, `/dist/`, and `/zarah` with `!/zarah/` (never bare `zarah`), so `git check-ignore -v zarah/cmd/zarah/main.go` prints nothing. Never ignores AI/agent tooling directories.
  - **README**: Bootstrap stub (`README.md` + `README-PT.md` + `LICENSE`) ships in `001`. Full bilingual documentation with identical heading order and `docs/` guides ship in `015`.

## Data representation, limits & invariants

### Hard limits and defaults

| Constant / Limit | Value | Notes |
| --- | --- | --- |
| `SchemaVersion` | `1` | Used in `state.md`, `handoff.md`, `SpoolEvent`, and `schema_meta` |
| `DefaultTokenBudget` | `1500` | Hard ceiling for rendered project `state.md` |
| `GlobalRepoID` | `"_global"` | Reserved cross-project developer profile scope ID |
| `DefaultGlobalTokenBudget` | `500` | Hard ceiling for rendered `projects/_global/state.md` (`2000` bytes max) |
| `MaxHandoffTokens` | `400` | Hard ceiling for rendered `projects/<repo-id>/handoff.md` (`1600` bytes max; default TTL `72h`) |
| `DefaultBootstrapCommits` | `10` (max `50`) | Default recent non-merge commits scanned by `zarah bootstrap` |
| Token estimator | `(len(utf8_bytes) + 3) / 4` | Deterministic ceil(bytes / 4); `1500` tokens = `6000` bytes max |
| `MaxEventContentBytes` | `1024` | Max UTF-8 byte length of a single event's `content` |
| `MaxSpoolEventBytes` | `4096` | Max serialized JSON byte length of one `SpoolEvent` |
| `MaxTagsPerEvent` | `8` | Each tag must match `^[a-z0-9][a-z0-9._-]{0,31}$` |
| `DefaultDedupThreshold` | `0.85` | Minimum Jaccard similarity on normalized token sets |
| `MaxWIPItems` / `DefaultWIPTTLDays` | `10` / `14` days | FIFO eviction and TTL expiration for `WIP` |
| `MaxNextItems` | `10` | FIFO cap for `NEXT` (no time TTL) |
| `MaxDeadEndItems` / `DefaultDeadEndTTLDays` | `15` / `90` days | FIFO eviction and TTL expiration for `DEAD_END` (`[FAILED]`) |
| `MaxDecisionItems` | `25` | FIFO cap for `DECISION`; last priority under token-ceiling eviction |
| `DefaultListenAddr` | `127.0.0.1:7842` | Safe local default; override via `--listen <host:port>` for VPN or LAN |
| `MinServerTokenBytes` | `32` | Minimum Bearer token length required by `zarah serve` |
| `DefaultSyncTimeoutMS` | `1500` | Bounded timeout for hook and init sync operations |
| `DefaultCommitIntervalSec` | `30` | Debounce interval for `zarah serve` Git auto-commits |
| `MaxPushBatchEvents` | `50` | Max events per `POST /v1/events` request |
| `MaxPushBodyBytes` | `262144` (256 KiB) | Max HTTP body accepted by `POST /v1/events` |
| `MaxSearchLimit` | `50` (default `10`) | Result cap for `memory_search`, `zarah search`, and `POST /v1/search` |
| `MaxPullEventsLimit` | `500` (default `100`) | Result cap for `GET /v1/projects/{repoID}/events` |
| `BasePath` (Web console) | `"/zarah"` | Mounted at `/zarah/` with login, dashboard, project, log, history, and search |

### Event types

| Enum value | `state.md` section | Rendered tag | Eviction priority (token ceiling) |
| --- | --- | --- | --- |
| `DECISION` | `## Active Decisions` | `[DECISION]` | 4 (evicted last) |
| `WIP` | `## Current State & Next Steps` | `[WIP]` | 1 (evicted first) |
| `NEXT` | `## Current State & Next Steps` | `[NEXT]` | 2 |
| `DEAD_END` | `## Dead Ends / Do Not Retry` | `[FAILED]` | 3 |
| `RETRACT` | none (tombstone in daily log) | n/a | Removes target `supersedes` ID from active `state.md` |

### Standard exit codes

| Code | Meaning |
| --- | --- |
| `0` | Success (also returned by hooks on offline/uninitialized states) |
| `1` | Runtime, I/O, Git, SQLite, probe failure, or internal error |
| `2` | CLI usage, flag, config validation, or input validation error |
| `3` | Authentication failure (Bearer token rejected) |

## CLI command vocabulary

| Command | Spec | Purpose |
| --- | --- | --- |
| `zarah version` / `--version` | `001` | Print binary version string |
| `zarah help` / `--help` / `-h` | `001` | Print CLI usage summary |
| `zarah id` | `003` | Print resolved path-agnostic `repo_id` (optionally pin `.zarah-id`) |
| `zarah state` | `004` | Print project `state.md` (raw or JSON) |
| `zarah append` | `004` | Append a typed event with dedup, compaction, `--supersedes`, and `--expires` |
| `zarah forget` | `004` | Append a `RETRACT` tombstone to logically remove an active memory event |
| `zarah history` | `004` | Show the supersession and retraction history chain for an event |
| `zarah reindex` | `005` | Rebuild or incrementally sync the derived SQLite FTS5 index |
| `zarah search` | `005` | Query the SQLite FTS5 index with BM25 ranking, decay, and filters |
| `zarah mcp` | `006` | Run the JSON-RPC 2.0 MCP server over `stdio` |
| `zarah hook session-start` | `007` | Inject bounded `state.md` (and optional `_global` / `handoff.md`) at session startup |
| `zarah hook session-end` | `007` | Flush explicit distilled events, compact `state.md`, reindex, and drain spool |
| `zarah plugin <list\|install\|uninstall\|export>` | `008` | Manage and export bundles for Antigravity, Claude Code, Gemini CLI, Codex CLI, Cursor, and Command Code |
| `zarah bootstrap` | `009` | Deterministically seed initial project memory from manifests, README, and Git log |
| `zarah handoff <write\|show\|clear>` | `010` | Capture, inspect, or clear cross-agent session handoffs (`handoff.md`) |
| `zarah sync` | `011` | Drain offline spool and pull remote state/events/handoff over HTTP/REST |
| `zarah spool status` | `011` | Inspect pending, corrupt, and rejected spool entries |
| `zarah serve` | `012` | Run the central HTTP/REST sync server with Bearer auth and Git auto-commit (`--web` from `013`) |
| `zarah ui` | `013` | Open or print the `/zarah/` Web console URL |
| `zarah init` | `014` | Generate a minimal `0600` workstation `config.yaml` with optional server verification |
| `zarah doctor` | `014` | Run read-only diagnostics across config, index, spool, plugins, and sync server |
| `zarah projects <list\|rm>` | `014` | List locally stored projects or safely remove a project directory and reindex |

## Specs are the definition

Behavior is whatever the spec text says. A spec does not point to an external repository or unstated implementation. All package boundaries, types, signatures, schemas, limits, formulas, CLI flags, HTTP contracts, and exact error messages live directly inside `specs/`.

## Tests & validation

- **Unit tests**: Table-driven `go test -v ./...` executed via `make test` with isolated `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `ZARAH_NO_SSH_CONFIG=1`, and unset `ZARAH_*` env vars (compatible with `CGO_ENABLED=0`).
- **Quality gate**: `make quality` runs `fmt` (`go fmt ./...`), `lint` (`go vet ./...`), and `test` (`./.make/test.sh`).
- **CI checks**: `.github/workflows/ci.yml` runs `gofmt -l zarah/`, `make quality`, isolated `go test -race ./...`, `./.make/check-coverage.sh`, and `make build-linux && make package`.
- **Coverage target**: ≥ 80% statement coverage enforced on the five core deterministic packages (`uuidv7`, `projectid`, `memory`, `index`, `spool`).
- **Checkpoints**: Every non-documentation spec (`001`..`014`) ends with a runnable CLI or named integration test checkpoint verified against temporary directories (`t.TempDir()`) or `httptest.Server`.

## Work order

Specs follow numeric order: `000` through `015`.

- Specs begin as `draft` or `specified`.
- Exactly one spec is `implementing` at a time.
- Check off tasks one by one (`- [x]`), keeping `make quality` green after each task, and mark the spec `done` only when every task box is checked.
- Implement code and tests (`001`..`014`) before public documentation (`015`). Root `LICENSE`, `README.md` stub, and `README-PT.md` stub land in `001`; full bilingual README depth and `docs/` guides land in `015`.

## Out of scope

This constitution does not implement executable code, build files, or documentation beyond the specification contracts.

## Tasks

None. This constitution is inherited by all subsequent specifications.
