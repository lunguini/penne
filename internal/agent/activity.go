package agent

import (
	"net/url"
	"path/filepath"
	"strings"
)

// Now is the line that says what the session is doing, or did last: its
// to-do item in progress, else its last tool call ("" neither is known).
func (s *Session) Now() string {
	if s.Doing != "" {
		return s.Doing
	}
	return s.Activity
}

// note keeps what a tool call does: a TodoWrite's item in progress, or a
// line describing any other call.
func (s *Session) note(e Event) {
	tool := e.str("tool_name")
	if tool == "TodoWrite" {
		s.Doing = doing(e)
		return
	}
	if a := activity(tool, e); a != "" {
		s.Activity = a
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

// activity says in a few words what a tool call does.
func activity(tool string, e Event) string {
	in := e.toolInput
	base := func(k string) string {
		if p := in(k); p != "" {
			return filepath.Base(p)
		}
		return ""
	}
	with := func(verb, what string) string {
		if what == "" {
			return ""
		}
		return firstLine(verb + " " + what)
	}
	switch tool {
	case "":
		return ""
	case "Bash", "run_shell_command": // Claude Code and Codex; Gemini CLI
		if d := in("description"); d != "" {
			return firstLine(d)
		}
		return with("Running", maskLine(in("command")))
	case "Edit", "MultiEdit", "NotebookEdit", "replace":
		return with("Editing", base("file_path")+base("notebook_path"))
	case "apply_patch": // Codex
		var names []string
		for _, f := range changedFiles(e) {
			names = append(names, filepath.Base(f))
		}
		return with("Editing", strings.Join(names, ", "))
	case "Write", "write_file":
		return with("Writing", base("file_path"))
	case "Read", "read_file":
		return with("Reading", base("file_path"))
	case "Grep", "search_file_content":
		return with("Searching for", in("pattern"))
	case "Glob", "glob":
		return with("Finding", in("pattern"))
	case "WebFetch":
		if u, err := url.Parse(in("url")); err == nil && u.Host != "" {
			return "Reading " + u.Host
		}
		return ""
	case "WebSearch", "google_web_search":
		return with("Searching the web for", in("query"))
	}
	if agentTools[tool] {
		return with("Delegating:", in("description"))
	}
	if i := strings.LastIndex(tool, "__"); i >= 0 { // an MCP tool: mcp__server__name
		tool = tool[i+2:]
	}
	return strings.ReplaceAll(tool, "_", " ")
}
