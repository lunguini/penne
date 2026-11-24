package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// press clicks the control whose ID is target, through the frame.
func press(t *testing.T, d *flatest.Driver[State], target string) {
	t.Helper()
	d.Frame()
	label := map[string]string{idDiskUse: "Show Disk Version", idDiskKeep: "This Version", idDiskCompare: "Compare"}[target]
	if d.State().diskFile() != nil && d.State().diskFile().disk.ver.Gone {
		label = map[string]string{idDiskUse: "Close Tab", idDiskKeep: "This Version"}[target]
	}
	for y, l := range strings.Split(frameText(d.Frame()), "\n") {
		if i := strings.Index(l, label); i >= 0 {
			d.Send(flatte.MouseEvent{X: len([]rune(l[:i])) + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
			d.Settle()
			return
		}
	}
	t.Fatalf("no %q on screen:\n%s", label, frameText(d.Frame()))
}

func onDiskTest(t *testing.T) (d *flatest.Driver[State], s *State, write func(string), read func() string) {
	t.Helper()
	withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "one\ntwo\n", "b.txt": "b\n"})
	d = launch(t, root)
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
	d, s, write, _ := onDiskTest(t)
	tick(d)
	if s.file.disk != nil {
		t.Fatal("asked about an unchanged file")
	}
	write("one\nTWO, and more\n")
	tick(d)
	if s.file.disk == nil || s.file.doc.Line(1) != "two" || !strings.Contains(frameText(d.Frame()), "Changed on disk") {
		t.Fatalf("not asked: %+v\n%s", s.file.disk, frameText(d.Frame()))
	}
	press(t, d, idDiskUse)
	if s.file.disk != nil || s.file.doc.Line(1) != "TWO, and more" || s.file.doc.Dirty() {
		t.Fatalf("disk version: %q dirty %v", s.file.doc.Line(1), s.file.doc.Dirty())
	}
	d.Send(cmdKey('z')) // the earlier version is an undo away
	if s.file.doc.Line(1) != "two" || !s.file.doc.Dirty() {
		t.Fatalf("undo: %q dirty %v", s.file.doc.Line(1), s.file.doc.Dirty())
	}
	tick(d)
	if s.file.disk != nil {
		t.Error("asked again about the version already seen")
	}

	// Changed, and changed back: nothing to ask.
	write("x\n")
	tick(d)
	write("one\nTWO, and more\n")
	tick(d)
	if s.file.disk != nil {
		t.Error("asked about a change that was undone")
	}
}

func TestKeepThisVersion(t *testing.T) {
	d, s, write, read := onDiskTest(t)
	write("theirs\n")
	tick(d)
	press(t, d, idDiskKeep)
	tick(d)
	if s.file.disk != nil || s.file.doc.Line(0) != "one" || !s.file.doc.Dirty() || read() != "theirs\n" {
		t.Fatalf("kept: asked %v, %q, dirty %v, disk %q", s.file.disk != nil, s.file.doc.Line(0), s.file.doc.Dirty(), read())
	}
	write("theirs again\n") // another change asks again
	tick(d)
	if s.file.disk == nil {
		t.Fatal("not asked about a newer version")
	}
	press(t, d, idDiskKeep)
	d.Send(cmdKey('s'))
	d.Settle()
	if read() != "one\ntwo\n" || s.file.doc.Dirty() || s.file.disk != nil {
		t.Fatalf("saved %q, dirty %v", read(), s.file.doc.Dirty())
	}
	tick(d)
	if s.file.disk != nil {
		t.Error("asked about Penne's own save")
	}
}

// A save never writes over a version not seen, even between checks.
func TestSaveAsksFirst(t *testing.T) {
	d, s, write, read := onDiskTest(t)
	s.file.doc.Insert("mine ")
	write("theirs\n")
	d.Send(cmdKey('s'))
	d.Settle()
	if read() != "theirs\n" || !s.file.doc.Dirty() || s.file.disk == nil || !strings.Contains(frameText(d.Frame()), "Not saved: changed on disk") {
		t.Fatalf("disk %q dirty %v\n%s", read(), s.file.doc.Dirty(), frameText(d.Frame()))
	}
	press(t, d, idDiskCompare)
	dv := s.shownDiff()
	if dv == nil || dv.rev != diskRev || len(dv.base.Lines) != 1 || dv.base.Lines[0] != "theirs" || dv.work[0] != "mine one" {
		t.Fatalf("compare: %+v", dv)
	}
	press(t, d, idDiskKeep) // chosen from the comparison
	if s.file.path != "a.txt" || read() != "mine one\ntwo\n" || s.file.doc.Dirty() || s.file.disk != nil {
		t.Fatalf("shows %q, disk %q, dirty %v", s.file.path, read(), s.file.doc.Dirty())
	}
	if s.tabIndex(diffTab(diffKey("a.txt", diskRev))) >= 0 {
		t.Error("the comparison stayed open")
	}
}

func TestDeletedOnDisk(t *testing.T) {
	d, s, _, read := onDiskTest(t)
	os.Remove(filepath.Join(s.root, "a.txt"))
	tick(d)
	if s.file.disk == nil || !strings.Contains(frameText(d.Frame()), "Deleted on disk") {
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
	d, s, write, read := onDiskTest(t)
	s.file.doc.Insert("mine ")
	d.Send(flatte.QuitRequest{})
	write("theirs\n")
	d = launch(t, s.root)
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
