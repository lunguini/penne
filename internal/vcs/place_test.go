package vcs

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/lunguini/penne/internal/testgit"
)

func TestPlaceOfATree(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	run := func(args ...string) {
		t.Helper()
		testgit.Run(t, dir, args...)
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
