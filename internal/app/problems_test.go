package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lint"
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
	d.Resize(160, 70) // room for the wrapped rows under Files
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
	if !s.toolOn(toolProblems) || s.focused() != PaneProblems {
		t.Fatalf("⇧⌘M: hidden %v, focus %v", !s.toolOn(toolProblems), s.focused())
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"PROBLEMS", "main.go", "unicode.go", "greet declared", "undefined in", "package comment", "6:9", "3:43"} {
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
	if frame := frameText(d.Frame()); strings.Contains(frame, "greet declared") || !strings.Contains(frame, "exported const") {
		t.Fatalf("errors filtered out:\n%s", frame)
	}
	pressAt(t, d, problemsSevPrefix+"0", 0)
	// Current file only: unicode.go goes.
	pressAt(t, d, idProblemsCurrent, 0)
	if frame := frameText(d.Frame()); strings.Contains(frame, "undefined in") || !strings.Contains(frame, "greet declared") {
		t.Fatalf("current file only:\n%s", frame)
	}
	pressAt(t, d, idProblemsCurrent, 0)

	// A click on unicode.go's problem opens it there, the server's UTF-16
	// column read as the line's bytes; the keyboard stays in the list.
	clickText(t, d, "undefined in", 0, 60, flatte.MouseLeft, 1)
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
	if got := labels(s, row("undefined in")); slices.Contains(got, "Show Quick Fixes…") {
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
	pick(t, d, row("greet declared"), "Copy Message")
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
	d.Resize(160, 70)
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

// withLint runs linters through run (a recorded report).
func withLint(run lint.Runner) testOption {
	return func(d *deps) { d.lint = run }
}

// A linter on save runs after a Go file is saved; what it finds joins the
// server's in the open file and the window, a file opened later gets its
// own, and Run Linters runs one set to run when asked.
func TestLintersJoinTheProblems(t *testing.T) {
	t.Parallel()
	var runs atomic.Int32
	var report atomic.Value
	report.Store(`{"Issues":[]}`)
	run := func(_ context.Context, dir, program string, args ...string) ([]byte, error) {
		if program != "golangci-lint" {
			return nil, fmt.Errorf("ran %s", program)
		}
		runs.Add(1)
		return []byte(report.Load().(string)), nil
	}
	d := launch(t, navigationFixture(t), withLanguageServer(problemsFake()), withLint(run))
	d.Resize(160, 70)
	s := d.State()
	s.settings.cfg.Linters.GolangciLint = config.LintOnSave
	f := openMain(t, d)
	waitFor(t, d, "the diagnostics", func(*State) bool { return len(f.diagnostics.items) == 3 })

	report.Store(`{"Issues":[
		{"FromLinter":"revive","Text":"exported const Greeting should have comment","Pos":{"Filename":"main.go","Line":3,"Column":7}},
		{"FromLinter":"unused","Text":"func other is unused","Severity":"error","Pos":{"Filename":"other.go","Line":3,"Column":6}}]}`)
	typeText(d, " ")
	d.Send(cmdKey('s'))
	waitFor(t, d, "the linter's findings", func(*State) bool { return len(f.diagnostics.items) == 4 })
	if runs.Load() != 1 {
		t.Fatalf("ran %d times", runs.Load())
	}
	i := slices.IndexFunc(f.diagnostics.line(2), func(d diagnostic) bool { return d.origin != "" })
	if i < 0 {
		t.Fatalf("no lint item on line 3: %+v", f.diagnostics.items)
	}
	if lintItem := f.diagnostics.line(2)[i]; lintItem.source != "revive" || lintItem.origin != lintOrigin("golangci-lint") || lintItem.from != 6 {
		t.Fatalf("the lint item = %+v", lintItem)
	}
	if strip := tabStripLine(t, d); !strings.Contains(strip, "! 2") {
		t.Fatalf("the indicator does not count the lint warning: %q", strip)
	}
	d.Send(cmdKey('m', flatte.ModShift))
	if frame := frameText(d.Frame()); !strings.Contains(frame, "other.go") || !strings.Contains(frame, "func other is") {
		t.Fatalf("the window lacks other.go's finding:\n%s", frame)
	}
	// Opened, other.go shows it in the code before any server answers.
	openAll(t, d, "other.go")
	other := s.files["other.go"]
	if item, ok := other.diagnostics.at(2, 0); !ok || item.message != "func other is unused" || item.severity != lsp.SeverityError {
		t.Fatalf("other.go's seeded problems = %+v", other.diagnostics.items)
	}

	// A server's publish replaces its own, not the linter's.
	s.openTab("main.go", true, flatte.Effects[State]{})
	s.focus.Select(int(PaneEditor))
	before := f.lspVersion
	typeText(d, "x")
	waitFor(t, d, "the next publish", func(*State) bool { return f.lspVersion > before && f.diagnostics.version == f.lspVersion })
	if got := len(f.diagnostics.items); got != 4 {
		t.Fatalf("main.go after another publish: %+v", f.diagnostics.items)
	}

	// When asked: the header's action runs it; a missing one says how to
	// install it.
	s.settings.cfg.Linters.GolangciLint = config.LintAsked
	report.Store(`{"Issues":[]}`)
	pressAt(t, d, idProblemsLint, 0)
	waitFor(t, d, "the second run", func(*State) bool { return runs.Load() == 2 && len(f.diagnostics.items) == 3 })
	if _, ok := s.problems.elsewhere["other.go"][lintOrigin("golangci-lint")]; ok {
		t.Fatal("a clean run keeps the last one's findings")
	}
}

func TestLinterNotInstalled(t *testing.T) {
	t.Parallel()
	d := launch(t, navigationFixture(t), withLint(func(context.Context, string, string, ...string) ([]byte, error) {
		return nil, fmt.Errorf("golangci-lint: %w", lint.ErrNotInstalled)
	}))
	s := d.State()
	s.settings.cfg.Linters.GolangciLint = config.LintAsked
	d.Send(flatte.MenuEvent{ID: mRunLinters})
	waitFor(t, d, "the notice", func(s *State) bool { return strings.Contains(s.notice, "not installed") })
	if !strings.Contains(s.notice, "brew install golangci-lint") {
		t.Fatalf("notice = %q", s.notice)
	}
	s.settings.cfg.Linters.GolangciLint = ""
	d.Send(flatte.MenuEvent{ID: mRunLinters})
	if !strings.Contains(s.notice, "No linter is on") {
		t.Fatalf("notice = %q", s.notice)
	}
}

// Settings ▸ Languages has a choice per linter: off, on save, when asked.
func TestLinterSettings(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	fx := flatte.Effects[State]{}
	key := keyLinterPrefix + "ruff"
	s.settingsClick(flatte.MouseEvent{Target: setPrefix + key, Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
	s.settingsClick(flatte.MouseEvent{Target: setPrefix + key + ":1", Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
	if s.settings.cfg.Linters.Ruff != config.LintOnSave {
		t.Fatalf("ruff = %q", s.settings.cfg.Linters.Ruff)
	}
	_, rest := s.moreSettings()
	found := 0
	for _, d := range rest {
		if strings.HasPrefix(d.key, keyLinterPrefix) {
			found++
			if d.group != "languages" || d.section != "Linters" {
				t.Errorf("%s is in %s ▸ %s", d.key, d.group, d.section)
			}
			if d.key == key && (!d.changed || !d.matches("lint python")) {
				t.Errorf("ruff's row: changed %v, found by its words %v", d.changed, d.matches("lint python"))
			}
		}
	}
	if found != len(lint.Linters) {
		t.Fatalf("%d linter rows, want %d", found, len(lint.Linters))
	}
}

// A problem's message wraps, up to three lines, rather than being cut,
// at the side's default width and narrower; its place stays on its first
// line, who said it under it.
func TestProblemRowsWrapTheMessage(t *testing.T) {
	t.Parallel()
	for _, width := range []int{160, 110} {
		d, _ := problemsWithElsewhere(t, problemsFake())
		d.Resize(width, 70)
		d.Send(cmdKey('m', flatte.ModShift))
		frame := frameText(d.Frame())
		lines := strings.Split(frame, "\n")
		at := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "3:7") }) // the row's first line, with its position
		if at < 0 {
			t.Fatalf("width %d: no row:\n%s", width, frame)
		}
		if strings.Contains(lines[at], "…") {
			t.Errorf("width %d: first line %q", width, lines[at])
		}
		rest := strings.Join(lines[at:at+4], " ")
		for _, w := range []string{"const", "should", "lint"} { // a long message shows its end, never a cut start
			if !strings.Contains(rest, w) {
				t.Errorf("width %d: the row lacks %q: %q", width, w, rest)
			}
		}
	}
}

// The rail's count is worked out once per change, not per frame.
func TestProblemsMemo(t *testing.T) {
	t.Parallel()
	d, _ := problemsWithElsewhere(t, problemsFake())
	s := d.State()
	d.Send(flatte.MouseEvent{X: 1, Y: 1, Action: flatte.MouseMotion}) // a Handle after the publishes' folds
	m := s.problems.memo
	if m == nil || m.sig != s.problemsSignature() || m.counts[0] != 3 {
		t.Fatalf("memo = %+v", m)
	}
	d.Send(flatte.MouseEvent{X: 1, Y: 1, Action: flatte.MouseMotion})
	if s.problems.memo != m {
		t.Fatal("an event that changed nothing rebuilt the memo")
	}
	s.problems.found("x.go", "test", []lsp.Diagnostic{{Severity: lsp.SeverityError, Message: "new"}})
	if got := s.problemsTotal(); got[0] != 4 {
		t.Fatalf("a stale memo was read: %v", got)
	}
	d.Send(flatte.MouseEvent{X: 1, Y: 1, Action: flatte.MouseMotion})
	if s.problems.memo == m || s.problems.memo.counts[0] != 4 {
		t.Fatal("the memo did not follow the change")
	}
}

// Shown when a server becomes ready, the window asks it for every file's
// diagnostics then.
func TestProblemsPullWhenServerReady(t *testing.T) {
	t.Parallel()
	fake := problemsFake()
	fake.WorkspaceDiagnostics = func(context.Context) (map[string][]protocol.Diagnostic, error) {
		return map[string][]protocol.Diagnostic{}, nil
	}
	d := launch(t, navigationFixture(t), withLanguageServer(fake))
	d.State().setTool(toolProblems, true)
	openMain(t, d)
	waitFor(t, d, "the ask", func(*State) bool { return len(fake.Messages(protocol.MethodWorkspaceDiagnostic)) == 1 })
}

// A long list of rows of one to three lines (and a source line or not)
// scrolls exactly: the selection always whole in view, pages by the view's
// height, the wheel moves by lines, and the content is the rows' height.
func TestProblemsListScrollsRowsOfManyHeights(t *testing.T) {
	t.Parallel()
	d := launch(t, navigationFixture(t))
	d.Resize(160, 40)
	s := d.State()
	messages := []string{"short", "a message that takes two lines here", strings.Repeat("a long message that wraps ", 6)}
	for f := range 8 {
		var items []lsp.Diagnostic
		for i := range 7 {
			item := lsp.Diagnostic{Range: lsp.Range{Start: lsp.Position{Line: uint32(i)}}, Severity: lsp.SeverityWarning, Message: fmt.Sprintf("%d %s", i, messages[(f+i)%3])}
			if i%2 == 0 {
				item.Source = "vet"
			}
			items = append(items, item)
		}
		s.problems.found(fmt.Sprintf("pkg%d/file.go", f), "test", items)
	}
	s.setTool(toolProblems, true)
	s.focus.Select(int(PaneProblems))
	d.Settle()
	frameText(d.Frame())
	rows := s.problemRows()
	if len(rows) != 64 {
		t.Fatalf("%d rows", len(rows))
	}

	// exact checks what was drawn against the heights the list keeps: each
	// row's, the content's, and that the selection is whole in view.
	exact := func(what string) {
		t.Helper()
		frameText(d.Frame()) // a frame and its layout
		frame := frameLayout(d)
		view, content := frame.Rects[idProblemsView], frame.Rects[idProblemsContent]
		lines := s.problemLines(rows)
		if got, want := float64(content.H), lines.total(len(rows)); got != want {
			t.Fatalf("%s: content %v lines, rows %v", what, got, want)
		}
		drawn := 0
		for i := range rows {
			r, ok := frame.Rects[problemsRowPrefix+strconv.Itoa(i)]
			if !ok {
				continue
			}
			drawn++
			if _, h := lines.rowSpan(i); float64(r.H) != h {
				t.Fatalf("%s: row %d drawn %d lines, kept %v", what, i, r.H, h)
			}
		}
		if drawn == 0 {
			t.Fatalf("%s: no row drawn", what)
		}
		i := problemRowIndex(rows, s.problems.sel)
		r, ok := frame.Rects[problemsRowPrefix+strconv.Itoa(i)]
		if !ok || r.Y < view.Y || r.Y+r.H > view.Y+view.H {
			t.Fatalf("%s: row %d at %+v, view %+v:\n%s", what, i, r, view, frameText(d.Frame()))
		}
	}
	s.problems.sel = rows[0].key
	exact("the start")
	for step := range len(rows) - 1 {
		d.Send(key(flatte.KeyDown))
		exact(fmt.Sprintf("down %d", step+1))
	}
	d.Send(key(flatte.KeyHome))
	exact("Home")
	if s.problems.scroll.at != 0 {
		t.Fatalf("Home left the list at %v", s.problems.scroll.at)
	}
	for range 3 {
		before := problemRowIndex(rows, s.problems.sel)
		d.Send(key(flatte.KeyPageDown))
		exact("PageDown")
		after := problemRowIndex(rows, s.problems.sel)
		lines := s.problemLines(rows)
		from, h := lines.rowSpan(before)
		to, _ := lines.rowSpan(after)
		if to-from > lines.view || to-from < lines.view-h-4 {
			t.Fatalf("PageDown moved %v lines (row %d to %d), the view is %v", to-from, before, after, lines.view)
		}
	}
	d.Send(key(flatte.KeyEnd))
	exact("End")
	kinds := map[float64]bool{}
	for _, h := range s.problems.heights {
		kinds[h] = true
	}
	if len(kinds) < 4 { // a file's row, and problems of 1 to 3 lines with or without a source
		t.Fatalf("the rows are not of many heights: %v", kinds)
	}
	d.Send(key(flatte.KeyPageUp))
	exact("PageUp")

	// The wheel moves the list by lines, never past its end.
	d.Send(key(flatte.KeyHome))
	exact("Home again")
	view := frameLayout(d).Rects[idProblemsView]
	for range 5 {
		at := s.problems.scroll.at
		d.Send(flatte.MouseEvent{X: view.X + 2, Y: view.Y + 2, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
		d.Settle()
		if s.problems.scroll.at <= at {
			t.Fatalf("the wheel did not move the list: %v", s.problems.scroll.at)
		}
	}
	for range 200 {
		d.Send(flatte.MouseEvent{X: view.X + 2, Y: view.Y + 2, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	d.Settle()
	frameText(d.Frame())
	if end := s.problemLines(rows).total(len(rows)) - float64(view.H); s.problems.scroll.at != end {
		t.Fatalf("the wheel stopped at %v, the end is %v", s.problems.scroll.at, end)
	}
}

// A problem's text begins at its start; the end is kept where that is what
// tells, and what is left out is said.
func TestProblemBrief(t *testing.T) {
	t.Parallel()
	props := "Property 'onPick' does not exist on type '{ $: ComponentInternalInstance; $data: {}; $props: { name: string; active?: boolean }; $options: ComponentOptionsBase<any, any> }'."
	for _, c := range []struct {
		message string
		room    int
		want    string
	}{
		{"undefined:  x", 24, "undefined: x"},
		{props, 70, "Property 'onPick' does not exist on type '{ $: ComponentInternalInsta…"},
		{"Type 'string' is not assignable to type 'number'.\n  Types of property 'id' are incompatible.\n    Type 'string' is not assignable to type 'Id'.", 100,
			"Type 'string' is not assignable to type 'number'. … Type 'string' is not assignable to type 'Id'."},
		{"cannot use newReader(source, options) (value of type *reader) as io.ReadCloser value in assignment: missing method Close", 80,
			"cannot use newReader(source, options) (value of type… missing method Close"},
		{"can't load this: no such file", 20, "can't… no such file"},
		{"short: " + strings.Repeat("an end longer than the room ", 4), 40, "short: an end longer than the room an…"},
	} {
		if got := problemBrief(c.message, c.room); got != c.want {
			t.Errorf("%d: %q, want %q", c.room, got, c.want)
		}
	}
}

// The check says that there are no problems in the text as it is: while the
// server has not answered for what was typed, the widget says so.
func TestNoCheckForTextTheServerHasNotSeen(t *testing.T) {
	t.Parallel()
	fake, hangs := lsptest.New(), make(chan struct{})
	fake.Diagnostics = func(_ string, version int32) []protocol.Diagnostic {
		if version > 1 { // it hangs at the first change
			<-hangs
		}
		return nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	d.Resize(160, 40)
	f := openMain(t, d)
	s := d.State()
	waitFor(t, d, "the first word", func(*State) bool { return f.diagnostics.answered })
	tip := func() string {
		return s.paneView(s.pane).problemsWidget()[0].(layout.Row).Tooltip
	}
	typeText(d, "x")
	s.stopLanguageTokens() // a request would be waited for
	if got := tip(); got != "No problems" {
		t.Fatalf("it blinks at each key: %q", got)
	}
	d.Advance(unheardAfter + 1)
	if got := tip(); got != "Analyzing…" {
		t.Fatalf("%q of text that the server has not seen", got)
	}
	close(hangs)
	waitFor(t, d, "the check again", func(*State) bool { return tip() == "No problems" })
}
