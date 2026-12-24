# 014 — Documentation

- Status: `done`
- Depends on: `001, 002, 003, 004, 005, 006, 007, 008, 009, 010, 011, 012, 013`
- Kind: documentation

## Goal

Publish complete bilingual product documentation (`README.md`, `README-PT.md`) and technical guides (`docs/`) covering installation, `_global` profiles, repo bootstrap, cross-agent handoffs, embedded Web console, plugin setup for coding agents, architecture, and local or remote (any VPN) server deployment.

## Invariants

From [000-constitution.md](000-constitution.md):

- `README.md` is the English source of truth; `README-PT.md` is a complete Brazilian Portuguese translation with identical heading order and structure.
- Every `docs/*.md` guide has a matching `docs/*-PT.md` pair with identical heading structure.
- `README.md` and `README-PT.md` use `## Project Layout` / `## Estrutura do Projeto` showing `zarah/` (never `src/`).
- `## Highlights` / `## Destaques` use 6–10 plain bullet points with no bold labels (`**Label**:`) and no trailing periods.
- `## Development` documents the exact canonical `Makefile` targets from `002` (no `deb` alias, no `build-windows`).
- Code blocks, CLI commands, file paths, and identifiers are never translated in `*-PT.md` files.

## Behavior

### Expanded `README.md` section order

1. `# zarah` + concise present-tense one-line description.
2. `## Highlights` (6–10 plain bullets without bold labels or trailing periods).
3. `## Overview` (2–4 sentences: token economy, zero-LLM deterministic design, `_global` profile, cross-agent handoff, `bootstrap`, optional Web console, plugin installers, and local or VPN-agnostic HTTP/REST sync).
4. `## Prerequisites` (`Go 1.24+`, optional `dpkg` for `.deb`, optional VPN or reverse proxy for remote multi-machine sync).
5. `## Installation` (Build from Source using `make build-linux`, user-local `make install` / `make uninstall`, Debian `.deb` `make package` / `make install-system` / `make uninstall-system`).
6. `## Quick Start` (minimal runnable path under 10 lines: build, install plugin, bootstrap repo, inspect state).
7. `## Usage` (concrete copy-pasteable commands for `id`, `bootstrap`, `append` / `--global`, `state`, `search`, `reindex`, `handoff`, `mcp`, `hook`, `plugin`, `sync`, `spool status`, `serve` / `--web`).
8. `## Configuration` (annotated `config.yaml` and `ZARAH_*` env vars matching `001`).
9. `## Project Layout` (top-level overview showing `zarah/cmd/zarah/`, `zarah/internal/`, `target/`, `dist/`, `.make/`, `specs/`, `docs/`).
10. `## Development` (exact `Makefile` targets: `build`, `build-linux`, `test`, `quality`, `install`, `uninstall`, `package`, `install-system`, `uninstall-system`).
11. `## License` (linking to `[LICENSE](LICENSE)`).

### Expanded `README-PT.md`

Exact Brazilian Portuguese mirror using headings:
`# zarah`, `## Destaques`, `## Visão Geral`, `## Pré-requisitos`, `## Instalação`, `## Início Rápido`, `## Uso`, `## Configuração`, `## Estrutura do Projeto`, `## Desenvolvimento`, `## Licença`.

### Technical guides (`docs/`)

1. **`docs/architecture.md` & `docs/architecture-PT.md`**:
   - File-first architecture diagram and rationale for Go 1.24+ + `modernc.org/sqlite`.
   - `_global` developer profile scope, `state.md`, `handoff.md`, append-only `log/YYYY-MM-DD.md`, `SpoolEvent`, and SQLite FTS5 schema.
   - Deterministic `bootstrap`, deduplication (SHA-256 + Jaccard 0.85), TTL/FIFO compaction, and 1,500/500/400 token ceilings.
   - Multi-machine conflict resolution via UUIDv7 ordering and pure `Reduce()`.
   - Privacy boundary guarantees, optional embedded Web console (`zarah serve --web`), and network-agnostic deployment (`zarah serve --listen <ip:port>` over localhost, WireGuard, Tailscale, OpenVPN, ZeroTier, SSH tunnel, or TLS reverse proxy, with an optional `systemd` unit example).
2. **`docs/mcp-and-hooks.md` & `docs/mcp-and-hooks-PT.md`**:
   - Automated setup via `zarah plugin install <tool|all>`, `zarah plugin list`, `zarah plugin uninstall`, and `zarah plugin export`.
   - Manual reference snippets wiring `zarah mcp` and `zarah hook <session-start|session-end>` into Antigravity, Claude Code, OpenAI Codex CLI, Gemini CLI, and Cursor.
   - Cross-agent handoff workflow (`memory_handoff` / `zarah handoff`) and troubleshooting notes (stdout purity, offline spool behavior, index rebuild, strict protojson output for Antigravity).

## Acceptance

- Heading parity checks all produce empty output:
  - `diff <(grep "^[#]" README.md) <(grep "^[#]" README-PT.md)`
  - `diff <(grep "^[#]" docs/architecture.md) <(grep "^[#]" docs/architecture-PT.md)`
  - `diff <(grep "^[#]" docs/mcp-and-hooks.md) <(grep "^[#]" docs/mcp-and-hooks-PT.md)`
- All `docs/*.md` files are non-empty and linked cleanly from `README.md` / `README-PT.md` with zero broken relative links.
- Every Make target mentioned in `README.md` and `README-PT.md` exists in the root `Makefile`.
- `grep -n 'src/' README.md README-PT.md` reports zero Go source layout references.
- `make quality` remains green.

## Out of scope

- Implementing any code, tests, plugin installers, Web UI, or Makefile changes (completed in `001`..`013`).
- Bilingual daily workflow, multi-machine walkthrough, and operations guide (`docs/user-guide.md` and `docs/user-guide-PT.md`), added in `015`.

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 014.1 Expand `README.md` — upgrade the bootstrap stub into the full canonical English README covering Highlights, Installation, Usage (including `_global`, `bootstrap`, `handoff`, `serve --web`, and `plugin`), Configuration, Project Layout (`zarah/`), Development, and License; verify all referenced Make targets exist in `Makefile`.
- [x] 014.2 Sync `README-PT.md` — translate the expanded README into Brazilian Portuguese with exact heading parity; verify `diff <(grep "^[#]" README.md) <(grep "^[#]" README-PT.md)` is empty.
- [x] 014.3 Write bilingual architecture guide — create `docs/architecture.md` and `docs/architecture-PT.md` covering data flow, `_global`, `handoff.md`, `bootstrap`, Web console, compaction/dedup, conflict resolution, privacy boundary, and remote/VPN server deployment; verify empty heading diff.
- [x] 014.4 Write bilingual MCP, hooks, and plugins guide — create `docs/mcp-and-hooks.md` and `docs/mcp-and-hooks-PT.md` documenting `zarah plugin`, `memory_handoff`, and manual setup for Antigravity, Claude Code, Codex, Gemini CLI, and Cursor; verify empty heading diff and relative links.
