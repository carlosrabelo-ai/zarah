package server

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
)

var dnsLabelPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

// ValidateListenAddr validates a host:port listen address accepting empty host,
// wildcard, loopback/VPN/LAN IPv4/IPv6 addresses, or valid DNS hostnames.
func ValidateListenAddr(listen string) (string, error) {
	trimmed := strings.TrimSpace(listen)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
		return "", fmt.Errorf("zarah serve: invalid listen address %q", listen)
	}
	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", fmt.Errorf("zarah serve: invalid listen address %q", listen)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("zarah serve: invalid listen address %q", listen)
	}
	if host != "" {
		if ip := net.ParseIP(host); ip == nil {
			if !isValidHostname(host) {
				return "", fmt.Errorf("zarah serve: invalid listen address %q", listen)
			}
		}
	}
	return trimmed, nil
}

func isValidHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	trimmed := strings.TrimSuffix(host, ".")
	if trimmed == "" {
		return false
	}
	for _, label := range strings.Split(trimmed, ".") {
		if !dnsLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}
