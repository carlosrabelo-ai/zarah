# Architecture Guide

This document describes zarah's file-first design, data formats, deterministic compaction pipeline, multi-machine reconciliation protocol, privacy boundary, optional Web console, and deployment topologies.

## Design Rationale

zarah is built as a single static Linux binary in Go 1.24+ (`CGO_ENABLED=0`) with only two direct external dependencies:

- `gopkg.in/yaml.v3` for deterministic YAML configuration and Markdown frontmatter
- `modernc.org/sqlite` for pure-Go SQLite 3 with FTS5 full-text search

This design delivers zero runtime dependencies, fast cross-compilation (`linux/amd64` and `linux/arm64`), and sub-10ms cold start times suitable for synchronous agent lifecycle hooks.

## Data Flow

```text
Coding Agent (Antigravity / Claude Code / Codex / Gemini CLI / Cursor)
   │
   ├── stdio (JSON-RPC 2.0) ──► zarah mcp
   └── stdin/stdout (hooks) ──► zarah hook <session-start|session-end>
                                  │
                                  ▼
                   ┌──────────────────────────────┐
                   │ Local Store & Privacy Gate   │
                   │  • projects/<repo-id>/       │
                   │      state.md (<=1500 tok)   │
                   │      handoff.md (<=400 tok)  │
                   │      log/YYYY-MM-DD.md       │
                   │  • index.db (SQLite FTS5)    │◄── derived, disposable
                   │  • spool/<uuidv7>.json       │◄── offline sync queue
                   └──────────────┬───────────────┘
                                  │
                                  │ HTTP/HTTPS (localhost or any VPN)
                                  │ Authorization: Bearer <token>
                                  ▼
                   ┌──────────────────────────────┐
                   │ zarah serve (+ optional web) │
                   │  • Per-repo mutex + flock    │
                   │  • Deterministic Reduce()    │
                   │  • Debounced git auto-commit │
                   └──────────────────────────────┘
```

## Storage Layout and Data Contracts

All authoritative state lives under `<data-dir>` (default `~/.local/share/zarah`):

```text
<data-dir>/
├── projects/
│   ├── _global/
│   │   ├── state.md              # Cross-project developer profile (<= 500 tokens)
│   │   └── log/YYYY-MM-DD.md
│   └── <repo-id>/
│       ├── state.md              # Compacted active memory (<= 1500 tokens)
│       ├── handoff.md            # Single-slot consume-once handoff (<= 400 tokens)
│       ├── .lock                 # Advisory flock file
│       └── log/YYYY-MM-DD.md     # Append-only UTC event log
├── index.db                      # Derived, disposable SQLite FTS5 index
├── spool/
│   ├── <uuidv7>.json             # Pending sync events (<= 4096 bytes each)
│   ├── corrupt/                  # Quarantined unparseable files
│   └── rejected/                 # Server-rejected events with .reason.txt
├── local-repos.yaml              # Persistent fallback registry for remote-less repos
└── sync-state.yaml               # Per-repo event pull cursor and ETag cache
```

### Global Scope (`_global`)

The reserved `_global` identifier stores durable, cross-project developer preferences (language, style, environment invariants). It uses the exact same `state.md` and `log/YYYY-MM-DD.md` format with a tighter 500-token (`2000`-byte) ceiling.

### State Document (`state.md`)

`state.md` combines YAML frontmatter (`schema_version`, `repo_id`, `remote_url`, `updated_at`, `revision`, `token_estimate`, `token_budget`, `counts`) with three bounded Markdown sections:

- `## Active Decisions` (`[DECISION]`, eviction priority 4)
- `## Current State & Next Steps` (`[WIP]` priority 1, `[NEXT]` priority 2)
- `## Dead Ends / Do Not Retry` (`[FAILED]`, eviction priority 3)

### Cross-Agent Handoff (`handoff.md`)

`handoff.md` is a single-slot snapshot bounded to 400 tokens (`1600` UTF-8 bytes) with default TTL of 72 hours. It records only branch name, up to 15 modified file paths from `git status --porcelain` (never diffs or file contents), a short summary, and the next immediate action. On `session-start`, an unconsumed unexpired handoff is injected once and atomically marked `consumed: true`.

### Append-Only Logs and `SpoolEvent`

Each accepted event is appended to `projects/<repo-id>/log/YYYY-MM-DD.md` using its UTC date and an RFC 9562 UUIDv7 identifier so lexicographical order matches chronological creation order. Events may carry an optional RFC3339 UTC `expires_at` field (`expires=<RFC3339>` in the log header comment and `[expires:<RFC3339>]` in `state.md`). Logical retractions use event type `RETRACT` (`EventRetract`) with a required UUIDv7 `supersedes` target. For remote synchronization, events are serialized as `SpoolEvent` JSON (strict `DisallowUnknownFields`, max 4,096 bytes, `content` max 1,024 bytes, SHA-256 `content_hash` verified on both client and server).

### Derived SQLite FTS5 Index

`index.db` uses pure-Go `modernc.org/sqlite` with `schema_meta`, `indexed_files`, `applied_events`, and `events_fts` (Porter/Unicode61 BM25 ranking weighting `tags` 2.0 and `content` 1.0). Search fetches up to `min(limit*4, 200)` BM25 candidates, applies exact lowercase AND tag filtering and inclusive `[Since, Until]` timestamp bounds in Go, and unless `Raw` is `true`, re-ranks hits deterministically using `decayFactor = 0.3 + 0.7 * exp(-ageDays / 30)` and `stateBoost = 1.15` for `source_kind == "state"` (`effectiveScore = bm25Score * decayFactor * stateBoost`). If `index.db` is deleted or corrupted, zarah automatically recreates and rebuilds it from Markdown files on disk.

## Deterministic Pipeline

### Project Identity and OpenSSH Alias Normalization

Git `origin` URLs are normalized to a path-agnostic canonical key before hashing into `<repo-id>`. When an SSH remote host does not match a known canonical host directly, zarah runs `ssh -G` with a bounded timeout to expand configured `hostname` and `port` aliases from `~/.ssh/config` so workstations using custom SSH aliases resolve to the same `repo_id`. Setting `ZARAH_NO_SSH_CONFIG=1` disables OpenSSH config expansion.

### Repository Bootstrap

`zarah bootstrap` scans root manifests (`go.mod`, `Cargo.toml`, `package.json`, `pyproject.toml`, `Makefile`, container files), `README.md` (stripping badges and HTML images), `AGENTS.md` (top-level H2 headings only), and recent non-merge Git history. It never opens sensitive files (`.env*`, `*.key`, `*.pem`, `credentials*`, `secrets*`, including symlinks resolving to them), drops lines matching secret patterns (`AKIA`/`ASIA`, word-bounded `sk-` keys, `ghp_`, `gho_`, `github_pat_`, `ghu_`, `ghs_`, `ghr_`, `glpat-`, `xox[bpas]-`, `AIza...`, `-----BEGIN `, `password=`, `token=`, `api_key=`, `secret=`, `authorization: bearer`, and URL credentials), enqueues accepted events to the offline spool when `sync.enabled: true`, and is idempotent on reruns.

Read-only handoff lookups (`Load`, `Consume`, `Clear`) check `os.Stat` first so missing `handoff.md` files never create empty `projects/<repo-id>/` or `.lock` directories.

### Deduplication and Compaction

- **Canonicalization**: lowercase, collapse whitespace to single ASCII spaces, trim outer ASCII punctuation.
- **Exact dedup**: SHA-256 of `"<type>\x00<canonical content>"`.
- **Lexical dedup**: Jaccard token similarity with default threshold `0.85`.
- **Token estimator**: deterministic `(len(utf8_bytes) + 3) / 4`.
- **Expiration, retraction, and FIFO caps**: items carrying `ExpiresAt <= now` are removed across all sections before applying FIFO caps and token-ceiling eviction. `EventRetract` removes any active item matching `ev.Supersedes` without inserting a new `StateItem`. `WIP` expires after 14 days (cap 10); `NEXT` cap 10; `DEAD_END` expires after 90 days (cap 15); `DECISION` cap 25. Under token ceiling pressure, items are evicted deterministically in priority order `WIP` → `NEXT` → `DEAD_END` → `DECISION`.

### Event History Traversal

`Store.EventHistory(repoID, eventID)` parses the repository's daily logs, builds an undirected graph over `Supersedes` edges, traverses the connected component containing `eventID` via BFS, and sorts nodes oldest-to-newest with `uuidv7.Compare`. Against the current `state.md`, each node is labeled `retracted` (when targeted by or typed as `RETRACT`), `superseded` (targeted by a newer non-retract event), `active` (present in `state.md`), or `archived` (evicted or expired).

### Multi-Machine Conflict Resolution

On `zarah serve`, batches spanning multiple repositories are processed one `repo_id` at a time in ascending alphabetical order under both a per-repo mutex and advisory `syscall.Flock`. Already-seen UUIDv7 IDs return `"duplicate"`. If an offline event arrives out of order (`event_id < highestExistingID`), the reconciler runs a full pure `memory.Reduce()` over the repository logs sorted by `(event_id, machine_id)` so every machine converges to an identical `state.md`.

## Privacy Boundary

- Raw session transcripts, `transcript_path` files, prompt histories, tool outputs, and shell histories are ignored and never read or persisted.
- `SpoolEvent` decoding enforces `DisallowUnknownFields` and rejects payloads over 4,096 bytes.
- Git auto-commits stage exclusively `projects/`, never `index.db*`, `spool/`, `*.lock`, `local-repos.yaml`, or `sync-state.yaml`.

## Embedded Web Console

Passing `--web` (or setting `server.web_enabled: true`) mounts a zero-dependency read-only console at `/zarah/` using Go `embed.FS` and `html/template`, which workstations can open directly with `zarah ui`. It enforces:

- HMAC-SHA256 `zarah_session` cookie (`HttpOnly; SameSite=Strict; Path=/zarah/`, `Secure` under TLS or `X-Forwarded-Proto: https`, 12h TTL)
- `POST /zarah/login` form-body token only (`PostFormValue`), SHA-256 constant-time digest check, and per-IP rate limiting (10 failures / 1 min → `429 Too Many Requests`)
- `Content-Security-Policy: default-src 'self'; style-src 'self'; script-src 'none'; frame-ancestors 'none'`
- `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`
- Path-only pre-mux traversal rejection (`400 Bad Request` on `..` or `%2e%2e`, allowing query strings like `?q=v1..v2`), strict `repo_id` / `YYYY-MM-DD` / UUIDv7 `eventID` validation, and `200 OK` rendering for handoff-only projects without `state.md`
- Filtered search at `GET /zarah/search` accepting optional `tag`, `since`, and `until` query parameters (`400 Bad Request` on invalid values or `since > until`)
- Cookie-authenticated event history timeline at `GET /zarah/projects/{repoID}/history/{eventID}` (`400` on invalid IDs, `404` when missing), linked from daily log entries

## Deployment Topologies

`zarah serve` defaults to `127.0.0.1:7842` and requires a Bearer token of at least 32 bytes. It is completely network-agnostic and can run over:

- Localhost (`--listen 127.0.0.1:7842`)
- WireGuard, Tailscale, OpenVPN, or ZeroTier interface IP (`--listen 10.8.0.1:7842`)
- SSH port forwarding (`ssh -L 7842:127.0.0.1:7842 user@server`)
- TLS reverse proxy (Caddy, nginx, Traefik) forwarding to `127.0.0.1:7842`

### Example systemd Unit

`make package` builds both `dist/zarah_<version>_<arch>.deb` and `dist/zarah-server_<version>_<arch>.deb` using monotonic Debian versioning (`0.1.0+git.<count>.<short-hash>[.dirty]` when untagged). The `zarah-server` package installs `/etc/zarah/server.env` (`0600`, safe default `ZARAH_LISTEN=127.0.0.1:7842` with auto-generated token) and this hardened unit at `/lib/systemd/system/zarah.service`:

```ini
[Unit]
Description=zarah persistent memory sync server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=zarah
Group=zarah
EnvironmentFile=/etc/zarah/server.env
ExecStart=/usr/bin/zarah serve --listen ${ZARAH_LISTEN} --data-dir ${ZARAH_DATA_DIR} --commit-interval ${ZARAH_COMMIT_INTERVAL} $ZARAH_EXTRA_ARGS
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/zarah

[Install]
WantedBy=multi-user.target
```
