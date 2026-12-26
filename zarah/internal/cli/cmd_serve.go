package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/config"
	"github.com/carlosrabelo/zarah/zarah/internal/gitrepo"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/server"
	"github.com/carlosrabelo/zarah/zarah/internal/web"
)

func runServe(global GlobalOptions, args []string, stdout, stderr io.Writer, version string) int {
	var listen, dataDirFlag, tokenEnv, timezoneFlag string
	var commitInterval int
	var noGit, webFlag bool

	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&listen, "listen", "", "listen host:port (defaults to config or 127.0.0.1:7842)")
	fs.StringVar(&dataDirFlag, "data-dir", "", "override data directory")
	fs.StringVar(&tokenEnv, "token-env", "ZARAH_SERVER_TOKEN", "environment variable holding bearer token")
	fs.IntVar(&commitInterval, "commit-interval", 0, "git auto-commit debounce interval in seconds")
	fs.BoolVar(&noGit, "no-git", false, "disable git auto-commit")
	fs.BoolVar(&webFlag, "web", false, "enable embedded read-only web console at /zarah/")
	fs.StringVar(&timezoneFlag, "timezone", "", "display timezone for the web console (IANA name, e.g. America/Sao_Paulo, or Local)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah serve [--listen <host:port>] [--data-dir <dir>] [--token-env <VAR>] [--commit-interval <sec>] [--no-git] [--web] [--timezone <IANA>]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah serve: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah serve: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}
	if dataDirFlag != "" {
		global.DataDir = dataDirFlag
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah serve: %v\n", err)
		return exitUsage
	}

	addr := strings.TrimSpace(listen)
	if addr == "" {
		addr = cfg.Server.Listen
	}
	if addr == "" {
		addr = server.DefaultListenAddr
	}
	validatedAddr, err := server.ValidateListenAddr(addr)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitUsage
	}

	token := os.Getenv(tokenEnv)
	if token == "" {
		token = cfg.Server.Token
	}
	if len(token) < server.MinServerTokenBytes {
		fmt.Fprintf(stderr, "zarah serve: bearer token must be at least %d bytes\n", server.MinServerTokenBytes)
		return exitUsage
	}

	intervalSec := commitInterval
	if intervalSec == 0 {
		intervalSec = cfg.Server.CommitIntervalSec
	}
	if intervalSec < 1 || intervalSec > 3600 {
		fmt.Fprintf(stderr, "zarah serve: invalid --commit-interval %d: must be between 1 and 3600\n", intervalSec)
		return exitUsage
	}

	tzName := strings.TrimSpace(timezoneFlag)
	if tzName == "" {
		tzName = cfg.Server.Timezone
	}
	webLoc, err := config.LoadLocation(tzName)
	if err != nil {
		fmt.Fprintf(stderr, "zarah serve: %v\n", err)
		return exitUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	idx, needsRebuild, err := index.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "zarah serve: open index: %v\n", err)
		return exitRuntime
	}
	defer idx.Close()
	if needsRebuild {
		if _, err := idx.RebuildAll(ctx); err != nil {
			fmt.Fprintf(stderr, "zarah serve: rebuild index: %v\n", err)
			return exitRuntime
		}
	}

	autoCommit := cfg.Server.AutoCommit && !noGit
	var cw *gitrepo.CommitWorker
	if autoCommit {
		repo, err := gitrepo.EnsureRepo(cfg.DataDir)
		if err != nil {
			fmt.Fprintf(stderr, "zarah serve: init git repo: %v\n", err)
			return exitRuntime
		}
		cw = gitrepo.NewCommitWorker(repo, time.Duration(intervalSec)*time.Second, stderr)
		cw.Start(ctx)
		defer func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := cw.Shutdown(shutCtx); err != nil {
				fmt.Fprintf(stderr, "zarah serve: git flush on shutdown: %v\n", err)
			}
		}()
	}

	store := newStoreFromConfig(cfg)
	srv, err := server.NewServer(server.Options{
		Listen:       validatedAddr,
		Token:        token,
		Version:      version,
		DataDir:      cfg.DataDir,
		Store:        store,
		Index:        idx,
		CommitWorker: cw,
		AutoCommit:   autoCommit,
		Stderr:       stderr,
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitUsage
	}

	if webFlag || cfg.Server.WebEnabled {
		webHandler, err := web.NewHandler(web.Options{
			DataDir:  cfg.DataDir,
			Token:    token,
			Version:  version,
			Store:    store,
			Index:    idx,
			Location: webLoc,
		})
		if err != nil {
			fmt.Fprintf(stderr, "zarah serve: init web console: %v\n", err)
			return exitRuntime
		}
		srv.MountHandler(web.MountPath, webHandler)
	}

	fmt.Fprintf(stderr, "zarah serve listening on http://%s\n", validatedAddr)
	if err := srv.ListenAndServe(ctx); err != nil {
		fmt.Fprintf(stderr, "zarah serve: %v\n", err)
		return exitRuntime
	}
	return exitOK
}
