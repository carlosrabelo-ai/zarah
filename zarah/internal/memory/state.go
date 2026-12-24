package memory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

const (
	headingDecisions = "## Active Decisions"
	headingCurrent   = "## Current State & Next Steps"
	headingDeadEnds  = "## Dead Ends / Do Not Retry"
	emptySectionLine = "_None._"
)

var (
	stateItemPattern = regexp.MustCompile(`^- \[([^\]]+)\] \[(DECISION|WIP|NEXT|FAILED)\] \(id:([^)]+)\) (.+)$`)
	trailingTagsRe   = regexp.MustCompile(` \[tags:([a-z0-9._,-]+)\]$`)
)

func collapseSingleLine(text string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range strings.TrimSpace(text) {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		b.WriteRune(r)
		inSpace = false
	}
	return b.String()
}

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

func stateTagForType(t EventType) string {
	if t == EventDeadEnd {
		return "FAILED"
	}
	return string(t)
}

func typeForStateTag(tag string) (EventType, error) {
	switch tag {
	case "DECISION":
		return EventDecision, nil
	case "WIP":
		return EventWIP, nil
	case "NEXT":
		return EventNext, nil
	case "FAILED":
		return EventDeadEnd, nil
	default:
		return "", fmt.Errorf("unknown state item tag %q", tag)
	}
}

// ComputeCounts returns active counts per event type in doc.
func ComputeCounts(doc StateDoc) StateCounts {
	counts := StateCounts{
		Decisions: len(doc.Decisions),
		DeadEnds:  len(doc.DeadEnds),
	}
	for _, item := range doc.CurrentAndNext {
		switch item.Type {
		case EventWIP:
			counts.WIP++
		case EventNext:
			counts.Next++
		}
	}
	return counts
}

func sortItems(items []StateItem) []StateItem {
	out := make([]StateItem, len(items))
	copy(out, items)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Timestamp != out[j].Timestamp {
			return out[i].Timestamp < out[j].Timestamp
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func writeSection(b *strings.Builder, heading string, items []StateItem) {
	b.WriteString(heading)
	b.WriteString("\n\n")
	if len(items) == 0 {
		b.WriteString(emptySectionLine)
		b.WriteByte('\n')
		return
	}
	for _, item := range sortItems(items) {
		b.WriteString("- [")
		b.WriteString(item.Timestamp)
		b.WriteString("] [")
		b.WriteString(stateTagForType(item.Type))
		b.WriteString("] (id:")
		b.WriteString(item.ID)
		b.WriteString(") ")
		b.WriteString(collapseSingleLine(item.Content))
		if len(item.Tags) > 0 {
			b.WriteString(" [tags:")
			b.WriteString(strings.Join(item.Tags, ","))
			b.WriteByte(']')
		}
		b.WriteByte('\n')
	}
}

// RenderState serializes a StateDoc deterministically into YAML frontmatter + Markdown.
func RenderState(doc StateDoc) ([]byte, error) {
	fm := doc.Frontmatter
	if fm.SchemaVersion == 0 {
		fm.SchemaVersion = SchemaVersion
	}
	fm.Counts = ComputeCounts(doc)

	fmBytes, err := yaml.Marshal(fm)
	if err != nil {
		return nil, fmt.Errorf("encode state frontmatter: %w", err)
	}

	var b strings.Builder
	b.WriteString("---\n")
	b.Write(fmBytes)
	b.WriteString("---\n\n")
	writeSection(&b, headingDecisions, doc.Decisions)
	b.WriteByte('\n')
	writeSection(&b, headingCurrent, doc.CurrentAndNext)
	b.WriteByte('\n')
	writeSection(&b, headingDeadEnds, doc.DeadEnds)
	return []byte(b.String()), nil
}

func splitFrontmatter(data []byte) (fm []byte, body string, err error) {
	const delim = "---\n"
	if !bytes.HasPrefix(data, []byte(delim)) {
		return nil, "", fmt.Errorf("state.md missing opening YAML frontmatter delimiter")
	}
	rest := data[len(delim):]
	idx := bytes.Index(rest, []byte("\n---\n"))
	if idx < 0 {
		if bytes.HasPrefix(rest, []byte("---\n")) {
			return nil, string(rest[len("---\n"):]), nil
		}
		return nil, "", fmt.Errorf("state.md missing closing YAML frontmatter delimiter")
	}
	return rest[:idx+1], string(rest[idx+len("\n---\n"):]), nil
}

func parseStateItemLine(line string) (StateItem, error) {
	m := stateItemPattern.FindStringSubmatch(line)
	if m == nil {
		return StateItem{}, fmt.Errorf("malformed state.md item line: %q", line)
	}
	ts, tag, idStr, rest := m[1], m[2], m[3], m[4]
	evType, err := typeForStateTag(tag)
	if err != nil {
		return StateItem{}, err
	}
	if _, err := uuidv7.Parse(idStr); err != nil {
		return StateItem{}, fmt.Errorf("invalid item id in state.md: %w", err)
	}

	var tags []string
	content := rest
	if tm := trailingTagsRe.FindStringSubmatchIndex(rest); tm != nil {
		rawTags := strings.Split(rest[tm[2]:tm[3]], ",")
		tags, err = NormalizeTags(rawTags)
		if err != nil {
			return StateItem{}, fmt.Errorf("invalid tags in state.md: %w", err)
		}
		content = strings.TrimSpace(rest[:tm[0]])
	}

	return StateItem{
		ID:          idStr,
		Timestamp:   ts,
		Type:        evType,
		Content:     content,
		Tags:        tags,
		ContentHash: ComputeContentHash(evType, content),
		LastSeen:    ts,
	}, nil
}

// ParseState parses a state.md document back into a StateDoc.
func ParseState(data []byte) (StateDoc, error) {
	fmBytes, body, err := splitFrontmatter(data)
	if err != nil {
		return StateDoc{}, err
	}

	var doc StateDoc
	if len(bytes.TrimSpace(fmBytes)) > 0 {
		if err := yaml.Unmarshal(fmBytes, &doc.Frontmatter); err != nil {
			return StateDoc{}, fmt.Errorf("parse state.md frontmatter: %w", err)
		}
	}

	section := ""
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || line == emptySectionLine {
			continue
		}
		switch line {
		case headingDecisions, headingCurrent, headingDeadEnds:
			section = line
			continue
		}
		if section == "" {
			return StateDoc{}, fmt.Errorf("unexpected content before state.md section: %q", line)
		}
		item, err := parseStateItemLine(line)
		if err != nil {
			return StateDoc{}, err
		}
		switch section {
		case headingDecisions:
			doc.Decisions = append(doc.Decisions, item)
		case headingCurrent:
			doc.CurrentAndNext = append(doc.CurrentAndNext, item)
		case headingDeadEnds:
			doc.DeadEnds = append(doc.DeadEnds, item)
		}
	}
	return doc, nil
}
