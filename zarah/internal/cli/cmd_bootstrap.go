package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/carlosrabelo/zarah/zarah/internal/bootstrap"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

func runBootstrap(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var projectDir string
	var commits int
	var dryRun, asJSON bool

	fs := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "repository directory to scan (defaults to CWD)")
	fs.IntVar(&commits, "commits", bootstrap.DefaultMaxCommits, "recent non-merge commits to summarize (0..50)")
	fs.BoolVar(&dryRun, "dry-run", false, "print proposed seed events without writing")
	fs.BoolVar(&asJSON, "json", false, "output report as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah bootstrap [--project <dir>] [--commits <N>] [--dry-run] [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah bootstrap: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah bootstrap: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}
	if commits < 0 || commits > bootstrap.MaxAllowedCommits {
		fmt.Fprintf(stderr, "zarah bootstrap: invalid --commits %d: must be between 0 and %d\n", commits, bootstrap.MaxAllowedCommits)
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah bootstrap: %v\n", err)
		return exitUsage
	}

	var idx *index.Index
	if !dryRun {
		opened, _, idxErr := index.Open(cfg.DataDir)
		if idxErr != nil {
			fmt.Fprintf(stderr, "zarah bootstrap: open index: %v\n", idxErr)
			return exitRuntime
		}
		idx = opened
		defer idx.Close()
	}

	var onAppend func(ev memory.Event, remoteURL string) error
	if cfg.Sync.Enabled {
		onAppend = func(ev memory.Event, remoteURL string) error {
			if err := enqueueSpoolEvent(cfg.DataDir, ev, remoteURL); err != nil {
				fmt.Fprintf(stderr, "zarah bootstrap: warning: enqueue spool: %v\n", err)
			}
			return nil
		}
	}

	report, err := bootstrap.Run(context.Background(), bootstrap.Options{
		ProjectDir: projectDir,
		DataDir:    cfg.DataDir,
		MachineID:  cfg.MachineID,
		MaxCommits: commits,
		DryRun:     dryRun,
		OnAppend:   onAppend,
	}, newStoreFromConfig(cfg), idx)
	if err != nil {
		fmt.Fprintf(stderr, "zarah bootstrap: %v\n", err)
		var invErr *projectid.InvalidZarahIDError
		if errors.As(err, &invErr) {
			return exitUsage
		}
		return exitRuntime
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, report); err != nil {
			fmt.Fprintf(stderr, "zarah bootstrap: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	if report.DryRun {
		fmt.Fprintf(stdout, "dry-run %s: proposed=%d\n", report.RepoID, report.Proposed)
		for _, ev := range report.Events {
			fmt.Fprintf(stdout, "  [%s] (%s) %s\n", ev.Type, ev.Source, ev.Content)
		}
		return exitOK
	}
	fmt.Fprintf(stdout, "bootstrapped %s: proposed=%d appended=%d deduplicated=%d tokens=%d\n",
		report.RepoID, report.Proposed, report.Appended, report.Deduplicated, report.TokenEstimate)
	return exitOK
}
