# MCP, Hooks, and Plugins Guide

This guide covers automated plugin installation, manual configuration snippets for supported coding agents, cross-agent handoffs, and troubleshooting.

## Automated Plugin Setup

`zarah plugin` installs isolated bundles or non-destructively merges managed entries (creating backups before edits and preserving unrelated user settings):

```bash
# Inspect detected tools and installation status
zarah plugin list

# Install for a single tool or every detected tool
zarah plugin install antigravity
zarah plugin install claude
zarah plugin install gemini
zarah plugin install codex
zarah plugin install cursor
zarah plugin install all

# Preview changes without touching disk
zarah plugin install claude --dry-run

# Export a standalone shareable bundle
zarah plugin export antigravity --out ./zarah-antigravity-plugin
zarah plugin export claude --out ./zarah-claude-plugin

# Remove only zarah-managed entries
zarah plugin uninstall cursor
```

Supported scopes are `--scope user` (default) and `--scope project` where applicable.

## Manual Configuration Reference

### Antigravity

Isolated plugin bundle layout under `~/.gemini/config/plugins/zarah/` (or `<repo>/.agents/`):

```json
{
  "mcpServers": {
    "zarah": {
      "command": "/usr/bin/zarah",
      "args": ["mcp"]
    }
  }
}
```

Hook command using strict protojson output:

```bash
zarah hook session-start --format antigravity
zarah hook session-end --format antigravity
```

### Claude Code

Merge into `~/.claude/settings.json` (or `.claude/settings.json`):

```json
{
  "mcpServers": {
    "zarah": {
      "command": "/usr/bin/zarah",
      "args": ["mcp"]
    }
  },
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/zarah hook session-start --format claude"
          }
        ]
      }
    ],
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/zarah hook session-end --format claude"
          }
        ]
      }
    ]
  }
}
```

### OpenAI Codex CLI

Add a managed block to `~/.codex/config.toml`:

```toml
[mcp_servers.zarah]
command = "/usr/bin/zarah"
args = ["mcp"]
```

### Gemini CLI

Extension layout under `~/.gemini/extensions/zarah/` with `gemini-extension.json`, `GEMINI.md`, and `mcpServers.zarah` pointing to `["mcp"]`.

### Cursor

Merge `mcpServers.zarah` into `~/.cursor/mcp.json` (or `.cursor/mcp.json`) and keep rule file `.cursor/rules/zarah-memory.mdc` with `alwaysApply: true`.

## MCP Tools

`zarah mcp` exposes four tools over newline-delimited JSON-RPC 2.0 `stdio`:

- `memory_get_state`: returns compacted `state.md` (and `_global` profile when `include_global` is true).
- `memory_append`: records a typed event (`DECISION`, `WIP`, `NEXT`, `DEAD_END`) with deterministic deduplication and compaction. Pass `global: true` to write to `_global`.
- `memory_search`: queries SQLite FTS5 with BM25 ranking and optional `repo_id`, `all_projects`, `types`, and `limit` filters.
- `memory_handoff`: writes, reads, or clears the single-slot `handoff.md` snapshot (`action`: `"write"`, `"read"`, `"clear"`).

## Cross-Agent Handoff Workflow

When switching from one coding agent to another mid-task:

1. From the outgoing agent (or CLI), capture a bounded snapshot:

```bash
zarah handoff write --agent claude-code --summary "Refactoring auth cookies" --next "Run TestCookieExpiry"
```

2. Or rely on `session-end` hooks, which automatically refresh `handoff.md` whenever active `WIP`/`NEXT` items or dirty Git file paths exist (recording only paths, never diffs or file contents).
3. When the next agent launches `session-start`, zarah injects the `<!-- zarah:handoff ... -->` block once and atomically marks `consumed: true`, preventing stale handoffs from looping.
4. Inspect or discard manually at any time:

```bash
zarah handoff show --json
zarah handoff clear
```

## Troubleshooting

### MCP stdout purity

`zarah mcp` reserves `stdout` strictly for newline-delimited JSON-RPC 2.0 frames. Diagnostics and warnings are always emitted to `stderr`. Never wrap `zarah mcp` in a shell script that prints banners or logs to `stdout`.

### Offline spool retention

When `sync.enabled: true` and the server is unreachable, times out, returns `5xx`, or returns `401 Unauthorized`, zarah retains every pending `<uuidv7>.json` file in `<data-dir>/spool/`. Run `zarah spool status --json` to inspect `pending`, `corrupt`, and `rejected` counts, and run `zarah sync` once connectivity is restored. Corrupt JSON files are quarantined to `spool/corrupt/` instead of blocking the queue.

### Rebuilding the SQLite FTS5 index

`index.db` is strictly derived from Markdown files on disk. If searches appear stale or `index.db` is corrupted, rebuild it safely at any time:

```bash
zarah reindex --full
```

### Antigravity strict protojson output

Always configure Antigravity hooks with `--format antigravity` so `session-start` and `session-end` emit strict JSON conforming to Antigravity's hook response schema. When testing `zarah hook session-start` manually in a terminal, pipe empty input (`< /dev/null` or `echo '{}' | ...`) so stdin reaches EOF immediately.
