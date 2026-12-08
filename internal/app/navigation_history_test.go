package app

import (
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
	// The newest first: where the caret is, the other file's use, the first use.
	declPlace := place{path: "main.go", line: decl.Line + 1, col: decl.Col + 1}
	otherPlace := place{path: "other.go", line: other.Line + 1, col: other.Col + 1}
	usePlace := place{path: "main.go", line: use.Line + 1, col: use.Col + 1}
	for i, want := range []place{declPlace, otherPlace, usePlace} {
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
	if s.currentFile().path != "main.go" || s.currentFile().doc.Cursor() != use {
		t.Fatalf("the third location went to %q %+v", s.currentFile().path, s.currentFile().doc.Cursor())
	}
	if len(s.navigationBack) != 0 || !slices.Equal(s.navigationForward, []place{otherPlace, declPlace}) {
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
