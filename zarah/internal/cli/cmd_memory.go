package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/config"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type stateJSONOutput struct {
	RepoID        string `json:"repo_id"`
	Exists        bool   `json:"exists"`
	Revision      uint64 `json:"revision"`
	TokenEstimate int    `json:"token_estimate"`
	UpdatedAt     string `json:"updated_at"`
	StateMarkdown string `json:"state_markdown"`
}

func newStoreFromConfig(cfg config.Config) *memory.Store {
	compCfg := memory.DefaultCompactionConfig()
	compCfg.TokenBudget = cfg.TokenBudget
	compCfg.GlobalTokenBudget = cfg.GlobalTokenBudget
	compCfg.WIPTTLDays = cfg.WIPTTLDays
	compCfg.DeadEndTTLDays = cfg.DeadEndTTLDays
	return memory.NewStore(cfg.DataDir, compCfg, cfg.DedupThreshold)
}

func resolveRepoScope(projectDir, repoIDFlag string, globalFlag bool, dataDir string) (string, string, int, error) {
	if globalFlag && repoIDFlag != "" && repoIDFlag != projectid.GlobalRepoID {
		return "", "", exitUsage, fmt.Errorf("cannot combine --global with --repo-id")
	}
	if globalFlag {
		return projectid.GlobalRepoID, "", exitOK, nil
	}
	if repoIDFlag != "" {
		if !projectid.IsValidRepoID(repoIDFlag) {
			return "", "", exitUsage, fmt.Errorf("invalid repo_id %q", repoIDFlag)
		}
		return repoIDFlag, "", exitOK, nil
	}

	id, err := projectid.Resolve(projectDir, dataDir)
	if err != nil {
		var invErr *projectid.InvalidZarahIDError
		if errors.As(err, &invErr) {
			return "", "", exitUsage, err
		}
		return "", "", exitRuntime, err
	}
	return id.RepoID, id.RemoteURL, exitOK, nil
}

func writeIndentedJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func syncIndexAfterAppend(dataDir string, ev memory.Event, logPath string, stderr io.Writer) {
	idx, needsRebuild, err := index.Open(dataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah append: warning: open index: %v\n", err)
		return
	}
	defer idx.Close()

	ctx := context.Background()
	if needsRebuild {
		if _, err := idx.RebuildAll(ctx); err != nil {
			fmt.Fprintf(stderr, "zarah append: warning: rebuild index: %v\n", err)
		}
		return
	}
	if err := idx.UpsertEvent(ctx, ev, logPath); err != nil {
		fmt.Fprintf(stderr, "zarah append: warning: update index: %v\n", err)
	}
	if err := idx.UpsertStateFile(ctx, ev.RepoID); err != nil {
		fmt.Fprintf(stderr, "zarah append: warning: update index state: %v\n", err)
	}
}

func runState(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var projectDir, repoIDFlag string
	var globalFlag, asJSON bool

	fs := flag.NewFlagSet("state", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "explicit repo ID")
	fs.BoolVar(&globalFlag, "global", false, "read global cross-project state (_global)")
	fs.BoolVar(&asJSON, "json", false, "output state as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah state [--project <dir>] [--repo-id <id>] [--global] [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah state: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah state: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah state: %v\n", err)
		return exitUsage
	}

	repoID, _, code, err := resolveRepoScope(projectDir, repoIDFlag, globalFlag, cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah state: %v\n", err)
		return code
	}

	store := newStoreFromConfig(cfg)
	raw, err := os.ReadFile(store.StatePath(repoID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if asJSON {
				if err := writeIndentedJSON(stdout, stateJSONOutput{RepoID: repoID, Exists: false}); err != nil {
					fmt.Fprintf(stderr, "zarah state: encode json: %v\n", err)
					return exitRuntime
				}
			}
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah state: %v\n", err)
		return exitRuntime
	}

	if asJSON {
		doc, err := memory.ParseState(raw)
		if err != nil {
			fmt.Fprintf(stderr, "zarah state: %v\n", err)
			return exitRuntime
		}
		out := stateJSONOutput{
			RepoID:        repoID,
			Exists:        true,
			Revision:      doc.Frontmatter.Revision,
			TokenEstimate: doc.Frontmatter.TokenEstimate,
			UpdatedAt:     doc.Frontmatter.UpdatedAt,
			StateMarkdown: string(raw),
		}
		if err := writeIndentedJSON(stdout, out); err != nil {
			fmt.Fprintf(stderr, "zarah state: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	if _, err := stdout.Write(raw); err != nil {
		fmt.Fprintf(stderr, "zarah state: %v\n", err)
		return exitRuntime
	}
	return exitOK
}

func runAppend(global GlobalOptions, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var eventType, supersedes, expiresRaw, projectDir, repoIDFlag string
	var tags stringSliceFlag
	var force, globalFlag, asJSON bool

	fs := flag.NewFlagSet("append", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&eventType, "type", "", "event type (DECISION|WIP|NEXT|DEAD_END)")
	fs.Var(&tags, "tag", "event tag (repeatable)")
	fs.StringVar(&supersedes, "supersedes", "", "event UUIDv7 replaced by this event")
	fs.StringVar(&expiresRaw, "expires", "", "optional expiration (YYYY-MM-DD, <N>d, or RFC3339)")
	fs.BoolVar(&force, "force", false, "write event even if deduplicated")
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "explicit repo ID")
	fs.BoolVar(&globalFlag, "global", false, "write global cross-project state (_global)")
	fs.BoolVar(&asJSON, "json", false, "output result as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah append --type <DECISION|WIP|NEXT|DEAD_END> [--tag <t> ...] [--supersedes <id>] [--expires <YYYY-MM-DD|Nd|RFC3339>] [--force] [--project <dir>] [--repo-id <id>] [--global] [--json] <content|->")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah append: %v\n", err)
		return exitUsage
	}
	if strings.TrimSpace(eventType) == "" {
		fmt.Fprintln(stderr, "zarah append: --type is required")
		return exitUsage
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "zarah append: event content is required")
		return exitUsage
	}

	var content string
	if fs.NArg() == 1 && fs.Arg(0) == "-" {
		if stdin != nil {
			b, err := io.ReadAll(io.LimitReader(stdin, int64(memory.MaxEventContentBytes)+1))
			if err != nil {
				fmt.Fprintf(stderr, "zarah append: read stdin: %v\n", err)
				return exitRuntime
			}
			if len(b) > memory.MaxEventContentBytes {
				fmt.Fprintf(stderr, "zarah append: stdin content exceeds maximum length of %d bytes\n", memory.MaxEventContentBytes)
				return exitUsage
			}
			content = string(b)
		}
	} else {
		content = strings.Join(fs.Args(), " ")
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah append: %v\n", err)
		return exitUsage
	}

	repoID, remoteURL, code, err := resolveRepoScope(projectDir, repoIDFlag, globalFlag, cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah append: %v\n", err)
		return code
	}

	expiresAt, err := memory.ParseExpiration(expiresRaw, time.Now().UTC())
	if err != nil {
		fmt.Fprintf(stderr, "zarah append: %v\n", err)
		return exitUsage
	}

	res, err := newStoreFromConfig(cfg).Append(memory.AppendRequest{
		RepoID:     repoID,
		RemoteURL:  remoteURL,
		Type:       memory.EventType(eventType),
		Content:    content,
		Tags:       tags,
		Supersedes: supersedes,
		ExpiresAt:  expiresAt,
		MachineID:  cfg.MachineID,
		Force:      force,
	})
	if err != nil {
		fmt.Fprintf(stderr, "zarah append: %v\n", err)
		var valErr *memory.ValidationError
		if errors.As(err, &valErr) {
			return exitUsage
		}
		return exitRuntime
	}

	if !res.Deduplicated {
		syncIndexAfterAppend(cfg.DataDir, res.Event, res.LogPath, stderr)
		if cfg.Sync.Enabled {
			if err := enqueueSpoolEvent(cfg.DataDir, res.Event, remoteURL); err != nil {
				fmt.Fprintf(stderr, "zarah append: warning: enqueue spool: %v\n", err)
			}
		}
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, res); err != nil {
			fmt.Fprintf(stderr, "zarah append: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	if res.Deduplicated {
		fmt.Fprintf(stdout, "deduplicated -> %s (rev=%d, tokens=%d)\n", res.MatchedID, res.Revision, res.Compaction.TokenEstimate)
	} else {
		fmt.Fprintf(stdout, "appended %s (rev=%d, tokens=%d)\n", res.Event.ID.String(), res.Revision, res.Compaction.TokenEstimate)
	}
	return exitOK
}

func runForget(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	leading, rest := splitLeadingTarget(args)
	var projectDir, repoIDFlag, reason string
	var globalFlag, asJSON bool

	fs := flag.NewFlagSet("forget", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "explicit repo ID")
	fs.BoolVar(&globalFlag, "global", false, "retract from global cross-project state (_global)")
	fs.StringVar(&reason, "reason", "", "optional retraction reason stored in the daily log")
	fs.BoolVar(&asJSON, "json", false, "output result as JSON")

	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah forget <event-id> [--project <dir>] [--repo-id <id>] [--global] [--reason <text>] [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah forget: %v\n", err)
		return exitUsage
	}

	var eventID string
	if leading != "" {
		if fs.NArg() != 0 {
			fmt.Fprintf(stderr, "zarah forget: unexpected argument %q\n", fs.Arg(0))
			return exitUsage
		}
		eventID = leading
	} else {
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "zarah forget: expected exactly one <event-id> argument")
			return exitUsage
		}
		eventID = fs.Arg(0)
	}

	if _, err := uuidv7.Parse(eventID); err != nil {
		fmt.Fprintf(stderr, "zarah forget: %v\n", err)
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah forget: %v\n", err)
		return exitUsage
	}

	repoID, remoteURL, code, err := resolveRepoScope(projectDir, repoIDFlag, globalFlag, cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah forget: %v\n", err)
		return code
	}

	res, err := newStoreFromConfig(cfg).Append(memory.AppendRequest{
		RepoID:     repoID,
		RemoteURL:  remoteURL,
		Type:       memory.EventRetract,
		Content:    reason,
		Supersedes: eventID,
		MachineID:  cfg.MachineID,
	})
	if err != nil {
		fmt.Fprintf(stderr, "zarah forget: %v\n", err)
		var valErr *memory.ValidationError
		if errors.As(err, &valErr) {
			return exitUsage
		}
		return exitRuntime
	}

	syncIndexAfterAppend(cfg.DataDir, res.Event, res.LogPath, stderr)
	if cfg.Sync.Enabled {
		if err := enqueueSpoolEvent(cfg.DataDir, res.Event, remoteURL); err != nil {
			fmt.Fprintf(stderr, "zarah forget: warning: enqueue spool: %v\n", err)
		}
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, res); err != nil {
			fmt.Fprintf(stderr, "zarah forget: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	fmt.Fprintf(stdout, "retracted %s via %s (rev=%d, tokens=%d)\n", eventID, res.Event.ID.String(), res.Revision, res.Compaction.TokenEstimate)
	return exitOK
}

func runHistory(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	leading, rest := splitLeadingTarget(args)
	var projectDir, repoIDFlag string
	var globalFlag, asJSON bool

	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "explicit repo ID")
	fs.BoolVar(&globalFlag, "global", false, "inspect global cross-project state (_global)")
	fs.BoolVar(&asJSON, "json", false, "output history chain as JSON")

	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah history <event-id> [--project <dir>] [--repo-id <id>] [--global] [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah history: %v\n", err)
		return exitUsage
	}

	var eventID string
	if leading != "" {
		if fs.NArg() != 0 {
			fmt.Fprintf(stderr, "zarah history: unexpected argument %q\n", fs.Arg(0))
			return exitUsage
		}
		eventID = leading
	} else {
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "zarah history: expected exactly one <event-id> argument")
			return exitUsage
		}
		eventID = fs.Arg(0)
	}

	if _, err := uuidv7.Parse(eventID); err != nil {
		fmt.Fprintf(stderr, "zarah history: %v\n", err)
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah history: %v\n", err)
		return exitUsage
	}

	repoID, _, code, err := resolveRepoScope(projectDir, repoIDFlag, globalFlag, cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah history: %v\n", err)
		return code
	}

	chain, err := newStoreFromConfig(cfg).EventHistory(repoID, eventID)
	if err != nil {
		fmt.Fprintf(stderr, "zarah history: %v\n", err)
		var valErr *memory.ValidationError
		if errors.As(err, &valErr) {
			return exitUsage
		}
		return exitRuntime
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, chain); err != nil {
			fmt.Fprintf(stderr, "zarah history: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	fmt.Fprintf(stdout, "History for %s (%s, %d event(s)):\n", chain.Target, chain.RepoID, len(chain.Nodes))
	for _, node := range chain.Nodes {
		extra := ""
		if node.Event.Supersedes != "" {
			extra = " supersedes=" + node.Event.Supersedes
		}
		fmt.Fprintf(stdout, "- [%s] [%s] [%s] %s%s: %s\n",
			node.Event.Timestamp.UTC().Format(time.RFC3339),
			node.Event.Type,
			node.Status,
			node.Event.ID.String(),
			extra,
			node.Event.Content,
		)
	}
	return exitOK
}
