package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/bootstrap"
	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/syncclient"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func (s *Server) handleGetEvents(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	if !projectid.IsValidRepoID(repoID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid repo_id"})
		return
	}

	since := strings.TrimSpace(r.URL.Query().Get("since"))
	if since != "" {
		if _, err := uuidv7.Parse(since); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid since cursor"})
			return
		}
	}

	limit := DefaultPullEventsLim
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return
		}
		if n > MaxPullEventsLimit {
			n = MaxPullEventsLimit
		}
		limit = n
	}

	allEvents, err := s.store.LoadAllEvents(repoID)
	if err != nil {
		fmt.Fprintf(s.stderr, "zarah serve: load events for %s: %v\n", repoID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	remoteURL := ""
	if stateDoc, ok, err := s.store.LoadState(repoID); err == nil && ok {
		remoteURL = stateDoc.Frontmatter.RemoteURL
	}

	sort.Slice(allEvents, func(i, j int) bool {
		return uuidv7.Compare(allEvents[i].ID, allEvents[j].ID) < 0
	})

	var filtered []spool.SpoolEvent
	hasMore := false
	for _, ev := range allEvents {
		idStr := ev.ID.String()
		if since != "" && idStr <= since {
			continue
		}
		if len(filtered) >= limit {
			hasMore = true
			break
		}
		filtered = append(filtered, spool.FromMemoryEvent(ev, remoteURL))
	}
	if filtered == nil {
		filtered = []spool.SpoolEvent{}
	}
	nextSince := ""
	if len(filtered) > 0 {
		nextSince = filtered[len(filtered)-1].EventID
	}
	writeJSON(w, http.StatusOK, syncclient.PullEventsResponse{
		RepoID:    repoID,
		Events:    filtered,
		HasMore:   hasMore,
		NextSince: nextSince,
	})
}

func (s *Server) handleGetHandoff(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	if !projectid.IsValidRepoID(repoID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid repo_id"})
		return
	}
	doc, ok, err := handoff.Load(s.store, repoID)
	if err != nil {
		fmt.Fprintf(s.stderr, "zarah serve: load handoff %s: %v\n", repoID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	rawMD, err := handoff.Render(doc)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "render handoff failed"})
		return
	}
	type handoffResponse struct {
		handoff.HandoffDoc
		Markdown string `json:"markdown"`
	}
	writeJSON(w, http.StatusOK, handoffResponse{
		HandoffDoc: doc,
		Markdown:   string(rawMD),
	})
}

func (s *Server) handlePutHandoff(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	if !projectid.IsValidRepoID(repoID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid repo_id"})
		return
	}
	limited := http.MaxBytesReader(w, r.Body, MaxHandoffBodyBytes)
	body, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
				"error": fmt.Sprintf("request body exceeds %d bytes", MaxHandoffBodyBytes),
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body"})
		return
	}

	var doc handoff.HandoffDoc
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid json: %v", err)})
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unexpected trailing json data"})
		return
	}
	if doc.RepoID == "" {
		doc.RepoID = repoID
	} else if doc.RepoID != repoID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "repo_id mismatch"})
		return
	}
	newTime, err := time.Parse(time.RFC3339, doc.CreatedAt)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "created_at must be a valid RFC3339 timestamp"})
		return
	}
	if _, err := time.Parse(time.RFC3339, doc.ExpiresAt); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expires_at must be a valid RFC3339 timestamp"})
		return
	}
	if len(doc.FromAgent) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "from_agent exceeds maximum length of 64 bytes"})
		return
	}
	if len(doc.Summary) > handoff.MaxFieldBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("summary exceeds maximum length of %d bytes", handoff.MaxFieldBytes)})
		return
	}
	if len(doc.NextStep) > handoff.MaxFieldBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("next_step exceeds maximum length of %d bytes", handoff.MaxFieldBytes)})
		return
	}
	if len(doc.Branch) > 256 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "branch exceeds maximum length of 256 bytes"})
		return
	}
	if bootstrap.ContainsSecret(doc.Summary) || bootstrap.ContainsSecret(doc.NextStep) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "handoff contains secret pattern"})
		return
	}

	rendered, err := handoff.Render(doc)
	if err != nil || len(rendered) > handoff.MaxBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid handoff document"})
		return
	}

	updated := false
	existingCreated := ""
	err = s.store.WithLock(repoID, func() error {
		existing, ok, lErr := loadHandoffUnlocked(s.store, repoID)
		if lErr != nil {
			return lErr
		}
		if ok {
			existingCreated = existing.CreatedAt
			if existTime, pErr := time.Parse(time.RFC3339, existing.CreatedAt); pErr == nil && newTime.UTC().Before(existTime.UTC()) {
				return nil
			}
		}
		if wErr := handoff.WriteAtomic(s.store, doc); wErr != nil {
			return wErr
		}
		updated = true
		return nil
	})
	if err != nil {
		fmt.Fprintf(s.stderr, "zarah serve: put handoff %s: %v\n", repoID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	if updated && s.commitWorker != nil {
		s.commitWorker.MarkDirty(repoID, 1)
	}
	reportedTS := doc.CreatedAt
	if !updated && existingCreated != "" {
		reportedTS = existingCreated
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":    updated,
		"created_at": reportedTS,
	})
}

func loadHandoffUnlocked(store *memory.Store, repoID string) (handoff.HandoffDoc, bool, error) {
	// Read directly since caller already holds store.WithLock(repoID).
	return handoff.LoadUnlocked(store, repoID)
}

func (s *Server) handlePostSearch(w http.ResponseWriter, r *http.Request) {
	const maxSearchBodyBytes = 64 << 10
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSearchBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
				"error": fmt.Sprintf("request body exceeds %d bytes", maxSearchBodyBytes),
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body"})
		return
	}
	var req struct {
		Query  string   `json:"query"`
		RepoID string   `json:"repo_id"`
		Types  []string `json:"types"`
		Limit  int      `json:"limit"`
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
	if strings.TrimSpace(req.Query) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "query cannot be empty"})
		return
	}
	if req.RepoID != "" && !projectid.IsValidRepoID(req.RepoID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid repo_id"})
		return
	}
	var types []memory.EventType
	for _, raw := range req.Types {
		t, err := memory.ParseEventType(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		types = append(types, t)
	}
	if s.idx == nil {
		writeJSON(w, http.StatusOK, map[string]any{"total": 0, "hits": []index.SearchHit{}})
		return
	}
	hits, err := s.idx.Search(r.Context(), index.SearchRequest{
		Query:  req.Query,
		RepoID: req.RepoID,
		Types:  types,
		Limit:  req.Limit,
	})
	if err != nil {
		fmt.Fprintf(s.stderr, "zarah serve: search: %v\n", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total": len(hits),
		"hits":  hits,
	})
}
