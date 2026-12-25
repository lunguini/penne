package vcs

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestBlameText(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t) // a.txt "base\n", committed as "base"
	branchWrite(t, dir, "a.txt", "base\nsecond\n")
	run("commit", "-qam", "Add a second line\n\nWith a body.")
	b, err := BlameText(context.Background(), filepath.Join(dir, "a.txt"), []byte("base\nsecond\nunsaved\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Lines) != 3 {
		t.Fatalf("lines %v", b.Lines)
	}
	first, second, third := b.Commits[b.Lines[0]], b.Commits[b.Lines[1]], b.Commits[b.Lines[2]]
	if first.Summary != "base" || second.Summary != "Add a second line" || first.Author != "Penne Test" || first.Email != "penne@example.test" {
		t.Fatalf("commits %+v %+v", first, second)
	}
	if !third.Uncommitted() || first.Uncommitted() || second.When.IsZero() {
		t.Fatalf("third %+v", third)
	}
	msg, err := Message(context.Background(), dir, second.Hash)
	if err != nil || msg != "Add a second line\n\nWith a body." {
		t.Fatalf("Message = %q, %v", msg, err)
	}

	// A file git does not track is all the working copy's.
	branchWrite(t, dir, "new.txt", "x\ny\n")
	b, err = BlameText(context.Background(), filepath.Join(dir, "new.txt"), []byte("x\ny\n"))
	if err != nil || len(b.Lines) != 2 || !b.Commits[b.Lines[1]].Uncommitted() {
		t.Fatalf("untracked blame %+v, %v", b, err)
	}
	if _, err := BlameText(context.Background(), filepath.Join(t.TempDir(), "x.txt"), nil); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("outside a repository: %v", err)
	}
}

// Before the first commit (a new repository, an orphan branch) every line
// is the working copy's, as for a file git does not track.
func TestBlameTextBeforeTheFirstCommit(t *testing.T) {
	t.Parallel()
	dir, run := gitRepo(t)
	file := filepath.Join(dir, "a.txt")
	write(t, file, "x\ny\n")
	run("add", "a.txt")
	b, err := BlameText(context.Background(), file, []byte("x\ny\n"))
	if err != nil || len(b.Lines) != 2 || !b.Commits[b.Lines[0]].Uncommitted() {
		t.Fatalf("blame %+v, %v", b, err)
	}
}

func TestHistory(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	branchWrite(t, dir, "a.txt", "base\nsecond\n")
	run("commit", "-qam", "second")
	branchWrite(t, dir, "b.txt", "other\n")
	run("add", "b.txt")
	run("commit", "-qm", "other file")
	branchWrite(t, dir, "a.txt", "BASE\nsecond\n")
	run("commit", "-qam", "first line")
	file := filepath.Join(dir, "a.txt")
	all, err := History(context.Background(), file, 0, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := summaries(all); got != "first line, second, base" {
		t.Fatalf("history %s", got)
	}
	lines, err := History(context.Background(), file, 2, 2, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := summaries(lines); got != "second" {
		t.Fatalf("line 2's history %s", got)
	}
}

// Lines no commit has yet have no history: a file never committed, or
// lines past the end of the committed one.
func TestHistoryOfUncommittedLines(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t) // a.txt "base\n", committed
	branchWrite(t, dir, "new.txt", "x\n")
	run("add", "new.txt")
	for _, c := range []struct {
		file     string
		from, to int
	}{{"new.txt", 1, 1}, {"new.txt", 0, 0}, {"a.txt", 3, 5}} {
		got, err := History(context.Background(), filepath.Join(dir, c.file), c.from, c.to, 50)
		if err != nil || len(got) != 0 {
			t.Fatalf("%s %d-%d: %v, %v", c.file, c.from, c.to, summaries(got), err)
		}
	}
	// A range reaching past the end keeps the lines the commit has.
	got, err := History(context.Background(), filepath.Join(dir, "a.txt"), 1, 4, 50)
	if err != nil || summaries(got) != "base" {
		t.Fatalf("a.txt 1-4: %v, %v", summaries(got), err)
	}
}

func summaries(cs []CommitInfo) string {
	out := ""
	for i, c := range cs {
		if i > 0 {
			out += ", "
		}
		out += c.Summary
	}
	return out
}

func TestHistoryNamesTheFileInEachCommit(t *testing.T) {
	t.Parallel()
	dir, run := branchRepo(t)
	const old, now = `the "old" é.txt`, "sub dir/new é.txt"
	branchWrite(t, dir, old, "1\n2\n3\n4\n5\n6\n7\n8\n")
	run("add", ".")
	run("commit", "-qm", "one")
	branchWrite(t, dir, old, "1\n2\n3\nfour\n5\n6\n7\n8\n")
	run("commit", "-qam", "two")
	branchWrite(t, dir, "sub dir/x", "")
	run("mv", old, now)
	branchWrite(t, dir, now, "1\n2\n3\nFOUR\n5\n6\n7\n8\n")
	run("commit", "-qam", "three")
	branchWrite(t, dir, now, "1\n2\n3\n4!\n5\n6\n7\n8\n")
	run("commit", "-qam", "four")
	was := filepath.Join(dir, old)
	for _, to := range []int{0, 5} {
		commits, err := History(context.Background(), filepath.Join(dir, now), min(to, 3), to, 10)
		if err != nil || len(commits) != 4 {
			t.Fatalf("to %d: %d commits, %v", to, len(commits), err)
		}
		for i, want := range [][2]string{{}, {was, ""}, {was, was}, {was, was}} {
			if commits[i].Names != want {
				t.Errorf("to %d: %s names %q, want %q", to, commits[i].Summary, commits[i].Names, want)
			}
		}
	}
}
