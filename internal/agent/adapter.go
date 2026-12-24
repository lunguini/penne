package agent

import (
	"os"
	"path/filepath"
	"strings"
)

// Kind is which coding agent a session or a report is from. Claude Code is
// the zero Kind: reports without a name, and sessions kept before Penne
// knew other agents, are Claude Code's.
type Kind string

const (
	Claude Kind = ""
	Codex  Kind = "codex"
	Gemini Kind = "gemini"
)

// HeaderAgent names the agent a report comes from (absent: Claude Code).
const HeaderAgent = "X-Penne-Agent"

// Adapter is what Penne knows about one agent: its name, its program, the
// hooks it offers and where they are configured. Every adapter's hooks
// post to the same receiver; Normalize turns its events into Claude Code's
// vocabulary, which Sessions.Apply speaks.
type Adapter struct {
	Kind    Kind
	Name    string   // as people call it: "Claude Code"
	Program string   // the command that starts it
	Events  []string // the hook events Penne listens to
	// Review is what the user still has to do in the agent itself before
	// Penne's hooks run ("" nothing).
	Review string
	// file is the hooks' settings file under the home directory, with the
	// environment variable that moves the agent's home ("" none).
	file, homeEnv, homeSub string
}

// Adapters is every agent Penne follows, Claude Code first.
var Adapters = []Adapter{
	{Kind: Claude, Name: "Claude Code", Program: "claude", Events: HookEvents, file: "settings.json", homeSub: ".claude"},
	// Codex's hooks (feature "hooks", stable) take Claude Code's
	// hooks.json format and payloads. A user-level hook runs only after
	// the user trusts it in Codex's /hooks view.
	{Kind: Codex, Name: "Codex", Program: "codex", Events: []string{
		"SessionStart", "UserPromptSubmit", "PreToolUse", "PermissionRequest", "PostToolUse",
		"Stop", "Interrupt", "SessionEnd", "SubagentStart", "SubagentStop",
	}, Review: "Open /hooks in Codex once and trust Penne's hooks: Codex runs a new hook only after you review it.",
		file: "hooks.json", homeEnv: "CODEX_HOME"},
	// Gemini CLI's hooks (on by default) take the same settings shape in
	// its settings.json, with events of its own.
	{Kind: Gemini, Name: "Gemini CLI", Program: "gemini", Events: []string{
		"SessionStart", "BeforeAgent", "BeforeTool", "AfterTool", "Notification", "AfterAgent", "SessionEnd",
	}, file: "settings.json", homeEnv: "GEMINI_CLI_HOME", homeSub: ".gemini"},
}

// AdapterOf is the adapter for k (Claude Code's for a kind Penne does not
// know).
func AdapterOf(k Kind) Adapter {
	for _, a := range Adapters {
		if a.Kind == k {
			return a
		}
	}
	return Adapters[0]
}

// kindOf is the Kind a report's header names ("" and unknown names:
// Claude Code).
func kindOf(name string) Kind {
	for _, a := range Adapters {
		if string(a.Kind) == strings.ToLower(strings.TrimSpace(name)) {
			return a.Kind
		}
	}
	return Claude
}

// Path is the file holding the agent's hooks for the user whose home is
// home, honouring the variable that moves the agent's own home (CODEX_HOME
// is that folder; GEMINI_CLI_HOME stands for the home directory).
func (a Adapter) Path(home string, getenv func(string) string) string {
	if a.homeEnv != "" {
		if v := getenv(a.homeEnv); v != "" {
			return filepath.Join(v, a.homeSub, a.file)
		}
	}
	sub := a.homeSub
	if sub == "" {
		sub = "." + string(a.Kind)
	}
	return filepath.Join(home, sub, a.file)
}

// FileName is the name of the file holding the agent's hooks.
func (a Adapter) FileName() string { return a.file }

// SettingsPath is Path for the user running Penne.
func (a Adapter) SettingsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return a.Path(home, os.Getenv), nil
}

// Command is the hook command for event: Claude Code's HookCommand, which
// names no agent, or that command with the agent's name in a header. Claude
// Code's permission hook may wait for the user (WaitingHookCommand); Codex
// shows its prompt only after its hooks, so there it may not.
func (a Adapter) Command(event string) string {
	if a.Kind == Claude {
		if event == "PermissionRequest" {
			return WaitingHookCommand
		}
		return HookCommand
	}
	return strings.Replace(HookCommand, "curl -s", "curl -s -H '"+HeaderAgent+": "+string(a.Kind)+"'", 1)
}

// Installed reports whether the settings at path have Penne's hook, and
// whether for every event the adapter listens to.
func (a Adapter) Installed(path string) (some, all bool, err error) {
	return installed(path, a.Events, a.Command)
}

// Install adds Penne's hook to the settings at path for every event that
// lacks it, keeping everything else (see Install).
func (a Adapter) Install(path string) error {
	return install(path, a.Events, a.group, a.Command)
}

// Uninstall removes Penne's hook from the settings at path.
func (a Adapter) Uninstall(path string) error { return Uninstall(path) }

// group is the hook entry for event, running the command. Claude Code's carries a
// timeout in seconds; the others' units differ, and the command bounds
// itself (curl -m 2), so theirs carry none.
func (a Adapter) group(event string) map[string]any {
	h := map[string]any{"type": "command", "command": a.Command(event)}
	if a.Kind == Claude {
		h["timeout"] = 5
		if event == "PermissionRequest" {
			h["timeout"] = waitingHookSeconds
		}
	}
	if a.Kind == Gemini {
		h["name"] = "penne" // how Gemini CLI lists it
	}
	return map[string]any{"hooks": []any{h}}
}

// ResumeCommand is the command line that continues session id, given the
// command claude is started with (Claude Code) or the agent's program.
func (a Adapter) ResumeCommand(claude, id string) string {
	switch a.Kind {
	case Codex:
		return a.Program + " resume " + id
	case Gemini:
		return a.Program + " --resume " + id
	}
	return claude + " --resume " + id
}
