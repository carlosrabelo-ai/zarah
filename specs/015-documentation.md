# 015 — Documentation

- Status: `done`
- Depends on: `001, 002, 003, 004, 005, 006, 007, 008, 009, 010, 011, 012, 013, 014`
- Kind: documentation

## Goal

Publish the complete bilingual product READMEs and technical guides (`README.md`, `README-PT.md`, `docs/user-guide*.md`, `docs/architecture*.md`, `docs/mcp-and-hooks*.md`) matching the implemented codebase, CLI surface, `/zarah/` Web console, and Make/packaging targets.

## Invariants

From [000-constitution.md](000-constitution.md):

- Every English/Portuguese documentation pair maintains identical Markdown heading hierarchy and count outside fenced code blocks.
- `*-PT.md` files never translate fenced code commands, CLI flags, file paths, identifiers, or API names.
- All relative Markdown links resolve to existing files in the repository.
- `README.md` and `README-PT.md` follow canonical section ordering (`Highlights`, `Overview`, `Prerequisites`, `Installation`, `Quick Start`, `Usage`, `Configuration`, `Project Layout`, `Development`, `License`) with plain-bullet `Highlights`, `Project Layout` rooted at `zarah/` (no `src/`), and `Development` documenting only enabled `.skeleton.yaml` targets (no `build-windows`, no `deb` alias).

## Behavior

### Bilingual READMEs (`README.md`, `README-PT.md`)

- Full section order: `# zarah`, `## Highlights`, `## Overview`, `## Prerequisites`, `## Installation` (`Build from Source`, `Debian Package`), `## Quick Start`, `## Usage` (project ID & bootstrap, append/state/search/forget/history, handoffs, MCP/hooks/plugins, spool/sync, `init`/`doctor`/`projects`, sync server & `/zarah/` Web console + `zarah ui`), `## Configuration`, `## Project Layout`, `## Development` (`make build`, `make build-linux`, `make test`, `make quality`, `make install`, `make uninstall`, `make install-system`, `make uninstall-system`, `make package`, `make deploy`), and `## License`.

### User guide (`docs/user-guide.md`, `docs/user-guide-PT.md`)

- Covers `Daily Memory Workflow` (event types, `--supersedes`, expiration & retraction, `--global`, FTS5 search filters/decay, pinning remote-less repos), `Multi-Machine Setup Walkthrough` (building/installing `zarah-server`, `/etc/zarah/server.env`, workstation setup with `zarah init`, bootstrap & sync, `/zarah/` Web console), and `Operations and Maintenance` (`zarah doctor`, `zarah projects`, backups, spool diagnostics, token rotation, monotonic `.deb` upgrades, restoring `.zarah.bak`).

### Architecture guide (`docs/architecture.md`, `docs/architecture-PT.md`)

- Covers `Design Rationale`, `Data Flow`, `Storage Layout and Data Contracts` (`_global`, `state.md`, `handoff.md`, append-only logs & `SpoolEvent`, SQLite FTS5 index), `Deterministic Pipeline` (project identity & OpenSSH alias normalization, repository bootstrap, deduplication & compaction, event history traversal, multi-machine conflict resolution), `Privacy Boundary`, `Embedded Web Console` (`/zarah/`), and `Deployment Topologies` (including example systemd unit).

### MCP, hooks, and plugins guide (`docs/mcp-and-hooks.md`, `docs/mcp-and-hooks-PT.md`)

- Covers `Automated Plugin Setup` (`list`, `install`, `--dry-run`, `export`, `uninstall`), `Manual Configuration Reference` for all 6 agents (Antigravity, Claude Code, OpenAI Codex CLI, Gemini CLI, Cursor, Command Code), `MCP Tools` (`memory_get_state`, `memory_append` with `expires_at`, `memory_search` with `tags`/`since`/`until`/`raw`, `memory_forget`, `memory_handoff`), `Cross-Agent Handoff Workflow`, and `Troubleshooting` (MCP stdout purity, spool retention, FTS5 reindex, Antigravity strict protojson).

## Acceptance

- Heading hierarchy parity check (comparing Markdown heading levels outside fenced code blocks) produces an empty diff for all 4 pairs:
  - `README.md` ↔ `README-PT.md`
  - `docs/user-guide.md` ↔ `docs/user-guide-PT.md`
  - `docs/architecture.md` ↔ `docs/architecture-PT.md`
  - `docs/mcp-and-hooks.md` ↔ `docs/mcp-and-hooks-PT.md`
- All relative links across `README*.md` and `docs/*.md` resolve to existing repository files.
- `README.md` documents the exact enabled `Makefile` targets and `/zarah/` Web console mount path.

## Out of scope

- No product code or test changes; all behavior is specified in `001`–`014`.

## Tasks

- [x] 015.1 Publish full bilingual READMEs — expand `README.md` and `README-PT.md` from stubs to canonical full structure with heading parity.
- [x] 015.2 Publish bilingual user guide — create `docs/user-guide.md` and `docs/user-guide-PT.md` covering daily workflow, multi-machine setup, and operations.
- [x] 015.3 Publish bilingual architecture guide — create `docs/architecture.md` and `docs/architecture-PT.md` covering storage contracts, deterministic pipeline, privacy, `/zarah/` console, and systemd topology.
- [x] 015.4 Publish bilingual MCP, hooks, and plugins guide — create `docs/mcp-and-hooks.md` and `docs/mcp-and-hooks-PT.md` covering all 6 agents, 5 MCP tools, handoff workflow, and troubleshooting.
