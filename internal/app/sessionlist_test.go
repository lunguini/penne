package app

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
)

const (
	listBase = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n"
	listEdit = "one\nTWO\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n"
)

// git runs git in the session's checkout; ran has the session's shell do it.
func (a *liveAgent) git(args ...string) { a.t.Helper(); gitIn(a.t, a.root, args...) }

func (a *liveAgent) ran(args ...string) {
	a.t.Helper()
	in := map[string]any{"command": "git " + strings.Join(args, " ")}
	a.reportRun("PreToolUse", in)
	a.git(args...)
	a.reportRun("PostToolUse", in)
}

func (a *liveAgent) reportRun(name string, in map[string]any) {
	a.t.Helper()
	in["file_path"] = filepath.Join(a.root, "none") // report reads one for every tool
	a.report(name, "tool_name", "Bash", "tool_input", in)
}

// page opens the session's list and says what it shows: its heading, and a
// line for each file.
func (a *liveAgent) page() (*changeList, string) {
	a.t.Helper()
	cl := openReviewPage(a.t, a.d, a.root)
	out := changesSummary(cl)
	for i, r := range cl.rows {
		if r.more {
			continue
		}
		out += "\n" + string(rune(r.Status)) + " " + r.Path + " +" + strconv.Itoa(r.Added) + " -" + strconv.Itoa(r.Deleted)
		if rv := cl.reviewOf(i); rv != nil && rv.unsure != "" {
			out += " unsure"
		}
	}
	if cl.moreTotal > 0 {
		out += "\n" + cl.moreTitle()
	}
	return cl, out
}

func listRepo(t *testing.T, changed map[string]string) string {
	t.Helper()
	return gitWorkspace(t, map[string]string{"a.txt": listBase, "b.txt": listBase, "c.txt": listBase}, changed)
}

// A session's list shows its work since it began, committed or not, and
// nothing of others' as the session's.
func TestSessionListAcrossCommits(t *testing.T) {
	t.Parallel()
	mixed := strings.Replace(listEdit, "nine", "MINE", 1)
	for name, c := range map[string]struct {
		dirty map[string]string
		run   func(a *liveAgent)
		want  string
	}{
		"commits all": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.edit("new.txt", "made\n")
			a.ran("add", ".")
			a.ran("commit", "-qm", "work")
		}, want: "2 files changed by this session (committed)\nM a.txt +1 -1\nA new.txt +1 -0"},
		"nothing committed": {run: func(a *liveAgent) { a.edit("a.txt", listEdit) },
			want: "1 file changed by this session (uncommitted)\nM a.txt +1 -1"},
		"commits a file of two": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.edit("b.txt", listEdit)
			a.ran("commit", "-qm", "work", "a.txt")
		}, want: "2 files changed by this session (partly committed)\nM a.txt +1 -1\nM b.txt +1 -1"},
		"goes on after a commit": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.edit("a.txt", strings.Replace(listEdit, "ten", "TEN", 1))
		}, want: "1 file changed by this session (partly committed)\nM a.txt +2 -2"},
		"amends": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.edit("a.txt", strings.Replace(listEdit, "ten", "TEN", 1))
			a.ran("commit", "-qa", "--amend", "-m", "more")
		}, want: "1 file changed by this session (committed)\nM a.txt +2 -2"},
		"the user commits another file": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.write("b.txt", "the user's\n")
			a.git("commit", "-qam", "both")
		}, want: "1 file changed by this session (committed)\nM a.txt +1 -1\n1 more file changed since the session began"},
		"a commit takes in the user's edits": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.write("a.txt", mixed)
			a.ran("commit", "-qam", "both")
		}, want: "1 file changed by this session (committed)\nM a.txt +2 -2 unsure"},
		"and the session goes on": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.write("a.txt", mixed)
			a.edit("a.txt", strings.Replace(mixed, "one", "ONE", 1))
			a.ran("commit", "-qam", "both")
		}, want: "1 file changed by this session (committed)\nM a.txt +3 -3 unsure"},
		"the user amends its commit": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.write("a.txt", mixed)
			a.git("commit", "-qa", "--amend", "-m", "mine too")
		}, want: "1 file changed by this session (committed)\nM a.txt +2 -2 unsure"},
		"a merge of the same file": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.git("merge", "-q", "-m", "merge", "theirs")
		}, want: "1 file changed by this session (committed)\nM a.txt +2 -2 unsure"},
		"a merge of other files": {run: func(a *liveAgent) {
			a.edit("b.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.git("merge", "-q", "-m", "merge", "theirs")
		}, want: "1 file changed by this session (committed)\nM b.txt +1 -1\n1 more file changed since the session began"},
		"a pull before its edit": {run: func(a *liveAgent) {
			a.git("merge", "-q", "theirs")
			a.edit("a.txt", strings.Replace(listEdit, "ten", "THEIRS", 1))
		}, want: "1 file changed by this session (partly committed)\nM a.txt +2 -2 unsure"},
		"a rebase over the same file": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.git("rebase", "-q", "theirs")
		}, want: "1 file changed by this session (committed)\nM a.txt +2 -2 unsure"},
		"a rebase over other files": {run: func(a *liveAgent) {
			a.edit("b.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.git("rebase", "-q", "theirs")
		}, want: "1 file changed by this session (committed)\nM b.txt +1 -1\n1 more file changed since the session began"},
		"a switch to a branch without it": {run: func(a *liveAgent) {
			a.edit("b.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.git("switch", "-q", "theirs")
		}, want: "No changes by this session's edits\n1 file changed since the session began"},
		"a switch to a branch with its file otherwise": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.git("switch", "-q", "theirs")
		}, want: "1 file changed by this session (committed)\nM a.txt +1 -1 unsure"},
		"a switch that takes it along": {run: func(a *liveAgent) {
			a.edit("b.txt", listEdit)
			a.git("switch", "-q", "theirs")
		}, want: "1 file changed by this session (uncommitted)\nM b.txt +1 -1\n1 more file changed since the session began"},
		"a reset": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.git("reset", "-q", "--hard", "HEAD~1")
		}, want: "No changes by this session"},
		"a reset that keeps the files": {run: func(a *liveAgent) {
			a.edit("a.txt", listEdit)
			a.ran("commit", "-qam", "work")
			a.git("reset", "-q", "HEAD~1")
		}, want: "1 file changed by this session (uncommitted)\nM a.txt +1 -1"},
		"a dirty tree": {dirty: map[string]string{"a.txt": mixed, "notes.txt": "my note\n"}, run: func(a *liveAgent) {
			a.edit("a.txt", strings.Replace(mixed, "ten", "TEN", 1))
			a.edit("notes.txt", "my note\nits\n")
			a.ran("add", ".")
			a.ran("commit", "-qm", "all")
		}, want: "2 files changed by this session (committed)\nM a.txt +1 -1\nM notes.txt +1 -0"},
		"a dirty tree, the user's part committed": {dirty: map[string]string{"a.txt": mixed}, run: func(a *liveAgent) {
			a.git("commit", "-qam", "mine")
			a.edit("a.txt", strings.Replace(mixed, "ten", "TEN", 1))
		}, want: "1 file changed by this session (uncommitted)\nM a.txt +1 -1"},
		"a dirty tree, its user's edit undone by the session": {dirty: map[string]string{"a.txt": mixed}, run: func(a *liveAgent) { a.edit("a.txt", listBase) },
			want: "1 file changed by this session\nM a.txt +2 -2"},
		"a dirty tree, thrown away by the user": {dirty: map[string]string{"a.txt": mixed}, run: func(a *liveAgent) {
			a.edit("a.txt", strings.Replace(mixed, "ten", "TEN", 1))
			a.git("reset", "-q", "--hard")
		}, want: "1 file changed by this session\nM a.txt +2 -2 unsure"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := listRepo(t, nil)
			gitIn(t, root, "switch", "-q", "-c", "theirs")
			if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(strings.Replace(listBase, "ten", "THEIRS", 1)), 0o644); err != nil {
				t.Fatal(err)
			}
			gitIn(t, root, "commit", "-qam", "theirs")
			gitIn(t, root, "switch", "-q", "main")
			for p, text := range c.dirty {
				if err := os.WriteFile(filepath.Join(root, p), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			a := follow(t, root)
			a.start()
			c.run(a)
			cl, got := a.page()
			if got != c.want {
				t.Fatalf("the list:\n%s\nwant:\n%s", got, c.want)
			}
			for i, r := range cl.rows[:cl.own()] { // the diff counts the same, and rejects only what is known
				a.d.State().openChange(cl, i, a.fx)
				dv := waitReview(t, a.d, r.path)
				rv := cl.reviews[r.path]
				if dv.rev != cl.reviewRev() || !slices.Equal(rv.keys, dv.hunkKeys()) || dv.unsure != rv.unsure || dv.added != r.Added || dv.removed != r.Deleted {
					t.Fatalf("%s: the diff has +%d -%d, unsure %q, the list %+v", r.path, dv.added, dv.removed, dv.unsure, rv)
				}
				if text := frameText(a.d.Frame()); baseKnown(dv.unsure) != strings.Contains(text, "Before the session") && !dv.base.New {
					t.Fatalf("%s is compared with something else:\n%s", r.path, text)
				}
			}
			if len(cl.rows) == 0 {
				openReviewPage(t, a.d, a.root)
				wantIn(t, a.d, "The files it changed are as they were before the session.")
			}
		})
	}
}

// Committing is nothing new to review: marks stay, on the page and in a
// diff that is open, and the diff's tab stays the review.
func TestReviewMarksOutliveACommit(t *testing.T) {
	t.Parallel()
	for name, dirty := range map[string]map[string]string{"clean": nil, "dirty": {"a.txt": strings.Replace(listBase, "five", "MINE", 1)}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := follow(t, listRepo(t, dirty))
			a.start()
			a.edit("a.txt", strings.NewReplacer("two", "TWO", "ten", "TEN").Replace(readFile(t, a.root, "a.txt")))
			cl, _ := a.page()
			a.d.Send(nextKey)
			dv := waitReview(t, a.d, "a.txt")
			a.d.Send(acceptKey)
			rev := dv.rev
			a.ran("commit", "-qam", "work")
			a.d.State().reloadDiffBases(a.root, a.fx) // as the look at HEAD does
			waitFor(t, a.d, "the commit seen", func(*State) bool { return dv.committed && cl.work == workCommitted && !cl.symbolsReading })
			s := a.d.State()
			if s.shownDiff() != dv || cl.reviewRev() != rev || dv.unsure != "" || s.reviewLeft(cl) != "1 change left" {
				t.Fatalf("rev %q then %q, unsure %q, %s", rev, cl.reviewRev(), dv.unsure, s.reviewLeft(cl))
			}
			wantIn(t, a.d, "TEN")
			a.d.Send(acceptKey)
			if s.notice != "Every change is reviewed" {
				t.Fatalf("notice %q", s.notice)
			}
		})
	}
}

// Rejecting committed work changes the file alone, and says so; what is
// left is still known to be the session's.
func TestReviewRejectsCommittedWork(t *testing.T) {
	t.Parallel()
	for _, open := range []bool{false, true} {
		a := follow(t, listRepo(t, nil))
		a.start()
		a.edit("a.txt", strings.Replace(listEdit, "ten", "TEN", 1))
		a.ran("commit", "-qam", "work")
		if open {
			selectPath(t, a.d, "a.txt")
			a.d.Send(key(flatte.KeyEnter))
			a.d.Settle()
		}
		openReview(t, a.d, a.root)
		clickText(t, a.d, "TWO", 0, 0, flatte.MouseLeft, 1)
		clickText(t, a.d, "Reject", 0, 0, flatte.MouseLeft, 1)
		left := strings.Replace(listBase, "ten", "TEN", 1)
		waitFor(t, a.d, "the change rejected", func(*State) bool { return readFile(t, a.root, "a.txt") == left })
		if n := a.d.State().notice; n != "Rejected in a.txt; what is committed stays committed" {
			t.Fatalf("notice %q", n)
		}
		a.d.Settle()
		a.git("commit", "-qam", "without it")
		if _, got := a.page(); got != "1 file changed by this session (committed)\nM a.txt +1 -1" {
			t.Fatalf("open %v, after committing the rest:\n%s", open, got)
		}
		openReview(t, a.d, a.root)
		clickText(t, a.d, "Reject All", 0, 0, flatte.MouseLeft, 1)
		if alert := quitAlert(t, a.d); alert == nil || !strings.Contains(alert.Message, "What is committed stays") {
			t.Fatalf("asked %+v", alert)
		}
		a.d.Answer(flatte.DialogResult{Button: 0})
		waitFor(t, a.d, "the file put back", func(*State) bool { return readFile(t, a.root, "a.txt") == listBase })
		if _, got := a.page(); got != "No changes by this session" {
			t.Fatalf("after Reject All:\n%s", got)
		}
	}
}

// Two sessions in one checkout: each has its own files, and a file both
// changed is nobody's for sure.
func TestSessionListOfTwoSessions(t *testing.T) {
	t.Parallel()
	a := follow(t, listRepo(t, nil))
	b := &liveAgent{t: t, d: a.d, fx: a.fx, root: a.root, id: "b"}
	a.start()
	b.start()
	a.edit("a.txt", listEdit)
	b.edit("b.txt", listEdit)
	a.edit("c.txt", listEdit)
	b.edit("c.txt", strings.Replace(listEdit, "ten", "TEN", 1))
	b.ran("commit", "-qam", "all")
	if _, got := a.page(); got != "2 files changed by this session (committed)\nM a.txt +1 -1\nM c.txt +2 -2 unsure" {
		t.Fatalf("a's list:\n%s", got)
	}
	a.d.Resize(110, 40)
	wantIn(t, a.d, "unsure whose", "2 files changed (committed)")
	a.d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "b\x00" + a.root})
	waitFor(t, a.d, "b's list", func(s *State) bool {
		cl := s.shownChanges()
		return cl != nil && cl.agent == "b" && cl.loaded && cl.reviews != nil && !cl.symbolsReading
	})
	cl := a.d.State().shownChanges()
	if len(cl.rows) != 2 || cl.reviews["b.txt"].unsure != "" || cl.reviews["c.txt"].unsure == "" {
		t.Fatalf("b's list: %+v, c.txt %+v", cl.rows, cl.reviews["c.txt"])
	}
}

// A restart in the middle loses nothing, and an edit made meanwhile is not
// known.
func TestSessionListAfterARelaunch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := follow(t, listRepo(t, nil), stateAt(dir))
	a.start()
	a.edit("a.txt", listEdit)
	a.edit("b.txt", listEdit)
	a.ran("commit", "-qam", "work")
	a.d.Send(flatte.QuitRequest{})
	a.write("b.txt", strings.Replace(listEdit, "five", "WHO", 1))
	n := follow(t, a.root, stateAt(dir))
	waitFor(t, n.d, "the session kept", func(s *State) bool { return s.agents.sessions["a"] != nil })
	n.report("SessionStart", "source", "resume")
	n.edit("a.txt", strings.Replace(listEdit, "ten", "TEN", 1))
	n.edit("b.txt", strings.NewReplacer("five", "WHO", "ten", "TEN").Replace(listEdit))
	n.ran("commit", "-qam", "more")
	if _, got := n.page(); got != "2 files changed by this session (committed)\nM a.txt +2 -2\nM b.txt +3 -3 unsure" {
		t.Fatalf("the list:\n%s", got)
	}
}

// A session Penne did not see begin shows its commits since it was first
// seen, and says once that they may not all be its own. With nothing kept,
// the heading claims no more than what is not committed.
func TestSessionListUnseen(t *testing.T) {
	t.Parallel()
	a := follow(t, listRepo(t, nil))
	a.report("UserPromptSubmit")
	waitFor(t, a.d, "the snapshot", func(s *State) bool { _, ok, _ := s.localStore().Baseline("a", seenName); return ok })
	a.edit("a.txt", listEdit)
	a.edit("b.txt", listEdit)
	a.ran("commit", "-qam", "work")
	if _, got := a.page(); got != "2 files changed by this session (committed)\nM a.txt +1 -1 unsure\nM b.txt +1 -1 unsure" {
		t.Fatalf("the list:\n%s", got)
	}
	if text := strings.Join(strings.Fields(pageText(a.d)), " "); strings.Count(text, "Penne did not see this session begin") != 1 || strings.Contains(text, "unsure whose") {
		t.Fatalf("the page:\n%s", pageText(a.d))
	}
	a.d.State().openChange(a.d.State().shownChanges(), 0, a.fx)
	waitReview(t, a.d, "a.txt")
	wantIn(t, a.d, "Commit "+shortRev(gitOut(t, a.root, "rev-parse", "HEAD~1"))+" ↔ Working copy")

	none := follow(t, listRepo(t, nil), stateOff())
	none.start0()
	none.edit("a.txt", listEdit)
	if _, got := none.page(); got != "1 file changed by this session (uncommitted)\nM a.txt +1 -1 unsure" {
		t.Fatalf("nothing kept:\n%s", got)
	}
	none.ran("commit", "-qam", "work")
	none.d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + none.root})
	waitFor(t, none.d, "the list", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded && len(cl.rows) == 0 })
	if got := changesSummary(none.d.State().shownChanges()); got != "No uncommitted changes by this session" {
		t.Fatalf("heading %q", got)
	}
}

// start0 begins a session of which nothing is kept.
func (a *liveAgent) start0() { a.t.Helper(); a.report("SessionStart", "source", "startup") }

// A review's bar keeps its counts when there is no room for what it
// compares.
func TestReviewBarKeepsItsCounts(t *testing.T) {
	t.Parallel()
	d, _, _ := reviewing(t)
	for _, w := range []int{170, 130, 110, 98, 80, 64} {
		d.Resize(w, 40)
		d.Settle()
		if text := frameText(d.Frame()); !strings.Contains(text, "−2  +2") {
			t.Fatalf("%d columns:\n%s", w, text)
		}
	}
}

// reviewCommittedSnapshot is the design snapshot's page of a session that
// committed its work, one file of it changed by another hand too, and other
// files changed meanwhile.
func reviewCommittedSnapshot(t *testing.T) *State {
	t.Helper()
	a := follow(t, listRepo(t, nil))
	a.start()
	a.edit("a.txt", listEdit)
	a.edit("b.txt", listEdit)
	a.write("b.txt", strings.Replace(listEdit, "ten", "MINE", 1))
	a.edit("notes.txt", "made\n")
	a.ran("add", ".")
	a.ran("commit", "-qm", "work")
	a.shell("echo more >> c.txt; echo made > gen.txt")
	cl, _ := a.page()
	a.d.State().toggleMore(cl, a.fx)
	waitFor(t, a.d, "the other files read", func(*State) bool { return !cl.symbolsReading && len(cl.reviews) == 5 })
	return a.d.State()
}

// shell has the session's shell run a script in the checkout.
func (a *liveAgent) shell(script string) {
	a.t.Helper()
	in := map[string]any{"command": script}
	a.reportRun("PreToolUse", in)
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = a.root
	if out, err := cmd.CombinedOutput(); err != nil {
		a.t.Fatalf("%s: %v %s", script, err, out)
	}
	a.reportRun("PostToolUse", in)
}

func morePaths(cl *changeList) []string {
	var out []string
	for _, r := range cl.rows[cl.own():] {
		out = append(out, string(rune(r.Status))+" "+r.Path)
	}
	return out
}

// Files changed since the session began by anything but its file tools are
// listed apart, whether or not they are committed; those that were already
// changed then and have not moved, that git ignores, or that another
// session changed, are not.
func TestSessionListOfOtherFiles(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{
		"a.txt": listBase, "b.txt": listBase, "c.txt": listBase, "d.txt": listBase, "gone.txt": "gone\n", "back.txt": "x\n", ".gitignore": "out/\n",
	}, map[string]string{"c.txt": listEdit, "d.txt": listEdit, "back.txt": "mine\n", "notes.txt": "my note\n"})
	a := follow(t, root)
	b := &liveAgent{t: t, d: a.d, fx: a.fx, root: a.root, id: "b"}
	a.start()
	b.start()
	a.edit("a.txt", listEdit)
	b.edit("theirs.txt", "b's\n")
	a.shell("sed -i.bak s/ten/TEN/ b.txt d.txt && rm b.txt.bak d.txt.bak gone.txt && mkdir out && echo x > out/x && echo x > made.txt && git checkout -q back.txt && git init -q nested && echo x > nested/x")
	a.ran("add", "b.txt")
	a.ran("commit", "-qm", "work")
	cl, got := a.page()
	if got != "1 file changed by this session (uncommitted)\nM a.txt +1 -1\n5 more files changed since the session began" {
		t.Fatalf("the list:\n%s", got)
	}
	want := []string{"M b.txt", "M back.txt", "M d.txt", "D gone.txt", "A made.txt"}
	if got := morePaths(cl); !slices.Equal(got, want) {
		t.Fatalf("others: %v, want %v", got, want)
	}
	s := a.d.State()
	if got := s.reviewLeft(cl); got != "1 change left" {
		t.Fatalf("left %q", got)
	}
	if len(cl.reviews) != 1 {
		t.Fatalf("read before they are asked for: %v", cl.reviews)
	}

	// The keyboard opens the fold, which counts them, and closes it.
	a.d.Send(key(flatte.KeyEnd))
	a.d.Send(key(flatte.KeyRight))
	waitFor(t, a.d, "their changes read", func(*State) bool { return cl.moreOpen && !cl.symbolsReading && len(cl.reviews) == 6 })
	if got := s.reviewLeft(cl); got != "6 changes left" { // back.txt has none that git can show
		t.Fatalf("left %q", got)
	}
	wantIn(t, a.d, "made.txt", "5 more files changed since the session began")
	for i, r := range cl.rows {
		if !r.more {
			continue
		}
		s.openChange(cl, i, a.fx)
		dv := waitReview(t, a.d, r.path)
		if dv.unsure != unsureMore && dv.unsure != unsureDirty || dv.added != r.Added || dv.removed != r.Deleted || dv.rev != cl.reviewRev() {
			t.Fatalf("%s: unsure %q, +%d -%d, listed %+v", r.path, dv.unsure, dv.added, dv.removed, r)
		}
		was, _ := os.ReadFile(filepath.Join(a.root, r.Path))
		if len(dv.hunks()) > 0 && a.rejectAll() {
			t.Fatalf("%s: offered to reject it", r.path)
		}
		if now, _ := os.ReadFile(filepath.Join(a.root, r.Path)); !bytes.Equal(now, was) {
			t.Fatalf("%s changed", r.path)
		}
	}
	a.page()
	clickTarget(t, a.d, idChangesMore)
	if cl.moreOpen || s.reviewLeft(cl) != "1 change left" {
		t.Fatalf("closed: open %v, %s", cl.moreOpen, s.reviewLeft(cl))
	}
}

// Next Unreviewed Change comes to the other files last, says so, and lists
// them; until then the heading neither counts nor hides them.
func TestReviewWalkEndsWithOtherFiles(t *testing.T) {
	t.Parallel()
	a := follow(t, listRepo(t, nil))
	a.start()
	a.edit("c.txt", listEdit)
	a.shell("echo more >> a.txt; echo more >> b.txt")
	cl, _ := a.page()
	s := a.d.State()
	a.d.Send(nextKey)
	waitReview(t, a.d, "c.txt")
	s.acceptChanges(s.shownDiff(), true)
	if got := s.reviewLeft(cl); got != "All its edits reviewed" || cl.moreOpen {
		t.Fatalf("heading %q, open %v", got, cl.moreOpen)
	}
	a.d.Send(nextKey)
	waitReview(t, a.d, "a.txt")
	if !cl.moreOpen || !strings.HasPrefix(s.notice, "Next: files that changed since the session began") {
		t.Fatalf("open %v, notice %q", cl.moreOpen, s.notice)
	}
	waitFor(t, a.d, "them read", func(*State) bool { return !cl.symbolsReading && len(cl.reviews) == 3 })
	if got := s.reviewLeft(cl); got != "2 changes left" {
		t.Fatalf("left %q", got)
	}
	a.d.Send(acceptKey)
	waitReview(t, a.d, "b.txt")
	a.d.Send(acceptKey)
	if s.notice != "Every change is reviewed" || s.reviewLeft(cl) != "All reviewed" {
		t.Fatalf("notice %q, %s", s.notice, s.reviewLeft(cl))
	}
}

// Only what Penne saw begin has other files to tell; a session that used no
// file tool has them too; many are cut, and said to be.
func TestSessionListOfOtherFilesLimits(t *testing.T) {
	t.Parallel()
	a := follow(t, listRepo(t, nil))
	a.report("UserPromptSubmit")
	waitFor(t, a.d, "the snapshot", func(s *State) bool { _, ok, _ := s.localStore().Baseline("a", seenName); return ok })
	a.edit("a.txt", listEdit)
	a.shell("echo more >> b.txt")
	if cl, got := a.page(); cl.moreTotal != 0 {
		t.Fatalf("not seen beginning:\n%s", got)
	}

	a = follow(t, listRepo(t, nil))
	a.start()
	a.shell("i=0; while [ $i -lt 230 ]; do echo $i > n$i; i=$((i+1)); done")
	a.d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + a.root})
	waitFor(t, a.d, "the list", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded })
	cl := a.d.State().shownChanges()
	if cl.moreTotal != 230 || len(cl.rows) != maxMoreFiles || cl.moreTitle() != "230 files changed since the session began, first 200 listed" {
		t.Fatalf("%d, %d rows, %q", cl.moreTotal, len(cl.rows), cl.moreTitle())
	}
	wantIn(t, a.d, "No changes by this session's edits", "230 files changed since the session began")
}

// A submodule on another commit is listed, and says it cannot be compared.
func TestSessionListOfASubmodule(t *testing.T) {
	t.Parallel()
	sub, root := listRepo(t, nil), listRepo(t, nil)
	gitIn(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sub")
	gitIn(t, root, "commit", "-qm", "sub")
	a := follow(t, root)
	a.start()
	a.shell("echo dirty >> sub/a.txt")
	if cl, got := a.page(); cl.moreTotal != 0 {
		t.Fatalf("edited inside:\n%s", got)
	}
	a.shell("cd sub && git -c user.name=t -c user.email=t@t commit -qam x")
	a.page()
	cl := a.d.State().shownChanges()
	if got := morePaths(cl); !slices.Equal(got, []string{"M sub"}) {
		t.Fatalf("others: %v", got)
	}
	s := a.d.State()
	s.openChange(cl, 0, a.fx)
	waitFor(t, a.d, "its diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && !dv.loading })
	if err := s.shownDiff().err; err == nil || !strings.Contains(err.Error(), "sub is not a regular file in") {
		t.Fatalf("its diff: %v", err)
	}
}

// A file that also changed outside the session's edits says so, and Reject
// asks before it takes anything out; with the session's texts alone it does
// not.
func TestReviewRejectAsksOverOthersEdits(t *testing.T) {
	t.Parallel()
	const says = "Also changed outside the session's edits"
	pick := func(a *liveAgent) *diffView {
		t.Helper()
		clickText(t, a.d, "TWO", 0, 0, flatte.MouseLeft, 1)
		clickText(t, a.d, "Reject", 0, 0, flatte.MouseLeft, 1)
		return a.d.State().shownDiff()
	}
	a := follow(t, listRepo(t, nil))
	a.start()
	a.edit("a.txt", listEdit)
	a.write("a.txt", strings.Replace(listEdit, "nine", "MINE", 1)) // a formatter, or the user
	openReview(t, a.d, a.root)
	wantIn(t, a.d, says)
	pick(a)
	alert := quitAlert(t, a.d)
	if alert == nil || alert.Title != "Reject 1 change to a.txt?" || !strings.Contains(alert.Message, "Local History keeps") {
		t.Fatalf("asked %+v", alert)
	}
	a.d.Answer(flatte.DialogResult{Button: 1})
	if got := readFile(t, a.root, "a.txt"); !strings.Contains(got, "TWO") {
		t.Fatalf("rejected on Cancel: %q", got)
	}
	clickText(t, a.d, "Reject", 0, 0, flatte.MouseLeft, 1)
	a.d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, a.d, "the change rejected", func(*State) bool { return readFile(t, a.root, "a.txt") == strings.Replace(listBase, "nine", "MINE", 1) })

	// The session's texts alone, from disk and from an open buffer, twice.
	for _, open := range []bool{false, true} {
		a := follow(t, listRepo(t, nil))
		a.start()
		a.edit("a.txt", strings.Replace(listEdit, "ten", "TEN", 1))
		if open {
			selectPath(t, a.d, "a.txt")
			a.d.Send(key(flatte.KeyEnter))
			a.d.Settle()
		}
		openReview(t, a.d, a.root)
		if strings.Contains(frameText(a.d.Frame()), says) {
			t.Fatalf("open %v:\n%s", open, frameText(a.d.Frame()))
		}
		pick(a)
		if quitAlert(t, a.d) != nil {
			t.Fatalf("open %v: asked about the session's own text", open)
		}
		waitFor(t, a.d, "one left", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed && len(dv.hunks()) == 1 })
		clickText(t, a.d, "TEN", 0, 0, flatte.MouseLeft, 1)
		clickText(t, a.d, "Reject", 0, 0, flatte.MouseLeft, 1)
		if quitAlert(t, a.d) != nil {
			t.Fatalf("open %v: asked after a rejection of Penne's own", open)
		}
		waitFor(t, a.d, "all taken out", func(*State) bool { return readFile(t, a.root, "a.txt") == listBase })
	}

	// The open review follows: another hand's edit, seen by the disk's look;
	// then a further edit of the session's is told apart from it.
	b := follow(t, listRepo(t, nil))
	b.start()
	b.edit("a.txt", listEdit)
	dv := openReview(t, b.d, b.root)
	b.edit("a.txt", strings.Replace(listEdit, "ten", "TEN", 1))
	tick(b.d)
	waitFor(t, b.d, "the session's next edit", func(*State) bool { return dv.computed && len(dv.hunks()) == 2 && !dv.later })
	b.write("a.txt", strings.Replace(listEdit, "nine", "MINE", 1))
	tick(b.d)
	waitFor(t, b.d, "the other hand's", func(s *State) bool { return s.shownDiff().later })
	wantIn(t, b.d, says)
}
