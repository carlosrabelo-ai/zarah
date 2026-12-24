package server

import (
	"fmt"
	"testing"
)

func TestValidateListenAddr(t *testing.T) {
	valid := []string{
		"127.0.0.1:7842",
		"10.8.0.1:7842",
		"192.168.1.10:7842",
		"[::1]:7842",
		"0.0.0.0:7842",
		":7842",
		"zarah.internal:7842",
	}
	for _, addr := range valid {
		if got, err := ValidateListenAddr(addr); err != nil || got != addr {
			t.Errorf("ValidateListenAddr(%q) = (%q, %v), want valid", addr, got, err)
		}
	}

	invalid := []string{
		"",
		"bad-addr",
		"127.0.0.1",
		"127.0.0.1:0",
		"127.0.0.1:70000",
		"127.0.0.1:abc",
		"bad host:7842",
		"host..invalid:7842",
	}
	for _, addr := range invalid {
		_, err := ValidateListenAddr(addr)
		want := fmt.Sprintf("zarah serve: invalid listen address %q", addr)
		if err == nil || err.Error() != want {
			t.Errorf("ValidateListenAddr(%q) err = %v, want %q", addr, err, want)
		}
	}
}
