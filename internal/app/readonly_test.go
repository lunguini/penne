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
	waitFor(t, d, "the saves", func(s *State) bool { return !s.savingFiles() && s.files["b.txt"].saveErr == nil })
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
