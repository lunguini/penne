package app

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/term"
)

// Layout IDs of the terminal panel.
const (
	idTermPanel = "term"
	idTermBody  = "term.body"
	idTermBar   = "term.bar"
)

// terminal is one shell in the panel: its process, the screen its output
// draws, and the scope its output stream and exit watch run in (cancelled
// when it is closed).
type terminal struct {
	pending layout.Rect // a size it takes once the size settles (W 0: none)
	id      int
	screen  *term.Screen
	proc    *term.Proc
	scope   *flatte.Scope
	pane    int // the panel pane it is in
	exited  bool
	code    int
	err     error // failed to start

	in       *term.Queue // input to the program (keys go through the screen)
	argv     []string    // what it runs
	dir      string      // the folder it started in
	hist     term.Hist   // its shell's own history (none: Hist{})
	histName string      // that history's name, kept with the workspace
	label    string      // its tab name until the program sets a title ("": the shell's)

	flash *flatte.Scope // a visual bell showing (nil: none), ending it

	// back is how many lines the view is scrolled into the scrollback (0:
	// following the output); wheel is trackpad scrolling not yet a line.
	back  int
	wheel float64

	// sel is the selected text (empty: none), from anchor where the drag
	// began; positions stay on their rows while the history keeps them.
	sel    term.Span
	anchor term.Pos
}

// feed applies output; a view scrolled back stays on the lines it shows
// as new ones push older ones into the scrollback. It reports a bell rung.
func (tm *terminal) feed(b []byte) bool {
	live := tm.screen.At(0, 0, 0).Line
	if tm.screen.Feed(b) {
		tm.back, tm.sel = 0, term.Span{}
		return tm.screen.Rang()
	}
	if tm.back > 0 {
		tm.scrollBack(tm.screen.At(0, 0, 0).Line - live)
	}
	if !tm.sel.Empty() && (!tm.screen.HasLine(tm.sel.From) || !tm.screen.HasLine(tm.sel.To)) {
		tm.sel = term.Span{}
	}
	return tm.screen.Rang()
}

// scrollBack moves the view n lines into the scrollback (negative: toward
// the output), clamped.
func (tm *terminal) scrollBack(n int) {
	tm.back = min(max(tm.back+n, 0), tm.screen.Scrollback())
}

// terminals is the panel: open or not, its terminals, which is shown, and
// the size its body was laid out at (cells).
type terminals struct {
	reflow     *flatte.Scope // the pending reflow of large terminals (reflowLater)
	reflowDue  bool          // a terminal waits for one
	open       bool
	list       []*terminal
	cur        int
	nextID     int
	cols, rows int // the active pane's size

	// panes are the panel's panes when split, arranged by splits.
	panes  []termPane
	splits splitBox

	hover      *terminal
	hoverSpan  term.Span
	pointer    flatte.MouseEvent
	pointerSet bool
	mods       flatte.Mod

	// pointed is the terminal an agent was just clicked for: it stands out
	// until pointing ends (nil: none).
	pointed  *terminal
	pointing *flatte.Scope
}

// panelRows is the panel's share of the editor column when nothing has
// laid it out yet.
const panelRows = 12

// shell is what a new terminal runs: the user's login shell.
func shell() []string { return shellFor("") }

// shellFor is the login shell to run: the setting, else $SHELL, else
// /bin/sh.
func shellFor(setting string) []string {
	sh := setting
	if sh == "" {
		sh = os.Getenv("SHELL")
	}
	if sh == "" {
		sh = "/bin/sh"
	}
	return []string{sh, "-l"}
}

// startTerm is how terminals start; tests swap it for a fixed command.
var startTerm = func(argv []string, dir string, env []string, cols, rows int, in *term.Queue) (*term.Proc, error) {
	return term.Start(term.Spec{Argv: argv, Dir: dir, Env: env, Cols: cols, Rows: rows}, in)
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

// newTerminal starts a shell where new terminals start (the project's
// folder unless set otherwise) and shows it.
func (s *State) newTerminal(fx flatte.Effects[State]) {
	s.newTerminalIn(s.termStartDir(), fx)
}

// newTerminalIn starts a shell in dir and shows it.
func (s *State) newTerminalIn(dir string, fx flatte.Effects[State]) *terminal {
	return s.startTerminal(dir, "", fx)
}

// startTerminal starts a terminal in dir whose shell keeps its history
// under hist (a new name when ""), so a restored terminal's ↑ finds its
// commands.
func (s *State) startTerminal(dir, hist string, fx flatte.Effects[State]) *terminal {
	t := &s.terms
	cols, rows := t.cols, t.rows
	if cols <= 0 || rows <= 0 { // not laid out yet: the editor's width
		cols, rows = max(s.editorBody.W-1, 80), panelRows
	}
	in := term.NewQueue()
	screen := term.NewScreen(cols, rows, in)
	screen.SetPalette(*defaultTheme.Palette(s.appearance.Dark()))
	tm := &terminal{id: t.nextID, screen: screen, in: in, argv: shellFor(s.settings.cfg.Terminal.Shell), dir: dir, pane: t.pane()}
	tm.screen.SetScrollback(s.settings.cfg.Terminal.ScrollbackLines())
	t.nextID++
	t.list = append(t.list, tm)
	t.show(tm)
	env := s.termEnv(tm.id)
	if h, name, ok := shellHistory(tm.argv[0], hist); ok {
		if err := h.Seed(); err != nil {
			s.notice = "Terminal history not seeded: " + err.Error()
		}
		tm.hist, tm.histName = h, name
		env = append(env, h.Env...)
	}
	proc, err := startTerm(tm.argv, dir, env, cols, rows, in)
	if err != nil {
		tm.err, tm.exited = err, true
		tm.screen.Feed([]byte("Could not start a shell: " + err.Error() + "\r\n"))
		return tm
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
		func(s *State, b []byte) {
			if tm.feed(b) {
				s.ring(tm, fx)
			}
		})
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
				s.endSessions(tm.id)
			}
		})
	return tm
}

func (s *State) setAppearance(a flatte.Appearance) {
	if a == flatte.AppearanceUnknown {
		a = flatte.AppearanceDark
	}
	if s.appearance == a {
		return
	}
	s.appearance = a
	p := *defaultTheme.Palette(a.Dark())
	for _, tm := range s.terms.list {
		if tm.screen != nil {
			tm.screen.SetPalette(p)
		}
	}
}

func colorFGBGEnv(a flatte.Appearance, lookup func(string) (string, bool)) []string {
	if _, ok := lookup("COLORFGBG"); ok {
		return nil
	}
	if a == flatte.AppearanceLight {
		return []string{"COLORFGBG=0;15"}
	}
	return []string{"COLORFGBG=15;0"}
}

// requestCloseTerminal closes terminal i, asking first when its shell
// history would go with it (quitting Penne keeps terminals instead).
func (s *State) requestCloseTerminal(i int, fx flatte.Effects[State]) {
	if i < 0 || i >= len(s.terms.list) {
		return
	}
	tm := s.terms.list[i]
	if fi, err := os.Stat(tm.hist.File); tm.histName == "" || err != nil || fi.Size() == 0 {
		s.closeTerminal(i, true)
		return
	}
	flatte.Alert(fx, "terminal.close", flatte.AlertDialog{
		Title:   "Close " + tm.name() + "?",
		Message: "Its shell history is deleted with it. Quitting Penne keeps terminals, history included, for next time.",
		Buttons: []string{"Close", "Cancel"},
	}, func(s *State, button int, err error) {
		if err != nil || button != 0 {
			return
		}
		for j, t := range s.terms.list { // the list may have changed meanwhile
			if t == tm {
				s.closeTerminal(j, true)
			}
		}
	})
}

// closeTerminal ends terminal i (hanging up its shell) and removes it,
// deleting its shell history when forget says; the panel hides when none
// are left.
func (s *State) closeTerminal(i int, forget bool) {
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
	if forget && tm.histName != "" {
		_ = tm.hist.Remove()                             // best effort: a leftover history file is harmless
		if proc, hist := tm.proc, tm.hist; proc != nil { // the shell writes it as it exits
			go func() {
				<-proc.Exited()
				_ = hist.Remove()
			}()
		}
	}
	tm.screen.Close()
	s.endSessions(tm.id)
	cur := t.current()
	t.list = append(t.list[:i], t.list[i+1:]...)
	if cur == tm { // its pane's next one; the pane gone, the list's
		if in := t.in(tm.pane); len(in) > 0 {
			k := 0
			for k+1 < len(in) && in[k] < i {
				k++
			}
			cur = t.list[in[k]]
		} else if len(t.list) > 0 {
			cur = t.list[min(i, len(t.list)-1)]
		}
	}
	t.show(cur)
	t.prune(tm.pane)
	if len(t.list) == 0 {
		t.cur = 0
		s.hideTerminal()
	}
}

// pointFor is how long a pointed-at terminal stands out.
const pointFor = 1200 * time.Millisecond

// pointAt makes tm stand out for a moment.
func (s *State) pointAt(tm *terminal, fx flatte.Effects[State]) {
	t := &s.terms
	if t.pointing != nil {
		t.pointing.Cancel()
	}
	scope := flatte.NewScope(fx, "term.point")
	t.pointed, t.pointing = tm, scope
	_ = flatte.ScopeEvery(scope, fx, pointFor, func(s *State, _ time.Time) {
		scope.Cancel()
		if s.terms.pointing == scope {
			s.terms.pointed, s.terms.pointing = nil, nil
		}
	})
}

// current is the shown terminal, or nil.
func (t *terminals) current() *terminal {
	if t.cur < 0 || t.cur >= len(t.list) {
		return nil
	}
	return t.list[t.cur]
}

// adoptTermSize follows pane p's laid-out size: its terminals are resized,
// and their programs told (SIGWINCH).
func (s *State) adoptTermSize(p int, r layout.Rect) {
	t := &s.terms
	if r.W <= 0 || r.H <= 0 {
		return
	}
	if p == t.pane() {
		t.cols, t.rows = r.W, r.H
	}
	changed := false
	for _, i := range t.in(p) {
		tm := t.list[i]
		if c, rows := tm.screen.Size(); c == r.W && rows == r.H {
			tm.pending = layout.Rect{} // back to its size before it settled
			continue
		}
		if tm.screen.Scrollback() > reflowNowBelow {
			tm.pending = r // reflowed once the size settles
			t.reflowDue = true
			continue
		}
		tm.pending = layout.Rect{}
		tm.resize(r.W, r.H)
		changed = true
	}
	if changed {
		s.refreshTerminalHover()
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
		s.requestCloseTerminal(s.terms.cur, fx)
	case k.Mod.Contains(flatte.ModSuper) && k.Key == flatte.KeyCharacter && k.Rune == 'k':
		if tm != nil {
			tm.screen.Feed([]byte("\x1b[H\x1b[2J")) // clear, as Terminal.app's ⌘K
			tm.screen.ClearScrollback()
			tm.back, tm.sel = 0, term.Span{}
		}
	case k.Mod.Contains(flatte.ModSuper) && k.Key == flatte.KeyCharacter && k.Rune == 'c' && tm != nil && !tm.sel.Empty():
		fx.SetClipboard(tm.screen.SpanText(tm.sel))
	case k.Mod.Contains(flatte.ModSuper) && k.Key == flatte.KeyCharacter && (k.Rune == ']' || k.Rune == '['):
		if n := len(s.terms.list); n > 0 {
			d := 1
			if k.Rune == '[' {
				d = n - 1
			}
			s.terms.show(s.terms.list[(s.terms.cur+d)%n])
		}
	case (command(k, '\\') || command(k, '|')) && k.Mod.Contains(flatte.ModShift):
		s.splitTerminal(tm, dropBottom, fx)
	case command(k, '\\') && k.Mod.Contains(flatte.ModSuper):
		s.splitTerminal(tm, dropRight, fx)
	case k.Mod.Contains(flatte.ModSuper) && tm != nil && !tm.exited && isEditKey(k):
		tm.back, tm.sel = 0, term.Span{}
		tm.screen.Key(k) // ⌘+Delete and ⌘+arrows edit the program's line
	case k.Mod.Contains(flatte.ModSuper):
		s.globalKey(k, fx) // ⌘P and friends work from the terminal too
	case tm == nil:
	case k.Mod == flatte.ModShift && (k.Key == flatte.KeyPageUp || k.Key == flatte.KeyPageDown):
		page := max(tm.rows()-1, 1)
		if k.Key == flatte.KeyPageDown {
			page = -page
		}
		tm.scrollBack(page)
	case tm.exited:
		if k.Key == flatte.KeyEnter || k.Key == flatte.KeyEscape {
			s.requestCloseTerminal(s.terms.cur, fx) // "Press Enter to close"
		}
	default:
		tm.back, tm.sel = 0, term.Span{} // typing returns to the output
		tm.screen.Key(k)
	}
}

func isEditKey(k flatte.KeyEvent) bool { _, ok := term.EditKey(k); return ok }

// isTermToggle is Ctrl+` (any terminal) or ⌘J (a window).
func isTermToggle(k flatte.KeyEvent) bool {
	if k.Key != flatte.KeyCharacter {
		return false
	}
	return k.Rune == '`' && k.Mod.Contains(flatte.ModCtrl) || (k.Rune == 'j' || k.Rune == 'J') && k.Mod.Contains(flatte.ModSuper)
}

// closeAllTerminals hangs up every shell (quitting Penne), keeping their
// histories for the restored terminals.
func (s *State) closeAllTerminals() {
	for len(s.terms.list) > 0 {
		s.closeTerminal(len(s.terms.list)-1, false)
	}
}

// terminalPanel draws the terminals under the editor: one pane, or several
// as split, each with its tabs and the screen of the one it shows.
func (s *State) terminalPanel(g bool, frameH int, p *theme.Palette) layout.Node {
	var kid layout.Node
	leaf := func(pn int, base layout.NodeBase) layout.Node {
		d := s.termDrag
		hint := tabDrop{}
		if d.hold.moved && d.drop.pane == pn {
			hint = d.drop
		}
		return dropHinted(hint, layout.Col{NodeBase: base, Children: []layout.Node{s.termPaneNode(pn, g, p)}}, g)
	}
	kid = splitLayout(s.terms.splits, nil, termSplitIDs, g, leaf)
	return layout.Col{
		NodeBase: layout.NodeBase{ID: idTermPanel, W: layout.Grow(1), H: layout.Fixed(s.termRows(frameH) + 1)},
		Children: []layout.Node{kid},
	}
}

// termHeader is pane pn's header, a kit.PaneHeader: the caption (the first
// pane's), its terminals' tabs, then the exit hint and its actions; the top
// panes' are also the panel's splitter.
func (s *State) termHeader(pn int, tm *terminal, active, g bool) layout.Node {
	t := &s.terms
	var actions []layout.Node
	if tm != nil && tm.exited && tm.err == nil {
		actions = append(actions, layout.Label{Text: fmt.Sprintf("Exited (%d) · Enter to close", tm.code), Style: strong, Truncate: true})
	}
	if tm != nil {
		actions = append(actions, termSplitAction(pn))
	}
	if t.splits.topRight() == pn {
		actions = append(actions, kit.Action{ID: idTermHide, Icon: layout.IconChevronDown, Glyph: "▾", Tooltip: "Hide the terminal  ⌘J"}.Layout())
	}
	h := kit.PaneHeader{ID: tid(pn, idTermHeader), Active: active, Bare: true, Body: s.termTabs(pn, active, g), Actions: actions}
	if t.splits.first() == pn {
		h.Title = "Terminal"
	}
	header := h.Layout().(layout.Row)
	if h.Title == "" {
		header.Children = header.Children[1:] // no room kept for a caption
		header.PadLeft = 1                    // nor the caption's inset: the tabs start the bar
	}
	if t.splits.onTop(pn) {
		header.Box.Resize = layout.ResizeRows
	}
	if tm != nil && tm == t.pointed {
		header.Box.Fill = layout.FillInfoTint
	}
	return header
}

// rows is how many lines the terminal shows.
func (tm *terminal) rows() int {
	_, rows := tm.screen.Size()
	return max(rows, 1)
}

// name is the terminal's tab label: the title its program set, else the
// shell's name.
func (tm *terminal) name() string {
	if t := tm.screen.Title(); t != "" {
		return t
	}
	if tm.label != "" {
		return tm.label
	}
	if len(tm.argv) == 0 {
		return filepath.Base(shell()[0])
	}
	return filepath.Base(tm.argv[0])
}

// terminalPress handles a press or wheel over the terminal panel. A ⌘-press
// opens the file the text there names. A program
// that asked for the mouse gets it (Shift keeps it for Penne, as in other
// terminals); otherwise the wheel scrolls back through the scrollback, or,
// in a full-screen program without mouse support (less, man), sends arrow
// keys.
func (s *State) terminalPress(m flatte.MouseEvent, fx flatte.Effects[State]) {
	tm := s.terms.current()
	if tm == nil {
		return
	}
	wheel := m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown
	if m.Button == flatte.MouseLeft && m.Mod.Contains(flatte.ModSuper) && m.Target == idTermBody {
		s.openLink(tm, m, fx) // ⌘ is never the program's
		return
	}
	if tm.screen.MouseMode() && !m.Mod.Contains(flatte.ModShift) && m.Target == idTermBody && !tm.exited {
		if !wheel {
			s.termMouse = m.Button
			tm.back = 0
		}
		s.terminalMouse(m, m.Button)
		return
	}
	if m.Target == idTermBar && m.Button == flatte.MouseLeft {
		s.termBarDrag = true
		s.termBarTo(m)
		return
	}
	if m.Target == idTermBody && m.Button == flatte.MouseLeft {
		// Select text: a drag from here (a click alone clears it).
		x, y := s.termCell(m)
		tm.anchor = tm.screen.At(tm.back, x, y)
		tm.sel = term.Span{From: tm.anchor, To: tm.anchor}
		s.termSelecting = true
		return
	}
	if !wheel {
		return
	}
	lines := s.termLines(m)
	if !m.HasPrecise {
		lines *= wheelLines
	}
	tm.wheel += lines
	n := int(tm.wheel)
	tm.wheel -= float64(n)
	switch {
	case n == 0:
	case tm.screen.AltScreen():
		k := flatte.KeyDown
		if n < 0 {
			k, n = flatte.KeyUp, -n
		}
		for range n {
			tm.screen.Key(flatte.KeyEvent{Key: k})
		}
	default:
		tm.scrollBack(-n) // the wheel down moves toward the output
	}
}

func (s *State) mouseTerminalArea(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Target != idTermBody && m.Target != idTermPanel && m.Target != idTermBar {
		return false
	}
	if m.Button == flatte.MouseLeft || m.Button == flatte.MouseMiddle || m.Button == flatte.MouseRight {
		s.focus.Select(int(PaneTerminal))
	}
	s.terminalPress(m, fx)
	return true
}

// terminalMouse sends m to the current terminal's program as button,
// at its cell in the screen; each wheel notch (or line of a trackpad) is
// one event.
func (s *State) terminalMouse(m flatte.MouseEvent, button flatte.MouseButton) {
	tm := s.terms.current()
	if _, ok := s.termRect(idTermBody); tm == nil || !ok {
		return
	}
	cols, rows := tm.screen.Size()
	x, y := s.termPoint(m)
	x, y = min(max(x, 0), max(cols-1, 0)), min(max(y, 0), max(rows-1, 0))
	if button == flatte.MouseWheelUp || button == flatte.MouseWheelDown {
		n := int(m.ScrollLines()) // a notch is one event
		if m.HasPrecise {         // a trackpad's lines add up
			tm.wheel += s.termLines(m)
			n = int(tm.wheel)
			tm.wheel -= float64(n)
		}
		b := flatte.MouseWheelDown
		if n < 0 {
			b, n = flatte.MouseWheelUp, -n
		}
		for range n {
			tm.screen.Mouse(x, y, b, flatte.MousePress, m.Mod)
		}
		return
	}
	tm.screen.Mouse(x, y, button, m.Action, m.Mod)
}

// termCell is the screen cell under the pointer (clamped to the screen).
func (s *State) termCell(m flatte.MouseEvent) (x, y int) {
	cols, _ := s.terms.current().screen.Size()
	x, y = s.termPoint(m)
	return min(max(x, 0), max(cols, 1)), y
}

// dragTermSelection extends the selection to the pointer while the button
// is held, scrolling a line when the pointer is above or below the screen.
func (s *State) dragTermSelection(m flatte.MouseEvent) {
	tm := s.terms.current()
	if tm == nil || !tm.screen.HasLine(tm.anchor) {
		return
	}
	x, y := s.termCell(m)
	switch {
	case y < 0:
		tm.scrollBack(1)
	case y >= tm.rows():
		tm.scrollBack(-1)
	}
	y = min(max(y, 0), tm.rows()-1)
	tm.sel = term.SpanOf(tm.anchor, tm.screen.At(tm.back, x, y))
}

// termBarTo scrolls the terminal to where the pointer is on its scroll
// bar: line-precise in a window, the thumb centred under the pointer.
func (s *State) termBarTo(m flatte.MouseEvent) {
	tm := s.terms.current()
	r, ok := s.termRect(idTermBar)
	if tm == nil || !ok || r.H <= 0 {
		return
	}
	sb, rows := tm.screen.Scrollback(), tm.rows()
	_, py := m.Point()
	at := (py - float64(r.Y)) / float64(r.H)
	top := int(math.Round(at*float64(sb+rows) - float64(rows)/2))
	tm.back = min(max(sb-top, 0), sb)
}
