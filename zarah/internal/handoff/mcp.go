package handoff

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/mcp"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

var schemaMemoryHandoff = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["action"],
  "properties": {
    "action": { "type": "string", "enum": ["write", "read", "clear"] },
    "summary": { "type": "string", "maxLength": 512 },
    "next_step": { "type": "string", "maxLength": 512 },
    "from_agent": { "type": "string", "maxLength": 64 },
    "ttl_hours": { "type": "integer", "minimum": 1, "maximum": 720, "default": 72 },
    "project_path": { "type": "string" },
    "repo_id": { "type": "string" }
  }
}`)

// MCPOptions configures the memory_handoff MCP tool registration.
type MCPOptions struct {
	DataDir        string
	DefaultProject string
	Store          *memory.Store
	Now            func() time.Time
}

type handoffToolArgs struct {
	Action      string `json:"action"`
	Summary     string `json:"summary"`
	NextStep    string `json:"next_step"`
	FromAgent   string `json:"from_agent"`
	TTLHours    int    `json:"ttl_hours"`
	ProjectPath string `json:"project_path"`
	RepoID      string `json:"repo_id"`
}

// RegisterMCPTool registers the memory_handoff tool on srv.
func RegisterMCPTool(srv *mcp.Server, opts MCPOptions) {
	if opts.Store == nil {
		opts.Store = memory.NewStore(opts.DataDir, memory.DefaultCompactionConfig(), 0)
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}

	srv.RegisterTool(mcp.ToolDefinition{
		Name:        "memory_handoff",
		Description: "Write, read, or clear a bounded single-slot cross-agent handoff.md snapshot.",
		InputSchema: schemaMemoryHandoff,
	}, func(_ context.Context, rawArgs json.RawMessage) (any, bool, error) {
		var args handoffToolArgs
		trimmed := bytes.TrimSpace(rawArgs)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return "action is required", true, nil
		}
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return fmt.Sprintf("invalid arguments: %v", err), true, nil
		}
		if dec.More() {
			return "invalid arguments: unexpected trailing data", true, nil
		}

		repoID, rootDir, isValErr, err := resolveToolScope(opts.DataDir, opts.DefaultProject, args.ProjectPath, args.RepoID)
		if err != nil {
			if isValErr {
				return err.Error(), true, nil
			}
			return nil, false, err
		}

		switch args.Action {
		case "write":
			doc, err := Capture(opts.Store, CaptureOptions{
				DataDir:   opts.DataDir,
				RepoID:    repoID,
				RootDir:   rootDir,
				FromAgent: args.FromAgent,
				Summary:   args.Summary,
				NextStep:  args.NextStep,
				TTLHours:  args.TTLHours,
				Now:       opts.Now(),
			})
			if err != nil {
				return err.Error(), true, nil
			}
			return doc, false, nil
		case "read":
			doc, ok, err := Load(opts.Store, repoID)
			if err != nil {
				return nil, false, err
			}
			var ptr *HandoffDoc
			if ok {
				ptr = &doc
			}
			return map[string]any{
				"exists":  ok,
				"handoff": ptr,
			}, false, nil
		case "clear":
			if err := Clear(opts.Store, repoID); err != nil {
				return nil, false, err
			}
			return map[string]any{"cleared": true}, false, nil
		default:
			return fmt.Sprintf("invalid action %q: expected write, read, or clear", args.Action), true, nil
		}
	})
}

func resolveToolScope(dataDir, defaultProject, projectPath, repoIDFlag string) (string, string, bool, error) {
	if repoIDFlag != "" {
		if !projectid.IsValidRepoID(repoIDFlag) {
			return "", "", true, fmt.Errorf("invalid repo_id %q", repoIDFlag)
		}
		return repoIDFlag, "", false, nil
	}
	dir := projectPath
	if dir == "" {
		dir = defaultProject
	}
	id, err := projectid.Resolve(dir, dataDir)
	if err != nil {
		var invErr *projectid.InvalidZarahIDError
		if errors.As(err, &invErr) {
			return "", "", true, err
		}
		return "", "", false, err
	}
	return id.RepoID, id.RootDir, false, nil
}
