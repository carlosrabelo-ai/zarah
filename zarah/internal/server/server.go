package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/gitrepo"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/syncclient"
)

const (
	DefaultListenAddr    = "127.0.0.1:7842"
	MinServerTokenBytes  = 32
	MaxPushBatchEvents   = 50
	MaxPushBodyBytes     = 262144
	MaxHandoffBodyBytes  = 4096
	DefaultPullEventsLim = 100
	MaxPullEventsLimit   = 500
)

// Options configures the HTTP/REST sync server.
type Options struct {
	Listen       string
	Token        string
	Version      string
	DataDir      string
	Store        *memory.Store
	Index        *index.Index
	CommitWorker *gitrepo.CommitWorker
	AutoCommit   bool
	Stderr       io.Writer
	Now          func() time.Time
}

// Server serves zarah's authenticated /v1/* HTTP/REST API and optional mounted handlers.
type Server struct {
	listen       string
	token        string
	version      string
	dataDir      string
	store        *memory.Store
	idx          *index.Index
	commitWorker *gitrepo.CommitWorker
	autoCommit   bool
	stderr       io.Writer
	now          func() time.Time
	reconciler   *reconciler
	mux          *http.ServeMux
}

// NewServer validates listen address and bearer token length, then registers core routes.
func NewServer(opts Options) (*Server, error) {
	listen := strings.TrimSpace(opts.Listen)
	if listen == "" {
		listen = DefaultListenAddr
	}
	validatedListen, err := ValidateListenAddr(listen)
	if err != nil {
		return nil, err
	}
	if len(opts.Token) < MinServerTokenBytes {
		return nil, fmt.Errorf("zarah serve: bearer token must be at least %d bytes", MinServerTokenBytes)
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Store == nil {
		opts.Store = memory.NewStore(opts.DataDir, memory.DefaultCompactionConfig(), 0)
	}

	s := &Server{
		listen:       validatedListen,
		token:        opts.Token,
		version:      opts.Version,
		dataDir:      opts.DataDir,
		store:        opts.Store,
		idx:          opts.Index,
		commitWorker: opts.CommitWorker,
		autoCommit:   opts.AutoCommit,
		stderr:       opts.Stderr,
		now:          opts.Now,
		reconciler:   newReconciler(opts.Store, opts.Index, opts.CommitWorker, opts.Now),
		mux:          http.NewServeMux(),
	}

	s.mux.HandleFunc("GET /v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /v1/status", s.requireAuth(s.handleStatus))
	s.mux.HandleFunc("POST /v1/events", s.requireAuth(s.handlePostEvents))
	s.mux.HandleFunc("GET /v1/projects/{repoID}/state", s.requireAuth(s.handleGetState))
	s.mux.HandleFunc("GET /v1/projects/{repoID}/events", s.requireAuth(s.handleGetEvents))
	s.mux.HandleFunc("GET /v1/projects/{repoID}/handoff", s.requireAuth(s.handleGetHandoff))
	s.mux.HandleFunc("PUT /v1/projects/{repoID}/handoff", s.requireAuth(s.handlePutHandoff))
	s.mux.HandleFunc("POST /v1/search", s.requireAuth(s.handlePostSearch))
	return s, nil
}

// MountHandler mounts an additional handler (such as /zarah/) on the server mux.
func (s *Server) MountHandler(pattern string, h http.Handler) {
	s.mux.Handle(pattern, h)
}

// Handler returns the server's HTTP handler.
func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) newHTTPServer() *http.Server {
	return &http.Server{
		Addr:              s.listen,
		Handler:           s.mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

// ListenAndServe runs the HTTP server until ctx is canceled, shutting down gracefully.
func (s *Server) ListenAndServe(ctx context.Context) error {
	httpSrv := s.newHTTPServer()

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			return fmt.Errorf("shutdown http server: %w", err)
		}
		return <-errCh
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	expectedDigest := sha256.Sum256([]byte(s.token))
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		providedDigest := sha256.Sum256([]byte(strings.TrimPrefix(auth, "Bearer ")))
		if subtle.ConstantTimeCompare(providedDigest[:], expectedDigest[:]) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": s.version,
	})
}

func (s *Server) countProjects() int {
	base := filepath.Join(s.dataDir, "projects")
	entries, err := os.ReadDir(base)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() || !projectid.IsValidRepoID(e.Name()) {
			continue
		}
		dir := filepath.Join(base, e.Name())
		_, stateErr := os.Stat(filepath.Join(dir, "state.md"))
		_, handoffErr := os.Stat(filepath.Join(dir, "handoff.md"))
		if stateErr == nil || handoffErr == nil {
			n++
		}
	}
	return n
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	indexed := 0
	if s.idx != nil {
		if n, err := s.idx.EventCount(r.Context()); err == nil {
			indexed = n
		}
	}
	lastCommit := ""
	if s.commitWorker != nil {
		if t := s.commitWorker.LastCommitAt(); !t.IsZero() {
			lastCommit = t.UTC().Format(time.RFC3339)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"projects":        s.countProjects(),
		"indexed_events":  indexed,
		"git_auto_commit": s.autoCommit,
		"last_commit_at":  lastCommit,
	})
}

func (s *Server) handlePostEvents(w http.ResponseWriter, r *http.Request) {
	limited := http.MaxBytesReader(w, r.Body, MaxPushBodyBytes)
	body, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
				"error": fmt.Sprintf("request body exceeds %d bytes", MaxPushBodyBytes),
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body"})
		return
	}

	var req struct {
		Events []spool.SpoolEvent `json:"events"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid json: %v", err)})
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unexpected trailing json data"})
		return
	}
	if len(req.Events) > MaxPushBatchEvents {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("batch exceeds maximum of %d events", MaxPushBatchEvents),
		})
		return
	}

	results, revisions, err := s.reconciler.ApplyBatch(r.Context(), req.Events)
	if err != nil {
		fmt.Fprintf(s.stderr, "zarah serve: apply batch: %v\n", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, syncclient.PushResponse{
		Results:   results,
		Revisions: revisions,
	})
}

func computeStateETag(rev uint64, raw []byte) string {
	sum := sha256.Sum256(raw)
	return fmt.Sprintf(`"rev-%d-%s"`, rev, hex.EncodeToString(sum[:8]))
}

func (s *Server) handleGetState(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	if !projectid.IsValidRepoID(repoID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid repo_id"})
		return
	}
	raw, err := os.ReadFile(s.store.StatePath(repoID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	doc, err := memory.ParseState(raw)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "corrupt state file"})
		return
	}
	etag := computeStateETag(doc.Frontmatter.Revision, raw)
	w.Header().Set("ETag", etag)
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, syncclient.PullStateResult{
		RepoID:        repoID,
		Revision:      doc.Frontmatter.Revision,
		UpdatedAt:     doc.Frontmatter.UpdatedAt,
		TokenEstimate: doc.Frontmatter.TokenEstimate,
		StateMarkdown: string(raw),
	})
}
