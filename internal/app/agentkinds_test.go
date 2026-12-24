package app

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/term"
)

// withAgentPrograms puts programs on PATH, where New Agent Session looks
// for the agents.
func withAgentPrograms(programs ...string) testOption {
	return func(d *deps) {
		d.findProgram = func(program string) bool { return slices.Contains(programs, program) }
	}
}

// agentStarts makes each new terminal a process that ends at once (the
// test driver runs a scope's reader to its end) and returns the queue of
// every one, where a started agent's command is typed.
func agentStarts() (*[]*term.Queue, testOption) {
	var queues []*term.Queue
	return &queues, func(d *deps) {
		d.startTerm = func(_ []string, _ string, _ []string, _, _ int, in *term.Queue) (term.Process, error) {
			queues = append(queues, in)
			proc := newFakeProc(in)
			proc.end()
			return proc, nil
		}
	}
}

// typedAt is what was typed at the n-th started shell's prompt. The queue
// is closed first: a shell given nothing fails here instead of waiting.
func typedAt(t *testing.T, queues *[]*term.Queue, n int) string {
	t.Helper()
	if len(*queues) <= n {
		t.Fatalf("%d terminals started, want at least %d", len(*queues), n+1)
	}
	in := (*queues)[n]
	in.Close()
	b, ok := in.Pop()
	if !ok {
		t.Fatalf("nothing was typed at terminal %d's prompt", n)
	}
	return string(b)
}

// With several agents installed New Agent Session asks once, then starts
// the last used; With… always asks. Each runs its own program: the default
// command is Claude Code's alone.
func TestNewAgentSessionAsksOnce(t *testing.T) {
	t.Parallel()
	queues, start := agentStarts()
	d, _ := editing(t, "long.txt", withAgentPrograms("claude", "codex", "gemini"), start)
	choose := func(id, offered string, button int) {
		t.Helper()
		d.Send(flatte.MenuEvent{ID: id})
		d.Settle()
		dlg, ok := d.Dialog()
		if !ok || dlg.Alert == nil || strings.Join(dlg.Alert.Buttons, ",") != offered {
			t.Fatalf("choices = %+v (open %v), want %s", dlg.Alert, ok, offered)
		}
		d.Answer(flatte.DialogResult{Button: button})
		d.Settle()
	}
	choose(mNewAgent, "Claude Code,Codex,Gemini CLI,Cancel", 1)
	if got := typedAt(t, queues, 0); got != "codex\r" {
		t.Fatalf("Codex ran %q", got)
	}
	d.Send(cmdKey('n', flatte.ModAlt)) // the last used, unasked
	d.Settle()
	if _, ok := d.Dialog(); ok {
		t.Fatal("asked again")
	}
	if got := typedAt(t, queues, 1); got != "codex\r" {
		t.Fatalf("the chord ran %q", got)
	}
	choose(mNewAgentWith, "Codex,Claude Code,Gemini CLI,Cancel", 1)
	if got := typedAt(t, queues, 2); got != "claude\r" {
		t.Fatalf("Claude Code ran %q", got)
	}
	choose(mNewAgentWith, "Claude Code,Codex,Gemini CLI,Cancel", -1)
	if len(*queues) != 3 {
		t.Fatalf("Cancel started a terminal: %d", len(*queues))
	}
}

// After a restart the last used agent is that of the session that began
// last.
func TestNewAgentSessionRemembersTheLast(t *testing.T) {
	t.Parallel()
	queues, start := agentStarts()
	d, _ := editing(t, "long.txt", withAgentPrograms("claude", "codex"), start)
	now := time.Now()
	d.State().agents.sessions = agent.Sessions{
		"a": {ID: "a", Agent: agent.Claude, Started: now.Add(-time.Hour)},
		"b": {ID: "b", Agent: agent.Codex, Started: now},
	}
	d.Send(flatte.MenuEvent{ID: mNewAgent})
	d.Settle()
	if got := typedAt(t, queues, 0); got != "codex\r" {
		t.Fatalf("ran %q", got)
	}
}

// One agent on PATH, or none: New Agent Session starts at once with the
// configured command when it is that agent's.
func TestNewAgentSessionStartsWithoutAsking(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, installed, command, runs string
	}{
		{"the one the user set, though others are installed", "codex", "claude --model opus", "claude --model opus"},
		{"a script of the user's", "claude", "my-agent", "my-agent"},
		{"the only one, not the default", "codex", "", "codex"},
		{"the one installed", "claude", "claude --dangerously-skip-permissions", "claude --dangerously-skip-permissions"},
		{"a command naming no adapter", "codex", "/opt/bin/claude --model opus", "/opt/bin/claude --model opus"},
		{"none installed", "", "gemini", "gemini"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			queues, start := agentStarts()
			d, _ := editing(t, "long.txt", withAgentPrograms(tc.installed), start)
			d.State().settings.cfg.Agents.Command = tc.command
			d.Send(flatte.MenuEvent{ID: mNewAgent})
			d.Settle()
			if _, ok := d.Dialog(); ok {
				t.Fatal("asked which agent")
			}
			if got := typedAt(t, queues, 0); got != tc.runs+"\r" {
				t.Fatalf("ran %q, want %q", got, tc.runs)
			}
		})
	}
}

// agentReportFrom is hookReport from another agent, normalized as the
// receiver delivers it.
func agentReportFrom(k agent.Kind, name, session, terminal string, sec int, kv ...string) agent.Event {
	e := hookReport(name, session, terminal, sec, kv...)
	e.Agent = k
	return e.Normalized()
}

// otherHooksAt points Codex's and Gemini CLI's hooks at files in dir.
func otherHooksAt(dir string) testOption {
	return func(d *deps) {
		d.agentHooksPath = func(k agent.Kind) (string, error) { return dir + "/" + string(k) + ".json", nil }
	}
}

// Connect Another Agent… asks which, then asks before writing that agent's
// settings; its menu item then disconnects it.
func TestConnectAnotherAgentPicksThenInstalls(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path, pathDeps := testAgentSettings(t)
	os.Remove(path)
	d := flatest.Start(App(testState(t, copyFixture(t), pathDeps, otherHooksAt(dir))), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	text := frameText(d.Frame())
	for _, want := range []string{"Connect an agent", "Connect Claude Code…", "Connect Another Agent…"} {
		if !strings.Contains(text, want) {
			t.Fatalf("lacks %q:\n%s", want, text)
		}
	}
	clickText(t, d, "Connect Another Agent…", 60, 160, flatte.MouseLeft, 1)
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || strings.Join(dlg.Alert.Buttons, ",") != "Codex,Gemini CLI,Claude Code,Cancel" {
		t.Fatalf("no picker: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: 0}) // Codex
	d.Settle()
	dlg, ok = d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Message, "codex.json") || !strings.Contains(dlg.Alert.Message, "/hooks") || !strings.Contains(dlg.Alert.Message, "hooks.json.penne-backup") {
		t.Fatalf("no consent alert for Codex: %+v", dlg.Alert)
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel
	d.Settle()
	if _, err := os.Stat(dir + "/codex.json"); err == nil {
		t.Fatal("Cancel wrote Codex's hooks")
	}
	d.Send(flatte.MenuEvent{ID: mConnectGemini})
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if _, all, err := agent.AdapterOf(agent.Gemini).Installed(dir + "/gemini.json"); !all || err != nil || !s.agents.hookStatusOf(agent.Gemini).installed {
		t.Fatalf("Gemini CLI not connected: %v %v", all, err)
	}
	if some, _, _ := agent.Installed(path); some || s.agents.installed {
		t.Fatal("connecting Gemini CLI touched Claude Code's settings")
	}
	if menuLabel(s, mConnectGemini) != "Disconnect Gemini CLI" || menuLabel(s, mConnectCodex) != "Connect Codex…" {
		t.Fatalf("menu: %q %q", menuLabel(s, mConnectGemini), menuLabel(s, mConnectCodex))
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "Run gemini in a terminal") {
		t.Fatalf("the empty pane does not say what to run:\n%s", text)
	}
	d.Send(flatte.MenuEvent{ID: mConnectGemini})
	d.Settle()
	if some, _, _ := agent.AdapterOf(agent.Gemini).Installed(dir + "/gemini.json"); some || s.agents.hookStatusOf(agent.Gemini).installed {
		t.Fatal("Disconnect left Gemini CLI's hook")
	}
}

// menuLabel is the label of menu item id.
func menuLabel(s *State, id string) string {
	for _, m := range Menus(s) {
		for _, it := range m.Items {
			if it.ID == id {
				return it.Label
			}
		}
	}
	return ""
}

// Codex's and Gemini CLI's sessions show beside Claude Code's, each with
// its agent's mark and name, in the state their reports put them.
func TestOtherAgentsSessionsShow(t *testing.T) {
	t.Parallel()
	reports := withReports(t,
		hookReport("UserPromptSubmit", "c1", "", 1, "prompt", "tidy the claude docs"),
		agentReportFrom(agent.Codex, "UserPromptSubmit", "x1", "", 2, "prompt", "port the lexer to codex"),
		agentReportFrom(agent.Codex, "PermissionRequest", "x1", "", 3, "tool_name", "Bash"),
		agentReportFrom(agent.Gemini, "BeforeAgent", "g1", "", 4, "prompt", "explain the gemini build"),
		agentReportFrom(agent.Gemini, "AfterAgent", "g1", "", 5),
	)
	d := flatest.Start(App(testState(t, copyFixture(t), reports)), 200)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	if s.agents.sessions["x1"].State != agent.NeedsPermission || s.agents.sessions["g1"].State != agent.Idle || s.agents.sessions["x1"].Agent != agent.Codex {
		t.Fatalf("states %v %v", s.agents.sessions["x1"].State, s.agents.sessions["g1"].State)
	}
	text := frameText(d.Frame())
	for _, want := range []string{"tidy the claude docs", "port the lexer to codex", "explain the gemini build", "✻ claude  ⬡ codex  ◇ gemini"} {
		if !strings.Contains(text, want) {
			t.Fatalf("lacks %q:\n%s", want, text)
		}
	}
	for k, want := range map[string]agent.Kind{"c1": agent.Claude, "x1": agent.Codex, "g1": agent.Gemini} {
		head := cardRowContent(s.agentRow(s.agents.sessions[k], true))[0].(layout.Row).Children
		icon, ok := head[len(head)-1].(layout.Icon)
		if !ok || icon.Name != agentMarks[want].icon || icon.Tooltip != agent.AdapterOf(want).Name {
			t.Fatalf("%s: mark %+v", k, head[len(head)-1])
		}
	}
}

// Resuming an ended Codex session types Codex's resume command.
// Kept serial: it uses a real PTY.
func TestResumeRunsTheSessionsAgent(t *testing.T) {
	d := flatest.Start(App(testState(t, copyFixture(t), withShell(t, `read line; echo "got:$line"`))), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	s.agents.sessions["x-1"] = &agent.Session{ID: "x-1", Agent: agent.Codex, Cwd: s.rootAbs(), Root: s.rootAbs(), Goal: "port the lexer", State: agent.Done}
	d.Send(key(flatte.KeyDown)) // lay the list out
	clickText(t, d, "▶", 60, 160, flatte.MouseLeft, 1)
	if len(s.terms.list) != 1 {
		t.Fatalf("terminals %d", len(s.terms.list))
	}
	if out := s.terms.list[0].screen.Render(); !strings.Contains(out, "got:codex resume x-1") {
		t.Fatalf("typed:\n%s", out)
	}
}

// An agent's mark means that agent alone: no two agents share one, and
// none is the row's "attach the zmx session" terminal mark, in either
// host's spelling.
func TestAgentMarksMeanOneThing(t *testing.T) {
	t.Parallel()
	icons, glyphs := map[layout.IconName]agent.Kind{layout.IconTerminal: ""}, map[string]agent.Kind{">_": ""}
	for k, m := range agentMarks {
		if other, ok := icons[m.icon]; ok {
			t.Errorf("%s's icon is %q's too", k, other)
		}
		if other, ok := glyphs[m.glyph]; ok {
			t.Errorf("%s's glyph %q is %q's too", k, m.glyph, other)
		}
		icons[m.icon], glyphs[m.glyph] = k, k
		switch m.icon { // a mark, not a direction: an arrow reads as a disclosure beside a row's actions
		case layout.IconChevronRight, layout.IconChevronLeft, layout.IconChevronUp, layout.IconChevronDown,
			layout.IconArrowRight, layout.IconArrowLeft, layout.IconArrowUp, layout.IconArrowDown, layout.IconPlay:
			t.Errorf("%s's mark is an arrow", k)
		}
		if strings.ContainsAny(m.glyph, "›>▶→") {
			t.Errorf("%s's glyph %q is an arrow", k, m.glyph)
		}
	}
}

// In a window the agents' key leaves the state legend's gap between each
// mark and its name.
func TestAgentKeyGapsMarkAndName(t *testing.T) {
	t.Parallel()
	shown := []*agent.Session{{ID: "a", Agent: agent.Claude}, {ID: "b", Agent: agent.Codex}}
	m := layout.Metrics{Column: 8, Line: 16, Step: 6, DefaultPadding: true}
	var icon, text []layout.PointRect
	for _, op := range layout.LayoutScene(agentKey(shown), 400, 40, m).Ops {
		switch op := op.(type) {
		case layout.IconOp:
			icon = append(icon, op.Rect)
		case layout.TextOp:
			text = append(text, op.Rect)
		}
	}
	if len(icon) != 2 || len(text) != 2 {
		t.Fatalf("%d marks, %d names", len(icon), len(text))
	}
	for i := range icon {
		if gap := text[i].X - (icon[i].X + icon[i].W); gap < 4 {
			t.Errorf("mark %d: %v between it and its name", i, gap)
		}
	}
}

// New Agent Session Here starts the agent New Agent Session would, in the
// folder, and asks when that would.
func TestNewAgentSessionHereChoosesTheSameAgent(t *testing.T) {
	t.Parallel()
	here := func(d *flatest.Driver[State]) {
		d.Send(flatte.MenuEvent{ID: actAgentHere + actSep + d.State().rootAbs()})
		d.Settle()
	}
	queues, start := agentStarts()
	d, _ := editing(t, "long.txt", withAgentPrograms("codex"), start)
	here(d)
	if got := typedAt(t, queues, 0); got != "codex\r" {
		t.Errorf("with Codex alone it ran %q", got)
	}

	queues, start = agentStarts()
	d, _ = editing(t, "long.txt", withAgentPrograms("claude", "codex"), start)
	here(d)
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || dlg.Alert.Title != "Start which agent?" {
		t.Fatalf("not asked: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	d.Settle()
	here(d) // the last used
	if a, b := typedAt(t, queues, 0), typedAt(t, queues, 1); a != "codex\r" || b != "codex\r" {
		t.Errorf("ran %q, then %q", a, b)
	}
}
