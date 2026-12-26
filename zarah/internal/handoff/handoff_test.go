package handoff

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/carlosrabelo/zarah/zarah/internal/hooks"
	"github.com/carlosrabelo/zarah/zarah/internal/mcp"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

func TestHandoffRoundTripAnd400TokenCeiling(t *testing.T) {
	base := HandoffDoc{
		SchemaVersion:   SchemaVersion,
		RepoID:          "zarah-3a9f12c04e8b",
		FromAgent:       "claude-code",
		CreatedAt:       "2026-12-24T10:15:00Z",
		ExpiresAt:       "2026-12-27T10:15:00Z",
		Branch:          "feat/auth-refresh",
		DirtyFilesCount: 2,
		Consumed:        false,
		Summary:         "Refactoring session cookie signing to HMAC-SHA256.",
		ModifiedFiles:   []string{"zarah/internal/server/auth.go", "zarah/internal/server/auth_test.go"},
		NextStep:        "Fix the failing expiry test in TestCookieExpiry.",
	}
	raw, err := Render(base)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if len(raw) > MaxBytes {
		t.Fatalf("rendered %d bytes > %d", len(raw), MaxBytes)
	}
	got, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.RepoID != base.RepoID || got.FromAgent != base.FromAgent || got.Summary != base.Summary || got.NextStep != base.NextStep || len(got.ModifiedFiles) != 2 {
		t.Fatalf("round-trip mismatch:\ngot=%+v\nwant=%+v", got, base)
	}

	// Force truncation: long files list + long summary + long next step.
	big := base
	big.ModifiedFiles = nil
	for i := 0; i < 15; i++ {
		big.ModifiedFiles = append(big.ModifiedFiles, "very/deeply/nested/directory/structure/for/testing/truncation/file_number_long_name.go")
	}
	big.Summary = strings.Repeat("summary ", 120)
	big.NextStep = strings.Repeat("nextstep ", 120)

	truncatedRaw, err := Render(big)
	if err != nil {
		t.Fatalf("Render oversized: %v", err)
	}
	if len(truncatedRaw) > MaxBytes {
		t.Fatalf("truncated length %d exceeds MaxBytes %d", len(truncatedRaw), MaxBytes)
	}
	truncDoc, err := Parse(truncatedRaw)
	if err != nil {
		t.Fatalf("Parse truncated: %v", err)
	}
	if len(truncDoc.ModifiedFiles) != 0 {
		t.Fatalf("expected ModifiedFiles dropped first, got %d", len(truncDoc.ModifiedFiles))
	}
	if !strings.HasSuffix(truncDoc.Summary, "...") && len(truncDoc.Summary) > 0 {
		t.Fatalf("expected Summary truncated with ellipsis, got %q", truncDoc.Summary)
	}
}

func TestConsumeOnceAndTTLExpiry(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	repoID := "demo-000000000001"
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

	if _, err := Capture(store, CaptureOptions{
		DataDir:   dataDir,
		RepoID:    repoID,
		FromAgent: "claude-code",
		Summary:   "Working on handoff",
		NextStep:  "Run tests",
		TTLHours:  2,
		Now:       now,
	}); err != nil {
		t.Fatalf("Capture: %v", err)
	}

	first, ok, err := Consume(store, repoID, now.Add(time.Hour))
	if err != nil || !ok {
		t.Fatalf("first Consume: ok=%v err=%v", ok, err)
	}
	if !first.Consumed || first.FromAgent != "claude-code" {
		t.Fatalf("unexpected consumed doc: %+v", first)
	}

	if _, ok, err := Consume(store, repoID, now.Add(time.Hour)); err != nil || ok {
		t.Fatalf("second Consume must return false: ok=%v err=%v", ok, err)
	}

	// Capture again and check expiry.
	if _, err := Capture(store, CaptureOptions{
		DataDir:   dataDir,
		RepoID:    repoID,
		FromAgent: "codex",
		Summary:   "Expiring work",
		NextStep:  "Verify",
		TTLHours:  1,
		Now:       now,
	}); err != nil {
		t.Fatalf("second Capture: %v", err)
	}
	if _, ok, err := Consume(store, repoID, now.Add(2*time.Hour)); err != nil || ok {
		t.Fatalf("expired Consume must return false: ok=%v err=%v", ok, err)
	}
}

func TestCaptureReadsOnlyPathsNeverDiffs(t *testing.T) {
	repoDir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmdArgs := append([]string{"-C", repoDir}, args...)
		cmd := exec.Command("git", cmdArgs...)
		cmd.Env = append(os.Environ(),
			"GIT_TERMINAL_PROMPT=0",
			"GIT_AUTHOR_NAME=Tester",
			"GIT_AUTHOR_EMAIL=tester@example.com",
			"GIT_COMMITTER_NAME=Tester",
			"GIT_COMMITTER_EMAIL=tester@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("checkout", "-b", "feat/handoff-test")
	target := filepath.Join(repoDir, "auth.go")
	if err := os.WriteFile(target, []byte("package auth\n"), 0o644); err != nil {
		t.Fatalf("write auth.go: %v", err)
	}
	runGit("add", "auth.go")
	runGit("commit", "-m", "init")
	// Modify file with secret content that must NEVER appear in handoff.md.
	if err := os.WriteFile(target, []byte("package auth\nconst apiKey = \"sk-super-secret-value-never-leak\"\n"), 0o644); err != nil {
		t.Fatalf("modify auth.go: %v", err)
	}

	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	doc, err := Capture(store, CaptureOptions{
		DataDir:   dataDir,
		RepoID:    "demo-000000000001",
		RootDir:   repoDir,
		FromAgent: "claude-code",
		Summary:   "Editing auth module",
		NextStep:  "Run unit tests",
		Now:       time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if doc.Branch != "feat/handoff-test" || doc.DirtyFilesCount != 1 || len(doc.ModifiedFiles) != 1 || doc.ModifiedFiles[0] != "auth.go" {
		t.Fatalf("unexpected git snapshot in doc: %+v", doc)
	}
	raw, err := os.ReadFile(Path(store, doc.RepoID))
	if err != nil {
		t.Fatalf("read handoff.md: %v", err)
	}
	if strings.Contains(string(raw), "sk-super-secret-value-never-leak") {
		t.Fatalf("handoff.md leaked file content:\n%s", string(raw))
	}
}

func TestMCPMemoryHandoffTool(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	srv := mcp.NewServer(mcp.Options{
		Version: "test",
		DataDir: dataDir,
		Store:   store,
	})
	var clearRemoteRepo string
	RegisterMCPTool(srv, MCPOptions{
		DataDir: dataDir,
		Store:   store,
		Now:     func() time.Time { return now },
		ClearRemote: func(_ context.Context, repoID string) error {
			clearRemoteRepo = repoID
			return nil
		},
	})

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_handoff","arguments":{"action":"read","repo_id":"demo-000000000001"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_handoff","arguments":{"action":"write","repo_id":"demo-000000000001","from_agent":"claude-code","summary":"Fixing cookie bug","next_step":"Run auth tests","ttl_hours":24}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_handoff","arguments":{"action":"read","repo_id":"demo-000000000001"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"memory_handoff","arguments":{"action":"clear","repo_id":"demo-000000000001"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"memory_handoff","arguments":{"action":"read","repo_id":"demo-000000000001"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"memory_handoff","arguments":{"action":"read","repo_id":"demo-000000000001","unknown":true}}}`,
	}, "\n") + "\n"

	var stdout bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &stdout); err != nil {
		t.Fatalf("srv.Serve: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(lines) != 7 {
		t.Fatalf("got %d responses, want 7:\n%s", len(lines), stdout.String())
	}
	if !strings.Contains(lines[0], `"name":"memory_handoff"`) {
		t.Fatalf("tools/list missing memory_handoff: %s", lines[0])
	}
	if !strings.Contains(lines[1], `\"exists\":false`) {
		t.Fatalf("expected exists=false before write: %s", lines[1])
	}
	if !strings.Contains(lines[2], `Fixing cookie bug`) {
		t.Fatalf("expected write result to echo summary: %s", lines[2])
	}
	if !strings.Contains(lines[3], `\"exists\":true`) || !strings.Contains(lines[3], `Run auth tests`) {
		t.Fatalf("expected read after write to return doc: %s", lines[3])
	}
	if !strings.Contains(lines[4], `\"cleared\":true`) {
		t.Fatalf("expected cleared=true: %s", lines[4])
	}
	if !strings.Contains(lines[4], `\"remote_synced\":true`) || clearRemoteRepo != "demo-000000000001" {
		t.Fatalf("expected remote clear callback invoked: line=%s repo=%q", lines[4], clearRemoteRepo)
	}
	if !strings.Contains(lines[5], `\"exists\":false`) {
		t.Fatalf("expected exists=false after clear: %s", lines[5])
	}
	var errResp struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[6]), &errResp); err != nil {
		t.Fatalf("decode unknown-field response: %v", err)
	}
	var toolRes mcp.ToolCallResult
	if err := json.Unmarshal(errResp.Result, &toolRes); err != nil || !toolRes.IsError {
		t.Fatalf("expected isError=true on unknown field: %s", lines[6])
	}
}

func TestHookSessionEndToSessionStartHandoff(t *testing.T) {
	repoDir := t.TempDir()
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoDir, ".zarah-id"), []byte("demo-000000000001\n"), 0o644); err != nil {
		t.Fatalf("write .zarah-id: %v", err)
	}
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	opts := hooks.Options{
		DataDir:   dataDir,
		MachineID: "dev-box",
		Store:     store,
		Handoff:   NewHookCallbacks(dataDir, store, func() time.Time { return now }),
		Now:       func() time.Time { return now },
	}

	// Empty session-end with no WIP/NEXT and no dirty files skips handoff creation.
	if _, err := hooks.SessionEnd(context.Background(), opts, repoDir, strings.NewReader(`{}`)); err != nil {
		t.Fatalf("empty SessionEnd: %v", err)
	}
	if _, ok, err := Load(store, "demo-000000000001"); err != nil || ok {
		t.Fatalf("expected no handoff for clean empty session, got ok=%v err=%v", ok, err)
	}

	// SessionEnd flushing WIP + NEXT creates handoff.
	endPayload := `{"events":[{"type":"WIP","content":"Refactoring cookie signing"},{"type":"NEXT","content":"Fix TestCookieExpiry"}]}`
	if _, err := hooks.SessionEnd(context.Background(), opts, repoDir, strings.NewReader(endPayload)); err != nil {
		t.Fatalf("SessionEnd: %v", err)
	}

	// First SessionStart (codex) consumes handoff once.
	start1, err := hooks.SessionStart(context.Background(), opts, repoDir, strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("first SessionStart: %v", err)
	}
	if !strings.Contains(start1.AdditionalContext, "<!-- zarah:handoff ") || !strings.Contains(start1.AdditionalContext, "Refactoring cookie signing") {
		t.Fatalf("first SessionStart missing handoff block:\n%s", start1.AdditionalContext)
	}

	// Second SessionStart omits already-consumed handoff.
	start2, err := hooks.SessionStart(context.Background(), opts, repoDir, strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("second SessionStart: %v", err)
	}
	if strings.Contains(start2.AdditionalContext, "<!-- zarah:handoff ") {
		t.Fatalf("second SessionStart must not re-inject consumed handoff:\n%s", start2.AdditionalContext)
	}
}

func TestSessionStartPushesConsumedHandoff(t *testing.T) {
	repoDir := t.TempDir()
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoDir, ".zarah-id"), []byte("demo-000000000001\n"), 0o644); err != nil {
		t.Fatalf("write .zarah-id: %v", err)
	}
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	if _, err := Capture(store, CaptureOptions{
		DataDir:   dataDir,
		RepoID:    "demo-000000000001",
		FromAgent: "claude-code",
		Summary:   "Handoff to sync",
		NextStep:  "Continue task",
		Now:       now,
	}); err != nil {
		t.Fatalf("Capture: %v", err)
	}

	var pushCount int
	var pushedConsumed bool
	opts := hooks.Options{
		DataDir: dataDir,
		Store:   store,
		Handoff: NewHookCallbacks(dataDir, store, func() time.Time { return now }),
		Sync: hooks.SyncHooks{
			PushHandoff: func(_ context.Context, repoID string) error {
				doc, ok, err := Load(store, repoID)
				if err != nil {
					return err
				}
				pushCount++
				pushedConsumed = ok && doc.Consumed
				return nil
			},
		},
		Stderr: io.Discard,
		Now:    func() time.Time { return now },
	}

	start1, err := hooks.SessionStart(context.Background(), opts, repoDir, strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("first SessionStart: %v", err)
	}
	if !strings.Contains(start1.AdditionalContext, "<!-- zarah:handoff ") {
		t.Fatalf("first SessionStart missing handoff block:\n%s", start1.AdditionalContext)
	}
	if pushCount != 1 || !pushedConsumed {
		t.Fatalf("expected consumed handoff pushed once, count=%d consumed=%v", pushCount, pushedConsumed)
	}

	start2, err := hooks.SessionStart(context.Background(), opts, repoDir, strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("second SessionStart: %v", err)
	}
	if strings.Contains(start2.AdditionalContext, "<!-- zarah:handoff ") {
		t.Fatalf("second SessionStart must not re-inject consumed handoff:\n%s", start2.AdditionalContext)
	}
	if pushCount != 1 {
		t.Fatalf("expected no push on second SessionStart, count=%d", pushCount)
	}
}

func TestLoadConsumeClearMissingRepoCreatesNoDirectory(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	repoID := "missing-000000000001"
	projDir := store.ProjectDir(repoID)

	if _, ok, err := Load(store, repoID); err != nil || ok {
		t.Fatalf("Load missing: ok=%v err=%v", ok, err)
	}
	if _, ok, err := Consume(store, repoID, time.Now().UTC()); err != nil || ok {
		t.Fatalf("Consume missing: ok=%v err=%v", ok, err)
	}
	if err := Clear(store, repoID); err != nil {
		t.Fatalf("Clear missing: err=%v", err)
	}
	if _, err := os.Stat(projDir); !os.IsNotExist(err) {
		t.Fatalf("read-only handoff calls must not create %s (err=%v)", projDir, err)
	}
}

func TestFromAgentUTF8SafeTruncation(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	for _, agent := range []string{strings.Repeat("é", 40), strings.Repeat("🤖", 25)} {
		doc, err := Capture(store, CaptureOptions{
			DataDir:   dataDir,
			RepoID:    "demo-000000000001",
			FromAgent: agent,
			Summary:   "Testing UTF-8 truncation",
			NextStep:  "Verify rune boundary",
			Now:       time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatalf("Capture: %v", err)
		}
		if len(doc.FromAgent) > 64 {
			t.Fatalf("FromAgent length %d exceeds 64", len(doc.FromAgent))
		}
		if !utf8.ValidString(doc.FromAgent) {
			t.Fatalf("FromAgent is not valid UTF-8: %q", doc.FromAgent)
		}
	}
}

func TestFormatContextBlockSanitizesHeader(t *testing.T) {
	doc := HandoffDoc{
		SchemaVersion: SchemaVersion,
		RepoID:        "demo-000000000001",
		FromAgent:     "claude\r\n-->injected",
		Branch:        "feat/x\n-->evil",
		CreatedAt:     "2026-12-24T12:00:00Z",
		ExpiresAt:     "2026-12-27T12:00:00Z",
		Summary:       "Safe summary",
		NextStep:      "Safe next step",
	}
	block := FormatContextBlock(doc)
	firstLine := strings.SplitN(block, "\n", 2)[0]
	if !strings.HasPrefix(firstLine, "<!-- zarah:handoff ") || !strings.HasSuffix(firstLine, " -->") {
		t.Fatalf("unexpected header line: %q", firstLine)
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(firstLine, "<!-- "), " -->")
	if strings.Contains(inner, "-->") || strings.ContainsAny(inner, "\r\n") {
		t.Fatalf("header line leaked unsanitized characters: %q", firstLine)
	}
}

func TestCaptureFiltersSecrets(t *testing.T) {
	dataDir := t.TempDir()
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	repoID := "sec-000000000001"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	if _, err := Capture(store, CaptureOptions{
		DataDir:   dataDir,
		RepoID:    repoID,
		FromAgent: "claude",
		Summary:   "Use token github_pat_11ABCDEF123456",
		NextStep:  "Continue",
		Now:       now,
	}); err == nil {
		t.Fatal("expected error for secret in Summary")
	}
	if _, err := Capture(store, CaptureOptions{
		DataDir:   dataDir,
		RepoID:    repoID,
		FromAgent: "claude",
		Summary:   "Clean summary",
		NextStep:  "Export secret=myvalue123",
		Now:       now,
	}); err == nil {
		t.Fatal("expected error for secret in NextStep")
	}

	// Fallback items from state.md containing secrets must be dropped.
	if _, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventWIP,
		Content:   "Leaky WIP https://alice:s3cr3t@example.com/repo",
		MachineID: "dev",
		Now:       now,
	}); err != nil {
		t.Fatalf("Append WIP: %v", err)
	}
	if _, err := store.Append(memory.AppendRequest{
		RepoID:    repoID,
		Type:      memory.EventNext,
		Content:   "Safe next step",
		MachineID: "dev",
		Now:       now,
	}); err != nil {
		t.Fatalf("Append NEXT: %v", err)
	}
	doc, err := Capture(store, CaptureOptions{
		DataDir:   dataDir,
		RepoID:    repoID,
		FromAgent: "claude",
		Now:       now,
	})
	if err != nil {
		t.Fatalf("Capture with secret fallback: %v", err)
	}
	if doc.Summary != "" {
		t.Fatalf("expected secret WIP fallback dropped, got %q", doc.Summary)
	}
	if doc.NextStep != "Safe next step" {
		t.Fatalf("expected safe NEXT preserved, got %q", doc.NextStep)
	}
}

func TestMCPMemoryHandoffRejectsPluginDirAndUsesRoots(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	pluginDir := filepath.Join(home, ".commandcode", "plugins", "zarah")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "mcp.json"), []byte(`{"mcpServers":{"zarah":{"command":"zarah","args":["mcp"]}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(t.TempDir(), "potyra")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".zarah-id"), []byte("dev-potyra-038a3076ed99\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0.85)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	t.Run("no context fails explicitly", func(t *testing.T) {
		srv := mcp.NewServer(mcp.Options{
			Version:     "test",
			DataDir:     dataDir,
			Store:       store,
			Getwd:       func() (string, error) { return pluginDir, nil },
			Getenv:      func(string) string { return "" },
			UserHomeDir: func() (string, error) { return home, nil },
		})
		RegisterMCPTool(srv, MCPOptions{
			DataDir: dataDir,
			Store:   store,
			Now:     func() time.Time { return now },
		})
		var stdout bytes.Buffer
		in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_handoff","arguments":{"action":"read"}}}` + "\n"
		if err := srv.Serve(context.Background(), strings.NewReader(in), &stdout); err != nil {
			t.Fatalf("srv.Serve: %v", err)
		}
		var resp struct {
			Result mcp.ToolCallResult `json:"result"`
		}
		if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &resp); err != nil {
			t.Fatalf("unmarshal response %q: %v", stdout.String(), err)
		}
		if !resp.Result.IsError || !strings.Contains(resp.Result.Content[0].Text, "project_path") {
			t.Fatalf("expected explicit error asking for project_path, got %+v", resp.Result)
		}
	})

	t.Run("resolves via MCP roots", func(t *testing.T) {
		srv := mcp.NewServer(mcp.Options{
			Version:      "test",
			DataDir:      dataDir,
			Store:        store,
			Getwd:        func() (string, error) { return pluginDir, nil },
			Getenv:       func(string) string { return "" },
			UserHomeDir:  func() (string, error) { return home, nil },
			RootsTimeout: 2 * time.Second,
		})
		RegisterMCPTool(srv, MCPOptions{
			DataDir: dataDir,
			Store:   store,
			Now:     func() time.Time { return now },
		})

		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := srv.Serve(context.Background(), inR, outW)
			_ = outW.Close()
			done <- err
		}()
		br := bufio.NewReader(outR)

		// Initialize with roots capability.
		if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"roots":{"listChanged":true}}}}`+"\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := br.ReadBytes('\n'); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"); err != nil {
			t.Fatal(err)
		}
		reqLine, err := br.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var req mcp.Request
		if err := json.Unmarshal(reqLine, &req); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(inW, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"roots":[{"uri":"file://%s"}]}}`+"\n", string(req.ID), repoDir)); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_handoff","arguments":{"action":"write","from_agent":"commandcode","summary":"Handoff from roots","next_step":"Verify"}}}`+"\n"); err != nil {
			t.Fatal(err)
		}
		callLine, err := br.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(callLine), "dev-potyra-038a3076ed99") {
			t.Fatalf("expected handoff resolved to dev-potyra-038a3076ed99, got %s", string(callLine))
		}
		_ = inW.Close()
		if err := <-done; err != nil {
			t.Fatalf("srv.Serve: %v", err)
		}
	})
}
