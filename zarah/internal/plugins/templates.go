package plugins

import (
	"fmt"
	"strings"
)

const plainRuleBody = `# zarah Persistent Memory

Use zarah MCP tools to maintain concise, file-first project memory across sessions.

## Core Tools

- ` + "`memory_get_state`" + `: Load the compacted project ` + "`state.md`" + ` (and the cross-project ` + "`_global`" + ` developer profile when ` + "`include_global`" + ` is true) before planning or editing.
- ` + "`memory_search`" + `: Query historical logs and active state via SQLite FTS5 BM25 before repeating investigations or architecture choices.
- ` + "`memory_append`" + `: Record distilled, atomic notes using one of:
  - ` + "`DECISION`" + `: Durable architecture, convention, or tooling choice.
  - ` + "`WIP`" + `: Active work in progress (TTL-expired automatically when stale).
  - ` + "`NEXT`" + `: Concrete next step for the upcoming session.
  - ` + "`DEAD_END`" + `: Approach that failed and should not be retried.
  - Include concise ` + "`tags`" + ` (up to 8 lowercase identifiers) and use ` + "`supersedes`" + ` (UUIDv7) when replacing an active item.
- ` + "`memory_forget`" + `: Append a ` + "`RETRACT`" + ` tombstone to remove an obsolete or resolved active item.
- ` + "`memory_handoff`" + `: Write, read, or clear the bounded single-slot ` + "`handoff.md`" + ` snapshot (` + "`action`" + `: ` + "`write`" + `, ` + "`read`" + `, or ` + "`clear`" + `) when switching between coding agents.
- If an MCP tool reports that the target repository cannot be determined or is ambiguous (for example when the MCP host launches from a plugin directory without workspace roots), retry passing ` + "`project_path`" + ` set to the current repository root.

## Mandatory Recording Triggers (Proactive — Do Not Wait to Be Asked)

Before finishing any substantive task or session, call ` + "`memory_append`" + ` proactively without waiting for the user to ask whenever any of the following occurred:

- ` + "`DECISION`" + `: A durable architecture, convention, tooling, config, flag, CLI, API, or packaging decision was introduced or changed.
- ` + "`DEAD_END`" + `: An approach, command, library, or workaround failed in a non-obvious way and should not be retried.
- ` + "`WIP`" + `: Work is left partially completed or blocked on an external action (use ` + "`supersedes`" + ` when updating it, or ` + "`memory_forget`" + ` once completed).
- ` + "`NEXT`" + `: A concrete, actionable follow-up step remains for the next session.

Use ` + "`supersedes`" + ` (UUIDv7) when replacing an active item and ` + "`memory_forget`" + ` when retracting an obsolete one. Use ` + "`memory_handoff`" + ` when pausing or switching agents. Do not record trivial edits (pure formatting, typo fixes, or one-off commands with no lasting impact).

## Cross-Project Scope (` + "`_global`" + `)

- Pass ` + "`global: true`" + ` to ` + "`memory_append`" + ` only for durable, cross-project developer preferences (language, style, environment invariants).
- Keep repository-specific decisions in the project scope.

## Privacy Boundary

- Never store raw session transcripts, prompt histories, full tool outputs, shell histories, secrets, API keys, tokens, or credentials.
- Record only short, distilled engineering facts.
`

const skillBody = `---
name: zarah-memory
description: Use zarah MCP tools to load compacted project memory, search past decisions and dead ends, and record distilled notes while respecting the privacy boundary.
---

# zarah Memory Workflow

## 1. Start of Task

- Call ` + "`memory_get_state`" + ` (with ` + "`include_global: true`" + ` by default) to read active decisions, current ` + "`WIP`" + `/` + "`NEXT`" + ` items, ` + "`DEAD_END`" + ` notes, and the ` + "`_global`" + ` profile.
- Call ` + "`memory_search`" + ` with focused keywords when touching unfamiliar modules or before retrying a tricky approach.

## 2. Recording Distilled Memory (Proactive)

Before finishing any substantive task or session, call ` + "`memory_append`" + ` proactively without waiting for the user to ask whenever a durable change or finding occurred:

- Call ` + "`memory_append`" + ` with:
  - ` + "`type`" + `:
    - ` + "`DECISION`" + `: durable architecture, convention, tooling, config, flag, CLI, API, or packaging change
    - ` + "`DEAD_END`" + `: non-obvious failed approach, command, library, or workaround that should not be retried
    - ` + "`WIP`" + `: work left partially completed or blocked on an external action
    - ` + "`NEXT`" + `: concrete follow-up step for the next session
  - ` + "`content`" + `: concise single-fact summary (max 1024 UTF-8 bytes)
  - ` + "`tags`" + `: optional lowercase tags (max 8)
  - ` + "`supersedes`" + `: optional UUIDv7 when updating an active item
  - ` + "`global: true`" + `: only for cross-project developer preferences stored under ` + "`_global`" + `
- Call ` + "`memory_forget`" + ` to retract obsolete or resolved active items.
- Call ` + "`memory_handoff`" + ` (` + "`action: \"write\" | \"read\" | \"clear\"`" + `) when pausing or switching agents to pass a bounded ` + "`handoff.md`" + ` snapshot.
- Skip trivial edits (pure formatting, typo fixes, or one-off commands with no lasting impact).
- If an MCP tool reports that the target repository cannot be determined or is ambiguous, pass ` + "`project_path`" + ` with the current repository path.

## 3. Privacy Boundary

- Never persist raw transcripts, prompt histories, tool outputs, secrets, API keys, tokens, or credentials.
- Keep every entry short, factual, and safe to commit to Markdown.
`

// RenderPlainRule returns plain Markdown memory instructions without YAML frontmatter.
func RenderPlainRule() string {
	return plainRuleBody
}

// RenderSkillMarkdown returns the SKILL.md bundle with YAML frontmatter.
func RenderSkillMarkdown() string {
	return skillBody
}

// RenderCursorMDC returns a Cursor MDC rule file wrapping RenderPlainRule.
func RenderCursorMDC() string {
	return "---\ndescription: Persistent file-first Markdown memory via zarah MCP tools\nalwaysApply: true\n---\n\n" + plainRuleBody
}

func escapeTOMLString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

// RenderCodexTOMLBlock renders the body placed inside Codex's managed TOML markers.
func RenderCodexTOMLBlock(binPath string) string {
	return fmt.Sprintf("[mcp_servers.zarah]\ncommand = \"%s\"\nargs = [\"mcp\"]", escapeTOMLString(binPath))
}
