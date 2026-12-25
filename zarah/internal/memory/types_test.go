package memory

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func TestParseEventType(t *testing.T) {
	tests := []struct {
		raw     string
		want    EventType
		wantErr string
	}{
		{"DECISION", EventDecision, ""},
		{"WIP", EventWIP, ""},
		{"NEXT", EventNext, ""},
		{"DEAD_END", EventDeadEnd, ""},
		{"RETRACT", EventRetract, ""},
		{"FAILED", "", `invalid event type "FAILED": expected DECISION, WIP, NEXT, DEAD_END, or RETRACT`},
		{"", "", `invalid event type "": expected DECISION, WIP, NEXT, DEAD_END, or RETRACT`},
		{"decision", "", `invalid event type "decision": expected DECISION, WIP, NEXT, DEAD_END, or RETRACT`},
	}

	for _, tc := range tests {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := ParseEventType(tc.raw)
			if tc.wantErr == "" {
				if err != nil || got != tc.want {
					t.Fatalf("got (%q, %v), want (%q, nil)", got, err, tc.want)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want ValidationError %q", err, tc.wantErr)
			}
		})
	}
}

func TestValidateContent(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr string
	}{
		{"valid trimmed", "  Use Go static binary  ", "Use Go static binary", ""},
		{"empty", "", "", "event content cannot be empty"},
		{"whitespace only", " \t\n ", "", "event content cannot be empty"},
		{"exact 1024 bytes", strings.Repeat("a", 1024), strings.Repeat("a", 1024), ""},
		{"1025 bytes", strings.Repeat("a", 1025), "", "event content exceeds maximum length of 1024 bytes"},
		{"multibyte utf8 over 1024 bytes", strings.Repeat("é", 513), "", "event content exceeds maximum length of 1024 bytes"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateContent(tc.raw)
			if tc.wantErr == "" {
				if err != nil || got != tc.want {
					t.Fatalf("got (%d bytes, %v), want (%d bytes, nil)", len(got), err, len(tc.want))
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want ValidationError %q", err, tc.wantErr)
			}
		})
	}
}

func TestNormalizeTags(t *testing.T) {
	t.Run("lowercases deduplicates and sorts", func(t *testing.T) {
		got, err := NormalizeTags([]string{"SQLite", "arch.v1", "sqlite", "go_1-24"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"arch.v1", "go_1-24", "sqlite"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("accepts 8 unique tags even with duplicates", func(t *testing.T) {
		got, err := NormalizeTags([]string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t1"})
		if err != nil || len(got) != 8 {
			t.Fatalf("got (%v, %v), want 8 tags", got, err)
		}
	})

	tests := []struct {
		name    string
		tags    []string
		wantErr string
	}{
		{"too many tags", []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}, "too many tags: maximum is 8"},
		{"empty tag", []string{""}, `invalid tag ""`},
		{"leading hyphen", []string{"-bad"}, `invalid tag "-bad"`},
		{"space in tag", []string{"bad tag"}, `invalid tag "bad tag"`},
		{"too long tag", []string{strings.Repeat("x", 33)}, `invalid tag "` + strings.Repeat("x", 33) + `"`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizeTags(tc.tags)
			var ve *ValidationError
			if !errors.As(err, &ve) || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestValidateSupersedes(t *testing.T) {
	id, err := uuidv7.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateSupersedes(""); err != nil {
		t.Fatalf("empty should be valid: %v", err)
	}
	if err := ValidateSupersedes(id.String()); err != nil {
		t.Fatalf("valid uuidv7 failed: %v", err)
	}
	err = ValidateSupersedes("not-a-uuid")
	var ve *ValidationError
	if !errors.As(err, &ve) || err.Error() != `invalid supersedes id "not-a-uuid"` {
		t.Fatalf("err = %v, want invalid supersedes id", err)
	}
}

func TestAppendRequestValidate(t *testing.T) {
	req := AppendRequest{
		RepoID:  projectid.GlobalRepoID,
		Type:    EventDecision,
		Content: "  Prefer table-driven tests  ",
		Tags:    []string{"Testing", "go"},
	}
	content, tags, err := req.Validate()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if content != "Prefer table-driven tests" || !reflect.DeepEqual(tags, []string{"go", "testing"}) {
		t.Fatalf("got content=%q tags=%v", content, tags)
	}

	bad := req
	bad.RepoID = "../escape"
	if _, _, err := bad.Validate(); err == nil {
		t.Fatalf("expected error for invalid repo_id")
	}
}
