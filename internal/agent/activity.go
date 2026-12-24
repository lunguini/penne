package agent

import (
	"net/url"
	"path/filepath"
	"strings"
)

// Now is the line that says what the session is doing, or did last: its
// to-do item in progress, else its last tool call ("" neither is known).
// Once its turn is over, the last call is in the past: "Ran go test",
// not "Running go test".
func (s *Session) Now() string {
	if s.Doing != "" {
		return s.Doing
	}
	if s.Over() && s.ActivityPast != "" {
		return s.ActivityPast
	}
	return s.Activity
}

// Over reports a session whose turn is over: idle, ended, failed, or
// open with nothing known to be ready. What it did last is told in the
// past then.
func (s *Session) Over() bool {
	switch s.State {
	case Idle, Done, Errored, Open:
		return true
	}
	return false
}

// note keeps what a tool call does: a TodoWrite's item in progress, or a
// line describing any other call, as it runs and as it reads once over.
func (s *Session) note(e Event) {
	tool := e.str("tool_name")
	if tool == "TodoWrite" {
		s.Doing = doing(e)
		return
	}
	present, past := activity(tool, e)
	if present != "" {
		s.Activity, s.ActivityPast = present, past
	}
}

// doing is the to-do item in progress in a TodoWrite call ("" none).
func doing(e Event) string {
	in, _ := e.Payload["tool_input"].(map[string]any)
	todos, _ := in["todos"].([]any)
	for _, t := range todos {
		m, _ := t.(map[string]any)
		if m["status"] != "in_progress" {
			continue
		}
		for _, k := range []string{"activeForm", "content"} {
			if v, _ := m[k].(string); strings.TrimSpace(v) != "" {
				return firstLine(v)
			}
		}
	}
	return ""
}

// activity says in a few words what a tool call does: as it runs, and
// once it is over (both "" when Penne describes no such call).
func activity(tool string, e Event) (present, past string) {
	in := e.toolInput
	base := func(k string) string {
		if p := in(k); p != "" {
			return filepath.Base(p)
		}
		return ""
	}
	with := func(verb, did, what string) (string, string) {
		if what == "" {
			return "", ""
		}
		return firstLine(verb + " " + what), firstLine(did + " " + what)
	}
	said := func(text string) (string, string) { return text, text } // the agent's own words, or a tool's name: no tense of Penne's
	switch tool {
	case "":
	case "Bash", "run_shell_command": // Claude Code and Codex; Gemini CLI
		if d := in("description"); d != "" {
			return said(firstLine(d))
		}
		return with("Running", "Ran", maskLine(in("command")))
	case "Edit", "MultiEdit", "NotebookEdit", "replace":
		return with("Editing", "Edited", base("file_path")+base("notebook_path"))
	case "apply_patch": // Codex
		var names []string
		for _, f := range changedFiles(e) {
			names = append(names, filepath.Base(f))
		}
		return with("Editing", "Edited", strings.Join(names, ", "))
	case "Write", "write_file":
		return with("Writing", "Wrote", base("file_path"))
	case "Read", "read_file":
		return with("Reading", "Read", base("file_path"))
	case "Grep", "search_file_content":
		return with("Searching for", "Searched for", in("pattern"))
	case "Glob", "glob":
		return with("Finding", "Found", in("pattern"))
	case "WebFetch":
		if u, err := url.Parse(in("url")); err == nil && u.Host != "" {
			return "Reading " + u.Host, "Read " + u.Host
		}
	case "WebSearch", "google_web_search":
		return with("Searching the web for", "Searched the web for", in("query"))
	default:
		if agentTools[tool] {
			return with("Delegating:", "Delegated:", in("description"))
		}
		if i := strings.LastIndex(tool, "__"); i >= 0 { // an MCP tool: mcp__server__name
			tool = tool[i+2:]
		}
		return said(strings.ReplaceAll(tool, "_", " "))
	}
	return "", ""
}
