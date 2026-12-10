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

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func renamePreviewFixture(t *testing.T, other bool, mode string) (driver *flatest.Driver[State], root string) {
	t.Helper()
	main := "package main\nconst Greeting = \"hello\"\n\nfunc greet(name string) string {\n\treturn Greeting + \", \" + name\n}\n"
	otherText := "package main\nfunc use() { _ = Greeting }\n"
	root = restoreRoot(t, map[string]string{
		"go.mod":   "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go":  main,
		"other.go": otherText,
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
			u := uri.File(filepath.Join(root, "other.go"))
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
	if frame := frameText(d.Frame()); !strings.Contains(frame, "RENAME") || !strings.Contains(frame, "Greeting") || !strings.Contains(frame, "Welcome") {
		t.Fatalf("preview omits its heading or changed lines:\n%s", frame)
	}
	clickTarget(t, d, renameOccurrenceCheckID(0, 0))
	clickTarget(t, d, renameFileCheckID(1))
	d.Settle()
	if p.files[0].occurrences[0].included || p.fileIncluded(1) {
		t.Fatalf("the occurrence/file checkboxes did not update: overlay=%v cursor=%d top=%d active=%v files=%+v", s.activeOverlay(), p.cursor, p.top, p.open, p.files)
	}
	d.Send(key(flatte.KeyEnter))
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
	disk, err := os.ReadFile(filepath.Join(root, "other.go"))
	if err != nil || !strings.Contains(string(disk), "Greeting") || strings.Contains(string(disk), "Welcome") {
		t.Fatalf("excluded file changed: %q, %v", disk, err)
	}
}

func TestRenamePreviewNeverAppliesWithoutPanel(t *testing.T) {
	t.Parallel()
	d, root := renamePreviewFixture(t, true, config.RenamePreviewNever)
	s := d.State()
	if s.renamePreview != nil || !strings.Contains(s.currentFile().doc.Line(1), "Welcome") {
		t.Fatal("Never did not apply the rename directly")
	}
	disk, err := os.ReadFile(filepath.Join(root, "other.go"))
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
	if err := os.WriteFile(filepath.Join(root, "other.go"), []byte("package main\nfunc external() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if !strings.Contains(strings.ToLower(s.notice), "changed on disk") {
		t.Fatalf("stale closed-file edit was not rejected: %q", s.notice)
	}
	if got := s.currentFile().doc.Line(1); got != "const Greeting = \"hello\"" {
		t.Fatalf("open file changed after the disk conflict: %q", got)
	}
}
