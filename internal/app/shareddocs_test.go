package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// sharedWindows is a shell with two workspace windows that both have one
// file open: the first at root (as sub/x.txt), the second at its folder sub
// (as x.txt).
func sharedWindows(t *testing.T, options ...testOption) (d *flatest.Driver[Shell], sh *Shell, first, second *shellWindow, disk string) {
	t.Helper()
	root := restoreRoot(t, map[string]string{"sub/x.txt": "one\ntwo\n", "y.txt": "y\n"})
	d, sh = launchShell(t, root, append([]testOption{stateOff()}, options...)...)
	openFolderIn(t, d, filepath.Join(root, "sub"))
	first, second = sh.windows[""], sh.windows[sh.order[1]]
	openIn(t, d, first, "sub/x.txt")
	openIn(t, d, second, "x.txt")
	return d, sh, first, second, filepath.Join(root, "sub", "x.txt")
}

// focusWindow makes w the key window.
func focusWindow(d *flatest.Driver[Shell], w *shellWindow) {
	d.Send(flatte.WindowEvent{Window: w.id, Kind: flatte.WindowFocused})
	d.Settle()
}

func typeIn(d *flatest.Driver[Shell], text string) {
	for _, r := range text {
		d.Send(char(r))
	}
	d.Settle()
}

func TestSharedDocIsOneDocumentInTwoWindows(t *testing.T) {
	t.Parallel()
	d, sh, first, second, disk := sharedWindows(t)
	a, b := first.s.currentFile(), second.s.currentFile()
	if a.fileDoc != b.fileDoc {
		t.Fatal("the file open in two windows is two documents")
	}

	// Typed in one, it shows in the other.
	focusWindow(d, second)
	d.Send(key(flatte.KeyDown))
	focusWindow(d, first)
	typeIn(d, "AB")
	if got := b.doc.Line(0); got != "ABone" {
		t.Fatalf("the second window has %q", got)
	}
	if frame, ok := d.WindowFrame(second.id); !ok || !strings.Contains(frameText(frame), "ABone") {
		t.Fatalf("the second window does not draw the edit:\n%s", frameText(frame))
	}
	if ws := shellWindows(sh); !ws[0].Edited || !ws[1].Edited {
		t.Fatalf("edited dots %v %v: both windows have the unsaved file", ws[0].Edited, ws[1].Edited)
	}
	// Each window keeps its own caret.
	if c := b.openFile.doc.View(second.s.activePane().viewID).Cursor(); c.Line != 1 || c.Col != 0 {
		t.Fatalf("the second window's caret moved with the first's: %+v", c)
	}

	// Undone from the other window.
	focusWindow(d, second)
	d.Send(cmdKey('z'))
	d.Settle()
	if got := a.doc.Line(0); got != "one" {
		t.Fatalf("undo in the second window left %q in the first", got)
	}

	// Saved once, clean in both.
	typeIn(d, "C")
	focusWindow(d, first)
	d.Send(cmdKey('s'))
	d.Settle()
	waitForShell(t, d, "the save", func(*Shell) bool { return !a.saving })
	if b, err := os.ReadFile(disk); err != nil || string(b) != "one\nCtwo\n" {
		t.Fatalf("on disk %q %v", b, err)
	}
	if a.doc.Dirty() || b.doc.Dirty() || first.s.unsavedHere() != nil || second.s.unsavedHere() != nil {
		t.Fatal("saved in one window, unsaved in the other")
	}
}

func TestSharedDocOutlivesATabClosedInOneWindow(t *testing.T) {
	t.Parallel()
	d, _, first, second, _ := sharedWindows(t)
	focusWindow(d, first)
	typeIn(d, "A")
	first.s.requestCloseTab(0, first.fx)
	d.Settle()
	if dlg, ok := d.Dialog(); ok {
		t.Fatalf("closing a tab another window has open asked: %+v", dlg)
	}
	if len(first.s.activeTabs()) != 0 || first.s.files["sub/x.txt"] != nil {
		t.Fatal("the tab did not close")
	}
	b := second.s.currentFile()
	if !b.ready() || b.doc.Line(0) != "Aone" || !b.doc.Dirty() {
		t.Fatalf("the other window lost the edit: %q", b.doc.Line(0))
	}
	focusWindow(d, second)
	typeIn(d, "B")
	if got := b.doc.Line(0); got != "ABone" {
		t.Fatalf("the other window cannot edit on: %q", got)
	}
	if b.openFile.doc.HasView(first.s.viewBase + 1) {
		t.Fatal("the closed tab's view stays on the document")
	}
}

func TestSharedDocQuitAsksOnce(t *testing.T) {
	t.Parallel()
	d, _, first, _, _ := sharedWindows(t)
	focusWindow(d, first)
	typeIn(d, "A")
	d.Send(flatte.QuitRequest{})
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "x.txt") {
		t.Fatalf("quit did not ask about the unsaved file: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: quitDiscard})
	if dlg, ok := d.Dialog(); ok {
		t.Fatalf("quit asked again about the same file in the other window: %+v", dlg)
	}
	if !d.Quit() {
		t.Fatal("Don't Save did not quit")
	}
}

func TestSharedDocClosingAWindowKeepsItInTheOther(t *testing.T) {
	t.Parallel()
	d, sh, first, second, _ := sharedWindows(t)
	focusWindow(d, second)
	typeIn(d, "A")
	d.Send(flatte.WindowEvent{Window: second.id, Kind: flatte.WindowCloseRequest})
	d.Settle()
	if dlg, ok := d.Dialog(); ok {
		t.Fatalf("closing a window asked about a file another window has open: %+v", dlg)
	}
	if sh.windows[second.id] != nil {
		t.Fatal("the window did not close")
	}
	a := first.s.currentFile()
	if a.doc.Line(0) != "Aone" || !a.doc.Dirty() {
		t.Fatalf("the edit went with the window: %q", a.doc.Line(0))
	}
	if a.openFile.doc.HasView(second.s.viewBase + 1) {
		t.Fatal("the closed window's view stays on the document")
	}
	focusWindow(d, first)
	typeIn(d, "B")
	if got := a.doc.Line(0); got != "ABone" { // its caret moved past the A typed before it
		t.Fatalf("edit after the other window closed: %q", got)
	}
}

func TestSharedDocsAreAWindowsOwnAlone(t *testing.T) {
	t.Parallel()
	d, _, first, second, _ := sharedWindows(t)
	openIn(t, d, first, "y.txt")
	if second.s.files["y.txt"] != nil || second.s.holds(first.s.currentFile().fileDoc) {
		t.Fatal("a file one window opened is in the other")
	}
	if first.s.viewBase == second.s.viewBase {
		t.Fatalf("both windows' views start at %d", first.s.viewBase)
	}
}
