package plugins

import (
	"strings"
	"testing"
)

func TestTemplatesContentAndInvariants(t *testing.T) {
	required := []string{
		"memory_get_state",
		"memory_append",
		"memory_search",
		"DECISION",
		"WIP",
		"NEXT",
		"DEAD_END",
		"_global",
		"transcript",
		"secret",
	}

	plain := RenderPlainRule()
	if strings.HasPrefix(plain, "---") {
		t.Fatalf("RenderPlainRule must not start with YAML frontmatter:\n%s", plain)
	}
	for _, needle := range required {
		if !strings.Contains(plain, needle) {
			t.Fatalf("RenderPlainRule missing %q", needle)
		}
	}

	skill := RenderSkillMarkdown()
	if !strings.HasPrefix(skill, "---\nname: zarah-memory\ndescription:") {
		t.Fatalf("RenderSkillMarkdown missing expected YAML frontmatter:\n%s", skill)
	}
	for _, needle := range required {
		if !strings.Contains(skill, needle) {
			t.Fatalf("RenderSkillMarkdown missing %q", needle)
		}
	}

	mdc := RenderCursorMDC()
	if !strings.HasPrefix(mdc, "---\n") || !strings.Contains(mdc, "alwaysApply: true") || !strings.Contains(mdc, "description:") {
		t.Fatalf("RenderCursorMDC missing MDC frontmatter:\n%s", mdc)
	}
	for _, needle := range required {
		if !strings.Contains(mdc, needle) {
			t.Fatalf("RenderCursorMDC missing %q", needle)
		}
	}

	tomlNormal := RenderCodexTOMLBlock("/usr/local/bin/zarah")
	wantNormal := "[mcp_servers.zarah]\ncommand = \"/usr/local/bin/zarah\"\nargs = [\"mcp\"]"
	if tomlNormal != wantNormal {
		t.Fatalf("RenderCodexTOMLBlock normal = %q, want %q", tomlNormal, wantNormal)
	}

	tomlEscaped := RenderCodexTOMLBlock(`/opt/"zarah"\bin`)
	if !strings.Contains(tomlEscaped, `command = "/opt/\"zarah\"\\bin"`) {
		t.Fatalf("RenderCodexTOMLBlock escaping unexpected: %q", tomlEscaped)
	}
}

func TestPluginTemplatesIncludeMemoryHandoff(t *testing.T) {
	for name, body := range map[string]string{
		"plainRule": RenderPlainRule(),
		"skill":     RenderSkillMarkdown(),
		"cursorMDC": RenderCursorMDC(),
	} {
		if !strings.Contains(body, "memory_handoff") {
			t.Errorf("%s template missing memory_handoff", name)
		}
		if !strings.Contains(body, "memory_forget") {
			t.Errorf("%s template missing memory_forget", name)
		}
		if !strings.Contains(body, "without waiting") {
			t.Errorf("%s template missing proactive recording trigger phrasing", name)
		}
	}
}
