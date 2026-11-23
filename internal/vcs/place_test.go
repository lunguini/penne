package vcs

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPlaceOfATree(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q", "-b", "feat/auth")
	ctx := context.Background()
	for _, d := range []string{dir, filepath.Join(dir, "gone", "deeper")} { // no commits yet; a deleted folder
		if top, branch, err := Place(ctx, d); err != nil || top != dir || branch != "feat/auth" {
			t.Fatalf("%s: %q %q %v", d, top, branch, err)
		}
	}
	run("commit", "-q", "--allow-empty", "-m", "one")
	run("checkout", "-q", "--detach")
	if _, branch, err := Place(ctx, dir); err != nil || len(branch) < 7 || branch == "HEAD" {
		t.Fatalf("detached: %q %v", branch, err)
	}
	if _, _, err := Place(ctx, t.TempDir()); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("outside a repo: %v", err)
	}
}
