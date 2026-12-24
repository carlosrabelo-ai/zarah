package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

func TestParseHookInputEmptyAndWhitespace(t *testing.T) {
	cases := []struct {
		name  string
		input string
		isNil bool
	}{
		{name: "nil reader", isNil: true},
		{name: "empty string", input: ""},
		{name: "whitespace only", input: "   \n\t  "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var in HookInput
			var err error
			if tc.isNil {
				in, err = ParseHookInput(nil)
			} else {
				in, err = ParseHookInput(strings.NewReader(tc.input))
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if in.CWD != "" || len(in.WorkspacePaths) != 0 || len(in.Events) != 0 {
				t.Fatalf("expected zero HookInput, got %+v", in)
			}
		})
	}
}

func TestParseHookInputIgnoresTranscriptAndExtraFields(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "secret-transcript.jsonl")
	if err := os.WriteFile(sentinel, []byte("TOP_SECRET_FILE_CONTENT"), 0o000); err != nil {
		t.Fatal(err)
	}

	payload, err := json.Marshal(map[string]any{
		"cwd":             "/tmp/project",
		"session_id":      "sess-123",
		"transcript_path": sentinel,
		"transcript":      "SECRET_RAW_TRANSCRIPT",
		"messages":        []map[string]string{{"role": "user", "content": "SECRET_MESSAGE"}},
		"prompt":          "SECRET_PROMPT",
		"tool_output":     "SECRET_TOOL_OUTPUT",
		"tool_input":      map[string]string{"cmd": "SECRET_CMD"},
		"hook_event_name": "Stop",
		"events": []map[string]any{
			{
				"type":    "NEXT",
				"content": "Finish lifecycle hook wiring",
				"tags":    []string{"hooks"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	in, err := ParseHookInput(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("ParseHookInput failed: %v", err)
	}
	if in.CWD != "/tmp/project" || in.SessionID != "sess-123" {
		t.Fatalf("unexpected allowlisted fields: %+v", in)
	}
	if len(in.Events) != 1 || in.Events[0].Type != memory.EventNext || in.Events[0].Content != "Finish lifecycle hook wiring" {
		t.Fatalf("unexpected events: %+v", in.Events)
	}

	reencoded, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"TOP_SECRET_FILE_CONTENT", "SECRET_RAW_TRANSCRIPT", "SECRET_MESSAGE", "SECRET_PROMPT", "SECRET_TOOL_OUTPUT", "SECRET_CMD", "secret-transcript.jsonl"} {
		if strings.Contains(string(reencoded), secret) {
			t.Fatalf("secret %q leaked into parsed HookInput: %s", secret, string(reencoded))
		}
	}
}

func TestParseHookInputAntigravityCamelCasePayload(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "ag-transcript.jsonl")
	if err := os.WriteFile(sentinel, []byte("AG_SECRET_FILE"), 0o000); err != nil {
		t.Fatal(err)
	}

	payload, err := json.Marshal(map[string]any{
		"workspacePaths":        []string{"/home/dev/repo-a", "/home/dev/repo-b"},
		"conversationId":        "conv-xyz",
		"transcriptPath":        sentinel,
		"lastUserInput":         "SECRET_USER_INPUT",
		"artifactDirectoryPath": "/home/dev/.gemini/brain/conv-xyz",
	})
	if err != nil {
		t.Fatal(err)
	}

	in, err := ParseHookInput(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("ParseHookInput failed: %v", err)
	}
	if in.ConversationID != "conv-xyz" {
		t.Fatalf("ConversationID = %q, want conv-xyz", in.ConversationID)
	}
	if got := resolveTargetDir("", in); got != "/home/dev/repo-a" {
		t.Fatalf("resolveTargetDir(empty) = %q, want /home/dev/repo-a", got)
	}
	if got := resolveTargetDir("/override", in); got != "/override" {
		t.Fatalf("resolveTargetDir(override) = %q, want /override", got)
	}
	in.CWD = "/from-cwd"
	if got := resolveTargetDir("", in); got != "/from-cwd" {
		t.Fatalf("resolveTargetDir(cwd) = %q, want /from-cwd", got)
	}

	reencoded, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"AG_SECRET_FILE", "SECRET_USER_INPUT", "artifactDirectoryPath", "ag-transcript.jsonl"} {
		if strings.Contains(string(reencoded), secret) {
			t.Fatalf("sensitive field %q leaked into HookInput: %s", secret, string(reencoded))
		}
	}
}

func TestParseHookInputMalformedAndOversize(t *testing.T) {
	if _, err := ParseHookInput(strings.NewReader(`{not valid json`)); err == nil {
		t.Fatalf("expected error for malformed JSON")
	}
	oversize := `{"cwd":"` + strings.Repeat("a", MaxHookInputBytes) + `"}`
	if _, err := ParseHookInput(strings.NewReader(oversize)); err == nil {
		t.Fatalf("expected error for oversize hook input")
	}
}
