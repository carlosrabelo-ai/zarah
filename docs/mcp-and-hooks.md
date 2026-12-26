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
zarah plugin install commandcode
zarah plugin install all

# Preview changes without touching disk
zarah plugin install claude --dry-run

# Export a standalone shareable bundle
zarah plugin export --tool antigravity --out ./zarah-antigravity-plugin
zarah plugin export --tool claude --out ./zarah-claude-plugin
zarah plugin export --tool commandcode --out ./zarah-commandcode-plugin

# Remove only zarah-managed entries
zarah plugin uninstall cursor
```

Supported scopes are `--scope user` (default) and `--scope workspace` where applicable.

In an interactive terminal without `--bin`, `zarah plugin install` lists detected `zarah` executables (from `PATH`, `/usr/local/bin/zarah`, `~/.local/bin/zarah`, `/usr/bin/zarah`, and the running binary) plus `"zarah"` (resolved via `PATH`) and prompts you to confirm or enter a custom path. Pass `--bin <path|zarah>`, `--yes`, or `--json` to skip the prompt in scripts and CI.

## Manual Configuration Reference

### Antigravity

Isolated plugin bundle layout under `~/.gemini/config/plugins/zarah/` (or `<project>/.agents/plugins/zarah/`).

`mcp_config.json`:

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

`hooks.json`:

```json
{
  "zarah-memory": {
    "SessionStart": [
      {
        "type": "command",
        "command": "/usr/bin/zarah hook session-start --format antigravity",
        "timeout": 5
      }
    ],
    "Stop": [
      {
        "type": "command",
        "command": "/usr/bin/zarah hook session-end --format antigravity",
        "timeout": 5
      }
    ]
  }
}
```

### Claude Code

Merge `mcpServers.zarah` into `~/.claude.json` (or `<project>/.mcp.json`):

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

Merge hooks into `~/.claude/settings.json` (or `<project>/.claude/settings.json`) using `"Stop"` (not `"SessionEnd"`) with `"timeout": 5`:

```json
{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/zarah hook session-start --format claude",
            "timeout": 5
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/zarah hook session-end --format claude",
            "timeout": 5
          }
        ]
      }
    ]
  }
}
```

### OpenAI Codex CLI

Add managed blocks to `~/.codex/config.toml` (or `<project>/.codex/config.toml`):

```toml
# BEGIN ZARAH MANAGED
[mcp_servers.zarah]
command = "/usr/bin/zarah"
args = ["mcp"]
# END ZARAH MANAGED
```

And to `~/.codex/AGENTS.md` (or `<project>/AGENTS.md`):

```markdown
<!-- BEGIN ZARAH MANAGED -->
# zarah Persistent Memory

Use `memory_get_state`, `memory_search`, `memory_append`, `memory_forget`, and `memory_handoff`.
Never store raw transcripts, prompt histories, tool outputs, or secrets.
<!-- END ZARAH MANAGED -->
```

### Gemini CLI

Extension layout under `~/.gemini/extensions/zarah/` (or `<project>/.gemini/extensions/zarah/`) with `gemini-extension.json`, `GEMINI.md`, and `hooks/hooks.json`:

```json
{
  "hooks": {
    "SessionStart": [
      {
        "type": "command",
        "command": "/usr/bin/zarah hook session-start --format claude",
        "timeout": 5
      }
    ],
    "SessionEnd": [
      {
        "type": "command",
        "command": "/usr/bin/zarah hook session-end --format claude",
        "timeout": 5
      }
    ]
  }
}
```

### Cursor

Merge `mcpServers.zarah` into `~/.cursor/mcp.json` (or `<project>/.cursor/mcp.json`), keep rule file `rules/zarah-memory.mdc` with `alwaysApply: true`, and merge hooks into `~/.cursor/hooks.json` (or `<project>/.cursor/hooks.json`):

```json
{
  "version": 1,
  "hooks": {
    "sessionStart": [
      {
        "command": "/usr/bin/zarah hook session-start --format text",
        "timeout": 5
      }
    ],
    "stop": [
      {
        "command": "/usr/bin/zarah hook session-end --format text",
        "timeout": 5
      }
    ]
  }
}
```

### Command Code

User scope installs an Agent Plugins 1.0.0 bundle under `~/.commandcode/plugins/zarah/` (`plugin.json`, `mcp.json`, and `skills/zarah-memory/SKILL.md`), or install an exported bundle via `cmd plugins add ./zarah-commandcode-plugin`:

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
  "name": "zarah",
  "version": "0.1.0-dev",
  "description": "Persistent file-first Markdown memory with zero-LLM compaction, FTS5 search, and cross-project _global profiles."
}
```

The bundled `mcp.json` conforms to the Agent Plugins 1.0.0 MCP schema (`command` uses bare `"zarah"` resolved via `PATH` because Agent Plugins 1.0.0 forbids absolute paths, and `cwd` is intentionally omitted because portable plugin manifests restrict `cwd` to `${PLUGIN_ROOT}`/`${PLUGIN_DATA}`):

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json",
  "mcpServers": {
    "zarah": {
      "type": "stdio",
      "command": "zarah",
      "args": ["mcp"]
    }
  }
}
```

Merge hooks into `~/.commandcode/settings.json` (or `<project>/.commandcode/settings.json`) using `SessionStart` and `Stop` with `"timeout": 5` and `--format claude`. Hooks and all other plugins (plus Command Code workspace `<project>/.mcp.json`) use the executable selected via `--bin`, the interactive prompt, or auto-detection. In workspace scope, `mcpServers.zarah` is merged into `<project>/.mcp.json` and the skill is written to `<project>/.commandcode/skills/zarah-memory/SKILL.md`.

## MCP Tools

`zarah mcp` exposes five tools over newline-delimited JSON-RPC 2.0 `stdio`:

- `memory_get_state`: returns compacted `state.md` (and `_global` profile when `include_global` is true).
- `memory_append`: records a typed event (`DECISION`, `WIP`, `NEXT`, `DEAD_END`) with deterministic deduplication and compaction. Optional parameters: `tags` (up to 8 lowercase tags), `supersedes` (UUIDv7), `expires_at` (`YYYY-MM-DD`, `<N>d` between `1` and `3650`, or RFC3339 UTC timestamp), `project_path`, `repo_id`, and `global: true` to write to `_global`.
- `memory_forget`: logically retracts an active event via an append-only `RETRACT` record. Requires `event_id` (UUIDv7); optional parameters: `reason` (up to 1,024 bytes), `project_path`, `repo_id`, and `global: true`.
- `memory_search`: queries SQLite FTS5 with BM25 ranking combined with deterministic recency decay and active-state boosting by default. Optional parameters: `project_path`, `repo_id`, `all_projects`, `types`, `tags` (exact lowercase AND match), `since` and `until` (inclusive `YYYY-MM-DD` or RFC3339 UTC bounds), `raw` (`true` disables decay and returns pure BM25 order), and `limit` (`1`–`50`, default `10`).
- `memory_handoff`: writes, reads, or clears the single-slot `handoff.md` snapshot (`action`: `"write"`, `"read"`, `"clear"`).

Example tool arguments:

```json
{
  "memory_append": {
    "type": "DECISION",
    "content": "Temporary compatibility shim during migration",
    "tags": ["migration"],
    "expires_at": "7d"
  },
  "memory_forget": {
    "event_id": "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f",
    "reason": "Superseded by new design",
    "global": false
  },
  "memory_search": {
    "query": "sqlite",
    "tags": ["sqlite", "arch"],
    "since": "2026-01-01",
    "until": "2026-12-31",
    "raw": false,
    "limit": 10
  }
}
```

## Cross-Agent Handoff Workflow

When switching from one coding agent to another mid-task:

1. From the outgoing agent (or CLI), capture a bounded snapshot:

```bash
zarah handoff write --agent claude-code --summary "Refactoring auth cookies" --next "Run TestCookieExpiry"
```

2. Or rely on `session-end` hooks, which automatically refresh `handoff.md` whenever active `WIP`/`NEXT` items or dirty Git file paths exist (recording only paths, never diffs or file contents).
3. When the next agent launches `session-start`, zarah injects the `<!-- zarah:handoff ... -->` block once and atomically marks `consumed: true`; with sync enabled, that consumed state is pushed to the server, preventing stale handoffs from looping.
4. Inspect or discard manually at any time (`clear` also overwrites the remote slot with a consumed tombstone when sync is enabled):

```bash
zarah handoff show --json
zarah handoff clear
```

## Troubleshooting

### MCP stdout purity

`zarah mcp` reserves `stdout` strictly for newline-delimited JSON-RPC 2.0 frames. Diagnostics and warnings are always emitted to `stderr`. Never wrap `zarah mcp` in a shell script that prints banners or logs to `stdout`.

### MCP Workspace Resolution

When a tool call omits `project_path` and `repo_id` (and `global` / `all_projects` are false), `zarah mcp` resolves the target repository in strict order:

1. Explicit `project_path` or `repo_id` tool arguments (explicit `project_path` pointing at a zarah plugin directory is rejected).
2. Server startup defaults (`zarah mcp --repo-id <id>` or `zarah mcp --project <dir>`).
3. MCP Client Roots (`roots/list` when the client advertises `capabilities.roots`, refreshed on `notifications/roots/list_changed`, or `initialize.params` `workspaceFolders`/`rootUri`/`rootPath`). Multiple roots mapping to distinct repositories return an explicit `isError: true` ambiguity error.
4. Workspace environment variables (`ZARAH_PROJECT_DIR`, `CLAUDE_PROJECT_DIR`, `COMMANDCODE_WORKSPACE`, `COMMANDCODE_PROJECT_DIR`, `WORKSPACE_FOLDER`, `CURSOR_WORKSPACE_DIR`, `GEMINI_WORKSPACE_DIR`, `ANTIGRAVITY_WORKSPACE`, `INIT_CWD`).
5. Validated process CWD (rejected if it is a zarah plugin install directory, inside `data_dir`, `$HOME`, `/`, system temp root, or has no `.git`/`.zarah-id` anchor).
6. Inherited `PWD` fallback (validated with the same anchor and safety checks as CWD, for hosts that `chdir` into `${PLUGIN_ROOT}`).

If none of these yield a unique repository, the tool returns `isError: true` asking explicitly for `project_path` or `repo_id` instead of silently writing under the plugin directory.

### Offline spool retention

When `sync.enabled: true` and the server is unreachable, times out, returns `5xx`, or returns `401 Unauthorized`, zarah retains every pending `<uuidv7>.json` file in `<data-dir>/spool/`. Run `zarah spool status --json` to inspect `pending`, `corrupt`, and `rejected` counts, and run `zarah sync` once connectivity is restored. Corrupt JSON files are quarantined to `spool/corrupt/` instead of blocking the queue.

### Rebuilding the SQLite FTS5 index

`index.db` is strictly derived from Markdown files on disk. If searches appear stale or `index.db` is corrupted, rebuild it safely at any time:

```bash
zarah reindex --full
```

### Antigravity strict protojson output

Always configure Antigravity hooks with `--format antigravity` so `session-start` and `session-end` emit strict JSON conforming to Antigravity's hook response schema. When testing `zarah hook session-start` manually in a terminal, pipe empty input (`< /dev/null` or `echo '{}' | ...`) so stdin reaches EOF immediately.
