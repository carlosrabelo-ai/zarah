package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
	"github.com/carlosrabelo/zarah/zarah/internal/config"
)

const (
	maxInitTokenBytes = 4096
	initVerifyTimeout = 1500 * time.Millisecond
)

type initOutput struct {
	Path        string `json:"path"`
	Mode        string `json:"mode"`
	SyncEnabled bool   `json:"sync_enabled"`
	Verified    bool   `json:"verified"`
	VerifyError string `json:"verify_error,omitempty"`
}

func resolveInitConfigPath(explicitPath string) (string, error) {
	if explicitPath != "" {
		return config.ExpandHomePath(explicitPath)
	}
	if envPath := strings.TrimSpace(os.Getenv("ZARAH_CONFIG")); envPath != "" {
		return config.ExpandHomePath(envPath)
	}
	return config.DefaultConfigPath()
}

func validateServerURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", errors.New("invalid --server-url: must not contain whitespace")
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid --server-url %q: expected http:// or https:// URL with host", trimmed)
	}
	return strings.TrimRight(trimmed, "/"), nil
}

func renderMinimalConfigYAML(machineID, serverURL, token string) []byte {
	var b strings.Builder
	if machineID != "" {
		b.WriteString("machine_id: ")
		b.WriteString(machineID)
		b.WriteByte('\n')
	}
	if serverURL != "" {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("sync:\n")
		b.WriteString("  enabled: true\n")
		b.WriteString("  server_url: ")
		b.WriteString(serverURL)
		b.WriteByte('\n')
		if token != "" {
			b.WriteString("  token: ")
			b.WriteString(strconv.Quote(token))
			b.WriteByte('\n')
		}
	}
	if b.Len() == 0 {
		b.WriteString("# zarah workstation configuration\n")
	}
	return []byte(b.String())
}

func readTokenFromStdin(stdin io.Reader) (string, int, error) {
	if stdin == nil {
		return "", exitUsage, errors.New("token from stdin is empty")
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, maxInitTokenBytes+1))
	if err != nil {
		return "", exitRuntime, fmt.Errorf("read token from stdin: %w", err)
	}
	if len(raw) > maxInitTokenBytes {
		return "", exitUsage, fmt.Errorf("token from stdin exceeds maximum length of %d bytes", maxInitTokenBytes)
	}
	tok := strings.TrimSpace(string(raw))
	if tok == "" {
		return "", exitUsage, errors.New("token from stdin is empty")
	}
	if strings.ContainsAny(tok, "\r\n") {
		return "", exitUsage, errors.New("token from stdin must be a single line")
	}
	return tok, exitOK, nil
}

func verifyInitServer(serverURL, token, version string) error {
	if version == "" {
		version = "dev"
	}
	client := &http.Client{Timeout: initVerifyTimeout}

	hCtx, hCancel := context.WithTimeout(context.Background(), initVerifyTimeout)
	defer hCancel()
	hReq, err := http.NewRequestWithContext(hCtx, http.MethodGet, serverURL+"/v1/health", nil)
	if err != nil {
		return errors.New(redactToken(fmt.Sprintf("health probe failed: %v", err), token))
	}
	hReq.Header.Set("User-Agent", "zarah/"+version)
	hResp, err := client.Do(hReq)
	if err != nil {
		return errors.New(redactToken(fmt.Sprintf("health probe failed: %v", err), token))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(hResp.Body, maxInitTokenBytes))
	_ = hResp.Body.Close()
	if hResp.StatusCode != http.StatusOK {
		return fmt.Errorf("health probe returned HTTP %d", hResp.StatusCode)
	}

	if token == "" {
		return nil
	}

	sCtx, sCancel := context.WithTimeout(context.Background(), initVerifyTimeout)
	defer sCancel()
	sReq, err := http.NewRequestWithContext(sCtx, http.MethodGet, serverURL+"/v1/status", nil)
	if err != nil {
		return errors.New(redactToken(fmt.Sprintf("status probe failed: %v", err), token))
	}
	sReq.Header.Set("User-Agent", "zarah/"+version)
	sReq.Header.Set("Authorization", "Bearer "+token)
	sResp, err := client.Do(sReq)
	if err != nil {
		return errors.New(redactToken(fmt.Sprintf("status probe failed: %v", err), token))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(sResp.Body, maxInitTokenBytes))
	_ = sResp.Body.Close()
	if sResp.StatusCode == http.StatusUnauthorized || sResp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("auth probe rejected with HTTP %d", sResp.StatusCode)
	}
	if sResp.StatusCode != http.StatusOK {
		return fmt.Errorf("status probe returned HTTP %d", sResp.StatusCode)
	}
	return nil
}

func runInit(global GlobalOptions, args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	var serverURLRaw, tokenFlag, machineIDRaw string
	var tokenStdin, force, noVerify, asJSON bool

	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&serverURLRaw, "server-url", "", "sync server base URL (http:// or https://)")
	fs.StringVar(&tokenFlag, "token", "", "bearer token for sync server authentication")
	fs.BoolVar(&tokenStdin, "token-stdin", false, "read bearer token from stdin (max 4096 bytes)")
	fs.StringVar(&machineIDRaw, "machine-id", "", "optional workstation machine identifier override")
	fs.BoolVar(&force, "force", false, "overwrite existing config file")
	fs.BoolVar(&noVerify, "no-verify", false, "skip server health and auth verification")
	fs.BoolVar(&asJSON, "json", false, "output result as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Usage: zarah init [--server-url <url>] [--token <token> | --token-stdin] [--machine-id <id>] [--force] [--no-verify] [--json]")
			return exitOK
		}
		fmt.Fprintf(stderr, "zarah init: %v\n", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "zarah init: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}
	if tokenFlag != "" && tokenStdin {
		fmt.Fprintln(stderr, "zarah init: cannot combine --token with --token-stdin")
		return exitUsage
	}

	token := strings.TrimSpace(tokenFlag)
	if tokenStdin {
		var code int
		var err error
		token, code, err = readTokenFromStdin(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "zarah init: %v\n", err)
			return code
		}
	}

	serverURL := ""
	if strings.TrimSpace(serverURLRaw) != "" {
		var err error
		serverURL, err = validateServerURL(serverURLRaw)
		if err != nil {
			fmt.Fprintf(stderr, "zarah init: %v\n", err)
			return exitUsage
		}
	}
	if token != "" && serverURL == "" {
		fmt.Fprintln(stderr, "zarah init: --server-url is required when providing a token")
		return exitUsage
	}

	machineID := ""
	if strings.TrimSpace(machineIDRaw) != "" {
		machineID = config.SanitizeMachineID(machineIDRaw)
	}

	destPath, err := resolveInitConfigPath(global.ConfigPath)
	if err != nil {
		fmt.Fprintf(stderr, "zarah init: %v\n", err)
		return exitRuntime
	}

	if _, err := os.Stat(destPath); err == nil {
		if !force {
			fmt.Fprintf(stderr, "zarah init: config already exists at %s (pass --force to overwrite)\n", destPath)
			return exitUsage
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stderr, "zarah init: stat %s: %v\n", destPath, err)
		return exitRuntime
	}

	data := renderMinimalConfigYAML(machineID, serverURL, token)
	if err := atomicfile.Write(destPath, data, 0o600); err != nil {
		fmt.Fprintf(stderr, "zarah init: write %s: %v\n", destPath, err)
		return exitRuntime
	}

	out := initOutput{
		Path:        destPath,
		Mode:        "0600",
		SyncEnabled: serverURL != "",
	}
	exitCode := exitOK
	verifying := serverURL != "" && !noVerify
	if verifying {
		if err := verifyInitServer(serverURL, token, version); err != nil {
			out.Verified = false
			out.VerifyError = redactToken(err.Error(), token)
			exitCode = exitRuntime
		} else {
			out.Verified = true
		}
	}

	if asJSON {
		if err := writeIndentedJSON(stdout, out); err != nil {
			fmt.Fprintf(stderr, "zarah init: encode json: %v\n", err)
			return exitRuntime
		}
		return exitCode
	}

	if verifying {
		fmt.Fprintf(stdout, "wrote %s (mode 0600, sync=true, verified=%t)\n", out.Path, out.Verified)
		if !out.Verified {
			fmt.Fprintf(stderr, "zarah init: verification failed: %s\n", out.VerifyError)
		}
		return exitCode
	}
	fmt.Fprintf(stdout, "wrote %s (mode 0600, sync=%t)\n", out.Path, out.SyncEnabled)
	return exitCode
}
