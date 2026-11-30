package app

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/term"
)

// fakeZmx makes zmx "installed" for s and records what Penne starts and
// kills.
type fakeZmx struct {
	mu     sync.Mutex
	argvs  [][]string
	killed []string
}

func withFakeZmx(s *State) *fakeZmx {
	f := &fakeZmx{}
	s.deps.zmxPath = func() string { return "/opt/zmx" }
	s.deps.startTerm = func(argv []string, _ string, _ []string, _, _ int, _ *term.Queue) (term.Process, error) {
		f.mu.Lock()
		f.argvs = append(f.argvs, argv)
		f.mu.Unlock()
		return nil, errors.New("no process in tests")
	}
	s.deps.killSession = func(_, name string) (bool, error) {
		f.mu.Lock()
		f.killed = append(f.killed, name)
		f.mu.Unlock()
		return true, nil
	}
	return f
}

func (f *fakeZmx) wasKilled(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.killed, name)
}

// With zmx installed a terminal runs its shell in a zmx session named for
// the project; the session is saved with the workspace and attached again
// on relaunch; closing the terminal by hand ends it, quitting does not.
func TestTerminalsRunInZmxSessions(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	f := withFakeZmx(s)
	fx := flatte.Effects[State]{}
	s.newTerminal(fx)
	tm := s.terms.list[0]
	if !strings.HasPrefix(tm.session, "penne-") || len(f.argvs) != 1 {
		t.Fatalf("session %q, started %v", tm.session, f.argvs)
	}
	argv := f.argvs[0]
	if argv[0] != "/opt/zmx" || argv[1] != "attach" || !slices.Contains(argv, tm.session) || argv[len(argv)-1] != "-l" {
		t.Fatalf("argv %q", argv)
	}
	if tm.argv[0] == "/opt/zmx" {
		t.Fatal("the shell itself became zmx (its history would be zmx's)")
	}
	w := s.snapshot()
	if len(w.Terms) != 1 || w.Terms[0].Session != tm.session {
		t.Fatalf("saved %+v", w.Terms)
	}

	// Relaunch: the saved session is attached, not a new one.
	r := testState(t, s.root)
	g := withFakeZmx(r)
	r.applyState(restore.Workspace{Terms: w.Terms, TermOpen: true}, true, fx)
	if len(r.terms.list) != 1 || r.terms.list[0].session != tm.session || !slices.Contains(g.argvs[0], tm.session) {
		t.Fatalf("relaunch attached %v", g.argvs)
	}

	// Quitting (or restoring over) detaches; closing by hand ends it.
	r.closeAllTerminals()
	if g.wasKilled(tm.session) {
		t.Fatal("quitting killed the session")
	}
	s.closeTerminal(0, true)
	for range 100 {
		if f.wasKilled(tm.session) {
			return
		}
		runtimeGosched()
	}
	t.Fatal("closing the terminal did not end its session")
}

// Without zmx, or with it turned off, shells run as before, and a missing
// zmx is said once.
func TestPlainShellsWithoutZmx(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	f := withFakeZmx(s)
	s.settings.cfg.Terminal.NoZmx = true
	s.newTerminal(flatte.Effects[State]{})
	if s.terms.list[0].session != "" || f.argvs[0][0] == "/opt/zmx" {
		t.Fatalf("zmx off still used it: %q", f.argvs[0])
	}
	m := testState(t, t.TempDir())
	withFakeZmx(m)
	m.deps.zmxPath = func() string { return "" }
	m.terms.zmxMissingSaid = false
	m.newTerminal(flatte.Effects[State]{})
	if !strings.Contains(m.notice, "zmx is not installed") || m.terms.list[0].session != "" {
		t.Fatalf("notice %q", m.notice)
	}
	m.notice = ""
	m.newTerminal(flatte.Effects[State]{})
	if m.notice != "" {
		t.Fatal("the missing zmx was said twice")
	}
}

func runtimeGosched() { runtime.Gosched(); time.Sleep(time.Millisecond) }
