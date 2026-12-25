# 008 — Agent plugins

- Status: `done`
- Depends on: `006, 007`

## Goal

Install, uninstall, inspect, and export ready-to-use zarah MCP, lifecycle hook, rule, and skill plugin bundles for Antigravity, Claude Code, Gemini CLI, Codex CLI, and Cursor via `zarah plugin`.

## Invariants

From [000-constitution.md](000-constitution.md):

- Uses Go standard library only (`encoding/json`, `os`, `path/filepath`, `strings`, `bytes`); no external TOML or plugin SDK dependencies.
- Config updates are strictly non-destructive: existing MCP servers, hooks, settings, and unrelated prose are preserved.
- Before modifying any pre-existing user configuration file, create a one-time `<file>.zarah.bak` backup (never overwrite an existing `.zarah.bak`).
- All file writes are atomic (`tmp` → `fsync` → `close` → `rename`).
- Antigravity integration is isolated exclusively under the plugin directory (`~/.gemini/config/plugins/zarah/` or `<project>/.agents/plugins/zarah/`); zarah **never** reads or writes `~/.gemini/config/config.json`.
- `plugin.json` for Antigravity emits only documented top-level fields (`name`, `displayName`, `description`, `version`, `suggestedPrompts`); no unknown top-level keys.
- Bundled rules and skills guide agents to use the 3 core MCP tools (`memory_get_state`, `memory_append`, `memory_search`), respect the `_global` developer profile scope, and enforce the privacy boundary (no raw transcripts, secrets, or credentials). (`memory_handoff` guidance is added to the templates in `010`.)
- Double-installing (`install` twice) is idempotent and produces zero duplicate entries; `uninstall` removes only zarah-owned files/entries and leaves unrelated user configuration intact.

## Behavior

### Go package (`zarah/internal/plugins/`)

```go
package plugins

type Tool string

const (
	ToolAntigravity Tool = "antigravity"
	ToolClaude      Tool = "claude"
	ToolGemini      Tool = "gemini"
	ToolCodex       Tool = "codex"
	ToolCursor      Tool = "cursor"
	ToolCommandCode Tool = "commandcode"
)

type Scope string

const (
	ScopeUser      Scope = "user"
	ScopeWorkspace Scope = "workspace"
)

type InstallOptions struct {
	Tool       Tool
	Scope      Scope
	HomeDir    string
	ProjectDir string
	BinPath    string // resolved via ResolveBinaryPath if empty
	Version    string
	DryRun     bool
}

type FileChange struct {
	Path   string `json:"path"`
	Action string `json:"action"` // "created", "updated", "removed", "unchanged", "backed_up"
}

type InstallReport struct {
	Tool    Tool         `json:"tool"`
	Scope   Scope        `json:"scope"`
	Changes []FileChange `json:"changes"`
}

type ToolStatus struct {
	Tool      Tool     `json:"tool"`
	Detected  bool     `json:"detected"`
	Installed bool     `json:"installed"`
	Paths     []string `json:"paths,omitempty"`
}

func AllTools() []Tool
func ParseTool(raw string) (Tool, error)
func ResolveBinaryPath(override string) (string, error)
func DetectInstalled(tool Tool, homeDir string) bool
func Status(scope Scope, homeDir, projectDir string) ([]ToolStatus, error)
func Install(opts InstallOptions) (InstallReport, error)
func Uninstall(opts InstallOptions) (InstallReport, error)
func Export(tool Tool, outDir, binPath, version string) (InstallReport, error)
```

#### Binary resolution (`ResolveBinaryPath`)

1. If `override != ""`, verify it is non-empty and return `filepath.Abs(override)`.
2. Else look up `exec.LookPath("zarah")`.
3. Else fall back to `os.Executable()` resolved with `filepath.EvalSymlinks`.
4. Return error `unable to resolve zarah binary path; pass --bin <path>` if resolution fails.

#### Tool detection (`DetectInstalled`)

| Tool | Detection signal |
| --- | --- |
| `antigravity` | `<home>/.gemini/config` exists OR `antigravity`/`agy` in `PATH` |
| `claude` | `<home>/.claude` or `<home>/.claude.json` exists OR `claude` in `PATH` |
| `gemini` | `<home>/.gemini` exists OR `gemini` in `PATH` |
| `codex` | `<home>/.codex` exists OR `codex` in `PATH` |
| `cursor` | `<home>/.cursor` exists OR `cursor` in `PATH` |
| `commandcode` | `<home>/.commandcode` exists OR `commandcode` in `PATH` |

#### Managed marker helpers

- **JSON merge**: merges `"zarah"` under `mcpServers` without modifying sibling keys; removes/replaces hook groups containing `"zarah hook"` while preserving all other hook entries.
- **TOML managed block** (Codex): inserts, replaces, or removes the delimited block `# BEGIN ZARAH MANAGED` .. `# END ZARAH MANAGED`.
- **Markdown managed block** (Codex `AGENTS.md`): inserts, replaces, or removes `<!-- BEGIN ZARAH MANAGED -->` .. `<!-- END ZARAH MANAGED -->`.

### Generated bundles & target paths

All hook commands set timeout `5` seconds and invoke `<bin> hook session-start` / `<bin> hook session-end` with the tool's required output format flag from `007`.

#### 1. Antigravity (`antigravity`)

- User root: `<home>/.gemini/config/plugins/zarah/`
- Workspace root: `<project>/.agents/plugins/zarah/`
- Files written:
  - `plugin.json`:
    ```json
    {
      "name": "zarah",
      "displayName": "zarah Memory",
      "description": "Persistent file-first Markdown memory with zero-LLM compaction, FTS5 search, and cross-project _global profiles.",
      "version": "<version>",
      "suggestedPrompts": [
        "Load the current project and global memory state before making changes",
        "Search project memory for past architecture decisions and dead ends",
        "Record the key decision we just made in zarah memory"
      ]
    }
    ```
  - `mcp_config.json`: `{"mcpServers":{"zarah":{"command":"<bin>","args":["mcp"]}}}`
  - `hooks.json`:
    ```json
    {
      "zarah-memory": {
        "SessionStart": [
          {
            "type": "command",
            "command": "<bin> hook session-start --format antigravity",
            "timeout": 5
          }
        ],
        "Stop": [
          {
            "type": "command",
            "command": "<bin> hook session-end --format antigravity",
            "timeout": 5
          }
        ]
      }
    }
    ```
  - `rules/AGENTS.md`: plain Markdown (no YAML frontmatter) guiding the agent to read memory via `memory_get_state` / `memory_search`, record distilled `DECISION`/`WIP`/`NEXT`/`DEAD_END` items (and `_global` preferences) via `memory_append`, and never store transcripts or secrets.
  - `skills/zarah-memory/SKILL.md`: concise skill with YAML frontmatter (`name: zarah-memory`, `description: ...`) documenting the 3 core MCP tools, `_global` usage, and privacy rules.
- `Uninstall`: removes the isolated `zarah/` plugin directory cleanly.

#### 2. Claude Code (`claude`)

- User scope:
  - Merges `mcpServers.zarah` (`{"command":"<bin>","args":["mcp"]}`) into `<home>/.claude.json`.
  - Merges `hooks.SessionStart` (`<bin> hook session-start --format claude`, timeout `5`) and `hooks.Stop` (`<bin> hook session-end --format claude`, timeout `5`) into `<home>/.claude/settings.json`.
  - Writes `<home>/.claude/skills/zarah-memory/SKILL.md`.
- Workspace scope:
  - Merges `mcpServers.zarah` into `<project>/.mcp.json`.
  - Merges `hooks.SessionStart` and `hooks.Stop` into `<project>/.claude/settings.json`.
  - Writes `<project>/.claude/skills/zarah-memory/SKILL.md`.
- `Export`: writes a self-contained Claude Code plugin directory at `<outDir>/`:
  - `.claude-plugin/plugin.json` (`name: "zarah"`, `version`, `description`)
  - `.mcp.json`
  - `hooks/hooks.json`
  - `skills/zarah-memory/SKILL.md`

#### 3. Gemini CLI (`gemini`)

- User root: `<home>/.gemini/extensions/zarah/`
- Workspace root: `<project>/.gemini/extensions/zarah/`
- Files written:
  - `gemini-extension.json`: `{"name":"zarah","version":"<version>","description":"Persistent file-first Markdown memory for coding agents.","mcpServers":{"zarah":{"command":"<bin>","args":["mcp"]}},"contextFileName":"GEMINI.md"}`
  - `hooks/hooks.json`: `SessionStart` (`<bin> hook session-start --format claude`, timeout `5`) and `SessionEnd` (`<bin> hook session-end --format claude`, timeout `5`).
  - `GEMINI.md`: concise usage and privacy rules for the 3 core MCP tools and `_global`.

#### 4. Codex CLI (`codex`)

- User scope: `<home>/.codex/config.toml` and `<home>/.codex/AGENTS.md`.
- Workspace scope: `<project>/.codex/config.toml` and `<project>/AGENTS.md`.
- Managed TOML block:
  ```toml
  # BEGIN ZARAH MANAGED
  [mcp_servers.zarah]
  command = "<bin>"
  args = ["mcp"]
  # END ZARAH MANAGED
  ```
- Managed Markdown block inside `AGENTS.md`: concise instructions for `memory_get_state`, `memory_append`, `memory_search`, `_global`, and the privacy boundary.
- `Uninstall`: removes only the `# BEGIN ZARAH MANAGED`..`# END ZARAH MANAGED` and `<!-- BEGIN ZARAH MANAGED -->`..`<!-- END ZARAH MANAGED -->` blocks (leaves empty file untouched if user had other content; deletes file only if created exclusively by zarah and now empty).

#### 5. Cursor (`cursor`)

- User scope: `<home>/.cursor/mcp.json`, `<home>/.cursor/hooks.json`, `<home>/.cursor/rules/zarah-memory.mdc`.
- Workspace scope: `<project>/.cursor/mcp.json`, `<project>/.cursor/hooks.json`, `<project>/.cursor/rules/zarah-memory.mdc`.
- Merges `mcpServers.zarah` (`{"command":"<bin>","args":["mcp"]}`) into `mcp.json`.
- Merges `hooks.sessionStart` (`<bin> hook session-start --format text`, timeout `5`) and `hooks.stop` (`<bin> hook session-end --format text`, timeout `5`) into `hooks.json` (preserving `"version": 1` and existing hook arrays).
- Writes `rules/zarah-memory.mdc` with Cursor MDC frontmatter (`description`, `alwaysApply: true`) covering the 3 core MCP tools and `_global`.

#### 6. Command Code (`commandcode`, alias `command-code`)

- User scope: writes an isolated Agent Plugins 1.0.0 bundle under `<home>/.commandcode/plugins/zarah/` (`plugin.json` with closed schema `$schema`, `name`, `version`, `description`; `mcp.json`; `skills/zarah-memory/SKILL.md`) and merges `hooks.SessionStart` / `hooks.Stop` (`--format claude`, timeout `5`) into `<home>/.commandcode/settings.json` (with `.zarah.bak` backup and mode preservation).
- Workspace scope: merges `mcpServers.zarah` into `<project>/.mcp.json`, merges `hooks.SessionStart` / `hooks.Stop` into `<project>/.commandcode/settings.json`, and writes `<project>/.commandcode/skills/zarah-memory/SKILL.md`.
- `Export`: writes the standalone Agent Plugins 1.0.0 bundle (`plugin.json`, `mcp.json`, `skills/zarah-memory/SKILL.md`) compatible with `cmd plugins add <dir>` and `cmd --plugin-dir <dir>`.

### CLI commands (`zarah plugin`)

```text
zarah plugin list [--scope <user|workspace>] [--project <dir>] [--json]
zarah plugin install <tool|all> [--scope <user|workspace>] [--project <dir>] [--bin <path>] [--force-all] [--dry-run] [--json]
zarah plugin uninstall <tool|all> [--scope <user|workspace>] [--project <dir>] [--dry-run] [--json]
zarah plugin export --tool <tool> --out <dir> [--bin <path>] [--json]
```

- `install all`: installs for every detected tool (`DetectInstalled == true`); with `--force-all`, installs for all 6 tools regardless of detection.
- `--dry-run` (supported on `install` and `uninstall`): computes and prints planned `FileChange` actions without modifying disk.
- `export --json`: prints JSON encoding of `InstallReport` for the exported bundle.
- Invalid `<tool>` name prints `zarah plugin: unknown tool "<val>" (expected antigravity, claude, gemini, codex, cursor, commandcode, or all)\n` to `stderr` and exits `2`.
- Invalid `--scope` prints `zarah plugin: invalid scope "<val>" (expected user or workspace)\n` to `stderr` and exits `2`.
- Exit codes: `0` success, `1` I/O/JSON parse error, `2` CLI usage/validation error.

## Acceptance

- `zarah/internal/plugins/plugins_test.go` (using `t.TempDir()` for fake `HOME` and `ProjectDir`):
  - `TestAntigravityInstallAndUninstallIsolated` (asserts exact `plugin.json` keys with no unknown top-level fields, `hooks.json` using `--format antigravity`, `rules/AGENTS.md` without frontmatter, `skills/zarah-memory/SKILL.md`, and asserts `~/.gemini/config/config.json` is never created or modified).
  - `TestClaudeMergeIdempotentBackupAndUninstall` (pre-populates sibling MCP server and unrelated hook; verifies `.zarah.bak` created once, double install creates zero duplicates, uninstall removes only zarah entries).
  - `TestGeminiExtensionInstallAndUninstall`.
  - `TestCodexManagedBlockMergeIdempotentAndUninstall` (preserves unrelated TOML and `AGENTS.md` content).
  - `TestCursorMergeAndMDCInstallAndUninstall`.
  - `TestDryRunMakesNoFilesystemChanges`.
  - `TestExportClaudeAndAntigravityBundles`.
  - `TestInstallAllRespectsDetectionAndForceAll`.
- Human-runnable checkpoint:
  - `TMP_HOME=$(mktemp -d) && make build && HOME="$TMP_HOME" ./target/debug/zarah plugin install antigravity --bin /usr/local/bin/zarah --json && HOME="$TMP_HOME" ./target/debug/zarah plugin list --json` reports `antigravity` as `"installed": true` and creates `$TMP_HOME/.gemini/config/plugins/zarah/plugin.json`.

## Out of scope

- Updating bundled rule/skill templates with `memory_handoff` guidance (`010`).
- Phase 2 offline spool and remote HTTP/REST sync (`011`, `012`).
- Optional embedded Web console (`013`).
- Publishing plugins to remote vendor marketplaces or signing packages.
- Full bilingual README and manual setup guide documentation (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 008.1 Implement shared plugin types, binary lookup, and merge helpers — add `zarah/internal/plugins/types.go` and `merge.go` (atomic writes, one-time `.zarah.bak`, JSON/TOML/Markdown managed blocks) with unit tests; verify tests pass.
- [x] 008.2 Implement shared privacy-aware rule and skill templates — add `zarah/internal/plugins/templates.go` generating rule/skill content referencing the 3 core MCP tools (`memory_get_state`, `memory_append`, `memory_search`), `_global`, and strict privacy guidance; verify template tests pass.
- [x] 008.3 Implement Antigravity and Gemini CLI bundle installers — add `zarah/internal/plugins/antigravity.go` and `gemini.go` with isolated install/uninstall/export and tests (verifying `config.json` is untouched); verify tests pass.
- [x] 008.4 Implement Claude Code, Codex CLI, and Cursor installers — add `zarah/internal/plugins/claude.go`, `codex.go`, and `cursor.go` with non-destructive merge/backup/uninstall and idempotency tests in `plugins_test.go`; verify `go test -v ./zarah/internal/plugins/...` passes.
- [x] 008.5 Implement `list`, `install`, `uninstall`, and `export` orchestration — add `zarah/internal/plugins/manager.go` supporting detection, `all`, `--force-all`, and `--dry-run` with tests; verify tests pass.
- [x] 008.6 Wire `zarah plugin` CLI commands — register `zarah plugin list|install|uninstall|export` in `zarah/internal/cli/` with CLI tests; verify checkpoint command in temp `HOME` passes.
