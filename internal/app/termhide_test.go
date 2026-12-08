package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/zmx"
)

// twoAgentTerminals starts an app whose sessions s1 ("first job") and s2
// ("second job") run in terminals 0 and 7, both tabs of one pane.
func twoAgentTerminals(t *testing.T, options ...testOption) (*flatest.Driver[State], *terminal, *terminal) {
	t.Helper()
	reports := withReports(t,
		hookReport("UserPromptSubmit", "s1", "0", 1, "prompt", "first job"),
		hookReport("UserPromptSubmit", "s2", "7", 2, "prompt", "second job"))
	d := flatest.Start(App(testState(t, copyFixture(t), append(options, reports)...)), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	one, two := fakeTerminal(t), fakeTerminal(t)
	two.id = 7
	addFakeTerminal(s, one)
	addFakeTerminal(s, two)
	s.terms.open = true
	s.showTerminal(one)
	d.Settle()
	return d, one, two
}

// terminalTabs is how many terminal tabs the panes have.
func terminalTabs(s *State) int {
	n := 0
	for _, p := range s.panes {
		for _, tab := range p.tabs {
			if tab.terminal != nil {
				n++
			}
		}
	}
	return n
}

// The row's hide action takes the session's terminal out of the tabs, its
// shell running on; a click on the session brings it back in front.
func TestHiddenAgentTerminalComesBackOnClick(t *testing.T) {
	t.Parallel()
	d, one, two := twoAgentTerminals(t)
	s := d.State()
	clickText(t, d, "second job", 60, 160, flatte.MouseLeft, 1)
	if s.terms.current() != two {
		t.Fatal("the click did not show its terminal")
	}
	if strings.Contains(frameText(d.Frame()), "−") {
		t.Fatal("a hide action crowds the title line")
	}
	clickTarget(t, d, agentTermPrefix+"s2") // the shown terminal's chip hides it
	if !s.terminalHidden(two) || terminalTabs(s) != 1 || !slices.Contains(s.terms.list, two) || two.exited {
		t.Fatalf("hidden %v, %d tabs, kept %v", s.terminalHidden(two), terminalTabs(s), slices.Contains(s.terms.list, two))
	}
	if s.terms.current() != one || !s.terms.open {
		t.Fatalf("current %v, open %v", s.terms.current() == one, s.terms.open)
	}
	if s.focused() == PaneTerminal && s.terms.current() == two {
		t.Fatal("focus stayed on the hidden terminal")
	}
	if chip := s.termNumber(two).(layout.Label); chip.Box.Fill != layout.FillNone || chip.Text != "2" {
		t.Fatalf("the hidden terminal's number: %+v", chip)
	}
	if got := labels(s, agentPrefix+"s2"); !slices.Contains(got, "Show Terminal") || slices.Contains(got, "Hide Terminal") {
		t.Fatalf("menu %q", got)
	}
	clickTarget(t, d, agentTermPrefix+"s2") // the bare number shows it again
	if s.terminalHidden(two) || s.terms.current() != two || s.terms.pointed != two {
		t.Fatal("the hidden number's click did not show it")
	}
	s.hideTab(two)
	clickText(t, d, "second job", 60, 160, flatte.MouseLeft, 1) // and so does the row
	if s.terminalHidden(two) || s.terms.current() != two || s.focused() != PaneTerminal || s.terms.pointed != two {
		t.Fatalf("after the click: hidden %v, focus %v", s.terminalHidden(two), s.focused())
	}
}

// Hiding the last terminal in view closes the panel; Terminal ▸ Show
// Hidden Terminals gives every hidden one its tab back. Next Terminal
// passes hidden ones.
func TestShowHiddenTerminals(t *testing.T) {
	t.Parallel()
	d, one, two := twoAgentTerminals(t)
	s := d.State()
	pick(t, d, tabTarget(s, s.terminalPane(one), 0), "Hide Terminal")
	if !s.terminalHidden(one) || s.terms.current() != two {
		t.Fatal("Hide Terminal in the tab's menu")
	}
	s.stepTerminal(1)
	if s.terms.current() != two {
		t.Fatal("Next Terminal showed a hidden one")
	}
	d.Send(flatte.MenuEvent{ID: mHideTerm})
	d.Settle()
	if s.terms.open || terminalTabs(s) != 0 || len(s.terms.list) != 2 {
		t.Fatalf("open %v, %d tabs, %d terminals", s.terms.open, terminalTabs(s), len(s.terms.list))
	}
	if strings.Contains(frameText(d.Frame()), "›1") {
		t.Fatalf("a hidden terminal's tab shows:\n%s", frameText(d.Frame()))
	}
	d.Send(flatte.MenuEvent{ID: mShowHiddenTerms})
	d.Settle()
	if !s.terms.open || terminalTabs(s) != 2 || s.terms.current() != one || s.focused() != PaneTerminal {
		t.Fatalf("open %v, %d tabs", s.terms.open, terminalTabs(s))
	}
}

// A hidden terminal whose shell or agent ends comes back to the tabs, in
// the background: nothing else would bring it back.
func TestHiddenTerminalReturnsWhenItsAgentEnds(t *testing.T) {
	t.Parallel()
	d, one, two := twoAgentTerminals(t)
	s := d.State()
	s.hideTab(two)
	live := s.liveTerminals()
	s.agents.sessions["s2"].End(time.Unix(9, 0))
	s.returnEnded(live)
	if s.terminalHidden(two) || s.terms.current() != one {
		t.Fatalf("hidden %v; current changed %v", s.terminalHidden(two), s.terms.current() != one)
	}
	s.hideTab(one)
	s.clientExited(one, termExit{code: 0}, flatte.Effects[State]{})
	if s.terminalHidden(one) || !one.exited {
		t.Fatal("an exited hidden shell stayed hidden")
	}
}

// With agent terminals on demand, an agent's terminal leaves the tabs when
// another one shows in front of it, and comes back when its session is
// clicked. A plain shell stays.
func TestAgentTerminalsOnDemand(t *testing.T) {
	t.Parallel()
	d, one, two := twoAgentTerminals(t)
	s := d.State()
	plain := fakeTerminal(t)
	plain.id = 9
	addFakeTerminal(s, plain)
	s.settings.cfg.Agents.TerminalsOnDemand = true
	d.Send(flatte.MenuEvent{ID: mNextTerm}) // from one to two: one hides
	d.Settle()
	if !s.terminalHidden(one) || s.terms.current() != two {
		t.Fatalf("one hidden %v, current two %v", s.terminalHidden(one), s.terms.current() == two)
	}
	d.Send(flatte.MenuEvent{ID: mNextTerm}) // to the plain shell: two hides
	d.Settle()
	if !s.terminalHidden(two) || s.terms.current() != plain {
		t.Fatal("two stayed")
	}
	d.Send(flatte.MenuEvent{ID: mNextTerm})
	d.Settle()
	if s.terminalHidden(plain) || s.terms.current() != plain {
		t.Fatal("a plain shell hid, or Next showed a hidden one")
	}
	clickText(t, d, "first job", 60, 160, flatte.MouseLeft, 1)
	if s.terminalHidden(one) || s.terms.current() != one || !s.terminalHidden(two) {
		t.Fatalf("after the click: one hidden %v", s.terminalHidden(one))
	}
}

// A session in a zmx session no terminal here shows is matched by its
// process and attached in a new terminal on a click; closing that terminal
// leaves a session Penne did not make running.
func TestZmxSessionAttachesOnClick(t *testing.T) {
	t.Parallel()
	listing := withListing(t, agent.Listed{SessionID: "z", Cwd: "/work/z", Name: "elsewhere-job", Pid: 900, Status: "busy"})
	zmxSessions := func(d *deps) {
		d.listSessions = func(context.Context, string) (map[string]zmx.Session, error) {
			return map[string]zmx.Session{"work": {Name: "work", Pid: 800}}, nil
		}
		d.processParents = func(context.Context) map[int]int { return map[int]int{900: 850, 850: 800, 800: 1} }
	}
	s := testState(t, copyFixture(t), listing, zmxSessions)
	f := withFakeZmx(s)
	d := flatest.Start(App(s), 160)
	t.Cleanup(d.Close)
	d.Settle()
	sess := s.agents.sessions["z"]
	if sess == nil || sess.Zmx != "work" || sess.Terminal != "" {
		t.Fatalf("listed %+v", sess)
	}
	if !strings.Contains(s.agentRow(sess, false).(layout.Col).Tooltip, "zmx session work") {
		t.Fatal("the row does not say where it runs")
	}
	clickTarget(t, d, agentTermPrefix+"z") // the terminal icon attaches it
	if len(s.terms.list) != 1 {
		t.Fatalf("%d terminals", len(s.terms.list))
	}
	tm := s.terms.list[0]
	if tm.session != "work" || !slices.Contains(f.argvs[0], "work") || f.argvs[0][1] != "attach" {
		t.Fatalf("attached %q", f.argvs)
	}
	if tm.label != "elsewhere-job" || tm.histName != "" {
		t.Fatalf("label %q, history %q", tm.label, tm.histName)
	}
	s.closeTerminal(0, true)
	for range 100 { // a kill is asked off the loop, at once with no process to wait for
		runtimeGosched()
	}
	if f.wasKilled("work") {
		t.Fatal("closing ended a session Penne did not make")
	}
}

// A session Penne can neither show nor attach says why; an ended one
// points at Resume.
func TestSessionOutsidePenneSaysWhy(t *testing.T) {
	t.Parallel()
	reports := withReports(t, hookReport("UserPromptSubmit", "out", "", 1, "prompt", "outside job"))
	d := flatest.Start(App(testState(t, copyFixture(t), reports)), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	s.agents.sessions["out"].Root = s.rootAbs()
	d.Send(key(flatte.KeyDown))
	clickText(t, d, "outside job", 60, 160, flatte.MouseLeft, 1)
	if !strings.Contains(s.notice, "outside Penne") || len(s.terms.list) != 0 {
		t.Fatalf("notice %q, %d terminals", s.notice, len(s.terms.list))
	}
	s.agents.sessions["out"].End(time.Unix(9, 0))
	d.Send(key(flatte.KeyDown))
	clickText(t, d, "outside job", 60, 160, flatte.MouseLeft, 1)
	if !strings.Contains(s.notice, "Resume") {
		t.Fatalf("notice %q", s.notice)
	}
}

// A hidden zmx terminal stays hidden across a relaunch (its shell runs on
// in the session); a hidden plain shell starts afresh and comes back.
func TestHiddenTerminalsAfterRelaunch(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	withFakeZmx(s)
	fx := flatte.Effects[State]{}
	s.newTerminal(fx)
	s.newTerminal(fx)
	s.hideTab(s.terms.list[0])
	s.hideTab(s.terms.list[1])
	w := s.snapshot()
	w.Terms[1].Session = "" // a plain shell: zmx was off for it

	r := testState(t, s.root)
	withFakeZmx(r)
	r.applyState(w, true, fx)
	if len(r.terms.list) != 2 || !r.terminalHidden(r.terms.list[0]) || r.terminalHidden(r.terms.list[1]) {
		t.Fatalf("%d terminals; hidden %v %v", len(r.terms.list), r.terminalHidden(r.terms.list[0]), r.terminalHidden(r.terms.list[1]))
	}
}
