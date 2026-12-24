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
		tool, want, past string
		in               map[string]any
	}{
		{"Bash", "Run the tests", "Run the tests", map[string]any{"command": "go test ./...", "description": "Run the tests"}},
		{"Bash", "Running ls -la", "Ran ls -la", map[string]any{"command": "ls -la"}},
		{"Bash", "Running cd x && go test ./... 2>&1 | tail", "Ran cd x && go test ./... 2>&1 | tail", map[string]any{"command": "cd x && go test ./... 2>&1 | tail"}},
		{"Bash", "Running cd x && TOKEN=… npm test; curl https://…@host/x", "Ran cd x && TOKEN=… npm test; curl https://…@host/x", map[string]any{"command": "cd x && TOKEN=s3cret npm test; curl https://me:s3cret@host/x"}},
		{"Bash", "Running a command", "Ran a command", map[string]any{"command": "deploy --token s3cret 'unclosed"}},
		{"run_shell_command", "Running curl -H Authorization: … host", "Ran curl -H Authorization: … host", map[string]any{"command": "curl -H 'Authorization: Bearer s3cret' host"}},
		{"Edit", "Editing main.go", "Edited main.go", map[string]any{"file_path": "/a/b/main.go"}},
		{"Write", "Writing out.txt", "Wrote out.txt", map[string]any{"file_path": "/a/out.txt"}},
		{"Read", "Reading in.txt", "Read in.txt", map[string]any{"file_path": "/a/in.txt"}},
		{"Grep", "Searching for TODO", "Searched for TODO", map[string]any{"pattern": "TODO"}},
		{"Glob", "Finding *.go", "Found *.go", map[string]any{"pattern": "*.go"}},
		{"WebFetch", "Reading go.dev", "Read go.dev", map[string]any{"url": "https://go.dev/doc"}},
		{"WebSearch", "Searching the web for a thing", "Searched the web for a thing", map[string]any{"query": "a thing"}},
		{"Task", "Delegating: Review the diff", "Delegated: Review the diff", map[string]any{"description": "Review the diff"}},
		{"mcp__gh__list_issues", "list issues", "list issues", map[string]any{}},
	} {
		tool(c.tool, c.in)
		if got := ss["s"].Now(); got != c.want {
			t.Errorf("%s: %q, want %q", c.tool, got, c.want)
		}
		ss["s"].State = Idle // the turn over: the same call in the past
		if got := ss["s"].Now(); got != c.past {
			t.Errorf("%s, over: %q, want %q", c.tool, got, c.past)
		}
		ss["s"].State = Working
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
