package hooks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

// DefaultSyncTimeout bounds optional remote pull and spool drain hook calls.
const DefaultSyncTimeout = 1500 * time.Millisecond

// SyncHooks supplies optional remote sync callbacks (wired in the sync client).
type SyncHooks struct {
	OnAppend    func(ev memory.Event, remoteURL string) error
	PullState   func(ctx context.Context, repoID string) error
	PushHandoff func(ctx context.Context, repoID string) error
	DrainSpool  func(ctx context.Context) (synced int, pending int, err error)
	Timeout     time.Duration
}

// HandoffHooks supplies optional cross-agent handoff callbacks.
type HandoffHooks struct {
	ConsumeHandoff func(ctx context.Context, repoID string) (contextBlock string, err error)
	CaptureHandoff func(ctx context.Context, repoID, dir, agent string) error
}

// Options configures lifecycle hook execution.
type Options struct {
	DataDir       string
	MachineID     string
	IncludeGlobal bool
	Store         *memory.Store
	Index         *index.Index
	Sync          SyncHooks
	Handoff       HandoffHooks
	AgentHint     string
	Stderr        io.Writer
	Now           func() time.Time
}

// StartOutput is the structured result of SessionStart.
type StartOutput struct {
	RepoID            string `json:"repo_id"`
	Exists            bool   `json:"exists"`
	Revision          uint64 `json:"revision"`
	TokenEstimate     int    `json:"token_estimate"`
	AdditionalContext string `json:"additionalContext"`
}

// EndOutput is the structured result of SessionEnd.
type EndOutput struct {
	RepoID        string `json:"repo_id"`
	Appended      int    `json:"appended"`
	Deduplicated  int    `json:"deduplicated"`
	Compacted     bool   `json:"compacted"`
	Evicted       int    `json:"evicted"`
	TokenEstimate int    `json:"token_estimate"`
	Synced        int    `json:"synced"`
	SpoolPending  int    `json:"spool_pending"`
}

func normalizeOptions(opts Options) Options {
	if opts.Store == nil {
		opts.Store = memory.NewStore(opts.DataDir, memory.DefaultCompactionConfig(), 0)
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	if opts.Sync.Timeout <= 0 {
		opts.Sync.Timeout = DefaultSyncTimeout
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	return opts
}

func parseStateMeta(raw []byte) (rev uint64, tokens int) {
	if doc, err := memory.ParseState(raw); err == nil {
		rev = doc.Frontmatter.Revision
		tokens = doc.Frontmatter.TokenEstimate
	}
	if tokens == 0 {
		tokens = memory.EstimateTokens(raw)
	}
	return rev, tokens
}

// SessionStart loads bounded global, project, and optional handoff context
// for injection at agent session startup without ever blocking on failures.
func SessionStart(ctx context.Context, opts Options, projectOverride string, stdin io.Reader) (StartOutput, error) {
	opts = normalizeOptions(opts)

	in, err := ParseHookInput(stdin)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "zarah hook: ignoring malformed stdin JSON: %v\n", err)
	}

	dir := resolveTargetDir(projectOverride, in)
	id, err := projectid.Resolve(dir, opts.DataDir)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "zarah hook: project resolution skipped: %v\n", err)
		return StartOutput{}, nil
	}

	if opts.Sync.PullState != nil {
		pullCtx, cancel := context.WithTimeout(ctx, opts.Sync.Timeout)
		if pullErr := opts.Sync.PullState(pullCtx, id.RepoID); pullErr != nil {
			fmt.Fprintf(opts.Stderr, "zarah hook: remote pull skipped: %v\n", pullErr)
		}
		cancel()
	}

	out := StartOutput{RepoID: id.RepoID}
	var parts []string

	if opts.IncludeGlobal && id.RepoID != projectid.GlobalRepoID {
		gRaw, gErr := os.ReadFile(opts.Store.StatePath(projectid.GlobalRepoID))
		if gErr == nil {
			gRev, gTokens := parseStateMeta(gRaw)
			body := strings.TrimRight(string(gRaw), "\n")
			parts = append(parts, fmt.Sprintf("<!-- zarah:global rev=%d tokens=%d -->\n%s\n<!-- /zarah:global -->", gRev, gTokens, body))
		} else if !errors.Is(gErr, os.ErrNotExist) {
			fmt.Fprintf(opts.Stderr, "zarah hook: global state read skipped: %v\n", gErr)
		}
	}

	pRaw, pErr := os.ReadFile(opts.Store.StatePath(id.RepoID))
	if pErr == nil {
		pRev, pTokens := parseStateMeta(pRaw)
		out.Revision = pRev
		out.TokenEstimate = pTokens
		body := strings.TrimRight(string(pRaw), "\n")
		parts = append(parts, fmt.Sprintf("<!-- zarah:memory repo=%s rev=%d tokens=%d -->\n%s\n<!-- /zarah:memory -->", id.RepoID, pRev, pTokens, body))
	} else if !errors.Is(pErr, os.ErrNotExist) {
		fmt.Fprintf(opts.Stderr, "zarah hook: state read skipped: %v\n", pErr)
	}

	if opts.Handoff.ConsumeHandoff != nil {
		handoffBlock, hErr := opts.Handoff.ConsumeHandoff(ctx, id.RepoID)
		if hErr != nil {
			fmt.Fprintf(opts.Stderr, "zarah hook: handoff consume skipped: %v\n", hErr)
		} else if trimmed := strings.TrimSpace(handoffBlock); trimmed != "" {
			parts = append(parts, trimmed)
			if opts.Sync.PushHandoff != nil {
				pushCtx, cancel := context.WithTimeout(ctx, opts.Sync.Timeout)
				if pushErr := opts.Sync.PushHandoff(pushCtx, id.RepoID); pushErr != nil {
					fmt.Fprintf(opts.Stderr, "zarah hook: handoff consume push skipped: %v\n", pushErr)
				}
				cancel()
			}
		}
	}

	if len(parts) > 0 {
		out.Exists = true
		out.AdditionalContext = strings.Join(parts, "\n")
	}
	return out, nil
}
