package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
)

// readOnlyFiles is a workspace with two 0444 files, a.txt open.
func readOnlyFiles(t *testing.T, text string) (*flatest.Driver[State], *State, string) {
	t.Helper()
	root := restoreRoot(t, map[string]string{"a.txt": text, "b.txt": text})
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.Chmod(filepath.Join(root, name), 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(filepath.Join(root, name), 0o644) })
	}
	d := launch(t, root)
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	return d, d.State(), filepath.Join(root, "a.txt")
}

func diskText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func diskMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// A read-only file asks before its first save: Cancel leaves the disk
// alone and the status bar says it; Save writes it and keeps its mode, and
// from then on its saves go ahead.
func TestSaveReadOnlyFileAsksOnce(t *testing.T) {
	t.Parallel()
	d, s, path := readOnlyFiles(t, "one\n")
	typeText(d, "x")
	d.Send(cmdKey('s'))
	d.Settle()
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || dlg.Alert.Title != "a.txt is read-only. Save anyway?" || strings.Join(dlg.Alert.Buttons, ",") != "Save,Cancel" {
		t.Fatalf("question = %+v (open %v)", dlg.Alert, ok)
	}
	if got := diskText(t, path); got != "one\n" || !s.currentFile().doc.Dirty() || s.currentFile().saving {
		t.Fatalf("before the answer: disk %q", got)
	}
	if !strings.Contains(frameText(d.Frame()), "Read-only") {
		t.Fatalf("nothing says it is read-only:\n%s", frameText(d.Frame()))
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel
	d.Settle()
	if got := diskText(t, path); got != "one\n" || !s.currentFile().doc.Dirty() {
		t.Fatalf("Cancel wrote %q", got)
	}
	// Asked again when saved by hand; Save writes it, the mode stays.
	d.Send(cmdKey('s'))
	d.Settle()
	if _, ok := d.Dialog(); !ok {
		t.Fatal("not asked again")
	}
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "the save", func(s *State) bool { f := s.currentFile(); return !f.saving && f.saveErr == nil })
	if got := diskText(t, path); got != "xone\n" || s.currentFile().doc.Dirty() {
		t.Fatalf("saved %q", got)
	}
	if diskMode(t, path) != 0o444 || !strings.Contains(frameText(d.Frame()), "Read-only") {
		t.Fatalf("mode %v: it no longer says so", diskMode(t, path))
	}
	typeText(d, "y")
	d.Send(cmdKey('s'))
	d.Settle()
	if _, ok := d.Dialog(); ok {
		t.Fatal("asked again after Save")
	}
	if got := diskText(t, path); got != "xyone\n" {
		t.Fatalf("saved %q", got)
	}
}

// Save All asks for each read-only file it would write, and a cancelled
// one stays as it is.
func TestSaveAllAsksForEachReadOnlyFile(t *testing.T) {
	t.Parallel()
	d, s, a := readOnlyFiles(t, "one\n")
	root := filepath.Dir(a)
	clickText(t, d, "b.txt", 0, 20, flatte.MouseLeft, 1) // previews it in the editor
	typeText(d, "b")
	clickText(t, d, "a.txt", 0, 40, flatte.MouseLeft, 1) // its tab
	typeText(d, "a")
	d.Send(cmdKey('s', flatte.ModAlt)) // Save All
	d.Settle()
	var titles []string
	for _, button := range []int{1, 0} { // a.txt: Cancel, then b.txt: Save
		dlg, ok := d.Dialog()
		if !ok || dlg.Alert == nil {
			t.Fatalf("question %d: %+v", len(titles), dlg)
		}
		titles = append(titles, dlg.Alert.Title)
		d.Answer(flatte.DialogResult{Button: button})
		d.Settle()
	}
	if strings.Join(titles, "|") != "a.txt is read-only. Save anyway?|b.txt is read-only. Save anyway?" {
		t.Fatalf("asked %q", titles)
	}
	waitFor(t, d, "the saves", func(s *State) bool { return s.saveWait() == "" && s.files["b.txt"].saveErr == nil })
	if got := diskText(t, filepath.Join(root, "a.txt")); got != "one\n" || !s.files["a.txt"].doc.Dirty() || s.files["a.txt"].saveErr == nil {
		t.Fatalf("a.txt: disk %q", got)
	}
	if got := diskText(t, filepath.Join(root, "b.txt")); got != "bone\n" || s.files["b.txt"].doc.Dirty() {
		t.Fatalf("b.txt: disk %q", got)
	}
}

// An auto-save of a read-only file asks once too; after Cancel it stays
// quiet and the file keeps its changes.
func TestAutoSaveOfReadOnlyFileAsksOnce(t *testing.T) {
	t.Parallel()
	d, s, path := readOnlyFiles(t, "one\n")
	s.settings.cfg.Editor.AutoSave = config.AutoSaveDelay
	typeText(d, "x")
	d.Advance(autoSaveDelay + time.Millisecond)
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil {
		t.Fatalf("auto-save wrote without asking: %+v (disk %q)", dlg, diskText(t, path))
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel
	d.Settle()
	typeText(d, "y")
	d.Advance(autoSaveDelay + time.Millisecond)
	if _, ok := d.Dialog(); ok {
		t.Fatal("the auto-save asked again")
	}
	if got := diskText(t, path); got != "one\n" || !s.currentFile().doc.Dirty() {
		t.Fatalf("disk %q", got)
	}
}

// So does an auto-save as Penne or the file is left.
func TestFocusAutoSaveOfARefusedReadOnlyFileStaysQuiet(t *testing.T) {
	t.Parallel()
	d, s, path := readOnlyFiles(t, "one\n")
	s.settings.cfg.Editor.AutoSave = config.AutoSaveFocus
	typeText(d, "x")
	asked := 0
	for range 4 {
		d.Send(flatte.FocusEvent{Focused: false})
		d.Settle()
		if _, ok := d.Dialog(); ok {
			asked++
			d.Answer(flatte.DialogResult{Button: 1})
		}
		d.Send(flatte.FocusEvent{Focused: true})
		d.Settle()
	}
	if asked != 1 || diskText(t, path) != "one\n" {
		t.Errorf("asked %d times, disk %q", asked, diskText(t, path))
	}
	d.Send(cmdKey('s')) // by hand it asks again
	if _, ok := d.Dialog(); !ok {
		t.Error("saving by hand did not ask")
	}
}

// Reject, Local History's Revert and the merge view's Resolve ask before
// they write a read-only file no tab has, once: Cancel leaves it, going on
// writes it and keeps its mode.
func TestEditsOfAReadOnlyFileAsk(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		start func(t *testing.T) (d *flatest.Driver[State], root string, press func())
		want  string // in the file, once done
	}{
		"Reject": {func(t *testing.T) (*flatest.Driver[State], string, func()) {
			d, root, _ := reviewing(t)
			return d, root, func() {
				clickText(t, d, "TWO", 0, 0, flatte.MouseLeft, 1)
				clickText(t, d, "Reject", 0, 0, flatte.MouseLeft, 1)
			}
		}, strings.Replace(reviewBefore, "eight", "EIGHT", 1)},
		"Revert": {func(t *testing.T) (*flatest.Driver[State], string, func()) {
			d, s, write, _ := onDiskTest(t)
			write("one\nTWO\n")
			tick(d)
			press(t, d, idDiskUse)
			d.Send(cmdKey('w'))
			d.Settle()
			return d, s.rootAbs(), func() {
				pickSub(t, d, treeRowPrefix+"a.txt", "Local History", "Show History")
				waitFor(t, d, "the local history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
				clickText(t, d, keptOpened, 0, 160, flatte.MouseLeft, 1)
				waitFor(t, d, "the version's diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.local() && dv.computed })
				clickTarget(t, d, idStageFile)
			}
		}, "one\ntwo\n"},
		"Resolve": {func(t *testing.T) (*flatest.Driver[State], string, func()) {
			root := conflictRepo(t, "merge")
			d := launch(t, root)
			d.Resize(170, 50)
			mv := openConflict(t, d)
			for _, i := range mv.conflicts() {
				mv.choices[i] = choiceOurs
			}
			return d, root, func() { d.State().markResolved(mv, d.State().shared().each()[0].fx); d.Settle() }
		}, "head\none ours\nm1\nm2\nm3\nm4\ntwo ours\ntail\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, root, press := c.start(t)
			path := filepath.Join(root, "a.txt")
			before := diskText(t, path)
			readOnlyShop(t, root, "a.txt")
			for _, button := range []int{1, 0} {
				press()
				q := answerUndo(t, d, button)
				if q.Title != "a.txt is read-only. Change it anyway?" || q.Message != "" || strings.Join(q.Buttons, "|") != "Go On|Cancel" {
					t.Fatalf("asked %+v", q)
				}
				if button == 1 && (diskText(t, path) != before || d.State().notice != name+" was not done: cancelled") {
					t.Fatalf("Cancel: %q, notice %q", diskText(t, path), d.State().notice)
				}
			}
			waitFor(t, d, "the file written", func(*State) bool { return diskText(t, path) == c.want })
			d.Settle()
			if mode := diskMode(t, path); mode != 0o444 {
				t.Errorf("mode %v", mode)
			}
			if dlg, ok := d.Dialog(); ok {
				t.Errorf("asked again: %+v", dlg.Alert)
			}
		})
	}
}

// A read-only file a command waits for is written, in place, once the user
// goes on, by a change and by a save.
func TestAWaitedReadOnlyFileIsWritten(t *testing.T) {
	t.Parallel()
	d, s, path := readOnlyFiles(t, "one\n")
	was, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	s.command.waits = map[string][]*commandWait{"a.txt": {{}}}
	w, f := s.shared().each()[0], s.files["a.txt"]
	var failed error
	s.runSteps("Rename", []changeStep{rewriteStep(w, f, "two")}, w.fx, func(_ *State, err error) { failed = err })
	d.Settle()
	answerUndo(t, d, 0)
	if got := diskText(t, path); failed != nil || got != "two\n" || f.doc.Dirty() {
		t.Fatalf("%v; %q, dirty %v", failed, got, f.doc.Dirty())
	}
	typeText(d, "x")
	d.Send(cmdKey('s'))
	d.Settle()
	now, err := os.Stat(path)
	if err != nil || diskText(t, path) != "xtwo\n" || f.saveErr != nil {
		t.Fatalf("%q, %v, %v", diskText(t, path), err, f.saveErr)
	}
	if !os.SameFile(was, now) || now.Mode().Perm() != 0o444 {
		t.Fatalf("another file, or mode %v", now.Mode())
	}
}
