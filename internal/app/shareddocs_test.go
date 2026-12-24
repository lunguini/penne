package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp/lsptest"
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

func TestSharedDocHasOneLanguageServer(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	root := restoreRoot(t, map[string]string{
		"go.mod":       "module example.com/fixture\n\ngo 1.26.0\n",
		"sub/main.go":  "package main\nconst Greeting = \"hello\"\n\nfunc greet(name string) string {\n\treturn Greeting + \", \" + name\n}\n",
		"sub/other.go": "package main\n",
	})
	d, sh := launchShell(t, root, stateOff(), withLanguageServer(fake))
	openFolderIn(t, d, filepath.Join(root, "sub"))
	first, second := sh.windows[""], sh.windows[sh.order[1]]
	openIn(t, d, first, "sub/main.go")
	openIn(t, d, second, "main.go")
	d.Send(flatte.ModifiersEvent{Window: second.id}) // an event there: its tabs' documents go to the server
	a, b := first.s.currentFile(), second.s.currentFile()
	waitForShell(t, d, "diagnostics in both windows", func(*Shell) bool {
		return len(a.diagnostics.items) == 1 && len(b.diagnostics.items) == 1
	})
	if n := fake.Starts(); n != 1 {
		t.Fatalf("%d servers for one document in two windows", n)
	}
	if n := len(fake.Messages("textDocument/didOpen")); n != 1 {
		t.Fatalf("the document was opened %d times", n)
	}
	if first.s.servers.docs["sub/main.go"].key != second.s.servers.docs["main.go"].key {
		t.Fatalf("the windows have the document on two services: %+v, %+v", first.s.servers.docs, second.s.servers.docs)
	}

	// The window that opened it closes: the server stays for the other,
	// which edits on.
	d.Send(flatte.WindowEvent{Window: first.id, Kind: flatte.WindowCloseRequest})
	d.Settle()
	if sh.windows[first.id] != nil {
		t.Fatal("the first window did not close")
	}
	if n := len(fake.Messages("textDocument/didClose")); n != 0 {
		t.Fatalf("closing one window closed the document on the server (%d)", n)
	}
	focusWindow(d, second)
	b.doc.SetCursor(at(4, 1), false)
	typeIn(d, "x")
	change := fake.WaitFor(t, "textDocument/didChange", 1)
	if !strings.Contains(string(change.Params), `"version":2`) {
		t.Fatalf("didChange = %s", change.Params)
	}
	if n := fake.Starts(); n != 1 {
		t.Fatalf("%d servers after the first window closed", n)
	}
}

func TestSharedSettingsReachEveryWindowAtOnce(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	writeSettings(t, path, `{"editor": {"tabWidth": 8}}`)
	d, sh := launchShell(t, copyFixture(t), stateOff(), settingsAt(path))
	openFolderIn(t, d, copyFixture(t))
	first, second := sh.windows[""], sh.windows[sh.order[1]]
	if first.s.settings.cfg.Editor.TabWidth != 8 || second.s.settings.cfg.Editor.TabWidth != 8 || !second.s.settings.exts.loaded {
		t.Fatalf("tab width %d and %d", first.s.settings.cfg.Editor.TabWidth, second.s.settings.cfg.Editor.TabWidth)
	}
	if first.s.watchesSettings() || !second.s.watchesSettings() { // the one in front
		t.Fatal("the settings file is watched by both windows, or neither")
	}

	// Changed on disk: one look, both windows.
	writeSettings(t, path, `{"editor": {"tabWidth": 3}}`)
	d.Advance(checkEvery)
	d.Settle()
	if first.s.settings.cfg.Editor.TabWidth != 3 || second.s.settings.cfg.Editor.TabWidth != 3 {
		t.Fatalf("after the file changed: %d and %d", first.s.settings.cfg.Editor.TabWidth, second.s.settings.cfg.Editor.TabWidth)
	}

	// Changed in one window: the other takes it as the write lands, not on
	// the next look.
	second.s.settings.cfg.Appearance.Translucency = config.TranslucencyMedium
	second.s.saveSettings(second.fx)
	d.Settle()
	if first.s.settings.cfg.Appearance.Translucency != config.TranslucencyMedium || first.s.settings.cfg.Editor.TabWidth != 3 {
		t.Fatalf("the first window has %+v", first.s.settings.cfg.Appearance)
	}
}

// Replace in Files in one window changes a file another has unsaved edits
// in through that window's document, and says it is not saved.
func TestReplaceInFilesReachesAnotherWindowsEdits(t *testing.T) {
	t.Parallel()
	d, _, first, second, disk := sharedWindows(t)
	focusWindow(d, first)
	first.s.closeTab("sub/x.txt", first.fx)
	focusWindow(d, second)
	typeIn(d, "Z")
	focusWindow(d, first)
	sr := &first.s.search
	sr.query.InsertText("two")
	sr.repl.InsertText("three")
	sr.replacing = true
	first.s.searchNow(sr, first.fx)
	d.Settle()
	picks, n := sr.replacePicks(0, len(sr.rows))
	if n != 1 {
		t.Fatalf("%d hits", n)
	}
	first.s.replacePicked(sr, picks, first.fx)
	d.Settle()
	if got := second.s.currentFile().doc.Text().String(); got != "Zone\nthree" || readFile(t, "", disk) != "one\ntwo\n" {
		t.Fatalf("the other window has %q, the disk %q", got, readFile(t, "", disk))
	}
	if !strings.HasSuffix(first.s.notice, "x.txt has unsaved edits and was not saved") {
		t.Fatalf("notice %q", first.s.notice)
	}
}
