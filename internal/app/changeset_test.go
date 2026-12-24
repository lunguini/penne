package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/localhist"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/workspace"
)

// shopFiles is a module whose method Total is used in four files.
var shopFiles = map[string]string{
	"go.mod":            "module example.com/shop\n\ngo 1.26.0\n",
	"cart/cart.go":      "package cart\n\ntype Cart struct{ n int }\n\nfunc (c Cart) Total() int { return c.n }\n",
	"cart/twice.go":     "package cart\n\nfunc Twice(c Cart) int { return 2 * c.Total() }\n",
	"api/handler.go":    "package api\n\nimport \"example.com/shop/cart\"\n\nfunc Handle(c cart.Cart) int { return c.Total() }\n",
	"cmd/shop/main.go":  "package main\n\nimport \"example.com/shop/cart\"\n\nfunc main() { println(cart.Cart{}.Total()) }\n",
	"cart/cart_test.go": "package cart\n",
}

// shopUsing are the shop's files that name Total.
var shopUsing = []string{"api/handler.go", "cart/cart.go", "cart/twice.go", "cmd/shop/main.go"}

// shopServer is a fake server that renames Total in every file of the shop
// at root, as the files are on disk.
func shopServer(root *string) *lsptest.Server {
	fake := lsptest.New()
	fake.Renames = true
	fake.Rename = func(_ context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		changes := map[uri.URI][]protocol.TextEdit{}
		for _, name := range shopUsing {
			path := filepath.Join(*root, name)
			b, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			for i, line := range strings.Split(string(b), "\n") {
				if at := strings.Index(line, "Total"); at >= 0 {
					changes[uri.File(path)] = append(changes[uri.File(path)], protoEdit(uint32(i), uint32(at), uint32(i), uint32(at+len("Total")), params.NewName))
				}
			}
		}
		return &protocol.WorkspaceEdit{Changes: changes}, nil
	}
	return fake
}

// openShop opens the shop's cart/cart.go under the fake server, or gopls.
func openShop(t *testing.T, gopls bool, options ...testOption) (*flatest.Driver[State], string) {
	t.Helper()
	root := restoreRoot(t, shopFiles)
	server := withLanguageServer(shopServer(&root))
	if gopls {
		server = withGopls(t)
	}
	d := launch(t, root, append([]testOption{server}, options...)...)
	d.State().settings.cfg.Keymap.Preset = "intellij"
	d.State().resolveKeys()
	openAll(t, d, "cart/cart.go")
	waitFor(t, d, "the language server", func(s *State) bool { return s.currentFile().lspVersion > 0 })
	return d, root
}

// withGopls runs the real gopls, or skips the test where there is none.
func withGopls(t *testing.T) testOption {
	t.Helper()
	if _, _, ok := lsp.FindServer("go"); !ok {
		t.Skip("gopls is not installed")
	}
	return func(d *deps) {
		d.lspServer = builtinLanguageServer
		d.lspFind = lsp.FindExecutable
	}
}

// renameTotal renames Total, from cart/cart.go, to Sum in every file.
func renameTotal(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 16}, false)
	d.Send(shift(flatte.KeyF6))
	d.Settle()
	typeText(d, "Sum")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the rename preview", func(s *State) bool { return s.renamePreview != nil && s.renamePreview.open })
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the rename", func(s *State) bool { return strings.Contains(s.notice, "Rename") })
}

// shopHas checks that every file using Total names want and not other on
// disk, but for the files in except.
func shopHas(t *testing.T, root, want, other string, except ...string) {
	t.Helper()
	for _, name := range shopUsing {
		w, o := want, other
		for _, e := range except {
			if e == name {
				w, o = other, want
			}
		}
		if text := readFile(t, root, name); !strings.Contains(text, w) || strings.Contains(text, o) {
			t.Errorf("%s on disk has not %s alone:\n%s", name, w, text)
		}
	}
}

// answerUndo waits for the question of a step over a whole refactoring and
// answers it with button.
func answerUndo(t *testing.T, d *flatest.Driver[State], button int) flatte.AlertDialog {
	t.Helper()
	waitFor(t, d, "the question", func(*State) bool { _, ok := d.Dialog(); return ok })
	dl, _ := d.Dialog()
	d.Answer(flatte.DialogResult{Button: button})
	d.Settle()
	return *dl.Alert
}

// A rename across files lands whole: the open files that had no unsaved
// edits are saved with the closed ones. One ⌘Z asks, naming it and its
// files, and takes it back in all of them; ⇧⌘Z makes it again.
func TestRenameLandsWholeAndComesBackWhole(t *testing.T) {
	t.Parallel()
	for _, gopls := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "gopls"}[gopls], func(t *testing.T) {
			t.Parallel()
			d, root := openShop(t, gopls)
			s := d.State()
			openAll(t, d, "api/handler.go", "cart/cart.go") // two open, two closed
			renameTotal(t, d)
			shopHas(t, root, "Sum", "Total")
			for _, f := range s.files {
				if f.doc.Dirty() || f.disk != nil {
					t.Errorf("%s is unsaved (%v) or differs from the disk (%v)", f.path, f.doc.Dirty(), f.disk)
				}
			}
			if gopls {
				goVet(t, root)
			}
			if !strings.Contains(s.notice, "4 files") {
				t.Errorf("notice %q", s.notice)
			}

			d.Send(cmdKey('z'))
			q := answerUndo(t, d, 1) // Cancel: nothing changes
			if q.Title != "Undo Rename Total → Sum in 4 files?" || strings.Join(q.Buttons, "|") != "Undo|Cancel" {
				t.Errorf("asked %+v", q)
			}
			shopHas(t, root, "Sum", "Total")

			// From another of its files.
			openAll(t, d, "api/handler.go")
			d.Send(cmdKey('z'))
			answerUndo(t, d, 0)
			shopHas(t, root, "Total", "Sum")
			for _, f := range s.files {
				if text := f.doc.Text().String(); f.doc.Dirty() || strings.Contains(text, "Sum") {
					t.Errorf("%s after undo: dirty %v\n%s", f.path, f.doc.Dirty(), text)
				}
			}
			if gopls {
				goVet(t, root)
				openAll(t, d, "cart/cart.go")
				renameTotal(t, d) // the server knows the closed files as they are now
				shopHas(t, root, "Sum", "Total")
				d.Send(cmdKey('z'))
				answerUndo(t, d, 0)
			}
			d.Send(cmdKey('z', flatte.ModShift))
			if q := answerUndo(t, d, 0); q.Title != "Redo Rename Total → Sum in 4 files?" {
				t.Errorf("asked %+v", q)
			}
			shopHas(t, root, "Sum", "Total")
		})
	}
}

func goVet(t *testing.T, root string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "vet", "./...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOFLAGS=-mod=mod")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go vet: %v\n%s", err, out)
	}
}

// A file closed when the refactoring was made, opened since, takes it back
// from there; a file closed since comes back too.
func TestUndoARefactoringFromAFileOpenedSince(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false)
	s := d.State()
	renameTotal(t, d)
	openAll(t, d, "cart/twice.go")
	s.closeTab("cart/cart.go", s.shared().each()[0].fx)
	d.Settle()
	d.Send(cmdKey('z'))
	answerUndo(t, d, 0)
	shopHas(t, root, "Total", "Sum")
	if f := s.currentFile(); f.doc.Dirty() || !strings.Contains(f.doc.Line(2), "Total") {
		t.Fatalf("twice.go: dirty %v, %q", f.doc.Dirty(), f.doc.Line(2))
	}
	openAll(t, d, "cart/cart.go") // as it was before, and Redo is still offered
	d.Send(cmdKey('z', flatte.ModShift))
	answerUndo(t, d, 0)
	shopHas(t, root, "Sum", "Total")
}

// A file with unsaved edits takes the refactoring in its editor alone, and
// the status says it is not saved.
func TestRenameLeavesUnsavedFilesUnsaved(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false)
	s := d.State()
	openAll(t, d, "api/handler.go")
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 4, Col: 49}, false)
	d.Send(key(flatte.KeyEnd))
	typeText(d, " // mine")
	openAll(t, d, "cart/cart.go")
	renameTotal(t, d)
	shopHas(t, root, "Sum", "Total", "api/handler.go")
	if text := f.doc.Line(4); !f.doc.Dirty() || !strings.Contains(text, "Sum") || !strings.HasSuffix(text, "// mine") {
		t.Fatalf("handler.go: dirty %v, %q", f.doc.Dirty(), text)
	}
	if !strings.Contains(s.notice, "handler.go has unsaved edits and was not saved") {
		t.Fatalf("notice %q", s.notice)
	}
	d.Send(cmdKey('z'))
	answerUndo(t, d, 0)
	shopHas(t, root, "Total", "Sum")
	if text := f.doc.Line(4); !f.doc.Dirty() || !strings.Contains(text, "Total") || !strings.HasSuffix(text, "// mine") {
		t.Fatalf("handler.go after undo: dirty %v, %q", f.doc.Dirty(), text)
	}
}

// A file changed since the refactoring, on disk or in its editor, stays as
// it is: the question and the status name it, the others go back.
func TestUndoARefactoringSkipsChangedFiles(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false)
	s := d.State()
	openAll(t, d, "api/handler.go", "cart/cart.go")
	renameTotal(t, d)
	path := filepath.Join(root, "cart/twice.go")
	agents := readFile(t, root, "cart/twice.go") + "\n// an agent was here\n"
	if err := os.WriteFile(path, []byte(agents), 0o600); err != nil {
		t.Fatal(err)
	}
	openAll(t, d, "api/handler.go")
	d.Send(key(flatte.KeyEnd))
	typeText(d, "/")
	openAll(t, d, "cart/cart.go")
	d.Send(cmdKey('z'))
	q := answerUndo(t, d, 0)
	if q.Title != "Undo Rename Total → Sum in 2 files?" || !strings.Contains(q.Message, "handler.go and twice.go have changed since and stay as they are") {
		t.Fatalf("asked %+v", q)
	}
	if got := readFile(t, root, "cart/twice.go"); got != agents {
		t.Fatalf("twice.go was written over:\n%s", got)
	}
	shopHas(t, root, "Total", "Sum", "cart/twice.go", "api/handler.go")
	if !strings.Contains(s.notice, "handler.go and twice.go") {
		t.Fatalf("notice %q", s.notice)
	}
}

// A write that fails half way puts back what was written before it: no
// file changes, on disk or in an editor, and the status says why.
func TestRenameThatCannotLandLeavesNothing(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false, func(d *deps) {
		save := d.savePath
		d.savePath = func(path, content string, was workspace.Version, target workspace.FileTarget) (workspace.Saved, error) {
			if strings.HasSuffix(path, "main.go") {
				return workspace.Saved{}, errors.New("disk full")
			}
			return save(path, content, was, target)
		}
	})
	s := d.State()
	renameTotal(t, d)
	shopHas(t, root, "Total", "Sum")
	if f := s.currentFile(); f.doc.Dirty() || strings.Contains(f.doc.Text().String(), "Sum") {
		t.Fatalf("cart.go changed though the rename did not land")
	}
	if !strings.Contains(s.notice, "disk full") {
		t.Fatalf("notice %q", s.notice)
	}
	if s.savingFiles() {
		t.Fatal("cart.go is still held as being saved")
	}
}

// An open file that changed on disk unnoticed refuses the refactoring
// whole.
func TestRenameRefusesAnOpenFileChangedOnDisk(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false)
	path := filepath.Join(root, "cart/cart.go")
	if err := os.WriteFile(path, []byte(shopFiles["cart/cart.go"]+"// Total\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	renameTotal(t, d)
	shopHas(t, root, "Total", "Sum")
	if s := d.State(); !strings.Contains(s.notice, "changed on disk") {
		t.Fatalf("notice %q", s.notice)
	}
}

// The local history keeps each file as it was before the refactoring and
// as it was before taking it back.
func TestRefactoringIsKeptInLocalHistory(t *testing.T) {
	t.Parallel()
	d, _ := openShop(t, false)
	s := d.State()
	renameTotal(t, d)
	d.Send(cmdKey('z'))
	answerUndo(t, d, 0)
	for _, name := range shopUsing {
		entries, err := s.localStore().History(name)
		if err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, e := range entries {
			labels = append(labels, e.Label)
		}
		all := strings.Join(labels, "|")
		if !strings.Contains(all, "Before Rename Total → Sum") || !strings.Contains(all, "Before Undo Rename Total → Sum") {
			t.Errorf("%s keeps %q", name, all)
		}
	}
}

// Penne dying between two files' writes: the next start says which files
// have the change and which not, and takes it back when asked.
func TestARefactoringCutShortIsTold(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, shopFiles)
	state := t.TempDir()
	after := func(name string) string { return strings.ReplaceAll(shopFiles[name], "Total", "Sum") }
	j := changeJournal{Name: "Rename Total → Sum"}
	for _, name := range shopUsing {
		j.Files = append(j.Files, journalFile{Disk: filepath.Join(root, name), Before: shopFiles[name], After: after(name)})
	}
	dir := localhist.Dir(state, root)
	if _, err := j.write(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"api/handler.go", "cart/cart.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(after(name)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := launch(t, root, func(d *deps) { d.stateDir = func() (string, error) { return state, nil } })
	q := answerUndo(t, d, 0)
	if q.Title != "Rename Total → Sum was cut short" || !strings.Contains(q.Message, "cart.go and handler.go have it") || !strings.Contains(q.Message, "main.go and twice.go do not") {
		t.Fatalf("told %+v", q)
	}
	shopHas(t, root, "Total", "Sum")
	if left, _ := filepath.Glob(filepath.Join(dir, "change-*.json")); len(left) != 0 {
		t.Fatalf("the journal stayed: %v", left)
	}
}
