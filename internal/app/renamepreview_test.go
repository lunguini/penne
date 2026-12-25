package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func renamePreviewFixture(t *testing.T, other bool, mode string) (driver *flatest.Driver[State], root string) {
	t.Helper()
	main := "package main\nconst Greeting = \"hello\"\n\nfunc greet(name string) string {\n\treturn Greeting + \", \" + name\n}\n"
	otherText := "package main\nfunc use() { _ = Greeting }\n"
	root = restoreRoot(t, map[string]string{
		"go.mod":       "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go":      main,
		"sub/other.go": otherText,
	})
	fake := lsptest.New()
	fake.Renames = true
	fake.Rename = func(_ context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		changes := map[uri.URI][]protocol.TextEdit{
			params.TextDocument.URI: {
				protoEdit(1, 6, 1, 14, params.NewName),
				protoEdit(4, 8, 4, 16, params.NewName),
			},
		}
		if other {
			line := strings.Split(otherText, "\n")[1]
			start := strings.Index(line, "Greeting")
			u := uri.File(filepath.Join(root, "sub", "other.go"))
			changes[u] = []protocol.TextEdit{protoEdit(1, uint32(start), 1, uint32(start+len("Greeting")), params.NewName)}
		}
		return &protocol.WorkspaceEdit{Changes: changes}, nil
	}
	driver = launch(t, root, withLanguageServer(fake))
	f := openMain(t, driver)
	waitFor(t, driver, "the language server", func(*State) bool { return f.lspVersion > 0 })
	s := driver.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.settings.cfg.Editor.PreviewRename = mode
	s.resolveKeys()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 10}, false)
	driver.Send(shift(flatte.KeyF6))
	driver.Settle()
	typeText(driver, "Welcome")
	driver.Send(key(flatte.KeyEnter))
	if mode == config.RenamePreviewNever {
		waitFor(t, driver, "the rename", func(s *State) bool { return strings.Contains(s.currentFile().doc.Line(1), "Welcome") })
	} else {
		waitFor(t, driver, "the rename preview", func(s *State) bool { return s.renamePreview != nil && s.renamePreview.open })
	}
	return driver, root
}

func TestRenamePreviewShowsChangesAndExcludesFileAndOccurrence(t *testing.T) {
	t.Parallel()
	d, root := renamePreviewFixture(t, true, "")
	s := d.State()
	p := s.renamePreview
	if len(p.files) != 2 || len(p.files[0].occurrences) != 2 || len(p.files[1].occurrences) != 1 {
		t.Fatalf("preview contents: %+v", p.files)
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"Rename Greeting → Welcome", "main.go", "other.go", "sub/", "1 change"} {
		if !strings.Contains(frame, want) {
			t.Errorf("preview omits %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "Include file") || strings.Contains(frame, "MAIN.GO") || strings.Contains(frame, "OTHER.GO") {
		t.Fatalf("preview uses a caption or a separate include row:\n%s", frame)
	}
	change := s.renamePreviewRow(2, p.rows[2])
	var shown strings.Builder
	for _, run := range change.Runs {
		shown.WriteString(run.Text)
	}
	if got, want := shown.String(), `L5  return GreetingWelcome + ", " + name`; got != want {
		t.Fatalf("inline change row = %q, want %q", got, want)
	}
	if len(change.Runs) != 5 || !change.Runs[2].Style.Strikethrough || change.Runs[2].Style.Color != layout.ColorDanger || change.Runs[3].Style.Color != layout.ColorSuccess {
		t.Fatalf("changed word is not styled inline: %+v", change.Runs)
	}
	fileRow := s.renamePreviewRow(3, p.rows[3])
	if len(fileRow.Runs) != 2 || fileRow.Runs[0].Text != "other.go" || fileRow.Runs[1].Text != "  sub/" || fileRow.Runs[1].Style.Role != layout.TextMeta {
		t.Fatalf("file header does not keep its name and dimmed folder: %+v", fileRow)
	}
	clickTarget(t, d, renameFileCheckID(1))
	clickTarget(t, d, renameOccurrenceCheckID(0, 0))
	d.Settle()
	// Space flips the selected row's checkbox, as on a native one.
	space := flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: ' '}
	d.Send(space)
	if !p.files[0].occurrences[0].included {
		t.Fatalf("Space did not tick the occurrence (cursor %d)", p.cursor)
	}
	d.Send(space)
	if p.files[0].occurrences[0].included {
		t.Fatal("Space did not untick the occurrence")
	}
	if p.files[0].occurrences[0].included || p.fileIncluded(1) {
		t.Fatalf("the occurrence/file checkboxes did not update: overlay=%v cursor=%d top=%d active=%v files=%+v", s.activeOverlay(), p.cursor, p.top, p.open, p.files)
	}
	clickTarget(t, d, idRenamePreviewApply)
	d.Settle()
	if s.renamePreview != nil {
		t.Fatal("Apply left the preview open")
	}
	if got := s.currentFile().doc.Line(1); got != "const Greeting = \"hello\"" {
		t.Fatalf("excluded occurrence changed: %q", got)
	}
	if got := s.currentFile().doc.Line(4); got != "\treturn Welcome + \", \" + name" {
		t.Fatalf("included occurrence did not change: %q", got)
	}
	disk, err := os.ReadFile(filepath.Join(root, "sub", "other.go"))
	if err != nil || !strings.Contains(string(disk), "Greeting") || strings.Contains(string(disk), "Welcome") {
		t.Fatalf("excluded file changed: %q, %v", disk, err)
	}
}

func TestRenamePreviewFitsInsideEditorPane(t *testing.T) {
	t.Parallel()
	d, _ := renamePreviewFixture(t, true, "")
	s := d.State()
	bodyID := s.paneView(s.renamePreview.pane).id(idEditorBody)
	for _, width := range []int{200, 120, 80} {
		d.Resize(width, 40)
		d.Settle()
		rects := frameLayout(d).Rects
		body, panel := rects[bodyID], rects[idRenamePreview]
		if panel.W == 0 || panel.X <= body.X || panel.X+panel.W >= body.X+body.W || panel.W > renameColumns {
			t.Errorf("at %d columns the preview %+v is not inside the code view %+v", width, panel, body)
		}
	}
}

func TestRenamePreviewScrollsLongLists(t *testing.T) {
	t.Parallel()
	d, _ := renamePreviewFixture(t, true, "")
	p := d.State().renamePreview
	occurrence := p.files[0].occurrences[0]
	p.files[0].occurrences = nil
	for i := range 12 {
		item := occurrence
		item.line = i + 10
		p.files[0].occurrences = append(p.files[0].occurrences, item)
	}
	p.rows = []renamePreviewRow{{file: 0, occurrence: -1}}
	for i := range p.files[0].occurrences {
		p.rows = append(p.rows, renamePreviewRow{file: 0, occurrence: i})
	}
	p.rows = append(p.rows, renamePreviewRow{file: 1, occurrence: -1}, renamePreviewRow{file: 1, occurrence: 0})
	wheelOver(t, d, idRenamePreview, flatte.MouseWheelDown)
	d.Settle()
	if p.top == 0 {
		t.Fatal("wheel down did not scroll the rename preview")
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "L13") {
		t.Fatalf("scrolled preview did not reveal later changes:\n%s", frame)
	}
}

func TestRenamePreviewNeverAppliesWithoutPanel(t *testing.T) {
	t.Parallel()
	d, root := renamePreviewFixture(t, true, config.RenamePreviewNever)
	s := d.State()
	if s.renamePreview != nil || !strings.Contains(s.currentFile().doc.Line(1), "Welcome") {
		t.Fatal("Never did not apply the rename directly")
	}
	disk, err := os.ReadFile(filepath.Join(root, "sub", "other.go"))
	if err != nil || !strings.Contains(string(disk), "Welcome") {
		t.Fatalf("direct rename did not update the closed file: %q, %v", disk, err)
	}
}

func TestRenamePreviewEscapeCancelsAndSettingAlwaysPreviews(t *testing.T) {
	t.Parallel()
	d, _ := renamePreviewFixture(t, false, config.RenamePreviewAlways)
	s := d.State()
	if s.renamePreview == nil || len(s.renamePreview.files) != 1 {
		t.Fatalf("always did not preview a single-file rename: %+v", s.renamePreview)
	}
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.renamePreview != nil || !strings.Contains(s.currentFile().doc.Line(1), "Greeting") {
		t.Fatal("Escape did not cancel the rename")
	}
}

func TestRenamePreviewRejectsChangedClosedFile(t *testing.T) {
	t.Parallel()
	d, root := renamePreviewFixture(t, true, "")
	s := d.State()
	if err := os.WriteFile(filepath.Join(root, "sub", "other.go"), []byte("package main\nfunc external() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if !strings.Contains(strings.ToLower(s.notice), "changed") || !strings.Contains(strings.ToLower(s.notice), "on disk") {
		t.Fatalf("stale closed-file edit was not rejected: %q", s.notice)
	}
	if got := s.currentFile().doc.Line(1); got != "const Greeting = \"hello\"" {
		t.Fatalf("open file changed after the disk conflict: %q", got)
	}
	disk, err := os.ReadFile(filepath.Join(root, "sub", "other.go"))
	if err != nil || !strings.Contains(string(disk), "external") || strings.Contains(string(disk), "Welcome") {
		t.Fatalf("closed file changed after the disk conflict: %q, %v", disk, err)
	}
}

// The preview lists the file in front first, then the others by path,
// however the server orders them, and says how many changes there are.
func TestRenamePreviewOrderAndTotal(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, shopFiles)
	fake := shopServer(&root)
	inMap := fake.Rename
	fake.Rename = func(ctx context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		edit, err := inMap(ctx, params)
		if err != nil {
			return nil, err
		}
		var out protocol.WorkspaceEdit
		for _, name := range []string{"cmd/shop/main.go", "cart/twice.go", "api/handler.go", "cart/cart.go"} {
			u := uri.File(filepath.Join(root, name))
			change := &protocol.TextDocumentEdit{TextDocument: protocol.OptionalVersionedTextDocumentIdentifier{TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: u}}}
			for _, e := range edit.Changes[u] {
				change.Edits = append(change.Edits, &e)
			}
			out.DocumentChanges = append(out.DocumentChanges, change)
		}
		return &out, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	s := d.State()
	openAll(t, d, "cart/cart.go")
	waitFor(t, d, "the language server", func(s *State) bool { return s.currentFile().lspVersion > 0 })
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 16}, false)
	d.Send(shift(flatte.KeyF6))
	d.Settle()
	typeText(d, "Sum")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the rename preview", func(s *State) bool { return s.renamePreview != nil && s.renamePreview.open })
	var paths []string
	for _, f := range s.renamePreview.files {
		paths = append(paths, f.path)
	}
	if got := strings.Join(paths, " "); got != "cart/cart.go api/handler.go cart/twice.go cmd/shop/main.go" {
		t.Fatalf("the files are in the order %s", got)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "4 changes in 4 files") {
		t.Fatalf("no total:\n%s", frame)
	}
}

// An edit that lands by itself (a rename, a fix, a file read again) is told
// to the language server then, not at the user's next key: what it says of
// the old text would stand until then.
func TestAnAppliedEditIsToldTheServerAtOnce(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Renames = true
	fake.Rename = func(_ context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		return &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{params.TextDocument.URI: {protoEdit(4, 8, 4, 16, params.NewName)}}}, nil
	}
	fake.Diagnostics = func(_ string, version int32) []protocol.Diagnostic {
		if version < 2 {
			return nil
		}
		return []protocol.Diagnostic{{Range: protocol.Range{Start: protocol.Position{Line: 4, Character: 8}, End: protocol.Position{Line: 4, Character: 15}}, Severity: protocol.DiagnosticSeverityError, Message: protocol.String("undefined: Welcome")}}
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(*State) bool { return f.diagnostics.answered })
	s := d.State()
	s.settings.cfg.Editor.PreviewRename = config.RenamePreviewNever
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 10}, false)
	d.Send(shift(flatte.KeyF6))
	typeText(d, "Welcome")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the rename", func(s *State) bool { return strings.Contains(s.currentFile().doc.Line(4), "Welcome") })
	if f.lspDocVersion != f.doc.Version() {
		t.Error("the server has the text from before the rename")
	}
	waitFor(t, d, "the problem it brings", func(*State) bool { return len(f.diagnostics.items) == 1 })
}

func TestChangedPart(t *testing.T) {
	t.Parallel()
	for _, c := range [][4]string{ // was, now, what is struck out, what is put in
		{`"example.com/a/lang"`, `"example.com/a/tongues"`, "lang", "tongues"},
		{`"example.com/a/lang/test"`, `"example.com/a/tongues/test"`, "lang", "tongues"},
		{`"example.com/a/tree"`, `"example.com/a/syntax/tree"`, "tree", "syntax/tree"},
		{"./cart", "./basket", "cart", "basket"},
		{"./cart", "../cart", "./cart", "../cart"},
		{"a/a", "a/a/a", "a", "a/a"},
		{"a/b/c", "a/c", "b/c", "c"},
		{"total", "totals", "total", "totals"},
		{"", "x", "", "x"},
	} {
		lead, tail := changedPart(c[0], c[1])
		if was, now := c[0][lead:len(c[0])-tail], c[1][lead:len(c[1])-tail]; was != c[2] || now != c[3] {
			t.Errorf("%s → %s shows %q → %q", c[0], c[1], was, now)
		}
	}
}
