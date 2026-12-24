package index

import (
	"context"
	"fmt"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

const (
	DefaultSearchLimit = 10
	MaxSearchLimit     = 50
)

// SearchRequest specifies parameters for an FTS5 BM25 search query.
type SearchRequest struct {
	Query  string
	RepoID string             // empty = all projects
	Types  []memory.EventType // empty = all types
	Limit  int                // default 10, clamped to [1, 50]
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

// Search queries events_fts with a sanitized MATCH expression, optional
// repo/type filters, and BM25 ranking (tags weighted 2.0, content weighted 1.0).
func (idx *Index) Search(ctx context.Context, req SearchRequest) ([]SearchHit, error) {
	sanitized := SanitizeFTSQuery(req.Query)
	if sanitized == "" {
		return []SearchHit{}, nil
	}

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
	args = append(args, normalizeLimit(req.Limit))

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
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate search hits: %w", err)
	}
	return hits, nil
}
