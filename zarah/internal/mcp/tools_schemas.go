package mcp

import "encoding/json"

var schemaGetState = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "project_path": {
      "type": "string",
      "description": "Absolute or relative path inside the target repository. Recommended when the MCP host runs outside the workspace; auto-resolved from MCP roots, workspace env, or validated CWD."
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
}`)

var schemaAppend = json.RawMessage(`{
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
    "expires_at": {
      "type": "string",
      "description": "Optional expiration (YYYY-MM-DD, <N>d, or RFC3339 UTC timestamp)."
    },
    "project_path": {
      "type": "string",
      "description": "Absolute or relative path inside the target repository. Recommended when the MCP host runs outside the workspace; auto-resolved from MCP roots, workspace env, or validated CWD."
    },
    "repo_id": { "type": "string" },
    "global": {
      "type": "boolean",
      "default": false,
      "description": "When true, appends to reserved _global cross-project developer profile."
    }
  }
}`)

var schemaSearch = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["query"],
  "properties": {
    "query": { "type": "string", "minLength": 1 },
    "project_path": {
      "type": "string",
      "description": "Absolute or relative path inside the target repository. Recommended when the MCP host runs outside the workspace; auto-resolved from MCP roots, workspace env, or validated CWD."
    },
    "repo_id": { "type": "string" },
    "all_projects": { "type": "boolean", "default": false },
    "types": {
      "type": "array",
      "items": { "type": "string", "enum": ["DECISION", "WIP", "NEXT", "DEAD_END"] }
    },
    "tags": {
      "type": "array",
      "maxItems": 8,
      "items": { "type": "string" },
      "description": "Optional exact lowercase tags (AND semantics)."
    },
    "since": {
      "type": "string",
      "description": "Optional inclusive lower timestamp bound (YYYY-MM-DD or RFC3339 UTC)."
    },
    "until": {
      "type": "string",
      "description": "Optional inclusive upper timestamp bound (YYYY-MM-DD or RFC3339 UTC)."
    },
    "raw": {
      "type": "boolean",
      "default": false,
      "description": "When true, disables recency decay and active-state boost."
    },
    "limit": { "type": "integer", "minimum": 1, "maximum": 50, "default": 10 }
  }
}`)

var schemaForget = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["event_id"],
  "properties": {
    "event_id": {
      "type": "string",
      "description": "UUIDv7 of the active event to retract."
    },
    "reason": {
      "type": "string",
      "maxLength": 1024,
      "description": "Optional retraction reason stored in the daily log."
    },
    "project_path": {
      "type": "string",
      "description": "Absolute or relative path inside the target repository. Recommended when the MCP host runs outside the workspace; auto-resolved from MCP roots, workspace env, or validated CWD."
    },
    "repo_id": { "type": "string" },
    "global": {
      "type": "boolean",
      "default": false,
      "description": "When true, retracts from reserved _global cross-project developer profile."
    }
  }
}`)
