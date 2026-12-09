package app

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

// problemsFake publishes two errors and a warning for main.go, none for
// any other file.
func problemsFake() *lsptest.Server {
	fake := lsptest.New()
	fake.Diagnostics = func(u string, _ int32) []protocol.Diagnostic {
		if strings.HasSuffix(u, "/unicode.go") {
			return unicodeProblems()
		}
		if !strings.HasSuffix(u, "/main.go") {
			return nil
		}
		return []protocol.Diagnostic{
			{Range: appRange(5, 8, 5, 16), Severity: protocol.DiagnosticSeverityError, Message: protocol.String("undefined: Greeting"), Source: protocol.NewOptional("compiler")},
			{Range: appRange(2, 6, 2, 14), Severity: protocol.DiagnosticSeverityWarning, Message: protocol.String("exported const should have a comment"), Source: protocol.NewOptional("lint")},
			{Range: appRange(4, 5, 4, 10), Severity: protocol.DiagnosticSeverityError, Message: protocol.String("greet declared and not used")},
		}
	}
	return fake
}

// pressAt presses the first cell id is hit at, with mod held.
func pressAt(t *testing.T, d *flatest.Driver[State], id string, mod flatte.Mod) {
	t.Helper()
	comp := frameLayout(d)
	for y := range d.State().frameH {
		for x := range d.State().frameW {
			if target, _ := comp.HitTest(x, y); target == id {
				d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: mod})
				d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease, Mod: mod})
				d.Settle()
				return
			}
		}
	}
	t.Fatalf("%s has no hit region:\n%s", id, frameText(d.Frame()))
}

func TestProblemsWidgetCountsAndStepsThroughTheFile(t *testing.T) {
	t.Parallel()
	d := launch(t, navigationFixture(t), withLanguageServer(problemsFake()))
	f := openMain(t, d)
	waitFor(t, d, "the diagnostics", func(*State) bool { return len(f.diagnostics.items) == 3 })

	// The strip's end counts each severity it has, by its mark.
	strip := tabStripLine(t, d)
	if !strings.Contains(strip, "✕ 2") || !strings.Contains(strip, "! 1") {
		t.Fatalf("the indicator does not count 2 errors and 1 warning: %q", strip)
	}
	if strings.Contains(strip, "✓") {
		t.Fatalf("a file with problems shows the check: %q", strip)
	}

	cursor := func() buffer.Pos { return d.State().currentFile().doc.Cursor() }
	d.State().currentFile().doc.SetCursor(buffer.Pos{}, false)
	pressAt(t, d, idProblemsWidget, 0)
	if got := cursor(); got != (buffer.Pos{Line: 2, Col: 6}) {
		t.Fatalf("a click on the counts went to %+v, want the first problem (2:6)", got)
	}
	pressAt(t, d, idProblemsNext, 0)
	pressAt(t, d, idProblemsNext, 0)
	if got := cursor(); got != (buffer.Pos{Line: 5, Col: 8}) {
		t.Fatalf("two steps on went to %+v, want 5:8", got)
	}
	pressAt(t, d, idProblemsNext, 0) // past the last: around to the first
	if got := cursor(); got != (buffer.Pos{Line: 2, Col: 6}) {
		t.Fatalf("a step past the last went to %+v, want around to 2:6", got)
	}
	pressAt(t, d, idProblemsWidget, flatte.ModAlt) // ⌥: back, around the start
	if got := cursor(); got != (buffer.Pos{Line: 5, Col: 8}) {
		t.Fatalf("an ⌥-click went to %+v, want the last problem (5:8)", got)
	}
	pressAt(t, d, idProblemsPrev, 0)
	if got := cursor(); got != (buffer.Pos{Line: 4, Col: 5}) {
		t.Fatalf("the up chevron went to %+v, want 4:5", got)
	}
	// The status bar names the problem the caret is on.
	if frame := frameText(d.Frame()); !strings.Contains(frame, "greet declared and not used") {
		t.Fatalf("the status bar does not name the caret's problem:\n%s", frame)
	}
}

func TestProblemStepsByKeymap(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		preset     string
		next, prev flatte.KeyEvent
	}{
		{"", cmdKey('\''), cmdKey('\'', flatte.ModShift)},
		{"", key(flatte.KeyF2), flatte.KeyEvent{Key: flatte.KeyF2, Mod: flatte.ModShift}},
		{"intellij", key(flatte.KeyF2), flatte.KeyEvent{Key: flatte.KeyF2, Mod: flatte.ModShift}},
		{"vscode", key(flatte.KeyF8), flatte.KeyEvent{Key: flatte.KeyF8, Mod: flatte.ModShift}},
	} {
		t.Run(tc.preset+formatChord(tc.next), func(t *testing.T) {
			t.Parallel()
			d := launch(t, navigationFixture(t), withLanguageServer(problemsFake()))
			f := openMain(t, d)
			s := d.State()
			s.settings.cfg.Keymap.Preset = tc.preset
			s.resolveKeys()
			waitFor(t, d, "the diagnostics", func(*State) bool { return len(f.diagnostics.items) == 3 })
			s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 5}, false)
			d.Send(tc.next)
			if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 5, Col: 8}) {
				t.Fatalf("next went to %+v", got)
			}
			d.Send(tc.prev)
			d.Send(tc.prev)
			if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 2, Col: 6}) {
				t.Fatalf("previous twice went to %+v", got)
			}
		})
	}
}

func TestProblemsWidgetQuietStates(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic { return nil }
	d := launch(t, navigationFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the server's answer", func(*State) bool { return f.diagnostics.answered })
	if strip := tabStripLine(t, d); !strings.Contains(strip, "✓") {
		t.Fatalf("a clean file answered for shows no check: %q", strip)
	}
	if _, ok := frameLayout(d).Rects[idProblemsNext]; ok {
		t.Fatal("a clean file has steps")
	}
	d.Send(key(flatte.KeyF2))
	if got := d.State().notice; got != "No problems in this file" {
		t.Fatalf("F2 in a clean file said %q", got)
	}

	// Before the server answers: the neutral mark; with no server: nothing.
	f.diagnostics.answered = false
	if strip := tabStripLine(t, d); !strings.Contains(strip, "…") || strings.Contains(strip, "✓") {
		t.Fatalf("a file not answered for yet: %q", strip)
	}
	plain := launch(t, navigationFixture(t))
	openMain(t, plain)
	if _, ok := frameLayout(plain).Rects[idProblemsWidget]; ok {
		t.Fatal("a file no server serves shows the indicator")
	}
}

// tabStripLine is the frame's line holding the active pane's tab strip.
func tabStripLine(t *testing.T, d *flatest.Driver[State]) string {
	t.Helper()
	d.Settle()
	r, ok := frameLayout(d).Rects[idTabs]
	if !ok {
		t.Fatalf("no tab strip:\n%s", frameText(d.Frame()))
	}
	lines := strings.Split(frameText(d.Frame()), "\n")
	return lines[r.Y]
}

// problemsWithElsewhere launches with problemsFake, main.go open with its
// three problems, and the server's word on unicode.go (never opened).
func problemsWithElsewhere(t *testing.T, fake *lsptest.Server) (*flatest.Driver[State], string) {
	t.Helper()
	root := navigationFixture(t)
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the diagnostics", func(*State) bool { return len(f.diagnostics.items) == 3 })
	if err := fake.Publish(context.Background(), d.State().fileURI("unicode.go"), unicodeProblems()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, "unicode.go's problems", func(s *State) bool { return len(s.problems.elsewhere["unicode.go"]) == 1 })
	return d, root
}

// unicodeProblems is what the server says of unicode.go: an error at
// Greeting, after an emoji (UTF-16 columns), and a hint.
func unicodeProblems() []protocol.Diagnostic {
	line := `func unicode() string { s := "😀"; return Greeting }`
	at := lsp.UTF16Column(line, strings.Index(line, "Greeting"))
	return []protocol.Diagnostic{
		{Range: appRange(2, at, 2, at+8), Severity: protocol.DiagnosticSeverityError, Message: protocol.String("undefined in unicode: Greeting"), Source: protocol.NewOptional("compiler")},
		{Range: appRange(0, 0, 0, 7), Severity: protocol.DiagnosticSeverityHint, Message: protocol.String("package comment missing")},
	}
}

func TestProblemsViewListsFiltersAndJumps(t *testing.T) {
	t.Parallel()
	d, _ := problemsWithElsewhere(t, problemsFake())
	s := d.State()

	d.Send(cmdKey('m', flatte.ModShift)) // View ▸ Problems: shown, with the keyboard
	if s.hideProblems || s.focused() != PaneProblems {
		t.Fatalf("⇧⌘M: hidden %v, focus %v", s.hideProblems, s.focused())
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"PROBLEMS", "main.go", "unicode.go", "undefined: Gree", "undefined in un", "package comment", "6:9", "3:43"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the window lacks %q:\n%s", want, frame)
		}
	}
	// The rail's button counts them all, in the strongest one's color.
	if text, color := s.problemsBadge(); text != "5" || color != layout.ColorDanger {
		t.Fatalf("badge = %q %v", text, color)
	}

	// The errors' chip hides them, and shows them again.
	pressAt(t, d, problemsSevPrefix+"0", 0)
	if frame := frameText(d.Frame()); strings.Contains(frame, "undefined: Gree") || !strings.Contains(frame, "exported const") {
		t.Fatalf("errors filtered out:\n%s", frame)
	}
	pressAt(t, d, problemsSevPrefix+"0", 0)
	// Current file only: unicode.go goes.
	pressAt(t, d, idProblemsCurrent, 0)
	if frame := frameText(d.Frame()); strings.Contains(frame, "undefined in un") || !strings.Contains(frame, "undefined: Gree") {
		t.Fatalf("current file only:\n%s", frame)
	}
	pressAt(t, d, idProblemsCurrent, 0)

	// A click on unicode.go's problem opens it there, the server's UTF-16
	// column read as the line's bytes; the keyboard stays in the list.
	clickText(t, d, "undefined in un", 0, 60, flatte.MouseLeft, 1)
	waitFor(t, d, "unicode.go to open", func(s *State) bool { return s.currentFile().path == "unicode.go" && s.currentFile().ready() })
	line := s.currentFile().doc.Line(2)
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 2, Col: strings.Index(line, "Greeting")}) {
		t.Fatalf("the click went to %+v in %q", got, line)
	}
	if s.focused() != PaneProblems {
		t.Fatalf("focus went to %v", s.focused())
	}

	// The keyboard: up to main.go's last problem, Enter goes there and
	// into the editor. (unicode.go's own diagnostics have come since.)
	waitFor(t, d, "unicode.go's diagnostics", func(s *State) bool { return s.currentFile().diagnostics.answered })
	rows := s.problemRows()
	at := problemRowIndex(rows, s.problems.sel)
	for range 3 { // past unicode.go's hint and its file's row
		d.Send(key(flatte.KeyUp))
	}
	if got := problemRowIndex(rows, s.problems.sel); got != at-3 || rows[got].file {
		t.Fatalf("three rows up: %d (from %d) %+v", got, at, rows[got])
	}
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "main.go", func(s *State) bool { return s.currentFile().path == "main.go" })
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 5, Col: 8}) || s.focused() != PaneEditor {
		t.Fatalf("Enter went to %+v, focus %v", got, s.focused())
	}

	// ←/→ fold a file's problems.
	s.focus.Select(int(PaneProblems))
	s.problems.sel = "main.go"
	d.Send(key(flatte.KeyLeft))
	if frame := frameText(d.Frame()); strings.Contains(frame, "6:9") {
		t.Fatalf("main.go folded still lists its problems:\n%s", frame)
	}
	d.Send(key(flatte.KeyRight))
	if frame := frameText(d.Frame()); !strings.Contains(frame, "6:9") {
		t.Fatalf("main.go opened lists none:\n%s", frame)
	}
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneEditor {
		t.Fatalf("Escape left focus on %v", s.focused())
	}
}

func TestProblemsContextMenuRunsQuickFixes(t *testing.T) {
	t.Parallel()
	fake := problemsFake()
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		if len(params.Context.Diagnostics) != 1 || protocolMessage(params.Context.Diagnostics[0]) != "greet declared and not used" {
			return nil, nil
		}
		u := params.TextDocument.URI
		return []protocol.CommandOrCodeAction{
			&protocol.CodeAction{Title: "Rename to _", Kind: protoKind(protocol.CodeActionKindQuickFix),
				Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{u: {protoEdit(4, 5, 4, 10, "_")}}}},
			&protocol.CodeAction{Title: "Organize Imports", Kind: protoKind(protocol.CodeActionKindSourceOrganizeImports)},
		}, nil
	}
	d, _ := problemsWithElsewhere(t, fake)
	s := d.State()
	f := s.currentFile().openFile
	d.Send(cmdKey('m', flatte.ModShift))
	row := func(text string) string {
		t.Helper()
		x, y := textPos(t, d, text, 0, 0, 60)
		target, _ := frameLayout(d).HitTest(x, y)
		return target
	}

	// Before the problem is picked: the editor's list at it.
	target := row("greet declared")
	if got := labels(s, target); !slices.Contains(got, "Show Quick Fixes…") || !slices.Contains(got, "Go to Problem") || !slices.Contains(got, "Copy Message") {
		t.Fatalf("menu = %v", got)
	}
	// A file no tab has: no fixes to ask about.
	if got := labels(s, row("undefined in un")); slices.Contains(got, "Show Quick Fixes…") {
		t.Fatalf("a closed file's problem offers fixes: %v", got)
	}

	// Picked, its fixes are asked and listed (no source actions); one
	// applies through the server's edit.
	clickText(t, d, "greet declared", 0, 60, flatte.MouseLeft, 1)
	waitFor(t, d, "the fixes", func(s *State) bool { return len(s.problems.fixes.actions) == 1 })
	if got := labels(s, row("greet declared")); slices.Contains(got, "Organize Imports") || slices.Contains(got, "Show Quick Fixes…") {
		t.Fatalf("the picked problem's menu = %v", got)
	}
	pick(t, d, row("greet declared"), "Rename to _")
	if got := f.doc.Line(4); got != "func _() string {" {
		t.Fatalf("after the fix: %q", got)
	}
	pick(t, d, row("undefined: Gree"), "Copy Message")
}

// A server that reports every file's diagnostics when asked is asked as
// the window opens and after a save: files never opened are listed.
func TestProblemsPullWorkspaceDiagnostics(t *testing.T) {
	t.Parallel()
	fake := problemsFake()
	asked := make(chan struct{}, 8)
	var otherURI string
	fake.WorkspaceDiagnostics = func(context.Context) (map[string][]protocol.Diagnostic, error) {
		asked <- struct{}{}
		return map[string][]protocol.Diagnostic{otherURI: {{Range: appRange(2, 0, 2, 4), Severity: protocol.DiagnosticSeverityWarning, Message: protocol.String("pulled for other.go")}}}, nil
	}
	root := navigationFixture(t)
	otherURI = string(uri.File(filepath.Join(root, "other.go")))
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the diagnostics", func(*State) bool { return len(f.diagnostics.items) == 3 })
	d.Send(cmdKey('m', flatte.ModShift))
	waitFor(t, d, "other.go's pulled problems", func(s *State) bool { return len(s.problems.elsewhere["other.go"]) == 1 })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "other.go") || !strings.Contains(frame, "pulled for") {
		t.Fatalf("the window does not list the pulled file:\n%s", frame)
	}
	testwait.Recv(t, asked, "the first ask")
	d.State().focus.Select(int(PaneEditor))
	typeText(d, " ")
	d.Send(cmdKey('s'))
	waitFor(t, d, "the save", func(*State) bool { return !f.doc.Dirty() })
	waitFor(t, d, "an ask after the save", func(*State) bool { return len(asked) > 0 })
}

// Who found a problem keeps their own: a server's publish, its pulled
// report and a linter replace only theirs.
func TestDiagnosticsKeepEachOrigin(t *testing.T) {
	t.Parallel()
	text := buffer.New([]string{"a", "b", "c"})
	at := func(line uint32, msg string) lsp.Diagnostic {
		return lsp.Diagnostic{Range: lsp.Range{Start: lsp.Position{Line: line}, End: lsp.Position{Line: line, Character: 1}}, Severity: lsp.SeverityWarning, Message: msg}
	}
	var d diagnostics
	d.set([]lsp.Diagnostic{at(1, "pushed")}, text, 1)
	d.setFrom("/pull", []lsp.Diagnostic{at(0, "pulled")}, text, 1)
	d.setFrom("golangci-lint", []lsp.Diagnostic{at(2, "linted")}, text, 1)
	d.set(nil, text, 2)
	if len(d.items) != 2 || d.items[0].message != "pulled" || d.items[1].message != "linted" || d.items[1].origin != "golangci-lint" {
		t.Fatalf("after an empty publish: %+v", d.items)
	}
	d.setFrom("/pull", []lsp.Diagnostic{at(1, "pulled again")}, text, 2)
	if len(d.items) != 2 || d.items[0].message != "pulled again" || d.items[1].message != "linted" {
		t.Fatalf("after a pull: %+v", d.items)
	}
}
