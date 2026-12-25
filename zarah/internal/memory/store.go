package memory

import (
	"errors"
	"os"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

// Store manages file-first Markdown memory storage with advisory locking and
// atomic state.md writes.
type Store struct {
	dataDir        string
	cfg            CompactionConfig
	dedupThreshold float64
}

// NewStore creates a Store backed by dataDir with normalized compaction defaults.
func NewStore(dataDir string, cfg CompactionConfig, dedupThreshold float64) *Store {
	if dedupThreshold <= 0 {
		dedupThreshold = defaultDedupThreshold
	}
	return &Store{
		dataDir:        dataDir,
		cfg:            cfg.withDefaults(),
		dedupThreshold: dedupThreshold,
	}
}

// CompactionConfig returns the store's normalized compaction configuration.
func (s *Store) CompactionConfig() CompactionConfig {
	return s.cfg
}

// DedupThreshold returns the store's configured Jaccard deduplication threshold.
func (s *Store) DedupThreshold() float64 {
	return s.dedupThreshold
}

func (s *Store) initStateDoc(repoID, remoteURL string) StateDoc {
	return StateDoc{
		Frontmatter: StateFrontmatter{
			SchemaVersion: SchemaVersion,
			RepoID:        repoID,
			RemoteURL:     remoteURL,
			TokenBudget:   selectBudget(repoID, s.cfg),
		},
	}
}

func (s *Store) loadOrInitState(repoID, remoteURL string) (StateDoc, error) {
	doc, exists, err := s.LoadState(repoID)
	if err != nil {
		return StateDoc{}, err
	}
	if !exists {
		return s.initStateDoc(repoID, remoteURL), nil
	}
	if doc.Frontmatter.RemoteURL == "" && remoteURL != "" {
		doc.Frontmatter.RemoteURL = remoteURL
	}
	return doc, nil
}

// Append validates req, applies deterministic deduplication and compaction under
// an exclusive lock, appends accepted events to the daily log, and writes state.md
// atomically.
func (s *Store) Append(req AppendRequest) (AppendResult, error) {
	content, tags, err := req.Validate()
	if err != nil {
		return AppendResult{}, err
	}
	machineID, err := NormalizeMachineID(req.MachineID)
	if err != nil {
		return AppendResult{}, err
	}
	now := req.Now.UTC()
	if req.Now.IsZero() {
		now = time.Now().UTC()
	}
	id, err := uuidv7.New()
	if err != nil {
		return AppendResult{}, err
	}

	expiresAt, err := ValidateExpiresAt(req.ExpiresAt)
	if err != nil {
		return AppendResult{}, err
	}
	ev := Event{
		ID:          id,
		RepoID:      req.RepoID,
		Type:        req.Type,
		Content:     content,
		Tags:        tags,
		Timestamp:   now,
		MachineID:   machineID,
		ContentHash: ComputeContentHash(req.Type, content),
		Supersedes:  req.Supersedes,
		ExpiresAt:   expiresAt,
	}

	var result AppendResult
	statePath := s.StatePath(req.RepoID)
	err = s.WithLock(req.RepoID, func() error {
		doc, err := s.loadOrInitState(req.RepoID, req.RemoteURL)
		if err != nil {
			return err
		}

		if !req.Force {
			if deduped, matchedID := ApplyEventToState(&doc, ev, s.dedupThreshold); deduped {
				result = AppendResult{
					Event:        ev,
					Deduplicated: true,
					MatchedID:    matchedID,
					Compaction:   CompactionReport{TokenEstimate: doc.Frontmatter.TokenEstimate},
					Revision:     doc.Frontmatter.Revision,
					StatePath:    statePath,
				}
				return nil
			}
		} else {
			if ev.Supersedes != "" {
				RemoveItemByID(&doc, ev.Supersedes)
			}
			if ev.Type != EventRetract {
				evTS := ev.Timestamp.UTC().Format(time.RFC3339)
				target := sectionForType(&doc, ev.Type)
				*target = append(*target, StateItem{
					ID:          ev.ID.String(),
					Timestamp:   evTS,
					Type:        ev.Type,
					Content:     collapseSingleLine(ev.Content),
					Tags:        ev.Tags,
					ContentHash: ev.ContentHash,
					ExpiresAt:   ev.ExpiresAt,
				})
			}
		}

		logPath := s.logPathForTime(req.RepoID, now)
		if err := AppendLogEntry(logPath, ev); err != nil {
			return err
		}

		report := CompactAtRevision(&doc, doc.Frontmatter.Revision+1, now, s.cfg)
		if _, err := s.WriteStateAtomic(doc); err != nil {
			return err
		}

		result = AppendResult{
			Event:        ev,
			Deduplicated: false,
			Compaction:   report,
			Revision:     doc.Frontmatter.Revision,
			LogPath:      logPath,
			StatePath:    statePath,
		}
		return nil
	})
	if err != nil {
		return AppendResult{}, err
	}
	return result, nil
}

func (s *Store) hasLogEventID(logPath, repoID string, id uuidv7.ID) (bool, error) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	events, err := ParseLogFile(data, repoID)
	if err != nil {
		return false, err
	}
	for _, existing := range events {
		if existing.ID == id {
			return true, nil
		}
	}
	return false, nil
}

// AppendExactEvent inserts an already-identified event preserving its original
// ID, timestamp, and machine ID. Returns deduplicated=true when the ID already
// exists in the daily log or when deduplicated against active state.
func (s *Store) AppendExactEvent(ev Event, remoteURL string, now time.Time) (bool, CompactionReport, error) {
	if !projectid.IsValidRepoID(ev.RepoID) {
		return false, CompactionReport{}, validationErrf("invalid repo_id %q", ev.RepoID)
	}
	if ev.ID.IsZero() {
		return false, CompactionReport{}, validationErrf("event id cannot be empty")
	}
	if _, err := ParseEventType(string(ev.Type)); err != nil {
		return false, CompactionReport{}, err
	}
	content, err := ValidateContent(ev.Content)
	if err != nil {
		return false, CompactionReport{}, err
	}
	tags, err := NormalizeTags(ev.Tags)
	if err != nil {
		return false, CompactionReport{}, err
	}
	if err := ValidateSupersedes(ev.Supersedes); err != nil {
		return false, CompactionReport{}, err
	}
	if ev.Type == EventRetract && ev.Supersedes == "" {
		return false, CompactionReport{}, validationErrf("retract event requires a valid supersedes event_id")
	}
	expiresAt, err := ValidateExpiresAt(ev.ExpiresAt)
	if err != nil {
		return false, CompactionReport{}, err
	}
	machineID, err := NormalizeMachineID(ev.MachineID)
	if err != nil {
		return false, CompactionReport{}, err
	}

	ev.Content = content
	ev.Tags = tags
	ev.ExpiresAt = expiresAt
	ev.MachineID = machineID
	ev.Timestamp = ev.Timestamp.UTC()
	if ev.ContentHash == "" {
		ev.ContentHash = ComputeContentHash(ev.Type, ev.Content)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	var deduped bool
	var report CompactionReport
	err = s.WithLock(ev.RepoID, func() error {
		logPath := s.logPathForTime(ev.RepoID, ev.Timestamp)
		exists, err := s.hasLogEventID(logPath, ev.RepoID, ev.ID)
		if err != nil {
			return err
		}
		doc, err := s.loadOrInitState(ev.RepoID, remoteURL)
		if err != nil {
			return err
		}
		if exists {
			deduped = true
			report = CompactionReport{TokenEstimate: doc.Frontmatter.TokenEstimate}
			return nil
		}

		if err := AppendLogEntry(logPath, ev); err != nil {
			return err
		}
		if isDup, _ := ApplyEventToState(&doc, ev, s.dedupThreshold); isDup {
			report = CompactionReport{TokenEstimate: doc.Frontmatter.TokenEstimate}
			return nil
		}

		report = CompactAtRevision(&doc, doc.Frontmatter.Revision+1, now, s.cfg)
		if _, err := s.WriteStateAtomic(doc); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return false, CompactionReport{}, err
	}
	return deduped, report, nil
}

// CompactProject re-runs compaction on repoID's state.md under an exclusive lock.
// Returns zero values and nil error when state.md does not exist.
func (s *Store) CompactProject(repoID string, now time.Time) (CompactionReport, StateDoc, error) {
	if !projectid.IsValidRepoID(repoID) {
		return CompactionReport{}, StateDoc{}, validationErrf("invalid repo_id %q", repoID)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	var report CompactionReport
	var doc StateDoc
	err := s.WithLock(repoID, func() error {
		var exists bool
		var err error
		doc, exists, err = s.LoadState(repoID)
		if err != nil || !exists {
			return err
		}
		report = Compact(&doc, now, s.cfg)
		_, err = s.WriteStateAtomic(doc)
		return err
	})
	if err != nil {
		return CompactionReport{}, StateDoc{}, err
	}
	return report, doc, nil
}
