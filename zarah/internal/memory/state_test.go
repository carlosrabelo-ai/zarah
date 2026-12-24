package memory

import (
	"bytes"
	"strings"
	"testing"
)

func TestStateRoundTrip(t *testing.T) {
	doc := StateDoc{
		Frontmatter: StateFrontmatter{
			SchemaVersion: SchemaVersion,
			RepoID:        "zarah-3a9f12c04e8b",
			RemoteURL:     "github.com/carlosrabelo/zarah",
			UpdatedAt:     "2026-12-23T15:33:00Z",
			Revision:      4,
			TokenEstimate: 142,
			TokenBudget:   1500,
		},
		Decisions: []StateItem{
			{
				ID:        "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f",
				Timestamp: "2026-12-23T15:30:00Z",
				Type:      EventDecision,
				Content:   "Use modernc.org/sqlite for CGO_ENABLED=0 static builds.",
				Tags:      []string{"architecture", "sqlite"},
			},
		},
		CurrentAndNext: []StateItem{
			{
				ID:        "0194b8c4-3344-7000-8000-1a2b3c4d5e71",
				Timestamp: "2026-12-23T15:32:00Z",
				Type:      EventNext,
				Content:   "Add session-start hook privacy tests.",
				Tags:      []string{"hooks"},
			},
			{
				ID:        "0194b8c3-1122-7000-8000-1a2b3c4d5e70",
				Timestamp: "2026-12-23T15:31:00Z",
				Type:      EventWIP,
				Content:   "Implement MCP stdio transport framing.",
			},
		},
		DeadEnds: []StateItem{
			{
				ID:        "0194b8c5-5566-7000-8000-1a2b3c4d5e72",
				Timestamp: "2026-12-23T15:33:00Z",
				Type:      EventDeadEnd,
				Content:   "CGo mattn/go-sqlite3 broke static cross-compilation.",
				Tags:      []string{"sqlite"},
			},
		},
	}

	rendered, err := RenderState(doc)
	if err != nil {
		t.Fatalf("RenderState failed: %v", err)
	}
	text := string(rendered)
	for _, want := range []string{headingDecisions, headingCurrent, headingDeadEnds, "[FAILED]", "[tags:architecture,sqlite]"} {
		if !strings.Contains(text, want) {
			t.Fatalf("rendered state missing %q:\n%s", want, text)
		}
	}

	parsed, err := ParseState(rendered)
	if err != nil {
		t.Fatalf("ParseState failed: %v", err)
	}
	if parsed.Frontmatter.Counts != (StateCounts{Decisions: 1, WIP: 1, Next: 1, DeadEnds: 1}) {
		t.Fatalf("unexpected counts: %+v", parsed.Frontmatter.Counts)
	}
	if parsed.CurrentAndNext[0].Type != EventWIP || parsed.CurrentAndNext[1].Type != EventNext {
		t.Fatalf("items not sorted ascending by timestamp: %+v", parsed.CurrentAndNext)
	}
	if parsed.DeadEnds[0].Type != EventDeadEnd {
		t.Fatalf("expected FAILED to parse as DEAD_END, got %q", parsed.DeadEnds[0].Type)
	}
	if parsed.Decisions[0].ContentHash != ComputeContentHash(EventDecision, parsed.Decisions[0].Content) {
		t.Fatalf("unexpected ContentHash: %q", parsed.Decisions[0].ContentHash)
	}

	rerendered, err := RenderState(parsed)
	if err != nil {
		t.Fatalf("second RenderState failed: %v", err)
	}
	if !bytes.Equal(rendered, rerendered) {
		t.Fatalf("round-trip mismatch:\n--- first ---\n%s\n--- second ---\n%s", rendered, rerendered)
	}
}

func TestStateEmptySectionsRenderNone(t *testing.T) {
	doc := StateDoc{
		Frontmatter: StateFrontmatter{
			RepoID:      "zarah-3a9f12c04e8b",
			UpdatedAt:   "2026-12-23T15:30:00Z",
			Revision:    1,
			TokenBudget: 1500,
		},
	}

	rendered, err := RenderState(doc)
	if err != nil {
		t.Fatalf("RenderState failed: %v", err)
	}
	if got := strings.Count(string(rendered), emptySectionLine); got != 3 {
		t.Fatalf("expected 3 %q markers, got %d:\n%s", emptySectionLine, got, rendered)
	}

	parsed, err := ParseState(rendered)
	if err != nil {
		t.Fatalf("ParseState failed: %v", err)
	}
	if len(parsed.Decisions) != 0 || len(parsed.CurrentAndNext) != 0 || len(parsed.DeadEnds) != 0 {
		t.Fatalf("expected empty sections, got %+v", parsed)
	}
}

func TestMultilineCollapsedInState(t *testing.T) {
	multiline := "First line\n\tsecond   line\r\nthird line."
	doc := StateDoc{
		Frontmatter: StateFrontmatter{
			RepoID:      "zarah-3a9f12c04e8b",
			UpdatedAt:   "2026-12-23T15:30:00Z",
			TokenBudget: 1500,
		},
		Decisions: []StateItem{
			{
				ID:        "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f",
				Timestamp: "2026-12-23T15:30:00Z",
				Type:      EventDecision,
				Content:   multiline,
			},
		},
	}

	rendered, err := RenderState(doc)
	if err != nil {
		t.Fatalf("RenderState failed: %v", err)
	}
	if !strings.Contains(string(rendered), "First line second line third line.") {
		t.Fatalf("multiline content not collapsed:\n%s", rendered)
	}

	parsed, err := ParseState(rendered)
	if err != nil {
		t.Fatalf("ParseState failed: %v", err)
	}
	wantHash := ComputeContentHash(EventDecision, multiline)
	if parsed.Decisions[0].ContentHash != wantHash {
		t.Fatalf("hash mismatch: state=%q original=%q", parsed.Decisions[0].ContentHash, wantHash)
	}
}

func TestParseStateRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{"missing frontmatter", "## Active Decisions\n\n_None._\n"},
		{"unclosed frontmatter", "---\nschema_version: 1\n"},
		{"bad item line", "---\nschema_version: 1\n---\n\n## Active Decisions\n\n- broken line\n"},
		{"bad item uuid", "---\nschema_version: 1\n---\n\n## Active Decisions\n\n- [2026-12-23T15:30:00Z] [DECISION] (id:bad-id) text\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseState([]byte(tc.data)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestParseStateStrictTrailingTags(t *testing.T) {
	cases := []struct {
		name        string
		line        string
		wantContent string
		wantTags    []string
	}{
		{
			name:        "valid tags extracted",
			line:        "- [2026-12-23T15:30:00Z] [DECISION] (id:0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f) Use Go [tags:go,sqlite]\n",
			wantContent: "Use Go",
			wantTags:    []string{"go", "sqlite"},
		},
		{
			name:        "invalid leading dash tag kept in content",
			line:        "- [2026-12-23T15:30:00Z] [DECISION] (id:0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f) Literal example [tags:-bad]\n",
			wantContent: "Literal example [tags:-bad]",
			wantTags:    nil,
		},
		{
			name:        "empty tag segment kept in content",
			line:        "- [2026-12-23T15:30:00Z] [DECISION] (id:0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f) Literal example [tags:a,,b]\n",
			wantContent: "Literal example [tags:a,,b]",
			wantTags:    nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := "---\nschema_version: 1\n---\n\n## Active Decisions\n\n" + tc.line
			doc, err := ParseState([]byte(raw))
			if err != nil {
				t.Fatalf("ParseState error: %v", err)
			}
			if len(doc.Decisions) != 1 {
				t.Fatalf("expected 1 item, got %d", len(doc.Decisions))
			}
			got := doc.Decisions[0]
			if got.Content != tc.wantContent {
				t.Fatalf("content = %q, want %q", got.Content, tc.wantContent)
			}
			if strings.Join(got.Tags, ",") != strings.Join(tc.wantTags, ",") {
				t.Fatalf("tags = %v, want %v", got.Tags, tc.wantTags)
			}
		})
	}
}
