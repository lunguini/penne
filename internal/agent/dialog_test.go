package agent

import "testing"

func TestDialog(t *testing.T) {
	t.Parallel()
	pre := func(tool, call string) Event { return ev("PreToolUse", 2, "tool_name", tool, "tool_use_id", call) }
	post := func(tool, call string) Event {
		return ev("PostToolUse", 3, "tool_name", tool, "tool_use_id", call)
	}
	note := func(kind string) Event { return ev("Notification", 2, "notification_type", kind) }
	start, prompt := ev("SessionStart", 0), ev("UserPromptSubmit", 1, "prompt", "refactor the lexer")
	for _, c := range []struct {
		name   string
		events []Event
		want   Dialog
	}{
		{"an empty prompt", []Event{start}, NoDialog},
		{"idle for long", []Event{start, note("idle_prompt")}, NoDialog},
		{"stopped by the user", []Event{start, prompt, ev("Interrupt", 2)}, NoDialog},
		{"working", []Event{prompt, pre("Bash", "1")}, NoDialog},
		{"a permission", []Event{prompt, pre("Bash", "1"), ev("PermissionRequest", 2, "tool_name", "Bash")}, PermissionDialog},
		{"a permission of a subagent", []Event{prompt, ev("PermissionRequest", 2, "agent_id", "b", "tool_name", "Bash")}, PermissionDialog},
		{"a question", []Event{prompt, pre("AskUserQuestion", "1")}, QuestionDialog},
		{"a question, reported as a permission", []Event{prompt, pre("AskUserQuestion", "1"), ev("PermissionRequest", 2, "tool_name", "AskUserQuestion")}, QuestionDialog},
		{"a question, a call beside it done", []Event{prompt, pre("AskUserQuestion", "1"), pre("Read", "2"), post("Read", "2")}, QuestionDialog},
		{"a question, idle for long", []Event{prompt, pre("AskUserQuestion", "1"), note("idle_prompt")}, QuestionDialog},
		{"a question answered", []Event{prompt, pre("AskUserQuestion", "1"), post("AskUserQuestion", "1")}, NoDialog},
		{"a plan", []Event{prompt, pre("ExitPlanMode", "1")}, PlanDialog},
		{"a plan left for a new prompt", []Event{prompt, pre("ExitPlanMode", "1"), prompt}, NoDialog},
		{"a plan refused", []Event{prompt, pre("ExitPlanMode", "1"), ev("PostToolUseFailure", 3, "tool_name", "ExitPlanMode", "tool_use_id", "1")}, NoDialog},
		{"a form", []Event{prompt, pre("mcp__x__y", "1"), note("elicitation_dialog")}, InputDialog},
		{"a form, a call beside it done", []Event{prompt, pre("mcp__x__y", "1"), note("elicitation_dialog"), post("Read", "2")}, InputDialog},
		{"a form sent", []Event{prompt, pre("mcp__x__y", "1"), note("elicitation_dialog"), post("mcp__x__y", "1")}, NoDialog},
		{"the turn over", []Event{prompt, pre("AskUserQuestion", "1"), ev("Stop", 3)}, NoDialog},
		{"the session over", []Event{prompt, pre("AskUserQuestion", "1"), ev("SessionEnd", 3)}, NoDialog},
	} {
		ss := Sessions{}
		for _, e := range c.events {
			ss.Apply(e)
		}
		if got := ss["s1"].Dialog(); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Escape leaves a dialog with no report: the listing says the prompt is
// free again. Of a session with no hooks it is all there is to go by.
func TestDialogOfTheListing(t *testing.T) {
	t.Parallel()
	ss := Sessions{}
	ss.Apply(ev("UserPromptSubmit", 0, "prompt", "refactor the lexer"))
	ss.Apply(ev("PreToolUse", 1, "tool_name", "AskUserQuestion"))
	l := Listed{SessionID: "s1", Status: "waiting", WaitingFor: "input needed", Terminal: "1", Inside: true}
	ss.Observe([]Listed{l}, "/repo", sec(20))
	if got := ss["s1"].Dialog(); got != QuestionDialog {
		t.Fatalf("still asking: %v", got)
	}
	l.Status, l.WaitingFor = "idle", ""
	ss.Observe([]Listed{l}, "/repo", sec(40))
	if got := ss["s1"].Dialog(); got != NoDialog {
		t.Fatalf("left with Escape: %v", got)
	}
	for _, c := range []struct {
		status, waiting string
		want            Dialog
	}{{"idle", "", NoDialog}, {"waiting", "input needed", QuestionDialog}, {"waiting", "permission prompt", PermissionDialog}, {"busy", "", NoDialog}} {
		ss := Sessions{}
		ss.Observe([]Listed{{SessionID: "s", Status: c.status, WaitingFor: c.waiting, Terminal: "1", Inside: true}}, "/w", sec(0))
		if got := ss["s"].Dialog(); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.status, c.waiting, got, c.want)
		}
	}
}
