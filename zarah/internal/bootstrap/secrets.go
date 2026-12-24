package bootstrap

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxReadBytes int64 = 64 * 1024

var (
	awsKeyPattern       = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	skKeyPattern        = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`)
	slackTokenPattern   = regexp.MustCompile(`\bxox[bpas]-[A-Za-z0-9-]+`)
	googleAPIKeyPattern = regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}`)
	urlCredPattern      = regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`)
)

var secretSubstrings = []string{
	"ghp_",
	"gho_",
	"github_pat_",
	"ghu_",
	"ghs_",
	"ghr_",
	"glpat-",
	"-----BEGIN ",
}

var secretFoldSubstrings = []string{
	"password=",
	"token=",
	"api_key=",
	"secret=",
	"authorization: bearer",
}

// IsSensitiveFile reports whether base name matches a forbidden secret file pattern.
func IsSensitiveFile(name string) bool {
	base := strings.ToLower(filepath.Base(name))
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	if strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".pem") {
		return true
	}
	if strings.HasPrefix(base, "credentials") || strings.HasPrefix(base, "secrets") {
		return true
	}
	return false
}

// ContainsSecret reports whether line matches any forbidden secret prefix or pattern.
func ContainsSecret(line string) bool {
	if awsKeyPattern.MatchString(line) ||
		skKeyPattern.MatchString(line) ||
		slackTokenPattern.MatchString(line) ||
		googleAPIKeyPattern.MatchString(line) ||
		urlCredPattern.MatchString(line) {
		return true
	}
	for _, prefix := range secretSubstrings {
		if strings.Contains(line, prefix) {
			return true
		}
	}
	lower := strings.ToLower(line)
	for _, prefix := range secretFoldSubstrings {
		if strings.Contains(lower, prefix) {
			return true
		}
	}
	return false
}

func readFileBounded(path string, maxBytes int64) ([]byte, bool, error) {
	if IsSensitiveFile(path) {
		return nil, false, nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
	} else if IsSensitiveFile(resolved) {
		return nil, false, nil
	}
	if maxBytes <= 0 {
		maxBytes = maxReadBytes
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("stat %s: %w", path, err)
	}
	if info.IsDir() {
		return nil, false, nil
	}

	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	return data, true, nil
}

func truncateUTF8Word(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	limit := maxBytes
	if limit > 3 {
		limit = maxBytes - 3
	}
	cut := 0
	for i, r := range s {
		next := i + utf8.RuneLen(r)
		if next > limit {
			break
		}
		cut = next
	}
	if cut == 0 {
		return ""
	}
	trimmed := s[:cut]
	if idx := strings.LastIndexAny(trimmed, " \t\n"); idx > 0 {
		trimmed = trimmed[:idx]
	}
	trimmed = strings.TrimRight(trimmed, " ,;:-")
	if maxBytes > 3 {
		return trimmed + "..."
	}
	return trimmed
}
