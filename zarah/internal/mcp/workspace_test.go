package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func initTestGitRepo(t *testing.T, dir, remoteURL string) {
	t.Helper()
	t.Setenv("ZARAH_NO_SSH_CONFIG", "1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmdArgs := append([]string{"-C", dir}, args...)
		cmd := exec.Command("git", cmdArgs...)
		cmd.Env = append(os.Environ(),
			"GIT_TERMINAL_PROMPT=0",
			"GIT_AUTHOR_NAME=Tester",
			"GIT_AUTHOR_EMAIL=tester@example.com",
			"GIT_COMMITTER_NAME=Tester",
			"GIT_COMMITTER_EMAIL=tester@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	if remoteURL != "" {
		runGit("remote", "add", "origin", remoteURL)
	}
}

func makeCommandCodePluginDir(t *testing.T, home string) string {
	t.Helper()
	pluginDir := filepath.Join(home, ".commandcode", "plugins", "zarah")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mcpJSON := `{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{"zarah":{"type":"stdio","command":"zarah","args":["mcp"]}}}` + "\n"
	if err := os.WriteFile(filepath.Join(pluginDir, "mcp.json"), []byte(mcpJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	return pluginDir
}

func (ps *pipeSession) readRawLine() []byte {
	ps.t.Helper()
	raw, err := ps.outR.ReadBytes('\n')
	if err != nil {
		ps.t.Fatalf("read line: %v", err)
	}
	return raw
}

func (ps *pipeSession) writeRawLine(line string) {
	ps.t.Helper()
	if _, err := io.WriteString(ps.inW, line+"\n"); err != nil {
		ps.t.Fatalf("write line: %v", err)
	}
}

func emptyEnv(string) string { return "" }

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestMCPRootsResolveWorkspaceWhenCWDIsPluginDir(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	pluginDir := makeCommandCodePluginDir(t, home)
	repoDir := filepath.Join(t.TempDir(), "potyra")
	initTestGitRepo(t, repoDir, "https://github.com/carlosrabelo/dev.potyra.git")

	ps := startPipeServer(t, Options{
		DataDir:      dataDir,
		MachineID:    "box",
		Getwd:        func() (string, error) { return pluginDir, nil },
		Getenv:       emptyEnv,
		UserHomeDir:  func() (string, error) { return home, nil },
		RootsTimeout: 2 * time.Second,
	})

	initResp := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"roots":{"listChanged":true}}}}`)
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}

	// Send initialized notification and expect server-initiated roots/list request.
	ps.writeRawLine(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	rootsReqLine := ps.readRawLine()
	var rootsReq Request
	if err := json.Unmarshal(rootsReqLine, &rootsReq); err != nil {
		t.Fatalf("unmarshal roots/list request %q: %v", string(rootsReqLine), err)
	}
	if rootsReq.Method != "roots/list" || len(rootsReq.ID) == 0 {
		t.Fatalf("expected roots/list request with id, got %+v", rootsReq)
	}

	ps.writeRawLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"roots":[{"uri":"file://%s"}]}}`, string(rootsReq.ID), repoDir))

	// Append and get_state with no project_path or repo_id must resolve to dev-potyra-*.
	appResp := ps.sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_append","arguments":{"type":"DECISION","content":"Resolved via MCP roots"}}}`)
	var ap appendOutput
	if err := decodeToolText(mustMarshal(t, appResp.Result), &ap); err != nil {
		t.Fatalf("decode append: %v (resp=%+v)", err, appResp)
	}
	if !strings.HasPrefix(ap.RepoID, "dev-potyra-") {
		t.Fatalf("expected dev-potyra-* repo_id, got %q", ap.RepoID)
	}

	stResp := ps.sendAndRead(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`)
	var st getStateOutput
	if err := decodeToolText(mustMarshal(t, stResp.Result), &st); err != nil {
		t.Fatalf("decode get_state: %v (resp=%+v)", err, stResp)
	}
	if st.RepoID != ap.RepoID || !st.Exists || !strings.Contains(st.StateMarkdown, "Resolved via MCP roots") {
		t.Fatalf("unexpected state output: %+v", st)
	}

	// Ensure nothing was created for plugin dir (zarah-*).
	entries, err := os.ReadDir(filepath.Join(dataDir, "projects"))
	if err != nil {
		t.Fatalf("readdir projects: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "zarah-") {
			t.Fatalf("unexpected project dir created for plugin: %s", e.Name())
		}
	}
	ps.closeAndWait()
}

func TestMCPRootsListChangedUpdatesWorkspace(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	pluginDir := makeCommandCodePluginDir(t, home)
	repoA := filepath.Join(t.TempDir(), "alpha")
	repoB := filepath.Join(t.TempDir(), "beta")
	initTestGitRepo(t, repoA, "https://github.com/example/alpha.git")
	initTestGitRepo(t, repoB, "https://github.com/example/beta.git")

	ps := startPipeServer(t, Options{
		DataDir:      dataDir,
		MachineID:    "box",
		Getwd:        func() (string, error) { return pluginDir, nil },
		Getenv:       emptyEnv,
		UserHomeDir:  func() (string, error) { return home, nil },
		RootsTimeout: 2 * time.Second,
	})

	_ = ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"roots":{"listChanged":true}}}}`)
	ps.writeRawLine(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	var req1 Request
	if err := json.Unmarshal(ps.readRawLine(), &req1); err != nil {
		t.Fatal(err)
	}
	ps.writeRawLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"roots":[{"uri":"file://%s"}]}}`, string(req1.ID), repoA))

	r1 := ps.sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`)
	var st1 getStateOutput
	if err := decodeToolText(mustMarshal(t, r1.Result), &st1); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(st1.RepoID, "alpha-") {
		t.Fatalf("expected alpha-* repo, got %q", st1.RepoID)
	}

	// Notify roots changed -> server requests roots/list again.
	ps.writeRawLine(`{"jsonrpc":"2.0","method":"notifications/roots/list_changed"}`)
	var req2 Request
	if err := json.Unmarshal(ps.readRawLine(), &req2); err != nil {
		t.Fatal(err)
	}
	if req2.Method != "roots/list" {
		t.Fatalf("expected refreshed roots/list, got %+v", req2)
	}
	ps.writeRawLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"roots":[{"uri":"file://%s"}]}}`, string(req2.ID), repoB))

	r2 := ps.sendAndRead(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`)
	var st2 getStateOutput
	if err := decodeToolText(mustMarshal(t, r2.Result), &st2); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(st2.RepoID, "beta-") {
		t.Fatalf("expected beta-* repo after list_changed, got %q", st2.RepoID)
	}
	ps.closeAndWait()
}

func TestMCPAmbiguousMultipleRootsReturnsExplicitError(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	pluginDir := makeCommandCodePluginDir(t, home)
	repoA := filepath.Join(t.TempDir(), "alpha")
	repoB := filepath.Join(t.TempDir(), "beta")
	subA := filepath.Join(repoA, "sub")
	initTestGitRepo(t, repoA, "https://github.com/example/alpha.git")
	initTestGitRepo(t, repoB, "https://github.com/example/beta.git")
	if err := os.MkdirAll(subA, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("distinct repos fail ambiguously", func(t *testing.T) {
		ps := startPipeServer(t, Options{
			DataDir:      dataDir,
			Getwd:        func() (string, error) { return pluginDir, nil },
			Getenv:       emptyEnv,
			UserHomeDir:  func() (string, error) { return home, nil },
			RootsTimeout: 2 * time.Second,
		})
		_ = ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"roots":{"listChanged":true}}}}`)
		ps.writeRawLine(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		var req Request
		if err := json.Unmarshal(ps.readRawLine(), &req); err != nil {
			t.Fatal(err)
		}
		ps.writeRawLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"roots":[{"uri":"file://%s"},{"uri":"file://%s"}]}}`, string(req.ID), repoA, repoB))

		resp := ps.sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`)
		var tr ToolCallResult
		if err := json.Unmarshal(mustMarshal(t, resp.Result), &tr); err != nil {
			t.Fatal(err)
		}
		if !tr.IsError || !strings.Contains(tr.Content[0].Text, "project_path") || !strings.Contains(tr.Content[0].Text, "repo_id") {
			t.Fatalf("expected explicit ambiguity error asking for project_path/repo_id, got %+v", tr)
		}
		ps.closeAndWait()
	})

	t.Run("two subdirs of same repo resolve cleanly", func(t *testing.T) {
		ps := startPipeServer(t, Options{
			DataDir:      dataDir,
			Getwd:        func() (string, error) { return pluginDir, nil },
			Getenv:       emptyEnv,
			UserHomeDir:  func() (string, error) { return home, nil },
			RootsTimeout: 2 * time.Second,
		})
		_ = ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"roots":{"listChanged":true}}}}`)
		ps.writeRawLine(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		var req Request
		if err := json.Unmarshal(ps.readRawLine(), &req); err != nil {
			t.Fatal(err)
		}
		ps.writeRawLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"roots":[{"uri":"file://%s"},{"uri":"file://%s"}]}}`, string(req.ID), repoA, subA))

		resp := ps.sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`)
		var st getStateOutput
		if err := decodeToolText(mustMarshal(t, resp.Result), &st); err != nil {
			t.Fatalf("expected clean resolution, got %v (resp=%+v)", err, resp)
		}
		if !strings.HasPrefix(st.RepoID, "alpha-") {
			t.Fatalf("expected alpha-*, got %q", st.RepoID)
		}
		ps.closeAndWait()
	})
}

func TestMCPPluginDirCWDFallsBackToInheritedPWD(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	pluginDir := makeCommandCodePluginDir(t, home)
	repoDir := filepath.Join(t.TempDir(), "potyra")
	initTestGitRepo(t, repoDir, "https://github.com/carlosrabelo/dev.potyra.git")

	ps := startPipeServer(t, Options{
		DataDir:     dataDir,
		MachineID:   "box",
		Getwd:       func() (string, error) { return pluginDir, nil },
		Getenv:      envMap(map[string]string{"PWD": repoDir}),
		UserHomeDir: func() (string, error) { return home, nil },
	})

	resp := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`)
	var st getStateOutput
	if err := decodeToolText(mustMarshal(t, resp.Result), &st); err != nil {
		t.Fatalf("expected PWD fallback resolution, got %v (resp=%+v)", err, resp)
	}
	if !strings.HasPrefix(st.RepoID, "dev-potyra-") {
		t.Fatalf("expected dev-potyra-*, got %q", st.RepoID)
	}
	ps.closeAndWait()
}

func TestMCPPluginDirCWDUsesWorkspaceEnvVar(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	agPluginDir := filepath.Join(home, ".gemini", "config", "plugins", "zarah")
	if err := os.MkdirAll(agPluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(t.TempDir(), "myproj")
	initTestGitRepo(t, repoDir, "https://github.com/example/myproj.git")

	for _, envKey := range []string{"ZARAH_PROJECT_DIR", "CLAUDE_PROJECT_DIR"} {
		t.Run(envKey, func(t *testing.T) {
			ps := startPipeServer(t, Options{
				DataDir:     dataDir,
				Getwd:       func() (string, error) { return agPluginDir, nil },
				Getenv:      envMap(map[string]string{envKey: repoDir}),
				UserHomeDir: func() (string, error) { return home, nil },
			})
			resp := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`)
			var st getStateOutput
			if err := decodeToolText(mustMarshal(t, resp.Result), &st); err != nil {
				t.Fatalf("expected env var resolution for %s, got %v (resp=%+v)", envKey, err, resp)
			}
			if !strings.HasPrefix(st.RepoID, "myproj-") {
				t.Fatalf("expected myproj-*, got %q", st.RepoID)
			}
			ps.closeAndWait()
		})
	}
}

func TestMCPPluginDirWithoutContextReturnsExplicitError(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	pluginDir := makeCommandCodePluginDir(t, home)

	ps := startPipeServer(t, Options{
		DataDir:     dataDir,
		Getwd:       func() (string, error) { return pluginDir, nil },
		Getenv:      envMap(map[string]string{"PWD": pluginDir}),
		UserHomeDir: func() (string, error) { return home, nil },
	})

	calls := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_append","arguments":{"type":"DECISION","content":"Must not land in plugin dir"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"plugin"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_forget","arguments":{"event_id":"0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f"}}}`,
	}
	for _, call := range calls {
		resp := ps.sendAndRead(call)
		if resp.Error != nil {
			t.Fatalf("expected tool isError=true, got RPC error %+v", resp.Error)
		}
		var tr ToolCallResult
		if err := json.Unmarshal(mustMarshal(t, resp.Result), &tr); err != nil {
			t.Fatal(err)
		}
		if !tr.IsError || !strings.Contains(tr.Content[0].Text, "project_path") || !strings.Contains(tr.Content[0].Text, "repo_id") {
			t.Fatalf("expected explicit error asking for project_path/repo_id for %s, got %+v", call, tr)
		}
	}

	if _, err := os.Stat(filepath.Join(dataDir, "projects")); !os.IsNotExist(err) {
		t.Fatalf("expected no projects/ dir created, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "local-repos.yaml")); !os.IsNotExist(err) {
		t.Fatalf("expected no local-repos.yaml created, got err=%v", err)
	}
	ps.closeAndWait()
}

func TestMCPAmbiguousCWDHomeOrNoAnchorReturnsExplicitError(t *testing.T) {
	home := t.TempDir()
	unanchored := filepath.Join(t.TempDir(), "scratch")
	if err := os.MkdirAll(unanchored, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		cwd  string
	}{
		{name: "home dir", cwd: home},
		{name: "unanchored dir", cwd: unanchored},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := startPipeServer(t, Options{
				DataDir:     t.TempDir(),
				Getwd:       func() (string, error) { return tc.cwd, nil },
				Getenv:      emptyEnv,
				UserHomeDir: func() (string, error) { return home, nil },
			})
			resp := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`)
			var tr ToolCallResult
			if err := json.Unmarshal(mustMarshal(t, resp.Result), &tr); err != nil {
				t.Fatal(err)
			}
			if !tr.IsError || !strings.Contains(tr.Content[0].Text, "project_path") {
				t.Fatalf("expected explicit error for %s, got %+v", tc.name, tr)
			}
			ps.closeAndWait()
		})
	}
}

func TestMCPRejectsExplicitPluginDirProjectPath(t *testing.T) {
	home := t.TempDir()
	pluginDir := makeCommandCodePluginDir(t, home)

	ps := startPipeServer(t, Options{
		DataDir:     t.TempDir(),
		Getwd:       func() (string, error) { return home, nil },
		Getenv:      emptyEnv,
		UserHomeDir: func() (string, error) { return home, nil },
	})
	resp := ps.sendAndRead(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_get_state","arguments":{"project_path":%q}}}`, pluginDir))
	var tr ToolCallResult
	if err := json.Unmarshal(mustMarshal(t, resp.Result), &tr); err != nil {
		t.Fatal(err)
	}
	if !tr.IsError || !strings.Contains(tr.Content[0].Text, "plugin") {
		t.Fatalf("expected explicit plugin rejection error, got %+v", tr)
	}
	ps.closeAndWait()
}

func TestMCPAllowsActualZarahSourceGitRepo(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	zarahRepo := filepath.Join(t.TempDir(), "zarah")
	initTestGitRepo(t, zarahRepo, "https://github.com/carlosrabelo-ai/zarah.git")

	ps := startPipeServer(t, Options{
		DataDir:     dataDir,
		MachineID:   "box",
		Getwd:       func() (string, error) { return zarahRepo, nil },
		Getenv:      emptyEnv,
		UserHomeDir: func() (string, error) { return home, nil },
	})
	resp := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_get_state","arguments":{}}}`)
	var st getStateOutput
	if err := decodeToolText(mustMarshal(t, resp.Result), &st); err != nil {
		t.Fatalf("expected real zarah git repo allowed, got %v (resp=%+v)", err, resp)
	}
	if !strings.HasPrefix(st.RepoID, "zarah-") {
		t.Fatalf("expected zarah-* repo_id, got %q", st.RepoID)
	}
	ps.closeAndWait()
}

func TestMCPGlobalAndAllProjectsWorkWithoutWorkspace(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	pluginDir := makeCommandCodePluginDir(t, home)

	ps := startPipeServer(t, Options{
		DataDir:     dataDir,
		MachineID:   "box",
		Getwd:       func() (string, error) { return pluginDir, nil },
		Getenv:      emptyEnv,
		UserHomeDir: func() (string, error) { return home, nil },
	})

	appResp := ps.sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_append","arguments":{"global":true,"type":"DECISION","content":"Always respond in pt-BR"}}}`)
	var ap appendOutput
	if err := decodeToolText(mustMarshal(t, appResp.Result), &ap); err != nil {
		t.Fatalf("expected global append to succeed, got %v (resp=%+v)", err, appResp)
	}
	if ap.RepoID != "_global" {
		t.Fatalf("expected _global repo_id, got %q", ap.RepoID)
	}

	srResp := ps.sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"pt-BR","all_projects":true}}}`)
	var sr searchOutput
	if err := decodeToolText(mustMarshal(t, srResp.Result), &sr); err != nil {
		t.Fatalf("expected all_projects search to succeed, got %v (resp=%+v)", err, srResp)
	}
	if sr.Total != 1 {
		t.Fatalf("expected 1 search hit, got %+v", sr)
	}
	ps.closeAndWait()
}
