package vcs

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A snapshot knows each file's content when it was taken, whether the file
// was as committed, changed, untracked or gone.
func TestSnapshotHad(t *testing.T) {
	t.Parallel()
	dir, _ := branchRepo(t)
	ctx := context.Background()
	branchWrite(t, dir, "clean.txt", "clean\n")
	branchWrite(t, dir, "gone.txt", "gone\n")
	if err := Stage(ctx, dir, "clean.txt", "gone.txt"); err != nil {
		t.Fatal(err)
	}
	if err := Commit(ctx, dir, "files", false); err != nil {
		t.Fatal(err)
	}
	branchWrite(t, dir, "a.txt", "changed\n")
	branchWrite(t, dir, "new.txt", "new\n")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	sn, err := TakeSnapshot(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(sn.Files) != 3 {
		t.Fatalf("files %v", sn.Files)
	}
	if sn.Moved("a.txt") || sn.Moved("new.txt") || sn.Moved("gone.txt") {
		t.Fatal("moved, though nothing changed since")
	}
	branchWrite(t, dir, "a.txt", "changed since\n") // it says how things were
	branchWrite(t, dir, "gone.txt", "gone\n")
	if !sn.Moved("a.txt") || !sn.Moved("gone.txt") || sn.Moved("new.txt") {
		t.Fatal("what changed since is not told")
	}
	for _, c := range []struct {
		path, content string
		gone, want    bool
	}{
		{"clean.txt", "clean\n", false, true},
		{"clean.txt", "other\n", false, false},
		{"clean.txt", "", true, false},
		{"a.txt", "changed\n", false, true},
		{"a.txt", "changed since\n", false, false},
		{"new.txt", "new\n", false, true},
		{"new.txt", "", true, false},
		{"gone.txt", "", true, true},
		{"gone.txt", "gone\n", false, false},
		{"never.txt", "", true, true},
		{"never.txt", "", false, false}, // ignored, say: it cannot tell
		{"../outside.txt", "", true, false},
	} {
		if got, err := sn.Had(ctx, filepath.Join(dir, c.path), []byte(c.content), c.gone); err != nil || got != c.want {
			t.Errorf("%s %q gone %v: %v %v", c.path, c.content, c.gone, got, err)
		}
	}
}
