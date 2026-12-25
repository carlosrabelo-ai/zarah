package index

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

const (
	DefaultSearchLimit = 10
	MaxSearchLimit     = 50
	maxCandidateRows   = 200
	decayFloor         = 0.3
	decayScale         = 0.7
	decayWindowDays    = 30.0
	activeStateBoost   = 1.15
)

var dateOnlyPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// SearchRequest specifies parameters for an FTS5 BM25 search query.
type SearchRequest struct {
	Query  string
	RepoID string             // empty = all projects
	Types  []memory.EventType // empty = all types
	Tags   []string           // exact lowercase tag match (AND semantics)
	Since  string             // inclusive lower bound (YYYY-MM-DD or RFC3339 UTC)
	Until  string             // inclusive upper bound (YYYY-MM-DD or RFC3339 UTC)
	Raw    bool               // when true, disable recency decay and active-state boost
	Limit  int                // default 10, clamped to [1, 50]
	Now    time.Time          // optional clock override for deterministic tests
}

// SearchHit represents one ranked FTS5 search result.
type SearchHit struct {
	EventID    string           `json:"event_id"`
	RepoID     string           `json:"repo_id"`
	Type       memory.EventType `json:"type"`
	Timestamp  string           `json:"timestamp"`
	SourceKind string           `json:"source_kind"` // "log" or "state"
	Tags       []string         `json:"tags,omitempty"`
	Snippet    string           `json:"snippet"`
	Score      float64          `json:"score"` // BM25 score (lower/more negative = better match)
}

func normalizeLimit(limit int) int {
	if limit <= 0 {
		return DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		return MaxSearchLimit
	}
	return limit
}

func parseSearchTimeBound(field, raw string, endOfDay bool) (time.Time, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false, nil
	}
	if dateOnlyPattern.MatchString(trimmed) {
		t, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			return time.Time{}, false, &memory.ValidationError{
				Message: fmt.Sprintf("invalid %s %q: expected YYYY-MM-DD or RFC3339", field, raw),
			}
		}
		if endOfDay {
			return time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 0, time.UTC), true, nil
		}
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), true, nil
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return t.UTC(), true, nil
	}
	return time.Time{}, false, &memory.ValidationError{
		Message: fmt.Sprintf("invalid %s %q: expected YYYY-MM-DD or RFC3339", field, raw),
	}
}

func hasAllTags(hitTags, wantTags []string) bool {
	if len(wantTags) == 0 {
		return true
	}
	present := make(map[string]struct{}, len(hitTags))
	for _, t := range hitTags {
		present[strings.ToLower(t)] = struct{}{}
	}
	for _, want := range wantTags {
		if _, ok := present[want]; !ok {
			return false
		}
	}
	return true
}

// Search queries events_fts with a sanitized MATCH expression, optional
// repo/type/tag/time filters, and BM25 ranking (tags weighted 2.0, content
// weighted 1.0) with optional deterministic recency decay and active-state boost.
func (idx *Index) Search(ctx context.Context, req SearchRequest) ([]SearchHit, error) {
	wantTags, err := memory.NormalizeTags(req.Tags)
	if err != nil {
		return nil, err
	}
	sinceTime, hasSince, err := parseSearchTimeBound("since", req.Since, false)
	if err != nil {
		return nil, err
	}
	untilTime, hasUntil, err := parseSearchTimeBound("until", req.Until, true)
	if err != nil {
		return nil, err
	}
	if hasSince && hasUntil && sinceTime.After(untilTime) {
		return nil, &memory.ValidationError{
			Message: fmt.Sprintf("invalid time range: since %q is after until %q", req.Since, req.Until),
		}
	}

	sanitized := SanitizeFTSQuery(req.Query)
	if sanitized == "" {
		return []SearchHit{}, nil
	}

	limit := normalizeLimit(req.Limit)
	candidateLimit := min(limit*4, maxCandidateRows)

	var b strings.Builder
	b.WriteString(`SELECT
    event_id,
    repo_id,
    event_type,
    source_kind,
    timestamp,
    tags,
    snippet(events_fts, 6, '[', ']', '...', 24) AS snippet,
    bm25(events_fts, 0.0, 0.0, 0.0, 0.0, 0.0, 2.0, 1.0) AS score
FROM events_fts
WHERE events_fts MATCH ?`)

	args := []any{sanitized}
	if req.RepoID != "" {
		b.WriteString("\n  AND repo_id = ?")
		args = append(args, req.RepoID)
	}
	if len(req.Types) > 0 {
		placeholders := make([]string, len(req.Types))
		for i, t := range req.Types {
			placeholders[i] = "?"
			args = append(args, string(t))
		}
		b.WriteString("\n  AND event_type IN (")
		b.WriteString(strings.Join(placeholders, ", "))
		b.WriteByte(')')
	}
	b.WriteString("\nORDER BY score ASC, timestamp DESC, event_id DESC\nLIMIT ?;")
	args = append(args, candidateLimit)

	rows, err := idx.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("search events_fts: %w", err)
	}
	defer rows.Close()

	hits := make([]SearchHit, 0)
	for rows.Next() {
		var hit SearchHit
		var evType, tagsStr string
		if err := rows.Scan(
			&hit.EventID,
			&hit.RepoID,
			&evType,
			&hit.SourceKind,
			&hit.Timestamp,
			&tagsStr,
			&hit.Snippet,
			&hit.Score,
		); err != nil {
			return nil, fmt.Errorf("scan search hit: %w", err)
		}
		hit.Type = memory.EventType(evType)
		if tags := strings.Fields(tagsStr); len(tags) > 0 {
			hit.Tags = tags
		}
		if len(wantTags) > 0 && !hasAllTags(hit.Tags, wantTags) {
			continue
		}
		if hasSince || hasUntil {
			ts, parseErr := time.Parse(time.RFC3339, hit.Timestamp)
			if parseErr != nil {
				continue
			}
			tsUTC := ts.UTC()
			if hasSince && tsUTC.Before(sinceTime) {
				continue
			}
			if hasUntil && tsUTC.After(untilTime) {
				continue
			}
		}
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate search hits: %w", err)
	}

	if !req.Raw {
		now := req.Now.UTC()
		if req.Now.IsZero() {
			now = time.Now().UTC()
		}
		for i := range hits {
			decayFactor := 1.0
			if ts, parseErr := time.Parse(time.RFC3339, hits[i].Timestamp); parseErr == nil {
				ageDays := math.Max(0, now.Sub(ts.UTC()).Hours()/24.0)
				decayFactor = decayFloor + decayScale*math.Exp(-ageDays/decayWindowDays)
			}
			stateBoost := 1.0
			if hits[i].SourceKind == "state" {
				stateBoost = activeStateBoost
			}
			hits[i].Score = hits[i].Score * decayFactor * stateBoost
		}
		sort.Slice(hits, func(i, j int) bool {
			if hits[i].Score != hits[j].Score {
				return hits[i].Score < hits[j].Score
			}
			if hits[i].Timestamp != hits[j].Timestamp {
				return hits[i].Timestamp > hits[j].Timestamp
			}
			return hits[i].EventID > hits[j].EventID
		})
	}

	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}
