package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

func settleShell(d *flatest.Driver[Shell]) {
	for range 200 {
		d.Settle()
	}
}

// A tab closed while its save is written goes at once when another window
// has the file, and that window hears the save's end: it is saved there, and
// can be saved again.
func TestATabClosedDuringItsSaveLeavesTheOtherWindowsFileSaved(t *testing.T) {
	t.Parallel()
	var held heldSaves
	d, _, first, second, disk := sharedWindows(t, held.option)
	focusWindow(d, first)
	typeIn(d, "A")
	held.hold()
	d.Send(cmdKey('s'))
	d.Send(cmdKey('w'))
	if first.s.files["sub/x.txt"] != nil {
		t.Fatal("the tab did not close")
	}
	held.free()
	b := second.s.currentFile()
	settleShell(d)
	if b.saveOut() || b.doc.Dirty() || b.disk != nil {
		t.Fatalf("after the save: under way %v, dirty %v, disk %+v", b.saveOut(), b.doc.Dirty(), b.disk)
	}
	focusWindow(d, second)
	typeIn(d, "B")
	d.Send(cmdKey('s'))
	settleShell(d)
	if got := diskText(t, disk); b.saveOut() || b.doc.Dirty() || !strings.Contains(got, "B") {
		t.Errorf("under way %v, dirty %v, disk %q, notice %q", b.saveOut(), b.doc.Dirty(), got, second.s.notice)
	}
}

// A window that closed the file's tab still runs its save: it closes once
// that landed, and the other window's file is saved.
func TestAWindowClosesOnceTheSaveItRunsHasLanded(t *testing.T) {
	t.Parallel()
	var held heldSaves
	d, sh, first, second, disk := sharedWindows(t, held.option)
	focusWindow(d, second)
	typeIn(d, "A")
	held.hold()
	d.Send(cmdKey('s'))
	d.Send(cmdKey('w'))
	d.Send(flatte.WindowEvent{Window: second.id, Kind: flatte.WindowCloseRequest})
	if sh.windows[second.id] == nil {
		t.Fatal("closed with its save out")
	}
	held.free()
	settleShell(d)
	f := first.s.currentFile()
	if sh.windows[second.id] != nil || f.saveOut() || f.doc.Dirty() || !strings.HasPrefix(diskText(t, disk), "A") {
		t.Fatalf("window open %v, under way %v, dirty %v, disk %q", sh.windows[second.id] != nil, f.saveOut(), f.doc.Dirty(), diskText(t, disk))
	}
}

// Quit, Save All in one window while another writes the same file: the quit
// goes on when that save ends.
func TestQuitSaveAllDuringAnotherWindowsSaveQuits(t *testing.T) {
	t.Parallel()
	var held heldSaves
	d, _, first, second, disk := sharedWindows(t, held.option)
	focusWindow(d, first)
	typeIn(d, "A")
	d.Send(flatte.QuitRequest{}) // the state is not kept: it asks
	if _, ok := d.Dialog(); !ok {
		t.Fatal("not asked")
	}
	held.hold()
	second.s.saveFile(second.s.currentFile().openFile, second.fx)
	d.Answer(flatte.DialogResult{Button: quitSaveAll})
	if d.Quit() {
		t.Fatal("quit with the save out")
	}
	held.free()
	settleShell(d)
	if !d.Quit() || !strings.HasPrefix(diskText(t, disk), "A") {
		t.Fatalf("quit %v, disk %q, notice %q", d.Quit(), diskText(t, disk), first.s.notice)
	}
}

// Quitting right after ⌘S waits for the save.
func TestQuitWaitsForTheSaveAskedFor(t *testing.T) {
	t.Parallel()
	var held heldSaves
	d, root := editing(t, "README.md", held.option)
	typeText(d, "x")
	held.hold()
	d.Send(cmdKey('s'))
	d.Send(flatte.QuitRequest{})
	if d.Quit() || d.State().notice != "Saving README.md before quitting" {
		t.Fatalf("quit %v, notice %q", d.Quit(), d.State().notice)
	}
	held.free()
	d.Settle()
	if got := readFile(t, root, "README.md"); !d.Quit() || !strings.HasPrefix(got, "x") {
		t.Fatalf("quit %v, disk %q", d.Quit(), got)
	}
}

// A save that fails gives the quit up, though the edits would be kept: the
// user asked for the file, not for a draft.
func TestQuitStaysWhenTheSaveItWaitedForFails(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "README.md")
	typeText(d, "x")
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o755) })
	d.Send(cmdKey('s'))
	d.Send(flatte.QuitRequest{})
	d.Settle()
	if d.Quit() || d.State().notice != "Not quitting: README.md could not be saved." {
		t.Fatalf("quit %v, notice %q", d.Quit(), d.State().notice)
	}
}

// heldFormat is formatFixture with the server's answer held until gate
// closes, main.go edited and its save asked for.
func heldFormat(t *testing.T) (*flatest.Driver[State], string, *openFile, chan struct{}) {
	t.Helper()
	fx := formatFixture(t)
	gate := make(chan struct{})
	fx.fake.Formatting = func(context.Context, *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		<-gate
		return nil, nil
	}
	fx.d.State().settings.cfg.Editor.FormatOnSave = true
	dirtyMain(fx.d)
	fx.d.Send(cmdKey('s'))
	if !fx.f.formatting {
		t.Fatal("not formatting")
	}
	return fx.d, fx.root, fx.d.State().currentFile().openFile, gate
}

// A save being formatted counts as one: quitting, closing the tab and
// switching workspace wait for its write.
func TestLeavingWaitsForASaveBeingFormatted(t *testing.T) {
	t.Parallel()
	other := restoreRoot(t, map[string]string{"b.txt": "two\n"})
	for name, c := range map[string]struct {
		leave func(d *flatest.Driver[State])
		left  func(d *flatest.Driver[State], f *openFile) bool
	}{
		"quit": {
			func(d *flatest.Driver[State]) { d.Send(flatte.QuitRequest{}) },
			func(d *flatest.Driver[State], _ *openFile) bool { return d.Quit() },
		},
		"close the tab": {
			func(d *flatest.Driver[State]) { d.Send(cmdKey('w')) },
			func(d *flatest.Driver[State], f *openFile) bool { return d.State().files["main.go"] != f },
		},
		"switch": {
			func(d *flatest.Driver[State]) {
				d.State().requestSwitch(other, nil, d.State().shared().each()[0].fx)
			},
			func(d *flatest.Driver[State], _ *openFile) bool { return d.State().root == other },
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, root, f, gate := heldFormat(t)
			before := onDiskText(t, root, "main.go")
			c.leave(d)
			_, asked := d.Dialog()
			if c.left(d, f) || asked {
				t.Fatalf("left %v or asked %v with the save out", c.left(d, f), asked)
			}
			close(gate)
			waitFor(t, d, "leaving", func(*State) bool { return c.left(d, f) })
			if onDiskText(t, root, "main.go") == before {
				t.Error("the save was not written")
			}
		})
	}
}

// What is typed after ⌘S ⌘W is asked about once the save landed.
func TestClosingATabDuringItsSaveAsksAboutWhatIsTypedSince(t *testing.T) {
	t.Parallel()
	var held heldSaves
	d, root := editing(t, "README.md", held.option)
	typeText(d, "x")
	held.hold()
	d.Send(cmdKey('s'))
	d.Send(cmdKey('w'))
	typeText(d, "y")
	held.free()
	d.Settle()
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "README.md before closing?") {
		t.Fatalf("asked %v %+v", ok, dlg.Alert)
	}
	d.Answer(flatte.DialogResult{Button: closeSave})
	d.Settle()
	if got := readFile(t, root, "README.md"); d.State().files["README.md"] != nil || !strings.HasPrefix(got, "xy") {
		t.Fatalf("still open %v, disk %q", d.State().files["README.md"] != nil, got)
	}
}

// A question about a read-only file is a save asked for: quitting waits for
// the answer, and Cancel gives the quit up.
func TestQuitWaitsForTheReadOnlyQuestion(t *testing.T) {
	t.Parallel()
	for button, name := range []string{"Save", "Cancel"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, _, path := readOnlyFiles(t, "one\n")
			typeText(d, "x")
			d.Send(cmdKey('s'))
			d.Send(cmdKey('s')) // one question
			d.Send(flatte.QuitRequest{})
			if d.Quit() {
				t.Fatal("quit with the question up")
			}
			d.Answer(flatte.DialogResult{Button: button})
			d.Settle()
			if _, ok := d.Dialog(); ok {
				t.Fatal("asked twice")
			}
			if saved := button == 0; d.Quit() != saved || strings.HasPrefix(diskText(t, filepath.Clean(path)), "x") != saved {
				t.Fatalf("quit %v, disk %q", d.Quit(), diskText(t, path))
			}
		})
	}
}

// A save that never ends must not keep Penne open: quitting again offers to
// go without it.
func TestQuittingAgainOffersNotToWait(t *testing.T) {
	t.Parallel()
	var held heldSaves
	d, _ := editing(t, "README.md", held.option)
	s := d.State()
	typeText(d, "x")
	held.hold()
	defer held.free()
	d.Send(cmdKey('s'))
	d.Send(flatte.QuitRequest{})
	if _, ok := d.Dialog(); ok || d.Quit() {
		t.Fatal("the first quit asked, or quit")
	}
	d.Send(flatte.QuitRequest{})
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || dlg.Alert.Title != "Still saving README.md. Quit without waiting?" {
		t.Fatalf("dialog %+v (open %v)", dlg.Alert, ok)
	}
	d.Answer(flatte.DialogResult{Button: 0}) // Wait
	if d.Quit() || s.leaveAfterChange == "" {
		t.Fatalf("Wait: quit %v, waits %q", d.Quit(), s.leaveAfterChange)
	}
	d.Send(flatte.QuitRequest{})
	d.Answer(flatte.DialogResult{Button: 1})
	if dlg, ok := d.Dialog(); ok { // the text is unsaved still, where it cannot be kept
		if dlg.Alert == nil || dlg.Alert.Buttons[1] != "Don't Save" {
			t.Fatalf("dialog %+v", dlg.Alert)
		}
		d.Answer(flatte.DialogResult{Button: quitDiscard})
	}
	if !d.Quit() {
		t.Fatalf("Quit Anyway did not quit: %q", s.notice)
	}
}

// Quitting waits for a commit under way, and stays when it fails.
func TestQuitWaitsForACommit(t *testing.T) {
	t.Parallel()
	for name, ends := range map[string]string{"done": "exit 0", "refused": "echo a hook said no >&2; exit 1"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := commitRepo(t, map[string]string{"a.txt": "one\n"}, map[string]string{"a.txt": "one\ntwo\n"})
			d := launch(t, root)
			d.Resize(160, 60)
			hooks := filepath.Join(root, ".git", "hooks")
			if err := os.MkdirAll(hooks, 0o755); err != nil {
				t.Fatal(err)
			}
			goOn := filepath.Join(t.TempDir(), "go")
			hook := "#!/bin/sh\nn=0\nwhile [ ! -f '" + goOn + "' ] && [ $n -lt 400 ]; do sleep 0.05; n=$((n+1)); done\n" + ends + "\n"
			if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte(hook), 0o755); err != nil {
				t.Fatal(err)
			}
			s := d.State()
			openCommitPane(t, d)
			typeText(d, "Add two")
			clickTarget(t, d, idCommitButton)
			d.Answer(flatte.DialogResult{Button: 0}) // Commit All
			d.Send(flatte.QuitRequest{})
			if d.Quit() || s.notice != "Committing before quitting" {
				t.Fatalf("quit %v, notice %q, busy %q", d.Quit(), s.notice, s.commit.busy)
			}
			if err := os.WriteFile(goOn, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			d.Settle()
			if refused := name == "refused"; d.Quit() == refused || refused && !strings.HasPrefix(s.notice, "Stayed open: ") {
				t.Fatalf("quit %v, notice %q", d.Quit(), s.notice)
			}
		})
	}
}
