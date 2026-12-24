package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

func TestStateAndAppendCommands(t *testing.T) {
	dataDir := t.TempDir()
	repoID := "demo-000000000001"

	// Uninitialized state returns empty output and exit 0.
	var out, errBuf bytes.Buffer
	rc := Run([]string{"--data-dir", dataDir, "state", "--repo-id", repoID}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || out.Len() != 0 {
		t.Fatalf("empty state: code=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "state", "--repo-id", repoID, "--json"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("empty state --json failed: code=%d err=%q", rc, errBuf.String())
	}
	var st stateJSONOutput
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal empty state json: %v", err)
	}
	if st.Exists || st.RepoID != repoID {
		t.Fatalf("unexpected empty state json: %+v", st)
	}

	// First append writes event and state.md.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "DECISION", "--tag", "arch", "--tag", "go", "Use Go static binary"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("append failed: code=%d err=%q", rc, errBuf.String())
	}
	firstLine := strings.TrimSpace(out.String())
	if !strings.HasPrefix(firstLine, "appended ") || !strings.Contains(firstLine, "rev=1") {
		t.Fatalf("unexpected append output: %q", firstLine)
	}
	firstID := strings.Fields(firstLine)[1]

	// Read raw state.md.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "state", "--repo-id", repoID}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("state failed: code=%d err=%q", rc, errBuf.String())
	}
	rawState := out.String()
	for _, want := range []string{"repo_id: " + repoID, "## Active Decisions", "Use Go static binary", "[tags:arch,go]"} {
		if !strings.Contains(rawState, want) {
			t.Fatalf("state output missing %q:\n%s", want, rawState)
		}
	}

	// Read JSON state.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "state", "--repo-id", repoID, "--json"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("state --json failed: code=%d err=%q", rc, errBuf.String())
	}
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal state json: %v", err)
	}
	if !st.Exists || st.Revision != 1 || st.StateMarkdown != rawState {
		t.Fatalf("unexpected state json: %+v", st)
	}

	// Repeat append reports deduplicated.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "DECISION", "--tag", "arch", "Use Go static binary"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("dedup append failed: code=%d err=%q", rc, errBuf.String())
	}
	if !strings.HasPrefix(strings.TrimSpace(out.String()), "deduplicated -> "+firstID) {
		t.Fatalf("expected deduplicated -> %s, got %q", firstID, out.String())
	}

	// Force append bypasses deduplication.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "DECISION", "--force", "Use Go static binary"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 || !strings.HasPrefix(strings.TrimSpace(out.String()), "appended ") {
		t.Fatalf("force append failed: code=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}

	// Append via stdin with --json and --supersedes.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "DECISION", "--supersedes", firstID, "--json", "-"}, strings.NewReader("Use Go static binary with CGO disabled\n"), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("stdin append failed: code=%d err=%q", rc, errBuf.String())
	}
	var res memory.AppendResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal append json: %v\n%s", err, out.String())
	}
	if res.Deduplicated || res.Event.Content != "Use Go static binary with CGO disabled" {
		t.Fatalf("unexpected stdin append result: %+v", res)
	}

	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "state", "--repo-id", repoID}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("state after supersedes failed: code=%d err=%q", rc, errBuf.String())
	}
	if strings.Contains(out.String(), "(id:"+firstID+")") {
		t.Fatalf("superseded item %s still present in state.md:\n%s", firstID, out.String())
	}

	// --global scope uses _global and token_budget 500.
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "append", "--global", "--type", "DECISION", "Prefer concise Portuguese summaries"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("global append failed: code=%d err=%q", rc, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	rc = Run([]string{"--data-dir", dataDir, "state", "--global"}, strings.NewReader(""), &out, &errBuf, "dev")
	if rc != 0 {
		t.Fatalf("global state failed: code=%d err=%q", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "repo_id: "+projectid.GlobalRepoID) || !strings.Contains(out.String(), "token_budget: 500") {
		t.Fatalf("unexpected global state:\n%s", out.String())
	}
}

func TestStateAndAppendValidationErrors(t *testing.T) {
	dataDir := t.TempDir()
	cases := []struct {
		name  string
		args  []string
		stdin string
	}{
		{name: "missing type", args: []string{"--data-dir", dataDir, "append", "--repo-id", "demo-000000000001", "hello"}},
		{name: "invalid type", args: []string{"--data-dir", dataDir, "append", "--repo-id", "demo-000000000001", "--type", "NOTE", "hello"}},
		{name: "missing content", args: []string{"--data-dir", dataDir, "append", "--repo-id", "demo-000000000001", "--type", "DECISION"}},
		{name: "empty stdin", args: []string{"--data-dir", dataDir, "append", "--repo-id", "demo-000000000001", "--type", "DECISION", "-"}, stdin: "   \n"},
		{name: "invalid tag", args: []string{"--data-dir", dataDir, "append", "--repo-id", "demo-000000000001", "--type", "DECISION", "--tag", "-bad", "hello"}},
		{name: "invalid repo id", args: []string{"--data-dir", dataDir, "append", "--repo-id", "../bad", "--type", "DECISION", "hello"}},
		{name: "state invalid repo id", args: []string{"--data-dir", dataDir, "state", "--repo-id", "../bad"}},
		{name: "combine global and repo id", args: []string{"--data-dir", dataDir, "state", "--global", "--repo-id", "demo-000000000001"}},
		{name: "append combine global and repo id", args: []string{"--data-dir", dataDir, "append", "--global", "--repo-id", "demo-000000000001", "--type", "DECISION", "hello"}},
		{name: "oversized stdin", args: []string{"--data-dir", dataDir, "append", "--repo-id", "demo-000000000001", "--type", "DECISION", "-"}, stdin: strings.Repeat("a", memory.MaxEventContentBytes+1)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			rc := Run(tc.args, strings.NewReader(tc.stdin), &out, &errBuf, "dev")
			if rc != 2 {
				t.Fatalf("code = %d, want 2 (out=%q err=%q)", rc, out.String(), errBuf.String())
			}
			if tc.name == "oversized stdin" && !strings.Contains(errBuf.String(), "exceeds maximum length") {
				t.Fatalf("expected size limit message, got %q", errBuf.String())
			}
		})
	}
}
