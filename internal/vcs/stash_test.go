package vcs

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestStashes(t *testing.T) {
	t.Parallel()
	dir, _ := branchRepo(t)
	ctx := context.Background()
	branchWrite(t, dir, "a.txt", "changed\n")
	branchWrite(t, dir, "n.txt", "new\n")
	if stashed, err := StashSave(ctx, dir, "Half done\nmore", true); err != nil || !stashed {
		t.Fatal(err)
	}
	if got := areas(t, dir); got != "" {
		t.Fatalf("after stashing: %s", got)
	}
	list, err := Stashes(ctx, dir)
	if err != nil || len(list) != 1 || list[0].Ref != "stash@{0}" || !strings.Contains(list[0].Message, "Half done more") || list[0].When.IsZero() {
		t.Fatalf("stashes %+v, %v", list, err)
	}
	if err := StashApply(ctx, dir, "stash@{0}", false); err != nil {
		t.Fatal(err)
	}
	if got := areas(t, dir); got != "a.txt unstaged M, n.txt untracked A" {
		t.Fatalf("after apply: %s", got)
	}
	if list, _ := Stashes(ctx, dir); len(list) != 1 {
		t.Fatal("apply dropped the stash")
	}
	if err := StashDrop(ctx, dir, "stash@{0}"); err != nil {
		t.Fatal(err)
	}
	if list, _ := Stashes(ctx, dir); len(list) != 0 {
		t.Fatal("drop kept the stash")
	}
	if err := StashDrop(ctx, dir, "stash@{x}; rm"); err == nil {
		t.Fatal("a bad ref was passed on")
	}
}

func TestStashPopConflict(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	ctx := context.Background()
	branchWrite(t, dir, "a.txt", "stashed\n")
	if stashed, err := StashSave(ctx, dir, "", false); err != nil || !stashed {
		t.Fatal(err)
	}
	branchWrite(t, dir, "a.txt", "committed\n")
	run("commit", "-qam", "meanwhile")
	err := StashApply(ctx, dir, "stash@{0}", true)
	var conflict *ConflictError
	if !errors.As(err, &conflict) || conflict.Count != 1 {
		t.Fatalf("pop over a change = %v", err)
	}
	if list, _ := Stashes(ctx, dir); len(list) != 1 {
		t.Fatal("a pop that conflicted dropped its stash")
	}
	if got := readBranchFile(t, filepath.Join(dir, "a.txt")); !strings.Contains(got, "<<<<<<<") {
		t.Fatalf("no markers: %q", got)
	}
}

func TestMergeMessageAndContinueRebase(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	ctx := context.Background()
	run("checkout", "-q", "-b", "feature")
	branchWrite(t, dir, "a.txt", "feature\n")
	run("commit", "-qam", "feature change")
	run("checkout", "-q", "main")
	branchWrite(t, dir, "a.txt", "main\n")
	run("commit", "-qam", "main change")
	var conflict *ConflictError
	if err := Merge(ctx, dir, "feature"); !errors.As(err, &conflict) {
		t.Fatalf("merge = %v", err)
	}
	if msg := MergeMessage(ctx, dir); !strings.HasPrefix(msg, "Merge branch ") || strings.Contains(msg, "#") {
		t.Fatalf("merge message %q", msg)
	}
	if err := Abort(ctx, dir, "merging"); err != nil {
		t.Fatal(err)
	}
	// A rebase: resolved and staged, it goes on to the end.
	if err := Rebase(ctx, dir, "feature"); !errors.As(err, &conflict) {
		t.Fatalf("rebase = %v", err)
	}
	branchWrite(t, dir, "a.txt", "both\n")
	if err := Stage(ctx, dir, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := ContinueRebase(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, dir, "log", "-1", "--format=%s"); got != "main change" {
		t.Fatalf("last commit after the rebase %q", got)
	}
}
