package vcs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorkListsEachArea(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	branchWrite(t, dir, "b.txt", "b\n")
	run("add", "b.txt")
	run("commit", "-qm", "b")
	branchWrite(t, dir, "a.txt", "staged\n")
	run("add", "a.txt")
	branchWrite(t, dir, "a.txt", "staged then changed\n")
	if err := os.Remove(filepath.Join(dir, "b.txt")); err != nil {
		t.Fatal(err)
	}
	branchWrite(t, dir, "new/c.txt", "c\n")
	w, err := Work(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Path: "a.txt", Area: Staged, Status: Modified},
		{Path: "a.txt", Area: Unstaged, Status: Modified},
		{Path: "b.txt", Area: Unstaged, Status: Deleted},
		{Path: "new/c.txt", Area: Untracked, Status: Added},
	}
	if !slices.Equal(w.Entries, want) {
		t.Fatalf("entries = %+v, want %+v", w.Entries, want)
	}
}

func TestStageUnstageAndCommit(t *testing.T) {
	t.Parallel()
	dir, _ := branchRepo(t)
	ctx := context.Background()
	branchWrite(t, dir, "a.txt", "changed\n")
	branchWrite(t, dir, "n.txt", "new\n")
	if err := Stage(ctx, dir, "a.txt", "n.txt"); err != nil {
		t.Fatal(err)
	}
	if got := areas(t, dir); got != "a.txt staged M, n.txt staged A" {
		t.Fatalf("after stage: %s", got)
	}
	if err := Unstage(ctx, dir, "n.txt"); err != nil {
		t.Fatal(err)
	}
	if got := areas(t, dir); got != "a.txt staged M, n.txt untracked A" {
		t.Fatalf("after unstage: %s", got)
	}
	if err := Commit(ctx, dir, "  \n", false); err == nil {
		t.Fatal("an empty message committed")
	}
	if err := Commit(ctx, dir, "Change a\n\nWhy it changed.", false); err != nil {
		t.Fatal(err)
	}
	msgs, err := Messages(ctx, dir, 5)
	if err != nil || len(msgs) != 2 || msgs[0] != "Change a\n\nWhy it changed." || msgs[1] != "base" {
		t.Fatalf("Messages = %q, %v", msgs, err)
	}
	if got := areas(t, dir); got != "n.txt untracked A" {
		t.Fatalf("after commit: %s", got)
	}
	// Amending takes what is staged into the last commit, with a new message.
	if err := Stage(ctx, dir, "n.txt"); err != nil {
		t.Fatal(err)
	}
	if err := Commit(ctx, dir, "Change a, add n", true); err != nil {
		t.Fatal(err)
	}
	msgs, _ = Messages(ctx, dir, 5)
	if len(msgs) != 2 || msgs[0] != "Change a, add n" {
		t.Fatalf("after amend: %q", msgs)
	}
	if got := branchRun(t, dir, "show", "--name-only", "--format=", "HEAD"); strings.Fields(got)[1] != "n.txt" {
		t.Fatalf("amended commit's files: %q", got)
	}
}

func TestStageWithoutCommits(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	branchRun(t, dir, "init", "-q", "-b", "main")
	branchWrite(t, dir, "a.txt", "a\n")
	ctx := context.Background()
	if msgs, err := Messages(ctx, dir, 3); err != nil || msgs != nil {
		t.Fatalf("Messages before a commit = %q, %v", msgs, err)
	}
	if err := Stage(ctx, dir, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := Unstage(ctx, dir, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if got := areas(t, dir); got != "a.txt untracked A" {
		t.Fatalf("after unstage with no HEAD: %s", got)
	}
}

func TestSetIndexStagesGivenContent(t *testing.T) {
	t.Parallel()
	dir, _ := branchRepo(t)
	ctx := context.Background()
	branchWrite(t, dir, "a.txt", "one\ntwo\n")
	if err := SetIndex(ctx, dir, "a.txt", []byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, dir, "show", ":a.txt"); got != "one" {
		t.Fatalf("index = %q", got)
	}
	if got := areas(t, dir); got != "a.txt staged M, a.txt unstaged M" {
		t.Fatalf("areas: %s", got)
	}
	// A file new to the index takes the working file's mode.
	branchWrite(t, dir, "run.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SetIndex(ctx, dir, "run.sh", []byte("#!/bin/sh\n")); err != nil {
		t.Fatal(err)
	}
	if got := branchRun(t, dir, "ls-files", "-s", "run.sh"); !strings.HasPrefix(got, "100755 ") {
		t.Fatalf("mode = %q", got)
	}
}

func TestPullFollowsConfig(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, rebase string
		op           string
	}{{"merge", "", "merge"}, {"rebase", "true", "rebase"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, clone := pullRepos(t)
			if tc.rebase != "" {
				branchRun(t, dir, "config", "pull.rebase", tc.rebase)
			}
			branchWrite(t, dir, "a.txt", "local\n")
			branchRun(t, dir, "commit", "-qam", "local")
			branchWrite(t, clone, "a.txt", "remote\n")
			branchRun(t, clone, "commit", "-qam", "remote")
			branchRun(t, clone, "push", "-q", "origin", "main")
			err := Pull(context.Background(), dir)
			var conflict *ConflictError
			if !errors.As(err, &conflict) || conflict.Operation != tc.op || conflict.Count != 1 {
				t.Fatalf("Pull = %v, want a %s conflict", err, tc.op)
			}
		})
	}
	t.Run("divergent without conflict merges", func(t *testing.T) {
		t.Parallel()
		dir, clone := pullRepos(t)
		branchWrite(t, dir, "l.txt", "l\n")
		branchRun(t, dir, "add", "l.txt")
		branchRun(t, dir, "commit", "-qm", "local")
		branchWrite(t, clone, "r.txt", "r\n")
		branchRun(t, clone, "add", "r.txt")
		branchRun(t, clone, "commit", "-qm", "remote")
		branchRun(t, clone, "push", "-q", "origin", "main")
		if err := Pull(context.Background(), dir); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "r.txt")); err != nil {
			t.Fatal("the remote's file did not arrive")
		}
	})
}

// pullRepos is a repository whose main tracks a bare remote, and another
// clone of that remote to push from.
func pullRepos(t *testing.T) (dir, clone string) {
	t.Helper()
	dir, run := branchRepo(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	branchRun(t, t.TempDir(), "init", "--bare", "-q", remote)
	run("remote", "add", "origin", remote)
	run("push", "-q", "-u", "origin", "main")
	clone = filepath.Join(t.TempDir(), "clone")
	branchRun(t, t.TempDir(), "clone", "-q", "-b", "main", remote, clone)
	return dir, clone
}

func TestJoinLines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		lines       []string
		crlf, final bool
		want        string
	}{
		{[]string{"a", "b"}, false, true, "a\nb\n"},
		{[]string{"a", "b"}, true, false, "a\r\nb"},
		{nil, false, true, ""},
	} {
		if got := string(JoinLines(tc.lines, tc.crlf, tc.final)); got != tc.want {
			t.Errorf("JoinLines(%q, %v, %v) = %q, want %q", tc.lines, tc.crlf, tc.final, got, tc.want)
		}
	}
}

// areas is the working tree's entries as "path area status", joined.
func areas(t *testing.T, dir string) string {
	t.Helper()
	w, err := Work(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[Area]string{Staged: "staged", Unstaged: "unstaged", Untracked: "untracked", Conflicted: "conflicted"}
	var out []string
	for _, e := range w.Entries {
		out = append(out, e.Path+" "+names[e.Area]+" "+string(rune(e.Status)))
	}
	return strings.Join(out, ", ")
}

func TestDiscard(t *testing.T) {
	t.Parallel()
	dir, _ := branchRepo(t)
	ctx := context.Background()
	branchWrite(t, dir, "a.txt", "staged\n")
	if err := Stage(ctx, dir, "a.txt"); err != nil {
		t.Fatal(err)
	}
	branchWrite(t, dir, "a.txt", "staged, then more\n")
	branchWrite(t, dir, "new.txt", "n\n")
	if err := Discard(ctx, dir, false, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if got := readBranchFile(t, filepath.Join(dir, "a.txt")); got != "staged\n" {
		t.Fatalf("a.txt = %q: the staged change should stay", got)
	}
	if err := Discard(ctx, dir, true, "new.txt"); err != nil {
		t.Fatal(err)
	}
	if got := areas(t, dir); got != "a.txt staged M" {
		t.Fatalf("after discarding: %s", got)
	}
}
