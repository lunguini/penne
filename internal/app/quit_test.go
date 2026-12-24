package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
)

func quitAlert(t *testing.T, d *flatest.Driver[State]) *flatte.AlertDialog {
	t.Helper()
	dlg, ok := d.Dialog()
	if !ok {
		return nil
	}
	if dlg.Alert == nil {
		t.Fatalf("dialog is not an alert: %+v", dlg)
	}
	return dlg.Alert
}

func TestQuitWithNothingUnsavedQuitsAtOnce(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	d.Send(flatte.QuitRequest{})
	if !d.Quit() || quitAlert(t, d) != nil {
		t.Fatalf("quit=%v alert=%v", d.Quit(), quitAlert(t, d))
	}
}

func TestQuitAsksAboutUnsavedFiles(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "README.md", stateOff())
	typeText(d, "x")
	d.Send(flatte.QuitRequest{})
	a := quitAlert(t, d)
	if a == nil || d.Quit() {
		t.Fatalf("no alert (quit=%v)", d.Quit())
	}
	if !strings.Contains(a.Title, "README.md") || len(a.Buttons) != 3 || a.Buttons[2] != "Cancel" {
		t.Fatalf("alert = %+v", a)
	}
	// A second request while the alert is up does not stack another.
	d.Send(flatte.QuitRequest{})

	d.Answer(flatte.DialogResult{Button: quitCancel})
	if d.Quit() {
		t.Fatal("Cancel quit")
	}
	if _, more := d.Dialog(); more {
		t.Fatal("a second alert was stacked")
	}
	// Esc dismisses (button -1): also stays.
	d.Send(flatte.QuitRequest{})
	d.Answer(flatte.DialogResult{Button: -1})
	if d.Quit() {
		t.Fatal("dismissed alert quit")
	}
	// Don't Save quits and leaves the file as it was.
	d.Send(flatte.QuitRequest{})
	d.Answer(flatte.DialogResult{Button: quitDiscard})
	if !d.Quit() {
		t.Fatal("Don't Save did not quit")
	}
	disk, _ := os.ReadFile(filepath.Join(root, "README.md"))
	if strings.HasPrefix(string(disk), "x") {
		t.Fatal("Don't Save wrote the file")
	}
}

func TestQuitSaveAllSavesThenQuits(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "README.md", stateOff())
	typeText(d, "a")
	d.Send(key(flatte.KeyEscape))
	selectPath(t, d, "long.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	typeText(d, "b")

	// Ctrl+Q takes the same path as the window's quit gestures.
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'q', Mod: flatte.ModCtrl})
	a := quitAlert(t, d)
	if a == nil || !strings.Contains(a.Title, "2 files") {
		t.Fatalf("alert = %+v", a)
	}
	d.Answer(flatte.DialogResult{Button: quitSaveAll})
	if d.Quit() {
		t.Fatal("quit before the saves landed")
	}
	d.Settle()
	if !d.Quit() {
		t.Fatal("did not quit after saving")
	}
	for name, prefix := range map[string]string{"README.md": "a# Demo", "long.txt": "bline 1"} {
		disk, _ := os.ReadFile(filepath.Join(root, name))
		if !strings.HasPrefix(string(disk), prefix) {
			t.Errorf("%s on disk = %q, want prefix %q", name, disk, prefix)
		}
	}
}

func TestQuitSaveAllStaysWhenASaveFails(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "README.md", stateOff())
	typeText(d, "a")
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o755) })
	d.Send(flatte.QuitRequest{})
	d.Answer(flatte.DialogResult{Button: quitSaveAll})
	d.Settle()
	s := d.State()
	if d.Quit() || s.quitAfterSave {
		t.Fatalf("quit=%v quitAfterSave=%v after a failed save", d.Quit(), s.quitAfterSave)
	}
	if s.currentFile().path != "README.md" || !strings.Contains(frameText(d.Frame()), "could not be saved") {
		t.Fatalf("failure not shown:\n%s", frameText(d.Frame()))
	}
	// The notice clears on the next key.
	d.Send(key(flatte.KeyRight))
	if strings.Contains(frameText(d.Frame()), "could not be saved") {
		t.Fatal("notice did not clear")
	}
}

func TestQuitSaveAllCancelsWhenFileMoves(t *testing.T) {
	t.Parallel()
	for _, when := range []string{"before save", "during save"} {
		t.Run(when, func(t *testing.T) {
			t.Parallel()
			d, _ := editing(t, "README.md", stateOff())
			typeText(d, "x")
			s := d.State()
			move := s.pathOpFor(s.currentFile().openFile)
			d.Send(flatte.QuitRequest{})
			if when == "before save" {
				move.moving.Store(true)
			}
			d.Answer(flatte.DialogResult{Button: quitSaveAll})
			if when == "during save" {
				move.generation.Add(1)
			}
			d.Settle()
			move.moving.Store(false)
			d.Send(cmdKey('s'))
			d.Settle()
			if d.Quit() || s.quitAfterSave || s.currentFile().doc.Dirty() {
				t.Fatalf("quit=%v pending=%v dirty=%v after later save", d.Quit(), s.quitAfterSave, s.currentFile().doc.Dirty())
			}
		})
	}
}

func TestUnsavedTitle(t *testing.T) {
	t.Parallel()
	mk := func(paths ...string) []*openFile {
		var out []*openFile
		for _, p := range paths {
			out = append(out, fileAt(p))
		}
		return out
	}
	if got := unsavedTitle(mk("a/b.go"), "quitting"); got != "Save changes to b.go before quitting?" {
		t.Errorf("one: %q", got)
	}
	got := unsavedTitle(mk("1", "2", "3", "4", "5", "6"), "quitting")
	if !strings.Contains(got, "6 files") || !strings.Contains(got, "and 3 more") {
		t.Errorf("many: %q", got)
	}
}

// Quitting (or closing the window) asks before it stops a command a plain
// shell is running: Cancel stays, Quit goes on to the unsaved files' own
// question. Idle shells, and those zmx keeps, end without one.
func TestQuitAsksBeforeStoppingBusyShells(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md", stateOff())
	s := d.State()
	idle, busy := fakeTerminal(t), fakeTerminal(t)
	idle.feed([]byte("\x1b]133;A\x07$ \x1b]133;B\x07ls\r\n\x1b]133;C\x07a.txt\r\n\x1b]133;D;0\x07"))
	busy.feed([]byte("\x1b]133;A\x07$ \x1b]133;B\x07claude\r\n\x1b]133;C\x07working\r\n"))
	typeText(d, "x")
	addFakeTerminal(s, idle)
	addFakeTerminal(s, busy)
	d.Send(flatte.QuitRequest{})
	a := quitAlert(t, d)
	if d.Quit() || a == nil || a.Title != "1 terminal is running a command that will stop" || a.Buttons[0] != "Quit" {
		t.Fatalf("quit %v, alert %+v", d.Quit(), a)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	if d.Quit() || quitAlert(t, d) != nil || s.confirmingQuit {
		t.Fatal("Cancel did not stay")
	}
	d.Send(flatte.QuitRequest{})
	d.Answer(flatte.DialogResult{Button: 0})
	if a := quitAlert(t, d); d.Quit() || a == nil || !strings.Contains(a.Title, "README.md") {
		t.Fatalf("the unsaved file was not asked about next: %+v", a)
	}
	d.Answer(flatte.DialogResult{Button: quitCancel})
	busy.session = "penne-kept" // zmx keeps it
	d.Send(flatte.QuitRequest{})
	if a := quitAlert(t, d); a == nil || !strings.Contains(a.Title, "README.md") {
		t.Fatalf("a kept shell was asked about: %+v", a)
	}
}

// Comments no agent was given are asked about when the state they are kept
// in cannot be written: with no file unsaved, and beside one that is.
func TestQuitAsksAboutCommentsItCannotKeep(t *testing.T) {
	t.Parallel()
	for _, unsaved := range []bool{false, true} {
		t.Run(fmt.Sprint("unsaved file ", unsaved), func(t *testing.T) {
			t.Parallel()
			root, dir := restoreRoot(t, map[string]string{"a.txt": "a\n"}), withState(t)
			d := launch(t, root, stateAt(dir))
			s := d.State()
			s.agents.sessions["a"] = &agent.Session{ID: "a", State: agent.Done, Goal: "g", Root: s.rootAbs(), Last: time.Now(), Files: []string{"x"}}
			s.agents.comments = []restore.Comment{{ID: "c", Session: "a", Body: "not sent"}, {ID: "d", Session: "a", Draft: "half a"}, {ID: "e", Session: "a", Body: "sent", Sent: true}}
			if unsaved {
				openAll(t, d, "a.txt")
				typeText(d, "x")
			}
			d.Settle()
			store := restore.StoreFile(dir)
			was, _ := os.ReadFile(store)
			_ = os.Remove(store)
			if err := os.Mkdir(store, 0o700); err != nil { // nothing can be written there
				t.Fatal(err)
			}
			d.Send(flatte.QuitRequest{})
			a := quitAlert(t, d)
			if a == nil || d.Quit() {
				t.Fatalf("not asked (quit %v)", d.Quit())
			}
			if unsaved {
				if !strings.Contains(a.Title, "a.txt") || !strings.Contains(a.Message, "2 comments cannot be kept either way") {
					t.Fatalf("asked %+v", a)
				}
				return
			}
			if a.Title != "Lose 2 comments by quitting?" || strings.Join(a.Buttons, "|") != "Try Again|Quit Anyway|Cancel" {
				t.Fatalf("asked %+v", a)
			}
			d.Answer(flatte.DialogResult{Button: 2})
			if d.Quit() {
				t.Fatal("Cancel quit")
			}
			d.Send(flatte.QuitRequest{})
			_ = os.Remove(store)
			if len(was) > 0 {
				putFile(t, store, string(was))
			}
			d.Answer(flatte.DialogResult{Button: 0}) // it can be written again
			if !d.Quit() {
				t.Fatalf("Try Again: %+v, notice %q", quitAlert(t, d), s.notice)
			}
			d.Close()
			if n := len(launch(t, root, stateAt(dir)).State().agents.comments); n != 3 {
				t.Fatalf("%d comments came back", n)
			}
		})
	}
}

// Switching workspace in one window asks before it loses comments too, as
// quitting from the next one could not.
func TestSwitchAsksAboutCommentsItCannotKeep(t *testing.T) {
	t.Parallel()
	root, other, dir := restoreRoot(t, map[string]string{"a.txt": "a\n"}), restoreRoot(t, map[string]string{"b.txt": "b\n"}), withState(t)
	d := launch(t, root, stateAt(dir))
	s := d.State()
	s.agents.sessions["a"] = &agent.Session{ID: "a", State: agent.Done, Goal: "g", Root: s.rootAbs(), Last: time.Now(), Files: []string{"x"}}
	s.agents.comments = []restore.Comment{{ID: "c", Session: "a", Body: "not sent"}}
	d.Settle()
	store := restore.StoreFile(dir)
	_ = os.Remove(store)
	if err := os.Mkdir(store, 0o700); err != nil { // nothing can be written there
		t.Fatal(err)
	}
	was := s.root
	for _, button := range []int{2, 1} { // Cancel, then Open Anyway
		d.Send(cmdKey('o', flatte.ModShift))
		d.Answer(flatte.DialogResult{Paths: []string{other}})
		d.Settle()
		a := quitAlert(t, d)
		if a == nil || a.Title != "Lose 1 comment by opening "+filepath.Base(other)+"?" || strings.Join(a.Buttons, "|") != "Try Again|Open Anyway|Cancel" {
			t.Fatalf("asked %+v; root %s", a, s.root)
		}
		d.Answer(flatte.DialogResult{Button: button})
		d.Settle()
		if left := s.root != was; left != (button == 1) {
			t.Fatalf("button %d: left %v", button, left)
		}
	}
}
