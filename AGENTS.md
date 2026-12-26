# zarah Persistent Memory

Use zarah MCP tools to maintain concise, file-first project memory across sessions.

## Core Tools

- `memory_get_state`: Load the compacted project `state.md` (and the cross-project `_global` developer profile when `include_global` is true) before planning or editing.
- `memory_search`: Query historical logs and active state via SQLite FTS5 BM25 before repeating investigations or architecture choices.
- `memory_append`: Record distilled, atomic notes using one of:
  - `DECISION`: Durable architecture, convention, or tooling choice.
  - `WIP`: Active work in progress (TTL-expired automatically when stale).
  - `NEXT`: Concrete next step for the upcoming session.
  - `DEAD_END`: Approach that failed and should not be retried.
  - Include concise `tags` (up to 8 lowercase identifiers) and use `supersedes` (UUIDv7) when replacing an active item.
- `memory_forget`: Append a `RETRACT` tombstone to remove an obsolete or resolved active item.
- `memory_handoff`: Write, read, or clear the bounded single-slot `handoff.md` snapshot (`action`: `write`, `read`, or `clear`) when switching between coding agents.
- If an MCP tool reports that the target repository cannot be determined or is ambiguous (for example when the MCP host launches from a plugin directory without workspace roots), retry passing `project_path` set to the current repository root.

## Mandatory Recording Triggers (Proactive — Do Not Wait to Be Asked)

Before finishing any substantive task or session, call `memory_append` proactively without waiting for the user to ask whenever any of the following occurred:

- `DECISION`: A durable architecture, convention, tooling, config, flag, CLI, API, or packaging decision was introduced or changed.
- `DEAD_END`: An approach, command, library, or workaround failed in a non-obvious way and should not be retried.
- `WIP`: Work is left partially completed or blocked on an external action (use `supersedes` when updating it, or `memory_forget` once completed).
- `NEXT`: A concrete, actionable follow-up step remains for the next session.

Use `supersedes` (UUIDv7) when replacing an active item and `memory_forget` when retracting an obsolete one. Use `memory_handoff` when pausing or switching agents. Do not record trivial edits (pure formatting, typo fixes, or one-off commands with no lasting impact).

## Cross-Project Scope (`_global`)

- Pass `global: true` to `memory_append` only for durable, cross-project developer preferences (language, style, environment invariants).
- Keep repository-specific decisions in the project scope.

## Privacy Boundary

- Never store raw session transcripts, prompt histories, full tool outputs, shell histories, secrets, API keys, tokens, or credentials.
- Record only short, distilled engineering facts.
