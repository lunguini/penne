package vcs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lunguini/penne/internal/workspace"
)

func gitRepo(t *testing.T) (string, func(args ...string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	return repo, run
}

func write(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestShowReadsTheCommittedVersion(t *testing.T) {
	repo, run := gitRepo(t)
	ctx := context.Background()
	file := filepath.Join(repo, "sub dir", "a.go")
	write(t, file, "one\r\ntwo\r\n")

	// No commits yet: the file is new.
	if b, err := Show(ctx, file, "HEAD"); err != nil || !b.New || len(b.Lines) != 0 {
		t.Fatalf("before any commit: %+v %v", b, err)
	}

	run("add", ".")
	run("commit", "-q", "-m", "init")
	write(t, file, "one\nTWO\nthree\n")
	b, err := Show(ctx, file, "HEAD")
	if err != nil || b.New || !slices.Equal(b.Lines, []string{"one", "two"}) || b.Rev != "HEAD" {
		t.Fatalf("Show = %+v %v, want the committed lines", b, err)
	}

	// A file the commit lacks.
	other := filepath.Join(repo, "new.txt")
	write(t, other, "x")
	if b, err := Show(ctx, other, "HEAD"); err != nil || !b.New {
		t.Fatalf("untracked file: %+v %v", b, err)
	}
}

func TestShowRejectsBinaryAndOutsideRepos(t *testing.T) {
	repo, run := gitRepo(t)
	ctx := context.Background()
	bin := filepath.Join(repo, "b.bin")
	write(t, bin, "a\x00b")
	run("add", ".")
	run("commit", "-q", "-m", "bin")
	if _, err := Show(ctx, bin, "HEAD"); !errors.Is(err, workspace.ErrBinary) {
		t.Fatalf("binary: %v, want ErrBinary", err)
	}
	outside := filepath.Join(t.TempDir(), "x.txt")
	write(t, outside, "x")
	if _, err := Show(ctx, outside, "HEAD"); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("outside: %v, want ErrNoRepo", err)
	}
}
