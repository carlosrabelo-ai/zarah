package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
)

func runReindex(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var full, asJSON bool

	fs := flag.NewFlagSet("reindex", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&full, "full", false, "rebuild the entire SQLite FTS5 index from scratch")
	fs.BoolVar(&asJSON, "json", false, "output rebuild stats as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah reindex [--full] [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah reindex: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah reindex: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah reindex: %v\n", err)
		return exitUsage
	}

	idx, needsRebuild, err := index.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah reindex: %v\n", err)
		return exitRuntime
	}
	defer idx.Close()

	ctx := context.Background()
	var stats index.RebuildStats
	if full || needsRebuild {
		stats, err = idx.RebuildAll(ctx)
	} else {
		stats, err = idx.SyncIncremental(ctx)
	}
	if err != nil {
		fmt.Fprintf(stderr, "zarah reindex: %v\n", err)
		return exitRuntime
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, stats); err != nil {
			fmt.Fprintf(stderr, "zarah reindex: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	if stats.Rebuilt {
		fmt.Fprintf(stdout, "rebuilt index (files=%d, indexed=%d, events=%d)\n",
			stats.FilesScanned, stats.FilesIndexed, stats.EventsCount)
	} else {
		fmt.Fprintf(stdout, "synced index (files=%d, indexed=%d, removed=%d, events=%d)\n",
			stats.FilesScanned, stats.FilesIndexed, stats.FilesRemoved, stats.EventsCount)
	}
	return exitOK
}
