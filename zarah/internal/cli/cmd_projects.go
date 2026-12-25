package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"text/tabwriter"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

// ProjectEntry summarizes a local project stored under <data-dir>/projects/.
type ProjectEntry struct {
	RepoID           string `json:"repo_id"`
	IsGlobal         bool   `json:"is_global"`
	Revision         uint64 `json:"revision"`
	TokenEstimate    int    `json:"token_estimate"`
	TokenBudget      int    `json:"token_budget"`
	HasActiveHandoff bool   `json:"has_active_handoff"`
	UpdatedAt        string `json:"updated_at,omitempty"`
	RemoteURL        string `json:"remote_url,omitempty"`
}

func hasActiveProjectHandoff(store *memory.Store, repoID string, now time.Time) bool {
	doc, ok, err := handoff.Load(store, repoID)
	if err != nil || !ok || doc.Consumed {
		return false
	}
	exp, err := time.Parse(time.RFC3339, doc.ExpiresAt)
	if err != nil || now.After(exp) {
		return false
	}
	return true
}

func listProjects(dataDir string, store *memory.Store, now time.Time) ([]ProjectEntry, error) {
	projectsDir := filepath.Join(dataDir, "projects")
	dirEntries, err := os.ReadDir(projectsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ProjectEntry{}, nil
		}
		return nil, fmt.Errorf("read projects dir: %w", err)
	}

	entries := make([]ProjectEntry, 0, len(dirEntries))
	for _, e := range dirEntries {
		if !e.IsDir() || !projectid.IsValidRepoID(e.Name()) {
			continue
		}
		repoID := e.Name()
		active := hasActiveProjectHandoff(store, repoID, now)
		doc, ok, lErr := store.LoadState(repoID)
		if (lErr != nil || !ok) && !active {
			continue
		}
		entry := ProjectEntry{
			RepoID:           repoID,
			IsGlobal:         repoID == projectid.GlobalRepoID,
			HasActiveHandoff: active,
		}
		if lErr == nil && ok {
			entry.Revision = doc.Frontmatter.Revision
			entry.TokenEstimate = doc.Frontmatter.TokenEstimate
			entry.TokenBudget = doc.Frontmatter.TokenBudget
			entry.UpdatedAt = doc.Frontmatter.UpdatedAt
			entry.RemoteURL = doc.Frontmatter.RemoteURL
		}
		entries = append(entries, entry)
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsGlobal != entries[j].IsGlobal {
			return entries[i].IsGlobal
		}
		if entries[i].UpdatedAt != entries[j].UpdatedAt {
			return entries[i].UpdatedAt > entries[j].UpdatedAt
		}
		return entries[i].RepoID < entries[j].RepoID
	})
	return entries, nil
}

func printProjectsUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  zarah projects list [--json]")
}

func runProjects(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printProjectsUsage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		printProjectsUsage(stdout)
		return exitOK
	case "list":
		return runProjectsList(global, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "zarah projects: unknown subcommand %q (expected list)\n", args[0])
		return exitUsage
	}
}

func runProjectsList(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var asJSON bool
	fs := flag.NewFlagSet("projects list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&asJSON, "json", false, "output projects as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printProjectsUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah projects list: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah projects list: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah projects list: %v\n", err)
		return exitUsage
	}

	store := newStoreFromConfig(cfg)
	entries, err := listProjects(cfg.DataDir, store, time.Now().UTC())
	if err != nil {
		fmt.Fprintf(stderr, "zarah projects list: %v\n", err)
		return exitRuntime
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, entries); err != nil {
			fmt.Fprintf(stderr, "zarah projects list: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	if len(entries) == 0 {
		fmt.Fprintln(stdout, "No projects found.")
		return exitOK
	}

	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PROJECT\tREV\tTOKENS\tHANDOFF\tUPDATED")
	for _, e := range entries {
		handoffCol := "-"
		if e.HasActiveHandoff {
			handoffCol = "active"
		}
		updated := e.UpdatedAt
		if updated == "" {
			updated = "-"
		}
		fmt.Fprintf(tw, "%s\t%d\t%d / %d\t%s\t%s\n",
			e.RepoID, e.Revision, e.TokenEstimate, e.TokenBudget, handoffCol, updated)
	}
	_ = tw.Flush()
	return exitOK
}
