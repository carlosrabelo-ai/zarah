# Spec index

zarah (Go single-binary persistent memory system for coding agents with file-first Markdown + Git storage, derived SQLite FTS5 indexing, deterministic zero-LLM compaction/deduplication, local MCP stdio server, lifecycle hooks, and HTTP/REST client-server sync) is defined by the specs in this directory. There is no checklist beside them.

Specs start as `draft`. Refine the text until it is stable. No source or test is added while a spec is `draft`.

When implementation opens, follow numeric order. One spec is `implementing` at a time. Inside it, implement the first unchecked task and stop. The next task starts only when work on it is opened. Prefer one git commit per task.

Task boxes live in the spec file, not here.

| Status | Meaning |
| --- | --- |
| `draft` | Text is in the tree and still being refined. Do not implement. |
| `specified` | Text is accepted. Still do not implement until it moves to `implementing`. |
| `implementing` | The one open spec. Its first unchecked task is the only work in progress. |
| `done` | Every task in that file is checked and its tests pass. |

## Order

`000` → `001` → `002` → `003` → `004` → `005` → `006` → `007` → `008` → `009` → `010` → `011` → `012` → `013` → `014` → `015` → `016` → `017` → `018` → `019` → `020` → `021` → `022`.

Gates:

- `001` establishes the Go module layout, canonical `.gitignore`, bootstrap `README.md` / `README-PT.md` stubs, `LICENSE`, configuration loader, and runnable `zarah` CLI before feature specs.
- `002` provides the root `Makefile`, executable `.make/*.sh` automation scripts, `.deb` packaging targets, and `make quality` gate (formatting, vetting, and tests) before feature specs (`003`..).
- `003` through `005` deliver the usable local core (path-agnostic project identity + `_global` + UUIDv7, file-first Markdown store with deduplication and 1,500/500-token compaction, and derived pure-Go SQLite FTS5 index).
- `006` through `008` unlock **immediate daily dogfooding inside coding agents** (MCP stdio server, session lifecycle hooks, and non-destructive `zarah plugin` installers for Antigravity, Claude Code, Gemini CLI, Codex CLI, and Cursor) before Phase 2 sync work begins.
- `009` and `010` add local productivity capabilities (`zarah bootstrap` for existing repos and local cross-agent `handoff.md` with `memory_handoff` and hook integration).
- `011` and `012` implement Phase 2 multi-machine synchronization (offline UUIDv7 spool and HTTP/REST client, followed by the central HTTP/REST sync daemon with concurrent per-repo reconciliation, handoff sync, and debounced Git auto-commits, usable locally or over any VPN).
- `013` adds the optional embedded read-only Web console (`zarah serve --web`).
- Feature and surface specs (`003`..`013`) complete before public documentation ids.
- Documentation spec `014` (`- Kind: documentation`) is the last numbered id of the initial release; full bilingual README depth and `docs/` guides wait until all code and tests exist. The bootstrap `README*` stubs and `LICENSE` are already present from `001`.
- Post-release hardening spec `015` resolves security, concurrency, data-integrity, performance, packaging, and hygiene findings, raises `index` and `spool` coverage to ≥ 80%, aligns specs `000`–`014` with post-`014` commits, fixes broken doc snippets, and adds the bilingual user guide (`docs/user-guide*.md`).
- Follow-up spec `016` resolves OpenSSH host aliases via `ssh -G` in `projectid` so clones using SSH aliases share the same `repo_id` as canonical GitHub/GitLab URLs.
- Follow-up spec `017` adds read-only diagnostics (`zarah doctor`) and safe project administration (`zarah projects list` / `zarah projects rm --yes`).
- Follow-up spec `018` adds the GitHub Actions CI workflow (`.github/workflows/ci.yml`) and the core ≥ 80% coverage gate script (`.make/check-coverage.sh`).
- Follow-up spec `019` adds append-only event retraction (`RETRACT` via `zarah forget` / `memory_forget`) and optional per-event expiration (`--expires` / `expires_at`).
- Follow-up spec `020` adds deterministic BM25 recency decay, `--tag`/`--since`/`--until`/`--raw` search filters, and supersession/retraction history (`zarah history` and Web timeline).
- Follow-up spec `021` adds `zarah init` to generate minimal `0600` workstation configs with optional server verification.
- Documentation spec `022` (`- Kind: documentation`) updates bilingual READMEs, guides, and constitution tables after `016`–`021` are implemented.

## Specs

| Id | Status | Depends on | Spec |
| --- | --- | --- | --- |
| 000 | `done` | none | [Constitution](000-constitution.md) |
| 001 | `done` | 000 | [Foundation](001-foundation.md) |
| 002 | `done` | 001 | [Test infrastructure](002-test-infrastructure.md) |
| 003 | `done` | 001, 002 | [Project identity and UUIDv7](003-project-identity-and-uuidv7.md) |
| 004 | `done` | 003 | [Markdown store and compaction](004-markdown-store-and-compaction.md) |
| 005 | `done` | 004 | [SQLite FTS5 search index](005-sqlite-fts5-search-index.md) |
| 006 | `done` | 004, 005 | [MCP stdio server](006-mcp-stdio-server.md) |
| 007 | `done` | 004, 005 | [Lifecycle hooks](007-lifecycle-hooks.md) |
| 008 | `done` | 006, 007 | [Agent plugins](008-agent-plugins.md) |
| 009 | `done` | 003, 004, 005 | [Repository bootstrap](009-repo-bootstrap.md) |
| 010 | `done` | 004, 006, 007, 008 | [Cross-agent handoff](010-cross-agent-handoff.md) |
| 011 | `done` | 004, 006, 007, 010 | [Offline spool and sync client](011-offline-spool-and-sync-client.md) |
| 012 | `done` | 004, 005, 010, 011 | [Sync server](012-sync-server.md) |
| 013 | `done` | 004, 005, 010, 012 | [Web console](013-web-console.md) |
| 014 | `done` | 001, 002, 003, 004, 005, 006, 007, 008, 009, 010, 011, 012, 013 | [Documentation](014-documentation.md) |
| 015 | `done` | 001, 002, 003, 004, 005, 006, 007, 008, 009, 010, 011, 012, 013, 014 | [Hardening, post-release alignment, and user guide](015-hardening-and-user-guide.md) |
| 016 | `implementing` | 003 | [SSH alias resolution in project identity](016-ssh-alias-project-identity.md) |
| 017 | `draft` | 001, 003, 004, 005, 008, 011, 012, 013, 016 | [CLI diagnostics and project administration](017-cli-diagnostics-and-admin.md) |
| 018 | `draft` | 002, 015 | [Continuous integration workflow and coverage gate](018-ci-workflow.md) |
| 019 | `draft` | 004, 006, 011, 012 | [Event retraction and per-event expiration](019-event-retraction-and-expiration.md) |
| 020 | `draft` | 004, 005, 006, 013, 019 | [Search recency decay, filters, and event history](020-search-decay-filters-and-history.md) |
| 021 | `draft` | 001, 011, 012, 017 | [Guided workstation initialization](021-guided-workstation-init.md) |
| 022 | `draft` | 014, 015, 016, 017, 018, 019, 020, 021 | [Post-v0.1 documentation alignment](022-post-v01-documentation.md) |
