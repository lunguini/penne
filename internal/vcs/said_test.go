package vcs

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/testgit"
)

func TestWhyIsTheLineThatSaysWhy(t *testing.T) {
	for _, c := range []struct{ said, want string }{
		{"To /tmp/origin.git\n ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs", "! [rejected] main -> main (fetch first)"},
		{"git@host: Permission denied (publickey).\nfatal: Could not read from remote repository.\n", "fatal: Could not read from remote repository."},
		{"remote: no\nerror: failed to push some refs to 'https://me:s3cret@host/x.git'", "error: failed to push some refs to 'https://host/x.git'"},
		{"There is no tracking information for the current branch.\nPlease specify which branch.", "There is no tracking information for the current branch."},
		{"", ""},
	} {
		if got := Why(c.said); got != c.want {
			t.Errorf("Why(%q) = %q, want %q", c.said, got, c.want)
		}
	}
}

func TestPushPullAndFetchSayWhatMoved(t *testing.T) {
	ctx := context.Background()
	dir, run := branchRepo(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	testgit.Run(t, "", "init", "--bare", "-q", "-b", "main", remote)
	run("remote", "add", "origin", remote)
	got, err := Push(ctx, dir, "origin", "main", "main", true)
	if err != nil || !got.New || got.Commits != 1 {
		t.Fatalf("first push = %+v, %v", got, err)
	}
	if got, err = Push(ctx, dir, "origin", "main", "main", false); err != nil || got != (Pushed{}) {
		t.Fatalf("push with nothing to send = %+v, %v", got, err)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	testgit.Run(t, "", "clone", "-q", remote, clone)
	for _, name := range []string{"one", "two"} {
		branchWrite(t, dir, name, name)
		run("add", name)
		run("commit", "-qm", name)
	}
	if got, err = Push(ctx, dir, "origin", "main", "main", false); err != nil || got.New || got.Commits != 2 {
		t.Fatalf("push of two = %+v, %v", got, err)
	}

	fetched, err := Fetch(ctx, clone)
	if want := (Fetched{Branch: "origin/main", Commits: 2}); err != nil || fetched != want {
		t.Fatalf("fetch = %+v, %v, want %+v", fetched, err, want)
	}
	if fetched, err = Fetch(ctx, clone); err != nil || fetched != (Fetched{}) {
		t.Fatalf("second fetch = %+v, %v", fetched, err)
	}
	pulled, err := Pull(ctx, clone)
	if want := (Pulled{From: "origin/main", Commits: 2}); err != nil || pulled != want {
		t.Fatalf("pull = %+v, %v, want %+v", pulled, err, want)
	}
	if pulled, err = Pull(ctx, clone); err != nil || pulled.Commits != 0 {
		t.Fatalf("second pull = %+v, %v", pulled, err)
	}

	// The clone commits and pushes; this one is refused until it pulls.
	testgit.Run(t, clone, "commit", "-q", "--allow-empty", "-m", "theirs")
	testgit.Run(t, clone, "push", "-q", "origin", "main")
	testgit.Run(t, clone, "push", "-q", "origin", "main:side")
	run("commit", "-q", "--allow-empty", "-m", "mine")
	var rejected *RejectedError
	if _, err = Push(ctx, dir, "origin", "main", "main", false); !errors.As(err, &rejected) || rejected.Upstream != "origin/main" {
		t.Fatalf("push behind = %v, want a rejection", err)
	}
	if fetched, err = Fetch(ctx, dir); err != nil || fetched != (Fetched{Branch: "origin/main", Commits: 1, Others: 1}) {
		t.Fatalf("fetch of two branches = %+v, %v", fetched, err)
	}
	// Known to be behind now, it is refused the same way.
	if _, err = Push(ctx, dir, "origin", "main", "main", false); !errors.As(err, &rejected) {
		t.Fatalf("push behind, known = %v", err)
	}
}

func TestPullFollowsTheBranchsOwnRebase(t *testing.T) {
	t.Parallel()
	dir, clone := pullRepos(t)
	branchRun(t, dir, "config", "branch.main.rebase", "true")
	branchRun(t, clone, "commit", "-q", "--allow-empty", "-m", "theirs")
	branchRun(t, clone, "push", "-q", "origin", "main")
	branchWrite(t, dir, "l.txt", "l\n")
	branchRun(t, dir, "add", "l.txt")
	branchRun(t, dir, "commit", "-qm", "mine")
	if _, err := Pull(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if merges := branchRun(t, dir, "rev-list", "--count", "--merges", "HEAD"); merges != "0" {
		t.Fatalf("%s merge commits: a branch set to rebase was merged", merges)
	}
}

// Merge and rebase give git the branches' names: that is what stays in the
// message and heads the conflict's columns.
func TestMergeNamesTheBranch(t *testing.T) {
	ctx := context.Background()
	for _, tagged := range []bool{false, true} {
		dir, run := branchRepo(t)
		run("switch", "-q", "-c", "topic")
		branchWrite(t, dir, "a.txt", "topic\n")
		run("commit", "-qam", "topic")
		run("switch", "-q", "main")
		if tagged { // "topic" now also means the tag
			run("tag", "topic", "main")
		}
		branchWrite(t, dir, "a.txt", "main\n")
		run("commit", "-qam", "main")
		run("switch", "-q", "-c", "work")
		var conflict *ConflictError
		err := Merge(ctx, dir, "refs/heads/topic")
		if !errors.As(err, &conflict) || err.Error() != "Merge stopped: 1 conflict" {
			t.Fatalf("Merge = %v", err)
		}
		message, _, _ := strings.Cut(readBranchFile(t, filepath.Join(dir, ".git", "MERGE_MSG")), "\n")
		if !strings.HasPrefix(message, "Merge branch 'topic'") {
			t.Fatalf("tagged %v: message %q", tagged, message)
		}
		if !tagged && !strings.Contains(readBranchFile(t, filepath.Join(dir, "a.txt")), ">>>>>>> topic\n") {
			t.Fatalf("markers:\n%s", readBranchFile(t, filepath.Join(dir, "a.txt")))
		}
	}
}

// A branch no remote has had says so, with its commits that are on none.
func TestBranchNeverPushed(t *testing.T) {
	ctx := context.Background()
	dir, run := branchRepo(t)
	find := func(name string) Branch {
		t.Helper()
		state, err := ListBranches(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		return branchNamed(t, state.Local, name)
	}
	if find("main").Unpushed {
		t.Fatal("with no remote there is nowhere to push")
	}
	remote := filepath.Join(t.TempDir(), "origin.git")
	testgit.Run(t, "", "init", "--bare", "-q", remote)
	run("remote", "add", "origin", remote)
	run("push", "-q", "origin", "main") // pushed, with no upstream set
	run("switch", "-q", "-c", "topic")
	run("commit", "-q", "--allow-empty", "-m", "one")
	run("commit", "-q", "--allow-empty", "-m", "two")
	if find("main").Unpushed || !find("topic").Unpushed {
		t.Fatalf("main %v topic %v", find("main").Unpushed, find("topic").Unpushed)
	}
	if counted := CountUnpushed(ctx, dir, []Branch{find("topic")}); len(counted) != 1 || counted[0].Ahead != 2 {
		t.Fatalf("counted %+v", counted)
	}
	out, err := ToPush(ctx, dir, "topic", "origin", "topic")
	if err != nil || !out.New || out.Total != 2 || strings.Join(out.Subjects, ",") != "two,one" {
		t.Fatalf("ToPush = %+v, %v", out, err)
	}
	if out, err = ToPush(ctx, dir, "main", "origin", "main"); err != nil || out.New || out.Total != 0 {
		t.Fatalf("ToPush of a pushed main = %+v, %v", out, err)
	}
}

// Update moves a branch nothing has checked out forward, and only that.
func TestUpdateMovesABranchOnlyForward(t *testing.T) {
	ctx := context.Background()
	dir, clone := pullRepos(t)
	branchRun(t, dir, "switch", "-q", "-c", "work")
	push := func(subject string) {
		t.Helper()
		branchRun(t, clone, "commit", "-q", "--allow-empty", "-m", subject)
		branchRun(t, clone, "push", "-q", "origin", "main")
	}
	push("one")
	push("two")
	if n, err := Update(ctx, dir, "main"); err != nil || n != 2 {
		t.Fatalf("Update = %d, %v", n, err)
	}
	if got, want := branchRun(t, dir, "rev-parse", "main"), branchRun(t, clone, "rev-parse", "main"); got != want {
		t.Fatalf("main %s, theirs %s", got, want)
	}
	if n, err := Update(ctx, dir, "main"); err != nil || n != 0 {
		t.Fatalf("Update again = %d, %v", n, err)
	}
	// Commits of its own, none of the remote's: nothing to bring.
	mine := branchRun(t, dir, "commit-tree", "-p", "main", "-m", "mine", "main^{tree}")
	branchRun(t, dir, "update-ref", "refs/heads/main", mine)
	if n, err := Update(ctx, dir, "main"); err != nil || n != 0 {
		t.Fatalf("Update when ahead = %d, %v", n, err)
	}
	push("three")
	var diverged *DivergedError
	if _, err := Update(ctx, dir, "main"); !errors.As(err, &diverged) || err.Error() != "main and origin/main have diverged" {
		t.Fatalf("Update when diverged = %v", err)
	}
	if got := branchRun(t, dir, "rev-parse", "main"); got != mine {
		t.Fatalf("main moved to %s", got)
	}
}
