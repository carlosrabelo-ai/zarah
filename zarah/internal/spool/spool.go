package spool

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SpoolEntry pairs a pending spool file path with its decoded event.
type SpoolEntry struct {
	Path  string
	Event SpoolEvent
}

// Status summarizes the contents of the offline spool queue.
type Status struct {
	Pending  int    `json:"pending"`
	Corrupt  int    `json:"corrupt"`
	Rejected int    `json:"rejected"`
	OldestID string `json:"oldest_id,omitempty"`
	NewestID string `json:"newest_id,omitempty"`
}

// Queue manages <data-dir>/spool/<uuidv7>.json plus corrupt/ and rejected/ subdirectories.
type Queue struct {
	dir string
}

// NewQueue returns a Queue rooted at <data-dir>/spool.
func NewQueue(dataDir string) *Queue {
	return &Queue{dir: filepath.Join(dataDir, "spool")}
}

// Dir returns the spool directory path.
func (q *Queue) Dir() string {
	return q.dir
}

func (q *Queue) corruptDir() string  { return filepath.Join(q.dir, "corrupt") }
func (q *Queue) rejectedDir() string { return filepath.Join(q.dir, "rejected") }

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open dir %s: %w", dir, err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync dir %s: %w", dir, err)
	}
	return nil
}

func writeFileAtomic(dir, targetPath string, data []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".spool-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", targetPath, err)
	}
	cleanup = false
	return syncDir(dir)
}

// Enqueue validates e and writes it atomically to <data-dir>/spool/<event_id>.json.
func (q *Queue) Enqueue(e SpoolEvent) (string, error) {
	if err := ValidateEvent(e); err != nil {
		return "", err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return "", fmt.Errorf("marshal spool event: %w", err)
	}
	if len(data) > MaxEventBytes {
		return "", fmt.Errorf("spool event exceeds maximum size of %d bytes", MaxEventBytes)
	}
	target := filepath.Join(q.dir, e.EventID+".json")
	if err := writeFileAtomic(q.dir, target, data); err != nil {
		return "", err
	}
	return target, nil
}

func (q *Queue) quarantine(srcPath, name string) error {
	cDir := q.corruptDir()
	if err := os.MkdirAll(cDir, 0o755); err != nil {
		return fmt.Errorf("create corrupt dir: %w", err)
	}
	dst := filepath.Join(cDir, name)
	if err := os.Rename(srcPath, dst); err != nil {
		return fmt.Errorf("quarantine corrupt file %s: %w", name, err)
	}
	return syncDir(cDir)
}

// List returns valid pending spool entries sorted lexicographically by filename
// (UUIDv7 chronological order), moving unparseable or invalid JSON files to corrupt/.
func (q *Queue) List() ([]SpoolEntry, int, error) {
	dirEntries, err := os.ReadDir(q.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, nil
		}
		return nil, 0, fmt.Errorf("read spool dir: %w", err)
	}

	var names []string
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		names = append(names, de.Name())
	}
	sort.Strings(names)

	var entries []SpoolEntry
	corruptMoved := 0
	for _, name := range names {
		path := filepath.Join(q.dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, corruptMoved, fmt.Errorf("read spool file %s: %w", name, err)
		}
		ev, err := DecodeEventStrict(data)
		if err != nil || ev.EventID+".json" != name {
			if qErr := q.quarantine(path, name); qErr != nil {
				return nil, corruptMoved, qErr
			}
			corruptMoved++
			continue
		}
		entries = append(entries, SpoolEntry{Path: path, Event: ev})
	}
	return entries, corruptMoved, nil
}

// Ack deletes acknowledged spool files for eventIDs. Missing files are ignored.
func (q *Queue) Ack(eventIDs []string) error {
	for _, id := range eventIDs {
		path := filepath.Join(q.dir, id+".json")
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("ack spool event %s: %w", id, err)
		}
	}
	return nil
}

// Reject moves a server-rejected event to rejected/<id>.json and writes rejected/<id>.reason.txt.
func (q *Queue) Reject(eventID, reason string) error {
	rDir := q.rejectedDir()
	if err := os.MkdirAll(rDir, 0o755); err != nil {
		return fmt.Errorf("create rejected dir: %w", err)
	}
	src := filepath.Join(q.dir, eventID+".json")
	dst := filepath.Join(rDir, eventID+".json")
	if err := os.Rename(src, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reject spool event %s: %w", eventID, err)
	}
	reasonPath := filepath.Join(rDir, eventID+".reason.txt")
	if err := writeFileAtomic(rDir, reasonPath, []byte(strings.TrimSpace(reason)+"\n")); err != nil {
		return err
	}
	return nil
}

func countJSONFiles(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("read dir %s: %w", dir, err)
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			n++
		}
	}
	return n, nil
}

// Status reports pending, corrupt, and rejected counts plus oldest/newest pending IDs.
func (q *Queue) Status() (Status, error) {
	var st Status
	dirEntries, err := os.ReadDir(q.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return st, fmt.Errorf("read spool dir: %w", err)
	}
	var ids []string
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		ids = append(ids, strings.TrimSuffix(de.Name(), ".json"))
	}
	sort.Strings(ids)
	st.Pending = len(ids)
	if len(ids) > 0 {
		st.OldestID = ids[0]
		st.NewestID = ids[len(ids)-1]
	}
	st.Corrupt, err = countJSONFiles(q.corruptDir())
	if err != nil {
		return st, err
	}
	st.Rejected, err = countJSONFiles(q.rejectedDir())
	if err != nil {
		return st, err
	}
	return st, nil
}
