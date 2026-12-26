package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

func printHandoffUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  zarah handoff write [--project <dir>] [--repo-id <id>] [--agent <name>] [--summary <text>] [--next <text>] [--ttl-hours <N>] [--json]")
	fmt.Fprintln(w, "  zarah handoff show [--project <dir>] [--repo-id <id>] [--json]")
	fmt.Fprintln(w, "  zarah handoff clear [--project <dir>] [--repo-id <id>]")
}

func runHandoff(global GlobalOptions, args []string, stdout, stderr io.Writer, version string) int {
	if len(args) == 0 {
		printHandoffUsage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		printHandoffUsage(stdout)
		return exitOK
	case "write":
		return runHandoffWrite(global, args[1:], stdout, stderr)
	case "show":
		return runHandoffShow(global, args[1:], stdout, stderr)
	case "clear":
		return runHandoffClear(global, args[1:], stdout, stderr, version)
	default:
		fmt.Fprintf(stderr, "zarah handoff: unknown subcommand %q (expected write, show, or clear)\n", args[0])
		return exitUsage
	}
}

func resolveHandoffTarget(projectDir, repoIDFlag, dataDir string) (repoID, rootDir string, code int, err error) {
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
	return id.RepoID, id.RootDir, exitOK, nil
}

func runHandoffWrite(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var projectDir, repoIDFlag, agent, summary, nextStep string
	var ttlHours int
	var asJSON bool

	fs := flag.NewFlagSet("handoff write", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "explicit repo ID")
	fs.StringVar(&agent, "agent", "cli", "originating agent name")
	fs.StringVar(&summary, "summary", "", "current task summary (max 512 bytes)")
	fs.StringVar(&nextStep, "next", "", "next immediate action (max 512 bytes)")
	fs.IntVar(&ttlHours, "ttl-hours", handoff.DefaultTTLHrs, "expiry TTL in hours (1..720)")
	fs.BoolVar(&asJSON, "json", false, "output handoff as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printHandoffUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah handoff write: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah handoff write: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah handoff write: %v\n", err)
		return exitUsage
	}
	repoID, rootDir, code, err := resolveHandoffTarget(projectDir, repoIDFlag, cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah handoff write: %v\n", err)
		return code
	}

	doc, err := handoff.Capture(newStoreFromConfig(cfg), handoff.CaptureOptions{
		DataDir:   cfg.DataDir,
		RepoID:    repoID,
		RootDir:   rootDir,
		FromAgent: agent,
		Summary:   summary,
		NextStep:  nextStep,
		TTLHours:  ttlHours,
	})
	if err != nil {
		fmt.Fprintf(stderr, "zarah handoff write: %v\n", err)
		var valErr *handoff.ValidationError
		if errors.As(err, &valErr) {
			return exitUsage
		}
		return exitRuntime
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, doc); err != nil {
			fmt.Fprintf(stderr, "zarah handoff write: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}
	fmt.Fprintf(stdout, "handoff written for %s (from=%s, expires=%s)\n", doc.RepoID, doc.FromAgent, doc.ExpiresAt)
	return exitOK
}

func runHandoffShow(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var projectDir, repoIDFlag string
	var asJSON bool

	fs := flag.NewFlagSet("handoff show", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "explicit repo ID")
	fs.BoolVar(&asJSON, "json", false, "output handoff as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printHandoffUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah handoff show: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah handoff show: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah handoff show: %v\n", err)
		return exitUsage
	}
	repoID, _, code, err := resolveHandoffTarget(projectDir, repoIDFlag, cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah handoff show: %v\n", err)
		return code
	}

	doc, ok, err := handoff.Load(newStoreFromConfig(cfg), repoID)
	if err != nil {
		fmt.Fprintf(stderr, "zarah handoff show: %v\n", err)
		return exitRuntime
	}
	if asJSON {
		var ptr *handoff.HandoffDoc
		if ok {
			ptr = &doc
		}
		if err := writeIndentedJSON(stdout, map[string]any{"exists": ok, "handoff": ptr}); err != nil {
			fmt.Fprintf(stderr, "zarah handoff show: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}
	if !ok {
		return exitOK
	}
	raw, err := handoff.Render(doc)
	if err != nil {
		fmt.Fprintf(stderr, "zarah handoff show: %v\n", err)
		return exitRuntime
	}
	_, _ = stdout.Write(raw)
	return exitOK
}

func runHandoffClear(global GlobalOptions, args []string, stdout, stderr io.Writer, version string) int {
	var projectDir, repoIDFlag string

	fs := flag.NewFlagSet("handoff clear", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.StringVar(&repoIDFlag, "repo-id", "", "explicit repo ID")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printHandoffUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah handoff clear: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah handoff clear: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah handoff clear: %v\n", err)
		return exitUsage
	}
	repoID, _, code, err := resolveHandoffTarget(projectDir, repoIDFlag, cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah handoff clear: %v\n", err)
		return code
	}

	if err := handoff.Clear(newStoreFromConfig(cfg), repoID); err != nil {
		fmt.Fprintf(stderr, "zarah handoff clear: %v\n", err)
		return exitRuntime
	}
	if cfg.Sync.Enabled {
		if sErr := pushHandoffTombstone(context.Background(), cfg, repoID, version); sErr != nil {
			fmt.Fprintf(stderr, "zarah handoff clear: remote clear skipped: %v\n", sErr)
		}
	}
	fmt.Fprintf(stdout, "handoff cleared for %s\n", repoID)
	return exitOK
}
