package app

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/restore"
)

// insertEdit is a server's edit that puts text above line of the file name.
func insertEdit(s *State, name string, line uint32, text string) lsp.WorkspaceEdit {
	at := lsp.Position{Line: line}
	return lsp.WorkspaceEdit{Files: []lsp.FileEdit{{URI: string(uri.File(s.diskPath(name))), Edits: []lsp.TextEdit{{Range: lsp.Range{Start: at, End: at}, NewText: text}}}}}
}

func firstFx(s *State) flatte.Effects[State] { return s.shared().each()[0].fx }

// closedCart opens handler.go, which uses cart.go's Total, under gopls;
// cart.go is in no tab.
func closedCart(t *testing.T) (d *flatest.Driver[State], root string, rename func(line, col uint32, to string) error) {
	t.Helper()
	gopls := withGopls(t)
	root = restoreRoot(t, map[string]string{
		"go.mod":     "module shop\n\ngo 1.24\n",
		"cart.go":    "package shop\n\nfunc Total(a int) int { return a }\n",
		"handler.go": "package shop\n\nvar sum = Total(1)\n",
	})
	d = launch(t, root, gopls)
	d.Resize(160, 40)
	openAll(t, d, "handler.go")
	s := d.State()
	waitFor(t, d, "gopls", func(s *State) bool { return s.files["handler.go"].diagnostics.answered })
	for range 3 {
		tick(d)
	}
	f := s.files["handler.go"]
	return d, root, func(line, col uint32, to string) error {
		t.Helper()
		svc := s.servingService(f)
		s.syncLanguageText(svc, f)
		base := s.askedOf(f, "Rename")
		e, err := svc.service.Rename(t.Context(), lsp.RenameQuery{PositionQuery: lsp.PositionQuery{URI: s.fileURI("handler.go"), Version: f.lspVersion, At: lsp.Position{Line: line, Character: col}}, NewName: to})
		if err != nil {
			return err
		}
		applied := false
		s.applyWorkspaceEdit(e, base, firstFx(s), func(_ *State, ok bool, reason string) {
			if applied = true; !ok {
				t.Errorf("rename to %s: %s", to, reason)
			}
		})
		waitFor(t, d, "the rename", func(*State) bool { return applied })
		return nil
	}
}

// A refactoring asked for right after another wrote a file no tab has is
// computed on what that one left there.
func TestRefactoringRightAfterAnotherWroteAClosedFile(t *testing.T) {
	t.Parallel()
	d, root, rename := closedCart(t)
	s := d.State()
	s.applyWorkspaceEdit(insertEdit(s, "cart.go", 0, "// one\n// two\n"), s.askedOf(s.files["handler.go"], "Fix"), firstFx(s), func(_ *State, ok bool, reason string) {
		if !ok {
			t.Error(reason)
		}
	})
	d.Settle()
	for _, to := range []string{"Sum", "Amount"} { // the second, of a name the server knows from the first alone
		if err := rename(2, 10, to); err != nil {
			t.Fatalf("rename to %s: %v", to, err)
		}
		if got := readFile(t, root, "cart.go"); !strings.Contains(got, "// one\n// two\npackage shop\n\nfunc "+to+"(a int)") {
			t.Fatalf("cart.go: %q", got)
		}
	}
}

// Reverting a file no tab has is a write like any other: a bookmark follows
// its line, and an edit computed before it is refused.
func TestRevertOfAClosedFileIsAWriteLikeAnyOther(t *testing.T) {
	t.Parallel()
	d, s, write, read := onDiskTest(t)
	write("new\nnew\none\ntwo\n")
	tick(d)
	press(t, d, idDiskUse)
	d.Send(cmdKey('w'))
	d.Settle()
	s.bookmarks = append(s.bookmarks, restore.Bookmark{Path: "a.txt", Line: 3})
	asked := editBase{label: "Fix", writes: s.shared().writes}
	pickSub(t, d, treeRowPrefix+"a.txt", "Local History", "Show History")
	waitFor(t, d, "the local history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
	clickText(t, d, keptOpened, 0, 160, flatte.MouseLeft, 1)
	waitFor(t, d, "the version's diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.local() && dv.computed })
	clickTarget(t, d, idStageFile)
	waitFor(t, d, "the file reverted", func(s *State) bool { return read() == "one\ntwo\n" && s.shared().writing == "" })
	if got := s.bookmarks[0].Line; got != 1 {
		t.Errorf("the bookmark on “two” (line 1 now) is on %d", got)
	}
	s.applyWorkspaceEdit(insertEdit(s, "a.txt", 1, "// above new 2\n"), asked, firstFx(s), func(_ *State, ok bool, _ string) {
		if ok {
			t.Error("an edit computed before the revert was made after it")
		}
	})
	d.Settle()
	if got := read(); got != "one\ntwo\n" {
		t.Errorf("a.txt %q", got)
	}
}

// A deleted file the user restores is known as the user's, so a review of a
// session does not take it for the session's.
func TestARestoredFileIsTheUsers(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root, stateAt(withState(t)))
	d.Settle()
	s := d.State()
	s.agents.sessions["w"] = &agent.Session{ID: "w", State: agent.Idle, Reported: true, Cwd: s.rootAbs()}
	store := s.localStore()
	if err := store.Mark("dir/gone.txt", []byte("one\r\ntwo"), keptDelete); err != nil {
		t.Fatal(err)
	}
	kept, err := store.History("dir/gone.txt")
	if err != nil || len(kept) != 1 {
		t.Fatal(kept, err)
	}
	writes := s.shared().writes
	s.restoreDeleted(&historyList{folder: true, path: rootID}, kept[0], firstFx(s))
	waitFor(t, d, "the file back", func(s *State) bool { return s.currentFile().ready() && s.currentFile().path == "dir/gone.txt" })
	if got := readFile(t, root, "dir/gone.txt"); got != "one\r\ntwo" {
		t.Errorf("restored %q", got)
	}
	if !penneWrote(store, "dir/gone.txt") {
		t.Error("the file is not known as the user's")
	}
	if s.shared().writes == writes {
		t.Error("the write is not noted")
	}
}

// A quit that waited for a change stays when the change fails, or stops to
// ask, in the window it was made in and in another.
func TestQuitStaysWhenTheChangeIsNotMade(t *testing.T) {
	t.Parallel()
	for _, asks := range []bool{false, true} {
		root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "sub/x.txt": "x\n"})
		if asks {
			readOnlyShop(t, root, "b.txt")
		}
		d, sh := launchShell(t, root, stateOff())
		openFolderIn(t, d, filepath.Join(root, "sub"))
		first, second := sh.windows[""], sh.windows[sh.order()[1]]
		focusWindow(d, first)
		s, told := first.s, error(nil)
		disk := s.diskPath("b.txt")
		s.runSteps("Rename", []changeStep{{name: "b.txt", path: disk, disk: &diskEdit{disk: disk, change: func(text buffer.Text) (buffer.Text, error) {
			if asks {
				return text.WithLines([]string{"new"}), nil
			}
			return text, errors.New("disk full")
		}}}}, first.fx, func(_ *State, err error) { told = err })
		s.requestLeave("quitting", first.fx)
		second.s.requestLeave("closing", second.fx)
		if s.leaveAfterChange == "" || second.s.leaveAfterChange == "" {
			t.Fatal("it does not wait for the change")
		}
		waitForShell(t, d, "the change to end", func(*Shell) bool { return s.shared().writing == "" })
		d.Settle()
		if d.Quit() || sh.quitting || len(sh.order()) != 2 || s.leaveAfterChange != "" {
			t.Fatalf("asks %v: quit %v, quitting %v, %d windows", asks, d.Quit(), sh.quitting, len(sh.order()))
		}
		if !strings.Contains(second.s.notice, "Rename was not made") {
			t.Errorf("asks %v: the other window says %q", asks, second.s.notice)
		}
		if _, up := d.Dialog(); up != asks || told == nil != asks {
			t.Fatalf("asks %v: question %v, told %v", asks, up, told)
		}
		if asks { // going on makes the change, and quits nothing
			d.Answer(flatte.DialogResult{Button: 0})
			waitForShell(t, d, "the change", func(*Shell) bool { return readFile(t, root, "b.txt") == "new\n" && s.shared().writing == "" })
			if d.Settle(); d.Quit() || told != nil {
				t.Errorf("quit %v, told %v", d.Quit(), told)
			}
		}
	}
}
