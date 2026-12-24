package vcs

import (
	"context"
	"errors"
	"path/filepath"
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
