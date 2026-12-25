package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

// ⌘L opens the launcher on ":", which says the lines there are; the
// line it goes to is a jump, and its column a character's as the line
// shows it (a tab is a tab stop).
func TestGoToLineJumpsAndGoesBack(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	origin := s.currentFile().doc.Cursor()
	d.Send(flatte.MenuEvent{ID: mGoToLine})
	d.Settle()
	if s.activeOverlay() != overlayQuick || s.quick.query.Value != ":" {
		t.Fatalf("⌘L opened overlay %v with %q", s.activeOverlay(), s.quick.query.Value)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Type a line of main.go (1–7), or line:column") {
		t.Errorf("the launcher does not say the lines there are:\n%s", frame)
	}
	typeText(d, "6:6")
	d.Settle()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Go to line 6, column 6") {
		t.Errorf("the launcher does not show the line it names:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.activeOverlay() != overlayNone || s.focused() != PaneEditor {
		t.Fatalf("Enter left overlay %v open, focus %v", s.activeOverlay(), s.focused())
	}
	// Line 6 is "\tfmt.Println(...)": with a tab 4 wide, column 6 is the "m".
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 5, Col: len("\tf")}) {
		t.Fatalf("6:6 put the caret at %+v", got)
	}
	// A line past the end is the last; a column past a line's end, its end.
	d.Send(flatte.MenuEvent{ID: mGoToLine})
	d.Settle()
	typeText(d, "99:99")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 6, Col: 1}) {
		t.Fatalf("99:99 put the caret at %+v", got)
	}
	d.Send(cmdKey('['))
	d.Settle()
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 5, Col: len("\tf")}) {
		t.Fatalf("back put the caret at %+v, want the place before the last jump", got)
	}
	d.Send(cmdKey('['))
	d.Settle()
	if got := s.currentFile().doc.Cursor(); got != origin {
		t.Fatalf("back again put the caret at %+v, want %+v", got, origin)
	}
	if got := len(s.navigationForward); got != 2 {
		t.Fatalf("after going back, %d places to go forward to", got)
	}
}

// ⌘E is the launcher before a query: the open tabs and recent files, the
// file before this one picked, so Enter switches back to it.
func TestRecentFilesSwitchesToTheFileBefore(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	openAll(t, d, "cmd/demo/main.go")
	d.Send(flatte.MenuEvent{ID: mRecentFiles})
	d.Settle()
	if s.activeOverlay() != overlayQuick || s.quick.query.Value != "" {
		t.Fatalf("⌘E opened overlay %v with %q", s.activeOverlay(), s.quick.query.Value)
	}
	if e := s.quick.entries[s.quick.cursor]; e.kind != quickEntryFile || e.file.path != "README.md" {
		t.Fatalf("⌘E picked %+v, want README.md", e)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.activeOverlay() != overlayNone || s.currentFile().path != "README.md" {
		t.Fatalf("Enter left %v and shows %q", s.activeOverlay(), s.currentFile().path)
	}
}

// Files with one name are told apart in Recent Files as on their tabs.
func TestRecentFilesTellsOneNameApart(t *testing.T) {
	t.Parallel()
	d, fx := launchFx(t, restoreRoot(t, map[string]string{"src/login/index.vue": "a\n", "src/register/index.vue": "b\n", "x.go": "c\n"}))
	for _, p := range []string{"src/login/index.vue", "src/register/index.vue", "x.go"} {
		d.State().openTab(p, true, fx)
		d.Settle()
	}
	d.Send(flatte.MenuEvent{ID: mRecentFiles})
	d.Settle()
	for _, want := range []string{"login/index.vue  src ", "register/index.vue  src ", " x.go "} {
		if frame := frameText(d.Frame()); !strings.Contains(frame, want) {
			t.Errorf("no %q in\n%s", want, frame)
		}
	}
}

// ⇧⌘E lists where the caret was: a place in the history is that many
// steps back or forward, and the history stays one line through them.
func TestRecentLocationsStepThroughTheHistory(t *testing.T) {
	t.Parallel()
	root := navigationFixture(t)
	d := launch(t, root)
	openMain(t, d)
	waitFor(t, d, "project symbols to be ready", func(s *State) bool { return s.projectSymbols.ready })
	s := d.State()
	use := buffer.Pos{Line: 5, Col: len("\treturn Greet")}
	s.currentFile().doc.SetCursor(use, false)
	d.Send(cmdKey('b'))
	d.Settle()
	decl := buffer.Pos{Line: 2, Col: len("const ")}
	if got := s.currentFile().doc.Cursor(); got != decl {
		t.Fatalf("definition = %+v, want %+v", got, decl)
	}
	openAll(t, d, "other.go")
	other := buffer.Pos{Line: 2, Col: len("func other() string { return ")}
	s.currentFile().doc.SetCursor(other, false)
	d.Send(cmdKey('b'))
	d.Settle()
	if s.currentFile().path != "main.go" || s.currentFile().doc.Cursor() != decl {
		t.Fatalf("second definition: %q %+v", s.currentFile().path, s.currentFile().doc.Cursor())
	}
	d.Send(flatte.MenuEvent{ID: mRecentLocations})
	d.Settle()
	n := s.navigation
	if n == nil || n.kind != navigationLocations || len(n.targets) != 3 {
		t.Fatalf("recent locations = %+v", n)
	}
	// The newest first: where the caret is, the other file's use, and the
	// definition the tree left from (the first use, three lines from it,
	// is the same place to the history).
	declPlace := place{path: "main.go", line: decl.Line + 1, col: decl.Col + 1}
	otherPlace := place{path: "other.go", line: other.Line + 1, col: other.Col + 1}
	for i, want := range []place{declPlace, otherPlace, declPlace} {
		if got := n.targets[i]; got.path != want.path || got.line+1 != want.line || got.col+1 != want.col {
			t.Errorf("place %d = %+v, want %+v", i, got, want)
		}
	}
	if !strings.Contains(frameText(d.Frame()), "return Greeting") {
		t.Errorf("a location does not show its line:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != "main.go" || s.currentFile().doc.Cursor() != decl {
		t.Fatalf("the third location went to %q %+v", s.currentFile().path, s.currentFile().doc.Cursor())
	}
	declPlace.view, otherPlace.view = s.activePane().viewID, s.activePane().viewID
	if len(s.navigationBack) != 0 || !slices.EqualFunc(s.navigationForward, []place{otherPlace, declPlace}, place.same) {
		t.Fatalf("history after two steps back: back %v forward %v", s.navigationBack, s.navigationForward)
	}
	d.Send(flatte.MenuEvent{ID: mGoForward})
	d.Settle()
	if s.currentFile().path != "other.go" || s.currentFile().doc.Cursor() != other {
		t.Fatalf("forward went to %q %+v, want the other file's use", s.currentFile().path, s.currentFile().doc.Cursor())
	}
	d.Send(flatte.MenuEvent{ID: mGoForward})
	d.Settle()
	if s.currentFile().path != "main.go" || s.currentFile().doc.Cursor() != decl {
		t.Fatalf("forward again went to %q %+v", s.currentFile().path, s.currentFile().doc.Cursor())
	}
	if len(s.navigationForward) != 0 || len(s.navigationBack) != 2 {
		t.Fatalf("history at its end: back %v forward %v", s.navigationBack, s.navigationForward)
	}
}

// A new jump after going back leaves nothing to go forward to.
func TestAJumpAfterBackEndsTheForwardHistory(t *testing.T) {
	t.Parallel()
	root := navigationFixture(t)
	d := launch(t, root)
	openMain(t, d)
	waitFor(t, d, "project symbols to be ready", func(s *State) bool { return s.projectSymbols.ready })
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 5, Col: len("\treturn Greet")}, false)
	d.Send(cmdKey('b'))
	d.Settle()
	d.Send(cmdKey('['))
	d.Settle()
	if len(s.navigationForward) != 1 {
		t.Fatalf("after back: forward %v", s.navigationForward)
	}
	d.Send(flatte.MenuEvent{ID: mGoToLine})
	d.Settle()
	typeText(d, "3")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().doc.Cursor() != (buffer.Pos{Line: 2}) || len(s.navigationForward) != 0 {
		t.Fatalf("a jump after back: caret %+v, %v to go forward to", s.currentFile().doc.Cursor(), s.navigationForward)
	}
	s.navigateForward(flatte.Effects[State]{})
	if s.notice != "No location to go forward to" || s.currentFile().doc.Cursor() != (buffer.Pos{Line: 2}) {
		t.Fatalf("forward with no history: notice %q, caret %+v", s.notice, s.currentFile().doc.Cursor())
	}
}

// ⌘O opens the launcher on the project's symbols, as "#" does.
func TestGoToSymbolOpensTheLauncherOnSymbols(t *testing.T) {
	t.Parallel()
	root := navigationFixture(t)
	d := launch(t, root)
	openMain(t, d)
	waitFor(t, d, "project symbols to be ready", func(s *State) bool { return s.projectSymbols.ready })
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mGoToSymbol})
	d.Settle()
	if !s.quick.open || s.quick.query.Value != "#" || s.quick.symbolMode() != quickProjectSymbols {
		t.Fatalf("go to symbol: open %v query %q mode %v", s.quick.open, s.quick.query.Value, s.quick.symbolMode())
	}
	typeText(d, "greet")
	d.Settle()
	waitFor(t, d, "the symbols", func(s *State) bool {
		return slices.ContainsFunc(s.quick.entries, func(e quickEntry) bool { return e.kind == quickEntrySymbol && strings.HasSuffix(e.label, " greet") })
	})
}

// historyRoot is a project of two files long enough for far jumps: a
// "needle" on line 30 of b.go.
func historyRoot(t *testing.T) string {
	t.Helper()
	var a, b strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&a, "// a line %d\n", i)
		if i == 30 {
			b.WriteString("// the needle\n")
			continue
		}
		fmt.Fprintf(&b, "// b line %d\n", i)
	}
	return restoreRoot(t, map[string]string{"a.go": a.String(), "b.go": b.String()})
}

func caretAt(t *testing.T, s *State, path string, at buffer.Pos) {
	t.Helper()
	if got := s.currentFile(); got.path != path || got.doc.Cursor() != at {
		t.Fatalf("caret in %q at %+v, want %q at %+v", got.path, got.doc.Cursor(), path, at)
	}
}

var (
	altCmdLeft  = flatte.KeyEvent{Key: flatte.KeyLeft, Mod: flatte.ModSuper | flatte.ModAlt}
	altCmdRight = flatte.KeyEvent{Key: flatte.KeyRight, Mod: flatte.ModSuper | flatte.ModAlt}
)

// A Find in Files jump from one file to another is a place to come back
// to: ⌥⌘← returns to the caret's exact place, ⌥⌘→ to the hit, and the
// hits previewed on the way are not places of their own.
func TestFindInFilesJumpGoesBackAndForward(t *testing.T) {
	t.Parallel()
	d := launch(t, historyRoot(t))
	openAll(t, d, "a.go")
	s := d.State()
	for range 11 {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(key(flatte.KeyRight))
	d.Send(key(flatte.KeyRight))
	here := buffer.Pos{Line: 11, Col: 2}
	caretAt(t, s, "a.go", here)
	if len(s.navigationBack) != 0 {
		t.Fatalf("moving the caret with the arrows went into the history: %v", s.navigationBack)
	}
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, "needle")
	d.Send(key(flatte.KeyEnter)) // from the query to the results
	d.Send(key(flatte.KeyDown))  // the hit, previewed
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	hit := buffer.Pos{Line: 29, Col: len("// the ")}
	if s.focused() != PaneEditor || s.currentFile().path != "b.go" || s.currentFile().doc.Cursor().Line != hit.Line {
		t.Fatalf("the hit: focus %v, %q at %+v", s.focused(), s.currentFile().path, s.currentFile().doc.Cursor())
	}
	if want := []place{{path: "a.go", line: 12, col: 3, view: s.panes[0].viewID}}; !slices.EqualFunc(s.navigationBack, want, place.same) {
		t.Fatalf("history after the jump: %v, want %v", s.navigationBack, want)
	}
	d.Send(altCmdLeft)
	d.Settle()
	caretAt(t, s, "a.go", here)
	if top := s.panes[s.pane].scroll; here.Line < top || here.Line >= top+s.editorRows {
		t.Errorf("back left line %d out of view (top %d, %d rows)", here.Line, top, s.editorRows)
	}
	d.Send(altCmdRight)
	d.Settle()
	if s.currentFile().path != "b.go" || s.currentFile().doc.Cursor().Line != hit.Line {
		t.Fatalf("forward went to %q %+v", s.currentFile().path, s.currentFile().doc.Cursor())
	}
	d.Send(cmdKey('['))
	d.Settle()
	caretAt(t, s, "a.go", here)
	d.Send(cmdKey(']'))
	d.Settle()
	if s.currentFile().path != "b.go" {
		t.Fatalf("⌘] went to %q", s.currentFile().path)
	}
}

// Opening a file from the tree and switching tabs are navigations; so is
// a far jump within a file by a command or a click. Typing, however far
// it takes the caret, is not, and neither is undoing it.
func TestNavigationsAreRecordedAndTypingIsNot(t *testing.T) {
	t.Parallel()
	d := launch(t, historyRoot(t))
	openAll(t, d, "a.go")
	s := d.State()
	s.keepTab("a.go")
	openAll(t, d, "b.go")
	s.keepTab("b.go")
	if want := []place{{path: "a.go", line: 1, col: 1, view: s.panes[0].viewID}}; !slices.EqualFunc(s.navigationBack, want, place.same) {
		t.Fatalf("after opening b.go from the tree: %v, want %v", s.navigationBack, want)
	}
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	d.Settle()
	if s.currentFile().path != "a.go" || len(s.navigationBack) != 2 || s.navigationBack[1].path != "b.go" {
		t.Fatalf("after switching tabs: %q, history %v", s.currentFile().path, s.navigationBack)
	}
	before := len(s.navigationBack)
	typeText(d, strings.Repeat("x\n", 15))
	d.Send(cmdKey('z'))
	d.Settle()
	if len(s.navigationBack) != before {
		t.Fatalf("typing and undo went into the history: %v", s.navigationBack)
	}
	// ⌘L within the file is a navigation.
	d.Send(flatte.MenuEvent{ID: mGoToLine})
	d.Settle()
	typeText(d, "35")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.navigationBack[len(s.navigationBack)-1]; got.path != "a.go" || len(s.navigationBack) != before+1 {
		t.Fatalf("⌘L to line 35 left history %v", s.navigationBack)
	}
	// A click far from the caret is one too; a click near it is not.
	d.Send(flatte.MenuEvent{ID: mGoToLine})
	d.Settle()
	typeText(d, "1")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	body := s.editorBody
	x, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 15})
	if !ok {
		t.Fatal("line 16 is not in view")
	}
	clickXY(d, body.X+x, body.Y+y)
	if len(s.navigationBack) != before+3 || s.currentFile().doc.Cursor().Line != 15 {
		t.Fatalf("a far click: caret %+v, history %v", s.currentFile().doc.Cursor(), s.navigationBack)
	}
	clickXY(d, body.X+x, body.Y+y+1)
	if len(s.navigationBack) != before+3 || s.currentFile().doc.Cursor().Line != 16 {
		t.Fatalf("a near click: caret %+v, history %v", s.currentFile().doc.Cursor(), s.navigationBack)
	}
}

// Going back to a file whose tab was closed opens it again at the place;
// one deleted since is skipped with a notice. The mouse's back and
// forward buttons step as ⌘[ and ⌘] do.
func TestBackReopensClosedAndSkipsDeletedFiles(t *testing.T) {
	t.Parallel()
	root := historyRoot(t)
	if err := os.WriteFile(filepath.Join(root, "c.go"), []byte("// c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	s := d.State()
	for _, path := range []string{"c.go", "a.go"} {
		openAll(t, d, path)
		s.keepTab(path)
	}
	for range 20 {
		d.Send(key(flatte.KeyDown))
	}
	openAll(t, d, "b.go")
	s.keepTab("b.go")
	if len(s.navigationBack) != 2 {
		t.Fatalf("history %v", s.navigationBack)
	}
	s.closeTab("a.go", flatte.Effects[State]{})
	s.closeTab("c.go", flatte.Effects[State]{})
	if err := os.Remove(filepath.Join(root, "c.go")); err != nil {
		t.Fatal(err)
	}
	back := flatte.MouseEvent{Button: flatte.MouseBack, Action: flatte.MousePress}
	d.Send(back)
	waitFor(t, d, "a.go to open again", func(s *State) bool { return s.currentFile().path == "a.go" && s.currentFile().ready() })
	caretAt(t, s, "a.go", buffer.Pos{Line: 20})
	if s.tabIndex("a.go") < 0 {
		t.Fatal("a.go has no tab")
	}
	d.Send(back)
	d.Settle()
	if s.notice != "c.go no longer exists" || s.currentFile().path != "a.go" || len(s.navigationBack) != 0 {
		t.Fatalf("back to a deleted file: notice %q, %q, history %v", s.notice, s.currentFile().path, s.navigationBack)
	}
	d.Send(flatte.MouseEvent{Button: flatte.MouseForward, Action: flatte.MousePress})
	d.Settle()
	caretAt(t, s, "b.go", buffer.Pos{})
}

// A place in the history keeps its line as lines are added above it.
func TestHistoryPlacesMoveWithEdits(t *testing.T) {
	t.Parallel()
	d := launch(t, historyRoot(t))
	openAll(t, d, "a.go")
	s := d.State()
	in := s.activePane().viewID
	for _, line := range []string{"35", "1"} {
		d.Send(flatte.MenuEvent{ID: mGoToLine})
		d.Settle()
		typeText(d, line)
		d.Send(key(flatte.KeyEnter))
		d.Settle()
	}
	if want := []place{{path: "a.go", line: 1, col: 1, view: in}, {path: "a.go", line: 35, col: 1, view: in}}; !slices.EqualFunc(s.navigationBack, want, place.same) {
		t.Fatalf("history %v, want %v", s.navigationBack, want)
	}
	typeText(d, "\n\n\n")
	if want := []place{{path: "a.go", line: 4, col: 1, view: in}, {path: "a.go", line: 38, col: 1, view: in}}; !slices.EqualFunc(s.navigationBack, want, place.same) {
		t.Fatalf("after three lines above: history %v, want %v", s.navigationBack, want)
	}
	d.Send(cmdKey('['))
	d.Settle()
	caretAt(t, s, "a.go", buffer.Pos{Line: 37})
}

// In a split, Go Back returns to the pane a place was in, and leaves the
// other as it is; once that pane is closed, it goes where the focus is.
func TestGoBackReturnsToThePlacesPane(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": strings.Repeat("a\n", 80), "b.txt": strings.Repeat("b\n", 80)}))
	s := d.State()
	openAll(t, d, "a.txt")
	d.Send(flatte.MenuEvent{ID: mSplit})
	d.Settle()
	if len(s.panes) != 2 || s.pane != 1 {
		t.Fatalf("%d panes, pane %d", len(s.panes), s.pane)
	}
	fx := s.shared().each()[0].fx
	s.openAt(place{path: "b.txt", line: 60, col: 1}, fx)
	d.Settle()
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '1', Mod: flatte.ModSuper}) // Pane 1
	d.Settle()
	if s.pane != 0 || s.currentFile().path != "a.txt" {
		t.Fatalf("pane %d shows %s", s.pane, s.currentFile().path)
	}
	d.Send(cmdKey('['))
	d.Settle()
	if s.pane != 1 || s.currentFile().path != "b.txt" || s.currentFile().doc.Cursor().Line != 59 || s.paneTabIndex(0, "b.txt") >= 0 {
		t.Fatalf("Back: pane %d shows %s, the left pane %+v", s.pane, s.currentFile().path, s.panes[0].tabs)
	}
	d.Send(cmdKey(']'))
	d.Settle()
	if s.pane != 0 || s.currentFile().path != "a.txt" {
		t.Fatalf("Forward: pane %d shows %s", s.pane, s.currentFile().path)
	}
	for len(s.panes) > 1 {
		s.activatePane(1)
		s.closeTab(s.panes[1].shownPath(), fx)
		d.Settle()
	}
	s.navigateSteps(-1, fx)
	d.Settle()
	if s.pane != 0 || len(s.panes) != 1 || s.currentFile().path == "" {
		t.Fatalf("with the pane closed: pane %d of %d", s.pane, len(s.panes))
	}
}
