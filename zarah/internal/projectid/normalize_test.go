package projectid

import (
	"strings"
	"testing"
)

func TestNormalizeRemoteURLEquivalence(t *testing.T) {
	const wantCanonical = "github.com/carlosrabelo/zarah"
	const wantSlug = "zarah"
	wantHash := shortHash(wantCanonical)

	inputs := []string{
		"git@github.com:carlosrabelo/zarah.git",
		"git@GitHub.COM:CarlosRabelo/Zarah.git",
		"ssh://git@github.com:22/carlosrabelo/zarah.git",
		"ssh://git@github.com/carlosrabelo/zarah",
		"https://github.com/carlosrabelo/zarah.git",
		"https://user:token@github.com:443/carlosrabelo//zarah/",
		"http://github.com:80/carlosrabelo/zarah.git/",
		"git://github.com:9418/carlosrabelo/zarah.git",
	}

	for _, raw := range inputs {
		t.Run(raw, func(t *testing.T) {
			canonical, slug, err := NormalizeRemoteURL(raw)
			if err != nil {
				t.Fatalf("NormalizeRemoteURL(%q) error = %v", raw, err)
			}
			if canonical != wantCanonical {
				t.Fatalf("canonical = %q, want %q", canonical, wantCanonical)
			}
			if slug != wantSlug {
				t.Fatalf("slug = %q, want %q", slug, wantSlug)
			}
			if got := shortHash(canonical); got != wantHash {
				t.Fatalf("hash = %q, want %q", got, wantHash)
			}
		})
	}

	t.Run("preserves non-default port", func(t *testing.T) {
		canonical, slug, err := NormalizeRemoteURL("ssh://git@git.example.com:2222/Team/App.git")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if canonical != "git.example.com:2222/team/app" || slug != "app" {
			t.Fatalf("got canonical=%q slug=%q", canonical, slug)
		}
	})
}

func TestNormalizeRemoteURLRejectsLocalAndEmpty(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", "empty remote url"},
		{"whitespace", "   ", "empty remote url"},
		{"file scheme", "file:///tmp/repo.git", "unsupported local remote url: file:///tmp/repo.git"},
		{"abs path", "/home/dev/repo", "unsupported local remote url: /home/dev/repo"},
		{"rel dot path", "./repo", "unsupported local remote url: ./repo"},
		{"rel parent path", "../repo", "unsupported local remote url: ../repo"},
		{"bare name", "localrepo", "unsupported local remote url: localrepo"},
		{"empty repo path", "https://github.com/", "remote url has empty repository path: https://github.com/"},
		{"only dot git", "https://github.com/.git", "remote url has empty repository path: https://github.com/.git"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := NormalizeRemoteURL(tc.raw)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("NormalizeRemoteURL(%q) err = %v, want %q", tc.raw, err, tc.want)
			}
		})
	}
}

func TestIsValidRepoIDAcceptsGlobal(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{GlobalRepoID, true},
		{"zarah-3a9f12c04e8b", true},
		{"a-0123456789ab", true},
		{"_other", false},
		{"../escape", false},
		{"zarah-3a9f12c04e8", false},
		{"zarah-3A9F12C04E8B", false},
		{"-0123456789ab", false},
		{"", false},
	}

	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			if got := IsValidRepoID(tc.id); got != tc.want {
				t.Fatalf("IsValidRepoID(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}

func TestSanitizeSlug(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"My_Project.API", "my-project-api"},
		{"---", "repo"},
		{"", "repo"},
		{strings.Repeat("a", 40), strings.Repeat("a", 32)},
	}

	for _, tc := range tests {
		t.Run(tc.raw, func(t *testing.T) {
			if got := SanitizeSlug(tc.raw); got != tc.want {
				t.Fatalf("SanitizeSlug(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}
