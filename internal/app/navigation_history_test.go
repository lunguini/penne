package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

func TestParseLineQuery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text      string
		line, col int
		ok        bool
	}{
		{"12", 12, 0, true},
		{" 7 ", 7, 0, true},
		{"12:34", 12, 34, true},
		{"12.34", 12, 34, true},
		{"0", 1, 0, true},
		{"99", 30, 0, true}, // past the end: the last line
		{"", 0, 0, false},
		{"abc", 0, 0, false},
		{"1:x", 0, 0, false},
		{"12:", 0, 0, false},
		{"1:2:3", 0, 0, false},
		{"-3", 0, 0, false},
		{"99999999999999999999", 0, 0, false},
	} {
		if line, col, ok := parseLineQuery(tc.text, 30); line != tc.line || col != tc.col || ok != tc.ok {
			t.Errorf("parseLineQuery(%q) = %d, %d, %v, want %d, %d, %v", tc.text, line, col, ok, tc.line, tc.col, tc.ok)
		}
	}
}

// ⌘L asks for a line, shows the one it names, and goes there as a jump.
func TestGoToLineJumpsAndGoesBack(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	origin := s.currentFile().doc.Cursor()
	d.Send(flatte.MenuEvent{ID: mGoToLine})
	d.Settle()
	if s.activeOverlay() != overlayPrompt {
		t.Fatalf("⌘L opened overlay %v", s.activeOverlay())
	}
	if hint := s.promptHint(); hint != "Line 1 of 7" {
		t.Errorf("the hint before typing = %q", hint)
	}
	typeText(d, "5:6")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "func main() {") {
		t.Errorf("the prompt does not show the line it names:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.activeOverlay() != overlayNone {
		t.Fatalf("Enter left overlay %v open", s.activeOverlay())
	}
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 4, Col: 5}) {
		t.Fatalf("5:6 put the caret at %+v", got)
	}
	// A column past the line's end is its last character.
	d.Send(flatte.MenuEvent{ID: mGoToLine})
	d.Settle()
	typeText(d, "6:99")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 5, Col: len("\tfmt.Println(\"hello, penne\")")}) {
		t.Fatalf("6:99 put the caret at %+v", got)
	}
	d.Send(cmdKey('['))
	d.Settle()
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 4, Col: 5}) {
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

// An entry that names no line keeps the caret and says so.
func TestGoToLineRefusesWhatIsNoLine(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mGoToLine})
	d.Settle()
	typeText(d, "main")
	d.Settle()
	if hint := s.promptHint(); hint != "A line number, or line:column" {
		t.Errorf("hint for %q = %q", s.prompt.query.Value, hint)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.activeOverlay() != overlayNone || s.notice == "" || s.currentFile().doc.Cursor() != (buffer.Pos{}) {
		t.Fatalf("overlay %v, notice %q, caret %+v", s.activeOverlay(), s.notice, s.currentFile().doc.Cursor())
	}
	// Escape closes the prompt and keeps the key from the editor.
	d.Send(flatte.MenuEvent{ID: mGoToLine})
	d.Settle()
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.activeOverlay() != overlayNone || s.focused() != PaneEditor {
		t.Fatalf("escape left overlay %v, focus %v", s.activeOverlay(), s.focused())
	}
}

// ⌘E lists the recent files with the one before this one chosen, and
// opens the one chosen for keeps.
func TestRecentFilesSwitchesToTheFileBefore(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	openAll(t, d, "cmd/demo/main.go")
	if !slices.Equal(s.recent, []string{"cmd/demo/main.go", "README.md"}) {
		t.Fatalf("recent files = %v", s.recent)
	}
	d.Send(flatte.MenuEvent{ID: mRecentFiles})
	d.Settle()
	n := s.navigation
	if n == nil || n.kind != navigationFiles || n.cursor != 1 || len(n.targets) != 2 {
		t.Fatalf("recent files popup = %+v", n)
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "RECENT FILES · 2") || !strings.Contains(frame, "main.go") || !strings.Contains(frame, "README.md") {
		t.Errorf("the popup does not list the files:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.navigation != nil || s.currentFile().path != "README.md" {
		t.Fatalf("Enter left %v and shows %q", s.navigation, s.currentFile().path)
	}
	if i := s.tabIndex("README.md"); i < 0 || s.activeTabs()[i].preview {
		t.Fatalf("README.md is not a kept tab: %+v", s.activeTabs())
	}
	// A press elsewhere closes the list.
	d.Send(flatte.MenuEvent{ID: mRecentFiles})
	d.Settle()
	if s.navigation == nil {
		t.Fatal("the list did not open again")
	}
	s.closeNavigation()
	if s.navigation != nil {
		t.Fatal("the list did not close")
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
	if n == nil || n.kind != navigationLocations || len(n.places) != 3 {
		t.Fatalf("recent locations = %+v", n)
	}
	// The newest first: where the caret is, the other file's use, the first use.
	declPlace := place{path: "main.go", line: decl.Line + 1, col: decl.Col + 1}
	otherPlace := place{path: "other.go", line: other.Line + 1, col: other.Col + 1}
	usePlace := place{path: "main.go", line: use.Line + 1, col: use.Col + 1}
	for i, want := range []place{declPlace, otherPlace, usePlace} {
		if got := n.places[i]; got.path != want.path || got.line != want.line || got.col != want.col {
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
