package projectid

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// GlobalRepoID is the reserved cross-project developer profile scope identifier.
const GlobalRepoID = "_global"

var repoIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}-[0-9a-f]{12}$`)

var defaultPorts = map[string]string{
	"ssh":   "22",
	"https": "443",
	"http":  "80",
	"git":   "9418",
}

// IsValidRepoID reports whether id is GlobalRepoID or matches <slug>-<12-hex>.
func IsValidRepoID(id string) bool {
	return id == GlobalRepoID || repoIDPattern.MatchString(id)
}

// SanitizeSlug normalizes raw text into a lowercase [a-z0-9-] slug of at most 32 bytes.
func SanitizeSlug(raw string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 32 {
		out = strings.TrimRight(out[:32], "-")
	}
	if out == "" {
		return "repo"
	}
	return out
}

func shortHash(canonical string) string {
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])[:12]
}

func formatRepoID(slug, hash string) string {
	return slug + "-" + hash
}

func toSCPLikeSSH(raw string) (string, bool) {
	if strings.Contains(raw, "://") {
		return raw, false
	}
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return raw, false
	}
	slash := strings.IndexByte(raw, '/')
	if slash >= 0 && slash < colon {
		return raw, false
	}
	left := raw[:colon]
	right := raw[colon+1:]
	if left == "" || right == "" {
		return raw, false
	}
	return "ssh://" + left + "/" + right, true
}

func collapseSlashes(p string) string {
	var b strings.Builder
	prevSlash := false
	for i := 0; i < len(p); i++ {
		if p[i] == '/' {
			if prevSlash {
				continue
			}
			prevSlash = true
		} else {
			prevSlash = false
		}
		b.WriteByte(p[i])
	}
	return b.String()
}

// NormalizeRemoteURL converts supported Git remote URLs (SCP SSH, ssh://, https://, http://, git://)
// into a canonical "<host>/<path>" string and a sanitized repository slug.
func NormalizeRemoteURL(raw string) (string, string, error) {
	return normalizeRemoteURL(raw, nil)
}

func normalizeRemoteURL(raw string, resolver SSHHostResolver) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", fmt.Errorf("empty remote url")
	}

	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "file://") ||
		strings.HasPrefix(trimmed, "/") ||
		strings.HasPrefix(trimmed, "./") ||
		strings.HasPrefix(trimmed, "../") ||
		strings.HasPrefix(trimmed, "~") {
		return "", "", fmt.Errorf("unsupported local remote url: %s", trimmed)
	}

	candidate, converted := toSCPLikeSSH(trimmed)
	if !converted && !strings.Contains(candidate, "://") {
		return "", "", fmt.Errorf("unsupported local remote url: %s", trimmed)
	}

	u, err := url.Parse(candidate)
	if err != nil {
		return "", "", fmt.Errorf("parse remote url %s: %w", trimmed, err)
	}

	scheme := strings.ToLower(u.Scheme)
	defPort, ok := defaultPorts[scheme]
	if !ok {
		return "", "", fmt.Errorf("unsupported local remote url: %s", trimmed)
	}

	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", "", fmt.Errorf("unsupported local remote url: %s", trimmed)
	}
	port := u.Port()
	if resolver != nil && (converted || scheme == "ssh") {
		if resolvedHost, resolvedPort, ok := resolver(context.Background(), host); ok {
			if rh := strings.ToLower(strings.TrimSpace(resolvedHost)); rh != "" {
				host = rh
			}
			rp := strings.TrimSpace(resolvedPort)
			if port == "" && rp != "" && rp != defPort {
				port = rp
			}
		}
	}
	hostPart := host
	if port != "" && port != defPort {
		hostPart = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		hostPart = "[" + host + "]"
	}

	cleanPath := strings.ToLower(collapseSlashes(u.Path))
	cleanPath = strings.Trim(cleanPath, "/")
	cleanPath = strings.TrimSuffix(cleanPath, ".git")
	cleanPath = strings.Trim(cleanPath, "/")
	if cleanPath == "" {
		return "", "", fmt.Errorf("remote url has empty repository path: %s", trimmed)
	}

	canonical := hostPart + "/" + cleanPath
	slug := SanitizeSlug(path.Base(cleanPath))
	return canonical, slug, nil
}
