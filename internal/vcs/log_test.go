package vcs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// readLog lists the whole log in batches of n, checking that only the
// last is Done.
func readLog(t *testing.T, dir string, f LogFilter, n int) ([]LogCommit, int) {
	t.Helper()
	var all []LogCommit
	batches, done := 0, false
	Log(context.Background(), dir, f, n, func(b LogBatch) {
		if done {
			t.Fatal("a batch after the last")
		}
		batches++
		if len(b.Commits) > n {
			t.Fatalf("a batch of %d, asked %d", len(b.Commits), n)
		}
		all = append(all, b.Commits...)
		done = b.Done
		if b.Err != nil {
			t.Fatal(b.Err)
		}
	})
	if !done {
		t.Fatal("no last batch")
	}
	return all, batches
}

func subjects(cs []LogCommit) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Summary)
	}
	return strings.Join(out, ",")
}

// datedCommit commits everything at a given time (author and committer).
func datedCommit(t *testing.T, dir, msg string, at time.Time) {
	t.Helper()
	stamp := at.Format(time.RFC3339)
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "--allow-empty", "-m", msg}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(testGitEnv(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// logRepo is base, then a feature branch merged back, then a tag:
//
//	merge (main, v1) ← feature ← base, and merge ← main-work ← base
func logRepo(t *testing.T) (string, func(...string)) {
	t.Helper()
	dir, run := branchRepo(t)
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	amend := exec.Command("git", "commit", "-q", "--amend", "--no-edit")
	amend.Dir, amend.Env = dir, append(testGitEnv(), "GIT_AUTHOR_DATE="+start.Format(time.RFC3339), "GIT_COMMITTER_DATE="+start.Format(time.RFC3339))
	if out, err := amend.CombinedOutput(); err != nil { // base first in time, as git's own order wants
		t.Fatalf("amend: %v %s", err, out)
	}
	run("switch", "-q", "-c", "feature")
	branchWrite(t, dir, "docs/f.txt", "feature\n")
	datedCommit(t, dir, "feature work", start.Add(time.Hour))
	run("switch", "-q", "main")
	branchWrite(t, dir, "a.txt", "main\n")
	datedCommit(t, dir, "main work", start.Add(2*time.Hour))
	cmd := exec.Command("git", "merge", "-q", "--no-ff", "-m", "merge feature", "feature")
	cmd.Dir, cmd.Env = dir, append(testGitEnv(), "GIT_AUTHOR_DATE="+start.Add(3*time.Hour).Format(time.RFC3339), "GIT_COMMITTER_DATE="+start.Add(3*time.Hour).Format(time.RFC3339))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("merge: %v %s", err, out)
	}
	run("tag", "v1")
	return dir, run
}

func TestLogStreamsBatchesInGraphOrder(t *testing.T) {
	t.Parallel()
	dir, _ := logRepo(t)
	commits, batches := readLog(t, dir, LogFilter{}, 2)
	if got := subjects(commits); got != "merge feature,main work,feature work,base" {
		t.Fatalf("order: %s", got)
	}
	if batches != 3 { // 2, 2, then the end
		t.Errorf("%d batches", batches)
	}
	m := commits[0]
	if len(m.Parents) != 2 || m.Parents[0] != commits[1].Hash || m.Parents[1] != commits[2].Hash {
		t.Errorf("merge parents %v", m.Parents)
	}
	want := []Ref{{Name: "main", Kind: RefBranch, Current: true}, {Name: "v1", Kind: RefTag}}
	if !slices.Equal(m.Refs, want) {
		t.Errorf("refs %+v", m.Refs)
	}
	if !slices.Equal(commits[2].Refs, []Ref{{Name: "feature", Kind: RefBranch}}) {
		t.Errorf("feature refs %+v", commits[2].Refs)
	}
	if m.Author != "Penne Test" || m.When.IsZero() || len(commits[3].Parents) != 0 {
		t.Errorf("fields %+v", m)
	}
	var g Graph
	var rows []string
	for _, c := range commits {
		rows = append(rows, g.Add(c.Hash, c.Parents).Text())
	}
	if got := strings.Join(rows, "\n"); got != "●─╮\n● │\n│ ●\n●─╯" {
		t.Errorf("graph:\n%s", got)
	}
}

func TestLogFilters(t *testing.T) {
	t.Parallel()
	dir, run := logRepo(t)
	run("switch", "-q", "feature")
	all, _ := readLog(t, dir, LogFilter{}, 100)
	hash := func(subject string) string {
		for _, c := range all {
			if c.Summary == subject {
				return c.Hash
			}
		}
		t.Fatalf("no %q", subject)
		return ""
	}
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		f    LogFilter
		want string
	}{
		{"current branch", LogFilter{Refs: []string{"HEAD"}}, "feature work,base"},
		{"a branch", LogFilter{Refs: []string{"main"}}, "merge feature,main work,feature work,base"},
		{"text, any case", LogFilter{Text: "WORK"}, "main work,feature work"},
		{"text is fixed", LogFilter{Text: "m.in"}, ""},
		{"hash prefix", LogFilter{Text: hash("main work")[:8]}, "main work"},
		{"author", LogFilter{Author: "penne TEST"}, "merge feature,main work,feature work,base"},
		{"nobody", LogFilter{Author: "someone else"}, ""},
		{"path", LogFilter{Path: "docs"}, "feature work"},
		{"since", LogFilter{Since: start.Add(90 * time.Minute)}, "merge feature,main work"},
		{"until", LogFilter{Since: start.Add(time.Minute), Until: start.Add(90 * time.Minute)}, "feature work"},
		{"the newest", LogFilter{Refs: []string{"main"}, Max: 2}, "merge feature,main work"},
	} {
		got, _ := readLog(t, dir, c.f, 100)
		if s := subjects(got); s != c.want {
			t.Errorf("%s: %q, want %q", c.name, s, c.want)
		}
	}
	// A path keeps the graph whole: parents are rewritten to commits listed.
	got, _ := readLog(t, dir, LogFilter{Path: "a.txt"}, 100)
	if subjects(got) != "merge feature,main work,base" && subjects(got) != "main work,base" {
		t.Fatalf("a.txt: %s", subjects(got))
	}
	listed := map[string]bool{}
	for _, c := range got {
		listed[c.Hash] = true
	}
	for _, c := range got {
		for _, p := range c.Parents {
			if !listed[p] {
				t.Errorf("%s has a parent not listed", c.Summary)
			}
		}
	}
	if !(LogFilter{Refs: []string{"x"}, Path: "p"}).Lines() || (LogFilter{Author: "a"}).Lines() {
		t.Error("Lines")
	}
}

func TestLogWithoutCommitsOrRepo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var last LogBatch
	Log(context.Background(), dir, LogFilter{}, 10, func(b LogBatch) { last = b })
	if !last.Done || !errors.Is(last.Err, ErrNoRepo) {
		t.Errorf("outside a repository: %+v", last)
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	got, _ := readLog(t, dir, LogFilter{}, 10)
	if len(got) != 0 {
		t.Error("an empty repository has no log")
	}
}

func TestLogStopsWhenCancelled(t *testing.T) {
	t.Parallel()
	dir, _ := logRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	var last LogBatch
	n := 0
	Log(ctx, dir, LogFilter{}, 1, func(b LogBatch) {
		n++
		cancel()
		last = b
	})
	if !last.Done || n > 4 {
		t.Errorf("%d batches, last %+v", n, last)
	}
}

func TestCommitChanges(t *testing.T) {
	t.Parallel()
	dir, _ := logRepo(t)
	all, _ := readLog(t, dir, LogFilter{}, 100)
	feature, base := all[2], all[3]
	cs, err := CommitChanges(context.Background(), dir, feature.Hash, feature.Parents[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(cs.Files) != 1 || cs.Files[0] != (Change{Path: "docs/f.txt", Status: Added, Added: 1}) || cs.Base != base.Hash {
		t.Errorf("feature: %+v", cs)
	}
	root, err := CommitChanges(context.Background(), dir, base.Hash, "")
	if err != nil || len(root.Files) != 1 || root.Files[0].Path != "a.txt" || root.Files[0].Status != Added {
		t.Errorf("root: %+v %v", root, err)
	}
	if _, err := CommitChanges(context.Background(), dir, "--evil", ""); err == nil {
		t.Error("an option as a commit")
	}
	authors, err := Authors(context.Background(), dir)
	if err != nil || !slices.Equal(authors, []string{"Penne Test"}) {
		t.Errorf("authors %v %v", authors, err)
	}
}

func TestLogActions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir, run := logRepo(t)
	all, _ := readLog(t, dir, LogFilter{}, 100)
	mainWork, feature := all[1], all[2]

	if err := CheckoutRevision(ctx, dir, feature.Hash); err != nil {
		t.Fatal(err)
	}
	if st, _ := Head(ctx, dir); !st.Detached {
		t.Errorf("checkout revision leaves HEAD detached: %+v", st)
	}
	if err := CreateBranch(ctx, dir, "from-here", mainWork.Hash); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, dir, "rev-parse", "HEAD"); strings.TrimSpace(got) != mainWork.Hash {
		t.Errorf("new branch at %s", got)
	}
	if err := CreateTag(ctx, dir, "v0", feature.Hash); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, dir, "rev-parse", "v0^{commit}"); strings.TrimSpace(got) != feature.Hash {
		t.Errorf("tag at %s", got)
	}
	for _, bad := range []string{"-x", "a b", ""} {
		if CreateTag(ctx, dir, bad, feature.Hash) == nil {
			t.Errorf("tag %q", bad)
		}
	}
	// A clean cherry-pick, then a clean revert of it.
	if err := CherryPick(ctx, dir, feature.Hash, false); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, dir, "log", "-1", "--format=%s"); strings.TrimSpace(got) != "feature work" {
		t.Errorf("cherry-picked %q", got)
	}
	if err := Revert(ctx, dir, strings.TrimSpace(branchRun(t, dir, "rev-parse", "HEAD")), false); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, dir, "log", "-1", "--format=%s"); !strings.HasPrefix(strings.TrimSpace(got), `Revert "feature work"`) {
		t.Errorf("reverted %q", got)
	}
	// A conflicting cherry-pick stops, is seen, and aborts.
	run("switch", "-q", "-c", "clash", feature.Parents[0])
	branchWrite(t, dir, "a.txt", "clash\n")
	run("commit", "-qam", "clash")
	err := CherryPick(ctx, dir, mainWork.Hash, false)
	var conflict *ConflictError
	if !errors.As(err, &conflict) || conflict.Operation != "cherry-pick" || conflict.Count != 1 {
		t.Fatalf("cherry-pick conflict: %v", err)
	}
	if st, _ := ListBranches(ctx, dir); st.Operation != "cherry-picking" {
		t.Errorf("operation %q", st.Operation)
	}
	if err := Abort(ctx, dir, "cherry-picking"); err != nil {
		t.Fatal(err)
	}
	if st, _ := ListBranches(ctx, dir); st.Operation != "" {
		t.Errorf("after abort %q", st.Operation)
	}
	// A conflicting revert likewise.
	branchWrite(t, dir, "a.txt", "clash again\n")
	run("commit", "-qam", "clash again")
	err = Revert(ctx, dir, strings.TrimSpace(branchRun(t, dir, "rev-parse", "HEAD~1")), false)
	if !errors.As(err, &conflict) || conflict.Operation != "revert" {
		t.Fatalf("revert conflict: %v", err)
	}
	if st, _ := ListBranches(ctx, dir); st.Operation != "reverting" {
		t.Errorf("operation %q", st.Operation)
	}
	if err := Abort(ctx, dir, "reverting"); err != nil {
		t.Fatal(err)
	}
	// A merge commit is picked as its change from its first parent.
	run("switch", "-q", "-c", "pick-merge", feature.Parents[0])
	if err := CherryPick(ctx, dir, all[0].Hash, true); err != nil {
		t.Fatal(err)
	}
	if got := readBranchFile(t, dir+"/docs/f.txt"); got != "feature\n" {
		t.Errorf("merge picked: %q", got)
	}
	if CherryPick(ctx, dir, "--abort", false) == nil || Revert(ctx, dir, "", false) == nil {
		t.Error("options as commits")
	}
}

func TestResetModes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		mode           ResetMode
		staged, worked string // git diff --cached / git diff, names only
		file           string // a.txt afterwards
	}{
		{ResetSoft, "a.txt", "", "main\n"},
		{ResetMixed, "", "a.txt", "main\n"},
		{ResetHard, "", "", "base\n"},
		{ResetKeep, "", "", "base\n"},
	} {
		dir, _ := logRepo(t)
		all, _ := readLog(t, dir, LogFilter{Refs: []string{"HEAD"}}, 100)
		base := all[len(all)-1]
		if err := Reset(ctx, dir, base.Hash, c.mode); err != nil {
			t.Fatalf("%s: %v", c.mode, err)
		}
		staged := strings.TrimSpace(branchRun(t, dir, "diff", "--cached", "--name-only", "--", "a.txt"))
		worked := strings.TrimSpace(branchRun(t, dir, "diff", "--name-only", "--", "a.txt"))
		if staged != c.staged || worked != c.worked || readBranchFile(t, dir+"/a.txt") != c.file {
			t.Errorf("%s: staged %q worked %q file %q", c.mode, staged, worked, readBranchFile(t, dir+"/a.txt"))
		}
		if head := strings.TrimSpace(branchRun(t, dir, "rev-parse", "HEAD")); head != base.Hash {
			t.Errorf("%s: HEAD at %s", c.mode, head)
		}
	}
	// Keep refuses to lose a local change where the commits changed the file.
	dir, _ := logRepo(t)
	all, _ := readLog(t, dir, LogFilter{Refs: []string{"HEAD"}}, 100)
	branchWrite(t, dir, "a.txt", "local\n")
	if err := Reset(ctx, dir, all[len(all)-1].Hash, ResetKeep); err == nil {
		t.Error("keep over a local change")
	}
	if readBranchFile(t, dir+"/a.txt") != "local\n" {
		t.Error("keep lost the change")
	}
	if Reset(ctx, dir, all[0].Hash, "merge") == nil {
		t.Error("an unknown mode")
	}
}

// The first rows of a long history come at once: git's own order prints
// as it walks. Set PENNE_LOG_REPO to a large repository to time it.
func TestLogFirstBatchIsFast(t *testing.T) {
	dir := os.Getenv("PENNE_LOG_REPO")
	if dir == "" {
		t.Skip("set PENNE_LOG_REPO to a large repository")
	}
	start := time.Now()
	var first time.Duration
	n := 0
	Log(context.Background(), dir, LogFilter{}, 1000, func(b LogBatch) {
		if first == 0 && len(b.Commits) > 0 {
			first = time.Since(start)
		}
		n += len(b.Commits)
	})
	t.Logf("%d commits: first batch after %v, all after %v", n, first, time.Since(start))
}
