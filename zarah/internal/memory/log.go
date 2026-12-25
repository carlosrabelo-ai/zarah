package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

const (
	logEventPrefix = "<!-- zarah:event "
	logEventSuffix = " -->"
)

// LogFileHeader returns the title line written when a daily log file is created.
func LogFileHeader(repoID string, date time.Time) string {
	return fmt.Sprintf("# %s — Log %s\n\n", repoID, date.UTC().Format("2006-01-02"))
}

// FormatLogEntry renders a single Event in append-only Markdown log format.
func FormatLogEntry(ev Event) string {
	ts := ev.Timestamp.UTC()
	idStr := ev.ID.String()
	hash := ev.ContentHash
	if hash == "" {
		hash = ComputeContentHash(ev.Type, ev.Content)
	}
	machineID := ev.MachineID
	if !IsValidMachineID(machineID) {
		machineID = "local"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%sid=%s ts=%s type=%s machine=%s hash=%s tags=%s supersedes=%s",
		logEventPrefix,
		idStr,
		ts.Format(time.RFC3339),
		ev.Type,
		machineID,
		hash,
		strings.Join(ev.Tags, ","),
		ev.Supersedes,
	)
	if ev.ExpiresAt != "" {
		fmt.Fprintf(&b, " expires=%s", ev.ExpiresAt)
	}
	b.WriteString(logEventSuffix)
	b.WriteByte('\n')
	fmt.Fprintf(&b, "### [%s] %s (%s)\n\n", ts.Format("15:04:05Z"), ev.Type, idStr[:8])
	b.WriteString(strings.TrimRight(ev.Content, "\n"))
	b.WriteString("\n\n---\n\n")
	return b.String()
}

// AppendLogEntry appends ev to logPath, writing the daily header if the file is new or empty.
func AppendLogEntry(logPath string, ev Event) error {
	dir := filepath.Dir(logPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir log dir %s: %w", dir, err)
	}

	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open log file %s: %w", logPath, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat log file %s: %w", logPath, err)
	}

	var buf strings.Builder
	if info.Size() == 0 {
		buf.WriteString(LogFileHeader(ev.RepoID, ev.Timestamp))
	}
	buf.WriteString(FormatLogEntry(ev))

	if _, err := f.WriteString(buf.String()); err != nil {
		return fmt.Errorf("write log entry to %s: %w", logPath, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync log file %s: %w", logPath, err)
	}
	return nil
}

func parseLogHeaderLine(line, repoID string) (Event, error) {
	if !strings.HasPrefix(line, logEventPrefix) || !strings.HasSuffix(line, logEventSuffix) {
		return Event{}, fmt.Errorf("malformed log event header: %q", line)
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(line, logEventPrefix), logEventSuffix)
	fields := make(map[string]string)
	for _, tok := range strings.Fields(inner) {
		k, v, ok := strings.Cut(tok, "=")
		if !ok {
			return Event{}, fmt.Errorf("malformed log header field %q", tok)
		}
		fields[k] = v
	}

	id, err := uuidv7.Parse(fields["id"])
	if err != nil {
		return Event{}, fmt.Errorf("invalid log event id: %w", err)
	}
	ts, err := time.Parse(time.RFC3339, fields["ts"])
	if err != nil {
		return Event{}, fmt.Errorf("invalid log event timestamp %q: %w", fields["ts"], err)
	}
	evType, err := ParseEventType(fields["type"])
	if err != nil {
		return Event{}, err
	}
	var tags []string
	if rawTags := fields["tags"]; rawTags != "" {
		tags, err = NormalizeTags(strings.Split(rawTags, ","))
		if err != nil {
			return Event{}, fmt.Errorf("invalid log event tags: %w", err)
		}
	}
	if err := ValidateSupersedes(fields["supersedes"]); err != nil {
		return Event{}, err
	}
	expiresAt, err := ValidateExpiresAt(fields["expires"])
	if err != nil {
		return Event{}, err
	}

	return Event{
		ID:          id,
		RepoID:      repoID,
		Type:        evType,
		Tags:        tags,
		Timestamp:   ts.UTC(),
		MachineID:   fields["machine"],
		ContentHash: fields["hash"],
		Supersedes:  fields["supersedes"],
		ExpiresAt:   expiresAt,
	}, nil
}

func extractLogBody(blockLines []string) string {
	start := 0
	if start < len(blockLines) && strings.HasPrefix(blockLines[start], "### [") {
		start++
	}
	if start < len(blockLines) && blockLines[start] == "" {
		start++
	}
	end := len(blockLines)
	for end > start && blockLines[end-1] == "" {
		end--
	}
	if end > start && blockLines[end-1] == "---" {
		end--
		for end > start && blockLines[end-1] == "" {
			end--
		}
	}
	return strings.Join(blockLines[start:end], "\n")
}

// ParseLogFile parses all delimited event blocks from a daily log file.
func ParseLogFile(data []byte, repoID string) ([]Event, error) {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	var events []Event

	for i := 0; i < len(lines); {
		if !strings.HasPrefix(lines[i], logEventPrefix) {
			i++
			continue
		}
		ev, err := parseLogHeaderLine(lines[i], repoID)
		if err != nil {
			return nil, err
		}
		i++
		blockStart := i
		for i < len(lines) {
			if strings.HasPrefix(lines[i], logEventPrefix) {
				if _, hErr := parseLogHeaderLine(lines[i], repoID); hErr == nil {
					break
				}
			}
			i++
		}
		ev.Content = extractLogBody(lines[blockStart:i])
		if ev.ContentHash == "" {
			ev.ContentHash = ComputeContentHash(ev.Type, ev.Content)
		}
		events = append(events, ev)
	}
	return events, nil
}
