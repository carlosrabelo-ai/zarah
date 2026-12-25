# 006 — MCP stdio server

- Status: `done`
- Depends on: `002, 005`

## Goal

Provide a newline-delimited JSON-RPC 2.0 MCP server over `stdio` (`zarah mcp`) exposing `memory_get_state`, `memory_append`, `memory_search`, and `memory_forget` with strict schema validation and an extensible tool registry.

## Invariants

From [000-constitution.md](000-constitution.md):

- `stdout` carries exclusively valid newline-delimited JSON-RPC 2.0 responses; diagnostics and errors go only to `stderr`.
- Maximum inbound JSON-RPC line length is `1048576` bytes (`ErrLineTooLong`).
- Tool argument decoders enforce `DisallowUnknownFields()`.
- Domain and argument validation failures return MCP tool results with `isError: true` (never JSON-RPC internal error `-32603`).
- `memory_append` never accepts `RETRACT` directly; retraction goes through `memory_forget`.
- Supports an extensible tool registry so `memory_handoff` registers cleanly in `010`.

## Behavior

### Protocol layer (`zarah/internal/mcp/protocol.go`)

- `ProtocolVersion = "2024-11-05"`.
- `ReadLine(r *bufio.Reader) ([]byte, error)`: bounded read returning `ErrLineTooLong` beyond 1 MiB.
- `ParseRequest(line []byte) (Request, *RPCError)`: validates JSON-RPC `2.0`, distinguishes notifications (no `id`), returns standard error codes (`-32700`, `-32600`, `-32601`, `-32602`).
- `WriteResponse(w io.Writer, resp Response) error`: serializes single-line JSON terminated by `\n`.

### Server lifecycle and built-in tools (`server.go`, `tools.go`, `tools_schemas.go`)

- Handles `initialize`, `notifications/initialized`, `ping`, `tools/list`, and `tools/call`.
- Built-in tools (all with `"additionalProperties": false`):
  1. `memory_get_state`: optional `project_path`, `repo_id`, `include_global` (default `true`). Returns project `state.md` and optional `_global/state.md`.
  2. `memory_append`: required `type` (`DECISION|WIP|NEXT|DEAD_END`), `content` (`1..1024` bytes); optional `tags` (max 8), `supersedes` (UUIDv7), `expires_at` (`YYYY-MM-DD`, `<N>d`, or RFC 3339 UTC), `project_path`, `repo_id`, `global` (default `false`). Updates index and triggers optional `OnAppend` hook (used by spool wiring in `011`).
  3. `memory_search`: required `query`; optional `project_path`, `repo_id`, `all_projects` (default `false`), `types`, `tags` (max 8, lowercase AND), `since`, `until`, `raw` (default `false`), `limit` (`1..50`, default `10`). Auto-rebuilds missing `index.db`.
  4. `memory_forget`: required `event_id` (UUIDv7); optional `reason` (max `1024` bytes), `project_path`, `repo_id`, `global` (default `false`). Appends a `RETRACT` event, updates index, and triggers optional `OnAppend`.
- `Server.RegisterTool(...)` allows higher-level packages (`handoff` in `010`) to register additional tools on the same MCP server instance.

### CLI (`zarah/internal/cli/cmd_mcp.go`)

- `zarah mcp [--project <dir>] [--repo-id <id>]`: launches the MCP stdio server bound to the configured store/index, wires `handoff.RegisterMCPTool` (`010`), and wires sync/spool hooks when enabled (`011`).

## Acceptance

- `zarah/internal/mcp/protocol_test.go`: `TestParseRequestValidAndNotifications`, `TestParseRequestErrors`, `TestReadLineAndMaxLineLimit`, `TestWriteResponseNewlineDelimited`.
- `zarah/internal/mcp/mcp_test.go`: `TestInitializeAndPingAndInitializedNotification`, `TestToolsListReturnsExactThreeSchemas`, `TestMemoryGetStateMissingAndPopulated`, `TestMemoryAppendDedupAndOnAppendHook`, `TestMemoryAppendValidationReturnsIsError`, `TestMemorySearchAutoRebuildsMissingIndex`, `TestJSONRPCErrorCodes`, `TestStdoutContainsOnlyValidJSONRPC`.
- `zarah/internal/mcp/tools_test.go`: `TestToolsListSchemas`, `TestToolHandlersEndToEnd`, `TestMCPMemoryForgetAndExpiresAt`, `TestMCPSearchTagSinceUntilRaw`.
- `zarah/internal/cli/cmd_mcp_test.go`: `TestMCPCommandPipeSmoke`, `TestMCPCommandValidation`.
- Checkpoint: pipe `initialize` and `tools/list` JSON-RPC lines into `./target/debug/zarah mcp` and verify valid NDJSON responses on `stdout`.

## Out of scope

- Lifecycle hooks (`007`) and plugin installers (`008`).
- `memory_handoff` registration (`010`).
- Offline spool enqueue wiring (`011`).

## Tasks

- [x] 006.1 Implement JSON-RPC 2.0 protocol codec — add `zarah/internal/mcp/protocol.go` and `protocol_test.go` with 1 MiB line bounds and error codes.
- [x] 006.2 Implement strict MCP tool schemas — add `zarah/internal/mcp/tools_schemas.go` defining `memory_get_state`, `memory_append` (`expires_at`), `memory_search` (`tags`, `since`, `until`, `raw`), and `memory_forget`.
- [x] 006.3 Implement MCP server and tool handlers — add `server.go`, `tools.go`, `mcp_test.go`, and `tools_test.go` enforcing `DisallowUnknownFields()`, `isError: true` validation, and `OnAppend`.
- [x] 006.4 Wire `zarah mcp` CLI command — add `zarah/internal/cli/cmd_mcp.go` and `cmd_mcp_test.go`.
