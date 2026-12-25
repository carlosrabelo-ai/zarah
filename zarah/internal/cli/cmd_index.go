package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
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

func shortEventID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func runSearch(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	leading, rest := splitLeadingTarget(args)
	var projectDir, repoIDFlag, sinceFlag, untilFlag string
	var globalFlag, allFlag, rawFlag, asJSON bool
	var typeFlags, tagFlags stringSliceFlag
	limit := index.DefaultSearchLimit

	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "explicit repo ID")
	fs.BoolVar(&globalFlag, "global", false, "search global cross-project state (_global)")
	fs.BoolVar(&allFlag, "all", false, "search across all indexed projects")
	fs.Var(&typeFlags, "type", "filter by event type (repeatable)")
	fs.Var(&tagFlags, "tag", "filter by exact lowercase tag (repeatable, AND semantics)")
	fs.StringVar(&sinceFlag, "since", "", "inclusive lower timestamp bound (YYYY-MM-DD or RFC3339)")
	fs.StringVar(&untilFlag, "until", "", "inclusive upper timestamp bound (YYYY-MM-DD or RFC3339)")
	fs.BoolVar(&rawFlag, "raw", false, "disable recency decay and active-state boost")
	fs.IntVar(&limit, "limit", index.DefaultSearchLimit, "maximum number of results (1-50)")
	fs.BoolVar(&asJSON, "json", false, "output hits as JSON")

	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah search [--project <dir>] [--repo-id <id>] [--global] [--all] [--type <TYPE> ...] [--tag <tag> ...] [--since <date|RFC3339>] [--until <date|RFC3339>] [--raw] [--limit <N>] [--json] <query>")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah search: %v\n", err)
		return exitUsage
	}

	var queryParts []string
	if leading != "" {
		queryParts = append(queryParts, leading)
	}
	queryParts = append(queryParts, fs.Args()...)
	query := strings.TrimSpace(strings.Join(queryParts, " "))
	if query == "" {
		fmt.Fprintln(stderr, "zarah search: query is required")
		return exitUsage
	}
	if limit < 1 {
		fmt.Fprintf(stderr, "zarah search: invalid limit %d: must be >= 1\n", limit)
		return exitUsage
	}
	if allFlag && (globalFlag || repoIDFlag != "") {
		fmt.Fprintln(stderr, "zarah search: cannot combine --all with --global or --repo-id")
		return exitUsage
	}

	var evTypes []memory.EventType
	for _, raw := range typeFlags {
		t, err := memory.ParseEventType(raw)
		if err != nil {
			fmt.Fprintf(stderr, "zarah search: %v\n", err)
			return exitUsage
		}
		evTypes = append(evTypes, t)
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah search: %v\n", err)
		return exitUsage
	}

	repoID := ""
	if !allFlag {
		var code int
		repoID, _, code, err = resolveRepoScope(projectDir, repoIDFlag, globalFlag, cfg.DataDir)
		if err != nil {
			fmt.Fprintf(stderr, "zarah search: %v\n", err)
			return code
		}
	}

	idx, needsRebuild, err := index.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah search: %v\n", err)
		return exitRuntime
	}
	defer idx.Close()

	ctx := context.Background()
	if needsRebuild {
		if _, err := idx.RebuildAll(ctx); err != nil {
			fmt.Fprintf(stderr, "zarah search: %v\n", err)
			return exitRuntime
		}
	}

	hits, err := idx.Search(ctx, index.SearchRequest{
		Query:  query,
		RepoID: repoID,
		Types:  evTypes,
		Tags:   tagFlags,
		Since:  sinceFlag,
		Until:  untilFlag,
		Raw:    rawFlag,
		Limit:  limit,
	})
	if err != nil {
		fmt.Fprintf(stderr, "zarah search: %v\n", err)
		var valErr *memory.ValidationError
		if errors.As(err, &valErr) {
			return exitUsage
		}
		return exitRuntime
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, hits); err != nil {
			fmt.Fprintf(stderr, "zarah search: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	for _, hit := range hits {
		tagSuffix := ""
		if len(hit.Tags) > 0 {
			tagSuffix = " [tags:" + strings.Join(hit.Tags, ",") + "]"
		}
		fmt.Fprintf(stdout, "[%s] [%s] (%s %s score=%.2f) %s%s\n",
			hit.Timestamp, hit.Type, hit.RepoID, shortEventID(hit.EventID), hit.Score, hit.Snippet, tagSuffix)
	}
	return exitOK
}
