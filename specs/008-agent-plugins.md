# 008 — Agent plugins

- Status: `done`
- Depends on: `002, 006, 007`

## Goal

Provide non-destructive plugin/extension installers, status inspection, uninstallation, and standalone bundle export for Antigravity, Claude Code, Gemini CLI, Codex CLI, Cursor, and Command Code via `zarah plugin`.

## Invariants

From [000-constitution.md](000-constitution.md):

- All writes use `atomicfile.WritePreservingMode` so existing file permissions (such as `0600`) are preserved.
- Non-destructive merges modify only zarah-managed JSON entries or delimited Markdown/TOML blocks (`# BEGIN ZARAH MANAGED` / `# END ZARAH MANAGED`).
- Existing modified config files receive a `.zarah.bak` backup before modification.
- `--dry-run` performs zero filesystem mutations.
- Hook command strings quote binary paths containing spaces safely.

## Behavior

### Supported tools and scopes (`zarah/internal/plugins/types.go`, `manager.go`)

- `Tool`: `antigravity`, `claude`, `gemini`, `codex`, `cursor`, and `commandcode` (alias `command-code` accepted by `ParseTool`).
- `Scope`: `user` (default) or `workspace`.
- `ResolveBinaryPath(override string)`: checks explicit `--bin` override, then `PATH`, then `os.Executable()` (symlink-resolved).
- `DetectInstalled(tool Tool, homeDir string)`: checks tool config directory/file or binary presence in `PATH`.
- `Status(scope Scope, homeDir, projectDir string) ([]ToolStatus, error)`.
- `Install`, `InstallAll(opts, forceAll)`, `Uninstall`, `UninstallAll`, and `Export(tool, outDir, binPath, version)`.

### Templates and non-destructive merge helpers (`templates.go`, `merge.go`)

- Renders shared persistent memory rule (`RenderPlainRule`), Cursor `.mdc` rule (`RenderCursorMDC`), Codex TOML block (`RenderCodexTOMLBlock`), and Agent Skill markdown (`RenderSkillMarkdown`) covering `memory_get_state`, `memory_append`, `memory_search`, `memory_forget`, and `memory_handoff`.
- Idempotent JSON merge/unmerge for MCP servers and hooks, plus delimited managed-block merge/unmerge for Markdown and TOML files.

### Tool adapters

- `antigravity.go`: installs plugin bundle, `mcp_config.json` entry, rules, and skill under `~/.gemini/config/plugins/zarah/` (or workspace).
- `claude.go`: merges MCP and hooks into Claude config and installs rule/skill without overwriting user settings.
- `gemini.go`: installs Gemini CLI extension manifest, MCP config, hooks, and context file.
- `codex.go`: merges delimited TOML block (`TOMLBeginMarker`) into `~/.codex/config.toml` and rule block into `AGENTS.md`.
- `cursor.go`: merges MCP config and installs `.mdc` rule under `.cursor/rules/`.
- `commandcode.go`: installs Command Code plugin bundle conforming to `https://agent-plugins.org/schemas/1.0.0/plugin.schema.json`, merges settings, and supports export/uninstall.

### CLI (`zarah/internal/cli/cmd_plugin.go`)

- `zarah plugin list [--scope user|workspace] [--project <dir>] [--json]`
- `zarah plugin install <tool|all> [--scope user|workspace] [--project <dir>] [--bin <path>] [--force-all] [--dry-run] [--json]`
- `zarah plugin uninstall <tool|all> [--scope user|workspace] [--project <dir>] [--dry-run] [--json]`
- `zarah plugin export --tool <tool> --out <dir> [--bin <path>] [--json]`

## Acceptance

- `zarah/internal/plugins/merge_test.go`: `TestParseToolScopeAndDetect`, `TestWriteManagedFileBackupAndDryRun`, `TestJSONMCPAndHooksMergeIdempotentAndUninstall`, `TestManagedBlockTOMLAndMarkdown`.
- `zarah/internal/plugins/templates_test.go`: `TestTemplatesContentAndInvariants`, `TestPluginTemplatesIncludeMemoryHandoff`.
- `zarah/internal/plugins/plugins_test.go`: `TestAntigravityInstallAndUninstallIsolated`, `TestGeminiExtensionInstallAndUninstall`, `TestClaudeMergeIdempotentBackupAndUninstall`, `TestCodexManagedBlockMergeIdempotentAndUninstall`, `TestCursorMergeAndMDCInstallAndUninstall`, `TestDryRunMakesNoFilesystemChanges`, `TestExportClaudeAndAntigravityBundles`, `TestInstallAllRespectsDetectionAndForceAll`, `TestMergePreservesFileMode0600`, `TestHookCommandQuotesBinPathWithSpaces`, `TestCommandCodeInstallMergeExportAndUninstall`.
- `zarah/internal/cli/cmd_plugin_test.go`: `TestPluginCommandsEndToEnd`, `TestPluginCommandValidation`.
- Checkpoint: run `./target/debug/zarah plugin list --json` and verify all 6 supported tools are reported.

## Out of scope

- Repository seeding (`009`).
- Handoff tool implementation (`010`).
- Plugin diagnostics integration (`014`).

## Tasks

- [x] 008.1 Implement plugin types, detection, and manager — add `types.go` and `manager.go` covering all 6 tools and scopes.
- [x] 008.2 Implement templates and merge helpers — add `templates.go`, `merge.go`, `templates_test.go`, and `merge_test.go` with `.zarah.bak` backups and mode preservation.
- [x] 008.3 Implement Antigravity, Claude, and Gemini adapters — add `antigravity.go`, `claude.go`, and `gemini.go`.
- [x] 008.4 Implement Codex, Cursor, and Command Code adapters — add `codex.go`, `cursor.go`, and `commandcode.go` plus `plugins_test.go`.
- [x] 008.5 Wire `zarah plugin` CLI subcommands — add `zarah/internal/cli/cmd_plugin.go` and `cmd_plugin_test.go`.
