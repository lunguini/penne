package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

func onDiskTest(t *testing.T, options ...testOption) (d *flatest.Driver[State], s *State, write func(string), read func() string) {
	t.Helper()
	root := restoreRoot(t, map[string]string{"a.txt": "one\ntwo\n", "b.txt": "b\n"})
	d = launch(t, root, options...)
	d.Resize(160, 40)
	openAll(t, d, "a.txt")
	p := filepath.Join(root, "a.txt")
	write = func(text string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read = func() string { b, _ := os.ReadFile(p); return string(b) }
	return d, d.State(), write, read
}

func tick(d *flatest.Driver[State]) { d.Advance(checkEvery); d.Settle() }

func TestChangedOnDiskAsks(t *testing.T) {
	t.Parallel()
	d, s, write, _ := onDiskTest(t)
	tick(d)
	if s.currentFile().disk != nil {
		t.Fatal("asked about an unchanged file")
	}
	write("one\nTWO, and more\n")
	tick(d)
	if s.currentFile().disk == nil || s.currentFile().doc.Line(1) != "two" || !strings.Contains(frameText(d.Frame()), "Older than the file on disk") {
		t.Fatalf("not asked: %+v\n%s", s.currentFile().disk, frameText(d.Frame()))
	}
	press(t, d, idDiskUse)
	if s.currentFile().disk != nil || s.currentFile().doc.Line(1) != "TWO, and more" || s.currentFile().doc.Dirty() {
		t.Fatalf("disk version: %q dirty %v", s.currentFile().doc.Line(1), s.currentFile().doc.Dirty())
	}
	d.Send(cmdKey('z')) // the earlier version is an undo away
	if s.currentFile().doc.Line(1) != "two" || !s.currentFile().doc.Dirty() {
		t.Fatalf("undo: %q dirty %v", s.currentFile().doc.Line(1), s.currentFile().doc.Dirty())
	}
	tick(d)
	if s.currentFile().disk != nil {
		t.Error("asked again about the version already seen")
	}

	// Changed, and changed back: nothing to ask.
	write("x\n")
	tick(d)
	write("one\nTWO, and more\n")
	tick(d)
	if s.currentFile().disk != nil {
		t.Error("asked about a change that was undone")
	}
}

func TestKeepThisVersion(t *testing.T) {
	t.Parallel()
	d, s, write, read := onDiskTest(t)
	write("theirs\n")
	tick(d)
	press(t, d, idDiskKeep)
	tick(d)
	if s.currentFile().disk != nil || s.currentFile().doc.Line(0) != "one" || !s.currentFile().doc.Dirty() || read() != "theirs\n" {
		t.Fatalf("kept: asked %v, %q, dirty %v, disk %q", s.currentFile().disk != nil, s.currentFile().doc.Line(0), s.currentFile().doc.Dirty(), read())
	}
	write("theirs again\n") // another change asks again
	tick(d)
	if s.currentFile().disk == nil {
		t.Fatal("not asked about a newer version")
	}
	press(t, d, idDiskKeep)
	d.Send(cmdKey('s'))
	d.Settle()
	if read() != "one\ntwo\n" || s.currentFile().doc.Dirty() || s.currentFile().disk != nil {
		t.Fatalf("saved %q, dirty %v", read(), s.currentFile().doc.Dirty())
	}
	tick(d)
	if s.currentFile().disk != nil {
		t.Error("asked about Penne's own save")
	}
}

// A save never writes over a version not seen, even between checks.
func TestSaveAsksFirst(t *testing.T) {
	t.Parallel()
	d, s, write, read := onDiskTest(t)
	s.currentFile().doc.Insert("mine ")
	write("theirs\n")
	d.Send(cmdKey('s'))
	d.Settle()
	if read() != "theirs\n" || !s.currentFile().doc.Dirty() || s.currentFile().disk == nil || !strings.Contains(frameText(d.Frame()), "Not saved: changed on disk") {
		t.Fatalf("disk %q dirty %v\n%s", read(), s.currentFile().doc.Dirty(), frameText(d.Frame()))
	}
	press(t, d, idDiskCompare)
	dv := s.shownDiff()
	if dv == nil || dv.rev != diskRev || len(dv.base.Lines) != 1 || dv.base.Lines[0] != "theirs" || dv.work[0] != "mine one" {
		t.Fatalf("compare: %+v", dv)
	}
	press(t, d, idDiskKeep) // chosen from the comparison
	if s.currentFile().path != "a.txt" || read() != "mine one\ntwo\n" || s.currentFile().doc.Dirty() || s.currentFile().disk != nil {
		t.Fatalf("shows %q, disk %q, dirty %v", s.currentFile().path, read(), s.currentFile().doc.Dirty())
	}
	if s.tabIndex(diffTab(diffKey("a.txt", diskRev))) >= 0 {
		t.Error("the comparison stayed open")
	}
}

func TestDeletedOnDisk(t *testing.T) {
	t.Parallel()
	d, s, _, read := onDiskTest(t)
	os.Remove(filepath.Join(s.root, "a.txt"))
	tick(d)
	if s.currentFile().disk == nil || !strings.Contains(frameText(d.Frame()), "Deleted on disk") {
		t.Fatalf("not asked:\n%s", frameText(d.Frame()))
	}
	press(t, d, idDiskKeep)
	d.Send(cmdKey('s'))
	d.Settle()
	if read() != "one\ntwo\n" {
		t.Fatalf("kept and saved: %q", read())
	}
	os.Remove(filepath.Join(s.root, "a.txt"))
	tick(d)
	press(t, d, idDiskUse)
	if s.tabIndex("a.txt") >= 0 {
		t.Error("still open")
	}
}

// Unsaved edits that come back over a file changed meanwhile ask too.
func TestRestoredEditsOverAChangedFileAsk(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	d, s, write, read := onDiskTest(t, stateAt(dir))
	s.currentFile().doc.Insert("mine ")
	d.Send(flatte.QuitRequest{})
	write("theirs\n")
	d = launch(t, s.root, stateAt(dir))
	s = d.State()
	tick(d)
	f := s.files["a.txt"]
	if f == nil || f.disk == nil || f.doc.Line(0) != "mine one" {
		t.Fatalf("restored: %+v", f)
	}
	d.Send(cmdKey('s'))
	d.Settle()
	if read() != "theirs\n" {
		t.Fatalf("overwrote: %q", read())
	}
}
