package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	ProtocolVersion = "2024-11-05"
	MaxLineBytes    = 1048576 // 1 MiB

	ErrCodeParse          = -32700
	ErrCodeInvalidRequest = -32600
	ErrCodeMethodNotFound = -32601
	ErrCodeInvalidParams  = -32602
	ErrCodeInternal       = -32603
)

// ErrLineTooLong is returned when an incoming JSON-RPC line exceeds MaxLineBytes.
var ErrLineTooLong = errors.New("json-rpc line exceeds maximum length of 1048576 bytes")

// Request represents a parsed JSON-RPC 2.0 request or notification frame.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// IsNotification reports whether the frame omits the id field.
func (r Request) IsNotification() bool {
	return len(bytes.TrimSpace(r.ID)) == 0
}

// RPCError represents a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Response represents a JSON-RPC 2.0 response frame.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// ClientResponse represents a parsed JSON-RPC 2.0 response frame sent by the client
// (for example, in reply to a server-initiated roots/list request).
type ClientResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

func normalizeID(id json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(id)
	if len(trimmed) == 0 {
		return json.RawMessage("null")
	}
	return json.RawMessage(append([]byte(nil), trimmed...))
}

// NewResultResponse constructs a JSON-RPC 2.0 success response echoing id.
func NewResultResponse(id json.RawMessage, result any) Response {
	return Response{
		JSONRPC: "2.0",
		ID:      normalizeID(id),
		Result:  result,
	}
}

// NewErrorResponse constructs a JSON-RPC 2.0 error response echoing id.
func NewErrorResponse(id json.RawMessage, code int, message string) Response {
	return Response{
		JSONRPC: "2.0",
		ID:      normalizeID(id),
		Error: &RPCError{
			Code:    code,
			Message: message,
		},
	}
}

// ParseRequest parses and validates a single JSON-RPC 2.0 request line.
// When returning an RPCError for an invalid object, req.ID is populated when
// present so the caller can echo the request ID in the error response.
func ParseRequest(line []byte) (Request, *RPCError) {
	if len(line) > MaxLineBytes {
		return Request{}, &RPCError{Code: ErrCodeInvalidRequest, Message: "Invalid Request"}
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(line, &obj); err != nil {
		if !json.Valid(line) {
			return Request{}, &RPCError{Code: ErrCodeParse, Message: "Parse error"}
		}
		return Request{}, &RPCError{Code: ErrCodeInvalidRequest, Message: "Invalid Request"}
	}
	if obj == nil {
		return Request{}, &RPCError{Code: ErrCodeInvalidRequest, Message: "Invalid Request"}
	}

	var req Request
	if rawID, ok := obj["id"]; ok {
		req.ID = append(json.RawMessage(nil), bytes.TrimSpace(rawID)...)
	}

	rawVersion, ok := obj["jsonrpc"]
	if !ok {
		return req, &RPCError{Code: ErrCodeInvalidRequest, Message: "Invalid Request"}
	}
	if err := json.Unmarshal(rawVersion, &req.JSONRPC); err != nil || req.JSONRPC != "2.0" {
		return req, &RPCError{Code: ErrCodeInvalidRequest, Message: "Invalid Request"}
	}

	rawMethod, ok := obj["method"]
	if !ok {
		return req, &RPCError{Code: ErrCodeInvalidRequest, Message: "Invalid Request"}
	}
	if err := json.Unmarshal(rawMethod, &req.Method); err != nil || req.Method == "" {
		return req, &RPCError{Code: ErrCodeInvalidRequest, Message: "Invalid Request"}
	}

	if rawParams, ok := obj["params"]; ok {
		req.Params = append(json.RawMessage(nil), bytes.TrimSpace(rawParams)...)
	}
	return req, nil
}

// ReadLine reads one newline-delimited frame from r, enforcing MaxLineBytes.
// When a line exceeds MaxLineBytes, remaining bytes up to the next '\n' (or EOF)
// are drained so subsequent frames stay synchronized, and ErrLineTooLong is returned.
func ReadLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	tooLong := false
	for {
		frag, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if !tooLong {
				if len(buf)+len(frag) > MaxLineBytes {
					tooLong = true
					buf = nil
				} else {
					buf = append(buf, frag...)
				}
			}
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("read json-rpc line: %w", err)
		}
		trimmed := bytes.TrimSuffix(frag, []byte("\n"))
		trimmed = bytes.TrimSuffix(trimmed, []byte("\r"))
		if tooLong || len(buf)+len(trimmed) > MaxLineBytes {
			return nil, ErrLineTooLong
		}
		if errors.Is(err, io.EOF) && len(buf) == 0 && len(frag) == 0 {
			return nil, io.EOF
		}
		buf = append(buf, trimmed...)
		return buf, nil
	}
}

// TryParseClientResponse parses line as a JSON-RPC 2.0 response frame from the client.
// It returns (resp, true) only when line is a valid JSON object with jsonrpc "2.0",
// no "method" field, a non-empty "id", and either "result" or "error".
func TryParseClientResponse(line []byte) (ClientResponse, bool) {
	if len(line) > MaxLineBytes {
		return ClientResponse{}, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(line, &obj); err != nil || obj == nil {
		return ClientResponse{}, false
	}
	if _, hasMethod := obj["method"]; hasMethod {
		return ClientResponse{}, false
	}
	rawVersion, hasVersion := obj["jsonrpc"]
	if !hasVersion {
		return ClientResponse{}, false
	}
	var version string
	if err := json.Unmarshal(rawVersion, &version); err != nil || version != "2.0" {
		return ClientResponse{}, false
	}
	rawID, hasID := obj["id"]
	if !hasID {
		return ClientResponse{}, false
	}
	trimmedID := bytes.TrimSpace(rawID)
	if len(trimmedID) == 0 {
		return ClientResponse{}, false
	}
	rawResult, hasResult := obj["result"]
	rawError, hasError := obj["error"]
	if !hasResult && !hasError {
		return ClientResponse{}, false
	}

	resp := ClientResponse{
		JSONRPC: "2.0",
		ID:      append(json.RawMessage(nil), trimmedID...),
	}
	if hasResult {
		resp.Result = append(json.RawMessage(nil), bytes.TrimSpace(rawResult)...)
	}
	if hasError && len(bytes.TrimSpace(rawError)) > 0 && !bytes.Equal(bytes.TrimSpace(rawError), []byte("null")) {
		var rpcErr RPCError
		if err := json.Unmarshal(rawError, &rpcErr); err != nil {
			return ClientResponse{}, false
		}
		resp.Error = &rpcErr
	}
	return resp, true
}

// WriteRequest writes a server-initiated JSON-RPC 2.0 request as a single compact
// JSON line terminated by '\n'.
func WriteRequest(w io.Writer, req Request) error {
	if req.JSONRPC == "" {
		req.JSONRPC = "2.0"
	}
	data, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal json-rpc request: %w", err)
	}
	data = append(data, '\n')
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write json-rpc request: %w", err)
	}
	return nil
}

// WriteResponse writes resp as a single compact JSON line terminated by '\n'.
func WriteResponse(w io.Writer, resp Response) error {
	if resp.JSONRPC == "" {
		resp.JSONRPC = "2.0"
	}
	resp.ID = normalizeID(resp.ID)
	data, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal json-rpc response: %w", err)
	}
	data = append(data, '\n')
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write json-rpc response: %w", err)
	}
	return nil
}
