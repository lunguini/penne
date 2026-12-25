package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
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
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
	if _, err := os.Stat(filepath.Join(root, "src/cart.ts")); err != nil {
		t.Fatal("moved before the user said so")
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"Rename cart.ts → basket.ts", "2 changes in 2 other files", "main.ts", "home.ts", "Rename and Update Imports", "Rename Without Updating", "Cancel"} {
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
	waitFor(t, d, "Undo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Undo") })
	hasImport(t, root, "src/main.ts", "./cart")
	hasImport(t, root, "src/pages/home.ts", "../cart")
	if readFile(t, root, "src/cart.ts") == "" || s.canEditMenu(mUndo) {
		t.Error("not back, or there is more to undo")
	}
	d.Send(flatte.MenuEvent{ID: mRedo})
	waitFor(t, d, "Redo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Redo") })
	hasImport(t, root, "src/main.ts", "./basket")
	readFile(t, root, "src/basket.ts")
	d.Send(flatte.MenuEvent{ID: mUndo})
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
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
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
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 }) // its own import alone
	if frame := frameText(d.Frame()); !strings.Contains(frame, "1 change in what moves alone") || !strings.Contains(frame, "Move and Update Imports") {
		t.Errorf("the preview:\n%s", frame)
	}
	if _, err := os.Stat(filepath.Join(root, "src/views")); err == nil {
		t.Error("the folder is made before the user said so")
	}
	clickTarget(t, d, idRenamePreviewApply)
	waitFor(t, d, "the move", func(s *State) bool { return idle(s) && s.renamePreview == nil && strings.HasPrefix(s.notice, "Move") })
	if s.notice != "Move pages → src/views/main: 1 file" {
		t.Errorf("said %q", s.notice)
	}
	hasImport(t, root, "src/views/main/pages/home.ts", "../../../cart")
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
				waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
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

// A server that is late, refuses or stops: Penne says that the imports could
// not be looked up and offers to move anyway, by key or button; nothing has
// moved until then. Without a server, or one that follows no files, the file
// moves at once.
func TestAFileMovesWithoutItsServer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file, asks, says string
		set              func(*lsptest.Server) testOption
	}{
		"late": {file: "src/cart.ts", asks: "the language server did not answer in time", set: func(fake *lsptest.Server) testOption {
			fake.WillRename = func(ctx context.Context, _ *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return func(d *deps) { d.importsBudget = 300 * time.Millisecond }
		}},
		"refuses": {file: "src/cart.ts", asks: "no project", set: func(fake *lsptest.Server) testOption {
			fake.WillRename = func(context.Context, *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
				return nil, &protocolError{"no project"}
			}
			return func(*deps) {}
		}},
		"stops": {file: "src/cart.ts", asks: ":", set: func(fake *lsptest.Server) testOption {
			fake.WillRename = func(context.Context, *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
				fake.Crash()
				return &protocol.WorkspaceEdit{}, nil
			}
			return func(*deps) {}
		}},
		"missing": {file: "src/cart.ts", says: "Renamed cart.ts; imports were not updated: there is no language server for TypeScript", set: func(*lsptest.Server) testOption {
			return func(d *deps) { d.lspFind = func(string) (string, bool) { return "", false } }
		}},
		"does not follow": {file: "src/cart.ts", set: func(fake *lsptest.Server) testOption {
			fake.Follows, fake.FollowsFolders = nil, nil
			return func(*deps) {}
		}},
		"nothing to change": {file: "src/cart.ts", set: func(fake *lsptest.Server) testOption {
			fake.WillRename = func(context.Context, *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
				return &protocol.WorkspaceEdit{}, nil
			}
			return func(*deps) {}
		}},
		"another file": {file: "src/lib/note.txt", set: func(*lsptest.Server) testOption { return func(*deps) {} }},
	} {
		for _, answer := range []string{"key", "mouse", "escape", "always"} {
			if c.asks == "" && answer != "key" {
				continue
			}
			t.Run(name+" "+answer, func(t *testing.T) {
				t.Parallel()
				root := restoreRoot(t, webFiles)
				fake := webServer(&root)
				option := c.set(fake)
				d := launch(t, root, withLanguageServer(fake, "typescript"), option)
				d.Resize(140, 40)
				s := d.State()
				if answer == "always" {
					s.settings.cfg.Files.UpdateImports = config.UpdateImportsAlways
				}
				typeRename(t, d, c.file, "renamed.x")
				if c.asks != "" {
					waitFor(t, d, "the offer", func(s *State) bool { return s.renamePreview != nil && s.renamePreview.failed != "" })
					frame := frameText(d.Frame())
					if !strings.Contains(frame, "Imports could not be looked up") || !strings.Contains(frame, "Rename Anyway") || !strings.Contains(s.renamePreview.failed+":", c.asks) || strings.Contains(frame, "Update Imports ]") {
						t.Errorf("asks %q:\n%s", s.renamePreview.failed, frame)
					}
					readFile(t, root, c.file)
					switch answer {
					case "mouse":
						clickTarget(t, d, idRenamePreviewLeave)
					case "escape":
						d.Send(key(flatte.KeyEscape))
						d.Settle()
						readFile(t, root, c.file)
						if s.renamePreview != nil || s.fileOp != nil || s.treeEdit != nil {
							t.Error("still at it")
						}
						return
					default:
						d.Send(key(flatte.KeyEnter))
					}
				}
				waitFor(t, d, "the rename", func(s *State) bool { return idle(s) && s.treeEdit == nil && s.renamePreview == nil })
				d.Settle()
				if !strings.HasPrefix(s.notice, c.says) || c.says == "" && s.notice != "" {
					t.Errorf("said %q, want %q", s.notice, c.says)
				}
				readFile(t, root, filepath.ToSlash(filepath.Join(filepath.Dir(c.file), "renamed.x")))
				hasImport(t, root, "src/main.ts", "./cart")
			})
		}
	}
}

func altKeyOf(k flatte.Key) flatte.KeyEvent { return flatte.KeyEvent{Key: k, Mod: flatte.ModAlt} }

// While a slow server is asked, a panel says so: the move can be given up, or
// made without waiting; the answer that comes later changes nothing.
func TestWaitingForTheImports(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func(*testing.T, *flatest.Driver[State]){
		"escape":       func(_ *testing.T, d *flatest.Driver[State]) { d.Send(key(flatte.KeyEscape)) },
		"cancel":       func(t *testing.T, d *flatest.Driver[State]) { clickTarget(t, d, idRenamePreviewCancel) },
		"without key":  func(_ *testing.T, d *flatest.Driver[State]) { d.Send(altKeyOf(flatte.KeyEnter)) },
		"without them": func(t *testing.T, d *flatest.Driver[State]) { clickTarget(t, d, idRenamePreviewLeave) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, root, _ := openWeb(t)
			s := d.State()
			typeRename(t, d, "src/cart.ts", "basket.ts") // the driver asks no one until it settles
			if !s.importsWait.waiting() {
				t.Error("nothing will say so")
			}
			s.importsWait.stop() // shown now
			s.renamePreview = &renamePreviewState{open: true, moving: s.fileOp, waiting: true, pane: s.pane, oldName: "cart.ts", newName: "basket.ts"}
			if frame := frameText(d.Frame()); !strings.Contains(frame, "Looking for its imports…") || strings.Contains(frame, "Update Imports") {
				t.Errorf("the wait:\n%s", frame)
			}
			answer(t, d)
			d.Settle()
			waitFor(t, d, "the end", func(s *State) bool { return idle(s) && s.renamePreview == nil && s.treeEdit == nil })
			d.Settle()
			_, err := os.Stat(filepath.Join(root, "src/basket.ts"))
			if moved := strings.HasPrefix(name, "without"); moved != (err == nil) {
				t.Errorf("moved: %v", err == nil)
			}
			hasImport(t, root, "src/main.ts", "./cart")
		})
	}
}

// A file that changes on disk, in its editor or is opened while the preview
// shows: nothing moves and nothing is changed, and Penne says which.
func TestAMoveWhoseFilesChanged(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*testing.T, *flatest.Driver[State], string)
		says   string
	}{
		"on disk": {func(t *testing.T, _ *flatest.Driver[State], root string) {
			if err := os.WriteFile(filepath.Join(root, "src/main.ts"), []byte("// new\n"+webFiles["src/main.ts"]), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "cart.ts was not moved: main.ts changed on disk meanwhile"},
		"in the editor": {func(_ *testing.T, d *flatest.Driver[State], _ string) {
			s := d.State()
			s.replaceInFile(s.files["src/pages/home.ts"], []editor.Replacement{{Text: "// new\n"}}, firstFx(s))
		}, "cart.ts was not moved: home.ts changed meanwhile"},
		"opened": {func(t *testing.T, d *flatest.Driver[State], _ string) {
			d.State().openTab("src/main.ts", true, firstFx(d.State()))
		}, "cart.ts was not moved: main.ts opened meanwhile"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, root, _ := openWeb(t)
			s := d.State()
			openAll(t, d, "src/tax.ts", "src/pages/home.ts")
			typeRename(t, d, "src/cart.ts", "basket.ts")
			waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
			p := s.renamePreview
			c.change(t, d, root)
			s.renamePreview = p
			d.Send(key(flatte.KeyEnter))
			waitFor(t, d, "the refusal", func(s *State) bool { return idle(s) && s.notice != "" })
			if s.notice != c.says {
				t.Errorf("said %q, want %q", s.notice, c.says)
			}
			readFile(t, root, "src/cart.ts")
			hasImport(t, root, "src/main.ts", "./cart")
			hasImport(t, root, "src/pages/home.ts", "../cart")
		})
	}
}

// A read-only file is asked about before anything moves: a no leaves all of
// it, a yes makes all of it, the file that moves being read-only too.
func TestAMoveOfReadOnlyFiles(t *testing.T) {
	t.Parallel()
	for _, yes := range []bool{false, true} {
		t.Run(strconv.FormatBool(yes), func(t *testing.T) {
			t.Parallel()
			d, root, _ := openWeb(t)
			for _, name := range []string{"src/main.ts", "src/cart.ts"} {
				if err := os.Chmod(filepath.Join(root, name), 0o400); err != nil {
					t.Fatal(err)
				}
			}
			d.Send(flatte.MenuEvent{ID: actCutPath + actSep + "src/cart.ts"})
			d.Send(flatte.MenuEvent{ID: actPastePath + actSep + "src/lib"})
			waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
			if frame := frameText(d.Frame()); !strings.Contains(frame, "3 changes in 2 other files and what moves") {
				t.Errorf("the preview:\n%s", frame)
			}
			d.Send(key(flatte.KeyEnter))
			waitFor(t, d, "the question", func(*State) bool { _, ok := d.Dialog(); return ok })
			readFile(t, root, "src/cart.ts")
			d.Answer(flatte.DialogResult{Button: map[bool]int{true: 0, false: 1}[yes]})
			waitFor(t, d, "the end", func(s *State) bool { return idle(s) && s.notice != "" })
			if _, again := d.Dialog(); again {
				t.Error("asked twice")
			}
			if yes {
				hasImport(t, root, "src/lib/cart.ts", "../tax")
				hasImport(t, root, "src/main.ts", "./lib/cart")
				return
			}
			readFile(t, root, "src/cart.ts")
			hasImport(t, root, "src/pages/home.ts", "../cart")
			if s := d.State(); !strings.HasPrefix(s.notice, "cart.ts was not moved: ") || s.lastMove(false) != nil {
				t.Errorf("said %q", s.notice)
			}
		})
	}
}

// A write that fails once the file has moved brings it back, and Penne says
// which file it was.
func TestAMoveWhoseImportsCannotBeWritten(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	pages := filepath.Join(root, "src/pages")
	typeRename(t, d, "src/cart.ts", "basket.ts")
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
	if err := os.Chmod(pages, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pages, 0o700) })
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the way back", func(s *State) bool { return idle(s) && s.notice != "" })
	if s := d.State(); !strings.HasPrefix(s.notice, "cart.ts was not moved: ") || !strings.Contains(s.notice, "home.ts") || s.lastMove(false) != nil {
		t.Errorf("said %q", s.notice)
	}
	readFile(t, root, "src/cart.ts")
	hasImport(t, root, "src/main.ts", "./cart")
	hasImport(t, root, "src/pages/home.ts", "../cart")
}

// A file with unsaved edits in another window stops the move.
func TestAMoveWithUnsavedEditsElsewhere(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, webFiles)
	fake := webServer(&root)
	d, sh := launchShell(t, root, stateOff(), withLanguageServer(fake, "typescript"))
	openFolderIn(t, d, filepath.Join(root, "src", "pages"))
	first, second := sh.windows[""], sh.windows[sh.order()[1]]
	openIn(t, d, second, "home.ts")
	s := first.s
	s.treeCut = "src/cart.ts"
	s.moveInto("src/cart.ts", "src/lib", first.fx)
	until := func(what string, ok func() bool) {
		t.Helper()
		testwait.Until(t, what, func() bool { d.Settle(); return ok() })
	}
	until("the preview", func() bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
	w := second.s
	w.replaceInFile(w.files["home.ts"], []editor.Replacement{{Text: "// new\n"}}, second.fx)
	s.applyRenamePreview(first.fx)
	until("the refusal", func() bool { return idle(s) && s.notice != "" })
	if !strings.HasPrefix(s.notice, "cart.ts was not moved: home.ts") {
		t.Errorf("said %q", s.notice)
	}
	readFile(t, root, "src/cart.ts")
	hasImport(t, root, "src/main.ts", "./cart")
}

// That a language has no server is said of the first move alone.
func TestNoServerIsSaidOnce(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t, func(d *deps) { d.lspFind = func(string) (string, bool) { return "", false } })
	s := d.State()
	for i, names := range [][2]string{{"src/cart.ts", "basket.ts"}, {"src/tax.ts", "vat.ts"}} {
		s.notice = ""
		typeRename(t, d, names[0], names[1])
		waitFor(t, d, "the rename", func(s *State) bool { return idle(s) && s.treeEdit == nil })
		d.Settle()
		readFile(t, root, "src/"+names[1])
		if said := strings.Contains(s.notice, "no language server for TypeScript"); said != (i == 0) {
			t.Errorf("move %d said %q", i, s.notice)
		}
	}
}

// The answers fit a narrow terminal, one under the other, all in view.
func TestTheAnswersInANarrowTerminal(t *testing.T) {
	t.Parallel()
	for _, width := range []int{50, 160} {
		d, _, _ := openWeb(t)
		d.Resize(width, 40)
		typeRename(t, d, "src/cart.ts", "basket.ts")
		waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
		rects := frameLayout(d).Rects
		panel, last := rects[idRenamePreview], layout.Rect{}
		for _, id := range []string{idRenamePreviewApply, idRenamePreviewLeave, idRenamePreviewCancel} {
			r := rects[id]
			if r.X <= panel.X || r.X+r.W >= panel.X+panel.W || r.Y <= panel.Y || r.Y+r.H >= panel.Y+panel.H {
				t.Errorf("at %d: %s %+v is not clear of the edge of %+v", width, id, r, panel)
			}
			if last.H > 0 && (r.H != last.H || (width > 100) != (r.Y == last.Y)) {
				t.Errorf("at %d: %s %+v beside %+v", width, id, r, last)
			}
			last = r
		}
	}
}

// A folder that is dragged stays open or shut as it was, and does not go
// into itself.
func TestDraggingAFolder(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	s := d.State()
	s.reveal("src/pages/home.ts")
	s.reveal("src/lib/note.txt")
	d.Settle()
	send := func(id string, dx int, a flatte.MouseAction) {
		t.Helper()
		r, ok := frameLayout(d).Rects[treeRowPrefix+id]
		if !ok {
			t.Fatalf("%s is not shown:\n%s", id, frameText(d.Frame()))
		}
		d.Send(flatte.MouseEvent{X: r.X + 6 + dx, Y: r.Y, Button: flatte.MouseLeft, Action: a, Clicks: 1})
	}
	send("src/pages", 0, flatte.MousePress)
	send("src/pages", 4, flatte.MouseMotion)
	if !s.expanded("src/pages") {
		t.Error("the press shut it")
	}
	send("src/pages/home.ts", 0, flatte.MouseMotion)
	if s.treeDrag.on {
		t.Error("it may go into itself")
	}
	send("src/lib", 0, flatte.MouseMotion)
	if !s.treeDrag.on || !s.dropsInto("src/lib") || s.dropsInto("src/pages") {
		t.Errorf("over lib: %+v", s.treeDrag)
	}
	send("src/lib", 0, flatte.MouseRelease)
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
	clickTarget(t, d, idRenamePreviewApply)
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Move pages") })
	hasImport(t, root, "src/lib/pages/home.ts", "../../cart")
}

// Unticked changes stay out; with none ticked the file still moves.
func TestAMoveWithSomeOfItsImports(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	typeRename(t, d, "src/cart.ts", "basket.ts")
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: ' '}) // main.ts
	clickTarget(t, d, idRenamePreviewApply)
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.Contains(s.notice, "1 file") })
	hasImport(t, root, "src/main.ts", "./cart")
	hasImport(t, root, "src/pages/home.ts", "../basket")
	readFile(t, root, "src/basket.ts")
}

// Dragged onto a folder, or a file in one, and cut and pasted there, a file
// is asked about as when it is renamed; let go where it is, or with Escape,
// it stays.
func TestMovingByHand(t *testing.T) {
	t.Parallel()
	rectOf := func(t *testing.T, d *flatest.Driver[State], id string) layout.Rect {
		t.Helper()
		r, ok := frameLayout(d).Rects[id]
		if !ok {
			t.Fatalf("%s is not shown:\n%s", id, frameText(d.Frame()))
		}
		return r
	}
	drag := func(t *testing.T, d *flatest.Driver[State], onto string, let bool) {
		t.Helper()
		from, to := rectOf(t, d, treeRowPrefix+"src/cart.ts"), rectOf(t, d, treeRowPrefix+onto)
		at := func(x, y int, a flatte.MouseAction) flatte.MouseEvent {
			return flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: a, Clicks: 1}
		}
		d.Send(at(from.X+6, from.Y, flatte.MousePress))
		d.Send(at(from.X+9, from.Y, flatte.MouseMotion))
		d.Send(at(to.X+6, to.Y, flatte.MouseMotion))
		if let {
			d.Send(at(to.X+6, to.Y, flatte.MouseRelease))
		}
	}
	cut := func(t *testing.T, d *flatest.Driver[State], onto string, paste flatte.Event) {
		t.Helper()
		s := d.State()
		s.selectTreeID("src/cart.ts")
		d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'x', Mod: flatte.ModCtrl})
		if s.treeCut != "src/cart.ts" {
			t.Fatalf("cut %q", s.treeCut)
		}
		s.selectTreeID(onto)
		d.Send(paste)
	}
	for name, c := range map[string]struct {
		do func(*testing.T, *flatest.Driver[State])
		to string // the import main.ts has after ("": nothing moves)
	}{
		"onto a folder": {func(t *testing.T, d *flatest.Driver[State]) { drag(t, d, "src/lib", true) }, "./lib/cart"},
		"onto a file":   {func(t *testing.T, d *flatest.Driver[State]) { drag(t, d, "src/pages/home.ts", true) }, "./pages/cart"},
		"where it is":   {func(t *testing.T, d *flatest.Driver[State]) { drag(t, d, "src/tax.ts", true) }, ""},
		"escape": {func(t *testing.T, d *flatest.Driver[State]) {
			drag(t, d, "src/lib", false)
			d.Send(key(flatte.KeyEscape))
			r := rectOf(t, d, treeRowPrefix+"src/lib")
			d.Send(flatte.MouseEvent{X: r.X + 6, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
		}, ""},
		"cut and pasted": {func(t *testing.T, d *flatest.Driver[State]) {
			cut(t, d, "src/lib", flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'v', Mod: flatte.ModCtrl})
		}, "./lib/cart"},
		"from the menu": {func(t *testing.T, d *flatest.Driver[State]) {
			cut(t, d, "src/pages/home.ts", flatte.MenuEvent{ID: mPaste})
		}, "./pages/cart"},
		"cut and let be": {func(t *testing.T, d *flatest.Driver[State]) {
			cut(t, d, "src/lib", key(flatte.KeyEscape))
			d.Send(flatte.MenuEvent{ID: mPaste})
		}, ""},
	} {
		for _, window := range []bool{false, true} {
			t.Run(name+map[bool]string{false: " terminal", true: " window"}[window], func(t *testing.T) {
				t.Parallel()
				d, root, _ := openWeb(t)
				s := d.State()
				if window {
					inWindow(d)
					if name == "cut and pasted" {
						return // ⌘V is the menu's there
					}
				}
				s.reveal("src/pages/home.ts")
				s.reveal("src/lib/note.txt")
				s.focus.Select(int(PaneTree))
				d.Settle()
				c.do(t, d)
				d.Settle()
				if c.to == "" {
					if s.renamePreview != nil || s.fileOp != nil || s.treeDrag.hold.held {
						t.Error("it moves")
					}
					readFile(t, root, "src/cart.ts")
					return
				}
				waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
				readFile(t, root, "src/cart.ts")
				d.Send(key(flatte.KeyEnter))
				waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Move cart.ts") })
				hasImport(t, root, "src/main.ts", c.to)
				s.focus.Select(int(PaneTree))
				d.Send(flatte.MenuEvent{ID: mUndo})
				waitFor(t, d, "Undo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Undo") })
				hasImport(t, root, "src/main.ts", "./cart")
				readFile(t, root, "src/cart.ts")
			})
		}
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
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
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
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.Contains(s.notice, "files") })
	if text := readFile(t, root, "basket/cart.go"); !strings.HasPrefix(text, "package basket\n") {
		t.Errorf("the package is not renamed:\n%s", text)
	}
	goVet(t, root)
	s.focus.Select(int(PaneTree))
	d.Send(flatte.MenuEvent{ID: mUndo})
	waitFor(t, d, "Undo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Undo") })
	if text := readFile(t, root, "cart/cart.go"); !strings.HasPrefix(text, "package cart\n") {
		t.Errorf("the package is not back:\n%s", text)
	}
	goVet(t, root)
}

type protocolError struct{ text string }

func (e *protocolError) Error() string { return e.text }

// A file whose move changes nothing else moves unasked, and says where: a
// drag may have been a slip. An edit that writes what is there is no change.
func TestAMoveThatChangesNothing(t *testing.T) {
	t.Parallel()
	d, root, fake := openWeb(t)
	s := d.State()
	mend := fake.WillRename
	fake.WillRename = func(ctx context.Context, params *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
		if !strings.HasSuffix(params.Files[0].OldURI, "/tax.ts") {
			return mend(ctx, params)
		}
		same := protocol.TextEdit{Range: protocol.Range{End: protocol.Position{Character: 6}}, NewText: "import"}
		return &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{uri.File(filepath.Join(root, "src/main.ts")): {same}}}, nil
	}
	s.reveal("src/lib/note.txt")
	for id, to := range map[string]string{"src/lib/note.txt": "src/pages/note.txt", "src/tax.ts": "src/lib/tax.ts"} {
		s.reveal(id)
		d.Settle()
		s.focus.Select(int(PaneTree))
		s.selectTreeID(id)
		d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'x', Mod: flatte.ModCtrl})
		s.selectTreeID(pathParent(to))
		d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'v', Mod: flatte.ModCtrl})
		want := "Moved " + pathBase(id) + " → " + pathParent(to)
		waitFor(t, d, want, func(s *State) bool { return idle(s) && s.notice == want })
		readFile(t, root, to)
		if s.renamePreview != nil {
			t.Error("asked about nothing")
		}
	}
}

// Where ESLint answers for files without a server of their own, a file that
// moves waits for nobody, and what was not done is said.
func TestAMoveWithESLintAlone(t *testing.T) {
	t.Parallel()
	l := lintedProject(t, "src/main.ts", withESLint, serverESLint)
	l.waitSaid(t, "a rule")
	typeRename(t, l.d, "src/main.ts", "start.ts")
	waitFor(t, l.d, "the move", func(s *State) bool { return idle(s) && s.notice != "" })
	s := l.d.State()
	if s.renamePreview != nil || !strings.Contains(s.notice, "there is no language server for TypeScript") {
		t.Errorf("said %q, preview %v", s.notice, s.renamePreview)
	}
	readFile(t, l.root, "src/start.ts")
	openAll(t, l.d, "src/start.ts")
	l.waitSaid(t, "a rule")
}

// A Go folder an agent or git took away, while Files still shows it, is an
// error to say, not a crash.
func TestMovingAGoFolderThatIsGone(t *testing.T) {
	t.Parallel()
	d, root := openShop(t, true)
	s := d.State()
	s.reveal("cart")
	d.Settle()
	s.focus.Select(int(PaneTree))
	s.beginTreeRename("cart")
	if err := os.Rename(filepath.Join(root, "cart"), filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	s.treeEdit.name.Value = "basket"
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "a word about it", func(s *State) bool { return idle(s) && (s.notice != "" || s.renamePreview != nil) })
	if p := s.renamePreview; p == nil || p.failed != "cart is not on disk any more" {
		t.Errorf("notice %q, preview %+v", s.notice, p)
	}
}

// Quitting waits for a move under way, and for its imports.
func TestQuitWaitsForAMove(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	typeRename(t, d, "src/lib/note.txt", "word.txt")
	if s := d.State(); s.fileOp == nil || !s.fileOp.running {
		t.Fatal("it does not move yet")
	}
	d.Send(flatte.QuitRequest{})
	if d.Quit() {
		t.Fatal("quits while the file moves")
	}
	d.Settle()
	if !d.Quit() {
		t.Fatal("does not quit after it")
	}
	readFile(t, root, "src/lib/word.txt")

	d, root, _ = openWeb(t)
	typeRename(t, d, "src/cart.ts", "basket.ts")
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
	d.Send(key(flatte.KeyEnter))
	d.State().leaveAfterChange = "quitting" // asked while it moved: the driver has no moment between
	waitFor(t, d, "quitting", func(*State) bool { return d.Quit() })
	hasImport(t, root, "src/main.ts", "./basket")
	hasImport(t, root, "src/pages/home.ts", "../basket")
	readFile(t, root, "src/basket.ts")
}

// A row cut in Files, or a move that waits for its answer, is of the folder
// left: another one opened in the window has files of the same names.
func TestACutStaysInItsFolder(t *testing.T) {
	t.Parallel()
	root, other := restoreRoot(t, webFiles), restoreRoot(t, webFiles)
	d, do := placesDoing(t, root)
	s := d.State()
	s.reveal("src/lib/note.txt")
	d.Settle()
	s.focus.Select(int(PaneTree))
	s.selectTreeID("src/lib/note.txt")
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'x', Mod: flatte.ModCtrl})
	if s.treeCut == "" {
		t.Fatal("not cut")
	}
	s.moveAsk = &renamePreviewState{moving: &treeOperation{stateRoot: s.root}}
	do(func(s *State, fx flatte.Effects[State]) { s.switchTo(switchTarget{root: other}, fx) })
	waitFor(t, d, "the other folder", func(s *State) bool { return s.root == other && !s.scanning })
	if s.moveAsk != nil {
		t.Error("a move of the folder left still asks")
	}
	s.reveal("src/pages/home.ts")
	d.Settle()
	s.focus.Select(int(PaneTree))
	s.selectTreeID("src/pages")
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'v', Mod: flatte.ModCtrl})
	d.Settle()
	for _, at := range []string{root, other} {
		readFile(t, at, "src/lib/note.txt")
	}
}
