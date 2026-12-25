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
- ` + "`memory_handoff`" + `: Write, read, or clear the bounded single-slot ` + "`handoff.md`" + ` snapshot (` + "`action`" + `: ` + "`write`" + `, ` + "`read`" + `, or ` + "`clear`" + `) when switching between coding agents.
- If an MCP tool reports that the target repository cannot be determined or is ambiguous (for example when the MCP host launches from a plugin directory without workspace roots), retry passing ` + "`project_path`" + ` set to the current repository root.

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

## 2. Recording Distilled Memory

- Call ` + "`memory_append`" + ` with:
  - ` + "`type`" + `: ` + "`DECISION`" + `, ` + "`WIP`" + `, ` + "`NEXT`" + `, or ` + "`DEAD_END`" + `
  - ` + "`content`" + `: concise single-fact summary (max 1024 UTF-8 bytes)
  - ` + "`tags`" + `: optional lowercase tags (max 8)
  - ` + "`supersedes`" + `: optional UUIDv7 when updating an active item
  - ` + "`global: true`" + `: only for cross-project developer preferences stored under ` + "`_global`" + `
- Call ` + "`memory_handoff`" + ` (` + "`action: \"write\" | \"read\" | \"clear\"`" + `) when pausing or switching agents to pass a bounded ` + "`handoff.md`" + ` snapshot.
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
