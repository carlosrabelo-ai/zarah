package projectid

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const sshConfigTimeout = 2 * time.Second

var safeSSHHostPattern = regexp.MustCompile(`^[a-zA-Z0-9._:-]+$`)

// SSHHostResolver resolves an OpenSSH host alias to its effective hostname and port.
type SSHHostResolver func(ctx context.Context, host string) (hostname string, port string, ok bool)

func isSafeSSHHost(host string) (string, bool) {
	clean := strings.TrimSpace(host)
	if len(clean) >= 2 && strings.HasPrefix(clean, "[") && strings.HasSuffix(clean, "]") {
		clean = clean[1 : len(clean)-1]
	}
	if clean == "" || strings.HasPrefix(clean, "-") {
		return "", false
	}
	if !safeSSHHostPattern.MatchString(clean) {
		return "", false
	}
	return clean, true
}

func parseSSHConfigOutput(raw string) (hostname string, port string, ok bool) {
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		key := strings.ToLower(fields[0])
		val := strings.TrimSpace(fields[1])
		if val == "" {
			continue
		}
		switch key {
		case "hostname":
			if hostname == "" {
				hostname = strings.ToLower(val)
			}
		case "port":
			if port == "" {
				port = val
			}
		}
	}
	if hostname == "" {
		return "", "", false
	}
	return hostname, port, true
}

// ResolveSSHHost runs `ssh -G -- <host>` with a bounded timeout to extract effective
// hostname and port settings from the local OpenSSH configuration.
func ResolveSSHHost(ctx context.Context, host string) (hostname string, port string, ok bool) {
	if os.Getenv("ZARAH_NO_SSH_CONFIG") == "1" {
		return "", "", false
	}
	cleanHost, safe := isSafeSSHHost(host)
	if !safe {
		return "", "", false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tctx, cancel := context.WithTimeout(ctx, sshConfigTimeout)
	defer cancel()

	cmd := exec.CommandContext(tctx, "ssh", "-G", "--", cleanHost)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = nil
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return "", "", false
	}
	return parseSSHConfigOutput(stdout.String())
}

// NormalizeRemoteURLWithSSH behaves like NormalizeRemoteURL, additionally rewriting
// SSH remote hosts (SCP-like and ssh://) through resolver when provided.
func NormalizeRemoteURLWithSSH(raw string, resolver SSHHostResolver) (canonical string, slug string, err error) {
	return normalizeRemoteURL(raw, resolver)
}
