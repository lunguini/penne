package agent

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// agentEv is ev from another agent, as the receiver delivers it.
func agentEv(k Kind, name string, sec int, kv ...any) Event {
	e := ev(name, sec, kv...)
	e.Agent = k
	return e.Normalized()
}

func TestCodexSessionLifecycle(t *testing.T) {
	t.Parallel()
	patch := "*** Begin Patch\n*** Update File: src/a.go\n@@\n-x\n+y\n*** Add File: /elsewhere/b.go\n+z\n*** Delete File: old.go\n*** End Patch\n"
	ss := Sessions{}
	steps := []struct {
		e    Event
		want State
	}{
		{agentEv(Codex, "SessionStart", 0, "source", "startup", "model", "gpt"), NeedsInput},
		{agentEv(Codex, "UserPromptSubmit", 1, "prompt", "make the lexer faster"), Working},
		{agentEv(Codex, "PreToolUse", 2, "tool_name", "Bash", "tool_input", map[string]any{"command": "go test ./..."}), Working},
		{agentEv(Codex, "PermissionRequest", 3, "tool_name", "Bash"), NeedsPermission},
		{agentEv(Codex, "PostToolUse", 4, "tool_name", "Bash", "tool_input", map[string]any{"command": "go test ./..."}), Working},
		{agentEv(Codex, "PreToolUse", 5, "tool_name", "apply_patch", "tool_input", map[string]any{"command": patch}), Working},
		{agentEv(Codex, "PostToolUse", 6, "tool_name", "apply_patch", "tool_input", map[string]any{"command": patch}), Working},
		{agentEv(Codex, "Stop", 7, "last_assistant_message", "done"), Idle},
		{agentEv(Codex, "UserPromptSubmit", 8, "prompt", "and the parser"), Working},
		{agentEv(Codex, "Interrupt", 9), NeedsInput},
		{agentEv(Codex, "SessionEnd", 10, "reason", "exit"), Done},
	}
	for i, st := range steps {
		if !ss.Apply(st.e) {
			t.Fatalf("step %d (%s) ignored", i, st.e.Name)
		}
		if got := ss["s1"].State; got != st.want {
			t.Fatalf("step %d (%s): state %v, want %v", i, st.e.Name, got, st.want)
		}
	}
	s := ss["s1"]
	if s.Agent != Codex || s.Title() != "make the lexer faster" {
		t.Fatalf("session %+v", s)
	}
	if got := strings.Join(s.Files, ","); got != "/repo/src/a.go,/elsewhere/b.go,/repo/old.go" {
		t.Fatalf("files %s", got)
	}
}

func TestGeminiSessionLifecycle(t *testing.T) {
	t.Parallel()
	ss := Sessions{}
	steps := []struct {
		e    Event
		want State
	}{
		{agentEv(Gemini, "SessionStart", 0, "source", "resume"), NeedsInput},
		{agentEv(Gemini, "BeforeAgent", 1, "prompt", "explain the build please"), Working},
		{agentEv(Gemini, "BeforeModel", 2), Working}, // not one Penne asks for: it changes nothing
		{agentEv(Gemini, "BeforeTool", 3, "tool_name", "replace", "tool_input", map[string]any{"file_path": "/repo/a.go"}), Working},
		{agentEv(Gemini, "Notification", 4, "notification_type", "ToolPermission", "message", "Allow replace?"), NeedsPermission},
		{agentEv(Gemini, "AfterTool", 5, "tool_name", "replace", "tool_input", map[string]any{"file_path": "/repo/a.go"}), Working},
		{agentEv(Gemini, "AfterTool", 6, "tool_name", "write_file", "tool_input", map[string]any{"file_path": "/repo/b.go"}), Working},
		{agentEv(Gemini, "AfterTool", 7, "tool_name", "read_file", "tool_input", map[string]any{"file_path": "/repo/c.go"}), Working},
		{agentEv(Gemini, "AfterAgent", 8, "prompt_response", "it builds with make"), Idle},
		{agentEv(Gemini, "SessionEnd", 9, "reason", "exit"), Done},
	}
	for i, st := range steps {
		ss.Apply(st.e)
		if got := ss["s1"].State; got != st.want {
			t.Fatalf("step %d (%s): state %v, want %v", i, st.e.Name, got, st.want)
		}
		if i == 3 && ss["s1"].Activity != "Editing a.go" {
			t.Fatalf("activity %q", ss["s1"].Activity)
		}
	}
	s := ss["s1"]
	if s.Agent != Gemini || !s.Resumed || s.Title() != "explain the build please" {
		t.Fatalf("session %+v", s)
	}
	if got := strings.Join(s.Files, ","); got != "/repo/a.go,/repo/b.go" {
		t.Fatalf("files %s", got)
	}
}

// Normalize leaves Claude Code's events alone, and is idempotent.
func TestNormalized(t *testing.T) {
	t.Parallel()
	c := ev("Notification", 0, "notification_type", "idle_prompt").Normalized()
	if c.Name != "Notification" || c.str("notification_type") != "idle_prompt" {
		t.Fatalf("claude event changed: %+v", c)
	}
	g := agentEv(Gemini, "Notification", 0, "notification_type", "ToolPermission").Normalized()
	if g.Name != "Notification" || g.str("notification_type") != "permission_prompt" {
		t.Fatalf("gemini notification: %+v", g)
	}
	if g := agentEv(Gemini, "AfterAgent", 0).Normalized(); g.Name != "Stop" {
		t.Fatalf("gemini AfterAgent: %s", g.Name)
	}
}

func TestAdapterPaths(t *testing.T) {
	t.Parallel()
	none := func(string) string { return "" }
	env := map[string]string{"CODEX_HOME": "/ch", "GEMINI_CLI_HOME": "/gh"}
	for _, tc := range []struct {
		k          Kind
		def, moved string
	}{
		{Claude, "/h/.claude/settings.json", "/h/.claude/settings.json"},
		{Codex, "/h/.codex/hooks.json", "/ch/hooks.json"},
		{Gemini, "/h/.gemini/settings.json", "/gh/.gemini/settings.json"},
	} {
		a := AdapterOf(tc.k)
		if got := a.Path("/h", none); got != filepath.FromSlash(tc.def) {
			t.Errorf("%s: %s, want %s", a.Name, got, tc.def)
		}
		if got := a.Path("/h", func(k string) string { return env[k] }); got != filepath.FromSlash(tc.moved) {
			t.Errorf("%s moved: %s, want %s", a.Name, got, tc.moved)
		}
	}
	if AdapterOf("vim").Kind != Claude || kindOf(" Gemini ") != Gemini || kindOf("x") != Claude {
		t.Fatal("unknown kinds are Claude Code's")
	}
}

func TestAdapterResumeCommands(t *testing.T) {
	t.Parallel()
	for k, want := range map[Kind]string{Claude: "claude --model x --resume abc", Codex: "codex resume abc", Gemini: "gemini --resume abc"} {
		if got := AdapterOf(k).ResumeCommand("claude --model x", "abc"); got != want {
			t.Errorf("%q: %q, want %q", k, got, want)
		}
	}
}

// Each adapter installs its own hook for its own events and takes it out
// again, keeping the rest of the file, never touching the others'.
func TestAdapterInstallsItsHooks(t *testing.T) {
	t.Parallel()
	for _, a := range Adapters[1:] {
		t.Run(a.Name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "conf", "hooks.json")
			orig := `{"theme": "dark", "hooks": {"` + a.Events[0] + `": [{"hooks": [{"type": "command", "command": "mine"}]}]}}` + "\n"
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
				t.Fatal(err)
			}
			if some, _, err := a.Installed(path); some || err != nil {
				t.Fatalf("installed before: %v %v", some, err)
			}
			if err := a.Install(path); err != nil {
				t.Fatal(err)
			}
			if _, all, err := a.Installed(path); !all || err != nil {
				t.Fatalf("not installed for every event: %v %v", all, err)
			}
			b, _ := os.ReadFile(path)
			text := string(b)
			for _, want := range []string{`"theme": "dark"`, `"mine"`, HeaderAgent + ": " + string(a.Kind)} {
				if !strings.Contains(text, want) {
					t.Fatalf("lacks %q:\n%s", want, text)
				}
			}
			if strings.Contains(text, `"timeout"`) {
				t.Fatalf("a timeout in units the agent may not use:\n%s", text)
			}
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
				t.Fatalf("mode %v %v", fi.Mode(), err)
			}
			if b, err := os.ReadFile(path + ".penne-backup"); err != nil || string(b) != orig {
				t.Fatalf("backup %q %v", b, err)
			}
			if err := a.Uninstall(path); err != nil {
				t.Fatal(err)
			}
			if some, _, _ := a.Installed(path); some {
				t.Fatal("still installed")
			}
			if b, _ := os.ReadFile(path); !strings.Contains(string(b), `"mine"`) || !strings.Contains(string(b), `"theme"`) {
				t.Fatalf("uninstall lost the rest:\n%s", b)
			}
		})
	}
}

// An agent's hook command reaches the receiver named as that agent, its
// events in Claude Code's words.
func TestAdapterHookCommandNamesItsAgent(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	r, err := Listen()
	if err != nil {
		t.Skip("no loopback here:", err)
	}
	defer r.Close()
	cmd := exec.Command("sh", "-c", AdapterOf(Gemini).Command())
	cmd.Env = append(os.Environ(), EnvHookURL+"="+r.URL(), EnvTerminal+"=3")
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"BeforeAgent","session_id":"g","prompt":"hi"}`)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-r.Events():
		if e.Agent != Gemini || e.Name != "UserPromptSubmit" || e.Terminal != "3" {
			t.Fatalf("event %+v", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the hook command delivered nothing")
	}
	if AdapterOf(Claude).Command() != HookCommand {
		t.Fatal("Claude Code's hook changed")
	}
	// A report naming no agent is Claude Code's.
	resp, err := http.Post(r.URL(), "application/json", strings.NewReader(`{"hook_event_name":"Stop","session_id":"c"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if e := <-r.Events(); e.Agent != Claude || e.Name != "Stop" {
		t.Fatalf("event %+v", e)
	}
}
