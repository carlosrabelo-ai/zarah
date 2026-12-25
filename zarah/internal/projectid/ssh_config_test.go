package projectid

import (
	"context"
	"testing"
)

func TestParseSSHConfigOutput(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantHost string
		wantPort string
		wantOK   bool
	}{
		{
			name: "extracts lowercase hostname and port with first directive winning",
			raw: `
user git
HostName GitHub.COM
hostname ignored.example.com
port 22
PORT 2222
identityfile ~/.ssh/id_ed25519
`,
			wantHost: "github.com",
			wantPort: "22",
			wantOK:   true,
		},
		{
			name:     "hostname only without port",
			raw:      "hostname gitlab.internal\n",
			wantHost: "gitlab.internal",
			wantPort: "",
			wantOK:   true,
		},
		{
			name:     "ignores empty and single-token lines",
			raw:      "\n   \nmalformed\n",
			wantHost: "",
			wantPort: "",
			wantOK:   false,
		},
		{
			name:     "no hostname returns ok false",
			raw:      "user git\nport 2222\n",
			wantHost: "",
			wantPort: "",
			wantOK:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotHost, gotPort, gotOK := parseSSHConfigOutput(tc.raw)
			if gotHost != tc.wantHost || gotPort != tc.wantPort || gotOK != tc.wantOK {
				t.Fatalf("parseSSHConfigOutput() = (%q, %q, %v), want (%q, %q, %v)",
					gotHost, gotPort, gotOK, tc.wantHost, tc.wantPort, tc.wantOK)
			}
		})
	}
}

func TestResolveSSHHostRejectsUnsafeHost(t *testing.T) {
	t.Run("rejects unsafe host strings", func(t *testing.T) {
		t.Setenv("ZARAH_NO_SSH_CONFIG", "")
		unsafe := []string{
			"",
			"   ",
			"-oProxyCommand=id",
			"--bad",
			"bad host",
			"host;rm",
			"host/path",
			"user@host",
		}
		for _, host := range unsafe {
			t.Run(host, func(t *testing.T) {
				if h, p, ok := ResolveSSHHost(context.Background(), host); ok || h != "" || p != "" {
					t.Fatalf("ResolveSSHHost(%q) = (%q, %q, %v), want empty false", host, h, p, ok)
				}
			})
		}
	})

	t.Run("respects ZARAH_NO_SSH_CONFIG=1", func(t *testing.T) {
		t.Setenv("ZARAH_NO_SSH_CONFIG", "1")
		if h, p, ok := ResolveSSHHost(context.Background(), "github-ai.com"); ok || h != "" || p != "" {
			t.Fatalf("expected disabled SSH config resolution, got (%q, %q, %v)", h, p, ok)
		}
	})
}

func TestNormalizeRemoteURLWithSSHEquivalence(t *testing.T) {
	aliasResolver := func(_ context.Context, host string) (string, string, bool) {
		if host == "github-ai.com" {
			return "GitHub.COM", "22", true
		}
		if host == "corp-alias" {
			return "git.corp.local", "2222", true
		}
		if host == "ipv6-alias" {
			return "::1", "22", true
		}
		return "", "", false
	}

	const wantCanonical = "github.com/org/repo"
	wantSlug := "repo"
	wantHash := shortHash(wantCanonical)

	for _, raw := range []string{
		"git@github-ai.com:Org/Repo.git",
		"ssh://git@github-ai.com/Org/Repo.git",
		"git@github.com:Org/Repo.git",
		"https://github.com/Org/Repo.git",
	} {
		t.Run(raw, func(t *testing.T) {
			canonical, slug, err := NormalizeRemoteURLWithSSH(raw, aliasResolver)
			if err != nil {
				t.Fatalf("NormalizeRemoteURLWithSSH(%q) error = %v", raw, err)
			}
			if canonical != wantCanonical || slug != wantSlug || shortHash(canonical) != wantHash {
				t.Fatalf("got canonical=%q slug=%q hash=%q, want %q %q %q",
					canonical, slug, shortHash(canonical), wantCanonical, wantSlug, wantHash)
			}
		})
	}

	t.Run("preserves non-default resolved port when url omits port", func(t *testing.T) {
		canonical, slug, err := NormalizeRemoteURLWithSSH("git@corp-alias:Team/App.git", aliasResolver)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if canonical != "git.corp.local:2222/team/app" || slug != "app" {
			t.Fatalf("got canonical=%q slug=%q", canonical, slug)
		}
	})

	t.Run("explicit url port takes precedence over resolved port", func(t *testing.T) {
		canonical, _, err := NormalizeRemoteURLWithSSH("ssh://git@corp-alias:2200/Team/App.git", aliasResolver)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if canonical != "git.corp.local:2200/team/app" {
			t.Fatalf("got canonical=%q, want git.corp.local:2200/team/app", canonical)
		}
	})

	t.Run("brackets resolved ipv6 hostname", func(t *testing.T) {
		canonical, _, err := NormalizeRemoteURLWithSSH("git@ipv6-alias:Org/Repo.git", aliasResolver)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if canonical != "[::1]/org/repo" {
			t.Fatalf("got canonical=%q, want [::1]/org/repo", canonical)
		}
	})

	t.Run("non-ssh schemes never invoke resolver", func(t *testing.T) {
		called := false
		failIfCalled := func(context.Context, string) (string, string, bool) {
			called = true
			return "wrong.example", "2222", true
		}
		for _, raw := range []string{
			"https://github-ai.com/Org/Repo.git",
			"http://github-ai.com/Org/Repo.git",
			"git://github-ai.com/Org/Repo.git",
		} {
			if _, _, err := NormalizeRemoteURLWithSSH(raw, failIfCalled); err != nil {
				t.Fatalf("NormalizeRemoteURLWithSSH(%q) error = %v", raw, err)
			}
			if called {
				t.Fatalf("resolver must not be called for %q", raw)
			}
		}
	})

	t.Run("falls back to original host when resolver returns ok=false", func(t *testing.T) {
		canonical, _, err := NormalizeRemoteURLWithSSH("git@unknown-alias:Org/Repo.git", aliasResolver)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if canonical != "unknown-alias/org/repo" {
			t.Fatalf("got canonical=%q, want unknown-alias/org/repo", canonical)
		}
	})
}
