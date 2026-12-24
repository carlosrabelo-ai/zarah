package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/atomicfile"
)

const (
	TOMLBeginMarker = "# BEGIN ZARAH MANAGED"
	TOMLEndMarker   = "# END ZARAH MANAGED"
	MDBeginMarker   = "<!-- BEGIN ZARAH MANAGED -->"
	MDEndMarker     = "<!-- END ZARAH MANAGED -->"
)

func backupOnce(path string, dryRun bool) (*FileChange, error) {
	bakPath := path + ".zarah.bak"
	if pathExists(bakPath) {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s for backup: %w", path, err)
	}
	if !dryRun {
		if err := atomicfile.Write(bakPath, raw, 0o600); err != nil {
			return nil, err
		}
	}
	return &FileChange{Path: bakPath, Action: "backed_up"}, nil
}

func writeManagedFile(path string, content []byte, dryRun, backup bool) ([]FileChange, error) {
	existing, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if existed && bytes.Equal(existing, content) {
		return []FileChange{{Path: path, Action: "unchanged"}}, nil
	}

	var changes []FileChange
	if existed && backup {
		bak, bakErr := backupOnce(path, dryRun)
		if bakErr != nil {
			return nil, bakErr
		}
		if bak != nil {
			changes = append(changes, *bak)
		}
	}

	if !dryRun {
		if err := atomicfile.WritePreservingMode(path, content, 0o644); err != nil {
			return nil, err
		}
	}
	action := "created"
	if existed {
		action = "updated"
	}
	return append(changes, FileChange{Path: path, Action: action}), nil
}

func decodeJSONObject(existing []byte) (map[string]any, error) {
	obj := make(map[string]any)
	trimmed := bytes.TrimSpace(existing)
	if len(trimmed) == 0 {
		return obj, nil
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("parse json config: %w", err)
	}
	if obj == nil {
		return make(map[string]any), nil
	}
	return obj, nil
}

func encodeJSONObject(obj map[string]any) ([]byte, error) {
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode json config: %w", err)
	}
	return append(data, '\n'), nil
}

func mergeJSONMCPServer(existing []byte, binPath string) ([]byte, error) {
	obj, err := decodeJSONObject(existing)
	if err != nil {
		return nil, err
	}
	servers, ok := obj["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = make(map[string]any)
	}
	servers["zarah"] = map[string]any{
		"command": binPath,
		"args":    []string{"mcp"},
	}
	obj["mcpServers"] = servers
	return encodeJSONObject(obj)
}

func removeJSONMCPServer(existing []byte) ([]byte, bool, error) {
	obj, err := decodeJSONObject(existing)
	if err != nil {
		return nil, false, err
	}
	servers, ok := obj["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		return existing, false, nil
	}
	if _, has := servers["zarah"]; !has {
		return existing, false, nil
	}
	delete(servers, "zarah")
	if len(servers) == 0 {
		delete(obj, "mcpServers")
	} else {
		obj["mcpServers"] = servers
	}
	out, err := encodeJSONObject(obj)
	return out, true, err
}

func quoteHookBinPath(binPath string) string {
	if binPath == "" {
		return binPath
	}
	safe := true
	for i := 0; i < len(binPath); i++ {
		c := binPath[i]
		isAlphaNum := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '_' && c != '.' && c != '/' && c != ':' && c != '-' {
			safe = false
			break
		}
	}
	if safe {
		return binPath
	}
	return "'" + strings.ReplaceAll(binPath, "'", "'\"'\"'") + "'"
}

func containsZarahHook(raw []byte) bool {
	if bytes.Contains(raw, []byte("zarah hook")) {
		return true
	}
	return bytes.Contains(raw, []byte("zarah")) &&
		(bytes.Contains(raw, []byte("hook session-start")) || bytes.Contains(raw, []byte("hook session-end")))
}

func isZarahHookEntry(entry any) bool {
	b, err := json.Marshal(entry)
	if err != nil {
		return false
	}
	return containsZarahHook(b)
}

func mergeJSONHooks(existing []byte, eventEntries map[string][]any, defaults map[string]any) ([]byte, error) {
	obj, err := decodeJSONObject(existing)
	if err != nil {
		return nil, err
	}
	for k, v := range defaults {
		if _, exists := obj[k]; !exists {
			obj[k] = v
		}
	}
	hooksMap, ok := obj["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = make(map[string]any)
	}
	for event, newEntries := range eventEntries {
		var kept []any
		if cur, ok := hooksMap[event].([]any); ok {
			for _, item := range cur {
				if !isZarahHookEntry(item) {
					kept = append(kept, item)
				}
			}
		}
		kept = append(kept, newEntries...)
		hooksMap[event] = kept
	}
	obj["hooks"] = hooksMap
	return encodeJSONObject(obj)
}

func removeJSONHooks(existing []byte) ([]byte, bool, error) {
	obj, err := decodeJSONObject(existing)
	if err != nil {
		return nil, false, err
	}
	hooksMap, ok := obj["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		return existing, false, nil
	}
	changed := false
	for event, rawList := range hooksMap {
		list, ok := rawList.([]any)
		if !ok {
			continue
		}
		var kept []any
		removed := false
		for _, item := range list {
			if isZarahHookEntry(item) {
				removed = true
				changed = true
				continue
			}
			kept = append(kept, item)
		}
		if removed {
			if len(kept) == 0 {
				delete(hooksMap, event)
			} else {
				hooksMap[event] = kept
			}
		}
	}
	if !changed {
		return existing, false, nil
	}
	if len(hooksMap) == 0 {
		delete(obj, "hooks")
	} else {
		obj["hooks"] = hooksMap
	}
	out, err := encodeJSONObject(obj)
	return out, true, err
}

func upsertManagedBlock(existing, beginMarker, endMarker, body string) string {
	block := beginMarker + "\n" + strings.TrimSpace(body) + "\n" + endMarker
	startIdx := strings.Index(existing, beginMarker)
	endIdx := strings.Index(existing, endMarker)
	if startIdx >= 0 && endIdx > startIdx {
		afterEnd := endIdx + len(endMarker)
		return existing[:startIdx] + block + existing[afterEnd:]
	}
	trimmed := strings.TrimRight(existing, "\n")
	if trimmed == "" {
		return block + "\n"
	}
	return trimmed + "\n\n" + block + "\n"
}

func removeManagedBlock(existing, beginMarker, endMarker string) (string, bool) {
	startIdx := strings.Index(existing, beginMarker)
	endIdx := strings.Index(existing, endMarker)
	if startIdx < 0 || endIdx <= startIdx {
		return existing, false
	}
	before := strings.TrimRight(existing[:startIdx], "\n")
	after := strings.TrimLeft(existing[endIdx+len(endMarker):], "\n")
	switch {
	case before == "" && after == "":
		return "", true
	case before == "":
		return after, true
	case after == "":
		return before + "\n", true
	default:
		return before + "\n\n" + after, true
	}
}
