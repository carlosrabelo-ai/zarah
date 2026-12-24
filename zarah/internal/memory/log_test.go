package memory

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func TestLogAppendAndParseRoundTrip(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "log", "2026-12-23.md")
	const repoID = "zarah-3a9f12c04e8b"

	id1, _ := uuidv7.Parse("0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f")
	id2, _ := uuidv7.Parse("0194b8c3-1122-7000-8000-1a2b3c4d5e70")

	ev1 := Event{
		ID:          id1,
		RepoID:      repoID,
		Type:        EventDecision,
		Content:     "Use modernc.org/sqlite for CGO_ENABLED=0 static builds.",
		Tags:        []string{"architecture", "sqlite"},
		Timestamp:   time.Date(2026, 12, 23, 15, 30, 0, 0, time.UTC),
		MachineID:   "workstation-01",
		ContentHash: ComputeContentHash(EventDecision, "Use modernc.org/sqlite for CGO_ENABLED=0 static builds."),
	}
	ev2 := Event{
		ID:          id2,
		RepoID:      repoID,
		Type:        EventWIP,
		Content:     "Replace temporary stub with real parser.",
		Timestamp:   time.Date(2026, 12, 23, 16, 0, 0, 0, time.UTC),
		MachineID:   "laptop-02",
		ContentHash: ComputeContentHash(EventWIP, "Replace temporary stub with real parser."),
		Supersedes:  id1.String(),
	}

	if err := AppendLogEntry(logPath, ev1); err != nil {
		t.Fatalf("append ev1 failed: %v", err)
	}
	if err := AppendLogEntry(logPath, ev2); err != nil {
		t.Fatalf("append ev2 failed: %v", err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(raw), "# "+repoID+" — Log 2026-12-23"); got != 1 {
		t.Fatalf("expected header once, got %d:\n%s", got, raw)
	}

	parsed, err := ParseLogFile(raw, repoID)
	if err != nil {
		t.Fatalf("ParseLogFile failed: %v", err)
	}
	if !reflect.DeepEqual(parsed, []Event{ev1, ev2}) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", parsed, []Event{ev1, ev2})
	}
}

func TestLogPreservesMultilineContent(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "2026-12-24.md")
	const repoID = "zarah-3a9f12c04e8b"
	id, _ := uuidv7.Parse("0194b8c5-5566-7000-8000-1a2b3c4d5e72")

	body := "First paragraph explaining trade-off.\n\n- Option A\n\t- Detail\n---\nStill inside same event body."
	ev := Event{
		ID:          id,
		RepoID:      repoID,
		Type:        EventDeadEnd,
		Content:     body,
		Tags:        []string{"notes"},
		Timestamp:   time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC),
		MachineID:   "workstation-01",
		ContentHash: ComputeContentHash(EventDeadEnd, body),
	}

	if err := AppendLogEntry(logPath, ev); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseLogFile(raw, repoID)
	if err != nil {
		t.Fatalf("ParseLogFile failed: %v", err)
	}
	if len(parsed) != 1 || parsed[0].Content != body {
		t.Fatalf("multiline mismatch:\ngot:  %q\nwant: %q", parsed[0].Content, body)
	}
}

func TestParseLogFileRejectsMalformedHeader(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"missing closing comment", "<!-- zarah:event id=0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f\n"},
		{"invalid uuid", "<!-- zarah:event id=bad ts=2026-12-23T15:30:00Z type=DECISION machine=m hash=h tags= supersedes= -->\n"},
		{"invalid timestamp", "<!-- zarah:event id=0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f ts=nope type=DECISION machine=m hash=h tags= supersedes= -->\n"},
		{"invalid type", "<!-- zarah:event id=0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f ts=2026-12-23T15:30:00Z type=BAD machine=m hash=h tags= supersedes= -->\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseLogFile([]byte(tc.raw), "zarah-3a9f12c04e8b"); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestLogPreservesLiteralMarkerAndTrailingRule(t *testing.T) {
	const repoID = "zarah-3a9f12c04e8b"
	id1, _ := uuidv7.Parse("0194b8c5-5566-7000-8000-1a2b3c4d5e72")
	id2, _ := uuidv7.Parse("0194b8c5-5566-7000-8000-1a2b3c4d5e73")

	logPath := filepath.Join(t.TempDir(), "2026-12-24.md")
	body1 := "Documenting format:\n<!-- zarah:event id=example -->\nLine above rule\n---"
	ev1 := Event{
		ID:          id1,
		RepoID:      repoID,
		Type:        EventDecision,
		Content:     body1,
		Timestamp:   time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		MachineID:   "workstation-01",
		ContentHash: ComputeContentHash(EventDecision, body1),
	}
	ev2 := Event{
		ID:          id2,
		RepoID:      repoID,
		Type:        EventNext,
		Content:     "---",
		Timestamp:   time.Date(2026, 12, 24, 10, 1, 0, 0, time.UTC),
		MachineID:   "workstation-01",
		ContentHash: ComputeContentHash(EventNext, "---"),
	}

	if err := AppendLogEntry(logPath, ev1); err != nil {
		t.Fatal(err)
	}
	if err := AppendLogEntry(logPath, ev2); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseLogFile(raw, repoID)
	if err != nil {
		t.Fatalf("ParseLogFile failed: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("expected 2 events, got %d", len(parsed))
	}
	if parsed[0].Content != body1 || parsed[0].ContentHash != ev1.ContentHash {
		t.Fatalf("ev1 mismatch:\ngot:  %q (%s)\nwant: %q (%s)", parsed[0].Content, parsed[0].ContentHash, body1, ev1.ContentHash)
	}
	if parsed[1].Content != "---" || parsed[1].ContentHash != ev2.ContentHash {
		t.Fatalf("ev2 mismatch:\ngot:  %q (%s)\nwant: %q (%s)", parsed[1].Content, parsed[1].ContentHash, "---", ev2.ContentHash)
	}
}
