package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/config"
)

const (
	exitOK      = 0
	exitRuntime = 1
	exitUsage   = 2
	exitAuth    = 3
)

// GlobalOptions holds flags accepted before the subcommand name.
type GlobalOptions struct {
	ConfigPath string
	DataDir    string
}

func loadConfig(opts GlobalOptions) (config.Config, error) {
	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		return config.Config{}, err
	}
	if opts.DataDir != "" {
		expanded, err := config.ExpandHomePath(opts.DataDir)
		if err != nil {
			return config.Config{}, err
		}
		if strings.TrimSpace(expanded) == "" {
			return config.Config{}, errors.New("data_dir cannot be empty")
		}
		cfg.DataDir = expanded
	}
	return cfg, nil
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "zarah - Persistent file-first Markdown memory for coding agents")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  zarah [--config <path>] [--data-dir <path>] <command> [args]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commands:")
	fmt.Fprintln(w, "  help       Show this usage summary")
	fmt.Fprintln(w, "  version    Print version information")
	fmt.Fprintln(w, "  id         Resolve path-agnostic project ID")
	fmt.Fprintln(w, "  state      Print project memory state")
	fmt.Fprintln(w, "  append     Append a typed memory event")
	fmt.Fprintln(w, "  forget     Retract an active memory event by UUIDv7")
	fmt.Fprintln(w, "  history    Show supersession and retraction history for an event")
	fmt.Fprintln(w, "  reindex    Rebuild or sync the SQLite FTS5 index")
	fmt.Fprintln(w, "  search     Search project memory with BM25 ranking")
	fmt.Fprintln(w, "  mcp        Run the MCP stdio server")
	fmt.Fprintln(w, "  hook       Run session-start or session-end lifecycle hook")
	fmt.Fprintln(w, "  plugin     Manage agent plugin bundles")
	fmt.Fprintln(w, "  bootstrap  Seed initial memory from repo manifests and Git log")
	fmt.Fprintln(w, "  handoff    Write, inspect, or clear cross-agent handoff state")
	fmt.Fprintln(w, "  spool      Inspect offline sync spool status")
	fmt.Fprintln(w, "  sync       Synchronize with a remote zarah server")
	fmt.Fprintln(w, "  serve      Run the HTTP/REST sync server")
	fmt.Fprintln(w, "  ui         Open the web console in the default browser")
	fmt.Fprintln(w, "  doctor     Diagnose local memory, spool, plugins, and sync server health")
	fmt.Fprintln(w, "  projects   List or safely remove local stored projects")
	fmt.Fprintln(w, "  init       Generate a minimal 0600 workstation config.yaml")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Global flags:")
	fmt.Fprintln(w, "  --config <path>    Path to YAML configuration file")
	fmt.Fprintln(w, "  --data-dir <path>  Override data directory")
	fmt.Fprintln(w, "  --version          Print version information")
	fmt.Fprintln(w, "  -h, --help         Show this usage summary")
}

// Run parses global flags and dispatches the selected subcommand, returning a process exit code.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	if version == "" {
		version = "dev"
	}

	var opts GlobalOptions
	var showVersion bool

	fs := flag.NewFlagSet("zarah", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.ConfigPath, "config", "", "path to YAML configuration file")
	fs.StringVar(&opts.DataDir, "data-dir", "", "override data directory")
	fs.BoolVar(&showVersion, "version", false, "print version information")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah: %v\n", err)
		return exitUsage
	}

	if showVersion {
		fmt.Fprintf(stdout, "zarah %s\n", version)
		return exitOK
	}

	rest := fs.Args()
	if len(rest) == 0 {
		printUsage(stdout)
		return exitOK
	}

	cmd := rest[0]
	switch cmd {
	case "help":
		printUsage(stdout)
		return exitOK
	case "version":
		fmt.Fprintf(stdout, "zarah %s\n", version)
		return exitOK
	case "id":
		return runID(opts, rest[1:], stdout, stderr)
	case "state":
		return runState(opts, rest[1:], stdout, stderr)
	case "append":
		return runAppend(opts, rest[1:], stdin, stdout, stderr)
	case "forget":
		return runForget(opts, rest[1:], stdout, stderr)
	case "history":
		return runHistory(opts, rest[1:], stdout, stderr)
	case "reindex":
		return runReindex(opts, rest[1:], stdout, stderr)
	case "search":
		return runSearch(opts, rest[1:], stdout, stderr)
	case "mcp":
		return runMCP(opts, rest[1:], stdin, stdout, stderr, version)
	case "hook":
		return runHook(opts, rest[1:], stdin, stdout, stderr, version)
	case "plugin":
		return runPlugin(opts, rest[1:], stdin, stdout, stderr, version)
	case "bootstrap":
		return runBootstrap(opts, rest[1:], stdout, stderr)
	case "handoff":
		return runHandoff(opts, rest[1:], stdout, stderr, version)
	case "spool":
		return runSpool(opts, rest[1:], stdout, stderr)
	case "sync":
		return runSync(opts, rest[1:], stdout, stderr, version)
	case "serve":
		return runServe(opts, rest[1:], stdout, stderr, version)
	case "ui":
		return runUI(opts, rest[1:], stdout, stderr)
	case "doctor":
		return runDoctor(opts, rest[1:], stdout, stderr, version)
	case "projects":
		return runProjects(opts, rest[1:], stdout, stderr)
	case "init":
		return runInit(opts, rest[1:], stdin, stdout, stderr, version)
	default:
		fmt.Fprintf(stderr, "zarah: unknown command %q\n", cmd)
		return exitUsage
	}
}
