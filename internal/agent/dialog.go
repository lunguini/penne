package agent

import "strings"

// Dialog is what a session's terminal asks the user with a dialog of the
// agent's: typing there answers it, so nothing may be typed for the user
// until it is over. NeedsInput alone is no dialog: it is mostly an empty
// prompt, where typing is right.
type Dialog uint8

const (
	NoDialog         Dialog = iota
	PermissionDialog        // may a tool run
	QuestionDialog          // a question with answers to choose from
	PlanDialog              // may it go on with its plan
	InputDialog             // a form an MCP server asks for
)

// dialogTools are the tools that are a dialog: it is open from the call's
// PreToolUse until its result, with no report of its own (Claude Code's,
// then Gemini CLI's).
var dialogTools = map[string]Dialog{
	"AskUserQuestion": QuestionDialog, "ExitPlanMode": PlanDialog,
	"ask_user": QuestionDialog, "exit_plan_mode": PlanDialog,
}

// openDialog is a dialog reported open, by the tool call it is of.
type openDialog struct {
	kind Dialog
	tool string // "": an MCP server's form
	call string
}

// Dialog is the dialog open in the session's terminal, as far as its
// reports, or else Claude Code's listing, say.
func (s *Session) Dialog() Dialog {
	switch {
	case s.State == Done:
		return NoDialog
	case s.dialog.kind != NoDialog:
		return s.dialog.kind
	case s.State == NeedsPermission || len(s.Requests) > 0 || s.asking():
		return PermissionDialog
	case s.State == NeedsInput && !s.Reported: // the listing tells one that waits from an idle one
		return QuestionDialog
	}
	return NoDialog
}

// follow keeps the open dialog up to date with report e. Calls beside it go
// on reporting, so only its own result, or the end of the turn, closes it.
func (s *Session) follow(e Event) {
	tool, call := e.str("tool_name"), e.str("tool_use_id")
	switch e.Name {
	case "PreToolUse":
		if kind := dialogTools[tool]; kind != NoDialog {
			s.dialog = openDialog{kind, tool, call}
		}
	case "PostToolUse", "PostToolUseFailure":
		d := s.dialog
		if d.tool == tool && (d.call == call || d.call == "" || call == "") ||
			d.kind == InputDialog && strings.HasPrefix(tool, "mcp__") { // the call whose server asked
			s.dialog = openDialog{}
		}
	case "Notification":
		switch e.str("notification_type") {
		case "elicitation_dialog":
			s.dialog = openDialog{kind: InputDialog}
		case "elicitation_complete", "elicitation_response":
			if s.dialog.kind == InputDialog {
				s.dialog = openDialog{}
			}
		}
	case "SessionStart":
		if e.str("source") != "compact" {
			s.dialog = openDialog{}
		}
	case "UserPromptSubmit", "Stop", "StopFailure", "Interrupt", "SessionEnd":
		if e.str("agent_id") == "" {
			s.dialog = openDialog{}
		}
	}
}
