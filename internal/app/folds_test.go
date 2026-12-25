package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
)

// foldFixture's foldable ranges (0-based lines): the import group 2-5, the
// comment run 7-8, First 9-14 with its if 11-13, Second 16-18, main 20-23.
const foldFixture = `package main

import (
	"fmt"
	"os"
)

// A comment
// on two lines.
func First() {
	fmt.Println(os.Args)
	if true {
		return
	}
}

func Second() int {
	return 1
}

func main() {
	First()
	Second()
}
`

// foldApp opens path in a 120-column terminal with its fold ranges read.
func foldApp(t *testing.T, path, source string) *flatest.Driver[State] {
	t.Helper()
	root := restoreRoot(t, map[string]string{path: source})
	d := flatest.Start(App(testScannedState(t, root, path)), 120)
	t.Cleanup(d.Close)
	d.Settle()
	parsed(t, d)
	return d
}

// parsed waits out the pause after an edit and the parse that follows it.
func parsed(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	d.Advance(structureDelay)
	if st := d.State().currentFile().structure; !st.ready {
		t.Fatalf("the file's structure is not ready: %+v", st)
	}
}

// foldAtCaret puts the caret on line and sends Fold.
func foldAtCaret(d *flatest.Driver[State], line int) {
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: line}, false)
	d.Send(flatte.MenuEvent{ID: mFold})
	d.Settle()
}

func TestFoldsHideLinesAndShowAPlaceholder(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	s := d.State()
	f := s.currentFile()
	foldAtCaret(d, 9) // func First
	if fold, ok := f.doc.FoldAt(9); !ok || fold != (editor.Fold{Start: 9, End: 14}) {
		t.Fatalf("fold at 9: %+v %v", fold, ok)
	}
	if !f.doc.Folded(10) || !f.doc.Folded(14) || f.doc.Folded(9) || f.doc.Folded(15) {
		t.Fatalf("hidden lines: 9=%v 10=%v 14=%v 15=%v", f.doc.Folded(9), f.doc.Folded(10), f.doc.Folded(14), f.doc.Folded(15))
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "▸ func First() { ⋯") {
		t.Fatalf("no chevron and placeholder on the folded line:\n%s", frame)
	}
	if strings.Contains(frame, "fmt.Println") || strings.Contains(frame, "if true") {
		t.Fatalf("the folded body shows:\n%s", frame)
	}
	if !strings.Contains(frame, "▾ func Second") || !strings.Contains(frame, "▾ import (") {
		t.Fatalf("the ranges that fold have no arrows:\n%s", frame)
	}

	// As set, only the pointer over the gutter shows the arrows of what is
	// not folded.
	s.settings.cfg.Editor.FoldArrows = config.FoldArrowsHover
	d.Send(flatte.MouseEvent{X: s.editorBody.X + 40, Y: s.editorBody.Y + 3, Action: flatte.MouseMotion})
	if frame := frameText(d.Frame()); strings.Contains(frame, "▾ func") || !strings.Contains(frame, "▸ func First") {
		t.Fatalf("arrows on hover, without the pointer:\n%s", frame)
	}
	gutter := s.gutterCols(f.doc.Lines())
	d.Send(flatte.MouseEvent{X: s.editorBody.X + 1, Y: s.editorBody.Y + 3, Action: flatte.MouseMotion})
	if frame := frameText(d.Frame()); !strings.Contains(frame, "▾ func Second") || !strings.Contains(frame, "▾ import (") {
		t.Fatalf("no chevrons under the pointer:\n%s", frame)
	}
	d.Send(flatte.MouseEvent{X: s.editorBody.X + gutter + 5, Y: s.editorBody.Y + 3, Action: flatte.MouseMotion})
	if frame := frameText(d.Frame()); strings.Contains(frame, "▾ func") {
		t.Fatalf("chevrons stay after the pointer left the gutter:\n%s", frame)
	}

	// The placeholder unfolds; the gutter's chevron folds again.
	y := s.editorBody.Y + 9
	d.Send(click(s.editorBody.X+gutter+len("func First() {")+1, y))
	d.Settle()
	if f.doc.Folded(11) || !strings.Contains(frameText(d.Frame()), "fmt.Println") {
		t.Fatalf("the placeholder click did not unfold:\n%s", frameText(d.Frame()))
	}
	d.Send(click(s.editorBody.X+s.chevronCol(gutter), y))
	d.Settle()
	if _, ok := f.doc.FoldAt(9); !ok {
		t.Fatalf("the gutter chevron did not fold:\n%s", frameText(d.Frame()))
	}
	// The line number beside it is not the chevron; a click on the folded
	// line's text places the caret.
	d.Send(click(s.editorBody.X+1, y))
	d.Settle()
	if _, ok := f.doc.FoldAt(9); !ok {
		t.Fatal("a click on the line number toggled the fold")
	}
	d.Send(click(s.editorBody.X+gutter+2, y))
	d.Settle()
	if got := f.doc.Cursor(); got != (buffer.Pos{Line: 9, Col: 2}) {
		t.Fatalf("click on the folded line: cursor %+v", got)
	}
	if _, ok := f.doc.FoldAt(9); !ok {
		t.Fatal("a click on the folded line's text unfolded it")
	}
}

func TestFoldCommands(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	s := d.State()
	f := s.currentFile()
	d.Send(flatte.MenuEvent{ID: mFoldAll})
	d.Settle()
	if got := len(f.doc.Folds()); got != len(f.structure.folds) {
		t.Fatalf("Fold All folded %d of %d ranges", got, len(f.structure.folds))
	}
	if !f.doc.Folded(11) || !f.doc.Folded(21) || f.doc.Folded(0) {
		t.Fatalf("Fold All: %+v", f.doc.Folds())
	}
	d.Send(flatte.MenuEvent{ID: mUnfoldAll})
	d.Settle()
	if got := len(f.doc.Folds()); got != 0 {
		t.Fatalf("Unfold All left %+v", f.doc.Folds())
	}

	// Fold from inside the if folds the if, and the caret moves to its
	// first line; Fold again folds the function around it.
	f.doc.SetCursor(buffer.Pos{Line: 12, Col: 2}, false)
	d.Send(flatte.MenuEvent{ID: mFold})
	d.Settle()
	if fold, ok := f.doc.FoldAt(11); !ok || fold.End != 13 {
		t.Fatalf("Fold inside the if: %+v", f.doc.Folds())
	}
	if got := f.doc.Cursor(); got != (buffer.Pos{Line: 11, Col: 2}) {
		t.Fatalf("the caret stayed in folded text: %+v", got)
	}
	d.Send(flatte.MenuEvent{ID: mFold})
	d.Settle()
	if fold, ok := f.doc.FoldAt(9); !ok || fold.End != 14 || f.doc.Cursor().Line != 9 {
		t.Fatalf("Fold again: folds %+v cursor %+v", f.doc.Folds(), f.doc.Cursor())
	}
	// Unfold opens the fold on the caret's line, leaving the inner one.
	d.Send(flatte.MenuEvent{ID: mUnfold})
	d.Settle()
	if _, ok := f.doc.FoldAt(9); ok || !f.doc.Folded(12) {
		t.Fatalf("Unfold: %+v", f.doc.Folds())
	}

	// The chords: ⌥⌘[ folds and ⌥⌘] unfolds.
	f.doc.SetCursor(buffer.Pos{Line: 16}, false)
	d.Send(cmdKey('[', flatte.ModAlt))
	if _, ok := f.doc.FoldAt(16); !ok {
		t.Fatalf("⌥⌘[ did not fold: %+v", f.doc.Folds())
	}
	d.Send(cmdKey(']', flatte.ModAlt))
	if _, ok := f.doc.FoldAt(16); ok {
		t.Fatalf("⌥⌘] did not unfold: %+v", f.doc.Folds())
	}
}

func TestCaretAndFindRevealFoldedText(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	s := d.State()
	f := s.currentFile()
	foldAtCaret(d, 9)
	// Down and Up step over the folded lines.
	d.Send(key(flatte.KeyDown))
	if got := f.doc.Cursor().Line; got != 15 || !f.doc.Folded(10) {
		t.Fatalf("Down: line %d folds %+v", got, f.doc.Folds())
	}
	d.Send(key(flatte.KeyUp))
	if got := f.doc.Cursor().Line; got != 9 || !f.doc.Folded(10) {
		t.Fatalf("Up: line %d folds %+v", got, f.doc.Folds())
	}
	// Right at the folded line's end lands in the fold, which opens.
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyRight))
	if f.doc.Folded(10) || f.doc.Cursor().Line != 10 {
		t.Fatalf("Right into the fold: cursor %+v folds %+v", f.doc.Cursor(), f.doc.Folds())
	}

	// A match inside a folded function opens it.
	foldAtCaret(d, 9)
	d.Send(cmdKey('f'))
	typeText(d, "os.Args")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if f.doc.Folded(10) || !strings.Contains(frameText(d.Frame()), "os.Args)") {
		t.Fatalf("find did not reveal the folded match: folds %+v cursor %+v\n%s", f.doc.Folds(), f.doc.Cursor(), frameText(d.Frame()))
	}
}

func TestFoldsFollowEdits(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	s := d.State()
	f := s.currentFile()
	foldAtCaret(d, 9)
	// A line inserted above the fold moves it down, and the parsed ranges
	// with it before the next parse.
	f.doc.SetCursor(buffer.Pos{Line: 9}, false)
	d.Send(key(flatte.KeyEnter))
	if fold, ok := f.doc.FoldAt(10); !ok || fold != (editor.Fold{Start: 10, End: 15}) {
		t.Fatalf("after an insert above: %+v", f.doc.Folds())
	}
	if r, ok := s.paneView(s.pane).regionAt(17); !ok || r.End != 19 {
		t.Fatalf("the parsed ranges did not move with the edit: %+v", f.structure.folds)
	}
	parsed(t, d)
	if fold, ok := f.doc.FoldAt(10); !ok || fold != (editor.Fold{Start: 10, End: 15}) {
		t.Fatalf("after the parse: %+v", f.doc.Folds())
	}
	// Typing on the folded line keeps the fold, and undo too.
	f.doc.SetCursor(buffer.Pos{Line: 10, Col: len("func First()")}, false)
	typeText(d, " ")
	parsed(t, d)
	if fold, ok := f.doc.FoldAt(10); !ok || fold.End != 15 {
		t.Fatalf("after typing on the folded line: %+v", f.doc.Folds())
	}
	d.Send(cmdKey('z'))
	parsed(t, d)
	if fold, ok := f.doc.FoldAt(10); !ok || fold.End != 15 || f.doc.Line(10) != "func First() {" {
		t.Fatalf("after undo: %q %+v", f.doc.Line(10), f.doc.Folds())
	}
	// Deleting the folded function drops its fold.
	f.doc.SetSels([]editor.Sel{{Anchor: buffer.Pos{Line: 10}, Cursor: buffer.Pos{Line: 16}}}, 0)
	d.Send(key(flatte.KeyBackspace))
	parsed(t, d)
	if folds := f.doc.Folds(); len(folds) != 0 {
		t.Fatalf("the deleted function's fold stayed: %+v\n%s", folds, f.doc.Text().String())
	}
}

func TestFoldsArePerViewAndSurviveTabSwitches(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{
		"a.go": "package a\n\nfunc A() {\n\treturn\n}\n\nfunc B() {\n\treturn\n}\n",
		"b.go": "package b\n\nfunc C() {\n\treturn\n}\n",
	})
	d := flatest.Start(App(testScannedState(t, root, "a.go")), 160)
	t.Cleanup(d.Close)
	d.Settle()
	parsed(t, d)
	s := d.State()
	a := s.files["a.go"]
	va := s.viewForFile(a)
	foldAtCaret(d, 2)
	if !va.Folded(3) {
		t.Fatalf("A did not fold: %+v", va.Folds())
	}
	// Switch to b.go and back: the fold stays.
	for _, name := range []string{"b.go", "a.go"} {
		d.Send(cmdKey('p'))
		typeText(d, name)
		d.Send(key(flatte.KeyEnter))
		d.Settle()
		if s.currentFile().path != name {
			t.Fatalf("switch: %q, want %q", s.currentFile().path, name)
		}
	}
	if !va.Folded(3) {
		t.Fatalf("back on a.go: folds %+v", va.Folds())
	}
	// A split starts with the pane's folds, then keeps its own.
	d.Send(cmdKey('\\'))
	d.Settle()
	if len(s.panes) < 2 {
		t.Fatalf("no split: %+v", s.panes)
	}
	other := a.doc.View(s.panes[1].viewID)
	if other == nil || !other.Folded(3) {
		t.Fatalf("the split pane did not copy the folds: %+v", other)
	}
	other.ToggleFold(editor.Fold{Start: 2, End: 4})
	if other.Folded(3) || !va.Folded(3) {
		t.Fatalf("the panes share folds: other %+v first %+v", other.Folds(), va.Folds())
	}
}

func TestFoldTerminalGolden(t *testing.T) {
	t.Parallel()
	d := start(t, 120)
	selectPath(t, d, "cmd/demo/main.go")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	parsed(t, d)
	foldAtCaret(d, 4) // func main
	flatest.AssertGoldenFrame(t, "testdata/fold.golden", d.Frame())
}

func TestFoldWithoutLineNumbersAndSoftWrap(t *testing.T) {
	t.Parallel()
	source := "package main\n\nfunc f() {\n" + wrapLong + "\n\treturn\n}\n\nfunc g() {}\n"
	d := foldApp(t, "main.go", source)
	s := d.State()
	s.settings.cfg.Editor.SoftWrap = true
	s.settings.cfg.Editor.HideLineNumbers = true
	s.wrapChanged()
	d.Resize(80, 12)
	if !s.softWrap() {
		t.Fatal("soft wrap is off")
	}
	f := s.currentFile()
	foldAtCaret(d, 2)
	if !f.doc.Folded(3) || f.doc.Folded(2) {
		t.Fatalf("fold: %+v", f.doc.Folds())
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "▸  func f() { ⋯") || strings.Contains(frame, "return") || !strings.Contains(frame, "func g()") {
		t.Fatalf("the folded function without line numbers:\n%s", frame)
	}
	// The chevron is the margin's first cell; a click there unfolds, and
	// the wrapped line's rows come back.
	d.Send(click(s.editorBody.X, s.editorBody.Y+2))
	d.Settle()
	if f.doc.Folded(3) || !strings.Contains(frameText(d.Frame()), "thirteen") {
		t.Fatalf("the margin's chevron did not unfold:\n%s", frameText(d.Frame()))
	}
}

func TestScrollingSkipsFoldedLines(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	d.Resize(120, 8) // a few rows, so a folded file still scrolls
	s := d.State()
	f := s.currentFile()
	d.Send(flatte.MenuEvent{ID: mFoldAll})
	d.Settle()
	// Visible lines: 0 1 2 6 7 9 15 16 19 20 (each fold's first line shows).
	for _, want := range []int{1, 2, 6, 7, 9} {
		d.Send(trackpad(s, idEditorBody, 1))
		if f.scroll != want {
			t.Fatalf("scroll %d, want %d", f.scroll, want)
		}
	}
	if text := frameText(d.Frame()); strings.Contains(text, "Println") || !strings.Contains(text, "func Second") {
		t.Fatalf("scrolled view:\n%s", text)
	}
	d.Send(trackpad(s, idEditorBody, -3))
	if f.scroll != 2 {
		t.Fatalf("scroll back: %d, want 2", f.scroll)
	}
}

func TestFoldChevronSitsBesideADiagnostic(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	s := d.State()
	f := s.currentFile()
	f.diagnostics.items = []diagnostic{{line: 9, severity: lsp.SeverityError}, {line: 16, severity: lsp.SeverityError}}
	foldAtCaret(d, 9)
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "10●▸ func First() { ⋯") {
		t.Fatalf("the folded line's dot and chevron:\n%s", frame)
	}
	if !strings.Contains(frame, "17●▾ func Second()") {
		t.Fatalf("the open function's dot and chevron:\n%s", frame)
	}
}

// Pointing at a folded line's "⋯" says how many lines it hides, and a
// press on the count opens it too.
func TestFoldMarkSaysHowManyLines(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	s := d.State()
	f := s.currentFile()
	foldAtCaret(d, 9)
	x, y := s.editorBody.X+s.gutterCols(f.doc.Lines())+len("func First() { "), s.editorBody.Y+9
	d.Send(flatte.MouseEvent{X: x, Y: y, Action: flatte.MouseMotion})
	if frame := frameText(d.Frame()); !strings.Contains(frame, "func First() { ⋯ 5 lines") {
		t.Fatalf("no count under the pointer:\n%s", frame)
	}
	d.Send(flatte.MouseEvent{X: x + 4, Y: y, Action: flatte.MouseMotion})
	d.Send(click(x+4, y))
	d.Settle()
	if f.doc.Folded(10) {
		t.Fatalf("a press on the count did not unfold:\n%s", frameText(d.Frame()))
	}
	foldAtCaret(d, 9)
	d.Send(flatte.MouseEvent{X: x, Y: y + 1, Action: flatte.MouseMotion})
	if frame := frameText(d.Frame()); strings.Contains(frame, "5 lines") {
		t.Fatalf("the count stays without the pointer:\n%s", frame)
	}
}

func TestFoldRecursivelyAndToLevel(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	s := d.State()
	f := s.currentFile()
	send := func(id string) []int {
		d.Send(flatte.MenuEvent{ID: id})
		d.Settle()
		var starts []int
		for _, r := range f.doc.Folds() {
			starts = append(starts, r.Start)
		}
		return starts
	}
	f.doc.SetCursor(buffer.Pos{Line: 9}, false)
	if got := send(mFoldTree); !slices.Equal(got, []int{9, 11}) {
		t.Fatalf("Fold Recursively: %v", got)
	}
	if got := send(mUnfoldTree); len(got) != 0 {
		t.Fatalf("Unfold Recursively left %v", got)
	}
	if got := send(mFoldLevel2); !slices.Equal(got, []int{11}) {
		t.Fatalf("Fold to Level 2: %v", got)
	}
	if got := send(mFoldLevel1); !slices.Equal(got, []int{2, 7, 9, 11, 16, 20}) {
		t.Fatalf("Fold to Level 1: %v", got)
	}
	if got := send(mFoldLevel4); len(got) != 0 {
		t.Fatalf("Fold to Level 4 folds %v", got)
	}
}

// Whatever takes the caret into a fold opens it: a line, a place gone
// back to, a problem.
func TestJumpsOpenFolds(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	s := d.State()
	f := s.currentFile()
	f.diagnostics.items = []diagnostic{{line: 12, from: 2, to: 8, severity: lsp.SeverityError}}
	closed := func(how string) {
		t.Helper()
		if f.doc.Cursor().Line != 12 || f.doc.Folded(12) {
			t.Fatalf("%s: cursor %+v, folds %+v", how, f.doc.Cursor(), f.doc.Folds())
		}
		foldAtCaret(d, 9)
		if !f.doc.Folded(12) {
			t.Fatalf("not folded again after %s", how)
		}
	}
	foldAtCaret(d, 9)
	d.Send(flatte.MenuEvent{ID: mNextProblem})
	d.Settle()
	closed("a problem")
	s.jumps = map[string]place{"main.go": {path: "main.go", line: 13, col: 3}}
	s.jump(f.openFile)
	d.Settle()
	closed("a definition")
	f.doc.UnfoldAll()
	f.doc.SetCursor(buffer.Pos{Line: 20}, false)
	d.Settle()
	s.navigationBack = []place{{path: "main.go", line: 13, col: 3}}
	f.doc.ToggleFold(editor.Fold{Start: 9, End: 14})
	d.Send(flatte.MenuEvent{ID: mGoBack})
	d.Settle()
	closed("Back")
}

func TestFoldsComeBackAfterARestart(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"main.go": foldFixture, "b.go": "package main\n"})
	d := launch(t, root, stateAt(dir))
	selectPath(t, d, "main.go")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	parsed(t, d)
	foldAtCaret(d, 9)
	d.Send(flatte.QuitRequest{})

	d = launch(t, root, stateAt(dir))
	d.Settle()
	parsed(t, d)
	f := d.State().currentFile()
	if got := f.doc.Folds(); f.path != "main.go" || !slices.Equal(got, []editor.Fold{{Start: 9, End: 14}}) {
		t.Fatalf("%s came back with folds %+v", f.path, got)
	}
}

// A line without its number still shows both its problem and its arrow.
func TestFoldArrowKeepsAMarkWithoutLineNumbers(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "main.go", foldFixture)
	s := d.State()
	s.settings.cfg.Editor.HideLineNumbers = true
	s.currentFile().diagnostics.items = []diagnostic{{line: 16, severity: lsp.SeverityError}}
	d.Settle()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "▾● func Second()") {
		t.Fatalf("the margin:\n%s", frame)
	}
}

// A file's folds are read as soon as it opens, and a fold command given
// before they are, there or right after an edit, waits for them.
func TestFoldAllRightAfterOpeningOrTyping(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"main.go": foldFixture, "note.txt": "x\n"})
	d := flatest.Start(App(testScannedState(t, root, "main.go")), 120)
	t.Cleanup(d.Close)
	d.Settle() // no pause of typing's
	s := d.State()
	f := s.currentFile()
	if !f.structure.ready {
		t.Fatal("no parse as the file opened")
	}
	d.Send(flatte.MenuEvent{ID: mFoldAll})
	if len(f.doc.Folds()) == 0 {
		t.Fatal("Fold All folded nothing")
	}
	d.Send(flatte.MenuEvent{ID: mUnfoldAll})

	// Typed text waits for a pause before its parse; the command does not.
	for _, tc := range []struct {
		name string
		id   string
		then func()
		want bool
	}{
		{"fold all", mFoldAll, func() {}, true},
		{"level 1", mFoldLevel1, func() {}, true},
		{"unfolded again", mFoldAll, func() { d.Send(flatte.MenuEvent{ID: mUnfoldAll}) }, false},
		{"typed again", mFoldAll, func() { d.Send(char('y')) }, false},
	} {
		s.focus.Select(int(PaneEditor))
		f.doc.UnfoldAll()
		f.doc.SetCursor(buffer.Pos{Line: 7, Col: 4}, false)
		d.Send(char('x'))
		if f.structure.ready {
			t.Fatalf("%s: the parse did not wait", tc.name)
		}
		d.Send(flatte.MenuEvent{ID: tc.id})
		tc.then()
		d.Settle()
		d.Advance(structureDelay)
		if got := len(f.doc.Folds()) > 0; got != tc.want {
			t.Fatalf("%s: folds %v, want some %v", tc.name, f.doc.Folds(), tc.want)
		}
	}
}

// A fold command that waited for the parse runs on the file it was given
// for, though a terminal has the keyboard by then.
func TestFoldsWaitWhileATerminalTakesTheKeyboard(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func(*State){
		"fold": (*State).fold, "fold all": (*State).foldAll, "recursively": (*State).foldTree,
		"to a level": func(s *State) { s.foldToLevel(1) }, "unfold recursively": (*State).unfoldTree,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, _ := editing(t, "cmd/demo/main.go")
			s := d.State()
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 5}, false)
			s.structureArrived(f.openFile, flatte.Effects[State]{}) // the parse is there
			f.structure.folding = run
			d.Send(flatte.MenuEvent{ID: mNewTerm})
			if s.panes[s.pane].terminal() == nil || s.currentFile().openFile != f.openFile {
				t.Fatalf("pane %d is no terminal's beside the file", s.pane)
			}
			s.structureArrived(f.openFile, flatte.Effects[State]{})
			if folded := f.doc.HasFolds(); folded != (name != "unfold recursively") {
				t.Fatalf("folded: %v", folded)
			}
			d.Frame()
		})
	}
}
