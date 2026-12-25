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

const eightLines = "1\n2\n3\n4\n5\n6\n7\n8\n"

// forkedRepo is a repository on main whose branch feature changed a.txt's
// last line and "b é.txt", and has n.txt, which main has not.
func forkedRepo(t *testing.T) (string, func(...string)) {
	t.Helper()
	dir, run := branchRepo(t)
	branchWrite(t, dir, "a.txt", eightLines)
	branchWrite(t, dir, "b é.txt", "base\n")
	branchWrite(t, dir, "same.txt", "base\n")
	run("add", ".")
	run("commit", "-qm", "lines")
	run("switch", "-qc", "feature")
	branchWrite(t, dir, "a.txt", strings.Replace(eightLines, "8", "eight", 1))
	branchWrite(t, dir, "b é.txt", "theirs\n")
	branchWrite(t, dir, "n.txt", "theirs\n")
	run("add", ".")
	run("commit", "-qm", "feature")
	run("switch", "-q", "main")
	return dir, run
}

func stashCount(t *testing.T, dir string) int {
	t.Helper()
	list, err := Stashes(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func onBranch(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(branchRun(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
}

func TestGitSaysWhichFilesAreInTheWay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, work := range map[string]func(dir string) error{
		"switch": func(dir string) error { return Checkout(ctx, dir, "feature") },
		"merge":  func(dir string) error { return Merge(ctx, dir, "feature") },
	} {
		dir, _ := forkedRepo(t)
		branchWrite(t, dir, "a.txt", "mine\n")
		branchWrite(t, dir, "b é.txt", "mine\n")
		branchWrite(t, dir, "same.txt", "mine\n")
		branchWrite(t, dir, "n.txt", "mine\n")
		var refused *InTheWayError
		if err := work(dir); !errors.As(err, &refused) || !refused.Untracked || !slices.Equal(refused.Files, []string{"a.txt", "b é.txt", "n.txt"}) {
			t.Fatalf("%s: %+v, %v", name, refused, err)
		}
		ahead, err := InTheWay(ctx, dir, "refs/heads/feature", nil)
		if err != nil || !slices.Equal(ahead, refused.Files) {
			t.Fatalf("%s: forecast %q, %v", name, ahead, err)
		}
	}

	dir, _ := forkedRepo(t)
	branchWrite(t, dir, "same.txt", "mine\n")
	if ahead, err := InTheWay(ctx, dir, "refs/heads/feature", []string{"a.txt", "same.txt"}); err != nil || !slices.Equal(ahead, []string{"a.txt"}) {
		t.Fatalf("forecast with an unsaved file %q, %v", ahead, err)
	}
	var refused *InTheWayError
	if err := Rebase(ctx, dir, "feature"); !errors.As(err, &refused) || !slices.Equal(refused.Files, []string{"same.txt"}) {
		t.Fatalf("rebase: %+v, %v", refused, err)
	}
	refused = nil
	if err := Checkout(ctx, dir, "nowhere"); err == nil || errors.As(err, &refused) {
		t.Fatalf("another failure: %v", err)
	}
}

func TestOverStashBringsTheChangesBack(t *testing.T) {
	t.Parallel()
	dir, run := forkedRepo(t)
	ctx := context.Background()
	branchWrite(t, dir, "a.txt", strings.Replace(eightLines, "1", "one", 1))
	branchWrite(t, dir, "same.txt", "mine\n")
	run("add", "same.txt")
	branchWrite(t, dir, "new.txt", "mine\n")
	err := overStash(ctx, dir, "Switching to feature", false, func(ctx context.Context) error {
		// Another working tree stashes meanwhile: the list is shared.
		other := filepath.Join(t.TempDir(), "other")
		run("worktree", "add", "-q", "--detach", other)
		branchWrite(t, other, "a.txt", "others\n")
		if _, err := StashSave(ctx, other, "theirs", false); err != nil {
			t.Error(err)
		}
		return Checkout(ctx, dir, "feature")
	})
	if err != nil || onBranch(t, dir) != "feature" {
		t.Fatalf("on %s: %v", onBranch(t, dir), err)
	}
	if got := readBranchFile(t, filepath.Join(dir, "a.txt")); got != "one\n2\n3\n4\n5\n6\n7\neight\n" {
		t.Fatalf("a.txt %q", got)
	}
	if got := areas(t, dir); got != "a.txt unstaged M, same.txt staged M, new.txt untracked A" {
		t.Fatalf("after: %s", got)
	}
	if list, _ := Stashes(ctx, dir); len(list) != 1 || !strings.Contains(list[0].Message, "theirs") {
		t.Fatalf("stashes %+v", list)
	}
}

func TestOverStashNeverLosesTheChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	to := func(dir string) func(context.Context) error {
		return func(ctx context.Context) error { return Checkout(ctx, dir, "feature") }
	}
	var kept *StashKeptError

	t.Run("stash fails", func(t *testing.T) {
		dir, _ := forkedRepo(t)
		branchWrite(t, dir, "a.txt", "mine\n")
		lock := filepath.Join(dir, ".git", "index.lock")
		branchWrite(t, dir, ".git/index.lock", "")
		err := overStash(ctx, dir, "s", false, func(context.Context) error { t.Error("worked over a stash not made"); return nil })
		if err == nil || errors.As(err, &kept) || readBranchFile(t, filepath.Join(dir, "a.txt")) != "mine\n" {
			t.Fatalf("%v", err)
		}
		if err := os.Remove(lock); err != nil {
			t.Fatal(err)
		}
		if n := stashCount(t, dir); n != 0 {
			t.Fatalf("%d stashes", n)
		}
	})
	t.Run("work fails", func(t *testing.T) {
		dir, _ := forkedRepo(t)
		branchWrite(t, dir, "a.txt", "mine\n")
		cancelled, cancel := context.WithCancel(ctx)
		err := overStash(cancelled, dir, "s", false, func(context.Context) error { cancel(); return errors.New("no") })
		if err == nil || err.Error() != "no" || readBranchFile(t, filepath.Join(dir, "a.txt")) != "mine\n" || stashCount(t, dir) != 0 {
			t.Fatalf("%v, %d stashes", err, stashCount(t, dir))
		}
	})
	t.Run("work and the way back fail", func(t *testing.T) {
		dir, _ := forkedRepo(t)
		branchWrite(t, dir, "a.txt", "mine\n")
		err := overStash(ctx, dir, "s", false, func(context.Context) error {
			branchWrite(t, dir, "a.txt", "somebody else\n")
			return errors.New("no")
		})
		if !errors.As(err, &kept) || kept.Done || err.Error() != "no; your changes are in the stash" || stashCount(t, dir) != 1 {
			t.Fatalf("%v, %d stashes", err, stashCount(t, dir))
		}
	})
	t.Run("changes conflict", func(t *testing.T) {
		dir, _ := forkedRepo(t)
		branchWrite(t, dir, "b é.txt", "mine\n")
		err := overStash(ctx, dir, "s", false, to(dir))
		var conflict *ConflictError
		if !errors.As(err, &kept) || !kept.Done || !errors.As(err, &conflict) || onBranch(t, dir) != "feature" || stashCount(t, dir) != 1 {
			t.Fatalf("%v, %d stashes", err, stashCount(t, dir))
		}
	})
	t.Run("untracked file there", func(t *testing.T) {
		dir, _ := forkedRepo(t)
		branchWrite(t, dir, "n.txt", "mine\n")
		branchWrite(t, dir, "same.txt", "mine\n")
		err := overStash(ctx, dir, "s", true, to(dir))
		if !errors.As(err, &kept) || !kept.Done || err.Error() != "n.txt is there already; your changes are in the stash" || stashCount(t, dir) != 1 {
			t.Fatalf("%v, %d stashes", err, stashCount(t, dir))
		}
		if got := readBranchFile(t, filepath.Join(dir, "same.txt")); got != "mine\n" {
			t.Fatalf("same.txt %q", got)
		}
	})
	t.Run("work conflicts", func(t *testing.T) {
		dir, run := forkedRepo(t)
		branchWrite(t, dir, "b é.txt", "ours\n")
		run("commit", "-qam", "ours")
		branchWrite(t, dir, "a.txt", "mine\n")
		err := overStash(ctx, dir, "s", false, func(ctx context.Context) error { return Merge(ctx, dir, "feature") })
		if !errors.As(err, &kept) || kept.Done || stashCount(t, dir) != 1 {
			t.Fatalf("%v, %d stashes", err, stashCount(t, dir))
		}
	})
}

func TestOverStashOnlyWhereGitRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	merge := func(dir string) func(context.Context) error {
		return func(ctx context.Context) error { return Merge(ctx, dir, "feature") }
	}
	dir, _ := forkedRepo(t)
	branchWrite(t, dir, "same.txt", "mine\n")
	if err := OverStash(ctx, dir, "s", merge(dir)); err != nil {
		t.Fatal(err)
	}
	if log := branchRun(t, dir, "reflog", "--all", "--format=%gs"); strings.Contains(log, ": s") {
		t.Fatalf("stashed for nothing: %s", log)
	}

	// Staged changes and an untracked file: git names one kind at a time.
	dir, run := forkedRepo(t)
	branchWrite(t, dir, "x.txt", "ours\n")
	run("add", ".")
	run("commit", "-qm", "ours")
	branchWrite(t, dir, "a.txt", strings.Replace(eightLines, "1", "one", 1))
	run("add", "a.txt")
	branchWrite(t, dir, "n.txt", "mine\n")
	var kept *StashKeptError
	err := OverStash(ctx, dir, "s", merge(dir))
	if !errors.As(err, &kept) || !kept.Done || stashCount(t, dir) != 1 {
		t.Fatalf("%v, %d stashes", err, stashCount(t, dir))
	}
	if got := readBranchFile(t, filepath.Join(dir, "a.txt")); got != "one\n2\n3\n4\n5\n6\n7\neight\n" {
		t.Fatalf("a.txt %q", got)
	}
}
