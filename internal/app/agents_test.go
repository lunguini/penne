package app

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
)

func TestAgentsPaneShowsReportedSessions(t *testing.T) {
	t.Parallel()
	reports := withReports(t,
		hookReport("UserPromptSubmit", "busy", "0", 1, "prompt", "refactor the lexer"),
		hookReport("PreToolUse", "busy", "0", 2, "tool_name", "Edit"),
		hookReport("UserPromptSubmit", "asks", "1", 3, "prompt", "run the migration"),
		hookReport("PermissionRequest", "asks", "1", 4, "tool_name", "Bash"),
	)
	d := flatest.Start(App(testState(t, copyFixture(t), reports)), 140)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	if len(s.agents.sessions) != 2 {
		t.Fatalf("sessions %d", len(s.agents.sessions))
	}
	frame := frameText(d.Frame())
	ask, busy := strings.Index(frame, "run the mi"), strings.Index(frame, "refactor the")
	if ask < 0 || busy < 0 || ask > busy {
		t.Fatalf("the waiting session is not first:\n%s", frame)
	}
	for _, want := range []string{"Asks: Bash", "run the mi", "refactor the", "Edit"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("pane lacks %q:\n%s", want, frame)
		}
	}
	// Clicking a session shows the terminal it runs in.
	one, two := fakeTerminal(t), fakeTerminal(t)
	one.id, two.id = 0, 1
	addFakeTerminal(s, one)
	addFakeTerminal(s, two)
	if !s.agentClick(flatte.MouseEvent{Target: agentPrefix + "asks", Clicks: 1}, flatte.Effects[State]{}) {
		t.Fatal("session row not handled")
	}
	if !s.terms.open || s.terms.cur != 1 || s.focused() != PaneTerminal {
		t.Fatalf("terminal open %v cur %d focus %v", s.terms.open, s.terms.cur, s.focused())
	}
}

func TestTerminalsGetTheHookEnvironment(t *testing.T) {
	t.Parallel()
	d := flatest.Start(App(testState(t, copyFixture(t))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	env := strings.Join(d.State().termEnv(4), " ")
	if !strings.Contains(env, agent.EnvHookURL+"=http://127.0.0.1:9/hook/test") || !strings.Contains(env, agent.EnvTerminal+"=4") {
		t.Fatalf("env %q", env)
	}
}

func TestConnectClaudeAsksThenInstalls(t *testing.T) {
	t.Parallel()
	path, pathDeps := testAgentSettings(t)
	os.Remove(path)
	t.Cleanup(func() { os.Remove(path); os.Remove(path + ".penne-backup") })
	d := flatest.Start(App(testState(t, copyFixture(t), pathDeps)), 140)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	if !strings.Contains(frameText(d.Frame()), "Connect Claude Code…") {
		t.Fatal("no connect link while the hook is not installed")
	}
	d.Send(flatte.MenuEvent{ID: mConnectClaude})
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Message, "settings.json") {
		t.Fatalf("no consent alert: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel
	d.Settle()
	if _, err := os.Stat(path); err == nil {
		t.Fatal("Cancel wrote the settings")
	}
	d.Send(flatte.MenuEvent{ID: mConnectClaude})
	d.Answer(flatte.DialogResult{Button: 0}) // Connect
	d.Settle()
	if _, ok, err := agent.Installed(path); !ok || err != nil || !s.agents.installed {
		t.Fatalf("not installed: %v %v %v", ok, err, s.agents.installed)
	}
	if connectLabel(s) != "Disconnect Claude Code" {
		t.Fatal("menu still offers Connect")
	}
	d.Send(flatte.MenuEvent{ID: mConnectClaude})
	d.Settle()
	if ok, _, _ := agent.Installed(path); ok || s.agents.installed {
		t.Fatal("Disconnect left the hook")
	}
}

// connectLabel is the Agents menu's connect item's label.
func connectLabel(s *State) string {
	for _, m := range Menus(s) {
		for _, it := range m.Items {
			if it.ID == mConnectClaude {
				return it.Label
			}
		}
	}
	return ""
}

// The Agents pane is closed until the workspace has a session, which opens it
// once: closed by hand after that it stays closed, in the next launch too.
func TestAgentsPaneWaitsForASession(t *testing.T) {
	t.Parallel()
	dir, root := withState(t), copyFixture(t)
	start := func(sessions *[]agent.Listed) *flatest.Driver[State] {
		s := testState(t, root, stateAt(dir), func(d *deps) {
			d.listAgents = func(context.Context, string) ([]agent.Listed, error) { return *sessions, nil }
		})
		s.setTool(toolAgents, false)
		s.agents.awaited = true // a first launch's
		d := flatest.Start(App(s), 160)
		t.Cleanup(d.Close)
		d.Settle()
		return d
	}
	shows := func(d *flatest.Driver[State]) bool { return strings.Contains(frameText(d.Frame()), "AGENTS") }
	// ast-grep-ignore: tests-use-test-state
	if s := New(root); s.toolOn(toolAgents) || !s.agents.awaited { // never run
		t.Error("a new workspace starts with the pane open")
	}
	var sessions []agent.Listed
	d := start(&sessions)
	if d.Advance(agentPollEvery); shows(d) {
		t.Fatal("an empty pane shows")
	}
	d.Send(flatte.QuitRequest{})
	if d = start(&sessions); shows(d) {
		t.Fatal("the next launch opened it")
	}
	sessions = []agent.Listed{{SessionID: "elsewhere", Cwd: "/elsewhere"}}
	if d.Advance(agentPollEvery); shows(d) {
		t.Fatal("another folder's session opened it")
	}
	sessions = append(sessions, agent.Listed{SessionID: "one", Cwd: root, StartedAt: time.Now().UnixMilli()})
	d.Advance(agentPollEvery)
	d.Settle()
	if !shows(d) || d.State().focused() == PaneSessions {
		t.Fatalf("a session did not open it, or took the keyboard:\n%s", frameText(d.Frame()))
	}
	d.Send(flatte.MenuEvent{ID: mToggleAgents}) // focus
	d.Send(flatte.MenuEvent{ID: mToggleAgents}) // and away
	if d.Advance(agentPollEvery); shows(d) {
		t.Fatal("closed by hand, it came back")
	}
	d.Send(flatte.QuitRequest{})
	if d = start(&sessions); shows(d) {
		t.Fatal("closed by hand, the next launch opened it")
	}
	d.Advance(agentPollEvery)
	d.Settle()
	if shows(d) {
		t.Fatal("closed by hand, the next launch's session opened it")
	}
}
