package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func shows(s *State) bool {
	return s.renamePreview != nil && s.renamePreview.open && len(s.renamePreview.rows) > 0
}

// webRenamed renames src/cart.ts to basket.ts with its imports.
func webRenamed(t *testing.T) (*flatest.Driver[State], string) {
	t.Helper()
	d, root, _ := openWeb(t)
	typeRename(t, d, "src/cart.ts", "basket.ts")
	waitFor(t, d, "the preview", shows)
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.Contains(s.notice, "2 files") })
	d.State().focus.Select(int(PaneTree))
	return d, root
}

func writeIn(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func gone(root, name string) bool {
	_, err := os.Lstat(filepath.Join(root, name))
	return err != nil
}

// Undo and Redo of a move whose place is taken change nothing at all: the
// imports go on naming the file that moved.
func TestUndoOfAMoveWhoseNameIsTaken(t *testing.T) {
	t.Parallel()
	d, root := webRenamed(t)
	step := func(id, says string) {
		t.Helper()
		d.State().notice = ""
		d.Send(flatte.MenuEvent{ID: id})
		waitFor(t, d, "the end", func(s *State) bool { return idle(s) && s.notice != "" })
		if s := d.State(); !strings.Contains(s.notice, says) {
			t.Errorf("said %q, want %q", s.notice, says)
		}
	}
	writeIn(t, root, "src/cart.ts", "another\n")
	step(mUndo, "was not done: cart.ts is there again")
	hasImport(t, root, "src/main.ts", "./basket")
	hasImport(t, root, "src/pages/home.ts", "../basket")
	readFile(t, root, "src/basket.ts")

	if err := os.Remove(filepath.Join(root, "src/cart.ts")); err != nil {
		t.Fatal(err)
	}
	step(mUndo, "Undo Rename")
	hasImport(t, root, "src/main.ts", "./cart")
	writeIn(t, root, "src/basket.ts", "another\n")
	step(mRedo, "was not done: basket.ts is there again")
	hasImport(t, root, "src/main.ts", "./cart")
	hasImport(t, root, "src/pages/home.ts", "../cart")
	if readFile(t, root, "src/basket.ts") != "another\n" {
		t.Error("a file was written over")
	}
}

// A move back that fails once the texts are changed has them made again.
func TestUndoOfAMoveThatFailsHalfWay(t *testing.T) {
	t.Parallel()
	d, root, _ := openWeb(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: actCutPath + actSep + "src/cart.ts"})
	d.Send(flatte.MenuEvent{ID: actPastePath + actSep + "src/lib"})
	waitFor(t, d, "the preview", shows)
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && strings.Contains(s.notice, "3 files") })
	openAll(t, d, "src/main.ts") // one of them open
	writeIn(t, root, "src/lib/cart.ts", readFile(t, root, "src/lib/cart.ts")+"// mine\n")
	lib := filepath.Join(root, "src/lib") // nothing can leave it
	if err := os.Chmod(lib, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lib, 0o700) })
	s.focus.Select(int(PaneTree))
	s.notice = ""
	d.Send(flatte.MenuEvent{ID: mUndo})
	answerUndo(t, d, 0) // cart.ts changed since
	waitFor(t, d, "the end", func(s *State) bool { return idle(s) && s.notice != "" })
	if !strings.Contains(s.notice, "was not done") {
		t.Errorf("said %q", s.notice)
	}
	hasImport(t, root, "src/main.ts", "./lib/cart")
	hasImport(t, root, "src/pages/home.ts", "../lib/cart")
	if text := s.files["src/main.ts"].doc.Text().String(); !strings.Contains(text, "./lib/cart") || s.files["src/main.ts"].doc.Dirty() {
		t.Errorf("the editor has %q", text)
	}
	if err := os.Chmod(lib, 0o700); err != nil {
		t.Fatal(err)
	}
	s.notice = ""
	d.Send(flatte.MenuEvent{ID: mUndo})
	answerUndo(t, d, 0)
	waitFor(t, d, "Undo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Undo Move") })
	hasImport(t, root, "src/main.ts", "./cart")
	readFile(t, root, "src/cart.ts")
}

// With every changed import edited since, Undo asks before the file goes back
// without them; a no leaves it.
func TestUndoOfAMoveWhoseImportsWereEdited(t *testing.T) {
	t.Parallel()
	for _, open := range []bool{false, true} {
		for _, button := range []int{1, 0} {
			d, root := webRenamed(t)
			for _, name := range []string{"src/main.ts", "src/pages/home.ts"} {
				if open {
					openAll(t, d, name)
					s := d.State()
					s.replaceInFile(s.files[name], []editor.Replacement{{Text: "// mine\n"}}, firstFx(s))
				} else {
					writeIn(t, root, name, "// mine\n"+readFile(t, root, name))
				}
			}
			s := d.State()
			s.focus.Select(int(PaneTree))
			s.notice = ""
			d.Send(flatte.MenuEvent{ID: mUndo})
			q := answerUndo(t, d, button)
			if !strings.Contains(q.Message, "home.ts and main.ts have changed since") || !strings.Contains(q.Message, "imports stay") {
				t.Errorf("asked %+v", q)
			}
			waitFor(t, d, "the end", idle)
			d.Settle()
			if gone(root, "src/cart.ts") != (button == 1) {
				t.Errorf("answer %d: the file is back: %v", button, !gone(root, "src/cart.ts"))
			}
			if !open && !strings.Contains(readFile(t, root, "src/main.ts"), "'./basket'") {
				t.Error("an edited file was changed")
			}
		}
	}
}

// A server's answer takes no keys that are meant for something else: it
// waits in the status bar until it is shown.
func TestAMovesAnswerWaitsForTheUser(t *testing.T) {
	t.Parallel()
	answers := map[string]func(root *string) *lsptest.Server{
		"preview": webServer,
		"failure": func(root *string) *lsptest.Server {
			fake := webServer(root)
			fake.WillRename = func(context.Context, *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
				return nil, &protocolError{"no project"}
			}
			return fake
		},
	}
	for name, server := range answers {
		for _, by := range []string{"mouse", "keyboard"} {
			t.Run(name+" "+by, func(t *testing.T) {
				t.Parallel()
				root := restoreRoot(t, webFiles)
				fake := server(&root)
				answer, meanwhile := fake.WillRename, ""
				d := launch(t, root, withLanguageServer(fake, "typescript"))
				d.Resize(180, 40)
				fake.WillRename = func(ctx context.Context, p *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
					meanwhile = frameText(d.Frame()) // the driver waits for this answer
					return answer(ctx, p)
				}
				s := d.State()
				typeRename(t, d, "src/cart.ts", "basket.ts")
				d.Send(flatte.MenuEvent{ID: mFindInFiles})
				typeText(d, "ta")
				d.Advance(navigationPatience)
				typeText(d, "x")
				d.Settle()
				waitFor(t, d, "the answer", func(s *State) bool { return s.fileOp == nil })
				if !strings.Contains(meanwhile, "Looking for the imports of cart.ts") {
					t.Errorf("while it was asked:\n%s", meanwhile)
				}
				if !s.findWin.open || s.findWin.search.query.Value != "tax" || s.renamePreview != nil {
					t.Fatalf("Find in Files: open %v, %q; preview %v", s.findWin.open, s.findWin.search.query.Value, s.renamePreview != nil)
				}
				d.Send(key(flatte.KeyEnter))
				d.Settle()
				if gone(root, "src/cart.ts") {
					t.Fatal("an Enter meant for Find moved the file")
				}
				d.Send(key(flatte.KeyEscape))
				d.Settle()
				if s.findWin.open {
					d.Send(key(flatte.KeyEscape))
				}
				if s.renamePreview != nil || !strings.Contains(statusLine(d), "cart.ts") {
					t.Fatalf("the status bar: %s", statusLine(d))
				}
				if by == "mouse" {
					clickTarget(t, d, idMoveShow)
				} else {
					d.Send(flatte.MenuEvent{ID: mShowMove})
				}
				if s.renamePreview == nil || !s.renamePreview.open || s.moveAsk != nil {
					t.Fatal("it does not show")
				}
				d.Send(key(flatte.KeyEnter))
				waitFor(t, d, "the move", func(s *State) bool { return idle(s) && !gone(root, "src/basket.ts") })
				d.Settle()
				if name == "preview" {
					hasImport(t, root, "src/main.ts", "./basket")
				}
			})
		}
	}
}

// With the setting Always, a question about read-only files waits as well.
func TestAnUnaskedMovesQuestionWaitsForTheUser(t *testing.T) {
	t.Parallel()
	for _, waits := range []bool{true, false} {
		d, root, _ := openWeb(t)
		s := d.State()
		s.settings.cfg.Files.UpdateImports = config.UpdateImportsAlways
		if err := os.Chmod(filepath.Join(root, "src/main.ts"), 0o400); err != nil {
			t.Fatal(err)
		}
		typeRename(t, d, "src/cart.ts", "basket.ts")
		if !waits {
			d.Send(key(flatte.KeyTab))
		}
		waitFor(t, d, "the answer", func(s *State) bool { return s.fileOp == nil })
		if _, asked := d.Dialog(); asked != waits || s.notice != "" || (s.moveAsk == nil) != waits || gone(root, "src/cart.ts") {
			t.Errorf("waits %v: asked %v, in the status bar %v", waits, asked, s.moveAsk != nil)
		}
	}
}

// Left alone, the panel shows after a while and the answer takes its place;
// one press elsewhere and neither does.
func TestAMovesPanelShowsToAUserWhoWaits(t *testing.T) {
	t.Parallel()
	for _, waits := range []bool{true, false} {
		d, root, fake := openWeb(t)
		d.Resize(180, 40)
		s := d.State()
		answer, meanwhile := fake.WillRename, ""
		fake.WillRename = func(ctx context.Context, p *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
			meanwhile = frameText(d.Frame())
			return answer(ctx, p)
		}
		typeRename(t, d, "src/cart.ts", "basket.ts")
		if !waits {
			r := frameLayout(d).Rects[treeRowPrefix+"src/tax.ts"]
			d.Send(flatte.MouseEvent{X: r.X + 6, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
			d.Send(flatte.MouseEvent{X: r.X + 6, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
			if s.treeEdit != nil || s.currentPath() != "src/tax.ts" {
				t.Errorf("the press was lost: editing %v, shows %q", s.treeEdit != nil, s.currentPath())
			}
		}
		d.Advance(navigationPatience)
		waitFor(t, d, "the answer", func(s *State) bool { return s.fileOp == nil })
		if panel := strings.Contains(meanwhile, "Looking for its imports…"); panel != waits {
			t.Errorf("waits %v: panel %v", waits, panel)
		}
		if shows(s) != waits {
			t.Errorf("waits %v: preview %v", waits, shows(s))
		}
		if gone(root, "src/cart.ts") {
			t.Error("moved")
		}
	}
}

// What cannot be done while imports are looked for, or a move waits, says so.
func TestFileOperationsSayWhatTheyWaitFor(t *testing.T) {
	t.Parallel()
	for name, do := range map[string]func(s *State, fx flatte.Effects[State]){
		"new file":  func(s *State, _ flatte.Effects[State]) { s.beginTreeEdit(treeCreateFile, "src") },
		"rename":    func(s *State, _ flatte.Effects[State]) { s.beginTreeRename("src/tax.ts") },
		"duplicate": func(s *State, fx flatte.Effects[State]) { s.startTreeDuplicate("src/tax.ts", fx) },
		"trash":     func(s *State, fx flatte.Effects[State]) { s.confirmTreeTrash("src/tax.ts", fx) },
		"move to":   func(s *State, fx flatte.Effects[State]) { s.openMover("src/tax.ts", fx) },
		"drag":      func(s *State, fx flatte.Effects[State]) { s.moveInto("src/tax.ts", "src/lib", fx) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, _, _ := openWeb(t)
			s := d.State()
			typeRename(t, d, "src/cart.ts", "basket.ts")
			s.notice = ""
			do(s, firstFx(s))
			if s.notice != "Still looking for the imports of cart.ts" {
				t.Errorf("said %q", s.notice)
			}
		})
	}
	t.Run("a second move", func(t *testing.T) {
		t.Parallel()
		d, root, _ := openWeb(t)
		s := d.State()
		typeRename(t, d, "src/cart.ts", "basket.ts")
		d.Send(key(flatte.KeyTab))
		waitFor(t, d, "the answer", func(s *State) bool { return s.moveAsk != nil })
		s.moveInto("src/tax.ts", "src/lib", firstFx(s))
		d.Settle()
		if !strings.Contains(s.notice, "cart.ts") || gone(root, "src/tax.ts") || s.fileOp != nil {
			t.Errorf("said %q", s.notice)
		}
	})
}

// Folders made for a move go again with Undo, and when the move fails, but
// for those something else is in; Redo makes them again.
func TestFoldersMadeForAMove(t *testing.T) {
	t.Parallel()
	move := func(t *testing.T, d *flatest.Driver[State], folder string) {
		t.Helper()
		d.State().notice = ""
		d.Send(flatte.MenuEvent{ID: actMovePath + actSep + "src/lib/note.txt"})
		waitFor(t, d, "the folders", func(s *State) bool { return s.mover.open && s.mover.folders != nil })
		typeText(d, folder)
		d.Send(key(flatte.KeyEnter))
		d.Settle()
		waitFor(t, d, "the move", idle)
	}
	undo := func(t *testing.T, d *flatest.Driver[State], id string) {
		t.Helper()
		d.State().focus.Select(int(PaneTree))
		d.State().notice = ""
		d.Send(flatte.MenuEvent{ID: id})
		waitFor(t, d, "the step", func(s *State) bool { return idle(s) && s.notice != "" })
	}
	t.Run("undo and redo", func(t *testing.T) {
		t.Parallel()
		d, root, _ := openWeb(t)
		move(t, d, "new/deep/er")
		readFile(t, root, "new/deep/er/note.txt")
		for range 2 {
			undo(t, d, mUndo)
			readFile(t, root, "src/lib/note.txt")
			if !gone(root, "new") {
				t.Fatal("the folders stay")
			}
			undo(t, d, mRedo)
			readFile(t, root, "new/deep/er/note.txt")
		}
	})
	t.Run("something else in one", func(t *testing.T) {
		t.Parallel()
		d, root, _ := openWeb(t)
		move(t, d, "new/deep/er")
		writeIn(t, root, "new/deep/mine.txt", "mine\n")
		undo(t, d, mUndo)
		if readFile(t, root, "new/deep/mine.txt") != "mine\n" || !gone(root, "new/deep/er") {
			t.Error("not only the empty ones went")
		}
	})
	t.Run("a failed move", func(t *testing.T) {
		t.Parallel()
		d, root, _ := openWeb(t)
		lib := filepath.Join(root, "src/lib")
		if err := os.Chmod(lib, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(lib, 0o700) })
		move(t, d, "new/deep/er")
		readFile(t, root, "src/lib/note.txt")
		if !gone(root, "new") {
			t.Error("folders stay for nothing")
		}
	})
}

// One Go file that goes to another package: Penne says what gopls does and
// does not, before it moves and as it is: nothing is changed in any file.
func TestMovingOneGoFile(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"enter", "anyway", "cancel", "escape"} {
		t.Run(answer, func(t *testing.T) {
			t.Parallel()
			d, root := openShop(t, true)
			d.Resize(140, 40)
			s := d.State()
			before := map[string]string{}
			for name := range shopFiles {
				before[name] = readFile(t, root, name)
			}
			s.moveInto("cart/twice.go", "api", firstFx(s))
			waitFor(t, d, "the question", func(s *State) bool { return s.renamePreview != nil && !s.renamePreview.waiting })
			frame := strings.Join(strings.Fields(frameText(d.Frame())), " ")
			for _, want := range []string{"Move twice.go → api", "gopls updates imports when a whole folder moves, not for one file", "Move Anyway", "Cancel"} {
				if !strings.Contains(frame, want) {
					t.Errorf("the question lacks %q:\n%s", want, frameText(d.Frame()))
				}
			}
			for _, not := range []string{"could not", "Update Imports", "Space Toggle"} {
				if strings.Contains(frame, not) {
					t.Errorf("the question has %q", not)
				}
			}
			switch answer {
			case "enter":
				d.Send(key(flatte.KeyEnter))
			case "anyway":
				clickTarget(t, d, idRenamePreviewLeave)
			case "cancel":
				clickTarget(t, d, idRenamePreviewCancel)
			case "escape":
				d.Send(key(flatte.KeyEscape))
			}
			moves := answer == "enter" || answer == "anyway"
			waitFor(t, d, "the end", func(s *State) bool { return idle(s) && s.renamePreview == nil && (s.notice != "") == moves })
			if moves { // what gopls may do of it once it is told
				for range 100 {
					time.Sleep(5 * time.Millisecond)
					d.Settle()
				}
			}
			for name, text := range before {
				if name == "cart/twice.go" && moves {
					name = "api/twice.go"
				}
				if got := readFile(t, root, name); got != text {
					t.Errorf("%s was changed:\n%s", name, got)
				}
			}
		})
	}
	t.Run("a new name in its folder", func(t *testing.T) {
		t.Parallel()
		d, root := openShop(t, true)
		typeRename(t, d, "cart/twice.go", "double.go")
		waitFor(t, d, "the rename", func(s *State) bool { return idle(s) && s.treeEdit == nil })
		if s := d.State(); s.renamePreview != nil || s.notice != "" {
			t.Errorf("asked, or said %q", s.notice)
		}
		readFile(t, root, "cart/double.go")
	})
}

// Whether a language's server is started for a move is what its folder says,
// Penne's or the user's: none of its files is open.
func TestServersAreStartedForAMove(t *testing.T) { // not in parallel: the languages are the process's
	settings := freshSettings(t)
	languageFile(t, settings, "brew/language.json", `{"name": "Brew", "extensions": [".brew"], "server": {"command": "brew-server", "movesFiles": "files"}}`)
	languageFile(t, settings, "malt/language.json", `{"name": "Malt", "extensions": [".malt"], "server": {"command": "malt-server"}}`)
	for ext, asked := range map[string]bool{"rs": true, "brew": true, "malt": false, "py": false} {
		t.Run(ext, func(t *testing.T) {
			root := restoreRoot(t, map[string]string{"cart." + ext: "a\n", "main." + ext: "use cart\n"})
			fake := lsptest.New()
			fake.Follows = []string{"**/*." + ext}
			fake.WillRename = func(context.Context, *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
				return &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{uri.File(filepath.Join(root, "main."+ext)): {{
					Range: protocol.Range{Start: protocol.Position{Character: 4}, End: protocol.Position{Character: 8}}, NewText: "basket"}}}}, nil
			}
			d := launch(t, root, settingsAt(settings), withLanguageServer(fake, "rust", "brew", "malt", "python"))
			typeRename(t, d, "cart."+ext, "basket."+ext)
			waitFor(t, d, "the answer", func(s *State) bool { return s.fileOp == nil })
			if got := len(fake.Messages("workspace/willRenameFiles")) > 0; got != asked || shows(d.State()) != asked {
				t.Fatalf("asked: %v, shown: %v", got, shows(d.State()))
			}
			if asked {
				d.Send(key(flatte.KeyEnter))
				waitFor(t, d, "the move", func(s *State) bool { return idle(s) && s.notice != "" })
				if got := readFile(t, root, "main."+ext); got != "use basket\n" {
					t.Errorf("main has %q", got)
				}
			}
		})
	}
}
