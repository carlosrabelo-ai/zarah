package index

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func isBareFTSOperator(tok string) bool {
	switch tok {
	case "AND", "OR", "NOT", "NEAR":
		return true
	default:
		return false
	}
}

// SanitizeFTSQuery converts arbitrary user or agent input into a safe FTS5
// MATCH query consisting of double-quoted terms (with optional trailing prefix
// wildcard when the base term has at least 2 runes). Returns "" when no valid
// terms remain.
func SanitizeFTSQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}

	terms := make([]string, 0, len(fields))
	for _, tok := range fields {
		if isBareFTSOperator(tok) {
			continue
		}

		hasPrefix := strings.HasSuffix(tok, "*")
		base := strings.TrimRight(tok, "*")

		subs := strings.FieldsFunc(base, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
		for i, sub := range subs {
			if sub == "" {
				continue
			}
			escaped := strings.ReplaceAll(sub, `"`, `""`)
			term := `"` + escaped + `"`
			if hasPrefix && i == len(subs)-1 && utf8.RuneCountInString(sub) >= 2 {
				term += "*"
			}
			terms = append(terms, term)
		}
	}

	if len(terms) == 0 {
		return ""
	}
	return strings.Join(terms, " ")
}
