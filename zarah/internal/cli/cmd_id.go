package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

func runID(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var projectDir string
	var asJSON bool
	var pin bool

	fs := flag.NewFlagSet("id", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "directory to resolve (defaults to CWD)")
	fs.BoolVar(&asJSON, "json", false, "output identity as JSON")
	fs.BoolVar(&pin, "pin", false, "write .zarah-id in the resolved project root")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah id [--project <dir>] [--json] [--pin]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah id: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah id: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah id: %v\n", err)
		return exitUsage
	}

	id, err := projectid.Resolve(projectDir, cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah id: %v\n", err)
		var invErr *projectid.InvalidZarahIDError
		if errors.As(err, &invErr) {
			return exitUsage
		}
		return exitRuntime
	}

	if pin {
		if _, err := projectid.Pin(projectDir, id); err != nil {
			fmt.Fprintf(stderr, "zarah id: %v\n", err)
			return exitRuntime
		}
	}

	if asJSON {
		data, err := json.MarshalIndent(id, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "zarah id: encode json: %v\n", err)
			return exitRuntime
		}
		fmt.Fprintln(stdout, string(data))
		return exitOK
	}

	fmt.Fprintln(stdout, id.RepoID)
	return exitOK
}
