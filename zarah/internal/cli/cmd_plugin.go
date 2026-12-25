package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/plugins"
)

var isInteractiveInput = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func promptBinaryPath(stdin io.Reader, stderr io.Writer, homeDir string) (string, error) {
	candidates := plugins.DiscoverBinaryCandidates(homeDir)
	options := make([]string, 0, len(candidates)+1)
	options = append(options, candidates...)
	options = append(options, "zarah")

	defaultBin := options[0]
	fmt.Fprintln(stderr, "Select zarah executable for plugin configuration:")
	for i, opt := range options {
		label := opt
		if i == len(options)-1 && opt == "zarah" {
			label = "zarah (resolve via PATH)"
		}
		if i == 0 {
			fmt.Fprintf(stderr, "  %d) %s (default)\n", i+1, label)
		} else {
			fmt.Fprintf(stderr, "  %d) %s\n", i+1, label)
		}
	}
	fmt.Fprintf(stderr, "Enter number, path, or \"zarah\" [%s]: ", defaultBin)

	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read binary selection: %w", err)
	}
	input := strings.TrimSpace(line)
	if input == "" {
		return defaultBin, nil
	}
	if idx, convErr := strconv.Atoi(input); convErr == nil && idx >= 1 && idx <= len(options) {
		return options[idx-1], nil
	}
	resolved, resErr := plugins.ResolveBinaryPath(input)
	if resErr != nil {
		return "", resErr
	}
	if !plugins.IsBareBinaryName(resolved) && !plugins.IsExecutableFile(resolved) {
		fmt.Fprintf(stderr, "zarah plugin: warning: %s does not exist or is not executable\n", resolved)
	}
	return resolved, nil
}

func printPluginUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  zarah plugin list [--scope <user|workspace>] [--project <dir>] [--json]")
	fmt.Fprintln(w, "  zarah plugin install <tool|all> [--scope <user|workspace>] [--project <dir>] [--bin <path>] [--yes] [--force-all] [--dry-run] [--json]")
	fmt.Fprintln(w, "  zarah plugin uninstall <tool|all> [--scope <user|workspace>] [--project <dir>] [--dry-run] [--json]")
	fmt.Fprintln(w, "  zarah plugin export --tool <tool> --out <dir> [--bin <path>] [--json]")
}

func splitLeadingTarget(args []string) (leading string, rest []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}

func printReports(stdout io.Writer, reports []plugins.InstallReport) {
	for _, rep := range reports {
		for _, ch := range rep.Changes {
			fmt.Fprintf(stdout, "%s: %s %s\n", rep.Tool, ch.Action, ch.Path)
		}
	}
}

func runPlugin(_ GlobalOptions, args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	if len(args) == 0 {
		printPluginUsage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		printPluginUsage(stdout)
		return exitOK
	case "list":
		return runPluginList(args[1:], stdout, stderr)
	case "install":
		return runPluginInstall(args[1:], stdin, stdout, stderr, version)
	case "uninstall":
		return runPluginUninstall(args[1:], stdout, stderr)
	case "export":
		return runPluginExport(args[1:], stdout, stderr, version)
	default:
		fmt.Fprintf(stderr, "zarah plugin: unknown subcommand %q (expected list, install, uninstall, or export)\n", args[0])
		return exitUsage
	}
}

func runPluginList(args []string, stdout, stderr io.Writer) int {
	var scopeRaw, projectDir string
	var asJSON bool

	fs := flag.NewFlagSet("plugin list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&scopeRaw, "scope", "user", "target scope (user|workspace)")
	fs.StringVar(&projectDir, "project", "", "project directory (for workspace scope)")
	fs.BoolVar(&asJSON, "json", false, "output status as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printPluginUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah plugin: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	scope, err := plugins.ParseScope(scopeRaw)
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}

	statuses, err := plugins.Status(scope, "", projectDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitRuntime
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, statuses); err != nil {
			fmt.Fprintf(stderr, "zarah plugin: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	for _, st := range statuses {
		paths := strings.Join(st.Paths, ", ")
		fmt.Fprintf(stdout, "%-12s detected=%-5t installed=%-5t %s\n", st.Tool, st.Detected, st.Installed, paths)
	}
	return exitOK
}

func resolveTargetArg(leading string, fs *flag.FlagSet) (string, error) {
	if leading != "" {
		if fs.NArg() != 0 {
			return "", fmt.Errorf("unexpected argument %q", fs.Arg(0))
		}
		return leading, nil
	}
	if fs.NArg() == 0 {
		return "", fmt.Errorf("missing tool argument (expected antigravity, claude, gemini, codex, cursor, commandcode, or all)")
	}
	if fs.NArg() > 1 {
		return "", fmt.Errorf("unexpected argument %q", fs.Arg(1))
	}
	return fs.Arg(0), nil
}

func runPluginInstall(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	leading, flagArgs := splitLeadingTarget(args)
	var scopeRaw, projectDir, binPath string
	var assumeYes, forceAll, dryRun, asJSON bool

	fs := flag.NewFlagSet("plugin install", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&scopeRaw, "scope", "user", "target scope (user|workspace)")
	fs.StringVar(&projectDir, "project", "", "project directory (for workspace scope)")
	fs.StringVar(&binPath, "bin", "", "explicit path to zarah binary (or \"zarah\" for PATH)")
	fs.BoolVar(&assumeYes, "yes", false, "accept detected zarah binary without prompting")
	fs.BoolVar(&forceAll, "force-all", false, "install for all 6 tools regardless of detection")
	fs.BoolVar(&dryRun, "dry-run", false, "show planned changes without modifying disk")
	fs.BoolVar(&asJSON, "json", false, "output report as JSON")

	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printPluginUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}

	target, err := resolveTargetArg(leading, fs)
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}
	scope, err := plugins.ParseScope(scopeRaw)
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}

	if strings.TrimSpace(binPath) == "" && !assumeYes && !asJSON && isInteractiveInput(stdin) {
		homeDir, _ := os.UserHomeDir()
		selected, promptErr := promptBinaryPath(stdin, stderr, homeDir)
		if promptErr != nil {
			fmt.Fprintf(stderr, "zarah plugin: %v\n", promptErr)
			return exitRuntime
		}
		binPath = selected
	}

	opts := plugins.InstallOptions{
		Scope:      scope,
		ProjectDir: projectDir,
		BinPath:    binPath,
		Version:    version,
		DryRun:     dryRun,
	}

	var reports []plugins.InstallReport
	if strings.EqualFold(target, "all") {
		reports, err = plugins.InstallAll(opts, forceAll)
	} else {
		tool, toolErr := plugins.ParseTool(target)
		if toolErr != nil {
			fmt.Fprintf(stderr, "zarah plugin: %v\n", toolErr)
			return exitUsage
		}
		opts.Tool = tool
		var rep plugins.InstallReport
		rep, err = plugins.Install(opts)
		if err == nil {
			reports = []plugins.InstallReport{rep}
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitRuntime
	}

	if !asJSON {
		if resolvedBin, resErr := plugins.ResolveBinaryPath(opts.BinPath); resErr == nil &&
			!plugins.IsBareBinaryName(resolvedBin) && !plugins.BinaryOnPath("zarah") {
			for _, rep := range reports {
				if rep.Tool == plugins.ToolCommandCode && rep.Scope == plugins.ScopeUser {
					fmt.Fprintf(stderr, "zarah plugin: warning: Command Code mcp.json uses \"zarah\" per Agent Plugins 1.0.0; ensure %s is reachable on PATH\n", resolvedBin)
					break
				}
			}
		}
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, reports); err != nil {
			fmt.Fprintf(stderr, "zarah plugin: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}
	printReports(stdout, reports)
	return exitOK
}

func runPluginUninstall(args []string, stdout, stderr io.Writer) int {
	leading, flagArgs := splitLeadingTarget(args)
	var scopeRaw, projectDir string
	var dryRun, asJSON bool

	fs := flag.NewFlagSet("plugin uninstall", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&scopeRaw, "scope", "user", "target scope (user|workspace)")
	fs.StringVar(&projectDir, "project", "", "project directory (for workspace scope)")
	fs.BoolVar(&dryRun, "dry-run", false, "show planned changes without modifying disk")
	fs.BoolVar(&asJSON, "json", false, "output report as JSON")

	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printPluginUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}

	target, err := resolveTargetArg(leading, fs)
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}
	scope, err := plugins.ParseScope(scopeRaw)
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}

	opts := plugins.InstallOptions{
		Scope:      scope,
		ProjectDir: projectDir,
		DryRun:     dryRun,
	}

	var reports []plugins.InstallReport
	if strings.EqualFold(target, "all") {
		reports, err = plugins.UninstallAll(opts)
	} else {
		tool, toolErr := plugins.ParseTool(target)
		if toolErr != nil {
			fmt.Fprintf(stderr, "zarah plugin: %v\n", toolErr)
			return exitUsage
		}
		opts.Tool = tool
		var rep plugins.InstallReport
		rep, err = plugins.Uninstall(opts)
		if err == nil {
			reports = []plugins.InstallReport{rep}
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitRuntime
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, reports); err != nil {
			fmt.Fprintf(stderr, "zarah plugin: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}
	printReports(stdout, reports)
	return exitOK
}

func runPluginExport(args []string, stdout, stderr io.Writer, version string) int {
	var toolRaw, outDir, binPath string
	var asJSON bool

	fs := flag.NewFlagSet("plugin export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&toolRaw, "tool", "", "target tool (antigravity|claude|gemini|codex|cursor|commandcode)")
	fs.StringVar(&outDir, "out", "", "output directory")
	fs.StringVar(&binPath, "bin", "", "explicit path to zarah binary")
	fs.BoolVar(&asJSON, "json", false, "output report as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printPluginUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah plugin: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}
	if strings.TrimSpace(toolRaw) == "" {
		fmt.Fprintln(stderr, "zarah plugin: --tool is required")
		return exitUsage
	}
	if strings.TrimSpace(outDir) == "" {
		fmt.Fprintln(stderr, "zarah plugin: --out is required")
		return exitUsage
	}

	tool, err := plugins.ParseTool(toolRaw)
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitUsage
	}

	rep, err := plugins.Export(tool, outDir, binPath, version)
	if err != nil {
		fmt.Fprintf(stderr, "zarah plugin: %v\n", err)
		return exitRuntime
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, rep); err != nil {
			fmt.Fprintf(stderr, "zarah plugin: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}
	printReports(stdout, []plugins.InstallReport{rep})
	return exitOK
}
