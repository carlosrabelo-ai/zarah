package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os/exec"
	"runtime"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/config"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/server"
	"github.com/carlosrabelo/zarah/zarah/internal/web"
)

var openBrowser = defaultOpenBrowser

func runUI(global GlobalOptions, args []string, stdout, stderr io.Writer) int {
	var explicitURL, projectDir, repoIDFlag string
	var globalFlag, printOnly bool

	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&explicitURL, "url", "", "override server base URL")
	fs.StringVar(&projectDir, "project", "", "open console directly to the resolved project directory")
	fs.StringVar(&repoIDFlag, "repo-id", "", "open console directly to an explicit repo ID")
	fs.BoolVar(&globalFlag, "global", false, "open console directly to _global")
	fs.BoolVar(&printOnly, "print", false, "print the resolved URL without opening a browser")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah ui [--url <base-url>] [--project <dir>] [--repo-id <id>] [--global] [--print]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah ui: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah ui: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}
	if globalFlag && projectDir != "" {
		fmt.Fprintln(stderr, "zarah ui: cannot combine --global with --project")
		return exitUsage
	}
	if globalFlag && repoIDFlag != "" && repoIDFlag != projectid.GlobalRepoID {
		fmt.Fprintln(stderr, "zarah ui: cannot combine --global with --repo-id")
		return exitUsage
	}
	if projectDir != "" && repoIDFlag != "" {
		fmt.Fprintln(stderr, "zarah ui: cannot combine --project with --repo-id")
		return exitUsage
	}
	if repoIDFlag != "" && !projectid.IsValidRepoID(repoIDFlag) {
		fmt.Fprintf(stderr, "zarah ui: invalid repo_id %q\n", repoIDFlag)
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah ui: %v\n", err)
		return exitUsage
	}

	targetRepoID := ""
	if globalFlag || projectDir != "" || repoIDFlag != "" {
		repoID, _, code, rErr := resolveRepoScope(projectDir, repoIDFlag, globalFlag, cfg.DataDir)
		if rErr != nil {
			var invErr *projectid.InvalidZarahIDError
			if errors.As(rErr, &invErr) {
				fmt.Fprintf(stderr, "zarah ui: %v\n", rErr)
				return exitUsage
			}
			fmt.Fprintf(stderr, "zarah ui: %v\n", rErr)
			return code
		}
		targetRepoID = repoID
	}

	targetURL, err := resolveUIURL(explicitURL, cfg, targetRepoID)
	if err != nil {
		fmt.Fprintf(stderr, "zarah ui: %v\n", err)
		return exitUsage
	}

	fmt.Fprintln(stdout, targetURL)
	if printOnly {
		return exitOK
	}
	if err := openBrowser(targetURL); err != nil {
		fmt.Fprintf(stderr, "zarah ui: open browser: %v\n", err)
		return exitRuntime
	}
	return exitOK
}

func resolveUIURL(explicitURL string, cfg config.Config, repoID string) (string, error) {
	base := strings.TrimSpace(explicitURL)
	if base == "" {
		base = strings.TrimSpace(cfg.Sync.ServerURL)
	}
	if base == "" {
		listen := strings.TrimSpace(cfg.Server.Listen)
		if listen == "" {
			listen = server.DefaultListenAddr
		}
		host, port, err := net.SplitHostPort(listen)
		if err != nil {
			return "", fmt.Errorf("invalid server.listen %q: %w", listen, err)
		}
		switch host {
		case "", "0.0.0.0":
			host = "127.0.0.1"
		case "::":
			host = "::1"
		}
		base = "http://" + net.JoinHostPort(host, port)
	}

	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("invalid URL %q: %w", base, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("invalid URL %q: scheme must be http or https", base)
	}
	if u.Host == "" {
		return "", fmt.Errorf("invalid URL %q: host is required", base)
	}

	u.RawQuery = ""
	u.Fragment = ""
	u.RawPath = ""

	p := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(p, web.BasePath) {
		p += web.BasePath
	}
	if repoID != "" {
		u.Path = p + "/projects/" + url.PathEscape(repoID)
	} else {
		u.Path = p + "/"
	}
	return u.String(), nil
}

func defaultOpenBrowser(targetURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	default:
		if bin, err := exec.LookPath("xdg-open"); err == nil {
			cmd = exec.Command(bin, targetURL)
		} else if bin, err := exec.LookPath("gio"); err == nil {
			cmd = exec.Command(bin, "open", targetURL)
		} else if bin, err := exec.LookPath("wslview"); err == nil {
			cmd = exec.Command(bin, targetURL)
		} else {
			return errors.New("no browser opener found (tried xdg-open, gio, wslview)")
		}
	}
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Start()
}
