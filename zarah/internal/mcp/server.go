package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
)

// Server serves JSON-RPC 2.0 MCP requests over newline-delimited stdio streams.
type Server struct {
	version  string
	registry *toolRegistry
	stderr   io.Writer
}

type initializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ServerInfo      serverInfo     `json:"serverInfo"`
}

type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// NewServer creates a Server configured with opts and built-in memory tools.
func NewServer(opts Options) *Server {
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	return &Server{
		version:  opts.Version,
		registry: newToolRegistry(opts),
		stderr:   opts.Stderr,
	}
}

// RegisterTool adds or replaces a tool descriptor and handler in the server registry.
func (s *Server) RegisterTool(def ToolDefinition, fn ToolHandler) {
	s.registry.register(def, fn)
}

// Serve processes newline-delimited JSON-RPC 2.0 frames from r and writes
// responses to w until EOF or ctx cancellation.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 64*1024)

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		line, err := ReadLine(br)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if errors.Is(err, ErrLineTooLong) {
			if wErr := WriteResponse(w, NewErrorResponse(nil, ErrCodeInvalidRequest, "Invalid Request")); wErr != nil {
				return wErr
			}
			continue
		}
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}

		req, rpcErr := ParseRequest(line)
		if rpcErr != nil {
			if wErr := WriteResponse(w, NewErrorResponse(req.ID, rpcErr.Code, rpcErr.Message)); wErr != nil {
				return wErr
			}
			continue
		}

		resp, send := s.dispatch(ctx, req)
		if !send {
			continue
		}
		if wErr := WriteResponse(w, resp); wErr != nil {
			return wErr
		}
	}
}

func (s *Server) dispatch(ctx context.Context, req Request) (Response, bool) {
	if req.Method == "notifications/initialized" {
		return Response{}, false
	}

	if req.IsNotification() {
		// Notifications never emit a JSON-RPC response.
		return Response{}, false
	}

	switch req.Method {
	case "initialize":
		return NewResultResponse(req.ID, initializeResult{
			ProtocolVersion: ProtocolVersion,
			Capabilities:    map[string]any{"tools": map[string]any{}},
			ServerInfo: serverInfo{
				Name:    "zarah",
				Version: s.version,
			},
		}), true

	case "ping":
		return NewResultResponse(req.ID, map[string]any{}), true

	case "tools/list":
		return NewResultResponse(req.ID, s.registry.list()), true

	case "tools/call":
		result, rpcErr := s.registry.call(ctx, req.Params)
		if rpcErr != nil {
			return NewErrorResponse(req.ID, rpcErr.Code, rpcErr.Message), true
		}
		return NewResultResponse(req.ID, result), true

	default:
		return NewErrorResponse(req.ID, ErrCodeMethodNotFound, "Method not found"), true
	}
}

func decodeToolText(raw json.RawMessage, dst any) error {
	var res ToolCallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	if len(res.Content) == 0 {
		return errors.New("empty tool content")
	}
	return json.Unmarshal([]byte(res.Content[0].Text), dst)
}
