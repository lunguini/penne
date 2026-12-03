package editor

import (
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// rowsOf is line's rows as text.
func rowsOf(line string, rows []Row) []string {
	var out []string
	for k, r := range rows {
		end := len(line)
		if k+1 < len(rows) {
			end = rows[k+1].Start
		}
		out = append(out, line[r.Start:end])
	}
	return out
}

func TestWrapBreaksAfterSpacesAndPunctuation(t *testing.T) {
	for _, c := range []struct {
		line  string
		width int
		want  []string
	}{
		{"short", 10, []string{"short"}},
		{"", 10, []string{""}},
		{"one two three", 10, []string{"one two ", "three"}},
		{"one two three", 0, []string{"one two three"}}, // no width: no wrapping
		{"call(a,b,c)", 7, []string{"call(a,", "b,c)"}},
		{"snake_case_name x", 12, []string{"snake_case_n", "ame x"}}, // '_' is part of a name
		{"abcdefghijkl", 5, []string{"abcde", "fghij", "kl"}},        // a word that does not fit is broken
		{"abcd  efgh", 5, []string{"abcd  ", "efgh"}},                // a space that does not fit hangs at the row's end
		{"abcd", 4, []string{"abcd"}},
		{"ab cd", 5, []string{"ab cd"}},
		{"世界世界", 5, []string{"世界", "世界"}}, // wide characters are not split
		{"世", 1, []string{"世"}},           // one grapheme wider than the row stays
	} {
		rows, _ := DefaultTabs.Wrap(c.line, c.width)
		if got := rowsOf(c.line, rows); strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("Wrap(%q, %d) = %q, want %q", c.line, c.width, got, c.want)
		}
		for k, r := range rows {
			if r.Col != DefaultTabs.DisplayCol(c.line, r.Start) {
				t.Errorf("Wrap(%q, %d) row %d: col %d, want %d", c.line, c.width, k, r.Col, DefaultTabs.DisplayCol(c.line, r.Start))
			}
		}
	}
}

func TestWrapKeepsIndentWithinTheMinimum(t *testing.T) {
	line := "    alpha beta gamma delta epsilon zeta eta theta"
	rows, indent := DefaultTabs.Wrap(line, 30)
	if indent != 4 {
		t.Fatalf("indent %d", indent)
	}
	got := rowsOf(line, rows)
	if strings.Join(got, "|") != "    alpha beta gamma delta |epsilon zeta eta theta" {
		t.Fatalf("rows %q", got)
	}
	for k, r := range got {
		w := DefaultTabs.DisplayCol(r, len(r))
		if k > 0 {
			w += indent
		}
		if w > 30 {
			t.Errorf("row %d is %d cells", k, w)
		}
	}
	// A deep indent gives way so MinWrapCols stay.
	deep := strings.Repeat("\t", 6) + strings.Repeat("word ", 20)
	_, indent = DefaultTabs.Wrap(deep, 30)
	if indent != 30-MinWrapCols {
		t.Errorf("deep indent %d", indent)
	}
	if _, indent = DefaultTabs.Wrap(deep, 15); indent != 0 {
		t.Errorf("narrow indent %d", indent)
	}
}

func TestWrapRowsFitAndCoverTheLine(t *testing.T) {
	lines := []string{
		strings.Repeat("ab cd, ef(gh) ", 40),
		"\t\tx := map[string]int{\"a\": 1, \"b\": 2}" + strings.Repeat(" // comment", 30),
		strings.Repeat("é世🙂x", 50),
		strings.Repeat("\tz", 40),
	}
	for _, line := range lines {
		for width := 1; width < 70; width++ {
			rows, indent := DefaultTabs.Wrap(line, width)
			if rows[0].Start != 0 {
				t.Fatalf("first row at %d", rows[0].Start)
			}
			for k := range rows {
				end := len(line)
				if k+1 < len(rows) {
					end = rows[k+1].Start
					if end <= rows[k].Start {
						t.Fatalf("width %d: row %d is empty", width, k)
					}
				}
				// Spaces may hang past the edge: they are not drawn.
				w := DefaultTabs.DisplayCol(line, len(strings.TrimRight(line[:end], " \t"))) - rows[k].Col
				avail := width
				if k > 0 {
					avail -= indent
				}
				single := len(graphemeAt(line, rows[k].Start)) == end-rows[k].Start
				if w > avail && !single {
					t.Fatalf("width %d: row %d (%q) is %d cells of %d", width, k, line[rows[k].Start:end], w, avail)
				}
			}
		}
	}
}

func TestRowLookups(t *testing.T) {
	line := "one two three"
	rows, _ := DefaultTabs.Wrap(line, 10) // "one two " | "three"
	for col, want := range map[int]int{0: 0, 7: 0, 8: 1, 13: 1} {
		if got := RowOf(rows, col); got != want {
			t.Errorf("RowOf(%d) = %d, want %d", col, got, want)
		}
	}
	if got := RowEnd(line, rows, 0); got != 7 {
		t.Errorf("RowEnd(0) = %d: the row's last character", got)
	}
	if got := RowEnd(line, rows, 1); got != len(line) {
		t.Errorf("RowEnd(1) = %d", got)
	}
	for _, c := range []struct{ k, dc, want int }{
		{0, 0, 0}, {0, 2, 2}, {0, 50, 7}, {1, 0, 8}, {1, 3, 11}, {1, 50, 13}, {1, -1, 8},
	} {
		if got := DefaultTabs.ColInRow(line, rows, c.k, c.dc); got != c.want {
			t.Errorf("DefaultTabs.ColInRow(%d, %d) = %d, want %d", c.k, c.dc, got, c.want)
		}
	}
	tabs := "a\tb\tc"
	trows := []Row{{0, 0}, {2, 4}} // "a\t" | "b\tc"
	if got := DefaultTabs.ColInRow(tabs, trows, 1, 2); got != 3 {
		t.Errorf("into a tab: %d", got) // b is 1 cell, the tab spans to 8: column 2 does not pass it
	}
}

func BenchmarkWrap(b *testing.B) {
	line := strings.Repeat("func (s *State) codeLines(p *theme.Palette, withCarets bool) string { ", 20)
	b.SetBytes(int64(len(line)))
	for b.Loop() {
		DefaultTabs.Wrap(line, 80)
	}
}

func TestVerticalByKeepsTheViewsGoal(t *testing.T) {
	// A view of two cells a row: "abcd" is rows "ab" and "cd".
	d := doc("abcd\nx")
	d.SetCursor(at(0, 1), false)
	x := func(p buffer.Pos) int { return p.Col % 2 }
	to := func(p buffer.Pos, n, x int) buffer.Pos {
		row := p.Col/2 + n
		if p.Line == 1 {
			row = 2 + n
		}
		switch {
		case row < 0:
			return buffer.Pos{}
		case row >= 2:
			return at(1, min(x, 1))
		}
		return at(0, row*2+x)
	}
	d.VerticalBy(1, false, x, to)
	if d.Cursor() != at(0, 3) {
		t.Fatalf("down a row: %v", d.Cursor())
	}
	d.VerticalBy(1, true, x, to)
	if d.Cursor() != at(1, 1) || d.Anchor() != at(0, 3) {
		t.Fatalf("down onto the short line: %v from %v", d.Cursor(), d.Anchor())
	}
	d.VerticalBy(-2, false, x, to) // the goal column is kept
	if d.Cursor() != at(0, 1) {
		t.Fatalf("back up: %v", d.Cursor())
	}
	d.VerticalBy(-5, false, x, to)
	if d.Cursor() != at(0, 0) {
		t.Fatalf("past the start: %v", d.Cursor())
	}
}

func TestMoveMovesEveryCursor(t *testing.T) {
	d := doc("ab\ncd")
	d.SetCursor(at(0, 1), false)
	d.AddCursor(at(1, 1))
	d.Move(true, func(p buffer.Pos) buffer.Pos { return at(p.Line, 2) })
	sels, _ := d.Sels()
	if len(sels) != 2 || sels[0].Cursor != at(0, 2) || sels[0].Anchor != at(0, 1) || sels[1].Cursor != at(1, 2) {
		t.Fatalf("sels %+v", sels)
	}
	d.Move(false, func(p buffer.Pos) buffer.Pos { return at(p.Line, 99) }) // clamped
	if sels, _ = d.Sels(); sels[1].Cursor != at(1, 2) || !sels[1].Empty() {
		t.Fatalf("collapsed %+v", sels)
	}
}

func TestASpaceAtTheEdgeHangsThere(t *testing.T) {
	line := "abcd efgh ijkl"
	rows, _ := DefaultTabs.Wrap(line, 9)
	for _, r := range rows[1:] {
		if line[r.Start] == ' ' {
			t.Fatalf("a row starts with a space: %+v", rows)
		}
	}
	if len(rows) != 2 || line[rows[1].Start:] != "ijkl" {
		t.Fatalf("rows = %+v", rows)
	}
}

// WrapX breaks as Wrap does, by measured x: narrow letters fit more to a
// row; a row's Col is its start's display column.
func TestWrapXBreaksByMeasuredAdvances(t *testing.T) {
	var tabs Tabs
	line := "iiii iiii WWWW"
	xs := make([]float64, len(line)+1)
	for i := range len(line) { // i and space: 1 wide; W: 3
		w := 1.0
		if line[i] == 'W' {
			w = 3
		}
		xs[i+1] = xs[i] + w
	}
	rows := tabs.WrapX(line, 13, 0, xs)
	if len(rows) != 2 || rows[1] != (Row{Start: 10, Col: 10}) {
		t.Fatalf("rows %v, want a break before WWWW", rows)
	}
	// Narrow letters: the whole line fits 14 units, though WWWW alone is 12.
	if rows := tabs.WrapX("iiWWWW", 14, 0, []float64{0, 1, 2, 5, 8, 11, 14}); len(rows) != 1 {
		t.Fatalf("a fitting line broke: %v", rows)
	}
	// A word wider than a row breaks where the row is full; the indent
	// narrows the rows after the first.
	if rows := tabs.WrapX("WWWWWW", 7, 1, []float64{0, 3, 6, 9, 12, 15, 18}); len(rows) != 3 || rows[1].Start != 2 || rows[2].Start != 4 {
		t.Fatalf("broken word rows %v", rows)
	}
	if rows := tabs.WrapX("ab", 0, 0, []float64{0, 1, 2}); len(rows) != 1 {
		t.Fatalf("no width: %v", rows)
	}
	if rows := tabs.WrapX("ab", 5, 0, []float64{0, 1}); len(rows) != 1 {
		t.Fatalf("mismatched offsets: %v", rows)
	}
}
