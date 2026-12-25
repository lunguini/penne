package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

// formatFixture opens main.go under a server that formats (its answer
// moves the return's indent to spaces) and organizes imports (its answer
// turns the const into a var), counting the requests.
func formatFixture(t *testing.T, options ...testOption) formatting {
	t.Helper()
	fake := lsptest.New()
	fake.Formats = true
	formats, organizes := new(atomic.Int32), new(atomic.Int32)
	fake.Formatting = func(context.Context, *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		formats.Add(1)
		return []protocol.TextEdit{protoEdit(4, 0, 4, 1, "    ")}, nil
	}
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		organizes.Add(1)
		u := params.TextDocument.URI
		return []protocol.CommandOrCodeAction{&protocol.CodeAction{Title: "Organize Imports", Kind: protoKind(protocol.CodeActionKindSourceOrganizeImports),
			Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{u: {protoEdit(1, 0, 1, 5, "var")}}}}}, nil
	}
	root := languageFixture(t)
	d := launch(t, root, append([]testOption{withLanguageServer(fake)}, options...)...)
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	return formatting{d: d, f: f, root: root, formats: formats, organizes: organizes, fake: fake}
}

// formatting is main.go open under formatFixture's server.
type formatting struct {
	d                  *flatest.Driver[State]
	f                  *openFile
	root               string
	formats, organizes *atomic.Int32
	fake               *lsptest.Server
}

func onDiskText(t *testing.T, root, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// edit makes the file dirty with a keystroke that leaves the formatter's
// work to do.
func dirtyMain(d *flatest.Driver[State]) {
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 5, Col: 1}, false)
	typeText(d, " ")
}

func TestFormatOnSaveFormatsAndOrganizesImportsBeforeWriting(t *testing.T) {
	t.Parallel()
	fx := formatFixture(t)
	d, f, root, formats, organizes := fx.d, fx.f, fx.root, fx.formats, fx.organizes
	s := d.State()
	s.settings.cfg.Editor.FormatOnSave = true
	dirtyMain(d)
	d.Send(cmdKey('s'))
	waitFor(t, d, "the save", func(s *State) bool { return !f.doc.Dirty() && !f.saving && !f.formatting })
	want := "package main\nvar Greeting = \"hello\"\n\nfunc greet(name string) string {\n    return Greeting + \", \" + name\n} \n"
	if got := onDiskText(t, root, "main.go"); got != want {
		t.Fatalf("the file on disk:\n%q\nwant\n%q", got, want)
	}
	if formats.Load() != 1 || organizes.Load() != 1 {
		t.Fatalf("asked to format %d and organize %d times, want once each", formats.Load(), organizes.Load())
	}
	// Both are undone, as edits are.
	d.Send(cmdKey('z'))
	d.Send(cmdKey('z'))
	if got := f.doc.Line(1); got != `const Greeting = "hello"` {
		t.Fatalf("undo left %q", got)
	}
}

func TestFormatOnSaveIsOffByDefaultAndPerLanguage(t *testing.T) {
	t.Parallel()
	fx := formatFixture(t)
	d, f, root, formats, organizes := fx.d, fx.f, fx.root, fx.formats, fx.organizes
	s := d.State()
	dirtyMain(d)
	d.Send(cmdKey('s'))
	waitFor(t, d, "the save", func(s *State) bool { return !f.doc.Dirty() })
	if formats.Load() != 0 || organizes.Load() != 0 || onDiskText(t, root, "main.go") != "package main\nconst Greeting = \"hello\"\n\nfunc greet(name string) string {\n\treturn Greeting + \", \" + name\n} \n" {
		t.Fatalf("saved with the setting off: formats %d organizes %d\n%q", formats.Load(), organizes.Load(), onDiskText(t, root, "main.go"))
	}
	// On for Go alone.
	s.settings.cfg.Editor.FormatOnSaveLanguages = map[string]bool{"go": true}
	typeText(d, " ")
	d.Send(cmdKey('s'))
	waitFor(t, d, "the save", func(s *State) bool { return !f.doc.Dirty() && !f.formatting })
	if formats.Load() != 1 {
		t.Fatalf("formatted %d times with Go on, want 1", formats.Load())
	}
	// On for everything, off for Go.
	s.settings.cfg.Editor.FormatOnSave = true
	s.settings.cfg.Editor.FormatOnSaveLanguages = map[string]bool{"go": false}
	typeText(d, " ")
	d.Send(cmdKey('s'))
	waitFor(t, d, "the save", func(s *State) bool { return !f.doc.Dirty() })
	if formats.Load() != 1 {
		t.Fatalf("formatted again with Go's own choice off: %d", formats.Load())
	}
}

func TestFormatOnSaveNeverWaitsLongOrFailsTheSave(t *testing.T) {
	t.Parallel()
	fx := formatFixture(t, func(d *deps) { d.formatBudget = 400 * time.Millisecond })
	d, f, root, fake := fx.d, fx.f, fx.root, fx.fake
	s := d.State()
	s.settings.cfg.Editor.FormatOnSave = true
	fake.CodeActions = func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return nil, nil
	}
	fake.Formatting = func(ctx context.Context, _ *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		<-ctx.Done() // a formatter that never answers
		return nil, ctx.Err()
	}
	dirtyMain(d)
	d.Send(cmdKey('s'))
	waitFor(t, d, "the save", func(s *State) bool { return !f.doc.Dirty() && !f.formatting })
	if got := onDiskText(t, root, "main.go"); got != "package main\nconst Greeting = \"hello\"\n\nfunc greet(name string) string {\n\treturn Greeting + \", \" + name\n} \n" {
		t.Fatalf("a slow formatter changed the save:\n%q", got)
	}
	if s.notice != "Formatting took too long: saved as it was" {
		t.Fatalf("notice = %q", s.notice)
	}
	// A server that refuses (a syntax error stops gopls): saved as it is, said so.
	s.deps.formatBudget = testwait.Deadline // it answers at once, on a busy machine too
	fake.Formatting = func(context.Context, *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		return nil, errors.New("syntax error")
	}
	typeText(d, " ")
	d.Send(cmdKey('s'))
	waitFor(t, d, "the second save", func(s *State) bool { return !f.doc.Dirty() && !f.formatting })
	if s.notice == "" || s.notice == "Formatting took too long: saved as it was" {
		t.Fatalf("a failed format said %q", s.notice)
	}
}

func TestFormatOnSaveSkipsAutoSaveWhileTypingAndEditsMadeMeanwhile(t *testing.T) {
	t.Parallel()
	fx := formatFixture(t)
	d, f, formats := fx.d, fx.f, fx.formats
	s := d.State()
	s.settings.cfg.Editor.FormatOnSave = true
	// Auto-save after a delay leaves what is being typed alone.
	s.settings.cfg.Editor.AutoSave = config.AutoSaveDelay
	dirtyMain(d)
	d.Advance(2 * autoSaveDelay)
	d.Settle()
	waitFor(t, d, "the auto-save", func(s *State) bool { return !f.doc.Dirty() })
	if formats.Load() != 0 {
		t.Fatalf("an auto-save after typing formatted")
	}
	s.settings.cfg.Editor.AutoSave = ""
	// Typed between the save and the answers: the format is of the text
	// the server was last given, so it still lands where it should.
	dirtyMain(d)
	d.Send(cmdKey('s'))
	typeText(d, "x")
	waitFor(t, d, "the save", func(s *State) bool { return !f.formatting && !f.saving })
	if got := f.doc.Line(4); got != "    return Greeting + \", \" + name" {
		t.Fatalf("after typing during the save: %q", got)
	}
}

// Organizing the imports may take all the time there is: the save says that
// it did not format.
func TestFormatOnSaveSaysWhenImportsTookItsTime(t *testing.T) {
	t.Parallel()
	fx := formatFixture(t)
	s := fx.d.State()
	said := "nothing"
	s.editForSave(fx.f, time.Now().Add(-time.Second), (*lsp.Service).Formatting, flatte.Effects[State]{}, func(_ *State, notice string) { said = notice })
	if said != "Formatting took too long: saved as it was" {
		t.Fatalf("said %q", said)
	}
}
