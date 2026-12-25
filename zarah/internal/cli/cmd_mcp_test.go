package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/mcp"
)

func TestMCPCommandPipeSmoke(t *testing.T) {
	dataDir := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "sample-repo")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_append","arguments":{"type":"DECISION","content":"Use pure Go MCP stdio server"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"stdio"}}}`,
	}, "\n") + "\n"

	var stdout, stderr bytes.Buffer
	rc := Run([]string{"mcp", "--data-dir", dataDir, "--project", projDir}, strings.NewReader(input), &stdout, &stderr, "0.1.0-test")
	if rc != 0 {
		t.Fatalf("zarah mcp exited %d, want 0 (stderr=%q)", rc, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected empty stderr, got %q", stderr.String())
	}

	rawLines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(rawLines) != 5 {
		t.Fatalf("expected 5 JSON-RPC responses, got %d:\n%s", len(rawLines), stdout.String())
	}

	for i, line := range rawLines {
		var resp mcp.Response
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("response[%d] invalid JSON: %q (%v)", i, line, err)
		}
		if resp.JSONRPC != "2.0" || resp.Error != nil {
			t.Fatalf("response[%d] unexpected error: %+v", i, resp)
		}
	}

	if !strings.Contains(rawLines[3], "Use pure Go MCP stdio server") {
		t.Fatalf("expected memory_get_state response to include appended event, got %s", rawLines[3])
	}
	if !strings.Contains(rawLines[4], `"total\":1`) || !strings.Contains(rawLines[4], "[stdio]") {
		t.Fatalf("expected memory_search response to reuse shared index and find appended event, got %s", rawLines[4])
	}
}

func TestMCPCommandRepoIDFlag(t *testing.T) {
	dataDir := t.TempDir()
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_append","arguments":{"type":"DECISION","content":"Scoped by --repo-id"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`,
	}, "\n") + "\n"

	var stdout, stderr bytes.Buffer
	rc := Run([]string{"mcp", "--data-dir", dataDir, "--repo-id", "demo-000000000042"}, strings.NewReader(input), &stdout, &stderr, "0.1.0-test")
	if rc != 0 {
		t.Fatalf("zarah mcp --repo-id exited %d, want 0 (stderr=%q)", rc, stderr.String())
	}
	if !strings.Contains(stdout.String(), "demo-000000000042") || !strings.Contains(stdout.String(), "Scoped by --repo-id") {
		t.Fatalf("unexpected stdout: %s", stdout.String())
	}
}

func TestMCPCommandValidation(t *testing.T) {
	missingCfg := filepath.Join(t.TempDir(), "missing.yaml")
	cases := []struct {
		name string
		args []string
	}{
		{name: "unknown flag", args: []string{"mcp", "--unknown"}},
		{name: "extra arg", args: []string{"mcp", "extra"}},
		{name: "missing explicit config", args: []string{"--config", missingCfg, "mcp"}},
		{name: "project and repo-id combined", args: []string{"mcp", "--project", t.TempDir(), "--repo-id", "demo-000000000001"}},
		{name: "invalid repo-id", args: []string{"mcp", "--repo-id", "BAD_ID"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			if rc := Run(tc.args, strings.NewReader(""), &out, &errBuf, "dev"); rc != 2 {
				t.Fatalf("code=%d, want 2 (out=%q err=%q)", rc, out.String(), errBuf.String())
			}
		})
	}
}
