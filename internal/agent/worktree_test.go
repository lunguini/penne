package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNewWorktreeBesideTheRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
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
	if err := RemoveWorktree(ctx, path); !errors.Is(err, ErrUncommitted) {
		t.Fatalf("remove with an untracked file: %v", err)
	}
	if err := RemoveWorktree(ctx, repo); err == nil || errors.Is(err, ErrUncommitted) {
		t.Fatalf("removed the main working tree: %v", err)
	}
	run(path, "add", ".")
	run(path, "commit", "-q", "-m", "work")
	if err := RemoveWorktree(ctx, path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("worktree folder still there: %v", err)
	}
	run(repo, "rev-parse", "--verify", "--quiet", "refs/heads/penne/session-1")
}
