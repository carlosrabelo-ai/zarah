package bootstrap

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

const (
	maxDocBytes      = 512
	maxAgentsHeading = 8
)

var (
	linkedBadgePattern = regexp.MustCompile(`\[!\[[^\]]*\]\([^)]*\)\]\([^)]*\)`)
	mdImagePattern     = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	htmlImgPattern     = regexp.MustCompile(`(?i)<img\b[^>]*>`)
)

func extractDocs(rootDir string) ([]SeedEvent, error) {
	var events []SeedEvent

	if data, ok, err := readFileBounded(filepath.Join(rootDir, "README.md"), maxReadBytes); err != nil {
		return nil, err
	} else if ok {
		if ev, hasEv := parseReadmeOverview(string(data)); hasEv {
			events = append(events, ev)
		}
	}

	if data, ok, err := readFileBounded(filepath.Join(rootDir, "AGENTS.md"), maxReadBytes); err != nil {
		return nil, err
	} else if ok {
		if ev, hasEv := parseAgentsHeadings(string(data)); hasEv {
			events = append(events, ev)
		}
	}

	return events, nil
}

func stripBadgesAndImages(line string) string {
	line = linkedBadgePattern.ReplaceAllString(line, "")
	line = mdImagePattern.ReplaceAllString(line, "")
	line = htmlImgPattern.ReplaceAllString(line, "")
	return strings.TrimSpace(line)
}

func parseReadmeOverview(text string) (SeedEvent, bool) {
	var title string
	var paraLines []string
	inFence := false
	inPara := false

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			if inPara {
				break
			}
			continue
		}
		if inFence {
			continue
		}
		if title == "" && strings.HasPrefix(line, "# ") {
			cand := strings.TrimSpace(strings.TrimPrefix(line, "# "))
			if cand != "" && !ContainsSecret(cand) {
				title = cand
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			if inPara {
				break
			}
			continue
		}
		cleaned := stripBadgesAndImages(line)
		if cleaned == "" {
			if inPara {
				break
			}
			continue
		}
		if ContainsSecret(cleaned) {
			continue
		}
		// Skip HTML wrapper-only lines around badges/images.
		if strings.HasPrefix(cleaned, "<p") || cleaned == "</p>" || strings.HasPrefix(cleaned, "<div") || cleaned == "</div>" {
			continue
		}
		inPara = true
		paraLines = append(paraLines, cleaned)
	}

	var summary string
	para := strings.Join(paraLines, " ")
	switch {
	case title != "" && para != "":
		summary = title + ": " + para
	case title != "":
		summary = title
	case para != "":
		summary = para
	default:
		return SeedEvent{}, false
	}

	summary = truncateUTF8Word(summary, maxDocBytes)
	if summary == "" {
		return SeedEvent{}, false
	}
	return SeedEvent{
		Type:    memory.EventDecision,
		Content: summary,
		Tags:    []string{"bootstrap", "overview"},
		Source:  "README.md",
	}, true
}

func parseAgentsHeadings(text string) (SeedEvent, bool) {
	var headings []string
	inFence := false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(line, "## ") {
			continue
		}
		h := strings.TrimSpace(strings.TrimPrefix(line, "## "))
		if h == "" || ContainsSecret(h) {
			continue
		}
		headings = append(headings, h)
		if len(headings) >= maxAgentsHeading {
			break
		}
	}
	if len(headings) == 0 {
		return SeedEvent{}, false
	}
	content := truncateUTF8Word("Repository conventions (AGENTS.md): "+strings.Join(headings, ", "), maxDocBytes)
	if content == "" {
		return SeedEvent{}, false
	}
	return SeedEvent{
		Type:    memory.EventDecision,
		Content: content,
		Tags:    []string{"bootstrap", "conventions"},
		Source:  "AGENTS.md",
	}, true
}
