package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

func seedProjectState(t *testing.T, dataDir, repoDir, content string, now time.Time) (projectid.Identity, *memory.Store) {
	t.Helper()
	id, err := projectid.Resolve(repoDir, dataDir)
	if err != nil {
		t.Fatalf("resolve project: %v", err)
	}
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)
	if _, err := store.Append(memory.AppendRequest{
		RepoID:    id.RepoID,
		RemoteURL: id.RemoteURL,
		Type:      memory.EventDecision,
		Content:   content,
		MachineID: "dev-box",
		Now:       now,
	}); err != nil {
		t.Fatalf("seed project state: %v", err)
	}
	return id, store
}

func TestSessionStartEmptyAndUninitializedReturnsZero(t *testing.T) {
	dataDir := t.TempDir()
	repoDir := t.TempDir()
	var stderr bytes.Buffer

	out, err := SessionStart(context.Background(), Options{
		DataDir:       dataDir,
		IncludeGlobal: true,
		Stderr:        &stderr,
	}, repoDir, strings.NewReader(""))
	if err != nil {
		t.Fatalf("SessionStart error: %v", err)
	}
	if out.Exists || out.AdditionalContext != "" || out.RepoID == "" {
		t.Fatalf("unexpected empty SessionStart output: %+v", out)
	}

	txt, err := FormatStartOutput("text", out)
	if err != nil || txt != "" {
		t.Fatalf("expected empty text output, got %q err=%v", txt, err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected empty stderr, got %q", stderr.String())
	}
}

func TestSessionStartTextAndJSONFormats(t *testing.T) {
	dataDir := t.TempDir()
	repoDir := t.TempDir()
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	id, store := seedProjectState(t, dataDir, repoDir, "Use strict protojson for Antigravity hooks", now)

	out, err := SessionStart(context.Background(), Options{
		DataDir:       dataDir,
		IncludeGlobal: true,
		Store:         store,
	}, repoDir, strings.NewReader(""))
	if err != nil {
		t.Fatalf("SessionStart error: %v", err)
	}
	if !out.Exists || out.RepoID != id.RepoID || out.Revision != 1 || out.TokenEstimate == 0 {
		t.Fatalf("unexpected StartOutput: %+v", out)
	}

	txt, err := FormatStartOutput("text", out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(txt, "<!-- zarah:memory repo="+id.RepoID) || !strings.Contains(txt, "<!-- /zarah:memory -->") || !strings.Contains(txt, "Use strict protojson for Antigravity hooks") {
		t.Fatalf("unexpected text output:\n%s", txt)
	}

	rawJSON, err := FormatStartOutput("json", out)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		t.Fatal(err)
	}
	if _, ok := parsed["additionalContext"]; !ok {
		t.Fatalf("missing additionalContext key in JSON output: %s", rawJSON)
	}
}

func TestSessionStartInjectsGlobalAndHandoffBlocks(t *testing.T) {
	dataDir := t.TempDir()
	repoDir := t.TempDir()
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	_, store := seedProjectState(t, dataDir, repoDir, "Project decision entry", now)

	if _, err := store.Append(memory.AppendRequest{
		RepoID:    projectid.GlobalRepoID,
		Type:      memory.EventDecision,
		Content:   "Global developer profile rule",
		MachineID: "dev-box",
		Now:       now,
	}); err != nil {
		t.Fatal(err)
	}

	handoffBlock := "<!-- zarah:handoff from=claude -->\nContinue task\n<!-- /zarah:handoff -->"
	out, err := SessionStart(context.Background(), Options{
		DataDir:       dataDir,
		IncludeGlobal: true,
		Store:         store,
		Handoff: HandoffHooks{
			ConsumeHandoff: func(_ context.Context, _ string) (string, error) {
				return handoffBlock, nil
			},
		},
	}, repoDir, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}

	gIdx := strings.Index(out.AdditionalContext, "<!-- zarah:global ")
	mIdx := strings.Index(out.AdditionalContext, "<!-- zarah:memory ")
	hIdx := strings.Index(out.AdditionalContext, "<!-- zarah:handoff ")
	if gIdx < 0 || mIdx < 0 || hIdx < 0 || !(gIdx < mIdx && mIdx < hIdx) {
		t.Fatalf("expected order global < memory < handoff, got:\n%s", out.AdditionalContext)
	}

	// IncludeGlobal=false suppresses _global block.
	noGlobal, err := SessionStart(context.Background(), Options{
		DataDir:       dataDir,
		IncludeGlobal: false,
		Store:         store,
	}, repoDir, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(noGlobal.AdditionalContext, "<!-- zarah:global ") {
		t.Fatalf("expected _global suppressed when IncludeGlobal=false:\n%s", noGlobal.AdditionalContext)
	}
}

func TestAntigravityAndClaudeHookFormats(t *testing.T) {
	populated := StartOutput{
		RepoID:            "demo-000000000001",
		Exists:            true,
		AdditionalContext: "context body",
	}

	// Claude populated start.
	claudeStr, err := FormatStartOutput("claude", populated)
	if err != nil {
		t.Fatal(err)
	}
	var cm map[string]any
	if err := json.Unmarshal([]byte(claudeStr), &cm); err != nil {
		t.Fatal(err)
	}
	if len(cm) != 1 {
		t.Fatalf("unexpected top-level keys for claude start: %v", cm)
	}
	inner, ok := cm["hookSpecificOutput"].(map[string]any)
	if !ok || len(inner) != 2 || inner["hookEventName"] != "SessionStart" || inner["additionalContext"] != "context body" {
		t.Fatalf("unexpected claude hookSpecificOutput: %v", cm)
	}

	// Antigravity populated start (strict protojson keys).
	agStr, err := FormatStartOutput("antigravity", populated)
	if err != nil {
		t.Fatal(err)
	}
	var am map[string]any
	if err := json.Unmarshal([]byte(agStr), &am); err != nil {
		t.Fatal(err)
	}
	if len(am) != 1 {
		t.Fatalf("unexpected top-level keys for antigravity start: %v", am)
	}
	steps, ok := am["injectSteps"].([]any)
	if !ok || len(steps) != 1 {
		t.Fatalf("unexpected injectSteps: %v", am)
	}
	step, ok := steps[0].(map[string]any)
	if !ok || len(step) != 1 {
		t.Fatalf("unexpected step keys: %v", step)
	}
	msg, ok := step["systemMessage"].(map[string]any)
	if !ok || len(msg) != 1 || msg["systemMessage"] != "context body" {
		t.Fatalf("unexpected systemMessage keys: %v", msg)
	}

	// Empty start outputs "{}\n" for both claude and antigravity.
	for _, fmtName := range []string{"claude", "antigravity"} {
		empty, err := FormatStartOutput(fmtName, StartOutput{})
		if err != nil || empty != "{}\n" {
			t.Fatalf("empty %s start = %q err=%v, want {}\n", fmtName, empty, err)
		}
	}

	// Session-end formats.
	endClaude, err := FormatEndOutput("claude", EndOutput{})
	if err != nil || endClaude != "{}\n" {
		t.Fatalf("claude end = %q err=%v, want {}\n", endClaude, err)
	}
	endAG, err := FormatEndOutput("antigravity", EndOutput{})
	if err != nil || endAG != "{\"decision\":\"allow\"}\n" {
		t.Fatalf("antigravity end = %q err=%v", endAG, err)
	}
	if _, err := FormatStartOutput("invalid", StartOutput{}); err == nil {
		t.Fatalf("expected error for invalid start format")
	}
	if _, err := FormatEndOutput("invalid", EndOutput{}); err == nil {
		t.Fatalf("expected error for invalid end format")
	}
}

func TestSessionStartToleratesPullFailure(t *testing.T) {
	dataDir := t.TempDir()
	repoDir := t.TempDir()
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	_, store := seedProjectState(t, dataDir, repoDir, "Local state still returned on pull failure", now)

	var stderr bytes.Buffer
	out, err := SessionStart(context.Background(), Options{
		DataDir: dataDir,
		Store:   store,
		Stderr:  &stderr,
		Sync: SyncHooks{
			Timeout: 50 * time.Millisecond,
			PullState: func(ctx context.Context, _ string) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(10 * time.Millisecond):
					return errors.New("server unreachable")
				}
			},
		},
	}, repoDir, strings.NewReader(""))
	if err != nil {
		t.Fatalf("expected nil error on pull failure, got %v", err)
	}
	if !out.Exists || !strings.Contains(out.AdditionalContext, "Local state still returned on pull failure") {
		t.Fatalf("expected local state returned despite pull failure: %+v", out)
	}
	if !strings.Contains(stderr.String(), "remote pull skipped") {
		t.Fatalf("expected pull warning on stderr, got %q", stderr.String())
	}
}

func TestCamelCaseTranscriptPathIgnored(t *testing.T) {
	dataDir := t.TempDir()
	repoDir := t.TempDir()
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	id, store := seedProjectState(t, dataDir, repoDir, "Clean memory context", now)

	sentinel := filepath.Join(t.TempDir(), "ag-transcript.jsonl")
	if err := os.WriteFile(sentinel, []byte("SENSITIVE_AG_TRANSCRIPT"), 0o000); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"workspacePaths":        []string{repoDir},
		"conversationId":        "conv-999",
		"transcriptPath":        sentinel,
		"lastUserInput":         "PRIVATE_USER_PROMPT",
		"artifactDirectoryPath": "/tmp/brain/conv-999",
	})
	if err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	out, err := SessionStart(context.Background(), Options{
		DataDir: dataDir,
		Store:   store,
		Stderr:  &stderr,
	}, "", strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("SessionStart error: %v", err)
	}
	if out.RepoID != id.RepoID || !out.Exists {
		t.Fatalf("expected workspacePaths[0] resolved to %s, got %+v", id.RepoID, out)
	}
	for _, secret := range []string{"SENSITIVE_AG_TRANSCRIPT", "PRIVATE_USER_PROMPT", "conv-999"} {
		if strings.Contains(out.AdditionalContext, secret) {
			t.Fatalf("secret %q leaked into AdditionalContext", secret)
		}
	}
}

func TestPrivacyBoundaryDiscardsTranscriptFields(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoDir := t.TempDir()
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)

	sentinel := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(sentinel, []byte("SENTINEL_FILE_SECRET"), 0o000); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"cwd":             repoDir,
		"session_id":      "PRIVATE_SESSION_ID",
		"transcript_path": sentinel,
		"transcript":      "SECRET_RAW_TRANSCRIPT_BODY",
		"messages":        []map[string]string{{"role": "user", "content": "SECRET_PROMPT_TEXT"}},
		"events": []map[string]any{
			{"type": "NEXT", "content": "Persist only explicit distilled note", "tags": []string{"privacy"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	out, err := SessionEnd(ctx, Options{
		DataDir:   dataDir,
		MachineID: "dev-box",
		Stderr:    &stderr,
		Now:       func() time.Time { return now },
	}, "", strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("SessionEnd error: %v", err)
	}
	if out.Appended != 1 {
		t.Fatalf("expected 1 appended event, got %+v (stderr=%q)", out, stderr.String())
	}

	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)
	stateBytes, err := os.ReadFile(store.StatePath(out.RepoID))
	if err != nil {
		t.Fatal(err)
	}
	events, err := store.LoadAllEvents(out.RepoID)
	if err != nil || len(events) != 1 {
		t.Fatalf("LoadAllEvents: len=%d err=%v", len(events), err)
	}

	idx, _, err := index.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()

	for _, secret := range []string{"SENTINEL_FILE_SECRET", "SECRET_RAW_TRANSCRIPT_BODY", "SECRET_PROMPT_TEXT", "PRIVATE_SESSION_ID"} {
		if strings.Contains(string(stateBytes), secret) {
			t.Fatalf("secret %q leaked into state.md", secret)
		}
		if strings.Contains(events[0].Content, secret) {
			t.Fatalf("secret %q leaked into log event", secret)
		}
		hits, err := idx.Search(ctx, index.SearchRequest{Query: secret, RepoID: out.RepoID})
		if err != nil || len(hits) != 0 {
			t.Fatalf("secret %q leaked into index.db: hits=%+v err=%v", secret, hits, err)
		}
	}
}

func TestSessionEndFlushesCompactsAndReindexes(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoDir := t.TempDir()
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)

	id, err := projectid.Resolve(repoDir, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	store := memory.NewStore(dataDir, memory.DefaultCompactionConfig(), 0)
	// Seed a WIP that expires before `now` and a baseline DECISION appended while WIP is still fresh.
	if _, err := store.Append(memory.AppendRequest{
		RepoID:    id.RepoID,
		Type:      memory.EventWIP,
		Content:   "Old expired work in progress item",
		MachineID: "dev-box",
		Now:       now.AddDate(0, 0, -20),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(memory.AppendRequest{
		RepoID:    id.RepoID,
		Type:      memory.EventDecision,
		Content:   "Keep markdown files as source of truth",
		MachineID: "dev-box",
		Now:       now.AddDate(0, 0, -10),
	}); err != nil {
		t.Fatal(err)
	}

	payload, err := json.Marshal(map[string]any{
		"cwd": repoDir,
		"events": []map[string]any{
			{"type": "NEXT", "content": "Wire spool drain callback", "tags": []string{"sync"}},
			{"type": "DECISION", "content": "keep markdown files as source of truth!"},
			{"type": "BOGUS", "content": "should be skipped"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	captured := false
	var stderr bytes.Buffer
	out, err := SessionEnd(ctx, Options{
		DataDir:   dataDir,
		MachineID: "dev-box",
		Store:     store,
		Stderr:    &stderr,
		Now:       func() time.Time { return now },
		Handoff: HandoffHooks{
			CaptureHandoff: func(_ context.Context, repoID, dir, _ string) error {
				captured = repoID == id.RepoID && dir != ""
				return nil
			},
		},
	}, "", strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("SessionEnd error: %v", err)
	}
	if out.Appended != 1 || out.Deduplicated != 1 || !out.Compacted || out.Evicted != 1 {
		t.Fatalf("unexpected EndOutput: %+v (stderr=%q)", out, stderr.String())
	}
	if !captured {
		t.Fatalf("expected CaptureHandoff callback to be invoked")
	}
	if !strings.Contains(stderr.String(), "skipped event") {
		t.Fatalf("expected warning for invalid event on stderr, got %q", stderr.String())
	}

	idx, needsRebuild, err := index.Open(dataDir)
	if err != nil || needsRebuild {
		t.Fatalf("expected rebuilt index: needsRebuild=%v err=%v", needsRebuild, err)
	}
	defer idx.Close()
	hits, err := idx.Search(ctx, index.SearchRequest{Query: "spool", RepoID: id.RepoID})
	if err != nil || len(hits) != 1 {
		t.Fatalf("expected new event indexed in FTS5, got hits=%+v err=%v", hits, err)
	}
}

func TestSessionEndToleratesDrainFailureAndMalformedStdin(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	var stderr bytes.Buffer

	out, err := SessionEnd(ctx, Options{
		DataDir:   dataDir,
		MachineID: "dev-box",
		Stderr:    &stderr,
		Sync: SyncHooks{
			Timeout: 50 * time.Millisecond,
			DrainSpool: func(_ context.Context) (int, int, error) {
				return 0, 3, errors.New("network offline")
			},
		},
	}, t.TempDir(), strings.NewReader(`{malformed json`))
	if err != nil {
		t.Fatalf("expected nil error on malformed stdin + drain failure, got %v", err)
	}
	if out.SpoolPending != 3 || out.Synced != 0 {
		t.Fatalf("unexpected EndOutput: %+v", out)
	}
	if !strings.Contains(stderr.String(), "ignoring malformed stdin JSON") || !strings.Contains(stderr.String(), "spool drain skipped") {
		t.Fatalf("expected warnings on stderr, got %q", stderr.String())
	}
}
