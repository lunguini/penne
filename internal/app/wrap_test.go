package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

// wrapLong is a line that wraps three times in an 80-column frame (47
// columns of text): "\tfmt.Println(\"one … six " | "seven … twelve " |
// "thirteen\")".
const wrapLong = "\tfmt.Println(\"one two three four five six seven eight nine ten eleven twelve thirteen\")"

// wrapping opens text in an 80×12 frame with soft wrap on.
func wrapping(t *testing.T, text string) *flatest.Driver[State] {
	t.Helper()
	freshSettings(t) // the golden keeps the fixture workspace's second temp name
	d := openText(t, text)
	d.Resize(80, 12)
	d.Send(flatte.MenuEvent{ID: mSoftWrap})
	d.Settle()
	if !d.State().softWrap() {
		t.Fatal("soft wrap is off")
	}
	return d
}

func pos(line, col int) buffer.Pos { return buffer.Pos{Line: line, Col: col} }

// Kept serial: other terminal hosts install the shared cell palette.
func TestSoftWrapDrawsRows(t *testing.T) {
	d := wrapping(t, "func main() {\n"+wrapLong+"\n}\n")
	flatest.AssertGoldenFrame(t, "testdata/wrap.golden", d.Frame())
	s := d.State()
	if _, _, _, ok := s.extent(); ok {
		t.Error("a sideways extent while wrapping")
	}
	d.Send(flatte.MenuEvent{ID: mSoftWrap})
	if s.softWrap() || strings.Contains(frameText(d.Frame()), "seven eight") {
		t.Fatalf("off, the line is cut, not wrapped:\n%s", frameText(d.Frame()))
	}
}

func TestSoftWrapToggleWhileTerminalTabIsShown(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	withTerminal(t, d)

	d.Send(flatte.MenuEvent{ID: mSoftWrap})
	d.Settle()
	if !d.State().settings.cfg.Editor.SoftWrap || !d.State().softWrap() {
		t.Fatal("soft wrap did not turn on while the terminal tab was shown")
	}
	d.Send(flatte.MenuEvent{ID: mSoftWrap})
	d.Settle()
	if d.State().settings.cfg.Editor.SoftWrap || d.State().softWrap() {
		t.Fatal("soft wrap did not turn off while the terminal tab was shown")
	}
}

func TestSoftWrapMovesByRows(t *testing.T) {
	t.Parallel()
	d := wrapping(t, "func main() {\n"+wrapLong+"\n}\n")
	s := d.State()
	f := s.currentFile()
	seven, thirteen := strings.Index(wrapLong, "seven"), strings.Index(wrapLong, "thirteen")
	f.doc.SetCursor(pos(1, 1), false) // before fmt, 4 cells in
	for _, step := range []struct {
		k    flatte.Key
		want buffer.Pos
	}{
		{flatte.KeyDown, pos(1, seven)},    // the next row, as far in
		{flatte.KeyDown, pos(1, thirteen)}, // and the next
		{flatte.KeyDown, pos(2, 1)},        // the next line: "}" is shorter
		{flatte.KeyUp, pos(1, thirteen)},   // the column kept
		{flatte.KeyUp, pos(1, seven)},
		{flatte.KeyUp, pos(1, 1)},
		{flatte.KeyUp, pos(0, 4)},
		{flatte.KeyUp, pos(0, 0)}, // past the first row: the start
	} {
		d.Send(key(step.k))
		if got := f.doc.Cursor(); got != step.want {
			t.Fatalf("%v: %v, want %v", step.k, got, step.want)
		}
	}
	// Home and End go to the row's start and end first, then the line's.
	f.doc.SetCursor(pos(1, seven+2), false)
	for _, step := range []struct {
		k    flatte.Key
		want int
	}{
		{flatte.KeyEnd, thirteen}, // after the row's last character, at next row start
		{flatte.KeyEnd, len(wrapLong)},
		{flatte.KeyHome, thirteen},
		{flatte.KeyHome, 1}, // the line's first non-blank
		{flatte.KeyHome, 0},
	} {
		d.Send(key(step.k))
		if got := f.doc.Cursor(); got != pos(1, step.want) {
			t.Fatalf("%v: %v, want col %d", step.k, got, step.want)
		}
	}
	// ⌘→ (End) with Shift selects to the row's end.
	f.doc.SetCursor(pos(1, seven), false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnd, Mod: flatte.ModShift})
	if from, to, ok := f.doc.Selection(); !ok || from != pos(1, seven) || to != pos(1, thirteen) {
		t.Fatalf("selection %v %v %v", from, to, ok)
	}
}

func TestSoftWrapClicksLandOnRows(t *testing.T) {
	t.Parallel()
	d := wrapping(t, "func main() {\n"+wrapLong+"\n}\n")
	s := d.State()
	f := s.currentFile()
	g := gutterWidth(f.doc.Lines())
	seven := strings.Index(wrapLong, "seven")
	at := func(x, y int) buffer.Pos {
		d.Send(click(s.editorBody.X+g+x, s.editorBody.Y+y))
		d.Send(flatte.MouseEvent{X: s.editorBody.X + g + x, Y: s.editorBody.Y + y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
		return f.doc.Cursor()
	}
	if got := at(4+3, 2); got != pos(1, seven+3) {
		t.Errorf("into a continuation row: %v, want col %d", got, seven+3)
	}
	if x, y, ok := s.caretCell(); !ok || x != g+7 || y != 2 {
		t.Errorf("caret at %d,%d %v", x, y, ok)
	}
	if got := at(1, 2); got != pos(1, seven) {
		t.Errorf("in the row's indent: %v", got)
	}
	if got := at(46, 1); got != pos(1, seven-1) {
		t.Errorf("right of a row: %v", got)
	}
	if got := at(40, 3); got != pos(1, len(wrapLong)) {
		t.Errorf("right of the last row: %v", got)
	}
	if got := at(0, 4); got != pos(2, 0) {
		t.Errorf("the next line: %v", got)
	}
	if got := at(2, 7); got != pos(2, 1) {
		t.Errorf("below the text: %v", got)
	}
	// A drag from one row to another selects across the break.
	d.Send(click(s.editorBody.X+g+4+1, s.editorBody.Y+1))
	d.Send(flatte.MouseEvent{X: s.editorBody.X + g + 4 + 2, Y: s.editorBody.Y + 2, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if from, to, ok := f.doc.Selection(); !ok || from != pos(1, 2) || to != pos(1, seven+2) {
		t.Errorf("drag: %v %v %v", from, to, ok)
	}
}

// longLines is n lines that each wrap into three rows at wrapping's width.
func longLines(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(strings.Repeat("word"+string(rune('a'+i%26))+" ", 20))
		b.WriteString("\n")
	}
	return b.String()
}

func TestSoftWrapScrollsByRows(t *testing.T) {
	t.Parallel()
	d := wrapping(t, longLines(30))
	s := d.State()
	f := s.currentFile()
	rows, _ := s.lineRows(0)
	if len(rows) != 3 {
		t.Fatalf("a line is %d rows", len(rows))
	}
	d.Send(flatte.MouseEvent{X: s.editorBody.X + 5, Y: s.editorBody.Y + 1, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	if top := s.top(); top != (vrow{wheelLines / 3, wheelLines % 3}) {
		t.Fatalf("a notch: top %v", top)
	}
	// A trackpad moves by fractions of a row.
	s.line = 16
	d.Send(trackpad(s, idEditorBody, 1.5))
	if top := s.top(); top != (vrow{(wheelLines + 1) / 3, (wheelLines + 1) % 3}) || !near(f.frac, 0.5) {
		t.Fatalf("1.5 rows: top %v frac %v", top, f.frac)
	}
	d.Send(trackpad(s, idEditorBody, -100))
	if f.scroll != 0 || f.col != 0 || f.frac != 0 {
		t.Fatalf("back to the top: %d %d %v", f.scroll, f.col, f.frac)
	}
	// The end stops with the last row at the bottom.
	d.Send(trackpad(s, idEditorBody, 1e6))
	if n := s.rowsBetween(s.top(), s.lastRow(), 100); n != s.editorRows-1 || f.frac != 0 {
		t.Fatalf("at the end: last row %d rows down, frac %v", n, f.frac)
	}
	s.line = 0
	// Page Down moves the cursor and the view a page of rows.
	f.doc.SetCursor(pos(0, 0), false)
	f.scroll, f.col = 0, 0
	d.Send(key(flatte.KeyPageDown))
	page := s.editorRows - 1
	if c := f.doc.Cursor(); c != pos(page/3, rows[page%3].Start) {
		t.Fatalf("page down: cursor %v", c)
	}
	if top := s.top(); top != (vrow{page / 3, page % 3}) {
		t.Fatalf("page down: top %v", top)
	}
	d.Send(key(flatte.KeyPageUp))
	if f.doc.Cursor() != pos(0, 0) || s.top() != (vrow{}) {
		t.Fatalf("page up: %v top %v", f.doc.Cursor(), s.top())
	}
	// Moving down past the bottom row scrolls one row.
	for range s.editorRows {
		d.Send(key(flatte.KeyDown))
	}
	if _, y, ok := s.caretCell(); !ok || y != s.editorRows-1 || s.top() != (vrow{0, 1}) {
		t.Fatalf("caret row %d %v, top %v", y, ok, s.top())
	}
}

func TestSoftWrapToggleKeepsTheCursor(t *testing.T) {
	t.Parallel()
	d := openText(t, longLines(40))
	d.Resize(80, 12)
	s := d.State()
	f := s.currentFile()
	at := pos(6, 70)
	f.doc.SetCursor(at, false)
	s.ensureVisible()
	d.Send(key(flatte.KeyEscape))
	for range 2 {
		d.Send(flatte.MenuEvent{ID: mSoftWrap})
		if f.doc.Cursor() != at {
			t.Fatalf("wrap %v: cursor %v", s.softWrap(), f.doc.Cursor())
		}
		if _, _, ok := s.caretCell(); !ok {
			t.Fatalf("wrap %v: the caret is out of view (top %d:%d, left %d)", s.softWrap(), f.scroll, f.col, f.left)
		}
	}
	if s.softWrap() || f.col != 0 {
		t.Fatalf("off: %v %d", s.softWrap(), f.col)
	}
}

func TestSoftWrapFollowsTheWidth(t *testing.T) {
	t.Parallel()
	d := wrapping(t, longLines(30))
	s := d.State()
	f := s.currentFile()
	s.setTop(vrow{5, 2})
	third := f.col
	d.Resize(160, 12) // wider: fewer rows
	rows, _ := s.lineRows(5)
	if len(rows) != 2 {
		t.Fatalf("at 160 columns a line is %d rows", len(rows))
	}
	if top := s.top(); top.line != 5 || rows[top.sub].Start > third || f.col != rows[top.sub].Start {
		t.Fatalf("top %v at byte %d, was %d", top, f.col, third)
	}
	if !strings.Contains(frameText(d.Frame()), "wordf") {
		t.Fatalf("the place is gone:\n%s", frameText(d.Frame()))
	}
}

func TestSoftWrapSetting(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d := openText(t, longLines(3), settingsAt(path))
	s := d.State()
	item := func() flatte.MenuItem {
		for _, m := range Menus(s) {
			for _, it := range m.Items {
				if m.Title == "View" && it.ID == mSoftWrap {
					return it
				}
			}
		}
		t.Fatal("no Soft Wrap in View")
		return flatte.MenuItem{}
	}
	if item().Checked || s.settings.cfg.Editor.SoftWrap {
		t.Fatal("on by default")
	}
	// A terminal's ⌥Z is the editor's key, never a menu shortcut a shell
	// would lose; a window's menu has it.
	if _, ok := flatte.MenuShortcut(Menus(s), altZ); ok {
		t.Fatal("⌥Z is a terminal's menu shortcut")
	}
	s.line = 16
	if it, ok := flatte.MenuShortcut(Menus(s), altZ); !ok || it.ID != mSoftWrap {
		t.Fatalf("a window's ⌥Z is %+v %v", it, ok)
	}
	s.line = 0
	d.Send(altZ)
	d.Settle()
	if !item().Checked || !s.softWrap() || s.currentFile().doc.Text().String() != longLines(3)[:len(longLines(3))-1] {
		t.Fatalf("⌥Z did not turn it on, or typed: %q", s.currentFile().doc.Line(0))
	}
	c, err := loadSettingsForTest(path)
	if err != nil || !c.Editor.SoftWrap {
		t.Fatalf("not saved: %+v %v", c.Editor, err)
	}
	// The Settings page shows and turns it off.
	d.Send(cmdKey(','))
	s.settings.group = "editor"
	d.Resize(120, 72)
	nth(t, d, "[ ●]", 0) // the one switch on
	d.Settle()
	if s.settings.cfg.Editor.SoftWrap {
		t.Fatal("the page did not turn it off")
	}
	if c, err = loadSettingsForTest(path); err != nil || c.Editor.SoftWrap {
		t.Fatalf("not saved: %+v %v", c.Editor, err)
	}
	// Settings read at startup turn it on, and every view follows.
	c.Editor.SoftWrap = true
	s.applySettings(c)
	if !s.settings.cfg.Editor.SoftWrap {
		t.Fatal("not applied")
	}
}

func TestSoftWrapJumpCentresByRows(t *testing.T) {
	t.Parallel()
	d := wrapping(t, longLines(40))
	s := d.State()
	f := s.currentFile()
	s.jumps = map[string]place{f.path: {path: f.path, line: 30, col: 3}}
	s.jump(f.openFile)
	if f.doc.Cursor() != pos(29, 2) {
		t.Fatalf("cursor %v", f.doc.Cursor())
	}
	if _, y, ok := s.caretCell(); !ok || y != max(s.editorRows, 1)/2 {
		t.Fatalf("caret row %d %v of %d", y, ok, s.editorRows)
	}
}

func TestSoftWrapInactivePaneScrolls(t *testing.T) {
	t.Parallel()
	d := wrapping(t, longLines(30))
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSplit})
	d.Frame()
	if !s.split() || s.pane != 1 {
		t.Fatalf("split: %d panes, active %d", len(s.panes), s.pane)
	}
	s.scrollView(0, 4)
	v := s.panes[0]
	c := s.paneView(0)
	if want, _ := c.step(vrow{}, 4); c.top() != want || v.col == 0 || v.frac != 0 {
		t.Fatalf("pane 0 top %v (col %d), want %v", c.top(), v.col, want)
	}
	if !strings.Contains(frameText(d.Frame()), "wordb") {
		t.Fatalf("pane 0 does not show its place:\n%s", frameText(d.Frame()))
	}
}

func TestRenderRangeClipsToItsRow(t *testing.T) {
	t.Parallel()
	sel := lipgloss.NewStyle().Background(lipgloss.Color("#123456"))
	match := lipgloss.NewStyle().Background(lipgloss.Color("#654321"))
	st := codeStyle{selection: sel, match: match, caret: lipgloss.NewStyle().Reverse(true)}
	line := "aaaa bbbb cccc"
	ls := lineSel{ranges: [][2]int{{2, 7}}, marks: [][2]int{{10, 12}}, carets: []int{1, 5, 14}, eol: true}
	first := renderRange(line, 0, 5, 0, nil, ls, st)
	if flatest.CleanFrame(first) != "aaaa " {
		t.Fatalf("first row %q", flatest.CleanFrame(first))
	}
	if !strings.Contains(first, sel.Render("aa ")) {
		t.Errorf("the selection on the first row: %q", first)
	}
	second := renderRange(line, 5, 10, 5, nil, ls, st)
	if flatest.CleanFrame(second) != "bbbb " || !strings.Contains(second, st.caret.Render("b")) || !strings.Contains(second, sel.Render("b")) {
		t.Errorf("second row %q", second) // the caret at 5 and the selection to 7
	}
	third := renderRange(line, 10, 14, 10, nil, ls, st)
	if flatest.CleanFrame(third) != "cccc " || !strings.Contains(third, match.Render("cc")) || !strings.Contains(third, st.caret.Render(" ")) {
		t.Errorf("last row %q: the match, and the caret after the line", third)
	}
}

func TestRenderRangeKeepsColorsAcrossABreak(t *testing.T) {
	t.Parallel()
	kw := lipgloss.NewStyle().Bold(true)
	st := codeStyle{kinds: map[syntax.Kind]lipgloss.Style{syntax.KindKeyword: kw}}
	line := "\tx := function"
	spans := []syntax.Span{{Start: 6, End: 14, Kind: syntax.KindKeyword}, {Start: 2, End: 3, Kind: syntax.KindString}} // the second is out of order: ignored
	first, second := renderRange(line, 0, 10, 0, spans, lineSel{}, st), renderRange(line, 10, 14, 13, spans, lineSel{}, st)
	if flatest.CleanFrame(first) != "    x := func" || !strings.Contains(first, kw.Render("func")) {
		t.Errorf("first row %q", first)
	}
	if flatest.CleanFrame(second) != "tion" || !strings.Contains(second, kw.Render("tion")) {
		t.Errorf("second row %q", second)
	}
}

// BenchmarkSoftWrapKeystroke is a keystroke's loop step (Handle, View,
// the frame) in the middle of a 10k-line file of long lines, wrapped and
// not.
func BenchmarkSoftWrapKeystroke(b *testing.B) {
	root := b.TempDir()
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(longLines(10_000)), 0o644); err != nil {
		b.Fatal(err)
	}
	for _, wrap := range []bool{false, true} {
		b.Run(map[bool]string{false: "off", true: "on"}[wrap], func(b *testing.B) {
			d := flatest.StartWith(App(testState(b, root)), flatest.Options{Width: 160, Height: 50})
			b.Cleanup(d.Close)
			d.Settle()
			s := d.State()
			s.settings.cfg.Editor.SoftWrap = wrap
			d.Send(cmdKey('p'))
			typeText(d, "big.txt")
			d.Send(key(flatte.KeyEnter))
			d.Settle()
			if !s.currentFile().ready() || s.softWrap() != wrap {
				b.Fatalf("not open, or wrapping %v: %v", !wrap, s.currentFile().ready())
			}
			s.currentFile().doc.SetCursor(pos(5000, 10), false)
			s.ensureVisible()
			keys := keystrokes()
			b.ResetTimer()
			for i := 0; b.Loop(); i++ {
				d.Send(keys[i%len(keys)])
			}
		})
	}
}
