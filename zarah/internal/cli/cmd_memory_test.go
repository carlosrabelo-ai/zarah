package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/spool"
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

func TestForgetCommandAndAppendExpires(t *testing.T) {
	dataDir := t.TempDir()
	const repoID = "demo-000000000001"

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"forget", "--help"}, nil, &out, &errBuf, "dev"); rc != exitOK || !strings.Contains(out.String(), "Usage: zarah forget") {
		t.Fatalf("forget help rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "forget", "bad-uuid"}, nil, &out, &errBuf, "dev"); rc != exitUsage {
		t.Fatalf("bad uuid rc=%d, want 2 (err=%q)", rc, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "DECISION", "--expires", "bogus", "Temp note"}, nil, &out, &errBuf, "dev"); rc != exitUsage {
		t.Fatalf("invalid --expires rc=%d, want 2 (err=%q)", rc, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "append", "--repo-id", repoID, "--type", "DECISION", "--expires", "7d", "--json", "Temporary workaround note"}, nil, &out, &errBuf, "dev"); rc != exitOK {
		t.Fatalf("append --expires rc=%d err=%q", rc, errBuf.String())
	}
	var appRes memory.AppendResult
	if err := json.Unmarshal(out.Bytes(), &appRes); err != nil {
		t.Fatalf("unmarshal append: %v\n%s", err, out.String())
	}
	if appRes.Event.ExpiresAt == "" {
		t.Fatalf("expected expires_at set on appended event: %+v", appRes.Event)
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "state", "--repo-id", repoID}, nil, &out, &errBuf, "dev"); rc != exitOK {
		t.Fatalf("state rc=%d err=%q", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "[expires:"+appRes.Event.ExpiresAt+"]") {
		t.Fatalf("state.md missing [expires:...]:\n%s", out.String())
	}

	// Enable sync to verify RETRACT enqueues into spool.
	t.Setenv("ZARAH_SYNC_ENABLED", "true")
	out.Reset()
	errBuf.Reset()
	targetID := appRes.Event.ID.String()
	if rc := Run([]string{"--data-dir", dataDir, "forget", targetID, "--repo-id", repoID, "--reason", "obsolete", "--json"}, nil, &out, &errBuf, "dev"); rc != exitOK {
		t.Fatalf("forget rc=%d err=%q", rc, errBuf.String())
	}
	var retRes memory.AppendResult
	if err := json.Unmarshal(out.Bytes(), &retRes); err != nil {
		t.Fatalf("unmarshal forget: %v\n%s", err, out.String())
	}
	if retRes.Event.Type != memory.EventRetract || retRes.Event.Supersedes != targetID || retRes.Event.Content != "obsolete" {
		t.Fatalf("unexpected retract result: %+v", retRes.Event)
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--data-dir", dataDir, "state", "--repo-id", repoID}, nil, &out, &errBuf, "dev"); rc != exitOK {
		t.Fatalf("state after forget rc=%d err=%q", rc, errBuf.String())
	}
	if strings.Contains(out.String(), "Temporary workaround note") {
		t.Fatalf("retracted item still present in state.md:\n%s", out.String())
	}

	st, err := spool.NewQueue(dataDir).Status()
	if err != nil || st.Pending != 1 {
		t.Fatalf("expected 1 pending RETRACT spool event, got %+v err=%v", st, err)
	}
}
