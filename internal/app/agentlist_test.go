package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/term"
)

func wroteFile(session, cwd, file string, sec int) agent.Event {
	return agent.Event{Name: "PostToolUse", At: time.Unix(int64(sec), 0), Payload: map[string]any{
		"hook_event_name": "PostToolUse", "session_id": session, "cwd": cwd, "tool_name": "Edit",
		"tool_input": map[string]any{"file_path": file}}}
}

// A session begun in one repo that edits another shows both, with their
// branches, and each one's changes open on their own.
func TestSessionShowsEveryRepoItWorksIn(t *testing.T) {
	t.Parallel()
	base := gitWorkspace(t, map[string]string{"notes.md": "a\n"}, nil)
	api := gitWorkspace(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}, map[string]string{"a.txt": "agent\n", "b.txt": "mine\n"})
	gitIn(t, api, "checkout", "-q", "-b", "feat/auth")
	reports := withReports(t,
		hookReport("UserPromptSubmit", "s1", "", 1, "cwd", base, "prompt", "move billing to auth"),
		wroteFile("s1", base, filepath.Join(api, "a.txt"), 2),
		hookReport("UserPromptSubmit", "s1", "", 3, "cwd", base, "prompt", "yep"),
	)
	d := openWorkspace(t, base, 200, reports)
	d.State().sizes.sessionsW = 60
	text := frameText(d.Frame())
	name := filepath.Base(api)
	for _, want := range []string{"move billing to auth", "› yep", name + " · feat/auth", "1 file"} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame lacks %q:\n%s", want, text)
		}
	}
	if n := strings.Count(text, "1 file"); n != 1 {
		t.Fatalf("%d reviews, want only the changed repo's:\n%s", n, text)
	}
	clickText(t, d, "1 file", 0, 200, flatte.MouseLeft, 1)
	cl := d.State().shownChanges()
	if cl == nil || len(cl.rows) != 1 || cl.rows[0].Path != "a.txt" {
		t.Fatalf("the repo's list: %+v", cl)
	}
}

func TestRenameSession(t *testing.T) {
	t.Parallel()
	d := flatest.Start(App(testState(t, copyFixture(t), withReports(t, hookReport("UserPromptSubmit", "s1", "0", 1, "prompt", "refactor the lexer")))), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	s.terms.list = []*terminal{fakeTerminal(t)}
	sess := s.agents.sessions["s1"]
	rename := func(text string, end flatte.Key) {
		t.Helper()
		clickText(t, d, sess.Title(), 60, 160, flatte.MouseLeft, 2)
		if s.agents.renaming != "s1" || s.focused() != PaneSessions {
			t.Fatalf("double-click: renaming %q focus %v", s.agents.renaming, s.focused())
		}
		typeText(d, text) // over the selected title
		d.Send(key(end))
		d.Settle()
	}
	rename("Lexer", flatte.KeyEnter)
	if sess.Name != "Lexer" || s.agents.renaming != "" || s.termName(s.terms.list[0]) != "Lexer" {
		t.Fatalf("name %q, tab %q", sess.Name, s.termName(s.terms.list[0]))
	}
	rename("nope", flatte.KeyEscape)
	if sess.Name != "Lexer" {
		t.Fatalf("Esc kept %q", sess.Name)
	}
	s.terms.open = false
	d.Send(flatte.MenuEvent{ID: mRenameAgent}) // the shown terminal's session
	typeText(d, " ")
	clickText(t, d, "README.md", 0, 40, flatte.MouseLeft, 1) // a press elsewhere keeps it
	if sess.Name != "" || sess.Title() != "refactor the lexer" {
		t.Fatalf("an empty name: %q %q", sess.Name, sess.Title())
	}
}

func TestSessionsOutliveARelaunchAndResume(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	reports := withReports(t, hookReport("UserPromptSubmit", "s-1", "0", 1, "cwd", root, "prompt", "refactor the lexer"))
	d := launch(t, root, stateAt(dir), reports)
	d.State().agents.sessions["s-1"].Name = "Lexer"
	if !d.State().keepState() {
		t.Fatal("not kept")
	}
	d.Close()

	reports = withReports(t)
	var in *term.Queue
	start := func(d *deps) {
		d.startTerm = func(_ []string, _ string, _ []string, _, _ int, q *term.Queue) (term.Process, error) {
			in = q
			return nil, os.ErrNotExist
		}
	}
	d = launch(t, root, stateAt(dir), reports, start)
	s := d.State()
	text := frameText(d.Frame())
	for _, want := range []string{"Ended", "Lexer", "▶"} {
		if !strings.Contains(text, want) {
			t.Fatalf("relaunch lacks %q:\n%s", want, text)
		}
	}
	// A terminal that cannot start leaves the session ended.
	clickText(t, d, "▶", 60, 160, flatte.MouseLeft, 1)
	if in == nil || s.agents.sessions["s-1"].State != agent.Done {
		t.Fatalf("state %v", s.agents.sessions["s-1"].State)
	}
	clickText(t, d, "✕", 125, 160, flatte.MouseLeft, 1)
	if len(s.agents.sessions) != 0 {
		t.Fatal("still listed")
	}
}

func TestAgentsListScrolls(t *testing.T) {
	t.Parallel()
	var evs []agent.Event
	for i := range 30 {
		evs = append(evs, hookReport("UserPromptSubmit", fmt.Sprint("s", i), "", 100-i, "prompt", fmt.Sprintf("work on part %02d", i)))
	}
	d := flatest.Start(App(testState(t, copyFixture(t), withReports(t, evs...))), 160)
	t.Cleanup(d.Close)
	d.Settle()
	if strings.Contains(frameText(d.Frame()), "part 29") {
		t.Fatal("all 30 fit: the test proves nothing")
	}
	r := d.State().rects[idAgentsView]
	for range 60 {
		d.Send(flatte.MouseEvent{X: r.X + 3, Y: r.Y + 3, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, "part 29") || strings.Contains(text, "part 00") {
		t.Fatalf("not at the end:\n%s", text)
	}
}

func TestWaitingTimeIsShown(t *testing.T) {
	t.Parallel()
	reports := withReports(t, hookReport("UserPromptSubmit", "s1", "", 1, "prompt", "run the migration"), hookReport("PermissionRequest", "s1", "", 2, "tool_name", "Bash"),
		hookReport("UserPromptSubmit", "s2", "", 2+4*60, "prompt", "something else entirely"))
	d := flatest.Start(App(testState(t, copyFixture(t), reports)), 160)
	t.Cleanup(d.Close)
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, " 4m") {
		t.Fatalf("no waiting time:\n%s", text)
	}
	for d, want := range map[time.Duration]string{-time.Hour: "", 59 * time.Second: "", time.Minute: "1m", 90 * time.Minute: "1h", 50 * time.Hour: "2d"} {
		if got := ago(d); got != want {
			t.Errorf("ago(%v) = %q", d, got)
		}
	}
}

func TestSubagentsShowUnderTheirSession(t *testing.T) {
	t.Parallel()
	evs := []agent.Event{hookReport("UserPromptSubmit", "s1", "", 1, "prompt", "look into the auth flow")}
	for i := range 8 {
		evs = append(evs, hookReport("SubagentStart", "s1", "", 2, "agent_id", fmt.Sprint("a", i), "agent_type", fmt.Sprint("Kind", i)))
	}
	evs = append(evs, hookReport("PermissionRequest", "s1", "", 3, "agent_id", "a7", "tool_name", "Bash"))
	d := flatest.Start(App(testState(t, copyFixture(t), withReports(t, evs...))), 160)
	t.Cleanup(d.Close)
	d.Settle()
	text := frameText(d.Frame())
	for _, want := range []string{"↳ Kind0", "↳ Kind7", "asks Bash", "+3 more"} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Kind5") || strings.Index(text, "Kind7") > strings.Index(text, "Kind0") {
		t.Fatalf("the asking one is not first of six lines:\n%s", text)
	}
}

// Hooks an older Penne installed keep working, and offer the new events.
func TestOlderHooksOfferAnUpdate(t *testing.T) {
	t.Parallel()
	path, pathDeps := testAgentSettings(t)
	t.Cleanup(func() { os.Remove(path); os.Remove(path + ".penne-backup") })
	if err := agent.Install(path); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), `"SubagentStart"`, `"Other"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	reports := withReports(t, hookReport("UserPromptSubmit", "s1", "", 1, "prompt", "refactor the lexer"))
	d := flatest.Start(App(testState(t, copyFixture(t), pathDeps, reports)), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	if !s.agents.installed || !s.agents.outdated || connectLabel(s) != "Update Claude Code Connection…" {
		t.Fatalf("installed %v outdated %v, menu %q", s.agents.installed, s.agents.outdated, connectLabel(s))
	}
	clickText(t, d, "Update connection…", 60, 160, flatte.MouseLeft, 1)
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if _, all, _ := agent.Installed(path); !all || s.agents.outdated || connectLabel(s) != "Disconnect Claude Code" {
		t.Fatal("not updated")
	}
	d.Send(flatte.MenuEvent{ID: mConnectClaude})
	d.Settle()
	if some, _, _ := agent.Installed(path); some || s.agents.installed {
		t.Fatal("Disconnect left a hook")
	}
}

func withListing(t *testing.T, ls ...agent.Listed) testOption {
	t.Helper()
	items := slices.Clone(ls)
	return func(d *deps) {
		d.listAgents = func(context.Context, string) ([]agent.Listed, error) { return slices.Clone(items), nil }
	}
}

// Without hooks, Claude Code's own listing fills the pane: sessions in the
// workspace first, the rest of the machine's under Elsewhere.
func TestListedSessionsShowWithoutHooks(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, map[string]string{"a.txt": "b\n"})
	listing := withListing(t,
		agent.Listed{SessionID: "far", Cwd: "/somewhere/web", Name: "web-work", Status: "waiting", WaitingFor: "dialog open"},
		agent.Listed{SessionID: "near", Cwd: root, Name: "near-work", Status: "busy"},
	)
	d := openWorkspace(t, root, 200, listing)
	text := frameText(d.Frame())
	near, label, far := strings.Index(text, "near-work"), strings.Index(text, "ELSEWHERE"), strings.Index(text, "web-work")
	if near < 0 || label < near || far < label {
		t.Fatalf("order %d %d %d:\n%s", near, label, far, text)
	}
	for _, want := range []string{"dialog open", "Connect Claude Code"} {
		if !strings.Contains(text, want) {
			t.Fatalf("lacks %q:\n%s", want, text)
		}
	}
	clickText(t, d, "All changes", 0, 200, flatte.MouseLeft, 1)
	if cl := d.State().shownChanges(); cl == nil || cl.session != "" || len(cl.rows) != 1 {
		t.Fatalf("the folder's changes: %+v", cl)
	}
}

// Hooks that are installed yet never run are said to be blocked, with what
// an administrator needs.
func TestBlockedHooksAreExplained(t *testing.T) {
	t.Parallel()
	path, pathDeps := testAgentSettings(t)
	t.Cleanup(func() { os.Remove(path); os.Remove(path + ".penne-backup") })
	if err := agent.Install(path); err != nil {
		t.Fatal(err)
	}
	d := flatest.Start(App(testState(t, copyFixture(t), pathDeps)), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	s.agents.sessions["s"] = &agent.Session{ID: "s", Root: s.rootAbs(), Label: "x", Listed: true, Terminal: "0", State: agent.Working, Silent: true}
	d.Send(key(flatte.KeyDown))
	clickText(t, d, "Copy hook for", 60, 160, flatte.MouseLeft, 1)
	if !strings.Contains(s.notice, "administrator") {
		t.Fatalf("notice %q", s.notice)
	}
	s.agents.sessions["s"].Silent = false
	if strings.Contains(frameText(d.Frame()), "Copy hook for") {
		t.Fatal("still said to be blocked")
	}
}

func TestListingBacksOffWhenItFails(t *testing.T) {
	t.Parallel()
	n := 0
	listing := func(d *deps) {
		d.listAgents = func(context.Context, string) ([]agent.Listed, error) { n++; return nil, os.ErrNotExist }
	}
	app := App(testState(t, copyFixture(t), listing))
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
		if k, ok := ev.(flatte.KeyEvent); ok && k.Key == flatte.KeyF12 {
			s.listSessions(fx)
			return
		}
		handle(s, ev, fx)
	}
	d := flatest.Start(app, 160)
	t.Cleanup(d.Close)
	d.Settle()
	for range 2 + retryPolls {
		d.Send(key(flatte.KeyF12))
		d.Settle()
	}
	if n != maxListFailures {
		t.Fatalf("asked %d times", n)
	}
	d.Send(key(flatte.KeyF12))
	d.Settle()
	if n != maxListFailures+1 {
		t.Fatal("never asks again")
	}
}

// The changes button says what it shows in its tooltip.
func TestAgentRowButtons(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	tips := func(sess *agent.Session) string {
		return fmt.Sprintf("%+v", s.agentPlaces(sess))
	}
	sess := &agent.Session{ID: "a", State: agent.Working, Reported: true, Places: []agent.Place{{Top: "/x/lib", Files: 4}, {Top: "/x/app"}}}
	if got := tips(sess); !strings.Contains(got, "Review the 4 files this session changed in /x/lib") || strings.Contains(got, "changed in /x/app") {
		t.Errorf("several repos: %s", got)
	}
	sess = &agent.Session{ID: "a", State: agent.Done, Reported: true, Places: []agent.Place{{Top: "/x/lib", Files: 1}}}
	if got := tips(sess) + fmt.Sprintf("%+v", s.agentRow(sess, true)); !strings.Contains(got, "Review the file this") || !strings.Contains(got, "continue this session") {
		t.Errorf("ended: %s", got)
	}
	sess = &agent.Session{ID: "a", State: agent.Open, Listed: true, Places: []agent.Place{{Top: "/x/lib"}}}
	if got := tips(sess); !strings.Contains(got, "is not known") {
		t.Errorf("no reports: %s", got)
	}
	if got := s.agentPlaces(&agent.Session{ID: "a"}); len(got) != 0 {
		t.Errorf("no place yet: %d lines, want none (the state is on the title line)", len(got))
	}
}

// In a window a session's lines are evenly spaced and centered on the
// pane's card: as much room above the first as below the last, whatever
// buttons it has.
func TestAgentRowIsCenteredVertically(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	sess := &agent.Session{ID: "a", Goal: "fix it", Prompt: "and this", State: agent.Done, Reported: true, Places: []agent.Place{{Top: "/x/lib", Files: 1}}}
	m := layout.Metrics{Column: 8, Line: 19, Step: 8, ControlHeight: 26, DefaultPadding: true}
	card := kit.Section{ID: "card", Card: true, Flush: true, Children: []layout.Node{s.agentRow(sess, true)}}.Layout()
	rects := layout.LayoutScene(layout.Col{Children: []layout.Node{card, layout.NewSpacer()}}, 400, 300, m).Rects
	box, row, first, last := rects["card"], rects[agentPrefix+"a"], rects[agentForgetPrefix+"a"], rects[agentChangesPrefix+"a\x00/x/lib"]
	above, below := first.Y-m.Line-box.Y, box.Y+box.H-last.Y-last.H
	if above <= 0 || above != below {
		t.Errorf("%v above, %v below", above, below)
	}
	if want := 4*m.Line + 2*m.Step; row.H != want { // its lines and a step above and below, inside its selection
		t.Errorf("row is %v tall, want its four lines and its padding: %v", row.H, want)
	}
}

// A session and the terminal it runs in carry the same number; a click on
// the session shows that terminal and points at it for a moment.
func TestClickingAnAgentPointsAtItsTerminal(t *testing.T) {
	t.Parallel()
	reports := withReports(t,
		hookReport("UserPromptSubmit", "s1", "0", 1, "prompt", "first job"),
		hookReport("UserPromptSubmit", "s2", "7", 2, "prompt", "second job"))
	d := flatest.Start(App(testState(t, copyFixture(t), reports)), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	one, two := fakeTerminal(t), fakeTerminal(t)
	two.id = 7
	addFakeTerminal(s, one)
	addFakeTerminal(s, two)
	fill := func(id string) layout.Fill {
		return cardRowOf(s.agentRow(s.agents.sessions[id], true)).Box.Fill
	}
	number := func(id string) string {
		tm := s.terminalOf(s.agents.sessions[id])
		return s.termNumber(tm).(layout.Label).Text
	}
	if number("s1") != "1" || number("s2") != "2" {
		t.Errorf("numbers %s and %s", number("s1"), number("s2"))
	}
	if fill("s1") != 0 || fill("s2") != 0 {
		t.Error("a session is marked while no terminal shows")
	}
	clickText(t, d, "second job", 60, 160, flatte.MouseLeft, 1)
	if !s.terms.open || s.terms.current() != two || s.focused() != PaneTerminal || s.terms.pointed != two {
		t.Fatalf("after the click: open %v cur %d focus %v pointed %v", s.terms.open, s.terms.cur, s.focused(), s.terms.pointed)
	}
	if fill("s1") != 0 || fill("s2") == 0 {
		t.Error("the shown terminal's session is not the marked one")
	}
	text := frameText(d.Frame())
	if !strings.Contains(text, " 2  second job") && !strings.Contains(text, " 2 second job") {
		t.Errorf("no number on the row:\n%s", text)
	}
	d.Advance(pointFor)
	d.Settle()
	if s.terms.pointed != nil {
		t.Fatal("still pointing")
	}
	s.agents.sessions["s2"].End(time.Unix(9, 0))
	if s.terminalOf(s.agents.sessions["s2"]) != nil {
		t.Error("an ended session still has a terminal")
	}
	// The click also selected it, for Files to follow: it stays marked
	// until another is selected or the selection is cleared.
	if fill("s2") == 0 {
		t.Error("the selected session lost its mark when it ended")
	}
	s.selectAgent("")
	if fill("s2") != 0 {
		t.Error("an ended, unselected session is marked")
	}
}

// The legend follows the sessions in the same scroll, whether or not they
// fill the pane.
func TestAgentsLegendFollowsSessionsInScroll(t *testing.T) {
	t.Parallel()
	root := copyFixture(t)
	var evs []agent.Event
	for i := range 2 {
		evs = append(evs, hookReport("UserPromptSubmit", fmt.Sprint("s", i), "", i+1, "cwd", root, "prompt", fmt.Sprint("task ", i)))
	}
	d := flatest.Start(App(testState(t, root, withReports(t, evs...))), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	body, leg, rows := s.rects[idAgentsBody], s.rects[idAgentsLegend], s.rects[idAgentsRows]
	if leg.Y < rows.Y+rows.H || leg.Y+leg.H >= body.Y+body.H-1 {
		t.Fatalf("few: legend should follow the short list inside its scroll: legend %+v, body %+v, rows %+v", leg, body, rows)
	}
	for i := 2; i < 30; i++ {
		s.agents.sessions.Apply(hookReport("UserPromptSubmit", fmt.Sprint("s", i), "", i+1, "cwd", root, "prompt", fmt.Sprint("task ", i)))
	}
	for range 3 {
		d.Send(key(flatte.KeyDown))
	}
	body, leg, rows = s.rects[idAgentsBody], s.rects[idAgentsLegend], s.rects[idAgentsRows]
	if rows.H < body.H || leg.Y < rows.Y+rows.H {
		t.Fatalf("many: legend %+v, body %+v, rows %+v", leg, body, rows)
	}
}

func TestAgentOpenHasItsOwnStateColor(t *testing.T) {
	t.Parallel()
	covered := make(map[agent.State]int)
	for _, group := range stateLegend {
		for _, st := range group.states {
			covered[st]++
			if got := stateColor(st); got != group.color {
				t.Errorf("stateColor(%s) = %v, group %q uses %v", st, got, group.label, group.color)
			}
		}
	}
	for st := agent.Starting; st <= agent.Open; st++ {
		if covered[st] != 1 {
			t.Errorf("state %s belongs to %d groups", st, covered[st])
		}
	}
	var open, ended *agentStateGroup
	for i := range stateLegend {
		switch stateLegend[i].label {
		case "Open":
			open = &stateLegend[i]
		case "Ended":
			ended = &stateLegend[i]
		}
	}
	if open == nil || ended == nil || open.color == ended.color {
		t.Fatalf("Open and Ended need distinct legend groups: Open=%+v Ended=%+v", open, ended)
	}
}

// In a terminal the compact state dot follows the title.
func TestAgentStateDotIsAtTheTopRight(t *testing.T) {
	t.Parallel()
	d := flatest.Start(App(testState(t, copyFixture(t))), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	s.agents.sessions["s"] = &agent.Session{ID: "s", Root: s.rootAbs(), Label: "tidy the parser", Listed: true, State: agent.Working}
	for _, line := range strings.Split(frameText(d.Frame()), "\n") {
		if at := strings.Index(line, "tidy the parser"); at >= 0 {
			if dot := strings.LastIndex(line, "●"); dot < at {
				t.Fatalf("dot not after the title: %q", line)
			}
			return
		}
	}
	t.Fatal("card not shown")
}

func TestAgentCardNamesItsState(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	for state := agent.Starting; state <= agent.Open; state++ {
		sess := &agent.Session{ID: "a", Goal: "port the terminal tabs", State: state, Reported: true}
		content := cardRowContent(s.agentRow(sess, true))
		status := false
		for i, n := range content {
			if row, ok := n.(layout.Row); ok {
				for _, child := range row.Children {
					if label, ok := child.(layout.Label); ok && label.Text == state.String() && i > 0 {
						status = true
					}
				}
			}
		}
		if !status {
			t.Errorf("no separate status for %s", state)
		}
	}
}
