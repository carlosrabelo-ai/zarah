package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// Server serves JSON-RPC 2.0 MCP requests over newline-delimited stdio streams.
type Server struct {
	version      string
	registry     *toolRegistry
	stderr       io.Writer
	rootsTimeout time.Duration

	writeMu sync.Mutex

	rootsMu             sync.Mutex
	clientSupportsRoots bool
	initRoots           []string
	clientRoots         []string
	rootsFetched        bool
	rootsSeq            uint64
	pendingRoots        map[string]chan struct{}
	activePendingCh     chan struct{}
	activeWriter        io.Writer
	readerDone          chan struct{}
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

type initializeParams struct {
	Capabilities struct {
		Roots json.RawMessage `json:"roots"`
	} `json:"capabilities"`
	RootURI          string `json:"rootUri"`
	RootPath         string `json:"rootPath"`
	WorkspaceFolders []struct {
		URI string `json:"uri"`
	} `json:"workspaceFolders"`
}

type rootsListResult struct {
	Roots []struct {
		URI string `json:"uri"`
	} `json:"roots"`
}

type inboundFrame struct {
	line []byte
	err  error
}

// NewServer creates a Server configured with opts and built-in memory tools.
func NewServer(opts Options) *Server {
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	if opts.RootsTimeout <= 0 {
		opts.RootsTimeout = 1500 * time.Millisecond
	}
	s := &Server{
		version:      opts.Version,
		registry:     newToolRegistry(opts),
		stderr:       opts.Stderr,
		rootsTimeout: opts.RootsTimeout,
		pendingRoots: make(map[string]chan struct{}),
	}
	s.registry.rootsProvider = s.effectiveRoots
	return s
}

// ResolveScope resolves the target repository scope using the server's workspace
// resolution chain (explicit arguments, server defaults, MCP client roots,
// workspace environment variables, validated CWD, and inherited PWD).
func (s *Server) ResolveScope(ctx context.Context, projectPath, repoIDFlag string, useGlobal bool) (ResolvedScope, bool, error) {
	return s.registry.resolveScope(ctx, projectPath, repoIDFlag, useGlobal)
}

// RegisterTool adds or replaces a tool descriptor and handler in the server registry.
func (s *Server) RegisterTool(def ToolDefinition, fn ToolHandler) {
	s.registry.register(def, fn)
}

func (s *Server) writeResponse(w io.Writer, resp Response) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return WriteResponse(w, resp)
}

func (s *Server) writeRequest(w io.Writer, req Request) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return WriteRequest(w, req)
}

func (s *Server) recordInitializeParams(raw json.RawMessage) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return
	}
	var params initializeParams
	if err := json.Unmarshal(trimmed, &params); err != nil {
		return
	}

	rawRoots := bytes.TrimSpace(params.Capabilities.Roots)
	supportsRoots := len(rawRoots) > 0 && !bytes.Equal(rawRoots, []byte("null"))

	var initRoots []string
	for _, wf := range params.WorkspaceFolders {
		if wf.URI != "" {
			initRoots = append(initRoots, wf.URI)
		}
	}
	if params.RootURI != "" {
		initRoots = append(initRoots, params.RootURI)
	}
	if params.RootPath != "" {
		initRoots = append(initRoots, params.RootPath)
	}

	s.rootsMu.Lock()
	s.clientSupportsRoots = supportsRoots
	if len(initRoots) > 0 {
		s.initRoots = initRoots
	}
	s.rootsMu.Unlock()
}

func (s *Server) triggerRootsList() chan struct{} {
	s.rootsMu.Lock()
	if s.activeWriter == nil || !s.clientSupportsRoots {
		s.rootsMu.Unlock()
		return nil
	}
	w := s.activeWriter
	s.rootsSeq++
	idRaw := json.RawMessage(fmt.Sprintf(`"zarah-roots-%d"`, s.rootsSeq))
	idKey := string(idRaw)
	ch := make(chan struct{})
	s.pendingRoots[idKey] = ch
	s.activePendingCh = ch
	s.rootsMu.Unlock()

	if err := s.writeRequest(w, Request{
		JSONRPC: "2.0",
		ID:      idRaw,
		Method:  "roots/list",
	}); err != nil {
		fmt.Fprintf(s.stderr, "zarah mcp: send roots/list: %v\n", err)
		s.rootsMu.Lock()
		if cur, ok := s.pendingRoots[idKey]; ok && cur == ch {
			delete(s.pendingRoots, idKey)
			close(ch)
		}
		if s.activePendingCh == ch {
			s.activePendingCh = nil
		}
		s.rootsFetched = true
		s.rootsMu.Unlock()
		return nil
	}
	return ch
}

func (s *Server) handleClientResponse(resp ClientResponse) {
	idKey := string(normalizeID(resp.ID))

	s.rootsMu.Lock()
	ch, ok := s.pendingRoots[idKey]
	if !ok {
		s.rootsMu.Unlock()
		return
	}
	delete(s.pendingRoots, idKey)
	if s.activePendingCh == ch {
		s.activePendingCh = nil
	}
	if resp.Error != nil {
		fmt.Fprintf(s.stderr, "zarah mcp: roots/list error (%d): %s\n", resp.Error.Code, resp.Error.Message)
		s.clientRoots = nil
	} else if len(bytes.TrimSpace(resp.Result)) > 0 {
		var parsed rootsListResult
		if err := json.Unmarshal(resp.Result, &parsed); err != nil {
			fmt.Fprintf(s.stderr, "zarah mcp: decode roots/list result: %v\n", err)
			s.clientRoots = nil
		} else {
			uris := make([]string, 0, len(parsed.Roots))
			for _, rt := range parsed.Roots {
				if rt.URI != "" {
					uris = append(uris, rt.URI)
				}
			}
			s.clientRoots = uris
		}
	}
	s.rootsFetched = true
	close(ch)
	s.rootsMu.Unlock()
}

func (s *Server) waitForRoots(ctx context.Context, ch, done chan struct{}) {
	timer := time.NewTimer(s.rootsTimeout)
	defer timer.Stop()

	select {
	case <-ch:
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
	}
}

func (s *Server) effectiveRoots(ctx context.Context) []string {
	s.rootsMu.Lock()
	pending := s.activePendingCh
	done := s.readerDone
	shouldTrigger := pending == nil && s.clientSupportsRoots && !s.rootsFetched && s.activeWriter != nil
	s.rootsMu.Unlock()

	if pending != nil {
		s.waitForRoots(ctx, pending, done)
	} else if shouldTrigger {
		if ch := s.triggerRootsList(); ch != nil {
			s.waitForRoots(ctx, ch, done)
		}
	}

	s.rootsMu.Lock()
	defer s.rootsMu.Unlock()
	if len(s.clientRoots) > 0 {
		out := make([]string, len(s.clientRoots))
		copy(out, s.clientRoots)
		return out
	}
	if len(s.initRoots) > 0 {
		out := make([]string, len(s.initRoots))
		copy(out, s.initRoots)
		return out
	}
	return nil
}

// Serve processes newline-delimited JSON-RPC 2.0 frames from r and writes
// responses to w until EOF or ctx cancellation.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 64*1024)
	readerDone := make(chan struct{})
	inbound := make(chan inboundFrame, 32)

	s.rootsMu.Lock()
	s.activeWriter = w
	s.readerDone = readerDone
	s.rootsMu.Unlock()
	defer func() {
		s.rootsMu.Lock()
		if s.activeWriter == w {
			s.activeWriter = nil
		}
		if s.readerDone == readerDone {
			s.readerDone = nil
		}
		s.rootsMu.Unlock()
	}()

	go func() {
		defer close(readerDone)
		defer close(inbound)
		for {
			line, err := ReadLine(br)
			if errors.Is(err, io.EOF) {
				return
			}
			if err == nil && len(bytes.TrimSpace(line)) > 0 {
				if clientResp, ok := TryParseClientResponse(line); ok {
					s.handleClientResponse(clientResp)
					continue
				}
			}
			select {
			case inbound <- inboundFrame{line: line, err: err}:
			case <-ctx.Done():
				return
			}
		}
	}()

	for {
		var frame inboundFrame
		var ok bool
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame, ok = <-inbound:
			if !ok {
				return nil
			}
		}

		if errors.Is(frame.err, ErrLineTooLong) {
			if wErr := s.writeResponse(w, NewErrorResponse(nil, ErrCodeInvalidRequest, "Invalid Request")); wErr != nil {
				return wErr
			}
			continue
		}
		if frame.err != nil {
			return frame.err
		}
		if len(bytes.TrimSpace(frame.line)) == 0 {
			continue
		}

		req, rpcErr := ParseRequest(frame.line)
		if rpcErr != nil {
			if wErr := s.writeResponse(w, NewErrorResponse(req.ID, rpcErr.Code, rpcErr.Message)); wErr != nil {
				return wErr
			}
			continue
		}

		resp, send := s.dispatch(ctx, req)
		if !send {
			continue
		}
		if wErr := s.writeResponse(w, resp); wErr != nil {
			return wErr
		}
	}
}

func (s *Server) dispatch(ctx context.Context, req Request) (Response, bool) {
	if req.Method == "notifications/initialized" {
		s.rootsMu.Lock()
		shouldTrigger := s.clientSupportsRoots && !s.rootsFetched && s.activePendingCh == nil
		s.rootsMu.Unlock()
		if shouldTrigger {
			s.triggerRootsList()
		}
		return Response{}, false
	}

	if req.Method == "notifications/roots/list_changed" {
		s.rootsMu.Lock()
		supports := s.clientSupportsRoots
		if supports {
			s.rootsFetched = false
		}
		s.rootsMu.Unlock()
		if supports {
			s.triggerRootsList()
		}
		return Response{}, false
	}

	if req.IsNotification() {
		// Notifications never emit a JSON-RPC response.
		return Response{}, false
	}

	switch req.Method {
	case "initialize":
		s.recordInitializeParams(req.Params)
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
