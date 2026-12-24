package main

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBinaryVersionAndHelp(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "zarah")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	t.Run("version", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(bin, "version")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("version failed: %v (stderr=%q)", err, stderr.String())
		}
		if stdout.String() != "zarah dev\n" {
			t.Fatalf("stdout = %q, want %q", stdout.String(), "zarah dev\n")
		}
	})

	t.Run("help", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(bin, "--help")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("help failed: %v (stderr=%q)", err, stderr.String())
		}
		if !strings.Contains(stdout.String(), "Usage:") {
			t.Fatalf("stdout missing Usage: %q", stdout.String())
		}
	})

	t.Run("unknown command exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(bin, "nonexistent")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("err = %v, want exit code 2", err)
		}
		wantErr := "zarah: unknown command \"nonexistent\"\n"
		if stderr.String() != wantErr {
			t.Fatalf("stderr = %q, want %q", stderr.String(), wantErr)
		}
	})
}
