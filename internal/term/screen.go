// Package term is Penne's terminal: a process in a pseudo-terminal (Proc)
// and the screen its output draws (Screen). The rest of Penne sees only
// these types; the emulator (charmbracelet/x/vt) and the PTY library
// (aymanbagabas/go-pty) stay behind them, so either can be replaced.
//
// A Screen belongs to the app's loop: output is fed to it there, keys are
// sent from there, and View reads it there. Bytes the terminal sends back
// (keys, and the emulator's own replies to queries such as cursor-position
// reports) leave through a queue that never blocks the loop.
package term

import (
	"fmt"
	"image/color"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/theme"
)

// Screen is a terminal screen: what a program's output has drawn, plus its
// scrollback, modes, and title.
type Screen struct {
	emu     *vt.Emulator
	out     *Queue // bytes for the program (keys, paste, replies)
	outMu   sync.Mutex
	osc     oscFilter
	palette theme.Palette
	fgReset bool
	bgReset bool
	alt     bool
	modes   map[ansi.Mode]bool // set modes, as the emulator reports them
	noWrap  bool
	done    chan struct{} // the pump has stopped

	firstLine    int // position of the oldest retained line
	historyReset bool
	rang         bool         // a bell since Rang last asked
	hardBreaks   map[int]bool // rows ended by a newline, keyed by history line
}

const maxPaletteQueries = 256

// NewScreen returns a cols×rows screen whose input bytes go to out.
func NewScreen(cols, rows int, out *Queue) *Screen {
	s := &Screen{emu: vt.NewEmulator(max(cols, 1), max(rows, 1)), out: out, modes: map[ansi.Mode]bool{}, hardBreaks: map[int]bool{}, done: make(chan struct{})}
	s.emu.SetScrollbackSize(10_000)
	s.emu.SetCallbacks(vt.Callbacks{
		AltScreen: func(on bool) {
			if s.alt != on {
				s.resetHistory()
				s.alt = on
			}
		},
		Bell: func() { s.rang = true },
		EnableMode: func(m ansi.Mode) {
			s.modes[m] = true
			if m == ansi.ModeAutoWrap {
				s.noWrap = false
			}
		},
		DisableMode: func(m ansi.Mode) {
			delete(s.modes, m)
			if m == ansi.ModeAutoWrap {
				s.noWrap = true
			}
		},
	})
	s.emu.RegisterCsiHandler('J', func(params ansi.Params) bool {
		if n, _, _ := params.Param(0, 0); n == 3 {
			s.resetHistory()
		}
		return false // let the emulator erase the display
	})
	s.emu.RegisterOscHandler(4, s.paletteQuery)
	for _, cmd := range []int{10, 11, 110, 111} {

		s.emu.RegisterOscHandler(cmd, func(data []byte) bool {
			s.noteDefaultColor(cmd, data)
			return false
		})
	}
	// The emulator writes input to an unbuffered pipe, during Write too (its
	// replies), so something must always be reading it: this pump moves it
	// to the queue at once.
	go func() {
		defer close(s.done)
		buf := make([]byte, 4096)
		for {
			n, err := s.emu.Read(buf)
			if n > 0 {
				s.pushOut(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	return s
}

// SetOutput sends the keys and replies from now on to out. A terminal that
// starts a new process (a zmx client reattached to its session) gives it a
// fresh queue: the old one closed with the old process.
func (s *Screen) SetOutput(out *Queue) {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	s.out = out
}

// pushOut sends program input to the queue. The pump goroutine writes
// through it, so the queue is guarded: SetOutput may replace it between
// two of its reads.
func (s *Screen) pushOut(b []byte) {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	s.out.Push(b)
}

// SetPalette sets the terminal's default colors and the ANSI colors OSC 4
// reports. Indexed SGR colors remain indexes so the host can map them live.
func (s *Screen) SetPalette(p theme.Palette) {
	s.palette = p
	s.emu.SetDefaultForegroundColor(p.Text)
	s.emu.SetDefaultBackgroundColor(p.Content)
	if s.fgReset {
		s.emu.SetForegroundColor(p.Text)
	}
	if s.bgReset {
		s.emu.SetBackgroundColor(p.Content)
	}
}

func (s *Screen) noteDefaultColor(cmd int, data []byte) {
	parts := strings.Split(string(data), ";")
	if len(parts) == 1 {
		switch cmd {
		case 10, 110:
			s.fgReset = true
		case 11, 111:
			s.bgReset = true
		}
		return
	}
	if len(parts) != 2 || parts[1] == "?" || ansi.XParseColor(parts[1]) == nil {
		return
	}
	switch cmd {
	case 10:
		s.fgReset = false
	case 11:
		s.bgReset = false
	}
}

func (s *Screen) paletteQuery(data []byte) bool {
	parts := strings.Split(string(data), ";")
	if len(parts) < 3 || parts[0] != "4" {
		return false
	}
	parts = parts[1:]
	if len(parts)%2 != 0 || len(parts)/2 > maxPaletteQueries {
		return false
	}
	var out strings.Builder
	for i := 0; i < len(parts); i += 2 {
		index, err := strconv.Atoi(parts[i])
		if err != nil || index < 0 || index > 255 || parts[i+1] != "?" {
			return false
		}
		c := color.Color(ansi.IndexedColor(index))
		if index < len(s.palette.ANSI) && s.palette.ANSI[index].A != 0 {
			c = s.palette.ANSI[index]
		}
		out.WriteString("\x1b]4;")
		out.WriteString(strconv.Itoa(index))
		out.WriteByte(';')
		out.WriteString((ansi.XRGBColor{Color: c}).String())
		out.WriteString("\x1b\\")
	}
	s.pushOut([]byte(out.String()))
	return true
}

// Close stops the pump. It closes the emulator's pipe itself rather than
// calling the emulator's Close, which would race with the pump's Read.
func (s *Screen) Close() {
	if pw, ok := s.emu.InputPipe().(*io.PipeWriter); ok {
		pw.CloseWithError(io.EOF)
	}
	<-s.done
}

// SetScrollback sets how many lines the screen keeps above it.
func (s *Screen) SetScrollback(lines int) {
	before := s.emu.ScrollbackLen()
	s.emu.SetScrollbackSize(max(lines, 0))
	s.firstLine += before - s.emu.ScrollbackLen()
	s.pruneHardBreaks()
}

// Feed applies program output and reports if the displayed history reset.
func (s *Screen) Feed(p []byte) bool {
	s.historyReset = false
	sb := s.emu.Scrollback()
	limit := sb.MaxLines()
	// Trim once after the write so every evicted line can be counted.
	sb.SetMaxLines(math.MaxInt)
	s.write(s.osc.filter(p))
	evicted := max(sb.Len()-limit, 0)
	clear(sb.Lines()[:evicted])
	s.firstLine += evicted
	sb.SetMaxLines(limit)
	s.pruneHardBreaks()
	return s.historyReset
}

func (s *Screen) write(p []byte) {
	for start := 0; start < len(p); {
		i, n := start, 0
		for i < len(p) {
			if n = hardBreakLength(p, i); n > 0 {
				break
			}
			i++
		}
		if i > start {
			_, _ = s.emu.Write(p[start:i]) // to memory: it cannot fail
		}
		if n == 0 {
			return
		}
		cursor := s.emu.CursorPosition()
		line := s.firstLine + s.emu.ScrollbackLen() + cursor.Y
		s.hardBreaks[line] = true
		_, _ = s.emu.Write(p[i : i+n])
		start = i + n
	}
}

// Rang reports whether the program rang the bell since the last call.
func (s *Screen) Rang() bool {
	r := s.rang
	s.rang = false
	return r
}

func hardBreakLength(p []byte, i int) int {
	switch p[i] {
	case '\n', '\v', '\f':
		return 1
	case 0x1b:
		if i+1 < len(p) && (p[i+1] == 'D' || p[i+1] == 'E') {
			return 2
		}
	}
	return 0
}

func (s *Screen) pruneHardBreaks() {
	for line := range s.hardBreaks {
		if line < s.firstLine {
			delete(s.hardBreaks, line)
		}
	}
}

func (s *Screen) resetHistory() {
	s.firstLine += s.Scrollback() + s.emu.Height()
	clear(s.hardBreaks)
	s.historyReset = true
}

// Size is the screen size in cells.
func (s *Screen) Size() (cols, rows int) { return s.emu.Width(), s.emu.Height() }

// Title is the last title the program set ("" for none).
func (s *Screen) Title() string { return s.osc.title }

// Dir is the working directory the program last reported (OSC 7), or "".
func (s *Screen) Dir() string { return s.osc.dir }

// AltScreen reports a full-screen program (vim, less, an agent's TUI).
func (s *Screen) AltScreen() bool { return s.alt }

// Cursor is the cursor cell; ok is false while the program hides it.
func (s *Screen) Cursor() (x, y int, ok bool) {
	p := s.emu.CursorPosition()
	return p.X, p.Y, !s.emu.CursorHidden()
}

// Text is the screen as plain text, one line per row, trailing spaces cut.
func (s *Screen) Text() string {
	lines := strings.Split(s.emu.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(lines, "\n")
}

// Render is the screen as styled text (SGR sequences), one line per row:
// what a layout Text node draws in a terminal or a window.
func (s *Screen) Render() string { return s.emu.Render() }

// Scrollback is how many lines have scrolled off the top (none while a
// full-screen program has the alternate screen).
func (s *Screen) Scrollback() int {
	if s.alt {
		return 0
	}
	return s.emu.ScrollbackLen()
}

// Pos is a cell in the terminal's history, with Col counting from 0.
// Line stays on its row as it moves into scrollback and until it is lost.
type Pos struct{ Line, Col int }

// Before reports whether p comes before q.
func (p Pos) Before(q Pos) bool { return p.Line < q.Line || p.Line == q.Line && p.Col < q.Col }

// Span is the cells from From up to To (exclusive), in reading order.
type Span struct{ From, To Pos }

// SpanOf is the span between two positions, in whichever order.
func SpanOf(a, b Pos) Span {
	if b.Before(a) {
		a, b = b, a
	}
	return Span{From: a, To: b}
}

// Empty reports a span with no cells.
func (sp Span) Empty() bool { return sp.From == sp.To }

// covers reports whether cell (line, col) is in the span.
func (sp Span) covers(line, col int) bool {
	p := Pos{line, col}
	return !p.Before(sp.From) && p.Before(sp.To)
}

// At is the history position of cell (x, y) of the view scrolled back by
// back lines.
func (s *Screen) At(back, x, y int) Pos {
	back = min(max(back, 0), s.Scrollback())
	return Pos{Line: s.firstLine + s.Scrollback() - back + y, Col: max(x, 0)}
}

// HasLine reports whether p's row is still in the screen or scrollback.
func (s *Screen) HasLine(p Pos) bool {
	return p.Line >= s.firstLine && p.Line < s.firstLine+s.Scrollback()+s.emu.Height()
}

func (s *Screen) hasSpan(sp Span) bool {
	return !sp.Empty() && s.HasLine(sp.From) && s.HasLine(sp.To)
}

// RenderBack is Render scrolled back by back lines (clamped to the
// scrollback): the last back scrollback lines, then the top of the screen;
// the cells of sel, when not empty, drawn on bg.
func (s *Screen) RenderBack(back int, sel Span, bg color.Color, hover ...Span) string {
	back = min(max(back, 0), s.Scrollback())
	if !s.hasSpan(sel) {
		sel = Span{}
	}
	link := Span{}
	if len(hover) > 0 && s.hasSpan(hover[0]) {
		link = hover[0]
	}
	if back == 0 && sel.Empty() && link.Empty() {
		return s.Render()
	}
	top := s.At(back, 0, 0).Line
	return s.lines(back, func(i int, l uv.Line) string {
		if sel.Empty() && link.Empty() {
			return l.Render()
		}
		l = append(uv.Line(nil), l...)
		for x := range l {
			if !sel.Empty() && bg != nil && sel.covers(top+i, x) {
				l[x].Style.Bg = bg
			}
			if link.covers(top+i, x) {
				l[x].Style.Underline = uv.UnderlineSingle
			}
		}
		return l.Render()
	})
}

// SpanText is the text of sp, lines joined by newlines, trailing spaces
// cut from each.
func (s *Screen) SpanText(sp Span) string {
	if !s.hasSpan(sp) {
		return ""
	}
	var out []string
	for line := sp.From.Line; line <= sp.To.Line; line++ {
		l := s.lineAt(line)
		from, to := 0, len(l)
		if line == sp.From.Line {
			from = min(sp.From.Col, len(l))
		}
		if line == sp.To.Line {
			to = min(sp.To.Col, len(l))
		}
		out = append(out, strings.TrimRight(l[from:max(from, to)].String(), " "))
	}
	var text strings.Builder
	for i, line := range out {
		if i > 0 && !s.softWrappedLine(sp.From.Line+i-1) {
			text.WriteByte('\n')
		}
		text.WriteString(line)
	}
	return text.String()
}

// TextBack is RenderBack as plain text, trailing spaces cut.
func (s *Screen) TextBack(back int) string {
	back = min(max(back, 0), s.Scrollback())
	return s.lines(back, func(_ int, l uv.Line) string { return strings.TrimRight(l.String(), " ") })
}

// lines renders the rows shown back lines into the scrollback, each (row
// i of the view) with line.
func (s *Screen) lines(back int, line func(i int, l uv.Line) string) string {
	rows := s.emu.Height()
	top := s.At(back, 0, 0).Line
	out := make([]string, rows)
	for i := range rows {
		out[i] = line(i, s.lineAt(top+i))
	}
	return strings.Join(out, "\n")
}

// lineAt is history line idx (scrollback first, then the screen's rows),
// cut to the screen's width; empty past either end.
func (s *Screen) lineAt(idx int) uv.Line {
	cols := s.emu.Width()
	n := s.Scrollback()
	idx -= s.firstLine
	if idx < 0 || idx >= n+s.emu.Height() {
		return nil
	}
	if idx < n {
		l := s.emu.Scrollback().Line(idx)
		if len(l) > cols {
			l = l[:cols]
		}
		return l
	}
	l := make(uv.Line, cols)
	for x := range cols {
		if c := s.emu.CellAt(x, idx-n); c != nil {
			l[x] = *c
		} else {
			l[x] = uv.EmptyCell
		}
	}
	return l
}

// Mouse sends a mouse event at cell (x, y) of the screen to the program,
// encoded as it asked (MouseMode): presses, releases, motion while a button
// is held, and the wheel.
func (s *Screen) Mouse(x, y int, button flatte.MouseButton, action flatte.MouseAction, mod flatte.Mod) {
	b, ok := map[flatte.MouseButton]uv.MouseButton{
		flatte.MouseLeft: uv.MouseLeft, flatte.MouseMiddle: uv.MouseMiddle, flatte.MouseRight: uv.MouseRight,
		flatte.MouseWheelUp: uv.MouseWheelUp, flatte.MouseWheelDown: uv.MouseWheelDown,
		flatte.MouseWheelLeft: uv.MouseWheelLeft, flatte.MouseWheelRight: uv.MouseWheelRight,
	}[button]
	if !ok && action != flatte.MouseMotion {
		return
	}
	var m uv.KeyMod
	if mod.Contains(flatte.ModShift) {
		m |= uv.ModShift
	}
	if mod.Contains(flatte.ModAlt) {
		m |= uv.ModAlt
	}
	if mod.Contains(flatte.ModCtrl) {
		m |= uv.ModCtrl
	}
	ev := uv.Mouse{X: x, Y: y, Button: b, Mod: m}
	switch {
	case b == uv.MouseWheelUp || b == uv.MouseWheelDown || b == uv.MouseWheelLeft || b == uv.MouseWheelRight:
		s.emu.SendMouse(uv.MouseWheelEvent(ev))
	case action == flatte.MousePress:
		s.emu.SendMouse(uv.MouseClickEvent(ev))
	case action == flatte.MouseRelease:
		s.emu.SendMouse(uv.MouseReleaseEvent(ev))
	case action == flatte.MouseMotion:
		s.emu.SendMouse(uv.MouseMotionEvent(ev))
	}
}

// ClearScrollback forgets the lines scrolled off the top.
func (s *Screen) ClearScrollback() {
	s.firstLine += s.emu.ScrollbackLen()
	s.emu.ClearScrollback()
	s.pruneHardBreaks()
}

// SetColors sets the default foreground and background (the theme's), used
// where the program sets none and reported when it asks.
func (s *Screen) SetColors(fg, bg color.Color) {
	s.emu.SetDefaultForegroundColor(fg)
	s.emu.SetDefaultBackgroundColor(bg)
}

// Paste sends text as a paste (bracketed when the program asked for it),
// without control characters but tabs and line ends: an escape in it could
// end the bracket, and what follows would be typed.
func (s *Screen) Paste(text string) {
	s.emu.Paste(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return -1
		}
		return r
	}, text))
}

// Key sends a key press; ok is false for keys the terminal has no encoding
// for.
func (s *Screen) Key(k flatte.KeyEvent) (ok bool) {
	if seq, ok := EditKey(k); ok {
		s.emu.SendText(seq)
		return true
	}
	if seq, ok := modifiedKey(k); ok {
		s.emu.SendText(seq)
		return true
	}
	ev, ok := keyEvent(k)
	if ok {
		s.emu.SendKey(ev)
	}
	return ok
}

// Focus reports focus changes to programs that asked for them.
func (s *Screen) Focus(on bool) {
	if on {
		s.emu.Focus()
	} else {
		s.emu.Blur()
	}
}

// MouseMode reports whether the program asked for mouse events (then
// clicks and wheel go to it; otherwise the wheel scrolls back).
func (s *Screen) MouseMode() bool {
	for _, m := range []ansi.Mode{ansi.ModeMouseX10, ansi.ModeMouseNormal, ansi.ModeMouseButtonEvent, ansi.ModeMouseAnyEvent} {
		if s.modes[m] {
			return true
		}
	}
	return false
}

// EditKey is what macOS terminals send for text editing keys, as Warp and
// iTerm's natural text editing do: Ctrl or Option+Delete deletes a word
// (Ctrl-W, ESC DEL), ⌘+Delete the line before the cursor (Ctrl-U), Option+
// arrows move by word (ESC b, ESC f), ⌘+arrows to the line's start and end
// (Ctrl-A, Ctrl-E). ok is false for other keys.
func EditKey(k flatte.KeyEvent) (seq string, ok bool) {
	mod := k.Mod &^ flatte.ModShift
	switch {
	case k.Key == flatte.KeyBackspace && mod == flatte.ModCtrl:
		return "\x17", true
	case k.Key == flatte.KeyBackspace && mod == flatte.ModAlt:
		return "\x1b\x7f", true
	case k.Key == flatte.KeyBackspace && mod == flatte.ModSuper:
		return "\x15", true
	case k.Key == flatte.KeyLeft && mod == flatte.ModAlt:
		return "\x1bb", true
	case k.Key == flatte.KeyRight && mod == flatte.ModAlt:
		return "\x1bf", true
	case k.Key == flatte.KeyLeft && mod == flatte.ModSuper:
		return "\x01", true
	case k.Key == flatte.KeyRight && mod == flatte.ModSuper:
		return "\x05", true
	}
	return "", false
}

// modifiedKey is xterm's encoding of a cursor, editing or function key
// held with Shift or Ctrl (CSI 1;m A, CSI n;m ~), which the emulator drops:
// Shift+Up and Down, Ctrl+Left and Right reach the program as other
// terminals send them. Alt alone keeps the emulator's ESC prefix.
func modifiedKey(k flatte.KeyEvent) (string, bool) {
	if !k.Mod.Contains(flatte.ModShift) && !k.Mod.Contains(flatte.ModCtrl) {
		return "", false
	}
	m := 1
	if k.Mod.Contains(flatte.ModShift) {
		m++
	}
	if k.Mod.Contains(flatte.ModAlt) {
		m += 2
	}
	if k.Mod.Contains(flatte.ModCtrl) {
		m += 4
	}
	if k.Key == flatte.KeyTab && m == 2 {
		return "\x1b[Z", true // Shift+Tab, a back tab
	}
	letters := map[flatte.Key]byte{
		flatte.KeyUp: 'A', flatte.KeyDown: 'B', flatte.KeyRight: 'C', flatte.KeyLeft: 'D',
		flatte.KeyHome: 'H', flatte.KeyEnd: 'F',
		flatte.KeyF1: 'P', flatte.KeyF2: 'Q', flatte.KeyF3: 'R', flatte.KeyF4: 'S',
	}
	if c, ok := letters[k.Key]; ok {
		return fmt.Sprintf("\x1b[1;%d%c", m, c), true
	}
	numbers := map[flatte.Key]int{
		flatte.KeyDelete: 3, flatte.KeyPageUp: 5, flatte.KeyPageDown: 6,
		flatte.KeyF5: 15, flatte.KeyF6: 17, flatte.KeyF7: 18, flatte.KeyF8: 19,
		flatte.KeyF9: 20, flatte.KeyF10: 21, flatte.KeyF11: 23, flatte.KeyF12: 24,
	}
	if n, ok := numbers[k.Key]; ok {
		return fmt.Sprintf("\x1b[%d;%d~", n, m), true
	}
	return "", false
}

// keyEvent maps a Flatte key to the emulator's.
func keyEvent(k flatte.KeyEvent) (uv.KeyPressEvent, bool) {
	var mod uv.KeyMod
	if k.Mod.Contains(flatte.ModShift) {
		mod |= uv.ModShift
	}
	if k.Mod.Contains(flatte.ModAlt) {
		mod |= uv.ModAlt
	}
	if k.Mod.Contains(flatte.ModCtrl) {
		mod |= uv.ModCtrl
	}
	codes := map[flatte.Key]rune{
		flatte.KeyUp: uv.KeyUp, flatte.KeyDown: uv.KeyDown, flatte.KeyLeft: uv.KeyLeft, flatte.KeyRight: uv.KeyRight,
		flatte.KeyEnter: uv.KeyEnter, flatte.KeyTab: uv.KeyTab, flatte.KeyBackspace: uv.KeyBackspace,
		flatte.KeyEscape: uv.KeyEscape, flatte.KeyDelete: uv.KeyDelete, flatte.KeyHome: uv.KeyHome,
		flatte.KeyEnd: uv.KeyEnd, flatte.KeyPageUp: uv.KeyPgUp, flatte.KeyPageDown: uv.KeyPgDown,
		flatte.KeyF1: uv.KeyF1, flatte.KeyF2: uv.KeyF2, flatte.KeyF3: uv.KeyF3, flatte.KeyF4: uv.KeyF4,
		flatte.KeyF5: uv.KeyF5, flatte.KeyF6: uv.KeyF6, flatte.KeyF7: uv.KeyF7, flatte.KeyF8: uv.KeyF8,
		flatte.KeyF9: uv.KeyF9, flatte.KeyF10: uv.KeyF10, flatte.KeyF11: uv.KeyF11, flatte.KeyF12: uv.KeyF12,
	}
	switch {
	case k.Key == flatte.KeyCtrlC:
		return uv.KeyPressEvent{Code: 'c', Mod: uv.ModCtrl}, true
	case k.Key == flatte.KeyCharacter && k.Rune != 0:
		ev := uv.KeyPressEvent{Code: k.Rune, Mod: mod}
		if mod&(uv.ModCtrl|uv.ModAlt) == 0 {
			ev.Text = string(k.Rune)
		}
		if mod&uv.ModCtrl != 0 && k.Rune >= 'A' && k.Rune <= 'Z' {
			ev.Code = k.Rune - 'A' + 'a'
		}
		return ev, true
	}
	if k.Key == flatte.KeyEnter && mod&uv.ModShift != 0 {
		// The emulator has no Shift+Enter (no kitty keyboard protocol):
		// send Alt+Enter, ESC CR, which claude and line editors read as a
		// newline — what other terminals are set up to send.
		mod = mod&^uv.ModShift | uv.ModAlt
	}
	if c, ok := codes[k.Key]; ok {
		return uv.KeyPressEvent{Code: c, Mod: mod}, true
	}
	return uv.KeyPressEvent{}, false
}

// Queue is an unbounded byte queue: Push never blocks, Pop waits. It
// carries input from the loop to the goroutine writing the PTY, so a
// program that stops reading its input can never stall the UI.
type Queue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	closed bool
}

// NewQueue returns an empty queue.
func NewQueue() *Queue {
	q := &Queue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// maxQueued is how much waits for a program that does not read: a flood of
// replies it asked for is dropped past that.
const maxQueued = 8 << 20

// Push appends p (copied), unless too much waits already.
func (q *Queue) Push(p []byte) {
	q.mu.Lock()
	if !q.closed && len(q.buf) < maxQueued {
		q.buf = append(q.buf, p...)
		q.cond.Signal()
	}
	q.mu.Unlock()
}

// Pop waits for bytes and takes them all; ok is false once the queue is
// closed and empty.
func (q *Queue) Pop() (p []byte, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.buf) == 0 && !q.closed {
		q.cond.Wait()
	}
	if len(q.buf) == 0 {
		return nil, false
	}
	p, q.buf = q.buf, nil
	return p, true
}

// Close wakes Pop for good; pending bytes are still delivered.
func (q *Queue) Close() {
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	q.mu.Unlock()
}
