# 006 — MCP stdio server

- Status: `implementing`
- Depends on: `004, 005`

## Goal

Expose persistent project memory to coding agents via a newline-delimited JSON-RPC 2.0 MCP server (`zarah mcp`) over `stdio` implementing `memory_get_state`, `memory_append`, and `memory_search`.

## Invariants

From [000-constitution.md](000-constitution.md):

- `os.Stdout` emits strictly valid newline-delimited JSON-RPC 2.0 frames (one JSON object per line, terminated by `\n`). All diagnostic logs and errors go strictly to `os.Stderr`.
- No external MCP SDK dependency; implement framing and dispatch with Go's standard library (`bufio`, `encoding/json`, `io`).
- Maximum incoming JSON-RPC line length is `1048576` bytes (1 MiB).
- Tool execution reuses `internal/projectid`, `internal/memory`, and `internal/index` with identical validation, dedup, and compaction semantics.
- Missing or corrupt `index.db` automatically recovers by rebuilding from Markdown files on disk before serving `memory_search`.
- Clean EOF on `stdin` shuts down cleanly and exits `0`.

## Behavior

### Go package (`zarah/internal/mcp/`)

```go
package mcp

type OnAppendFunc func(ev memory.Event, remoteURL string) error

type Options struct {
	Version        string
	DataDir        string
	DefaultProject string
	MachineID      string
	Store          *memory.Store
	Index          *index.Index // optional; auto-opened from DataDir if nil
	OnAppend       OnAppendFunc // wired in 011 for offline spool enqueue
	Stderr         io.Writer
}

type Server struct { /* ... */ }

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type ToolHandler func(ctx context.Context, rawArgs json.RawMessage) (any, bool, error) // (payload, isError, internalErr)

func NewServer(opts Options) *Server
func (s *Server) RegisterTool(def ToolDefinition, fn ToolHandler) // used by 010 to register memory_handoff
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error
```

### Supported JSON-RPC 2.0 methods

Request and response frames declare `ID json.RawMessage` so both string IDs (e.g., `"req-1"`) and numeric IDs (e.g., `1`) round-trip verbatim; notifications (absent `id` field) emit no response.

| Method | Kind | Behavior |
| --- | --- | --- |
| `initialize` | request | Returns `protocolVersion: "2024-11-05"`, `capabilities: {"tools":{}}`, `serverInfo: {"name":"zarah","version":"<version>"}` |
| `notifications/initialized` | notification | Accepted silently with no response |
| `ping` | request | Returns `{}` |
| `tools/list` | request | Returns the 3 tool descriptors with full JSON Schemas below |
| `tools/call` | request | Dispatches `memory_get_state`, `memory_append`, or `memory_search` |

#### JSON-RPC error codes

| Code | Message | Condition |
| --- | --- | --- |
| `-32700` | `Parse error` | Malformed JSON line |
| `-32600` | `Invalid Request` | Missing `jsonrpc: "2.0"` or missing/non-string `method` |
| `-32601` | `Method not found` | Unknown JSON-RPC method |
| `-32602` | `Invalid params` | Missing/invalid `tools/call` params or unknown tool name |
| `-32603` | `Internal error` | Unexpected I/O, storage, or SQLite failure |

Note: Domain validation errors inside a recognized tool call (e.g., content > 1024 bytes, invalid event `type`, invalid tag) return a valid JSON-RPC result with `isError: true` and an explanatory message in `content[0].text` so the coding agent can self-correct.

### Tool contracts (`tools/list` & `tools/call`)

Every `tools/call` success response uses:

```json
{
  "content": [{ "type": "text", "text": "<pretty-or-compact JSON payload>" }],
  "isError": false
}
```

#### 1. `memory_get_state`

Returns the compacted `state.md` for the resolved project.

`inputSchema`:

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "project_path": {
      "type": "string",
      "description": "Absolute or relative path inside the target repository. Defaults to server working directory."
    },
    "repo_id": {
      "type": "string",
      "description": "Explicit repository ID overriding project_path resolution."
    },
    "include_global": {
      "type": "boolean",
      "default": true,
      "description": "When true, includes projects/_global/state.md if present."
    }
  }
}
```

Output payload JSON:

```json
{
  "repo_id": "zarah-3a9f12c04e8b",
  "exists": true,
  "revision": 4,
  "token_estimate": 142,
  "updated_at": "2026-12-23T15:30:00Z",
  "state_markdown": "---\nschema_version: 1\n...",
  "global_state_markdown": "---\nschema_version: 1\n...",
  "global_token_estimate": 64
}
```

When no `state.md` exists yet, returns `exists: false`, `revision: 0`, `token_estimate: 0`, `updated_at: ""`, `state_markdown: ""`, and `isError: false`. `global_state_markdown` is omitted when `include_global` is `false` or `_global/state.md` does not exist.

#### 2. `memory_append`

Records a typed distilled event with deterministic deduplication, updates `state.md` under the 1,500-token cap, upserts into SQLite FTS5, and invokes `OnAppend` (when configured and not deduplicated).

`inputSchema`:

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["type", "content"],
  "properties": {
    "type": {
      "type": "string",
      "enum": ["DECISION", "WIP", "NEXT", "DEAD_END"]
    },
    "content": {
      "type": "string",
      "minLength": 1,
      "maxLength": 1024
    },
    "tags": {
      "type": "array",
      "maxItems": 8,
      "items": { "type": "string" }
    },
    "supersedes": {
      "type": "string",
      "description": "Optional UUIDv7 of an active item replaced by this event."
    },
    "project_path": { "type": "string" },
    "repo_id": { "type": "string" },
    "global": {
      "type": "boolean",
      "default": false,
      "description": "When true, appends to reserved _global cross-project developer profile."
    }
  }
}
```

Output payload JSON:

```json
{
  "event_id": "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f",
  "repo_id": "zarah-3a9f12c04e8b",
  "deduplicated": false,
  "matched_id": "",
  "compacted": true,
  "evicted_count": 0,
  "token_estimate": 142,
  "revision": 5
}
```

#### 3. `memory_search`

Queries the derived SQLite FTS5 index over historical logs and active state.

`inputSchema`:

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["query"],
  "properties": {
    "query": { "type": "string", "minLength": 1 },
    "project_path": { "type": "string" },
    "repo_id": { "type": "string" },
    "all_projects": { "type": "boolean", "default": false },
    "types": {
      "type": "array",
      "items": { "type": "string", "enum": ["DECISION", "WIP", "NEXT", "DEAD_END"] }
    },
    "limit": { "type": "integer", "minimum": 1, "maximum": 50, "default": 10 }
  }
}
```

Output payload JSON:

```json
{
  "repo_id": "zarah-3a9f12c04e8b",
  "total": 1,
  "hits": [
    {
      "event_id": "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f",
      "repo_id": "zarah-3a9f12c04e8b",
      "type": "DECISION",
      "timestamp": "2026-12-23T15:30:00Z",
      "source_kind": "log",
      "tags": ["architecture", "sqlite"],
      "snippet": "Use modernc.org/[sqlite] for CGO_ENABLED=0 static builds.",
      "score": -2.41
    }
  ]
}
```

### CLI command (`zarah mcp`)

```text
zarah mcp [--project <dir>] [--data-dir <dir>]
```

- `--project <dir>`: Default project directory when tool arguments omit `project_path` and `repo_id` (defaults to process CWD).
- Exits `0` on clean EOF or `SIGINT`/`SIGTERM`; exits `2` on invalid flags or config error.

## Acceptance

- `zarah/internal/mcp/mcp_test.go` (using `io.Pipe` and `t.TempDir()`):
  - `TestInitializeAndPingAndInitializedNotification`.
  - `TestToolsListReturnsExactThreeSchemas`.
  - `TestMemoryGetStateMissingAndPopulated`.
  - `TestMemoryAppendDedupAndOnAppendHook`.
  - `TestMemoryAppendValidationReturnsIsError`.
  - `TestMemorySearchAutoRebuildsMissingIndex`.
  - `TestJSONRPCErrorCodes` (`-32700`, `-32600`, `-32601`, `-32602`).
  - `TestStdoutContainsOnlyValidJSONRPC`.
- Human-runnable checkpoint:
  - Pipe `initialize`, `tools/list`, `tools/call` (`memory_append`), and `tools/call` (`memory_get_state`) lines into `./target/debug/zarah mcp --data-dir "$(mktemp -d)"` and confirm valid JSON-RPC responses on stdout and clean exit `0`.

## Out of scope

- Lifecycle hooks (`007`).
- Agent plugin bundles and tool installers (`008`).
- Cross-agent `memory_handoff` MCP tool (`010`).
- Wiring `OnAppend` to offline UUIDv7 spool (`011`).
- Central sync server (`012`).
- Documentation and agent setup guides (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 006.1 Implement JSON-RPC 2.0 stdio transport — add `zarah/internal/mcp/protocol.go` and frame parsing tests covering 1 MiB line limit, notifications, and `-32700`/`-32600` errors; verify tests pass.
- [ ] 006.2 Define tool schemas and handlers — add `zarah/internal/mcp/tools.go` implementing `tools/list` and `tools/call` for `memory_get_state`, `memory_append`, and `memory_search`; verify `go test -v ./zarah/internal/mcp/...` passes.
- [ ] 006.3 Implement MCP server loop and auto-reindex recovery — add `zarah/internal/mcp/server.go` and end-to-end `io.Pipe` tests in `mcp_test.go`; verify all MCP acceptance tests pass.
- [ ] 006.4 Wire `zarah mcp` CLI subcommand — register `mcp` with `--project` and `--data-dir` in `zarah/internal/cli/` with a CLI pipe smoke test; verify checkpoint command exits `0`.
