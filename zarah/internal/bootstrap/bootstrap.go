package bootstrap

import (
	"context"
	"fmt"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

const (
	DefaultMaxCommits = 10
	MaxAllowedCommits = 50
)

// Options configures a deterministic repository bootstrap run.
type Options struct {
	ProjectDir string
	DataDir    string
	MachineID  string
	MaxCommits int // clamped to [0, 50]; callers supply DefaultMaxCommits when desired
	DryRun     bool
	OnAppend   func(ev memory.Event, remoteURL string) error
	Now        func() time.Time
}

// Report summarizes proposed or persisted bootstrap seed events.
type Report struct {
	RepoID        string      `json:"repo_id"`
	DryRun        bool        `json:"dry_run"`
	Proposed      int         `json:"proposed"`
	Appended      int         `json:"appended"`
	Deduplicated  int         `json:"deduplicated"`
	TokenEstimate int         `json:"token_estimate"`
	Events        []SeedEvent `json:"events,omitempty"`
}

func clampCommits(n int) int {
	if n < 0 {
		return 0
	}
	if n > MaxAllowedCommits {
		return MaxAllowedCommits
	}
	return n
}

// Analyze deterministically extracts seed events from manifests, docs, and Git history.
func Analyze(rootDir string, maxCommits int) ([]SeedEvent, error) {
	maxCommits = clampCommits(maxCommits)
	var events []SeedEvent

	manifestEvents, err := extractManifests(rootDir)
	if err != nil {
		return nil, fmt.Errorf("extract manifests: %w", err)
	}
	events = append(events, manifestEvents...)

	docEvents, err := extractDocs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("extract docs: %w", err)
	}
	events = append(events, docEvents...)

	gitEvents, err := extractGitLog(rootDir, maxCommits)
	if err != nil {
		return nil, fmt.Errorf("extract git log: %w", err)
	}
	events = append(events, gitEvents...)

	return events, nil
}

// Run resolves the target repository identity, analyzes read-only project sources,
// and persists non-deduplicated seed events (unless DryRun is true).
func Run(ctx context.Context, opts Options, store *memory.Store, idx *index.Index) (Report, error) {
	id, err := projectid.Resolve(opts.ProjectDir, opts.DataDir)
	if err != nil {
		return Report{}, fmt.Errorf("resolve project identity: %w", err)
	}

	events, err := Analyze(id.RootDir, opts.MaxCommits)
	if err != nil {
		return Report{}, err
	}

	report := Report{
		RepoID:   id.RepoID,
		DryRun:   opts.DryRun,
		Proposed: len(events),
		Events:   events,
	}
	if opts.DryRun {
		return report, nil
	}

	if store == nil {
		store = memory.NewStore(opts.DataDir, memory.DefaultCompactionConfig(), 0)
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	now := nowFn().UTC()

	for _, ev := range events {
		res, err := store.Append(memory.AppendRequest{
			RepoID:    id.RepoID,
			RemoteURL: id.RemoteURL,
			Type:      ev.Type,
			Content:   ev.Content,
			Tags:      ev.Tags,
			MachineID: opts.MachineID,
			Now:       now,
		})
		if err != nil {
			return Report{}, fmt.Errorf("append bootstrap event from %s: %w", ev.Source, err)
		}
		report.TokenEstimate = res.Compaction.TokenEstimate
		if res.Deduplicated {
			report.Deduplicated++
			continue
		}
		report.Appended++
		if idx != nil {
			if idx.NeedsRebuild() {
				if _, rErr := idx.RebuildAll(ctx); rErr != nil {
					return Report{}, fmt.Errorf("rebuild index during bootstrap: %w", rErr)
				}
			} else if uErr := idx.UpsertEvent(ctx, res.Event, res.LogPath); uErr != nil {
				return Report{}, fmt.Errorf("upsert index event during bootstrap: %w", uErr)
			}
		}
		if opts.OnAppend != nil {
			if aErr := opts.OnAppend(res.Event, id.RemoteURL); aErr != nil {
				return Report{}, fmt.Errorf("onAppend hook during bootstrap: %w", aErr)
			}
		}
	}

	return report, nil
}
