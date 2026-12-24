package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

func TestToolsListSchemas(t *testing.T) {
	reg := newToolRegistry(Options{DataDir: t.TempDir()})
	res := reg.list()
	if len(res.Tools) != 3 {
		t.Fatalf("expected 3 tools, got %d", len(res.Tools))
	}
	want := []string{"memory_get_state", "memory_append", "memory_search"}
	for i, name := range want {
		if res.Tools[i].Name != name {
			t.Fatalf("tool[%d].Name = %q, want %q", i, res.Tools[i].Name, name)
		}
		if !json.Valid(res.Tools[i].InputSchema) {
			t.Fatalf("tool %s has invalid JSON schema", name)
		}
		var schema map[string]any
		if err := json.Unmarshal(res.Tools[i].InputSchema, &schema); err != nil {
			t.Fatalf("unmarshal schema for %s: %v", name, err)
		}
		if schema["additionalProperties"] != false {
			t.Fatalf("tool %s schema must set additionalProperties=false", name)
		}
	}
}

func TestToolHandlersEndToEnd(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repo1 := "demo-000000000001"
	repo2 := "demo-000000000002"

	var hooked []memory.Event
	reg := newToolRegistry(Options{
		DataDir:   dataDir,
		MachineID: "dev-box",
		OnAppend: func(ev memory.Event, _ string) error {
			hooked = append(hooked, ev)
			return nil
		},
	})

	callJSON := func(name string, args any) (ToolCallResult, *RPCError) {
		t.Helper()
		rawArgs, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		params, err := json.Marshal(ToolCallParams{Name: name, Arguments: rawArgs})
		if err != nil {
			t.Fatal(err)
		}
		return reg.call(ctx, params)
	}

	// Missing state returns exists=false and isError=false.
	res, rpcErr := callJSON("memory_get_state", map[string]any{"repo_id": repo1})
	if rpcErr != nil || res.IsError {
		t.Fatalf("missing get_state failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	var st getStateOutput
	if err := json.Unmarshal([]byte(res.Content[0].Text), &st); err != nil {
		t.Fatal(err)
	}
	if st.Exists || st.RepoID != repo1 || st.GlobalStateMarkdown != "" {
		t.Fatalf("unexpected missing get_state payload: %+v", st)
	}

	// Append invokes OnAppend once.
	res, rpcErr = callJSON("memory_append", map[string]any{
		"repo_id": repo1,
		"type":    "DECISION",
		"content": "Use modernc.org/sqlite pure Go driver for static builds",
		"tags":    []string{"sqlite", "arch"},
	})
	if rpcErr != nil || res.IsError {
		t.Fatalf("append failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	var ap1 appendOutput
	if err := json.Unmarshal([]byte(res.Content[0].Text), &ap1); err != nil {
		t.Fatal(err)
	}
	if ap1.Deduplicated || len(hooked) != 1 || hooked[0].ID.String() != ap1.EventID {
		t.Fatalf("unexpected first append: out=%+v hooked=%d", ap1, len(hooked))
	}

	// Duplicate append skips OnAppend and returns matched_id.
	res, rpcErr = callJSON("memory_append", map[string]any{
		"repo_id": repo1,
		"type":    "DECISION",
		"content": "Use modernc.org/sqlite pure Go driver for static builds!",
	})
	if rpcErr != nil || res.IsError {
		t.Fatalf("dup append failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	var ap2 appendOutput
	if err := json.Unmarshal([]byte(res.Content[0].Text), &ap2); err != nil {
		t.Fatal(err)
	}
	if !ap2.Deduplicated || ap2.MatchedID != ap1.EventID || len(hooked) != 1 {
		t.Fatalf("expected dedup match without second hook: out=%+v hooked=%d", ap2, len(hooked))
	}

	// Global append shows up in get_state only when include_global is omitted/true.
	res, rpcErr = callJSON("memory_append", map[string]any{
		"global":  true,
		"type":    "DECISION",
		"content": "Prefer concise responses across projects",
	})
	if rpcErr != nil || res.IsError {
		t.Fatalf("global append failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	res, rpcErr = callJSON("memory_get_state", map[string]any{"repo_id": repo1})
	if rpcErr != nil || res.IsError {
		t.Fatalf("get_state with global failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Exists || st.GlobalStateMarkdown == "" || st.GlobalTokenEstimate == 0 {
		t.Fatalf("expected global state included: %+v", st)
	}
	res, rpcErr = callJSON("memory_get_state", map[string]any{"repo_id": repo1, "include_global": false})
	if rpcErr != nil || res.IsError {
		t.Fatalf("get_state include_global=false failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	var rawMap map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].Text), &rawMap); err != nil {
		t.Fatal(err)
	}
	if _, hasGlobal := rawMap["global_state_markdown"]; hasGlobal {
		t.Fatalf("expected global_state_markdown omitted when include_global=false: %+v", rawMap)
	}

	// Second repo append for cross-project search.
	_, _ = callJSON("memory_append", map[string]any{
		"repo_id": repo2,
		"type":    "WIP",
		"content": "Benchmark sqlite WAL mode in second repo",
	})

	// Delete index.db and confirm memory_search auto-rebuilds.
	if err := os.Remove(filepath.Join(dataDir, index.DBFileName)); err != nil {
		t.Fatal(err)
	}
	res, rpcErr = callJSON("memory_search", map[string]any{
		"query":        "sqlite",
		"all_projects": true,
		"types":        []string{"DECISION", "WIP"},
		"limit":        10,
	})
	if rpcErr != nil || res.IsError {
		t.Fatalf("search after delete failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	var sr searchOutput
	if err := json.Unmarshal([]byte(res.Content[0].Text), &sr); err != nil {
		t.Fatal(err)
	}
	if sr.Total != 2 || len(sr.Hits) != 2 {
		t.Fatalf("expected 2 search hits after auto-rebuild, got %+v", sr)
	}

	// Domain validation errors return isError=true (no RPC error).
	invalidCalls := []struct {
		name string
		tool string
		args map[string]any
	}{
		{name: "invalid event type", tool: "memory_append", args: map[string]any{"repo_id": repo1, "type": "NOTE", "content": "hi"}},
		{name: "oversize content", tool: "memory_append", args: map[string]any{"repo_id": repo1, "type": "DECISION", "content": strings.Repeat("a", 1025)}},
		{name: "invalid tag", tool: "memory_append", args: map[string]any{"repo_id": repo1, "type": "DECISION", "content": "hi", "tags": []string{"-bad"}}},
		{name: "unknown arg field", tool: "memory_get_state", args: map[string]any{"bogus": true}},
		{name: "limit out of range", tool: "memory_search", args: map[string]any{"query": "sqlite", "limit": 99}},
	}
	for _, tc := range invalidCalls {
		t.Run(tc.name, func(t *testing.T) {
			r, e := callJSON(tc.tool, tc.args)
			if e != nil {
				t.Fatalf("expected tool isError=true, got RPC error %+v", e)
			}
			if !r.IsError {
				t.Fatalf("expected isError=true, got %+v", r)
			}
		})
	}

	// Unknown tool and malformed params return -32602.
	if _, e := callJSON("unknown_tool", map[string]any{}); e == nil || e.Code != ErrCodeInvalidParams {
		t.Fatalf("expected -32602 for unknown tool, got %+v", e)
	}
	if _, e := reg.call(ctx, json.RawMessage(`{}`)); e == nil || e.Code != ErrCodeInvalidParams {
		t.Fatalf("expected -32602 for missing tool name, got %+v", e)
	}
}
