package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
	"github.com/carlosrabelo/zarah/zarah/internal/syncclient"
)

type syncReport struct {
	RepoID           string                `json:"repo_id"`
	Applied          int                   `json:"applied"`
	Duplicates       int                   `json:"duplicates"`
	Rejected         int                   `json:"rejected"`
	Pending          int                   `json:"pending"`
	PulledEvents     int                   `json:"pulled_events"`
	StateUpdated     bool                  `json:"state_updated"`
	HandoffSyncState string                `json:"handoff_sync,omitempty"`
	Drain            syncclient.DrainStats `json:"drain"`
}

func runSpool(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "Usage: zarah spool status [--json]")
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprintln(stdout, "Usage: zarah spool status [--json]")
		return exitOK
	case "status":
		return runSpoolStatus(global, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "zarah spool: unknown subcommand %q (expected status)\n", args[0])
		return exitUsage
	}
}

func runSpoolStatus(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var asJSON bool
	fs := flag.NewFlagSet("spool status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&asJSON, "json", false, "output spool status as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah spool status [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah spool status: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah spool status: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah spool status: %v\n", err)
		return exitUsage
	}

	st, err := spool.NewQueue(cfg.DataDir).Status()
	if err != nil {
		fmt.Fprintf(stderr, "zarah spool status: %v\n", err)
		return exitRuntime
	}
	if asJSON {
		if err := writeIndentedJSON(stdout, st); err != nil {
			fmt.Fprintf(stderr, "zarah spool status: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	fmt.Fprintf(stdout, "pending=%d corrupt=%d rejected=%d\n", st.Pending, st.Corrupt, st.Rejected)
	if st.OldestID != "" {
		fmt.Fprintf(stdout, "oldest=%s newest=%s\n", st.OldestID, st.NewestID)
	}
	return exitOK
}

func runSync(global GlobalOptions, args []string, stdout, stderr io.Writer, version string) int {
	var projectDir, repoIDFlag string
	var globalFlag, pushOnly, pullOnly, asJSON bool

	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "explicit repo ID")
	fs.BoolVar(&globalFlag, "global", false, "sync global cross-project state (_global)")
	fs.BoolVar(&pushOnly, "push-only", false, "only push queued local events and handoff")
	fs.BoolVar(&pullOnly, "pull-only", false, "only pull remote events, state, and handoff")
	fs.BoolVar(&asJSON, "json", false, "output sync report as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah sync [--project <dir>] [--repo-id <id>] [--global] [--push-only] [--pull-only] [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah sync: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah sync: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}
	if pushOnly && pullOnly {
		fmt.Fprintln(stderr, "zarah sync: cannot combine --push-only and --pull-only")
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah sync: %v\n", err)
		return exitUsage
	}
	client, err := syncclient.NewClient(syncclient.Options{
		ServerURL: cfg.Sync.ServerURL,
		Token:     cfg.Sync.Token,
		Version:   version,
		Timeout:   syncclient.DefaultSyncTimeout,
	})
	if err != nil {
		fmt.Fprintf(stderr, "zarah sync: %v\n", err)
		return exitUsage
	}

	repoID, _, code, err := resolveRepoScope(projectDir, repoIDFlag, globalFlag, cfg.DataDir)
	if err != nil {
		var invErr *projectid.InvalidZarahIDError
		if errors.As(err, &invErr) {
			fmt.Fprintf(stderr, "zarah sync: %v\n", err)
			return exitUsage
		}
		fmt.Fprintf(stderr, "zarah sync: %v\n", err)
		return code
	}

	ctx := context.Background()
	store := newStoreFromConfig(cfg)
	q := spool.NewQueue(cfg.DataDir)
	report := syncReport{RepoID: repoID}

	if !pullOnly {
		stats, err := client.DrainSpool(ctx, q)
		report.Drain = stats
		report.Applied = stats.Applied
		report.Duplicates = stats.Duplicates
		report.Rejected = stats.Rejected
		report.Pending = stats.Pending
		if err != nil {
			return handleSyncError(stderr, err)
		}
	} else if st, err := q.Status(); err == nil {
		report.Pending = st.Pending
	}

	if !pushOnly {
		var idx *index.Index
		if opened, needsRebuild, iErr := index.Open(cfg.DataDir); iErr == nil {
			idx = opened
			if needsRebuild {
				_, _ = idx.RebuildAll(ctx)
			}
			defer idx.Close()
		}
		pulled, err := client.PullAndApplyEvents(ctx, cfg.DataDir, repoID, store, idx, time.Now().UTC())
		if err != nil {
			return handleSyncError(stderr, err)
		}
		report.PulledEvents = pulled

		states, _ := syncclient.LoadSyncState(cfg.DataDir)
		res, err := client.PullState(ctx, repoID, states[repoID].StateETag)
		if err != nil {
			return handleSyncError(stderr, err)
		}
		if !res.NotModified {
			if err := applyPulledState(cfg.DataDir, repoID, store, res); err != nil {
				fmt.Fprintf(stderr, "zarah sync: apply pulled state: %v\n", err)
				return exitRuntime
			}
			if idx != nil {
				if uErr := idx.UpsertStateFile(ctx, repoID); uErr != nil {
					fmt.Fprintf(stderr, "zarah sync: warning: update index state: %v\n", uErr)
				}
			}
			report.StateUpdated = true
		}
	}

	hState, err := client.SyncHandoff(ctx, repoID, store, time.Now().UTC(), pushOnly, pullOnly)
	if err != nil {
		return handleSyncError(stderr, err)
	}
	report.HandoffSyncState = hState

	if asJSON {
		if err := writeIndentedJSON(stdout, report); err != nil {
			fmt.Fprintf(stderr, "zarah sync: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	fmt.Fprintf(stdout, "synced %s: applied=%d duplicates=%d rejected=%d pending=%d pulled=%d state_updated=%v handoff=%s\n",
		report.RepoID, report.Applied, report.Duplicates, report.Rejected, report.Pending, report.PulledEvents, report.StateUpdated, report.HandoffSyncState)
	return exitOK
}

func handleSyncError(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "zarah sync: %v\n", err)
	if errors.Is(err, syncclient.ErrUnauthorized) {
		return exitAuth
	}
	return exitRuntime
}
