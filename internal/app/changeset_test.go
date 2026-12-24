package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/localhist"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/testwait"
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

// Undo in the very file that changed on disk since asks as from any other:
// that file is among those that stay, never the only one taken back.
func TestUndoARefactoringFromTheChangedFile(t *testing.T) {
	t.Parallel()
	for _, seen := range []bool{true, false} { // Penne has noticed the disk's version, or not yet
		t.Run(fmt.Sprint(seen), func(t *testing.T) {
			t.Parallel()
			d, root := openShop(t, false)
			s := d.State()
			renameTotal(t, d)
			agents := readFile(t, root, "cart/cart.go") + "\n// an agent was here\n"
			if err := os.WriteFile(filepath.Join(root, "cart/cart.go"), []byte(agents), 0o600); err != nil {
				t.Fatal(err)
			}
			f := s.currentFile()
			look := func() {
				s.checkDisk([]*openFile{f.openFile}, s.shared().each()[0].fx)
				waitFor(t, d, "the disk's version", func(*State) bool { return f.stale() })
			}
			if seen {
				look()
			}
			d.Send(cmdKey('z'))
			q := answerUndo(t, d, 0)
			if q.Title != "Undo Rename Total → Sum in 3 files?" || !strings.Contains(q.Message, "cart.go has changed since and stays as it is") {
				t.Fatalf("asked %+v", q)
			}
			shopHas(t, root, "Total", "Sum", "cart/cart.go")
			if got := readFile(t, root, "cart/cart.go"); got != agents || f.doc.Dirty() || !strings.Contains(f.doc.Line(4), "Sum") {
				t.Fatalf("cart.go: dirty %v, %q, on disk\n%s", f.doc.Dirty(), f.doc.Line(4), got)
			}
			if !seen {
				look()
			}
			d.Send(cmdKey('z')) // nothing is left but this file
			waitFor(t, d, "the reason", func(s *State) bool { return s.notice == "cart.go changed on disk: choose a version first" })
			if f.doc.Dirty() || !strings.Contains(f.doc.Line(4), "Sum") {
				t.Fatalf("cart.go stepped alone: %q", f.doc.Line(4))
			}
		})
	}
}

// A write that fails half way puts back what was written before it: no
// file changes, on disk or in an editor, and the status says why.
func TestRenameThatCannotLandLeavesNothing(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false, func(d *deps) {
		place, n := d.placePrepared, 0
		d.placePrepared = func(p *workspace.Pending) (workspace.Saved, error) {
			if n++; n == 3 {
				return workspace.Saved{}, errors.New("disk full")
			}
			return place(p)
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
	if s.saveWait() != "" {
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
		j.Files = append(j.Files, journalFile{Disk: filepath.Join(root, name), Before: shopFiles[name], Was: hexSum(shopFiles[name]), Made: hexSum(after(name))})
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

// held makes the saves of a test wait while hold is set, until free.
type heldSaves struct {
	mu   sync.Mutex
	gate chan struct{}
}

func (h *heldSaves) hold() { h.mu.Lock(); h.gate = make(chan struct{}); h.mu.Unlock() }
func (h *heldSaves) free() { h.mu.Lock(); close(h.gate); h.gate = nil; h.mu.Unlock() }
func (h *heldSaves) option(d *deps) {
	save := d.savePath
	d.savePath = func(p, c string, was workspace.Version, target workspace.FileTarget) (workspace.Saved, error) {
		h.mu.Lock()
		gate := h.gate
		h.mu.Unlock()
		if gate != nil {
			<-gate
		}
		return save(p, c, was, target)
	}
}

// rewriteStep is a step that makes f, in window w, say lines.
func rewriteStep(w hubWindow, f *openFile, lines ...string) changeStep {
	text := f.doc.Text().WithLines(lines)
	st := changeStep{name: baseName(f.path), path: w.s.diskPath(f.path), win: w, file: f, version: f.doc.Version(), edit: func(w hubWindow, f *openFile) {
		last := f.doc.Lines() - 1
		w.s.replaceInFile(f, []editor.Replacement{{To: buffer.Pos{Line: last, Col: len(f.doc.Line(last))}, Text: strings.Join(lines, "\n")}}, w.fx)
	}}
	if f.savedWith() {
		st.disk = w.s.saveEdit(f, text)
	}
	return st
}

// A window that closes while its change is written into a file only another
// window has goes once the change has landed there: the file is saved, shows
// the change and can be saved again.
func TestWindowCloseWaitsForAChangeBeingWritten(t *testing.T) {
	t.Parallel()
	var held heldSaves
	d, sh, first, second, disk := sharedWindows(t, held.option)
	focusWindow(d, first)
	first.s.closeTab("sub/x.txt", first.fx)
	d.Settle()
	w, f := first.s.windowFile(disk, first.fx)
	if f == nil || w.s != second.s {
		t.Fatal("not the other window's")
	}
	held.hold()
	made := false
	first.s.runSteps("Rename", []changeStep{rewriteStep(w, f, "ONE", "two")}, first.fx, func(_ *State, err error) { made = err == nil })
	d.Send(flatte.WindowEvent{Window: first.id, Kind: flatte.WindowCloseRequest})
	if sh.windows[first.id] == nil {
		t.Fatal("closed with the change still being written")
	}
	if !strings.Contains(first.s.notice, "Rename") {
		t.Errorf("notice %q", first.s.notice)
	}
	held.free()
	d.Settle()
	if sh.windows[first.id] != nil || !made {
		t.Fatalf("closed %v, made %v", sh.windows[first.id] == nil, made)
	}
	focusWindow(d, second)
	if f.saving || f.doc.Dirty() || f.doc.Line(0) != "ONE" {
		t.Fatalf("saving %v, dirty %v, %q", f.saving, f.doc.Dirty(), f.doc.Line(0))
	}
	typeIn(d, "Z")
	d.Send(cmdKey('s'))
	d.Settle()
	if got := readFile(t, "", disk); !strings.HasPrefix(got, "ZONE") {
		t.Fatalf("saved %q", got)
	}
}

// Quitting while a change is written waits for it, so the file with unsaved
// edits is kept with the change the others have.
func TestQuitWaitsForAChangeBeingWritten(t *testing.T) {
	t.Parallel()
	var held heldSaves
	root := restoreRoot(t, map[string]string{"a.txt": "old\n", "b.txt": "old\n"})
	dir := withState(t)
	d := launch(t, root, stateAt(dir), held.option)
	openAll(t, d, "a.txt")
	typeText(d, "x")
	s := d.State()
	w := s.shared().each()[0]
	held.hold()
	other := s.diskPath("b.txt")
	s.runSteps("Rename", []changeStep{
		rewriteStep(w, s.currentFile().openFile, "xnew"),
		{name: "b.txt", path: other, disk: &diskEdit{disk: other, change: func(text buffer.Text) (buffer.Text, error) { return text.WithLines([]string{"new"}), nil }}},
	}, w.fx, func(*State, error) {})
	d.Send(flatte.QuitRequest{})
	if d.Quit() {
		t.Fatal("quit with the change half made")
	}
	held.free()
	d.Settle()
	if !d.Quit() {
		t.Fatal("did not quit once it was written")
	}
	d.Close()
	d = launch(t, root, stateAt(dir))
	if f := d.State().files["a.txt"]; f == nil || f.doc.Line(0) != "xnew" || !f.doc.Dirty() || readFile(t, root, "b.txt") != "new\n" {
		t.Fatalf("a.txt came back as %q, dirty %v; b.txt %q", f.doc.Text().String(), f.doc.Dirty(), readFile(t, root, "b.txt"))
	}
}

// A second change started while the first is written is refused: it was
// planned on texts that are going. The first lands whole.
func TestASecondChangeWaitsForTheFirst(t *testing.T) {
	t.Parallel()
	var held heldSaves
	root := restoreRoot(t, map[string]string{"a.txt": "old\n"})
	d := launch(t, root, held.option)
	openAll(t, d, "a.txt")
	s := d.State()
	f, w := s.currentFile().openFile, s.shared().each()[0]
	held.hold()
	var first, second error
	s.runSteps("Rename", []changeStep{rewriteStep(w, f, "first")}, w.fx, func(_ *State, err error) { first = err })
	s.runSteps("Move", []changeStep{rewriteStep(w, f, "second")}, w.fx, func(_ *State, err error) { second = err })
	held.free()
	d.Settle()
	if first != nil || second == nil || !strings.Contains(second.Error(), "Rename is still being written") {
		t.Fatalf("first %v, second %v", first, second)
	}
	if got := readFile(t, root, "a.txt"); got != "first\n" || f.doc.Dirty() {
		t.Fatalf("a.txt %q, dirty %v", got, f.doc.Dirty())
	}
}

func hexSum(text string) string { return fmt.Sprintf("%x", workspace.VersionOf(text).Sum) }

// preparedLeft is the files a change left beside those it was for.
func preparedLeft(t *testing.T, root string) (out []string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if strings.Contains(filepath.Base(path), ".penne-") {
			out = append(out, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A folder that cannot be written stops the change before any file has it,
// and nothing is left beside the others.
func TestAChangeIntoAReadOnlyFolderChangesNothing(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a folder's mode does not stop writes there")
	}
	saves := 0
	d, root := openShop(t, false, func(d *deps) {
		save := d.savePath
		d.savePath = func(path, content string, was workspace.Version, target workspace.FileTarget) (workspace.Saved, error) {
			saves++
			return save(path, content, was, target)
		}
	})
	locked := filepath.Join(root, "cmd/shop")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	renameTotal(t, d)
	shopHas(t, root, "Total", "Sum")
	if s := d.State(); !strings.Contains(s.notice, "main.go: permission denied") {
		t.Errorf("notice %q", s.notice)
	}
	if left := preparedLeft(t, root); len(left) > 0 || saves != 0 {
		t.Errorf("left %v, %d files written and put back", left, saves)
	}
	if err := os.Chmod(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 16}, false)
	renameTotal(t, d)
	shopHas(t, root, "Sum", "Total")
}

// A file that becomes a link while the change is planned refuses it whole;
// two paths to one file are one edit.
func TestAChangeAndLinks(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "old\n", "b.txt": "old\n", "far.txt": "old\n"}))
	at := func(name string) string { return filepath.Join(root, name) }
	edit := func(name, to string) diskEdit {
		return diskEdit{disk: at(name), change: func(text buffer.Text) (buffer.Text, error) { return text.WithLines([]string{to}), nil }}
	}
	w := changeWrite{name: "Rename", root: root, disk: diskWriter{save: workspace.SavePath, now: time.Now, place: func(p *workspace.Pending) (workspace.Saved, error) {
		if err := os.Remove(at("b.txt")); err == nil { // before the first is placed
			if err := os.Symlink("far.txt", at("b.txt")); err != nil {
				t.Fatal(err)
			}
		}
		return p.Place()
	}}}
	if _, err := w.together([]diskEdit{edit("a.txt", "new"), edit("b.txt", "new")}); err == nil {
		t.Fatal("written through a link made meanwhile")
	}
	for _, name := range []string{"a.txt", "far.txt"} {
		if got := readFile(t, root, name); got != "old\n" {
			t.Errorf("%s %q", name, got)
		}
	}
	w.disk.place = (*workspace.Pending).Place
	written, err := w.together([]diskEdit{edit("b.txt", "new"), edit("far.txt", "new"), edit("a.txt", "new")})
	if err != nil || len(written.files) != 3 || readFile(t, root, "far.txt") != "new\n" {
		t.Fatalf("%d written, %v", len(written.files), err)
	}
	if fi, err := os.Lstat(at("b.txt")); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v %v", fi, err)
	}
	if _, err := w.together(putBack(written.files)); err != nil || readFile(t, root, "far.txt") != "old\n" || readFile(t, root, "a.txt") != "old\n" {
		t.Fatalf("not put back: %v", err)
	}
	if _, err := w.together([]diskEdit{edit("b.txt", "one"), edit("far.txt", "two")}); err == nil || readFile(t, root, "far.txt") != "old\n" {
		t.Fatalf("two texts for one file: %v", err)
	}
	if left := preparedLeft(t, root); len(left) > 0 {
		t.Errorf("left %v", left)
	}
}

// TestChangeKilled is the process TestARefactoringKilledHalfWay kills.
func TestChangeKilled(t *testing.T) {
	root, state := os.Getenv("PENNE_TEST_KILL_ROOT"), os.Getenv("PENNE_TEST_KILL_STATE")
	if root == "" {
		t.Skip("run by TestARefactoringKilledHalfWay")
	}
	var edits []diskEdit
	for _, name := range shopUsing {
		edits = append(edits, diskEdit{disk: filepath.Join(root, name), change: func(text buffer.Text) (buffer.Text, error) {
			return buffer.FromString(strings.ReplaceAll(text.String(), "Total", "Sum")), nil
		}})
	}
	n := 0
	w := changeWrite{name: "Rename Total → Sum", root: root, store: localhist.Open(localhist.Dir(state, root), localhist.DefaultLimits, nil),
		disk: diskWriter{save: workspace.SavePath, now: time.Now, place: func(p *workspace.Pending) (workspace.Saved, error) {
			if n++; n == 3 {
				self, _ := os.FindProcess(os.Getpid())
				_ = self.Kill()
				select {}
			}
			return p.Place()
		}}}
	_, _ = w.together(edits)
}

// Penne killed between two writes: the next start tells it, takes it back,
// and leaves nothing it had prepared.
func TestARefactoringKilledHalfWay(t *testing.T) {
	t.Parallel()
	root, state := restoreRoot(t, shopFiles), withState(t)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChangeKilled$")
	cmd.Env = append(os.Environ(), "PENNE_TEST_KILL_ROOT="+root, "PENNE_TEST_KILL_STATE="+state)
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("it was not killed: %s", out)
	}
	shopHas(t, root, "Sum", "Total", shopUsing[2], shopUsing[3])
	if left := preparedLeft(t, root); len(left) != 2 {
		t.Fatalf("prepared %v", left)
	}
	d := launch(t, root, stateAt(state))
	answerUndo(t, d, 0)
	shopHas(t, root, "Total", "Sum")
	if left := preparedLeft(t, root); len(left) > 0 {
		t.Errorf("left %v", left)
	}
}

// cutShortShop is a shop Penne stopped renaming Total in, after two files:
// the journal is in state.
func cutShortShop(t *testing.T, state string, unsaved ...string) (root, dir string) {
	t.Helper()
	root = restoreRoot(t, shopFiles)
	j := changeJournal{Name: "Rename Total → Sum", Unsaved: unsaved}
	for i, name := range shopUsing {
		after := strings.ReplaceAll(shopFiles[name], "Total", "Sum")
		j.Files = append(j.Files, journalFile{Disk: filepath.Join(root, name), Before: shopFiles[name], Was: hexSum(shopFiles[name]), Made: hexSum(after)})
		if i < 2 || len(unsaved) > 0 {
			putFile(t, filepath.Join(root, name), after)
		}
	}
	dir = localhist.Dir(state, root)
	if _, err := j.write(dir); err != nil {
		t.Fatal(err)
	}
	return root, dir
}

// Take It Back works in the files opened before the journal was read, and
// in one with steps of its own since; the journal goes only once the files
// are back.
func TestTakeItBackInOpenFiles(t *testing.T) {
	t.Parallel()
	for _, own := range []bool{false, true} {
		t.Run(fmt.Sprint("own steps ", own), func(t *testing.T) {
			t.Parallel()
			state := withState(t)
			root, dir := cutShortShop(t, state)
			var fail atomic.Bool
			journals, _ := filepath.Glob(filepath.Join(dir, journalPattern))
			kept, err := os.ReadFile(journals[0])
			if err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(journals[0])
			d := launch(t, root, stateAt(state), func(d *deps) {
				d.placePrepared = func(p *workspace.Pending) (workspace.Saved, error) {
					if fail.Load() {
						return workspace.Saved{}, errors.New("disk full")
					}
					return p.Place()
				}
			})
			openAll(t, d, "cart/cart.go")
			s := d.State()
			if own {
				typeText(d, "x")
				d.Send(key(flatte.KeyBackspace))
				d.Send(cmdKey('s'))
				d.Settle()
			}
			putFile(t, journals[0], string(kept))
			fail.Store(true)
			s.recoverChanges(s.shared().each()[0].fx)
			answerUndo(t, d, 0)
			if _, err := os.Stat(journals[0]); err != nil || !strings.Contains(s.notice, "disk full") {
				t.Fatalf("the change is still half made and the journal went (%v); notice %q", err, s.notice)
			}
			fail.Store(false)
			s.recoverChanges(s.shared().each()[0].fx)
			answerUndo(t, d, 0)
			shopHas(t, root, "Total", "Sum")
			if f := s.currentFile(); f.doc.Dirty() || !strings.Contains(f.doc.Text().String(), "Total") {
				t.Errorf("cart.go: dirty %v\n%s", f.doc.Dirty(), f.doc.Text().String())
			}
			if s.notice != "Undo Rename Total → Sum: 2 files" {
				t.Errorf("notice %q", s.notice)
			}
			if left, _ := filepath.Glob(filepath.Join(dir, journalPattern)); len(left) != 0 {
				t.Errorf("the journal stayed: %v", left)
			}
			d.Send(flatte.MenuEvent{ID: mRedo}) // whichever way it went back
			answerUndo(t, d, 0)
			if got := readFile(t, root, "cart/cart.go"); !strings.Contains(got, "Sum") || s.currentFile().doc.Dirty() {
				t.Errorf("after Redo: %s", got)
			}
		})
	}
}

// A change in every file on disk whose unsaved file Penne had not kept yet
// is told too.
func TestACutShortChangeNamesUnsavedFiles(t *testing.T) {
	t.Parallel()
	state := withState(t)
	root, _ := cutShortShop(t, state, "draft.go")
	d := launch(t, root, stateAt(state))
	if q := answerUndo(t, d, 1); !strings.Contains(q.Message, "draft.go had unsaved edits and may not have it.") {
		t.Fatalf("told %+v", q)
	}
	shopHas(t, root, "Sum", "Total")
}

// A change that leaves a file unsaved is forgotten by the journal only once
// the kept state has that file with it.
func TestAChangeIsForgottenOnceTheDraftsAreKept(t *testing.T) {
	t.Parallel()
	state := withState(t)
	d, root := openShop(t, false, stateAt(state))
	openAll(t, d, "api/handler.go")
	d.Send(key(flatte.KeyEnd))
	typeText(d, " // mine")
	openAll(t, d, "cart/cart.go")
	renameTotal(t, d)
	d.Settle()
	if left, _ := filepath.Glob(filepath.Join(localhist.Dir(state, root), journalPattern)); len(left) != 0 || d.State().shared().changing() != "" {
		t.Fatalf("not settled: %v, %q", left, d.State().shared().changing())
	}
	d.Close() // as if killed: no quit
	s := launch(t, root, stateAt(state)).State()
	if f := s.files["api/handler.go"]; f == nil || !strings.Contains(f.doc.Text().String(), "Sum") || !f.doc.Dirty() {
		t.Fatal("the unsaved file came back without the change")
	}
}

// A file closed while a change is written into it takes it back with the
// others.
func TestAFileClosedDuringAChange(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false)
	s := d.State()
	openAll(t, d, "cart/twice.go", "cart/cart.go")
	var edit lsp.WorkspaceEdit
	for _, name := range shopUsing {
		for i, line := range strings.Split(shopFiles[name], "\n") {
			if at := strings.Index(line, "Total"); at >= 0 {
				from, to := lsp.Position{Line: uint32(i), Character: uint32(at)}, lsp.Position{Line: uint32(i), Character: uint32(at + len("Total"))}
				edit.Files = append(edit.Files, lsp.FileEdit{URI: string(uri.File(filepath.Join(root, name))), Edits: []lsp.TextEdit{{Range: lsp.Range{Start: from, End: to}, NewText: "Sum"}}})
			}
		}
	}
	fx := s.shared().each()[0].fx
	s.applyWorkspaceEdit(edit, editBase{label: "Rename Total → Sum"}, fx, func(_ *State, ok bool, reason string) {
		if !ok {
			t.Error(reason)
		}
	})
	s.closeTab("cart/twice.go", fx)
	waitFor(t, d, "the rename", func(s *State) bool { return strings.Contains(s.notice, "Rename") })
	shopHas(t, root, "Sum", "Total")
	d.Send(cmdKey('z'))
	if q := answerUndo(t, d, 0); q.Title != "Undo Rename Total → Sum in 4 files?" {
		t.Errorf("asked %+v", q)
	}
	shopHas(t, root, "Total", "Sum")
}

// Undo of a refactoring while a file of it is being saved: the others go
// back on disk, that one in its editor, and it can be saved.
func TestUndoARefactoringDuringASave(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false)
	s := d.State()
	openAll(t, d, "api/handler.go")
	d.Send(key(flatte.KeyEnd))
	typeText(d, " // mine")
	openAll(t, d, "cart/cart.go")
	renameTotal(t, d)
	fx := s.shared().each()[0].fx
	d.Send(cmdKey('z'))
	waitFor(t, d, "the question", func(*State) bool { _, ok := d.Dialog(); return ok })
	f := s.files["api/handler.go"]
	s.saveFile(f, fx)
	if !f.saving {
		t.Fatal("not saving")
	}
	answerUndo(t, d, 0)
	text := f.doc.Text().String()
	if !strings.Contains(text, "Total") || f.saving || !f.doc.Dirty() {
		t.Fatalf("handler.go: saving %v, dirty %v\n%s", f.saving, f.doc.Dirty(), text)
	}
	if !strings.Contains(s.notice, "handler.go") {
		t.Errorf("notice %q does not say it is unsaved", s.notice)
	}
	shopHas(t, root, "Total", "Sum", "api/handler.go")
	s.saveFile(f, fx)
	d.Settle()
	shopHas(t, root, "Total", "Sum")
	if f.doc.Dirty() || f.disk != nil {
		t.Fatalf("dirty %v, disk %v", f.doc.Dirty(), f.disk)
	}
}

// An edit typed while the change is written takes it out of every file
// again, and the edited file can be saved.
func TestTypingDuringAChangeTakesItBack(t *testing.T) {
	t.Parallel()
	state := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "old\n", "b.txt": "old\n"})
	d := launch(t, root, stateAt(state))
	openAll(t, d, "a.txt", "b.txt")
	s := d.State()
	w := s.shared().each()[0]
	a, b := s.files["a.txt"], s.files["b.txt"]
	var failed error
	s.runSteps("Rename", []changeStep{rewriteStep(w, a, "new"), rewriteStep(w, b, "new")}, w.fx, func(_ *State, err error) { failed = err })
	s.replaceInFile(b, []editor.Replacement{{Text: "typed "}}, w.fx)
	d.Settle()
	if failed == nil || !strings.Contains(failed.Error(), "b.txt was edited meanwhile") {
		t.Fatalf("told %v", failed)
	}
	if x, y := readFile(t, root, "a.txt"), readFile(t, root, "b.txt"); x != "old\n" || y != "old\n" || a.doc.Line(0) != "old" {
		t.Fatalf("on disk %q, %q; a.txt shows %q", x, y, a.doc.Line(0))
	}
	s.saveFile(b, w.fx)
	d.Settle()
	if got := readFile(t, root, "b.txt"); got != "typed old\n" || b.doc.Dirty() || b.disk != nil {
		t.Fatalf("b.txt %q, dirty %v", got, b.doc.Dirty())
	}
	if left, _ := filepath.Glob(filepath.Join(localhist.Dir(state, root), journalPattern)); len(left) != 0 {
		t.Fatalf("the journal stayed: %v", left)
	}
}

// A file renamed in Files as the change lands keeps its new place: it can
// be saved there.
func TestRenamingAFileDuringAChange(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "old\n", "b.txt": "old\n"})
	d := launch(t, root)
	openAll(t, d, "a.txt")
	s := d.State()
	w, f := s.shared().each()[0], s.files["a.txt"]
	other := s.diskPath("b.txt")
	var failed error
	s.runSteps("Rename", []changeStep{rewriteStep(w, f, "new"), {name: "b.txt", path: other, disk: &diskEdit{disk: other,
		change: func(text buffer.Text) (buffer.Text, error) { return text.WithLines([]string{"new"}), nil }}}}, w.fx, func(_ *State, err error) { failed = err })
	selectPath(t, d, "a.txt")
	s.beginTreeRename("a.txt")
	typeText(d, "c")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	got, other2 := readFile(t, root, "c.txt"), readFile(t, root, "b.txt")
	if got != other2 {
		t.Fatalf("c.txt %q, b.txt %q (%v)", got, other2, failed)
	}
	s.replaceInFile(f, []editor.Replacement{{Text: "x"}}, w.fx)
	s.saveFile(f, w.fx)
	d.Settle()
	if text := readFile(t, root, "c.txt"); !strings.Contains(text, "x") || f.doc.Dirty() || f.saveErr != nil {
		t.Fatalf("c.txt %q, dirty %v, %v", text, f.doc.Dirty(), f.saveErr)
	}
}

// A change too large to take back that is cut short is told, and offers
// only what can be done.
func TestALargeChangeCutShortIsTold(t *testing.T) {
	t.Parallel()
	state := withState(t)
	root := restoreRoot(t, shopFiles)
	j := changeJournal{Name: "Rename Total → Sum", Large: true}
	for i, name := range shopUsing {
		after := strings.ReplaceAll(shopFiles[name], "Total", "Sum")
		j.Files = append(j.Files, journalFile{Disk: filepath.Join(root, name), Was: hexSum(shopFiles[name]), Made: hexSum(after)})
		if i < 2 {
			putFile(t, filepath.Join(root, name), after)
		}
	}
	dir := localhist.Dir(state, root)
	if _, err := j.write(dir); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(state))
	q := answerUndo(t, d, 0)
	if !strings.Contains(q.Message, "main.go and twice.go do not. It was too large to take back.") || len(q.Buttons) != 1 {
		t.Fatalf("told %+v", q)
	}
	shopHas(t, root, "Sum", "Total", shopUsing[2], shopUsing[3])
	if left, _ := filepath.Glob(filepath.Join(dir, journalPattern)); len(left) != 0 {
		t.Fatalf("the journal stayed: %v", left)
	}
}

// The journal of a change being written, by this Penne or another, is not
// one cut short.
func TestAJournalBeingWrittenIsNotCutShort(t *testing.T) {
	t.Parallel()
	state := withState(t)
	_, dir := cutShortShop(t, state)
	journals, _ := filepath.Glob(filepath.Join(dir, journalPattern))
	locked, end := make(chan struct{}), make(chan struct{})
	go func() {
		_ = lockChanges(dir, func() error {
			close(locked)
			<-end
			return os.Remove(journals[0]) // it landed
		})
	}()
	<-locked
	found := make(chan int, 1)
	go func() { found <- len(readCutShort(dir)) }()
	close(end)
	if n := <-found; n != 0 {
		t.Fatalf("%d told", n)
	}
}

// One file on disk and one with unsaved edits are two: cut short between
// them is noted too.
func TestAChangeInOneSavedAndOneUnsavedFileIsNoted(t *testing.T) {
	t.Parallel()
	state := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "old\n"})
	store := localhist.Open(localhist.Dir(state, root), localhist.DefaultLimits, nil)
	w := changeWrite{name: "Rename", root: root, disk: diskWriter{save: workspace.SavePath, now: time.Now, place: (*workspace.Pending).Place}, store: store, unsaved: []string{"b.txt"}}
	if _, err := w.together([]diskEdit{{disk: filepath.Join(root, "a.txt"), change: func(text buffer.Text) (buffer.Text, error) { return text.WithLines([]string{"new"}), nil }}}); err != nil {
		t.Fatal(err)
	}
	if cut := readCutShort(store.Folder()); len(cut) != 1 || cut[0].message() != "Penne stopped while making it: a.txt has it. b.txt had unsaved edits and may not have it." {
		t.Fatalf("told %+v", cut)
	}
}

// readOnlyShop makes files of the shop read-only.
func readOnlyShop(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(root, name)
		if err := os.Chmod(path, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	}
}

// startRename renames Total to Sum from cart/cart.go up to where it writes
// or asks.
func startRename(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 16}, false)
	d.Send(shift(flatte.KeyF6))
	d.Settle()
	typeText(d, "Sum")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the rename preview", func(s *State) bool { return s.renamePreview != nil && s.renamePreview.open })
	d.Send(key(flatte.KeyEnter))
}

// A refactoring names its read-only files, open and closed, in one question
// before any file is written: Cancel changes nothing; going on writes them,
// and neither Undo nor a save of them asks again.
func TestARefactoringAsksAboutReadOnlyFiles(t *testing.T) {
	t.Parallel()
	for _, button := range []int{1, 0} {
		t.Run([]string{"go on", "cancel"}[button], func(t *testing.T) {
			t.Parallel()
			d, root := openShop(t, false)
			s := d.State()
			readOnlyShop(t, root, "api/handler.go", "cart/twice.go")
			openAll(t, d, "api/handler.go", "cart/cart.go")
			startRename(t, d)
			waitFor(t, d, "the question", func(*State) bool { _, ok := d.Dialog(); return ok })
			shopHas(t, root, "Total", "Sum")
			q := answerUndo(t, d, button)
			if q.Title != "2 files are read-only. Change them anyway?" || q.Message != "Rename Total → Sum changes handler.go and twice.go." {
				t.Errorf("asked %+v", q)
			}
			if button == 1 {
				shopHas(t, root, "Total", "Sum")
				if s.saveWait() != "" || s.currentFile().doc.Dirty() || !strings.Contains(s.notice, "cancelled") {
					t.Errorf("saving %q, notice %q", s.saveWait(), s.notice)
				}
				return
			}
			shopHas(t, root, "Sum", "Total")
			if mode := diskMode(t, filepath.Join(root, "cart/twice.go")); mode != 0o444 {
				t.Errorf("mode %v", mode)
			}
			d.Send(cmdKey('z'))
			if q := answerUndo(t, d, 0); !strings.HasPrefix(q.Title, "Undo ") {
				t.Errorf("asked %+v", q)
			}
			if dlg, ok := d.Dialog(); ok {
				t.Fatalf("asked again: %+v", dlg.Alert)
			}
			shopHas(t, root, "Total", "Sum")
			openAll(t, d, "cart/twice.go")
			typeText(d, "/")
			d.Send(cmdKey('s'))
			d.Settle()
			if _, ok := d.Dialog(); ok || s.currentFile().doc.Dirty() {
				t.Error("a save of it asked again")
			}
		})
	}
}

// A file the user said to save anyway is not asked about by a change, even
// once its tab is closed; one that is not read-only never is.
func TestAChangeAfterSavingAReadOnlyFileDoesNotAsk(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false)
	readOnlyShop(t, root, "cart/twice.go")
	s := d.State()
	openAll(t, d, "cart/twice.go")
	typeText(d, "/")
	d.Send(key(flatte.KeyBackspace))
	typeText(d, "\n")
	d.Send(cmdKey('s'))
	d.Settle()
	answerUndo(t, d, 0) // Save
	s.closeTab("cart/twice.go", s.shared().each()[0].fx)
	d.Settle()
	openAll(t, d, "cart/cart.go")
	renameTotal(t, d)
	if dlg, ok := d.Dialog(); ok {
		t.Fatalf("asked %+v", dlg.Alert)
	}
	shopHas(t, root, "Sum", "Total")
}

// One question covers a change too large to undo with read-only files.
func TestOneQuestionForAChange(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, false, func(d *deps) { d.undoLimit = 60 })
	readOnlyShop(t, root, "cart/twice.go")
	startRename(t, d)
	q := answerUndo(t, d, 0)
	if q.Title != "Go on without Undo?" || !strings.HasSuffix(q.Message, "twice.go is read-only.") {
		t.Errorf("asked %+v", q)
	}
	if dlg, ok := d.Dialog(); ok {
		t.Fatalf("asked again: %+v", dlg.Alert)
	}
	shopHas(t, root, "Sum", "Total")
}

// Penne's changes across files while an agent's call waits to be allowed
// are the user's, however they are written: a review of the session does
// not take them for its own, and Reject asks. One put back leaves the
// session's edit its own.
func TestAChangeDuringAnAgentsCallIsTheUsers(t *testing.T) {
	t.Parallel()
	change := func(a *liveAgent) {
		s := a.d.State()
		var steps []changeStep
		for _, name := range []string{"a.txt", "b.txt"} {
			if f := s.files[name]; f != nil {
				lines := strings.Split(strings.TrimSuffix(strings.Replace(listBase, "nine", "MINE", 1), "\n"), "\n")
				steps = append(steps, rewriteStep(s.shared().each()[0], f, lines...))
				continue
			}
			steps = append(steps, changeStep{name: name, path: s.diskPath(name), disk: &diskEdit{disk: s.diskPath(name), change: func(text buffer.Text) (buffer.Text, error) {
				return text.WithLines(strings.Split(strings.Replace(text.String(), "nine", "MINE", 1), "\n")), nil
			}}})
		}
		set := &changeSet{name: "Rename"}
		for _, st := range steps {
			set.files = append(set.files, &changedFile{disk: st.path})
		}
		s.runSteps("Rename", steps, a.fx, func(s *State, err error) {
			if err != nil {
				a.t.Error(err)
			}
			for i, c := range set.files {
				c.landed(steps[i])
			}
			s.shared().keepChange(set, undoLimit)
		})
		a.d.Settle()
	}
	for name, c := range map[string]struct {
		run  func(a *liveAgent)
		back bool
	}{
		"closed files": {run: change},
		"an open file": {run: func(a *liveAgent) { openAll(a.t, a.d, "a.txt"); change(a) }},
		"a file a command waits for": {run: func(a *liveAgent) {
			openAll(a.t, a.d, "a.txt")
			a.d.State().command.waits = map[string][]*commandWait{"a.txt": {{}}}
			change(a)
			delete(a.d.State().command.waits, "a.txt")
		}},
		"Replace in Files": {run: func(a *liveAgent) { replaceAll(a.t, a.d, "nine", "MINE"); a.d.Send(key(flatte.KeyEscape)) }},
		"undone": {back: true, run: func(a *liveAgent) {
			openAll(a.t, a.d, "a.txt")
			change(a)
			a.d.Send(flatte.MenuEvent{ID: mUndo})
			answerUndo(a.t, a.d, 0)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := follow(t, listRepo(t, nil), stateAt(withState(t)))
			a.start()
			in := map[string]any{"file_path": filepath.Join(a.root, "a.txt")}
			a.report("PreToolUse", "tool_name", "Edit", "tool_input", in)
			c.run(a)
			now := readFile(t, a.root, "a.txt")
			if strings.Contains(now, "MINE") == c.back {
				t.Fatalf("a.txt has %q", now)
			}
			a.write("a.txt", strings.Replace(now, "two", "TWO", 1)) // allowed: the call's own edit
			a.report("PostToolUse", "tool_name", "Edit", "tool_input", in)
			tick(a.d)
			s := a.d.State()
			dv := diffView{path: "a.txt", review: "a"}
			store := s.localStore()
			first, ok, err := store.Baseline("a", "a.txt")
			if err != nil || !ok {
				t.Fatal("no baseline", err)
			}
			unsure, later := othersText(t.Context(), store, dv.path, filepath.Join(a.root, "a.txt"), "a", "HEAD", first)
			if mine := unsure != "" || later; mine == c.back {
				t.Fatalf("unsure %q, later %v", unsure, later)
			}
		})
	}
}

// Bookmarks and Go Back's places in a closed file move with the lines a
// change across files put above them, and back with Undo; in a file open
// elsewhere they move once.
func TestAChangeMovesMarksInClosedFiles(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "one\ntwo\nthree\n", "b.txt": "one\ntwo\nthree\n", "c.txt": "c\n"})
	d := launch(t, root)
	openAll(t, d, "a.txt")
	s := d.State()
	fx := s.shared().each()[0].fx
	diffed := diffTab(diffKey("b.txt", "HEAD"))
	s.bookmarks = []restore.Bookmark{{Path: "a.txt", Line: 2}, {Path: "b.txt", Line: 2}, {Path: "b.txt", Line: 0, Key: "1"}, {Path: "c.txt", Line: 0}}
	s.navigationBack = []place{{path: "b.txt", line: 3}, {path: diffed, line: 2}, {path: "a.txt", line: 3}}
	where := func() string {
		out := ""
		for _, b := range s.bookmarks {
			out += fmt.Sprintf("%s:%d ", b.Path, b.Line)
		}
		for _, p := range s.navigationBack[:3] {
			out += fmt.Sprintf("%d ", p.line)
		}
		return out
	}
	was := where()
	in := lsp.TextEdit{Range: lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 1}}, NewText: "new\nlines\n"}
	var edit lsp.WorkspaceEdit
	for _, name := range []string{"a.txt", "b.txt"} {
		edit.Files = append(edit.Files, lsp.FileEdit{URI: string(uri.File(s.diskPath(name))), Edits: []lsp.TextEdit{in}})
	}
	s.applyWorkspaceEdit(edit, editBase{label: "Extract"}, fx, func(_ *State, ok bool, reason string) {
		if !ok {
			t.Error(reason)
		}
	})
	d.Settle()
	if got, want := where(), "a.txt:4 b.txt:4 b.txt:0 c.txt:0 5 4 5 "; got != want {
		t.Fatalf("marks at %q, want %q", got, want)
	}
	d.Send(flatte.MenuEvent{ID: mUndo})
	answerUndo(t, d, 0)
	if got := where(); got != was {
		t.Fatalf("after Undo %q, want %q", got, was)
	}
}

// An edit computed for a closed file's text is refused once a change has
// written the file, even when the file it was asked in stayed the same; the
// one asked after is made.
func TestAnEditComputedBeforeAChangeIsRefused(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "one\ntwo\n"})
	d := launch(t, root)
	openAll(t, d, "a.txt")
	s := d.State()
	fx := s.shared().each()[0].fx
	insert := func(line uint32, text string) lsp.WorkspaceEdit {
		at := lsp.Position{Line: line}
		return lsp.WorkspaceEdit{Files: []lsp.FileEdit{{URI: string(uri.File(s.diskPath("b.txt"))), Edits: []lsp.TextEdit{{Range: lsp.Range{Start: at, End: at}, NewText: text}}}}}
	}
	apply := func(edit lsp.WorkspaceEdit, base editBase) (refused string) {
		s.applyWorkspaceEdit(edit, base, fx, func(_ *State, ok bool, reason string) {
			if !ok {
				refused = reason
			}
		})
		d.Settle()
		return refused
	}
	asked := s.askedOf(s.currentFile().openFile, "Fix")
	if reason := apply(insert(0, "zero\n"), s.askedOf(s.currentFile().openFile, "Move")); reason != "" {
		t.Fatal(reason)
	}
	if reason := apply(insert(1, "// about two\n"), asked); reason != "b.txt changed since the edit was computed" {
		t.Fatalf("refused with %q", reason)
	}
	if got := readFile(t, root, "b.txt"); got != "zero\none\ntwo\n" {
		t.Fatalf("b.txt %q", got)
	}
	if reason := apply(insert(2, "// about two\n"), s.askedOf(s.currentFile().openFile, "Fix")); reason != "" || readFile(t, root, "b.txt") != "zero\none\n// about two\ntwo\n" {
		t.Fatalf("%q; b.txt %q", reason, readFile(t, root, "b.txt"))
	}
}

// Save pressed while the file is written, by a change across files or an
// earlier save, follows it.
func TestASaveDuringAWriteFollowsIt(t *testing.T) {
	t.Parallel()
	for _, by := range []string{"a change", "a save"} {
		t.Run(by, func(t *testing.T) {
			t.Parallel()
			root := restoreRoot(t, map[string]string{"a.txt": "old\n"})
			d := launch(t, root)
			openAll(t, d, "a.txt")
			s := d.State()
			w, f := s.shared().each()[0], s.files["a.txt"]
			if by == "a change" {
				s.runSteps("Rename", []changeStep{rewriteStep(w, f, "new")}, w.fx, func(*State, error) {})
			} else {
				s.replaceInFile(f, []editor.Replacement{{Text: "1"}}, w.fx)
				s.saveFile(f, w.fx)
			}
			if !f.saving {
				t.Fatal("not being written")
			}
			s.replaceInFile(f, []editor.Replacement{{Text: "typed "}}, w.fx)
			s.saveFile(f, w.fx)
			d.Settle()
			if got := readFile(t, root, "a.txt"); !strings.HasPrefix(got, "typed ") || f.doc.Dirty() || f.disk != nil || got != f.doc.Text().String()+"\n" {
				t.Fatalf("a.txt %q, dirty %v", got, f.doc.Dirty())
			}
		})
	}
}

// What is kept for Undo is counted by both texts, and a closed file's
// document is let go: opened again, the file has the step by its text.
func TestAKeptChangeHoldsNoMoreThanItSays(t *testing.T) {
	t.Parallel()
	small, large := buffer.New([]string{"a"}), buffer.New([]string{strings.Repeat("x", 100)})
	h := &hub{}
	h.keepChange(&changeSet{files: []*changedFile{{before: small, after: large}}}, 50)
	if len(h.changes) != 0 {
		t.Error("a change whose new text is past the limit is kept")
	}

	kept := &changedFile{}
	func() {
		f := fileAt("a.txt")
		kept.doc = weak.Make(f.fileDoc)
		if !kept.in(f.fileDoc) || kept.in(fileAt("a.txt").fileDoc) {
			t.Error("the step is not in its document alone")
		}
	}()
	testwait.Until(t, "the document to go", func() bool { runtime.GC(); return kept.doc.Value() == nil })

	d, _ := openShop(t, false)
	s := d.State()
	renameTotal(t, d)
	d.Send(cmdKey('w'))
	d.Settle()
	openAll(t, d, "cart/cart.go")
	if s.changeAt(s.currentFile().openFile, false) == nil {
		t.Error("the file opened again has not the step")
	}
}
