package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/config"
	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/hooks"
)

func validateHookFormat(raw string) (string, error) {
	f := strings.TrimSpace(strings.ToLower(raw))
	switch f {
	case "", "text":
		return "text", nil
	case "json", "claude", "antigravity":
		return f, nil
	default:
		return "", fmt.Errorf("invalid format %q: expected text, json, claude, or antigravity", raw)
	}
}

func loadHookConfig(global GlobalOptions, stderr io.Writer) (config.Config, error) {
	cfg, err := loadConfig(global)
	if err == nil {
		return cfg, nil
	}
	if global.ConfigPath != "" {
		return config.Config{}, err
	}
	fmt.Fprintf(stderr, "zarah hook: config warning (using defaults): %v\n", err)
	cfg = config.Default()
	if global.DataDir != "" {
		cfg.DataDir = global.DataDir
	}
	return cfg, nil
}

func printHookUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  zarah hook session-start [--project <dir>] [--no-global] [--format <text|json|claude|antigravity>]")
	fmt.Fprintln(w, "  zarah hook session-end [--project <dir>] [--format <text|json|claude|antigravity>]")
}

func runHook(global GlobalOptions, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printHookUsage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		printHookUsage(stdout)
		return exitOK
	case "session-start":
		return runHookSessionStart(global, args[1:], stdin, stdout, stderr)
	case "session-end":
		return runHookSessionEnd(global, args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "zarah: unknown hook %q (expected session-start or session-end)\n", args[0])
		return exitUsage
	}
}

func runHookSessionStart(global GlobalOptions, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var projectDir, formatRaw string
	var noGlobal bool

	fs := flag.NewFlagSet("hook session-start", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory override")
	fs.BoolVar(&noGlobal, "no-global", false, "omit global cross-project state (_global)")
	fs.StringVar(&formatRaw, "format", "text", "output format (text|json|claude|antigravity)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printHookUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah hook session-start: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah hook session-start: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	format, err := validateHookFormat(formatRaw)
	if err != nil {
		fmt.Fprintf(stderr, "zarah hook session-start: %v\n", err)
		return exitUsage
	}

	cfg, err := loadHookConfig(global, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "zarah hook session-start: %v\n", err)
		return exitUsage
	}

	store := newStoreFromConfig(cfg)
	out, err := hooks.SessionStart(context.Background(), hooks.Options{
		DataDir:       cfg.DataDir,
		MachineID:     cfg.MachineID,
		IncludeGlobal: cfg.IncludeGlobal && !noGlobal,
		Store:         store,
		Sync: hooks.SyncHooks{
			Timeout: time.Duration(cfg.Sync.TimeoutMS) * time.Millisecond,
		},
		Handoff: handoff.NewHookCallbacks(cfg.DataDir, store, nil),
		Stderr:  stderr,
	}, projectDir, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "zarah hook session-start: %v\n", err)
		return exitOK
	}

	rendered, err := hooks.FormatStartOutput(format, out)
	if err != nil {
		fmt.Fprintf(stderr, "zarah hook session-start: %v\n", err)
		return exitRuntime
	}
	if rendered != "" {
		fmt.Fprint(stdout, rendered)
	}
	return exitOK
}

func runHookSessionEnd(global GlobalOptions, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var projectDir, formatRaw string

	fs := flag.NewFlagSet("hook session-end", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory override")
	fs.StringVar(&formatRaw, "format", "text", "output format (text|json|claude|antigravity)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printHookUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah hook session-end: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah hook session-end: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	format, err := validateHookFormat(formatRaw)
	if err != nil {
		fmt.Fprintf(stderr, "zarah hook session-end: %v\n", err)
		return exitUsage
	}

	cfg, err := loadHookConfig(global, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "zarah hook session-end: %v\n", err)
		return exitUsage
	}

	store := newStoreFromConfig(cfg)
	out, err := hooks.SessionEnd(context.Background(), hooks.Options{
		DataDir:   cfg.DataDir,
		MachineID: cfg.MachineID,
		Store:     store,
		Sync: hooks.SyncHooks{
			Timeout: time.Duration(cfg.Sync.TimeoutMS) * time.Millisecond,
		},
		Handoff: handoff.NewHookCallbacks(cfg.DataDir, store, nil),
		Stderr:  stderr,
	}, projectDir, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "zarah hook session-end: %v\n", err)
		return exitOK
	}

	rendered, err := hooks.FormatEndOutput(format, out)
	if err != nil {
		fmt.Fprintf(stderr, "zarah hook session-end: %v\n", err)
		return exitRuntime
	}
	fmt.Fprint(stdout, rendered)
	return exitOK
}
