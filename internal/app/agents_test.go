package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
)

// withReports makes the next app's receiver deliver events, then end.
func withReports(t *testing.T, events ...agent.Event) {
	t.Helper()
	old := listenAgents
	listenAgents = func() (receiver, error) {
		ch := make(chan agent.Event, len(events))
		for _, e := range events {
			ch <- e
		}
		close(ch)
		return fakeReceiver{ch}, nil
	}
	t.Cleanup(func() { listenAgents = old })
}

func hookReport(name, session, terminal string, sec int, kv ...string) agent.Event {
	p := map[string]any{"hook_event_name": name, "session_id": session, "cwd": "/work/" + session}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i]] = kv[i+1]
	}
	return agent.Event{Name: name, Terminal: terminal, Payload: p, At: time.Unix(int64(sec), 0)}
}

func TestAgentsPaneShowsReportedSessions(t *testing.T) {
	withReports(t,
		hookReport("UserPromptSubmit", "busy", "0", 1, "prompt", "refactor the lexer"),
		hookReport("PreToolUse", "busy", "0", 2, "tool_name", "Edit"),
		hookReport("UserPromptSubmit", "asks", "1", 3, "prompt", "run the migration"),
		hookReport("PermissionRequest", "asks", "1", 4, "tool_name", "Bash"),
	)
	d := flatest.Start(App(New(copyFixture(t))), 140)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	if len(s.agents.sessions) != 2 {
		t.Fatalf("sessions %d", len(s.agents.sessions))
	}
	frame := frameText(d.Frame())
	ask, busy := strings.Index(frame, "Needs permission"), strings.Index(frame, "Working")
	if ask < 0 || busy < 0 || ask > busy {
		t.Fatalf("the waiting session is not first:\n%s", frame)
	}
	for _, want := range []string{"Bash", "run the migration", "refactor the lexer", "Edit"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("pane lacks %q:\n%s", want, frame)
		}
	}
	// Clicking a session shows the terminal it runs in.
	s.terms.list = []*terminal{fakeTerminal(t), fakeTerminal(t)}
	s.terms.list[0].id, s.terms.list[1].id = 0, 1
	if !s.agentClick(flatte.MouseEvent{Target: agentPrefix + "asks", Clicks: 1}, flatte.Effects[State]{}) {
		t.Fatal("session row not handled")
	}
	if !s.terms.open || s.terms.cur != 1 || s.focused() != PaneTerminal {
		t.Fatalf("terminal open %v cur %d focus %v", s.terms.open, s.terms.cur, s.focused())
	}
}

func TestTerminalsGetTheHookEnvironment(t *testing.T) {
	d := flatest.Start(App(New(copyFixture(t))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	env := strings.Join(d.State().termEnv(4), " ")
	if !strings.Contains(env, agent.EnvHookURL+"=http://127.0.0.1:9/hook/test") || !strings.Contains(env, agent.EnvTerminal+"=4") {
		t.Fatalf("env %q", env)
	}
}

func TestConnectClaudeAsksThenInstalls(t *testing.T) {
	path, _ := settingsPath()
	os.Remove(path)
	t.Cleanup(func() { os.Remove(path); os.Remove(path + ".penne-backup") })
	d := flatest.Start(App(New(copyFixture(t))), 140)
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
