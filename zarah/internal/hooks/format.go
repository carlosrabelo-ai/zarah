package hooks

import (
	"encoding/json"
	"fmt"
	"strings"
)

type claudeStartOutput struct {
	HookSpecificOutput claudeHookSpecific `json:"hookSpecificOutput"`
}

type claudeHookSpecific struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

type antigravityStartOutput struct {
	InjectSteps []antigravityInjectStep `json:"injectSteps"`
}

type antigravityInjectStep struct {
	SystemMessage antigravitySystemMessage `json:"systemMessage"`
}

type antigravitySystemMessage struct {
	SystemMessage string `json:"systemMessage"`
}

type antigravityEndOutput struct {
	Decision string `json:"decision"`
}

func marshalLine(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encode hook output: %w", err)
	}
	return string(data) + "\n", nil
}

// FormatStartOutput renders StartOutput for the requested agent hook format.
func FormatStartOutput(format string, out StartOutput) (string, error) {
	switch strings.TrimSpace(strings.ToLower(format)) {
	case "", "text":
		if out.AdditionalContext == "" {
			return "", nil
		}
		return out.AdditionalContext + "\n", nil

	case "json":
		return marshalLine(out)

	case "claude":
		if out.AdditionalContext == "" {
			return "{}\n", nil
		}
		return marshalLine(claudeStartOutput{
			HookSpecificOutput: claudeHookSpecific{
				HookEventName:     "SessionStart",
				AdditionalContext: out.AdditionalContext,
			},
		})

	case "antigravity":
		if out.AdditionalContext == "" {
			return "{}\n", nil
		}
		return marshalLine(antigravityStartOutput{
			InjectSteps: []antigravityInjectStep{
				{
					SystemMessage: antigravitySystemMessage{
						SystemMessage: out.AdditionalContext,
					},
				},
			},
		})

	default:
		return "", fmt.Errorf("invalid hook format %q: expected text, json, claude, or antigravity", format)
	}
}

// FormatEndOutput renders EndOutput for the requested agent hook format.
func FormatEndOutput(format string, out EndOutput) (string, error) {
	switch strings.TrimSpace(strings.ToLower(format)) {
	case "", "text":
		return fmt.Sprintf(
			"zarah hook session-end: repo=%s appended=%d dedup=%d evicted=%d tokens=%d synced=%d pending=%d\n",
			out.RepoID, out.Appended, out.Deduplicated, out.Evicted, out.TokenEstimate, out.Synced, out.SpoolPending,
		), nil

	case "json":
		return marshalLine(out)

	case "claude":
		return "{}\n", nil

	case "antigravity":
		return marshalLine(antigravityEndOutput{Decision: "allow"})

	default:
		return "", fmt.Errorf("invalid hook format %q: expected text, json, claude, or antigravity", format)
	}
}
