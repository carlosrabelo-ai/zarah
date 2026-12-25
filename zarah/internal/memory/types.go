package memory

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

const (
	SchemaVersion        = 1
	MaxEventContentBytes = 1024
	MaxTagsPerEvent      = 8
)

var (
	tagPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	machineIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// IsValidMachineID reports whether id matches the safe single-token machine identifier format.
func IsValidMachineID(id string) bool {
	return machineIDPattern.MatchString(id)
}

// NormalizeMachineID defaults an empty machine ID to "local" and rejects invalid identifiers.
func NormalizeMachineID(raw string) (string, error) {
	if raw == "" {
		return "local", nil
	}
	if !IsValidMachineID(raw) {
		return "", validationErrf("invalid machine_id %q", raw)
	}
	return raw, nil
}

// EventType enumerates the supported distilled memory record types.
type EventType string

const (
	EventDecision EventType = "DECISION"
	EventWIP      EventType = "WIP"
	EventNext     EventType = "NEXT"
	EventDeadEnd  EventType = "DEAD_END"
	EventRetract  EventType = "RETRACT"
)

// ValidationError represents a caller input or schema validation error.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}

func validationErrf(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

// Event is a single immutable append-only memory record.
type Event struct {
	ID          uuidv7.ID `json:"event_id"`
	RepoID      string    `json:"repo_id"`
	Type        EventType `json:"type"`
	Content     string    `json:"content"`
	Tags        []string  `json:"tags,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
	MachineID   string    `json:"machine_id"`
	ContentHash string    `json:"content_hash"`
	Supersedes  string    `json:"supersedes,omitempty"`
	ExpiresAt   string    `json:"expires_at,omitempty"`
}

// StateCounts summarizes active item counts in state.md frontmatter.
type StateCounts struct {
	Decisions int `yaml:"decisions" json:"decisions"`
	WIP       int `yaml:"wip" json:"wip"`
	Next      int `yaml:"next" json:"next"`
	DeadEnds  int `yaml:"dead_ends" json:"dead_ends"`
}

// StateFrontmatter holds YAML metadata at the top of state.md.
type StateFrontmatter struct {
	SchemaVersion int         `yaml:"schema_version" json:"schema_version"`
	RepoID        string      `yaml:"repo_id" json:"repo_id"`
	RemoteURL     string      `yaml:"remote_url,omitempty" json:"remote_url,omitempty"`
	UpdatedAt     string      `yaml:"updated_at" json:"updated_at"`
	Revision      uint64      `yaml:"revision" json:"revision"`
	TokenEstimate int         `yaml:"token_estimate" json:"token_estimate"`
	TokenBudget   int         `yaml:"token_budget" json:"token_budget"`
	Counts        StateCounts `yaml:"counts" json:"counts"`
}

// StateItem represents one active entry inside state.md.
type StateItem struct {
	ID          string
	Timestamp   string
	Type        EventType
	Content     string
	Tags        []string
	ContentHash string
	ExpiresAt   string
}

// StateDoc represents a parsed state.md document.
type StateDoc struct {
	Frontmatter    StateFrontmatter
	Decisions      []StateItem
	CurrentAndNext []StateItem
	DeadEnds       []StateItem
}

// CompactionConfig configures TTL expiration, FIFO caps, and token ceilings.
type CompactionConfig struct {
	TokenBudget       int
	GlobalTokenBudget int
	WIPTTLDays        int
	DeadEndTTLDays    int
	MaxWIP            int
	MaxNext           int
	MaxDeadEnds       int
	MaxDecisions      int
}

// DefaultCompactionConfig returns the standard compaction defaults.
func DefaultCompactionConfig() CompactionConfig {
	return CompactionConfig{
		TokenBudget:       1500,
		GlobalTokenBudget: 500,
		WIPTTLDays:        14,
		DeadEndTTLDays:    90,
		MaxWIP:            10,
		MaxNext:           10,
		MaxDeadEnds:       15,
		MaxDecisions:      25,
	}
}

func (c CompactionConfig) withDefaults() CompactionConfig {
	def := DefaultCompactionConfig()
	if c.TokenBudget <= 0 {
		c.TokenBudget = def.TokenBudget
	}
	if c.GlobalTokenBudget <= 0 {
		c.GlobalTokenBudget = def.GlobalTokenBudget
	}
	if c.WIPTTLDays <= 0 {
		c.WIPTTLDays = def.WIPTTLDays
	}
	if c.DeadEndTTLDays <= 0 {
		c.DeadEndTTLDays = def.DeadEndTTLDays
	}
	if c.MaxWIP <= 0 {
		c.MaxWIP = def.MaxWIP
	}
	if c.MaxNext <= 0 {
		c.MaxNext = def.MaxNext
	}
	if c.MaxDeadEnds <= 0 {
		c.MaxDeadEnds = def.MaxDeadEnds
	}
	if c.MaxDecisions <= 0 {
		c.MaxDecisions = def.MaxDecisions
	}
	return c
}

// CompactionReport summarizes changes performed by Compact.
type CompactionReport struct {
	Compacted     bool     `json:"compacted"`
	EvictedCount  int      `json:"evicted_count"`
	EvictedIDs    []string `json:"evicted_ids,omitempty"`
	TokenEstimate int      `json:"token_estimate"`
}

// AppendRequest carries caller input for Store.Append.
type AppendRequest struct {
	RepoID     string
	RemoteURL  string
	Type       EventType
	Content    string
	Tags       []string
	Supersedes string
	ExpiresAt  string
	MachineID  string
	Force      bool
	Now        time.Time
}

// AppendResult reports the outcome of Store.Append.
type AppendResult struct {
	Event        Event            `json:"event"`
	Deduplicated bool             `json:"deduplicated"`
	MatchedID    string           `json:"matched_id,omitempty"`
	Compaction   CompactionReport `json:"compaction"`
	Revision     uint64           `json:"revision"`
	LogPath      string           `json:"log_path,omitempty"`
	StatePath    string           `json:"state_path"`
}

// ParseEventType validates and returns an EventType value.
func ParseEventType(raw string) (EventType, error) {
	switch EventType(strings.TrimSpace(raw)) {
	case EventDecision:
		return EventDecision, nil
	case EventWIP:
		return EventWIP, nil
	case EventNext:
		return EventNext, nil
	case EventDeadEnd:
		return EventDeadEnd, nil
	case EventRetract:
		return EventRetract, nil
	default:
		return "", validationErrf("invalid event type %q: expected DECISION, WIP, NEXT, DEAD_END, or RETRACT", raw)
	}
}

var (
	relDaysPattern = regexp.MustCompile(`^([0-9]+)[dD]$`)
	dateOnlyRe     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// ValidateExpiresAt accepts an empty string or a valid RFC3339 timestamp,
// normalizing non-empty values to UTC RFC3339.
func ValidateExpiresAt(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	t, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return "", validationErrf("invalid expires_at %q: expected RFC3339 timestamp", raw)
	}
	return t.UTC().Format(time.RFC3339), nil
}

// ParseExpiration accepts "", "YYYY-MM-DD" (normalized to 23:59:59Z),
// "<N>d" (1..3650 days from now in UTC), or RFC3339 UTC timestamp.
func ParseExpiration(raw string, now time.Time) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if m := relDaysPattern.FindStringSubmatch(trimmed); m != nil {
		days, err := strconv.Atoi(m[1])
		if err != nil || days < 1 || days > 3650 {
			return "", validationErrf("invalid expiration %q: days must be between 1 and 3650", raw)
		}
		return now.AddDate(0, 0, days).Format(time.RFC3339), nil
	}
	if dateOnlyRe.MatchString(trimmed) {
		t, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			return "", validationErrf("invalid expiration date %q: expected YYYY-MM-DD", raw)
		}
		return t.UTC().Format("2006-01-02") + "T23:59:59Z", nil
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	return "", validationErrf("invalid expiration %q: expected YYYY-MM-DD, <N>d, or RFC3339", raw)
}

// ValidateContent trims raw content and checks non-empty and 1024-byte UTF-8 bounds.
func ValidateContent(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", validationErrf("event content cannot be empty")
	}
	if len(trimmed) > MaxEventContentBytes {
		return "", validationErrf("event content exceeds maximum length of %d bytes", MaxEventContentBytes)
	}
	return trimmed, nil
}

// NormalizeTags lowercases, validates, deduplicates, sorts, and caps tags at MaxTagsPerEvent.
func NormalizeTags(tags []string) ([]string, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		tag := strings.ToLower(strings.TrimSpace(raw))
		if !tagPattern.MatchString(tag) {
			return nil, validationErrf("invalid tag %q", raw)
		}
		if _, exists := seen[tag]; exists {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	if len(out) > MaxTagsPerEvent {
		return nil, validationErrf("too many tags: maximum is %d", MaxTagsPerEvent)
	}
	sort.Strings(out)
	return out, nil
}

// ValidateSupersedes accepts an empty string or a valid RFC 9562 UUIDv7.
func ValidateSupersedes(id string) error {
	if id == "" {
		return nil
	}
	if _, err := uuidv7.Parse(id); err != nil {
		return validationErrf("invalid supersedes id %q", id)
	}
	return nil
}

// Validate checks all fields on an AppendRequest and returns normalized content and tags.
func (r AppendRequest) Validate() (string, []string, error) {
	if !projectid.IsValidRepoID(r.RepoID) {
		return "", nil, validationErrf("invalid repo_id %q", r.RepoID)
	}
	if _, err := ParseEventType(string(r.Type)); err != nil {
		return "", nil, err
	}
	rawContent := r.Content
	if r.Type == EventRetract {
		if r.Supersedes == "" {
			return "", nil, validationErrf("retract event requires a valid supersedes event_id")
		}
		if strings.TrimSpace(rawContent) == "" {
			rawContent = "retracted"
		}
	}
	content, err := ValidateContent(rawContent)
	if err != nil {
		return "", nil, err
	}
	tags, err := NormalizeTags(r.Tags)
	if err != nil {
		return "", nil, err
	}
	if err := ValidateSupersedes(r.Supersedes); err != nil {
		return "", nil, err
	}
	if _, err := ValidateExpiresAt(r.ExpiresAt); err != nil {
		return "", nil, err
	}
	if _, err := NormalizeMachineID(r.MachineID); err != nil {
		return "", nil, err
	}
	return content, tags, nil
}
