package bootstrap

import (
	"bytes"
	"os"
	"os/exec"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

const maxGitLogBytes = 768

func runGitReadOnly(rootDir string, args ...string) (string, error) {
	cmdArgs := append([]string{"-C", rootDir}, args...)
	cmd := exec.Command("git", cmdArgs...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func extractGitLog(rootDir string, maxCommits int) ([]SeedEvent, error) {
	if maxCommits <= 0 {
		return nil, nil
	}

	logOut, err := runGitReadOnly(
		rootDir,
		"log",
		"-n", intToString(maxCommits),
		"--no-merges",
		"--pretty=format:%h%x09%cs%x09%s",
	)
	if err != nil || logOut == "" {
		return nil, nil
	}

	var entries []string
	for _, line := range strings.Split(logOut, "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		hash := strings.TrimSpace(parts[0])
		date := strings.TrimSpace(parts[1])
		subject := strings.TrimSpace(parts[2])
		if hash == "" || subject == "" || ContainsSecret(subject) {
			continue
		}
		entries = append(entries, hash+" ("+date+"): "+subject)
	}
	if len(entries) == 0 {
		return nil, nil
	}

	prefix := "Recent git history: "
	if tag, tagErr := runGitReadOnly(rootDir, "describe", "--tags", "--abbrev=0"); tagErr == nil && tag != "" && !ContainsSecret(tag) {
		prefix = "Latest tag " + tag + "; recent git history: "
	}

	content := truncateUTF8Word(prefix+strings.Join(entries, "; "), maxGitLogBytes)
	if content == "" {
		return nil, nil
	}
	return []SeedEvent{{
		Type:    memory.EventDecision,
		Content: content,
		Tags:    []string{"bootstrap", "git"},
		Source:  "git-log",
	}}, nil
}

func intToString(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
