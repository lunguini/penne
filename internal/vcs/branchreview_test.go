package vcs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func compared(t *testing.T, dir, ref, base string, work bool) BranchRange {
	t.Helper()
	r, err := CompareBranch(context.Background(), dir, ref, base, work)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func changedPaths(files []Change) string {
	var out []string
	for _, f := range files {
		out = append(out, string(rune(f.Status))+" "+f.Path)
	}
	return strings.Join(out, ", ")
}

func TestCompareBranchReadsWhatItHasSinceItLeft(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	run("switch", "-q", "-c", "topic")
	branchWrite(t, dir, "x/new file.txt", "one\n")
	run("add", ".")
	run("commit", "-q", "-m", "Add x\n\nBecause \x1f of y.\n\nTwo paragraphs.")
	branchWrite(t, dir, "a.txt", "topic\n")
	run("commit", "-qam", "wip")
	run("switch", "-q", "main")
	branchWrite(t, dir, "main.txt", "main\n")
	run("add", ".")
	run("commit", "-q", "-m", "on main")

	r := compared(t, dir, "refs/heads/topic", "", false)
	if got := changedPaths(r.Files); got != "M a.txt, A x/new file.txt" {
		t.Fatalf("files %s", got)
	}
	if r.Base != "refs/heads/main" || r.Current || r.Total != 2 || len(r.Commits) != 2 {
		t.Fatalf("%+v", r)
	}
	wip, add := r.Commits[0], r.Commits[1]
	if wip.Summary != "wip" || wip.Body != "" || !slices.Equal(wip.Files, []string{"a.txt"}) {
		t.Fatalf("%+v", wip)
	}
	if add.Summary != "Add x" || add.Body != "Because \x1f of y.\n\nTwo paragraphs." || !slices.Equal(add.Files, []string{"x/new file.txt"}) || add.Author != "Penne Test" || add.When.IsZero() {
		t.Fatalf("%+v", add)
	}
	// With main merged in, main's work is not the branch's, nor the merge's.
	run("switch", "-q", "topic")
	run("merge", "-q", "--no-edit", "main")
	r = compared(t, dir, "refs/heads/topic", "", false)
	if got := changedPaths(r.Files); got != "M a.txt, A x/new file.txt" || r.Total != 3 || !r.Commits[0].Merge || len(r.Commits[0].Files) != 0 {
		t.Fatalf("merged: %s, %+v", got, r.Commits)
	}
}

func TestCompareBranchTakesInTheWorkingTreeWhenAsked(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	run("switch", "-q", "-c", "topic")
	branchWrite(t, dir, "b.txt", "b\n")
	run("add", ".")
	run("commit", "-q", "-m", "b")
	branchWrite(t, dir, "a.txt", "changed\n")
	branchWrite(t, dir, "new.txt", "new\n")
	if r := compared(t, dir, "refs/heads/topic", "", false); changedPaths(r.Files) != "A b.txt" || r.Dirty != 2 || !r.Current {
		t.Fatalf("committed: %+v", r)
	}
	if r := compared(t, dir, "refs/heads/topic", "", true); changedPaths(r.Files) != "M a.txt, A b.txt, A new.txt" {
		t.Fatalf("with the working tree: %+v", r.Files)
	}
	if r := compared(t, dir, "refs/heads/main", "refs/heads/topic", true); len(r.Files) != 0 {
		t.Fatalf("a branch not checked out has no uncommitted work: %+v", r.Files)
	}
}

func TestCompareBranchChoosesTheMainBranch(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	if _, err := CompareBranch(context.Background(), dir, "refs/heads/main", "", false); !errors.Is(err, ErrNoTrunk) {
		t.Fatalf("main against itself: %v", err)
	}
	originOf(t, dir)
	run("switch", "-q", "-c", "topic")
	run("commit", "-q", "--allow-empty", "-m", "one")
	run("switch", "-q", "main")
	run("commit", "-q", "--allow-empty", "-m", "main goes on")
	run("push", "-q", "-u", "origin", "main", "topic")
	run("branch", "-D", "topic")
	if r := compared(t, dir, "refs/remotes/origin/topic", "", false); r.Base != "refs/heads/main" || r.Total != 1 {
		t.Fatalf("level: %+v", r)
	}
	run("reset", "-q", "--hard", "HEAD~1")
	if r := compared(t, dir, "refs/remotes/origin/topic", "", false); r.Base != "refs/remotes/origin/main" {
		t.Fatalf("the local main is behind: %s", r.Base)
	}
	run("commit", "-q", "--allow-empty", "-m", "elsewhere")
	if r := compared(t, dir, "refs/remotes/origin/topic", "", false); r.Base != "refs/heads/main" {
		t.Fatalf("they went apart: %s", r.Base)
	}
	run("checkout", "-q", "--orphan", "alone")
	run("commit", "-q", "--allow-empty", "-m", "root")
	if _, err := CompareBranch(context.Background(), dir, "refs/heads/alone", "", false); !errors.Is(err, ErrUnrelated) {
		t.Fatalf("unrelated: %v", err)
	}
	if _, err := CompareBranch(context.Background(), dir, "refs/heads/--gone", "", false); err == nil || err.Error() != "there is no branch --gone" {
		t.Fatalf("gone: %v", err)
	}
}

// looseObjects are the files of the repository's object store, but for the
// lock of git's own maintenance, which a commit starts in the background.
func looseObjects(t *testing.T, dir string) (out []string) {
	t.Helper()
	err := filepath.WalkDir(filepath.Join(dir, ".git", "objects"), func(p string, d os.DirEntry, err error) error {
		if os.IsNotExist(err) { // tidied away meanwhile
			return nil
		}
		if err == nil && !d.IsDir() && filepath.Ext(p) != ".lock" {
			out = append(out, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStandingSaysWhetherItMerges(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	run("switch", "-q", "-c", "topic")
	branchWrite(t, dir, "a.txt", "topic\n")
	run("commit", "-qam", "a")
	run("switch", "-q", "main")
	stands := func() BaseStanding {
		t.Helper()
		r := compared(t, dir, "refs/heads/topic", "", false)
		st, err := StandingOf(context.Background(), dir, r.Tip, r.BaseTip)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := stands(); st.Behind != 0 || st.Merge != MergeClean {
		t.Fatalf("nothing on main: %+v", st)
	}
	branchWrite(t, dir, "b.txt", "main\n")
	run("add", ".")
	run("commit", "-q", "-m", "b")
	st := stands()
	if st.Merge == MergeUnknown {
		t.Skip("this git has no merge-tree --write-tree")
	}
	if st.Behind != 1 || st.Merge != MergeClean {
		t.Fatalf("apart: %+v", st)
	}
	branchWrite(t, dir, "a.txt", "main\n")
	run("commit", "-qam", "a too")
	before := looseObjects(t, dir)
	if st := stands(); st.Behind != 2 || st.Merge != MergeConflicts || !slices.Equal(st.Conflicts, []string{"a.txt"}) {
		t.Fatalf("the same line: %+v", st)
	}
	for _, p := range looseObjects(t, dir) { // maintenance may take some away
		if !slices.Contains(before, p) {
			t.Fatalf("the repository was written to: %s", p)
		}
	}
	if len(before) == 0 {
		t.Fatal("no objects to compare with")
	}
}

func TestShowAtReadsAsShowDoes(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	files := map[string]string{"sp ace.txt": "a\nb", "x/empty": "", "crlf": "a\r\nb\r\n", "ünï": "u\n", "new\nline": "n\n"}
	for name, text := range files {
		branchWrite(t, dir, name, text)
	}
	run("add", ".")
	run("commit", "-q", "-m", "files")
	head := branchRun(t, dir, "rev-parse", "HEAD")
	run("update-index", "--add", "--cacheinfo", "160000,"+head+",sub")
	run("update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",away")
	run("commit", "-q", "-m", "submodules")
	top, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	// A folder of the commit is a link elsewhere in the working tree.
	if err := os.Rename(filepath.Join(dir, "x"), filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "x")); err != nil {
		t.Fatal(err)
	}
	batch, done := Batch(t.Context())
	defer done()
	for how, ctx := range map[string]context.Context{"batched": batch, "alone": t.Context()} {
		if got, err := ShowAt(ctx, top, "x/empty", "HEAD"); err != nil || got.New {
			t.Errorf("%s: a file under a link: %+v %v", how, got, err)
		}
	}
	for _, name := range []string{"sp ace.txt", "gone", "crlf", "ünï", "new\nline", "a.txt"} {
		got, err := ShowAt(batch, top, name, "HEAD")
		want, werr := Show(t.Context(), filepath.Join(dir, name), "HEAD")
		if err != nil || werr != nil || got.New != want.New || !slices.Equal(got.Lines, want.Lines) || got.CRLF != want.CRLF || got.FinalNewline != want.FinalNewline {
			t.Errorf("%q: %+v %v, want %+v %v", name, got, err, want, werr)
		}
	}
	for _, name := range []string{"sub", "away"} {
		if _, err := ShowAt(batch, top, name, "HEAD"); err == nil {
			t.Errorf("%s is no file, and was read", name)
		}
	}
	if got, err := ShowAt(batch, top, "a.txt", "HEAD"); err != nil || len(got.Lines) == 0 {
		t.Fatalf("after a submodule: %+v %v", got, err)
	}
}

func TestParsePullReadsWhatGHSays(t *testing.T) {
	t.Parallel()
	p, err := parsePull([]byte(`{"number":12,"title":"Retry","body":"Why","url":"https://example.test/12","author":{"login":"ana"},"state":"OPEN","isDraft":true,
		"baseRefName":"release","headRefOid":"abc","comments":[{},{}],"reviews":[{}],"statusCheckRollup":[
		{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"},
		{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"FAILURE"},
		{"__typename":"CheckRun","name":"e2e","status":"IN_PROGRESS","conclusion":""},
		{"__typename":"StatusContext","context":"ci/old","state":"SUCCESS"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []PullCheck{{"test", CheckPassed}, {"lint", CheckFailed}, {"e2e", CheckPending}, {"ci/old", CheckPassed}}
	if p.Number != 12 || p.Author != "ana" || !p.Draft || p.Base != "release" || p.Head != "abc" || p.Comments != 2 || p.Reviews != 1 || !slices.Equal(p.Checks, want) {
		t.Fatalf("%+v", p)
	}
	for said, want := range map[string]error{
		"no pull requests found for branch \"x\"":                         ErrNoPull,
		"To get started with GitHub CLI, please run:  gh auth login":      ErrSignedOut,
		"none of the git remotes point to a known GitHub host\nmore text": nil,
	} {
		err := pullError(t.Context(), errors.New("exit status 1"), said)
		if want != nil && !errors.Is(err, want) || want == nil && err.Error() != "none of the git remotes point to a known GitHub host" {
			t.Errorf("%q: %v", said, err)
		}
	}
}
