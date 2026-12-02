package app

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/zmx"
)

// fakeProc is a terminal process a test controls: it prints nothing, ends
// when told (or at once, when made ended), and takes any resize.
type fakeProc struct {
	in        *term.Queue
	exit      chan struct{}
	endOnce   sync.Once
	closeOnce sync.Once
	code      int
	directory string

	mu      sync.Mutex
	resizes [][2]int
}

func newFakeProc(in *term.Queue) *fakeProc {
	return &fakeProc{in: in, exit: make(chan struct{})}
}

// end makes the process exit, with code.
func (p *fakeProc) end() { p.endOnce.Do(func() { close(p.exit) }) }

func (p *fakeProc) Read([]byte) (int, error) { return 0, io.EOF } // nothing to show

func (p *fakeProc) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resizes = append(p.resizes, [2]int{cols, rows})
	return nil
}

func (p *fakeProc) Exited() <-chan struct{} { return p.exit }

func (p *fakeProc) ExitCode() int {
	select {
	case <-p.exit:
		return p.code
	default:
		return -1
	}
}

func (p *fakeProc) Directory() string { return p.directory }
func (p *fakeProc) Pid() int          { return 4242 }

func (p *fakeProc) Close() {
	p.end()
	p.closeOnce.Do(func() { p.in.Close() }) // the real one closes its input with it
}

// fakeClients stands in for zmx and the clients it attaches: it hands out
// fake processes, records what Penne asked for, and says which sessions
// still run.
type fakeClients struct {
	mu      sync.Mutex
	argvs   [][]string
	sizes   [][2]int
	procs   []*fakeProc
	live    map[string]bool
	killed  []string
	instant bool // every client exits as soon as it starts
}

func newFakeClients(instant bool) *fakeClients {
	return &fakeClients{live: map[string]bool{}, instant: instant}
}

func (f *fakeClients) install(d *deps) {
	d.zmxPath = func() string { return "/opt/zmx" }
	d.startTerm = f.start
	d.listSessions = f.list
	d.killSession = func(_, name string) (bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.killed = append(f.killed, name)
		return true, nil
	}
}

func (f *fakeClients) start(argv []string, _ string, _ []string, cols, rows int, in *term.Queue) (term.Process, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := newFakeProc(in)
	if f.instant {
		p.end()
	}
	f.argvs = append(f.argvs, argv)
	f.sizes = append(f.sizes, [2]int{cols, rows})
	f.procs = append(f.procs, p)
	return p, nil
}

func (f *fakeClients) list(context.Context, string) (map[string]zmx.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sessions := map[string]zmx.Session{}
	for name := range f.live {
		sessions[name] = zmx.Session{Name: name}
	}
	return sessions, nil
}

func (f *fakeClients) setLive(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.live[name] = true
}

func (f *fakeClients) started() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.argvs)
}

func (f *fakeClients) proc(i int) *fakeProc {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.procs[i]
}

func (f *fakeClients) argv(i int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.argvs[i]
}

func (f *fakeClients) size(i int) [2]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sizes[i]
}

func (f *fakeClients) wasKilled(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.killed, name)
}

// queuedEffects is Effects whose async work the test runs itself: the
// bodies the app spawns queue up, and an update applies at once, so a
// fold's reattach happens inside the body that reported the exit.
func queuedEffects(t *testing.T, s *State) (flatte.Effects[State], *[]func()) {
	t.Helper()
	var bodies []func()
	fx := flatest.NewHarnessEffectsQueue[State](context.Background(),
		func(u flatte.StateUpdate[State]) bool { flatte.ApplyUpdate(s, nil, u); return true },
		nil,
		func(f func()) { bodies = append(bodies, f) },
		nil)
	return fx, &bodies
}

// take is the work queued so far, leaving none.
func take(bodies *[]func()) []func() {
	batch := *bodies
	*bodies = nil
	return batch
}

// runQueued runs the queued bodies, and those they queue, until none are
// left.
func runQueued(bodies *[]func()) {
	for batch := take(bodies); len(batch) > 0; batch = take(bodies) {
		for _, body := range batch {
			body()
		}
	}
}

// A zmx client that lets go (Ctrl+\) leaves its session running: the
// terminal attaches a new client to it and goes on as itself, with its
// screen and scrollback, its id, its tab, and the agent session working in
// it.
func TestZmxClientExitReattachesToItsSession(t *testing.T) {
	t.Parallel()
	f := newFakeClients(false)
	s := testState(t, t.TempDir(), f.install)
	s.agents.sessions = agent.Sessions{}
	fx, bodies := queuedEffects(t, s)
	tm := s.newTerminalIn(s.termStartDir(), fx)
	f.setLive(tm.session)
	t.Cleanup(func() { s.closeAllTerminals() })

	// What the terminal shows must come through, scrollback included.
	tm.screen.Feed([]byte("kept line\r\n"))
	for range tm.rows() + 2 {
		tm.screen.Feed([]byte("scrolled\r\n"))
	}
	tm.scrollBack(1)
	sess := &agent.Session{ID: "s-1", State: agent.Working, Terminal: strconv.Itoa(tm.id)}
	s.agents.sessions["s-1"] = sess
	id, session, screen, pane := tm.id, tm.session, tm.screen, s.terminalPane(tm)

	// The client exits; zmx still lists the session.
	f.proc(0).end()
	for _, body := range take(bodies) {
		body()
	}

	if len(s.terms.list) != 1 || s.terms.list[0] != tm || tm.id != id || tm.screen != screen {
		t.Fatalf("the terminal was replaced: %d terminals, id %d", len(s.terms.list), tm.id)
	}
	if tm.exited || tm.proc == nil || tm.proc != f.proc(1) {
		t.Fatalf("exited %v, on client %d of %d", tm.exited, f.started()-1, f.started())
	}
	if tm.session != session || f.started() != 2 {
		t.Fatalf("session %q, %d clients: %v", tm.session, f.started(), f.argvs)
	}
	if argv := f.argv(1); argv[0] != "/opt/zmx" || argv[1] != "attach" || !slices.Contains(argv, session) {
		t.Fatalf("reattached with %q", argv)
	}
	if cols, rows := tm.screen.Size(); f.size(1) != [2]int{cols, rows} {
		t.Fatalf("resized to %v, its screen is %dx%d", f.size(1), cols, rows)
	}
	if !strings.Contains(tm.screen.Text(), "scrolled") || tm.screen.Scrollback() == 0 || tm.back != 1 {
		t.Fatalf("screen %q, %d lines back, scrolled %d", tm.screen.Text(), tm.screen.Scrollback(), tm.back)
	}
	if s.terminalPane(tm) != pane || s.panes[pane].shown < 0 || s.panes[pane].tabs[s.panes[pane].shown].terminal != tm {
		t.Fatalf("tab: pane %d of %d", pane, s.terminalPane(tm))
	}
	if sess.State != agent.Working {
		t.Fatalf("its agent session %v", sess.State)
	}
	if len(*bodies) != 2 { // the new client's output and exit watch
		t.Fatalf("%d bodies queued for the new client", len(*bodies))
	}
}

// A client that exits with its session (the shell ended) ends the
// terminal as before, agent session included.
func TestZmxClientExitEndsTheTerminalWithItsSession(t *testing.T) {
	t.Parallel()
	f := newFakeClients(false)
	s := testState(t, t.TempDir(), f.install)
	s.agents.sessions = agent.Sessions{}
	fx, bodies := queuedEffects(t, s)
	tm := s.newTerminalIn(s.termStartDir(), fx)
	t.Cleanup(func() { s.closeAllTerminals() })
	sess := &agent.Session{ID: "s-1", State: agent.Working, Terminal: strconv.Itoa(tm.id)}
	s.agents.sessions["s-1"] = sess

	f.proc(0).code = 3
	f.proc(0).end()
	runQueued(bodies)

	if !tm.exited || tm.code != 3 {
		t.Fatalf("exited %v with %d", tm.exited, tm.code)
	}
	if sess.State != agent.Done {
		t.Fatalf("its agent session %v", sess.State)
	}
	if f.started() != 1 || len(*bodies) != 0 {
		t.Fatalf("%d clients, %d watches left", f.started(), len(*bodies))
	}
}

// A client that keeps letting go ends the terminal after three attempts,
// with a notice, instead of attaching forever.
func TestZmxClientThatKeepsLettingGoEndsTheTerminal(t *testing.T) {
	t.Parallel()
	f := newFakeClients(true) // every client exits at once
	s := testState(t, t.TempDir(), f.install)
	s.agents.sessions = agent.Sessions{}
	fx, bodies := queuedEffects(t, s)
	tm := s.newTerminalIn(s.termStartDir(), fx)
	f.setLive(tm.session)
	t.Cleanup(func() { s.closeAllTerminals() })
	sess := &agent.Session{ID: "s-1", State: agent.Working, Terminal: strconv.Itoa(tm.id)}
	s.agents.sessions["s-1"] = sess

	runQueued(bodies)

	if got := f.started(); got != reattachTries+1 {
		t.Fatalf("%d clients: want the first and %d attempts", got, reattachTries)
	}
	if !tm.exited || sess.State != agent.Done {
		t.Fatalf("exited %v, agent session %v", tm.exited, sess.State)
	}
	if !strings.Contains(s.notice, "zmx") {
		t.Fatalf("notice %q", s.notice)
	}
	if len(*bodies) != 0 {
		t.Fatalf("%d watches left", len(*bodies))
	}
}

// Closing a terminal on purpose (its close action, or quitting) ends it
// even where its session runs on: nothing reattaches.
func TestZmxTerminalClosedOnPurposeDoesNotReattach(t *testing.T) {
	t.Parallel()
	f := newFakeClients(false)
	d := launch(t, t.TempDir(), f.install)
	s := d.State()
	d.Send(cmdJ())
	if len(s.terms.list) != 1 {
		t.Fatalf("%d terminals", len(s.terms.list))
	}
	first := s.terms.list[0]
	f.setLive(first.session)
	s.closeTerminal(0, true) // its close action
	d.Settle()
	if f.started() != 1 {
		t.Fatalf("the closed terminal was reattached: %v", f.argvs)
	}
	for range 100 { // closing by hand still ends the session
		if f.wasKilled(first.session) {
			break
		}
		runtimeGosched()
	}
	if !f.wasKilled(first.session) {
		t.Error("closing the terminal did not end its session")
	}

	d.Send(cmdJ()) // quitting goes through the same close
	if len(s.terms.list) != 1 {
		t.Fatalf("%d terminals", len(s.terms.list))
	}
	f.setLive(s.terms.list[0].session)
	s.closeAllTerminals()
	d.Settle()
	if f.started() != 2 {
		t.Fatalf("quitting reattached a terminal: %v", f.argvs)
	}
	if len(s.terms.list) != 0 {
		t.Fatalf("%d terminals left", len(s.terms.list))
	}
}
