package agent

import (
	"fmt"
	"strings"
	"testing"
)

func subagents(s *Session) string {
	var out []string
	for _, a := range s.Subagents {
		l := a.ID + ":" + a.Description + ":" + a.Tool
		if a.Asking {
			l += "?"
		}
		out = append(out, l)
	}
	return strings.Join(out, " ")
}

func in(m ...any) map[string]any {
	out := map[string]any{}
	for i := 0; i+1 < len(m); i += 2 {
		out[m[i].(string)] = m[i+1]
	}
	return out
}

func agentCall(sec int, call, kind, desc string) Event {
	return ev("PreToolUse", sec, "tool_name", "Agent", "tool_use_id", call, "tool_input", in("subagent_type", kind, "description", desc))
}

type step struct {
	e     Event
	state State
	subs  string
}

func run(t *testing.T, steps []step) *Session {
	t.Helper()
	ss := Sessions{}
	for i, st := range steps {
		ss.Apply(st.e)
		if s := ss["s1"]; s.State != st.state || subagents(s) != st.subs {
			t.Fatalf("step %d (%s): %v %q, want %v %q", i, st.e.Name, s.State, subagents(s), st.state, st.subs)
		}
	}
	return ss["s1"]
}

func TestForegroundSubagents(t *testing.T) {
	s := run(t, []step{
		{ev("UserPromptSubmit", 1, "prompt", "look into the auth flow"), Working, ""},
		{agentCall(2, "c1", "Explore", "Find endpoints"), Working, ""},
		{agentCall(3, "c2", "Plan", "Plan it"), Working, ""},
		{ev("SubagentStart", 4, "agent_id", "p", "agent_type", "Plan"), Working, "p:Plan it:"}, // out of order
		{ev("SubagentStart", 5, "agent_id", "x", "agent_type", "Explore"), Working, "p:Plan it: x:Find endpoints:"},
		{ev("PreToolUse", 6, "agent_id", "x", "agent_type", "Explore", "tool_name", "Grep", "cwd", "/elsewhere"), Working, "p:Plan it: x:Find endpoints:Grep"},
		{ev("PostToolUse", 7, "agent_id", "x", "agent_type", "Explore", "tool_name", "Edit", "tool_input", in("file_path", "/repo/a.go")), Working, "p:Plan it: x:Find endpoints:"},
		{ev("SubagentStop", 8, "agent_id", "helper", "agent_type", ""), Working, "p:Plan it: x:Find endpoints:"}, // Claude Code's own
		{ev("SubagentStop", 9, "agent_id", "x"), Working, "p:Plan it:"},
		{ev("Stop", 10, "background_tasks", []any{}), Idle, ""}, // p was interrupted, unreported
	})
	if s.Cwd != "/repo" || strings.Join(s.Files, "") != "/repo/a.go" {
		t.Fatalf("cwd %q files %v", s.Cwd, s.Files)
	}
}

// A subagent in the background keeps the session working after its own
// turn, and never leaves it stuck.
func TestBackgroundSubagents(t *testing.T) {
	bg := []any{in("id", "b", "type", "subagent"), in("id", "sh", "type", "shell")}
	s := run(t, []step{
		{ev("UserPromptSubmit", 1, "prompt", "review the whole change"), Working, ""},
		{agentCall(2, "c1", "", "Review"), Working, ""},
		{ev("SubagentStart", 3, "agent_id", "b", "agent_type", "general-purpose"), Working, "b:Review:"},
		{ev("PostToolUse", 4, "tool_name", "Agent", "tool_use_id", "c1", "tool_input", in("description", "Review it all"), "tool_response", in("agentId", "b", "status", "async_launched")), Working, "b:Review it all:"},
		{ev("Stop", 5, "background_tasks", bg), Working, "b:Review it all:"},
		{ev("PreToolUse", 6, "agent_id", "b", "tool_name", "Read"), Working, "b:Review it all:Read"},
		{ev("PermissionRequest", 7, "agent_id", "b", "tool_name", "Bash"), NeedsPermission, "b:Review it all:Bash?"},
		{ev("PostToolUse", 8, "agent_id", "b", "tool_name", "Bash"), Working, "b:Review it all:"},
		{ev("SubagentStop", 9, "agent_id", "b"), Idle, ""},
		{ev("UserPromptSubmit", 10, "prompt", "<task-notification>\nb done"), Working, ""},
		{ev("Stop", 11, "background_tasks", []any{}), Idle, ""},
	})
	if s.Prompt != "review the whole change" {
		t.Fatalf("the report took the prompt's place: %q", s.Prompt)
	}
}

// A subagent's question stands while the session goes on, and is dropped
// when the user interrupts and types.
func TestSubagentPermissionStands(t *testing.T) {
	run(t, []step{
		{ev("UserPromptSubmit", 1, "prompt", "do both things"), Working, ""},
		{ev("SubagentStart", 2, "agent_id", "b", "agent_type", "x"), Working, "b::"},
		{ev("PermissionRequest", 3, "agent_id", "b", "tool_name", "Bash"), NeedsPermission, "b::Bash?"},
		{ev("PreToolUse", 4, "tool_name", "Read"), NeedsPermission, "b::Bash?"},
		{ev("UserPromptSubmit", 5, "prompt", "never mind that one"), Working, "b::Bash"},
		{ev("Stop", 6, "background_tasks", []any{}), Idle, ""},
		{ev("SubagentStart", 7, "agent_id", "c", "agent_type", "x"), Idle, "c::"},
		{ev("SessionEnd", 8), Done, ""},
	})
}

// A call that never starts an agent does not name a later one.
func TestFailedLaunchIsForgotten(t *testing.T) {
	run(t, []step{
		{ev("UserPromptSubmit", 1, "prompt", "start some agents"), Working, ""},
		{agentCall(2, "c1", "Explore", "Denied"), Working, ""},
		{ev("PostToolUseFailure", 3, "tool_name", "Agent", "tool_use_id", "c1"), Working, ""},
		{agentCall(4, "c2", "Explore", "Real"), Working, ""},
		{ev("SubagentStart", 5, "agent_id", "x", "agent_type", "Explore"), Working, "x:Real:"},
	})
}

func TestManySubagentsEndUpGone(t *testing.T) {
	ss := Sessions{}
	ss.Apply(ev("UserPromptSubmit", 1, "prompt", "go wide on this"))
	for i := range 20 {
		ss.Apply(ev("SubagentStart", 2, "agent_id", fmt.Sprint(i), "agent_type", "x"))
	}
	for i := range 20 {
		ss.Apply(ev("SubagentStop", 3, "agent_id", fmt.Sprint(i)))
	}
	if s := ss["s1"]; len(s.Subagents) != 0 || s.State != Working {
		t.Fatalf("%v %q", s.State, subagents(s))
	}
}
