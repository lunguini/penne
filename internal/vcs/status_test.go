package vcs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestStatusesReadEachChangedFile(t *testing.T) {
	repo, run := gitRepo(t)
	for _, f := range []string{"keep.txt", "edit.txt", "gone.txt", "dir/deep.txt"} {
		write(t, filepath.Join(repo, f), "x\n")
	}
	write(t, filepath.Join(repo, ".gitignore"), "out/\n")
	run("add", ".")
	run("commit", "-qm", "base")
	write(t, filepath.Join(repo, "edit.txt"), "y\n")
	write(t, filepath.Join(repo, "dir/deep.txt"), "y\n")
	os.Remove(filepath.Join(repo, "gone.txt"))
	write(t, filepath.Join(repo, "new.txt"), "n\n")
	write(t, filepath.Join(repo, "staged.txt"), "s\n")
	run("add", "staged.txt")
	write(t, filepath.Join(repo, "out/build.txt"), "b\n")

	top, files, err := Statuses(context.Background(), filepath.Join(repo, "dir"))
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(repo)
	if top != real {
		t.Fatalf("top %q, want %q", top, real)
	}
	want := map[string]FileState{"edit.txt": FileModified, "dir/deep.txt": FileModified, "gone.txt": FileDeleted, "new.txt": FileUntracked, "staged.txt": FileAdded}
	if len(files) != len(want) {
		t.Fatalf("files = %v", files)
	}
	for p, st := range want {
		if got := files[filepath.Join(top, p)]; got != st {
			t.Errorf("%s: %v, want %v", p, got, st)
		}
	}
}

func TestStatusesOutsideARepository(t *testing.T) {
	if _, _, err := Statuses(context.Background(), t.TempDir()); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("err = %v", err)
	}
}

func TestStateOfConflicts(t *testing.T) {
	for _, xy := range []string{"UU", "AA", "DD", "AU", "UD"} {
		if st := stateOf(xy[0], xy[1]); st != FileConflicted {
			t.Errorf("%s: %v", xy, st)
		}
	}
	if stateOf('A', 'M') != FileAdded || stateOf(' ', 'M') != FileModified || stateOf('M', ' ') != FileModified || stateOf('?', '?') != FileUntracked {
		t.Fatal("states")
	}
}

// The working tree a folder is in is asked of git once, and again when that
// is no longer so.
func TestStatusesFollowTheWorkingTreeOfAFolder(t *testing.T) {
	repo, _ := gitRepo(t)
	trace := t.TempDir()
	t.Setenv("GIT_TRACE2_EVENT", trace)
	runs := func() int { es, _ := os.ReadDir(trace); return len(es) }
	dir := filepath.Join(repo, "dir")
	write(t, filepath.Join(dir, "a.txt"), "x\n")
	real, _ := filepath.EvalSymlinks(repo)
	look := func(what, want string, processes int) {
		t.Helper()
		before := runs()
		top, files, err := Statuses(context.Background(), dir)
		if err != nil && want != "" || top != want {
			t.Fatalf("%s: top %q (%v), want %q", what, top, err, want)
		}
		if want != "" && files[filepath.Join(real, "dir", "a.txt")] != FileUntracked {
			t.Fatalf("%s: %v", what, files)
		}
		if n := runs() - before; processes > 0 && n != processes {
			t.Fatalf("%s: %d git processes, want %d", what, n, processes)
		}
	}
	look("first", real, 2)
	look("again", real, 1)

	inner := exec.Command("git", "init", "-q", dir)
	if out, err := inner.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	look("a repository made in it", filepath.Join(real, "dir"), 2)
	if err := os.Rename(filepath.Join(dir, ".git"), filepath.Join(t.TempDir(), "was")); err != nil {
		t.Fatal(err)
	}
	look("and gone", real, 2)
	if err := os.Rename(filepath.Join(repo, ".git"), filepath.Join(t.TempDir(), "was")); err != nil {
		t.Fatal(err)
	}
	look("no repository", "", 0)
}
