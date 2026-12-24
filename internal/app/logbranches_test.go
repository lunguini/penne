package app

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/vcs"
)

// refsWorkspace is logWorkspace with a remote whose HEAD is main, agents'
// branches in worktrees beside it (session-1 with a commit of its own),
// a remote-only branch and one whose upstream is gone.
func refsWorkspace(t *testing.T) string {
	t.Helper()
	root := logWorkspace(t)
	base := t.TempDir()
	git := func(args ...string) { appBranchGit(t, root, args...) }
	git("init", "-q", "--bare", filepath.Join(base, "origin.git"))
	git("remote", "add", "origin", filepath.Join(base, "origin.git"))
	git("push", "-q", "-u", "origin", "main", "feature")
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	git("branch", "fix/ünïcode-names", "feature")
	git("push", "-q", "-u", "origin", "fix/ünïcode-names")
	git("update-ref", "-d", "refs/remotes/origin/fix/ünïcode-names")
	git("update-ref", "refs/remotes/origin/release/2.0", "main")
	for _, n := range []string{"1", "2"} {
		git("worktree", "add", "-q", "-b", "penne/session-"+n, filepath.Join(base, "session-"+n), "main")
	}
	datedGit(t, filepath.Join(base, "session-1"), 4, "commit", "-q", "--allow-empty", "-m", "agent work")
	return root
}

// workOn has a session work in the working tree at top.
func workOn(s *State, id, goal, top string, state agent.State) {
	s.agents.sessions[id] = &agent.Session{ID: id, Agent: agent.Claude, Goal: goal, Cwd: top, Root: s.rootAbs(), State: state, Places: []agent.Place{{Top: top}}}
}

func openRefs(t *testing.T, width int) *flatest.Driver[State] {
	t.Helper()
	d := openLog(t, refsWorkspace(t), width, 40)
	s := d.State()
	workOn(s, "a1", "Fix the parser", s.branches.info.Top, agent.Working)
	for _, w := range s.branches.info.Worktrees {
		if w.Branch == "penne/session-1" {
			workOn(s, "a2", "Speed up the scan", w.Top, agent.NeedsPermission)
		}
	}
	d.Send(flatte.ResizeEvent{Width: width, Height: 40})
	d.Settle()
	return d
}

// treeTitles is the tree's rows, indented by depth, the shown ones starred.
func treeTitles(s *State) string {
	var out []string
	for _, r := range s.logTreeRows().rows {
		title := r.title
		if r.kind == logRowSession {
			title = "@" + sessionTitle(s.agents.sessions[r.session])
		}
		if slices.Contains(s.gitLog.shown, r.key) || r.key == "" && len(s.gitLog.shown) == 0 {
			title += "*"
		}
		out = append(out, strings.Repeat(".", r.depth)+title)
	}
	return strings.Join(out, " ")
}

func clickRef(t *testing.T, d *flatest.Driver[State], key string, mod flatte.Mod) {
	t.Helper()
	x, y := -1, -1
	comp := frameLayout(d)
	for cy := range d.State().frameH {
		for cx := range d.State().frameW {
			if target, _ := comp.HitTest(cx, cy); x < 0 && target == logRefPrefix+key {
				x, y = cx, cy
			}
		}
	}
	if x < 0 {
		t.Fatalf("no row %q:\n%s", key, frameText(d.Frame()))
	}
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: mod, Clicks: 1})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	waitLog(t, d)
}

func TestLogTreeListsBranchesAndTheirSessions(t *testing.T) {
	t.Parallel()
	d := openRefs(t, 220)
	s := d.State()
	want := "All Branches* main .@Fix the parser Local .feature .fix ..ünïcode-names .penne ..session-1 ...@Speed up the scan ..session-2 origin Tags Worktrees .session-1 .session-2"
	if got := treeTitles(s); !sameWords(got, want) {
		t.Fatalf("tree\n%s\nwant\n%s", got, want)
	}
	s.gitLog.tree.fold(refsRemote+"origin/", true)
	if got := treeTitles(s); !strings.Contains(got, "origin .main") || !strings.Contains(got, ".release ..2.0") {
		t.Fatalf("origin opened, its main first: %s", got)
	}
	s.gitLog.tree.fold(refsRemote+"origin/", false)
	s.sizes.termRows = 30
	d.Resize(220, 60)
	frame := frameText(d.Frame())
	for _, line := range [][]string{{"✓", "main"}, {"●", "Fix the parser"}, {"ünïcode-names", "gone"}, {"session-1", "worktree"}} {
		if !lineWith(frame, line...) {
			t.Errorf("no line with %q:\n%s", line, frame)
		}
	}
	// The session's own row opens it, as the Agents pane does.
	clickRef(t, d, sessionKey+"a2"+keySep+"refs/heads/penne/session-1", 0)
	if s.agents.selected != "a2" || !strings.Contains(s.notice, "outside Penne") {
		t.Fatalf("session not opened: %q, notice %q", s.agents.selected, s.notice)
	}
	if got := logSubjects(s); !strings.HasPrefix(got, "agent work,") {
		t.Fatalf("its branch's commits: %s", got)
	}
	// It ends: the log stays on its branch.
	s.agents.sessions["a2"].State = agent.Done
	s.normalizeShown()
	if !slices.Equal(s.gitLog.shown, []string{"refs/heads/penne/session-1"}) {
		t.Fatalf("shown %q", s.gitLog.shown)
	}
}

// sameWords compares lists whose siblings made in one second may come in
// either order.
func sameWords(a, b string) bool {
	x, y := strings.Fields(a), strings.Fields(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

func TestLogTreeSelectionIsWhatTheLogShows(t *testing.T) {
	t.Parallel()
	d := openRefs(t, 220)
	s := d.State()
	all := logSubjects(s)
	clickRef(t, d, "refs/heads/feature", 0)
	if got := logSubjects(s); got != "feature work,init" || !lineWith(frameText(d.Frame()), "GIT LOG", "2", "× feature") {
		t.Fatalf("one click: %s\n%s", got, frameText(d.Frame()))
	}
	clickRef(t, d, "refs/heads/penne/session-1", flatte.ModSuper)
	if got := logSubjects(s); got != all || !strings.Contains(frameText(d.Frame()), "× 2 selected") {
		t.Fatalf("both: %s\n%s", got, frameText(d.Frame()))
	}
	clickRef(t, d, "refs/heads/feature", flatte.ModCtrl)
	if !slices.Equal(s.gitLog.shown, []string{"refs/heads/penne/session-1"}) {
		t.Fatalf("taken out: %q", s.gitLog.shown)
	}
	// Without main: the agent's own work.
	clickTarget(t, d, idLogOwn)
	waitLog(t, d)
	if got := logSubjects(s); got != "agent work" || !strings.Contains(frameText(d.Frame()), "✓ Not in main") {
		t.Fatalf("own commits: %s", got)
	}
	// One step back to everything.
	clickTarget(t, d, idLogScope)
	waitLog(t, d)
	if got := logSubjects(s); got != all || s.gitLog.own {
		t.Fatalf("everything: %s", got)
	}
	// What this branch has that main does not, from anywhere: here, what is
	// not pushed.
	appBranchGit(t, s.branches.info.Top, "commit", "-q", "--allow-empty", "-m", "not pushed")
	d.Send(flatte.MenuEvent{ID: mGitLog})
	d.Send(flatte.MenuEvent{ID: mGitOwnCommits})
	waitLog(t, d)
	if got := logSubjects(s); got != "not pushed" || !s.gitLog.open {
		t.Fatalf("own commits: %s", got)
	}
	clickTarget(t, d, idLogScope)
	waitLog(t, d)
	// A folder is all of its branches, the ones that come later too.
	clickRef(t, d, "refs/heads/penne/", 0)
	clickTarget(t, d, idLogOwn)
	waitLog(t, d)
	if got := logSubjects(s); got != "agent work" || s.scopeName() != "penne/" {
		t.Fatalf("folder: %s of %q", got, s.scopeName())
	}
}

func TestLogTreeByKeyboard(t *testing.T) {
	t.Parallel()
	d := openRefs(t, 220)
	s := d.State()
	step := func(keys ...flatte.KeyEvent) {
		for _, k := range keys {
			d.Send(k)
		}
		d.Advance(logStepPause)
		waitLog(t, d)
	}
	step(key(flatte.KeyLeft), key(flatte.KeyDown))
	if !s.gitLog.tree.keys || !slices.Equal(s.gitLog.shown, []string{refHead}) || strings.Contains(logSubjects(s), "agent work") {
		t.Fatalf("← ↓: shown %q, %s", s.gitLog.shown, logSubjects(s))
	}
	// ↓ over the session to Local, ← folds it, → opens it again.
	step(key(flatte.KeyDown), key(flatte.KeyDown))
	if s.gitLog.tree.cursor != refsLocal {
		t.Fatalf("at %q", s.gitLog.tree.cursor)
	}
	step(key(flatte.KeyLeft))
	if s.gitLog.tree.isOpen(refsLocal) {
		t.Fatal("← left it open")
	}
	step(key(flatte.KeyRight), key(flatte.KeyRight), flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModShift})
	if len(s.gitLog.shown) < 1 || slices.Contains(s.gitLog.shown, refsLocal) {
		t.Fatalf("⇧↓: %q", s.gitLog.shown)
	}
	// Typing finds, Enter shows the first found.
	typeText(d, "SESSION 1")
	if got := treeTitles(s); got != "Local .penne/session-1 Worktrees .session-1" {
		t.Fatalf("found %q", got)
	}
	step(key(flatte.KeyEnter))
	if !slices.Equal(s.gitLog.shown, []string{"refs/heads/penne/session-1"}) || s.gitLog.field != "" {
		t.Fatalf("Enter: %q", s.gitLog.shown)
	}
	// Enter opens the branch popover's own actions; Compare is one.
	step(key(flatte.KeyEnter))
	if s.activeOverlay() != overlayLogBranch || !strings.Contains(frameText(d.Frame()), "Compare with Current") {
		t.Fatalf("no actions:\n%s", frameText(d.Frame()))
	}
	step(key(flatte.KeyEscape), key(flatte.KeyEscape)) // the actions, then what was typed
	if s.gitLog.tree.find.Value != "" || len(s.gitLog.shown) != 1 {
		t.Fatalf("find %q, shown %q", s.gitLog.tree.find.Value, s.gitLog.shown)
	}
	step(key(flatte.KeyEscape))
	if len(s.gitLog.shown) != 0 || !strings.Contains(logSubjects(s), "agent work") {
		t.Fatalf("Escape: %q", s.gitLog.shown)
	}
	step(key(flatte.KeyEscape))
	if s.gitLog.tree.keys || s.focused() != PaneGitLog {
		t.Fatal("Escape again goes to the commits")
	}
	typeText(d, "zz") // the commits' own type-to-select, not the tree's
	if s.gitLog.tree.find.Value != "" {
		t.Fatal("typed into the tree")
	}
}

func TestLogTreeBranchActions(t *testing.T) {
	t.Parallel()
	d := openRefs(t, 220)
	s := d.State()
	idle := func(s *State) bool {
		return s.branches.busy == nil && !s.branchWriteActive && !s.branches.loading && !s.gitLog.loading
	}
	feature := logRefPrefix + "refs/heads/feature"
	got := strings.Join(labels(s, feature), "|")
	if got != "Checkout|Update|New Branch from Here…|Review Branch|Merge into Current|Rebase Current onto This|Compare with Current|Rename…|Delete…|Push|Show Commits Not in main" {
		t.Fatalf("menu %s", got)
	}
	if got := labels(s, logRefPrefix+refHead); !slices.Contains(got, "Pull") || slices.Contains(got, "Merge into Current") || !slices.Contains(got, "Show Commits Not in origin/main") {
		t.Fatalf("the current branch's menu %q", got)
	}
	// Renaming what the log shows keeps it shown.
	clickRef(t, d, "refs/heads/feature", 0)
	pick(t, d, feature, "Rename…")
	if !s.prompt.open || s.prompt.query.Value != "feature" {
		t.Fatalf("rename prompt %+v", s.prompt)
	}
	typeText(d, "topic/one")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the rename", idle)
	if !slices.Equal(s.gitLog.shown, []string{"refs/heads/topic/one"}) || logSubjects(s) != "feature work,init" {
		t.Fatalf("after the rename: %q %s (%s)", s.gitLog.shown, logSubjects(s), s.branches.err)
	}
	// Checking it out makes it the current branch's row.
	pick(t, d, logRefPrefix+"refs/heads/topic/one", "Checkout")
	waitFor(t, d, "the checkout", func(s *State) bool { return idle(s) && s.branches.info.Branch == "topic/one" })
	if !slices.Equal(s.gitLog.shown, []string{refHead}) {
		t.Fatalf("after the checkout: %q", s.gitLog.shown)
	}
	// A new branch from one, by name.
	pick(t, d, logRefPrefix+"refs/heads/main", "New Branch from Here…")
	if !strings.Contains(frameText(d.Frame()), "branch at main") {
		t.Fatalf("the prompt:\n%s", frameText(d.Frame()))
	}
	typeText(d, "next")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the new branch", func(s *State) bool { return idle(s) && s.branches.info.Branch == "next" })
	// Deleting what is shown goes back to everything.
	clickRef(t, d, "refs/heads/topic/one", 0)
	pick(t, d, logRefPrefix+"refs/heads/topic/one", "Delete…")
	waitFor(t, d, "the delete", func(s *State) bool {
		return idle(s) && !s.branches.tree.keys["refs/heads/topic/one"]
	})
	if len(s.gitLog.shown) != 0 || !strings.Contains(logSubjects(s), "agent work") {
		t.Fatalf("after the delete: %q %s (%s)", s.gitLog.shown, logSubjects(s), s.branches.err)
	}
}

// A branch another working tree has is not checked out twice: it offers to
// open that one, from the tree and the branch popover alike.
func TestCheckoutElsewhereOffersItsWorktree(t *testing.T) {
	t.Parallel()
	d := openRefs(t, 220)
	s := d.State()
	home := s.branches.info.Top
	pick(t, d, logRefPrefix+"refs/heads/penne/session-1", "Checkout")
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || dialog.Alert.Buttons[0] != "Open Worktree" || !strings.Contains(dialog.Alert.Message, "session-1") {
		t.Fatalf("dialog %+v", dialog)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	d.Settle()
	if s.branches.info.Branch != "main" || s.branches.err != "" || s.rootAbs() == home && s.branches.confirming != nil {
		t.Fatalf("cancelled: %q %q", s.branches.info.Branch, s.branches.err)
	}
	pick(t, d, logRefPrefix+"refs/heads/penne/session-1", "Checkout")
	d.Answer(flatte.DialogResult{Button: 0})
	d.Advance(2 * time.Second) // the branches' tick
	waitFor(t, d, "the worktree", func(s *State) bool { return s.branches.info.Branch == "penne/session-1" })
	waitLog(t, d)
	if filepath.Base(s.rootAbs()) != "session-1" || s.gitLog.top != s.rootAbs() || !strings.Contains(treeTitles(s), "penne/session-1") {
		t.Fatalf("opened %q, its log of %q: %s", s.rootAbs(), s.gitLog.top, treeTitles(s))
	}
}

// The refs moving outside Penne (an agent commits in its worktree) reach
// the open log and tree.
func TestLogFollowsRefsMovedOutside(t *testing.T) {
	t.Parallel()
	d := openRefs(t, 220)
	s := d.State()
	other := ""
	for _, w := range s.branches.info.Worktrees {
		if w.Branch == "penne/session-2" {
			other = w.Top
		}
	}
	appBranchGit(t, other, "switch", "-q", "-c", "penne/new")
	datedGit(t, other, 9, "commit", "-q", "--allow-empty", "-m", "made elsewhere")
	d.Advance(2 * time.Second)
	waitFor(t, d, "the listing", func(s *State) bool { return s.branches.tree.keys["refs/heads/penne/new"] })
	d.Advance(logReloadPause)
	waitLog(t, d)
	if !strings.HasPrefix(logSubjects(s), "made elsewhere,") {
		t.Fatalf("log %s", logSubjects(s))
	}
}

func TestLogTreeInUnusualRepositories(t *testing.T) {
	t.Parallel()
	open := func(root string) *State {
		d := openLog(t, root, 220, 40)
		_ = d.Frame()
		return d.State()
	}
	// No commits, no remote.
	root := t.TempDir()
	appBranchGit(t, root, "init", "-q", "-b", "trunk")
	if s := open(root); treeTitles(s) != "All Branches* trunk" || s.ownTrunk() != "" {
		t.Errorf("no commits: %q, own %q", treeTitles(s), s.ownTrunk())
	}
	// Detached.
	root = logWorkspace(t)
	appBranchGit(t, root, "switch", "-q", "--detach", "feature")
	s := open(root)
	if got := treeTitles(s); !strings.HasPrefix(got, "All Branches* Detached at ") || !strings.Contains(got, " .main") || s.ownTrunk() != "main" {
		t.Errorf("detached: %q, own %q", got, s.ownTrunk())
	}
	// A rebase stopped halfway.
	root = logWorkspace(t)
	appBranchGit(t, root, "switch", "-q", "-c", "topic", "main~1")
	writeTestFile(t, root, "docs/f.txt", "other\n")
	appBranchGit(t, root, "add", "-A")
	appBranchGit(t, root, "commit", "-qm", "clash")
	if err := vcs.Rebase(context.Background(), root, "main"); err == nil {
		t.Fatal("no conflict")
	}
	if got := treeTitles(open(root)); !strings.HasPrefix(got, "All Branches* Rebasing topic ") {
		t.Errorf("rebasing: %q", got)
	}
}

// What the tree looked like, and what the log was of, come back.
func TestLogTreeIsKept(t *testing.T) {
	t.Parallel()
	root, dir := refsWorkspace(t), t.TempDir()
	d := openWorkspace(t, root, 220, stateAt(dir))
	d.Resize(220, 40)
	s := d.State()
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.tree != nil })
	d.Send(flatte.MenuEvent{ID: mGitLog})
	waitLog(t, d)
	r := frameLayout(d).Rects[idSplitLogTree]
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + 2, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: r.X + 5, Y: r.Y + 2, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: r.X + 5, Y: r.Y + 2, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if w := frameLayout(d).Rects[idLogTree].W; w != logTreeColumns+5 {
		t.Fatalf("dragged to %d", w)
	}
	clickRef(t, d, "refs/heads/feature", 0)
	clickTarget(t, d, idLogOwn)
	clickTarget(t, d, logFoldPrefix+"refs/heads/penne/")
	clickTarget(t, d, idLogFind)
	typeText(d, "fea")
	if !s.keepState() {
		t.Fatal(s.notice)
	}

	d = openWorkspace(t, root, 220, stateAt(dir))
	d.Resize(220, 40)
	s = d.State()
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.tree != nil })
	d.Send(flatte.MenuEvent{ID: mGitLog})
	waitLog(t, d)
	l := &s.gitLog
	if s.sizes.logTreeW != logTreeColumns+5 || l.tree.find.Value != "fea" || l.tree.isOpen("refs/heads/penne/") || !l.own ||
		!slices.Equal(l.shown, []string{"refs/heads/feature"}) {
		t.Fatalf("came back as width %d, %+v", s.sizes.logTreeW, s.logOut())
	}
	clickTarget(t, d, idLogTreeToggle)
	if w := s.snapshot(); w.Log == nil || w.Log.Tree == nil || *w.Log.Tree {
		t.Fatalf("hidden: %+v", w.Log)
	}
}

// The commits keep their room: the branches give way first, to a dropdown,
// and come back in the details' place when asked for.
func TestLogTreeGivesWay(t *testing.T) {
	t.Parallel()
	d := openRefs(t, 200)
	shown := func(id string) bool { return frameLayout(d).Rects[id].W > 0 }
	for _, c := range []struct {
		width                 int
		tree, details, toggle bool
	}{{200, true, true, true}, {140, false, true, true}, {100, false, false, false}} {
		d.Resize(c.width, 40)
		if shown(idLogTree) != c.tree || shown(idLogBranch) == c.tree || shown(idLogDetails) != c.details || shown(idLogTreeToggle) != c.toggle {
			t.Errorf("at %d:\n%s", c.width, frameText(d.Frame()))
		}
	}
	d.Resize(140, 40)
	clickTarget(t, d, idLogTreeToggle)
	if !shown(idLogTree) || shown(idLogDetails) || !shown(idLogView) {
		t.Errorf("asked for at 140:\n%s", frameText(d.Frame()))
	}
	clickRef(t, d, "refs/heads/feature", 0)
	clickTarget(t, d, idLogTreeToggle)
	if shown(idLogTree) || !strings.Contains(frameText(d.Frame()), "[ feature ▾ ]") {
		t.Errorf("the dropdown says what is shown:\n%s", frameText(d.Frame()))
	}
}
