package vcs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestNewWorktreeBesideTheRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo, run := worktreeRepo(t)
	ctx := context.Background()
	path, branch, err := NewWorktree(ctx, filepath.Join(repo, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(filepath.Dir(repo), "proj-agents", "session-1"))
	got, _ := filepath.EvalSymlinks(path)
	if got != want || branch != "penne/session-1" {
		t.Fatalf("worktree %s %s, want %s penne/session-1", path, branch, want)
	}
	if _, err := os.Stat(filepath.Join(path, "a.txt")); err != nil {
		t.Fatal("worktree has no checkout")
	}
	path2, branch2, err := NewWorktree(ctx, repo)
	if err != nil || branch2 != "penne/session-2" || filepath.Base(path2) != "session-2" {
		t.Fatalf("second session %s %s %v", path2, branch2, err)
	}
	if _, _, err := NewWorktree(ctx, t.TempDir()); err == nil {
		t.Fatal("a worktree outside a repository")
	}

	// Removing: refused with uncommitted work (an untracked file too) and
	// for the main working tree; once committed, the folder goes and the
	// branch stays.
	os.WriteFile(filepath.Join(path, "new.txt"), []byte("work"), 0o644)
	if err := RemoveWorktree(ctx, path, Losses{}); !errors.Is(err, ErrUncommitted) {
		t.Fatalf("remove with an untracked file: %v", err)
	}
	if err := RemoveWorktree(ctx, repo, Losses{}); err == nil || errors.Is(err, ErrUncommitted) {
		t.Fatalf("removed the main working tree: %v", err)
	}
	run(path, "add", ".")
	run(path, "commit", "-q", "-m", "work")
	if err := RemoveWorktree(ctx, path, Losses{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("worktree folder still there: %v", err)
	}
	run(repo, "rev-parse", "--verify", "--quiet", "refs/heads/penne/session-1")
}

// worktreeRepo is a repository proj with one commit, and a git runner.
func worktreeRepo(t *testing.T) (string, func(dir string, args ...string)) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "proj")
	os.MkdirAll(filepath.Join(repo, "sub"), 0o755)
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run(repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o644)
	run(repo, "add", ".")
	run(repo, "commit", "-q", "-m", "init")
	return repo, run
}

// Sessions started at once (two presses, two windows) each get a
// worktree of their own: one that loses the race for a name takes the
// next.
func TestNewWorktreesAtOnce(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo, _ := worktreeRepo(t)
	const n = 4
	paths := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { paths[i], _, errs[i] = NewWorktree(context.Background(), repo) })
	}
	wg.Wait()
	seen := map[string]bool{}
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("session %d: %v", i, errs[i])
		}
		if seen[paths[i]] {
			t.Fatalf("two sessions in %s", paths[i])
		}
		seen[paths[i]] = true
	}
}

// Removing a worktree names what git would drop without a word: ignored
// files, and commits on a detached HEAD.
func TestRemoveWorktreeNamesLosses(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo, run := worktreeRepo(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\nout/\n"), 0o644)
	run(repo, "add", ".")
	run(repo, "commit", "-q", "-m", "ignore")
	path, _, err := NewWorktree(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if l, err := WorktreeLosses(ctx, path); err != nil || len(l.Ignored)+len(l.Commits) != 0 {
		t.Fatalf("a fresh worktree loses %+v %v", l, err)
	}
	os.WriteFile(filepath.Join(path, ".env"), []byte("SECRET"), 0o644)
	os.MkdirAll(filepath.Join(path, "out"), 0o755)
	os.WriteFile(filepath.Join(path, "out", "a"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(path, "out", "b"), []byte("b"), 0o644)
	run(path, "checkout", "-q", "--detach")
	os.WriteFile(filepath.Join(path, "n.txt"), []byte("n"), 0o644)
	run(path, "add", ".")
	run(path, "commit", "-q", "-m", "detached work")
	l, err := WorktreeLosses(ctx, path)
	if err != nil || !slices.Equal(l.Ignored, []string{".env", "out/"}) || len(l.Commits) != 1 || !strings.HasSuffix(l.Commits[0], " detached work") {
		t.Fatalf("losses %+v %v", l, err)
	}
	for _, known := range []Losses{{}, {Ignored: l.Ignored}, {Commits: l.Commits}} {
		if err := RemoveWorktree(ctx, path, known); !errors.Is(err, ErrLosses) {
			t.Fatalf("removed knowing only %+v: %v", known, err)
		}
	}
	if err := RemoveWorktree(ctx, path, l); err != nil {
		t.Fatal(err)
	}
}
