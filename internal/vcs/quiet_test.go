package vcs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lunguini/penne/internal/testgit"
)

func TestListingChangesRunsNoProgramTheRepositoryNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script")
	}
	dir, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(dir, "watch.sh")
	os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+ran+"'\n"), 0o755)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644)
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "."},
		{"commit", "-qm", "a"},
		{"config", "core.fsmonitor", hook}, {"config", "diff.external", hook},
	} {
		testgit.Run(t, dir, args...)
	}
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("b\n"), 0o644)
	if cs, err := Changes(t.Context(), dir); err != nil || len(cs.Files) != 1 {
		t.Fatalf("%+v, %v", cs, err)
	}
	if _, err := ListBranches(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("ran the repository's program")
	}
}
