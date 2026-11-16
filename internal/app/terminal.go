package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/term"
)

// Layout IDs of the terminal panel.
const (
	idTermPanel = "term"
	idTermBody  = "term.body"
)

// terminal is one shell in the panel: its process, the screen its output
// draws, and the scope its output stream and exit watch run in (cancelled
// when it is closed).
type terminal struct {
	id     int
	screen *term.Screen
	proc   *term.Proc
	scope  *flatte.Scope
	exited bool
	code   int
	err    error // failed to start
}

// terminals is the panel: open or not, its terminals, which is shown, and
// the size its body was laid out at (cells).
type terminals struct {
	open       bool
	list       []*terminal
	cur        int
	nextID     int
	cols, rows int
}

// panelRows is the panel's share of the editor column when nothing has
// laid it out yet.
const panelRows = 12

// shell is what a new terminal runs: the user's login shell.
func shell() []string {
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	return []string{sh, "-l"}
}

// startTerm is how terminals start; tests swap it for a fixed command.
var startTerm = func(dir string, cols, rows int, in *term.Queue) (*term.Proc, error) {
	return term.Start(term.Spec{Argv: shell(), Dir: dir, Cols: cols, Rows: rows}, in)
}

// toggleTerminal is ⌘J / Ctrl+`: open the panel (starting a shell the first
// time) and focus it; from the terminal, hand focus back to the editor; from
// elsewhere with the panel open, focus it.
func (s *State) toggleTerminal(fx flatte.Effects[State]) {
	t := &s.terms
	switch {
	case s.focused() == PaneTerminal:
		s.focus.Select(int(PaneEditor))
		return
	case !t.open:
		t.open = true
	}
	if len(t.list) == 0 {
		s.newTerminal(fx)
	}
	s.focus.Select(int(PaneTerminal))
}

// hideTerminal closes the panel; its shells keep running.
func (s *State) hideTerminal() {
	s.terms.open = false
	if s.focused() == PaneTerminal {
		s.focus.Select(int(PaneEditor))
	}
}

// newTerminal starts a shell in the workspace and shows it.
func (s *State) newTerminal(fx flatte.Effects[State]) {
	t := &s.terms
	cols, rows := t.cols, t.rows
	if cols <= 0 || rows <= 0 { // not laid out yet: the editor's width
		cols, rows = max(s.editorBody.W-1, 80), panelRows
	}
	in := term.NewQueue()
	tm := &terminal{id: t.nextID, screen: term.NewScreen(cols, rows, in)}
	t.nextID++
	t.list = append(t.list, tm)
	t.cur = len(t.list) - 1
	dir, _ := filepath.Abs(s.root)
	proc, err := startTerm(dir, cols, rows, in)
	if err != nil {
		tm.err, tm.exited = err, true
		tm.screen.Feed([]byte("Could not start a shell: " + err.Error() + "\r\n"))
		return
	}
	tm.proc = proc
	tm.scope = flatte.NewScope(fx, fmt.Sprintf("term.%d", tm.id))
	flatte.ScopeStream(tm.scope, fx,
		func(ctx context.Context, emit func([]byte)) {
			buf := make([]byte, 32<<10)
			for ctx.Err() == nil {
				n, err := proc.Read(buf)
				if n > 0 {
					emit(append([]byte(nil), buf[:n]...))
				}
				if err != nil {
					return
				}
			}
		},
		func(s *State, b []byte) { tm.screen.Feed(b) })
	flatte.ScopeGo(tm.scope, fx,
		func(ctx context.Context) (int, error) {
			select {
			case <-proc.Exited():
				return proc.ExitCode(), nil
			case <-ctx.Done():
				return -1, ctx.Err()
			}
		},
		func(s *State, code int, err error) {
			if err == nil {
				tm.exited, tm.code = true, code
			}
		})
}

// closeTerminal ends terminal i (hanging up its shell) and removes it; the
// panel hides when none are left.
func (s *State) closeTerminal(i int) {
	t := &s.terms
	if i < 0 || i >= len(t.list) {
		return
	}
	tm := t.list[i]
	if tm.scope != nil {
		tm.scope.Cancel()
	}
	if tm.proc != nil {
		tm.proc.Close()
	}
	tm.screen.Close()
	t.list = append(t.list[:i], t.list[i+1:]...)
	t.cur = min(t.cur, len(t.list)-1)
	if len(t.list) == 0 {
		t.cur = 0
		s.hideTerminal()
	}
}

// current is the shown terminal, or nil.
func (t *terminals) current() *terminal {
	if t.cur < 0 || t.cur >= len(t.list) {
		return nil
	}
	return t.list[t.cur]
}

// adoptTermSize follows the panel body's laid-out size: every terminal is
// resized, and its program told (SIGWINCH).
func (s *State) adoptTermSize(r layout.Rect) {
	t := &s.terms
	if r.W <= 0 || r.H <= 0 || r.W == t.cols && r.H == t.rows {
		return
	}
	t.cols, t.rows = r.W, r.H
	for _, tm := range t.list {
		tm.screen.Resize(r.W, r.H)
		if tm.proc != nil {
			tm.proc.Resize(r.W, r.H)
		}
	}
}

// terminalKey handles a key while the terminal has focus. Everything goes
// to the shell (Tab, Esc, Ctrl+letters included) except Penne's own
// bindings: the panel toggle, and ⌘ shortcuts in a window.
func (s *State) terminalKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	tm := s.terms.current()
	switch {
	case isTermToggle(k):
		s.toggleTerminal(fx)
	case k.Mod.Contains(flatte.ModSuper) && k.Key == flatte.KeyCharacter && (k.Rune == 't' || k.Rune == 'T'):
		s.newTerminal(fx)
	case k.Mod.Contains(flatte.ModSuper) && k.Key == flatte.KeyCharacter && (k.Rune == 'w' || k.Rune == 'W'):
		s.closeTerminal(s.terms.cur)
	case k.Mod.Contains(flatte.ModSuper) && k.Key == flatte.KeyCharacter && k.Rune == 'k':
		if tm != nil {
			tm.screen.Feed([]byte("\x1b[H\x1b[2J")) // clear, as Terminal.app's ⌘K
		}
	case k.Mod.Contains(flatte.ModSuper) && k.Key == flatte.KeyCharacter && (k.Rune == ']' || k.Rune == '['):
		if n := len(s.terms.list); n > 0 {
			d := 1
			if k.Rune == '[' {
				d = n - 1
			}
			s.terms.cur = (s.terms.cur + d) % n
		}
	case k.Mod.Contains(flatte.ModSuper):
		s.globalKey(k, fx) // ⌘P and friends work from the terminal too
	case tm == nil:
	case tm.exited:
		if k.Key == flatte.KeyEnter || k.Key == flatte.KeyEscape {
			s.closeTerminal(s.terms.cur) // "Press Enter to close"
		}
	default:
		tm.screen.Key(k)
	}
}

// isTermToggle is Ctrl+` (any terminal) or ⌘J (a window).
func isTermToggle(k flatte.KeyEvent) bool {
	if k.Key != flatte.KeyCharacter {
		return false
	}
	return k.Rune == '`' && k.Mod.Contains(flatte.ModCtrl) || (k.Rune == 'j' || k.Rune == 'J') && k.Mod.Contains(flatte.ModSuper)
}

// closeAllTerminals hangs up every shell (quitting Penne).
func (s *State) closeAllTerminals() {
	for len(s.terms.list) > 0 {
		s.closeTerminal(len(s.terms.list) - 1)
	}
}

// terminalPanel draws the shown terminal under the editor: a slim header
// naming it (and its siblings), then the screen.
func (s *State) terminalPanel(g bool, frameH int) layout.Node {
	t := &s.terms
	focused := s.focused() == PaneTerminal
	tm := t.current()
	h := layout.Fixed(1)
	if g {
		h = layout.Points(28)
	}
	var hint layout.Node = layout.NewSpacer()
	if tm != nil && tm.exited && tm.err == nil {
		hint = layout.Label{Text: fmt.Sprintf("Exited (%d) · Enter to close", tm.code), Style: strong, Truncate: true}
	}
	hide := layout.Icon{NodeBase: layout.NodeBase{ID: idTermHide, W: layout.Fixed(2), Box: layout.Box{Round: true, Interactive: true}}, Name: layout.IconChevronDown, Text: "▾ ", Style: subtle}
	kids := []layout.Node{sectionTitle("Terminal", focused), gap(8)}
	kids = append(kids, s.termTabs(g)...)
	kids = append(kids, layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{layout.NewSpacer(), hint}}, hide)
	header := layout.Row{NodeBase: layout.NodeBase{ID: idTermHeader, H: h, PadLeft: 1, PadRight: 1, Gap: 1, Box: layout.Box{Resize: layout.ResizeRows}}, Align: layout.AlignCenter, Children: kids}
	var body layout.Node = layout.Label{}
	if tm != nil {
		text := layout.Text{String: tm.screen.Render()}
		if x, y, ok := tm.screen.Cursor(); ok && focused && !tm.exited {
			text.Caret = &layout.Caret{X: x, Y: y}
		}
		body = text
	}
	return layout.Col{
		NodeBase: layout.NodeBase{ID: idTermPanel, W: layout.Grow(1), H: layout.Fixed(s.termRows(frameH) + 1), Box: layout.Box{Fill: layout.FillField}},
		Children: []layout.Node{
			header,
			layout.Col{NodeBase: layout.NodeBase{ID: idTermBody, W: layout.Grow(1), H: layout.Grow(1), PadLeft: 1}, Children: []layout.Node{body}},
		},
	}
}

// name is the terminal's tab label: the title its program set, else the
// shell's name.
func (tm *terminal) name() string {
	if t := tm.screen.Title(); t != "" {
		return t
	}
	return filepath.Base(shell()[0])
}
