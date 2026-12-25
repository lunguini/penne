package app

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/zmx"
)

// Layout IDs inside a terminal pane.
const (
	idTermBody   = "term.body"
	idTermBar    = "term.bar"
	idTermHeader = "term.header"
)

// terminal is one shell: its process, the screen output
// draws, and the scope its output stream and exit watch run in (cancelled
// when it is closed).
type terminal struct {
	pending layout.Rect // a size it takes once the size settles (W 0: none)
	id      int
	screen  *term.Screen
	proc    term.Process
	scope   *flatte.Scope
	exited  bool
	code    int
	err     error // failed to start

	in       *term.Queue // input to the program (keys go through the screen)
	argv     []string    // what it runs
	dir      string      // the folder it started in
	hist     term.Hist   // its shell's own history (none: Hist{})
	histName string      // that history's name, kept with the workspace
	label    string      // its tab name until the program sets a title ("": the shell's)
	session  string      // the zmx session it shows ("": a plain shell)

	flash *flatte.Scope // a visual bell showing (nil: none), ending it

	// reattached is when its zmx client was reattached, newest last: too
	// many in a short while end the terminal instead.
	reattached []time.Time

	// back is how many lines the view is scrolled into the scrollback (0:
	// following the output); wheel is trackpad scrolling not yet a line.
	back  int
	wheel float64

	// sel is the selected text (empty: none), from anchor where the drag
	// began; positions stay on their rows while the history keeps them.
	sel    term.Span
	anchor term.Pos

	// pick is the prompt of the command stepped to or pointed at, while
	// picked (termmarks.go).
	pick   term.Pos
	picked bool

	find termFind // its find bar (termfind.go)
}

// restoreDir follows the local shell even when its prompt does not emit OSC 7.
func (tm *terminal) restoreDir() string {
	if tm.session == "" && tm.proc != nil { // a zmx client's directory is not its shell's
		if dir := tm.proc.Directory(); dir != "" {
			return dir
		}
	}
	if tm.screen != nil {
		return tm.place()
	}
	return tm.dir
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

// terminals holds terminal processes, the most recently shown one, and panel state.
type terminals struct {
	reflow         pause // the pending reflow of large terminals (reflowLater)
	reflowDue      bool  // a terminal waits for one
	open           bool
	list           []*terminal
	cur            int
	nextID         int
	cols, rows     int           // the active pane's size
	palette        theme.Palette // what the terminals were last painted in (syncTermPalette)
	zmxMissingSaid bool          // the notice that zmx is missing was shown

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

// panelRows is the default terminal body size before a frame is laid out.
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

// toggleTerminal opens the terminal panes if needed and focuses them.
func (s *State) toggleTerminal(fx flatte.Effects[State]) {
	t := &s.terms
	if t.open {
		s.hideTerminal()
		return
	}
	t.open = true
	s.restoreHiddenTerminals()
	if s.firstTerminalPane() < 0 {
		s.newTerminal(fx)
		return
	}
	p := s.firstTerminalPane()
	if tm := s.terminalAtPane(p); tm != nil {
		s.showTerminal(tm)
	}
}

func (s *State) toggleTerminalFocus(fx flatte.Effects[State]) {
	if s.focused() == PaneTerminal {
		p := s.editorPaneIndex()
		if p >= 0 && p < len(s.panes) {
			pane := &s.panes[p]
			for i, tab := range pane.tabs {
				if tab.terminal == nil {
					pane.shown = i
					break
				}
			}
			s.pane = p
			s.lastEditorView = pane.viewID
			s.lastEditorPath = pane.shownPath()
			s.focus.Select(int(PaneEditor))
			return
		}
		s.focus.Select(int(PaneTree))
		return
	}
	if !s.terms.open {
		s.terms.open = true
	}
	if s.firstTerminalPane() < 0 {
		s.newTerminal(fx)
		return
	}
	s.showTerminal(s.terminalAtPane(s.firstTerminalPane()))
}

// hideTerminal hides every terminal tab, their shells running on: the
// panes holding only terminals go, and a pane of files and terminals
// showing a terminal turns to its nearest file (it comes back with them).
func (s *State) hideTerminal() {
	s.terms.open = false
	for i := range s.panes {
		p := &s.panes[i]
		if tm := p.terminal(); tm != nil && !p.terminalOnly() {
			p.hidden, p.shown = tm, p.fileNear(p.shown)
			if i == s.pane {
				s.activateShownTab(i)
			}
		}
	}
	s.leaveHiddenPane()
}

// leaveHiddenPane moves on from the active pane when it holds only
// terminals and they are hidden.
func (s *State) leaveHiddenPane() {
	if s.pane < 0 || s.pane >= len(s.panes) || !s.panes[s.pane].terminalOnly() {
		return
	}
	// Focus moves to a pane that stays: one showing a file first, else a
	// mixed one as it is (its shown tab untouched).
	target := -1
	for i := range s.panes {
		if p := &s.panes[i]; !p.terminalOnly() && (target < 0 || p.terminal() == nil && s.panes[target].terminal() != nil) {
			target = i
		}
	}
	if target >= 0 {
		s.activatePane(target)
		return
	}
	if s.focused() == PaneTerminal {
		s.focus.Select(int(PaneTree))
	}
}

// openTerminal is New Terminal: the terminal panel shows, with a new shell
// in it, and has focus.
func (s *State) openTerminal(fx flatte.Effects[State]) {
	s.terms.open = true
	s.newTerminal(fx)
	s.focus.Select(int(PaneTerminal))
}

// terminalFocused reports whether a terminal has the keyboard: the
// terminal panel, or a terminal tab shown in the active pane.
func (s *State) terminalFocused() bool {
	return s.focused() == PaneTerminal || s.focused() == PaneEditor && s.activePane().terminal() != nil
}

// newTerminal starts a shell where new terminals start (the project's
// folder unless set otherwise) and shows it.
func (s *State) newTerminal(fx flatte.Effects[State]) {
	s.newTerminalIn(s.termStartDir(), fx)
}

// newTerminalIn starts a shell in dir and shows it.
func (s *State) newTerminalIn(dir string, fx flatte.Effects[State]) *terminal {
	p := s.ensureTerminalLeaf()
	if p < 0 {
		return nil
	}
	tm := s.startTerminal(dir, "", "", fx)
	s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
	s.panes[p].shown = len(s.panes[p].tabs) - 1
	s.showTerminal(tm)
	return tm
}

// startTerminal starts a terminal in dir whose shell keeps its history
// under hist (a new name when ""), so a restored terminal's ↑ finds its
// commands. A dir gone from disk (a deleted folder the shell or file was
// in) is the project's: no program starts in a missing folder.
func (s *State) startTerminal(dir, hist, session string, fx flatte.Effects[State]) *terminal {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		dir = s.rootAbs()
	}
	t := &s.terms
	cols, rows := t.cols, t.rows
	if cols <= 0 || rows <= 0 { // not laid out yet: the editor's width
		cols, rows = max(s.editorBody.W-1, 80), panelRows
	}
	in := term.NewQueue()
	screen := term.NewScreen(cols, rows, in)
	screen.SetPalette(s.termPalette())
	t.palette = s.termPalette()
	tm := &terminal{id: t.nextID, screen: screen, in: in, argv: shellFor(s.settings.cfg.Terminal.Shell), dir: dir}
	tm.screen.SetScrollback(s.settings.cfg.Terminal.ScrollbackLines())
	t.nextID++
	t.list = append(t.list, tm)
	if h, name, ok := s.shellHistory(tm.argv[0], hist); ok && (session == "" || zmx.Owned(session)) { // a shell made elsewhere keeps its own
		if err := h.Seed(); err != nil {
			s.notice = "Terminal history not seeded: " + err.Error()
		}
		tm.hist, tm.histName = h, name
	}
	if s.zmxToStart() != "" {
		if session == "" {
			session = zmx.NewName(filepath.Base(s.rootAbs()))
		}
		tm.session = session
	}
	s.startTermProcess(tm, fx)
	return tm
}

// startTermProcess runs tm's program in a new process, attached to its zmx
// session when it has one, and watches its output and its exit in a scope
// of its own. It replaces the process tm had (a zmx client that let go):
// that one is closed with the input queue it read, and the new one reads a
// fresh queue, which the screen sends keys to from now on. A program that
// fails to start ends the terminal, the reason on its screen.
func (s *State) startTermProcess(tm *terminal, fx flatte.Effects[State]) {
	if tm.scope != nil {
		tm.scope.Cancel()
	}
	if tm.proc != nil {
		tm.proc.Close()
		tm.in = term.NewQueue()
		tm.screen.SetOutput(tm.in)
	}
	env := s.zmxHookEnv(tm, s.termEnv(tm.id))
	if tm.histName != "" {
		env = append(env, tm.hist.Env...)
	}
	cols, rows := tm.screen.Size()
	argv, env := s.shellIntegration(tm.argv, env)
	zmxPath := s.zmxProgram()
	if tm.session != "" {
		argv = zmx.Argv(zmxPath, tm.session, filepath.Base(s.rootAbs()), tm.argv) // reattaches when it still runs
	}
	proc, err := s.deps.startTerm(argv, tm.dir, env, cols, rows, tm.in)
	if err != nil {
		tm.proc = nil
		tm.err, tm.exited = err, true
		tm.screen.Feed([]byte("Could not start a shell: " + err.Error() + "\r\n"))
		return
	}
	tm.proc = proc
	tm.scope = flatte.NewScope(fx, fmt.Sprintf("term.%d", tm.id))
	session, list := tm.session, s.deps.listSessions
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
			s.termFindOutput(tm, fx)
		})
	flatte.ScopeGo(tm.scope, fx,
		func(ctx context.Context) (termExit, error) {
			select {
			case <-proc.Exited():
				e := termExit{code: proc.ExitCode()}
				if session != "" {
					e.live = sessionRuns(ctx, zmxPath, session, list)
				}
				return e, nil
			case <-ctx.Done():
				return termExit{}, ctx.Err()
			}
		},
		func(s *State, e termExit, err error) {
			if err == nil {
				s.clientExited(tm, e, fx)
			}
		})
}

func (s *State) setAppearance(a flatte.Appearance) {
	if a == flatte.AppearanceUnknown {
		a = flatte.AppearanceDark
	}
	if s.appearance == a {
		return
	}
	s.appearance = a
	s.syncTermPalette()
}

// termPalette is the palette terminals draw their colors in: the chosen
// theme's, in the window's appearance.
func (s *State) termPalette() theme.Palette {
	th, _ := s.settings.baseTheme(s.settings.shownAppearance())
	return *th.Palette(s.appearance.Dark())
}

// syncTermPalette repaints every terminal in termPalette when it changed
// (a theme chosen, reset or read from the settings file; the appearance).
func (s *State) syncTermPalette() {
	p := s.termPalette()
	if p == s.terms.palette {
		return
	}
	s.terms.palette = p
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
// history would go with it (quitting Penne keeps terminals instead),
// unless the settings say not to ask; ticking "Don't ask again" as it
// closes turns that setting on.
func (s *State) requestCloseTerminal(i int, fx flatte.Effects[State]) {
	if i < 0 || i >= len(s.terms.list) {
		return
	}
	tm := s.terms.list[i]
	if fi, err := os.Stat(tm.hist.File); s.settings.cfg.Terminal.NoCloseConfirm || tm.histName == "" || err != nil || fi.Size() == 0 {
		s.closeTerminal(i, true)
		return
	}
	flatte.AlertChecked(fx, "terminal.close", flatte.AlertDialog{
		Title:   "Close " + tm.name() + "?",
		Message: "Its shell history is deleted with it. Quitting Penne keeps terminals, history included, for next time.",
		Buttons: []string{"Close", "Cancel"},
		Check:   "Don't ask again",
	}, func(s *State, button int, dontAsk bool, err error) {
		if err != nil || button != 0 {
			return
		}
		if dontAsk { // Settings ▸ Terminal turns it back on
			s.settings.cfg.Terminal.NoCloseConfirm = true
			s.saveSettings(fx)
		}
		for j, t := range s.terms.list { // the list may have changed meanwhile
			if t == tm {
				s.closeTerminal(j, true)
			}
		}
	})
}

// closeTerminal ends terminal i (hanging up its shell) and removes it,
// deleting its shell history when forget says; the panes hide when none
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
	tm.find.stop()
	if tm.proc != nil {
		tm.proc.Close()
	}
	if zmxPath := s.zmxProgram(); forget && zmx.Owned(tm.session) && zmxPath != "" { // one made elsewhere is only let go
		if file := s.hookFile(tm.session); file != "" {
			_ = os.Remove(file) // best effort: a leftover names a session that is gone
		}
		kill, name, proc := s.deps.killSession, tm.session, tm.proc
		go func() { // closed by hand: its shell ends, unless a terminal elsewhere still shows it
			if proc != nil {
				select { // Penne's own client lets go first, so it is not counted
				case <-proc.Exited():
				case <-time.After(2 * time.Second):
				}
			}
			_, _ = kill(zmxPath, name)
		}()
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
	p, wasActive := s.untab(tm)
	cur := t.current()
	t.list = append(t.list[:i], t.list[i+1:]...)
	if cur == tm {
		cur = nil
		if p >= 0 && p < len(s.panes) {
			cur = s.panes[p].terminal()
		}
		if cur == nil && len(t.list) > 0 {
			cur = t.list[min(i, len(t.list)-1)]
		}
	} else if t.cur > i {
		t.cur--
	}
	if cur != nil {
		t.cur = slices.Index(t.list, cur)
	} else {
		t.cur = 0
	}
	if wasActive {
		s.activateAfterUntab()
	}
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
	tm := s.terminalAtPane(p)
	if tm == nil {
		return
	}
	if p == s.pane {
		t.cols, t.rows = r.W, r.H
	}
	if c, rows := tm.screen.Size(); c == r.W && rows == r.H {
		tm.pending = layout.Rect{}
		return
	}
	if tm.screen.Scrollback() > reflowNowBelow {
		tm.pending = r
		t.reflowDue = true
		return
	}
	tm.pending = layout.Rect{}
	tm.resize(r.W, r.H)
	s.refreshTerminalHover()
}

// terminalKey handles a key while the terminal has focus. Everything goes
// to the shell (Tab, Esc, Ctrl+letters included) except Penne's own
// bindings: the terminal toggle, and ⌘ chords, which a shell never gets
// (a window's menu takes most of them before the view does).
func (s *State) terminalKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	tm := s.terms.current()
	if tm != nil && tm.find.open && !s.is(k, mTerminalFocus) {
		// The bar has the keys; a chord it has no use for is the app's,
		// never the program's.
		if !s.termFindKey(tm, k, fx) && !s.terminalShortcut(k, fx) {
			s.shortcut(k, fx)
		}
		return
	}
	switch {
	case s.is(k, mTerminalFocus):
		s.toggleTerminalFocus(fx)
	case s.is(k, mToggleTerm): // the chord that called it sends it away
		s.menu(mToggleTerm, fx)
	case k.Mod.Contains(flatte.ModSuper) && s.terminalShortcut(k, fx):
	case k.Mod.Contains(flatte.ModSuper) && tm != nil && !tm.exited && isEditKey(k):
		tm.back, tm.sel = 0, term.Span{}
		s.answeredInTerminal(tm)
		tm.screen.Key(k) // ⌘+Delete and ⌘-arrows edit the program's line
	case k.Mod.Contains(flatte.ModSuper):
		s.shortcut(k, fx) // ⌘P and friends work from the terminal too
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
		tm.back, tm.sel, tm.picked = 0, term.Span{}, false // typing returns to the output
		s.answeredInTerminal(tm)
		tm.screen.Key(k)
	}
}

// clearTerminal clears the current terminal's screen and scrollback, as
// Terminal.app's ⌘K.
func (s *State) clearTerminal() {
	if tm := s.terms.current(); tm != nil {
		tm.screen.Feed([]byte("\x1b[H\x1b[2J"))
		tm.screen.ClearScrollback()
		tm.back, tm.sel = 0, term.Span{}
	}
}

// stepTerminal shows the next (1) or previous (-1) terminal, past hidden
// ones.
func (s *State) stepTerminal(d int) {
	n := len(s.terms.list)
	for i, step := s.terms.cur, 0; step < n; step++ {
		i = ((i+d)%n + n) % n
		if tm := s.terms.list[i]; !s.terminalHidden(tm) {
			s.showTerminal(tm)
			return
		}
	}
}

func isEditKey(k flatte.KeyEvent) bool { _, ok := term.EditKey(k); return ok }

// closeAllTerminals hangs up every shell (quitting Penne), keeping their
// histories for the restored terminals.
func (s *State) closeAllTerminals() {
	for len(s.terms.list) > 0 {
		s.closeTerminal(len(s.terms.list)-1, false)
	}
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

// linkMod reports a modifier with which a press opens the link under it: ⌘,
// and in a terminal, which sends no ⌘ with a press, ⌃ or ⌥ too.
func (s *State) linkMod(mod flatte.Mod) bool {
	return mod.Contains(flatte.ModSuper) || !s.inWindow() && mod&(flatte.ModCtrl|flatte.ModAlt) != 0
}

// terminalPress handles a press or wheel over a terminal pane. A ⌘-press
// (linkMod) opens the file the text there names. A program
// that asked for the mouse gets it (Shift keeps it for Penne, as in other
// terminals); otherwise the wheel scrolls back through the scrollback, or,
// in a full-screen program without mouse support (less, man), sends arrow
// keys.
func (s *State) terminalPress(m flatte.MouseEvent, fx flatte.Effects[State]) {
	tm := s.terms.current()
	if tm == nil {
		return
	}
	wheel := isWheel(m.Button)
	if m.Button == flatte.MouseLeft && s.linkMod(m.Mod) && m.Target == idTermBody {
		x, y := s.termCell(m)
		at := tm.screen.At(tm.back, x, y)
		if _, link := linkAt(tm, at); link || m.Mod.Contains(flatte.ModSuper) { // ⌘ is never the program's
			s.openLink(tm, at, fx)
			return
		}
	}
	if x, y := s.termPoint(m); m.Target == idTermBody && x < 0 && m.Button == flatte.MouseLeft && s.pressGutter(tm, y) {
		return // the gutter is Penne's: a command's mark selects its output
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
	if m.Target != idTermBody && m.Target != idTermBar {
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
	if isWheel(button) {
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
	if m.Action == flatte.MousePress {
		s.answeredInTerminal(tm)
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

// restoreHiddenTerminals shows again the terminal each pane of files and
// terminals showed when they were hidden, if the pane still holds it.
func (s *State) restoreHiddenTerminals() {
	for i := range s.panes {
		p := &s.panes[i]
		if tm := p.hidden; tm != nil {
			if j := slices.IndexFunc(p.tabs, func(tab paneTab) bool { return tab.terminal == tm }); j >= 0 {
				p.shown = j
			}
			p.hidden = nil
		}
	}
}

// shellIntegration is argv and env changed to start the shell with
// Penne's prompt marks (term.Integrate, its scripts in the state folder),
// unless the settings say not to; through zmx too, which runs the shell
// with the client's environment when it makes the session.
func (s *State) shellIntegration(argv, env []string) ([]string, []string) {
	if s.settings.cfg.Terminal.NoShellIntegration {
		return argv, env
	}
	dir, err := s.deps.stateDir()
	if err != nil || dir == "" { // no state folder: nowhere for the scripts
		return argv, env
	}
	a, e, _, err := term.Integrate(filepath.Join(dir, "shell"), argv, env, os.LookupEnv)
	if err != nil {
		s.notice = "Shell integration is off for this terminal: " + err.Error()
		return argv, env
	}
	return a, e
}

// zmxProgram is the zmx to run terminals in, or "" for plain shells: off in the
// settings, or not installed.
func (s *State) zmxProgram() string {
	if s.settings.cfg.Terminal.NoZmx {
		return ""
	}
	return s.deps.zmxPath()
}

// zmxToStart is zmxProgram for a terminal about to start, which says once,
// in the notice line, that zmx is not installed.
func (s *State) zmxToStart() string {
	p := s.zmxProgram()
	if p == "" && !s.settings.cfg.Terminal.NoZmx && !s.terms.zmxMissingSaid {
		s.terms.zmxMissingSaid = true
		s.notice = "zmx is not installed: terminals end when Penne quits (brew install neurosnap/tap/zmx)"
	}
	return p
}
