package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// marked are the frame's lines with the mark of a new change.
func marked(d *flatest.Driver[State]) string {
	var out []string
	for _, line := range strings.Split(frameText(d.Frame()), "\n") {
		if strings.Contains(line, newMark) && !strings.Contains(line, "last looked") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func wantMarked(t *testing.T, d *flatest.Driver[State], want ...string) {
	t.Helper()
	got := marked(d)
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("no mark on %q:\n%s\n%s", w, got, frameText(d.Frame()))
		}
	}
	if len(want) == 0 && got != "" {
		t.Fatalf("marked:\n%s", got)
	}
}

// What a session changed since the user last looked at a file is marked in
// its diff, counted over it and walked to first, also after a restart; what
// was seen already, or accepted, is not.
func TestSessionReviewMarksWhatIsNew(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	root := gitWorkspace(t, map[string]string{"a.txt": numbered(60, nil), "b.txt": numbered(60, nil)}, nil)
	a := follow(t, root, stateAt(state))
	s := a.d.State()
	a.start()
	a.edit("a.txt", numbered(60, map[int]string{5: "FIVE", 9: "NINE"}))
	a.edit("b.txt", numbered(60, map[int]string{5: "FIVE"}))
	a.page()
	a.d.Send(nextKey)
	waitReview(t, a.d, "a.txt")
	wantMarked(t, a.d) // new to one who never looked is not said
	a.d.Send(nextKey)
	a.d.Send(nextKey) // a.txt was looked at
	waitReview(t, a.d, "b.txt")
	a.d.Send(key(flatte.KeyDown))
	a.edit("b.txt", numbered(60, map[int]string{5: "FIVE", 30: "THIRTY"}))
	waitFor(t, a.d, "the new change", func(s *State) bool { tick(a.d); dv := s.shownDiff(); return dv.computed && len(dv.keys) == 2 })
	wantMarked(t, a.d, " 30 ")
	if strings.Contains(marked(a.d), "\n") {
		t.Fatalf("marked:\n%s", marked(a.d))
	}
	wantIn(t, a.d, "◆ 1 new since you last looked · 0 of 2 accepted")
	a.d.Send(nextKey)
	if got := pickedText(s.shownDiff()); got != "THIRTY" {
		t.Fatalf("Next goes to %q", got)
	}
	a.d.Send(nextKey) // passed over once, it does not hold the walk
	waitFor(t, a.d, "another", func(s *State) bool {
		dv := s.shownDiff()
		return dv != nil && dv.computed && pickedText(dv) != "THIRTY"
	})

	s.writeState(a.fx)
	a.d.Settle()
	a.d.Close()
	b := follow(t, root, stateAt(state))
	waitFor(t, b.d, "the state", func(s *State) bool { return s.restore.loaded })
	b.edit("b.txt", numbered(60, map[int]string{5: "FIVE", 30: "THIRTY", 50: "FIFTY"}))
	b.page()
	b.d.Send(nextKey)
	if got := pickedText(waitReview(t, b.d, "b.txt")); got != "FIFTY" {
		t.Fatalf("after a restart Next goes to %q", got)
	}
	b.d.State().shownDiff().clearPicks()
	b.d.State().shownDiff().at = 0
	wantMarked(t, b.d, " 50 ")
	b.d.State().acceptChanges(b.d.State().shownDiff(), true)
	wantMarked(t, b.d)
}

// What the user types into a file is not new to them.
func TestTypedChangesAreNotNew(t *testing.T) {
	t.Parallel()
	d, _, dv := reviewing(t, "a.txt")
	s := d.State()
	d.Send(key(flatte.KeyDown))
	s.agents.looks[acceptedKey("a", "a.txt")].had = map[string]bool{}
	for k := range s.agents.looks[acceptedKey("a", "a.txt")].now {
		s.agents.looks[acceptedKey("a", "a.txt")].had[k] = true
	}
	openTabOf(t, d, "a.txt")
	d.Send(char('x'))
	d.Settle()
	s.openTab(diffTab(diffKey(dv.path, dv.rev)), true, s.shared().each()[0].fx)
	d.Settle()
	waitFor(t, d, "the edit compared", func(s *State) bool {
		v := s.shownDiff()
		return v != nil && v.computed && v.from != nil && v.from.doc.Dirty()
	})
	wantMarked(t, d)
}

func openTabOf(t *testing.T, d *flatest.Driver[State], path string) {
	t.Helper()
	s := d.State()
	s.openTab(path, true, s.shared().each()[0].fx)
	d.Settle()
	waitFor(t, d, path, func(s *State) bool { return s.currentFile().path == path && s.currentFile().ready() })
	s.focus.Select(int(PaneEditor))
}

// After a push a branch's diff marks the new change alone, and the walk goes
// to it before an older one not accepted.
func TestBranchReviewMarksWhatIsNew(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": numbered(60, nil), "b.txt": numbered(60, nil)}, nil)
	gitIn(t, root, "switch", "-q", "-c", "topic")
	putFile(t, filepath.Join(root, "a.txt"), numbered(60, map[int]string{5: "FIVE"}))
	putFile(t, filepath.Join(root, "b.txt"), numbered(60, map[int]string{5: "FIVE"}))
	gitIn(t, root, "commit", "-qam", "Shout")
	gitIn(t, root, "switch", "-q", "main")
	d := launchBranch(t, root)
	s := d.State()
	cl := openBranch(t, d, "refs/heads/topic")
	d.Send(key(flatte.KeyDown))
	gitIn(t, root, "switch", "-q", "topic")
	putFile(t, filepath.Join(root, "b.txt"), numbered(60, map[int]string{5: "FIVE", 20: "TWENTY"}))
	gitIn(t, root, "commit", "-qam", "Louder")
	gitIn(t, root, "switch", "-q", "main")
	s.loadBranches(s.shared().each()[0].fx)
	waitFor(t, d, "the push seen", func(*State) bool { return cl.branch.got.Total == 2 })
	branchPageRead(t, d)
	d.Send(nextKey)
	dv := waitReview(t, d, "b.txt")
	if got := pickedText(dv); got != "TWENTY" {
		t.Fatalf("Next goes to %q", got)
	}
	wantIn(t, d, "1 change picked")
	clickTarget(t, d, idReviewClear)
	dv.at = 0
	wantIn(t, d, "◆ 1 new since you last looked · 0 of 2 accepted")
	wantMarked(t, d, " 20 ")
	if strings.Contains(marked(d), "\n") {
		t.Fatalf("marked:\n%s", marked(d))
	}
}
