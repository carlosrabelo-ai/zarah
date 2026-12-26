package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/mcp"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

func runMCP(global GlobalOptions, args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	var projectDir, repoIDFlag, dataDirFlag string

	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "default project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "default repository ID override")
	fs.StringVar(&dataDirFlag, "data-dir", "", "override data directory")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah mcp [--project <dir>] [--repo-id <id>] [--data-dir <dir>]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah mcp: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah mcp: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}
	if projectDir != "" && repoIDFlag != "" {
		fmt.Fprintln(stderr, "zarah mcp: cannot combine --project with --repo-id")
		return exitUsage
	}
	if repoIDFlag != "" && !projectid.IsValidRepoID(repoIDFlag) {
		fmt.Fprintf(stderr, "zarah mcp: invalid --repo-id %q\n", repoIDFlag)
		return exitUsage
	}
	if dataDirFlag != "" {
		global.DataDir = dataDirFlag
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah mcp: %v\n", err)
		return exitUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store := newStoreFromConfig(cfg)
	idx, needsRebuild, err := index.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah mcp: warning: open index: %v\n", err)
	} else {
		defer idx.Close()
		if needsRebuild {
			if _, rErr := idx.RebuildAll(ctx); rErr != nil {
				fmt.Fprintf(stderr, "zarah mcp: warning: rebuild index: %v\n", rErr)
			}
		}
	}

	srv := mcp.NewServer(mcp.Options{
		Version:        version,
		DataDir:        cfg.DataDir,
		DefaultProject: projectDir,
		DefaultRepoID:  repoIDFlag,
		MachineID:      cfg.MachineID,
		Store:          store,
		Index:          idx,
		OnAppend:       makeSpoolOnAppend(cfg),
		Stderr:         stderr,
	})
	var clearRemote func(context.Context, string) error
	if cfg.Sync.Enabled {
		clearRemote = func(callCtx context.Context, repoID string) error {
			return pushHandoffTombstone(callCtx, cfg, repoID, version)
		}
	}
	handoff.RegisterMCPTool(srv, handoff.MCPOptions{
		DataDir:        cfg.DataDir,
		DefaultProject: projectDir,
		Store:          store,
		ClearRemote:    clearRemote,
	})
	if err := srv.Serve(ctx, stdin, stdout); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(stderr, "zarah mcp: %v\n", err)
		return exitRuntime
	}
	return exitOK
}
