package spool

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

const (
	SchemaVersion = 1
	MaxEventBytes = 4096
)

var (
	tagPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// SpoolEvent is the strict privacy-bounded JSON wire and disk format for sync events.
type SpoolEvent struct {
	SchemaVersion int              `json:"schema_version"`
	EventID       string           `json:"event_id"`
	RepoID        string           `json:"repo_id"`
	RemoteURL     string           `json:"remote_url,omitempty"`
	Type          memory.EventType `json:"type"`
	Content       string           `json:"content"`
	Tags          []string         `json:"tags,omitempty"`
	Timestamp     string           `json:"timestamp"`
	MachineID     string           `json:"machine_id"`
	ContentHash   string           `json:"content_hash"`
	Supersedes    string           `json:"supersedes,omitempty"`
}

// FromMemoryEvent converts an internal memory.Event into a SpoolEvent.
func FromMemoryEvent(ev memory.Event, remoteURL string) SpoolEvent {
	hash := ev.ContentHash
	if hash == "" {
		hash = memory.ComputeContentHash(ev.Type, ev.Content)
	}
	var tags []string
	if len(ev.Tags) > 0 {
		tags = make([]string, len(ev.Tags))
		copy(tags, ev.Tags)
	}
	return SpoolEvent{
		SchemaVersion: SchemaVersion,
		EventID:       ev.ID.String(),
		RepoID:        ev.RepoID,
		RemoteURL:     remoteURL,
		Type:          ev.Type,
		Content:       ev.Content,
		Tags:          tags,
		Timestamp:     ev.Timestamp.UTC().Format(time.RFC3339),
		MachineID:     ev.MachineID,
		ContentHash:   hash,
		Supersedes:    ev.Supersedes,
	}
}

// ToMemoryEvent validates e and converts it into a memory.Event.
func (e SpoolEvent) ToMemoryEvent() (memory.Event, error) {
	if err := ValidateEvent(e); err != nil {
		return memory.Event{}, err
	}
	id, err := uuidv7.Parse(e.EventID)
	if err != nil {
		return memory.Event{}, fmt.Errorf("parse event_id: %w", err)
	}
	ts, err := time.Parse(time.RFC3339, e.Timestamp)
	if err != nil {
		return memory.Event{}, fmt.Errorf("parse timestamp: %w", err)
	}
	var tags []string
	if len(e.Tags) > 0 {
		tags = make([]string, len(e.Tags))
		copy(tags, e.Tags)
	}
	return memory.Event{
		ID:          id,
		RepoID:      e.RepoID,
		Type:        e.Type,
		Content:     e.Content,
		Tags:        tags,
		Timestamp:   ts.UTC(),
		MachineID:   e.MachineID,
		ContentHash: e.ContentHash,
		Supersedes:  e.Supersedes,
	}, nil
}

// ValidateEvent enforces all schema, privacy, integrity, and size invariants.
func ValidateEvent(e SpoolEvent) error {
	if e.SchemaVersion != SchemaVersion {
		return fmt.Errorf("invalid schema_version %d: expected %d", e.SchemaVersion, SchemaVersion)
	}
	if _, err := uuidv7.Parse(e.EventID); err != nil {
		return fmt.Errorf("invalid event_id %q: %w", e.EventID, err)
	}
	if !projectid.IsValidRepoID(e.RepoID) {
		return fmt.Errorf("invalid repo_id %q", e.RepoID)
	}
	if _, err := memory.ParseEventType(string(e.Type)); err != nil {
		return err
	}
	if e.Content == "" {
		return errors.New("event content cannot be empty")
	}
	if len(e.Content) > memory.MaxEventContentBytes {
		return fmt.Errorf("event content exceeds maximum length of %d bytes", memory.MaxEventContentBytes)
	}
	if len(e.Tags) > memory.MaxTagsPerEvent {
		return fmt.Errorf("too many tags: maximum is %d", memory.MaxTagsPerEvent)
	}
	for _, tag := range e.Tags {
		if !tagPattern.MatchString(tag) {
			return fmt.Errorf("invalid tag %q", tag)
		}
	}
	if _, err := time.Parse(time.RFC3339, e.Timestamp); err != nil {
		return fmt.Errorf("invalid timestamp %q: %w", e.Timestamp, err)
	}
	if e.MachineID == "" || len(e.MachineID) > 64 {
		return fmt.Errorf("invalid machine_id length %d: must be 1..64 bytes", len(e.MachineID))
	}
	if !hashPattern.MatchString(e.ContentHash) {
		return fmt.Errorf("invalid content_hash %q", e.ContentHash)
	}
	expectedHash := memory.ComputeContentHash(e.Type, e.Content)
	if e.ContentHash != expectedHash {
		return fmt.Errorf("content_hash mismatch: got %s, want %s", e.ContentHash, expectedHash)
	}
	if e.Supersedes != "" {
		if _, err := uuidv7.Parse(e.Supersedes); err != nil {
			return fmt.Errorf("invalid supersedes %q: %w", e.Supersedes, err)
		}
	}
	encoded, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal spool event: %w", err)
	}
	if len(encoded) > MaxEventBytes {
		return fmt.Errorf("spool event exceeds maximum size of %d bytes", MaxEventBytes)
	}
	return nil
}

// DecodeEventStrict rejects oversized payloads, unknown JSON fields, trailing
// data, and events that fail ValidateEvent.
func DecodeEventStrict(data []byte) (SpoolEvent, error) {
	if len(data) > MaxEventBytes {
		return SpoolEvent{}, fmt.Errorf("spool event exceeds maximum size of %d bytes", MaxEventBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var ev SpoolEvent
	if err := dec.Decode(&ev); err != nil {
		return SpoolEvent{}, fmt.Errorf("decode spool event: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return SpoolEvent{}, errors.New("decode spool event: unexpected trailing data")
	}
	if err := ValidateEvent(ev); err != nil {
		return SpoolEvent{}, err
	}
	return ev, nil
}
