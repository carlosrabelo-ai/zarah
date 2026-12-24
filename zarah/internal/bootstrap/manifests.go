package bootstrap

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/memory"
)

const (
	maxManifestBytes = 512
	maxNPMScripts    = 8
	maxMakeTargets   = 12
)

// SeedEvent describes a single deterministic event proposed by repository bootstrap.
type SeedEvent struct {
	Type    memory.EventType `json:"type"`
	Content string           `json:"content"`
	Tags    []string         `json:"tags"`
	Source  string           `json:"source"`
}

var makeTargetPattern = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9._-]*):.*##\s+`)

func extractManifests(rootDir string) ([]SeedEvent, error) {
	var parts []string
	firstSource := ""
	addPart := func(source, text string) {
		text = strings.TrimSpace(text)
		if text == "" || ContainsSecret(text) {
			return
		}
		if firstSource == "" {
			firstSource = source
		}
		parts = append(parts, text)
	}

	if data, ok, err := readFileBounded(filepath.Join(rootDir, "go.mod"), maxReadBytes); err != nil {
		return nil, err
	} else if ok {
		addPart("go.mod", parseGoMod(string(data)))
	}

	if data, ok, err := readFileBounded(filepath.Join(rootDir, "Cargo.toml"), maxReadBytes); err != nil {
		return nil, err
	} else if ok {
		addPart("Cargo.toml", parseCargoToml(string(data)))
	}

	if data, ok, err := readFileBounded(filepath.Join(rootDir, "package.json"), maxReadBytes); err != nil {
		return nil, err
	} else if ok {
		addPart("package.json", parsePackageJSON(data))
	}

	if data, ok, err := readFileBounded(filepath.Join(rootDir, "pyproject.toml"), maxReadBytes); err != nil {
		return nil, err
	} else if ok {
		addPart("pyproject.toml", parsePyProject(string(data)))
	}

	if data, ok, err := readFileBounded(filepath.Join(rootDir, "Makefile"), maxReadBytes); err != nil {
		return nil, err
	} else if ok {
		addPart("Makefile", parseMakefileTargets(string(data)))
	}

	var dockerFiles []string
	for _, name := range []string{"Dockerfile", "docker-compose.yml", "compose.yaml"} {
		if _, ok, err := readFileBounded(filepath.Join(rootDir, name), 1); err != nil {
			return nil, err
		} else if ok {
			dockerFiles = append(dockerFiles, name)
		}
	}
	if len(dockerFiles) > 0 {
		addPart(dockerFiles[0], "Container files: "+strings.Join(dockerFiles, ", "))
	}

	if len(parts) == 0 {
		return nil, nil
	}

	content := truncateUTF8Word("Stack: "+strings.Join(parts, "; "), maxManifestBytes)
	if content == "" {
		return nil, nil
	}
	return []SeedEvent{{
		Type:    memory.EventDecision,
		Content: content,
		Tags:    []string{"bootstrap", "stack"},
		Source:  firstSource,
	}}, nil
}

func parseGoMod(text string) string {
	var mod, goVer string
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "module" && mod == "" {
			mod = fields[1]
		} else if fields[0] == "go" && goVer == "" {
			goVer = fields[1]
		}
	}
	if mod == "" && goVer == "" {
		return ""
	}
	if goVer != "" {
		return "Go " + goVer + " module " + mod
	}
	return "Go module " + mod
}

func parseTOMLSectionField(text, targetSection string, keys ...string) map[string]string {
	out := make(map[string]string, len(keys))
	want := make(map[string]bool, len(keys))
	for _, k := range keys {
		want[k] = true
	}
	section := ""
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if section != targetSection {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		if !want[key] {
			continue
		}
		val := strings.TrimSpace(line[idx+1:])
		if hashIdx := strings.IndexByte(val, '#'); hashIdx >= 0 && !strings.HasPrefix(val, "\"") {
			val = strings.TrimSpace(val[:hashIdx])
		}
		val = strings.Trim(val, `"'`)
		if val != "" && !ContainsSecret(val) {
			out[key] = val
		}
	}
	return out
}

func parseCargoToml(text string) string {
	fields := parseTOMLSectionField(text, "package", "name", "edition")
	name, ed := fields["name"], fields["edition"]
	if name == "" && ed == "" {
		return ""
	}
	if ed != "" {
		return "Rust crate " + name + " (edition " + ed + ")"
	}
	return "Rust crate " + name
}

func parsePyProject(text string) string {
	fields := parseTOMLSectionField(text, "project", "name", "requires-python")
	name, py := fields["name"], fields["requires-python"]
	if name == "" && py == "" {
		return ""
	}
	if py != "" {
		return "Python project " + name + " (requires " + py + ")"
	}
	return "Python project " + name
}

func parsePackageJSON(data []byte) string {
	var pkg struct {
		Name    string            `json:"name"`
		Engines map[string]string `json:"engines"`
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return ""
	}
	var bits []string
	if name := strings.TrimSpace(pkg.Name); name != "" && !ContainsSecret(name) {
		bits = append(bits, "Node package "+name)
	}
	if nodeVer := strings.TrimSpace(pkg.Engines["node"]); nodeVer != "" && !ContainsSecret(nodeVer) {
		bits = append(bits, "node "+nodeVer)
	}
	if len(pkg.Scripts) > 0 {
		names := make([]string, 0, len(pkg.Scripts))
		for k := range pkg.Scripts {
			if !ContainsSecret(k) {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		if len(names) > maxNPMScripts {
			names = names[:maxNPMScripts]
		}
		if len(names) > 0 {
			bits = append(bits, "scripts: "+strings.Join(names, ", "))
		}
	}
	return strings.Join(bits, ", ")
}

func parseMakefileTargets(text string) string {
	seen := make(map[string]struct{})
	var targets []string
	for _, line := range strings.Split(text, "\n") {
		m := makeTargetPattern.FindStringSubmatch(line)
		if len(m) < 2 {
			continue
		}
		name := m[1]
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		targets = append(targets, name)
		if len(targets) >= maxMakeTargets {
			break
		}
	}
	if len(targets) == 0 {
		return ""
	}
	return "Make targets: " + strings.Join(targets, ", ")
}
