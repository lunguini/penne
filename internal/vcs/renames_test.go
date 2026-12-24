package vcs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// changesText is files as "R old → new +added -deleted", or "R= …" when nothing
// else changed.
func changesText(files []Change) string {
	var out []string
	for _, c := range files {
		s := string(rune(c.Status))
		if c.Same {
			s += "="
		}
		if s += " "; c.From != "" {
			s += c.From + " → "
		}
		out = append(out, s+fmt.Sprintf("%s +%d -%d", c.Path, c.Added, c.Deleted))
	}
	return strings.Join(out, "\n")
}

func longText(change string) string {
	var b strings.Builder
	for i := range 40 {
		fmt.Fprintf(&b, "line %d of the file\n", i)
	}
	return b.String() + change
}

// renamesRepo has files committed, and moves them in the working tree as a
// shell does, with git told of none of it.
func renamesRepo(t *testing.T) (dir string, run func(...string)) {
	t.Helper()
	dir, run = branchRepo(t)
	branchWrite(t, dir, "old name.txt", longText("a\n"))
	branchWrite(t, dir, "same.txt", longText("s\n"))
	branchWrite(t, dir, "pic.bin", "\x00\x01"+longText("p\n"))
	branchWrite(t, dir, "gone.txt", "short\n")
	run("add", ".")
	run("commit", "-qm", "files")
	for from, to := range map[string]string{"old name.txt": "dir/new name.txt", "same.txt": "dir/same.txt", "pic.bin": "dir/pic.bin", "gone.txt": "dir/other.txt"} {
		if err := os.MkdirAll(filepath.Join(dir, "dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(dir, from), filepath.Join(dir, to)); err != nil {
			t.Fatal(err)
		}
	}
	branchWrite(t, dir, "dir/new name.txt", longText("b\n"))
	branchWrite(t, dir, "dir/other.txt", "nothing like it\nat all\n")
	return dir, run
}

const renamesListed = `A dir/other.txt +2 -0
D gone.txt +0 -1
R old name.txt → dir/new name.txt +1 -1
R= pic.bin → dir/pic.bin +0 -0
R= same.txt → dir/same.txt +0 -0`

func byStatus(s string) string { // the fixed order of renamesListed
	lines := strings.Split(s, "\n")
	order := []string{"dir/other", "gone", "old name", "pic", "same"}
	out := make([]string, 0, len(lines))
	for _, o := range order {
		for _, l := range lines {
			if strings.HasPrefix(strings.TrimLeft(l, "ADMR= "), o) {
				out = append(out, l)
			}
		}
	}
	if len(out) != len(lines) {
		return s
	}
	return strings.Join(out, "\n")
}

func TestRenamesAreOneFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir, run := renamesRepo(t)
	hook := filepath.Join(dir, ".git", "hooks", "post-index-change")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+filepath.Join(dir, ".git", "hooked")+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	cs, err := Changes(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := byStatus(changesText(cs.Files)); got != renamesListed || cs.Unpaired {
		t.Fatalf("untracked:\n%s", got)
	}
	if now, err := os.ReadFile(filepath.Join(dir, ".git", "index")); err != nil || !bytes.Equal(now, index) {
		t.Fatal("looking changed the index")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "hooked")); err == nil {
		t.Fatal("looking ran a hook")
	}
	if got := areas(t, dir); !strings.Contains(got, "old name.txt") || strings.Contains(got, "R") {
		t.Fatalf("git status pairs untracked files: %s", got)
	}

	run("add", "-A")
	if cs, err = Changes(ctx, dir); err != nil || byStatus(changesText(cs.Files)) != renamesListed {
		t.Fatalf("staged: %v\n%s", err, changesText(cs.Files))
	}
	w, err := Work(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	var moved Entry
	for _, e := range w.Entries {
		if e.Path == "dir/new name.txt" {
			moved = e
		}
		if e.Path == "old name.txt" {
			t.Fatal("a renamed file is staged twice")
		}
	}
	if moved != (Entry{Path: "dir/new name.txt", From: "old name.txt", Area: Staged, Status: Renamed}) {
		t.Fatalf("%+v", moved)
	}
	run("switch", "-qc", "topic")
	run("commit", "-qm", "move")
	run("switch", "-q", "main")
	r := compared(t, dir, "refs/heads/topic", "", false)
	if got := byStatus(changesText(r.Files)); got != renamesListed {
		t.Fatalf("a branch's:\n%s", got)
	}
}

func TestUnpairListsTwoFiles(t *testing.T) {
	t.Parallel()
	dir, _ := renamesRepo(t)
	cs, err := Changes(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	cs.Unpair(context.Background(), func(c Change) bool { return c.From == "old name.txt" })
	got := changesText(cs.Files)
	for _, want := range []string{"D old name.txt +0 -41", "A dir/new name.txt +41 -0", "R= same.txt → dir/same.txt"} {
		if !strings.Contains(got, want) {
			t.Fatalf("no %q in\n%s", want, got)
		}
	}
}

// Past git's limit no more is paired, and that is known.
func TestTooManyFilesToPair(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	for i := range 12 {
		branchWrite(t, dir, fmt.Sprintf("a%d.txt", i), strings.Repeat(fmt.Sprintf("text of %d\n", i), 30))
	}
	run("add", ".")
	run("commit", "-qm", "files")
	for i := range 12 {
		if err := os.Remove(filepath.Join(dir, fmt.Sprintf("a%d.txt", i))); err != nil {
			t.Fatal(err)
		}
		branchWrite(t, dir, fmt.Sprintf("b%d.txt", i), strings.Repeat(fmt.Sprintf("text of %d\n", i), 31))
	}
	run("add", "-A")
	run("config", "diff.renameLimit", "5")
	cs, err := Changes(context.Background(), dir)
	if err != nil || !cs.Unpaired || len(cs.Files) != 24 {
		t.Fatalf("%v, unpaired %v, %d files", err, cs.Unpaired, len(cs.Files))
	}
	run("config", "diff.renameLimit", "50")
	if cs, err = Changes(context.Background(), dir); err != nil || cs.Unpaired || len(cs.Files) != 12 {
		t.Fatalf("%v, unpaired %v, %d files", err, cs.Unpaired, len(cs.Files))
	}
}
