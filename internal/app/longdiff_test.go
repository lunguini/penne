package app

import (
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/merge"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/vcs"
)

// A diff, a merge view and a change's popover of a file with a very long
// line draw the part in view, as the editor does (longline_test.go): a
// frame costs what it shows, and what it shows is what the whole line
// drawn would.

// codeLine is at least n bytes of code with a wide character and a tab.
func codeLine(n int) string {
	const unit = "x := f(界, 1)\t"
	return strings.Repeat(unit, n/len(unit)+1)
}

// shownCells is a rendered line's first cells cells with their styles:
// what the frame shows, without the escape codes ansi.Truncate keeps from
// past the cut.
func shownCells(rendered string, cells int) string {
	const mark = "¤"
	at := ansi.Truncate(rendered, cells, mark)
	if i := strings.Index(at, mark); i >= 0 {
		return at[:i]
	}
	return at
}

// styledText is a rendered line as the style before each run of text (none
// after a reset), so two renderings of the same cells compare equal though
// their empty runs differ, as those ansi.TruncateLeft keeps of the cells it
// drops.
func styledText(rendered string) string {
	var b strings.Builder
	style := ""
	for i := 0; i < len(rendered); {
		if rendered[i] == '\x1b' && i+1 < len(rendered) && rendered[i+1] == '[' { // an SGR sequence, as lipgloss writes them
			j := i + 2
			for j < len(rendered) && (rendered[j] < '@' || rendered[j] > '~') {
				j++
			}
			if j < len(rendered) && rendered[j] == 'm' {
				style = ""
				if params := rendered[i+2 : j]; params != "" && params != "0" {
					style = rendered[i : j+1]
				}
			}
			i = j + 1
			continue
		}
		j := i
		for j < len(rendered) && rendered[j] != '\x1b' {
			j++
		}
		b.WriteString(style)
		b.WriteString(rendered[i:j])
		i = j
	}
	return b.String()
}

// workCost is what n runs of work cost after warm ones: bytes allocated a
// run, and bytes of long lines read to find columns.
func workCost(warm, n int, work func(), measured func() int) (allocated, read int) {
	for range warm {
		work()
	}
	was := measured()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range n {
		work()
	}
	runtime.ReadMemStats(&after)
	return int(after.TotalAlloc-before.TotalAlloc) / n, (measured() - was) / n
}

// longDiff is a diff of a.txt, whose one line is about size bytes of code
// with a change in its middle, in a body width wide.
func longDiff(t *testing.T, size, width int) (*flatest.Driver[State], *diffView) {
	t.Helper()
	old := codeLine(size) + "\n"
	new := codeLine(size/2) + "changed := 2 " + codeLine(size-size/2) + "\n"
	root := gitWorkspace(t, map[string]string{"a.txt": old}, map[string]string{"a.txt": new})
	d := openWorkspace(t, root, width)
	dv := openForDiff(t, d, "a.txt")
	if dv.err != nil || !dv.computed || dv.pending != nil {
		t.Fatalf("the diff: %v, computed %v, pending %v", dv.err, dv.computed, dv.pending)
	}
	return d, dv
}

// A frame of a diff with one very long line, scrolled along it, costs
// about what a frame of a line a hundred times shorter costs: the part in
// view is drawn, and its columns found from marks.
func TestALongDiffLineCostsNoMoreThanItsPart(t *testing.T) {
	// Not parallel: it counts what the process allocates.
	type cost struct{ allocated, read int }
	costOf := func(size int) (c cost) {
		d, dv := longDiff(t, size, 200)
		s := d.State()
		measured := func() int { return dv.cols[0].Measured() + dv.cols[1].Measured() }
		c.allocated, c.read = workCost(3, 10, func() {
			d.Send(swipe(s, idEditorBody, 6))
			d.Frame()
		}, measured)
		return c
	}
	small, big := costOf(60_000), costOf(6_000_000)
	t.Logf("small %+v, big %+v", small, big)
	if big.allocated > 2*small.allocated || big.read > 2*small.read+1024 {
		t.Errorf("a line 100 times longer costs %+v a frame, not %+v", big, small)
	}
}

// Of a long line a diff's cell shows what the whole line drawn and shifted
// would: tabs, wide characters, highlighting and the marks over them, at
// its start, its middle and its end. The cells past its width are not
// drawn (the cost test holds them), so the first ones are compared.
func TestALongDiffLineDrawsItsPart(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	p := darkPalette()
	const cols = 93
	for _, c := range []struct {
		name     string
		line     string
		semantic *semdiff.Result // set: every changed line is wholly marked
	}{
		{"short, word marks", codeLine(1_000), nil},
		{"long, a mark over all", codeLine(9 * editor.LongLine), &semdiff.Result{OK: true}},
	} {
		changed := c.line[:len(c.line)/2] + "changed := 2 " + c.line[len(c.line)/2:]
		dv := &diffView{path: "a.txt", rev: "HEAD", base: vcs.Base{Lines: []string{c.line}}, work: []string{changed},
			pairs: map[int]int{0: 0}, rpairs: map[int]int{0: 0}, semantic: c.semantic, computed: true}
		dv.colors[1] = firstColors("a.go", dv.work, "go")
		d := diffRows{s: s, dv: dv, p: p, pal: codePaletteOf(p), dc: diffColorsOf(p), w: 200, gw: 3}
		for _, left := range []int{0, 40, len(changed) / 2, len(changed) - 5, len(changed) + 50} {
			dv.left = left
			text, spans := d.line(true, 0)
			style := codeStyle{kinds: d.pal.kinds, line: d.dc.add, match: lipgloss.NewStyle().Background(d.dc.addWord), tabs: s.tabStops()}
			whole := shiftCells(renderLine(text, spans, lineSel{marks: d.marks(true, 0)}, style), left)
			part := d.text(true, 0, cols, d.dc.add)
			if got, want := styledText(shownCells(part, cols)), styledText(shownCells(whole, cols)); got != want {
				t.Errorf("%s at %d: the part drawn is not the whole line shifted", c.name, left)
			}
		}
	}
}

// Far along a long line a diff shows what is there, and no further than
// its cells, in both layouts.
func TestFarAlongALongDiffLine(t *testing.T) {
	t.Parallel()
	const mark = "MIDDLE-of-the-line"
	line := "start " + codeLine(9*editor.LongLine) + " " + mark + " " + codeLine(9*editor.LongLine) + " the-end"
	for _, width := range []int{100, 220} { // unified, side by side
		root := gitWorkspace(t, map[string]string{"a.txt": line + "\n"}, map[string]string{"a.txt": line + " changed\n"})
		d := openWorkspace(t, root, width)
		dv := openForDiff(t, d, "a.txt")
		at := editor.DefaultTabs.DisplayCol(line, strings.Index(line, mark)) // the line has tabs and wide characters
		for _, c := range []struct {
			left int
			seen bool
		}{{at - 10, true}, {at + 3, false}, {at - 95, false}, {0, false}} {
			dv.left = c.left
			if got := strings.Contains(frameText(d.Frame()), mark); got != c.seen {
				t.Errorf("width %d, left %d: the middle shown %v", width, c.left, got)
			}
		}
	}
}

// longMerge is a merge view of a.txt whose conflict's ours is a line about
// size bytes long, taken, with as long a common line after it.
func longMerge(t *testing.T, size int) (*State, *mergeView) {
	t.Helper()
	ours := codeLine(size)
	segs, ok := merge.Parse([]string{"<<<<<<< HEAD", ours, "=======", "theirs", ">>>>>>> topic", ours})
	if !ok {
		t.Fatal("conflict did not parse")
	}
	return testState(t, t.TempDir()), &mergeView{path: "a.txt", segs: segs, whole: ok, choices: map[int]mergeChoice{0: choiceOurs}, sel: 0}
}

// A frame of a merge view with very long lines costs about what a frame of
// lines a hundred times shorter costs: the part in each column is drawn.
func TestALongMergeLineCostsNoMoreThanItsPart(t *testing.T) {
	// Not parallel: it counts what the process allocates.
	type cost struct{ allocated, read int }
	costOf := func(size int) (c cost) {
		s, mv := longMerge(t, size)
		v, p := paneView{state: s, body: layout.Rect{W: 120}, rows: 10}, darkPalette()
		c.allocated, c.read = workCost(2, 5, func() { s.mergeBodyAt(v, mv, p) }, mv.cols.Measured)
		return c
	}
	small, big := costOf(60_000), costOf(6_000_000)
	t.Logf("small %+v, big %+v", small, big)
	if big.allocated > 2*small.allocated || big.read > 2*small.read+1024 {
		t.Errorf("lines 100 times longer cost %+v a frame, not %+v", big, small)
	}
}

// Of a long line a merge view's column shows what the whole line drawn
// would show in it, a side not taken muted too; and the view shows the
// line's start.
func TestALongMergeLineDrawsItsPart(t *testing.T) {
	t.Parallel()
	s, mv := longMerge(t, 9*editor.LongLine)
	line, p := mv.segs[0].Ours[0], darkPalette()
	for _, quiet := range []bool{false, true} {
		st := codeStyle{tabs: s.tabStops()}
		if quiet {
			muted := fg(p.TextMuted)
			st.base = &muted
		}
		whole := shownCells(renderLine(line, nil, lineSel{}, st), 30)
		part := s.mergeCode(mv, p, codePalette{}, line, mv.segs[0].OursLine(0), nil, quiet, 30)
		if got := shownCells(part, 30); got != whole {
			t.Errorf("muted %v: the column's 30 cells are %q, want %q", quiet, got, whole)
		}
	}
	v := paneView{state: s, body: layout.Rect{W: 120}, rows: 10}
	body := frameText(flatte.Frame{Content: s.mergeBodyAt(v, mv, p).(layout.Text).String})
	if want := string([]rune(ansi.Strip(renderLine(line, nil, lineSel{}, codeStyle{tabs: s.tabStops()})))[:12]); !strings.Contains(body, want) {
		t.Errorf("the view lacks %q:\n%s", want, body)
	}
}

// longPeek opens a.txt, whose peekLines lines are each about size bytes of
// code, all changed since the last commit, and the popover of that change:
// as many long old lines as it shows. A line past largeLineChars has no
// change marked (large-file mode), so size stays under it.
func longPeek(t *testing.T, size int) *flatest.Driver[State] {
	t.Helper()
	var old, now []string
	for range peekLines {
		line := codeLine(size + len(old)) // each its own
		old, now = append(old, line), append(now, line+" changed")
	}
	root := commitRepo(t, map[string]string{"a.txt": strings.Join(old, "\n") + "\n"}, map[string]string{"a.txt": strings.Join(now, "\n") + "\n"})
	d := openWorkspace(t, root, 160)
	d.Resize(160, 50)
	openMarked(t, d, "a.txt")
	d.State().openPeek(0, true)
	return d
}

// A frame with the popover of a change in very long lines costs about what
// one of lines ten times shorter costs: the old lines' parts are drawn.
func TestALongChangedLinePeekCostsNoMoreThanItsPart(t *testing.T) {
	// Not parallel: it counts what the process allocates.
	type cost struct{ allocated, read int }
	costOf := func(size int) (c cost) {
		d := longPeek(t, size)
		s := d.State()
		c.allocated, c.read = workCost(2, 10, func() { d.Frame() }, func() int { return s.peek.cols.Measured() })
		return c
	}
	small, big := costOf(2*editor.LongLine), costOf(largeLineChars-1_000)
	t.Logf("small %+v, big %+v", small, big)
	if big.allocated > 2*small.allocated || big.read > 2*small.read+1024 {
		t.Errorf("lines ten times longer cost %+v a frame, not %+v", big, small)
	}
}

// The popover shows the start of a long old line as the editor draws it.
func TestALongChangedLinePeeksItsPart(t *testing.T) {
	t.Parallel()
	line := codeLine(9 * editor.LongLine)
	d := longPeek(t, 9*editor.LongLine)
	s := d.State()
	if s.peek.c.A0 != 0 || len(s.peek.old()) != peekLines || s.peek.old()[0] != line {
		t.Fatalf("the change: %+v", s.peek.c)
	}
	text := frameText(d.Frame())
	want := string([]rune(ansi.Strip(renderLine(line, nil, lineSel{}, codeStyle{tabs: s.tabStops()})))[:12])
	if !strings.Contains(text, want) || !strings.Contains(text, "Changed since the last commit") {
		t.Errorf("the popover lacks %q:\n%s", want, text)
	}
}
