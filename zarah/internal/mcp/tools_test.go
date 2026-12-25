package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

func TestToolsListSchemas(t *testing.T) {
	reg := newToolRegistry(Options{DataDir: t.TempDir()})
	res := reg.list()
	if len(res.Tools) != 4 {
		t.Fatalf("expected 4 tools, got %d", len(res.Tools))
	}
	want := []string{"memory_get_state", "memory_append", "memory_search", "memory_forget"}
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

func TestMCPMemoryForgetAndExpiresAt(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoID := "demo-000000000001"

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

	// 1. memory_append with valid expires_at: "7d".
	res, rpcErr := callJSON("memory_append", map[string]any{
		"repo_id":    repoID,
		"type":       "DECISION",
		"content":    "Temporary migration shim",
		"expires_at": "7d",
	})
	if rpcErr != nil || res.IsError {
		t.Fatalf("append with expires_at failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	var ap appendOutput
	if err := json.Unmarshal([]byte(res.Content[0].Text), &ap); err != nil {
		t.Fatal(err)
	}
	if len(hooked) != 1 || hooked[0].ExpiresAt == "" {
		t.Fatalf("expected hooked event with ExpiresAt, got %+v", hooked)
	}
	if _, err := time.Parse(time.RFC3339, hooked[0].ExpiresAt); err != nil {
		t.Fatalf("expected RFC3339 ExpiresAt, got %q: %v", hooked[0].ExpiresAt, err)
	}

	res, rpcErr = callJSON("memory_get_state", map[string]any{"repo_id": repoID})
	if rpcErr != nil || res.IsError {
		t.Fatalf("get_state failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	var st getStateOutput
	if err := json.Unmarshal([]byte(res.Content[0].Text), &st); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st.StateMarkdown, "Temporary migration shim") || !strings.Contains(st.StateMarkdown, "[expires:") {
		t.Fatalf("expected state to include content and [expires: marker, got:\n%s", st.StateMarkdown)
	}

	// 2. memory_append with invalid expires_at returns isError=true.
	for _, bad := range []string{"0d", "invalid-date"} {
		r, e := callJSON("memory_append", map[string]any{
			"repo_id":    repoID,
			"type":       "DECISION",
			"content":    "Invalid expiration item",
			"expires_at": bad,
		})
		if e != nil || !r.IsError {
			t.Fatalf("expected isError=true for expires_at=%q, got res=%+v rpcErr=%+v", bad, r, e)
		}
	}

	// 3. memory_forget removes the active item and triggers OnAppend with RETRACT.
	res, rpcErr = callJSON("memory_forget", map[string]any{
		"repo_id":  repoID,
		"event_id": ap.EventID,
		"reason":   "superseded by new approach",
	})
	if rpcErr != nil || res.IsError {
		t.Fatalf("memory_forget failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	var fg forgetOutput
	if err := json.Unmarshal([]byte(res.Content[0].Text), &fg); err != nil {
		t.Fatal(err)
	}
	if fg.EventID == "" || fg.EventID == ap.EventID || fg.RetractedID != ap.EventID || fg.RepoID != repoID {
		t.Fatalf("unexpected forgetOutput: %+v (original=%s)", fg, ap.EventID)
	}
	if len(hooked) != 2 || hooked[1].Type != memory.EventRetract || hooked[1].Supersedes != ap.EventID {
		t.Fatalf("expected RETRACT event hooked with Supersedes=%s, got %+v", ap.EventID, hooked)
	}

	res, rpcErr = callJSON("memory_get_state", map[string]any{"repo_id": repoID})
	if rpcErr != nil || res.IsError {
		t.Fatalf("get_state after forget failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &st); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(st.StateMarkdown, "Temporary migration shim") {
		t.Fatalf("expected retracted item removed from state.md, got:\n%s", st.StateMarkdown)
	}

	// 4. memory_forget with global=true retracts from _global state.
	res, rpcErr = callJSON("memory_append", map[string]any{
		"global":  true,
		"type":    "DECISION",
		"content": "Temporary global preference",
	})
	if rpcErr != nil || res.IsError {
		t.Fatalf("global append failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	var gap appendOutput
	if err := json.Unmarshal([]byte(res.Content[0].Text), &gap); err != nil {
		t.Fatal(err)
	}
	res, rpcErr = callJSON("memory_forget", map[string]any{
		"global":   true,
		"event_id": gap.EventID,
	})
	if rpcErr != nil || res.IsError {
		t.Fatalf("global memory_forget failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	res, rpcErr = callJSON("memory_get_state", map[string]any{"repo_id": repoID})
	if rpcErr != nil || res.IsError {
		t.Fatalf("get_state after global forget failed: res=%+v rpcErr=%+v", res, rpcErr)
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &st); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(st.GlobalStateMarkdown, "Temporary global preference") {
		t.Fatalf("expected global item removed from global_state_markdown, got:\n%s", st.GlobalStateMarkdown)
	}

	// 5. Invalid memory_forget inputs return isError=true without RPC error.
	invalidForgets := []struct {
		name string
		args map[string]any
	}{
		{name: "empty event_id", args: map[string]any{"repo_id": repoID, "event_id": ""}},
		{name: "invalid uuid", args: map[string]any{"repo_id": repoID, "event_id": "not-a-uuid"}},
		{name: "unknown field", args: map[string]any{"repo_id": repoID, "event_id": ap.EventID, "extra": true}},
	}
	for _, tc := range invalidForgets {
		t.Run(tc.name, func(t *testing.T) {
			r, e := callJSON("memory_forget", tc.args)
			if e != nil || !r.IsError {
				t.Fatalf("expected isError=true for %s, got res=%+v rpcErr=%+v", tc.name, r, e)
			}
		})
	}
}

func TestMCPSearchTagSinceUntilRaw(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoID := "demo-000000000001"
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)

	ev1, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Older sqlite architecture choice",
		Tags:      []string{"sqlite", "arch"},
		MachineID: "dev-box",
		Now:       time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("seed ev1: %v", err)
	}
	ev2, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventDecision,
		Content:   "Newer sqlite wal decision",
		Tags:      []string{"sqlite"},
		MachineID: "dev-box",
		Now:       time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("seed ev2: %v", err)
	}

	reg := newToolRegistry(Options{DataDir: dataDir, Store: store})
	callSearch := func(args map[string]any) (searchOutput, ToolCallResult, *RPCError) {
		t.Helper()
		rawArgs, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		params, err := json.Marshal(ToolCallParams{Name: "memory_search", Arguments: rawArgs})
		if err != nil {
			t.Fatal(err)
		}
		res, rpcErr := reg.call(ctx, params)
		var out searchOutput
		if rpcErr == nil && !res.IsError {
			if err := json.Unmarshal([]byte(res.Content[0].Text), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out, res, rpcErr
	}

	// tags AND filter.
	byTags, res, rpcErr := callSearch(map[string]any{"repo_id": repoID, "query": "sqlite", "tags": []string{"sqlite", "arch"}})
	if rpcErr != nil || res.IsError || byTags.Total != 1 || byTags.Hits[0].EventID != ev1.Event.ID.String() {
		t.Fatalf("unexpected tags search: out=%+v res=%+v rpcErr=%+v", byTags, res, rpcErr)
	}

	// since / until bounds.
	bySince, res, rpcErr := callSearch(map[string]any{"repo_id": repoID, "query": "sqlite", "since": "2026-02-01"})
	if rpcErr != nil || res.IsError || bySince.Total != 1 || bySince.Hits[0].EventID != ev2.Event.ID.String() {
		t.Fatalf("unexpected since search: out=%+v res=%+v rpcErr=%+v", bySince, res, rpcErr)
	}
	byUntil, res, rpcErr := callSearch(map[string]any{"repo_id": repoID, "query": "sqlite", "until": "2026-02-01"})
	if rpcErr != nil || res.IsError || byUntil.Total != 1 || byUntil.Hits[0].EventID != ev1.Event.ID.String() {
		t.Fatalf("unexpected until search: out=%+v res=%+v rpcErr=%+v", byUntil, res, rpcErr)
	}

	// raw true vs false.
	rawOut, res, rpcErr := callSearch(map[string]any{"repo_id": repoID, "query": "sqlite", "raw": true})
	if rpcErr != nil || res.IsError || rawOut.Total != 2 {
		t.Fatalf("unexpected raw search: out=%+v res=%+v rpcErr=%+v", rawOut, res, rpcErr)
	}
	decayedOut, res, rpcErr := callSearch(map[string]any{"repo_id": repoID, "query": "sqlite", "raw": false})
	if rpcErr != nil || res.IsError || decayedOut.Total != 2 {
		t.Fatalf("unexpected decayed search: out=%+v res=%+v rpcErr=%+v", decayedOut, res, rpcErr)
	}
	rawScores := map[string]float64{}
	for _, h := range rawOut.Hits {
		rawScores[h.EventID] = h.Score
	}
	decayedScores := map[string]float64{}
	for _, h := range decayedOut.Hits {
		decayedScores[h.EventID] = h.Score
	}
	if rawScores[ev1.Event.ID.String()] == decayedScores[ev1.Event.ID.String()] {
		t.Fatalf("expected raw and decayed scores to differ for ev1 (%v vs %v)",
			rawScores[ev1.Event.ID.String()], decayedScores[ev1.Event.ID.String()])
	}

	// Invalid filters return isError=true without RPC error.
	invalid := []struct {
		name string
		args map[string]any
	}{
		{name: "invalid tag", args: map[string]any{"repo_id": repoID, "query": "sqlite", "tags": []string{"-bad"}}},
		{name: "invalid since", args: map[string]any{"repo_id": repoID, "query": "sqlite", "since": "not-a-date"}},
		{name: "since after until", args: map[string]any{"repo_id": repoID, "query": "sqlite", "since": "2026-06-01", "until": "2026-01-01"}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, r, e := callSearch(tc.args)
			if e != nil || !r.IsError {
				t.Fatalf("expected isError=true for %s, got res=%+v rpcErr=%+v", tc.name, r, e)
			}
		})
	}
}
