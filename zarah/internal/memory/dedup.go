package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const defaultDedupThreshold = 0.85

func isASCIIPunct(r rune) bool {
	return r < 128 && unicode.IsPunct(r)
}

// Canonicalize lowercases text, collapses Unicode whitespace to single ASCII spaces,
// and trims leading/trailing ASCII punctuation and whitespace.
func Canonicalize(text string) string {
	collapsed := collapseSingleLine(strings.ToLower(text))
	return strings.TrimFunc(collapsed, func(r rune) bool {
		return unicode.IsSpace(r) || isASCIIPunct(r)
	})
}

// ComputeContentHash returns lowercase hex SHA-256 of "<type>\x00<canonical content>".
func ComputeContentHash(eventType EventType, text string) string {
	h := sha256.New()
	h.Write([]byte(eventType))
	h.Write([]byte{0})
	h.Write([]byte(Canonicalize(text)))
	return hex.EncodeToString(h.Sum(nil))
}

// Tokenize splits Canonicalize(text) on non-letter/non-digit Unicode runes and
// drops tokens shorter than 2 runes.
func Tokenize(text string) map[string]struct{} {
	canon := Canonicalize(text)
	parts := strings.FieldsFunc(canon, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	tokens := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		if utf8.RuneCountInString(p) < 2 {
			continue
		}
		tokens[p] = struct{}{}
	}
	return tokens
}

// Jaccard computes the Jaccard similarity coefficient between two token sets.
func Jaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 0.0
	}
	intersection := 0
	for k := range a {
		if _, ok := b[k]; ok {
			intersection++
		}
	}
	union := len(a) + len(b) - intersection
	if union == 0 {
		return 0.0
	}
	return float64(intersection) / float64(union)
}

func removeFromSlice(items []StateItem, id string) ([]StateItem, bool) {
	for i := range items {
		if items[i].ID == id {
			return append(items[:i], items[i+1:]...), true
		}
	}
	return items, false
}

// RemoveItemByID removes the first active item matching id across all state sections.
func RemoveItemByID(doc *StateDoc, id string) bool {
	if id == "" {
		return false
	}
	var removed bool
	doc.Decisions, removed = removeFromSlice(doc.Decisions, id)
	if removed {
		return true
	}
	doc.CurrentAndNext, removed = removeFromSlice(doc.CurrentAndNext, id)
	if removed {
		return true
	}
	doc.DeadEnds, removed = removeFromSlice(doc.DeadEnds, id)
	return removed
}

func sectionForType(doc *StateDoc, t EventType) *[]StateItem {
	switch t {
	case EventDecision:
		return &doc.Decisions
	case EventDeadEnd:
		return &doc.DeadEnds
	default:
		return &doc.CurrentAndNext
	}
}

// ApplyEventToState folds ev into doc using Supersedes replacement, exact hash
// deduplication, and Jaccard lexical deduplication against active items of the
// same EventType. Returns (true, matchedID) when deduplicated.
func ApplyEventToState(doc *StateDoc, ev Event, threshold float64) (bool, string) {
	if threshold <= 0 {
		threshold = defaultDedupThreshold
	}
	if ev.Supersedes != "" {
		RemoveItemByID(doc, ev.Supersedes)
	}
	if ev.Type == EventRetract {
		return false, ""
	}

	evHash := ev.ContentHash
	if evHash == "" {
		evHash = ComputeContentHash(ev.Type, ev.Content)
	}
	evTS := ev.Timestamp.UTC().Format(time.RFC3339)
	evTokens := Tokenize(ev.Content)

	target := sectionForType(doc, ev.Type)
	for i := range *target {
		item := &(*target)[i]
		if item.Type != ev.Type {
			continue
		}
		itemHash := item.ContentHash
		if itemHash == "" {
			itemHash = ComputeContentHash(item.Type, item.Content)
		}
		if itemHash == evHash {
			return true, item.ID
		}
		if Jaccard(Tokenize(item.Content), evTokens) >= threshold {
			return true, item.ID
		}
	}

	*target = append(*target, StateItem{
		ID:          ev.ID.String(),
		Timestamp:   evTS,
		Type:        ev.Type,
		Content:     collapseSingleLine(ev.Content),
		Tags:        ev.Tags,
		ContentHash: evHash,
		ExpiresAt:   ev.ExpiresAt,
	})
	return false, ""
}
