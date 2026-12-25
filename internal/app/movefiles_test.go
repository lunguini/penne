package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

var webFiles = map[string]string{
	"src/main.ts":       "import { total } from './cart'\nconsole.log(total)\n",
	"src/pages/home.ts": "import { total } from '../cart'\nexport const home = total\n",
	"src/cart.ts":       "import { tax } from './tax'\nexport const total = tax\n",
	"src/tax.ts":        "export const tax = 1\n",
	"src/lib/note.txt":  "a note\n",
}

// webServer plays a server that mends the imports of a moved file, as a
// table has them: from the file imported, by its path without .ts.
func webServer(root *string) *lsptest.Server {
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic { return nil }
	fake.Follows, fake.FollowsFolders = []string{"**/*.ts"}, []string{"**"}
	fake.WillRename = func(_ context.Context, params *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
		out := &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{}}
		from, to := uri.URI(params.Files[0].OldURI).FsPath(), uri.URI(params.Files[0].NewURI).FsPath()
		for name := range webFiles {
			path := filepath.Join(*root, filepath.FromSlash(name))
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			line, _, _ := strings.Cut(string(data), "\n")
			_, spec, ok := strings.Cut(line, "from '")
			if !ok {
				continue
			}
			spec = strings.TrimSuffix(spec, "'")
			target := filepath.Join(filepath.Dir(path), filepath.FromSlash(spec)) + ".ts"
			nextPath, nextTarget := remapTreePath(path, from, to), remapTreePath(target, from, to)
			rel, _ := filepath.Rel(filepath.Dir(nextPath), strings.TrimSuffix(nextTarget, ".ts"))
			if rel = filepath.ToSlash(rel); !strings.HasPrefix(rel, ".") {
				rel = "./" + rel
			}
			if at := uint32(strings.Index(line, spec)); rel != spec {
				out.Changes[uri.File(path)] = []protocol.TextEdit{{Range: protocol.Range{Start: protocol.Position{Character: at}, End: protocol.Position{Character: at + uint32(len(spec))}}, NewText: rel}}
			}
		}
		return out, nil
	}
	return fake
}

func openWeb(t *testing.T, options ...testOption) (*flatest.Driver[State], string, *lsptest.Server) {
	t.Helper()
	root := restoreRoot(t, webFiles)
	fake := webServer(&root)
	d := launch(t, root, append([]testOption{withLanguageServer(fake, "typescript")}, options...)...)
	d.Resize(120, 40)
	return d, root, fake
}

// typeRename renames id in Files to the name to, without waiting.
func typeRename(t *testing.T, d *flatest.Driver[State], id, to string) {
	t.Helper()
	s := d.State()
	s.reveal(id)
	d.Settle()
	s.focus.Select(int(PaneTree))
	s.beginTreeRename(id)
	if s.treeEdit == nil {
		t.Fatalf("no name to type: %q", s.notice)
	}
	s.treeEdit.name.Value = to
	d.Send(key(flatte.KeyEnter))
}

func hasImport(t *testing.T, root, name, want string) {
	t.Helper()
	if text := readFile(t, root, name); !strings.Contains(text, "from '"+want+"'") {
		t.Errorf("%s does not import %s:\n%s", name, want, text)
	}
}

func idle(s *State) bool { return s.fileOp == nil && s.shared().writing == "" }

// A file renamed in Files shows the imports that change first, with no file
// of the project open; one Undo in Files takes back the name and the
// imports, and Redo makes both again.
func TestRenamingAFileMendsItsImports(t *testing.T) {
	t.Parallel()
	d, root, fake := openWeb(t)
	s := d.State()
	typeRename(t, d, "src/cart.ts", "basket.ts")
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil })
	if _, err := os.Stat(filepath.Join(root, "src/cart.ts")); err != nil {
		t.Fatal("moved before the user said so")
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"Rename cart.ts → basket.ts", "2 changes in 2 files", "main.ts", "home.ts", "Rename and leave the imports"} {
		if !strings.Contains(frame, want) {
			t.Errorf("the preview lacks %q:\n%s", want, frame)
		}
	}
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.Contains(s.notice, "2 files") })
	hasImport(t, root, "src/main.ts", "./basket")
	hasImport(t, root, "src/pages/home.ts", "../basket")
	if s.notice != "Rename cart.ts → basket.ts: 2 files" {
		t.Errorf("said %q", s.notice)
	}
	var moved protocol.RenameFilesParams
	if err := protocol.Unmarshal(fake.WaitFor(t, "workspace/didRenameFiles", 1).Params, &moved); err != nil || !strings.HasSuffix(moved.Files[0].NewURI, "/src/basket.ts") {
		t.Errorf("told of %+v, %v", moved, err)
	}

	s.focus.Select(int(PaneTree))
	d.Send(flatte.MenuEvent{ID: mUndo})
	if q := answerUndo(t, d, 0); q.Title != "Undo Rename cart.ts → basket.ts in 2 files?" {
		t.Errorf("asked %q", q.Title)
	}
	waitFor(t, d, "Undo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Undo") })
	hasImport(t, root, "src/main.ts", "./cart")
	hasImport(t, root, "src/pages/home.ts", "../cart")
	if readFile(t, root, "src/cart.ts") == "" || s.canEditMenu(mUndo) {
		t.Error("not back, or there is more to undo")
	}
	d.Send(flatte.MenuEvent{ID: mRedo})
	answerUndo(t, d, 0)
	waitFor(t, d, "Redo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Redo") })
	hasImport(t, root, "src/main.ts", "./basket")
	readFile(t, root, "src/basket.ts")
	d.Send(flatte.MenuEvent{ID: mUndo})
	answerUndo(t, d, 0)
	waitFor(t, d, "Undo again", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Undo") })
	hasImport(t, root, "src/main.ts", "./cart")
}

// Move to Folder… finds a folder by a few letters, or makes the one typed.
// The file's own imports change with the others, and what is open in tabs
// follows. ⌘Z in a file that changed takes back the move too.
func TestMovingAFileToAFolder(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	openAll(t, d, "src/main.ts", "src/cart.ts")
	s.reveal("src/cart.ts")
	s.focus.Select(int(PaneTree))
	d.Settle()
	d.Send(key(flatte.KeyF6))
	waitFor(t, d, "the folders", func(s *State) bool { return s.mover.open && s.mover.folders != nil })
	if want := []string{"", "src/lib", "src/pages"}; !slices.Equal(s.mover.folders, want) {
		t.Errorf("folders %q, want %q", s.mover.folders, want)
	}
	typeText(d, "lib")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Move cart.ts → src/lib") {
		t.Errorf("the preview:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.Contains(s.notice, "3 files") })
	hasImport(t, root, "src/main.ts", "./lib/cart")
	hasImport(t, root, "src/pages/home.ts", "../lib/cart")
	hasImport(t, root, "src/lib/cart.ts", "../tax")
	for _, path := range []string{"src/main.ts", "src/lib/cart.ts"} {
		if f := s.files[path]; f == nil || f.doc.Dirty() || f.disk != nil {
			t.Errorf("%s is not open and saved: %+v", path, f)
		}
	}
	openAll(t, d, "src/main.ts")
	s.focus.Select(int(PaneEditor))
	d.Send(flatte.MenuEvent{ID: mUndo})
	answerUndo(t, d, 0)
	waitFor(t, d, "Undo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Undo") })
	hasImport(t, root, "src/main.ts", "./cart")
	hasImport(t, root, "src/cart.ts", "./tax")
	if s.files["src/cart.ts"] == nil {
		t.Error("its tab did not come back with it")
	}

	d.Send(flatte.MenuEvent{ID: actMovePath + actSep + "src/pages"}) // a folder, from its menu
	waitFor(t, d, "the folders", func(s *State) bool { return s.mover.open && s.mover.folders != nil })
	if slices.Contains(s.mover.folders, "src/pages") {
		t.Error("a folder may go into itself")
	}
	typeText(d, "src/views/main")
	if frame := frameText(d.Frame()); !strings.Contains(frame, "New folder") {
		t.Errorf("no folder to make:\n%s", frame)
	}
	clickTarget(t, d, moverRowPrefix+"0")
	waitFor(t, d, "the move", func(s *State) bool { return idle(s) && s.renamePreview == nil && strings.HasPrefix(s.notice, "Move") })
	if s.notice != "Move pages → src/views/main: 1 file" {
		t.Errorf("said %q", s.notice)
	}
	hasImport(t, root, "src/views/main/pages/home.ts", "../../../cart") // its own alone: nothing to look at first
}

// A folder typed that is there, though Files does not list it, is moved to;
// a name taken in it stops the move and leaves everything.
func TestMovingToAFolderNotListed(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	s := d.State()
	for name, text := range map[string]string{"late/keep.txt": "keep\n", "late/tax.ts": "taken\n"} {
		if err := os.MkdirAll(filepath.Join(root, "late"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	move := func(id string) {
		t.Helper()
		s.notice = ""
		d.Send(flatte.MenuEvent{ID: actMovePath + actSep + id})
		waitFor(t, d, "the folders", func(s *State) bool { return s.mover.open && s.mover.folders != nil })
		typeText(d, "late")
		d.Send(key(flatte.KeyEnter))
		d.Settle()
		waitFor(t, d, "the end", func(s *State) bool { return idle(s) && s.renamePreview == nil })
	}
	move("src/lib/note.txt")
	readFile(t, root, "late/note.txt")
	s.settings.cfg.Files.UpdateImports = config.UpdateImportsAlways
	move("src/tax.ts")
	if s.notice == "" || readFile(t, root, "late/tax.ts") != "taken\n" || readFile(t, root, "src/tax.ts") == "" {
		t.Errorf("a file was written over: %q", s.notice)
	}
	hasImport(t, root, "src/cart.ts", "./tax")
}

// The setting: at once, or not at all; and the preview's own way to leave
// the imports, or everything.
func TestWhetherImportsAreUpdated(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		setting string
		answer  flatte.KeyEvent
		moved   bool
		imports string
	}{
		"always":        {setting: config.UpdateImportsAlways, moved: true, imports: "./basket"},
		"never":         {setting: config.UpdateImportsNever, moved: true, imports: "./cart"},
		"leave imports": {answer: altKey(rune(0)), moved: true, imports: "./cart"},
		"cancel":        {answer: key(flatte.KeyEscape), imports: "./cart"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, root, fake := openWeb(t)
			s := d.State()
			s.settings.cfg.Files.UpdateImports = c.setting
			typeRename(t, d, "src/cart.ts", "basket.ts")
			if c.setting == "" {
				waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil })
				if name == "leave imports" {
					clickTarget(t, d, idRenamePreviewLeave)
				} else {
					d.Send(c.answer)
				}
			}
			waitFor(t, d, "the end", func(s *State) bool { return idle(s) && s.treeEdit == nil && s.renamePreview == nil })
			d.Settle()
			waitFor(t, d, "the imports", func(*State) bool {
				data, _ := os.ReadFile(filepath.Join(root, "src/main.ts"))
				return strings.Contains(string(data), "from '"+c.imports+"'")
			})
			if _, err := os.Stat(filepath.Join(root, "src/basket.ts")); (err == nil) != c.moved {
				t.Errorf("moved: %v", err == nil)
			}
			if asked := len(fake.Messages("workspace/willRenameFiles")) > 0; asked == (c.setting == config.UpdateImportsNever) {
				t.Errorf("the server was asked: %v", asked)
			}
		})
	}
}

// A server that is late, refuses, or is not there keeps no file from being
// renamed, and Penne says that its imports are as they were; a file no
// server follows is renamed without a word.
func TestAFileMovesWithoutItsServer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file, says string
		set        func(*lsptest.Server) testOption
	}{
		"late": {"src/cart.ts", "Renamed cart.ts; imports were not updated: the language server did not answer in time", func(fake *lsptest.Server) testOption {
			fake.WillRename = func(ctx context.Context, _ *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return func(d *deps) { d.importsBudget = 300 * time.Millisecond }
		}},
		"refuses": {"src/cart.ts", "Renamed cart.ts; imports were not updated: no project", func(fake *lsptest.Server) testOption {
			fake.WillRename = func(context.Context, *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
				return nil, &protocolError{"no project"}
			}
			return func(*deps) {}
		}},
		"missing": {"src/cart.ts", "Renamed cart.ts; imports were not updated: there is no language server for them", func(*lsptest.Server) testOption {
			return func(d *deps) { d.lspFind = func(string) (string, bool) { return "", false } }
		}},
		"stops": {"src/cart.ts", "Renamed cart.ts; imports were not updated: ", func(fake *lsptest.Server) testOption {
			fake.WillRename = func(context.Context, *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
				fake.Crash()
				return &protocol.WorkspaceEdit{}, nil
			}
			return func(*deps) {}
		}},
		"does not follow": {"src/cart.ts", "", func(fake *lsptest.Server) testOption {
			fake.Follows, fake.FollowsFolders = nil, nil
			return func(*deps) {}
		}},
		"another file": {"src/lib/note.txt", "", func(*lsptest.Server) testOption { return func(*deps) {} }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := restoreRoot(t, webFiles)
			fake := webServer(&root)
			option := c.set(fake)
			d := launch(t, root, withLanguageServer(fake, "typescript"), option)
			typeRename(t, d, c.file, "renamed.x")
			waitFor(t, d, "the rename", func(s *State) bool { return idle(s) && s.treeEdit == nil })
			d.Settle()
			if s := d.State(); !strings.HasPrefix(s.notice, c.says) || c.says == "" && s.notice != "" {
				t.Errorf("said %q, want %q", s.notice, c.says)
			}
			readFile(t, root, filepath.ToSlash(filepath.Join(filepath.Dir(c.file), "renamed.x")))
			hasImport(t, root, "src/main.ts", "./cart")
		})
	}
}

// Escape gives up a rename whose server is not answering; nothing moved.
func TestEscapeStopsAMoveThatWaits(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	typeRename(t, d, "src/cart.ts", "basket.ts") // the driver asks no one until it settles
	s := d.State()
	if s.fileOp == nil {
		t.Fatal("not waiting")
	}
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.fileOp != nil || s.treeEdit != nil || s.notice != "" {
		t.Errorf("still at it: %v %v %q", s.fileOp, s.treeEdit, s.notice)
	}
	readFile(t, root, "src/cart.ts")
}

// A file with unsaved edits among those that change keeps them: it changes
// in its editor alone, and one typed in while the preview shows stops
// nothing but its own import.
func TestImportsInAFileWithUnsavedEdits(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	s := d.State()
	openAll(t, d, "src/main.ts")
	waitFor(t, d, "the language server", func(s *State) bool { return s.currentFile().lspVersion > 0 })
	s.focus.Select(int(PaneEditor))
	s.currentFile().doc.SetCursor(at(1, 0), false)
	typeText(d, "x")
	d.Settle()
	typeRename(t, d, "src/cart.ts", "basket.ts")
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil })
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.Contains(s.notice, "2 files") })
	f := s.files["src/main.ts"]
	if text := f.doc.Text().String(); !strings.Contains(text, "./basket") || !strings.Contains(text, "xconsole") || !f.doc.Dirty() {
		t.Errorf("the editor has %q", text)
	}
	hasImport(t, root, "src/main.ts", "./cart")
	hasImport(t, root, "src/pages/home.ts", "../basket")
	if !strings.Contains(s.notice, "main.ts has unsaved edits and was not saved") {
		t.Errorf("said %q", s.notice)
	}
}

// A move that changes no text comes back with Undo in Files, unasked, while
// no other has the file's old name; Undo in an editor is the editor's own.
func TestUndoOfAMoveAlone(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	s := d.State()
	typeRename(t, d, "src/lib/note.txt", "word.txt")
	waitFor(t, d, "the rename", func(s *State) bool { return idle(s) && s.treeEdit == nil })
	s.focus.Select(int(PaneTree))
	d.Send(flatte.MenuEvent{ID: mUndo})
	waitFor(t, d, "Undo", idle)
	d.Settle()
	if readFile(t, root, "src/lib/note.txt") != "a note\n" {
		t.Error("not back")
	}
	d.Send(flatte.MenuEvent{ID: mRedo})
	waitFor(t, d, "Redo", idle)
	d.Settle()
	readFile(t, root, "src/lib/word.txt")
	if err := os.WriteFile(filepath.Join(root, "src/lib/note.txt"), []byte("another\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.Send(flatte.MenuEvent{ID: mUndo})
	waitFor(t, d, "why not", func(s *State) bool { return idle(s) && s.notice != "" })
	if readFile(t, root, "src/lib/note.txt") != "another\n" || readFile(t, root, "src/lib/word.txt") != "a note\n" {
		t.Error("a file was written over")
	}
}

// gopls writes the package clause of a Go file made in Files.
func TestAGoFileMadeGetsItsPackage(t *testing.T) {
	t.Parallel()
	d, _ := openShop(t, true)
	s := d.State()
	s.focus.Select(int(PaneTree))
	s.beginTreeEdit(treeCreateFile, "cart")
	s.treeEdit.name.Value = "new.go"
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the package clause", func(s *State) bool {
		f := s.currentFile()
		return f.path == "cart/new.go" && f.ready() && strings.TrimSpace(f.doc.Text().String()) == "package cart"
	})
}

// Files made and removed in Files are told of, a new one once it is open, so
// that a server may write in it.
func TestServersHearOfFilesMadeAndRemoved(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	d, _, fake := openWeb(t, trashTo(bin))
	s := d.State()
	openAll(t, d, "src/main.ts")
	fake.WaitFor(t, "initialized", 1)
	s.focus.Select(int(PaneTree))
	s.beginTreeEdit(treeCreateFile, "src")
	s.treeEdit.name.Value = "new.ts"
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the file", func(s *State) bool { return s.currentFile().path == "src/new.ts" && s.currentFile().ready() })
	d.Settle()
	fake.WaitFor(t, "workspace/didCreateFiles", 1)
	s.confirmTreeTrash("src/tax.ts", firstFx(s))
	waitFor(t, d, "the question", func(*State) bool { _, ok := d.Dialog(); return ok })
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "the file gone", idle)
	fake.WaitFor(t, "workspace/didDeleteFiles", 1)
}

// A folder of Go packages goes with its imports and its name, through the
// real gopls, and comes back; the module builds each time.
func TestMovingAGoPackage(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, true)
	s := d.State()
	typeRename(t, d, "cart", "basket")
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil })
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.Contains(s.notice, "files") })
	if text := readFile(t, root, "basket/cart.go"); !strings.HasPrefix(text, "package basket\n") {
		t.Errorf("the package is not renamed:\n%s", text)
	}
	goVet(t, root)
	s.focus.Select(int(PaneTree))
	d.Send(flatte.MenuEvent{ID: mUndo})
	answerUndo(t, d, 0)
	waitFor(t, d, "Undo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Undo") })
	if text := readFile(t, root, "cart/cart.go"); !strings.HasPrefix(text, "package cart\n") {
		t.Errorf("the package is not back:\n%s", text)
	}
	goVet(t, root)
}

type protocolError struct{ text string }

func (e *protocolError) Error() string { return e.text }
