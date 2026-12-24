package memory

import (
	"math"
	"testing"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

func TestCanonicalizeAndHash(t *testing.T) {
	a := Canonicalize("  Use Go!\n\tStatic   Binary... ")
	b := Canonicalize("use go! static binary")
	if a != b {
		t.Fatalf("canonical mismatch: %q vs %q", a, b)
	}

	h1 := ComputeContentHash(EventDecision, "  Use Go!\n\tStatic   Binary... ")
	h2 := ComputeContentHash(EventDecision, "use go! static binary")
	h3 := ComputeContentHash(EventNext, "use go! static binary")
	if h1 != h2 || len(h1) != 64 {
		t.Fatalf("expected identical 64-hex hash: %q vs %q", h1, h2)
	}
	if h1 == h3 {
		t.Fatalf("expected different hashes for different event types")
	}
}

func TestJaccardSimilarity(t *testing.T) {
	if got := Jaccard(nil, nil); got != 0.0 {
		t.Fatalf("empty Jaccard = %v, want 0.0", got)
	}
	a := Tokenize("a use Go sqlite FTS5 index!")
	b := Tokenize("use go sqlite fts5 index")
	if _, ok := a["a"]; ok {
		t.Fatalf("expected 1-rune token 'a' to be dropped")
	}
	if got := Jaccard(a, b); math.Abs(got-1.0) > 1e-9 {
		t.Fatalf("identical Jaccard = %v, want 1.0", got)
	}

	c := Tokenize("alpha beta gamma delta")
	d := Tokenize("alpha beta gamma epsilon")
	if got := Jaccard(c, d); math.Abs(got-0.6) > 1e-9 {
		t.Fatalf("partial Jaccard = %v, want 0.6", got)
	}

	u := Tokenize("ação café programação")
	if _, ok := u["ação"]; !ok {
		t.Fatalf("expected Unicode token 'ação' to be preserved: %v", u)
	}
}

func TestDedupExactAndLexical(t *testing.T) {
	id1, _ := uuidv7.Parse("0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f")
	id2, _ := uuidv7.Parse("0194b8c3-7f1a-7000-8000-1a2b3c4d5e70")
	id3, _ := uuidv7.Parse("0194b8c4-7f1a-7000-8000-1a2b3c4d5e71")
	id4, _ := uuidv7.Parse("0194b8c5-7f1a-7000-8000-1a2b3c4d5e72")
	id5, _ := uuidv7.Parse("0194b8c6-7f1a-7000-8000-1a2b3c4d5e73")

	t1 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	t3 := t2.Add(time.Minute)

	var doc StateDoc
	dedup, matched := ApplyEventToState(&doc, Event{
		ID:        id1,
		Type:      EventDecision,
		Content:   "Use pure Go sqlite fts5 driver modernc for static linux builds.",
		Timestamp: t1,
	}, 0.85)
	if dedup || matched != "" || len(doc.Decisions) != 1 {
		t.Fatalf("initial insert failed: dedup=%v matched=%q count=%d", dedup, matched, len(doc.Decisions))
	}

	// Exact canonical match.
	dedup, matched = ApplyEventToState(&doc, Event{
		ID:        id2,
		Type:      EventDecision,
		Content:   "  use pure go sqlite fts5 driver modernc for static linux builds! ",
		Timestamp: t2,
	}, 0.85)
	if !dedup || matched != id1.String() || doc.Decisions[0].LastSeen != t2.Format(time.RFC3339) {
		t.Fatalf("exact dedup failed: dedup=%v matched=%q lastSeen=%q", dedup, matched, doc.Decisions[0].LastSeen)
	}

	// Lexical Jaccard >= 0.85 match (9 shared of 10 unique tokens = 0.9).
	dedup, matched = ApplyEventToState(&doc, Event{
		ID:        id3,
		Type:      EventDecision,
		Content:   "Use pure Go sqlite fts5 driver modernc for static builds.",
		Timestamp: t3,
	}, 0.85)
	if !dedup || matched != id1.String() || doc.Decisions[0].LastSeen != t3.Format(time.RFC3339) {
		t.Fatalf("lexical dedup failed: dedup=%v matched=%q", dedup, matched)
	}

	// Same text under different EventType must NOT deduplicate.
	dedup, _ = ApplyEventToState(&doc, Event{
		ID:        id4,
		Type:      EventNext,
		Content:   "Use pure Go sqlite fts5 driver modernc for static linux builds.",
		Timestamp: t3,
	}, 0.85)
	if dedup || len(doc.CurrentAndNext) != 1 {
		t.Fatalf("different EventType should not deduplicate")
	}

	// Dissimilar decision is inserted.
	dedup, _ = ApplyEventToState(&doc, Event{
		ID:        id5,
		Type:      EventDecision,
		Content:   "Enforce strict privacy boundary discarding raw agent transcripts.",
		Timestamp: t3,
	}, 0.85)
	if dedup || len(doc.Decisions) != 2 {
		t.Fatalf("distinct decision should be appended")
	}
}

func TestSupersedesReplacesTarget(t *testing.T) {
	id1, _ := uuidv7.Parse("0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f")
	id2, _ := uuidv7.Parse("0194b8c3-7f1a-7000-8000-1a2b3c4d5e70")
	t1 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	var doc StateDoc
	ApplyEventToState(&doc, Event{
		ID:        id1,
		Type:      EventDecision,
		Content:   "Use pure Go sqlite fts5 driver modernc for static linux builds.",
		Timestamp: t1,
	}, 0.85)

	dedup, matched := ApplyEventToState(&doc, Event{
		ID:         id2,
		Type:       EventDecision,
		Content:    "Use pure Go sqlite fts5 driver modernc for static builds.",
		Timestamp:  t1.Add(time.Hour),
		Supersedes: id1.String(),
	}, 0.85)
	if dedup || matched != "" {
		t.Fatalf("supersede should replace rather than dedup: dedup=%v matched=%q", dedup, matched)
	}
	if len(doc.Decisions) != 1 || doc.Decisions[0].ID != id2.String() {
		t.Fatalf("expected only replacement item %s, got %+v", id2, doc.Decisions)
	}
}
