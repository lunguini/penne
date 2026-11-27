package vcs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestOriginAndFind(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, tree := filepath.Join(base, "lib"), filepath.Join(base, "elsewhere")
	os.MkdirAll(filepath.Join(repo, "a", "b"), 0o755)
	for _, f := range []string{"a/x.go", "a/b/x.go", "a/xx.go", "a/[id].ts", "skip.go"} {
		os.WriteFile(filepath.Join(repo, f), []byte("x\n"), 0o644)
	}
	os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("skip.go\n"), 0o644)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("add", "a/x.go")
	run("commit", "-q", "-m", "x")
	run("worktree", "add", "-q", "-b", "fix", tree)
	ctx := context.Background()
	if o, err := OriginOf(ctx, filepath.Join(repo, "a")); err != nil || o != (Origin{Repo: "lib", Top: repo}) {
		t.Errorf("main tree: %+v %v", o, err)
	}
	if o, err := OriginOf(ctx, tree); err != nil || o != (Origin{Repo: "lib", Top: tree, Branch: "fix", Linked: true}) {
		t.Errorf("worktree: %+v %v", o, err)
	}
	if _, err := OriginOf(ctx, base); !errors.Is(err, ErrNoRepo) {
		t.Errorf("no repository: %v", err)
	}
	want := []string{filepath.Join(repo, "a/b/x.go"), filepath.Join(repo, "a/x.go")}
	got := Find(ctx, repo, "x.go")
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("x.go: %v", got)
	}
	if got := Find(ctx, repo, "[id].ts"); len(got) != 1 {
		t.Errorf("[id].ts: %v", got)
	}
	if got := Find(ctx, repo, "skip.go"); len(got) != 0 {
		t.Errorf("ignored: %v", got)
	}
}
