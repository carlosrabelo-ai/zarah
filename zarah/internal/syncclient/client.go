package syncclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

const (
	DefaultHookTimeout = 1500 * time.Millisecond
	DefaultSyncTimeout = 15 * time.Second
	MaxPushBatchEvents = 50
	DefaultPullLimit   = 100
	MaxPullLimit       = 500
	MaxHandoffBody     = 4096
)

// ErrUnauthorized is returned when the server responds with HTTP 401.
var ErrUnauthorized = errors.New("unauthorized: server rejected bearer token")

// InvalidServerURLError indicates a malformed or unsupported server URL.
type InvalidServerURLError struct {
	Raw string
}

func (e *InvalidServerURLError) Error() string {
	return fmt.Sprintf("invalid server_url %q: must use http or https with non-empty host", e.Raw)
}

// Options configures a sync HTTP/REST client.
type Options struct {
	ServerURL string
	Token     string
	Version   string
	Timeout   time.Duration
}

// EventResult reports the server's disposition for one pushed SpoolEvent.
type EventResult struct {
	EventID string `json:"event_id"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
}

// PushResponse is the response body of POST /v1/events.
type PushResponse struct {
	Results   []EventResult     `json:"results"`
	Revisions map[string]uint64 `json:"revisions"`
}

// PullStateResult is the decoded response of GET /v1/projects/{repoID}/state.
type PullStateResult struct {
	NotModified   bool   `json:"-"`
	RepoID        string `json:"repo_id"`
	Revision      uint64 `json:"revision"`
	UpdatedAt     string `json:"updated_at"`
	TokenEstimate int    `json:"token_estimate"`
	StateMarkdown string `json:"state_markdown"`
	ETag          string `json:"-"`
}

// PullEventsResponse is the response body of GET /v1/projects/{repoID}/events.
type PullEventsResponse struct {
	RepoID    string             `json:"repo_id"`
	Events    []spool.SpoolEvent `json:"events"`
	HasMore   bool               `json:"has_more"`
	NextSince string             `json:"next_since"`
}

// DrainStats summarizes one DrainSpool pass.
type DrainStats struct {
	Applied    int `json:"applied"`
	Duplicates int `json:"duplicates"`
	Rejected   int `json:"rejected"`
	Pending    int `json:"pending"`
}

// RepoSyncState persists pull cursors and state ETags per repo_id.
type RepoSyncState struct {
	LastEventID string `yaml:"last_event_id,omitempty"`
	StateETag   string `yaml:"state_etag,omitempty"`
}

// Client talks to a zarah HTTP/REST sync server.
type Client struct {
	baseURL    string
	token      string
	userAgent  string
	httpClient *http.Client
}

// NewClient validates opts.ServerURL and returns an initialized HTTP client.
func NewClient(opts Options) (*Client, error) {
	raw := strings.TrimSpace(opts.ServerURL)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Hostname()) == "" {
		return nil, &InvalidServerURLError{Raw: opts.ServerURL}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultHookTimeout
	}
	version := opts.Version
	if version == "" {
		version = "dev"
	}
	return &Client{
		baseURL:    strings.TrimRight(raw, "/"),
		token:      opts.Token,
		userAgent:  "zarah/" + version,
		httpClient: &http.Client{Timeout: timeout},
	}, nil
}

func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("build request %s %s: %w", method, path, err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	return req, nil
}

func readBounded(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max))
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}
	return data, nil
}

// PushBatch sends up to MaxPushBatchEvents events to POST /v1/events.
func (c *Client) PushBatch(ctx context.Context, events []spool.SpoolEvent) (PushResponse, error) {
	payload, err := json.Marshal(struct {
		Events []spool.SpoolEvent `json:"events"`
	}{Events: events})
	if err != nil {
		return PushResponse{}, fmt.Errorf("marshal push batch: %w", err)
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/v1/events", bytes.NewReader(payload))
	if err != nil {
		return PushResponse{}, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return PushResponse{}, fmt.Errorf("push events: %w", err)
	}
	defer resp.Body.Close()

	body, err := readBounded(resp.Body, 1<<20)
	if err != nil {
		return PushResponse{}, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return PushResponse{}, ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return PushResponse{}, fmt.Errorf("push events: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out PushResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return PushResponse{}, fmt.Errorf("decode push response: %w", err)
	}
	return out, nil
}

// PullState fetches GET /v1/projects/{repoID}/state with optional If-None-Match.
func (c *Client) PullState(ctx context.Context, repoID, etag string) (PullStateResult, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(repoID)+"/state", nil)
	if err != nil {
		return PullStateResult{}, err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return PullStateResult{}, fmt.Errorf("pull state: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return PullStateResult{}, ErrUnauthorized
	}
	if resp.StatusCode == http.StatusNotModified || resp.StatusCode == http.StatusNotFound {
		return PullStateResult{NotModified: true}, nil
	}
	body, err := readBounded(resp.Body, 1<<20)
	if err != nil {
		return PullStateResult{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return PullStateResult{}, fmt.Errorf("pull state: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out PullStateResult
	if err := json.Unmarshal(body, &out); err != nil {
		return PullStateResult{}, fmt.Errorf("decode state response: %w", err)
	}
	doc, err := memory.ParseState([]byte(out.StateMarkdown))
	if err != nil {
		return PullStateResult{}, fmt.Errorf("validate pulled state.md: %w", err)
	}
	if doc.Frontmatter.RepoID != repoID || (out.RepoID != "" && out.RepoID != repoID) {
		return PullStateResult{}, fmt.Errorf("pulled state repo_id mismatch: got frontmatter=%q body=%q, want %q", doc.Frontmatter.RepoID, out.RepoID, repoID)
	}
	out.ETag = resp.Header.Get("ETag")
	return out, nil
}

// PullEvents fetches GET /v1/projects/{repoID}/events?since=...&limit=....
func (c *Client) PullEvents(ctx context.Context, repoID, sinceID string, limit int) (PullEventsResponse, error) {
	if limit <= 0 {
		limit = DefaultPullLimit
	}
	if limit > MaxPullLimit {
		limit = MaxPullLimit
	}
	q := url.Values{}
	if sinceID != "" {
		q.Set("since", sinceID)
	}
	q.Set("limit", strconv.Itoa(limit))

	path := "/v1/projects/" + url.PathEscape(repoID) + "/events?" + q.Encode()
	req, err := c.newRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return PullEventsResponse{}, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return PullEventsResponse{}, fmt.Errorf("pull events: %w", err)
	}
	defer resp.Body.Close()

	body, err := readBounded(resp.Body, 2<<20)
	if err != nil {
		return PullEventsResponse{}, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return PullEventsResponse{}, ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return PullEventsResponse{}, fmt.Errorf("pull events: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out PullEventsResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return PullEventsResponse{}, fmt.Errorf("decode events response: %w", err)
	}
	return out, nil
}

// PullHandoff fetches GET /v1/projects/{repoID}/handoff (returns false, nil on 404).
func (c *Client) PullHandoff(ctx context.Context, repoID string) (handoff.HandoffDoc, bool, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(repoID)+"/handoff", nil)
	if err != nil {
		return handoff.HandoffDoc{}, false, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return handoff.HandoffDoc{}, false, fmt.Errorf("pull handoff: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return handoff.HandoffDoc{}, false, ErrUnauthorized
	}
	if resp.StatusCode == http.StatusNotFound {
		return handoff.HandoffDoc{}, false, nil
	}
	body, err := readBounded(resp.Body, 64<<10)
	if err != nil {
		return handoff.HandoffDoc{}, false, err
	}
	if resp.StatusCode != http.StatusOK {
		return handoff.HandoffDoc{}, false, fmt.Errorf("pull handoff: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var doc handoff.HandoffDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return handoff.HandoffDoc{}, false, fmt.Errorf("decode handoff response: %w", err)
	}
	if doc.RepoID != repoID {
		return handoff.HandoffDoc{}, false, fmt.Errorf("pulled handoff repo_id mismatch: got %q, want %q", doc.RepoID, repoID)
	}
	return doc, true, nil
}

// PushHandoff uploads doc to PUT /v1/projects/{repoID}/handoff (max 4096 bytes).
func (c *Client) PushHandoff(ctx context.Context, doc handoff.HandoffDoc) error {
	payload, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("marshal handoff: %w", err)
	}
	if len(payload) > MaxHandoffBody {
		return fmt.Errorf("handoff payload exceeds maximum size of %d bytes", MaxHandoffBody)
	}
	req, err := c.newRequest(ctx, http.MethodPut, "/v1/projects/"+url.PathEscape(doc.RepoID)+"/handoff", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("push handoff: %w", err)
	}
	defer resp.Body.Close()

	body, err := readBounded(resp.Body, 64<<10)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("push handoff: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// DrainSpool sends pending spool entries in chunks of MaxPushBatchEvents and
// removes only applied or duplicate entries. Any auth/5xx/network error stops
// draining immediately and retains all remaining un-ACKed entries.
func (c *Client) DrainSpool(ctx context.Context, q *spool.Queue) (DrainStats, error) {
	var stats DrainStats
	entries, _, err := q.List()
	if err != nil {
		return stats, err
	}
	stats.Pending = len(entries)

	for i := 0; i < len(entries); i += MaxPushBatchEvents {
		end := i + MaxPushBatchEvents
		if end > len(entries) {
			end = len(entries)
		}
		chunk := make([]spool.SpoolEvent, 0, end-i)
		sent := make(map[string]struct{}, end-i)
		for _, e := range entries[i:end] {
			chunk = append(chunk, e.Event)
			sent[e.Event.EventID] = struct{}{}
		}

		resp, err := c.PushBatch(ctx, chunk)
		if err != nil {
			if st, sErr := q.Status(); sErr == nil {
				stats.Pending = st.Pending
			}
			return stats, err
		}

		for _, res := range resp.Results {
			if _, ok := sent[res.EventID]; !ok {
				return stats, fmt.Errorf("push response contains unexpected event_id %q", res.EventID)
			}
			if _, pErr := uuidv7.Parse(res.EventID); pErr != nil {
				return stats, fmt.Errorf("push response contains invalid event_id %q: %w", res.EventID, pErr)
			}
		}

		var ackIDs []string
		for _, res := range resp.Results {
			switch res.Status {
			case "applied":
				stats.Applied++
				ackIDs = append(ackIDs, res.EventID)
			case "duplicate":
				stats.Duplicates++
				ackIDs = append(ackIDs, res.EventID)
			case "rejected":
				stats.Rejected++
				if rErr := q.Reject(res.EventID, res.Error); rErr != nil {
					return stats, rErr
				}
			}
		}
		if len(ackIDs) > 0 {
			if aErr := q.Ack(ackIDs); aErr != nil {
				return stats, aErr
			}
		}
	}

	if st, err := q.Status(); err == nil {
		stats.Pending = st.Pending
	}
	return stats, nil
}
