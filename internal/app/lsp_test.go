package app

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/syntax"
)

// languageFixture is a workspace with one Go file that means something.
func languageFixture(t *testing.T) string {
	t.Helper()
	return restoreRoot(t, map[string]string{
		"go.mod":    "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go":   "package main\nconst Greeting = \"hello\"\n\nfunc greet(name string) string {\n\treturn Greeting + \", \" + name\n}\n",
		"notes.txt": "plain text\n",
	})
}

// openMain opens main.go and returns its file.
func openMain(t *testing.T, d *flatest.Driver[State]) *openFile {
	t.Helper()
	openAll(t, d, "main.go")
	f := d.State().currentFile().openFile
	if !f.ready() {
		t.Fatalf("main.go did not open: %v", f.err)
	}
	return f
}

func TestLanguageServerDiagnosticsFollowTheText(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)

	// didOpen carries the file's text; the server's diagnostics land on it.
	open := fake.WaitFor(t, "textDocument/didOpen", 1)
	if !strings.Contains(string(open.Params), `"languageId":"go"`) || !strings.Contains(string(open.Params), `Greeting`) {
		t.Fatalf("didOpen = %s", open.Params)
	}
	waitFor(t, d, "diagnostics", func(s *State) bool { return len(s.currentFile().diagnostics.items) == 1 })
	item := f.diagnostics.items[0]
	if item.line != 1 || item.from != 0 || item.to != 3 || item.severity != lsp.SeverityError || item.message != "undefined: name" {
		t.Fatalf("diagnostic = %+v", item)
	}
	if f.lspVersion != 1 {
		t.Fatalf("lsp version = %d", f.lspVersion)
	}

	// Typing changes the text: the server hears of version 2 as one change
	// from version 1, and its diagnostics for 2 replace the old ones.
	d.State().currentFile().doc.SetCursor(at(4, 1), false)
	typeText(d, "x")
	d.Settle()
	change := fake.WaitFor(t, "textDocument/didChange", 1)
	if !strings.Contains(string(change.Params), `"version":2`) || !strings.Contains(string(change.Params), `"text":"x"`) {
		t.Fatalf("didChange = %s", change.Params)
	}
	waitFor(t, d, "version 2 diagnostics", func(s *State) bool { return s.currentFile().diagnostics.version == 2 })

	// Diagnostics of a version since typed are dropped.
	s := d.State()
	s.languageDiagnostics(s.servingService(f), lsp.Diagnostics{URI: s.fileURI(f.path), Version: int32Pointer(1), Items: []lsp.Diagnostic{{Range: lsp.Range{}, Severity: lsp.SeverityError, Message: "stale"}}})
	if len(f.diagnostics.items) != 1 || f.diagnostics.items[0].message == "stale" {
		t.Fatalf("a stale publish was applied: %+v", f.diagnostics.items)
	}

	// The frame shows it, with the caret on its line: a mark in the gutter and the count in the status bar.
	d.State().currentFile().doc.SetCursor(at(1, 2), false)
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "●") || !strings.Contains(frame, "1 error") || !strings.Contains(frame, "undefined: name") {
		t.Fatalf("frame lacks the mark, the count or the message:\n%s", frame)
	}
}

// visible is the lines [first, end) the current pane shows.
func visible(s *State) (int, int) { return s.tokenLines(s.paneView(s.pane)) }

func at(line, col int) buffer.Pos { return buffer.Pos{Line: line, Col: col} }

func int32Pointer(v int32) *int32 { return &v }

func TestLanguageServerSemanticTokensRefineTheView(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the document's diagnostics", func(s *State) bool { return s.currentFile().diagnostics.version == 1 })
	if len(f.tokens.line(1)) != 0 {
		t.Fatalf("tokens before the request: %+v", f.tokens.line(1))
	}

	// After the delay, the visible range is asked for; tree-sitter's spans
	// stay, and the server's kinds win where it has them.
	d.Advance(tokensDelay + 1)
	d.Settle()
	fake.WaitFor(t, "textDocument/semanticTokens/range", 1)
	spans := f.tokens.line(1)
	if len(spans) != 2 || spans[0].Kind != syntax.KindConstant || spans[0].Start != 0 || spans[0].End != 3 || spans[1].Kind != syntax.KindParameter {
		t.Fatalf("tokens = %+v", spans)
	}
	if _, ok := f.tokens.uncovered(visible(d.State())); ok {
		t.Fatalf("the visible range is still wanted")
	}

	// An edit drops the edited line's tokens and coverage, and asks again.
	d.State().currentFile().doc.SetCursor(at(1, 0), false)
	typeText(d, "x")
	d.Settle()
	if len(f.tokens.line(1)) != 0 {
		t.Fatalf("tokens on the edited line stayed: %+v", f.tokens.line(1))
	}
	if _, ok := f.tokens.uncovered(visible(d.State())); !ok {
		t.Fatal("the edited line is not wanted again")
	}
	d.Advance(tokensDelay + 1)
	d.Settle()
	fake.WaitFor(t, "textDocument/semanticTokens/range", 2)
	waitFor(t, d, "the new tokens", func(s *State) bool { return len(s.currentFile().tokens.line(1)) == 2 })
	if f.tokens.version != f.lspVersion {
		t.Fatalf("tokens are for version %d, the text is %d", f.tokens.version, f.lspVersion)
	}
}

func TestLanguageServerClosesWhatNoTabShows(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the document's diagnostics", func(s *State) bool { return s.currentFile().diagnostics.version == 1 })

	// Opening the text file closes nothing; closing the Go tab does, and
	// what the server said goes with it.
	d.Send(cmdKey('w'))
	d.Settle()
	fake.WaitFor(t, "textDocument/didClose", 1)
	if _, open := d.State().servers.docs["main.go"]; open || f.lspVersion != 0 || len(f.diagnostics.items) != 0 {
		t.Fatalf("the closed file still has a server's view: open=%v version=%d diagnostics=%d", open, f.lspVersion, len(f.diagnostics.items))
	}

	// Opened again, it is a fresh document to the server.
	openAll(t, d, "main.go")
	d.Settle()
	fake.WaitFor(t, "textDocument/didOpen", 2)
	if !strings.Contains(string(fake.Messages("textDocument/didOpen")[1].Params), `"version":1`) {
		t.Fatal("the reopened document was not opened at version 1")
	}
}

func TestLanguageServerSaysAMissingServerOnce(t *testing.T) {
	t.Parallel()
	d := launch(t, languageFixture(t), func(dd *deps) {
		dd.lspServer = func(string) (lsp.Server, bool) { return lsp.Server{Command: "no-such-server"}, true }
		dd.lspFind = func(string) (string, bool) { return "", false }
	})
	f := openMain(t, d)
	s := d.State()
	if !s.servers.missing["go"] || len(s.servers.services) != 0 || f.lspVersion != 0 {
		t.Fatalf("missing=%v services=%d version=%d", s.servers.missing, len(s.servers.services), f.lspVersion)
	}
	if !strings.Contains(s.notice, "no-such-server") {
		t.Fatalf("notice = %q", s.notice)
	}
	// Another Go file, another event: the notice is not said again.
	s.notice = ""
	openAll(t, d, "main.go")
	d.Send(key(flatte.KeyDown))
	d.Settle()
	if s.notice != "" {
		t.Fatalf("the missing server was said again: %q", s.notice)
	}
	if len(d.State().servers.services) != 0 {
		t.Fatal("a service was started without a program")
	}
}

func TestLanguageServerFailureCanRetryAfterWorkspaceSwitch(t *testing.T) {
	t.Parallel()
	s := testState(t, languageFixture(t))
	failed := serviceKey{root: s.rootAbs(), lang: "go"}
	s.servers.failed = map[serviceKey]bool{failed: true}

	s.cancelLanguageServers() // switchWorkspace uses this to forget the old root

	if s.servers.failed[failed] {
		t.Fatal("a server failure from the previous workspace still prevents retry")
	}
}

func TestLanguageServerRestartsAfterACrash(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the document's diagnostics", func(s *State) bool { return s.currentFile().diagnostics.version == 1 })

	fake.Crash()
	waitFor(t, d, "the restarted server", func(s *State) bool { return len(s.currentFile().diagnostics.items) == 1 && fake.Starts() == 2 })
	fake.WaitFor(t, "textDocument/didOpen", 2)
	if f.lspVersion != 1 || len(f.diagnostics.items) != 1 {
		t.Fatalf("after the restart: version %d, diagnostics %+v", f.lspVersion, f.diagnostics.items)
	}
}

func TestLanguageServerStopsOnExit(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	openMain(t, d)
	waitFor(t, d, "the document's diagnostics", func(s *State) bool { return s.currentFile().diagnostics.version == 1 })
	d.Close()
	fake.WaitFor(t, "shutdown", 1)
	fake.WaitFor(t, "exit", 1)
	if len(d.State().servers.services) != 0 {
		t.Fatal("services outlived the app")
	}
}

func TestLanguageServerPlainTextHasNone(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	openAll(t, d, "notes.txt")
	f := d.State().currentFile().openFile
	if _, open := d.State().servers.docs["notes.txt"]; f.lspVersion != 0 || open {
		t.Fatal("a text file was given to a server")
	}
	if len(fake.Messages("textDocument/didOpen")) != 0 {
		t.Fatal("the server was told about a text file")
	}
}

func TestLanguageSnapshotRendersWhatTheServerSays(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	root := languageFixture(t)
	s := testScannedState(t, root, "main.go", withLanguageServer(fake))
	s.paneView(s.pane).pane.scroll = 0
	if err := s.LanguageSnapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := s.currentFile().openFile
	if len(f.diagnostics.items) != 1 || len(f.tokens.line(1)) != 2 {
		t.Fatalf("snapshot: diagnostics %+v tokens %+v", f.diagnostics.items, f.tokens.line(1))
	}
	if len(s.servers.services) != 0 {
		t.Fatal("the snapshot's servers were left running")
	}
}

func TestLanguageServerHoverNamesTheProblem(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	openMain(t, d)
	waitFor(t, d, "the document's diagnostics", func(s *State) bool { return len(s.currentFile().diagnostics.items) == 1 })
	s := d.State()
	s.currentFile().doc.SetCursor(at(4, 0), false)
	if frame := frameText(d.Frame()); strings.Contains(frame, "undefined: name") {
		t.Fatalf("the message shows with neither the caret nor the pointer on it:\n%s", frame)
	}
	r := s.rects[idEditorBody]
	over := flatte.MouseEvent{Target: idEditorBody, TargetRect: r, X: r.X + s.gutterCols(s.currentFile().doc.Lines()) + 1, Y: r.Y + 1, Action: flatte.MouseMotion}
	sendMouse(s, over)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "undefined: name") {
		t.Fatalf("hovering the problem does not name it:\n%s", frame)
	}
	sendMouse(s, flatte.MouseEvent{X: 0, Y: 0, Action: flatte.MouseMotion})
	if frame := frameText(d.Frame()); strings.Contains(frame, "undefined: name") {
		t.Fatal("the message stayed after the pointer left")
	}
}

// Another folder is another workspace: its servers start for it, and the
// old folder's are told to shut down, not left running for the new files.
func TestLanguageServerStopsWhenTheFolderChanges(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	openMain(t, d)
	waitFor(t, d, "the document's diagnostics", func(s *State) bool { return s.currentFile().diagnostics.version == 1 })

	other := languageFixture(t)
	openVia(t, d, true, other)
	fake.WaitFor(t, "shutdown", 1)
	fake.WaitFor(t, "exit", 1)
	// The old folder's tab stays (the session's tabs are kept): any server
	// running now was started for the new folder.

	openMain(t, d)
	init := fake.WaitFor(t, "initialize", 2)
	if !strings.Contains(string(init.Params), filepath.ToSlash(filepath.Base(other))) {
		t.Fatalf("the new server was not started for %s: %s", other, init.Params)
	}
}

// With a fold in view, the pane shows lines past its height in file
// lines: the token request covers them too, not just as many file lines
// as the pane has rows.
func TestLanguageServerTokensReachPastAFold(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	src.WriteString("package main\n\nfunc long() {\n")
	for i := range 80 {
		src.WriteString("\t_ = " + strconv.Itoa(i) + "\n")
	}
	src.WriteString("}\n\n")
	for i := range 200 {
		src.WriteString("var v" + strconv.Itoa(i) + " = " + strconv.Itoa(i) + "\n")
	}
	root := restoreRoot(t, map[string]string{"go.mod": "module example.com/fold\n\ngo 1.26.0\n", "main.go": src.String()})
	d := launch(t, root, withLanguageServer(lsptest.New()))
	openMain(t, d)
	s := d.State()
	s.FoldForSnapshot(2) // func long's body: 80 lines hidden
	d.Settle()
	v := s.paneView(s.pane)
	first, end := s.tokenLines(v)
	shown := v.visibleLines(v.pane.scroll, v.rows)
	if first != shown[0] || end != shown[len(shown)-1]+1 || end <= first+v.rows {
		t.Fatalf("token lines [%d, %d), the pane shows %d..%d in %d rows", first, end, shown[0], shown[len(shown)-1], v.rows)
	}
}

// Events that change nothing the request is about (the pointer moving, a
// frame laid out) do not start the wait for tokens again: under a steady
// stream of them the tokens still come.
func TestLanguageServerTokensComeDespiteOtherEvents(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the document's diagnostics", func(s *State) bool { return s.currentFile().diagnostics.version == 1 })
	step := tokensDelay / 4
	for range 8 { // twice the delay, an event every quarter of it
		d.Advance(step)
		d.Send(flatte.MouseEvent{X: 40, Y: 5, Action: flatte.MouseMotion})
	}
	d.Settle()
	fake.WaitFor(t, "textDocument/semanticTokens/range", 1)
	waitFor(t, d, "the tokens", func(*State) bool { return len(f.tokens.line(1)) == 2 })
}

// A tab whose file has no entry yet (a restored tab still loading, one
// whose file was dropped) is skipped by the language sync, not a panic on
// the next event.
func TestLanguageSyncSkipsATabWithoutAFile(t *testing.T) {
	t.Parallel()
	d := launch(t, languageFixture(t), withLanguageServer(lsptest.New()))
	openMain(t, d)
	s := d.State()
	s.panes[s.pane].tabs = append(s.panes[s.pane].tabs, paneTab{path: "gone.go"})
	if s.servers.frozen {
		t.Fatal("language sync frozen in this test")
	}
	d.Send(key(flatte.KeyRight)) // any event: the sync runs after each
	if _, ok := s.files["gone.go"]; ok {
		t.Fatal("the sync made up a file")
	}
}
