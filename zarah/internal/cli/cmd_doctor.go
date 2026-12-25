package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/config"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/plugins"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
)

const (
	doctorStatusOK   = "ok"
	doctorStatusWarn = "warn"
	doctorStatusFail = "fail"
)

// DoctorCheck represents a single diagnostic check result.
type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// DoctorReport holds the structured output of `zarah doctor`.
type DoctorReport struct {
	Version    string        `json:"version"`
	ConfigPath string        `json:"config_path,omitempty"`
	DataDir    string        `json:"data_dir"`
	Checks     []DoctorCheck `json:"checks"`
	OK         bool          `json:"ok"`
}

func resolveEffectiveConfigPath(explicitPath string) string {
	if explicitPath != "" {
		return explicitPath
	}
	if envPath := strings.TrimSpace(os.Getenv("ZARAH_CONFIG")); envPath != "" {
		return envPath
	}
	defPath, err := config.DefaultConfigPath()
	if err != nil {
		return ""
	}
	return defPath
}

func checkDoctorConfig(cfg config.Config, cfgPath string) (DoctorCheck, string) {
	if cfgPath == "" {
		return DoctorCheck{Name: "config", Status: doctorStatusOK, Detail: "using built-in defaults"}, ""
	}
	info, err := os.Stat(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DoctorCheck{Name: "config", Status: doctorStatusOK, Detail: "using built-in defaults"}, ""
		}
		return DoctorCheck{Name: "config", Status: doctorStatusFail, Detail: fmt.Sprintf("stat %s: %v", cfgPath, err)}, cfgPath
	}
	hasToken := strings.TrimSpace(cfg.Sync.Token) != "" || strings.TrimSpace(cfg.Server.Token) != ""
	perm := info.Mode().Perm()
	if hasToken && perm&0o077 != 0 {
		return DoctorCheck{
			Name:   "config",
			Status: doctorStatusWarn,
			Detail: fmt.Sprintf("%s has mode %04o with token set (run chmod 600)", cfgPath, perm),
		}, cfgPath
	}
	return DoctorCheck{
		Name:   "config",
		Status: doctorStatusOK,
		Detail: fmt.Sprintf("%s (mode %04o)", cfgPath, perm),
	}, cfgPath
}

func checkDoctorProjectID(projectDir, dataDir string) DoctorCheck {
	id, err := projectid.Resolve(projectDir, dataDir)
	if err != nil {
		return DoctorCheck{Name: "project_id", Status: doctorStatusFail, Detail: err.Error()}
	}
	detail := fmt.Sprintf("repo_id=%s source=%s", id.RepoID, id.Source)
	if id.RemoteURL != "" {
		detail += " remote_url=" + id.RemoteURL
	}
	return DoctorCheck{Name: "project_id", Status: doctorStatusOK, Detail: detail}
}

func checkDoctorIndex(ctx context.Context, dataDir string) DoctorCheck {
	dbPath := filepath.Join(dataDir, "index.db")
	if _, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DoctorCheck{Name: "index", Status: doctorStatusOK, Detail: "not initialized"}
		}
		return DoctorCheck{Name: "index", Status: doctorStatusFail, Detail: fmt.Sprintf("stat index.db: %v", err)}
	}
	idx, needsRebuild, err := index.Open(dataDir)
	if err != nil {
		return DoctorCheck{Name: "index", Status: doctorStatusFail, Detail: err.Error()}
	}
	defer idx.Close()
	if needsRebuild {
		return DoctorCheck{Name: "index", Status: doctorStatusWarn, Detail: "index requires rebuild (run zarah reindex --full)"}
	}
	count, err := idx.EventCount(ctx)
	if err != nil {
		return DoctorCheck{Name: "index", Status: doctorStatusFail, Detail: err.Error()}
	}
	return DoctorCheck{Name: "index", Status: doctorStatusOK, Detail: fmt.Sprintf("events=%d", count)}
}

func checkDoctorSpool(dataDir string) DoctorCheck {
	st, err := spool.NewQueue(dataDir).Status()
	if err != nil {
		return DoctorCheck{Name: "spool", Status: doctorStatusFail, Detail: err.Error()}
	}
	detail := fmt.Sprintf("pending=%d corrupt=%d rejected=%d", st.Pending, st.Corrupt, st.Rejected)
	if st.Corrupt > 0 || st.Rejected > 0 {
		return DoctorCheck{Name: "spool", Status: doctorStatusWarn, Detail: detail}
	}
	return DoctorCheck{Name: "spool", Status: doctorStatusOK, Detail: detail}
}

func checkDoctorPlugins(projectDir string) DoctorCheck {
	statuses, err := plugins.Status(plugins.ScopeUser, "", projectDir)
	if err != nil {
		return DoctorCheck{Name: "plugins", Status: doctorStatusFail, Detail: err.Error()}
	}
	installed := make([]string, 0, len(statuses))
	for _, st := range statuses {
		if st.Installed {
			installed = append(installed, string(st.Tool))
		}
	}
	if len(installed) == 0 {
		return DoctorCheck{Name: "plugins", Status: doctorStatusOK, Detail: "none installed"}
	}
	return DoctorCheck{Name: "plugins", Status: doctorStatusOK, Detail: "installed: " + strings.Join(installed, ", ")}
}

func runDoctor(global GlobalOptions, args []string, stdout, stderr io.Writer, version string) int {
	var projectDir string
	var asJSON bool

	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&projectDir, "project", "", "project directory (defaults to CWD)")
	fs.BoolVar(&asJSON, "json", false, "output diagnostic report as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah doctor [--project <dir>] [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah doctor: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah doctor: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}

	cfg, err := loadConfig(global)
	if err != nil {
		fmt.Fprintf(stderr, "zarah doctor: %v\n", err)
		return exitUsage
	}

	if version == "" {
		version = "dev"
	}
	ctx := context.Background()
	cfgCheck, effectivePath := checkDoctorConfig(cfg, resolveEffectiveConfigPath(global.ConfigPath))
	checks := []DoctorCheck{
		cfgCheck,
		checkDoctorProjectID(projectDir, cfg.DataDir),
		checkDoctorIndex(ctx, cfg.DataDir),
		checkDoctorSpool(cfg.DataDir),
		checkDoctorPlugins(projectDir),
	}

	ok := true
	for _, ch := range checks {
		if ch.Status == doctorStatusFail {
			ok = false
			break
		}
	}

	report := DoctorReport{
		Version:    version,
		ConfigPath: effectivePath,
		DataDir:    cfg.DataDir,
		Checks:     checks,
		OK:         ok,
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, report); err != nil {
			fmt.Fprintf(stderr, "zarah doctor: encode json: %v\n", err)
			return exitRuntime
		}
	} else {
		for _, ch := range report.Checks {
			fmt.Fprintf(stdout, "[%s] %s: %s\n", strings.ToUpper(ch.Status), ch.Name, ch.Detail)
		}
	}

	if !report.OK {
		return exitRuntime
	}
	return exitOK
}
