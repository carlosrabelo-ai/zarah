# 022 — Post-v0.1 documentation alignment

- Status: `implementing`
- Depends on: `014, 015, 016, 017, 018, 019, 020, 021`
- Kind: documentation

## Goal

Update the bilingual READMEs, technical guides, and constitution tables so public documentation accurately covers SSH alias identity resolution (`016`), `zarah doctor` and `zarah projects` (`017`), the CI workflow (`018`), event retraction/expiration (`019`), search decay/filters and event history (`020`), `zarah init` (`021`), and the `/zarah/` Web console with `zarah ui`.

## Invariants

From [000-constitution.md](000-constitution.md):

- Every English/Portuguese documentation pair (`README.md` / `README-PT.md`, `docs/user-guide.md` / `docs/user-guide-PT.md`, `docs/architecture.md` / `docs/architecture-PT.md`, `docs/mcp-and-hooks.md` / `docs/mcp-and-hooks-PT.md`) maintains identical heading-level parity (empty heading diff).
- `*-PT.md` files never translate code blocks, CLI commands, file paths, flags, or identifiers.
- All relative Markdown links resolve to existing files in the repository.

## Behavior

- **`README.md` and `README-PT.md`**:
  - Add concise examples for `zarah doctor`, `zarah projects list` / `rm --yes`, `zarah forget`, `zarah history`, `zarah init`, and updated `zarah search` flags (`--tag`, `--since`, `--until`, `--raw`).
  - Note OpenSSH alias normalization for Git remotes and mention the GitHub Actions CI check.
- **`docs/user-guide.md` and `docs/user-guide-PT.md`**:
  - Document diagnostics workflow with `zarah doctor` and guided workstation setup with `zarah init`.
  - Document safe project listing/removal with `zarah projects`, per-event expiration (`--expires`), logical retraction (`zarah forget`), recency-decayed search filters, and `zarah history`.
  - Document OpenSSH alias resolution (`ZARAH_NO_SSH_CONFIG=1` opt-out).
- **`docs/architecture.md` and `docs/architecture-PT.md`**:
  - Describe OpenSSH `ssh -G` normalization, `EventRetract` / `ExpiresAt` reduction rules, BM25 recency decay formula, and `EventHistory` traversal.
  - Ensure all Web console references describe `/zarah/`, `zarah ui`, search filters, and the history timeline view.
- **`docs/mcp-and-hooks.md` and `docs/mcp-and-hooks-PT.md`**:
  - Document the new `memory_forget` MCP tool and the new optional parameters on `memory_append` (`expires_at`) and `memory_search` (`tags`, `since`, `until`, `raw`).
- **`specs/000-constitution.md`**:
  - Add `.github/workflows/ci.yml` and `.make/check-coverage.sh` to the Workspace table.
  - Add `ui`, `doctor`, `projects`, `forget`, `history`, and `init` to the CLI vocabulary table (if present).

## Acceptance

- Heading-level diffs between `README.md`/`README-PT.md`, `docs/user-guide.md`/`docs/user-guide-PT.md`, `docs/architecture.md`/`docs/architecture-PT.md`, and `docs/mcp-and-hooks.md`/`docs/mcp-and-hooks-PT.md` are empty.
- All relative links in updated Markdown files point to existing repository files.
- `make quality` exits `0`.

## Out of scope

- Full specification rewrite (`spec-rewrite`).
- New code or behavioral changes outside documentation.

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 022.1 Update bilingual READMEs — add `016`–`021` CLI examples, SSH alias resolution, and CI overview to `README.md` and `README-PT.md` while keeping identical heading-level parity.
- [ ] 022.2 Update bilingual user and architecture guides — update `docs/user-guide*.md` and `docs/architecture*.md` covering `016`–`021` while keeping identical heading-level parity.
- [ ] 022.3 Update bilingual MCP and hooks guides — document `memory_forget`, `memory_append.expires_at`, and `memory_search` filters/raw mode in `docs/mcp-and-hooks.md` and `docs/mcp-and-hooks-PT.md` while keeping identical heading-level parity.
- [ ] 022.4 Align constitution tables — update `specs/000-constitution.md` workspace and CLI references to include `ui`, `doctor`, `projects`, `forget`, `history`, `init`, `.make/check-coverage.sh`, and `.github/workflows/ci.yml`.
