package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

// OnAppendFunc is invoked after a non-deduplicated memory_append or memory_forget event is persisted.
type OnAppendFunc func(ev memory.Event, remoteURL string) error

// Options configures an MCP server and its memory tool handlers.
type Options struct {
	Version        string
	DataDir        string
	DefaultProject string
	MachineID      string
	Store          *memory.Store
	Index          *index.Index // optional; auto-opened from DataDir if nil
	OnAppend       OnAppendFunc // optional; wired for offline spool enqueue
	Stderr         io.Writer
}

// ToolDefinition describes an MCP tool exposed via tools/list.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// ToolHandler executes a registered MCP tool.
// Returning isError=true formats payload as a tool error result for agent self-correction.
// Returning a non-nil error produces a JSON-RPC -32603 Internal error.
type ToolHandler func(ctx context.Context, rawArgs json.RawMessage) (any, bool, error)

// ToolContent represents a single content entry in a tools/call response.
type ToolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ToolCallResult is the JSON-RPC result payload returned by tools/call.
type ToolCallResult struct {
	Content []ToolContent `json:"content"`
	IsError bool          `json:"isError"`
}

// ToolsListResult is the JSON-RPC result payload returned by tools/list.
type ToolsListResult struct {
	Tools []ToolDefinition `json:"tools"`
}

// ToolCallParams decodes the params object of a tools/call request.
type ToolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type toolRegistry struct {
	opts  Options
	defs  []ToolDefinition
	funcs map[string]ToolHandler
}

func newToolRegistry(opts Options) *toolRegistry {
	if opts.Store == nil {
		opts.Store = memory.NewStore(opts.DataDir, memory.DefaultCompactionConfig(), 0)
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	r := &toolRegistry{
		opts:  opts,
		funcs: make(map[string]ToolHandler),
	}
	r.register(ToolDefinition{
		Name:        "memory_get_state",
		Description: "Return the compacted state.md for the resolved project.",
		InputSchema: schemaGetState,
	}, r.handleGetState)
	r.register(ToolDefinition{
		Name:        "memory_append",
		Description: "Record a typed distilled memory event with deterministic deduplication and compaction.",
		InputSchema: schemaAppend,
	}, r.handleAppend)
	r.register(ToolDefinition{
		Name:        "memory_search",
		Description: "Search historical logs and active state with SQLite FTS5 BM25 ranking.",
		InputSchema: schemaSearch,
	}, r.handleSearch)
	r.register(ToolDefinition{
		Name:        "memory_forget",
		Description: "Logically retract an active memory event via an append-only RETRACT record.",
		InputSchema: schemaForget,
	}, r.handleForget)
	return r
}

func (r *toolRegistry) register(def ToolDefinition, fn ToolHandler) {
	if _, exists := r.funcs[def.Name]; exists {
		for i := range r.defs {
			if r.defs[i].Name == def.Name {
				r.defs[i] = def
				break
			}
		}
	} else {
		r.defs = append(r.defs, def)
	}
	r.funcs[def.Name] = fn
}

func (r *toolRegistry) list() ToolsListResult {
	defs := make([]ToolDefinition, len(r.defs))
	copy(defs, r.defs)
	return ToolsListResult{Tools: defs}
}

func (r *toolRegistry) call(ctx context.Context, rawParams json.RawMessage) (ToolCallResult, *RPCError) {
	if len(bytes.TrimSpace(rawParams)) == 0 {
		return ToolCallResult{}, &RPCError{Code: ErrCodeInvalidParams, Message: "Invalid params"}
	}
	var params ToolCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil || params.Name == "" {
		return ToolCallResult{}, &RPCError{Code: ErrCodeInvalidParams, Message: "Invalid params"}
	}
	fn, ok := r.funcs[params.Name]
	if !ok {
		return ToolCallResult{}, &RPCError{Code: ErrCodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", params.Name)}
	}

	payload, isErr, internalErr := fn(ctx, params.Arguments)
	if internalErr != nil {
		fmt.Fprintf(r.opts.Stderr, "zarah mcp: tool %s: %v\n", params.Name, internalErr)
		return ToolCallResult{}, &RPCError{Code: ErrCodeInternal, Message: "Internal error"}
	}
	if isErr {
		return ToolCallResult{
			Content: []ToolContent{{Type: "text", Text: fmt.Sprint(payload)}},
			IsError: true,
		}, nil
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		fmt.Fprintf(r.opts.Stderr, "zarah mcp: encode %s result: %v\n", params.Name, err)
		return ToolCallResult{}, &RPCError{Code: ErrCodeInternal, Message: "Internal error"}
	}
	return ToolCallResult{
		Content: []ToolContent{{Type: "text", Text: string(encoded)}},
		IsError: false,
	}, nil
}

func decodeStrictArgs(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		trimmed = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	if dec.More() {
		return fmt.Errorf("invalid arguments: unexpected trailing data")
	}
	return nil
}

func (r *toolRegistry) resolveScope(projectPath, repoIDFlag string, useGlobal bool) (string, string, bool, error) {
	if useGlobal && repoIDFlag != "" && repoIDFlag != projectid.GlobalRepoID {
		return "", "", true, fmt.Errorf("cannot combine global=true with repo_id %q", repoIDFlag)
	}
	if useGlobal {
		return projectid.GlobalRepoID, "", false, nil
	}
	if repoIDFlag != "" {
		if !projectid.IsValidRepoID(repoIDFlag) {
			return "", "", true, fmt.Errorf("invalid repo_id %q", repoIDFlag)
		}
		return repoIDFlag, "", false, nil
	}
	dir := projectPath
	if dir == "" {
		dir = r.opts.DefaultProject
	}
	id, err := projectid.Resolve(dir, r.opts.DataDir)
	if err != nil {
		var invErr *projectid.InvalidZarahIDError
		if errors.As(err, &invErr) {
			return "", "", true, err
		}
		return "", "", false, err
	}
	return id.RepoID, id.RemoteURL, false, nil
}

func (r *toolRegistry) openIndex(ctx context.Context) (*index.Index, func(), error) {
	if r.opts.Index != nil {
		if r.opts.Index.NeedsRebuild() {
			if _, err := r.opts.Index.RebuildAll(ctx); err != nil {
				return nil, nil, err
			}
		}
		return r.opts.Index, func() {}, nil
	}
	idx, needsRebuild, err := index.Open(r.opts.DataDir)
	if err != nil {
		return nil, nil, err
	}
	if needsRebuild {
		if _, err := idx.RebuildAll(ctx); err != nil {
			_ = idx.Close()
			return nil, nil, err
		}
	}
	return idx, func() { _ = idx.Close() }, nil
}

type getStateArgs struct {
	ProjectPath   string `json:"project_path"`
	RepoID        string `json:"repo_id"`
	IncludeGlobal *bool  `json:"include_global"`
}

type getStateOutput struct {
	RepoID              string `json:"repo_id"`
	Exists              bool   `json:"exists"`
	Revision            uint64 `json:"revision"`
	TokenEstimate       int    `json:"token_estimate"`
	UpdatedAt           string `json:"updated_at"`
	StateMarkdown       string `json:"state_markdown"`
	GlobalStateMarkdown string `json:"global_state_markdown,omitempty"`
	GlobalTokenEstimate int    `json:"global_token_estimate,omitempty"`
}

func (r *toolRegistry) handleGetState(_ context.Context, rawArgs json.RawMessage) (any, bool, error) {
	var args getStateArgs
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return err.Error(), true, nil
	}
	repoID, _, isValErr, err := r.resolveScope(args.ProjectPath, args.RepoID, false)
	if err != nil {
		if isValErr {
			return err.Error(), true, nil
		}
		return nil, false, err
	}

	out := getStateOutput{RepoID: repoID}
	raw, err := os.ReadFile(r.opts.Store.StatePath(repoID))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, fmt.Errorf("read state.md: %w", err)
	}
	if err == nil {
		doc, parseErr := memory.ParseState(raw)
		if parseErr != nil {
			return nil, false, fmt.Errorf("parse state.md: %w", parseErr)
		}
		out.Exists = true
		out.Revision = doc.Frontmatter.Revision
		out.TokenEstimate = doc.Frontmatter.TokenEstimate
		out.UpdatedAt = doc.Frontmatter.UpdatedAt
		out.StateMarkdown = string(raw)
	}

	includeGlobal := args.IncludeGlobal == nil || *args.IncludeGlobal
	if includeGlobal && repoID != projectid.GlobalRepoID {
		gRaw, gErr := os.ReadFile(r.opts.Store.StatePath(projectid.GlobalRepoID))
		if gErr == nil {
			out.GlobalStateMarkdown = string(gRaw)
			if gDoc, pErr := memory.ParseState(gRaw); pErr == nil && gDoc.Frontmatter.TokenEstimate > 0 {
				out.GlobalTokenEstimate = gDoc.Frontmatter.TokenEstimate
			} else {
				out.GlobalTokenEstimate = memory.EstimateTokens(gRaw)
			}
		} else if !errors.Is(gErr, os.ErrNotExist) {
			return nil, false, fmt.Errorf("read _global state.md: %w", gErr)
		}
	}
	return out, false, nil
}

type appendArgs struct {
	Type        string   `json:"type"`
	Content     string   `json:"content"`
	Tags        []string `json:"tags"`
	Supersedes  string   `json:"supersedes"`
	ExpiresAt   string   `json:"expires_at"`
	ProjectPath string   `json:"project_path"`
	RepoID      string   `json:"repo_id"`
	Global      bool     `json:"global"`
}

type appendOutput struct {
	EventID       string `json:"event_id"`
	RepoID        string `json:"repo_id"`
	Deduplicated  bool   `json:"deduplicated"`
	MatchedID     string `json:"matched_id"`
	Compacted     bool   `json:"compacted"`
	EvictedCount  int    `json:"evicted_count"`
	TokenEstimate int    `json:"token_estimate"`
	Revision      uint64 `json:"revision"`
}

func (r *toolRegistry) handleAppend(ctx context.Context, rawArgs json.RawMessage) (any, bool, error) {
	var args appendArgs
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return err.Error(), true, nil
	}
	repoID, remoteURL, isValErr, err := r.resolveScope(args.ProjectPath, args.RepoID, args.Global)
	if err != nil {
		if isValErr {
			return err.Error(), true, nil
		}
		return nil, false, err
	}

	expiresAt, err := memory.ParseExpiration(args.ExpiresAt, time.Now().UTC())
	if err != nil {
		return err.Error(), true, nil
	}

	res, err := r.opts.Store.Append(memory.AppendRequest{
		RepoID:     repoID,
		RemoteURL:  remoteURL,
		Type:       memory.EventType(args.Type),
		Content:    args.Content,
		Tags:       args.Tags,
		Supersedes: args.Supersedes,
		ExpiresAt:  expiresAt,
		MachineID:  r.opts.MachineID,
	})
	if err != nil {
		var valErr *memory.ValidationError
		if errors.As(err, &valErr) {
			return err.Error(), true, nil
		}
		return nil, false, err
	}

	if !res.Deduplicated {
		if idx, closeFn, idxErr := r.openIndex(ctx); idxErr != nil {
			fmt.Fprintf(r.opts.Stderr, "zarah mcp: open index on append: %v\n", idxErr)
		} else {
			if upErr := idx.UpsertEvent(ctx, res.Event, res.LogPath); upErr != nil {
				fmt.Fprintf(r.opts.Stderr, "zarah mcp: upsert index on append: %v\n", upErr)
			}
			if upErr := idx.UpsertStateFile(ctx, repoID); upErr != nil {
				fmt.Fprintf(r.opts.Stderr, "zarah mcp: upsert state index on append: %v\n", upErr)
			}
			closeFn()
		}
		if r.opts.OnAppend != nil {
			if hookErr := r.opts.OnAppend(res.Event, remoteURL); hookErr != nil {
				fmt.Fprintf(r.opts.Stderr, "zarah mcp: onAppend hook: %v\n", hookErr)
			}
		}
	}

	return appendOutput{
		EventID:       res.Event.ID.String(),
		RepoID:        repoID,
		Deduplicated:  res.Deduplicated,
		MatchedID:     res.MatchedID,
		Compacted:     res.Compaction.Compacted,
		EvictedCount:  res.Compaction.EvictedCount,
		TokenEstimate: res.Compaction.TokenEstimate,
		Revision:      res.Revision,
	}, false, nil
}

type searchArgs struct {
	Query       string   `json:"query"`
	ProjectPath string   `json:"project_path"`
	RepoID      string   `json:"repo_id"`
	AllProjects bool     `json:"all_projects"`
	Types       []string `json:"types"`
	Tags        []string `json:"tags"`
	Since       string   `json:"since"`
	Until       string   `json:"until"`
	Raw         bool     `json:"raw"`
	Limit       *int     `json:"limit"`
}

type searchOutput struct {
	RepoID string            `json:"repo_id"`
	Total  int               `json:"total"`
	Hits   []index.SearchHit `json:"hits"`
}

func (r *toolRegistry) handleSearch(ctx context.Context, rawArgs json.RawMessage) (any, bool, error) {
	var args searchArgs
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return err.Error(), true, nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return "query cannot be empty", true, nil
	}
	if args.AllProjects && args.RepoID != "" {
		return "cannot combine all_projects=true with repo_id", true, nil
	}

	limit := index.DefaultSearchLimit
	if args.Limit != nil {
		if *args.Limit < 1 || *args.Limit > index.MaxSearchLimit {
			return fmt.Sprintf("limit must be between 1 and %d", index.MaxSearchLimit), true, nil
		}
		limit = *args.Limit
	}

	var evTypes []memory.EventType
	for _, rawType := range args.Types {
		t, err := memory.ParseEventType(rawType)
		if err != nil {
			return err.Error(), true, nil
		}
		evTypes = append(evTypes, t)
	}

	repoID := ""
	if !args.AllProjects {
		var isValErr bool
		var err error
		repoID, _, isValErr, err = r.resolveScope(args.ProjectPath, args.RepoID, false)
		if err != nil {
			if isValErr {
				return err.Error(), true, nil
			}
			return nil, false, err
		}
	}

	idx, closeFn, err := r.openIndex(ctx)
	if err != nil {
		return nil, false, err
	}
	defer closeFn()

	hits, err := idx.Search(ctx, index.SearchRequest{
		Query:  query,
		RepoID: repoID,
		Types:  evTypes,
		Tags:   args.Tags,
		Since:  args.Since,
		Until:  args.Until,
		Raw:    args.Raw,
		Limit:  limit,
	})
	if err != nil {
		var valErr *memory.ValidationError
		if errors.As(err, &valErr) {
			return err.Error(), true, nil
		}
		return nil, false, err
	}
	return searchOutput{
		RepoID: repoID,
		Total:  len(hits),
		Hits:   hits,
	}, false, nil
}

type forgetArgs struct {
	EventID     string `json:"event_id"`
	Reason      string `json:"reason"`
	ProjectPath string `json:"project_path"`
	RepoID      string `json:"repo_id"`
	Global      bool   `json:"global"`
}

type forgetOutput struct {
	EventID       string `json:"event_id"`
	RetractedID   string `json:"retracted_id"`
	RepoID        string `json:"repo_id"`
	TokenEstimate int    `json:"token_estimate"`
	Revision      uint64 `json:"revision"`
}

func (r *toolRegistry) handleForget(ctx context.Context, rawArgs json.RawMessage) (any, bool, error) {
	var args forgetArgs
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return err.Error(), true, nil
	}
	eventID := strings.TrimSpace(args.EventID)
	if _, err := uuidv7.Parse(eventID); err != nil {
		return err.Error(), true, nil
	}
	repoID, remoteURL, isValErr, err := r.resolveScope(args.ProjectPath, args.RepoID, args.Global)
	if err != nil {
		if isValErr {
			return err.Error(), true, nil
		}
		return nil, false, err
	}

	res, err := r.opts.Store.Append(memory.AppendRequest{
		RepoID:     repoID,
		RemoteURL:  remoteURL,
		Type:       memory.EventRetract,
		Content:    args.Reason,
		Supersedes: eventID,
		MachineID:  r.opts.MachineID,
	})
	if err != nil {
		var valErr *memory.ValidationError
		if errors.As(err, &valErr) {
			return err.Error(), true, nil
		}
		return nil, false, err
	}

	if !res.Deduplicated {
		if idx, closeFn, idxErr := r.openIndex(ctx); idxErr != nil {
			fmt.Fprintf(r.opts.Stderr, "zarah mcp: open index on forget: %v\n", idxErr)
		} else {
			if upErr := idx.UpsertEvent(ctx, res.Event, res.LogPath); upErr != nil {
				fmt.Fprintf(r.opts.Stderr, "zarah mcp: upsert index on forget: %v\n", upErr)
			}
			if upErr := idx.UpsertStateFile(ctx, repoID); upErr != nil {
				fmt.Fprintf(r.opts.Stderr, "zarah mcp: upsert state index on forget: %v\n", upErr)
			}
			closeFn()
		}
		if r.opts.OnAppend != nil {
			if hookErr := r.opts.OnAppend(res.Event, remoteURL); hookErr != nil {
				fmt.Fprintf(r.opts.Stderr, "zarah mcp: onAppend hook: %v\n", hookErr)
			}
		}
	}

	return forgetOutput{
		EventID:       res.Event.ID.String(),
		RetractedID:   eventID,
		RepoID:        repoID,
		TokenEstimate: res.Compaction.TokenEstimate,
		Revision:      res.Revision,
	}, false, nil
}
