# Spec index

zarah (Go 1.24+ single-binary persistent memory system for coding agents with file-first Markdown + Git storage, derived pure-Go SQLite FTS5 indexing, deterministic zero-LLM compaction/deduplication, local MCP stdio server, lifecycle hooks, and HTTP/REST client-server sync) is defined by the specs in this directory. There is no checklist beside them.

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

`000` → `001` → `002` → `003` → `004` → `005` → `006` → `007` → `008` → `009` → `010` → `011` → `012` → `013` → `014` → `015`.

Gates:

- `001` establishes the Go module layout, `.skeleton.yaml`, canonical `.gitignore`, bootstrap `README.md` / `README-PT.md` stubs, `LICENSE`, atomic file I/O, YAML configuration loader, and runnable `zarah` CLI before feature specs.
- `002` provides the root `Makefile`, executable `.make/*.sh` automation scripts (including `check-coverage.sh`, `package.sh`, and `deploy.sh`), Debian `.deb` packaging targets, GitHub Actions CI workflow, and `make quality` gate (formatting, vetting, and isolated tests) before feature specs (`003`..).
- `003` through `005` deliver the local core: path-agnostic project identity with OpenSSH alias resolution, `_global` scope, and RFC 9562 UUIDv7; file-first Markdown store with `RETRACT`, per-event expiration, deduplication, 1,500/500-token compaction, and event history traversal; and derived pure-Go SQLite FTS5 search with recency decay and tag/time filters.
- `006` through `008` deliver agent integration: JSON-RPC 2.0 MCP stdio server (`memory_get_state`, `memory_append`, `memory_search`, `memory_forget`), session lifecycle hooks with strict privacy boundaries, and non-destructive `zarah plugin` installers for Antigravity, Claude Code, Gemini CLI, Codex CLI, Cursor, and Command Code.
- `009` and `010` deliver deterministic repository seeding (`zarah bootstrap`) and single-slot cross-agent handoffs (`handoff.md`, `memory_handoff`, and hook integration).
- `011` and `012` deliver multi-machine synchronization: offline UUIDv7 spool and HTTP/REST sync client, followed by the central HTTP/REST sync server with Bearer auth, concurrent per-repo reconciliation, and debounced Git auto-commits.
- `013` delivers the embedded read-only Web console mounted at `/zarah/` and the `zarah ui` browser launcher.
- `014` delivers workstation initialization (`zarah init`), read-only diagnostics (`zarah doctor`), and local project administration (`zarah projects list|rm`).
- Feature and surface specs (`003`..`014`) complete before public documentation ids.
- Documentation spec `015` (`- Kind: documentation`) is the final numbered id; full bilingual README depth and `docs/` guides wait until all code and tests exist. The bootstrap `README*` stubs and `LICENSE` are already present from `001`.

## Specs

| Id | Status | Depends on | Spec |
| --- | --- | --- | --- |
| 000 | `done` | none | [Constitution](000-constitution.md) |
| 001 | `done` | 000 | [Foundation](001-foundation.md) |
| 002 | `done` | 001 | [Test infrastructure](002-test-infrastructure.md) |
| 003 | `done` | 001, 002 | [Project identity and UUIDv7](003-project-identity-and-uuidv7.md) |
| 004 | `done` | 002, 003 | [Markdown store and compaction](004-markdown-store-and-compaction.md) |
| 005 | `done` | 002, 004 | [SQLite FTS5 search index](005-sqlite-fts5-search-index.md) |
| 006 | `done` | 002, 005 | [MCP stdio server](006-mcp-stdio-server.md) |
| 007 | `done` | 002, 005 | [Lifecycle hooks](007-lifecycle-hooks.md) |
| 008 | `done` | 002, 006, 007 | [Agent plugins](008-agent-plugins.md) |
| 009 | `done` | 002, 003, 004, 005 | [Repository bootstrap](009-repo-bootstrap.md) |
| 010 | `done` | 002, 006, 007, 008, 009 | [Cross-agent handoff](010-cross-agent-handoff.md) |
| 011 | `done` | 002, 004, 005, 006, 007, 010 | [Offline spool and sync client](011-offline-spool-and-sync-client.md) |
| 012 | `done` | 002, 004, 005, 009, 010, 011 | [Sync server](012-sync-server.md) |
| 013 | `done` | 002, 004, 005, 010, 012 | [Web console](013-web-console.md) |
| 014 | `done` | 001, 002, 003, 004, 005, 008, 011, 012 | [Workstation init, diagnostics, and admin](014-workstation-init-diagnostics-and-admin.md) |
| 015 | `done` | 001, 002, 003, 004, 005, 006, 007, 008, 009, 010, 011, 012, 013, 014 | [Documentation](015-documentation.md) |
