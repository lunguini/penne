package app

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
)

var (
	mouseBack    = flatte.MouseEvent{Button: flatte.MouseBack, Action: flatte.MousePress}
	mouseForward = flatte.MouseEvent{Button: flatte.MouseForward, Action: flatte.MousePress}
	nextChange   = key(flatte.KeyF7)
)

// placesRoot is a repository whose a.txt and b.txt each changed in many
// places, far apart; c.txt did not.
func placesRoot(t *testing.T) string {
	t.Helper()
	edits := map[int]string{}
	for i := 20; i <= 780; i += 40 {
		edits[i] = "changed"
	}
	same, changed := numbered(800, nil), numbered(800, edits)
	return gitWorkspace(t, map[string]string{"a.txt": same, "b.txt": same, "c.txt": same}, map[string]string{"a.txt": changed, "b.txt": changed})
}

// placesDriver opens root's window, tall enough to show a diff.
func placesDriver(t *testing.T, root string) *flatest.Driver[State] {
	t.Helper()
	d, _ := placesDoing(t, root)
	return d
}

// placesDoing is placesDriver, and a way to run something as an event of
// the window does.
func placesDoing(t *testing.T, root string) (*flatest.Driver[State], func(func(*State, flatte.Effects[State]))) {
	t.Helper()
	var run func(*State, flatte.Effects[State])
	app := App(testState(t, root))
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
		handle(s, ev, fx)
		if run != nil {
			run(s, fx)
			run = nil
		}
	}
	d := flatest.Start(app, 200)
	t.Cleanup(d.Close)
	d.Resize(200, 40)
	d.Settle()
	return d, func(fn func(*State, flatte.Effects[State])) {
		run = fn
		d.Send(flatte.LeaveEvent{})
		d.Settle()
	}
}

// stepOutOfView steps through the diff's changes until one was not in view,
// so that the diff scrolled to it.
func stepOutOfView(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	dv := d.State().shownDiff()
	for at := dv.pos; dv.pos == at; {
		d.Send(nextChange)
		if d.State().notice != "" {
			t.Fatalf("no change out of view: %q", d.State().notice)
		}
	}
}

// diffShown fails unless path's diff against rev is shown with top as the
// line at its top; it returns the diff.
func diffShown(t *testing.T, s *State, path, rev string, top place) *diffView {
	t.Helper()
	dv := s.shownDiff()
	if dv == nil || dv.path != path || dv.rev != rev || dv.loading {
		t.Fatalf("shown %q, want the diff of %s against %s", s.currentFile().path, path, rev)
	}
	if got := s.caretPlace(); got != top {
		t.Fatalf("the diff of %s is at %+v, want %+v", path, got, top)
	}
	return dv
}

// The whole walk, by keyboard and by mouse: file, its diff, another file's
// diff, a file; then Back three times and Forward twice.
func TestBackAndForwardGoThroughDiffs(t *testing.T) {
	t.Parallel()
	for name, step := range map[string][2]flatte.Event{
		"keyboard": {cmdKey('['), cmdKey(']')},
		"mouse":    {mouseBack, mouseForward},
	} {
		for _, closed := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "", true: " with the diffs closed"}[closed], func(t *testing.T) {
				t.Parallel()
				d := placesDriver(t, placesRoot(t))
				s := d.State()
				openAll(t, d, "a.txt")
				for range 5 {
					d.Send(key(flatte.KeyDown))
				}
				d.Send(showChangesKey)
				d.Settle()
				for range 30 {
					d.Send(key(flatte.KeyDown)) // scrolled, no jump
				}
				atA := s.caretPlace()
				if atA.line < 40 {
					t.Fatalf("the diff did not scroll: %+v", atA)
				}
				openAll(t, d, "b.txt")
				d.Send(showChangesKey)
				d.Settle()
				first := s.caretPlace()
				stepOutOfView(t, d)
				second := s.caretPlace()
				stepOutOfView(t, d)
				atB := s.caretPlace()
				openAll(t, d, "c.txt")
				if closed {
					for _, p := range []string{"a.txt", "b.txt"} {
						s.closeTab(diffTab(p), flatte.Effects[State]{})
						if s.diffs[p] != nil {
							t.Fatalf("%s's diff is still kept", p)
						}
					}
				}
				back := func() { d.Send(step[0]); d.Settle() }
				forward := func() { d.Send(step[1]); d.Settle() }

				back()
				diffShown(t, s, "b.txt", "HEAD", atB)
				back() // the change before, a far jump within the diff
				diffShown(t, s, "b.txt", "HEAD", second)
				back()
				diffShown(t, s, "b.txt", "HEAD", first)
				back()
				caretAt(t, s, "b.txt", buffer.Pos{})
				back()
				diffShown(t, s, "a.txt", "HEAD", atA)
				back()
				caretAt(t, s, "a.txt", buffer.Pos{Line: 5})
				if len(s.navigationBack) != 0 {
					t.Fatalf("left to go back to: %+v", s.navigationBack)
				}
				forward()
				diffShown(t, s, "a.txt", "HEAD", atA)
				for range 4 {
					forward()
				}
				diffShown(t, s, "b.txt", "HEAD", atB)
				forward()
				caretAt(t, s, "c.txt", buffer.Pos{})
				if len(s.navigationForward) != 0 || len(s.navigationBack) != 6 {
					t.Fatalf("back %d, forward %d places", len(s.navigationBack), len(s.navigationForward))
				}
			})
		}
	}
}

// In a diff a far jump is a place; scrolling, small moves and changing how
// it shows are not. A press after scrolling far is one, as in a file.
func TestWhatCountsAsANavigationInADiff(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	dv := openForDiff(t, d, "a.txt")
	d.Send(flatte.LeaveEvent{})
	start, n := s.caretPlace(), len(s.navigationBack)
	d.Send(nextChange)
	if s.caretPlace() != start || len(s.navigationBack) != n {
		t.Fatalf("a step to a change in view: at %+v, history %+v", s.caretPlace(), s.navigationBack)
	}
	stepOutOfView(t, d)
	if s.caretPlace() == start || len(s.navigationBack) != n+1 || s.navigationBack[n] != start {
		t.Fatalf("Next Change: at %+v, history %+v", s.caretPlace(), s.navigationBack)
	}
	body := s.editorBody
	wheel := flatte.MouseEvent{X: body.X + 5, Y: body.Y + 5, Button: flatte.MouseWheelDown, Action: flatte.MousePress}
	before := s.caretPlace()
	for range 12 {
		d.Send(wheel)
	}
	d.Send(key(flatte.KeyPageDown))
	d.Settle()
	if s.caretPlace().line < before.line+navigationFar {
		t.Fatalf("the wheel left the diff at %+v", s.caretPlace())
	}
	if len(s.navigationBack) != n+1 {
		t.Fatalf("scrolling went into the history: %+v", s.navigationBack)
	}
	d.Send(flatte.MenuEvent{ID: mToggleFiles}) // a command that moves nothing
	d.Settle()
	if len(s.navigationBack) != n+1 {
		t.Fatalf("toggling Files went into the history: %+v", s.navigationBack)
	}
	body = s.editorBody
	clickXY(d, body.X+20, body.Y+4)
	if len(s.navigationBack) != n+2 || s.navigationBack[n+1] != before {
		t.Fatalf("a press far from the last place: history %+v, want %+v on top", s.navigationBack, before)
	}
	clickXY(d, body.X+20, body.Y+5)
	s.diffClick(idDiffAll, flatte.Effects[State]{})
	d.Send(key(flatte.KeyDown))
	if len(s.navigationBack) != n+2 || !dv.all {
		t.Fatalf("a near press and showing every line: history %+v", s.navigationBack)
	}
	// Going back records nothing and keeps the way forward.
	d.Send(cmdKey('['))
	d.Send(cmdKey('['))
	d.Settle()
	if len(s.navigationBack) != n || len(s.navigationForward) != 2 {
		t.Fatalf("after two steps back: back %+v, forward %+v", s.navigationBack, s.navigationForward)
	}
}

// A place on a removed line comes back to it, in either layout.
func TestADiffPlaceOnARemovedLine(t *testing.T) {
	t.Parallel()
	var kept []string
	for i, l := range strings.Split(numbered(300, nil), "\n") {
		if i < 100 || i >= 180 {
			kept = append(kept, l)
		}
	}
	root := gitWorkspace(t, map[string]string{"a.txt": numbered(300, nil), "c.txt": "c\n"}, map[string]string{"a.txt": strings.Join(kept, "\n")})
	d := placesDriver(t, root)
	s := d.State()
	openForDiff(t, d, "a.txt")
	for range 30 {
		d.Send(key(flatte.KeyDown))
	}
	at := s.caretPlace()
	if !at.left || at.old < 101 || at.old > 180 || at.line != 100 {
		t.Fatalf("on a removed line: %+v", at)
	}
	openAll(t, d, "c.txt")
	s.closeTab(diffTab("a.txt"), flatte.Effects[State]{})
	s.diffUnified = true
	d.Send(cmdKey('['))
	d.Settle()
	diffShown(t, s, "a.txt", "HEAD", at)
}

// A line that was in an opened fold shows again once the diff was closed.
func TestADiffPlaceInAFoldOpensIt(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	dv := openForDiff(t, d, "a.txt")
	s.diffClick(idDiffAll, flatte.Effects[State]{})
	d.Settle()
	dv.pos = 199
	d.Send(flatte.LeaveEvent{})
	openAll(t, d, "c.txt")
	s.closeTab(diffTab("a.txt"), flatte.Effects[State]{})
	d.Send(cmdKey('['))
	d.Settle()
	if at := s.caretPlace(); at.line != 200 || at.path != diffTab("a.txt") {
		t.Fatalf("back in the diff at %+v, want line 200", at)
	}
}

// Back pressed again while the diff it reopened still loads goes on from
// there: the diff is a place to go forward to, at its position.
func TestBackAgainWhileADiffLoads(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	openAll(t, d, "a.txt")
	s.keepTab("a.txt")
	d.Send(showChangesKey)
	d.Settle()
	for range 30 {
		d.Send(key(flatte.KeyDown))
	}
	at := s.caretPlace()
	openAll(t, d, "c.txt")
	s.closeTab(diffTab("a.txt"), flatte.Effects[State]{})
	d.Send(cmdKey('['))
	if dv := s.shownDiff(); dv == nil || !dv.loading {
		t.Skip("the diff loaded at once")
	}
	d.Send(cmdKey('['))
	d.Settle()
	caretAt(t, s, "a.txt", buffer.Pos{})
	if len(s.navigationBack) != 0 || len(s.navigationForward) != 2 {
		t.Fatalf("back %+v, forward %+v", s.navigationBack, s.navigationForward)
	}
	d.Send(cmdKey(']'))
	d.Settle()
	diffShown(t, s, "a.txt", "HEAD", at)
	d.Send(cmdKey(']'))
	d.Settle()
	caretAt(t, s, "c.txt", buffer.Pos{})
}

// Back while the first file opened from the tree loads returns to the file
// it was opened from.
func TestBackWhileAFileLoads(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	openAll(t, d, "a.txt")
	s.focus.Select(int(PaneTree))
	selectPath(t, d, "c.txt")
	d.Send(key(flatte.KeyEnter))
	if !s.currentFile().loading {
		t.Skip("the file loaded at once")
	}
	d.Send(cmdKey('['))
	d.Settle()
	caretAt(t, s, "a.txt", buffer.Pos{})
	d.Send(cmdKey(']'))
	d.Settle()
	caretAt(t, s, "c.txt", buffer.Pos{})
}

// Settings and the lists of changes are not places: Back from one returns
// to the place left for it, and what was ahead stays ahead.
func TestBackFromAPageReturnsToThePlaceLeft(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	openAll(t, d, "a.txt")
	s.keepTab("a.txt")
	openAll(t, d, "c.txt")
	d.Send(cmdKey('['))
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mSettings})
	d.Settle()
	if !s.settingsShown() || !s.canEditMenu(mGoBack) {
		t.Fatalf("settings shown %v, Go Back enabled %v", s.settingsShown(), s.canEditMenu(mGoBack))
	}
	d.Send(cmdKey('['))
	d.Settle()
	caretAt(t, s, "a.txt", buffer.Pos{})
	d.Send(cmdKey(']'))
	d.Settle()
	caretAt(t, s, "c.txt", buffer.Pos{})
}

// Go Back and Go Forward work from every pane but keep a terminal's keys.
func TestGoBackFromEveryPane(t *testing.T) {
	t.Parallel()
	chords := [][2]flatte.KeyEvent{
		{cmdKey('['), cmdKey(']')},
		{altCmdLeft, altCmdRight},
		{{Key: flatte.KeyCharacter, Rune: '-', Mod: flatte.ModCtrl}, {Key: flatte.KeyCharacter, Rune: ']', Mod: flatte.ModAlt}},
	}
	for _, pane := range []Pane{PaneTree, PaneSessions, PaneGitLog, PaneCommit, PaneOutline, PaneProblems, PaneSearch, PaneEditor} {
		d := placesDriver(t, placesRoot(t))
		s := d.State()
		openAll(t, d, "a.txt")
		s.keepTab("a.txt")
		openAll(t, d, "c.txt")
		for _, chord := range chords {
			for i, want := range []string{"a.txt", "c.txt"} {
				s.focus.Select(int(pane))
				if !s.canEditMenu([]string{mGoBack, mGoForward}[i]) {
					t.Errorf("pane %v: the menu's item is disabled", pane)
				}
				d.Send(chord[i])
				d.Settle()
				if s.currentFile().path != want || s.focused() != PaneEditor {
					t.Errorf("pane %v: %s shows %q, focus %v", pane, keyLabel(chord[i]), s.currentFile().path, s.focused())
				}
			}
		}
	}
}

func TestATerminalKeepsGoBacksKeys(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	openAll(t, d, "a.txt")
	s.keepTab("a.txt")
	openAll(t, d, "c.txt")
	s.terms.list = []*terminal{fakeTerminal(t)}
	s.focus.Select(int(PaneTerminal))
	for _, k := range []flatte.KeyEvent{
		{Key: flatte.KeyCharacter, Rune: '-', Mod: flatte.ModCtrl},
		{Key: flatte.KeyCharacter, Rune: ']', Mod: flatte.ModAlt},
	} {
		s.terminalKey(k, flatte.Effects[State]{})
		if s.currentFile().path != "c.txt" || len(s.navigationForward) != 0 {
			t.Fatalf("%s in a terminal went back to %q", keyLabel(k), s.currentFile().path)
		}
	}
}

// Going back to what is gone skips it with a notice: a diff of a file
// since deleted, a review of a session since forgotten.
func TestBackSkipsDiffsOfWhatIsGone(t *testing.T) {
	t.Parallel()
	root := placesRoot(t)
	d := placesDriver(t, root)
	s := d.State()
	openAll(t, d, "c.txt")
	s.keepTab("c.txt")
	s.agents.sessions["x"] = &agent.Session{ID: "x", State: agent.Working, Reported: true, Cwd: root}
	openAll(t, d, "a.txt")
	d.Send(showChangesKey)
	d.Settle()
	s.shownDiff().review = "x"
	if at := s.caretPlace(); at.review != "x" {
		t.Fatalf("a review's place: %+v", at)
	}
	openAll(t, d, "b.txt")
	d.Send(showChangesKey)
	d.Settle()
	openAll(t, d, "c.txt")
	for _, p := range []string{diffTab("a.txt"), diffTab("b.txt"), "b.txt"} {
		s.closeTab(p, flatte.Effects[State]{})
	}
	if err := os.Remove(filepath.Join(root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	delete(s.agents.sessions, "x")
	d.Send(cmdKey('['))
	d.Settle()
	if s.currentFile().path != "a.txt" || !strings.Contains(s.notice, "no longer exists") {
		t.Fatalf("back went to %q, notice %q", s.currentFile().path, s.notice)
	}
	if len(s.navigationForward) != 1 {
		t.Fatalf("forward %+v", s.navigationForward)
	}
}

// A review comes back as the review it was, once its tab was closed.
func TestBackReopensAReview(t *testing.T) {
	t.Parallel()
	d, _, dv := reviewing(t)
	s := d.State()
	at, rev := s.caretPlace(), dv.rev
	d.Send(flatte.LeaveEvent{})
	openAll(t, d, "a.txt")
	s.closeTab(at.path, flatte.Effects[State]{})
	d.Send(cmdKey('['))
	d.Settle()
	if got := diffShown(t, s, "a.txt", rev, at); !got.reviewing() || got.review != "a" {
		t.Fatalf("back shows the diff, not session a's review: %q", got.review)
	}
}

// A commit's diff of a file no longer in the working tree is a place; one
// of a commit since dropped is skipped, its tab closed, and Back goes on.
func TestBackToACommitsDiff(t *testing.T) {
	t.Parallel()
	root := placesRoot(t)
	gitIn(t, root, "commit", "-qam", "change")
	lost := strings.TrimSpace(gitOut(t, root, "rev-parse", "HEAD"))
	gitIn(t, root, "reset", "-q", "--hard", "HEAD^")
	first := strings.TrimSpace(gitOut(t, root, "rev-parse", "HEAD"))
	d, do := placesDoing(t, root)
	s := d.State()
	fx := flatte.Effects[State]{}
	openAll(t, d, "c.txt")
	s.keepTab("c.txt")
	// The root commit has no parent to compare with, yet it is there.
	kept := openDiffIn(t, d, do, "b.txt", commitRev(first))
	gone := openDiffIn(t, d, do, "a.txt", commitRev(lost))
	if kept.path == "" || gone.path == "" {
		t.Fatalf("places %+v %+v", kept, gone)
	}
	openAll(t, d, "c.txt")
	s.closeTab(kept.path, fx)
	s.closeTab(gone.path, fx)
	if err := os.Remove(filepath.Join(root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "reflog", "expire", "--expire=now", "--all")
	gitIn(t, root, "update-ref", "-d", "ORIG_HEAD")
	gitIn(t, root, "gc", "-q", "--prune=now")
	d.Send(cmdKey('['))
	d.Settle()
	waitFor(t, d, "the commit still there", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed })
	diffShown(t, s, "b.txt", commitRev(first), kept)
	if !strings.Contains(s.notice, shortRev(lost)) || s.tabIndex(gone.path) >= 0 {
		t.Fatalf("notice %q, tabs %+v", s.notice, s.activeTabs())
	}
	if want := 1; len(s.navigationForward) != want || s.navigationForward[0].path != "c.txt" {
		t.Fatalf("forward %+v", s.navigationForward)
	}
}

// When nothing else is behind a diff that is gone, Back stays put.
func TestBackToAGoneCommitAloneStays(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	openAll(t, d, "c.txt")
	ghost := place{path: diffTab(diffKey("a.txt", commitRev(strings.Repeat("ab", 20)))), line: 3, old: 3}
	s.navigationBack = []place{ghost}
	d.Send(cmdKey('['))
	d.Settle()
	waitFor(t, d, "the file again", func(s *State) bool { return s.currentFile().path == "c.txt" })
	if s.tabIndex(ghost.path) >= 0 || len(s.navigationBack)+len(s.navigationForward) != 0 || !strings.Contains(s.notice, "no longer exists") {
		t.Fatalf("notice %q, back %+v, forward %+v", s.notice, s.navigationBack, s.navigationForward)
	}
}

// openDiffIn opens path's diff against rev as the Git Log does.
func openDiffIn(t *testing.T, d *flatest.Driver[State], do func(func(*State, flatte.Effects[State])), path, rev string) place {
	t.Helper()
	do(func(s *State, fx flatte.Effects[State]) { s.openDiff(path, rev, false, fx) })
	waitFor(t, d, "the diff of "+path, func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.path == path && dv.computed })
	d.Send(flatte.LeaveEvent{})
	return d.State().caretPlace()
}

// Recent Locations names a diff's place by its file, line and comparison,
// and goes to it.
func TestRecentLocationsListsDiffs(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	openForDiff(t, d, "a.txt")
	stepOutOfView(t, d)
	at := s.caretPlace()
	line := strconv.Itoa(at.line)
	openAll(t, d, "c.txt")
	d.Send(flatte.MenuEvent{ID: mRecentLocations})
	d.Settle()
	frame := frameText(d.Frame())
	if s.navigation == nil || len(s.navigation.targets) != 4 || !strings.Contains(frame, "a.txt:"+line+" (changes)") || !strings.Contains(frame, "line "+line) {
		t.Fatalf("recent locations %+v\n%s", s.navigation, frame)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	diffShown(t, s, "a.txt", "HEAD", at)
}

// A diff's place keeps to its line as the file is edited, unsaved, in the
// split beside it.
func TestDiffPlacesMoveWithEditsInASplit(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	openForDiff(t, d, "a.txt")
	d.Send(flatte.MenuEvent{ID: mSplit})
	d.Settle()
	d.Send(nextChange)
	at := s.caretPlace() // the split may have made it one column
	openAll(t, d, "a.txt")
	d.Send(flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModSuper})
	typeText(d, "\n\n\n")
	d.Settle()
	i := slices.IndexFunc(s.navigationBack, func(p place) bool { return p.path == at.path && p.line == at.line+3 })
	if i < 0 || !s.currentFile().doc.Dirty() {
		t.Fatalf("the diff's place did not move with the edit: %+v, was %+v", s.navigationBack, at)
	}
	d.Send(cmdKey('['))
	d.Settle()
	if got := s.caretPlace(); got.path != at.path || got.line != at.line+3 {
		t.Fatalf("back at %+v, want line %d", got, at.line+3)
	}
	d.Send(cmdKey(']'))
	d.Settle()
	if f := s.currentFile(); f.path != "a.txt" || !f.doc.Dirty() {
		t.Fatalf("forward shows %q", f.path)
	}
}

// Another workspace starts with no history: its paths are not this one's.
func TestSwitchingWorkspacesForgetsTheHistory(t *testing.T) {
	t.Parallel()
	d, do := placesDoing(t, placesRoot(t))
	s := d.State()
	openAll(t, d, "a.txt", "c.txt")
	do(func(s *State, fx flatte.Effects[State]) { s.switchTo(switchTarget{root: t.TempDir()}, fx) })
	d.Settle()
	if len(s.navigationBack) != 0 || s.navigationWatch.at.path != "" {
		t.Fatalf("history kept: %+v, %+v", s.navigationBack, s.navigationWatch)
	}
}

// The list hangs from nothing where there is no caret: over a diff, over
// Settings.
func TestRecentLocationsOverAPage(t *testing.T) {
	t.Parallel()
	d := placesDriver(t, placesRoot(t))
	s := d.State()
	openForDiff(t, d, "a.txt")
	d.Send(flatte.MenuEvent{ID: mRecentLocations})
	if frame := frameText(d.Frame()); !strings.Contains(frame, "RECENT LOCATIONS · 2") {
		t.Fatalf("over a diff:\n%s", frame)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mSettings})
	d.Send(flatte.MenuEvent{ID: mRecentLocations})
	if frame := frameText(d.Frame()); !strings.Contains(frame, "RECENT LOCATIONS · 2") {
		t.Fatalf("over Settings:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter)) // the last place left
	d.Settle()
	if s.currentFile().path != diffTab("a.txt") || len(s.navigationBack) != 1 {
		t.Fatalf("the first row shows %q, history %+v", s.currentFile().path, s.navigationBack)
	}
}

// A diff scrolled with the wheel while a list keeps the keyboard comes
// back where it was scrolled to.
func TestADiffScrolledFromAnotherPane(t *testing.T) {
	t.Parallel()
	d, do := placesDoing(t, placesRoot(t))
	s := d.State()
	openDiffIn(t, d, do, "a.txt", "HEAD")
	s.focus.Select(int(PaneTree))
	body := s.editorBody
	for range 10 {
		d.Send(flatte.MouseEvent{X: body.X + 5, Y: body.Y + 5, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	at := s.caretPlace()
	if s.focused() != PaneTree || at.line < 40 {
		t.Fatalf("focus %v, at %+v", s.focused(), at)
	}
	openDiffIn(t, d, do, "b.txt", "HEAD")
	if len(s.navigationBack) != 1 {
		t.Fatalf("history %+v", s.navigationBack)
	}
	d.Send(cmdKey('['))
	d.Settle()
	diffShown(t, s, "a.txt", "HEAD", at)
}
