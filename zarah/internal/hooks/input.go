package hooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

// MaxHookInputBytes caps the maximum JSON payload read from hook stdin (1 MiB).
const MaxHookInputBytes = 1048576

// DistilledEventInput carries one explicit distilled memory event supplied by
// a session-end hook payload.
type DistilledEventInput struct {
	Type    memory.EventType `json:"type"`
	Content string           `json:"content"`
	Tags    []string         `json:"tags,omitempty"`
}

// HookInput tolerates extra fields emitted by Antigravity, Claude Code, Codex,
// Gemini CLI, and Cursor while strictly ignoring raw conversation/transcript fields.
type HookInput struct {
	CWD            string                `json:"cwd"`
	WorkspacePaths []string              `json:"workspacePaths,omitempty"`
	SessionID      string                `json:"session_id"`     // local diagnostic only, never persisted/synced
	ConversationID string                `json:"conversationId"` // Antigravity local diagnostic only, never persisted/synced
	Events         []DistilledEventInput `json:"events,omitempty"`
}

// ParseHookInput reads up to MaxHookInputBytes from r and decodes only the
// allowlisted HookInput fields. Unknown fields (including transcript paths and
// raw conversation payloads) are silently discarded and never opened.
func ParseHookInput(r io.Reader) (HookInput, error) {
	if r == nil {
		return HookInput{}, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r, MaxHookInputBytes+1))
	if err != nil {
		return HookInput{}, fmt.Errorf("read hook input: %w", err)
	}
	if len(raw) > MaxHookInputBytes {
		return HookInput{}, fmt.Errorf("hook input exceeds maximum length of %d bytes", MaxHookInputBytes)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return HookInput{}, nil
	}

	var in HookInput
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return HookInput{}, fmt.Errorf("parse hook input json: %w", err)
	}
	return in, nil
}

func resolveTargetDir(projectOverride string, in HookInput) string {
	if d := strings.TrimSpace(projectOverride); d != "" {
		return d
	}
	if d := strings.TrimSpace(in.CWD); d != "" {
		return d
	}
	for _, p := range in.WorkspacePaths {
		if d := strings.TrimSpace(p); d != "" {
			return d
		}
	}
	return ""
}
