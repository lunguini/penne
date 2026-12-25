package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/testgit"
	"github.com/lunguini/penne/internal/vcs"
)

// logWorkspace is a repository whose main has a feature branch merged
// into it, tagged v1:
//
//	merge feature (main, v1) ← main work ← init, and ← feature work ← init
func logWorkspace(t *testing.T) string {
	t.Helper()
	root := gitWorkspace(t, map[string]string{"a.txt": "base\n"}, nil)
	appBranchGit(t, root, "switch", "-q", "-c", "feature")
	writeTestFile(t, root, "docs/f.txt", "feature\n")
	appBranchGit(t, root, "add", "-A")
	datedGit(t, root, 1, "commit", "-q", "-m", "feature work")
	appBranchGit(t, root, "switch", "-q", "main")
	writeTestFile(t, root, "a.txt", "main\n")
	datedGit(t, root, 2, "commit", "-qam", "main work")
	datedGit(t, root, 3, "merge", "-q", "--no-ff", "-m", "merge feature", "feature")
	appBranchGit(t, root, "tag", "v1")
	return root
}

// datedGit runs git with its commits made minute minutes after the
// repository's first, so git's own order is the history's.
func datedGit(t *testing.T, root string, minute int, args ...string) {
	t.Helper()
	date := time.Now().Add(time.Duration(minute) * time.Minute).Format(time.RFC3339)
	cmd := testgit.Cmd(root, args...)
	cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func writeTestFile(t *testing.T, root, name, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// openLog opens the Git Log and waits for it to be read whole, with its
// selected commit's details.
func openLog(t *testing.T, root string, width, height int) *flatest.Driver[State] {
	t.Helper()
	d := openWorkspace(t, root, width)
	if height > 0 {
		d.Resize(width, height)
	}
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.info.Top != "" })
	d.Send(flatte.MenuEvent{ID: mGitLog})
	waitLog(t, d)
	return d
}

func waitLog(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	waitFor(t, d, "the log", func(s *State) bool {
		return !s.gitLog.loading && !s.gitLog.ordering && (len(s.gitLog.commits) == 0 || !s.gitLog.detail.loading)
	})
}

func logSubjects(s *State) string {
	var out []string
	for _, c := range s.gitLog.commits {
		out = append(out, c.Summary)
	}
	return strings.Join(out, ",")
}

func TestGitLogShowsGraphRefsAndDetails(t *testing.T) {
	t.Parallel()
	root := logWorkspace(t)
	d := openLog(t, root, 220, 40)
	s := d.State()
	if !s.gitLog.open || s.focused() != PaneGitLog {
		t.Fatal("the log opens with the keyboard")
	}
	if got := logSubjects(s); got != "merge feature,main work,feature work,init" {
		t.Fatalf("commits %s", got)
	}
	frame := frameText(d.Frame())
	for _, want := range [][]string{{"GIT LOG", "4"}, {"●─╮", "main", "v1", "merge feature", "Penne Test"}, {"● │", "main work"}, {"│ ●", "feature", "feature work"}, {"●─╯", "init", "t "}, {"Find a branch", "Any author", "Any time"}, {"All Branches"}} {
		if !lineWith(frame, want...) {
			t.Errorf("no line with %q:\n%s", want, frame)
		}
	}
	// The selected commit's files; one opens what the commit changed in it.
	if d := s.gitLog.detail; len(d.files) != 1 || d.files[0].Path != "docs/f.txt" {
		t.Fatalf("merge files %+v", d.files)
	}
	clickText(t, d, "main work", 0, 200, flatte.MouseLeft, 1)
	waitLog(t, d)
	if s.gitLog.list.Cursor() != 1 || s.gitLog.detail.files[0].Path != "a.txt" || !lineWith(frameText(d.Frame()), "M", "a.txt", "+1 −1") {
		t.Fatalf("selecting main work: %+v\n%s", s.gitLog.detail, frameText(d.Frame()))
	}
	clickTarget(t, d, logFilePrefix+"0")
	d.Settle()
	want := diffTab(diffKey("a.txt", commitRev(s.gitLog.commits[1].Hash)))
	if s.currentFile().path != want {
		t.Fatalf("the file's diff: %q, want %q", s.currentFile().path, want)
	}
	// The keyboard walks the list and opens the first file.
	s.focus.Select(int(PaneGitLog))
	d.Send(key(flatte.KeyDown))
	waitLog(t, d)
	if s.gitLog.list.Cursor() != 2 || s.gitLog.detail.files[0].Path != "docs/f.txt" {
		t.Fatalf("↓: %d %+v", s.gitLog.list.Cursor(), s.gitLog.detail)
	}
	d.Send(key(flatte.KeyEnd))
	waitLog(t, d)
	d.Send(char('f'))
	waitLog(t, d)
	if s.gitLog.list.Cursor() != 2 {
		t.Fatalf("type-to-select picked %d, want feature work", s.gitLog.list.Cursor())
	}
	d.Send(char('i'))
	waitLog(t, d)
	if s.gitLog.list.Cursor() != 3 {
		t.Fatalf("End: %d", s.gitLog.list.Cursor())
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if !strings.HasPrefix(s.currentFile().path, diffTab(diffKey("a.txt", ""))[:len(diffTab(""))]) || !strings.Contains(s.currentFile().path, "a.txt") {
		t.Fatalf("Enter opens the root commit's file: %q", s.currentFile().path)
	}
	// Its command takes the keyboard back to it, then hides it.
	d.Send(flatte.MenuEvent{ID: mGitLog})
	d.Send(flatte.MenuEvent{ID: mGitLog})
	if s.gitLog.open || strings.Contains(frameText(d.Frame()), "Git Log") {
		t.Fatal("the log stays open")
	}
}

// fastHistory makes n commits on main quickly (git fast-import), every
// tenth with a side branch merged in.
func fastHistory(t *testing.T, root string, n int) {
	t.Helper()
	var b strings.Builder
	mark := 0
	main := 0
	for i := range n {
		mark++
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\ncommitter T <t@t> %d +0000\ndata %d\n%s\n", mark, 1700000000+i*2, len(fmt.Sprint("c", i)), fmt.Sprint("c", i))
		if main > 0 {
			fmt.Fprintf(&b, "from :%d\n", main)
		}
		fmt.Fprintf(&b, "M 644 inline n.txt\ndata %d\n%d\n\n", len(fmt.Sprint(i))+1, i)
		main = mark
		if i%10 == 9 {
			mark++
			fmt.Fprintf(&b, "commit refs/heads/side\nmark :%d\ncommitter T <t@t> %d +0000\ndata 4\nside\nfrom :%d\nM 644 inline s.txt\ndata %d\n%d\n\n", mark, 1700000000+i*2+1, main, len(fmt.Sprint(i))+1, i)
			side := mark
			mark++
			fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\ncommitter T <t@t> %d +0000\ndata 5\nmerge\nfrom :%d\nmerge :%d\n\n", mark, 1700000000+i*2+1, main, side)
			main = mark
		}
	}
	cmd := testgit.Cmd(root, "fast-import", "--quiet", "--force")
	cmd.Stdin = strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v %s", err, out)
	}
	appBranchGit(t, root, "reset", "-q", "--hard", "main")
}

func TestGitLogStreamsALongHistoryAndDrawsOnlyWhatShows(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "base\n"}, nil)
	fastHistory(t, root, 2500)
	d := openLog(t, root, 160, 40)
	s := d.State()
	l := &s.gitLog
	if len(l.commits) != 2500+2*250 || len(l.rows) != len(l.commits) {
		t.Fatalf("%d commits, %d rows", len(l.commits), len(l.rows))
	}
	if l.commits[0].Summary != "merge" || l.rows[0].Text() != "●─╮" {
		t.Errorf("first %q %q", l.commits[0].Summary, l.rows[0].Text())
	}
	widest := 0
	for _, r := range l.rows {
		widest = max(widest, len(r.Cells))
	}
	if widest > 2 {
		t.Errorf("the graph grew to %d lanes", widest)
	}
	drawn := strings.Count(frameText(d.Frame()), " T ")
	if drawn == 0 || drawn > 40 {
		t.Errorf("%d rows drawn", drawn)
	}
	// End reveals the last commit, the wheel scrolls back.
	d.Send(key(flatte.KeyEnd))
	waitLog(t, d)
	if l.list.Cursor() != len(l.commits)-1 || !strings.Contains(frameText(d.Frame()), "c0") {
		t.Fatalf("End: sel %d\n%s", l.list.Cursor(), frameText(d.Frame()))
	}
	at := l.scroll.at
	r := frameLayout(d).Rects[idLogView]
	d.Send(flatte.MouseEvent{X: r.X + 2, Y: r.Y + 2, Target: idLogView, Button: flatte.MouseWheelUp, Action: flatte.MousePress})
	if l.scroll.at >= at {
		t.Errorf("the wheel did not scroll: %v → %v", at, l.scroll.at)
	}
	// Reading again keeps the selection on its commit.
	hash := l.commits[l.list.Cursor()].Hash
	d.Send(flatte.MenuEvent{ID: mGitLog})
	d.Send(flatte.MenuEvent{ID: mGitLog})
	waitLog(t, d)
	if l.commits[l.list.Cursor()].Hash != hash {
		t.Errorf("the selection moved to %d", l.list.Cursor())
	}
}

func TestGitLogFilters(t *testing.T) {
	t.Parallel()
	root := logWorkspace(t)
	d := openLog(t, root, 220, 40)
	s := d.State()
	// The text filter, after a pause in typing.
	clickTarget(t, d, idLogQuery)
	if s.gitLog.field != idLogQuery {
		t.Fatal("a click on the filter gives it the keyboard")
	}
	typeText(d, "WORK")
	if logSubjects(s) != "merge feature,main work,feature work,init" {
		t.Fatal("read before the pause")
	}
	d.Advance(logFilterPause)
	waitLog(t, d)
	if got := logSubjects(s); got != "main work,feature work" {
		t.Fatalf("text: %s", got)
	}
	if s.gitLog.rows[0].Text() != "●" || s.gitLog.rows[1].Text() != "●" {
		t.Error("a text filter draws dots, not lines git did not keep")
	}
	// A hash's start finds its commit.
	for range 4 {
		d.Send(key(flatte.KeyBackspace))
	}
	hash := strings.TrimSpace(appBranchGit(t, root, "rev-parse", "feature"))
	typeText(d, hash[:7])
	d.Send(key(flatte.KeyEnter))
	waitLog(t, d)
	if got := logSubjects(s); got != "feature work" {
		t.Fatalf("hash: %s", got)
	}
	if s.gitLog.field != "" {
		t.Error("Enter leaves the field")
	}
	for range 7 {
		s.gitLog.query.Backspace()
	}
	// In a narrow frame the branches are a dropdown.
	d.Resize(120, 40)
	clickTarget(t, d, idLogBranch)
	if !s.gitLog.branch.IsOpen() {
		t.Fatal("the branch dropdown opens")
	}
	clickTarget(t, d, idLogBranch+":option:"+fmt.Sprint(slices.Index(s.gitLog.branch.Options(), "feature")))
	waitLog(t, d)
	if got := logSubjects(s); got != "feature work,init" || s.gitLog.branch.IsOpen() {
		t.Fatalf("branch: %s", got)
	}
	// Show History on a folder sets the path.
	clickTarget(t, d, idLogScope)
	d.Resize(220, 40)
	pick(t, d, treeRowPrefix+"docs", "Show History")
	waitLog(t, d)
	if got := logSubjects(s); got != "feature work" || s.gitLog.path.Value != "docs" {
		t.Fatalf("folder history: %s (%q)", got, s.gitLog.path.Value)
	}
	// Dates: the last 24 hours, from the fake now.
	s.gitLog.path = s.gitLog.query
	s.gitLog.date.Select(1)
	s.readGitLog(flatte.Effects[State]{})
	if f := s.logFilter(); f.Since.IsZero() || f.Path != "" {
		t.Errorf("date filter %+v", f)
	}
	// Nothing matching says so.
	s.gitLog.author.SetOptions([]string{"Any author", "nobody"})
	s.gitLog.authorList = []string{"nobody"}
	s.gitLog.author.Select(1)
	d.Send(flatte.MenuEvent{ID: mGitLog})
	d.Send(flatte.MenuEvent{ID: mGitLog})
	waitLog(t, d)
	if len(s.gitLog.commits) != 0 || !strings.Contains(frameText(d.Frame()), "No commits match the filters.") {
		t.Fatalf("no match:\n%s", frameText(d.Frame()))
	}
}

// lineWith reports a line of frame holding parts in order.
func lineWith(frame string, parts ...string) bool {
	for _, line := range strings.Split(frame, "\n") {
		rest, ok := line, true
		for _, p := range parts {
			i := strings.Index(rest, p)
			if i < 0 {
				ok = false
				break
			}
			rest = rest[i+len(p):]
		}
		if ok {
			return true
		}
	}
	return false
}

func logRowOf(t *testing.T, s *State, subject string) string {
	t.Helper()
	for i, c := range s.gitLog.commits {
		if c.Summary == subject {
			return logRowPrefix + fmt.Sprint(i)
		}
	}
	t.Fatalf("no %q in %s", subject, logSubjects(s))
	return ""
}

func TestGitLogCommitActions(t *testing.T) {
	t.Parallel()
	root := logWorkspace(t)
	d := openLog(t, root, 220, 40)
	s := d.State()
	head := func() vcs.BranchState {
		st, err := vcs.Head(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if got := labels(s, logRowOf(t, s, "main work")); strings.Join(got, "|") != "Copy Hash|Checkout Revision|New Branch…|New Tag…|Cherry-Pick|Revert Commit|Reset Current Branch to Here|Compare with Local" {
		t.Fatalf("menu %v", got)
	}
	// New Tag, through the prompt.
	pick(t, d, logRowOf(t, s, "main work"), "New Tag…")
	if !s.prompt.open || !strings.Contains(frameText(d.Frame()), "Tags ") {
		t.Fatalf("the tag prompt:\n%s", frameText(d.Frame()))
	}
	typeText(d, "v0")
	d.Send(key(flatte.KeyEnter))
	waitLog(t, d)
	waitFor(t, d, "the tag", func(s *State) bool {
		c, _ := s.logCommit(s.gitLog.commits[1].Hash)
		return s.branches.busy == nil && !s.gitLog.loading && len(c.Refs) > 0 && c.Refs[0].Name == "v0"
	})
	if got := appBranchGit(t, root, "tag", "--points-at", "main~1"); got != "v0" {
		t.Fatalf("tags at main work: %q", got)
	}
	// New Branch checks it out at the commit.
	pick(t, d, logRowOf(t, s, "feature work"), "New Branch…")
	typeText(d, "topic")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the new branch", func(s *State) bool { return s.branches.info.Branch == "topic" && s.branches.busy == nil })
	// Cherry-pick main work onto topic, then revert it.
	pick(t, d, logRowOf(t, s, "main work"), "Cherry-Pick")
	waitFor(t, d, "the cherry-pick", func(s *State) bool { return s.branches.busy == nil && !s.branchWriteActive })
	if got := appBranchGit(t, root, "log", "-1", "--format=%s"); got != "main work" {
		t.Fatalf("cherry-picked %q", got)
	}
	waitLog(t, d)
	picked := appBranchGit(t, root, "rev-parse", "HEAD")
	pick(t, d, logRowPrefix+fmt.Sprint(slices.IndexFunc(s.gitLog.commits, func(c vcs.LogCommit) bool { return c.Hash == picked })), "Revert Commit")
	waitFor(t, d, "the revert", func(s *State) bool { return s.branches.busy == nil && !s.branchWriteActive })
	if got := appBranchGit(t, root, "log", "-1", "--format=%s"); got != `Revert "main work"` {
		t.Fatalf("reverted %q", got)
	}
	// Checkout Revision detaches HEAD.
	waitLog(t, d)
	pick(t, d, logRowOf(t, s, "init"), "Checkout Revision")
	waitFor(t, d, "the checkout", func(s *State) bool { return s.branches.busy == nil && !s.branchWriteActive })
	if !head().Detached {
		t.Fatalf("not detached: %+v", head())
	}
	// Compare with Local lists the working tree against the commit.
	waitLog(t, d)
	pick(t, d, logRowOf(t, s, "merge feature"), "Compare with Local")
	if cl := s.shownChanges(); cl == nil || cl.against == "" {
		t.Fatalf("compare: %q", s.currentFile().path)
	}
}

func TestGitLogCherryPickConflictOffersAbortAndResolve(t *testing.T) {
	t.Parallel()
	root := logWorkspace(t)
	appBranchGit(t, root, "switch", "-q", "-c", "clash", "main~1")
	writeTestFile(t, root, "a.txt", "clash\n")
	appBranchGit(t, root, "commit", "-qam", "clash")
	appBranchGit(t, root, "switch", "-q", "main")
	appBranchGit(t, root, "switch", "-q", "-c", "work", "main~2") // init
	d := openLog(t, root, 220, 40)
	s := d.State()
	writeTestFile(t, root, "a.txt", "work\n")
	appBranchGit(t, root, "commit", "-qam", "work")
	d.Send(flatte.MenuEvent{ID: mGitLog})
	d.Send(flatte.MenuEvent{ID: mGitLog})
	waitLog(t, d)
	pick(t, d, logRowOf(t, s, "main work"), "Cherry-Pick")
	waitFor(t, d, "the cherry-pick", func(s *State) bool { _, ok := d.Dialog(); return ok })
	dialog, _ := d.Dialog()
	if dialog.Alert == nil || !strings.Contains(dialog.Alert.Title, "Cherry-pick stopped: 1 conflict") || dialog.Alert.Buttons[0] != "Abort Cherry-pick" || dialog.Alert.Buttons[1] != "Resolve Conflicts" {
		t.Fatalf("conflict dialog %+v", dialog.Alert)
	}
	waitFor(t, d, "the operation", func(s *State) bool { return s.branches.info.Operation == "cherry-picking" })
	if !strings.Contains(frameText(d.Frame()), "cherry-picking") || s.operationBanner(false, false) == nil {
		t.Errorf("not shown:\n%s", frameText(d.Frame()))
	}
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "the abort", func(s *State) bool { return s.branches.busy == nil && !s.branchWriteActive })
	if st, _ := vcs.Head(context.Background(), root); st.Operation != "" {
		t.Fatalf("after abort %+v", st)
	}
	if got := readFile(t, root, "a.txt"); got != "work\n" {
		t.Fatalf("a.txt %q", got)
	}
}

func TestGitLogResetConfirmsWhatIsLost(t *testing.T) {
	t.Parallel()
	root := logWorkspace(t)
	d := openLog(t, root, 220, 40)
	s := d.State()
	writeTestFile(t, root, "a.txt", "uncommitted\n")
	pick(t, d, logRowOf(t, s, "init"), "Reset Current Branch to Here")
	if _, ok := d.Dialog(); ok {
		t.Fatal("a submenu item, not the parent, resets")
	}
	var hard string
	for _, it := range ContextMenu(s, logRowOf(t, s, "init")) {
		for _, sub := range it.Items {
			if sub.Label == "Hard…" {
				hard = sub.ID
			}
		}
	}
	d.Send(flatte.MenuEvent{ID: hard, Target: logRowOf(t, s, "init")})
	waitFor(t, d, "the confirmation", func(s *State) bool { _, ok := d.Dialog(); return ok })
	dialog, _ := d.Dialog()
	if a := dialog.Alert; a == nil || !strings.HasPrefix(a.Title, "Reset main to ") || !strings.Contains(a.Title, "“init”") ||
		!strings.Contains(a.Message, "main leaves 3 commits behind") || !strings.Contains(a.Message, "every uncommitted change") || !strings.Contains(a.Message, `"a.txt"`) {
		t.Fatalf("confirmation %+v", dialog.Alert)
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel
	d.Settle()
	if got := readFile(t, root, "a.txt"); got != "uncommitted\n" {
		t.Fatal("cancel reset anyway")
	}
	d.Send(flatte.MenuEvent{ID: hard, Target: logRowOf(t, s, "init")})
	waitFor(t, d, "the confirmation", func(s *State) bool { _, ok := d.Dialog(); return ok })
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "the reset", func(s *State) bool { return s.branches.busy == nil && !s.branchWriteActive })
	waitLog(t, d)
	if got := readFile(t, root, "a.txt"); got != "base\n" || logSubjects(s) != "merge feature,main work,feature work,init" && !strings.HasPrefix(logSubjects(s), "init") && !strings.Contains(logSubjects(s), "init") {
		t.Fatalf("after reset: %q, %s", got, logSubjects(s))
	}
	if st, _ := vcs.Head(context.Background(), root); st.Commit != s.gitLog.commits[len(s.gitLog.commits)-1].Hash {
		t.Errorf("HEAD at %s", st.Commit)
	}
}

func TestResetWording(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		mode vcs.ResetMode
		n    int
		want []string
	}{
		{vcs.ResetSoft, 2, []string{"main leaves 2 commits behind", "staged", "Nothing is lost"}},
		{vcs.ResetMixed, 1, []string{"leaves 1 commit behind", "unstaged", "Nothing is lost"}},
		{vcs.ResetHard, 2, []string{"are lost", "every uncommitted change", `"x.go"`, "reflog"}},
		{vcs.ResetKeep, 0, []string{"leaves no commit behind", "uncommitted changes are kept", "refuses"}},
	} {
		title, msg := resetWording("main", "abc1234 “init”", c.mode, c.n, []string{"x.go"})
		if title != "Reset main to abc1234 “init”?" {
			t.Errorf("%s title %q", c.mode, title)
		}
		for _, w := range c.want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: no %q in %q", c.mode, w, msg)
			}
		}
		if c.mode != vcs.ResetHard && strings.Contains(msg, "x.go") {
			t.Errorf("%s lists files: %q", c.mode, msg)
		}
	}
	if title, _ := resetWording("detached at abc", "x", vcs.ResetSoft, 0, nil); title != "Reset HEAD to x?" {
		t.Errorf("detached %q", title)
	}
}

// While git is busy the log's writes wait: the menu greys them, and a
// choice that arrives anyway does nothing.
func TestGitLogRespectsGitBusy(t *testing.T) {
	t.Parallel()
	root := logWorkspace(t)
	d := openLog(t, root, 220, 40)
	s := d.State()
	s.commit.busy = "Committing…"
	row := logRowOf(t, s, "feature work")
	for _, it := range ContextMenu(s, row) {
		if it.Label != "Copy Hash" && it.Label != "Compare with Local" && !it.Separator && !it.Disabled {
			t.Errorf("%q enabled while git is busy", it.Label)
		}
	}
	hash := s.gitLog.commits[2].Hash
	s.act(actLogCherryPick+actSep+hash, flatte.Effects[State]{})
	s.act(actLogCheckout+actSep+hash, flatte.Effects[State]{})
	if s.branchWriteActive || s.branches.busy != nil {
		t.Fatal("a write started while git was busy")
	}
	if got := appBranchGit(t, root, "log", "-1", "--format=%s"); got != "merge feature" {
		t.Fatalf("HEAD moved: %q", got)
	}
}

// gitLogSnapshot is the log at the bottom, its branches beside the graph
// with the sessions on them, a merge selected with its files.
func gitLogSnapshot(t *testing.T) *State {
	t.Helper()
	d := openRefs(t, 160)
	s := d.State()
	s.setTool(toolAgents, false)
	d.Resize(160, 40)
	clickTarget(t, d, logRowOf(t, s, "merge feature"))
	waitLog(t, d)
	return s
}

// A commit dated before its parent comes after it in git's own order: the
// rows show at once as git gives them, then in order with the graph
// whole, the selection on its commit.
func TestGitLogPutsASkewedHistoryInOrder(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "base\n"}, nil)
	commit := func(msg, date string) {
		cmd := testgit.Cmd(root, "commit", "-q", "--allow-empty", "-m", msg)
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	commit("parent", "2030-01-01T00:00:00Z") // a clock running ahead
	commit("child", "2020-01-01T00:00:00Z")
	if got := appBranchGit(t, root, "log", "--format=%s"); got != "parent\nchild\ninit" {
		t.Skipf("git listed it in order: %q", got)
	}
	d := openLog(t, root, 220, 40)
	s := d.State()
	if got := logSubjects(s); got != "child,parent,init" {
		t.Fatalf("order %s", got)
	}
	for i, r := range s.gitLog.rows {
		if r.Text() != "●" {
			t.Errorf("row %d %q", i, r.Text())
		}
	}
	if s.gitLog.commits[s.gitLog.list.Cursor()].Summary != "parent" {
		t.Errorf("the selection left its commit: %s", s.gitLog.commits[s.gitLog.list.Cursor()].Summary)
	}
}

// A long history lists its newest commits only, saying so; Show More
// lists further back.
func TestGitLogListsTheNewestAndShowsMore(t *testing.T) {
	t.Parallel()
	d := openLog(t, logWorkspace(t), 160, 30)
	s := d.State()
	l := &s.gitLog
	l.limit = 2
	clickID(t, d, idLogRefresh)
	waitLog(t, d)
	if len(l.commits) != 2 || len(l.rows) != 2 || !l.more {
		t.Fatalf("%d commits listed (more %v): %s", len(l.commits), l.more, logSubjects(s))
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Show More") || !strings.Contains(frame, "2+") {
		t.Fatalf("no Show More:\n%s", frame)
	}
	clickText(t, d, "Show More", 0, 0, flatte.MouseLeft, 1)
	waitLog(t, d)
	if len(l.commits) != 4 || l.more || strings.Contains(frameText(d.Frame()), "Show More") {
		t.Fatalf("after Show More: %d commits (more %v)", len(l.commits), l.more)
	}
}

// Changes to the repository come in bursts (a rebase, a fetch): the open
// log is read again once they pause, not once each.
func TestGitLogReloadWaitsForChangesToPause(t *testing.T) {
	t.Parallel()
	d := openLog(t, logWorkspace(t), 160, 30)
	s := d.State()
	fx, _ := queuedEffects(t, s)
	s.reloadGitLog(fx)
	s.reloadGitLog(fx)
	if s.gitLog.loading || !s.gitLog.reload.waiting() {
		t.Fatalf("read at once (loading %v, waiting %v)", s.gitLog.loading, s.gitLog.reload.waiting())
	}
}

func TestLogDropdownDismissesBeforeOpeningAnother(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	l := &s.gitLog
	l.open = true
	l.branch.SetOptions([]string{"All", "main"})
	l.date.SetOptions([]string{"All", "Today"})
	fx := flatte.Effects[State]{}
	mouse := func(id string, action flatte.MouseAction) {
		s.mouse(flatte.MouseEvent{Action: action, Button: flatte.MouseLeft, Target: id}, fx)
	}
	mouse(idLogDate, flatte.MousePress)
	mouse(idLogDate, flatte.MouseRelease)
	if !l.date.IsOpen() {
		t.Fatal("date popup did not open")
	}
	mouse(idLogBranch, flatte.MousePress)
	if l.branch.IsOpen() || l.date.IsOpen() {
		t.Fatalf("dismissal opened branch=%v, date=%v", l.branch.IsOpen(), l.date.IsOpen())
	}
	// A dismissing press owns the rest of the gesture, even over a different control.
	for _, action := range []flatte.MouseAction{flatte.MouseMotion, flatte.MouseRelease} {
		if !s.capturedSelect(flatte.MouseEvent{Action: action, Button: flatte.MouseLeft, Target: idLogBranch + ":1"}, fx) {
			t.Fatalf("dismissal did not consume action %v", action)
		}
	}
	if l.branch.Selected() != 0 || l.branch.IsOpen() {
		t.Fatal("dismissal's gesture selected another dropdown")
	}
	mouse(idLogBranch, flatte.MousePress)
	mouse(idLogBranch, flatte.MouseRelease)
	if !l.branch.IsOpen() {
		t.Fatal("a fresh press did not open branch")
	}
}

// A slash in a subject being typed is part of it; on its own it goes to
// the text filter.
func TestGitLogSlashWhileTypingAName(t *testing.T) {
	t.Parallel()
	c := &tapClock{now: time.Now()}
	root := logWorkspace(t)
	datedGit(t, root, 4, "commit", "-q", "--allow-empty", "-m", "docs/one")
	datedGit(t, root, 5, "commit", "-q", "--allow-empty", "-m", "docs/two")
	datedGit(t, root, 6, "commit", "-q", "--allow-empty", "-m", "newest")
	d := openWorkspace(t, root, 160, withTapClock(c))
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.info.Top != "" })
	d.Send(flatte.MenuEvent{ID: mGitLog})
	waitLog(t, d)
	s := d.State()
	typeText(d, "docs/o")
	if got, _ := s.selectedCommit(); s.gitLog.field != "" || got.Summary != "docs/one" {
		t.Fatalf("typing docs/o: field %q, selected %q", s.gitLog.field, got.Summary)
	}
	c.now = c.now.Add(time.Minute)
	d.Send(char('/'))
	if s.gitLog.field != idLogQuery {
		t.Fatal("/ alone did not go to the filter")
	}
}

// Reading again before the first batch of a reading is in keeps the
// commit selected; one chosen meanwhile wins.
func TestGitLogRefreshedTwiceKeepsTheSelection(t *testing.T) {
	t.Parallel()
	d := openLog(t, logWorkspace(t), 160, 30)
	s := d.State()
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	waitLog(t, d)
	want, _ := s.selectedCommit()
	fx, _ := queuedEffects(t, s)
	s.readOpenGitLog(fx)
	s.readOpenGitLog(fx)
	commits := []vcs.LogCommit{{CommitInfo: vcs.CommitInfo{Hash: "newest"}}, {CommitInfo: vcs.CommitInfo{Hash: "next"}}, want}
	s.logArrived(vcs.LogBatch{Commits: commits[:2]}, true, fx)
	s.logArrived(vcs.LogBatch{Commits: commits[2:], Done: true}, true, fx)
	if got, _ := s.selectedCommit(); got.Hash != want.Hash {
		t.Fatalf("selected %q after two readings, want %q", got.Hash, want.Hash)
	}

	s.readOpenGitLog(fx)
	s.logArrived(vcs.LogBatch{Commits: commits[:2]}, true, fx)
	s.selectLogRow(1, fx)
	s.logArrived(vcs.LogBatch{Commits: commits[2:], Done: true}, true, fx)
	if got, _ := s.selectedCommit(); got.Hash != "next" {
		t.Fatalf("selected %q, want the commit chosen while reading", got.Hash)
	}
}

// A filter's list left open as the log hides does not take the next click.
func TestHiddenGitLogClosesItsDropdown(t *testing.T) {
	t.Parallel()
	d := openLog(t, logWorkspace(t), 160, 30)
	s := d.State()
	s.gitLog.date.Open()
	d.Send(flatte.MenuEvent{ID: mGitLog})
	if s.gitLog.open || s.gitLog.date.IsOpen() {
		t.Fatalf("log open %v, its dropdown open %v", s.gitLog.open, s.gitLog.date.IsOpen())
	}
}

// A commit's refs never take the message's room: they are cut in their
// middle, those that do not fit are counted, and what is hidden is in a
// tooltip. The branch checked out goes first.
func TestLogRefsLeaveTheMessageItsRoom(t *testing.T) {
	t.Parallel()
	const long = "feature/a-rather-long-branch-name-for-the-header-and-the-status-bar"
	refs := []vcs.Ref{{Name: "v1.0", Kind: vcs.RefTag}, {Name: "origin/" + long, Kind: vcs.RefRemote}, {Name: long, Kind: vcs.RefBranch, Current: true}, {Name: "main", Kind: vcs.RefBranch}}
	const subject = "Merge branch 'main' into the feature branch, with its fixes and tests"
	s := &State{}
	s.gitLog.now = time.Unix(2e6, 0)
	pal := theme.Default().Light
	date := []layout.Run{{Text: "2h ago"}}
	s.gitLog.rows = []vcs.GraphRow{{Cells: make([]vcs.LaneCell, 3)}}
	row := func(n int, g bool) layout.Node { // with the last n refs, the branch checked out among them
		c := vcs.LogCommit{CommitInfo: vcs.CommitInfo{Hash: "0bf6787", Summary: subject, Author: "Penne Test", When: time.Unix(2e6-7200, 0)}, Refs: refs[len(refs)-n:]}
		if n == 1 {
			c.Refs = refs[2:3]
		}
		s.gitLog.commits = []vcs.LogCommit{c}
		return s.logRow(0, 3, nil, date, false, g, &pal)
	}
	widths, shown := []float64{230, 330, 400, 600, 900, 1600}, 0
	for _, w := range widths {
		for n := 1; n <= len(refs); n++ {
			sc := layout.LayoutScene(row(n, true), w, 30, windowMetrics)
			var title, first, more layout.TextOp
			chips, count, seen := 0.0, "", 0
			for _, op := range sc.Ops {
				x, ok := op.(layout.TextOp)
				switch {
				case !ok:
				case x.Text == subject:
					title = x
				case strings.HasPrefix(x.Text, "+"):
					count, more, chips = x.Text, x, chips+x.Rect.W
				case slices.ContainsFunc(refs, func(r vcs.Ref) bool { return r.Name == x.Text }):
					if seen == 0 {
						first = x
					}
					seen, chips = seen+1, chips+x.Rect.W
					if !x.Truncate {
						t.Errorf("%v, %d refs: %q can be clipped with no …", w, n, x.Text)
					}
				}
			}
			if title.Rect.W < chips || title.Rect.X+title.Rect.W > w {
				t.Errorf("%v, %d refs: the message has %v, the refs %v", w, n, title.Rect.W, chips)
			}
			if seen < n && count != "+"+strconv.Itoa(n-seen) {
				t.Errorf("%v, %d refs: %d shown and %q", w, n, seen, count)
			}
			if seen == 0 && w == widths[0] {
				if more.Style.Color != layout.ColorAccent || !strings.Contains(sc.TooltipAt(more.Rect.X+1, more.Rect.Y+1), long) {
					t.Errorf("%v, %d refs: the count %+v does not tell of the branch checked out", w, n, more)
				}
				continue // no room for a name: their count
			}
			if first.Text != long {
				t.Errorf("%v, %d refs: %q goes first, want the branch checked out", w, n, first.Text)
			}
			tip := sc.TooltipAt(first.Rect.X+first.Rect.W/2, first.Rect.Y+first.Rect.H/2)
			if !strings.Contains(tip, long) {
				t.Errorf("%v: the branch's tooltip is %q", w, tip)
			}
			shown = max(shown, seen)
		}
	}
	if shown < 2 {
		t.Errorf("a wide log shows %d refs at most", shown)
	}
	// A terminal, in cells.
	for _, c := range []struct {
		width int
		want  []string
	}{
		{30, []string{"+4", "Merge bra"}},
		{50, []string{"feat…", "+3", "Merge branch 'm"}},
		{120, []string{"…us-bar", "+3", subject[:40]}},
		{220, []string{long, "v1.0", "+2", subject}},
	} {
		frame := layout.Compose(row(4, false), c.width, 1).Frame
		if line := ansi.Strip(frame); !lineWith(line, c.want...) {
			t.Errorf("a terminal's %d columns: want %q in %q", c.width, c.want, line)
		}
	}
}

// The message is what one reads in the log: the author's column shows only
// beside a message with 320 points, the details take a third of what is
// right of the branches at most, and where the message would have less than
// 240 points they go.
func TestLogMessageWinsTheRoom(t *testing.T) {
	t.Parallel()
	root := logWorkspace(t)
	d := openLog(t, root, 220, 40)
	s := d.State()
	s.setTool(toolFiles, false)
	m, th := windowMetrics, theme.Default()
	m.Step, m.Sizes = th.Space[1], th.Size
	s.column, s.line = m.Column, m.Line
	type seen struct{ author, details, tree bool }
	at := func(width float64) (message float64, now seen) {
		t.Helper()
		cols := int(width / m.Column)
		sc := layout.LayoutScene(View(s, flatte.RenderContext{Width: cols, Height: 40, Graphical: true}).Root, width, 40*m.Line, m)
		row := sc.Rects[logRowPrefix+"1"]
		for _, op := range sc.Ops {
			if x, ok := op.(layout.TextOp); ok && x.Rect.Y >= row.Y && x.Rect.Y < row.Y+row.H && x.Rect.X >= row.X && x.Rect.X < row.X+row.W {
				switch x.Text {
				case "main work":
					message = x.Rect.W
				case "Penne Test":
					now.author = true
				}
			}
		}
		details, tree := sc.Rects[idLogDetails], sc.Rects[idLogTree]
		now.details, now.tree = details.W > 0, tree.W > 0
		if right := row.W + details.W; now.details && details.W > right*.37 {
			t.Errorf("at %v the details take %v of %v", width, details.W, right)
		}
		if pane := sc.Rects[idLogPane].W; message < 240 && pane > 460 || now.author && message < 320 {
			t.Errorf("at %v (the log %v): the message has %v, %+v", width, pane, message, now)
		}
		return message, now
	}
	s.setTool(toolAgents, false)
	for _, c := range []struct {
		width float64
		want  seen
	}{{560, seen{}}, {1140, seen{details: true, tree: true}}, {1700, seen{true, true, true}}} {
		if message, now := at(c.width); now != c.want {
			t.Errorf("at %v: %+v, want %+v (the message has %v)", c.width, now, c.want, message)
		}
	}
	for width := 420.0; width < 2000; width += 35 {
		at(width)
	}
	// A branches' width the user dragged stays: the details give way to it.
	s.sizes.logTreeW = 50
	if _, now := at(1000); !now.tree || now.details {
		t.Errorf("dragged: %+v", now)
	}
}

// However many lanes run beside each other, the graph leaves the row its
// room, and every commit its dot.
func TestLogGraphIsNeverWide(t *testing.T) {
	t.Parallel()
	s, pal := &State{}, theme.Default().Light
	for _, lanes := range []int{3, 8, 12, 14, 30} {
		for _, node := range []int{0, lanes - 1} {
			r := vcs.GraphRow{Node: node, Cells: make([]vcs.LaneCell, lanes)}
			for i := range r.Cells {
				r.Cells[i] = vcs.LaneCell{Up: true, Down: true}
			}
			sc := layout.LayoutScene(layout.Row{Children: []layout.Node{layout.Col{NodeBase: layout.NodeBase{ID: "graph", H: layout.Grow(1)}, Children: []layout.Node{s.graphCell(r, lanes, true, &pal)}}}}, 900, 26, windowMetrics)
			dots := 0
			for _, op := range sc.Ops {
				if b, ok := op.(layout.BoxOp); ok && b.Box.Round {
					dots++
				}
			}
			if w := sc.Rects["graph"].W; w > logGraphLanes*logLanePoints || dots != 1 {
				t.Errorf("%d lanes, the commit on %d: %v wide with %d dots", lanes, node, w, dots)
			}
			c := layout.Compose(s.graphCell(r, lanes, false, &pal), 80, 1)
			if text := strings.TrimSpace(ansi.Strip(c.Frame)); len([]rune(text)) > 2*logGraphLanes || strings.Count(text, "●") != 1 {
				t.Errorf("%d lanes, the commit on %d, in a terminal: %q", lanes, node, text)
			}
		}
	}
}
