package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/carlosrabelo/zarah/zarah/internal/spool"
)

func runSpool(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "Usage: zarah spool status [--json]")
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprintln(stdout, "Usage: zarah spool status [--json]")
		return exitOK
	case "status":
		return runSpoolStatus(global, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "zarah spool: unknown subcommand %q (expected status)\n", args[0])
		return exitUsage
	}
}

func runSpoolStatus(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var asJSON bool
	fs := flag.NewFlagSet("spool status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&asJSON, "json", false, "output spool status as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah spool status [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah spool status: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah spool status: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah spool status: %v\n", err)
		return exitUsage
	}

	st, err := spool.NewQueue(cfg.DataDir).Status()
	if err != nil {
		fmt.Fprintf(stderr, "zarah spool status: %v\n", err)
		return exitRuntime
	}
	if asJSON {
		if err := writeIndentedJSON(stdout, st); err != nil {
			fmt.Fprintf(stderr, "zarah spool status: encode json: %v\n", err)
			return exitRuntime
		}
		return exitOK
	}

	fmt.Fprintf(stdout, "pending=%d corrupt=%d rejected=%d\n", st.Pending, st.Corrupt, st.Rejected)
	if st.OldestID != "" {
		fmt.Fprintf(stdout, "oldest=%s newest=%s\n", st.OldestID, st.NewestID)
	}
	return exitOK
}
