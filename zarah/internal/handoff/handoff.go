package handoff

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
	"github.com/carlosrabelo/zarah/zarah/internal/bootstrap"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
)

const (
	SchemaVersion   = 1
	MaxTokens       = 400
	MaxBytes        = 1600
	MaxModifiedList = 15
	DefaultTTLHrs   = 72
	MinTTLHrs       = 1
	MaxTTLHrs       = 720
	MaxFieldBytes   = 512
)

// HandoffDoc represents a bounded single-slot cross-agent handoff document.
type HandoffDoc struct {
	SchemaVersion   int      `yaml:"schema_version" json:"schema_version"`
	RepoID          string   `yaml:"repo_id" json:"repo_id"`
	FromAgent       string   `yaml:"from_agent" json:"from_agent"`
	CreatedAt       string   `yaml:"created_at" json:"created_at"`
	ExpiresAt       string   `yaml:"expires_at" json:"expires_at"`
	Branch          string   `yaml:"branch,omitempty" json:"branch,omitempty"`
	DirtyFilesCount int      `yaml:"dirty_files_count" json:"dirty_files_count"`
	Consumed        bool     `yaml:"consumed" json:"consumed"`
	Summary         string   `yaml:"-" json:"summary"`
	ModifiedFiles   []string `yaml:"-" json:"modified_files,omitempty"`
	NextStep        string   `yaml:"-" json:"next_step"`
}

// CaptureOptions configures Capture.
type CaptureOptions struct {
	DataDir   string
	RepoID    string
	RootDir   string
	FromAgent string
	Summary   string
	NextStep  string
	TTLHours  int
	Now       time.Time
}

// Path returns the filesystem path to projects/<repo-id>/handoff.md.
func Path(store *memory.Store, repoID string) string {
	return filepath.Join(store.ProjectDir(repoID), "handoff.md")
}

func renderRaw(doc HandoffDoc) ([]byte, error) {
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = SchemaVersion
	}
	fm, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal handoff frontmatter: %w", err)
	}
	var b strings.Builder
	b.WriteString("---\n")
	b.Write(fm)
	b.WriteString("---\n\n## Current Task\n\n")
	b.WriteString(strings.TrimSpace(doc.Summary))
	b.WriteString("\n\n## Modified Files\n\n")
	if len(doc.ModifiedFiles) == 0 {
		b.WriteString("_None._\n")
	} else {
		for _, f := range doc.ModifiedFiles {
			b.WriteString("- ")
			b.WriteString(strings.TrimSpace(f))
			b.WriteByte('\n')
		}
	}
	b.WriteString("\n## Next Immediate Action\n\n")
	b.WriteString(strings.TrimSpace(doc.NextStep))
	b.WriteByte('\n')
	return []byte(b.String()), nil
}

func truncateRuneEllipsis(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 3 {
		return ""
	}
	limit := maxBytes - 3
	cut := 0
	for i, r := range s {
		next := i + utf8.RuneLen(r)
		if next > limit {
			break
		}
		cut = next
	}
	return strings.TrimRight(s[:cut], " \t\n") + "..."
}

// Render encodes doc into handoff.md format bounded to MaxBytes (400 tokens).
// Truncation priority: drop trailing ModifiedFiles, then truncate Summary, then NextStep.
func Render(doc HandoffDoc) ([]byte, error) {
	if doc.ModifiedFiles != nil {
		cp := make([]string, len(doc.ModifiedFiles))
		copy(cp, doc.ModifiedFiles)
		doc.ModifiedFiles = cp
	}
	out, err := renderRaw(doc)
	if err != nil {
		return nil, err
	}
	for len(out) > MaxBytes && len(doc.ModifiedFiles) > 0 {
		doc.ModifiedFiles = doc.ModifiedFiles[:len(doc.ModifiedFiles)-1]
		out, err = renderRaw(doc)
		if err != nil {
			return nil, err
		}
	}
	if len(out) > MaxBytes && doc.Summary != "" {
		excess := len(out) - MaxBytes
		target := len(doc.Summary) - excess
		if target < 0 {
			target = 0
		}
		doc.Summary = truncateRuneEllipsis(doc.Summary, target)
		out, err = renderRaw(doc)
		if err != nil {
			return nil, err
		}
		for len(out) > MaxBytes && len(doc.Summary) > 0 {
			nextLen := len(doc.Summary) - 16
			if nextLen < 0 {
				nextLen = 0
			}
			doc.Summary = truncateRuneEllipsis(strings.TrimSuffix(doc.Summary, "..."), nextLen)
			out, err = renderRaw(doc)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(out) > MaxBytes && doc.NextStep != "" {
		excess := len(out) - MaxBytes
		target := len(doc.NextStep) - excess
		if target < 0 {
			target = 0
		}
		doc.NextStep = truncateRuneEllipsis(doc.NextStep, target)
		out, err = renderRaw(doc)
		if err != nil {
			return nil, err
		}
		for len(out) > MaxBytes && len(doc.NextStep) > 0 {
			nextLen := len(doc.NextStep) - 16
			if nextLen < 0 {
				nextLen = 0
			}
			doc.NextStep = truncateRuneEllipsis(strings.TrimSuffix(doc.NextStep, "..."), nextLen)
			out, err = renderRaw(doc)
			if err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// Parse decodes raw handoff.md content back into a HandoffDoc.
func Parse(data []byte) (HandoffDoc, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return HandoffDoc{}, errors.New("missing YAML frontmatter start delimiter")
	}
	rest := text[4:]
	endIdx := strings.Index(rest, "\n---\n")
	if endIdx < 0 {
		return HandoffDoc{}, errors.New("missing YAML frontmatter end delimiter")
	}
	var doc HandoffDoc
	if err := yaml.Unmarshal([]byte(rest[:endIdx]), &doc); err != nil {
		return HandoffDoc{}, fmt.Errorf("parse handoff frontmatter: %w", err)
	}
	body := rest[endIdx+5:]
	section := ""
	var summaryLines, nextLines []string
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		switch trimmed {
		case "## Current Task":
			section = "summary"
			continue
		case "## Modified Files":
			section = "files"
			continue
		case "## Next Immediate Action":
			section = "next"
			continue
		}
		switch section {
		case "summary":
			summaryLines = append(summaryLines, line)
		case "files":
			if strings.HasPrefix(trimmed, "- ") {
				doc.ModifiedFiles = append(doc.ModifiedFiles, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
			}
		case "next":
			nextLines = append(nextLines, line)
		}
	}
	doc.Summary = strings.TrimSpace(strings.Join(summaryLines, "\n"))
	doc.NextStep = strings.TrimSpace(strings.Join(nextLines, "\n"))
	return doc, nil
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := 0
	for i, r := range s {
		next := i + utf8.RuneLen(r)
		if next > maxBytes {
			break
		}
		cut = next
	}
	return s[:cut]
}

func sanitizeHeaderValue(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "-->", " ")
	return strings.Join(strings.Fields(s), " ")
}

// FormatContextBlock wraps a rendered handoff document in injection markers.
func FormatContextBlock(doc HandoffDoc) string {
	raw, err := Render(doc)
	if err != nil {
		return ""
	}
	body := strings.TrimRight(string(raw), "\n")
	return fmt.Sprintf("<!-- zarah:handoff from=%s branch=%s created=%s -->\n%s\n<!-- /zarah:handoff -->",
		sanitizeHeaderValue(doc.FromAgent),
		sanitizeHeaderValue(doc.Branch),
		sanitizeHeaderValue(doc.CreatedAt),
		body)
}

func runGitReadOnly(rootDir string, args ...string) (string, error) {
	cmdArgs := append([]string{"-C", rootDir}, args...)
	cmd := exec.Command("git", cmdArgs...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}

// GitSnapshot reads only the current branch name and modified file paths.
// It never reads diffs or file contents.
func GitSnapshot(rootDir string) (branch string, files []string, totalDirty int) {
	if strings.TrimSpace(rootDir) == "" {
		return "", nil, 0
	}
	if out, err := runGitReadOnly(rootDir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		b := strings.TrimSpace(out)
		if b != "" && b != "HEAD" {
			branch = b
		}
	}
	out, err := runGitReadOnly(rootDir, "status", "--porcelain")
	if err != nil {
		return branch, nil, 0
	}
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 4 {
			continue
		}
		pathPart := strings.TrimSpace(line[3:])
		if idx := strings.Index(pathPart, " -> "); idx >= 0 {
			pathPart = strings.TrimSpace(pathPart[idx+4:])
		}
		pathPart = strings.Trim(pathPart, `"`)
		if pathPart == "" {
			continue
		}
		totalDirty++
		if len(files) < MaxModifiedList {
			files = append(files, pathPart)
		}
	}
	return branch, files, totalDirty
}

// WriteAtomic renders doc and atomically replaces projects/<repo-id>/handoff.md.
// Callers must hold store.WithLock(doc.RepoID, ...) or accept single-writer safety.
func WriteAtomic(store *memory.Store, doc HandoffDoc) error {
	if !projectid.IsValidRepoID(doc.RepoID) {
		return fmt.Errorf("invalid repo_id %q", doc.RepoID)
	}
	rendered, err := Render(doc)
	if err != nil {
		return err
	}
	return atomicfile.Write(Path(store, doc.RepoID), rendered, 0o644)
}

// ValidationError reports invalid handoff input or capture options.
type ValidationError struct {
	Msg string
}

func (e *ValidationError) Error() string {
	return e.Msg
}

func validationErrf(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

func validateCaptureOptions(opts *CaptureOptions) error {
	if !projectid.IsValidRepoID(opts.RepoID) {
		return validationErrf("invalid repo_id %q", opts.RepoID)
	}
	if opts.TTLHours == 0 {
		opts.TTLHours = DefaultTTLHrs
	}
	if opts.TTLHours < MinTTLHrs || opts.TTLHours > MaxTTLHrs {
		return validationErrf("invalid ttl_hours %d: must be between %d and %d", opts.TTLHours, MinTTLHrs, MaxTTLHrs)
	}
	opts.Summary = strings.TrimSpace(opts.Summary)
	opts.NextStep = strings.TrimSpace(opts.NextStep)
	if len(opts.Summary) > MaxFieldBytes {
		return validationErrf("summary exceeds maximum length of %d bytes", MaxFieldBytes)
	}
	if len(opts.NextStep) > MaxFieldBytes {
		return validationErrf("next_step exceeds maximum length of %d bytes", MaxFieldBytes)
	}
	if bootstrap.ContainsSecret(opts.Summary) {
		return validationErrf("summary contains forbidden secret pattern")
	}
	if bootstrap.ContainsSecret(opts.NextStep) {
		return validationErrf("next_step contains forbidden secret pattern")
	}
	opts.FromAgent = strings.TrimSpace(opts.FromAgent)
	if opts.FromAgent == "" {
		opts.FromAgent = "unknown"
	}
	if len(opts.FromAgent) > 64 {
		opts.FromAgent = truncateUTF8Bytes(opts.FromAgent, 64)
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now().UTC()
	} else {
		opts.Now = opts.Now.UTC()
	}
	return nil
}

func latestItems(doc memory.StateDoc) (latestWIP, latestNext string) {
	for _, it := range doc.CurrentAndNext {
		if it.Type == memory.EventWIP {
			latestWIP = it.Content
		} else if it.Type == memory.EventNext {
			latestNext = it.Content
		}
	}
	return latestWIP, latestNext
}

// Capture builds and atomically persists a new unconsumed handoff.md snapshot.
func Capture(store *memory.Store, opts CaptureOptions) (HandoffDoc, error) {
	if err := validateCaptureOptions(&opts); err != nil {
		return HandoffDoc{}, err
	}
	if store == nil {
		store = memory.NewStore(opts.DataDir, memory.DefaultCompactionConfig(), 0)
	}
	branch, files, dirtyCount := GitSnapshot(opts.RootDir)

	var doc HandoffDoc
	err := store.WithLock(opts.RepoID, func() error {
		summary := opts.Summary
		nextStep := opts.NextStep
		if summary == "" || nextStep == "" {
			stateDoc, exists, err := store.LoadState(opts.RepoID)
			if err != nil {
				return err
			}
			if exists {
				w, n := latestItems(stateDoc)
				if summary == "" && !bootstrap.ContainsSecret(w) {
					summary = w
				}
				if nextStep == "" && !bootstrap.ContainsSecret(n) {
					nextStep = n
				}
			}
		}
		doc = HandoffDoc{
			SchemaVersion:   SchemaVersion,
			RepoID:          opts.RepoID,
			FromAgent:       opts.FromAgent,
			CreatedAt:       opts.Now.Format(time.RFC3339),
			ExpiresAt:       opts.Now.Add(time.Duration(opts.TTLHours) * time.Hour).Format(time.RFC3339),
			Branch:          branch,
			DirtyFilesCount: dirtyCount,
			Consumed:        false,
			Summary:         summary,
			ModifiedFiles:   files,
			NextStep:        nextStep,
		}
		return WriteAtomic(store, doc)
	})
	if err != nil {
		return HandoffDoc{}, err
	}
	return doc, nil
}

// LoadUnlocked reads handoff.md without acquiring an advisory lock.
// Callers must already hold store.WithLock(repoID, ...).
func LoadUnlocked(store *memory.Store, repoID string) (HandoffDoc, bool, error) {
	return loadUnlocked(store, repoID)
}

func loadUnlocked(store *memory.Store, repoID string) (HandoffDoc, bool, error) {
	data, err := os.ReadFile(Path(store, repoID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return HandoffDoc{}, false, nil
		}
		return HandoffDoc{}, false, fmt.Errorf("read handoff.md: %w", err)
	}
	doc, err := Parse(data)
	if err != nil {
		return HandoffDoc{}, false, err
	}
	return doc, true, nil
}

// Load reads handoff.md non-destructively under an advisory lock.
// Returns (zero, false, nil) without creating directories when handoff.md is absent.
func Load(store *memory.Store, repoID string) (HandoffDoc, bool, error) {
	if !projectid.IsValidRepoID(repoID) {
		return HandoffDoc{}, false, fmt.Errorf("invalid repo_id %q", repoID)
	}
	if _, err := os.Stat(Path(store, repoID)); errors.Is(err, os.ErrNotExist) {
		return HandoffDoc{}, false, nil
	}
	var doc HandoffDoc
	var ok bool
	err := store.WithLock(repoID, func() error {
		var loadErr error
		doc, ok, loadErr = loadUnlocked(store, repoID)
		return loadErr
	})
	return doc, ok, err
}

// Consume atomically marks an unconsumed, unexpired handoff as consumed and returns it.
// Returns (zero, false, nil) without creating directories when handoff.md is absent.
func Consume(store *memory.Store, repoID string, now time.Time) (HandoffDoc, bool, error) {
	if !projectid.IsValidRepoID(repoID) {
		return HandoffDoc{}, false, fmt.Errorf("invalid repo_id %q", repoID)
	}
	if _, err := os.Stat(Path(store, repoID)); errors.Is(err, os.ErrNotExist) {
		return HandoffDoc{}, false, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	var doc HandoffDoc
	var consumed bool
	err := store.WithLock(repoID, func() error {
		loaded, ok, err := loadUnlocked(store, repoID)
		if err != nil || !ok || loaded.Consumed {
			return err
		}
		exp, err := time.Parse(time.RFC3339, loaded.ExpiresAt)
		if err != nil || now.After(exp) {
			return nil
		}
		loaded.Consumed = true
		if err := WriteAtomic(store, loaded); err != nil {
			return err
		}
		doc = loaded
		consumed = true
		return nil
	})
	return doc, consumed, err
}

// Clear removes projects/<repo-id>/handoff.md if present without creating directories.
func Clear(store *memory.Store, repoID string) error {
	if !projectid.IsValidRepoID(repoID) {
		return fmt.Errorf("invalid repo_id %q", repoID)
	}
	if _, err := os.Stat(Path(store, repoID)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return store.WithLock(repoID, func() error {
		err := os.Remove(Path(store, repoID))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	})
}
