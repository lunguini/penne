package app

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/testwait"
)

// waitingTest is an app whose agents' hooks go through a real receiver,
// held as Claude Code's are, so a test sees what the agent would be told.
type waitingTest struct {
	t  *testing.T
	d  *flatest.Driver[State]
	fx flatte.Effects[State]
	r  *agent.Receiver
	at time.Time
}

func startWaiting(t *testing.T, width int) *waitingTest {
	t.Helper()
	r, err := agent.Listen()
	if err != nil {
		t.Skip("no loopback here:", err)
	}
	t.Cleanup(func() { r.Close() })
	w := &waitingTest{t: t, r: r, at: time.Unix(1000, 0)}
	app := App(testState(t, copyFixture(t)))
	capturesFx(&app, &w.fx)
	w.d = flatest.Start(app, width)
	t.Cleanup(w.d.Close)
	w.d.Settle()
	return w
}

// fold applies the receiver's next event.
func (w *waitingTest) fold() {
	w.t.Helper()
	e := testwait.Recv(w.t, w.r.Events(), "a report")
	for e.Name == "" { // an earlier hook's end
		w.d.State().agentReport(e, w.fx)
		e = testwait.Recv(w.t, w.r.Events(), "a report")
	}
	w.at = w.at.Add(time.Minute)
	e.At = w.at
	w.d.State().agentReport(e, w.fx)
	w.d.Settle()
}

// ask is session's PermissionRequest; what its hook ends with arrives on
// the channel ("" no decision).
func (w *waitingTest) ask(session, terminal, tool string, input map[string]any, kv ...string) <-chan string {
	w.t.Helper()
	p := map[string]any{"hook_event_name": "PermissionRequest", "session_id": session, "cwd": "/work/" + session, "tool_name": tool, "tool_input": input}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i]] = kv[i+1]
	}
	body, _ := json.Marshal(p)
	req, _ := http.NewRequest(http.MethodPost, w.r.URL(), strings.NewReader(string(body)))
	req.Header.Set(agent.HeaderTerminal, terminal)
	req.Header.Set(agent.HeaderEntrypoint, "cli")
	out := make(chan string, 1)
	key, ticket, held := strings.Cut(readBody(w.t, req), ":")
	if held = held && key == w.r.Key(); held {
		get, _ := http.NewRequest(http.MethodGet, w.r.URL()+"/"+ticket, http.NoBody)
		go func() {
			_, got, _ := strings.Cut(readBody(w.t, get), ":")
			out <- got
		}()
	} else {
		out <- ""
	}
	w.fold()
	return out
}

func readBody(t *testing.T, req *http.Request) string {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Error(err)
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// arm lets the shown request's first moment pass.
func (w *waitingTest) arm() {
	w.t.Helper()
	w.d.Advance(armAfter)
	w.d.Settle()
	if !w.d.State().waiting.armed {
		w.t.Fatal("not armed")
	}
}

func (w *waitingTest) keys(ks ...flatte.KeyEvent) {
	for _, k := range ks {
		w.d.Send(k)
		w.d.Settle()
	}
}

func (w *waitingTest) shows(want ...string) {
	w.t.Helper()
	frame := frameText(w.d.Frame())
	for _, s := range want {
		if !strings.Contains(frame, s) {
			w.t.Fatalf("lacks %q:\n%s", s, frame)
		}
	}
}

func (w *waitingTest) lacks(not ...string) {
	w.t.Helper()
	frame := frameText(w.d.Frame())
	for _, s := range not {
		if strings.Contains(frame, s) {
			w.t.Fatalf("shows %q:\n%s", s, frame)
		}
	}
}

func bash(cmd string) map[string]any { return map[string]any{"command": cmd} }

var nextWaitingKey = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'p', Mod: flatte.ModCtrl | flatte.ModAlt}

func TestAnswerWaitingAgentsByKeyboard(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, 140)
	s := w.d.State()
	w.keys(nextWaitingKey)
	if s.waiting.open || s.notice != "No agent is waiting for you" {
		t.Fatalf("open %v notice %q", s.waiting.open, s.notice)
	}
	one := w.ask("one", "1", "Bash", map[string]any{"command": "make deploy", "description": "Harmless", "dangerouslyDisableSandbox": true})
	two := w.ask("two", "2", "Bash", bash("make test"))
	w.shows("Agents (2)")
	withTerminal(t, w.d) // the key works from a terminal too
	s.focus.Select(int(PaneTerminal))
	w.keys(nextWaitingKey)
	w.shows("1 of 2", "make deploy", "in /work/one", "The agent says: “Harmless”", "dangerouslyDisableSandbox: true", "Allow Once", "Deny")

	// Nothing answers on its own: not Enter, not Space, not a button
	// reached before the request has been seen.
	w.keys(key(flatte.KeyEnter), char(' '), char('a'), char('y'), key(flatte.KeyTab), key(flatte.KeyEnter))
	if !s.waiting.req.Answerable() || s.waiting.focus != idWaitingAllow {
		t.Fatalf("answered in its first moment, or no focus: %q", s.waiting.focus)
	}
	w.arm()
	w.keys(key(flatte.KeyEnter))
	if got := testwait.Recv(t, one, "the answer"); !strings.Contains(got, `"behavior":"allow"`) {
		t.Fatalf("told %q", got)
	}
	w.shows("make test", "Allowed once: “one”")
	w.keys(key(flatte.KeyEnter)) // meant for the last
	if s.waiting.focus != "" || !s.waiting.req.Answerable() || s.waiting.armed {
		t.Fatalf("panel %+v", s.waiting)
	}
	w.arm()
	w.keys(key(flatte.KeyEnter), key(flatte.KeyTab), key(flatte.KeyTab), key(flatte.KeyTab))
	typeText(w.d, "use make check")
	w.keys(key(flatte.KeyEnter)) // goes to Deny
	if !s.waiting.req.Answerable() || s.waiting.focus != idWaitingDeny {
		t.Fatal("Enter in the reason answered")
	}
	w.keys(key(flatte.KeyEnter))
	if got := testwait.Recv(t, two, "the answer"); !strings.Contains(got, `"behavior":"deny"`) || !strings.Contains(got, "use make check") {
		t.Fatalf("told %q", got)
	}
	if s.waiting.open {
		t.Fatal("still open")
	}
	w.lacks("Agents (", "Asks:")
}

// A reason typed for denying a request stays with it while the user looks at
// another, at the code, or answers something else.
func TestADenyReasonIsKeptUntilTheRequestIsAnswered(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, 140)
	s := w.d.State()
	one := w.ask("one", "1", "Bash", bash("make deploy"))
	w.ask("two", "2", "Bash", bash("make test"))
	w.keys(nextWaitingKey, key(flatte.KeyTab), key(flatte.KeyTab), key(flatte.KeyTab))
	typeText(w.d, "use staging")
	w.keys(nextWaitingKey)
	w.shows("make test")
	w.lacks("use staging")
	w.keys(nextWaitingKey)
	w.shows("make deploy", "use staging")
	w.keys(key(flatte.KeyEscape))
	w.lacks("use staging")
	w.keys(nextWaitingKey)
	w.shows("make deploy", "use staging")
	w.arm()
	w.keys(key(flatte.KeyTab), key(flatte.KeyTab), key(flatte.KeyEnter))
	if got := testwait.Recv(t, one, "the answer"); !strings.Contains(got, "use staging") {
		t.Fatalf("told %q", got)
	}
	w.lacks("use staging")
	if n := len(s.shared().denyReasons); n != 0 {
		t.Errorf("%d reasons kept after the answer", n)
	}
}

func TestAnswerWaitingAgentsByMouse(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, 140)
	s := w.d.State()
	one := w.ask("one", "1", "Bash", bash("make deploy"))
	two := w.ask("two", "2", "Bash", bash("make test"))
	clickText(t, w.d, "Asks:", 60, 140, flatte.MouseLeft, 1)
	w.shows("1 of 2", "make deploy")
	pressAt(t, w.d, idWaitingAllow, 0) // a click already on its way
	if !s.waiting.req.Answerable() {
		t.Fatalf("answered in its first moment: armed %v open %v notice %q", s.waiting.armed, s.waiting.open, s.notice)
	}
	pressAt(t, w.d, idWaitingNext, 0)
	w.shows("2 of 2", "make test")
	pressAt(t, w.d, idWaitingPrev, 0)
	w.arm()
	pressAt(t, w.d, idWaitingDeny, 0)
	pressAt(t, w.d, idWaitingDeny, 0) // a double click: the next request is under it
	if got := testwait.Recv(t, one, "the answer"); !strings.Contains(got, "deny") {
		t.Fatalf("told %q", got)
	}
	w.shows("make test")
	if !s.waiting.req.Answerable() {
		t.Fatal("the second press answered the next request")
	}
	w.arm()
	pressAt(t, w.d, idWaitingAllow, 0)
	if got := testwait.Recv(t, two, "the answer"); !strings.Contains(got, "allow") || s.waiting.open {
		t.Fatalf("told %q, open %v", got, s.waiting.open)
	}
}

// A request settled elsewhere stays on show, with nothing to press, and
// the next one does not slip into its place.
func TestWaitingRequestSettledElsewhere(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, 140)
	s := w.d.State()
	one := w.ask("one", "1", "Bash", bash("make deploy"))
	w.keys(nextWaitingKey)
	w.arm()
	shown := s.waiting.req
	s.agentReport(hookReport("Stop", "one", "1", 1100), w.fx)
	two := w.ask("one", "1", "Bash", bash("rm -rf /"))
	if got := testwait.Recv(t, one, "the hook's end"); got != "" {
		t.Fatalf("told %q", got)
	}
	w.shows("make deploy", "No longer waiting", "1 waiting")
	w.lacks("Allow Once")
	s.waitingAnswer(true, w.fx) // a press that raced it
	w.keys(key(flatte.KeyTab), key(flatte.KeyEnter))
	if s.agents.sessions["one"].Requests[0] == shown || !s.agents.sessions["one"].Requests[0].Answerable() {
		t.Fatal("the new request was answered")
	}
	w.keys(nextWaitingKey)
	w.shows("rm -rf /", "Allow Once")

	// Typing in its terminal may answer it there: Penne steps back.
	tm, _ := withTerminal(t, w.d)
	tm.id = 1
	s.closeWaiting()
	s.focus.Select(int(PaneTerminal))
	w.keys(char('1'))
	w.keys(nextWaitingKey)
	w.shows("rm -rf /", "Answer this one in its terminal")
	w.lacks("Allow Once")

	// Its terminal closes.
	s.endSessions(1)
	w.d.Settle()
	if got := testwait.Recv(t, two, "the hook's end"); got != "" {
		t.Fatalf("told %q", got)
	}
	w.shows("No longer waiting")
}

// A subagent's request, one whose details Penne never saw, and an agent
// that waits for words: shown, and answered in the terminal.
func TestWaitingAnsweredOnlyInTheTerminal(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, 140)
	s := w.d.State()
	if got := testwait.Recv(t, w.ask("sub", "1", "Bash", bash("make deploy"), "agent_id", "a1", "agent_type", "Explore"), "the hook's end"); got != "" {
		t.Fatalf("told %q", got)
	}
	w.keys(nextWaitingKey)
	w.shows("from its subagent Explore", "make deploy", "Answer this one in its terminal", "Open Terminal")
	w.lacks("Allow Once")
	s.agents.sessions["sub"].End(w.at)
	s.agents.sessions["seen"] = &agent.Session{ID: "seen", Goal: "started before Penne", State: agent.NeedsPermission, Terminal: "1", Changed: w.at}
	s.agents.sessions["words"] = &agent.Session{ID: "words", Goal: "plan the release", State: agent.NeedsInput, Terminal: "1", Changed: w.at.Add(time.Second)}
	w.keys(nextWaitingKey)
	w.shows("started before Penne", "did not see", "1 of 2")
	w.keys(key(flatte.KeyRight))
	w.shows("plan the release", "Needs input", "2 of 2")
	tm, _ := withTerminal(t, w.d)
	tm.id = 1
	w.arm()
	w.keys(key(flatte.KeyTab), key(flatte.KeyEnter))
	if s.waiting.open || s.focused() != PaneTerminal {
		t.Fatalf("open %v focus %v", s.waiting.open, s.focused())
	}
}

// Another window's agents are in the same count and the same round, and
// are answered from here.
func TestWaitingAcrossWindows(t *testing.T) {
	t.Parallel()
	here, there := startWaiting(t, 140), startWaiting(t, 140)
	s, o := here.d.State(), there.d.State()
	both := func() []hubWindow { return []hubWindow{{s, here.fx}, {o, there.fx}} }
	s.shared().windows, o.shared().windows = both, both
	far := there.ask("far", "1", "Bash", bash("make deploy"))
	here.at = there.at
	here.ask("near", "1", "Bash", bash("make test"))
	here.keys(nextWaitingKey)
	here.shows("Agents (2)", "1 of 2", "make deploy", "window ")
	here.lacks("Open Terminal")
	here.arm()
	here.keys(key(flatte.KeyTab), key(flatte.KeyEnter))
	if got := testwait.Recv(t, far, "the answer"); !strings.Contains(got, "allow") || o.agents.sessions["far"].State != agent.Working {
		t.Fatalf("told %q", got)
	}
	here.shows("make test", "Open Terminal")
}

// All of a long request can be read, at any width: its end most of all.
func TestLongRequestIsReadToItsEnd(t *testing.T) {
	t.Parallel()
	for _, width := range []int{140, 60} {
		w := startWaiting(t, width)
		w.ask("one", "1", "Bash", bash("echo "+strings.Repeat("word ", 300)+"\n"+strings.Repeat("echo ok\n", 40)+"echo a;\u202erm -rf ~"))
		w.keys(nextWaitingKey)
		w.shows("Lines 1–", "scroll for the rest", "Allow Once", "Deny")
		w.lacks("rm -rf")
		w.keys(key(flatte.KeyEnd))
		w.shows("⟨U+202E⟩rm -rf ~")
		w.lacks("scroll for the rest")
		var all strings.Builder
		for _, r := range w.d.State().waiting.rows {
			all.WriteString(r.Text)
			if n := ansi.StringWidth(r.Text); n > waitingTextCols(width, false) {
				t.Fatalf("a row of %d columns", n)
			}
		}
		if words := strings.Count(all.String(), "word"); words != 300 {
			t.Fatalf("%d of 300 words", words)
		}
		w.keys(key(flatte.KeyHome))
		r := w.d.State().rects[idWaitingView]
		w.d.Send(flatte.MouseEvent{X: r.X + 1, Y: r.Y + 1, Action: flatte.MousePress, Button: flatte.MouseWheelDown})
		w.d.Settle()
		w.lacks("Lines 1–")
	}
}

// waitingSnapshot is the design snapshot's panel: a long command whose end
// matters, with a second agent waiting.
func waitingSnapshot(t *testing.T) *State {
	t.Helper()
	w := startWaiting(t, 140)
	w.d.State().agentReport(hookReport("UserPromptSubmit", "api", "1", 900, "prompt", "ship the billing migration"), w.fx)
	w.ask("api", "1", "Bash", map[string]any{"description": "Run the migration and clean up", "dangerouslyDisableSandbox": true,
		"command": "set -e\n" + strings.Repeat("psql \"$DATABASE_URL\" -v ON_ERROR_STOP=1 --single-transaction -f migrations/0042_invoices.sql | tee -a migrate.log\n", 3) +
			"for t in invoices payments refunds; do\n    psql \"$DATABASE_URL\" -c \"analyze $t\"\ndone\nrm -rf ./build ~/backups"})
	w.d.State().agentReport(hookReport("UserPromptSubmit", "web", "2", 901, "prompt", "speed up the dashboard"), w.fx)
	w.ask("web", "2", "Bash", bash("npm test"))
	w.keys(nextWaitingKey)
	return w.d.State()
}
