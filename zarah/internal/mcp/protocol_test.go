package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestParseRequestValidAndNotifications(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		wantID   string
		wantNote bool
		wantMeth string
	}{
		{
			name:     "numeric id",
			line:     `{"jsonrpc":"2.0","id":1,"method":"ping"}`,
			wantID:   "1",
			wantNote: false,
			wantMeth: "ping",
		},
		{
			name:     "string id",
			line:     `{"jsonrpc":"2.0","id":"req-1","method":"tools/list","params":{}}`,
			wantID:   `"req-1"`,
			wantNote: false,
			wantMeth: "tools/list",
		},
		{
			name:     "notification without id",
			line:     `{"jsonrpc":"2.0","method":"notifications/initialized"}`,
			wantID:   "",
			wantNote: true,
			wantMeth: "notifications/initialized",
		},
		{
			name:     "explicit null id",
			line:     `{"jsonrpc":"2.0","id":null,"method":"ping"}`,
			wantID:   "null",
			wantNote: false,
			wantMeth: "ping",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, rpcErr := ParseRequest([]byte(tc.line))
			if rpcErr != nil {
				t.Fatalf("unexpected RPC error: %+v", rpcErr)
			}
			if string(req.ID) != tc.wantID {
				t.Fatalf("ID = %q, want %q", string(req.ID), tc.wantID)
			}
			if req.IsNotification() != tc.wantNote {
				t.Fatalf("IsNotification = %v, want %v", req.IsNotification(), tc.wantNote)
			}
			if req.Method != tc.wantMeth {
				t.Fatalf("Method = %q, want %q", req.Method, tc.wantMeth)
			}
		})
	}
}

func TestParseRequestErrors(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		wantCode int
		wantID   string
	}{
		{name: "malformed json", line: `{bad json`, wantCode: ErrCodeParse},
		{name: "truncated json", line: `{"jsonrpc":"2.0"`, wantCode: ErrCodeParse},
		{name: "array json", line: `[]`, wantCode: ErrCodeInvalidRequest},
		{name: "number json", line: `123`, wantCode: ErrCodeInvalidRequest},
		{name: "null json", line: `null`, wantCode: ErrCodeInvalidRequest},
		{name: "missing jsonrpc", line: `{"id":1,"method":"ping"}`, wantCode: ErrCodeInvalidRequest, wantID: "1"},
		{name: "wrong jsonrpc version", line: `{"jsonrpc":"1.0","id":"a","method":"ping"}`, wantCode: ErrCodeInvalidRequest, wantID: `"a"`},
		{name: "missing method", line: `{"jsonrpc":"2.0","id":2}`, wantCode: ErrCodeInvalidRequest, wantID: "2"},
		{name: "non-string method", line: `{"jsonrpc":"2.0","id":3,"method":42}`, wantCode: ErrCodeInvalidRequest, wantID: "3"},
		{name: "empty method", line: `{"jsonrpc":"2.0","id":4,"method":""}`, wantCode: ErrCodeInvalidRequest, wantID: "4"},
		{name: "oversize direct parse", line: strings.Repeat("a", MaxLineBytes+1), wantCode: ErrCodeInvalidRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, rpcErr := ParseRequest([]byte(tc.line))
			if rpcErr == nil {
				t.Fatalf("expected RPC error %d, got nil", tc.wantCode)
			}
			if rpcErr.Code != tc.wantCode {
				t.Fatalf("error code = %d, want %d (msg=%q)", rpcErr.Code, tc.wantCode, rpcErr.Message)
			}
			if tc.wantID != "" && string(req.ID) != tc.wantID {
				t.Fatalf("echoed ID = %q, want %q", string(req.ID), tc.wantID)
			}
		})
	}
}

func TestReadLineAndMaxLineLimit(t *testing.T) {
	exactLine := strings.Repeat("x", MaxLineBytes)
	tooLongLine := strings.Repeat("y", MaxLineBytes+1)
	stream := strings.Join([]string{
		`{"first":1}`,
		"crlf-line\r",
		exactLine,
		tooLongLine,
		`{"after":true}`,
	}, "\n") // last line intentionally has no trailing newline

	r := bufio.NewReader(strings.NewReader(stream))

	got, err := ReadLine(r)
	if err != nil || string(got) != `{"first":1}` {
		t.Fatalf("line 1: got=%q err=%v", string(got), err)
	}

	got, err = ReadLine(r)
	if err != nil || string(got) != "crlf-line" {
		t.Fatalf("line 2 (CRLF): got=%q err=%v", string(got), err)
	}

	got, err = ReadLine(r)
	if err != nil || len(got) != MaxLineBytes {
		t.Fatalf("line 3 (exact max): len=%d err=%v", len(got), err)
	}

	if _, err := ReadLine(r); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("line 4 (over max): expected ErrLineTooLong, got %v", err)
	}

	got, err = ReadLine(r)
	if err != nil || string(got) != `{"after":true}` {
		t.Fatalf("line 5 (post-oversize resync): got=%q err=%v", string(got), err)
	}

	if _, err := ReadLine(r); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF, got %v", err)
	}
}

func TestWriteResponseNewlineDelimited(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteResponse(&buf, NewResultResponse(json.RawMessage(`42`), map[string]any{"ok": true})); err != nil {
		t.Fatalf("write numeric result: %v", err)
	}
	if err := WriteResponse(&buf, NewErrorResponse(json.RawMessage(`"req-7"`), ErrCodeParse, "Parse error")); err != nil {
		t.Fatalf("write string error: %v", err)
	}
	if err := WriteResponse(&buf, NewErrorResponse(nil, ErrCodeInvalidRequest, "Invalid Request")); err != nil {
		t.Fatalf("write null-id error: %v", err)
	}

	raw := buf.String()
	if !strings.HasSuffix(raw, "\n") {
		t.Fatalf("expected trailing newline, got %q", raw)
	}
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON lines, got %d:\n%s", len(lines), raw)
	}

	var r1, r2, r3 Response
	if err := json.Unmarshal([]byte(lines[0]), &r1); err != nil {
		t.Fatalf("unmarshal line 1: %v", err)
	}
	if string(r1.ID) != "42" || r1.JSONRPC != "2.0" || r1.Error != nil {
		t.Fatalf("unexpected r1: %+v", r1)
	}

	if err := json.Unmarshal([]byte(lines[1]), &r2); err != nil {
		t.Fatalf("unmarshal line 2: %v", err)
	}
	if string(r2.ID) != `"req-7"` || r2.Error == nil || r2.Error.Code != ErrCodeParse {
		t.Fatalf("unexpected r2: %+v", r2)
	}

	if err := json.Unmarshal([]byte(lines[2]), &r3); err != nil {
		t.Fatalf("unmarshal line 3: %v", err)
	}
	if string(r3.ID) != "null" || r3.Error == nil || r3.Error.Code != ErrCodeInvalidRequest {
		t.Fatalf("unexpected r3: %+v", r3)
	}
}

func TestTryParseClientResponse(t *testing.T) {
	t.Run("result response", func(t *testing.T) {
		resp, ok := TryParseClientResponse([]byte(`{"jsonrpc":"2.0","id":"zarah-roots-1","result":{"roots":[{"uri":"file:///tmp/repo"}]}}`))
		if !ok {
			t.Fatal("expected ok=true for valid result response")
		}
		if string(resp.ID) != `"zarah-roots-1"` || resp.Error != nil || !strings.Contains(string(resp.Result), "file:///tmp/repo") {
			t.Fatalf("unexpected parsed client response: %+v", resp)
		}
	})

	t.Run("error response", func(t *testing.T) {
		resp, ok := TryParseClientResponse([]byte(`{"jsonrpc":"2.0","id":7,"error":{"code":-32601,"message":"Method not found"}}`))
		if !ok {
			t.Fatal("expected ok=true for valid error response")
		}
		if string(resp.ID) != "7" || resp.Error == nil || resp.Error.Code != ErrCodeMethodNotFound {
			t.Fatalf("unexpected parsed client error response: %+v", resp)
		}
	})

	rejected := []struct {
		name string
		line string
	}{
		{name: "malformed json", line: `{bad`},
		{name: "wrong jsonrpc", line: `{"jsonrpc":"1.0","id":1,"result":{}}`},
		{name: "has method", line: `{"jsonrpc":"2.0","id":1,"method":"ping","result":{}}`},
		{name: "missing id", line: `{"jsonrpc":"2.0","result":{}}`},
		{name: "no result or error", line: `{"jsonrpc":"2.0","id":2}`},
		{name: "invalid error object", line: `{"jsonrpc":"2.0","id":2,"error":"bad"}`},
		{name: "oversize line", line: strings.Repeat("a", MaxLineBytes+1)},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := TryParseClientResponse([]byte(tc.line)); ok {
				t.Fatalf("expected ok=false for %s", tc.line)
			}
		})
	}
}

func TestWriteRequestNewlineDelimited(t *testing.T) {
	var buf bytes.Buffer
	err := WriteRequest(&buf, Request{
		ID:     json.RawMessage(`"zarah-roots-1"`),
		Method: "roots/list",
	})
	if err != nil {
		t.Fatalf("WriteRequest: %v", err)
	}
	raw := buf.String()
	if !strings.HasSuffix(raw, "\n") || strings.Count(raw, "\n") != 1 {
		t.Fatalf("expected single newline-terminated line, got %q", raw)
	}
	var req Request
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unmarshal written request: %v", err)
	}
	if req.JSONRPC != "2.0" || string(req.ID) != `"zarah-roots-1"` || req.Method != "roots/list" {
		t.Fatalf("unexpected request: %+v", req)
	}
}
