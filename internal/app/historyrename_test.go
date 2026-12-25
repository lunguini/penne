package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
)

const (
	nameBefore = "old é.txt"
	nameNow    = "sub dir/new é.txt"
)

// renamedRepo is a file changed, renamed into another folder with an edit,
// and changed again; its line 20 was "line 20", "two", "three", "four", and
// "mine" on disk. Another file took its old name since.
func renamedRepo(t *testing.T) string {
	t.Helper()
	at := func(text string) string { return numbered(40, map[int]string{20: text}) }
	root := commitRepo(t, map[string]string{nameBefore: numbered(40, nil), "a.txt": "a\n"}, nil)
	writeTestFile(t, root, nameBefore, at("two"))
	gitIn(t, root, "commit", "-qam", "say two")
	if err := os.Mkdir(filepath.Join(root, "sub dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "mv", nameBefore, nameNow)
	writeTestFile(t, root, nameNow, at("three"))
	gitIn(t, root, "commit", "-qam", "say three, renamed")
	writeTestFile(t, root, nameNow, at("four"))
	writeTestFile(t, root, nameBefore, "somebody else\n")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "say four")
	writeTestFile(t, root, nameNow, at("mine"))
	return root
}

// line20 fails unless the diff shown has these 20th lines, and header.
func line20(t *testing.T, d *flatest.Driver[State], left, right, header string) {
	t.Helper()
	diffCompared(t, d)
	dv := d.State().shownDiff()
	if dv.err != nil || len(dv.base.Lines) < 20 || len(dv.work) < 20 || dv.base.Lines[19] != left || dv.work[19] != right {
		t.Fatalf("want %q and %q: error %v, %d and %d lines\n%s", left, right, dv.err, len(dv.base.Lines), len(dv.work), frameText(d.Frame()))
	}
	if text := frameText(d.Frame()); !strings.Contains(text, header) {
		t.Fatalf("no %q in\n%s", header, text)
	}
}

func TestHistoryAcrossARename(t *testing.T) {
	t.Parallel()
	for _, lines := range []bool{false, true} {
		root := renamedRepo(t)
		d := openWorkspace(t, root, 170)
		s := d.State()
		openAll(t, d, nameNow)
		show := func() {
			t.Helper()
			if lines {
				openAll(t, d, nameNow)
				s.currentFile().doc.SetCursor(buffer.Pos{Line: 19}, false)
				d.Send(flatte.MenuEvent{ID: mSelectionHistory})
				waitFor(t, d, "the history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
				return
			}
			openAll(t, d, nameNow)
			showHistoryOf(t, d)
		}
		show()
		if hl := s.shownHistory(); len(hl.commits) != 4 {
			t.Fatalf("lines %v: %d commits", lines, len(hl.commits))
		}
		rows := []struct{ left, right, header string }{
			{"three", "four", "Changes in "},
			{"two", "three", nameBefore + " → " + nameNow},
			{"line 20", "two", "Changes in "},
		}
		for i, r := range rows {
			show()
			d.Send(key(flatte.KeyHome))
			for range i {
				d.Send(key(flatte.KeyDown))
			}
			d.Send(key(flatte.KeyEnter))
			line20(t, d, r.left, r.right, r.header)
		}
		show()
		pick(t, d, historyRowPrefix+"2", "Compare with Working Copy")
		line20(t, d, "two", "mine", nameBefore+" → "+nameNow)
		show()
		d.Send(key(flatte.KeyHome))
		d.Send(key(flatte.KeyDown))
		for range 2 {
			d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModShift})
		}
		s.shownHistory().list.Handle("history.row", flatte.MouseEvent{Target: historyRowPrefix + "2", Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: flatte.ModSuper})
		d.Send(key(flatte.KeyEnter)) // the rename and the first commit
		line20(t, d, "line 20", "three", nameBefore+" → "+nameNow)
	}
}

func TestCompareWithACommitBeforeTheRename(t *testing.T) {
	t.Parallel()
	d := openWorkspace(t, renamedRepo(t), 170)
	s := d.State()
	openAll(t, d, nameNow)
	d.Send(flatte.MenuEvent{ID: mCompareWith})
	waitFor(t, d, "the commits", func(s *State) bool {
		return slices.ContainsFunc(s.quick.entries, func(e quickEntry) bool { return e.group == "Commits" })
	})
	typeText(d, "say two")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	line20(t, d, "two", "mine", nameBefore+" → "+nameNow)

	// The tab says which version, and read again from its key alone (as a
	// restored tab is) it is the same; F7 finds its change.
	tab := s.currentPath()
	if name := s.tabNameAt(tab, s.activeTabs()); !strings.HasPrefix(name, "new é.txt ↔ ") {
		t.Fatalf("the tab is %q", name)
	}
	d.Send(f7)
	if dv := s.shownDiff(); dv.at != 1 {
		t.Fatalf("F7: change %d (%q)", dv.at, s.notice)
	}
	root := s.root
	fresh := openWorkspace(t, root, 170)
	key, _ := diffOf(tab)
	path, rev := splitDiffKey(key)
	openAll(t, fresh, "a.txt")
	fresh.Send(flatte.MenuEvent{ID: actHistoryCompare + actSep + path + "\n" + rev})
	line20(t, fresh, "two", "mine", nameBefore+" → "+nameNow)
	if fresh.State().currentPath() != tab {
		t.Fatalf("restored as %q, not %q", fresh.State().currentPath(), tab)
	}
}
