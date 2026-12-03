package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
)

// fakeProse is a window's prose measure for tests: i, l and a space 4
// points, W 12, anything else 8, bold a point wider, code a code cell (8),
// times the scale.
func fakeProse(runs []layout.Run, scale float64) []float64 {
	xs := []float64{0}
	for _, r := range runs {
		for i := range len(r.Text) {
			w := 8.0
			switch c := r.Text[i]; {
			case r.Style.Role == layout.TextCode:
			case c == 'i' || c == 'l' || c == ' ':
				w = 4
			case c == 'W':
				w = 12
			}
			if r.Style.Bold {
				w++
			}
			if r.Text[i]&0xC0 == 0x80 { // inside a character: at its start
				w = 0
			}
			xs = append(xs, xs[len(xs)-1]+w*scale)
		}
	}
	return xs
}

// proseWindow opens path of files live in a window whose code cells are
// 8×16 points and whose prose fakeProse measures.
func proseWindow(t *testing.T, files map[string]string, path string) *State {
	t.Helper()
	s := openMarkdown(t, files, path).State()
	s.line = 16
	s.faces = map[layout.Face]layout.CellSize{layout.FaceCode: {Column: 8, Line: 16}}
	s.setMeasure(fakeProse)
	return s
}

// A click on a prose row goes to the column boundary nearest the pointer,
// at the measured points: past the narrow i's, not at a cell's count.
func TestProseClickPutsTheCaretAtTheNearestByte(t *testing.T) {
	t.Parallel()
	s := proseWindow(t, map[string]string{"a.md": "iiii WWWW\n\nnext\n"}, "a.md")
	v := s.paneView(s.pane)
	if !v.prose() || !v.proseLine(0) || !v.softWrap() {
		t.Fatalf("prose %v, line %v, wraps %v", v.prose(), v.proseLine(0), v.softWrap())
	}
	body := s.editorBody
	g := float64(s.gutterCols(s.currentFile().doc.Lines()))
	click := func(points float64) buffer.Pos {
		px, py := float64(body.X)+g+points/8, float64(body.Y)+0.5
		x, y := s.codeCell(flatte.MouseEvent{X: int(px), Y: int(py), PreciseX: px, PreciseY: py, HasPrecise: true, Target: idEditorBody, TargetRect: body}, body)
		return s.posAt(x, y)
	}
	// "iiii " is 20 points; each W 12 more.
	for _, c := range []struct {
		points float64
		col    int
	}{{1, 0}, {3, 1}, {17, 4}, {19, 5}, {25, 5}, {27, 6}, {33, 6}, {45, 7}, {51, 8}, {200, 9}} {
		if p := click(c.points); p != (buffer.Pos{Line: 0, Col: c.col}) {
			t.Errorf("click %v points in → %v, want 0:%d", c.points, p, c.col)
		}
	}
	// A double click selects the word under the pointer: the W's.
	px, py := float64(body.X)+g+40.0/8, float64(body.Y)+0.5
	x, y := s.codeCell(flatte.MouseEvent{X: int(px), Y: int(py), PreciseX: px, PreciseY: py, HasPrecise: true, Target: idEditorBody, TargetRect: body}, body)
	s.clickCode(x, y, 2, 0, flatte.Effects[State]{})
	if from, to, ok := s.currentFile().doc.Selection(); !ok || from != (buffer.Pos{Col: 5}) || to != (buffer.Pos{Col: 9}) {
		t.Fatalf("double click selected %v–%v", from, to)
	}
}

// Up and down keep the caret's x in points: from the sixth i (24 points
// in) down to the W's boundary at 24, and back to the sixth i.
func TestProseVerticalKeepsPoints(t *testing.T) {
	t.Parallel()
	s := proseWindow(t, map[string]string{"a.md": "iiiiiiii\nWWW\n"}, "a.md")
	doc := s.currentFile().doc
	doc.SetCursor(buffer.Pos{Line: 0, Col: 6}, false)
	s.vertical(1, false)
	if c := doc.Cursor(); c != (buffer.Pos{Line: 1, Col: 2}) {
		t.Fatalf("down from 0:6 → %v, want 1:2 (24 points in)", c)
	}
	s.vertical(-1, false)
	if c := doc.Cursor(); c != (buffer.Pos{Line: 0, Col: 6}) {
		t.Fatalf("back up → %v, want 0:6", c)
	}
}

// A long prose line wraps by points at the view's width: twice as many
// 4-point i's to a row as 8-point cells, and its row's columns are placed
// at their points; the caret on a wrapped row sits at its column.
func TestProseWrapsByPoints(t *testing.T) {
	t.Parallel()
	s := proseWindow(t, map[string]string{"a.md": strings.Repeat("iiiiiiiii ", 60) + "\n"}, "a.md")
	v := s.paneView(s.pane)
	cols := v.wrapCols()
	rows, _ := v.lineRows(0)
	if len(rows) < 2 {
		t.Fatalf("rows %v at %d columns", rows, cols)
	}
	// A row holds as many 4-point bytes as fit 8-point cells twice over,
	// breaking after a space.
	if got := rows[1].Start; got > 2*cols || got < 2*cols-10 || got%10 != 0 {
		t.Fatalf("first row ends at byte %d, want near %d by points", got, 2*cols)
	}
	_, _, prose := v.codeLines(darkPalette(), false)
	if len(prose) < 2 || len(prose[1].X) < rows[1].Start || prose[1].X[1] != 4 {
		t.Fatalf("second row placed %v", prose)
	}
	doc := s.currentFile().doc
	doc.SetCursor(buffer.Pos{Line: 0, Col: rows[1].Start + 3}, false)
	if x, y, ok := v.cellOf(doc.Cursor()); !ok || y != 1 || x != s.gutterCols(1)+3 {
		t.Fatalf("caret cell %d,%d %v, want column 3 of row 1", x, y, ok)
	}
	if px, _, _, ok := v.positionPoint(doc.Cursor(), true); !ok || px != float64(s.gutterCols(1))+12.0/8 {
		t.Fatalf("caret point %v, want 12 points past the gutter", px)
	}
	// End goes to the row's end, Home back to its start.
	s.end(false)
	if c := doc.Cursor(); c.Col != rows[2].Start {
		t.Fatalf("End → %v, want the row's end, %d", c, rows[2].Start)
	}
	doc.SetCursor(buffer.Pos{Line: 0, Col: rows[1].Start + 3}, false)
	s.home(false)
	if c := doc.Cursor(); c.Col != rows[1].Start {
		t.Fatalf("Home → %v, want %d", c, rows[1].Start)
	}
}

// Inline code is in the code font: its columns are Code, at code cells;
// bold text is measured bold; a fence's lines stay cells.
func TestProseRowPlacesCodeAndBold(t *testing.T) {
	t.Parallel()
	s := proseWindow(t, map[string]string{"a.md": "x\n\nab `cd` **W**\n\n```\ncode\n```\n"}, "a.md")
	v := s.paneView(s.pane)
	pl, ok := v.proseRow(vrow{line: 2}, v.display(2))
	if !ok {
		t.Fatal("paragraph not prose")
	}
	// "ab cd W": a b (8 8), space 4, c d in code (8 8), space 4, W bold 13.
	want := []float64{0, 8, 16, 20, 28, 36, 40, 53}
	if len(pl.X) != len(want) {
		t.Fatalf("X %v, want %v", pl.X, want)
	}
	for k := range want {
		if pl.X[k] != want[k] {
			t.Fatalf("X %v, want %v", pl.X, want)
		}
	}
	if len(pl.Code) != 1 || pl.Code[0] != [2]int{3, 5} {
		t.Fatalf("code columns %v, want [3 5)", pl.Code)
	}
	if v.proseLine(5) {
		t.Error("a fence's line is prose")
	}
}

// The Markdown font setting: Code Font sets live Markdown in cells (no
// prose, no forced wrap); UI Font, the default, back. A Go file is never
// prose, nor a terminal's live tab.
func TestMarkdownFontSetting(t *testing.T) {
	t.Parallel()
	s := proseWindow(t, map[string]string{"a.md": "Some text\n", "b.go": "package b\n"}, "a.md")
	v := s.paneView(s.pane)
	if _, _, prose := v.codeLines(darkPalette(), false); len(prose) == 0 || !v.softWrap() {
		t.Fatal("UI font: no prose rows")
	}
	if !s.moreSettingClick(keyMarkdownFont, "1", flatte.Effects[State]{}) || s.settings.cfg.Editor.MarkdownFont != config.MarkdownFontCode {
		t.Fatalf("setting %q", s.settings.cfg.Editor.MarkdownFont)
	}
	if _, _, prose := v.codeLines(darkPalette(), false); prose != nil || v.prose() || v.softWrap() {
		t.Fatal("Code font: still prose")
	}
	s.moreSettingClick(keyMarkdownFont, "0", flatte.Effects[State]{})
	if !v.prose() {
		t.Fatal("UI font again: not prose")
	}
	s.line = 0 // a terminal
	if v.prose() {
		t.Fatal("a terminal's tab is prose")
	}
	s.line = 16
	s.setMeasure(nil) // a host that does not measure
	if v.prose() {
		t.Fatal("prose without a measure")
	}
}

// A file that is not Markdown is never set in prose.
func TestProseOnlyForMarkdown(t *testing.T) {
	t.Parallel()
	s := openMarkdown(t, map[string]string{"b.go": "package b\n"}, "b.go").State()
	s.line = 16
	s.faces = map[layout.Face]layout.CellSize{layout.FaceCode: {Column: 8, Line: 16}}
	s.setMeasure(fakeProse)
	if v := s.paneView(s.pane); v.prose() || v.proseLine(0) {
		t.Fatal("a Go file in prose")
	}
}
