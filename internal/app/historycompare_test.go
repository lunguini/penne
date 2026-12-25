package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// threeCommits is a.txt with a commit for one, two and three, "mine" on disk
// and "feature" on a branch, and its history shown.
func threeCommits(t *testing.T) *flatest.Driver[State] {
	t.Helper()
	root := commitRepo(t, map[string]string{"a.txt": "one\n", "b.txt": "other\n"}, nil)
	gitIn(t, root, "branch", "feature")
	for _, text := range []string{"two", "three"} {
		writeTestFile(t, root, "a.txt", text+"\n")
		gitIn(t, root, "commit", "-qam", "say "+text)
	}
	gitIn(t, root, "switch", "-q", "feature")
	writeTestFile(t, root, "a.txt", "feature\n")
	gitIn(t, root, "commit", "-qam", "say feature")
	gitIn(t, root, "switch", "-q", "main")
	writeTestFile(t, root, "a.txt", "mine\n")
	d := openWorkspace(t, root, 160)
	openAll(t, d, "a.txt")
	showHistoryOf(t, d)
	return d
}

func showHistoryOf(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	d.Send(flatte.MenuEvent{ID: mFileHistory})
	waitFor(t, d, "the history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
}

func diffCompared(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	d.Settle()
	waitFor(t, d, "the diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed && dv.pending == nil })
}

func TestHistoryRowsCompare(t *testing.T) {
	t.Parallel()
	d := threeCommits(t)
	s := d.State()
	row := func(i int) string { return historyRowPrefix + strconv.Itoa(i) }
	commit := s.shownHistory().commits[1].Hash

	pick(t, d, row(1), "Compare with Previous")
	diffCompared(t, d)
	sides(t, d, "one", "two", "Changes in "+shortRev(commit))

	showHistoryOf(t, d)
	pick(t, d, row(1), "Compare with Working Copy")
	diffCompared(t, d)
	sides(t, d, "two", "mine", "Commit "+shortRev(commit)+" ↔ Working copy")

	showHistoryOf(t, d)
	pick(t, d, row(1), "Copy Hash")
	if got := d.Clipboard(); got != commit {
		t.Fatalf("copied %q", got)
	}

	// Two with ⌘, by the menu.
	clickRow := func(i int, mod flatte.Mod) {
		x, y := textAt(t, d, []string{"say three", "say two", "init"}[i])
		d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1, Mod: mod, Target: row(i)})
		d.Settle()
	}
	clickRow(2, flatte.ModSuper)
	if got := s.shownHistory().list.Selection(); !slices.Equal(got, []int{0, 2}) {
		t.Fatalf("selected %v", got)
	}
	pick(t, d, row(2), "Compare Selected Commits")
	diffCompared(t, d)
	if name := s.tabNameAt(s.currentPath(), s.activeTabs()); !strings.Contains(name, " @ ") || !strings.Contains(name, " ↔ ") {
		t.Fatalf("the tab is %q", name)
	}
	sides(t, d, "one", "three", " ↔ "+shortRev(s.histories["a.txt"].commits[0].Hash))

	// And with ⇧ and the arrows, by Enter.
	showHistoryOf(t, d)
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModShift})
	d.Send(key(flatte.KeyEnter))
	diffCompared(t, d)
	sides(t, d, "two", "three", " ↔ ")

	// Compare With…, from the launcher, is the row's with the working copy.
	showHistoryOf(t, d)
	d.Send(flatte.MenuEvent{ID: mCompareWith})
	diffCompared(t, d)
	sides(t, d, "three", "mine", " ↔ Working copy")
}

func TestCompareWithABranchOrACommit(t *testing.T) {
	t.Parallel()
	d := threeCommits(t)
	s := d.State()
	openAll(t, d, "a.txt")
	offer := func(query, group string) {
		t.Helper()
		d.Send(flatte.MenuEvent{ID: mCompareWith})
		d.Settle()
		waitFor(t, d, "the commits", func(s *State) bool {
			return slices.ContainsFunc(s.quick.entries, func(e quickEntry) bool { return e.group == "Commits" })
		})
		if !slices.ContainsFunc(s.quick.entries, func(e quickEntry) bool { return e.group == "Branches" && e.label == "feature" }) {
			t.Fatalf("no branches:\n%s", frameText(d.Frame()))
		}
		typeText(d, query)
		d.Settle()
		if e := s.quick.entries[s.quick.cursor]; e.group != group {
			t.Fatalf("%q is first %+v", query, e)
		}
		d.Send(key(flatte.KeyEnter))
		diffCompared(t, d)
	}
	offer("feature", "Branches")
	sides(t, d, "feature", "mine", "feature ↔ Working copy")
	openAll(t, d, "a.txt")
	offer("say two", "Commits")
	sides(t, d, "two", "mine", " ↔ Working copy")
	if text := frameText(d.Frame()); strings.Contains(text, "Branch start") {
		t.Fatalf("a commit called a branch's start:\n%s", text)
	}
}
