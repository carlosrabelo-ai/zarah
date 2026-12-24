package uuidv7

import (
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func TestUUIDv7RFC9562Layout(t *testing.T) {
	fixed := time.Date(2026, 12, 24, 10, 30, 45, 123*int(time.Millisecond), time.UTC)
	gen := NewGenerator(func() time.Time { return fixed }, rand.Reader)

	id, err := gen.Next()
	if err != nil {
		t.Fatalf("Next() failed: %v", err)
	}
	if id.IsZero() || !Zero.IsZero() {
		t.Fatalf("IsZero() invariant violated")
	}

	version := (id[6] >> 4) & 0x0F
	variant := (id[8] >> 6) & 0x03
	if version != 7 {
		t.Fatalf("version nibble = %d, want 7", version)
	}
	if variant != 0x02 {
		t.Fatalf("variant bits = %02b, want 10", variant)
	}

	str := id.String()
	if len(str) != 36 || str != strings.ToLower(str) {
		t.Fatalf("String() = %q, want 36-char lowercase", str)
	}
	if str[8] != '-' || str[13] != '-' || str[18] != '-' || str[23] != '-' {
		t.Fatalf("String() bad hyphen layout: %q", str)
	}
	if got := id.Time(); !got.Equal(fixed) {
		t.Fatalf("Time() = %v, want %v", got, fixed)
	}

	parsed, err := Parse(strings.ToUpper(str))
	if err != nil {
		t.Fatalf("Parse(uppercase) failed: %v", err)
	}
	if Compare(id, parsed) != 0 || parsed.String() != str {
		t.Fatalf("round-trip mismatch: %s vs %s", id, parsed)
	}

	pkgID, err := New()
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	if pkgID.IsZero() {
		t.Fatalf("New() returned zero ID")
	}
}

func TestUUIDv7SameMillisecondMonotonic(t *testing.T) {
	fixed := time.Date(2026, 12, 24, 12, 0, 0, 500*int(time.Millisecond), time.UTC)
	gen := NewGenerator(func() time.Time { return fixed }, rand.Reader)

	const total = 5000
	prev, err := gen.Next()
	if err != nil {
		t.Fatalf("first Next() failed: %v", err)
	}

	sawOverflowAdvance := false
	for i := 1; i < total; i++ {
		cur, err := gen.Next()
		if err != nil {
			t.Fatalf("Next() #%d failed: %v", i, err)
		}
		if Compare(prev, cur) >= 0 {
			t.Fatalf("Compare not strictly ascending at #%d: %s >= %s", i, prev, cur)
		}
		if prev.String() >= cur.String() {
			t.Fatalf("String() not strictly ascending at #%d: %s >= %s", i, prev, cur)
		}
		if cur.Time().After(fixed) {
			sawOverflowAdvance = true
		}
		prev = cur
	}
	if !sawOverflowAdvance {
		t.Fatalf("expected 5000 same-ms IDs to trigger sequence overflow ms advance")
	}
}

func TestUUIDv7ParseRejectsInvalid(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"too short", "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6"},
		{"too long", "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f0"},
		{"bad hyphen pos", "0194b8c27-f1a-7000-8000-1a2b3c4d5e6f"},
		{"non hex", "0194b8c2-7f1a-7000-8000-1a2b3c4d5ezz"},
		{"wrong version 4", "0194b8c2-7f1a-4000-8000-1a2b3c4d5e6f"},
		{"wrong variant 00", "0194b8c2-7f1a-7000-0000-1a2b3c4d5e6f"},
		{"wrong variant 11", "0194b8c2-7f1a-7000-c000-1a2b3c4d5e6f"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.in)
			want := `invalid uuidv7 "` + tc.in + `"`
			if err == nil || err.Error() != want {
				t.Fatalf("Parse(%q) err = %v, want %q", tc.in, err, want)
			}
		})
	}
}
