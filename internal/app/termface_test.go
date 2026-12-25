package app

import (
	"maps"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/fonts"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
)

func TestWithTerminalFace(t *testing.T) {
	t.Parallel()
	if th := withTerminalFace(nil, config.Terminal{}); th != nil {
		t.Fatalf("a theme with nothing set: %+v", th.Type.Terminal)
	}
	if th := withTerminalFace(nil, config.Terminal{LineSpacing: 1, Font: "  "}); th != nil {
		t.Fatal("a theme for spacing 1 and a blank font")
	}
	def := theme.Default()
	th := withTerminalFace(nil, config.Terminal{Font: " Hack ", FontSize: 13})
	if th == nil || th.TerminalFont != "Hack" || th.Type.Terminal.Size != 13 || th.Type.Terminal.Line != 0 || th.Type.Code != def.Type.Code || th.MonoFont != fonts.Mono {
		t.Fatalf("Hack 13: %q %+v", th.TerminalFont, th.Type)
	}
	// Spacing scales the line code has at the size: the code size when
	// the terminal follows it.
	th = withTerminalFace(nil, config.Terminal{LineSpacing: 1.5})
	if th == nil || th.Type.Terminal.Size != 0 || th.Type.Terminal.Line != 29 { // 19 × 1.5, rounded
		t.Fatalf("spacing 1.5: %+v", th.Type.Terminal)
	}
	big := themeFor(config.Appearance{CodeFontSize: 20})
	th = withTerminalFace(big, config.Terminal{LineSpacing: 1.2})
	if th == big || th.Type.Code.Size != 20 || th.Type.Terminal.Line != 35 { // 29.2 × 1.2, rounded
		t.Fatalf("over 26pt code: %+v %+v", th.Type.Code, th.Type.Terminal)
	}
	if big.Type.Terminal != (theme.TextSpec{}) {
		t.Fatal("the appearance's design changed")
	}
	th = withTerminalFace(nil, config.Terminal{FontSize: 20, LineSpacing: 1.1})
	if th.Type.Terminal.Size != 20 || th.Type.Terminal.Line != 32 { // 29.2 × 1.1
		t.Fatalf("20pt, 1.1: %+v", th.Type.Terminal)
	}
}

// terminalSettings opens Settings ▸ Terminal, the page all in view.
func terminalSettings(t *testing.T, options ...testOption) *flatest.Driver[State] {
	t.Helper()
	d, _ := editing(t, "long.txt", options...)
	d.Send(cmdKey(','))
	d.Resize(120, 72)
	d.State().settings.group = "terminal"
	d.Settle()
	return d
}

// Kept serial: the terminal test host shares one cell palette.
func TestTerminalFontSettings(t *testing.T) {
	path := freshSettings(t)
	_, fontOption, _ := fakeFonts(t, testFonts)
	d := terminalSettings(t, settingsAt(path), fontOption)
	s := d.State()
	frame := frameText(d.Frame())
	for _, want := range []string{"FONT", "Terminal font", "Same as code ▾", "Terminal text size", "Line spacing", "1.0", "1.5", "Shell"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("no %q:\n%s", want, frame)
		}
	}
	if strings.Index(frame, "Terminal font") > strings.Index(frame, "Scrollback") {
		t.Fatalf("the font section is not above the shell's:\n%s", frame)
	}
	if s.settings.termSize.Value != "13" || d.Frame().Theme != nil {
		t.Fatalf("size shows %q; theme %+v", s.settings.termSize.Value, d.Frame().Theme)
	}

	// The font picker lists the monospaced families, after "Same as code".
	nth(t, d, "Same as code ▾", 0)
	if s.activeOverlay() != overlayFont || s.settings.fontPick.key != keyTermFont {
		t.Fatalf("no terminal font picker:\n%s", frameText(d.Frame()))
	}
	if got := strings.Join(fontNames(s), ","); got != ",Fira Code,Menlo" {
		t.Fatalf("rows %q", got)
	}
	if !strings.Contains(frameText(d.Frame()), "Show all fonts") {
		t.Fatal("no Show all fonts")
	}
	typeText(d, "menlo")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if th := d.Frame().Theme; th == nil || th.TerminalFont != "Menlo" || th.MonoFont != fonts.Mono {
		t.Fatalf("terminal font not applied: %+v", th)
	}

	// Size: + from the code size; the code size itself saves nothing.
	nth(t, d, "[ + ]", 0)
	if th := d.Frame().Theme; th == nil || th.Type.Terminal.Size != 14 || th.Type.Code.Size != 13 {
		t.Fatalf("after +: %+v", th)
	}
	typeInto(d, keyTermSize, "16.5pt")
	if s.settings.cfg.Terminal.FontSize != 16.5 || s.settings.termSize.Value != "16.5" {
		t.Fatalf("typed 16.5: %v, shows %q", s.settings.cfg.Terminal.FontSize, s.settings.termSize.Value)
	}
	typeInto(d, keyTermSize, "huge")
	if s.settings.cfg.Terminal.FontSize != 16.5 {
		t.Fatalf("not a size: %v", s.settings.cfg.Terminal.FontSize)
	}
	nth(t, d, "1.2", 0)
	if c, err := loadSettingsForTest(path); err != nil || c.Terminal != (config.Terminal{Font: "Menlo", FontSize: 16.5, LineSpacing: 1.2}) {
		t.Fatalf("saved %+v %v", c.Terminal, err)
	}
	if th := d.Frame().Theme; th == nil || th.Type.Terminal.Line == 0 {
		t.Fatalf("spacing not applied: %+v", th)
	}

	// Back to the defaults: nothing saved, the default design.
	typeInto(d, keyTermSize, "13")
	nth(t, d, "1.0", 0)
	nth(t, d, "Menlo ▾", 0)
	d.Send(key(flatte.KeyEnter)) // the cursor is on Menlo
	nth(t, d, "Menlo ▾", 0)
	d.Send(key(flatte.KeyPageUp))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if c, _ := loadSettingsForTest(path); c.Terminal != (config.Terminal{}) {
		t.Fatalf("defaults saved as %+v", c.Terminal)
	}
	if th := d.Frame().Theme; th != nil {
		t.Fatalf("a theme at the defaults: %+v", th.Type.Terminal)
	}
	// The terminal size follows the code size.
	s.settings.group = "editor"
	d.Settle()
	typeInto(d, keyCodeSize, "15")
	if s.settings.termSize.Value != "15" || s.settings.cfg.Terminal.FontSize != 0 {
		t.Fatalf("terminal size %q (%v), want the code's", s.settings.termSize.Value, s.settings.cfg.Terminal.FontSize)
	}
	s.settings.group = "terminal"
	d.Settle()
	nth(t, d, "[ − ]", 0)
	if s.settings.cfg.Terminal.FontSize != 14 {
		t.Fatalf("− from 15pt code: %v", s.settings.cfg.Terminal.FontSize)
	}
}

// Kept serial: the terminal test host shares one cell palette.
func TestTerminalSpacingFromTheFile(t *testing.T) {
	path := freshSettings(t)
	writeSettings(t, path, `{"terminal":{"lineSpacing":1.25}}`)
	d := terminalSettings(t, settingsAt(path))
	s := d.State()
	// A spacing only the file has selects no option, and still applies.
	if !strings.Contains(frameText(d.Frame()), "Line spacing") || s.settings.cfg.Terminal.Spacing() != 1.25 {
		t.Fatalf("spacing %v", s.settings.cfg.Terminal.Spacing())
	}
	if th := d.Frame().Theme; th == nil || th.Type.Terminal.Line != 24 { // 19 × 1.25, rounded
		t.Fatalf("theme %+v", th)
	}
	d.Send(flatte.MouseEvent{Target: setPrefix + keyTermSpacing + ":9", Button: flatte.MouseLeft, Action: flatte.MousePress})
	if s.settings.cfg.Terminal.LineSpacing != 1.25 {
		t.Fatal("an option out of range changed the spacing")
	}
}

func TestMissingTerminalFontWarns(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	writeSettings(t, path, `{"terminal":{"font":"Hack"}}`)
	reads, fontOption, _ := fakeFonts(t, testFonts)
	d := terminalSettings(t, settingsAt(path), fontOption)
	if reads.Load() < 1 {
		t.Fatal("fonts not read at startup with a terminal font set")
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Hack ▾") || !strings.Contains(frame, "Not installed, using the") {
		t.Fatalf("no warning:\n%s", frame)
	}
	if th := d.Frame().Theme; th != nil {
		t.Fatalf("the missing family reached the window: %+v", th.TerminalFont)
	}
	if c, _ := loadSettingsForTest(path); c.Terminal.Font != "Hack" {
		t.Fatalf("saved %+v", c.Terminal)
	}
}

// openTerminal opens a terminal (no process) and lays the frame out.
func openTerminal(t *testing.T) (*flatest.Driver[State], *terminal) {
	t.Helper()
	d, _ := editing(t, "long.txt")
	// Files as wide in a window's layout as in cells: these tests send both.
	z := &d.State().sizes
	z.treeW, z.other.treeW = treeMinW, treeMinW
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	d.Frame()
	return d, d.State().terms.current()
}

// windowLayout is a window's layout of the terminal body: body points
// wide by tall at (x, y), and cells of code and term points.
func windowLayout(s *State, x, y, w, h float64, code, term layout.CellSize) flatte.LayoutEvent {
	return flatte.LayoutEvent{
		Rects:      maps.Clone(s.rects),
		PointRects: map[string]layout.PointRect{idTermBody: {X: x, Y: y, W: w, H: h}},
		Line:       code.Line,
		Faces:      map[layout.Face]layout.CellSize{layout.FaceCode: code, layout.FaceTerminal: term},
	}
}

func TestTerminalSizesInItsFace(t *testing.T) {
	t.Parallel()
	d, tm := openTerminal(t)
	s := d.State()
	r := s.rects[idTermBody]
	cols, rows := tm.screen.Size()
	if cols != r.W-1 || rows != r.H {
		t.Fatalf("terminal %d×%d in a %v body", cols, rows, r)
	}
	// The body shows the screen in the terminal face.
	if !strings.Contains(frameText(d.Frame()), "Could not start a shell") {
		t.Fatalf("screen not drawn:\n%s", frameText(d.Frame()))
	}
	code := layout.CellSize{Column: 8, Line: 17}
	d.Send(windowLayout(s, 100, 300, 405, 209, code, layout.CellSize{Column: 10, Line: 20}))
	if c, rw := tm.screen.Size(); c != 39 || rw != 10 || s.terms.cols != 39 || s.terms.rows != 10 {
		t.Fatalf("10×20pt cells in 405×209pt: %d×%d (panel %d×%d), want 39×10", c, rw, s.terms.cols, s.terms.rows)
	}
	// A new face (a setting changed): the screen follows.
	d.Send(windowLayout(s, 100, 300, 405, 209, code, layout.CellSize{Column: 5, Line: 10}))
	if c, rw := tm.screen.Size(); c != 80 || rw != 20 {
		t.Fatalf("5×10pt cells: %d×%d, want 80×20", c, rw)
	}
	// A terminal's layout has no faces: cells again.
	d.Send(flatte.LayoutEvent{Rects: maps.Clone(s.rects)})
	if c, rw := tm.screen.Size(); c != r.W-1 || rw != r.H || s.faces != nil {
		t.Fatalf("back in cells: %d×%d", c, rw)
	}
}

func TestTerminalTextUsesItsFace(t *testing.T) {
	t.Parallel()
	d, _ := openTerminal(t)
	var found bool
	var walk func(n layout.Node)
	walk = func(n layout.Node) {
		if tx, ok := n.(layout.Text); ok && strings.Contains(tx.String, "Could not start a shell") {
			found = tx.Face == layout.FaceTerminal && tx.PadLeft == 1 && tx.W.Kind == layout.SizeGrow && tx.H.Kind == layout.SizeGrow
		}
		if p, ok := n.(interface{ GetChildren() []layout.Node }); ok {
			for _, k := range p.GetChildren() {
				walk(k)
			}
		}
	}
	walk(d.Frame().Root)
	if !found {
		t.Fatal("the screen is not a growing Text in the terminal face, padded a cell")
	}
}

func TestTerminalClicksMapToItsFace(t *testing.T) {
	t.Parallel()
	d, tm := openTerminal(t)
	s := d.State()
	code, term := layout.CellSize{Column: 8, Line: 16}, layout.CellSize{Column: 12, Line: 24}
	r := s.rects[idTermBody]
	px, py := float64(r.X)*code.Column, float64(r.Y)*code.Line
	d.Send(windowLayout(s, px, py, 600, 240, code, term))
	// The pointer 3.5 terminal columns in (a column of padding, then
	// 2.5) and 1.5 lines down, in fractional code cells as a window
	// reports it.
	at := func(cols, lines float64) flatte.MouseEvent {
		x, y := px+cols*term.Column, py+lines*term.Line
		return flatte.MouseEvent{
			X: int(x / code.Column), Y: int(y / code.Line), Target: idTermBody, TargetRect: r,
			PreciseX: float64(r.X) + (x-px)/code.Column, PreciseY: float64(r.Y) + (y-py)/code.Line, HasPrecise: true,
			Button: flatte.MouseLeft,
		}
	}
	if x, y := s.termPoint(at(3.5, 1.5)); x != 2 || y != 1 {
		t.Fatalf("cell %d,%d, want 2,1", x, y)
	}
	if x, y := s.termPoint(at(1, 0)); x != 0 || y != 0 {
		t.Fatalf("first cell %d,%d", x, y)
	}
	press := at(3.5, 1.5)
	press.Action = flatte.MousePress
	d.Send(press)
	if want := tm.screen.At(tm.back, 2, 1); tm.anchor != want || !s.termSelecting {
		t.Fatalf("selection from %+v, want %+v", tm.anchor, want)
	}
	drag := at(6.2, 1.9)
	drag.Action = flatte.MouseMotion
	d.Send(drag)
	if want := tm.screen.At(tm.back, 5, 1); tm.sel.From != tm.anchor || tm.sel.To != want {
		t.Fatalf("selection %+v, want to %+v", tm.sel, want)
	}
	// In a terminal, cells are cells.
	d.Send(flatte.LayoutEvent{Rects: maps.Clone(s.rects)})
	if x, y := s.termPoint(flatte.MouseEvent{X: r.X + 4, Y: r.Y + 2}); x != 3 || y != 2 {
		t.Fatalf("terminal cell %d,%d", x, y)
	}
}

func TestTerminalWheelScrollsItsLines(t *testing.T) {
	t.Parallel()
	d, tm := openTerminal(t)
	s := d.State()
	for range 200 {
		tm.feed([]byte("line\r\n"))
	}
	d.Send(windowLayout(s, 0, 0, 400, 200, layout.CellSize{Column: 8, Line: 17}, layout.CellSize{Column: 10, Line: 34}))
	r := s.rects[idTermBody]
	// Four code lines of trackpad are two of the terminal's.
	d.Send(flatte.MouseEvent{X: r.X + 2, Y: r.Y + 1, Target: idTermBody, Button: flatte.MouseWheelUp, Scroll: -4, HasPrecise: true, PreciseX: float64(r.X + 2), PreciseY: float64(r.Y + 1)})
	if tm.back != 2 {
		t.Fatalf("scrolled back %d, want 2", tm.back)
	}
	// A wheel's notch is lines, whatever the face.
	d.Send(flatte.MouseEvent{X: r.X + 2, Y: r.Y + 1, Target: idTermBody, Button: flatte.MouseWheelUp})
	if tm.back != 2+wheelLines {
		t.Fatalf("scrolled back %d, want %d", tm.back, 2+wheelLines)
	}
}
