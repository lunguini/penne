package agent

import "testing"

// A session says what it is doing: its to-do item in progress, else its
// last tool call; a new prompt starts over.
func TestSessionNow(t *testing.T) {
	t.Parallel()
	ss := Sessions{}
	ev := func(name string, p map[string]any) {
		p["session_id"], p["hook_event_name"] = "s", name
		ss.Apply(Event{Name: name, Payload: p})
	}
	tool := func(name string, in map[string]any) {
		ev("PreToolUse", map[string]any{"tool_name": name, "tool_input": in})
	}
	ev("UserPromptSubmit", map[string]any{"prompt": "fix it"})
	for _, c := range []struct {
		tool string
		in   map[string]any
		want string
	}{
		{"Bash", map[string]any{"command": "go test ./...", "description": "Run the tests"}, "Run the tests"},
		{"Bash", map[string]any{"command": "ls -la"}, "Running ls -la"},
		{"Bash", map[string]any{"command": "cd x && go test ./... 2>&1 | tail"}, "Running cd x && go test ./... 2>&1 | tail"},
		{"Bash", map[string]any{"command": "cd x && TOKEN=s3cret npm test; curl https://me:s3cret@host/x"}, "Running cd x && TOKEN=… npm test; curl https://…@host/x"},
		{"Bash", map[string]any{"command": "deploy --token s3cret 'unclosed"}, "Running a command"},
		{"run_shell_command", map[string]any{"command": "curl -H 'Authorization: Bearer s3cret' host"}, "Running curl -H Authorization: … host"},
		{"Edit", map[string]any{"file_path": "/a/b/main.go"}, "Editing main.go"},
		{"Grep", map[string]any{"pattern": "TODO"}, "Searching for TODO"},
		{"WebFetch", map[string]any{"url": "https://go.dev/doc"}, "Reading go.dev"},
		{"Task", map[string]any{"description": "Review the diff"}, "Delegating: Review the diff"},
		{"mcp__gh__list_issues", map[string]any{}, "list issues"},
	} {
		tool(c.tool, c.in)
		if got := ss["s"].Now(); got != c.want {
			t.Errorf("%s: %q, want %q", c.tool, got, c.want)
		}
	}
	tool("TodoWrite", map[string]any{"todos": []any{
		map[string]any{"content": "Add tests", "activeForm": "Adding tests", "status": "completed"},
		map[string]any{"content": "Fix the bug", "activeForm": "Fixing the bug", "status": "in_progress"},
	}})
	tool("Read", map[string]any{"file_path": "/a/x.go"})
	if got := ss["s"].Now(); got != "Fixing the bug" {
		t.Errorf("to-do: %q", got)
	}
	ev("UserPromptSubmit", map[string]any{"prompt": "next"})
	if got := ss["s"].Now(); got != "" {
		t.Errorf("after a new prompt: %q", got)
	}
}
