package vcs

import (
	"context"
	"errors"
	"os"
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
