package atomicfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteAtomic(t *testing.T) {
	t.Run("creates parent dirs and sets explicit modes", func(t *testing.T) {
		cases := []struct {
			name string
			perm os.FileMode
			body string
		}{
			{name: "mode_0644", perm: 0o644, body: "public content\n"},
			{name: "mode_0600", perm: 0o600, body: "secret content\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), "nested", tc.name)
				target := filepath.Join(dir, "data.txt")

				if err := Write(target, []byte(tc.body), tc.perm); err != nil {
					t.Fatalf("Write() unexpected error: %v", err)
				}
				got, err := os.ReadFile(target)
				if err != nil {
					t.Fatalf("ReadFile() unexpected error: %v", err)
				}
				if string(got) != tc.body {
					t.Fatalf("content = %q, want %q", string(got), tc.body)
				}
				info, err := os.Stat(target)
				if err != nil {
					t.Fatalf("Stat() unexpected error: %v", err)
				}
				if info.Mode().Perm() != tc.perm {
					t.Fatalf("perm = %o, want %o", info.Mode().Perm(), tc.perm)
				}
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatalf("ReadDir() unexpected error: %v", err)
				}
				for _, e := range entries {
					if strings.HasPrefix(e.Name(), ".zarah-") {
						t.Fatalf("leftover temp file found: %s", e.Name())
					}
				}
			})
		}
	})

	t.Run("overwrites existing file cleanly", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "state.md")
		if err := Write(target, []byte("first"), 0o644); err != nil {
			t.Fatalf("first Write() error: %v", err)
		}
		if err := Write(target, []byte("second"), 0o600); err != nil {
			t.Fatalf("second Write() error: %v", err)
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("ReadFile() error: %v", err)
		}
		if string(got) != "second" {
			t.Fatalf("content = %q, want %q", string(got), "second")
		}
		info, err := os.Stat(target)
		if err != nil {
			t.Fatalf("Stat() error: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("perm = %o, want %o", info.Mode().Perm(), 0o600)
		}
	})

	t.Run("returns error when destination is directory and cleans temp file", func(t *testing.T) {
		parent := t.TempDir()
		targetDir := filepath.Join(parent, "is-a-dir")
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			t.Fatalf("MkdirAll() error: %v", err)
		}
		if err := Write(targetDir, []byte("nope"), 0o644); err == nil {
			t.Fatal("expected error writing over directory, got nil")
		}
		entries, err := os.ReadDir(parent)
		if err != nil {
			t.Fatalf("ReadDir() error: %v", err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".zarah-") {
				t.Fatalf("leftover temp file found: %s", e.Name())
			}
		}
	})
}

func TestWritePreservingMode(t *testing.T) {
	cases := []struct {
		name        string
		initialPerm os.FileMode // 0 means file does not exist yet
		defaultPerm os.FileMode
		wantPerm    os.FileMode
	}{
		{name: "new_file_uses_default_0644", initialPerm: 0, defaultPerm: 0o644, wantPerm: 0o644},
		{name: "existing_0600_preserved", initialPerm: 0o600, defaultPerm: 0o644, wantPerm: 0o600},
		{name: "existing_0640_preserved", initialPerm: 0o640, defaultPerm: 0o644, wantPerm: 0o640},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "cfg.json")
			if tc.initialPerm != 0 {
				if err := Write(target, []byte("old"), tc.initialPerm); err != nil {
					t.Fatalf("setup Write() error: %v", err)
				}
			}
			if err := WritePreservingMode(target, []byte("new"), tc.defaultPerm); err != nil {
				t.Fatalf("WritePreservingMode() error: %v", err)
			}
			info, err := os.Stat(target)
			if err != nil {
				t.Fatalf("Stat() error: %v", err)
			}
			if info.Mode().Perm() != tc.wantPerm {
				t.Fatalf("perm = %o, want %o", info.Mode().Perm(), tc.wantPerm)
			}
			got, err := os.ReadFile(target)
			if err != nil {
				t.Fatalf("ReadFile() error: %v", err)
			}
			if string(got) != "new" {
				t.Fatalf("content = %q, want %q", string(got), "new")
			}
		})
	}
}

func TestSyncDir(t *testing.T) {
	t.Run("existing_dir_succeeds", func(t *testing.T) {
		if err := SyncDir(t.TempDir()); err != nil {
			t.Fatalf("SyncDir() unexpected error: %v", err)
		}
	})

	t.Run("missing_dir_returns_error", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		if err := SyncDir(missing); err == nil {
			t.Fatal("expected error for missing directory, got nil")
		}
	})
}
