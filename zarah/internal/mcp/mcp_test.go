package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

type pipeSession struct {
	t      *testing.T
	inW    *io.PipeWriter
	outR   *bufio.Reader
	stderr *bytes.Buffer
	done   chan error
}

func startPipeServer(t *testing.T, opts Options) *pipeSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderr bytes.Buffer
	opts.Stderr = &stderr

	srv := NewServer(opts)
	done := make(chan error, 1)
	go func() {
		err := srv.Serve(context.Background(), inR, outW)
		_ = outW.Close()
		done <- err
	}()

	return &pipeSession{
		t:      t,
		inW:    inW,
		outR:   bufio.NewReader(outR),
		stderr: &stderr,
		done:   done,
	}
}

func (ps *pipeSession) sendRaw(line string) {
	ps.t.Helper()
	if _, err := io.WriteString(ps.inW, line+"\n"); err != nil {
		ps.t.Fatalf("write request: %v", err)
	}
}

func (ps *pipeSession) sendAndRead(line string) Response {
	ps.t.Helper()
	go func() {
		_, _ = io.WriteString(ps.inW, line+"\n")
	}()
	raw, err := ps.outR.ReadBytes('\n')
	if err != nil {
		ps.t.Fatalf("read response: %v", err)
	}
	var resp Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		ps.t.Fatalf("unmarshal response %q: %v", string(raw), err)
	}
	return resp
}

func (ps *pipeSession) closeAndWait() {
	ps.t.Helper()
	_ = ps.inW.Close()
	if err := <-ps.done; err != nil {
		ps.t.Fatalf("server returned error on EOF: %v", err)
	}
}

func runBatch(t *testing.T, opts Options, lines []string) ([]string, string) {
	t.Helper()
	var stderr bytes.Buffer
	opts.Stderr = &stderr
	srv := NewServer(opts)
	var out bytes.Buffer
	in := strings.Join(lines, "\n") + "\n"
	if err := srv.Serve(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	raw := strings.TrimSuffix(out.String(), "\n")
	if raw == "" {
		return nil, stderr.String()
	}
	return strings.Split(raw, "\n"), stderr.String()
}

func TestInitializeAndPingAndInitializedNotification(t *testing.T) {
	ps := startPipeServer(t, Options{Version: "1.2.3", DataDir: t.TempDir()})

	initResp := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if initResp.Error != nil || string(initResp.ID) != "1" {
		t.Fatalf("unexpected initialize response: %+v", initResp)
	}
	var initRes initializeResult
	if err := json.Unmarshal(mustMarshal(t, initResp.Result), &initRes); err != nil {
		t.Fatal(err)
	}
	if initRes.ProtocolVersion != ProtocolVersion || initRes.ServerInfo.Name != "zarah" || initRes.ServerInfo.Version != "1.2.3" {
		t.Fatalf("unexpected initialize result: %+v", initRes)
	}

	ps.sendRaw(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	pingResp := ps.sendAndRead(`{"jsonrpc":"2.0","id":"p-1","method":"ping"}`)
	if pingResp.Error != nil || string(pingResp.ID) != `"p-1"` {
		t.Fatalf("unexpected ping response (notification may have leaked output): %+v", pingResp)
	}
	ps.closeAndWait()
}

func TestToolsListReturnsExactThreeSchemas(t *testing.T) {
	dataDir := t.TempDir()
	srv := NewServer(Options{DataDir: dataDir})
	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	var list ToolsListResult
	if err := json.Unmarshal(mustMarshal(t, resp.Result), &list); err != nil {
		t.Fatal(err)
	}
	want := []string{"memory_get_state", "memory_append", "memory_search", "memory_forget"}
	if len(list.Tools) != len(want) {
		t.Fatalf("got %d tools, want %d", len(list.Tools), len(want))
	}
	for i, name := range want {
		if list.Tools[i].Name != name || !json.Valid(list.Tools[i].InputSchema) {
			t.Fatalf("unexpected tool[%d]: %+v", i, list.Tools[i])
		}
	}

	// RegisterTool allows extending the server with custom tools.
	srv.RegisterTool(ToolDefinition{
		Name:        "memory_custom",
		Description: "custom test tool",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}, func(_ context.Context, _ json.RawMessage) (any, bool, error) {
		return map[string]any{"ok": true}, false, nil
	})
	out.Reset()
	if err := srv.Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_custom","arguments":{}}}`+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var customResp Response
	if err := json.Unmarshal(out.Bytes(), &customResp); err != nil {
		t.Fatal(err)
	}
	var customPayload map[string]bool
	if err := decodeToolText(mustMarshal(t, customResp.Result), &customPayload); err != nil {
		t.Fatal(err)
	}
	if !customPayload["ok"] {
		t.Fatalf("expected custom tool response ok=true, got %s", out.String())
	}
}

func TestMemoryGetStateMissingAndPopulated(t *testing.T) {
	ps := startPipeServer(t, Options{DataDir: t.TempDir(), MachineID: "box"})

	r1 := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_get_state","arguments":{"repo_id":"demo-000000000001"}}}`)
	var st getStateOutput
	if err := decodeToolText(mustMarshal(t, r1.Result), &st); err != nil {
		t.Fatal(err)
	}
	if st.Exists || st.Revision != 0 || st.StateMarkdown != "" {
		t.Fatalf("expected missing state, got %+v", st)
	}

	ps.sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_append","arguments":{"repo_id":"demo-000000000001","type":"DECISION","content":"Keep MCP transport stdlib-only"}}}`)
	r3 := ps.sendAndRead(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_get_state","arguments":{"repo_id":"demo-000000000001"}}}`)
	if err := decodeToolText(mustMarshal(t, r3.Result), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Exists || st.Revision != 1 || !strings.Contains(st.StateMarkdown, "Keep MCP transport stdlib-only") {
		t.Fatalf("expected populated state, got %+v", st)
	}
	ps.closeAndWait()
}

func TestMemoryAppendDedupAndOnAppendHook(t *testing.T) {
	var events []memory.Event
	ps := startPipeServer(t, Options{
		DataDir:   t.TempDir(),
		MachineID: "box",
		OnAppend: func(ev memory.Event, _ string) error {
			events = append(events, ev)
			return nil
		},
	})

	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_append","arguments":{"repo_id":"demo-000000000001","type":"NEXT","content":"Wire CLI mcp subcommand"}}}`
	r1 := ps.sendAndRead(req)
	var a1 appendOutput
	if err := decodeToolText(mustMarshal(t, r1.Result), &a1); err != nil {
		t.Fatal(err)
	}
	if a1.Deduplicated || len(events) != 1 {
		t.Fatalf("expected first append recorded + hooked: %+v hooks=%d", a1, len(events))
	}

	r2 := ps.sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_append","arguments":{"repo_id":"demo-000000000001","type":"NEXT","content":"wire cli mcp subcommand!"}}}`)
	var a2 appendOutput
	if err := decodeToolText(mustMarshal(t, r2.Result), &a2); err != nil {
		t.Fatal(err)
	}
	if !a2.Deduplicated || a2.MatchedID != a1.EventID || len(events) != 1 {
		t.Fatalf("expected deduplicated without second hook: %+v hooks=%d", a2, len(events))
	}
	ps.closeAndWait()
}

func TestMemoryAppendValidationReturnsIsError(t *testing.T) {
	ps := startPipeServer(t, Options{DataDir: t.TempDir()})
	resp := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_append","arguments":{"repo_id":"demo-000000000001","type":"INVALID","content":"bad"}}}`)
	if resp.Error != nil {
		t.Fatalf("expected tool isError=true, got RPC error %+v", resp.Error)
	}
	var tr ToolCallResult
	if err := json.Unmarshal(mustMarshal(t, resp.Result), &tr); err != nil {
		t.Fatal(err)
	}
	if !tr.IsError || len(tr.Content) == 0 || !strings.Contains(tr.Content[0].Text, "invalid event type") {
		t.Fatalf("unexpected validation result: %+v", tr)
	}
	ps.closeAndWait()
}

func TestMemorySearchAutoRebuildsMissingIndex(t *testing.T) {
	dataDir := t.TempDir()
	ps := startPipeServer(t, Options{DataDir: dataDir, MachineID: "box"})

	r1 := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_append","arguments":{"repo_id":"demo-000000000001","type":"DECISION","tags":["sqlite"],"content":"Use pure Go sqlite fts5"}}}`)
	var ap appendOutput
	if err := decodeToolText(mustMarshal(t, r1.Result), &ap); err != nil {
		t.Fatal(err)
	}

	// Remove index.db while server is running.
	dbPath := filepath.Join(dataDir, index.DBFileName)
	if err := os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}
	r2 := ps.sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{"repo_id":"demo-000000000001","query":"sqlite"}}}`)
	var sr searchOutput
	if err := decodeToolText(mustMarshal(t, r2.Result), &sr); err != nil {
		t.Fatal(err)
	}
	if sr.Total != 1 || sr.Hits[0].EventID != ap.EventID {
		t.Fatalf("expected hit %s after missing index rebuild, got %+v", ap.EventID, sr)
	}

	// Corrupt index.db with garbage bytes while server is running.
	if err := os.WriteFile(dbPath, []byte("corrupt garbage bytes!!!"), 0o644); err != nil {
		t.Fatal(err)
	}
	r3 := ps.sendAndRead(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_search","arguments":{"repo_id":"demo-000000000001","query":"sqlite"}}}`)
	if err := decodeToolText(mustMarshal(t, r3.Result), &sr); err != nil {
		t.Fatal(err)
	}
	if sr.Total != 1 || sr.Hits[0].EventID != ap.EventID {
		t.Fatalf("expected hit %s after corrupt index recovery, got %+v", ap.EventID, sr)
	}
	ps.closeAndWait()
}

func TestJSONRPCErrorCodes(t *testing.T) {
	lines, _ := runBatch(t, Options{DataDir: t.TempDir()}, []string{
		`{not valid json`,
		`{"jsonrpc":"1.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"no/such/method"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"does_not_exist"}}`,
		strings.Repeat("z", MaxLineBytes+16),
	})

	wantCodes := []int{
		ErrCodeParse,
		ErrCodeInvalidRequest,
		ErrCodeMethodNotFound,
		ErrCodeInvalidParams,
		ErrCodeInvalidRequest,
	}
	if len(lines) != len(wantCodes) {
		t.Fatalf("got %d responses, want %d: %v", len(lines), len(wantCodes), lines)
	}
	for i, want := range wantCodes {
		var resp Response
		if err := json.Unmarshal([]byte(lines[i]), &resp); err != nil {
			t.Fatalf("unmarshal response %d: %v", i, err)
		}
		if resp.Error == nil || resp.Error.Code != want {
			t.Fatalf("response[%d] error = %+v, want code %d", i, resp.Error, want)
		}
	}
}

func TestStdoutContainsOnlyValidJSONRPC(t *testing.T) {
	lines, stderr := runBatch(t, Options{
		DataDir:   t.TempDir(),
		MachineID: "box",
		OnAppend: func(_ memory.Event, _ string) error {
			return errors.New("spool unavailable")
		},
	}, []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{broken`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_append","arguments":{"repo_id":"demo-000000000001","type":"DECISION","content":"Diagnostics must go to stderr"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
	})

	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC frames on stdout, got %d: %v", len(lines), lines)
	}
	for i, line := range lines {
		var resp Response
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("stdout line %d is not valid JSON-RPC: %q (%v)", i, line, err)
		}
		if resp.JSONRPC != "2.0" {
			t.Fatalf("stdout line %d missing jsonrpc 2.0: %q", i, line)
		}
	}
	if !strings.Contains(stderr, "spool unavailable") {
		t.Fatalf("expected diagnostic hook error on stderr, got %q", stderr)
	}
}

func mustMarshal(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
