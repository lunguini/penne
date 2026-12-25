package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
	"github.com/lunguini/penne/internal/workspace"
)

var altEnter = flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModAlt}

func protoKind(k protocol.CodeActionKind) *protocol.CodeActionKind { return &k }

func protoEdit(sl, sc, el, ec uint32, text string) protocol.TextEdit {
	return protocol.TextEdit{Range: protocol.Range{Start: protocol.Position{Line: sl, Character: sc}, End: protocol.Position{Line: el, Character: ec}}, NewText: text}
}

// quickFixes starts main.go under fake with its problem published, the
// caret at col of line 1.
func quickFixes(t *testing.T, fake *lsptest.Server, options ...testOption) (*flatest.Driver[State], *openFile) {
	t.Helper()
	d := launch(t, languageFixture(t), append([]testOption{withLanguageServer(fake)}, options...)...)
	f := openMain(t, d)
	waitFor(t, d, "the server's problem", func(s *State) bool { return len(s.currentFile().diagnostics.items) == 1 })
	return d, f
}

// askFixes presses ⌥↩ and waits for the list.
func askFixes(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	d.Send(altEnter)
	waitFor(t, d, "the quick fixes", func(s *State) bool { return s.quickFix.open && !s.quickFix.pending })
}

// ⌥↩ on a line with a problem asks about the problem (anywhere on the
// line), lists the preferred fix first, applies it with Enter as one undo
// step, and a click on a row applies that one.
func TestQuickFixesListAndApply(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	var asked []*protocol.CodeActionParams
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		asked = append(asked, params)
		u := params.TextDocument.URI
		return []protocol.CommandOrCodeAction{
			&protocol.CodeAction{Title: "Say hi instead", Kind: protoKind(protocol.CodeActionKindRefactorRewrite),
				Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{u: {protoEdit(1, 18, 1, 23, "hi")}}}},
			&protocol.CodeAction{Title: "Rename to Hello", Kind: protoKind(protocol.CodeActionKindQuickFix), IsPreferred: boolPtr(true),
				Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{u: {protoEdit(1, 6, 1, 14, "Hello"), protoEdit(4, 8, 4, 16, "Hello")}}}},
			&protocol.CodeAction{Title: "Inline everything", Kind: protoKind(protocol.CodeActionKindRefactorInline), Disabled: protocol.CodeActionDisabled{Reason: "nothing to inline"}},
		}, nil
	}
	d, f := quickFixes(t, fake)
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1, Col: 10}, false) // after the problem at 0-3

	askFixes(t, d)
	p := asked[0]
	if p.Range != (protocol.Range{Start: protocol.Position{Line: 1}, End: protocol.Position{Line: 1, Character: 3}}) ||
		len(p.Context.Diagnostics) != 1 || protocolMessage(p.Context.Diagnostics[0]) != "undefined: name" {
		t.Fatalf("asked about %+v with %+v", p.Range, p.Context.Diagnostics)
	}
	frame := frameText(d.Frame())
	first, second := strings.Index(frame, "Rename to Hello"), strings.Index(frame, "Say hi instead")
	if first < 0 || second < first || strings.Contains(frame, "Inline everything") {
		t.Fatalf("the list is not preferred, other, with nothing that cannot be done:\n%s", frame)
	}

	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyEnter))
	if got := f.doc.Line(1); got != `const Hello = "hello"` || !strings.Contains(f.doc.Line(4), "return Hello +") {
		t.Fatalf("after the fix: %q / %q", got, f.doc.Line(4))
	}
	if s.quickFix.open || s.currentFile().doc.Cursor().Line != 1 {
		t.Fatalf("the list stayed open (%v) or the caret did not move with the text: %v", s.quickFix.open, s.currentFile().doc.Cursor())
	}
	d.Send(cmdKey('z'))
	if got := f.doc.Line(1); got != `const Greeting = "hello"` || !strings.Contains(f.doc.Line(4), "return Greeting +") {
		t.Fatalf("one undo left %q / %q", got, f.doc.Line(4))
	}

	// By mouse: a click on the second row applies it.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1, Col: 10}, false)
	askFixes(t, d)
	clickText(t, d, "Say hi instead", 0, 1000, flatte.MouseLeft, 1)
	if got := f.doc.Line(1); got != `const Greeting = "hi"` {
		t.Fatalf("the clicked fix: %q", got)
	}

	// Asked for a refactoring, the list has the one that cannot be done
	// here: it says why and changes nothing. Esc closes.
	d.Send(flatte.MenuEvent{ID: mRefactorThis})
	waitFor(t, d, "the refactorings", func(s *State) bool { return s.quickFix.open && !s.quickFix.pending })
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyEnter))
	if !strings.Contains(s.notice, "nothing to inline") || f.doc.Line(1) != `const Greeting = "hi"` {
		t.Fatalf("a disabled fix: notice %q, line %q", s.notice, f.doc.Line(1))
	}
	askFixes(t, d)
	d.Send(key(flatte.KeyEscape))
	if s.quickFix.open {
		t.Fatal("Esc left the list open")
	}
}

func protocolMessage(d protocol.Diagnostic) string {
	if m, ok := d.Message.(protocol.String); ok {
		return string(m)
	}
	return ""
}

func boolPtr(v bool) *bool { return &v }

// The list closes when the text or the caret moves; an answer for text
// edited since is not applied.
func TestQuickFixesFollowTheText(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return []protocol.CommandOrCodeAction{&protocol.CodeAction{Title: "Fix", Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{params.TextDocument.URI: {protoEdit(0, 0, 0, 0, "// x\n")}}}}}, nil
	}
	d, f := quickFixes(t, fake)
	s := d.State()
	askFixes(t, d)
	d.Send(key(flatte.KeyRight))
	if s.quickFix.open {
		t.Fatal("moving the caret left the list open")
	}
	askFixes(t, d)
	typeText(d, "z")
	if s.quickFix.open {
		t.Fatal("typing left the list open")
	}

	// The fix's text is older than the file's now: refused.
	action := lsp.CodeAction{Title: "Fix", Edit: &lsp.WorkspaceEdit{Files: []lsp.FileEdit{{URI: s.fileURI(f.path), Edits: []lsp.TextEdit{{NewText: "// x\n"}}}}}}
	s.applyCodeAction(s.servingService(f), action, editBase{file: f, version: f.doc.Version() - 1}, flatte.Effects[State]{})
	if !strings.Contains(s.notice, "changed since") || strings.HasPrefix(f.doc.Line(0), "// x") {
		t.Fatalf("a stale fix: notice %q, line 0 %q", s.notice, f.doc.Line(0))
	}
}

// An action with only a command runs it; the server's edit request comes
// back and is applied: to the open file as an undo step, and to a file no
// tab has on disk. An action without its edit is resolved first.
func TestQuickFixCommandsAndResolve(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	answered := make(chan *protocol.ApplyWorkspaceEditResult, 1)
	fake.CodeActions = func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return []protocol.CommandOrCodeAction{
			&protocol.Command{Title: "Run the fixer", Command: "lsptest.fix"},
			&protocol.CodeAction{Title: "Resolve me", Data: protocol.LSPAny(`1`)},
		}, nil
	}
	var mainURI, notesURI uri.URI
	fake.ExecuteCommand = func(ctx context.Context, _ *protocol.ExecuteCommandParams, client protocol.Client) (protocol.LSPAny, error) {
		r, err := client.ApplyEdit(ctx, &protocol.ApplyWorkspaceEditParams{Edit: protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{
			mainURI:  {protoEdit(0, 8, 0, 12, "fixed")},
			notesURI: {protoEdit(0, 0, 0, 5, "fixed")},
		}}})
		answered <- r
		return nil, err
	}
	fake.Resolve = func(_ context.Context, a *protocol.CodeAction) (*protocol.CodeAction, error) {
		a.Edit = &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{mainURI: {protoEdit(2, 0, 2, 0, "// resolved\n")}}}
		return a, nil
	}
	d, f := quickFixes(t, fake)
	s := d.State()
	mainURI, notesURI = uri.URI(s.fileURI(f.path)), uri.URI(s.fileURI("notes.txt"))

	askFixes(t, d)
	d.Send(char('1')) // a row's number chooses it
	waitFor(t, d, "the command's edit", func(s *State) bool { return f.doc.Line(0) == "package fixed" })
	waitFor(t, d, "the edit on disk", func(*State) bool {
		b, _ := os.ReadFile(filepath.Join(s.rootAbs(), "notes.txt"))
		return string(b) == "fixed text\n"
	})
	if r := testwait.Recv(t, answered, "the server's answer"); !r.Applied { // once the disk has it
		t.Fatalf("the server was told %+v: %s", r, *r.FailureReason)
	}

	askFixes(t, d)
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the resolved edit", func(s *State) bool { return f.doc.Line(2) == "// resolved" })
	if len(fake.Messages("codeAction/resolve")) != 1 {
		t.Fatal("the action was not resolved")
	}
	d.Send(cmdKey('z'))
	if f.doc.Line(2) == "// resolved" || f.doc.Line(0) != "package fixed" {
		t.Fatalf("undo took more or less than the resolved edit: %q, %q", f.doc.Line(0), f.doc.Line(2))
	}
}

// With the language's server missing, the list offers to install it in a
// terminal; once it is found, to start it.
func TestQuickFixInstallsAMissingServer(t *testing.T) {
	t.Parallel()
	found := false
	runs, start := fakeStart(t)
	d := launch(t, languageFixture(t), start, func(d *deps) {
		d.lspServer = func(lang string) (lsp.Server, bool) {
			return lsp.Server{Command: "gopls", Install: "go install golang.org/x/tools/gopls@latest"}, lang == "go"
		}
		d.lspFind = func(string) (string, bool) { return "gopls", found }
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			return lsptest.New().Start(command, args, root)
		}
	})
	openMain(t, d)
	s := d.State()
	if !s.servers.missing["go"] {
		t.Fatal("the server is not missing")
	}
	askFixes(t, d)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Install gopls: go install golang.org/x/tools/gopls@latest") {
		t.Fatalf("no install offered:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	if len(*runs) != 1 || s.terms.current() == nil || s.terms.current().label != "install gopls" {
		t.Fatalf("no install terminal: runs %v", *runs)
	}

	found = true
	s.focus.Select(int(PaneEditor))
	s.pane = s.editorPaneIndex()
	askFixes(t, d)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Start the Go language server") {
		t.Fatalf("no start offered:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	if s.servers.missing["go"] {
		t.Fatal("starting it left it missing")
	}
}

// A light bulb shows in the gutter on the caret's line when it has a
// problem, with no request to the server; a click on it lists the fixes,
// preferred ones under the bulb icon.
func TestQuickFixBulbInTheGutter(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	var asked atomic.Int32
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		asked.Add(1)
		return []protocol.CommandOrCodeAction{&protocol.CodeAction{Title: "Rename to Hello", Kind: protoKind(protocol.CodeActionKindQuickFix), IsPreferred: boolPtr(true),
			Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{params.TextDocument.URI: {protoEdit(1, 6, 1, 14, "Hello")}}}}}, nil
	}
	d, _ := quickFixes(t, fake)
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 0, Col: 0}, false)
	d.Settle()
	if _, ok := onScreen(d)[idQuickFixBulb]; ok {
		t.Fatal("a bulb on a line without a problem")
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1, Col: 10}, false)
	d.Settle()
	if _, ok := onScreen(d)[idQuickFixBulb]; !ok {
		t.Fatalf("no bulb on the problem's line:\n%s", frameText(d.Frame()))
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("%d code action requests before the bulb was clicked", n)
	}
	clickID(t, d, idQuickFixBulb)
	waitFor(t, d, "the quick fixes", func(s *State) bool { return s.quickFix.open && !s.quickFix.pending })
	if !strings.Contains(frameText(d.Frame()), "Rename to Hello") || s.quickFix.actions[0].icon != layout.IconLightBulb {
		t.Fatalf("the list after the click:\n%s", frameText(d.Frame()))
	}
	clickID(t, d, idQuickFixBulb)
	if s.quickFix.open {
		t.Fatal("a second click on the bulb left the list open")
	}
}

// Fixes and refactors come first; the server's source actions (browse
// the documentation, split the package) follow under their own caption.
func TestQuickFixesPutSourceActionsBelow(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		u := params.TextDocument.URI
		edit := &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{u: {protoEdit(1, 18, 1, 23, "hi")}}}
		return []protocol.CommandOrCodeAction{
			&protocol.CodeAction{Title: "Browse documentation for package main", Kind: protoKind("source.doc"), Edit: edit},
			&protocol.CodeAction{Title: "Extract constant", Kind: protoKind(protocol.CodeActionKindRefactorExtract), Edit: edit},
			&protocol.CodeAction{Title: "Split package main", Kind: protoKind("source.splitPackage"), Edit: edit},
			&protocol.CodeAction{Title: "Rename to Hello", Kind: protoKind(protocol.CodeActionKindQuickFix), Edit: edit},
		}, nil
	}
	d, f := quickFixes(t, fake)
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1, Col: 10}, false)
	askFixes(t, d)
	frame := frameText(d.Frame())
	order := []string{"Rename to Hello", "Extract constant", "MORE ACTIONS", "Browse documentation", "Split package main"}
	at := -1
	for _, want := range order {
		i := strings.Index(frame, want)
		if i <= at {
			t.Fatalf("%q out of order %v:\n%s", want, order, frame)
		}
		at = i
	}
	// The caption is not a row: the keys step from the refactor to the
	// first source action, and Enter applies it.
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	if got := s.quickFix.actions[s.quickFix.cursor].title; got != "Browse documentation for package main" {
		t.Fatalf("two downs selected %q", got)
	}
	d.Send(key(flatte.KeyEnter))
	if got := f.doc.Line(1); got != `const Greeting = "hi"` {
		t.Fatalf("the source action: %q", got)
	}
}

// A TypeScript file with no server installed offers the built-in table's
// install command.
func TestQuickFixInstallsAMissingTypeScriptServer(t *testing.T) {
	t.Parallel()
	runs, start := fakeStart(t)
	root := restoreRoot(t, map[string]string{"main.ts": "const n: number = 1;\n"})
	d := launch(t, root, start, func(d *deps) {
		d.lspServer = builtinLanguageServer
		d.lspFind = func(string) (string, bool) { return "", false }
	})
	openAll(t, d, "main.ts")
	s := d.State()
	if !s.servers.missing["typescript"] {
		t.Fatalf("the TypeScript server is not missing: %v", s.servers.missing)
	}
	askFixes(t, d)
	want := "Install typescript-language-server: npm i -g typescript-language-server typescript"
	if frame := frameText(d.Frame()); !strings.Contains(frame, want) {
		t.Fatalf("no install offered:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	if len(*runs) != 1 || s.terms.current() == nil || s.terms.current().label != "install typescript-language-server" {
		t.Fatalf("no install terminal: runs %v", *runs)
	}
}

// A user's languageServers entry replaces the built-in server.
func TestUserLanguageServerWins(t *testing.T) {
	t.Parallel()
	_, start := fakeStart(t)
	d := launch(t, languageFixture(t), start, func(d *deps) { d.lspServer = builtinLanguageServer })
	s := d.State()
	s.settings.cfg.LanguageServers = map[string]config.LanguageServer{"typescript": {Command: " deno ", Args: []string{"lsp"}}}
	got, ok := s.languageServerFor("typescript")
	if !ok || got.Command != "deno" || len(got.Args) != 1 || got.Args[0] != "lsp" {
		t.Fatalf("languageServerFor = %+v, %v", got, ok)
	}
	if got, _ := s.languageServerFor("python"); got.Command != "ty" {
		t.Fatalf("built-in python server = %+v", got)
	}
}

// A workspace edit's files on disk are written before its open files
// change: when one on disk cannot be read or saved, nothing on disk is
// written and the open files are left as they were.
func TestQuickFixDiskEditsCommitBeforeOpenFiles(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	answered := make(chan *protocol.ApplyWorkspaceEditResult, 1)
	fake.CodeActions = func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return []protocol.CommandOrCodeAction{
			&protocol.Command{Title: "Edit a missing file", Command: "lsptest.missing"},
			&protocol.Command{Title: "Edit an unsavable file", Command: "lsptest.unsavable"},
		}, nil
	}
	var mainURI, notesURI, goneURI uri.URI
	fake.ExecuteCommand = func(ctx context.Context, p *protocol.ExecuteCommandParams, client protocol.Client) (protocol.LSPAny, error) {
		changes := map[uri.URI][]protocol.TextEdit{
			mainURI:  {protoEdit(0, 8, 0, 12, "fixed")},
			notesURI: {protoEdit(0, 0, 0, 5, "fixed")},
		}
		if p.Command == "lsptest.missing" {
			changes[goneURI] = []protocol.TextEdit{protoEdit(0, 0, 0, 0, "x")}
		}
		r, err := client.ApplyEdit(ctx, &protocol.ApplyWorkspaceEditParams{Edit: protocol.WorkspaceEdit{Changes: changes}})
		answered <- r
		return nil, err
	}
	var placed, saves atomic.Int32
	refuseNotes := func(d *deps) {
		d.placePrepared = func(p *workspace.Pending) (workspace.Saved, error) {
			if placed.Add(1) == 2 { // main.go is in its place
				return workspace.Saved{}, errors.New("disk full")
			}
			return p.Place()
		}
		d.savePath = func(path, content string, was workspace.Version, target workspace.FileTarget) (workspace.Saved, error) {
			saves.Add(1)
			return workspace.SavePath(path, content, was, target)
		}
	}
	d, f := quickFixes(t, fake, refuseNotes)
	s := d.State()
	mainURI, notesURI, goneURI = uri.URI(s.fileURI(f.path)), uri.URI(s.fileURI("notes.txt")), uri.URI(s.fileURI("gone.txt"))
	notes := filepath.Join(s.rootAbs(), "notes.txt")

	for i, want := range []string{"gone.txt", "disk full"} {
		askFixes(t, d)
		d.Send(char(rune('1' + i)))
		waitFor(t, d, "the server's answer", func(*State) bool { return len(answered) > 0 })
		r := <-answered
		if r.Applied || r.FailureReason == nil || !strings.Contains(*r.FailureReason, want) {
			reason := ""
			if r.FailureReason != nil {
				reason = *r.FailureReason
			}
			t.Fatalf("%s: the server was told applied=%v, %q", want, r.Applied, reason)
		}
		if f.doc.Line(0) != "package main" {
			t.Fatalf("%s: the open file changed: %q", want, f.doc.Line(0))
		}
		if b, _ := os.ReadFile(notes); string(b) != "plain text\n" {
			t.Fatalf("%s: notes.txt was written: %q", want, b)
		}
	}
	if p, n := placed.Load(), saves.Load(); p != 2 || n != 1 { // the missing file stopped it before any; one was placed and put back
		t.Fatalf("%d placed, %d put back; want the one placed, the one refused, and the first back", p, n)
	}
	if got := readFile(t, s.rootAbs(), "main.go"); !strings.HasPrefix(got, "package main") || f.doc.Dirty() {
		t.Fatalf("main.go did not go back: dirty %v\n%s", f.doc.Dirty(), got)
	}
}
