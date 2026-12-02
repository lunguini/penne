//go:build !windows

package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/testwait"
)

// settle runs Settle with a deadline, so a terminal that never exits fails
// the test instead of hanging it.
func settle(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	done := make(chan struct{})
	go func() { d.Settle(); close(done) }()
	testwait.Recv(t, done, "settle: a terminal to finish")
}

// Kept serial: it uses a real PTY.
func TestTerminalRunsAShellUnderTheEditor(t *testing.T) {
	d, _ := editing(t, "README.md", stateOff(), withShell(t, `read line; stty size; echo "got:$line"; exit 4`)) // typing comes after the first layout
	s := d.State()
	d.Send(cmdJ())
	if !s.terms.open || s.focused() != PaneTerminal || len(s.terms.list) != 1 {
		t.Fatalf("⌘J: open=%v focus=%v terminals=%d", s.terms.open, s.focused(), len(s.terms.list))
	}
	if _, ok := frameLayout(d).Rects[idTermHeader]; !ok || !strings.Contains(frameText(d.Frame()), "›1") {
		t.Fatalf("panel not drawn:\n%s", frameText(d.Frame()))
	}
	// Keys go to the shell, Tab and Ctrl-letters included.
	typeText(d, "hi there")
	d.Send(key(flatte.KeyEnter))
	settle(t, d)
	tm := s.terms.current()
	if tm == nil || tm.screen == nil {
		t.Fatalf("the shell did not start (no PTY in a sandbox?): %s", s.notice)
	}
	text := tm.screen.Text()
	if want := fmt.Sprintf("%d %d", s.terms.rows, s.terms.cols); !strings.Contains(text, want) {
		t.Fatalf("the shell saw a size other than the panel's (%s):\n%s", want, text)
	}
	if !strings.Contains(text, "got:hi there") || !tm.exited || tm.code != 4 {
		t.Fatalf("exit=%v code=%d screen:\n%s", tm.exited, tm.code, text)
	}
	if !strings.Contains(frameText(d.Frame()), "Exited (4) · Enter to close") {
		t.Fatalf("exit not shown:\n%s", frameText(d.Frame()))
	}
	// Enter closes an exited terminal; the last one hides the panel.
	d.Send(key(flatte.KeyEnter))
	if s.terms.open || len(s.terms.list) != 0 || s.focused() != PaneEditor {
		t.Fatalf("after close: open=%v terminals=%d focus=%v", s.terms.open, len(s.terms.list), s.focused())
	}
}

// Kept serial: it uses a real PTY.
func TestTerminalTogglesFocusAndKeepsPenneShortcuts(t *testing.T) {
	d, _ := editing(t, "README.md", stateOff(), withShell(t, `read a; echo "a:$a"`))
	s := d.State()
	d.Send(cmdJ())
	ctrlTick := flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '`', Mod: flatte.ModCtrl}
	d.Send(ctrlTick) // Ctrl+` from the terminal: back to the editor, panel stays
	if !s.terms.open || s.focused() != PaneEditor {
		t.Fatalf("Ctrl+`: open=%v focus=%v", s.terms.open, s.focused())
	}
	d.Send(ctrlTick)
	if s.focused() != PaneTerminal {
		t.Fatal("Ctrl+` did not focus the terminal")
	}
	d.Send(cmdJ()) // ⌘J (View ▸ Terminal) hides the panel, as in VS Code
	if s.terms.open || s.focused() != PaneEditor {
		t.Fatalf("⌘J on an open panel: open=%v focus=%v", s.terms.open, s.focused())
	}
	d.Send(cmdJ())
	if !s.terms.open || s.focused() != PaneTerminal || len(s.terms.list) != 1 {
		t.Fatal("⌘J did not bring the same terminal back")
	}
	d.Send(cmdKey('p')) // ⌘P works from the terminal
	if !s.quick.open {
		t.Fatal("⌘P did not open quick open from the terminal")
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.PasteEvent{Text: "pasted"})
	d.Send(key(flatte.KeyEnter))
	settle(t, d)
	if !strings.Contains(s.terms.current().screen.Text(), "a:pasted") {
		t.Fatalf("paste did not reach the shell:\n%s", s.terms.current().screen.Text())
	}
	// ⌘W closes it.
	d.Send(cmdKey('w'))
	if len(s.terms.list) != 0 || s.terms.open {
		t.Fatal("⌘W did not close the terminal")
	}
}

func TestCtrlQGoesToFocusedTerminal(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	_, input := withTerminal(t, d)
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'q', Mod: flatte.ModCtrl})
	if d.Quit() {
		t.Fatal("Ctrl+Q quit Penne while the terminal had focus")
	}
	got, ok := input.Pop()
	if !ok || string(got) != "\x11" {
		t.Fatalf("terminal input = %q, want Ctrl+Q", got)
	}
}

func TestTabSkipsAHiddenTerminal(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	seen := map[Pane]bool{}
	for range 8 {
		d.Send(key(flatte.KeyEscape)) // leave the editor so Tab cycles panes
		d.Send(key(flatte.KeyTab))
		seen[s.focused()] = true
	}
	if seen[PaneTerminal] {
		t.Fatal("Tab focused a hidden terminal")
	}
}

func TestTerminalStartFailureIsShown(t *testing.T) {
	t.Parallel()
	startFailure := func(d *deps) {
		d.startTerm = func([]string, string, []string, int, int, *term.Queue) (term.Process, error) {
			return nil, fmt.Errorf("no pty")
		}
	}
	d, _ := editing(t, "README.md", startFailure)
	d.Send(cmdJ())
	if !strings.Contains(frameText(d.Frame()), "Could not start a shell: no pty") {
		t.Fatalf("failure not shown:\n%s", frameText(d.Frame()))
	}
}

// Resume types the agent's resume command in the session's folder, once.
// Kept serial: it uses a real PTY.
func TestResumeRunsTheAgent(t *testing.T) {
	d := flatest.Start(App(testState(t, copyFixture(t), withShell(t, `read line; echo "got:$line"`))), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	sess := &agent.Session{ID: "s-1", Cwd: s.rootAbs(), Root: s.rootAbs(), Goal: "fix the tests", State: agent.Done}
	s.agents.sessions["s-1"] = sess
	d.Send(key(flatte.KeyDown)) // lay the list out
	clickText(t, d, "▶", 60, 160, flatte.MouseLeft, 1)
	if len(s.terms.list) != 1 || s.terms.list[0].dir != s.rootAbs() || s.terms.list[0].label != "fix the tests" {
		t.Fatalf("terminals %d", len(s.terms.list))
	}
	if out := s.terms.list[0].screen.Render(); !strings.Contains(out, "got:claude --resume s-1") {
		t.Fatalf("typed:\n%s", out)
	}
	// Its shell has ended, and the session with it, though no hook said so.
	if sess.Terminal != "0" || sess.State != agent.Done {
		t.Fatalf("terminal %q, state %v", sess.Terminal, sess.State)
	}
	sess.State = agent.Working
	s.closeTerminal(0, true)
	if sess.State != agent.Done {
		t.Fatalf("its terminal closed, yet %v", sess.State)
	}
	sess.Cwd = filepath.Join(s.rootAbs(), "gone")
	s.resumeSession(sess, flatte.Effects[State]{})
	if !strings.Contains(s.notice, "is gone") {
		t.Fatalf("notice %q", s.notice)
	}
	for _, id := range []string{"", "-rf", "a;b", "a b", "$(x)"} {
		if resumable(id) {
			t.Errorf("%q would be typed at a shell", id)
		}
	}
}

// Kept serial: it uses a real PTY.
func TestTerminalContextMenu(t *testing.T) {
	d, root := editing(t, "README.md", stateOff(), withShell(t, `read x`))
	s := d.State()
	d.Send(cmdJ())
	d.Send(cmdKey('t'))
	defer s.closeAllTerminals()
	if len(s.terms.list) != 2 {
		t.Fatalf("%d terminals", len(s.terms.list))
	}
	tm := s.terms.current()
	if got := labels(s, idTermBody); !slices.Contains(got, "Paste") || slices.Contains(got, "Copy") {
		t.Errorf("nothing selected: %v", got)
	}
	if got := tm.place(); got != tm.dir {
		t.Errorf("place %q, want %q", got, tm.dir)
	}
	tm.screen.Feed([]byte("\x1b]7;file://host/some%20where\x07"))
	if got := tm.place(); got != "/some where" {
		t.Errorf("place %q from the shell's report", got)
	}
	tm.screen.Feed([]byte("hello"))
	tm.sel = term.Span{From: tm.screen.At(0, 0, 0), To: tm.screen.At(0, 5, 0)}
	if !slices.Contains(labels(s, idTermBody), "Copy") {
		t.Error("no Copy with a selection")
	}
	// A program that uses the mouse gets the click.
	tm.screen.Feed([]byte("\x1b[?1000h"))
	if ContextMenu(s, idTermBody) != nil {
		t.Error("a menu over a program that uses the mouse")
	}
	// The session in a terminal is renamed from its tab.
	s.agents.sessions["x"] = &agent.Session{ID: "x", State: agent.Working, Goal: "Fix", Terminal: fmt.Sprint(tm.id)}
	pick(t, d, tabPrefix+"1", "Rename Session…")
	if s.agents.renaming != "x" {
		t.Error("not renaming")
	}
	d.Send(key(flatte.KeyEscape))
	first := s.terms.list[0].id
	pick(t, d, tabPrefix+"1", "Close Terminal")
	if len(s.terms.list) != 1 || s.terms.list[0].id != first {
		t.Errorf("closed the wrong terminal")
	}
	s.terminalHere(filepath.Join(root, "README.md"), flatte.Effects[State]{})
	if n := len(s.terms.list); n != 2 || s.terms.current().dir != root || s.focused() != PaneTerminal {
		t.Errorf("terminal at a file: %d terminals", n)
	}
}

// ⌘-click opens the file the output names, in another repository, even
// over a program that uses the mouse.
// Kept serial: it uses a real PTY.
func TestCommandClickOpensAPath(t *testing.T) {
	shell := withShell(t, `printf '\033[?1000hsee window/theme.go:2'`)
	lib := gitWorkspace(t, map[string]string{"window/theme.go": "one\ntwo\n"}, nil)
	d, _ := editing(t, "README.md", shell)
	s := d.State()
	d.Send(cmdJ())
	settle(t, d)
	tm := s.terms.current()
	s.agents.sessions["x"] = &agent.Session{ID: "x", State: agent.Done, Goal: "Theme", Terminal: fmt.Sprint(tm.id), Places: []agent.Place{{Top: lib}}}
	tm.exited = false
	d.Frame()
	r := s.rects[idTermBody]
	d.Send(flatte.MouseEvent{X: r.X + 1 + 8, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: flatte.ModSuper})
	settle(t, d)
	if filepath.Base(s.currentFile().path) != "theme.go" || !filepath.IsAbs(s.currentFile().path) || s.currentFile().doc.Cursor().Line != 1 {
		t.Fatalf("opened %q at %v; notice %q; screen %q", s.currentFile().path, s.currentFile().doc.Cursor(), s.notice, tm.screen.Text())
	}
	if i := s.tabIndex(s.currentFile().path); !s.activeTabs()[i].preview {
		t.Error("not a preview")
	}
}

// Kept serial: it uses a real PTY.
func TestCommandClickOpensAWebLink(t *testing.T) {
	shell := withShell(t, `printf 'docs https://go.dev/doc/effective_go.'`)
	var opened string
	open := func(d *deps) { d.openURL = func(_ context.Context, u string) error { opened = u; return nil } }
	d, _ := editing(t, "README.md", shell, open)
	s := d.State()
	d.Send(cmdJ())
	settle(t, d)
	d.Frame()
	r := s.rects[idTermBody]
	d.Send(flatte.MouseEvent{X: r.X + 1 + 12, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: flatte.ModSuper})
	settle(t, d)
	if opened != "https://go.dev/doc/effective_go" {
		t.Fatalf("opened %q; screen %q", opened, s.terms.current().screen.Text())
	}
}
